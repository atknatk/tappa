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

// LeavePlan is the label arm's leave half (M17-23; CLAUDE.md §7: the interface is the consumer's): internal/domain/leave
// implements it, because the counters, the view of a record and the 00144 refusals are that package's -- the plan
// keeps no copy of a leave rule. Every method runs in the plan write's own transaction (tx), so the label and the
// slices are one commit.
type LeavePlan interface {
	// LockPerson takes the person's 'leave:' lock: after 'shift-plan:', before the server's clock (M17-22 choice 10).
	LockPerson(ctx context.Context, tx pgx.Tx, tenantID, employeeID uuid.UUID) error
	// PlanDays is the label arm's steps 7-10 (q.Label set) -- a refusal, or what the write changes -- and, for the
	// slice arm (q.Label ""), only the unit's own planned labels on the dates, which the slices end.
	PlanDays(ctx context.Context, tx pgx.Tx, q LeaveQuery) (LeaveChange, error)
	// WritePlan writes the change under the plan's parent entry: the ended labels' cancellations, then the new labels.
	WritePlan(ctx context.Context, tx pgx.Tx, w LeaveWrite) (LeaveWritten, error)
	// Refusal maps a database refusal of the leave half (00144's belts, by constraint name) to its sentinel; any other
	// error comes back as it is.
	Refusal(err error) error
	// UnitLabels is the unit's OWN live day labels (origin shift_plan, written at this unit) of people over days: a
	// copy's and a template's source labels and a bulk write's conflicts (M17-15). It applies no scope: the caller
	// asks it about the source only for people in full view (FullView), and uses a target day's label of anyone else
	// only as the fact that the day holds this unit's plan -- never its kind.
	UnitLabels(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, unit Unit, people []uuid.UUID, days workweek.Range) ([]UnitLabel, error)
	// FullView is, of people, the ones whose labels the actor may read and write on every given Monday: the person's
	// home unit on it is in the actor's ActLeaveMark scope (M17-20's view of a record; M17-23 step 7). The others are
	// cover people: their labels are neither read nor copied (M17-23's hand-over to M17-15).
	FullView(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, who permission.Actor, people []uuid.UUID, mondays []workweek.Date) (map[uuid.UUID]bool, error)
	// LeaveOnDays is /v1's step 5a (M17-44b choice 7, N3): of dates, the ones the person's live leave of the leave class
	// holds -- any state but rejected or cancelled, at any unit or none (leaverules.HoldsTheDay). It writes and ends
	// nothing; a code outside the closed set is an error. The panel's arms never call it.
	LeaveOnDays(ctx context.Context, tx pgx.Tx, tenantID, employeeID uuid.UUID, dates []workweek.Date) ([]workweek.Date, error)
}

// UnitLabel is one live day label the unit itself wrote: the person, the day, its kind, and whether it is still a
// planned label (Planned false: confirmed into real leave since -- M17-22 Confirm).
type UnitLabel struct {
	EmployeeID uuid.UUID
	Day        workweek.Date
	Kind       LabelKind
	Planned    bool
}

// LeaveQuery is what PlanDays is asked: the person, the unit, the dates (one ISO week) and the label.
type LeaveQuery struct {
	TenantID, ActorID, EmployeeID uuid.UUID
	// Who is the acting account as read in this transaction (the matrix's actor).
	Who   permission.Actor
	Unit  Unit
	Dates []workweek.Date
	// Label is "" for the slice arm.
	Label LabelKind
}

// LeaveChange is PlanDays' answer: what the write does to the person's leave on the dates.
type LeaveChange struct {
	// Mark are the dates that take the label anew, in date order.
	Mark []workweek.Date
	// End are the unit's own live planned labels the write cancels (another label's, or any under the slice arm).
	End []uuid.UUID
	// Unchanged are the dates that already carry the label at this unit.
	Unchanged []workweek.Date
}

