// Package leave is leave's one write path (M17-22; docs/plan/m17-ik.md M17-22, ADR 0052 Ç4 and its "M17-20 uygulama
// notu"; migration 00144): marking real leave (Mark), confirming a roster label (Confirm), deciding pending records
// (Decide -- one or a batch) and cancelling (Cancel). The rules are internal/domain/leaverules' (pure); this package
// reads the facts, asks it, and writes -- internal/domain/shifts beside internal/domain/shiftplan is the precedent.
//
// THERE IS NO EDIT: a record and its steps are append-only (00144); a change is a cancellation and a new record.
//
// THE ORDER IS A DISCLOSURE RULE (M17-14's): a refusal that needs no knowledge of the person comes before any that
// does. Mark:
//
//	1 the boundary (ParseMark; the domain checks the command again): a code of the closed six, real dates, at most
//	  366 days;
//	2 the transaction: the actor's mark first (00144's actor belt), the acting account, the range rule (a reader who
//	  is not head office marks one day: a range is 400 before anything of the person is read), then the person's
//	  'leave:' lock (LockLeavePerson);
//	3 the business's type row (the materialiser writes the preset in the same transaction when there is none): a
//	  type that is off is refused before the person is read;
//	4 the person: for a person the actor may not read (ActEmployeeRead over the profile venue) a person that does
//	  not exist, an archived one, one outside the employment window and one whose days are out of view are ONE
//	  dateless 404; a person the actor may read is told archived (409) or the date (409);
//	5 the days' view: every day's Monday home unit against ActLeaveMark (view.go) -- one dateless 403;
//	6 ADR 0037: a linked manager's own row is refused; an owner passes, stamped self_decided;
//	7 a punch on a day (409; the countable set and its named cost: ListLeavePunches);
//	8 an overlapping live record (409; named by type only when it is in the actor's view);
//	9 the gates (leaverules, the Actual side; Q92 (a)'s Punched over the counted periods);
//	10 the record, its birth (BirthStatus, Q90 (b)) and its audit_log row, in one transaction.
//
// Confirm, Cancel and Decide find their record through ONE lookup (view.go): by id under RLS, then the record's view
// (M17-20's one definition); a record that does not exist and one out of view are the same 404.
//
// THE DATABASE HOLDS EVERY RULE AGAIN (00144): one live record a day at commit (TL001), the lifecycle (TL002), the own
// row (leave_not_on_own_row) and Q90 (b)'s three belts. leaveRefusal maps them by CONSTRAINT NAME to this package's
// sentinels, so a race the Go gate lost still reads as a sentence. When the Go gate is right they never fire.
//
// LOCKS: every write takes the person's 'leave:' lock before it reads anything the rule reads, and a batch takes every
// person's lock in uuid byte order before its first record. A plan write (M17-23) takes 'shift-plan:' before 'leave:'.
// M17-31's unit key comes before every key here: Mark, Confirm, Cancel (of a pending or approved record) and Decide
// take it shared as the transaction's first statement (worklock.Hold, through tenant.HeldWrite -- before Actor.Mark),
// and a record in a locked unit-week is refused at its week step, after the record's view and ADR 0037. A plan write
// takes no unit key: a planned label is not a figure a lock freezes (00161's belt passes origin 'shift_plan'). No leave write takes the tap's person lock, tags or the feed counters, and
// the tap path reads no leave table (§4.6: a tap never waits for leave).
//
// PERSONAL DATA (M17-20's log rule, CLAUDE.md §7): an error here is a sentinel that echoes no input; the audit detail
// carries the record's and the person's ids, the transition, the origin and the self stamps -- NEVER the type or a
// rejection's reason (trailDetail; TestTrailDetail_CarriesNoTypeAndNoReason). The panel words a refusal, and may name
// the type only of a record in the reader's view; it never logs the sentence. No code here reads PgError.Detail (the
// failing row, type and reason included): TestLeave_NoCodeReadsAPgErrorsDetail.
package leave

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

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/domain/leaverules"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/worklock"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
)

// Database is the one method the service needs: a tenant transaction (db.DB.WithTenant).
type Database interface {
	WithTenant(ctx context.Context, tenantID uuid.UUID, fn db.TxFunc) error
}

// Trail appends an audit row inside the write's own transaction (audit.Recorder.RecordTx).
type Trail interface {
	RecordTx(ctx context.Context, tx pgx.Tx, e audit.Event) (uuid.UUID, error)
}

// Actor is the verified panel admin a write is made for: adminauth.Actor in production (only Verify makes one). The
// consumer's interface (CLAUDE.md §7).
type Actor interface {
	TenantID() uuid.UUID
	AdminUserID() uuid.UUID
	Mark(ctx context.Context, tx pgx.Tx) error
}

