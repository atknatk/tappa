package handler

// shifts.go -- THE SHIFTS PAGE (M17-16; docs/plan/m17-ik.md M17-16, PAGES §A.2-§A.6, HR-REF §2.9, §2.11): one
// unit's week of planned shifts, the unit picker, the column menu and the plan's log.
//
// THE SCOPE (M17-04). Every route is in the inventory (scope.go): the two reads and the unit choice are scoped, the
// column choice is free (it is one's own display preference, and only head office has a menu to press). The picker
// lists the units of the member's SCOPE -- every unit for head office, the scope's venues and their departments for
// a branch manager -- filtered inside the statement; a ?unit= outside that list and a unit that does not exist get
// the same 404, so the answer says nothing about a unit outside the scope. The unit is asked of the matrix again
// before the grid is read (ActShiftRead on the unit's venue). A visitor from outside the scope is drawn with the
// three limited fields (name, code, home unit), and a row links the card only when the card's own route opens for
// the request's view (the header's branch, viewOf).
//
// TWO VIEWS (the card): a branch manager reads the weekly column as "Sum" and is drawn no Fixed, no Overtime and no
// column menu -- and the column preference is not read for them. The owner and head office read "Planned Hours" and
// the two columns the menu turns on and off (both shown by default).
//
// A CELL IS A BUTTON only in an open week the member may plan (ActShiftPlan): it carries the person and the day, and
// fetches M17-17's editor (shiftedit.go). In a locked week the band says so and no cell is a button (HR-REF §2.5: the
// lock is the plan's).

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/domain/shiftplan"
	"github.com/atknatk/tappa/internal/domain/shifts"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/httpx"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/web/templates/pages"
)

// The Shifts page's routes.
var (
	shiftsHref        = mustSectionHref(pages.TabShifts)
	shiftsLogHref     = shiftsHref + "/log"
	shiftsUnitHref    = shiftsHref + "/unit"
	shiftsColumnsHref = shiftsHref + "/columns"
)

// panelShiftGrid is the slice of shifts.Service the page reads.
type panelShiftGrid interface {
	Units(ctx context.Context, tenantID uuid.UUID, view permission.View) ([]shifts.GridUnit, error)
	Grid(ctx context.Context, q shifts.GridQuery, u shifts.GridUnit) (shifts.Grid, error)
	Log(ctx context.Context, tenantID uuid.UUID, f shifts.LogFilter) ([]shifts.LogEntry, []shifts.LogWriter, error)
	Today(ctx context.Context, tenantID uuid.UUID) (workweek.Date, *time.Location, error)
}

// ShiftGrid gives the panel the Shifts page's reads (M17-16). Nil: the tab is not drawn and the page says the plan
// is not available.
func ShiftGrid(g panelShiftGrid) AdminAuthOption {
	return func(a *AdminAuth) {
		if !isNil(g) {
			a.shiftGrid = g
		}
	}
}

// panelDivisor is the slice of internal/domain/leave's settings reader the Shifts page reads (M17-23 choice 6): the
// business's leave divisor, the preset's when it wrote none. M17-24's screen writes it; the reader does not change.
type panelDivisor interface {
	LeaveDivisor(ctx context.Context, tenantID uuid.UUID) (int, error)
}

// HRDivisor gives the Shifts page the business's leave divisor (M17-23). Nil: the contract split divides by
// workweek.DefaultLeaveDivisor.
func HRDivisor(d panelDivisor) AdminAuthOption {
	return func(a *AdminAuth) {
		if !isNil(d) {
			a.divisor = d
		}
	}
}

// panelColumns is the slice of adminauth.Preferences the column menu uses (M17-10's shifts.columns).
type panelColumns interface {
	Columns(ctx context.Context, r adminauth.Resolved, key adminauth.ColumnsKey) (map[string]bool, error)
	SetColumns(ctx context.Context, r adminauth.Resolved, key adminauth.ColumnsKey, cols map[string]bool) error
}

