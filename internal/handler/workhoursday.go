package handler

// workhoursday.go -- THE WORK HOURS DAY MODAL (M17-35; docs/plan/m17-ik.md M17-35, PAGES §B.8): a person's one work day
// read from a grid cell (unit mode) or its elsewhere box (elsewhere mode), the day's leave, its voids and head office's
// "Day starts at" editor. The page script (web/static/js/workhours.js) opens it in a native dialog; without the script
// the same address answers a page.
//
// THE DISCLOSURE ORDER (choice 2), the same for the read and every write here:
//
//	the route's class                 scope.go's inventory: the read and the void scopeScoped, the two day-start
//	                                  presses scopeHeadOffice (ActBusinessDayWrite)
//	the unit                          one of the member's scope (shifts.Service.Units) and ActWorkHours on its venue --
//	                                  else the page's ONE 404 (problemWorkHoursUnit)
//	the person                        one of the unit's week row set (the reader's gate, grid.ErrUnknownPerson) -- out
//	                                  of scope, in no row and not there at all are the SAME 404 (Kabul 1), answered
//	                                  before the leave, the rejected leave or the void is asked anything
//	the reads                         the day (internal/domain/workhours/grid), then leave.EditorLeave (the other
//	                                  units' labels), leave.QuickLeave and leave.RejectedLeave, then void.Voidable
//	                                  per (person, week) group
//
// THE VOID BUTTONS ARE THE VOID'S OWN ANSWER (choice 11): Voidable runs the write's gate and stops before the INSERT, so
// a bin is drawn exactly where the write would void. An out-of-scope record makes its group answer ErrUnknownRecord: the
// group draws no bin and the modal is not an error. A partner venue's record is never asked (it is never voidable).
//
// TIMES are the business's zone only (the reader's Day.Zone): nothing here reads the browser's (Kabul 12).
//
// 🔴 LOGS (CLAUDE.md §7): never the void's reason, never a rejected leave's reason. A refusal is logged by its status and
// closed class word.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/leave"
	"github.com/atknatk/tappa/internal/domain/leaverules"
	"github.com/atknatk/tappa/internal/domain/parity"
	"github.com/atknatk/tappa/internal/domain/shiftplan"
	"github.com/atknatk/tappa/internal/domain/shifts"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/void"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/httpx"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/web/templates/components"
	"github.com/atknatk/tappa/web/templates/pages"
)

// The day modal's routes.
var (
	workDayHref            = workHoursHref + "/day"
	workDayVoidHref        = workDayHref + "/void"
	workDayStartOnlyHref   = workDayHref + "/start/only"
	workDayStartOnwardHref = workDayHref + "/start/onward"
)

// maxWorkDayForm bounds a modal press: ids, a day, a time and a 500-character reason are far below it.
const maxWorkDayForm = 16 << 10

// panelWorkDay is the slice of internal/domain/workhours/grid the modal reads.
type panelWorkDay interface {
	Day(ctx context.Context, q workhours.DayQuery) (workhours.Day, error)
}

// panelWorkDayLeave is the slice of internal/domain/leave the modal reads.
type panelWorkDayLeave interface {
	EditorLeave(ctx context.Context, actor leave.Actor, q leave.EditorQuery) (leave.EditorLeave, error)
	QuickLeave(ctx context.Context, actor leave.Actor, employeeID uuid.UUID, day workweek.Date, locked bool) (leave.QuickLeave, error)
	RejectedLeave(ctx context.Context, actor leave.Actor, employeeID uuid.UUID, r workweek.Range) ([]leave.Rejected, error)
}

// panelVoidable is the void's gate as a question (void.Service.Voidable).
type panelVoidable interface {
	Voidable(ctx context.Context, actor void.Actor, ids []uuid.UUID) ([]void.Row, error)
}

// The modal's lock sentences (choice 15, in our own words): head office is told where to unlock.
const (
	workDayLockedHeadOffice = "This week is locked for payroll — view only. Unlock it on Work Hours to make changes."
	workDayLockedBranch     = "This week is locked for payroll — view only."
	workDayPunchedHelp      = "This day has punches, so it can't be marked as leave. If a punch is wrong, void it first."
	workDayLeaveFailed      = "The leave of this day could not be read, so the leave buttons are not drawn."
	workDayVoided           = "Voided."
)

// workDayOn reports whether the modal exists: the page does, and the day reader is wired.
func (a *AdminAuth) workDayOn(tenantID uuid.UUID) bool {
	return a.workHoursOn(tenantID) && a.workHours.day != nil
}

// workDayAsk is one modal request after its gate.
type workDayAsk struct {
	q     workhours.DayQuery
	unit  shifts.GridUnit
	actor permission.Actor
	zebra bool
	// units are the scope's units (the gate's read): the manual dialog's venues come from them (M17-30 choice 3).
	units []shifts.GridUnit
	// shape is the page's (workHoursShape, carried as zebra is): a refreshed row and footer are drawn in it whatever
	// the read after the write found -- "—" when it did not read a group -- so the table stays rectangular; a group
	// the page did not draw is not asked for at all.
	shape workHoursShape
}

// flagValue is a form flag's value: "1" or "".
func flagValue(on bool) string {
	if on {
		return "1"
	}
	return ""
}

// bare is the ask without the columns' reads (Fixed Hours and Overtime, Planned Hours and Difference): a write's own
// read before it writes. A write never depends on a display read -- a failed or refused one must not refuse it.
func (ask workDayAsk) bare() workDayAsk {
	ask.q.Overtime, ask.q.Planned = nil, false
	return ask
}

