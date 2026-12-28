package workweek

import "time"

// Week is a Monday-to-Sunday week, named by its Monday: the roster's, the plan lock's and the overtime week
// (HR-REF §2.8). The Monday is unexported so that a Week is always one; build a Week with WeekOf, WeekAt,
// HireWeek or TransferWeek. The zero Week is no week.
type Week struct{ monday Date }

// WeekOf is the week d falls in.
func WeekOf(d Date) Week {
	n := d.number()
	// Days since Monday: day 0 was a Thursday, three days after one.
	return Week{monday: fromNumber(n - floorMod(n+3, 7))}
}

// WeekAt is the week the instant t falls in, in the tenant's zone loc.
//
// 🔴 THE ZONE IS THE TENANT'S, NEVER UTC (PW-06; HR-REF §1.5/8): the first hours of a Maltese Monday are
// still Sunday in UTC, so a UTC week would put them in the week before.
func WeekAt(t time.Time, loc *time.Location) Week { return WeekOf(DateIn(t, loc)) }

// HireWeek is the week a new person's first unit assignment starts from (HR-REF §1.2.1 (4), §1.5/8): the hire
// date's week, so that a new joiner is on the roster of their own first week -- or, with no hire date
// (zero), the week of today, the tenant's today.
func HireWeek(hire, today Date) Week {
	if hire.Zero() {
		return WeekOf(today)
	}
	return WeekOf(hire)
}

// TransferWeek is the week a transfer takes effect from (HR-REF §1.2.2): the next Monday after today, the
// tenant's today. On a Monday that is a week later -- today's week is already locked, and past and locked
// weeks stay with the old unit.
func TransferWeek(today Date) Week { return WeekOf(today).Next() }

// Monday is the week's first day.
func (w Week) Monday() Date { return w.monday }

// Sunday is the week's last day.
func (w Week) Sunday() Date { return w.monday.AddDays(6) }

// Days are the week's seven days, Monday first.
func (w Week) Days() [7]Date {
	var out [7]Date
	for i := range out {
		out[i] = w.monday.AddDays(i)
	}
	return out
}

// Next is the following week.
func (w Week) Next() Week { return Week{monday: w.monday.AddDays(7)} }

// Prev is the week before.
func (w Week) Prev() Week { return Week{monday: w.monday.AddDays(-7)} }

// Range is the week as a run of days, Monday to Sunday.
func (w Week) Range() Range { return Range{From: w.monday, Through: w.Sunday()} }

// Contains reports whether d is one of the week's days.
func (w Week) Contains(d Date) bool { return w.Range().Contains(d) }

// OwningMonth is the month the week belongs to for monthly reporting: the month its THURSDAY falls in (the
// ISO rule; HR-REF §2.8, §4.4.1). A week therefore belongs to exactly one month, and the month of a week is
// not always the month of its Monday or of its Sunday.
func (w Week) OwningMonth() Month {
	thursday := w.monday.AddDays(3)
	return Month{Year: thursday.Year, Month: thursday.Month}
}

// String is the Monday's ISO form.
func (w Week) String() string { return w.monday.String() }

// LockInstant is the instant the week's shift plan locks: the first instant of its own Monday in the tenant's
// zone loc -- Monday 00:00 there, DST-aware (HR-REF §2.5; SL-02, SL-03). One instant holds for the whole
// week: in Malta's summer it is Sunday 22:00Z, in winter Sunday 23:00Z.
func (w Week) LockInstant(loc *time.Location) time.Time { return StartOfDay(w.monday, loc) }

// Locked reports whether the week's shift plan is locked at now: now ≥ LockInstant, inclusive (SL-04, SL-05).
// The rule has no override and no exception (ADR 0052 Ç7; HR-REF §2.5); enforcing it on a write is the
// writer's (M17-14).
func (w Week) Locked(now time.Time, loc *time.Location) bool {
	return !now.Before(w.LockInstant(loc))
}
