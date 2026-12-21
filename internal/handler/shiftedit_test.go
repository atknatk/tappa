package handler

// shiftedit_test.go -- the Shifts page's editing half (M17-17): the scripts and the policy in each state of the page,
// the cell's editor fragment (the day types, their reasons and badges, the other units), the cover search's three
// fields and its states, and the scope's one answer.

import (
	"context"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/leave"
	"github.com/atknatk/tappa/internal/domain/leaverules"
	"github.com/atknatk/tappa/internal/domain/shiftplan"
	"github.com/atknatk/tappa/internal/domain/shifts"
	"github.com/atknatk/tappa/internal/domain/workweek"
)

// fakeShiftEditor answers the editor and the search and records what it was asked.
type fakeShiftEditor struct {
	mu        sync.Mutex
	editor    shifts.Editor
	err       error
	people    []shifts.CoverPerson
	searchErr error
	queries   []shifts.EditorQuery
	searches  []string
	// searchedAt is each search's unit and week.
	searchedAt []coverAsked
}

type coverAsked struct {
	unit shifts.Unit
	week workweek.Week
}

func (f *fakeShiftEditor) Editor(_ context.Context, q shifts.EditorQuery, _ shifts.GridUnit) (shifts.Editor, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queries = append(f.queries, q)
	return f.editor, f.err
}

func (f *fakeShiftEditor) CoverSearch(_ context.Context, _ uuid.UUID, u shifts.Unit, wk workweek.Week, query string) ([]shifts.CoverPerson, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.searches = append(f.searches, query)
	f.searchedAt = append(f.searchedAt, coverAsked{unit: u, week: wk})
	return f.people, f.searchErr
}

// fakeShiftLeave answers the editor's leave half and records what it was asked.
type fakeShiftLeave struct {
	mu      sync.Mutex
	got     leave.EditorLeave
	err     error
	queries []leave.EditorQuery
}

func (f *fakeShiftLeave) EditorLeave(_ context.Context, _ leave.Actor, q leave.EditorQuery) (leave.EditorLeave, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queries = append(f.queries, q)
	return f.got, f.err
}

var editorMonday = workweek.WeekOf(gridToday).Monday()

func newShiftEditor() *fakeShiftEditor {
	e := shifts.Editor{EmployeeID: gridPerson, Name: "Maria Borg"}
	for i, d := range workweek.WeekOf(gridToday).Days() {
		e.Days[i] = d
	}
	e.Shifts[1] = []shiftplan.Shift{{Start: 9 * 60, End: 13 * 60}, {Start: 14 * 60, End: 18 * 60}}
	e.Others = []shifts.OtherShift{{Day: editorMonday.AddDays(3), Venue: "Sliema", Shift: shiftplan.Shift{Start: 10 * 60, End: 18 * 60}}}
	return &fakeShiftEditor{editor: e, people: []shifts.CoverPerson{
		{ID: gridGuest, Name: "Joe Camilleri", Code: "E-116", Department: "Bar"},
	}}
}

// newShiftLeave is a full-time person as head office reads them: Day Off and Unpaid closed, the annual badge 3/14.
func newShiftLeave() *fakeShiftLeave {
	d := leave.DayTypes{Markable: true, WeeklyOffCap: 2, WeeklyOffs: []workweek.Date{editorMonday.AddDays(4)},
		Annual: leaverules.Badge{Shown: true, Used: 3, Of: 14, Tone: leaverules.Neutral},
		Sick:   leaverules.Badge{Shown: true, Used: 16, Of: 51, FullUsed: 15, HalfUsed: 1, HalfPay: true, Tone: leaverules.Amber}}
	for _, c := range leaverules.Codes() {
		t := leave.DayType{Code: c, Open: true}
		switch c {
		case leaverules.DayOff:
			t = leave.DayType{Code: c, Reason: leaverules.ReasonNoDayOffForFullTime}
		case leaverules.Unpaid:
			t = leave.DayType{Code: c, Reason: leaverules.ReasonUnpaidLocked}
		}
		d.Types = append(d.Types, t)
	}
	return &fakeShiftLeave{got: leave.EditorLeave{DayTypes: d,
		Others: []leave.OtherLabel{{Day: editorMonday.AddDays(2), Venue: "Sliema"}}}}
}

func editorURL(unit uuid.UUID, day workweek.Date) string {
	return shiftsEditorURL(unit, workweek.WeekOf(gridToday), gridPerson, day)
}

func coverURL(unit uuid.UUID, q string) string {
	return shiftsCoverURL(unit, workweek.WeekOf(gridToday)) + "&" + url.Values{"q": {q}}.Encode()
}

var scriptSrcRE = regexp.MustCompile(`<script\b[^>]*\bsrc="([^"]*)"`)

