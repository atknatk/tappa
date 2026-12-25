package tenant

// unitweek.go -- the WEEK LOCK's shared words (M17-31; docs/plan/m17-ik.md M17-31 choices 6, 7, 9; ADR 0053 §2.4).
//
// A UNIT-WEEK is a home unit and an ISO week (its Monday). A unit's week is locked by an append-only event
// (00161's work_week_locks, internal/domain/worklock writes it); every write the lock stops takes the unit's advisory key
// SHARED as its transaction's first statement (worklock.Hold) and declares the unit-weeks it checked, so a locker -- who
// takes the same key EXCLUSIVE -- waits for it, and 00161's belt can tell a write that checked from one that did not.
//
// These types live here, not in worklock, because the writers of this package (Staff.Move, the business-day writers) are
// among the stopped writes and worklock reads this package's units: the writer sees the WeekHolder interface (consumer
// side, CLAUDE.md §7) and worklock implements it.
//
// THE ORDER EVERY WRITER KEEPS (choice 9): Hold → Actor.Mark → its own keys → reads → its disclosure steps; the locked
// set Hold returns turns into ErrWeekLocked only at the writer's own week step, never before -- a record out of the
// writer's scope in a locked week is the same 404 as one that does not exist.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/domain/businessday"
	"github.com/atknatk/tappa/internal/domain/dayread"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
)

// UnitWeek is a unit and a week. Onward asks every week from Week on (the business-day writers' coarse set, choice 11).
type UnitWeek struct {
	Unit   Unit
	Week   workweek.Week
	Onward bool
}

// UnitText is the unit as 00161 and worklock.sql spell it in a key and a declaration: 'location:department-or-dash'.
func (u Unit) UnitText() string {
	dep := "-"
	if u.DepartmentID != nil {
		dep = u.DepartmentID.String()
	}
	return u.LocationID.String() + ":" + dep
}

// Declared is the unit-week as one declaration entry: 'location:department-or-dash:YYYY-MM-DD', '+' after the date for
// Onward (00161's tappa_hr_declared reads it).
func (w UnitWeek) Declared() string {
	s := w.Unit.UnitText() + ":" + w.Week.Monday().String()
	if w.Onward {
		s += "+"
	}
	return s
}

// Covers reports whether w holds the unit-week u (the same unit, and u's week is w's or, Onward, a later one).
func (w UnitWeek) Covers(u Unit, week workweek.Week) bool {
	if w.Unit.UnitText() != u.UnitText() {
		return false
	}
	if w.Week == week {
		return true
	}
	return w.Onward && week.Monday().After(w.Week.Monday())
}

// CompareUnitWeeks is the order a refusal names the first of (choice 11): the week, then the unit's key in byte order,
// then the onward flag.
func CompareUnitWeeks(a, b UnitWeek) int {
	if c := a.Week.Monday().Compare(b.Week.Monday()); c != 0 {
		return c
	}
	ka, kb := a.Unit.Key(), b.Unit.Key()
	if c := bytes.Compare(ka[:], kb[:]); c != 0 {
		return c
	}
	if c := strings.Compare(a.Unit.UnitText(), b.Unit.UnitText()); c != 0 {
		return c
	}
	switch {
	case a.Onward == b.Onward:
		return 0
	case a.Onward:
		return 1
	}
	return -1
}

// NormalUnitWeeks is the set sorted (CompareUnitWeeks) and without repeats.
func NormalUnitWeeks(ws []UnitWeek) []UnitWeek {
	out := slices.Clone(ws)
	slices.SortFunc(out, CompareUnitWeeks)
	return slices.CompactFunc(out, func(a, b UnitWeek) bool { return CompareUnitWeeks(a, b) == 0 })
}

// SameUnitWeeks reports whether two sets are one set (the writer's read before Hold and its read after).
func SameUnitWeeks(a, b []UnitWeek) bool {
	return slices.EqualFunc(NormalUnitWeeks(a), NormalUnitWeeks(b), func(x, y UnitWeek) bool { return CompareUnitWeeks(x, y) == 0 })
}

// LockedIn is the first unit-week of locked that covers (u, week), and whether there is one.
func LockedIn(locked []UnitWeek, u Unit, week workweek.Week) (UnitWeek, bool) {
	for _, l := range locked {
		if l.Unit.UnitText() == u.UnitText() && l.Week == week {
			return l, true
		}
	}
	return UnitWeek{}, false
}

