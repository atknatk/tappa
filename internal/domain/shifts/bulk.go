package shifts

// bulk.go -- COPYING A WEEK AND APPLYING A TEMPLATE (M17-15; docs/plan/m17-ik.md M17-15 and M17-23's hand-over, item 8;
// HR-REF §2.10, §2.12/4, §2.12/6; PAGES §A.7.4, §A.7.5, §A.14/11): the editor's replace of days, replayed for every
// person of a source in ONE transaction under ONE parent entry (copy_week / apply_template).
//
// A BULK WRITE IS BATCHED MANUAL EDITS (HR-REF §2.12/6). The source's content is grouped per person and per day; the
// days of a person whose content is the same (the same slices, or the same label) are one replace of days, and every
// replace runs planDays and writeDays -- the editor's own steps 5a-7 (replace.go) -- so the same validations, the same
// label arm (M17-23) and the same log children are the result. A split shift arrives as its segments; a label arrives
// as the same label (a planned leave record), never as a 00:00-00:00 worked row.
//
// THE ORDER (the disclosure rule of M17-14: a refusal that needs no knowledge of a person comes first):
//
//	0 the boundary: a unit or a template, Mondays, a mode of the closed three (check by default);
//	1 the transaction: the actor's mark first; the acting account in the same transaction;
//	2 the source: the unit in scope (ActShiftPlan; out of scope = no such unit) and the copy's week -- or the live
//	  template, held FOR SHARE against its deletion, and its unit in scope (out of scope = no such template);
//	  an empty source (no row, no label read) is a 400 (ErrEmptySource);
//	3 THE LOCKS: every person's 'shift-plan:' key, then every person's 'leave:' key, each in person uuid byte order
//	  (M17-23's hand-over; M17-22 choice 10) -- a single replace of days is the one-person case, so a copy never
//	  waits on a replace, a leave write or another copy in the opposite order; the server's clock after them;
//	4 the plan lock of the TARGET week (403; the source week may be locked -- reading it is free, HR-REF §2.5);
//	5 the source's own slices per person and day (SH-14; the whole write falls, naming the person and the date);
//	6 the people: a person not on the roster, archived, or outside the employment window on a target date has that
//	  date SKIPPED (counted, not refused);
//	7 the conflicts: a target day that already holds THIS unit's row or planned label of the person. check: nothing is
//	  written and the dates come back (ErrConflicts) with the people per date; skip: those days are skipped;
//	  overwrite: they are replaced;
//	8 per person, per group: planDays (the label arm's view, conflicts and gates; the other units' rows) -- ANY
//	  refusal drops the whole transaction and names the person and the first date of the group (HR-REF §2.12/4: no
//	  half-written week; the only partial success is check's skip mode) -- then writeDays under the one parent.
//
// LABELS (M17-23's hand-over, item 8). A source label is read only for a person in FULL view (LeavePlan.FullView: the
// home unit on the source's and the target's Monday is in the actor's ActLeaveMark scope). A cover person's label is
// never read: the result says one fixed sentence (LabelsWithheld), never a count -- a count would say a label exists.
// A template's label slot of a person no longer in full view is skipped with the same sentence.
//
// A DAY WITH SLICES AND A LABEL OF THE SAME UNIT (a label confirmed into real leave keeps its slices beside it -- the
// slice arm does not end real leave) carries its slices: the unit's slices come before the person's label, the grid's
// cell priority (M17-23 choice 5).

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
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/domain/shiftplan"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
)

// Mode is a bulk write's answer to a target day that already holds this unit's plan of the person.
type Mode string

// The three modes (the card; PAGES §A.14/11 asks for skip as an explicit choice).
const (
	// ModeCheck writes nothing when any target day conflicts, and names the days (ErrConflicts). The default.
	ModeCheck Mode = "check"
	// ModeOverwrite replaces the conflicting days.
	ModeOverwrite Mode = "overwrite"
	// ModeSkip leaves the conflicting days alone and writes the rest.
	ModeSkip Mode = "skip"
)

