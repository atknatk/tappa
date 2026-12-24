package workweek

import "time"

// CutoffOf answers the business-day cutoff of one calendar day: the wall-clock time of day that day's business
// day starts at, as the offset from local midnight (5h == 05:00), and whether it resolves. A day whose cutoff
// cannot be read, or is outside [0, 24h), answers ok == false.
//
// IT IS PER DAY BECAUSE THE CUTOFF IS (ADR 0052 K2; HR-REF §4.1.3): a one-day exception, a dated history and a
// dated tier each give a day its own value, so two neighbouring days can start at different wall clocks. Who
// resolves the value (exception › history › tier) is the caller's; this package only buckets.
type CutoffOf func(day Date) (cutoff time.Duration, ok bool)

// BusinessDay is the business day an instant falls in: the calendar day it is named by and its window
// [Start, End), both in UTC.
//
// THE WINDOW IS NOT 24 HOURS when the cutoff changes between days (HR-REF §4.3.1): business day D runs from
// D's cutoff on D to D+1's cutoff on D+1, so H(D) = 00:00 and H(D+1) = 23:00 make a ~47-hour day and
// H(D) = 23:59, H(D+1) = 00:00 a one-minute day.
type BusinessDay struct {
	// Day is the calendar day the business day is named by -- the day whose cutoff opened it.
	Day Date
	// Start is the first instant of the business day: Day's cutoff on Day, in the tenant's zone.
	Start time.Time
	// End is the first instant of the next business day: Day+1's cutoff on Day+1. It is not Start + 24 h,
	// and not Start + 26 h re-bucketed (ADR 0032 §A.3's rule, which holds only while the cutoff is constant).
	End time.Time
}

// BusinessDayAt is THE bucketing rule of the business day (HR-REF §4.3.1; ADR 0052 K2; ADR 0032 §A.3): the
// business day the instant `at` falls in, in the tenant's zone loc, with each calendar day's cutoff read from
// cutoffOf. ok is false when loc or cutoffOf is nil or a cutoff the answer depends on does not resolve -- the
// caller then has no business day, never a guessed one (a guessed 05:00 is a wrong day, not a default).
//
// ONE RULE FOR EVERY READER: the tap's direction (ADR 0032 §A.1, through internal/domain/tap), the read-time
// bucket of the Work Hours engine (M17-27, M17-32) and the day modal's two ends (M17-35) all call this
// function, so the direction a tap predicted and the bucket a report counts look at the same day. A second
// copy would drift over DST, which is where every counterexample of the earlier algorithms lived.
//
// THE RULE, ON AN ORDINARY DAY. With `at` on local date d at local time τ: d if τ ≥ H(d), else d − 1 -- the
// punch is compared with ITS OWN calendar day's cutoff (HR-REF §4.3.1), so 06:00 with H = 06:00 opens the new
// day (BD-04) and 17:00 with H = 18:00 is still the day before (BD-05).
//
// THE RULE, IN INSTANTS (ADR 0032 §A.3's shape, made per day). For d − 1, d and d + 1 the candidate is the
// day's cutoff on that day (wallClockOn: the date normalised first, a repeated autumn wall clock resolved to
// its EARLIER instant, a spring-gap wall clock where time.Date normalises it), and the business day is the
// LATEST DAY whose candidate is not after `at`. Its End is the earliest candidate of a later day -- the next
// day's, or the day after next's where that one starts first (below) -- which is after `at` by that choice.
// So Start ≤ at < End always holds, every instant of [Start, End) is answered with the same day, Start is a
// fixed point and End is the next answer's Start. With one cutoff for every day the candidates are in date
// order, "the latest day" is "the latest instant" and End is the next day's candidate -- the constant-cutoff
// algorithm, unchanged.
//
// THE ONE PLACE THE TWO READINGS DIFFER is a DST step at midnight with a changing cutoff (America/Santiago,
// America/Havana): d + 1's 00:00 does not exist and normalises back to d's 23:00, BEFORE a later cutoff of d
// itself (23:30, say). The latest day wins, so d's business day then holds no instant at all and no `at` is
// ever answered with it; d − 1's business day ends at d + 1's Start. A test pins the case.
//
// The days asked are only the ones the answer depends on (d + 1, then d, then d − 1; then the chosen day's two
// successors), at most d − 1 .. d + 3: a broken cutoff further away does not take the business day with it.
func BusinessDayAt(at time.Time, loc *time.Location, cutoffOf CutoffOf) (BusinessDay, bool) {
	if loc == nil || cutoffOf == nil {
		return BusinessDay{}, false
	}
	d := DateIn(at, loc)
	start := func(day Date) (time.Time, bool) { return dayStart(day, loc, cutoffOf) }
	for k := 1; k >= -1; k-- {
		day := d.AddDays(k)
		s, ok := start(day)
		if !ok {
			return BusinessDay{}, false
		}
		if s.After(at) {
			continue
		}
		end, ok := start(day.AddDays(1))
		if !ok {
			return BusinessDay{}, false
		}
		// The day after next can start BEFORE the next day (the midnight-gap case above); the window ends at
		// the earlier of the two, so that every instant in [Start, End) is answered with this day.
		after, ok := start(day.AddDays(2))
		if !ok {
			return BusinessDay{}, false
		}
		if after.Before(end) {
			end = after
		}
		return BusinessDay{Day: day, Start: s.UTC(), End: end.UTC()}, true
	}
	// Every candidate after `at`: d − 1's cutoff pushed past `at` by a spring gap late on d − 1 while d's
	// cutoff is still ahead. No zone the sweep covers reaches it; it is no business day, not a guessed one.
	return BusinessDay{}, false
}

