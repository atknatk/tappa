package api

// leave_test.go -- GET /v1/leave without a database (M17-45 Kabul 1, 3, 5): the item's keys are the card's and nothing it
// keeps off the wire is on it; the cursor's shape and binding; the query string's refusals; the answer order (the gate's
// 404 before the parameters' 400); a read that cannot complete -- an unknown class included -- is the whole read's 503
// and its log carries no type, class, date or person; and the route is NOT on the shipped surface before 00175 (card
// choice 9). The handler is reached through the test-only routes (withTestRoutes), past the real chain. The read against
// a real database is internal/domain/leave's api_db_test.go.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/leave"
	"github.com/atknatk/tappa/internal/domain/ledger"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/oauth"
)

// leaveGate is the employment domain's gate alone (tenant.Staff's EmploymentOpen); the sub-resource's other methods are
// never reached by GET /v1/leave.
type leaveGate struct {
	Employment
	open bool
	err  error
}

func (g leaveGate) EmploymentOpen(context.Context, uuid.UUID) (bool, error) { return g.open, g.err }

// fakeLeave is the read: it answers page or err and records the query it was asked.
type fakeLeave struct {
	page   leave.APIPage
	err    error
	calls  int
	tenant uuid.UUID
	asked  leave.APIQuery
}

func (f *fakeLeave) ApprovedForAPI(_ context.Context, tenantID uuid.UUID, q leave.APIQuery) (leave.APIPage, error) {
	f.calls++
	f.tenant, f.asked = tenantID, q
	return f.page, f.err
}

// leaveRig is a rig on the shipped surface (GET /v1/leave is mounted since 00175), the key's business tenantID.
func leaveRig(t *testing.T, tenantID uuid.UUID, gate Employment, read Leave) *rig {
	t.Helper()
	return newRig(t, known(tenantID, uuid.New()), func(c *Config) { c.Employment, c.Leave = gate, read })
}

const leaveQueryOK = "/v1/leave?from=2027-03-01&to=2027-03-31"

// TestLeave_TheItemIsTheContract (Kabul 3): a record with every field set marshals to exactly the card's keys -- id,
// employee {id, externalRef, employeeCode}, from, through, class, status, cancelledAt -- and the page to data,
// nextCursor and hasMore; no type, approval instant, reason, note, writer, unit or tier key is anywhere in it.
func TestLeave_TheItemIsTheContract(t *testing.T) {
	ref, code := "E-1042", "1042"
	at := time.Date(2027, time.March, 4, 10, 0, 0, 0, time.FixedZone("CET", 3600))
	entry := leave.APIEntry{ID: uuid.New(), Employee: leave.APIEmployee{ID: uuid.New(), ExternalRef: &ref, EmployeeCode: &code},
		From: ledger.Date{Year: 2027, Month: time.March, Day: 1}, Through: ledger.Date{Year: 2027, Month: time.March, Day: 3},
		Class: leave.APIClassPaid, Status: leave.APICancelled, CancelledAt: &at}
	b, err := json.Marshal(leavePage{Data: []leaveBody{leaveOf(entry)}})
	if err != nil {
		t.Fatal(err)
	}
	var page map[string]any
	if err := json.Unmarshal(b, &page); err != nil {
		t.Fatal(err)
	}
	item := page["data"].([]any)[0]
	for _, c := range []struct {
		what  string
		value any
		want  []string
	}{
		{"the page", page, []string{"data", "hasMore", "nextCursor"}},
		{"the item", item, []string{"cancelledAt", "class", "employee", "from", "id", "status", "through"}},
		{"the employee", item.(map[string]any)["employee"], []string{"employeeCode", "externalRef", "id"}},
	} {
		if got := mrKeys(t, c.value); !slices.Equal(got, c.want) {
			t.Errorf("%s: the keys %v, want %v", c.what, got, c.want)
		}
	}
	for _, never := range []string{"type", "typeCode", "approvedAt", "reason", "note", "createdBy", "approvedBy", "cancelledBy",
		"unit", "location", "tier", "pay", "annual", "sick", "maternity"} {
		if strings.Contains(string(b), `"`+never+`"`) {
			t.Errorf("the page carries %q: %s", never, b)
		}
	}
	m := item.(map[string]any)
	if m["id"] != "lve_"+entry.ID.String() || m["from"] != "2027-03-01" || m["through"] != "2027-03-03" || m["class"] != "paid" ||
		m["status"] != "cancelled" || m["cancelledAt"] != "2027-03-04T09:00:00Z" ||
		m["employee"].(map[string]any)["id"] != "emp_"+entry.Employee.ID.String() {
		t.Errorf("the item: %s", b)
	}
	entry.Status, entry.CancelledAt, entry.Employee.ExternalRef = leave.APIApproved, nil, nil
	if b, _ := json.Marshal(leaveOf(entry)); !strings.Contains(string(b), `"cancelledAt":null`) || !strings.Contains(string(b), `"externalRef":null`) {
		t.Errorf("an approved record without a reference: %s, want cancelledAt and externalRef null", b)
	}
	// The domain's bounds are the API's: /v1/timesheets' 31 days and the page's 1000.
	if leave.APIMaxDays != ledger.TimesheetMaxDays || leave.APIMaxLimit != MaxLimit {
		t.Errorf("the domain's %d days and %d records, the API's %d and %d", leave.APIMaxDays, leave.APIMaxLimit, ledger.TimesheetMaxDays, MaxLimit)
	}
}