// LeaveWrite is WritePlan's input: the change, its label and the parent entry it is written under.
type LeaveWrite struct {
	TenantID, ActorID, EmployeeID, Entry uuid.UUID
	Unit                                 Unit
	Label                                LabelKind
	Change                               LeaveChange
}

// LeaveWritten is what WritePlan wrote: the new labels' ids, by date, and the ended ones.
type LeaveWritten struct {
	Marked, Ended []uuid.UUID
}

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
	if cmd.Label != "" && s.leave == nil {
		return Written{}, ErrNoLabels
	}
	tenantID := actor.TenantID()
	if tenantID == uuid.Nil || actor.AdminUserID() == uuid.Nil {
		return Written{}, adminauth.ErrNoActor
	}
	actorID := actor.AdminUserID()
	var out Written
	err := s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		out = Written{}
		// 1. The actor's mark is the transaction's first statement (00142's actor belt reads it); it takes no lock.
		if err := actor.Mark(ctx, tx); err != nil {
			return fmt.Errorf("shifts: mark the actor: %w", err)
		}
		// ... then, for the slice arm, the business's mark FOR SHARE (M17-44b choice 5; connected.go): a connected
		// business takes its slices from its connected system. The label arm stays open and does not read it.
		if cmd.Label == "" {
			if err := slicesOpen(ctx, store.New(tx), tenantID); err != nil {
				return err
			}
		}
		var err error
		out, err = s.replaceLocked(ctx, tx, tenantID, cmd, replacePath{
			actorID: actorID,
			// 2. The scope, read in this transaction (one statement: the role and the scope are one snapshot).
			unit: func(ctx context.Context, q *store.Queries) (permission.Actor, error) {
				who, err := adminauth.ReadActor(ctx, tx, tenantID, actorID)
				if err != nil {
					return permission.Actor{}, fmt.Errorf("shifts: read the acting account: %w", adminauth.ScopeUnavailable(err))
				}
				return who, mayPlanUnit(ctx, q, tenantID, who, cmd.Unit)
			},
		})
		return err
	})
	if err != nil {
		if connectionRefused(err) {
			// 00178's closure belt under the Go gate: the same answer.
			return Written{}, ErrPlanFromRMS
		}
		return Written{}, writeRefusal(err, cmd.Week(), s.leave)
	}
	return out, nil
}

