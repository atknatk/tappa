package handler

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/domain/leave"
	"github.com/atknatk/tappa/internal/domain/leaverules"
	"github.com/atknatk/tappa/internal/domain/parity"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/void"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
)

// The Work Hours day modal (M17-35) through the real router, with fakes of the day reader, leave's two readers and the
// void's gate: the disclosure order, the bins, the writes and what the modal draws. No database.

var (
	wdPunchIn    = uuid.MustParse("6f3c1d2a-0000-4000-8000-00000000d135")
	wdPunchOut   = uuid.MustParse("6f3c1d2a-0000-4000-8000-00000000d235")
	wdPunchPeer  = uuid.MustParse("6f3c1d2a-0000-4000-8000-00000000d335")
	wdRecord     = uuid.MustParse("6f3c1d2a-0000-4000-8000-00000000d435")
	wdZone       = mustLoadZone("Europe/Malta")
	errWDUnknown = errors.New("no such person in this unit's week")
)

func mustLoadZone(name string) *time.Location {
	z, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return z
}

// fakeWorkDay answers the day read and counts it.
type fakeWorkDay struct {
	mu    sync.Mutex
	day   workhours.Day
	err   error
	asked []workhours.DayQuery
	// columnsErr fails a read that asks for Fixed Hours and Overtime (an overtime read that fails), and only that.
	columnsErr error
	// then, when set, answers every read after the first (the day after a write).
	then *workhours.Day
}

func (f *fakeWorkDay) Day(_ context.Context, q workhours.DayQuery) (workhours.Day, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, q)
	if q.Overtime != nil && f.columnsErr != nil {
		return workhours.Day{}, f.columnsErr
	}
	if f.then != nil && len(f.asked) > 1 {
		return *f.then, f.err
	}
	return f.day, f.err
}

// fakeWorkDayLeave answers leave's two readers and counts them.
type fakeWorkDayLeave struct {
	mu         sync.Mutex
	quick      leave.QuickLeave
	rejected   []leave.Rejected
	others     []leave.OtherLabel
	editors    []leave.EditorQuery
	asked      int
	locks      []bool
	quickCalls int // QuickLeave's calls
}

func (f *fakeWorkDayLeave) EditorLeave(_ context.Context, _ leave.Actor, q leave.EditorQuery) (leave.EditorLeave, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked++
	f.editors = append(f.editors, q)
	return leave.EditorLeave{Others: f.others}, nil
}

func (f *fakeWorkDayLeave) QuickLeave(_ context.Context, _ leave.Actor, _ uuid.UUID, _ workweek.Date, locked bool) (leave.QuickLeave, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked++
	f.locks = append(f.locks, locked)
	f.quickCalls++
	q := f.quick
	q.Locked = locked
	return q, nil
}

func (f *fakeWorkDayLeave) RejectedLeave(context.Context, leave.Actor, uuid.UUID, workweek.Range) ([]leave.Rejected, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked++
	return f.rejected, nil
}

// fakeVoidable answers the void's question by id and records each group asked.
type fakeVoidable struct {
	mu     sync.Mutex
	answer func(ids []uuid.UUID) ([]void.Row, error)
	asked  [][]uuid.UUID
}

func (f *fakeVoidable) Voidable(_ context.Context, _ void.Actor, ids []uuid.UUID) ([]void.Row, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, ids)
	return f.answer(ids)
}

// everyVoidable answers ClassVoided for every id.
func everyVoidable(ids []uuid.UUID) ([]void.Row, error) {
	rows := make([]void.Row, len(ids))
	for i, id := range ids {
		rows[i] = void.Row{ID: id, Class: void.ClassVoided}
	}
	return rows, nil
}

// wdWednesday is gridToday's week's Wednesday, the day the modal opens on.
var wdWednesday = workweek.WeekOf(gridToday).Monday().AddDays(2)

// wdDay is Maria's Wednesday at the unit: an 09:00 → 17:00 pair (Malta, summer: UTC+2), a partner venue's check-out at
// 19:00 with no check-in, two review warnings.
func wdDay() workhours.Day {
	at := func(hh int) time.Time { return time.Date(2026, 6, 17, hh, 0, 0, 0, wdZone) }
	in := &workhours.DayPunch{ID: wdPunchIn, At: at(9), Direction: parity.In, VenueID: gridVenue, VenueName: "Sliema", Channel: "nfc", Class: parity.Counted}
	out := &workhours.DayPunch{ID: wdPunchOut, At: at(17), Direction: parity.Out, VenueID: gridVenue, VenueName: "Sliema", Channel: "qr",
		Class: parity.Pending, Approval: workhours.Pending}
	peer := &workhours.DayPunch{ID: wdPunchPeer, At: at(19), Direction: parity.Out, VenueID: uuid.New(), VenueName: "Partner Kitchen",
		Partner: true, Channel: "qr", Class: parity.Counted}
	row := workhours.Row{EmployeeID: whPersonA, Name: "Maria Borg", Total: 480}
	row.Cells = whCells()
	row.Cells[2].Minutes = 480
	return workhours.Day{Date: wdWednesday, Mode: workhours.DayUnit, Zone: wdZone, Window: true,
		Start: time.Date(2026, 6, 17, 5, 0, 0, 0, wdZone), End: time.Date(2026, 6, 18, 5, 0, 0, 0, wdZone), Cutoff: 5 * time.Hour,
		Row: row, Position: "Cook", Worked: 480,
		Rows: []workhours.DayRow{{In: in, Out: out}, {Out: peer}},
		Warnings: []parity.Warning{{Kind: parity.ParityMismatch, PunchID: [16]byte(wdPunchOut), At: at(17), Role: parity.Out, Direction: parity.In},
			{Kind: parity.EmployeeDirection, PunchID: [16]byte(wdPunchIn), At: at(9)}},
		Shifts: []workhours.DayShift{{Start: 540, End: 1020, Unit: "Sliema"}},
	}
}

// wdWorld is the browser and its fakes.
type wdWorld struct {
	b     *browser
	day   *fakeWorkDay
	leave *fakeWorkDayLeave
	void  *fakeVoidable
	voids *fakeVoid
	days  *fakeBusinessDays
	// M17-30: the manual dialog's and the decision's domains, and FD-1's switch (on unless off is set).
	manual  *fakeWorkDayManual
	reviews *fakeWorkDayReviews
	off     bool
	// grid is the grid read the refreshed footer comes from (M17-30's review, N1).
	grid *fakeWorkHoursGrid
}

