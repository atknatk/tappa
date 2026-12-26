package myleave

import (
	"context"
	"crypto/rand"
	"errors"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/domain/leave"
	"github.com/atknatk/tappa/internal/domain/leaverules"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/session"
)

const testBase = "https://taptime.mt"

// says is whether an HTML body carries a sentence (templ escapes its apostrophes).
func says(body, sentence string) bool {
	return strings.Contains(body, html.EscapeString(sentence))
}

// fakeRequests records every call; err is Request's answer.
type fakeRequests struct {
	asked []leave.Requester
	cmds  []leave.RequestCmd
	read  []leave.Requester
	err   error
	own   []leave.OwnRequest
}

func (f *fakeRequests) Request(_ context.Context, r leave.Requester, c leave.RequestCmd) (uuid.UUID, error) {
	f.asked, f.cmds = append(f.asked, r), append(f.cmds, c)
	if f.err != nil {
		return uuid.Nil, f.err
	}
	return uuid.New(), nil
}

func (f *fakeRequests) OwnRequests(_ context.Context, r leave.Requester) ([]leave.OwnRequest, error) {
	f.read = append(f.read, r)
	return f.own, nil
}

// fakeSessions resolves every cookie to one session of one person (live unless revoked).
type fakeSessions struct {
	id, tenant, employee uuid.UUID
	revoked              bool
}

func (f fakeSessions) Verify(context.Context, session.Token) (session.Resolved, error) {
	r := session.Resolved{ID: f.id, TenantID: f.tenant, EmployeeID: f.employee}
	if f.revoked {
		now := time.Now()
		r.RevokedAt = &now
		return r, session.ErrRevoked
	}
	return r, nil
}

type noAudit struct{}

func (noAudit) Record(context.Context, audit.Event) (uuid.UUID, error) { return uuid.New(), nil }

type world struct {
	query string // appended to the page's address (a GET's ?sent=1)
	page  *Page
	reqs  *fakeRequests
	sess  fakeSessions
	route http.Handler
}

func newWorld(t *testing.T) *world {
	t.Helper()
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Env: config.EnvDev, BaseURL: testBase, SessionHMACKey: config.NewKey(key)}
	w := &world{reqs: &fakeRequests{}, sess: fakeSessions{id: uuid.New(), tenant: uuid.New(), employee: uuid.New()}}
	p, err := New(w.reqs, &w.sess, noAudit{}, cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	w.page = p
	r := chi.NewRouter()
	p.Mount(r)
	w.route = r
	return w
}

func (w *world) do(t *testing.T, method string, form url.Values, cookie bool, header map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var body *strings.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	} else {
		body = strings.NewReader("")
	}
	r := httptest.NewRequest(method, testBase+Path+w.query, body)
	if form != nil {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if cookie {
		r.AddCookie(&http.Cookie{Name: session.CookieName, Value: "FAKEsessionFAKEsessionFAKEsessionFAKEsess12"})
	}
	for k, v := range header {
		r.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	w.route.ServeHTTP(rec, r)
	return rec
}

// form is a well-formed request of this world's session: the kind and the days, and a token minted for it.
func (w *world) form(t *testing.T, kind string) url.Values {
	t.Helper()
	tok, err := w.page.tokens.mint(w.sess.id)
	if err != nil {
		t.Fatal(err)
	}
	return url.Values{"token": {tok}, "kind": {kind}, "from": {"2027-03-01"}, "through": {"2027-03-03"}}
}

// TestMyLeave_WithNoLiveSessionNothingIsReadOrWritten: no cookie, or a revoked session -- GET and POST answer the plain
// page (200), read no request and write none.
func TestMyLeave_WithNoLiveSessionNothingIsReadOrWritten(t *testing.T) {
	for _, revoked := range []bool{false, true} {
		w := newWorld(t)
		w.sess.revoked = revoked
		cookie := revoked
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			rec := w.do(t, method, w.form(t, "annual"), cookie, nil)
			if rec.Code != http.StatusOK || !says(rec.Body.String(), textSignedOut) {
				t.Errorf("revoked=%v %s: %d, want the signed-out page", revoked, method, rec.Code)
			}
		}
		if len(w.reqs.asked) != 0 || len(w.reqs.read) != 0 {
			t.Errorf("revoked=%v: %d requests written, %d reads; want none", revoked, len(w.reqs.asked), len(w.reqs.read))
		}
	}
}

