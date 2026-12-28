package handler

// accountdeletion_test.go -- M16-55's page (ADR 0051 §2.9.2-§2.9.5) with fakes: [H55-a] the failures answer
// alike; [H55-c] a repeat tells nobody; [H55-g] no address, password, cookie value or token in the log;
// [H55-h] the receipt goes to the requester and the owners' notice excludes them; [H55-j] the flag off
// mounts no POST and compares no password; [H55-k] step 2 needs a valid, unexpired step; [H54-a] the app's
// render links only inside the closed set. The database's half is internal/domain/tenant's and
// internal/adminauth's DB tests.

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/web/templates/email"
	"github.com/atknatk/tappa/web/templates/pages"
)

const (
	adEmail    = "owner-ad@example.test"
	adPassword = "correct horse battery staple"
)

type fakeProver struct {
	mu    sync.Mutex
	owned []adminauth.OwnedBusiness
	err   error
	calls int
}

func (f *fakeProver) ProveOwnership(_ context.Context, email, password string) ([]adminauth.OwnedBusiness, adminauth.Authentication, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.err != nil || email != adEmail || password != adPassword {
		if f.err != nil {
			return nil, adminauth.Authentication{}, f.err
		}
		return nil, adminauth.Authentication{}, adminauth.ErrBadCredentials
	}
	return f.owned, adminauth.Authentication{}, nil
}

type fakeRequester struct {
	mu    sync.Mutex
	asked tenant.BusinessDeletionAsked
	err   error
	asks  []tenant.BusinessDeletionAsk
}

func (f *fakeRequester) Request(_ context.Context, a tenant.BusinessDeletionAsk) (tenant.BusinessDeletionAsked, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asks = append(f.asks, a)
	return f.asked, f.err
}

type recordingPersons struct {
	mu sync.Mutex
	n  []PersonNotice
}

func (r *recordingPersons) Submit(_ context.Context, n PersonNotice) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.n = append(r.n, n)
}

type recordingOwners struct {
	mu sync.Mutex
	n  []OwnerNotice
}

func (r *recordingOwners) Submit(_ context.Context, n OwnerNotice) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.n = append(r.n, n)
}

type adRig struct {
	d       *AccountDeletion
	h       http.Handler
	prover  *fakeProver
	req     *fakeRequester
	persons *recordingPersons
	owners  *recordingOwners
	logs    *bytes.Buffer
	tenant  uuid.UUID
	admin   uuid.UUID
}

