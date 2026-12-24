package workweek

import (
	"testing"
	"time"
)

// constantCutoff is every day's cutoff at h.
func constantCutoff(h time.Duration) CutoffOf {
	return func(Date) (time.Duration, bool) { return h, true }
}

// TestWeekOverAt (T5; (b) is the callers' rule): both rules at their edges in Europe/Malta, over the spring and autumn DST weeks --
// (a) at Monday 00:00, (b) at Monday's own cutoff -- and every case with no answer.
func TestWeekOverAt(t *testing.T) {
	malta := zone(t, "Europe/Malta")
	spring := WeekOf(Date{Year: 2026, Month: time.March, Day: 23})   // Sunday the 29th springs 02:00 -> 03:00
	autumn := WeekOf(Date{Year: 2026, Month: time.October, Day: 19}) // Sunday the 25th falls 03:00 -> 02:00
	five := constantCutoff(5 * time.Hour)
	// The autumn Monday's own cutoff is 08:00 (a one-day exception); every other day's is 05:00.
	mondayAt8 := func(d Date) (time.Duration, bool) {
		if d == autumn.Sunday().AddDays(1) {
			return 8 * time.Hour, true
		}
		return 5 * time.Hour, true
	}
	unresolvedOn := func(bad Date) CutoffOf {
		return func(d Date) (time.Duration, bool) { return 5 * time.Hour, d != bad }
	}
	tests := []struct {
		name     string
		week     Week
		rule     WeekOverRule
		now      string
		loc      *time.Location
		cutoffOf CutoffOf
		over, ok bool
	}{
		{"(a) spring: Sunday 23:59:59 CEST", spring, WeekOverCalendarSunday, "2026-03-29T21:59:59Z", malta, nil, false, true},
		{"(a) spring: Monday 00:00 CEST", spring, WeekOverCalendarSunday, "2026-03-29T22:00:00Z", malta, nil, true, true},
		{"(a) autumn: Sunday 23:59:59 CET", autumn, WeekOverCalendarSunday, "2026-10-25T22:59:59Z", malta, nil, false, true},
		{"(a) autumn: Monday 00:00 CET", autumn, WeekOverCalendarSunday, "2026-10-25T23:00:00Z", malta, nil, true, true},
		{"(a) reads no cutoff", autumn, WeekOverCalendarSunday, "2026-10-25T23:00:00Z", malta, unresolvedOn(autumn.Sunday().AddDays(1)), true, true},
		{"(b) spring: Monday 00:30, past (a), before the cutoff", spring, WeekOverSundayBusinessDay, "2026-03-29T22:30:00Z", malta, five, false, true},
		{"(b) spring: Monday 04:59:59 CEST", spring, WeekOverSundayBusinessDay, "2026-03-30T02:59:59Z", malta, five, false, true},
		{"(b) spring: Monday 05:00 CEST", spring, WeekOverSundayBusinessDay, "2026-03-30T03:00:00Z", malta, five, true, true},
		{"(b) autumn: Monday 04:59:59 CET", autumn, WeekOverSundayBusinessDay, "2026-10-26T03:59:59Z", malta, five, false, true},
		{"(b) autumn: Monday 05:00 CET", autumn, WeekOverSundayBusinessDay, "2026-10-26T04:00:00Z", malta, five, true, true},
		{"(b) Monday's own cutoff: 07:59:59", autumn, WeekOverSundayBusinessDay, "2026-10-26T06:59:59Z", malta, mondayAt8, false, true},
		{"(b) Monday's own cutoff: 08:00", autumn, WeekOverSundayBusinessDay, "2026-10-26T07:00:00Z", malta, mondayAt8, true, true},
		{"(b) a 00:00 cutoff is (a): before", spring, WeekOverSundayBusinessDay, "2026-03-29T21:59:59Z", malta, constantCutoff(0), false, true},
		{"(b) a 00:00 cutoff is (a): at", spring, WeekOverSundayBusinessDay, "2026-03-29T22:00:00Z", malta, constantCutoff(0), true, true},
		{"(b) Monday's cutoff unresolved", spring, WeekOverSundayBusinessDay, "2026-04-06T12:00:00Z", malta, unresolvedOn(spring.Sunday().AddDays(1)), false, false},
		{"(b) Tuesday's cutoff unresolved", spring, WeekOverSundayBusinessDay, "2026-04-06T12:00:00Z", malta, unresolvedOn(spring.Sunday().AddDays(2)), false, false},
		{"(b) no cutoffs", spring, WeekOverSundayBusinessDay, "2026-04-06T12:00:00Z", malta, nil, false, false},
		{"no rule", spring, WeekOverUnset, "2026-04-06T12:00:00Z", malta, five, false, false},
		{"a rule out of range", spring, WeekOverSundayBusinessDay + 1, "2026-04-06T12:00:00Z", malta, five, false, false},
		{"no zone", spring, WeekOverCalendarSunday, "2026-04-06T12:00:00Z", nil, five, false, false},
		{"a zero now", spring, WeekOverCalendarSunday, "", malta, five, false, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var now time.Time
			if tc.now != "" {
				now = instant(tc.now)
			}
			over, ok := tc.week.OverAt(tc.rule, now, tc.loc, tc.cutoffOf)
			if over != tc.over || ok != tc.ok {
				t.Errorf("OverAt = (%v, %v), want (%v, %v)", over, ok, tc.over, tc.ok)
			}
		})
	}
}

// TestWeekOverAt_IsBusinessDayAtsEnd: under (b) the week is over exactly when now's business day (BusinessDayAt) is
// after the Sunday -- swept every 10 minutes from the Sunday's 00:00 to the Tuesday's noon over DST weeks in Malta and
// Santiago, with early, midnight and late cutoffs. A second copy of the bucketing rule would drift here first.
func TestWeekOverAt_IsBusinessDayAtsEnd(t *testing.T) {
	for _, c := range []struct {
		zone string
		week Week
	}{
		{"Europe/Malta", WeekOf(Date{Year: 2026, Month: time.March, Day: 23})},
		{"Europe/Malta", WeekOf(Date{Year: 2026, Month: time.October, Day: 19})},
		{"America/Santiago", WeekOf(Date{Year: 2026, Month: time.April, Day: 1})},
		{"America/Santiago", WeekOf(Date{Year: 2026, Month: time.September, Day: 2})},
	} {
		loc := zone(t, c.zone)
		for _, cut := range []time.Duration{0, 5 * time.Hour, 23*time.Hour + 30*time.Minute} {
			cutoffOf := constantCutoff(cut)
			from := StartOfDay(c.week.Sunday(), loc)
			until := StartOfDay(c.week.Sunday().AddDays(2), loc).Add(12 * time.Hour)
			for now := from; now.Before(until); now = now.Add(10 * time.Minute) {
				over, ok := c.week.OverAt(WeekOverSundayBusinessDay, now, loc, cutoffOf)
				bd, bok := BusinessDayAt(now, loc, cutoffOf)
				if !ok || !bok {
					t.Fatalf("%s %v cutoff %v at %v: no answer (%v, %v)", c.zone, c.week, cut, now, ok, bok)
				}
				if want := bd.Day.After(c.week.Sunday()); over != want {
					t.Errorf("%s %v cutoff %v at %v: over %v, but the business day is %v", c.zone, c.week, cut, now, over, bd.Day)
				}
			}
		}
	}
}