func (w *wdWorld) on() bool { return !w.off }

func newWDWorld(t *testing.T, role string, scope permission.Scope, suspended bool, d workhours.Day) *wdWorld {
	t.Helper()
	return newWDWorldLogged(t, role, scope, suspended, d, slog.New(slog.DiscardHandler))
}

func newWDWorldLogged(t *testing.T, role string, scope permission.Scope, suspended bool, d workhours.Day, log *slog.Logger) *wdWorld {
	t.Helper()
	w := &wdWorld{day: &fakeWorkDay{day: d}, leave: &fakeWorkDayLeave{}, void: &fakeVoidable{answer: everyVoidable},
		voids: &fakeVoid{}, days: &fakeBusinessDays{}, manual: newFakeWorkDayManual(), reviews: &fakeWorkDayReviews{},
		grid: &fakeWorkHoursGrid{grid: whWeek()}}
	deps := WorkHoursDeps{Grid: w.grid, Units: newGrid(), On: func(uuid.UUID) bool { return w.on() },
		Day: w.day, Leave: w.leave, Voidable: w.void, UnknownPerson: errWDUnknown, Manual: w.manual, Reviews: w.reviews}
	records := newFakeLedger()
	h, err := NewAdminAuth(leaveAdmins(role, scope, suspended), &fakeTrail{}, records, records, &fakeReviewer{}, &fakeStaff{}, &fakeInviter{}, &fakeVenues{},
		&fakePlaques{}, &fakeRecorder{}, newFakeRules(), newFakeScribe(), newFakeBooks(), newFakeAccount(), newFakeBrands(),
		newFakeBrandWriter(), nil, &fakeNotices{}, adminTestConfig(), log,
		ShiftGrid(newGrid()), WorkHours(deps), PunchVoids(w.voids), BusinessDays(w.days))
	if err != nil {
		t.Fatalf("NewAdminAuth: %v", err)
	}
	r := chi.NewRouter()
	h.Mount(r)
	registerPanel(r, h)
	w.b = newBrowser(t, r)
	w.b.cookies[adminauth.CookieName] = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	return w
}

