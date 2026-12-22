package shifts

// grid.go -- THE SHIFTS PAGE'S READS (M17-16; docs/plan/m17-ik.md M17-16, PAGES §A.2-§A.6, HR-REF §2.3, §2.7): the
// units the picker offers, one unit's week as the grid draws it, and the plan's log.
//
// THE SCOPE. The picker's units and the log's entries are filtered by the request's view INSIDE their statements
// (ListShiftUnitsInView, ListShiftLogEntries, ListShiftLogChildren, ListShiftLogWriters). The grid is read only for a
// unit the caller has already allowed (permission.Decide(ActShiftRead) on the unit's venue, the handler's first
// step); the view it is handed decides only what is drawn of a VISITOR whose home is outside it -- the name, the code
// and the home unit's name, never the position or a link to the person's card (permission.LimitedFields' three
// fields, HR-REF §1.2.11).
//
// THE ROWS ARE THE SERVER'S (HR-REF §2.3): the home staff is the dated unit history on the week's Monday (M17-08)
// intersected with the week's employment window (workweek.Employment.Employed -- employment dates, not "active",
// HR-REF §2.12/12); the visitors are the other people with a live row in this unit that week. Order: full_name, then
// id. A person's profile venue never decides membership (HR-REF §2.12/2).
//
// THE FIXED COLUMN IS THE UNIT'S SHARE (the card's hand-over from M17-13, chosen explicitly): UnitShare.Fixed -- the
// part of the person's weekly budget that lands on THIS unit, home first (shiftplan.Allocate) -- never
// Allocation.Budget, the person's whole obligation. A unit's row then always reads Planned = Fixed + Overtime, a
// footer's Fixed total is the unit's, and PA-04's two units read 1080 / 0 and 1800 / 180. Overtime is
// UnitShare.Overtime. A person with no contract has no Fixed and no Overtime ("—", PAGES §A.14/9) and adds nothing to
// either footer total.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/domain/shiftplan"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
)

// Option configures the service.
type Option func(*Service)

// WithLabels gives the grid its day labels (M17-23 binds the leave reader). Without it the grid draws no label.
func WithLabels(l Labels) Option {
	return func(s *Service) {
		if l != nil {
			s.labels = l
		}
	}
}

// WithLeave gives the write its leave half (M17-23: internal/domain/leave). Without it a label is refused
// (ErrNoLabels) and the slice arm ends no label.
func WithLeave(p LeavePlan) Option {
	return func(s *Service) {
		if p != nil {
			s.leave = p
		}
	}
}

// WithLogLabels gives the plan log its label lines (M17-23 choice 7). Without it the log draws none.
func WithLogLabels(l LogLabels) Option {
	return func(s *Service) {
		if l != nil {
			s.logLabels = l
		}
	}
}

// LogLabel is one label line of a parent entry (M17-23 choice 7): a label the entry wrote ("marked") or ended
// ("removed"), its person and its day. Label is the type only when the record is in the reader's view (M17-20's
// "a record's view": the record's day's Monday home unit, ActLeaveRead); "" otherwise -- the line then says only that
// a day label changed. The type is close to health data, so it is not shown outside the person's branch.
type LogLabel struct {
	Entry    uuid.UUID
	Kind     string
	Employee string
	Day      workweek.Date
	Label    LabelKind
}

// The label lines' kinds.
const (
	LogLabelMarked  = "marked"
	LogLabelRemoved = "removed"
)

// LogLabels is the consumer side of the plan log's label read (internal/domain/leave): the label lines of the given
// parent entries, for a reader whose view is view.
type LogLabels interface {
	// EntryLabels reads in the log's own transaction (tx): no second connection while the log holds one.
	EntryLabels(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, view permission.View, entries []uuid.UUID) ([]LogLabel, error)
}

// LabelKind is one of the six day labels the grid draws as a badge (PAGES §A.4; Ç4: the label is the leave
// record's planned state, M17-20...M17-23).
type LabelKind string

// The six labels.
const (
	LabelWeeklyOff LabelKind = "weekly_off"
	LabelAnnual    LabelKind = "annual"
	LabelUnpaid    LabelKind = "unpaid"
	LabelDayOff    LabelKind = "day_off"
	LabelSick      LabelKind = "sick"
	LabelMaternity LabelKind = "maternity"
)

