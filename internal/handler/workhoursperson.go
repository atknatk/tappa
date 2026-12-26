package handler

// workhoursperson.go -- THE PERSON CARD'S WORK HOURS (M17-36 choices 9-12; HR-REF §1.3.2/7): the card's Work hours
// section, and the person's range as a spreadsheet and as a PDF. The card's own read gates every one of them: a person
// out of the request's view answers the card's one 404 (problemCardUnknown), before any work day is read. The switch
// off (FD-1) draws no section and the two files are 404.
//
// Q99 (b): a branch reader's day at a venue out of the view carries its minutes and the venue's name, never the pair's
// times -- on the card and in both files (the domain masks them; this file never had them).
//
// The *View* column opens the day modal's `person` mode (workhoursday.go's workDayPersonGate: the card's own gate) on a
// day the reader's view lists a record of; the annual history's rejection reason (Q95 (a)) is leavescreens.go's
// cardRejectedReasons.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/shiftplan"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/httpx"
	"github.com/atknatk/tappa/internal/pdf"
	"github.com/atknatk/tappa/internal/pdf/fonts"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/xlsx"
	"github.com/atknatk/tappa/web/templates/pages"
)

// The person's two files, under the card's own URL.
var (
	employeeCardWorkHoursXLSXHref = employeeCardHref + "/work-hours.xlsx"
	employeeCardWorkHoursPDFHref  = employeeCardHref + "/work-hours.pdf"
)

// panelWorkHoursPerson is the slice of the grid reader the card reads.
type panelWorkHoursPerson interface {
	Person(ctx context.Context, q workhours.PersonQuery) (workhours.PersonDays, error)
}

// personWorkHoursOn reports whether the card draws its Work hours (the switch on and the reader wired).
func (a *AdminAuth) personWorkHoursOn(tenantID uuid.UUID) bool {
	return a.workHours.person != nil && a.workHoursOn(tenantID)
}

// personRange is the card's range: from and to, both or neither; neither is the last 30 days to the business's today.
// ok false: dates were asked and they are not a range the card reads.
func personRange(q url.Values, today workweek.Date) (workweek.Range, bool) {
	def := workweek.Range{From: today.AddDays(1 - workhours.PersonDefaultDays), Through: today}
	rawFrom, rawTo := q.Get("from"), q.Get("to")
	if rawFrom == "" && rawTo == "" {
		return def, true
	}
	from, okFrom := shiftsDate(rawFrom)
	to, okTo := shiftsDate(rawTo)
	rng := workweek.Range{From: from, Through: to}
	if !okFrom || !okTo || workhours.CheckRange(rng) != nil {
		return def, false
	}
	return rng, true
}

// personFileURL is one of the person's files for a range.
func personFileURL(base string, employeeID uuid.UUID, r workweek.Range) string {
	return base + "?id=" + employeeID.String() + "&from=" + r.From.String() + "&to=" + r.Through.String()
}

// cardWorkHours is the card's section, after the card's own read (a person of the view); nil when it is not drawn.
// False is the page's 500: a card or a read without the business's zone (the day modal's rule -- never UTC).
func (a *AdminAuth) cardWorkHours(r *http.Request, c tenant.Card, view permission.View) (*pages.CardWorkHoursView, bool) {
	id := httpx.AdminOf(r)
	if !a.personWorkHoursOn(id.TenantID()) {
		return nil, true
	}
	if c.Zone == nil {
		// Times are the business's zone only (35's rule, Kabul 12): a card without it is drawn in no zone, never UTC.
		a.log.Error("panel: the person card came without the business's zone")
		return nil, false
	}
	rng, ok := personRange(r.URL.Query(), workweek.DateIn(time.Now(), c.Zone))
	v := &pages.CardWorkHoursView{Action: employeeCardHref, EmployeeID: c.ID.String(), From: rng.From.String(), To: rng.Through.String(),
		RangeInvalid: !ok}
	// M17-55 (U9-b): the connection mark; a failed read is the section's own failure, never a guess.
	connected, read := a.businessConnected(r, id.TenantID())
	if !read {
		v.Failed = true
		return v, true
	}
	v.Connected = connected
	days, err := a.workHours.person.Person(r.Context(), workhours.PersonQuery{TenantID: id.TenantID(), EmployeeID: c.ID, Range: rng, View: view})
	switch {
	case err == nil:
	case a.workHours.tooMany != nil && errors.Is(err, a.workHours.tooMany):
		a.log.Warn("panel: the card's work hours passed the read cap", "days", rng.Days())
		v.TooMany = true
		return v, true
	default:
		a.log.Error("panel: could not read the card's work hours", "err", err, "employee_id", c.ID)
		v.Failed = true
		return v, true
	}
	if days.Zone == nil {
		a.log.Error("panel: the card's work days came without the business's zone")
		return nil, false
	}
	var viewOf func(workweek.Date) string
	if a.workDayOn(id.TenantID()) {
		viewOf = func(d workweek.Date) string { return workDayPersonURL(c.ID, d) }
	}
	fillCardWorkHours(v, days, standardDayMinutes(c), viewOf)
	v.ExcelHref = personFileURL(employeeCardWorkHoursXLSXHref, c.ID, rng)
	v.PDFHref = personFileURL(employeeCardWorkHoursPDFHref, c.ID, rng)
	return v, true
}

