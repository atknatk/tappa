package handler

// workhours.go -- THE WORK HOURS PAGE (M17-34; docs/plan/m17-ik.md M17-34, PAGES §B.2-§B.6, §B.10-§B.14): one unit's ISO
// week of worked hours as the server counts them, read only, and head office's week lock (internal/domain/worklock).
//
// THE PARITY SWITCH (FD-1). The page exists only for a business the parity release switch is on for: while it is off
// every route here answers the router's own 404 (http.NotFound, the bytes an unrouted /admin path answers) and the tab
// is not drawn, so a business without the switch gets the panel it had before this card, byte for byte. That is why
// the section is a pages.SwitchSections row and not a PanelSections one.
//
// THE SCOPE (M17-04) is the Shifts page's: the picker lists the units of the member's scope (shifts.Service.Units, the
// scope inside the statement), a ?unit= outside that list and a unit that does not exist get the same 404, and the
// chosen unit is asked of the matrix again (ActWorkHours on its venue) before the grid is read. The grid's own gate
// and punch set are the reader's (internal/domain/workhours, grid.go's file comment).
//
// THE LOCK is head office's (ActWeekLock): a Lock / Locked button in the toolbar (aria-pressed); Lock opens a
// confirmation that draws worklock's pre-lock list, Locked unlocks in one step (PAGES §B.6). A branch manager is drawn
// no button -- the page-level band says the week's state (FD-15). In a locked week the band says the late count (FD-4).
//
// EVERY FIGURE IS THE SERVER'S (choice 16): the rows come sorted from the reader (choice 12: Total descending, the name,
// the id -- internal/domain/workhours/grid's one sort) and are drawn in that order, the footer is the reader's sums;
// the page loads no script unless the day modal is wired (M17-35, workhoursday.go): then a cell is a button and the
// page loads the one script that opens the modal.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/domain/shiftplan"
	"github.com/atknatk/tappa/internal/domain/shifts"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/worklock"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/httpx"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/web/templates/pages"
)

// The Work Hours page's routes.
var (
	workHoursHref       = mustSectionHref(pages.TabWorkHours)
	workHoursUnitHref   = workHoursHref + "/unit"
	workHoursLockHref   = workHoursHref + "/lock"
	workHoursUnlockHref = workHoursHref + "/unlock"
	// workHoursColumnsHref is head office's column menu (M17-39 choice 5): one's own display preference.
	workHoursColumnsHref = workHoursHref + "/columns"
)

// The column menu's names (M17-39 choice 5): the stored preference's keys (adminauth.PrefWorkHoursColumns) and the
// menu's checkbox names.
const (
	workHoursColumnFixed      = "fixed_hours"
	workHoursColumnOvertime   = "overtime"
	workHoursColumnPlanned    = "planned_hours"
	workHoursColumnDifference = "difference"
)

// panelWorkHoursGrid is the slice of workhours.Service the page reads.
type panelWorkHoursGrid interface {
	Grid(ctx context.Context, q workhours.GridQuery) (workhours.Grid, error)
}

// panelWorkHoursUnits is the slice of shifts.Service the page's picker and week read (the Shifts page's reader: one
// definition of a unit of the scope).
type panelWorkHoursUnits interface {
	Units(ctx context.Context, tenantID uuid.UUID, view permission.View) ([]shifts.GridUnit, error)
	Today(ctx context.Context, tenantID uuid.UUID) (workweek.Date, *time.Location, error)
}

// panelWeekLock is the slice of worklock.Service the page writes and reads through.
type panelWeekLock interface {
	Lock(ctx context.Context, actor worklock.Actor, unit tenant.Unit, week workweek.Week) (worklock.State, error)
	Unlock(ctx context.Context, actor worklock.Actor, unit tenant.Unit, week workweek.Week) (worklock.State, error)
	PreLock(ctx context.Context, tenantID uuid.UUID, unit tenant.Unit, week workweek.Week) (worklock.Open, error)
}

// WorkHoursDeps is what the Work Hours page needs. Grid, Units and On are required for the page to exist; Lock is
// optional (nil: no lock button, and the lock routes answer 404). Day is the day modal's reader (M17-35; nil: a cell
// is not a button and the modal's routes answer 404); Leave and Voidable are its leave section and its bins (nil: not
// drawn).
type WorkHoursDeps struct {
	Grid     panelWorkHoursGrid
	Units    panelWorkHoursUnits
	Lock     panelWeekLock
	Day      panelWorkDay
	Leave    panelWorkDayLeave
	Voidable panelVoidable
	// Manual is the day modal's manual dialog and the suggestion's Accept (M17-30, internal/domain/manual); nil: not
	// drawn and the routes answer 404.
	Manual panelWorkDayManual
	// Reviews is the day modal's Approve and Reject (M17-30, internal/domain/review); nil: not drawn, 404.
	Reviews panelWorkDayReviews
	// UnknownPerson is the day reader's answer for a person outside the unit's week row set: the page's one 404.
	UnknownPerson error
	// On is the parity release switch (FD-1): whether the business reads hours through parity.
	On func(tenantID uuid.UUID) bool
	// Export is the unit export's reader (M17-36); nil: the export route answers 404.
	Export panelWorkHoursExport
	// TooMany is the reader's refusal of a range past the read cap: no file is made (M17-36 choice 7).
	TooMany error
	// Person is the person card's work days reader (M17-36 choice 9); nil: the card draws no Work hours section and the
	// person's two files answer 404.
	Person panelWorkHoursPerson
	// Invalid is the reader's refusal of a unit outside the query's view (or a read without a unit or a week). The
	// handler has already allowed the unit, so the reader refusing it is answered as a unit that is not there -- the
	// same 404 body. nil: no error is read that way.
	Invalid error
	// Now is the clock the Fixed Hours and Overtime ask carries (T5's instant); nil is time.Now.
	Now func() time.Time
}

