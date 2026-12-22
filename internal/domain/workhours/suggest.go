// suggest.go -- M17-35's suggested check-in (docs/plan/m17-ik.md M17-35 choice 12; PAGES §B.8.8, §D.12): for a display
// pair with a check-out and no check-in, the start of the planned shift that most likely belongs to it. Pure: no DB, no
// clock, no zone. The day modal draws the result; accepting it is M17-30's manual write.
//
// EVERY TIME IS MINUTES FROM THE WORK DAY'S START H(D), never a wall clock (the card's trap): with a 06:00 cutoff an
// 01:30 check-out is 1170 and an 18:00-02:00 shift starts at 720, so the night shift is before the check-out; read on
// the wall clock, 01:30 would sort before 18:00 and the shift would never be a candidate (SC-06, SC-07).
package workhours

import (
	"slices"
	"time"

	"github.com/google/uuid"
)

// SuggestShift is one planned slice of the person's work day, as a candidate.
type SuggestShift struct {
	// Start and End are minutes from the work day's start H(D); End > Start. The caller converts: an overnight slice's
	// end is already carried past the start (shiftplan's Span), and a 00:00 end is shiftplan's 1440, both then moved
	// onto H(D)'s line. Measuring the slice the same way as the check-out (MinutesFrom on the slice's instants) keeps a
	// DST night consistent. End is never validated here -- it only orders a tie.
	Start, End int
	// Label marks a label row (Annual, Day Off, ...): it plans no work, so it is never a candidate.
	Label bool
}

// SuggestOrphan is a display pair with a check-out and no check-in. A pair with a check-in is not an orphan and the
// caller does not pass it (SC-03 (c)).
type SuggestOrphan struct {
	Pair int       // the display pair's index
	Out  int       // the check-out, minutes from the work day's start
	Area uuid.UUID // the check-out's area (venue)
}

// Suggestion is the proposed check-in for one orphan.
type Suggestion struct {
	Pair  int
	Start int       // the suggested check-in, minutes from the work day's start (the chosen shift's Start)
	Shift int       // index into SuggestCheckIns' shifts argument
	Area  uuid.UUID // the orphan's Area (SC-04): the check-in is written where the check-out was
}

// SuggestCheckIns proposes at most one check-in per orphan, each shift used at most once. length is the work day's
// window [H(D), H(D+1)) in minutes from H(D) -- the caller measures H(D+1) with MinutesFrom, so a day start that
// changes between D and D+1 (or a DST night) is already in it.
//
// A CANDIDATE is a non-label shift not yet used whose Start is INSIDE THE WINDOW, 0 <= Start < length, and STRICTLY
// before the orphan's Out: a shift starting at the check-out's own minute would make a zero-length pair, so it is not a
// start for that check-out (SC-03 (a)'s boundary). A start outside the window is another work day's minute: the
// day modal's dialog files a typed clock inside this work day (manual.WorkDayInstant moves a clock before H(D) onto
// the next calendar day), so such a suggestion could never be accepted at its own instant -- it is not shown at all
// (M17-30's review: 05:00 start, a 04:00-12:00 slice, an 11:00 check-out suggested 04:00, which Accept would have
// written as the next day's 04:00). The rule lives here, not at the caller, so the pure function is the whole answer
// to "which slices may be suggested" and the table tests it without a database.
//
// THE PICK among the candidates, first difference wins:
//  1. the latest Start (SC-05) -- the shift closest before the check-out is the one the person was leaving;
//  2. an End at or before Out beats an End after it -- a shift that had ended by the check-out is one the person
//     worked to its end, so its start is the better guess than a slice the check-out cut short;
//  3. the End nearest Out (absolute minutes);
//  4. the lower shift index -- not the spec's, only so two identical slices always give the same answer.
//
// ORPHAN ORDER: by Pair ascending (the display order, which is the day's time order), greedily. SC-02 fixes this: with
// two orphans (15:00 pair 0, 16:00 pair 1) and one shift 11:00-15:00, the suggestion goes to pair 0. Any order that
// served the later check-out first (by Out descending, or a global best-fit) would give pair 1 instead. Sorting by Pair
// here, rather than trusting the slice's order, makes the answer independent of how the caller built the slice; two
// orphans with the same Pair keep their slice order. The result is in that same order.
func SuggestCheckIns(orphans []SuggestOrphan, shifts []SuggestShift, length int) []Suggestion {
	if len(orphans) == 0 || len(shifts) == 0 || length <= 0 {
		return nil
	}
	ordered := slices.Clone(orphans)
	slices.SortStableFunc(ordered, func(a, b SuggestOrphan) int { return a.Pair - b.Pair })

	used := make([]bool, len(shifts))
	var out []Suggestion
	for _, o := range ordered {
		best := -1
		for i, s := range shifts {
			if used[i] || s.Label || s.Start < 0 || s.Start >= length || s.Start >= o.Out {
				continue
			}
			if best < 0 || better(s, shifts[best], o.Out) {
				best = i
			}
		}
		if best < 0 {
			continue
		}
		used[best] = true
		out = append(out, Suggestion{Pair: o.Pair, Start: shifts[best].Start, Shift: best, Area: o.Area})
	}
	return out
}

// better reports whether a beats b for a check-out at out (steps 1-3 of SuggestCheckIns' pick). Equal on all three, it
// is false, so the earlier index -- the one already held -- stays (step 4).
func better(a, b SuggestShift, out int) bool {
	if a.Start != b.Start {
		return a.Start > b.Start
	}
	aEnded, bEnded := a.End <= out, b.End <= out
	if aEnded != bEnded {
		return aEnded
	}
	return distance(a.End, out) < distance(b.End, out)
}

func distance(x, y int) int {
	if x > y {
		return x - y
	}
	return y - x
}

// MinutesFrom is t's whole minutes after dayStart (instants; the caller passes H(D) and the punch's instant). A partial
// minute rounds down, toward the earlier minute, on both sides of dayStart: 30 s before H is -1, not 0, so an instant
// before the work day never reads as its first minute. The measure is elapsed time, not the wall clock: on a DST night
// the work day is 1380 or 1500 minutes long. A planned slice is wall time, so the caller turns its start and end into
// instants in the tenant's zone and passes them through this function too -- one measure on both sides of the
// comparison.
func MinutesFrom(dayStart, t time.Time) int {
	d := t.Sub(dayStart)
	m := d / time.Minute
	if d < 0 && d%time.Minute != 0 {
		m--
	}
	return int(m)
}
