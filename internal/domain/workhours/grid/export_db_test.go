package grid_test

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/domain/ledger"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/workhours/grid"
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

	gridLockWait(t, "PREMISE: head office locks the week", func() error {
		_, err := locks.Lock(w.ctx, gridActor{w.tenant, w.head}, unit, w.week)
		return err
	})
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

// TestExportDB_TheBranchAndHeadOfficeExportTheirGrids (M17-36 Kabul 15): on TestGridDB_TheBranchReadsHeadOfficesFigures'
// fixture -- p with pairs at A and at B, a visitor whose profile is at B with 240 minutes at A -- the export of A's week
// in head office's view and in A's branch view each holds the page's own (labelled) grid of the same view: the same
// people, and per person each day's minutes and punched bit and the total; the visitor's total is 240 and p's leaves
// B's 120 out.
func TestExportDB_TheBranchAndHeadOfficeExportTheirGrids(t *testing.T) {
	w, svc, _ := newGridWorld(t)
	page := w.labelled()
	p, visitor := w.person(w.a), w.person(w.b)
	w.tap(p, w.a, 1, 9, "in")
	w.tap(p, w.a, 1, 12, "out")
	w.tap(p, w.b, 1, 13, "in")
	w.tap(p, w.b, 1, 15, "out")
	w.tap(visitor, w.a, 4, 10, "in")
	w.tap(visitor, w.a, 4, 14, "out")
	unit := tenant.Unit{LocationID: w.a}
	for _, tc := range []struct {
		name string
		view permission.View
	}{{"head office", permission.ViewAll()}, {"the A branch", permission.ViewOf(w.a)}} {
		t.Run(tc.name, func(t *testing.T) {
			g, err := page.Grid(w.ctx, workhours.GridQuery{TenantID: w.tenant, Unit: unit, Week: w.week, View: tc.view, CardView: tc.view})
			if err != nil {
				t.Fatal(err)
			}
			e, err := svc.Export(w.ctx, workhours.ExportQuery{TenantID: w.tenant, Unit: unit, Range: w.week.Range(), View: tc.view})
			if err != nil {
				t.Fatal(err)
			}
			if len(e.After) != 0 {
				t.Errorf("an open week's export has %d rows after the lock", len(e.After))
			}
			exported := map[uuid.UUID]workhours.ExportRow{}
			for _, r := range e.Rows {
				exported[r.EmployeeID] = r
			}
			if len(exported) != len(g.Rows) {
				t.Fatalf("the export's people %d, the grid's %d", len(exported), len(g.Rows))
			}
			for _, r := range g.Rows {
				x, ok := exported[r.EmployeeID]
				if !ok {
					t.Errorf("the grid's %s is not in the export", r.EmployeeID)
					continue
				}
				if x.Total != r.Total {
					t.Errorf("%s: the export's total %d, the grid's %d", r.EmployeeID, x.Total, r.Total)
				}
				for _, c := range r.Cells {
					if d := x.Days[c.Date]; d.Minutes != c.Minutes || d.Punched != c.Punched {
						t.Errorf("%s on %s: the export's %+v, the grid's %d minutes, punched %v", r.EmployeeID, c.Date, d, c.Minutes, c.Punched)
					}
				}
			}
			if got := exported[visitor].Total; got != 240 {
				t.Errorf("the visitor's total %d, want 240", got)
			}
			if got := exported[p].Total; got != 180 {
				t.Errorf("p's total %d, want 180 (A's pair alone; B's 120 is in no cell)", got)
			}
		})
	}
}

// TestExportDB_TheCapIsTheFilesToo (M17-36 security review, LOW): two weeks each under ledger.ReportEventCap --
// 12,000 records from each week's Wednesday 00:00, ten seconds apart (about 33 h, so neither week's ±24 h read reaches
// the other's) -- export alone (CONTROL: a file each); together the file's read passes the cap and there is no file.
func TestExportDB_TheCapIsTheFilesToo(t *testing.T) {
	const each = 12000
	if 2*each <= ledger.ReportEventCap || each >= ledger.ReportEventCap {
		t.Fatalf("the fixture's %d per week no longer straddles the cap %d", each, ledger.ReportEventCap)
	}
	w, svc, _ := newGridWorld(t)
	p := w.person(w.a)
	first, second := w.week.Prev(), w.week
	for _, week := range []workweek.Week{first, second} {
		d := week.Monday().AddDays(2)
		from := time.Date(d.Year, time.Month(d.Month), d.Day, 0, 0, 0, 0, w.zone)
		// tap's own shape: one transaction in the business's context.
		if err := pgx.BeginFunc(w.ctx, w.owner, func(tx pgx.Tx) error {
			if _, err := tx.Exec(w.ctx, `SELECT set_config('app.tenant_id', $1, true)`, w.tenant.String()); err != nil {
				return err
			}
			_, err := tx.Exec(w.ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type)
			                          SELECT $1, $2, $3, $4::timestamptz + i * interval '10 seconds', 'ok', 'qr', CASE WHEN i % 2 = 0 THEN 'out' ELSE 'in' END
			                          FROM generate_series(1, $5::int) AS i`, w.tenant, p, w.a, from, each)
			return err
		}); err != nil {
			t.Fatalf("the week of %s's records: %v", week, err)
		}
	}
	unit := tenant.Unit{LocationID: w.a}
	export := func(r workweek.Range) error {
		_, err := svc.Export(w.ctx, workhours.ExportQuery{TenantID: w.tenant, Unit: unit, Range: r, View: permission.ViewAll()})
		return err
	}
	for _, week := range []workweek.Week{first, second} {
		if err := export(week.Range()); err != nil {
			t.Fatalf("CONTROL: the week of %s alone: %v, want a file", week, err)
		}
	}
	if err := export(workweek.Range{From: first.Monday(), Through: second.Sunday()}); !errors.Is(err, grid.ErrTooMany) {
		t.Fatalf("the two weeks together: %v, want ErrTooMany", err)
	}
}
