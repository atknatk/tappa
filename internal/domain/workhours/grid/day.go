package grid

// day.go -- M17-35's day modal reader (docs/plan/m17-ik.md M17-35; PAGES §B.8; internal/domain/workhours day.go has the
// types). ONE transaction, the grid's own read first:
//
//	the gate         readWeek(unit, the day's week, only = the person) -- the person is one of the unit's week row set
//	                 (Rows) or the answer is ErrUnknownPerson, before anything else about them is read (choice 2). A
//	                 person out of scope, outside the row set and one who does not exist are that one answer.
//	the row          the grid's row of the person from that read (the one-row read): the footer's "Worked", the lock
//	                 flag (the home unit's that week, the page's when there is none -- PAGES §B.6) and the refreshed
//	                 grid row after a write (choice 13). A locked week's figures come from frozen() -- the grid's one
//	                 view split, so a branch view never reads the snapshot's elsewhere minutes (Q99 (b)).
//	the window       H(D) and H(D+1) from the single path's cutoffs (ledger.ParityCutoffs, the read the row used) through
//	                 workweek.BusinessDayAt -- the client computes no window (choice 3).
//	the list         the person's countable rows of the read whose business day is D, by the grid's rule (UnitOf):
//	                 the unit's in unit mode, the other venues' in elsewhere mode (one venue scopes the list, several
//	                 unscope it -- choice 9). A branch view lists no partner punch at all and, for an own venue it does
//	                 not see, draws a sentence with the venue's name and minutes instead of the rows (Q99 (b)).
//	the planned day  the person's live slices on D at every unit (choice 8).
//
// The display pairing is parity.Display (the recorded direction, a picture); the warnings are the engine's on the
// unit's run (unit mode only: in elsewhere mode they belong to another unit's view, PAGES §B.8.3). The suggestion is
// workhours.SuggestCheckIns over the display rows and the slices, every time measured from H(D) with
// workhours.MinutesFrom on instants -- a planned slice's wall clocks are made instants in the zone first, so a DST
// night measures both sides the same way.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/atknatk/tappa/internal/domain/ledger"
	"github.com/atknatk/tappa/internal/domain/parity"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/store"
)

// ErrUnknownPerson is a day modal of a person who is not one of the unit's week row set -- out of the reader's scope,
// in no row of the unit that week, or not there at all: one answer for the three (Kabul 1).
var ErrUnknownPerson = errors.New("workhours: no such person in this unit's week")

// suggestCheckIns is the suggestion's pure function (internal/domain/workhours suggest.go), named once here.
var suggestCheckIns = workhours.SuggestCheckIns

// Day reads one person's work day for the modal (the file's comment).
func (s *Service) Day(ctx context.Context, q workhours.DayQuery) (workhours.Day, error) {
	if q.Mode == workhours.DayPerson {
		return s.PersonDay(ctx, q)
	}
	if q.TenantID == uuid.Nil || q.Unit.LocationID == uuid.Nil || q.EmployeeID == uuid.Nil || !q.Day.Valid() ||
		(q.Mode != workhours.DayUnit && q.Mode != workhours.DayElsewhere) || !q.View.Shows(q.Unit.LocationID) {
		return workhours.Day{}, ErrInvalid
	}
	q.Week = workweek.WeekOf(q.Day)
	var out workhours.Day
	err := s.data.WithTenant(ctx, q.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		out, err = s.day(ctx, tx, q)
		return err
	})
	return out, err
}