func newADRig(t *testing.T, on bool) *adRig {
	t.Helper()
	cfg := adminTestConfig()
	cfg.BusinessDeletion = on
	g := &adRig{prover: &fakeProver{}, req: &fakeRequester{}, persons: &recordingPersons{}, owners: &recordingOwners{},
		logs: &bytes.Buffer{}, tenant: uuid.New(), admin: uuid.New()}
	g.prover.owned = []adminauth.OwnedBusiness{{AdminUserID: g.admin, TenantID: g.tenant, TenantName: "Kebab Factory Ltd"}}
	g.req.asked = tenant.BusinessDeletionAsked{RequestID: uuid.New(), TenantName: "Kebab Factory Ltd", Timezone: "Europe/Malta", At: time.Now()}
	log := slog.New(slog.NewTextHandler(g.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	budgets := SignInBudgets{flood: newLimiter(adminFloodLimit, adminFloodPeriod), attempt: newLimiter(adminAttemptLimit, adminAttemptPeriod),
		work: newLimiter(adminLoginWorkLimit, adminLoginWorkPeriod)}
	var err error
	if on {
		g.d, err = NewAccountDeletion(cfg, g.prover, g.req, g.persons, g.owners, budgets, log)
	} else {
		g.d, err = NewAccountDeletion(cfg, nil, nil, nil, nil, SignInBudgets{}, log)
	}
	if err != nil {
		t.Fatal(err)
	}
	r := chi.NewRouter()
	g.d.Mount(r)
	g.h = r
	return g
}

var adCSRF = regexp.MustCompile(`name="csrf" value="([^"]+)"`)

// adState is the browser: its step cookie and the last page's token.
type adState struct {
	cookie *http.Cookie
	csrf   string
}

func (g *adRig) get(t *testing.T, path string) (*httptest.ResponseRecorder, adState) {
	t.Helper()
	w := httptest.NewRecorder()
	g.h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	return w, g.stateOf(w, adState{})
}

func (g *adRig) stateOf(w *httptest.ResponseRecorder, prev adState) adState {
	st := prev
	for _, c := range w.Result().Cookies() {
		if c.Name == accountDeletionCookieName {
			if c.MaxAge < 0 {
				st.cookie = nil
			} else {
				st.cookie = c
			}
		}
	}
	if m := adCSRF.FindStringSubmatch(w.Body.String()); m != nil {
		st.csrf = m[1]
	}
	return st
}

func (g *adRig) post(t *testing.T, st adState, form url.Values) (*httptest.ResponseRecorder, adState) {
	t.Helper()
	if st.csrf != "" && form.Get("csrf") == "" {
		form.Set("csrf", st.csrf)
	}
	r := httptest.NewRequest(http.MethodPost, accountDeletionPath, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", testBaseURL)
	if st.cookie != nil {
		r.AddCookie(&http.Cookie{Name: st.cookie.Name, Value: st.cookie.Value})
	}
	w := httptest.NewRecorder()
	g.h.ServeHTTP(w, r)
	return w, g.stateOf(w, st)
}

func (g *adRig) proven(t *testing.T) adState {
	t.Helper()
	_, st := g.get(t, accountDeletionPath)
	w, st := g.post(t, st, url.Values{"step": {"1"}, "email": {adEmail}, "password": {adPassword}})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Type the business's name") {
		t.Fatalf("step 1: %d\n%s", w.Code, w.Body.String())
	}
	return st
}

// TestAccountDeletion_ThePathIsThePagesPath: the handler's path, the page's and the receipt's link are one.
func TestAccountDeletion_ThePathIsThePagesPath(t *testing.T) {
	if accountDeletionPath != pages.AccountDeletionPath {
		t.Fatalf("handler %q, pages %q", accountDeletionPath, pages.AccountDeletionPath)
	}
	if _, err := email.RenderBusinessDeletionRequested(context.Background(), accountDeletionLink(testBaseURL),
		email.BusinessDeletionView{BaseURL: testBaseURL, RequestedAt: time.Now()}); err != nil {
		t.Fatalf("the receipt refuses the page's link: %v", err)
	}
}

// TestAccountDeletion_TheFlagOffDrawsTheEmployeeSectionAlone [H55-j].
func TestAccountDeletion_TheFlagOffDrawsTheEmployeeSectionAlone(t *testing.T) {
	g := newADRig(t, false)
	w, st := g.get(t, accountDeletionPath)
	body := w.Body.String()
	if w.Code != http.StatusOK || !strings.Contains(body, "If you work at a business that uses Taptime") {
		t.Fatalf("GET: %d", w.Code)
	}
	if strings.Contains(body, "If you own a business") || strings.Contains(body, `type="password"`) || st.cookie != nil {
		t.Error("the flag off draws the owner form or sets the step cookie")
	}
	r := httptest.NewRequest(http.MethodPost, accountDeletionPath, strings.NewReader(url.Values{"step": {"1"}, "email": {adEmail}, "password": {adPassword}}.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	pw := httptest.NewRecorder()
	g.h.ServeHTTP(pw, r)
	if pw.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST with the flag off = %d, want 405 (not mounted)", pw.Code)
	}
	if g.prover.calls != 0 {
		t.Error("a password was compared with the flag off")
	}
}

// TestAccountDeletion_TheOwnerSentenceIsDrawnOnlyWithTheOwnerSection (Q13 triage #9, coordinator decision
// 2026-12-28): the intro sentence "…or own one" speaks of the owner's way, so it is drawn only where that way is --
// the flag on, where the page draws the owner section (the view's Owner) -- and never with the flag off, where
// the page is the employee section alone. The page is public and reads no session: "the viewer is an owner" is
// the owner section being drawn, not a signed-in owner. CONTROL: the employee heading is drawn either way.
func TestAccountDeletion_TheOwnerSentenceIsDrawnOnlyWithTheOwnerSection(t *testing.T) {
	const sentence = "How you delete your account depends on whether you work at a business that uses Taptime or own one."
	for _, c := range []struct {
		name string
		on   bool
		want bool
	}{
		{"the flag off: the employee section alone, no owner", false, false},
		{"the flag on: the owner section is drawn", true, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			w, _ := newADRig(t, c.on).get(t, accountDeletionPath)
			body := w.Body.String()
			if w.Code != http.StatusOK || !strings.Contains(body, "If you work at a business that uses Taptime") {
				t.Fatalf("CONTROL: GET = %d, or the employee section is not drawn", w.Code)
			}
			if got := strings.Contains(body, sentence); got != c.want {
				t.Errorf("the owner sentence drawn = %v, want %v", got, c.want)
			}
			if got := strings.Contains(body, "If you own a business on Taptime"); got != c.want {
				t.Errorf("PREMISE: the owner section drawn = %v, want %v", got, c.want)
			}
		})
	}
}

// TestAccountDeletion_TheOwnerFlowSendsTheReceiptAndTheOwnersNotice [H55-h]: step 1 proves, step 2 names a
// business of the proof and types its name; the request carries the proven pair; the receipt goes to the
// requester (an administrator's notice) and the owners' notice excludes them.
func TestAccountDeletion_TheOwnerFlowSendsTheReceiptAndTheOwnersNotice(t *testing.T) {
	g := newADRig(t, true)
	st := g.proven(t)
	w, st := g.post(t, st, url.Values{"step": {"2"}, "tenant": {g.tenant.String()}, "name": {"Kebab Factory Ltd"}})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Your request was sent") {
		t.Fatalf("step 2: %d\n%s", w.Code, w.Body.String())
	}
	if st.cookie != nil {
		t.Error("the step cookie outlives the request")
	}
	if len(g.req.asks) != 1 || g.req.asks[0].TenantID != g.tenant || g.req.asks[0].AdminUserID != g.admin {
		t.Fatalf("the request carried %+v", g.req.asks)
	}
	if len(g.persons.n) != 1 || g.persons.n[0].Kind != personNoticeBusinessDeletionRequested || g.persons.n[0].AdminUserID != g.admin ||
		g.persons.n[0].TenantID != g.tenant {
		t.Errorf("the receipt is %+v, want one to the requesting administrator", g.persons.n)
	}
	if len(g.owners.n) != 1 || g.owners.n[0].Kind != ownerNoticeBusinessDeletionRequest || g.owners.n[0].Exclude != g.admin ||
		g.owners.n[0].RequestID != g.req.asked.RequestID {
		t.Errorf("the owners' notice is %+v, want one excluding the requester and naming the request", g.owners.n)
	}
}

// TestAccountDeletion_TheFailuresAnswerAlike [H55-a, the page's half]: an unknown address, a wrong password
// and a proof that names no owned business (the prover's one ErrBadCredentials) are the same status and
// bytes, and write nothing.
func TestAccountDeletion_TheFailuresAnswerAlike(t *testing.T) {
	g := newADRig(t, true)
	var first string
	for i, form := range []url.Values{
		{"step": {"1"}, "email": {"nobody@example.test"}, "password": {adPassword}},
		{"step": {"1"}, "email": {adEmail}, "password": {"wrong"}},
		{"step": {"1"}, "email": {adEmail}, "password": {""}},
	} {
		_, st := g.get(t, accountDeletionPath)
		w, _ := g.post(t, st, form)
		body := adCSRF.ReplaceAllString(w.Body.String(), "")
		if w.Code != http.StatusUnauthorized || !strings.Contains(body, deletionErrorCredentials) {
			t.Fatalf("failure %d: %d", i, w.Code)
		}
		if i == 0 {
			first = body
		} else if body != first {
			t.Errorf("failure %d answers other bytes than the first", i)
		}
	}
	if len(g.req.asks) != 0 || len(g.persons.n) != 0 || len(g.owners.n) != 0 {
		t.Error("a failed proof wrote or told something")
	}
}

// TestAccountDeletion_StepTwoNeedsAValidStep [H55-k]: no cookie, an expired one, a tampered one, a token that
// does not match, and a business the proof does not own -- each the expired step, nothing requested.
func TestAccountDeletion_StepTwoNeedsAValidStep(t *testing.T) {
	g := newADRig(t, true)
	st := g.proven(t)
	form := func() url.Values {
		return url.Values{"step": {"2"}, "tenant": {g.tenant.String()}, "name": {"Kebab Factory Ltd"}}
	}
	expect := func(what string, s adState, f url.Values) {
		t.Helper()
		w, _ := g.post(t, s, f)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "That step expired") {
			t.Errorf("%s: %d", what, w.Code)
		}
	}
	expect("no cookie", adState{csrf: st.csrf}, form())
	tampered := *st.cookie
	tampered.Value = strings.Replace(tampered.Value, ".", "x.", 1)
	expect("a tampered cookie", adState{cookie: &tampered, csrf: st.csrf}, form())
	other := form()
	other.Set("csrf", "not-the-token")
	expect("another token", st, other)
	stranger := form()
	stranger.Set("tenant", uuid.NewString())
	expect("a business the proof does not own", st, stranger)
	// Expired: the same cookie read eleven minutes later.
	g.d.steps.now = func() time.Time { return time.Now().Add(accountDeletionStepTTL + time.Minute) }
	st2 := g.proven(t) // minted "now+11m" -- read back at the same clock, it is valid; move the clock on
	g.d.steps.now = func() time.Time { return time.Now().Add(2 * (accountDeletionStepTTL + time.Minute)) }
	expect("an expired step", st2, form())
	if len(g.req.asks) != 0 {
		t.Errorf("an invalid step reached the request %d time(s)", len(g.req.asks))
	}
}

