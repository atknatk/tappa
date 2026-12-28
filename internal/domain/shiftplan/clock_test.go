package shiftplan

import (
	"errors"
	"strings"
	"testing"
)

// TestParseClock pins SH-01 and the boundary's refusals: HH:MM reads to minutes after midnight, and anything
// malformed is an error with a zero Clock -- the source's "malformed -> 0" is its NaN guard, Tappa refuses at
// the boundary (CLAUDE.md §7) -- and the error does not echo the input.
func TestParseClock(t *testing.T) {
	tests := []struct {
		name      string
		valid     []string
		want      []Clock
		malformed []string
	}{
		{
			name:      "SH-01 parsing",
			valid:     []string{"00:00", "08:30", "13:45", "23:59"},
			want:      []Clock{0, 510, 825, 1439},
			malformed: []string{"abc", "", "12"},
		},
		{
			name: "card: anything but two digits, a colon and two digits in range is refused",
			malformed: []string{"24:00", "12:60", "9:00", "09:5", "+1:00", "-0:00", " 9:00", "09.00", "0900 ",
				"09:00:00", "0a:00", "09:a0", "\uff11\uff12:00"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for i, in := range tt.valid {
				got, err := ParseClock(in)
				if err != nil || got != tt.want[i] {
					t.Errorf("ParseClock(%q) = %d, %v; want %d", in, got, err, tt.want[i])
				}
				if s := got.String(); s != in {
					t.Errorf("Clock(%d).String() = %q; want %q", got, s, in)
				}
			}
			for _, in := range tt.malformed {
				got, err := ParseClock(in)
				if !errors.Is(err, ErrNotAClock) || got != 0 {
					t.Errorf("ParseClock(%q) = %d, %v; want 0, ErrNotAClock", in, got, err)
				}
				if err != nil && in != "" && strings.Contains(err.Error(), in) {
					t.Errorf("ParseClock(%q)'s error echoes the input: %q", in, err)
				}
			}
		})
	}
}

// TestClockAt pins the database reader's constructor: 0 to 1439 are times of day, the rest is refused.
func TestClockAt(t *testing.T) {
	tests := []struct {
		name   string
		minute int
		want   Clock
		ok     bool
	}{
		{name: "card: midnight", minute: 0, want: 0, ok: true},
		{name: "card: the last minute", minute: 1439, want: 1439, ok: true},
		{name: "card: 24:00 is not a time of day", minute: 1440},
		{name: "card: a negative minute", minute: -1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ClockAt(tt.minute)
			if tt.ok != (err == nil) || got != tt.want || (err != nil && !errors.Is(err, ErrNotAClock)) {
				t.Errorf("ClockAt(%d) = %d, %v; want %d, ok %v", tt.minute, got, err, tt.want, tt.ok)
			}
		})
	}
	if s := Clock(1440).String(); s != "" {
		t.Errorf("Clock(1440).String() = %q; want \"\"", s)
	}
	if (Shift{Start: 0, End: 1440}).Valid() || (Shift{Start: -1, End: 0}).Valid() || !(Shift{Start: 0, End: 1439}).Valid() {
		t.Error("Shift.Valid must hold exactly when both ends are times of day")
	}
}