// workHoursDeps is the panel's copy, with the nil interfaces normalised.
type workHoursDeps struct {
	grid          panelWorkHoursGrid
	units         panelWorkHoursUnits
	lock          panelWeekLock
	export        panelWorkHoursExport
	person        panelWorkHoursPerson
	day           panelWorkDay
	leave         panelWorkDayLeave
	voidable      panelVoidable
	manual        panelWorkDayManual
	reviews       panelWorkDayReviews
	on            func(uuid.UUID) bool
	invalid       error
	unknownPerson error
	tooMany       error
	now           func() time.Time
}

// WorkHours gives the panel the Work Hours page (M17-34). Without it -- or without its grid, its units or its switch --
// the tab is not drawn and every route answers 404.
func WorkHours(d WorkHoursDeps) AdminAuthOption {
	return func(a *AdminAuth) {
		w := workHoursDeps{on: d.On, invalid: d.Invalid, unknownPerson: d.UnknownPerson, tooMany: d.TooMany, now: d.Now}
		if !isNil(d.Person) {
			w.person = d.Person
		}
		if !isNil(d.Export) {
			w.export = d.Export
		}
		if !isNil(d.Grid) {
			w.grid = d.Grid
		}
		if !isNil(d.Units) {
			w.units = d.Units
		}
		if !isNil(d.Lock) {
			w.lock = d.Lock
		}
		if !isNil(d.Day) {
			w.day = d.Day
		}
		if !isNil(d.Leave) {
			w.leave = d.Leave
		}
		if !isNil(d.Voidable) {
			w.voidable = d.Voidable
		}
		if !isNil(d.Manual) {
			w.manual = d.Manual
		}
		if !isNil(d.Reviews) {
			w.reviews = d.Reviews
		}
		a.workHours = w
	}
}

// workHoursOn reports whether the page exists for the business: the reader is wired and the switch is on.
func (a *AdminAuth) workHoursOn(tenantID uuid.UUID) bool {
	d := a.workHours
	return d.grid != nil && d.units != nil && d.on != nil && d.on(tenantID)
}

var (
	// problemWorkHoursUnit is the ONE answer to a unit outside the scope and a unit that is not there.
	problemWorkHoursUnit = pages.ProblemView{
		Title:   "This unit is not available",
		Message: "It is not one of the units you can open here, or it is no longer there. Nothing was changed.",
		Hint:    "Choose a unit from the list on the Work Hours page.",
	}
	problemWorkHoursWeek = pages.ProblemView{
		Title:   "That week could not be read",
		Message: "The week must be a date in the form YYYY-MM-DD between 2000 and 2099. Nothing was changed.",
		Hint:    "Use the week buttons on the Work Hours page.",
	}
	problemWeekLockUnavailable = pages.ProblemView{
		Title:   "Locking a week is not available yet",
		Message: "This business cannot lock a week right now. Nothing was locked.",
		Hint:    "Try again later.",
	}
	// problemWeekLockConnected: a connected business's weeks are locked by its connected system (M17-47 choice 6); the
	// page draws no Lock press there, so only a form posted by hand reaches it.
	problemWeekLockConnected = pages.ProblemView{
		Title:   "Not locked",
		Message: "This business's weeks are locked by its connected system. Nothing was changed.",
		Hint:    "Lock the week from the connected system.",
	}
	// problemWeekLockedByConnected: the connected system's lock, while the business is connected (M17-47 choice 5).
	problemWeekLockedByConnected = pages.ProblemView{
		Title:   "Not unlocked",
		Message: "This week was locked by the connected system. Nothing was changed.",
		Hint:    weekHintConnected,
	}
)

// workHoursURL is the page's address for a unit's week.
func workHoursURL(unit uuid.UUID, week workweek.Week) string {
	return unitWeekURL(workHoursHref, unit, week)
}