func (s *Service) day(ctx context.Context, tx pgx.Tx, q workhours.DayQuery) (workhours.Day, error) {
	wr, err := s.readWeek(ctx, tx, q.GridQuery, q.EmployeeID, nil)
	if err != nil {
		return workhours.Day{}, err
	}
	if len(wr.week.People) != 1 {
		return workhours.Day{}, ErrUnknownPerson
	}
	person := wr.week.People[0]
	out := workhours.Day{Date: q.Day, Mode: q.Mode, Zone: wr.week.Zone, PageLock: wr.grid.Lock, Locked: wr.grid.Lock.Locked,
		Overtime: wr.grid.Overtime, Planned: wr.grid.Planned}
	home, hasHome := wr.week.Homes[q.EmployeeID]
	if len(wr.grid.Rows) == 1 {
		out.Row = wr.grid.Rows[0]
		if hasHome {
			out.Locked = out.Row.HomeLocked
		}
	}
	if a, ok := wr.about[q.EmployeeID]; ok && a.PositionName != nil && !out.Row.Limited {
		out.Position = *a.PositionName
	}
	if out.Shifts, err = plannedSlices(ctx, store.New(tx), q, wr.week.Zone); err != nil {
		return workhours.Day{}, err
	}
	if wr.grid.TooMany {
		out.TooMany = true
		return out, nil
	}
	cut := wr.read.cutoff[q.EmployeeID]
	out.Start, out.End, out.Cutoff, out.Window = window(q.Day, wr.week.Zone, cut)
	i := dayIndex(q.Week, q.Day)
	if q.Mode == workhours.DayUnit {
		out.Worked = out.Row.Cells[i].Minutes
	} else {
		for _, e := range out.Row.Elsewhere {
			if e.Date == q.Day {
				out.Worked += e.Minutes
			}
		}
	}

	f := wr.figs[q.EmployeeID]
	if q.Mode == workhours.DayUnit {
		for _, d := range f.scoped.Days {
			if d.Date == q.Day {
				out.Warnings, out.LeaveOnPunchedDay = d.Warnings, d.LeaveOnPunchedDay
			}
		}
	}
	listed, hidden, err := s.dayPunches(q, wr, person.Home, home.Unit, hasHome, cut)
	if err != nil {
		return workhours.Day{}, err
	}
	out.Hidden = hidden
	byID := make(map[[16]byte]*workhours.DayPunch, len(listed.punches))
	engine := make([]parity.Punch, 0, len(listed.punches))
	for k := range listed.punches {
		p := &listed.punches[k]
		for _, w := range out.Warnings {
			if w.PunchID == [16]byte(p.ID) {
				p.Warnings = append(p.Warnings, w)
			}
		}
		byID[[16]byte(p.ID)] = p
		engine = append(engine, parity.Punch{ID: [16]byte(p.ID), At: p.At, Direction: p.Direction, Class: p.Class})
	}
	side := func(p *parity.Punch) *workhours.DayPunch {
		if p == nil {
			return nil
		}
		return byID[p.ID]
	}
	for _, r := range parity.Display(engine) {
		out.Rows = append(out.Rows, workhours.DayRow{In: side(r.In), Out: side(r.Out), Undirected: side(r.Undirected)})
	}
	out.ElsewhereVenues, out.ScopedTo = listed.venues, listed.scopedTo
	if out.Window {
		out.Suggestions = suggestions(out, listed.scopeVenue, wr.venueName)
	}
	return out, nil
}

// listedDay is the modal's list and what the elsewhere mode says about it.
type listedDay struct {
	punches  []workhours.DayPunch
	venues   []string
	scopedTo string
	// scopeVenue is the modal's scope venue -- the unit's, or the one elsewhere venue the list is scoped to when it is
	// the business's own; uuid.Nil when the list is unscoped or scoped to a partner venue (the suggestion's fallback
	// area: a check-in is never suggested at a partner venue, K-39).
	scopeVenue uuid.UUID
}