// TestShift_Minutes pins SH-02...SH-06: a slice's gross length (no break), +1440 past midnight, 00:00 as the
// end of the day, no rounding at 23:59, and 0 for start = end; and its span on its own day's minute line.
func TestShift_Minutes(t *testing.T) {
	type part struct {
		shift   string
		minutes int64
		through int64
	}
	tests := []struct {
		name  string
		parts []part
	}{
		{name: "SH-02 day shifts", parts: []part{
			{"09:00-17:00", 480, 1020}, {"06:00-14:30", 510, 870}, {"10:45-11:15", 30, 675},
		}},
		{name: "SH-03 overnight shifts", parts: []part{
			{"22:00-06:00", 480, 1800}, {"16:30-00:30", 480, 1470}, {"22:00-02:00", 240, 1560},
		}},
		{name: "SH-04 ending at midnight", parts: []part{
			{"16:00-00:00", 480, 1440}, {"20:00-00:00", 240, 1440},
		}},
		{name: "SH-05 ending at 23:59", parts: []part{
			{"18:00-23:59", 359, 1439},
		}},
		{name: "SH-06 zero length", parts: []part{
			{"09:15-09:15", 0, 555},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, p := range tt.parts {
				s := slice(p.shift)
				if got := s.Minutes(); got != p.minutes {
					t.Errorf("%s: Minutes() = %d; want %d", p.shift, got, p.minutes)
				}
				if from, through := s.Span(); from != int64(s.Start) || through != p.through {
					t.Errorf("%s: Span() = [%d, %d]; want [%d, %d]", p.shift, from, through, s.Start, p.through)
				}
			}
		})
	}
}

// TestOverlaps pins SH-07...SH-11: the boundary is inside (touching slices clash, sharing 0 minutes), and only
// the same date's minute line is compared -- a night slice's tail is not laid over the next day's morning.
func TestOverlaps(t *testing.T) {
	type part struct {
		a, b    string
		clash   bool
		minutes int64
	}
	tests := []struct {
		name  string
		parts []part
	}{
		{name: "SH-07 overlap minutes on the same day", parts: []part{
			{"09:00-14:00", "12:00-17:00", true, 120},
			{"08:00-18:00", "10:00-14:00", true, 240},
			{"09:00-12:00", "13:00-17:00", false, 0},
			{"09:00-12:00", "12:00-15:00", true, 0},
		}},
		{name: "SH-08 back-to-back", parts: []part{
			{"10:00-17:00", "17:00-23:00", true, 0},
		}},
		{name: "SH-09 a real gap", parts: []part{
			{"10:00-16:00", "17:00-23:00", false, 0},
		}},
		{name: "SH-10 partial overlap or containment", parts: []part{
			{"09:00-14:00", "12:00-17:00", true, 120},
			{"08:00-18:00", "10:00-14:00", true, 240},
		}},
		{name: "SH-11 overnight shift", parts: []part{
			{"20:00-02:00", "22:00-23:00", true, 60},
			{"20:00-02:00", "03:00-05:00", false, 0},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, p := range tt.parts {
				a, b := slice(p.a), slice(p.b)
				// Both orders: the relation is symmetric.
				for _, pair := range [][2]Shift{{a, b}, {b, a}} {
					if got := Overlaps(pair[0], pair[1]); got != p.clash {
						t.Errorf("Overlaps(%s, %s) = %v; want %v", pair[0].Start, pair[1].Start, got, p.clash)
					}
					if got := OverlapMinutes(pair[0], pair[1]); got != p.minutes {
						t.Errorf("OverlapMinutes(%s, %s) = %d; want %d", pair[0].Start, pair[1].Start, got, p.minutes)
					}
				}
			}
		})
	}
	// SH-11's "why": 20:00-02:00 is [1200, 1560], and 03:00 stays 180 -- it is not moved to the next day.
	if from, through := slice("20:00-02:00").Span(); from != 1200 || through != 1560 {
		t.Errorf("SH-11: 20:00-02:00 spans [%d, %d]; want [1200, 1560]", from, through)
	}
	if from, through := slice("03:00-05:00").Span(); from != 180 || through != 300 {
		t.Errorf("SH-11: 03:00-05:00 spans [%d, %d]; want [180, 300]", from, through)
	}
}

