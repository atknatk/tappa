package workweek

import (
	"fmt"
	"testing"
	"time"
)

// every is a CutoffOf that answers cut for every day.
func every(cut time.Duration) CutoffOf {
	return func(Date) (time.Duration, bool) { return cut, true }
}

// except is a CutoffOf that answers cut for every day and other for the days named.
func except(cut time.Duration, other map[string]time.Duration) CutoffOf {
	return func(d Date) (time.Duration, bool) {
		if v, ok := other[d.String()]; ok {
			return v, true
		}
		return cut, true
	}
}

func hm(h, m int) time.Duration { return time.Duration(h)*time.Hour + time.Duration(m)*time.Minute }

// local is a wall clock "2006-01-02 15:04" read in loc (the vectors are written as the tenant reads them).
func local(t *testing.T, s string, loc *time.Location) time.Time {
	t.Helper()
	v, err := time.ParseInLocation("2006-01-02 15:04", s, loc)
	if err != nil {
		t.Fatalf("parse %q: %v", s, err)
	}
	return v
}

// TestBusinessDayAt_TheBucketingVectors is PAGES §D.1's BD-01 .. BD-05 (HR-REF §4.3.1: the punch is compared with
// its OWN calendar day's cutoff, and the compare is "<", so the cutoff minute opens the new day), plus the
// minute-resolution case the hour-only reference cannot write (05:30; ADR 0052 K2 keeps minutes, Q67). The
// zone is Malta's in June (no DST step near), and each row also checks the window's two wall clocks.
func TestBusinessDayAt_TheBucketingVectors(t *testing.T) {
	t.Parallel()
	malta := zone(t, "Europe/Malta")
	tests := []struct {
		name    string
		cutoff  time.Duration
		at      string
		wantDay string
	}{
		{"BD-01_just_after_rollover", hm(6, 0), "2026-05-28 06:30", "2026-05-28"},
		{"BD-02_late_evening", hm(6, 0), "2026-05-28 23:30", "2026-05-28"},
		{"BD-03_after_midnight_is_the_day_before", hm(6, 0), "2026-05-29 02:00", "2026-05-28"},
		{"BD-04_the_minute_before_the_cutoff", hm(6, 0), "2026-05-29 05:59", "2026-05-28"},
		{"BD-04_the_cutoff_minute_opens_the_new_day", hm(6, 0), "2026-05-29 06:00", "2026-05-29"},
		{"BD-05_evening_cutoff_before", hm(18, 0), "2026-05-28 17:00", "2026-05-27"},
		{"BD-05_evening_cutoff_at", hm(18, 0), "2026-05-28 18:00", "2026-05-28"},
		{"minute_cutoff_0530_the_minute_before", hm(5, 30), "2026-05-29 05:29", "2026-05-28"},
		{"minute_cutoff_0530_at", hm(5, 30), "2026-05-29 05:30", "2026-05-29"},
		{"midnight_cutoff_is_the_calendar_day", 0, "2026-05-29 00:00", "2026-05-29"},
	}
	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			b, ok := BusinessDayAt(local(t, tc.at, malta), malta, every(tc.cutoff))
			if !ok {
				t.Fatal("not ok")
			}
			if b.Day != day(tc.wantDay) {
				t.Fatalf("Day = %s, want %s", b.Day, tc.wantDay)
			}
			wantStart := time.Date(b.Day.Year, b.Day.Month, b.Day.Day, 0, 0, 0, 0, malta).Add(tc.cutoff)
			next := b.Day.AddDays(1)
			wantEnd := time.Date(next.Year, next.Month, next.Day, 0, 0, 0, 0, malta).Add(tc.cutoff)
			if !b.Start.Equal(wantStart) || !b.End.Equal(wantEnd) {
				t.Errorf("window = [%s, %s), want [%s, %s)", b.Start, b.End, wantStart, wantEnd)
			}
			if b.Start.Location() != time.UTC || b.End.Location() != time.UTC {
				t.Errorf("window is in %v / %v, want UTC (CLAUDE.md §6)", b.Start.Location(), b.End.Location())
			}
		})
	}
}

