package tap

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/workweek"
)

// dated is a per-day cutoff: base on every day, except's values on their days.
func dated(base time.Duration, except map[string]time.Duration) workweek.CutoffOf {
	return func(day workweek.Date) (time.Duration, bool) {
		if v, ok := except[day.String()]; ok {
			return v, true
		}
		return base, true
	}
}

func maltaAt(t *testing.T, y int, m time.Month, d, hh, mm int) time.Time {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Malta")
	if err != nil {
		t.Fatal(err)
	}
	return time.Date(y, m, d, hh, mm, 0, 0, loc)
}

// TestDecide_BusinessDayPerDayWithOneValueIsTheConstantAnswer (M17-28 choice 6): Days giving one value for every day
// answers BusinessDayStart and NextBusinessDayStart exactly as the constant cutoff does, every 20 minutes of four
// weeks around the DST changes in three zones and four cutoffs (measured once over all of 2026, every 15 minutes, five
// zones and five cutoffs: 876 000 instants, no difference) -- so the tap path's collapse to a constant is no change of outcome.
func TestDecide_BusinessDayPerDayWithOneValueIsTheConstantAnswer(t *testing.T) {
	t.Parallel()
	for _, zone := range []string{"Europe/Malta", "America/Santiago", "Australia/Lord_Howe"} {
		for _, cut := range []time.Duration{0, 2*time.Hour + 30*time.Minute, 5 * time.Hour, 23*time.Hour + 30*time.Minute} {
			constant := DayCutoff{Cutoff: cut, Timezone: zone}
			perDay := DayCutoff{Cutoff: cut, Timezone: zone, Days: dated(cut, nil)}
			for _, from := range []time.Time{
				time.Date(2026, 3, 25, 0, 0, 0, 0, time.UTC), time.Date(2026, 10, 22, 0, 0, 0, 0, time.UTC),
				time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 9, 3, 0, 0, 0, 0, time.UTC),
			} {
				for at := from; at.Before(from.Add(7 * 24 * time.Hour)); at = at.Add(20 * time.Minute) {
					s1, ok1 := BusinessDayStart(at, constant)
					s2, ok2 := BusinessDayStart(at, perDay)
					if ok1 != ok2 || !s1.Equal(s2) {
						t.Fatalf("%s %v at %s: constant S=%s (%v), per-day S=%s (%v)", zone, cut, at, s1, ok1, s2, ok2)
					}
					n1, ok1 := NextBusinessDayStart(s1, constant)
					n2, ok2 := NextBusinessDayStart(s2, perDay)
					if ok1 != ok2 || !n1.Equal(n2) {
						t.Fatalf("%s %v from %s: constant Next=%s (%v), per-day Next=%s (%v)", zone, cut, s1, n1, ok1, n2, ok2)
					}
				}
			}
		}
	}
}

// TestDecide_BusinessDayPerDayEndIsTheNextDaysCutoff: H(D) = 00:00 and H(D+1) = 23:00 make a 47-hour business day; its
// end is D+1 @ 23:00, built directly. The old "+26 h" rule lands inside it (the mutation the card names).
func TestDecide_BusinessDayPerDayEndIsTheNextDaysCutoff(t *testing.T) {
	t.Parallel()
	c := DayCutoff{Cutoff: 5 * time.Hour, Timezone: "Europe/Malta", Days: dated(5*time.Hour, map[string]time.Duration{
		"2026-06-10": 0, "2026-06-11": 23 * time.Hour,
	})}
	at := maltaAt(t, 2026, 6, 10, 12, 0)
	s, ok := BusinessDayStart(at, c)
	if !ok || !s.Equal(maltaAt(t, 2026, 6, 10, 0, 0)) {
		t.Fatalf("S = %s (%v), want 2026-06-10 00:00 Malta", s, ok)
	}
	next, ok := NextBusinessDayStart(s, c)
	if !ok || !next.Equal(maltaAt(t, 2026, 6, 11, 23, 0)) {
		t.Fatalf("Next = %s (%v), want 2026-06-11 23:00 Malta", next, ok)
	}
	if wrong := s.Add(26 * time.Hour); !wrong.Before(next) {
		t.Fatalf("PREMISE: +26 h (%s) is not inside the 47-hour day", wrong)
	}
	// The +26 h point is still D's business day.
	if s2, _ := BusinessDayStart(s.Add(26*time.Hour), c); !s2.Equal(s) {
		t.Errorf("26 h after S the business day starts at %s, want S", s2)
	}
}

