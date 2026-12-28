package operator_test

// tenantrms_test.go -- M17-42 (migration 00166): the tenant overview's RMS card and its four writes,
// POST /operator/tenants/{id}/rms, /rms/clear, /rms/feed and /rms/feed/close, on the shipped router
// with the fake store (rig_test.go). The header table of their response classes (C253-C271); the
// sentence read from the overview, not from the write, through mark -> open the feed -> refused
// clear -> close -> reopen -> clear -> refused open; no session and a cross-site POST never reach the
// store; the process log names the business and the operator and nothing of the session. Against
// PostgreSQL (the audit rows): tenantrms_db_test.go.

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/operatorauth"
)

// The header table's business -- fixed, so the 303s' Locations are designed constants
// (designedHeaders, op8r2_test.go).
const rmsHeaderTenant = "61400000-0000-4000-8000-0000000000d1"

// The headings, written out here rather than read from the handler, so a changed word is red.
const (
	headingRMSConnected          = "Marked connected."
	headingRMSNotConnected       = "Not marked — nothing changed."
	headingRMSCleared            = "Connection cleared."
	headingRMSFeedStillOpen      = "Not cleared — the correction feed is open."
	headingRMSStillConnected     = "It is still marked connected."
	headingRMSFeedOpened         = "Correction feed opened."
	headingRMSFeedNeedsConnected = "Not opened — the business is not marked connected."
	headingRMSFeedNotOpened      = "Not opened — nothing changed."
	headingRMSFeedClosed         = "Correction feed closed."
	headingRMSFeedNotClosed      = "It is still open."
)

var everyRMSHeading = []string{headingRMSConnected, headingRMSNotConnected, headingRMSCleared, headingRMSFeedStillOpen,
	headingRMSStillConnected, headingRMSFeedOpened, headingRMSFeedNeedsConnected, headingRMSFeedNotOpened, headingRMSFeedClosed,
	headingRMSFeedNotClosed}

// rmsHeadingsOn returns the RMS notice headings body carries.
func rmsHeadingsOn(body string) []string {
	var out []string
	for _, h := range everyRMSHeading {
		if strings.Contains(body, ">"+h+"</p>") {
			out = append(out, h)
		}
	}
	return out
}

func (g *rig) rmsWrites() []fakeRMSWrite {
	g.store.mu.Lock()
	defer g.store.mu.Unlock()
	return slices.Clone(g.store.rmsWrites)
}

// rmsPost is one of the four writes' requests, same-origin; tail is "", "/clear", "/feed" or
// "/feed/close".
func rmsPost(tenant, tail string, c ...*http.Cookie) req {
	return req{method: http.MethodPost, path: "/operator/tenants/" + tenant + "/rms" + tail, form: url.Values{},
		origin: opOrigin, cookies: c}
}

// ------------------------------------------------------------ the header table --

