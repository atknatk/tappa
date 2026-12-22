package parity

import (
	"slices"
	"testing"
)

// kept is the filter's answer as the case's punch names.
func kept(punches []Punch) []string {
	s := sorted(punches)
	var names []string
	for i, k := range keeps(s) {
		if k {
			names = append(names, name(s[i].ID))
		}
	}
	return names
}

// TestFilter_Cases: PAGES §D.2's DD rows and the card's boundary rows (M17-27 choice 6; HR-REF §4.3.2 step 3,
// §4.7/7). The measure is the previous KEPT punch; the one exception is a recorded Out followed by an In.
func TestFilter_Cases(t *testing.T) {
	tests := []struct {
		name    string
		punches []Punch
		want    []string
	}{
		{"DD-01 back-to-back shifts", []Punch{
			pn(1, "18:00", in), pn(2, "22:59", out), pn(3, "23:00", in), pn(4, "2026-06-11 07:00", out),
		}, []string{"P1", "P2", "P3", "P4"}},
		{"DD-02 same-state double-tap", []Punch{
			pn(1, "10:13:56", in), pn(2, "10:15:39", in), pn(3, "16:10:02", out),
		}, []string{"P1", "P3"}},
		{"DD-03 accidental toggle", []Punch{
			pn(1, "10:00", in), pn(2, "10:01", out), pn(3, "16:00", out),
		}, []string{"P1", "P3"}},
		{"DD-04 no state", []Punch{pn(1, "10:00"), pn(2, "10:01")}, []string{"P1"}},

		{"4:59 after is dropped", []Punch{pn(1, "10:00:00", in), pn(2, "10:04:59", in)}, []string{"P1"}},
		{"exactly 5:00 after is kept", []Punch{pn(1, "10:00:00", in), pn(2, "10:05:00", in)}, []string{"P1", "P2"}},
		{"the measure is the previous kept punch", []Punch{
			pn(1, "10:00", in), pn(2, "10:03", in), pn(3, "10:06", in),
		}, []string{"P1", "P3"}},
		{"out then in within a minute: the exception", []Punch{pn(1, "12:00", out), pn(2, "12:00:30", in)}, []string{"P1", "P2"}},
		{"out then in on the same instant: the exception", []Punch{pn(1, "12:00", out), pn(2, "12:00", in)}, []string{"P1", "P2"}},
		{"in then out is no exception", []Punch{pn(1, "12:00", in), pn(2, "12:01", out)}, []string{"P1"}},
		{"out then out is no exception", []Punch{pn(1, "12:00", out), pn(2, "12:01", out)}, []string{"P1"}},
		{"in then in is no exception", []Punch{pn(1, "12:00", in), pn(2, "12:01", in)}, []string{"P1"}},
		{"out then a directionless punch is no exception", []Punch{pn(1, "12:00", out), pn(2, "12:01")}, []string{"P1"}},
		{"a directionless punch then in is no exception", []Punch{pn(1, "12:00"), pn(2, "12:01", in)}, []string{"P1"}},
		{"Q60: the employee's chosen in after an out is the exception", []Punch{
			pn(1, "12:00", out, auto), pn(2, "12:02", in, employee),
		}, []string{"P1", "P2"}},
		{"Q60: the employee's chosen out after an in is not", []Punch{
			pn(1, "12:00", in, auto), pn(2, "12:02", out, employee),
		}, []string{"P1"}},
		{"the exception reads the previous KEPT punch", []Punch{
			pn(1, "12:00", in), pn(2, "12:01", out), pn(3, "12:02", in),
		}, []string{"P1"}},
		{"unsorted input", []Punch{pn(3, "16:00", out), pn(2, "10:01", out), pn(1, "10:00", in)}, []string{"P1", "P3"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := kept(tt.punches); !slices.Equal(got, tt.want) {
				t.Errorf("kept %v, want %v", got, tt.want)
			}
		})
	}
}

// TestCompute_FilterDropsFromTheCountNotFromTheList: the dropped punch stays in Raw (CLAUDE.md §4.6; ADR 0052
// §5.1) -- DD-02 through the engine.
func TestCompute_FilterDropsFromTheCountNotFromTheList(t *testing.T) {
	d := only(t, compute(t, oneDay(pn(1, "10:13:56", in), pn(2, "10:15:39", in), pn(3, "16:10:02", out))))
	if d.Raw != 3 {
		t.Errorf("Raw = %d, want 3: the filter must not take the punch off the list", d.Raw)
	}
	if want := []string{"10:13_-16:10_ 356"}; !slices.Equal(show(d.Pairs), want) {
		t.Errorf("pairs %v, want %v", show(d.Pairs), want)
	}
}

// TestCompute_FilterRunsBeforeBucketing: the filter runs over the person's whole read, so the second of two
// close punches across a business-day boundary is dropped from its own day (the source's step 3 before step
// 4; M17-27 choice 6). Its day is still there, as a 0-minute bucket with Raw 1.
func TestCompute_FilterRunsBeforeBucketing(t *testing.T) {
	input := oneDay(pn(1, "2026-06-10 20:00", in), pn(2, "2026-06-11 04:58", out), pn(3, "2026-06-11 05:01", in))
	input.Range.Through = day("2026-06-11")
	res := compute(t, input)
	if got, want := dates(res), []string{"2026-06-10", "2026-06-11"}; !slices.Equal(got, want) {
		t.Fatalf("days %v, want %v", got, want)
	}
	if got := show(res.Days[0].Pairs); !slices.Equal(got, []string{"20:00_-04:58_ 538"}) {
		t.Errorf("06-10 pairs %v", got)
	}
	// 05:01 is 3 minutes after 04:58 and Out→In would be the exception -- so it is KEPT, by the exception.
	if got := show(res.Days[1].Pairs); !slices.Equal(got, []string{"05:01_-open 0"}) {
		t.Errorf("06-11 pairs %v: the out→in exception holds across the boundary", got)
	}

	// The same shape without the exception (in, in): the 05:01 punch is dropped from 06-11's count.
	input = oneDay(pn(1, "2026-06-11 04:58", in), pn(2, "2026-06-11 05:01", in))
	input.Range.Through = day("2026-06-11")
	res = compute(t, input)
	if got, want := dates(res), []string{"2026-06-10", "2026-06-11"}; !slices.Equal(got, want) {
		t.Fatalf("days %v, want %v", got, want)
	}
	second := res.Days[1]
	if second.Raw != 1 || len(second.Pairs) != 0 || second.TotalMinutes != 0 {
		t.Errorf("06-11 = Raw %d, pairs %v, %d min; want Raw 1, no pair, 0 min (dropped by 06-10's punch)",
			second.Raw, show(second.Pairs), second.TotalMinutes)
	}
}