// Service writes and reads leave.
type Service struct {
	data  Database
	trail Trail
	// home resolves a Monday's home venue from a person's unit rows (view.go homeUnit). A test swaps in a twin to
	// show the rule matters; product code never changes it.
	home homeResolver
	// matrix is the permission matrix every view and gate asks: permission.Decide. A test widens it to show a rule
	// that today's matrix makes unreachable still holds (Decide's out-of-view batch); product code never changes it.
	matrix func(permission.Actor, permission.Act, permission.Target) permission.Decision
	// wrap, when set, wraps every statement's connection -- a test's query counter. nil in production.
	wrap func(store.DBTX) store.DBTX
	// beforeWrite, when set, runs inside a Mark's transaction after every check and before the INSERT, the person's
	// leave lock held -- a test's window. nil in production.
	beforeWrite func(ctx context.Context)
	// now, when set, is the clock the HR settings screen reads "today" from (M17-24: the year it opens on); a test's
	// fixed instant. nil in production: time.Now.
	now func() time.Time
}

// clock is the service's "now": the test's instant when set, the wall clock otherwise.
func (s *Service) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

// New wires the service. A nil database or trail is refused.
func New(data Database, trail Trail) (*Service, error) {
	if data == nil {
		return nil, errors.New("leave: nil database")
	}
	if trail == nil {
		return nil, errors.New("leave: nil trail")
	}
	return &Service{data: data, trail: trail, home: homeUnit, matrix: permission.Decide}, nil
}

func (s *Service) queries(tx store.DBTX) *store.Queries {
	if s.wrap != nil {
		return store.New(s.wrap(tx))
	}
	return store.New(tx)
}

// The refusals. Each is a sentinel the panel maps to its status and sentence; none echoes the input. The ones that
// carry a fact (a date, the overlapping record's type, the gate's reason) are typed errors answering errors.Is with
// their sentinel.
var (
	// ErrInvalid: the command is not one -- a malformed id, date or code, a reversed or over-long range, an empty or
	// over-long batch, a repeated id, a rejection without a reason (or with one that is not trimmed, 1-1000). 400.
	ErrInvalid = errors.New("leave: not a valid leave command")
	// ErrTypeOff: the business turned the leave type off. 400.
	ErrTypeOff = errors.New("leave: the leave type is turned off")
	// ErrUnknownPerson: the person is not this business's -- or, for a person the actor may not read, archived,
	// outside the employment window or out of view on a day. One answer, no date. 404.
	ErrUnknownPerson = errors.New("leave: no such person")
	// ErrArchived: a readable person is archived. 409.
	ErrArchived = errors.New("leave: the person is archived")
	// ErrOutsideEmployment: a day is before the hire date or after the termination date (*EmploymentError). 409.
	ErrOutsideEmployment = errors.New("leave: a day is outside the person's employment")
	// ErrDaysOutOfView: a readable person's home unit is out of the actor's scope on one of the days. One dateless
	// answer: the card shows the unit history masked, and this does not pierce the mask. 403.
	ErrDaysOutOfView = errors.New("leave: the days are out of the actor's view")
	// ErrOwnRow: a linked manager's real leave on their own employee row (ADR 0037; 00144's leave_not_on_own_row). 403.
	ErrOwnRow = errors.New("leave: a manager's own leave")
	// ErrPunchesOnDay: a day has a punch (ok, a pending or approved flag, a manual row; not practice). 409.
	ErrPunchesOnDay = errors.New("leave: a day has punches")
	// ErrOverlap: the days overlap a live record of the person (*OverlapError when the actor may see its type). 409.
	ErrOverlap = errors.New("leave: the days overlap live leave")
	// ErrGate: a leaverules gate refuses the code (*GateError). 400.
	ErrGate = errors.New("leave: the leave rules refuse the code")
	// ErrGateWithheld: the sick or maternity limit or unpaid's lock refuses the code for a reader who is not head office
	// (M17-22 rounds 2 and 3, security): the refusal names no type, count, date or remaining allowance -- the reason
	// would tell a branch about sick or maternity days the person took elsewhere -- and it is the same for every
	// branch reader whatever the person's records are. 400.
	ErrGateWithheld = errors.New("leave: the leave rules refuse the code here")
	// ErrUnknownRecord: no such record -- or one out of the actor's view. One answer. 404.
	ErrUnknownRecord = errors.New("leave: no such leave record")
	// ErrNotPlanned: Confirm's record is no longer a planned label (confirmed or removed). 409.
	ErrNotPlanned = errors.New("leave: the record is not a planned label")
	// ErrNotLive: Cancel's record is already rejected or cancelled. 409.
	ErrNotLive = errors.New("leave: the record is no longer live")
	// ErrNotPending: a decided record is not pending (a batch's not_pending class).
	ErrNotPending = errors.New("leave: the record is not pending")
	// ErrHeadOfficeOnly: a pending record is decided by an owner or head office (ActLeaveDecide; 00144's
	// leave_decision_needs_head_office). 403.
	ErrHeadOfficeOnly = errors.New("leave: only head office decides pending leave")
	// ErrInactiveDecider: the decider is no active membership of this business (00144's
	// leave_decision_needs_active_decider). 403.
	ErrInactiveDecider = errors.New("leave: the decider is not an active manager login")
	// ErrNeedsHeadOffice: the database refused an approved crediting leave written by a branch manager (00144's
	// leave_approval_needs_head_office) -- the Go gate writes it pending, so this is a lost race. 403.
	ErrNeedsHeadOffice = errors.New("leave: a crediting leave is approved by head office")
	// ErrWrittenByYou: the decider put the record to pending (four eyes; 00144's leave_decision_four_eyes). 403.
	ErrWrittenByYou = errors.New("leave: the writer of a pending record does not decide it")
)

