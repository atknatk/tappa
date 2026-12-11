package workweek

import (
	"slices"
	"testing"
	"time"
)

// TestMonth_PayrollWeeksAndReadWindow is PAGES §D.11 PW-01...PW-04: a week belongs to the month of its
// Thursday, and a month's read window is its weeks united with its calendar days.
func TestMonth_PayrollWeeksAndReadWindow(t *testing.T) {
	type month struct {
		month Month
		weeks []string
		// lastSunday is the last week's Sunday, "" where the document states none.
		lastSunday    string
		from, through string
	}
	tests := []struct {
		name   string
		months []month
	}{
		{"PW-01 month starting mid-week (1 July 2026 is a Wednesday)", []month{{
			Month{2026, time.July},
			[]string{"2026-06-29", "2026-07-06", "2026-07-13", "2026-07-20", "2026-07-27"},
			"2026-08-02", "2026-06-29", "2026-08-02",
		}}},
		{"PW-02 month starting on a Monday (29-30 June are still June days)", []month{{
			Month{2026, time.June},
			[]string{"2026-06-01", "2026-06-08", "2026-06-15", "2026-06-22"},
			"2026-06-28", "2026-06-01", "2026-06-30",
		}}},
		{"PW-03 month starting on a Friday (Thursday 30 April is April's)", []month{{
			Month{2026, time.May},
			[]string{"2026-05-04", "2026-05-11", "2026-05-18", "2026-05-25"},
			"", "2026-05-01", "2026-05-31",
		}}},
		{"PW-04 year handover: no gap and no shared week", []month{
			{
				Month{2026, time.December},
				[]string{"2026-11-30", "2026-12-07", "2026-12-14", "2026-12-21", "2026-12-28"},
				"2027-01-03", "2026-11-30", "2027-01-03",
			},
			{
				Month{2027, time.January},
				[]string{"2027-01-04", "2027-01-11", "2027-01-18", "2027-01-25"},
				"", "2027-01-01", "2027-01-31",
			},
		}},
		// Not a document case: HR-REF §4.4.1's example. 1 November (a Sunday) is October's; 30 November (a
		// Monday) is December's.
		{"November 2026 (HR-REF §4.4.1)", []month{{
			Month{2026, time.November},
			[]string{"2026-11-02", "2026-11-09", "2026-11-16", "2026-11-23"},
			"2026-11-29", "2026-11-01", "2026-11-30",
		}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			for i, m := range tc.months {
				ws := m.month.Weeks()
				var got []string
				for _, w := range ws {
					got = append(got, w.Monday().String())
					if w.OwningMonth() != m.month {
						t.Errorf("%s: the week of %s is owned by %s", m.month, w, w.OwningMonth())
					}
				}
				if !slices.Equal(got, m.weeks) {
					t.Errorf("%s: weeks %v, want %v", m.month, got, m.weeks)
				}
				if m.lastSunday != "" && ws[len(ws)-1].Sunday().String() != m.lastSunday {
					t.Errorf("%s: last Sunday %s, want %s", m.month, ws[len(ws)-1].Sunday(), m.lastSunday)
				}
				if r := m.month.ReadWindow(); r.From.String() != m.from || r.Through.String() != m.through {
					t.Errorf("%s: read window %s -> %s, want %s -> %s", m.month, r.From, r.Through, m.from, m.through)
				}
				if i > 0 {
					prev := tc.months[i-1].month.Weeks()
					if prev[len(prev)-1].Next() != ws[0] {
						t.Errorf("%s's last week %s is not followed by %s's first %s", tc.months[i-1].month,
							prev[len(prev)-1], m.month, ws[0])
					}
				}
			}
		})
	}
}

