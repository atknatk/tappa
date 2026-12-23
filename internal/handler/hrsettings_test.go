package handler

import (
	"bytes"
	"context"
	"errors"
	"html"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/a-h/templ"
	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/leave"
	"github.com/atknatk/tappa/internal/domain/leaverules"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/web/templates/pages"
)

// fakeHR records every call the screen makes and answers err.
type fakeHR struct {
	mu       sync.Mutex
	page     leave.HRPage
	years    []int
	settings []leaverules.Settings
	types    []leaverules.TypeConfig
	adds     []leave.HolidayCmd
	edits    []leave.HolidayEdit
	removes  []uuid.UUID
	seeds    []int
	err      error
	saved    leave.TypeSaved
	added    int
}

func newFakeHR() *fakeHR {
	return &fakeHR{page: leave.HRPage{
		Config: leave.Config{Types: leaverules.PresetTypes(), Settings: leaverules.PresetSettings()}, Year: 2026,
		Today: workweek.Date{Year: 2026, Month: 6, Day: 15}, Pending: map[leaverules.Code]int{},
	}}
}

func (f *fakeHR) HRPage(_ context.Context, _ leave.Actor, year int) (leave.HRPage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.years = append(f.years, year)
	p := f.page
	if year != 0 {
		p.Year = year
	}
	return p, nil
}

func (f *fakeHR) SaveSettings(_ context.Context, _ leave.Actor, v leaverules.Settings) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.settings = append(f.settings, v)
	return []string{"leave_divisor"}, f.err
}

func (f *fakeHR) SaveLeaveType(_ context.Context, _ leave.Actor, v leaverules.TypeConfig) (leave.TypeSaved, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.types = append(f.types, v)
	return f.saved, f.err
}

func (f *fakeHR) AddHoliday(_ context.Context, _ leave.Actor, c leave.HolidayCmd) (uuid.UUID, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.adds = append(f.adds, c)
	return uuid.New(), f.err
}

func (f *fakeHR) ChangeHoliday(_ context.Context, _ leave.Actor, c leave.HolidayEdit) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.edits = append(f.edits, c)
	return []string{"name"}, f.err
}

func (f *fakeHR) RemoveHoliday(_ context.Context, _ leave.Actor, id uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.removes = append(f.removes, id)
	return f.err
}

func (f *fakeHR) SeedHolidays(_ context.Context, _ leave.Actor, year int) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seeds = append(f.seeds, year)
	return f.added, f.err
}

// writes is how many presses reached the domain.
func (f *fakeHR) writes() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.settings) + len(f.types) + len(f.adds) + len(f.edits) + len(f.removes) + len(f.seeds)
}

func hrPanel(t *testing.T, role string, scope permission.Scope, suspended bool, f *fakeHR) *browser {
	t.Helper()
	var more []AdminAuthOption
	if f != nil {
		more = append(more, HRSettings(f))
	}
	return claimPanelWith(t, leaveAdmins(role, scope, suspended), nil, newFakeLedger(), more...)
}

var hrTestHoliday = uuid.MustParse("6f3c1d2a-0000-4000-8000-00000000d024")

// hrPresses is one well-formed form per press.
func hrPresses() map[string]url.Values {
	return map[string]url.Values{
		hrSettingsSaveHref: {"divisor": {"6"}, "weekly_off_cap": {"2"}, "annual_default": {"14"}, "badge_amber": {"3"},
			"holiday_credit": {"yes"}, "year": {"2026"}},
		hrTypesHref:         {"code": {"sick"}, "active": {"yes"}, "full": {"15"}, "half": {"36"}, "year": {"2026"}},
		hrHolidayAddHref:    {"date": {"2026-04-03"}, "name": {"Good Friday"}, "kind": {"religious"}, "paid": {"yes"}},
		hrHolidayEditHref:   {"holiday": {hrTestHoliday.String()}, "name": {"Good Friday"}, "kind": {"religious"}, "year": {"2026"}},
		hrHolidayRemoveHref: {"holiday": {hrTestHoliday.String()}, "year": {"2026"}},
		hrHolidaySeedHref:   {"year": {"2026"}},
	}
}

