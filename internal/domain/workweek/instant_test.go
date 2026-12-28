package workweek

import (
	"testing"
	"time"
)

// TestInstantAt_TheWallClockRules pins M17-44 choice 14's instants with literal expectations (Kabul 3): the spring gap
// maps to the transition, the autumn repeat to the earlier instant, an ordinary day to its one instant, minute 0 to
// StartOfDay and 1440 to the next day's StartOfDay. Europe/Malta changes at 01:00 UTC on the last Sundays of March and
// October (2027-03-28: 02:00 CET -> 03:00 CEST; 2027-10-31: 03:00 CEST -> 02:00 CET). America/Havana skips its
// midnight (2026-03-08: 00:00 CST -> 01:00 CDT), so there the gap is the day's first hour.
func TestInstantAt_TheWallClockRules(t *testing.T) {
	malta, havana := zone(t, "Europe/Malta"), zone(t, "America/Havana")
	tests := []struct {
		name   string
		loc    *time.Location
		day    string
		minute int
		want   string
	}{
		{"spring gap 02:30 is the transition", malta, "2027-03-28", 150, "2027-03-28T01:00:00Z"},
		{"spring gap 02:00 is the transition", malta, "2027-03-28", 120, "2027-03-28T01:00:00Z"},
		{"the last minute before the spring gap", malta, "2027-03-28", 119, "2027-03-28T00:59:00Z"},
		{"03:00 after the spring gap is the transition too", malta, "2027-03-28", 180, "2027-03-28T01:00:00Z"},
		{"autumn repeat 02:30 is the earlier instant", malta, "2027-10-31", 150, "2027-10-31T00:30:00Z"},
		{"autumn repeat 02:00 is the earlier instant", malta, "2027-10-31", 120, "2027-10-31T00:00:00Z"},
		{"before the autumn repeat", malta, "2027-10-31", 90, "2027-10-30T23:30:00Z"},
		{"after the autumn repeat", malta, "2027-10-31", 210, "2027-10-31T02:30:00Z"},
		{"an ordinary summer day", malta, "2027-06-15", 540, "2027-06-15T07:00:00Z"},
		{"an ordinary winter evening", malta, "2027-01-12", 1320, "2027-01-12T21:00:00Z"},
		{"midnight is the day's start", malta, "2027-06-15", 0, "2027-06-14T22:00:00Z"},
		{"1440 is the next day's start", malta, "2027-06-15", 1440, "2027-06-15T22:00:00Z"},
		{"1440 the night before the spring gap", malta, "2027-03-27", 1440, "2027-03-27T23:00:00Z"},
		{"1440 the night before the autumn repeat", malta, "2027-10-30", 1440, "2027-10-30T22:00:00Z"},
		{"a skipped midnight is the transition", havana, "2026-03-08", 0, "2026-03-08T05:00:00Z"},
		{"a wall clock in a skipped first hour is the transition", havana, "2026-03-08", 30, "2026-03-08T05:00:00Z"},
		{"the first wall clock after a skipped midnight", havana, "2026-03-08", 60, "2026-03-08T05:00:00Z"},
		{"a minute past 1440 carries into the next day", malta, "2027-06-15", 1500, "2027-06-15T23:00:00Z"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := InstantAt(day(tc.day), tc.minute, tc.loc)
			if want := instant(tc.want); !got.Equal(want) {
				t.Fatalf("InstantAt(%s, %d, %s) = %s, want %s", tc.day, tc.minute, tc.loc, got.UTC().Format(time.RFC3339), tc.want)
			}
		})
	}
}

// TestInstantAt_ASliceInTheGapIsZeroOrShort names choice 14's spring cost with the card's two slices: 02:00-02:30 is
// wholly in Malta's gap and lasts 0; 01:30-02:30 enters it and lasts 30 minutes, not 60.
func TestInstantAt_ASliceInTheGapIsZeroOrShort(t *testing.T) {
	malta := zone(t, "Europe/Malta")
	d := day("2027-03-28")
	if got := InstantAt(d, 150, malta).Sub(InstantAt(d, 120, malta)); got != 0 {
		t.Errorf("02:00-02:30 in the gap lasts %v, want 0", got)
	}
	if got := InstantAt(d, 150, malta).Sub(InstantAt(d, 90, malta)); got != 30*time.Minute {
		t.Errorf("01:30-02:30 into the gap lasts %v, want 30m", got)
	}
}

// TestInstantAt_EveryMinuteOfAYearIsMonotone: across a whole Malta year, minute by minute, the instant never runs
// backwards and its wall clock is the target's wherever the target exists -- so neither rule moves an ordinary minute.
func TestInstantAt_EveryMinuteOfAYearIsMonotone(t *testing.T) {
	malta := zone(t, "Europe/Malta")
	var last time.Time
	for d := day("2027-01-01"); d.Before(day("2028-01-01")); d = d.AddDays(1) {
		for m := 0; m < minutesPerDay; m++ {
			got := InstantAt(d, m, malta)
			if !last.IsZero() && got.Before(last) {
				t.Fatalf("%s minute %d: %s is before the previous minute's %s", d, m, got, last)
			}
			last = got
			local := got.In(malta)
			if DateIn(got, malta) == d && local.Hour()*60+local.Minute() != m && !(d == day("2027-03-28") && m >= 120 && m < 180) {
				t.Fatalf("%s minute %d: the instant's wall clock is %s", d, m, local.Format("15:04"))
			}
		}
	}
}
