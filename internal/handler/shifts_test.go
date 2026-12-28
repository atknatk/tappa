package handler

import (
	"bytes"
	"context"
	"errors"
	"html"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/a-h/templ"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/domain/shiftplan"
	"github.com/atknatk/tappa/internal/domain/shifts"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/web/templates/pages"
)

// The Shifts page (M17-16) through the real router, with a fake of the domain's reads: what the page draws for each
// shape of answer, and what it hands the domain.

var (
	gridVenue  = uuid.MustParse("6f3c1d2a-0000-4000-8000-00000000a016")
	gridDept   = uuid.MustParse("6f3c1d2a-0000-4000-8000-00000000d016")
	gridOther  = uuid.MustParse("6f3c1d2a-0000-4000-8000-00000000a116")
	gridPerson = uuid.MustParse("6f3c1d2a-0000-4000-8000-00000000e016")
	gridGuest  = uuid.MustParse("6f3c1d2a-0000-4000-8000-00000000e116")
	gridWriter = uuid.MustParse("6f3c1d2a-0000-4000-8000-00000000b016")
	// gridToday is a Wednesday; its week is Mon 15 Jun - Sun 21 Jun 2026.
	gridToday = workweek.Date{Year: 2026, Month: time.June, Day: 17}
)

// fakeShiftGrid answers the page's four reads and records what it was asked.
type fakeShiftGrid struct {
	mu       sync.Mutex
	units    []shifts.GridUnit
	grid     shifts.Grid
	gridErr  error
	unitsErr error
	entries  []shifts.LogEntry
	writers  []shifts.LogWriter
	queries  []shifts.GridQuery
	unitView []permission.View
	filters  []shifts.LogFilter
}

func (f *fakeShiftGrid) Units(_ context.Context, _ uuid.UUID, view permission.View) ([]shifts.GridUnit, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.unitView = append(f.unitView, view)
	var out []shifts.GridUnit
	for _, u := range f.units {
		if view.Shows(u.LocationID) {
			out = append(out, u)
		}
	}
	return out, f.unitsErr
}

func (f *fakeShiftGrid) Grid(_ context.Context, q shifts.GridQuery, u shifts.GridUnit) (shifts.Grid, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queries = append(f.queries, q)
	g := f.grid
	g.Unit, g.Week, g.Split = u, q.Week, q.Split
	return g, f.gridErr
}

func (f *fakeShiftGrid) Log(_ context.Context, _ uuid.UUID, lf shifts.LogFilter) ([]shifts.LogEntry, []shifts.LogWriter, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.filters = append(f.filters, lf)
	return f.entries, f.writers, nil
}

func (f *fakeShiftGrid) Today(context.Context, uuid.UUID) (workweek.Date, *time.Location, error) {
	return gridToday, time.UTC, nil
}

// fakeColumns answers the column preference and records reads and writes.
type fakeColumns struct {
	mu     sync.Mutex
	cols   map[string]bool
	reads  int
	writes []map[string]bool
}

func (f *fakeColumns) Columns(context.Context, adminauth.Resolved, adminauth.ColumnsKey) (map[string]bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads++
	return f.cols, nil
}

func (f *fakeColumns) SetColumns(_ context.Context, _ adminauth.Resolved, _ adminauth.ColumnsKey, cols map[string]bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.writes = append(f.writes, cols)
	return nil
}

func ownerScope() permission.Scope { return permission.Scope{Mode: permission.ModeAll} }

func branchScope(locations ...uuid.UUID) permission.Scope {
	return permission.Scope{Mode: permission.ModeLocations, Locations: locations}
}

// shiftsBrowser is a signed-in panel browser with the Shifts page's reads wired.
func shiftsBrowser(t *testing.T, role string, scope permission.Scope, grid *fakeShiftGrid, prefs panelPreferences, cols panelColumns, more ...AdminAuthOption) *browser {
	t.Helper()
	admins := &fakeAdmins{verify: func() (adminauth.Resolved, error) {
		return adminauth.Resolved{SessionID: panelTestSession, TenantID: panelTestTenant, AdminUserID: panelTestAdmin,
			Role: role, FullName: "KF Admin", Scope: scope}, nil
	}}
	records := newFakeLedger()
	var opts []AdminAuthOption
	if grid != nil {
		opts = append(opts, ShiftGrid(grid))
	}
	if prefs != nil {
		opts = append(opts, PanelPreferences(prefs))
	}
	if cols != nil {
		opts = append(opts, PanelColumns(cols))
	}
	opts = append(opts, more...)
	h, err := NewAdminAuth(admins, &fakeTrail{}, records, records, &fakeReviewer{}, &fakeStaff{}, &fakeInviter{}, &fakeVenues{},
		&fakePlaques{}, &fakeRecorder{}, newFakeRules(), newFakeScribe(), newFakeBooks(), newFakeAccount(), newFakeBrands(),
		newFakeBrandWriter(), nil, &fakeNotices{}, adminTestConfig(), slog.New(slog.DiscardHandler), opts...)
	if err != nil {
		t.Fatalf("NewAdminAuth: %v", err)
	}
	r := chi.NewRouter()
	h.Mount(r)
	registerPanel(r, h)
	b := newBrowser(t, r)
	b.cookies[adminauth.CookieName] = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	return b
}

