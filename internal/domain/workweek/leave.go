package workweek

import (
	"cmp"
	"math"
	"slices"
)

// LeaveDays opens leave requests onto a window: every calendar day of every request (HR-REF §3.2.6's day-set
// model: Sundays and holidays are not skipped), clipped to the window, each day once however many requests
// cover it, in date order (PW-07). A request or a window that holds no day (Range) opens none.
//
// WHICH REQUESTS COUNT IS DECIDED BEFORE THIS STEP (PW-07): approved or planned, paid or unpaid, a limited
// type's tier -- the caller filters, and calls this once per class it needs to count.
func LeaveDays(window Range, requests []Range) []Date {
	if window.empty() {
		return nil
	}
	lo, hi := window.From.number(), window.Through.number()
	type span struct{ from, through int64 }
	var spans []span
	for _, r := range requests {
		from, through := max(r.From.number(), lo), min(r.Through.number(), hi)
		if !r.empty() && from <= through {
			spans = append(spans, span{from, through})
		}
	}
	slices.SortFunc(spans, func(a, b span) int { return cmp.Compare(a.from, b.from) })
	var out []Date
	next := int64(math.MinInt64) // the first day not yet opened
	for _, s := range spans {
		for n := max(s.from, next); n <= s.through; n++ {
			out = append(out, fromNumber(n))
		}
		next = max(next, s.through+1)
	}
	return out
}
