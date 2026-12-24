package handler

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/permission"
)

// whMenuBrowser is an owner's Work Hours page with a column preference stored (cols; nil: nothing stored), the plan read
// and the day reader wired, so a cell is a button whose modal address carries the page's columns.
func whMenuBrowser(t *testing.T, cols map[string]bool) (*browser, *fakeWorkHoursGrid, *fakeColumns) {
	t.Helper()
	g := &fakeWorkHoursGrid{grid: whPlanWeek()}
	prefs := &fakeColumns{cols: cols}
	deps := WorkHoursDeps{Grid: g, Units: newGrid(), On: func(id uuid.UUID) bool { return id == panelTestTenant },
		Day: &fakeWorkDay{day: wdDay()}, UnknownPerson: errWDUnknown}
	return whBrowserWith(t, "owner", ownerScope(), deps, ShiftGrid(newGrid()), PanelColumns(prefs)), g, prefs
}

// whHeads is the grid's column headers, in order.
func whHeads(t *testing.T, body string) []string {
	t.Helper()
	head := regexp.MustCompile(`(?s)<thead>.*?</thead>`).FindString(body)
	var out []string
	for _, m := range regexp.MustCompile(`(?s)<th scope="col"[^>]*>(.*?)</th>`).FindAllStringSubmatch(head, -1) {
		out = append(out, strings.TrimSpace(m[1]))
	}
	return out
}

// TestWorkHours_TheMenuHidesAColumn (M17-39 choice 5): head office's stored menu hides Overtime and Difference -- the
// header, every row and the footer lose those two cells alike; the menu is drawn with the stored state; a cell's modal
// address carries the one column of each pair that is drawn.
func TestWorkHours_TheMenuHidesAColumn(t *testing.T) {
	b, g, prefs := whMenuBrowser(t, map[string]bool{workHoursColumnOvertime: false, workHoursColumnDifference: false})
	body := whGET(t, b, whURL(gridVenue), http.StatusOK)
	if prefs.reads != 1 {
		t.Errorf("the preference was read %d times; want once", prefs.reads)
	}
	heads := strings.Join(whHeads(t, body), "|")
	if !strings.Contains(heads, "Fixed Hours") || !strings.Contains(heads, "Planned Hours") ||
		strings.Contains(heads, "Overtime") || strings.Contains(heads, "Difference") {
		t.Errorf("the header is %s; want Fixed Hours and Planned Hours without Overtime and Difference", heads)
	}
	head, rows := whColumnCounts(t, body)
	if head != 11 {
		t.Errorf("the header has %d columns; want 11", head)
	}
	for i, n := range rows {
		if n != head {
			t.Errorf("row %d has %d cells; the header has %d", i, n, head)
		}
	}
	if !strings.Contains(body, `aria-label="Choose columns"`) {
		t.Fatal("head office's page draws no column menu")
	}
	for name, checked := range map[string]bool{workHoursColumnFixed: true, workHoursColumnOvertime: false,
		workHoursColumnPlanned: true, workHoursColumnDifference: false} {
		box := regexp.MustCompile(`<input type="checkbox" name="` + name + `"[^>]*>`).FindString(body)
		if box == "" || strings.Contains(box, "checked") != checked {
			t.Errorf("the menu's %s box is %q; want checked %v", name, box, checked)
		}
	}
	if !strings.Contains(body, "columns=fixed_hours") || !strings.Contains(body, "planned=planned_hours") {
		t.Error("a cell's modal address does not carry the drawn columns")
	}
	if g.queries[0].Overtime == nil || !g.queries[0].Planned {
		t.Error("a pair with one column shown was not read")
	}
}

// TestWorkHours_AHiddenPairIsNotRead (choice 5: a hidden column is not computed): with all four off the grid is asked
// for neither read and draws the 9 base columns; the menu stays, every box unchecked.
func TestWorkHours_AHiddenPairIsNotRead(t *testing.T) {
	b, g, _ := whMenuBrowser(t, map[string]bool{workHoursColumnFixed: false, workHoursColumnOvertime: false,
		workHoursColumnPlanned: false, workHoursColumnDifference: false})
	body := whGET(t, b, whURL(gridVenue), http.StatusOK)
	if g.asked() != 1 || g.queries[0].Overtime != nil || g.queries[0].Planned {
		t.Errorf("a hidden pair was read (Overtime %v, Planned %v)", g.queries[0].Overtime != nil, g.queries[0].Planned)
	}
	if head, _ := whColumnCounts(t, body); head != 9 {
		t.Errorf("the header has %d columns; want 9", head)
	}
	if !strings.Contains(body, `aria-label="Choose columns"`) || strings.Contains(body, `value="on" class="min-h-11 w-11 accent-tappa-green" checked`) {
		t.Error("the menu is missing or draws a box checked")
	}
	if strings.Contains(body, "columns=") || strings.Contains(body, "planned=") {
		t.Error("a cell's modal address asks for a pair the page did not draw")
	}
}

