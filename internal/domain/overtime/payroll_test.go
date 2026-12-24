package overtime

import "testing"

// TestPayrollOf_SumsEachKindApart (T20 (a)): the overtime and the deductions are summed apart, never netted; an
// ineligible month adds nothing, its mark included; a zero month counts nobody. A counted month that is not computed
// (T8 (a)) makes the totals not computed, with no figure, whatever the other months hold; an ineligible one does not.
func TestPayrollOf_SumsEachKindApart(t *testing.T) {
	month := func(eligible bool, tot Totals) MonthResult { return MonthResult{Eligible: eligible, Totals: tot} }
	tests := []struct {
		name   string
		months []MonthResult
		want   Payroll
	}{
		{"none", nil, Payroll{}},
		{"one person's overtime does not cancel another's deficit",
			[]MonthResult{month(true, Totals{Overtime: 125}), month(true, Totals{Deficit: 90, Incomplete: true}), month(true, Totals{Deficit: 30})},
			Payroll{Overtime: 125, Deductions: 120, OvertimePeople: 1, DeductionPeople: 2, Incomplete: true}},
		{"an ineligible month adds nothing, its mark included",
			[]MonthResult{month(true, Totals{Overtime: 60}), month(false, Totals{Overtime: 600, Deficit: 300, Incomplete: true})},
			Payroll{Overtime: 60, OvertimePeople: 1}},
		{"a zero month counts nobody", []MonthResult{month(true, Totals{})}, Payroll{}},
		{"a not computed month makes the totals not computed",
			[]MonthResult{month(true, Totals{Overtime: 125}), month(true, Totals{NotComputed: true}), month(true, Totals{Deficit: 30, Incomplete: true})},
			Payroll{NotComputed: true}},
		{"an ineligible not computed month changes nothing (CONTROL)",
			[]MonthResult{month(true, Totals{Overtime: 60}), month(false, Totals{NotComputed: true})},
			Payroll{Overtime: 60, OvertimePeople: 1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := PayrollOf(tt.months); got != tt.want {
				t.Errorf("PayrollOf = %+v, want %+v", got, tt.want)
			}
		})
	}
}
