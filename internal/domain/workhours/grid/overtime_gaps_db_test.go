package grid_test

// overtime_gaps_db_test.go -- M17-38's reader-level cases that only the pure engine measured before: the business day of
// a Monday 03:00 check-out (choice 6), a person whose only punches wait or were refused (choice 8), and acceptance 2's
// credit cases against the real database (the three sick tiers, a holiday and leave on one day, a holiday on a weekly
// off, a leave day outside the employment window). Every figure is read through grid.Service.Overtime; the numbers are
// the card's rules on a 40 h contract with the preset divisor (a credit day is 2400 / 6 = 400 minutes). Every query is
// w.query's: at w.over() (the Monday after the world's week, 12:00 local) under the provisional rule (b), the people hired
// on the world's Monday (fromTheWeek) so the month's earlier weeks -- over at that instant too -- score nothing. The one
// clock read is the world's week (newGridWorld); every instant after it is derived from that week, so no edge needs
// staying clear of.

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/leave"
	"github.com/atknatk/tappa/internal/domain/leaverules"
	"github.com/atknatk/tappa/internal/domain/overtime"
	"github.com/atknatk/tappa/internal/domain/workweek"
)

// tapVerdict writes a qr row of the person at venue on the week's day i at hh:00 local with the verdict given, and
// returns its id (tap's row with the verdict open).
func (w *gridWorld) tapVerdict(person, venue uuid.UUID, i, hh int, dir, verdict string) uuid.UUID {
	w.t.Helper()
	d := w.week.Monday().AddDays(i)
	at := time.Date(d.Year, time.Month(d.Month), d.Day, hh, 0, 0, 0, w.zone)
	tx, err := w.owner.Begin(w.ctx)
	if err != nil {
		w.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(w.ctx) }()
	if _, err := tx.Exec(w.ctx, `SELECT set_config('app.tenant_id', $1, true)`, w.tenant.String()); err != nil {
		w.t.Fatal(err)
	}
	var id uuid.UUID
	if err := tx.QueryRow(w.ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type)
	                              VALUES ($1, $2, $3, $4, $5, 'qr', $6) RETURNING id`, w.tenant, person, venue, at, verdict, dir).Scan(&id); err != nil {
		w.t.Fatalf("a %s tap: %v", verdict, err)
	}
	if err := tx.Commit(w.ctx); err != nil {
		w.t.Fatal(err)
	}
	return id
}

// leaveDays writes one approved Work Hours record of code over the week's days from..through, as head office.
func (w *gridWorld) leaveDays(person uuid.UUID, code string, from, through int) {
	w.t.Helper()
	w.markedExec(w.head, `INSERT INTO leave_records (tenant_id, employee_id, type_code, start_date, end_date, born_status, origin, created_by)
	                      VALUES ($1, $2, $3, $4::date, $5::date, 'approved', 'work_hours', $6)`,
		w.tenant, person, code, w.week.Monday().AddDays(from).String(), w.week.Monday().AddDays(through).String(), w.head)
}

// holidayOn writes a live public holiday on the week's day i and returns its id.
func (w *gridWorld) holidayOn(i int, paid bool) uuid.UUID {
	w.t.Helper()
	var id uuid.UUID
	if err := w.owner.QueryRow(w.ctx, `INSERT INTO public_holidays (tenant_id, holiday_date, name, kind, paid, created_by)
	                                   VALUES ($1, $2::date, 'Test day', 'public', $3, $4) RETURNING id`,
		w.tenant, w.week.Monday().AddDays(i).String(), paid, w.head).Scan(&id); err != nil {
		w.t.Fatalf("a holiday: %v", err)
	}
	return id
}

// TestOvertimeDB_AMondayBeforeTheCutoffIsTheWeekBefore (M17-38 choice 6; HR-REF §4.4.4): a punch's week is its business
// day's. late works Monday to Thursday (2160) and Sunday 20:00 to the next Monday 03:00 -- before the default 05:00
// cutoff, so Sunday's business day and the scored week's: 2580 worked, 180 over, and nothing of the pair in the
// week after. CONTROL: early's check-out at Monday 06:00 is past the cutoff, the next week's Monday -- the scored week
// keeps the Sunday check-in alone (no pair), 2160 worked and a 240 deficit. The next Monday may be the next month's
// (the world's week can be its month's last); the reader's fetch reaches it either way, and the next week is read in
// its own month.
func TestOvertimeDB_AMondayBeforeTheCutoffIsTheWeekBefore(t *testing.T) {
	w, svc, _ := newGridWorld(t)
	svc = w.overtimeService(svc)
	late, early := w.person(w.a), w.person(w.a)
	w.fromTheWeek(late, early)
	for _, p := range []uuid.UUID{late, early} {
		w.staff(p, "monthly")
		w.workDays(p, 0, 1, 2, 3)
		w.tap(p, w.a, 6, 20, "in")
	}
	w.tap(late, w.a, 7, 3, "out")
	w.tap(early, w.a, 7, 6, "out")

	by := w.score(svc, w.query(late, early))
	// The next week is read in the month that owns it: when the world's week is its month's last, that is the next
	// month, and reading it in the world's month would find no such week (the control would hold vacuously).
	next := workweek.WeekOf(w.week.Monday().AddDays(7))
	nq := w.query(late, early)
	nq.Month = next.OwningMonth()
	nextBy := w.score(svc, nq)
	for _, c := range []struct {
		name                    string
		id                      uuid.UUID
		worked, over, shortfall int64
	}{
		{"late (out at Monday 03:00)", late, 2580, 180, 0},
		{"CONTROL: early (out at Monday 06:00)", early, 2160, 0, 240},
	} {
		m := by[c.id].Month
		if r := w.weekOf(m); r.Worked != c.worked || r.Overtime != c.over || r.Deficit != c.shortfall || r.Incomplete {
			t.Errorf("%s: worked %d, overtime %d, deficit %d, incomplete %v; want %d, %d, %d, complete",
				c.name, r.Worked, r.Overtime, r.Deficit, r.Incomplete, c.worked, c.over, c.shortfall)
		}
		if m.Overtime != c.over || m.Deficit != c.shortfall {
			t.Errorf("%s: the month's net %+v; want %d over, %d short (the scored week alone)", c.name, m.Totals, c.over, c.shortfall)
		}
		found := false
		for _, r := range nextBy[c.id].Month.Weeks {
			if r.Week != next {
				continue
			}
			found = true
			if r.Worked != 0 {
				t.Errorf("%s: the next week worked %d; want 0 (the check-out has no check-in of its own business day there)", c.name, r.Worked)
			}
		}
		if !found {
			t.Fatalf("CONTROL: %s: the month %v holds no week %v", c.name, nq.Month, next)
		}
	}
}

// TestOvertimeDB_AWaitingOrRefusedPunchIsAPunch (M17-38 choice 8; MN-11 (a)): no_punches is "no punch in the read
// window", the pending and the refused ones counted -- a person whose only punches are a flag awaiting its decision, or
// a flag a manager refused, is not office staff. Neither pair is worked (FD-10: a pending end and a refused end are in
// no total), so each owes the week's 2400 as a deficit, and the month nets it. CONTROL: idle, with no punch at all, is
// exempt and charged nothing.
func TestOvertimeDB_AWaitingOrRefusedPunchIsAPunch(t *testing.T) {
	w, svc, _ := newGridWorld(t)
	svc = w.overtimeService(svc)
	waiting, refused, idle := w.person(w.a), w.person(w.a), w.person(w.a)
	w.fromTheWeek(waiting, refused, idle)
	for _, p := range []uuid.UUID{waiting, refused, idle} {
		w.staff(p, "monthly")
	}
	w.tapVerdict(waiting, w.a, 1, 9, "in", "flag")
	w.tapVerdict(waiting, w.a, 1, 18, "out", "flag")
	for _, end := range []struct {
		hh  int
		dir string
	}{{9, "in"}, {18, "out"}} {
		id := w.tapVerdict(refused, w.a, 1, end.hh, end.dir, "flag")
		w.markedExec(w.head, `INSERT INTO transaction_reviews (tenant_id, transaction_id, reviewer_id, outcome) VALUES ($1, $2, $3, 'rejected')`,
			w.tenant, id, w.head)
	}

	by := w.score(svc, w.query(waiting, refused, idle))
	for _, c := range []struct {
		name string
		id   uuid.UUID
	}{{"waiting (pending flags only)", waiting}, {"refused (refused flags only)", refused}} {
		m := by[c.id].Month
		if !m.Eligible || m.Exempt != "" {
			t.Errorf("%s: eligible %v, exempt %q; want eligible and not no_punches", c.name, m.Eligible, m.Exempt)
		}
		if r := w.weekOf(m); r.Worked != 0 || r.Owed != 2400 || r.Deficit != 2400 || m.Deficit != 2400 || m.Overtime != 0 {
			t.Errorf("%s: worked %d, owed %d, week deficit %d, month %+v; want 0, 2400, 2400 and a 2400 deficit",
				c.name, r.Worked, r.Owed, r.Deficit, m.Totals)
		}
	}
	if m := by[idle].Month; !m.Eligible || m.Exempt != overtime.NoPunches || m.Deficit != 0 || w.weekOf(m).Deficit != 0 {
		t.Errorf("CONTROL: idle: eligible %v, exempt %q, month deficit %d, week deficit %d; want eligible, no_punches, 0, 0",
			m.Eligible, m.Exempt, m.Deficit, w.weekOf(m).Deficit)
	}
}

// TestOvertimeDB_EverySickTierIsAWholeCreditDay (M17-38 choice 7, acceptance 2; Q93 (a), OT-09): the business's sick row
// pays one day in full and one at half, so three marked sick days of one year are Full, Half and None by the tier rule
// itself (PREMISE, read through leave's settings and leaverules.Tiers). The credit does not read the tier: the three
// days credit three whole days (1200), the week owes 1200, and the two days worked (1080) leave a 120 deficit. A credit
// that paid the tiers (400 + 200 + 0) would owe 1800.
func TestOvertimeDB_EverySickTierIsAWholeCreditDay(t *testing.T) {
	w, svc, _ := newGridWorld(t)
	svc = w.overtimeService(svc)
	w.exec(`INSERT INTO leave_types (tenant_id, code, requires_approval, active, full_pay_days, half_pay_days) VALUES ($1, 'sick', false, true, 1, 1)`, w.tenant)
	// Three weekdays of one calendar year (the sick count restarts on 1 January): a week holds at most one year's edge,
	// so one of Monday-Wednesday, Tuesday-Thursday or Wednesday-Friday lies inside one year.
	k := -1
	for s := 0; s <= 2 && k < 0; s++ {
		if y := w.week.Monday().AddDays(s).Year; w.week.Monday().AddDays(s+1).Year == y && w.week.Monday().AddDays(s+2).Year == y {
			k = s
		}
	}
	if k < 0 {
		t.Fatalf("CONTROL: no three weekdays of %v share a year", w.week)
	}
	sick := []workweek.Date{w.week.Monday().AddDays(k), w.week.Monday().AddDays(k + 1), w.week.Monday().AddDays(k + 2)}

	credits, err := leave.New(w.data, w.trail)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := credits.Settings(w.ctx, w.tenant)
	if err != nil {
		t.Fatal(err)
	}
	tiers := leaverules.Tiers(leaverules.Sick, cfg.Types.Config(leaverules.Sick).Limit(), sick)
	if len(tiers) != 3 || tiers[0].Tier != leaverules.Full || tiers[1].Tier != leaverules.Half || tiers[2].Tier != leaverules.None {
		t.Fatalf("PREMISE: the business's sick limit puts the three days in the three tiers: %+v", tiers)
	}

	p := w.person(w.a)
	w.fromTheWeek(p)
	w.staff(p, "monthly")
	w.leaveDays(p, "sick", k, k+2)
	var worked []int
	for i := 0; i <= 4; i++ {
		if i < k || i > k+2 {
			worked = append(worked, i)
		}
	}
	w.workDays(p, worked...)

	m := w.score(svc, w.query(p))[p].Month
	if r := w.weekOf(m); r.CreditDays != 3 || r.Credit != 1200 || r.Owed != 1200 || r.Worked != 1080 || r.Deficit != 120 || r.Balance != -120 {
		t.Errorf("credit days %d, credit %d, owed %d, worked %d, deficit %d, balance %d; want 3, 1200, 1200, 1080, 120, -120",
			r.CreditDays, r.Credit, r.Owed, r.Worked, r.Deficit, r.Balance)
	}
	if m.Deficit != 120 || m.Credit != 1200 {
		t.Errorf("the month %+v; want a 120 deficit and 1200 credit", m.Totals)
	}
}

// TestOvertimeDB_AHolidayCreditsOnceAndOnARestDay (M17-38 choice 7, acceptance 2; Q69 (a), Q89 (a)): the business has a
// paid holiday on Wednesday, a deleted one on Saturday and an unpaid one on Sunday (a live paid weekend holiday would
// credit, Q89 (a)); the setting has no row, so it is the preset's (on).
//   - both: annual leave on Wednesday and Thursday -- Wednesday is holiday and leave and counts ONCE: two credit days
//     (800), 1600 owed, and Monday, Tuesday and Friday's 1620 are 20 over (counted twice: 420);
//   - rest: weekly off on Wednesday and Thursday -- the rest label credits nothing, the holiday on it credits a day: one
//     credit day, 2000 owed, 1620 worked, a 380 deficit;
//   - plain (CONTROL): no leave, four days worked (2160) -- the paid holiday alone credits, the deleted and the unpaid
//     ones do not: one credit day, 160 over.
//
// SETTING OFF (a second business, holiday_credit false): the same plain person credits nothing -- 2400 owed, a 240
// deficit.
func TestOvertimeDB_AHolidayCreditsOnceAndOnARestDay(t *testing.T) {
	w, svc, _ := newGridWorld(t)
	svc = w.overtimeService(svc)
	w.holidayOn(2, true)
	// The two controls fall on days nobody works (Saturday, Sunday): a holiday on a worked day credits under T4 (a)
	// but would not if T4 were reopened, and a control there would then hold whatever the deleted and unpaid rules do.
	gone := w.holidayOn(5, true)
	w.exec(`UPDATE public_holidays SET deleted_by = $3 WHERE tenant_id = $1 AND id = $2`, w.tenant, gone, w.head)
	w.holidayOn(6, false)

	both, rest, plain := w.person(w.a), w.person(w.a), w.person(w.a)
	w.fromTheWeek(both, rest, plain)
	for _, p := range []uuid.UUID{both, rest, plain} {
		w.staff(p, "monthly")
	}
	w.leaveDays(both, "annual", 2, 3)
	w.workDays(both, 0, 1, 4)
	w.leaveDays(rest, "weekly_off", 2, 3)
	w.workDays(rest, 0, 1, 4)
	w.workDays(plain, 0, 1, 3, 4)

	by := w.score(svc, w.query(both, rest, plain))
	for _, c := range []struct {
		name                      string
		id                        uuid.UUID
		days                      int
		owed, worked, over, short int64
	}{
		{"both (holiday and annual on Wednesday)", both, 2, 1600, 1620, 20, 0},
		{"rest (holiday on a weekly off)", rest, 1, 2000, 1620, 0, 380},
		{"CONTROL: plain (the paid holiday alone)", plain, 1, 2000, 2160, 160, 0},
	} {
		m := by[c.id].Month
		r := w.weekOf(m)
		if r.CreditDays != c.days || r.Owed != c.owed || r.Worked != c.worked || r.Overtime != c.over || r.Deficit != c.short {
			t.Errorf("%s: credit days %d, owed %d, worked %d, overtime %d, deficit %d; want %d, %d, %d, %d, %d",
				c.name, r.CreditDays, r.Owed, r.Worked, r.Overtime, r.Deficit, c.days, c.owed, c.worked, c.over, c.short)
		}
		if m.Overtime != c.over || m.Deficit != c.short {
			t.Errorf("%s: the month %+v; want %d over, %d short", c.name, m.Totals, c.over, c.short)
		}
	}

	off, offSvc, _ := newGridWorld(t)
	offSvc = off.overtimeService(offSvc)
	off.exec(`INSERT INTO hr_settings (tenant_id, leave_divisor, weekly_off_cap, annual_default_days, badge_amber_days, holiday_credit) VALUES ($1, 6, 1, 24, 3, false)`, off.tenant)
	off.holidayOn(2, true)
	q := off.person(off.a)
	off.fromTheWeek(q)
	off.staff(q, "monthly")
	off.workDays(q, 0, 1, 3, 4)
	if r := off.weekOf(off.score(offSvc, off.query(q))[q].Month); r.CreditDays != 0 || r.Owed != 2400 || r.Deficit != 240 {
		t.Errorf("setting off: credit days %d, owed %d, deficit %d; want 0, 2400, 240 (the holiday credits nothing)", r.CreditDays, r.Owed, r.Deficit)
	}
}

// TestOvertimeDB_ALeaveDayOutsideTheEmploymentWindowCreditsNothing (M17-38 choice 7, acceptance 2; Q89's "while
// employed", applied to leave): a person hired on Wednesday with an approved sick Monday (before the hire date -- the
// database does not refuse it, and the reader does not trust that it cannot exist) and an approved sick Thursday.
// Only Thursday credits: one credit day, 400, 2000 owed. The week is partial (OT-08), so the 1080 worked on Wednesday
// and Friday charge no deficit. A reader that did not cut the window would credit two days and owe 1600.
func TestOvertimeDB_ALeaveDayOutsideTheEmploymentWindowCreditsNothing(t *testing.T) {
	w, svc, _ := newGridWorld(t)
	svc = w.overtimeService(svc)
	p := w.person(w.a)
	w.staff(p, "monthly")
	w.sickDay(p, 0)
	w.sickDay(p, 3)
	w.markedExec(w.head, `UPDATE employees SET hire_date = $3::date WHERE tenant_id = $1 AND id = $2`, w.tenant, p, w.week.Monday().AddDays(2).String())
	w.workDays(p, 2, 4)

	m := w.score(svc, w.query(p))[p].Month
	r := w.weekOf(m)
	if r.State != overtime.Settled || !r.Partial {
		t.Fatalf("PREMISE: the hire week is settled and partial: state %v, partial %v", r.State, r.Partial)
	}
	if r.CreditDays != 1 || r.Credit != 400 || r.Owed != 2000 || r.Worked != 1080 || r.Overtime != 0 || r.Deficit != 0 {
		t.Errorf("credit days %d, credit %d, owed %d, worked %d, overtime %d, deficit %d; want 1, 400, 2000, 1080, 0, 0",
			r.CreditDays, r.Credit, r.Owed, r.Worked, r.Overtime, r.Deficit)
	}
	if !m.Eligible || m.Overtime != 0 || m.Deficit != 0 {
		t.Errorf("the month: eligible %v, %+v; want eligible, nothing over, nothing short", m.Eligible, m.Totals)
	}
}
