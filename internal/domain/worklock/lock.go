package worklock

// lock.go -- the lock and unlock transactions (choice 10), the unit-week's state and the pre-lock list (choice 13).
//
// THE LOCK TRANSACTION, IN ORDER: lock_timeout 5 s → the unit's ONE key EXCLUSIVE (it waits for every writer holding it
// shared; later writers queue behind it -- Postgres's queue, no starvation; the wait is the named cost "kilitleme
// yönetici yazmalarını bekletir") → Actor.Mark → the writer's role (head office: ActWeekLock) and the unit's pair → the
// state (already locked: the idempotent short-circuit, "Already locked.", nothing written) → the snapshot's reads
// (plain SELECTs: no row lock, no person lock, no feed counter) → the event → the snapshot rows → audit_log
// (`week.locked`: the unit's and the week's ids and the people's count -- no name). Unlock: the same key, the event,
// the audit row; no snapshot.
//
// The locker deliberately does not restore lock_timeout: its exclusive unit key must never wait longer than 5 s behind
// any lock (T337).

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
)

// The audit actions.
const (
	ActionLocked   = "week.locked"
	ActionUnlocked = "week.unlocked"
)

var (
	// ErrInvalid: no unit or no week.
	ErrInvalid = errors.New("worklock: a lock names a unit and a week")
	// ErrNotAvailable: the parity release switch is off for this business (FD-1), or the snapshot's figures are not
	// built yet (M17-32): nothing is read or written.
	ErrNotAvailable = errors.New("worklock: locking a week is not available for this business")
	// ErrUnknownUnit: the unit is not this business's (or its department is not under its venue).
	ErrUnknownUnit = errors.New("worklock: no such unit")
	// ErrNotAllowed: the writer is not head office (ActWeekLock), or not an active manager login of the business.
	ErrNotAllowed = errors.New("worklock: only head office locks a week")
	// ErrAlreadyLocked: the unit-week's newest event is a lock ("Already locked."); nothing was written.
	ErrAlreadyLocked = errors.New("worklock: the week is already locked")
	// ErrNotLocked: an unlock of a unit-week that is not locked; nothing was written.
	ErrNotLocked = errors.New("worklock: the week is not locked")
)

// Database is the one method the service needs (db.DB.WithTenant).
type Database interface {
	WithTenant(ctx context.Context, tenantID uuid.UUID, fn db.TxFunc) error
}

// Trail appends an audit row inside the write's own transaction (audit.Recorder.RecordTx).
type Trail interface {
	RecordTx(ctx context.Context, tx pgx.Tx, e audit.Event) (uuid.UUID, error)
}

// Actor is the verified panel admin (adminauth.Actor in production; only Verify makes one).
type Actor interface {
	TenantID() uuid.UUID
	AdminUserID() uuid.UUID
	Mark(ctx context.Context, tx pgx.Tx) error
}

// Snapshot is a unit-week's frozen numbers (ADR 0053 §2.2): numbers only -- no name, no code, no leave type, no reason.
type Snapshot struct {
	People []SnapshotPerson
	Days   []SnapshotDay
}

// SnapshotPerson is one person's week: the total, the raw rows the snapshot read (the late counter's input), whether
// they were home staff and the Phase E figures (nil: a Phase D row, figures_version NULL).
type SnapshotPerson struct {
	EmployeeID   uuid.UUID
	TotalMinutes int64
	RowsSeen     int32
	Home         bool
	Figures      *Figures
}

// FiguresVersion is the version the freezer writes: 2 = 00163's overtime columns and 00164's planned minutes.
const FiguresVersion int16 = 2

// Figures is a snapshot person's Phase E figures (M17-38 choice 10, M17-39 choice 6; ADR 0053's Phase E note): counts,
// minutes and one derived bit -- never a pay type, a leave type, a reason or a name. 00163's and 00164's CHECKs say
// which are set for which row.
type Figures struct {
	Version int16
	// Applies is the eligibility bit at the lock (monthly pay + full time + a contract), on every row: a visitor's
	// Overtime looks at it too (GC-03).
	Applies bool
	// Owed is a home row's frozen obligation (the Fixed column), set exactly when Applies.
	Owed *int64
	// Worked (the full run's week), Unbucketed and CreditDays are a home row's; a visitor's are nil -- their week is
	// scored at their home unit.
	Worked     *int64
	Unbucketed *int32
	CreditDays *int16
	// Planned is the person's planned minutes in the unit, on every row; 0 = no plan.
	Planned int64
}