// TestAccountDeletion_ARepeatTellsNobody [H55-c, the page's half; review F4]: no notice, and the done screen says a
// request is already open -- not that one was sent, not that anybody was signed out.
func TestAccountDeletion_ARepeatTellsNobody(t *testing.T) {
	g := newADRig(t, true)
	g.req.asked = tenant.BusinessDeletionAsked{Repeat: true}
	st := g.proven(t)
	w, _ := g.post(t, st, url.Values{"step": {"2"}, "tenant": {g.tenant.String()}, "name": {"Kebab Factory Ltd"}})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "A request is already open") ||
		strings.Contains(w.Body.String(), "You were signed out") || strings.Contains(w.Body.String(), "Your request was sent") {
		t.Fatalf("a repeat: %d -- it must say a request is open and claim no sign-out:\n%s", w.Code, w.Body.String())
	}
	if len(g.persons.n) != 0 || len(g.owners.n) != 0 {
		t.Error("a repeat sent a notice")
	}
}

// TestAccountDeletion_AMistypedNameIsAskedAgain: 422, the chosen business named again, nothing sent.
func TestAccountDeletion_AMistypedNameIsAskedAgain(t *testing.T) {
	g := newADRig(t, true)
	g.req.err = tenant.ErrBusinessNameMismatch
	g.req.asked = tenant.BusinessDeletionAsked{TenantName: "Kebab Factory Ltd"}
	st := g.proven(t)
	w, _ := g.post(t, st, url.Values{"step": {"2"}, "tenant": {g.tenant.String()}, "name": {"Kebab"}})
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "Kebab Factory Ltd") {
		t.Fatalf("a mistyped name: %d", w.Code)
	}
	if len(g.persons.n) != 0 || len(g.owners.n) != 0 {
		t.Error("a refused request sent a notice")
	}
	g.req.err = errors.New("boom")
	w, _ = g.post(t, st, url.Values{"step": {"2"}, "tenant": {g.tenant.String()}, "name": {"Kebab Factory Ltd"}})
	if w.Code != http.StatusInternalServerError {
		t.Errorf("a failing request: %d", w.Code)
	}
}

