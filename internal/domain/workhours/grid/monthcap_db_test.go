package grid_test

import (
	"log/slog"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/domain/ledger"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/workhours/grid"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
)

// TestGridDB_AMonthPastTheCapLeavesTheWeekDrawn (m17-batch-bdrows): the grid reads the columns' month with the week's
// figures, once -- and a month past ledger.ReportEventCap is not the week's refusal. A home person works two 9 h days
// in the grid's week; another home person has ReportEventCap+1 records in another week of the same owning month, from
// its Wednesday 00:00 ten seconds apart (about 56 h, inside that week, so the grid's ±24 h read does not reach them).
// CONTROL: before those records the columns are read. After them the month is past the cap and the week is not: the
// grid is drawn (no TooMany), the worker's Total is 1080, and the columns say OvertimeTooMany with no figure -- and,
// counted on a recording service, the month is read once: two countable reads (the month past the cap, then the week
// alone) and one cutoff read; the fold takes the mark and reads no month of its own.
func TestGridDB_AMonthPastTheCapLeavesTheWeekDrawn(t *testing.T) {
	w, svc, _ := newGridWorld(t)
	svc = w.overtimeService(svc)
	worker, bulk := w.person(w.a), w.person(w.a)
	w.workDays(worker, 0, 1)
	var other workweek.Week
	for _, wk := range w.week.OwningMonth().Weeks() {
		if wk != w.week {
			other = wk
			break
		}
	}
	if other == (workweek.Week{}) {
		t.Fatalf("PREMISE: the month of %s has no other week", w.week)
	}

	q := workhours.GridQuery{TenantID: w.tenant, Unit: tenant.Unit{LocationID: w.a}, Week: w.week, View: permission.ViewAll(),
		CardView: permission.ViewAll(), Overtime: &workhours.OvertimeAsk{WeekOver: workweek.WeekOverSundayBusinessDay, Now: w.over()}}
	g, err := svc.Grid(w.ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if g.Overtime != workhours.OvertimeRead || g.TooMany {
		t.Fatalf("CONTROL: state %v, too many %v; want OvertimeRead and the grid drawn", g.Overtime, g.TooMany)
	}

	d := other.Monday().AddDays(2)
	from := time.Date(d.Year, time.Month(d.Month), d.Day, 0, 0, 0, 0, w.zone)
	if err := pgx.BeginFunc(w.ctx, w.owner, func(tx pgx.Tx) error {
		if _, err := tx.Exec(w.ctx, `SELECT set_config('app.tenant_id', $1, true)`, w.tenant.String()); err != nil {
			return err
		}
		_, err := tx.Exec(w.ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type)
		                          SELECT $1, $2, $3, $4::timestamptz + i * interval '10 seconds', 'ok', 'qr', CASE WHEN i % 2 = 0 THEN 'out' ELSE 'in' END
		                          FROM generate_series(1, $5::int) AS i`, w.tenant, bulk, w.a, from, ledger.ReportEventCap+1)
		return err
	}); err != nil {
		t.Fatalf("the other week's records: %v", err)
	}

	var sent []statement
	rec, err := grid.New(recordingDB{data: w.data, sent: &sent}, nil, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	rec = w.overtimeService(rec)
	g, err = rec.Grid(w.ctx, q)
	if err != nil {
		t.Fatalf("the grid fails: %v; want the week drawn without the columns", err)
	}
	counts := map[string]int{}
	for _, st := range sent {
		counts[firstWords(st.sql)]++
	}
	if counts["ListCountablePunches"] != 2 || counts["ListBusinessDayRowsOfPeople"] != 1 {
		t.Errorf("the capped grid sent ListCountablePunches ×%d and ListBusinessDayRowsOfPeople ×%d; want ×2 (the month, "+
			"then the week alone) and ×1", counts["ListCountablePunches"], counts["ListBusinessDayRowsOfPeople"])
	}
	if g.TooMany {
		t.Fatalf("the grid says too many; want the week drawn (its own read is under the cap)")
	}
	if g.Overtime != workhours.OvertimeTooMany || g.FixedTotal != nil || g.OvertimeTotal != nil {
		t.Errorf("state %v, footer %s / %s; want OvertimeTooMany and no column footer", g.Overtime, num(g.FixedTotal), num(g.OvertimeTotal))
	}
	if r := rowOf(t, g, worker); r.Total != 1080 || r.Fixed != nil || r.Overtime != nil {
		t.Errorf("the worker: Total %d, Fixed %s, Overtime %s; want 1080 and neither column", r.Total, num(r.Fixed), num(r.Overtime))
	}
}
