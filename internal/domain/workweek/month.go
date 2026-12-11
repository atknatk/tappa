package workweek

import (
	"fmt"
	"time"
)

// Month is a calendar month. Its weeks are the ones whose Thursday falls in it (Weeks); its calendar days
// are Range; what a month's reader fetches is ReadWindow. Out-of-range fields carry over (month 13 is the
// next year's January).
type Month struct {
	Year  int
	Month time.Month
}

// MonthOf is the CALENDAR month d falls in -- not to be confused with WeekOf(d).OwningMonth(), the month that
// owns d's week: the 1st of May 2026 is a May day in April's last week (PW-03).
func MonthOf(d Date) Month {
	d = fromNumber(d.number())
	return Month{Year: d.Year, Month: d.Month}
}

// First is the month's first day.
func (m Month) First() Date { return fromNumber(Date{Year: m.Year, Month: m.Month, Day: 1}.number()) }

// Last is the month's calendar last day. Under the Thursday rule it can fall in the next month's
// week (2026-06-30 is in July's week of 06-29); which day a monthly read resolves on is the
// caller's rule (see the M17-08 and M17-40 notes in docs/plan/m17-ik.md).
func (m Month) Last() Date { return m.Next().First().AddDays(-1) }

// Next is the following month; December's is the next year's January.
func (m Month) Next() Month { return MonthOf(Date{Year: m.Year, Month: m.Month + 1, Day: 1}) }

// Prev is the month before; January's is the previous year's December.
func (m Month) Prev() Month { return MonthOf(Date{Year: m.Year, Month: m.Month - 1, Day: 1}) }

// Range is the month's calendar days.
func (m Month) Range() Range { return Range{From: m.First(), Through: m.Last()} }

// String is the month's ISO form, YYYY-MM.
func (m Month) String() string {
	f := m.First()
	return fmt.Sprintf("%04d-%02d", f.Year, int(f.Month))
}

// Weeks are the weeks the month owns, in order: those whose Thursday falls in it (HR-REF §2.8, §4.4.1;
// PW-01...PW-04). There are four or five; consecutive months' lists neither overlap nor leave a gap, across a
// year end too.
func (m Month) Weeks() []Week {
	m = MonthOf(m.First())
	w := WeekOf(m.First())
	if w.OwningMonth() != m {
		w = w.Next()
	}
	var out []Week
	for ; w.OwningMonth() == m; w = w.Next() {
		out = append(out, w)
	}
	return out
}

// ReadWindow is what a reader of the month fetches: the union of the weeks it owns and its calendar days
// (PAGES §D.11). A week can run into the next month (July 2026's last week ends on the 2nd of August), and
// the month's first or last calendar days can sit in a neighbour's week (the 1st of May 2026 is in April's).
func (m Month) ReadWindow() Range {
	r := m.Range()
	ws := m.Weeks()
	if first := ws[0].Monday(); first.Before(r.From) {
		r.From = first
	}
	if last := ws[len(ws)-1].Sunday(); last.After(r.Through) {
		r.Through = last
	}
	return r
}