// dayPunches is the day's list (the file's comment): the read's countable rows of the person whose business day is D.
func (s *Service) dayPunches(q workhours.DayQuery, wr weekRead, isHome bool, home tenant.Unit, hasHome bool, cut workweek.CutoffOf) (listedDay, []workhours.DayVenue, error) {
	zone := wr.week.Zone
	type candidate struct {
		row    store.ListCountablePunchesRow
		venue  uuid.UUID
		inUnit bool
		peer   bool
	}
	var day []candidate
	var all []store.ListCountablePunchesRow
	for _, r := range wr.read.rows {
		if r.EmployeeID == nil || *r.EmployeeID != q.EmployeeID {
			continue
		}
		peer := r.LocationID == nil && r.SiteLocationID != nil
		if peer && !q.View.All() {
			// Q99 (b): a branch view reads no partner punch -- not in a list, not in a sentence, not in a figure.
			continue
		}
		all = append(all, r)
		bd, ok := workweek.BusinessDayAt(r.OccurredAt, zone, cut)
		if !ok || bd.Day != q.Day {
			continue
		}
		v := venueOf(r)
		day = append(day, candidate{row: r, venue: v, peer: peer,
			inUnit: workhours.UnitOf(home, hasHome, v).UnitText() == q.Unit.UnitText()})
	}
	var out listedDay
	var keep []candidate
	switch q.Mode {
	case workhours.DayUnit:
		out.scopeVenue = q.Unit.LocationID
		for _, c := range day {
			if c.inUnit {
				keep = append(keep, c)
			}
		}
	case workhours.DayElsewhere:
		if !isHome {
			// A visitor's row has no elsewhere box (choice 9, M17-34's): nothing to list.
			return out, nil, nil
		}
		var away []uuid.UUID
		for _, c := range day {
			if !c.inUnit && !slices.Contains(away, c.venue) {
				away = append(away, c.venue)
			}
		}
		for _, v := range away {
			out.venues = append(out.venues, s.venueWord(wr, v))
		}
		slices.Sort(out.venues)
		out.venues = slices.Compact(out.venues)
		if len(away) == 1 {
			out.scopedTo = s.venueWord(wr, away[0])
			if _, own := wr.venueName[away[0]]; own {
				out.scopeVenue = away[0]
			}
			for _, c := range day {
				if c.venue == away[0] {
					keep = append(keep, c)
				}
			}
		} else {
			keep = day
		}
	}
	// Q99 (b): an own venue the branch view does not show is a sentence (its name and the person's minutes there),
	// never its rows. A partner venue never reaches here in a branch view (above).
	var hidden []workhours.DayVenue
	if !q.View.All() {
		var unseen []uuid.UUID
		keep = slices.DeleteFunc(keep, func(c candidate) bool {
			if c.peer || q.View.Shows(c.venue) {
				return false
			}
			if !slices.Contains(unseen, c.venue) {
				unseen = append(unseen, c.venue)
			}
			return true
		})
		for _, v := range unseen {
			m, err := venueMinutes(all, v, q, wr)
			if err != nil {
				return listedDay{}, nil, err
			}
			hidden = append(hidden, workhours.DayVenue{Name: s.venueWord(wr, v), Minutes: m})
		}
		slices.SortFunc(hidden, func(a, b workhours.DayVenue) int { return strings.Compare(a.Name, b.Name) })
	}
	for _, c := range keep {
		r := c.row
		p := workhours.DayPunch{ID: r.ID, At: r.OccurredAt, Direction: parity.ParseDirection(deref(r.Type)), VenueID: c.venue,
			VenueName: s.venueWord(wr, c.venue), Partner: c.peer, Manual: r.Channel == "manual", Channel: r.Channel,
			Class: ledger.CountableClass(r.Verdict, deref(r.ReviewOutcome))}
		switch {
		case p.Class == parity.Pending:
			p.Approval = workhours.Pending
		case p.Class == parity.Listed:
			p.Approval = workhours.Rejected
		case p.Manual || r.Verdict == "flag":
			p.Approval = workhours.Approved
		}
		out.punches = append(out.punches, p)
	}
	return out, hidden, nil
}

// venueWord is a venue's name: the business's own venues by the unit list, a peer venue by holding_site_locations
// (head office only, K-39 -- the name alone); "Elsewhere" when neither names it.
func (s *Service) venueWord(wr weekRead, v uuid.UUID) string {
	if n, ok := wr.venueName[v]; ok {
		return n
	}
	if n, ok := wr.sites[v]; ok {
		return n
	}
	return elsewhereName
}

// venueMinutes is the person's minutes of the day at one venue -- that venue's Work Hours figure (the punches the venue
// unit takes: the person's home is not there), by the single path's one computation over the read.
func venueMinutes(rows []store.ListCountablePunchesRow, venue uuid.UUID, q workhours.DayQuery, wr weekRead) (int64, error) {
	var ps []ledger.ParityPunch
	for _, r := range rows {
		if venueOf(r) != venue {
			continue
		}
		ps = append(ps, ledger.ParityPunch{ID: r.ID, EmployeeID: q.EmployeeID, At: r.OccurredAt, LocationID: venue,
			Direction: deref(r.Type), Source: deref(r.DirectionSource), Class: ledger.CountableClass(r.Verdict, deref(r.ReviewOutcome))})
	}
	got, err := ledger.ParityDays(ps, wr.read.cutoff, workweek.Range{From: q.Day, Through: q.Day}, wr.week.Zone, nil)
	if err != nil {
		return 0, fmt.Errorf("workhours: %w", err)
	}
	var m int64
	for _, d := range got[q.EmployeeID].Days {
		if d.Date == q.Day {
			m += d.TotalMinutes
		}
	}
	return m, nil
}

// window is business day D's [H(D), H(D+1)) by THE bucketing rule (workweek.BusinessDayAt): the instant of D's cutoff
// on D is asked, and its business day is D's when it opens D. A cutoff that does not resolve, or a D that holds no
// instant (the midnight-gap case BusinessDayAt names), is no window -- never a guessed one.
func window(d workweek.Date, zone *time.Location, cut workweek.CutoffOf) (start, end time.Time, cutoff time.Duration, ok bool) {
	if zone == nil || cut == nil {
		return time.Time{}, time.Time{}, 0, false
	}
	h, ok := cut(d)
	if !ok {
		return time.Time{}, time.Time{}, 0, false
	}
	at := workweek.StartOfDay(d, zone)
	at = time.Date(at.Year(), at.Month(), at.Day(), int(h/time.Hour), int(h%time.Hour/time.Minute), 0, 0, zone)
	bd, ok := workweek.BusinessDayAt(at, zone, cut)
	if !ok || bd.Day != d {
		return time.Time{}, time.Time{}, 0, false
	}
	return bd.Start, bd.End, h, true
}