// workHoursSection draws the page.
func (a *AdminAuth) workHoursSection(w http.ResponseWriter, r *http.Request) {
	id := httpx.AdminOf(r)
	if !a.workHoursOn(id.TenantID()) {
		http.NotFound(w, r)
		return
	}
	scope, err := shiftsScope(id)
	if err != nil {
		a.log.Error("panel: could not decide the work hours' scope", "err", err)
		a.renderProblem(w, r, http.StatusServiceUnavailable, problemPanelUnavailable)
		return
	}
	cardView, ok := a.viewOrUnavailable(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	var asked workweek.Date
	if raw := q.Get("week"); raw != "" {
		if asked, ok = shiftsDate(raw); !ok {
			a.renderProblem(w, r, http.StatusBadRequest, problemWorkHoursWeek)
			return
		}
	}
	units, unitsErr := a.workHours.units.Units(r.Context(), id.TenantID(), scope)
	var unit shifts.GridUnit
	selected := false
	if unitsErr == nil {
		if raw := q.Get("unit"); raw != "" {
			u, found := shiftsUnitOf(units, raw)
			if !found {
				a.renderProblem(w, r, http.StatusNotFound, problemWorkHoursUnit)
				return
			}
			unit, selected = u, true
		} else if u, found := a.storedPanelUnit(r, id, units, adminauth.PrefWorkHoursUnit); found {
			unit, selected = u, true
		}
	}
	actor := reviewActor(id.Admin)
	target := permission.Target{Locations: []uuid.UUID{unit.LocationID}}
	if selected && !permission.Decide(actor, permission.ActWorkHours, target).Allow {
		a.renderProblem(w, r, http.StatusNotFound, problemWorkHoursUnit)
		return
	}

	v := pages.WorkHoursView{PanelChrome: a.chrome(r, pages.TabWorkHours)}
	workHoursTitle(&v.PanelChrome)
	v.Picker = pages.ShiftsPicker{Action: workHoursUnitHref, Open: !selected}
	if !asked.Zero() {
		v.Picker.Week = workweek.WeekOf(asked).Monday().String()
	}
	for _, u := range units {
		shiftsPickerAdd(&v.Picker, u, selected && u.Is(unit.Unit))
	}
	// M17-55 (U9): the connection mark, read before any branch so the sentence is under the toolbar whatever the
	// board draws; a failed read is the page's own failure, never a guess.
	connected, ok := a.businessConnected(r, id.TenantID())
	if !ok {
		v.Failed, v.RetryHref = true, r.URL.RequestURI()
		a.renderPanel(w, r, http.StatusServiceUnavailable, v.PanelChrome, pages.AdminWorkHours(v))
		return
	}
	v.Connected = connected
	if unitsErr != nil {
		a.log.Error("panel: could not read the work hours' units", "err", unitsErr)
		v.Failed, v.RetryHref = true, r.URL.RequestURI()
		a.renderPanel(w, r, http.StatusServiceUnavailable, v.PanelChrome, pages.AdminWorkHours(v))
		return
	}
	if !selected {
		a.renderPanel(w, r, http.StatusOK, v.PanelChrome, pages.AdminWorkHours(v))
		return
	}
	today, zone, err := a.workHours.units.Today(r.Context(), id.TenantID())
	if err != nil {
		a.log.Error("panel: could not read the business's day for the work hours", "err", err)
		v.Failed, v.RetryHref = true, r.URL.RequestURI()
		a.renderPanel(w, r, http.StatusServiceUnavailable, v.PanelChrome, pages.AdminWorkHours(v))
		return
	}
	week := workweek.WeekOf(today)
	if !asked.Zero() {
		week = workweek.WeekOf(asked)
	}
	v.Selected, v.UnitName = true, unit.Name()
	if a.workHours.export != nil {
		// The Week / Custom switch exists with the export (M17-36 choice 7). A free range is exported, never drawn: no
		// grid read, no lock, the dates this week by default.
		v.Mode = pages.WorkHoursMode{
			WeekHref: workHoursURL(unit.ID(), week), CustomHref: workHoursURL(unit.ID(), week) + "&mode=custom",
			ExportHref: workHoursExportURL(unit.ID(), week.Range()),
		}
		if q.Get("mode") == "custom" {
			v.Mode = pages.WorkHoursMode{Custom: true, WeekHref: v.Mode.WeekHref, CustomHref: v.Mode.CustomHref,
				Action: workHoursExportHref, Unit: unit.ID().String(), From: week.Monday().String(), To: week.Sunday().String()}
			a.renderPanel(w, r, http.StatusOK, v.PanelChrome, pages.AdminWorkHours(v))
			return
		}
	}
	v.Week = weekNavAt(workHoursHref, unit.ID(), week, workweek.WeekOf(today))
	// The member's columns (choice 5): a hidden column's group is not asked for, so it is not computed. Difference
	// needs Planned Hours' read, so either of the two asks for the plan.
	chosen := a.workHoursChosen(r, id, scope)
	var overtimeAsk *workhours.OvertimeAsk
	if chosen.overtimeGroup() {
		overtimeAsk = a.workHoursOvertimeAsk()
	}
	g, err := a.workHours.grid.Grid(r.Context(), workhours.GridQuery{
		TenantID: id.TenantID(), Unit: tenant.Unit{LocationID: unit.LocationID, DepartmentID: unit.DepartmentID},
		Week: week, View: scope, CardView: cardView, Overtime: overtimeAsk, Planned: chosen.planGroup(),
	})
	if err != nil && a.workHours.invalid != nil && errors.Is(err, a.workHours.invalid) {
		a.log.Error("panel: the work hours reader refused a unit the page allowed", "err", err)
		a.renderProblem(w, r, http.StatusNotFound, problemWorkHoursUnit)
		return
	}
	if err != nil {
		a.log.Error("panel: could not read the work hours", "err", err)
		v.Failed, v.RetryHref = true, r.URL.RequestURI()
		a.renderPanel(w, r, http.StatusServiceUnavailable, v.PanelChrome, pages.AdminWorkHours(v))
		return
	}
	shape := workHoursShapeOf(g, chosen)
	var open dayOpener
	if a.workHours.day != nil {
		open = workDayOpener(unit.ID(), week, shape)
	}
	workHoursFill(&v, g, week, open, shape)
	if a.columns != nil && scope.All() {
		v.Columns.Menu = &pages.WorkHoursMenu{Action: workHoursColumnsHref, Unit: unit.ID().String(),
			Week: week.Monday().String(), Checked: chosen.shown()}
	}
	canLock := a.workHours.lock != nil && permission.Decide(actor, permission.ActWeekLock, target).Allow
	v.Lock = workHoursLockOf(g.Lock, !permission.HeadOffice(actor), canLock, unit.ID(), week, zone)
	if v.DayModal {
		a.renderScripted(w, r, http.StatusOK, v.PanelChrome, pages.AdminWorkHours(v))
		return
	}
	a.renderPanel(w, r, http.StatusOK, v.PanelChrome, pages.AdminWorkHours(v))
}

// workHoursOvertimeAsk asks the grid for its Fixed Hours and Overtime (M17-39) -- the page's, the day modal's and the
// export's one ask, so a refreshed row keeps the page's columns. Every view is handed it: a branch's Fixed and
// Overtime are head office's one figure (T6 (a), T9 (a); the grid's weekOvertime).
func (a *AdminAuth) workHoursOvertimeAsk() *workhours.OvertimeAsk {
	now := time.Now
	if a.workHours.now != nil {
		now = a.workHours.now
	}
	// T5 moves only the "week not over" hint; Fixed is the week's obligation either way.
	return &workhours.OvertimeAsk{
		WeekOver: workweek.WeekOverSundayBusinessDay, // T5 (b): the person's Sunday business day.
		Now:      now(),
	}
}

// The Fixed Hours and Overtime headers' hints (M17-39 choice 7). Fixed Hours names the rule its figure follows: the
// business's holiday credit switch, as the columns' own credit read found it (Grid.HolidayCredit).
const (
	workHoursFixedTipHolidays = "Weekly contract, less approved leave and paid public holidays. Home unit only."
	workHoursFixedTip         = "Weekly contract, less approved leave. Home unit only."
	workHoursOvertimeTip      = "Weekly, before netting: this unit's hours less Fixed Hours, and every hour a visitor works here. The month is netted on the Overtime page."
	workHoursOvertimeUnread   = "This month holds too many records to count Fixed Hours and Overtime, so neither column is drawn. The hours below are complete."
	// workHoursNotComputed is a cell of a person whose lock snapshot predates the column (T8 (a); M17-39 choice 6): the
	// week was locked before the figure was kept, and the live figure is not drawn in its place (ADR 0053 §2.2).
	workHoursNotComputed = "Not computed when the week was locked"
)

// workHoursColumnsOf is the four columns as shape draws them, with the two hints and the unread month's line.
func workHoursColumnsOf(g workhours.Grid, shape workHoursShape) pages.WorkHoursColumns {
	c := pages.WorkHoursColumns{Shown: shape.shown(), FixedTip: workHoursFixedTip, OvertimeTip: workHoursOvertimeTip}
	if g.HolidayCredit {
		c.FixedTip = workHoursFixedTipHolidays
	}
	if g.Overtime == workhours.OvertimeTooMany {
		c.Unread = workHoursOvertimeUnread
	}
	return c
}

// workHoursShape is the columns a page drew (M17-39): Fixed Hours and Overtime (one read), Planned Hours and Difference
// (one read). The day modal carries it (?columns=, ?planned=, as zebra is) so a refreshed row and footer keep the
// page's cells whatever the read after a write found; a group the page drew none of is not asked for.
type workHoursShape struct{ fixed, overtime, planned, difference bool }

// workHoursAllColumns is every column: head office's default (nothing stored, a failed read, a panel without
// preferences). A branch's set is not this one (workHoursBranchColumns).
var workHoursAllColumns = workHoursShape{fixed: true, overtime: true, planned: true, difference: true}

// workHoursBranchColumns is a branch's fixed set (T16 (a)): Total, Fixed Hours and Overtime, no menu, no Planned and
// no Difference.
var workHoursBranchColumns = workHoursShape{fixed: true, overtime: true}

func (s workHoursShape) overtimeGroup() bool { return s.fixed || s.overtime }
func (s workHoursShape) planGroup() bool     { return s.planned || s.difference }

func (s workHoursShape) shown() pages.WorkHoursShown {
	return pages.WorkHoursShown{Fixed: s.fixed, Overtime: s.overtime, Planned: s.planned, Difference: s.difference}
}

// workHoursShapeOf is what the page draws: a column the member chose and the grid read.
func workHoursShapeOf(g workhours.Grid, chosen workHoursShape) workHoursShape {
	read := g.Overtime == workhours.OvertimeRead
	return workHoursShape{fixed: chosen.fixed && read, overtime: chosen.overtime && read,
		planned: chosen.planned && g.Planned, difference: chosen.difference && g.Planned}
}

// The shape's two modal parameters: "1" both columns of a group, a column's name for one alone, "" neither.
func (s workHoursShape) columnsValue() string {
	return workHoursPair(s.fixed, s.overtime, workHoursColumnFixed, workHoursColumnOvertime)
}

func (s workHoursShape) plannedValue() string {
	return workHoursPair(s.planned, s.difference, workHoursColumnPlanned, workHoursColumnDifference)
}

func workHoursPair(a, b bool, aName, bName string) string {
	switch {
	case a && b:
		return "1"
	case a:
		return aName
	case b:
		return bName
	}
	return ""
}

// workHoursShapeFrom reads the modal's two parameters; a value it does not know is neither column.
func workHoursShapeFrom(columns, planned string) workHoursShape {
	return workHoursShape{
		fixed: columns == "1" || columns == workHoursColumnFixed, overtime: columns == "1" || columns == workHoursColumnOvertime,
		planned: planned == "1" || planned == workHoursColumnPlanned, difference: planned == "1" || planned == workHoursColumnDifference,
	}
}

// workHoursChosen is the member's columns (choice 5): head office's stored menu, every column it did not turn off; a
// read that fails, or a panel without preferences, is every column. A branch's view has no menu: its set is T16 (a)'s
// Fixed and Overtime (head office's figure, T6 (a), T9 (a)), and no plan read -- the handler's guard beside the
// reader's own (weekPlanned reads nothing outside View.All).
func (a *AdminAuth) workHoursChosen(r *http.Request, id httpx.AdminIdentity, scope permission.View) workHoursShape {
	if !scope.All() {
		return workHoursBranchColumns
	}
	if a.columns == nil {
		return workHoursAllColumns
	}
	cols, err := a.columns.Columns(r.Context(), id.Admin, adminauth.PrefWorkHoursColumns)
	if err != nil {
		a.log.Error("panel: could not read the work hours' columns", "class", logErrClass(err))
		return workHoursAllColumns
	}
	shown := func(k string) bool {
		on, set := cols[k]
		return !set || on
	}
	return workHoursShape{fixed: shown(workHoursColumnFixed), overtime: shown(workHoursColumnOvertime),
		planned: shown(workHoursColumnPlanned), difference: shown(workHoursColumnDifference)}
}

// workHoursColumnsSave stores the column menu (M17-39 choice 5, adminauth.PrefWorkHoursColumns) and returns to the same
// unit's week. Only head office has a menu: anyone else's press writes nothing.
func (a *AdminAuth) workHoursColumnsSave(w http.ResponseWriter, r *http.Request) {
	id := httpx.AdminOf(r)
	if !a.workHoursOn(id.TenantID()) {
		http.NotFound(w, r)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxShiftsForm)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	back := workHoursHref
	if unit, err := uuid.Parse(r.PostForm.Get("unit")); err == nil {
		back = workHoursHref + "?unit=" + unit.String()
		if d, ok := shiftsDate(r.PostForm.Get("week")); ok {
			back += "&week=" + workweek.WeekOf(d).Monday().String()
		}
	}
	if a.columns == nil || !id.Live() || !permission.HeadOffice(reviewActor(id.Admin)) {
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}
	cols := map[string]bool{}
	for _, k := range []string{workHoursColumnFixed, workHoursColumnOvertime, workHoursColumnPlanned, workHoursColumnDifference} {
		cols[k] = r.PostForm.Get(k) == "on"
	}
	if err := a.columns.SetColumns(r.Context(), id.Admin, adminauth.PrefWorkHoursColumns, cols); err != nil {
		a.log.Error("panel: could not store the work hours' columns", "class", logErrClass(err))
		a.writeFailed(w, r, err)
		return
	}
	http.Redirect(w, r, back, http.StatusSeeOther)
}

// workHoursFixed prints a Fixed Hours or a Planned Hours value: neither is ever negative, so it carries no sign; nil is
// "—".
func workHoursFixed(v *int64) string {
	if v == nil {
		return "—"
	}
	return shiftplan.FormatScreen(*v)
}

// workHoursSigned prints an Overtime or a Difference value (choice 4): "+" above zero, the minus as text below it (and tomato), "0h 0m"
// unsigned, nil "—".
func workHoursSigned(v *int64) pages.WorkHoursSigned {
	switch {
	case v == nil:
		return pages.WorkHoursSigned{Text: "—"}
	case *v > 0:
		return pages.WorkHoursSigned{Text: "+" + shiftplan.FormatScreen(*v)}
	case *v < 0:
		return pages.WorkHoursSigned{Text: shiftplan.FormatScreen(*v), Negative: true}
	}
	return pages.WorkHoursSigned{Text: shiftplan.FormatScreen(0)}
}

// workHoursHint is T13 (a)'s note under a drawn Overtime value: the engine's state of the person's week.
func workHoursHint(p workhours.Row) string {
	if p.Overtime == nil {
		return ""
	}
	var notes []string
	if p.WeekNotOver {
		notes = append(notes, "week not over")
	}
	if p.MidWeek {
		notes = append(notes, "started or left mid-week")
	}
	return strings.Join(notes, " · ")
}

func workHoursTitle(c *pages.PanelChrome) {
	c.Title = "Work Hours"
	c.Kicker = "The hours"
}

// workHoursFill draws the grid's rows and footer from the read: the rows in the reader's order (it sorts them, choice
// 12; the page does not sort a second time), the footer the reader's sums (choice 14: a NotInSnapshot row is in no
// footer). A TooMany read draws no figure. A row with records no business day took, and the week's total when the week
// has any, carry the "Incomplete" mark (choice 15).
func workHoursFill(v *pages.WorkHoursView, g workhours.Grid, week workweek.Week, open dayOpener, shape workHoursShape) {
	v.TooMany, v.LabelsFailed = g.TooMany, g.LabelsFailed
	days := week.Days()
	for i, d := range days {
		v.Days[i] = pages.ShiftsDayHead{Label: dayHead(d), ISO: d.String()}
	}
	if g.TooMany {
		return
	}
	if g.Unbucketed > 0 {
		v.Unbucketed = plural(g.Unbucketed, "record", "records") + " couldn't be placed in a work day — the totals are incomplete."
	}
	v.DayModal = open != nil && len(g.Rows) > 0
	v.Columns = workHoursColumnsOf(g, shape)
	for n, p := range g.Rows {
		v.Rows = append(v.Rows, workHoursRowOf(p, n%2 == 1, week, open, shape))
	}
	// The footer is the reader's (Grid.DayTotals, Grid.Total: the rows' sums with every NotInSnapshot row left out,
	// summed in Go on the server -- choice 16); the page adds no second sum of its own.
	v.Footer = workHoursFooterOf(g, shape)
}

// workHoursFooterOf is the grid's footer from the read -- the page's, and the day modal's refreshed footer after a
// write (one path, as workHoursRowOf is for the row).
// shape is what the footer is drawn in (the page's); its values are the read's when it read them, else "—".
func workHoursFooterOf(g workhours.Grid, shape workHoursShape) pages.WorkHoursFooter {
	var f pages.WorkHoursFooter
	for i, m := range g.DayTotals {
		f.Days[i] = shiftplan.FormatScreen(m)
	}
	f.Total = shiftplan.FormatScreen(g.Total)
	f.Incomplete = g.Unbucketed > 0
	f.Summary = plural(len(g.Rows), "person", "people")
	f.Shown = shape.shown()
	f.Fixed, f.Overtime, f.Planned, f.Difference = workHoursFixed(nil), workHoursSigned(nil), workHoursFixed(nil), workHoursSigned(nil)
	if g.Overtime == workhours.OvertimeRead {
		f.Fixed, f.Overtime = workHoursFixed(g.FixedTotal), workHoursSigned(g.OvertimeTotal)
	}
	if g.Planned {
		f.Planned, f.Difference = workHoursFixed(g.PlannedTotal), workHoursSigned(g.DifferenceTotal)
	}
	return f
}

// dayOpener is a cell's day modal address (workDayOpener); nil: a cell is not a button.
type dayOpener func(employee uuid.UUID, day workweek.Date, mode string, zebra bool) string

// workHoursRowOf is one person's row -- the grid's, and the day modal's refreshed row after a write (M17-35 choice 13:
// one path, so the refreshed row is the row the page would draw). shape draws the Fixed Hours and Overtime cells and
// the Planned Hours and Difference cells; a value the read did not give is "—".
func workHoursRowOf(p workhours.Row, zebra bool, week workweek.Week, open dayOpener, shape workHoursShape) pages.WorkHoursRow {
	days := week.Days()
	row := pages.WorkHoursRow{ID: p.EmployeeID.String(), Initials: initials(p.Name), Name: p.Name, Zebra: zebra,
		NotInSnapshot: p.NotInSnapshot, Total: shiftplan.FormatScreen(p.Total)}
	row.Shown = shape.shown()
	row.Fixed, row.Overtime, row.OvertimeHint = workHoursFixed(p.Fixed), workHoursSigned(p.Overtime), workHoursHint(p)
	row.Planned, row.Difference = workHoursFixed(p.Planned), workHoursSigned(p.Difference)
	if p.NotComputed {
		row.Fixed, row.Overtime = workHoursNotComputed, pages.WorkHoursSigned{Text: workHoursNotComputed}
	}
	if p.PlanNotComputed {
		row.Planned, row.Difference = workHoursNotComputed, pages.WorkHoursSigned{Text: workHoursNotComputed}
	}
	if p.Unbucketed > 0 {
		row.Incomplete = plural(p.Unbucketed, "record", "records") + " couldn't be placed in a work day"
	}
	row.Sub = p.Position
	if row.Sub == "" {
		row.Sub = p.Code
	}
	if p.Visitor {
		row.Visitor = "Visitor"
		if p.HomeUnit != "" {
			row.Visitor += " · " + p.HomeUnit
		}
	}
	if p.CardInView && !p.Limited {
		row.CardHref = cardHref(p.EmployeeID)
	}
	// The elsewhere box is a home row's alone (choice 9, 11), and never in a total.
	home := !p.Visitor
	if home && p.ElsewhereTotal > 0 {
		row.Elsewhere = shiftplan.FormatScreen(p.ElsewhereTotal)
	}
	for i, c := range p.Cells {
		row.Cells[i] = workHoursCellOf(c, p, days[i], home)
		if open != nil {
			row.Cells[i].DayHref = open(p.EmployeeID, days[i], "unit", zebra)
			row.Cells[i].Label = dayHead(days[i])
			if row.Cells[i].ElsewhereMinutes != "" {
				row.Cells[i].ElsewhereHref = open(p.EmployeeID, days[i], "elsewhere", zebra)
			}
		}
	}
	return row
}

// workHoursCellOf is one day (choice 6-9): the unit's minutes as a chip, else -- a day whose every record is pending --
// "0h 0m" (the engine's empty bucket: a record exists and waits, and a punch beats leave, Q70), else the leave badge
// (never on a visitor's row, nor a limited one), else "—". The corner badge counts the raw records (tone: pending ›
// neither 2 nor 4 › normal); the ring is the review count; the elsewhere box is a home row's.
func workHoursCellOf(c workhours.Cell, p workhours.Row, day workweek.Date, home bool) pages.WorkHoursCell {
	var out pages.WorkHoursCell
	switch {
	case c.Minutes > 0:
		out.Worked = shiftplan.FormatScreen(c.Minutes)
	case c.Punched && c.Raw > 0 && c.Pending == c.Raw:
		out.Worked = shiftplan.FormatScreen(0)
	case c.Leave != "" && home && !p.Limited:
		out.Leave, out.LeaveText, out.LeavePending = c.Leave, shiftLabelWords[shifts.LabelKind(c.Leave)], c.LeavePending
		if out.LeaveText == "" {
			out.Leave = ""
		}
	}
	if c.Raw > 0 {
		records := plural(c.Raw, "record", "records")
		switch {
		case c.Pending > 0:
			out.CornerTone = "pending"
			out.Corner = strconv.Itoa(c.Raw) + " · " + strconv.Itoa(c.Pending) + " pending"
			out.CornerSR = records + ", " + strconv.Itoa(c.Pending) + " pending"
		case c.Raw != 2 && c.Raw != 4:
			out.CornerTone, out.Corner, out.CornerSR = "odd", strconv.Itoa(c.Raw), records
		default:
			out.CornerTone, out.Corner, out.CornerSR = "normal", strconv.Itoa(c.Raw), records
		}
	}
	if c.Review > 0 {
		out.Review = strconv.Itoa(c.Review) + " to review"
	}
	if home {
		for _, e := range p.Elsewhere {
			if e.Minutes <= 0 || e.Date.Compare(day) != 0 {
				continue
			}
			out.ElsewhereVenues = strings.Join(e.Venues, ", ")
			if out.ElsewhereVenues == "" {
				out.ElsewhereVenues = "Elsewhere"
			}
			out.ElsewhereMinutes = shiftplan.FormatScreen(e.Minutes)
		}
	}
	return out
}

// workHoursLockOf is the lock's toolbar button and band: the button for a member who may lock (ActWeekLock), the band
// in a locked week for everybody and, for a branch manager who has no button, in an open week too.
func workHoursLockOf(l workhours.Lock, branch, canLock bool, unit uuid.UUID, week workweek.Week, zone *time.Location) pages.WorkHoursLock {
	out := pages.WorkHoursLock{Locked: l.Locked, Unit: unit.String(), Week: week.Monday().String()}
	// A connected business's weeks are its connected system's (M17-47 choices 5, 6): no Lock press, and no Unlock press
	// on that system's lock; a lock made in the panel still unlocks here, and once the connection is gone every lock does.
	fromConnected := l.Locked && l.Source == worklock.SourceAPI
	if canLock && !(l.Connected && (!l.Locked || fromConnected)) {
		out.Press, out.ConfirmHref, out.UnlockAction = true, workHoursLockHref, workHoursUnlockHref
	}
	switch {
	case l.Locked:
		out.Band = true
		s := "This week is locked"
		switch {
		case fromConnected:
			// The connected system's lock names the system inside the sentence (lowercase, with its article); a panel
			// lock keeps its member's name. Only the lock's own source decides (the coordinator's rule, 2026-12-26).
			s += " by the connected system"
		case l.ActorName != "":
			s += " by " + l.ActorName
		}
		if !l.At.IsZero() {
			at := l.At
			if zone != nil {
				at = at.In(zone)
			}
			s += " since " + at.Format("Mon 2 Jan 2006, 15:04")
		}
		out.Sentence = s + "."
		if canLock && l.Connected && fromConnected {
			out.Sentence += " " + weekHintConnected
		}
		if l.Late == 0 {
			out.Late = "No record has arrived after the lock."
		} else {
			out.Late = plural(l.Late, "record", "records") + " arrived after the lock."
		}
	case branch:
		out.Band = true
		out.Sentence = weekBandBranch
		if l.Connected {
			out.Sentence = weekBandBranchConnected
		}
	}
	return out
}

// workHoursUnitSave stores the picker's unit (M17-10's workhours.unit) and returns to it. A unit outside the scope's
// list is the list's one answer -- nothing is written and the page opens as it was. The preference service checks the
// matrix again inside its own transaction (ErrPreferenceRefused).
func (a *AdminAuth) workHoursUnitSave(w http.ResponseWriter, r *http.Request) {
	id := httpx.AdminOf(r)
	if !a.workHoursOn(id.TenantID()) {
		http.NotFound(w, r)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxShiftsForm)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	back := workHoursHref
	scope, err := shiftsScope(id)
	if err != nil {
		a.log.Error("panel: could not decide the work hours' scope", "err", err)
		a.renderProblem(w, r, http.StatusServiceUnavailable, problemPanelWriteFailed)
		return
	}
	units, err := a.workHours.units.Units(r.Context(), id.TenantID(), scope)
	if err != nil {
		a.log.Error("panel: could not read the work hours' units", "err", err)
		a.renderProblem(w, r, http.StatusServiceUnavailable, problemPanelWriteFailed)
		return
	}
	u, found := shiftsUnitOf(units, r.PostForm.Get("unit"))
	if !found {
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}
	back = workHoursHref + "?unit=" + u.ID().String()
	if d, ok := shiftsDate(r.PostForm.Get("week")); ok {
		back += "&week=" + workweek.WeekOf(d).Monday().String()
	}
	if a.prefs != nil {
		err = a.prefs.SetUnit(r.Context(), id.Admin, adminauth.PrefWorkHoursUnit,
			adminauth.PanelUnit{LocationID: u.LocationID, DepartmentID: u.DepartmentID})
		switch {
		case err == nil, errors.Is(err, adminauth.ErrPreferenceRefused), errors.Is(err, adminauth.ErrPreferenceInvalid):
		default:
			a.log.Error("panel: could not store the work hours unit", "err", err)
			a.writeFailed(w, r, err)
			return
		}
	}
	http.Redirect(w, r, back, http.StatusSeeOther)
}

// weekLockTarget is a lock request's unit and week, read from values (the query or the form): the unit must be one of
// the member's scope (else the one 404), the week a date the page accepts (else 400), and the member must hold
// ActWeekLock on the unit's venue (else head office's one refusal; the scope gate has already answered a branch
// manager). It writes the refusal itself and reports false.
func (a *AdminAuth) weekLockTarget(w http.ResponseWriter, r *http.Request, values url.Values) (shifts.GridUnit, workweek.Week, bool) {
	id := httpx.AdminOf(r)
	d, ok := shiftsDate(values.Get("week"))
	if !ok {
		a.renderProblem(w, r, http.StatusBadRequest, problemWorkHoursWeek)
		return shifts.GridUnit{}, workweek.Week{}, false
	}
	scope, err := shiftsScope(id)
	if err != nil {
		a.log.Error("panel: could not decide the work hours' scope", "err", err)
		a.renderProblem(w, r, http.StatusServiceUnavailable, problemPanelUnavailable)
		return shifts.GridUnit{}, workweek.Week{}, false
	}
	units, err := a.workHours.units.Units(r.Context(), id.TenantID(), scope)
	if err != nil {
		a.log.Error("panel: could not read the work hours' units", "err", err)
		a.renderProblem(w, r, http.StatusServiceUnavailable, problemPanelUnavailable)
		return shifts.GridUnit{}, workweek.Week{}, false
	}
	u, found := shiftsUnitOf(units, values.Get("unit"))
	if !found {
		a.renderProblem(w, r, http.StatusNotFound, problemWorkHoursUnit)
		return shifts.GridUnit{}, workweek.Week{}, false
	}
	if !permission.Decide(reviewActor(id.Admin), permission.ActWeekLock, permission.Target{Locations: []uuid.UUID{u.LocationID}}).Allow {
		a.renderProblem(w, r, http.StatusForbidden, problemHeadOfficeOnly)
		return shifts.GridUnit{}, workweek.Week{}, false
	}
	return u, workweek.WeekOf(d), true
}

// workHoursLockConfirm is the lock's confirmation (choice 13): the week, the unit and worklock's pre-lock list -- its
// one definition, drawn here, never rewritten. A list that cannot be read is said, and the press stays: locking with
// open items is allowed (PAGES §B.14/1).
func (a *AdminAuth) workHoursLockConfirm(w http.ResponseWriter, r *http.Request) {
	id := httpx.AdminOf(r)
	if !a.workHoursOn(id.TenantID()) || a.workHours.lock == nil {
		http.NotFound(w, r)
		return
	}
	u, week, ok := a.weekLockTarget(w, r, r.URL.Query())
	if !ok {
		return
	}
	v := pages.WorkHoursLockView{PanelChrome: a.chrome(r, pages.TabWorkHours), UnitName: u.Name(),
		Range: dayMonth(week.Monday()) + " — " + dayMonth(week.Sunday()), Action: workHoursLockHref,
		Unit: u.ID().String(), Week: week.Monday().String(), Back: workHoursURL(u.ID(), week)}
	v.Title, v.Kicker = "Lock this week", "The hours"
	v.Crumbs = []pages.Crumb{{Label: pages.SectionLabel(pages.TabWorkHours), Href: v.Back}, {Label: "Lock this week"}}
	open, err := a.workHours.lock.PreLock(r.Context(), id.TenantID(), tenant.Unit{LocationID: u.LocationID, DepartmentID: u.DepartmentID}, week)
	if err != nil {
		a.log.Error("panel: could not read the pre-lock list", "err", err)
		v.Failed = true
	} else {
		v.Nothing = open.Nothing()
		for _, it := range []struct {
			label string
			n     int
		}{
			{"Records waiting for a decision", open.PendingPunches},
			{"Time claims waiting for a decision", open.PendingClaims},
			{"Leave waiting for approval", open.PendingLeave},
			{"Planned day labels not confirmed", open.PlannedLabels},
			{"Leave days with records", open.LeaveOnPunched},
			{"Days with a review warning", open.ReviewDays},
			{"Days with an odd number of records", open.OddRawDays},
			{"People of this unit with no record this week", open.NoPunch},
		} {
			v.Items = append(v.Items, pages.WorkHoursOpenItem{Label: it.label, Count: strconv.Itoa(it.n)})
		}
	}
	a.renderPanel(w, r, http.StatusOK, v.PanelChrome, pages.AdminWorkHoursLock(v))
}

// workHoursLock locks the unit's week (worklock.Service.Lock: the key, the role, the snapshot, the trail -- all inside
// its transaction) and returns to the week. "Already locked." writes nothing and returns too.
func (a *AdminAuth) workHoursLock(w http.ResponseWriter, r *http.Request) {
	a.weekLockWrite(w, r, func(ctx context.Context, actor worklock.Actor, u tenant.Unit, week workweek.Week) error {
		_, err := a.workHours.lock.Lock(ctx, actor, u, week)
		if errors.Is(err, worklock.ErrAlreadyLocked) {
			return nil
		}
		return err
	})
}

// workHoursUnlock unlocks the unit's week in one step (PAGES §B.6). A week that is not locked writes nothing and
// returns to the week.
func (a *AdminAuth) workHoursUnlock(w http.ResponseWriter, r *http.Request) {
	a.weekLockWrite(w, r, func(ctx context.Context, actor worklock.Actor, u tenant.Unit, week workweek.Week) error {
		_, err := a.workHours.lock.Unlock(ctx, actor, u, week)
		if errors.Is(err, worklock.ErrNotLocked) {
			return nil
		}
		return err
	})
}

// weekLockWrite is the two presses' common half: the switch, the form, the target, the write, and the answer.
func (a *AdminAuth) weekLockWrite(w http.ResponseWriter, r *http.Request, write func(context.Context, worklock.Actor, tenant.Unit, workweek.Week) error) {
	id := httpx.AdminOf(r)
	if !a.workHoursOn(id.TenantID()) || a.workHours.lock == nil {
		http.NotFound(w, r)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxShiftsForm)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	u, week, ok := a.weekLockTarget(w, r, r.PostForm)
	if !ok {
		return
	}
	err := write(r.Context(), id.Admin.Actor(), tenant.Unit{LocationID: u.LocationID, DepartmentID: u.DepartmentID}, week)
	switch {
	case err == nil:
		http.Redirect(w, r, workHoursURL(u.ID(), week), http.StatusSeeOther)
	case errors.Is(err, worklock.ErrNotAvailable):
		a.renderProblem(w, r, http.StatusServiceUnavailable, problemWeekLockUnavailable)
	case errors.Is(err, worklock.ErrUnknownUnit):
		a.renderProblem(w, r, http.StatusNotFound, problemWorkHoursUnit)
	case errors.Is(err, worklock.ErrNotAllowed):
		a.renderProblem(w, r, http.StatusForbidden, problemHeadOfficeOnly)
	case errors.Is(err, worklock.ErrConnectedLocks):
		a.renderProblem(w, r, http.StatusConflict, problemWeekLockConnected)
	case errors.Is(err, worklock.ErrLockedByConnectedSystem):
		a.renderProblem(w, r, http.StatusConflict, problemWeekLockedByConnected)
	case errors.Is(err, worklock.ErrInvalid):
		a.renderProblem(w, r, http.StatusBadRequest, problemWorkHoursWeek)
	default:
		a.log.Error("panel: could not write the week lock", "err", err)
		a.writeFailed(w, r, err)
	}
}