// TestDecide_BusinessDayPerDayExceptionMovesOneDay: an exception of 12:00 on one day closes the previous business day at
// noon that day; the next day is back to 05:00. A check-in at 08:00 on the exception day belongs to the PREVIOUS
// business day, so a tap at 13:00 opens a new one (`in`, left open) -- on a 05:00 day the same pair is in and out.
func TestDecide_BusinessDayPerDayExceptionMovesOneDay(t *testing.T) {
	t.Parallel()
	c := &DayCutoff{Cutoff: 12 * time.Hour, Timezone: "Europe/Malta", Days: dated(5*time.Hour, map[string]time.Duration{
		"2026-06-10": 12 * time.Hour,
	})}
	open := &Transaction{ID: uuid.New(), OccurredAt: maltaAt(t, 2026, 6, 10, 8, 0), Direction: TypeIn}
	p := PredictDirection(maltaAt(t, 2026, 6, 10, 13, 0), open, c)
	if p.Direction != TypeIn || p.LeftOpen == nil || p.LeftOpen.Reason != LeftOpenPreviousBusinessDay {
		t.Fatalf("on the exception day: %+v, want in with the 08:00 check-in left open (previous business day)", p)
	}
	if p.BusinessDayStart == nil || !p.BusinessDayStart.Equal(maltaAt(t, 2026, 6, 10, 12, 0)) {
		t.Errorf("S = %v, want 2026-06-10 12:00", p.BusinessDayStart)
	}
	open.OccurredAt = maltaAt(t, 2026, 6, 11, 8, 0)
	if p := PredictDirection(maltaAt(t, 2026, 6, 11, 13, 0), open, c); p.Direction != TypeOut {
		t.Errorf("the day after the exception: %+v, want out (05:00 again)", p)
	}
	// The exception day's early hours belong to the day before, whose window now ends at noon.
	if s, _ := BusinessDayStart(maltaAt(t, 2026, 6, 10, 11, 59), *c); !s.Equal(maltaAt(t, 2026, 6, 9, 5, 0)) {
		t.Errorf("11:59 on the exception day starts at %s, want 2026-06-09 05:00", s)
	}
}

// TestDecide_BusinessDayPerDayDatedChangeKeepsYesterday: a dated tier change from today moves no past day --
// yesterday's tap is cut by the old value, today's by the new (ADR 0052 K2).
func TestDecide_BusinessDayPerDayDatedChangeKeepsYesterday(t *testing.T) {
	t.Parallel()
	days := func(day workweek.Date) (time.Duration, bool) {
		if day.Before(workweek.Date{Year: 2026, Month: 6, Day: 10}) {
			return 5 * time.Hour, true
		}
		return 7 * time.Hour, true
	}
	c := DayCutoff{Cutoff: 7 * time.Hour, Timezone: "Europe/Malta", Days: days}
	if s, _ := BusinessDayStart(maltaAt(t, 2026, 6, 9, 6, 0), c); !s.Equal(maltaAt(t, 2026, 6, 9, 5, 0)) {
		t.Errorf("yesterday 06:00 starts at %s, want 05:00 (the old value)", s)
	}
	if s, _ := BusinessDayStart(maltaAt(t, 2026, 6, 10, 6, 0), c); !s.Equal(maltaAt(t, 2026, 6, 9, 5, 0)) {
		t.Errorf("today 06:00 starts at %s, want yesterday 05:00 (today starts at 07:00)", s)
	}
	if s, _ := BusinessDayStart(maltaAt(t, 2026, 6, 10, 7, 0), c); !s.Equal(maltaAt(t, 2026, 6, 10, 7, 0)) {
		t.Errorf("today 07:00 starts at %s, want 07:00 (the new value)", s)
	}
}

// TestDecide_BusinessDayPerDayUnresolvableIsNoBusinessDay: a day Days cannot answer is no business day (never a
// guessed one): no S, no Next, PredictDirection falls back to the 18 h rule, OpenUntil to in + StaleOpenIn.
func TestDecide_BusinessDayPerDayUnresolvableIsNoBusinessDay(t *testing.T) {
	t.Parallel()
	none := func(workweek.Date) (time.Duration, bool) { return 0, false }
	c := &DayCutoff{Cutoff: 5 * time.Hour, Timezone: "Europe/Malta", Days: none}
	at := maltaAt(t, 2026, 6, 10, 12, 0)
	if _, ok := BusinessDayStart(at, *c); ok {
		t.Error("BusinessDayStart resolved a day Days cannot answer")
	}
	if _, ok := NextBusinessDayStart(at, *c); ok {
		t.Error("NextBusinessDayStart resolved a day Days cannot answer")
	}
	open := &Transaction{ID: uuid.New(), OccurredAt: at.Add(-3 * time.Hour), Direction: TypeIn}
	if p := PredictDirection(at, open, c); p.BusinessDayStart != nil || p.Direction != TypeOut {
		t.Errorf("PredictDirection = %+v, want out by the 18 h rule and no S", p)
	}
	if u := OpenUntil(open.OccurredAt, c); !u.Equal(open.OccurredAt.Add(StaleOpenIn)) {
		t.Errorf("OpenUntil = %s, want in + StaleOpenIn", u)
	}
	bad := DayCutoff{Cutoff: 5 * time.Hour, Timezone: "Not/AZone", Days: dated(5*time.Hour, nil)}
	if _, ok := BusinessDayStart(at, bad); ok {
		t.Error("an unloadable zone resolved a business day")
	}
}