// SnapshotDay is one person's day: the unit's minutes and, on a home row, the minutes elsewhere.
type SnapshotDay struct {
	EmployeeID       uuid.UUID
	Day              workweek.Date
	UnitMinutes      int64
	ElsewhereMinutes int64
}

// Freezer is the snapshot's figures for a unit's week, from the people the lock read (workhours.Rows, the same
// transaction). Production's is the Work Hours grid's reader (internal/domain/workhours/grid, M17-34): the single
// path's figures the grid draws, never a second computation. Without one Lock is ErrNotAvailable.
type Freezer interface {
	Freeze(ctx context.Context, q *store.Queries, tenantID uuid.UUID, unit tenant.Unit, week workweek.Week, people []workhours.Person) (Snapshot, error)
}

// Service locks and unlocks weeks.
type Service struct {
	data    Database
	trail   Trail
	on      func(tenantID uuid.UUID) bool
	freezer Freezer
	log     *slog.Logger
	// leave is the pre-lock list's leave figures (CountLeave); nil: PreLock is ErrNotAvailable.
	leave LeaveOpen
	// days is the pre-lock list's day figures (CountDays); nil: PreLock is ErrNotAvailable.
	days DayFigures
	// afterKey, when set, runs inside the lock transaction right after the exclusive key -- a test's window. nil in
	// production.
	afterKey func(ctx context.Context)
}

// New builds the service. on is the parity release switch (FD-1; config.ParitySwitch.On); freezer is M17-32's seam (nil
// until then: Lock is ErrNotAvailable, Unlock and State work).
func New(data Database, trail Trail, on func(uuid.UUID) bool, freezer Freezer, log *slog.Logger) (*Service, error) {
	switch {
	case data == nil:
		return nil, errors.New("worklock: nil database")
	case trail == nil:
		return nil, errors.New("worklock: nil audit trail")
	case on == nil:
		return nil, errors.New("worklock: nil release switch")
	}
	if log == nil {
		log = slog.Default()
	}
	return &Service{data: data, trail: trail, on: on, freezer: freezer, log: log}, nil
}

// State is a unit-week's lock state.
type State struct {
	Locked bool
	LockID uuid.UUID // the newest lock event's id when Locked
	At     time.Time // the newest event's moment
	// ActorID is the newest event's panel actor; uuid.Nil for an event from the connected system (00176: such an event
	// names no panel actor).
	ActorID uuid.UUID
	// Late is the late counter (FD-4, ADR 0053 §2.3): Σ max(0, live raw rows(p) − rows_seen(p)) over the snapshot's
	// people, and every raw row in the unit of a person the snapshot does not hold. Zero when not locked.
	Late int
}

// lockDetail is the audit row's detail: ids and a count, never a name.
type lockDetail struct {
	LocationID   string `json:"location_id"`
	DepartmentID string `json:"department_id,omitempty"`
	WeekStart    string `json:"week_start"`
	People       int    `json:"people,omitempty"`
}

func detailOf(unit tenant.Unit, week workweek.Week, people int) lockDetail {
	d := lockDetail{LocationID: unit.LocationID.String(), WeekStart: week.Monday().String(), People: people}
	if unit.DepartmentID != nil {
		d.DepartmentID = unit.DepartmentID.String()
	}
	return d
}