// plannedSlices is the person's live slices on the day at every unit (ListLivePersonShiftsOnDays, the person × day
// reader): a slice is on its work_date (the day it starts), an overnight one ends the next day and a 00:00 end is the
// next midnight (shiftplan's rule).
func plannedSlices(ctx context.Context, q *store.Queries, dq workhours.DayQuery, zone *time.Location) ([]workhours.DayShift, error) {
	rows, err := q.ListLivePersonShiftsOnDays(ctx, store.ListLivePersonShiftsOnDaysParams{TenantID: dq.TenantID,
		EmployeeID: dq.EmployeeID, Days: []pgtype.Date{pgDate(dq.Day)}})
	if err != nil {
		return nil, fmt.Errorf("workhours: read the planned shifts: %w", err)
	}
	out := make([]workhours.DayShift, 0, len(rows))
	for _, r := range rows {
		if !r.StartTime.Valid || !r.EndTime.Valid {
			continue
		}
		start := int(r.StartTime.Microseconds / int64(time.Minute/time.Microsecond))
		end := int(r.EndTime.Microseconds / int64(time.Minute/time.Microsecond))
		endDay := dq.Day
		if end <= start {
			endDay = dq.Day.AddDays(1)
		}
		unit := r.LocationName
		if r.DepartmentName != nil {
			unit += " · " + *r.DepartmentName
		}
		s := workhours.DayShift{Start: start, End: end, Unit: unit, From: wallAt(dq.Day, start, zone), Until: wallAt(endDay, end, zone)}
		if end == 0 {
			s.End = 1440
		}
		out = append(out, s)
	}
	return out, nil
}

// wallAt is the instant of minute m of day d's wall clock in zone (time.Date's normalisation in a spring gap).
func wallAt(d workweek.Date, m int, zone *time.Location) time.Time {
	return time.Date(d.Year, time.Month(d.Month), d.Day, m/60, m%60, 0, 0, zone)
}

// suggestions are the day's suggested check-ins (choice 12): every display row with a check-out and no check-in is an
// orphan, every slice a candidate, both measured from H(D) on instants (MinutesFrom). The area is the check-out's own
// venue (SC-04: the check-in is written where the check-out was), else the modal's scope venue when it is one of the
// business's own (own: the unit list's venues). A partner venue's check-out gets no suggestion at all -- its check-in
// would be a manual record of the partner's venue, which the business never writes (K-39) -- and a row whose area
// does not resolve to an own venue gets none either.
func suggestions(d workhours.Day, scopeVenue uuid.UUID, own map[uuid.UUID]string) []workhours.DaySuggestion {
	orphans, shifts := suggestionInputs(d, scopeVenue, own)
	var out []workhours.DaySuggestion
	for _, g := range suggestCheckIns(orphans, shifts, workhours.MinutesFrom(d.Start, d.End)) {
		out = append(out, workhours.DaySuggestion{Row: g.Pair, At: d.Start.Add(time.Duration(g.Start) * time.Minute), VenueID: g.Area})
	}
	return out
}

// suggestionInputs is suggestions' two sides on H(D)'s line: the orphans and the candidate slices, both measured with
// MinutesFrom on instants. No orphan, no candidates (nil, nil).
func suggestionInputs(d workhours.Day, scopeVenue uuid.UUID, own map[uuid.UUID]string) ([]workhours.SuggestOrphan, []workhours.SuggestShift) {
	var orphans []workhours.SuggestOrphan
	for i, r := range d.Rows {
		if r.In != nil || r.Out == nil || r.Out.Partner {
			continue
		}
		area := r.Out.VenueID
		if area == uuid.Nil {
			if _, ok := own[scopeVenue]; !ok {
				continue
			}
			area = scopeVenue
		}
		orphans = append(orphans, workhours.SuggestOrphan{Pair: i, Out: workhours.MinutesFrom(d.Start, r.Out.At), Area: area})
	}
	if len(orphans) == 0 {
		return nil, nil
	}
	shifts := make([]workhours.SuggestShift, 0, len(d.Shifts))
	for _, s := range d.Shifts {
		shifts = append(shifts, workhours.SuggestShift{Start: workhours.MinutesFrom(d.Start, s.From), End: workhours.MinutesFrom(d.Start, s.Until)})
	}
	return orphans, shifts
}