// PanelColumns gives the panel the members' column preferences (M17-10). Nil: the menu is drawn with its defaults
// and a press changes nothing.
func PanelColumns(p panelColumns) AdminAuthOption {
	return func(a *AdminAuth) {
		if !isNil(p) {
			a.columns = p
		}
	}
}

// The column menu's two names (adminauth's column-name shape).
const (
	shiftsColumnFixed    = "fixed_hours"
	shiftsColumnOvertime = "overtime"
)

// maxShiftsForm bounds the page's two small forms.
const maxShiftsForm = 4 << 10

// The calendar the page accepts: a ?week= or a log date outside it is a 400, before anything is read.
const (
	shiftsFirstYear = 2000
	shiftsLastYear  = 2099
)

var (
	// problemShiftUnit is the ONE answer to a unit outside the scope and a unit that is not there.
	problemShiftUnit = pages.ProblemView{
		Title:   "This unit is not available",
		Message: "It is not one of the units you can open here, or it is no longer there. Nothing was changed.",
		Hint:    "Choose a unit from the list on the Shifts page.",
	}
	problemShiftWeek = pages.ProblemView{
		Title:   "That week could not be read",
		Message: "The week must be a date in the form YYYY-MM-DD between 2000 and 2099. Nothing was changed.",
		Hint:    "Use the week buttons on the Shifts page.",
	}
)

// shiftsScope is the units the member may open: head office's every unit, a branch manager's scope. It is not the
// header's branch: the picker offers every unit of the scope (the card's choice, recorded).
func shiftsScope(id httpx.AdminIdentity) (permission.View, error) {
	if !id.Live() {
		return permission.View{}, errNoView
	}
	actor := reviewActor(id.Admin)
	if permission.HeadOffice(actor) {
		return permission.ViewAll(), nil
	}
	if permission.Branch(actor) {
		return permission.ViewOf(actor.Scope.Locations...), nil
	}
	return permission.View{}, errNoView
}

// shiftsURL is the page's address for a unit's week.
func shiftsURL(unit uuid.UUID, week workweek.Week) string { return unitWeekURL(shiftsHref, unit, week) }

// unitWeekURL is a unit-week page's address (the Shifts and the Work Hours pages').
func unitWeekURL(base string, unit uuid.UUID, week workweek.Week) string {
	q := url.Values{}
	q.Set("unit", unit.String())
	q.Set("week", week.Monday().String())
	return base + "?" + q.Encode()
}

// shiftsDate reads a date the page accepts.
func shiftsDate(raw string) (workweek.Date, bool) {
	d, err := workweek.ParseDate(raw)
	if err != nil || d.Year < shiftsFirstYear || d.Year > shiftsLastYear {
		return workweek.Date{}, false
	}
	return d, true
}