// standardDayMinutes is the person's standard day in minutes (choice 10: the progress's denominator); 0 when none or
// unreadable -- no progress is drawn.
func standardDayMinutes(c tenant.Card) int64 {
	h, err := workweek.ParseCentiHours(c.Employment.StandardHoursPerDay)
	if err != nil {
		return 0
	}
	return h.Minutes()
}

// fillCardWorkHours words the days (pure).
// viewOf is the View link of a day (nil: none is drawn).
func fillCardWorkHours(v *pages.CardWorkHoursView, d workhours.PersonDays, standard int64, viewOf func(workweek.Date) string) {
	for i, day := range d.Days {
		row := personDayLine(d, day)
		out := pages.CardWorkDayRow{No: strconv.Itoa(i + 1), Day: row.day, Start: row.start, Pairs: row.pairs, Hours: row.hours,
			Areas: row.areas, Locked: day.Locked, AfterLock: day.AfterLock}
		if day.Viewable && viewOf != nil {
			out.ViewHref = viewOf(day.Date)
		}
		if day.Review > 0 {
			out.Review = strconv.Itoa(day.Review) + " to review"
		}
		if day.Pending > 0 {
			out.Pending = strconv.Itoa(day.Pending) + " pending"
		}
		if standard > 0 {
			out.ShowProgress = true
			// Held to 100 by hand: the handler package's tests declare a min(int, int) that shadows the builtin.
			pct := day.Minutes * 100 / standard
			if pct > 100 {
				pct = 100
			}
			out.Progress = int(pct)
		}
		v.Rows = append(v.Rows, out)
	}
	v.Total = shiftplan.FormatScreen(d.Total)
	v.Unbucketed = personUnbucketed(d)
}

// personLine is one day's words, shared by the card and the two files.
type personLine struct {
	day, start, hours, areas string
	pairs                    []string
}

func personDayLine(d workhours.PersonDays, day workhours.PersonDay) personLine {
	zone := d.Zone // never nil: the callers refuse a range without it
	out := personLine{
		day:   time.Date(day.Date.Year, day.Date.Month, day.Date.Day, 0, 0, 0, 0, time.UTC).Format("Mon 02 Jan"),
		hours: shiftplan.FormatScreen(day.Minutes),
		areas: strings.Join(day.Areas, ", "),
	}
	if !day.Start.IsZero() {
		out.start = "Start " + day.Start.In(zone).Format("15:04")
	}
	for _, p := range day.Pairs {
		switch {
		case p.Masked:
			// The out-of-view venue's minutes are the line's one figure (Q99 (b): name and minutes); one line a day.
			out.pairs = append(out.pairs, "Times not shown · "+shiftplan.FormatScreen(p.Minutes))
		case p.Open:
			out.pairs = append(out.pairs, p.In.In(zone).Format("15:04")+" – no clock-out")
		default:
			out.pairs = append(out.pairs, p.In.In(zone).Format("15:04")+" – "+p.Out.In(zone).Format("15:04"))
		}
	}
	return out
}

// personMark is a day's lock word for the files ("" none).
func personMark(day workhours.PersonDay) string {
	switch {
	case day.Locked:
		return "Locked"
	case day.AfterLock:
		return "After the lock"
	}
	return ""
}

// personUnbucketed is M17-34's sentence for the punches no work day took ("" none).
func personUnbucketed(d workhours.PersonDays) string {
	if d.Unbucketed == 0 {
		return ""
	}
	return plural(d.Unbucketed, "record", "records") + " couldn't be placed in a work day — the totals are incomplete."
}

// personFilename is work-hours_{person-slug}_{from}_{to}.{ext} (the unit file's rule, choice 4).
func personFilename(name string, r workweek.Range, ext string) string {
	return "work-hours_" + xlsx.Slug(name, "person") + "_" + r.From.String() + "_" + r.Through.String() + "." + ext
}