// TestOperatorHeaders_TheRMSClassesCarryThePolicy drives the nineteen response classes of the
// overview's RMS card (C253-C271) with the 40-class test's hostile drive and checks
// (runHeaderClasses), each held to its classRoutes entry.
//
// PART I -- measured on these nineteen, at WriteHeader: the designed status, route and headers (no
// Location but the sign-in's and, on the four accepted writes, the overview with the asked word;
// nothing of the hostile query); no hostile value in a header or the body; no script; and the
// counts: the cross-origin POST (C255) and the 405s make no store call; the malformed ids make no
// read and no write; each accepted write one write and no read; each write's context carries the
// write's bound.
//
// PART II -- the list above, on these nineteen classes.
//
// PART III -- This test measures the nineteen classes and the raw and query-escaped forms only; no
// completeness claim.
func TestOperatorHeaders_TheRMSClassesCarryThePolicy(t *testing.T) {
	g := newRig(t)
	tenant := uuid.MustParse(rmsHeaderTenant)
	g.seedOverview(db.TenantOverview{ID: tenant, Name: "FAKE RMS Header Business Ltd", Plan: "founding"})
	ad := &addrs{}
	last := &driveLog{}
	send := func(r req) *httptest.ResponseRecorder {
		if r.remote == "" {
			r.remote = ad.next() + ":1"
		}
		r.host = opHost
		*last = driveLog{r.method, r.path}
		return g.do(hostileDrive(r))
	}
	sfs := map[string]string{"Sec-Fetch-Site": "same-origin"}
	signIn := func() *http.Cookie {
		t.Helper()
		f := g.active()
		ch := cookie(send(req{method: http.MethodPost, path: "/operator/login", origin: opOrigin,
			form: url.Values{"email": {f.email}, "password": {f.password}}}), operatorauth.ChallengeCookieName)
		if ch == nil {
			t.Fatal("PREMISE: no challenge")
		}
		s := cookie(send(req{method: http.MethodPost, path: "/operator/login/totp", origin: opOrigin,
			form: url.Values{"code": {totpAt(f.key, g.now)}}, cookies: []*http.Cookie{ch}}), operatorauth.SessionCookieName)
		if s == nil {
			t.Fatal("PREMISE: no session")
		}
		return s
	}
	view := func(path string) req {
		return req{method: http.MethodGet, path: path, header: sfs}
	}
	once := func(r func() req) func() *httptest.ResponseRecorder {
		return func() *httptest.ResponseRecorder { return send(r()) }
	}
	calls := map[string]map[string]int{}
	counted := func(class string, drive func() *httptest.ResponseRecorder) func() *httptest.ResponseRecorder {
		return func() *httptest.ResponseRecorder {
			reads, writes, total := g.store.count("TenantDetail"), len(g.rmsWrites()), g.store.total()
			w := drive()
			calls[class] = map[string]int{"reads": g.store.count("TenantDetail") - reads, "writes": len(g.rmsWrites()) - writes,
				"all": g.store.total() - total}
			return w
		}
	}
	signedIn := func(class string, r func(c *http.Cookie) req) func() *httptest.ResponseRecorder {
		return func() *httptest.ResponseRecorder {
			c := signIn()
			return counted(class, once(func() req { return r(c) }))()
		}
	}
	failing := func(class, method string, err error, r func(c *http.Cookie) req) func() *httptest.ResponseRecorder {
		return func() *httptest.ResponseRecorder {
			c := signIn()
			defer g.failStore(method, err)()
			return counted(class, once(func() req { return r(c) }))()
		}
	}
	malformed := strings.ReplaceAll(rmsHeaderTenant, "-", "")
	route := func(tail string) func(c *http.Cookie) req {
		return func(c *http.Cookie) req { return rmsPost(rmsHeaderTenant, tail, c) }
	}
	bad := func(tail string) func(c *http.Cookie) req {
		return func(c *http.Cookie) req { return rmsPost(malformed, tail, c) }
	}
	classes := []headerClass{
		{"C253 mark connected", 303, signedIn("C253", route(""))},
		{"C254 mark without a cookie", 303, counted("C254", once(func() req { return rmsPost(rmsHeaderTenant, "") }))},
		{"C255 mark, cross-origin", 403, signedIn("C255", func(c *http.Cookie) req {
			r := rmsPost(rmsHeaderTenant, "", c)
			r.origin, r.header = "https://taptime.mt", map[string]string{"Sec-Fetch-Site": "same-site"}
			return r
		})},
		{"C256 mark, a malformed id", 404, signedIn("C256", bad(""))},
		{"C257 mark, the write fails", 503, failing("C257", "SetRMSConnected", errFakeDB, route(""))},
		{"C258 mark, the write's session is refused", 303, failing("C258", "SetRMSConnected", db.ErrOperatorRefused, route(""))},
		{"C259 GET on the mark path", 405, counted("C259", once(func() req { return view("/operator/tenants/" + rmsHeaderTenant + "/rms") }))},
		{"C260 clear", 303, signedIn("C260", route("/clear"))},
		{"C261 clear, a malformed id", 404, signedIn("C261", bad("/clear"))},
		{"C262 clear, the write fails", 503, failing("C262", "SetRMSConnected", errFakeDB, route("/clear"))},
		{"C263 GET on the clear path", 405, counted("C263", once(func() req {
			return view("/operator/tenants/" + rmsHeaderTenant + "/rms/clear")
		}))},
		{"C264 open the feed", 303, signedIn("C264", route("/feed"))},
		{"C265 open the feed, a malformed id", 404, signedIn("C265", bad("/feed"))},
		{"C266 open the feed, the write fails", 503, failing("C266", "SetFeedCorrections", errFakeDB, route("/feed"))},
		{"C267 GET on the feed path", 405, counted("C267", once(func() req {
			return view("/operator/tenants/" + rmsHeaderTenant + "/rms/feed")
		}))},
		{"C268 close the feed", 303, signedIn("C268", route("/feed/close"))},
		{"C269 close the feed, a malformed id", 404, signedIn("C269", bad("/feed/close"))},
		{"C270 close the feed, the write fails", 503, failing("C270", "SetFeedCorrections", errFakeDB, route("/feed/close"))},
		{"C271 GET on the feed's close path", 405, counted("C271", once(func() req {
			return view("/operator/tenants/" + rmsHeaderTenant + "/rms/feed/close")
		}))},
	}
	if len(classes) != 19 {
		t.Fatalf("PREMISE: %d classes, the comment says 19", len(classes))
	}
	for i, c := range classes {
		if !strings.HasPrefix(c.name, "C"+strconv.Itoa(253+i)+" ") {
			t.Fatalf("PREMISE: class %d is named %q, want C%d", 253+i, c.name, 253+i)
		}
	}
	if scripted := runHeaderClasses(t, classes, last); len(scripted) != 0 {
		t.Errorf("classes %v loaded a script, want none", scripted)
	}
	none := map[string]int{"all": 0}
	noWrite := map[string]int{"reads": 0, "writes": 0}
	oneWrite := map[string]int{"reads": 0, "writes": 1}
	failed := map[string]int{"reads": 0, "writes": 0}
	for class, want := range map[string]map[string]int{
		"C253": oneWrite, "C254": none, "C255": none, "C256": noWrite, "C257": failed, "C258": failed, "C259": none,
		"C260": oneWrite, "C261": noWrite, "C262": failed, "C263": none,
		"C264": oneWrite, "C265": noWrite, "C266": failed, "C267": none,
		"C268": oneWrite, "C269": noWrite, "C270": failed, "C271": none,
	} {
		got, ok := calls[class]
		if !ok {
			t.Errorf("PREMISE: %s's calls were not counted", class)
			continue
		}
		for m, n := range want {
			if got[m] != n {
				t.Errorf("%s: %d %s, want %d", class, got[m], m, n)
			}
		}
	}
	writes := g.rmsWrites()
	want := []struct {
		method string
		on     bool
	}{{"SetRMSConnected", true}, {"SetRMSConnected", false}, {"SetFeedCorrections", true}, {"SetFeedCorrections", false}}
	if len(writes) != len(want) {
		t.Fatalf("%d write(s) recorded, want the four accepted classes'", len(writes))
	}
	for i, w := range writes {
		if w.method != want[i].method || w.on != want[i].on || w.tenant != tenant {
			t.Errorf("write %d is %s(%v) for %s, want %s(%v) for the path's business", i, w.method, w.on, w.tenant, want[i].method, want[i].on)
		}
		if w.deadline <= 0 || w.deadline > 10*time.Second {
			t.Errorf("write %d's context has %v left, want the write's 10-second bound", i, w.deadline)
		}
	}
}

