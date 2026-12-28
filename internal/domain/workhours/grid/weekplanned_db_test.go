package grid_test

import (
	"testing"

	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/permission"
)

// TestGridDB_PlannedAndDifference (M17-39 choice 3; GC-04's Difference): head office's grid draws each row's planned
// minutes in the unit and Total less them, signed --
//   - planned: 45 h worked against a 43 h plan in A (four 9 h days and a 7 h one): Planned 2580, Difference +120;
//   - visitor: homed at B, 9 h worked in A against an 8 h slice there: Planned 480, Difference +60;
//   - unplanned: worked, no plan: both nil ("—").
//
// The footer sums the drawn values with their sign (3060, +180). A branch's view (T16 (a)) and a grid not asked read
// no plan: Grid.Planned false and every row nil. Once the week is locked by this world's freezer, which has no overtime
// reader, the snapshot (figures_version NULL) has no planned minutes: the plan is read, and every snapshot row is
// PlanNotComputed with no value and nothing in the footer -- the locked arm never falls back to the live plan (T8 (a)).
// A version 2 snapshot's Planned is TestGridDB_ALockedWeekReadsItsSnapshot's.
func TestGridDB_PlannedAndDifference(t *testing.T) {
	w, svc, locks := newGridWorld(t)
	planned, visitor, unplanned := w.person(w.a), w.person(w.b), w.person(w.a)
	w.workDays(planned, 0, 1, 2, 3, 4)
	for i := range 4 {
		w.planAt(planned, w.a, i, "09:00", "18:00")
	}
	w.planAt(planned, w.a, 4, "09:00", "16:00")
	w.tap(visitor, w.a, 2, 9, "in")
	w.tap(visitor, w.a, 2, 18, "out")
	w.planAt(visitor, w.a, 2, "10:00", "18:00")
	w.workDays(unplanned, 0)

	q := workhours.GridQuery{TenantID: w.tenant, Unit: tenant.Unit{LocationID: w.a}, Week: w.week, View: permission.ViewAll(),
		CardView: permission.ViewAll(), Planned: true}
	g, err := svc.Grid(w.ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if !g.Planned {
		t.Fatal("head office's grid asked for the plan and did not read it")
	}
	for _, c := range []struct {
		name         string
		row          workhours.Row
		planned, dif string
	}{
		{"planned", rowOf(t, g, planned), "2580", "120"},
		{"visitor", rowOf(t, g, visitor), "480", "60"},
		{"unplanned", rowOf(t, g, unplanned), "—", "—"},
	} {
		if num(c.row.Planned) != c.planned || num(c.row.Difference) != c.dif {
			t.Errorf("%s: Planned %s, Difference %s; want %s, %s", c.name, num(c.row.Planned), num(c.row.Difference), c.planned, c.dif)
		}
	}
	if num(g.PlannedTotal) != "3060" || num(g.DifferenceTotal) != "180" {
		t.Errorf("the footer: Planned %s, Difference %s; want 3060, 180", num(g.PlannedTotal), num(g.DifferenceTotal))
	}

	branch := q
	branch.View = permission.ViewOf(w.a)
	notAsked := q
	notAsked.Planned = false
	noPlan := func(name string, q workhours.GridQuery) {
		t.Helper()
		g, err := svc.Grid(w.ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		if g.Planned || g.PlannedTotal != nil || g.DifferenceTotal != nil {
			t.Errorf("%s: the grid read the plan (%v)", name, g.Planned)
		}
		for _, r := range g.Rows {
			if r.Planned != nil || r.Difference != nil {
				t.Errorf("%s: %v carries Planned %s, Difference %s", name, r.EmployeeID, num(r.Planned), num(r.Difference))
			}
		}
	}
	// The live week first, so neither arm passes on the lock's.
	noPlan("a branch's view", branch)
	noPlan("not asked", notAsked)
	gridLockWait(t, "PREMISE: head office locks the week", func() error {
		_, err := locks.Lock(w.ctx, gridActor{w.tenant, w.head}, q.Unit, w.week)
		return err
	})
	g, err = svc.Grid(w.ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if !g.Planned || g.PlannedTotal != nil || g.DifferenceTotal != nil {
		t.Errorf("a Phase D lock: planned read %v, footer %s %s; want read, — and —", g.Planned, num(g.PlannedTotal), num(g.DifferenceTotal))
	}
	for _, r := range g.Rows {
		if r.NotInSnapshot || !r.PlanNotComputed || r.Planned != nil || r.Difference != nil {
			t.Errorf("a Phase D lock: %v not in the snapshot %v, not computed %v, Planned %s, Difference %s; want a snapshot "+
				"row, not computed, no value", r.EmployeeID, r.NotInSnapshot, r.PlanNotComputed, num(r.Planned), num(r.Difference))
		}
	}
}