// TestBusinessDayAt_AChangingCutoffMakesTheWindowNot24Hours: business day D is [D @ H(D), D+1 @ H(D+1)) (HR-REF
// §4.3.1), so with H(D) = 00:00 and H(D+1) = 23:00 it is 47 hours long and D+1's 10:00 is still D. ADR 0032
// §A.3's "Next = S(start + 26 h)" would land 26 hours in -- inside D itself -- and cut the day in two; the row
// measures that the rule is not used (the mutation that re-buckets start + 26 h fails it). H(D) = 23:59 and
// H(D+1) = 00:00 make a one-minute day.
func TestBusinessDayAt_AChangingCutoffMakesTheWindowNot24Hours(t *testing.T) {
	t.Parallel()
	malta := zone(t, "Europe/Malta")

	wide := except(0, map[string]time.Duration{"2026-06-11": hm(23, 0)})
	b, ok := BusinessDayAt(local(t, "2026-06-11 10:00", malta), malta, wide)
	if !ok || b.Day != day("2026-06-10") {
		t.Fatalf("D+1 10:00 = %s, %v; want 2026-06-10", b.Day, ok)
	}
	if !b.Start.Equal(local(t, "2026-06-10 00:00", malta)) || !b.End.Equal(local(t, "2026-06-11 23:00", malta)) {
		t.Fatalf("window = [%s, %s), want [06-10 00:00, 06-11 23:00) local", b.Start, b.End)
	}
	if got := b.End.Sub(b.Start); got != 47*time.Hour {
		t.Errorf("window is %v, want 47h", got)
	}
	if plus26, _ := BusinessDayAt(b.Start.Add(26*time.Hour), malta, wide); plus26.Day != b.Day {
		t.Errorf("start + 26 h is in %s, want %s: the +26 h rule would end the day there", plus26.Day, b.Day)
	}
	if at, _ := BusinessDayAt(b.End, malta, wide); at.Day != day("2026-06-11") || !at.Start.Equal(b.End) {
		t.Errorf("End is in %s starting %s, want 2026-06-11 starting at End", at.Day, at.Start)
	}

	narrow := except(0, map[string]time.Duration{"2026-06-10": hm(23, 59)})
	n, ok := BusinessDayAt(local(t, "2026-06-10 23:59", malta), malta, narrow)
	if !ok || n.Day != day("2026-06-10") || n.End.Sub(n.Start) != time.Minute {
		t.Errorf("23:59 = %s [%s, %s), %v; want 2026-06-10, one minute long", n.Day, n.Start, n.End, ok)
	}
	if before, _ := BusinessDayAt(local(t, "2026-06-10 23:58", malta), malta, narrow); before.Day != day("2026-06-09") ||
		!before.End.Equal(n.Start) {
		t.Errorf("23:58 = %s ending %s; want 2026-06-09 ending at 23:59", before.Day, before.End)
	}
}