// replaceLocked is a replace of days from the person's locks to the write (the package comment's steps 1-7, after the
// transaction's first statements), for both entries: the panel's ReplaceDays and /v1's ReplaceDaysTx (connected.go).
// p names what they differ in.
func (s *Service) replaceLocked(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, cmd ReplaceDays, p replacePath) (Written, error) {
	q := store.New(tx)
	// The person's shift-plan lock, with the facts step 5 reads. No row: nobody to lock, and the answer waits for
	// every refusal that needs no knowledge of the person.
	person, err := q.LockPlanPerson(ctx, store.LockPlanPersonParams{TenantID: tenantID, EmployeeID: cmd.EmployeeID})
	onRoster := true
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		onRoster = false
	case err != nil:
		return Written{}, fmt.Errorf("shifts: lock the person's plan: %w", err)
	}
	// ... then the person's leave lock, in both arms: the slice arm may end a label too (M17-23 step 2). The
	// order -- 'shift-plan:' then 'leave:' -- is every writer's (M17-22 choice 10); leave's own writers take
	// 'leave:' alone, so no two writers wait on each other in opposite orders.
	if onRoster && s.leave != nil {
		if err := s.leave.LockPerson(ctx, tx, tenantID, cmd.EmployeeID); err != nil {
			return Written{}, fmt.Errorf("shifts: lock the person's leave: %w", err)
		}
	}
	// The server's clock, read once the locks are held: a write that queued behind another is measured when it
	// runs, not when it arrived.
	now := s.now()

	// 2. The unit (p.unit: the panel's scope, or /v1's unit alone).
	who, err := p.unit(ctx, q)
	if err != nil {
		return Written{}, err
	}

	// 3. The plan lock: the server's clock, the business's zone. It needs nothing of the person.
	clock, err := q.GetTenantClock(ctx, tenantID)
	if err != nil {
		return Written{}, fmt.Errorf("shifts: read the business's zone: %w", err)
	}
	zone, err := time.LoadLocation(clock.Timezone)
	if err != nil {
		return Written{}, fmt.Errorf("shifts: load the business's zone: %w", err)
	}
	if w, locked := lockedWeek(cmd.Dates, now, zone); locked {
		return Written{}, &WeekLockedError{Week: w}
	}

	// 4. The write's own slices (SH-14): one date's slices are the same on every date, so the pairs of every
	// date are the same pairs -- the check over all of them is the card's "every date" read literally. It needs
	// nothing of the person either.
	if _, _, overlap := shiftplan.FirstOverlap(freshOf(cmd)); overlap {
		return Written{}, ErrSelfOverlap
	}

	// 5. The person: on the roster, not archived, every date inside the employment window. Only an actor who
	// may read the person (ActEmployeeRead over the profile venue, tenant.PersonInScopeTx's rule) is told which
	// of the three it is and which date: for anyone else -- a cover shift for another branch's person -- the
	// three are one dateless answer, so a refused write cannot be used to read another branch's person
	// (ADR 0052 Ç1; the cover search's narrow fields, HR-REF §1.2.11). /v1 reads the whole business: it is told.
	if !onRoster {
		return Written{}, ErrUnknownPerson
	}
	var home []uuid.UUID
	if person.LocationID != nil {
		home = []uuid.UUID{*person.LocationID}
	}
	mayRead := p.api || permission.Decide(who, permission.ActEmployeeRead, permission.Target{Locations: home}).Allow
	if person.Status == statusArchived {
		return Written{}, ErrUnknownPerson
	}
	if d, outside := outsideEmployment(cmd.Dates, workweek.Employment{Hire: dateOf(person.HireDate), Termination: dateOf(person.TerminationDate)}); outside {
		if !mayRead {
			return Written{}, ErrUnknownPerson
		}
		return Written{}, &EmploymentError{Date: d}
	}

	// 5a and 6: the leave half and the other units (planDays; /v1's apiDays).
	var change dayChange
	if p.api {
		change, err = s.apiDays(ctx, tx, tenantID, cmd)
	} else {
		change, err = s.planDays(ctx, tx, tenantID, p.actorID, who, cmd)
	}
	if err != nil {
		return Written{}, err
	}

	if s.beforeWrite != nil {
		s.beforeWrite(ctx)
	}

	// 7. The write.
	var entry uuid.UUID
	if p.api {
		entry, err = q.InsertAPIReplaceDaysEntry(ctx, store.InsertAPIReplaceDaysEntryParams{
			TenantID: tenantID, LocationID: cmd.LocationID, DepartmentID: cmd.DepartmentID,
		})
	} else {
		entry, err = q.InsertReplaceDaysEntry(ctx, store.InsertReplaceDaysEntryParams{
			TenantID: tenantID, LocationID: cmd.LocationID, DepartmentID: cmd.DepartmentID, CreatedBy: p.actorID,
		})
	}
	if err != nil {
		return Written{}, fmt.Errorf("shifts: write the log entry: %w", err)
	}
	var out Written
	if p.api {
		out, err = s.writeAPIDays(ctx, tx, tenantID, cmd, entry, change)
	} else {
		out, err = s.writeDays(ctx, tx, tenantID, p.actorID, cmd, entry, change)
	}
	if err != nil {
		return Written{}, err
	}
	out.Entry = entry
	return out, nil
}

// writeRefusal is ReplaceDays' error tail. The plan lock first: 00142's and 00144's belts both refuse with TS001 on
// shift_plan_week_is_open, at the INSERT or at the commit -- one answer, ErrWeekLocked, whatever the leave half would
// make of it. Only then the leave half's map of its own belts (leave may be nil: no label half).
func writeRefusal(err error, week workweek.Week, leave LeavePlan) error {
	if locked := weekLockedFrom(err, week); locked != nil {
		return locked
	}
	if leave != nil {
		return leave.Refusal(err)
	}
	return err
}