// TestLeave_TheCursorIsCanonicalAndBound (Kabul 5): a cursor the handler issues reads back to its position; every other
// spelling, another business's and another range's binding, and a date outside the walk ([from - 365, to]) are 400.
func TestLeave_TheCursorIsCanonicalAndBound(t *testing.T) {
	tenantID := uuid.New()
	from := ledger.Date{Year: 2027, Month: time.March, Day: 1}
	to := ledger.Date{Year: 2027, Month: time.March, Day: 31}
	pos := leave.APICursor{Start: ledger.Date{Year: 2027, Month: time.February, Day: 20}, ID: uuid.New()}
	bind := leaveBinding(tenantID, from, to)
	c := formatLeaveCursor(pos, bind)
	if got, gotBind, ok := parseLeaveCursor(c); !ok || gotBind != bind || got != pos {
		t.Fatalf("%s read back as %v %s %v", c, got, gotBind, ok)
	}
	for name, v := range map[string]string{
		"another prefix":        "mnl_" + strings.TrimPrefix(c, leaveCursorPrefix),
		"a date without zeros":  leaveCursorPrefix + "2027-2-20_" + pos.ID.String() + "_" + bind,
		"an unreal date":        leaveCursorPrefix + "2027-02-30_" + pos.ID.String() + "_" + bind,
		"an upper-case binding": c[:len(c)-16] + strings.ToUpper(bind),
		"a short binding":       c[:len(c)-1],
		"an upper-case id":      leaveCursorPrefix + "2027-02-20_" + strings.ToUpper(pos.ID.String()) + "_" + bind,
		"a fourth part":         c + "_0",
	} {
		if _, _, ok := parseLeaveCursor(v); ok {
			t.Errorf("%s (%s) was read", name, v)
		}
	}
	if leaveBinding(uuid.New(), from, to) == bind || leaveBinding(tenantID, from, from) == bind {
		t.Error("the binding names neither the business nor the range")
	}
	query := func(cursor string) *Problem {
		r := httptest.NewRequest("GET", "/v1/leave?from=2027-03-01&to=2027-03-31&cursor="+cursor, nil)
		_, prob := leaveQuery(r, tenantID)
		return prob
	}
	if prob := query(c); prob != nil {
		t.Fatalf("CONTROL: a cursor of this range inside its walk: %v", prob)
	}
	for name, cursor := range map[string]string{
		"the floor": formatLeaveCursor(leave.APICursor{Start: from.AddDays(-leave.APIFloorDays), ID: pos.ID}, bind),
		"the last":  formatLeaveCursor(leave.APICursor{Start: to, ID: pos.ID}, bind),
	} {
		if prob := query(cursor); prob != nil {
			t.Errorf("%s of the walk: %v, want it read", name, prob)
		}
	}
	for name, cursor := range map[string]string{
		"the day before the floor": formatLeaveCursor(leave.APICursor{Start: from.AddDays(-leave.APIFloorDays - 1), ID: pos.ID}, bind),
		"the day after the last":   formatLeaveCursor(leave.APICursor{Start: to.AddDays(1), ID: pos.ID}, bind),
		"another range's binding":  formatLeaveCursor(pos, leaveBinding(tenantID, from, to.AddDays(-1))),
		"another business's":       formatLeaveCursor(pos, leaveBinding(uuid.New(), from, to)),
	} {
		if prob := query(cursor); prob != problemLeaveCursor {
			t.Errorf("%s: %v, want the cursor's 400", name, prob)
		}
	}
}