// ParseMode reads a mode: "" is check; anything outside the three is ErrInvalid.
func ParseMode(raw string) (Mode, error) {
	switch m := Mode(strings.TrimSpace(raw)); m {
	case "":
		return ModeCheck, nil
	case ModeCheck, ModeOverwrite, ModeSkip:
		return m, nil
	}
	return "", ErrInvalid
}

// CopyWeek copies one unit's week onto another week of the same unit.
type CopyWeek struct {
	Unit
	Source, Target workweek.Week
	Mode           Mode
}

// ApplyTemplate writes a template onto a week of its unit.
type ApplyTemplate struct {
	TemplateID uuid.UUID
	Target     workweek.Week
	Mode       Mode
}

// Conflict is one target date and the people whose day there already holds this unit's plan, by name.
type Conflict struct {
	Date   workweek.Date
	People []string
}

// BulkResult is what a copy or an application did, counted in person-days (HR-REF §2.10's three numbers).
type BulkResult struct {
	// Entry is the parent log entry; uuid.Nil when no day was written.
	Entry uuid.UUID
	// Created: days that held none of this unit's plan; Updated: days that did and were replaced (overwrite);
	// Skipped: days left alone -- a conflict under skip, or a person not plannable on the date.
	Created, Updated, Skipped int
	// Conflicts are the target days that held this unit's plan (skip and overwrite report them too).
	Conflicts []Conflict
	// LabelsWithheld: a person of the source is not in full view, so their day labels were neither read nor
	// written. The panel says one fixed sentence; no count is kept (a count would say a label exists).
	LabelsWithheld bool
}

// The bulk refusals.
var (
	// ErrEmptySource: the source week or the template has nothing to write. 400.
	ErrEmptySource = errors.New("shifts: the source has nothing to write")
	// ErrConflicts: check mode met target days holding this unit's plan (*ConflictError). Nothing was written. 409.
	ErrConflicts = errors.New("shifts: target days already hold this unit's plan")
	// ErrUnknownTemplate: no such live template -- or one whose unit is outside the actor's scope. One answer. 404.
	ErrUnknownTemplate = errors.New("shifts: no such template")
)

// ConflictError carries check mode's conflicts.
type ConflictError struct{ Conflicts []Conflict }

func (e *ConflictError) Error() string {
	return fmt.Sprintf("shifts: %d target days already hold this unit's plan", len(e.Conflicts))
}

// Is makes errors.Is(err, ErrConflicts) true.
func (e *ConflictError) Is(target error) bool { return target == ErrConflicts }

// BulkError is a refusal of one person's days inside a bulk write: the whole write fell (HR-REF §2.12/4), and the
// panel names the person and the first date of the days that were refused. Err is the editor's own refusal. The
// message carries neither the name nor the refusal's sentence.
type BulkError struct {
	Employee string
	Date     workweek.Date
	Err      error
}

func (e *BulkError) Error() string {
	return "shifts: a bulk write was refused on " + e.Date.String() + ": " + e.Err.Error()
}

// Unwrap is the editor's refusal.
func (e *BulkError) Unwrap() error { return e.Err }

// sourceDay is one person's content on one day of the week: slices, or a label (never both -- slices win).
type sourceDay struct {
	slices []shiftplan.Shift
	label  LabelKind
}

func (d sourceDay) empty() bool { return len(d.slices) == 0 && d.label == "" }

// key is the day's content as one comparable value: the days of a person with the same key are one replace of days.
func (d sourceDay) key() string {
	if len(d.slices) == 0 {
		return "label:" + string(d.label)
	}
	var b strings.Builder
	for _, s := range d.slices {
		b.WriteString(s.Start.String())
		b.WriteByte('-')
		b.WriteString(s.End.String())
		b.WriteByte(' ')
	}
	return b.String()
}

// source is what a bulk write replays: per person, the content of each weekday (index 0 is Monday).
type source struct {
	unit     Unit
	days     map[uuid.UUID]*[7]sourceDay
	withheld bool
}

func (s *source) day(id uuid.UUID, offset int) *sourceDay {
	w, ok := s.days[id]
	if !ok {
		w = &[7]sourceDay{}
		s.days[id] = w
	}
	return &w[offset]
}

