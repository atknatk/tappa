package handler

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/domain/leave"
	"github.com/atknatk/tappa/internal/domain/leaverules"
	"github.com/atknatk/tappa/internal/domain/shifts"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
)

// fakeBulk records the bulk presses and answers err (or res / saved).
type fakeBulk struct {
	mu      sync.Mutex
	copies  []shifts.CopyWeek
	applies []shifts.ApplyTemplate
	saves   []shifts.SaveTemplate
	deletes []uuid.UUID
	res     shifts.BulkResult
	saved   shifts.TemplateSaved
	list    []shifts.Template
	err     error
}

func (f *fakeBulk) CopyWeek(_ context.Context, _ shifts.Actor, cmd shifts.CopyWeek) (shifts.BulkResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.copies = append(f.copies, cmd)
	return f.res, f.err
}

func (f *fakeBulk) ApplyTemplate(_ context.Context, _ shifts.Actor, cmd shifts.ApplyTemplate) (shifts.BulkResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.applies = append(f.applies, cmd)
	return f.res, f.err
}

func (f *fakeBulk) SaveTemplate(_ context.Context, _ shifts.Actor, cmd shifts.SaveTemplate) (shifts.TemplateSaved, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.saves = append(f.saves, cmd)
	return f.saved, f.err
}

func (f *fakeBulk) DeleteTemplate(_ context.Context, _ shifts.Actor, id uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deletes = append(f.deletes, id)
	return f.err
}

func (f *fakeBulk) Templates(context.Context, uuid.UUID, permission.View, shifts.Unit) ([]shifts.Template, error) {
	return f.list, nil
}

func (f *fakeBulk) n() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.copies) + len(f.applies) + len(f.saves) + len(f.deletes)
}

func bulkPanel(t *testing.T, role string, suspended bool, f *fakeBulk) *browser {
	t.Helper()
	var more []AdminAuthOption
	if f != nil {
		more = append(more, ShiftBulk(f))
	}
	return claimPanelWith(t, claimAdmins(role, suspended), nil, newFakeLedger(), more...)
}

var shiftTestTemplate = uuid.MustParse("6f3c1d2a-0000-4000-8000-00000000f015")

func copyForm() url.Values {
	return url.Values{
		"unit": {shiftTestDept.String()}, "location": {shiftTestVenue.String()}, "department": {shiftTestDept.String()},
		"source": {"2026-06-15"}, "target": {"2026-06-22"},
	}
}

func applyForm() url.Values {
	return url.Values{"unit": {shiftTestDept.String()}, "template": {shiftTestTemplate.String()}, "week": {"2026-06-24"}}
}

