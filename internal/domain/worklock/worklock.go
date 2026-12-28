// Package worklock locks a unit's ISO week (M17-31; ADR 0053 §2.1-§2.5, ADR 0052 Ç5; docs/plan/m17-ik.md M17-31).
//
// THE LOCK IS AN EVENT (00161's work_week_locks: append-only, `lock` | `unlock`; the state is the newest event). Locking
// freezes a numbers-only SNAPSHOT of the week in the same transaction (00161's two child tables, sealed to it), so the
// locked week's figures are the snapshot's and the live week is the reader's own (ADR 0053's named cost "kilit rakamı
// canlı haftadan ayırır").
//
// THE KEY. Every write the lock stops (FD-6: a manual record, a punch decision, a void, a claim's decision, leave, a
// unit move, the business day) takes the unit's advisory key SHARED as its transaction's first statement -- Hold, below
// -- and declares the unit-weeks it checked; the lock and unlock transactions take the same key EXCLUSIVE, one key, so
// they cannot be in a cycle (choice 10). The tap never takes it (§4.6: 00162's belt is WHEN channel = 'manual', and the
// tap path calls no Hold); a tap in a locked week is recorded and shows in the late counter (FD-4).
//
// ONLY THIS PACKAGE WRITES `tappa.hr_unit_weeks` in product code (redline R5g, R5d's twin): Hold's one statement
// (db/queries/worklock.sql HoldUnitWeeks) is called from here alone.
//
// WHAT WAITS FOR M17-32. The snapshot's figures come from M17-32's single computation path; this card builds the
// tables, the seal, the membership (internal/domain/workhours.Rows) and the seam (Freezer). cmd/tappa binds the grid
// reader as the Freezer; without one Lock refuses with ErrNotAvailable before writing anything -- no event without
// its snapshot.
package worklock

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/store"
)

// UnitWeek, the errors and the holder interface are tenant's (its own writers are among the stopped writes).
type UnitWeek = tenant.UnitWeek

var (
	// ErrWeekLocked: the write falls in a locked unit-week; the concrete error is a *tenant.WeekLockedError.
	ErrWeekLocked = tenant.ErrWeekLocked
	// ErrUnitChanged: the person's unit changed while saving, twice (409).
	ErrUnitChanged = tenant.ErrUnitChanged
	// ErrUnitBusy: Hold's keys could not be had in 5 s -- someone is locking this week (503).
	ErrUnitBusy = tenant.ErrUnitBusy
)

// Hold's bound (choice 6) is written once, in worklock.sql's BoundLockTimeout (5s): Hold's own statement waits at most that
// long for a locker; the previous lock_timeout is put back after it, so every later wait of the write keeps today's bound.

// Holder is the production tenant.WeekHolder.
type Holder struct {
	// bound, when set, replaces Hold's 5 s wait (M17-43, Kabul 16: a busy-key test must not wait 5 s). It is unexported
	// and only export_test.go's test constructor sets it, so no product file can: production's Holder{} waits 5 s
	// (TestHolder_TheBoundHookIsTestsOnly measures it).
	bound string
}

// Hold is the package's Hold.
func (h Holder) Hold(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, weeks []UnitWeek) ([]UnitWeek, error) {
	return hold(ctx, tx, tenantID, weeks, h.bound)
}

var _ tenant.WeekHolder = Holder{}

// Peek is the tenant.WeekHolder of a writer's QUESTION (a run that writes nothing and is rolled back: void.Voidable):
// it takes no unit key and declares nothing, it only reads the set's committed lock state (LockedOf). A question asked
// from a page's GET must not wait on a locker: behind Hold's shared key a head-office lock in progress held the page up
// to Hold's 5 s and then answered ErrUnitBusy, so the page drew no control at all (M17-35 final gate, security LOW).
// The cost is named: a lock committed after the read is not seen, so a control may be drawn for a week that is locked
// by the time it is pressed -- the write takes the keys with Hold and judges again (and 00161's belt answers at the
// INSERT). Never a writer's holder: a write without the shared key does not serialize with a lock.
type Peek struct{}

// Hold reads the set's locked unit-weeks; it takes no key.
func (Peek) Hold(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, weeks []UnitWeek) ([]UnitWeek, error) {
	if tenantID == uuid.Nil {
		return nil, errors.New("worklock: Peek needs a business")
	}
	return LockedOf(ctx, store.New(tx), tenantID, weeks)
}

var _ tenant.WeekHolder = Peek{}

