package handler

// shiftedit.go -- THE SHIFTS PAGE'S EDITING HALF (M17-17; docs/plan/m17-ik.md M17-17, PAGES §A.7, §A.7.1, §A.7.2,
// §A.10, HR-REF §1.2.11, §3.3): the cell editor's fragment and the Add Employee dialog's cover search. Both send the
// one replace-of-days press (shiftwrite.go); nothing here writes.
//
// THE SCOPE (M17-04). Both routes are scoped reads in the inventory (scope.go). The unit comes from the member's
// SCOPE's list (shiftsScope, the picker's): a unit outside it and a unit that is not there are the same 404. The
// editor asks the matrix for ActShiftPlan on the unit's venue, the search for ActCoverSearch -- a branch manager finds
// people of any branch, with three fields (name, code, department) and nothing else.
//
// THE DAY TYPES are internal/domain/leave's EditorLeave: read.go's own gate over the writes' own facts, each closed
// reason passed through leave.RefusalFor, the badges by the reader's view (sick and maternity head office's alone),
// and a person whose day is not the reader's to mark (a cover from another branch) drawn six closed buttons and one
// sentence -- no counter is read for them. The words are leaveGateSentences, the leave write's own.
//
// THE LOG NEVER CARRIES a leave type, a reason, a sentence or a search query: the status and the ids only (CLAUDE.md
// §7, M17-20's rule).

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/leave"
	"github.com/atknatk/tappa/internal/domain/leaverules"
	"github.com/atknatk/tappa/internal/domain/shifts"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/httpx"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/web/templates/pages"
)

// The editing half's two reads.
var (
	shiftsEditorHref = shiftsHref + "/editor"
	shiftsCoverHref  = shiftsHref + "/cover"
)

// panelShiftEditor is the slice of internal/domain/shifts the editor and the search read.
type panelShiftEditor interface {
	Editor(ctx context.Context, q shifts.EditorQuery, u shifts.GridUnit) (shifts.Editor, error)
	CoverSearch(ctx context.Context, tenantID uuid.UUID, u shifts.Unit, w workweek.Week, query string) ([]shifts.CoverPerson, error)
}

// ShiftEditor gives the Shifts page its editor and its cover search (M17-17). Nil: no cell opens an editor, the Add
// Employee button is not drawn and the page loads no script.
func ShiftEditor(e panelShiftEditor) AdminAuthOption {
	return func(a *AdminAuth) {
		if !isNil(e) {
			a.shiftEditor = e
		}
	}
}

// panelShiftLeave is the slice of internal/domain/leave the editor's day types read.
type panelShiftLeave interface {
	EditorLeave(ctx context.Context, actor leave.Actor, q leave.EditorQuery) (leave.EditorLeave, error)
}

// ShiftLeave gives the editor its day types (M17-17). Nil: the six are drawn closed with one sentence; the slices
// still save.
func ShiftLeave(l panelShiftLeave) AdminAuthOption {
	return func(a *AdminAuth) {
		if !isNil(l) {
			a.shiftLeave = l
		}
	}
}

// The editing half's sentences. The meaning of the source's; the words are ours.
const (
	shiftEditNoDay        = "Select at least one day."
	shiftEditNoEmployee   = "Select an employee."
	shiftEditNoRows       = "Add at least one shift row."
	shiftEditFailed       = "Failed to save shift. Check your connection and try again."
	shiftEditSaved        = "Shift saved."
	shiftEditTypesOff     = "Day types are not available right now."
	shiftEditHalfPay      = "This sick day falls in the half-pay part of the limit."
	shiftEditLocked       = "This week's plan is locked."
	shiftEditGone         = "This person cannot be planned in this unit's week."
	shiftEditUnavailable  = "The shift could not be opened right now. Close this and try again."
	shiftCoverHint        = "Type a name, employee code, or department to search."
	shiftCoverUnreadable  = "Type up to 64 characters to search."
	shiftCoverUnavailable = "The search is not available right now. Try again."
	// shiftAnnualHint is the annual badge's hint (M17-21 selection 5, the card): the one counter counts planned labels.
	shiftAnnualHint = "Planned or used this year"
)

