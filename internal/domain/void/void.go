// Package void voids an attendance record (M17-29; ADR 0052 Ç3 and its "M17-29 uygulama notu"; ADR 0053 §2.4): a second,
// append-only row beside the record (00147's transaction_voids), with a mandatory reason. The record itself stays in
// transactions untouched (CLAUDE.md §4.3); readers subtract the void (FD-10: a voided row is in neither the hours nor
// the raw count). There is no undo: a correction is a new manual record.
//
// THE ORDER (the card's disclosure rule -- a refusal that needs no knowledge of the record comes before one that does):
//
//	the boundary (Parse: the ids, the reason, the batch)          else ErrInvalid (400)
//	the release switch (FD-1)                                     else ErrNotAvailable (404)
//	Actor.Mark, then each record's 'punch-decision:' key, in the ids' byte order
//	the record read and its scope (ActPunchVoid; the punch's venue
//	  and the person's unit that week, PunchTargetAt)              else ErrUnknownRecord (404) -- out of scope is
//	                                                                 exactly a record that does not exist, and one such
//	                                                                 id in a batch drops the whole batch
//	not voidable: a holding peer's row, reject / ignored /
//	  practice, already voided                                     else ErrNotVoidable / ErrAlreadyVoided
//	a pending flag: the decision's own gate (review.Check)         else ErrNeedsDecision -- voiding it is deciding it
//	not the writer's own linked record (an owner passes,
//	  stamped self_decided)                                        else ErrOwnRecord
//	the INSERT and its audit_log row, in one transaction
//
// Voidable asks the same order and stops before the INSERT (M17-35 choice 11): one gate, two answers.
//
// The holding refusal comes after the scope: a peer venue's row out of a branch manager's view is a 404, not a "not
// voidable" that says it exists.
//
// THE WEEK LOCK (M17-31 choices 6, 9): every record's unit key is the transaction's first statement (worklock.Hold,
// through tenant.HeldWrite: before Actor.Mark and the decision keys), and a record in a locked unit-week is refused at
// the week step, between the own-record check and the INSERT -- ErrWeekLocked for one record, "failed: week locked" in a
// batch (the others are written).
//
// 🔴 THE REASON IS NEVER LOGGED (CLAUDE.md §7, the card): it is a manager's free text about a named person. Logs and the
// audit row carry the record's and the void's ids, and the closed class words.
package void

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/domain/review"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/worklock"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
)

// MaxBatch is the most records one void names: leave's batch ceiling (the card). Written out rather than imported:
// this package is off the leave allow-list (M17-20's visibility table, TestLeave00144_EveryLeaveNamingIsOnTheClosedList)
// and names no leave; TestVoid_TheBatchIsLeaves pins the two equal.
const MaxBatch = 100

// MaxReason is the longest reason, in characters (00147's transaction_voids_reason_length; the review note's ceiling).
const MaxReason = 500

// Action is the audit_log action of a void.
const Action = "record.voided"

// ActionRefused is the audit_log action of a void refused because the record is the writer's own (ADR 0037 §10
// criterion 5; review.ActionRefused's precedent): one row per refused record, written after the attempt's
// transaction, in its own. The reason the writer typed is never in it (CLAUDE.md §7).
const ActionRefused = "record.void_refused"