// hx is do with the script's header (and any extra headers).
func (w *wdWorld) hx(method, path string, form url.Values, headers map[string]string) *httptest.ResponseRecorder {
	b := w.b
	b.t.Helper()
	path = b.withBinding(method, path)
	var req *http.Request
	if form == nil {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	req.RemoteAddr = b.ip
	if method == http.MethodPost {
		req.Header.Set("Origin", b.origin)
	}
	req.Header.Set("HX-Request", "true")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	for name, value := range b.cookies {
		req.AddCookie(&http.Cookie{Name: name, Value: value})
	}
	rec := httptest.NewRecorder()
	b.h.ServeHTTP(rec, req)
	return rec
}

func wdQuery(unit, employee uuid.UUID, mode string) url.Values {
	return url.Values{"employee": {employee.String()}, "day": {wdWednesday.String()}, "unit": {unit.String()}, "mode": {mode}}
}

func wdURL(unit, employee uuid.UUID, mode string) string {
	return workDayHref + "?" + wdQuery(unit, employee, mode).Encode()
}

// TestWorkDay_TheRoutesAreInTheInventory (Kabul 1's route class, 3, security (h)): the read and the bin are scoped, the two day-start
// presses head office's; every write is in mountWriting's main group, so TestPanelWrites_EveryInventoriedWriteIsInTheSuspensionWalk
// walks them.
func TestWorkDay_TheRoutesAreInTheInventory(t *testing.T) {
	for key, want := range map[string]scopeClass{
		routeKey(http.MethodGet, workDayHref):             scopeScoped,
		routeKey(http.MethodPost, workDayVoidHref):        scopeScoped,
		routeKey(http.MethodPost, workDayStartOnlyHref):   scopeHeadOffice,
		routeKey(http.MethodPost, workDayStartOnwardHref): scopeHeadOffice,
	} {
		if got := panelRouteScopes[key]; got != want {
			t.Errorf("%s is %s, want %s", key, got, want)
		}
	}
}

// TestWorkDay_TheWritesStopWhileSuspended (security (h)): a suspended business's bin and day-start presses are refused
// before any domain call.
func TestWorkDay_TheWritesStopWhileSuspended(t *testing.T) {
	w := newWDWorld(t, "owner", ownerScope(), true, wdDay())
	for _, href := range []string{workDayVoidHref, workDayStartOnlyHref, workDayStartOnwardHref} {
		form := wdQuery(gridVenue, whPersonA, "unit")
		form.Set("id", wdPunchIn.String())
		form.Set("reason", "a duplicate")
		form.Set("cutoff", "06:00")
		if res := w.hx(http.MethodPost, href, form, nil); res.Code != http.StatusForbidden {
			t.Errorf("POST %s while suspended: %d, want 403", href, res.Code)
		}
	}
	if w.voids.n() != 0 || len(w.days.exceptions)+len(w.days.histories) != 0 || len(w.day.asked) != 0 {
		t.Errorf("a suspended press reached the domain: %d voids, %d day starts, %d reads", w.voids.n(),
			len(w.days.exceptions)+len(w.days.histories), len(w.day.asked))
	}
}

// TestWorkDay_OneBodyForThePersonsThreeCasesBeforeAnyLeaveRead (Kabul 1, security (c)): a person the reader does not
// find in the unit's week row set (out of scope, in no row, not there), a person id that is not an id and an
// out-of-scope unit answer the same 404 bytes -- and none of them reaches leave or the void.
func TestWorkDay_OneBodyForThePersonsThreeCasesBeforeAnyLeaveRead(t *testing.T) {
	w := newWDWorld(t, "manager", branchScope(gridVenue), false, wdDay())
	w.day.err = errWDUnknown
	unknown := w.hx(http.MethodGet, wdURL(gridVenue, uuid.New(), "unit"), nil, nil)
	notAnID := w.hx(http.MethodGet, workDayHref+"?employee=nope&day="+wdWednesday.String()+"&unit="+gridVenue.String(), nil, nil)
	outside := w.hx(http.MethodGet, wdURL(gridOther, whPersonA, "unit"), nil, nil)
	for name, res := range map[string]*httptest.ResponseRecorder{"not a person": unknown, "not an id": notAnID, "out of scope unit": outside} {
		if res.Code != http.StatusNotFound || res.Body.String() != unknown.Body.String() {
			t.Errorf("%s: %d, a body different from the unknown person's", name, res.Code)
		}
	}
	if w.leave.asked != 0 || len(w.void.asked) != 0 {
		t.Errorf("a refused person reached leave %d and the void %d time(s)", w.leave.asked, len(w.void.asked))
	}
	if !strings.Contains(unknown.Body.String(), "This unit is not available") {
		t.Error("the 404 is not the page's one answer")
	}
	// The gate's order: the out-of-scope unit never reached the reader (the not-an-id never did either).
	if len(w.day.asked) != 1 {
		t.Errorf("the reader was asked %d time(s), want once (the unknown person alone)", len(w.day.asked))
	}
}

// TestWorkDay_TheBinsAreTheVoidsOwnAnswer (Kabul 10, security (b)): a bin is drawn exactly where Voidable says ClassVoided; a
// group the void answers ErrUnknownRecord (or any error) draws none and the modal is not an error; a partner punch is
// never asked and never drawn a bin; the linked manager's own record draws its sentence.
func TestWorkDay_TheBinsAreTheVoidsOwnAnswer(t *testing.T) {
	tests := []struct {
		name   string
		answer func([]uuid.UUID) ([]void.Row, error)
		bins   map[uuid.UUID]bool
		own    bool
	}{
		{"every own punch voidable", everyVoidable, map[uuid.UUID]bool{wdPunchIn: true, wdPunchOut: true}, false},
		{"one voidable, one needs a decision", func(ids []uuid.UUID) ([]void.Row, error) {
			return []void.Row{{ID: wdPunchIn, Class: void.ClassVoided}, {ID: wdPunchOut, Class: void.ClassNeedsDecision}}, nil
		}, map[uuid.UUID]bool{wdPunchIn: true}, false},
		{"the linked manager's own record", func(ids []uuid.UUID) ([]void.Row, error) {
			return []void.Row{{ID: wdPunchIn, Class: void.ClassOwnRecord}, {ID: wdPunchOut, Class: void.ClassOwnRecord}}, nil
		}, map[uuid.UUID]bool{}, true},
		{"a record out of scope drops the group", func([]uuid.UUID) ([]void.Row, error) { return nil, void.ErrUnknownRecord }, map[uuid.UUID]bool{}, false},
		{"the switch is off", func([]uuid.UUID) ([]void.Row, error) { return nil, void.ErrNotAvailable }, map[uuid.UUID]bool{}, false},
		{"the question failed", func([]uuid.UUID) ([]void.Row, error) { return nil, errors.New("boom") }, map[uuid.UUID]bool{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWDWorld(t, "owner", ownerScope(), false, wdDay())
			w.void.answer = tt.answer
			res := w.hx(http.MethodGet, wdURL(gridVenue, whPersonA, "unit"), nil, nil)
			if res.Code != http.StatusOK {
				t.Fatalf("GET: %d", res.Code)
			}
			body := res.Body.String()
			for _, id := range []uuid.UUID{wdPunchIn, wdPunchOut, wdPunchPeer} {
				// The bin is the void's reason box (a pending record's Approve and Reject carry its id too, M17-30).
				drawn := strings.Contains(body, `id="work-day-reason-`+id.String()+`"`)
				if drawn != tt.bins[id] {
					t.Errorf("punch %s: bin drawn %v, the void's answer says %v", id, drawn, tt.bins[id])
				}
			}
			if len(w.void.asked) != 1 || len(w.void.asked[0]) != 2 {
				t.Errorf("the void was asked %v, want one group of the two own punches", w.void.asked)
			}
			for _, id := range w.void.asked[0] {
				if id == wdPunchPeer {
					t.Error("the partner punch was asked")
				}
			}
			if got := strings.Contains(body, html.EscapeString(voidSentenceOwn)); got != tt.own {
				t.Errorf("the own-record sentence drawn %v, want %v", got, tt.own)
			}
		})
	}
}

// TestVoidButtons_OneGroupsRefusalKeepsTheOthers (security (b)): per (person, week) group -- one group's 404 drops its
// own buttons only.
func TestVoidButtons_OneGroupsRefusalKeepsTheOthers(t *testing.T) {
	a, b := uuid.New(), uuid.New()
	f := &fakeVoidable{answer: func(ids []uuid.UUID) ([]void.Row, error) {
		if ids[0] == a {
			return nil, void.ErrUnknownRecord
		}
		return everyVoidable(ids)
	}}
	got := voidButtons(context.Background(), f, nil, []voidGroup{{ids: []uuid.UUID{a}}, {ids: []uuid.UUID{b}}}, func(err error) {
		t.Errorf("a 404 was logged as a failure: %v", err)
	})
	if _, ok := got[a]; ok || got[b] != void.ClassVoided || len(f.asked) != 2 {
		t.Errorf("buttons %v after %d question(s), want b's alone after two", got, len(f.asked))
	}
}

// TestWorkDay_TheModalDrawsTheDay (Kabul 2, 8, 9, 13): the window, the review panel with its count and words, the
// list in the recorded directions (a missing check-in said), the pending side's tone, the channel chips (none on the
// partner row), the planned slice, the footer's Worked from the row, and the suggestion for the orphan.
func TestWorkDay_TheModalDrawsTheDay(t *testing.T) {
	d := wdDay()
	d.Suggestions = []workhours.DaySuggestion{{Row: 1, At: time.Date(2026, 6, 17, 11, 0, 0, 0, wdZone), VenueID: gridVenue}}
	d.Rows[1].Out.Approval = workhours.Rejected
	w := newWDWorld(t, "owner", ownerScope(), false, d)
	body := w.hx(http.MethodGet, wdURL(gridVenue, whPersonA, "unit"), nil, nil).Body.String()
	for _, want := range []string{
		"Maria Borg", "Cook", "Work day: 05:00 → 05:00 next day", `value="05:00"`, "Only this day", "From this day onwards",
		"2 punches to review", "The hours never change on their own", "Only this unit's punches are listed.", "Recorded as a check-in, but it pairs as a check-out.",
		"The employee chose this direction.", "Missing check in", "wh-day-side--pending", ">NFC<", ">QR<", "Partner Kitchen",
		"09:00 → 17:00 · Sliema", `data-work-day-worked`, "8h 0m", "Suggested check-in: 11:00, from the planned shift.",
		`role="status" data-work-day-suggest`, "+ Add manual", "wh-day-side--rejected",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the modal lacks %q", want)
		}
	}
	if strings.Contains(body, "wh-day-band") {
		t.Error("unit mode drew the elsewhere band")
	}
	if strings.Count(body, ">QR<") != 1 {
		t.Error("the partner row drew its channel chip (K-39: no evidence)")
	}
}