// ------------------------------------------------------------ the result --

// TestOperatorRMS_TheResultIsReadNotPosted: every write is a 303 to the overview with what was
// ASKED, and the overview's own read says what HAPPENED, word for word -- the fake answers as 00166
// does (rig_test.go):
//
//  1. a business never marked: the card says Not connected, offers "Mark as connected" alone and no
//     feed line;
//  2. open the feed before marking: the write is ACCEPTED (303, recorded) and the overview says
//     "Not opened — the business is not marked connected.";
//  3. mark: "Marked connected."; the card shows Connected and its instant, the feed closed, the
//     open-feed and clear forms; marking again keeps the instant;
//  4. open the feed: "Correction feed opened."; the close form alone and the help sentence;
//  5. clear while the feed is open: accepted, "Not cleared — the correction feed is open.", still
//     connected;
//  6. close the feed: "Correction feed closed."; reopen: "Correction feed opened." with a LATER
//     instant (the database moves it);
//  7. close, then clear: "Connection cleared."; Not connected again;
//  8. stale or forged words: done=rms-cleared while connected with the feed closed says "It is still
//     marked connected."; done=feed-opened while connected and closed "Not opened — nothing
//     changed."; done=feed-closed while open "It is still open."; done=rms-connected while not
//     connected "Not marked — nothing changed."; an unknown word says nothing;
//  9. the process log has one line per accepted write naming the business and the operator, and
//     carries neither the session cookie's value nor "session".
//
// MUTANT (expected, not run locally): rmsResultNotice answering rmsNoticeStillConnected for every
// refused clear -> step 5 says "It is still marked connected.", red.
func TestOperatorRMS_TheResultIsReadNotPosted(t *testing.T) {
	g := newRig(t)
	sess := g.signIn(g.active())
	tenant := g.seedOverview(db.TenantOverview{Name: "FAKE RMS Result Business Ltd", Plan: "founding"})
	overview := "/operator/tenants/" + tenant.String()
	follow := func(what, tail, wantDone string) string {
		t.Helper()
		r := rmsPost(tenant.String(), tail, sess)
		r.host = opHost
		w := g.do(r)
		wantLoc := overview + "?done=" + wantDone
		if loc := w.Result().Header.Get("Location"); w.Code != http.StatusSeeOther || loc != wantLoc {
			t.Fatalf("%s = %d to %q, want 303 to %q", what, w.Code, loc, wantLoc)
		}
		v := g.get(wantLoc, sess)
		if v.Code != http.StatusOK {
			t.Fatalf("the overview after %s = %d", what, v.Code)
		}
		return v.Body.String()
	}
	says := func(what, body string, want ...string) {
		t.Helper()
		if hs := rmsHeadingsOn(body); !slices.Equal(hs, want) {
			t.Errorf("after %s the overview says %v, want %v", what, hs, want)
		}
	}
	action := func(tail string) string { return `action="` + overview + `/rms` + tail + `"` }
	forms := func(what, body string, want ...string) {
		t.Helper()
		for _, tail := range []string{"", "/clear", "/feed", "/feed/close"} {
			if got := strings.Contains(body, action(tail)); got != slices.Contains(want, tail) {
				t.Errorf("%s: the form %s is there: %v, want %v", what, action(tail), got, !got)
			}
		}
	}
	const notConnected, connected = `<span class="tally tally--deactivated">Not connected</span>`, `<span class="tally tally--active">Connected</span>`
	const feedClosed, feedOpen = `<span class="tally tally--deactivated">Correction feed closed</span>`, `<span class="tally tally--active">Correction feed open</span>`
	const later = "The connection can be cleared once the correction feed is closed."
	stamp := func(at string) string { return `Since <span class="font-mono">` + at + `</span>` }
	o := func() db.TenantOverview { return g.overviewOf(tenant) }

	// 1.
	body := g.get(overview, sess).Body.String()
	says("a first view", body)
	forms("a first view", body, "")
	if !strings.Contains(body, notConnected) || strings.Contains(body, "Correction feed") {
		t.Error("a never-marked business: the card does not say Not connected without a feed line")
	}
	// 2.
	body = follow("opening the feed before marking", "/feed", "feed-opened")
	says("opening the feed before marking", body, headingRMSFeedNeedsConnected)
	if o().FeedCorrectionsFrom != nil || len(g.rmsWrites()) != 1 {
		t.Error("an open before the mark: the feed opened, or the ask was not recorded")
	}
	// 3.
	body = follow("marking", "", "rms-connected")
	says("marking", body, headingRMSConnected)
	marked := o().RMSConnectedAt
	if marked == nil || !strings.Contains(body, connected) || !strings.Contains(body, stamp(marked.UTC().Format("2006-01-02 15:04")+" UTC")) ||
		!strings.Contains(body, feedClosed) {
		t.Error("after marking: the card does not show Connected, its instant and the feed closed")
	}
	forms("after marking", body, "/feed", "/clear")
	follow("marking again", "", "rms-connected")
	if at := o().RMSConnectedAt; at == nil || !at.Equal(*marked) {
		t.Errorf("marking again moved the instant: %v, want %v", at, marked)
	}
	// 4.
	body = follow("opening the feed", "/feed", "feed-opened")
	says("opening the feed", body, headingRMSFeedOpened)
	opened := o().FeedCorrectionsFrom
	if opened == nil || !strings.Contains(body, feedOpen) || !strings.Contains(body, later) {
		t.Error("after opening the feed: the card does not show the feed open and the help sentence")
	}
	forms("after opening the feed", body, "/feed/close")
	// 5.
	body = follow("clearing while the feed is open", "/clear", "rms-cleared")
	says("clearing while the feed is open", body, headingRMSFeedStillOpen)
	if o().RMSConnectedAt == nil {
		t.Error("a clear while the feed is open cleared the mark")
	}
	// 6.
	body = follow("closing the feed", "/feed/close", "feed-closed")
	says("closing the feed", body, headingRMSFeedClosed)
	forms("after closing the feed", body, "/feed", "/clear")
	body = follow("reopening the feed", "/feed", "feed-opened")
	says("reopening the feed", body, headingRMSFeedOpened)
	if at := o().FeedCorrectionsFrom; at == nil || !at.After(*opened) {
		t.Errorf("reopening the feed: its instant is %v, want later than %v", at, opened)
	}
	// 7.
	follow("closing the feed again", "/feed/close", "feed-closed")
	// 8. (connected, feed closed)
	for q, want := range map[string][]string{
		"?done=rms-cleared": {headingRMSStillConnected}, "?done=feed-opened": {headingRMSFeedNotOpened},
		"?done=feed-closed": {headingRMSFeedClosed}, "?done=rms-gone": nil, "?done=": nil,
	} {
		says(q, g.get(overview+q, sess).Body.String(), want...)
	}
	body = follow("clearing", "/clear", "rms-cleared")
	says("clearing", body, headingRMSCleared)
	forms("after clearing", body, "")
	if o().RMSConnectedAt != nil || !strings.Contains(body, notConnected) {
		t.Error("after clearing: the business is still marked, or the card does not say Not connected")
	}
	// 8. (not connected)
	says("a forged mark", g.get(overview+"?done=rms-connected", sess).Body.String(), headingRMSNotConnected)
	follow("marking for the open check", "", "rms-connected")
	follow("opening for the open check", "/feed", "feed-opened")
	says("a forged close", g.get(overview+"?done=feed-closed", sess).Body.String(), headingRMSFeedNotClosed)
	// 9.
	logs := g.logs.String()
	for msg, n := range map[string]int{
		"operator asked to mark a business connected to its RMS": 3, "operator asked to clear a business's RMS connection": 2,
		"operator asked to open a business's correction feed": 4, "operator asked to close a business's correction feed": 2,
	} {
		// The rig writes each record to the text AND the JSON handler (fanout); the text form's
		// level and message count one line per record (holdings_test.go's precedent).
		if got := strings.Count(logs, "level=INFO msg=\""+msg+"\""); got != n {
			t.Errorf("the log has %d %q line(s), want %d", got, msg, n)
		}
	}
	if !strings.Contains(logs, tenant.String()) || strings.Contains(logs, sess.Value) {
		t.Error("the log does not name the business, or carries the session cookie's value")
	}
}

