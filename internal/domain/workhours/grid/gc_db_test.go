package grid_test

import (
	"testing"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
)

// TestGridDB_GC01To04OnTheCardsNumbers (M17-39 Kabul 1): GC-01…04 on the card's own figures, where
// TestGridDB_FixedAndOvertimeFromTheReader and TestGridDB_PlannedAndDifference keep this world's. A's grid of the
// world's week, head office's view, the week over, the columns and the plan both asked; 40 h monthly full-time
// contracts unless named.
//   - GC-01, over: 42 h at home (four 9 h days and a 6 h one): Fixed 2400, Overtime +120;
//   - GC-01, under: 32 h at home (three 9 h days and a 5 h one): Fixed 2400, Overtime -480;
//   - GC-02, visitor (home B): 10 h here: Fixed "—", Overtime +600, the whole Total;
//   - GC-03: hourly, daily, no contract and part-time: "—" both;
//   - GC-04, credited: a 48 h contract (a leave day 480 minutes) and an approved sick Friday: Fixed 2400; 38 h worked
//     against a 36 h plan (four 9 h slices): Planned 2160, Difference +120, Overtime -120;
//   - unplanned: every row without a plan in A reads Planned and Difference "—".
//
// The footer sums the drawn values with their sign.
func TestGridDB_GC01To04OnTheCardsNumbers(t *testing.T) {
	w, svc, _ := newGridWorld(t)
	svc = w.overtimeService(svc)
	over, under, visitor := w.person(w.a), w.person(w.a), w.person(w.b)
	hourly, daily, none, partTime, credited := w.person(w.a), w.person(w.a), w.person(w.a), w.person(w.a), w.person(w.a)
	for _, p := range []uuid.UUID{over, under, visitor, none, partTime, credited} {
		w.staff(p, "monthly")
	}
	w.staff(hourly, "hourly")
	w.staff(daily, "daily")
	w.markedExec(w.head, `UPDATE employees SET fixed_hours = 0 WHERE tenant_id = $1 AND id = $2`, w.tenant, none)
	w.markedExec(w.head, `UPDATE employees SET employment_type = 'part_time' WHERE tenant_id = $1 AND id = $2`, w.tenant, partTime)
	w.markedExec(w.head, `UPDATE employees SET fixed_hours = 48 WHERE tenant_id = $1 AND id = $2`, w.tenant, credited)

	w.workDays(over, 0, 1, 2, 3)
	w.tap(over, w.a, 4, 9, "in")
	w.tap(over, w.a, 4, 15, "out")
	w.workDays(under, 0, 1, 2)
	w.tap(under, w.a, 3, 9, "in")
	w.tap(under, w.a, 3, 14, "out")
	w.tap(visitor, w.a, 1, 8, "in")
	w.tap(visitor, w.a, 1, 18, "out")
	for _, p := range []uuid.UUID{hourly, daily, none, partTime} {
		w.workDays(p, 0)
	}
	w.workDays(credited, 0, 1, 2)
	w.tap(credited, w.a, 3, 9, "in")
	w.tap(credited, w.a, 3, 20, "out")
	for i := range 4 {
		w.planAt(credited, w.a, i, "09:00", "18:00")
	}
	w.sickDay(credited, 4)

	g, err := svc.Grid(w.ctx, workhours.GridQuery{TenantID: w.tenant, Unit: tenant.Unit{LocationID: w.a}, Week: w.week,
		View: permission.ViewAll(), CardView: permission.ViewAll(), Planned: true,
		Overtime: &workhours.OvertimeAsk{WeekOver: workweek.WeekOverSundayBusinessDay, Now: w.over()}})
	if err != nil {
		t.Fatal(err)
	}
	if g.Overtime != workhours.OvertimeRead || !g.Planned {
		t.Fatalf("PREMISE: head office's grid reads both pairs; state %v, planned %v", g.Overtime, g.Planned)
	}
	for _, c := range []struct {
		name                     string
		id                       uuid.UUID
		fixed, ot, planned, diff string
	}{
		{"GC-01 over", over, "2400", "120", "—", "—"},
		{"GC-01 under", under, "2400", "-480", "—", "—"},
		{"GC-02 visitor", visitor, "—", "600", "—", "—"},
		{"GC-03 hourly", hourly, "—", "—", "—", "—"},
		{"GC-03 daily", daily, "—", "—", "—", "—"},
		{"GC-03 no contract", none, "—", "—", "—", "—"},
		{"GC-03 part-time", partTime, "—", "—", "—", "—"},
		{"GC-04 credited", credited, "2400", "-120", "2160", "120"},
	} {
		r := rowOf(t, g, c.id)
		got := [4]string{num(r.Fixed), num(r.Overtime), num(r.Planned), num(r.Difference)}
		if want := [4]string{c.fixed, c.ot, c.planned, c.diff}; got != want {
			t.Errorf("%s: Fixed, Overtime, Planned, Difference %v; want %v", c.name, got, want)
		}
	}
	if got := [4]string{num(g.FixedTotal), num(g.OvertimeTotal), num(g.PlannedTotal), num(g.DifferenceTotal)}; got !=
		[4]string{"7200", "120", "2160", "120"} {
		t.Errorf("the footer %v; want [7200 120 2160 120] (the drawn values, sign kept)", got)
	}
}

// TestGridDB_AnEmptyPairLeavesTheFooterBlank (M17-39 choice 4, Kabul 4): both pairs read, and no row carries a value --
// an hourly person and one on no contract, both worked, neither planned --, so every footer total stays nil ("—"):
// a blank is not summed into a 0.
func TestGridDB_AnEmptyPairLeavesTheFooterBlank(t *testing.T) {
	w, svc, _ := newGridWorld(t)
	svc = w.overtimeService(svc)
	hourly, none := w.person(w.a), w.person(w.a)
	w.staff(hourly, "hourly")
	w.staff(none, "monthly")
	w.markedExec(w.head, `UPDATE employees SET fixed_hours = 0 WHERE tenant_id = $1 AND id = $2`, w.tenant, none)
	w.workDays(hourly, 0)
	w.workDays(none, 0)

	g, err := svc.Grid(w.ctx, workhours.GridQuery{TenantID: w.tenant, Unit: tenant.Unit{LocationID: w.a}, Week: w.week,
		View: permission.ViewAll(), CardView: permission.ViewAll(), Planned: true,
		Overtime: &workhours.OvertimeAsk{WeekOver: workweek.WeekOverSundayBusinessDay, Now: w.over()}})
	if err != nil {
		t.Fatal(err)
	}
	if g.Overtime != workhours.OvertimeRead || !g.Planned {
		t.Fatalf("PREMISE: both pairs read; state %v, planned %v", g.Overtime, g.Planned)
	}
	for _, id := range []uuid.UUID{hourly, none} {
		if r := rowOf(t, g, id); r.Fixed != nil || r.Overtime != nil || r.Planned != nil || r.Difference != nil {
			t.Fatalf("PREMISE: %v carries a value", id)
		}
	}
	if got := [4]string{num(g.FixedTotal), num(g.OvertimeTotal), num(g.PlannedTotal), num(g.DifferenceTotal)}; got !=
		[4]string{"—", "—", "—", "—"} {
		t.Errorf("the footer %v; want every total \"—\"", got)
	}
}