// LabelKinds is the closed set, in the order the badges are listed.
func LabelKinds() []LabelKind {
	return []LabelKind{LabelWeeklyOff, LabelAnnual, LabelUnpaid, LabelDayOff, LabelSick, LabelMaternity}
}

// Known reports whether k is one of the six.
func (k LabelKind) Known() bool { return slices.Contains(LabelKinds(), k) }

// DayLabel is one label of one of a person's days, as M17-23's reader answers it: the kind the badge draws, and the
// class the arithmetic reads (the leave type's own field, M17-20 -- shiftplan knows only the two classes).
type DayLabel struct {
	EmployeeID uuid.UUID
	Day        workweek.Date
	Kind       LabelKind
	Class      shiftplan.MarkClass
	// Annual reports that the label is the annual leave type (shiftplan.Mark.Annual).
	Annual bool
	// Pending reports that the record still waits for a decision (the Work Hours badge's ⏳, M17-34); the Shifts page
	// does not read it.
	Pending bool
}

// Labels is the consumer side of M17-23's label read (CLAUDE.md §7: the interface is the consumer's). Until M17-23
// binds it the service has none and the grid draws no label; a template test draws with a fake.
type Labels interface {
	// DayLabels reads in the grid's own transaction (tx): no second connection while the grid holds one. It returns
	// only the records in view over all their days (M17-20's record view); the grid hands it only people drawn in full.
	DayLabels(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, view permission.View, people []uuid.UUID, days workweek.Range) ([]DayLabel, error)
}

// GridUnit is a unit the picker offers: the pair and its names.
type GridUnit struct {
	Unit
	Venue string
	// Department is "" for a venue's own unit.
	Department string
}

// ID is the unit's own row id -- the department when there is one, else the venue (Unit.Key): the Shifts page's
// ?unit= value. A venue id and a department id are rows of two tables and never one value.
func (u GridUnit) ID() uuid.UUID { return uuid.UUID(u.Key()) }

// Name is the unit as the page names it: "Venue" or "Venue · Department".
func (u GridUnit) Name() string {
	if u.Department == "" {
		return u.Venue
	}
	return u.Venue + " · " + u.Department
}

// Units is the picker's list: the business's units the view shows, ListPanelUnits' order, filtered in the statement.
func (s *Service) Units(ctx context.Context, tenantID uuid.UUID, view permission.View) ([]GridUnit, error) {
	if tenantID == uuid.Nil {
		return nil, ErrInvalid
	}
	var out []GridUnit
	err := s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := store.New(tx).ListShiftUnitsInView(ctx, store.ListShiftUnitsInViewParams{
			TenantID: tenantID, ScopeAll: view.All(), ScopeLocations: view.Locations(),
		})
		if err != nil {
			return err
		}
		out = make([]GridUnit, 0, len(rows))
		for _, r := range rows {
			u := GridUnit{Unit: Unit{LocationID: r.LocationID, DepartmentID: r.DepartmentID}, Venue: r.LocationName}
			if r.DepartmentName != nil {
				u.Department = *r.DepartmentName
			}
			out = append(out, u)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("shifts: read the units in view: %w", err)
	}
	return out, nil
}

// GridQuery is one unit's week as a request asks for it.
type GridQuery struct {
	TenantID uuid.UUID
	Unit     Unit
	Week     workweek.Week
	// View is the request's view: a visitor whose home venue it does not show is drawn with the three limited fields.
	View permission.View
	// CardView is the view the person card's own route reads (the header's branch for a branch manager, M17-04):
	// a row links the card only when its profile venue is in it, so the link never opens a 404.
	CardView permission.View
	// Split computes Fixed and Overtime (head office's grid; PAGES §A.10): it reads the drawn people's live rows at
	// every unit. False reads no other unit's row.
	Split bool
	// Divisor is the business's leave divisor (Ç7); below 1 it is workweek.DefaultLeaveDivisor.
	Divisor int
}

// GridDay is one cell.
type GridDay struct {
	Date workweek.Date
	// Label is the person's label of the day ("" none), whichever unit wrote it: a label is the person's, so every
	// unit's grid gets it (M17-23). The cell draws the unit's own slices first, the label only when the unit has
	// none (M17-23 choice 5: the unit's slices › the person's label › "Not planned").
	Label LabelKind
	// Shifts are the unit's live slices of the day, by start; a night slice is on the day it starts.
	Shifts []shiftplan.Shift
	// Minutes is the day's planned minutes in this unit.
	Minutes int64
}