// mayPlanUnit is step 2 over a unit, in the caller's transaction: the unit is this business's, the actor may plan it
// (ActShiftPlan on its venue) -- an out-of-scope unit answers exactly as one that does not exist (ErrUnknownUnit) --
// and its two halves agree (ErrUnitMismatch). Every plan write asks it: a replace of days, a copy, a template's save,
// application and deletion (M17-15).
func mayPlanUnit(ctx context.Context, q *store.Queries, tenantID uuid.UUID, who permission.Actor, u Unit) error {
	unit, err := q.GetShiftUnit(ctx, store.GetShiftUnitParams{TenantID: tenantID, LocationID: u.LocationID, DepartmentID: u.DepartmentID})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrUnknownUnit
	}
	if err != nil {
		return fmt.Errorf("shifts: read the unit: %w", err)
	}
	venues := []uuid.UUID{unit.LocationID}
	mismatch := false
	if u.DepartmentID != nil {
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
	return nil
}

// freshOf is the command's new rows: every slice on every date, keyed by the target unit.
func freshOf(cmd ReplaceDays) []shiftplan.Planned {
	key := cmd.Key()
	fresh := make([]shiftplan.Planned, 0, len(cmd.Dates)*len(cmd.Slices))
	for _, d := range cmd.Dates {
		for _, sl := range cmd.Slices {
			fresh = append(fresh, shiftplan.Planned{Day: d, Shift: sl, Unit: key})
		}
	}
	return fresh
}

// dayChange is what a replace of days does once every check has passed: the unit's live rows it removes, the rows
// it writes and the leave change of its label half.
type dayChange struct {
	own   []uuid.UUID
	fresh []shiftplan.Planned
	leave LeaveChange
}

// planDays is a replace of days' person-level steps 5a and 6 inside a running transaction, for a person the caller
// has already locked (both locks) and found plannable on every date (step 5): the leave half (M17-23 steps 7-10),
// then ownership and the other units' rows (SH-12...SH-16). It writes nothing. ReplaceDays runs it once; a copy or
// a template (M17-15, bulk.go) runs it per person and per group of dates with the same content, so a bulk write is
// the editor's write replayed -- the same checks in the same order (HR-REF §2.10, §2.12/6).
func (s *Service) planDays(ctx context.Context, tx pgx.Tx, tenantID, actorID uuid.UUID, who permission.Actor, cmd ReplaceDays) (dayChange, error) {
	q := store.New(tx)
	fresh := freshOf(cmd)

	// 5a. The leave half (M17-23 steps 7-10): the label arm's view, conflicts and gates -- the person is known to
	// be plannable by now, so these come after step 5 -- and, for the slice arm, the unit's own labels the slices
	// end.
	var change LeaveChange
	if s.leave != nil {
		var err error
		if change, err = s.leave.PlanDays(ctx, tx, LeaveQuery{
			TenantID: tenantID, ActorID: actorID, EmployeeID: cmd.EmployeeID, Who: who, Unit: cmd.Unit,
			Dates: cmd.Dates, Label: cmd.Label,
		}); err != nil {
			return dayChange{}, err
		}
	}

	own, err := otherUnits(ctx, q, tenantID, cmd, fresh)
	if err != nil {
		return dayChange{}, err
	}
	return dayChange{own: own, fresh: fresh, leave: change}, nil
}

