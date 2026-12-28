package workweek

import (
	"slices"
	"testing"
	"time"
)

// TestEmployment_WeeksOfAMonth is PAGES §D.11 PW-05 (each scenario of the case is a part of its row): the
// month's weeks, the minutes worked in each, and per week whether the person is employed and whether an open
// deficit counts. The other rows are HR-REF §4.4.2's window at its edges.
func TestEmployment_WeeksOfAMonth(t *testing.T) {
	type scenario struct {
		employment    Employment
		wantEmployed  []bool
		wantCounts    []bool
		wantWorkedSum []int64
	}
	tests := []struct {
		name      string
		month     Month
		wantWeeks []string
		worked    map[string]int64
		scenarios []scenario
	}{
		{
			name:      "PW-05 weeks per employee",
			month:     Month{2026, time.September},
			wantWeeks: []string{"2026-08-31", "2026-09-07", "2026-09-14", "2026-09-21"},
			worked:    map[string]int64{"2026-09-01": 480, "2026-09-08": 300},
			scenarios: []scenario{
				{ // hire date 09-09: week 1 not employed (not scored); week 2 countsDeficit = false
					employment:    Employment{Hire: day("2026-09-09")},
					wantWorkedSum: []int64{480, 300, 0, 0},
					wantEmployed:  []bool{false, true, true, true},
					wantCounts:    []bool{false, false, true, true},
				},
				{ // no hire date: every week employed and countsDeficit = true
					employment:    Employment{},
					wantWorkedSum: []int64{480, 300, 0, 0},
					wantEmployed:  []bool{true, true, true, true},
					wantCounts:    []bool{true, true, true, true},
				},
			},
		},
		{
			name:      "a mid-week termination: that week partial, the next not scored",
			month:     Month{2026, time.September},
			wantWeeks: []string{"2026-08-31", "2026-09-07", "2026-09-14", "2026-09-21"},
			scenarios: []scenario{
				{
					employment:   Employment{Hire: day("2026-01-05"), Termination: day("2026-09-16")},
					wantEmployed: []bool{true, true, true, false},
					wantCounts:   []bool{true, true, false, false},
				},
			},
		},
		{
			name:      "a hire on a Monday and a termination on a Sunday leave whole weeks",
			month:     Month{2026, time.September},
			wantWeeks: []string{"2026-08-31", "2026-09-07", "2026-09-14", "2026-09-21"},
			scenarios: []scenario{
				{
					employment:   Employment{Hire: day("2026-09-07"), Termination: day("2026-09-20")},
					wantEmployed: []bool{false, true, true, false},
					wantCounts:   []bool{false, true, true, false},
				},
				{ // the last day employed is the Monday: employed that week, partial
					employment:   Employment{Termination: day("2026-09-21")},
					wantEmployed: []bool{true, true, true, true},
					wantCounts:   []bool{true, true, true, false},
				},
			},
		},
		{
			name:      "a reversed window holds no day",
			month:     Month{2026, time.September},
			wantWeeks: []string{"2026-08-31", "2026-09-07", "2026-09-14", "2026-09-21"},
			scenarios: []scenario{
				{
					employment:   Employment{Hire: day("2026-09-10"), Termination: day("2026-09-09")},
					wantEmployed: []bool{false, false, false, false},
					wantCounts:   []bool{false, false, false, false},
				},
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			weeks := tc.month.Weeks()
			var mondays []string
			for _, w := range weeks {
				mondays = append(mondays, w.String())
			}
			if !slices.Equal(mondays, tc.wantWeeks) {
				t.Fatalf("weeks %v, want %v", mondays, tc.wantWeeks)
			}
			perDay := map[Date]int64{}
			for d, m := range tc.worked {
				perDay[day(d)] = m
			}
			for i, s := range tc.scenarios {
				if s.wantWorkedSum != nil {
					if got := SumByWeek(weeks, perDay); !slices.Equal(got, s.wantWorkedSum) {
						t.Errorf("scenario %d: worked per week %v, want %v", i, got, s.wantWorkedSum)
					}
				}
				var employed, counts []bool
				for _, w := range weeks {
					employed = append(employed, s.employment.Employed(w))
					counts = append(counts, s.employment.CountsDeficit(w))
				}
				if !slices.Equal(employed, s.wantEmployed) || !slices.Equal(counts, s.wantCounts) {
					t.Errorf("scenario %d (%+v): employed %v counts deficit %v, want %v and %v", i, s.employment,
						employed, counts, s.wantEmployed, s.wantCounts)
				}
			}
		})
	}
}

func TestSumByWeek_CountsOnlyListedWeeksOnce(t *testing.T) {
	a, b := WeekOf(day("2026-09-07")), WeekOf(day("2026-09-14"))
	perDay := map[Date]int64{
		day("2026-09-07"): 60, day("2026-09-13"): 30, // a's Monday and Sunday
		day("2026-09-14"): 15,                          // b's Monday
		day("2026-09-06"): 999, day("2026-09-21"): 999, // in neither
	}
	if got := SumByWeek([]Week{a, b, a}, perDay); !slices.Equal(got, []int64{90, 15, 0}) {
		t.Errorf("SumByWeek = %v, want [90 15 0]", got)
	}
	if got := SumByWeek(nil, perDay); len(got) != 0 {
		t.Errorf("no weeks summed into %v", got)
	}
}