// GridPerson is one row.
type GridPerson struct {
	ID   uuid.UUID
	Name string
	Code string
	// Position is "" when the person has none -- or when Limited.
	Position string
	// Visitor: the person's home unit that week is not this unit; HomeUnit names it ("" when the person has none, K-14).
	Visitor  bool
	HomeUnit string
	// Limited: a visitor whose home venue is outside the view -- name, code and home unit alone: no position, no card
	// link, no label and no contract figure (Contract is false).
	Limited bool
	// CardInView: the person's card opens for this view (its own scope reads the profile venue, M17-04).
	CardInView bool
	Days       [7]GridDay
	// Planned is the unit's planned minutes of the week; Shifts its live slices.
	Planned int64
	Shifts  int
	// Contract: the person has a weekly contract. Fixed and Overtime are this unit's share (Split only).
	Contract        bool
	Fixed, Overtime int64
}

// Grid is one unit's week.
type Grid struct {
	Unit GridUnit
	Week workweek.Week
	// Locked: the week's plan has locked (its Monday has begun in the business's zone, the server's clock);
	// NextLocked the next week's -- "Copy to next" measures the next week's lock (HR-REF §2.5).
	Locked, NextLocked bool
	People             []GridPerson
	Footer             shiftplan.Footer
	// DayMinutes is the per-day total row.
	DayMinutes [7]int64
	// FixedMinutes and OvertimeMinutes are the footer's totals of the contract split (Split only).
	FixedMinutes, OvertimeMinutes int64
	// Split is the query's: the Fixed and Overtime figures were computed.
	Split bool
}

