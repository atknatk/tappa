package handler

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/a-h/templ"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/domain/overtime"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workhours/grid"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/web/templates/pages"
)

// The Overtime page (M17-40) through the real router, with fakes of the row read and the overtime reader: what the page
// draws for each shape of answer, what it hands each reader, and what it never reads. No database.

var (
	otAda   = uuid.MustParse("00000000-0000-4000-8000-0000000007a1")
	otBen   = uuid.MustParse("00000000-0000-4000-8000-0000000007a2")
	otCleo  = uuid.MustParse("00000000-0000-4000-8000-0000000007a3")
	otDan   = uuid.MustParse("00000000-0000-4000-8000-0000000007a4")
	otEve   = uuid.MustParse("00000000-0000-4000-8000-0000000007a5")
	otMonth = workweek.Month{Year: 2026, Month: 6}
)

// fakeOvertimeRows answers the row read and records each view it was asked in.
type fakeOvertimeRows struct {
	mu     sync.Mutex
	rows   []tenant.OvertimeRow
	err    error
	views  []permission.View
	months []workweek.Month
}

func (f *fakeOvertimeRows) OvertimeRows(_ context.Context, _ uuid.UUID, m workweek.Month, view permission.View) ([]tenant.OvertimeRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.views, f.months = append(f.views, view), append(f.months, m)
	return append([]tenant.OvertimeRow(nil), f.rows...), f.err
}

func (f *fakeOvertimeRows) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.views)
}

// fakeOvertimeFigures answers the overtime reader and records each query.
type fakeOvertimeFigures struct {
	mu      sync.Mutex
	people  []grid.OvertimePerson
	err     error
	queries []grid.OvertimeQuery
}

func (f *fakeOvertimeFigures) Overtime(_ context.Context, q grid.OvertimeQuery) ([]grid.OvertimePerson, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queries = append(f.queries, q)
	return f.people, f.err
}

func (f *fakeOvertimeFigures) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.queries)
}

// otWorld is a signed-in panel with the Overtime page wired.
type otWorld struct {
	b       *browser
	rows    *fakeOvertimeRows
	figures *fakeOvertimeFigures
}

type otOptions struct {
	role     string
	scope    permission.Scope
	on       bool
	noReader bool
	// branch is the branch manager's selected branch (uuid.Nil: none chosen).
	branch uuid.UUID
	// tenant is the signed-in business (uuid.Nil: panelTestTenant).
	tenant uuid.UUID
	// branchName is the venue the venue read names for a branch's view ("": none); venueErr fails that read.
	branchName string
	venueErr   error
	// log, when set, takes the panel's log lines (Kabul 11); nil discards them.
	log *bytes.Buffer
	// more are further options (M17-55's connection mark).
	more []AdminAuthOption
}

func newOvertimeWorld(t *testing.T, o otOptions, rows *fakeOvertimeRows, figures *fakeOvertimeFigures) *otWorld {
	t.Helper()
	w := &otWorld{rows: rows, figures: figures}
	var reader panelOvertimeFigures = figures
	if o.noReader {
		reader = nil
	}
	w.b = newOvertimePanel(t, o, rows, reader, func() time.Time { return otNow })
	return w
}

// otNow is the fake panel's clock: the instant the page hands the reader as T5's.
var otNow = time.Date(2026, time.June, 17, 10, 30, 0, 0, time.UTC)

