package grid_test

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/domain/ledger"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
)

// TestGridDB_AMonthPastTheCapLocksInPhaseDForm (the lens's ORTA on 87f01d76): the freezer's month read passes
// ledger.ReportEventCap while the locked week's own read stays under it. The lock goes ahead -- the payroll hours are
// locked -- and its rows are Phase D's (figures_version NULL): a cut month read is not frozen.
//
// The month's extra records sit in another week the month owns, from its Wednesday 00:00, ten seconds apart (about
// 56 h, so the locked week's ±24 h read reaches none of them). CONTROL: the same person's lock before those records
// writes version 2, so the NULL is the cap's and not a missing reader.
//
// T8 (a): the locked grid then reads the Phase D row's Planned and Difference as not computed; its Fixed and Overtime say
// too many, because the grid's own month read passes the cap too (the page's "too many", the lens's copy LOW left as is).
func TestGridDB_AMonthPastTheCapLocksInPhaseDForm(t *testing.T) {
	w, svc, locks := newGridWorld(t)
	// The freezer is the same service: the lock writes Phase E figures once the reader is on.
	w.snapshotService(svc)
	p := w.person(w.a)
	w.staff(p, "monthly")
	w.workDays(p, 0, 1, 2, 3, 4)
	unit := tenant.Unit{LocationID: w.a}
	actor := gridActor{w.tenant, w.head}

	gridLockWait(t, "CONTROL: head office locks the week", func() error {
		_, err := locks.Lock(w.ctx, actor, unit, w.week)
		return err
	})
	if f, ok := w.frozenRows()[p]; !ok || f.version == nil || *f.version != 2 {
		t.Fatalf("CONTROL: the lock under the cap wrote version %s (in the snapshot: %v); want 2", val(f.version), ok)
	}
	gridLockWait(t, "CONTROL: head office unlocks the week", func() error {
		_, err := locks.Unlock(w.ctx, actor, unit, w.week)
		return err
	})

	var other workweek.Week
	found := false
	for _, wk := range w.week.OwningMonth().Weeks() {
		if wk != w.week {
			other, found = wk, true
			break
		}
	}
	if !found {
		t.Fatalf("PREMISE: the month of %s owns no other week", w.week)
	}
	d := other.Monday().AddDays(2)
	from := time.Date(d.Year, time.Month(d.Month), d.Day, 0, 0, 0, 0, w.zone)
	// tap's own shape: one transaction in the business's context.
	if err := pgx.BeginFunc(w.ctx, w.owner, func(tx pgx.Tx) error {
		if _, err := tx.Exec(w.ctx, `SELECT set_config('app.tenant_id', $1, true)`, w.tenant.String()); err != nil {
			return err
		}
		_, err := tx.Exec(w.ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type)
		                          SELECT $1, $2, $3, $4::timestamptz + i * interval '10 seconds', 'ok', 'qr', CASE WHEN i % 2 = 0 THEN 'out' ELSE 'in' END
		                          FROM generate_series(1, $5::int) AS i`, w.tenant, p, w.a, from, ledger.ReportEventCap+1)
		return err
	}); err != nil {
		t.Fatalf("the week of %s's records: %v", other, err)
	}

	// The lock's success past the cap is under test; a lock timeout is not the refusal it checks, so it is retried and
	// said (gridLockWait); any other error fails as before.
	gridLockWait(t, "the month past the cap refused the lock (want the lock written in Phase D form)", func() error {
		_, err := locks.Lock(w.ctx, actor, unit, w.week)
		return err
	})
	f, ok := w.frozenRows()[p]
	if !ok {
		t.Fatal("the lock past the month cap has no snapshot row for the person")
	}
	if f.version != nil || f.worked != nil || f.owed != nil || f.planned != nil || f.unbucketed != nil || f.credit != nil || f.applies != nil {
		t.Errorf("the lock past the month cap: version %s, worked %s, owed %s, planned %s, unbucketed %s, credit %s, applies %s; want a Phase D row (all NULL)",
			val(f.version), val(f.worked), val(f.owed), val(f.planned), val(f.unbucketed), val(f.credit), val(f.applies))
	}
	g, err := svc.Grid(w.ctx, workhours.GridQuery{TenantID: w.tenant, Unit: unit, Week: w.week, View: permission.ViewAll(),
		CardView: permission.ViewAll(), Overtime: &workhours.OvertimeAsk{WeekOver: workweek.WeekOverSundayBusinessDay, Now: w.over()},
		Planned: true})
	if err != nil {
		t.Fatal(err)
	}
	if r := rowOf(t, g, p); g.Overtime != workhours.OvertimeTooMany || !g.Planned || !r.PlanNotComputed || r.Planned != nil ||
		r.Difference != nil || r.Fixed != nil || r.Overtime != nil {
		t.Errorf("the locked grid past the month cap: overtime %v, planned read %v, plan not computed %v, Planned %s, Difference %s, "+
			"Fixed %s, Overtime %s; want too many, read, not computed, no value", g.Overtime, g.Planned, r.PlanNotComputed,
			num(r.Planned), num(r.Difference), num(r.Fixed), num(r.Overtime))
	}
}
