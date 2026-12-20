package shifts

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/domain/shiftplan"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
)

// The log's two child kinds (00142's shift_log_kind_known).
const (
	kindCreated = "created"
	kindRemoved = "removed"
)

// The plan lock's refusal as the database spells it (00142's shift_plan_week_is_open, 00143's commit-time pair).
const (
	sqlstateWeekLocked   = "TS001"
	constraintWeekLocked = "shift_plan_week_is_open"
)

// statusArchived is an archived person's status (M17-07: the archive is the deactivation).
const statusArchived = "deactivated"

// ReplaceDays writes cmd for actor: one transaction, every check for every date first (the package comment's order),
// then the parent entry, a 'removed' child per replaced row, and a row and its 'created' child per slice and date.
// A refused write leaves no row -- not in the plan, not in the log, not in audit_log.
func (s *Service) ReplaceDays(ctx context.Context, actor Actor, cmd ReplaceDays) (Written, error) {
	if actor == nil {
		return Written{}, adminauth.ErrNoActor
	}
	if err := cmd.check(); err != nil {
		return Written{}, err
	}
	tenantID := actor.TenantID()
	if tenantID == uuid.Nil || actor.AdminUserID() == uuid.Nil {
		return Written{}, adminauth.ErrNoActor
	}
	var out Written
	err := s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		out = Written{}
		// 1. The actor's mark is the transaction's first statement (00142's actor belt reads it); it takes no lock.
		if err := actor.Mark(ctx, tx); err != nil {
			return fmt.Errorf("shifts: mark the actor: %w", err)
		}
		q := store.New(tx)
		// ... then the person's shift-plan lock, with the facts step 5 reads. No row: nobody to lock, and the
		// answer waits for every refusal that needs no knowledge of the person.
		person, err := q.LockPlanPerson(ctx, store.LockPlanPersonParams{TenantID: tenantID, EmployeeID: cmd.EmployeeID})
		onRoster := true
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			onRoster = false
		case err != nil:
			return fmt.Errorf("shifts: lock the person's plan: %w", err)
		}
		// The server's clock, read once the lock is held: a write that queued behind another is measured when it
		// runs, not when it arrived.
		now := s.now()

		// 2. The scope, read in this transaction (one statement: the role and the scope are one snapshot).
		who, err := adminauth.ReadActor(ctx, tx, tenantID, actor.AdminUserID())
		if err != nil {
			return fmt.Errorf("shifts: read the acting account: %w", adminauth.ScopeUnavailable(err))
		}
		unit, err := q.GetShiftUnit(ctx, store.GetShiftUnitParams{TenantID: tenantID, LocationID: cmd.LocationID, DepartmentID: cmd.DepartmentID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrUnknownUnit
		}
		if err != nil {
			return fmt.Errorf("shifts: read the unit: %w", err)
		}
		venues := []uuid.UUID{unit.LocationID}
		mismatch := false
		if cmd.DepartmentID != nil {
			if unit.DepartmentLocationID == nil {
				return ErrUnknownUnit
			}
			if *unit.DepartmentLocationID != unit.LocationID {
				// Both venues are asked: the pair's refusal (400) is answered only to an actor who may plan at
				// both, so it tells nobody that an out-of-scope department exists.
				venues = append(venues, *unit.DepartmentLocationID)
				mismatch = true
			}
		}
		if !permission.Decide(who, permission.ActShiftPlan, permission.Target{Locations: venues}).Allow {
			return ErrUnknownUnit
		}
		if mismatch {
			return ErrUnitMismatch
		}

		// 3. The plan lock: the server's clock, the business's zone. It needs nothing of the person.
		clock, err := q.GetTenantClock(ctx, tenantID)
		if err != nil {
			return fmt.Errorf("shifts: read the business's zone: %w", err)
		}
		zone, err := time.LoadLocation(clock.Timezone)
		if err != nil {
			return fmt.Errorf("shifts: load the business's zone: %w", err)
		}
		if w, locked := lockedWeek(cmd.Dates, now, zone); locked {
			return &WeekLockedError{Week: w}
		}

		// 4. The write's own slices (SH-14): one date's slices are the same on every date, so the pairs of every
		// date are the same pairs -- the check over all of them is the card's "every date" read literally. It needs
		// nothing of the person either.
		key := cmd.Key()
		fresh := make([]shiftplan.Planned, 0, len(cmd.Dates)*len(cmd.Slices))
		for _, d := range cmd.Dates {
			for _, sl := range cmd.Slices {
				fresh = append(fresh, shiftplan.Planned{Day: d, Shift: sl, Unit: key})
			}
		}
		if _, _, overlap := shiftplan.FirstOverlap(fresh); overlap {
			return ErrSelfOverlap
		}

		// 5. The person: on the roster, not archived, every date inside the employment window. Only an actor who
		// may read the person (ActEmployeeRead over the profile venue, tenant.PersonInScopeTx's rule) is told which
		// of the three it is and which date: for anyone else -- a cover shift for another branch's person -- the
		// three are one dateless answer, so a refused write cannot be used to read another branch's person
		// (ADR 0052 Ç1; the cover search's narrow fields, HR-REF §1.2.11).
		if !onRoster {
			return ErrUnknownPerson
		}
		var home []uuid.UUID
		if person.LocationID != nil {
			home = []uuid.UUID{*person.LocationID}
		}
		mayRead := permission.Decide(who, permission.ActEmployeeRead, permission.Target{Locations: home}).Allow
		if person.Status == statusArchived {
			return ErrUnknownPerson
		}
		if d, outside := outsideEmployment(cmd.Dates, workweek.Employment{Hire: dateOf(person.HireDate), Termination: dateOf(person.TerminationDate)}); outside {
			if !mayRead {
				return ErrUnknownPerson
			}
			return &EmploymentError{Date: d}
		}

		// 6. Ownership and the other units (SH-12, SH-13, SH-15, SH-16): every live row of the person on the dates,
		// at every unit.
		days := make([]pgtype.Date, 0, len(cmd.Dates))
		for _, d := range cmd.Dates {
			days = append(days, pgDay(d))
		}
		live, err := q.ListLivePersonShiftsOnDays(ctx, store.ListLivePersonShiftsOnDaysParams{TenantID: tenantID, EmployeeID: cmd.EmployeeID, Days: days})
		if err != nil {
			return fmt.Errorf("shifts: read the person's days: %w", err)
		}
		var own []uuid.UUID
		var others []shiftplan.Planned
		var otherRows []store.ListLivePersonShiftsOnDaysRow
		for _, r := range live {
			u := Unit{LocationID: r.LocationID, DepartmentID: r.DepartmentID}
			if u.Is(cmd.Unit) {
				own = append(own, r.ID)
				continue
			}
			sh, err := shiftOf(r.StartTime, r.EndTime)
			if err != nil {
				return fmt.Errorf("shifts: read the person's days: %w", err)
			}
			others = append(others, shiftplan.Planned{Day: dateOf(r.WorkDate), Shift: sh, Unit: otherKey(u, key)})
			otherRows = append(otherRows, r)
		}
		for _, f := range fresh {
			if j, clash := shiftplan.Clash(f, others); clash {
				e := &ClashError{Date: others[j].Day, Shift: others[j].Shift, Venue: otherRows[j].LocationName}
				if otherRows[j].DepartmentName != nil {
					e.Department = *otherRows[j].DepartmentName
				}
				return e
			}
		}

		if s.beforeWrite != nil {
			s.beforeWrite(ctx)
		}

		// 7. The write.
		actorID := actor.AdminUserID()
		entry, err := q.InsertReplaceDaysEntry(ctx, store.InsertReplaceDaysEntryParams{
			TenantID: tenantID, LocationID: cmd.LocationID, DepartmentID: cmd.DepartmentID, CreatedBy: actorID,
		})
		if err != nil {
			return fmt.Errorf("shifts: write the log entry: %w", err)
		}
		out.Entry = entry
		child := func(kind string, shift uuid.UUID) error {
			return q.InsertShiftLogChild(ctx, store.InsertShiftLogChildParams{
				TenantID: tenantID, ParentID: &entry, Kind: kind, LocationID: cmd.LocationID,
				DepartmentID: cmd.DepartmentID, ShiftID: &shift, CreatedBy: actorID,
			})
		}
		for _, id := range own {
			if err := child(kindRemoved, id); err != nil {
				return fmt.Errorf("shifts: remove a replaced shift: %w", err)
			}
			out.Removed = append(out.Removed, id)
		}
		for _, f := range fresh {
			id, err := q.InsertPlannedShift(ctx, store.InsertPlannedShiftParams{
				TenantID: tenantID, EmployeeID: cmd.EmployeeID, LocationID: cmd.LocationID, DepartmentID: cmd.DepartmentID,
				WorkDate: pgDay(f.Day), StartTime: pgClock(f.Start), EndTime: pgClock(f.End), CreatedBy: actorID,
			})
			if errors.Is(err, pgx.ErrNoRows) {
				// The statement's own pair check (the belt under step 2's): the department moved away from the
				// venue between the read and the write, or the read was wrong.
				return ErrUnitMismatch
			}
			if err != nil {
				return fmt.Errorf("shifts: write a shift: %w", err)
			}
			if err := child(kindCreated, id); err != nil {
				return fmt.Errorf("shifts: log a written shift: %w", err)
			}
			out.Created = append(out.Created, id)
		}
		return nil
	})
	if err != nil {
		if locked := weekLockedFrom(err, cmd.Week()); locked != nil {
			return Written{}, locked
		}
		return Written{}, err
	}
	return out, nil
}