// people are the source's people with content, in uuid byte order (the lock order).
func (s *source) people() []uuid.UUID {
	var out []uuid.UUID
	for id, w := range s.days {
		for _, d := range w {
			if !d.empty() {
				out = append(out, id)
				break
			}
		}
	}
	slices.SortFunc(out, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	return out
}

// settle orders every day's slices by start and drops a label beside slices.
func (s *source) settle() {
	for _, w := range s.days {
		for i := range w {
			slices.SortFunc(w[i].slices, func(a, b shiftplan.Shift) int { return int(a.Start) - int(b.Start) })
			if len(w[i].slices) > 0 {
				w[i].label = ""
			}
		}
	}
}

// CopyWeek copies cmd.Source of cmd.Unit onto cmd.Target (the package comment's order).
func (s *Service) CopyWeek(ctx context.Context, actor Actor, cmd CopyWeek) (BulkResult, error) {
	if cmd.LocationID == uuid.Nil || (cmd.DepartmentID != nil && *cmd.DepartmentID == uuid.Nil) ||
		!cmd.Source.Monday().Valid() || !cmd.Target.Monday().Valid() || cmd.Source.Monday().Compare(cmd.Target.Monday()) == 0 {
		return BulkResult{}, ErrInvalid
	}
	read := func(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, who permission.Actor) (source, error) {
		q := store.New(tx)
		if err := mayPlanUnit(ctx, q, tenantID, who, cmd.Unit); err != nil {
			return source{}, err
		}
		return s.weekSource(ctx, tx, tenantID, who, cmd.Unit, cmd.Source, []workweek.Date{cmd.Source.Monday(), cmd.Target.Monday()})
	}
	entry := func(ctx context.Context, q *store.Queries, tenantID, actorID uuid.UUID, u Unit) (uuid.UUID, error) {
		return q.InsertCopyWeekEntry(ctx, store.InsertCopyWeekEntryParams{
			TenantID: tenantID, LocationID: u.LocationID, DepartmentID: u.DepartmentID, SourceMonday: pgDay(cmd.Source.Monday()),
			CreatedBy: actorID,
		})
	}
	return s.bulk(ctx, actor, cmd.Target, cmd.Mode, read, entry)
}

// ApplyTemplate writes the template cmd.TemplateID onto cmd.Target of its unit (the package comment's order).
func (s *Service) ApplyTemplate(ctx context.Context, actor Actor, cmd ApplyTemplate) (BulkResult, error) {
	if cmd.TemplateID == uuid.Nil || !cmd.Target.Monday().Valid() {
		return BulkResult{}, ErrInvalid
	}
	read := func(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, who permission.Actor) (source, error) {
		q := store.New(tx)
		t, err := q.LockLiveShiftTemplate(ctx, store.LockLiveShiftTemplateParams{TenantID: tenantID, ID: cmd.TemplateID})
		if errors.Is(err, pgx.ErrNoRows) {
			return source{}, ErrUnknownTemplate
		}
		if err != nil {
			return source{}, fmt.Errorf("shifts: read the template: %w", err)
		}
		u := Unit{LocationID: t.LocationID, DepartmentID: t.DepartmentID}
		if err := mayPlanUnit(ctx, q, tenantID, who, u); err != nil {
			if errors.Is(err, ErrUnknownUnit) {
				return source{}, ErrUnknownTemplate
			}
			return source{}, err
		}
		return s.templateSource(ctx, tx, tenantID, who, u, cmd.TemplateID, cmd.Target)
	}
	entry := func(ctx context.Context, q *store.Queries, tenantID, actorID uuid.UUID, _ Unit) (uuid.UUID, error) {
		id, err := q.InsertApplyTemplateEntry(ctx, store.InsertApplyTemplateEntryParams{
			TenantID: tenantID, TemplateID: cmd.TemplateID, CreatedBy: actorID,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return uuid.Nil, ErrUnknownTemplate
		}
		return id, err
	}
	return s.bulk(ctx, actor, cmd.Target, cmd.Mode, read, entry)
}

// weekSource is a unit's week as a copy or a template save reads it: every live row of the unit (a cover person's
// too -- the row is the unit's plan), and the unit's own labels of the week's members in full view on every one of
// mondays. The members are the home staff on the week's Monday (the dated unit, M17-08 -- HR-REF §2.10, §2.3) and the
// people with a row in the unit that week; a member out of full view sets withheld.
func (s *Service) weekSource(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, who permission.Actor, u Unit, w workweek.Week, mondays []workweek.Date) (source, error) {
	q := store.New(tx)
	src := source{unit: u, days: map[uuid.UUID]*[7]sourceDay{}}
	rows, err := q.ListLiveUnitShiftsInWeek(ctx, store.ListLiveUnitShiftsInWeekParams{
		TenantID: tenantID, LocationID: u.LocationID, DepartmentID: u.DepartmentID,
		Monday: pgDay(w.Monday()), Sunday: pgDay(w.Sunday()),
	})
	if err != nil {
		return source{}, fmt.Errorf("shifts: read the source week: %w", err)
	}
	members := map[uuid.UUID]bool{}
	for _, r := range rows {
		sh, err := shiftOf(r.StartTime, r.EndTime)
		if err != nil {
			return source{}, fmt.Errorf("shifts: read the source week: %w", err)
		}
		d := src.day(r.EmployeeID, offsetIn(w, dateOf(r.WorkDate)))
		d.slices = append(d.slices, sh)
		members[r.EmployeeID] = true
	}
	if s.leave != nil {
		homes, err := homeUnits(ctx, q, tenantID, w.Monday())
		if err != nil {
			return source{}, err
		}
		for id, h := range homes {
			if h.Is(u) {
				members[id] = true
			}
		}
		ids := make([]uuid.UUID, 0, len(members))
		for id := range members {
			ids = append(ids, id)
		}
		full, err := s.leave.FullView(ctx, tx, tenantID, who, ids, mondays)
		if err != nil {
			return source{}, fmt.Errorf("shifts: read the source's view: %w", err)
		}
		readable := make([]uuid.UUID, 0, len(ids))
		for _, id := range ids {
			if full[id] {
				readable = append(readable, id)
			} else {
				src.withheld = true
			}
		}
		labels, err := s.leave.UnitLabels(ctx, tx, tenantID, u, readable, w.Range())
		if err != nil {
			return source{}, fmt.Errorf("shifts: read the source's labels: %w", err)
		}
		for _, l := range labels {
			if !full[l.EmployeeID] || !w.Contains(l.Day) || !l.Kind.Known() {
				continue
			}
			src.day(l.EmployeeID, offsetIn(w, l.Day)).label = l.Kind
		}
	}
	src.settle()
	return src, nil
}

// templateSource is a template's slots as the source of target: worked slots for everyone; a label slot only for a
// person in full view on target's Monday (else withheld).
func (s *Service) templateSource(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, who permission.Actor, u Unit, template uuid.UUID, target workweek.Week) (source, error) {
	q := store.New(tx)
	src := source{unit: u, days: map[uuid.UUID]*[7]sourceDay{}}
	got, err := q.ListShiftTemplateSlots(ctx, store.ListShiftTemplateSlotsParams{TenantID: tenantID, TemplateID: template})
	if err != nil {
		return source{}, fmt.Errorf("shifts: read the template's slots: %w", err)
	}
	people := map[uuid.UUID]bool{}
	for _, g := range got {
		people[g.EmployeeID] = true
	}
	full := map[uuid.UUID]bool{}
	if s.leave != nil {
		ids := make([]uuid.UUID, 0, len(people))
		for id := range people {
			ids = append(ids, id)
		}
		if full, err = s.leave.FullView(ctx, tx, tenantID, who, ids, []workweek.Date{target.Monday()}); err != nil {
			return source{}, fmt.Errorf("shifts: read the template's view: %w", err)
		}
		for _, id := range ids {
			if !full[id] {
				src.withheld = true
			}
		}
	}
	for _, g := range got {
		if g.DayOffset < 0 || g.DayOffset > 6 {
			return source{}, fmt.Errorf("shifts: read the template's slots: a day offset outside the week")
		}
		d := src.day(g.EmployeeID, int(g.DayOffset))
		if g.OffCode != nil {
			// Without a leave half no label is written; with one, only for a person in full view.
			if k := LabelKind(*g.OffCode); s.leave != nil && full[g.EmployeeID] && k.Known() {
				d.label = k
			}
			continue
		}
		sh, err := shiftOf(g.StartTime, g.EndTime)
		if err != nil {
			return source{}, fmt.Errorf("shifts: read the template's slots: %w", err)
		}
		d.slices = append(d.slices, sh)
	}
	src.settle()
	return src, nil
}

// offsetIn is d's weekday in w (0 is Monday); d is one of w's days.
func offsetIn(w workweek.Week, d workweek.Date) int {
	for i, x := range w.Days() {
		if x.Compare(d) == 0 {
			return i
		}
	}
	return 0
}

// bulkDay is one person's day of the target: its date, its content and whether it conflicts.
type bulkDay struct {
	date     workweek.Date
	content  sourceDay
	conflict bool
}

// bulk is the shared transaction (the package comment's steps 1 and 3-8); read is step 2, entry the parent's writer.
func (s *Service) bulk(ctx context.Context, actor Actor, target workweek.Week, mode Mode,
	read func(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, who permission.Actor) (source, error),
	entry func(ctx context.Context, q *store.Queries, tenantID, actorID uuid.UUID, u Unit) (uuid.UUID, error)) (BulkResult, error) {
	if actor == nil {
		return BulkResult{}, adminauth.ErrNoActor
	}
	if mode == "" {
		mode = ModeCheck
	}
	if mode != ModeCheck && mode != ModeOverwrite && mode != ModeSkip {
		return BulkResult{}, ErrInvalid
	}
	tenantID, actorID := actor.TenantID(), actor.AdminUserID()
	if tenantID == uuid.Nil || actorID == uuid.Nil {
		return BulkResult{}, adminauth.ErrNoActor
	}
	var out BulkResult
	err := s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		out = BulkResult{}
		// 1. The mark, then the acting account (one statement: the role and the scope are one snapshot).
		if err := actor.Mark(ctx, tx); err != nil {
			return fmt.Errorf("shifts: mark the actor: %w", err)
		}
		q := store.New(tx)
		// ... then the business's mark FOR SHARE (M17-44b choice 5; connected.go): a copy and a template's application
		// write slices, and a connected business takes its slices from its connected system.
		if err := slicesOpen(ctx, q, tenantID); err != nil {
			return err
		}
		who, err := adminauth.ReadActor(ctx, tx, tenantID, actorID)
		if err != nil {
			return fmt.Errorf("shifts: read the acting account: %w", adminauth.ScopeUnavailable(err))
		}

		// 2. The source.
		src, err := read(ctx, tx, tenantID, who)
		if err != nil {
			return err
		}
		people := src.people()
		if len(people) == 0 {
			return ErrEmptySource
		}
		out.LabelsWithheld = src.withheld

		// 3. The locks: every 'shift-plan:' key, then every 'leave:' key, each in uuid byte order.
		facts := make(map[uuid.UUID]store.LockPlanPersonRow, len(people))
		for _, id := range people {
			p, err := q.LockPlanPerson(ctx, store.LockPlanPersonParams{TenantID: tenantID, EmployeeID: id})
			switch {
			case errors.Is(err, pgx.ErrNoRows):
				continue
			case err != nil:
				return fmt.Errorf("shifts: lock a person's plan: %w", err)
			}
			facts[id] = p
		}
		if s.leave != nil {
			for _, id := range people {
				if _, ok := facts[id]; !ok {
					continue
				}
				if err := s.leave.LockPerson(ctx, tx, tenantID, id); err != nil {
					return fmt.Errorf("shifts: lock a person's leave: %w", err)
				}
			}
		}
		now := s.now()

		// 4. The target week's plan lock.
		clock, err := q.GetTenantClock(ctx, tenantID)
		if err != nil {
			return fmt.Errorf("shifts: read the business's zone: %w", err)
		}
		zone, err := time.LoadLocation(clock.Timezone)
		if err != nil {
			return fmt.Errorf("shifts: load the business's zone: %w", err)
		}
		if target.Locked(now, zone) {
			return &WeekLockedError{Week: target}
		}

		names, err := personNames(ctx, q, tenantID, people)
		if err != nil {
			return err
		}
		key := src.unit.Key()

		// 5. The source's own slices, per person and day.
		for _, id := range people {
			for i, d := range src.days[id] {
				day := target.Days()[i]
				fresh := make([]shiftplan.Planned, 0, len(d.slices))
				for _, sl := range d.slices {
					fresh = append(fresh, shiftplan.Planned{Day: day, Shift: sl, Unit: key})
				}
				if _, _, overlap := shiftplan.FirstOverlap(fresh); overlap {
					return &BulkError{Employee: names[id], Date: day, Err: ErrSelfOverlap}
				}
			}
		}

		// 6. The people: a date the person cannot be planned on is skipped.
		plan := map[uuid.UUID][]bulkDay{}
		var planned []uuid.UUID
		for _, id := range people {
			p, onRoster := facts[id]
			employment := workweek.Employment{Hire: dateOf(p.HireDate), Termination: dateOf(p.TerminationDate)}
			for i, d := range src.days[id] {
				if d.empty() {
					continue
				}
				day := target.Days()[i]
				if _, outside := outsideEmployment([]workweek.Date{day}, employment); !onRoster || p.Status == statusArchived || outside {
					out.Skipped++
					continue
				}
				plan[id] = append(plan[id], bulkDay{date: day, content: d})
			}
			if len(plan[id]) > 0 {
				planned = append(planned, id)
			}
		}

		// 7. The conflicts: this unit's row or planned label of the person on a target day.
		held, err := s.heldDays(ctx, tx, tenantID, src.unit, planned, target)
		if err != nil {
			return err
		}
		byDate := map[workweek.Date][]string{}
		for _, id := range planned {
			days := plan[id][:0]
			for _, d := range plan[id] {
				d.conflict = held[id][d.date]
				if d.conflict {
					byDate[d.date] = append(byDate[d.date], names[id])
					if mode == ModeSkip {
						out.Skipped++
						continue
					}
				}
				days = append(days, d)
			}
			plan[id] = days
		}
		out.Conflicts = conflictsOf(byDate)
		if mode == ModeCheck && len(out.Conflicts) > 0 {
			return &ConflictError{Conflicts: out.Conflicts}
		}

		// 8. Per person and group: the editor's checks, then its write, under one parent.
		var parent uuid.UUID
		for _, id := range planned {
			for _, g := range groupsOf(plan[id]) {
				cmd := ReplaceDays{EmployeeID: id, Unit: src.unit, Dates: g.dates, Slices: g.content.slices, Label: g.content.label}
				fail := func(err error) error {
					return &BulkError{Employee: names[id], Date: failedOn(err, g.dates[0]), Err: err}
				}
				if err := cmd.check(); err != nil {
					return fail(err)
				}
				change, err := s.planDays(ctx, tx, tenantID, actorID, who, cmd)
				if err != nil {
					return fail(err)
				}
				if parent == uuid.Nil {
					if s.beforeWrite != nil {
						s.beforeWrite(ctx)
					}
					if parent, err = entry(ctx, q, tenantID, actorID, src.unit); err != nil {
						if errors.Is(err, ErrUnknownTemplate) {
							return err
						}
						return fmt.Errorf("shifts: write the log entry: %w", err)
					}
				}
				if _, err := s.writeDays(ctx, tx, tenantID, actorID, cmd, parent, change); err != nil {
					return fail(err)
				}
				out.Created += g.created
				out.Updated += g.updated
			}
		}
		out.Entry = parent
		return nil
	})
	if err != nil {
		if connectionRefused(err) {
			// 00178's closure belt under the Go gate: the same answer as the gate's.
			return BulkResult{}, ErrPlanFromRMS
		}
		// replace.go's tail (the plan lock first, then the leave half's belts); a person's refusal keeps its name and
		// date, only the inner refusal is mapped.
		var b *BulkError
		if errors.As(err, &b) && weekLockedFrom(err, target) == nil {
			return BulkResult{}, &BulkError{Employee: b.Employee, Date: b.Date, Err: writeRefusal(b.Err, target, s.leave)}
		}
		return BulkResult{}, writeRefusal(err, target, s.leave)
	}
	return out, nil
}

