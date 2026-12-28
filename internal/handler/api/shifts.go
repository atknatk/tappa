package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/domain/ledger"
	"github.com/atknatk/tappa/internal/domain/shiftplan"
	"github.com/atknatk/tappa/internal/domain/tenant"
)

// THE SHIFT PLAN (M17-44; docs/plan/m17-ik.md M17-44; ADR 0054 D1):
//
//	GET /v1/shifts?from=YYYY-MM-DD&to=YYYY-MM-DD[&location=<externalRef>][&cursor=shc_…][&limit=…]
//
// The business's LIVE planned slices whose work date is in [from, to] -- the plan as it is at the read
// (ledger.Reader.Shifts). Read-only: nothing is written; open while the business is suspended (§10, a read). No gate:
// every business whose API is open reads (S2). `authoritative` says whose plan of record it is (S7): false on a business
// the operator marked connected to its RMS -- there this is Taptime's copy, to compare with, never to replace the RMS's.
//
// THE QUERY PARAMETERS are /v1/timesheets' rule with one more name: from, to, location, cursor and limit, each at most
// once. from and to are the plan's own calendar days (no zone conversion: a slice belongs to the day it starts), both
// inclusive, at most 31 days. limit counts SLICES, 1..1000, 500 by default. location, when sent, is one venue's
// externalRef (choice 12): empty or outside tenant.ValidAPIExternalRef is 400 with details.parameter location (a query
// parameter the contract refuses -- not 422, which is a body field's or the path's ref); a ref this business does not
// hold is 404 with the employment endpoint's sentence; an inactive venue is a venue (K-20).
//
// THE ANSWER ORDER (choice 10): the credential (401), K-22 (403 api_disabled), the scope (403 insufficient_scope, an
// OAuth token only) -- the chain's -- then the parameters (400, the cursor's FORMAT among them), then the location (404),
// then the cursor's BINDING (400: it needs the resolved venue), then an outage (503). Nothing is guessed.
//
// THE CURSOR is shc_<YYYYMMDD>_<start minute, 4 digits>_<32 hex id>_<binding>: the page's last (work date, start, id)
// and a digest of the business, from, to and the RESOLVED venue's id (the zero uuid without location) -- a cursor of
// another business, range or venue is 400, never a silently different page. Its day is checked against [from, to] and
// its minute against 0..1439 before the venue is resolved (§7: a client's value is sane before the query).
//
// THE IDS: shf_ over the slice's row id -- that VERSION's id (a replace-day writes new rows; match a slice by
// (employee, workDate, start, end, location, department)) -- dep_ over a department's id, emp_ and loc_ as elsewhere.
//
// NEVER ON THE WIRE (choice 2; CLAUDE.md §7, ADR 0047): who wrote the slice and their identity, when it was written, the
// plan's log, a contract or overtime figure, a day's label -- the statements select none and shiftBody has no field for
// one. Neither the location value nor the cursor is ever logged.

// Shifts is the shift plan's reader (*ledger.Reader), declared at the consumer (§7).
type Shifts interface {
	Shifts(ctx context.Context, tenantID uuid.UUID, q ledger.ShiftsQuery) (ledger.ShiftsPage, error)
}

var _ Shifts = (*ledger.Reader)(nil)

const (
	shiftsPath         = "/shifts"
	shiftsCursorPrefix = "shc_"
	shiftIDPrefix      = "shf_"
	departmentIDPrefix = "dep_"
	paramLocation      = "location"
	// shiftsCursorDay is the cursor's work date: eight digits, no separator.
	shiftsCursorDay = "20060102"
)

var shiftsParameters = []string{paramFrom, paramTo, paramLocation, fieldCursor, paramLimit}

