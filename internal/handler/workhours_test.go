package handler

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/a-h/templ"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/domain/shifts"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/worklock"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/web"
	"github.com/atknatk/tappa/web/templates/pages"
)

// The Work Hours page (M17-34) through the real router, with fakes of the grid reader, the units reader (the Shifts
// page's fake) and the week lock: what the page draws for each shape of answer. No database.

var (
	whPersonA = uuid.MustParse("6f3c1d2a-0000-4000-8000-00000000e034")
	whPersonB = uuid.MustParse("6f3c1d2a-0000-4000-8000-00000000e134")
	whPersonC = uuid.MustParse("6f3c1d2a-0000-4000-8000-00000000e234")
	whGuest   = uuid.MustParse("6f3c1d2a-0000-4000-8000-00000000e334")
	whLate    = uuid.MustParse("6f3c1d2a-0000-4000-8000-00000000e434")
)

// fakeWorkHoursGrid answers the grid read and records what it was asked.
type fakeWorkHoursGrid struct {
	mu      sync.Mutex
	grid    workhours.Grid
	err     error
	queries []workhours.GridQuery
}

func (f *fakeWorkHoursGrid) Grid(_ context.Context, q workhours.GridQuery) (workhours.Grid, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queries = append(f.queries, q)
	g := f.grid
	g.Unit, g.Week = q.Unit, q.Week
	return g, f.err
}

func (f *fakeWorkHoursGrid) asked() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.queries)
}

// fakeWeekLock answers the lock's three calls and records them.
type fakeWeekLock struct {
	mu      sync.Mutex
	open    worklock.Open
	err     error
	locks   []tenant.Unit
	unlocks []tenant.Unit
	pre     int
}

func (f *fakeWeekLock) Lock(_ context.Context, _ worklock.Actor, u tenant.Unit, _ workweek.Week) (worklock.State, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.locks = append(f.locks, u)
	return worklock.State{Locked: true}, f.err
}

func (f *fakeWeekLock) Unlock(_ context.Context, _ worklock.Actor, u tenant.Unit, _ workweek.Week) (worklock.State, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.unlocks = append(f.unlocks, u)
	return worklock.State{}, f.err
}

func (f *fakeWeekLock) PreLock(context.Context, uuid.UUID, tenant.Unit, workweek.Week) (worklock.Open, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pre++
	return f.open, nil
}

// whBrowser is a signed-in panel browser with the Work Hours page wired; on is the parity switch's answer.
func whBrowser(t *testing.T, role string, scope permission.Scope, g *fakeWorkHoursGrid, lock *fakeWeekLock, on bool, more ...AdminAuthOption) *browser {
	t.Helper()
	admins := &fakeAdmins{verify: func() (adminauth.Resolved, error) {
		return adminauth.Resolved{SessionID: panelTestSession, TenantID: panelTestTenant, AdminUserID: panelTestAdmin,
			Role: role, FullName: "KF Admin", Scope: scope}, nil
	}}
	records := newFakeLedger()
	deps := WorkHoursDeps{Units: newGrid(), On: func(id uuid.UUID) bool { return on && id == panelTestTenant }}
	if g != nil {
		deps.Grid = g
	}
	if lock != nil {
		deps.Lock = lock
	}
	opts := append([]AdminAuthOption{ShiftGrid(newGrid()), WorkHours(deps)}, more...)
	h, err := NewAdminAuth(admins, &fakeTrail{}, records, records, &fakeReviewer{}, &fakeStaff{}, &fakeInviter{}, &fakeVenues{},
		&fakePlaques{}, &fakeRecorder{}, newFakeRules(), newFakeScribe(), newFakeBooks(), newFakeAccount(), newFakeBrands(),
		newFakeBrandWriter(), nil, &fakeNotices{}, adminTestConfig(), slog.New(slog.DiscardHandler), opts...)
	if err != nil {
		t.Fatalf("NewAdminAuth: %v", err)
	}
	r := chi.NewRouter()
	h.Mount(r)
	registerPanel(r, h)
	b := newBrowser(t, r)
	b.cookies[adminauth.CookieName] = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	return b
}

// whCells is a week of seven empty cells dated by gridToday's week.
func whCells() [7]workhours.Cell {
	var c [7]workhours.Cell
	for i, d := range workweek.WeekOf(gridToday).Days() {
		c[i].Date = d
	}
	return c
}

// whWeek is one week: Maria (home, the cell shapes), Joe (a visitor with a leave label the page must not draw) and the
// footer the reader summed.
func whWeek() workhours.Grid {
	days := workweek.WeekOf(gridToday).Days()
	a := workhours.Row{EmployeeID: whPersonA, Name: "Maria Borg", Code: "E-034", Position: "Cook", CardInView: true}
	a.Cells = whCells()
	a.Cells[0].Minutes, a.Cells[0].Raw, a.Cells[0].Punched, a.Cells[0].Review = 480, 2, true, 2
	a.Cells[1].Leave = string(shifts.LabelAnnual)
	a.Cells[2].Leave, a.Cells[2].LeavePending = string(shifts.LabelSick), true
	a.Cells[3].Raw, a.Cells[3].Pending, a.Cells[3].Punched = 2, 2, true
	a.Cells[4].Minutes, a.Cells[4].Raw, a.Cells[4].Punched = 240, 3, true
	// Day 5 is empty: "—".
	a.Cells[6].Minutes, a.Cells[6].Raw, a.Cells[6].Punched = 60, 4, true
	a.Total = 780
	a.Elsewhere = []workhours.ElsewhereDay{{Date: days[0], Minutes: 90, Venues: []string{"Sliema"}}}
	a.ElsewhereTotal = 90
	v := workhours.Row{EmployeeID: whGuest, Name: "Joe Camilleri", Code: "E-334", Visitor: true, HomeUnit: "Sliema", Limited: true}
	v.Cells = whCells()
	v.Cells[0].Leave = string(shifts.LabelDayOff)
	v.Cells[2].Minutes, v.Cells[2].Raw, v.Cells[2].Punched = 300, 2, true
	v.Total = 300
	g := workhours.Grid{Rows: []workhours.Row{v, a}, Total: 1080}
	g.DayTotals[0], g.DayTotals[2], g.DayTotals[4], g.DayTotals[6] = 480, 300, 240, 60
	return g
}

func whURL(unit uuid.UUID) string {
	return workHoursHref + "?" + url.Values{"unit": {unit.String()}}.Encode()
}

func whGET(t *testing.T, b *browser, path string, want int) string {
	t.Helper()
	rec := b.do(http.MethodGet, path, nil)
	if rec.Code != want {
		t.Fatalf("GET %s: %d, want %d\n%s", path, rec.Code, want, rec.Body.String())
	}
	return rec.Body.String()
}