// TestLeave_TheQueryString (Kabul 5): the parameters' rule, case by case -- a valid range is read with limit 500, an
// explicit limit is kept; a missing, repeated, unknown or malformed parameter, a bad or unreal date, a range over 31
// days or backwards, and a limit outside 1..1000 are each 400 with their own problem.
func TestLeave_TheQueryString(t *testing.T) {
	tenantID := uuid.New()
	for _, c := range []struct {
		name, query string
		want        *Problem
		limit       int
	}{
		{"a range", "from=2027-03-01&to=2027-03-31", nil, DefaultLimit},
		{"one day", "from=2027-03-01&to=2027-03-01", nil, DefaultLimit},
		{"a limit", "from=2027-03-01&to=2027-03-01&limit=1000", nil, 1000},
		{"no query", "", problemLeaveRange, 0},
		{"from alone", "from=2027-03-01", problemLeaveRange, 0},
		{"a bad date", "from=2027-3-1&to=2027-03-31", problemLeaveRange, 0},
		{"an unreal date", "from=2027-02-29&to=2027-03-01", problemLeaveRange, 0},
		{"32 days", "from=2027-03-01&to=2027-04-01", problemLeaveRange, 0},
		{"backwards", "from=2027-03-02&to=2027-03-01", problemLeaveRange, 0},
		{"a repeated from", "from=2027-03-01&from=2027-03-02&to=2027-03-31", problemLeaveParameter, 0},
		{"an unknown parameter", "from=2027-03-01&to=2027-03-31&type=sick", problemLeaveParameter, 0},
		{"a broken escape", "from=2027-03-01&to=2027-03-31&x%zz=1", problemLeaveParameter, 0},
		{"limit 0", "from=2027-03-01&to=2027-03-31&limit=0", problemLimit, 0},
		{"limit 1001", "from=2027-03-01&to=2027-03-31&limit=1001", problemLimit, 0},
		{"a cursor of nothing", "from=2027-03-01&to=2027-03-31&cursor=lvr_", problemLeaveCursor, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			req, prob := leaveQuery(httptest.NewRequest("GET", "/v1/leave?"+c.query, nil), tenantID)
			if prob != c.want {
				t.Fatalf("%v, want %v", prob, c.want)
			}
			if c.want == nil && (req.limit != c.limit || req.after != nil) {
				t.Errorf("limit %d after %v, want %d and none", req.limit, req.after, c.limit)
			}
		})
	}
}

