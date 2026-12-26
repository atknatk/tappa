package leave

// decide.go -- APPROVING AND REJECTING PENDING LEAVE (M17-22 choice 4; HR-REF §3.2.5): one record or a batch of up to
// 100, by an owner or head office (ActLeaveDecide).
//
//  1. the boundary (ParseDecide): 1-100 ids, none repeated; a rejection's reason trimmed, 1-1000 characters; an
//     approval carries none;
//  2. the actor's mark; the matrix: ActLeaveDecide, else 403;
//  3. EVERY id through the one lookup (view.go, ActLeaveDecide): one id that does not exist -- another business's
//     included, RLS hides it -- or is out of view drops the WHOLE batch with the same 404, so a batch is no oracle of
//     an id's existence or its branch;
//  4. every person's 'leave:' lock in uuid byte order (never id order: two batches cannot deadlock);
//  5. each record in its own savepoint: partial success is allowed. The closed failure classes: not_pending,
//     own_row (ADR 0037), written_by_you (four eyes), limit (an approval the gates now refuse: the counters are read
//     again, under the lock) and employment (an approval of a day outside the person's employment);
//  6. each success's step and audit row.
//
// FOUR EYES (Q90 (b)'s part; M17-50 and Q83's rule): the actor who put the record to pending -- the birth's writer
// when it was born pending, else the submitted step's -- does not decide it. An owner with no other eligible approver
// (another owner who can sign in, or another active 'all' manager not linked to the person) decides it stamped
// self_reviewed_own_entry. 00144's leave_decision_four_eyes reads the same set again after the owners' lock.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/domain/leaverules"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/worklock"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
)

// MaxBatch is the most records one decision names.
const MaxBatch = 100

// MaxReason is the longest rejection reason (00144's leave_steps_reason_shape).
const MaxReason = 1000

// DecideCmd is one decision over one or more pending records.
type DecideCmd struct {
	IDs     []uuid.UUID
	Approve bool
	// Reason is a rejection's, trimmed; empty for an approval.
	Reason string
}

func (c DecideCmd) check() error {
	if len(c.IDs) == 0 || len(c.IDs) > MaxBatch {
		return ErrInvalid
	}
	seen := make(map[uuid.UUID]bool, len(c.IDs))
	for _, id := range c.IDs {
		if id == uuid.Nil || seen[id] {
			return ErrInvalid
		}
		seen[id] = true
	}
	if c.Approve {
		if c.Reason != "" {
			return ErrInvalid
		}
		return nil
	}
	return checkReason(c.Reason)
}

// checkReason is 00144's shape of a rejection's reason, at the boundary, so no input reaches the CHECK (whose
// PgError.Detail would carry the failing row): valid UTF-8 without NUL, already trimmed, 1-1000 characters.
func checkReason(r string) error {
	if r == "" || r != strings.TrimSpace(r) || !utf8.ValidString(r) || strings.ContainsRune(r, 0) {
		return ErrInvalid
	}
	if utf8.RuneCountInString(r) > MaxReason {
		return ErrInvalid
	}
	return nil
}

// ParseDecide is the boundary: the ids, the decision ("approve" or "reject") and a rejection's reason (trimmed here).
// The error never echoes the input.
func ParseDecide(ids []string, decision, reason string) (DecideCmd, error) {
	var c DecideCmd
	switch strings.TrimSpace(decision) {
	case "approve":
		c.Approve = true
	case "reject":
	default:
		return DecideCmd{}, ErrInvalid
	}
	if len(ids) == 0 || len(ids) > MaxBatch {
		return DecideCmd{}, ErrInvalid
	}
	for _, s := range ids {
		id, err := ParseID(s)
		if err != nil {
			return DecideCmd{}, ErrInvalid
		}
		c.IDs = append(c.IDs, id)
	}
	if !c.Approve {
		c.Reason = strings.TrimSpace(reason)
	} else if strings.TrimSpace(reason) != "" {
		return DecideCmd{}, ErrInvalid
	}
	if err := c.check(); err != nil {
		return DecideCmd{}, err
	}
	return c, nil
}

// Failure is a batch member's closed failure class.
type Failure string

const (
	FailNotPending   Failure = "not_pending"
	FailOwnRow       Failure = "own_row"
	FailWrittenByYou Failure = "written_by_you"
	FailLimit        Failure = "limit"
	FailEmployment   Failure = "employment"
	FailWeekLocked   Failure = "week_locked"
)

// Failed is one record the decision did not reach.
type Failed struct {
	ID     uuid.UUID
	Reason Failure
}

// Decided is a decision's outcome: the records decided and the ones that failed, each in the command's order.
type Decided struct {
	Succeeded []uuid.UUID
	Failed    []Failed
}

// failure is a record's failure class as an error inside its savepoint.
type failure struct{ class Failure }

func (f failure) Error() string { return "leave: the decision failed: " + string(f.class) }