// TestWorkHours_TheSwitchOffIsTheRoutersOwn404AndNoTab (FD-1, Kabul 1): a business the parity switch is off for -- or
// a panel without the grid reader -- answers every Work Hours route with the bytes an unrouted path answers, and its
// chrome draws no tab. The positive control: with the switch on, the tab is drawn and the page opens.
func TestWorkHours_TheSwitchOffIsTheRoutersOwn404AndNoTab(t *testing.T) {
	plain := httptest.NewRecorder()
	http.NotFound(plain, httptest.NewRequest(http.MethodGet, "/", nil))
	for name, b := range map[string]*browser{
		"switch off":   whBrowser(t, "owner", ownerScope(), &fakeWorkHoursGrid{grid: whWeek()}, &fakeWeekLock{}, false),
		"no reader on": whBrowser(t, "owner", ownerScope(), nil, &fakeWeekLock{}, true),
	} {
		for _, c := range []struct {
			method, path string
			form         url.Values
		}{
			{http.MethodGet, whURL(gridVenue), nil},
			{http.MethodGet, workHoursLockHref + "?unit=" + gridVenue.String() + "&week=2026-06-15", nil},
			{http.MethodPost, workHoursUnitHref, url.Values{"unit": {gridVenue.String()}}},
			{http.MethodPost, workHoursColumnsHref, url.Values{"unit": {gridVenue.String()}}},
			{http.MethodPost, workHoursLockHref, url.Values{"unit": {gridVenue.String()}, "week": {"2026-06-15"}}},
			{http.MethodPost, workHoursUnlockHref, url.Values{"unit": {gridVenue.String()}, "week": {"2026-06-15"}}},
		} {
			rec := b.do(c.method, c.path, c.form)
			if rec.Code != http.StatusNotFound || rec.Body.String() != plain.Body.String() {
				t.Errorf("%s: %s %s = %d %q, want the router's own 404", name, c.method, c.path, rec.Code, rec.Body.String())
			}
		}
		if body := whGET(t, b, shiftsHref, http.StatusOK); strings.Contains(body, `href="/admin/work-hours"`) {
			t.Errorf("%s: the chrome links the Work Hours page", name)
		}
	}
	on := whBrowser(t, "owner", ownerScope(), &fakeWorkHoursGrid{grid: whWeek()}, &fakeWeekLock{}, true)
	if body := whGET(t, on, shiftsHref, http.StatusOK); !strings.Contains(body, `href="/admin/work-hours"`) {
		t.Error("CONTROL: with the switch on the chrome does not link the Work Hours page")
	}
	whGET(t, on, whURL(gridVenue), http.StatusOK)
}

// TestWorkHours_TheRoutesAreInTheInventory (Kabul 2): the page and its unit choice are scoped; the lock's three routes
// are head office's; the column menu (M17-39) is one's own, as the Shifts menu is.
func TestWorkHours_TheRoutesAreInTheInventory(t *testing.T) {
	for key, want := range map[string]scopeClass{
		routeKey(http.MethodGet, workHoursHref):         scopeScoped,
		routeKey(http.MethodPost, workHoursUnitHref):    scopeScoped,
		routeKey(http.MethodPost, workHoursColumnsHref): scopeFree,
		routeKey(http.MethodGet, workHoursLockHref):     scopeHeadOffice,
		routeKey(http.MethodPost, workHoursLockHref):    scopeHeadOffice,
		routeKey(http.MethodPost, workHoursUnlockHref):  scopeHeadOffice,
	} {
		if got := panelRouteScopes[key]; got != want {
			t.Errorf("%s is %s, want %s", key, got, want)
		}
	}
}

// TestWorkHours_AnOutOfScopeUnitAndAMissingUnitAnswerTheSameBody (Kabul 2): a branch manager's ?unit= of another branch
// and a unit that does not exist get one 404 body, and neither reaches the grid reader; a reader's refusal of the
// view (the Invalid sentinel) is that same body.
func TestWorkHours_AnOutOfScopeUnitAndAMissingUnitAnswerTheSameBody(t *testing.T) {
	g := &fakeWorkHoursGrid{grid: whWeek()}
	b := whBrowser(t, "manager", branchScope(gridVenue), g, nil, true)
	outside := whGET(t, b, whURL(gridOther), http.StatusNotFound)
	missing := whGET(t, b, whURL(uuid.MustParse("6f3c1d2a-0000-4000-8000-00000000ffff")), http.StatusNotFound)
	if outside != missing {
		t.Error("the out-of-scope unit and the missing unit answer different bodies")
	}
	if !strings.Contains(outside, "This unit is not available") {
		t.Error("the 404 is not the unit's one answer")
	}
	if g.asked() != 0 {
		t.Errorf("the grid was read %d times for a refused unit", g.asked())
	}
	whGET(t, b, whURL(gridVenue), http.StatusOK)
	if len(g.queries) != 1 || g.queries[0].Unit.LocationID != gridVenue || !g.queries[0].View.Shows(gridVenue) || g.queries[0].View.Shows(gridOther) {
		t.Errorf("CONTROL: the in-scope unit's read is %+v", g.queries)
	}

	sentinel := errors.New("the unit is not in view")
	refusing := &fakeWorkHoursGrid{err: sentinel}
	rb := whBrowserWith(t, "manager", branchScope(gridVenue), WorkHoursDeps{Grid: refusing, Units: newGrid(), Invalid: sentinel,
		On: func(uuid.UUID) bool { return true }})
	if got := whGET(t, rb, whURL(gridVenue), http.StatusNotFound); got != outside {
		t.Error("the reader's refusal of the view is not the unit's one 404 body")
	}
}

// whBrowserWith is whBrowser with the deps given whole.
func whBrowserWith(t *testing.T, role string, scope permission.Scope, deps WorkHoursDeps, more ...AdminAuthOption) *browser {
	t.Helper()
	admins := &fakeAdmins{verify: func() (adminauth.Resolved, error) {
		return adminauth.Resolved{SessionID: panelTestSession, TenantID: panelTestTenant, AdminUserID: panelTestAdmin,
			Role: role, FullName: "KF Admin", Scope: scope}, nil
	}}
	records := newFakeLedger()
	h, err := NewAdminAuth(admins, &fakeTrail{}, records, records, &fakeReviewer{}, &fakeStaff{}, &fakeInviter{}, &fakeVenues{},
		&fakePlaques{}, &fakeRecorder{}, newFakeRules(), newFakeScribe(), newFakeBooks(), newFakeAccount(), newFakeBrands(),
		newFakeBrandWriter(), nil, &fakeNotices{}, adminTestConfig(), slog.New(slog.DiscardHandler), append([]AdminAuthOption{WorkHours(deps)}, more...)...)
	if err != nil {
		t.Fatalf("NewAdminAuth: %v", err)
	}
	r := chi.NewRouter()
	h.Mount(r)
	registerPanel(r, h)
	b := newBrowser(t, r)
	b.cookies[adminauth.CookieName] = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	return b
}