var (
	// ErrInvalid: the request could not be read -- no id, too many, a malformed or repeated id, or a reason that is
	// empty, untrimmed, longer than MaxReason, not valid UTF-8 or carrying NUL. The error never echoes the input.
	ErrInvalid = errors.New("void: the request could not be read")
	// ErrNotAvailable: the parity release switch is off for this business (FD-1); nothing is read or written.
	ErrNotAvailable = errors.New("void: voiding is not available for this business")
	// ErrUnknownRecord: no record of this business has the id, or it is out of the writer's view -- the same answer.
	ErrUnknownRecord = errors.New("void: no such record")
	// ErrAlreadyVoided: the record carries a void already (one per record).
	ErrAlreadyVoided = errors.New("void: the record is already voided")
	// ErrNotVoidable: a holding peer's row (ADR 0052 Ç3), a reject or ignored tap, or a practice row.
	ErrNotVoidable = errors.New("void: this record cannot be voided")
	// ErrOwnRecord: the record's person is linked to the writer's login and the writer is not an owner (ADR 0037 §4).
	ErrOwnRecord = errors.New("void: a manager does not void their own record")
	// ErrNeedsDecision: the record is a pending flag and the writer may not decide it (choice 12): voiding it would be
	// its decision. The error also wraps the decision gate's own refusal (review.ErrFourEyes,
	// review.ErrManualNeedsHeadOffice, ...), so a screen can say what the decision would have said.
	ErrNeedsDecision = errors.New("void: voiding this pending record would decide it, and the decision is not the writer's")
	// ErrNotAWriter: the writer is no active manager login of the business.
	ErrNotAWriter = errors.New("void: the writer is not an active manager login of this business")
	// ErrChanged: a batch's row was refused by the database after the domain had let it through (a race) -- the whole
	// batch is rolled back and nothing is voided (the card's 409).
	ErrChanged = errors.New("void: some records changed while they were being voided; nothing was voided")
	// ErrRefused: the database refused the row with a name this build does not map (503). Its text carries the
	// SQLSTATE and the constraint's name only, never the database's message (a CHECK's detail carries the row).
	ErrRefused = errors.New("void: the database refused the row")
)

// Class is a record's outcome in a void, as a batch reports it (the card's closed words).
type Class string

// The classes of a batch's records.
const (
	ClassVoided        Class = "voided"
	ClassAlreadyVoided Class = "failed: already voided"
	ClassNotVoidable   Class = "failed: not voidable"
	ClassOwnRecord     Class = "failed: own record"
	ClassNeedsDecision Class = "failed: needs a decision"
	ClassWeekLocked    Class = "failed: week locked"
)

// Database is the one method the service needs: a tenant transaction (db.DB.WithTenant).
type Database interface {
	WithTenant(ctx context.Context, tenantID uuid.UUID, fn db.TxFunc) error
}

// Trail appends an audit row inside the write's own transaction (audit.Recorder.RecordTx).
type Trail interface {
	RecordTx(ctx context.Context, tx pgx.Tx, e audit.Event) (uuid.UUID, error)
}

// Actor is the verified panel admin a void is made for: adminauth.Actor in production (only Verify makes one).
type Actor interface {
	TenantID() uuid.UUID
	AdminUserID() uuid.UUID
	Mark(ctx context.Context, tx pgx.Tx) error
}

// Request is a parsed void: one or more records and the reason.
type Request struct {
	IDs    []uuid.UUID
	Reason string
}

// Row is one record's outcome.
type Row struct {
	ID    uuid.UUID
	Class Class
	// VoidID is the void's row id when Class is ClassVoided.
	VoidID uuid.UUID
	// cause is the decision gate's refusal of a ClassNeedsDecision row (single use names it).
	cause error
}

// Parse is the boundary: the ids (one form field, repeated) and the reason. The reason is trimmed here (M17-29 review,
// option (a)): a form's trailing space is no reason to refuse; what is left must still pass checkReason, which the
// domain asks again (Void, VoidMany), so no input reaches 00147's CHECKs, whose error detail would carry the row.
func Parse(ids []string, reason string) (Request, error) {
	if len(ids) == 0 || len(ids) > MaxBatch {
		return Request{}, ErrInvalid
	}
	reason = strings.TrimSpace(reason)
	req := Request{IDs: make([]uuid.UUID, 0, len(ids)), Reason: reason}
	seen := make(map[uuid.UUID]bool, len(ids))
	for _, s := range ids {
		id, err := parseID(s)
		if err != nil || seen[id] {
			return Request{}, ErrInvalid
		}
		seen[id] = true
		req.IDs = append(req.IDs, id)
	}
	if err := checkReason(reason); err != nil {
		return Request{}, err
	}
	return req, nil
}