// shiftsSection draws the page.
func (a *AdminAuth) shiftsSection(w http.ResponseWriter, r *http.Request) {
	id := httpx.AdminOf(r)
	if a.shiftGrid == nil {
		v := pages.ShiftsView{PanelChrome: a.chrome(r, pages.TabShifts)}
		shiftsTitle(&v.PanelChrome)
		a.renderPanel(w, r, http.StatusOK, v.PanelChrome, pages.AdminShifts(v))
		return
	}
	scope, err := shiftsScope(id)
	if err != nil {
		a.log.Error("panel: could not decide the shift plan's scope", "err", err)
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
			a.renderProblem(w, r, http.StatusBadRequest, problemShiftWeek)
			return
		}
	}
	units, unitsErr := a.shiftGrid.Units(r.Context(), id.TenantID(), scope)
	var unit shifts.GridUnit
	selected := false
	if unitsErr == nil {
		if raw := q.Get("unit"); raw != "" {
			u, found := shiftsUnitOf(units, raw)
			if !found {
				a.renderProblem(w, r, http.StatusNotFound, problemShiftUnit)
				return
			}
			unit, selected = u, true
		} else if u, found := a.storedShiftsUnit(r, id, units); found {
			unit, selected = u, true
		}
	}
	actor := reviewActor(id.Admin)
	target := permission.Target{Locations: []uuid.UUID{unit.LocationID}}
	if selected && !permission.Decide(actor, permission.ActShiftRead, target).Allow {
		a.renderProblem(w, r, http.StatusNotFound, problemShiftUnit)
		return
	}

	v := pages.ShiftsView{PanelChrome: a.chrome(r, pages.TabShifts), Available: true, LogHref: shiftsLogHref}
	shiftsTitle(&v.PanelChrome)
	v.BranchView = !permission.HeadOffice(actor)
	v.Picker = pages.ShiftsPicker{Action: shiftsUnitHref, Open: !selected}
	if !asked.Zero() {
		v.Picker.Week = workweek.WeekOf(asked).Monday().String()
	}
	for _, u := range units {
		shiftsPickerAdd(&v.Picker, u, selected && u.Is(unit.Unit))
	}
	if unitsErr != nil {
		a.log.Error("panel: could not read the shift plan's units", "err", unitsErr)
		v.Failed, v.RetryHref = true, r.URL.RequestURI()
		a.renderPanel(w, r, http.StatusServiceUnavailable, v.PanelChrome, pages.AdminShifts(v))
		return
	}
	if !selected {
		a.renderPanel(w, r, http.StatusOK, v.PanelChrome, pages.AdminShifts(v))
		return
	}
	today, _, err := a.shiftGrid.Today(r.Context(), id.TenantID())
	if err != nil {
		a.log.Error("panel: could not read the business's day for the shift plan", "err", err)
		v.Failed, v.RetryHref = true, r.URL.RequestURI()
		a.renderPanel(w, r, http.StatusServiceUnavailable, v.PanelChrome, pages.AdminShifts(v))
		return
	}
	week := workweek.WeekOf(today)
	if !asked.Zero() {
		week = workweek.WeekOf(asked)
	}
	v.Selected, v.UnitName = true, unit.Name()
	v.CanPlan = permission.Decide(actor, permission.ActShiftPlan, target).Allow
	v.Week = shiftsWeekNav(unit.ID(), week, workweek.WeekOf(today))
	v.Export = pages.ShiftsExport{
		Totals: shiftsPDFURL(unit.ID(), week, shiftsPDFTotals), Share: shiftsPDFURL(unit.ID(), week, shiftsPDFShare),
	}
	v.Columns = pages.ShiftsColumns{Action: shiftsColumnsHref, Unit: unit.ID().String(), Week: week.Monday().String()}
	if !v.BranchView {
		v.ShowFixed, v.ShowOvertime = a.shiftsColumns(r, id)
		v.FixedTip, v.OvertimeTip = shiftsFixedTip, shiftsOvertimeTip
	}
	// The divisor is head office's alone to need (the split; a branch manager's grid draws "Sum"). A read that fails
	// fails the page: a split by the wrong divisor would be a wrong number, not a missing one.
	divisor := 0
	if !v.BranchView && a.divisor != nil {
		if divisor, err = a.divisor.LeaveDivisor(r.Context(), id.TenantID()); err != nil {
			a.log.Error("panel: could not read the leave divisor for the shift plan", "err", err)
			v.Failed, v.RetryHref = true, r.URL.RequestURI()
			a.renderPanel(w, r, http.StatusServiceUnavailable, v.PanelChrome, pages.AdminShifts(v))
			return
		}
	}
	g, err := a.shiftGrid.Grid(r.Context(), shifts.GridQuery{
		TenantID: id.TenantID(), Unit: unit.Unit, Week: week, View: scope, CardView: cardView, Split: !v.BranchView,
		Divisor: divisor,
	}, unit)
	if err != nil {
		a.log.Error("panel: could not read the shift plan", "err", err)
		v.Failed, v.RetryHref = true, r.URL.RequestURI()
		a.renderPanel(w, r, http.StatusServiceUnavailable, v.PanelChrome, pages.AdminShifts(v))
		return
	}
	shiftsFill(&v, g)
	v.Tools = a.shiftsTools(r, id, scope, unit, g, v.CanPlan, v.BranchView)
	a.shiftsEditing(&v, actor, unit, week)
	// M17-17: an open week with an editor loads the page's scripts under the scripted policy (shiftedit.go); every
	// other state of the page keeps the unwidened one.
	if v.Scripted() {
		a.renderScripted(w, r, http.StatusOK, v.PanelChrome, pages.AdminShifts(v))
		return
	}
	a.renderPanel(w, r, http.StatusOK, v.PanelChrome, pages.AdminShifts(v))
}