// TestWorkDay_ElsewhereModeHasTheBandAndNoReview (Kabul 11, 16, Q99 (b)): the band names the one venue, no review panel; a
// branch reader's unseen venue is its sentence with the minutes.
func TestWorkDay_ElsewhereModeHasTheBandAndNoReview(t *testing.T) {
	d := wdDay()
	d.Mode, d.ScopedTo, d.ElsewhereVenues = workhours.DayElsewhere, "Gzira", []string{"Gzira"}
	d.Hidden = []workhours.DayVenue{{Name: "Mosta", Minutes: 150}}
	w := newWDWorld(t, "manager", branchScope(gridVenue), false, d)
	body := w.hx(http.MethodGet, wdURL(gridVenue, whPersonA, "elsewhere"), nil, nil).Body.String()
	for _, want := range []string{"Worked at Gzira", "Counts on Gzira&#39;s Work Hours.", "These punches are on Mosta&#39;s Work Hours (2h 30m).", "wh-elsewhere"} {
		if !strings.Contains(body, want) {
			t.Errorf("the elsewhere modal lacks %q", want)
		}
	}
	if strings.Contains(body, "to review") || strings.Contains(body, "data-work-day-review") {
		t.Error("elsewhere mode drew the review panel")
	}
	if w.day.asked[0].Mode != workhours.DayElsewhere {
		t.Errorf("the reader was asked mode %d", w.day.asked[0].Mode)
	}
}

// weekLockedVoidable is the void's answer in a locked unit-week: ClassWeekLocked for every id.
func weekLockedVoidable(ids []uuid.UUID) ([]void.Row, error) {
	rows := make([]void.Row, len(ids))
	for i, id := range ids {
		rows[i] = void.Row{ID: id, Class: void.ClassWeekLocked}
	}
	return rows, nil
}

// TestWorkDay_TheLockClosesTheWrites (Kabul 3, 5, 10, 13): a locked day draws its sentence (head office's names where to
// unlock), no bin -- the void answers ClassWeekLocked on the records' own unit-week --, no suggestion and no
// "+ Add manual", the day start's presses closed; leave is asked with the lock. A branch reader gets the shorter
// sentence and a read-only pill.
func TestWorkDay_TheLockClosesTheWrites(t *testing.T) {
	d := wdDay()
	d.Locked = true
	d.Suggestions = []workhours.DaySuggestion{{Row: 1, At: time.Date(2026, 6, 17, 11, 0, 0, 0, wdZone), VenueID: gridVenue}}
	head := newWDWorld(t, "owner", ownerScope(), false, d)
	head.void.answer = weekLockedVoidable
	body := head.hx(http.MethodGet, wdURL(gridVenue, whPersonA, "unit"), nil, nil).Body.String()
	if !strings.Contains(body, workDayLockedHeadOffice) {
		t.Error("head office's lock sentence is missing")
	}
	for _, refused := range []string{`name="reason"`, "Suggested check-in", "+ Add manual"} {
		if strings.Contains(body, refused) {
			t.Errorf("a locked day drew %q", refused)
		}
	}
	if !strings.Contains(body, `disabled>Only this day`) || !strings.Contains(body, `disabled>From this day onwards`) {
		t.Error("the day start's presses are open in a locked week")
	}
	if len(head.leave.locks) != 1 || !head.leave.locks[0] {
		t.Errorf("leave was asked with the lock %v, want true", head.leave.locks)
	}

	branch := newWDWorld(t, "manager", branchScope(gridVenue), false, d)
	branch.void.answer = weekLockedVoidable
	body = branch.hx(http.MethodGet, wdURL(gridVenue, whPersonA, "unit"), nil, nil).Body.String()
	if !strings.Contains(body, workDayLockedBranch) || strings.Contains(body, workDayLockedHeadOffice) {
		t.Error("the branch's lock sentence is not its own")
	}
	if strings.Contains(body, "Only this day") || !strings.Contains(body, `class="wh-day-pill"`) {
		t.Error("the branch was drawn the day start's editor, not its pill")
	}
}

// TestWorkDay_TheBinIsTheVoidsClassAlone (LOW-1, choice 11): the modal's lock flag is not a second gate on the bin --
// the void's class is. A record whose own unit-week is locked draws no bin in a modal whose flag is open (a visitor's
// home week, the page's lock), and the flag alone removes no bin the void would draw.
func TestWorkDay_TheBinIsTheVoidsClassAlone(t *testing.T) {
	for _, tt := range []struct {
		name   string
		locked bool
		answer func([]uuid.UUID) ([]void.Row, error)
		bin    bool
	}{
		{"open flag, the record's week locked", false, weekLockedVoidable, false},
		{"open flag, voidable", false, everyVoidable, true},
		{"locked flag, the record's week locked", true, weekLockedVoidable, false},
		// The flag is not asked: were the void to answer yes, the bin is drawn (the write would void). A second copy of
		// the lock on the flag fails here.
		{"locked flag, voidable", true, everyVoidable, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			d := wdDay()
			d.Locked = tt.locked
			w := newWDWorld(t, "owner", ownerScope(), false, d)
			w.void.answer = tt.answer
			body := w.hx(http.MethodGet, wdURL(gridVenue, whPersonA, "unit"), nil, nil).Body.String()
			if got := strings.Contains(body, `name="id" value="`+wdPunchIn.String()+`"`); got != tt.bin {
				t.Errorf("bin drawn %v, want %v", got, tt.bin)
			}
		})
	}
}

// TestWorkDay_TimesAreTheBusinessZones (Kabul 12, security (f)): the browser's zone, language or a tz parameter change
// nothing -- the same bytes, and the 09:00 Malta check-in reads 09:00 (07:00 UTC).
func TestWorkDay_TimesAreTheBusinessZones(t *testing.T) {
	w := newWDWorld(t, "owner", ownerScope(), false, wdDay())
	plain := w.hx(http.MethodGet, wdURL(gridVenue, whPersonA, "unit"), nil, nil).Body.String()
	other := w.hx(http.MethodGet, wdURL(gridVenue, whPersonA, "unit")+"&tz=America%2FNew_York", nil,
		map[string]string{"Accept-Language": "en-US", "Time-Zone": "America/New_York", "Sec-CH-Prefers-Color-Scheme": "dark"}).Body.String()
	if plain != other {
		t.Error("another browser zone changed the modal")
	}
	if !strings.Contains(plain, ">09:00<") || strings.Contains(plain, ">07:00<") {
		t.Error("the check-in is not drawn in the business's zone")
	}
}