// TestMyLeave_TheCookiesPersonIsTheRequester (My hours' G32-a pattern): the request is the session's person in the
// session's business, whatever the body says -- a body naming another person or business changes nothing. A written
// request answers 303 to the page, which says "Request sent.".
func TestMyLeave_TheCookiesPersonIsTheRequester(t *testing.T) {
	w := newWorld(t)
	f := w.form(t, "annual")
	f.Set("employee_id", uuid.NewString())
	f.Set("tenant_id", uuid.NewString())
	f.Set("person", uuid.NewString())
	rec := w.do(t, http.MethodPost, f, true, map[string]string{"Origin": testBase})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != Path+"?sent=1" {
		t.Fatalf("the request answered %d %q, want 303 to the page", rec.Code, rec.Header().Get("Location"))
	}
	if len(w.reqs.asked) != 1 {
		t.Fatalf("%d requests written, want 1", len(w.reqs.asked))
	}
	got := w.reqs.asked[0]
	if got.TenantID() != w.sess.tenant || got.EmployeeID() != w.sess.employee {
		t.Errorf("the requester is %v/%v, want the session's %v/%v", got.TenantID(), got.EmployeeID(), w.sess.tenant, w.sess.employee)
	}
	c := w.reqs.cmds[0]
	if c.Code != leaverules.Annual || c.From.String() != "2027-03-01" || c.Through.String() != "2027-03-03" {
		t.Errorf("the command is %+v", c)
	}
	w.query = "?" + sentQuery + "=1"
	page := w.do(t, http.MethodGet, nil, true, nil)
	w.query = ""
	if !says(page.Body.String(), textSent) {
		t.Error("the page after the redirect does not say the request was sent")
	}
	// The form posts to the page's own path (the template writes it; internal/handler's form inventory names it).
	if !strings.Contains(page.Body.String(), `action="`+Path+`"`) {
		t.Error("the form does not post to the page's path")
	}
	// The mutual link (U5 YES): the page links back to My hours.
	if !strings.Contains(page.Body.String(), `href="`+HoursPath+`"`) {
		t.Error("the page does not link back to My hours")
	}
	if len(w.reqs.read) != 1 || w.reqs.read[0].EmployeeID() != w.sess.employee {
		t.Error("the page read another person's requests")
	}
}

// TestMyLeave_ACrossOriginPostWritesNothing: a post from another origin is 403 and writes nothing. CONTROL: no Origin
// header (a same-site form some browsers send without one) is the request.
func TestMyLeave_ACrossOriginPostWritesNothing(t *testing.T) {
	w := newWorld(t)
	rec := w.do(t, http.MethodPost, w.form(t, "annual"), true, map[string]string{"Origin": "https://evil.example"})
	if rec.Code != http.StatusForbidden || len(w.reqs.asked) != 0 {
		t.Errorf("a cross-origin post: %d with %d writes, want 403 and none", rec.Code, len(w.reqs.asked))
	}
	if rec := w.do(t, http.MethodPost, w.form(t, "annual"), true, nil); rec.Code != http.StatusSeeOther || len(w.reqs.asked) != 1 {
		t.Errorf("CONTROL: a post with no Origin: %d with %d writes, want 303 and one", rec.Code, len(w.reqs.asked))
	}
}

// TestMyLeave_AKindOutsideTheThreeWritesNothing (U5-b): sick, maternity, weekly off and a made-up word are the form's
// sentence (400) and write nothing; sick and maternity are never offered. CONTROL: each of the three is written.
func TestMyLeave_AKindOutsideTheThreeWritesNothing(t *testing.T) {
	w := newWorld(t)
	for _, k := range []string{"sick", "maternity", "weekly_off", "holiday", ""} {
		rec := w.do(t, http.MethodPost, w.form(t, k), true, nil)
		if rec.Code != http.StatusBadRequest || !says(rec.Body.String(), textBadForm) {
			t.Errorf("kind %q: %d, want the form's 400", k, rec.Code)
		}
	}
	if len(w.reqs.asked) != 0 {
		t.Fatalf("%d requests written for kinds outside the three", len(w.reqs.asked))
	}
	page := w.do(t, http.MethodGet, nil, true, nil).Body.String()
	for _, k := range []string{`value="sick"`, `value="maternity"`, `value="weekly_off"`} {
		if strings.Contains(page, k) {
			t.Errorf("the form offers %s", k)
		}
	}
	for _, k := range []string{"annual", "unpaid", "day_off"} {
		if rec := w.do(t, http.MethodPost, w.form(t, k), true, nil); rec.Code != http.StatusSeeOther {
			t.Errorf("CONTROL: kind %q: %d, want 303", k, rec.Code)
		}
	}
}

// TestMyLeave_AnotherSessionsOrAStaleTokenWritesNothing: the form token is bound to the session and to its lifetime.
func TestMyLeave_AnotherSessionsOrAStaleTokenWritesNothing(t *testing.T) {
	w := newWorld(t)
	other, err := w.page.tokens.mint(uuid.New())
	if err != nil {
		t.Fatal(err)
	}
	stale := w.page.tokens
	stale.now = func() time.Time { return time.Now().Add(-tokenTTL - time.Minute) }
	old, err := stale.mint(w.sess.id)
	if err != nil {
		t.Fatal(err)
	}
	for name, tok := range map[string]string{"another session's": other, "a stale": old, "a tampered": other[:len(other)-2] + "AA", "no": ""} {
		f := w.form(t, "annual")
		f.Set("token", tok)
		rec := w.do(t, http.MethodPost, f, true, nil)
		if rec.Code != http.StatusBadRequest || !says(rec.Body.String(), textExpired) {
			t.Errorf("%s token: %d, want 400 with the expiry sentence", name, rec.Code)
		}
	}
	if len(w.reqs.asked) != 0 {
		t.Errorf("%d requests written with a bad token", len(w.reqs.asked))
	}
}