// workDayGate is the request's unit gate (the disclosure order's first two steps) over values (the query or the form).
// It writes the refusal itself and reports false.
func (a *AdminAuth) workDayGate(w http.ResponseWriter, r *http.Request, values url.Values) (workDayAsk, bool) {
	id := httpx.AdminOf(r)
	scope, err := shiftsScope(id)
	if err != nil {
		a.log.Error("panel: could not decide the work day's scope", "err", err)
		a.renderProblem(w, r, http.StatusServiceUnavailable, problemPanelUnavailable)
		return workDayAsk{}, false
	}
	cardView, ok := a.viewOrUnavailable(w, r)
	if !ok {
		return workDayAsk{}, false
	}
	day, ok := shiftsDate(values.Get("day"))
	if !ok {
		a.renderProblem(w, r, http.StatusBadRequest, problemWorkHoursWeek)
		return workDayAsk{}, false
	}
	var mode workhours.DayMode
	switch values.Get("mode") {
	case "", "unit":
		mode = workhours.DayUnit
	case "elsewhere":
		mode = workhours.DayElsewhere
	case "person":
		return a.workDayPersonGate(w, r, values, day, cardView)
	default:
		a.renderProblem(w, r, http.StatusBadRequest, problemWorkHoursWeek)
		return workDayAsk{}, false
	}
	units, err := a.workHours.units.Units(r.Context(), id.TenantID(), scope)
	if err != nil {
		a.log.Error("panel: could not read the work day's units", "err", err)
		a.renderProblem(w, r, http.StatusServiceUnavailable, problemPanelUnavailable)
		return workDayAsk{}, false
	}
	unit, found := shiftsUnitOf(units, values.Get("unit"))
	actor := reviewActor(id.Admin)
	if !found || !permission.Decide(actor, permission.ActWorkHours, permission.Target{Locations: []uuid.UUID{unit.LocationID}}).Allow {
		a.renderProblem(w, r, http.StatusNotFound, problemWorkHoursUnit)
		return workDayAsk{}, false
	}
	// A person id that is not one reads as a person who is not there: the same 404 as the reader's (Kabul 1).
	employee, err := uuid.Parse(strings.TrimSpace(values.Get("employee")))
	if err != nil || employee == uuid.Nil {
		a.renderProblem(w, r, http.StatusNotFound, problemWorkHoursUnit)
		return workDayAsk{}, false
	}
	// The page's own asks, only for the groups the page drew: the refreshed row and footer keep them. The overtime ask
	// (workHoursOvertimeAsk) reads no business day -- the reader reads the zone and the cutoffs itself -- so the gate
	// refuses nothing on it. Every view draws Fixed and Overtime (a branch's are head office's figure, T6 (a), T9 (a));
	// only head office's draws Planned and Difference (T16 (a)), so a branch's plan flag is dropped: it would add
	// unheaded cells to its row.
	shape := workHoursShapeFrom(values.Get("columns"), values.Get("planned"))
	if !scope.All() {
		shape.planned, shape.difference = false, false
	}
	var overtimeAsk *workhours.OvertimeAsk
	if shape.overtimeGroup() {
		overtimeAsk = a.workHoursOvertimeAsk()
	}
	return workDayAsk{
		q: workhours.DayQuery{
			GridQuery: workhours.GridQuery{TenantID: id.TenantID(), Unit: tenant.Unit{LocationID: unit.LocationID, DepartmentID: unit.DepartmentID},
				Week: workweek.WeekOf(day), View: scope, CardView: cardView, Overtime: overtimeAsk, Planned: shape.planGroup()},
			EmployeeID: employee, Day: day, Mode: mode,
		},
		unit: unit, actor: actor, zebra: values.Get("zebra") == "1", units: units, shape: shape,
	}, true
}

// workDayPersonGate is the person mode's gate (M17-36 choice 9): no unit -- the card route's own, the card read in
// the card's view: a person out of the view and one who does not exist are its one 404 (problemCardUnknown), answered
// before the day, the leave or the void is asked anything. The modal exists only where the card draws its Work hours.
func (a *AdminAuth) workDayPersonGate(w http.ResponseWriter, r *http.Request, values url.Values, day workweek.Date, view permission.View) (workDayAsk, bool) {
	id := httpx.AdminOf(r)
	if a.card == nil || !a.personWorkHoursOn(id.TenantID()) {
		http.NotFound(w, r)
		return workDayAsk{}, false
	}
	employee, err := uuid.Parse(strings.TrimSpace(values.Get("employee")))
	if err != nil || employee == uuid.Nil {
		a.renderProblem(w, r, http.StatusNotFound, problemCardUnknown)
		return workDayAsk{}, false
	}
	c, err := a.card.Card(r.Context(), id.TenantID(), employee, view)
	switch {
	case err == nil:
	case errors.Is(err, tenant.ErrUnknownEmployee):
		a.renderProblem(w, r, http.StatusNotFound, problemCardUnknown)
		return workDayAsk{}, false
	default:
		a.log.Error("panel: could not read the person card for its work day", "err", err)
		a.renderProblem(w, r, http.StatusServiceUnavailable, problemPanelUnavailable)
		return workDayAsk{}, false
	}
	return workDayAsk{
		q: workhours.DayQuery{
			GridQuery:  workhours.GridQuery{TenantID: id.TenantID(), Week: workweek.WeekOf(day), View: view, CardView: view},
			EmployeeID: c.ID, Day: day, Mode: workhours.DayPerson,
		},
		actor: reviewActor(id.Admin),
	}, true
}

// workDayUnknown is the modal's one 404 after its gate: the card's in the person mode (its door is the card's), the
// unit's otherwise.
func workDayUnknown(ask workDayAsk) pages.ProblemView {
	if ask.q.Mode == workhours.DayPerson {
		return problemCardUnknown
	}
	return problemWorkHoursUnit
}