// TestShiftBulk_ThePressesReachTheDomainParsed: each press is one call with the form's unit, weeks (by any date of
// them), template and mode; the answer is the result page with the counts.
func TestShiftBulk_ThePressesReachTheDomainParsed(t *testing.T) {
	f := &fakeBulk{res: shifts.BulkResult{Created: 2, Skipped: 1}}
	form := copyForm()
	form.Set("mode", "skip")
	res := bulkPanel(t, "manager", false, f).do(http.MethodPost, shiftsCopyHref, form)
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "2 created, 1 skipped") || len(f.copies) != 1 {
		t.Fatalf("the copy answered %d with %d call(s): %s", res.Code, f.n(), res.Body.String())
	}
	c := f.copies[0]
	if c.LocationID != shiftTestVenue || c.DepartmentID == nil || *c.DepartmentID != shiftTestDept || c.Mode != shifts.ModeSkip ||
		c.Source.Monday() != (workweek.Date{Year: 2026, Month: 6, Day: 15}) || c.Target.Monday() != (workweek.Date{Year: 2026, Month: 6, Day: 22}) {
		t.Errorf("the copy carries %+v", c)
	}

	res = bulkPanel(t, "owner", false, f).do(http.MethodPost, shiftsTemplateApplyHref, applyForm())
	if res.Code != http.StatusOK || len(f.applies) != 1 || f.applies[0].TemplateID != shiftTestTemplate ||
		f.applies[0].Target.Monday() != (workweek.Date{Year: 2026, Month: 6, Day: 22}) || f.applies[0].Mode != shifts.ModeCheck {
		t.Errorf("the application answered %d: %+v", res.Code, f.applies)
	}

	f.saved = shifts.TemplateSaved{ID: uuid.New(), Worked: 3, Labels: 1}
	save := copyForm()
	save.Set("week", "2026-06-15")
	save.Set("name", "Weekend peak")
	res = bulkPanel(t, "owner", false, f).do(http.MethodPost, shiftsTemplatesHref, save)
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), shiftBulkSentenceSaved) || len(f.saves) != 1 || f.saves[0].Name != "Weekend peak" {
		t.Errorf("the save answered %d: %+v", res.Code, f.saves)
	}

	res = bulkPanel(t, "owner", false, f).do(http.MethodPost, shiftsTemplateDeleteHref, applyForm())
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), shiftBulkSentenceDeleted) || len(f.deletes) != 1 || f.deletes[0] != shiftTestTemplate {
		t.Errorf("the deletion answered %d: %v", res.Code, f.deletes)
	}

	f.res = shifts.BulkResult{}
	if res := bulkPanel(t, "owner", false, f).do(http.MethodPost, shiftsCopyHref, copyForm()); !strings.Contains(res.Body.String(), shiftBulkSentenceNothing) {
		t.Errorf("a copy that touched nothing: %s", res.Body.String())
	}
}

// TestShiftBulk_TheBoundaryIsAnsweredBeforeTheDomain: a press without its unit, a week, a template or with a mode of
// none of the three is 400 and never reaches the domain.
func TestShiftBulk_TheBoundaryIsAnsweredBeforeTheDomain(t *testing.T) {
	for _, c := range []struct {
		name string
		href string
		form url.Values
	}{
		{"copy: no venue", shiftsCopyHref, func() url.Values { v := copyForm(); v.Del("location"); return v }()},
		{"copy: no target", shiftsCopyHref, func() url.Values { v := copyForm(); v.Del("target"); return v }()},
		{"copy: a mode of none", shiftsCopyHref, func() url.Values { v := copyForm(); v.Set("mode", "merge"); return v }()},
		{"apply: no template", shiftsTemplateApplyHref, func() url.Values { v := applyForm(); v.Del("template"); return v }()},
		{"apply: no week", shiftsTemplateApplyHref, func() url.Values { v := applyForm(); v.Set("week", "June"); return v }()},
		{"save: no week", shiftsTemplatesHref, copyForm()},
		{"delete: no template", shiftsTemplateDeleteHref, url.Values{"template": {"nope"}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := &fakeBulk{}
			res := bulkPanel(t, "owner", false, f).do(http.MethodPost, c.href, c.form)
			if res.Code != http.StatusBadRequest || f.n() != 0 {
				t.Errorf("answered %d with %d call(s): %s", res.Code, f.n(), res.Body.String())
			}
		})
	}
}

