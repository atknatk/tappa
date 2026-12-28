package handler

// shiftbulk.go -- COPYING A WEEK AND THE UNIT'S TEMPLATES (M17-15; docs/plan/m17-ik.md M17-15, HR-REF §2.10, PAGES
// §A.3, §A.7.3-§A.7.5, §A.14/10-11): the Shifts page's four bulk presses -- copy a week, save the week as a template,
// apply a template, delete a template -- over internal/domain/shifts. The domain decides everything; this file parses
// the boundary, calls it and draws the answer.
//
// WHERE THEY ARE MOUNTED: mountWriting's MAIN group (ProtectWriting: the Origin check before the resolver and the
// suspension's refusal -- ADR 0025 §3's exception list is not widened). Their class in the scope inventory is
// scopeScoped: the domain asks ActShiftPlan of the unit's venue inside the write's own transaction, and a unit (or a
// template's unit) outside the scope answers exactly as one that does not exist.
//
// THE ANSWER IS A PAGE (AdminShiftsBulk), not a fragment: the Shifts page runs no script, so a press is a form and its
// answer the next page -- the counts (PAGES §A.7.5), check mode's conflicts with the two ways on (overwrite, skip --
// PAGES §A.14/11), or the one sentence of a refusal, with a link back to the week.
//
// THE LOG CARRIES NO SENTENCE, NO NAME AND NO LABEL: a refusal's sentence may name a person, a leave type (the label
// arm's, M17-23) or the annual counter, and a template's name is the manager's free text. Only the status, the ids and
// the counts are logged (M17-20's log rule, CLAUDE.md §7).

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/shifts"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/httpx"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/web/templates/components"
	"github.com/atknatk/tappa/web/templates/pages"
)

// The bulk presses' routes.
var (
	shiftsCopyHref           = shiftsHref + "/copy"
	shiftsTemplatesHref      = shiftsHref + "/templates"
	shiftsTemplateApplyHref  = shiftsTemplatesHref + "/apply"
	shiftsTemplateDeleteHref = shiftsTemplatesHref + "/delete"
)

// panelShiftBulk is the slice of internal/domain/shifts the bulk presses and the template list use.
type panelShiftBulk interface {
	CopyWeek(ctx context.Context, actor shifts.Actor, cmd shifts.CopyWeek) (shifts.BulkResult, error)
	ApplyTemplate(ctx context.Context, actor shifts.Actor, cmd shifts.ApplyTemplate) (shifts.BulkResult, error)
	SaveTemplate(ctx context.Context, actor shifts.Actor, cmd shifts.SaveTemplate) (shifts.TemplateSaved, error)
	DeleteTemplate(ctx context.Context, actor shifts.Actor, id uuid.UUID) error
	Templates(ctx context.Context, tenantID uuid.UUID, view permission.View, u shifts.Unit) ([]shifts.Template, error)
}

// ShiftBulk gives the panel the bulk presses and the template list (M17-15). Nil: the tools are not drawn and the
// presses answer 503.
func ShiftBulk(b panelShiftBulk) AdminAuthOption {
	return func(a *AdminAuth) {
		if !isNil(b) {
			a.shiftBulk = b
		}
	}
}

// The bulk sentences: the source's meaning in our own words (PAGES §A.7.3-§A.7.5); its text is not copied.
const (
	shiftBulkSentenceUnavailable  = "Copying and templates are not available right now. Nothing was changed."
	shiftBulkSentenceEmptyWeek    = "This week has no shifts or day labels to copy. Nothing was changed."
	shiftBulkSentenceEmptySave    = "This week has nothing a template can keep. Nothing was saved."
	shiftBulkSentenceEmptyApply   = "This template has nothing to apply. Nothing was changed."
	shiftBulkSentenceNoTemplate   = "This template is not available. It may have been deleted."
	shiftBulkSentenceName         = "Enter a template name of 1 to 120 characters."
	shiftBulkSentenceNameTaken    = "This unit already has a template with that name."
	shiftBulkSentenceNothing      = "No shifts touched."
	shiftBulkSentenceSaved        = "Template saved."
	shiftBulkSentenceDeleted      = "Template deleted."
	shiftBulkSentenceRestOnly     = "Templates keep Weekly Off and Day Off only; other day labels were not saved."
	shiftBulkSentenceWithheld     = "Day labels are copied only for people whose home is in your branches."
	shiftBulkSentenceNothingWrote = "Nothing was changed."
)

