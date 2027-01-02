package api

// shiftswrite_db_test.go -- PUT /v1/employees/{ref}/shifts (M17-44b; docs/plan/m17-ik.md M17-44b choices 8, 9 and 11)
// over the REAL chain: the shipped runner (s.writeWith), the shifts domain's WritePlanTx -> ReplaceDaysByRefTx with its
// leave half and its trail, and the ledger reader's EntryShifts -- the route's own entry, never ReplaceDaysTx (the ids'
// entry the leave half's tests drive; internal/domain/shifts' TestReplaceDaysTx_OnlyATestNamesIt keeps it a test's).
//
// THE WORLD (newPlanWriteWorld), COMMITTED: one business with an open API, connected to its RMS (the operator's mark),
// its venue (<code>-LOC) with a department, a second venue with a department, its employee (<code>-EMP) and its key. The
// plan's dates are the Monday two weeks ahead and the days after it: a week's plan locks when the week begins, so that
// week is open for as long as the test runs; this week's Monday is a begun week.
//
// THE GATE'S WINDOW (choice 8 B1-B2): the route reads the mark twice -- the connected gate before the transaction (A),
// and the domain's FOR SHARE read inside it (B1), then the suspension (B2). An operator clearing the mark or suspending
// the business between the two is what B1 and B2 answer. The rig puts a change there with racedGate: the shipped gate
// answers, then the change commits, then the runner opens its transaction. (The runner's own seam, apikey's
// SetAfterClaimForTest, is apikey's export_test and out of this package's reach; the window it opens -- after the claim,
// before the work -- is the same window as far as the domain's reads go: both come before B1's read.)

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/worklock"
	"github.com/atknatk/tappa/internal/domain/workweek"
)

// racedGate is the shipped Staff whose connected gate, once it has answered open, runs the one change it was handed --
// committed before the runner's transaction opens.
type racedGate struct {
	*tenant.Staff
	after *atomic.Pointer[func()]
}

func (g racedGate) EmploymentOpen(ctx context.Context, tenantID uuid.UUID) (bool, error) {
	open, err := g.Staff.EmploymentOpen(ctx, tenantID)
	if fn := g.after.Swap(nil); fn != nil && err == nil && open {
		(*fn)()
	}
	return open, err
}

type planWriteWorld struct {
	*punchWorld
	b punchBiz
	// day is the Monday two weeks ahead; begun is this week's Monday.
	day, begun   workweek.Date
	venue2       uuid.UUID
	ref2         string
	dept1, dept2 uuid.UUID
	after        *atomic.Pointer[func()]
}

func newPlanWriteWorld(t *testing.T) *planWriteWorld {
	t.Helper()
	after := new(atomic.Pointer[func()])
	r := newDBRig(t, unmetered, func(c *Config) {
		st, ok := c.Employees.(*tenant.Staff)
		if !ok {
			t.Fatalf("the rig's Employees is %T, want *tenant.Staff", c.Employees)
		}
		st.HoldWeeks(worklock.Holder{})
		c.Employment = racedGate{Staff: st, after: after}
	})
	pw := &punchWorld{r: r, ctx: context.Background(), canary: "CANARY" + strings.ToUpper(hex.EncodeToString(randomBytes(t, 6)))}
	w := &planWriteWorld{punchWorld: pw, after: after, ref2: "PW-LOC2"}
	w.b = pw.biz("PW")
	w.connectRMS(w.b)
	var tz string
	if err := r.owner.QueryRow(pw.ctx, `SELECT timezone FROM tenants WHERE id = $1`, w.b.id).Scan(&tz); err != nil {
		t.Fatal(err)
	}
	zone, err := time.LoadLocation(tz)
	if err != nil {
		t.Fatal(err)
	}
	w.begun = workweek.WeekAt(time.Now(), zone).Monday()
	w.day = w.begun.AddDays(14)
	if err := r.owner.QueryRow(pw.ctx, `INSERT INTO locations (tenant_id, name, external_ref) VALUES ($1, 'PW Second Venue', $2) RETURNING id`,
		w.b.id, w.ref2).Scan(&w.venue2); err != nil {
		t.Fatal(err)
	}
	if err := r.owner.QueryRow(pw.ctx, `INSERT INTO departments (tenant_id, location_id, name) VALUES ($1, $2, 'M17-44b Bar') RETURNING id`,
		w.b.id, w.b.venue).Scan(&w.dept1); err != nil {
		t.Fatal(err)
	}
	if err := r.owner.QueryRow(pw.ctx, `INSERT INTO departments (tenant_id, location_id, name) VALUES ($1, $2, 'M17-44b Kitchen') RETURNING id`,
		w.b.id, w.venue2).Scan(&w.dept2); err != nil {
		t.Fatal(err)
	}
	return w
}