// WeekHolder takes the unit keys of a write and declares its unit-weeks (worklock.Hold): the transaction's first
// statement. It returns the locked unit-weeks of the set (sorted by CompareUnitWeeks; an Onward entry answers each
// locked week from its own on) and refuses nothing; ErrUnitBusy when the keys could not be had in 5 s.
type WeekHolder interface {
	Hold(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, weeks []UnitWeek) ([]UnitWeek, error)
}

var (
	// ErrWeekLocked: the write falls in a locked unit-week (the card's "Week is locked"). Its concrete error is a
	// *WeekLockedError naming the first one.
	ErrWeekLocked = errors.New("the week is locked")
	// ErrUnitChanged: the person's unit changed between the write's read and its keys, twice (choice 6): 409 "This
	// person's unit changed while saving. Try again."
	ErrUnitChanged = errors.New("this person's unit changed while saving")
	// ErrUnitBusy: the unit keys could not be had within Hold's 5 s -- someone is locking the week: 503 "Someone is
	// locking this week. Try again in a moment."
	ErrUnitBusy = errors.New("someone is locking this week")
)

// WeekLockedError names the locked unit-week a write fell in (the sentence "Week of 2 Nov at {unit} is locked.").
type WeekLockedError struct{ At UnitWeek }

func (e *WeekLockedError) Error() string {
	return fmt.Sprintf("the week of %s of unit %s is locked", e.At.Week.Monday(), e.At.Unit.Key())
}

// Is makes errors.Is(err, ErrWeekLocked) hold.
func (e *WeekLockedError) Is(target error) bool { return target == ErrWeekLocked }

// Locked is the refusal naming at.
func Locked(at UnitWeek) error { return &WeekLockedError{At: at} }

// ErrUnitsMoved is a writer's own retry signal (the set read after Hold is not the one held); HeldWrite and the
// writers with their own loop turn its second occurrence into ErrUnitChanged.
var ErrUnitsMoved = errors.New("tenant: the unit-weeks moved under the write")

// WeekBelt maps 00161's refusal (55000, constraint week_locked) to the writers' errors: state=locked is a
// *WeekLockedError naming the DETAIL's unit-week, busy is ErrUnitBusy, undeclared is ErrUnitChanged. Any other error is
// returned as it came, and the second result says whether it was the belt's.
func WeekBelt(err error) (error, bool) {
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != "55000" || pg.ConstraintName != "week_locked" {
		return err, false
	}
	fields := map[string]string{}
	for _, f := range strings.Fields(pg.Detail) {
		if k, v, ok := strings.Cut(f, "="); ok {
			fields[k] = v
		}
	}
	switch fields["state"] {
	case "busy":
		return ErrUnitBusy, true
	case "undeclared":
		return ErrUnitChanged, true
	}
	at := UnitWeek{}
	if d, perr := workweek.ParseDate(fields["week_start"]); perr == nil {
		at.Week = workweek.WeekOf(d)
	}
	if loc, perr := uuid.Parse(fields["location_id"]); perr == nil {
		at.Unit.LocationID = loc
	}
	if dep, perr := uuid.Parse(fields["department_id"]); perr == nil {
		at.Unit.DepartmentID = &dep
	}
	return Locked(at), true
}

// HomeUnitOn is the person's dated home unit on day (the resolver of units.go over their own rows, read with q) -- and
// false when they have none that day (FD-7: the lock does not touch them). No profile fallback: the belt has none.
func HomeUnitOn(ctx context.Context, q *store.Queries, tenantID, employeeID uuid.UUID, day workweek.Date) (Unit, bool, error) {
	got, err := q.ListPersonUnitAssignmentsUpTo(ctx, store.ListPersonUnitAssignmentsUpToParams{
		TenantID: tenantID, EmployeeID: employeeID, AsOf: pgDay(day),
	})
	if err != nil {
		return Unit{}, false, fmt.Errorf("tenant: read the person's unit: %w", err)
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
	a, ok := ResolveUnits(rows, day)[employeeID]
	return a.Unit, ok, nil
}

// PersonWeeks is the unit-weeks of a person's days: for each day's week, the home unit on its Monday (a unit-less week
// is not in the set). Days of one week are one entry.
func PersonWeeks(ctx context.Context, q *store.Queries, tenantID, employeeID uuid.UUID, days ...workweek.Date) ([]UnitWeek, error) {
	var out []UnitWeek
	seen := map[workweek.Week]bool{}
	for _, d := range days {
		if !d.Valid() {
			continue
		}
		w := workweek.WeekOf(d)
		if seen[w] {
			continue
		}
		seen[w] = true
		u, ok, err := HomeUnitOn(ctx, q, tenantID, employeeID, w.Monday())
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, UnitWeek{Unit: u, Week: w})
		}
	}
	return NormalUnitWeeks(out), nil
}