// shiftBulkAction is which press an answer is for: its headings and its empty-source sentence differ.
type shiftBulkAction int

const (
	bulkCopy shiftBulkAction = iota
	bulkApply
	bulkSave
	bulkDelete
)

// shiftBulkAnswer is a bulk refusal as (status, sentence). A person's refusal (*shifts.BulkError) is the editor's own
// sentence (shiftAnswer), after the person's name and the date.
func shiftBulkAnswer(act shiftBulkAction, err error) (int, string) {
	var person *shifts.BulkError
	switch {
	case errors.As(err, &person):
		status, sentence := shiftAnswer(person.Err)
		return status, fmt.Sprintf("%s, %s: %s %s", person.Employee, dayHead(person.Date), sentence, shiftBulkSentenceNothingWrote)
	case errors.Is(err, shifts.ErrEmptySource):
		switch act {
		case bulkSave:
			return http.StatusBadRequest, shiftBulkSentenceEmptySave
		case bulkApply:
			return http.StatusBadRequest, shiftBulkSentenceEmptyApply
		}
		return http.StatusBadRequest, shiftBulkSentenceEmptyWeek
	case errors.Is(err, shifts.ErrUnknownTemplate):
		return http.StatusNotFound, shiftBulkSentenceNoTemplate
	case errors.Is(err, shifts.ErrTemplateName):
		return http.StatusBadRequest, shiftBulkSentenceName
	case errors.Is(err, shifts.ErrTemplateNameTaken):
		return http.StatusConflict, shiftBulkSentenceNameTaken
	case errors.Is(err, shifts.ErrNoTrail):
		return http.StatusServiceUnavailable, shiftBulkSentenceUnavailable
	}
	return shiftAnswer(err)
}

// shiftBulkBack is the week the press came from: the page's ?unit= and the Monday, when both read.
func shiftBulkBack(form func(string) string) string {
	unit, err := uuid.Parse(strings.TrimSpace(form("unit")))
	if err != nil {
		return shiftsHref
	}
	d, ok := shiftsDate(strings.TrimSpace(form("week")))
	if !ok {
		if d, ok = shiftsDate(strings.TrimSpace(form("source"))); !ok {
			return shiftsHref + "?unit=" + unit.String()
		}
	}
	return shiftsURL(unit, workweek.WeekOf(d))
}

// shiftBulkUnit reads the unit's pair: a venue and, when given, a department.
func shiftBulkUnit(form func(string) string) (shifts.Unit, bool) {
	loc, err := uuid.Parse(strings.TrimSpace(form("location")))
	if err != nil || loc == uuid.Nil {
		return shifts.Unit{}, false
	}
	u := shifts.Unit{LocationID: loc}
	if raw := strings.TrimSpace(form("department")); raw != "" {
		dep, err := uuid.Parse(raw)
		if err != nil || dep == uuid.Nil {
			return shifts.Unit{}, false
		}
		u.DepartmentID = &dep
	}
	return u, true
}

// shiftBulkMonday reads a week by a date of it, in the page's calendar.
func shiftBulkMonday(form func(string) string, key string) (workweek.Week, bool) {
	d, ok := shiftsDate(strings.TrimSpace(form(key)))
	if !ok {
		return workweek.Week{}, false
	}
	return workweek.WeekOf(d), true
}

// shiftBulkPage draws an answer.
func (a *AdminAuth) shiftBulkPage(w http.ResponseWriter, r *http.Request, status int, v pages.ShiftsBulkView) {
	v.PanelChrome = a.chrome(r, pages.TabShifts)
	shiftsTitle(&v.PanelChrome)
	a.renderPanel(w, r, status, v.PanelChrome, pages.AdminShiftsBulk(v))
}

// shiftBulkRefuse draws a refusal and logs its status alone.
func (a *AdminAuth) shiftBulkRefuse(w http.ResponseWriter, r *http.Request, act shiftBulkAction, err error, back string) {
	status, sentence := shiftBulkAnswer(act, err)
	if status >= http.StatusInternalServerError {
		a.log.Error("panel: a shift plan bulk press failed", "err", err, "status", status)
	} else {
		a.log.Info("panel shift plan bulk press refused", "status", status)
	}
	heading := "Nothing was changed"
	a.shiftBulkPage(w, r, status, pages.ShiftsBulkView{Tone: components.ToneAlert, Heading: heading, Lines: []string{sentence}, BackHref: back})
}

