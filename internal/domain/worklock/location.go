package worklock

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/store"
)

// location.go -- the connected system's week lock (M17-47 choices 2-5, 7, 13): PUT /v1/locations/{ref}/weeks/{monday}
// locks or unlocks a venue's week, every unit of it, in the /v1 runner's one transaction. The runner marks the
// transaction as the API's (the source marker), so 00176's DEFAULT writes source 'api'; this path calls
// no Actor.Mark and the event names no panel actor (choice 7 (y)). The panel's one-unit Lock and Unlock are lock.go's
// and do not change here.

// ErrNotConnected: the business is not connected to its RMS (00166's mark) -- the endpoint does not exist for it (404,
// M17-43's rule). Read in the write's transaction; the handler's gate reads it first.
var ErrNotConnected = errors.New("worklock: the business is not connected")

// ErrLockedInTaptime: an unlock from the connected system while a unit of the venue holds a lock made in the panel
// (choice 5): nothing was unlocked (409 week_locked, details.reason locked_in_taptime).
var ErrLockedInTaptime = errors.New("worklock: a unit of the venue is locked in Taptime")

// LocationCommand is one PUT /v1/locations/{ref}/weeks/{monday}, as the handler parsed it.
type LocationCommand struct {
	// TenantID is the key's tenant -- the ONE authority (ADR 0028 §2).
	TenantID uuid.UUID
	// CredentialID is the key's or the grant's id (K-23): the audit row's actor and detail.credential.
	CredentialID uuid.UUID
	// Via is K-23's detail.via ("api"). Required.
	Via string
	// ClientID is detail.client_id for an OAuth grant ("app_<uuid>"), "" for an API key.
	ClientID string
	// LocationID is the venue the ref resolved to, in the runner's transaction.
	LocationID uuid.UUID
	Week       workweek.Week
	// Locked is the asked state: true locks, false unlocks.
	Locked bool
}

// UnitLock is one unit's state in a LocationState.
type UnitLock struct {
	Unit tenant.Unit
	// DepartmentName is the department's name; nil for the venue's own unit.
	DepartmentName *string
	Locked         bool
	// Source is the newest event's source when the unit is locked, "" otherwise.
	Source string
}

// The venue-week's summary state (choice 1).
const (
	LocationLocked   = "locked"
	LocationUnlocked = "unlocked"
	LocationPartial  = "partial"
)

// LocationState is a venue-week as the endpoint answers: its units in the panel's order and the summary.
type LocationState struct {
	Units []UnitLock
	// State is LocationLocked (every unit), LocationUnlocked (none) or LocationPartial (some).
	State string
	// Changed: at least one event was written.
	Changed bool
}

// venueUnits is the set a connected system's lock covers: EVERY unit of the venue -- its own unit and each department
// whose location_id is the venue, as the business's unit list (ListPanelUnits) holds them at the lock's moment. The RMS
// knows no departments (choice 2, answer 10 (a)), so a department whose payroll does not pass through the RMS is locked
// too. U10 (S7): USER 2026-12-26: yes -- this is the rule's one place; a "no" names departments on the wire instead.
func venueUnits(rows []store.ListPanelUnitsRow, venue uuid.UUID) []UnitLock {
	var out []UnitLock
	for _, r := range rows {
		if r.LocationID == venue {
			out = append(out, UnitLock{Unit: tenant.Unit{LocationID: r.LocationID, DepartmentID: r.DepartmentID}, DepartmentName: r.DepartmentName})
		}
	}
	return out
}

// summaryOf is the venue-week's state from its units' (a venue always has its own unit, so the set is never empty).
func summaryOf(units []UnitLock) string {
	n := 0
	for _, u := range units {
		if u.Locked {
			n++
		}
	}
	switch n {
	case 0:
		return LocationUnlocked
	case len(units):
		return LocationLocked
	}
	return LocationPartial
}

// apiDetail is the connected system's audit detail (choice 13): the panel's keys, the source and the credential.
func (c LocationCommand) apiDetail(unit tenant.Unit) lockDetail {
	d := detailOf(unit, c.Week, 0)
	d.Source, d.Via, d.Credential, d.ClientID = SourceAPI, c.Via, c.CredentialID.String(), c.ClientID
	return d
}