// TestShiftsPage_ScriptsAndPolicyAgree: the page loads htmx and its own script, both from /static, under the scripted
// policy only in an open week with the editor; a locked week, a page without the editor and a page with no unit load
// nothing and keep the unwidened policy. CLAUDE.md §9: no framework, no third party.
func TestShiftsPage_ScriptsAndPolicyAgree(t *testing.T) {
	locked := newGrid()
	locked.grid.Locked = true
	tests := []struct {
		name    string
		grid    *fakeShiftGrid
		editor  bool
		path    string
		scripts []string
	}{
		{"an open week with the editor", newGrid(), true, gridURL(gridVenue, ""), []string{"/static/vendor/htmx.min.js", "/static/js/shifts.js"}},
		{"a locked week", locked, true, gridURL(gridVenue, ""), nil},
		{"no editor wired", newGrid(), false, gridURL(gridVenue, ""), nil},
		{"no unit selected", newGrid(), true, shiftsHref, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var more []AdminAuthOption
			if tt.editor {
				more = append(more, ShiftEditor(newShiftEditor()), ShiftLeave(newShiftLeave()))
			}
			b := shiftsBrowser(t, "owner", ownerScope(), tt.grid, nil, nil, more...)
			rec := b.do(http.MethodGet, tt.path, nil)
			if rec.Code != http.StatusOK {
				t.Fatalf("status %d", rec.Code)
			}
			body := htmlOf(t, rec)
			var srcs []string
			for _, m := range scriptSrcRE.FindAllStringSubmatch(body, -1) {
				srcs = append(srcs, m[1])
			}
			if n := strings.Count(strings.ToLower(body), "<script"); n != len(srcs) {
				t.Errorf("%d script tags, %d with a src: an inline script would need 'unsafe-inline'", n, len(srcs))
			}
			if len(srcs) != len(tt.scripts) {
				t.Fatalf("scripts %v, want %v", srcs, tt.scripts)
			}
			for i, want := range tt.scripts {
				if !strings.HasPrefix(srcs[i], want) {
					t.Errorf("script %d is %q, want %s", i, srcs[i], want)
				}
			}
			csp := rec.Header().Get("Content-Security-Policy")
			scripted := len(tt.scripts) > 0
			if strings.Contains(csp, "script-src 'self'") != scripted || strings.Contains(csp, "connect-src 'self'") != scripted {
				t.Errorf("CSP %q for a page that loads scripts: %v", csp, scripted)
			}
			for _, never := range []string{"unsafe-inline", "unsafe-eval", "http:", "https:"} {
				if strings.Contains(csp, never) {
					t.Errorf("CSP %q allows %s", csp, never)
				}
			}
		})
	}
}