// TestWorkHours_NoUnitDrawsThePickerAndNoGrid (Kabul 3): with no ?unit= and nothing stored, the picker is open, the page
// says "Select a unit", no table is drawn and the grid is not read.
func TestWorkHours_NoUnitDrawsThePickerAndNoGrid(t *testing.T) {
	g := &fakeWorkHoursGrid{grid: whWeek()}
	b := whBrowser(t, "owner", ownerScope(), g, nil, true)
	body := whGET(t, b, workHoursHref, http.StatusOK)
	if !strings.Contains(body, `<details class="shift-menu" open`) || !strings.Contains(body, "Select a unit") {
		t.Error("the page with no unit does not draw the open picker and its empty state")
	}
	if strings.Contains(body, "<table") || g.asked() != 0 {
		t.Errorf("the page with no unit drew a grid (%d reads)", g.asked())
	}
	// A stored unit the scope still holds is taken (M17-10).
	prefs := &fakePrefs{choice: adminauth.UnitChoice{Selected: true, Unit: adminauth.PanelUnit{LocationID: gridVenue}}}
	sb := whBrowser(t, "owner", ownerScope(), g, nil, true, PanelPreferences(prefs))
	if body := whGET(t, sb, workHoursHref, http.StatusOK); !strings.Contains(body, "<table") {
		t.Error("the stored unit was not taken")
	}
}

// TestWorkHours_TheLockIsHeadOfficesAndTheBandIsEverybodys (Kabul 12): a branch manager is drawn no lock button and a
// band (role="status") that says the week is open; head office is drawn the Lock button and, in an open week, no band.
func TestWorkHours_TheLockIsHeadOfficesAndTheBandIsEverybodys(t *testing.T) {
	branch := whGET(t, whBrowser(t, "manager", branchScope(gridVenue), &fakeWorkHoursGrid{grid: whWeek()}, &fakeWeekLock{}, true),
		whURL(gridVenue), http.StatusOK)
	if strings.Contains(branch, "aria-pressed") || strings.Contains(branch, workHoursLockHref) {
		t.Error("a branch manager is drawn the lock button")
	}
	if !regexp.MustCompile(`<p class="shift-band" role="status">`).MatchString(branch) || !strings.Contains(branch, "This week is not locked yet") {
		t.Error("a branch manager is not drawn the band")
	}
	owner := whGET(t, whBrowser(t, "owner", ownerScope(), &fakeWorkHoursGrid{grid: whWeek()}, &fakeWeekLock{}, true),
		whURL(gridVenue), http.StatusOK)
	if !strings.Contains(owner, `aria-pressed="false">Lock</button>`) || strings.Contains(owner, `class="shift-band"`) {
		t.Error("head office's open week does not draw the Lock button alone")
	}
	if strings.Contains(owner, `role="alert"`) {
		t.Error("the page draws an alert")
	}
}

// TestWorkHours_ALockedWeekDrawsTheBandWithTheLateCount (Kabul 11, FD-4): a locked week draws the band with who locked
// it and the late counter, and head office's button reads Locked (aria-pressed) and posts the unlock.
func TestWorkHours_ALockedWeekDrawsTheBandWithTheLateCount(t *testing.T) {
	g := whWeek()
	g.Lock = workhours.Lock{Locked: true, At: time.Date(2026, 6, 22, 7, 30, 0, 0, time.UTC), ActorName: "Anna Vella", Late: 3}
	for _, role := range []string{"owner", "manager"} {
		scope := ownerScope()
		if role == "manager" {
			scope = branchScope(gridVenue)
		}
		body := whGET(t, whBrowser(t, role, scope, &fakeWorkHoursGrid{grid: g}, &fakeWeekLock{}, true), whURL(gridVenue), http.StatusOK)
		if !strings.Contains(body, `role="status"`) || !strings.Contains(body, "This week is locked by Anna Vella since Mon 22 Jun 2026, 07:30.") ||
			!strings.Contains(body, "3 records arrived after the lock.") {
			t.Errorf("%s: the locked week's band does not say who and the late count", role)
		}
		pressed := strings.Contains(body, `aria-pressed="true"`) && strings.Contains(body, workHoursUnlockHref)
		if pressed != (role == "owner") {
			t.Errorf("%s: the Locked button drawn = %v", role, pressed)
		}
	}
	g.Lock.Late = 0
	body := whGET(t, whBrowser(t, "owner", ownerScope(), &fakeWorkHoursGrid{grid: g}, nil, true), whURL(gridVenue), http.StatusOK)
	if !strings.Contains(body, "No record has arrived after the lock.") || strings.Contains(body, "aria-pressed") {
		t.Error("a locked week with no late record, or a panel without the lock service, is drawn wrong")
	}
}

// TestWorkHours_TooManyRecordsDrawsNoFigure (Kabul 14): past the row cap the page answers 200, says why, and draws no
// table and no duration.
func TestWorkHours_TooManyRecordsDrawsNoFigure(t *testing.T) {
	g := whWeek()
	g.TooMany = true
	body := whGET(t, whBrowser(t, "owner", ownerScope(), &fakeWorkHoursGrid{grid: g}, nil, true), whURL(gridVenue), http.StatusOK)
	if !strings.Contains(body, "too many records to draw this week") {
		t.Error("the page does not say there are too many records")
	}
	if strings.Contains(body, "<table") || regexp.MustCompile(`\d+h \d+m`).MatchString(body) {
		t.Error("the page draws a figure past the cap")
	}
}

// TestWorkHours_TheFooterIsTheReadersAndARowOutsideTheSnapshotIsMarked (choice 14): a NotInSnapshot row is drawn with
// its marker and the footer prints the reader's sums -- not the rows' sum including that row.
func TestWorkHours_TheFooterIsTheReadersAndARowOutsideTheSnapshotIsMarked(t *testing.T) {
	g := whWeek()
	late := workhours.Row{EmployeeID: whLate, Name: "Late Comer", Code: "E-434", NotInSnapshot: true, Cells: whCells(), Total: 120}
	late.Cells[1].Minutes, late.Cells[1].Raw, late.Cells[1].Punched = 120, 2, true
	g.Rows = append(g.Rows, late)
	g.Lock = workhours.Lock{Locked: true}
	body := whGET(t, whBrowser(t, "owner", ownerScope(), &fakeWorkHoursGrid{grid: g}, nil, true), whURL(gridVenue), http.StatusOK)
	if strings.Count(body, "not in the locked figures") != 1 {
		t.Error("the row outside the snapshot is not marked once")
	}
	foot := regexp.MustCompile(`(?s)<tfoot[^>]*>(.*?)</tfoot>`).FindStringSubmatch(body)
	if foot == nil {
		t.Fatal("no footer")
	}
	if !strings.Contains(foot[1], ">18h 0m<") || strings.Contains(foot[1], "20h 0m") || !strings.Contains(foot[1], ">0h 0m<") {
		t.Errorf("the footer is not the reader's (18h 0m, Tuesday 0h 0m):\n%s", foot[1])
	}
}