// workDayPersonURL is the card's View: the person mode's address (no unit).
func workDayPersonURL(employee uuid.UUID, day workweek.Date) string {
	q := url.Values{}
	q.Set("employee", employee.String())
	q.Set("day", day.String())
	q.Set("mode", "person")
	return workDayHref + "?" + q.Encode()
}

// workDayDay is the day read. A read that asked for a column group and failed is read once more without them (ask.bare):
// the columns' read never takes the day's own figures with it -- the modal opens, a refreshed row keeps its fresh
// Total, and the two cells say "—". A refusal (a person outside the row set, a unit the reader refuses) is not read
// again: the bare read would answer it the same.
func (a *AdminAuth) workDayDay(ctx context.Context, ask workDayAsk) (workhours.Day, error) {
	d, err := a.workHours.day.Day(ctx, ask.q)
	if err == nil || (ask.q.Overtime == nil && !ask.q.Planned) || a.workDayRefusal(err) {
		return d, err
	}
	a.log.Warn("panel: the work day's columns did not read; reading the day without them", "class", logErrClass(err))
	return a.workHours.day.Day(ctx, ask.bare().q)
}

// settle is the ask after the day's first read: a locked unit-week reads no plan (weekPlanned) and the page draws
// neither plan column for it, so a ?planned= on a locked week -- hand-set, or from a page drawn before the lock --
// draws neither either (no unheaded "—" cell) and is not asked for again. Every read site calls it.
func (ask *workDayAsk) settle(d workhours.Day) {
	if d.PageLock.Locked {
		ask.shape.planned, ask.shape.difference = false, false
		ask.q.Planned = false
	}
}

// workDayRefusal is whether err is the day reader's refusal rather than a failure.
func (a *AdminAuth) workDayRefusal(err error) bool {
	return (a.workHours.unknownPerson != nil && errors.Is(err, a.workHours.unknownPerson)) ||
		(a.workHours.invalid != nil && errors.Is(err, a.workHours.invalid))
}

// workDayRead is the reader under the gate: a person outside the unit's week row set -- or a reader refusing a unit
// the gate allowed -- is the page's one 404. It writes the refusal itself and reports false.
func (a *AdminAuth) workDayRead(w http.ResponseWriter, r *http.Request, ask workDayAsk) (workhours.Day, bool) {
	d, err := a.workDayDay(r.Context(), ask)
	switch {
	case err == nil && d.Zone == nil:
		// Times are the business's zone only (Kabul 12): a day without it is drawn in no zone, never in UTC. The line
		// names no person and no time.
		a.log.Error("panel: the work day came without the business's zone")
		a.renderProblem(w, r, http.StatusInternalServerError, problemPanelUnavailable)
	case err == nil:
		return d, true
	case a.workHours.unknownPerson != nil && errors.Is(err, a.workHours.unknownPerson),
		a.workHours.invalid != nil && errors.Is(err, a.workHours.invalid):
		a.renderProblem(w, r, http.StatusNotFound, workDayUnknown(ask))
	default:
		a.log.Error("panel: could not read the work day", "err", err)
		a.renderProblem(w, r, http.StatusServiceUnavailable, problemPanelUnavailable)
	}
	return workhours.Day{}, false
}

// workDaySection is the modal's read (GET).
func (a *AdminAuth) workDaySection(w http.ResponseWriter, r *http.Request) {
	id := httpx.AdminOf(r)
	if !a.workDayOn(id.TenantID()) {
		http.NotFound(w, r)
		return
	}
	ask, ok := a.workDayGate(w, r, r.URL.Query())
	if !ok {
		return
	}
	d, ok := a.workDayRead(w, r, ask)
	if !ok {
		return
	}
	ask.settle(d)
	a.workDayAnswer(w, r, http.StatusOK, ask, d, nil, "", r.URL.Query().Get("refresh") == "1")
}

// workDayAnswer draws the modal: the script's request gets the body (and, after a write, the person's grid row out of
// band); a request without it gets the page.
func (a *AdminAuth) workDayAnswer(w http.ResponseWriter, r *http.Request, status int, ask workDayAsk, d workhours.Day,
	outcome *components.DayCutoffOutcome, problem string, withRow bool) {
	v := a.workDayView(r.Context(), httpx.AdminOf(r), ask, d)
	v.Outcome = outcome
	if problem != "" {
		v.Problem = problem
	}
	if r.Header.Get("HX-Request") != "true" {
		page := pages.WorkDayPageView{PanelChrome: a.chrome(r, pages.TabWorkHours), Day: v}
		workHoursTitle(&page.PanelChrome)
		a.renderPanel(w, r, status, page.PanelChrome, pages.AdminWorkDay(page))
		return
	}
	var row *pages.WorkHoursRow
	var foot *pages.WorkHoursFooter
	if withRow && d.Row.EmployeeID != uuid.Nil {
		// The page's shape (ask.shape), not the read's: after a write that took the month past the countable cap the
		// overtime read is TooMany, and a failed read after the write leaves the bare read from before it -- either way
		// a group's cells say "—" and the header's status line stays as the page drew it until the next open.
		got := workHoursRowOf(d.Row, ask.zebra, ask.q.Week, workDayOpener(ask.unit.ID(), ask.q.Week, ask.shape), ask.shape)
		row = &got
		foot = a.workDayFoot(r.Context(), ask)
	}
	a.render(w, r, status, pages.WorkDayAnswer(v, row, foot))
}