func planWritePath(ref string) string { return "/v1/employees/" + ref + "/shifts" }

// planWriteBody is the route's body: cells are {start, end} pairs.
func planWriteBody(loc string, dep *uuid.UUID, dates []workweek.Date, cells ...[2]string) string {
	var department any
	if dep != nil {
		department = departmentIDPrefix + dep.String()
	}
	ds := make([]string, 0, len(dates))
	for _, d := range dates {
		ds = append(ds, d.String())
	}
	ss := make([]map[string]string, 0, len(cells))
	for _, c := range cells {
		ss = append(ss, map[string]string{fieldSliceStart: c[0], fieldSliceEnd: c[1]})
	}
	return jsonBody(map[string]any{fieldLocation: loc, fieldDepartment: department, fieldDates: ds, fieldSlices: ss})
}

// ownerAsAdmin runs fn in one owner transaction in b's context with b's owner as the actor (00132's belt on the
// protected card fields; leave's belts are tappa_app's).
func (w *planWriteWorld) ownerAsAdmin(fn func(tx pgx.Tx) error) {
	w.r.t.Helper()
	w.ownerTx(func(tx pgx.Tx) error {
		if _, err := tx.Exec(w.ctx, `SELECT set_config('app.tenant_id', $1, true), set_config('tappa.admin_actor', $2, true)`,
			w.b.id.String(), w.b.admin.String()); err != nil {
			return err
		}
		return fn(tx)
	})
}

// planPerson is one more employee of b at its venue, under ref; status "active" or "deactivated", termination an ISO
// date or "" (none).
func (w *planWriteWorld) planPerson(ref, status, termination string) uuid.UUID {
	w.r.t.Helper()
	id := uuid.New()
	var end any
	if termination != "" {
		end = termination
	}
	w.ownerAsAdmin(func(tx pgx.Tx) error {
		_, err := tx.Exec(w.ctx, `INSERT INTO employees (id, tenant_id, location_id, external_ref, full_name, status, invited_at, deactivated_at, termination_date)
		                          VALUES ($1, $2, $3, $4, 'Plan Write Person', $5::text, now(), CASE WHEN $5::text = 'deactivated' THEN now() END, $6::date)`,
			id, w.b.id, w.b.venue, ref, status, end)
		return err
	})
	return id
}

// leaveOn writes one approved annual day of person on day, as b's owner (leave rows are append-only).
func (w *planWriteWorld) leaveOn(person uuid.UUID, day workweek.Date) {
	w.r.t.Helper()
	w.ownerAsAdmin(func(tx pgx.Tx) error {
		_, err := tx.Exec(w.ctx, `INSERT INTO leave_records (tenant_id, employee_id, type_code, start_date, end_date, born_status, origin, created_by)
		                          VALUES ($1, $2, 'annual', $3::date, $3::date, 'approved', 'work_hours', $4)`, w.b.id, person, day.String(), w.b.admin)
		return err
	})
}

// restLabel writes a weekly-off label of person at venue's own unit on day, under its own replace-day entry, as the
// panel's label arm records one: born planned, naming its unit and its entry.
func (w *planWriteWorld) restLabel(person, venue uuid.UUID, day workweek.Date) {
	w.r.t.Helper()
	w.ownerAsAdmin(func(tx pgx.Tx) error {
		var parent uuid.UUID
		if err := tx.QueryRow(w.ctx, `INSERT INTO shift_log (tenant_id, kind, location_id, created_by) VALUES ($1, 'replace_days', $2, $3) RETURNING id`,
			w.b.id, venue, w.b.admin).Scan(&parent); err != nil {
			return err
		}
		_, err := tx.Exec(w.ctx, `INSERT INTO leave_records (tenant_id, employee_id, type_code, start_date, end_date, born_status, origin, location_id, plan_entry_id, created_by)
		                          VALUES ($1, $2, 'weekly_off', $3::date, $3::date, 'planned', 'shift_plan', $4, $5, $6)`,
			w.b.id, person, day.String(), venue, parent, w.b.admin)
		return err
	})
}

