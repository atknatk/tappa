package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/apikey"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/worklock"
	"github.com/atknatk/tappa/internal/domain/workweek"
)

// THE WEEK LOCK (M17-47; docs/plan/m17-ik.md M17-47): PUT /v1/locations/{ref}/weeks/{monday} with {"locked": true |
// false} locks or unlocks one venue-week -- every unit of the venue (worklock.SetLocationTx) -- under weeks:write.
//
// IT OPENS ONLY FOR A BUSINESS CONNECTED TO ITS RMS: the employment sub-resource's gate (employmentOpen, one read of
// 00166's mark), after the credential, K-22 and the scope, before the path and the body (choice 14's order) -- an
// unconnected business answers the unknown-route 404. The parity switch off answers 422 locking_not_available, not
// 404, so the RMS can tell it from "not connected" (choice 8, O4).
//
// THE ANSWER is the venue-week's units in the panel's order -- department null for the venue's own unit -- with each
// one's state and the source of its lock, and the summary (locked, unlocked, partial). A replay of an Idempotency-Key
// answers the venue-week as it is now (the runner stores the venue, not the units), always 200.

// Weeks is the week lock as /v1 sees it (*worklock.Service). Declared at the consumer.
type Weeks interface {
	SetLocationTx(ctx context.Context, tx pgx.Tx, c worklock.LocationCommand) (worklock.LocationState, error)
	LocationStateOf(ctx context.Context, tenantID, venue uuid.UUID, week workweek.Week) (worklock.LocationState, error)
}

var _ Weeks = (*worklock.Service)(nil)

// The route and its parts.
const (
	weeksPath    = "/locations/{ref}/weeks/{monday}"
	weeksSegment = "weeks"
	fieldMonday  = "monday" // the path parameter
	fieldLocked  = "locked"
)

// The week's reasons (details.reason, a closed set; choice 8: new reasons, no new code).
const (
	reasonNotAMonday          = "not_a_monday"
	reasonWeekOutOfRange      = "week_out_of_range"
	reasonLockingNotAvailable = "locking_not_available"
	reasonLockedInTaptime     = "locked_in_taptime"
)

var weekFields = []string{fieldLocked}

var (
	problemWeekUnknownField = &Problem{Code: CodeValidationFailed,
		Message: "The body carries a field this endpoint does not accept.",
		Details: map[string]any{"reason": reasonUnknownField, "allowed": weekFields}}
	problemLockedRequired = invalidField(fieldLocked, reasonRequired, "locked is required.")
	problemLockedType     = invalidField(fieldLocked, reasonType, "locked must be true or false.")
	problemNotAMonday     = invalidField(fieldMonday, reasonNotAMonday,
		"The week is named by its Monday, a calendar date YYYY-MM-DD.")
	problemWeekOutOfRange = invalidField(fieldMonday, reasonWeekOutOfRange,
		"The week must be from the week the business was created in to the business's current week, in its time zone.")
	problemLockingNotAvailable = &Problem{Code: CodeValidationFailed,
		Message: "This business cannot lock a week yet. Nothing was changed.",
		Details: map[string]any{"reason": reasonLockingNotAvailable}}
	problemLockedInTaptime = &Problem{Code: CodeWeekLocked,
		Message: "A unit of this location was locked in Taptime; it is unlocked there. Nothing was unlocked.",
		Details: map[string]any{"reason": reasonLockedInTaptime}}
)

// weekUnitBody is one unit of the answer.
type weekUnitBody struct {
	Department *weekDepartmentBody `json:"department"`
	Locked     bool                `json:"locked"`
	Source     *string             `json:"source"`
}

type weekDepartmentBody struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// weekBody is the answer.
type weekBody struct {
	State string         `json:"state"`
	Units []weekUnitBody `json:"units"`
}

func weekOf(st worklock.LocationState) weekBody {
	out := weekBody{State: st.State, Units: make([]weekUnitBody, 0, len(st.Units))}
	for _, u := range st.Units {
		b := weekUnitBody{Locked: u.Locked}
		if u.Unit.DepartmentID != nil {
			name := ""
			if u.DepartmentName != nil {
				name = *u.DepartmentName
			}
			b.Department = &weekDepartmentBody{ID: departmentIDPrefix + u.Unit.DepartmentID.String(), Name: name}
		}
		if u.Locked && u.Source != "" {
			src := u.Source
			b.Source = &src
		}
		out.Units = append(out.Units, b)
	}
	return out
}