// workDayFoot is the grid's footer read again after a write (N1): the page's own grid read (the gate's GridQuery) and
// footer path, so the day totals refresh with the row. A failed or too-large read is logged and draws none -- the
// footer stays as it was; the write's answer is still said.
//
// COST (N8): one full Grid read of the unit's week per write response (the day read is narrowed to the one person and
// cannot give the footer). Accepted: it is the read the page itself makes on every open, a write is a manager's press
// rather than a stream, and a stale "Day total" beside a refreshed row would be a wrong number on the screen.
func (a *AdminAuth) workDayFoot(ctx context.Context, ask workDayAsk) *pages.WorkHoursFooter {
	g, err := a.workHours.grid.Grid(ctx, ask.q.GridQuery)
	if err != nil {
		a.log.Error("panel: could not read the work hours' footer after a write", "err", err)
		return nil
	}
	if g.TooMany {
		return nil
	}
	f := workHoursFooterOf(g, ask.shape)
	return &f
}

// workDayURL is the modal's address.
func workDayURL(unit uuid.UUID, employee uuid.UUID, day workweek.Date, mode string, zebra bool, shape workHoursShape) string {
	q := url.Values{}
	q.Set("employee", employee.String())
	q.Set("day", day.String())
	q.Set("unit", unit.String())
	q.Set("mode", mode)
	if zebra {
		q.Set("zebra", "1")
	}
	if c := shape.columnsValue(); c != "" {
		q.Set("columns", c)
	}
	if p := shape.plannedValue(); p != "" {
		q.Set("planned", p)
	}
	return workDayHref + "?" + q.Encode()
}

// workDayOpener is the grid's cell hrefs for a unit's week; shape is the page's (workDayAsk.shape).
func workDayOpener(unit uuid.UUID, week workweek.Week, shape workHoursShape) func(employee uuid.UUID, day workweek.Date, mode string, zebra bool) string {
	return func(employee uuid.UUID, day workweek.Date, mode string, zebra bool) string {
		return workDayURL(unit, employee, day, mode, zebra, shape)
	}
}

func workDayModeWord(m workhours.DayMode) string {
	switch m {
	case workhours.DayElsewhere:
		return "elsewhere"
	case workhours.DayPerson:
		return "person"
	}
	return "unit"
}

// workDayView is the modal's view model from the read and the three questions after it (leave, rejected leave, void).
func (a *AdminAuth) workDayView(ctx context.Context, id httpx.AdminIdentity, ask workDayAsk, d workhours.Day) components.WorkDayView {
	// workDayRead refuses a day without its zone, so zone is the business's.
	zone := d.Zone
	q := ask.q
	mode := workDayModeWord(q.Mode)
	v := components.WorkDayView{
		Href: workDayURL(ask.unit.ID(), q.EmployeeID, q.Day, mode, ask.zebra, ask.shape),
		Name: d.Row.Name, Position: d.Position,
		Fields: components.WorkDayFields{Employee: q.EmployeeID.String(), Day: q.Day.String(), Unit: ask.unit.ID().String(),
			Mode: mode},
		Worked: shiftplan.FormatScreen(d.Worked), TooMany: d.TooMany,
	}
	if ask.zebra {
		v.Fields.Zebra = "1"
	}
	v.Fields.Columns, v.Fields.Planned = ask.shape.columnsValue(), ask.shape.plannedValue()
	person := q.Mode == workhours.DayPerson
	// everyVenue: the person mode lists every venue's punches only in a view of the whole business; a branch's lists
	// its own venues' and names the others in sentences, so its head and its review panel say so (no claim of a
	// whole the branch does not see).
	everyVenue := person && q.View.All()
	switch {
	case everyVenue:
		// No unit: the card's day, every venue (choice 9).
		v.Href, v.Fields.Unit = workDayPersonURL(q.EmployeeID, q.Day), ""
		v.Sub = dayHead(q.Day) + " · every venue"
	case person:
		v.Href, v.Fields.Unit = workDayPersonURL(q.EmployeeID, q.Day), ""
		v.Sub = dayHead(q.Day) + " · your venues"
	case q.Mode == workhours.DayElsewhere:
		v.Sub = dayHead(q.Day) + " · elsewhere"
	default:
		v.Sub = dayHead(q.Day) + " · " + ask.unit.Name()
	}
	headOffice := permission.HeadOffice(ask.actor)
	if d.Locked {
		v.Locked = workDayLockedBranch
		if headOffice {
			v.Locked = workDayLockedHeadOffice
		}
	}
	if d.Window {
		v.Start.Value = clockOf(d.Cutoff)
		v.Window = d.Start.In(zone).Format("15:04") + " → " + d.End.In(zone).Format("15:04")
		if workweek.DateIn(d.End, zone) != workweek.DateIn(d.Start, zone) {
			v.Window += " next day"
		}
	}
	if a.businessDays != nil && mayChangeBusinessDay(id, tenant.CutoffPerson) {
		v.Start.Editor, v.Start.OnlyAction, v.Start.OnwardAction = true, workDayStartOnlyHref, workDayStartOnwardHref
	}
	switch q.Mode {
	case workhours.DayUnit, workhours.DayPerson:
		// The person mode's warnings are the engine's on the records it lists (the reader's), the card's mark.
		v.Review = workDayReview(d, zone)
		if v.Review != nil {
			v.Review.EveryVenue, v.Review.YourVenues = everyVenue, person && !everyVenue
		}
	default:
		v.Band, v.BandNote = workDayBand(d)
	}
	for _, h := range d.Hidden {
		v.Hidden = append(v.Hidden, "These punches are on "+h.Name+"'s Work Hours ("+shiftplan.FormatScreen(h.Minutes)+").")
	}

	buttons := a.workDayVoidable(ctx, id, q, d)
	canAdd := func(venue uuid.UUID) bool {
		return venue != uuid.Nil && !d.Locked &&
			permission.Decide(ask.actor, permission.ActManualPunchAdd, permission.Target{Locations: []uuid.UUID{venue}}).Allow
	}
	// The dialog's write is drawn where it can be written (M17-30): an open week, a resolved work day, a day inside the
	// manual record's bound, and a venue of the scope the writer may file at.
	writable := a.workDayManualOn(id.TenantID()) && !d.Locked && d.Window && !a.workDayTooOld(d)
	var venues []shifts.GridUnit
	if writable {
		// A failed read of the active venues draws no Add and no Accept (logged inside, never echoed).
		venues, _ = a.workDayVenues(ctx, ask)
	}
	suggest := map[int]string{}
	accept := map[int]*components.WorkDayAccept{}
	for _, s := range d.Suggestions {
		if canAdd(s.VenueID) {
			at := s.At.In(zone).Format("15:04")
			suggest[s.Row] = "Suggested check-in: " + at + ", from the planned shift."
			// Accept only where the dialog's own rebuild of the shown clock is the suggestion's instant (B1). Since
			// SuggestCheckIns keeps a candidate inside [H(D), H(D+1)) this should not trip; it stays as defence in depth
			// -- the shown clock is rebuilt by the write's own path, so a reader and a writer that ever disagree on the
			// day start draw no Accept rather than one that files another instant.
			if writable && slices.ContainsFunc(venues, func(v shifts.GridUnit) bool { return v.LocationID == s.VenueID }) &&
				a.workDayAcceptable(ctx, ask, s, at) {
				accept[s.Row] = &components.WorkDayAccept{Action: workDayManualHref, Time: at, Venue: s.VenueID.String()}
			}
		}
	}
	decidable := a.workDayDecidable(ctx, id, d)
	for i, r := range d.Rows {
		row := components.WorkDayRow{In: workDaySideOf(r.In, zone, buttons), Out: workDaySideOf(r.Out, zone, buttons),
			Undirected: workDaySideOf(r.Undirected, zone, buttons), Suggest: suggest[i], Accept: accept[i]}
		for _, side := range []*components.WorkDaySide{row.In, row.Out, row.Undirected} {
			if side != nil && decidable[side.ID] {
				side.Decide, side.DecideAction = true, workDayDecideHref
			}
		}
		v.Rows = append(v.Rows, row)
	}
	for _, s := range d.Shifts {
		v.Shifts = append(v.Shifts, clockOf(time.Duration(s.Start)*time.Minute)+" → "+clockOf(time.Duration(s.End%1440)*time.Minute)+" · "+s.Unit)
	}
	v.AddHref = workDayAddHref(ask, writable, venues)
	a.workDayLeave(ctx, id, q, d, &v)
	return v
}

