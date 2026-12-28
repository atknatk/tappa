package leave

// view.go -- A RECORD'S VIEW, THE ONE DEFINITION (M17-20's visibility table, third eye Y1; M17-22 owns it). Every reader
// and every single lookup goes through here: Cancel, Confirm and Decide's lookup, the person and people readers, and
// through them the plan log, the card section, the pending block and the grid (M17-23, M17-25), Phase D's warning.
//
//  1. The record is read by id, or by person and range, under RLS with the explicit tenant predicate and NO unit
//     filter (db/queries/leave.sql).
//  2. For EVERY day of the record, the person's home unit on that day's week's Monday is resolved in Go, from ONE
//     read of all the person's unit rows (ListPersonUnitAssignments; ListUnitAssignmentsOfPeople for many people) --
//     no as_of predicate: a record whose days all precede the first row would read an empty set and the person would
//     look row-less. Each Monday is resolved in memory by M17-08's one rule (tenant.ResolveUnits -> workweek.Resolve).
//     - A day BEFORE the person's first row resolves to the EARLIEST row (smallest effective_from, then the newest
//       created_at, then the largest id -- Resolve's order), never the profile venue: the profile is today's, and a
//       person moved later would open their past records to the new branch (R2-Y1's leak).
//     - A person with NO row at all (one /v1 placed, punchscope.go) FAILS CLOSED: out of view for every 'locations'
//       manager; the owner and head office see it, because their decision does not look at a unit. NAMED COST: until
//       M17-43 binds /v1's unit write to the dated history, such a person's leave is head office's alone.
//  3. Each day's home venue is asked of permission.Decide(actor, ActLeaveRead | ActLeaveMark | ActLeaveDecide, ...);
//     every day passing is "in view", one day failing is "out of view".
//  4. Out of view is a single lookup's 404 -- exactly a record that does not exist -- and a list's absence: not
//     counted, no "hidden" row drawn.
//
// THE BEDEL: the filter is Go's, not the statement's, so no reader of this definition limits its rows before it (no
// LIMIT -- TestLeave00144_EveryLeaveReadIsLiveAndUnlimited).
//
// THE NAMED EXCEPTION -- THE CREDIT (M17-38 T9 (a), the user's decision of 2026-12-24). Credits (credit.go) asks this
// definition too, but both of its callers hand it permission.ViewAll -- M17-39's Fixed and Overtime columns and
// M17-40's page, in a branch's view as in head office's -- so a person's credit counts every approved record, one in
// view or not. That is one number past Y2a's boundary: the week's obligation in minutes. No record, type, day or
// reason reaches the branch; the reader returns the Book's days only to the engine, which folds them into the figure.
// Reading it in the viewer's view would give the same person two figures (a record straddling two branches drops out
// of each branch's view, see 2 and 3).

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/domain/leaverules"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
)

// homeResolver is a Monday's home venue from one person's unit rows; uuid.Nil when the person has none.
type homeResolver func(rows []tenant.UnitAssignment, monday workweek.Date) uuid.UUID

// homeUnit is the definition's step 2: the row in force on the Monday; before the first row, the earliest row; no row,
// uuid.Nil (in no branch's scope).
func homeUnit(rows []tenant.UnitAssignment, monday workweek.Date) uuid.UUID {
	if len(rows) == 0 {
		return uuid.Nil
	}
	if u, ok := tenant.ResolveUnits(rows, monday)[rows[0].EmployeeID]; ok {
		return u.LocationID
	}
	return earliest(rows).LocationID
}

// earliest is the smallest effective_from; on the same day the newest created_at, then the largest id (Resolve's
// tie-breaks, so the earliest row of two written the same Monday is the one Resolve would choose that Monday).
func earliest(rows []tenant.UnitAssignment) tenant.UnitAssignment {
	best := rows[0]
	for _, r := range rows[1:] {
		switch c := r.EffectiveFrom.Compare(best.EffectiveFrom); {
		case c < 0:
			best = r
		case c == 0 && r.CreatedAt.After(best.CreatedAt):
			best = r
		case c == 0 && r.CreatedAt.Equal(best.CreatedAt) && bytes.Compare(r.ID[:], best.ID[:]) > 0:
			best = r
		}
	}
	return best
}