func shiftsTitle(c *pages.PanelChrome) {
	c.Title = "Shifts"
	c.Kicker = "The plan"
}

// shiftsUnitOf finds the ?unit= value among the scope's units.
func shiftsUnitOf(units []shifts.GridUnit, raw string) (shifts.GridUnit, bool) {
	want, err := uuid.Parse(raw)
	if err != nil {
		return shifts.GridUnit{}, false
	}
	for _, u := range units {
		if u.ID() == want {
			return u, true
		}
	}
	return shifts.GridUnit{}, false
}

// storedShiftsUnit is the member's stored unit (M17-10's shifts.unit) when it is still one of the scope's units. A
// read that fails is logged and selects nothing (the picker opens): a preference never widens a read.
func (a *AdminAuth) storedShiftsUnit(r *http.Request, id httpx.AdminIdentity, units []shifts.GridUnit) (shifts.GridUnit, bool) {
	return a.storedPanelUnit(r, id, units, adminauth.PrefShiftsUnit)
}

// storedPanelUnit is storedShiftsUnit for any unit key (the Work Hours page's too, M17-34).
func (a *AdminAuth) storedPanelUnit(r *http.Request, id httpx.AdminIdentity, units []shifts.GridUnit, key adminauth.UnitKey) (shifts.GridUnit, bool) {
	if a.prefs == nil {
		return shifts.GridUnit{}, false
	}
	c, err := a.prefs.Unit(r.Context(), id.Admin, key)
	if err != nil {
		a.log.Error("panel: could not read the stored unit", "key", string(key), "err", err)
		return shifts.GridUnit{}, false
	}
	if !c.Selected {
		return shifts.GridUnit{}, false
	}
	stored := shifts.Unit{LocationID: c.Unit.LocationID, DepartmentID: c.Unit.DepartmentID}
	for _, u := range units {
		if u.Is(stored) {
			return u, true
		}
	}
	return shifts.GridUnit{}, false
}

// The Fixed Hours and Overtime headers' hints (M17-39 choice 8, T12 (a)): the two Fixeds keep their two meanings -- this
// page's is the plan's budget (paid leave in the plan, the home unit first), Work Hours' the week's obligation -- and the
// hint names this one's. Only the hint changes; the figures are M17-16's.
const (
	shiftsFixedTip    = "Planned against the weekly contract, less paid leave in the plan, home unit first."
	shiftsOvertimeTip = "Planned hours less Fixed Hours, this unit's share."
)

// shiftsColumns is the menu's state: both shown unless the member turned one off. A read that fails shows both.
func (a *AdminAuth) shiftsColumns(r *http.Request, id httpx.AdminIdentity) (fixed, overtime bool) {
	if a.columns == nil {
		return true, true
	}
	cols, err := a.columns.Columns(r.Context(), id.Admin, adminauth.PrefShiftsColumns)
	if err != nil {
		a.log.Error("panel: could not read the shift plan's columns", "err", err)
		return true, true
	}
	shown := func(k string) bool {
		on, set := cols[k]
		return !set || on
	}
	return shown(shiftsColumnFixed), shown(shiftsColumnOvertime)
}

// shiftsPickerAdd puts a unit under its venue's group (the list's order keeps a venue's units together).
func shiftsPickerAdd(p *pages.ShiftsPicker, u shifts.GridUnit, selected bool) {
	label := u.Venue
	if u.Department != "" {
		label = u.Department
	}
	o := pages.ShiftsUnitOption{ID: u.ID().String(), Label: label, Selected: selected}
	// The group is the venue's id, never its name: two venues may share one (the third eye's note).
	location := u.LocationID.String()
	for i := range p.Groups {
		if p.Groups[i].Location == location {
			p.Groups[i].Options = append(p.Groups[i].Options, o)
			return
		}
	}
	p.Groups = append(p.Groups, pages.ShiftsUnitGroup{Location: location, Venue: u.Venue, Options: []pages.ShiftsUnitOption{o}})
}

