package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/ledger"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/punchwire"
)

// THE MANUAL RECORDS (M17-53; docs/plan/m17-ik.md M17-53; ADR 0054 K-6 (b)):
//
//	GET /v1/manual-records?from=YYYY-MM-DD&to=YYYY-MM-DD[&cursor=mnl_…][&limit=…]
//
// The records the business's managers entered by hand whose instant falls on the local calendar days [from, to], each
// with its status AS IT IS AT THE READ (ledger.Reader.ManualRecords): counted, awaiting, rejected or voided, and whether
// an approved claim wrote it. The feed carries no manual record (guide §6.1); this period read is how a correction made
// in Taptime reaches the connected system, which matches records by id and takes each one's status from its latest
// read. Read-only: nothing is written; open while the business is suspended (§10, a read).
//
// THE QUERY PARAMETERS are /v1/timesheets' rule exactly: from, to, cursor and limit, each at most once; from and to both
// required, local calendar days in the business's time zone, both inclusive, at most 31 days. limit counts RECORDS,
// 1..1000, 500 by default.
//
// THE ANSWER ORDER (choice 8): the credential (401), K-22 (403 api_disabled), the scope (403 insufficient_scope, an
// OAuth token only) -- the chain's -- then M17-46's switch (404), then the parameters (400). A closed business answers
// the same 404 whatever its query (ledger.Reader.ManualRecordsOpen on a malformed one), never an empty 200: an empty
// page would read as "no manual records".
//
// THE CURSOR is mnl_<punchTime µs>_<id>_<binding>: the page's last (occurred_at, id) and a digest of the business, from
// and to -- a cursor of another business or another range is 400, never a silently different page. Its instant is
// checked against the range's days before it reaches the statement (§7: a client's timestamp is sane before the query).
//
// THE ID is punchwire's pch_ over the record's transaction id: a manual record is a transactions row, the id the feed
// gives a punch.
//
// NEVER ON THE WIRE (choice 2; CLAUDE.md §7, ADR 0047): a note, a void's reason, a review's note, the writer and the
// writer's identity, a trust score, the raw verdict -- the statement selects none and manualRecordBody has no field
// for one. An OAuth token's read leaves the records written at a holding peer's venue out (OA-4).

// ManualRecords is the manual records' reader (*ledger.Reader), declared at the consumer (§7).
type ManualRecords interface {
	ManualRecordsOpen(ctx context.Context, tenantID uuid.UUID, bound time.Duration) (bool, error)
	ManualRecords(ctx context.Context, tenantID uuid.UUID, q ledger.ManualRecordsQuery) (ledger.ManualRecordsPage, error)
}

var _ ManualRecords = (*ledger.Reader)(nil)

const (
	manualRecordsPath         = "/manual-records"
	manualRecordsCursorPrefix = "mnl_"
)

// manualRecordsCursorSlack is how far a cursor's instant may lie outside the range's days measured in UTC: a zone is
// at most fourteen hours from UTC, so a record of the range is always inside it, and a cursor outside it names no
// position this walk can have issued.
const manualRecordsCursorSlack = 48 * time.Hour

var manualRecordsParameters = []string{paramFrom, paramTo, fieldCursor, paramLimit}

var (
	problemManualRecordsClosed = &Problem{Code: CodeNotFound,
		Message: "Manual records are not opened for this business."}
	problemManualRecordsParameter = &Problem{Code: CodeInvalidRequest,
		Message: "This endpoint takes the query parameters from, to, cursor and limit only, each at most once, in a well-formed query string.",
		Details: map[string]any{"allowed": manualRecordsParameters}}
	problemManualRecordsRange = &Problem{Code: CodeInvalidRequest,
		Message: "from and to are both required: two calendar dates (YYYY-MM-DD) in the business's time zone, both inclusive, to on or after from and at most 31 days in all.",
		Details: map[string]any{"parameters": []string{paramFrom, paramTo}, "maxDays": ledger.ManualRecordsMaxDays}}
	problemManualRecordsCursor = &Problem{Code: CodeInvalidRequest,
		Message: "cursor must be the nextCursor of an earlier page of this business's manual records, sent with the same from and to.",
		Details: map[string]any{"parameter": fieldCursor}}
)