// Lock locks a unit's week with its snapshot (choice 10).
func (s *Service) Lock(ctx context.Context, actor Actor, unit tenant.Unit, week workweek.Week) (State, error) {
	tenantID, err := s.check(actor, unit, week)
	if err != nil {
		return State{}, err
	}
	if s.freezer == nil {
		return State{}, ErrNotAvailable
	}
	var st State
	err = s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		q, err := s.begin(ctx, tx, actor, unit)
		if err != nil {
			return err
		}
		ev, locked, err := newest(ctx, q, tenantID, unit, week)
		if err != nil {
			return err
		}
		if locked {
			st = State{Locked: true, LockID: ev.ID, At: ev.CreatedAt, ActorID: actorOf(ev.ActorID)}
			return ErrAlreadyLocked
		}
		people, err := workhours.Rows(ctx, q, tenantID, unit, week)
		if err != nil {
			return err
		}
		snap, err := s.freezer.Freeze(ctx, q, tenantID, unit, week, people)
		if err != nil {
			return fmt.Errorf("worklock: freeze the week: %w", err)
		}
		writer := actor.AdminUserID()
		got, err := q.InsertWorkWeekLock(ctx, store.InsertWorkWeekLockParams{
			TenantID: tenantID, LocationID: unit.LocationID, DepartmentID: unit.DepartmentID,
			WeekStart: pgDate(week.Monday()), Action: actionLock, ActorID: &writer,
		})
		if err != nil {
			return fmt.Errorf("worklock: write the lock: %w", err)
		}
		for _, p := range snap.People {
			row := store.InsertWorkWeekLockPersonParams{
				TenantID: tenantID, LockID: got.ID, EmployeeID: p.EmployeeID, TotalMinutes: p.TotalMinutes,
				RowsSeen: p.RowsSeen, Home: p.Home,
			}
			if f := p.Figures; f != nil {
				version, applies, planned := f.Version, f.Applies, f.Planned
				row.FiguresVersion, row.OvertimeApplies, row.PlannedMinutes = &version, &applies, &planned
				row.OwedMinutes, row.WorkedMinutes, row.Unbucketed, row.CreditDays = f.Owed, f.Worked, f.Unbucketed, f.CreditDays
			}
			if err := q.InsertWorkWeekLockPerson(ctx, row); err != nil {
				return fmt.Errorf("worklock: write the snapshot: %w", err)
			}
		}
		for _, d := range snap.Days {
			if err := q.InsertWorkWeekLockDay(ctx, store.InsertWorkWeekLockDayParams{
				TenantID: tenantID, LockID: got.ID, EmployeeID: d.EmployeeID, WorkDate: pgDate(d.Day),
				UnitMinutes: d.UnitMinutes, ElsewhereMinutes: d.ElsewhereMinutes,
			}); err != nil {
				return fmt.Errorf("worklock: write the snapshot: %w", err)
			}
		}
		if _, err := s.trail.RecordTx(ctx, tx, audit.Event{
			TenantID: tenantID, ActorID: &writer, Action: ActionLocked, Target: got.ID.String(),
			Detail: detailOf(unit, week, len(snap.People)),
		}); err != nil {
			return fmt.Errorf("worklock: write the trail: %w", err)
		}
		st = State{Locked: true, LockID: got.ID, At: got.CreatedAt, ActorID: writer}
		return nil
	})
	if err != nil {
		return st, err
	}
	s.log.Info("week locked", "lock_id", st.LockID, "location_id", unit.LocationID, "week_start", week.Monday().String())
	return st, nil
}

// Unlock unlocks a unit's week: one step (PAGES §B.6), the same key, an event and its audit row; the snapshot stays.
func (s *Service) Unlock(ctx context.Context, actor Actor, unit tenant.Unit, week workweek.Week) (State, error) {
	tenantID, err := s.check(actor, unit, week)
	if err != nil {
		return State{}, err
	}
	var st State
	err = s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		q, err := s.begin(ctx, tx, actor, unit)
		if err != nil {
			return err
		}
		_, locked, err := newest(ctx, q, tenantID, unit, week)
		if err != nil {
			return err
		}
		if !locked {
			return ErrNotLocked
		}
		writer := actor.AdminUserID()
		got, err := q.InsertWorkWeekLock(ctx, store.InsertWorkWeekLockParams{
			TenantID: tenantID, LocationID: unit.LocationID, DepartmentID: unit.DepartmentID,
			WeekStart: pgDate(week.Monday()), Action: actionUnlock, ActorID: &writer,
		})
		if err != nil {
			return fmt.Errorf("worklock: write the unlock: %w", err)
		}
		if _, err := s.trail.RecordTx(ctx, tx, audit.Event{
			TenantID: tenantID, ActorID: &writer, Action: ActionUnlocked, Target: got.ID.String(),
			Detail: detailOf(unit, week, 0),
		}); err != nil {
			return fmt.Errorf("worklock: write the trail: %w", err)
		}
		st = State{At: got.CreatedAt, ActorID: writer}
		return nil
	})
	if err != nil {
		return State{}, err
	}
	s.log.Info("week unlocked", "location_id", unit.LocationID, "week_start", week.Monday().String())
	return st, nil
}

// check is the boundary and the release switch, before any read.
func (s *Service) check(actor Actor, unit tenant.Unit, week workweek.Week) (uuid.UUID, error) {
	if actor == nil || actor.TenantID() == uuid.Nil || actor.AdminUserID() == uuid.Nil {
		return uuid.Nil, errors.New("worklock: a verified actor is required")
	}
	if unit.LocationID == uuid.Nil || (unit.DepartmentID != nil && *unit.DepartmentID == uuid.Nil) || !week.Monday().Valid() {
		return uuid.Nil, ErrInvalid
	}
	if !s.on(actor.TenantID()) {
		return uuid.Nil, ErrNotAvailable
	}
	return actor.TenantID(), nil
}