// TestHRSettings_TheRoutesAreHeadOffices (choice 1): the page and the six presses are class 1; a branch manager meets
// the gate's 403 and the domain is never asked. CONTROL: head office reaches them.
func TestHRSettings_TheRoutesAreHeadOffices(t *testing.T) {
	if got := panelRouteScopes[routeKey(http.MethodGet, hrSettingsHref)]; got != scopeHeadOffice {
		t.Errorf("GET %s is %s", hrSettingsHref, got)
	}
	if pages.SectionHref(pages.TabHR) != hrSettingsHref {
		t.Errorf("the section's href is %q", pages.SectionHref(pages.TabHR))
	}
	for href := range hrPresses() {
		if got := panelRouteScopes[routeKey(http.MethodPost, href)]; got != scopeHeadOffice {
			t.Errorf("POST %s is %s, want head-office", href, got)
		}
	}
	f := newFakeHR()
	branch := hrPanel(t, "manager", leaveBranchScope, false, f)
	if res := branch.do(http.MethodGet, hrSettingsHref, nil); res.Code != http.StatusForbidden || len(f.years) != 0 {
		t.Errorf("a branch manager's GET: %d after %d read(s)", res.Code, len(f.years))
	}
	for href, form := range hrPresses() {
		if res := branch.do(http.MethodPost, href, form); res.Code != http.StatusForbidden {
			t.Errorf("a branch manager's %s: %d", href, res.Code)
		}
	}
	if f.writes() != 0 {
		t.Errorf("%d branch press(es) reached the domain", f.writes())
	}
	head := hrPanel(t, "manager", leaveHeadScope, false, newFakeHR())
	if res := head.do(http.MethodGet, hrSettingsHref, nil); res.Code != http.StatusOK {
		t.Errorf("CONTROL: head office's GET: %d", res.Code)
	}
}

// TestHRSettings_ASuspendedBusinessIsRefused (ADR 0025 §3): the presses are on mountWriting's main group.
func TestHRSettings_ASuspendedBusinessIsRefused(t *testing.T) {
	for href, form := range hrPresses() {
		f := newFakeHR()
		res := hrPanel(t, "owner", leaveHeadScope, true, f).do(http.MethodPost, href, form)
		if res.Code != http.StatusForbidden || f.writes() != 0 {
			t.Errorf("%s: a suspended business's press answered %d after %d call(s), want 403 and none", href, res.Code, f.writes())
		}
	}
}

// TestHRSettings_ThePressesReachTheDomainParsed: each well-formed press is one call with its values and a 303 back to
// the page with its outcome.
func TestHRSettings_ThePressesReachTheDomainParsed(t *testing.T) {
	f := newFakeHR()
	f.added = 14
	f.saved = leave.TypeSaved{Changed: []string{"requires_approval"}, PendingKept: 3}
	b := hrPanel(t, "owner", leaveHeadScope, false, f)
	want := map[string]string{
		hrSettingsSaveHref: "done=settings", hrTypesHref: "done=type", hrHolidayAddHref: "done=added",
		hrHolidayEditHref: "done=changed", hrHolidayRemoveHref: "done=removed", hrHolidaySeedHref: "done=seeded",
	}
	for href, form := range hrPresses() {
		res := b.do(http.MethodPost, href, form)
		if loc := res.Header().Get("Location"); res.Code != http.StatusSeeOther || !strings.Contains(loc, want[href]) ||
			!strings.Contains(loc, "year=2026") {
			t.Errorf("%s: %d -> %q", href, res.Code, loc)
		}
	}
	if s := f.settings[0]; s != (leaverules.Settings{LeaveDivisor: 6, WeeklyOffCap: 2, AnnualDefaultDays: 14, BadgeAmberDays: 3, HolidayCredit: true}) {
		t.Errorf("the settings: %+v", s)
	}
	if ty := f.types[0]; ty != (leaverules.TypeConfig{Code: leaverules.Sick, Active: true, FullPayDays: 15, HalfPayDays: 36}) {
		t.Errorf("the type: %+v", ty)
	}
	if a := f.adds[0]; a.Date != (workweek.Date{Year: 2026, Month: 4, Day: 3}) || a.Name != "Good Friday" || !a.Paid {
		t.Errorf("the add: %+v", a)
	}
	if e := f.edits[0]; e.ID != hrTestHoliday || e.Paid {
		t.Errorf("the edit: %+v (an absent box is unpaid)", e)
	}
	if len(f.removes) != 1 || len(f.seeds) != 1 || f.seeds[0] != 2026 {
		t.Errorf("remove %v, seed %v", f.removes, f.seeds)
	}
}

