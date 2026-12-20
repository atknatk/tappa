package shiftplan

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/atknatk/tappa/internal/domain/workweek"
)

// pdWindow is PAGES §D.8's projection window: "after 09-15, up to and including 09-30". Range holds both ends,
// so the window is 09-16 .. 09-30 (the card's acceptance): the expected sets are the source's.
var pdWindow = workweek.Range{From: day("2026-09-16"), Through: day("2026-09-30")}

// TestPlannedDays pins PD-01...PD-05: a person's plan laid onto days, every slice whole on the day it starts,
// each minute at its own unit, the two label classes, and the window; and the grid figures (Summarize) of the
// same days.
func TestPlannedDays(t *testing.T) {
	type part struct {
		label  string
		shifts []Planned
		marks  []Mark
		window workweek.Range
		want   []Day
		week   PersonWeek
		err    error
	}
	paid := func(date string, annual bool) Mark { return Mark{Day: day(date), Class: PaidLeave, Annual: annual} }
	rest := func(date string) Mark { return Mark{Day: day(date), Class: RestOrUnpaid} }

	tests := []struct {
		name  string
		parts []part
	}{
		{name: "PD-01 worked shift", parts: []part{{
			shifts: []Planned{planned("2026-09-16", "10:00-18:00", branchA)},
			window: pdWindow,
			want:   []Day{{Date: day("2026-09-16"), Minutes: 480, Units: []UnitMinutes{{Unit: branchA, Minutes: 480, Shifts: 1}}}},
			week:   PersonWeek{Units: []UnitWeek{{Unit: branchA, PlannedMinutes: 480, PlannedDays: 1, Shifts: 1}}},
		}}},
		{name: "PD-02 overnight and split", parts: []part{
			{
				label:  "(a) an overnight slice is all on the day it starts",
				shifts: []Planned{planned("2026-09-16", "18:00-02:00", branchA)},
				window: pdWindow,
				want:   []Day{{Date: day("2026-09-16"), Minutes: 480, Units: []UnitMinutes{{Unit: branchA, Minutes: 480, Shifts: 1}}}},
				week:   PersonWeek{Units: []UnitWeek{{Unit: branchA, PlannedMinutes: 480, PlannedDays: 1, Shifts: 1}}},
			},
			{
				label: "(b) slices of the same date merge into one day, each at its unit",
				shifts: []Planned{
					planned("2026-09-16", "10:00-14:00", branchA), planned("2026-09-16", "18:00-21:00", branchB),
				},
				window: pdWindow,
				// By key in uuid byte order: branchB's key sorts first.
				want: []Day{{Date: day("2026-09-16"), Minutes: 420, Units: []UnitMinutes{
					{Unit: branchB, Minutes: 180, Shifts: 1}, {Unit: branchA, Minutes: 240, Shifts: 1},
				}}},
				week: PersonWeek{Units: []UnitWeek{
					{Unit: branchB, PlannedMinutes: 180, PlannedDays: 1, Shifts: 1},
					{Unit: branchA, PlannedMinutes: 240, PlannedDays: 1, Shifts: 1},
				}},
			},
		}},
		{name: "PD-03 a slice's unit is its own (adapted)", parts: []part{
			{
				// The person's home unit is branchA; PlannedDays takes no home at all, so the cover slice at
				// branchB stays at branchB.
				label:  "the slice's own unit, never the home unit",
				shifts: []Planned{planned("2026-09-16", "10:00-18:00", branchB)},
				window: pdWindow,
				want:   []Day{{Date: day("2026-09-16"), Minutes: 480, Units: []UnitMinutes{{Unit: branchB, Minutes: 480, Shifts: 1}}}},
				week:   PersonWeek{Units: []UnitWeek{{Unit: branchB, PlannedMinutes: 480, PlannedDays: 1, Shifts: 1}}},
			},
			{
				label:  "a zero unit key is refused, not moved to a home unit",
				shifts: []Planned{planned("2026-09-16", "10:00-18:00", branchA), planned("2026-09-17", "10:00-18:00", [16]byte{})},
				window: pdWindow,
				err:    ErrNoUnit,
			},
		}},
		{name: "PD-04 paid leave marker", parts: []part{{
			// Annual, Sick and Maternity on the same date: one paid leave day.
			marks:  []Mark{paid("2026-09-17", true), paid("2026-09-17", false), paid("2026-09-17", false)},
			window: pdWindow,
			want:   []Day{{Date: day("2026-09-17"), PaidLeave: true, AnnualLeave: true}},
			week:   PersonWeek{AnnualLeaveDays: 1, PaidLeaveDays: 1},
		}}},
		{name: "PD-05 rest or unpaid marker and the window", parts: []part{{
			// Weekly Off, Day Off and Unpaid, each on 09-15, 09-17 and 10-01: only 09-17 is in the window.
			marks: []Mark{
				rest("2026-09-15"), rest("2026-09-15"), rest("2026-09-15"),
				rest("2026-09-17"), rest("2026-09-17"), rest("2026-09-17"),
				rest("2026-10-01"), rest("2026-10-01"), rest("2026-10-01"),
			},
			window: pdWindow,
			want:   []Day{{Date: day("2026-09-17"), Off: true}},
			week:   PersonWeek{},
		}}},
		{name: "card: a 0-minute slice is a slice but not a planned day", parts: []part{{
			shifts: []Planned{planned("2026-09-16", "09:15-09:15", branchA)},
			window: pdWindow,
			want:   []Day{{Date: day("2026-09-16"), Units: []UnitMinutes{{Unit: branchA, Shifts: 1}}}},
			week:   PersonWeek{Units: []UnitWeek{{Unit: branchA, Shifts: 1}}},
		}}},
		{name: "card: days in date order, a unit's days counted per date", parts: []part{{
			shifts: []Planned{
				planned("2026-09-18", "09:00-12:00", branchA), planned("2026-09-16", "09:00-12:00", branchA),
				planned("2026-09-16", "13:00-17:00", branchA), planned("2026-09-15", "09:00-17:00", branchA),
			},
			marks:  []Mark{paid("2026-09-17", false), rest("2026-09-18")},
			window: pdWindow,
			want: []Day{
				{Date: day("2026-09-16"), Minutes: 420, Units: []UnitMinutes{{Unit: branchA, Minutes: 420, Shifts: 2}}},
				{Date: day("2026-09-17"), PaidLeave: true},
				// A day with a slice and a label keeps both.
				{Date: day("2026-09-18"), Minutes: 180, Units: []UnitMinutes{{Unit: branchA, Minutes: 180, Shifts: 1}}, Off: true},
			},
			week: PersonWeek{Units: []UnitWeek{{Unit: branchA, PlannedMinutes: 600, PlannedDays: 2, Shifts: 3}}, PaidLeaveDays: 1},
		}}},
		{name: "card: broken inputs are refused, inside the window or not", parts: []part{
			{label: "a slice on no real day", shifts: []Planned{{Day: workweek.Date{Year: 2026, Month: time.February, Day: 30},
				Shift: slice("09:00-17:00"), Unit: branchA}}, window: pdWindow, err: ErrNotAShift},
			{label: "a slice on the zero day", shifts: []Planned{{Shift: slice("09:00-17:00"), Unit: branchA}},
				window: pdWindow, err: ErrNotAShift},
			{label: "a slice ending at 24:00", shifts: []Planned{{Day: day("2026-09-16"), Shift: Shift{Start: 540, End: 1440},
				Unit: branchA}}, window: pdWindow, err: ErrNotAShift},
			{label: "a label of no class", marks: []Mark{{Day: day("2026-09-17")}}, window: pdWindow, err: ErrNotAMark},
			{label: "a label of an unknown class", marks: []Mark{{Day: day("2026-09-17"), Class: RestOrUnpaid + 1}},
				window: pdWindow, err: ErrNotAMark},
			{label: "an annual label that is not paid (annual leave is always paid)", marks: []Mark{
				paid("2026-09-17", true), {Day: day("2026-09-18"), Class: RestOrUnpaid, Annual: true}},
				window: pdWindow, err: ErrNotAMark},
			{label: "a label on no real day", marks: []Mark{{Day: workweek.Date{Year: 2026, Month: time.September, Day: 31},
				Class: PaidLeave}}, window: pdWindow, err: ErrNotAMark},
		}},
		{name: "card: nothing in the window", parts: []part{{
			shifts: []Planned{planned("2026-09-15", "09:00-17:00", branchA)},
			marks:  []Mark{rest("2026-10-01")},
			window: pdWindow,
		}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, p := range tt.parts {
				got, err := PlannedDays(p.shifts, p.marks, p.window)
				if p.err != nil {
					if !errors.Is(err, p.err) || got != nil {
						t.Errorf("%s: PlannedDays = %v, %v; want nil, %v", p.label, got, err, p.err)
					}
					continue
				}
				if err != nil {
					t.Fatalf("%s: PlannedDays: %v", p.label, err)
				}
				if !reflect.DeepEqual(got, p.want) {
					t.Errorf("%s: PlannedDays =\n %+v\nwant\n %+v", p.label, got, p.want)
				}
				if w := Summarize(got); !reflect.DeepEqual(w, p.week) {
					t.Errorf("%s: Summarize =\n %+v\nwant\n %+v", p.label, w, p.week)
				}
			}
		})
	}
}

