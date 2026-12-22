package grid_test

import (
	"errors"
	"testing"

	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
)

// TestExportDB_TheGridsFiguresThenTheLocks (M17-36 Kabul 5, 6): the export of A over last week and the first day of
// this one carries the grid's own scoped minutes (Wednesday 240 at A; B's 180 elsewhere is in no cell and no total);
// locked, a later pair of the same person and a visitor's pair leave the file at the lock's figures -- the visitor is
// After the lock, live and in no total, and the week counts its four late rows.
func TestExportDB_TheGridsFiguresThenTheLocks(t *testing.T) {
	w, svc, locks := newGridWorld(t)
	p := w.person(w.a)
	visitor := w.person(w.b)
	w.tap(p, w.a, 2, 9, "in")
	w.tap(p, w.a, 2, 13, "out")
	w.tap(p, w.b, 2, 14, "in")
	w.tap(p, w.b, 2, 17, "out")
	unit := tenant.Unit{LocationID: w.a}
	rng := workweek.Range{From: w.week.Monday(), Through: w.week.Next().Monday()}
	q := workhours.ExportQuery{TenantID: w.tenant, Unit: unit, Range: rng, View: permission.ViewAll()}
	wed := w.week.Monday().AddDays(2)

	e, err := svc.Export(w.ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	g, err := svc.Grid(w.ctx, workhours.GridQuery{TenantID: w.tenant, Unit: unit, Week: w.week, View: permission.ViewAll()})
	if err != nil {
		t.Fatal(err)
	}
	if len(e.Rows) != 1 || e.Rows[0].EmployeeID != p {
		t.Fatalf("the open export's rows %+v, want the home person alone", e.Rows)
	}
	if got, want := e.Rows[0].Days[wed].Minutes, rowOf(t, g, p).Cells[2].Minutes; got != want || got != 240 || e.Rows[0].Total != 240 {
		t.Errorf("Wednesday %d (grid %d), total %d; want the grid's 240 and no elsewhere minute", got, want, e.Rows[0].Total)
	}
	if len(e.Weeks) != 2 || e.Weeks[0].Locked || len(e.After) != 0 {
		t.Errorf("open: weeks %+v, after %+v", e.Weeks, e.After)
	}

	if _, err := locks.Lock(w.ctx, gridActor{w.tenant, w.head}, unit, w.week); err != nil {
		t.Fatalf("PREMISE: head office locks the week: %v", err)
	}
	w.tap(p, w.a, 3, 9, "in")
	w.tap(p, w.a, 3, 10, "out")
	w.tap(visitor, w.a, 3, 11, "in")
	w.tap(visitor, w.a, 3, 12, "out")

	e, err = svc.Export(w.ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if len(e.Rows) != 1 || e.Rows[0].EmployeeID != p || e.Rows[0].Total != 240 || e.Rows[0].Days[wed.AddDays(1)].Minutes != 0 {
		t.Errorf("locked: rows %+v, want the person at the lock's 240", e.Rows)
	}
	if len(e.After) != 1 || e.After[0].EmployeeID != visitor || e.After[0].Total != 60 {
		t.Errorf("locked: after %+v, want the visitor's live 60", e.After)
	}
	if !e.Weeks[0].Locked || e.Weeks[0].Late != 4 || e.Weeks[1].Locked {
		t.Errorf("locked: weeks %+v, want last week locked with 4 late rows", e.Weeks)
	}

	if _, err := svc.Export(w.ctx, workhours.ExportQuery{TenantID: w.tenant, Unit: unit, Range: workweek.Range{From: rng.From, Through: rng.From.AddDays(62)}, View: permission.ViewAll()}); !errors.Is(err, workhours.ErrExportRange) {
		t.Errorf("63 days: %v, want ErrExportRange", err)
	}
}
