// Package businessday is the DATED business day's resolver and reach (M17-28; ADR 0052 K2; HR-REF §1.2.6, §4.1.3,
// §4.6): which cutoff a person's calendar day starts at, where that value comes from, and how far a change of it reaches.
//
// THE ORDER (ADR 0052 K2, user decisions Q61 and Q67, 2026-12-09): a one-day EXCEPTION › the person's dated HISTORY › the
// cascade -- department › branch › business, each read on its OWN dated history -- › the system default. The cascade is
// the person's default (K2), and it is dated too: a change of a tier is a break "from this day on", so a past day never
// moves when a tier changes.
//
// THE BRANCH AND THE DEPARTMENT ARE THE PERSON'S UNIT ON THE DAY (M17-28 choice 4; Q100 (a) -- the merge gate): the
// dated employee_unit_assignments row in force on that day, not the profile (employees.location_id / department_id),
// which is undated -- read from the profile, a move would re-bucket every past day by the new branch's cutoff. A person
// with no unit on a day skips both levels (K-14: an API-managed person with no venue).
//
// EVERY DATED READ IS workweek.Resolve (the latest start, then the newest created_at, then the largest id): the person's
// history, each tier's history and the unit assignments. An exception is the newest row of its day; a row whose cutoff
// is nil withdraws (an exception) or inherits (a history or a branch or department tier).
//
// IT IS PURE AND THE TESTS MEASURE IT: the standard library and workweek only (go list -deps), no float. Keys are
// [16]byte so a uuid.UUID converts as it is and this package links no uuid library.
package businessday

import (
	"bytes"
	"time"

	"github.com/atknatk/tappa/internal/domain/workweek"
)

// SystemDefault is the cascade's last resort (ADR 0032 §A.2's 05:00): the business tier always has a starting row
// (00160's backfill; tenants.day_cutoff is NOT NULL), so it is reached only for a business born after 00160 whose cutoff
// was never changed -- and that business was born at 05:00 (00064's DEFAULT), so the two agree.
const SystemDefault = 5 * time.Hour

// Source is where a day's cutoff comes from.
type Source string

// The six sources, most specific first.
const (
	SourceException  Source = "exception"
	SourcePerson     Source = "person"
	SourceDepartment Source = "department"
	SourceBranch     Source = "branch"
	SourceBusiness   Source = "business"
	SourceDefault    Source = "default"
)

// Key is a row's or a subject's uuid as bytes; uuid.UUID converts to it as it is.
type Key = [16]byte

// Row is one dated cutoff row: a history row (From = its first day) or an exception (From = its day).
type Row struct {
	ID   Key
	From workweek.Date
	// Cutoff is nil for "inherit" (a history row, a branch or department tier) or "withdrawn" (an exception).
	Cutoff    *time.Duration
	CreatedAt time.Time
}

func (r Row) effective() workweek.Effective {
	return workweek.Effective{From: r.From, CreatedAt: r.CreatedAt, ID: r.ID}
}

// Unit is one unit assignment row: a venue, and the department within it when there is one.
type Unit struct {
	ID         Key
	From       workweek.Date
	Location   Key
	Department *Key
	CreatedAt  time.Time
}

func (u Unit) effective() workweek.Effective {
	return workweek.Effective{From: u.From, CreatedAt: u.CreatedAt, ID: u.ID}
}

// Facts are the rows one person's cutoff is resolved from. A slice or map may hold more rows than a day needs (the read
// narrows them, it does not pick); the resolver picks.
type Facts struct {
	Exceptions  []Row
	Person      []Row
	Units       []Unit
	Business    []Row
	Branches    map[Key][]Row
	Departments map[Key][]Row
	// Window, when set, is the run of days the rows were read for: a day outside it is not resolved (the read did not
	// cover it -- answering it would be a guess). The zero Range means every day.
	Window workweek.Range
}

// Resolved is one day's cutoff and its source; Subject names the branch or the department it came from.
type Resolved struct {
	Cutoff  time.Duration
	Source  Source
	Subject Key
}

// On is THE resolver: day's cutoff and its source. ok is false only for a day outside the Window, or for a resolved
// value outside [0, 24h) -- a broken row, read as "no business day", never repaired into a guess (checkin's fail-soft).
func (f Facts) On(day workweek.Date) (Resolved, bool) {
	if !f.covers(day) {
		return Resolved{}, false
	}
	r := f.resolve(day)
	if r.Cutoff < 0 || r.Cutoff >= 24*time.Hour {
		return Resolved{}, false
	}
	return r, true
}

func (f Facts) covers(day workweek.Date) bool {
	if f.Window == (workweek.Range{}) {
		return day.Valid()
	}
	return f.Window.Contains(day)
}

func (f Facts) resolve(day workweek.Date) Resolved {
	if e, ok := newestOn(f.Exceptions, day); ok && e.Cutoff != nil {
		return Resolved{Cutoff: *e.Cutoff, Source: SourceException}
	}
	if p, ok := workweek.Resolve(f.Person, day, Row.effective); ok && p.Cutoff != nil {
		return Resolved{Cutoff: *p.Cutoff, Source: SourcePerson}
	}
	return f.Tier(day)
}