// otherKey is the clash key of a live row the write keeps as another unit's. shiftplan.Clash skips a row whose key is
// the slice's own (the cell's rows are replaced, not clashed with), and Unit.Key() is the department alone when there
// is one -- so a row whose pair disagrees with the target's but whose department is the target's (a mismatched pair
// an owner or an ops session wrote: 00142's named cost (b)) would share the key and slip past the clash, booking the
// person twice. Such a row is keyed by its venue instead: a venue id is never a department id, so it always counts.
func otherKey(u Unit, target [16]byte) [16]byte {
	if k := u.Key(); k != target {
		return k
	}
	return [16]byte(u.LocationID)
}

// weekLockedFrom turns the database's plan-lock refusal into the Go gate's: TS001 on shift_plan_week_is_open, from
// 00142's INSERT-time belt (an error of fn) or from 00143's commit-time one (Commit's error, wrapped by WithTenant)
// -- one answer, ErrWeekLocked, whichever clock decided (the card's step 4: a skew between this server's clock and
// the database's at the boundary still answers 403). nil for any other error.
func weekLockedFrom(err error, w workweek.Week) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && (pg.Code == sqlstateWeekLocked || pg.ConstraintName == constraintWeekLocked) {
		return &WeekLockedError{Week: w}
	}
	return nil
}