// TestFirstOverlap pins the write path's first question: do one write's slices clash with each other?
func TestFirstOverlap(t *testing.T) {
	tests := []struct {
		name     string
		segments []Planned
		i, j     int
		ok       bool
	}{
		{name: "card: SH-14's shape, two split slices that overlap", segments: []Planned{
			planned("2026-06-01", "10:00-15:00", branchA), planned("2026-06-01", "14:00-18:00", branchA),
		}, i: 0, j: 1, ok: true},
		{name: "card: SH-08's back-to-back slices of one write clash", segments: []Planned{
			planned("2026-06-01", "08:00-09:00", branchA), planned("2026-06-01", "10:00-17:00", branchA),
			planned("2026-06-01", "17:00-23:00", branchA),
		}, i: 1, j: 2, ok: true},
		{name: "card: the same hours on two dates are not a clash", segments: []Planned{
			planned("2026-06-01", "10:00-15:00", branchA), planned("2026-06-02", "10:00-15:00", branchA),
		}},
		{name: "card: a split with a real gap is not a clash", segments: []Planned{
			planned("2026-06-01", "10:00-14:00", branchA), planned("2026-06-01", "18:00-21:00", branchA),
		}},
		{name: "card choice: Monday 22:00-02:00 and Tuesday 01:00-05:00 do not clash", segments: []Planned{
			planned("2026-06-01", "22:00-02:00", branchA), planned("2026-06-02", "01:00-05:00", branchA),
		}},
		{name: "card: the units of one write are not read", segments: []Planned{
			planned("2026-06-01", "10:00-15:00", branchA), planned("2026-06-01", "14:00-18:00", branchB),
		}, i: 0, j: 1, ok: true},
		{name: "card: one slice and none", segments: []Planned{planned("2026-06-01", "10:00-15:00", branchA)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			i, j, ok := FirstOverlap(tt.segments)
			if i != tt.i || j != tt.j || ok != tt.ok {
				t.Errorf("FirstOverlap = %d, %d, %v; want %d, %d, %v", i, j, ok, tt.i, tt.j, tt.ok)
			}
		})
	}
	if i, j, ok := FirstOverlap(nil); i != 0 || j != 0 || ok {
		t.Errorf("FirstOverlap(nil) = %d, %d, %v; want 0, 0, false", i, j, ok)
	}
}

// TestClash pins the write path's second question: does a new slice clash with the person's row at another
// unit on the same date?
func TestClash(t *testing.T) {
	tests := []struct {
		name     string
		slice    Planned
		existing []Planned
		j        int
		ok       bool
	}{
		{name: "card: SH-12's shape, back-to-back with another unit",
			slice:    planned("2026-06-01", "10:00-17:00", branchB),
			existing: []Planned{planned("2026-06-01", "17:00-23:00", branchA)}, j: 0, ok: true},
		{name: "card: SH-13's shape, a real gap to another unit",
			slice:    planned("2026-06-01", "10:00-16:00", branchB),
			existing: []Planned{planned("2026-06-01", "17:00-23:00", branchA)}},
		{name: "card: SH-15's shape, the slice's own unit is replaced, never a clash",
			slice:    planned("2026-06-01", "09:00-17:00", branchA),
			existing: []Planned{planned("2026-06-01", "08:00-16:00", branchA)}},
		{name: "card choice: another date is never compared",
			slice:    planned("2026-06-02", "01:00-05:00", branchA),
			existing: []Planned{planned("2026-06-01", "22:00-02:00", branchB)}},
		{name: "card: another unit's same hours on another date are not a clash",
			slice:    planned("2026-06-02", "10:00-15:00", branchA),
			existing: []Planned{planned("2026-06-01", "10:00-15:00", branchB)}},
		{name: "card: the first clashing row is named",
			slice: planned("2026-06-01", "12:00-14:00", branchA),
			existing: []Planned{
				planned("2026-06-02", "12:00-14:00", branchB),
				planned("2026-06-01", "15:00-16:00", branchB),
				planned("2026-06-01", "13:00-15:00", branchA),
				planned("2026-06-01", "13:00-18:00", branchC),
				planned("2026-06-01", "11:00-12:00", branchB),
			}, j: 3, ok: true},
		{name: "card: no existing row", slice: planned("2026-06-01", "12:00-14:00", branchA)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			j, ok := Clash(tt.slice, tt.existing)
			if j != tt.j || ok != tt.ok {
				t.Errorf("Clash = %d, %v; want %d, %v", j, ok, tt.j, tt.ok)
			}
		})
	}
}