// TestAccountDeletion_NothingSecretIsLogged [H55-g]: the whole flow -- a refused proof, a proof, a request --
// with the log at debug: no address, password, step cookie value or token in it.
func TestAccountDeletion_NothingSecretIsLogged(t *testing.T) {
	g := newADRig(t, true)
	_, st := g.get(t, accountDeletionPath)
	g.post(t, st, url.Values{"step": {"1"}, "email": {adEmail}, "password": {"wrong-" + adPassword}})
	st = g.proven(t)
	cookie, csrf := st.cookie.Value, st.csrf
	g.post(t, st, url.Values{"step": {"2"}, "tenant": {g.tenant.String()}, "name": {"Kebab Factory Ltd"}})
	out := g.logs.String()
	if !strings.Contains(out, "account deletion") {
		t.Fatalf("CONTROL: the log carries no line of the page: %q", out)
	}
	for what, v := range map[string]string{"the address": adEmail, "the password": adPassword, "the cookie": cookie, "the token": csrf} {
		if strings.Contains(out, v) {
			t.Errorf("the log carries %s", what)
		}
	}
}

// TestAccountDeletion_TheAppsRenderLinksOnlyInsideTheClosedSet [H54-a]: ?client=app sets the app's view
// cookie and draws the app's chrome; every link and form of the page -- the employee section, the owner
// form at each step -- stays inside ADR 0051 §2.6's closed set.
func TestAccountDeletion_TheAppsRenderLinksOnlyInsideTheClosedSet(t *testing.T) {
	g := newADRig(t, true)
	w := httptest.NewRecorder()
	g.h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, accountDeletionPath+"?client=app", nil))
	viewCookie := false
	for _, c := range w.Result().Cookies() {
		viewCookie = viewCookie || c.Name == appViewCookieName
	}
	if !viewCookie || !appModeDrawn(w.Body.String()) {
		t.Fatalf("?client=app: view cookie %v, drawn for the app %v", viewCookie, appModeDrawn(w.Body.String()))
	}
	if p := appModeLinkProblems("account-deletion", w.Body.String()); len(p) != 0 {
		t.Errorf("the app's page links outside the set: %v", p)
	}
	// Step 2 in the app (the view cookie carries the chrome; the form posts with the flag).
	st := g.stateOf(w, adState{})
	r := httptest.NewRequest(http.MethodPost, accountDeletionPath+"?client=app",
		strings.NewReader(url.Values{"step": {"1"}, "email": {adEmail}, "password": {adPassword}, "csrf": {st.csrf}}.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", testBaseURL)
	r.AddCookie(&http.Cookie{Name: st.cookie.Name, Value: st.cookie.Value})
	r.AddCookie(&http.Cookie{Name: appViewCookieName, Value: appViewCookieValue})
	w2 := httptest.NewRecorder()
	g.h.ServeHTTP(w2, r)
	if w2.Code != http.StatusOK {
		t.Fatalf("step 1 in the app: %d", w2.Code)
	}
	if p := appModeLinkProblems("account-deletion-business", w2.Body.String()); len(p) != 0 {
		t.Errorf("the app's step 2 links outside the set: %v", p)
	}
}

var _ = config.BusinessDeletionOn

// TestOwnerNotices_ABusinessDeletionNoticeSkipsTheRequester [H55-h, the queue's half]: with two owners only
// the other is e-mailed and its row targets the request; with the requester as the only owner nobody is
// e-mailed and no row is written (no notice was owed -- the requester has the receipt).
func TestOwnerNotices_ABusinessDeletionNoticeSkipsTheRequester(t *testing.T) {
	two := newOwnerFixture(t, 2, true)
	request := uuid.New()
	two.q.Submit(context.Background(), OwnerNotice{Kind: ownerNoticeBusinessDeletionRequest, TenantID: two.tenant, RequestID: request,
		Exclude: two.owners[0], TenantName: "Kebab Factory Ltd", TenantVerified: true, At: time.Now(), Zone: time.UTC})
	two.drain(t)
	if to := two.send.to(); len(to) != 1 || to[0] != two.dir.addresses[two.owners[1]] {
		t.Errorf("two owners: e-mailed %v, want only the other owner", to)
	}
	two.trail.mu.Lock()
	rows := append([]audit.Event(nil), two.trail.events...)
	two.trail.mu.Unlock()
	if len(rows) != 1 || rows[0].Action != ActionBusinessDeletionNoticeSent || rows[0].Target != request.String() {
		t.Errorf("two owners: rows %+v, want one sent row targeting the request", rows)
	}

	one := newOwnerFixture(t, 1, true)
	one.q.Submit(context.Background(), OwnerNotice{Kind: ownerNoticeBusinessDeletionRequest, TenantID: one.tenant, RequestID: uuid.New(),
		Exclude: one.owners[0], At: time.Now(), Zone: time.UTC})
	one.drain(t)
	one.trail.mu.Lock()
	n := len(one.trail.events)
	one.trail.mu.Unlock()
	if len(one.send.to()) != 0 || n != 0 {
		t.Errorf("the only owner asked: %d e-mail(s), %d row(s), want none", len(one.send.to()), n)
	}
}