// TestMonth_EveryMonthTilesTheWeeks sweeps a century: every month owns four or five consecutive weeks whose
// Thursdays are its days, consecutive months' weeks neither overlap nor leave a gap (year ends included), and
// the read window holds the calendar month and every owned week.
func TestMonth_EveryMonthTilesTheWeeks(t *testing.T) {
	m := Month{2000, time.January}
	prevLast := WeekOf(day("1999-12-30")) // December 1999's last week: its Thursday is the 30th
	for i := 0; i < 1212; i++ {
		ws := m.Weeks()
		if len(ws) != 4 && len(ws) != 5 {
			t.Fatalf("%s owns %d weeks", m, len(ws))
		}
		if ws[0] != prevLast.Next() {
			t.Fatalf("%s's first week %s does not follow the previous month's last %s", m, ws[0], prevLast)
		}
		r := m.ReadWindow()
		for j, w := range ws {
			if j > 0 && ws[j-1].Next() != w {
				t.Fatalf("%s's weeks are not consecutive at %s", m, w)
			}
			if MonthOf(w.Monday().AddDays(3)) != m || !r.Contains(w.Monday()) || !r.Contains(w.Sunday()) {
				t.Fatalf("%s owns %s, whose Thursday is not its or which its window misses", m, w)
			}
		}
		if !r.Contains(m.First()) || !r.Contains(m.Last()) || r.Days() > 37 {
			t.Fatalf("%s's read window %v misses its days or is too wide", m, r)
		}
		if m.Next().Prev() != m || m.Last().AddDays(1) != m.Next().First() {
			t.Fatalf("%s: next and previous do not invert", m)
		}
		prevLast = ws[len(ws)-1]
		m = m.Next()
	}
	if m != (Month{2101, time.January}) {
		t.Fatalf("1212 steps from January 2000 reached %s", m)
	}
}

func TestMonth_CalendarAndRollover(t *testing.T) {
	tests := []struct {
		name               string
		m                  Month
		first, last, label string
		next, prev         Month
	}{
		{"December rolls into January", Month{2026, time.December}, "2026-12-01", "2026-12-31", "2026-12", Month{2027, time.January}, Month{2026, time.November}},
		{"January rolls back into December", Month{2027, time.January}, "2027-01-01", "2027-01-31", "2027-01", Month{2027, time.February}, Month{2026, time.December}},
		{"a leap February", Month{2028, time.February}, "2028-02-01", "2028-02-29", "2028-02", Month{2028, time.March}, Month{2028, time.January}},
		{"a common February", Month{2026, time.February}, "2026-02-01", "2026-02-28", "2026-02", Month{2026, time.March}, Month{2026, time.January}},
		{"month 13 is the next year's January", Month{2026, 13}, "2027-01-01", "2027-01-31", "2027-01", Month{2027, time.February}, Month{2026, time.December}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if tc.m.First().String() != tc.first || tc.m.Last().String() != tc.last || tc.m.String() != tc.label {
				t.Errorf("%v: %s .. %s (%s)", tc.m, tc.m.First(), tc.m.Last(), tc.m)
			}
			if tc.m.Next() != tc.next || tc.m.Prev() != tc.prev {
				t.Errorf("%v: next %v, prev %v", tc.m, tc.m.Next(), tc.m.Prev())
			}
			if r := tc.m.Range(); r.From != tc.m.First() || r.Through != tc.m.Last() {
				t.Errorf("%v: range %v", tc.m, r)
			}
		})
	}
	// The calendar month of a day and the month that owns its week differ at a month's edges.
	if MonthOf(day("2026-05-01")) != (Month{2026, time.May}) || WeekOf(day("2026-05-01")).OwningMonth() != (Month{2026, time.April}) {
		t.Error("1 May 2026 is a May day in April's last week (PW-03)")
	}
	if MonthOf(day("2026-06-30")) != (Month{2026, time.June}) || WeekOf(day("2026-06-30")).OwningMonth() != (Month{2026, time.July}) {
		t.Error("30 June 2026 is a June day in July's first week (PW-01, PW-02)")
	}
}