func gridUnits() []shifts.GridUnit {
	dept := gridDept
	return []shifts.GridUnit{
		{Unit: shifts.Unit{LocationID: gridVenue}, Venue: "Valletta"},
		{Unit: shifts.Unit{LocationID: gridVenue, DepartmentID: &dept}, Venue: "Valletta", Department: "Kitchen"},
		{Unit: shifts.Unit{LocationID: gridOther}, Venue: "Sliema"},
	}
}

// gridWeek is one week with a person whose three first days are the three cell states (a label -- over a slice, to
// show the priority --, two slices, nothing) and a limited visitor.
func gridWeek() shifts.Grid {
	g := shifts.Grid{Footer: shiftplan.Footer{Employees: 2, Shifts: 3, PlannedMinutes: 960, AveragePerEmployee: 480}}
	g.DayMinutes[1] = 480
	nine := shiftplan.Shift{Start: 9 * 60, End: 13 * 60}
	two := shiftplan.Shift{Start: 14 * 60, End: 18 * 60}
	p := shifts.GridPerson{ID: gridPerson, Name: "Maria Borg", Code: "E-016", Position: "Cook", CardInView: true,
		Planned: 480, Shifts: 2, Contract: true, Fixed: 420, Overtime: 60}
	p.Days[0] = shifts.GridDay{Label: shifts.LabelAnnual, Shifts: []shiftplan.Shift{nine}, Minutes: 240}
	p.Days[1] = shifts.GridDay{Shifts: []shiftplan.Shift{nine, two}, Minutes: 480}
	// A label with no slice of this unit (M17-23: drawn only then).
	p.Days[4] = shifts.GridDay{Label: shifts.LabelWeeklyOff}
	v := shifts.GridPerson{ID: gridGuest, Name: "Joe Camilleri", Code: "E-116", Visitor: true, HomeUnit: "Sliema",
		Limited: true, CardInView: true, Planned: 480, Shifts: 1}
	v.Days[3] = shifts.GridDay{Shifts: []shiftplan.Shift{{Start: 10 * 60, End: 18 * 60}}, Minutes: 480}
	g.People = []shifts.GridPerson{p, v}
	for i := range 7 {
		d := workweek.WeekOf(gridToday).Days()[i]
		g.People[0].Days[i].Date, g.People[1].Days[i].Date = d, d
	}
	// The footer's split totals differ from every row's and from Planned: a footer that printed the wrong figure in
	// either slot is red (the third eye's note).
	g.FixedMinutes, g.OvertimeMinutes = 900, 75
	return g
}

func gridURL(unit uuid.UUID, week string) string {
	q := url.Values{"unit": {unit.String()}}
	if week != "" {
		q.Set("week", week)
	}
	return shiftsHref + "?" + q.Encode()
}

func newGrid() *fakeShiftGrid { return &fakeShiftGrid{units: gridUnits(), grid: gridWeek()} }

// TestShifts_TheCellsFollowThePriority -- M17-23's order, CHANGED ON PURPOSE from M17-16's PAGES §A.4 order (the
// label first): the unit's own slices › the person's label › "Not planned" (M17-23 choice 5; ADR 0052 "M17-23
// uygulama notu"). A label is the person's leave and every unit's grid carries it, so the old order covered another
// unit's live slice with this unit's label (SH-16). Three cases: a day with a slice AND a label draws the slice and the
// total and no badge (it drew the badge alone before -- the case that changed); a labelled day with no slice draws the
// badge alone; a day with slices draws each slice and the day's total; an empty day says "Not planned" -- never "Day
// Off" (PAGES §A.14/6).
func TestShifts_TheCellsFollowThePriority(t *testing.T) {
	b := shiftsBrowser(t, "owner", ownerScope(), newGrid(), nil, nil)
	rec := b.do(http.MethodGet, gridURL(gridVenue, ""), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET the grid: %d", rec.Code)
	}
	body := rec.Body.String()
	cells := regexp.MustCompile(`(?s)<td>(.*?)</td>`).FindAllStringSubmatch(body, -1)
	if len(cells) < 3 {
		t.Fatalf("the grid draws %d day cells", len(cells))
	}
	first, second, third, fifth := cells[0][1], cells[1][1], cells[2][1], cells[4][1]
	if strings.Contains(first, "shift-badge") || strings.Contains(first, "Annual Leave") ||
		!strings.Contains(first, `class="shift-chip"`) || !strings.Contains(first, "09:00 - 13:00") || !strings.Contains(first, "4h 0m") {
		t.Errorf("the day with the unit's slice and the person's label does not draw the slice alone:\n%s", first)
	}
	if !strings.Contains(fifth, `class="shift-badge shift-badge--weekly-off"`) || !strings.Contains(fifth, "Weekly Off") ||
		strings.Contains(fifth, "shift-chip") || strings.Contains(fifth, "Not planned") {
		t.Errorf("the labelled day with no slice is not the badge alone:\n%s", fifth)
	}
	if strings.Count(second, `class="shift-chip"`) != 2 || !strings.Contains(second, "09:00 - 13:00") ||
		!strings.Contains(second, "14:00 - 18:00") || !strings.Contains(second, "8h 0m") {
		t.Errorf("the planned day is not its two slices and its total:\n%s", second)
	}
	if !strings.Contains(third, "Not planned") || strings.Contains(body, "Day Off</span>") && !strings.Contains(body, "shift-badge--day-off") {
		t.Errorf("the empty day does not say Not planned:\n%s", third)
	}
}

