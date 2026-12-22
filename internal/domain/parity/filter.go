package parity

import "time"

// RepeatWindow is the read-time repeat filter's threshold (HR-REF §4.3.2 step 3): a punch less than this after
// the previous KEPT punch does not count. Exactly 5:00 is kept -- the source compares with `<`.
const RepeatWindow = 5 * time.Minute

// keeps is the 5-minute repeat filter over punches already in the engine's order (`before`): keeps(sorted)[i]
// reports whether sorted[i] counts. A dropped punch leaves the arithmetic only (it stays in the raw count).
//
// THE MEASURE IS THE PREVIOUS KEPT PUNCH, not the previous punch (DD-02): the first punch of a cluster always
// survives, and of a run of taps a minute apart one in every five minutes is kept (10:00, 10:03, 10:06 keeps
// 10:00 and 10:06; measured from the previous punch it would keep 10:00 alone).
//
// THE ONE EXCEPTION (DD-01; HR-REF §4.7/7): when the previous kept punch's recorded direction is Out and this
// one's is In, this one is kept -- back-to-back shifts (18:00-22:59 + 23:00-07:00) would otherwise lose the
// second shift. The direction is the RECORDED one, the employee's choice included (Q60): an `in` written
// through "Not right? Clock in" opens the exception like any other. Without a direction there is no exception
// (DD-04).
//
// IT RUNS BEFORE BUCKETING, over the person's whole read (the source's order: step 3, then step 4). So of two
// close punches either side of a business-day boundary the second can be dropped; that is the source's
// behaviour and a case. It also means the filter does not depend on any cutoff: a punch whose cutoff does not
// resolve still filters its neighbours as it would if it did.
func keeps(sorted []Punch) []bool {
	keep := make([]bool, len(sorted))
	last := -1
	for i, p := range sorted {
		if last >= 0 {
			prev := sorted[last]
			shiftBoundary := prev.Direction == Out && p.Direction == In
			if p.At.Sub(prev.At) < RepeatWindow && !shiftBoundary {
				continue
			}
		}
		keep[i], last = true, i
	}
	return keep
}