// TestWorkHours_TheRowsAreDrawnInTheReadersOrder (choice 12, Kabul 10): the reader sorts the rows (Total descending,
// the name, the id -- internal/domain/workhours/grid's sortRows, pinned by TestSortRows_TotalThenNameThenID) and the
// page draws them in the order given, with no second sort of its own: a read in an order no sort would produce is
// drawn in exactly that order, the zebra following the drawn position, and two reads draw the same rows. The control:
// the same rows in the reader's sorted order are drawn in that order too.
func TestWorkHours_TheRowsAreDrawnInTheReadersOrder(t *testing.T) {
	row := func(id uuid.UUID, name string, total int64) workhours.Row {
		return workhours.Row{EmployeeID: id, Name: name, Code: "E", Cells: whCells(), Total: total}
	}
	order := func(body string) []string {
		rows := regexp.MustCompile(`(?s)<tbody>(.*?)</tbody>`).FindStringSubmatch(body)
		if rows == nil {
			t.Fatal("no table body")
		}
		var out []string
		for _, tr := range regexp.MustCompile(`(?s)<tr([^>]*)>(.*?)</tr>`).FindAllStringSubmatch(rows[1], -1) {
			name := regexp.MustCompile(`>(Anna|Bea|Zed)<`).FindStringSubmatch(tr[2])
			if name == nil {
				t.Fatalf("a row with no known name:\n%s", tr[2])
			}
			out = append(out, name[1]+map[bool]string{true: "/zebra", false: ""}[strings.Contains(tr[1], "shift-zebra")])
		}
		return out
	}
	for _, c := range []struct {
		name string
		rows []workhours.Row
		want []string
	}{
		// Ascending totals and a reversed tie: no sort the page could apply draws this.
		{"an unsorted read", []workhours.Row{row(whPersonA, "Bea", 60), row(whGuest, "Anna", 60), row(whPersonC, "Anna", 60), row(whPersonB, "Zed", 600)},
			[]string{"Bea", "Anna/zebra", "Anna", "Zed/zebra"}},
		{"CONTROL: the reader's order", []workhours.Row{row(whPersonB, "Zed", 600), row(whPersonC, "Anna", 60), row(whGuest, "Anna", 60), row(whPersonA, "Bea", 60)},
			[]string{"Zed", "Anna/zebra", "Anna", "Bea/zebra"}},
	} {
		b := whBrowser(t, "owner", ownerScope(), &fakeWorkHoursGrid{grid: workhours.Grid{Rows: c.rows}}, nil, true)
		body := whGET(t, b, whURL(gridVenue), http.StatusOK)
		if got := order(body); strings.Join(got, ",") != strings.Join(c.want, ",") {
			t.Errorf("%s: the page draws %v, want %v", c.name, got, c.want)
		}
		if again := whGET(t, b, whURL(gridVenue), http.StatusOK); order(again) == nil || strings.Join(order(again), ",") != strings.Join(c.want, ",") {
			t.Errorf("%s: two reads draw the rows in different orders", c.name)
		}
	}
}

// whRowCells is the seven day cells of the row whose name is given, in order.
func whRowCells(t *testing.T, body, name string) []string {
	t.Helper()
	for _, tr := range regexp.MustCompile(`(?s)<tr[^>]*>(.*?)</tr>`).FindAllStringSubmatch(body, -1) {
		if !strings.Contains(tr[1], ">"+name+"<") {
			continue
		}
		var out []string
		for _, td := range regexp.MustCompile(`(?s)<td>(.*?)</td>`).FindAllStringSubmatch(tr[1], -1) {
			out = append(out, td[1])
		}
		if len(out) != 7 {
			t.Fatalf("%s's row has %d day cells", name, len(out))
		}
		return out
	}
	t.Fatalf("no row for %s", name)
	return nil
}

// TestWorkHours_TheCellsFollowThePriority (choice 6-9, Kabul 6-8): minutes are a chip; a day of only pending records is
// "0h 0m" with the pending badge; 0 minutes and leave is the badge (⏳ when pending); else "—". The corner badge's
// tones: pending › neither 2 nor 4 › normal. The ring carries "{n} to review". A visitor's row draws no leave badge and
// no elsewhere box; a home row's elsewhere box names the venue and is in no total.
func TestWorkHours_TheCellsFollowThePriority(t *testing.T) {
	body := whGET(t, whBrowser(t, "owner", ownerScope(), &fakeWorkHoursGrid{grid: whWeek()}, nil, true), whURL(gridVenue), http.StatusOK)
	c := whRowCells(t, body, "Maria Borg")
	checks := []struct {
		day       int
		want, not []string
	}{
		{0, []string{`<span class="shift-chip">8h 0m</span>`, `class="wh-cell wh-ring"`, `<span class="sr-only">2 to review</span>`,
			`wh-corner wh-corner--normal`, `<span class="sr-only">2 records</span>`, `<span class="wh-elsewhere"><span>Sliema</span> <span>1h 30m</span>`},
			[]string{"shift-badge"}},
		{1, []string{`<span class="shift-badge shift-badge--annual">Annual Leave`}, []string{"shift-chip", "⏳", "wh-corner", "wh-ring"}},
		{2, []string{`shift-badge--sick`, "Sick Leave", "⏳", "(waiting for approval)"}, []string{"shift-chip"}},
		{3, []string{`<span class="shift-chip">0h 0m</span>`, `wh-corner wh-corner--pending`, "2 · 2 pending"}, []string{"shift-badge"}},
		{4, []string{`<span class="shift-chip">4h 0m</span>`, `wh-corner wh-corner--odd`, `<span class="sr-only">3 records</span>`}, nil},
		{5, []string{`<span class="shift-none" aria-hidden="true">—</span>`, "No hours"}, []string{"shift-chip", "shift-badge", "wh-corner"}},
		{6, []string{`<span class="shift-chip">1h 0m</span>`, `wh-corner wh-corner--normal`, `<span class="sr-only">4 records</span>`}, nil},
	}
	for _, ck := range checks {
		for _, w := range ck.want {
			if !strings.Contains(c[ck.day], w) {
				t.Errorf("day %d lacks %q:\n%s", ck.day, w, c[ck.day])
			}
		}
		for _, n := range ck.not {
			if strings.Contains(c[ck.day], n) {
				t.Errorf("day %d carries %q:\n%s", ck.day, n, c[ck.day])
			}
		}
	}
	if !regexp.MustCompile(`<span class="wh-total">13h 0m</span>\s*<span class="wh-elsewhere"><span>Elsewhere</span> <span>1h 30m</span>`).MatchString(body) {
		t.Error("the home row's total is not 13h 0m with its elsewhere box beside it")
	}
	guest := whRowCells(t, body, "Joe Camilleri")
	if strings.Contains(guest[0], "shift-badge") || strings.Contains(strings.Join(guest, ""), "wh-elsewhere") {
		t.Errorf("the visitor's row draws a leave badge or an elsewhere box:\n%s", guest[0])
	}
	if !strings.Contains(body, `<span class="shift-visitor">Visitor · Sliema</span>`) {
		t.Error("the visitor's row does not carry the visitor tag")
	}
	if strings.Contains(body, "<button type=\"button\"") || strings.Contains(body, "hx-get") {
		t.Error("a cell is a button before M17-35")
	}
}