// parseID is a record id: a canonical UUID, not the nil one.
func parseID(s string) (uuid.UUID, error) {
	if len(s) != 36 {
		return uuid.Nil, ErrInvalid
	}
	id, err := uuid.Parse(s)
	// uuid.Parse also reads upper case: the canonical form is the lower-case one it prints.
	if err != nil || id == uuid.Nil || id.String() != s {
		return uuid.Nil, ErrInvalid
	}
	return id, nil
}

// checkReason is 00147's shape of the reason: valid UTF-8 without NUL, already trimmed, 1-MaxReason characters.
func checkReason(r string) error {
	if r == "" || r != strings.TrimSpace(r) || !utf8.ValidString(r) || strings.ContainsRune(r, 0) {
		return ErrInvalid
	}
	if utf8.RuneCountInString(r) > MaxReason {
		return ErrInvalid
	}
	return nil
}

// Service voids records.
type Service struct {
	data  Database
	trail Trail
	// on is the parity release switch's one question (FD-1; config.ParitySwitch.On in production).
	on  func(tenantID uuid.UUID) bool
	log *slog.Logger
	// beforeInsert, when set, runs inside the transaction after every check and before the first INSERT, the
	// records' decision keys held -- a test's window. nil in production.
	beforeInsert func(ctx context.Context)
}

// New builds the service. on is the release switch: nil is refused (a void service that cannot ask the switch would
// have to guess).
func New(data Database, trail Trail, on func(tenantID uuid.UUID) bool, log *slog.Logger) (*Service, error) {
	switch {
	case data == nil:
		return nil, errors.New("void: nil database")
	case trail == nil:
		return nil, errors.New("void: nil audit trail")
	case on == nil:
		return nil, errors.New("void: nil release switch")
	}
	if log == nil {
		log = slog.Default()
	}
	return &Service{data: data, trail: trail, on: on, log: log}, nil
}

// Void voids one record: a refusal is its error (ErrUnknownRecord, ErrAlreadyVoided, ErrNotVoidable, ErrOwnRecord,
// ErrNeedsDecision, ...), and nothing is written.
func (s *Service) Void(ctx context.Context, actor Actor, id uuid.UUID, reason string) (Row, error) {
	rows, err := s.run(ctx, actor, Request{IDs: []uuid.UUID{id}, Reason: reason}, voidOne)
	if err != nil {
		return Row{}, err
	}
	return rows[0], nil
}

// VoidMany voids a batch: any id unknown or out of view drops the whole batch (ErrUnknownRecord); otherwise each
// record's class, in the request's order, and only the ClassVoided ones are written -- in one transaction (HR-REF's
// partial success). A row the database refuses after the checks rolls the whole batch back (ErrChanged).
func (s *Service) VoidMany(ctx context.Context, actor Actor, req Request) ([]Row, error) {
	return s.run(ctx, actor, req, voidMany)
}

