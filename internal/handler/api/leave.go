package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/domain/leave"
	"github.com/atknatk/tappa/internal/domain/ledger"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/punchwire"
)

// THE APPROVED LEAVE (M17-45; docs/plan/m17-ik.md M17-45; ADR 0054 D2 (a)):
//
//	GET /v1/leave?from=YYYY-MM-DD&to=YYYY-MM-DD[&cursor=lvr_…][&limit=…]
//
// The business's leave records that reached approval and touch the calendar days [from, to], each with its class (rest,
// unpaid or paid -- never the type), its dates and its status AS IT IS AT THE READ: approved, or cancelled after its
// approval with the cancellation's instant (leave.Service.ApprovedForAPI). The connected system reads its pay period,
// matches records by id and takes each one's status from its latest read. Read-only: nothing is written, no audit row;
// open while the business is suspended (ADR 0028 §10, a read; choice 10).
//
// THE SCOPE (choice 9): leave:read alone opens it to an OAuth token (routeScopes) -- a scope of its own, which migration
// 00175 put in the closed set; the scope waits for the USER's approval of its consent sentence (oauth's
// pendingUserApproval), so no app is granted it yet. An API key passes without a scope (Full): the named cost that every
// existing key of a connected business reads the approved leave without a new consent.
//
// THE GATE IS M17-43'S (choice 1): only a business the operator marked connected to its RMS (tenant.Staff's
// EmploymentOpen, the domain reader; not the handler's employmentOpen, which answers the unknown-route bytes). A closed
// business answers 404 not_found with its own sentence whatever its query -- never an empty 200, which would read as
// "no approved leave".
//
// THE ANSWER ORDER (choice 11, M17-53 choice 8): the credential (401), K-22 (403 api_disabled), the scope (403) -- the
// chain's -- then the gate (404), then the parameters (400), then the read (503 on any failure, a class the read does
// not know included).
//
// THE QUERY PARAMETERS are /v1/manual-records' rule: from, to, cursor and limit, each at most once; from and to both
// required, calendar days, both inclusive, at most 31 days. limit counts RECORDS, 1..1000, 500 by default.
//
// THE CURSOR is lvr_<start date>_<id>_<binding>: the page's last (start_date, id) and a digest of the business, from and
// to -- a cursor of another business or another range is 400. Its date is checked against the range's walk ([from -
// 365 days, to]) before it reaches the statement (CLAUDE.md §7).
//
// NEVER ON THE WIRE (choice 4): the type, the approval's instant, a reason, a note, the writer's, approver's or
// canceller's ids, the unit, a counter, a personal field. leaveBody has no field for any of them. NEVER IN THE LOG
// (choice 14): the type, the class, a date, a person -- a failure logs its closed class alone.

// Leave is the approved leave's reader (*leave.Service), declared at the consumer (§7).
type Leave interface {
	ApprovedForAPI(ctx context.Context, tenantID uuid.UUID, q leave.APIQuery) (leave.APIPage, error)
}

var _ Leave = (*leave.Service)(nil)

const (
	leavePath         = "/leave"
	leaveCursorPrefix = "lvr_"
	// leaveIDPrefix is a listed record's external id prefix (K-8's emp_/loc_ pattern).
	leaveIDPrefix = "lve_"
)

var leaveParameters = []string{paramFrom, paramTo, fieldCursor, paramLimit}

var (
	problemLeaveClosed = &Problem{Code: CodeNotFound,
		Message: "Leave is not opened for this business."}
	problemLeaveParameter = &Problem{Code: CodeInvalidRequest,
		Message: "This endpoint takes the query parameters from, to, cursor and limit only, each at most once, in a well-formed query string.",
		Details: map[string]any{"allowed": leaveParameters}}
	problemLeaveRange = &Problem{Code: CodeInvalidRequest,
		Message: "from and to are both required: two calendar dates (YYYY-MM-DD), both inclusive, to on or after from and at most 31 days in all.",
		Details: map[string]any{"parameters": []string{paramFrom, paramTo}, "maxDays": leave.APIMaxDays}}
	problemLeaveCursor = &Problem{Code: CodeInvalidRequest,
		Message: "cursor must be the nextCursor of an earlier page of this business's leave, sent with the same from and to.",
		Details: map[string]any{"parameter": fieldCursor}}
)

