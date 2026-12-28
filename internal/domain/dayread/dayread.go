// Package dayread is the DATED business day's database read (M17-28; ADR 0052 K2): one narrowed statement
// (store.ListBusinessDayRows) turned into the pure resolver's facts (internal/domain/businessday), and the tap path's
// cutoff built from them. The three readers of the person's business day -- the tap (internal/domain/checkin), the tap
// screen's prediction (internal/domain/tenant) and the claim (internal/domain/claim) -- call Cutoff, so the button, the
// record and the claim window judge one answer (M17-28 choice 7).
//
// The read runs in the caller's transaction, beside GetEmployeeForTap: an error is the caller's read error (no new error
// path, choice 7), and a value that does not resolve is "no business day", never an invented cutoff.
package dayread

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/atknatk/tappa/internal/domain/businessday"
	"github.com/atknatk/tappa/internal/domain/tap"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/store"
)

// Span is how many days around the asked instant's local date d the read covers: [d − Before, d + After].
//
// THE TAP NEEDS d−3 … d+3 AT LEAST (measured on workweek.BusinessDayAt, M17-28 review): BusinessDayAt(at) asks d−1 … d+3
// (the window's end is min(D+1 @ H(D+1), D+2 @ H(D+2)), and D reaches d+1); NextBusinessDayStart(S) asks the same span
// around S, whose date is at least d−2; OpenUntil of an open check-in up to 18 h old asks from its date − 1. Tap is one
// day wider on each side, for a zone's offset change around the edges. A day outside the span is "no business day".
type Span struct{ Before, After int }

// Tap is the tap path's span (the tap, the prediction).
var Tap = Span{Before: 4, After: 4}

// Claim is the claim path's span: a claim's anchor is a FROZEN start of a past day (claim.WindowOf), up to OpenLookback
// (7 days) old when it is offered, and a manager decides it later; a year covers every decision the queue holds. A claim
// whose anchor is older than that resolves no business day (a named cost of M17-28).
var Claim = Span{Before: 400, After: 4}

// Read is the person's facts for [from, through], the window set.
func Read(ctx context.Context, q *store.Queries, tenantID, employeeID uuid.UUID, from, through workweek.Date) (businessday.Facts, error) {
	rows, err := q.ListBusinessDayRows(ctx, store.ListBusinessDayRowsParams{
		TenantID: tenantID, EmployeeID: employeeID, FromDay: pgDay(from), ThroughDay: pgDay(through),
	})
	if err != nil {
		return businessday.Facts{}, fmt.Errorf("read the business day's rows: %w", err)
	}
	f := newFacts(from, through)
	for _, r := range rows {
		if err := place(&f, dayRow{kind: r.Kind, location: r.LocationID, department: r.DepartmentID,
			from: r.EffectiveFrom, cutoff: r.DayCutoff, createdAt: r.CreatedAt, id: r.ID}); err != nil {
			return businessday.Facts{}, err
		}
	}
	return f, nil
}

