package shiftplan

import (
	"math"
	"reflect"
	"testing"

	"github.com/atknatk/tappa/internal/domain/workweek"
)

// weekOf runs a test row's plan and labels through PlannedDays and Summarize over the week of 2026-09-14
// (Monday) -- the path the grid takes; a broken fixture is a broken test.
func weekOf(shifts []Planned, marks []Mark) PersonWeek {
	days, err := PlannedDays(shifts, marks, workweek.Range{From: day("2026-09-14"), Through: day("2026-09-20")})
	if err != nil {
		panic("test week: " + err.Error())
	}
	return Summarize(days)
}

// fullWeekAtHome is PA-01's plan: Monday to Friday 09:00-18:00 at branchA, 5 x 540 = 2700 minutes (45 h).
func fullWeekAtHome() []Planned {
	var p []Planned
	for _, d := range []string{"2026-09-14", "2026-09-15", "2026-09-16", "2026-09-17", "2026-09-18"} {
		p = append(p, planned(d, "09:00-18:00", branchA))
	}
	return p
}

// TestAllocate pins PA-01...PA-06 -- "contract hours go to the home unit first" (HR-REF §2.7, PAGES §D.8) --
// and the card's order rules around them. PA-04 and PA-05 are the source's (rule) cases: its rule, with the
// values it gives.
func TestAllocate(t *testing.T) {
	h48 := workweek.Contract{Weekly: 4800}
	tests := []struct {
		name    string
		c       workweek.Contract
		divisor int
		home    [16]byte
		week    PersonWeek
		want    Allocation
	}{
		{name: "PA-01 sick day, single unit", c: h48, divisor: workweek.DefaultLeaveDivisor, home: branchA,
			week: weekOf(fullWeekAtHome(), []Mark{{Day: day("2026-09-19"), Class: PaidLeave}}),
			want: Allocation{Contract: 2880, Leave: 480, Budget: 2400, Units: []UnitShare{
				{Unit: branchA, Planned: 2700, Fixed: 2400, Overtime: 300},
			}}},
		{name: "PA-02 annual instead of sick gives the same", c: h48, divisor: workweek.DefaultLeaveDivisor, home: branchA,
			week: weekOf(fullWeekAtHome(), []Mark{{Day: day("2026-09-19"), Class: PaidLeave, Annual: true}}),
			want: Allocation{Contract: 2880, Leave: 480, Budget: 2400, Units: []UnitShare{
				{Unit: branchA, Planned: 2700, Fixed: 2400, Overtime: 300},
			}}},
		{name: "PA-03 an annual count without a paid count", c: h48, divisor: workweek.DefaultLeaveDivisor, home: branchA,
			week: PersonWeek{Units: []UnitWeek{{Unit: branchA, PlannedMinutes: 2700}}, AnnualLeaveDays: 1, PaidLeaveDays: 0},
			want: Allocation{Contract: 2880, Leave: 0, Budget: 2880, Units: []UnitShare{
				{Unit: branchA, Planned: 2700, Fixed: 2700, Overtime: 0},
			}}},
		{name: "PA-04 two units (rule)", c: h48, divisor: workweek.DefaultLeaveDivisor, home: branchA,
			week: PersonWeek{Units: []UnitWeek{{Unit: branchB, PlannedMinutes: 1980}, {Unit: branchA, PlannedMinutes: 1080}}},
			want: Allocation{Contract: 2880, Leave: 0, Budget: 2880, Units: []UnitShare{
				{Unit: branchA, Planned: 1080, Fixed: 1080, Overtime: 0},
				{Unit: branchB, Planned: 1980, Fixed: 1800, Overtime: 180},
			}}},
		{name: "PA-05 two units and leave (rule)", c: h48, divisor: workweek.DefaultLeaveDivisor, home: branchA,
			// The source's "1 annual day at Branch B": in Tappa a label is the person's, and the budget reads
			// the paid days of all units either way.
			week: PersonWeek{Units: []UnitWeek{{Unit: branchB, PlannedMinutes: 1980}, {Unit: branchA, PlannedMinutes: 1080}},
				AnnualLeaveDays: 1, PaidLeaveDays: 1},
			want: Allocation{Contract: 2880, Leave: 480, Budget: 2400, Units: []UnitShare{
				{Unit: branchA, Planned: 1080, Fixed: 1080, Overtime: 0},
				{Unit: branchB, Planned: 1980, Fixed: 1320, Overtime: 660},
			}}},
		{name: "PA-06 no contract (rule)", c: workweek.Contract{}, divisor: workweek.DefaultLeaveDivisor, home: branchA,
			week: PersonWeek{Units: []UnitWeek{{Unit: branchA, PlannedMinutes: 2700}}},
			want: Allocation{Units: []UnitShare{{Unit: branchA, Planned: 2700, Fixed: 2700, Overtime: 0}}}},

		{name: "card: a home unit with no slice this week takes no part; the others go by key", c: h48,
			divisor: workweek.DefaultLeaveDivisor, home: branchC,
			week: PersonWeek{Units: []UnitWeek{{Unit: branchA, PlannedMinutes: 1080}, {Unit: branchB, PlannedMinutes: 1980}}},
			want: Allocation{Contract: 2880, Budget: 2880, Units: []UnitShare{
				{Unit: branchB, Planned: 1980, Fixed: 1980, Overtime: 0},
				{Unit: branchA, Planned: 1080, Fixed: 900, Overtime: 180},
			}}},
		{name: "card: a person with no unit (K-14) has no home; the units go by key", c: h48,
			divisor: workweek.DefaultLeaveDivisor, home: [16]byte{},
			week: PersonWeek{Units: []UnitWeek{
				{Unit: branchA, PlannedMinutes: 1080}, {Unit: branchC, PlannedMinutes: 600}, {Unit: branchB, PlannedMinutes: 1980},
			}},
			want: Allocation{Contract: 2880, Budget: 2880, Units: []UnitShare{
				{Unit: branchB, Planned: 1980, Fixed: 1980, Overtime: 0},
				{Unit: branchC, Planned: 600, Fixed: 600, Overtime: 0},
				{Unit: branchA, Planned: 1080, Fixed: 300, Overtime: 780},
			}}},
		{name: "card: home first, then the others by key", c: h48, divisor: workweek.DefaultLeaveDivisor, home: branchC,
			week: PersonWeek{Units: []UnitWeek{
				{Unit: branchA, PlannedMinutes: 1080}, {Unit: branchC, PlannedMinutes: 600}, {Unit: branchB, PlannedMinutes: 1980},
			}},
			want: Allocation{Contract: 2880, Budget: 2880, Units: []UnitShare{
				{Unit: branchC, Planned: 600, Fixed: 600, Overtime: 0},
				{Unit: branchB, Planned: 1980, Fixed: 1980, Overtime: 0},
				{Unit: branchA, Planned: 1080, Fixed: 300, Overtime: 780},
			}}},
		{name: "card: leave beyond the contract leaves no budget", c: workweek.Contract{Weekly: 4000},
			divisor: workweek.DefaultLeaveDivisor, home: branchA,
			week: PersonWeek{Units: []UnitWeek{{Unit: branchA, PlannedMinutes: 480}}, PaidLeaveDays: 7},
			want: Allocation{Contract: 2400, Leave: 2800, Budget: 0, Units: []UnitShare{
				{Unit: branchA, Planned: 480, Fixed: 0, Overtime: 480},
			}}},
		{name: "card: the divisor is a parameter", c: workweek.Contract{Weekly: 4000}, divisor: 5, home: branchA,
			week: PersonWeek{Units: []UnitWeek{{Unit: branchA, PlannedMinutes: 2400}}, PaidLeaveDays: 1},
			want: Allocation{Contract: 2400, Leave: 480, Budget: 1920, Units: []UnitShare{
				{Unit: branchA, Planned: 2400, Fixed: 1920, Overtime: 480},
			}}},
		{name: "card: a divisor below 1 is the default", c: h48, divisor: 0, home: branchA,
			week: PersonWeek{Units: []UnitWeek{{Unit: branchA, PlannedMinutes: 2700}}, PaidLeaveDays: 1},
			want: Allocation{Contract: 2880, Leave: 480, Budget: 2400, Units: []UnitShare{
				{Unit: branchA, Planned: 2700, Fixed: 2400, Overtime: 300},
			}}},
		{name: "card: without a contract the leave keeps its value and there is still no overtime", c: workweek.Contract{},
			divisor: workweek.DefaultLeaveDivisor, home: branchA,
			week: PersonWeek{Units: []UnitWeek{{Unit: branchA, PlannedMinutes: 2700}}, PaidLeaveDays: 1},
			want: Allocation{Leave: 480, Units: []UnitShare{{Unit: branchA, Planned: 2700, Fixed: 2700, Overtime: 0}}}},
		{name: "card: nothing planned", c: h48, divisor: workweek.DefaultLeaveDivisor, home: branchA,
			want: Allocation{Contract: 2880, Budget: 2880}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Allocate(tt.c, tt.divisor, tt.home, tt.week)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Allocate =\n %+v\nwant\n %+v", got, tt.want)
			}
			// Every unit's Fixed and Overtime add up to its Planned.
			for _, u := range got.Units {
				if u.Fixed+u.Overtime != u.Planned || u.Fixed < 0 || u.Overtime < 0 {
					t.Errorf("unit %x: fixed %d + overtime %d is not planned %d", u.Unit[0], u.Fixed, u.Overtime, u.Planned)
				}
			}
		})
	}
}

