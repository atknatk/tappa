package leaverules

import (
	"slices"
	"testing"
	"time"

	"github.com/atknatk/tappa/internal/domain/workweek"
)

// workingDays is Monday to Saturday for the given weeks from a Monday: Sundays left unmarked.
func workingDays(from string, weeks int) []workweek.Date {
	var out []workweek.Date
	for _, d := range run(from, weeks*7) {
		if d.Weekday() != time.Sunday {
			out = append(out, d)
		}
	}
	return out
}

func reversed(ds []workweek.Date) []workweek.Date {
	out := slices.Clone(ds)
	slices.Reverse(out)
	return out
}

// TestTiers is PAGES §D.9's tier table (LL-01…07) plus the card's 29 February case: tiers derived from the
// sorted, deduplicated days, never stored.
func TestTiers(t *testing.T) {
	tests := []struct {
		name  string
		code  Code
		days  []workweek.Date
		tiers map[string]Tier
		// counts, when set, is the number of Full, Half and None days.
		counts *[3]int
	}{
		{
			name:   "LL-01 sick tiers over 60 days",
			code:   Sick,
			days:   run("2026-01-01", 60),
			counts: &[3]int{15, 36, 9},
		},
		{
			name:  "LL-02 sick boundaries 15/16 and 51/52",
			code:  Sick,
			days:  run("2026-01-01", 60),
			tiers: map[string]Tier{"2026-01-15": Full, "2026-01-16": Half, "2026-02-20": Half, "2026-02-21": None},
		},
		{
			name:  "LL-03 (a) order: 16 days given in reverse",
			code:  Sick,
			days:  reversed(run("2026-01-01", 16)),
			tiers: map[string]Tier{"2026-01-01": Full, "2026-01-16": Half},
		},
		{
			name:   "LL-03 (b) a repeated date counts once",
			code:   Sick,
			days:   dates("2026-03-01", "2026-03-01", "2026-03-02"),
			counts: &[3]int{2, 0, 0},
		},
		{
			name:   "LL-04 year reset mid-illness",
			code:   Sick,
			days:   run("2026-12-20", 20),
			tiers:  map[string]Tier{"2026-12-31": Full, "2027-01-01": Full, "2027-01-08": Full},
			counts: &[3]int{20, 0, 0},
		},
		{
			name:  "LL-05 maternity span is 98 calendar days",
			code:  Maternity,
			days:  run("2026-03-02", 100),
			tiers: map[string]Tier{"2026-03-02": Full, "2026-06-07": Full, "2026-06-08": None},
		},
		{
			name:  "LL-06 maternity working days only do not stretch it",
			code:  Maternity,
			days:  workingDays("2026-03-02", 16),
			tiers: map[string]Tier{"2026-06-06": Full, "2026-06-08": None},
		},
		{
			name:  "LL-07 (a) maternity: the day before the anniversary is in the gap",
			code:  Maternity,
			days:  dates("2026-03-02", "2027-03-01"),
			tiers: map[string]Tier{"2026-03-02": Full, "2027-03-01": None},
		},
		{
			name:  "LL-07 (b) maternity: the anniversary opens a new episode",
			code:  Maternity,
			days:  dates("2026-03-02", "2027-03-02"),
			tiers: map[string]Tier{"2026-03-02": Full, "2027-03-02": Full},
		},
		{
			name:  "card: an episode opened on 29 February renews on 1 March",
			code:  Maternity,
			days:  dates("2028-02-29", "2029-02-28", "2029-03-01"),
			tiers: map[string]Tier{"2028-02-29": Full, "2029-02-28": None, "2029-03-01": Full},
		},
		{
			name: "unlimited code has no tiers",
			code: Annual,
			days: run("2026-01-01", 3),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			limit := PresetTypes().Config(tt.code).Limit()
			got := Tiers(tt.code, limit, tt.days)
			if PeriodOf(tt.code) == NoLimit {
				if got != nil {
					t.Fatalf("Tiers(%s) = %v; want nil", tt.code, got)
				}
				return
			}
			byDay := make(map[workweek.Date]Tier, len(got))
			var counts [3]int
			for i, dt := range got {
				if i > 0 && !got[i-1].Day.Before(dt.Day) {
					t.Fatalf("Tiers out of order or repeated at %s", dt.Day)
				}
				byDay[dt.Day] = dt.Tier
				counts[dt.Tier-1]++
			}
			for d, want := range tt.tiers {
				if byDay[day(d)] != want {
					t.Errorf("%s tier = %v; want %v", d, byDay[day(d)], want)
				}
			}
			if tt.counts != nil && counts != *tt.counts {
				t.Errorf("full/half/none = %v; want %v", counts, *tt.counts)
			}
		})
	}
}