// workDayLeave is the leave section, the other units' labels on the day and the day's rejected leave: the leave's own
// readers, after the gate. The other units' labels are EditorLeave's Others (choice 8; leave's one view definition --
// the type only when the record is in the reader's view): EditorLeave does not check that the unit is the reader's,
// and the door has (the card's trap). Any of the three failing is the leave section's one sentence, never another 404:
// the door already answered who may open the day.
func (a *AdminAuth) workDayLeave(ctx context.Context, id httpx.AdminIdentity, q workhours.DayQuery, d workhours.Day, v *components.WorkDayView) {
	if a.workHours.leave == nil {
		return
	}
	actor := id.Admin.Actor()
	typedElsewhere := map[leaverules.Code]bool{}
	var el leave.EditorLeave
	var err error
	if q.Mode != workhours.DayPerson {
		// The other units' labels are a unit's question; the person mode has no unit and draws the record itself.
		el, err = a.workHours.leave.EditorLeave(ctx, actor, leave.EditorQuery{EmployeeID: q.EmployeeID, Day: q.Day,
			Unit: shifts.Unit{LocationID: q.Unit.LocationID, DepartmentID: q.Unit.DepartmentID}, Side: leaverules.Actual})
	}
	if err != nil {
		// The error is the domain's (no reason, no note): safe to log.
		a.log.Warn("panel: could not read the work day's labels at other units", "err", err)
		v.Problem = workDayLeaveFailed
	} else {
		for _, o := range el.Others {
			if o.Day != q.Day {
				continue
			}
			unit := o.Venue
			if o.Department != "" {
				unit += " · " + o.Department
			}
			line := components.WorkDayOtherLabel{Unit: unit}
			if o.Code != "" {
				line.Code, line.Word = string(o.Code), shiftLabelWords[shifts.LabelKind(o.Code)]
				typedElsewhere[o.Code] = true
			}
			v.OtherLabels = append(v.OtherLabels, line)
		}
	}
	ql, err := a.workHours.leave.QuickLeave(ctx, actor, q.EmployeeID, q.Day, d.Locked)
	if err != nil {
		// The error is the domain's (no reason, no note): safe to log. The rest of the modal stands.
		a.log.Warn("panel: could not read the work day's leave", "err", err)
		v.Problem = workDayLeaveFailed
	} else {
		lv := leaveQuickView(ql, q.EmployeeID, q.Day)
		lv.ConfirmAction = leaveConfirmHref
		if ql.Locked {
			lv.Locked = v.Locked
		}
		for _, t := range ql.Types {
			if !t.Open && t.Reason == leaverules.ReasonPunched {
				lv.Help = workDayPunchedHelp
			}
		}
		v.Leave = &lv
		// A person has one live record a day: an in-view label of another unit IS the active record, drawn once, by
		// its badge and unit above.
		if ql.Active != "" && !typedElsewhere[ql.Active] {
			w := shiftLabelWords[shifts.LabelKind(ql.Active)]
			switch ql.ActiveStatus {
			case leaverules.Planned:
				w = "Planned: " + w
			case leaverules.Pending:
				w += " (waiting for approval)"
			}
			v.Labels = append(v.Labels, w)
		}
	}
	rejected, err := a.workHours.leave.RejectedLeave(ctx, actor, q.EmployeeID, workweek.Range{From: q.Day, Through: q.Day})
	if err != nil {
		// 🔴 never the records' reasons: the domain's error carries none.
		a.log.Warn("panel: could not read the work day's rejected leave", "err", err)
		return
	}
	for _, rj := range rejected {
		line := components.WorkDayRejected{Word: shiftLabelWords[shifts.LabelKind(rj.Code)], Range: dayMonth(rj.From)}
		if rj.Through != rj.From {
			line.Range += " — " + dayMonth(rj.Through)
		}
		if rj.ReasonShown {
			line.Reason = rj.Reason
		}
		v.Rejected = append(v.Rejected, line)
	}
}