// TestBusinessDayAt_TheDSTEdgesOfAChangingCutoff pins the instants where a changing cutoff meets a DST step
// (M17-28 Tuzaklar: "kenar bir vakayla sabitlenir"):
//
//   - Santiago, 2025-09-07: the clocks jump from 00:00 −04 to 01:00 −03, and a 00:00 cutoff on 09-07 normalises
//     back to 09-06 23:00 −04 (the instant ADR 0032 §A.3 pins for the constant cutoff). With 23:30 on every other
//     day, 09-06's own cutoff (23:30 −04) comes AFTER 09-07's start: 09-06 holds no instant, 09-05 ends where
//     09-07 starts, and 09-07 runs to 09-08 23:30 −03. The one place "the latest day" and the calendar reading
//     differ (BusinessDayAt's comment); every instant still has exactly one business day.
//   - Malta, autumn 2026-10-25: a 02:30 cutoff on the fall-back day happens twice and starts the day at the
//     EARLIER instant (00:30Z); the day before (05:00) ends there.
//   - Malta, spring 2027-03-28: a 02:30 cutoff on the spring-forward day does not exist and lands where
//     time.Date normalises it (01:30Z, 03:30 CEST), as the constant-cutoff pin does.
func TestBusinessDayAt_TheDSTEdgesOfAChangingCutoff(t *testing.T) {
	t.Parallel()
	santiago := except(hm(23, 30), map[string]time.Duration{"2025-09-07": 0})
	maltaAutumn := except(hm(5, 0), map[string]time.Duration{"2026-10-25": hm(2, 30)})
	maltaSpring := except(hm(5, 0), map[string]time.Duration{"2027-03-28": hm(2, 30)})
	tests := []struct {
		name       string
		zone       string
		cutoffOf   CutoffOf
		at         string
		day        string
		start, end string
	}{
		{"santiago_the_day_before_ends_at_the_gap_days_start", "America/Santiago", santiago, "2025-09-07T02:59:00Z", "2025-09-05", "2025-09-06T03:30:00Z", "2025-09-07T03:00:00Z"},
		{"santiago_the_gap_day_starts_at_2300_minus_04", "America/Santiago", santiago, "2025-09-07T03:00:00Z", "2025-09-07", "2025-09-07T03:00:00Z", "2025-09-09T02:30:00Z"},
		{"santiago_0906s_own_cutoff_is_inside_0907", "America/Santiago", santiago, "2025-09-07T03:30:00Z", "2025-09-07", "2025-09-07T03:00:00Z", "2025-09-09T02:30:00Z"},
		{"santiago_the_gap_day_runs_to_0908_2330", "America/Santiago", santiago, "2025-09-09T02:29:00Z", "2025-09-07", "2025-09-07T03:00:00Z", "2025-09-09T02:30:00Z"},
		{"malta_autumn_0230_minute_before", "Europe/Malta", maltaAutumn, "2026-10-25T00:29:00Z", "2026-10-24", "2026-10-24T03:00:00Z", "2026-10-25T00:30:00Z"},
		{"malta_autumn_0230_earlier_instant", "Europe/Malta", maltaAutumn, "2026-10-25T00:30:00Z", "2026-10-25", "2026-10-25T00:30:00Z", "2026-10-26T04:00:00Z"},
		{"malta_autumn_the_long_day_ends_at_0500_cet", "Europe/Malta", maltaAutumn, "2026-10-26T03:59:00Z", "2026-10-25", "2026-10-25T00:30:00Z", "2026-10-26T04:00:00Z"},
		{"malta_spring_0230_minute_before", "Europe/Malta", maltaSpring, "2027-03-28T01:29:00Z", "2027-03-27", "2027-03-27T04:00:00Z", "2027-03-28T01:30:00Z"},
		{"malta_spring_0230_missing", "Europe/Malta", maltaSpring, "2027-03-28T01:30:00Z", "2027-03-28", "2027-03-28T01:30:00Z", "2027-03-29T03:00:00Z"},
	}
	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			b, ok := BusinessDayAt(instant(tc.at), zone(t, tc.zone), tc.cutoffOf)
			if !ok || b.Day != day(tc.day) || !b.Start.Equal(instant(tc.start)) || !b.End.Equal(instant(tc.end)) {
				t.Fatalf("got %s [%s, %s), %v; want %s [%s, %s)", b.Day, b.Start.Format(time.RFC3339),
					b.End.Format(time.RFC3339), ok, tc.day, tc.start, tc.end)
			}
		})
	}
}