func TestTiers_ThePeriodStart(t *testing.T) {
	got := Tiers(Maternity, maternityLimit, dates("2026-03-02", "2026-09-01", "2027-03-02"))
	want := []DayTier{
		{Day: day("2026-03-02"), Tier: Full, PeriodStart: day("2026-03-02")},
		{Day: day("2026-09-01"), Tier: None, PeriodStart: day("2026-03-02")},
		{Day: day("2027-03-02"), Tier: Full, PeriodStart: day("2027-03-02")},
	}
	if !slices.Equal(got, want) {
		t.Errorf("maternity = %v; want %v", got, want)
	}
	got = Tiers(Sick, sickLimit, dates("2026-12-31", "2027-01-01"))
	want = []DayTier{
		{Day: day("2026-12-31"), Tier: Full, PeriodStart: day("2026-01-01")},
		{Day: day("2027-01-01"), Tier: Full, PeriodStart: day("2027-01-01")},
	}
	if !slices.Equal(got, want) {
		t.Errorf("sick = %v; want %v", got, want)
	}
	// A maternity type with a half-pay tier: full, then half CALENDAR days, then none.
	got = Tiers(Maternity, Limit{Full: 2, Half: 1}, run("2026-03-02", 4))
	if tiers := []Tier{got[0].Tier, got[1].Tier, got[2].Tier, got[3].Tier}; !slices.Equal(tiers, []Tier{Full, Full, Half, None}) {
		t.Errorf("maternity 2+1 = %v; want full, full, half, none", tiers)
	}
}