// weekPath reads the path's ref and Monday: the ref as locationRef reads it (the escaped segment, one decoding, the
// pattern), the Monday as a calendar date that is a Monday. ok=false for a ref the pattern refuses; prob for the Monday.
func weekPath(r *http.Request) (string, workweek.Week, bool, *Problem) {
	rest, found := strings.CutPrefix(r.URL.EscapedPath(), Prefix+"/locations/")
	parts := strings.Split(rest, "/")
	if !found || len(parts) != 3 || parts[1] != weeksSegment {
		return "", workweek.Week{}, false, nil
	}
	ref, err := url.PathUnescape(parts[0])
	if err != nil || !tenant.ValidAPIExternalRef(ref) {
		return "", workweek.Week{}, false, nil
	}
	raw, err := url.PathUnescape(parts[2])
	if err != nil {
		return ref, workweek.Week{}, true, problemNotAMonday
	}
	d, err := workweek.ParseDate(raw)
	if err != nil || d.String() != raw || d.Weekday() != time.Monday {
		return ref, workweek.Week{}, true, problemNotAMonday
	}
	return ref, workweek.WeekOf(d), true, nil
}

// parseWeekBody reads exactly one JSON object whose one key is locked, a boolean.
func parseWeekBody(body []byte) (bool, *Problem) {
	if !utf8.Valid(body) {
		return false, problemNotUTF8
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	raw, duplicate, ok := readObject(dec)
	if !ok {
		return false, problemLocationBody
	}
	if _, err := dec.Token(); err != io.EOF {
		return false, problemLocationBody
	}
	if duplicate {
		return false, problemDuplicateField
	}
	for k := range raw {
		if k != fieldLocked {
			return false, problemWeekUnknownField
		}
	}
	v, sent := raw[fieldLocked]
	if !sent {
		return false, problemLockedRequired
	}
	var locked bool
	if bytes.Equal(bytes.TrimSpace(v), []byte("null")) || json.Unmarshal(v, &locked) != nil {
		return false, problemLockedType
	}
	return locked, nil
}

// weekProblem turns a domain refusal into the API's answer; ok=false for an error that is not a refusal (an outage and
// ErrUnitBusy: 503 unavailable -- the client repeats with its Idempotency-Key).
func weekProblem(err error) (*Problem, bool) {
	switch {
	case errors.Is(err, worklock.ErrNotConnected):
		return problemNotFound, true
	case errors.Is(err, worklock.ErrNotAvailable):
		return problemLockingNotAvailable, true
	case errors.Is(err, worklock.ErrWeekOutOfRange):
		return problemWeekOutOfRange, true
	case errors.Is(err, worklock.ErrUnknownVenue), errors.Is(err, worklock.ErrUnknownUnit):
		return problemLocationNotFound, true
	case errors.Is(err, worklock.ErrLockedInTaptime):
		return problemLockedInTaptime, true
	}
	return nil, false
}

func (s *Surface) putWeek(w http.ResponseWriter, r *http.Request) {
	if s.weeks == nil {
		s.notFound(w, r)
		return
	}
	if !s.employmentOpen(w, r) {
		return
	}
	ref, week, ok, prob := weekPath(r)
	if !ok {
		writeProblem(w, problemLocationRef)
		return
	}
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	body, prob := readBody(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	locked, prob := parseWeekBody(body)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	p, _ := PrincipalOf(r)
	var done worklock.LocationState
	out, replayed, ok := s.write(w, r, body, func(ctx context.Context, tx pgx.Tx, g *Gate) (apikey.Outcome, error) {
		if err := g.Admit(ctx, WriteWeekLock); err != nil {
			return apikey.Outcome{}, err
		}
		st, err := s.weeks.SetLocationTx(ctx, tx, worklock.LocationCommand{
			TenantID: p.TenantID, CredentialID: *p.Actor(), Via: p.Attribution().Via, ClientID: p.Attribution().ClientID,
			LocationRef: ref, Week: week, Locked: locked, Now: time.Now(),
		})
		if err != nil {
			if prob, refusal := weekProblem(err); refusal {
				return apikey.Outcome{}, prob
			}
			return apikey.Outcome{}, err
		}
		done = st
		venue := st.LocationID
		return apikey.Outcome{Status: http.StatusOK, Ref: &venue}, nil
	})
	if !ok {
		return
	}
	if replayed {
		if out.Ref == nil {
			s.unavailable(w, r, "a replayed week lock carries no location id", errors.New("nil result_ref"))
			return
		}
		got, err := s.weeks.LocationStateOf(r.Context(), p.TenantID, *out.Ref, week)
		switch {
		case errors.Is(err, worklock.ErrUnknownUnit):
			writeProblem(w, problemVenueGone)
			return
		case err != nil:
			s.unavailable(w, r, "reading a replayed week lock failed", err)
			return
		}
		done = got
	}
	writeJSON(w, http.StatusOK, weekOf(done))
}