// dayStart is the first instant of the business day named day: day's cutoff on day, in loc. ok is false when the
// cutoff does not resolve or is outside [0, 24h).
func dayStart(day Date, loc *time.Location, cutoffOf CutoffOf) (time.Time, bool) {
	cut, ok := cutoffOf(day)
	if !ok || cut < 0 || cut >= 24*time.Hour {
		return time.Time{}, false
	}
	return wallClockOn(day, cut, loc), true
}

// wallClockOn is the instant of the wall clock `cutoff` on the calendar day `day` in loc -- a repeated
// (autumn) wall clock resolved to its EARLIER instant, a spring-gap wall clock where time.Date normalises it.
//
// IT IS internal/domain/tap's wallClockOn ON A Date, decision for decision (ADR 0032 §A.3), because the tap's
// business day must not move when it starts calling this package (M17-28 choice 6: "bayt bayt aynı").
//
// THE EARLIER INSTANT, EXPLICITLY. time.Date returns one instant for a wall clock that happens twice and the
// Go documentation does not promise which (measured in the tap package's pins: the later). The two instants
// straddle the start of t's zone period: the earlier one lies in the PREVIOUS period, at wall − (that
// period's offset). So when t's period began less than 12 h before t (a DST step is at most 2 h --
// Antarctica/Troll -- and transitions are months apart), that instant is computed and taken if its own wall
// clock really is the target. A wall clock in a spring GAP has no instant at all; no candidate passes the
// check and t -- time.Date's normalisation -- stands.
func wallClockOn(day Date, cutoff time.Duration, loc *time.Location) time.Time {
	day = fromNumber(day.number())
	hh := int(cutoff / time.Hour)
	mm := int(cutoff % time.Hour / time.Minute)
	ss := int(cutoff % time.Minute / time.Second)
	ns := int(cutoff % time.Second)
	t := time.Date(day.Year, day.Month, day.Day, hh, mm, ss, ns, loc)
	if start, _ := t.ZoneBounds(); !start.IsZero() && t.Sub(start) < 12*time.Hour {
		_, before := start.Add(-time.Nanosecond).Zone()
		wall := time.Date(day.Year, day.Month, day.Day, hh, mm, ss, ns, time.UTC) // the wall clock read as UTC
		if u := wall.Add(-time.Duration(before) * time.Second); u.Before(start) && sameWall(u.In(loc), wall) {
			return u
		}
	}
	return t
}

// sameWall reports whether local's wall clock (date and time of day) is wall's, read as UTC.
func sameWall(local, wall time.Time) bool {
	ly, lm, ld := local.Date()
	wy, wm, wd := wall.Date()
	return ly == wy && lm == wm && ld == wd && timeOfDay(local) == timeOfDay(wall)
}

// timeOfDay is t's wall clock as the offset from its local midnight.
func timeOfDay(t time.Time) time.Duration {
	return time.Duration(t.Hour())*time.Hour + time.Duration(t.Minute())*time.Minute +
		time.Duration(t.Second())*time.Second + time.Duration(t.Nanosecond())
}
