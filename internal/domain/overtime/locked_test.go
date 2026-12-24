package overtime

import (
	"testing"

	"github.com/atknatk/tappa/internal/domain/workweek"
)

// TestWeek_ALockedWeekIsScoredAgainstItsFrozenObligation (M17-38 choice 11; T7 (a), T10 (a)): a locked week's input
// carries the lock's frozen bit and obligation, and the week is scored against them -- never the live contract, pay
// type or credit. Each case has a live input that would score differently, so a Week that read the live fields fails.
//   - frozen 38 h owed on a live 40 h contract with 2 credit days: 41 h worked is +3 h, not +1 h nor the credited live;
//   - frozen 38 h, 36 h worked, a whole week: −2 h; the same in a partial week: no deficit (OT-08 still the caller's);
//   - the frozen bit on over a live "paid hourly": eligible, scored;
//   - the frozen bit off over a live eligible person: IneligibleWhenLocked, nothing scored;
//   - the frozen bit off over a live "not full time": the live reason is kept (the snapshot keeps no reason);
//   - a week not over keeps its frozen figures out of nothing but the net (NotOver), as a live one does;
//   - outside the employment window: NotEmployed, nothing scored, as live.
//
// Credit is 0 on every locked week (the snapshot keeps days, not minutes), Locked is set, and Unbucketed is carried.
func TestWeek_ALockedWeekIsScoredAgainstItsFrozenObligation(t *testing.T) {
	live := func(reason Reason) Input {
		return Input{Week: nov2, Finished: true, Employment: wholeWeeks, Contract: contract(4000), Reason: reason,
			CreditDays: 2, Unbucketed: 1}
	}
	frozen := func(applies bool, owed int64) *Locked { return &Locked{Applies: applies, Owed: owed} }
	tests := []struct {
		name   string
		in     Input
		state  State
		reason Reason
		owed   int64
		ot     int64
		def    int64
		bal    int64
	}{
		{"frozen owed over a different live contract and credit", with(live(""), hours(41), frozen(true, hours(38))),
			Settled, "", hours(38), hours(3), 0, hours(3)},
		{"a frozen deficit in a whole week", with(live(""), hours(36), frozen(true, hours(38))),
			Settled, "", hours(38), 0, hours(2), -hours(2)},
		{"no deficit in a partial week", partial(with(live(""), hours(36), frozen(true, hours(38)))),
			Settled, "", hours(38), 0, 0, 0},
		{"the frozen bit on over a live hourly pay", with(live(Hourly), hours(40), frozen(true, hours(38))),
			Settled, "", hours(38), hours(2), 0, hours(2)},
		{"the frozen bit off over a live eligible person", with(live(""), hours(50), frozen(false, 0)),
			Settled, IneligibleWhenLocked, 0, 0, 0, 0},
		{"the frozen bit off keeps a live reason", with(live(NotFullTime), hours(50), frozen(false, 0)),
			Settled, NotFullTime, 0, 0, 0, 0},
		{"a week not over keeps its frozen figures", notOver(with(live(""), hours(41), frozen(true, hours(38)))),
			NotOver, "", hours(38), hours(3), 0, hours(3)},
		{"outside the employment window", gone(with(live(""), hours(41), frozen(true, hours(38)))),
			NotEmployed, "", 0, 0, 0, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := Week(tc.in)
			if r.State != tc.state || r.Reason != tc.reason || r.Owed != tc.owed || r.Overtime != tc.ot || r.Deficit != tc.def || r.Balance != tc.bal {
				t.Errorf("state %v reason %q owed %d overtime %d deficit %d balance %d; want %v %q %d %d %d %d",
					r.State, r.Reason, r.Owed, r.Overtime, r.Deficit, r.Balance, tc.state, tc.reason, tc.owed, tc.ot, tc.def, tc.bal)
			}
			if !r.Locked || r.Credit != 0 || r.Unbucketed != 1 || !r.Incomplete || r.CreditDays != 2 {
				t.Errorf("locked %v credit %d unbucketed %d incomplete %v credit days %d; want true 0 1 true 2",
					r.Locked, r.Credit, r.Unbucketed, r.Incomplete, r.CreditDays)
			}
		})
	}
	// CONTROL: the same live input without the lock scores the live contract and credit (40 h less two 400-minute days).
	if r := Week(live("")); r.Locked || r.Owed != hours(40)-800 || r.Credit != 800 {
		t.Errorf("CONTROL: the live week is locked %v, owes %d with credit %d; want false, %d, 800", r.Locked, r.Owed, r.Credit, hours(40)-800)
	}
}

// TestLocked_Reason: the frozen bit's reason, the one rule Week and the Work Hours grid's locked columns share.
func TestLocked_Reason(t *testing.T) {
	tests := []struct {
		name    string
		applies bool
		live    Reason
		want    Reason
	}{
		{"on over eligible", true, "", ""},
		{"on over a live reason", true, Daily, ""},
		{"off over eligible", false, "", IneligibleWhenLocked},
		{"off over a live reason", false, NoPayType, NoPayType},
	}
	for _, tc := range tests {
		if got := (Locked{Applies: tc.applies}).Reason(tc.live); got != tc.want {
			t.Errorf("%s: %q; want %q", tc.name, got, tc.want)
		}
	}
}

// TestMonth_ALockedWeekIsInTheNet: the frozen week's balance is netted like a live one (T7 (a): the net follows the
// snapshot), and a frozen-ineligible week alone leaves the month not Eligible with IneligibleWhenLocked.
func TestMonth_ALockedWeekIsInTheNet(t *testing.T) {
	weeks := november.Weeks()
	score := func(first *Locked) MonthResult {
		return Month(november, func(w workweek.Week) Input {
			i := Input{Week: w, Finished: true, Employment: wholeWeeks, Contract: contract(4000), Worked: hours(40)}
			if w == weeks[0] {
				i.Locked = first
			}
			return i
		}, true)
	}
	if m := score(&Locked{Applies: true, Owed: hours(38)}); m.Overtime != hours(2) || !m.Eligible {
		t.Errorf("a frozen 38 h week among live 40 h weeks: net overtime %d, eligible %v; want %d, true", m.Overtime, m.Eligible, hours(2))
	}
	all := Month(november, func(w workweek.Week) Input {
		return Input{Week: w, Finished: true, Employment: wholeWeeks, Contract: contract(4000), Worked: hours(40),
			Locked: &Locked{Applies: false}}
	}, true)
	if all.Eligible || all.Reason != IneligibleWhenLocked || all.Overtime != 0 || all.Deficit != 0 {
		t.Errorf("every week frozen ineligible: eligible %v, reason %q, net %d/%d; want false, %q, 0/0", all.Eligible, all.Reason,
			all.Overtime, all.Deficit, IneligibleWhenLocked)
	}
}

// with sets a case's worked minutes and lock.
func with(in Input, worked int64, l *Locked) Input {
	in.Worked, in.Locked = worked, l
	return in
}

// partial, notOver and gone move a case into a partial week, an unfinished week and a week outside the employment window.
func partial(in Input) Input { in.Employment = hiredWednesday; return in }
func notOver(in Input) Input { in.Finished = false; return in }
func gone(in Input) Input    { in.Employment.Termination = day("2026-11-01"); return in }
