package grid

// personday.go -- the day modal's PERSON mode (M17-36 choice 9; M17-35's Kabul 15, moved here): the person card's
// *View*. ONE transaction, the card table's own read (readPerson over the one day) first:
//
//	the gate         the caller's: the card route's view (the card opens only for a person of the view -- an
//	                 out-of-view person and one who does not exist are its one 404). There is no unit.
//	the figure       personFold's day: the card row's minutes (a locked week's from the home unit's snapshot), so the
//	                 modal's "Worked" is the card's number, never a second computation.
//	the lock         the person's HOME unit's that week (the modal's rule when there is no page).
//	the list         every punch of theirs whose business day is D, at every venue; a branch reads no partner punch
//	                 and draws an own venue it does not see as a sentence with its name and the person's minutes there
//	                 (Q99 (b)) -- never its rows.
//	the warnings     the engine's on the person's run of the day, only for the records the modal lists.
//
// No suggestion and no add link: the card has no Add transaction (M17-30's hand-off, choice 12). Each listed record's
// write keeps its own rules -- the void's bin is the void's own answer on that record's unit-week (scope and lock).

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/domain/ledger"
	"github.com/atknatk/tappa/internal/domain/parity"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/store"
)

// PersonDay reads one person's work day for the card's View (the file's comment). q.View is the card route's view.
func (s *Service) PersonDay(ctx context.Context, q workhours.DayQuery) (workhours.Day, error) {
	if q.TenantID == uuid.Nil || q.EmployeeID == uuid.Nil || !q.Day.Valid() || q.Mode != workhours.DayPerson {
		return workhours.Day{}, ErrInvalid
	}
	var out workhours.Day
	err := s.data.WithTenant(ctx, q.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		out, err = personDay(ctx, tx, q)
		return err
	})
	return out, err
}

func personDay(ctx context.Context, tx pgx.Tx, q workhours.DayQuery) (workhours.Day, error) {
	pq := workhours.PersonQuery{TenantID: q.TenantID, EmployeeID: q.EmployeeID, Range: workweek.Range{From: q.Day, Through: q.Day}, View: q.View}
	r, err := readPerson(ctx, tx, pq)
	out := workhours.Day{Date: q.Day, Mode: workhours.DayPerson, Zone: r.zone}
	if errors.Is(err, ErrTooMany) {
		out.TooMany = true
		return out, nil
	}
	if err != nil {
		return workhours.Day{}, err
	}
	sq := store.New(tx)
	people, err := sq.ListShiftGridPeople(ctx, store.ListShiftGridPeopleParams{TenantID: q.TenantID, Ids: []uuid.UUID{q.EmployeeID}})
	if err != nil {
		return workhours.Day{}, fmt.Errorf("workhours: read the person: %w", err)
	}
	for _, p := range people {
		out.Row.Name = p.FullName
		if p.PositionName != nil {
			out.Position = *p.PositionName
		}
	}
	if snap, ok := r.snaps[workweek.WeekOf(q.Day).Monday()]; ok {
		out.Locked = snap.locked
	}
	if out.Shifts, err = plannedSlices(ctx, sq, q, r.zone); err != nil {
		return workhours.Day{}, err
	}
	if err := personDayFold(q, r, &out); err != nil {
		return workhours.Day{}, err
	}
	return out, nil
}

