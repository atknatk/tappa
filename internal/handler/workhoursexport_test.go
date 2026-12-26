package handler

// workhoursexport_test.go -- M17-36's unit export through the real router (fakes of the reader; no database) and its
// sheet layout (pure).

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
)

// fakeWorkHoursExport answers the export read and records what it was asked.
type fakeWorkHoursExport struct {
	mu      sync.Mutex
	export  workhours.Export
	err     error
	queries []workhours.ExportQuery
}

func (f *fakeWorkHoursExport) Export(_ context.Context, q workhours.ExportQuery) (workhours.Export, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queries = append(f.queries, q)
	e := f.export
	e.Unit, e.Range = q.Unit, q.Range
	return e, f.err
}

func (f *fakeWorkHoursExport) asked() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.queries)
}

var (
	errWHExportInvalid = errors.New("the unit is not in view")
	errWHExportTooMany = errors.New("too many records")
)

// whExportBrowser is the Work Hours panel with the export wired; on is the parity switch's answer; more are further
// options (M17-55's connection mark).
func whExportBrowser(t *testing.T, role string, scope permission.Scope, x *fakeWorkHoursExport, on bool, more ...AdminAuthOption) *browser {
	t.Helper()
	deps := WorkHoursDeps{Grid: &fakeWorkHoursGrid{grid: whWeek()}, Units: newGrid(), Invalid: errWHExportInvalid, TooMany: errWHExportTooMany,
		On: func(id uuid.UUID) bool { return on && id == panelTestTenant }}
	if x != nil {
		deps.Export = x
	}
	return whBrowserWith(t, role, scope, deps, more...)
}

func whExportURL(unit uuid.UUID, from, to string) string {
	return workHoursExportHref + "?unit=" + unit.String() + "&from=" + from + "&to=" + to
}