// TestWorkDay_TheLeaveSection (Kabul 4, 5, 6): a punched day draws its help sentence; a planned label "Planned:" with Confirm
// beside Remove; in a locked week a real record's Remove is closed with the lock's sentence and a planned label's
// Remove stays open. The presses post to leave's own routes, so RefusalFor's withheld sentence is theirs
// (TestLeaveWrite_EveryRefusalHasItsStatusAndSentence).
func TestWorkDay_TheLeaveSection(t *testing.T) {
	punched := leave.QuickLeave{DayTypes: leave.DayTypes{Markable: true, Types: []leave.DayType{{Code: leaverules.Annual, Reason: leaverules.ReasonPunched}}}}
	w := newWDWorld(t, "owner", ownerScope(), false, wdDay())
	w.leave.quick = punched
	body := w.hx(http.MethodGet, wdURL(gridVenue, whPersonA, "unit"), nil, nil).Body.String()
	if !strings.Contains(body, html.EscapeString(workDayPunchedHelp)) {
		t.Error("the punched day's help sentence is missing")
	}

	planned := leave.QuickLeave{DayTypes: leave.DayTypes{Markable: true, Active: leaverules.WeeklyOff}, ActiveID: wdRecord, ActiveStatus: leaverules.Planned}
	w.leave.quick = planned
	body = w.hx(http.MethodGet, wdURL(gridVenue, whPersonA, "unit"), nil, nil).Body.String()
	for _, want := range []string{"Planned:", ">Confirm</button>", `action="` + leaveConfirmHref, "Planned: Weekly Off"} {
		if !strings.Contains(body, want) {
			t.Errorf("a planned label lacks %q", want)
		}
	}

	d := wdDay()
	d.Locked = true
	locked := newWDWorld(t, "owner", ownerScope(), false, d)
	locked.leave.quick = leave.QuickLeave{DayTypes: leave.DayTypes{Markable: true, Active: leaverules.Annual}, ActiveID: wdRecord, ActiveStatus: leaverules.Approved}
	body = locked.hx(http.MethodGet, wdURL(gridVenue, whPersonA, "unit"), nil, nil).Body.String()
	if !strings.Contains(body, `data-leave-remove disabled aria-describedby="leave-quick-locked"`) || !strings.Contains(body, `data-leave-locked>`+workDayLockedHeadOffice) {
		t.Error("a locked real record's Remove is not closed with the lock's sentence")
	}
	locked.leave.quick = planned
	body = locked.hx(http.MethodGet, wdURL(gridVenue, whPersonA, "unit"), nil, nil).Body.String()
	if strings.Contains(body, `data-leave-remove disabled`) || !strings.Contains(body, `data-leave-confirm disabled`) {
		t.Error("a locked planned label: Remove must stay open and Confirm be closed")
	}
}

// TestWorkDay_ABranchReaderSeesNoWithheldLimit (M17-35 Kabul 6: "Şube okuyucusu hastalık/doğum/ücretsiz kilidinin tipli
// cümlesini hiçbir yolda görmez"): the modal passes the leave component's sentence and adds none -- given the three limits
// open (what the domain answers a branch), a branch reader's modal carries none of the three typed sentences, while head
// office's, given the same limits closed, draws all three (CONTROL: the sentences exist on this surface). The rule that a
// branch gets them open is the domain's, proved there (RefusalFor; TestDayTypes_TheConditionalCells); this world's
// Resolved is built by hand, so its Actor is the zero one and the actor's id is not measured here.
func TestWorkDay_ABranchReaderSeesNoWithheldLimit(t *testing.T) {
	typed := []string{"Sick leave limit reached", "Maternity leave used", "Unpaid opens once annual leave is used up"}
	codes := []struct {
		code   leaverules.Code
		reason leaverules.Reason
	}{{leaverules.Sick, leaverules.ReasonSickLimit}, {leaverules.Maternity, leaverules.ReasonMaternityLimit}, {leaverules.Unpaid, leaverules.ReasonUnpaidLocked}}
	headQ := leave.QuickLeave{DayTypes: leave.DayTypes{Markable: true}}
	branchQ := leave.QuickLeave{DayTypes: leave.DayTypes{Markable: true}}
	for _, c := range codes {
		headQ.Types = append(headQ.Types, leave.DayType{Code: c.code, Reason: c.reason})
		branchQ.Types = append(branchQ.Types, leave.DayType{Code: c.code, Open: true})
	}

	head := newWDWorld(t, "owner", ownerScope(), false, wdDay())
	head.leave.quick = headQ
	body := head.hx(http.MethodGet, wdURL(gridVenue, whPersonA, "unit"), nil, nil).Body.String()
	for _, s := range typed {
		if !strings.Contains(body, s) {
			t.Errorf("CONTROL: head office's modal lacks %q", s)
		}
	}

	branch := newWDWorld(t, "manager", branchScope(gridVenue), false, wdDay())
	branch.leave.quick = branchQ
	body = branch.hx(http.MethodGet, wdURL(gridVenue, whPersonA, "unit"), nil, nil).Body.String()
	for _, s := range append(typed, "sick leave limit", "maternity leave limit", "data-leave-reasons") {
		if strings.Contains(body, s) {
			t.Errorf("a branch reader's modal carries %q", s)
		}
	}
	if branch.leave.quickCalls == 0 {
		t.Fatal("PREMISE: the branch reader's modal did not ask the leave component")
	}
}

