package parity

import (
	"slices"
	"testing"
	"time"

	"github.com/atknatk/tappa/internal/domain/workweek"
)

// wide is a range around the BD cases' days.
var wide = workweek.Range{From: day("2026-05-20"), Through: day("2026-06-30")}

// TestCompute_BucketsByTheOwnCalendarDaysCutoff: PAGES §D.1's BD rows give the engine's bucket the same day
// as the rule (workweek.BusinessDayAt -- the same function, M17-28 choice 6; the rows' own home is M17-28).
func TestCompute_BucketsByTheOwnCalendarDaysCutoff(t *testing.T) {
	tests := []struct {
		name  string
		h     time.Duration
		punch string
		want  string
	}{
		{"BD-01 just after rollover", 6 * time.Hour, "2026-05-28 06:30", "2026-05-28"},
		{"BD-02 late evening", 6 * time.Hour, "2026-05-28 23:30", "2026-05-28"},
		{"BD-03 after-midnight punch", 6 * time.Hour, "2026-05-29 02:00", "2026-05-28"},
		{"BD-04 boundary minute 05:59", 6 * time.Hour, "2026-05-29 05:59", "2026-05-28"},
		{"BD-04 boundary minute 06:00", 6 * time.Hour, "2026-05-29 06:00", "2026-05-29"},
		{"BD-05 evening rollover 17:00", 18 * time.Hour, "2026-05-28 17:00", "2026-05-27"},
		{"BD-05 evening rollover 18:00", 18 * time.Hour, "2026-05-28 18:00", "2026-05-28"},
		{"a minute cutoff 05:30, at 05:29", 5*time.Hour + 30*time.Minute, "2026-05-29 05:29", "2026-05-28"},
		{"a minute cutoff 05:30, at 05:30", 5*time.Hour + 30*time.Minute, "2026-05-29 05:30", "2026-05-29"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			input := Input{Punches: []Punch{pn(1, tt.punch)}, Range: wide, Zone: malta, Cutoff: constant(tt.h)}
			d := only(t, compute(t, input))
			if d.Date != day(tt.want) {
				t.Errorf("%s with H=%v is in %s, want %s", tt.punch, tt.h, d.Date, tt.want)
			}
			bd, ok := workweek.BusinessDayAt(at(tt.punch), malta, constant(tt.h))
			if !ok || bd.Day != d.Date || !bd.Start.Equal(d.Start) || !bd.End.Equal(d.End) {
				t.Errorf("the engine's bucket %s [%v, %v) is not the rule's %+v", d.Date, d.Start, d.End, bd)
			}
		})
	}
}

// TestCompute_AWindowIsNot24HoursWhenTheCutoffChanges: HR-REF §4.3.1's example -- Sunday H=4, Monday H=12: a
// Monday 10:00 check-out is Sunday's, and Sunday's window runs 32 hours, both ends from the same cutoffs.
func TestCompute_AWindowIsNot24HoursWhenTheCutoffChanges(t *testing.T) {
	cutoff := func(d workweek.Date) (time.Duration, bool) {
		if d.Weekday() == time.Monday {
			return 12 * time.Hour, true
		}
		return 4 * time.Hour, true
	}
	input := Input{
		Punches: []Punch{pn(1, "2026-06-14 09:00", in), pn(2, "2026-06-15 10:00", out)},
		Range:   workweek.Range{From: day("2026-06-08"), Through: day("2026-06-21")},
		Zone:    malta, Cutoff: cutoff,
	}
	d := only(t, compute(t, input))
	if d.Date != day("2026-06-14") || d.Raw != 2 || d.TotalMinutes != 25*60 {
		t.Errorf("%s: Raw %d, %d min; want Sunday 2026-06-14 with both punches, 1500 min", d.Date, d.Raw, d.TotalMinutes)
	}
	if !d.Start.Equal(at("2026-06-14 04:00")) || !d.End.Equal(at("2026-06-15 12:00")) || d.End.Sub(d.Start) != 32*time.Hour {
		t.Errorf("Sunday's window [%v, %v), want [Sun 04:00, Mon 12:00) -- 32 h", d.Start, d.End)
	}
}