// TestWorkHours_TheStateLines: the unbucketed line says its count; a failed leave read keeps the figures and says the
// badges are missing; a failed grid read is the "Try again" state; an empty unit says so.
func TestWorkHours_TheStateLines(t *testing.T) {
	g := whWeek()
	g.Unbucketed, g.LabelsFailed = 3, true
	body := whGET(t, whBrowser(t, "owner", ownerScope(), &fakeWorkHoursGrid{grid: g}, nil, true), whURL(gridVenue), http.StatusOK)
	if !strings.Contains(body, "3 records couldn&#39;t be placed in a work day — the totals are incomplete.") {
		t.Error("the unbucketed line is not drawn with its count")
	}
	if !strings.Contains(body, "Leave badges are missing") || !strings.Contains(body, "<table") {
		t.Error("the partial state does not keep the grid and say the badges are missing")
	}
	fb := whBrowser(t, "owner", ownerScope(), &fakeWorkHoursGrid{err: errors.New("boom")}, nil, true)
	failed := fb.do(http.MethodGet, whURL(gridVenue), nil)
	if failed.Code != http.StatusServiceUnavailable || !strings.Contains(failed.Body.String(), "Try again") {
		t.Errorf("the failed read is %d without Try again", failed.Code)
	}
	empty := whGET(t, whBrowser(t, "owner", ownerScope(), &fakeWorkHoursGrid{}, nil, true), whURL(gridVenue), http.StatusOK)
	if !strings.Contains(empty, "Nobody worked in this unit") || strings.Contains(empty, "<table") {
		t.Error("the empty unit is not its own state")
	}
	if !strings.Contains(body, "Scroll sideways for the other days") {
		t.Error("the narrow screen's hint is not drawn")
	}
}

// TestWorkHours_TheLockConfirmationDrawsThePreLockListAndLocks (choice 13): head office's confirmation draws the week,
// the unit and worklock's list; the press locks and returns to the week; a branch manager is refused at the scope gate.
func TestWorkHours_TheLockConfirmationDrawsThePreLockListAndLocks(t *testing.T) {
	lock := &fakeWeekLock{open: worklock.Open{PendingPunches: 2, LeaveOnPunched: 3, ReviewDays: 4, OddRawDays: 5, NoPunch: 1}}
	b := whBrowser(t, "owner", ownerScope(), &fakeWorkHoursGrid{grid: whWeek()}, lock, true)
	confirm := whGET(t, b, workHoursLockHref+"?unit="+gridVenue.String()+"&week=2026-06-17", http.StatusOK)
	for _, w := range []string{"Valletta", "15 Jun — 21 Jun", "Records waiting for a decision", "People of this unit with no record this week",
		"Lock this week", `name="week" value="2026-06-15"`} {
		if !strings.Contains(confirm, w) {
			t.Errorf("the confirmation lacks %q", w)
		}
	}
	// Choice 13's order, (1) to (8): each item once, in sequence.
	at := -1
	for _, w := range []string{"Records waiting for a decision", "Time claims waiting for a decision", "Leave waiting for approval",
		"Planned day labels not confirmed", "Leave days with records", "Days with a review warning",
		"Days with an odd number of records", "People of this unit with no record this week"} {
		i := strings.Index(confirm, w)
		if i <= at || strings.Count(confirm, w) != 1 {
			t.Errorf("the list item %q is out of choice 13's order (at %d after %d) or not drawn once", w, i, at)
		}
		at = i
	}
	rec := b.do(http.MethodPost, workHoursLockHref, url.Values{"unit": {gridVenue.String()}, "week": {"2026-06-15"}})
	if rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), workHoursHref+"?unit=") || len(lock.locks) != 1 {
		t.Errorf("the lock press answered %d %q after %d locks", rec.Code, rec.Header().Get("Location"), len(lock.locks))
	}
	rec = b.do(http.MethodPost, workHoursUnlockHref, url.Values{"unit": {gridVenue.String()}, "week": {"2026-06-15"}})
	if rec.Code != http.StatusSeeOther || len(lock.unlocks) != 1 {
		t.Errorf("the unlock press answered %d after %d unlocks", rec.Code, len(lock.unlocks))
	}
	lock.err = worklock.ErrNotAvailable
	if rec := b.do(http.MethodPost, workHoursLockHref, url.Values{"unit": {gridVenue.String()}, "week": {"2026-06-15"}}); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("an unavailable lock answered %d", rec.Code)
	}
	branch := whBrowser(t, "manager", branchScope(gridVenue), &fakeWorkHoursGrid{grid: whWeek()}, lock, true)
	if rec := branch.do(http.MethodGet, workHoursLockHref+"?unit="+gridVenue.String()+"&week=2026-06-15", nil); rec.Code != http.StatusForbidden {
		t.Errorf("a branch manager's confirmation answered %d", rec.Code)
	}
	if lock.pre != 1 {
		t.Errorf("the pre-lock list was read %d times", lock.pre)
	}
}

