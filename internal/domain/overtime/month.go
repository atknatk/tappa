package overtime

import "github.com/atknatk/tappa/internal/domain/workweek"

// Totals is a month's net (HR-REF §4.4.3). At most one of Overtime and Deficit is above zero.
type Totals struct {
	Overtime int64
	Deficit  int64
	// Credit is the summed, per-week capped credit of the weeks the net counts (MN-06).
	Credit int64
	// Incomplete: a week the net counts is incomplete.
	Incomplete bool
	// NotComputed: a week of the month was locked before Phase E (T8 (a)). The month has no net -- every figure above
	// is 0 -- until that week is locked again: a payroll never gets a net short of a week.
	NotComputed bool
}

// Net nets weeks: the signed balances of the Settled, eligible weeks are added, and the sum is split into
// overtime (above zero) and a deficit (below). A week that is not over, outside the employment window or
// ineligible adds nothing. A partial week adds its overtime and never a deficit (MN-07) -- Week already gave
// it none. A NotComputed week leaves the month without a net (Totals.NotComputed).
func Net(weeks []WeekResult) Totals {
	var t Totals
	var sum int64
	for _, w := range weeks {
		if w.State == NotComputed {
			return Totals{NotComputed: true}
		}
		if w.State != Settled || w.Reason != "" {
			continue
		}
		sum += w.Balance
		t.Credit += w.Credit
		t.Incomplete = t.Incomplete || w.Incomplete
	}
	t.Overtime = max(0, sum)
	t.Deficit = max(0, -sum)
	return t
}

// MonthResult is a person's month (card choice 5): the weeks the month owns, in order, and their net.
type MonthResult struct {
	Month workweek.Month
	Weeks []WeekResult
	Totals
	// Eligible: at least one week the person was employed in carries an obligation.
	Eligible bool
	// Reason is set only when the month is not Eligible and the person was employed in it: then it is the reason
	// of the latest employed week (the person's most recent standing). An Eligible month has none -- its
	// ineligible weeks carry their own. Not Eligible with no Reason is a person employed in no week of the month.
	Reason Reason
	// Exempt is NoPunches when the person had an eligible week and not one punch in the month's read window:
	// no deficit is charged, in the weeks or the net (MN-11 (a)).
	Exempt Exemption
}

// Month scores m: in is asked once for each week m owns (the Thursday rule, workweek.Month.Weeks), and the
// week it returns is forced to that week, so a caller cannot score a week of another month. hasPunches is
// whether the person has any punch in m.ReadWindow(), counting pending and listed ones and punches no day
// took (card choice 8).
func Month(m workweek.Month, in func(workweek.Week) Input, hasPunches bool) MonthResult {
	r := MonthResult{Month: m}
	eligible := false
	var lastReason Reason
	for _, w := range m.Weeks() {
		i := in(w)
		i.Week = w
		wr := Week(i)
		// A NotComputed week's standing at the lock is unknown; it counts as eligible, so the month is drawn with the
		// week that has to be locked again rather than dropped as not eligible.
		if wr.State != NotEmployed {
			if wr.Reason == "" {
				eligible = true
			} else {
				lastReason = wr.Reason
			}
		}
		r.Weeks = append(r.Weeks, wr)
	}
	r.Eligible = eligible
	if !eligible {
		r.Reason = lastReason
	} else if !hasPunches {
		r.Exempt = NoPunches
		for k := range r.Weeks {
			r.Weeks[k].Balance += r.Weeks[k].Deficit
			r.Weeks[k].Deficit = 0
		}
	}
	r.Totals = Net(r.Weeks)
	return r
}