// TestBusinessDayAt_AConstantCutoffKeepsTheTapsPinnedInstants: with one cutoff for every day this function is
// ADR 0032 §A.3's algorithm, unchanged (M17-28 choice 6 -- the tap's business day is byte-identical once it calls
// here). The rows are internal/domain/tap's TestDecide_BusinessDayPinsTheMeasuredInstants, S and Next as Start
// and End.
func TestBusinessDayAt_AConstantCutoffKeepsTheTapsPinnedInstants(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		zone     string
		cutoff   time.Duration
		at       string
		wantS    string
		wantNext string
	}{
		{"santiago_midnight_gap_d_plus_one", "America/Santiago", 0, "2025-09-07T03:00:00Z", "2025-09-07T03:00:00Z", "2025-09-08T03:00:00Z"},
		{"santiago_one_minute_before", "America/Santiago", 0, "2025-09-07T02:59:00Z", "2025-09-06T04:00:00Z", "2025-09-07T03:00:00Z"},
		{"havana_midnight_gap_d_plus_one", "America/Havana", 0, "2025-03-09T04:00:00Z", "2025-03-09T04:00:00Z", "2025-03-10T04:00:00Z"},
		{"malta_autumn_0500_long_day_before", "Europe/Malta", 5 * time.Hour, "2026-10-25T03:59:00Z", "2026-10-24T03:00:00Z", "2026-10-25T04:00:00Z"},
		{"malta_autumn_0500", "Europe/Malta", 5 * time.Hour, "2026-10-25T10:00:00Z", "2026-10-25T04:00:00Z", "2026-10-26T04:00:00Z"},
		{"malta_autumn_0230_earlier_instant", "Europe/Malta", hm(2, 30), "2026-10-25T00:45:00Z", "2026-10-25T00:30:00Z", "2026-10-26T01:30:00Z"},
		{"malta_autumn_0230_just_before", "Europe/Malta", hm(2, 30), "2026-10-25T00:29:00Z", "2026-10-24T00:30:00Z", "2026-10-25T00:30:00Z"},
		{"malta_autumn_0200_earlier_instant", "Europe/Malta", 2 * time.Hour, "2026-10-25T00:30:00Z", "2026-10-25T00:00:00Z", "2026-10-26T01:00:00Z"},
		{"lord_howe_autumn_0145_earlier_instant", "Australia/Lord_Howe", hm(1, 45), "2025-04-05T15:00:00Z", "2025-04-05T14:45:00Z", "2025-04-06T15:15:00Z"},
		{"lord_howe_autumn_0145_just_before", "Australia/Lord_Howe", hm(1, 45), "2025-04-05T14:44:00Z", "2025-04-04T14:45:00Z", "2025-04-05T14:45:00Z"},
		{"malta_spring_0500_short_day_before", "Europe/Malta", 5 * time.Hour, "2027-03-28T02:59:00Z", "2027-03-27T04:00:00Z", "2027-03-28T03:00:00Z"},
		{"malta_spring_0500", "Europe/Malta", 5 * time.Hour, "2027-03-28T10:00:00Z", "2027-03-28T03:00:00Z", "2027-03-29T03:00:00Z"},
		{"malta_spring_0230_missing", "Europe/Malta", hm(2, 30), "2027-03-28T01:30:00Z", "2027-03-28T01:30:00Z", "2027-03-29T00:30:00Z"},
		{"malta_spring_0230_just_before", "Europe/Malta", hm(2, 30), "2027-03-28T01:29:00Z", "2027-03-27T01:30:00Z", "2027-03-28T01:30:00Z"},
	}
	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			b, ok := BusinessDayAt(instant(tc.at), zone(t, tc.zone), every(tc.cutoff))
			if !ok || !b.Start.Equal(instant(tc.wantS)) || !b.End.Equal(instant(tc.wantNext)) {
				t.Fatalf("got [%s, %s), %v; want [%s, %s)", b.Start.Format(time.RFC3339), b.End.Format(time.RFC3339),
					ok, tc.wantS, tc.wantNext)
			}
		})
	}
}

