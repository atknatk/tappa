package handler

// connected_test.go -- M17-55 (U9, U9-b; docs/plan/m17-ik.md "## M17-55"): on a business connected to its system of
// record the Work Hours and Overtime pages, the card's Work hours section and the three files carry
// pages.ConnectedFiguresNote, in the card's places, and nothing else changes; a failed read of the mark is each
// surface's own failure. The unconnected business's bytes are connectedgolden_test.go's.

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/pdf/pdftest"
	"github.com/atknatk/tappa/internal/xlsx"
	"github.com/atknatk/tappa/web/templates/pages"
)

// fakeConnection is panelConnection: it answers connected (or err) and counts the reads.
type fakeConnection struct {
	mu        sync.Mutex
	connected bool
	err       error
	reads     int
}

func (f *fakeConnection) Connected(_ context.Context, _ uuid.UUID) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads++
	return f.connected, f.err
}

func (f *fakeConnection) read() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reads
}

// connectedNode is the sentence's node as the pages draw it.
const connectedNode = `<p class="max-w-3xl text-sm text-ink">` + pages.ConnectedFiguresNote + `</p>`

// TestConnectedNote_AConnectedBusinessAddsOnlyTheSentence (Kabul 1, 2): each page of a connected business draws the
// sentence once, in the card's place, and is the unconnected business's bytes once the node is taken out -- no
// figure, column or link moves. Places: Work Hours under the toolbar and before the board (and on the page with no
// unit chosen); Overtime after the month's navigation and before the board; the card's section under its heading.
func TestConnectedNote_AConnectedBusinessAddsOnlyTheSentence(t *testing.T) {
	for _, s := range connectedGoldenSurfaces() {
		if !s.html {
			continue
		}
		on := &fakeConnection{connected: true}
		plain, got := s.get(t), s.get(t, Connection(on))
		if got.Code != http.StatusOK || on.read() == 0 {
			t.Errorf("%s: %d after %d reads of the mark, want 200 after one", s.name, got.Code, on.read())
			continue
		}
		body := got.Body.String()
		if n := strings.Count(body, pages.ConnectedFiguresNote); n != 1 {
			t.Errorf("%s: the sentence is drawn %d times, want once", s.name, n)
			continue
		}
		if rest := strings.Replace(body, connectedNode, "", 1); rest != plain.Body.String() {
			t.Errorf("%s: with the sentence's node taken out the page is not the unconnected business's bytes", s.name)
		}
		at := strings.Index(body, connectedNode)
		before := func(marker string) bool { i := strings.Index(body, marker); return i >= 0 && at < i }
		after := func(marker string) bool { i := strings.Index(body, marker); return i >= 0 && i < at }
		var placed bool
		switch s.name {
		case "workhours-unit.html":
			placed = after(`id="work-hours-unit"`) && before(`id="work-hours-board"`)
		case "workhours-nounit.html":
			placed = after(`id="work-hours-unit"`) && before("Select a unit")
		case "overtime.html":
			placed = after("</nav>") && before(`id="overtime-board"`)
		case "card.html":
			placed = after(`id="card-work-hours"`) && before(`id="card-work-hours-from"`)
		}
		if !placed {
			t.Errorf("%s: the sentence is not in the card's place", s.name)
		}
	}
}

// TestConnectedNote_AMonthStepNeitherRepeatsNorLosesTheSentence (Kabul 1): the Overtime stepper fetches a month's page
// and puts only its board (and the month's label and two arrows) in place of this one's -- so the sentence, outside
// the board and after the navigation, is never swapped: every month's page draws it once, after the stepper's last
// swapped node and before the board. The mutant that moves it into the board is red here: the board's swap would carry
// it, and a month whose board does not draw it would lose it.
func TestConnectedNote_AMonthStepNeitherRepeatsNorLosesTheSentence(t *testing.T) {
	o := headOffice()
	o.more = []AdminAuthOption{Connection(&fakeConnection{connected: true})}
	w := newOvertimeWorld(t, o, otRows(), otFigures())
	for _, month := range []string{"2026-06", "2026-05", "2026-07"} {
		req := w.b.do(http.MethodGet, overtimeHref+"?month="+month, nil)
		body := req.Body.String()
		at, board, next := strings.Index(body, connectedNode), strings.Index(body, `id="overtime-board"`), strings.Index(body, `id="overtime-next"`)
		if req.Code != http.StatusOK || strings.Count(body, pages.ConnectedFiguresNote) != 1 || at < 0 || board < 0 || next < 0 ||
			at < next || at > board {
			t.Errorf("month %s: %d; the sentence is not once, between the stepper and the board (at %d, next %d, board %d)",
				month, req.Code, at, next, board)
		}
	}
}

