package workweek

// Employment is a person's employment window: the hire date and the termination date, each zero when it was
// not recorded (employees.hire_date, employees.termination_date -- M17-05, M17-07).
//
// THE TERMINATION DATE IS THE LAST DAY EMPLOYED, inclusive -- the reading HR-REF §1.2.3's predicate makes
// (terminationDate ≥ start keeps a leaver in that period). A window whose termination is before its hire
// holds no day.
type Employment struct {
	Hire        Date
	Termination Date
}

// Employed reports whether any day of w is inside the window. A week entirely outside it is not scored at
// all -- "--" on the Overtime page (HR-REF §4.4.2; PW-05's first week).
func (e Employment) Employed(w Week) bool {
	if !e.Hire.Zero() && !e.Termination.Zero() && e.Termination.Before(e.Hire) {
		return false
	}
	return (e.Hire.Zero() || !e.Hire.After(w.Sunday())) &&
		(e.Termination.Zero() || !e.Termination.Before(w.Monday()))
}

// CountsDeficit reports whether an open deficit counts in w: only when EVERY day of w is inside the window.
// A week with a mid-week hire or termination may add overtime but never produces a deficit -- "partial"
// (HR-REF §4.4.2; PW-05's second week; OT-08).
func (e Employment) CountsDeficit(w Week) bool {
	return e.Employed(w) &&
		(e.Hire.Zero() || !e.Hire.After(w.Monday())) &&
		(e.Termination.Zero() || !e.Termination.Before(w.Sunday()))
}

// InPayroll is the payroll inclusion predicate for a period, HR-REF §1.2.3 word for word:
//
//	(active AND (hire unset OR hire ≤ end)) OR (termination ≥ start AND (hire unset OR hire ≤ end))
//
// active is "not archived". Someone who leaves mid-period stays in that period; a termination date that was
// never recorded does not keep an archived person in. Which period (the calendar month or a month's
// ReadWindow) is the caller's.
func (e Employment) InPayroll(period Range, active bool) bool {
	hiredBy := e.Hire.Zero() || !e.Hire.After(period.Through)
	leftInOrAfter := !e.Termination.Zero() && !e.Termination.Before(period.From)
	return hiredBy && (active || leftInOrAfter)
}

// SumByWeek adds per-day minutes into weeks: out[i] is the sum over weeks[i]'s days, whether or not the
// person was employed that week (PW-05 sums 480 into a week it does not score). A day in none of the weeks
// is not counted; a week listed twice is summed into its first position.
func SumByWeek(weeks []Week, perDay map[Date]int64) []int64 {
	out := make([]int64, len(weeks))
	at := make(map[Week]int, len(weeks))
	for i, w := range weeks {
		if _, seen := at[w]; !seen {
			at[w] = i
		}
	}
	for d, minutes := range perDay {
		if i, ok := at[WeekOf(d)]; ok {
			out[i] += minutes
		}
	}
	return out
}