// begin is the lock transactions' head: the bound, the one key exclusive, the actor, the role, the unit.
func (s *Service) begin(ctx context.Context, tx pgx.Tx, actor Actor, unit tenant.Unit) (*store.Queries, error) {
	q := store.New(tx)
	tenantID := actor.TenantID()
	if _, err := q.BoundLockTimeout(ctx); err != nil {
		return nil, fmt.Errorf("worklock: bound the wait: %w", err)
	}
	if err := q.LockUnitForLocking(ctx, store.LockUnitForLockingParams{
		TenantID: tenantID, LocationID: unit.LocationID, DepartmentID: unit.DepartmentID,
	}); err != nil {
		// The bounded wait ran out (BoundLockTimeout): somebody holds the unit's key -- Hold's own answer.
		var pg *pgconn.PgError
		if errors.As(err, &pg) && pg.Code == "55P03" {
			return nil, ErrUnitBusy
		}
		return nil, fmt.Errorf("worklock: take the unit's key: %w", err)
	}
	if s.afterKey != nil {
		s.afterKey(ctx)
	}
	if err := actor.Mark(ctx, tx); err != nil {
		return nil, fmt.Errorf("worklock: mark the actor: %w", err)
	}
	who, err := adminauth.ReadActor(ctx, tx, tenantID, actor.AdminUserID())
	if err != nil {
		return nil, fmt.Errorf("worklock: read the writer: %w", adminauth.ScopeUnavailable(err))
	}
	if !permission.Decide(who, permission.ActWeekLock, permission.Target{Locations: []uuid.UUID{unit.LocationID}}).Allow {
		return nil, ErrNotAllowed
	}
	known, err := q.ReadUnitPair(ctx, store.ReadUnitPairParams{TenantID: tenantID, LocationID: unit.LocationID, DepartmentID: unit.DepartmentID})
	if err != nil {
		return nil, fmt.Errorf("worklock: read the unit: %w", err)
	}
	if !known {
		return nil, ErrUnknownUnit
	}
	return q, nil
}

// actorOf is an event's panel actor: uuid.Nil when the event names none (an event from the connected system, 00176).
func actorOf(id *uuid.UUID) uuid.UUID {
	if id == nil {
		return uuid.Nil
	}
	return *id
}

// newest is the unit-week's newest event, and whether it is a lock.
func newest(ctx context.Context, q *store.Queries, tenantID uuid.UUID, unit tenant.Unit, week workweek.Week) (store.ReadUnitWeekEventRow, bool, error) {
	ev, err := q.ReadUnitWeekEvent(ctx, store.ReadUnitWeekEventParams{
		TenantID: tenantID, LocationID: unit.LocationID, DepartmentID: unit.DepartmentID, WeekStart: pgDate(week.Monday()),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return store.ReadUnitWeekEventRow{}, false, nil
	}
	if err != nil {
		return store.ReadUnitWeekEventRow{}, false, fmt.Errorf("worklock: read the week's state: %w", err)
	}
	return ev, ev.Action == actionLock, nil
}

// StateOf is a unit-week's state with its late counter, read in one transaction.
func (s *Service) StateOf(ctx context.Context, tenantID uuid.UUID, unit tenant.Unit, week workweek.Week) (State, error) {
	if tenantID == uuid.Nil || unit.LocationID == uuid.Nil || !week.Monday().Valid() {
		return State{}, ErrInvalid
	}
	var st State
	err := s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := store.New(tx)
		ev, locked, err := newest(ctx, q, tenantID, unit, week)
		if err != nil || ev.ID == uuid.Nil {
			return err
		}
		st = State{Locked: locked, At: ev.CreatedAt, ActorID: actorOf(ev.ActorID)}
		if !locked {
			return nil
		}
		st.LockID = ev.ID
		snap, err := q.ListWeekLockPeople(ctx, store.ListWeekLockPeopleParams{TenantID: tenantID, LockID: ev.ID})
		if err != nil {
			return fmt.Errorf("worklock: read the snapshot: %w", err)
		}
		live, err := workhours.Rows(ctx, q, tenantID, unit, week)
		if err != nil {
			return err
		}
		st.Late = LateCount(snap, live)
		return nil
	})
	return st, err
}

// LateCount is the late counter (choice 5): per person, the live raw rows beyond the snapshot's rows_seen, never below
// zero; a person the snapshot does not hold counts every raw row they have in the unit's week. The rule is
// workhours.Late's, which the Work Hours grid's band reads too (M17-34).
func LateCount(snap []store.ListWeekLockPeopleRow, live []workhours.Person) int {
	return workhours.Late(snap, live)
}