// shiftEditWeeklyOffCap is the client check's sentence for a cap of n.
func shiftEditWeeklyOffCap(n int) string {
	return "Max " + strconv.Itoa(n) + " weekly-off days per week."
}

func shiftEditMessages(cap int) pages.ShiftEditMessages {
	return pages.ShiftEditMessages{
		NoDay: shiftEditNoDay, WeeklyOffCap: shiftEditWeeklyOffCap(cap), SameEnds: shiftSentenceSameEnds,
		NoEmployee: shiftEditNoEmployee, NoRows: shiftEditNoRows, Failed: shiftEditFailed, Saved: shiftEditSaved,
	}
}

// shiftsEditorURL is a cell's editor address.
func shiftsEditorURL(unit uuid.UUID, week workweek.Week, employee uuid.UUID, day workweek.Date) string {
	q := url.Values{}
	q.Set("unit", unit.String())
	q.Set("week", week.Monday().String())
	q.Set("employee", employee.String())
	q.Set("day", day.String())
	return shiftsEditorHref + "?" + q.Encode()
}

// shiftsCoverURL is the cover search's address for a unit's week (the input adds q).
func shiftsCoverURL(unit uuid.UUID, week workweek.Week) string {
	q := url.Values{}
	q.Set("unit", unit.String())
	q.Set("week", week.Monday().String())
	return shiftsCoverHref + "?" + q.Encode()
}

// shiftDayPicks is the week's seven chips, day ticked (a zero day ticks none).
func shiftDayPicks(week workweek.Week, day workweek.Date) [7]pages.ShiftDayPick {
	var out [7]pages.ShiftDayPick
	for i, d := range week.Days() {
		out[i] = pages.ShiftDayPick{Label: d.Weekday().String()[:3] + " " + strconv.Itoa(d.Day), ISO: d.String(),
			Checked: !day.Zero() && d.Compare(day) == 0}
	}
	return out
}

// shiftsEditing is the page's editing half for a selected unit and week (shiftsSection's last step).
func (a *AdminAuth) shiftsEditing(v *pages.ShiftsView, actor permission.Actor, unit shifts.GridUnit, week workweek.Week) {
	if a.shiftEditor == nil || !v.Selected || !v.CanPlan {
		return
	}
	target := permission.Target{Locations: []uuid.UUID{unit.LocationID}}
	v.Editing = pages.ShiftsEditing{
		On:              true,
		CoverOn:         permission.Decide(actor, permission.ActCoverSearch, target).Allow,
		Action:          shiftDaysHref,
		CoverSearchHref: shiftsCoverURL(unit.ID(), week),
		Location:        unit.LocationID.String(),
		Days:            shiftDayPicks(week, workweek.Date{}),
		Messages:        shiftEditMessages(0),
	}
	if unit.DepartmentID != nil {
		v.Editing.Department = unit.DepartmentID.String()
	}
	if v.Locked {
		return
	}
	for r := range v.Rows {
		employee, err := uuid.Parse(v.Rows[r].ID)
		if err != nil {
			continue
		}
		for c := range v.Rows[r].Cells {
			cell := &v.Rows[r].Cells[c]
			if !cell.Press {
				continue
			}
			day, err := workweek.ParseDate(cell.ISO)
			if err != nil {
				continue
			}
			cell.EditorHref = shiftsEditorURL(unit.ID(), week, employee, day)
		}
	}
}