// recordsWeeks is the records' unit-weeks (each one's read-time business day's week, its person's home unit on that
// Monday): the set a void holds. An unknown id or a person-less record holds nothing (the scope step answers it).
func recordsWeeks(ctx context.Context, q *store.Queries, tenantID uuid.UUID, ids []uuid.UUID) ([]tenant.UnitWeek, error) {
	var punches []tenant.Punch
	for _, id := range ids {
		t, err := q.ReadVoidTarget(ctx, store.ReadVoidTargetParams{TenantID: tenantID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("void: read the record's week: %w", err)
		}
		if t.EmployeeID != nil {
			punches = append(punches, tenant.Punch{EmployeeID: *t.EmployeeID, At: t.OccurredAt})
		}
	}
	return tenant.RecordWeeks(ctx, q, tenantID, punches...)
}

// Voidable is the void's gate as a question (M17-35 choice 11, the review.Check precedent of M17-30 choice 7): for
// each id, in the request's order, the class a VoidMany of the same ids by the same actor would give it now --
// ClassVoided is "the void would pass". It is the write's own run, every step in the write's order (the switch, Mark,
// the decision keys, the scope, the classes, the pending flag's decision gate, the own record), stopped before the
// INSERT: nothing is written, no refusal is trailed, nothing is logged, and the transaction is rolled back. So a drawn
// button is one the write accepts, and an undrawn one the write refuses -- there is no second copy of the gate to
// drift. One step is not the write's: the unit keys. The question takes none (worklock.Peek) and reads the committed
// lock state, so a page's GET never waits behind a head-office lock; the write takes them and judges again. The errors are VoidMany's: ErrNotAvailable (the switch), ErrUnknownRecord (an id out of view or unknown drops
// the whole question, as it drops a batch -- ask about the reader's own listed records), ErrInvalid (no id, a repeat,
// more than MaxBatch), ErrNotAWriter. The answer is advisory: the write judges again under the same keys.
func (s *Service) Voidable(ctx context.Context, actor Actor, ids []uuid.UUID) ([]Row, error) {
	return s.run(ctx, actor, Request{IDs: ids}, voidAsk)
}

// errAsked rolls the question's transaction back once every record is judged: it never leaves run.
var errAsked = errors.New("void: asked")

// runMode is what run does once every record is judged.
type runMode uint8

const (
	// voidOne writes one record, and a refused class is the call's error.
	voidOne runMode = iota
	// voidMany writes the batch's passing records.
	voidMany
	// voidAsk writes nothing (Voidable).
	voidAsk
)

// classError is a single void's error for a class.
func classError(r Row) error {
	switch r.Class {
	case ClassAlreadyVoided:
		return ErrAlreadyVoided
	case ClassNotVoidable:
		return ErrNotVoidable
	case ClassOwnRecord:
		return ErrOwnRecord
	case ClassWeekLocked:
		if r.cause != nil {
			return r.cause
		}
		return tenant.ErrWeekLocked
	case ClassNeedsDecision:
		if r.cause != nil {
			return fmt.Errorf("%w: %w", ErrNeedsDecision, r.cause)
		}
		return ErrNeedsDecision
	}
	return nil
}

// detail is the audit row's detail: ids and one flag, never the reason.
type detail struct {
	VoidID string `json:"void_id"`
	// SelfDecided: an owner voided a record of their own linked employee row (ADR 0037 §4); absent otherwise.
	SelfDecided bool `json:"self_decided,omitempty"`
}

func (s *Service) run(ctx context.Context, actor Actor, req Request, mode runMode) ([]Row, error) {
	single := mode == voidOne
	if actor == nil || actor.TenantID() == uuid.Nil || actor.AdminUserID() == uuid.Nil {
		return nil, errors.New("void: a verified actor is required")
	}
	if len(req.IDs) == 0 || len(req.IDs) > MaxBatch || (single && len(req.IDs) != 1) {
		return nil, ErrInvalid
	}
	seen := make(map[uuid.UUID]bool, len(req.IDs))
	for _, id := range req.IDs {
		if id == uuid.Nil || seen[id] {
			return nil, ErrInvalid
		}
		seen[id] = true
	}
	// The question carries no reason: it is asked before one is typed.
	if mode != voidAsk {
		if err := checkReason(req.Reason); err != nil {
			return nil, err
		}
	}
	tenantID, writer := actor.TenantID(), actor.AdminUserID()
	// THE RELEASE SWITCH BEFORE ANY READ (FD-1): off, no void can be born, and nothing says whether the record exists.
	if !s.on(tenantID) {
		return nil, ErrNotAvailable
	}

	var rows []Row
	var refusals []refusalDetail
	// THE QUESTION TAKES NO UNIT KEY (worklock.Peek): it is asked from the modal's GET, which must not wait behind a
	// head-office lock; it reads the committed lock state, and the write judges again under Hold's keys.
	var holder tenant.WeekHolder = worklock.Holder{}
	if mode == voidAsk {
		holder = worklock.Peek{}
	}
	err := tenant.HeldWrite(ctx, s.data, holder, tenantID, tenant.InScope(tenantID, actor.AdminUserID(), func(ctx context.Context, q *store.Queries) ([]tenant.UnitWeek, error) {
		return recordsWeeks(ctx, q, tenantID, req.IDs)
	}), func(ctx context.Context, tx pgx.Tx, locked []tenant.UnitWeek) error {
		rows, refusals = make([]Row, len(req.IDs)), nil
		if err := actor.Mark(ctx, tx); err != nil {
			return fmt.Errorf("mark the actor: %w", err)
		}
		q := store.New(tx)
		// THE DECISION KEYS IN THE IDS' BYTE ORDER (choice 4): two batches that share records take them in one order.
		keys := slices.Clone(req.IDs)
		slices.SortFunc(keys, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
		for _, id := range keys {
			if err := q.LockPunchDecision(ctx, store.LockPunchDecisionParams{TenantID: tenantID, TransactionID: id}); err != nil {
				return fmt.Errorf("lock the record's decision: %w", err)
			}
		}
		who, err := adminauth.ReadActor(ctx, tx, tenantID, writer)
		if err != nil {
			return fmt.Errorf("void: read the writer: %w", adminauth.ScopeUnavailable(err))
		}
		head := permission.HeadOffice(who)

		// Every record read and scoped before any class is judged: one unknown or out-of-view id drops the batch, and
		// the answer is the same whatever the other ids are.
		targets := make([]store.ReadVoidTargetRow, len(req.IDs))
		for i, id := range req.IDs {
			t, err := q.ReadVoidTarget(ctx, store.ReadVoidTargetParams{TenantID: tenantID, ID: id})
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrUnknownRecord
			}
			if err != nil {
				return fmt.Errorf("void: read the record: %w", err)
			}
			if !head {
				// The scope's question is ActPunchVoid's on the record's two venues. PeerVenue is asked separately below
				// (not voidable): a branch manager's scope holds no peer row anyway (its location_id is NULL, uuid.Nil
				// in the target), so out of view it is this 404 -- and in head office's view it is "not voidable".
				target, err := tenant.PunchTargetAt(ctx, q, tenantID, t.EmployeeID, t.LocationID, false, t.BusinessDayStart, t.OccurredAt)
				if err != nil {
					return fmt.Errorf("void: the record's scope: %w", err)
				}
				if !permission.Decide(who, permission.ActPunchVoid, target).Allow {
					return ErrUnknownRecord
				}
			}
			targets[i] = t
		}

		mayDecideManual := permission.Decide(who, permission.ActManualFlagDecide, permission.Target{}).Allow
		selfDecided := make([]bool, len(req.IDs))
		for i, id := range req.IDs {
			t := targets[i]
			rows[i] = Row{ID: id}
			switch {
			case t.PeerVenue, t.Verdict == "reject", t.Verdict == "ignored", t.Practice:
				rows[i].Class = ClassNotVoidable
				continue
			case t.Voided:
				rows[i].Class = ClassAlreadyVoided
				continue
			}
			// A PENDING FLAG'S VOID IS ITS DECISION (choice 12): the review's own gate, the same function.
			if t.Verdict == "flag" && !t.Reviewed {
				err := review.Check(ctx, tx, tenantID, id, writer, mayDecideManual)
				switch {
				case err == nil:
				case errors.Is(err, review.ErrSelfReview):
					rows[i].Class = ClassOwnRecord
					refusals = append(refusals, refusalOf(id, err))
					continue
				case errors.Is(err, review.ErrNotAReviewer):
					return ErrNotAWriter
				case errors.Is(err, review.ErrNotReviewable), errors.Is(err, review.ErrManualNeedsHeadOffice),
					errors.Is(err, review.ErrFourEyes):
					rows[i].Class, rows[i].cause = ClassNeedsDecision, err
					if errors.Is(err, review.ErrFourEyes) {
						refusals = append(refusals, refusalOf(id, err))
					}
					continue
				default:
					return fmt.Errorf("void: the decision's gate: %w", err)
				}
			}
			// THE OWN RECORD (ADR 0037 §4): the person's link and the writer's membership in one read (00133's).
			person := uuid.Nil
			if t.EmployeeID != nil {
				person = *t.EmployeeID
			}
			m, err := q.ReadMembershipOnPerson(ctx, store.ReadMembershipOnPersonParams{
				TenantID: tenantID, EmployeeID: person, AdminUserID: writer,
			})
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotAWriter
			}
			if err != nil {
				return fmt.Errorf("void: read the writer's membership: %w", err)
			}
			if m.Status != "active" {
				return ErrNotAWriter
			}
			owner := m.Role == string(permission.RoleOwner)
			if m.OwnRecord && !owner {
				rows[i].Class = ClassOwnRecord
				refusals = append(refusals, refusalOf(id, review.ErrSelfReview))
				continue
			}
			selfDecided[i] = m.OwnRecord && owner
			// THE WEEK LOCK, LAST BEFORE THE INSERT (choice 9; M17-29 choice 3's lock step).
			if len(locked) > 0 && t.EmployeeID != nil {
				uw, ok, err := tenant.RecordUnitWeek(ctx, q, tenantID, tenant.Punch{EmployeeID: *t.EmployeeID, At: t.OccurredAt})
				if err != nil {
					return fmt.Errorf("void: the record's week: %w", err)
				}
				if at, hit := tenant.LockedIn(locked, uw.Unit, uw.Week); ok && hit {
					rows[i].Class, rows[i].cause = ClassWeekLocked, tenant.Locked(at)
					continue
				}
			}
			rows[i].Class = ClassVoided
		}

		if mode == voidAsk {
			return errAsked
		}
		if single && rows[0].Class != ClassVoided {
			return classError(rows[0])
		}
		if s.beforeInsert != nil {
			s.beforeInsert(ctx)
		}
		for i, r := range rows {
			if r.Class != ClassVoided {
				continue
			}
			got, err := q.InsertTransactionVoid(ctx, store.InsertTransactionVoidParams{
				TenantID: tenantID, TransactionID: r.ID, Reason: req.Reason, VoidedBy: writer,
			})
			if err != nil {
				if week, ok := tenant.WeekBelt(err); ok {
					if !single {
						return ErrChanged
					}
					return week
				}
				refused, named := belt(err)
				if named && !single {
					return ErrChanged
				}
				return refused
			}
			rows[i].VoidID = got.ID
			if _, err := s.trail.RecordTx(ctx, tx, audit.Event{
				TenantID: tenantID,
				ActorID:  &writer,
				Action:   Action,
				Target:   r.ID.String(),
				Detail:   detail{VoidID: got.ID.String(), SelfDecided: selfDecided[i]},
			}); err != nil {
				return fmt.Errorf("void: write the trail: %w", err)
			}
		}
		return nil
	})
	// THE REFUSALS' TRAIL, AFTER THE ATTEMPT AND IN ITS OWN TRANSACTION: a single void's refusal rolls the attempt
	// back, and its trail row must outlive it.
	if mode == voidAsk {
		if err != nil && !errors.Is(err, errAsked) {
			return nil, err
		}
		return rows, nil
	}
	for _, r := range refusals {
		s.trailRefusal(ctx, tenantID, writer, r)
	}
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if r.Class == ClassVoided {
			s.log.Info("record voided", "record_id", r.ID, "void_id", r.VoidID, "voided_by", writer)
		}
	}
	return rows, nil
}

