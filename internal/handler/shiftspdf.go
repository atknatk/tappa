package handler

// shiftspdf.go -- THE WEEKLY SCHEDULE AS A PDF (M17-18; docs/plan/m17-ik.md M17-18, PAGES §A.9): one unit's week,
// drawn on the server by internal/pdf in two variants -- with totals (the manager's: a Total Hours column and a Daily
// Total row) and without (to share with the staff: the schedule alone, wider day columns).
//
// THE ROWS ARE THE GRID'S (the card): the same reader as the Shifts page (shifts.Grid), the same rows in the same
// order, the same cell priority (the unit's slices › the person's label › "Not planned", M17-23 choice 5) and the same
// totals -- a person's Total Hours is the grid's Planned (shiftplan.Summarize), a day's total the grid's day row, the
// grand total the footer's Planned (shiftplan.FooterOf), printed by shiftplan.FormatPDF ("40 h 0 m", the print form of
// FormatScreen's number). No second reader is written.
//
// WHAT IS NOT PRINTED: no pay and no contract figure (Ç6) -- the grid is read without the split, so Fixed and Overtime
// are never computed -- and of a person only the name (no code, no position, no visitor's home unit). A label is
// printed only where the grid draws one: the reader returns only the leave records in the reader's view (M17-20's
// record view, M17-23's fix 713808da), so a record out of view is not on the page at all.
//
// THE SCOPE is the page's (shifts.go): the unit must be one of the scope's units and the matrix must allow
// ActShiftRead on its venue; a unit outside the scope and a unit that is not there get the same 404, byte for byte.
// The route is in the inventory (scope.go) as a scoped read.
//
// The file is built in memory and sent with its length (a cut download is a broken one, not a short one), no-store and
// nosniff, as the hours export is (reportscsv.go). Unlike that export it writes no audit row: it is a schedule, not
// payroll, and the card asks for none.

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/shiftplan"
	"github.com/atknatk/tappa/internal/domain/shifts"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/httpx"
	"github.com/atknatk/tappa/internal/pdf"
	"github.com/atknatk/tappa/internal/pdf/fonts"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/web/templates/pages"
)

// shiftsPDFHref is the export's route.
var shiftsPDFHref = shiftsHref + "/pdf"

// The two variants (?variant=).
const (
	shiftsPDFTotals = "totals"
	shiftsPDFShare  = "share"
)

// scheduleVariant is what a variant prints: the totals, and the words for the day labels.
type scheduleVariant struct {
	totals bool
	labels map[shifts.LabelKind]string
}

// shiftShareLabel is the share copy's one word for every leave label (Q94 (b), user decision 2026-12-21).
const shiftShareLabel = "Leave"

// shareLabelWords are the share copy's label words. The file is handed to the team, and a leave's type is close to
// health data (GDPR Art. 9; ADR 0052's visibility table): the four leave labels -- the paid and unpaid classes, Annual,
// Unpaid, Sick, Maternity -- print the one word "Leave". The two rest labels keep their words: Weekly Off and Day Off
// are the plan's rest days (the rest class, M17-20; the only labels a template keeps, 00144), not leave of the
// person's -- "weekly off is not health data" (ADR 0052, M17-17 note) -- and the team's copy of a rota must say which
// day is a person's rest day. The manager's variant keeps every word.
var shareLabelWords = map[shifts.LabelKind]string{
	shifts.LabelWeeklyOff: shiftLabelWords[shifts.LabelWeeklyOff],
	shifts.LabelDayOff:    shiftLabelWords[shifts.LabelDayOff],
	shifts.LabelAnnual:    shiftShareLabel,
	shifts.LabelUnpaid:    shiftShareLabel,
	shifts.LabelSick:      shiftShareLabel,
	shifts.LabelMaternity: shiftShareLabel,
}

var (
	scheduleWithTotals = scheduleVariant{totals: true, labels: shiftLabelWords}
	scheduleShare      = scheduleVariant{labels: shareLabelWords}
)

var problemShiftPDFVariant = pages.ProblemView{
	Title:   "That export could not be read",
	Message: "The export is either with totals or without totals. Nothing was changed.",
	Hint:    "Use Export PDF on the Shifts page.",
}

// shiftsPDFURL is the export's address for a unit's week and a variant.
func shiftsPDFURL(unit uuid.UUID, week workweek.Week, variant string) string {
	return shiftsPDFHref + "?unit=" + unit.String() + "&week=" + week.Monday().String() + "&variant=" + variant
}