// TestWorkDay_NoSuggestionWithoutTheRightToAdd (M17-35 Kabul 13: "öneri satırı yalnız ekleme yetkisi olan ... günde"): a
// branch manager of Valletta has ActManualPunchAdd at Valletta and not at Sliema, so a suggestion at Sliema draws no
// line and no Accept. CONTROL: the same suggestion at Valletta is drawn.
func TestWorkDay_NoSuggestionWithoutTheRightToAdd(t *testing.T) {
	branch := permission.Actor{Role: permission.RoleManager, Scope: branchScope(gridVenue)}
	for _, c := range []struct {
		name  string
		venue uuid.UUID
		want  bool
	}{{"CONTROL: a venue of the branch", gridVenue, true}, {"a venue outside the branch", gridOther, false}} {
		t.Run(c.name, func(t *testing.T) {
			if got := permission.Decide(branch, permission.ActManualPunchAdd, permission.Target{Locations: []uuid.UUID{c.venue}}).Allow; got != c.want {
				t.Fatalf("PREMISE: the branch manager may add at the venue: %v, want %v", got, c.want)
			}
			d := wdDay()
			d.Suggestions = []workhours.DaySuggestion{{Row: 1, At: time.Date(2026, 6, 17, 11, 0, 0, 0, wdZone), VenueID: c.venue}}
			w := newWDWorld(t, "manager", branchScope(gridVenue), false, d)
			body := w.hx(http.MethodGet, wdURL(gridVenue, whPersonA, "unit"), nil, nil).Body.String()
			if got := strings.Contains(body, "Suggested check-in: 11:00"); got != c.want {
				t.Errorf("the suggestion line drawn %v, want %v", got, c.want)
			}
			if !c.want && strings.Contains(body, "data-work-day-accept") {
				t.Error("an Accept is drawn without the right to add")
			}
		})
	}
}

// TestWorkDay_ARejectedReasonIsTheWritersAlone (Kabul 7, Q95 (a)): the rejected line names the type and "Rejected";
// the reason only where the domain says it is shown.
func TestWorkDay_ARejectedReasonIsTheWritersAlone(t *testing.T) {
	w := newWDWorld(t, "manager", branchScope(gridVenue), false, wdDay())
	w.leave.rejected = []leave.Rejected{
		{ID: uuid.New(), Code: leaverules.Annual, From: wdWednesday, Through: wdWednesday, Reason: "shown reason", ReasonShown: true},
		{ID: uuid.New(), Code: leaverules.DayOff, From: wdWednesday, Through: wdWednesday.AddDays(1), Reason: "", ReasonShown: false},
	}
	body := w.hx(http.MethodGet, wdURL(gridVenue, whPersonA, "unit"), nil, nil).Body.String()
	if strings.Count(body, "data-work-day-rejected") != 2 || !strings.Contains(body, "shown reason") || !strings.Contains(body, "Day Off") {
		t.Error("the rejected lines are not drawn as the domain answered")
	}
}

// TestWorkDay_AVoidNeedsAReasonAndRefreshesTheRow (Kabul 10, 14): an empty reason is refused before the write; a press
// with one reaches the void once and answers the modal with the person's grid row out of band.
func TestWorkDay_AVoidNeedsAReasonAndRefreshesTheRow(t *testing.T) {
	w := newWDWorld(t, "owner", ownerScope(), false, wdDay())
	form := wdQuery(gridVenue, whPersonA, "unit")
	form.Set("id", wdPunchIn.String())
	form.Set("reason", "   ")
	if res := w.hx(http.MethodPost, workDayVoidHref, form, nil); res.Code != http.StatusBadRequest || !strings.Contains(res.Body.String(), voidSentenceUnreadable) {
		t.Errorf("an empty reason: %d", res.Code)
	}
	if w.voids.n() != 0 {
		t.Fatal("an empty reason reached the void")
	}
	form.Set("reason", "a duplicate punch")
	res := w.hx(http.MethodPost, workDayVoidHref, form, nil)
	if res.Code != http.StatusOK || w.voids.n() != 1 || w.voids.singles[0] != wdPunchIn || w.voids.reasons[0] != "a duplicate punch" {
		t.Fatalf("a void with its reason: %d, %v", res.Code, w.voids.singles)
	}
	body := res.Body.String()
	if !strings.Contains(body, workDayVoided) || !strings.Contains(body, `id="work-hours-row-`+whPersonA.String()+`"`) || !strings.Contains(body, `hx-swap-oob="true"`) {
		t.Error("the void's answer lacks the modal's outcome or the grid row out of band")
	}
	if len(w.day.asked) != 3 {
		t.Errorf("the day was read %d time(s), want the gate's two and the refresh", len(w.day.asked))
	}

	w.voids.err = void.ErrAlreadyVoided
	if res := w.hx(http.MethodPost, workDayVoidHref, form, nil); res.Code < 400 {
		t.Errorf("a refused void answered %d", res.Code)
	}
}

