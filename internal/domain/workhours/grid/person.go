package grid

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/domain/ledger"
	"github.com/atknatk/tappa/internal/domain/parity"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
)

// personRead is everything personFold needs, read in one transaction.
type personRead struct {
	zone *time.Location
	rows []store.ListCountablePunchesRow
	cut  map[uuid.UUID]workweek.CutoffOf
	// homes is the person's home unit on each Monday of the range (absent: none that week); snaps its lock snapshot.
	homes map[workweek.Date]tenant.Unit
	snaps map[workweek.Date]gridSnapshot
	// venues are the business's own venues' names (every one: Q99 (b) names a venue out of the view); sites the peer
	// venues' (head office's view alone, nil when the holding read was cut off).
	venues, sites map[uuid.UUID]string
}

// Person reads one person's business days over a range for the card (workhours/person.go is the rule) in ONE
// transaction: the zone, the person's dated units, the countable read (one statement, ±24 h, the read cap), the cutoffs,
// the names, and each week's home-unit snapshot through snapshotOf -- the grid's own reader of it. The caller has
// already read the person's card in the same view (the card's gate); this reader does not answer whether they are in it.
func (s *Service) Person(ctx context.Context, q workhours.PersonQuery) (workhours.PersonDays, error) {
	if q.TenantID == uuid.Nil || q.EmployeeID == uuid.Nil {
		return workhours.PersonDays{}, ErrInvalid
	}
	if err := workhours.CheckRange(q.Range); err != nil {
		return workhours.PersonDays{}, err
	}
	var out workhours.PersonDays
	err := s.data.WithTenant(ctx, q.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		r, err := readPerson(ctx, tx, q)
		if err != nil {
			return err
		}
		out, err = personFold(q, r)
		return err
	})
	return out, err
}

func readPerson(ctx context.Context, tx pgx.Tx, pq workhours.PersonQuery) (personRead, error) {
	q := store.New(tx)
	clock, err := q.GetTenantClock(ctx, pq.TenantID)
	if err != nil {
		return personRead{}, fmt.Errorf("workhours: read the business's zone: %w", err)
	}
	zone, err := time.LoadLocation(clock.Timezone)
	if err != nil {
		return personRead{}, fmt.Errorf("workhours: load the business's zone: %w", err)
	}
	r := personRead{zone: zone, homes: map[workweek.Date]tenant.Unit{}, snaps: map[workweek.Date]gridSnapshot{}}

	// The person's home unit on each Monday: the grid's own unit read (ReadWeek's) and resolver, up to the last Monday.
	last := workweek.WeekOf(pq.Range.Through).Monday()
	history, err := q.ListEmployeeUnitAssignmentsUpTo(ctx, store.ListEmployeeUnitAssignmentsUpToParams{TenantID: pq.TenantID, AsOf: pgDate(last)})
	if err != nil {
		return personRead{}, fmt.Errorf("workhours: read the unit history: %w", err)
	}
	var own []tenant.UnitAssignment
	for _, h := range history {
		if h.EmployeeID == pq.EmployeeID {
			own = append(own, tenant.UnitAssignment{ID: h.ID, EmployeeID: h.EmployeeID,
				Unit:          tenant.Unit{LocationID: h.LocationID, DepartmentID: h.DepartmentID},
				EffectiveFrom: workweek.DateIn(h.EffectiveFrom.Time, time.UTC), CreatedAt: h.CreatedAt})
		}
	}
	for w := workweek.WeekOf(pq.Range.From); !w.Monday().After(pq.Range.Through); w = w.Next() {
		h, ok := tenant.ResolveUnits(own, w.Monday())[pq.EmployeeID]
		if !ok {
			continue
		}
		r.homes[w.Monday()] = h.Unit
		snap, err := snapshotOf(ctx, q, pq.TenantID, h.Unit, w, nil)
		if err != nil {
			return personRead{}, err
		}
		r.snaps[w.Monday()] = snap
	}

	// The card's gate is the person in the view (the card's read); every punch of theirs is read (choice 9), and every
	// venue is named (Q99 (b)): the statements' scope is the whole business, named as a view (the grid's form).
	unscoped := permission.ViewAll()
	rows, err := q.ListCountablePunches(ctx, store.ListCountablePunchesParams{
		TenantID:       pq.TenantID,
		FromAt:         workweek.StartOfDay(pq.Range.From, zone).Add(-24 * time.Hour),
		UntilAt:        workweek.StartOfDay(pq.Range.Through.AddDays(1), zone).Add(24 * time.Hour),
		EmployeeIds:    []uuid.UUID{pq.EmployeeID},
		ScopeAll:       unscoped.All(),
		ScopeLocations: unscoped.Locations(),
		RowLimit:       ledger.ReportEventCap + 1,
	})
	if err != nil {
		return personRead{}, fmt.Errorf("workhours: read the countable punches: %w", err)
	}
	if len(rows) > ledger.ReportEventCap {
		// The zone stays with the refusal: the day modal's person mode says "too many" in the business's zone.
		return personRead{zone: zone}, ErrTooMany
	}
	r.rows = rows
	if r.cut, err = ledger.ParityCutoffs(ctx, q, pq.TenantID, []uuid.UUID{pq.EmployeeID}, pq.Range); err != nil {
		return personRead{}, fmt.Errorf("workhours: %w", err)
	}
	units, err := q.ListShiftUnitsInView(ctx, store.ListShiftUnitsInViewParams{TenantID: pq.TenantID,
		ScopeAll: unscoped.All(), ScopeLocations: unscoped.Locations()})
	if err != nil {
		return personRead{}, fmt.Errorf("workhours: read the venue names: %w", err)
	}
	r.venues = map[uuid.UUID]string{}
	for _, u := range units {
		if u.DepartmentID == nil {
			r.venues[u.LocationID] = u.LocationName
		}
	}
	if pq.View.All() && slices.ContainsFunc(rows, isPartner) {
		got, err := db.HoldingOn(tx).SiteLocations(ctx)
		switch {
		case errors.Is(err, db.ErrHoldingSiteLocationsTruncated):
		case err != nil:
			return personRead{}, fmt.Errorf("workhours: read the peer venues: %w", err)
		default:
			r.sites = make(map[uuid.UUID]string, len(got))
			for id, l := range got {
				r.sites[id] = l.Name
			}
		}
	}
	return r, nil
}