// shiftsPDFFilename is schedule_<monday>.pdf, or schedule_<monday>_share.pdf without totals (PAGES §A.9). The Monday
// is the server's own date (workweek.Date's ISO form), never request text: the name is safe inside the header's quotes.
func shiftsPDFFilename(week workweek.Week, v scheduleVariant) string {
	if v.totals {
		return "schedule_" + week.Monday().String() + ".pdf"
	}
	return "schedule_" + week.Monday().String() + "_share.pdf"
}

// shiftsPDF answers the export.
func (a *AdminAuth) shiftsPDF(w http.ResponseWriter, r *http.Request) {
	id := httpx.AdminOf(r)
	if a.shiftGrid == nil {
		a.renderProblem(w, r, http.StatusNotFound, problemShiftUnit)
		return
	}
	scope, err := shiftsScope(id)
	if err != nil {
		a.log.Error("panel: could not decide the shift plan's scope", "err", err)
		a.renderProblem(w, r, http.StatusServiceUnavailable, problemPanelUnavailable)
		return
	}
	q := r.URL.Query()
	var variant scheduleVariant
	switch q.Get("variant") {
	case "", shiftsPDFTotals:
		variant = scheduleWithTotals
	case shiftsPDFShare:
		variant = scheduleShare
	default:
		a.renderProblem(w, r, http.StatusBadRequest, problemShiftPDFVariant)
		return
	}
	var asked workweek.Date
	if raw := q.Get("week"); raw != "" {
		var ok bool
		if asked, ok = shiftsDate(raw); !ok {
			a.renderProblem(w, r, http.StatusBadRequest, problemShiftWeek)
			return
		}
	}
	units, err := a.shiftGrid.Units(r.Context(), id.TenantID(), scope)
	if err != nil {
		a.log.Error("panel: could not read the shift plan's units", "err", err)
		a.renderProblem(w, r, http.StatusServiceUnavailable, problemPanelUnavailable)
		return
	}
	unit, found := shiftsUnitOf(units, q.Get("unit"))
	if !found || !permission.Decide(reviewActor(id.Admin), permission.ActShiftRead,
		permission.Target{Locations: []uuid.UUID{unit.LocationID}}).Allow {
		a.renderProblem(w, r, http.StatusNotFound, problemShiftUnit)
		return
	}
	if asked.Zero() {
		today, _, err := a.shiftGrid.Today(r.Context(), id.TenantID())
		if err != nil {
			a.log.Error("panel: could not read the business's day for the schedule export", "err", err)
			a.renderProblem(w, r, http.StatusServiceUnavailable, problemPanelUnavailable)
			return
		}
		asked = today
	}
	week := workweek.WeekOf(asked)
	// The view is the page's (shiftsScope: the units the member may open; it decides which visitors are limited and
	// which leave records the labels come from). CardView is left empty: it only decides whether a row links the card,
	// and the file has no links -- an empty view shows nothing, so no row is marked as one whose card opens. No split:
	// the export prints no contract figure, so none is read (Split reads every unit's rows of the drawn people and
	// their contracts).
	g, err := a.shiftGrid.Grid(r.Context(), shifts.GridQuery{
		TenantID: id.TenantID(), Unit: unit.Unit, Week: week, View: scope,
	}, unit)
	if err != nil {
		a.log.Error("panel: could not read the shift plan for the schedule export", "err", err)
		a.renderProblem(w, r, http.StatusServiceUnavailable, problemPanelUnavailable)
		return
	}
	doc, err := schedulePDF(a.pdfFaces, g, variant)
	if err != nil {
		a.log.Error("panel: could not draw the schedule export", "err", err)
		a.renderProblem(w, r, http.StatusServiceUnavailable, problemPanelUnavailable)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/pdf")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Disposition", `attachment; filename="`+shiftsPDFFilename(week, variant)+`"`)
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Length", strconv.Itoa(len(doc)))
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(doc); err != nil {
		a.log.Error("panel: writing the schedule export failed", "err", err)
	}
}

// pdfNameMax is the longest name printed as it is (PAGES §A.9): a longer one prints as its first and last word.
const pdfNameMax = 19