// TestCompute_DropsTheBucketsOutsideTheRange: the ±24 h read's edges go to their own business days, and only
// the days in Range come back (HR-REF §4.3.2 steps 1 and 5). The night shift Sunday 22:00 → Monday 03:00 is
// Sunday's; the previous Sunday's night shift, read at the week's front edge, is not this week's.
func TestCompute_DropsTheBucketsOutsideTheRange(t *testing.T) {
	week := workweek.Range{From: day("2026-06-08"), Through: day("2026-06-14")}
	input := Input{
		Punches: []Punch{
			pn(1, "2026-06-07 22:00", in), pn(2, "2026-06-08 03:00", out), // the previous Sunday's
			pn(3, "2026-06-08 09:00", in), pn(4, "2026-06-08 17:00", out),
			pn(5, "2026-06-14 22:00", in), pn(6, "2026-06-15 03:00", out), // this Sunday's
			pn(7, "2026-06-15 09:00", in), // next Monday's
		},
		Range: week, Zone: malta, Cutoff: constant(5 * time.Hour),
	}
	res := compute(t, input)
	if got, want := dates(res), []string{"2026-06-08", "2026-06-14"}; !slices.Equal(got, want) {
		t.Fatalf("days %v, want %v", got, want)
	}
	if res.Days[0].TotalMinutes != 480 || res.Days[0].Raw != 2 {
		t.Errorf("Monday %d min, Raw %d; want 480, 2 (the 03:00 out is the previous Sunday's)", res.Days[0].TotalMinutes, res.Days[0].Raw)
	}
	if got := show(res.Days[1].Pairs); !slices.Equal(got, []string{"22:00_-03:00_ 300"}) {
		t.Errorf("Sunday %v, want the night shift 22:00-03:00 300", got)
	}
	if !res.HasPunchInRange || res.Unbucketed != 0 {
		t.Errorf("HasPunchInRange %v, Unbucketed %d", res.HasPunchInRange, res.Unbucketed)
	}

	// A visitor whose punches are all at the edges has no day in the range and no ghost row.
	input.Punches = []Punch{pn(1, "2026-06-07 22:00", in), pn(2, "2026-06-08 03:00", out), pn(7, "2026-06-15 09:00", in)}
	if res := compute(t, input); len(res.Days) != 0 || res.HasPunchInRange {
		t.Errorf("edge-only read: days %v, HasPunchInRange %v; want none, false", dates(res), res.HasPunchInRange)
	}
}