// manualRecordsRequest is a parsed query string.
type manualRecordsRequest struct {
	from, to ledger.Date
	limit    int
	after    *ledger.ManualRecordsCursor
}

// manualRecordsBinding is the digest a cursor carries of the walk it was issued for: the business and the range.
func manualRecordsBinding(tenantID uuid.UUID, from, to ledger.Date) string {
	sum := sha256.Sum256([]byte("tappa/v1-manual-records\x00" + tenantID.String() + "\x00" + from.String() + "\x00" + to.String()))
	return hex.EncodeToString(sum[:8])
}

func formatManualRecordsCursor(c ledger.ManualRecordsCursor, bind string) string {
	return manualRecordsCursorPrefix + strconv.FormatInt(c.OccurredAt.UnixMicro(), 10) + "_" + c.ID.String() + "_" + bind
}

// parseManualRecordsCursor reads mnl_<canonical decimal µs>_<canonical uuid>_<16 lower-case hex>.
func parseManualRecordsCursor(v string) (ledger.ManualRecordsCursor, string, bool) {
	rest, ok := strings.CutPrefix(v, manualRecordsCursorPrefix)
	if !ok {
		return ledger.ManualRecordsCursor{}, "", false
	}
	parts := strings.Split(rest, "_")
	if len(parts) != 3 || len(parts[2]) != 16 || strings.ToLower(parts[2]) != parts[2] {
		return ledger.ManualRecordsCursor{}, "", false
	}
	if _, err := hex.DecodeString(parts[2]); err != nil {
		return ledger.ManualRecordsCursor{}, "", false
	}
	micros, ok := canonicalInt(parts[0], true)
	if !ok {
		return ledger.ManualRecordsCursor{}, "", false
	}
	id, err := uuid.Parse(parts[1])
	// The canonical text alone: uuid.Parse also takes braces, a urn: prefix, upper case and no hyphens.
	if err != nil || id.String() != parts[1] {
		return ledger.ManualRecordsCursor{}, "", false
	}
	return ledger.ManualRecordsCursor{OccurredAt: time.UnixMicro(micros).UTC(), ID: id}, parts[2], true
}

// inManualRecordsWalk reports whether a cursor's instant can be a position of the range's walk: within the range's days
// taken in UTC, widened by manualRecordsCursorSlack on each side.
func inManualRecordsWalk(at time.Time, from, to ledger.Date) bool {
	lo := time.Date(from.Year, from.Month, from.Day, 0, 0, 0, 0, time.UTC).Add(-manualRecordsCursorSlack)
	hi := time.Date(to.Year, to.Month, to.Day, 0, 0, 0, 0, time.UTC).AddDate(0, 0, 1).Add(manualRecordsCursorSlack)
	return !at.Before(lo) && at.Before(hi)
}

// manualRecordsQuery reads the query string under the rule above.
func manualRecordsQuery(r *http.Request, tenantID uuid.UUID) (manualRecordsRequest, *Problem) {
	var req manualRecordsRequest
	q, prob := readQuery(r, manualRecordsParameters, problemManualRecordsParameter)
	if prob != nil {
		return req, prob
	}
	f, okF := q[paramFrom]
	t, okT := q[paramTo]
	if !okF || !okT {
		return req, problemManualRecordsRange
	}
	from, okF := parseLocalDate(f[0])
	to, okT := parseLocalDate(t[0])
	if !okF || !okT {
		return req, problemManualRecordsRange
	}
	if n := ledger.DaysBetween(from, to) + 1; n < 1 || n > ledger.ManualRecordsMaxDays {
		return req, problemManualRecordsRange
	}
	req.from, req.to = from, to
	if req.limit, prob = parseLimit(q); prob != nil {
		return req, prob
	}
	if c, present := q[fieldCursor]; present {
		after, bind, ok := parseManualRecordsCursor(c[0])
		if !ok || bind != manualRecordsBinding(tenantID, from, to) || !inManualRecordsWalk(after.OccurredAt, from, to) {
			return req, problemManualRecordsCursor
		}
		req.after = &after
	}
	return req, nil
}

