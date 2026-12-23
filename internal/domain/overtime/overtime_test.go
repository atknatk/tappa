package overtime

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/atknatk/tappa/internal/domain/workweek"
)

// day is a test row's date; a malformed literal is a broken test, not a case.
func day(s string) workweek.Date {
	d, err := workweek.ParseDate(s)
	if err != nil {
		panic("test date " + s + ": " + err.Error())
	}
	return d
}

// November 2026 owns four weeks under the Thursday rule: the Mondays 2, 9, 16 and 23 (the 30th's Thursday is
// in December). Every case is pinned to these dates; none reads the clock.
var (
	november = workweek.Month{Year: 2026, Month: time.November}
	nov2     = workweek.WeekOf(day("2026-11-02"))
)

// hours is whole hours in minutes; contract is a weekly contract in hundredths of an hour.
func hours(h int64) int64 { return h * 60 }

func contract(c workweek.CentiHours) workweek.Contract { return workweek.Contract{Weekly: c} }

// wholeWeeks is a window open on both sides: every week is employed and counts a deficit.
var wholeWeeks = workweek.Employment{}

// hiredWednesday is hired on the Wednesday of nov2's week, so that week is partial and the later ones whole.
var hiredWednesday = workweek.Employment{Hire: day("2026-11-04")}

// row is one week of a table case: its worked minutes and its credit days.
type row struct {
	worked int64
	credit int
}

// settle scores rows as consecutive finished weeks from nov2, under one contract, window and reason, at the
// default divisor.
func settle(c workweek.Contract, e workweek.Employment, reason Reason, rows ...row) []WeekResult {
	out := make([]WeekResult, 0, len(rows))
	w := nov2
	for _, r := range rows {
		out = append(out, Week(Input{
			Week: w, Finished: true, Employment: e, Contract: c, Reason: reason,
			CreditDays: r.credit, Worked: r.worked,
		}))
		w = w.Next()
	}
	return out
}

// TestWeek_TheWeeklyCases are OT-01...OT-09 (PAGES' weekly table, in our words): overtime, deficit and the
// capped credit of one week. The divisor is the default six, so a leave day is a sixth of the contract.
func TestWeek_TheWeeklyCases(t *testing.T) {
	tests := []struct {
		name                      string
		c                         workweek.Contract
		e                         workweek.Employment
		r                         row
		overtime, deficit, credit int64
	}{
		{"OT-01 fifty hours on a forty-hour contract are ten hours over", contract(4000), wholeWeeks, row{hours(50), 0}, 600, 0, 0},
		{"OT-01 thirty hours on a forty-hour contract are ten hours short", contract(4000), wholeWeeks, row{hours(30), 0}, 0, 600, 0},
		{"OT-02 one leave day lowers a 48 h week to forty hours owed", contract(4800), wholeWeeks, row{hours(40), 1}, 0, 0, 480},
		{"OT-03 minutes past the lowered obligation are overtime", contract(4800), wholeWeeks, row{2534, 1}, 134, 0, 480},
		{"OT-04 seven leave days are capped at the threshold", contract(4800), wholeWeeks, row{0, 7}, 0, 0, 2880},
		{"OT-04 when leave covers the whole contract, every worked hour is overtime", contract(4000), wholeWeeks, row{hours(10), 7}, 600, 0, 2400},
		{"OT-05 a leave day in a long week adds its value to the overtime", contract(4000), wholeWeeks, row{hours(50), 1}, 1000, 0, 400},
		{"OT-06 a 40.10 h contract owes 2406 minutes, so forty hours are six short", contract(4010), wholeWeeks, row{hours(40), 0}, 0, 6, 0},
		{"OT-06 and 41 hours are 54 minutes over", contract(4010), wholeWeeks, row{hours(41), 0}, 54, 0, 0},
		{"OT-07 an unpaid day credits like a paid one", contract(4800), wholeWeeks, row{hours(40), 1}, 0, 0, 480},
		{"OT-07 six credited days leave nothing owed, so eight hours are over", contract(4800), wholeWeeks, row{hours(8), 6}, 480, 0, 2880},
		{"OT-07 seven credited days with no work cap at the threshold", contract(4800), wholeWeeks, row{0, 7}, 0, 0, 2880},
		{"OT-08 a short partial week has no deficit", contract(4000), hiredWednesday, row{hours(12), 0}, 0, 0, 0},
		{"OT-08 a long partial week still has overtime", contract(4000), hiredWednesday, row{hours(50), 0}, 600, 0, 0},
		{"OT-09 a half-paid sick day is one whole credit day", contract(4800), wholeWeeks, row{hours(40), 1}, 0, 0, 480},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := settle(tc.c, tc.e, "", tc.r)[0]
			if got.Overtime != tc.overtime || got.Deficit != tc.deficit || got.Credit != tc.credit {
				t.Fatalf("overtime/deficit/credit = %d/%d/%d; want %d/%d/%d",
					got.Overtime, got.Deficit, got.Credit, tc.overtime, tc.deficit, tc.credit)
			}
			if got.Balance != got.Overtime-got.Deficit {
				t.Fatalf("balance %d is not overtime %d less deficit %d", got.Balance, got.Overtime, got.Deficit)
			}
			if got.Owed != tc.c.WeeklyThreshold()-got.Credit {
				t.Fatalf("owed %d is not the threshold %d less the credit %d", got.Owed, tc.c.WeeklyThreshold(), got.Credit)
			}
			if got.State != Settled || got.Worked != tc.r.worked || got.CreditDays != tc.r.credit {
				t.Fatalf("state/worked/days = %v/%d/%d; want settled/%d/%d", got.State, got.Worked, got.CreditDays, tc.r.worked, tc.r.credit)
			}
		})
	}
}