// TestCompute_AnUnresolvedCutoffBucketsNothing: a punch whose cutoff does not resolve goes to Unbucketed and to
// no day -- not to a guessed 05:00, not to its calendar day (choice 3; checkin.go's fail-soft pattern).
func TestCompute_AnUnresolvedCutoffBucketsNothing(t *testing.T) {
	broken := day("2026-06-11")
	cutoff := func(d workweek.Date) (time.Duration, bool) {
		if d == broken {
			return 0, false
		}
		return 5 * time.Hour, true
	}
	input := Input{
		Punches: []Punch{
			pn(1, "2026-06-08 10:00", in), pn(2, "2026-06-08 18:00", out),
			pn(3, "2026-06-11 10:00", in), pn(4, "2026-06-11 18:00", out, pending),
			pn(5, "2026-06-14 10:00", in),
		},
		Range: workweek.Range{From: day("2026-06-08"), Through: day("2026-06-14")},
		Zone:  malta, Cutoff: cutoff,
	}
	res := compute(t, input)
	if res.Unbucketed != 2 {
		t.Errorf("Unbucketed = %d, want 2 (both of 06-11's punches, whatever their class)", res.Unbucketed)
	}
	if got, want := dates(res), []string{"2026-06-08", "2026-06-14"}; !slices.Equal(got, want) {
		t.Errorf("days %v, want %v: no unresolved punch may land in a day", got, want)
	}

	// No day resolves: every punch that could fall in the range is counted, one that could not is not.
	input = Input{
		Punches: []Punch{
			pn(1, "2026-06-10 08:00"),
			pn(2, "2026-06-11 03:00"), // calendar 06-11, could be 06-10's
			pn(3, "2026-06-09 23:00"), // calendar 06-09: the next day is 06-10 (a midnight DST gap can name it)
			pn(4, "2026-06-12 08:00"), // calendar 06-12: its business day is 06-11 at the earliest
			pn(5, "2026-06-08 08:00"), // calendar 06-08: 06-09 at the latest
		},
		Range: workweek.Range{From: day("2026-06-10"), Through: day("2026-06-10")},
		Zone:  malta, Cutoff: func(workweek.Date) (time.Duration, bool) { return 0, false },
	}
	res = compute(t, input)
	if res.Unbucketed != 3 || len(res.Days) != 0 || res.HasPunchInRange {
		t.Errorf("Unbucketed %d, days %v, HasPunchInRange %v; want 3, none, false", res.Unbucketed, dates(res), res.HasPunchInRange)
	}
}

// TestCompute_TheCutoffMustAnswerPastTheRangesEnd pins Input.Cutoff's contract: BusinessDayAt asks days past
// the punch's own (up to d + 3), so a cutoff that stops answering after Range.Through + 1 leaves the last day's
// punches unbucketed -- the day is missing and the read says so, it is not filled from a default. The same
// read with a cutoff that answers every day buckets it.
func TestCompute_TheCutoffMustAnswerPastTheRangesEnd(t *testing.T) {
	week := workweek.Range{From: day("2026-06-08"), Through: day("2026-06-14")}
	punches := []Punch{
		pn(1, "2026-06-08 09:00", in), pn(2, "2026-06-08 17:00", out),
		pn(3, "2026-06-14 09:00", in), pn(4, "2026-06-14 17:00", out),
	}
	short := func(d workweek.Date) (time.Duration, bool) {
		if d.After(week.Through.AddDays(1)) {
			return 0, false
		}
		return 5 * time.Hour, true
	}
	res := compute(t, Input{Punches: punches, Range: week, Zone: malta, Cutoff: short})
	if got, want := dates(res), []string{"2026-06-08"}; !slices.Equal(got, want) || res.Unbucketed != 2 {
		t.Errorf("short cutoff: days %v, Unbucketed %d; want %v and 2 (the last day's punches)", got, res.Unbucketed, want)
	}
	res = compute(t, Input{Punches: punches, Range: week, Zone: malta, Cutoff: constant(5 * time.Hour)})
	if got, want := dates(res), []string{"2026-06-08", "2026-06-14"}; !slices.Equal(got, want) || res.Unbucketed != 0 {
		t.Errorf("full cutoff: days %v, Unbucketed %d; want %v and 0", got, res.Unbucketed, want)
	}
}