// shortNames is each row's printed name (PAGES §A.9, the card): a name of more than 19 characters prints as its first
// and last word -- a person has one full_name, so "first given name + first surname" is the first and the last word,
// and a second surname is the one kept (the card's named cost). A shortened name that equals another printed name
// reverts to the full name, and so does the other when it was shortened: two people are never printed as one.
func shortNames(names []string) []string {
	out := make([]string, len(names))
	shortened := make([]bool, len(names))
	for i, n := range names {
		out[i] = n
		if utf8.RuneCountInString(n) <= pdfNameMax {
			continue
		}
		if w := strings.Fields(n); len(w) >= 2 {
			out[i], shortened[i] = w[0]+" "+w[len(w)-1], true
		}
	}
	count := map[string]int{}
	for _, n := range out {
		count[n]++
	}
	for i := range out {
		if shortened[i] && count[out[i]] > 1 {
			for j := range out {
				if j != i && shortened[j] && out[j] == out[i] {
					out[j] = names[j]
				}
			}
			out[i] = names[i]
		}
	}
	return out
}

// The schedule's colours: the palette's ink and line; the header and the Daily Total row on porcelain. A label is
// ink at 70 % and "Not planned" ink at 50 % on white (the skill: a token's opacity, never a new hex) -- one neutral
// colour for every label in print (PAGES §A.9).
var (
	pdfInk       = pdf.Color{R: 0x15, G: 0x22, B: 0x19}
	pdfLineTone  = pdf.Color{R: 0xC9, G: 0xD2, B: 0xC8}
	pdfPorcelain = pdf.Color{R: 0xED, G: 0xF0, B: 0xEA}
	pdfLabelTone = pdf.Color{R: 0x5B, G: 0x64, B: 0x5E}
	pdfNoneTone  = pdf.Color{R: 0x8A, G: 0x91, B: 0x8C}
)

// The schedule's measures: A4 landscape, 10 mm margins, the table at 8 pt (PAGES §A.9).
const (
	pdfMargin    pdf.Length = 28346
	pdfTitleSize pdf.Length = 12000
	pdfTableSize pdf.Length = 8000
	pdfLineStep  pdf.Length = 10000
	pdfPadX      pdf.Length = 4000
	pdfPadY      pdf.Length = 3000
	pdfBaseline  pdf.Length = 7500
	pdfRule      pdf.Length = 500
	pdfTotalW    pdf.Length = 64000
	pdfNameMinW  pdf.Length = 90000
	pdfNameMaxW  pdf.Length = 170000
)

// pdfText is one line of a cell.
type pdfText struct {
	text  string
	style pdf.TextStyle
}

// pdfRow is one table row: a cell per column, each a list of lines, and the row's fill.
type pdfRow struct {
	cells  [][]pdfText
	fill   bool
	height pdf.Length
}

// scheduleStyles are the schedule's text styles over one document's fonts.
type scheduleStyles struct {
	name, head, title, time, total, label, none pdf.TextStyle
}

// scheduleFaces are the four embedded typefaces, parsed once (NewAdminAuth) and read-only afterwards: a pdf.Face is
// safe for concurrent use, each export registers them in its own document.
type scheduleFaces struct {
	words, bold, mono, monoBold *pdf.Face
}

// loadScheduleFaces parses the embedded fonts (internal/pdf/fonts).
func loadScheduleFaces() (scheduleFaces, error) {
	var faces [4]*pdf.Face
	for i, b := range [][]byte{fonts.SpaceGroteskRegular(), fonts.SpaceGroteskBold(), fonts.PlexMonoRegular(), fonts.PlexMonoBold()} {
		f, err := pdf.ParseFace(b)
		if err != nil {
			return scheduleFaces{}, fmt.Errorf("schedule pdf: %w", err)
		}
		faces[i] = f
	}
	return scheduleFaces{words: faces[0], bold: faces[1], mono: faces[2], monoBold: faces[3]}, nil
}

// scheduleFonts registers the faces in one document and names its styles.
func scheduleFonts(d *pdf.Document, f scheduleFaces) (scheduleStyles, error) {
	if f.words == nil || f.bold == nil || f.mono == nil || f.monoBold == nil {
		return scheduleStyles{}, errors.New("schedule pdf: the typefaces were not loaded")
	}
	words, bold, mono, monoBold := d.AddFont(f.words), d.AddFont(f.bold), d.AddFont(f.mono), d.AddFont(f.monoBold)
	at := func(f *pdf.Font, size pdf.Length, c pdf.Color, oblique bool) pdf.TextStyle {
		return pdf.TextStyle{Font: f, Size: size, Color: c, Oblique: oblique}
	}
	return scheduleStyles{
		name:  at(words, pdfTableSize, pdfInk, false),
		head:  at(bold, pdfTableSize, pdfInk, false),
		title: at(bold, pdfTitleSize, pdfInk, false),
		time:  at(mono, pdfTableSize, pdfInk, false),
		total: at(monoBold, pdfTableSize, pdfInk, false),
		label: at(words, pdfTableSize, pdfLabelTone, true),
		none:  at(words, pdfTableSize, pdfNoneTone, true),
	}, nil
}