// shiftsEditUnit reads the editing half's unit and week from a request: the scope's unit, a week the page accepts.
// ok false: the answer was written.
func (a *AdminAuth) shiftsEditUnit(w http.ResponseWriter, r *http.Request, act permission.Act, fail func(int, string)) (shifts.GridUnit, workweek.Week, permission.View, bool) {
	id := httpx.AdminOf(r)
	scope, err := shiftsScope(id)
	if err != nil {
		a.log.Error("panel: could not decide the shift editor's scope", "err", err)
		fail(http.StatusServiceUnavailable, shiftEditUnavailable)
		return shifts.GridUnit{}, workweek.Week{}, permission.View{}, false
	}
	q := r.URL.Query()
	monday, ok := shiftsDate(q.Get("week"))
	if !ok {
		fail(http.StatusBadRequest, shiftEditUnavailable)
		return shifts.GridUnit{}, workweek.Week{}, permission.View{}, false
	}
	units, err := a.shiftGrid.Units(r.Context(), id.TenantID(), scope)
	if err != nil {
		a.log.Error("panel: could not read the shift editor's units", "err", err)
		fail(http.StatusServiceUnavailable, shiftEditUnavailable)
		return shifts.GridUnit{}, workweek.Week{}, permission.View{}, false
	}
	unit, found := shiftsUnitOf(units, q.Get("unit"))
	if !found || !permission.Decide(reviewActor(id.Admin), act, permission.Target{Locations: []uuid.UUID{unit.LocationID}}).Allow {
		fail(http.StatusNotFound, shiftSentenceUnknownUnit)
		return shifts.GridUnit{}, workweek.Week{}, permission.View{}, false
	}
	return unit, workweek.WeekOf(monday), scope, true
}

// shiftsEditor answers a cell's editor fragment.
func (a *AdminAuth) shiftsEditor(w http.ResponseWriter, r *http.Request) {
	problem := func(status int, title, sentence string) {
		a.render(w, r, status, pages.ShiftEditor(pages.ShiftEditorView{ProblemTitle: title, Problem: sentence}))
	}
	fail := func(status int, sentence string) { problem(status, "Edit Shift", sentence) }
	if a.shiftGrid == nil || a.shiftEditor == nil {
		fail(http.StatusServiceUnavailable, shiftEditUnavailable)
		return
	}
	unit, week, scope, ok := a.shiftsEditUnit(w, r, permission.ActShiftPlan, fail)
	if !ok {
		return
	}
	q := r.URL.Query()
	employee, err := uuid.Parse(q.Get("employee"))
	day, dayOK := shiftsDate(q.Get("day"))
	if err != nil || employee == uuid.Nil || !dayOK || !week.Contains(day) {
		fail(http.StatusBadRequest, shiftEditUnavailable)
		return
	}
	id := httpx.AdminOf(r)
	ed, err := a.shiftEditor.Editor(r.Context(), shifts.EditorQuery{
		TenantID: id.TenantID(), Unit: unit.Unit, Week: week, EmployeeID: employee, View: scope,
	}, unit)
	switch {
	case errors.Is(err, shifts.ErrWeekLocked):
		fail(http.StatusForbidden, shiftEditLocked)
		return
	case errors.Is(err, shifts.ErrUnknownPerson):
		fail(http.StatusNotFound, shiftEditGone)
		return
	case err != nil:
		a.log.Error("panel: could not read a shift editor", "err", err, "employee_id", employee)
		fail(http.StatusServiceUnavailable, shiftEditUnavailable)
		return
	}
	v := pages.ShiftEditorView{
		Title:    "Edit Shift — " + ed.Name,
		Action:   shiftDaysHref,
		Employee: employee.String(),
		Location: unit.LocationID.String(),
		Days:     shiftDayPicks(week, day),
	}
	if unit.DepartmentID != nil {
		v.Department = unit.DepartmentID.String()
	}
	for i, d := range ed.Days {
		if d.Compare(day) != 0 {
			continue
		}
		for _, s := range ed.Shifts[i] {
			v.Rows = append(v.Rows, pages.ShiftTimeRow{Start: s.Start.String(), End: s.End.String()})
		}
	}
	types, others, current := a.shiftEditorLeave(r, employee, day, unit.Unit)
	v.Types, v.TypesNote, v.HalfPay = types.views, types.note, types.halfPay
	v.WeeklyOffs, v.WeeklyOffCap = types.weeklyOffs, types.cap
	v.Messages = shiftEditMessages(types.cap)
	if current != "" {
		v.Current, v.CurrentWord = string(current), shiftLabelWords[shifts.LabelKind(current)]
		v.Rows = nil
	} else if len(v.Rows) == 0 {
		// An unplanned day opens with the source's default row; Save with it plans 08:00 -> 16:00.
		v.Rows = []pages.ShiftTimeRow{{Start: "08:00", End: "16:00"}}
	}
	v.Others = shiftOtherLines(ed.Others, others)
	a.render(w, r, http.StatusOK, pages.ShiftEditor(v))
}

