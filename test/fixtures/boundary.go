package fixtures

// boundary.go -- some tests read "today", "this week" or "this month" twice: once themselves, once through product code
// that reads its own clock. They cannot pin the instant, so they stay clear of the edge instead: when an edge of the
// named kind is closer than the test's own named runtime bound, the test first waits until just past it. Then the
// whole test runs inside one day, week or month of every zone it names, at a cost of at most that bound, and only on a
// run that starts that close to an edge.
//
// A zone whose daylight-saving change falls at midnight (America/Havana) has a missing or doubled 00:00 that
// NextBoundary does not model; none of the zones the callers name (Europe/Malta and fixed offsets) has one.

import (
	"fmt"
	"time"
)

// Boundary is a local calendar edge.
type Boundary int

const (
	// Midnight is the next local 00:00.
	Midnight Boundary = iota
	// Monday is the next local Monday 00:00, the start of the work week.
	Monday
	// MonthStart is the next local first of a month, 00:00.
	MonthStart
)

// NextBoundary is the first edge of kind b strictly after now, in zone.
func NextBoundary(b Boundary, now time.Time, zone *time.Location) time.Time {
	l := now.In(zone)
	y, m, d := l.Date()
	switch b {
	case Monday:
		// Sunday is 0: one day to Monday; Monday itself is a week away.
		days := (8 - int(l.Weekday())) % 7
		if days == 0 {
			days = 7
		}
		return time.Date(y, m, d+days, 0, 0, 0, 0, zone)
	case MonthStart:
		return time.Date(y, m+1, 1, 0, 0, 0, 0, zone)
	default:
		return time.Date(y, m, d+1, 0, 0, 0, 0, zone)
	}
}

// ClearOf is how long to wait at now so that no zone's next edge of kind b lies within runtime: zero when every edge is
// at least runtime away, else a second past the farthest edge that is not.
func ClearOf(b Boundary, now time.Time, runtime time.Duration, zones ...*time.Location) time.Duration {
	var wait time.Duration
	for _, z := range zones {
		if left := NextBoundary(b, now, z).Sub(now); left < runtime && left+time.Second > wait {
			wait = left + time.Second
		}
	}
	return wait
}

// maxStayClear is the longest runtime StayClearOf takes: an hour, far below the day between two midnights, and far above
// any test that reads the calendar twice.
const maxStayClear = time.Hour

// StayClearOf waits until no zone's next edge of kind b lies within runtime and returns how long it waited. runtime is
// the caller's named bound on how long its test reads the calendar; it must comfortably exceed the test's own runtime.
func StayClearOf(b Boundary, runtime time.Duration, zones ...*time.Location) time.Duration {
	return stayClear(b, runtime, time.Now, time.Sleep, zones...)
}

// stayClear asks ClearOf again after every sleep, because a sleep that clears one zone's edge can carry a second zone's
// edge, at first just outside runtime, inside it. It ends: a zone whose edge was cleared has its next one a day or more
// away, so each round clears at least one zone that a later round cannot bring back, and there are at most len(zones)
// rounds -- provided runtime is shorter than the shortest period between two edges (a day; 23 hours on a spring-forward
// day), or a wait past one edge lands inside the runtime of the next and the loop never ends. maxStayClear bounds it well
// below that, and a runtime past it is a caller's mistake, named.
func stayClear(b Boundary, runtime time.Duration, now func() time.Time, sleep func(time.Duration), zones ...*time.Location) time.Duration {
	if runtime > maxStayClear {
		panic(fmt.Sprintf("fixtures: StayClearOf's runtime %v is over %v: no wait can clear an edge that close to the next", runtime, maxStayClear))
	}
	var waited time.Duration
	for {
		wait := ClearOf(b, now(), runtime, zones...)
		if wait == 0 {
			return waited
		}
		sleep(wait)
		waited += wait
	}
}