// shiftBulkForm opens a press: the service, the form. ok false: the answer is drawn.
func (a *AdminAuth) shiftBulkForm(w http.ResponseWriter, r *http.Request) (func(string) string, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, maxShiftsForm)
	if err := r.ParseForm(); err != nil {
		a.log.Warn("panel shift plan bulk press refused: the form could not be read")
		a.shiftBulkRefuse(w, r, bulkCopy, shifts.ErrInvalid, shiftsHref)
		return nil, false
	}
	form := r.PostForm.Get
	if a.shiftBulk == nil {
		a.shiftBulkPage(w, r, http.StatusServiceUnavailable, pages.ShiftsBulkView{Tone: components.ToneAlert,
			Heading: "Nothing was changed", Lines: []string{shiftBulkSentenceUnavailable}, BackHref: shiftBulkBack(form)})
		return nil, false
	}
	return form, true
}

// shiftBulkCounts is "3 created, 2 updated, 1 skipped" -- the non-zero parts -- or "No shifts touched." (PAGES §A.7.5).
func shiftBulkCounts(res shifts.BulkResult) string {
	var parts []string
	for _, p := range []struct {
		n    int
		word string
	}{{res.Created, "created"}, {res.Updated, "updated"}, {res.Skipped, "skipped"}} {
		if p.n > 0 {
			parts = append(parts, strconv.Itoa(p.n)+" "+p.word)
		}
	}
	if len(parts) == 0 {
		return shiftBulkSentenceNothing
	}
	return strings.Join(parts, ", ") + " (days)."
}

// shiftBulkConflicts is the conflicts as the page lists them: the day and the people (PAGES §A.14/11).
func shiftBulkConflicts(cs []shifts.Conflict) []pages.ShiftsBulkConflict {
	out := make([]pages.ShiftsBulkConflict, 0, len(cs))
	for _, c := range cs {
		out = append(out, pages.ShiftsBulkConflict{Day: dayHead(c.Date), People: strings.Join(c.People, ", ")})
	}
	return out
}

// shiftBulkDone draws a copy's or an application's result: the counts, the skipped conflicts, the withheld labels.
func (a *AdminAuth) shiftBulkDone(w http.ResponseWriter, r *http.Request, heading string, res shifts.BulkResult, back string) {
	v := pages.ShiftsBulkView{Tone: components.ToneOK, Heading: heading, Lines: []string{shiftBulkCounts(res)}, BackHref: back}
	if res.LabelsWithheld {
		v.Lines = append(v.Lines, shiftBulkSentenceWithheld)
	}
	if len(res.Conflicts) > 0 {
		v.Lines = append(v.Lines, "These days already held this unit's plan:")
		v.Conflicts = shiftBulkConflicts(res.Conflicts)
	}
	a.shiftBulkPage(w, r, http.StatusOK, v)
}

// shiftBulkConflict draws check mode's answer: nothing was written; the days, the people, and the press again with
// overwrite or skip (PAGES §A.7.5, §A.14/11).
func (a *AdminAuth) shiftBulkConflict(w http.ResponseWriter, r *http.Request, heading string, c *shifts.ConflictError, action string, fields []pages.ShiftsHidden, back string) {
	with := func(mode shifts.Mode) []pages.ShiftsHidden {
		return append(append([]pages.ShiftsHidden(nil), fields...), pages.ShiftsHidden{Name: "mode", Value: string(mode)})
	}
	v := pages.ShiftsBulkView{
		Tone: components.ToneWarn, Heading: heading,
		Lines: []string{
			fmt.Sprintf("%s already hold this unit's shifts or day labels. Nothing was changed.", plural(len(c.Conflicts), "day", "days")),
			"Overwrite replaces what these days hold. Skip leaves them as they are and writes the other days.",
		},
		Conflicts: shiftBulkConflicts(c.Conflicts),
		Choices: []pages.ShiftsBulkChoice{
			{Action: action, Label: "Overwrite", Danger: true, Fields: with(shifts.ModeOverwrite)},
			{Action: action, Label: "Skip these days", Fields: with(shifts.ModeSkip)},
		},
		BackHref: back,
	}
	a.shiftBulkPage(w, r, http.StatusConflict, v)
}

