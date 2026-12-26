// workhoursexport.go -- M17-36's unit export (docs/plan/m17-ik.md M17-36 choices 2-8): a unit's week or free range as
// a one-sheet XLSX for signing. The figures are the grid's (grid.Service.Export, one unit-week at a time); this file
// parses, gates and lays the sheet out.
package handler

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/shiftplan"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/httpx"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/xlsx"
	"github.com/atknatk/tappa/web/templates/pages"
)

// workHoursExportHref is the unit export's route (choice 8).
var workHoursExportHref = workHoursHref + "/export.xlsx"

// panelWorkHoursExport is the slice of the grid reader the export reads.
type panelWorkHoursExport interface {
	Export(ctx context.Context, q workhours.ExportQuery) (workhours.Export, error)
}

var (
	problemWorkHoursRange = pages.ProblemView{
		Title:   "Those dates could not be exported",
		Message: "Choose a start date on or before the end date, at most 62 days apart, between 2000 and 2099. Nothing was exported.",
		Hint:    "Use the Custom dates on the Work Hours page.",
	}
	problemWorkHoursTooMany = pages.ProblemView{
		Title:   "Too many records to export at once",
		Message: "This range holds more records than one export reads, so no file was made: a sheet for signing never carries part of the figures.",
		Hint:    "Choose a shorter range and export it in parts.",
	}
)

// workHoursExportWeekMode is the Week mode's mark on the export's address (T15 (a)): only that file carries Fixed Hours
// and Overtime. The Custom form does not send it, so a Custom range never carries them, a full Monday-to-Sunday one
// included.
const workHoursExportWeekMode = "week"

// workHoursExportURL is Week mode's export address for a unit's week.
func workHoursExportURL(unit uuid.UUID, r workweek.Range) string {
	return workHoursExportHref + "?unit=" + unit.String() + "&from=" + r.From.String() + "&to=" + r.Through.String() +
		"&mode=" + workHoursExportWeekMode
}

// workHoursExport answers the export: 404 while the switch is off (FD-1) and for a unit out of the scope or not
// there (the page's one answer); 400 for a range the card does not allow; no file past the read cap.
func (a *AdminAuth) workHoursExport(w http.ResponseWriter, r *http.Request) {
	id := httpx.AdminOf(r)
	if !a.workHoursOn(id.TenantID()) || a.workHours.export == nil {
		http.NotFound(w, r)
		return
	}
	scope, err := shiftsScope(id)
	if err != nil {
		a.log.Error("panel: could not decide the work hours export's scope", "err", err)
		a.renderProblem(w, r, http.StatusServiceUnavailable, problemPanelUnavailable)
		return
	}
	q := r.URL.Query()
	from, okFrom := shiftsDate(q.Get("from"))
	to, okTo := shiftsDate(q.Get("to"))
	rng := workweek.Range{From: from, Through: to}
	if !okFrom || !okTo || workhours.CheckRange(rng) != nil {
		a.renderProblem(w, r, http.StatusBadRequest, problemWorkHoursRange)
		return
	}
	units, err := a.workHours.units.Units(r.Context(), id.TenantID(), scope)
	if err != nil {
		a.log.Error("panel: could not read the work hours export's units", "err", err)
		a.renderProblem(w, r, http.StatusServiceUnavailable, problemPanelUnavailable)
		return
	}
	unit, found := shiftsUnitOf(units, q.Get("unit"))
	if !found || !permission.Decide(reviewActor(id.Admin), permission.ActWorkHours,
		permission.Target{Locations: []uuid.UUID{unit.LocationID}}).Allow {
		a.renderProblem(w, r, http.StatusNotFound, problemWorkHoursUnit)
		return
	}
	e, err := a.workHours.export.Export(r.Context(), workhours.ExportQuery{
		TenantID: id.TenantID(), Unit: tenant.Unit{LocationID: unit.LocationID, DepartmentID: unit.DepartmentID},
		Range: rng, View: scope,
		// T15 (a): the page's own ask, for the Week mode's file alone, in every view (a branch's Fixed and Overtime are
		// head office's figure, T6 (a), T9 (a)); the reader honours it only for one Monday-to-Sunday week
		// (workhours.OneWeek).
		Overtime: workHoursExportAsk(q.Get("mode") == workHoursExportWeekMode, a.workHoursOvertimeAsk),
	})
	switch {
	case err == nil:
	case a.workHours.invalid != nil && errors.Is(err, a.workHours.invalid):
		a.log.Error("panel: the work hours export refused a unit the page allowed", "err", err)
		a.renderProblem(w, r, http.StatusNotFound, problemWorkHoursUnit)
		return
	case errors.Is(err, workhours.ErrExportRange):
		a.renderProblem(w, r, http.StatusBadRequest, problemWorkHoursRange)
		return
	case a.workHours.tooMany != nil && errors.Is(err, a.workHours.tooMany):
		a.log.Warn("panel: the work hours export passed the read cap", "days", rng.Days())
		a.renderProblem(w, r, http.StatusUnprocessableEntity, problemWorkHoursTooMany)
		return
	default:
		a.log.Error("panel: could not read the work hours export", "err", err)
		a.renderProblem(w, r, http.StatusServiceUnavailable, problemPanelUnavailable)
		return
	}
	note, ok := a.connectedFileNote(w, r, id.TenantID())
	if !ok {
		return
	}
	doc, err := xlsx.Write(unitSheetNoted(workHoursSheet(e, unit.Name()), note))
	if err != nil {
		a.log.Error("panel: could not write the work hours export", "err", err)
		a.renderProblem(w, r, http.StatusServiceUnavailable, problemPanelUnavailable)
		return
	}
	name := workHoursExportFilename(unit.Name(), rng)
	h := w.Header()
	h.Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	h.Set("X-Content-Type-Options", "nosniff")
	// RFC 6266: the slug is ASCII [a-z0-9-] and the dates digits, so both forms carry the same name; the unit's own
	// name never reaches the header (choice 4).
	h.Set("Content-Disposition", `attachment; filename="`+name+`"; filename*=UTF-8''`+name)
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Length", strconv.Itoa(len(doc)))
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(doc); err != nil {
		a.log.Error("panel: writing the work hours export failed", "err", err)
	}
}