// TestWorkHours_ABranchHasNoMenu (T16 (a)): a branch manager's page reads no column preference and draws no menu --
// and asks the grid for neither read, the handler's guard beside the reader's own (a branch's Fixed and Overtime are
// T6, T9's; its Planned and Difference T16 (a)'s none).
func TestWorkHours_ABranchHasNoMenu(t *testing.T) {
	prefs := &fakeColumns{cols: map[string]bool{workHoursColumnFixed: false}}
	g := &fakeWorkHoursGrid{grid: whWeek()}
	b := whBrowser(t, "manager", branchScope(gridVenue), g, nil, true, PanelColumns(prefs))
	body := whGET(t, b, whURL(gridVenue), http.StatusOK)
	if strings.Contains(body, `aria-label="Choose columns"`) || prefs.reads != 0 {
		t.Errorf("a branch's page: menu drawn %v, preference read %d times", strings.Contains(body, "Choose columns"), prefs.reads)
	}
	if g.asked() != 1 || g.queries[0].Overtime != nil || g.queries[0].Planned {
		t.Errorf("a branch's page asked for a column read (Overtime %v, Planned %v)", g.queries[0].Overtime != nil, g.queries[0].Planned)
	}
}

// TestWorkHours_TheStoredMenuIgnoresUnknownNamesAndRestores (M17-39 Kabul 5): a stored name the menu does not know is
// ignored -- every known column is drawn and the unknown one is not written back --, and a press that turns a hidden
// column back on restores it: the next page draws it again and asks for its read.
func TestWorkHours_TheStoredMenuIgnoresUnknownNamesAndRestores(t *testing.T) {
	b, g, prefs := whMenuBrowser(t, map[string]bool{"break_minutes": false, workHoursColumnOvertime: false})
	body := whGET(t, b, whURL(gridVenue), http.StatusOK)
	if head, _ := whColumnCounts(t, body); head != 12 || strings.Contains(strings.Join(whHeads(t, body), "|"), "Overtime") {
		t.Errorf("an unknown stored name: the header has %d columns (want 12, Overtime alone hidden)", head)
	}
	if strings.Contains(body, `name="break_minutes"`) {
		t.Error("the menu draws a box for a name it does not know")
	}

	rec := b.do(http.MethodPost, workHoursColumnsHref, url.Values{workHoursColumnFixed: {"on"}, workHoursColumnOvertime: {"on"},
		workHoursColumnPlanned: {"on"}, workHoursColumnDifference: {"on"}, "unit": {gridVenue.String()}, "week": {"2026-06-15"}})
	if rec.Code != http.StatusSeeOther || len(prefs.writes) != 1 {
		t.Fatalf("the restoring press: %d, %d writes", rec.Code, len(prefs.writes))
	}
	if _, ok := prefs.writes[0]["break_minutes"]; ok || !prefs.writes[0][workHoursColumnOvertime] {
		t.Errorf("stored %v; want the four known columns, Overtime on", prefs.writes[0])
	}
	prefs.cols = prefs.writes[0]
	body = whGET(t, b, whURL(gridVenue), http.StatusOK)
	if head, _ := whColumnCounts(t, body); head != 13 || !strings.Contains(strings.Join(whHeads(t, body), "|"), "Overtime") {
		t.Errorf("restored: the header has %d columns; want 13 with Overtime", head)
	}
	if last := g.queries[len(g.queries)-1]; last.Overtime == nil || !last.Planned {
		t.Error("the restored page did not ask for both reads")
	}
}

