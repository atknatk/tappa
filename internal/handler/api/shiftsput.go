package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/apikey"
	"github.com/atknatk/tappa/internal/domain/ledger"
	"github.com/atknatk/tappa/internal/domain/shiftplan"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/planwire"
)

// THE CONNECTED SYSTEM'S SHIFT PLAN (M17-44b; docs/plan/m17-ik.md M17-44b; USER 2026-12-26 S1 (a)):
//
//	PUT /v1/employees/{ref}/shifts   {"location": "<externalRef>", "department": "dep_<uuid>" | null,
//	                                  "dates": ["YYYY-MM-DD", ...], "slices": [{"start": "HH:MM", "end": "HH:MM"}, ...]}
//
// One person × one unit × one ISO week: on every date sent, the person's live slices AT THAT UNIT are replaced by the
// slices sent (the panel's replace-day, M17-14 -- the shifts domain's WritePlanTx); an empty slices list empties the days.
// Other units' slices are kept. Under shifts:write; open only at a business connected to its RMS (the employment
// sub-resource's gate) -- elsewhere the unknown-route 404.
//
// THE ANSWER ORDER is choice 8's. A, before the transaction: the credential (401), K-22 (403 api_disabled), the scope
// (403 insufficient_scope), the connected gate (404), the path's ref and the body (400 / 422). B, inside it (the
// domain's order): the mark, read FOR SHARE (404 once cleared), the suspension (403 tenant_suspended), the unit (404,
// then 422 unit_mismatch), the plan lock (409 week_locked, details.reason plan_week_begun), the write's own slices (422
// slices_overlap), the person (404, then 422 outside_employment with the date), leave on a day (422 leave_on_day with
// the date), another unit's slice (422 clashes_with_another_unit with the date, the venue's ref and the department).
// Anything else is 503, logged by its class alone (choice 8; CLAUDE.md §7: no time, no name, no ref, no body).
//
// THE ANSWER (200) is the slices the write created, in GET /v1/shifts' item shape and order (choice 1); a replay of an
// Idempotency-Key answers the same slices -- read from the write's log entry (the runner's Ref), whatever was written
// since (choice 9, O1). Every write writes new ids (M17-44 choice 6): match a slice by its fields.

// ShiftPlan is the plan's /v1 writer (the shifts domain's Service), declared at the consumer (§7) in planwire's types:
// this package is a closed area of the day labels and does not import the shifts domain (Q94; internal/db's
// leaveNeverHere). WritePlanTx answers the entry the write logged; PlanRefusal puts any error -- the write's, or the
// runner's commit's -- in planwire's closed form (*planwire.Refusal, *planwire.Failure).
type ShiftPlan interface {
	WritePlanTx(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, w planwire.Write, admit func(context.Context) error) (uuid.UUID, error)
	PlanRefusal(err error, w workweek.Week) error
}

// PlanEntries reads the slices one /v1 plan write created (*ledger.Reader): in the write's transaction for its answer,
// on its own for a replay.
type PlanEntries interface {
	EntryShiftsTx(ctx context.Context, tx pgx.Tx, tenantID, entry uuid.UUID) ([]ledger.PlannedShift, error)
	EntryShifts(ctx context.Context, tenantID, entry uuid.UUID) ([]ledger.PlannedShift, error)
}

var _ PlanEntries = (*ledger.Reader)(nil)

// The route and its body.
const (
	shiftsWritePath  = "/employees/{ref}/shifts"
	shiftsWriteTail  = "/shifts"
	fieldLocation    = "location"
	fieldDepartment  = "department"
	fieldDates       = "dates"
	fieldSlices      = "slices"
	fieldSliceStart  = "start"
	fieldSliceEnd    = "end"
	shiftsWriteClock = "HH:MM"
	// detailDate is the details key naming the date a refusal is about.
	detailDate = "date"
)

// The plan write's reasons (details.reason; choice 8: new reasons, no new code).
const (
	reasonDatesNotOneWeek  = "dates_not_one_week"
	reasonStartIsEnd       = "start_is_end"
	reasonUnitMismatch     = "unit_mismatch"
	reasonPlanWeekBegun    = "plan_week_begun"
	reasonSlicesOverlap    = "slices_overlap"
	reasonOutsideEmploy    = "outside_employment"
	reasonLeaveOnDay       = "leave_on_day"
	reasonClashesElsewhere = "clashes_with_another_unit"
)

var shiftsWriteFields = []string{fieldLocation, fieldDepartment, fieldDates, fieldSlices}