// TestBusinessDayAt_EveryInstantHasOneBusinessDay is the property sweep, with the cutoff CHANGING from day to day
// (a deterministic 15-minute pattern over [00:00, 24:00)) and constant, in the zones whose DST broke earlier
// algorithms (ADR 0032 §A.3's list, shortened) and a fixed-offset zone: on a 5-minute grid over every UTC day
// within four days of an offset change in 2025-2027 and the first of every month,
//
//	Start ≤ at < End              the instant is inside its own business day
//	Day is monotone in at         a later instant never has an earlier day
//	Start's answer is the same    the start is a fixed point
//	End's answer starts at End    the windows tile the line: no gap, no overlap
//	the calendar reading holds    where the zone has one offset from d − 1 to d + 2, Day is localDate if the
//	                              local time ≥ H(localDate), else localDate − 1 (HR-REF §4.3.1)
func TestBusinessDayAt_EveryInstantHasOneBusinessDay(t *testing.T) {
	t.Parallel()
	changing := func(d Date) (time.Duration, bool) {
		return time.Duration(floorMod(d.number()*37, 96)) * 15 * time.Minute, true
	}
	patterns := []struct {
		name string
		f    CutoffOf
	}{{"changing", changing}, {"constant_0500", every(hm(5, 0))}, {"constant_0000", every(0)}}
	// Beirut's spring gap and autumn repeat both sit at midnight; Casablanca leaves its +01:00 for Ramadan, two
	// transitions a year at 03:00/02:00 that move with the lunar calendar.
	zones := []string{"Europe/Malta", "America/Santiago", "America/Havana", "Australia/Lord_Howe",
		"Antarctica/Troll", "Pacific/Chatham", "Asia/Beirut", "Africa/Casablanca", "Fixed/+0545"}
	from := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2028, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, name := range zones {
		name := name
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var loc *time.Location
			if name == "Fixed/+0545" {
				loc = time.FixedZone("+0545", 5*3600+45*60)
			} else {
				loc = zone(t, name)
			}
			days := dstSweepDays(loc, from, to)
			for _, p := range patterns {
				violations := map[string]int{}
				first := map[string]string{}
				fail := func(what string, at time.Time, b BusinessDay) {
					violations[what]++
					if _, seen := first[what]; !seen {
						first[what] = fmt.Sprintf("at %s: %s [%s, %s)", at.In(loc).Format("2006-01-02 15:04 -07"),
							b.Day, b.Start.In(loc).Format("01-02 15:04 -07"), b.End.In(loc).Format("01-02 15:04 -07"))
					}
				}
				var prev Date
				points := 0
				for _, d0 := range days {
					for at := d0; at.Before(d0.Add(24 * time.Hour)); at = at.Add(5 * time.Minute) {
						points++
						b, ok := BusinessDayAt(at, loc, p.f)
						if !ok {
							fail("no business day", at, b)
							continue
						}
						if b.Start.After(at) || !at.Before(b.End) {
							fail("at outside [Start, End)", at, b)
						}
						if !prev.Zero() && b.Day.Before(prev) {
							fail("Day not monotone", at, b)
						}
						prev = b.Day
						if s, _ := BusinessDayAt(b.Start, loc, p.f); s.Day != b.Day || !s.Start.Equal(b.Start) || !s.End.Equal(b.End) {
							fail("Start's answer differs", at, b)
						}
						if e, _ := BusinessDayAt(b.End, loc, p.f); !e.Start.Equal(b.End) {
							fail("End's answer does not start at End", at, b)
						}
						if oneOffset(at, loc) {
							ld := DateIn(at, loc)
							h, _ := p.f(ld)
							want := ld
							if timeOfDay(at.In(loc)) < h {
								want = ld.AddDays(-1)
							}
							if b.Day != want {
								fail("calendar reading differs", at, b)
							}
						}
					}
					prev = Date{} // the swept days are not contiguous
				}
				for what, n := range violations {
					t.Errorf("%s/%s: %d violations of %q; first: %s", name, p.name, n, what, first[what])
				}
				if points == 0 {
					t.Fatal("the sweep checked nothing")
				}
			}
		})
	}
}

// oneOffset reports whether loc has one UTC offset from two days before at to two days after it -- where the
// calendar reading of HR-REF §4.3.1 and the instant reading must agree to the minute.
func oneOffset(at time.Time, loc *time.Location) bool {
	start, end := at.In(loc).ZoneBounds()
	return (start.IsZero() || at.Sub(start) > 48*time.Hour) && (end.IsZero() || end.Sub(at) > 72*time.Hour)
}