// otherUnits is step 6 for both entries (planDays, /v1's apiDays): the person's live rows on the dates at every unit
// -- the target unit's are the cell's, returned for removal; another unit's clashes with a new slice (*ClashError).
func otherUnits(ctx context.Context, q *store.Queries, tenantID uuid.UUID, cmd ReplaceDays, fresh []shiftplan.Planned) ([]uuid.UUID, error) {
	key := cmd.Key()
	// 6. Ownership and the other units (SH-12, SH-13, SH-15, SH-16): every live row of the person on the dates,
	// at every unit. A label has no slice, so it clashes with nothing: another unit's row stays beside it.
	days := make([]pgtype.Date, 0, len(cmd.Dates))
	for _, d := range cmd.Dates {
		days = append(days, pgDay(d))
	}
	live, err := q.ListLivePersonShiftsOnDays(ctx, store.ListLivePersonShiftsOnDaysParams{TenantID: tenantID, EmployeeID: cmd.EmployeeID, Days: days})
	if err != nil {
		return nil, fmt.Errorf("shifts: read the person's days: %w", err)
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
			return nil, fmt.Errorf("shifts: read the person's days: %w", err)
		}
		others = append(others, shiftplan.Planned{Day: dateOf(r.WorkDate), Shift: sh, Unit: otherKey(u, key)})
		otherRows = append(otherRows, r)
	}
	for _, f := range fresh {
		if j, clash := shiftplan.Clash(f, others); clash {
			e := &ClashError{Date: others[j].Day, Shift: others[j].Shift, Venue: otherRows[j].LocationName,
				Unit:     Unit{LocationID: otherRows[j].LocationID, DepartmentID: otherRows[j].DepartmentID},
				VenueRef: otherRows[j].LocationExternalRef}
			if otherRows[j].DepartmentName != nil {
				e.Department = *otherRows[j].DepartmentName
			}
			return nil, e
		}
	}
	return own, nil
}

// writeDays is step 7 under a parent entry the caller has written: a 'removed' child per replaced row, a row and its
// 'created' child per slice and date, then the label rows under the same parent (their plan entry) -- the ended
// labels, then the new ones. Written.Entry is the caller's to set.
func (s *Service) writeDays(ctx context.Context, tx pgx.Tx, tenantID, actorID uuid.UUID, cmd ReplaceDays, entry uuid.UUID, c dayChange) (Written, error) {
	q := store.New(tx)
	var out Written
	child := func(kind string, shift uuid.UUID) error {
		return q.InsertShiftLogChild(ctx, store.InsertShiftLogChildParams{
			TenantID: tenantID, ParentID: &entry, Kind: kind, LocationID: cmd.LocationID,
			DepartmentID: cmd.DepartmentID, ShiftID: &shift, CreatedBy: actorID,
		})
	}
	for _, id := range c.own {
		if err := child(kindRemoved, id); err != nil {
			return Written{}, fmt.Errorf("shifts: remove a replaced shift: %w", err)
		}
		out.Removed = append(out.Removed, id)
	}
	for _, f := range c.fresh {
		id, err := q.InsertPlannedShift(ctx, store.InsertPlannedShiftParams{
			TenantID: tenantID, EmployeeID: cmd.EmployeeID, LocationID: cmd.LocationID, DepartmentID: cmd.DepartmentID,
			WorkDate: pgDay(f.Day), StartTime: pgClock(f.Start), EndTime: pgClock(f.End), CreatedBy: actorID,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			// The statement's own pair check (the belt under step 2's): the department moved away from the
			// venue between the read and the write, or the read was wrong.
			return Written{}, ErrUnitMismatch
		}
		if err != nil {
			return Written{}, fmt.Errorf("shifts: write a shift: %w", err)
		}
		if err := child(kindCreated, id); err != nil {
			return Written{}, fmt.Errorf("shifts: log a written shift: %w", err)
		}
		out.Created = append(out.Created, id)
	}
	// The label rows, under the same parent (their plan entry): the ended labels, then the new ones.
	if s.leave != nil && (len(c.leave.End) > 0 || len(c.leave.Mark) > 0) {
		got, err := s.leave.WritePlan(ctx, tx, LeaveWrite{
			TenantID: tenantID, ActorID: actorID, EmployeeID: cmd.EmployeeID, Entry: entry, Unit: cmd.Unit,
			Label: cmd.Label, Change: c.leave,
		})
		if err != nil {
			return Written{}, err
		}
		out.Labelled, out.Unlabelled = got.Marked, got.Ended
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