// failedOn is the date a group's refusal names: the refusal's own date when it carries one (a clash, a day outside
// the employment), else the group's first date.
func failedOn(err error, first workweek.Date) workweek.Date {
	var clash *ClashError
	if errors.As(err, &clash) && clash.Date.Valid() {
		return clash.Date
	}
	var outside *EmploymentError
	if errors.As(err, &outside) && outside.Date.Valid() {
		return outside.Date
	}
	return first
}

// group is a person's days with one content: one replace of days.
type group struct {
	dates            []workweek.Date
	content          sourceDay
	created, updated int
}

// groupsOf groups a person's days by content, in the order the first day of each content appears.
func groupsOf(days []bulkDay) []group {
	var out []group
	at := map[string]int{}
	for _, d := range days {
		k := d.content.key()
		i, ok := at[k]
		if !ok {
			i = len(out)
			at[k] = i
			out = append(out, group{content: d.content})
		}
		out[i].dates = append(out[i].dates, d.date)
		if d.conflict {
			out[i].updated++
		} else {
			out[i].created++
		}
	}
	return out
}

// heldDays is step 7's read: of people, the target days that hold this unit's live row or live PLANNED label (what
// a replace of the day would remove or end). A label confirmed into real leave since is not the plan's: the slice arm
// keeps it, the label arm refuses it (409) -- it is no conflict to skip or overwrite.
func (s *Service) heldDays(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, u Unit, people []uuid.UUID, w workweek.Week) (map[uuid.UUID]map[workweek.Date]bool, error) {
	out := map[uuid.UUID]map[workweek.Date]bool{}
	if len(people) == 0 {
		return out, nil
	}
	mark := func(id uuid.UUID, d workweek.Date) {
		if out[id] == nil {
			out[id] = map[workweek.Date]bool{}
		}
		out[id][d] = true
	}
	days := make([]pgtype.Date, 0, 7)
	for _, d := range w.Days() {
		days = append(days, pgDay(d))
	}
	rows, err := store.New(tx).ListLiveUnitShiftsOnDays(ctx, store.ListLiveUnitShiftsOnDaysParams{
		TenantID: tenantID, LocationID: u.LocationID, DepartmentID: u.DepartmentID, EmployeeIds: people, Days: days,
	})
	if err != nil {
		return nil, fmt.Errorf("shifts: read the target week: %w", err)
	}
	for _, r := range rows {
		mark(r.EmployeeID, dateOf(r.WorkDate))
	}
	if s.leave != nil {
		labels, err := s.leave.UnitLabels(ctx, tx, tenantID, u, people, w.Range())
		if err != nil {
			return nil, fmt.Errorf("shifts: read the target week's labels: %w", err)
		}
		for _, l := range labels {
			if l.Planned {
				mark(l.EmployeeID, l.Day)
			}
		}
	}
	return out, nil
}

// conflictsOf is the conflicts by date, each date's people by name.
func conflictsOf(byDate map[workweek.Date][]string) []Conflict {
	out := make([]Conflict, 0, len(byDate))
	for d, people := range byDate {
		slices.Sort(people)
		out = append(out, Conflict{Date: d, People: people})
	}
	slices.SortFunc(out, func(a, b Conflict) int { return a.Date.Compare(b.Date) })
	return out
}

// personNames is the people's full names (a refusal and a conflict name the person -- one of the three fields a
// cover person's row shows, permission.LimitedFields).
func personNames(ctx context.Context, q *store.Queries, tenantID uuid.UUID, people []uuid.UUID) (map[uuid.UUID]string, error) {
	rows, err := q.ListShiftGridPeople(ctx, store.ListShiftGridPeopleParams{TenantID: tenantID, Ids: people})
	if err != nil {
		return nil, fmt.Errorf("shifts: read the people's names: %w", err)
	}
	out := make(map[uuid.UUID]string, len(rows))
	for _, r := range rows {
		out[r.ID] = r.FullName
	}
	return out, nil
}