// TestShiftBulk_CheckModesConflictsOfferOverwriteAndSkip (PAGES §A.14/11): check's conflicts are 409 listing the days
// and the people, with two forms sending the same press again -- one with mode=overwrite, one with mode=skip.
func TestShiftBulk_CheckModesConflictsOfferOverwriteAndSkip(t *testing.T) {
	f := &fakeBulk{err: &shifts.ConflictError{Conflicts: []shifts.Conflict{
		{Date: workweek.Date{Year: 2026, Month: 6, Day: 23}, People: []string{"Ada Byron", "Grace Hopper"}},
	}}}
	res := bulkPanel(t, "owner", false, f).do(http.MethodPost, shiftsCopyHref, copyForm())
	body := res.Body.String()
	if res.Code != http.StatusConflict {
		t.Fatalf("check's conflict answered %d: %s", res.Code, body)
	}
	for _, want := range []string{"Tue 23 Jun", "Ada Byron, Grace Hopper", "Overwrite", "Skip these days",
		`name="mode" value="overwrite"`, `name="mode" value="skip"`, `name="target" value="2026-06-22"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the conflict page lacks %q", want)
		}
	}
}

// TestShiftBulk_EveryRefusalHasItsStatusAndSentence: the bulk refusals, and a person's refusal inside the bulk write
// (the editor's own sentence after the person's name and the date).
func TestShiftBulk_EveryRefusalHasItsStatusAndSentence(t *testing.T) {
	day := workweek.Date{Year: 2026, Month: 6, Day: 25}
	for _, c := range []struct {
		name     string
		href     string
		form     url.Values
		err      error
		status   int
		sentence string
	}{
		{"an empty week", shiftsCopyHref, copyForm(), shifts.ErrEmptySource, http.StatusBadRequest, shiftBulkSentenceEmptyWeek},
		{"an empty template", shiftsTemplateApplyHref, applyForm(), shifts.ErrEmptySource, http.StatusBadRequest, shiftBulkSentenceEmptyApply},
		{"no such template", shiftsTemplateApplyHref, applyForm(), shifts.ErrUnknownTemplate, http.StatusNotFound, shiftBulkSentenceNoTemplate},
		{"a deleted template", shiftsTemplateDeleteHref, applyForm(), shifts.ErrUnknownTemplate, http.StatusNotFound, shiftBulkSentenceNoTemplate},
		{"a taken name", shiftsTemplatesHref, func() url.Values { v := copyForm(); v.Set("week", "2026-06-15"); return v }(),
			shifts.ErrTemplateNameTaken, http.StatusConflict, shiftBulkSentenceNameTaken},
		{"a bad name", shiftsTemplatesHref, func() url.Values { v := copyForm(); v.Set("week", "2026-06-15"); return v }(),
			shifts.ErrTemplateName, http.StatusBadRequest, shiftBulkSentenceName},
		{"no unit", shiftsCopyHref, copyForm(), shifts.ErrUnknownUnit, http.StatusNotFound, ""},
		{"a locked week", shiftsCopyHref, copyForm(), &shifts.WeekLockedError{Week: workweek.WeekOf(day)}, http.StatusForbidden, ""},
		{"a person's clash", shiftsCopyHref, copyForm(),
			&shifts.BulkError{Employee: "Ada Byron", Date: day, Err: &shifts.ClashError{Date: day, Venue: "Sliema"}}, http.StatusConflict, "Ada Byron, Thu 25 Jun:"},
	} {
		t.Run(c.name, func(t *testing.T) {
			res := bulkPanel(t, "owner", false, &fakeBulk{err: c.err}).do(http.MethodPost, c.href, c.form)
			if res.Code != c.status || !strings.Contains(res.Body.String(), c.sentence) {
				t.Errorf("answered %d, want %d with %q: %s", res.Code, c.status, c.sentence, res.Body.String())
			}
		})
	}
}

// TestShiftBulk_TheLabelSentences (M17-23 hand-over 8): a save that dropped labels says the rest-only sentence; a
// result whose labels were withheld says the fixed sentence -- never with a count.
func TestShiftBulk_TheLabelSentences(t *testing.T) {
	if shiftBulkSentenceRestOnly != "Templates keep Weekly Off and Day Off only; other day labels were not saved." ||
		shiftBulkSentenceWithheld != "Day labels are copied only for people whose home is in your branches." {
		t.Fatal("the card's two sentences drifted")
	}
	save := copyForm()
	save.Set("week", "2026-06-15")
	save.Set("name", "x")
	f := &fakeBulk{saved: shifts.TemplateSaved{Worked: 1, LabelsSkipped: 2, LabelsWithheld: true}}
	body := bulkPanel(t, "owner", false, f).do(http.MethodPost, shiftsTemplatesHref, save).Body.String()
	for _, want := range []string{"other day labels were not saved", "whose home is in your branches"} {
		if !strings.Contains(body, want) {
			t.Errorf("the save's page lacks %q", want)
		}
	}
	f = &fakeBulk{res: shifts.BulkResult{Created: 1, LabelsWithheld: true}}
	body = bulkPanel(t, "manager", false, f).do(http.MethodPost, shiftsCopyHref, copyForm()).Body.String()
	if !strings.Contains(body, "whose home is in your branches") {
		t.Errorf("the copy's page lacks the withheld sentence: %s", body)
	}
}

// TestShiftBulk_SuspendedAndUnavailable: a suspended business's press is refused before the domain; without the
// ShiftBulk option every press is 503 and writes nothing.
func TestShiftBulk_SuspendedAndUnavailable(t *testing.T) {
	for _, href := range []string{shiftsCopyHref, shiftsTemplatesHref, shiftsTemplateApplyHref, shiftsTemplateDeleteHref} {
		f := &fakeBulk{}
		if res := bulkPanel(t, "owner", true, f).do(http.MethodPost, href, applyForm()); res.Code != http.StatusForbidden || f.n() != 0 {
			t.Errorf("suspended %s answered %d after %d call(s)", href, res.Code, f.n())
		}
		if res := bulkPanel(t, "owner", false, nil).do(http.MethodPost, href, applyForm()); res.Code != http.StatusServiceUnavailable ||
			!strings.Contains(res.Body.String(), shiftBulkSentenceUnavailable) {
			t.Errorf("without the service %s answered %d", href, res.Code)
		}
	}
}

// TestShiftBulk_TheRoutesAreScoped: the four POSTs are the inventory's scoped class (the domain checks the unit inside
// the write).
func TestShiftBulk_TheRoutesAreScoped(t *testing.T) {
	for _, href := range []string{shiftsCopyHref, shiftsTemplatesHref, shiftsTemplateApplyHref, shiftsTemplateDeleteHref} {
		if got := panelRouteScopes[routeKey(http.MethodPost, href)]; got != scopeScoped {
			t.Errorf("POST %s is %s, want scoped", href, got)
		}
	}
}

// TestShiftBulk_TheLogCarriesNoNameNoLabelNoSentence (M17-20's log rule): a refused person's name, a leave type and a
// template's name never reach the log.
func TestShiftBulk_TheLogCarriesNoNameNoLabelNoSentence(t *testing.T) {
	day := workweek.Date{Year: 2026, Month: 6, Day: 25}
	for _, c := range []struct {
		href   string
		form   url.Values
		bulk   *fakeBulk
		hidden []string
	}{
		{shiftsCopyHref, copyForm(), &fakeBulk{err: &shifts.BulkError{Employee: "Zelda Quinn", Date: day,
			Err: &leave.GateError{Reason: leaverules.ReasonSickLimit}}}, []string{"zelda", "sick", "limit"}},
		{shiftsCopyHref, copyForm(), &fakeBulk{err: &shifts.ConflictError{Conflicts: []shifts.Conflict{{Date: day, People: []string{"Zelda Quinn"}}}}},
			[]string{"zelda"}},
		{shiftsTemplatesHref, func() url.Values {
			v := copyForm()
			v.Set("week", "2026-06-15")
			v.Set("name", "Secret Roster")
			return v
		}(),
			&fakeBulk{saved: shifts.TemplateSaved{ID: uuid.New(), Worked: 1}}, []string{"secret"}},
	} {
		var buf bytes.Buffer
		h, err := NewAdminAuth(claimAdmins("owner", false), &fakeTrail{}, newFakeLedger(), newFakeLedger(), &fakeReviewer{}, &fakeStaff{},
			&fakeInviter{}, &fakeVenues{}, &fakePlaques{}, &fakeRecorder{}, newFakeRules(), newFakeScribe(), newFakeBooks(), newFakeAccount(),
			newFakeBrands(), newFakeBrandWriter(), nil, &fakeNotices{}, adminTestConfig(), slog.New(slog.NewTextHandler(&buf, nil)),
			ShiftBulk(c.bulk))
		if err != nil {
			t.Fatalf("NewAdminAuth: %v", err)
		}
		r := chi.NewRouter()
		h.Mount(r)
		registerPanel(r, h)
		b := newBrowser(t, r)
		b.cookies[adminauth.CookieName] = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
		res := b.do(http.MethodPost, c.href, c.form)
		if res.Code >= http.StatusInternalServerError {
			t.Fatalf("PREMISE: answered %d: %s", res.Code, res.Body.String())
		}
		out := strings.ToLower(buf.String())
		if !strings.Contains(out, "shift") {
			t.Fatalf("PREMISE: no bulk line: %s", out)
		}
		for _, h := range c.hidden {
			if strings.Contains(out, h) {
				t.Errorf("the log carries %q: %s", h, out)
			}
		}
	}
}

// TestShiftBulk_TheToolsOnThePage (PAGES §A.3, §A.14/2): a member who may plan the unit sees Copy to next, Save
// template and Apply template with the unit's templates; a closed tool says why in words beside it (next week locked:
// Copy to next; this week locked: Apply); without the option no tool is drawn.
func TestShiftBulk_TheToolsOnThePage(t *testing.T) {
	bulk := &fakeBulk{list: []shifts.Template{{ID: shiftTestTemplate, Name: "Weekend peak", Source: workweek.WeekOf(gridToday), Worked: 5, Labels: 2}}}
	grid := newGrid()
	body := shiftsBrowser(t, "owner", ownerScope(), grid, nil, nil, ShiftBulk(bulk)).do(http.MethodGet, gridURL(gridVenue, ""), nil).Body.String()
	for _, want := range []string{">Copy to next</button>", ">Save template</summary>", ">Apply template</summary>", "Weekend peak",
		"5 shifts · 2 day labels", `value="` + shiftTestTemplate.String() + `"`, `action="` + shiftsCopyHref} {
		if !strings.Contains(body, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	if strings.Contains(body, "Next week is locked") {
		t.Error("an open next week closes Copy to next")
	}

	// The shown week locked, the next open (the usual Wednesday after the lock): Apply says why, Copy to next and Save
	// template stay open -- the two closures are read from their own weeks.
	grid.grid.Locked, grid.grid.NextLocked = true, false
	body = shiftsBrowser(t, "owner", ownerScope(), grid, nil, nil, ShiftBulk(bulk)).do(http.MethodGet, gridURL(gridVenue, ""), nil).Body.String()
	if !strings.Contains(body, "This week is locked and can no longer be changed.") || strings.Contains(body, "Next week is locked") ||
		!strings.Contains(body, `title="Copy this week&#39;s shifts into next week">Copy to next</button>`) ||
		!strings.Contains(body, ">Save template</button>") || strings.Contains(body, `type="radio" name="template"`) {
		t.Error("a locked week with an open next one: Apply must say why, Copy to next and Save template stay open")
	}

	grid.grid.Locked, grid.grid.NextLocked = true, true
	body = shiftsBrowser(t, "owner", ownerScope(), grid, nil, nil, ShiftBulk(bulk)).do(http.MethodGet, gridURL(gridVenue, ""), nil).Body.String()
	for _, want := range []string{"Next week is locked and can no longer be changed.", "This week is locked and can no longer be changed.", "disabled"} {
		if !strings.Contains(body, want) {
			t.Errorf("the locked page lacks %q", want)
		}
	}

	body = shiftsBrowser(t, "owner", ownerScope(), newGrid(), nil, nil).do(http.MethodGet, gridURL(gridVenue, ""), nil).Body.String()
	if strings.Contains(body, "Copy to next") || strings.Contains(body, "Apply template") {
		t.Error("without the option the tools are drawn")
	}
}
