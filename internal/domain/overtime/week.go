package overtime

import "github.com/atknatk/tappa/internal/domain/workweek"

// Input is one person's week as the engine reads it (card choice 3). A locked week's input carries the lock's frozen
// figures (Locked, T7 (a)); a week locked before Phase E carries PreLock (T8 (a)).
type Input struct {
	Week workweek.Week
	// Finished is whether the week is over -- the caller's answer (card choice 9; T5). The engine never reads
	// a clock.
	Finished bool
	// Employment gives Employed and CountsDeficit (workweek).
	Employment workweek.Employment
	// Contract gives the threshold and a leave day's value; Divisor is the business's leave divisor (below 1
	// is the default six).
	Contract workweek.Contract
	Divisor  int
	// Reason is Eligibility's answer for this week (zero = eligible).
	Reason Reason
	// CreditDays is CreditDays' answer for this week.
	CreditDays int
	// Worked is the week's worked minutes from the one parity path (ledger.ParityDays, summed over the week's
	// business days). Unbucketed is the count of punches no day took; above zero the week is incomplete, and
	// its figures are still given (M17-32 choice 7).
	Worked     int64
	Unbucketed int
	// Locked is the week's lock snapshot (M17-38 choice 11; T7 (a), T10 (a)), nil for a week that is not locked or
	// whose snapshot predates Phase E. When set, Worked, Unbucketed and CreditDays above are the snapshot's too (the
	// caller's WeekSource puts them there), and the week is scored against the frozen eligibility and obligation, not
	// the live pay type, employment type, contract and credit.
	Locked *Locked
	// PreLock: the week is locked and its snapshot predates Phase E (figures_version NULL; T8 (a)). The week is
	// NotComputed: none of the live fields above is its figure. The employment window still tells a week that is not
	// the person's at all (NotEmployed).
	PreLock bool
}

// Locked is a locked week's frozen obligation: the eligibility bit at the lock (monthly pay + full time + a contract)
// and, when it is on, what the week owed (the threshold less the credit, at the lock).
type Locked struct {
	Applies bool
	Owed    int64
}

// Reason is a locked week's reason given the live read's: none when the frozen bit is on, else the live reason or, when
// the live read has none, IneligibleWhenLocked. Week and the Work Hours grid's locked columns both ask it here.
func (l Locked) Reason(live Reason) Reason {
	switch {
	case l.Applies:
		return ""
	case live == "":
		return IneligibleWhenLocked
	}
	return live
}

// WeekResult is a person's week (card choice 5). Every minute is an integer; Balance is signed.
type WeekResult struct {
	Week  workweek.Week
	State State
	// Partial: employed for part of the week only, so it can add overtime but never a deficit (OT-08).
	Partial bool
	// Incomplete: some punch took no day (Unbucketed > 0); Unbucketed is the count (the lock freezes it).
	Incomplete bool
	Unbucketed int
	// Reason is the input's; an ineligible week scores nothing. On a locked week it is the frozen bit's: none when it is
	// on, else the live reason or, when the live read has none, IneligibleWhenLocked.
	Reason Reason
	// Locked: scored from the lock's snapshot. Credit is then 0 -- the snapshot keeps the credit days, not their
	// minutes, and Owed is already net of them.
	Locked bool

	Worked     int64
	CreditDays int
	// Credit is the leave credit in minutes, capped at the week's threshold: spare credit is lost, it never
	// moves to another week (MN-05).
	Credit int64
	// Owed is the threshold less the credit.
	Owed     int64
	Overtime int64
	Deficit  int64
	Balance  int64
}

// Week balances one week (HR-REF §4.4.2, in our words):
//   - credit is the credit days times a leave day's value -- the value rounded first, then multiplied
//     (workweek.Contract.LeaveMinutes) -- and never more than the threshold;
//   - what is owed is the threshold less the credit;
//   - overtime is what the worked minutes exceed it by, or 0;
//   - the deficit is what they fall short by, but only in a week every day of which is employed, else 0;
//   - the balance is overtime less the deficit.
//
// A week outside the employment window is NotEmployed and scores nothing (its worked minutes are kept). An
// ineligible week keeps its worked minutes and credit days and scores nothing, Credit and Owed included.
//
// A locked week (in.Locked) is scored the same way against the lock's frozen bit and obligation: what is owed is the
// frozen Owed, so a contract or credit change after the lock does not move it (T7 (a)); the overtime, the deficit and
// the balance follow from it by the rules above. Whether the week is over and the employment window stay the caller's.
//
// A week locked before Phase E (in.PreLock) is NotComputed and carries nothing else: no reason, no minute (T8 (a)).
func Week(in Input) WeekResult {
	if in.PreLock && in.Employment.Employed(in.Week) {
		return WeekResult{Week: in.Week, State: NotComputed}
	}
	r := WeekResult{
		Week:       in.Week,
		Reason:     in.Reason,
		Worked:     in.Worked,
		CreditDays: in.CreditDays,
		Incomplete: in.Unbucketed > 0,
		Unbucketed: in.Unbucketed,
		Locked:     in.Locked != nil,
	}
	if in.Locked != nil {
		r.Reason = in.Locked.Reason(in.Reason)
	}
	switch {
	case !in.Employment.Employed(in.Week):
		r.State = NotEmployed
		return r
	case !in.Finished:
		r.State = NotOver
	}
	r.Partial = !in.Employment.CountsDeficit(in.Week)
	if r.Reason != "" {
		return r
	}
	if in.Locked != nil {
		r.Owed = max(0, in.Locked.Owed)
	} else {
		threshold := in.Contract.WeeklyThreshold()
		r.Credit = min(in.Contract.LeaveMinutes(in.CreditDays, in.Divisor), threshold)
		r.Owed = threshold - r.Credit
	}
	r.Overtime = max(0, in.Worked-r.Owed)
	if !r.Partial {
		r.Deficit = max(0, r.Owed-in.Worked)
	}
	r.Balance = r.Overtime - r.Deficit
	return r
}