// TestNet_TheMonthlyCases are MN-01...MN-11 (PAGES' monthly table, in our words). Week scores the weeks, Net
// adds them; MN-11 (a) needs the month's punch signal and is TestMonth_NoPunchesChargesNoDeficit.
func TestNet_TheMonthlyCases(t *testing.T) {
	forty, fortyEight := contract(4000), contract(4800)
	tests := []struct {
		name                      string
		c                         workweek.Contract
		e                         workweek.Employment
		reason                    Reason
		rows                      []row
		overtime, deficit, credit int64
	}{
		{"MN-01 a long week and a short one net to nothing", forty, wholeWeeks, "", []row{{hours(50), 0}, {hours(30), 0}}, 0, 0, 0},
		{"MN-02 two long weeks add up", forty, wholeWeeks, "", []row{{hours(50), 0}, {hours(45), 0}}, 900, 0, 0},
		{"MN-03 two long weeks outweigh one short", forty, wholeWeeks, "", []row{{hours(50), 0}, {hours(50), 0}, {hours(30), 0}}, 600, 0, 0},
		{"MN-04 two short weeks outweigh one long", forty, wholeWeeks, "", []row{{hours(50), 0}, {hours(30), 0}, {hours(30), 0}}, 0, 600, 0},
		{"MN-05 spare credit in a leave week does not cover another week", forty, wholeWeeks, "", []row{{0, 7}, {hours(30), 0}}, 0, 600, 2400},
		{"MN-06 credit is summed week by week", fortyEight, wholeWeeks, "", []row{{hours(40), 1}, {hours(48), 0}, {0, 2}}, 0, 1920, 1440},
		{"MN-07 a partial week can lift the net", forty, hiredWednesday, "", []row{{hours(50), 0}, {hours(40), 0}, {hours(30), 0}}, 0, 0, 0},
		{"MN-07 but never lowers it", forty, hiredWednesday, "", []row{{hours(10), 0}, {hours(50), 0}}, 600, 0, 0},
		{"MN-08 five uneven weeks net to a 628-minute deficit", fortyEight, wholeWeeks, "",
			[]row{{2536, 0}, {2552, 0}, {2718, 0}, {2534, 1}, {2472, 1}}, 0, 628, 960},
		{"MN-09 a week with an unpaid day and three full weeks owe nothing", fortyEight, wholeWeeks, "",
			[]row{{hours(40), 1}, {hours(48), 0}, {hours(48), 0}, {hours(48), 0}}, 0, 0, 480},
		{"MN-10 part time has no obligation", contract(2000), wholeWeeks, NotFullTime, []row{{hours(50), 0}, {hours(5), 0}}, 0, 0, 0},
		{"MN-10 hourly pay has no obligation", forty, wholeWeeks, Hourly, []row{{hours(50), 0}, {hours(5), 0}}, 0, 0, 0},
		{"MN-10 daily pay has no obligation", forty, wholeWeeks, Daily, []row{{hours(50), 0}, {hours(5), 0}}, 0, 0, 0},
		{"MN-11 no contract hours give no overtime however long the week", contract(0), wholeWeeks, NoFixedHours, []row{{hours(50), 0}}, 0, 0, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			weeks := settle(tc.c, tc.e, tc.reason, tc.rows...)
			got := Net(weeks)
			if got.Overtime != tc.overtime || got.Deficit != tc.deficit || got.Credit != tc.credit {
				t.Fatalf("overtime/deficit/credit = %d/%d/%d; want %d/%d/%d",
					got.Overtime, got.Deficit, got.Credit, tc.overtime, tc.deficit, tc.credit)
			}
			if got.Overtime > 0 && got.Deficit > 0 {
				t.Fatalf("both overtime %d and deficit %d are above zero", got.Overtime, got.Deficit)
			}
			for _, w := range weeks {
				if w.Reason != tc.reason {
					t.Fatalf("week %v carries reason %q; want %q", w.Week, w.Reason, tc.reason)
				}
				if tc.reason != "" && (w.Overtime != 0 || w.Deficit != 0 || w.Credit != 0 || w.Owed != 0) {
					t.Fatalf("ineligible week %v scored %+v", w.Week, w)
				}
			}
		})
	}
}

