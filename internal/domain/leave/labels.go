package leave

// labels.go -- THE PLAN'S TWO LEAVE READERS (M17-23 choices 4 and 7): the grid's day labels (shifts.Labels) and the plan
// log's label lines (shifts.LogLabels).
//
// THE GRID'S LABELS: the people's live records over the week (planned, pending and approved; either origin -- a Work
// Hours record is the person's leave on the grid too), opened onto their days and mapped to the grid's kind and the
// arithmetic's class by ONE table (labelOf), which TestLabelOf_IsLeaverulesClassOf holds to leaverules.ClassOf. TWO
// FILTERS, both required: the caller (shifts.Grid) hands it only the people drawn in full -- a visitor whose home is
// outside the view never reaches it (TestGridDB_ALimitedVisitorCarriesNoLabelAndNoContract) -- and the reader itself
// draws a record only when the record is in the grid's view over ALL its days (M17-20's "a record's view": every
// Monday the days touch, the person's home venue that Monday). A person drawn in full this week can carry a record
// that reaches back into a week whose home was another branch (a sick week across a move); that record is out of the
// branch's view and is not drawn at all -- M17-20's table: it does not appear in the list (round 2, security).
//
// THE LOG'S LINES: what each parent entry marked and ended, live or not (history). A line names the type only when the
// record is in the reader's view -- M17-20's "a record's view" (view.go's one definition: the record's day's Monday home
// unit), asked of the log's View (ActLeaveRead is the View's question: head office's every venue, a branch's listed
// ones). Otherwise the line says only that a day label changed: the log names the person already, and the type is
// close to health data.

import (
	"bytes"
	"context"
	"fmt"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/domain/leaverules"
	"github.com/atknatk/tappa/internal/domain/shiftplan"
	"github.com/atknatk/tappa/internal/domain/shifts"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
)

// gridLabel is what one code is on the grid: the badge's kind and the arithmetic's class (shiftplan knows two).
type gridLabel struct {
	kind   shifts.LabelKind
	class  shiftplan.MarkClass
	annual bool
}

// labelOf is THE mapping of a leave code to the grid's label (M17-23 choice 4). The kinds are the codes' own words;
// the class is leaverules.ClassOf's folded onto shiftplan's two (a rest day and unpaid leave do not lower the budget,
// paid leave does). A code outside it is no label.
var labelOf = map[leaverules.Code]gridLabel{
	leaverules.WeeklyOff: {kind: shifts.LabelWeeklyOff, class: shiftplan.RestOrUnpaid},
	leaverules.DayOff:    {kind: shifts.LabelDayOff, class: shiftplan.RestOrUnpaid},
	leaverules.Unpaid:    {kind: shifts.LabelUnpaid, class: shiftplan.RestOrUnpaid},
	leaverules.Annual:    {kind: shifts.LabelAnnual, class: shiftplan.PaidLeave, annual: true},
	leaverules.Sick:      {kind: shifts.LabelSick, class: shiftplan.PaidLeave},
	leaverules.Maternity: {kind: shifts.LabelMaternity, class: shiftplan.PaidLeave},
}

// DayLabels is shifts.Labels: the given people's live leave over days that is in view, one DayLabel per person and
// day, read in the grid's own transaction (tx) -- a reader that opened a connection of its own while the grid holds one
// would starve the pool under load. One read of the records and one of the same people's unit rows (PeopleLeave's
// pattern); a record out of view over any of its days is left out whole (the file's comment).
func (s *Service) DayLabels(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, view permission.View, people []uuid.UUID, days workweek.Range) ([]shifts.DayLabel, error) {
	if tenantID == uuid.Nil || !days.From.Valid() || !days.Through.Valid() || days.Through.Before(days.From) {
		return nil, ErrInvalid
	}
	ids := slices.Clone(people)
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	ids = slices.Compact(ids)
	if len(ids) == 0 {
		return nil, nil
	}
	q := s.queries(tx)
	rows, err := q.ListLivePeopleLeave(ctx, store.ListLivePeopleLeaveParams{
		TenantID: tenantID, EmployeeIds: ids, FromDay: pgDay(days.From), ThroughDay: pgDay(days.Through),
	})
	if err != nil {
		return nil, fmt.Errorf("leave: read the day labels: %w", err)
	}
	if len(rows) == 0 {
		return nil, nil
	}
	units, err := peopleUnits(ctx, q, tenantID, ids)
	if err != nil {
		return nil, fmt.Errorf("leave: read the day labels: %w", err)
	}
	var out []shifts.DayLabel
	for _, r := range rows {
		l, ok := labelOf[leaverules.Code(r.TypeCode)]
		if !ok {
			continue
		}
		from, through := dateOf(r.StartDate), dateOf(r.EndDate)
		if !s.viewShows(view, units[r.EmployeeID], from, through) {
			continue
		}
		for d := from; !d.After(through); d = d.AddDays(1) {
			if !days.Contains(d) {
				continue
			}
			out = append(out, shifts.DayLabel{EmployeeID: r.EmployeeID, Day: d, Kind: l.kind, Class: l.class, Annual: l.annual,
				Pending: stateFrom(r.BornStatus, r.Submitted, r.Approved, false, false) == statePending})
		}
	}
	return out, nil
}