// shiftsWeekNav is the week's navigation around week, with this week's three chips.
func shiftsWeekNav(unit uuid.UUID, week, this workweek.Week) pages.ShiftsWeekNav {
	return weekNavAt(shiftsHref, unit, week, this)
}

// weekNavAt is a unit-week page's navigation (the Shifts and the Work Hours pages').
func weekNavAt(base string, unit uuid.UUID, week, this workweek.Week) pages.ShiftsWeekNav {
	same := func(a, b workweek.Week) bool { return a.Monday().Compare(b.Monday()) == 0 }
	return pages.ShiftsWeekNav{
		Range:       dayMonth(week.Monday()) + " — " + dayMonth(week.Sunday()),
		LastHref:    unitWeekURL(base, unit, this.Prev()),
		ThisHref:    unitWeekURL(base, unit, this),
		NextHref:    unitWeekURL(base, unit, this.Next()),
		PrevHref:    unitWeekURL(base, unit, week.Prev()),
		ForwardHref: unitWeekURL(base, unit, week.Next()),
		Action:      base,
		Unit:        unit.String(),
		Monday:      week.Monday().String(),
		IsLast:      same(week, this.Prev()),
		IsThis:      same(week, this),
		IsNext:      same(week, this.Next()),
	}
}

// dayMonth is "15 Jun" (en-GB).
func dayMonth(d workweek.Date) string { return strconv.Itoa(d.Day) + " " + d.Month.String()[:3] }

// dayHead is "Mon 15 Jun".
func dayHead(d workweek.Date) string { return d.Weekday().String()[:3] + " " + dayMonth(d) }

// shiftLabelWords are the six badges' words: a badge always writes its word (K4).
var shiftLabelWords = map[shifts.LabelKind]string{
	shifts.LabelWeeklyOff: "Weekly Off",
	shifts.LabelAnnual:    "Annual Leave",
	shifts.LabelUnpaid:    "Unpaid Leave",
	shifts.LabelDayOff:    "Day Off",
	shifts.LabelSick:      "Sick Leave",
	shifts.LabelMaternity: "Maternity Leave",
}

// shiftNone is a contractless person's Fixed and Overtime (PAGES §A.14/9).
const shiftNone = "—"

// shiftsFill draws the grid's rows and footer from the read.
func shiftsFill(v *pages.ShiftsView, g shifts.Grid) {
	v.Locked = g.Locked
	press := !g.Locked && v.CanPlan
	for i, d := range g.Week.Days() {
		v.Days[i] = pages.ShiftsDayHead{Label: dayHead(d), ISO: d.String()}
	}
	for n, p := range g.People {
		row := pages.ShiftsRow{ID: p.ID.String(), Initials: initials(p.Name), Name: p.Name, Zebra: n%2 == 1,
			Planned: shiftplan.FormatScreen(p.Planned), Fixed: shiftNone, Overtime: shiftNone}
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
			row.CardHref = cardHref(p.ID)
		}
		if g.Split && p.Contract {
			row.Fixed, row.Overtime = shiftplan.FormatScreen(p.Fixed), shiftplan.FormatScreen(p.Overtime)
		}
		for i, d := range p.Days {
			// Both are carried; the template draws the unit's slices first, the person's label only when the unit has
			// none (M17-23 choice 5).
			c := pages.ShiftsCell{Press: press, Name: "Edit " + p.Name + ", " + dayHead(d.Date), ISO: d.Date.String()}
			if d.Label != "" {
				c.Label, c.LabelText = string(d.Label), shiftLabelWords[d.Label]
			}
			for _, s := range d.Shifts {
				c.Chips = append(c.Chips, s.Start.String()+" - "+s.End.String())
			}
			if len(d.Shifts) > 0 {
				c.Total = shiftplan.FormatScreen(d.Minutes)
			}
			row.Cells[i] = c
		}
		v.Rows = append(v.Rows, row)
	}
	f := g.Footer
	v.Footer = pages.ShiftsFooter{
		Summary:  plural(f.Employees, "employee", "employees") + " · " + plural(f.Shifts, "shift", "shifts"),
		Average:  shiftplan.FormatScreen(f.AveragePerEmployee),
		Planned:  shiftplan.FormatScreen(f.PlannedMinutes),
		Fixed:    shiftNone,
		Overtime: shiftNone,
	}
	// A column whose every row is "—" (no contract drawn) totals "—", not "0h 0m" (the source's §A.4): a sum of
	// nothing is not a zero.
	for _, p := range g.People {
		if g.Split && p.Contract {
			v.Footer.Fixed, v.Footer.Overtime = shiftplan.FormatScreen(g.FixedMinutes), shiftplan.FormatScreen(g.OvertimeMinutes)
			break
		}
	}
	for i, m := range g.DayMinutes {
		v.Footer.Days[i] = shiftplan.FormatScreen(m)
	}
}

