// Package workhours is the Work Hours page's domain (ADR 0052, ADR 0053; docs/plan/m17-ik.md M17-31..M17-36). This file is
// M17-31's part: which people and which raw rows a unit's week holds (choice 4) -- the membership the week lock freezes
// and its late counter compares against. The figures (minutes, credits) are M17-32's single computation path; nothing
// here computes one.
//
// A PUNCH'S UNIT (choice 4): a punch is unit U's when its venue (the row's own, or its site's on a holding row -- FD-19)
// is U's venue AND the person's home unit on the Monday of the punch's week (FD-7) is U. When the person's home unit
// that Monday is not at this venue (or they have none), the punch falls to the venue's own unit (department NULL): a
// visitor exists only in a venue unit, never in a department unit. The punch's department_id stamp is not read (it
// comes from the profile -- M17-08's trap).
//
// A PUNCH'S WEEK is its read-time business day's (M17-28's resolver -- tenant.RecordDay's rule), not its calendar day.
//
// THE ROW SET: U's home staff on the Monday ∩ the week's employment window (M17-09) ∪ the people with a raw row that
// falls to U in the week (a visitor, Home false). The raw set is FD-10's: reject, ignored, practice and voided rows are in
// neither the membership nor a count; a pending or a rejected flag is in both.
//
// ROWS SEEN (the late counter's input, ADR 0053 §2.3): for a home person every raw row of their week, every venue
// (elsewhere included); for a visitor the raw rows that fall to U. Read in ONE statement (ListUnitWeekRawPunches).
package workhours

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/atknatk/tappa/internal/domain/dayread"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/store"
)

// UnitOf is a punch's unit (choice 4): the person's home unit on the week's Monday when it is at the punch's venue, else
// the venue's own unit. hasHome false is a unit-less person.
func UnitOf(home tenant.Unit, hasHome bool, venue uuid.UUID) tenant.Unit {
	if hasHome && home.LocationID == venue {
		return home
	}
	return tenant.Unit{LocationID: venue}
}

// Punch is one raw row of a person's week.
type Punch struct {
	ID       uuid.UUID
	At       time.Time
	Day      workweek.Date // the read-time business day
	VenueID  uuid.UUID
	Type     *string
	Verdict  string
	Reviewed bool
	InUnit   bool // the punch falls to the unit (UnitOf); a home person's other rows are elsewhere
}

// Person is one row of the unit's week: the person, whether they are home staff, and their raw rows (a home person's
// every row of the week, a visitor's rows in the unit).
type Person struct {
	EmployeeID uuid.UUID
	Home       bool
	Punches    []Punch
}

// RowsSeen is the late counter's count of the person's raw rows.
func (p Person) RowsSeen() int { return len(p.Punches) }

// Rows reads a unit's week: its people in the employees' byte order, each with their raw rows in time order. q is the
// caller's transaction (the lock's own, so the snapshot and its membership are one read).
func Rows(ctx context.Context, q *store.Queries, tenantID uuid.UUID, unit tenant.Unit, week workweek.Week) ([]Person, error) {
	w, err := ReadWeek(ctx, q, tenantID, unit, week)
	return w.People, err
}

// WeekRead is Rows' read with what the grid needs beside it: every person's home unit on the Monday (Homes; a person
// with none is absent), the business's zone, and the dated cutoff of every person in People (Cutoffs), read once over
// CutoffWindow -- the rows' own days, the week's and its owning month's read windows, each with ledger.ParityCutoffs'
// margin (m17-batch-bdrows). A day of CutoffWindow resolves as any read whose window holds it would (the narrowing is
// exact, dayread's TestDayReadDB_TheNarrowingIsExact), so the grid's figures take these instead of a read of their own.
// NAMED COST: the read ALWAYS covers the owning month's window, for every caller -- the week lock's snapshot, the day
// modal and a branch's view included, which never read the overtime columns: still one statement, but its rows grow
// with the month's dated rows rather than the week's.
type WeekRead struct {
	People       []Person
	Homes        map[uuid.UUID]tenant.UnitAssignment
	Zone         *time.Location
	Cutoffs      map[uuid.UUID]workweek.CutoffOf
	CutoffWindow workweek.Range
}