// EmploymentError names the first day outside the person's employment window.
type EmploymentError struct{ Date workweek.Date }

func (e *EmploymentError) Error() string { return "leave: a day is outside the person's employment" }

// Is makes errors.Is(err, ErrOutsideEmployment) true.
func (e *EmploymentError) Is(target error) bool { return target == ErrOutsideEmployment }

// OverlapError names the overlapping record's type: built only when the record is in the actor's view (second round
// D2). Its message does not carry the type.
type OverlapError struct{ Code leaverules.Code }

func (e *OverlapError) Error() string { return "leave: the days overlap live leave" }

// Is makes errors.Is(err, ErrOverlap) true.
func (e *OverlapError) Is(target error) bool { return target == ErrOverlap }

// GateError carries the gate's reason (a key, never a sentence).
type GateError struct{ Reason leaverules.Reason }

func (e *GateError) Error() string { return "leave: the leave rules refuse the code" }

// Is makes errors.Is(err, ErrGate) true.
func (e *GateError) Is(target error) bool { return target == ErrGate }

// The audit actions (M17-22 choice 11; ActionRequested is M17-56's, request.go).
const (
	ActionMarked    = "leave.marked"
	ActionConfirmed = "leave.confirmed"
	ActionApproved  = "leave.approved"
	ActionRejected  = "leave.rejected"
	ActionCancelled = "leave.cancelled"
)

// The origins and steps as 00144 spells them.
const (
	originWorkHours = "work_hours"
	originShiftPlan = "shift_plan"
	stepSubmitted   = "submitted"
	stepApproved    = "approved"
	stepRejected    = "rejected"
	stepCancelled   = "cancelled"
)

// statusArchived is an archived person's status (M17-07).
const statusArchived = "deactivated"

// trailDetail is the audit row's detail: ids, a closed transition word, the origin and the self stamps. NO TYPE AND
// NO REASON (M17-20's log rule: audit_log is open to the ops roles; the leave type there would undo the two tables'
// revocation). TestTrailDetail_CarriesNoTypeAndNoReason holds the field set.
type trailDetail struct {
	RecordID             string `json:"record_id"`
	EmployeeID           string `json:"employee_id"`
	Transition           string `json:"transition"`
	Origin               string `json:"origin"`
	SelfDecided          bool   `json:"self_decided,omitempty"`
	SelfReviewedOwnEntry bool   `json:"self_reviewed_own_entry,omitempty"`
}

func (s *Service) record(ctx context.Context, tx pgx.Tx, tenantID, actorID uuid.UUID, action string, d trailDetail) error {
	return s.recordFor(ctx, tx, tenantID, &actorID, action, d)
}

// recordFor is record with the actor optional: nil is an employee's own request (M17-56) -- the person is no admin, and
// the row's actor column names admins alone.
func (s *Service) recordFor(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, actorID *uuid.UUID, action string, d trailDetail) error {
	if _, err := s.trail.RecordTx(ctx, tx, audit.Event{
		TenantID: tenantID, ActorID: actorID, Action: action, Target: d.RecordID, Detail: d,
	}); err != nil {
		return fmt.Errorf("leave: write the trail: %w", err)
	}
	return nil
}

// MaxDays is the longest record (00144's leave_records_range_within_a_year).
const MaxDays = 366

// MarkCmd is one Mark: a person, a code and an inclusive range of days. A range is taken from head office alone: Mark
// refuses a range from any other reader with ErrInvalid before anything of the person is read (M17-22 round 3), and the
// panel refuses one at its boundary too -- a branch marking a shrinking range would read the limits' counts.
type MarkCmd struct {
	EmployeeID    uuid.UUID
	Code          leaverules.Code
	From, Through workweek.Date
}