// Grid reads one unit's week. The caller has already allowed the unit (the package comment); u names the unit as the
// picker's list did. A unit outside q.View is refused here too (belt and braces: the view is the one the caller
// allowed the unit by, so a unit it does not show is a caller's defect, never a read).
func (s *Service) Grid(ctx context.Context, q GridQuery, u GridUnit) (Grid, error) {
	if q.TenantID == uuid.Nil || q.Unit.LocationID == uuid.Nil || !q.Week.Monday().Valid() || !u.Is(q.Unit) ||
		!q.View.Shows(q.Unit.LocationID) {
		return Grid{}, ErrInvalid
	}
	g := Grid{Unit: u, Week: q.Week, Split: q.Split}
	key := q.Unit.Key()
	err := s.data.WithTenant(ctx, q.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		db := store.New(tx)
		clock, err := db.GetTenantClock(ctx, q.TenantID)
		if err != nil {
			return fmt.Errorf("read the business's zone: %w", err)
		}
		zone, err := time.LoadLocation(clock.Timezone)
		if err != nil {
			return fmt.Errorf("load the business's zone: %w", err)
		}
		now := s.now()
		g.Locked, g.NextLocked = q.Week.Locked(now, zone), q.Week.Next().Locked(now, zone)

		homes, err := homeUnits(ctx, db, q.TenantID, q.Week.Monday())
		if err != nil {
			return err
		}
		rows, err := db.ListLiveUnitShiftsInWeek(ctx, store.ListLiveUnitShiftsInWeekParams{
			TenantID: q.TenantID, LocationID: q.Unit.LocationID, DepartmentID: q.Unit.DepartmentID,
			Monday: pgDay(q.Week.Monday()), Sunday: pgDay(q.Week.Sunday()),
		})
		if err != nil {
			return fmt.Errorf("read the unit's week: %w", err)
		}
		withRows := map[uuid.UUID]bool{}
		for _, r := range rows {
			withRows[r.EmployeeID] = true
		}
		var ids []uuid.UUID
		for id, h := range homes {
			if h.Is(q.Unit) {
				ids = append(ids, id)
			}
		}
		for id := range withRows {
			if h, ok := homes[id]; !ok || !h.Is(q.Unit) {
				ids = append(ids, id)
			}
		}
		if len(ids) == 0 {
			return nil
		}
		people, err := db.ListShiftGridPeople(ctx, store.ListShiftGridPeopleParams{TenantID: q.TenantID, Ids: ids})
		if err != nil {
			return fmt.Errorf("read the grid's people: %w", err)
		}
		names, err := unitNames(ctx, db, q.TenantID)
		if err != nil {
			return err
		}
		drawn := make([]store.ListShiftGridPeopleRow, 0, len(people))
		for _, p := range people {
			h, hasHome := homes[p.ID]
			home := hasHome && h.Is(q.Unit)
			employment := workweek.Employment{Hire: dateOf(p.HireDate), Termination: dateOf(p.TerminationDate)}
			// The home staff is the dated unit INTERSECTED with the week's employment window; a person with a live
			// row in the unit is drawn whatever the window says (the write refuses a day outside it, M17-14).
			if home && !withRows[p.ID] && !employment.Employed(q.Week) {
				continue
			}
			drawn = append(drawn, p)
		}
		// A LIMITED VISITOR'S LABELS AND CONTRACT ARE NOT READ (the security review of M17-16): a label is the person's
		// leave and the split reads the contract and the leave days -- neither is among the three fields a view
		// outside the home venue may see (permission.LimitedFields). Their ids never reach the reader.
		full := make([]store.ListShiftGridPeopleRow, 0, len(drawn))
		for _, p := range drawn {
			if !limitedIn(q, homes, p.ID) {
				full = append(full, p)
			}
		}
		var labels []DayLabel
		if s.labels != nil && len(full) > 0 {
			fullIDs := make([]uuid.UUID, 0, len(full))
			for _, p := range full {
				fullIDs = append(fullIDs, p.ID)
			}
			if labels, err = s.labels.DayLabels(ctx, tx, q.TenantID, q.View, fullIDs, q.Week.Range()); err != nil {
				return fmt.Errorf("read the day labels: %w", err)
			}
		}
		var week map[uuid.UUID][]shiftplan.Planned
		if q.Split && len(full) > 0 {
			if week, err = peopleWeek(ctx, db, q.TenantID, full, q.Week); err != nil {
				return err
			}
		}
		g.People, err = gridRows(q, key, drawn, homes, names, rows, labels, week)
		return err
	})
	if err != nil {
		return Grid{}, fmt.Errorf("shifts: read the grid: %w", err)
	}
	units := make([]shiftplan.UnitWeek, 0, len(g.People))
	for _, p := range g.People {
		units = append(units, shiftplan.UnitWeek{Unit: key, PlannedMinutes: p.Planned, Shifts: p.Shifts})
		for i, d := range p.Days {
			g.DayMinutes[i] += d.Minutes
		}
		if q.Split && p.Contract {
			g.FixedMinutes += p.Fixed
			g.OvertimeMinutes += p.Overtime
		}
	}
	g.Footer = shiftplan.FooterOf(units)
	return g, nil
}

// limitedIn: the person is a visitor whose home venue is outside the view, or who has no home unit -- drawn by
// name, code and home unit alone (permission.LimitedFields), no label, no contract figure, no card link.
func limitedIn(q GridQuery, homes map[uuid.UUID]Unit, id uuid.UUID) bool {
	h, ok := homes[id]
	if ok && h.Is(q.Unit) {
		return false
	}
	return !ok || !q.View.Shows(h.LocationID)
}

