package overtime

// Payroll is the months' two totals (T20 (a), the user's answer of 2026-12-24): the overtime and the deductions,
// each the sum of the eligible months' own figure of that kind, with how many months carry one. Payroll pays the one
// and deducts the other, so one person's overtime never cancels another's deficit -- this is a sum per kind, not a
// net. An ineligible month adds nothing, its Incomplete mark included.
type Payroll struct {
	Overtime   int64
	Deductions int64
	// OvertimePeople and DeductionPeople count the months with a figure above zero of that kind.
	OvertimePeople  int
	DeductionPeople int
	// Incomplete: a month the totals count is incomplete.
	Incomplete bool
}

// PayrollOf sums months -- one per person, as the overtime reader returns them -- into the two totals.
func PayrollOf(months []MonthResult) Payroll {
	var p Payroll
	for _, m := range months {
		if !m.Eligible {
			continue
		}
		if m.Totals.Overtime > 0 {
			p.Overtime += m.Totals.Overtime
			p.OvertimePeople++
		}
		if m.Totals.Deficit > 0 {
			p.Deductions += m.Totals.Deficit
			p.DeductionPeople++
		}
		p.Incomplete = p.Incomplete || m.Totals.Incomplete
	}
	return p
}
