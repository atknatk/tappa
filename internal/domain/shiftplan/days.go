package shiftplan

import (
	"bytes"
	"errors"
	"slices"

	"github.com/atknatk/tappa/internal/domain/workweek"
)

// MarkClass is what a day's leave label means to the plan. It is one of TWO classes: which leave type is
// which class is the leave type's own field (M17-20), not this package's.
type MarkClass uint8

const (
	// PaidLeave is a paid leave day (annual, sick, maternity ...): not worked, and it lowers the week's contract
	// budget by one leave day (PD-04, PA-01).
	PaidLeave MarkClass = iota + 1
	// RestOrUnpaid is a rest or unpaid day (weekly off, day off, unpaid): planned but not worked; it does not
	// touch the budget (PD-05).
	RestOrUnpaid
)

// Mark is one leave label of one of the person's days.
//
// IT CARRIES NO UNIT, ON PURPOSE: in Tappa a day's label is the leave record's, the person's (00142's "Liste
// düzeltmesi 1": planned_shifts has no off type and no second store of the same fact). So the leave counts
// are the person's week's, never a unit's.
type Mark struct {
	Day   workweek.Date
	Class MarkClass
	// Annual reports that the label is the annual leave type -- what the grid's annualLeaveDays counts. In
	// Tappa's one model annual leave is always PaidLeave (Ç4), so an Annual RestOrUnpaid label is refused
	// (ErrNotAMark). PA-03's annual count without a paid count is a pure PersonWeek input to Allocate; it
	// does not arise from labels.
	Annual bool
}

// The refusals of PlannedDays. They name no value.
var (
	ErrNotAShift = errors.New("shiftplan: a planned slice needs a real day and two times of day")
	ErrNoUnit    = errors.New("shiftplan: a planned slice needs its own unit")
	ErrNotAMark  = errors.New("shiftplan: a leave label needs a real day and a known class")
)

// UnitMinutes is one unit's share of one day.
type UnitMinutes struct {
	Unit    [16]byte
	Minutes int64
	// Shifts is how many slices the unit planned on the day (a slice of 0 minutes is still one).
	Shifts int
}

// Day is one planned day of a person.
type Day struct {
	Date workweek.Date
	// Minutes is every unit's worked minutes on the day together.
	Minutes int64
	// Units is the day's minutes per unit, by key in uuid byte order; nil on a day with no slice.
	Units []UnitMinutes
	// PaidLeave reports a PaidLeave label on the day: a paid leave day, not an off day (PD-04).
	PaidLeave bool
	// AnnualLeave reports an annual leave label on the day.
	AnnualLeave bool
	// Off reports a RestOrUnpaid label on the day: planned but not worked (PD-05).
	Off bool
}

// PlannedDays lays a person's plan onto days (PAGES §D.8): every day of window -- both ends inside -- that
// holds a slice or a label, in date order. A slice is counted whole on its own Day, the day it starts on: an
// 18:00-02:00 slice is 480 minutes of that day (PD-02 (a)); slices of the same day merge into one day, each
// minute kept with its own unit (PD-02 (b)). A slice and a label outside window are dropped (PD-05).
//
// A SLICE'S UNIT IS ITS OWN, AND ONLY ITS OWN (PD-03): no home unit is read here at all, so a cover slice is
// never moved to the person's home unit, and a slice with a zero unit key is refused (ErrNoUnit) rather than
// falling to one. Every input is checked, inside window or not: a slice whose day is not a real date or whose
// times are not times of day is ErrNotAShift, a label with a broken day or class -- or an annual label that is
// not PaidLeave (Ç4) -- is ErrNotAMark.
//
// A day that holds both a slice and a label keeps both, and this does not guess which one wins. The two can
// stand in one cell: a label confirmed as real leave keeps the slices beside it (the panel ends only a planned
// label), and the connected system's /v1 write puts its slices beside a rest label (M17-44b N1).
func PlannedDays(shifts []Planned, marks []Mark, window workweek.Range) ([]Day, error) {
	byDate := make(map[workweek.Date]*Day)
	at := func(d workweek.Date) *Day {
		if day, ok := byDate[d]; ok {
			return day
		}
		day := &Day{Date: d}
		byDate[d] = day
		return day
	}
	for _, s := range shifts {
		switch {
		case !s.Day.Valid() || !s.Shift.Valid():
			return nil, ErrNotAShift
		case s.Unit == [16]byte{}:
			return nil, ErrNoUnit
		}
		if !window.Contains(s.Day) {
			continue
		}
		// A valid Date is its own canonical form, so it is the day's key as it is.
		day := at(s.Day)
		m := s.Shift.Minutes()
		day.Minutes += m
		i := slices.IndexFunc(day.Units, func(u UnitMinutes) bool { return u.Unit == s.Unit })
		if i < 0 {
			day.Units = append(day.Units, UnitMinutes{Unit: s.Unit})
			i = len(day.Units) - 1
		}
		day.Units[i].Minutes += m
		day.Units[i].Shifts++
	}
	for _, mk := range marks {
		if !mk.Day.Valid() || (mk.Class != PaidLeave && mk.Class != RestOrUnpaid) || (mk.Annual && mk.Class != PaidLeave) {
			return nil, ErrNotAMark
		}
		if !window.Contains(mk.Day) {
			continue
		}
		day := at(mk.Day)
		if mk.Class == PaidLeave {
			day.PaidLeave = true
		} else {
			day.Off = true
		}
		if mk.Annual {
			day.AnnualLeave = true
		}
	}
	var days []Day
	for _, day := range byDate {
		slices.SortFunc(day.Units, byKey)
		days = append(days, *day)
	}
	slices.SortFunc(days, func(a, b Day) int { return a.Date.Compare(b.Date) })
	return days, nil
}