// TestCompute_TheCutoffAnsweringFromMinus2ToThroughPlus4IsEnough is the contract's other half (third eye, note
// 1): a cutoff that answers exactly Range.From − 2 .. Range.Through + 4 buckets every punch of the ±24 h read --
// the read's calendar days are From − 1 .. Through + 1 and BusinessDayAt asks at most d − 1 .. d + 3 -- so
// Unbucketed is 0. And when From − 1 does NOT answer, a punch on From before From's cutoff (its business day is
// From − 1's) is unbucketed and COUNTED, conservatively: its calendar day is in Range, so the read says it is
// incomplete rather than leave it out.
func TestCompute_TheCutoffAnsweringFromMinus2ToThroughPlus4IsEnough(t *testing.T) {
	week := workweek.Range{From: day("2026-06-08"), Through: day("2026-06-14")}
	window := func(first, last workweek.Date) workweek.CutoffOf {
		return func(d workweek.Date) (time.Duration, bool) {
			if d.Before(first) || d.After(last) {
				return 0, false
			}
			return 5 * time.Hour, true
		}
	}
	punches := []Punch{
		pn(1, "2026-06-07 01:00", in), // the read's first calendar day, From − 1
		pn(2, "2026-06-08 09:00", in), pn(3, "2026-06-08 17:00", out),
		pn(4, "2026-06-14 09:00", in), pn(5, "2026-06-14 17:00", out),
		pn(6, "2026-06-15 23:00", in), // the read's last calendar day, Through + 1
	}
	res := compute(t, Input{Punches: punches, Range: week, Zone: malta, Cutoff: window(week.From.AddDays(-2), week.Through.AddDays(4))})
	if got, want := dates(res), []string{"2026-06-08", "2026-06-14"}; !slices.Equal(got, want) || res.Unbucketed != 0 {
		t.Errorf("From-2..Through+4: days %v, Unbucketed %d; want %v and 0", got, res.Unbucketed, want)
	}

	early := []Punch{pn(1, "2026-06-08 03:00", in), pn(2, "2026-06-08 09:00", in), pn(3, "2026-06-08 17:00", out)}
	res = compute(t, Input{Punches: early, Range: week, Zone: malta, Cutoff: window(week.From, week.Through.AddDays(4))})
	if res.Unbucketed != 1 {
		t.Errorf("From-1 missing: Unbucketed %d; want 1 (the 03:00 punch, its calendar day in Range)", res.Unbucketed)
	}
	if got, want := dates(res), []string{"2026-06-08"}; !slices.Equal(got, want) {
		t.Errorf("From-1 missing: days %v; want %v", got, want)
	}
}

// TestCompute_CountsBeforeTheFilter: Raw is every class, before the filter; Pending is the Pending class
// (HR-REF §4.3.2 step 2). Only Counted punches pair.
func TestCompute_CountsBeforeTheFilter(t *testing.T) {
	d := only(t, compute(t, oneDay(
		pn(1, "08:00", in), pn(2, "08:02", in), // P2 filtered
		pn(3, "12:00", out, pending), pn(4, "13:00", in, listed), pn(5, "17:00", out),
	)))
	if d.Raw != 5 || d.Pending != 1 {
		t.Errorf("Raw %d, Pending %d; want 5, 1", d.Raw, d.Pending)
	}
	if want := []string{"08:00_-17:00_ 540"}; !slices.Equal(show(d.Pairs), want) {
		t.Errorf("pairs %v, want %v: only Counted punches pair", show(d.Pairs), want)
	}
}

// TestCompute_EmptyBucket: a day with only Pending or only Listed punches is a 0-minute bucket with its counts
// (HR-REF §4.3.2 step 6, the approver's only signal); a day with no punch is no bucket.
func TestCompute_EmptyBucket(t *testing.T) {
	tests := []struct {
		name         string
		punches      []Punch
		raw, pending int
	}{
		{"only Pending", []Punch{pn(1, "08:00", in, pending), pn(2, "17:00", out, pending)}, 2, 2},
		{"only Listed", []Punch{pn(1, "08:00", in, listed), pn(2, "17:00", out, listed), pn(3, "18:00", in, listed)}, 3, 0},
		{"Pending and Listed", []Punch{pn(1, "08:00", in, pending), pn(2, "17:00", out, listed)}, 2, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := compute(t, oneDay(tt.punches...))
			d := only(t, res)
			if d.TotalMinutes != 0 || len(d.Pairs) != 0 || len(d.Warnings) != 0 || d.Raw != tt.raw || d.Pending != tt.pending {
				t.Errorf("%d min, pairs %v, Raw %d, Pending %d; want 0, none, %d, %d",
					d.TotalMinutes, show(d.Pairs), d.Raw, d.Pending, tt.raw, tt.pending)
			}
			if !res.HasPunchInRange {
				t.Error("an empty bucket is a punch in the range")
			}
		})
	}
}