// TestWorkDay_TheDayStartIsHeadOfficesAndSaysItsOutcome (Kabul 3): "Only this day" writes the person's exception on
// the day, "From this day onwards" the dated history from it; the outcome is the business day block's sentence. A
// branch manager's press meets the scope gate and the service is never asked.
func TestWorkDay_TheDayStartIsHeadOfficesAndSaysItsOutcome(t *testing.T) {
	w := newWDWorld(t, "owner", ownerScope(), false, wdDay())
	form := wdQuery(gridVenue, whPersonA, "unit")
	form.Set("cutoff", "06:00")
	res := w.hx(http.MethodPost, workDayStartOnlyHref, form, nil)
	if res.Code != http.StatusOK || len(w.days.exceptions) != 1 || w.days.exceptions[0].Day != wdWednesday ||
		w.days.exceptions[0].EmployeeID != whPersonA || *w.days.exceptions[0].Value != 6*time.Hour {
		t.Fatalf("only this day: %d, %+v", res.Code, w.days.exceptions)
	}
	if !strings.Contains(res.Body.String(), "The business day setting below is what is now on file.") {
		t.Error("the saved outcome is not the block's sentence")
	}
	res = w.hx(http.MethodPost, workDayStartOnwardHref, form, nil)
	if res.Code != http.StatusOK || len(w.days.histories) != 1 || w.days.histories[0].From != wdWednesday {
		t.Fatalf("from this day onwards: %d, %+v", res.Code, w.days.histories)
	}
	w.days.datedErr = tenant.ErrOwnCardField
	res = w.hx(http.MethodPost, workDayStartOnlyHref, form, nil)
	if res.Code != http.StatusForbidden || !strings.Contains(res.Body.String(), "their business day is the owner&#39;s to change") {
		t.Errorf("the linked manager's own row: %d", res.Code)
	}
	// B1: "from this day onwards" from an open week meets a later locked one -- the refusal names THAT week and its unit
	// (the lock's own sentence, weekLockedSentence; a unit the session's list does not hold is not named), and the lock's
	// two sibling refusals are answers with their sentences.
	later := tenant.UnitWeek{Unit: tenant.Unit{LocationID: gridVenue}, Week: workweek.WeekOf(wdWednesday.AddDays(7))}
	for _, tt := range []struct {
		name   string
		err    error
		status int
		want   string
	}{
		// M17-31 Kabul 7f: the sentence names the unit as the session's unit list spells it.
		{"a later locked week", fmt.Errorf("x: %w", tenant.Locked(later)), http.StatusConflict,
			"Week of 22 Jun at Valletta is locked. Nothing was changed. " + weekHintHeadOffice},
		{"a later locked week of a unit the list does not hold", fmt.Errorf("x: %w", tenant.Locked(tenant.UnitWeek{
			Unit: tenant.Unit{LocationID: uuid.New()}, Week: later.Week})), http.StatusConflict,
			"Week of 22 Jun is locked. Nothing was changed. " + weekHintHeadOffice},
		{"a locker holds the key", fmt.Errorf("x: %w", tenant.ErrUnitBusy), http.StatusServiceUnavailable,
			weekSentenceBusy + " Nothing was changed."},
		{"the unit moved under the write", fmt.Errorf("x: %w", tenant.ErrUnitChanged), http.StatusConflict,
			weekSentenceChanged + " Nothing was changed."},
	} {
		w.days.datedErr = tt.err
		res = w.hx(http.MethodPost, workDayStartOnwardHref, form, nil)
		if res.Code != tt.status || !strings.Contains(res.Body.String(), `data-work-day-problem>`+html.EscapeString(tt.want)) {
			t.Errorf("%s: %d, want %d with %q", tt.name, res.Code, tt.status, tt.want)
		}
		if strings.Contains(res.Body.String(), "data-work-day-problem>"+html.EscapeString(workDayLockedHeadOffice)) {
			t.Errorf("%s: drawn with the modal's generic lock sentence", tt.name)
		}
	}

	branch := newWDWorld(t, "manager", branchScope(gridVenue), false, wdDay())
	if res := branch.hx(http.MethodPost, workDayStartOnlyHref, form, nil); res.Code != http.StatusForbidden {
		t.Errorf("a branch manager's press: %d, want 403", res.Code)
	}
	if len(branch.days.exceptions) != 0 || len(branch.day.asked) != 0 {
		t.Error("a branch manager's press reached the service or the reader")
	}
}

// TestWorkHours_TheCellsOpenTheDayModal (Kabul 14: the row ids the refresh swaps): with the day reader wired the cells are buttons that fetch the modal,
// the elsewhere box is its own button, the rows carry their ids for the refresh and the page loads its one script.
func TestWorkHours_TheCellsOpenTheDayModal(t *testing.T) {
	w := newWDWorld(t, "owner", ownerScope(), false, wdDay())
	body := whGET(t, w.b, whURL(gridVenue), http.StatusOK)
	for _, want := range []string{
		`<button type="button" class="wh-cell wh-press`, `hx-get="/admin/work-hours/day?`, "mode=elsewhere",
		`id="work-hours-row-` + whPersonA.String() + `"`, `<dialog id="work-day"`, "/static/js/workhours.js", "/static/vendor/htmx.min.js",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
}

// TestWorkDay_TheLogCarriesNoReason (Kabul 7, security (e)): neither a void's reason (saved or refused) nor a rejected leave's
// reason reaches the log.
func TestWorkDay_TheLogCarriesNoReason(t *testing.T) {
	var logs bytes.Buffer
	w := newWDWorldLogged(t, "owner", ownerScope(), false, wdDay(), slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	w.leave.rejected = []leave.Rejected{{ID: uuid.New(), Code: leaverules.Annual, From: wdWednesday, Through: wdWednesday,
		Reason: "LEAVE-REASON-TEXT", ReasonShown: true}}
	w.hx(http.MethodGet, wdURL(gridVenue, whPersonA, "unit"), nil, nil)
	form := wdQuery(gridVenue, whPersonA, "unit")
	form.Set("id", wdPunchIn.String())
	form.Set("reason", "VOID-REASON-TEXT")
	w.hx(http.MethodPost, workDayVoidHref, form, nil)
	w.voids.err = void.ErrAlreadyVoided
	w.hx(http.MethodPost, workDayVoidHref, form, nil)
	w.voids.err = errors.New("boom")
	w.hx(http.MethodPost, workDayVoidHref, form, nil)
	if strings.Contains(logs.String(), "VOID-REASON-TEXT") || strings.Contains(logs.String(), "LEAVE-REASON-TEXT") {
		t.Errorf("a reason reached the log:\n%s", logs.String())
	}
	if !strings.Contains(logs.String(), "panel void refused") {
		t.Error("CONTROL: the refusal was not logged at all")
	}
}

// TestWorkDay_AVoidOfARecordTheModalDoesNotListIsTheDoorsOne404 (N3): the bin's press names a record the day does not
// list -- another person's, another day's, or the partner venue's row (listed for head office, never voidable) -- and
// the answer is the door's 404 bytes, before the reason is read and before the void is asked.
func TestWorkDay_AVoidOfARecordTheModalDoesNotListIsTheDoorsOne404(t *testing.T) {
	w := newWDWorld(t, "owner", ownerScope(), false, wdDay())
	door := w.hx(http.MethodGet, wdURL(uuid.New(), whPersonA, "unit"), nil, nil)
	if door.Code != http.StatusNotFound {
		t.Fatalf("PREMISE: the door's 404: %d", door.Code)
	}
	for name, id := range map[string]uuid.UUID{"a record not listed": uuid.New(), "the partner's row": wdPunchPeer} {
		form := wdQuery(gridVenue, whPersonA, "unit")
		form.Set("id", id.String())
		form.Set("reason", "")
		res := w.hx(http.MethodPost, workDayVoidHref, form, nil)
		if res.Code != http.StatusNotFound || res.Body.String() != door.Body.String() {
			t.Errorf("%s: %d, a body different from the door's", name, res.Code)
		}
	}
	if w.voids.n() != 0 {
		t.Error("a record the modal does not list reached the void")
	}
}

// TestWorkDay_ADayWithoutItsZoneIsAnError (N6, Kabul 12): the reader's answer without the business's zone is a 500,
// never a modal in UTC; the log line names no person and no time.
func TestWorkDay_ADayWithoutItsZoneIsAnError(t *testing.T) {
	var logs bytes.Buffer
	d := wdDay()
	d.Zone = nil
	// The handler drops its own time attribute: the leak check below looks for the record's "09:00", which the line's
	// timestamp carries whenever the test runs at 09:00 (or 07:00) -- measured on CI, run 51756599004.
	dropTime := func(groups []string, a slog.Attr) slog.Attr {
		if len(groups) == 0 && a.Key == slog.TimeKey {
			return slog.Attr{}
		}
		return a
	}
	w := newWDWorldLogged(t, "owner", ownerScope(), false, d,
		slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug, ReplaceAttr: dropTime})))
	res := w.hx(http.MethodGet, wdURL(gridVenue, whPersonA, "unit"), nil, nil)
	if res.Code != http.StatusInternalServerError || strings.Contains(res.Body.String(), "Maria Borg") {
		t.Errorf("a day without its zone: %d, want 500 with no modal", res.Code)
	}
	if w.leave.asked != 0 || len(w.void.asked) != 0 {
		t.Error("a day without its zone went on to leave or the void")
	}
	if !strings.Contains(logs.String(), "without the business's zone") {
		t.Error("CONTROL: the failure was not logged")
	}
	if strings.Contains("\n"+logs.String(), "\ntime=") {
		t.Fatal("PREMISE: the log still carries its timestamp, so the hour check below could read the clock")
	}
	for _, leak := range []string{"Maria Borg", whPersonA.String(), "09:00", "07:00"} {
		if strings.Contains(logs.String(), leak) {
			t.Errorf("the log carries %q", leak)
		}
	}
}