// inView is steps 2-3 over [from, through]: every Monday the days touch, its home venue asked of act.
func (s *Service) inView(who permission.Actor, act permission.Act, rows []tenant.UnitAssignment, from, through workweek.Date) bool {
	if through.Before(from) {
		return false
	}
	for w := workweek.WeekOf(from); !w.Monday().After(through); w = w.Next() {
		venue := s.home(rows, w.Monday())
		if !s.matrix(who, act, permission.Target{Locations: []uuid.UUID{venue}}).Allow {
			return false
		}
	}
	return true
}

func unitAssignment(id, employee, location uuid.UUID, department *uuid.UUID, from pgtype.Date, at time.Time) tenant.UnitAssignment {
	return tenant.UnitAssignment{
		ID: id, EmployeeID: employee,
		Unit:          tenant.Unit{LocationID: location, DepartmentID: department},
		EffectiveFrom: dateOf(from), CreatedAt: at,
	}
}

// personUnits is the one read of one person's unit rows (no as_of).
func personUnits(ctx context.Context, q *store.Queries, tenantID, employeeID uuid.UUID) ([]tenant.UnitAssignment, error) {
	got, err := q.ListPersonUnitAssignments(ctx, store.ListPersonUnitAssignmentsParams{TenantID: tenantID, EmployeeID: employeeID})
	if err != nil {
		return nil, fmt.Errorf("leave: read the person's units: %w", err)
	}
	out := make([]tenant.UnitAssignment, 0, len(got))
	for _, g := range got {
		out = append(out, unitAssignment(g.ID, g.EmployeeID, g.LocationID, g.DepartmentID, g.EffectiveFrom, g.CreatedAt))
	}
	return out, nil
}

// peopleUnits is the one read of several people's unit rows, by person.
func peopleUnits(ctx context.Context, q *store.Queries, tenantID uuid.UUID, people []uuid.UUID) (map[uuid.UUID][]tenant.UnitAssignment, error) {
	got, err := q.ListUnitAssignmentsOfPeople(ctx, store.ListUnitAssignmentsOfPeopleParams{TenantID: tenantID, EmployeeIds: people})
	if err != nil {
		return nil, fmt.Errorf("leave: read the people's units: %w", err)
	}
	out := make(map[uuid.UUID][]tenant.UnitAssignment, len(people))
	for _, g := range got {
		out[g.EmployeeID] = append(out[g.EmployeeID], unitAssignment(g.ID, g.EmployeeID, g.LocationID, g.DepartmentID, g.EffectiveFrom, g.CreatedAt))
	}
	return out, nil
}

// found is a looked-up record with the person's unit rows the view was decided on.
type found struct {
	rec   store.GetLeaveRecordRow
	units []tenant.UnitAssignment
}

// lookup is THE single lookup (M17-22 choice 1): the record by id under RLS, without a lock, then its view for act. A
// record that does not exist and one out of view are the same ErrUnknownRecord.
func (s *Service) lookup(ctx context.Context, q *store.Queries, tenantID uuid.UUID, who permission.Actor, act permission.Act, id uuid.UUID) (found, error) {
	rec, err := getRecord(ctx, q, tenantID, id)
	if err != nil {
		return found{}, err
	}
	units, err := personUnits(ctx, q, tenantID, rec.EmployeeID)
	if err != nil {
		return found{}, err
	}
	if !s.inView(who, act, units, dateOf(rec.StartDate), dateOf(rec.EndDate)) {
		return found{}, ErrUnknownRecord
	}
	return found{rec: rec, units: units}, nil
}

// overlap is Mark's step 8 (and Confirm's step 9, the record itself left out by the caller): any live record of the
// person over [from, through]. The answer names the type only when that record is in the actor's view as a whole
// (ActLeaveRead over ALL its days -- an overlapping range may reach days the new record does not); otherwise one
// typeless refusal (second round D2).
func (s *Service) overlap(who permission.Actor, records []liveRecord, self uuid.UUID, from, through workweek.Date, units []tenant.UnitAssignment) error {
	span := workweek.Range{From: from, Through: through}
	for _, r := range records {
		if r.id == self {
			continue
		}
		if r.rule.Through.Before(span.From) || r.rule.From.After(span.Through) {
			continue
		}
		if s.inView(who, permission.ActLeaveRead, units, r.rule.From, r.rule.Through) {
			return &OverlapError{Code: r.rule.Code}
		}
		return ErrOverlap
	}
	return nil
}

