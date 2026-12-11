package workweek

import (
	"errors"
	"testing"
)

// hours is a test row's decimal hours; "" is the document's null (not set), which Contract reads as zero.
func hours(s string) CentiHours {
	if s == "" {
		return 0
	}
	c, err := ParseCentiHours(s)
	if err != nil {
		panic("test hours " + s + ": " + err.Error())
	}
	return c
}

// TestContract_LeaveMinutes is PAGES §D.10 LR-01...LR-03 (each tuple of a case is a part of its row) at the
// default divisor: a sixth of the weekly contract, rounded before it is multiplied; the standard day only
// without a contract; 8 h when neither is set. The rows after them are not document cases.
func TestContract_LeaveMinutes(t *testing.T) {
	type tuple struct {
		days                int
		standardDay, weekly string // "" = null
		want                int64
	}
	tests := []struct {
		name    string
		divisor int
		tuples  []tuple
	}{
		{"LR-01 a sixth of the contract", DefaultLeaveDivisor, []tuple{
			{1, "8", "48", 480}, {1, "8", "42", 420}, {3, "8", "40", 1200}, {1, "", "42", 420},
		}},
		{"LR-02 fallback without a contract", DefaultLeaveDivisor, []tuple{
			{1, "8", "0", 480}, {2, "7", "", 840},
		}},
		{"LR-03 zero days, or no contract and no standard day", DefaultLeaveDivisor, []tuple{
			{0, "8", "48", 0}, {3, "", "0", 1440}, {3, "", "", 1440},
		}},
		{"an unset divisor is the default six", 0, []tuple{
			{1, "8", "48", 480}, {1, "8", "42", 420},
		}},
		{"the divisor is the business's setting: a five-day week", 5, []tuple{
			{1, "8", "40", 480}, {1, "8", "42", 504}, {2, "7.5", "0", 900},
		}},
		{"the day is rounded half up, then multiplied: 40.05 h is 400.5 -> 401 a day", DefaultLeaveDivisor, []tuple{
			{1, "8", "40.05", 401}, {3, "8", "40.05", 1203},
		}},
		{"a fractional standard day rounds to the minute", DefaultLeaveDivisor, []tuple{
			{1, "7.33", "0", 440}, {2, "7.33", "", 880},
		}},
		{"negative days are none", DefaultLeaveDivisor, []tuple{{-2, "8", "48", 0}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			for _, p := range tc.tuples {
				c := Contract{Weekly: hours(p.weekly), StandardDay: hours(p.standardDay)}
				if got := c.LeaveMinutes(p.days, tc.divisor); got != p.want {
					t.Errorf("(%d, %q, %q) / %d = %d min, want %d", p.days, p.standardDay, p.weekly, tc.divisor, got, p.want)
				}
			}
		})
	}
}

// TestCentiHours_Minutes is the inherited rounding rule, minutes = (c x 60 + 50) / 100, with OT-06's
// threshold as a row: 40.10 h is 2406 minutes, computed in integers.
func TestCentiHours_Minutes(t *testing.T) {
	tests := []struct {
		name  string
		hours CentiHours
		want  int64
	}{
		{"OT-06 fractional contract threshold: 40.10 h", hours("40.10"), 2406},
		{"40 h", hours("40"), 2400},
		{"48 h", hours("48.00"), 2880},
		{"7.5 h", hours("7.5"), 450},
		{"0.01 h is 0.6 min, up to 1", 1, 1},
		{"0.02 h is 1.2 min, down to 1", 2, 1},
		{"0.03 h is 1.8 min, up to 2", 3, 2},
		{"0.05 h is exactly 3 min", 5, 3},
		{"the largest numeric(6,2): 9999.99 h", hours("9999.99"), 599999},
		{"nothing", 0, 0},
		{"a negative value rounds symmetrically", -3, -2},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.hours.Minutes(); got != tc.want {
				t.Errorf("%d centi-hours = %d min, want %d", tc.hours, got, tc.want)
			}
		})
	}

	// The weekly threshold is the contract rounded the same way; no contract is no threshold.
	for _, tc := range []struct {
		c    Contract
		want int64
	}{
		{Contract{Weekly: hours("40.10")}, 2406}, // OT-06
		{Contract{Weekly: hours("48"), StandardDay: hours("8")}, 2880},
		{Contract{StandardDay: hours("8")}, 0},
		{Contract{Weekly: -100}, 0},
	} {
		if got := tc.c.WeeklyThreshold(); got != tc.want {
			t.Errorf("WeeklyThreshold(%+v) = %d, want %d", tc.c, got, tc.want)
		}
	}
	// The inherited constraints' two leave-day examples: (c x 60 + 300) / 600.
	if a, b := (Contract{Weekly: hours("40")}).LeaveDayMinutes(6), (Contract{Weekly: hours("42")}).LeaveDayMinutes(6); a != 400 || b != 420 {
		t.Errorf("a leave day of 40 h is %d min and of 42 h %d, want 400 and 420", a, b)
	}
}

func TestParseCentiHours(t *testing.T) {
	for s, want := range map[string]CentiHours{
		"0": 0, "0.00": 0, "48": 4800, "48.00": 4800, "40.10": 4010, "40.1": 4010, "40.05": 4005, "7.5": 750,
		"9999.99": 999999, "007.50": 750, "123456789": 12345678900,
	} {
		got, err := ParseCentiHours(s)
		if err != nil || got != want {
			t.Errorf("ParseCentiHours(%q) = %d, %v; want %d", s, got, err, want)
		}
	}
	for _, s := range []string{
		"", ".", ".5", "40.", "40.105", "-1", "+1", "1e2", "4 0", " 40", "40 ", "4.0.1", "40,10", "x", "1234567890", "40.1x",
	} {
		if got, err := ParseCentiHours(s); !errors.Is(err, ErrNotHours) || got != 0 {
			t.Errorf("ParseCentiHours(%q) = %d, %v; want ErrNotHours", s, got, err)
		}
	}
}