// TestCompute_Awaiting: parity(Counted ∪ Pending) − parity(Counted), never below 0, the two sets filtered and
// paired apart (FD-12).
func TestCompute_Awaiting(t *testing.T) {
	tests := []struct {
		name     string
		punches  []Punch
		total    int64
		awaiting int64
	}{
		{"a pending check-out closes the open pair", []Punch{pn(1, "08:00", in), pn(2, "17:00", out, pending)}, 0, 540},
		{"only pending punches", []Punch{pn(1, "08:00", in, pending), pn(2, "12:00", out, pending)}, 0, 240},
		{"a pending punch the filter drops", []Punch{pn(1, "08:00", in), pn(2, "17:00", out), pn(3, "17:02", out, pending)}, 540, 0},
		// The union is 08, 10, 12, 13, 17: (08,10) 120 + (12,13) 60 = 180 < 480. The difference is −300, so 0.
		{"a pending punch that shifts the parity down", []Punch{
			pn(1, "08:00", in), pn(2, "10:00", out, pending), pn(3, "12:00", out), pn(4, "13:00", in), pn(5, "17:00", out),
		}, 480, 0},
		{"a Listed punch is not awaiting", []Punch{pn(1, "08:00", in), pn(2, "17:00", out, listed)}, 0, 0},
		{"nothing pending", []Punch{pn(1, "08:00", in), pn(2, "17:00", out)}, 540, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := only(t, compute(t, oneDay(tt.punches...)))
			if d.TotalMinutes != tt.total || d.Awaiting != tt.awaiting {
				t.Errorf("total %d, awaiting %d; want %d, %d", d.TotalMinutes, d.Awaiting, tt.total, tt.awaiting)
			}
		})
	}
}

// TestCompute_AwaitingFiltersTheUnionApart: the union is filtered as its own stream. A pending out 2 minutes
// before the counted out takes the counted out's place in the union (the counted out is then within 5 minutes
// of it and not out→in), so the union pairs 08:00-16:58 and the counted set 08:00-17:00: 538 vs 540, and the
// clamp gives 0. Filtering once -- the union -- and reading the total from its counted survivors would lose
// the counted 17:00: 0 minutes and 538 awaiting.
func TestCompute_AwaitingFiltersTheUnionApart(t *testing.T) {
	d := only(t, compute(t, oneDay(pn(1, "08:00", in), pn(2, "16:58", out, pending), pn(3, "17:00", out))))
	if d.TotalMinutes != 540 || d.Awaiting != 0 {
		t.Errorf("total %d, awaiting %d; want 540, 0", d.TotalMinutes, d.Awaiting)
	}
	d = only(t, compute(t, oneDay(pn(1, "08:00", in), pn(2, "17:00", out), pn(3, "17:03", in, pending), pn(4, "18:00", out, pending))))
	// Union: 08:00, 17:00, 17:03 (out→in: kept), 18:00 → 540 + 57 = 597; counted 540.
	if d.TotalMinutes != 540 || d.Awaiting != 57 {
		t.Errorf("total %d, awaiting %d; want 540, 57", d.TotalMinutes, d.Awaiting)
	}
}

