package worklock

// cutoff.go -- the business-day writers' lock check (M17-31 choice 11; M17-28's tenant.LockCheck hook, its LockAsk).
//
// The REACH (ask.Reach) is the write's meaning; the CHECKED SET is choice 11's coarse one, the same set 00161's belt
// (tappa_hr_weeks_open_from, tappa_hr_week_open) refuses, so the two layers give one answer:
//
//   - a person's history: from the week of Day−1 on, every unit the person is in on that Monday or moves into later --
//     only their own units;
//   - a department tier: that one (venue, department) unit; a branch tier: that venue's units (the venue and its
//     departments); the business tier: every unit of the business -- each from the week of Day−1 on;
//   - an exception: its own day's week and, on a Monday, the week before, each at the person's home unit of its Monday.
//
// Reach.Through does not bound the set (choice 11: "erim sınırlı olsa da"): a locked week past the next break refuses too
// -- the named over-refusal (ADR 0053 §3.3). The first locked unit-week by week, then unit key, is named.
//
// It takes NO unit key. The check runs where the hook is called (after the person's lock); a locker takes the unit key
// exclusive and no person lock, so a business-day writer and a locker cannot be in a cycle -- and 00161's belt takes
// each unit's key shared (try, never wait) at the INSERT, so a lock that commits between this read and the INSERT is
// still refused there (state=locked or busy). This is the one stopped writer whose keys are not its first statement;
// the lock-order scan names it.

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/store"
)

var _ tenant.LockCheck = CutoffCheck

// CutoffCheck is tenant.LockCheck: a locked unit-week of the write's checked set refuses it (tenant.ErrWeekLocked, naming
// the first by week, then unit key).
func CutoffCheck(ctx context.Context, tx pgx.Tx, ask tenant.LockAsk) error {
	if !ask.Day.Valid() {
		return nil
	}
	q := store.New(tx)
	if ask.Kind == tenant.LockException {
		return exceptionCheck(ctx, q, ask)
	}
	from := workweek.WeekOf(ask.Day.AddDays(-1))
	in, err := checkedUnits(ctx, q, ask, from)
	if err != nil {
		return err
	}
	rows, err := q.ListLockedUnitWeeksFrom(ctx, store.ListLockedUnitWeeksFromParams{TenantID: ask.TenantID, FromWeek: pgDate(from.Monday())})
	if err != nil {
		return fmt.Errorf("worklock: read the locked weeks: %w", err)
	}
	var hits []UnitWeek
	for _, r := range rows {
		if r.Action != actionLock || !r.WeekStart.Valid {
			continue
		}
		u := tenant.Unit{LocationID: r.LocationID, DepartmentID: r.DepartmentID}
		if !in(u) {
			continue
		}
		hits = append(hits, UnitWeek{Unit: u, Week: workweek.WeekOf(workweek.DateIn(r.WeekStart.Time, time.UTC))})
	}
	if len(hits) == 0 {
		return nil
	}
	return tenant.Locked(tenant.NormalUnitWeeks(hits)[0])
}

// checkedUnits is the units a history or a tier write checks (choice 11).
func checkedUnits(ctx context.Context, q *store.Queries, ask tenant.LockAsk, from workweek.Week) (func(tenant.Unit) bool, error) {
	switch {
	case ask.Kind == tenant.LockPerson:
		if ask.EmployeeID == nil {
			return nil, fmt.Errorf("worklock: a person's business-day write names no person")
		}
		own := map[string]bool{}
		home, ok, err := tenant.HomeUnitOn(ctx, q, ask.TenantID, *ask.EmployeeID, from.Monday())
		if err != nil {
			return nil, err
		}
		if ok {
			own[home.UnitText()] = true
		}
		rows, err := q.ListPersonUnitAssignments(ctx, store.ListPersonUnitAssignmentsParams{TenantID: ask.TenantID, EmployeeID: *ask.EmployeeID})
		if err != nil {
			return nil, fmt.Errorf("worklock: read the person's units: %w", err)
		}
		for _, r := range rows {
			if workweek.DateIn(r.EffectiveFrom.Time, time.UTC).After(from.Monday()) {
				own[tenant.Unit{LocationID: r.LocationID, DepartmentID: r.DepartmentID}.UnitText()] = true
			}
		}
		return func(u tenant.Unit) bool { return own[u.UnitText()] }, nil
	case ask.Level == tenant.CutoffDepartment:
		dep := ask.Subject
		return func(u tenant.Unit) bool { return u.DepartmentID != nil && *u.DepartmentID == dep }, nil
	case ask.Level == tenant.CutoffBranch:
		venue := ask.Subject
		return func(u tenant.Unit) bool { return u.LocationID == venue }, nil
	case ask.Level == tenant.CutoffBusiness:
		return func(tenant.Unit) bool { return true }, nil
	}
	return nil, fmt.Errorf("worklock: a business-day write of an unknown shape (%s, %s)", ask.Kind, ask.Level)
}

// exceptionCheck is an exception's exact set (choice 7): its day's week and, on a Monday, the week before, each at the
// person's home unit of its Monday (00161's tappa_hr_week_open); a person with no unit there is not locked.
func exceptionCheck(ctx context.Context, q *store.Queries, ask tenant.LockAsk) error {
	if ask.EmployeeID == nil {
		return fmt.Errorf("worklock: an exception names no person")
	}
	weeks := []workweek.Week{workweek.WeekOf(ask.Day)}
	if ask.Day.Weekday() == time.Monday {
		weeks = append([]workweek.Week{workweek.WeekOf(ask.Day.AddDays(-1))}, weeks...)
	}
	rows, err := q.ListLockedUnitWeeksFrom(ctx, store.ListLockedUnitWeeksFromParams{TenantID: ask.TenantID, FromWeek: pgDate(weeks[0].Monday())})
	if err != nil {
		return fmt.Errorf("worklock: read the locked weeks: %w", err)
	}
	for _, w := range weeks {
		home, ok, err := tenant.HomeUnitOn(ctx, q, ask.TenantID, *ask.EmployeeID, w.Monday())
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		for _, r := range rows {
			if r.Action != actionLock || !r.WeekStart.Valid || workweek.DateIn(r.WeekStart.Time, time.UTC) != w.Monday() {
				continue
			}
			u := tenant.Unit{LocationID: r.LocationID, DepartmentID: r.DepartmentID}
			if u.UnitText() == home.UnitText() {
				return tenant.Locked(UnitWeek{Unit: u, Week: w})
			}
		}
	}
	return nil
}