// ReadPeople is Read for a set of people in ONE statement (ListBusinessDayRowsOfPeople): each person's facts are the
// ones Read gives that person -- their own units, history and exceptions, the business's rows, and the tier rows of
// exactly the venues and departments their own units name (TestReadPeopleDB_IsReadForEveryPersonAndDay). Every asked
// person has an entry, a person with no rows the business's tier alone, as Read. No person, no statement.
//
// The person set is the caller's, and the statement carries no view (the M17-41 audit's named cost): a caller hands
// it only the people it may read.
func ReadPeople(ctx context.Context, q *store.Queries, tenantID uuid.UUID, people []uuid.UUID, from, through workweek.Date) (map[uuid.UUID]businessday.Facts, error) {
	out := make(map[uuid.UUID]businessday.Facts, len(people))
	ids := make([]uuid.UUID, 0, len(people))
	for _, id := range people {
		if _, seen := out[id]; !seen {
			out[id] = businessday.Facts{}
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := q.ListBusinessDayRowsOfPeople(ctx, store.ListBusinessDayRowsOfPeopleParams{
		TenantID: tenantID, EmployeeIds: ids, FromDay: pgDay(from), ThroughDay: pgDay(through),
	})
	if err != nil {
		return nil, fmt.Errorf("read the business day's rows: %w", err)
	}
	tiers := newFacts(from, through)
	own := make(map[uuid.UUID]*businessday.Facts, len(ids))
	for _, id := range ids {
		f := newFacts(from, through)
		own[id] = &f
	}
	for _, r := range rows {
		row := dayRow{kind: r.Kind, location: r.LocationID, department: r.DepartmentID,
			from: r.EffectiveFrom, cutoff: r.DayCutoff, createdAt: r.CreatedAt, id: r.ID}
		switch r.Kind {
		case "tenant", "location", "department":
			err = place(&tiers, row)
		default:
			if r.EmployeeID == nil {
				return nil, fmt.Errorf("read the business day's rows: a %s row without its person", r.Kind)
			}
			f, asked := own[*r.EmployeeID]
			if !asked {
				return nil, fmt.Errorf("read the business day's rows: a %s row of a person not asked", r.Kind)
			}
			err = place(f, row)
		}
		if err != nil {
			return nil, err
		}
	}
	for id, f := range own {
		// The tier rows Read would have read for this person: the business's, and those of the subjects their units
		// name -- a venue or department only another person's unit names is not theirs.
		f.Business = tiers.Business
		for _, u := range f.Units {
			if rs, ok := tiers.Branches[u.Location]; ok {
				f.Branches[u.Location] = rs
			}
			if u.Department != nil {
				if rs, ok := tiers.Departments[*u.Department]; ok {
					f.Departments[*u.Department] = rs
				}
			}
		}
		out[id] = *f
	}
	return out, nil
}

// dayRow is one row of either statement, as place reads it.
type dayRow struct {
	kind                 string
	location, department *uuid.UUID
	from                 pgtype.Date
	cutoff               pgtype.Time
	createdAt            time.Time
	id                   uuid.UUID
}

func newFacts(from, through workweek.Date) businessday.Facts {
	return businessday.Facts{
		Branches:    map[businessday.Key][]businessday.Row{},
		Departments: map[businessday.Key][]businessday.Row{},
		Window:      workweek.Range{From: from, Through: through},
	}
}

// place files one row into f by its kind.
func place(f *businessday.Facts, r dayRow) error {
	if !r.from.Valid {
		return fmt.Errorf("read the business day's rows: a %s row without a day", r.kind)
	}
	row := businessday.Row{ID: r.id, From: dateOf(r.from), Cutoff: cutoffOf(r.cutoff), CreatedAt: r.createdAt}
	switch r.kind {
	case "tenant":
		f.Business = append(f.Business, row)
	case "location":
		if r.location == nil {
			return fmt.Errorf("read the business day's rows: a branch row without its venue")
		}
		f.Branches[*r.location] = append(f.Branches[*r.location], row)
	case "department":
		if r.department == nil {
			return fmt.Errorf("read the business day's rows: a department row without its department")
		}
		f.Departments[*r.department] = append(f.Departments[*r.department], row)
	case "person":
		f.Person = append(f.Person, row)
	case "exception":
		f.Exceptions = append(f.Exceptions, row)
	case "unit":
		if r.location == nil {
			return fmt.Errorf("read the business day's rows: a unit row without its venue")
		}
		u := businessday.Unit{ID: r.id, From: row.From, Location: *r.location, CreatedAt: r.createdAt}
		if r.department != nil {
			k := businessday.Key(*r.department)
			u.Department = &k
		}
		f.Units = append(f.Units, u)
	default:
		return fmt.Errorf("read the business day's rows: unknown kind %q", r.kind)
	}
	return nil
}

// Cutoff is the person's business-day cutoff for the instant at, gated by the business-day switch at the SERVER's now
// (tap.SwitchedDayCutoff -- the one gate; ADR 0032 §A.8): nil while the switch is off, and then nothing is read.
//
//   - Every day of the span resolves to one value: the engine gets that value alone (Days nil), and its constant-cutoff
//     algorithm runs byte for byte as before M17-28 (choice 6) -- the case of every person with no exception, no dated
//     change near at and no move between units of different cutoffs.
//   - Otherwise Days carries each day's own value and Cutoff is at's day's.
//   - The zone does not load: the gate's DayCutoff with no value, which the engine reads as "no business day" (as it
//     read an unloadable zone before).
//   - at's own day does not resolve: nil, "no business day" (checkin.go's broken-invariant rule).
func Cutoff(ctx context.Context, q *store.Queries, tenantID, employeeID uuid.UUID, timezone string,
	switchFrom *time.Time, now, at time.Time, span Span) (*tap.DayCutoff, error) {
	gate := tap.SwitchedDayCutoff(switchFrom, now, 0, timezone)
	if gate == nil {
		return nil, nil
	}
	loc, err := time.LoadLocation(timezone)
	if timezone == "" || err != nil {
		return gate, nil
	}
	d := workweek.DateIn(at, loc)
	f, err := Read(ctx, q, tenantID, employeeID, d.AddDays(-span.Before), d.AddDays(span.After))
	if err != nil {
		return nil, err
	}
	return cutoffFrom(f, d, gate), nil
}

// cutoffFrom builds the engine's cutoff from facts read around day d.
func cutoffFrom(f businessday.Facts, d workweek.Date, gate *tap.DayCutoff) *tap.DayCutoff {
	if v, ok := f.Constant(); ok {
		gate.Cutoff = v
		return gate
	}
	on, ok := f.On(d)
	if !ok {
		return nil
	}
	gate.Cutoff = on.Cutoff
	gate.Days = f.CutoffOf()
	return gate
}

func pgDay(d workweek.Date) pgtype.Date {
	return pgtype.Date{Time: time.Date(d.Year, d.Month, d.Day, 0, 0, 0, 0, time.UTC), Valid: true}
}

// dateOf is a DATE as the driver carries it (midnight UTC) back as a Date.
func dateOf(d pgtype.Date) workweek.Date {
	t := d.Time.UTC()
	return workweek.Date{Year: t.Year(), Month: t.Month(), Day: t.Day()}
}

// cutoffOf is a TIME column as a duration, nil for NULL.
func cutoffOf(t pgtype.Time) *time.Duration {
	if !t.Valid {
		return nil
	}
	v := time.Duration(t.Microseconds) * time.Microsecond
	return &v
}