// workHoursExportAsk is the export's overtime ask: the Week mode's file alone (T15 (a): a Custom range carries no
// column), in every view, as the page's.
func workHoursExportAsk(weekMode bool, ask func() *workhours.OvertimeAsk) *workhours.OvertimeAsk {
	if !weekMode {
		return nil
	}
	return ask()
}

// workHoursExportFilename is work-hours_{unit-slug}_{from}_{to}.xlsx (choice 4).
func workHoursExportFilename(unitName string, r workweek.Range) string {
	return "work-hours_" + xlsx.Slug(unitName, "unit") + "_" + r.From.String() + "_" + r.Through.String() + ".xlsx"
}

// workHoursSheet lays the export out (choice 3, PAGES §B.7): Employee Name | each day of the range | Total Hours |
// Signature (empty); every table cell bordered and centred; the header row and the name column frozen; the rows
// alphabetical; a Total row of the table's sums. Under it, after a blank row, the people a locked week's snapshot does
// not hold ("After the lock", live, in no total), then the notes. No wage column.
//
// A Week-mode file whose grid read them (M17-39 T15 (a), Export.Overtime) carries Fixed Hours and Overtime after Total
// Hours: the grid's figures and footer sums, Overtime signed and named weekly -- the payroll figure is the Overtime
// page's netted month. The named deviation from PAGES §B.7's column list. A person after the lock carries their live
// figures, in no sum.
// The unit file's column widths, by role (M17-36 Kabul 2, found by the B5 render check: with the default width every
// centred header and name was clipped on both sides). Sized for the kind of text a column holds, in characters of
// Calibri 11 with room for the header's bold, not measured per file -- the same columns are the same bytes. The note
// lines under the table ("After the lock", the lock, pending and unbucketed sentences) are plain, left-aligned and the
// only cell in their row: they run on across the empty cells and need no column of their own.
const (
	// workHoursNameWidth: a person's name, a long Maltese one ("Censu Guzeppi Habib Zammit", 26) with room.
	workHoursNameWidth = 36
	// workHoursDayWidth: "Mon 02 Nov" in bold over a day's figure ("10h 45m", "—").
	workHoursDayWidth = 13
	// workHoursTotalWidth: "Total Hours" in bold over a range's figure ("312h 45m").
	workHoursTotalWidth = 14
	// workHoursSentenceWidth: Fixed Hours and Overtime -- the header "Overtime (weekly, before netting)" in bold, and a
	// Phase D week's workHoursNotComputed sentence in either column.
	workHoursSentenceWidth = 40
	// workHoursSignatureWidth: an empty cell to sign in by hand.
	workHoursSignatureWidth = 24
)