// TestHRSettings_TheBoundsAre400 (acceptance): the divisor 0 and 8, the weekly cap 8, a day count 367, a year 1999 and
// 2101 -- 400, the page again with its sentence, and no domain call. A date on the edit is refused too.
func TestHRSettings_TheBoundsAre400(t *testing.T) {
	with := func(href, key, value string) (string, url.Values) {
		form := hrPresses()[href]
		form.Set(key, value)
		return href, form
	}
	cases := []struct {
		name     string
		href     string
		form     url.Values
		sentence string
	}{}
	add := func(name, sentence string, href string, form url.Values) {
		cases = append(cases, struct {
			name     string
			href     string
			form     url.Values
			sentence string
		}{name, href, form, sentence})
	}
	h, fm := with(hrSettingsSaveHref, "divisor", "0")
	add("divisor 0", hrSentenceSettings, h, fm)
	h, fm = with(hrSettingsSaveHref, "divisor", "8")
	add("divisor 8", hrSentenceSettings, h, fm)
	h, fm = with(hrSettingsSaveHref, "weekly_off_cap", "8")
	add("weekly cap 8", hrSentenceSettings, h, fm)
	h, fm = with(hrSettingsSaveHref, "annual_default", "367")
	add("annual 367", hrSentenceSettings, h, fm)
	h, fm = with(hrTypesHref, "full", "367")
	add("sick 367", hrSentenceTypes, h, fm)
	h, fm = with(hrHolidaySeedHref, "year", "1999")
	add("seed 1999", hrSentenceYear, h, fm)
	h, fm = with(hrHolidaySeedHref, "year", "2101")
	add("seed 2101", hrSentenceYear, h, fm)
	h, fm = with(hrHolidayEditHref, "date", "2026-04-04")
	add("a date on the edit", hrSentenceHolidayDate, h, fm)
	h, fm = with(hrHolidayAddHref, "paid", "1")
	add("a box with a value of no form of ours", hrSentenceHoliday, h, fm)
	h, fm = with(hrHolidayRemoveHref, "holiday", "not-an-id")
	add("a removal of an id that does not parse", hrSentenceHolidayUnread, h, fm)
	for _, c := range cases {
		f := newFakeHR()
		res := hrPanel(t, "owner", leaveHeadScope, false, f).do(http.MethodPost, c.href, c.form)
		if res.Code != http.StatusBadRequest || f.writes() != 0 || !strings.Contains(res.Body.String(), html.EscapeString(c.sentence)) {
			t.Errorf("%s: %d after %d call(s)", c.name, res.Code, f.writes())
		}
	}
	if res := hrPanel(t, "owner", leaveHeadScope, false, newFakeHR()).do(http.MethodGet, hrSettingsHref+"?year=2101", nil); res.Code != http.StatusBadRequest {
		t.Errorf("GET year 2101: %d", res.Code)
	}
}

