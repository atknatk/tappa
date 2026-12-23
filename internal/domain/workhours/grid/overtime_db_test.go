package grid_test

import (
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/leave"
	"github.com/atknatk/tappa/internal/domain/overtime"
	"github.com/atknatk/tappa/internal/domain/workhours/grid"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
)

// staff gives a person the card fields the engine reads, written as head office (the card's protected fields and the
// pay periods refuse an unmarked write, 00132): full time on a 40 h contract, paid as pay from long before the week.
func (w *gridWorld) staff(person uuid.UUID, pay string) {
	w.t.Helper()
	w.markedExec(w.head, `UPDATE employees SET employment_type = 'full_time', fixed_hours = 40 WHERE tenant_id = $1 AND id = $2`, w.tenant, person)
	w.markedExec(w.head, `INSERT INTO employee_pay_periods (tenant_id, employee_id, pay_type, start_date) VALUES ($1, $2, $3, $4::date)`,
		w.tenant, person, pay, w.week.Monday().AddDays(-56).String())
}

// sickDay writes an approved sick record on the week's day i, as head office.
func (w *gridWorld) sickDay(person uuid.UUID, i int) {
	w.t.Helper()
	d := w.week.Monday().AddDays(i).String()
	w.markedExec(w.head, `INSERT INTO leave_records (tenant_id, employee_id, type_code, start_date, end_date, born_status, origin, created_by)
	                      VALUES ($1, $2, 'sick', $3::date, $3::date, 'approved', 'work_hours', $4)`, w.tenant, person, d, w.head)
}

// workDays taps a 09:00-18:00 day (540 minutes) on each of the week's days given.
func (w *gridWorld) workDays(person uuid.UUID, days ...int) {
	w.t.Helper()
	for _, i := range days {
		w.tap(person, w.a, i, 9, "in")
		w.tap(person, w.a, i, 18, "out")
	}
}

// TestOvertimeDB_ScoresTheWeekFromTheSinglePath (M17-38 choices 1-8): the reader scores the world's week -- the one
// the query calls finished -- from the single path's minutes, the person's pay period on the Monday and the leave
// credit, and nets the month over it alone.
//   - long: 45 h on 40 h is 300 minutes over;
//   - hourly: no obligation, named;
//   - credited: 36 h and an approved sick Friday owe 2000 minutes, so 160 over;
//   - punched: a sick Monday the person worked credits nothing (Q92 (a)), so 45 h are 300 over, not 700.
func TestOvertimeDB_ScoresTheWeekFromTheSinglePath(t *testing.T) {
	w, svc, _ := newGridWorld(t)
	credits, err := leave.New(w.data, w.trail)
	if err != nil {
		t.Fatal(err)
	}
	svc.UseOvertime(func(id uuid.UUID) bool { return id == w.tenant }, credits, grid.LiveWeeks{})

	long, hourly, credited, punched := w.person(w.a), w.person(w.a), w.person(w.a), w.person(w.a)
	w.staff(long, "monthly")
	w.staff(hourly, "hourly")
	w.staff(credited, "monthly")
	w.staff(punched, "monthly")
	w.workDays(long, 0, 1, 2, 3, 4)
	w.workDays(hourly, 0, 1, 2, 3, 4)
	w.workDays(credited, 0, 1, 2, 3)
	w.sickDay(credited, 4)
	w.workDays(punched, 0, 1, 2, 3, 4)
	w.sickDay(punched, 0)

	month := w.week.OwningMonth()
	got, err := svc.Overtime(w.ctx, grid.OvertimeQuery{
		TenantID: w.tenant, Month: month, People: []uuid.UUID{long, hourly, credited, punched, uuid.New()},
		Finished:   func(x workweek.Week) bool { return x == w.week },
		CreditView: permission.ViewAll(),
	})
	if err != nil {
		t.Fatal(err)
	}
	by := map[uuid.UUID]overtime.MonthResult{}
	for _, p := range got {
		by[p.EmployeeID] = p.Month
	}
	if len(got) != 4 {
		t.Fatalf("%d people scored; want the four of the business (an unknown id is left out)", len(got))
	}
	weekOf := func(m overtime.MonthResult) overtime.WeekResult {
		for _, r := range m.Weeks {
			if r.Week == w.week {
				return r
			}
		}
		t.Fatalf("the month %v holds no week %v", m.Month, w.week)
		return overtime.WeekResult{}
	}

	if m := by[long]; !m.Eligible || m.Overtime != 300 || m.Deficit != 0 || weekOf(m).Worked != 2700 {
		t.Errorf("long: %+v; want eligible, 300 over, the week worked 2700", m.Totals)
	}
	if m := by[hourly]; m.Eligible || m.Reason != overtime.Hourly || m.Overtime != 0 {
		t.Errorf("hourly: eligible %v, reason %q, overtime %d; want not eligible, hourly, 0", m.Eligible, m.Reason, m.Overtime)
	}
	if m := by[credited]; m.Overtime != 160 || weekOf(m).CreditDays != 1 || weekOf(m).Owed != 2000 {
		t.Errorf("credited: overtime %d, credit days %d, owed %d; want 160, 1, 2000", m.Overtime, weekOf(m).CreditDays, weekOf(m).Owed)
	}
	if m := by[punched]; m.Overtime != 300 || weekOf(m).CreditDays != 0 {
		t.Errorf("punched: overtime %d, credit days %d; want 300 and 0 (the worked sick day credits nothing)", m.Overtime, weekOf(m).CreditDays)
	}
	for id, m := range by {
		for _, r := range m.Weeks {
			if r.Week != w.week && r.State == overtime.Settled {
				t.Errorf("%v: week %v is settled; the query finished only %v", id, r.Week, w.week)
			}
		}
	}
}

// TestOvertimeDB_TheSwitch (choice 2): a business whose parity switch is off, or a reader never handed its sources,
// gets ErrNotAvailable and no figure.
func TestOvertimeDB_TheSwitch(t *testing.T) {
	w, svc, _ := newGridWorld(t)
	q := grid.OvertimeQuery{TenantID: w.tenant, Month: w.week.OwningMonth(), People: []uuid.UUID{w.person(w.a)}, CreditView: permission.ViewAll()}
	if _, err := svc.Overtime(w.ctx, q); !errors.Is(err, grid.ErrNotAvailable) {
		t.Errorf("no sources: %v; want ErrNotAvailable", err)
	}
	credits, err := leave.New(w.data, w.trail)
	if err != nil {
		t.Fatal(err)
	}
	svc.UseOvertime(func(uuid.UUID) bool { return false }, credits, grid.LiveWeeks{})
	if got, err := svc.Overtime(w.ctx, q); !errors.Is(err, grid.ErrNotAvailable) || got != nil {
		t.Errorf("switch off: %v, %v; want ErrNotAvailable and nothing", got, err)
	}
	if _, err := svc.Overtime(w.ctx, grid.OvertimeQuery{Month: q.Month}); !errors.Is(err, grid.ErrInvalid) {
		t.Errorf("no business: %v; want ErrInvalid", err)
	}
}