// ReadWeek is Rows with the homes and the zone (the grid's read, internal/domain/workhours/grid).
func ReadWeek(ctx context.Context, q *store.Queries, tenantID uuid.UUID, unit tenant.Unit, week workweek.Week) (WeekRead, error) {
	if tenantID == uuid.Nil || unit.LocationID == uuid.Nil || !week.Monday().Valid() {
		return WeekRead{}, fmt.Errorf("workhours: a unit's week needs a business, a unit and a week")
	}
	clock, err := q.GetTenantClock(ctx, tenantID)
	if err != nil {
		return WeekRead{}, fmt.Errorf("workhours: read the business's zone: %w", err)
	}
	zone, err := time.LoadLocation(clock.Timezone)
	if err != nil {
		return WeekRead{}, fmt.Errorf("workhours: load the business's zone: %w", err)
	}
	monday := week.Monday()
	history, err := q.ListEmployeeUnitAssignmentsUpTo(ctx, store.ListEmployeeUnitAssignmentsUpToParams{TenantID: tenantID, AsOf: pgDate(monday)})
	if err != nil {
		return WeekRead{}, fmt.Errorf("workhours: read the unit history: %w", err)
	}
	rows := make([]tenant.UnitAssignment, 0, len(history))
	for _, r := range history {
		rows = append(rows, tenant.UnitAssignment{ID: r.ID, EmployeeID: r.EmployeeID,
			Unit:          tenant.Unit{LocationID: r.LocationID, DepartmentID: r.DepartmentID},
			EffectiveFrom: workweek.DateIn(r.EffectiveFrom.Time, time.UTC), CreatedAt: r.CreatedAt})
	}
	homes := tenant.ResolveUnits(rows, monday)
	var homeIDs []uuid.UUID
	for id, a := range homes {
		if a.Unit.UnitText() == unit.UnitText() {
			homeIDs = append(homeIDs, id)
		}
	}
	if len(homeIDs) > 0 {
		people, err := q.ListPeopleEmployment(ctx, store.ListPeopleEmploymentParams{TenantID: tenantID, Ids: homeIDs})
		if err != nil {
			return WeekRead{}, fmt.Errorf("workhours: read the employment windows: %w", err)
		}
		employed := map[uuid.UUID]bool{}
		for _, p := range people {
			e := workweek.Employment{Hire: dateOf(p.HireDate), Termination: dateOf(p.TerminationDate)}
			employed[p.ID] = e.Employed(week)
		}
		homeIDs = slices.DeleteFunc(homeIDs, func(id uuid.UUID) bool { return !employed[id] })
	}
	home := map[uuid.UUID]bool{}
	for _, id := range homeIDs {
		home[id] = true
	}

	// The week's business days lie in [Monday 00:00, Sunday + 2 days 00:00) local (a cutoff is under 24 h); a day's
	// margin on each side for a zone's offset change.
	from := wall(monday.AddDays(-1), zone)
	through := wall(week.Sunday().AddDays(3), zone)
	venue := unit.LocationID
	raw, err := q.ListUnitWeekRawPunches(ctx, store.ListUnitWeekRawPunchesParams{
		TenantID: tenantID, FromAt: from, ThroughAt: through, HomeIds: homeIDs, LocationID: &venue,
	})
	if err != nil {
		return WeekRead{}, fmt.Errorf("workhours: read the week's raw rows: %w", err)
	}
	// Every home person and every person a raw row names -- a superset of the people below -- their business days in
	// ONE statement (dayread.ReadPeople), over the rows' own days (Tap's span around the week, the loop below) joined
	// with the week's and the owning month's read windows widened as ledger.ParityCutoffs widens them (two days
	// before, four after): the grid's figures and its overtime month read these, not a statement of their own.
	named := slices.Clone(homeIDs)
	for _, r := range raw {
		if r.EmployeeID != nil && r.VenueID != nil {
			named = append(named, *r.EmployeeID)
		}
	}
	window := workweek.Range{From: monday.AddDays(-dayread.Tap.Before), Through: week.Sunday().AddDays(dayread.Tap.After + 2)}
	for _, need := range []workweek.Range{{From: monday, Through: week.Sunday()}, week.OwningMonth().ReadWindow()} {
		if lo := need.From.AddDays(-2); lo.Before(window.From) {
			window.From = lo
		}
		if hi := need.Through.AddDays(4); hi.After(window.Through) {
			window.Through = hi
		}
	}
	got, err := dayread.ReadPeople(ctx, q, tenantID, named, window.From, window.Through)
	if err != nil {
		return WeekRead{}, fmt.Errorf("workhours: read the business day: %w", err)
	}
	facts := make(map[uuid.UUID]workweek.CutoffOf, len(got))
	for id, f := range got {
		facts[id] = f.CutoffOf()
	}
	dayOf := func(person uuid.UUID, at time.Time) (workweek.Date, error) {
		if bd, ok := workweek.BusinessDayAt(at, zone, facts[person]); ok {
			return bd.Day, nil
		}
		return workweek.DateIn(at, zone), nil // tenant.RecordDay's fallback, the same named cost
	}

	byPerson := map[uuid.UUID]*Person{}
	for _, id := range homeIDs {
		byPerson[id] = &Person{EmployeeID: id, Home: true}
	}
	for _, r := range raw {
		if r.EmployeeID == nil || r.VenueID == nil {
			continue
		}
		d, err := dayOf(*r.EmployeeID, r.OccurredAt)
		if err != nil {
			return WeekRead{}, err
		}
		if !week.Contains(d) {
			continue
		}
		h, hasHome := homes[*r.EmployeeID]
		inUnit := UnitOf(h.Unit, hasHome, *r.VenueID).UnitText() == unit.UnitText()
		if !home[*r.EmployeeID] && !inUnit {
			continue
		}
		p := byPerson[*r.EmployeeID]
		if p == nil {
			p = &Person{EmployeeID: *r.EmployeeID}
			byPerson[*r.EmployeeID] = p
		}
		p.Punches = append(p.Punches, Punch{ID: r.ID, At: r.OccurredAt, Day: d, VenueID: *r.VenueID, Type: r.Type,
			Verdict: r.Verdict, Reviewed: r.Reviewed, InUnit: inUnit})
	}
	out := make([]Person, 0, len(byPerson))
	for _, p := range byPerson {
		out = append(out, *p)
	}
	slices.SortFunc(out, func(a, b Person) int { return bytes.Compare(a.EmployeeID[:], b.EmployeeID[:]) })
	return WeekRead{People: out, Homes: homes, Zone: zone, Cutoffs: facts, CutoffWindow: window}, nil
}

// wall is day's 00:00 in zone.
func wall(d workweek.Date, zone *time.Location) time.Time {
	return time.Date(d.Year, time.Month(d.Month), d.Day, 0, 0, 0, 0, zone)
}

func pgDate(d workweek.Date) pgtype.Date {
	return pgtype.Date{Time: time.Date(d.Year, time.Month(d.Month), d.Day, 0, 0, 0, 0, time.UTC), Valid: true}
}

func dateOf(d pgtype.Date) workweek.Date {
	if !d.Valid {
		return workweek.Date{}
	}
	return workweek.DateIn(d.Time, time.UTC)
}

// Late is the late counter (FD-4, ADR 0053 §2.3; worklock.LateCount is it): per person, the live raw rows beyond the
// snapshot's rows_seen, never below zero; a person the snapshot does not hold counts every raw row they have in the
// unit's week.
func Late(snap []store.ListWeekLockPeopleRow, live []Person) int {
	seen := make(map[uuid.UUID]int, len(snap))
	for _, p := range snap {
		seen[p.EmployeeID] = int(p.RowsSeen)
	}
	late := 0
	for _, p := range live {
		if n := p.RowsSeen() - seen[p.EmployeeID]; n > 0 {
			late += n
		}
	}
	return late
}