// TestHRSettings_EveryRefusalHasItsStatus: the domain's refusals reach the reader as their status and sentence.
func TestHRSettings_EveryRefusalHasItsStatus(t *testing.T) {
	for _, c := range []struct {
		name   string
		href   string
		err    error
		status int
		say    string
	}{
		{"a taken day", hrHolidayAddHref, leave.ErrHolidayTaken, http.StatusConflict, hrSentenceHolidayTaken},
		{"a removed holiday", hrHolidayEditHref, leave.ErrUnknownHoliday, http.StatusNotFound, hrSentenceNoHoliday},
		{"a removed holiday, removed", hrHolidayRemoveHref, leave.ErrUnknownHoliday, http.StatusNotFound, hrSentenceNoHoliday},
		{"not head office", hrSettingsSaveHref, leave.ErrSettingsHeadOffice, http.StatusForbidden, ""},
		{"an outage", hrHolidaySeedHref, errors.New("boom"), http.StatusInternalServerError, ""},
	} {
		f := newFakeHR()
		f.err = c.err
		res := hrPanel(t, "owner", leaveHeadScope, false, f).do(http.MethodPost, c.href, hrPresses()[c.href])
		if res.Code != c.status || (c.say != "" && !strings.Contains(res.Body.String(), html.EscapeString(c.say))) {
			t.Errorf("%s: %d", c.name, res.Code)
		}
	}
	// A refused add comes back to the year it was pressed on (the form's hidden year), not the date's.
	f := newFakeHR()
	f.err = leave.ErrHolidayTaken
	form := hrPresses()[hrHolidayAddHref]
	form.Set("year", "2027")
	if res := hrPanel(t, "owner", leaveHeadScope, false, f).do(http.MethodPost, hrHolidayAddHref, form); res.Code != http.StatusConflict ||
		len(f.years) != 1 || f.years[0] != 2027 {
		t.Errorf("a refused add: %d, the page read for %v -- want 409 and 2027", res.Code, f.years)
	}

	// An unchanged press is no refusal: the page says nothing changed.
	f = newFakeHR()
	f.err = leave.ErrUnchanged
	if res := hrPanel(t, "owner", leaveHeadScope, false, f).do(http.MethodPost, hrSettingsSaveHref, hrPresses()[hrSettingsSaveHref]); res.Code != http.StatusSeeOther ||
		!strings.Contains(res.Header().Get("Location"), "done=unchanged") {
		t.Errorf("an unchanged save: %d -> %q", res.Code, res.Header().Get("Location"))
	}
}

