package grid_test

import (
	"context"
	"strconv"
	"testing"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/leave"
	"github.com/atknatk/tappa/internal/domain/overtime"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/workhours/grid"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
)

// TestGridDB_FixedAndOvertimeFromTheReader (M17-39 choices 1, 2, 4; GC-01…04 on this world's numbers): A's grid of the
// world's week, asked for the columns in head office's view, on 40 h contracts (a leave day 400 minutes).
//   - over: 45 h at home: Fixed 2400, Overtime +300;
//   - under: 27 h at home: Fixed 2400, Overtime -780 (signed, never netted: T13 (a));
//   - visitor (home B): 9 h here: Fixed "—", Overtime +540, the whole Total;
//   - hourly, part-time, no contract: "—" both (GC-03's gate);
//   - credited: 36 h and an approved sick Friday: Fixed 2000, Overtime +160.
//
// The footer sums the drawn values with their sign. The ask's instant moves only the "week not over" hint. A grid that does
// not ask and a branch view (T6, T9) draw neither column; a locked week draws the figures it was locked with (T7 (a),
// T10 (a): the snapshot's, snapshot_db_test.go measures them moving by nothing after the lock).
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
		if done {
			return &workhours.OvertimeAsk{WeekOver: workweek.WeekOverSundayBusinessDay, Now: w.over()}
		}
		return &workhours.OvertimeAsk{WeekOver: workweek.WeekOverSundayBusinessDay, Now: w.during()}
	}
	q := workhours.GridQuery{TenantID: w.tenant, Unit: unit, Week: w.week, View: permission.ViewAll(), CardView: permission.ViewAll(),
		Overtime: ask(true)}
	g, err := svc.Grid(w.ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if g.Overtime != workhours.OvertimeRead {
		t.Fatalf("asked in head office's view: state %v; want OvertimeRead", g.Overtime)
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
		if g.Overtime != workhours.OvertimeNotRead {
			t.Errorf("%s: state %v; want OvertimeNotRead", name, g.Overtime)
		}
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
	q.Overtime = ask(true)
	if g, err = svc.Grid(w.ctx, q); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name      string
		id        uuid.UUID
		fixed, ot string
	}{
		{"over", over, "2400", "300"},
		{"visitor", visitor, "—", "540"},
		{"hourly", hourly, "—", "—"},
		{"credited", credited, "2000", "160"},
	} {
		if r := rowOf(t, g, c.id); g.Overtime != workhours.OvertimeRead || num(r.Fixed) != c.fixed || num(r.Overtime) != c.ot {
			t.Errorf("locked week, %s: state %v, Fixed %s, Overtime %s; want read, the figures it was locked with: %s, %s",
				c.name, g.Overtime, num(r.Fixed), num(r.Overtime), c.fixed, c.ot)
		}
	}
	if num(g.FixedTotal) != "6800" || num(g.OvertimeTotal) != "220" {
		t.Errorf("locked week, footer: Fixed %s, Overtime %s; want 6800 and 220", num(g.FixedTotal), num(g.OvertimeTotal))
	}
}

// num is a column's value as the test reads it: "—" for nil.
func num(v *int64) string {
	if v == nil {
		return "—"
	}
	return strconv.FormatInt(*v, 10)
}

// tooManyWeeks is a week source that answers the reader's own cap refusal, as a month past the countable cap does.
type tooManyWeeks struct{}

func (tooManyWeeks) Inputs(context.Context, *store.Queries, uuid.UUID, workweek.Month, map[uuid.UUID][]overtime.Input) (map[uuid.UUID][]overtime.Input, error) {
	return nil, grid.ErrTooMany
}