// TestSummarize_CountsDifferentDates pins "the number of different dates" of the leave counts and of a unit's
// planned days when a caller hands the same date in twice.
func TestSummarize_CountsDifferentDates(t *testing.T) {
	d := Day{Date: day("2026-09-17"), PaidLeave: true, AnnualLeave: true, Units: []UnitMinutes{{Unit: branchA, Minutes: 60, Shifts: 1}}}
	w := Summarize([]Day{d, d})
	if w.PaidLeaveDays != 1 || w.AnnualLeaveDays != 1 || len(w.Units) != 1 || w.Units[0].PlannedDays != 1 {
		t.Errorf("Summarize of one date twice = %+v; want one paid, one annual and one planned day", w)
	}
}

// TestPersonWeek_Of pins the grid row of a unit: its figures, or zeroes for a person the unit did not plan.
func TestPersonWeek_Of(t *testing.T) {
	w := PersonWeek{Units: []UnitWeek{{Unit: branchB, PlannedMinutes: 180, PlannedDays: 1, Shifts: 1}}}
	if got := w.Of(branchB); got != w.Units[0] {
		t.Errorf("Of(branchB) = %+v; want %+v", got, w.Units[0])
	}
	if got := w.Of(branchA); got != (UnitWeek{Unit: branchA}) {
		t.Errorf("Of(branchA) = %+v; want a row of zeroes", got)
	}
}

