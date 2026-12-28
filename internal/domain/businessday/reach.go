package businessday

import (
	"time"

	"github.com/atknatk/tappa/internal/domain/workweek"
)

// Reach is the run of days a change re-buckets (HR-REF §1.2.6, §1.5/5; ADR 0052 K2 "Düzenleme geçmişi yeniden kovalar";
// PAGES §D.1 SDH-09): From and, unless Open, Through, both inclusive. The week lock (M17-31) checks every week it
// touches; this card computes it and leaves the step where the check goes.
type Reach struct {
	From    workweek.Date
	Through workweek.Date
	// Open is "to the end of time": no later break stops the change.
	Open bool
}

// HistoryReach is the reach of a dated history write "from day on" (a person's history, or a tier's -- a tier's day is
// always today): day up to the day before the next break after it, or open-ended when there is none (SDH-09 (a), (b)).
// A row starting ON day is not a break -- the new row replaces it there (choice 2's "edit in place").
func HistoryReach(rows []Row, day workweek.Date) Reach {
	var next workweek.Date
	found := false
	for _, r := range rows {
		if r.From.After(day) && (!found || r.From.Before(next)) {
			next, found = r.From, true
		}
	}
	if !found {
		return Reach{From: day, Open: true}
	}
	return Reach{From: day, Through: next.AddDays(-1)}
}

// ExceptionReach is an exception's reach: its day alone.
func ExceptionReach(day workweek.Date) Reach { return Reach{From: day, Through: day} }

// LockReach is the reach the week lock must check (HR-REF §1.5/5): the reach itself, and the day before it when the new
// cutoff of its first day is LATER than the old one -- D's early punches then move into D−1's business day, so D−1's week
// changes too. A lower or equal cutoff moves nothing out of D. It is a step of its own (the cases measure the two apart).
// old and next are the first day's resolved values before and after the change.
func LockReach(r Reach, old, next time.Duration) Reach {
	if next > old {
		r.From = r.From.AddDays(-1)
	}
	return r
}

// Weeks are the reach's ISO weeks: the first and, unless open, the last (inclusive). The lock check turns them into
// (unit, week) pairs by the person's home unit on each Monday (FD-7; M17-31's input; a unit-less person is not locked).
func (r Reach) Weeks() (first, last workweek.Week, open bool) {
	first = workweek.WeekOf(r.From)
	if r.Open {
		return first, workweek.Week{}, true
	}
	return first, workweek.WeekOf(r.Through), false
}
