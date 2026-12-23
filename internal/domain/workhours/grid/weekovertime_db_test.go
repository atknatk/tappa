package grid_test

import (
	"strconv"
	"testing"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
)

// TestGridDB_FixedAndOvertimeFromTheReader (M17-39 choices 1, 2, 4; GC-01…04 on this world's numbers): A's grid of the
// world's week, asked for the columns in head office's view, on 40 h contracts (a leave day 400 minutes).
//   - over: 45 h at home: Fixed 2400, Overtime +300;
//   - under: 27 h at home: Fixed 2400, Overtime -780 (signed, never netted: T13 (a));
//   - visitor (home B): 9 h here: Fixed "—", Overtime +540, the whole Total;
//   - hourly, part-time, no contract: "—" both (GC-03's gate);
//   - credited: 36 h and an approved sick Friday: Fixed 2000, Overtime +160.
//
// The footer sums the drawn values with their sign. Finished moves only the "week not over" hint. A grid that does
// not ask, a branch view (T6, T9) and a locked week (T7, T10) draw neither column.
func TestGridDB_FixedAndOvertimeFromTheReader(t *testing.T) {
	w, svc, locks := newGridWorld(t)
	svc = w.overtimeService(svc)
	over, under, visitor, hourly, partTime, none, credited := w.person(w.a), w.person(w.a), w.person(w.b), w.person(w.a),
		w.person(w.a), w.person(w.a), w.person(w.a)
	for _, p := range []uuid.UUID{over, under, visitor, partTime, none, credited} {
		w.staff(p, "monthly")
	}
	w.staff(hourly, "hourly")
	w.markedExec(w.head, `UPDATE employees SET employment_type = 'part_time' WHERE tenant_id = $1 AND id = $2`, w.tenant, partTime)
	w.markedExec(w.head, `UPDATE employees SET fixed_hours = 0 WHERE tenant_id = $1 AND id = $2`, w.tenant, none)
	w.workDays(over, 0, 1, 2, 3, 4)
	w.workDays(under, 0, 1, 2)
	w.workDays(visitor, 1)
	w.workDays(hourly, 0)
	w.workDays(partTime, 0)
	w.workDays(none, 0)
	w.workDays(credited, 0, 1, 2, 3)
	w.sickDay(credited, 4)

	unit := tenant.Unit{LocationID: w.a}
	ask := func(done bool) *workhours.OvertimeAsk {
		return &workhours.OvertimeAsk{Finished: func(x workweek.Week) bool { return done && x == w.week }}
	}
	q := workhours.GridQuery{TenantID: w.tenant, Unit: unit, Week: w.week, View: permission.ViewAll(), CardView: permission.ViewAll(),
		Overtime: ask(true)}
	g, err := svc.Grid(w.ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	num := func(v *int64) string {
		if v == nil {
			return "—"
		}
		return strconv.FormatInt(*v, 10)
	}
	for _, c := range []struct {
		name      string
		id        uuid.UUID
		fixed, ot string
	}{
		{"over", over, "2400", "300"},
		{"under", under, "2400", "-780"},
		{"visitor", visitor, "—", "540"},
		{"hourly", hourly, "—", "—"},
		{"part-time", partTime, "—", "—"},
		{"no contract", none, "—", "—"},
		{"credited", credited, "2000", "160"},
	} {
		r := rowOf(t, g, c.id)
		if num(r.Fixed) != c.fixed || num(r.Overtime) != c.ot || r.WeekNotOver {
			t.Errorf("%s: Fixed %s, Overtime %s, week not over %v; want %s, %s, false", c.name, num(r.Fixed), num(r.Overtime),
				r.WeekNotOver, c.fixed, c.ot)
		}
	}
	if num(g.FixedTotal) != "6800" || num(g.OvertimeTotal) != "220" {
		t.Errorf("footer: Fixed %s, Overtime %s; want 6800 and 220 (the drawn values, sign kept)", num(g.FixedTotal), num(g.OvertimeTotal))
	}

	q.Overtime = ask(false)
	if g, err = svc.Grid(w.ctx, q); err != nil {
		t.Fatal(err)
	}
	if r := rowOf(t, g, over); !r.WeekNotOver || num(r.Fixed) != "2400" || num(r.Overtime) != "300" {
		t.Errorf("not over: hint %v, Fixed %s, Overtime %s; want the hint and the same figures", r.WeekNotOver, num(r.Fixed), num(r.Overtime))
	}

	drawsNeither := func(name string, g workhours.Grid) {
		t.Helper()
		for _, r := range g.Rows {
			if r.Fixed != nil || r.Overtime != nil {
				t.Errorf("%s: %v draws Fixed %s, Overtime %s; want neither", name, r.EmployeeID, num(r.Fixed), num(r.Overtime))
			}
		}
		if g.FixedTotal != nil || g.OvertimeTotal != nil {
			t.Errorf("%s: the footer draws Fixed %s, Overtime %s; want neither", name, num(g.FixedTotal), num(g.OvertimeTotal))
		}
	}
	notAsked := q
	notAsked.Overtime = nil
	if g, err = svc.Grid(w.ctx, notAsked); err != nil {
		t.Fatal(err)
	}
	drawsNeither("not asked", g)
	branch := q
	branch.View, branch.CardView = permission.ViewOf(w.a), permission.ViewOf(w.a)
	if g, err = svc.Grid(w.ctx, branch); err != nil {
		t.Fatal(err)
	}
	drawsNeither("branch view", g)
	if _, err := locks.Lock(w.ctx, gridActor{w.tenant, w.head}, unit, w.week); err != nil {
		t.Fatalf("PREMISE: head office locks the week: %v", err)
	}
	if g, err = svc.Grid(w.ctx, q); err != nil {
		t.Fatal(err)
	}
	drawsNeither("locked week", g)
}