// TestConnectedNote_AFailedReadIsTheSurfacesOwnFailure (Kabul 5, the card's choice 1): when the mark cannot be read,
// each surface answers its own failure and draws no sentence -- Work Hours' "Failed to load work hours" (503),
// Overtime's board failure (503), the card section's notice, and no file (503). CONTROL: the mark was read.
func TestConnectedNote_AFailedReadIsTheSurfacesOwnFailure(t *testing.T) {
	want := map[string]struct {
		code     int
		sentence string
	}{
		"workhours-unit.html":   {http.StatusServiceUnavailable, "Failed to load work hours"},
		"workhours-nounit.html": {http.StatusServiceUnavailable, "Failed to load work hours"},
		"overtime.html":         {http.StatusServiceUnavailable, "The overtime figures could not be read"},
		"card.html":             {http.StatusOK, "Failed to load the work hours"},
		"workhours-unit.xlsx":   {http.StatusServiceUnavailable, problemPanelUnavailable.Title},
		"person.xlsx":           {http.StatusServiceUnavailable, problemPanelUnavailable.Title},
		"person.pdf":            {http.StatusServiceUnavailable, problemPanelUnavailable.Title},
	}
	for _, s := range connectedGoldenSurfaces() {
		broken := &fakeConnection{err: errors.New("read failed")}
		got := s.get(t, Connection(broken))
		w, ok := want[s.name]
		if !ok {
			t.Fatalf("%s: no expected failure", s.name)
		}
		body := got.Body.String()
		if broken.read() == 0 {
			t.Errorf("CONTROL: %s: the mark was not read", s.name)
		}
		if got.Code != w.code || !strings.Contains(body, w.sentence) || strings.Contains(body, pages.ConnectedFiguresNote) {
			t.Errorf("%s: %d, want %d with %q and no sentence", s.name, got.Code, w.code, w.sentence)
		}
	}
}

// TestWorkHoursSheet_AConnectedBusinessLeadsWithTheSentence (U9-b, the card's choice 6): the unit file of a connected
// business has the sentence as its first row and the header as its second; the frozen pane moves down with it (two
// rows), so the header stays frozen, and the name column stays frozen. "" is the sheet as it was (one frozen row) --
// the mutant that does not move the pane is red: it would freeze the sentence and scroll the header away.
func TestWorkHoursSheet_AConnectedBusinessLeadsWithTheSentence(t *testing.T) {
	base := workHoursSheet(whExportFixture(), "Valletta")
	if !reflect.DeepEqual(unitSheetNoted(base, ""), base) || base.FreezeRows != 1 {
		t.Fatalf("CONTROL: the unconnected sheet is not as it was (frozen rows %d)", base.FreezeRows)
	}
	s := unitSheetNoted(base, pages.ConnectedFiguresNote)
	if len(s.Rows) != len(base.Rows)+1 || len(s.Rows[0]) != 1 || s.Rows[0][0].Text != pages.ConnectedFiguresNote ||
		s.Rows[0][0].Look != xlsx.Plain || s.Rows[1][0].Text != "Employee Name" {
		t.Fatalf("the first rows are %+v and %+v", s.Rows[0], s.Rows[1])
	}
	if !reflect.DeepEqual(s.Rows[1:], base.Rows) {
		t.Error("a row after the sentence is not the unconnected sheet's")
	}
	if s.FreezeRows != 2 || s.FreezeCols != base.FreezeCols {
		t.Errorf("frozen rows %d and columns %d, want 2 and %d: the header must stay frozen", s.FreezeRows, s.FreezeCols, base.FreezeCols)
	}
	doc, err := xlsx.Write(s)
	if err != nil {
		t.Fatal(err)
	}
	if sheet := whSheetXML(t, doc); !strings.Contains(sheet, `ySplit="2"`) || !strings.Contains(sheet, "Your connected system keeps") {
		t.Error("the written sheet does not freeze two rows or does not carry the sentence")
	}
}

// TestPersonSheet_AConnectedBusinessPutsTheSentenceUnderTheTitle (U9-b, the card's choice 6): the person file of a
// connected business carries the sentence in place of the empty row under the title -- the header is still the third
// row and the pane still freezes three, so the header stays frozen. "" is the sheet as it was.
func TestPersonSheet_AConnectedBusinessPutsTheSentenceUnderTheTitle(t *testing.T) {
	base := personSheet("Hana Home", whPersonDays())
	if !reflect.DeepEqual(personSheetNoted(base, ""), base) || base.Rows[1] != nil || base.FreezeRows != 3 {
		t.Fatalf("CONTROL: the unconnected sheet is not as it was (row 2 %v, frozen rows %d)", base.Rows[1], base.FreezeRows)
	}
	s := personSheetNoted(base, pages.ConnectedFiguresNote)
	if len(s.Rows) != len(base.Rows) || len(s.Rows[1]) != 1 || s.Rows[1][0].Text != pages.ConnectedFiguresNote ||
		s.Rows[0][0].Text != base.Rows[0][0].Text || s.Rows[2][0].Text != "#" || s.FreezeRows != 3 {
		t.Fatalf("rows %+v, %+v, %+v and %d frozen", s.Rows[0], s.Rows[1], s.Rows[2], s.FreezeRows)
	}
	if !reflect.DeepEqual(s.Rows[2:], base.Rows[2:]) || base.Rows[1] != nil {
		t.Error("the sheet's other rows changed, or the unconnected sheet was written to")
	}
}

