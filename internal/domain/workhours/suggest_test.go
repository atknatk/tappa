package workhours

import (
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"
)

// at is a wall time on a work day whose cutoff is 06:00 (the D.12 table's H), as minutes from the work day's start:
// a time before 06:00 belongs to the next calendar day, so 01:30 is 1170 and 00:00 is 1080.
func at(h, m int) int {
	v := h*60 + m - 6*60
	if v < 0 {
		v += 24 * 60
	}
	return v
}

var (
	areaA = uuid.MustParse("00000000-0000-0000-0000-00000000000a")
	areaB = uuid.MustParse("00000000-0000-0000-0000-00000000000b")
)

func shift(fromH, fromM, toH, toM int) SuggestShift {
	return SuggestShift{Start: at(fromH, fromM), End: at(toH, toM)}
}

// TestSuggestCheckIns_SC is PAGES §D.12's table, one subtest per id (and per SC-03 sub-case). SC-01's date is not the
// function's: the suggestion's Start is minutes from H(D), so the caller's instant is H(D) + Start, on the work day D.
func TestSuggestCheckIns_SC(t *testing.T) {
	label := shift(11, 0, 15, 0)
	label.Label = true
	tests := []struct {
		name    string
		orphans []SuggestOrphan
		shifts  []SuggestShift
		want    []Suggestion
	}{
		{
			name:    "SC-01 one shift before the check-out is suggested",
			orphans: []SuggestOrphan{{Pair: 0, Out: at(15, 0), Area: areaA}},
			shifts:  []SuggestShift{shift(11, 0, 15, 0)},
			want:    []Suggestion{{Pair: 0, Start: at(11, 0), Shift: 0, Area: areaA}},
		},
		{
			name: "SC-02 one shift serves only the first pair",
			orphans: []SuggestOrphan{
				{Pair: 0, Out: at(15, 0), Area: areaA},
				{Pair: 1, Out: at(16, 0), Area: areaA},
			},
			shifts: []SuggestShift{shift(11, 0, 15, 0)},
			want:   []Suggestion{{Pair: 0, Start: at(11, 0), Shift: 0, Area: areaA}},
		},
		{
			name:    "SC-03a a shift starting after the check-out is no candidate",
			orphans: []SuggestOrphan{{Pair: 0, Out: at(10, 0), Area: areaA}},
			shifts:  []SuggestShift{shift(11, 0, 15, 0)},
		},
		{
			name:    "SC-03b a label row is no candidate",
			orphans: []SuggestOrphan{{Pair: 0, Out: at(15, 0), Area: areaA}},
			shifts:  []SuggestShift{label},
		},
		{
			// A pair with a check-in is not an orphan: the caller passes none, so nothing is suggested.
			name:   "SC-03c a pair with a check-in gets nothing",
			shifts: []SuggestShift{shift(11, 0, 15, 0)},
		},
		{
			name:    "SC-04 the area is the check-out's",
			orphans: []SuggestOrphan{{Pair: 0, Out: at(15, 0), Area: areaB}},
			shifts:  []SuggestShift{shift(11, 0, 15, 0)},
			want:    []Suggestion{{Pair: 0, Start: at(11, 0), Shift: 0, Area: areaB}},
		},
		{
			name:    "SC-05 the latest start before the check-out wins",
			orphans: []SuggestOrphan{{Pair: 0, Out: at(23, 0), Area: areaA}},
			shifts:  []SuggestShift{shift(11, 0, 15, 0), shift(18, 0, 23, 0)},
			want:    []Suggestion{{Pair: 0, Start: at(18, 0), Shift: 1, Area: areaA}},
		},
		{
			name:    "SC-06 a check-out after midnight is later than an evening start",
			orphans: []SuggestOrphan{{Pair: 0, Out: at(1, 30), Area: areaA}},
			shifts:  []SuggestShift{shift(18, 0, 2, 0)},
			want:    []Suggestion{{Pair: 0, Start: at(18, 0), Shift: 0, Area: areaA}},
		},
		{
			name:    "SC-07 a midnight check-out is later than an evening start",
			orphans: []SuggestOrphan{{Pair: 0, Out: at(0, 0), Area: areaA}},
			shifts:  []SuggestShift{shift(19, 0, 0, 0)},
			want:    []Suggestion{{Pair: 0, Start: at(19, 0), Shift: 0, Area: areaA}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := SuggestCheckIns(tt.orphans, tt.shifts, 1440)
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("SuggestCheckIns = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// The SC table's numbers, so a wrong helper cannot make the table agree with itself.
func TestSuggestCheckIns_TheTableMinutes(t *testing.T) {
	for _, c := range []struct{ got, want int }{
		{at(1, 30), 1170}, {at(18, 0), 720}, {at(0, 0), 1080}, {at(19, 0), 780},
	} {
		if c.got != c.want {
			t.Fatalf("minute = %d, want %d", c.got, c.want)
		}
	}
}

func TestSuggestCheckIns_Edges(t *testing.T) {
	out := func(pair, minute int) SuggestOrphan { return SuggestOrphan{Pair: pair, Out: minute, Area: areaA} }
	s := func(start, end int) SuggestShift { return SuggestShift{Start: start, End: end} }
	tests := []struct {
		name    string
		orphans []SuggestOrphan
		shifts  []SuggestShift
		want    []Suggestion
	}{
		{name: "no orphans", shifts: []SuggestShift{s(300, 540)}},
		{name: "no shifts", orphans: []SuggestOrphan{out(0, 540)}},
		{
			name:    "a shift starting at the check-out's minute is not before it",
			orphans: []SuggestOrphan{out(0, 540)},
			shifts:  []SuggestShift{s(540, 900)},
		},
		{
			name:    "an end at the next work day's start (1440) ends at a 1440 check-out",
			orphans: []SuggestOrphan{out(0, 1440)},
			shifts:  []SuggestShift{s(600, 1450), s(600, 1440)},
			want:    []Suggestion{{Pair: 0, Start: 600, Shift: 1, Area: areaA}},
		},
		{
			name:    "on a tied start an ended shift beats a nearer one still running",
			orphans: []SuggestOrphan{out(0, 900)},
			shifts:  []SuggestShift{s(300, 905), s(300, 600)},
			want:    []Suggestion{{Pair: 0, Start: 300, Shift: 1, Area: areaA}},
		},
		{
			name:    "on a tied start, both ended, the end nearest the check-out wins",
			orphans: []SuggestOrphan{out(0, 900)},
			shifts:  []SuggestShift{s(300, 600), s(300, 840)},
			want:    []Suggestion{{Pair: 0, Start: 300, Shift: 1, Area: areaA}},
		},
		{
			name:    "on a tied start, both running, the end nearest the check-out wins",
			orphans: []SuggestOrphan{out(0, 900)},
			shifts:  []SuggestShift{s(300, 1000), s(300, 960)},
			want:    []Suggestion{{Pair: 0, Start: 300, Shift: 1, Area: areaA}},
		},
		{
			name:    "identical shifts give the lower index",
			orphans: []SuggestOrphan{out(0, 900)},
			shifts:  []SuggestShift{s(300, 600), s(300, 600)},
			want:    []Suggestion{{Pair: 0, Start: 300, Shift: 0, Area: areaA}},
		},
		{
			name:    "a later label row is skipped for an earlier working shift",
			orphans: []SuggestOrphan{out(0, 900)},
			shifts:  []SuggestShift{s(300, 600), {Start: 0, End: 1440, Label: true}, {Start: 500, End: 800, Label: true}},
			want:    []Suggestion{{Pair: 0, Start: 300, Shift: 0, Area: areaA}},
		},
		{
			name:    "an earlier pair takes the latest shift and the next pair falls back",
			orphans: []SuggestOrphan{out(0, 1020), out(1, 1050)},
			shifts:  []SuggestShift{s(300, 540), s(720, 1020)},
			want: []Suggestion{
				{Pair: 0, Start: 720, Shift: 1, Area: areaA},
				{Pair: 1, Start: 300, Shift: 0, Area: areaA},
			},
		},
		{
			name:    "pairs are served by pair index whatever the slice order",
			orphans: []SuggestOrphan{out(1, at(16, 0)), out(0, at(15, 0))},
			shifts:  []SuggestShift{shift(11, 0, 15, 0)},
			want:    []Suggestion{{Pair: 0, Start: at(11, 0), Shift: 0, Area: areaA}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := SuggestCheckIns(tt.orphans, tt.shifts, 1440)
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("SuggestCheckIns = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestSuggestCheckIns_LeavesTheArgumentsAlone(t *testing.T) {
	orphans := []SuggestOrphan{{Pair: 1, Out: 900, Area: areaA}, {Pair: 0, Out: 600, Area: areaB}}
	before := append([]SuggestOrphan(nil), orphans...)
	SuggestCheckIns(orphans, []SuggestShift{{Start: 300, End: 600}}, 1440)
	if !reflect.DeepEqual(orphans, before) {
		t.Fatalf("orphans reordered: %+v", orphans)
	}
}

func TestMinutesFrom(t *testing.T) {
	malta, err := time.LoadLocation("Europe/Malta")
	if err != nil {
		t.Fatalf("load zone: %v", err)
	}
	h := time.Date(2026, 7, 17, 6, 0, 0, 0, malta)
	tests := []struct {
		name     string
		dayStart time.Time
		t        time.Time
		want     int
	}{
		{name: "the day's start is minute 0", dayStart: h, t: h, want: 0},
		{name: "a partial minute rounds down", dayStart: h, t: h.Add(59 * time.Second), want: 0},
		{name: "SC-06's check-out", dayStart: h, t: time.Date(2026, 7, 18, 1, 30, 0, 0, malta), want: 1170},
		{name: "SC-07's check-out", dayStart: h, t: time.Date(2026, 7, 18, 0, 0, 0, 0, malta), want: 1080},
		{name: "the zone of t does not matter", dayStart: h, t: time.Date(2026, 7, 17, 13, 0, 0, 0, time.UTC), want: 540},
		{name: "half a minute before the start is minute -1", dayStart: h, t: h.Add(-30 * time.Second), want: -1},
		{name: "a whole minute before the start is -1", dayStart: h, t: h.Add(-time.Minute), want: -1},
		{
			name:     "a spring-forward work day is 1380 elapsed minutes",
			dayStart: time.Date(2026, 3, 28, 6, 0, 0, 0, malta),
			t:        time.Date(2026, 3, 29, 6, 0, 0, 0, malta),
			want:     1380,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := MinutesFrom(tt.dayStart, tt.t); got != tt.want {
				t.Fatalf("MinutesFrom = %d, want %d", got, tt.want)
			}
		})
	}
}

// TestSuggestCheckIns_OnlyTheWorkDaysWindow (M17-30's review): a candidate starts inside [H(D), H(D+1)) -- minute 0 up
// to length, exclusive. A slice planned before the day start (05:00 start, 04:00-12:00, an 11:00 check-out) is never
// suggested: the dialog would write the clock 04:00 on the next calendar day. A day start that moves between D and
// D+1 shortens the window (05:00 then 03:00: 1320 minutes); a start at its end belongs to D+1.
func TestSuggestCheckIns_OnlyTheWorkDaysWindow(t *testing.T) {
	out := func(minute int) []SuggestOrphan { return []SuggestOrphan{{Pair: 0, Out: minute, Area: areaA}} }
	tests := []struct {
		name    string
		orphans []SuggestOrphan
		shifts  []SuggestShift
		length  int
		want    []Suggestion
	}{
		{name: "a 04:00 slice on a 05:00 day is before the window", orphans: out(360), shifts: []SuggestShift{{Start: -60, End: 420}}, length: 1440},
		{
			name: "the slice before the window gives way to one inside it", orphans: out(360),
			shifts: []SuggestShift{{Start: -60, End: 420}, {Start: 0, End: 300}}, length: 1440,
			want: []Suggestion{{Pair: 0, Start: 0, Shift: 1, Area: areaA}},
		},
		{name: "a start at the window's end is D+1's", orphans: out(1400), shifts: []SuggestShift{{Start: 1320, End: 1500}}, length: 1320},
		{
			name: "a start one minute before the window's end is D's", orphans: out(1400),
			shifts: []SuggestShift{{Start: 1319, End: 1500}}, length: 1320,
			want: []Suggestion{{Pair: 0, Start: 1319, Shift: 0, Area: areaA}},
		},
		{name: "no window, no suggestion", orphans: out(600), shifts: []SuggestShift{{Start: 0, End: 300}}, length: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := SuggestCheckIns(tt.orphans, tt.shifts, tt.length); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("SuggestCheckIns = %+v, want %+v", got, tt.want)
			}
		})
	}
}