// personFileRead is the two files' common read: the card's gate, the switch, the range and the days. ok false: the
// answer is written.
func (a *AdminAuth) personFileRead(w http.ResponseWriter, r *http.Request) (tenant.Card, workhours.PersonDays, workweek.Range, bool) {
	id := httpx.AdminOf(r)
	if a.card == nil || !a.personWorkHoursOn(id.TenantID()) {
		http.NotFound(w, r)
		return tenant.Card{}, workhours.PersonDays{}, workweek.Range{}, false
	}
	employeeID, err := uuid.Parse(r.URL.Query().Get("id"))
	if err != nil {
		a.renderProblem(w, r, http.StatusNotFound, problemCardUnknown)
		return tenant.Card{}, workhours.PersonDays{}, workweek.Range{}, false
	}
	view, ok := a.viewOrUnavailable(w, r)
	if !ok {
		return tenant.Card{}, workhours.PersonDays{}, workweek.Range{}, false
	}
	c, err := a.card.Card(r.Context(), id.TenantID(), employeeID, view)
	switch {
	case err == nil:
	case errors.Is(err, tenant.ErrUnknownEmployee):
		a.renderProblem(w, r, http.StatusNotFound, problemCardUnknown)
		return tenant.Card{}, workhours.PersonDays{}, workweek.Range{}, false
	default:
		a.log.Error("panel: could not read the person card for its work hours file", "err", err)
		a.renderProblem(w, r, http.StatusServiceUnavailable, problemPanelUnavailable)
		return tenant.Card{}, workhours.PersonDays{}, workweek.Range{}, false
	}
	q := r.URL.Query()
	from, okFrom := shiftsDate(q.Get("from"))
	to, okTo := shiftsDate(q.Get("to"))
	rng := workweek.Range{From: from, Through: to}
	if !okFrom || !okTo || workhours.CheckRange(rng) != nil {
		a.renderProblem(w, r, http.StatusBadRequest, problemWorkHoursRange)
		return tenant.Card{}, workhours.PersonDays{}, workweek.Range{}, false
	}
	days, err := a.workHours.person.Person(r.Context(), workhours.PersonQuery{TenantID: id.TenantID(), EmployeeID: c.ID, Range: rng, View: view})
	switch {
	case err == nil:
	case errors.Is(err, workhours.ErrExportRange):
		a.renderProblem(w, r, http.StatusBadRequest, problemWorkHoursRange)
		return tenant.Card{}, workhours.PersonDays{}, workweek.Range{}, false
	case a.workHours.tooMany != nil && errors.Is(err, a.workHours.tooMany):
		a.log.Warn("panel: the person's work hours file passed the read cap", "days", rng.Days())
		a.renderProblem(w, r, http.StatusUnprocessableEntity, problemWorkHoursTooMany)
		return tenant.Card{}, workhours.PersonDays{}, workweek.Range{}, false
	default:
		a.log.Error("panel: could not read the person's work hours file", "err", err)
		a.renderProblem(w, r, http.StatusServiceUnavailable, problemPanelUnavailable)
		return tenant.Card{}, workhours.PersonDays{}, workweek.Range{}, false
	}
	if days.Zone == nil {
		a.log.Error("panel: the person's work hours file came without the business's zone")
		a.renderProblem(w, r, http.StatusInternalServerError, problemPanelUnavailable)
		return tenant.Card{}, workhours.PersonDays{}, workweek.Range{}, false
	}
	return c, days, rng, true
}

// writeFile answers a file: its type, attachment by name (ASCII: a slug and digits, so both RFC 6266 forms carry it;
// the person's own name never reaches the header), never cached.
func (a *AdminAuth) writeFile(w http.ResponseWriter, contentType, name string, doc []byte) {
	h := w.Header()
	h.Set("Content-Type", contentType)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Disposition", `attachment; filename="`+name+`"; filename*=UTF-8''`+name)
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Length", strconv.Itoa(len(doc)))
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(doc); err != nil {
		a.log.Error("panel: writing a work hours file failed", "err", err)
	}
}

