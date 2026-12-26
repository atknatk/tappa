package leave

// plan.go -- THE ROSTER LABEL'S LEAVE HALF (M17-23; docs/plan/m17-ik.md M17-23, ADR 0052 Ç4 and its "M17-23 uygulama
// notu"): internal/domain/shifts' replace of days writes a day label as a planned leave record of this one model, and
// the parts of that write that are leave's -- the 'leave:' lock, the label's view, its conflicts, its gates, the label
// rows and their audit -- are here (shifts.LeavePlan, the consumer's interface). The plan keeps no copy of a leave rule:
// the gate is read.go's one orchestration over leaverules, with the Planning side's filter; the view is view.go's.
//
// THE ORDER (the card's step 3, after M17-14's steps 1-6, which shifts runs first): 7 the view (the label arm only), 8
// ADR 0037 (nothing to refuse: a planned label is gross -- its owner's Confirm is refused in M17-22), 9 one live record
// a day (409), 10 the planning gates (400). The slice arm runs none of them: it only learns which of its unit's planned
// labels on the dates its slices end.
//
//	7  every date's Monday home unit against ActLeaveMark (view.go's definition): one 403 -- a cover person's label is
//	   the person's leave, and the person's visibility class is M17-20's table. The person is plannable by now (M17-14
//	   step 5), so the answer tells nothing the slice arm would not.
//	9  per date, the person's live record on it: the unit's own planned label of the same type is "unchanged"; of
//	   another type it is ended and the date labelled anew; another unit's planned label is a 409 naming the unit, the
//	   date and -- only when that record is in the reader's view (ActLeaveRead over its days; M17-22's overlap rule) --
//	   its type; any other record (Work Hours, or a label already submitted or confirmed) is a 409 of its own.
//	10 the gates on the dates labelled anew, side Planning (planned, pending and approved count): the employment type,
//	   the type's switch, the weekly-off cap across every unit, the annual counter per year (its refusal names the
//	   year's most days and how many it holds -- LL-12; the annual counter is M17-22's named cost and stays typed), the
//	   sick and maternity limits, unpaid's opening. Every other reason goes through RefusalFor -- the one withheld
//	   rule, which reads the actor alone: a branch reader gets ErrGateWithheld for the sick and maternity limits and
//	   unpaid's lock whatever the person's records are (M17-22 round 3).
//
// NO PUNCH 409 here: a week whose plan is open lies after today, so it has no punch yet. Q92 (a)'s Punched set is still
// read into the counters (a past punched label does not count), as on the Actual side.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/domain/leaverules"
	"github.com/atknatk/tappa/internal/domain/shifts"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
)

// The plan arm's refusals. None echoes the input; the typed ones carry what their sentence names.
var (
	// ErrLabelOutOfView: a date's Monday home unit is out of the actor's ActLeaveMark scope -- a cover person's label
	// is not this branch's to write. 403, one dateless answer.
	ErrLabelOutOfView = errors.New("leave: the label's days are out of the actor's view")
	// ErrLabelClash: another unit's planned label holds a date (*LabelClashError). 409.
	ErrLabelClash = errors.New("leave: another unit's label holds the day")
	// ErrRealLeaveOnDay: a record that is no longer only planned holds a date -- a Work Hours record, or a label
	// submitted (pending) or confirmed since. 409; the sentence is neutral between the two.
	ErrRealLeaveOnDay = errors.New("leave: the day has leave approved or waiting for approval")
)

// LabelClashError names another unit's planned label on a date: the date, the unit's names and -- only when that
// record is in the reader's view -- its type (Code "" otherwise). Q85 (a): the planner of a person may see that
// person's other-unit plan in this narrow form. Its message carries none of them.
type LabelClashError struct {
	Date workweek.Date
	// Venue is the unit's venue name; Department its department's, "" for a venue unit.
	Venue, Department string
	Code              leaverules.Code
}

func (e *LabelClashError) Error() string { return "leave: another unit's label holds the day" }