// personKeeps is the person's rows the view reads: theirs, and for a branch no partner venue's (M17-04, GRP-1).
func personKeeps(pq workhours.PersonQuery, row store.ListCountablePunchesRow) bool {
	return row.EmployeeID != nil && *row.EmployeeID == pq.EmployeeID && (pq.View.All() || !isPartner(row))
}

// isPartner is a holding row: made at a peer business's venue (K-30 -- it has no location_id).
func isPartner(r store.ListCountablePunchesRow) bool {
	return r.LocationID == nil && r.SiteLocationID != nil
}

// personFold is the person's days from the read. Pure. Two runs of the single path: every punch the view reads (the
// day's live figure and pairs) and the ones in the home unit of their business day's week (a branch's locked day: the
// lock's unit minutes plus the live elsewhere -- the grid's frozenElsewhere rule, so a branch reads no partner minute
// from the snapshot).
func personFold(pq workhours.PersonQuery, r personRead) (workhours.PersonDays, error) {
	out := workhours.PersonDays{Range: pq.Range, Zone: r.zone}
	id := pq.EmployeeID
	cut := r.cut[id]
	var full, home []ledger.ParityPunch
	// inView is the records a branch counts its "to review" and "pending" from (a record at a venue out of the view
	// says nothing of itself -- security LOW on 61924f59, Q99 (b): name and minutes only); every record for head office.
	inView := map[[16]byte]bool{}
	pendingInView := map[workweek.Date]int{}
	// listed is each day's live records the view lists (the card's View opens such a day): a branch's own venues', head
	// office's every one. A record a hidden pair takes is struck off below -- the person mode lists it no more than
	// the card times it.
	listed := map[workweek.Date][][16]byte{}
	for _, row := range r.rows {
		if !personKeeps(pq, row) {
			continue
		}
		venue := venueOf(row)
		p := ledger.ParityPunch{ID: row.ID, EmployeeID: id, At: row.OccurredAt, LocationID: venue,
			Direction: deref(row.Type), Source: deref(row.DirectionSource), Class: ledger.CountableClass(row.Verdict, deref(row.ReviewOutcome))}
		full = append(full, p)
		shown := pq.View.Shows(venue)
		if shown {
			inView[row.ID] = true
		}
		if bd, ok := workweek.BusinessDayAt(row.OccurredAt, r.zone, cut); ok {
			// The engine's own bucketing (parity.bucketOf is BusinessDayAt): the in-view count lands on the engine's day.
			if shown && p.Class == parity.Pending {
				pendingInView[bd.Day]++
			}
			if shown || isPartner(row) {
				listed[bd.Day] = append(listed[bd.Day], row.ID)
			}
			if h, ok := r.homes[workweek.WeekOf(bd.Day).Monday()]; ok && workhours.UnitOf(h, true, venue).UnitText() == h.UnitText() {
				home = append(home, p)
			}
		}
	}
	fullRun, err := ledger.ParityDays(full, r.cut, pq.Range, r.zone, nil)
	if err != nil {
		return workhours.PersonDays{}, fmt.Errorf("workhours: %w", err)
	}
	homeRun, err := ledger.ParityDays(home, r.cut, pq.Range, r.zone, nil)
	if err != nil {
		return workhours.PersonDays{}, fmt.Errorf("workhours: %w", err)
	}
	res := fullRun[id]
	out.Unbucketed = res.Unbucketed
	homeMinutes := map[workweek.Date]int64{}
	for _, d := range homeRun[id].Days {
		homeMinutes[d.Date] = d.TotalMinutes
	}
	name := func(area [16]byte) (string, bool) {
		u := uuid.UUID(area)
		if u == uuid.Nil {
			return "", false
		}
		if n, ok := r.venues[u]; ok {
			return n, true
		}
		if n, ok := r.sites[u]; ok {
			return n, true
		}
		return elsewhereName, true
	}
	// frozen is a locked day's figure for the view (live: the day's live minutes), and whether the snapshot holds the
	// person that week.
	frozen := func(d workweek.Date, live int64) (minutes int64, locked, after bool) {
		snap, ok := r.snaps[workweek.WeekOf(d).Monday()]
		if !ok || !snap.locked {
			return live, false, false
		}
		if _, held := snap.people[id]; !held {
			return live, false, true
		}
		sd := snap.days[id][d]
		if pq.View.All() {
			return sd.UnitMinutes + sd.ElsewhereMinutes, true, false
		}
		return sd.UnitMinutes + max(live-homeMinutes[d], 0), true, false
	}
	seen := map[workweek.Date]bool{}
	for _, d := range res.Days {
		day := workhours.PersonDay{Date: d.Date, Start: d.Start, Review: len(d.Warnings), Pending: d.Pending}
		if !pq.View.All() {
			day.Review, day.Pending = 0, pendingInView[d.Date]
			for _, w := range d.Warnings {
				if inView[w.PunchID] {
					day.Review++
				}
			}
		}
		day.Minutes, day.Locked, day.AfterLock = frozen(d.Date, d.TotalMinutes)
		var names []string
		for _, a := range d.Areas {
			if n, ok := name(a); ok {
				names = append(names, n)
			}
		}
		slices.Sort(names)
		day.Areas = slices.Compact(names)
		// THE MASKED PAIRS ARE ONE LINE (security LOW on 61924f59): a branch reads the out-of-view venue's minutes, never
		// how many pairs made them, nor whether one is open -- every masked pair of the day folds into one, after the
		// shown ones, no times, no Open.
		var masked *workhours.PersonPair
		hiddenEnd := map[[16]byte]bool{}
		for _, p := range d.Pairs {
			if p.Expansion {
				continue
			}
			if !pq.View.All() && (!pq.View.Shows(uuid.UUID(p.In.Area)) || (!p.Open && !pq.View.Shows(uuid.UUID(p.Out.Area)))) {
				if masked == nil {
					masked = &workhours.PersonPair{Masked: true}
				}
				masked.Minutes += p.Minutes
				hiddenEnd[p.In.ID] = true
				if !p.Open {
					hiddenEnd[p.Out.ID] = true
				}
				continue
			}
			day.Pairs = append(day.Pairs, workhours.PersonPair{In: p.In.At, Out: p.Out.At, Open: p.Open, Minutes: p.Minutes})
		}
		if masked != nil {
			day.Pairs = append(day.Pairs, *masked)
		}
		day.Viewable = slices.ContainsFunc(listed[d.Date], func(id [16]byte) bool { return !hiddenEnd[id] })
		seen[d.Date] = true
		out.Days = append(out.Days, day)
	}
	// A locked day the snapshot holds with no live punch left (a record voided after the lock) is still the lock's.
	for _, snap := range r.snaps {
		if !snap.locked {
			continue
		}
		if _, held := snap.people[id]; !held {
			continue
		}
		for d, sd := range snap.days[id] {
			if seen[d] || !pq.Range.Contains(d) || sd.UnitMinutes+sd.ElsewhereMinutes == 0 {
				continue
			}
			day := workhours.PersonDay{Date: d}
			day.Minutes, day.Locked, _ = frozen(d, 0)
			if day.Minutes == 0 {
				continue
			}
			out.Days = append(out.Days, day)
		}
	}
	slices.SortFunc(out.Days, func(a, b workhours.PersonDay) int { return a.Date.Compare(b.Date) })
	for _, d := range out.Days {
		out.Total += d.Minutes
	}
	return out, nil
}
