package fixtures

import (
	"testing"
	"time"
)

// TestNextBoundary_TheLocalEdges: the next midnight, Monday 00:00 and first of the month, each strictly after the
// instant and in the zone's own wall clock -- across a year's end, on the edge itself (the next one, a day, a week or a
// month on) and on a daylight-saving night (Malta's spring-forward Sunday has a 00:00).
func TestNextBoundary_TheLocalEdges(t *testing.T) {
	malta, err := time.LoadLocation("Europe/Malta")
	if err != nil {
		t.Fatal(err)
	}
	east := time.FixedZone("UTC+14", 14*3600)
	at := func(zone *time.Location, y int, m time.Month, d, hh, mm int) time.Time {
		return time.Date(y, m, d, hh, mm, 0, 0, zone)
	}
	tests := []struct {
		name string
		b    Boundary
		now  time.Time
		want time.Time
	}{
		{"a Wednesday afternoon's midnight", Midnight, at(malta, 2026, 12, 23, 15, 0), at(malta, 2026, 12, 24, 0, 0)},
		{"midnight itself is a day on", Midnight, at(malta, 2026, 12, 24, 0, 0), at(malta, 2026, 12, 25, 0, 0)},
		{"the spring-forward night's midnight", Midnight, at(malta, 2026, 3, 28, 23, 30), at(malta, 2026, 3, 29, 0, 0)},
		{"midnight in UTC+14, not UTC's", Midnight, time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC), at(east, 2026, 12, 24, 0, 0)},
		{"Sunday night's Monday", Monday, at(malta, 2026, 12, 27, 23, 59), at(malta, 2026, 12, 28, 0, 0)},
		{"a Wednesday's Monday", Monday, at(malta, 2026, 12, 23, 12, 0), at(malta, 2026, 12, 28, 0, 0)},
		{"Monday 00:00 itself is a week on", Monday, at(malta, 2026, 12, 28, 0, 0), at(malta, 2027, 1, 4, 0, 0)},
		{"December's month start", MonthStart, at(malta, 2026, 12, 31, 23, 59), at(malta, 2027, 1, 1, 0, 0)},
		{"the first itself is a month on", MonthStart, at(malta, 2026, 2, 1, 0, 0), at(malta, 2026, 3, 1, 0, 0)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := NextBoundary(tc.b, tc.now, tc.want.Location()); !got.Equal(tc.want) {
				t.Errorf("NextBoundary(%v) = %v, want %v", tc.now, got, tc.want)
			}
		})
	}
}

// TestClearOf_WaitsPastTheFarthestNearEdge: no wait when every zone's edge is at least the runtime away; a second past
// the edge when one is nearer; past the farther of two near edges when both are; and an edge exactly the runtime
// away is clear.
func TestClearOf_WaitsPastTheFarthestNearEdge(t *testing.T) {
	malta, err := time.LoadLocation("Europe/Malta")
	if err != nil {
		t.Fatal(err)
	}
	utc1 := time.FixedZone("UTC+1", 3600)
	base := time.Date(2026, 12, 23, 23, 58, 0, 0, malta) // two minutes before Malta's midnight (UTC+1 in winter)
	tests := []struct {
		name    string
		now     time.Time
		runtime time.Duration
		zones   []*time.Location
		want    time.Duration
	}{
		{"far from the edge", base.Add(-time.Hour), 2 * time.Minute, []*time.Location{malta}, 0},
		{"the edge exactly the runtime away", base, 2 * time.Minute, []*time.Location{malta}, 0},
		{"the edge inside the runtime", base, 3 * time.Minute, []*time.Location{malta}, 2*time.Minute + time.Second},
		{"two near edges, the farther one", base.Add(90 * time.Second), 3 * time.Minute,
			[]*time.Location{malta, time.FixedZone("UTC+0:59", 59*60)}, 90*time.Second + time.Second},
		{"one zone near, one far", base, 3 * time.Minute, []*time.Location{time.UTC, utc1}, 2*time.Minute + time.Second},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := ClearOf(Midnight, tc.now, tc.runtime, tc.zones...); got != tc.want {
				t.Errorf("ClearOf = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestStayClearOf_AsksAgainAfterEverySleep: one near edge is one sleep; when the sleep past zone A's edge (60 s off)
// carries zone B's edge (runtime + 10 s off) inside the runtime, a second sleep clears B too, and none is near after.
func TestStayClearOf_AsksAgainAfterEverySleep(t *testing.T) {
	const runtime = 2 * time.Minute
	start := time.Date(2026, 12, 23, 23, 59, 0, 0, time.UTC)                           // UTC's midnight 60 s off
	b := time.FixedZone("B", -int((runtime + 10*time.Second - time.Minute).Seconds())) // B's midnight runtime + 10 s off
	tests := []struct {
		name   string
		zones  []*time.Location
		sleeps []time.Duration
	}{
		{"no edge near", []*time.Location{time.FixedZone("far", 12*3600)}, nil},
		{"one near edge, one sleep", []*time.Location{time.UTC}, []time.Duration{61 * time.Second}},
		{"the sleep pulls the second zone's edge in", []*time.Location{time.UTC, b},
			[]time.Duration{61 * time.Second, 70 * time.Second}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			clock := start
			var slept []time.Duration
			got := stayClear(Midnight, runtime, func() time.Time { return clock }, func(d time.Duration) {
				slept = append(slept, d)
				clock = clock.Add(d)
			}, tc.zones...)
			var want time.Duration
			for _, d := range tc.sleeps {
				want += d
			}
			if got != want || len(slept) != len(tc.sleeps) {
				t.Fatalf("waited %v in sleeps %v, want %v in %v", got, slept, want, tc.sleeps)
			}
			for i := range slept {
				if slept[i] != tc.sleeps[i] {
					t.Errorf("sleep %d = %v, want %v", i, slept[i], tc.sleeps[i])
				}
			}
			for _, z := range tc.zones {
				if left := NextBoundary(Midnight, clock, z).Sub(clock); left < runtime {
					t.Errorf("%s's midnight %v off after the wait, inside %v", z, left, runtime)
				}
			}
		})
	}
}
