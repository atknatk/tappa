package overtime

import "github.com/atknatk/tappa/internal/domain/workweek"

// PayPeriod is one of a person's dated pay periods: its type and when it is in force. The caller reads the
// period's dates with workweek.DateIn(…, time.UTC) -- they are stored as midnight UTC (M17-09's note).
type PayPeriod struct {
	Type      PayType
	Effective workweek.Effective
}

// PayTypeOn is the pay type a week is scored under: the period in force on the week's Monday, by THE
// effective-dated resolver (T1 (a): the pay type is per period and the obligation follows that period's type,
// HR-REF §1.2.4; the week is built on its Monday, as the shift and staff weeks are). Someone who moves to
// monthly pay mid-week is scored from the next Monday's week. ok is false when no period is in force then.
func PayTypeOn(periods []PayPeriod, w workweek.Week) (PayType, bool) {
	p, ok := workweek.Resolve(periods, w.Monday(), func(p PayPeriod) workweek.Effective { return p.Effective })
	if !ok {
		return "", false
	}
	return p.Type, true
}

// Eligibility is the reason a week carries no obligation, or the zero Reason when it does: monthly pay AND
// full time AND a weekly contract above zero (HR-REF §4.3.7; MN-10, MN-11 (b)). hasPay is PayTypeOn's ok. The
// pay type is tested first, then the employment type, then the contract, so a person who fails several gets
// the first. A pay type outside the closed set is treated as no pay type: it never earns an obligation.
func Eligibility(pay PayType, hasPay bool, emp EmploymentType, c workweek.Contract) Reason {
	switch {
	case !hasPay:
		return NoPayType
	case pay == PayHourly:
		return Hourly
	case pay == PayDaily:
		return Daily
	case pay != PayMonthly:
		return NoPayType
	case emp != FullTime:
		return NotFullTime
	case c.WeeklyThreshold() <= 0:
		return NoFixedHours
	}
	return ""
}
