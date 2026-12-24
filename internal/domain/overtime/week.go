package overtime

import "github.com/atknatk/tappa/internal/domain/workweek"

// Input is one person's week as the engine reads it (card choice 3). It has no locked-week field yet: T7 (a) adds the
// frozen obligation and T8 a "not computed before the lock" state, with their answers.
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
}

// WeekResult is a person's week (card choice 5). Every minute is an integer; Balance is signed.
type WeekResult struct {
	Week  workweek.Week
	State State
	// Partial: employed for part of the week only, so it can add overtime but never a deficit (OT-08).
	Partial bool
	// Incomplete: some punch took no day (Unbucketed > 0).
	Incomplete bool
	// Reason is the input's; an ineligible week scores nothing.
	Reason Reason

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
func Week(in Input) WeekResult {
	r := WeekResult{
		Week:       in.Week,
		Reason:     in.Reason,
		Worked:     in.Worked,
		CreditDays: in.CreditDays,
		Incomplete: in.Unbucketed > 0,
	}
	switch {
	case !in.Employment.Employed(in.Week):
		r.State = NotEmployed
		return r
	case !in.Finished:
		r.State = NotOver
	}
	r.Partial = !in.Employment.CountsDeficit(in.Week)
	if in.Reason != "" {
		return r
	}
	threshold := in.Contract.WeeklyThreshold()
	r.Credit = min(in.Contract.LeaveMinutes(in.CreditDays, in.Divisor), threshold)
	r.Owed = threshold - r.Credit
	r.Overtime = max(0, in.Worked-r.Owed)
	if !r.Partial {
		r.Deficit = max(0, r.Owed-in.Worked)
	}
	r.Balance = r.Overtime - r.Deficit
	return r
}