// initials is the avatar's two letters: the first letter of the first and the last word.
func initials(name string) string {
	words := strings.Fields(name)
	if len(words) == 0 {
		return ""
	}
	first := func(s string) string {
		r, _ := utf8.DecodeRuneInString(s)
		return string(unicode.ToUpper(r))
	}
	if len(words) == 1 {
		return first(words[0])
	}
	return first(words[0]) + first(words[len(words)-1])
}

// shiftsUnitSave stores the picker's unit (M17-10's shifts.unit) and returns to it. A unit outside the scope's list
// is the list's one answer -- nothing is written and the page opens as it was. The preference service checks the
// matrix again inside its own transaction (ErrPreferenceRefused).
func (a *AdminAuth) shiftsUnitSave(w http.ResponseWriter, r *http.Request) {
	id := httpx.AdminOf(r)
	r.Body = http.MaxBytesReader(w, r.Body, maxShiftsForm)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	back := shiftsHref
	if a.shiftGrid == nil {
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}
	scope, err := shiftsScope(id)
	if err != nil {
		a.log.Error("panel: could not decide the shift plan's scope", "err", err)
		a.renderProblem(w, r, http.StatusServiceUnavailable, problemPanelWriteFailed)
		return
	}
	units, err := a.shiftGrid.Units(r.Context(), id.TenantID(), scope)
	if err != nil {
		a.log.Error("panel: could not read the shift plan's units", "err", err)
		a.renderProblem(w, r, http.StatusServiceUnavailable, problemPanelWriteFailed)
		return
	}
	u, found := shiftsUnitOf(units, r.PostForm.Get("unit"))
	if !found {
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}
	week := ""
	if d, ok := shiftsDate(r.PostForm.Get("week")); ok {
		week = workweek.WeekOf(d).Monday().String()
	}
	back = shiftsHref + "?unit=" + u.ID().String()
	if week != "" {
		back += "&week=" + week
	}
	if a.prefs != nil {
		err = a.prefs.SetUnit(r.Context(), id.Admin, adminauth.PrefShiftsUnit,
			adminauth.PanelUnit{LocationID: u.LocationID, DepartmentID: u.DepartmentID})
		switch {
		case err == nil, errors.Is(err, adminauth.ErrPreferenceRefused), errors.Is(err, adminauth.ErrPreferenceInvalid):
		default:
			a.log.Error("panel: could not store the shift plan unit", "err", err)
			a.writeFailed(w, r, err)
			return
		}
	}
	http.Redirect(w, r, back, http.StatusSeeOther)
}