var (
	problemShiftsParameter = &Problem{Code: CodeInvalidRequest,
		Message: "This endpoint takes the query parameters from, to, location, cursor and limit only, each at most once, in a well-formed query string.",
		Details: map[string]any{"allowed": shiftsParameters}}
	problemShiftsRange = &Problem{Code: CodeInvalidRequest,
		Message: "from and to are both required: two calendar dates (YYYY-MM-DD) of the plan, both inclusive, to on or after from and at most 31 days in all.",
		Details: map[string]any{"parameters": []string{paramFrom, paramTo}, "maxDays": ledger.ShiftsMaxDays}}
	problemShiftsLocation = &Problem{Code: CodeInvalidRequest,
		Message: "location must be a location reference: 1 to 64 characters of A-Z, a-z, 0-9, '.', '_', '~' and '-', starting with a letter or a digit.",
		Details: map[string]any{"parameter": paramLocation}}
	problemShiftsCursor = &Problem{Code: CodeInvalidRequest,
		Message: "cursor must be the nextCursor of an earlier page of this business's shift plan, sent with the same from, to and location.",
		Details: map[string]any{"parameter": fieldCursor}}
)

// errShiftsPageIncomplete is a page the reader returned without its zone, or with more rows but no next cursor: the
// reader's contract broken, a 503.
var errShiftsPageIncomplete = errors.New("api: the shift plan page has no zone or no next cursor")

// errShiftsCursorBinding is the cursor's binding refused once the venue is resolved (ShiftsQuery.Admit's error).
var errShiftsCursorBinding = errors.New("api: the cursor was issued for another walk")

// shiftsRequest is a parsed query string. bind is the cursor's binding, checked once the venue is resolved.
type shiftsRequest struct {
	from, to ledger.Date
	location *string
	limit    int
	after    *ledger.ShiftsCursor
	bind     string
}

// shiftsBinding is the digest a cursor carries of the walk it was issued for: the business, the range and the resolved
// venue (uuid.Nil for the whole business).
func shiftsBinding(tenantID uuid.UUID, from, to ledger.Date, location uuid.UUID) string {
	sum := sha256.Sum256([]byte("tappa/v1-shifts\x00" + tenantID.String() + "\x00" + from.String() + "\x00" + to.String() +
		"\x00" + location.String()))
	return hex.EncodeToString(sum[:8])
}

func formatShiftsCursor(c ledger.ShiftsCursor, bind string) string {
	day := fmt.Sprintf("%04d%02d%02d", c.WorkDate.Year, int(c.WorkDate.Month), c.WorkDate.Day)
	return shiftsCursorPrefix + day + "_" + fmt.Sprintf("%04d", int(c.Start)) + "_" + hex.EncodeToString(c.ID[:]) + "_" + bind
}

// lowerHex reports whether s is exactly n lower-case hexadecimal digits.
func lowerHex(s string, n int) bool {
	if len(s) != n {
		return false
	}
	for i := 0; i < len(s); i++ {
		if (s[i] < '0' || s[i] > '9') && (s[i] < 'a' || s[i] > 'f') {
			return false
		}
	}
	return true
}

// parseShiftsCursor reads shc_<YYYYMMDD>_<0000..1439>_<32 lower-case hex>_<16 lower-case hex>: its FORMAT only -- the
// day a real one, the minute a time of day. Whether the day is in the range is shiftsQuery's; the binding is checked
// after the venue is resolved.
func parseShiftsCursor(v string) (ledger.ShiftsCursor, string, bool) {
	rest, ok := strings.CutPrefix(v, shiftsCursorPrefix)
	if !ok {
		return ledger.ShiftsCursor{}, "", false
	}
	parts := strings.Split(rest, "_")
	if len(parts) != 4 || len(parts[0]) != 8 || len(parts[1]) != 4 || !lowerHex(parts[2], 32) || !lowerHex(parts[3], 16) {
		return ledger.ShiftsCursor{}, "", false
	}
	for _, s := range parts[:2] {
		for i := 0; i < len(s); i++ {
			if s[i] < '0' || s[i] > '9' {
				return ledger.ShiftsCursor{}, "", false
			}
		}
	}
	t, err := time.Parse(shiftsCursorDay, parts[0])
	if err != nil || t.Format(shiftsCursorDay) != parts[0] {
		return ledger.ShiftsCursor{}, "", false
	}
	minute := int(parts[1][0]-'0')*1000 + int(parts[1][1]-'0')*100 + int(parts[1][2]-'0')*10 + int(parts[1][3]-'0')
	start, err := shiftplan.ClockAt(minute)
	if err != nil {
		return ledger.ShiftsCursor{}, "", false
	}
	raw, err := hex.DecodeString(parts[2])
	if err != nil {
		return ledger.ShiftsCursor{}, "", false
	}
	id, err := uuid.FromBytes(raw)
	if err != nil {
		return ledger.ShiftsCursor{}, "", false
	}
	return ledger.ShiftsCursor{WorkDate: ledger.Date{Year: t.Year(), Month: t.Month(), Day: t.Day()}, Start: start, ID: id}, parts[3], true
}

