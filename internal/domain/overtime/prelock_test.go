package overtime

import (
	"testing"

	"github.com/atknatk/tappa/internal/domain/workweek"
)

// TestWeek_APreLockWeekIsNotComputed (T8 (a)): a week locked before Phase E is NotComputed and carries no figure and no
// reason, whatever the live input says -- the live read is not its figure (ADR 0053 §2.2). Outside the employment
// window it stays NotEmployed: the week is not the person's at all. CONTROL: the same input without PreLock scores.
func TestWeek_APreLockWeekIsNotComputed(t *testing.T) {
	live := Input{Week: nov2, Finished: true, Employment: wholeWeeks, Contract: contract(4000), CreditDays: 1,
		Worked: hours(45), Unbucketed: 2}
	tests := []struct {
		name  string
		in    Input
		state State
	}{
		{"an eligible live week", live, NotComputed},
		{"a live reason", func() Input { i := live; i.Reason = Hourly; return i }(), NotComputed},
		{"a week not over", notOver(live), NotComputed},
		{"a partial week", partial(live), NotComputed},
		{"a Phase E lock beside it is ignored", with(live, hours(45), &Locked{Applies: true, Owed: hours(38)}), NotComputed},
		{"outside the employment window", gone(live), NotEmployed},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			in := tc.in
			in.PreLock = true
			r := Week(in)
			if r.State != tc.state {
				t.Fatalf("state %v; want %v", r.State, tc.state)
			}
			if tc.state == NotComputed && (r != WeekResult{Week: nov2, State: NotComputed}) {
				t.Errorf("a not computed week carries %+v; want its week and state alone", r)
			}
		})
	}
	if r := Week(live); r.State != Settled || r.Balance == 0 {
		t.Errorf("CONTROL: the live week is %v with balance %d; want Settled and scored", r.State, r.Balance)
	}
}

// TestMonth_APreLockWeekLeavesTheMonthWithoutANet (T8 (a), the MN table's shape): one week of the month locked before
// Phase E leaves the month with no net -- not the net of the other weeks -- and the month stays Eligible, so the row is
// drawn with the week to lock again; the other weeks keep their own figures.
//   - MN-style: four live 41 h weeks on a 40 h contract and the first one pre-lock: no net, NotComputed;
//   - every week ineligible live but one pre-lock: still Eligible (the pre-lock week's standing is unknown), no net;
//   - a deficit month (36 h weeks) with a pre-lock week: no deficit either;
//   - the pre-lock week outside the employment window: NotEmployed, the month nets as without it.
//
// CONTROL: the same months without PreLock net.
func TestMonth_APreLockWeekLeavesTheMonthWithoutANet(t *testing.T) {
	weeks := november.Weeks()
	month := func(worked int64, reason Reason, preLock bool, firstGone bool) MonthResult {
		return Month(november, func(w workweek.Week) Input {
			i := Input{Week: w, Finished: true, Employment: wholeWeeks, Contract: contract(4000), Worked: worked, Reason: reason}
			if firstGone {
				i.Employment = workweek.Employment{Hire: weeks[1].Monday()}
			}
			i.PreLock = preLock && w == weeks[0]
			return i
		}, true)
	}
	tests := []struct {
		name     string
		m        MonthResult
		eligible bool
		computed bool
		ot, def  int64
	}{
		{"a pre-lock week among overtime weeks", month(hours(41), "", true, false), true, false, 0, 0},
		{"a pre-lock week among ineligible weeks", month(hours(41), Hourly, true, false), true, false, 0, 0},
		{"a pre-lock week in a deficit month", month(hours(36), "", true, false), true, false, 0, 0},
		{"a pre-lock week outside the employment window", month(hours(41), "", true, true), true, true,
			hours(1) * int64(len(weeks)-1), 0},
		{"CONTROL: the overtime month", month(hours(41), "", false, false), true, true, hours(1) * int64(len(weeks)), 0},
		{"CONTROL: the deficit month", month(hours(36), "", false, false), true, true, 0, hours(4) * int64(len(weeks))},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := tc.m
			if m.Eligible != tc.eligible || m.NotComputed == tc.computed || m.Overtime != tc.ot || m.Deficit != tc.def || (!tc.computed && m.Credit != 0) {
				t.Errorf("eligible %v not computed %v net %d/%d credit %d; want %v %v %d/%d", m.Eligible, m.NotComputed,
					m.Overtime, m.Deficit, m.Credit, tc.eligible, !tc.computed, tc.ot, tc.def)
			}
			if !tc.computed && m.Weeks[1].State != Settled {
				t.Errorf("the second week is %v; want its own Settled figures", m.Weeks[1].State)
			}
		})
	}
}

// TestNet_ANotComputedWeekWins: Net returns no figure at all once a NotComputed week is among the weeks, wherever it
// sits, so a payroll never reads a net short of a week (T8 (a)).
func TestNet_ANotComputedWeekWins(t *testing.T) {
	over := WeekResult{State: Settled, Balance: hours(2), Overtime: hours(2), Credit: 30, Incomplete: true}
	for _, ws := range [][]WeekResult{
		{{State: NotComputed}, over},
		{over, {State: NotComputed}},
		{over, {State: NotComputed}, over},
	} {
		if got := Net(ws); got != (Totals{NotComputed: true}) {
			t.Errorf("Net(%v) = %+v; want NotComputed alone", ws, got)
		}
	}
	if got := Net([]WeekResult{over}); got.NotComputed || got.Overtime != hours(2) {
		t.Errorf("CONTROL: Net of one overtime week = %+v", got)
	}
}