// shiftTypesView is the editor's day types as drawn.
type shiftTypesView struct {
	views      []pages.ShiftDayTypeView
	note       string
	halfPay    string
	weeklyOffs string
	cap        int
}

// shiftEditorLeave reads the editor's leave half. A read that fails draws the six closed with one sentence: the
// slices still save, and a label press is answered by the write's own refusal.
func (a *AdminAuth) shiftEditorLeave(r *http.Request, employee uuid.UUID, day workweek.Date, unit shifts.Unit) (shiftTypesView, []leave.OtherLabel, leaverules.Code) {
	closed := func(note string) shiftTypesView {
		out := shiftTypesView{note: note}
		for _, c := range leaverules.Codes() {
			out.views = append(out.views, pages.ShiftDayTypeView{Code: string(c), Word: shiftLabelWords[shifts.LabelKind(c)]})
		}
		return out
	}
	if a.shiftLeave == nil {
		return closed(shiftEditTypesOff), nil, ""
	}
	got, err := a.shiftLeave.EditorLeave(r.Context(), httpx.AdminOf(r).Admin.Actor(), leave.EditorQuery{
		EmployeeID: employee, Day: day, Unit: unit, Side: leaverules.Planning,
	})
	if err != nil {
		a.log.Error("panel: could not read a shift editor's day types", "err", err, "employee_id", employee)
		return closed(shiftEditTypesOff), nil, ""
	}
	if !got.Markable {
		return closed(shiftSentenceLabelOutOfView), got.Others, ""
	}
	out := shiftTypesView{cap: got.WeeklyOffCap}
	offs := make([]string, 0, len(got.WeeklyOffs))
	for _, d := range got.WeeklyOffs {
		offs = append(offs, d.String())
	}
	out.weeklyOffs = strings.Join(offs, " ")
	for _, t := range got.Types {
		tv := pages.ShiftDayTypeView{Code: string(t.Code), Word: shiftLabelWords[shifts.LabelKind(t.Code)], Open: t.Open,
			Pressed: t.Code == got.Current}
		if !t.Open {
			if sentence, ok := leaveGateSentences[t.Reason]; ok {
				tv.Reason, tv.ReasonID = sentence, "shift-type-why-"+string(t.Code)
			}
		}
		tv.Count, tv.CountTone, tv.CountHint = shiftBadge(t.Code, got.DayTypes)
		out.views = append(out.views, tv)
	}
	if got.Sick.Shown && got.Sick.HalfPay {
		out.halfPay = shiftEditHalfPay
	}
	return out, got.Others, got.Current
}

// shiftBadge words a day type's counter (HR-REF §3.3.1; PAGES §A.7.1): annual "used/allowance", sick
// "used/limit", maternity "→ DD/MM" or "Used". The domain decides which are shown to whom (sick and maternity head
// office's alone); the word is ours.
func shiftBadge(c leaverules.Code, d leave.DayTypes) (count, tone, hint string) {
	var b leaverules.Badge
	switch c {
	case leaverules.Annual:
		b = d.Annual
		if b.Shown {
			count, hint = strconv.Itoa(b.Used)+"/"+strconv.Itoa(b.Of), shiftAnnualHint
		}
	case leaverules.Sick:
		b = d.Sick
		if b.Shown {
			count = strconv.Itoa(b.Used) + "/" + strconv.Itoa(b.Of)
			hint = fmt.Sprintf("%d full-pay and %d half-pay sick days used", b.FullUsed, b.HalfUsed)
		}
	case leaverules.Maternity:
		b = d.Maternity
		switch {
		case b.Shown && b.UsedUp:
			count, hint = "Used", "Maternity leave is used up"
		case b.Shown && b.Until.Valid():
			count = fmt.Sprintf("→ %02d/%02d", b.Until.Day, int(b.Until.Month))
			hint = "Maternity leave is paid until this day"
		}
	}
	if count == "" {
		return "", "", ""
	}
	switch b.Tone {
	case leaverules.Amber:
		tone = "amber"
	case leaverules.Red:
		tone = "red"
	}
	return count, tone, hint
}