// planTrail is what a plan write could leave in b, read as the owner: the trail (but the operator's own suspension and
// reinstatement rows, which the fixture writes), the plan's rows and log, and the leave model's rows whole.
func (w *planWriteWorld) planTrail() string {
	w.r.t.Helper()
	var s string
	if err := w.r.owner.QueryRow(w.ctx, `SELECT concat_ws(' # ',
	        (SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND action NOT IN ('tenant.suspended', 'tenant.reinstated')),
	        (SELECT count(*) FROM planned_shifts WHERE tenant_id = $1),
	        (SELECT count(*) FROM shift_log WHERE tenant_id = $1),
	        (SELECT coalesce(string_agg(to_jsonb(r)::text, ' | ' ORDER BY r.id), '') FROM leave_records r WHERE r.tenant_id = $1),
	        (SELECT coalesce(string_agg(to_jsonb(s)::text, ' | ' ORDER BY s.id), '') FROM leave_steps s WHERE s.tenant_id = $1))`,
		w.b.id).Scan(&s); err != nil {
		w.r.t.Fatal(err)
	}
	return s
}

// entryOf is the replace-day entry that created shift.
func (w *planWriteWorld) entryOf(shift uuid.UUID) uuid.UUID {
	w.r.t.Helper()
	var entry uuid.UUID
	if err := w.r.owner.QueryRow(w.ctx, `SELECT parent_id FROM shift_log WHERE tenant_id = $1 AND shift_id = $2 AND kind = 'created'`,
		w.b.id, shift).Scan(&entry); err != nil {
		w.r.t.Fatalf("the entry of shift %s: %v", shift, err)
	}
	return entry
}

// answerIDs are the planned rows' ids of a 200, in the answer's order.
func answerIDs(t *testing.T, got *httptest.ResponseRecorder) []uuid.UUID {
	t.Helper()
	var body struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(got.Body.Bytes(), &body); err != nil {
		t.Fatalf("the answer %q: %v", got.Body.String(), err)
	}
	out := make([]uuid.UUID, 0, len(body.Data))
	for _, d := range body.Data {
		id, err := uuid.Parse(strings.TrimPrefix(d.ID, shiftIDPrefix))
		if err != nil || !strings.HasPrefix(d.ID, shiftIDPrefix) {
			t.Fatalf("the answer's id %q is not shf_<uuid>", d.ID)
		}
		out = append(out, id)
	}
	return out
}