// voidGroup is one (person, week) question to Voidable.
type voidGroup struct {
	employee uuid.UUID
	week     workweek.Week
	ids      []uuid.UUID
}

// voidButtons asks Voidable once per group and returns each id's class. A group the void answers ErrUnknownRecord
// (a record of it is out of the reader's scope) or ErrNotAvailable (the switch is off) draws no bin and is no error; any
// other error is logged and draws no bin. One group's answer never drops another's.
func voidButtons(ctx context.Context, v panelVoidable, actor void.Actor, groups []voidGroup, log func(err error)) map[uuid.UUID]void.Class {
	out := map[uuid.UUID]void.Class{}
	if v == nil {
		return out
	}
	for _, g := range groups {
		if len(g.ids) == 0 {
			continue
		}
		rows, err := v.Voidable(ctx, actor, g.ids)
		switch {
		case err == nil:
			for _, row := range rows {
				out[row.ID] = row.Class
			}
		case errors.Is(err, void.ErrUnknownRecord), errors.Is(err, void.ErrNotAvailable):
		default:
			log(err)
		}
	}
	return out
}

// workDayVoidable asks the void about the day's own-venue punches, grouped by (person, week): the modal is one person's
// one business day, so it is one group today -- the grouping is the rule, not the count.
func (a *AdminAuth) workDayVoidable(ctx context.Context, id httpx.AdminIdentity, q workhours.DayQuery, d workhours.Day) map[uuid.UUID]void.Class {
	if a.workHours.voidable == nil {
		return nil
	}
	var groups []voidGroup
	add := func(p *workhours.DayPunch) {
		if p == nil || p.Partner {
			return
		}
		w := workweek.WeekOf(q.Day)
		i := slices.IndexFunc(groups, func(g voidGroup) bool { return g.employee == q.EmployeeID && g.week == w })
		if i < 0 {
			groups = append(groups, voidGroup{employee: q.EmployeeID, week: w})
			i = len(groups) - 1
		}
		groups[i].ids = append(groups[i].ids, p.ID)
	}
	for _, r := range d.Rows {
		add(r.In)
		add(r.Out)
		add(r.Undirected)
	}
	return voidButtons(ctx, a.workHours.voidable, id.Admin.Actor(), groups, func(err error) {
		a.log.Warn("panel: could not ask which records may be voided", "err", err)
	})
}

// workDaySideOf is one punch as the modal draws it. A partner venue's punch draws no evidence (K-39) and no bin. The bin
// is the void's own answer and nothing else (choice 11): Voidable answers ClassWeekLocked on the record's own unit-week,
// which is the lock the write obeys -- the modal's lock flag (the home unit's week, else the page's) is not asked here.
func workDaySideOf(p *workhours.DayPunch, zone *time.Location, buttons map[uuid.UUID]void.Class) *components.WorkDaySide {
	if p == nil {
		return nil
	}
	s := &components.WorkDaySide{ID: p.ID.String(), Dir: p.Direction.String(), Time: p.At.In(zone).Format("15:04"),
		Area: p.VenueName, Manual: p.Manual, VoidAction: workDayVoidHref}
	switch p.Direction {
	case parity.In:
		s.DirWord = "In"
	case parity.Out:
		s.DirWord = "Out"
	}
	switch p.Approval {
	case workhours.Pending:
		s.Approval, s.Tone = "Pending", "pending"
	case workhours.Approved:
		s.Approval, s.Tone = "Approved", "approved"
	case workhours.Rejected:
		s.Approval, s.Tone = "Rejected", "rejected"
	}
	if p.Partner {
		return s
	}
	s.Channel = workDayChannels[p.Channel]
	for _, w := range p.Warnings {
		s.Warnings = append(s.Warnings, workDayWarning(w))
	}
	switch buttons[p.ID] {
	case void.ClassVoided:
		s.Void = true
	case void.ClassOwnRecord:
		s.VoidNote = voidSentenceOwn
	}
	return s
}

// workDayChannels are the channel chips (a manual record carries its ⚠ Manual mark instead).
var workDayChannels = map[string]string{"nfc": "NFC", "qr": "QR", "qr_live": "Live QR"}

// workDayWarning words one review warning of a punch.
func workDayWarning(w parity.Warning) string {
	switch w.Kind {
	case parity.ParityMismatch:
		return "Recorded as a check-" + w.Direction.String() + ", but it pairs as a check-" + w.Role.String() + "."
	case parity.EmployeeDirection:
		return "The employee chose this direction."
	}
	return ""
}