// TestFooterOf pins the grid footer (PAGES §A.4): N people, M worked slices, the total and the average per
// person -- everyone drawn counted, nothing planned included, rounded to the minute half up.
func TestFooterOf(t *testing.T) {
	tests := []struct {
		name string
		rows []UnitWeek
		want Footer
	}{
		{name: "PAGES A.4: the average counts a person with nothing planned", rows: []UnitWeek{
			{Unit: branchA, PlannedMinutes: 2700, PlannedDays: 5, Shifts: 5},
			{Unit: branchA},
			{Unit: branchA, PlannedMinutes: 1800, PlannedDays: 4, Shifts: 6},
		}, want: Footer{Employees: 3, Shifts: 11, PlannedMinutes: 4500, AveragePerEmployee: 1500}},
		{name: "card: a half minute rounds up", rows: []UnitWeek{{PlannedMinutes: 3}, {}},
			want: Footer{Employees: 2, PlannedMinutes: 3, AveragePerEmployee: 2}},
		{name: "card: half a minute alone rounds up", rows: []UnitWeek{{PlannedMinutes: 1}, {}},
			want: Footer{Employees: 2, PlannedMinutes: 1, AveragePerEmployee: 1}},
		{name: "card: less than half a minute rounds down", rows: []UnitWeek{{PlannedMinutes: 5}, {}, {}, {}},
			want: Footer{Employees: 4, PlannedMinutes: 5, AveragePerEmployee: 1}},
		{name: "card: a third rounds down", rows: []UnitWeek{{PlannedMinutes: 1}, {}, {}},
			want: Footer{Employees: 3, PlannedMinutes: 1, AveragePerEmployee: 0}},
		{name: "card: no employee", want: Footer{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := FooterOf(tt.rows); got != tt.want {
				t.Errorf("FooterOf = %+v; want %+v", got, tt.want)
			}
		})
	}
}