func pgDay(d workweek.Date) pgtype.Date {
	return pgtype.Date{Time: time.Date(d.Year, d.Month, d.Day, 0, 0, 0, 0, time.UTC), Valid: true}
}

// dateOf is a date column's day; the zero Date for NULL (an Employment's "not recorded").
func dateOf(d pgtype.Date) workweek.Date {
	if !d.Valid {
		return workweek.Date{}
	}
	return workweek.DateIn(d.Time, time.UTC)
}

// microsPerMinute: a time column carries microseconds after midnight.
const microsPerMinute = 60_000_000

func pgClock(c shiftplan.Clock) pgtype.Time {
	return pgtype.Time{Microseconds: int64(c) * microsPerMinute, Valid: true}
}

// shiftOf reads a row's two times. 00142's CHECKs hold them to whole minutes below 24:00; a value that is not one is
// an error, never a slice.
func shiftOf(start, end pgtype.Time) (shiftplan.Shift, error) {
	s, err := clockOf(start)
	if err != nil {
		return shiftplan.Shift{}, err
	}
	e, err := clockOf(end)
	if err != nil {
		return shiftplan.Shift{}, err
	}
	return shiftplan.Shift{Start: s, End: e}, nil
}

func clockOf(t pgtype.Time) (shiftplan.Clock, error) {
	if !t.Valid || t.Microseconds%microsPerMinute != 0 {
		return 0, shiftplan.ErrNotAClock
	}
	return shiftplan.ClockAt(int(t.Microseconds / microsPerMinute))
}