// TestWorkHours_AnEmptyPreLockListSaysNothingIsOpen (M17-31 Kabul: "sıfır sayılar 'Nothing is open.'"): with every
// count zero the confirmation says "Nothing is open." and draws none of the eight items (nor the list's lead-in); the
// press stays. CONTROL: one count at 1 draws the list and not the sentence.
func TestWorkHours_AnEmptyPreLockListSaysNothingIsOpen(t *testing.T) {
	items := []string{"Records waiting for a decision", "Time claims waiting for a decision", "Leave waiting for approval",
		"Planned day labels not confirmed", "Leave days with records", "Days with a review warning",
		"Days with an odd number of records", "People of this unit with no record this week"}
	for _, c := range []struct {
		name    string
		open    worklock.Open
		nothing bool
	}{{"every count zero", worklock.Open{}, true}, {"CONTROL: one pending claim", worklock.Open{PendingClaims: 1}, false}} {
		t.Run(c.name, func(t *testing.T) {
			lock := &fakeWeekLock{open: c.open}
			b := whBrowser(t, "owner", ownerScope(), &fakeWorkHoursGrid{grid: whWeek()}, lock, true)
			page := whGET(t, b, workHoursLockHref+"?unit="+gridVenue.String()+"&week=2026-06-17", http.StatusOK)
			if got := strings.Contains(page, "Nothing is open."); got != c.nothing {
				t.Errorf("\"Nothing is open.\" drawn %v, want %v", got, c.nothing)
			}
			if got := strings.Contains(page, "Still open in this week"); got == c.nothing {
				t.Errorf("the list's lead-in drawn %v, want %v", got, !c.nothing)
			}
			for _, it := range items {
				if got := strings.Contains(page, it); got == c.nothing {
					t.Errorf("the item %q drawn %v, want %v", it, got, !c.nothing)
				}
			}
			if !strings.Contains(page, `<button type="submit" class="btn btn--primary rounded-xl">Lock this week</button>`) {
				t.Error("the lock press is not drawn")
			}
		})
	}
}

// whAmberEntries is the hrLabel block's entries whose value is the dark amber #B45309, read from tailwind.config.js:
// the visitor tag, the pending dot's fill and the odd badge's frame (Q97).
func whAmberEntries(t *testing.T) map[string]bool {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "tailwind.config.js"))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	for _, m := range regexp.MustCompile(`(?m)^\s*'?([a-z][a-z-]*)'?\s*:\s*'#B45309',?$`).FindAllStringSubmatch(string(raw), -1) {
		out[m[1]] = true
	}
	return out
}

// whAmberTextRead finds a rule that reads an amber entry as a TEXT colour (color:, not background-color: or
// border-color:).
var whAmberTextRead = regexp.MustCompile(`(?:^|[\s;{])color:\s*theme\('hrLabel\.([a-z-]+)'\)`)

// whAmberTextLeaks is where a stylesheet paints amber as text outside the visitor tag's rule, and where the elsewhere
// box's rule does not keep its inside paper.
func whAmberTextLeaks(css string, amber map[string]bool) []string {
	var out []string
	box := false
	for i, line := range strings.Split(css, "\n") {
		line = strings.TrimSpace(line)
		for _, m := range whAmberTextRead.FindAllStringSubmatch(line, -1) {
			if amber[m[1]] && !strings.HasPrefix(line, ".shift-visitor {") {
				out = append(out, fmt.Sprintf("line %d paints amber text outside the visitor tag: %q", i+1, line))
			}
		}
		if strings.HasPrefix(line, ".wh-elsewhere {") {
			box = true
			if !regexp.MustCompile(`@apply [^;]*\bbg-paper\b`).MatchString(line) {
				out = append(out, fmt.Sprintf("line %d: the elsewhere box is not paper inside: %q", i+1, line))
			}
		}
	}
	if !box {
		out = append(out, "no .wh-elsewhere rule")
	}
	return out
}