// whSheetXML is the export's sheet part, as text.
func whSheetXML(t *testing.T, doc []byte) string {
	t.Helper()
	z, err := zip.NewReader(bytes.NewReader(doc), int64(len(doc)))
	if err != nil {
		t.Fatalf("the export is not a zip: %v", err)
	}
	for _, f := range z.File {
		if f.Name != "xl/worksheets/sheet1.xml" {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(rc)
		if err != nil {
			t.Fatal(err)
		}
		if err := rc.Close(); err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	t.Fatal("the export has no sheet")
	return ""
}

func whExportDay(d int) workweek.Date { return workweek.Date{Year: 2026, Month: 11, Day: d} }

// whExportFixture is a range of two days with a locked week, a late person and the three notes.
func whExportFixture() workhours.Export {
	a, b := uuid.New(), uuid.New()
	return workhours.Export{
		Rows: []workhours.ExportRow{
			{EmployeeID: a, Name: "=HYPERLINK(\"x\")", Days: map[workweek.Date]workhours.ExportDay{whExportDay(2): {Minutes: 480, Punched: true}}, Total: 480},
			{EmployeeID: b, Name: "Zammit Joe", Days: map[workweek.Date]workhours.ExportDay{whExportDay(3): {Punched: true}}},
		},
		After:      []workhours.ExportRow{{EmployeeID: uuid.New(), Name: "Late Comer", Days: map[workweek.Date]workhours.ExportDay{whExportDay(2): {Minutes: 60, Punched: true}}, Total: 60}},
		Weeks:      []workhours.ExportWeek{{Week: workweek.WeekOf(whExportDay(2)), Locked: true, Late: 3}},
		Pending:    true,
		Unbucketed: 2,
	}
}

// TestWorkHoursExport_TheSwitchOffIsTheRoutersOwn404 (FD-1, Kabul 7): the switch off, and a panel without the export
// reader, answer the export with the bytes an unrouted path answers. CONTROL: with both, the file is served.
func TestWorkHoursExport_TheSwitchOffIsTheRoutersOwn404(t *testing.T) {
	plain := httptest.NewRecorder()
	http.NotFound(plain, httptest.NewRequest(http.MethodGet, "/", nil))
	for name, b := range map[string]*browser{
		"switch off": whExportBrowser(t, "owner", ownerScope(), &fakeWorkHoursExport{}, false),
		"no export":  whExportBrowser(t, "owner", ownerScope(), nil, true),
	} {
		rec := b.do(http.MethodGet, whExportURL(gridVenue, "2026-11-02", "2026-11-08"), nil)
		if rec.Code != http.StatusNotFound || rec.Body.String() != plain.Body.String() {
			t.Errorf("%s: %d %q, want the router's own 404", name, rec.Code, rec.Body.String())
		}
	}
	on := whExportBrowser(t, "owner", ownerScope(), &fakeWorkHoursExport{}, true)
	if rec := on.do(http.MethodGet, whExportURL(gridVenue, "2026-11-02", "2026-11-08"), nil); rec.Code != http.StatusOK {
		t.Errorf("CONTROL: the export answered %d", rec.Code)
	}
}

// TestWorkHoursExport_TheRouteIsScoped: the export is a scoped read (ActWorkHours on the unit), as the page.
func TestWorkHoursExport_TheRouteIsScoped(t *testing.T) {
	if got := panelRouteScopes[routeKey(http.MethodGet, workHoursExportHref)]; got != scopeScoped {
		t.Errorf("the export is %s, want %s", got, scopeScoped)
	}
}

// TestWorkHoursExport_ABranchExportsItsOwnUnitAndNoOther (FD-16, Kabul 7): a branch manager exports a unit of their
// branch; another branch's unit, a unit that is not there and the reader's refusal of the view are the page's one 404
// body, and the first two never reach the reader.
func TestWorkHoursExport_ABranchExportsItsOwnUnitAndNoOther(t *testing.T) {
	x := &fakeWorkHoursExport{}
	b := whExportBrowser(t, "manager", branchScope(gridVenue), x, true)
	outside := b.do(http.MethodGet, whExportURL(gridOther, "2026-11-02", "2026-11-08"), nil)
	missing := b.do(http.MethodGet, whExportURL(uuid.New(), "2026-11-02", "2026-11-08"), nil)
	if outside.Code != http.StatusNotFound || missing.Code != http.StatusNotFound || outside.Body.String() != missing.Body.String() {
		t.Errorf("another branch's unit %d and a missing unit %d answer different 404s", outside.Code, missing.Code)
	}
	if !strings.Contains(outside.Body.String(), "This unit is not available") {
		t.Error("the 404 is not the unit's one answer")
	}
	if x.asked() != 0 {
		t.Errorf("the reader was asked %d times for refused units", x.asked())
	}
	if rec := b.do(http.MethodGet, whExportURL(gridVenue, "2026-11-02", "2026-11-08"), nil); rec.Code != http.StatusOK {
		t.Fatalf("CONTROL: the branch's own unit answered %d", rec.Code)
	}
	if q := x.queries[0]; q.Unit.LocationID != gridVenue || !q.View.Shows(gridVenue) || q.View.Shows(gridOther) {
		t.Errorf("the read is %+v, want the branch's unit in the branch's view", q)
	}
	refusing := whExportBrowser(t, "manager", branchScope(gridVenue), &fakeWorkHoursExport{err: errWHExportInvalid}, true)
	if rec := refusing.do(http.MethodGet, whExportURL(gridVenue, "2026-11-02", "2026-11-08"), nil); rec.Code != http.StatusNotFound || rec.Body.String() != outside.Body.String() {
		t.Errorf("the reader's refusal of the view answered %d, not the unit's one 404", rec.Code)
	}
}

// TestWorkHoursExport_TheRangesBounds (choice 7, Kabul 8): a start after the end, 63 days, a date that is not one, a
// year out of range and a missing date are 400 and never reach the reader; 62 days and one day are read. The reader's
// cap (TooMany) makes no file: 422 and the explaining page.
func TestWorkHoursExport_TheRangesBounds(t *testing.T) {
	x := &fakeWorkHoursExport{}
	b := whExportBrowser(t, "owner", ownerScope(), x, true)
	for _, c := range [][2]string{
		{"2026-11-09", "2026-11-08"}, {"2026-11-01", "2027-01-02"}, {"2026-02-30", "2026-03-01"},
		{"1999-12-31", "2000-01-01"}, {"", "2026-11-08"}, {"2026-11-02", ""}, {"02-11-2026", "2026-11-08"},
	} {
		if rec := b.do(http.MethodGet, whExportURL(gridVenue, c[0], c[1]), nil); rec.Code != http.StatusBadRequest {
			t.Errorf("%s..%s answered %d, want 400", c[0], c[1], rec.Code)
		}
	}
	if x.asked() != 0 {
		t.Errorf("the reader was asked %d times for refused ranges", x.asked())
	}
	for _, c := range [][2]string{{"2026-11-01", "2027-01-01"}, {"2026-11-04", "2026-11-04"}} {
		if rec := b.do(http.MethodGet, whExportURL(gridVenue, c[0], c[1]), nil); rec.Code != http.StatusOK {
			t.Errorf("CONTROL: %s..%s answered %d", c[0], c[1], rec.Code)
		}
	}
	capped := whExportBrowser(t, "owner", ownerScope(), &fakeWorkHoursExport{err: errWHExportTooMany}, true)
	rec := capped.do(http.MethodGet, whExportURL(gridVenue, "2026-11-02", "2026-11-08"), nil)
	if rec.Code != http.StatusUnprocessableEntity || strings.Contains(rec.Header().Get("Content-Type"), "spreadsheet") ||
		!strings.Contains(rec.Body.String(), "Too many records to export at once") {
		t.Errorf("past the cap: %d %q, want 422 and no file", rec.Code, rec.Header().Get("Content-Type"))
	}
}

// TestWorkHoursExport_TheFile (choices 3-5, Kabul 3-6): the response is an attachment named by the unit's ASCII slug
// and the range; the sheet is the unit's name, its columns the card's, a name starting with "=" is text, the Total row
// carries the table's sums and not the late person's, and the notes say the lock, its late records, the pending
// records and the unplaced punches.
func TestWorkHoursExport_TheFile(t *testing.T) {
	x := &fakeWorkHoursExport{export: whExportFixture()}
	b := whExportBrowser(t, "owner", ownerScope(), x, true)
	dept := gridDept
	unit := tenant.Unit{LocationID: gridVenue, DepartmentID: &dept}
	rec := b.do(http.MethodGet, whExportURL(uuid.UUID(unit.Key()), "2026-11-02", "2026-11-03"), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("the export answered %d", rec.Code)
	}
	h := rec.Header()
	if h.Get("Content-Type") != "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet" || h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Cache-Control") != "no-store" {
		t.Errorf("headers %v", h)
	}
	const name = "work-hours_valletta-kitchen_2026-11-02_2026-11-03.xlsx"
	if got := h.Get("Content-Disposition"); got != `attachment; filename="`+name+`"; filename*=UTF-8''`+name {
		t.Errorf("Content-Disposition %q", got)
	}
	sheet := whSheetXML(t, rec.Body.Bytes())
	for _, want := range []string{"Employee Name", "Mon 02 Nov", "Tue 03 Nov", "Total Hours", "Signature", "8h 0m", "0h 0m", "—",
		"After the lock", "Late Comer", "Week of 2 Nov is locked; 3 records arrived after the lock.", "Pending records are not counted.",
		"2 records couldn&#39;t be placed in a work day — the totals are incomplete.", `xSplit="1"`, `ySplit="1"`} {
		if !strings.Contains(sheet, want) {
			t.Errorf("the sheet does not carry %q", want)
		}
	}
	if strings.Contains(sheet, "<f>") || strings.Contains(sheet, "<f ") {
		t.Error("the sheet carries a formula")
	}
	if strings.Contains(sheet, "9h 0m") {
		t.Error("the Total row counts the person after the lock")
	}
}

// TestWorkHoursSheet_TheLayout (choice 3): the header, one row per person in the order given, the Total row, After the
// lock under a blank row, then the notes; the sheet's name is the unit's, cleaned.
func TestWorkHoursSheet_TheLayout(t *testing.T) {
	e := whExportFixture()
	e.Range = workweek.Range{From: whExportDay(2), Through: whExportDay(3)}
	s := workHoursSheet(e, "Valletta: [Bar]")
	if s.Name != "Valletta Bar" || s.FreezeRows != 1 || s.FreezeCols != 1 {
		t.Errorf("name %q, freeze %d/%d", s.Name, s.FreezeRows, s.FreezeCols)
	}
	text := func(i int) string {
		var parts []string
		for _, c := range s.Rows[i] {
			parts = append(parts, c.Text)
		}
		return strings.Join(parts, "|")
	}
	want := []string{
		"Employee Name|Mon 02 Nov|Tue 03 Nov|Total Hours|Signature",
		`=HYPERLINK("x")|8h 0m|—|8h 0m|`,
		"Zammit Joe|—|0h 0m|0h 0m|",
		"Total|8h 0m|0h 0m|8h 0m|",
		"",
		"After the lock",
		"Late Comer|1h 0m|—|1h 0m|",
		"",
		"Week of 2 Nov is locked; 3 records arrived after the lock.",
		"Pending records are not counted.",
		"2 records couldn't be placed in a work day — the totals are incomplete.",
	}
	if len(s.Rows) != len(want) {
		t.Fatalf("%d rows, want %d", len(s.Rows), len(want))
	}
	for i, w := range want {
		if got := text(i); got != w {
			t.Errorf("row %d = %q, want %q", i, got, w)
		}
	}
	e.Weeks[0].Late = 0
	if notes := workHoursExportNotes(e); notes[0] != "Week of 2 Nov is locked." {
		t.Errorf("a locked week with no late record says %q", notes[0])
	}
}

// TestWorkHoursPage_WeekAndCustom (choice 7): with the export wired the page draws the Week / Custom switch; Week keeps
// the grid, the lock and an Export link of the drawn week; Custom draws no grid (the grid is not read), no week
// navigation, no lock and no band, but a Start date / End date form to the export, this week by default, and the
// empty state's sentence. Without the export there is no switch, and ?mode=custom is the week.
func TestWorkHoursPage_WeekAndCustom(t *testing.T) {
	g := &fakeWorkHoursGrid{grid: whWeek()}
	g.grid.Lock = workhours.Lock{Locked: true}
	b := whBrowserWith(t, "owner", ownerScope(), WorkHoursDeps{Grid: g, Units: newGrid(), Export: &fakeWorkHoursExport{}, Lock: &fakeWeekLock{},
		On: func(uuid.UUID) bool { return true }})
	week := whGET(t, b, whURL(gridVenue)+"&week=2026-11-04", http.StatusOK)
	for _, want := range []string{`aria-label="Range"`, ">Custom<", `aria-label="Week"`, "Locked",
		"/admin/work-hours/export.xlsx?unit=" + gridVenue.String() + "&amp;from=2026-11-02&amp;to=2026-11-08&amp;mode=week"} {
		if !strings.Contains(week, want) {
			t.Errorf("Week does not draw %q", want)
		}
	}
	read := g.asked()
	custom := whGET(t, b, whURL(gridVenue)+"&week=2026-11-04&mode=custom", http.StatusOK)
	if g.asked() != read {
		t.Error("Custom read the grid")
	}
	for _, want := range []string{"Choose the dates, then export.", `name="from" value="2026-11-02"`, `name="to" value="2026-11-08"`,
		`action="/admin/work-hours/export.xlsx"`, `name="unit" value="` + gridVenue.String() + `"`} {
		if !strings.Contains(custom, want) {
			t.Errorf("Custom does not draw %q", want)
		}
	}
	for _, refused := range []string{`aria-label="Week"`, "work-hours-board", "Locked", "shift-band", workHoursLockHref} {
		if strings.Contains(custom, refused) {
			t.Errorf("Custom draws %q", refused)
		}
	}
	plain := whBrowserWith(t, "owner", ownerScope(), WorkHoursDeps{Grid: &fakeWorkHoursGrid{grid: whWeek()}, Units: newGrid(),
		On: func(uuid.UUID) bool { return true }})
	if body := whGET(t, plain, whURL(gridVenue)+"&mode=custom", http.StatusOK); strings.Contains(body, `aria-label="Range"`) ||
		strings.Contains(body, "export.xlsx") || !strings.Contains(body, "work-hours-board") {
		t.Error("without the export the page draws the switch, or ?mode=custom is not the week")
	}
}

// TestWorkHoursSheet_AWeekFilesColumns (M17-39 T15 (a)): a file whose week read Fixed Hours and Overtime carries both
// after Total Hours -- Overtime signed and named weekly, before netting -- in every row, the Total row (the reader's
// sums) and the rows after the lock (live, in no sum); a file that read neither keeps choice 3's layout; a TooMany read
// says why in a note.
func TestWorkHoursSheet_AWeekFilesColumns(t *testing.T) {
	e := whExportFixture()
	e.Range = workweek.Range{From: whExportDay(2), Through: whExportDay(3)}
	e.Overtime, e.FixedTotal, e.OvertimeTotal = workhours.OvertimeRead, whMinutes(4800), whMinutes(-3840)
	e.Rows[0].Fixed, e.Rows[0].Overtime = whMinutes(2400), whMinutes(480-2400)
	e.Rows[1].Fixed, e.Rows[1].Overtime = whMinutes(2400), whMinutes(-2400)
	e.After[0].Overtime = whMinutes(60)
	s := workHoursSheet(e, "Valletta")
	text := func(i int) string {
		var parts []string
		for _, c := range s.Rows[i] {
			parts = append(parts, c.Text)
		}
		return strings.Join(parts, "|")
	}
	for i, want := range map[int]string{
		0: "Employee Name|Mon 02 Nov|Tue 03 Nov|Total Hours|Fixed Hours|Overtime (weekly, before netting)|Signature",
		1: `=HYPERLINK("x")|8h 0m|—|8h 0m|40h 0m|-32h 0m|`,
		2: "Zammit Joe|—|0h 0m|0h 0m|40h 0m|-40h 0m|",
		3: "Total|8h 0m|0h 0m|8h 0m|80h 0m|-64h 0m|",
		6: "Late Comer|1h 0m|—|1h 0m|—|+1h 0m|",
	} {
		if got := text(i); got != want {
			t.Errorf("row %d = %q, want %q", i, got, want)
		}
	}
	e.Overtime = workhours.OvertimeNotRead
	if s = workHoursSheet(e, "Valletta"); text(0) != "Employee Name|Mon 02 Nov|Tue 03 Nov|Total Hours|Signature" {
		t.Errorf("a file that read neither column has the header %q; want choice 3's", text(0))
	}
	e.Overtime = workhours.OvertimeTooMany
	notes := workHoursExportNotes(e)
	if len(notes) == 0 || notes[len(notes)-2] != workHoursExportOvertimeUnread {
		t.Errorf("a TooMany read's notes: %q", notes)
	}
}

// TestWorkHoursExport_AsksAsThePageAsks (T15 (a)): Week mode's file -- the page's own address, mode=week -- hands the
// reader the page's overtime ask; a Custom range never does, a full Monday-to-Sunday one included (T15 (a)'s "Custom
// carries none"); the reader still reads the ask only for one week (workhours.OneWeek).
func TestWorkHoursExport_AsksAsThePageAsks(t *testing.T) {
	x := &fakeWorkHoursExport{export: whExportFixture()}
	b := whExportBrowser(t, "owner", ownerScope(), x, true)
	weekFile := workHoursExportURL(gridVenue, workweek.WeekOf(whExportDay(2)).Range())
	if rec := b.do(http.MethodGet, weekFile, nil); rec.Code != http.StatusOK {
		t.Fatalf("the export answered %d", rec.Code)
	}
	if x.asked() != 1 || x.queries[0].Overtime == nil || x.queries[0].Overtime.WeekOver != workweek.WeekOverSundayBusinessDay {
		t.Error("Week mode's export did not ask for the page's columns")
	}
	if rec := b.do(http.MethodGet, whExportURL(gridVenue, "2026-11-02", "2026-11-08"), nil); rec.Code != http.StatusOK {
		t.Fatalf("a Custom export answered %d", rec.Code)
	}
	if x.asked() != 2 || x.queries[1].Overtime != nil {
		t.Error("a Custom range of one full week asked for the columns")
	}
	// A branch's Week file carries the columns too: its Fixed and Overtime are head office's figure (T6 (a), T9 (a)).
	bx := &fakeWorkHoursExport{export: whExportFixture()}
	branch := whExportBrowser(t, "manager", branchScope(gridVenue), bx, true)
	if rec := branch.do(http.MethodGet, weekFile, nil); rec.Code != http.StatusOK {
		t.Fatalf("CONTROL: the branch's export answered %d", rec.Code)
	}
	if bx.asked() != 1 || bx.queries[0].Overtime == nil || bx.queries[0].Overtime.WeekOver != workweek.WeekOverSundayBusinessDay {
		t.Error("a branch's Week file did not ask for the page's columns")
	}
}