var (
	problemPlanUnknownField = &Problem{Code: CodeValidationFailed,
		Message: "The body carries a field this endpoint does not accept.",
		Details: map[string]any{"reason": reasonUnknownField, "allowed": shiftsWriteFields}}
	problemPlanLocationRequired = invalidField(fieldLocation, reasonRequired, "location is required.")
	problemPlanLocationInvalid  = invalidField(fieldLocation, reasonInvalid,
		"location must be a location reference: 1 to 64 characters of A-Z, a-z, 0-9, '.', '_', '~' and '-', starting with a letter or a digit.")
	problemPlanDepartmentRequired = invalidField(fieldDepartment, reasonRequired,
		"department is required: a department id (dep_...) of the location, or null for the location's own unit.")
	problemPlanDepartmentInvalid = invalidField(fieldDepartment, reasonInvalid,
		"department must be a department id as GET /v1/shifts gives it (dep_ and a UUID), or null.")
	problemPlanDatesRequired = invalidField(fieldDates, reasonRequired, "dates is required.")
	problemPlanDatesInvalid  = invalidField(fieldDates, reasonInvalid,
		"dates must be 1 to 7 different calendar dates YYYY-MM-DD from 1900-01-01 to 9999-12-31.")
	problemPlanDatesWeek = invalidField(fieldDates, reasonDatesNotOneWeek,
		"dates must all be in one week, Monday to Sunday.")
	problemPlanSlicesRequired = invalidField(fieldSlices, reasonRequired, "slices is required; send [] to empty the days.")
	problemPlanSlicesInvalid  = invalidField(fieldSlices, reasonInvalid,
		"slices must be 0 to 8 objects, each with exactly start and end, two times of day "+shiftsWriteClock+".")
	problemPlanStartIsEnd  = invalidField(fieldSlices, reasonStartIsEnd, "A shift's start is its end; send a shift that lasts.")
	problemPlanUnitUnknown = &Problem{Code: CodeNotFound,
		Message: "This business has no location with that reference, or no such department."}
	problemPlanUnitMismatch = invalidField(fieldDepartment, reasonUnitMismatch,
		"The department is not one of the location's departments.")
	problemPlanWeekBegun = &Problem{Code: CodeWeekLocked,
		Message: "The week's plan is locked: it locks when the week begins. Nothing was changed.",
		Details: map[string]any{"reason": reasonPlanWeekBegun}}
	problemPlanSlicesOverlap = invalidField(fieldSlices, reasonSlicesOverlap, "The shifts sent overlap each other.")
)

// plannedShiftsBody is the answer: the slices the write created.
type plannedShiftsBody struct {
	Data []shiftBody `json:"data"`
}

func plannedShiftsOf(written []ledger.PlannedShift) plannedShiftsBody {
	out := plannedShiftsBody{Data: make([]shiftBody, 0, len(written))}
	for _, s := range written {
		out.Data = append(out.Data, shiftOf(s))
	}
	return out
}

// planPut is a parsed body.
type planPut struct {
	location   string
	department *uuid.UUID
	dates      []workweek.Date
	slices     []shiftplan.Shift
}

// parseShiftsWriteBody reads exactly one JSON object with shiftsWriteFields' four keys, each sent (department may be
// null). The checks are the field's own, in the fields' order; the dates' week and the slices' start = end come after
// each field's shape, so a press with a broken field names the broken field.
func parseShiftsWriteBody(body []byte) (planPut, *Problem) {
	if !utf8.Valid(body) {
		return planPut{}, problemNotUTF8
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	raw, duplicate, ok := readObject(dec)
	if !ok {
		return planPut{}, problemLocationBody
	}
	if _, err := dec.Token(); err != io.EOF {
		return planPut{}, problemLocationBody
	}
	if duplicate {
		return planPut{}, problemDuplicateField
	}
	for k := range raw {
		known := false
		for _, f := range shiftsWriteFields {
			known = known || k == f
		}
		if !known {
			return planPut{}, problemPlanUnknownField
		}
	}
	var out planPut

	v, sent := raw[fieldLocation]
	if !sent {
		return planPut{}, problemPlanLocationRequired
	}
	loc, prob := planString(v, problemPlanLocationInvalid)
	if prob != nil {
		return planPut{}, prob
	}
	if !tenant.ValidAPIExternalRef(loc) {
		return planPut{}, problemPlanLocationInvalid
	}
	out.location = loc

	v, sent = raw[fieldDepartment]
	if !sent {
		return planPut{}, problemPlanDepartmentRequired
	}
	if !bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
		dep, prob := planString(v, problemPlanDepartmentInvalid)
		if prob != nil {
			return planPut{}, prob
		}
		id, ok := departmentID(dep)
		if !ok {
			return planPut{}, problemPlanDepartmentInvalid
		}
		out.department = &id
	}

	v, sent = raw[fieldDates]
	if !sent {
		return planPut{}, problemPlanDatesRequired
	}
	var dates []json.RawMessage
	if bytes.Equal(bytes.TrimSpace(v), []byte("null")) || json.Unmarshal(v, &dates) != nil ||
		len(dates) == 0 || len(dates) > planwire.MaxDates {
		return planPut{}, problemPlanDatesInvalid
	}
	seen := make(map[workweek.Date]bool, len(dates))
	for _, e := range dates {
		s, prob := planString(e, problemPlanDatesInvalid)
		if prob != nil {
			return planPut{}, prob
		}
		d, err := workweek.ParseDate(s)
		if err != nil || d.String() != s || d.Year < 1900 || seen[d] {
			return planPut{}, problemPlanDatesInvalid
		}
		seen[d] = true
		out.dates = append(out.dates, d)
	}
	week := workweek.WeekOf(out.dates[0])
	for _, d := range out.dates {
		if !week.Contains(d) {
			return planPut{}, problemPlanDatesWeek
		}
	}

	v, sent = raw[fieldSlices]
	if !sent {
		return planPut{}, problemPlanSlicesRequired
	}
	var slices []json.RawMessage
	if bytes.Equal(bytes.TrimSpace(v), []byte("null")) || json.Unmarshal(v, &slices) != nil || len(slices) > planwire.MaxSlices {
		return planPut{}, problemPlanSlicesInvalid
	}
	out.slices = make([]shiftplan.Shift, 0, len(slices))
	for _, e := range slices {
		sl, prob := planSlice(e)
		if prob != nil {
			return planPut{}, prob
		}
		out.slices = append(out.slices, sl)
	}
	for _, sl := range out.slices {
		if sl.Start == sl.End {
			return planPut{}, problemPlanStartIsEnd
		}
	}
	return out, nil
}