// TestAllocate_DoesNotReorderTheCallersWeek pins that the order is the answer's own: the caller's units keep
// their order.
func TestAllocate_DoesNotReorderTheCallersWeek(t *testing.T) {
	w := PersonWeek{Units: []UnitWeek{{Unit: branchA, PlannedMinutes: 60}, {Unit: branchB, PlannedMinutes: 60}}}
	got := Allocate(workweek.Contract{Weekly: 4800}, workweek.DefaultLeaveDivisor, [16]byte{}, w)
	if len(got.Units) != 2 || got.Units[0].Unit != branchB || got.Units[1].Unit != branchA {
		t.Fatalf("Allocate's order = %+v; want branchB then branchA (by key)", got.Units)
	}
	if w.Units[0].Unit != branchA || w.Units[1].Unit != branchB {
		t.Errorf("Allocate reordered the caller's units: %x, %x", w.Units[0].Unit[0], w.Units[1].Unit[0])
	}
}

// TestFormat pins the two printers of one number (PAGES §A.4 on screen, §A.9 in the PDF).
func TestFormat(t *testing.T) {
	tests := []struct {
		name    string
		minutes int64
		screen  string
		pdf     string
	}{
		{name: "PAGES A.4: a whole day", minutes: 480, screen: "8h 0m", pdf: "8 h 0 m"},
		{name: "PAGES A.4: hours and minutes", minutes: 1875, screen: "31h 15m", pdf: "31 h 15 m"},
		{name: "PAGES A.4: minutes alone", minutes: 5, screen: "0h 5m", pdf: "0 h 5 m"},
		{name: "PAGES A.4: zero is shown", minutes: 0, screen: "0h 0m", pdf: "0 h 0 m"},
		{name: "PAGES A.4: a grand total", minutes: 22500, screen: "375h 0m", pdf: "375 h 0 m"},
		{name: "PAGES A.9: a contract week in print", minutes: 2400, screen: "40h 0m", pdf: "40 h 0 m"},
		{name: "card: a negative amount carries its sign", minutes: -300, screen: "-5h 0m", pdf: "-5 h 0 m"},
		{name: "card: the most negative amount still has a magnitude", minutes: math.MinInt64,
			screen: "-153722867280912930h 8m", pdf: "-153722867280912930 h 8 m"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := FormatScreen(tt.minutes); got != tt.screen {
				t.Errorf("FormatScreen(%d) = %q; want %q", tt.minutes, got, tt.screen)
			}
			if got := FormatPDF(tt.minutes); got != tt.pdf {
				t.Errorf("FormatPDF(%d) = %q; want %q", tt.minutes, got, tt.pdf)
			}
		})
	}
}