func (c MarkCmd) days() []workweek.Date {
	out := make([]workweek.Date, 0, workweek.Range{From: c.From, Through: c.Through}.Days())
	for d := c.From; !d.After(c.Through); d = d.AddDays(1) {
		out = append(out, d)
	}
	return out
}

// check is step 1 again, inside the domain.
func (c MarkCmd) check() error {
	if c.EmployeeID == uuid.Nil || !c.Code.Valid() || !c.From.Valid() || !c.Through.Valid() || c.Through.Before(c.From) {
		return ErrInvalid
	}
	if (workweek.Range{From: c.From, Through: c.Through}).Days() > MaxDays {
		return ErrInvalid
	}
	return nil
}

// ParseMark is the boundary: a uuid, a code of the closed six and ISO days (an empty through is the from day). The
// error never echoes the input.
func ParseMark(employee, code, from, through string) (MarkCmd, error) {
	var c MarkCmd
	var err error
	if c.EmployeeID, err = uuid.Parse(strings.TrimSpace(employee)); err != nil {
		return MarkCmd{}, ErrInvalid
	}
	c.Code = leaverules.Code(strings.TrimSpace(code))
	if c.From, err = workweek.ParseDate(strings.TrimSpace(from)); err != nil {
		return MarkCmd{}, ErrInvalid
	}
	c.Through = c.From
	if t := strings.TrimSpace(through); t != "" {
		if c.Through, err = workweek.ParseDate(t); err != nil {
			return MarkCmd{}, ErrInvalid
		}
	}
	if err := c.check(); err != nil {
		return MarkCmd{}, err
	}
	return c, nil
}

// ParseID is a record id at the boundary.
func ParseID(s string) (uuid.UUID, error) {
	id, err := uuid.Parse(strings.TrimSpace(s))
	if err != nil || id == uuid.Nil {
		return uuid.Nil, ErrInvalid
	}
	return id, nil
}

// Marked is what one Mark wrote.
type Marked struct {
	RecordID uuid.UUID
	Status   leaverules.Status
}

// Mark writes real leave (a Work Hours record) for actor: the package comment's order, one transaction.
func (s *Service) Mark(ctx context.Context, actor Actor, cmd MarkCmd) (Marked, error) {
	tenantID, actorID, err := actorIDs(actor)
	if err != nil {
		return Marked{}, err
	}
	if err := cmd.check(); err != nil {
		return Marked{}, err
	}
	var out Marked
	err = tenant.HeldWrite(ctx, s.data, worklock.Holder{}, tenantID, tenant.InScope(tenantID, actorID, func(ctx context.Context, q *store.Queries) ([]tenant.UnitWeek, error) {
		return tenant.RangeWeeks(ctx, q, tenantID, cmd.EmployeeID, cmd.From, cmd.Through)
	}), func(ctx context.Context, tx pgx.Tx, locked []tenant.UnitWeek) error {
		out = Marked{}
		// 2. The actor's mark is the first statement after the unit keys; then the person's leave lock.
		if err := actor.Mark(ctx, tx); err != nil {
			return fmt.Errorf("leave: mark the actor: %w", err)
		}
		// The acting account, then -- before anything of the person is read -- the range rule: a reader who is not head
		// office marks one day (M17-22 round 3). A branch marking a shrinking range would read the limits' counts; the
		// panel refuses a range at its door, and this holds it for every later branch-facing caller.
		who, err := adminauth.ReadActor(ctx, tx, tenantID, actorID)
		if err != nil {
			return fmt.Errorf("leave: read the acting account: %w", adminauth.ScopeUnavailable(err))
		}
		if cmd.Through != cmd.From && !permission.HeadOffice(who) {
			return ErrInvalid
		}
		q := s.queries(tx)
		p, onRoster, err := lockPerson(ctx, q, tenantID, cmd.EmployeeID)
		if err != nil {
			return err
		}

		// 3. The type: the business's row (the preset written now when there is none). Nothing of the person.
		cfg, err := configTx(ctx, q, tenantID, true)
		if err != nil {
			return err
		}
		typ := cfg.Types.Config(cmd.Code)
		if !typ.Active {
			return ErrTypeOff
		}

		// 4. The person. Only an actor who may read them is told why.
		if !onRoster {
			return ErrUnknownPerson
		}
		mayRead := s.matrix(who, permission.ActEmployeeRead, permission.Target{Locations: p.home()}).Allow
		if p.status == statusArchived {
			if !mayRead {
				return ErrUnknownPerson
			}
			return ErrArchived
		}
		days := cmd.days()
		if d, outside := p.outside(days); outside {
			if !mayRead {
				return ErrUnknownPerson
			}
			return &EmploymentError{Date: d}
		}

		// 5. The days' view: every day's Monday home unit (view.go), one read of the person's rows.
		units, err := personUnits(ctx, q, tenantID, cmd.EmployeeID)
		if err != nil {
			return err
		}
		if !s.inView(who, permission.ActLeaveMark, units, cmd.From, cmd.Through) {
			if !mayRead {
				return ErrUnknownPerson
			}
			return ErrDaysOutOfView
		}

		// 6. ADR 0037.
		_, selfDecided, err := ownRow(who, p, actorID)
		if err != nil {
			return err
		}
		// 6b. The week lock (M17-31 choice 9): after the days' view, so a locked week out of view is the 404 above.
		if len(locked) > 0 {
			return tenant.Locked(locked[0])
		}

		// 7-9. The punches, the overlap, the gates.
		facts, err := s.readFacts(ctx, q, tenantID, cmd.EmployeeID, days, needAll)
		if err != nil {
			return err
		}
		if facts.blocked(days) {
			return ErrPunchesOnDay
		}
		if err := s.overlap(who, facts.records, uuid.Nil, cmd.From, cmd.Through, units); err != nil {
			return err
		}
		if r := gate(leaverules.Actual, cmd.Code, days, p.staffing, facts, cfg).reason; r != leaverules.NoReason {
			return RefusalFor(who, r)
		}

		if s.beforeWrite != nil {
			s.beforeWrite(ctx)
		}

		// 10. The write.
		born := BirthStatus(who, typ, OpMark)
		id, err := q.InsertLeaveRecord(ctx, store.InsertLeaveRecordParams{
			TenantID: tenantID, EmployeeID: cmd.EmployeeID, TypeCode: string(cmd.Code), StartDay: pgDay(cmd.From),
			EndDay: pgDay(cmd.Through), BornStatus: statusWord(born), CreatedBy: actorID,
		})
		if err != nil {
			return fmt.Errorf("leave: write the record: %w", leaveRefusal(err))
		}
		out = Marked{RecordID: id, Status: born}
		return s.record(ctx, tx, tenantID, actorID, ActionMarked, trailDetail{
			RecordID: id.String(), EmployeeID: cmd.EmployeeID.String(), Transition: "born_" + statusWord(born),
			Origin: originWorkHours, SelfDecided: selfDecided,
		})
	})
	if err != nil {
		return Marked{}, refusal(err)
	}
	return out, nil
}