// gridRows builds the rows over values already read: the drawn people in the statement's order, each with its seven
// cells, its unit figures and -- when q.Split -- its contract split.
func gridRows(q GridQuery, key [16]byte, drawn []store.ListShiftGridPeopleRow, homes map[uuid.UUID]Unit,
	names map[[16]byte]string, rows []store.ListLiveUnitShiftsInWeekRow, labels []DayLabel,
	week map[uuid.UUID][]shiftplan.Planned) ([]GridPerson, error) {
	days := q.Week.Days()
	index := map[workweek.Date]int{}
	for i, d := range days {
		index[d] = i
	}
	byPerson := map[uuid.UUID][]shiftplan.Planned{}
	for _, r := range rows {
		sh, err := shiftOf(r.StartTime, r.EndTime)
		if err != nil {
			return nil, fmt.Errorf("read the unit's week: %w", err)
		}
		byPerson[r.EmployeeID] = append(byPerson[r.EmployeeID], shiftplan.Planned{Day: dateOf(r.WorkDate), Shift: sh, Unit: key})
	}
	labelled := map[uuid.UUID][]DayLabel{}
	for _, l := range labels {
		labelled[l.EmployeeID] = append(labelled[l.EmployeeID], l)
	}
	out := make([]GridPerson, 0, len(drawn))
	for _, p := range drawn {
		h, hasHome := homes[p.ID]
		gp := GridPerson{ID: p.ID, Name: p.FullName, Visitor: !hasHome || !h.Is(q.Unit)}
		if p.EmployeeCode != nil {
			gp.Code = *p.EmployeeCode
		}
		if gp.Visitor && hasHome {
			gp.HomeUnit = names[h.Key()]
		}
		gp.Limited = limitedIn(q, homes, p.ID)
		if !gp.Limited {
			if p.PositionName != nil {
				gp.Position = *p.PositionName
			}
			gp.CardInView = p.LocationID != nil && q.CardView.Shows(*p.LocationID)
		}
		for i, d := range days {
			gp.Days[i].Date = d
		}
		var marks []shiftplan.Mark
		for _, l := range labelled[p.ID] {
			i, ok := index[l.Day]
			// A limited row draws no label even if a reader answered one (the reader was not asked for it).
			if !ok || !l.Kind.Known() || gp.Limited {
				continue
			}
			gp.Days[i].Label = l.Kind
			marks = append(marks, shiftplan.Mark{Day: l.Day, Class: l.Class, Annual: l.Annual})
		}
		mine := byPerson[p.ID]
		for _, sl := range mine {
			i, ok := index[sl.Day]
			if !ok {
				return nil, errors.New("shifts: read the unit's week: a row outside the week")
			}
			gp.Days[i].Shifts = append(gp.Days[i].Shifts, sl.Shift)
			gp.Days[i].Minutes += sl.Minutes()
		}
		planned, err := shiftplan.PlannedDays(mine, nil, q.Week.Range())
		if err != nil {
			return nil, fmt.Errorf("lay out the unit's days: %w", err)
		}
		uw := shiftplan.Summarize(planned).Of(key)
		gp.Planned, gp.Shifts = uw.PlannedMinutes, uw.Shifts
		contract, err := contractOf(p.FixedHours, p.StandardHoursPerDay)
		if err != nil {
			return nil, err
		}
		gp.Contract = !gp.Limited && contract.Weekly > 0
		if q.Split && gp.Contract {
			all, err := shiftplan.PlannedDays(week[p.ID], marks, q.Week.Range())
			if err != nil {
				return nil, fmt.Errorf("lay out the person's week: %w", err)
			}
			var home [16]byte
			if hasHome {
				home = h.Key()
			}
			a := shiftplan.Allocate(contract, q.Divisor, home, shiftplan.Summarize(all))
			for _, share := range a.Units {
				if share.Unit == key {
					gp.Fixed, gp.Overtime = share.Fixed, share.Overtime
				}
			}
		}
		out = append(out, gp)
	}
	return out, nil
}

// homeUnits is every person's dated unit on monday, read in the grid's own transaction and resolved by M17-08's one
// resolver over rows (tenant.ResolveUnits -- the rule Staff.WeekUnits applies; read here so the rows and the plan are
// one snapshot).
func homeUnits(ctx context.Context, db *store.Queries, tenantID uuid.UUID, monday workweek.Date) (map[uuid.UUID]Unit, error) {
	rows, err := db.ListEmployeeUnitAssignmentsUpTo(ctx, store.ListEmployeeUnitAssignmentsUpToParams{TenantID: tenantID, AsOf: pgDay(monday)})
	if err != nil {
		return nil, fmt.Errorf("read the unit history: %w", err)
	}
	history := make([]tenant.UnitAssignment, 0, len(rows))
	for _, r := range rows {
		history = append(history, tenant.UnitAssignment{ID: r.ID, EmployeeID: r.EmployeeID,
			Unit: tenant.Unit{LocationID: r.LocationID, DepartmentID: r.DepartmentID}, EffectiveFrom: dateOf(r.EffectiveFrom),
			CreatedAt: r.CreatedAt})
	}
	resolved := tenant.ResolveUnits(history, monday)
	out := make(map[uuid.UUID]Unit, len(resolved))
	for id, a := range resolved {
		out[id] = Unit{LocationID: a.LocationID, DepartmentID: a.DepartmentID}
	}
	return out, nil
}