// TestHRSettings_ThePageSaysWhatTheCardSays (choices 2, 4 and 5): the seed's two outcomes, the pending count and the
// approval note, the undated settings sentence, the re-tier sentence and the credit rule as the box's label.
func TestHRSettings_ThePageSaysWhatTheCardSays(t *testing.T) {
	f := newFakeHR()
	f.page.Pending[leaverules.Annual] = 3
	b := hrPanel(t, "owner", leaveHeadScope, false, f)
	get := func(path string) string {
		t.Helper()
		res := b.do(http.MethodGet, path, nil)
		if res.Code != http.StatusOK {
			t.Fatalf("GET %s: %d", path, res.Code)
		}
		return html.UnescapeString(res.Body.String())
	}
	body := get(hrSettingsHref)
	for _, want := range []string{pages.HRSentenceUndated, pages.HRSentenceRetier, pages.HRSentenceCredit, pages.HRSentenceApprove,
		pages.HRSentencePreset, "3 requests waiting for a decision", "Seed Malta holidays for", "Annual Leave", "Maternity Leave"} {
		if !strings.Contains(body, want) {
			t.Errorf("the page does not say %q", want)
		}
	}
	// The seed's sentence is checked against the year's live list (security round 3): a crafted redirect over an empty
	// list draws nothing; all fourteen Malta dates live draw "All ... already"; "Added k" needs k Malta dates live, and a
	// holiday added by hand on another day does not widen it.
	malta, err := leaverules.MaltaHolidays(2027)
	if err != nil || len(malta) != 14 {
		t.Fatalf("CONTROL: 2027's Malta list: %d, %v", len(malta), err)
	}
	listed := func(n, manual int) []leave.Holiday {
		var out []leave.Holiday
		for _, h := range malta[:n] {
			out = append(out, leave.Holiday{ID: uuid.New(), Date: h.Date, Name: h.Name, Kind: h.Kind, Paid: h.Paid})
		}
		for i := range manual {
			out = append(out, leave.Holiday{ID: uuid.New(), Date: workweek.Date{Year: 2027, Month: 2, Day: 2 + i},
				Name: "Founders Day", Kind: leaverules.HolidayPublic})
		}
		return out
	}
	const all = "All Malta holidays for 2027 are already in the list."
	for _, c := range []struct {
		name         string
		malta, extra int
		query, say   string
	}{
		{"an empty list, n=0", 0, 0, "&n=0", ""},
		{"an empty list, no n", 0, 0, "", ""},
		{"thirteen live and a hand-added day", 13, 1, "&n=0", ""},
		{"all fourteen live", 14, 0, "&n=0", all},
		{"all fourteen live, no n", 14, 0, "", all},
		{"fourteen added", 14, 0, "&n=14", "Added 14 holidays for 2027."},
		{"two live and five by hand", 2, 5, "&n=3", ""},
		{"two live and five by hand, two added", 2, 5, "&n=2", "Added 2 holidays for 2027."},
		{"one added", 1, 0, "&n=1", "Added 1 holiday for 2027."},
		{"one claimed over hand-added days only", 0, 3, "&n=1", ""},
	} {
		f.page.Holidays = listed(c.malta, c.extra)
		body := get(hrSettingsHref + "?year=2027&done=seeded" + c.query)
		if c.say != "" && !strings.Contains(body, c.say) {
			t.Errorf("%s: the page does not say %q", c.name, c.say)
		}
		if c.say == "" && (strings.Contains(body, all) || strings.Contains(body, "Added ")) {
			t.Errorf("%s: a seed sentence is drawn", c.name)
		}
	}
	// M17-38 choice 14: 2051's Malta list holds two entries on one date (Good Friday on Freedom Day), and the seed
	// writes one row per date. Counted by distinct dates, every date live draws "All ... already", "Added k" stops at
	// the distinct count, and one more -- the entry count -- draws nothing.
	dup, err := leaverules.MaltaHolidays(2051)
	if err != nil {
		t.Fatal(err)
	}
	f.page.Holidays = nil
	seen := map[workweek.Date]bool{}
	for _, h := range dup {
		if !seen[h.Date] {
			seen[h.Date] = true
			f.page.Holidays = append(f.page.Holidays, leave.Holiday{ID: uuid.New(), Date: h.Date, Name: h.Name, Kind: h.Kind, Paid: h.Paid})
		}
	}
	if len(dup) != len(seen)+1 {
		t.Fatalf("CONTROL: 2051's Malta list has %d entries on %d dates; want one date twice", len(dup), len(seen))
	}
	const all2051 = "All Malta holidays for 2051 are already in the list."
	if body := get(hrSettingsHref + "?year=2051&done=seeded&n=0"); !strings.Contains(body, all2051) {
		t.Errorf("2051, every date live: the page does not say %q", all2051)
	}
	if want := "Added " + strconv.Itoa(len(seen)) + " holidays for 2051."; !strings.Contains(get(hrSettingsHref+"?year=2051&done=seeded&n="+strconv.Itoa(len(seen))), want) {
		t.Errorf("2051: the page does not say %q", want)
	}
	if body := get(hrSettingsHref + "?year=2051&done=seeded&n=" + strconv.Itoa(len(dup))); strings.Contains(body, "Added ") {
		t.Errorf("2051: a seed count of %d (the entries, not the dates) is drawn", len(dup))
	}
	f.page.Holidays = nil
	// The count is the page's own read (Pending[annual] = 3), never the redirect's: a crafted n draws nothing.
	if !strings.Contains(get(hrSettingsHref+"?done=type&type=annual&kept=yes"), "Annual Leave saved. 3 requests still wait for a decision.") {
		t.Error("the approval switch's sentence")
	}
	if body := get(hrSettingsHref + "?done=type&type=annual&kept=yes&n=99999"); strings.Contains(body, "99999") {
		t.Error("a crafted count in the redirect is drawn")
	}
	if body := get(hrSettingsHref + "?done=type&type=annual"); !strings.Contains(body, "Annual Leave saved.") ||
		strings.Contains(body, "still wait") {
		t.Error("a save that kept nothing pending speaks of waiting requests")
	}
	// The seed's count rides the redirect (it cannot be read back), bounded by the year's Malta list.
	if body := get(hrSettingsHref + "?year=2027&done=seeded&n=15"); strings.Contains(body, "Added 15") {
		t.Error("a seed count above the year's Malta list is drawn")
	}
	f.page.Stored = true
	if strings.Contains(get(hrSettingsHref), pages.HRSentencePreset) {
		t.Error("a business with its own rows is told it sees the preset")
	}
}