// Confirm turns a planned label into real leave: an approved or a submitted step (BirthStatus), the record the same
// (Ç4). Its order (third eye O3): the boundary, the mark, the lookup, the lock and the record read again, the type,
// the person, ADR 0037, the punches, the overlap (the record itself left out), the gates, the write.
func (s *Service) Confirm(ctx context.Context, actor Actor, recordID uuid.UUID) (leaverules.Status, error) {
	tenantID, actorID, err := actorIDs(actor)
	if err != nil {
		return 0, err
	}
	if recordID == uuid.Nil {
		return 0, ErrInvalid
	}
	var out leaverules.Status
	err = tenant.HeldWrite(ctx, s.data, worklock.Holder{}, tenantID, tenant.InScope(tenantID, actorID, func(ctx context.Context, q *store.Queries) ([]tenant.UnitWeek, error) {
		return recordWeeks(ctx, q, tenantID, recordID, false)
	}), func(ctx context.Context, tx pgx.Tx, locked []tenant.UnitWeek) error {
		if err := actor.Mark(ctx, tx); err != nil {
			return fmt.Errorf("leave: mark the actor: %w", err)
		}
		q := s.queries(tx)
		who, err := adminauth.ReadActor(ctx, tx, tenantID, actorID)
		if err != nil {
			return fmt.Errorf("leave: read the acting account: %w", adminauth.ScopeUnavailable(err))
		}
		// 3. The lookup: a record that does not exist and one out of view are one 404.
		f, err := s.lookup(ctx, q, tenantID, who, permission.ActLeaveMark, recordID)
		if err != nil {
			return err
		}
		// 4. The person's lock, then the record again under it: still a live planned label.
		p, onRoster, err := lockPerson(ctx, q, tenantID, f.rec.EmployeeID)
		if err != nil {
			return err
		}
		if !onRoster {
			return ErrUnknownRecord
		}
		rec, err := getRecord(ctx, q, tenantID, recordID)
		if err != nil {
			return err
		}
		if stateOf(rec) != statePlanned {
			return ErrNotPlanned
		}
		code := leaverules.Code(rec.TypeCode)
		// 5. The type is the record's.
		cfg, err := configTx(ctx, q, tenantID, true)
		if err != nil {
			return err
		}
		typ := cfg.Types.Config(code)
		if !typ.Active {
			return ErrTypeOff
		}
		// 6. The person: the record is in view, so the reader knows them -- told archived, and the date.
		from, through := dateOf(rec.StartDate), dateOf(rec.EndDate)
		days := workweekDays(from, through)
		if p.status == statusArchived {
			return ErrArchived
		}
		if d, outside := p.outside(days); outside {
			return &EmploymentError{Date: d}
		}
		// 7. ADR 0037.
		_, selfDecided, err := ownRow(who, p, actorID)
		if err != nil {
			return err
		}
		// 7b. The week lock (M17-31 choice 9), after the lookup's view.
		if len(locked) > 0 {
			return tenant.Locked(locked[0])
		}
		// 8-10. The punches, the overlap without the record itself, the gates (Actual: the planned day is new there).
		facts, err := s.readFacts(ctx, q, tenantID, rec.EmployeeID, days, needAll)
		if err != nil {
			return err
		}
		if facts.blocked(days) {
			return ErrPunchesOnDay
		}
		facts.records = without(facts.records, recordID)
		if err := s.overlap(who, facts.records, recordID, from, through, f.units); err != nil {
			return err
		}
		if r := gate(leaverules.Actual, code, days, p.staffing, facts, cfg).reason; r != leaverules.NoReason {
			return RefusalFor(who, r)
		}
		// 11. The step.
		out = BirthStatus(who, typ, OpConfirm)
		step := stepApproved
		if out == leaverules.Pending {
			step = stepSubmitted
		}
		if err := q.InsertLeaveStep(ctx, store.InsertLeaveStepParams{TenantID: tenantID, RecordID: recordID, Step: step, CreatedBy: actorID}); err != nil {
			if r := leaveRefusal(err); errors.Is(r, ErrNotPending) {
				return ErrNotPlanned
			} else if r != err {
				return r
			}
			return fmt.Errorf("leave: write the step: %w", err)
		}
		return s.record(ctx, tx, tenantID, actorID, ActionConfirmed, trailDetail{
			RecordID: recordID.String(), EmployeeID: rec.EmployeeID.String(), Transition: step, Origin: rec.Origin,
			SelfDecided: selfDecided,
		})
	})
	if err != nil {
		return 0, refusal(err)
	}
	return out, nil
}