// shiftsColumnsSave stores the column menu (M17-10's shifts.columns) and returns to the same week. Only head office
// has a menu: a branch manager's press writes nothing (their grid has neither column).
func (a *AdminAuth) shiftsColumnsSave(w http.ResponseWriter, r *http.Request) {
	id := httpx.AdminOf(r)
	r.Body = http.MaxBytesReader(w, r.Body, maxShiftsForm)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	back := shiftsHref
	if unit, err := uuid.Parse(r.PostForm.Get("unit")); err == nil {
		back = shiftsHref + "?unit=" + unit.String()
		if d, ok := shiftsDate(r.PostForm.Get("week")); ok {
			back += "&week=" + workweek.WeekOf(d).Monday().String()
		}
	}
	if a.columns == nil || !id.Live() || !permission.HeadOffice(reviewActor(id.Admin)) {
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}
	cols := map[string]bool{
		shiftsColumnFixed:    r.PostForm.Get(shiftsColumnFixed) == "on",
		shiftsColumnOvertime: r.PostForm.Get(shiftsColumnOvertime) == "on",
	}
	if err := a.columns.SetColumns(r.Context(), id.Admin, adminauth.PrefShiftsColumns, cols); err != nil {
		a.log.Error("panel: could not store the shift plan's columns", "err", err)
		a.writeFailed(w, r, err)
		return
	}
	http.Redirect(w, r, back, http.StatusSeeOther)
}

// shiftLogKinds are the "Type" filter's words.
var shiftLogKinds = map[string]string{
	shifts.LogReplaceDays:   "Edited days",
	shifts.LogCopyWeek:      "Copied a week",
	shifts.LogApplyTemplate: "Applied a template",
}

// shiftLogChildWords are a child's words.
var shiftLogChildWords = map[string]string{"created": "Added", "removed": "Removed"}

// shiftLogLabelWords are a label line's verb (M17-23 choice 7).
var shiftLogLabelWords = map[string]string{shifts.LogLabelMarked: "Marked", shifts.LogLabelRemoved: "Removed"}

// shiftLogLabelChanged is a label line whose record is out of the reader's view: no type (M17-23 choice 7).
const shiftLogLabelChanged = "Day label changed"

// shiftLogLabelLine words one label line: "Marked Weekly Off", "Removed Sick Leave", or -- for a record out of view --
// "Day label changed".
func shiftLogLabelLine(l shifts.LogLabel) string {
	word, known := shiftLabelWords[l.Label]
	if l.Label == "" || !known {
		return shiftLogLabelChanged
	}
	return shiftLogLabelWords[l.Kind] + " " + word
}