// Is makes errors.Is(err, ErrLabelClash) true.
func (e *LabelClashError) Is(target error) bool { return target == ErrLabelClash }

// AnnualPlanError is the planning side's annual refusal (LL-12): the year, the most days it can take (Allowance) and
// how many it holds (Used: planned, pending and approved, punched days left out -- Q92 (a)). The annual counter is the
// card's named cost: it is typed for every reader. Its message carries no number.
type AnnualPlanError struct {
	Year            int
	Allowance, Used int
}

func (e *AnnualPlanError) Error() string { return "leave: the year's annual leave is planned in full" }

// Is makes errors.Is(err, ErrGate) true: it is a gate's refusal.
func (e *AnnualPlanError) Is(target error) bool { return target == ErrGate }

// LockPerson is shifts.LeavePlan's lock: the person's 'leave:' lock (LockLeavePerson), taken after the plan's
// 'shift-plan:' lock. A person not on the roster returns no row and takes no lock -- the plan write has already
// answered that.
func (s *Service) LockPerson(ctx context.Context, tx pgx.Tx, tenantID, employeeID uuid.UUID) error {
	_, _, err := lockPerson(ctx, s.queries(tx), tenantID, employeeID)
	return err
}

// PlanDays is shifts.LeavePlan's steps 7-10 (the package comment above), in the plan write's transaction, under both
// of the person's locks.
func (s *Service) PlanDays(ctx context.Context, tx pgx.Tx, in shifts.LeaveQuery) (shifts.LeaveChange, error) {
	if in.TenantID == uuid.Nil || in.EmployeeID == uuid.Nil || len(in.Dates) == 0 {
		return shifts.LeaveChange{}, ErrInvalid
	}
	q := s.queries(tx)
	days := slices.Clone(in.Dates)
	slices.SortFunc(days, workweek.Date.Compare)
	days = slices.CompactFunc(days, func(a, b workweek.Date) bool { return a.Compare(b) == 0 })

	if in.Label == "" {
		return s.endedBySlices(ctx, q, in, days)
	}
	code := leaverules.Code(in.Label)
	if !code.Valid() {
		return shifts.LeaveChange{}, ErrInvalid
	}
	p, onRoster, err := lockPerson(ctx, q, in.TenantID, in.EmployeeID)
	if err != nil {
		return shifts.LeaveChange{}, err
	}
	if !onRoster {
		return shifts.LeaveChange{}, ErrUnknownPerson
	}

	// 7. The view: every date's Monday home unit (view.go), one read of the person's unit rows.
	units, err := personUnits(ctx, q, in.TenantID, in.EmployeeID)
	if err != nil {
		return shifts.LeaveChange{}, err
	}
	for _, d := range days {
		if !s.inView(in.Who, permission.ActLeaveMark, units, d, d) {
			return shifts.LeaveChange{}, ErrLabelOutOfView
		}
	}

	// 8. ADR 0037: nothing -- a linked manager's own planned label passes (00144 lets it pass too).

	// 9. One live record a day.
	cfg, err := configTx(ctx, q, in.TenantID, true)
	if err != nil {
		return shifts.LeaveChange{}, err
	}
	f, err := s.readFacts(ctx, q, in.TenantID, in.EmployeeID, days, needOf(code))
	if err != nil {
		return shifts.LeaveChange{}, err
	}
	var change shifts.LeaveChange
	ended := map[uuid.UUID]bool{}
	for _, d := range days {
		r, held := liveOn(f.records, d)
		switch {
		case !held:
			change.Mark = append(change.Mark, d)
		case r.planned() && r.unit != nil && r.unit.Is(in.Unit):
			if r.rule.Code == code {
				change.Unchanged = append(change.Unchanged, d)
				continue
			}
			if !ended[r.id] {
				ended[r.id] = true
				change.End = append(change.End, r.id)
			}
			change.Mark = append(change.Mark, d)
		case r.planned() && r.unit != nil:
			return shifts.LeaveChange{}, s.labelClash(ctx, q, in, d, r, units)
		default:
			return shifts.LeaveChange{}, ErrRealLeaveOnDay
		}
	}

	// 10. The planning gates on the dates labelled anew, the ended labels left out of the counters.
	if len(change.Mark) > 0 {
		kept := slices.DeleteFunc(slices.Clone(f.records), func(r liveRecord) bool { return ended[r.id] })
		f.records = kept
		if r := gate(leaverules.Planning, code, change.Mark, p.staffing, f, cfg); r.reason != leaverules.NoReason {
			if r.reason == leaverules.ReasonAnnualUsedUp {
				return shifts.LeaveChange{}, &AnnualPlanError{Year: r.year, Allowance: r.annual.Allowance, Used: r.annual.Used}
			}
			return shifts.LeaveChange{}, RefusalFor(in.Who, r.reason)
		}
	}
	return change, nil
}