// Cancel ends a planned, pending or approved record (the reference's "Remove"): the boundary, the mark, the lookup
// (ActLeaveMark; out of view 404), the lock and the record again (still live), ADR 0037 -- and nothing else: no punch,
// overlap, gate or employment check (a departed person's approved leave can be cancelled). A planned label's
// cancellation from the plan side is M17-23's, with the same step and a plan entry.
func (s *Service) Cancel(ctx context.Context, actor Actor, recordID uuid.UUID) error {
	tenantID, actorID, err := actorIDs(actor)
	if err != nil {
		return err
	}
	if recordID == uuid.Nil {
		return ErrInvalid
	}
	err = tenant.HeldWrite(ctx, s.data, worklock.Holder{}, tenantID, tenant.InScope(tenantID, actorID, func(ctx context.Context, q *store.Queries) ([]tenant.UnitWeek, error) {
		return recordWeeks(ctx, q, tenantID, recordID, true)
	}), func(ctx context.Context, tx pgx.Tx, locked []tenant.UnitWeek) error {
		if err := actor.Mark(ctx, tx); err != nil {
			return fmt.Errorf("leave: mark the actor: %w", err)
		}
		q := s.queries(tx)
		who, err := adminauth.ReadActor(ctx, tx, tenantID, actorID)
		if err != nil {
			return fmt.Errorf("leave: read the acting account: %w", adminauth.ScopeUnavailable(err))
		}
		f, err := s.lookup(ctx, q, tenantID, who, permission.ActLeaveMark, recordID)
		if err != nil {
			return err
		}
		p, onRoster, err := lockPerson(ctx, q, tenantID, f.rec.EmployeeID)
		if err != nil {
			return err
		}
		if !onRoster {
			return ErrUnknownRecord
		}
		rec, err := getRecord(ctx, q, tenantID, recordID)
		if err != nil {
			return err
		}
		state := stateOf(rec)
		if state != statePlanned && state != statePending && state != stateApproved {
			return ErrNotLive
		}
		// ADR 0037: a linked manager cancels no REAL leave of their own; their own planned label passes (00144).
		owner := who.Role == permission.RoleOwner
		own := p.link != nil && *p.link == actorID
		if own && !owner && state != statePlanned {
			return ErrOwnRow
		}
		// The week lock (M17-31 choice 9) stops the end of REAL leave only: a planned label's cancellation is no figure
		// a lock froze (00161's belt passes it), so it holds nothing.
		if len(locked) > 0 && state != statePlanned {
			return tenant.Locked(locked[0])
		}
		if err := q.InsertLeaveStep(ctx, store.InsertLeaveStepParams{TenantID: tenantID, RecordID: recordID, Step: stepCancelled, CreatedBy: actorID}); err != nil {
			if r := leaveRefusal(err); errors.Is(r, ErrNotPending) {
				return ErrNotLive
			} else if r != err {
				return r
			}
			return fmt.Errorf("leave: write the step: %w", err)
		}
		return s.record(ctx, tx, tenantID, actorID, ActionCancelled, trailDetail{
			RecordID: recordID.String(), EmployeeID: rec.EmployeeID.String(), Transition: stepCancelled, Origin: rec.Origin,
			SelfDecided: own && owner,
		})
	})
	if err != nil {
		return refusal(err)
	}
	return nil
}