// TestWorkDay_ABranchIsDrawnTheOtherUnitsSliceAlone (B3's handler half, choice 8, Q99 (b), K-39): the reader's branch
// answer (TestDayDB_ABranchSeesAnOtherUnitsSliceAndNothingElseOfIt) is drawn as it is -- the other unit's slice by its
// times and unit -- and leave's answers for an out-of-view day (no live record in view, a rejected record whose reason
// is not shown) draw no label word and no reason; the partner's name appears nowhere. Head office's read of the same
// day is the control: its list names the partner.
func TestWorkDay_ABranchIsDrawnTheOtherUnitsSliceAlone(t *testing.T) {
	const reason = "M1735-REJECTED-REASON"
	branchDay := wdDay()
	branchDay.Rows = branchDay.Rows[:1] // the reader drops the partner punch for a branch view
	branchDay.Shifts = []workhours.DayShift{{Start: 600, End: 840, Unit: "Mosta"}}
	w := newWDWorld(t, "manager", branchScope(gridVenue), false, branchDay)
	w.leave.quick = leave.QuickLeave{DayTypes: leave.DayTypes{Markable: false}}
	w.leave.rejected = []leave.Rejected{{ID: uuid.New(), Code: leaverules.DayOff, From: wdWednesday, Through: wdWednesday, Reason: reason, ReasonShown: false}}
	body := w.hx(http.MethodGet, wdURL(gridVenue, whPersonA, "unit"), nil, nil).Body.String()
	if !strings.Contains(body, "10:00 → 14:00 · Mosta") {
		t.Error("the other unit's slice is not drawn")
	}
	for _, leak := range []string{reason, "Planned: Day Off", "data-leave-active", "Day marked", "Partner Kitchen"} {
		if strings.Contains(body, leak) {
			t.Errorf("the branch's modal carries %q", leak)
		}
	}

	head := newWDWorld(t, "owner", ownerScope(), false, wdDay())
	if !strings.Contains(head.hx(http.MethodGet, wdURL(gridVenue, whPersonA, "unit"), nil, nil).Body.String(), "Partner Kitchen") {
		t.Error("CONTROL: head office's modal does not list the partner punch")
	}
}

// TestWorkDay_TheOtherUnitsLabelIsTypedOnlyInView (choice 8, Q85 (a)): the modal asks EditorLeave with its own unit
// after the door and draws the other units' labels on its day -- the type (the HR label badge) when leave says the
// record is in the reader's view, "Day marked at {unit}" and no type word when it is not. A label of another day of
// the week is not the modal's. An in-view label of another unit is the day's active record: drawn once, by its badge.
func TestWorkDay_TheOtherUnitsLabelIsTypedOnlyInView(t *testing.T) {
	w := newWDWorld(t, "manager", branchScope(gridVenue), false, wdDay())
	w.leave.others = []leave.OtherLabel{
		{Day: wdWednesday, Venue: "Mosta", Code: ""},
		{Day: wdWednesday.AddDays(1), Venue: "Gzira", Code: leaverules.Sick},
	}
	body := w.hx(http.MethodGet, wdURL(gridVenue, whPersonA, "unit"), nil, nil).Body.String()
	if !strings.Contains(body, "Day marked at Mosta") {
		t.Error("an out-of-view label is not drawn as the unit's marked day")
	}
	for _, leak := range []string{"Gzira", "shift-badge--sick", ">Sick<"} {
		if strings.Contains(body, leak) {
			t.Errorf("the modal carries %q (another day's label, or a type)", leak)
		}
	}
	if len(w.leave.editors) != 1 || w.leave.editors[0].Day != wdWednesday || w.leave.editors[0].Unit.LocationID != gridVenue ||
		w.leave.editors[0].Side != leaverules.Actual || w.leave.editors[0].EmployeeID != whPersonA {
		t.Errorf("EditorLeave was asked %+v, want the modal's person, day and unit on the actual side", w.leave.editors)
	}

	head := newWDWorld(t, "owner", ownerScope(), false, wdDay())
	head.leave.others = []leave.OtherLabel{{Day: wdWednesday, Venue: "Mosta", Department: "Kitchen", Code: leaverules.DayOff}}
	head.leave.quick = leave.QuickLeave{DayTypes: leave.DayTypes{Markable: true, Active: leaverules.DayOff}, ActiveID: wdRecord, ActiveStatus: leaverules.Planned}
	body = head.hx(http.MethodGet, wdURL(gridVenue, whPersonA, "unit"), nil, nil).Body.String()
	if !strings.Contains(body, `class="shift-badge shift-badge--day-off">Day Off</span> <span>at Mosta · Kitchen</span>`) {
		t.Error("an in-view label of another unit is not drawn with its type and unit")
	}
	if strings.Contains(body, "Day marked at") || strings.Contains(body, "Planned: Day Off</p>") {
		t.Error("the in-view label is drawn untyped, or twice")
	}
}