// workDayReview is the unit mode's review panel: the day's warnings and the Q70 bit; nil when there is nothing. The
// count is the punches under review (a punch with two warnings is one punch), as the grid's ring counts them; the Q70
// bit is a line of its own and no punch.
func workDayReview(d workhours.Day, zone *time.Location) *components.WorkDayReview {
	var flagged [][16]byte
	for _, w := range d.Warnings {
		if !slices.Contains(flagged, w.PunchID) {
			flagged = append(flagged, w.PunchID)
		}
	}
	if len(flagged) == 0 && !d.LeaveOnPunchedDay {
		return nil
	}
	out := &components.WorkDayReview{Count: "To review"}
	switch n := len(flagged); n {
	case 0:
	case 1:
		out.Count = "1 punch to review"
	default:
		out.Count = strconv.Itoa(n) + " punches to review"
	}
	for _, w := range d.Warnings {
		out.Items = append(out.Items, w.At.In(zone).Format("15:04")+" — "+workDayWarning(w))
	}
	if d.LeaveOnPunchedDay {
		out.Items = append(out.Items, "Leave is marked on this day, and it has punches: the punches count.")
	}
	return out
}

// workDayBand is the elsewhere mode's band: the one venue the list is scoped to, or the several it is not.
func workDayBand(d workhours.Day) (string, string) {
	switch {
	case d.ScopedTo != "":
		return "Worked at " + d.ScopedTo, "Counts on " + d.ScopedTo + "'s Work Hours."
	case len(d.ElsewhereVenues) > 0:
		return "Worked at " + strings.Join(d.ElsewhereVenues, ", "), "Counts on each venue's own Work Hours."
	}
	return "Worked elsewhere", ""
}

// ---------------------------------------------------------------------------------------------------- the writes --

// workDayForm bounds and parses a modal press; it answers and reports false when the form cannot be read.
func (a *AdminAuth) workDayForm(w http.ResponseWriter, r *http.Request) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxWorkDayForm)
	if err := r.ParseForm(); err != nil {
		a.log.Warn("panel work day press refused: the form could not be read")
		http.Error(w, "bad form", http.StatusBadRequest)
		return false
	}
	return true
}

// workDayVoid is the bin's Confirm: the modal's gate, the void's boundary (a reason is required -- refused before the
// write is asked), the void's one write, then the modal and the person's grid row read again.
func (a *AdminAuth) workDayVoid(w http.ResponseWriter, r *http.Request) {
	id := httpx.AdminOf(r)
	if !a.workDayOn(id.TenantID()) {
		http.NotFound(w, r)
		return
	}
	if !a.workDayForm(w, r) {
		return
	}
	ask, ok := a.workDayGate(w, r, r.PostForm)
	if !ok {
		return
	}
	d, ok := a.workDayRead(w, r, ask.bare())
	if !ok {
		return
	}
	ask.settle(d)
	if a.voids == nil {
		a.workDayAnswer(w, r, http.StatusServiceUnavailable, ask, d, nil, voidSentenceUnavailable, false)
		return
	}
	if len(r.PostForm["id"]) != 1 || len(r.PostForm["reason"]) > 1 {
		a.workDayAnswer(w, r, http.StatusBadRequest, ask, d, nil, voidSentenceUnreadable, false)
		return
	}
	if id, err := uuid.Parse(r.PostForm.Get("id")); err == nil && !workDayLists(d, id) {
		// A record the modal does not list is a record this door does not know: the door's one 404, before the
		// reason is looked at and before the void is asked (the disclosure order). An id that is not one is the
		// boundary's 400 below.
		a.renderProblem(w, r, http.StatusNotFound, workDayUnknown(ask))
		return
	}
	req, err := void.Parse(r.PostForm["id"], r.PostForm.Get("reason"))
	if err == nil && req.Reason == "" {
		err = void.ErrInvalid
	}
	if err != nil {
		a.log.Info("panel void refused", "class", "invalid", "status", http.StatusBadRequest)
		a.workDayAnswer(w, r, http.StatusBadRequest, ask, d, nil, voidSentenceUnreadable, false)
		return
	}
	got, err := a.voids.Void(r.Context(), id.Admin.Actor(), req.IDs[0], req.Reason)
	if err != nil {
		status, class, sentence := voidAnswer(err, a.lockedUnitName(r.Context(), httpx.AdminOf(r), err))
		if status >= http.StatusInternalServerError {
			a.log.Error("panel: could not void a record", "class", class, "status", status, "err", err)
		} else {
			a.log.Info("panel void refused", "class", class, "status", status)
		}
		if after, ok := a.workDayReread(r, ask); ok {
			d = after
		}
		a.workDayAnswer(w, r, status, ask, d, nil, sentence, true)
		return
	}
	a.log.Info("panel: voided a record", "record_id", got.ID, "void_id", got.VoidID)
	if after, ok := a.workDayReread(r, ask); ok {
		d = after
	}
	a.workDayAnswer(w, r, http.StatusOK, ask, d, &components.DayCutoffOutcome{Tone: components.ToneOK, Heading: "Done", Text: workDayVoided}, "", true)
}

// workDayLists reports whether id is one of the day's listed own-venue punches -- the rows the modal could draw a bin
// on. A partner venue's punch is listed for head office but is never voidable, so it is not one.
func workDayLists(d workhours.Day, id uuid.UUID) bool {
	for _, r := range d.Rows {
		for _, p := range []*workhours.DayPunch{r.In, r.Out, r.Undirected} {
			if p != nil && !p.Partner && p.ID == id {
				return true
			}
		}
	}
	return false
}