func actorIDs(actor Actor) (tenantID, actorID uuid.UUID, err error) {
	if actor == nil {
		return uuid.Nil, uuid.Nil, adminauth.ErrNoActor
	}
	tenantID, actorID = actor.TenantID(), actor.AdminUserID()
	if tenantID == uuid.Nil || actorID == uuid.Nil {
		return uuid.Nil, uuid.Nil, adminauth.ErrNoActor
	}
	return tenantID, actorID, nil
}

// person is what a write checks about the person, from LockLeavePerson.
type person struct {
	status     string
	profile    *uuid.UUID
	employment workweek.Employment
	staffing   leaverules.Staffing
	link       *uuid.UUID
}

// home is the profile venue as a matrix target's locations (none: no branch's).
func (p person) home() []uuid.UUID {
	if p.profile == nil {
		return nil
	}
	return []uuid.UUID{*p.profile}
}

// outside is the first day before the hire date or after the termination date.
func (p person) outside(days []workweek.Date) (workweek.Date, bool) {
	e := p.employment
	for _, d := range days {
		if (!e.Hire.Zero() && d.Before(e.Hire)) || (!e.Termination.Zero() && d.After(e.Termination)) {
			return d, true
		}
	}
	return workweek.Date{}, false
}

// lockPerson takes the person's leave lock and reads the facts (one statement). No row: not on this business's roster,
// and no lock.
func lockPerson(ctx context.Context, q *store.Queries, tenantID, employeeID uuid.UUID) (person, bool, error) {
	row, err := q.LockLeavePerson(ctx, store.LockLeavePersonParams{TenantID: tenantID, EmployeeID: employeeID})
	if errors.Is(err, pgx.ErrNoRows) {
		return person{}, false, nil
	}
	if err != nil {
		return person{}, false, fmt.Errorf("leave: lock the person's leave: %w", err)
	}
	p := person{
		status: row.Status, profile: row.LocationID, link: row.AdminUserID,
		employment: workweek.Employment{Hire: dateOf(row.HireDate), Termination: dateOf(row.TerminationDate)},
	}
	if row.EmploymentType != nil {
		p.staffing = leaverules.StaffingOf(*row.EmploymentType)
	}
	return p, true, nil
}

// ownRow is ADR 0037 over a write: a linked non-owner is refused; an owner's own row is stamped self_decided.
func ownRow(who permission.Actor, p person, actorID uuid.UUID) (own, selfDecided bool, err error) {
	own = p.link != nil && *p.link == actorID
	if !own {
		return false, false, nil
	}
	if who.Role != permission.RoleOwner {
		return true, false, ErrOwnRow
	}
	return true, true, nil
}

// The record's current state, derived from its birth and its steps (M17-20 choice 1): never born_status alone.
const (
	statePlanned   = "planned"
	statePending   = "pending"
	stateApproved  = "approved"
	stateRejected  = "rejected"
	stateCancelled = "cancelled"
)

func stateOf(r store.GetLeaveRecordRow) string {
	return stateFrom(r.BornStatus, r.Submitted, r.Approved, r.Rejected, r.Cancelled)
}

func stateFrom(born string, submitted, approved, rejected, cancelled bool) string {
	switch {
	case rejected:
		return stateRejected
	case cancelled:
		return stateCancelled
	case approved:
		return stateApproved
	case submitted:
		return statePending
	}
	return born
}

func statusOf(state string) leaverules.Status {
	switch state {
	case statePlanned:
		return leaverules.Planned
	case statePending:
		return leaverules.Pending
	case stateApproved:
		return leaverules.Approved
	}
	return 0
}

func statusWord(s leaverules.Status) string {
	switch s {
	case leaverules.Planned:
		return statePlanned
	case leaverules.Pending:
		return statePending
	case leaverules.Approved:
		return stateApproved
	}
	return ""
}