// employeeCardWorkHoursXLSX is the person's range as a spreadsheet (choice 12).
func (a *AdminAuth) employeeCardWorkHoursXLSX(w http.ResponseWriter, r *http.Request) {
	c, days, rng, ok := a.personFileRead(w, r)
	if !ok {
		return
	}
	note, ok := a.connectedFileNote(w, r, httpx.AdminOf(r).TenantID())
	if !ok {
		return
	}
	doc, err := xlsx.Write(personSheetNoted(personSheet(c.Name, days), note))
	if err != nil {
		a.log.Error("panel: could not write the person's work hours spreadsheet", "err", err)
		a.renderProblem(w, r, http.StatusServiceUnavailable, problemPanelUnavailable)
		return
	}
	a.writeFile(w, "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", personFilename(c.Name, rng, "xlsx"), doc)
}

// employeeCardWorkHoursPDF is the person's range as a PDF (choice 12).
func (a *AdminAuth) employeeCardWorkHoursPDF(w http.ResponseWriter, r *http.Request) {
	c, days, rng, ok := a.personFileRead(w, r)
	if !ok {
		return
	}
	note, ok := a.connectedFileNote(w, r, httpx.AdminOf(r).TenantID())
	if !ok {
		return
	}
	doc, err := personPDFNoted(a.pdfFaces, c.Name, days, note)
	if err != nil {
		a.log.Error("panel: could not draw the person's work hours PDF", "err", err)
		a.renderProblem(w, r, http.StatusServiceUnavailable, problemPanelUnavailable)
		return
	}
	a.writeFile(w, "application/pdf", personFilename(c.Name, rng, "pdf"), doc)
}

// personHeader is the files' columns: the card table's, without the progress (choice 12).
var personHeader = []string{"#", "Work day", "Start", "Clock in – out", "Hours", "Venues", "Lock"}

// personWidths are the person file's column widths in personHeader's order, by role (M17-36 Kabul 2, found by the B5
// render check of the unit file, whose writer this file shares): the day's number; "Mon 02 Nov"; "Start 08:00"; two
// or three clock pairs ("08:00 – 12:00, 13:00 – 17:00"); a day's figure; the venues a day touched; "After the lock".
// Characters of Calibri 11 with room for the header's bold, not measured per file. The title row and the unbucketed
// sentence are plain, alone in their row, and run on across the empty cells.
var personWidths = []int{6, 13, 13, 34, 12, 30, 16}

// personHoursCol is the Hours column's index in personHeader (the Total row's figure).
const personHoursCol = 4

// personCells is one day's cells in personHeader's order.
func personCells(i int, d workhours.PersonDays, day workhours.PersonDay) []string {
	l := personDayLine(d, day)
	return []string{strconv.Itoa(i + 1), l.day, l.start, strings.Join(l.pairs, "\n"), l.hours, l.areas, personMark(day)}
}

// personSheet lays the person's range out: a title row, the header, one row per business day, the Total row and the
// note; the header row frozen.
func personSheet(name string, d workhours.PersonDays) xlsx.Sheet {
	header := make([]xlsx.Cell, len(personHeader))
	for i, h := range personHeader {
		header[i] = xlsx.Cell{Text: h, Look: xlsx.Header}
	}
	rows := [][]xlsx.Cell{{{Text: personTitle(name, d.Range), Look: xlsx.Plain}}, nil, header}
	for i, day := range d.Days {
		var row []xlsx.Cell
		for _, c := range personCells(i, d, day) {
			row = append(row, xlsx.Cell{Text: strings.ReplaceAll(c, "\n", ", "), Look: xlsx.Table})
		}
		rows = append(rows, row)
	}
	// "Total" under #, the sum under Hours (personHeader's fifth column), the rest empty.
	footer := []xlsx.Cell{{Text: "Total", Look: xlsx.Header}}
	for range personHoursCol - 1 {
		footer = append(footer, xlsx.Cell{Look: xlsx.Header})
	}
	rows = append(rows, append(footer, xlsx.Cell{Text: shiftplan.FormatScreen(d.Total), Look: xlsx.Header}, xlsx.Cell{Look: xlsx.Header},
		xlsx.Cell{Look: xlsx.Header}))
	if s := personUnbucketed(d); s != "" {
		rows = append(rows, nil, []xlsx.Cell{{Text: s, Look: xlsx.Plain}})
	}
	return xlsx.Sheet{Name: xlsx.SheetName(name, "Work hours"), Rows: rows, FreezeRows: 3, Widths: slices.Clone(personWidths)}
}

// personTitle is "{Name} · Work hours (2026/11/02 - 2026/11/15)".
func personTitle(name string, r workweek.Range) string {
	slash := func(d workweek.Date) string { return fmt.Sprintf("%04d/%02d/%02d", d.Year, int(d.Month), d.Day) }
	return name + " · Work hours (" + slash(r.From) + " - " + slash(r.Through) + ")"
}