// TestHRSettings_TheHolidaysWarnOnTheSwitch (M17-38 choice 12): the holidays section carries the undated sentence only
// while the business is on the parity switch (a paid holiday is then overtime credit); off it, or without the Work
// Hours page, the sentence is the general section's alone.
func TestHRSettings_TheHolidaysWarnOnTheSwitch(t *testing.T) {
	holidays := func(on *bool) string {
		t.Helper()
		more := []AdminAuthOption{HRSettings(newFakeHR())}
		if on != nil {
			more = append(more, WorkHours(WorkHoursDeps{Grid: &fakeWorkHoursGrid{grid: whWeek()}, Units: newGrid(),
				On: func(id uuid.UUID) bool { return *on && id == panelTestTenant }}))
		}
		b := claimPanelWith(t, leaveAdmins("owner", leaveHeadScope, false), nil, newFakeLedger(), more...)
		res := b.do(http.MethodGet, hrSettingsHref, nil)
		if res.Code != http.StatusOK {
			t.Fatalf("GET: %d", res.Code)
		}
		body := html.UnescapeString(res.Body.String())
		start, end := strings.Index(body, `aria-labelledby="hr-holidays"`), strings.Index(body, `aria-labelledby="hr-types"`)
		if start < 0 || end < start {
			t.Fatalf("CONTROL: the holidays section is not found (%d, %d)", start, end)
		}
		if !strings.Contains(body[end:], pages.HRSentenceUndated) {
			t.Fatal("CONTROL: the general section does not carry the undated sentence")
		}
		return body[start:end]
	}
	yes, no := true, false
	if s := holidays(&yes); !strings.Contains(s, pages.HRSentenceUndated) {
		t.Error("on the switch, the holidays section does not carry the undated sentence")
	}
	if s := holidays(&no); strings.Contains(s, pages.HRSentenceUndated) {
		t.Error("off the switch, the holidays section carries the undated sentence")
	}
	if s := holidays(nil); strings.Contains(s, pages.HRSentenceUndated) {
		t.Error("without the Work Hours page, the holidays section carries the undated sentence")
	}
}

// TestHRSettings_WithoutTheServiceNothingIsWritten: no HRSettings option -- the page says so, a press is 503.
func TestHRSettings_WithoutTheServiceNothingIsWritten(t *testing.T) {
	b := hrPanel(t, "owner", leaveHeadScope, false, nil)
	if res := b.do(http.MethodGet, hrSettingsHref, nil); res.Code != http.StatusOK || !strings.Contains(res.Body.String(), hrSentenceNotHere) {
		t.Errorf("GET: %d", res.Code)
	}
	if res := b.do(http.MethodPost, hrSettingsSaveHref, hrPresses()[hrSettingsSaveHref]); res.Code != http.StatusServiceUnavailable {
		t.Errorf("POST: %d", res.Code)
	}
}

