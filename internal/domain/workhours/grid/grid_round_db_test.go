package grid_test

import (
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/leave"
	"github.com/atknatk/tappa/internal/domain/ledger"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
)

// datedCutoff writes the person's dated business day (M17-28's history, a backfill row) from eight weeks before the
// world's week.
func (w *gridWorld) datedCutoff(person uuid.UUID, cutoff string) {
	w.t.Helper()
	tx, err := w.owner.Begin(w.ctx)
	if err != nil {
		w.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(w.ctx) }()
	if _, err := tx.Exec(w.ctx, `SELECT set_config('app.tenant_id', $1, true)`, w.tenant.String()); err != nil {
		w.t.Fatal(err)
	}
	if _, err := tx.Exec(w.ctx, `INSERT INTO employee_day_cutoff_history (tenant_id, employee_id, effective_from, day_cutoff, source)
	                             VALUES ($1, $2, $3::date, $4::time, 'backfill')`,
		w.tenant, person, w.week.Monday().AddDays(-56).String(), cutoff); err != nil {
		w.t.Fatalf("a dated cutoff: %v", err)
	}
	if err := tx.Commit(w.ctx); err != nil {
		w.t.Fatal(err)
	}
}

// TestGridDB_B2TheGridAndHoursReadOneCutoff (M17-34 B2): a home person whose DATED cutoff (10:00) differs from the
// profile coalesce (the business's 05:00). Wednesday 08:00-09:00 belongs to Tuesday's business day by the dated rows and
// to Wednesday's by the coalesce. The grid's daily minutes (the unit's plus the elsewhere box: the full run, EW-04)
// equal ledger.Hours' and the Timesheet's Daily on every day of the week -- one cutoff reader (ledger.ParityCutoffs).
// POSITIVE CONTROL (in the test): the same punches through ledger.ParityDays with the coalesce's cutoff put the hour on
// Wednesday, so a reader still on the coalesce disagrees with the grid by a day -- the equality is not vacuous.
func TestGridDB_B2TheGridAndHoursReadOneCutoff(t *testing.T) {
	w, svc, _ := newGridWorld(t)
	p := w.person(w.a)
	w.datedCutoff(p, "10:00")
	w.tap(p, w.a, 2, 8, "in")
	w.tap(p, w.a, 2, 9, "out")
	w.tap(p, w.a, 3, 11, "in")
	w.tap(p, w.a, 3, 13, "out")

	var coalesce time.Duration
	var micros int64
	if err := w.owner.QueryRow(w.ctx, `SELECT extract(epoch FROM coalesce(e.day_cutoff, d.day_cutoff, l.day_cutoff, t.day_cutoff)::time)::bigint * 1000000
	        FROM employees e JOIN tenants t ON t.id = e.tenant_id
	        LEFT JOIN departments d ON d.id = e.department_id AND d.tenant_id = e.tenant_id
	        LEFT JOIN locations l ON l.id = e.location_id AND l.tenant_id = e.tenant_id
	       WHERE e.id = $1`, p).Scan(&micros); err != nil {
		t.Fatal(err)
	}
	coalesce = time.Duration(micros) * time.Microsecond
	if coalesce != 5*time.Hour {
		t.Fatalf("PREMISE: the profile coalesce is %v, want the business's 05:00 (the dated row says 10:00)", coalesce)
	}

	g, err := svc.Grid(w.ctx, workhours.GridQuery{TenantID: w.tenant, Unit: tenant.Unit{LocationID: w.a}, Week: w.week,
		View: permission.ViewAll(), CardView: permission.ViewAll()})
	if err != nil {
		t.Fatal(err)
	}
	r := rowOf(t, g, p)
	var gridDays [7]int64
	for i := range 7 {
		gridDays[i] = r.Cells[i].Minutes
	}
	for _, e := range r.Elsewhere {
		for i := range 7 {
			if w.week.Monday().AddDays(i) == e.Date {
				gridDays[i] += e.Minutes
			}
		}
	}
	if gridDays[1] != 60 || gridDays[2] != 0 || gridDays[3] != 120 {
		t.Errorf("the grid's days %v, want Tuesday 60 (the dated 10:00), Wednesday 0, Thursday 120", gridDays)
	}

	r2, err := ledger.NewReader(w.data, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	r2.UseParity(func(id uuid.UUID) bool { return id == w.tenant })
	report, err := r2.Hours(w.ctx, w.tenant, ledger.ReportFilter{Day: w.week.Monday(), View: permission.ViewAll()})
	if err != nil {
		t.Fatal(err)
	}
	page, err := r2.Timesheet(w.ctx, w.tenant, ledger.TimesheetQuery{From: w.week.Monday(), To: w.week.Sunday(), Limit: 10, Bound: 10 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	daily := map[string][]time.Duration{}
	for _, ph := range report.People {
		if ph.EmployeeID == p {
			daily["Hours"] = ph.Daily
		}
	}
	for _, tp := range page.People {
		if tp.Employee.ID == p {
			daily["Timesheet"] = tp.Hours.Daily
		}
	}
	for _, name := range []string{"Hours", "Timesheet"} {
		d := daily[name]
		if len(d) != 7 {
			t.Errorf("%s: %d days for the person, want the week's 7", name, len(d))
			continue
		}
		for i := range 7 {
			if int64(d[i]/time.Minute) != gridDays[i] {
				t.Errorf("%s day %d: %v, the grid's %d minutes -- two cutoff readers", name, i, d[i], gridDays[i])
			}
		}
	}

	// The positive control: the coalesce's cutoff through the same function moves the hour to Wednesday.
	at := func(i, hh int) time.Time {
		d := w.week.Monday().AddDays(i)
		return time.Date(d.Year, time.Month(d.Month), d.Day, hh, 0, 0, 0, w.zone)
	}
	punches := []ledger.ParityPunch{
		{ID: uuid.New(), EmployeeID: p, At: at(2, 8), LocationID: w.a, Direction: "in", Source: "auto", Class: ledger.CountableClass("ok", "")},
		{ID: uuid.New(), EmployeeID: p, At: at(2, 9), LocationID: w.a, Direction: "out", Source: "auto", Class: ledger.CountableClass("ok", "")},
	}
	fixed := map[uuid.UUID]workweek.CutoffOf{p: func(workweek.Date) (time.Duration, bool) { return coalesce, true }}
	old, err := ledger.ParityDays(punches, fixed, w.week.Range(), w.zone, nil)
	if err != nil {
		t.Fatal(err)
	}
	wednesday := false
	for _, d := range old[p].Days {
		if d.Date == w.week.Monday().AddDays(2) && d.TotalMinutes == 60 {
			wednesday = true
		}
	}
	if !wednesday {
		t.Fatalf("POSITIVE CONTROL: the coalesce's cutoff does not put the hour on Wednesday (%+v) -- the test proves nothing", old[p].Days)
	}
}

// TestGridDB_B3OneParityMismatchDayIsOnTheList (M17-31 choice 13 (6)): a home person's Wednesday recorded in, in -- one
// parity_mismatch, two raw records -- makes the pre-lock list's review-warned days 1 and nothing else of (5)-(7), so the
// list is not "Nothing is open."; the confirmation's eight items read the same computation the grid draws.
func TestGridDB_B3OneParityMismatchDayIsOnTheList(t *testing.T) {
	w, svc, locks := newGridWorld(t)
	p := w.person(w.a)
	w.tap(p, w.a, 2, 9, "in")
	w.tap(p, w.a, 2, 13, "in")
	labels, err := leave.New(w.data, w.trail)
	if err != nil {
		t.Fatal(err)
	}
	locks.CountLeave(labels)
	locks.CountDays(svc)
	open, err := locks.PreLock(w.ctx, w.tenant, tenant.Unit{LocationID: w.a}, w.week)
	if err != nil {
		t.Fatal(err)
	}
	if open.ReviewDays != 1 || open.OddRawDays != 0 || open.LeaveOnPunched != 0 || open.NoPunch != 0 {
		t.Errorf("the list %+v, want ReviewDays 1 and none of the other day items", open)
	}
	if open.Nothing() {
		t.Error("a review-warned day: the list says nothing is open")
	}
}

// TestGridDB_B4AVisitorsHomeLockIsTheirs (PAGES §B.6): with B's week locked, a visitor homed at B carries HomeLocked on
// A's grid and A's own row does not -- the flag is the person's HOME unit's lock, not the grid's.
func TestGridDB_B4AVisitorsHomeLockIsTheirs(t *testing.T) {
	w, svc, locks := newGridWorld(t)
	own := w.person(w.a)
	visitor := w.person(w.b)
	w.tap(own, w.a, 1, 9, "in")
	w.tap(own, w.a, 1, 12, "out")
	w.tap(visitor, w.a, 1, 13, "in")
	w.tap(visitor, w.a, 1, 15, "out")
	gridLockWait(t, "PREMISE: head office locks B's week", func() error {
		_, err := locks.Lock(w.ctx, gridActor{w.tenant, w.head}, tenant.Unit{LocationID: w.b}, w.week)
		return err
	})
	g, err := svc.Grid(w.ctx, workhours.GridQuery{TenantID: w.tenant, Unit: tenant.Unit{LocationID: w.a}, Week: w.week,
		View: permission.ViewAll(), CardView: permission.ViewAll()})
	if err != nil {
		t.Fatal(err)
	}
	if g.Lock.Locked {
		t.Fatal("PREMISE: A's own week is open")
	}
	if v := rowOf(t, g, visitor); !v.Visitor || !v.HomeLocked {
		t.Errorf("the visitor from B: visitor %v, HomeLocked %v; want true, true", v.Visitor, v.HomeLocked)
	}
	if a := rowOf(t, g, own); a.Visitor || a.HomeLocked {
		t.Errorf("A's own row: visitor %v, HomeLocked %v; want false, false", a.Visitor, a.HomeLocked)
	}
}