// TestNet_MN08TheWeeksSigns pins MN-08's per-week balances, not only the sum: -344, -328, -162, +134, +72.
func TestNet_MN08TheWeeksSigns(t *testing.T) {
	weeks := settle(contract(4800), wholeWeeks, "", row{2536, 0}, row{2552, 0}, row{2718, 0}, row{2534, 1}, row{2472, 1})
	var got []int64
	for _, w := range weeks {
		got = append(got, w.Balance)
	}
	if want := []int64{-344, -328, -162, 134, 72}; !slices.Equal(got, want) {
		t.Fatalf("balances %v; want %v", got, want)
	}
}

// TestWeek_StatesAndMarks covers what a week is when it is not simply settled.
func TestWeek_StatesAndMarks(t *testing.T) {
	base := Input{Week: nov2, Finished: true, Employment: wholeWeeks, Contract: contract(4000), Worked: hours(30)}

	t.Run("a week outside the employment window is not scored but keeps its minutes", func(t *testing.T) {
		in := base
		in.Employment = workweek.Employment{Termination: day("2026-11-01")}
		in.CreditDays = 2
		got := Week(in)
		if got.State != NotEmployed || got.Worked != hours(30) || got.CreditDays != 2 ||
			got.Credit != 0 || got.Owed != 0 || got.Overtime != 0 || got.Deficit != 0 || got.Balance != 0 || got.Partial {
			t.Fatalf("got %+v", got)
		}
	})
	t.Run("a week not over shows its figures and says so", func(t *testing.T) {
		in := base
		in.Finished = false
		got := Week(in)
		if got.State != NotOver || got.Deficit != 600 || got.Balance != -600 {
			t.Fatalf("got %+v", got)
		}
	})
	t.Run("a punch no day took marks the week incomplete and keeps the figures", func(t *testing.T) {
		in := base
		in.Unbucketed = 1
		got := Week(in)
		if !got.Incomplete || got.Deficit != 600 {
			t.Fatalf("got %+v", got)
		}
	})
	t.Run("a termination mid-week makes the week partial", func(t *testing.T) {
		in := base
		in.Employment = workweek.Employment{Termination: day("2026-11-05")}
		got := Week(in)
		if !got.Partial || got.State != Settled || got.Deficit != 0 {
			t.Fatalf("got %+v", got)
		}
	})
	t.Run("an ineligible week keeps its minutes and days and scores nothing", func(t *testing.T) {
		in := base
		in.Reason = Hourly
		in.CreditDays = 1
		got := Week(in)
		if got.Reason != Hourly || got.Worked != hours(30) || got.CreditDays != 1 ||
			got.Credit != 0 || got.Owed != 0 || got.Deficit != 0 || got.Balance != 0 {
			t.Fatalf("got %+v", got)
		}
	})
	t.Run("a divisor below one is the default six", func(t *testing.T) {
		in := base
		in.CreditDays = 1
		in.Divisor = 0
		zero := Week(in)
		in.Divisor = 6
		six := Week(in)
		in.Divisor = 5
		five := Week(in)
		if zero.Credit != 400 || six.Credit != 400 || five.Credit != 480 {
			t.Fatalf("credit at divisor 0/6/5 = %d/%d/%d; want 400/400/480", zero.Credit, six.Credit, five.Credit)
		}
	})
}