// leaveRequest is a parsed query string.
type leaveRequest struct {
	from, to ledger.Date
	limit    int
	after    *leave.APICursor
}

// leaveBinding is the digest a cursor carries of the walk it was issued for: the business and the range.
// Unkeyed, as timesheetBinding (timesheets.go) and manualRecordsBinding are: the business read is the principal's,
// never the cursor's, so a forged binding can at most skip within the caller's own list (security audit, part 1).
func leaveBinding(tenantID uuid.UUID, from, to ledger.Date) string {
	sum := sha256.Sum256([]byte("tappa/v1-leave\x00" + tenantID.String() + "\x00" + from.String() + "\x00" + to.String()))
	return hex.EncodeToString(sum[:8])
}

func formatLeaveCursor(c leave.APICursor, bind string) string {
	return leaveCursorPrefix + c.Start.String() + "_" + c.ID.String() + "_" + bind
}

// parseLeaveCursor reads lvr_<canonical YYYY-MM-DD>_<canonical uuid>_<16 lower-case hex>.
func parseLeaveCursor(v string) (leave.APICursor, string, bool) {
	rest, ok := strings.CutPrefix(v, leaveCursorPrefix)
	if !ok {
		return leave.APICursor{}, "", false
	}
	parts := strings.Split(rest, "_")
	if len(parts) != 3 || len(parts[2]) != 16 || strings.ToLower(parts[2]) != parts[2] {
		return leave.APICursor{}, "", false
	}
	if _, err := hex.DecodeString(parts[2]); err != nil {
		return leave.APICursor{}, "", false
	}
	start, ok := parseLocalDate(parts[0])
	if !ok || start.String() != parts[0] {
		return leave.APICursor{}, "", false
	}
	id, err := uuid.Parse(parts[1])
	// The canonical text alone: uuid.Parse also takes braces, a urn: prefix, upper case and no hyphens.
	if err != nil || id.String() != parts[1] {
		return leave.APICursor{}, "", false
	}
	return leave.APICursor{Start: start, ID: id}, parts[2], true
}

// leaveQuery reads the query string under the rule above.
func leaveQuery(r *http.Request, tenantID uuid.UUID) (leaveRequest, *Problem) {
	var req leaveRequest
	q, prob := readQuery(r, leaveParameters, problemLeaveParameter)
	if prob != nil {
		return req, prob
	}
	f, okF := q[paramFrom]
	t, okT := q[paramTo]
	if !okF || !okT {
		return req, problemLeaveRange
	}
	from, okF := parseLocalDate(f[0])
	to, okT := parseLocalDate(t[0])
	if !okF || !okT {
		return req, problemLeaveRange
	}
	if n := ledger.DaysBetween(from, to) + 1; n < 1 || n > leave.APIMaxDays {
		return req, problemLeaveRange
	}
	req.from, req.to = from, to
	if req.limit, prob = parseLimit(q); prob != nil {
		return req, prob
	}
	if c, present := q[fieldCursor]; present {
		after, bind, ok := parseLeaveCursor(c[0])
		if !ok || bind != leaveBinding(tenantID, from, to) || !leave.InAPIWalk(after.Start, from, to) {
			return req, problemLeaveCursor
		}
		req.after = &after
	}
	return req, nil
}