// shiftsQuery reads the query string under the rule above: every 400 of the answer order's step 4.
func shiftsQuery(r *http.Request) (shiftsRequest, *Problem) {
	var req shiftsRequest
	q, prob := readQuery(r, shiftsParameters, problemShiftsParameter)
	if prob != nil {
		return req, prob
	}
	f, okF := q[paramFrom]
	t, okT := q[paramTo]
	if !okF || !okT {
		return req, problemShiftsRange
	}
	from, okF := parseLocalDate(f[0])
	to, okT := parseLocalDate(t[0])
	if !okF || !okT {
		return req, problemShiftsRange
	}
	if n := ledger.DaysBetween(from, to) + 1; n < 1 || n > ledger.ShiftsMaxDays {
		return req, problemShiftsRange
	}
	req.from, req.to = from, to
	if req.limit, prob = parseLimit(q); prob != nil {
		return req, prob
	}
	if c, present := q[fieldCursor]; present {
		after, bind, ok := parseShiftsCursor(c[0])
		if !ok || after.WorkDate.Before(from) || after.WorkDate.After(to) {
			return req, problemShiftsCursor
		}
		req.after, req.bind = &after, bind
	}
	if l, present := q[paramLocation]; present {
		if !tenant.ValidAPIExternalRef(l[0]) {
			return req, problemShiftsLocation
		}
		ref := l[0]
		req.location = &ref
	}
	return req, nil
}

// The wire shapes.
type (
	shiftEmployeeBody struct {
		ID           string  `json:"id"`
		ExternalRef  *string `json:"externalRef"`
		EmployeeCode *string `json:"employeeCode"`
	}
	shiftLocationBody struct {
		ID          string  `json:"id"`
		ExternalRef *string `json:"externalRef"`
		Name        string  `json:"name"`
	}
	shiftDepartmentBody struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	shiftBody struct {
		ID          string               `json:"id"`
		Employee    shiftEmployeeBody    `json:"employee"`
		Location    shiftLocationBody    `json:"location"`
		Department  *shiftDepartmentBody `json:"department"`
		WorkDate    string               `json:"workDate"`
		Start       string               `json:"start"`
		End         string               `json:"end"`
		EndsNextDay bool                 `json:"endsNextDay"`
		StartsAt    time.Time            `json:"startsAt"`
		EndsAt      time.Time            `json:"endsAt"`
	}
	shiftsPage struct {
		Authoritative bool                `json:"authoritative"`
		Period        timesheetPeriodBody `json:"period"`
		Data          []shiftBody         `json:"data"`
		HasMore       bool                `json:"hasMore"`
		NextCursor    *string             `json:"nextCursor"`
	}
)

