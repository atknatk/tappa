package handler

import (
	"bytes"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/leaverules"
	"github.com/atknatk/tappa/internal/domain/shiftplan"
	"github.com/atknatk/tappa/internal/domain/shifts"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/pdf/fonts"
	"github.com/atknatk/tappa/internal/pdf/pdftest"
)

// The weekly schedule PDF (M17-18) through the real router and the Shifts page's fake reader: the file is read back by
// pdftest (the xref offsets measured, the text through ToUnicode), so every check below is on what a viewer shows.

var gridWeekOf = workweek.WeekOf(gridToday)

// fetchSchedule gets the export and parses it.
func fetchSchedule(t *testing.T, b *browser, variant string) (*pdftest.File, []pdftest.Run, string) {
	t.Helper()
	rec := b.do(http.MethodGet, shiftsPDFURL(gridVenue, gridWeekOf, variant), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET the %s export: %d\n%s", variant, rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/pdf" {
		t.Fatalf("Content-Type %q", ct)
	}
	for k, want := range map[string]string{"Cache-Control": "no-store", "X-Content-Type-Options": "nosniff"} {
		if got := rec.Header().Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	f, err := pdftest.Parse(rec.Body.Bytes())
	if err != nil {
		t.Fatalf("the export is not a well-formed PDF: %v", err)
	}
	runs, err := f.Runs()
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	return f, runs, rec.Header().Get("Content-Disposition")
}

// joined is every run's text, a space between runs: a header wrapped onto two lines reads as one phrase.
func joined(runs []pdftest.Run) string { return strings.Join(pdftest.Texts(runs), " ") }

// rowOf is the runs on one row's first baseline, left to right: the row whose first cell starts with first.
func rowOf(t *testing.T, runs []pdftest.Run, first string) []pdftest.Run {
	t.Helper()
	at := slices.IndexFunc(runs, func(r pdftest.Run) bool { return r.Text == first })
	if at < 0 {
		t.Fatalf("no run %q in %q", first, pdftest.Texts(runs))
	}
	var row []pdftest.Run
	for _, r := range runs {
		if r.Page == runs[at].Page && r.Y == runs[at].Y {
			row = append(row, r)
		}
	}
	slices.SortFunc(row, func(a, b pdftest.Run) int {
		switch {
		case a.X < b.X:
			return -1
		case a.X > b.X:
			return 1
		}
		return 0
	})
	return row
}

// TestShortNames: a name of 19 characters prints as it is, of 20 as its first and last word; two shortenings that
// collide both print in full, and so does a shortening that collides with a name printed as it is. Characters, not
// bytes: Maltese letters are two bytes each.
func TestShortNames(t *testing.T) {
	tests := []struct {
		name string
		in   []string
		want []string
	}{
		{"nineteen stays", []string{"Maria Antonia Borgg"}, []string{"Maria Antonia Borgg"}},
		{"twenty shortens", []string{"Maria Antonia Borggg"}, []string{"Maria Borggg"}},
		{"characters not bytes", []string{"Ċensu Ġużeppi Żammi"}, []string{"Ċensu Ġużeppi Żammi"}},
		{"maltese shortens", []string{"Ċensu Ġużeppi Ħabib Żammit"}, []string{"Ċensu Żammit"}},
		{"one word stays", []string{"Mariaantoniaborgcamilleri"}, []string{"Mariaantoniaborgcamilleri"}},
		{"a collision reverts both", []string{"Maria Antonia Grech Borg", "Maria Carmela Vella Borg", "Joe Borg"},
			[]string{"Maria Antonia Grech Borg", "Maria Carmela Vella Borg", "Joe Borg"}},
		{"a collision with a short name reverts", []string{"Maria Borg", "Maria Antonia Grech Borg"},
			[]string{"Maria Borg", "Maria Antonia Grech Borg"}},
		{"no collision keeps both short", []string{"Maria Antonia Grech Borg", "Maria Carmela Vella Abela"},
			[]string{"Maria Borg", "Maria Abela"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := shortNames(tt.in); !slices.Equal(got, tt.want) {
				t.Errorf("shortNames(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

// TestShiftsPDF_TheTwoVariants: with totals, the file is schedule_<monday>.pdf with the title, the header row, a Total
// Hours column and a Daily Total row; without, schedule_<monday>_share.pdf with neither and wider day columns; an
// unknown variant is a 400.
func TestShiftsPDF_TheTwoVariants(t *testing.T) {
	b := shiftsBrowser(t, "owner", ownerScope(), newGrid(), nil, nil)
	_, runs, disposition := fetchSchedule(t, b, shiftsPDFTotals)
	if disposition != `attachment; filename="schedule_2026-06-15.pdf"` {
		t.Errorf("Content-Disposition %q", disposition)
	}
	text := joined(runs)
	for _, want := range []string{"Valletta Weekly Employee Schedule (2026/06/15 - 2026/06/21)", "Employee",
		"Monday (15/06)", "Wednesday (17/06)", "Sunday (21/06)", "Total Hours", "Daily Total"} {
		if !strings.Contains(text, want) {
			t.Errorf("the file with totals lacks %q:\n%s", want, text)
		}
	}
	// Monday starts after the name column in both; Tuesday starts a day column later, so it moves when the days widen.
	withDay := rowOf(t, runs, "Monday (15/06)")[2].X

	_, share, disposition := fetchSchedule(t, b, shiftsPDFShare)
	if disposition != `attachment; filename="schedule_2026-06-15_share.pdf"` {
		t.Errorf("Content-Disposition %q", disposition)
	}
	text = joined(share)
	if strings.Contains(text, "Total Hours") || strings.Contains(text, "Daily Total") || regexp.MustCompile(`\d+ h \d+ m`).MatchString(text) {
		t.Errorf("the file without totals prints a total:\n%s", text)
	}
	if !strings.Contains(text, "Valletta Weekly Employee Schedule") || !strings.Contains(text, "09:00 - 13:00") {
		t.Errorf("the file without totals lacks the schedule:\n%s", text)
	}
	if shareDay := rowOf(t, share, "Monday (15/06)")[2].X; shareDay <= withDay {
		t.Errorf("the second day column starts at %v without totals, %v with: not wider", shareDay, withDay)
	}

	rec := b.do(http.MethodGet, shiftsPDFHref+"?unit="+gridVenue.String()+"&variant=everything", nil)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("an unknown variant: %d, want 400", rec.Code)
	}
	if rec := b.do(http.MethodGet, shiftsPDFHref+"?unit="+gridVenue.String()+"&week=2026-02-30", nil); rec.Code != http.StatusBadRequest {
		t.Errorf("a bad week: %d, want 400", rec.Code)
	}
}

// TestShiftsPDF_TheTotalsAreTheGrids: the file's numbers are the grid's -- a person's Total Hours is the row's Planned,
// the Daily Total row is the grid's day row and its last cell the footer's Planned -- through the same shiftplan
// figures the page prints (FormatPDF is FormatScreen's number with print spacing). The fake's footer (960) is not the
// sum of its day row (480), so a grand total summed in the handler would be red.
func TestShiftsPDF_TheTotalsAreTheGrids(t *testing.T) {
	grid := newGrid()
	b := shiftsBrowser(t, "owner", ownerScope(), grid, nil, nil)
	_, runs, _ := fetchSchedule(t, b, shiftsPDFTotals)
	page := b.do(http.MethodGet, gridURL(gridVenue, ""), nil).Body.String()
	g := grid.grid
	for _, p := range g.People {
		row := rowOf(t, runs, p.Name)
		last := row[len(row)-1]
		if last.Text != shiftplan.FormatPDF(p.Planned) || !strings.HasPrefix(last.Font, "IBMPlexMono-Bold") {
			t.Errorf("%s's Total Hours is %q in %s, want %q in Plex Mono Bold", p.Name, last.Text, last.Font, shiftplan.FormatPDF(p.Planned))
		}
		if !strings.Contains(page, shiftplan.FormatScreen(p.Planned)) {
			t.Errorf("the page does not print %s's Planned %q", p.Name, shiftplan.FormatScreen(p.Planned))
		}
	}
	daily := rowOf(t, runs, "Daily Total")
	var got []string
	for _, r := range daily[1:] {
		got = append(got, r.Text)
	}
	var want []string
	for _, m := range g.DayMinutes {
		want = append(want, shiftplan.FormatPDF(m))
	}
	want = append(want, shiftplan.FormatPDF(g.Footer.PlannedMinutes))
	if !slices.Equal(got, want) {
		t.Errorf("the Daily Total row is %q, want %q", got, want)
	}
	foot := regexp.MustCompile(`(?s)<tfoot>(.*?)</tfoot>`).FindStringSubmatch(page)
	if foot == nil || !strings.Contains(foot[1], shiftplan.FormatScreen(g.DayMinutes[1])) ||
		!strings.Contains(foot[1], shiftplan.FormatScreen(g.Footer.PlannedMinutes)) {
		t.Error("the page's footer does not print the same day and Planned figures")
	}
	if want[len(want)-1] != "16 h 0 m" {
		t.Errorf("the grand total prints %q, want the footer's 16 h 0 m", want[len(want)-1])
	}
}

// TestShiftsPDF_NoPayNoContractNoPersonalData: neither variant prints a pay or contract figure or a person's code,
// position or home unit -- the fake's Fixed (420), Overtime (60) and their footers (900, 75) are numbers the file never
// prints otherwise -- and the grid is read without the split.
func TestShiftsPDF_NoPayNoContractNoPersonalData(t *testing.T) {
	grid := newGrid()
	b := shiftsBrowser(t, "owner", ownerScope(), grid, nil, nil)
	for _, variant := range []string{shiftsPDFTotals, shiftsPDFShare} {
		_, runs, _ := fetchSchedule(t, b, variant)
		text := joined(runs)
		for _, not := range []string{shiftplan.FormatPDF(420), shiftplan.FormatPDF(60), shiftplan.FormatPDF(900),
			shiftplan.FormatPDF(75), "Fixed", "Overtime", "Sum", "€", "Pay", "Wage", "Cook", "E-016", "E-116", "Visitor", "Sliema"} {
			if strings.Contains(text, not) {
				t.Errorf("the %s file prints %q:\n%s", variant, not, text)
			}
		}
		if q := grid.queries[len(grid.queries)-1]; q.Split {
			t.Errorf("the %s export asked the grid to split the contract", variant)
		}
	}
}

// TestShiftsPDF_TheCellsAreTheGrids: the cell priority is the page's -- the unit's slice over the person's label (no
// "Annual Leave" printed), a label alone in italic, "Not planned" in italic, each slice on its own line -- and a
// limited visitor is printed by name with its slices.
func TestShiftsPDF_TheCellsAreTheGrids(t *testing.T) {
	b := shiftsBrowser(t, "owner", ownerScope(), newGrid(), nil, nil)
	_, runs, _ := fetchSchedule(t, b, shiftsPDFTotals)
	text := joined(runs)
	if strings.Contains(text, "Annual Leave") {
		t.Error("the label under the unit's slice is printed")
	}
	maria := rowOf(t, runs, "Maria Borg")
	if len(maria) < 8 || maria[1].Text != "09:00 - 13:00" || maria[2].Text != "09:00 - 13:00" {
		t.Fatalf("Maria's first line is %q", pdftest.Texts(maria))
	}
	second := slices.IndexFunc(runs, func(r pdftest.Run) bool { return r.Text == "14:00 - 18:00" })
	if second < 0 || runs[second].Y >= maria[2].Y || runs[second].X != maria[2].X {
		t.Error("Tuesday's second slice is not on the line under the first")
	}
	var weekly, none bool
	for _, r := range maria {
		weekly = weekly || r.Text == "Weekly Off" && r.Oblique
		none = none || r.Text == "Not planned" && r.Oblique
	}
	if !weekly || !none {
		t.Errorf("the label or Not planned is not on Maria's row in italic: %+v", maria)
	}
	if strings.Contains(text, "Day Off") {
		t.Error("an empty day prints the source's Day Off, not Not planned")
	}
	joe := rowOf(t, runs, "Joe Camilleri")
	if !slices.ContainsFunc(joe, func(r pdftest.Run) bool { return r.Text == "10:00 - 18:00" }) {
		t.Errorf("the limited visitor's slice is not printed: %q", pdftest.Texts(joe))
	}
}

// TestShiftsPDF_AMalteseNameExtractsAsItself: the names and the unit print in the brand's fonts and extract through
// ToUnicode as themselves -- a long Maltese name shortened by characters, a short one whole.
func TestShiftsPDF_AMalteseNameExtractsAsItself(t *testing.T) {
	grid := newGrid()
	grid.units[0].Venue = "Ħal Qormi"
	grid.grid.People[0].Name = "Ċensu Ġużeppi Ħabib Żammit"
	grid.grid.People[1].Name = "Ġorġ Ħili"
	b := shiftsBrowser(t, "owner", ownerScope(), grid, nil, nil)
	_, runs, _ := fetchSchedule(t, b, shiftsPDFShare)
	texts := pdftest.Texts(runs)
	for _, want := range []string{"Ċensu Żammit", "Ġorġ Ħili"} {
		if !slices.Contains(texts, want) {
			t.Errorf("%q does not extract; the runs are %q", want, texts)
		}
	}
	if !strings.HasPrefix(texts[0], "Ħal Qormi Weekly Employee Schedule") || strings.ContainsRune(joined(runs), '\uFFFD') {
		t.Errorf("the title or a character does not extract: %q", texts[0])
	}
	name := rowOf(t, runs, "Ċensu Żammit")[0]
	if name.Font != "SpaceGrotesk-Regular" {
		t.Errorf("a name prints in %s, want Space Grotesk", name.Font)
	}
}

// TestShiftsPDF_AUnitOutsideTheScopeIsAMissingUnit: a branch manager's export of a unit outside the scope and of a
// unit that does not exist get the same 404, byte for byte, and no grid is read.
func TestShiftsPDF_AUnitOutsideTheScopeIsAMissingUnit(t *testing.T) {
	grid := newGrid()
	b := shiftsBrowser(t, "manager", branchScope(gridVenue), grid, nil, nil)
	before := len(grid.unitView)
	outside := b.do(http.MethodGet, shiftsPDFURL(gridOther, gridWeekOf, shiftsPDFTotals), nil)
	missing := b.do(http.MethodGet, shiftsPDFURL(uuid.New(), gridWeekOf, shiftsPDFTotals), nil)
	if outside.Code != http.StatusNotFound || missing.Code != http.StatusNotFound {
		t.Fatalf("outside %d, missing %d, want 404 and 404", outside.Code, missing.Code)
	}
	if outside.Body.String() != missing.Body.String() || outside.Header().Get("Content-Type") != missing.Header().Get("Content-Type") {
		t.Error("a unit outside the scope and a unit that does not exist are told apart")
	}
	if len(grid.queries) != 0 {
		t.Error("a grid was read for a unit outside the scope")
	}
	if rec := b.do(http.MethodGet, shiftsPDFURL(gridVenue, gridWeekOf, shiftsPDFShare), nil); rec.Code != http.StatusOK {
		t.Errorf("the branch manager's own unit: %d, want 200", rec.Code)
	}
	if v := grid.queries[len(grid.queries)-1].View; v.All() || !v.Shows(gridVenue) || v.Shows(gridOther) {
		t.Errorf("the grid was read with %v, want the scope", v)
	}
	views := grid.unitView[before:]
	if len(views) != 3 {
		t.Fatalf("the units were read %d times for three exports, want once each", len(views))
	}
	for _, v := range views {
		if v.All() || !v.Shows(gridVenue) || v.Shows(gridOther) {
			t.Errorf("the units were read with %v, want the scope", v)
		}
	}
}

// TestShiftsPDF_TheRouteIsAScopedRead: the export is in the inventory as a scoped GET, and the page offers both
// variants of the week it shows.
func TestShiftsPDF_TheRouteIsAScopedRead(t *testing.T) {
	if got := panelRouteScopes[routeKey(http.MethodGet, shiftsPDFHref)]; got != scopeScoped {
		t.Errorf("the export is %v, want scoped", got)
	}
	b := shiftsBrowser(t, "manager", branchScope(gridVenue), newGrid(), nil, nil)
	body := b.do(http.MethodGet, gridURL(gridVenue, "2026-06-17"), nil).Body.String()
	for _, variant := range []string{shiftsPDFTotals, shiftsPDFShare} {
		href := strings.ReplaceAll(shiftsPDFURL(gridVenue, gridWeekOf, variant), "&", "&amp;")
		if !strings.Contains(body, `href="`+href+`"`) {
			t.Errorf("the page does not link the %s export", variant)
		}
	}
	if !strings.Contains(body, ">Export PDF</summary>") {
		t.Error("the page has no Export PDF menu")
	}
}

// TestShiftsPDF_ALongWeekRunsOverPages: rows that do not fit start a new page with the title and the header row again;
// every person is printed once, the Daily Total once, on the last page, and the pages are numbered.
func TestShiftsPDF_ALongWeekRunsOverPages(t *testing.T) {
	grid := newGrid()
	base := grid.grid.People[0]
	grid.grid.People = nil
	for i := range 60 {
		p := base
		p.ID, p.Name = uuid.New(), fmt.Sprintf("Person %02d", i)
		grid.grid.People = append(grid.grid.People, p)
	}
	b := shiftsBrowser(t, "owner", ownerScope(), grid, nil, nil)
	f, runs, _ := fetchSchedule(t, b, shiftsPDFTotals)
	pages := f.Pages()
	if pages < 2 {
		t.Fatalf("%d page(s) for 60 people", pages)
	}
	texts := pdftest.Texts(runs)
	count := func(s string) int {
		n := 0
		for _, x := range texts {
			if x == s {
				n++
			}
		}
		return n
	}
	if count("Employee") != pages || count("Daily Total") != 1 || count(fmt.Sprintf("Page %d of %d", pages, pages)) != 1 {
		t.Errorf("%d pages: %d header rows, %d Daily Total rows", pages, count("Employee"), count("Daily Total"))
	}
	for i := range 60 {
		if n := count(fmt.Sprintf("Person %02d", i)); n != 1 {
			t.Errorf("Person %02d printed %d times", i, n)
		}
	}
	if d := runs[slices.Index(texts, "Daily Total")]; d.Page != pages {
		t.Errorf("the Daily Total is on page %d of %d", d.Page, pages)
	}
}

// TestShiftsPDF_AnEmptyUnitSaysSo: a unit with nobody in the week prints the header and one sentence.
func TestShiftsPDF_AnEmptyUnitSaysSo(t *testing.T) {
	grid := newGrid()
	grid.grid = shifts.Grid{}
	b := shiftsBrowser(t, "owner", ownerScope(), grid, nil, nil)
	_, runs, _ := fetchSchedule(t, b, shiftsPDFTotals)
	if text := joined(runs); !strings.Contains(text, "No employees in this unit") || !strings.Contains(text, "0 h 0 m") {
		t.Errorf("the empty unit's file is %q", text)
	}
}

// TestShiftsPDF_ThePhoneKeepsTheExportMenu (PAGES §A.10, M17-17's hand-over): the phone's toolbar keeps Export PDF. The
// menu's classes are read off the page and compared with every selector the phone's media block hides in input.css:
// none of them may match the menu. Anti-vacuity: the block hides something, and it hides the Columns menu.
func TestShiftsPDF_ThePhoneKeepsTheExportMenu(t *testing.T) {
	b := shiftsBrowser(t, "owner", ownerScope(), newGrid(), nil, nil)
	body := b.do(http.MethodGet, gridURL(gridVenue, ""), nil).Body.String()
	classesOf := func(summary string) []string {
		m := regexp.MustCompile(`<details class="([^"]*)"[^>]*><summary class="chip-link">` + summary + `</summary>`).FindStringSubmatch(body)
		if m == nil {
			t.Fatalf("no %s menu on the page", summary)
		}
		return strings.Fields(m[1])
	}
	css := repoFile(t, "web", "static", "css", "input.css")
	start := strings.Index(css, "@media (max-width: 639px) {")
	if start < 0 {
		t.Fatal("input.css has no phone media block")
	}
	block := css[start:]
	if end := strings.Index(block, "\n  }\n"); end > 0 {
		block = block[:end]
	}
	var hidden []string
	for _, m := range regexp.MustCompile(`(?m)^\s*([^{}/]+?)\s*\{[^}]*display:\s*none`).FindAllStringSubmatch(block, -1) {
		for _, c := range regexp.MustCompile(`\.([a-z0-9-]+)`).FindAllStringSubmatch(m[1], -1) {
			hidden = append(hidden, c[1])
		}
	}
	if !slices.Contains(hidden, "shift-wide") {
		t.Fatalf("PREMISE: the phone block hides %v, not the wide-only tools", hidden)
	}
	if !slices.Contains(classesOf("Columns"), "shift-wide") {
		t.Fatal("PREMISE: the Columns menu is not one the phone hides")
	}
	for _, c := range classesOf("Export PDF") {
		if c != "shift-menu" && slices.Contains(hidden, c) {
			t.Errorf("the Export PDF menu carries %q, which the phone's toolbar hides", c)
		}
	}
}

// TestShiftsPDF_TheFacesAreParsedOnce: the panel parses the four typefaces when it is built and every export draws with
// those; an export handed no faces refuses to draw rather than parse its own.
func TestShiftsPDF_TheFacesAreParsedOnce(t *testing.T) {
	faces, err := loadScheduleFaces()
	if err != nil {
		t.Fatalf("the embedded typefaces do not parse: %v", err)
	}
	if faces.Words.Name() != "SpaceGrotesk-Regular" || faces.Bold.Name() != "SpaceGrotesk-Bold" ||
		faces.Mono.Name() != "IBMPlexMono" || faces.MonoBold.Name() != "IBMPlexMono-Bold" {
		t.Errorf("the faces are %s, %s, %s, %s", faces.Words.Name(), faces.Bold.Name(), faces.Mono.Name(), faces.MonoBold.Name())
	}
	if _, err := schedulePDF(fonts.Faces{}, gridWeek(), scheduleWithTotals); err == nil {
		t.Error("an export without loaded faces drew a file")
	}
}

// leaveWeek is gridWeek with Maria's seven days each one label of the closed set and an empty day: no slice, so every
// label is drawn (M17-23's priority).
func leaveWeek() shifts.Grid {
	g := gridWeek()
	for i, k := range shifts.LabelKinds() {
		g.People[0].Days[i] = shifts.GridDay{Date: g.People[0].Days[i].Date, Label: k}
	}
	g.People[0].Days[6] = shifts.GridDay{Date: g.People[0].Days[6].Date}
	return g
}

// TestShiftsPDF_TheShareCopyNamesNoLeave (Q94 (b), user decision 2026-12-21): the file handed to the team prints the
// four leave labels -- Annual, Unpaid, Sick, Maternity -- as the one word "Leave", in their cells; the two rest
// labels keep their words; the manager's file names every label. Read back through ToUnicode (pdftest), not off the
// drawing calls. Mutation (reasoned, no local runs): scheduleShare given shiftLabelWords again prints "Annual Leave"
// ... "Maternity Leave" in the share file -- the forbidden-word check and the cell check are red; shareLabelWords
// mapping a rest label to "Leave" turns the rest-word check red.
func TestShiftsPDF_TheShareCopyNamesNoLeave(t *testing.T) {
	grid := newGrid()
	grid.grid = leaveWeek()
	b := shiftsBrowser(t, "owner", ownerScope(), grid, nil, nil)
	cells := func(runs []pdftest.Run) []string {
		var out []string
		for _, r := range rowOf(t, runs, "Maria Borg")[1:] {
			out = append(out, r.Text)
		}
		return out
	}

	_, share, _ := fetchSchedule(t, b, shiftsPDFShare)
	text := joined(share)
	for _, banned := range []string{"Annual", "Unpaid", "Sick", "Maternity"} {
		if strings.Contains(text, banned) {
			t.Errorf("the share copy names %q:\n%s", banned, text)
		}
	}
	wantShare := []string{"Weekly Off", "Leave", "Leave", "Day Off", "Leave", "Leave", "Not planned"}
	if got := cells(share); !slices.Equal(got, wantShare) {
		t.Errorf("the share copy's cells are %q, want %q", got, wantShare)
	}

	_, manager, _ := fetchSchedule(t, b, shiftsPDFTotals)
	wantManager := []string{"Weekly Off", "Annual Leave", "Unpaid Leave", "Day Off", "Sick Leave", "Maternity Leave", "Not planned"}
	if got := cells(manager); len(got) < 7 || !slices.Equal(got[:7], wantManager) {
		t.Errorf("the manager's cells are %q, want %q and the total", got, wantManager)
	}
}

// TestShiftsPDF_TheShareTableCoversTheClosedSet: every label of the closed set has a share word (a new label would
// otherwise print nothing in the team's file), the leave classes are the one word and the rest labels the page's.
func TestShiftsPDF_TheShareTableCoversTheClosedSet(t *testing.T) {
	rests := 0
	for _, k := range shifts.LabelKinds() {
		// The rest class is leaverules' (the label kinds are its codes), not a list kept here.
		class, ok := leaverules.ClassOf(leaverules.Code(k))
		if !ok {
			t.Fatalf("PREMISE: the label %s is no leave code", k)
		}
		want := shiftShareLabel
		if class == leaverules.Rest {
			want = shiftLabelWords[k]
			rests++
		}
		if got := scheduleShare.labels[k]; got != want {
			t.Errorf("the share copy writes %s as %q, want %q", k, got, want)
		}
		if got := scheduleWithTotals.labels[k]; got != shiftLabelWords[k] {
			t.Errorf("the manager's copy writes %s as %q, want the page's %q", k, got, shiftLabelWords[k])
		}
	}
	if rests != 2 {
		t.Errorf("PREMISE: leaverules has %d rest labels, want Weekly Off and Day Off", rests)
	}
}

// TestShiftsPDF_TheShareCopyIsTheSameBytesWhateverTheLeave (Q94 (b)): one week's share file is byte for byte the same
// whichever of the four leave labels a day carries -- the one check that closes every side channel at once (the cell's
// text, the document title, the subset's glyphs and tag, /W, ToUnicode, the length). CONTROL: the manager's file does
// differ between Sick and Annual, so the day's label does reach the file the check compares.
func TestShiftsPDF_TheShareCopyIsTheSameBytesWhateverTheLeave(t *testing.T) {
	file := func(k shifts.LabelKind, variant string) []byte {
		grid := newGrid()
		grid.grid = gridWeek()
		grid.grid.People[0].Days[2] = shifts.GridDay{Date: grid.grid.People[0].Days[2].Date, Label: k}
		b := shiftsBrowser(t, "owner", ownerScope(), grid, nil, nil)
		rec := b.do(http.MethodGet, shiftsPDFURL(gridVenue, gridWeekOf, variant), nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET the %s export with %s: %d", variant, k, rec.Code)
		}
		return rec.Body.Bytes()
	}
	sick := file(shifts.LabelSick, shiftsPDFShare)
	for _, k := range []shifts.LabelKind{shifts.LabelAnnual, shifts.LabelUnpaid, shifts.LabelMaternity} {
		if !bytes.Equal(file(k, shiftsPDFShare), sick) {
			t.Errorf("the share file with %s differs from the one with sick leave", k)
		}
	}
	if bytes.Equal(file(shifts.LabelSick, shiftsPDFTotals), file(shifts.LabelAnnual, shiftsPDFTotals)) {
		t.Error("CONTROL: the manager's file is the same with sick and annual leave -- the label never reaches the file")
	}
}