// Tier is the cascade alone on day -- department › branch › business › the system default, the unit read on day: the
// person's default, the value their history's NULL and an exception's absence fall back to.
func (f Facts) Tier(day workweek.Date) Resolved {
	if u, ok := UnitOn(f.Units, day); ok {
		if u.Department != nil {
			if d, ok := workweek.Resolve(f.Departments[*u.Department], day, Row.effective); ok && d.Cutoff != nil {
				return Resolved{Cutoff: *d.Cutoff, Source: SourceDepartment, Subject: *u.Department}
			}
		}
		if b, ok := workweek.Resolve(f.Branches[u.Location], day, Row.effective); ok && b.Cutoff != nil {
			return Resolved{Cutoff: *b.Cutoff, Source: SourceBranch, Subject: u.Location}
		}
	}
	if b, ok := workweek.Resolve(f.Business, day, Row.effective); ok && b.Cutoff != nil {
		return Resolved{Cutoff: *b.Cutoff, Source: SourceBusiness}
	}
	return Resolved{Cutoff: SystemDefault, Source: SourceDefault}
}

// UnitOn is the person's unit on day: the row in force; before every row's start, the FIRST-WRITTEN row -- the smallest
// created_at, then the smallest id (the M17-28 review's B5, the security lens's option (b); its re-review's LOW). A person
// hired next Monday is given the unit then; a tap this week -- an early start, a trial shift -- had no unit on its day,
// skipped the branch and the department, and read the business's cutoff where the profile's branch was read before
// M17-28. The first-written row is the hire's, what the profile said, so today's result comes back and no past day moves:
// a day before every start resolved no unit at all. Not the earliest-STARTING row: a move written later (Move,
// TransferWeek -- next Monday's row) can start before a future hire date, and reading it would re-bucket the trial days
// already read through the hire's unit. ok is false only for a person with no row.
func UnitOn(units []Unit, day workweek.Date) (Unit, bool) {
	if u, ok := workweek.Resolve(units, day, Unit.effective); ok {
		return u, true
	}
	var first Unit
	found := false
	for _, u := range units {
		if !found || u.CreatedAt.Before(first.CreatedAt) || (u.CreatedAt.Equal(first.CreatedAt) && bytes.Compare(u.ID[:], first.ID[:]) < 0) {
			first, found = u, true
		}
	}
	return first, found
}

// Own is one dated layer's own value on day -- a person's history or one tier subject's: the row in force, nil when it
// inherits or there is no row. The review's world reads each tier's value on today through it (the M17-28 review's B2
// and B4: the screen, its heirs and Set's "already this value" read the resolver's rows, not the 00064 columns).
func Own(rows []Row, day workweek.Date) *time.Duration {
	if r, ok := workweek.Resolve(rows, day, Row.effective); ok {
		return r.Cutoff
	}
	return nil
}

// PersonOwn is the person's own layer on day: their history's value, nil when it inherits (or there is no row). It is
// what a person-level write compares with -- not the resolved value: choosing 05:00 and inheriting a 05:00 are different
// facts, and only the first stays put when the tier changes (M17-28 choice 2, SDH-06).
func PersonOwn(rows []Row, day workweek.Date) *time.Duration { return Own(rows, day) }

// ExceptionOn is day's exception in force: the newest row of the day, nil when there is none or it was withdrawn.
func ExceptionOn(rows []Row, day workweek.Date) *time.Duration {
	if e, ok := newestOn(rows, day); ok {
		return e.Cutoff
	}
	return nil
}

// newestOn is the newest row of exactly day (created_at, then id -- the resolver's tie-breaks).
func newestOn(rows []Row, day workweek.Date) (Row, bool) {
	var best Row
	found := false
	for _, r := range rows {
		if r.From != day {
			continue
		}
		if !found || r.CreatedAt.After(best.CreatedAt) ||
			(r.CreatedAt.Equal(best.CreatedAt) && bytes.Compare(r.ID[:], best.ID[:]) > 0) {
			best, found = r, true
		}
	}
	return best, found
}

// CutoffOf is the facts as workweek's per-day cutoff -- what workweek.BusinessDayAt buckets with.
func (f Facts) CutoffOf() workweek.CutoffOf {
	return func(day workweek.Date) (time.Duration, bool) {
		r, ok := f.On(day)
		return r.Cutoff, ok
	}
}

// Constant reports whether every day of the Window resolves, to one value: the tap path then hands the engine that one
// value and the engine's constant-cutoff algorithm runs as it did before M17-28 -- byte for byte (choice 6). ok is false
// when the Window is empty or a day of it does not resolve.
func (f Facts) Constant() (time.Duration, bool) {
	days := f.Window.Days()
	if days == 0 {
		return 0, false
	}
	var v time.Duration
	for i := 0; i < days; i++ {
		r, ok := f.On(f.Window.From.AddDays(i))
		if !ok {
			return 0, false
		}
		if i == 0 {
			v = r.Cutoff
		} else if r.Cutoff != v {
			return 0, false
		}
	}
	return v, true
}