// withheldReasons are the limits whose refusal would disclose the person's sick and maternity counts -- unpaid opens
// once a limited type is blocked. Annual's counter is absent: it is the card's named cost (a branch is told the
// allowance is used up); so are the reasons that count nothing of other branches (the weekly-off cap, the type's
// switch, the employment type).
var withheldReasons = map[leaverules.Reason]bool{
	leaverules.ReasonSickLimit:      true,
	leaverules.ReasonMaternityLimit: true,
	leaverules.ReasonUnpaidLocked:   true,
}

// RefusalFor is a gate's reason r as the actor is told it -- the ONE rule every gate reason shown or returned to a
// reader passes through: a write's refusal here, and later the label arm (M17-23), the leave screens' badges and
// counters (M17-25), the shift modal (M17-17) and the day modal's quick-leave component (M17-35) (M17-22 rounds 2 and 3,
// security). A withheld reason is ErrGateWithheld for every reader whose view is not head office's
// (permission.HeadOffice: an owner or an 'all' manager), whatever the person's records are; *GateError otherwise.
//
// The choice reads the actor and the reason alone, never the data: a choice that turned on whether an out-of-view
// record was counted answered, by its sentence, "does this person have sick or maternity leave elsewhere" (round 3) --
// the M17-20 visibility table forbids a sentence that says a record exists. Recomputing the gate over the in-view
// records alone would not help: a branch does not know the thresholds, so a typed/neutral split would still say that
// hidden records exist. The counts are not filtered (the counter is one); the sentence is.
func RefusalFor(who permission.Actor, r leaverules.Reason) error {
	if withheldReasons[r] && !permission.HeadOffice(who) {
		return ErrGateWithheld
	}
	return &GateError{Reason: r}
}

// Record is one live leave record as a reader returns it.
type Record struct {
	ID, EmployeeID uuid.UUID
	Code           leaverules.Code
	From, Through  workweek.Date
	Status         leaverules.Status
	// Origin is "shift_plan", "work_hours" or "employee" (the person's own request, M17-56).
	Origin string
}

// Rule is the record as leaverules counts it.
func (r Record) Rule() leaverules.Record {
	return leaverules.Record{Code: r.Code, From: r.From, Through: r.Through, Status: r.Status}
}

// PersonLeave is the person reader: the person's live records over r that are in the actor's view (ActLeaveRead), in
// start order. Out-of-view records are absent, not hidden.
func (s *Service) PersonLeave(ctx context.Context, actor Actor, employeeID uuid.UUID, r workweek.Range) ([]Record, error) {
	got, err := s.PeopleLeave(ctx, actor, []uuid.UUID{employeeID}, r)
	if err != nil {
		return nil, err
	}
	return got[employeeID], nil
}

// PeopleLeave is the many-people reader (a grid week, a plan log day): ONE read of the people's unit rows and one of
// their live records over r, each record kept only when it is in the actor's view. By person, in start order.
func (s *Service) PeopleLeave(ctx context.Context, actor Actor, people []uuid.UUID, r workweek.Range) (map[uuid.UUID][]Record, error) {
	tenantID, actorID, err := actorIDs(actor)
	if err != nil {
		return nil, err
	}
	if !r.From.Valid() || !r.Through.Valid() || r.Through.Before(r.From) {
		return nil, ErrInvalid
	}
	ids := slices.Clone(people)
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	ids = slices.Compact(ids)
	out := map[uuid.UUID][]Record{}
	if len(ids) == 0 {
		return out, nil
	}
	err = s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := s.queries(tx)
		who, err := adminauth.ReadActor(ctx, tx, tenantID, actorID)
		if err != nil {
			return fmt.Errorf("leave: read the acting account: %w", adminauth.ScopeUnavailable(err))
		}
		units, err := peopleUnits(ctx, q, tenantID, ids)
		if err != nil {
			return err
		}
		rows, err := q.ListLivePeopleLeave(ctx, store.ListLivePeopleLeaveParams{
			TenantID: tenantID, EmployeeIds: ids, FromDay: pgDay(r.From), ThroughDay: pgDay(r.Through),
		})
		if err != nil {
			return fmt.Errorf("leave: read the people's leave: %w", err)
		}
		for _, g := range rows {
			rec := Record{
				ID: g.ID, EmployeeID: g.EmployeeID, Code: leaverules.Code(g.TypeCode),
				From: dateOf(g.StartDate), Through: dateOf(g.EndDate), Origin: g.Origin,
				Status: statusOf(stateFrom(g.BornStatus, g.Submitted, g.Approved, false, false)),
			}
			if !s.inView(who, permission.ActLeaveRead, units[g.EmployeeID], rec.From, rec.Through) {
				continue
			}
			out[g.EmployeeID] = append(out[g.EmployeeID], rec)
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, adminauth.ErrScopeUnavailable) || errors.Is(err, ErrInvalid) {
			return nil, err
		}
		return nil, fmt.Errorf("leave: read leave: %w", err)
	}
	return out, nil
}