// endedBySlices is the slice arm's question: the unit's own live planned labels on the dates, which the slices end
// ("pressing the same label again returns to the times", HR-REF §3.3.4). A label already confirmed is real leave and
// is not the plan's to end; another unit's label is not this unit's (00144's leave_plan_entry_names_the_unit).
func (s *Service) endedBySlices(ctx context.Context, q *store.Queries, in shifts.LeaveQuery, days []workweek.Date) (shifts.LeaveChange, error) {
	recs, err := q.ListLivePersonLeave(ctx, store.ListLivePersonLeaveParams{
		TenantID: in.TenantID, EmployeeID: in.EmployeeID, FromDay: pgDay(days[0]), ThroughDay: pgDay(days[len(days)-1]),
	})
	if err != nil {
		return shifts.LeaveChange{}, fmt.Errorf("leave: read the unit's labels: %w", err)
	}
	var out shifts.LeaveChange
	for _, r := range recs {
		if r.Origin != originShiftPlan || r.LocationID == nil ||
			stateFrom(r.BornStatus, r.Submitted, r.Approved, false, false) != statePlanned {
			continue
		}
		if !(shifts.Unit{LocationID: *r.LocationID, DepartmentID: r.DepartmentID}).Is(in.Unit) {
			continue
		}
		// A label is one day (00144's plan_is_one_day): it is ended when that day is one of the dates.
		if slices.ContainsFunc(days, func(d workweek.Date) bool { return d.Compare(dateOf(r.StartDate)) == 0 }) {
			out.End = append(out.End, r.ID)
		}
	}
	return out, nil
}

// LeaveOnDays is shifts.LeavePlan's /v1 question (M17-44b choice 7, N1-N3): of dates, the ones on which the person
// holds a live record of the leave class -- planned, pending or approved, at any unit or with none (a Work Hours
// record); rejected and cancelled records are not live (ListLivePersonLeave drops them). A rest-class record never holds
// a day: the connected system's slice is written beside it. The class is leaverules.HoldsTheDay's; a code outside the
// closed set is an error, never "no leave". It writes nothing and ends nothing; the panel's slice arm (endedBySlices)
// does not call it. The dates come back in date order.
func (s *Service) LeaveOnDays(ctx context.Context, tx pgx.Tx, tenantID, employeeID uuid.UUID, dates []workweek.Date) ([]workweek.Date, error) {
	if tenantID == uuid.Nil || employeeID == uuid.Nil || len(dates) == 0 {
		return nil, ErrInvalid
	}
	days := slices.Clone(dates)
	slices.SortFunc(days, func(a, b workweek.Date) int { return a.Compare(b) })
	recs, err := s.queries(tx).ListLivePersonLeave(ctx, store.ListLivePersonLeaveParams{
		TenantID: tenantID, EmployeeID: employeeID, FromDay: pgDay(days[0]), ThroughDay: pgDay(days[len(days)-1]),
	})
	if err != nil {
		return nil, fmt.Errorf("leave: read the person's leave: %w", err)
	}
	// Every record is classified, whether or not it holds one of the dates: a code outside the set is never skipped.
	var holding []workweek.Range
	for _, r := range recs {
		holds, err := leaverules.HoldsTheDay(leaverules.Code(r.TypeCode))
		if err != nil {
			return nil, fmt.Errorf("leave: classify a record: %w", err)
		}
		if holds {
			holding = append(holding, workweek.Range{From: dateOf(r.StartDate), Through: dateOf(r.EndDate)})
		}
	}
	var held []workweek.Date
	for _, d := range days {
		if slices.ContainsFunc(holding, func(r workweek.Range) bool { return r.Contains(d) }) {
			held = append(held, d)
		}
	}
	return held, nil
}