// scheduleTitle is "{Unit} Weekly Employee Schedule (2026/06/15 - 2026/06/21)".
func scheduleTitle(g shifts.Grid) string {
	slash := func(d workweek.Date) string { return fmt.Sprintf("%04d/%02d/%02d", d.Year, int(d.Month), d.Day) }
	return g.Unit.Name() + " Weekly Employee Schedule (" + slash(g.Week.Monday()) + " - " + slash(g.Week.Sunday()) + ")"
}

// scheduleDayHead is "Monday (15/06)".
func scheduleDayHead(d workweek.Date) string {
	return fmt.Sprintf("%s (%02d/%02d)", d.Weekday(), d.Day, int(d.Month))
}

// scheduleDay is one day cell, in the grid's priority: the unit's slices, one per line; else the person's label;
// else "Not planned" (M17-16's word, not the source's "Day Off").
func scheduleDay(d shifts.GridDay, st scheduleStyles, labels map[shifts.LabelKind]string) []pdfText {
	if len(d.Shifts) > 0 {
		out := make([]pdfText, 0, len(d.Shifts))
		for _, s := range d.Shifts {
			out = append(out, pdfText{s.Start.String() + " - " + s.End.String(), st.time})
		}
		return out
	}
	if word, ok := labels[d.Label]; ok {
		return []pdfText{{word, st.label}}
	}
	return []pdfText{{"Not planned", st.none}}
}

// schedulePDF draws the grid's week as the export.
func schedulePDF(faces scheduleFaces, g shifts.Grid, v scheduleVariant) ([]byte, error) {
	totals := v.totals
	d := pdf.New()
	st, err := scheduleFonts(d, faces)
	if err != nil {
		return nil, err
	}
	title := scheduleTitle(g)
	d.SetTitle(title)
	page := pdf.A4Landscape
	usable := page.W - 2*pdfMargin

	names := make([]string, len(g.People))
	for i, p := range g.People {
		names[i] = p.Name
	}
	names = shortNames(names)

	// The columns: the name column as wide as the widest name (within bounds), the days share the rest.
	nameW := max(st.head.Font.Width("Employee", pdfTableSize), st.head.Font.Width("Daily Total", pdfTableSize))
	for _, n := range names {
		nameW = max(nameW, st.name.Font.Width(n, pdfTableSize))
	}
	// Bounded by hand: the handler package's tests declare a min(int, int) that shadows the builtin.
	nameW += 2 * pdfPadX
	if nameW < pdfNameMinW {
		nameW = pdfNameMinW
	}
	if nameW > pdfNameMaxW {
		nameW = pdfNameMaxW
	}
	totalW := pdf.Length(0)
	if totals {
		totalW = pdfTotalW
	}
	dayW := (usable - nameW - totalW) / 7
	widths := []pdf.Length{nameW}
	for range 7 {
		widths = append(widths, dayW)
	}
	if totals {
		widths = append(widths, totalW)
	}

	head := pdfRow{fill: true, cells: [][]pdfText{{{"Employee", st.head}}}}
	for _, day := range g.Week.Days() {
		head.cells = append(head.cells, []pdfText{{scheduleDayHead(day), st.head}})
	}
	if totals {
		head.cells = append(head.cells, []pdfText{{"Total Hours", st.head}})
	}
	var body []pdfRow
	for i, p := range g.People {
		row := pdfRow{cells: [][]pdfText{{{names[i], st.name}}}}
		for _, day := range p.Days {
			row.cells = append(row.cells, scheduleDay(day, st, v.labels))
		}
		if totals {
			row.cells = append(row.cells, []pdfText{{shiftplan.FormatPDF(p.Planned), st.total}})
		}
		body = append(body, row)
	}
	if len(g.People) == 0 {
		body = append(body, pdfRow{cells: [][]pdfText{{{"No employees in this unit", st.none}}}})
	}
	if totals {
		row := pdfRow{fill: true, cells: [][]pdfText{{{"Daily Total", st.head}}}}
		for _, m := range g.DayMinutes {
			row.cells = append(row.cells, []pdfText{{shiftplan.FormatPDF(m), st.total}})
		}
		row.cells = append(row.cells, []pdfText{{shiftplan.FormatPDF(g.Footer.PlannedMinutes), st.total}})
		body = append(body, row)
	}
	head = fitRow(head, widths)
	for i := range body {
		body[i] = fitRow(body[i], widths)
	}

	// The pages: the title and the header row on each; a row that does not fit starts the next page.
	titleLines := wrapText(title, st.title, usable)
	tableTop := pdfMargin + pdf.Length(len(titleLines))*(pdfTitleSize+2000) + pdf.Pt(10)
	bottom := page.H - pdfMargin - pdf.Pt(12)
	var chunks [][]pdfRow
	var cur []pdfRow
	y := tableTop + head.height
	for _, row := range body {
		if len(cur) > 0 && y+row.height > bottom {
			chunks = append(chunks, cur)
			cur, y = nil, tableTop+head.height
		}
		cur = append(cur, row)
		y += row.height
	}
	chunks = append(chunks, cur)

	x0 := (page.W - sumLengths(widths)) / 2
	for n, rows := range chunks {
		p := d.AddPage(page)
		for i, line := range titleLines {
			w := st.title.Font.Width(line, pdfTitleSize)
			p.Text((page.W-w)/2, page.H-pdfMargin-pdfTitleSize-pdf.Length(i)*(pdfTitleSize+2000), line, st.title)
		}
		top := tableTop
		drawRow(p, x0, top, head, widths)
		top += head.height
		for _, row := range rows {
			drawRow(p, x0, top, row, widths)
			top += row.height
		}
		// The rules: the table's frame and its column lines, in the palette's line colour.
		right := x0 + sumLengths(widths)
		p.Line(x0, page.H-tableTop, right, page.H-tableTop, pdfRule, pdfLineTone)
		x := x0
		for _, w := range append([]pdf.Length{0}, widths...) {
			x += w
			p.Line(x, page.H-tableTop, x, page.H-top, pdfRule, pdfLineTone)
		}
		if len(chunks) > 1 {
			label := fmt.Sprintf("Page %d of %d", n+1, len(chunks))
			p.Text(right-st.name.Font.Width(label, pdfTableSize), pdfMargin, label, st.name)
		}
	}
	return d.Bytes()
}

