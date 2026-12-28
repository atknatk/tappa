package leave

// card.go -- THE PERSON CARD'S ANNUAL LEAVE SECTION (M17-25; HR-REF §3.3.5, §3.3.6; M17-20's visibility table, the
// "Çalışan kartı" row). A READ: no lock, nothing written.
//
// TWO VIEWS, ONE CARD (the card's pitfall). The card is opened by the person's profile branch (M17-06; the section
// gates the person FIRST, again: ActLeaveRead over the profile venue, else ErrUnknownPerson -- one answer for a person
// who does not exist and one out of view, the card's own 404, so the section is no oracle of either). The section's LIST is filtered by
// a record's view (view.go's one definition, ActLeaveRead over every day): a record of a branch the person left is not
// listed for the new branch -- it is absent, not hidden.
//
// THE COUNTER IS THE PERSON'S WHOLE YEAR, out-of-view annual days included: annualBadgeOf below is the editor's annual
// badge -- the same readFacts (every input, Q92 (a)'s countable Punched set), the same leaverules.AnnualFor for the
// day's year and the same AnnualBadge FactsFor's Annual feeds in editor.go -- so the card, the badge and the gate say
// one number (TestAnnualCardDB_TheCounterIsTheEditorsBadge). It is NOT leave.DayTypes: that reader counts only when the
// day's Monday home unit is in the reader's ActLeaveMark view, and right after a move the new branch's card would
// read an empty counter (M17-17's audit). M17-20's named cost: annual leave is not health data, and the gate tells a
// branch the same count.
//
// SICK AND MATERNITY ARE NEVER DRAWN HERE: the list reads annual records alone (ListPersonAnnualHistory names the type
// in its WHERE), and no other counter is computed. Their counters are the day editors' badges, for head office alone.
//
// Q92 (a), the user's decision of 2026-12-21: a punched annual day enters no counter (leaverules.AnnualFor over the
// countable Punched set), and the list marks the record's punched days.
//
// THE ALLOWANCE HISTORY is head office's (ActLeaveSettings): the live rows, newest first in the resolution's own order;
// Current is the row the counter's year resolves to (31 December, Q77 (a)) -- which is the first row unless a row
// starts after the year.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/domain/leaverules"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
)

// AllowanceRow is one live dated allowance row, for head office's history.
type AllowanceRow struct {
	ID   uuid.UUID
	Days int
	From workweek.Date
	// Current: the row the year's allowance resolves to.
	Current bool
}

// AnnualRecord is one annual record of the year in the reader's view.
type AnnualRecord struct {
	ID            uuid.UUID
	From, Through workweek.Date
	// State is the record's current state: planned, pending, approved, rejected or cancelled.
	State string
	// Origin is "work_hours", "shift_plan" or "employee" (the person's own request, M17-56).
	Origin string
	// Punched is how many of a live record's days carry a countable punch (Q92 (a)): those days are not counted.
	Punched int
}

// The record states as the card reads them (leave.go's derivation).
const (
	StatePlanned   = statePlanned
	StatePending   = statePending
	StateApproved  = stateApproved
	StateRejected  = stateRejected
	StateCancelled = stateCancelled
)

// AnnualCard is the card's section.
type AnnualCard struct {
	// Year is the counter's year: today's, in the business's zone.
	Year     int
	Staffing leaverules.Staffing
	// Counter is the annual badge (Shown for full-time staff alone): Used of Of, its tone.
	Counter leaverules.Badge
	// DefaultDays is the business's default allowance (a person with no row of their own).
	DefaultDays int
	// HeadOffice: the allowance history is the reader's to see and change.
	HeadOffice bool
	Allowances []AllowanceRow
	Records    []AnnualRecord
	EmployeeID uuid.UUID
	Archived   bool
}

// Remaining is what the counter leaves, never below zero.
func (c AnnualCard) Remaining() int { return max(0, c.Counter.Of-c.Counter.Used) }