// TestUsage is PAGES §D.9's usage table (LL-08…11): the usage answer for a day, from every marked day.
func TestUsage(t *testing.T) {
	tests := []struct {
		name   string
		code   Code
		marked []workweek.Date
		ask    string
		check  func(t *testing.T, u Usage)
	}{
		{
			name:   "LL-08 usage summary",
			code:   Sick,
			marked: run("2026-01-01", 15),
			ask:    "2026-06-01",
			check: func(t *testing.T, u Usage) {
				want := Usage{Code: Sick, FullUsed: 15, NextTier: Half, PeriodStart: day("2026-01-01"), PeriodEnd: day("2026-12-31")}
				if u != want {
					t.Errorf("usage = %+v; want %+v", u, want)
				}
			},
		},
		{
			name:   "LL-09 a backdated full-pay day that pushes a later day past the limit is blocked",
			code:   Sick,
			marked: run("2026-02-01", 51),
			ask:    "2026-01-05",
			check: func(t *testing.T, u Usage) {
				if u.NextTier != Full || !u.Blocked {
					t.Errorf("NextTier %v, Blocked %v; want Full, true", u.NextTier, u.Blocked)
				}
			},
		},
		{
			name:   "LL-10 (a) a day already marked is not counted twice",
			code:   Sick,
			marked: run("2026-01-01", 53),
			ask:    "2026-01-05",
			check: func(t *testing.T, u Usage) {
				if u.Blocked {
					t.Error("Blocked; re-reading a marked day must not block")
				}
			},
		},
		{
			name:   "LL-10 (b) the marked day keeps its own tier",
			code:   Sick,
			marked: run("2026-01-01", 15),
			ask:    "2026-01-15",
			check: func(t *testing.T, u Usage) {
				if u.FullUsed != 15 || u.NextTier != Full || u.Blocked {
					t.Errorf("FullUsed %d, NextTier %v, Blocked %v; want 15, Full, false", u.FullUsed, u.NextTier, u.Blocked)
				}
			},
		},
		{
			name:   "LL-11 (a) other years are ignored",
			code:   Sick,
			marked: run("2025-01-01", 51),
			ask:    "2026-06-01",
			check: func(t *testing.T, u Usage) {
				if u.FullUsed != 0 || u.HalfUsed != 0 || u.NextTier != Full || u.Blocked {
					t.Errorf("usage = %+v; want nothing used, Full, not blocked", u)
				}
			},
		},
		{
			name:   "LL-11 (b) days outside any view window still tier the asked day",
			code:   Sick,
			marked: run("2026-01-01", 51),
			ask:    "2026-06-01",
			check: func(t *testing.T, u Usage) {
				if u.FullUsed != 15 || u.HalfUsed != 36 || u.NextTier != None || !u.Blocked {
					t.Errorf("usage = %+v; want 15 full, 36 half, None, blocked", u)
				}
			},
		},
		{
			name:   "LL-11 (c) maternity period and tier inside the episode",
			code:   Maternity,
			marked: dates("2026-03-02"),
			ask:    "2026-04-01",
			check: func(t *testing.T, u Usage) {
				if u.PeriodStart != day("2026-03-02") || u.PeriodEnd != day("2026-06-07") || u.NextTier != Full || u.Blocked {
					t.Errorf("usage = %+v; want 2026-03-02…2026-06-07, Full, not blocked", u)
				}
				if u.FullUsed != 1 {
					t.Errorf("FullUsed = %d; want 1", u.FullUsed)
				}
			},
		},
		{
			name:   "LL-11 (d) maternity: the gap between episodes is unpaid",
			code:   Maternity,
			marked: dates("2026-03-02"),
			ask:    "2026-09-01",
			check: func(t *testing.T, u Usage) {
				if u.NextTier != None || !u.Blocked || u.PeriodStart != day("2026-03-02") {
					t.Errorf("usage = %+v; want None, blocked, the 2026-03-02 episode", u)
				}
			},
		},
		{
			name: "LL-11 (e) maternity: the first day opens the period",
			code: Maternity,
			ask:  "2026-03-02",
			check: func(t *testing.T, u Usage) {
				if u.PeriodStart != day("2026-03-02") || u.NextTier != Full || u.Blocked || u.FullUsed != 0 {
					t.Errorf("usage = %+v; want a period from 2026-03-02, Full, nothing used", u)
				}
			},
		},
		{
			name:   "LL-11 (f) maternity: a day before the episode would move its start",
			code:   Maternity,
			marked: run("2026-03-02", 98),
			ask:    "2026-03-01",
			check: func(t *testing.T, u Usage) {
				if !u.Blocked {
					t.Errorf("usage = %+v; want blocked", u)
				}
			},
		},
		{
			name: "an unlimited code has only its code",
			code: Annual,
			ask:  "2026-03-02",
			check: func(t *testing.T, u Usage) {
				if u != (Usage{Code: Annual}) {
					t.Errorf("usage = %+v; want only the code", u)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.check(t, UsageOn(tt.code, PresetTypes().Config(tt.code).Limit(), tt.marked, day(tt.ask)))
		})
	}
}

func TestBlocks(t *testing.T) {
	tests := []struct {
		name   string
		code   Code
		marked []workweek.Date
		adding []workweek.Date
		want   bool
	}{
		{"half pay is not blocked (LG-04)", Sick, run("2026-01-01", 20), dates("2026-03-01"), false},
		{"two days, the second past the limit", Sick, run("2026-01-01", 50), dates("2026-03-01", "2026-03-02"), true},
		{"only marked days never block (LL-10)", Sick, run("2026-01-01", 60), dates("2026-01-05", "2026-02-25"), false},
		{"nothing to add", Sick, run("2026-01-01", 60), nil, false},
		{"maternity: a day before the start moves the episode (LL-11 (f))", Maternity, dates("2026-03-02"), dates("2026-02-01"), true},
		{"maternity: a year or more before opens its own episode", Maternity, dates("2026-03-02"), dates("2025-03-01"), false},
		{"maternity: inside the paid span", Maternity, dates("2026-03-02"), dates("2026-05-01"), false},
		{"maternity: a new episode after the anniversary (LL-07 (b))", Maternity, dates("2026-03-02"), dates("2027-03-02"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Blocks(tt.code, PresetTypes().Config(tt.code).Limit(), tt.marked, tt.adding); got != tt.want {
				t.Errorf("Blocks = %v; want %v", got, tt.want)
			}
		})
	}
}

// TestPunchedDays_Q92a is Q92 (a), user decision 2026-12-21: a leave day with a countable punch consumes no
// allowance and no tier, and does not push a later day up a tier. The record stays live.
func TestPunchedDays_Q92a(t *testing.T) {
	t.Run("Q92a sick day with a punch: FullUsed one less, the next day one tier back", func(t *testing.T) {
		records := []Record{rec(Sick, Approved, "2026-01-01", "2026-01-15")}
		plain := UsageOn(Sick, sickLimit, Marked(Sick, Actual, records, nil), day("2026-01-16"))
		with := UsageOn(Sick, sickLimit, Marked(Sick, Actual, records, dates("2026-01-03")), day("2026-01-16"))
		if plain.FullUsed != 15 || plain.NextTier != Half {
			t.Fatalf("without a punch = %+v; want 15 full, next Half", plain)
		}
		if with.FullUsed != 14 || with.NextTier != Full {
			t.Errorf("with a punch on 01-03 = %+v; want 14 full, next Full", with)
		}
		if ActiveOn(records, day("2026-01-03")) != Sick {
			t.Error("the punched day's record is no longer live; Q92 (a) keeps it")
		}
	})
	t.Run("Q92a annual day with a punch: used one less", func(t *testing.T) {
		records := []Record{rec(Annual, Approved, "2026-04-06", "2026-04-08")}
		if got := AnnualFor(2026, FullTime, nil, 14, records, nil).Used; got != 3 {
			t.Fatalf("used without a punch = %d; want 3", got)
		}
		if got := AnnualFor(2026, FullTime, nil, 14, records, dates("2026-04-07")).Used; got != 2 {
			t.Errorf("used with a punch on 04-07 = %d; want 2", got)
		}
	})
	t.Run("Q92a maternity day with a punch does not count", func(t *testing.T) {
		records := []Record{rec(Maternity, Approved, "2026-03-02", "2026-03-05")}
		u := UsageOn(Maternity, maternityLimit, Marked(Maternity, Actual, records, dates("2026-03-04")), day("2026-03-06"))
		if u.FullUsed != 3 {
			t.Errorf("FullUsed = %d; want 3", u.FullUsed)
		}
	})
	t.Run("Q92a a punch on a day without leave changes nothing", func(t *testing.T) {
		records := []Record{rec(Sick, Approved, "2026-01-01", "2026-01-15")}
		u := UsageOn(Sick, sickLimit, Marked(Sick, Actual, records, dates("2026-02-10")), day("2026-01-16"))
		if u.FullUsed != 15 || u.NextTier != Half {
			t.Errorf("usage = %+v; want 15 full, next Half", u)
		}
	})
	t.Run("Q92a the punched set is the reader's: a pending flag is simply not passed", func(t *testing.T) {
		// M17-27's countable set leaves a pending flag out; the package counts what it is given, so a day whose
		// only punch is a pending flag arrives without a punch and counts.
		records := []Record{rec(Sick, Approved, "2026-01-01", "2026-01-15")}
		if u := UsageOn(Sick, sickLimit, Marked(Sick, Actual, records, nil), day("2026-01-16")); u.FullUsed != 15 {
			t.Errorf("FullUsed = %d; want 15", u.FullUsed)
		}
	})
}

// TestRestDayInSickness_Q93a is Q93 (a), user decision 2026-12-21: every marked sick day counts toward the
// tier, an unplanned Sunday included; no plan is read.
func TestRestDayInSickness_Q93a(t *testing.T) {
	// 2026-01-04 is a Sunday with no shift planned anywhere; it is marked, so it counts and pushes 01-16 to Half.
	marked := Marked(Sick, Planning, []Record{rec(Sick, Approved, "2026-01-01", "2026-01-15")}, nil)
	if day("2026-01-04").Weekday() != time.Sunday {
		t.Fatal("2026-01-04 is not a Sunday; the case has gone blind")
	}
	u := UsageOn(Sick, sickLimit, marked, day("2026-01-16"))
	if u.FullUsed != 15 || u.NextTier != Half {
		t.Errorf("Q93a unplanned Sunday counts: usage = %+v; want 15 full, next Half", u)
	}
}