// recordWeeks is a record's unit-weeks (every day's week, the person's home unit on its Monday): the set a step of it
// holds. realOnly holds nothing for a planned label (Cancel). An unknown record holds nothing (the lookup answers it).
func recordWeeks(ctx context.Context, q *store.Queries, tenantID, recordID uuid.UUID, realOnly bool) ([]tenant.UnitWeek, error) {
	rec, err := q.GetLeaveRecord(ctx, store.GetLeaveRecordParams{TenantID: tenantID, ID: recordID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("leave: read the record's weeks: %w", err)
	}
	if realOnly && stateOf(rec) == statePlanned {
		return nil, nil
	}
	return tenant.RangeWeeks(ctx, q, tenantID, rec.EmployeeID, dateOf(rec.StartDate), dateOf(rec.EndDate))
}

func getRecord(ctx context.Context, q *store.Queries, tenantID, id uuid.UUID) (store.GetLeaveRecordRow, error) {
	rec, err := q.GetLeaveRecord(ctx, store.GetLeaveRecordParams{TenantID: tenantID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return store.GetLeaveRecordRow{}, ErrUnknownRecord
	}
	if err != nil {
		return store.GetLeaveRecordRow{}, fmt.Errorf("leave: read the record: %w", err)
	}
	return rec, nil
}

// The 00144 refusals as the database spells them: SQLSTATEs and constraint names, never the message (the migration
// owns it) and never PgError.Detail (it carries the failing row, the type and a reason included).
const (
	sqlstateOneLive   = "TL001"
	sqlstateLifecycle = "TL002"
	sqlstateUnique    = "23505"
)

// leaveRefusal maps 00144's belts BY CONSTRAINT NAME (and the two SQLSTATEs) to this package's sentinels -- the
// manual record's manualRefusal is the precedent. Anything else passes through unchanged.
func leaveRefusal(err error) error {
	var pg *pgconn.PgError
	if !errors.As(err, &pg) {
		return err
	}
	switch {
	case pg.Code == sqlstateOneLive || pg.ConstraintName == "leave_one_live_record_a_day":
		return ErrOverlap
	case pg.Code == sqlstateLifecycle || pg.ConstraintName == "leave_steps_follow_the_lifecycle",
		pg.Code == sqlstateUnique && pg.ConstraintName == "leave_steps_one_per_record_key":
		return ErrNotPending
	}
	switch pg.ConstraintName {
	case "leave_not_on_own_row":
		return ErrOwnRow
	case "leave_approval_needs_head_office":
		return ErrNeedsHeadOffice
	case "leave_decision_needs_head_office":
		return ErrHeadOfficeOnly
	case "leave_decision_needs_active_decider":
		return ErrInactiveDecider
	case "leave_decision_four_eyes":
		return ErrWrittenByYou
	}
	return err
}

// refusal is a transaction's error as the caller sees it: a sentinel of this package (or adminauth's) kept as it is,
// a belt's refusal at the commit (TL001, WithTenant wraps the commit's error) mapped, anything else wrapped.
func refusal(err error) error {
	if week, ok := tenant.WeekBelt(err); ok {
		return week
	}
	if mapped := leaveRefusal(err); mapped != err {
		return mapped
	}
	for _, known := range []error{ErrInvalid, ErrTypeOff, ErrUnknownPerson, ErrArchived, ErrOutsideEmployment,
		ErrDaysOutOfView, ErrOwnRow, ErrPunchesOnDay, ErrOverlap, ErrGate, ErrGateWithheld, ErrUnknownRecord, ErrNotPlanned, ErrNotLive,
		ErrNotPending, ErrHeadOfficeOnly, ErrInactiveDecider, ErrNeedsHeadOffice, ErrWrittenByYou,
		adminauth.ErrNoActor, adminauth.ErrScopeUnavailable, tenant.ErrWeekLocked, tenant.ErrUnitChanged, tenant.ErrUnitBusy} {
		if errors.Is(err, known) {
			return err
		}
	}
	return fmt.Errorf("leave: %w", err)
}

func pgDay(d workweek.Date) pgtype.Date {
	return pgtype.Date{Time: time.Date(d.Year, d.Month, d.Day, 0, 0, 0, 0, time.UTC), Valid: true}
}

// dateOf is a date column's day; the zero Date for NULL.
func dateOf(d pgtype.Date) workweek.Date {
	if !d.Valid {
		return workweek.Date{}
	}
	return workweek.DateIn(d.Time, time.UTC)
}

func workweekDays(from, through workweek.Date) []workweek.Date {
	return MarkCmd{From: from, Through: through}.days()
}
