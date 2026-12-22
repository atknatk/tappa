package manual

import (
	"errors"
	"testing"
	"time"

	"github.com/atknatk/tappa/internal/domain/workweek"
)

// cutoffs is a per-day day start: def on every day but the ones named.
func cutoffs(def time.Duration, on map[workweek.Date]time.Duration) workweek.CutoffOf {
	return func(d workweek.Date) (time.Duration, bool) {
		if c, ok := on[d]; ok {
			return c, true
		}
		return def, true
	}
}

func day(t *testing.T, s string) workweek.Date {
	t.Helper()
	d, err := workweek.ParseDate(s)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// TestWorkDayInstant_TheCardsCases is M17-30 choice 5's acceptance, in Europe/Malta: a clock before the day start
// is the next calendar day; the instant is read back into the work day; a day start that changed between the two
// days is ErrNotInWorkDay (422); a spring-gap clock is ErrNoSuchWallClock (400); an autumn clock is
// time.ParseInLocation's instant, the old form's.
func TestWorkDayInstant_TheCardsCases(t *testing.T) {
	malta, err := time.LoadLocation("Europe/Malta")
	if err != nil {
		t.Fatal(err)
	}
	five := 5 * time.Hour
	monday := day(t, "2026-11-02")
	tests := []struct {
		name    string
		day     workweek.Date
		clock   string
		cutoff  workweek.CutoffOf
		wantErr error
		want    string // the local wall clock written, "2006-01-02 15:04"
	}{
		{"a day clock is the work day's calendar day", monday, "09:00", cutoffs(five, nil), nil, "2026-11-02 09:00"},
		{"the day start itself opens the day", monday, "05:00", cutoffs(five, nil), nil, "2026-11-02 05:00"},
		{"a night clock before the start is the next calendar day (Mon 2 Nov, 02:30 -> Tue 3 Nov)", monday, "02:30", cutoffs(five, nil), nil, "2026-11-03 02:30"},
		{"one minute before the start is still the night", monday, "04:59", cutoffs(five, nil), nil, "2026-11-03 04:59"},
		{"the day start changed: Tuesday starts at 01:00, so 02:30 is Tuesday's", monday, "02:30",
			cutoffs(five, map[workweek.Date]time.Duration{day(t, "2026-11-03"): time.Hour}), ErrNotInWorkDay, ""},
		{"the spring gap: Sun 29 Mar 02:30 does not exist", day(t, "2026-03-28"), "02:30", cutoffs(five, nil), ErrNoSuchWallClock, ""},
		{"the hour after the gap exists", day(t, "2026-03-28"), "03:30", cutoffs(five, nil), nil, "2026-03-29 03:30"},
		{"a broken clock", monday, "2:30", cutoffs(five, nil), ErrNoSuchWallClock, ""},
		{"an hour past the day", monday, "25:00", cutoffs(five, nil), ErrNoSuchWallClock, ""},
		{"no day start", monday, "09:00", func(workweek.Date) (time.Duration, bool) { return 0, false }, ErrWorkDayUnresolved, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			at, err := WorkDayInstant(tc.day, tc.clock, malta, tc.cutoff)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if tc.wantErr != nil {
				return
			}
			if got := at.In(malta).Format("2006-01-02 15:04"); got != tc.want {
				t.Fatalf("instant %s, want %s", got, tc.want)
			}
			if at.Location() != time.UTC {
				t.Fatalf("instant in %v, want UTC (§6: one conversion, in the render layer)", at.Location())
			}
			bd, ok := workweek.BusinessDayAt(at, malta, tc.cutoff)
			if !ok || bd.Day != tc.day {
				t.Fatalf("read back into %v (ok %v), want %v", bd.Day, ok, tc.day)
			}
		})
	}

	// The autumn hour (Sun 25 Oct 2026, 02:00-03:00 twice): the instant is the old form's, time.ParseInLocation's.
	at, err := WorkDayInstant(day(t, "2026-10-24"), "02:30", malta, cutoffs(five, nil))
	if err != nil {
		t.Fatal(err)
	}
	old, err := time.ParseInLocation("2006-01-02 15:04", "2026-10-25 02:30", malta)
	if err != nil {
		t.Fatal(err)
	}
	if !at.Equal(old) {
		t.Fatalf("the autumn 02:30 is %v, the old form's is %v", at, old)
	}
}

// TestWallClock_SaysWhetherTheWallClockExists is the shared conversion: the instant is time.ParseInLocation's, and
// exists is false only in the spring gap.
func TestWallClock_SaysWhetherTheWallClockExists(t *testing.T) {
	malta, err := time.LoadLocation("Europe/Malta")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		date, clock string
		exists      bool
	}{
		{"2026-11-02", "09:00", true},
		{"2026-03-29", "01:59", true},
		{"2026-03-29", "02:30", false},
		{"2026-03-29", "03:00", true},
		{"2026-10-25", "02:30", true},
	} {
		at, exists, err := WallClock(tc.date, tc.clock, malta)
		if err != nil {
			t.Fatalf("%s %s: %v", tc.date, tc.clock, err)
		}
		want, _ := time.ParseInLocation("2006-01-02 15:04", tc.date+" "+tc.clock, malta)
		if !at.Equal(want) || exists != tc.exists {
			t.Errorf("%s %s: %v exists %v, want %v exists %v", tc.date, tc.clock, at, exists, want, tc.exists)
		}
	}
	if _, _, err := WallClock("2026-11-02", "09:00", nil); err == nil {
		t.Error("no zone is converted")
	}
	if _, _, err := WallClock("2026-11-02", "9h", malta); err == nil {
		t.Error("a broken clock is converted")
	}
}