// RangeWeeks is PersonWeeks over every day of [from, through] (a leave record's days; a record crosses at most 53
// weeks, 00144's range CHECK).
func RangeWeeks(ctx context.Context, q *store.Queries, tenantID, employeeID uuid.UUID, from, through workweek.Date) ([]UnitWeek, error) {
	if !from.Valid() || !through.Valid() || through.Before(from) {
		return nil, nil
	}
	var mondays []workweek.Date
	for w := workweek.WeekOf(from); !w.Monday().After(through); w = w.Next() {
		mondays = append(mondays, w.Monday())
	}
	return PersonWeeks(ctx, q, tenantID, employeeID, mondays...)
}

// RecordDay is the day whose week a punch belongs to: its READ-TIME business day (M17-28's resolver over the person's
// dated cutoffs, FD-7), in the business's zone. A business day that cannot be resolved (a broken cutoff, a day outside
// the facts) falls back to the punch's local calendar day -- a named cost: the belt's candidate weeks (the day and the
// day before) still hold it. The release switch of the tap's business day (TAPPA_BUSINESS_DAY_FROM) is not asked: the
// lock's week is the parity readers', and parity buckets every row the same way (internal/domain/parity bucketOf).
func RecordDay(ctx context.Context, q *store.Queries, tenantID, employeeID uuid.UUID, at time.Time) (workweek.Date, error) {
	zone, err := recordZone(ctx, q, tenantID)
	if err != nil {
		return workweek.Date{}, err
	}
	d := workweek.DateIn(at, zone)
	facts, err := dayread.Read(ctx, q, tenantID, employeeID, d.AddDays(-dayread.Tap.Before), d.AddDays(dayread.Tap.After))
	if err != nil {
		return workweek.Date{}, fmt.Errorf("tenant: read the business day for the week: %w", err)
	}
	return recordDayFrom(at, zone, facts), nil
}

// recordZone is the business's zone RecordDay reads the day in.
func recordZone(ctx context.Context, q *store.Queries, tenantID uuid.UUID) (*time.Location, error) {
	clock, err := q.GetTenantClock(ctx, tenantID)
	if err != nil {
		return nil, fmt.Errorf("tenant: read the business's zone for the week: %w", err)
	}
	zone, err := time.LoadLocation(clock.Timezone)
	if err != nil {
		return nil, fmt.Errorf("tenant: load the business's zone for the week: %w", err)
	}
	return zone, nil
}

// recordDayFrom is RecordDay's one step over the person's facts: the business day at `at`, else the local day.
// RecordDays takes the same step, so the two cannot answer differently for the same facts.
func recordDayFrom(at time.Time, zone *time.Location, facts businessday.Facts) workweek.Date {
	if bd, ok := workweek.BusinessDayAt(at, zone, facts.CutoffOf()); ok {
		return bd.Day
	}
	return workweek.DateIn(at, zone)
}

// RecordWeeks is the unit-week of each punch (employee, moment): RecordDay's week and the home unit on its Monday.
func RecordWeeks(ctx context.Context, q *store.Queries, tenantID uuid.UUID, punches ...Punch) ([]UnitWeek, error) {
	var out []UnitWeek
	for _, p := range punches {
		if p.EmployeeID == uuid.Nil || p.At.IsZero() {
			continue
		}
		d, err := RecordDay(ctx, q, tenantID, p.EmployeeID, p.At)
		if err != nil {
			return nil, err
		}
		ws, err := PersonWeeks(ctx, q, tenantID, p.EmployeeID, d)
		if err != nil {
			return nil, err
		}
		out = append(out, ws...)
	}
	return NormalUnitWeeks(out), nil
}