// workDayReread reads the day again after a write; a failure keeps the read from before the write (the write's answer
// is still said) and is logged.
func (a *AdminAuth) workDayReread(r *http.Request, ask workDayAsk) (workhours.Day, bool) {
	d, err := a.workDayDay(r.Context(), ask)
	if err != nil {
		a.log.Warn("panel: could not read the work day again after a write", "err", err)
		return workhours.Day{}, false
	}
	if d.Zone == nil {
		a.log.Error("panel: the work day came without the business's zone")
		return workhours.Day{}, false
	}
	return d, true
}

// workDayStartOnly is "Day starts at" for this day only: the person's exception on the day (M17-28's SetException).
func (a *AdminAuth) workDayStartOnly(w http.ResponseWriter, r *http.Request) {
	a.workDayStart(w, r, func(ctx context.Context, id httpx.AdminIdentity, employee uuid.UUID, day workweek.Date, value *time.Duration) error {
		_, err := a.businessDays.SetException(ctx, tenant.ExceptionCutoffCommand{TenantID: id.TenantID(), ActorID: id.Admin.AdminUserID,
			Actor: id.Admin.Actor(), EmployeeID: employee, Day: day, Value: value})
		return err
	})
}

// workDayStartOnward is "Day starts at" from this day onwards: the person's dated history (M17-28's SetPersonFrom).
func (a *AdminAuth) workDayStartOnward(w http.ResponseWriter, r *http.Request) {
	a.workDayStart(w, r, func(ctx context.Context, id httpx.AdminIdentity, employee uuid.UUID, day workweek.Date, value *time.Duration) error {
		_, err := a.businessDays.SetPersonFrom(ctx, tenant.PersonCutoffCommand{TenantID: id.TenantID(), ActorID: id.Admin.AdminUserID,
			Actor: id.Admin.Actor(), EmployeeID: employee, From: day, Value: value})
		return err
	})
}

// workDayStart is the two day-start presses: head office's (the inventory's class, then mayChangeBusinessDay again),
// the modal's gate, the time, the write, then the modal and the row read again with the outcome's sentence -- the
// business day block's own sentences (businessDayOutcomeOf), the lock's sentence for a locked range.
func (a *AdminAuth) workDayStart(w http.ResponseWriter, r *http.Request,
	write func(ctx context.Context, id httpx.AdminIdentity, employee uuid.UUID, day workweek.Date, value *time.Duration) error) {
	id := httpx.AdminOf(r)
	if !a.workDayOn(id.TenantID()) {
		http.NotFound(w, r)
		return
	}
	if !mayChangeBusinessDay(id, tenant.CutoffPerson) {
		a.renderProblem(w, r, http.StatusForbidden, problemHeadOfficeOnly)
		return
	}
	if a.businessDays == nil {
		a.renderProblem(w, r, http.StatusServiceUnavailable, problemBusinessDayUnavailable)
		return
	}
	if !a.workDayForm(w, r) {
		return
	}
	ask, ok := a.workDayGate(w, r, r.PostForm)
	if !ok {
		return
	}
	d, ok := a.workDayRead(w, r, ask.bare())
	if !ok {
		return
	}
	ask.settle(d)
	value, ok := parseCutoffValue(r.PostForm.Get("cutoff"))
	if !ok || value == nil {
		a.workDayAnswer(w, r, http.StatusBadRequest, ask, d, businessDayOutcomeOf("bad-time"), "", false)
		return
	}
	err := write(r.Context(), id, ask.q.EmployeeID, ask.q.Day, value)
	status, word := http.StatusOK, ""
	switch {
	case err == nil:
		word = "saved"
		a.log.Info("panel work day start saved", "subject_id", ask.q.EmployeeID, "actor_id", id.Admin.AdminUserID, "day", ask.q.Day.String())
	case errors.Is(err, tenant.ErrSameDayCutoff):
		word = "same"
	case errors.Is(err, tenant.ErrCutoffFromFuture):
		status, word = http.StatusConflict, "future"
	case errors.Is(err, tenant.ErrOwnCardField):
		a.log.Warn("panel work day start refused: a manager's own protected field", "actor_id", id.Admin.AdminUserID)
		status, word = http.StatusForbidden, "own-card"
	case errors.Is(err, tenant.ErrDayCutoff):
		status, word = http.StatusBadRequest, "bad-time"
	case errors.Is(err, tenant.ErrUnknownEmployee):
		// The person mode's door is the card's: its one 404 (a person gone between the gate and the write).
		a.renderProblem(w, r, http.StatusNotFound, workDayUnknown(ask))
		return
	default:
		// The week lock's refusals (a locked unit-week in the change's reach -- "from this day onwards" can meet a
		// later week from an open one --, a locker holding the key, a unit that moved under the write) are answers:
		// the lock's own sentence, which names the locked week, and the next step for head office (the press is
		// head office's alone).
		if status, class, sentence, ok := weekLockAnswer(err, a.lockedUnitName(r.Context(), httpx.AdminOf(r), err)); ok {
			a.log.Warn("panel work day start refused: the week lock", "class", class, "status", status)
			problem := sentence + " Nothing was changed."
			if class == "week_locked" {
				problem += " " + weekHintHeadOffice
			}
			a.workDayAnswer(w, r, status, ask, d, nil, problem, false)
			return
		}
		a.log.Error("panel: could not save the work day's start", "err", err)
		a.workDayAnswer(w, r, http.StatusInternalServerError, ask, d, nil, "The day's start could not be saved. Nothing was changed; try again.", false)
		return
	}
	if after, ok := a.workDayReread(r, ask); ok {
		d = after
	}
	a.workDayAnswer(w, r, status, ask, d, businessDayOutcomeOf(word), "", true)
}