// SetLocationTx is PUT /v1/locations/{ref}/weeks/{monday} inside tx (the /v1 runner's transaction, in c.TenantID's
// context): every unit's key EXCLUSIVE in Unit.Key() byte order, then each unit's newest event, then -- only when some
// unit is not in the asked state -- the events, the snapshots and the trail rows. A failure anywhere fails the whole
// transaction, so either every unit is written or none is (choice 3).
//
// Locking: a unit already locked, whatever its source, is no change; the rest take an 'api' lock. Unlocking: when any
// unit holds a 'panel' lock nothing is unlocked (ErrLockedInTaptime); otherwise every 'api' lock is unlocked. A
// venue-week already in the asked state writes nothing and answers its state (choice 4).
//
// The refusals: ErrInvalid, ErrNotAvailable (the parity switch is off or no freezer: 422 locking_not_available),
// ErrNotConnected, ErrUnknownUnit (the venue has no unit row), ErrUnitBusy and ErrLockedInTaptime.
func (s *Service) SetLocationTx(ctx context.Context, tx pgx.Tx, c LocationCommand) (LocationState, error) {
	if tx == nil {
		return LocationState{}, errors.New("worklock: nil transaction")
	}
	if c.TenantID == uuid.Nil || c.CredentialID == uuid.Nil || c.Via == "" {
		return LocationState{}, errors.New("worklock: an API act needs its business, its credential and its detail.via (K-23)")
	}
	if c.LocationID == uuid.Nil || !c.Week.Monday().Valid() {
		return LocationState{}, ErrInvalid
	}
	if !s.on(c.TenantID) || s.freezer == nil {
		return LocationState{}, ErrNotAvailable
	}
	q := store.New(tx)
	connected, err := connectedOf(ctx, q, c.TenantID)
	if err != nil {
		return LocationState{}, err
	}
	if !connected {
		return LocationState{}, ErrNotConnected
	}
	rows, err := q.ListPanelUnits(ctx, c.TenantID)
	if err != nil {
		return LocationState{}, fmt.Errorf("worklock: read the venue's units: %w", err)
	}
	units := venueUnits(rows, c.LocationID)
	if len(units) == 0 {
		return LocationState{}, ErrUnknownUnit
	}
	if err := s.takeVenueKeys(ctx, q, c.TenantID, units); err != nil {
		return LocationState{}, err
	}
	for i := range units {
		ev, locked, err := newest(ctx, q, c.TenantID, units[i].Unit, c.Week)
		if err != nil {
			return LocationState{}, err
		}
		units[i].Locked = locked
		if locked {
			units[i].Source = ev.Source
		}
	}
	out := LocationState{Units: units}
	if !c.Locked && slices.ContainsFunc(units, func(u UnitLock) bool { return u.Locked && u.Source == SourcePanel }) {
		return LocationState{}, ErrLockedInTaptime
	}
	for i := range out.Units {
		u := &out.Units[i]
		if u.Locked == c.Locked {
			continue
		}
		if c.Locked {
			if _, err := s.writeLock(ctx, tx, q, c.TenantID, u.Unit, c.Week, nil, c.CredentialID, c.apiDetail(u.Unit)); err != nil {
				return LocationState{}, err
			}
			u.Locked, u.Source = true, SourceAPI
		} else {
			if _, err := s.writeUnlock(ctx, tx, q, c.TenantID, u.Unit, c.Week, nil, c.CredentialID, c.apiDetail(u.Unit)); err != nil {
				return LocationState{}, err
			}
			u.Locked, u.Source = false, ""
		}
		out.Changed = true
	}
	out.State = summaryOf(out.Units)
	if out.Changed {
		s.log.Info("venue week set from the connected system", "location_id", c.LocationID,
			"week_start", c.Week.Monday().String(), "locked", c.Locked)
	}
	return out, nil
}

// takeVenueKeys takes every unit's key EXCLUSIVE, in Unit.Key() byte order (tenant.CompareUnitWeeks: the order Hold
// takes its shared keys in, unitsInKeyOrder), under the lock transactions' bounded wait, and puts the runner's own bound back after: the
// idempotency result the runner writes after the work keeps today's wait. A 55P03 is ErrUnitBusy.
func (s *Service) takeVenueKeys(ctx context.Context, q *store.Queries, tenantID uuid.UUID, units []UnitLock) error {
	ordered := slices.Clone(units)
	slices.SortFunc(ordered, func(a, b UnitLock) int {
		return tenant.CompareUnitWeeks(UnitWeek{Unit: a.Unit}, UnitWeek{Unit: b.Unit})
	})
	bound, err := q.BoundLockTimeout(ctx)
	if err != nil {
		return fmt.Errorf("worklock: bound the wait: %w", err)
	}
	for _, u := range ordered {
		if err := q.LockUnitForLocking(ctx, store.LockUnitForLockingParams{
			TenantID: tenantID, LocationID: u.Unit.LocationID, DepartmentID: u.Unit.DepartmentID,
		}); err != nil {
			var pg *pgconn.PgError
			if errors.As(err, &pg) && pg.Code == "55P03" {
				return ErrUnitBusy
			}
			return fmt.Errorf("worklock: take the unit's key: %w", err)
		}
	}
	if s.afterKey != nil {
		s.afterKey(ctx)
	}
	if err := q.RestoreLockTimeout(ctx, bound.Previous); err != nil {
		return fmt.Errorf("worklock: restore the wait: %w", err)
	}
	return nil
}