// shiftOf builds one slice's answer, field by field. Instants are UTC on the wire, as the feed's are.
func shiftOf(s ledger.PlannedShift) shiftBody {
	out := shiftBody{
		ID: shiftIDPrefix + s.ID.String(),
		Employee: shiftEmployeeBody{ID: employeeIDPrefix + s.Employee.ID.String(), ExternalRef: s.Employee.ExternalRef,
			EmployeeCode: s.Employee.EmployeeCode},
		Location: shiftLocationBody{ID: locationIDPrefix + s.Location.ID.String(), ExternalRef: s.Location.ExternalRef, Name: s.Location.Name},
		WorkDate: s.WorkDate.String(), Start: s.Start.String(), End: s.End.String(), EndsNextDay: s.EndsNextDay,
		StartsAt: s.StartsAt.UTC(), EndsAt: s.EndsAt.UTC(),
	}
	if s.Department != nil {
		out.Department = &shiftDepartmentBody{ID: departmentIDPrefix + s.Department.ID.String(), Name: s.Department.Name}
	}
	return out
}

func (s *Surface) listShifts(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalOf(r)
	req, prob := shiftsQuery(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	page, err := s.shifts.Shifts(r.Context(), p.TenantID, ledger.ShiftsQuery{From: req.from, To: req.to, LocationRef: req.location,
		After: req.after, Limit: req.limit, Bound: tenant.APIReadTimeout,
		Admit: func(location uuid.UUID) error {
			if req.after != nil && req.bind != shiftsBinding(p.TenantID, req.from, req.to, location) {
				return errShiftsCursorBinding
			}
			return nil
		}})
	switch {
	case errors.Is(err, ledger.ErrShiftsLocationUnknown):
		writeProblem(w, problemLocationNotFound)
		return
	case errors.Is(err, errShiftsCursorBinding):
		writeProblem(w, problemShiftsCursor)
		return
	case errors.Is(err, ledger.ErrTimesheetRange):
		// Unreachable: the range was checked above with the same arithmetic. Answered as the refusal it is rather than
		// as an outage, should the two ever part.
		writeProblem(w, problemShiftsRange)
		return
	case err != nil:
		s.shiftsUnavailable(w, r, err)
		return
	}
	// Never a guess (choice 10.7): the reader always names the zone and, on a page with more, the next cursor. A page
	// without them is a broken read, answered as one -- not as UTC instants or as a walk that silently ends.
	if page.Zone == nil || (page.HasMore && page.Next == nil) {
		s.shiftsUnavailable(w, r, errShiftsPageIncomplete)
		return
	}
	out := shiftsPage{
		Authoritative: page.Authoritative,
		Period:        timesheetPeriodBody{From: req.from.String(), To: req.to.String(), TimeZone: page.Zone.String()},
		HasMore:       page.HasMore, Data: make([]shiftBody, 0, len(page.Shifts)),
	}
	for _, sh := range page.Shifts {
		out.Data = append(out.Data, shiftOf(sh))
	}
	if page.HasMore {
		// nextCursor is set exactly when hasMore is (the directory's rule).
		c := formatShiftsCursor(*page.Next, shiftsBinding(p.TenantID, req.from, req.to, page.Location))
		out.NextCursor = &c
	}
	writeJSON(w, http.StatusOK, out)
}

// shiftsUnavailable answers 503 and logs the failure by a closed class, never by its text: a database error's message
// may quote a value of the business's (a zone name, a row's field), and the plan's read leaves nothing of it in a log.
func (s *Surface) shiftsUnavailable(w http.ResponseWriter, r *http.Request, err error) {
	s.log.ErrorContext(r.Context(), "api: reading the shift plan failed", "class", shiftsFailureClass(err))
	writeProblem(w, problemUnavailable)
}

// shiftsFailureClass is the closed word a failed shift plan read is logged by.
func shiftsFailureClass(err error) string {
	var pg *pgconn.PgError
	switch {
	case errors.Is(err, errShiftsPageIncomplete):
		return "page_incomplete"
	case errors.Is(err, ledger.ErrShiftShape):
		return "shape"
	case errors.Is(err, ledger.ErrShiftsUnbounded):
		return "unbounded"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &pg) && pg.Code == "57014":
		return "statement_bound"
	case errors.Is(err, context.Canceled):
		return "canceled"
	default:
		return "database"
	}
}