// logLine is one row of the two log statements.
type logLine struct {
	entry    *uuid.UUID
	kind     string
	employee uuid.UUID
	name     string
	code     string
	day      workweek.Date
}

// EntryLabels is shifts.LogLabels: the label lines of the given parent entries -- each entry's marked lines, then its
// removed lines, by day -- the type named only for a record in view (the file's comment). One read of the lines and
// one of their people's unit rows, in the log's own transaction (tx; DayLabels' reason).
func (s *Service) EntryLabels(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, view permission.View, entries []uuid.UUID) ([]shifts.LogLabel, error) {
	if tenantID == uuid.Nil {
		return nil, ErrInvalid
	}
	if len(entries) == 0 {
		return nil, nil
	}
	out, err := s.entryLabels(ctx, s.queries(tx), tenantID, view, entries)
	if err != nil {
		return nil, fmt.Errorf("leave: read the plan log's labels: %w", err)
	}
	return out, nil
}

// entryLabels is EntryLabels' reads and its view rule.
func (s *Service) entryLabels(ctx context.Context, q *store.Queries, tenantID uuid.UUID, view permission.View, entries []uuid.UUID) ([]shifts.LogLabel, error) {
	marked, err := q.ListPlanLeaveMarkedInEntries(ctx, store.ListPlanLeaveMarkedInEntriesParams{TenantID: tenantID, EntryIds: entries})
	if err != nil {
		return nil, err
	}
	ended, err := q.ListPlanLeaveEndedInEntries(ctx, store.ListPlanLeaveEndedInEntriesParams{TenantID: tenantID, EntryIds: entries})
	if err != nil {
		return nil, err
	}
	lines := make([]logLine, 0, len(marked)+len(ended))
	for _, m := range marked {
		lines = append(lines, logLine{entry: m.PlanEntryID, kind: shifts.LogLabelMarked, employee: m.EmployeeID,
			name: m.EmployeeName, code: m.TypeCode, day: dateOf(m.StartDate)})
	}
	for _, e := range ended {
		lines = append(lines, logLine{entry: e.PlanEntryID, kind: shifts.LogLabelRemoved, employee: e.EmployeeID,
			name: e.EmployeeName, code: e.TypeCode, day: dateOf(e.StartDate)})
	}
	if len(lines) == 0 {
		return nil, nil
	}
	people := make([]uuid.UUID, 0, len(lines))
	for _, l := range lines {
		people = append(people, l.employee)
	}
	slices.SortFunc(people, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	units, err := peopleUnits(ctx, q, tenantID, slices.Compact(people))
	if err != nil {
		return nil, err
	}
	var out []shifts.LogLabel
	for _, l := range lines {
		if l.entry == nil {
			continue
		}
		ll := shifts.LogLabel{Entry: *l.entry, Kind: l.kind, Employee: l.name, Day: l.day}
		if g, ok := labelOf[leaverules.Code(l.code)]; ok && s.viewShows(view, units[l.employee], l.day, l.day) {
			ll.Label = g.kind
		}
		out = append(out, ll)
	}
	return out, nil
}

// viewShows is inView asked of a request's View instead of an actor (the plan log reads in a View): every Monday the
// days touch, its home venue (view.go's homeUnit) shown by the View. ActLeaveRead and the View agree: head office reads
// every venue, a branch manager the listed ones; a person with no unit row is head office's alone (Shows(uuid.Nil)).
func (s *Service) viewShows(view permission.View, rows []tenant.UnitAssignment, from, through workweek.Date) bool {
	if through.Before(from) {
		return false
	}
	for w := workweek.WeekOf(from); !w.Monday().After(through); w = w.Next() {
		if !view.Shows(s.home(rows, w.Monday())) {
			return false
		}
	}
	return true
}