// TestShifts_AnOpenWeekCellIsAButtonTheKeyboardReaches: in an open week, for a member who may plan, every cell is a
// type=button whose accessible name says whom and which day; a locked week draws the band and no button.
func TestShifts_AnOpenWeekCellIsAButtonTheKeyboardReaches(t *testing.T) {
	grid := newGrid()
	b := shiftsBrowser(t, "owner", ownerScope(), grid, nil, nil)
	body := b.do(http.MethodGet, gridURL(gridVenue, "2026-06-17"), nil).Body.String()
	if !strings.Contains(body, `<button type="button" class="shift-press" aria-label="Edit Maria Borg, Mon 15 Jun"`) {
		t.Error("the open week's Monday cell is not a named button")
	}
	if n := strings.Count(body, `class="shift-press"`); n != 14 {
		t.Errorf("%d cell buttons, want 14 (two people x seven days)", n)
	}
	if strings.Contains(body, "This week's plan is locked") {
		t.Error("an open week draws the lock band")
	}

	grid.grid.Locked = true
	body = b.do(http.MethodGet, gridURL(gridVenue, "2026-06-17"), nil).Body.String()
	if !strings.Contains(body, "This week's plan is locked") || !strings.Contains(body, "(locked)") {
		t.Error("a locked week draws no band or no lock mark beside the range")
	}
	if strings.Contains(body, `class="shift-press"`) || !strings.Contains(body, `class="shift-still"`) {
		t.Error("a locked week's cells are still buttons")
	}
}

// TestShifts_TheTwoViews: head office reads Planned Hours and the two columns the menu turns on and off (both shown by
// default, Fixed off when stored off); a branch manager reads "Sum", no Fixed, no Overtime, no menu -- and its column
// preference is not read, and the grid is asked not to split.
func TestShifts_TheTwoViews(t *testing.T) {
	grid, cols := newGrid(), &fakeColumns{cols: map[string]bool{}}
	head := shiftsBrowser(t, "owner", ownerScope(), grid, nil, cols)
	body := head.do(http.MethodGet, gridURL(gridVenue, ""), nil).Body.String()
	for _, want := range []string{">Planned Hours</th>", ">Fixed Hours</th>", ">Overtime</th>", ">Columns</summary>", "7h 0m", "1h 0m"} {
		if !strings.Contains(body, want) {
			t.Errorf("head office's grid lacks %q", want)
		}
	}
	if strings.Contains(body, ">Sum</th>") {
		t.Error("head office's grid reads Sum")
	}
	cols.cols = map[string]bool{shiftsColumnFixed: false, shiftsColumnOvertime: true}
	body = head.do(http.MethodGet, gridURL(gridVenue, ""), nil).Body.String()
	if strings.Contains(body, ">Fixed Hours</th>") || !strings.Contains(body, ">Overtime</th>") {
		t.Error("the stored column choice is not drawn")
	}
	if grid.queries[len(grid.queries)-1].Split != true {
		t.Error("head office's grid was not asked to split the contract")
	}

	reads := cols.reads
	branch := shiftsBrowser(t, "manager", branchScope(gridVenue), grid, nil, cols)
	body = branch.do(http.MethodGet, gridURL(gridVenue, ""), nil).Body.String()
	if !strings.Contains(body, ">Sum</th>") {
		t.Error("the branch view does not read Sum")
	}
	for _, not := range []string{">Planned Hours</th>", ">Fixed Hours</th>", ">Overtime</th>", ">Columns</summary>"} {
		if strings.Contains(body, not) {
			t.Errorf("the branch view draws %q", not)
		}
	}
	if cols.reads != reads {
		t.Error("the branch view read the column preference")
	}
	if grid.queries[len(grid.queries)-1].Split {
		t.Error("the branch view asked the grid to split the contract")
	}
}