// TestEligibility is the closed set of reasons (T2 (a), T3 (a), T11 (a)), and the order they are tested in.
func TestEligibility(t *testing.T) {
	forty := contract(4000)
	tests := []struct {
		name   string
		pay    PayType
		hasPay bool
		emp    EmploymentType
		c      workweek.Contract
		want   Reason
	}{
		{"monthly full time with contract hours is eligible", PayMonthly, true, FullTime, forty, ""},
		{"no pay period in force", "", false, FullTime, forty, NoPayType},
		{"hourly pay", PayHourly, true, FullTime, forty, Hourly},
		{"daily pay", PayDaily, true, FullTime, forty, Daily},
		{"a pay type outside the set earns nothing", PayType("weekly"), true, FullTime, forty, NoPayType},
		{"part time", PayMonthly, true, PartTime, forty, NotFullTime},
		{"probation is not full time", PayMonthly, true, Probation, forty, NotFullTime},
		{"an employment type not set is not full time", PayMonthly, true, "", forty, NotFullTime},
		{"no contract hours", PayMonthly, true, FullTime, contract(0), NoFixedHours},
		{"a negative contract is no contract", PayMonthly, true, FullTime, contract(-100), NoFixedHours},
		{"the pay type is tested before the employment type", PayHourly, true, PartTime, contract(0), Hourly},
		{"the employment type is tested before the contract", PayMonthly, true, PartTime, contract(0), NotFullTime},
		{"a pay type given without a period is still no period", PayMonthly, false, FullTime, forty, NoPayType},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := Eligibility(tc.pay, tc.hasPay, tc.emp, tc.c); got != tc.want {
				t.Fatalf("Eligibility = %q; want %q", got, tc.want)
			}
		})
	}
}