// shiftOtherLines is "Also scheduled at other branches this week": the person's rows at other units and their labels
// there, by day. A label outside the reader's view is "Day marked" -- its type is not the reader's to see (Q85 (a)).
func shiftOtherLines(rows []shifts.OtherShift, labels []leave.OtherLabel) []pages.ShiftOtherLine {
	type line struct {
		day  workweek.Date
		at   int
		line pages.ShiftOtherLine
	}
	unitName := func(venue, department string) string {
		if department != "" {
			return venue + " · " + department
		}
		return venue
	}
	var all []line
	for _, s := range rows {
		all = append(all, line{day: s.Day, at: int(s.Start), line: pages.ShiftOtherLine{
			Day: dayHead(s.Day), Unit: unitName(s.Venue, s.Department), What: s.Start.String() + " - " + s.End.String(),
		}})
	}
	for _, l := range labels {
		what := "Day marked"
		if word, ok := shiftLabelWords[shifts.LabelKind(l.Code)]; ok && l.Code != "" {
			what = word
		}
		all = append(all, line{day: l.Day, at: -1, line: pages.ShiftOtherLine{
			Day: dayHead(l.Day), Unit: unitName(l.Venue, l.Department), What: what,
		}})
	}
	slices.SortStableFunc(all, func(x, y line) int {
		if c := x.day.Compare(y.day); c != 0 {
			return c
		}
		return x.at - y.at
	})
	out := make([]pages.ShiftOtherLine, 0, len(all))
	for _, l := range all {
		out = append(out, l.line)
	}
	return out
}

// shiftsCover answers the cover search's fragment: at most twenty people with three fields each.
func (a *AdminAuth) shiftsCover(w http.ResponseWriter, r *http.Request) {
	answer := func(status int, v pages.ShiftCoverResultsView) {
		a.render(w, r, status, pages.ShiftCoverResults(v))
	}
	fail := func(status int, sentence string) { answer(status, pages.ShiftCoverResultsView{Problem: sentence}) }
	if a.shiftGrid == nil || a.shiftEditor == nil {
		fail(http.StatusServiceUnavailable, shiftCoverUnavailable)
		return
	}
	unit, week, _, ok := a.shiftsEditUnit(w, r, permission.ActCoverSearch, fail)
	if !ok {
		return
	}
	raw := r.URL.Query().Get("q")
	if strings.TrimSpace(raw) == "" {
		answer(http.StatusOK, pages.ShiftCoverResultsView{Hint: shiftCoverHint})
		return
	}
	query, err := shifts.ParseCoverQuery(raw)
	if err != nil {
		fail(http.StatusBadRequest, shiftCoverUnreadable)
		return
	}
	people, err := a.shiftEditor.CoverSearch(r.Context(), httpx.AdminOf(r).TenantID(), unit.Unit, week, query)
	if err != nil {
		a.log.Error("panel: could not search for a cover", "err", err)
		fail(http.StatusServiceUnavailable, shiftCoverUnavailable)
		return
	}
	v := pages.ShiftCoverResultsView{Query: query}
	for _, p := range people {
		v.People = append(v.People, pages.ShiftCoverPerson{ID: p.ID.String(), Name: p.Name, Code: p.Code, Department: p.Department})
	}
	answer(http.StatusOK, v)
}