func workHoursSheet(e workhours.Export, unitName string) xlsx.Sheet {
	var days []workweek.Date
	for d := e.Range.From; !d.After(e.Range.Through); d = d.AddDays(1) {
		days = append(days, d)
	}
	header := []xlsx.Cell{{Text: "Employee Name", Look: xlsx.Header}}
	widths := []int{workHoursNameWidth}
	for _, d := range days {
		header = append(header, xlsx.Cell{Text: time.Date(d.Year, d.Month, d.Day, 0, 0, 0, 0, time.UTC).Format("Mon 02 Jan"), Look: xlsx.Header})
		widths = append(widths, workHoursDayWidth)
	}
	columns := e.Overtime == workhours.OvertimeRead
	header = append(header, xlsx.Cell{Text: "Total Hours", Look: xlsx.Header})
	widths = append(widths, workHoursTotalWidth)
	if columns {
		header = append(header, xlsx.Cell{Text: "Fixed Hours", Look: xlsx.Header},
			xlsx.Cell{Text: "Overtime (weekly, before netting)", Look: xlsx.Header})
		widths = append(widths, workHoursSentenceWidth, workHoursSentenceWidth)
	}
	header = append(header, xlsx.Cell{Text: "Signature", Look: xlsx.Header})
	widths = append(widths, workHoursSignatureWidth)
	// pair is the two columns' cells of a row or of the Total row.
	pair := func(fixed, overtime *int64, notComputed bool, look xlsx.Look) []xlsx.Cell {
		switch {
		case !columns:
			return nil
		case notComputed:
			return []xlsx.Cell{{Text: workHoursNotComputed, Look: look}, {Text: workHoursNotComputed, Look: look}}
		}
		return []xlsx.Cell{{Text: workHoursFixed(fixed), Look: look}, {Text: workHoursSigned(overtime).Text, Look: look}}
	}
	rowOf := func(x workhours.ExportRow) []xlsx.Cell {
		row := []xlsx.Cell{{Text: x.Name, Look: xlsx.Table}}
		for _, d := range days {
			row = append(row, xlsx.Cell{Text: workHoursExportCell(x.Days[d]), Look: xlsx.Table})
		}
		row = append(row, xlsx.Cell{Text: shiftplan.FormatScreen(x.Total), Look: xlsx.Table})
		row = append(row, pair(x.Fixed, x.Overtime, x.NotComputed, xlsx.Table)...)
		return append(row, xlsx.Cell{Look: xlsx.Table})
	}
	rows := [][]xlsx.Cell{header}
	sums := make([]int64, len(days))
	var total int64
	for _, x := range e.Rows {
		rows = append(rows, rowOf(x))
		for i, d := range days {
			sums[i] += x.Days[d].Minutes
		}
		total += x.Total
	}
	footer := []xlsx.Cell{{Text: "Total", Look: xlsx.Header}}
	for _, m := range sums {
		footer = append(footer, xlsx.Cell{Text: shiftplan.FormatScreen(m), Look: xlsx.Header})
	}
	footer = append(footer, xlsx.Cell{Text: shiftplan.FormatScreen(total), Look: xlsx.Header})
	footer = append(footer, pair(e.FixedTotal, e.OvertimeTotal, false, xlsx.Header)...)
	rows = append(rows, append(footer, xlsx.Cell{Look: xlsx.Header}))
	if len(e.After) > 0 {
		rows = append(rows, nil, []xlsx.Cell{{Text: "After the lock", Look: xlsx.Plain}})
		for _, x := range e.After {
			rows = append(rows, rowOf(x))
		}
	}
	if notes := workHoursExportNotes(e); len(notes) > 0 {
		rows = append(rows, nil)
		for _, n := range notes {
			rows = append(rows, []xlsx.Cell{{Text: n, Look: xlsx.Plain}})
		}
	}
	return xlsx.Sheet{Name: xlsx.SheetName(unitName, "Work hours"), Rows: rows, FreezeRows: 1, FreezeCols: 1, Widths: widths}
}

// workHoursExportOvertimeUnread is a Week-mode file's note when the month passed the overtime read's cap: the page's
// status line, said of the file.
const workHoursExportOvertimeUnread = "This month holds too many records to count Fixed Hours and Overtime, so the file carries neither column. The hours above are complete."

// workHoursExportCell is a day's figure: {h}h {m}m, 0h 0m for a punched day of no minutes, — for none.
func workHoursExportCell(d workhours.ExportDay) string {
	if d.Minutes > 0 || d.Punched {
		return shiftplan.FormatScreen(d.Minutes)
	}
	return "—"
}

// workHoursExportNotes are the sheet's notes (choice 5): each locked week and its late records (FD-4), pending records
// of an open week, and the punches no work day took (M17-34's sentence).
func workHoursExportNotes(e workhours.Export) []string {
	var out []string
	for _, w := range e.Weeks {
		if !w.Locked {
			continue
		}
		// The sheet is the unit's own: its notes name the week alone.
		s := weekLockedSentence(&tenant.WeekLockedError{At: tenant.UnitWeek{Unit: e.Unit, Week: w.Week}}, "")
		if w.Late > 0 {
			s = s[:len(s)-1] + "; " + plural(w.Late, "record", "records") + " arrived after the lock."
		}
		out = append(out, s)
	}
	if e.Pending {
		out = append(out, "Pending records are not counted.")
	}
	if e.Overtime == workhours.OvertimeTooMany {
		out = append(out, workHoursExportOvertimeUnread)
	}
	if e.Unbucketed > 0 {
		out = append(out, plural(e.Unbucketed, "record", "records")+" couldn't be placed in a work day — the totals are incomplete.")
	}
	return out
}