// TestMyLeave_ARefusalIsThePersonsOwnSentence: each refusal of the domain is its sentence and status; a person no longer
// on the roster is the signed-out page; anything else is the problem page (500).
func TestMyLeave_ARefusalIsThePersonsOwnSentence(t *testing.T) {
	for _, c := range []struct {
		err      error
		status   int
		sentence string
	}{
		{leave.ErrSuspended, http.StatusForbidden, textSuspended},
		{leave.ErrTypeOff, http.StatusBadRequest, textTypeOff},
		{&leave.EmploymentError{Date: workweek.Date{Year: 2027, Month: 3, Day: 1}}, http.StatusConflict, textOutside},
		{tenant.Locked(tenant.UnitWeek{}), http.StatusConflict, textWeekLocked},
		{leave.ErrPunchesOnDay, http.StatusConflict, textPunched},
		{leave.ErrOverlap, http.StatusConflict, textOverlap},
		{&leave.GateError{Reason: leaverules.ReasonAnnualUsedUp}, http.StatusBadRequest, textGate},
		{tenant.ErrUnitChanged, http.StatusConflict, textTryAgain},
		{leave.ErrNoRequester, http.StatusOK, textSignedOut},
		{errors.New("boom"), http.StatusInternalServerError, textProblemBody},
	} {
		w := newWorld(t)
		w.reqs.err = c.err
		rec := w.do(t, http.MethodPost, w.form(t, "annual"), true, nil)
		if rec.Code != c.status || !says(rec.Body.String(), c.sentence) {
			t.Errorf("%v: %d, want %d with %q", c.err, rec.Code, c.status, c.sentence)
		}
	}
}

// TestMyLeave_PastTheHorizonIsItsOwnSentence (the coordinator's horizon, 2026-12-26): a request past
// leave.RequestHorizonMonths is the form's 400 with its own sentence, not the form's; CONTROL: a plain ErrInvalid keeps
// the form's sentence.
func TestMyLeave_PastTheHorizonIsItsOwnSentence(t *testing.T) {
	w := newWorld(t)
	w.reqs.err = leave.ErrBeyondHorizon
	rec := w.do(t, http.MethodPost, w.form(t, "annual"), true, nil)
	if body := rec.Body.String(); rec.Code != http.StatusBadRequest || !says(body, textBeyondHorizon) || says(body, textBadForm) {
		t.Errorf("past the horizon: %d, want 400 with %q alone", rec.Code, textBeyondHorizon)
	}
	w = newWorld(t)
	w.reqs.err = leave.ErrInvalid
	rec = w.do(t, http.MethodPost, w.form(t, "annual"), true, nil)
	if body := rec.Body.String(); rec.Code != http.StatusBadRequest || !says(body, textBadForm) || says(body, textBeyondHorizon) {
		t.Errorf("CONTROL: a plain invalid request: %d, want 400 with %q alone", rec.Code, textBadForm)
	}
}

// TestMyLeave_TheListSaysTheOutcomeNeverWhy (U5-a): a rejected request is "Not approved"; the page has no reason, writer
// or decider to show -- leave.OwnRequest carries none.
func TestMyLeave_TheListSaysTheOutcomeNeverWhy(t *testing.T) {
	w := newWorld(t)
	d := workweek.Date{Year: 2027, Month: 3, Day: 1}
	w.reqs.own = []leave.OwnRequest{
		{ID: uuid.New(), Code: leaverules.Annual, From: d, Through: d, State: leave.RequestNotApproved},
		{ID: uuid.New(), Code: leaverules.Unpaid, From: d, Through: d.AddDays(2), State: leave.RequestWaiting},
		{ID: uuid.New(), Code: leaverules.DayOff, From: d, Through: d, State: leave.RequestApproved},
	}
	body := w.do(t, http.MethodGet, nil, true, nil).Body.String()
	for _, want := range []string{textNotApproved, textWaiting, textApproved, textAnnual, textUnpaid, textDayOff} {
		if !says(body, want) {
			t.Errorf("the list does not say %q", want)
		}
	}
}

// TestMyLeave_EveryAnswerIsNotStoredAndScriptless: no-store and the page's policy on every answer.
func TestMyLeave_EveryAnswerIsNotStoredAndScriptless(t *testing.T) {
	w := newWorld(t)
	for _, rec := range []*httptest.ResponseRecorder{
		w.do(t, http.MethodGet, nil, false, nil), w.do(t, http.MethodGet, nil, true, nil),
		w.do(t, http.MethodPost, w.form(t, "sick"), true, nil),
	} {
		if rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Content-Security-Policy") != pageCSP {
			t.Errorf("%d: headers %v", rec.Code, rec.Header())
		}
	}
}