// unitNames names every unit of the business by its key: a visitor's home unit is drawn by name even when it is
// outside the view (one of the three limited fields). ListPanelUnits is the unfiltered list; nothing else of it is
// drawn.
func unitNames(ctx context.Context, db *store.Queries, tenantID uuid.UUID) (map[[16]byte]string, error) {
	rows, err := db.ListPanelUnits(ctx, tenantID)
	if err != nil {
		return nil, fmt.Errorf("read the unit names: %w", err)
	}
	out := make(map[[16]byte]string, len(rows))
	for _, r := range rows {
		u := GridUnit{Unit: Unit{LocationID: r.LocationID, DepartmentID: r.DepartmentID}, Venue: r.LocationName}
		if r.DepartmentName != nil {
			u.Department = *r.DepartmentName
		}
		out[u.Key()] = u.Name()
	}
	return out, nil
}

// peopleWeek is the drawn people's live rows of the week at every unit, keyed by person: the split's input.
func peopleWeek(ctx context.Context, db *store.Queries, tenantID uuid.UUID, drawn []store.ListShiftGridPeopleRow, w workweek.Week) (map[uuid.UUID][]shiftplan.Planned, error) {
	ids := make([]uuid.UUID, 0, len(drawn))
	for _, p := range drawn {
		ids = append(ids, p.ID)
	}
	rows, err := db.ListLivePeopleShiftsInWeek(ctx, store.ListLivePeopleShiftsInWeekParams{
		TenantID: tenantID, EmployeeIds: ids, Monday: pgDay(w.Monday()), Sunday: pgDay(w.Sunday()),
	})
	if err != nil {
		return nil, fmt.Errorf("read the people's week: %w", err)
	}
	out := map[uuid.UUID][]shiftplan.Planned{}
	for _, r := range rows {
		sh, err := shiftOf(r.StartTime, r.EndTime)
		if err != nil {
			return nil, fmt.Errorf("read the people's week: %w", err)
		}
		u := Unit{LocationID: r.LocationID, DepartmentID: r.DepartmentID}
		out[r.EmployeeID] = append(out[r.EmployeeID], shiftplan.Planned{Day: dateOf(r.WorkDate), Shift: sh, Unit: u.Key()})
	}
	return out, nil
}

// errNotAContract: a stored contract value the arithmetic cannot read (00124 holds it to numeric; a value that is not
// one is a defect, never a zero contract).
var errNotAContract = errors.New("shifts: a contract value is not a number of hours")

// contractOf reads the two contract columns (numeric::text) without a float.
func contractOf(weekly, day string) (workweek.Contract, error) {
	var c workweek.Contract
	var err error
	if c.Weekly, err = workweek.ParseCentiHours(weekly); err != nil {
		return workweek.Contract{}, errNotAContract
	}
	if day != "" {
		if c.StandardDay, err = workweek.ParseCentiHours(day); err != nil {
			return workweek.Contract{}, errNotAContract
		}
	}
	return c, nil
}

// LogLimit is how many parent entries the log shows by default (HR-REF §2.11: the last 100).
const LogLimit = 100

// The log's parent kinds (00142's shift_log_kind_known): the "Type" filter's closed set.
const (
	LogReplaceDays   = "replace_days"
	LogCopyWeek      = "copy_week"
	LogApplyTemplate = "apply_template"
)

// LogKinds is the closed set of parent kinds.
func LogKinds() []string { return []string{LogReplaceDays, LogCopyWeek, LogApplyTemplate} }

// LogFilter is the log view's filters (HR-REF §2.11): the range [From, Until), the writer and the kind.
type LogFilter struct {
	View        permission.View
	From, Until time.Time
	// Writer is nil for every writer.
	Writer *uuid.UUID
	// Kind is "" for every kind, else one of LogKinds.
	Kind string
}

// LogChild is what one child names: the person, the day and the times.
type LogChild struct {
	Kind     string
	Employee string
	Day      workweek.Date
	shiftplan.Shift
}

// LogEntry is one parent entry and its children.
type LogEntry struct {
	ID               uuid.UUID
	Kind             string
	Unit             string
	Writer           string
	At               time.Time
	Created, Removed int
	Children         []LogChild
	// Labels are the entry's label lines (M17-23 choice 7), marked before removed, by day.
	Labels []LogLabel
}

// LogWriter is one choice of the "User" filter: a name, never an address.
type LogWriter struct {
	ID   uuid.UUID
	Name string
}