// refusalDetail is a refused void's trail row (review's refusalDetail's shape): the record, the closed reason word --
// review.refused's own words, so one query reads both actions -- the path and the layer. Never the typed reason.
type refusalDetail struct {
	RecordID string `json:"record_id"`
	Reason   string `json:"reason"`
	Path     string `json:"path"`
	Layer    string `json:"layer"`
}

// refusalOf is the trail row of a record refused by err: review.ErrSelfReview (the writer's own record, by the
// review's gate or by the link) is own_record, review.ErrFourEyes (the writer's own manual entry) own_entry.
func refusalOf(id uuid.UUID, err error) refusalDetail {
	reason := "own_record"
	if errors.Is(err, review.ErrFourEyes) {
		reason = "own_entry"
	}
	return refusalDetail{RecordID: id.String(), Reason: reason, Path: "void", Layer: "domain"}
}

// trailRefusal writes one refused void's trail row in its own transaction. A failure is logged, never returned: the
// attempt's answer is the refusal.
func (s *Service) trailRefusal(ctx context.Context, tenantID, writer uuid.UUID, d refusalDetail) {
	err := s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		_, err := s.trail.RecordTx(ctx, tx, audit.Event{
			TenantID: tenantID, ActorID: &writer, Action: ActionRefused, Target: d.RecordID, Detail: d,
		})
		return err
	})
	if err != nil {
		s.log.Error("void: the refused void's trail row could not be written", "err", err, "record_id", d.RecordID,
			"voided_by", writer)
	}
}