// TestCompute_LeaveOnAPunchedDay: Q70's flag is the caller's bit AND a Counted punch on the day (FD-11, Y2a);
// a Pending punch alone does not raise it (Q92 (a)'s Punched set is the Counted set). The day's hours are the
// worked hours only -- the output has no credit and no leave type (Q92 (a)).
func TestCompute_LeaveOnAPunchedDay(t *testing.T) {
	leaveDay := day(caseDay)
	bit := func(d workweek.Date) bool { return d == leaveDay }
	tests := []struct {
		name    string
		bit     func(workweek.Date) bool
		punches []Punch
		want    bool
	}{
		{"bit and a Counted punch", bit, []Punch{pn(1, "08:00", in), pn(2, "17:00", out)}, true},
		{"bit and an open Counted punch", bit, []Punch{pn(1, "08:00", in)}, true},
		{"bit and only a Pending punch", bit, []Punch{pn(1, "08:00", in, pending)}, false},
		{"bit and only a Listed punch", bit, []Punch{pn(1, "08:00", in, listed)}, false},
		{"no bit and a punch", func(workweek.Date) bool { return false }, []Punch{pn(1, "08:00", in)}, false},
		{"no view function and a punch", nil, []Punch{pn(1, "08:00", in)}, false},
		{"the bit is another day's", func(d workweek.Date) bool { return d == leaveDay.AddDays(1) }, []Punch{pn(1, "08:00", in)}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			input := oneDay(tt.punches...)
			input.LeaveInView = tt.bit
			d := only(t, compute(t, input))
			if d.LeaveOnPunchedDay != tt.want {
				t.Errorf("LeaveOnPunchedDay = %v, want %v", d.LeaveOnPunchedDay, tt.want)
			}
		})
	}

	// The flag never touches the hours: the same day with and without the bit.
	with := oneDay(pn(1, "08:00", in), pn(2, "17:00", out))
	with.LeaveInView = bit
	a, b := only(t, compute(t, with)), only(t, compute(t, oneDay(pn(1, "08:00", in), pn(2, "17:00", out))))
	if !a.LeaveOnPunchedDay || a.TotalMinutes != b.TotalMinutes || a.TotalMinutes != 540 {
		t.Errorf("with the bit %d min (flag %v), without %d min; want 540 both", a.TotalMinutes, a.LeaveOnPunchedDay, b.TotalMinutes)
	}
}

// TestCompute_TheOrderOfTheInputIsNotTheAnswer: same-instant punches order by id, so every permutation of the
// input gives the same days (WH-05 and RW-11 shuffled; the card's Tuzaklar "Eşit an").
func TestCompute_TheOrderOfTheInputIsNotTheAnswer(t *testing.T) {
	punches := []Punch{
		pn(1, "08:00", in, auto, inA), pn(2, "12:00", out, employee, inB),
		pn(3, "12:00", in, auto, inB), pn(4, "17:00", out, auto, inA),
	}
	want := compute(t, oneDay(punches...))
	var permute func(k int)
	count := 0
	permute = func(k int) {
		if k == len(punches) {
			count++
			got := compute(t, oneDay(slices.Clone(punches)...))
			if !slices.EqualFunc(got.Days, want.Days, sameDay) {
				t.Fatalf("permutation %v gave %+v, want %+v", names(punches), got.Days, want.Days)
			}
			return
		}
		for i := k; i < len(punches); i++ {
			punches[k], punches[i] = punches[i], punches[k]
			permute(k + 1)
			punches[k], punches[i] = punches[i], punches[k]
		}
	}
	permute(0)
	if count != 24 {
		t.Fatalf("POSITIVE CONTROL FAILED: %d permutations, want 24", count)
	}
}

// sameDay compares two days field by field.
func sameDay(a, b Day) bool {
	return a.Date == b.Date && a.Start.Equal(b.Start) && a.End.Equal(b.End) && slices.Equal(a.Pairs, b.Pairs) &&
		a.TotalMinutes == b.TotalMinutes && a.Raw == b.Raw && a.Pending == b.Pending &&
		slices.Equal(a.Warnings, b.Warnings) && a.Awaiting == b.Awaiting &&
		a.LeaveOnPunchedDay == b.LeaveOnPunchedDay && slices.Equal(a.Areas, b.Areas)
}

// names are the punches' case names, in their order.
func names(punches []Punch) []string {
	var ns []string
	for _, p := range punches {
		ns = append(ns, name(p.ID))
	}
	return ns
}
