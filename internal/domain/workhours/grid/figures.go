package grid

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/domain/ledger"
	"github.com/atknatk/tappa/internal/domain/overtime"
	"github.com/atknatk/tappa/internal/domain/parity"
	"github.com/atknatk/tappa/internal/domain/shifts"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/worklock"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
)

// ErrTooMany is a week whose countable read passed ledger.ReportEventCap: no figure is computed -- a grid that drew a cut
// read's minutes would not say they are short (§4.6's spirit), and a lock would freeze them.
var ErrTooMany = errors.New("workhours: too many records to compute this week")

// figures is one person's two results of the single path over one read (workhours/grid.go's file comment).
type figures struct {
	scoped parity.Result
	// full is a home person's every punch (the elsewhere box's input); zero for a visitor.
	full parity.Result
}

// countableRead is the week's reads the computation needs: the people's countable rows (the ±24 h widening of the FULL
// set, HR-REF §4.3.2/1 and EW-03 (b): the scoped set is a subset of this one read) and each person's dated cutoff.
type countableRead struct {
	rows   []store.ListCountablePunchesRow
	cutoff map[uuid.UUID]workweek.CutoffOf
	// month is the overtime month's reads when the grid's Fixed and Overtime columns are read (wideFor): the countable
	// rows and the cutoffs of the week's people over the month's read window, read ONCE for both -- rows and cutoff
	// above are the week's share of them. nil when the columns are not read. A month past the cap is tooMany alone:
	// the week is then read by itself, under its own cap, and the fold answers ErrTooMany without reading the month
	// again (the same people over the same window -- the same count).
	month *monthInputs
}

// monthInputs are the overtime fold's two reads, shared with the grid's week (m17-batch-bdrows).
type monthInputs struct {
	// ids are the people the two reads were for, in byte order: the fold takes the share only for exactly this set
	// (monthInputsOf) -- tooMany in particular is a count of these people's rows, and says nothing of another set's.
	ids     []uuid.UUID
	rows    []store.ListCountablePunchesRow
	cutoff  map[uuid.UUID]workweek.CutoffOf
	tooMany bool
}