// ------------------------------------------------------------ the gates --

// TestOperatorRMS_NoSessionAndCrossSiteNeverReachTheStore: without an operator session the four
// writes are the sign-in's 303 (a dead cookie too) and the store is not called; a cross-site POST
// WITH a live session is 403 before any store call. Nothing is written.
func TestOperatorRMS_NoSessionAndCrossSiteNeverReachTheStore(t *testing.T) {
	g := newRig(t)
	tenant := g.seedOverview(db.TenantOverview{Name: "FAKE RMS Gate Business Ltd", Plan: "founding"})
	dead := &http.Cookie{Name: operatorauth.SessionCookieName, Value: strings.Repeat("D", 43)}
	tails := []string{"", "/clear", "/feed", "/feed/close"}
	for _, tail := range tails {
		for name, r := range map[string]req{"no cookie": rmsPost(tenant.String(), tail), "dead cookie": rmsPost(tenant.String(), tail, dead)} {
			r.host = opHost
			w := g.do(r)
			if w.Code != http.StatusSeeOther || w.Result().Header.Get("Location") != "/operator/login" {
				t.Errorf("%q, %s: %d to %q, want 303 to the sign-in", tail, name, w.Code, w.Result().Header.Get("Location"))
			}
			if n := g.store.count("SetRMSConnected") + g.store.count("SetFeedCorrections") + g.store.count("TenantDetail"); n != 0 {
				t.Errorf("%q, %s: %d call(s) of the overview's store methods, want none", tail, name, n)
			}
		}
	}
	sess := g.signIn(g.active())
	for _, tail := range tails {
		for _, site := range []string{"cross-site", "same-site"} {
			r := rmsPost(tenant.String(), tail, sess)
			r.host, r.origin, r.header = opHost, "https://evil.example", map[string]string{"Sec-Fetch-Site": site}
			total := g.store.total()
			if w := g.do(r); w.Code != http.StatusForbidden {
				t.Errorf("%q, %s: %d, want 403", tail, site, w.Code)
			}
			if n := g.store.total() - total; n != 0 {
				t.Errorf("%q, %s: %d store call(s), want none", tail, site, n)
			}
		}
	}
	if n := len(g.rmsWrites()); n != 0 {
		t.Errorf("%d write(s), want none", n)
	}
}