// failureOf maps a belt's refusal (a lost race) to its class.
func failureOf(err error) (Failure, bool) {
	var f failure
	if errors.As(err, &f) {
		return f.class, true
	}
	if week, ok := tenant.WeekBelt(err); ok && errors.Is(week, tenant.ErrWeekLocked) {
		return FailWeekLocked, true
	}
	switch mapped := leaveRefusal(err); {
	case errors.Is(mapped, ErrNotPending):
		return FailNotPending, true
	case errors.Is(mapped, ErrOwnRow):
		return FailOwnRow, true
	case errors.Is(mapped, ErrWrittenByYou):
		return FailWrittenByYou, true
	}
	return "", false
}

// Decide approves or rejects pending records (the file comment's order), one transaction.
func (s *Service) Decide(ctx context.Context, actor Actor, cmd DecideCmd) (Decided, error) {
	tenantID, actorID, err := actorIDs(actor)
	if err != nil {
		return Decided{}, err
	}
	if err := cmd.check(); err != nil {
		return Decided{}, err
	}
	var out Decided
	err = tenant.HeldWrite(ctx, s.data, worklock.Holder{}, tenantID, tenant.InScope(tenantID, actorID, func(ctx context.Context, q *store.Queries) ([]tenant.UnitWeek, error) {
		var all []tenant.UnitWeek
		for _, id := range cmd.IDs {
			ws, err := recordWeeks(ctx, q, tenantID, id, false)
			if err != nil {
				return nil, err
			}
			all = append(all, ws...)
		}
		return tenant.NormalUnitWeeks(all), nil
	}), func(ctx context.Context, tx pgx.Tx, locked []tenant.UnitWeek) error {
		out = Decided{}
		if err := actor.Mark(ctx, tx); err != nil {
			return fmt.Errorf("leave: mark the actor: %w", err)
		}
		q := s.queries(tx)
		who, err := adminauth.ReadActor(ctx, tx, tenantID, actorID)
		if err != nil {
			return fmt.Errorf("leave: read the acting account: %w", adminauth.ScopeUnavailable(err))
		}
		// May the actor decide anything at all -- within its own scope (head office: everywhere)? The per-record answer is
		// the lookup's, below.
		if !s.matrix(who, permission.ActLeaveDecide, permission.Target{Locations: who.Scope.Locations}).Allow {
			return ErrHeadOfficeOnly
		}

		// 3. Every id first: one unknown or out of view drops the batch.
		people := make([]uuid.UUID, 0, len(cmd.IDs))
		for _, id := range cmd.IDs {
			f, err := s.lookup(ctx, q, tenantID, who, permission.ActLeaveDecide, id)
			if err != nil {
				return err
			}
			people = append(people, f.rec.EmployeeID)
		}

		// 4. The locks, in uuid byte order.
		slices.SortFunc(people, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
		people = slices.Compact(people)
		persons := make(map[uuid.UUID]person, len(people))
		for _, id := range people {
			p, onRoster, err := lockPerson(ctx, q, tenantID, id)
			if err != nil {
				return err
			}
			if !onRoster {
				return ErrUnknownRecord
			}
			persons[id] = p
		}
		cfg, err := configTx(ctx, q, tenantID, false)
		if err != nil {
			return err
		}

		// 5. Each record in its own savepoint.
		for _, id := range cmd.IDs {
			sp, err := tx.Begin(ctx)
			if err != nil {
				return fmt.Errorf("leave: open the record's savepoint: %w", err)
			}
			err = s.decideOne(ctx, sp, s.queries(sp), tenantID, actorID, who, persons, cfg, cmd, id, locked)
			if err == nil {
				if err := sp.Commit(ctx); err != nil {
					return fmt.Errorf("leave: release the record's savepoint: %w", err)
				}
				out.Succeeded = append(out.Succeeded, id)
				continue
			}
			if rbErr := sp.Rollback(ctx); rbErr != nil {
				return fmt.Errorf("leave: roll back the record's savepoint: %w", rbErr)
			}
			class, ok := failureOf(err)
			if !ok {
				return err
			}
			out.Failed = append(out.Failed, Failed{ID: id, Reason: class})
		}
		return nil
	})
	if err != nil {
		return Decided{}, refusal(err)
	}
	return out, nil
}

// decideOne is one record's decision inside its savepoint, the person's lock held.
func (s *Service) decideOne(ctx context.Context, tx pgx.Tx, q *store.Queries, tenantID, actorID uuid.UUID, who permission.Actor,
	persons map[uuid.UUID]person, cfg Config, cmd DecideCmd, id uuid.UUID, locked []tenant.UnitWeek) error {
	rec, err := getRecord(ctx, q, tenantID, id)
	if err != nil {
		return err
	}
	if stateOf(rec) != statePending {
		return failure{FailNotPending}
	}
	p := persons[rec.EmployeeID]
	owner := who.Role == permission.RoleOwner
	own := p.link != nil && *p.link == actorID
	if own && !owner {
		return failure{FailOwnRow}
	}

	// Four eyes: the writer is whoever put the record to pending (fourEyesWriter).
	selfReviewed := false
	if writer := fourEyesWriter(rec); writer != nil && *writer == actorID {
		if !owner {
			return failure{FailWrittenByYou}
		}
		other, err := otherApprover(ctx, tx, q, tenantID, actorID, rec.EmployeeID)
		if err != nil {
			return err
		}
		if other {
			return failure{FailWrittenByYou}
		}
		selfReviewed = true
	}
	// The week lock (M17-31 choice 9): after the view, the state, ADR 0037 and four eyes; the record's own days.
	if len(locked) > 0 {
		ws, err := tenant.RangeWeeks(ctx, q, tenantID, rec.EmployeeID, dateOf(rec.StartDate), dateOf(rec.EndDate))
		if err != nil {
			return err
		}
		for _, w := range ws {
			if _, hit := tenant.LockedIn(locked, w.Unit, w.Week); hit {
				return failure{FailWeekLocked}
			}
		}
	}

	code := leaverules.Code(rec.TypeCode)
	from, through := dateOf(rec.StartDate), dateOf(rec.EndDate)
	if cmd.Approve {
		days := workweekDays(from, through)
		if _, outside := p.outside(days); outside {
			return failure{FailEmployment}
		}
		facts, err := s.readFacts(ctx, q, tenantID, rec.EmployeeID, days, needAll)
		if err != nil {
			return err
		}
		facts.records = without(facts.records, id)
		if r := gate(leaverules.Actual, code, days, p.staffing, facts, cfg).reason; r != leaverules.NoReason {
			return failure{FailLimit}
		}
	}

	step, action := stepApproved, ActionApproved
	var reason *string
	if !cmd.Approve {
		step, action = stepRejected, ActionRejected
		r := cmd.Reason
		reason = &r
	}
	if err := q.InsertLeaveStep(ctx, store.InsertLeaveStepParams{
		TenantID: tenantID, RecordID: id, Step: step, Reason: reason, CreatedBy: actorID,
	}); err != nil {
		if _, ok := failureOf(err); ok {
			return err
		}
		if mapped := leaveRefusal(err); mapped != err {
			return mapped
		}
		return fmt.Errorf("leave: write the decision: %w", err)
	}
	return s.record(ctx, tx, tenantID, actorID, action, trailDetail{
		RecordID: id.String(), EmployeeID: rec.EmployeeID.String(), Transition: step, Origin: rec.Origin,
		SelfDecided: own && owner, SelfReviewedOwnEntry: selfReviewed,
	})
}

// fourEyesWriter is the actor who put rec to pending -- the birth's writer when it was born pending, else the submitted
// step's. An employee's own request (M17-56, 00180) names no writer: its writer is the panel login the person was linked
// to AT THE REQUEST (requester_link, frozen there), so a linked owner does not approve their own request while another
// approver exists, and a later Unlink does not lift it. The live link is never read here (the own-row rule reads it).
// nil is a request of a person who had no link: no four eyes -- the person is no panel user.
func fourEyesWriter(rec store.GetLeaveRecordRow) *uuid.UUID {
	if rec.BornStatus != statePending && rec.SubmittedBy != nil {
		return rec.SubmittedBy
	}
	if rec.CreatedBy != nil {
		return rec.CreatedBy
	}
	return rec.RequesterLink
}

// otherApprover reports whether an eligible approver other than the decider (who is the record's writer here)
// exists: an owner who can sign in (resolve_admin_owners_by_tenant), or an active 'all' manager whose login is not
// linked to the record's person -- the set 00144's four-eyes belt reads again (review.go's otherApprover is the
// precedent).
func otherApprover(ctx context.Context, tx pgx.Tx, q *store.Queries, tenantID, deciderID, person uuid.UUID) (bool, error) {
	owners, err := db.SignInOwners(ctx, tx, tenantID)
	if err != nil {
		return false, fmt.Errorf("leave: read the other approvers: %w", err)
	}
	for _, o := range owners {
		if o != deciderID {
			return true, nil
		}
	}
	managers, err := q.ListOtherActiveManagers(ctx, store.ListOtherActiveManagersParams{TenantID: tenantID, AdminUserID: deciderID, EmployeeID: person})
	if err != nil {
		return false, fmt.Errorf("leave: read the other approvers: %w", err)
	}
	for _, m := range managers {
		scope, err := adminauth.ReadScope(ctx, tx, tenantID, m)
		if err != nil {
			return false, fmt.Errorf("leave: read the other approvers: %w", adminauth.ScopeUnavailable(err))
		}
		if scope.Mode == permission.ModeAll {
			return true, nil
		}
	}
	return false, nil
}
