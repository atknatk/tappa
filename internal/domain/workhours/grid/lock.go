package grid

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
)

// actionLock is the event word of a lock (00161).
const actionLock = "lock"

// elsewhereName is a peer venue's name the holding read could not give (ErrHoldingSiteLocationsTruncated) -- and the
// box's word when a snapshot's elsewhere day has no live venue left.
const elsewhereName = "Elsewhere"

// gridSnapshot is a locked week's figures, read in the grid's own transaction.
type gridSnapshot struct {
	locked bool
	// rows are the snapshot's people as read (the late counter's input).
	rows   []store.ListWeekLockPeopleRow
	people map[uuid.UUID]store.ListWeekLockPeopleRow
	days   map[uuid.UUID]map[workweek.Date]store.ListWeekLockDaysRow
}

// phaseD is a locked week whose snapshot predates Phase E: a row without figures_version (00163). Its rows carry no
// overtime figure; the reader does not guess one (ADR 0053 §2.2).
func (s gridSnapshot) phaseD() bool {
	if !s.locked {
		return false
	}
	for _, r := range s.rows {
		if r.FiguresVersion == nil {
			return true
		}
	}
	return false
}

// planned is a locked week whose every snapshot row carries planned minutes (version 2, 00164's _planned_from_v2).
func (s gridSnapshot) planned() bool {
	for _, r := range s.rows {
		if r.PlannedMinutes == nil {
			return false
		}
	}
	return true
}

// lockOf reads the unit-week's newest event into g.Lock and, when it is a lock, its snapshot.
func lockOf(ctx context.Context, q *store.Queries, gq workhours.GridQuery, w workhours.WeekRead, g *workhours.Grid) (gridSnapshot, error) {
	snap, err := snapshotOf(ctx, q, gq.TenantID, gq.Unit, gq.Week, func(ev store.ReadUnitWeekEventRow) error {
		g.Lock = workhours.Lock{Locked: true, At: ev.CreatedAt}
		name, err := q.ReadWorkHoursLockActor(ctx, store.ReadWorkHoursLockActorParams{TenantID: gq.TenantID, ID: ev.ActorID})
		switch {
		case err == nil:
			g.Lock.ActorName = name
		case !errors.Is(err, pgx.ErrNoRows):
			return fmt.Errorf("workhours: read the lock's actor: %w", err)
		}
		return nil
	})
	if err != nil || !snap.locked {
		return snap, err
	}
	g.Lock.Late = workhours.Late(snap.rows, w.People)
	return snap, nil
}

// snapshotOf is a unit-week's lock snapshot (ADR 0053 §2.2) -- the ONE reader of it: the grid's lockOf and the person
// card's days (person.go) both read it here. onLock runs between the event and the snapshot rows, when the newest event
// is a lock (the grid reads the actor's name there; nil reads nothing). Not locked: the zero snapshot.
func snapshotOf(ctx context.Context, q *store.Queries, tenantID uuid.UUID, unit tenant.Unit, week workweek.Week, onLock func(store.ReadUnitWeekEventRow) error) (gridSnapshot, error) {
	ev, err := q.ReadUnitWeekEvent(ctx, store.ReadUnitWeekEventParams{TenantID: tenantID, LocationID: unit.LocationID,
		DepartmentID: unit.DepartmentID, WeekStart: pgDate(week.Monday())})
	if errors.Is(err, pgx.ErrNoRows) {
		return gridSnapshot{}, nil
	}
	if err != nil {
		return gridSnapshot{}, fmt.Errorf("workhours: read the week's lock: %w", err)
	}
	if ev.Action != actionLock {
		return gridSnapshot{}, nil
	}
	if onLock != nil {
		if err := onLock(ev); err != nil {
			return gridSnapshot{}, err
		}
	}
	people, err := q.ListWeekLockPeople(ctx, store.ListWeekLockPeopleParams{TenantID: tenantID, LockID: ev.ID})
	if err != nil {
		return gridSnapshot{}, fmt.Errorf("workhours: read the snapshot: %w", err)
	}
	days, err := q.ListWeekLockDays(ctx, store.ListWeekLockDaysParams{TenantID: tenantID, LockID: ev.ID})
	if err != nil {
		return gridSnapshot{}, fmt.Errorf("workhours: read the snapshot's days: %w", err)
	}
	snap := gridSnapshot{locked: true, rows: people, people: make(map[uuid.UUID]store.ListWeekLockPeopleRow, len(people)),
		days: map[uuid.UUID]map[workweek.Date]store.ListWeekLockDaysRow{}}
	for _, p := range people {
		snap.people[p.EmployeeID] = p
	}
	for _, d := range days {
		if snap.days[d.EmployeeID] == nil {
			snap.days[d.EmployeeID] = map[workweek.Date]store.ListWeekLockDaysRow{}
		}
		snap.days[d.EmployeeID][workweek.DateIn(d.WorkDate.Time, time.UTC)] = d
	}
	return snap, nil
}

// frozen is the ONE place a row meets the snapshot, for the grid and the day modal alike (M17-35, Q99 (b)): in a
// locked week the snapshot's figures, the frozen elsewhere minutes ONLY in head office's view (view.All) -- a branch
// view keeps its live box of the business's own venues, because the frozen figure includes partner venues. An open
// week leaves the row live.
func frozen(row *workhours.Row, snap gridSnapshot, week workweek.Week, view permission.View) {
	if snap.locked {
		fromSnapshot(row, snap, week, view.All())
	}
}

