package grid_test

import (
	"errors"
	"testing"
	"time"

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

// overtimeService is the world's grid reader with the overtime sources handed in, the switch on for the world.
func (w *gridWorld) overtimeService(svc *grid.Service) *grid.Service {
	w.t.Helper()
	credits, err := leave.New(w.data, w.trail)
	if err != nil {
		w.t.Fatal(err)
	}
	svc.UseOvertime(func(id uuid.UUID) bool { return id == w.tenant }, credits, grid.LiveWeeks{})
	return svc
}

// over is an instant at which the world's week is over under the provisional rule (b) and the week after it is not:
// the Monday after, at 12:00 local -- past the default 05:00 cutoff, which no test here moves.
func (w *gridWorld) over() time.Time {
	return workweek.StartOfDay(w.week.Sunday().AddDays(1), w.zone).Add(12 * time.Hour)
}

// during is an instant inside the world's week (its Monday, 12:00 local): the week is not over.
func (w *gridWorld) during() time.Time {
	return workweek.StartOfDay(w.week.Monday(), w.zone).Add(12 * time.Hour)
}

// fromTheWeek hires people on the world's Monday, so the month's weeks before it are NotEmployed and score nothing:
// at a real instant every earlier week of the month is over too, and these tests read the world's week alone.
func (w *gridWorld) fromTheWeek(people ...uuid.UUID) {
	w.t.Helper()
	for _, p := range people {
		w.markedExec(w.head, `UPDATE employees SET hire_date = $3::date WHERE tenant_id = $1 AND id = $2`, w.tenant, p,
			w.week.Monday().String())
	}
}

// query is the world's month for people at w.over() under the provisional rule (b) -- the world's week over, the
// weeks after it not --, partner punches counted, the credit read in every venue.
func (w *gridWorld) query(people ...uuid.UUID) grid.OvertimeQuery {
	return grid.OvertimeQuery{TenantID: w.tenant, Month: w.week.OwningMonth(), People: people,
		WeekOver: workweek.WeekOverSundayBusinessDay, Now: w.over(), Partners: grid.PartnersCounted, CreditView: permission.ViewAll()}
}

// score runs q and returns each person's answer by id.
func (w *gridWorld) score(svc *grid.Service, q grid.OvertimeQuery) map[uuid.UUID]grid.OvertimePerson {
	w.t.Helper()
	got, err := svc.Overtime(w.ctx, q)
	if err != nil {
		w.t.Fatal(err)
	}
	by := map[uuid.UUID]grid.OvertimePerson{}
	for _, p := range got {
		by[p.EmployeeID] = p
	}
	return by
}

// weekOf is the world's week in m.
func (w *gridWorld) weekOf(m overtime.MonthResult) overtime.WeekResult {
	w.t.Helper()
	for _, r := range m.Weeks {
		if r.Week == w.week {
			return r
		}
	}
	w.t.Fatalf("the month %v holds no week %v", m.Month, w.week)
	return overtime.WeekResult{}
}

// TestOvertimeDB_ScoresTheWeekFromTheSinglePath (M17-38 choices 1-8): the reader scores the world's week -- the one
// the query calls finished -- from the single path's minutes, the person's pay period on the Monday and the leave
// credit, and nets the month over it alone.
//   - long: 45 h on 40 h is 300 minutes over;
//   - hourly: no obligation, named;
//   - credited: 36 h and an approved sick Friday owe 2000 minutes, so 160 over;
//   - punched: a sick Monday the person worked credits nothing (Q92 (a)), so 45 h are 300 over, not 700;
//   - idle: eligible with no punch in the month, so no_punches and no deficit (MN-11), where the week alone owes 2400.
func TestOvertimeDB_ScoresTheWeekFromTheSinglePath(t *testing.T) {
	w, svc, _ := newGridWorld(t)
	svc = w.overtimeService(svc)

	long, hourly, credited, punched, idle := w.person(w.a), w.person(w.a), w.person(w.a), w.person(w.a), w.person(w.a)
	w.staff(long, "monthly")
	w.staff(hourly, "hourly")
	w.staff(credited, "monthly")
	w.staff(punched, "monthly")
	w.staff(idle, "monthly")
	w.fromTheWeek(long, hourly, credited, punched, idle)
	w.workDays(long, 0, 1, 2, 3, 4)
	w.workDays(hourly, 0, 1, 2, 3, 4)
	w.workDays(credited, 0, 1, 2, 3)
	w.sickDay(credited, 4)
	w.workDays(punched, 0, 1, 2, 3, 4)
	w.sickDay(punched, 0)

	by := w.score(svc, w.query(long, hourly, credited, punched, idle, uuid.New()))
	if len(by) != 5 {
		t.Fatalf("%d people scored; want the five of the business (an unknown id is left out)", len(by))
	}
	if m := by[long].Month; !m.Eligible || m.Overtime != 300 || m.Deficit != 0 || w.weekOf(m).Worked != 2700 {
		t.Errorf("long: %+v; want eligible, 300 over, the week worked 2700", m.Totals)
	}
	if m := by[hourly].Month; m.Eligible || m.Reason != overtime.Hourly || m.Overtime != 0 {
		t.Errorf("hourly: eligible %v, reason %q, overtime %d; want not eligible, hourly, 0", m.Eligible, m.Reason, m.Overtime)
	}
	if m := by[credited].Month; m.Overtime != 160 || w.weekOf(m).CreditDays != 1 || w.weekOf(m).Owed != 2000 {
		t.Errorf("credited: overtime %d, credit days %d, owed %d; want 160, 1, 2000", m.Overtime, w.weekOf(m).CreditDays, w.weekOf(m).Owed)
	}
	if m := by[punched].Month; m.Overtime != 300 || w.weekOf(m).CreditDays != 0 {
		t.Errorf("punched: overtime %d, credit days %d; want 300 and 0 (the worked sick day credits nothing)", m.Overtime, w.weekOf(m).CreditDays)
	}
	if m := by[idle].Month; !m.Eligible || m.Exempt != overtime.NoPunches || m.Deficit != 0 || w.weekOf(m).Owed != 2400 {
		t.Errorf("idle: eligible %v, exempt %q, deficit %d, owed %d; want eligible, no_punches, 0, 2400", m.Eligible, m.Exempt, m.Deficit, w.weekOf(m).Owed)
	}
	for id, p := range by {
		if p.PartnerPunches {
			t.Errorf("%v: PartnerPunches is set with no partner venue in the world", id)
		}
		for _, r := range p.Month.Weeks {
			if r.Week != w.week && r.State == overtime.Settled {
				t.Errorf("%v: week %v is settled; only %v is employed and over", id, r.Week, w.week)
			}
		}
	}
}

// TestOvertimeDB_ThePartnerRuleIsTheCallers (T6): a person homed at A checks in at A every weekday and, on Friday, out
// on a partner's plaque (a real holding). Counted, Friday's pair is worked (2700, 300 over); dropped, Friday's
// check-in has no pair (2160, a 240 deficit). PartnerPunches is set under both rules, and not for a person who never
// punched at the partner.
func TestOvertimeDB_ThePartnerRuleIsTheCallers(t *testing.T) {
	w, svc, _ := newGridWorld(t)
	svc = w.overtimeService(svc)
	peerTenant, peerVenue, plaque := w.partner()
	away, home := w.person(w.a), w.person(w.a)
	w.staff(away, "monthly")
	w.staff(home, "monthly")
	w.fromTheWeek(away, home)
	w.workDays(away, 0, 1, 2, 3)
	w.tap(away, w.a, 4, 9, "in")
	w.partnerPunch(away, peerTenant, peerVenue, plaque, 4, 18)
	w.workDays(home, 0, 1, 2, 3, 4)

	q := w.query(away, home)
	counted := w.score(svc, q)
	q.Partners = grid.PartnersDropped
	dropped := w.score(svc, q)
	if p := counted[away]; !p.PartnerPunches || p.Month.Overtime != 300 || w.weekOf(p.Month).Worked != 2700 {
		t.Errorf("counted: partner %v, overtime %d, worked %d; want set, 300, 2700", p.PartnerPunches, p.Month.Overtime, w.weekOf(p.Month).Worked)
	}
	if p := dropped[away]; !p.PartnerPunches || p.Month.Overtime != 0 || p.Month.Deficit != 240 || w.weekOf(p.Month).Worked != 2160 {
		t.Errorf("dropped: partner %v, overtime %d, deficit %d, worked %d; want set, 0, 240, 2160",
			p.PartnerPunches, p.Month.Overtime, p.Month.Deficit, w.weekOf(p.Month).Worked)
	}
	for name, by := range map[string]map[uuid.UUID]grid.OvertimePerson{"counted": counted, "dropped": dropped} {
		if p := by[home]; p.PartnerPunches || p.Month.Overtime != 300 {
			t.Errorf("%s, CONTROL: the person who never left A: partner %v, overtime %d; want unset, 300", name, p.PartnerPunches, p.Month.Overtime)
		}
	}
}

// dayIndex is d's offset from the world's Monday, for tap and partnerPunch (negative before it).
func (w *gridWorld) dayIndex(d workweek.Date) int {
	at := func(x workweek.Date) time.Time { return time.Date(x.Year, x.Month, x.Day, 12, 0, 0, 0, time.UTC) }
	return int(at(d).Sub(at(w.week.Monday())).Hours() / 24)
}

// TestOvertimeDB_PartnerPunchesIsByBusinessDay: the bit reads the business day, as no_punches does, on a past month
// whose read window ends before the world's week. The window's last day is its last week's Sunday or the month's last
// calendar day, whichever is later, and its first day the first week's Monday or the 1st, whichever is earlier
// (Month.ReadWindow): the edges below are the window's own days, whatever weekday they fall on.
//   - late: in at A on the window's last day at 18:00, out on the partner's plaque at 01:00 the day after -- before
//     the 05:00 cutoff, so the last day's business day, in the window. The bit is set; Counted works 420 minutes
//     more than Dropped.
//   - early: one check-out on the partner's plaque at 03:00 on the window's first day -- the business day before
//     the window. The bit is not set (a calendar-instant reading would set it).
func TestOvertimeDB_PartnerPunchesIsByBusinessDay(t *testing.T) {
	w, svc, _ := newGridWorld(t)
	svc = w.overtimeService(svc)
	peerTenant, peerVenue, plaque := w.partner()
	// The month is one whose read window ends on its last owned week's Sunday. A month whose last calendar day comes
	// after that Sunday (November 2026 ends on Monday the 30th, a day of December's week) ends its window on a day no
	// scored week holds: the pair would set the bit and add no worked minute under either rule -- the weeks are the
	// month's owned weeks (HR-REF §4.4.1), the window only what is fetched. Which month that is depends on the day the
	// test runs, so it is searched for, not assumed (this test was red on 2026-12-23 for exactly that).
	month := workweek.WeekOf(w.week.Monday().AddDays(-35)).OwningMonth()
	for range 12 {
		if ws := month.Weeks(); month.ReadWindow().Through == ws[len(ws)-1].Sunday() {
			break
		}
		month = month.Prev()
	}
	window := month.ReadWindow()
	if ws := month.Weeks(); window.Through != ws[len(ws)-1].Sunday() {
		t.Fatalf("CONTROL: no month in a year before %v ends its window on its last owned Sunday", w.week)
	}
	if !window.Through.Before(w.week.Monday()) {
		t.Fatalf("CONTROL: the month's window %v reaches the world's week %v", window, w.week)
	}
	late, early := w.person(w.a), w.person(w.a)
	last := w.dayIndex(window.Through)
	w.tap(late, w.a, last, 18, "in")
	w.partnerPunch(late, peerTenant, peerVenue, plaque, last+1, 1)
	w.partnerPunch(early, peerTenant, peerVenue, plaque, w.dayIndex(window.From), 3)

	worked := func(m overtime.MonthResult) int64 {
		var n int64
		for _, r := range m.Weeks {
			n += r.Worked
		}
		return n
	}
	q := w.query(late, early)
	q.Month = month
	counted := w.score(svc, q)
	q.Partners = grid.PartnersDropped
	dropped := w.score(svc, q)
	for name, by := range map[string]map[uuid.UUID]grid.OvertimePerson{"counted": counted, "dropped": dropped} {
		if !by[late].PartnerPunches {
			t.Errorf("%s: late's 01:00 partner check-out closes the window's last day; the bit is not set", name)
		}
		if by[early].PartnerPunches {
			t.Errorf("%s: early's 03:00 partner punch on the window's first day is the business day before it; the bit is set", name)
		}
	}
	if c, d := worked(counted[late].Month), worked(dropped[late].Month); c != d+420 {
		t.Errorf("late: counted worked %d, dropped %d; want the partner pair's 420 minutes between them", c, d)
	}
}

// TestOvertimeDB_TheCreditViewIsTheCallers (T9): the sick Friday of a person homed at A credits in a view that shows
// A, and not in B's branch view (the leave reader's own rule: a record is shown when its unit is in view) -- there the
// week owes 2400 and 36 h are a 240 deficit. Which view a caller passes is T9's answer.
func TestOvertimeDB_TheCreditViewIsTheCallers(t *testing.T) {
	w, svc, _ := newGridWorld(t)
	svc = w.overtimeService(svc)
	p := w.person(w.a)
	w.staff(p, "monthly")
	w.fromTheWeek(p)
	w.workDays(p, 0, 1, 2, 3)
	w.sickDay(p, 4)

	q := w.query(p)
	for _, c := range []struct {
		name            string
		view            permission.View
		days            int
		overtime, short int64
	}{
		{"every venue", permission.ViewAll(), 1, 160, 0},
		{"branch A", permission.ViewOf(w.a), 1, 160, 0},
		{"branch B", permission.ViewOf(w.b), 0, 0, 240},
	} {
		q.CreditView = c.view
		m := w.score(svc, q)[p].Month
		if w.weekOf(m).CreditDays != c.days || m.Overtime != c.overtime || m.Deficit != c.short {
			t.Errorf("%s: credit days %d, overtime %d, deficit %d; want %d, %d, %d", c.name, w.weekOf(m).CreditDays, m.Overtime, m.Deficit,
				c.days, c.overtime, c.short)
		}
	}
}

// TestOvertimeDB_ReadsOneBusiness (Kabul 10, the belt): business A's reader asked for business B's person -- four days
// of B's taps, B's card fields, B's pay period and B's approved sick day -- scores nobody: the people read names
// A, and every statement after it reads only the people it returned. The reader opens its transaction in the query's
// own business, so no call can put B's id under A's RLS context; RLS on the tables is the existing tests'.
// CONTROL: B's own reader scores the person.
func TestOvertimeDB_ReadsOneBusiness(t *testing.T) {
	a, svcA, _ := newGridWorld(t)
	b, svcB, _ := newGridWorld(t)
	svcA, svcB = a.overtimeService(svcA), b.overtimeService(svcB)
	p := b.person(b.a)
	b.staff(p, "monthly")
	b.fromTheWeek(p)
	b.workDays(p, 0, 1, 3, 4)
	b.sickDay(p, 2)

	if got := a.score(svcA, a.query(p)); len(got) != 0 {
		t.Errorf("A's reader scored B's person: %+v", got)
	}
	if got := b.score(svcB, b.query(p)); got[p].Month.Overtime != 160 || b.weekOf(got[p].Month).CreditDays != 1 {
		t.Errorf("CONTROL: B's reader does not score its own person: %+v", got[p].Month.Totals)
	}
}

// TestOvertimeDB_TheSwitchAndTheUnsetAnswers (choice 2; T5, T6, T9): a business whose parity switch is off, or a
// reader never handed its sources, gets ErrNotAvailable and no figure; a query that leaves an open answer unset --
// WeekOverUnset or out of range, a zero Now, PartnersUnset, an empty CreditView -- gets ErrInvalid, never a silent pick.
func TestOvertimeDB_TheSwitchAndTheUnsetAnswers(t *testing.T) {
	w, svc, _ := newGridWorld(t)
	q := w.query(w.person(w.a))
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
	svc = w.overtimeService(svc)
	if _, err := svc.Overtime(w.ctx, q); err != nil {
		t.Fatalf("CONTROL: the full query: %v", err)
	}
	for name, mutate := range map[string]func(*grid.OvertimeQuery){
		"no business":   func(q *grid.OvertimeQuery) { q.TenantID = uuid.Nil },
		"WeekOverUnset": func(q *grid.OvertimeQuery) { q.WeekOver = workweek.WeekOverUnset },
		"a WeekOver out of range": func(q *grid.OvertimeQuery) {
			q.WeekOver = workweek.WeekOverSundayBusinessDay + 1
		},
		"a zero Now":          func(q *grid.OvertimeQuery) { q.Now = time.Time{} },
		"PartnersUnset":       func(q *grid.OvertimeQuery) { q.Partners = grid.PartnersUnset },
		"a rule out of range": func(q *grid.OvertimeQuery) { q.Partners = grid.PartnersDropped + 1 },
		"an empty CreditView": func(q *grid.OvertimeQuery) { q.CreditView = permission.View{} },
		"a view of no venue":  func(q *grid.OvertimeQuery) { q.CreditView = permission.ViewOf() },
	} {
		bad := q
		mutate(&bad)
		if _, err := svc.Overtime(w.ctx, bad); !errors.Is(err, grid.ErrInvalid) {
			t.Errorf("%s: %v; want ErrInvalid", name, err)
		}
	}
}