// newOvertimePanel is a signed-in panel of o's business with the Overtime page wired to rows, figures (nil: no reader)
// and the clock now, the business's day newGrid()'s.
func newOvertimePanel(t *testing.T, o otOptions, rows panelOvertimeRows, figures panelOvertimeFigures, now func() time.Time) *browser {
	t.Helper()
	tenantID := o.tenant
	if tenantID == uuid.Nil {
		tenantID = panelTestTenant
	}
	admins := &fakeAdmins{verify: func() (adminauth.Resolved, error) {
		return adminauth.Resolved{SessionID: panelTestSession, TenantID: tenantID, AdminUserID: panelTestAdmin,
			Role: o.role, FullName: "KF Admin", Scope: o.scope}, nil
	}}
	deps := OvertimeDeps{Rows: rows, Figures: figures, Today: newGrid(), TooMany: grid.ErrTooMany, Now: now,
		On: func(id uuid.UUID) bool { return o.on && id == tenantID }}
	prefs := &fakePrefs{}
	if o.branch != uuid.Nil {
		prefs.choice = adminauth.UnitChoice{Selected: true, Unit: adminauth.PanelUnit{LocationID: o.branch}}
	}
	venues := &fakeVenues{screenErr: o.venueErr}
	if o.branchName != "" {
		venues.screen = tenant.VenueScreen{Venues: []tenant.Venue{{ID: o.branch, Name: o.branchName}}}
	}
	records := newFakeLedger()
	logger := slog.New(slog.DiscardHandler)
	if o.log != nil {
		logger = slog.New(slog.NewTextHandler(o.log, nil))
	}
	h, err := NewAdminAuth(admins, &fakeTrail{}, records, records, &fakeReviewer{}, &fakeStaff{}, &fakeInviter{}, venues,
		&fakePlaques{}, &fakeRecorder{}, newFakeRules(), newFakeScribe(), newFakeBooks(), newFakeAccount(), newFakeBrands(),
		newFakeBrandWriter(), nil, &fakeNotices{}, adminTestConfig(), logger,
		append([]AdminAuthOption{ShiftGrid(newGrid()), PanelPreferences(prefs), EmployeeCard(newFakeCard()), Overtime(deps)}, o.more...)...)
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

func headOffice() otOptions { return otOptions{role: "owner", scope: ownerScope(), on: true} }

func otGET(t *testing.T, w *otWorld, path string, want int) string {
	t.Helper()
	rec := w.b.do(http.MethodGet, path, nil)
	if rec.Code != want {
		t.Fatalf("GET %s: %d, want %d\n%s", path, rec.Code, want, rec.Body.String())
	}
	return rec.Body.String()
}

// otRows are five people of the view: Ada, Ben and Eve at the venue of gridVenue, Cleo at a department, Dan with no
// unit. Every card but Dan's opens for the view (CardInView).
func otRows() *fakeOvertimeRows {
	dept := gridDept
	return &fakeOvertimeRows{rows: []tenant.OvertimeRow{
		{EmployeeID: otAda, CardInView: true, Name: "Ada Abela", Code: "E-001", Home: tenant.Unit{LocationID: gridVenue}, HasHome: true, HomeName: "St Julians"},
		{EmployeeID: otBen, CardInView: true, Name: "Ben Borg", Code: "E-002", Home: tenant.Unit{LocationID: gridVenue}, HasHome: true, HomeName: "St Julians"},
		{EmployeeID: otCleo, CardInView: true, Name: "Cleo Cassar", Home: tenant.Unit{LocationID: gridVenue, DepartmentID: &dept}, HasHome: true, HomeName: "St Julians · Kitchen"},
		{EmployeeID: otDan, Name: "Dan Debono", Code: "E-004"},
		{EmployeeID: otEve, CardInView: true, Name: "Eve Ellul", Code: "E-005", Home: tenant.Unit{LocationID: gridVenue}, HasHome: true, HomeName: "St Julians"},
	}}
}

// otMonthOf is a month result over June 2026's weeks, each week built by shape(i, week).
func otMonthOf(t overtime.Totals, shape func(i int, wk workweek.Week) overtime.WeekResult) overtime.MonthResult {
	m := overtime.MonthResult{Month: otMonth, Totals: t, Eligible: true}
	for i, wk := range otMonth.Weeks() {
		r := shape(i, wk)
		r.Week = wk
		m.Weeks = append(m.Weeks, r)
	}
	return m
}

func settled(balance int64) overtime.WeekResult {
	return overtime.WeekResult{State: overtime.Settled, Balance: balance, Worked: 2400 + balance, Owed: 2400}
}

// otFigures: Ada +2h 5m over the month, Ben 1h 30m short, Eve 30m short, Cleo paid hourly, Dan eligible at zero with
// no punches.
func otFigures() *fakeOvertimeFigures {
	ada := otMonthOf(overtime.Totals{Overtime: 125}, func(i int, _ workweek.Week) overtime.WeekResult {
		switch i {
		case 0:
			return overtime.WeekResult{State: overtime.NotEmployed}
		case 1:
			r := settled(125)
			r.Partial, r.Credit = true, 480
			return r
		case 2:
			return settled(0)
		}
		return overtime.WeekResult{State: overtime.NotOver}
	})
	ben := otMonthOf(overtime.Totals{Deficit: 90, Incomplete: true}, func(i int, _ workweek.Week) overtime.WeekResult {
		r := settled(-90)
		r.Incomplete = i == 0
		return r
	})
	eve := otMonthOf(overtime.Totals{Deficit: 30}, func(int, workweek.Week) overtime.WeekResult { return settled(-30) })
	dan := otMonthOf(overtime.Totals{}, func(int, workweek.Week) overtime.WeekResult { return settled(0) })
	dan.Exempt = overtime.NoPunches
	return &fakeOvertimeFigures{people: []grid.OvertimePerson{
		{EmployeeID: otAda, Month: ada},
		{EmployeeID: otBen, Month: ben},
		{EmployeeID: otCleo, Month: overtime.MonthResult{Month: otMonth, Reason: overtime.Hourly}},
		{EmployeeID: otDan, Month: dan},
		{EmployeeID: otEve, Month: eve},
	}}
}

const otJune = "/admin/overtime?month=2026-06"

// TestOvertime_TheSwitchOffIsTheRoutersOwn404AndNoTab (Kabul 7): a business the parity switch is off for -- or a panel
// with no overtime reader wired -- answers the route with the bytes an unrouted path answers, and its chrome
// draws no tab. The positive control: with the switch on, the tab is drawn and the page opens.
func TestOvertime_TheSwitchOffIsTheRoutersOwn404AndNoTab(t *testing.T) {
	plain := httptest.NewRecorder()
	http.NotFound(plain, httptest.NewRequest(http.MethodGet, "/", nil))
	off := headOffice()
	off.on = false
	unwired := headOffice()
	unwired.noReader = true
	for name, o := range map[string]otOptions{"switch off": off, "no reader": unwired} {
		w := newOvertimeWorld(t, o, otRows(), otFigures())
		rec := w.b.do(http.MethodGet, otJune, nil)
		if rec.Code != http.StatusNotFound || rec.Body.String() != plain.Body.String() {
			t.Errorf("%s: GET %s answered %d %q, want the router's own 404", name, otJune, rec.Code, rec.Body.String())
		}
		if strings.Contains(otGET(t, w, "/admin", http.StatusOK), `href="/admin/overtime"`) {
			t.Errorf("%s: the chrome links the Overtime page", name)
		}
		if w.rows.calls() != 0 || w.figures.calls() != 0 {
			t.Errorf("%s: a reader was asked behind a closed page", name)
		}
	}
	w := newOvertimeWorld(t, headOffice(), otRows(), otFigures())
	if body := otGET(t, w, otJune, http.StatusOK); !strings.Contains(body, `href="/admin/overtime"`) {
		t.Error("POSITIVE CONTROL FAILED: the switch is on and the chrome draws no Overtime tab")
	}
}

// TestOvertime_TheMonthParameter (Kabul 8): a malformed or out-of-range month is 400 before any read; the default is
// the business's month; a future month is 200 (its cells are the reader's -- TestOvertimeDB_TheWeekOf29JuneIsJulysNet
// draws a future month's "week not over" through the real one).
func TestOvertime_TheMonthParameter(t *testing.T) {
	for _, raw := range []string{"2026-13", "2026-6", "26-06", "1999-12", "2100-01", "2026-06-01", "june", "2026_06"} {
		w := newOvertimeWorld(t, headOffice(), otRows(), otFigures())
		body := otGET(t, w, "/admin/overtime?month="+raw, http.StatusBadRequest)
		if !strings.Contains(body, "That month could not be read") {
			t.Errorf("month %q: the 400 is not the month's problem page", raw)
		}
		if w.rows.calls() != 0 || w.figures.calls() != 0 {
			t.Errorf("month %q: a reader was asked for a month refused", raw)
		}
	}
	for raw, want := range map[string]workweek.Month{"2000-01": {Year: 2000, Month: 1}, "2099-12": {Year: 2099, Month: 12}} {
		w := newOvertimeWorld(t, headOffice(), otRows(), otFigures())
		otGET(t, w, "/admin/overtime?month="+raw, http.StatusOK)
		if w.rows.months[0] != want {
			t.Errorf("month %q read as %v", raw, w.rows.months[0])
		}
	}

	w := newOvertimeWorld(t, headOffice(), otRows(), otFigures())
	body := otGET(t, w, "/admin/overtime", http.StatusOK)
	if w.rows.months[0] != workweek.MonthOf(gridToday) || !strings.Contains(body, "June 2026") {
		t.Errorf("the default month is %v, want the business's (%v), labelled June 2026", w.rows.months[0], workweek.MonthOf(gridToday))
	}

	w = newOvertimeWorld(t, headOffice(), otRows(), otFigures())
	otGET(t, w, "/admin/overtime?month=2027-03", http.StatusOK)
	if q := w.figures.queries[0]; q.Month != (workweek.Month{Year: 2027, Month: 3}) {
		t.Errorf("a future month was asked as %v", q.Month)
	}
}

// TestOvertime_HeadOfficeAsksTheReaderWithEveryOpenAnswerSet: the reader gets the view's people, the month, T5's rule
// (b) and the request's instant, T6 Counted and T9 the whole business -- each set at the call site, none left to a
// default.
func TestOvertime_HeadOfficeAsksTheReaderWithEveryOpenAnswerSet(t *testing.T) {
	w := newOvertimeWorld(t, headOffice(), otRows(), otFigures())
	otGET(t, w, otJune, http.StatusOK)
	if w.figures.calls() != 1 {
		t.Fatalf("the reader was asked %d times, want once", w.figures.calls())
	}
	q := w.figures.queries[0]
	if q.TenantID != panelTestTenant || q.Month != otMonth {
		t.Errorf("query %+v: want this business and June 2026", q)
	}
	if q.WeekOver != workweek.WeekOverSundayBusinessDay || !q.Now.Equal(otNow) {
		t.Errorf("T5: rule %v at %v; want the Sunday business day (b) at the request's instant %v", q.WeekOver, q.Now, otNow)
	}
	if q.Partners != grid.PartnersCounted || !q.CreditView.All() {
		t.Errorf("open answers: partners %v, credit view all %v; want Counted and the whole business", q.Partners, q.CreditView.All())
	}
	if len(q.People) != 5 || !w.rows.views[0].All() {
		t.Errorf("people %v in view all %v; want the five rows of head office's view", q.People, w.rows.views[0].All())
	}
}

// TestOvertime_ABranchGetsHeadOfficesFigure (T6 (a), T9 (a), the user's decision of 2026-12-24): a branch's view reads
// its rows in its own view and asks the reader once, with head office's answers at the call site -- the Sunday
// business day at the request's instant, a partner venue's punches counted, the credit in the whole business -- so
// every person's figures are head office's: each row's text, links aside, is the same in both views. The links are
// the view's own (a week cell links Work Hours only when the view shows the person's home venue), and so is the one
// space templ writes after a link's </a> (run 51534874752: the only difference of Ada's, Ben's and Eve's rows).
func TestOvertime_ABranchGetsHeadOfficesFigure(t *testing.T) {
	o := otOptions{role: "manager", scope: branchScope(branchHome, branchOther), on: true, branch: branchHome}
	w := newOvertimeWorld(t, o, otRows(), otFigures())
	body := otGET(t, w, otJune, http.StatusOK)
	if v := w.rows.views; len(v) != 1 || v[0].All() || len(v[0].Locations()) != 1 || v[0].Locations()[0] != branchHome {
		t.Errorf("the rows were read in %v, want the selected branch alone", v)
	}
	if w.figures.calls() != 1 {
		t.Fatalf("a branch's view asked the reader %d times, want once", w.figures.calls())
	}
	q := w.figures.queries[0]
	if q.WeekOver != workweek.WeekOverSundayBusinessDay || !q.Now.Equal(otNow) || q.Partners != grid.PartnersCounted || !q.CreditView.All() {
		t.Errorf("a branch's query: rule %v at %v, partners %v, credit view all %v; want head office's answers",
			q.WeekOver, q.Now, q.Partners, q.CreditView.All())
	}
	if len(q.People) != 5 {
		t.Errorf("people %v; want the branch's five rows", q.People)
	}
	head := otGET(t, newOvertimeWorld(t, headOffice(), otRows(), otFigures()), otJune, http.StatusOK)
	// A link is the view's own, and so is the space templ writes after the </a> of a linked figure.
	unlink := regexp.MustCompile(`<a\b[^>]*>\s*|\s*</a>\s*`)
	for _, id := range []uuid.UUID{otAda, otBen, otCleo, otDan, otEve} {
		if b, h := unlink.ReplaceAllString(overtimeRowIn(t, body, id), ""), unlink.ReplaceAllString(overtimeRowIn(t, head, id), ""); b != h {
			t.Errorf("%s: the branch's row differs from head office's:\nbranch: %s\nhead:   %s", id, b, h)
		}
	}
	if !strings.Contains(overtimeRowIn(t, body, otAda), "+2h 5m") {
		t.Error("POSITIVE CONTROL: Ada's +2h 5m is not on the branch's page")
	}
	for _, never := range []string{"Not available yet", "not shown yet"} {
		if strings.Contains(body, never) {
			t.Errorf("a branch's page still says %q", never)
		}
	}
}

// TestOvertime_AnEmptyViewReadsNoPersonData (the T9 note): a branch manager with no branch chosen gets an empty page;
// only the business's day is read (the month and the stepper), neither the rows nor the overtime reader.
func TestOvertime_AnEmptyViewReadsNoPersonData(t *testing.T) {
	o := otOptions{role: "manager", scope: branchScope(branchHome, branchOther), on: true}
	w := newOvertimeWorld(t, o, otRows(), otFigures())
	body := otGET(t, w, otJune, http.StatusOK)
	if w.rows.calls() != 0 || w.figures.calls() != 0 {
		t.Errorf("an empty view asked the readers: rows %d, figures %d", w.rows.calls(), w.figures.calls())
	}
	if !strings.Contains(body, "Choose a branch") {
		t.Error("the empty view does not say to choose a branch")
	}
}

// TestOvertime_APersonFromTheRequestIsAskedOfTheCardFirst (Kabul 4's new line): ?person= is checked against the card's
// scope before any read. Another branch's person, a malformed id and nobody get the card's one 404 and reach no
// reader; the branch's own person opens the page narrowed to them.
func TestOvertime_APersonFromTheRequestIsAskedOfTheCardFirst(t *testing.T) {
	o := otOptions{role: "manager", scope: branchScope(branchHome, branchOther), on: true, branch: branchHome}
	for name, raw := range map[string]string{
		"another branch's person": cardPersonOther.String(),
		"nobody":                  uuid.NewString(),
		"a malformed id":          "not-an-id",
	} {
		w := newOvertimeWorld(t, o, otRows(), otFigures())
		body := otGET(t, w, otJune+"&person="+raw, http.StatusNotFound)
		if !strings.Contains(body, problemCardUnknown.Title) {
			t.Errorf("%s: the 404 is not the card's", name)
		}
		if w.rows.calls() != 0 || w.figures.calls() != 0 {
			t.Errorf("%s: a reader was asked before the card's scope refused", name)
		}
	}
	rows := otRows()
	rows.rows = append(rows.rows, tenant.OvertimeRow{EmployeeID: cardPersonHome, Name: "Hana Home", HasHome: true,
		Home: tenant.Unit{LocationID: branchHome}, HomeName: "Branch"})
	w := newOvertimeWorld(t, o, rows, otFigures())
	body := otGET(t, w, otJune+"&person="+cardPersonHome.String(), http.StatusOK)
	if !strings.Contains(body, "Hana Home") || strings.Contains(body, "Ada Abela") {
		t.Error("the page opened for a person draws other rows, or not theirs")
	}
	if !strings.Contains(body, "person="+cardPersonHome.String()) {
		t.Error("the month stepper drops the person the page was opened for")
	}
}

// TestOvertime_TheCellsTheNetAndTheOrder (choices 5-7 and 9): what each week and each month draws, and the rows in
// net overtime descending, then the shortfall ascending, then the name, then the id. Eve (30m short) sorts before Ben
// (1h 30m short) though her name sorts after his: the smaller shortfall first.
func TestOvertime_TheCellsTheNetAndTheOrder(t *testing.T) {
	w := newOvertimeWorld(t, headOffice(), otRows(), otFigures())
	body := otGET(t, w, otJune, http.StatusOK)
	order := []string{"Ada Abela", "Cleo Cassar", "Dan Debono", "Eve Ellul", "Ben Borg"}
	last := -1
	for _, name := range order {
		i := strings.Index(body, name)
		if i < 0 || i < last {
			t.Errorf("rows are not in the order %v", order)
		}
		last = i
	}
	row := func(id uuid.UUID) string {
		t.Helper()
		m := regexp.MustCompile(`(?s)<tr id="overtime-row-` + id.String() + `"[^>]*>.*?</tr>`).FindString(body)
		if m == "" {
			t.Fatalf("no row for %s", id)
		}
		return m
	}
	ada := row(otAda)
	for _, want := range []string{"E-001 · St Julians", "week not over", "+2h 5m", "started or left mid-week",
		"2h 5m", "8h 0m leave credit", "/admin/work-hours?unit=" + gridVenue.String() + "&amp;week=2026-06-08"} {
		if !strings.Contains(ada, want) {
			t.Errorf("Ada's row lacks %q", want)
		}
	}
	ben := row(otBen)
	if !strings.Contains(ben, "-1h 30m") || !strings.Contains(ben, `class="text-tomato"`) || !strings.Contains(ben, "Incomplete") {
		t.Errorf("Ben's shortfall is not a tomato minus with its incomplete mark: %s", ben)
	}
	cleo := row(otCleo)
	if !strings.Contains(cleo, "— · St Julians · Kitchen") || !strings.Contains(cleo, "Not eligible — paid hourly") {
		t.Errorf("Cleo's row is not the merged ineligible cell with a dashed code: %s", cleo)
	}
	if strings.Contains(cleo, "/admin/work-hours") {
		t.Errorf("an ineligible row links Work Hours: %s", cleo)
	}
	dan := row(otDan)
	if !strings.Contains(dan, "E-004 · —") || !strings.Contains(dan, "No clock-ins in the month") || strings.Contains(dan, "/admin/work-hours") {
		t.Errorf("Dan (no unit, no punches) is not drawn without a link and with the exemption: %s", dan)
	}
}

// TestOvertime_FailuresAndTheReadCap: a row read that fails is 503 with a retry; the reader's cap draws the rows and
// no figure; the reader's other failure is 503.
func TestOvertime_FailuresAndTheReadCap(t *testing.T) {
	rows := otRows()
	rows.err = errors.New("down")
	w := newOvertimeWorld(t, headOffice(), rows, otFigures())
	if body := otGET(t, w, otJune, http.StatusServiceUnavailable); !strings.Contains(body, "Try again") {
		t.Error("a failed row read draws no retry")
	}
	capped := otFigures()
	capped.err = grid.ErrTooMany
	w = newOvertimeWorld(t, headOffice(), otRows(), capped)
	body := otGET(t, w, otJune, http.StatusOK)
	if !strings.Contains(body, "too many records") || !strings.Contains(body, "Ada Abela") || strings.Contains(body, "+2h 5m") {
		t.Error("the read cap does not draw the rows with no figure")
	}
	broken := otFigures()
	broken.err = errors.New("down")
	w = newOvertimeWorld(t, headOffice(), otRows(), broken)
	otGET(t, w, otJune, http.StatusServiceUnavailable)
}

// TestOvertime_TheStepperAndItsNames (Kabul 10): the arrows' names, the polite month label, the scroll region's name and
// the stepper's two neighbours.
func TestOvertime_TheStepperAndItsNames(t *testing.T) {
	w := newOvertimeWorld(t, headOffice(), otRows(), otFigures())
	body := otGET(t, w, otJune, http.StatusOK)
	for _, want := range []string{`aria-label="Earlier month"`, `aria-label="Later month"`, `id="overtime-month" class="font-mono" aria-live="polite">June 2026<`,
		`role="region" aria-label="Overtime, week by week"`, `href="/admin/overtime?month=2026-05"`, `href="/admin/overtime?month=2026-07"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the page lacks %s", want)
		}
	}
}

// TestPanelChrome_TheOvertimeTabIsTheOnlyDifference (choice 1): a chrome with the Overtime bit draws exactly its two
// links more than one without it, after Work Hours; without the bit the chrome is the one before M17-40.
func TestPanelChrome_TheOvertimeTabIsTheOnlyDifference(t *testing.T) {
	render := func(c pages.PanelChrome) string {
		var buf bytes.Buffer
		if err := pages.PanelShell(c).Render(templ.WithChildren(context.Background(), templ.Raw(`<p>body</p>`)), &buf); err != nil {
			t.Fatalf("render: %v", err)
		}
		return buf.String()
	}
	side := regexp.MustCompile(`<a href="/admin/overtime" class="tab-link[^"]*"[^>]*>.*?</a>`)
	sheet := regexp.MustCompile(`<li><a href="/admin/overtime" class="sheet-link[^"]*"[^>]*>.*?</a></li>`)
	for _, c := range []pages.PanelChrome{
		{FullName: "Maria Borg", Role: "owner", Tab: pages.TabTransactions, Shifts: true, WorkHours: true},
		{FullName: "Maria Borg", Role: "manager", BranchManager: true, Tab: pages.TabReview, Shifts: true, WorkHours: true},
	} {
		off := render(c)
		c.Overtime = true
		on := render(c)
		if strings.Contains(off, `href="/admin/overtime"`) {
			t.Errorf("%s: the chrome without the bit links the Overtime page", c.Role)
		}
		if len(side.FindAllString(on, -1)) != 1 || len(sheet.FindAllString(on, -1)) != 1 {
			t.Errorf("%s: the Overtime tab is not drawn once in each list", c.Role)
		}
		if sheet.ReplaceAllString(side.ReplaceAllString(on, ""), "") != off {
			t.Errorf("%s: the chrome with the bit differs by more than the tab's two links", c.Role)
		}
		if wh, o := strings.Index(on, `href="/admin/work-hours" class="tab-link`), strings.Index(on, `href="/admin/overtime" class="tab-link`); wh < 0 || o < wh {
			t.Errorf("%s: the Overtime tab is not after Work Hours", c.Role)
		}
	}
}

// TestOvertime_TheSentencesAndTheCardGaps (choices 8 and 12, T18 (a)): the intro names the view and says the month is
// netted; the warning lists exactly the rows with a card gap, each linked to the card, in head office's view and in a
// branch's -- where the figures are not drawn, but the warning is.
func TestOvertime_TheSentencesAndTheCardGaps(t *testing.T) {
	gapped := func() *fakeOvertimeRows {
		rows := otRows()
		rows.rows[1].Gaps = tenant.OvertimeGaps{NoPayType: true, NoEmploymentType: true} // Ben
		rows.rows[3].Gaps = tenant.OvertimeGaps{NoContractHours: true}                   // Dan
		return rows
	}
	w := newOvertimeWorld(t, headOffice(), gapped(), otFigures())
	body := otGET(t, w, otJune, http.StatusOK)
	for _, want := range []string{"Overtime in June 2026 at all branches,", "the month is netted",
		"The Overtime column on Work Hours is one week at one unit, before netting.",
		"2 people&#39;s cards are missing a field overtime needs",
		`href="` + cardHref(otBen) + `"`, "— no pay type, no employment type",
		"Dan Debono</span>", "— no contract hours"} {
		if !strings.Contains(body, want) {
			t.Errorf("head office's page lacks %q", want)
		}
	}
	if strings.Contains(body, `href="`+cardHref(otDan)+`"`) {
		t.Error("Dan's name links a card that does not open for the view (CardInView false)")
	}
	if n := strings.Count(body, `href="`+cardHref(otBen)+`"`); n != 2 {
		t.Errorf("Ben's card is linked %d time(s), want the row's name and the warning's", n)
	}

	o := otOptions{role: "manager", scope: branchScope(branchHome, branchOther), on: true, branch: branchHome, branchName: "Sliema"}
	w = newOvertimeWorld(t, o, gapped(), otFigures())
	body = otGET(t, w, otJune, http.StatusOK)
	if !strings.Contains(body, "Overtime in June 2026 at Sliema,") || !strings.Contains(body, "2 people&#39;s cards are missing") {
		t.Error("a branch's page does not name its branch or draw the warning")
	}
	// The warning is the rows' own; the reader is asked beside it for the figures, as in head office's view (T6 (a)).
	if w.figures.calls() != 1 {
		t.Errorf("a branch's view asked the overtime reader %d times, want once", w.figures.calls())
	}

	w = newOvertimeWorld(t, headOffice(), otRows(), otFigures())
	if body := otGET(t, w, otJune, http.StatusOK); strings.Contains(body, "missing a field overtime needs") {
		t.Error("the warning is drawn with no card gap")
	}

	// The venue read failing: the sentence says "your branch", and the page still draws the branch's rows.
	o.venueErr = errors.New("down")
	w = newOvertimeWorld(t, o, gapped(), otFigures())
	body = otGET(t, w, otJune, http.StatusOK)
	if !strings.Contains(body, "Overtime in June 2026 at your branch,") || !strings.Contains(body, "Ada Abela") {
		t.Error("a failed venue read does not fall back to \"your branch\" with the rows drawn")
	}
}

// TestOvertime_APersonNarrowsTheWarning: ?person= narrows the warning with the rows -- one person's gaps, nobody
// else's name.
func TestOvertime_APersonNarrowsTheWarning(t *testing.T) {
	o := otOptions{role: "manager", scope: branchScope(branchHome, branchOther), on: true, branch: branchHome}
	rows := otRows()
	rows.rows[1].Gaps = tenant.OvertimeGaps{NoPayType: true} // Ben
	rows.rows = append(rows.rows, tenant.OvertimeRow{EmployeeID: cardPersonHome, Name: "Hana Home", HasHome: true, CardInView: true,
		Home: tenant.Unit{LocationID: branchHome}, HomeName: "Branch", Gaps: tenant.OvertimeGaps{NoEmploymentType: true}})
	w := newOvertimeWorld(t, o, rows, otFigures())
	body := otGET(t, w, otJune+"&person="+cardPersonHome.String(), http.StatusOK)
	if !strings.Contains(body, "1 person&#39;s card is missing a field overtime needs") || !strings.Contains(body, "— no employment type") {
		t.Error("the warning for one person does not list them alone")
	}
	if strings.Contains(body, "Ben Borg") || strings.Contains(body, "no pay type") {
		t.Error("the warning for one person lists another row's gap")
	}
}

// TestOvertime_TheAmberRowNamesTheUnits (choice 10): a person with worked records at more than one venue is drawn amber
// with the units named in the rows' order -- the home venue as the home unit (department included), a partner venue as
// the row gives it -- and a person with one venue, or none, is drawn plain with no line. One venue handed twice is one
// venue (Ben: plain, no "St Julians, St Julians").
func TestOvertime_TheAmberRowNamesTheUnits(t *testing.T) {
	sliema, partner := uuid.New(), uuid.New()
	rows := otRows()
	rows.rows[0].Worked = []tenant.OvertimeVenue{{LocationID: sliema, Name: "Sliema"}, {LocationID: gridVenue, Name: "St Julians"}}        // Ada
	rows.rows[1].Worked = []tenant.OvertimeVenue{{LocationID: gridVenue, Name: "St Julians"}, {LocationID: gridVenue, Name: "St Julians"}} // Ben: one venue twice
	rows.rows[2].Worked = []tenant.OvertimeVenue{{LocationID: partner, Name: "Elsewhere", Partner: true},
		{LocationID: gridVenue, Name: "St Julians"}} // Cleo, home St Julians · Kitchen
	rows.rows[4].Worked = []tenant.OvertimeVenue{{LocationID: gridVenue, Name: "St Julians"},
		{Name: "another branch", Outside: true, Generic: true}, {Name: "another branch", Outside: true, Generic: true}} // Eve, two venues outside a view
	w := newOvertimeWorld(t, headOffice(), rows, otFigures())
	body := otGET(t, w, otJune, http.StatusOK)
	for _, want := range []string{"Worked at more than one unit: Sliema, St Julians<", "Worked at more than one unit: Elsewhere, St Julians · Kitchen<",
		"Worked at more than one unit: St Julians, another branch<"} {
		if !strings.Contains(body, want) {
			t.Errorf("no line %q", want)
		}
	}
	if !strings.Contains(body, "Worked at more than one unit: St Julians, another branch<") {
		t.Error("Eve's line does not fold her two venues outside the view into one \"another branch\"")
	}
	if n := strings.Count(body, "Worked at more than one unit"); n != 3 {
		t.Errorf("%d unit lines, want 3 (Ada, Cleo and Eve)", n)
	}
	for id, amber := range map[uuid.UUID]bool{otAda: true, otCleo: true, otBen: false, otDan: false, otEve: true} {
		if got := strings.Contains(body, `id="overtime-row-`+id.String()+`" class="bg-saffron/10"`); got != amber {
			t.Errorf("row %s amber %v, want %v", id, got, amber)
		}
	}
}

// TestOvertime_VenuesOutsideTheViewTellNoCount (choice 10, coordinator's decision 2026-12-24): two venues outside a
// branch's view draw the same row as one -- with the home venue, the same amber line; alone, a plain row with no line
// --, so amber or plain says nothing of how many. Two partner venues the holding's read left unnamed are still two
// venues: amber, in a sentence of its own.
func TestOvertime_VenuesOutsideTheViewTellNoCount(t *testing.T) {
	outside := tenant.OvertimeVenue{Name: "another branch", Outside: true, Generic: true}
	home := tenant.OvertimeVenue{LocationID: gridVenue, Name: "St Julians"}
	draw := func(worked []tenant.OvertimeVenue) string {
		t.Helper()
		rows := otRows()
		rows.rows[4].Worked = worked // Eve
		return overtimeRowIn(t, otGET(t, newOvertimeWorld(t, headOffice(), rows, otFigures()), otJune, http.StatusOK), otEve)
	}
	for name, pair := range map[string][2][]tenant.OvertimeVenue{
		"with the home venue": {{home, outside}, {home, outside, outside}},
		"alone":               {{outside}, {outside, outside}},
	} {
		if one, two := draw(pair[0]), draw(pair[1]); one != two {
			t.Errorf("%s: one venue outside the view draws\n%s\ntwo draw\n%s", name, one, two)
		}
	}
	if alone := draw([]tenant.OvertimeVenue{outside, outside}); strings.Contains(alone, "Worked at") || strings.Contains(alone, "bg-saffron/10") {
		t.Errorf("a person who worked only outside the view is not a plain row: %s", alone)
	}
	elsewhere := tenant.OvertimeVenue{Name: "Elsewhere", Partner: true, Generic: true}
	a, b := elsewhere, elsewhere
	a.LocationID, b.LocationID = uuid.New(), uuid.New()
	if row := draw([]tenant.OvertimeVenue{a, b}); !strings.Contains(row, "Worked at more than one unit, all of them at partner venues<") ||
		!strings.Contains(row, `class="bg-saffron/10"`) {
		t.Errorf("two unnamed partner venues are not an amber row with their own sentence: %s", row)
	}
}