// personPDF draws the person's range: the title, the header row on each page, one row per business day, the Total
// row and the note. The schedule's fonts and table (internal/pdf/table.go); a name in a script the fonts do not cover
// prints .notdef boxes (M17-18's named cost), and the PDF does not say so.
func personPDF(faces fonts.Faces, name string, d workhours.PersonDays) ([]byte, error) {
	return personPDFNoted(faces, name, d, "")
}

// personPDFNoted is personPDF with the connected business's sentence (M17-55, U9-b) as the first line under the title
// on every page, the table one line lower; "" draws exactly personPDF's document.
func personPDFNoted(faces fonts.Faces, name string, d workhours.PersonDays, connected string) ([]byte, error) {
	doc := pdf.New()
	st, err := scheduleFonts(doc, faces)
	if err != nil {
		return nil, err
	}
	title := personTitle(name, d.Range)
	doc.SetTitle(title)
	page := pdf.A4Landscape
	usable := page.W - 2*pdfMargin
	// The columns' shares of the width, in thousandths: #, day, start, pairs, hours, venues, lock.
	shares := []pdf.Length{50, 130, 110, 230, 110, 250, 120}
	widths := make([]pdf.Length, len(shares))
	for i, s := range shares {
		widths[i] = usable * s / 1000
	}
	line := func(text string, style pdf.TextStyle) []pdf.Line { return []pdf.Line{{Text: text, Style: style}} }
	head := pdf.Row{Fill: true}
	for _, h := range personHeader {
		head.Cells = append(head.Cells, line(h, st.head))
	}
	var body []pdf.Row
	for i, day := range d.Days {
		cells := personCells(i, d, day)
		row := pdf.Row{}
		for j, c := range cells {
			style := st.time
			if j == 1 || j == 5 || j == 6 {
				style = st.name
			}
			var lines []pdf.Line
			for _, part := range strings.Split(c, "\n") {
				lines = append(lines, pdf.Line{Text: part, Style: style})
			}
			row.Cells = append(row.Cells, lines)
		}
		body = append(body, row)
	}
	if len(d.Days) == 0 {
		body = append(body, pdf.Row{Cells: [][]pdf.Line{line("", st.none), line("No work day in this range", st.none)}})
	}
	total := pdf.Row{Fill: true, Cells: [][]pdf.Line{line("Total", st.head)}}
	for range personHoursCol - 1 {
		total.Cells = append(total.Cells, nil)
	}
	total.Cells = append(total.Cells, line(shiftplan.FormatPDF(d.Total), st.total), nil, nil)
	body = append(body, total)
	head = scheduleTable.Fit(head, widths)
	for i := range body {
		body[i] = scheduleTable.Fit(body[i], widths)
	}
	titleLines := pdf.Wrap(title, st.title, usable)
	tableTop := pdfMargin + pdf.Length(len(titleLines))*(pdfTitleSize+2000) + pdf.Pt(10)
	// connectedTop is the sentence's baseline, one table line under the title's last; the table moves down by it.
	connectedTop := tableTop
	if connected != "" {
		tableTop += pdfTableSize + 2000
	}
	bottom := page.H - pdfMargin - pdf.Pt(24)
	chunks := pdf.Paginate(body, tableTop+head.Height, bottom)
	note := personUnbucketed(d)
	x0 := (page.W - pdf.Sum(widths)) / 2
	for n, rows := range chunks {
		p := doc.AddPage(page)
		for i, l := range titleLines {
			w := st.title.Font.Width(l, pdfTitleSize)
			p.Text((page.W-w)/2, page.H-pdfMargin-pdfTitleSize-pdf.Length(i)*(pdfTitleSize+2000), l, st.title)
		}
		if connected != "" {
			p.Text(x0, page.H-connectedTop-pdfTableSize, connected, st.name)
		}
		top := tableTop
		scheduleTable.DrawRow(p, x0, top, head, widths)
		top += head.Height
		for _, row := range rows {
			scheduleTable.DrawRow(p, x0, top, row, widths)
			top += row.Height
		}
		scheduleTable.DrawGrid(p, x0, tableTop, top, widths)
		if note != "" && n == len(chunks)-1 {
			p.Text(x0, pdfMargin+pdf.Pt(12), note, st.name)
		}
		if len(chunks) > 1 {
			label := fmt.Sprintf("Page %d of %d", n+1, len(chunks))
			p.Text(x0+pdf.Sum(widths)-st.name.Font.Width(label, pdfTableSize), pdfMargin, label, st.name)
		}
	}
	return doc.Bytes()
}