// Log reads the plan's log in the view: the newest LogLimit parent entries that pass the filter, their children, and
// the writers the filter offers.
func (s *Service) Log(ctx context.Context, tenantID uuid.UUID, f LogFilter) ([]LogEntry, []LogWriter, error) {
	if tenantID == uuid.Nil || !f.Until.After(f.From) || (f.Kind != "" && !slices.Contains(LogKinds(), f.Kind)) ||
		(f.Writer != nil && *f.Writer == uuid.Nil) {
		return nil, nil, ErrInvalid
	}
	var entries []LogEntry
	var writers []LogWriter
	err := s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		db := store.New(tx)
		var kind *string
		if f.Kind != "" {
			kind = &f.Kind
		}
		rows, err := db.ListShiftLogEntries(ctx, store.ListShiftLogEntriesParams{
			TenantID: tenantID, ScopeAll: f.View.All(), ScopeLocations: f.View.Locations(),
			FromAt: f.From, UntilAt: f.Until, CreatedBy: f.Writer, Kind: kind, MaxEntries: LogLimit,
		})
		if err != nil {
			return fmt.Errorf("read the entries: %w", err)
		}
		at := map[uuid.UUID]int{}
		parents := make([]uuid.UUID, 0, len(rows))
		for _, r := range rows {
			u := GridUnit{Venue: r.LocationName}
			if r.DepartmentName != nil {
				u.Department = *r.DepartmentName
			}
			at[r.ID] = len(entries)
			parents = append(parents, r.ID)
			entries = append(entries, LogEntry{ID: r.ID, Kind: r.Kind, Unit: u.Name(), Writer: r.CreatedByName,
				At: r.CreatedAt, Created: int(r.CreatedCount), Removed: int(r.RemovedCount)})
		}
		if len(parents) > 0 {
			children, err := db.ListShiftLogChildren(ctx, store.ListShiftLogChildrenParams{
				TenantID: tenantID, ParentIds: parents, ScopeAll: f.View.All(), ScopeLocations: f.View.Locations(),
			})
			if err != nil {
				return fmt.Errorf("read the children: %w", err)
			}
			for _, c := range children {
				if c.ParentID == nil {
					continue
				}
				i, ok := at[*c.ParentID]
				if !ok {
					continue
				}
				sh, err := shiftOf(c.StartTime, c.EndTime)
				if err != nil {
					return fmt.Errorf("read the children: %w", err)
				}
				entries[i].Children = append(entries[i].Children, LogChild{Kind: c.Kind, Employee: c.EmployeeName, Day: dateOf(c.WorkDate), Shift: sh})
			}
		}
		if len(parents) > 0 && s.logLabels != nil {
			labels, err := s.logLabels.EntryLabels(ctx, tx, tenantID, f.View, parents)
			if err != nil {
				return fmt.Errorf("read the label lines: %w", err)
			}
			for _, l := range labels {
				if i, ok := at[l.Entry]; ok {
					entries[i].Labels = append(entries[i].Labels, l)
				}
			}
		}
		ws, err := db.ListShiftLogWriters(ctx, store.ListShiftLogWritersParams{
			TenantID: tenantID, ScopeAll: f.View.All(), ScopeLocations: f.View.Locations(),
		})
		if err != nil {
			return fmt.Errorf("read the writers: %w", err)
		}
		for _, w := range ws {
			writers = append(writers, LogWriter{ID: w.ID, Name: w.FullName})
		}
		return nil
	})
	if err != nil {
		return nil, nil, fmt.Errorf("shifts: read the log: %w", err)
	}
	return entries, writers, nil
}

// Today is the business's calendar day at the server's clock, and the business's zone: the page's "This Week", and
// the log's default range.
func (s *Service) Today(ctx context.Context, tenantID uuid.UUID) (workweek.Date, *time.Location, error) {
	if tenantID == uuid.Nil {
		return workweek.Date{}, nil, ErrInvalid
	}
	var zone *time.Location
	err := s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		clock, err := store.New(tx).GetTenantClock(ctx, tenantID)
		if err != nil {
			return err
		}
		zone, err = time.LoadLocation(clock.Timezone)
		return err
	})
	if err != nil {
		return workweek.Date{}, nil, fmt.Errorf("shifts: read the business's day: %w", err)
	}
	return workweek.DateIn(s.now(), zone), zone, nil
}