// shiftsLog draws the plan's log in the member's scope (HR-REF §2.11): newest first, at most the last hundred, the
// range [from, to] in the business's days, the writer and the kind as filters. A filter that cannot be read is
// dropped and the page says so.
func (a *AdminAuth) shiftsLog(w http.ResponseWriter, r *http.Request) {
	id := httpx.AdminOf(r)
	if a.shiftGrid == nil {
		v := pages.ShiftsLogView{PanelChrome: a.chrome(r, pages.TabShifts)}
		shiftsLogTitle(&v.PanelChrome)
		a.renderPanel(w, r, http.StatusOK, v.PanelChrome, pages.AdminShiftsLog(v))
		return
	}
	scope, err := shiftsScope(id)
	if err != nil {
		a.log.Error("panel: could not decide the shift plan's scope", "err", err)
		a.renderProblem(w, r, http.StatusServiceUnavailable, problemPanelUnavailable)
		return
	}
	v := pages.ShiftsLogView{PanelChrome: a.chrome(r, pages.TabShifts), Available: true, Action: shiftsLogHref, BackHref: shiftsHref}
	shiftsLogTitle(&v.PanelChrome)
	q := r.URL.Query()
	f := shifts.LogFilter{View: scope}
	today, zone, err := a.shiftGrid.Today(r.Context(), id.TenantID())
	if err != nil {
		a.log.Error("panel: could not read the business's day for the shift log", "err", err)
		v.Failed, v.RetryHref = true, r.URL.RequestURI()
		a.renderPanel(w, r, http.StatusServiceUnavailable, v.PanelChrome, pages.AdminShiftsLog(v))
		return
	}
	from, to := workweek.Date{Year: shiftsFirstYear, Month: time.January, Day: 1}, today
	if raw := q.Get("from"); raw != "" {
		if d, ok := shiftsDate(raw); ok {
			from, v.From = d, raw
		} else {
			v.Ignored = append(v.Ignored, "From")
		}
	}
	if raw := q.Get("to"); raw != "" {
		if d, ok := shiftsDate(raw); ok {
			to, v.To = d, raw
		} else {
			v.Ignored = append(v.Ignored, "To")
		}
	}
	if to.Before(from) {
		// A reversed range names what was given: the dates that made it (a date that did not parse is already named).
		if v.From != "" {
			v.Ignored = append(v.Ignored, "From")
		}
		if v.To != "" {
			v.Ignored = append(v.Ignored, "To")
		}
		from, to, v.From, v.To = workweek.Date{Year: shiftsFirstYear, Month: time.January, Day: 1}, today, "", ""
	}
	f.From, f.Until = workweek.StartOfDay(from, zone), workweek.StartOfDay(to.AddDays(1), zone)
	writer := uuid.Nil
	if raw := q.Get("user"); raw != "" {
		if u, err := uuid.Parse(raw); err == nil && u != uuid.Nil {
			writer = u
			f.Writer = &writer
		} else {
			v.Ignored = append(v.Ignored, "User")
		}
	}
	if raw := q.Get("type"); raw != "" {
		if _, known := shiftLogKinds[raw]; known {
			f.Kind = raw
		} else {
			v.Ignored = append(v.Ignored, "Type")
		}
	}
	entries, writers, err := a.shiftGrid.Log(r.Context(), id.TenantID(), f)
	if err != nil {
		a.log.Error("panel: could not read the shift log", "err", err)
		v.Failed, v.RetryHref = true, r.URL.RequestURI()
		a.renderPanel(w, r, http.StatusServiceUnavailable, v.PanelChrome, pages.AdminShiftsLog(v))
		return
	}
	for _, wr := range writers {
		v.Writers = append(v.Writers, pages.ShiftsLogOption{Value: wr.ID.String(), Label: wr.Name, Selected: wr.ID == writer})
	}
	for _, k := range shifts.LogKinds() {
		v.Kinds = append(v.Kinds, pages.ShiftsLogOption{Value: k, Label: shiftLogKinds[k], Selected: k == f.Kind})
	}
	for _, e := range entries {
		writer := e.Writer
		if e.FromConnectedSystem {
			writer = tenant.ConnectedSystemLabel
		}
		le := pages.ShiftsLogEntry{
			At: e.At.In(zone).Format("02 Jan 2006 15:04"), Kind: shiftLogKinds[e.Kind], Unit: e.Unit, Writer: writer,
			Summary: fmt.Sprintf("%d added · %d removed", e.Created, e.Removed),
		}
		for _, c := range e.Children {
			le.Children = append(le.Children, pages.ShiftsLogChild{
				Kind: shiftLogChildWords[c.Kind], Employee: c.Employee, Day: dayHead(c.Day),
				Times: c.Start.String() + " - " + c.End.String(),
			})
		}
		if len(e.Labels) > 0 {
			le.Summary += " · " + plural(len(e.Labels), "day label", "day labels")
		}
		for _, l := range e.Labels {
			le.Labels = append(le.Labels, pages.ShiftsLogLabel{Words: shiftLogLabelLine(l), Employee: l.Employee, Day: dayHead(l.Day)})
		}
		v.Entries = append(v.Entries, le)
	}
	v.Shown = strconv.Itoa(len(v.Entries))
	a.renderPanel(w, r, http.StatusOK, v.PanelChrome, pages.AdminShiftsLog(v))
}

func shiftsLogTitle(c *pages.PanelChrome) {
	c.Title = "Shift log"
	c.Kicker = "The plan"
	c.Crumbs = []pages.Crumb{{Label: pages.SectionLabel(pages.TabShifts), Href: shiftsHref}, {Label: "Shift log"}}
}