// Punch is a punch's person and moment: what its week is read from.
type Punch struct {
	EmployeeID uuid.UUID
	At         time.Time
}

// RecordUnitWeek is RecordWeeks for one punch, and whether it has a unit-week (a unit-less person's has none).
func RecordUnitWeek(ctx context.Context, q *store.Queries, tenantID uuid.UUID, p Punch) (UnitWeek, bool, error) {
	ws, err := RecordWeeks(ctx, q, tenantID, p)
	if err != nil || len(ws) == 0 {
		return UnitWeek{}, false, err
	}
	return ws[0], true, nil
}

// TenantTx is the one method HeldWrite needs: a tenant transaction (db.DB.WithTenant).
type TenantTx interface {
	WithTenant(ctx context.Context, tenantID uuid.UUID, fn db.TxFunc) error
}

// HeldWrite runs a write behind its unit keys (choice 6's shape for a writer with one transaction): weeksOf reads the set
// the write touches -- once in a transaction of its own before the write, and again inside the write after Hold -- and
// write runs with the locked subset. When the two reads differ the whole write is tried once more from the start; a
// second difference is ErrUnitChanged. A nil holder holds nothing (a test's writer): write runs with no locked set and
// 00161's belt still answers at the INSERT.
func HeldWrite(ctx context.Context, data TenantTx, holder WeekHolder, tenantID uuid.UUID,
	weeksOf func(ctx context.Context, q *store.Queries) ([]UnitWeek, error),
	write func(ctx context.Context, tx pgx.Tx, locked []UnitWeek) error) error {
	if holder == nil {
		return data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error { return write(ctx, tx, nil) })
	}
	for attempt := 0; attempt < 2; attempt++ {
		var before []UnitWeek
		if err := data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
			var err error
			before, err = weeksOf(ctx, store.New(tx))
			return err
		}); err != nil {
			return err
		}
		err := data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
			locked, err := holder.Hold(ctx, tx, tenantID, before)
			if err != nil {
				return err
			}
			after, err := weeksOf(ctx, store.New(tx))
			if err != nil {
				return err
			}
			if !SameUnitWeeks(before, after) {
				return ErrUnitsMoved
			}
			return write(ctx, tx, locked)
		})
		if !errors.Is(err, ErrUnitsMoved) {
			return err
		}
	}
	return ErrUnitChanged
}

// WeeksOf is a writer's unit-week read: the set HeldWrite holds before the write.
type WeeksOf = func(ctx context.Context, q *store.Queries) ([]UnitWeek, error)

// InScope narrows a writer's unit-weeks to those the acting membership may write in (M17-31 security LOW 1): a
// branch manager's unit-weeks outside their branches are dropped, so a target out of scope takes NO unit key. Without
// it Hold waited on (or was refused by) a head-office lock of a unit the manager cannot see, and the 503/409 told them
// the person exists and that a lock was in progress; now the writer reaches its own scope step and answers its 404
// ("no such record"), and 00161's belt still guards any row the write reaches. Head office keeps the whole set. A
// membership that cannot be read takes no key either: the writer's own read of it answers (503), unchanged.
//
// Dropping a unit-week never drops one an allowed write needs declared: every scoped writer's target names the
// person's unit in the record's week (permission.Target: EVERY location in a branch manager's scope -- PunchTargetAt
// for review, void and a manual record, deciderInScope for a claim, leave's inView over each week's home unit), so a
// unit-week out of scope is a target the writer refuses at its own scope step, and writes no row of it. A batch keeps
// its in-scope unit-weeks declared. A claim's approval is head office's alone (00134), and keeps them all.
func InScope(tenantID, actorID uuid.UUID, weeksOf WeeksOf) WeeksOf {
	return func(ctx context.Context, q *store.Queries) ([]UnitWeek, error) {
		ws, err := weeksOf(ctx, q)
		if err != nil || len(ws) == 0 {
			return ws, err
		}
		a, err := adminauth.ReadActorOn(ctx, q, tenantID, actorID)
		if err != nil {
			return nil, nil
		}
		if permission.HeadOffice(a) {
			return ws, nil
		}
		var out []UnitWeek
		for _, w := range ws {
			if a.Scope.Contains(w.Unit.LocationID) {
				out = append(out, w)
			}
		}
		return out, nil
	}
}