// TestShifts_NothingSelectedOpensThePicker (M17-10's hand-over): with no ?unit= and no stored unit the page is the
// "Select a unit" state with the picker open, and no grid is read.
func TestShifts_NothingSelectedOpensThePicker(t *testing.T) {
	grid := newGrid()
	b := shiftsBrowser(t, "owner", ownerScope(), grid, &fakePrefs{}, nil)
	rec := b.do(http.MethodGet, shiftsHref, nil)
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, "Select a unit") || !strings.Contains(body, `<details class="shift-menu" open`) {
		t.Errorf("no unit selected: %d, the state or the open picker missing", rec.Code)
	}
	if len(grid.queries) != 0 {
		t.Error("a grid was read with no unit selected")
	}
	for _, u := range gridUnits() {
		if !strings.Contains(body, `value="`+u.ID().String()+`"`) {
			t.Errorf("the picker does not offer %s", u.Name())
		}
	}

	stored := &fakePrefs{choice: adminauth.UnitChoice{Unit: adminauth.PanelUnit{LocationID: gridOther}, Selected: true, Stored: true}}
	b = shiftsBrowser(t, "owner", ownerScope(), grid, stored, nil)
	body = b.do(http.MethodGet, shiftsHref, nil).Body.String()
	if !strings.Contains(body, "Sliema") || len(grid.queries) != 1 || grid.queries[0].Unit.LocationID != gridOther {
		t.Error("the stored unit was not the one drawn")
	}
}

// TestShifts_AUnitOutsideTheScopeIsAMissingUnit: a ?unit= the scope does not hold and one that does not exist get
// the same 404, byte for byte, and no grid is read; the branch manager's picker offers only the scope's units.
func TestShifts_AUnitOutsideTheScopeIsAMissingUnit(t *testing.T) {
	grid := newGrid()
	b := shiftsBrowser(t, "manager", branchScope(gridVenue), grid, nil, nil)
	outside := b.do(http.MethodGet, gridURL(gridOther, ""), nil)
	missing := b.do(http.MethodGet, gridURL(uuid.New(), ""), nil)
	if outside.Code != http.StatusNotFound || missing.Code != http.StatusNotFound {
		t.Fatalf("outside %d, missing %d, want 404 and 404", outside.Code, missing.Code)
	}
	if outside.Body.String() != missing.Body.String() {
		t.Error("a unit outside the scope and a unit that does not exist are told apart")
	}
	if len(grid.queries) != 0 {
		t.Error("a grid was read for a unit outside the scope")
	}
	body := b.do(http.MethodGet, shiftsHref, nil).Body.String()
	if strings.Contains(body, gridOther.String()) || !strings.Contains(body, gridVenue.String()) {
		t.Error("the branch picker is not the scope's units")
	}
	if v := grid.unitView[len(grid.unitView)-1]; v.All() || !v.Shows(gridVenue) || v.Shows(gridOther) {
		t.Errorf("the units were read with %v, want the scope", v)
	}
}

// TestShifts_AWeekIsADateTheServerSnapsToItsMonday: a date mid-week reads its Monday's week; a non-date and a date
// outside the accepted years are 400 and read nothing.
func TestShifts_AWeekIsADateTheServerSnapsToItsMonday(t *testing.T) {
	grid := newGrid()
	b := shiftsBrowser(t, "owner", ownerScope(), grid, nil, nil)
	if rec := b.do(http.MethodGet, gridURL(gridVenue, "2026-06-19"), nil); rec.Code != http.StatusOK {
		t.Fatalf("a Friday: %d", rec.Code)
	}
	if got := grid.queries[0].Week.Monday(); got != (workweek.Date{Year: 2026, Month: time.June, Day: 15}) {
		t.Errorf("a Friday read the week of %s", got)
	}
	for _, bad := range []string{"2026-02-30", "19-06-2026", "1999-12-27", "2100-01-04"} {
		if rec := b.do(http.MethodGet, gridURL(gridVenue, bad), nil); rec.Code != http.StatusBadRequest {
			t.Errorf("?week=%s: %d, want 400", bad, rec.Code)
		}
	}
	if len(grid.queries) != 1 {
		t.Error("a refused week read a grid")
	}
	body := b.do(http.MethodGet, gridURL(gridVenue, ""), nil).Body.String()
	for _, want := range []string{"15 Jun — 21 Jun", `aria-current="page">This Week`, "week=2026-06-08", "week=2026-06-22"} {
		if !strings.Contains(body, want) {
			t.Errorf("this week's navigation lacks %q", want)
		}
	}
}

// TestShifts_AVisitorOutsideTheViewIsLimited: a limited visitor is drawn by name, code and home unit -- no position and
// no card link; the home staff's row links its card.
func TestShifts_AVisitorOutsideTheViewIsLimited(t *testing.T) {
	b := shiftsBrowser(t, "owner", ownerScope(), newGrid(), nil, nil)
	body := b.do(http.MethodGet, gridURL(gridVenue, ""), nil).Body.String()
	if !strings.Contains(body, `href="`+cardHref(gridPerson)+`"`) {
		t.Error("the home staff's row does not link its card")
	}
	if strings.Contains(body, cardHref(gridGuest)) {
		t.Error("a limited visitor's row links the card")
	}
	if !strings.Contains(body, `<span class="shift-visitor">Visitor · Sliema</span>`) || !strings.Contains(body, "E-116") {
		t.Error("the visitor is not drawn with the code and the home unit")
	}
}

