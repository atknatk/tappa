package tenant

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
)

// A PUNCH WRITE'S SCOPE (M17-04; ADR 0052 Ç1's "tek kural"): a write that touches a punch -- a manual record, a
// decision on a tap 'flag', a claim's rejection -- needs BOTH the punch's venue AND the person's unit on the Monday
// of the punch's week inside a branch manager's scope. This file builds the matrix target from those two facts, in
// the write's own transaction; the caller asks permission.Decide and answers an out-of-scope target exactly as it
// answers a record that does not exist.
//
// FAIL-CLOSED BY CONSTRUCTION: a fact that is missing is uuid.Nil in the target's Locations, which no scope
// contains -- a punch with no venue, a person with no unit in force that week. A peer venue's row (site_* set,
// location_id NULL) is PeerVenue, which no branch scope contains either (ADR 0027 §9: head office's alone).

// PunchDay is the day whose week names a punch's unit: the punch's business day when the row carries its anchor
// (business_day_start, ADR 0032), else the local date of the instant (a manual row, a row from before M15). Both in
// the business's zone.
//
// NAMED COST: a row without the anchor stamped in the small hours of a Monday counts in the week it is dated in,
// not in the week of the business day it closes -- the unit can differ only across a move that took effect on that
// Monday.
func PunchDay(zone *time.Location, businessDayStart *time.Time, occurredAt time.Time) workweek.Date {
	if zone == nil {
		zone = time.UTC
	}
	if businessDayStart != nil {
		return workweek.DateIn(*businessDayStart, zone)
	}
	return workweek.DateIn(occurredAt, zone)
}

// PunchTarget is the matrix target of a punch write: the punch's venue and the person's unit venue on the Monday of
// day's week (the resolver of units.go, over the person's own rows, read with q -- the write's transaction).
func PunchTarget(ctx context.Context, q *store.Queries, tenantID uuid.UUID, employeeID, location *uuid.UUID, peerVenue bool, day workweek.Date) (permission.Target, error) {
	target := permission.Target{PeerVenue: peerVenue, Locations: []uuid.UUID{uuid.Nil, uuid.Nil}}
	if location != nil {
		target.Locations[0] = *location
	}
	if employeeID == nil || !day.Valid() {
		return target, nil
	}
	monday := workweek.WeekOf(day).Monday()
	got, err := q.ListPersonUnitAssignmentsUpTo(ctx, store.ListPersonUnitAssignmentsUpToParams{
		TenantID: tenantID, EmployeeID: *employeeID, AsOf: pgDay(monday),
	})
	if err != nil {
		return permission.Target{}, fmt.Errorf("tenant: read the person's unit for the scope: %w", err)
	}
	rows := make([]UnitAssignment, 0, len(got))
	for _, g := range got {
		rows = append(rows, UnitAssignment{
			ID: g.ID, EmployeeID: g.EmployeeID,
			Unit:          Unit{LocationID: g.LocationID, DepartmentID: g.DepartmentID},
			EffectiveFrom: workweek.DateIn(g.EffectiveFrom.Time, time.UTC),
			CreatedAt:     g.CreatedAt,
		})
	}
	if u, ok := ResolveUnits(rows, monday)[*employeeID]; ok {
		target.Locations[1] = u.LocationID
		return target, nil
	}
	// NO UNIT ROW IN FORCE THAT WEEK: the person's profile venue (the card's "the profile location until M17-08").
	// The unit history is written by the panel's add and move (M17-08) and was backfilled once (00127); a person the
	// integration placed (PUT /v1/staff) or moved has no row of its own, and refusing every branch manager every
	// such person's punch would be a dead end, not a boundary. Still fail-closed: no profile venue is uuid.Nil.
	who, err := q.GetPanelEmployeeForAction(ctx, store.GetPanelEmployeeForActionParams{TenantID: tenantID, ID: *employeeID})
	if errors.Is(err, pgx.ErrNoRows) {
		return target, nil
	}
	if err != nil {
		return permission.Target{}, fmt.Errorf("tenant: read the person's venue for the scope: %w", err)
	}
	if who.LocationID != nil {
		target.Locations[1] = *who.LocationID
	}
	return target, nil
}

// PersonInScopeTx answers whether actorID's scope, read in tx (adminauth.ReadActor: role and scope from one statement),
// contains the person's home venue (M17-04: a person's branch is the profile location_id today, the card's "kişi
// düzeyi okuma ve davet"). Anything else -- another branch's person, a person with no venue, nobody -- is
// ErrUnknownEmployee: exactly a person who does not exist. Head office passes for every person of the business.
// It is the in-write check of the person-level writes a branch manager may make (an invitation, signing phones out).
func PersonInScopeTx(ctx context.Context, tx pgx.Tx, tenantID, actorID, employeeID uuid.UUID) error {
	actor, err := adminauth.ReadActor(ctx, tx, tenantID, actorID)
	if err != nil {
		return fmt.Errorf("tenant: read the acting account: %w", adminauth.ScopeUnavailable(err))
	}
	who, err := store.New(tx).GetPanelEmployeeForAction(ctx, store.GetPanelEmployeeForActionParams{TenantID: tenantID, ID: employeeID})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrUnknownEmployee
	}
	if err != nil {
		return fmt.Errorf("tenant: load employee: %w", err)
	}
	var home []uuid.UUID
	if who.LocationID != nil {
		home = []uuid.UUID{*who.LocationID}
	}
	if !permission.Decide(actor, permission.ActEmployeeRead, permission.Target{Locations: home}).Allow {
		return ErrUnknownEmployee
	}
	return nil
}

// PunchTargetAt is PunchTarget with the day computed here (PunchDay, in the business's zone read with q): the one
// call a punch write makes.
func PunchTargetAt(ctx context.Context, q *store.Queries, tenantID uuid.UUID, employeeID, location *uuid.UUID, peerVenue bool, businessDayStart *time.Time, occurredAt time.Time) (permission.Target, error) {
	clock, err := q.GetTenantClock(ctx, tenantID)
	if err != nil {
		return permission.Target{}, fmt.Errorf("tenant: read the business's zone for the scope: %w", err)
	}
	zone, err := time.LoadLocation(clock.Timezone)
	if err != nil {
		return permission.Target{}, fmt.Errorf("tenant: load the business's zone for the scope: %w", err)
	}
	return PunchTarget(ctx, q, tenantID, employeeID, location, peerVenue, PunchDay(zone, businessDayStart, occurredAt))
}