// shiftsCopy is Copy to next (and any copy of a week onto another): {unit, source Monday, target Monday, mode}.
func (a *AdminAuth) shiftsCopy(w http.ResponseWriter, r *http.Request) {
	form, ok := a.shiftBulkForm(w, r)
	if !ok {
		return
	}
	back := shiftBulkBack(form)
	u, okUnit := shiftBulkUnit(form)
	source, okSource := shiftBulkMonday(form, "source")
	target, okTarget := shiftBulkMonday(form, "target")
	mode, err := shifts.ParseMode(form("mode"))
	if !okUnit || !okSource || !okTarget || err != nil {
		a.shiftBulkRefuse(w, r, bulkCopy, shifts.ErrInvalid, back)
		return
	}
	res, err := a.shiftBulk.CopyWeek(r.Context(), httpx.AdminOf(r).Admin.Actor(), shifts.CopyWeek{Unit: u, Source: source, Target: target, Mode: mode})
	var conflict *shifts.ConflictError
	switch {
	case errors.As(err, &conflict):
		a.log.Info("panel shift plan copy met conflicts", "days", len(conflict.Conflicts))
		fields := []pages.ShiftsHidden{{Name: "unit", Value: form("unit")}, {Name: "location", Value: form("location")},
			{Name: "department", Value: form("department")}, {Name: "source", Value: source.Monday().String()},
			{Name: "target", Value: target.Monday().String()}}
		a.shiftBulkConflict(w, r, "Overwrite existing shifts in the target week?", conflict, shiftsCopyHref, fields, back)
		return
	case err != nil:
		a.shiftBulkRefuse(w, r, bulkCopy, err, back)
		return
	}
	a.log.Info("panel: copied a week of the shift plan", "entry_id", res.Entry, "created", res.Created, "updated", res.Updated, "skipped", res.Skipped)
	if unit, err := uuid.Parse(strings.TrimSpace(form("unit"))); err == nil {
		back = shiftsURL(unit, target)
	}
	a.shiftBulkDone(w, r, "Week copied to "+dayMonth(target.Monday())+" — "+dayMonth(target.Sunday()), res, back)
}

// shiftsTemplateSave is Save template: {unit, week, name}.
func (a *AdminAuth) shiftsTemplateSave(w http.ResponseWriter, r *http.Request) {
	form, ok := a.shiftBulkForm(w, r)
	if !ok {
		return
	}
	back := shiftBulkBack(form)
	u, okUnit := shiftBulkUnit(form)
	week, okWeek := shiftBulkMonday(form, "week")
	if !okUnit || !okWeek {
		a.shiftBulkRefuse(w, r, bulkSave, shifts.ErrInvalid, back)
		return
	}
	got, err := a.shiftBulk.SaveTemplate(r.Context(), httpx.AdminOf(r).Admin.Actor(), shifts.SaveTemplate{Unit: u, Source: week, Name: form("name")})
	if err != nil {
		a.shiftBulkRefuse(w, r, bulkSave, err, back)
		return
	}
	a.log.Info("panel: saved a shift template", "template_id", got.ID, "worked", got.Worked, "labels", got.Labels, "labels_skipped", got.LabelsSkipped)
	v := pages.ShiftsBulkView{Tone: components.ToneOK, Heading: shiftBulkSentenceSaved, BackHref: back,
		Lines: []string{plural(got.Worked, "shift", "shifts") + " · " + plural(got.Labels, "day label", "day labels") + "."}}
	if got.LabelsSkipped > 0 {
		v.Lines = append(v.Lines, shiftBulkSentenceRestOnly, "Day labels not saved: "+strconv.Itoa(got.LabelsSkipped)+".")
	}
	if got.LabelsWithheld {
		v.Lines = append(v.Lines, shiftBulkSentenceWithheld)
	}
	a.shiftBulkPage(w, r, http.StatusOK, v)
}