// fitRow wraps every cell's lines to its column and sets the row's height from its tallest cell.
func fitRow(row pdfRow, widths []pdf.Length) pdfRow {
	lines := 1
	for i, cell := range row.cells {
		var fitted []pdfText
		for _, t := range cell {
			for _, l := range wrapText(t.text, t.style, widths[i]-2*pdfPadX) {
				fitted = append(fitted, pdfText{l, t.style})
			}
		}
		row.cells[i] = fitted
		lines = max(lines, len(fitted))
	}
	row.height = 2*pdfPadY + pdf.Length(lines)*pdfLineStep
	return row
}

// drawRow draws a row whose top is top (measured from the page's top edge), its fill and its lower rule.
func drawRow(p *pdf.Page, x0, top pdf.Length, row pdfRow, widths []pdf.Length) {
	h := p.Size().H
	if row.fill {
		p.Rect(x0, h-top-row.height, sumLengths(widths), row.height, pdfPorcelain)
	}
	x := x0
	for i, cell := range row.cells {
		for k, t := range cell {
			p.Text(x+pdfPadX, h-(top+pdfPadY+pdf.Length(k)*pdfLineStep+pdfBaseline), t.text, t.style)
		}
		x += widths[i]
	}
	p.Line(x0, h-top-row.height, x0+sumLengths(widths), h-top-row.height, pdfRule, pdfLineTone)
}

// wrapText breaks s into lines no wider than w, at spaces; a word wider than w alone is broken between characters.
func wrapText(s string, st pdf.TextStyle, w pdf.Length) []string {
	fits := func(t string) bool { return st.Font.Width(t, st.Size) <= w }
	var out []string
	line := ""
	for _, word := range strings.Fields(s) {
		if line != "" && fits(line+" "+word) {
			line += " " + word
			continue
		}
		if line != "" {
			out = append(out, line)
			line = ""
		}
		for !fits(word) {
			cut := 0
			for i := range word {
				if i > 0 && !fits(word[:i]) {
					break
				}
				cut = i
			}
			if cut == 0 {
				_, cut = utf8.DecodeRuneInString(word)
			}
			out = append(out, word[:cut])
			word = word[cut:]
		}
		line = word
	}
	if line != "" {
		out = append(out, line)
	}
	return out
}

func sumLengths(ls []pdf.Length) pdf.Length {
	var s pdf.Length
	for _, l := range ls {
		s += l
	}
	return s
}