// Line is a record's void as its history line reads it (choice 10): who, when, why.
type Line struct {
	TransactionID uuid.UUID
	By            string
	At            time.Time
	Reason        string
}

// Voids reads the voids of records the caller already read in this business (the docket's ids: the page's own scope),
// keyed by record. IT DOES NOT ASK THE SWITCH (M17-29 security review, MED): a void that exists is shown, switch on or
// off -- a business taken off the parity list keeps its voids visible (ADR 0053 §2.6); with no void the answer is
// empty, so a business that never voided reads as before.
func (s *Service) Voids(ctx context.Context, tenantID uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]Line, error) {
	if len(ids) == 0 || tenantID == uuid.Nil {
		return nil, nil
	}
	out := map[uuid.UUID]Line{}
	err := s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		got, err := store.New(tx).ListTransactionVoids(ctx, store.ListTransactionVoidsParams{TenantID: tenantID, TransactionIds: ids})
		if err != nil {
			return err
		}
		for _, g := range got {
			out[g.TransactionID] = Line{TransactionID: g.TransactionID, By: g.VoidedByName, At: g.CreatedAt, Reason: g.Reason}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("void: read the voids: %w", err)
	}
	return out, nil
}

// belt maps 00147's refusals (and the one-per-record key) to the domain's errors by their names (manualRefusal's
// precedent); named reports a refusal it knows -- a batch answers any of them with ErrChanged. An error that is no
// database refusal is passed through; a refusal this build does not name is ErrRefused (503) with the SQLSTATE and the
// name only -- never the message, whose detail would carry the row and its reason.
func belt(err error) (mapped error, named bool) {
	var pg *pgconn.PgError
	if !errors.As(err, &pg) {
		return fmt.Errorf("void: write the void: %w", err), false
	}
	switch {
	case pg.Code == "23505" && pg.ConstraintName == "transaction_voids_one_per_record":
		return ErrAlreadyVoided, true
	case pg.Code == "23503":
		return ErrUnknownRecord, true
	case pg.Code == "23514":
		switch pg.ConstraintName {
		case "void_record_unknown":
			return ErrUnknownRecord, true
		case "void_not_on_a_holding_record", "void_record_not_voidable":
			return ErrNotVoidable, true
		case "void_not_own_record":
			return ErrOwnRecord, true
		case "void_needs_active_writer":
			return ErrNotAWriter, true
		}
	}
	return fmt.Errorf("%w (sqlstate %s, constraint %q)", ErrRefused, pg.Code, pg.ConstraintName), false
}