// TestPanelChrome_TheHRTabIsTheOnlyDifference (the card's chrome rule, TestPanelChrome_TheShiftsTabIsTheOnlyDifference's
// emsal): a head-office chrome with the HR service differs from one without it by the HR tab's two links -- the side
// nav's footer row and the phone sheet's -- and nothing else; a branch manager's chrome is the same with or without it;
// on the HR page itself the tab is the current one. Without the service every golden stays as it was.
func TestPanelChrome_TheHRTabIsTheOnlyDifference(t *testing.T) {
	render := func(c pages.PanelChrome) string {
		var buf bytes.Buffer
		if err := pages.PanelShell(c).Render(templ.WithChildren(context.Background(), templ.Raw(`<p>body</p>`)), &buf); err != nil {
			t.Fatalf("render: %v", err)
		}
		return buf.String()
	}
	side := regexp.MustCompile(`<a href="/admin/hr" class="tab-link[^"]*"[^>]*>.*?</a>`)
	sheet := regexp.MustCompile(`<li><a href="/admin/hr" class="sheet-link[^"]*"[^>]*>.*?</a></li>`)
	for _, c := range []pages.PanelChrome{
		{FullName: "Maria Borg", Role: "owner", Tab: pages.TabTransactions, Pending: pages.PendingBadge{Known: true, N: 3}},
		{FullName: "Maria Borg", Role: "manager", Tab: pages.TabReview},
		{FullName: "Maria Borg", Role: "owner", Tab: pages.TabAccount, Shifts: true},
		{FullName: "Maria Borg", Role: "owner", Tab: pages.TabHR},
	} {
		off := render(c)
		c.HR = true
		on := render(c)
		if strings.Contains(off, `href="/admin/hr"`) {
			t.Errorf("%s/%s: the chrome without the service links the HR page", c.Role, c.Tab)
		}
		if n := len(side.FindAllString(on, -1)); n != 1 {
			t.Errorf("%s/%s: %d side links to HR settings, want 1", c.Role, c.Tab, n)
		}
		if n := len(sheet.FindAllString(on, -1)); n != 1 {
			t.Errorf("%s/%s: %d sheet links to HR settings, want 1", c.Role, c.Tab, n)
		}
		stripped := sheet.ReplaceAllString(side.ReplaceAllString(on, ""), "")
		if c.Tab != pages.TabHR && stripped != off {
			t.Errorf("%s/%s: the chrome with the service differs from the one without by more than the tab's two links", c.Role, c.Tab)
		}
		if c.Tab == pages.TabHR && !strings.Contains(on, `<a href="/admin/hr" class="tab-link tab-link--current" aria-current="page">`) {
			t.Error("on the HR page the HR tab is not the current one")
		}
	}
	branch := pages.PanelChrome{FullName: "Maria Borg", Role: "manager", BranchManager: true, Tab: pages.TabReview}
	off := render(branch)
	branch.HR = true
	if on := render(branch); on != off || strings.Contains(on, `href="/admin/hr"`) {
		t.Error("a branch manager's chrome changes with the HR service: the tab is head office's")
	}
}