// TestShifts_TheFooterIsTheServers: the counts, the average and the totals are the domain's figures, printed, each
// in its own slot -- Planned, Fixed and Overtime are three different numbers here. A column with no contract drawn
// totals "—", not "0h 0m" (the source's §A.4).
func TestShifts_TheFooterIsTheServers(t *testing.T) {
	grid := newGrid()
	b := shiftsBrowser(t, "owner", ownerScope(), grid, nil, nil)
	body := b.do(http.MethodGet, gridURL(gridVenue, ""), nil).Body.String()
	if !strings.Contains(body, "2 employees · 3 shifts · Avg per employee 8h 0m") {
		t.Error("the footer's summary is not the domain's counts")
	}
	if got := footerTotals(t, body); !slices.Equal(got, []string{"16h 0m", "15h 0m", "1h 15m"}) {
		t.Errorf("the footer's Planned, Fixed and Overtime are %v, want 16h 0m, 15h 0m, 1h 15m", got)
	}
	for i := range grid.grid.People {
		grid.grid.People[i].Contract = false
	}
	body = b.do(http.MethodGet, gridURL(gridVenue, ""), nil).Body.String()
	if got := footerTotals(t, body); !slices.Equal(got, []string{"16h 0m", "—", "—"}) {
		t.Errorf("with no contract drawn the footer reads %v, want 16h 0m and two dashes", got)
	}
}

// footerTotals is the footer row's last three cells: Planned, Fixed, Overtime.
func footerTotals(t *testing.T, body string) []string {
	t.Helper()
	foot := regexp.MustCompile(`(?s)<tfoot>(.*?)</tfoot>`).FindStringSubmatch(body)
	if foot == nil {
		t.Fatal("the grid has no footer")
	}
	var cells []string
	for _, m := range regexp.MustCompile(`<td class="shift-num">([^<]*)</td>`).FindAllStringSubmatch(foot[1], -1) {
		cells = append(cells, m[1])
	}
	if len(cells) != 10 {
		t.Fatalf("the footer has %d cells, want seven days and three totals", len(cells))
	}
	return cells[7:]
}

// TestShifts_AFailedReadSaysSoAndOffersRetry: the grid's failure is "Failed to load shift schedule" with a Retry link
// to the same address, 503.
func TestShifts_AFailedReadSaysSoAndOffersRetry(t *testing.T) {
	grid := newGrid()
	grid.gridErr = errors.New("boom")
	b := shiftsBrowser(t, "owner", ownerScope(), grid, nil, nil)
	rec := b.do(http.MethodGet, gridURL(gridVenue, ""), nil)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "Failed to load shift schedule") ||
		!strings.Contains(rec.Body.String(), ">Retry</a>") {
		t.Errorf("a failed grid: %d, no sentence or no Retry", rec.Code)
	}
	grid.gridErr, grid.grid.People = nil, nil
	if body := b.do(http.MethodGet, gridURL(gridVenue, ""), nil).Body.String(); !strings.Contains(body, "No employees in this unit") {
		t.Error("an empty unit does not say so")
	}
}

// TestShifts_WithoutTheReaderThePageSaysSo: no reader -- the page answers 200 and says the plan is not available, and
// the tab is not drawn; with it, the tab is drawn.
func TestShifts_WithoutTheReaderThePageSaysSo(t *testing.T) {
	b := shiftsBrowser(t, "owner", ownerScope(), nil, nil, nil)
	rec := b.do(http.MethodGet, shiftsHref, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "The shift plan is not available") {
		t.Errorf("no reader: %d", rec.Code)
	}
	tab := `href="` + shiftsHref + `"`
	if strings.Contains(b.do(http.MethodGet, transactionsHref, nil).Body.String(), tab) {
		t.Error("the Shifts tab is drawn without the reader")
	}
	with := shiftsBrowser(t, "owner", ownerScope(), newGrid(), nil, nil)
	if !strings.Contains(with.do(http.MethodGet, transactionsHref, nil).Body.String(), tab) {
		t.Error("the Shifts tab is not drawn with the reader")
	}
	branch := shiftsBrowser(t, "manager", branchScope(gridVenue), newGrid(), nil, nil)
	if !strings.Contains(branch.do(http.MethodGet, transactionsHref, nil).Body.String(), tab) {
		t.Error("the Shifts tab is not drawn for a branch manager")
	}
}