func byKey(a, b UnitMinutes) int { return bytes.Compare(a.Unit[:], b.Unit[:]) }

// UnitWeek is one unit's figures for one person over the days summarised (a week, on the grid): one row of
// the unit's Shifts grid (HR-REF §2.7).
type UnitWeek struct {
	Unit [16]byte
	// PlannedMinutes is the sum of the unit's slices (a label is 0): the row's "Planned Hours".
	PlannedMinutes int64
	// PlannedDays is how many dates the unit planned more than 0 minutes on.
	PlannedDays int
	// Shifts is how many worked slices the unit planned (a label is not a slice).
	Shifts int
}

// PersonWeek is a person's figures over the days summarised: every unit that planned a slice, and the
// person's leave counts.
type PersonWeek struct {
	// Units is one entry per unit with a slice, by key in uuid byte order.
	Units []UnitWeek
	// AnnualLeaveDays is how many different dates carry an annual leave label.
	AnnualLeaveDays int
	// PaidLeaveDays is how many different dates carry a PaidLeave label: the count the budget reads
	// (Allocate), across all units because a label belongs to the person.
	PaidLeaveDays int
}

// Summarize adds days up into the grid's figures (HR-REF §2.7): per unit plannedMinutes, plannedDays and the
// slice count; per person annualLeaveDays and paidLeaveDays. Every count of days counts different dates, so
// a day given twice is one day.
func Summarize(days []Day) PersonWeek {
	type acc struct {
		week  UnitWeek
		dates map[workweek.Date]bool
	}
	units := make(map[[16]byte]*acc)
	annual := make(map[workweek.Date]bool)
	paid := make(map[workweek.Date]bool)
	for _, d := range days {
		if d.AnnualLeave {
			annual[d.Date] = true
		}
		if d.PaidLeave {
			paid[d.Date] = true
		}
		for _, u := range d.Units {
			a, ok := units[u.Unit]
			if !ok {
				a = &acc{week: UnitWeek{Unit: u.Unit}, dates: make(map[workweek.Date]bool)}
				units[u.Unit] = a
			}
			a.week.PlannedMinutes += u.Minutes
			a.week.Shifts += u.Shifts
			if u.Minutes > 0 {
				a.dates[d.Date] = true
			}
		}
	}
	w := PersonWeek{AnnualLeaveDays: len(annual), PaidLeaveDays: len(paid)}
	for _, a := range units {
		a.week.PlannedDays = len(a.dates)
		w.Units = append(w.Units, a.week)
	}
	slices.SortFunc(w.Units, func(a, b UnitWeek) int { return bytes.Compare(a.Unit[:], b.Unit[:]) })
	return w
}

// Of is unit's row of the week: its figures, or a row of zeroes when the unit planned nothing for the person
// (the grid still draws that person -- PAGES §A.4).
func (w PersonWeek) Of(unit [16]byte) UnitWeek {
	for _, u := range w.Units {
		if u.Unit == unit {
			return u
		}
	}
	return UnitWeek{Unit: unit}
}

// Footer is the unit grid's footer row (PAGES §A.4): "N employees · M shifts", the planned total and the
// average per employee.
type Footer struct {
	Employees int
	Shifts    int
	// PlannedMinutes is the grid's planned total (shown even when 0).
	PlannedMinutes int64
	// AveragePerEmployee is PlannedMinutes / Employees, rounded to the minute half up; 0 with no employee.
	AveragePerEmployee int64
}

// FooterOf adds up the unit grid's rows, one per person drawn -- a person with nothing planned in the unit
// included (an Of row of zeroes): the average counts them. The caller hands in live rows only; a person
// removed from the grid is not a row (the card's trap).
func FooterOf(rows []UnitWeek) Footer {
	f := Footer{Employees: len(rows)}
	for _, r := range rows {
		f.Shifts += r.Shifts
		f.PlannedMinutes += r.PlannedMinutes
	}
	if n := int64(f.Employees); n > 0 {
		// Half up for a non-negative total: (2t + n) / 2n. A total is never negative (a slice is 0..1439).
		f.AveragePerEmployee = (2*f.PlannedMinutes + n) / (2 * n)
	}
	return f
}