// TestLeave_TheAnswerOrder (Kabul 1, choice 11): through the real chain with an API key -- a business the gate keeps
// closed answers 404 not_found with leave's own sentence for a good query AND a bad one (the gate before the
// parameters), and the read is never asked; an open business with a bad query is 400; a failing gate is 503; with no
// reader wired the gate's 404. An open business's good query is 200, the reader asked for the key's business with the
// API's bound and the default page, and nextCursor is set exactly when hasMore is.
func TestLeave_TheAnswerOrder(t *testing.T) {
	tenantID := uuid.New()
	get := func(r *rig, path string) *httptest.ResponseRecorder {
		t.Helper()
		return r.do(http.MethodGet, path, "Bearer "+liveKey(t), "", nil)
	}
	closed := &fakeLeave{}
	for _, path := range []string{leaveQueryOK, "/v1/leave?from=nope", "/v1/leave?type=sick"} {
		w := get(leaveRig(t, tenantID, leaveGate{open: false}, closed), path)
		if w.Code != http.StatusNotFound {
			t.Fatalf("a closed business, %s: %d %s", path, w.Code, w.Body.String())
		}
		if p := problemOf(t, w); p.Code != CodeNotFound || p.Message != "Leave is not opened for this business." {
			t.Fatalf("a closed business, %s: %s", path, w.Body.String())
		}
	}
	if closed.calls != 0 {
		t.Fatalf("a closed business's read was asked %d time(s)", closed.calls)
	}
	if w := get(leaveRig(t, tenantID, leaveGate{open: true}, nil), leaveQueryOK); w.Code != http.StatusNotFound ||
		problemOf(t, w).Message != problemLeaveClosed.Message {
		t.Fatalf("no reader wired: %d %s", w.Code, w.Body.String())
	}
	if w := get(leaveRig(t, tenantID, nil, &fakeLeave{}), leaveQueryOK); w.Code != http.StatusNotFound ||
		problemOf(t, w).Message != problemLeaveClosed.Message {
		t.Fatalf("no gate wired: %d %s", w.Code, w.Body.String())
	}
	if w := get(leaveRig(t, tenantID, leaveGate{err: errors.New("the gate is down")}, &fakeLeave{}), leaveQueryOK); w.Code != http.StatusServiceUnavailable ||
		problemOf(t, w).Code != CodeUnavailable {
		t.Fatalf("a failing gate: %d %s", w.Code, w.Body.String())
	}
	bad := &fakeLeave{}
	if w := get(leaveRig(t, tenantID, leaveGate{open: true}, bad), "/v1/leave?from=nope"); w.Code != http.StatusBadRequest ||
		problemOf(t, w).Message != problemLeaveRange.Message || bad.calls != 0 {
		t.Fatalf("an open business, a bad query: %d %s (read asked %d)", w.Code, w.Body.String(), bad.calls)
	}

	next := leave.APICursor{Start: ledger.Date{Year: 2027, Month: time.March, Day: 2}, ID: uuid.New()}
	open := &fakeLeave{page: leave.APIPage{HasMore: true, Next: &next, Entries: []leave.APIEntry{{ID: next.ID,
		Employee: leave.APIEmployee{ID: uuid.New()}, From: next.Start, Through: next.Start, Class: leave.APIClassRest, Status: leave.APIApproved}}}}
	w := get(leaveRig(t, tenantID, leaveGate{open: true}, open), leaveQueryOK)
	if w.Code != http.StatusOK {
		t.Fatalf("an open business: %d %s", w.Code, w.Body.String())
	}
	var p leavePage
	dec := json.NewDecoder(strings.NewReader(w.Body.String()))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		t.Fatalf("the answer %q is not a page of leave: %v", w.Body.String(), err)
	}
	want := formatLeaveCursor(next, leaveBinding(tenantID, ledger.Date{Year: 2027, Month: time.March, Day: 1}, ledger.Date{Year: 2027, Month: time.March, Day: 31}))
	if !p.HasMore || p.NextCursor == nil || *p.NextCursor != want || len(p.Data) != 1 || p.Data[0].Class != "rest" {
		t.Errorf("the page %+v, want one rest record, hasMore and the cursor %s", p, want)
	}
	if open.tenant != tenantID || open.asked.Limit != DefaultLimit || open.asked.Bound != tenant.APIReadTimeout || open.asked.After != nil ||
		open.asked.From.String() != "2027-03-01" || open.asked.To.String() != "2027-03-31" {
		t.Errorf("the read was asked %v %+v", open.tenant, open.asked)
	}
	// hasMore without a cursor is answered as the last page (the directory's rule).
	open.page.Next = nil
	if w := get(leaveRig(t, tenantID, leaveGate{open: true}, open), leaveQueryOK); !strings.Contains(w.Body.String(), `"nextCursor":null,"hasMore":false`) {
		t.Errorf("hasMore without a cursor: %s", w.Body.String())
	}
}