// TestShiftsPage_TheEditingHalf: an open week's cell fetches its editor and Add Employee opens the cover dialog; a
// locked week draws Add Employee closed with its reason and no cell fetches anything.
func TestShiftsPage_TheEditingHalf(t *testing.T) {
	b := shiftsBrowser(t, "owner", ownerScope(), newGrid(), nil, nil, ShiftEditor(newShiftEditor()), ShiftLeave(newShiftLeave()))
	body := htmlOf(t, b.do(http.MethodGet, gridURL(gridVenue, ""), nil))
	if n := strings.Count(body, `hx-get="`+shiftsEditorHref+"?"); n != 14 {
		t.Errorf("%d cells fetch an editor, want the 14 open cells", n)
	}
	for _, want := range []string{`data-shift-open-cover`, `<dialog id="shift-edit"`, `<dialog id="shift-cover"`,
		`id="shift-board"`, `hx-target="#shift-edit-body"`, `data-no-employee="` + shiftEditNoEmployee + `"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the open week lacks %s", want)
		}
	}

	locked := newGrid()
	locked.grid.Locked = true
	lb := shiftsBrowser(t, "owner", ownerScope(), locked, nil, nil, ShiftEditor(newShiftEditor()), ShiftLeave(newShiftLeave()))
	lbody := htmlOf(t, lb.do(http.MethodGet, gridURL(gridVenue, ""), nil))
	if strings.Contains(lbody, "hx-get=") || strings.Contains(lbody, "<dialog") || strings.Contains(lbody, "data-shift-open-cover") {
		t.Error("a locked week fetches an editor or draws a dialog")
	}
	if !strings.Contains(lbody, `disabled title="`+html.EscapeString(shiftEditLocked)+`" aria-describedby="shift-cover-locked">Add Employee</button>`) {
		t.Error("a locked week does not draw Add Employee closed with its reason")
	}
}

// TestShiftEditor_TheFragment: the title, the day's own rows, the clicked day ticked, the six types with a closed
// one's reason tied to it, the counters, the half-pay warning (head office's) and the other units' lines -- a label
// outside the view as "Day marked".
func TestShiftEditor_TheFragment(t *testing.T) {
	e, l := newShiftEditor(), newShiftLeave()
	b := shiftsBrowser(t, "owner", ownerScope(), newGrid(), nil, nil, ShiftEditor(e), ShiftLeave(l))
	tue := editorMonday.AddDays(1)
	rec := b.do(http.MethodGet, editorURL(gridVenue, tue), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	body := htmlOf(t, rec)
	for _, want := range []string{
		"Edit Shift — Maria Borg",
		`value="09:00"`, `value="13:00"`, `value="14:00"`, `value="18:00"`,
		`value="` + tue.String() + `" checked`,
		`data-shift-type="day_off"`, `title="` + html.EscapeString(leaveGateSentences[leaverules.ReasonNoDayOffForFullTime]) + `"`,
		`aria-describedby="shift-type-why-day_off"`, `id="shift-type-why-day_off"`,
		">3/14", ">16/51", shiftEditHalfPay,
		"Also scheduled at other branches this week", "10:00 - 18:00", "Day marked",
		`data-weekly-offs="` + editorMonday.AddDays(4).String() + `"`, `data-weekly-off-cap="2"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the editor lacks %q", want)
		}
	}
	if n := strings.Count(body, "data-shift-type="); n != 6 {
		t.Errorf("%d day types, want six", n)
	}
	if n := strings.Count(body, " disabled"); n != 2 {
		t.Errorf("%d closed controls, want Day Off and Unpaid", n)
	}
	week := workweek.WeekOf(gridToday)
	if len(e.queries) != 1 || e.queries[0].EmployeeID != gridPerson || e.queries[0].Unit.LocationID != gridVenue ||
		e.queries[0].Week != week {
		t.Errorf("the editor was asked %+v, want the person, the unit and the week of %v", e.queries, week)
	}
	if len(l.queries) != 1 || l.queries[0].EmployeeID != gridPerson || l.queries[0].Day != tue ||
		l.queries[0].Unit.LocationID != gridVenue || l.queries[0].Side != leaverules.Planning {
		t.Errorf("the leave half was asked %+v, want the person, the clicked day, the unit and Planning", l.queries)
	}

	// An unplanned day opens with one 08:00 -> 16:00 row.
	wed := htmlOf(t, b.do(http.MethodGet, editorURL(gridVenue, editorMonday.AddDays(2)), nil))
	if strings.Count(wed, `value="08:00"`) != 2 || strings.Contains(wed, `value="09:00"`) {
		t.Error("an unplanned day does not open with the 08:00 -> 16:00 row (and the template's)")
	}
}

// TestShiftEditor_TheDaysLabel: a day labelled in this unit opens on its type -- pressed, the note, no time row.
func TestShiftEditor_TheDaysLabel(t *testing.T) {
	l := newShiftLeave()
	l.got.Current = leaverules.WeeklyOff
	l.got.Active = leaverules.WeeklyOff
	b := shiftsBrowser(t, "owner", ownerScope(), newGrid(), nil, nil, ShiftEditor(newShiftEditor()), ShiftLeave(l))
	body := htmlOf(t, b.do(http.MethodGet, editorURL(gridVenue, editorMonday.AddDays(1)), nil))
	if !strings.Contains(body, `data-shift-type="weekly_off" data-word="Weekly Off" aria-pressed="true"`) ||
		!strings.Contains(body, `name="label" value="weekly_off"`) || !strings.Contains(body, "This day is marked as") {
		t.Error("the labelled day does not open on its type")
	}
	if strings.Contains(body, `value="09:00"`) {
		t.Error("the labelled day draws the unit's slices as rows")
	}
}

// TestShiftEditor_ACoverIsNotTheReadersToMark: six closed buttons, one sentence, no counter.
func TestShiftEditor_ACoverIsNotTheReadersToMark(t *testing.T) {
	l := &fakeShiftLeave{got: leave.EditorLeave{DayTypes: leave.DayTypes{}}}
	for _, c := range leaverules.Codes() {
		l.got.Types = append(l.got.Types, leave.DayType{Code: c})
	}
	b := shiftsBrowser(t, "manager", branchScope(gridVenue), newGrid(), nil, nil, ShiftEditor(newShiftEditor()), ShiftLeave(l))
	body := htmlOf(t, b.do(http.MethodGet, editorURL(gridVenue, editorMonday), nil))
	if n := strings.Count(body, " disabled"); n != 6 {
		t.Errorf("%d closed controls, want the six types", n)
	}
	if !strings.Contains(body, html.EscapeString(shiftSentenceLabelOutOfView)) || strings.Contains(body, "shift-count") {
		t.Error("a cover's day types: the sentence missing or a counter drawn")
	}
}