// TestEmployment_InPayroll is HR-REF §1.2.3's payroll inclusion predicate over September 2026.
func TestEmployment_InPayroll(t *testing.T) {
	september := Month{2026, time.September}.Range()
	tests := []struct {
		name       string
		employment Employment
		active     bool
		want       bool
	}{
		{"active, no dates", Employment{}, true, true},
		{"active, hired on the last day", Employment{Hire: day("2026-09-30")}, true, true},
		{"active, hired after the period", Employment{Hire: day("2026-10-01")}, true, false},
		{"archived mid-month: a leaver stays in that month", Employment{Hire: day("2025-03-01"), Termination: day("2026-09-15")}, false, true},
		{"archived on the first day", Employment{Termination: day("2026-09-01")}, false, true},
		{"archived before the period", Employment{Termination: day("2026-08-31")}, false, false},
		{"archived with no termination date recorded", Employment{}, false, false},
		{"archived, hired and left after the period", Employment{Hire: day("2026-10-05"), Termination: day("2026-10-10")}, false, false},
		{"active wins over an earlier termination date (the predicate as written)", Employment{Termination: day("2026-08-01")}, true, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.employment.InPayroll(september, tc.active); got != tc.want {
				t.Errorf("InPayroll = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestLeaveDays_ClipsAndCountsADayOnce is PAGES §D.11 PW-07: leave requests opened onto a window, clipped,
// a day covered twice counted once. The document's window for July 2026 is the CALENDAR month (31 days);
// the last row measures the same request over July's read window.
func TestLeaveDays_ClipsAndCountsADayOnce(t *testing.T) {
	july := Month{2026, time.July}
	type part struct {
		window   Range
		requests [][2]string
		// want is the days, or wantSpan a run of them when the case states a count and its ends.
		want     []string
		wantSpan Range
	}
	tests := []struct {
		name  string
		parts []part
	}{
		{"PW-07 expanding leave days into the window", []part{
			{ // (a) one request 06-28 -> 08-03: 31 days, 07-01...07-31
				window:   july.Range(),
				requests: [][2]string{{"2026-06-28", "2026-08-03"}},
				wantSpan: Range{From: day("2026-07-01"), Through: day("2026-07-31")},
			},
			{ // (b) 07-06->07-07, 07-07->07-08, 07-20->07-20
				window:   july.Range(),
				requests: [][2]string{{"2026-07-06", "2026-07-07"}, {"2026-07-07", "2026-07-08"}, {"2026-07-20", "2026-07-20"}},
				want:     []string{"2026-07-06", "2026-07-07", "2026-07-08", "2026-07-20"},
			},
		}},
		{"requests in any order, nested and repeated", []part{{
			window: july.Range(),
			requests: [][2]string{{"2026-07-20", "2026-07-22"}, {"2026-07-01", "2026-07-02"}, {"2026-07-21", "2026-07-21"},
				{"2026-07-20", "2026-07-22"}, {"2026-07-02", "2026-07-03"}},
			want: []string{"2026-07-01", "2026-07-02", "2026-07-03", "2026-07-20", "2026-07-21", "2026-07-22"},
		}, {
			window:   july.Range(),
			requests: [][2]string{{"2026-07-05", "2026-07-08"}, {"2026-07-01", "2026-07-06"}, {"2026-07-02", "2026-07-03"}},
			want:     []string{"2026-07-01", "2026-07-02", "2026-07-03", "2026-07-04", "2026-07-05", "2026-07-06", "2026-07-07", "2026-07-08"},
		}}},
		{"a reversed request holds no day, a reversed window none at all", []part{
			{window: july.Range(), requests: [][2]string{{"2026-07-10", "2026-07-09"}, {"2026-07-15", "2026-07-15"}}, want: []string{"2026-07-15"}},
			{window: Range{From: day("2026-07-31"), Through: day("2026-07-01")}, requests: [][2]string{{"2026-07-10", "2026-07-12"}}},
			{window: july.Range(), requests: [][2]string{{"2026-08-01", "2026-08-05"}, {"2026-06-01", "2026-06-30"}}},
			{window: july.Range()},
			{window: july.Range(), requests: [][2]string{{"2026-07-10", ""}, {"", "2026-07-12"}}}, // a zero end is no range
			{window: Range{}, requests: [][2]string{{"2026-07-10", "2026-07-12"}}},
			{window: Range{Through: day("2026-07-31")}, requests: [][2]string{{"2026-07-10", "2026-07-12"}}},
		}},
		{"PW-07's request over July's READ window (06-29 -> 08-02) holds 35 days", []part{{
			window:   july.ReadWindow(),
			requests: [][2]string{{"2026-06-28", "2026-08-03"}},
			wantSpan: Range{From: day("2026-06-29"), Through: day("2026-08-02")},
		}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			for i, p := range tc.parts {
				var reqs []Range
				for _, pair := range p.requests {
					var r Range
					if pair[0] != "" {
						r.From = day(pair[0])
					}
					if pair[1] != "" {
						r.Through = day(pair[1])
					}
					reqs = append(reqs, r)
				}
				want := p.want
				if !p.wantSpan.From.Zero() {
					for d := p.wantSpan.From; !d.After(p.wantSpan.Through); d = d.AddDays(1) {
						want = append(want, d.String())
					}
				}
				var got []string
				for _, d := range LeaveDays(p.window, reqs) {
					got = append(got, d.String())
				}
				if !slices.Equal(got, want) {
					t.Errorf("part %d: %d days %v, want %d days %v", i, len(got), got, len(want), want)
				}
			}
		})
	}
	if n := len(LeaveDays(july.Range(), []Range{{From: day("2026-06-28"), Through: day("2026-08-03")}})); n != 31 {
		t.Errorf("PW-07 (a) opens %d days, want 31", n)
	}
}