// TestPersonPDF_AConnectedBusinessDrawsTheSentenceUnderTheTitle (U9-b): the person's PDF of a connected business draws
// the sentence as the line after the title, on every page; "" draws exactly the unconnected document.
func TestPersonPDF_AConnectedBusinessDrawsTheSentenceUnderTheTitle(t *testing.T) {
	faces, err := loadScheduleFaces()
	if err != nil {
		t.Fatal(err)
	}
	d := whPersonDays()
	plain, err := personPDF(faces, "Hana Home", d)
	if err != nil {
		t.Fatal(err)
	}
	same, err := personPDFNoted(faces, "Hana Home", d, "")
	if err != nil || string(same) != string(plain) {
		t.Fatalf("CONTROL: an empty sentence does not draw the unconnected document (%v)", err)
	}
	doc, err := personPDFNoted(faces, "Hana Home", d, pages.ConnectedFiguresNote)
	if err != nil {
		t.Fatal(err)
	}
	f, err := pdftest.Parse(doc)
	if err != nil {
		t.Fatalf("the PDF is not well formed: %v", err)
	}
	runs, err := f.Runs()
	if err != nil {
		t.Fatal(err)
	}
	texts := pdftest.Texts(runs)
	if len(texts) < 2 || texts[0] != personTitle("Hana Home", d.Range) || texts[1] != pages.ConnectedFiguresNote {
		t.Errorf("the first two lines extract as %q", texts[:min(2, len(texts))])
	}
}

// TestPersonPDF_EveryPageOfAConnectedBusinessCarriesTheSentence (U9-b, the lens's LOW on 0ec1b661): a range long
// enough to span pages (TestPersonPDF_EmptyAndLongRanges's 62 days of two pairs) draws the sentence as the line after
// the title on EVERY page, not on the first alone. CONTROLS: the document has at least two pages; the same range with
// no sentence is personPDF's document; and the unconnected person PDF still answers its digest golden.
func TestPersonPDF_EveryPageOfAConnectedBusinessCarriesTheSentence(t *testing.T) {
	faces, err := loadScheduleFaces()
	if err != nil {
		t.Fatal(err)
	}
	long := workhours.PersonDays{Range: workweek.Range{From: whExportDay(1), Through: whExportDay(1).AddDays(61)}, Zone: time.UTC}
	for i := range 62 {
		d := whExportDay(1).AddDays(i)
		at := func(hh int) time.Time { return time.Date(d.Year, d.Month, d.Day, hh, 0, 0, 0, time.UTC) }
		long.Days = append(long.Days, workhours.PersonDay{Date: d, Start: at(5), Minutes: 480, Areas: []string{"Alpha", "Bravo"},
			Pairs: []workhours.PersonPair{{In: at(8), Out: at(12), Minutes: 240}, {In: at(13), Out: at(17), Minutes: 240}}})
		long.Total += 480
	}
	plain, err := personPDF(faces, "Hana Home", long)
	if err != nil {
		t.Fatal(err)
	}
	if same, err := personPDFNoted(faces, "Hana Home", long, ""); err != nil || string(same) != string(plain) {
		t.Fatalf("CONTROL: an empty sentence does not draw personPDF's document (%v)", err)
	}
	doc, err := personPDFNoted(faces, "Hana Home", long, pages.ConnectedFiguresNote)
	if err != nil {
		t.Fatal(err)
	}
	f, err := pdftest.Parse(doc)
	if err != nil {
		t.Fatalf("the PDF is not well formed: %v", err)
	}
	if f.Pages() < 2 {
		t.Fatalf("CONTROL: the range drew %d page(s), want at least two", f.Pages())
	}
	runs, err := f.Runs()
	if err != nil {
		t.Fatal(err)
	}
	byPage := map[int][]string{}
	for _, r := range runs {
		byPage[r.Page] = append(byPage[r.Page], r.Text)
	}
	title := personTitle("Hana Home", long.Range)
	for p := 1; p <= f.Pages(); p++ {
		texts := byPage[p]
		if len(texts) < 2 || texts[0] != title || texts[1] != pages.ConnectedFiguresNote {
			t.Errorf("page %d of %d: the first lines extract as %q, want the title and the sentence", p, f.Pages(), texts[:min(2, len(texts))])
		}
	}

	// The unconnected person PDF is still its digest golden (connectedgolden_test.go's surface, the reader wired and
	// answering "not connected").
	golden, err := os.ReadFile(filepath.Join("testdata", "m1755", "person.pdf.sha256"))
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range connectedGoldenSurfaces() {
		if s.name != "person.pdf" {
			continue
		}
		got := s.get(t, Connection(&fakeConnection{}))
		if got.Code != http.StatusOK || string(connectedDigest(got.Body.Bytes())) != string(golden) {
			t.Errorf("CONTROL: the unconnected person PDF (%d) is not its digest golden", got.Code)
		}
		return
	}
	t.Fatal("CONTROL: connectedGoldenSurfaces has no person.pdf")
}