// planString is one JSON string value; invalid for any other type, problemNotUTF8 for an unpaired surrogate escape.
func planString(v json.RawMessage, invalid *Problem) (string, *Problem) {
	var s string
	if bytes.Equal(bytes.TrimSpace(v), []byte("null")) || json.Unmarshal(v, &s) != nil {
		return "", invalid
	}
	if brokenEscape(v, s) {
		return "", problemNotUTF8
	}
	return s, nil
}

// planSlice is one {"start": "HH:MM", "end": "HH:MM"}: exactly the two keys, once each.
func planSlice(v json.RawMessage) (shiftplan.Shift, *Problem) {
	dec := json.NewDecoder(bytes.NewReader(v))
	raw, duplicate, ok := readObject(dec)
	if !ok || duplicate || len(raw) != 2 {
		return shiftplan.Shift{}, problemPlanSlicesInvalid
	}
	if _, err := dec.Token(); err != io.EOF {
		return shiftplan.Shift{}, problemPlanSlicesInvalid
	}
	clock := func(key string) (shiftplan.Clock, bool) {
		e, sent := raw[key]
		if !sent {
			return 0, false
		}
		var s string
		if json.Unmarshal(e, &s) != nil {
			return 0, false
		}
		c, err := shiftplan.ParseClock(s)
		return c, err == nil
	}
	start, okStart := clock(fieldSliceStart)
	end, okEnd := clock(fieldSliceEnd)
	if !okStart || !okEnd {
		return shiftplan.Shift{}, problemPlanSlicesInvalid
	}
	return shiftplan.Shift{Start: start, End: end}, nil
}

// departmentID reads dep_<uuid> as GET /v1/shifts writes it: the prefix, then a UUID in its canonical lowercase form.
func departmentID(s string) (uuid.UUID, bool) {
	rest, found := strings.CutPrefix(s, departmentIDPrefix)
	if !found {
		return uuid.Nil, false
	}
	id, err := uuid.Parse(rest)
	if err != nil || id == uuid.Nil || id.String() != rest {
		return uuid.Nil, false
	}
	return id, true
}

// planProblem turns a planwire refusal into the API's answer; ok=false for an error that is not one.
func planProblem(err error) (*Problem, bool) {
	var refusal *planwire.Refusal
	if !errors.As(err, &refusal) {
		return nil, false
	}
	switch refusal.Kind {
	case planwire.NotConnected:
		return problemNotFound, true
	case planwire.UnknownUnit:
		return problemPlanUnitUnknown, true
	case planwire.UnitMismatch:
		return problemPlanUnitMismatch, true
	case planwire.WeekBegun:
		return problemPlanWeekBegun, true
	case planwire.SlicesOverlap:
		return problemPlanSlicesOverlap, true
	case planwire.StartIsEnd:
		return problemPlanStartIsEnd, true
	case planwire.UnknownPerson:
		return problemEmployeeNotFound, true
	case planwire.OutsideEmployment:
		return &Problem{Code: CodeValidationFailed, Message: "A date is outside the employee's employment.",
			Details: map[string]any{"field": fieldDates, "reason": reasonOutsideEmploy, detailDate: refusal.Date.String()}}, true
	case planwire.LeaveOnDay:
		return &Problem{Code: CodeValidationFailed,
			Message: "The employee has leave on a date; Taptime keeps the leave, so no shift is written on it.",
			Details: map[string]any{"field": fieldDates, "reason": reasonLeaveOnDay, detailDate: refusal.Date.String()}}, true
	case planwire.ClashesElsewhere:
		// The other unit by its location's reference (null for one with none) and its department's id (null for the
		// location's own unit) -- the ids GET /v1/shifts gives; never the names (they are the panel's sentence).
		var dep, ref any
		if refusal.DepartmentID != nil {
			dep = departmentIDPrefix + refusal.DepartmentID.String()
		}
		if refusal.VenueRef != nil {
			ref = *refusal.VenueRef
		}
		return &Problem{Code: CodeValidationFailed, Message: "A shift overlaps the employee's shift at another unit on a date.",
			Details: map[string]any{"field": fieldSlices, "reason": reasonClashesElsewhere, detailDate: refusal.Date.String(),
				fieldLocation: ref, fieldDepartment: dep}}, true
	}
	// A kind outside the set is no answer this surface knows: a 503, never a guess.
	return nil, false
}