// TestWorkHours_TheAmberIsNeverInsideTheChip (K4, Q97): amber #B45309 is 4.17:1 on the chip's green-lite, below text AA,
// so amber is a TEXT colour on this page only as the visitor tag, which sits in the name column on paper or the zebra
// -- never inside the chip, nor anywhere in a day cell. The pending dot is amber with a white numeral and the odd badge
// an amber frame round paper with an ink numeral: neither is amber text. The elsewhere box is blue and always paper
// inside. Held in the rendered page (a chip is a bare duration; no day cell holds the visitor tag), in the template and
// in the stylesheet. NEGATIVE CONTROLS: a chip holding markup, an amber colour read outside the visitor tag's rule,
// and an elsewhere box without its paper inside are each seen.
func TestWorkHours_TheAmberIsNeverInsideTheChip(t *testing.T) {
	chip := regexp.MustCompile(`(?s)<span class="shift-chip">(.*?)</span>`)
	inside := func(html string) bool {
		for _, m := range chip.FindAllStringSubmatch(html, -1) {
			if strings.Contains(m[1], "<") {
				return true
			}
		}
		return false
	}
	if !inside(`<span class="shift-chip"><span class="shift-visitor">Visitor</span></span>`) {
		t.Fatal("the scan does not see markup inside a chip")
	}
	body := whGET(t, whBrowser(t, "owner", ownerScope(), &fakeWorkHoursGrid{grid: whWeek()}, nil, true), whURL(gridVenue), http.StatusOK)
	if n := len(chip.FindAllString(body, -1)); n < 4 || inside(body) {
		t.Errorf("the page's %d chips: one holds markup", n)
	}
	for _, name := range []string{"Maria Borg", "Joe Camilleri"} {
		for i, cell := range whRowCells(t, body, name) {
			if strings.Contains(cell, "shift-visitor") {
				t.Errorf("%s's day %d holds the visitor tag, amber text inside a day cell:\n%s", name, i, cell)
			}
		}
	}
	if !strings.Contains(body, `<span class="shift-visitor">Visitor · Sliema</span>`) {
		t.Error("CONTROL: the visitor tag is not drawn in the name column")
	}
	src, err := os.ReadFile(filepath.Join("..", "..", "web", "templates", "pages", "workhours.templ"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(src), "\n") {
		if strings.Contains(line, "shift-chip") && (strings.Contains(line, "wh-elsewhere") || strings.Contains(line, "shift-visitor")) {
			t.Errorf("workhours.templ puts the chip and an HR mark on one line: %q", strings.TrimSpace(line))
		}
	}
	if !regexp.MustCompile(`<span class="shift-chip">\{ c\.Worked \}</span>`).Match(src) {
		t.Error("the template's chip is not a bare duration")
	}
	amber := whAmberEntries(t)
	if len(amber) != 3 || !amber["visitor"] || !amber["pending-fill"] || !amber["odd-frame"] {
		t.Fatalf("the amber entries of the hrLabel block are %v, want visitor, pending-fill and odd-frame", amber)
	}
	css, err := os.ReadFile(filepath.Join("..", "..", "web", "static", "css", "input.css"))
	if err != nil {
		t.Fatal(err)
	}
	for _, leak := range whAmberTextLeaks(string(css), amber) {
		t.Errorf("input.css: %s", leak)
	}
	for _, line := range strings.Split(string(css), "\n") {
		if strings.Contains(line, "shift-chip") && strings.Contains(line, "wh-elsewhere") {
			t.Errorf("input.css has a rule joining the chip and the box: %q", strings.TrimSpace(line))
		}
	}
	// The negative controls.
	box := ".wh-elsewhere { border-color: theme('hrLabel.elsewhere'); @apply border bg-paper; }\n"
	for _, c := range []struct {
		name, css string
		leaks     int
	}{
		{"the visitor tag's own rule", ".shift-visitor { color: theme('hrLabel.visitor'); }\n" + box, 0},
		{"the pending dot's amber fill", ".wh-corner--pending { background-color: theme('hrLabel.pending-fill'); border-color: theme('hrLabel.odd-frame'); }\n" + box, 0},
		{"amber text in the elsewhere box", ".wh-elsewhere { color: theme('hrLabel.odd-frame'); @apply bg-paper; }\n", 1},
		{"amber text on the pending dot", ".wh-corner--pending { color: theme('hrLabel.pending-fill'); }\n" + box, 1},
		{"an elsewhere box without its paper", ".wh-elsewhere { color: theme('hrLabel.elsewhere'); @apply border; }\n", 1},
	} {
		if got := whAmberTextLeaks(c.css, amber); len(got) != c.leaks {
			t.Errorf("CONTROL %s: %d leaks %q, want %d", c.name, len(got), got, c.leaks)
		}
	}
}

// whPages is the Work Hours page in each state that draws a different set of controls: no unit (the open picker), an
// open week (Lock), a locked week (Locked), a failed read (Try again) and head office's lock confirmation (its press
// and Cancel).
func whPages(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	open := whBrowser(t, "owner", ownerScope(), &fakeWorkHoursGrid{grid: whWeek()}, &fakeWeekLock{}, true)
	out["no unit"] = whGET(t, open, workHoursHref, http.StatusOK)
	out["an open week"] = whGET(t, open, whURL(gridVenue), http.StatusOK)
	out["the lock confirmation"] = whGET(t, open, workHoursLockHref+"?unit="+gridVenue.String()+"&week=2026-06-15", http.StatusOK)
	locked := whWeek()
	locked.Lock = workhours.Lock{Locked: true, ActorName: "Anna Vella"}
	out["a locked week"] = whGET(t, whBrowser(t, "owner", ownerScope(), &fakeWorkHoursGrid{grid: locked}, &fakeWeekLock{}, true),
		whURL(gridVenue), http.StatusOK)
	out["a failed read"] = whGET(t, whBrowser(t, "owner", ownerScope(), &fakeWorkHoursGrid{err: errors.New("boom")}, nil, true),
		whURL(gridVenue), http.StatusServiceUnavailable)
	return out
}

// whTouchMisses is every press target (<a>, <button>, <summary>) and visible form control in body that reserves no 44 px
// (the panel's touch-target classes, dashboard_test.go's panelTouchTargets), and every single-glyph link (the week
// steps, "‹" and "›") that is not 44 px wide too.
func whTouchMisses(body string) []string {
	var out []string
	for _, tgt := range pressTargetsOf(body) {
		if !hasTouchTargetClass(tgt.classes) {
			out = append(out, fmt.Sprintf("<%s class=%q>", tgt.tag, tgt.classes))
		}
	}
	controlRE := regexp.MustCompile(`(?is)<(input|select|textarea)\b([^>]*)>`)
	for _, loc := range controlRE.FindAllStringSubmatchIndex(body, -1) {
		attrs := body[loc[4]:loc[5]]
		if regexp.MustCompile(`(?i)type\s*=\s*["']?hidden`).MatchString(attrs) {
			continue
		}
		classes := ""
		if c := attrValueRE("class").FindStringSubmatch(attrs); len(c) == 2 {
			classes = c[1]
		}
		if !hasControlTouchTargetClass(classes) && !pressedThroughLabel(body, loc[0]) {
			out = append(out, fmt.Sprintf("<%s class=%q>", body[loc[2]:loc[3]], classes))
		}
	}
	for _, m := range regexp.MustCompile(`(?s)<a\b([^>]*)>([^<]{1,2})</a>`).FindAllStringSubmatch(body, -1) {
		c := attrValueRE("class").FindStringSubmatch(m[1])
		if len(c) != 2 || !slices.Contains(strings.Fields(c[1]), "min-w-11") {
			out = append(out, fmt.Sprintf("the one-glyph link %q is not 44 px wide", strings.TrimSpace(m[2])))
		}
	}
	return out
}

// TestWorkHours_EveryPressTargetReserves44px (PAGES §B.2, the brand's 44 px floor): on every state of the page, every
// link, button and disclosure -- the unit picker and its Show, the week chips and the two single-glyph week steps
// (44 px wide too), the date and Go, Lock / Locked, a row's card link, Try again, the confirmation's press and Cancel --
// carries a class that reserves 44 px, and every visible field one too; the day cell, which M17-35 turns into a
// button, already reserves 44 px in input.css; the compiled stylesheet, when there is one, holds the width utility.
// There is no browser: the classes are read from the rendered markup, their heights from the stylesheet by
// TestPanelScreens_TouchTargetClassesReserve44px. NEGATIVE CONTROL: a link, a select and a glyph step that lost their
// classes are each seen.
func TestWorkHours_EveryPressTargetReserves44px(t *testing.T) {
	pagesSeen := whPages(t)
	for where, body := range pagesSeen {
		if len(pressTargetsOf(body)) == 0 {
			t.Fatalf("%s draws no press target; it is not the page this test thinks", where)
		}
		for _, miss := range whTouchMisses(body) {
			t.Errorf("%s: %s reserves no 44 px", where, miss)
		}
	}
	for where, want := range map[string]string{
		"no unit":               `<summary class="chip-link">`,
		"an open week":          `aria-label="Previous week">‹</a>`,
		"a locked week":         `aria-pressed="true" aria-describedby="work-hours-lock-help">Locked</button>`,
		"a failed read":         `>Try again</a>`,
		"the lock confirmation": `>Lock this week</button>`,
	} {
		if !strings.Contains(pagesSeen[where], want) {
			t.Errorf("CONTROL: %s does not draw %q", where, want)
		}
	}
	if !strings.Contains(pagesSeen["an open week"], `<a class="hit-link`) || !strings.Contains(pagesSeen["an open week"], `aria-pressed="false">Lock</button>`) {
		t.Error("CONTROL: the open week draws no card link or no Lock button")
	}
	css, err := os.ReadFile(filepath.Join("..", "..", "web", "static", "css", "input.css"))
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`(?m)^\s*\.wh-cell \{ @apply [^}]*\bmin-h-11\b`).Match(css) {
		t.Error("the day cell's rule does not reserve 44 px (min-h-11)")
	}
	if compiled, err := fs.ReadFile(web.Static(), "css/app.css"); err != nil {
		t.Logf("no compiled stylesheet (%v): the width utility is held in CI, after `make css`", err)
	} else if !regexp.MustCompile(`\.min-w-11\s*\{\s*min-width:\s*2\.75rem`).Match(compiled) {
		t.Error("the compiled stylesheet has no min-w-11 rule of 2.75rem")
	}
	// The negative control.
	for _, c := range []struct{ name, html string }{
		{"a bare link", `<a href="/x">Last Week</a>`},
		{"a bare select", `<select name="unit" class="w-full"></select>`},
		{"a glyph step without its width", `<a class="chip-link" href="/x" aria-label="Previous week">‹</a>`},
	} {
		if len(whTouchMisses(c.html)) != 1 {
			t.Errorf("CONTROL %s: %q is not seen", c.name, whTouchMisses(c.html))
		}
	}
	if got := whTouchMisses(`<a class="chip-link min-w-11 justify-center" href="/x">‹</a><select class="filter-input"></select>`); len(got) != 0 {
		t.Errorf("CONTROL: the page's own controls are seen as misses: %q", got)
	}
}