// shiftsTemplateApply is Apply template: {template, week, mode}.
func (a *AdminAuth) shiftsTemplateApply(w http.ResponseWriter, r *http.Request) {
	form, ok := a.shiftBulkForm(w, r)
	if !ok {
		return
	}
	back := shiftBulkBack(form)
	id, err := uuid.Parse(strings.TrimSpace(form("template")))
	week, okWeek := shiftBulkMonday(form, "week")
	mode, modeErr := shifts.ParseMode(form("mode"))
	if err != nil || id == uuid.Nil || !okWeek || modeErr != nil {
		a.shiftBulkRefuse(w, r, bulkApply, shifts.ErrInvalid, back)
		return
	}
	res, err := a.shiftBulk.ApplyTemplate(r.Context(), httpx.AdminOf(r).Admin.Actor(), shifts.ApplyTemplate{TemplateID: id, Target: week, Mode: mode})
	var conflict *shifts.ConflictError
	switch {
	case errors.As(err, &conflict):
		a.log.Info("panel shift template application met conflicts", "template_id", id, "days", len(conflict.Conflicts))
		fields := []pages.ShiftsHidden{{Name: "unit", Value: form("unit")}, {Name: "template", Value: id.String()},
			{Name: "week", Value: week.Monday().String()}}
		a.shiftBulkConflict(w, r, "Overwrite existing shifts with this template?", conflict, shiftsTemplateApplyHref, fields, back)
		return
	case err != nil:
		a.shiftBulkRefuse(w, r, bulkApply, err, back)
		return
	}
	a.log.Info("panel: applied a shift template", "template_id", id, "entry_id", res.Entry, "created", res.Created, "updated", res.Updated, "skipped", res.Skipped)
	a.shiftBulkDone(w, r, "Template applied to "+dayMonth(week.Monday())+" — "+dayMonth(week.Sunday()), res, back)
}

// shiftsTemplateDelete deletes a template (soft): {template}.
func (a *AdminAuth) shiftsTemplateDelete(w http.ResponseWriter, r *http.Request) {
	form, ok := a.shiftBulkForm(w, r)
	if !ok {
		return
	}
	back := shiftBulkBack(form)
	id, err := uuid.Parse(strings.TrimSpace(form("template")))
	if err != nil || id == uuid.Nil {
		a.shiftBulkRefuse(w, r, bulkDelete, shifts.ErrInvalid, back)
		return
	}
	if err := a.shiftBulk.DeleteTemplate(r.Context(), httpx.AdminOf(r).Admin.Actor(), id); err != nil {
		a.shiftBulkRefuse(w, r, bulkDelete, err, back)
		return
	}
	a.log.Info("panel: deleted a shift template", "template_id", id)
	a.shiftBulkPage(w, r, http.StatusOK, pages.ShiftsBulkView{Tone: components.ToneOK, Heading: shiftBulkSentenceDeleted,
		Lines: []string{"Its name can be used again."}, BackHref: back})
}

// shiftsTools are the bulk tools of a selected unit's week (the Shifts page): drawn only when the member may plan the
// unit and the panel has the bulk service. The template list is read here; a read that fails closes Apply and says so.
func (a *AdminAuth) shiftsTools(r *http.Request, id httpx.AdminIdentity, scope permission.View, unit shifts.GridUnit, g shifts.Grid, canPlan, branch bool) pages.ShiftsTools {
	if a.shiftBulk == nil || !canPlan {
		return pages.ShiftsTools{}
	}
	t := pages.ShiftsTools{
		Show: true, Unit: unit.ID().String(), Location: unit.LocationID.String(),
		Week: g.Week.Monday().String(), NextWeek: g.Week.Next().Monday().String(),
		WeekRange: dayMonth(g.Week.Monday()) + " — " + dayMonth(g.Week.Sunday()),
		NextRange: dayMonth(g.Week.Next().Monday()) + " — " + dayMonth(g.Week.Next().Sunday()),
		CopyHref:  shiftsCopyHref, SaveHref: shiftsTemplatesHref, ApplyHref: shiftsTemplateApplyHref, DeleteHref: shiftsTemplateDeleteHref,
		Locked: g.Locked, NextLocked: g.NextLocked, Branch: branch,
	}
	if unit.DepartmentID != nil {
		t.Department = unit.DepartmentID.String()
	}
	list, err := a.shiftBulk.Templates(r.Context(), id.TenantID(), scope, unit.Unit)
	if err != nil {
		a.log.Error("panel: could not read the shift templates", "err", err)
		t.TemplatesFailed = true
		return t
	}
	for _, tm := range list {
		t.Templates = append(t.Templates, pages.ShiftsTemplateOption{
			ID: tm.ID.String(), Name: tm.Name,
			Slots:  plural(tm.Worked, "shift", "shifts") + " · " + plural(tm.Labels, "day label", "day labels"),
			Source: "from " + dayMonth(tm.Source.Monday()) + " — " + dayMonth(tm.Source.Sunday()),
		})
	}
	return t
}