// Hold takes the units' keys SHARED and declares the unit-weeks (choice 6): it is the transaction's first statement
// (after WithTenant's context). The units are deduplicated and taken in Unit.Key() byte order, in ONE statement that
// also sets the transaction's declaration; its wait is bounded at 5 s and only it is (the previous lock_timeout is read
// before and put back after). A 55P03 from that statement is ErrUnitBusy; any other wait keeps its own answer. It then
// reads the lock state and returns the LOCKED unit-weeks of the set (sorted by tenant.CompareUnitWeeks; an Onward
// entry answers each locked week from its own on) -- it refuses nothing: each writer turns the set into ErrWeekLocked
// at its own disclosure step (choice 9). An empty set declares an empty declaration (the belt then refuses a row of a
// unit the writer did not name) and takes no key.
func Hold(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, weeks []UnitWeek) ([]UnitWeek, error) {
	return hold(ctx, tx, tenantID, weeks, "")
}

// hold is Hold with an optional bound in place of the 5 s (a test's, through Holder.bound).
func hold(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, weeks []UnitWeek, testBound string) ([]UnitWeek, error) {
	if tenantID == uuid.Nil {
		return nil, errors.New("worklock: Hold needs a business")
	}
	set := tenant.NormalUnitWeeks(weeks)
	units := unitsInKeyOrder(set)
	q := store.New(tx)
	bound, err := q.BoundLockTimeout(ctx)
	if err != nil {
		return nil, fmt.Errorf("worklock: bound the wait: %w", err)
	}
	if testBound != "" {
		// RestoreLockTimeout is worklock.sql's one setter of lock_timeout; here it puts the test's bound in place.
		if err := q.RestoreLockTimeout(ctx, testBound); err != nil {
			return nil, fmt.Errorf("worklock: bound the wait: %w", err)
		}
	}
	if _, err := q.HoldUnitWeeks(ctx, store.HoldUnitWeeksParams{
		Declaration: declaration(set), TenantID: tenantID, Units: units,
	}); err != nil {
		var pg *pgconn.PgError
		if errors.As(err, &pg) && pg.Code == "55P03" {
			return nil, ErrUnitBusy
		}
		return nil, fmt.Errorf("worklock: take the unit keys: %w", err)
	}
	if err := q.RestoreLockTimeout(ctx, bound.Previous); err != nil {
		return nil, fmt.Errorf("worklock: restore the wait: %w", err)
	}
	return lockedOf(ctx, q, tenantID, set)
}

// declaration is the set as 00161 reads it: '#' (declared, even when empty), then the entries.
func declaration(set []UnitWeek) string {
	entries := make([]string, 0, len(set))
	for _, w := range set {
		entries = append(entries, w.Declared())
	}
	return "#" + strings.Join(entries, ",")
}

// unitsInKeyOrder is the set's distinct units, as 'location:department-or-dash', in Unit.Key() byte order.
func unitsInKeyOrder(set []UnitWeek) []string {
	us := make([]tenant.Unit, 0, len(set))
	for _, w := range set {
		us = append(us, w.Unit)
	}
	ws := make([]UnitWeek, 0, len(us))
	for _, u := range us {
		ws = append(ws, UnitWeek{Unit: u})
	}
	ws = tenant.NormalUnitWeeks(ws) // the week is zero in every entry: this sorts by the key and drops repeats
	out := make([]string, 0, len(ws))
	for _, w := range ws {
		out = append(out, w.Unit.UnitText())
	}
	return out
}

// LockedOf is the locked unit-weeks of a set, read with q (a writer that reads the state again at its own week step,
// under the keys Hold took).
func LockedOf(ctx context.Context, q *store.Queries, tenantID uuid.UUID, set []UnitWeek) ([]UnitWeek, error) {
	return lockedOf(ctx, q, tenantID, tenant.NormalUnitWeeks(set))
}

// lockedOf reads the set's newest events and keeps the locked unit-weeks.
func lockedOf(ctx context.Context, q *store.Queries, tenantID uuid.UUID, set []UnitWeek) ([]UnitWeek, error) {
	if len(set) == 0 {
		return nil, nil
	}
	p := store.ListUnitWeekStatesParams{TenantID: tenantID}
	for _, w := range set {
		p.Units = append(p.Units, w.Unit.UnitText())
		p.Weeks = append(p.Weeks, pgDate(w.Week.Monday()))
		p.Onward = append(p.Onward, w.Onward)
	}
	rows, err := q.ListUnitWeekStates(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("worklock: read the lock state: %w", err)
	}
	var out []UnitWeek
	for _, r := range rows {
		if r.Action != actionLock || !r.WeekStart.Valid {
			continue
		}
		out = append(out, UnitWeek{
			Unit: tenant.Unit{LocationID: r.LocationID, DepartmentID: r.DepartmentID},
			Week: workweek.WeekOf(workweek.DateIn(r.WeekStart.Time, time.UTC)),
		})
	}
	return tenant.NormalUnitWeeks(out), nil
}

const (
	actionLock   = "lock"
	actionUnlock = "unlock"
)

func pgDate(d workweek.Date) pgtype.Date {
	return pgtype.Date{Time: time.Date(d.Year, d.Month, d.Day, 0, 0, 0, 0, time.UTC), Valid: true}
}