// TestHRSettings_AnUnsavedBusinessSeesThePresetNumbers (acceptance: "a business with no rows sees the preset"): the
// fields carry the preset's numbers -- sick 15 and 36, maternity 98 and 0, the divisor 6, two weekly offs, 14 annual
// days, the badge at 3, the holiday credit on -- and the page says they are the preset.
func TestHRSettings_AnUnsavedBusinessSeesThePresetNumbers(t *testing.T) {
	// No type rows at all: the numbers below are the view's fallback to the preset (leaverules.Types.Config), not the
	// fake's copy of it.
	f := newFakeHR()
	f.page.Config.Types = nil
	res := hrPanel(t, "owner", leaveHeadScope, false, f).do(http.MethodGet, hrSettingsHref, nil)
	if res.Code != http.StatusOK {
		t.Fatalf("GET: %d", res.Code)
	}
	body := res.Body.String()
	for id, value := range map[string]string{
		"hr-full-sick": "15", "hr-half-sick": "36", "hr-full-maternity": "98", "hr-half-maternity": "0",
		"hr-divisor": "6", "hr-cap": "2", "hr-annual": "14", "hr-amber": "3",
	} {
		field := regexp.MustCompile(`<input[^>]*\bid="` + id + `"[^>]*>`).FindString(body)
		if !strings.Contains(field, `value="`+value+`"`) {
			t.Errorf("%s: %q, want value=%q", id, field, value)
		}
	}
	if credit := regexp.MustCompile(`<input[^>]*name="holiday_credit"[^>]*>`).FindString(body); !strings.Contains(credit, "checked") {
		t.Errorf("the holiday credit is not on: %q", credit)
	}
	if !strings.Contains(html.UnescapeString(body), pages.HRSentencePreset) {
		t.Error("the page does not say it shows the preset")
	}
}

// TestHRSettings_TheAddFormCarriesTheViewedYear (second round): the add form posts the year the page shows, so a refused
// add (409, 400) comes back to it -- measured on the rendered page, not on a form the test builds.
func TestHRSettings_TheAddFormCarriesTheViewedYear(t *testing.T) {
	res := hrPanel(t, "owner", leaveHeadScope, false, newFakeHR()).do(http.MethodGet, hrSettingsHref+"?year=2027", nil)
	if res.Code != http.StatusOK {
		t.Fatalf("GET: %d", res.Code)
	}
	add := regexp.MustCompile(`(?s)<form[^>]*action="` + regexp.QuoteMeta(hrHolidayAddHref) + `(\?[^"]*)?"[^>]*>(.*?)</form>`).FindStringSubmatch(res.Body.String())
	if add == nil {
		t.Fatal("no add form on the page")
	}
	if !strings.Contains(add[2], `<input type="hidden" name="year" value="2027">`) {
		t.Errorf("the add form does not carry the viewed year: %s", add[2])
	}
	if !strings.Contains(add[2], `name="date"`) {
		t.Error("CONTROL: the form matched is not the add form")
	}
}

// TestHRSettings_ThePendingCountLeadsToThePendingBlock (M17-24 ↔ M17-25 hand-off): a type's pending count is a link to the
// review page's pending leave block, and the anchor it names is the block's own id (components/leavepending.templ). A
// type with nothing pending draws no link.
func TestHRSettings_ThePendingCountLeadsToThePendingBlock(t *testing.T) {
	f := newFakeHR()
	f.page.Pending[leaverules.Annual] = 3
	res := hrPanel(t, "owner", leaveHeadScope, false, f).do(http.MethodGet, hrSettingsHref, nil)
	if res.Code != http.StatusOK {
		t.Fatalf("GET: %d", res.Code)
	}
	links := regexp.MustCompile(`<a href="([^"]*)"[^>]*>([^<]*requests? waiting for a decision)</a>`).FindAllStringSubmatch(res.Body.String(), -1)
	if len(links) != 1 || links[0][1] != reviewHref+"#leave-pending" || links[0][2] != "3 requests waiting for a decision" {
		t.Errorf("the pending count's links: %q, want one to %s#leave-pending", links, reviewHref)
	}
	src, err := os.ReadFile(filepath.Join("..", "..", "web", "templates", "components", "leavepending.templ"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(src), `id="leave-pending"`) {
		t.Error(`the pending leave block carries no id="leave-pending": the HR page's link leads nowhere`)
	}
}