// Rejected is one rejected record of a day, as the day modal's read-only line draws it (M17-35 choice 7, Q95 (a)).
type Rejected struct {
	ID            uuid.UUID
	Code          leaverules.Code
	From, Through workweek.Date
	RejectedAt    time.Time
	// Reason is the rejection's reason when ReasonShown, "" otherwise. 🔴 It is a manager's free text about a named
	// person: never logged, never in an error, never in audit detail (CLAUDE.md §7).
	Reason      string
	ReasonShown bool
}

// reasonShown is Q95 (a)'s rule: a rejection's reason is the record's writer's -- the birth's or the submitted step's
// -- and head office's (the owner included). A record out of the reader's view is not drawn at all, so this is asked
// only of a record in view. An employee's own request (M17-56) names no writer (createdBy nil): the person is no panel
// reader, so only head office sees its reason -- the requester's frozen panel login is four eyes' writer, not a reader of
// the reason.
func reasonShown(who permission.Actor, reader uuid.UUID, createdBy, submittedBy *uuid.UUID) bool {
	return permission.HeadOffice(who) || (createdBy != nil && reader == *createdBy) || (submittedBy != nil && reader == *submittedBy)
}

// RejectedLeave is the day modal's rejected reader: the person's rejected records over r that are in the actor's view
// (ActLeaveRead over all their days -- the one definition), in rejection order, each with its reason only for the
// reader reasonShown names. Out-of-view records are absent, not hidden. RefusalFor is untouched: this is a record's
// history, not a gate's sentence.
func (s *Service) RejectedLeave(ctx context.Context, actor Actor, employeeID uuid.UUID, r workweek.Range) ([]Rejected, error) {
	tenantID, actorID, err := actorIDs(actor)
	if err != nil {
		return nil, err
	}
	if employeeID == uuid.Nil || !r.From.Valid() || !r.Through.Valid() || r.Through.Before(r.From) {
		return nil, ErrInvalid
	}
	var out []Rejected
	err = s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		out = nil
		q := s.queries(tx)
		who, err := adminauth.ReadActor(ctx, tx, tenantID, actorID)
		if err != nil {
			return fmt.Errorf("leave: read the acting account: %w", adminauth.ScopeUnavailable(err))
		}
		units, err := personUnits(ctx, q, tenantID, employeeID)
		if err != nil {
			return err
		}
		rows, err := q.ListPersonRejectedLeave(ctx, store.ListPersonRejectedLeaveParams{
			TenantID: tenantID, EmployeeID: employeeID, FromDay: pgDay(r.From), ThroughDay: pgDay(r.Through),
		})
		if err != nil {
			return fmt.Errorf("leave: read the person's rejected leave: %w", err)
		}
		for _, g := range rows {
			rec := Rejected{
				ID: g.ID, Code: leaverules.Code(g.TypeCode), From: dateOf(g.StartDate), Through: dateOf(g.EndDate),
				RejectedAt: g.RejectedAt,
			}
			if !s.inView(who, permission.ActLeaveRead, units, rec.From, rec.Through) {
				continue
			}
			if reasonShown(who, actorID, g.CreatedBy, g.SubmittedBy) && g.RejectionReason != nil {
				rec.Reason, rec.ReasonShown = *g.RejectionReason, true
			}
			out = append(out, rec)
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, adminauth.ErrScopeUnavailable) {
			return nil, err
		}
		return nil, fmt.Errorf("leave: read rejected leave: %w", err)
	}
	return out, nil
}