// TestWorkHours_ARowWithUnplacedRecordsSaysItsTotalIsIncomplete (choice 15): a row whose person has records no business
// day took (workhours.Row.Unbucketed) carries the word "Incomplete" beside its total -- a word, not a colour, in the
// palette's tones -- with screen-reader words that say how many; the week's total carries the mark when the week has
// any (Grid.Unbucketed), and the status line still says the count. The control: a row and a week with none carry no
// mark.
func TestWorkHours_ARowWithUnplacedRecordsSaysItsTotalIsIncomplete(t *testing.T) {
	g := whWeek()
	for i := range g.Rows {
		if g.Rows[i].EmployeeID == whPersonA {
			g.Rows[i].Unbucketed = 2
		}
	}
	g.Unbucketed = 2
	body := whGET(t, whBrowser(t, "owner", ownerScope(), &fakeWorkHoursGrid{grid: g}, nil, true), whURL(gridVenue), http.StatusOK)
	rowOf := func(name string) string {
		for _, tr := range regexp.MustCompile(`(?s)<tr[^>]*>(.*?)</tr>`).FindAllStringSubmatch(body, -1) {
			if strings.Contains(tr[1], ">"+name+"<") {
				return tr[1]
			}
		}
		t.Fatalf("no row for %s", name)
		return ""
	}
	mark := `<span class="wh-incomplete">Incomplete<span class="sr-only">: 2 records couldn&#39;t be placed in a work day</span></span>`
	if r := rowOf("Maria Borg"); !regexp.MustCompile(`<span class="wh-total">13h 0m</span>\s*` + regexp.QuoteMeta(mark)).MatchString(r) {
		t.Errorf("Maria's row does not carry the incomplete mark beside its total:\n%s", r)
	}
	if r := rowOf("Joe Camilleri"); strings.Contains(r, "wh-incomplete") {
		t.Errorf("CONTROL: a row with every record placed carries the mark:\n%s", r)
	}
	foot := regexp.MustCompile(`(?s)<tfoot[^>]*>(.*?)</tfoot>`).FindStringSubmatch(body)
	if foot == nil || !regexp.MustCompile(`<span class="wh-total">18h 0m</span>\s*<span class="wh-incomplete">Incomplete<span class="sr-only">: `).MatchString(foot[1]) {
		t.Errorf("the week's total does not carry the incomplete mark:\n%v", foot)
	}
	if !strings.Contains(body, "2 records couldn&#39;t be placed in a work day — the totals are incomplete.") {
		t.Error("the status line does not say the count")
	}
	clean := whGET(t, whBrowser(t, "owner", ownerScope(), &fakeWorkHoursGrid{grid: whWeek()}, nil, true), whURL(gridVenue), http.StatusOK)
	if strings.Contains(clean, "wh-incomplete") || strings.Contains(clean, "Incomplete") {
		t.Error("CONTROL: a week with every record placed carries an incomplete mark")
	}
	// The mark is the palette's: an ink word on saffron's frame and tint, no HR label read.
	css, err := os.ReadFile(filepath.Join("..", "..", "web", "static", "css", "input.css"))
	if err != nil {
		t.Fatal(err)
	}
	rule := regexp.MustCompile(`(?m)^\s*\.wh-incomplete \{([^}]*)\}`).FindSubmatch(css)
	if rule == nil || !regexp.MustCompile(`\btext-ink\b`).Match(rule[1]) || strings.Contains(string(rule[1]), "hrLabel") {
		t.Errorf("the incomplete mark's rule is not an ink word in the palette: %q", rule)
	}
}

// TestPanelChrome_TheWorkHoursTabIsTheOnlyDifference (Kabul 1): a chrome with the Work Hours bit draws exactly its two
// links (the side navigation and the More sheet) more than one without it, and the tab sits right after Shifts.
func TestPanelChrome_TheWorkHoursTabIsTheOnlyDifference(t *testing.T) {
	render := func(c pages.PanelChrome) string {
		var buf bytes.Buffer
		if err := pages.PanelShell(c).Render(templ.WithChildren(context.Background(), templ.Raw(`<p>body</p>`)), &buf); err != nil {
			t.Fatalf("render: %v", err)
		}
		return buf.String()
	}
	side := regexp.MustCompile(`<a href="/admin/work-hours" class="tab-link[^"]*"[^>]*>.*?</a>`)
	sheet := regexp.MustCompile(`<li><a href="/admin/work-hours" class="sheet-link[^"]*"[^>]*>.*?</a></li>`)
	for _, c := range []pages.PanelChrome{
		{FullName: "Maria Borg", Role: "owner", Tab: pages.TabTransactions, Shifts: true},
		{FullName: "Maria Borg", Role: "manager", BranchManager: true, Tab: pages.TabReview, Shifts: true},
	} {
		off := render(c)
		c.WorkHours = true
		on := render(c)
		if strings.Contains(off, `href="/admin/work-hours"`) {
			t.Errorf("%s: the chrome without the bit links the Work Hours page", c.Role)
		}
		if len(side.FindAllString(on, -1)) != 1 || len(sheet.FindAllString(on, -1)) != 1 {
			t.Errorf("%s: the Work Hours tab is not drawn once in each list", c.Role)
		}
		if sheet.ReplaceAllString(side.ReplaceAllString(on, ""), "") != off {
			t.Errorf("%s: the chrome with the bit differs by more than the tab's two links", c.Role)
		}
		if s, w := strings.Index(on, `href="/admin/shifts" class="tab-link`), strings.Index(on, `href="/admin/work-hours" class="tab-link`); s < 0 || w < s {
			t.Errorf("%s: the Work Hours tab is not after Shifts", c.Role)
		}
	}
}