// TestGridDB_TheRowsWeekStatesAndTheReadersRefusals (M17-39; the third eye's and the lens's LOWs on slice 1): the
// engine's week states on the row, Q92 (a) through the grid, and the two answers of the reader the grid maps rather
// than fails on -- all on 40 h monthly full-time contracts, in head office's view, the week over.
//   - mid-week: hired on the Wednesday, 18 h worked: Fixed 2400 (the obligation is not prorated), Overtime -1320 (signed,
//     raw: T13 (a)) and the "started or left mid-week" hint;
//   - gone: terminated the day before the week, a 9 h day tapped at its old unit: drawn, and "—" both (NotEmployed);
//   - punched leave: 45 h and an approved sick Friday it also worked: Fixed 2400 (Q92 (a): a punched day earns no
//     credit), Overtime +300;
//   - the switch off (the reader's ErrNotAvailable): no column is read, the grid draws as before;
//   - the month past the cap (the reader's ErrTooMany): no column is read and the grid says so, its own minutes stand.
func TestGridDB_TheRowsWeekStatesAndTheReadersRefusals(t *testing.T) {
	w, svc, _ := newGridWorld(t)
	svc = w.overtimeService(svc)
	mid, gone, punched := w.person(w.a), w.person(w.a), w.person(w.a)
	for _, p := range []uuid.UUID{mid, gone, punched} {
		w.staff(p, "monthly")
	}
	w.markedExec(w.head, `UPDATE employees SET hire_date = $3::date WHERE tenant_id = $1 AND id = $2`, w.tenant, mid,
		w.week.Monday().AddDays(2).String())
	w.markedExec(w.head, `UPDATE employees SET termination_date = $3::date WHERE tenant_id = $1 AND id = $2`, w.tenant, gone,
		w.week.Monday().AddDays(-1).String())
	w.workDays(mid, 2, 3)
	w.workDays(gone, 0)
	w.workDays(punched, 0, 1, 2, 3, 4)
	w.sickDay(punched, 4)

	q := workhours.GridQuery{TenantID: w.tenant, Unit: tenant.Unit{LocationID: w.a}, Week: w.week, View: permission.ViewAll(),
		CardView: permission.ViewAll(), Overtime: &workhours.OvertimeAsk{WeekOver: workweek.WeekOverSundayBusinessDay, Now: w.over()}}
	g, err := svc.Grid(w.ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if g.Overtime != workhours.OvertimeRead {
		t.Fatalf("state %v; want OvertimeRead", g.Overtime)
	}
	if r := rowOf(t, g, mid); num(r.Fixed) != "2400" || num(r.Overtime) != "-1320" || !r.MidWeek || r.WeekNotOver {
		t.Errorf("mid-week: Fixed %s, Overtime %s, mid-week %v, not over %v; want 2400, -1320, true, false",
			num(r.Fixed), num(r.Overtime), r.MidWeek, r.WeekNotOver)
	}
	if r := rowOf(t, g, gone); r.Total != 540 || r.Fixed != nil || r.Overtime != nil || r.MidWeek {
		t.Errorf("gone: Total %d, Fixed %s, Overtime %s, mid-week %v; want 540 drawn, and —, —, false",
			r.Total, num(r.Fixed), num(r.Overtime), r.MidWeek)
	}
	if r := rowOf(t, g, punched); num(r.Fixed) != "2400" || num(r.Overtime) != "300" || r.MidWeek {
		t.Errorf("punched leave: Fixed %s, Overtime %s, mid-week %v; want 2400, 300, false (Q92 (a))",
			num(r.Fixed), num(r.Overtime), r.MidWeek)
	}

	readsNone := func(name string, want workhours.OvertimeState) {
		t.Helper()
		g, err := svc.Grid(w.ctx, q)
		if err != nil {
			t.Fatalf("%s: the grid fails: %v; want the grid without the columns", name, err)
		}
		if g.Overtime != want || g.TooMany || g.FixedTotal != nil || g.OvertimeTotal != nil {
			t.Errorf("%s: state %v, too many %v, footer %s / %s; want state %v, the grid drawn, no column footer",
				name, g.Overtime, g.TooMany, num(g.FixedTotal), num(g.OvertimeTotal), want)
		}
		for _, r := range g.Rows {
			if r.Fixed != nil || r.Overtime != nil {
				t.Errorf("%s: %v draws Fixed %s, Overtime %s; want neither", name, r.EmployeeID, num(r.Fixed), num(r.Overtime))
			}
		}
		if r := rowOf(t, g, mid); r.Total != 1080 {
			t.Errorf("%s: mid-week's Total %d; want 1080 (the grid's own minutes stand)", name, r.Total)
		}
	}
	credits, err := leave.New(w.data, w.trail)
	if err != nil {
		t.Fatal(err)
	}
	svc.UseOvertime(func(uuid.UUID) bool { return false }, credits, grid.LiveWeeks{})
	readsNone("switch off", workhours.OvertimeNotRead)
	svc.UseOvertime(func(id uuid.UUID) bool { return id == w.tenant }, credits, tooManyWeeks{})
	readsNone("month past the cap", workhours.OvertimeTooMany)
}

// TestGridDB_TheHolidayCreditFollowsTheSwitch (M17-39 Kabul 2's holiday case, choice 7): a paid public holiday on an
// unworked Wednesday credits a day while the business's holiday credit is on (the preset, no settings row): Fixed
// 2000, Overtime +160 on 36 h worked; with the switch off it credits nothing: Fixed 2400, Overtime -240. The grid says
// which rule its figure followed (Grid.HolidayCredit), from the columns' own credit read.
func TestGridDB_TheHolidayCreditFollowsTheSwitch(t *testing.T) {
	w, svc, _ := newGridWorld(t)
	svc = w.overtimeService(svc)
	p := w.person(w.a)
	w.staff(p, "monthly")
	w.workDays(p, 0, 1, 3, 4)
	w.exec(`INSERT INTO public_holidays (tenant_id, holiday_date, name, kind, paid, created_by) VALUES ($1, $2::date, 'Test day', 'public', true, $3)`,
		w.tenant, w.week.Monday().AddDays(2).String(), w.head)
	q := workhours.GridQuery{TenantID: w.tenant, Unit: tenant.Unit{LocationID: w.a}, Week: w.week, View: permission.ViewAll(),
		CardView: permission.ViewAll(), Overtime: &workhours.OvertimeAsk{WeekOver: workweek.WeekOverSundayBusinessDay, Now: w.over()}}
	for _, c := range []struct {
		name          string
		holidays      bool
		fixed, ot     string
		settingsWrite string
	}{
		{"on (the preset)", true, "2000", "160", ""},
		{"off", false, "2400", "-240",
			`INSERT INTO hr_settings (tenant_id, leave_divisor, weekly_off_cap, annual_default_days, badge_amber_days, holiday_credit) VALUES ($1, 6, 1, 24, 3, false)`},
	} {
		if c.settingsWrite != "" {
			w.exec(c.settingsWrite, w.tenant)
		}
		g, err := svc.Grid(w.ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		r := rowOf(t, g, p)
		if g.Overtime != workhours.OvertimeRead || g.HolidayCredit != c.holidays || num(r.Fixed) != c.fixed || num(r.Overtime) != c.ot {
			t.Errorf("%s: state %v, holiday credit %v, Fixed %s, Overtime %s; want read, %v, %s, %s", c.name, g.Overtime,
				g.HolidayCredit, num(r.Fixed), num(r.Overtime), c.holidays, c.fixed, c.ot)
		}
	}
}