// TestLeave_AReadThatCannotCompleteIsTheWholeReads503 (Kabul 3, choice 4, 14): an unknown class, the statement bound's
// cancellation, the gate's own read and any other failure each answer 503 unavailable with no record; the log line
// carries the closed class alone (leaveFailureClass) -- never the failure's text: each planted error carries a marker
// the log must not -- and none of the request's dates, the business or a type. CONTROL: no failure is 200.
func TestLeave_AReadThatCannotCompleteIsTheWholeReads503(t *testing.T) {
	const marker = "SECRET-REF"
	tenantID := uuid.New()
	for name, c := range map[string]struct {
		err, gate error
		class     string
	}{
		"no failure":           {},
		"an unknown class":     {err: leave.ErrAPIUnknownClass, class: "unknown_class"},
		"the statement bound":  {err: fmt.Errorf("leave: approved leave for /v1 near %s: %w", marker, context.DeadlineExceeded), class: "statement_bound"},
		"a database failure":   {err: errors.New("leave: approved leave for /v1: the connection is gone near " + marker), class: "database"},
		"the gate's read":      {gate: errors.New("the RMS mark unreadable near " + marker), class: "database"},
		"the range, unreached": {err: leave.ErrAPIRange},
	} {
		t.Run(name, func(t *testing.T) {
			err := c.err
			if c.gate != nil {
				err = c.gate
			}
			r := leaveRig(t, tenantID, leaveGate{open: true, err: c.gate}, &fakeLeave{err: c.err})
			w := r.do(http.MethodGet, leaveQueryOK, "Bearer "+liveKey(t), "", nil)
			switch {
			case err == nil:
				if w.Code != http.StatusOK {
					t.Fatalf("CONTROL: %d %s", w.Code, w.Body.String())
				}
				return
			case errors.Is(err, leave.ErrAPIRange):
				if w.Code != http.StatusBadRequest || problemOf(t, w).Message != problemLeaveRange.Message {
					t.Fatalf("%d %s, want the range's 400", w.Code, w.Body.String())
				}
				return
			}
			if w.Code != http.StatusServiceUnavailable || problemOf(t, w).Code != CodeUnavailable || strings.Contains(w.Body.String(), `"data"`) {
				t.Fatalf("%d %s, want 503 unavailable and no record", w.Code, w.Body.String())
			}
			logs := r.logs.String()
			for _, leak := range []string{"2027-03-01", "2027-03-31", tenantID.String(), "annual", "sick", "maternity", "paid", "rest"} {
				if strings.Contains(logs, leak) {
					t.Errorf("the log names %q: %s", leak, logs)
				}
			}
			if !strings.Contains(logs, `"class":"`+c.class+`"`) {
				t.Errorf("the log %s does not carry the closed class %s", logs, c.class)
			}
			if strings.Contains(logs, marker) || strings.Contains(logs, "connection is gone") || strings.Contains(logs, leave.ErrAPIUnknownClass.Error()) {
				t.Errorf("the log carries the failure's text: %s", logs)
			}
		})
	}
}

// TestLeave_IsOnTheShippedSurface (card choice 9; Kabul 7): since 00175 the shipped router registers GET /v1/leave
// (newRig carries no test route for it) and the scope table names it with leave:read. A key reaches the handler (Full);
// a token with leave:read reads; a token with every other known scope is 403 insufficient_scope naming leave:read, the
// read never asked; a closed business is the gate's 404 with its own sentence, the read never asked.
func TestLeave_IsOnTheShippedSurface(t *testing.T) {
	tenantID := uuid.New()
	read := &fakeLeave{}
	r := leaveRig(t, tenantID, leaveGate{open: true}, read)
	if scope, listed := RouteScope(http.MethodGet, Prefix+leavePath); !listed || scope != oauth.ScopeLeaveRead {
		t.Fatalf("the scope table names GET /v1/leave with %q (listed %t), want leave:read", scope, listed)
	}
	if w := r.do(http.MethodGet, leaveQueryOK, "Bearer "+liveKey(t), "", nil); w.Code != http.StatusOK || read.calls != 1 {
		t.Fatalf("an API key: %d %s (read asked %d), want 200", w.Code, w.Body.String(), read.calls)
	}
	r.grants.set(grantOf(oauth.ScopeLeaveRead))
	if w := r.do(http.MethodGet, leaveQueryOK, "Bearer "+accessToken(t), "", nil); w.Code != http.StatusOK || read.calls != 2 {
		t.Fatalf("a token with leave:read: %d %s (read asked %d), want 200", w.Code, w.Body.String(), read.calls)
	}
	others := slices.DeleteFunc(slices.Clone(oauth.KnownScopes), func(s string) bool { return s == oauth.ScopeLeaveRead })
	r.grants.set(grantOf(others...))
	w := r.do(http.MethodGet, leaveQueryOK, "Bearer "+accessToken(t), "", nil)
	if p := problemOf(t, w); w.Code != http.StatusForbidden || p.Code != CodeInsufficientScope || p.Details["scope"] != oauth.ScopeLeaveRead ||
		read.calls != 2 {
		t.Fatalf("a token with every other scope: %d %s (read asked %d), want 403 insufficient_scope naming leave:read", w.Code,
			w.Body.String(), read.calls)
	}
	closed := leaveRig(t, tenantID, leaveGate{open: false}, read)
	w = closed.do(http.MethodGet, leaveQueryOK, "Bearer "+liveKey(t), "", nil)
	if p := problemOf(t, w); w.Code != http.StatusNotFound || p.Code != CodeNotFound || p.Message != problemLeaveClosed.Message ||
		read.calls != 2 {
		t.Fatalf("a closed business: %d %s (read asked %d), want the gate's 404", w.Code, w.Body.String(), read.calls)
	}
}