// TestWorkHours_TheColumnPress: head office's press stores all four columns' state and returns to the same week; a
// branch manager's press writes nothing.
func TestWorkHours_TheColumnPress(t *testing.T) {
	b, _, prefs := whMenuBrowser(t, nil)
	rec := b.do(http.MethodPost, workHoursColumnsHref, url.Values{workHoursColumnFixed: {"on"}, workHoursColumnPlanned: {"on"},
		"unit": {gridVenue.String()}, "week": {"2026-06-17"}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != workHoursHref+"?unit="+gridVenue.String()+"&week=2026-06-15" {
		t.Errorf("the press: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	want := map[string]bool{workHoursColumnFixed: true, workHoursColumnOvertime: false, workHoursColumnPlanned: true, workHoursColumnDifference: false}
	if len(prefs.writes) != 1 || len(prefs.writes[0]) != len(want) {
		t.Fatalf("stored %v; want %v", prefs.writes, want)
	}
	for k, v := range want {
		if prefs.writes[0][k] != v {
			t.Errorf("stored %s = %v; want %v", k, prefs.writes[0][k], v)
		}
	}
	branchPrefs := &fakeColumns{}
	branch := whBrowser(t, "manager", branchScope(gridVenue), &fakeWorkHoursGrid{grid: whWeek()}, nil, true, PanelColumns(branchPrefs))
	if rec := branch.do(http.MethodPost, workHoursColumnsHref, url.Values{workHoursColumnFixed: {"on"}}); rec.Code != http.StatusSeeOther {
		t.Errorf("a branch manager's press: %d", rec.Code)
	}
	if len(branchPrefs.writes) != 0 {
		t.Error("a branch manager's column press was written")
	}
}

// TestWorkDay_TheRefreshedRowKeepsOneColumnOfAPair: a page that drew Overtime alone (columns=overtime) gets a refreshed
// row and footer of 10 cells -- the base 9 and Overtime -- and the read after the write asks for the overtime read.
func TestWorkDay_TheRefreshedRowKeepsOneColumnOfAPair(t *testing.T) {
	d := wdDay()
	d.Overtime = workhours.OvertimeRead
	w := newWDWorld(t, "owner", ownerScope(), false, d)
	w.grid.grid = whColumnsWeek(false)
	form := whVoidForm(false)
	form.Set("columns", workHoursColumnOvertime)
	res := w.hx(http.MethodPost, workDayVoidHref, form, nil)
	if res.Code != http.StatusOK {
		t.Fatalf("a void: %d", res.Code)
	}
	if row, foot := whAnswerCells(res.Body.String()); row != 10 || foot != 10 {
		t.Errorf("the refreshed row has %d cells and the footer %d; want 10 and 10", row, foot)
	}
	if asked := w.day.asked; len(asked) != 2 || asked[1].Overtime == nil || asked[1].Planned {
		t.Errorf("the day reads: %d; want the bare read and one with the overtime read alone", len(asked))
	}
}

// TestWorkHoursShape_TheModalsParametersRoundTrip: every one of the sixteen shapes survives its two parameters; an
// unknown value is neither column.
func TestWorkHoursShape_TheModalsParametersRoundTrip(t *testing.T) {
	for n := range 16 {
		s := workHoursShape{fixed: n&1 != 0, overtime: n&2 != 0, planned: n&4 != 0, difference: n&8 != 0}
		if got := workHoursShapeFrom(s.columnsValue(), s.plannedValue()); got != s {
			t.Errorf("%+v came back %+v", s, got)
		}
	}
	if got := workHoursShapeFrom("yes", "difference_x"); got != (workHoursShape{}) {
		t.Errorf("unknown values read as %+v", got)
	}
}

// TestWorkDay_ALockedWeekKeepsNoPlanShape (the lens's LOW on 0fb23eee): a locked unit-week reads no plan and its page
// draws neither plan column, so a ?planned=1 on it -- hand-set, or from a page drawn before the lock -- is dropped once
// the day is read: the modal's own address and its hidden field carry no plan, so no refreshed row gains an unheaded
// cell. The pair the page drew (columns=1) is kept. CONTROL: the same address on an unlocked week keeps planned=1.
func TestWorkDay_ALockedWeekKeepsNoPlanShape(t *testing.T) {
	for _, locked := range []bool{false, true} {
		d := wdDay()
		d.Overtime, d.Planned = workhours.OvertimeRead, !locked
		d.PageLock.Locked, d.Locked = locked, locked
		w := newWDWorld(t, "owner", ownerScope(), false, d)
		q := wdQuery(gridVenue, whPersonA, "unit")
		q.Set("columns", "1")
		q.Set("planned", "1")
		body := w.hx(http.MethodGet, workDayHref+"?"+q.Encode(), nil, nil).Body.String()
		field := regexp.MustCompile(`<input type="hidden" name="planned" value="([^"]*)"`).FindStringSubmatch(body)
		if field == nil {
			t.Fatalf("locked %v: the modal has no planned field", locked)
		}
		if got, want := field[1], map[bool]string{false: "1", true: ""}[locked]; got != want {
			t.Errorf("locked %v: the planned field is %q; want %q", locked, got, want)
		}
		if strings.Contains(body, "planned=1") == locked {
			t.Errorf("locked %v: the modal's address carries planned=1: %v", locked, !locked)
		}
		if !strings.Contains(body, `<input type="hidden" name="columns" value="1"`) {
			t.Errorf("locked %v: the drawn pair was dropped", locked)
		}
	}
}

// whMenuBrowserAs is whMenuBrowser for any role and scope, over the grid given.
func whMenuBrowserAs(t *testing.T, role string, scope permission.Scope, grid workhours.Grid, cols map[string]bool) (*browser, *fakeWorkHoursGrid, *fakeColumns) {
	t.Helper()
	g := &fakeWorkHoursGrid{grid: grid}
	prefs := &fakeColumns{cols: cols}
	deps := WorkHoursDeps{Grid: g, Units: newGrid(), On: func(id uuid.UUID) bool { return id == panelTestTenant },
		Day: &fakeWorkDay{day: wdDay()}, UnknownPerson: errWDUnknown}
	return whBrowserWith(t, role, scope, deps, ShiftGrid(newGrid()), PanelColumns(prefs)), g, prefs
}

// TestWorkHours_AHeadOfficeManagerHasTheMenu (M17-39 choice 5): the menu follows the view, so a manager in `all` mode
// -- head office, not only the owner -- reads the stored menu, draws it and is asked the shown pairs alone.
func TestWorkHours_AHeadOfficeManagerHasTheMenu(t *testing.T) {
	b, g, prefs := whMenuBrowserAs(t, "manager", ownerScope(), whPlanWeek(), map[string]bool{workHoursColumnPlanned: false,
		workHoursColumnDifference: false})
	body := whGET(t, b, whURL(gridVenue), http.StatusOK)
	if !strings.Contains(body, `aria-label="Choose columns"`) || prefs.reads != 1 {
		t.Errorf("a head-office manager: menu drawn %v, preference read %d times; want the menu, read once",
			strings.Contains(body, "Choose columns"), prefs.reads)
	}
	if head, _ := whColumnCounts(t, body); head != 11 {
		t.Errorf("a head-office manager's stored menu: the header has %d columns; want 11 (the plan pair hidden)", head)
	}
	if g.asked() != 1 || g.queries[0].Overtime == nil || g.queries[0].Planned {
		t.Errorf("a head-office manager was asked Overtime %v, Planned %v; want the shown pair alone",
			g.queries[0].Overtime != nil, g.queries[0].Planned)
	}
}

// TestWorkHours_AnEmptyPairFootsToADash (M17-39 choice 4, Kabul 4): with both pairs read and no row carrying a value
// (every row ineligible and unplanned), the footer's four cells are "—": a blank is not summed, and nothing becomes 0.
func TestWorkHours_AnEmptyPairFootsToADash(t *testing.T) {
	g := whPlanWeek()
	for i := range g.Rows {
		g.Rows[i].Fixed, g.Rows[i].Overtime, g.Rows[i].Planned, g.Rows[i].Difference = nil, nil, nil, nil
	}
	g.FixedTotal, g.OvertimeTotal, g.PlannedTotal, g.DifferenceTotal = nil, nil, nil, nil
	b, _, _ := whMenuBrowserAs(t, "owner", ownerScope(), g, nil)
	body := whGET(t, b, whURL(gridVenue), http.StatusOK)
	foot := regexp.MustCompile(`(?s)<tfoot.*?</tfoot>`).FindString(body)
	cells := regexp.MustCompile(`(?s)<td.*?</td>`).FindAllString(foot, -1)
	if len(cells) < 4 {
		t.Fatalf("the footer has %d cells", len(cells))
	}
	for i, c := range cells[len(cells)-4:] {
		if !strings.Contains(c, `<span class="wh-total">—</span>`) {
			t.Errorf("the footer's column %d is %q; want \"—\"", i+1, c)
		}
	}
}
