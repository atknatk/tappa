package leaverules

import (
	"slices"
	"time"

	"github.com/atknatk/tappa/internal/domain/workweek"
)

// Tier is what a marked sick or maternity day pays.
type Tier uint8

const (
	// Full is full pay.
	Full Tier = iota + 1
	// Half is half pay: still allowed (LG-04).
	Half
	// None is past the limit: unpaid, and a write that adds one is blocked.
	None
)

// Limit is a limited type's two numbers (M17-20's leave_types row): full-pay days, then half-pay days. For sick
// they are marked days in the year; for maternity they are CALENDAR days from the episode's first day.
type Limit struct {
	Full, Half int
}

// DayTier is one marked day's tier, and the first day of the period it was counted in.
type DayTier struct {
	Day         workweek.Date
	Tier        Tier
	PeriodStart workweek.Date
}

// Tiers derives every marked day's tier from ALL the marked days (HR-REF §3.2.3, §3.4/2): sorted and
// deduplicated, so the order the days come in and a repeated day change nothing (LL-03). Nothing is stored;
// a backdated day or a cancelled one re-tiers every later day on the next read (LL-09). There is no window:
// a day's tier depends on every earlier day of its period, so clipping to what a screen shows is wrong (§3.4/4).
//
//   - Sick (CalendarYear): the year's days in date order -- the first limit.Full are Full, the next limit.Half
//     Half, the rest None; the count restarts on 1 January, even mid-illness (LL-01, LL-02, LL-04).
//   - Maternity (Episode): the first marked day opens an episode. Its first limit.Full CALENDAR days are Full,
//     the next limit.Half Half -- marking only working days does not stretch it (LL-05, LL-06). Days after
//     that and before the first day's anniversary are None; the anniversary or later opens a new episode
//     (LL-07). An episode opened on 29 February renews on 1 March, as time.Date normalises the date (a card
//     choice; the reference does not say).
//
// PUNCHED DAYS AND THE EPISODE (Q92 (a)): the caller leaves punched days out (Marked), so they are not here.
// A punch on maternity's FIRST marked day therefore moves the episode one day later -- read as "the leave
// started the next day" -- and its paid span ends a day later too. A punched day in the middle only drops
// that day: the span is counted in calendar days from the first day, so it is not extended.
//
// A code without a tiered limit has no tiers (nil).
func Tiers(code Code, limit Limit, marked []workweek.Date) []DayTier {
	ds := sortedUnique(marked)
	switch PeriodOf(code) {
	case CalendarYear:
		out := make([]DayTier, 0, len(ds))
		year, n := 0, 0
		for i, d := range ds {
			if i == 0 || d.Year != year {
				year, n = d.Year, 0
			}
			n++
			tier := None
			switch {
			case n <= limit.Full:
				tier = Full
			case n <= limit.Full+limit.Half:
				tier = Half
			}
			out = append(out, DayTier{Day: d, Tier: tier, PeriodStart: yearStart(d.Year)})
		}
		return out
	case Episode:
		out := make([]DayTier, 0, len(ds))
		var first workweek.Date
		for i, d := range ds {
			if i == 0 || !d.Before(anniversary(first)) {
				first = d
			}
			tier := None
			switch {
			case !d.After(first.AddDays(limit.Full - 1)):
				tier = Full
			case !d.After(paidEnd(first, limit)):
				tier = Half
			}
			out = append(out, DayTier{Day: d, Tier: tier, PeriodStart: first})
		}
		return out
	}
	return nil
}

// Usage is a limited type's state for one day, the reference's usage answer (HR-REF §3.2.3).
type Usage struct {
	Code Code
	// FullUsed, HalfUsed and NoneUsed count the marked days of the day's period by tier. The asked day is not
	// among them unless it is already marked (LL-10 (b)).
	FullUsed, HalfUsed, NoneUsed int
	// NextTier is the tier the day takes among the marked days -- its own tier if it is already marked.
	NextTier Tier
	// Blocked is THE question the gate and the server ask: does marking the day add a day past the limit
	// (Blocks)? It is not NextTier == None: a backdated day can land Full itself and still push a later day
	// out (LL-09, LG-05 (c)). Half pay is not blocked (LG-04).
	Blocked bool
	// PeriodStart and PeriodEnd bound the period: the calendar year for sick; for maternity the episode's
	// first day and its last paid day -- the badge's "until" (LL-11 (c)).
	PeriodStart, PeriodEnd workweek.Date
}

