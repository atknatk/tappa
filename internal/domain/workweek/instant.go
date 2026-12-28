package workweek

import "time"

// minutesPerDay is a calendar day's length on the plan's minute line: the plan stores wall times, so a DST day is
// 1440 minutes here too (shiftplan's rule).
const minutesPerDay = 1440

// InstantAt is the instant of the wall clock `minute` minutes after midnight on the calendar day `day` in loc: a
// planned slice's start or end as the integration API states it (M17-44 choice 14). minute is 0 to 1440; 1440 is the
// next day's StartOfDay, the end of a slice that ends at 00:00. A minute outside that range carries into the days
// around it, as in time.Date. loc must not be nil.
//
// THE PLAN IS WALL TIME, THE INSTANT IS DERIVED, AND TWO WALL CLOCKS HAVE NO SINGLE INSTANT:
//
//	a repeated wall clock (autumn)  its EARLIER instant -- wallClockOn's rule, the business day's own (time.Date does
//	                                not promise which of the two it answers)
//	a wall clock in a gap (spring)  the TRANSITION instant, the gap's end: the first instant whose wall clock is past
//	                                the target. Never time.Date's normalisation, which answers an instant an hour
//	                                after the gap (Europe/Malta 2027-03-28 02:30 -> 01:30Z) or before it, by its own
//	                                choice. So a slice wholly inside a gap starts and ends at the same instant, and
//	                                one that enters it is shorter by the part that never happened (named cost).
//
// Minute 0 is StartOfDay: the first instant whose local date is day -- the transition itself where a zone skips its
// midnight, the first of two midnights where it repeats one. Both rules above answer the same instant there.
func InstantAt(day Date, minute int, loc *time.Location) time.Time {
	day = day.AddDays(int(floorDiv(int64(minute), minutesPerDay)))
	minute = int(floorMod(int64(minute), minutesPerDay))
	if minute == 0 {
		return StartOfDay(day, loc)
	}
	day = fromNumber(day.number())
	wallTime := time.Duration(minute) * time.Minute
	t := wallClockOn(day, wallTime, loc)
	wall := time.Date(day.Year, day.Month, day.Day, 0, 0, 0, 0, time.UTC).Add(wallTime) // the wall clock read as UTC
	if sameWall(t.In(loc), wall) {
		return t
	}
	// A gap: the wall clock has no instant, and t is time.Date's normalisation, on one side of the transition or the
	// other. The transition is t's zone period's start or its end -- the one whose step up (the offset after it is
	// larger than the offset before it) skips a range of wall clocks holding the target.
	start, end := t.ZoneBounds()
	for _, c := range []time.Time{start, end} {
		if c.IsZero() {
			continue
		}
		_, before := c.Add(-time.Nanosecond).Zone()
		_, after := c.Zone()
		if after <= before {
			continue
		}
		skippedFrom := c.Add(time.Duration(before) * time.Second) // the first skipped wall clock, read as UTC
		skippedTo := c.Add(time.Duration(after) * time.Second)    // the first wall clock after the gap, read as UTC
		if !wall.Before(skippedFrom) && wall.Before(skippedTo) {
			return c
		}
	}
	return t
}