// liveOn is the person's live record holding d (one at most: 00144's one live record a day).
func liveOn(records []liveRecord, d workweek.Date) (liveRecord, bool) {
	for _, r := range records {
		if (workweek.Range{From: r.rule.From, Through: r.rule.Through}).Contains(d) {
			return r, true
		}
	}
	return liveRecord{}, false
}

// labelClash is step 9's 409 for another unit's planned label r on d: its unit's names, and its type only when r is
// in the reader's view (ActLeaveRead over its days -- view.go, M17-22's overlap rule). The record is the one the write
// collides with, so its existence is the refusal itself; only the type is the view's to give.
func (s *Service) labelClash(ctx context.Context, q *store.Queries, in shifts.LeaveQuery, d workweek.Date, r liveRecord, units []tenant.UnitAssignment) error {
	names, err := q.GetLeaveUnitName(ctx, store.GetLeaveUnitNameParams{
		TenantID: in.TenantID, LocationID: r.unit.LocationID, DepartmentID: r.unit.DepartmentID,
	})
	if err != nil {
		return fmt.Errorf("leave: read the other unit's name: %w", err)
	}
	e := &LabelClashError{Date: d, Venue: names.LocationName}
	if names.DepartmentName != nil {
		e.Department = *names.DepartmentName
	}
	if s.inView(in.Who, permission.ActLeaveRead, units, r.rule.From, r.rule.Through) {
		e.Code = r.rule.Code
	}
	return e
}

// WritePlan is shifts.LeavePlan's write, under the plan's parent entry: the ended labels' 'cancelled' steps first, then
// the new labels (born planned, the write's unit), each with its audit_log row (leave.cancelled, leave.marked; origin
// shift_plan; no type -- M17-20's log rule).
func (s *Service) WritePlan(ctx context.Context, tx pgx.Tx, w shifts.LeaveWrite) (shifts.LeaveWritten, error) {
	var out shifts.LeaveWritten
	if w.TenantID == uuid.Nil || w.ActorID == uuid.Nil || w.EmployeeID == uuid.Nil || w.Entry == uuid.Nil {
		return out, ErrInvalid
	}
	if len(w.Change.Mark) > 0 && !leaverules.Code(w.Label).Valid() {
		return out, ErrInvalid
	}
	q := s.queries(tx)
	for _, id := range w.Change.End {
		if err := q.InsertPlanLeaveCancel(ctx, store.InsertPlanLeaveCancelParams{
			TenantID: w.TenantID, RecordID: id, PlanEntryID: w.Entry, CreatedBy: w.ActorID,
		}); err != nil {
			return out, fmt.Errorf("leave: end a label: %w", leaveRefusal(err))
		}
		if err := s.record(ctx, tx, w.TenantID, w.ActorID, ActionCancelled, trailDetail{
			RecordID: id.String(), EmployeeID: w.EmployeeID.String(), Transition: stepCancelled, Origin: originShiftPlan,
		}); err != nil {
			return out, err
		}
		out.Ended = append(out.Ended, id)
	}
	for _, d := range w.Change.Mark {
		id, err := q.InsertPlanLeave(ctx, store.InsertPlanLeaveParams{
			TenantID: w.TenantID, EmployeeID: w.EmployeeID, TypeCode: string(w.Label), Day: pgDay(d),
			LocationID: w.Unit.LocationID, DepartmentID: w.Unit.DepartmentID, PlanEntryID: w.Entry, CreatedBy: w.ActorID,
		})
		if err != nil {
			return out, fmt.Errorf("leave: write a label: %w", leaveRefusal(err))
		}
		if err := s.record(ctx, tx, w.TenantID, w.ActorID, ActionMarked, trailDetail{
			RecordID: id.String(), EmployeeID: w.EmployeeID.String(), Transition: "born_" + statePlanned, Origin: originShiftPlan,
		}); err != nil {
			return out, err
		}
		out.Marked = append(out.Marked, id)
	}
	return out, nil
}