// TestShifts_ThePickerPressStoresTheScopesUnit: the press stores a unit of the scope and returns to it (and to the
// week); a unit outside the scope writes nothing and returns to the page.
func TestShifts_ThePickerPressStoresTheScopesUnit(t *testing.T) {
	prefs := &fakePrefs{}
	b := shiftsBrowser(t, "manager", branchScope(gridVenue), newGrid(), prefs, nil)
	rec := b.do(http.MethodPost, shiftsUnitHref, url.Values{"unit": {gridDept.String()}, "week": {"2026-06-24"}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != shiftsHref+"?unit="+gridDept.String()+"&week=2026-06-22" {
		t.Errorf("the press: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if len(prefs.set) != 1 || prefs.set[0].LocationID != gridVenue || prefs.set[0].DepartmentID == nil || *prefs.set[0].DepartmentID != gridDept {
		t.Errorf("stored %v, want the kitchen", prefs.set)
	}
	rec = b.do(http.MethodPost, shiftsUnitHref, url.Values{"unit": {gridOther.String()}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != shiftsHref || len(prefs.set) != 1 {
		t.Errorf("a unit outside the scope: %d %q, %d writes", rec.Code, rec.Header().Get("Location"), len(prefs.set))
	}
}

// TestShifts_TheColumnPress: head office's press stores both columns' state; a branch manager's press writes nothing.
func TestShifts_TheColumnPress(t *testing.T) {
	cols := &fakeColumns{}
	head := shiftsBrowser(t, "manager", ownerScope(), newGrid(), nil, cols)
	rec := head.do(http.MethodPost, shiftsColumnsHref, url.Values{"overtime": {"on"}, "unit": {gridVenue.String()}, "week": {"2026-06-17"}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != shiftsHref+"?unit="+gridVenue.String()+"&week=2026-06-15" {
		t.Errorf("the press: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if len(cols.writes) != 1 || cols.writes[0][shiftsColumnFixed] || !cols.writes[0][shiftsColumnOvertime] {
		t.Errorf("stored %v, want Fixed off and Overtime on", cols.writes)
	}
	branch := shiftsBrowser(t, "manager", branchScope(gridVenue), newGrid(), nil, cols)
	if rec := branch.do(http.MethodPost, shiftsColumnsHref, url.Values{"fixed_hours": {"on"}}); rec.Code != http.StatusSeeOther {
		t.Errorf("a branch manager's press: %d", rec.Code)
	}
	if len(cols.writes) != 1 {
		t.Error("a branch manager's column press was written")
	}
}

// TestShifts_TheLogsFiltersReachTheDomain: the range is the business's days [from, to], the writer and the kind are
// handed over; a filter that cannot be read is dropped with the page saying so; the scope is the view.
func TestShifts_TheLogsFiltersReachTheDomain(t *testing.T) {
	grid := newGrid()
	grid.writers = []shifts.LogWriter{{ID: gridWriter, Name: "Anna Vella"}}
	grid.entries = []shifts.LogEntry{{ID: uuid.New(), Kind: shifts.LogReplaceDays, Unit: "Valletta · Kitchen", Writer: "Anna Vella",
		At: time.Date(2026, 6, 16, 9, 30, 0, 0, time.UTC), Created: 2, Removed: 1,
		Children: []shifts.LogChild{{Kind: "created", Employee: "Maria Borg", Day: gridToday, Shift: shiftplan.Shift{Start: 540, End: 1020}}}}}
	b := shiftsBrowser(t, "manager", branchScope(gridVenue), grid, nil, nil)
	q := url.Values{"from": {"2026-06-01"}, "to": {"2026-06-17"}, "user": {gridWriter.String()}, "type": {shifts.LogReplaceDays}}
	rec := b.do(http.MethodGet, shiftsLogHref+"?"+q.Encode(), nil)
	body := rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Fatalf("the log: %d", rec.Code)
	}
	f := grid.filters[0]
	if !f.From.Equal(time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)) || !f.Until.Equal(time.Date(2026, 6, 18, 0, 0, 0, 0, time.UTC)) ||
		f.Writer == nil || *f.Writer != gridWriter || f.Kind != shifts.LogReplaceDays {
		t.Errorf("the filter reached the domain as %+v", f)
	}
	if f.View.All() || !f.View.Shows(gridVenue) {
		t.Errorf("the log was read with %v, want the scope", f.View)
	}
	for _, want := range []string{"Edited days", "Valletta · Kitchen", "by Anna Vella", "2 added · 1 removed",
		"Added · Maria Borg · Wed 17 Jun · 09:00 - 17:00", `selected>Anna Vella</option>`} {
		if !strings.Contains(body, want) {
			t.Errorf("the log lacks %q", want)
		}
	}
	// Two unreadable filters are named -- and only they: the readable writer is still applied.
	rec = b.do(http.MethodGet, shiftsLogHref+"?type=everything&from=yesterday&user="+gridWriter.String(), nil)
	f = grid.filters[1]
	if f.Kind != "" || f.Writer == nil || *f.Writer != gridWriter {
		t.Errorf("the filters reached the domain as %+v, want no type and the writer kept", f)
	}
	if body := rec.Body.String(); !strings.Contains(body, "The From and Type filters could not be read, so the log below leaves them out.") ||
		strings.Contains(body, "unfiltered") {
		t.Errorf("the notice does not name the two dropped filters alone:\n%s", body)
	}
	rec = b.do(http.MethodGet, shiftsLogHref+"?from=2026-06-10&to=2026-06-01", nil)
	if !strings.Contains(rec.Body.String(), "The From and To filters could not be read") {
		t.Error("a reversed range is not named as its two dates")
	}
	rec = b.do(http.MethodGet, shiftsLogHref+"?user=nobody", nil)
	if !strings.Contains(rec.Body.String(), "The User filter could not be read, so the log below leaves it out.") {
		t.Error("one dropped filter is not named alone")
	}
}

// TestShifts_TheRoutesAreClassified: the four routes are in the scope inventory, in the classes the file names.
func TestShifts_TheRoutesAreClassified(t *testing.T) {
	want := map[string]scopeClass{
		routeKey(http.MethodGet, shiftsHref):         scopeScoped,
		routeKey(http.MethodGet, shiftsLogHref):      scopeScoped,
		routeKey(http.MethodPost, shiftsUnitHref):    scopeScoped,
		routeKey(http.MethodPost, shiftsColumnsHref): scopeFree,
	}
	for k, c := range want {
		if got := panelRouteScopes[k]; got != c {
			t.Errorf("%s is %v, want %v", k, got, c)
		}
	}
	if pages.SectionLabel(pages.TabShifts) != "Shifts" {
		t.Error("the section's label is not Shifts")
	}
}

// TestPanelChrome_TheShiftsTabIsTheOnlyDifference holds the gate's promise (PanelSection.ShiftsOnly): a chrome with
// the plan's reader differs from one without it by the Shifts tab's two links -- the side nav's (after Rules, numbered
// after it) and the phone sheet's -- and nothing else, for an owner and a branch manager on another section's page; on
// the Shifts page itself the tab is the current one. Without the reader every golden stays as it was.
func TestPanelChrome_TheShiftsTabIsTheOnlyDifference(t *testing.T) {
	render := func(c pages.PanelChrome) string {
		var buf bytes.Buffer
		if err := pages.PanelShell(c).Render(templ.WithChildren(context.Background(), templ.Raw(`<p>body</p>`)), &buf); err != nil {
			t.Fatalf("render: %v", err)
		}
		return buf.String()
	}
	side := regexp.MustCompile(`<a href="/admin/shifts" class="tab-link[^"]*"[^>]*>.*?</a>`)
	sheet := regexp.MustCompile(`<li><a href="/admin/shifts" class="sheet-link[^"]*"[^>]*>.*?</a></li>`)
	for _, c := range []pages.PanelChrome{
		{FullName: "Maria Borg", Role: "owner", Tab: pages.TabTransactions, Pending: pages.PendingBadge{Known: true, N: 3}},
		{FullName: "Maria Borg", Role: "manager", BranchManager: true, Tab: pages.TabReview},
		{FullName: "Maria Borg", Role: "owner", Tab: pages.TabShifts},
	} {
		off := render(c)
		c.Shifts = true
		on := render(c)
		if strings.Contains(off, `href="/admin/shifts"`) {
			t.Errorf("%s/%s: the chrome without the reader links the Shifts page", c.Role, c.Tab)
		}
		if n := len(side.FindAllString(on, -1)); n != 1 {
			t.Errorf("%s/%s: %d side links to Shifts, want 1", c.Role, c.Tab, n)
		}
		if n := len(sheet.FindAllString(on, -1)); n != 1 {
			t.Errorf("%s/%s: %d sheet links to Shifts, want 1", c.Role, c.Tab, n)
		}
		// On the Shifts page itself the phone's More is drawn current too (its sheet holds the current tab), so the
		// byte equality is asked of the other pages.
		stripped := sheet.ReplaceAllString(side.ReplaceAllString(on, ""), "")
		if c.Tab != pages.TabShifts && stripped != off {
			t.Errorf("%s/%s: the chrome with the reader differs from the one without by more than the tab's two links", c.Role, c.Tab)
		}
		if c.Tab == pages.TabShifts && !strings.Contains(on, `<a href="/admin/shifts" class="tab-link tab-link--current" aria-current="page">`) {
			t.Error("on the Shifts page the Shifts tab is not the current one")
		}
	}
}

// TestShifts_TheLogDrawsTheLabelLines (M17-23 choice 7): an entry's label lines -- "Marked {label}" / "Removed
// {label}" when the domain named the type (the record in the reader's view), "Day label changed" when it did not. The
// page never draws a type the domain withheld: a line with no Label draws no label word.
func TestShifts_TheLogDrawsTheLabelLines(t *testing.T) {
	grid := newGrid()
	monday := workweek.WeekOf(gridToday).Monday()
	grid.entries = []shifts.LogEntry{{ID: uuid.New(), Kind: shifts.LogReplaceDays, Unit: "Valletta · Kitchen", Writer: "Anna Vella",
		At: time.Date(2026, 6, 16, 9, 30, 0, 0, time.UTC),
		Labels: []shifts.LogLabel{
			{Kind: shifts.LogLabelMarked, Employee: "Maria Borg", Day: monday, Label: shifts.LabelWeeklyOff},
			{Kind: shifts.LogLabelRemoved, Employee: "Maria Borg", Day: monday, Label: shifts.LabelAnnual},
			{Kind: shifts.LogLabelMarked, Employee: "Joe Camilleri", Day: gridToday},
		}}}
	b := shiftsBrowser(t, "owner", ownerScope(), grid, nil, nil)
	rec := b.do(http.MethodGet, shiftsLogHref, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("the log: %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"Marked Weekly Off · Maria Borg · Mon 15 Jun", "Removed Annual Leave · Maria Borg · Mon 15 Jun",
		"Day label changed · Joe Camilleri · Wed 17 Jun"} {
		if !strings.Contains(body, want) {
			t.Errorf("the log does not draw %q", want)
		}
	}
	if n := strings.Count(body, "Day label changed"); n != 1 {
		t.Errorf("%d typeless lines, want the one whose type was withheld", n)
	}
}

// fakeDivisor answers the business's leave divisor and counts the reads.
type fakeDivisor struct {
	mu      sync.Mutex
	divisor int
	err     error
	reads   int
}

func (f *fakeDivisor) LeaveDivisor(context.Context, uuid.UUID) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads++
	return f.divisor, f.err
}

// TestShifts_TheDivisorReachesTheSplit (M17-23 choice 6): head office's grid hands the business's divisor to the
// split; a failed read fails the page (503, Retry) -- a split by the wrong divisor would be a wrong number; a branch
// manager's grid (no split) does not read it.
func TestShifts_TheDivisorReachesTheSplit(t *testing.T) {
	grid, d := newGrid(), &fakeDivisor{divisor: 7}
	b := shiftsBrowser(t, "owner", ownerScope(), grid, nil, nil, HRDivisor(d))
	if rec := b.do(http.MethodGet, gridURL(gridVenue, ""), nil); rec.Code != http.StatusOK {
		t.Fatalf("GET the grid: %d", rec.Code)
	}
	if q := grid.queries[len(grid.queries)-1]; q.Divisor != 7 || !q.Split {
		t.Errorf("the grid was asked with divisor %d (split %v), want 7", q.Divisor, q.Split)
	}

	d.err = errors.New("boom")
	if rec := b.do(http.MethodGet, gridURL(gridVenue, ""), nil); rec.Code != http.StatusServiceUnavailable ||
		!strings.Contains(rec.Body.String(), ">Retry</a>") {
		t.Errorf("a failed divisor read: %d, want 503 with Retry", rec.Code)
	}

	branchGrid, branchDivisor := newGrid(), &fakeDivisor{divisor: 7}
	branch := shiftsBrowser(t, "manager", branchScope(gridVenue), branchGrid, nil, nil, HRDivisor(branchDivisor))
	if rec := branch.do(http.MethodGet, gridURL(gridVenue, ""), nil); rec.Code != http.StatusOK || branchDivisor.reads != 0 {
		t.Errorf("a branch manager's grid: %d after %d divisor read(s), want 200 and none", rec.Code, branchDivisor.reads)
	}
}

// TestShifts_TheHeadersSayWhatTheyCount (M17-39 choice 8, T12 (a)): head office's Fixed Hours and Overtime headers are
// described by their hints, drawn under the grid too; a column the menu hides takes its hint with it; a branch's grid
// (no Fixed, no Overtime) draws neither. Only the hint is new: the figures are TestShifts_TheTwoViews'.
func TestShifts_TheHeadersSayWhatTheyCount(t *testing.T) {
	cols := &fakeColumns{cols: map[string]bool{}}
	head := shiftsBrowser(t, "owner", ownerScope(), newGrid(), nil, cols)
	body := head.do(http.MethodGet, gridURL(gridVenue, ""), nil).Body.String()
	for _, want := range []string{
		`aria-describedby="shifts-fixed-tip">Fixed Hours</th>`, `aria-describedby="shifts-overtime-tip">Overtime</th>`,
		`id="shifts-fixed-tip"`, `id="shifts-overtime-tip"`,
		// templ escapes the apostrophe ("unit's" is "unit&#39;s").
		html.EscapeString(shiftsFixedTip), html.EscapeString(shiftsOvertimeTip),
	} {
		if !strings.Contains(body, want) {
			t.Errorf("head office's grid lacks %q", want)
		}
	}
	cols.cols = map[string]bool{shiftsColumnFixed: false, shiftsColumnOvertime: true}
	body = head.do(http.MethodGet, gridURL(gridVenue, ""), nil).Body.String()
	if strings.Contains(body, "shifts-fixed-tip") || !strings.Contains(body, `id="shifts-overtime-tip"`) {
		t.Error("a hidden Fixed Hours kept its hint, or the shown Overtime lost its")
	}
	branch := shiftsBrowser(t, "manager", branchScope(gridVenue), newGrid(), nil, cols)
	body = branch.do(http.MethodGet, gridURL(gridVenue, ""), nil).Body.String()
	if strings.Contains(body, "shifts-fixed-tip") || strings.Contains(body, "shifts-overtime-tip") {
		t.Error("the branch view draws a Fixed Hours or Overtime hint")
	}
}
