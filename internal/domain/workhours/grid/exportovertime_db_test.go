package grid_test

import (
	"testing"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
)

// TestExportDB_AWeekFileCarriesTheGridsColumns (M17-39 T15 (a)): a Week-mode export -- the world's Monday to Sunday --
// asked as the page asks carries each row's Fixed Hours and Overtime and their sums exactly as the grid of that week
// draws them (one path: the grid's own read). The same ask over two days of the week (a Custom range) reads neither.
func TestExportDB_AWeekFileCarriesTheGridsColumns(t *testing.T) {
	w, svc, _ := newGridWorld(t)
	svc = w.overtimeService(svc)
	over, visitor := w.person(w.a), w.person(w.b)
	w.staff(over, "monthly")
	w.staff(visitor, "monthly")
	w.workDays(over, 0, 1, 2, 3, 4)
	w.workDays(visitor, 1)

	unit := tenant.Unit{LocationID: w.a}
	ask := &workhours.OvertimeAsk{WeekOver: workweek.WeekOverSundayBusinessDay, Now: w.over()}
	g, err := svc.Grid(w.ctx, workhours.GridQuery{TenantID: w.tenant, Unit: unit, Week: w.week, View: permission.ViewAll(),
		CardView: permission.ViewAll(), Overtime: ask})
	if err != nil {
		t.Fatal(err)
	}
	if g.Overtime != workhours.OvertimeRead {
		t.Fatalf("PREMISE: the grid read no columns (%v)", g.Overtime)
	}
	e, err := svc.Export(w.ctx, workhours.ExportQuery{TenantID: w.tenant, Unit: unit, Range: w.week.Range(), View: permission.ViewAll(),
		Overtime: ask})
	if err != nil {
		t.Fatal(err)
	}
	if e.Overtime != workhours.OvertimeRead || num(e.FixedTotal) != num(g.FixedTotal) || num(e.OvertimeTotal) != num(g.OvertimeTotal) {
		t.Errorf("the file's columns %v, sums %s / %s; the grid's %s / %s", e.Overtime, num(e.FixedTotal), num(e.OvertimeTotal),
			num(g.FixedTotal), num(g.OvertimeTotal))
	}
	exported := map[uuid.UUID]workhours.ExportRow{}
	for _, r := range e.Rows {
		exported[r.EmployeeID] = r
	}
	for _, id := range []uuid.UUID{over, visitor} {
		r, x := rowOf(t, g, id), exported[id]
		if num(x.Fixed) != num(r.Fixed) || num(x.Overtime) != num(r.Overtime) {
			t.Errorf("%v: the file's %s / %s, the grid's %s / %s", id, num(x.Fixed), num(x.Overtime), num(r.Fixed), num(r.Overtime))
		}
	}
	if num(exported[over].Overtime) != "300" || num(exported[visitor].Fixed) != "—" {
		t.Errorf("CONTROL: over's Overtime %s (want 300), the visitor's Fixed %s (want —)", num(exported[over].Overtime),
			num(exported[visitor].Fixed))
	}

	custom, err := svc.Export(w.ctx, workhours.ExportQuery{TenantID: w.tenant, Unit: unit, View: permission.ViewAll(), Overtime: ask,
		Range: workweek.Range{From: w.week.Monday(), Through: w.week.Monday().AddDays(1)}})
	if err != nil {
		t.Fatal(err)
	}
	if custom.Overtime != workhours.OvertimeNotRead || custom.FixedTotal != nil {
		t.Errorf("a two-day range read the columns (%v)", custom.Overtime)
	}
	for _, r := range custom.Rows {
		if r.Fixed != nil || r.Overtime != nil {
			t.Errorf("a two-day range's %v carries %s / %s", r.EmployeeID, num(r.Fixed), num(r.Overtime))
		}
	}
}