// TestPayTypeOn reads the pay type on the week's Monday (T1 (a)) with THE resolver.
func TestPayTypeOn(t *testing.T) {
	at := time.Date(2026, time.January, 1, 9, 0, 0, 0, time.UTC)
	hourlyFromJanuary := PayPeriod{Type: PayHourly, Effective: workweek.Effective{From: day("2026-01-01"), CreatedAt: at, ID: [16]byte{15: 1}}}
	monthlyFromWednesday := PayPeriod{Type: PayMonthly, Effective: workweek.Effective{From: day("2026-11-11"), CreatedAt: at, ID: [16]byte{15: 2}}}
	periods := []PayPeriod{monthlyFromWednesday, hourlyFromJanuary}

	tests := []struct {
		name   string
		ps     []PayPeriod
		week   workweek.Week
		want   PayType
		wantOK bool
	}{
		{"a move to monthly on a Wednesday leaves that week hourly", periods, workweek.WeekOf(day("2026-11-09")), PayHourly, true},
		{"the next Monday's week is monthly", periods, workweek.WeekOf(day("2026-11-16")), PayMonthly, true},
		{"a week before every period has none", periods, workweek.WeekOf(day("2025-12-29")), "", false},
		{"no periods at all", nil, nov2, "", false},
		{"a period that ended before the Monday is not in force", []PayPeriod{{Type: PayMonthly, Effective: workweek.Effective{
			From: day("2026-10-01"), Through: day("2026-11-01"), CreatedAt: at}}}, nov2, "", false},
		{"on the same start the newer record wins", []PayPeriod{
			{Type: PayHourly, Effective: workweek.Effective{From: day("2026-11-02"), CreatedAt: at}},
			{Type: PayMonthly, Effective: workweek.Effective{From: day("2026-11-02"), CreatedAt: at.Add(time.Hour)}},
		}, nov2, PayMonthly, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := PayTypeOn(tc.ps, tc.week)
			if got != tc.want || ok != tc.wantOK {
				t.Fatalf("PayTypeOn = %q, %v; want %q, %v", got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

// TestCreditDays is card choice 7's day set: approved non-rest leave and, when the setting is on, paid
// holidays; once per day; inside the employment window; punched leave loses its credit (Q92 (a)), a punched
// holiday keeps it (T4 (a)). The week is the 2nd to the 8th of November 2026.
func TestCreditDays(t *testing.T) {
	mon, tue, sun := day("2026-11-02"), day("2026-11-03"), day("2026-11-08")
	leave := func(ds ...workweek.Date) []LeaveDay {
		out := make([]LeaveDay, 0, len(ds))
		for _, d := range ds {
			out = append(out, LeaveDay{Day: d})
		}
		return out
	}
	week := nov2.Days()
	all := week[:]
	tests := []struct {
		name string
		e    workweek.Employment
		c    Credits
		want int
	}{
		{"nothing credits nothing", wholeWeeks, Credits{}, 0},
		{"one approved leave day", wholeWeeks, Credits{Leave: leave(mon)}, 1},
		{"a rest day never credits", wholeWeeks, Credits{Leave: []LeaveDay{{Day: mon, Rest: true}}}, 0},
		{"two records on one day count once", wholeWeeks, Credits{Leave: leave(mon, mon)}, 1},
		{"a leave day outside the week", wholeWeeks, Credits{Leave: leave(day("2026-11-09"))}, 0},
		{"a punched leave day credits nothing", wholeWeeks, Credits{Leave: leave(mon), Punched: []workweek.Date{mon}}, 0},
		{"a punch on another day leaves the leave day alone", wholeWeeks, Credits{Leave: leave(mon), Punched: []workweek.Date{tue}}, 1},
		{"a holiday with the setting on", wholeWeeks, Credits{HolidayCredit: true, Holidays: []workweek.Date{tue}}, 1},
		{"a holiday with the setting off", wholeWeeks, Credits{Holidays: []workweek.Date{tue}}, 0},
		{"a holiday and a leave day on one day count once", wholeWeeks, Credits{HolidayCredit: true, Holidays: []workweek.Date{mon}, Leave: leave(mon)}, 1},
		{"a holiday on a rest-labelled day credits", wholeWeeks, Credits{HolidayCredit: true, Holidays: []workweek.Date{mon}, Leave: []LeaveDay{{Day: mon, Rest: true}}}, 1},
		{"a holiday on a Sunday credits", wholeWeeks, Credits{HolidayCredit: true, Holidays: []workweek.Date{sun}}, 1},
		{"a punched holiday still credits", wholeWeeks, Credits{HolidayCredit: true, Holidays: []workweek.Date{mon}, Punched: []workweek.Date{mon}}, 1},
		{"a punched day that is both holiday and leave credits once", wholeWeeks, Credits{HolidayCredit: true, Holidays: []workweek.Date{mon}, Leave: leave(mon), Punched: []workweek.Date{mon}}, 1},
		{"a leave day before the hire date", hiredWednesday, Credits{Leave: leave(tue)}, 0},
		{"a holiday before the hire date", hiredWednesday, Credits{HolidayCredit: true, Holidays: []workweek.Date{tue}}, 0},
		{"the hire date itself credits", hiredWednesday, Credits{Leave: leave(day("2026-11-04"))}, 1},
		{"a day after the termination date", workweek.Employment{Termination: tue}, Credits{Leave: leave(day("2026-11-04"))}, 0},
		{"the termination date itself credits", workweek.Employment{Termination: tue}, Credits{Leave: leave(tue)}, 1},
		{"a reversed window holds no day", workweek.Employment{Hire: sun, Termination: mon}, Credits{Leave: leave(mon)}, 0},
		{"a full week of leave is seven", wholeWeeks, Credits{Leave: leave(all...)}, 7},
		{"a holiday on top of a full week is still seven", wholeWeeks, Credits{Leave: leave(all...), HolidayCredit: true, Holidays: []workweek.Date{mon}}, 7},
		{"an out-of-range literal is its real day", wholeWeeks, Credits{Leave: leave(workweek.Date{Year: 2026, Month: time.October, Day: 33})}, 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := CreditDays(nov2, tc.e, tc.c); got != tc.want {
				t.Fatalf("CreditDays = %d; want %d", got, tc.want)
			}
		})
	}
}

// TestMonth_ScoresTheWeeksItOwns: November 2026 asks for its four Thursday weeks, in order, and a week the
// caller returns for another date is put back on the week asked.
func TestMonth_ScoresTheWeeksItOwns(t *testing.T) {
	var asked []workweek.Date
	r := Month(november, func(w workweek.Week) Input {
		asked = append(asked, w.Monday())
		return Input{Week: workweek.WeekOf(day("2020-01-06")), Finished: true, Contract: contract(4000), Worked: hours(40)}
	}, true)
	want := []workweek.Date{day("2026-11-02"), day("2026-11-09"), day("2026-11-16"), day("2026-11-23")}
	if !slices.Equal(asked, want) {
		t.Fatalf("asked %v; want %v", asked, want)
	}
	for k, w := range r.Weeks {
		if w.Week.Monday() != want[k] {
			t.Fatalf("week %d is %v; want %v", k, w.Week, want[k])
		}
	}
	if r.Month != november || !r.Eligible || r.Overtime != 0 || r.Deficit != 0 || r.Reason != "" || r.Exempt != "" {
		t.Fatalf("got %+v", r)
	}
}

// TestMonth_AWeekNotOverStaysOutOfTheNet: the last week is unfinished and short; its deficit is shown on the
// week and left out of the net (HR-REF §4.7/12).
func TestMonth_AWeekNotOverStaysOutOfTheNet(t *testing.T) {
	last := workweek.WeekOf(day("2026-11-23"))
	r := Month(november, func(w workweek.Week) Input {
		in := Input{Finished: w != last, Contract: contract(4000), Worked: hours(45)}
		if w == last {
			in.Worked = hours(10)
		}
		return in
	}, true)
	if got := r.Weeks[3]; got.State != NotOver || got.Deficit != 1800 {
		t.Fatalf("last week %+v; want not over with an 1800-minute deficit", got)
	}
	if r.Overtime != 900 || r.Deficit != 0 {
		t.Fatalf("net %d/%d; want 900/0", r.Overtime, r.Deficit)
	}
}

// TestMonth_NoPunchesChargesNoDeficit is MN-11 (a): an eligible person with no punch in the read window is
// charged nothing, in the weeks and the net, and the exemption is named.
func TestMonth_NoPunchesChargesNoDeficit(t *testing.T) {
	r := Month(november, func(workweek.Week) Input {
		return Input{Finished: true, Contract: contract(4000)}
	}, false)
	if r.Exempt != NoPunches || r.Deficit != 0 || r.Overtime != 0 || r.Reason != "" {
		t.Fatalf("got exempt %q, net %d/%d, reason %q", r.Exempt, r.Overtime, r.Deficit, r.Reason)
	}
	for _, w := range r.Weeks {
		if w.Deficit != 0 || w.Balance != 0 {
			t.Fatalf("week %v still charges %d", w.Week, w.Deficit)
		}
	}

	t.Run("with a punch the same month is charged", func(t *testing.T) {
		r := Month(november, func(workweek.Week) Input { return Input{Finished: true, Contract: contract(4000)} }, true)
		if r.Exempt != "" || r.Deficit != 4*2400 {
			t.Fatalf("got exempt %q, deficit %d; want none and %d", r.Exempt, r.Deficit, 4*2400)
		}
	})
	t.Run("an ineligible month is not called exempt", func(t *testing.T) {
		r := Month(november, func(workweek.Week) Input { return Input{Finished: true, Reason: Hourly} }, false)
		if r.Exempt != "" || r.Reason != Hourly || r.Eligible {
			t.Fatalf("got exempt %q, reason %q, eligible %v; want none, hourly, false", r.Exempt, r.Reason, r.Eligible)
		}
	})
}

// TestMonth_Reason: the month names a reason only when no employed week is eligible, and then the latest
// one; weeks outside the window do not vote.
func TestMonth_Reason(t *testing.T) {
	third := workweek.WeekOf(day("2026-11-16"))
	t.Run("hourly then daily names the latest", func(t *testing.T) {
		r := Month(november, func(w workweek.Week) Input {
			if w.Monday().Before(third.Monday()) {
				return Input{Finished: true, Reason: Hourly}
			}
			return Input{Finished: true, Reason: Daily}
		}, true)
		if r.Reason != Daily {
			t.Fatalf("reason %q; want daily", r.Reason)
		}
	})
	t.Run("one eligible week clears the month's reason and keeps the weeks'", func(t *testing.T) {
		r := Month(november, func(w workweek.Week) Input {
			if w == third {
				return Input{Finished: true, Contract: contract(4000), Worked: hours(45)}
			}
			return Input{Finished: true, Reason: Hourly, Worked: hours(45)}
		}, true)
		if r.Reason != "" || !r.Eligible || r.Overtime != 300 || r.Weeks[0].Reason != Hourly {
			t.Fatalf("got reason %q, overtime %d, first week %q", r.Reason, r.Overtime, r.Weeks[0].Reason)
		}
	})
	t.Run("a week outside the window does not vote", func(t *testing.T) {
		left := workweek.Employment{Termination: day("2026-11-10")}
		r := Month(november, func(w workweek.Week) Input {
			if w.Monday().Before(third.Monday()) {
				return Input{Finished: true, Employment: left, Reason: NotFullTime}
			}
			return Input{Finished: true, Employment: left, Reason: NoFixedHours}
		}, true)
		if r.Reason != NotFullTime {
			t.Fatalf("reason %q; want not_full_time (the later weeks are outside the window)", r.Reason)
		}
	})
	t.Run("a month entirely outside the window names nothing", func(t *testing.T) {
		gone := workweek.Employment{Termination: day("2026-10-01")}
		r := Month(november, func(workweek.Week) Input { return Input{Finished: true, Employment: gone, Reason: Hourly} }, false)
		if r.Reason != "" || r.Exempt != "" || r.Eligible {
			t.Fatalf("got reason %q, exempt %q, eligible %v; want none of them", r.Reason, r.Exempt, r.Eligible)
		}
		for _, w := range r.Weeks {
			if w.State != NotEmployed {
				t.Fatalf("week %v is %v", w.Week, w.State)
			}
		}
	})
}

// TestNet_IncompleteAndSkippedWeeks: an incomplete counted week marks the net; a week the net skips does not.
func TestNet_IncompleteAndSkippedWeeks(t *testing.T) {
	counted := WeekResult{State: Settled, Balance: 60, Credit: 10, Incomplete: true}
	notOver := WeekResult{State: NotOver, Balance: 1000, Credit: 1000, Incomplete: true}
	gone := WeekResult{State: NotEmployed, Balance: 1000, Incomplete: true}
	ineligible := WeekResult{State: Settled, Reason: Daily, Balance: 1000, Incomplete: true}
	if got := Net([]WeekResult{counted, notOver, gone, ineligible}); got != (Totals{Overtime: 60, Credit: 10, Incomplete: true}) {
		t.Fatalf("got %+v", got)
	}
	if got := Net([]WeekResult{notOver, gone, ineligible}); got != (Totals{}) {
		t.Fatalf("skipped weeks netted %+v", got)
	}
}

// TestOvertime_LinksOnlyTheStandardLibraryAndWorkweek measures the package's purity with the toolchain's own
// listing, in the form of TestShiftplan_LinksOnlyTheStandardLibraryAndWorkweek: every package in its closure
// is the standard library's or internal/domain/workweek, and none of them is database/sql, net, net/http or
// os/exec.
//
// POSITIVE CONTROLS: internal/db's closure holds pgx, so the check can see a driver; net/http's and
// database/sql's own closures are flagged by name, so the forbidden list is read; and this package's closure
// holds workweek, so the listing sees the module's own packages.
func TestOvertime_LinksOnlyTheStandardLibraryAndWorkweek(t *testing.T) {
	const module = "github.com/atknatk/tappa/internal/"
	list := func(pkg string) [][2]string {
		t.Helper()
		cmd := exec.Command("go", "list", "-deps", "-f", "{{.ImportPath}}|{{.Standard}}", pkg)
		cmd.Env = append(os.Environ(), "GOFLAGS=")
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("go list -deps %s: %v", pkg, err)
		}
		var deps [][2]string
		for _, line := range strings.Fields(string(out)) {
			path, std, ok := strings.Cut(line, "|")
			if !ok {
				t.Fatalf("go list printed %q", line)
			}
			deps = append(deps, [2]string{path, std})
		}
		return deps
	}
	allowed := module + "domain/workweek"
	findings := func(self string, deps [][2]string) []string {
		var bad []string
		for _, d := range deps {
			switch {
			case d[0] == self, d[0] == allowed:
			case d[1] != "true":
				bad = append(bad, d[0]+" (not the standard library)")
			case slices.Contains([]string{"database/sql", "database/sql/driver", "net", "net/http", "os/exec"}, d[0]):
				bad = append(bad, d[0]+" (a database or network package)")
			}
		}
		return bad
	}

	control := findings(module+"db", list(module+"db"))
	if !slices.ContainsFunc(control, func(s string) bool { return strings.Contains(s, "jackc/pgx") }) {
		t.Fatalf("POSITIVE CONTROL FAILED: internal/db's closure shows no pgx (%d findings); the check is blind", len(control))
	}
	for _, pkg := range []string{"net/http", "database/sql"} {
		if bad := findings("", list(pkg)); !slices.Contains(bad, pkg+" (a database or network package)") {
			t.Fatalf("POSITIVE CONTROL FAILED: %s's own closure is not flagged as %s (%v); the forbidden list is blind", pkg, pkg, bad)
		}
	}
	self := module + "domain/overtime"
	deps := list(self)
	if !slices.ContainsFunc(deps, func(d [2]string) bool { return d[0] == allowed }) {
		t.Fatalf("POSITIVE CONTROL FAILED: the closure of %s does not show %s; the listing has gone blind", self, allowed)
	}
	if len(deps) < 5 {
		t.Fatalf("the closure of %s has %d packages; the listing has gone blind", self, len(deps))
	}
	if bad := findings(self, deps); len(bad) > 0 {
		t.Errorf("%s must link the standard library and workweek only; it links %v", self, bad)
	}
}

// TestOvertime_HasNoFloat reads the package's own source (CLAUDE.md §6: no float for hours), in the form of
// TestShiftplan_HasNoFloat: no float32 or float64 named anywhere, no floating-point literal, no import of math
// or math/big, and no strconv function with Float in its name.
//
// POSITIVE CONTROL: the same reader finds all four in a snippet that has them.
func TestOvertime_HasNoFloat(t *testing.T) {
	floats := func(f *ast.File) []string {
		var found []string
		ast.Inspect(f, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.Ident:
				if x.Name == "float32" || x.Name == "float64" {
					found = append(found, x.Name)
				}
			case *ast.BasicLit:
				if x.Kind == token.FLOAT {
					found = append(found, x.Value)
				}
			case *ast.ImportSpec:
				if path := strings.Trim(x.Path.Value, `"`); path == "math" || path == "math/big" {
					found = append(found, "import "+path)
				}
			case *ast.SelectorExpr:
				if pkg, ok := x.X.(*ast.Ident); ok && pkg.Name == "strconv" && strings.Contains(x.Sel.Name, "Float") {
					found = append(found, "strconv."+x.Sel.Name)
				}
			}
			return true
		})
		return found
	}

	fset := token.NewFileSet()
	const snippet = `package p

import (
	"math"
	"strconv"
)

var x float64 = 1.5
var y, _ = strconv.ParseFloat("1", 64)
var z = strconv.FormatFloat
var w = math.MaxInt64
`
	probe, err := parser.ParseFile(fset, "probe.go", snippet, 0)
	if err != nil {
		t.Fatal(err)
	}
	got := floats(probe)
	slices.Sort(got)
	if want := []string{"1.5", "float64", "import math", "strconv.FormatFloat", "strconv.ParseFloat"}; !slices.Equal(got, want) {
		t.Fatalf("POSITIVE CONTROL FAILED: the reader found %v in the snippet; want %v", got, want)
	}

	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	read := 0
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || filepath.Ext(name) != ".go" || strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		read++
		if got := floats(f); len(got) > 0 {
			t.Errorf("%s uses a float: %v", name, got)
		}
	}
	if read < 5 {
		t.Fatalf("read %d source files; the scan has gone blind", read)
	}
}