// The wire shapes.
type (
	manualRecordEmployeeBody struct {
		ID           string  `json:"id"`
		ExternalRef  *string `json:"externalRef"`
		EmployeeCode *string `json:"employeeCode"`
	}
	manualRecordLocationBody struct {
		ID          *string `json:"id"`
		ExternalRef *string `json:"externalRef"`
		Name        *string `json:"name"`
	}
	manualRecordBody struct {
		ID         string                   `json:"id"`
		Employee   manualRecordEmployeeBody `json:"employee"`
		Location   manualRecordLocationBody `json:"location"`
		Direction  string                   `json:"direction"`
		PunchTime  time.Time                `json:"punchTime"`
		RecordedAt time.Time                `json:"recordedAt"`
		Status     string                   `json:"status"`
		FromClaim  bool                     `json:"fromClaim"`
	}
	manualRecordsPage struct {
		Period     timesheetPeriodBody `json:"period"`
		Data       []manualRecordBody  `json:"data"`
		NextCursor *string             `json:"nextCursor"`
		HasMore    bool                `json:"hasMore"`
	}
)

// manualRecordOf builds one record's answer, field by field. Instants are UTC on the wire, as the feed's are.
func manualRecordOf(m ledger.ManualRecord) manualRecordBody {
	out := manualRecordBody{
		ID: punchwire.PunchIDPrefix + m.ID.String(),
		Employee: manualRecordEmployeeBody{ID: punchwire.EmployeeIDPrefix + m.Employee.ID.String(), ExternalRef: m.Employee.ExternalRef,
			EmployeeCode: m.Employee.EmployeeCode},
		Location:  manualRecordLocationBody{ExternalRef: m.Location.ExternalRef, Name: m.Location.Name},
		Direction: m.Direction, PunchTime: m.PunchTime.UTC(), RecordedAt: m.RecordedAt.UTC(),
		Status: string(m.Status), FromClaim: m.FromClaim,
	}
	if m.Location.ID != nil {
		id := punchwire.LocationIDPrefix + m.Location.ID.String()
		out.Location.ID = &id
	}
	return out
}

func (s *Surface) listManualRecords(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalOf(r)
	if s.manual == nil {
		writeProblem(w, problemManualRecordsClosed)
		return
	}
	req, prob := manualRecordsQuery(r, p.TenantID)
	if prob != nil {
		open, err := s.manual.ManualRecordsOpen(r.Context(), p.TenantID, tenant.APIReadTimeout)
		switch {
		case err != nil:
			s.unavailable(w, r, "reading the manual records' switch failed", err)
		case !open:
			writeProblem(w, problemManualRecordsClosed)
		default:
			writeProblem(w, prob)
		}
		return
	}
	page, err := s.manual.ManualRecords(r.Context(), p.TenantID, ledger.ManualRecordsQuery{From: req.from, To: req.to,
		After: req.after, Limit: req.limit, OwnOnly: p.OwnOnly(), Bound: tenant.APIReadTimeout})
	switch {
	case errors.Is(err, ledger.ErrManualRecordsClosed):
		writeProblem(w, problemManualRecordsClosed)
		return
	case errors.Is(err, ledger.ErrTimesheetRange):
		// Unreachable: the range was checked above with the same arithmetic. Answered as the refusal it is rather than
		// as an outage, should the two ever part.
		writeProblem(w, problemManualRecordsRange)
		return
	case err != nil:
		s.unavailable(w, r, "reading the manual records failed", err)
		return
	}
	zone := page.Zone
	if zone == nil {
		zone = time.UTC
	}
	out := manualRecordsPage{
		Period:  timesheetPeriodBody{From: req.from.String(), To: req.to.String(), TimeZone: zone.String()},
		HasMore: page.HasMore, Data: make([]manualRecordBody, 0, len(page.Records)),
	}
	for _, m := range page.Records {
		out.Data = append(out.Data, manualRecordOf(m))
	}
	if page.HasMore && page.Next != nil {
		c := formatManualRecordsCursor(*page.Next, manualRecordsBinding(p.TenantID, req.from, req.to))
		out.NextCursor = &c
	} else {
		// nextCursor is set exactly when hasMore is (the directory's rule).
		out.HasMore = false
	}
	writeJSON(w, http.StatusOK, out)
}