// UnitLabels is shifts.LeavePlan's read of a unit's own live labels (M17-15): the people's live records over days whose
// origin is the plan and whose unit is u, one per day (00144's plan_is_one_day), in person and day order. A Work Hours
// record and another unit's label are not this unit's plan, so a copy does not carry them (another unit's copy does).
// It applies no scope (the interface's comment: its caller decides what of the answer it shows).
func (s *Service) UnitLabels(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, u shifts.Unit, people []uuid.UUID, days workweek.Range) ([]shifts.UnitLabel, error) {
	if tenantID == uuid.Nil || u.LocationID == uuid.Nil || !days.From.Valid() || !days.Through.Valid() || days.Through.Before(days.From) {
		return nil, ErrInvalid
	}
	ids := slices.Clone(people)
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	ids = slices.Compact(ids)
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := s.queries(tx).ListLivePeopleLeave(ctx, store.ListLivePeopleLeaveParams{
		TenantID: tenantID, EmployeeIds: ids, FromDay: pgDay(days.From), ThroughDay: pgDay(days.Through),
	})
	if err != nil {
		return nil, fmt.Errorf("leave: read the unit's labels: %w", err)
	}
	var out []shifts.UnitLabel
	for _, r := range rows {
		if r.Origin != originShiftPlan || r.LocationID == nil ||
			!(shifts.Unit{LocationID: *r.LocationID, DepartmentID: r.DepartmentID}).Is(u) {
			continue
		}
		l, ok := labelOf[leaverules.Code(r.TypeCode)]
		if !ok {
			continue
		}
		planned := stateFrom(r.BornStatus, r.Submitted, r.Approved, false, false) == statePlanned
		for d := dateOf(r.StartDate); !d.After(dateOf(r.EndDate)); d = d.AddDays(1) {
			if days.Contains(d) {
				out = append(out, shifts.UnitLabel{EmployeeID: r.EmployeeID, Day: d, Kind: l.kind, Planned: planned})
			}
		}
	}
	return out, nil
}

// FullView is shifts.LeavePlan's question of whose labels a bulk write may read and write (M17-15): one read of the
// people's unit rows, then view.go's definition on every Monday -- the home unit on it asked of ActLeaveMark, the label
// arm's step 7. A person with no unit row is head office's alone (view.go step 2).
func (s *Service) FullView(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, who permission.Actor, people []uuid.UUID, mondays []workweek.Date) (map[uuid.UUID]bool, error) {
	if tenantID == uuid.Nil || len(mondays) == 0 {
		return nil, ErrInvalid
	}
	ids := slices.Clone(people)
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	ids = slices.Compact(ids)
	out := make(map[uuid.UUID]bool, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	units, err := peopleUnits(ctx, s.queries(tx), tenantID, ids)
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		full := true
		for _, m := range mondays {
			if !s.inView(who, permission.ActLeaveMark, units[id], m, m) {
				full = false
				break
			}
		}
		out[id] = full
	}
	return out, nil
}

// Refusal is shifts.LeavePlan's map of a database refusal (00144's belts by constraint name: TL001 at the commit is
// ErrOverlap, ...) to its sentinel; any other error comes back unchanged. The plan lock's TS001 is shifts' to read
// first (ErrWeekLocked).
func (s *Service) Refusal(err error) error { return leaveRefusal(err) }