// fromSnapshot puts a locked week's figures on a live row (choice 14): a person the snapshot holds draws its minutes --
// the unit's per day, the elsewhere per day, the total -- and keeps the live badges, rings and leave; a person it does
// not hold stays live and is marked. The snapshot's elsewhere minutes are head office's and include partner venues, so
// a branch view (frozenElsewhere false, Q99 (b)) keeps its live elsewhere box, the business's own venues: the frozen
// figure would tell a branch a partner's minutes.
func fromSnapshot(row *workhours.Row, snap gridSnapshot, week workweek.Week, frozenElsewhere bool) {
	if _, ok := snap.people[row.EmployeeID]; !ok {
		row.NotInSnapshot = true
		return
	}
	days := snap.days[row.EmployeeID]
	if !frozenElsewhere {
		for i := range 7 {
			row.Cells[i].Minutes = days[week.Monday().AddDays(i)].UnitMinutes
		}
		return
	}
	names := map[workweek.Date][]string{}
	for _, e := range row.Elsewhere {
		names[e.Date] = e.Venues
	}
	row.Elsewhere = nil
	for i := range 7 {
		d := week.Monday().AddDays(i)
		row.Cells[i].Minutes = days[d].UnitMinutes
		if e := days[d].ElsewhereMinutes; e > 0 && !row.Visitor {
			v := names[d]
			if len(v) == 0 {
				v = []string{elsewhereName}
			}
			row.Elsewhere = append(row.Elsewhere, workhours.ElsewhereDay{Date: d, Minutes: e, Venues: v})
		}
	}
}

// homeLocks is the lock of each person's HOME unit that week (PAGES §B.6), keyed by UnitText.
func homeLocks(ctx context.Context, q *store.Queries, gq workhours.GridQuery, w workhours.WeekRead) (map[string]bool, error) {
	seen := map[string]bool{}
	var units []string
	for _, p := range w.People {
		if h, ok := w.Homes[p.EmployeeID]; ok && !seen[h.Unit.UnitText()] {
			seen[h.Unit.UnitText()] = true
			units = append(units, h.Unit.UnitText())
		}
	}
	out := map[string]bool{}
	if len(units) == 0 {
		return out, nil
	}
	slices.Sort(units)
	weeks := make([]pgtype.Date, len(units))
	onward := make([]bool, len(units))
	for i := range units {
		weeks[i] = pgDate(gq.Week.Monday())
	}
	rows, err := q.ListUnitWeekStates(ctx, store.ListUnitWeekStatesParams{Units: units, Weeks: weeks, Onward: onward, TenantID: gq.TenantID})
	if err != nil {
		return nil, fmt.Errorf("workhours: read the home units' locks: %w", err)
	}
	for _, r := range rows {
		if r.Action == actionLock {
			out[tenant.Unit{LocationID: r.LocationID, DepartmentID: r.DepartmentID}.UnitText()] = true
		}
	}
	return out, nil
}

// siteNames is the peer venues' names (holding_site_locations, in the grid's transaction), read only in head office's
// view (Q99 (b): a branch view names no partner venue) and only when a row was made at one; nil when the read was cut
// off -- the box then says "Elsewhere" and still draws the minutes.
func siteNames(ctx context.Context, tx pgx.Tx, gq workhours.GridQuery, read countableRead) (map[uuid.UUID]string, error) {
	if !gq.View.All() {
		return nil, nil
	}
	peer := false
	for _, r := range read.rows {
		if r.LocationID == nil && r.SiteLocationID != nil {
			peer = true
		}
	}
	if !peer {
		return nil, nil
	}
	got, err := db.HoldingOn(tx).SiteLocations(ctx)
	if errors.Is(err, db.ErrHoldingSiteLocationsTruncated) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("workhours: read the peer venues: %w", err)
	}
	out := make(map[uuid.UUID]string, len(got))
	for id, l := range got {
		out[id] = l.Name
	}
	return out, nil
}

// elsewhereVenues is each day's elsewhere venues: the full run's areas other than the unit's venue, named, distinct and
// sorted; a peer venue the holding read did not name is "Elsewhere".
func elsewhereVenues(f figures, unit tenant.Unit, venueName map[uuid.UUID]string, sites map[uuid.UUID]string) map[workweek.Date][]string {
	out := map[workweek.Date][]string{}
	for _, d := range f.full.Days {
		var names []string
		for _, a := range d.Areas {
			id := uuid.UUID(a)
			if id == unit.LocationID || id == uuid.Nil {
				continue
			}
			n, ok := venueName[id]
			if !ok {
				n, ok = sites[id]
			}
			if !ok {
				n = elsewhereName
			}
			names = append(names, n)
		}
		slices.Sort(names)
		out[d.Date] = slices.Compact(names)
	}
	return out
}

func pgDate(d workweek.Date) pgtype.Date {
	return pgtype.Date{Time: time.Date(d.Year, time.Month(d.Month), d.Day, 0, 0, 0, 0, time.UTC), Valid: true}
}

// elsewhereDays is a home row's elsewhere box (HR-REF §4.3.5, PAGES §B.5.4; EW-01..05): per day, the full run's minutes
// less the unit's -- a day at or below zero is not there (EW-03) -- with the day's other venues, distinct and sorted.
func elsewhereDays(f figures, week workweek.Week, unit tenant.Unit, venueName, sites map[uuid.UUID]string) []workhours.ElsewhereDay {
	unitDays, fullDays := minutesByDay(f.scoped, week), minutesByDay(f.full, week)
	names := elsewhereVenues(f, unit, venueName, sites)
	var out []workhours.ElsewhereDay
	for i := range 7 {
		if e := fullDays[i] - unitDays[i]; e > 0 {
			d := week.Monday().AddDays(i)
			out = append(out, workhours.ElsewhereDay{Date: d, Minutes: e, Venues: names[d]})
		}
	}
	return out
}