// dstSweepDays is the UTC days within four days of one of loc's offset changes in [from, to), and the first day
// of every month as the ordinary-day control.
func dstSweepDays(loc *time.Location, from, to time.Time) []time.Time {
	var changes []time.Time
	for t := from; ; {
		_, end := t.In(loc).ZoneBounds()
		if end.IsZero() || !end.Before(to) {
			break
		}
		changes = append(changes, end)
		t = end
	}
	var days []time.Time
	for d := from; d.Before(to); d = d.Add(24 * time.Hour) {
		keep := d.Day() == 1
		for _, c := range changes {
			if x := c.Sub(d); x > -4*24*time.Hour && x < 4*24*time.Hour {
				keep = true
				break
			}
		}
		if keep {
			days = append(days, d)
		}
	}
	return days
}

// TestBusinessDayAt_AsksOnlyTheDaysItDependsOn: the answer reads d − 1 .. d + 3 at most, and a day it does not
// depend on cannot take it away -- a broken cutoff three days off leaves today's business day; a broken cutoff
// on the day itself, or on the next day, is no business day (never a guessed one).
func TestBusinessDayAt_AsksOnlyTheDaysItDependsOn(t *testing.T) {
	t.Parallel()
	malta := zone(t, "Europe/Malta")
	broken := func(bad string) CutoffOf {
		return func(d Date) (time.Duration, bool) {
			if d.String() == bad {
				return 0, false
			}
			return hm(5, 0), true
		}
	}
	tests := []struct {
		name   string
		at     string
		bad    string
		wantOK bool
		asked  []string
	}{
		{"after_the_cutoff_reads_d_to_d_plus_2", "2026-06-10 09:00", "", true, []string{"2026-06-10", "2026-06-11", "2026-06-12"}},
		{"before_the_cutoff_reads_d_minus_1_to_d_plus_1", "2026-06-10 04:00", "", true, []string{"2026-06-09", "2026-06-10", "2026-06-11"}},
		{"a_broken_day_it_does_not_read_is_harmless", "2026-06-10 09:00", "2026-06-09", true, nil},
		{"a_broken_day_three_off_is_harmless", "2026-06-10 04:00", "2026-06-13", true, nil},
		{"a_broken_own_day_is_no_business_day", "2026-06-10 09:00", "2026-06-10", false, nil},
		{"a_broken_next_day_is_no_business_day", "2026-06-10 09:00", "2026-06-11", false, nil},
		{"a_broken_day_after_next_is_no_business_day", "2026-06-10 09:00", "2026-06-12", false, nil},
	}
	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			asked := map[string]bool{}
			f := broken(tc.bad)
			_, ok := BusinessDayAt(local(t, tc.at, malta), malta, func(d Date) (time.Duration, bool) {
				asked[d.String()] = true
				return f(d)
			})
			if ok != tc.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tc.wantOK)
			}
			if tc.asked != nil {
				if len(asked) != len(tc.asked) {
					t.Errorf("asked %v, want %v", asked, tc.asked)
				}
				for _, d := range tc.asked {
					if !asked[d] {
						t.Errorf("did not ask %s (asked %v)", d, asked)
					}
				}
			}
		})
	}
}

// TestBusinessDayAt_AnUnresolvableInputIsNoBusinessDay: no zone, no cutoff function, a cutoff outside [0, 24h)
// -- no business day, never UTC and never a guessed 05:00 (ADR 0032 §A.3; checkin.go's fail-soft).
func TestBusinessDayAt_AnUnresolvableInputIsNoBusinessDay(t *testing.T) {
	t.Parallel()
	malta := zone(t, "Europe/Malta")
	at := instant("2026-07-27T09:00:00Z")
	tests := []struct {
		name string
		loc  *time.Location
		f    CutoffOf
	}{
		{"nil_zone", nil, every(hm(5, 0))},
		{"nil_cutoff_function", malta, nil},
		{"cutoff_24h", malta, every(24 * time.Hour)},
		{"cutoff_negative", malta, every(-time.Minute)},
		{"cutoff_unresolved", malta, func(Date) (time.Duration, bool) { return hm(5, 0), false }},
	}
	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if b, ok := BusinessDayAt(at, tc.loc, tc.f); ok || b != (BusinessDay{}) {
				t.Errorf("got %+v, %v; want the zero BusinessDay, not ok", b, ok)
			}
		})
	}
}
