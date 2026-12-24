package grid_test

import (
	"testing"
	"time"

	"github.com/atknatk/tappa/internal/domain/overtime"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/test/fixtures"
)

// sundayEdgeRuntime is the bound on how long TestOvertimeDB_ASundayNightShiftEndsTheWeekAtMondaysCutoff reads the
// calendar: the world's week is read once, from the clock, when the world is made, and every instant after it is
// derived from that week.
const sundayEdgeRuntime = 2 * time.Minute

// TestOvertimeDB_ASundayNightShiftEndsTheWeekAtMondaysCutoff (M17-38 Kabul 4, T5 (b), the user's decision of
// 2026-12-24): a week is over when the person's Sunday business day ends -- at the next Monday's cutoff (05:00, the
// default) -- not at the calendar's Monday 00:00. The week measured is the one before the world's, so its Sunday-night
// shift closes on the world's Monday: Monday to Friday 09:00-18:00 (2700 minutes) and Sunday 22:00 to Monday 03:00
// (300), a 40 h contract, hired on that week's Monday. That Monday 03:00 is in the past unless the test runs on a Monday
// between 00:00 and 03:00 Malta time (StayClearOf keeps it off Monday 00:00 itself, not off that span); then the
// check-out is written ahead of the wall clock. The reader is asked at the query's Now, never the clock, and nothing on
// transactions refuses a later occurred_at; a run in that span is not measured here.
//   - Monday 04:00, before the cutoff: the week is not over; it stays out of the month's net and carries its state.
//   - Monday 06:00, past it: the week is settled, the Monday 03:00 check-out closing Sunday's business day -- worked
//     3000, balance +600 -- and the month's net is that week's +600.
//
// The test stays clear of a local Monday 00:00 (fixtures.StayClearOf): the world's week is "last week", read once.
func TestOvertimeDB_ASundayNightShiftEndsTheWeekAtMondaysCutoff(t *testing.T) {
	malta, err := time.LoadLocation("Europe/Malta")
	if err != nil {
		t.Fatal(err)
	}
	fixtures.StayClearOf(fixtures.Monday, sundayEdgeRuntime, malta)
	w, svc, _ := newGridWorld(t)
	svc = w.overtimeService(svc)
	week := w.week.Prev()
	p := w.person(w.a)
	w.staff(p, "monthly")
	w.markedExec(w.head, `UPDATE employees SET hire_date = $3::date WHERE tenant_id = $1 AND id = $2`, w.tenant, p,
		week.Monday().String())
	w.workDays(p, -7, -6, -5, -4, -3)
	w.tap(p, w.a, -1, 22, "in")
	w.tap(p, w.a, 0, 3, "out")

	monday := workweek.StartOfDay(w.week.Monday(), w.zone)
	at := func(now time.Time) (overtime.MonthResult, overtime.WeekResult) {
		t.Helper()
		q := w.query(p)
		q.Month, q.Now = week.OwningMonth(), now
		m := w.score(svc, q)[p].Month
		for _, r := range m.Weeks {
			if r.Week == week {
				return m, r
			}
		}
		t.Fatalf("the month %v holds no week %v", m.Month, week)
		return m, overtime.WeekResult{}
	}

	m, r := at(monday.Add(4 * time.Hour))
	if r.State != overtime.NotOver {
		t.Errorf("Monday 04:00, before the cutoff: the week's state is %v; want NotOver", r.State)
	}
	if m.Overtime != 0 || m.Deficit != 0 {
		t.Errorf("Monday 04:00: the month nets overtime %d, deficit %d; want neither (the week is not over)", m.Overtime, m.Deficit)
	}

	m, r = at(monday.Add(6 * time.Hour))
	if r.State != overtime.Settled || r.Worked != 3000 || r.Balance != 600 || r.Incomplete {
		t.Errorf("Monday 06:00, past the cutoff: state %v, worked %d, balance %d, incomplete %v; want Settled, 3000, +600, complete",
			r.State, r.Worked, r.Balance, r.Incomplete)
	}
	if m.Overtime != 600 || m.Deficit != 0 {
		t.Errorf("Monday 06:00: the month nets overtime %d, deficit %d; want 600 and 0", m.Overtime, m.Deficit)
	}
}

// TestOvertimeDB_APersonsLaterCutoffEndsTheWeekAtItsHour (M17-38 Kabul 4, T5 (b)): the week ends at the PERSON's
// Monday cutoff, not at a fixed 05:00. The world and the punches are the test above's, and the person carries a dated
// cutoff of 08:00 (employee_day_cutoff_history, the table the single path reads -- datedCutoff), so the Monday 03:00
// check-out still closes Sunday's business day and the Monday-to-Friday 09:00 check-ins open their own.
//   - Monday 06:00, past the default but before the person's 08:00: the week is not over and stays out of the month's
//     net. The test above measures Settled at that very instant under the default, so a hard-coded 05:00 fails here.
//   - Monday 09:00, past 08:00: the week is settled -- worked 3000, balance +600 -- and the month nets +600.
func TestOvertimeDB_APersonsLaterCutoffEndsTheWeekAtItsHour(t *testing.T) {
	malta, err := time.LoadLocation("Europe/Malta")
	if err != nil {
		t.Fatal(err)
	}
	fixtures.StayClearOf(fixtures.Monday, sundayEdgeRuntime, malta)
	w, svc, _ := newGridWorld(t)
	svc = w.overtimeService(svc)
	week := w.week.Prev()
	p := w.person(w.a)
	w.staff(p, "monthly")
	w.markedExec(w.head, `UPDATE employees SET hire_date = $3::date WHERE tenant_id = $1 AND id = $2`, w.tenant, p,
		week.Monday().String())
	w.datedCutoff(p, "08:00")
	w.workDays(p, -7, -6, -5, -4, -3)
	w.tap(p, w.a, -1, 22, "in")
	w.tap(p, w.a, 0, 3, "out")

	monday := workweek.StartOfDay(w.week.Monday(), w.zone)
	at := func(now time.Time) (overtime.MonthResult, overtime.WeekResult) {
		t.Helper()
		q := w.query(p)
		q.Month, q.Now = week.OwningMonth(), now
		m := w.score(svc, q)[p].Month
		for _, r := range m.Weeks {
			if r.Week == week {
				return m, r
			}
		}
		t.Fatalf("the month %v holds no week %v", m.Month, week)
		return m, overtime.WeekResult{}
	}

	m, r := at(monday.Add(6 * time.Hour))
	if r.State != overtime.NotOver {
		t.Errorf("Monday 06:00, before the person's 08:00 cutoff: the week's state is %v; want NotOver", r.State)
	}
	if m.Overtime != 0 || m.Deficit != 0 {
		t.Errorf("Monday 06:00: the month nets overtime %d, deficit %d; want neither (the week is not over)", m.Overtime, m.Deficit)
	}

	m, r = at(monday.Add(9 * time.Hour))
	if r.State != overtime.Settled || r.Worked != 3000 || r.Balance != 600 || r.Incomplete {
		t.Errorf("Monday 09:00, past the person's cutoff: state %v, worked %d, balance %d, incomplete %v; want Settled, 3000, +600, complete",
			r.State, r.Worked, r.Balance, r.Incomplete)
	}
	if m.Overtime != 600 || m.Deficit != 0 {
		t.Errorf("Monday 09:00: the month nets overtime %d, deficit %d; want 600 and 0", m.Overtime, m.Deficit)
	}
}