// AnnualCard reads the card's annual section of one person for actor, today being now's day in the business's zone. A
// person the actor may not read (ActLeaveRead over the profile venue), or not on the roster, is ErrUnknownPerson.
func (s *Service) AnnualCard(ctx context.Context, actor Actor, employeeID uuid.UUID, now time.Time) (AnnualCard, error) {
	tenantID, actorID, err := actorIDs(actor)
	if err != nil {
		return AnnualCard{}, err
	}
	if employeeID == uuid.Nil {
		return AnnualCard{}, ErrInvalid
	}
	var out AnnualCard
	err = s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		out = AnnualCard{EmployeeID: employeeID}
		q := s.queries(tx)
		who, err := adminauth.ReadActor(ctx, tx, tenantID, actorID)
		if err != nil {
			return fmt.Errorf("leave: read the acting account: %w", adminauth.ScopeUnavailable(err))
		}
		p, err := q.GetLeaveCardPerson(ctx, store.GetLeaveCardPersonParams{TenantID: tenantID, EmployeeID: employeeID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrUnknownPerson
		}
		if err != nil {
			return fmt.Errorf("leave: read the person: %w", err)
		}
		var home []uuid.UUID
		if p.LocationID != nil {
			home = []uuid.UUID{*p.LocationID}
		}
		if !s.matrix(who, permission.ActLeaveRead, permission.Target{Locations: home}).Allow {
			return ErrUnknownPerson
		}
		out.Archived = p.Status == statusArchived
		if p.EmploymentType != nil {
			out.Staffing = leaverules.StaffingOf(*p.EmploymentType)
		}
		clock, err := q.GetTenantClock(ctx, tenantID)
		if err != nil {
			return fmt.Errorf("leave: read the business's zone: %w", err)
		}
		zone, err := time.LoadLocation(clock.Timezone)
		if err != nil {
			return fmt.Errorf("leave: load the business's zone: %w", err)
		}
		today := workweek.DateIn(now, zone)
		out.Year = today.Year

		cfg, err := configTx(ctx, q, tenantID, false)
		if err != nil {
			return err
		}
		out.DefaultDays = cfg.Settings.AnnualDefaultDays
		// The counter: the editor's reads (readFacts with every input) and its badge (annualBadgeOf).
		f, err := s.readFacts(ctx, q, tenantID, employeeID, []workweek.Date{today}, needAll)
		if err != nil {
			return err
		}
		out.Counter = annualBadgeOf(today.Year, out.Staffing, f, cfg)

		units, err := personUnits(ctx, q, tenantID, employeeID)
		if err != nil {
			return err
		}
		if out.Records, err = s.annualRecords(ctx, q, tenantID, who, employeeID, today.Year, units, f.punched); err != nil {
			return err
		}
		if s.matrix(who, permission.ActLeaveSettings, permission.Target{}).Allow {
			out.HeadOffice = true
			out.Allowances = allowanceHistory(f.entitlements, today.Year)
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, ErrUnknownPerson) || errors.Is(err, adminauth.ErrScopeUnavailable) {
			return AnnualCard{}, err
		}
		return AnnualCard{}, fmt.Errorf("leave: read the card's annual leave: %w", err)
	}
	return out, nil
}

// annualBadgeOf is the annual badge for year over f -- exactly what editor.go's dayTypesOf draws on the annual button
// (leaverules.FactsFor's Annual is AnnualFor for the day's year over the same inputs).
func annualBadgeOf(year int, staffing leaverules.Staffing, f facts, cfg Config) leaverules.Badge {
	usage := leaverules.AnnualFor(year, staffing, f.entitlements, cfg.Settings.AnnualDefaultDays, f.rules(), f.punched)
	return leaverules.AnnualBadge(staffing, usage, cfg.Settings.BadgeAmberDays)
}

// annualRecords is the year's annual records of the person in the reader's view (ActLeaveRead over every day), in
// start order, each live one with its punched days.
func (s *Service) annualRecords(ctx context.Context, q *store.Queries, tenantID uuid.UUID, who permission.Actor, employeeID uuid.UUID,
	year int, units []tenant.UnitAssignment, punched []workweek.Date) ([]AnnualRecord, error) {
	rows, err := q.ListPersonAnnualHistory(ctx, store.ListPersonAnnualHistoryParams{
		TenantID: tenantID, EmployeeID: employeeID,
		FromDay:    pgDay(workweek.Date{Year: year, Month: time.January, Day: 1}),
		ThroughDay: pgDay(workweek.Date{Year: year, Month: time.December, Day: 31}),
	})
	if err != nil {
		return nil, fmt.Errorf("leave: read the person's annual leave: %w", err)
	}
	isPunched := make(map[workweek.Date]bool, len(punched))
	for _, d := range punched {
		isPunched[d] = true
	}
	var out []AnnualRecord
	for _, r := range rows {
		from, through := dateOf(r.StartDate), dateOf(r.EndDate)
		if !s.inView(who, permission.ActLeaveRead, units, from, through) {
			continue
		}
		rec := AnnualRecord{ID: r.ID, From: from, Through: through, Origin: r.Origin,
			State: stateFrom(r.BornStatus, r.Submitted, r.Approved, r.Rejected, r.Cancelled)}
		if rec.State != stateRejected && rec.State != stateCancelled {
			for d := from; !d.After(through); d = d.AddDays(1) {
				if isPunched[d] {
					rec.Punched++
				}
			}
		}
		out = append(out, rec)
	}
	return out, nil
}

// allowanceHistory is the live rows newest first (effective_from, then created_at, then id -- the resolution's order),
// the one the year resolves to marked Current.
func allowanceHistory(rows []leaverules.Entitlement, year int) []AllowanceRow {
	current, ok := workweek.Resolve(rows, workweek.Date{Year: year, Month: time.December, Day: 31},
		func(e leaverules.Entitlement) workweek.Effective {
			return workweek.Effective{From: e.From, CreatedAt: e.CreatedAt, ID: e.ID}
		})
	sorted := slices.Clone(rows)
	slices.SortFunc(sorted, func(a, b leaverules.Entitlement) int {
		if c := b.From.Compare(a.From); c != 0 {
			return c
		}
		if c := b.CreatedAt.Compare(a.CreatedAt); c != 0 {
			return c
		}
		return bytes.Compare(b.ID[:], a.ID[:])
	})
	out := make([]AllowanceRow, 0, len(sorted))
	for _, e := range sorted {
		out = append(out, AllowanceRow{ID: uuid.UUID(e.ID), Days: e.Days, From: e.From, Current: ok && e.ID == current.ID})
	}
	return out
}