func (s *Surface) putShifts(w http.ResponseWriter, r *http.Request) {
	if s.plan == nil || s.planEntries == nil {
		s.notFound(w, r)
		return
	}
	if !s.employmentOpen(w, r) {
		return
	}
	ref, ok := employeeRef(r, shiftsWriteTail)
	if !ok {
		writeProblem(w, problemEmployeeRef)
		return
	}
	body, prob := readBody(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	in, prob := parseShiftsWriteBody(body)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	p, _ := PrincipalOf(r)
	week := workweek.WeekOf(in.dates[0])
	var done []ledger.PlannedShift
	out, replayed, ok := s.writeWith(w, r, body, func(ctx context.Context, tx pgx.Tx, g *Gate) (apikey.Outcome, error) {
		entry, err := s.plan.WritePlanTx(ctx, tx, p.TenantID, planwire.Write{
			EmployeeRef: ref, LocationRef: in.location, DepartmentID: in.department, Dates: in.dates, Slices: in.slices,
			Act: planwire.Act{CredentialID: *p.Actor(), Via: p.Attribution().Via, ClientID: p.Attribution().ClientID},
		}, func(ctx context.Context) error { return g.Admit(ctx, WriteShiftPlan) })
		if err != nil {
			if prob, refusal := planProblem(err); refusal {
				return apikey.Outcome{}, prob
			}
			return apikey.Outcome{}, err
		}
		got, err := s.planEntries.EntryShiftsTx(ctx, tx, p.TenantID, entry)
		if err != nil {
			return apikey.Outcome{}, err
		}
		done = got
		return apikey.Outcome{Status: http.StatusOK, Ref: &entry}, nil
	}, func(w http.ResponseWriter, r *http.Request, err error) {
		// The commit's refusals (00143's commit-time plan lock, 00178's closure belt) are the domain's answers.
		if prob, refusal := planProblem(s.plan.PlanRefusal(err, week)); refusal {
			writeProblem(w, prob)
			return
		}
		s.planUnavailable(w, r, err)
	})
	if !ok {
		return
	}
	if replayed {
		if out.Ref == nil {
			s.planUnavailable(w, r, errPlanReplayNoEntry)
			return
		}
		got, err := s.planEntries.EntryShifts(r.Context(), p.TenantID, *out.Ref)
		if err != nil {
			s.planUnavailable(w, r, err)
			return
		}
		done = got
	}
	writeJSON(w, http.StatusOK, plannedShiftsOf(done))
}

// errPlanReplayNoEntry: a replayed plan write's ledger row carries no entry id -- the runner's contract broken, a 503.
var errPlanReplayNoEntry = errors.New("api: a replayed plan write carries no entry id")

// planUnavailable answers 503 and logs the failure's class alone (choice 8; CLAUDE.md §7).
func (s *Surface) planUnavailable(w http.ResponseWriter, r *http.Request, err error) {
	s.log.ErrorContext(r.Context(), "api: the shift plan write failed", "class", planFailureClass(err))
	writeProblem(w, problemUnavailable)
}

// planFailureClass is the closed word a failed plan write is logged by.
func planFailureClass(err error) string {
	var pg *pgconn.PgError
	var failure *planwire.Failure
	switch {
	case errors.Is(err, errPlanReplayNoEntry):
		return "replay_without_entry"
	case errors.Is(err, errNoCheckpoint):
		return "no_checkpoint"
	case errors.As(err, &failure):
		return failure.Class
	case errors.Is(err, ledger.ErrShiftShape):
		return "shape"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &pg) && pg.Code == "57014":
		return "statement_bound"
	case errors.Is(err, context.Canceled):
		return "canceled"
	default:
		return "database"
	}
}