// wantPlanProblem: the answer is status with want's code, message and details, exactly.
func wantPlanProblem(t *testing.T, what string, got *httptest.ResponseRecorder, status int, want *Problem) {
	t.Helper()
	if got.Code != status {
		t.Errorf("%s: %d %s, want %d %s", what, got.Code, got.Body.String(), status, want.Code)
		return
	}
	p := problemOf(t, got)
	details := func(m map[string]any) string {
		if m == nil {
			m = map[string]any{}
		}
		b, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	if p.Code != want.Code || p.Message != want.Message || details(p.Details) != details(want.Details) {
		t.Errorf("%s: %s, want %s %q %s", what, got.Body.String(), want.Code, want.Message, details(want.Details))
	}
}

func detailKeys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// TestShiftsWrite_EachAdjacentPairAnswersTheEarlierRefusal (choice 8, Kabul 9): for each adjacent pair of the B block
// -- the mark (B1), the suspension (B2), the unit (B3), the plan lock (B4), the write's own slices (B5), the person (B6),
// leave on a day (B7), another unit's slice (B8) -- a write that meets both refusals gets the earlier one, and a CONTROL
// that meets the later one alone gets the later one (so the pair's case is not vacuous). B3's inner order (an unknown
// venue or department before a mismatched pair) and B6's (an archived person is the unknown person, before the
// employment window) are covered too, and so is the refs' order: an unknown venue is answered before anything about
// the person, and a ref nobody holds waits for the plan lock and the slices like any other. Every refusal leaves the
// trail, the plan and the leave model as they were; the closing CONTROL is the same body written, 200.
func TestShiftsWrite_EachAdjacentPairAnswersTheEarlierRefusal(t *testing.T) {
	w := newPlanWriteWorld(t)
	r, b := w.r, w.b
	open := []workweek.Date{w.day, w.day.AddDays(1)}
	begun := []workweek.Date{w.begun}
	nine := [2]string{"09:00", "17:00"}
	overlap := [][2]string{{"09:00", "12:00"}, {"11:00", "13:00"}}
	venue, nowhere, nobody := b.code+"-LOC", "PW-NOWHERE", "PW-NOBODY"
	stranger := uuid.New()

	// The people, each its own (leave rows are append-only): the employment window ends on the first date.
	archived := "PW-ARCH"
	w.planPerson(archived, "deactivated", w.day.String())
	leaver := "PW-LEFT"
	w.leaveOn(w.planPerson(leaver, "active", w.day.String()), w.day)
	onLeave := "PW-LEAVE"
	w.leaveOn(w.planPerson(onLeave, "active", ""), w.day.AddDays(1))
	clash := "PW-CLASH"
	w.planSlice(b, w.planPerson(clash, "active", ""), w.venue2, &w.dept2, w.day.AddDays(1).String(), "10:00", "14:00")
	both := "PW-LEAVECLASH"
	bothID := w.planPerson(both, "active", "")
	w.leaveOn(bothID, w.day)
	w.planSlice(b, bothID, w.venue2, &w.dept2, w.day.AddDays(1).String(), "10:00", "14:00")

	clearMark := func() { w.exec(`UPDATE tenants SET rms_connected_at = NULL WHERE id = $1`, b.id) }
	suspend := func() { r.suspend(b.id) }
	outside := &Problem{Code: CodeValidationFailed, Message: "A date is outside the employee's employment.",
		Details: map[string]any{"field": fieldDates, "reason": reasonOutsideEmploy, detailDate: w.day.AddDays(1).String()}}
	leaveMsg := "The employee has leave on a date; Taptime keeps the leave, so no shift is written on it."
	leaveFirst := &Problem{Code: CodeValidationFailed, Message: leaveMsg,
		Details: map[string]any{"field": fieldDates, "reason": reasonLeaveOnDay, detailDate: w.day.String()}}
	leaveSecond := &Problem{Code: CodeValidationFailed, Message: leaveMsg,
		Details: map[string]any{"field": fieldDates, "reason": reasonLeaveOnDay, detailDate: w.day.AddDays(1).String()}}
	elsewhere := &Problem{Code: CodeValidationFailed, Message: "A shift overlaps the employee's shift at another unit on a date.",
		Details: map[string]any{"field": fieldSlices, "reason": reasonClashesElsewhere, detailDate: w.day.AddDays(1).String(),
			fieldLocation: w.ref2, fieldDepartment: departmentIDPrefix + w.dept2.String()}}

	cases := []struct {
		name     string
		person   string
		loc      string
		dep      *uuid.UUID
		dates    []workweek.Date
		cells    [][2]string
		inWindow func()
		// suspendInWindow: the operator suspends the business in the window too, after inWindow -- armed before the
		// request (armSuspend), so the operator-tables lock's wait is the test's, not the request's 30 s.
		suspendInWindow bool
		before          func()
		status          int
		want            *Problem
	}{
		{name: "B1-B2: the mark cleared and the business suspended after the gate", person: b.code + "-EMP", loc: venue, dates: open,
			cells: [][2]string{nine}, inWindow: clearMark, suspendInWindow: true, status: http.StatusNotFound, want: problemNotFound},
		{name: "B1 alone: the mark cleared after the gate", person: b.code + "-EMP", loc: venue, dates: open,
			cells: [][2]string{nine}, inWindow: clearMark, status: http.StatusNotFound, want: problemNotFound},
		{name: "B1-B2 CONTROL: suspended after the gate, the mark kept", person: b.code + "-EMP", loc: venue, dates: open,
			cells: [][2]string{nine}, suspendInWindow: true, status: http.StatusForbidden, want: problemTenantSuspended},
		{name: "B2-B3: suspended, and no venue under the ref", person: b.code + "-EMP", loc: nowhere, dates: open,
			cells: [][2]string{nine}, before: suspend, status: http.StatusForbidden, want: problemTenantSuspended},
		{name: "B2-B3 CONTROL: no venue under the ref", person: b.code + "-EMP", loc: nowhere, dates: open,
			cells: [][2]string{nine}, status: http.StatusNotFound, want: problemPlanUnitUnknown},
		{name: "B3 inside: no venue under the ref, and a department of another venue", person: b.code + "-EMP", loc: nowhere, dep: &w.dept2,
			dates: open, cells: [][2]string{nine}, status: http.StatusNotFound, want: problemPlanUnitUnknown},
		{name: "B3 inside: a department nobody holds", person: b.code + "-EMP", loc: venue, dep: &stranger, dates: open,
			cells: [][2]string{nine}, status: http.StatusNotFound, want: problemPlanUnitUnknown},
		{name: "B3 inside CONTROL: the other venue's department", person: b.code + "-EMP", loc: venue, dep: &w.dept2, dates: open,
			cells: [][2]string{nine}, status: http.StatusUnprocessableEntity, want: problemPlanUnitMismatch},
		{name: "B3-B4: no venue under the ref, in a begun week", person: b.code + "-EMP", loc: nowhere, dates: begun,
			cells: [][2]string{nine}, status: http.StatusNotFound, want: problemPlanUnitUnknown},
		{name: "B3-B4: the other venue's department, in a begun week", person: b.code + "-EMP", loc: venue, dep: &w.dept2, dates: begun,
			cells: [][2]string{nine}, status: http.StatusUnprocessableEntity, want: problemPlanUnitMismatch},
		{name: "B3-B4 CONTROL: a begun week", person: b.code + "-EMP", loc: venue, dates: begun,
			cells: [][2]string{nine}, status: http.StatusConflict, want: problemPlanWeekBegun},
		{name: "B4-B5: a begun week, and slices that overlap", person: b.code + "-EMP", loc: venue, dates: begun,
			cells: overlap, status: http.StatusConflict, want: problemPlanWeekBegun},
		{name: "B4-B5 CONTROL: slices that overlap", person: b.code + "-EMP", loc: venue, dates: open,
			cells: overlap, status: http.StatusUnprocessableEntity, want: problemPlanSlicesOverlap},
		{name: "B5-B6: slices that overlap, and nobody under the ref", person: nobody, loc: venue, dates: open,
			cells: overlap, status: http.StatusUnprocessableEntity, want: problemPlanSlicesOverlap},
		{name: "the refs: nobody under the person's ref waits for the plan lock", person: nobody, loc: venue, dates: begun,
			cells: [][2]string{nine}, status: http.StatusConflict, want: problemPlanWeekBegun},
		{name: "the refs: no venue under the ref is answered before the person", person: nobody, loc: nowhere, dates: open,
			cells: [][2]string{nine}, status: http.StatusNotFound, want: problemPlanUnitUnknown},
		{name: "B5-B6 CONTROL: nobody under the ref", person: nobody, loc: venue, dates: open,
			cells: [][2]string{nine}, status: http.StatusNotFound, want: problemEmployeeNotFound},
		{name: "B6 inside: archived, and a date after the termination", person: archived, loc: venue, dates: open,
			cells: [][2]string{nine}, status: http.StatusNotFound, want: problemEmployeeNotFound},
		{name: "B6-B7: a date after the termination, and leave on a date", person: leaver, loc: venue, dates: open,
			cells: [][2]string{nine}, status: http.StatusUnprocessableEntity, want: outside},
		{name: "B6-B7 CONTROL: leave on a date", person: onLeave, loc: venue, dates: open,
			cells: [][2]string{nine}, status: http.StatusUnprocessableEntity, want: leaveSecond},
		{name: "B7-B8: leave on a date, and another unit's shift on a date", person: both, loc: venue, dates: open,
			cells: [][2]string{nine}, status: http.StatusUnprocessableEntity, want: leaveFirst},
		{name: "B7-B8 CONTROL: another unit's shift on a date", person: clash, loc: venue, dates: open,
			cells: [][2]string{nine}, status: http.StatusUnprocessableEntity, want: elsewhere},
	}
	for _, c := range cases {
		if c.before != nil {
			c.before()
		}
		var fire func()
		var disarm func() bool
		if c.suspendInWindow {
			fire, disarm = r.armSuspend(b.id)
		}
		if c.inWindow != nil || fire != nil {
			change := c.inWindow
			fn := func() {
				if change != nil {
					change()
				}
				if fire != nil {
					fire()
				}
			}
			w.after.Store(&fn)
		}
		trail := w.planTrail()
		got := r.do(http.MethodPut, planWritePath(c.person), b.raw, planWriteBody(c.loc, c.dep, c.dates, c.cells...))
		// Disarmed at once, whatever the request did: the gate takes its change even when it answers an error or
		// closed (and then does not run it), and an unfired suspension must not hold the operator-tables lock on.
		fired := disarm == nil || disarm()
		if w.after.Load() != nil {
			t.Fatalf("%s: PREMISE: the gate's change did not run -- the write never reached the window", c.name)
		}
		if !fired {
			t.Fatalf("%s: PREMISE: the suspension did not land in the window -- the gate did not answer open", c.name)
		}
		wantPlanProblem(t, c.name, got, c.status, c.want)
		if after := w.planTrail(); after != trail {
			t.Errorf("%s: the refusal left a row:\n before %s\n after  %s", c.name, trail, after)
		}
		// Back to an open, connected business for the next case.
		if r.isSuspended(b.id) {
			r.reinstate(b.id)
		}
		w.exec(`UPDATE tenants SET rms_connected_at = coalesce(rms_connected_at, clock_timestamp()) WHERE id = $1`, b.id)
	}

	// CONTROL: the cases' base body, written.
	trail := w.planTrail()
	got := r.do(http.MethodPut, planWritePath(b.code+"-EMP"), b.raw, planWriteBody(venue, nil, open, nine))
	if got.Code != http.StatusOK || len(answerIDs(t, got)) != 2 {
		t.Fatalf("CONTROL: the base body: %d %s, want 200 and two slices", got.Code, got.Body.String())
	}
	if w.planTrail() == trail {
		t.Fatal("CONTROL: the written body left no trace in the trail -- it would not see a refusal's either")
	}
}

// TestShiftsWrite_TheAuditDetailIsAClosedList (choice 11, O2; the route's entry ReplaceDaysByRefTx under the runner): a
// write leaves one parent entry -- 'api', no writer, its unit --, a 'created' child per slice and date and no other, the
// rows themselves 'api' with no writer, and exactly one shift_plan.replaced row: its target the entry, its actor the
// key, its detail EXACTLY the closed key list with these values. A second write of the same days removes every slice it
// replaces (a 'removed' child each) and writes its own row; a write at a department names the department's id.
func TestShiftsWrite_TheAuditDetailIsAClosedList(t *testing.T) {
	w := newPlanWriteWorld(t)
	r, b := w.r, w.b
	days := []workweek.Date{w.day, w.day.AddDays(1)}
	path := planWritePath(b.code + "-EMP")
	parents := func() int {
		return r.ownerCount(`SELECT count(*) FROM shift_log WHERE tenant_id = $1 AND parent_id IS NULL`, b.id)
	}
	type auditRow struct {
		target, actor string
		detail        map[string]any
	}
	trailRows := func() []auditRow {
		rows, err := r.owner.Query(w.ctx, `SELECT target::text, actor_id::text, detail::text FROM audit_log
		                                    WHERE tenant_id = $1 AND action = 'shift_plan.replaced' ORDER BY at, id`, b.id)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []auditRow
		for rows.Next() {
			var a auditRow
			var detail string
			if err := rows.Scan(&a.target, &a.actor, &detail); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(detail), &a.detail); err != nil {
				t.Fatalf("the detail %q: %v", detail, err)
			}
			out = append(out, a)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return out
	}
	children := func(entry uuid.UUID, kind string) int {
		return r.ownerCount(`SELECT count(*) FROM shift_log WHERE tenant_id = $1 AND parent_id = $2 AND kind = $3
		                     AND source = 'api' AND created_by IS NULL`, b.id, entry, kind)
	}
	wantDetail := func(what string, a auditRow, entry uuid.UUID, dep *uuid.UUID, slicesCreated int) {
		t.Helper()
		if a.target != entry.String() || a.actor != b.keyID.String() {
			t.Errorf("%s: the row's target %s and actor %s, want the entry %s and the key %s", what, a.target, a.actor, entry, b.keyID)
		}
		if got := detailKeys(a.detail); !slices.Equal(got, []string{"credential", "days", "employee_id", "slices_created", "unit", "via", "week"}) {
			t.Errorf("%s: the detail's keys are %v", what, got)
		}
		unit, ok := a.detail["unit"].(map[string]any)
		if !ok || !slices.Equal(detailKeys(unit), []string{"department_id", "location_id"}) {
			t.Fatalf("%s: the detail's unit is %v, want exactly location_id and department_id", what, a.detail["unit"])
		}
		var wantDep any
		if dep != nil {
			wantDep = dep.String()
		}
		if a.detail["employee_id"] != b.emp.String() || a.detail["week"] != w.day.String() || a.detail["days"] != float64(2) ||
			a.detail["slices_created"] != float64(slicesCreated) || a.detail["via"] != "api" || a.detail["credential"] != b.keyID.String() ||
			unit["location_id"] != b.venue.String() || unit["department_id"] != wantDep {
			t.Errorf("%s: the detail is %v", what, a.detail)
		}
	}

	start := parents()
	first := r.do(http.MethodPut, path, b.raw, planWriteBody(b.code+"-LOC", nil, days, [2]string{"09:00", "12:00"}, [2]string{"13:00", "17:00"}))
	if first.Code != http.StatusOK {
		t.Fatalf("the write: %d %s", first.Code, first.Body.String())
	}
	ids := answerIDs(t, first)
	if len(ids) != 4 {
		t.Fatalf("the answer lists %d slices, want 4 (two per date)", len(ids))
	}
	entry := w.entryOf(ids[0])
	for _, id := range ids[1:] {
		if e := w.entryOf(id); e != entry {
			t.Errorf("slice %s is under entry %s, want the write's one entry %s", id, e, entry)
		}
	}
	if n := parents(); n != start+1 {
		t.Errorf("%d parent entries written, want 1", n-start)
	}
	if n := r.ownerCount(`SELECT count(*) FROM shift_log WHERE tenant_id = $1 AND id = $2 AND parent_id IS NULL AND kind = 'replace_days'
	                      AND source = 'api' AND created_by IS NULL AND location_id = $3 AND department_id IS NULL`, b.id, entry, b.venue); n != 1 {
		t.Errorf("the entry %s is not the connected system's replace-day of the venue's own unit", entry)
	}
	if c, rm := children(entry, "created"), children(entry, "removed"); c != 4 || rm != 0 {
		t.Errorf("the entry's children: %d created, %d removed; want 4 and 0", c, rm)
	}
	if n := r.ownerCount(`SELECT count(*) FROM shift_log WHERE tenant_id = $1 AND parent_id = $2`, b.id, entry); n != 4 {
		t.Errorf("the entry has %d children, want its 4 'created' ones", n)
	}
	if n := r.ownerCount(`SELECT count(*) FROM planned_shifts WHERE tenant_id = $1 AND id = ANY($2) AND source = 'api' AND created_by IS NULL
	                      AND employee_id = $3 AND location_id = $4 AND department_id IS NULL`, b.id, ids, b.emp, b.venue); n != 4 {
		t.Errorf("%d of the 4 rows are the connected system's at the venue's own unit", n)
	}
	rows := trailRows()
	if len(rows) != 1 {
		t.Fatalf("%d shift_plan.replaced rows, want exactly 1", len(rows))
	}
	wantDetail("the first write", rows[0], entry, nil, 4)

	// The same days again, one slice: every replaced slice gets its 'removed' child under the new entry.
	second := r.do(http.MethodPut, path, b.raw, planWriteBody(b.code+"-LOC", nil, days, [2]string{"10:00", "16:00"}))
	if second.Code != http.StatusOK {
		t.Fatalf("the second write: %d %s", second.Code, second.Body.String())
	}
	again := answerIDs(t, second)
	if len(again) != 2 {
		t.Fatalf("the second answer lists %d slices, want 2", len(again))
	}
	entry2 := w.entryOf(again[0])
	if c, rm := children(entry2, "created"), children(entry2, "removed"); c != 2 || rm != 4 {
		t.Errorf("the second entry's children: %d created, %d removed; want 2 and 4", c, rm)
	}
	if n := r.ownerCount(`SELECT count(*) FROM shift_log WHERE tenant_id = $1 AND parent_id = $2 AND kind = 'removed' AND shift_id = ANY($3)`,
		b.id, entry2, ids); n != 4 {
		t.Errorf("%d of the first write's slices removed, want 4", n)
	}
	rows = trailRows()
	if len(rows) != 2 {
		t.Fatalf("%d shift_plan.replaced rows after two writes, want 2", len(rows))
	}
	wantDetail("the second write", rows[1], entry2, nil, 2)

	// A department's unit: the detail names its id.
	third := r.do(http.MethodPut, path, b.raw, planWriteBody(b.code+"-LOC", &w.dept1, days, [2]string{"18:00", "20:00"}))
	if third.Code != http.StatusOK {
		t.Fatalf("the department's write: %d %s", third.Code, third.Body.String())
	}
	dept := answerIDs(t, third)
	if len(dept) != 2 {
		t.Fatalf("the department's answer lists %d slices, want 2", len(dept))
	}
	rows = trailRows()
	if len(rows) != 3 {
		t.Fatalf("%d shift_plan.replaced rows after three writes, want 3", len(rows))
	}
	wantDetail("the department's write", rows[2], w.entryOf(dept[0]), &w.dept1, 2)
}

// TestShiftsWrite_AReplayAnswersTheFirstWritesSlices (choice 9, O1, Kabul 11): a write, then a second write of the same
// days under another key, then the first key again: the replay answers the first answer's bytes -- the slices the first
// write created, read from its entry, although the second has replaced them -- and writes nothing (CONTROL: the trail,
// the plan and the leave model are as they were). The entry reader answers a panel entry with nothing: it reads the
// connected system's rows alone.
func TestShiftsWrite_AReplayAnswersTheFirstWritesSlices(t *testing.T) {
	w := newPlanWriteWorld(t)
	r, b := w.r, w.b
	path := planWritePath(b.code + "-EMP")
	days := []workweek.Date{w.day}
	body := planWriteBody(b.code+"-LOC", nil, days, [2]string{"09:00", "17:00"})
	key := []string{"Idempotency-Key", "m17-44b-" + uuid.NewString()}
	first := r.do(http.MethodPut, path, b.raw, body, key...)
	if first.Code != http.StatusOK {
		t.Fatalf("the first write: %d %s", first.Code, first.Body.String())
	}
	firstIDs := answerIDs(t, first)
	if len(firstIDs) != 1 {
		t.Fatalf("the first answer lists %d slices, want 1", len(firstIDs))
	}
	second := r.do(http.MethodPut, path, b.raw, planWriteBody(b.code+"-LOC", nil, days, [2]string{"10:00", "11:00"}),
		"Idempotency-Key", "m17-44b-"+uuid.NewString())
	if second.Code != http.StatusOK || second.Body.String() == first.Body.String() {
		t.Fatalf("the second write: %d %s, want 200 and another answer", second.Code, second.Body.String())
	}
	if n := r.ownerCount(`SELECT count(*) FROM shift_log WHERE tenant_id = $1 AND kind = 'removed' AND shift_id = $2`, b.id, firstIDs[0]); n != 1 {
		t.Fatalf("PREMISE: the second write did not replace the first write's slice (%d 'removed' children)", n)
	}

	trail := w.planTrail()
	replay := r.do(http.MethodPut, path, b.raw, body, key...)
	if replay.Code != http.StatusOK || replay.Header().Get("Idempotent-Replayed") != "true" || replay.Body.String() != first.Body.String() {
		t.Errorf("the replay: %d %q %s, want the first answer's bytes %s", replay.Code, replay.Header().Get("Idempotent-Replayed"),
			replay.Body.String(), first.Body.String())
	}
	if after := w.planTrail(); after != trail {
		t.Errorf("CONTROL: the replay wrote:\n before %s\n after  %s", trail, after)
	}

	// The reader: the first write's entry is its one slice; a panel entry (a replace-day the owner wrote) is nothing.
	got, err := r.s.planEntries.EntryShifts(w.ctx, b.id, w.entryOf(firstIDs[0]))
	if err != nil || len(got) != 1 || got[0].ID != firstIDs[0] {
		t.Fatalf("CONTROL: the first entry reads %d slices (%v), want its one", len(got), err)
	}
	panel := w.planSlice(b, b.emp, b.venue, nil, w.day.AddDays(2).String(), "09:00", "17:00")
	got, err = r.s.planEntries.EntryShifts(w.ctx, b.id, w.entryOf(panel))
	if err != nil || len(got) != 0 {
		t.Errorf("a panel entry reads %d slices (%v), want none", len(got), err)
	}
}

// TestShiftsWrite_AnAPISliceWritesNothingToLeave (choice 7, N1): the person holds an approved day the write does not
// name, and a weekly-off label at the second venue on the write's first date. The write's slices at the first venue
// answer 200 and leave the leave model exactly as it was -- every leave record and step whole, and no leave.* trail row:
// a slice of the connected system's never ends a label, at its own unit or beside it. CONTROL: the snapshot holds both
// records, and the write wrote its slices.
func TestShiftsWrite_AnAPISliceWritesNothingToLeave(t *testing.T) {
	w := newPlanWriteWorld(t)
	r, b := w.r, w.b
	w.leaveOn(b.emp, w.day.AddDays(3))
	w.restLabel(b.emp, w.venue2, w.day)
	leave := func() string {
		var s string
		if err := r.owner.QueryRow(w.ctx, `SELECT concat_ws(' # ',
		        (SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND action LIKE 'leave.%'),
		        (SELECT coalesce(string_agg(to_jsonb(l)::text, ' | ' ORDER BY l.id), '') FROM leave_records l WHERE l.tenant_id = $1),
		        (SELECT coalesce(string_agg(to_jsonb(s)::text, ' | ' ORDER BY s.id), '') FROM leave_steps s WHERE s.tenant_id = $1))`,
			b.id).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	if n := r.ownerCount(`SELECT count(*) FROM leave_records WHERE tenant_id = $1 AND employee_id = $2`, b.id, b.emp); n != 2 {
		t.Fatalf("PREMISE: %d leave records of the person, want the approved day and the label", n)
	}
	before := leave()
	got := r.do(http.MethodPut, planWritePath(b.code+"-EMP"), b.raw,
		planWriteBody(b.code+"-LOC", nil, []workweek.Date{w.day, w.day.AddDays(1)}, [2]string{"09:00", "17:00"}))
	if got.Code != http.StatusOK || len(answerIDs(t, got)) != 2 {
		t.Fatalf("the write beside the label: %d %s, want 200 and two slices", got.Code, got.Body.String())
	}
	if after := leave(); after != before {
		t.Errorf("the write changed the leave model:\n before %s\n after  %s", before, after)
	}
	if n := r.ownerCount(`SELECT count(*) FROM planned_shifts WHERE tenant_id = $1 AND employee_id = $2 AND source = 'api'`, b.id, b.emp); n != 2 {
		t.Errorf("CONTROL: %d of the connected system's rows, want the write's 2", n)
	}
}