// sortedIDs is ids cloned, in byte order, once each.
func sortedIDs(ids []uuid.UUID) []uuid.UUID {
	out := slices.Clone(ids)
	slices.SortFunc(out, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	return slices.Compact(out)
}

// prefetch reads the countable rows and the cutoffs of w's people in q (the caller's transaction); ErrTooMany past
// the cap. month, when set, is the overtime month's read window (wideFor): the two reads then run once over it and
// the week takes its share -- the rows inside the week's widened window, in the statement's order (employee_id,
// occurred_at, id), and the month's cutoffs, which answer every day the week asks as the week's own read would
// (ParityCutoffs reads From−2 .. Through+4, and a week's punches ask no day outside the week's). A month past the cap
// is not the week's refusal: the week is then read alone, as before, and the fold answers ErrTooMany from the mark.
func prefetch(ctx context.Context, q *store.Queries, gq workhours.GridQuery, w workhours.WeekRead, month *workweek.Range) (countableRead, error) {
	out := countableRead{cutoff: map[uuid.UUID]workweek.CutoffOf{}}
	if len(w.People) == 0 {
		return out, nil
	}
	ids := make([]uuid.UUID, 0, len(w.People))
	for _, p := range w.People {
		ids = append(ids, p.EmployeeID)
	}
	monday, sunday := gq.Week.Monday(), gq.Week.Sunday()
	fromAt := workweek.StartOfDay(monday, w.Zone).Add(-24 * time.Hour)
	untilAt := workweek.StartOfDay(sunday.AddDays(1), w.Zone).Add(24 * time.Hour)
	if month != nil {
		got, ok, err := monthPrefetch(ctx, q, gq.TenantID, w, ids, *month, fromAt, untilAt)
		if err != nil {
			return countableRead{}, err
		}
		if got.tooMany {
			out.month = &got
		}
		if ok {
			out.month = &got
			for _, r := range got.rows {
				if !r.OccurredAt.Before(fromAt) && r.OccurredAt.Before(untilAt) {
					out.rows = append(out.rows, r)
				}
			}
			out.cutoff = got.cutoff
			return out, nil
		}
	}
	unscoped := permission.ViewAll()
	rows, err := q.ListCountablePunches(ctx, store.ListCountablePunchesParams{
		TenantID:    gq.TenantID,
		FromAt:      fromAt,
		UntilAt:     untilAt,
		EmployeeIds: ids,
		// The grid's gate is the unit in view and the person in Rows (choice 4), not the report's predicate: the
		// statement's scope is the whole business, named as a view.
		ScopeAll:       unscoped.All(),
		ScopeLocations: unscoped.Locations(),
		RowLimit:       ledger.ReportEventCap + 1,
	})
	if err != nil {
		return countableRead{}, fmt.Errorf("workhours: read the countable punches: %w", err)
	}
	if len(rows) > ledger.ReportEventCap {
		return countableRead{}, ErrTooMany
	}
	out.rows = rows
	// The single path's cutoffs (ledger.ParityCutoffs, M17-34 B2): the reader Hours, Timesheet, the CSV and /v1 read --
	// here the week read's, which already holds them (cutoffsOf).
	cut, err := cutoffsOf(ctx, q, gq.TenantID, w, ids, workweek.Range{From: monday, Through: sunday})
	if err != nil {
		return countableRead{}, err
	}
	out.cutoff = cut
	return out, nil
}

// monthPrefetch is the month's two reads for the week's people: the countable rows over the month's read window
// widened by a day each side (the fold's own statement, overtime.go) and the cutoffs over the window. ok is false when
// the month's window does not hold the week's (no share to take) or the rows passed the cap (tooMany set): no cutoff
// is read then.
func monthPrefetch(ctx context.Context, q *store.Queries, tenantID uuid.UUID, w workhours.WeekRead, ids []uuid.UUID,
	window workweek.Range, weekFrom, weekUntil time.Time) (monthInputs, bool, error) {
	zone := w.Zone
	fromAt := workweek.StartOfDay(window.From, zone).Add(-24 * time.Hour)
	untilAt := workweek.StartOfDay(window.Through.AddDays(1), zone).Add(24 * time.Hour)
	if fromAt.After(weekFrom) || untilAt.Before(weekUntil) {
		return monthInputs{}, false, nil
	}
	unscoped := permission.ViewAll()
	rows, err := q.ListCountablePunches(ctx, store.ListCountablePunchesParams{
		TenantID:       tenantID,
		FromAt:         fromAt,
		UntilAt:        untilAt,
		EmployeeIds:    ids,
		ScopeAll:       unscoped.All(),
		ScopeLocations: unscoped.Locations(),
		RowLimit:       ledger.ReportEventCap + 1,
	})
	if err != nil {
		return monthInputs{}, false, fmt.Errorf("workhours: read the countable punches: %w", err)
	}
	if len(rows) > ledger.ReportEventCap {
		return monthInputs{ids: sortedIDs(ids), tooMany: true}, false, nil
	}
	cut, err := cutoffsOf(ctx, q, tenantID, w, ids, window)
	if err != nil {
		return monthInputs{}, false, err
	}
	return monthInputs{ids: sortedIDs(ids), rows: rows, cutoff: cut}, true, nil
}

// cutoffsOf is ledger.ParityCutoffs(ids, rng) taken from the week read (w.Cutoffs) when that read holds every one of
// ids and covers ParityCutoffs' own window (rng two days before, four after) -- by construction it does for the grid's
// week and its owning month -- and ParityCutoffs' own statement otherwise. A day inside both windows resolves alike.
func cutoffsOf(ctx context.Context, q *store.Queries, tenantID uuid.UUID, w workhours.WeekRead, ids []uuid.UUID,
	rng workweek.Range) (map[uuid.UUID]workweek.CutoffOf, error) {
	from, through := rng.From.AddDays(-2), rng.Through.AddDays(4)
	held := w.Cutoffs != nil && !w.CutoffWindow.From.After(from) && !w.CutoffWindow.Through.Before(through)
	out := make(map[uuid.UUID]workweek.CutoffOf, len(ids))
	for _, id := range ids {
		c, ok := w.Cutoffs[id]
		if !ok {
			held = false
			break
		}
		out[id] = c
	}
	if held {
		return out, nil
	}
	cut, err := ledger.ParityCutoffs(ctx, q, tenantID, ids, rng)
	if err != nil {
		return nil, fmt.Errorf("workhours: %w", err)
	}
	return cut, nil
}

// venueOf is a countable row's venue: its own, or its site's on a holding row (FD-19; K-30 -- a peer's row has no
// location_id).
func venueOf(r store.ListCountablePunchesRow) uuid.UUID {
	switch {
	case r.LocationID != nil:
		return *r.LocationID
	case r.SiteLocationID != nil:
		return *r.SiteLocationID
	}
	return uuid.Nil
}

// compute is the single path over the read, twice: the unit's punches of everyone (scoped) and every punch of the home
// staff (full). leave is the Q70 bit (nil: none). Pure: no read. Q99 (b): only head office's view (View.All) puts a
// partner venue's punch into the full run -- a branch view reads no partner punch (M17-04; GRP-1, 2026-12-09), so its
// elsewhere box is the business's own venues; a partner punch is never in the unit, so the scoped run is the same.
func compute(gq workhours.GridQuery, w workhours.WeekRead, read countableRead, leave func(uuid.UUID, workweek.Date) bool) (map[uuid.UUID]figures, error) {
	home := map[uuid.UUID]bool{}
	for _, p := range w.People {
		home[p.EmployeeID] = p.Home
	}
	var scoped, full []ledger.ParityPunch
	for _, r := range read.rows {
		if r.EmployeeID == nil {
			continue
		}
		id := *r.EmployeeID
		isHome, drawn := home[id]
		if !drawn {
			continue
		}
		venue := venueOf(r)
		p := ledger.ParityPunch{ID: r.ID, EmployeeID: id, At: r.OccurredAt, LocationID: venue,
			Direction: deref(r.Type), Source: deref(r.DirectionSource), Class: ledger.CountableClass(r.Verdict, deref(r.ReviewOutcome))}
		h, hasHome := w.Homes[id]
		if workhours.UnitOf(h.Unit, hasHome, venue).UnitText() == gq.Unit.UnitText() {
			scoped = append(scoped, p)
		}
		partner := r.LocationID == nil && r.SiteLocationID != nil
		if isHome && (gq.View.All() || !partner) {
			full = append(full, p)
		}
	}
	rng := workweek.Range{From: gq.Week.Monday(), Through: gq.Week.Sunday()}
	// The Q70 bit is a home row's alone (a visitor's row carries no leave, choice 11).
	homeLeave := func(id uuid.UUID, d workweek.Date) bool { return leave != nil && home[id] && leave(id, d) }
	s, err := ledger.ParityDays(scoped, read.cutoff, rng, w.Zone, homeLeave)
	if err != nil {
		return nil, fmt.Errorf("workhours: %w", err)
	}
	f, err := ledger.ParityDays(full, read.cutoff, rng, w.Zone, nil)
	if err != nil {
		return nil, fmt.Errorf("workhours: %w", err)
	}
	out := make(map[uuid.UUID]figures, len(w.People))
	for _, p := range w.People {
		out[p.EmployeeID] = figures{scoped: s[p.EmployeeID], full: f[p.EmployeeID]}
	}
	return out, nil
}

// minutesByDay is a result's minutes per day of the week (index 0 = Monday); days outside the week are dropped.
func minutesByDay(res parity.Result, week workweek.Week) [7]int64 {
	var out [7]int64
	for _, d := range res.Days {
		if i := dayIndex(week, d.Date); i >= 0 {
			out[i] += d.TotalMinutes
		}
	}
	return out
}

// dayIndex is d's index in week (0 = Monday), −1 outside it.
func dayIndex(week workweek.Week, d workweek.Date) int {
	for i := range 7 {
		if week.Monday().AddDays(i) == d {
			return i
		}
	}
	return -1
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// Freeze is worklock.Freezer (M17-31's TODO(M17-32)): the snapshot of a unit's week for the people the lock read, in
// the lock's own transaction, by the same computation the grid draws -- the snapshot is what the page showed at the
// lock's moment (ADR 0053 §2.2). The Q70 bit plays no part in a minute, so the minutes read no leave; the Phase E figures
// (lockFigures) are the overtime reader's own, credit included.
func (s *Service) Freeze(ctx context.Context, q *store.Queries, tenantID uuid.UUID, unit tenant.Unit, week workweek.Week, people []workhours.Person) (worklock.Snapshot, error) {
	w, err := workhours.ReadWeek(ctx, q, tenantID, unit, week)
	if err != nil {
		return worklock.Snapshot{}, err
	}
	w.People = people
	// Head office's figures (the lock is ActWeekLock's): the snapshot's elsewhere minutes include partner venues.
	gq := workhours.GridQuery{TenantID: tenantID, Unit: unit, Week: week, View: permission.ViewAll()}
	read, err := prefetch(ctx, q, gq, w, nil)
	if err != nil {
		return worklock.Snapshot{}, err
	}
	figs, err := compute(gq, w, read, nil)
	if err != nil {
		return worklock.Snapshot{}, err
	}
	phaseE, err := s.lockFigures(ctx, q, tenantID, unit, week, people)
	if err != nil {
		return worklock.Snapshot{}, err
	}
	var out worklock.Snapshot
	for _, p := range people {
		f := figs[p.EmployeeID]
		unitDays := minutesByDay(f.scoped, week)
		var fullDays [7]int64
		if p.Home {
			fullDays = minutesByDay(f.full, week)
		}
		var total int64
		for i := range 7 {
			total += unitDays[i]
			elsewhere := max(fullDays[i]-unitDays[i], 0)
			if unitDays[i] > 0 || elsewhere > 0 {
				out.Days = append(out.Days, worklock.SnapshotDay{EmployeeID: p.EmployeeID, Day: week.Monday().AddDays(i),
					UnitMinutes: unitDays[i], ElsewhereMinutes: elsewhere})
			}
		}
		out.People = append(out.People, worklock.SnapshotPerson{EmployeeID: p.EmployeeID, TotalMinutes: total,
			RowsSeen: int32(p.RowsSeen()), Home: p.Home, Figures: phaseE[p.EmployeeID]})
	}
	return out, nil
}

// lockFigures is each snapshot person's Phase E figures (M17-38 choice 10, M17-39 choice 6), in the lock's transaction:
// the overtime reader's week (Service.overtime -- the same reads, the same grid.Credits, the same single path; no second
// credit or contract computation, Kabul 6) in head office's figures (the lock is ActWeekLock's: every venue, partner
// venues counted, the credit's leave unscoped), and the unit's planned minutes from the Shifts grid's own path
// (shifts.PlannedMinutes). Whether the week is over is not frozen, so no rule and no instant are given: the reader then
// takes every week as not over, which no frozen column reads.
//
// nil when the business has no overtime reader (the release switch off, or the wiring handed no source): the rows are
// Phase D's, figures_version NULL. So are they when the month passed the countable cap (ErrTooMany): the week's own
// read is under its cap (Freeze read it), so the lock -- the payroll hours -- goes ahead, and a cut month read is not
// frozen; the Overtime page cannot net that month either (it says too many), and the week reads "not computed" (T8 (a)).
func (s *Service) lockFigures(ctx context.Context, q *store.Queries, tenantID uuid.UUID, unit tenant.Unit, week workweek.Week, people []workhours.Person) (map[uuid.UUID]*worklock.Figures, error) {
	if len(people) == 0 || s.overtimeOn == nil || s.credits == nil || s.weeks == nil || !s.overtimeOn(tenantID) {
		return nil, nil
	}
	ids := make([]uuid.UUID, 0, len(people))
	for _, p := range people {
		ids = append(ids, p.EmployeeID)
	}
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	ids = slices.Compact(ids)
	read, err := s.overtime(ctx, q, monthPre{}, OvertimeQuery{TenantID: tenantID, Month: week.OwningMonth(), People: ids,
		Partners: PartnersCounted, CreditView: permission.ViewAll()}, ids)
	switch {
	case errors.Is(err, ErrTooMany):
		return nil, nil
	case err != nil:
		return nil, err
	}
	plan, err := shifts.PlannedMinutes(ctx, q, tenantID, shifts.Unit{LocationID: unit.LocationID, DepartmentID: unit.DepartmentID}, week, ids)
	if err != nil {
		return nil, fmt.Errorf("workhours: the planned hours: %w", err)
	}
	weeks := make(map[uuid.UUID]overtime.WeekResult, len(read.people))
	for _, p := range read.people {
		for _, r := range p.Month.Weeks {
			if r.Week == week {
				weeks[p.EmployeeID] = r
			}
		}
	}
	out := make(map[uuid.UUID]*worklock.Figures, len(people))
	for _, p := range people {
		r, ok := weeks[p.EmployeeID]
		if !ok {
			return nil, fmt.Errorf("workhours: the overtime read has no week for a snapshot person")
		}
		if r.State == overtime.NotComputed {
			// The person's home week is locked before Phase E (a visitor here: the unit-week being locked is not locked,
			// so no home row is). Their standing at that lock is unknown, and an empty reason is not "eligible": this unit
			// keeps no figure for them either, and the row is Phase D's (T8 (a)).
			continue
		}
		f := &worklock.Figures{Version: worklock.FiguresVersion, Applies: r.Reason == "", Planned: plan[p.EmployeeID].Minutes}
		if p.Home {
			worked, unbucketed, credit := r.Worked, int32(r.Unbucketed), int16(r.CreditDays)
			f.Worked, f.Unbucketed, f.CreditDays = &worked, &unbucketed, &credit
			if f.Applies {
				owed := r.Owed
				f.Owed = &owed
			}
		}
		out[p.EmployeeID] = f
	}
	return out, nil
}

var _ worklock.Freezer = (*Service)(nil)

// OpenDays is worklock.DayFigures (the pre-lock list's (5)-(7), M17-31 choice 13): over the unit's week of the people
// the list read, by the computation the grid draws -- the unit's days of each person (the scoped run), the Q70 bit
// from head office's view (the list is ActWeekLock's). (5) counts a home row's punched leave days, (6) the days with a
// review warning, (7) the days whose raw records are neither 2 nor 4 with none pending -- the corner badge's tone, so a
// pending day is (1)'s alone. A failed leave read fails the list: a count that silently drops (5) would tell head office
// nothing is open.
func (s *Service) OpenDays(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, unit tenant.Unit, week workweek.Week, people []workhours.Person) (worklock.OpenDays, error) {
	q := store.New(tx)
	w, err := workhours.ReadWeek(ctx, q, tenantID, unit, week)
	if err != nil {
		return worklock.OpenDays{}, err
	}
	w.People = people
	gq := workhours.GridQuery{TenantID: tenantID, Unit: unit, Week: week, View: permission.ViewAll()}
	read, err := prefetch(ctx, q, gq, w, nil)
	if err != nil {
		return worklock.OpenDays{}, err
	}
	var leave func(uuid.UUID, workweek.Date) bool
	if s.labels != nil {
		var homes []uuid.UUID
		for _, p := range people {
			if p.Home {
				homes = append(homes, p.EmployeeID)
			}
		}
		if len(homes) > 0 {
			got, err := s.labels.DayLabels(ctx, tx, tenantID, gq.View, homes, workweek.Range{From: week.Monday(), Through: week.Sunday()})
			if err != nil {
				return worklock.OpenDays{}, fmt.Errorf("workhours: read the week's leave labels: %w", err)
			}
			on := map[uuid.UUID]map[workweek.Date]bool{}
			for _, l := range got {
				if on[l.EmployeeID] == nil {
					on[l.EmployeeID] = map[workweek.Date]bool{}
				}
				on[l.EmployeeID][l.Day] = true
			}
			leave = func(id uuid.UUID, d workweek.Date) bool { return on[id][d] }
		}
	}
	figs, err := compute(gq, w, read, leave)
	if err != nil {
		return worklock.OpenDays{}, err
	}
	return openDaysOf(figs, week), nil
}

// openDaysOf counts (5)-(7) over the scoped runs (the unit's days; a day outside the week is not counted).
func openDaysOf(figs map[uuid.UUID]figures, week workweek.Week) worklock.OpenDays {
	var out worklock.OpenDays
	for _, f := range figs {
		for _, d := range f.scoped.Days {
			if dayIndex(week, d.Date) < 0 {
				continue
			}
			if d.LeaveOnPunchedDay {
				out.LeaveOnPunched++
			}
			if len(d.Warnings) > 0 {
				out.ReviewDays++
			}
			if d.Raw > 0 && d.Pending == 0 && d.Raw != 2 && d.Raw != 4 {
				out.OddRawDays++
			}
		}
	}
	return out
}

var _ worklock.DayFigures = (*Service)(nil)