// personDayFold is the person mode's day from the read (pure): the window, the card's figure, the list, the warnings
// and the hidden venues' sentences.
func personDayFold(q workhours.DayQuery, r personRead, out *workhours.Day) error {
	pq := workhours.PersonQuery{TenantID: q.TenantID, EmployeeID: q.EmployeeID, Range: workweek.Range{From: q.Day, Through: q.Day}, View: q.View}
	cut := r.cut[q.EmployeeID]
	out.Start, out.End, out.Cutoff, out.Window = window(q.Day, r.zone, cut)
	folded, err := personFold(pq, r)
	if err != nil {
		return err
	}
	for _, d := range folded.Days {
		if d.Date == q.Day {
			out.Worked = d.Minutes
		}
	}

	var full []ledger.ParityPunch
	for _, row := range r.rows {
		if personKeeps(pq, row) {
			full = append(full, ledger.ParityPunch{ID: row.ID, EmployeeID: q.EmployeeID, At: row.OccurredAt, LocationID: venueOf(row),
				Direction: deref(row.Type), Source: deref(row.DirectionSource), Class: ledger.CountableClass(row.Verdict, deref(row.ReviewOutcome))})
		}
	}
	run, err := ledger.ParityDays(full, r.cut, pq.Range, r.zone, nil)
	if err != nil {
		return fmt.Errorf("workhours: %w", err)
	}
	var day parity.Day
	for _, d := range run[q.EmployeeID].Days {
		if d.Date == q.Day {
			day = d
		}
	}
	// THE CARD'S PAIR RULE (security MEDIUM on fd82132c, Q99 (b)): a pair with an end at a venue out of a branch's view
	// is hidden WHOLE -- both ends, the in-view one too -- and its minutes are the out-of-view venue's sentence. Hiding
	// punch by punch let a branch subtract the listed pairs and the sentences from "Worked" and read the hidden end's
	// time off a cross-venue pair. Head office hides nothing.
	hiddenEnd := map[[16]byte]bool{}
	minutesAt := map[uuid.UUID]int64{}
	var unseen []uuid.UUID
	see := func(v uuid.UUID) {
		if !slices.Contains(unseen, v) {
			unseen = append(unseen, v)
		}
	}
	if !q.View.All() {
		for _, p := range day.Pairs {
			if p.Expansion {
				continue
			}
			in, out := uuid.UUID(p.In.Area), uuid.UUID(p.Out.Area)
			away := in
			switch {
			case !q.View.Shows(in):
			case !p.Open && !q.View.Shows(out):
				away = out
			default:
				continue
			}
			hiddenEnd[p.In.ID] = true
			if !p.Open {
				hiddenEnd[p.Out.ID] = true
			}
			minutesAt[away] += p.Minutes
			see(away)
		}
	}
	var listed []workhours.DayPunch
	for _, row := range r.rows {
		if !personKeeps(pq, row) {
			continue
		}
		if bd, ok := workweek.BusinessDayAt(row.OccurredAt, r.zone, cut); !ok || bd.Day != q.Day {
			continue
		}
		venue, partner := venueOf(row), isPartner(row)
		if !partner && !q.View.Shows(venue) {
			see(venue)
			continue
		}
		if hiddenEnd[row.ID] {
			continue
		}
		dp := workhours.DayPunch{ID: row.ID, At: row.OccurredAt, Direction: parity.ParseDirection(deref(row.Type)), VenueID: venue,
			VenueName: personVenueName(r, venue), Partner: partner, Manual: row.Channel == "manual", Channel: row.Channel,
			Class: ledger.CountableClass(row.Verdict, deref(row.ReviewOutcome))}
		switch {
		case dp.Class == parity.Pending:
			dp.Approval = workhours.Pending
		case dp.Class == parity.Listed:
			dp.Approval = workhours.Rejected
		case dp.Manual || row.Verdict == "flag":
			dp.Approval = workhours.Approved
		}
		listed = append(listed, dp)
	}
	// The warnings fall on listed records alone: a hidden pair's punches carry none here.
	shown := map[[16]byte]int{}
	for i, p := range listed {
		shown[[16]byte(p.ID)] = i
	}
	for _, w := range day.Warnings {
		if i, ok := shown[w.PunchID]; ok {
			out.Warnings = append(out.Warnings, w)
			listed[i].Warnings = append(listed[i].Warnings, w)
		}
	}
	for _, v := range unseen {
		out.Hidden = append(out.Hidden, workhours.DayVenue{Name: personVenueName(r, v), Minutes: minutesAt[v]})
	}
	slices.SortFunc(out.Hidden, func(a, b workhours.DayVenue) int { return strings.Compare(a.Name, b.Name) })

	byID := make(map[[16]byte]*workhours.DayPunch, len(listed))
	engine := make([]parity.Punch, 0, len(listed))
	for k := range listed {
		p := &listed[k]
		byID[[16]byte(p.ID)] = p
		engine = append(engine, parity.Punch{ID: [16]byte(p.ID), At: p.At, Direction: p.Direction, Class: p.Class})
	}
	side := func(p *parity.Punch) *workhours.DayPunch {
		if p == nil {
			return nil
		}
		return byID[p.ID]
	}
	for _, d := range parity.Display(engine) {
		out.Rows = append(out.Rows, workhours.DayRow{In: side(d.In), Out: side(d.Out), Undirected: side(d.Undirected)})
	}
	return nil
}

// personVenueName is a venue's name for the person mode: the business's own by the unit list, a peer venue by
// holding_site_locations (head office only, K-39 -- the name alone); "Elsewhere" when neither names it.
func personVenueName(r personRead, v uuid.UUID) string {
	if n, ok := r.venues[v]; ok {
		return n
	}
	if n, ok := r.sites[v]; ok {
		return n
	}
	return elsewhereName
}