// UsageOn is the code's usage for day, from the marked days (Marked) -- all of them, never a window. A code
// without a tiered limit answers a Usage with only its Code.
func UsageOn(code Code, limit Limit, marked []workweek.Date, day workweek.Date) Usage {
	u := Usage{Code: code}
	period := PeriodOf(code)
	if period != CalendarYear && period != Episode {
		return u
	}
	var at DayTier
	for _, t := range Tiers(code, limit, append(slices.Clone(marked), day)) {
		if t.Day.Compare(day) == 0 {
			at = t
			break
		}
	}
	u.NextTier = at.Tier
	u.Blocked = Blocks(code, limit, marked, []workweek.Date{day})

	// stop is the first day after the period's counting window.
	var stop workweek.Date
	if period == CalendarYear {
		u.PeriodStart, u.PeriodEnd = yearStart(day.Year), workweek.Date{Year: day.Year, Month: time.December, Day: 31}
		stop = yearStart(day.Year + 1)
	} else {
		u.PeriodStart, u.PeriodEnd = at.PeriodStart, paidEnd(at.PeriodStart, limit)
		stop = anniversary(at.PeriodStart)
	}
	for _, t := range Tiers(code, limit, marked) {
		if t.Day.Before(u.PeriodStart) || !t.Day.Before(stop) {
			continue
		}
		switch t.Tier {
		case Full:
			u.FullUsed++
		case Half:
			u.HalfUsed++
		case None:
			u.NoneUsed++
		}
	}
	return u
}

// Blocks reports whether marking the adding days is refused by the limit (HR-REF §3.2.3's blocking rule): it
// adds a day past the limit -- more None days with them than without -- wherever that day falls, the added
// day or a later one it pushes out (LL-09). A day already marked is not counted twice: re-asking only marked
// days never blocks (LL-10).
//
// MATERNITY: a day dated before an episode's first day would move the start of that episode, so an add that
// changes the episode any marked day belongs to is blocked too (LL-11 (f)). A day a full year or more before
// opens its own episode and moves nothing.
func Blocks(code Code, limit Limit, marked, adding []workweek.Date) bool {
	base := Tiers(code, limit, marked)
	have := make(map[workweek.Date]bool, len(base))
	for _, t := range base {
		have[t.Day] = true
	}
	fresh := false
	for _, d := range adding {
		if !have[d] {
			fresh = true
			break
		}
	}
	if !fresh {
		return false
	}
	with := Tiers(code, limit, append(slices.Clone(marked), adding...))
	if nones(with) > nones(base) {
		return true
	}
	if PeriodOf(code) == Episode {
		start := make(map[workweek.Date]workweek.Date, len(with))
		for _, t := range with {
			start[t.Day] = t.PeriodStart
		}
		for _, t := range base {
			if start[t.Day] != t.PeriodStart {
				return true
			}
		}
	}
	return false
}

func nones(ts []DayTier) int {
	n := 0
	for _, t := range ts {
		if t.Tier == None {
			n++
		}
	}
	return n
}

func sortedUnique(ds []workweek.Date) []workweek.Date {
	out := slices.Clone(ds)
	slices.SortFunc(out, workweek.Date.Compare)
	return slices.CompactFunc(out, func(a, b workweek.Date) bool { return a.Compare(b) == 0 })
}

func yearStart(year int) workweek.Date { return workweek.Date{Year: year, Month: time.January, Day: 1} }

// anniversary is the day a year after d, normalised: 29 February's is 1 March.
func anniversary(d workweek.Date) workweek.Date {
	return workweek.Date{Year: d.Year + 1, Month: d.Month, Day: d.Day}.AddDays(0)
}

// paidEnd is an episode's last paid day: full then half calendar days from its first day.
func paidEnd(first workweek.Date, limit Limit) workweek.Date {
	return first.AddDays(limit.Full + limit.Half - 1)
}