// TestShiftEditor_TheScopeAndTheRefusals: a unit outside the scope is the unknown unit's 404, before anything is read;
// a locked week, a person off the grid and a day outside the week answer with their sentence.
func TestShiftEditor_TheScopeAndTheRefusals(t *testing.T) {
	e := newShiftEditor()
	branch := shiftsBrowser(t, "manager", branchScope(gridVenue), newGrid(), nil, nil, ShiftEditor(e), ShiftLeave(newShiftLeave()))
	rec := branch.do(http.MethodGet, editorURL(gridOther, editorMonday), nil)
	if rec.Code != http.StatusNotFound || !strings.Contains(htmlOf(t, rec), shiftSentenceUnknownUnit) || len(e.queries) != 0 {
		t.Errorf("another branch's unit: %d, asked %v; want the unknown unit's 404 and nothing read", rec.Code, e.queries)
	}
	if rec := branch.do(http.MethodGet, editorURL(gridVenue, editorMonday.AddDays(7)), nil); rec.Code != http.StatusBadRequest {
		t.Errorf("a day outside the week: %d, want 400", rec.Code)
	}
	for _, c := range []struct {
		err      error
		status   int
		sentence string
	}{
		{shifts.ErrWeekLocked, http.StatusForbidden, shiftEditLocked},
		{shifts.ErrUnknownPerson, http.StatusNotFound, shiftEditGone},
	} {
		b := shiftsBrowser(t, "owner", ownerScope(), newGrid(), nil, nil, ShiftEditor(&fakeShiftEditor{err: c.err}))
		rec := b.do(http.MethodGet, editorURL(gridVenue, editorMonday), nil)
		if rec.Code != c.status || !strings.Contains(htmlOf(t, rec), html.EscapeString(c.sentence)) {
			t.Errorf("%v: %d, want %d with %q", c.err, rec.Code, c.status, c.sentence)
		}
	}
}

// TestShiftCover_ThreeFieldsAndTheStates: the empty query's hint, a query too long, no match, and the results -- the
// name, the code and the department, nothing else; a unit outside the scope is the 404.
func TestShiftCover_ThreeFieldsAndTheStates(t *testing.T) {
	e := newShiftEditor()
	b := shiftsBrowser(t, "manager", branchScope(gridVenue), newGrid(), nil, nil, ShiftEditor(e))
	if body := htmlOf(t, b.do(http.MethodGet, coverURL(gridVenue, "  "), nil)); !strings.Contains(body, shiftCoverHint) {
		t.Error("an empty query does not answer the hint")
	}
	if rec := b.do(http.MethodGet, coverURL(gridVenue, strings.Repeat("a", 65)), nil); rec.Code != http.StatusBadRequest {
		t.Errorf("a 65-character query: %d, want 400", rec.Code)
	}
	body := htmlOf(t, b.do(http.MethodGet, coverURL(gridVenue, " joe "), nil))
	for _, want := range []string{`data-shift-pick="` + gridGuest.String() + `"`, "Joe Camilleri", "E-116", "Bar", `data-sub="E-116 · Bar"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the result lacks %q", want)
		}
	}
	if len(e.searches) != 1 || e.searches[0] != "joe" {
		t.Errorf("searched %q, want the trimmed query", e.searches)
	}
	if at := e.searchedAt; len(at) != 1 || at[0].unit.LocationID != gridVenue || at[0].week != workweek.WeekOf(gridToday) {
		t.Errorf("searched at %+v, want the unit and the week of the page", at)
	}
	// Three fields and nothing else (HR-REF §1.2.11): no position, e-mail or personal field reaches the answer.
	for _, never := range []string{"@", "mailto", "email", "e-mail", "position", "role", "phone", "address", "birth",
		"passport", "nationality", "gender", "hire", "employment", "/admin/people"} {
		if strings.Contains(strings.ToLower(body), never) {
			t.Errorf("the cover search's answer carries %q", never)
		}
	}
	e.people = nil
	if body := htmlOf(t, b.do(http.MethodGet, coverURL(gridVenue, "zz"), nil)); !strings.Contains(body, `No employees match "zz"`) {
		t.Error("no match is not said")
	}
	if rec := b.do(http.MethodGet, coverURL(gridOther, "joe"), nil); rec.Code != http.StatusNotFound {
		t.Errorf("another branch's unit: %d, want 404", rec.Code)
	}
}

// TestShiftsEditing_TheRoutesAreScopedReads: both routes are in the scope inventory as scoped reads.
func TestShiftsEditing_TheRoutesAreScopedReads(t *testing.T) {
	scopes := routeScopes()
	for _, href := range []string{shiftsEditorHref, shiftsCoverHref} {
		if got := scopes[routeKey(http.MethodGet, href)]; got != scopeScoped {
			t.Errorf("GET %s is %v, want scopeScoped", href, got)
		}
	}
}