// The wire shapes.
type (
	leaveEmployeeBody struct {
		ID           string  `json:"id"`
		ExternalRef  *string `json:"externalRef"`
		EmployeeCode *string `json:"employeeCode"`
	}
	leaveBody struct {
		ID          string            `json:"id"`
		Employee    leaveEmployeeBody `json:"employee"`
		From        string            `json:"from"`
		Through     string            `json:"through"`
		Class       string            `json:"class"`
		Status      string            `json:"status"`
		CancelledAt *time.Time        `json:"cancelledAt"`
	}
	leavePage struct {
		Data       []leaveBody `json:"data"`
		NextCursor *string     `json:"nextCursor"`
		HasMore    bool        `json:"hasMore"`
	}
)

// leaveOf builds one record's answer, field by field. The instant is UTC on the wire, as the feed's are.
func leaveOf(e leave.APIEntry) leaveBody {
	out := leaveBody{
		ID: leaveIDPrefix + e.ID.String(),
		Employee: leaveEmployeeBody{ID: punchwire.EmployeeIDPrefix + e.Employee.ID.String(), ExternalRef: e.Employee.ExternalRef,
			EmployeeCode: e.Employee.EmployeeCode},
		From: e.From.String(), Through: e.Through.String(), Class: string(e.Class), Status: string(e.Status),
	}
	if e.CancelledAt != nil {
		at := e.CancelledAt.UTC()
		out.CancelledAt = &at
	}
	return out
}

func (s *Surface) listLeave(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalOf(r)
	if s.employment == nil || s.leaves == nil {
		writeProblem(w, problemLeaveClosed)
		return
	}
	open, err := s.employment.EmploymentOpen(r.Context(), p.TenantID)
	switch {
	case err != nil:
		s.leaveUnavailable(w, r, "api: reading whether leave is open failed", err)
		return
	case !open:
		writeProblem(w, problemLeaveClosed)
		return
	}
	req, prob := leaveQuery(r, p.TenantID)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	page, err := s.leaves.ApprovedForAPI(r.Context(), p.TenantID, leave.APIQuery{From: req.from, To: req.to,
		After: req.after, Limit: req.limit, Bound: tenant.APIReadTimeout})
	switch {
	case errors.Is(err, leave.ErrAPIRange):
		// Unreachable: the range and the cursor were checked above with the same arithmetic. Answered as the refusal
		// it is rather than as an outage, should the two ever part.
		writeProblem(w, problemLeaveRange)
		return
	case err != nil:
		// An unknown class included: its closed class names no code, type, person or date (choice 4, 14).
		s.leaveUnavailable(w, r, "api: reading the approved leave failed", err)
		return
	}
	out := leavePage{HasMore: page.HasMore, Data: make([]leaveBody, 0, len(page.Entries))}
	for _, e := range page.Entries {
		out.Data = append(out.Data, leaveOf(e))
	}
	if page.HasMore && page.Next != nil {
		c := formatLeaveCursor(*page.Next, leaveBinding(p.TenantID, req.from, req.to))
		out.NextCursor = &c
	} else {
		// nextCursor is set exactly when hasMore is (the directory's rule).
		out.HasMore = false
	}
	writeJSON(w, http.StatusOK, out)
}

// leaveUnavailable answers 503 and logs the failure by a closed class, never by its text (choice 14; M17-44's
// shiftsUnavailable): a database error's message may quote a value of the business's, and the leave read leaves no type,
// class, date or person in a log.
func (s *Surface) leaveUnavailable(w http.ResponseWriter, r *http.Request, msg string, err error) {
	s.log.ErrorContext(r.Context(), msg, "class", leaveFailureClass(err))
	writeProblem(w, problemUnavailable)
}

// leaveFailureClass is the closed word a failed leave read is logged by.
func leaveFailureClass(err error) string {
	var pg *pgconn.PgError
	switch {
	case errors.Is(err, leave.ErrAPIUnknownClass):
		return "unknown_class"
	case errors.Is(err, leave.ErrAPIUnbounded):
		return "unbounded"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &pg) && pg.Code == "57014":
		return "statement_bound"
	case errors.Is(err, context.Canceled):
		return "canceled"
	default:
		return "database"
	}
}
