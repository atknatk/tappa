package operator_test

// op8_test.go -- M10 OP-8's acceptance on the shipped router, with no database: the
// two-way host gate, the same-origin gate ahead of the store, the session gate's
// redirects, the cookie separation, the enrollment link's shape, the screens' chrome,
// links and contrast. The database's own decisions (replay, lock, session predicate,
// enrollment token) are op8_db_test.go's; the comparison count of each sign-in arm is
// internal/operatorauth's surface_external_test.go (that package's test build is the
// one that can count its comparer: export_test.go).

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/a-h/templ"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/brand"
	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/handler/operator"
	"github.com/atknatk/tappa/internal/httpx"
	"github.com/atknatk/tappa/internal/operatorauth"
	"github.com/atknatk/tappa/internal/qrcode"
	"github.com/atknatk/tappa/internal/session"
	"github.com/atknatk/tappa/web/templates/layout"
	"github.com/atknatk/tappa/web/templates/operatorpages"
	"github.com/atknatk/tappa/web/templates/pages"
)

// operatorRoutes are the routes OP-8 mounts, with the method each answers -- and OP-10's
// legal screen, OP-11's tenant screens, OP-13's plaque screen, OP-14's audit log, OP-12's
// billing screen, OP-16's VAT screen, M11 API-1a's holdings and OP-15 C's two suspension writes. A
// path with {id} (or {tenant}) is a chi pattern; mountedPath reads a concrete path of it.
var operatorRoutes = []struct{ method, path string }{
	{http.MethodGet, "/operator"},
	{http.MethodGet, "/operator/"},
	{http.MethodGet, "/operator/login"},
	{http.MethodPost, "/operator/login"},
	{http.MethodGet, "/operator/login/totp"},
	{http.MethodPost, "/operator/login/totp"},
	{http.MethodGet, "/operator/enroll"},
	{http.MethodPost, "/operator/enroll"},
	{http.MethodPost, "/operator/logout"},
	{http.MethodGet, "/operator/legal"},
	{http.MethodPost, "/operator/legal"},
	{http.MethodGet, "/operator/tenants"},
	{http.MethodPost, "/operator/tenants"},
	{http.MethodGet, "/operator/tenants/{id}"},
	{http.MethodPost, "/operator/tenants/{id}/integration"},
	{http.MethodPost, "/operator/tenants/{id}/integration/close"},
	// M17-42: the RMS marks' four writes (tenantrms.go).
	{http.MethodPost, "/operator/tenants/{id}/rms"},
	{http.MethodPost, "/operator/tenants/{id}/rms/clear"},
	{http.MethodPost, "/operator/tenants/{id}/rms/feed"},
	{http.MethodPost, "/operator/tenants/{id}/rms/feed/close"},
	{http.MethodGet, "/operator/tenants/{id}/plaques"},
	{http.MethodGet, "/operator/tenants/{id}/billing"},
	{http.MethodPost, "/operator/tenants/{id}/billing"},
	{http.MethodGet, "/operator/tenants/{id}/vat"},
	{http.MethodPost, "/operator/tenants/{id}/vat"},
	{http.MethodPost, "/operator/tenants/{id}/suspend"},
	{http.MethodPost, "/operator/tenants/{id}/reinstate"},
	{http.MethodGet, "/operator/audit"},
	{http.MethodPost, "/operator/audit"},
	{http.MethodGet, "/operator/holdings"},
	{http.MethodPost, "/operator/holdings"},
	{http.MethodPost, "/operator/holdings/{id}/members"},
	{http.MethodPost, "/operator/holdings/{id}/members/{tenant}/remove"},
	// Issue #37: the app registry (apps.go).
	{http.MethodGet, "/operator/apps"},
	{http.MethodPost, "/operator/apps"},
	{http.MethodPost, "/operator/apps/{id}/rotate"},
	{http.MethodPost, "/operator/apps/{id}/redirects"},
	{http.MethodPost, "/operator/apps/{id}/disable"},
	// M16-55: the business deletion requests (deletions.go).
	{http.MethodGet, "/operator/deletions"},
	{http.MethodPost, "/operator/deletions/{id}/approve"},
	{http.MethodPost, "/operator/deletions/{id}/cancel"},
	{http.MethodPost, "/operator/deletions/{id}/renotify"},
}

// tenantOverviewPath, tenantPlaquesPath, tenantBillingPath, tenantVATPath and tenantSuspensionPath
// are concrete paths of the {id} routes: a tenant's overview, its plaques, (OP-12) its billing
// months, (OP-16) its VAT number and (OP-15 C) its suspension's two writes, the 36-character
// hyphenated id in lower case (the form tenantsView and the overview write).
var (
	tenantOverviewPath = regexp.MustCompile(`^/operator/tenants/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	tenantPlaquesPath  = regexp.MustCompile(`^/operator/tenants/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/plaques$`)
	tenantBillingPath  = regexp.MustCompile(`^/operator/tenants/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/billing$`)
	tenantVATPath      = regexp.MustCompile(`^/operator/tenants/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/vat$`)
	// tenantAPIPath and tenantAPIClosePath (M11 API-13a): the overview's two integration API forms.
	tenantAPIPath      = regexp.MustCompile(`^/operator/tenants/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/integration$`)
	tenantAPIClosePath = regexp.MustCompile(`^/operator/tenants/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/integration/close$`)
	// holdingMembersPath and holdingRemovePath are concrete paths of the two holding routes with
	// ids (M11 API-1a): a holding's add form and a live membership's Remove button.
	holdingMembersPath = regexp.MustCompile(`^/operator/holdings/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/members$`)
	holdingRemovePath  = regexp.MustCompile(`^/operator/holdings/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/members/` +
		`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/remove$`)
	// tenantRMSWritePath (M17-42): the overview's four RMS forms.
	tenantRMSWritePath = regexp.MustCompile(
		`^/operator/tenants/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/rms(/clear|/feed|/feed/close)?$`)
	// tenantSuspensionPath (OP-15 C): the overview's two suspension forms.
	tenantSuspensionPath = regexp.MustCompile(
		`^/operator/tenants/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/(suspend|reinstate)$`)
)

// mountedPath reports whether a page's link or action (its query aside) is a route of
// operatorRoutes: the path itself, or a tenant overview's, a tenant's plaques', a tenant's
// billing, a tenant's VAT or a tenant's suspension path for the {id} routes, or a holding's
// members' or a membership's removal path for the two holding routes with ids.
func mountedPath(v string) bool {
	p, _, _ := strings.Cut(v, "?")
	for _, r := range operatorRoutes {
		if r.path == p {
			return true
		}
	}
	return tenantOverviewPath.MatchString(p) || tenantPlaquesPath.MatchString(p) || tenantBillingPath.MatchString(p) ||
		tenantVATPath.MatchString(p) || holdingMembersPath.MatchString(p) || holdingRemovePath.MatchString(p) ||
		tenantAPIPath.MatchString(p) || tenantAPIClosePath.MatchString(p) || tenantSuspensionPath.MatchString(p) ||
		tenantRMSWritePath.MatchString(p) || appWritePath.MatchString(p) || deletionWritePath.MatchString(p)
}

// deletionWritePath is a concrete path of the deletion requests' three writes (M16-55).
var deletionWritePath = regexp.MustCompile(`^/operator/deletions/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/(approve|cancel|renotify)$`)

// appWritePath is a concrete path of the app registry's three per-app writes (issue #37).
var appWritePath = regexp.MustCompile(`^/operator/apps/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/(rotate|redirects|disable)$`)

// ingressHosts reads the hosts deploy/k8s/40-ingress.yaml and 43-redirect-ingress.yaml route to
// this Service -- the customer host and, since T71, the two redirect hosts; a host added to either
// is in this list without editing the test.
func ingressHosts(t *testing.T) []string {
	t.Helper()
	var hosts []string
	for _, f := range []string{"40-ingress.yaml", "43-redirect-ingress.yaml"} {
		b, err := os.ReadFile(filepath.Join("..", "..", "..", "deploy", "k8s", f))
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range regexp.MustCompile(`(?m)^\s*-\s*host:\s*(\S+)\s*$`).FindAllStringSubmatch(string(b), -1) {
			hosts = append(hosts, m[1])
		}
	}
	if len(hosts) < 3 {
		t.Fatalf("PREMISE: read %d host(s) from the ingress (%v); it routes three today", len(hosts), hosts)
	}
	return hosts
}

// TestSurface_ThePrefixIsTheRoutersPrefix: the operator's Prefix and the customer half
// of the host gate's OperatorPrefix are one definition, and the routes the configured
// surface registers (walked with chi.Walk) are under it.
func TestSurface_ThePrefixIsTheRoutersPrefix(t *testing.T) {
	if operator.Prefix != httpx.OperatorPrefix {
		t.Fatalf("operator.Prefix %q != httpx.OperatorPrefix %q", operator.Prefix, httpx.OperatorPrefix)
	}
	g := newRig(t)
	r := chi.NewRouter()
	g.surface.Mount(r)
	n := 0
	err := chi.Walk(r, func(_ string, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		n++
		if route != operator.Prefix && !strings.HasPrefix(route, operator.Prefix+"/") {
			return fmt.Errorf("the surface registered %q, outside %s", route, operator.Prefix)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if n < len(operatorRoutes)-1 {
		t.Fatalf("walked %d route(s); the surface mounts more", n)
	}
}

// TestHostGate_OperatorRoutesAnswerTheRoutersOwn404OnEveryOtherHost is the OPERATOR
// half of the two-way host gate (ADR 0020 §4): on the hosts the ingress routes here
// (read from the manifest), on the development host, on no host, on 127.0.0.1 and on
// three look-alikes, each of the operator paths below (a tenant's plaques among them since
// OP-13, the audit log since OP-14, a tenant's billing since OP-12's B phase, a tenant's VAT
// number since OP-16's, the holdings and their two membership routes since M11 API-1a, a tenant's
// two suspension writes since OP-15's C phase) under each of
// the seven methods below answers the SAME bytes as a path no
// feature registered -- status, body,
// the three headers net/http's NotFound sets, no CSP, no Location, no cookie -- and
// reaches no store method. (A method chi does not know is the root router's 405, before
// this gate: TestEscapes_CookieNamesDuplicatesExpiryAndOddMethods.) CONTROL: on the
// operator host the same routes answer the operator surface.
func TestHostGate_OperatorRoutesAnswerTheRoutersOwn404OnEveryOtherHost(t *testing.T) {
	g := newRig(t)
	hosts := append(ingressHosts(t), "localhost:8080", "", "127.0.0.1", "ops.taptime.mt.evil", "evil.ops.taptime.mt",
		"ops-taptime.mt")
	methods := []string{http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodDelete,
		http.MethodOptions, http.MethodPatch}
	paths := []string{"/operator", "/operator/", "/operator/login", "/operator/login/totp", "/operator/enroll?id=x",
		"/operator/logout", "/operator/tenants", "/operator/tenants/x", "/operator/tenants/" + uuidString(t),
		"/operator/tenants/" + uuidString(t) + "/plaques", "/operator/tenants/" + uuidString(t) + "/billing",
		"/operator/tenants/" + uuidString(t) + "/vat", "/operator/tenants/" + uuidString(t) + "/suspend",
		"/operator/tenants/" + uuidString(t) + "/reinstate", "/operator/tenants/" + uuidString(t) + "/rms",
		"/operator/tenants/" + uuidString(t) + "/rms/feed/close", "/operator/legal",
		"/operator/audit", "/operator/holdings", "/operator/holdings?page=2",
		"/operator/holdings/" + uuidString(t) + "/members",
		"/operator/holdings/" + uuidString(t) + "/members/" + uuidString(t) + "/remove", "/operator/no-such"}
	for _, host := range hosts {
		want := g.do(req{method: http.MethodGet, host: host, path: "/no-such-route"})
		if want.Code != http.StatusNotFound {
			t.Fatalf("PREMISE: an unregistered path on %q = %d", host, want.Code)
		}
		for _, m := range methods {
			for _, p := range paths {
				w := g.do(req{method: m, host: host, path: p, origin: opOrigin, form: url.Values{"email": {"a@b"}},
					cookies: []*http.Cookie{{Name: operatorauth.SessionCookieName, Value: strings.Repeat("A", 43)}}})
				if w.Code != http.StatusNotFound || w.Body.String() != want.Body.String() ||
					w.Result().Header.Get("Content-Type") != want.Result().Header.Get("Content-Type") ||
					w.Result().Header.Get("X-Content-Type-Options") != want.Result().Header.Get("X-Content-Type-Options") ||
					w.Result().Header.Get("Content-Security-Policy") != "" || w.Result().Header.Get("Location") != "" ||
					len(w.Result().Cookies()) != 0 {
					t.Errorf("%s %s on host %q = %d %q %v, want the router's own 404", m, p, host, w.Code, w.Body.String(), w.Result().Header)
				}
			}
		}
	}
	if n := g.store.total(); n != 0 {
		t.Fatalf("off-host requests reached the store %d time(s): %v", n, g.store.calls)
	}
	// CONTROL: the operator host serves the surface.
	if w := g.get("/operator/login"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "TAPTIME") {
		t.Fatalf("CONTROL: GET /operator/login on the operator host = %d", w.Code)
	}
}

// TestHostGate_TheOperatorHostServesNoCustomerRoute is the CUSTOMER half, with the
// real surface mounted beside a customer stand-in: on the operator host each customer
// route in the table (four) is the router's 404, the root goes to the console, and the
// operator's own pages and their static assets load (httpx's
// TestOperatorHostOnly_EveryEscapeAttemptLandsOnOneSide drives the gate's other rows).
// CONTROL: the customer host serves the customer.
func TestHostGate_TheOperatorHostServesNoCustomerRoute(t *testing.T) {
	g := newRig(t)
	for _, c := range []struct {
		method, path string
		want         int
	}{
		{http.MethodGet, "/admin", 404}, {http.MethodGet, "/t", 404}, {http.MethodPost, "/api/checkin", 404},
		{http.MethodGet, httpx.HealthPath, 404}, {http.MethodGet, "/", 303},
		{http.MethodGet, "/operator/login", 200}, {http.MethodGet, "/static/css/app.css", 200},
		{http.MethodGet, "/static/js/operator/enroll.js", 200},
		{http.MethodGet, "/static/fonts/space-grotesk-v22-latin-wght.woff2", 200},
	} {
		w := g.do(req{method: c.method, host: opHost, path: c.path, origin: opOrigin})
		if w.Code != c.want {
			t.Errorf("%s %s on the operator host = %d, want %d", c.method, c.path, w.Code, c.want)
		}
		if c.want == 404 && strings.Contains(w.Body.String(), "customer") {
			t.Errorf("%s %s on the operator host served the customer stand-in", c.method, c.path)
		}
	}
	for _, p := range []string{"/admin", "/t", "/"} {
		if w := g.do(req{method: http.MethodGet, host: custHost, path: p}); w.Code != 200 || w.Body.String() != "customer" {
			t.Errorf("CONTROL: GET %s on the customer host = %d %q", p, w.Code, w.Body.String())
		}
	}
}

// crossOrigins are POSTs that did not come from the operator origin, each with the
// header a browser (or a forger) would send.
var crossOrigins = []struct {
	name   string
	origin string
	site   string // Sec-Fetch-Site, "" = absent
}{
	{"the customer host", "https://taptime.mt", "same-site"},
	{"a sibling host", "https://www.taptime.mt", "same-site"},
	{"another site", "https://evil.example", "cross-site"},
	{"the operator host over http", "http://ops.taptime.mt", "same-site"},
	{"the operator host on another port", "https://ops.taptime.mt:8443", "same-site"},
	{"an opaque origin", "null", ""},
	{"an opaque origin, same-site metadata", "null", "same-site"},
	{"no Origin, same-site metadata", "", "same-site"},
	{"no Origin, cross-site metadata", "", "cross-site"},
	{"no Origin and no metadata", "", ""},
	{"no Origin, metadata 'none'", "", "none"},
}

// TestSameOriginGate_ACrossOriginPostReachesNoStore is the OP-8 acceptance "cross-origin
// POST'ta çözümleyici çağrısı 0": each of the four POST routes the surface mounts,
// under each of the cross-origin shapes in crossOrigins, answers 403 with ZERO calls to
// the store (the definers and the account lookup), no cookie and no Location. CONTROL:
// the same request from the operator origin -- or with no Origin and same-origin fetch
// metadata -- reaches the store.
//
// (The bcrypt half -- zero comparisons, zero digests -- is counted in
// internal/operatorauth's TestSurface_ACrossOriginPostPaysNothing, the one place that can
// count the comparer.)
func TestSameOriginGate_ACrossOriginPostReachesNoStore(t *testing.T) {
	g := newRig(t)
	f := g.active()
	sess := g.signIn(f)
	ch := cookie(g.post("/operator/login", url.Values{"email": {f.email}, "password": {f.password}}), operatorauth.ChallengeCookieName)
	posts := []struct {
		path    string
		form    url.Values
		cookies []*http.Cookie
	}{
		{"/operator/login", url.Values{"email": {f.email}, "password": {f.password}}, nil},
		{"/operator/login/totp", url.Values{"code": {totpAt(f.key, g.now)}}, []*http.Cookie{ch}},
		{"/operator/enroll", url.Values{"id": {f.id.String()}, "token": {strings.Repeat("A", 43)}, "password": {"x"}, "password_again": {"x"}}, nil},
		{"/operator/logout", url.Values{}, []*http.Cookie{sess}},
	}
	before := g.store.total()
	for _, p := range posts {
		for _, o := range crossOrigins {
			hdr := map[string]string{}
			if o.site != "" {
				hdr["Sec-Fetch-Site"] = o.site
			}
			w := g.do(req{method: http.MethodPost, host: opHost, path: p.path, form: p.form, origin: o.origin, header: hdr, cookies: p.cookies})
			if w.Code != http.StatusForbidden || len(w.Result().Cookies()) != 0 || w.Result().Header.Get("Location") != "" {
				t.Errorf("POST %s from %s = %d, cookies %d, Location %q; want 403 and nothing set", p.path, o.name, w.Code,
					len(w.Result().Cookies()), w.Result().Header.Get("Location"))
			}
		}
	}
	if n := g.store.total() - before; n != 0 {
		t.Fatalf("cross-origin POSTs reached the store %d time(s): %v", n, g.store.calls)
	}
	// CONTROL: from the operator origin, with no Origin but same-origin metadata, and --
	// the shape a browser actually sends here, the pages' referrer policy being
	// no-referrer -- `Origin: null` with same-origin metadata, the same POSTs reach the
	// store.
	for _, p := range posts[:2] {
		for _, hdr := range []req{{origin: opOrigin}, {header: map[string]string{"Sec-Fetch-Site": "same-origin"}},
			{origin: "null", header: map[string]string{"Sec-Fetch-Site": "same-origin"}}} {
			n := g.store.total()
			g.do(req{method: http.MethodPost, host: opHost, path: p.path, form: p.form, origin: hdr.origin, header: hdr.header, cookies: p.cookies})
			if g.store.total() == n {
				t.Fatalf("CONTROL: POST %s from the operator origin reached no store method; the counter is blind", p.path)
			}
		}
	}
	// The trailing-dot spelling of the operator host is the operator host for the host
	// gate but a DIFFERENT origin for a browser: its exact Origin is refused, and a POST
	// carrying `Origin: null` + same-origin metadata is admitted (a page under that
	// spelling is served by the operator surface). (Case is not a separate origin: a
	// browser serialises the host in lower case, and an Origin in capitals matches
	// case-insensitively.)
	for _, host := range []string{"ops.taptime.mt."} {
		form := url.Values{"email": {f.email}, "password": {"wrong"}}
		if w := g.do(req{method: http.MethodPost, host: host, path: "/operator/login", form: form, origin: "https://" + host}); w.Code != http.StatusForbidden {
			t.Errorf("POST on %s with its own Origin = %d, want 403 (not the operator origin)", host, w.Code)
		}
		w := g.do(req{method: http.MethodPost, host: host, path: "/operator/login", form: form, origin: "null",
			header: map[string]string{"Sec-Fetch-Site": "same-origin"}})
		if w.Code != http.StatusUnauthorized {
			t.Errorf("POST on %s with Origin null + same-origin metadata = %d, want 401 (admitted, refused sign-in)", host, w.Code)
		}
	}
}

// TestSessionGate_NoLiveSessionIsASignInRedirect: the console with no cookie, an empty
// one, a value of the wrong shape, a well-formed value no session has, a session the
// store refuses, and a store that fails -- each of the six is 303 to the sign-in. No cookie
// and an empty one cost NO store call (requireOperator); a refused session clears the
// cookie; a failing store keeps it (the session may be alive) and logs an ERROR.
// CONTROL: a live session renders the console.
func TestSessionGate_NoLiveSessionIsASignInRedirect(t *testing.T) {
	g := newRig(t)
	f := g.active()
	live := g.signIn(f)
	if w := g.get("/operator", live); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "You are signed in") {
		t.Fatalf("CONTROL: the console with a live session = %d", w.Code)
	}
	for _, c := range []struct {
		name      string
		cookies   []*http.Cookie
		storeHits int
		cleared   bool
	}{
		{"no cookie", nil, 0, false},
		{"an empty cookie", []*http.Cookie{{Name: operatorauth.SessionCookieName, Value: ""}}, 0, false},
		{"a value of the wrong shape", []*http.Cookie{{Name: operatorauth.SessionCookieName, Value: "junk"}}, 0, true},
		{"a well-formed value nobody issued", []*http.Cookie{{Name: operatorauth.SessionCookieName, Value: strings.Repeat("Q", 43)}}, 1, true},
	} {
		n := g.store.count("TouchOperatorSession")
		w := g.get("/operator", c.cookies...)
		if w.Code != http.StatusSeeOther || w.Result().Header.Get("Location") != "/operator/login" {
			t.Errorf("%s: %d %q, want 303 to the sign-in", c.name, w.Code, w.Result().Header.Get("Location"))
		}
		if got := g.store.count("TouchOperatorSession") - n; got != c.storeHits {
			t.Errorf("%s: %d session check(s), want %d", c.name, got, c.storeHits)
		}
		if cl := cookie(w, operatorauth.SessionCookieName); (cl != nil && cl.MaxAge < 0) != c.cleared {
			t.Errorf("%s: cookie cleared = %v, want %v", c.name, cl != nil, c.cleared)
		}
	}
	// A failing store: same redirect, cookie kept, an ERROR line.
	g.store.mu.Lock()
	g.store.fail["TouchOperatorSession"] = errFakeDB
	g.store.mu.Unlock()
	g.logs.Reset()
	w := g.get("/operator", live)
	if w.Code != http.StatusSeeOther || cookie(w, operatorauth.SessionCookieName) != nil || !strings.Contains(g.logs.String(), "could not check the operator session") {
		t.Errorf("a failing session check = %d, cookie %v, log %q", w.Code, cookie(w, operatorauth.SessionCookieName), g.logs.String())
	}
}

// TestSessionGate_ASameSiteReadDoesNotTouchTheSession: a GET of the console that a
// browser labels same-site or cross-site (an <img> on taptime.mt, a link from another
// site) is the sign-in redirect with NO session check -- so, in a browser that sends
// fetch metadata, a page on a sibling host that embeds the URL does not make the session
// predicate run (a browser that sends none is the card's counted limit L5). CONTROL:
// same-origin and no-metadata reads run the check.
func TestSessionGate_ASameSiteReadDoesNotTouchTheSession(t *testing.T) {
	g := newRig(t)
	live := g.signIn(g.active())
	for _, site := range []string{"same-site", "cross-site", "Same-Site"} {
		n := g.store.count("TouchOperatorSession")
		w := g.do(req{method: http.MethodGet, host: opHost, path: "/operator", cookies: []*http.Cookie{live},
			header: map[string]string{"Sec-Fetch-Site": site}})
		if w.Code != http.StatusSeeOther || g.store.count("TouchOperatorSession") != n {
			t.Errorf("a %s read = %d with %d session check(s); want 303 and none", site, w.Code, g.store.count("TouchOperatorSession")-n)
		}
	}
	for _, hdr := range []map[string]string{{"Sec-Fetch-Site": "same-origin"}, {"Sec-Fetch-Site": "none"}, nil} {
		n := g.store.count("TouchOperatorSession")
		w := g.do(req{method: http.MethodGet, host: opHost, path: "/operator", cookies: []*http.Cookie{live}, header: hdr})
		if w.Code != http.StatusOK || g.store.count("TouchOperatorSession") != n+1 {
			t.Errorf("CONTROL: a read with %v = %d, %d check(s)", hdr, w.Code, g.store.count("TouchOperatorSession")-n)
		}
	}
}

// TestCrossCookie_CustomerValuesUnderTheOperatorNamesAreRefused is the first direction
// of the OP-8 acceptance "çapraz çerez": a value of the customer cookies' shape -- the
// panel's and the employee's tokens are both 43 characters of base64url over 32 random
// bytes, the operator token's shape exactly, so the shape gate passes and the decision is
// the session predicate's -- under the operator session cookie's name is the sign-in
// redirect; under the challenge cookie's name it is the password step again. The same
// values under their own customer names leave the console's answer the sign-in redirect
// (the operator cookie is absent). (Against the real
// database's op_touch_session, and the reverse direction against the real customer
// resolvers: op8_db_test.go, TestE2E_CrossCookie_NeitherSideAcceptsTheOthersValue.)
func TestCrossCookie_CustomerValuesUnderTheOperatorNamesAreRefused(t *testing.T) {
	g := newRig(t)
	f := g.active()
	value := func() string { return base64.RawURLEncoding.EncodeToString(randBytes(t, 32)) }
	for _, name := range []string{adminauth.CookieName, session.CookieName} {
		v := value()
		w := g.get("/operator", &http.Cookie{Name: operatorauth.SessionCookieName, Value: v})
		if w.Code != http.StatusSeeOther || w.Result().Header.Get("Location") != "/operator/login" {
			t.Errorf("a %s-shaped value as the operator session = %d %q", name, w.Code, w.Result().Header.Get("Location"))
		}
		w = g.post("/operator/login/totp", url.Values{"code": {totpAt(f.key, g.now)}}, &http.Cookie{Name: operatorauth.ChallengeCookieName, Value: v})
		if w.Code != http.StatusUnauthorized || cookie(w, operatorauth.SessionCookieName) != nil || !strings.Contains(w.Body.String(), "That sign-in step expired") {
			t.Errorf("a %s-shaped value as the challenge = %d, session cookie %v", name, w.Code, cookie(w, operatorauth.SessionCookieName) != nil)
		}
		// Under its own customer name: the console answers the sign-in redirect.
		w = g.get("/operator", &http.Cookie{Name: name, Value: v})
		if w.Code != http.StatusSeeOther {
			t.Errorf("the %s cookie on the operator surface = %d", name, w.Code)
		}
	}
	if g.store.liveSessions() != 0 {
		t.Fatalf("a customer-shaped value opened %d operator session(s)", g.store.liveSessions())
	}
}

// TestEnroll_TheTokenNeverTravelsInTheURL pins the enrollment link's shape (ADR 0020 §6):
// the page is served for an account id in the query, a token put in the query is NOT
// read (the page does not carry it, the form's action has no query), the Location of
// the three redirected requests this test sends (listed at the loop below) carries
// neither the query's token nor a query, and the page's script is the one file the
// policy names. The 48-class header test holds Location against the hostile Referer and
// the other request headers its header lists by name.
func TestEnroll_TheTokenNeverTravelsInTheURL(t *testing.T) {
	g := newRig(t)
	f := g.active()
	tok := base64.RawURLEncoding.EncodeToString(randBytes(t, 32))
	w := g.get("/operator/enroll?id=" + f.id.String() + "&token=" + tok)
	if w.Code != http.StatusOK {
		t.Fatalf("GET the enrollment page = %d", w.Code)
	}
	page := w.Body.String()
	if strings.Contains(page, tok) {
		t.Error("a token sent in the query string was put into the page")
	}
	if !strings.Contains(page, `action="/operator/enroll"`) || strings.Contains(page, `action="/operator/enroll?`) {
		t.Error("the enrollment form's action is not the bare path")
	}
	if !strings.Contains(page, `<script src="/static/js/operator/enroll.js" defer></script>`) {
		t.Error("the enrollment page does not load its script")
	}
	if !strings.Contains(page, `value="`+f.id.String()+`"`) {
		t.Error("the account id is not in the form")
	}
	// The secret is shown twice: grouped base32 and inside the otpauth URI.
	if !regexp.MustCompile(`otpauth://totp/Taptime%20operator:ops\.taptime\.mt\?secret=[A-Z2-7]{32}&amp;issuer=Taptime%20operator`).MatchString(page) {
		t.Error("the otpauth URI is not on the page in its documented shape")
	}
	// On these three redirected requests Location carries no request value.
	for _, path := range []string{"/operator/login?next=" + tok, "/operator/login/totp?x=" + tok, "/operator?y=" + tok} {
		if loc := g.get(path).Result().Header.Get("Location"); strings.Contains(loc, tok) || strings.Contains(loc, "?") {
			t.Errorf("GET %s answered Location %q", path, loc)
		}
	}
}

// TestEnrollScript_TouchesTheFragmentAndNothingElse is a TEXT check of the shipped
// script's code (comments stripped): it names the fragment, the token's shape, the field,
// replaceState and the hidden attribute, and it names no request, storage, cookie, eval,
// HTML sink or navigation. It does not run the script -- what the code DOES is the
// reviewed body's (TestEnrollScript_IsTheReviewedBody), measured by hand in a browser.
func TestEnrollScript_TouchesTheFragmentAndNothingElse(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "web", "static", "js", "operator", "enroll.js"))
	if err != nil {
		t.Fatal(err)
	}
	src := regexp.MustCompile(`(?m)^\s*//.*$`).ReplaceAllString(string(b), "")
	for _, must := range []string{"location.hash", "replaceState", "{43}", "getElementById('enroll-token')", "'hidden'"} {
		if !strings.Contains(src, must) {
			t.Errorf("the script's code does not contain %q", must)
		}
	}
	for _, never := range []string{"fetch", "XMLHttpRequest", "sendBeacon", "localStorage", "sessionStorage", "indexedDB",
		"document.cookie", "eval", "Function(", "innerHTML", "location.href =", "location.assign", "postMessage", "password", "code"} {
		if strings.Contains(src, never) {
			t.Errorf("the script's code contains %q", never)
		}
	}
}

// TestLogout_IsNotRefusedByTheBudgetAThirdPartyCanSpend: with the flood budget of an
// address spent (by another client behind it), the operator's sign-out from that address still
// revokes the session; and sign-out without a cookie costs no store call.
func TestLogout_IsNotRefusedByTheBudgetAThirdPartyCanSpend(t *testing.T) {
	g := newRig(t)
	sess := g.signIn(g.active())
	const shared = "203.0.113.9:1"
	for i := 0; i < 301; i++ {
		g.do(req{method: http.MethodGet, host: opHost, path: "/operator/login", remote: shared})
	}
	if w := g.do(req{method: http.MethodGet, host: opHost, path: "/operator/login", remote: shared}); w.Code != http.StatusTooManyRequests {
		t.Fatalf("PREMISE: the flood budget of %s is not spent (%d)", shared, w.Code)
	}
	n := g.store.count("CloseOperatorSession")
	w := g.do(req{method: http.MethodPost, host: opHost, path: "/operator/logout", origin: opOrigin, remote: shared, cookies: []*http.Cookie{sess}})
	if w.Code != http.StatusSeeOther || g.store.count("CloseOperatorSession") != n+1 || g.store.liveSessions() != 0 {
		t.Fatalf("sign-out with the address's flood budget spent = %d, closes %d, live %d", w.Code, g.store.count("CloseOperatorSession")-n, g.store.liveSessions())
	}
	if c := cookie(w, operatorauth.SessionCookieName); c == nil || c.MaxAge >= 0 {
		t.Error("sign-out did not clear the session cookie")
	}
	before := g.store.total()
	if w := g.post("/operator/logout", nil); w.Code != http.StatusSeeOther || g.store.total() != before {
		t.Errorf("a sign-out with no cookie = %d with %d store call(s)", w.Code, g.store.total()-before)
	}
	// A failing close keeps the cookie and says so.
	sess = g.signIn(g.active())
	g.store.mu.Lock()
	g.store.fail["CloseOperatorSession"] = errFakeDB
	g.store.mu.Unlock()
	w = g.post("/operator/logout", nil, sess)
	if w.Code != http.StatusServiceUnavailable || cookie(w, operatorauth.SessionCookieName) != nil || !strings.Contains(w.Body.String(), "still open") {
		t.Errorf("a failing sign-out = %d, cookie %v", w.Code, cookie(w, operatorauth.SessionCookieName))
	}
}

// screens renders the fourteen exported screen constructors of operatorpages
// (operatorScreens, pinned against the package's API) in the 50 variants below (and the
// tenant chrome with a name). The first load of the enrollment screen carries a QR code
// of its view's URI (ADR 0020 §3, QR note).
func screens(t *testing.T) map[string]string {
	t.Helper()
	name, err := operatorpages.NewTenantName("10000000-0000-4000-8000-000000000001", "Kebab Factory Ltd")
	if err != nil {
		t.Fatal(err)
	}
	enrollQR, err := qrcode.Encode([]byte("otpauth://totp/x"), qrcode.M)
	if err != nil {
		t.Fatal(err)
	}
	unnamed, err := operatorpages.UnnamedTenant("10000000-0000-4000-8000-000000000001")
	if err != nil {
		t.Fatal(err)
	}
	row := operatorpages.TenantRow{ID: "10000000-0000-4000-8000-000000000001",
		Path: "/operator/tenants/10000000-0000-4000-8000-000000000001", Name: "Kebab Factory Ltd.",
		CreatedAt: "2026-07-05 09:30 UTC", Plan: "founding"}
	suspendedRow := row
	suspendedRow.Suspended = true
	// Beside it a tenant that is not suspended (M13-07): the list with one chip, so the two rows'
	// columns can be compared at every width.
	activeRow := operatorpages.TenantRow{ID: "10000000-0000-4000-8000-000000000003",
		Path: "/operator/tenants/10000000-0000-4000-8000-000000000003", Name: "Rusty Bar",
		CreatedAt: "2026-07-24 10:02 UTC", Plan: "standard"}
	// The tenant's sub-nav (M13-01): the four {id} routes of the row's tenant.
	tabs := operatorpages.TenantTabs{Overview: row.Path, Plaques: row.Path + "/plaques", Billing: row.Path + "/billing",
		VAT: row.Path + "/vat"}
	// The overview's suspension (OP-15 C): the suspend form with its four reasons on the active
	// overview; the reinstate form on a suspended one, with a reason's label and with an
	// unrecognised code.
	reasons := []operatorpages.SuspensionReasonOption{{Value: "non_payment", Label: "Non-payment"},
		{Value: "terms_breach", Label: "Breach of the terms"}, {Value: "security_hold", Label: "Security hold", Hold: true},
		{Value: "customer_request", Label: "At the business's request"}}
	overview := operatorpages.TenantOverviewView{Name: name, ID: row.ID, CreatedAt: row.CreatedAt, Plan: "founding",
		BusinessType: "restaurant", Locations: "9", ActiveEmployees: "41", ActivePlaques: "9", ActiveAdmins: "2",
		PlaquesPath: row.Path + "/plaques", BillingPath: row.Path + "/billing", VATPath: row.Path + "/vat", Tabs: tabs,
		API: operatorpages.TenantAPIView{Open: true, OpenedAt: "2026-10-16 09:30 UTC", Code: "KF",
			OpenPath: row.Path + "/integration", ClosePath: row.Path + "/integration/close"},
		Suspension: operatorpages.TenantSuspensionView{SuspendPath: row.Path + "/suspend", ReinstatePath: row.Path + "/reinstate",
			Reasons: reasons},
		RMS: operatorpages.TenantRMSView{Connected: true, ConnectedAt: "2026-12-20 09:30 UTC", FeedOpen: true, FeedFrom: "2026-12-22 09:30 UTC",
			ConnectPath: row.Path + "/rms", ClearPath: row.Path + "/rms/clear", FeedPath: row.Path + "/rms/feed",
			FeedClosePath: row.Path + "/rms/feed/close"}}
	// The unnamed one is closed (M11 API-13a): the open form alone, no Close button; and (M17-42)
	// not connected to an RMS: the mark form alone.
	unnamedOverview := overview
	unnamedOverview.Name = unnamed
	unnamedOverview.API.Open, unnamedOverview.API.OpenedAt = false, ""
	unnamedOverview.RMS.Connected, unnamedOverview.RMS.ConnectedAt, unnamedOverview.RMS.FeedOpen, unnamedOverview.RMS.FeedFrom = false, "", false, ""
	suspendedOverview, unknownReasonOverview := overview, overview
	// The suspended one is connected with its correction feed closed (M17-42): the open-feed and
	// clear forms.
	suspendedOverview.RMS.FeedOpen, suspendedOverview.RMS.FeedFrom = false, ""
	suspendedOverview.Suspension.Suspended, suspendedOverview.Suspension.Since = true, "2026-10-08 09:30 UTC"
	suspendedOverview.Suspension.Reason = operatorpages.AuditWord{Text: "Security hold"}
	unknownReasonOverview.Suspension = suspendedOverview.Suspension
	unknownReasonOverview.Suspension.Reason = operatorpages.AuditWord{Text: "zz_later_reason", Unknown: true}
	// The plaque screen (OP-13): one row of each tone and the facts each branch prints.
	plaqueRows := []operatorpages.PlaqueRow{
		{UID: "04A1B2C3D4E5F6", Label: "On a wall", Sentence: "S", Tone: operatorpages.PlaqueToneInService,
			Location: "Hamrun", LocationID: "20000000-0000-4000-8000-000000000009", EncodedAt: "2026-07-05 09:30 UTC",
			CreatedAt: "2026-07-01 09:30 UTC", LastCtr: "3"},
		{UID: "04A1B2C3D4E5F7", Label: "In stock", Sentence: "S", Tone: operatorpages.PlaqueToneStock,
			CreatedAt: "2026-07-01 09:30 UTC", LastCtr: "0"},
		{UID: "04A1B2C3D4E5F8", Label: "On a wall, never encoded", Sentence: "S", Tone: operatorpages.PlaqueToneAttention,
			LocationID: "20000000-0000-4000-8000-000000000009", CreatedAt: "2026-07-01 09:30 UTC", LastCtr: "500"},
		{UID: "04A1B2C3D4E5F9", Label: "Retired", Sentence: "S", Tone: operatorpages.PlaqueToneOut, Location: "Hamrun",
			LocationID: "20000000-0000-4000-8000-000000000009", CreatedAt: "2026-07-01 09:30 UTC",
			RetiredAt: "2026-08-01 09:30 UTC", ReplacedBy: "04A1B2C3D4E5F6", LastCtr: "9"},
		{UID: "04A1B2C3D4E5FA", Label: "Unrecognised", Sentence: "S", StoredStatus: `"quarantined"`,
			CreatedAt: "2026-07-01 09:30 UTC", LastCtr: "0"},
	}
	plaques := operatorpages.TenantPlaquesView{Name: name, ID: row.ID, OverviewPath: row.Path, Tabs: tabs, Total: "5", Shown: "5",
		Noun: "plaques", Rows: plaqueRows}
	plaquesFirst := plaques
	plaquesFirst.Total, plaquesFirst.Truncated = "205", true
	plaquesNone := operatorpages.TenantPlaquesView{Name: name, ID: row.ID, OverviewPath: row.Path, Tabs: tabs, Total: "0", Shown: "0",
		Noun: "plaques"}
	plaquesUnnamed := plaques
	plaquesUnnamed.Name = unnamed
	// The audit log (OP-14): one row of each shape a fact can take -- a named and an
	// unnamed tenant (each linked to its overview), a tenant id no tenant has, a named and an
	// unnamed account, a named and an unnamed actor, a row before sign-in, every kind of
	// value the log reads out, an unrecognised kind, scope and slug, a hidden detail.
	everyOption := []operatorpages.AuditKindOption{{Value: "", Label: "Every kind", Selected: true},
		{Value: "login", Label: "Signed in"}, {Value: "read", Label: "Read"}}
	auditRows := []operatorpages.AuditRow{
		{At: "2026-10-07 09:30:15 UTC", Kind: operatorpages.AuditWord{Text: "Read"}, ActorID: "30000000-0000-4000-8000-000000000001",
			Actor: "Ops One", TenantID: row.ID, TenantPath: row.Path, Tenant: "Kebab Factory Ltd.",
			Scope: operatorpages.AuditWord{Text: "a tenant's plaques"}, Session: "1a2b3c4d"},
		{At: "2026-10-07 09:30:14 UTC", Kind: operatorpages.AuditWord{Text: "Read"}, ActorID: "30000000-0000-4000-8000-000000000001",
			TenantID: row.ID, TenantPath: row.Path, Scope: operatorpages.AuditWord{Text: "the tenant list"}, Page: "2", PageSize: "50",
			Search: operatorpages.AuditWord{Text: "Searched by name"}, Session: "1a2b3c4d"},
		{At: "2026-10-07 09:30:13 UTC", Kind: operatorpages.AuditWord{Text: "Read"}, ActorID: "30000000-0000-4000-8000-000000000001",
			Actor: "Ops One", TenantID: "40000000-0000-4000-8000-000000000009", Scope: operatorpages.AuditWord{Text: "a tenant's overview"},
			Session: "1a2b3c4d"},
		{At: "2026-10-07 09:30:12 UTC", Kind: operatorpages.AuditWord{Text: "Read"}, ActorID: "30000000-0000-4000-8000-000000000001",
			Actor: "Ops One", Scope: operatorpages.AuditWord{Text: "this audit log"}, Page: "1", PageSize: "50",
			Filter: operatorpages.AuditWord{Text: "Every kind"}, Session: "1a2b3c4d"},
		{At: "2026-10-07 09:30:11 UTC", Kind: operatorpages.AuditWord{Text: "Legal text published"},
			ActorID: "30000000-0000-4000-8000-000000000001", Actor: "Ops One", Legal: operatorpages.AuditWord{Text: "/legal/privacy"},
			LegalBytes: "1234", Session: "1a2b3c4d"},
		{At: "2026-10-07 09:30:10 UTC", Kind: operatorpages.AuditWord{Text: "Sign-in refused: wrong password"},
			AccountID: "30000000-0000-4000-8000-000000000002", Account: "Ops Two"},
		{At: "2026-10-07 09:30:09 UTC", Kind: operatorpages.AuditWord{Text: "Code refused"}, AccountID: "30000000-0000-4000-8000-000000000003"},
		{At: "2026-10-07 09:30:08 UTC", Kind: operatorpages.AuditWord{Text: "zz_later_kind", Unknown: true},
			ActorID: "30000000-0000-4000-8000-000000000001", Actor: "Ops One", Scope: operatorpages.AuditWord{Text: "billing_runs", Unknown: true},
			Legal: operatorpages.AuditWord{Unknown: true}, DetailHidden: true, Session: "1a2b3c4d"},
		{At: "2026-10-07 09:30:07 UTC", Kind: operatorpages.AuditWord{Text: "Read"}, ActorID: "30000000-0000-4000-8000-000000000001",
			Actor: "Ops One", ScopeHidden: true, DetailHidden: true, Session: "1a2b3c4d"},
	}
	audit := operatorpages.AuditLogView{Filter: "Every kind", Page: 1, Options: everyOption, Rows: auditRows, HasNext: true,
		Reach: "50,000"}
	auditFiltered := operatorpages.AuditLogView{Kind: "login", Filter: "Signed in", Page: 2, Options: everyOption,
		Rows: auditRows[:1], HasNext: true, Reach: "50,000"}
	auditEmpty := operatorpages.AuditLogView{Kind: "login", Filter: "Signed in", Page: 3, Options: everyOption, Reach: "50,000"}
	auditLast := operatorpages.AuditLogView{Filter: "Every kind", Page: 1000, Options: everyOption, Rows: auditRows, LastPage: true,
		Reach: "50,000"}
	// The billing screen (OP-12): one row of each state and every fact a row with figures
	// prints, on the first page, a middle one and the last, and a tenant named by its id.
	billingRows := []operatorpages.BillingRow{
		{Month: "October 2026", Label: "Live — month running", Sentence: "S", Tone: operatorpages.BillingToneRunning, HasFigures: true,
			Plan: "founding", People: "3", UnitPrice: "€1.10", Amount: "€3.30", FirstCharged: "September 2026",
			Period: "2026-10-01 00:00 to 2026-11-01 00:00 Europe/Malta", Floor: "1"},
		{Month: "September 2026", Label: "Ended, not closed by the business", Sentence: "S", Tone: operatorpages.BillingToneUnclosed,
			HasFigures: true, Plan: "founding", People: "2", UnitPrice: "€1.10", Amount: "€2.20", FirstCharged: "September 2026",
			Period: "2026-09-01 00:00 to 2026-10-01 00:00 Europe/Malta"},
		{Month: "August 2026", Label: "Frozen", Sentence: "S", Tone: operatorpages.BillingToneFrozen, HasFigures: true,
			Plan: "founding", People: "2", UnitPrice: "€1.10", Amount: "€0.00", Free: true, ClosedAt: "2026-09-02 12:30 Europe/Malta",
			Period: "2026-08-01 00:00 to 2026-09-01 00:00 Europe/Malta"},
		{Month: "March 2026", Label: "Before sign-up", Sentence: "S", Tone: operatorpages.BillingToneBeforeSignup},
		{Month: "February 2026", Label: "Unreadable", Sentence: "S"},
	}
	billing := operatorpages.TenantBillingView{Name: name, ID: row.ID, OverviewPath: row.Path, BillingPath: row.Path + "/billing",
		Tabs: tabs, Page: 1, LastPage: 5, MonthsPerPage: 12, Rows: billingRows}
	billingMiddle, billingLast, billingUnnamed := billing, billing, billing
	billingMiddle.Page, billingLast.Page, billingUnnamed.Name = 3, 5, unnamed
	// The VAT screen (OP-16): each of the four states' chips, the number VIES does not take (no
	// form), the notice of a POST that changed nothing, and a tenant named by its id.
	vat := operatorpages.TenantVATView{Name: name, ID: row.ID, OverviewPath: row.Path, VATPath: row.Path + "/vat", Tabs: tabs,
		Number: "MT12345678", Label: "Confirmed", Sentence: "S", Tone: operatorpages.VATToneConfirmed,
		AskedAt: "2026-10-07 14:03 UTC", Askable: true}
	vatNever, vatNoAnswer, vatNotFound, vatOdd, vatNotice := vat, vat, vat, vat, vat
	vatNever.Label, vatNever.Tone, vatNever.AskedAt = "Not checked", operatorpages.VATToneNotChecked, ""
	vatNoAnswer.Label, vatNoAnswer.Tone = "No answer", operatorpages.VATToneNoAnswer
	vatNotFound.Label, vatNotFound.Tone, vatNotFound.Name = "Not found", operatorpages.VATToneNotFound, unnamed
	vatOdd.Number, vatOdd.Askable = "MT1234", false
	vatNotice.NoticeHeading, vatNotice.Notice = "VIES did not answer", "N"
	// The holdings screen (M11 API-1a): a holding with a live membership (its Remove button), an
	// ended one and an API code, an empty holding, the pager both ways, each notice tone with the
	// rules of an add, a page that is empty, and names that show nothing.
	liveMember := operatorpages.HoldingMemberView{TenantID: row.ID, TenantPath: row.Path, Name: "Kebab Factory Ltd.",
		Timezone: "Europe/Malta", APICode: "KF", JoinedAt: "2026-10-12 09:00 UTC", Live: true,
		RemovePath: "/operator/holdings/60000000-0000-4000-8000-000000000001/members/" + row.ID + "/remove"}
	endedMember := operatorpages.HoldingMemberView{TenantID: "10000000-0000-4000-8000-000000000002",
		TenantPath: "/operator/tenants/10000000-0000-4000-8000-000000000002", Name: "Kebab Manufacturing Ltd.",
		Timezone: "Europe/Malta", JoinedAt: "2026-10-12 09:01 UTC", LeftAt: "2026-10-12 09:02 UTC"}
	holdingKF := operatorpages.HoldingView{ID: "60000000-0000-4000-8000-000000000001", Name: "Kebab Group",
		CreatedAt: "2026-10-12 08:59 UTC", MembersPath: "/operator/holdings/60000000-0000-4000-8000-000000000001/members",
		Members: []operatorpages.HoldingMemberView{liveMember, endedMember}}
	holdingEmpty := operatorpages.HoldingView{ID: "60000000-0000-4000-8000-000000000002", Name: "Empty Group",
		CreatedAt: "2026-10-12 08:58 UTC", MembersPath: "/operator/holdings/60000000-0000-4000-8000-000000000002/members"}
	holdings := operatorpages.HoldingsView{Page: 1, HasNext: true, Holdings: []operatorpages.HoldingView{holdingKF, holdingEmpty}}
	holdingsAdded, holdingsNotAdded, holdingsUnnamed := holdings, holdings, holdings
	holdingsAdded.NoticeTone, holdingsAdded.NoticeHeading, holdingsAdded.Notice = operatorpages.HoldingNoticeOK, "Added.", "N"
	holdingsNotAdded.NoticeTone, holdingsNotAdded.NoticeHeading, holdingsNotAdded.Notice = operatorpages.HoldingNoticeWarn,
		"Not added — nothing changed.", "N"
	holdingsNotAdded.NoticeRules = []string{"R1", "R2"}
	unnamedKF := holdingKF
	unnamedKF.Name, unnamedKF.ContinuedFromBefore, unnamedKF.ContinuesAfter = "", true, true
	unnamedMember := liveMember
	unnamedMember.Name = ""
	unnamedKF.Members = []operatorpages.HoldingMemberView{unnamedMember}
	holdingsUnnamed.Page, holdingsUnnamed.Holdings = 2, []operatorpages.HoldingView{unnamedKF}

	out := map[string]string{}
	for k, c := range map[string]templ.Component{
		"sign-in":            operatorpages.SignIn(operatorpages.SignInView{}),
		"sign-in, refused":   operatorpages.SignIn(operatorpages.SignInView{Failed: true}),
		"sign-in, expired":   operatorpages.SignIn(operatorpages.SignInView{Expired: true}),
		"code":               operatorpages.Code(operatorpages.CodeView{}),
		"code, rejected":     operatorpages.Code(operatorpages.CodeView{Rejected: true}),
		"code, locked":       operatorpages.Code(operatorpages.CodeView{Locked: true}),
		"enroll":             operatorpages.Enroll(operatorpages.EnrollView{AccountID: "x", Key: "ABCD EFGH", URI: "otpauth://totp/x", QR: enrollQR.Bitmap(qrcode.QuietZone), Blob: "b"}),
		"enroll, re-render":  operatorpages.Enroll(operatorpages.EnrollView{AccountID: "x", Blob: "b", Token: "t", Mismatch: true, WeakPassword: true, CodeRejected: true}),
		"home":               operatorpages.Home(operatorpages.HomeView{DeletionsKnown: true}),
		"problem":            operatorpages.Problem(operatorpages.ProblemView{Title: "T", Message: "M", Back: "/operator/login", BackLabel: "B"}),
		"problem, signed in": operatorpages.Problem(operatorpages.ProblemView{Title: "T", Message: "M", SignedIn: true}),
		"tenant screen":      operatorpages.TenantScreen("Plaques", name, tabs, operatorpages.TabPlaques),
		"legal":              operatorpages.Legal(operatorpages.LegalView{Limit: 100}),
		"legal, published": operatorpages.Legal(operatorpages.LegalView{Limit: 1,
			Docs: []operatorpages.LegalDoc{{Slug: "privacy", Path: "/legal/privacy", Published: true, PublishedAt: "2026-10-03 09:30 UTC", Body: "T"},
				{Slug: "terms", Path: "/legal/terms"}},
			Versions: []operatorpages.LegalVersionRow{{Path: "/legal/privacy", PublishedAt: "2026-10-03 09:30 UTC", Bytes: "1 bytes",
				Publisher: "tenant admin (legacy)", Current: true}}}),
		"tenants":                                 operatorpages.Tenants(operatorpages.TenantsView{Page: 1}),
		"tenants, a page":                         operatorpages.Tenants(operatorpages.TenantsView{Page: 1, Rows: []operatorpages.TenantRow{row, {ID: row.ID, Path: row.Path, CreatedAt: row.CreatedAt, Plan: "standard"}}, HasNext: true}),
		"tenants, a suspended row":                operatorpages.Tenants(operatorpages.TenantsView{Page: 1, Rows: []operatorpages.TenantRow{suspendedRow, activeRow}}),
		"tenants, searched":                       operatorpages.Tenants(operatorpages.TenantsView{Search: "kebab", Page: 1, Rows: []operatorpages.TenantRow{row}}),
		"tenants, a later page":                   operatorpages.Tenants(operatorpages.TenantsView{Search: "kebab", Page: 2, Rows: []operatorpages.TenantRow{row}, HasNext: true}),
		"tenants, past the end":                   operatorpages.Tenants(operatorpages.TenantsView{Page: 3}),
		"tenant overview":                         operatorpages.TenantOverview(overview),
		"tenant overview, unnamed":                operatorpages.TenantOverview(unnamedOverview),
		"tenant overview, suspended":              operatorpages.TenantOverview(suspendedOverview),
		"tenant overview, an unrecognised reason": operatorpages.TenantOverview(unknownReasonOverview),
		"tenant plaques":                          operatorpages.TenantPlaques(plaques),
		"tenant plaques, first":                   operatorpages.TenantPlaques(plaquesFirst),
		"tenant plaques, none":                    operatorpages.TenantPlaques(plaquesNone),
		"tenant plaques, unnamed":                 operatorpages.TenantPlaques(plaquesUnnamed),
		"audit log":                               operatorpages.AuditLog(audit),
		"audit log, filtered":                     operatorpages.AuditLog(auditFiltered),
		"audit log, past the end":                 operatorpages.AuditLog(auditEmpty),
		"audit log, the last page":                operatorpages.AuditLog(auditLast),
		"audit log, empty":                        operatorpages.AuditLog(operatorpages.AuditLogView{Filter: "Every kind", Page: 1, Options: everyOption}),
		"tenant billing":                          operatorpages.TenantBilling(billing),
		"tenant billing, page 3":                  operatorpages.TenantBilling(billingMiddle),
		"tenant billing, the last":                operatorpages.TenantBilling(billingLast),
		"tenant billing, unnamed":                 operatorpages.TenantBilling(billingUnnamed),
		"tenant VAT":                              operatorpages.TenantVAT(vat),
		"tenant VAT, never asked":                 operatorpages.TenantVAT(vatNever),
		"tenant VAT, no answer":                   operatorpages.TenantVAT(vatNoAnswer),
		"tenant VAT, not found":                   operatorpages.TenantVAT(vatNotFound),
		"tenant VAT, odd number":                  operatorpages.TenantVAT(vatOdd),
		"tenant VAT, a notice":                    operatorpages.TenantVAT(vatNotice),
		"holdings":                                operatorpages.Holdings(holdings),
		"holdings, empty":                         operatorpages.Holdings(operatorpages.HoldingsView{Page: 1}),
		"holdings, past the end":                  operatorpages.Holdings(operatorpages.HoldingsView{Page: 3}),
		"holdings, added":                         operatorpages.Holdings(holdingsAdded),
		"holdings, not added":                     operatorpages.Holdings(holdingsNotAdded),
		"holdings, unnamed":                       operatorpages.Holdings(holdingsUnnamed),
		// M16-55: the deletion requests, empty and with one row of each state that carries an action.
		"deletion requests, empty": operatorpages.DeletionRequests(operatorpages.DeletionRequestsView{}),
		"deletion requests": operatorpages.DeletionRequests(operatorpages.DeletionRequestsView{Notice: "N", Rows: []operatorpages.DeletionRequestRow{
			{ID: "71000000-0000-4000-8000-000000000001", TenantID: "71000000-0000-4000-8000-0000000000a1", TenantName: "Kebab", RequestedOn: "1 December 2026",
				Status: "Waiting for approval — 30 days left", ApprovePath: "/operator/deletions/71000000-0000-4000-8000-000000000001/approve",
				CancelPath: "/operator/deletions/71000000-0000-4000-8000-000000000001/cancel"},
			{ID: "71000000-0000-4000-8000-000000000002", TenantID: "71000000-0000-4000-8000-0000000000a2", TenantName: "Bar", RequestedOn: "1 November 2026",
				Status: "Approved, not completed — 2 days overdue", Overdue: true,
				RenotifyPath: "/operator/deletions/71000000-0000-4000-8000-000000000002/renotify", RenotifyLabel: "Run the erasure",
				CancelPath: "/operator/deletions/71000000-0000-4000-8000-000000000002/cancel"},
		}}),
		// Issue #37: the app registry, one live and one turned-off app.
		"apps": operatorpages.Apps(operatorpages.AppsView{Scopes: []operatorpages.AppScopeOption{{Word: "timesheets:read", Label: "Read the hours"}},
			Apps: []operatorpages.AppRow{
				{ID: "70000000-0000-4000-8000-000000000001", ClientID: "app_70000000-0000-4000-8000-000000000001", Name: "Malta Calculator",
					RedirectURIs: []string{"https://maltacalculator.com/api/integrations/taptime/callback"}, Scopes: []string{"timesheets:read"},
					SecretHint: "tt_cs_live_AbCd", CreatedAt: "2026-11-14 09:30 UTC",
					RotatePath:    "/operator/apps/70000000-0000-4000-8000-000000000001/rotate",
					RedirectsPath: "/operator/apps/70000000-0000-4000-8000-000000000001/redirects",
					DisablePath:   "/operator/apps/70000000-0000-4000-8000-000000000001/disable"},
				{ID: "70000000-0000-4000-8000-000000000002", ClientID: "app_70000000-0000-4000-8000-000000000002", Name: "Old App",
					RedirectURIs: []string{"https://old.example/cb"}, Scopes: []string{"employees:read"}, SecretHint: "tt_cs_live_WxYz",
					CreatedAt: "2026-11-01 09:30 UTC", Disabled: true, DisabledAt: "2026-11-02 09:30 UTC",
					RotatePath:    "/operator/apps/70000000-0000-4000-8000-000000000002/rotate",
					RedirectsPath: "/operator/apps/70000000-0000-4000-8000-000000000002/redirects",
					DisablePath:   "/operator/apps/70000000-0000-4000-8000-000000000002/disable"},
			}}),
	} {
		var b bytes.Buffer
		if err := c.Render(context.Background(), &b); err != nil {
			t.Fatalf("render %s: %v", k, err)
		}
		out[k] = b.String()
	}
	return out
}

// fixtureTabs is the sub-nav screens() gives its one-tenant fixtures (M13-01): the four
// {id} routes of its one tenant.
var fixtureTabs = operatorpages.TenantTabs{Overview: "/operator/tenants/10000000-0000-4000-8000-000000000001",
	Plaques: "/operator/tenants/10000000-0000-4000-8000-000000000001/plaques",
	Billing: "/operator/tenants/10000000-0000-4000-8000-000000000001/billing",
	VAT:     "/operator/tenants/10000000-0000-4000-8000-000000000001/vat"}

// operatorNavHrefs is the operator nav's five links in their order (M13-01, OP-1).
var operatorNavHrefs = []string{"/operator", "/operator/tenants", "/operator/holdings", "/operator/audit", "/operator/legal"}

// navCurrentOf is the main nav's current section on a signed-in render of screens(), as the
// href of its item (README §2 "OP-15 annex" (b)): Console on home, Tenants on the list and
// the four one-tenant screens, each platform-wide screen its own; "" on the signed-in problem
// page, which is no section.
func navCurrentOf(render string) string {
	switch {
	case render == "home", render == "apps", strings.HasPrefix(render, "deletion requests"):
		return "/operator"
	case render == "problem, signed in":
		return ""
	case strings.HasPrefix(render, "tenant"):
		return "/operator/tenants"
	case strings.HasPrefix(render, "holdings"):
		return "/operator/holdings"
	case strings.HasPrefix(render, "audit log"):
		return "/operator/audit"
	case strings.HasPrefix(render, "legal"):
		return "/operator/legal"
	}
	return "?"
}

// subNavCurrentOf is the tab a one-tenant render of screens() marks as the page, and ""
// for a render that is not a one-tenant screen (the bare "tenant screen" fixture passes
// Plaques).
func subNavCurrentOf(render string) string {
	switch {
	case render == "tenant screen", strings.HasPrefix(render, "tenant plaques"):
		return "Plaques"
	case strings.HasPrefix(render, "tenant overview"):
		return "Overview"
	case strings.HasPrefix(render, "tenant billing"):
		return "Billing"
	case strings.HasPrefix(render, "tenant VAT"):
		return "VAT number"
	}
	return ""
}

// TestOperatorScreens_EveryOneWearsTheOperatorChrome: each of the 50 renders screens()
// makes (fifteen exported screen constructors; the "Every" of the name is these 50) opens
// with the operator bar -- the "TAPTIME OPERATOR" lockup on the ink band -- and none of
// the 50 carries the restaurant panel's chrome (its tab bar, its green wordmark). The
// sign-out control is on the 41 signed-in renders and absent from the other nine.
//
// THE NAVIGATION (M13-01, user decision OP-1). Each of the 41 signed-in renders carries
// exactly one <nav class="op-nav"> (one element for the three widths), between the bar and
// <main, whose links are exactly the five sections in order; the nine signed-out renders
// carry none. In it, aria-current="true" marks exactly one item -- the render's section,
// navCurrentOf -- on the 40 renders other than "problem, signed in", which marks none; the
// nav carries no other aria-current (never "page": the nav names the section, not the
// page). Each of the 19 one-tenant renders (the 18 overview, plaques, billing and VAT
// fixtures and the bare "tenant screen") carries exactly one <nav class="op-subnav"> INSIDE
// the tenant banner, after its name and before <main, whose links are exactly the tenant's
// four paths and whose one aria-current="page" marks subNavCurrentOf's tab; no other render
// carries a sub-nav. PREMISE: 19 one-tenant renders, 40 with a current section.
func TestOperatorScreens_EveryOneWearsTheOperatorChrome(t *testing.T) {
	signedIn := map[string]bool{"home": true, "problem, signed in": true, "tenant screen": true, "legal": true, "legal, published": true,
		"tenants": true, "tenants, a page": true, "tenants, searched": true, "tenants, a later page": true, "tenants, past the end": true,
		"tenant overview": true, "tenant overview, unnamed": true, "tenant plaques": true, "tenant plaques, first": true,
		"tenants, a suspended row": true, "tenant overview, suspended": true, "tenant overview, an unrecognised reason": true,
		"tenant plaques, none": true, "tenant plaques, unnamed": true, "audit log": true, "audit log, filtered": true,
		"audit log, past the end": true, "audit log, the last page": true, "audit log, empty": true,
		"tenant billing": true, "tenant billing, page 3": true, "tenant billing, the last": true, "tenant billing, unnamed": true,
		"tenant VAT": true, "tenant VAT, never asked": true, "tenant VAT, no answer": true, "tenant VAT, not found": true,
		"tenant VAT, odd number": true, "tenant VAT, a notice": true,
		"holdings": true, "holdings, empty": true, "holdings, past the end": true, "holdings, added": true,
		"holdings, not added": true, "holdings, unnamed": true, "apps": true,
		"deletion requests": true, "deletion requests, empty": true} // M16-55
	all := screens(t)
	if len(all) != 52 || len(signedIn) != 43 {
		t.Fatalf("PREMISE: %d render(s), %d signed in; the comment says 52 and 43", len(all), len(signedIn))
	}
	oneTenant, withCurrent := 0, 0
	for name, html := range all {
		bar := strings.Index(html, `<header class="op-bar">`)
		main := strings.Index(html, "<main")
		if bar < 0 || main < 0 || bar > main {
			t.Errorf("%s: the operator bar does not come before the page", name)
		}
		if !regexp.MustCompile(`TAPTIME <span class="text-saffron">OPERATOR</span>`).MatchString(html) {
			t.Errorf("%s: no TAPTIME OPERATOR lockup", name)
		}
		for _, panel := range []string{"panel-side", "side-nav", "bar-link", "tab-link", "punchless", "text-tappa-green\">taptime"} {
			if strings.Contains(html, panel) {
				t.Errorf("%s: carries the restaurant panel's %q", name, panel)
			}
		}
		if got := strings.Contains(html, `action="/operator/logout"`); got != signedIn[name] {
			t.Errorf("%s: sign-out control present = %v, want %v", name, got, signedIn[name])
		}
		if !strings.Contains(html, "Taptime operator</title>") {
			t.Errorf("%s: the document title does not name the operator surface", name)
		}
		if signedIn[name] {
			navAt := strings.Index(html, `<nav class="op-nav" aria-label="Operator sections">`)
			if n := strings.Count(html, `<nav class="op-nav"`); n != 1 || navAt < 0 || navAt < bar || navAt > main {
				t.Errorf("%s: %d operator nav(s), the labelled one at %d (bar %d, main %d); want one, between the bar and the page",
					name, n, navAt, bar, main)
			} else {
				seg := html[navAt : navAt+strings.Index(html[navAt:], "</nav>")]
				// One frame, the nav its first child and the content column its sibling after it
				// -- never inside the column (README §2 "DOM order").
				frame := strings.Index(html, `<div class="op-frame">`)
				col := strings.Index(html, `<div class="op-col">`)
				if strings.Count(html, `<div class="op-frame">`) != 1 || strings.Count(html, `<div class="op-col">`) != 1 ||
					frame < bar || !strings.HasPrefix(strings.TrimLeft(html[frame+len(`<div class="op-frame">`):], " \t\n"), `<nav class="op-nav"`) ||
					col < navAt+len(seg) || col > main {
					t.Errorf("%s: the order is not op-frame > op-nav, then op-col (frame %d, nav %d-%d, col %d, main %d)",
						name, frame, navAt, navAt+len(seg), col, main)
				}
				var hrefs []string
				for _, m := range navHref.FindAllStringSubmatch(seg, -1) {
					hrefs = append(hrefs, m[1])
				}
				if !slices.Equal(hrefs, operatorNavHrefs) {
					t.Errorf("%s: the operator nav links %v, want %v", name, hrefs, operatorNavHrefs)
				}
				want := navCurrentOf(name)
				cur := navCurrent.FindAllStringSubmatch(seg, -1)
				switch {
				case want == "" && len(cur) != 0, want != "" && (len(cur) != 1 || cur[0][1] != want):
					t.Errorf("%s: the nav's current items are %v, want %q", name, cur, want)
				}
				if got := strings.Count(seg, "aria-current"); got != len(cur) {
					t.Errorf("%s: the nav carries %d aria-current, of which %d are \"true\" on an item", name, got, len(cur))
				}
				if strings.Contains(seg, `aria-current="page"`) {
					t.Errorf("%s: the operator nav says aria-current=\"page\"", name)
				}
				if want != "" {
					withCurrent++
				}
			}
		} else if strings.Contains(html, "op-nav") || strings.Contains(html, "op-frame") {
			t.Errorf("%s: a signed-out render carries the operator nav or its frame", name)
		}
		tab := subNavCurrentOf(name)
		if tab == "" {
			if strings.Contains(html, "op-subnav") {
				t.Errorf("%s: carries a tenant sub-nav and is not a one-tenant screen", name)
			}
			continue
		}
		oneTenant++
		section := strings.Index(html, `<section class="op-tenant" aria-label="Tenant">`)
		sub := strings.Index(html, `<nav class="op-subnav" aria-label="This tenant">`)
		end := -1
		if section >= 0 {
			if e := strings.Index(html[section:], "</section>"); e >= 0 {
				end = section + e
			}
		}
		if strings.Count(html, `<nav class="op-subnav"`) != 1 || section < 0 || sub < section || end < sub || end > main ||
			!strings.Contains(html[section:sub], "</p>") {
			t.Errorf("%s: the sub-nav is not one, inside the banner after its name, before the page (banner %d, sub-nav %d, banner end %d, main %d)",
				name, section, sub, end, main)
			continue
		}
		seg := html[sub:end]
		var hrefs []string
		for _, m := range navHref.FindAllStringSubmatch(seg, -1) {
			hrefs = append(hrefs, m[1])
		}
		if wantTabs := []string{fixtureTabs.Overview, fixtureTabs.Plaques, fixtureTabs.Billing, fixtureTabs.VAT}; !slices.Equal(hrefs, wantTabs) {
			t.Errorf("%s: the sub-nav links %v, want %v", name, hrefs, wantTabs)
		}
		cur := subNavCurrent.FindAllStringSubmatch(seg, -1)
		if len(cur) != 1 || cur[0][1] != tab || strings.Count(seg, "aria-current") != 1 {
			t.Errorf("%s: the sub-nav's current tabs are %v (%d aria-current), want exactly %q", name, cur, strings.Count(seg, "aria-current"), tab)
		}
	}
	if oneTenant != 19 || withCurrent != 42 { // 42 since M16-55's two deletion request renders (the console's section)
		t.Fatalf("PREMISE: %d one-tenant render(s), %d with a current section; the comment says 19 and 42", oneTenant, withCurrent)
	}
}

// TestOperatorShell_ThePhoneBarStaysInTheFlowAndTheBannerNameIsItsSecondParagraph (M13-01):
// two facts of the shell input.css relies on and no render shows.
//
// PART I -- the stylesheet: .op-nav's rule makes the phone bar sticky and never fixed (a fixed
// bar covers the page's last control), and neither .op-frame's nor .op-col's rule, nor the
// nav's own, clips its overflow (a clipping ancestor turns a sticky bar into an ordinary one).
// PART II -- the banner: input.css sizes the tenant's name as the banner's second paragraph
// (.op-tenant > div > p:nth-of-type(2)), and that one rule breaks the name anywhere
// ([overflow-wrap:anywhere], M13-08 review: a name with no space in it widened a 320 px page to
// 735 px); on every one-tenant render of screens() the banner's section opens on that div, and
// its second <p> is the name's (named or unnamed). CONTROL: the rules are found and the 19
// banners are read; the name's rule without its break helper is a finding of the same reading.
func TestOperatorShell_ThePhoneBarStaysInTheFlowAndTheBannerNameIsItsSecondParagraph(t *testing.T) {
	css, err := os.ReadFile(filepath.Join("..", "..", "..", "web", "static", "css", "input.css"))
	if err != nil {
		t.Fatal(err)
	}
	rule := func(class string) []string {
		m := regexp.MustCompile(`(?m)^\s*\.` + class + `\s*\{\s*@apply ([^;]+);`).FindSubmatch(css)
		if m == nil {
			t.Fatalf("CONTROL: input.css has no .%s rule", class)
		}
		return strings.Fields(string(m[1]))
	}
	nav := rule("op-nav")
	if !slices.Contains(nav, "sticky") || !slices.Contains(nav, "bottom-0") {
		t.Errorf(".op-nav does not make the phone bar sticky at the bottom: %v", nav)
	}
	for _, class := range []string{"op-frame", "op-col", "op-nav"} {
		for _, u := range rule(class) {
			if u == "fixed" || strings.HasSuffix(u, ":fixed") || strings.Contains(u, "overflow") {
				t.Errorf(".%s applies %s", class, u)
			}
		}
	}
	if !strings.Contains(string(css), ".op-tenant > div > p:nth-of-type(2) {") {
		t.Fatal("CONTROL: input.css does not size the banner's name as its second paragraph")
	}
	if f := bannerNameBreakFinding(string(css)); f != "" {
		t.Error(f)
	}
	const helper = " [overflow-wrap:anywhere];"
	if !strings.Contains(string(css), helper) || bannerNameBreakFinding(strings.Replace(string(css),
		"desk:text-[34px]"+helper, "desk:text-[34px];", 1)) == "" {
		t.Fatal("CONTROL: the banner name's rule without its break helper is not a finding; the reading is blind")
	}
	banners := 0
	for name, html := range screens(t) {
		at := strings.Index(html, `<section class="op-tenant" aria-label="Tenant">`)
		if at < 0 {
			continue
		}
		banners++
		in := html[at+len(`<section class="op-tenant" aria-label="Tenant">`):]
		in = in[:strings.Index(in, "</section>")]
		if !strings.HasPrefix(strings.TrimLeft(in, " \t\n"), "<div") {
			t.Errorf("%s: the banner does not open on its div", name)
		}
		ps := regexp.MustCompile(`<p[ >][^>]*>?`).FindAllString(in, -1)
		if len(ps) < 2 || ps[1] != `<p class="font-display text-xl font-bold tracking-tight">` {
			t.Errorf("%s: the banner's second paragraph is %q, not the name's", name, ps)
		}
	}
	if banners != 19 {
		t.Fatalf("CONTROL: %d banner(s) read, want 19", banners)
	}
}

// bannerNameBreakFinding is "" when input.css's one rule for the banner's name breaks it anywhere
// -- the rule exactly once, one @apply, among its utilities [overflow-wrap:anywhere] -- and says
// what is wrong otherwise.
func bannerNameBreakFinding(css string) string {
	src := regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(css, "")
	m := regexp.MustCompile(`\.op-tenant > div > p:nth-of-type\(2\)\s*\{\s*@apply ([^;]+);\s*\}`).FindAllStringSubmatch(src, -1)
	if len(m) != 1 {
		return fmt.Sprintf("%d rule(s) for the banner's name, want one @apply", len(m))
	}
	if !slices.Contains(strings.Fields(m[0][1]), "[overflow-wrap:anywhere]") {
		return "the banner's name does not break anywhere: " + m[0][1]
	}
	return ""
}

// TestTenantScreens_TheSubNavIsTheReadTenantsFourScreens (M13-01): through the surface's
// handlers -- not the fixtures --, the overview, the plaques, the billing months and the VAT
// number of a tenant each carry the sub-nav whose four links are THAT tenant's overview,
// plaques, billing and VAT paths, in that order, with the screen's own tab marked
// aria-current="page", and the operator nav marks Tenants. Each of the four tenants is a
// different one, so a sub-nav built from another tenant's id, or with two paths swapped, is
// red. CONTROL: each response is a 200 that names its tenant in the banner.
func TestTenantScreens_TheSubNavIsTheReadTenantsFourScreens(t *testing.T) {
	g := newRig(t)
	c := g.signIn(g.active())
	overview := g.seedTenant(uuid.Nil, "FAKE Overview Ltd", nil, "")
	plaques := g.seedPlaques("FAKE Plaques Ltd")
	billing := g.seedBilling("FAKE Billing Ltd", billingPageOfEveryState(2026, time.October)...)
	vat := g.seedVAT(uuid.Nil, "FAKE VAT Ltd", "MT12345678", nil, nil)
	for _, c2 := range []struct {
		id         uuid.UUID
		path, name string
		tab        string
	}{
		{overview, "/operator/tenants/" + overview.String(), "FAKE Overview Ltd", "Overview"},
		{plaques, plaquePath(plaques.String()), "FAKE Plaques Ltd", "Plaques"},
		{billing, billingPathOf(billing.String()), "FAKE Billing Ltd", "Billing"},
		{vat, vatPathOf(vat.String()), "FAKE VAT Ltd", "VAT number"},
	} {
		w := g.get(c2.path, c)
		body := w.Body.String()
		banner := strings.Index(body, `<section class="op-tenant" aria-label="Tenant">`)
		if w.Code != http.StatusOK || banner < 0 || !strings.Contains(body[banner:], c2.name) {
			t.Fatalf("CONTROL: GET %s = %d, banner at %d", c2.path, w.Code, banner)
		}
		sub := strings.Index(body, `<nav class="op-subnav" aria-label="This tenant">`)
		end := strings.Index(body[banner:], "</section>") + banner
		if sub < banner || sub > end {
			t.Errorf("GET %s: no sub-nav inside the banner", c2.path)
			continue
		}
		var hrefs []string
		for _, m := range navHref.FindAllStringSubmatch(body[sub:end], -1) {
			hrefs = append(hrefs, m[1])
		}
		base := "/operator/tenants/" + c2.id.String()
		if want := []string{base, base + "/plaques", base + "/billing", base + "/vat"}; !slices.Equal(hrefs, want) {
			t.Errorf("GET %s: the sub-nav links %v, want %v", c2.path, hrefs, want)
		}
		if cur := subNavCurrent.FindAllStringSubmatch(body[sub:end], -1); len(cur) != 1 || cur[0][1] != c2.tab {
			t.Errorf("GET %s: the sub-nav's current tabs are %v, want %q", c2.path, cur, c2.tab)
		}
		if cur := navCurrent.FindAllStringSubmatch(body, -1); len(cur) != 1 || cur[0][1] != "/operator/tenants" {
			t.Errorf("GET %s: the nav's current items are %v, want Tenants", c2.path, cur)
		}
	}
}

var (
	navHref       = regexp.MustCompile(`<a href="([^"]*)"`)
	navCurrent    = regexp.MustCompile(`<a href="([^"]*)" class="op-nav-item" aria-current="true">`)
	subNavCurrent = regexp.MustCompile(`class="op-subnav-item" aria-current="page">([^<]*)</a>`)
)

// TestOperatorScreens_CarryNoPanelShellAndNoTenantBrand (M13-01): none of the 50 renders
// screens() makes carries a marker of the restaurant panel's shell (its sidebar, rail, tab
// and bottom-bar classes, its More sheet, its content well and accent stripe, the
// "punchless" line, the green "taptime" wordmark) or of a tenant's brand (a /brand/ path --
// the accent stylesheet and the logo routes --, the accent utility and variable, an <img>).
// The bare words "brand" and "accent" are not searched: the weak-password notice says "a
// letter with an accent". CONTROL: the same search finds a panel marker on the panel's own
// shell and a brand marker on a branded panel's.
func TestOperatorScreens_CarryNoPanelShellAndNoTenantBrand(t *testing.T) {
	panelMarkers := []string{"panel-side", "side-nav", "bar-link", "tab-link", "sheet-", "panel-well", "panel-stripe", "punchless",
		`text-tappa-green">taptime`}
	brandMarkers := []string{"/brand/", "bg-brand", "--brand", "<img"}
	found := func(html string, markers []string) []string {
		var out []string
		for _, m := range markers {
			if strings.Contains(html, m) {
				out = append(out, m)
			}
		}
		return out
	}
	all := screens(t)
	if len(all) != 52 { // 52 since M16-55's two deletion request renders
		t.Fatalf("PREMISE: %d render(s), the comment says 52", len(all))
	}
	for name, html := range all {
		if got := found(html, panelMarkers); len(got) != 0 {
			t.Errorf("%s: carries the panel shell's %q", name, got)
		}
		if got := found(html, brandMarkers); len(got) != 0 {
			t.Errorf("%s: carries a tenant brand's %q", name, got)
		}
	}
	accent, err := brand.ParseAccent("1F5C41")
	if err != nil {
		t.Fatal(err)
	}
	render := func(c templ.Component) string {
		var b bytes.Buffer
		if err := c.Render(context.Background(), &b); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	panel := render(pages.PanelShell(pages.PanelChrome{FullName: "Ops", Role: "owner", Tab: pages.TabAccount}))
	branded := render(pages.PanelShell(pages.PanelChrome{FullName: "Ops", Role: "owner", Tab: pages.TabAccount,
		Brand: pages.PanelBrand{Name: "Kebab Factory", Theme: layout.ThemeOf(accent),
			Logo: pages.PanelLogo{Src: "/admin/brand/logo/0123", Width: 32, Height: 32}}}))
	if len(found(panel, panelMarkers)) == 0 || len(found(branded, brandMarkers)) == 0 {
		t.Fatalf("CONTROL: the panel's shell shows %v, a branded one %v; want at least one marker each",
			found(panel, panelMarkers), found(branded, brandMarkers))
	}
	t.Logf("CONTROL: the panel's shell shows %v, a branded one %v", found(panel, panelMarkers), found(branded, brandMarkers))
}

// TestTenantScreen_RefusesToRenderWithoutItsTabs (M13-01): a one-tenant screen is not
// rendered with a sub-nav that misses one of its four paths, or that names no current tab
// or one outside the four -- TenantScreen returns ErrNoTenantTabs and writes 0 bytes, and
// the surface's render answers a plain 500 with no page. CONTROL: the full sub-nav with
// each of the four current tabs renders.
func TestTenantScreen_RefusesToRenderWithoutItsTabs(t *testing.T) {
	name, err := operatorpages.NewTenantName("10000000-0000-4000-8000-000000000001", "Kebab Factory Ltd")
	if err != nil {
		t.Fatal(err)
	}
	missing := []operatorpages.TenantTabs{fixtureTabs, fixtureTabs, fixtureTabs, fixtureTabs, {}}
	missing[0].Overview, missing[1].Plaques, missing[2].Billing, missing[3].VAT = "", "", "", ""
	for i, tabs := range missing {
		var b bytes.Buffer
		err := operatorpages.TenantScreen("Plaques", name, tabs, operatorpages.TabPlaques).Render(context.Background(), &b)
		if !errors.Is(err, operatorpages.ErrNoTenantTabs) || b.Len() != 0 {
			t.Errorf("tabs %d (%+v) rendered (err %v, %d bytes)", i, tabs, err, b.Len())
		}
	}
	for _, cur := range []operatorpages.TenantTab{0, operatorpages.TabVAT + 1, -1} {
		var b bytes.Buffer
		err := operatorpages.TenantScreen("Plaques", name, fixtureTabs, cur).Render(context.Background(), &b)
		if !errors.Is(err, operatorpages.ErrNoTenantTabs) || b.Len() != 0 {
			t.Errorf("current tab %d rendered (err %v, %d bytes)", cur, err, b.Len())
		}
	}
	for _, cur := range []operatorpages.TenantTab{operatorpages.TabOverview, operatorpages.TabPlaques, operatorpages.TabBilling, operatorpages.TabVAT} {
		var b bytes.Buffer
		if err := operatorpages.TenantScreen("Plaques", name, fixtureTabs, cur).Render(context.Background(), &b); err != nil ||
			strings.Count(b.String(), `aria-current="page"`) != 1 {
			t.Fatalf("CONTROL: current tab %d: err %v, %d aria-current=\"page\"", cur, err, strings.Count(b.String(), `aria-current="page"`))
		}
	}
	g := newRig(t)
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	operator.RenderForTest(g.surface, w, r, operatorpages.TenantScreen("Plaques", name, operatorpages.TenantTabs{}, operatorpages.TabPlaques))
	if w.Code != http.StatusInternalServerError || strings.Contains(w.Body.String(), "<html") {
		t.Errorf("a refused tenant screen through render = %d %q", w.Code, w.Body.String())
	}
}

// TestTenantScreen_RefusesToRenderWithoutAName pins the tenant slot (ADR 0020 §9): a
// tenant screen is not rendered without the tenant's name -- NewTenantName refuses the
// three blank names below, TenantScreen refuses the zero value and writes 0 bytes, and
// the surface's render turns that refusal into a plain 500 with no page. CONTROL: a named
// tenant's screen carries the name, escaped, in the banner and in the document title.
func TestTenantScreen_RefusesToRenderWithoutAName(t *testing.T) {
	for _, blank := range []string{"", " ", "\t\n"} {
		if _, err := operatorpages.NewTenantName("10000000-0000-4000-8000-000000000001", blank); err == nil {
			t.Errorf("NewTenantName(%q) was accepted", blank)
		}
	}
	var b bytes.Buffer
	err := operatorpages.TenantScreen("Plaques", operatorpages.TenantName{}, fixtureTabs, operatorpages.TabPlaques).Render(context.Background(), &b)
	if err == nil || b.Len() != 0 {
		t.Fatalf("the zero TenantName rendered (err %v, %d bytes)", err, b.Len())
	}
	name, err := operatorpages.NewTenantName("10000000-0000-4000-8000-000000000001", `Rusty <Bar> & "Grill"`)
	if err != nil {
		t.Fatal(err)
	}
	b.Reset()
	if err := operatorpages.TenantScreen("Plaques", name, fixtureTabs, operatorpages.TabPlaques).Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	html := b.String()
	esc := "Rusty &lt;Bar&gt; &amp; &#34;Grill&#34;"
	banner := strings.Index(html, `<section class="op-tenant" aria-label="Tenant">`)
	if banner < 0 || !strings.Contains(html[banner:], esc) || !strings.Contains(html, "<title>Plaques — "+esc+" — Taptime operator</title>") {
		t.Errorf("a named tenant's screen does not carry the escaped name in the banner and the title:\n%s", html)
	}
	if strings.Contains(html, "<Bar>") {
		t.Error("the tenant's name was written unescaped")
	}
	// Through the surface's render path: the refusal is a 500 with no page.
	g := newRig(t)
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	operator.RenderForTest(g.surface, w, r, operatorpages.TenantScreen("Plaques", operatorpages.TenantName{}, fixtureTabs, operatorpages.TabPlaques))
	if w.Code != http.StatusInternalServerError || strings.Contains(w.Body.String(), "<html") {
		t.Errorf("a refused tenant screen through render = %d %q", w.Code, w.Body.String())
	}
}

// TestOperatorScreens_EveryActionAndLinkIsAMountedRoute: on the 50 renders screens()
// makes (the "Every" of the name is these 49), each form action and link is a relative
// path of a route the surface mounts (operatorRoutes; a tenant overview's, a tenant's
// plaques', a tenant's billing, a tenant's VAT and a tenant's two suspension paths are their {id}
// routes', a holding's members' and a membership's removal paths their holding routes') -- so none
// of the 49 links to the platform-wide /operator/billing ADR 0020 §4 once named -- and the count of
// absolute URLs in their action, href and src attributes is zero. CONTROL: the console links the
// tenant list, the holdings (M11 API-1a) and the audit log (OP-14), a list row links its overview,
// the overview links the tenant's plaques (OP-13), its billing (OP-12) and its VAT number (OP-16),
// the plaques, the billing and the VAT screen link back to the overview, the billing's pager and
// the VAT screen's form post to their screens (the VAT number VIES does not take draws no form), an
// audit row links the overview of the tenant it names and the audit log's filter and pager post to
// it; the holdings' create form posts to the list, each holding's add form to its members, a live
// membership's Remove button to its removal (an ended one has none), a membership links its
// business's overview, and the pager links the list's next and previous pages; and (OP-15 C) the
// active overview's one suspension form posts to the tenant's suspend path and a suspended
// overview's one to its reinstate path. Since M13-01 the controls that a link IS there read
// the page from <main on, because the operator nav and the tenant sub-nav before it link the console, the tenants
// and a tenant's four screens on every signed-in page; and the CONTROL adds the nav's five
// sections (on home, a signed-in problem page, a one-tenant page and the holdings) and the
// overview's sub-nav's four paths, which the walk then requires to be mounted routes. The nav
// and the sub-nav add no form: every form count above is unchanged.
func TestOperatorScreens_EveryActionAndLinkIsAMountedRoute(t *testing.T) {
	attr := regexp.MustCompile(`\s(action|href|src)="([^"]*)"`)
	absolute := 0
	all := screens(t)
	// A link the page itself is meant to carry is looked for inside <main (M13-01): the nav and
	// the tenant sub-nav before it link the console, the tenants and a tenant's four screens on
	// every signed-in page, and must not stand in for it. Every count and every absence is read
	// on the WHOLE page: a form or a link the shell gained would be one too many there.
	inMain := func(render string) string {
		h := all[render]
		at := strings.Index(h, "<main")
		if at < 0 {
			t.Fatalf("PREMISE: %s has no <main", render)
		}
		return h[at:]
	}
	if !strings.Contains(inMain("home"), `href="/operator/tenants"`) ||
		!strings.Contains(inMain("tenants, a page"), `href="/operator/tenants/10000000-0000-4000-8000-000000000001"`) ||
		!strings.Contains(inMain("tenant overview"), `href="/operator/tenants/10000000-0000-4000-8000-000000000001/plaques"`) ||
		!strings.Contains(inMain("tenant plaques"), `href="/operator/tenants/10000000-0000-4000-8000-000000000001"`) {
		t.Fatal("CONTROL: the console does not link the tenants, a list row its overview, the overview its plaques or the plaques the overview")
	}
	if !strings.Contains(inMain("tenant overview"), `href="/operator/tenants/10000000-0000-4000-8000-000000000001/billing"`) ||
		!strings.Contains(inMain("tenant billing"), `href="/operator/tenants/10000000-0000-4000-8000-000000000001"`) ||
		strings.Count(all["tenant billing, page 3"], `<form method="post" action="/operator/tenants/10000000-0000-4000-8000-000000000001/billing">`) != 2 {
		t.Fatal("CONTROL: the overview does not link the billing, the billing does not link the overview, or its pager does not post to it")
	}
	if !strings.Contains(inMain("tenant overview"), `href="/operator/tenants/10000000-0000-4000-8000-000000000001/vat"`) ||
		!strings.Contains(inMain("tenant VAT"), `href="/operator/tenants/10000000-0000-4000-8000-000000000001"`) ||
		strings.Count(all["tenant VAT"], `<form method="post" action="/operator/tenants/10000000-0000-4000-8000-000000000001/vat"`) != 1 ||
		strings.Contains(all["tenant VAT, odd number"], `action="/operator/tenants/10000000-0000-4000-8000-000000000001/vat"`) {
		t.Fatal("CONTROL: the overview does not link the VAT screen, the VAT screen does not link the overview, its form does not post to it, or the number VIES does not take still has the form")
	}
	if strings.Count(all["tenant overview"], `<form method="post" action="/operator/tenants/10000000-0000-4000-8000-000000000001/integration" class=`) != 1 ||
		strings.Count(all["tenant overview"], `<form method="post" action="/operator/tenants/10000000-0000-4000-8000-000000000001/integration/close" class=`) != 1 ||
		strings.Count(all["tenant overview, unnamed"], `action="/operator/tenants/10000000-0000-4000-8000-000000000001/integration"`) != 1 ||
		strings.Contains(all["tenant overview, unnamed"], `/integration/close"`) {
		t.Fatal("CONTROL: the overview's integration API forms are not where they should be (open: both; closed: the open form alone)")
	}
	rmsForm := func(render, tail string) int {
		return strings.Count(all[render], `<form method="post" action="/operator/tenants/10000000-0000-4000-8000-000000000001`+tail+`" class=`)
	}
	if rmsForm("tenant overview", "/rms/feed/close") != 1 || rmsForm("tenant overview", "/rms") != 0 || rmsForm("tenant overview", "/rms/clear") != 0 ||
		rmsForm("tenant overview, unnamed", "/rms") != 1 || rmsForm("tenant overview, unnamed", "/rms/feed") != 0 ||
		rmsForm("tenant overview, suspended", "/rms/feed") != 1 || rmsForm("tenant overview, suspended", "/rms/clear") != 1 ||
		rmsForm("tenant overview, suspended", "/rms/feed/close") != 0 {
		t.Fatal("CONTROL: the overview's RMS forms are not where they should be (feed open: close it; not connected: mark; connected, feed closed: open the feed, clear)")
	}
	if !strings.Contains(inMain("home"), `<a href="/operator/holdings" class="op-link">Holdings</a>`) ||
		strings.Count(all["holdings"], `<form method="post" action="/operator/holdings" class=`) != 1 ||
		strings.Count(all["holdings"], `<form method="post" action="/operator/holdings/60000000-0000-4000-8000-000000000001/members"`) != 1 ||
		strings.Count(all["holdings"], `<form method="post" action="/operator/holdings/60000000-0000-4000-8000-000000000002/members"`) != 1 ||
		strings.Count(all["holdings"], `action="/operator/holdings/60000000-0000-4000-8000-000000000001/members/`) != 1 ||
		!strings.Contains(inMain("holdings"), `<form method="post" action="/operator/holdings/60000000-0000-4000-8000-000000000001/members/10000000-0000-4000-8000-000000000001/remove">`) ||
		!strings.Contains(inMain("holdings"), `href="/operator/tenants/10000000-0000-4000-8000-000000000002"`) ||
		!strings.Contains(inMain("holdings"), `href="/operator/holdings?page=2"`) ||
		!strings.Contains(inMain("holdings, past the end"), `href="/operator/holdings?page=2"`) {
		t.Fatal("CONTROL: the console does not link the holdings, or the holdings' forms, membership links and pager are not where they should be")
	}
	if strings.Count(all["tenant overview"], `<form method="post" action="/operator/tenants/10000000-0000-4000-8000-000000000001/suspend"`) != 1 ||
		strings.Contains(all["tenant overview"], `/reinstate"`) ||
		strings.Count(all["tenant overview, suspended"], `<form method="post" action="/operator/tenants/10000000-0000-4000-8000-000000000001/reinstate"`) != 1 ||
		strings.Contains(all["tenant overview, suspended"], `/suspend"`) {
		t.Fatal("CONTROL: the active overview's one form does not post to its suspend path, or the suspended one's to its reinstate path")
	}
	if !strings.Contains(inMain("home"), `<a href="/operator/audit" class="op-link">Audit log</a>`) ||
		!strings.Contains(inMain("audit log"), `href="/operator/tenants/10000000-0000-4000-8000-000000000001"`) ||
		strings.Count(all["audit log, filtered"], `<form method="post" action="/operator/audit"`) != 3 {
		t.Fatal("CONTROL: the console does not link the audit log, an audit row does not link its tenant, or the filter and the pager do not post to the log")
	}
	// The nav (M13-01): its five sections on every signed-in page, the tenant's four screens in
	// a one-tenant page's sub-nav -- the loop below then requires each to be a mounted route.
	for _, render := range []string{"home", "problem, signed in", "tenant VAT", "holdings"} {
		for _, p := range operatorNavHrefs {
			if !strings.Contains(all[render], `<a href="`+p+`" class="op-nav-item"`) {
				t.Fatalf("CONTROL: %s's nav does not link %s", render, p)
			}
		}
	}
	for _, p := range []string{fixtureTabs.Overview, fixtureTabs.Plaques, fixtureTabs.Billing, fixtureTabs.VAT} {
		if !strings.Contains(all["tenant overview"], `<a href="`+p+`" class="op-subnav-item"`) {
			t.Fatalf("CONTROL: the overview's sub-nav does not link %s", p)
		}
	}
	for name, html := range all {
		for _, m := range attr.FindAllStringSubmatch(html, -1) {
			v := m[2]
			if !strings.HasPrefix(v, "/") || strings.HasPrefix(v, "//") || strings.Contains(v, "://") {
				absolute++
				t.Errorf("%s: %s=%q is not a same-origin path", name, m[1], v)
				continue
			}
			if strings.HasPrefix(v, "/static/") {
				continue
			}
			if !mountedPath(v) {
				t.Errorf("%s: %s=%q is not a route the operator surface mounts", name, m[1], v)
			}
		}
	}
	if absolute != 0 {
		t.Fatalf("%d absolute URL(s) on the operator screens", absolute)
	}
}

// relLum is WCAG 2.1's relative luminance of an sRGB colour.
func relLum(c [3]float64) float64 {
	lin := func(v float64) float64 {
		v /= 255
		if v <= 0.03928 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(c[0]) + 0.7152*lin(c[1]) + 0.0722*lin(c[2])
}

func contrast(a, b [3]float64) float64 {
	la, lb := relLum(a), relLum(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// TestOperatorChrome_TheColouredTextClearsAA recomputes the two coloured texts the
// operator bar draws on ink -- paper (the lockup, the sign-out control) and saffron (the
// OPERATOR half of the lockup, the control on hover) -- from tailwind.config.js's
// palette, against AA's 4.5:1 for normal text (the lockup is 14px bold, NOT large text).
// CONTROL: black on white is 21:1.
func TestOperatorChrome_TheColouredTextClearsAA(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "tailwind.config.js"))
	if err != nil {
		t.Fatal(err)
	}
	hex := func(token string) [3]float64 {
		m := regexp.MustCompile(`'?` + regexp.QuoteMeta(token) + `'?:\s*'#([0-9A-Fa-f]{6})'`).FindSubmatch(b)
		if m == nil {
			t.Fatalf("tailwind.config.js has no %s", token)
		}
		var c [3]float64
		for i := 0; i < 3; i++ {
			v, err := strconv.ParseUint(string(m[1][2*i:2*i+2]), 16, 8)
			if err != nil {
				t.Fatal(err)
			}
			c[i] = float64(v)
		}
		return c
	}
	if got := contrast([3]float64{0, 0, 0}, [3]float64{255, 255, 255}); got < 20.9 || got > 21.1 {
		t.Fatalf("CONTROL: black on white = %.2f:1", got)
	}
	ink := hex("ink")
	for _, tok := range []string{"paper", "saffron"} {
		if got := contrast(hex(tok), ink); got < 4.5 {
			t.Errorf("%s on ink = %.2f:1, want at least 4.5:1", tok, got)
		} else {
			t.Logf("%s on ink = %.2f:1", tok, got)
		}
	}
	// The operator nav and the tenant sub-nav (M13-01), from input.css's op-nav-item,
	// op-nav-label and op-subnav-item rules: an inactive phone label, and the desktop's
	// "Platform" label, are ink at 70 % on the nav's paper; the
	// tablet's and the desktop's labels are ink on paper; the current desktop item is ink on
	// ink at 5 % over paper; a sub-nav tab is ink on the banner's saffron-lite -- and, should the
	// banner's ground ever be dropped, on paper. Alpha blended in sRGB, as the browser paints.
	over := func(fg [3]float64, alpha float64, bg [3]float64) [3]float64 {
		var c [3]float64
		for i := range c {
			c[i] = alpha*fg[i] + (1-alpha)*bg[i]
		}
		return c
	}
	paper := hex("paper")
	for _, c := range []struct {
		what   string
		fg, bg [3]float64
	}{
		{"the nav's inactive phone label and its Platform label, ink/70 on paper", over(ink, 0.7, paper), paper},
		{"the nav's label, ink on paper", ink, paper},
		{"the nav's current item, ink on ink/5 over paper", ink, over(ink, 0.05, paper)},
		{"the sub-nav's tab, ink on saffron-lite", ink, hex("saffron-lite")},
		{"the sub-nav's tab, ink on paper", ink, paper},
	} {
		if got := contrast(c.fg, c.bg); got < 4.5 {
			t.Errorf("%s = %.2f:1, want at least 4.5:1", c.what, got)
		} else {
			t.Logf("%s = %.2f:1", c.what, got)
		}
	}
	css, err := os.ReadFile(filepath.Join("..", "..", "..", "web", "static", "css", "input.css"))
	if err != nil {
		t.Fatal(err)
	}
	// PREMISE: the tones above are the ones the rules apply.
	for class, tones := range map[string][]string{
		"op-nav-item":    {"text-ink/70", "md:text-ink", "aria-[current=true]:text-ink", "desk:aria-[current=true]:bg-ink/5"},
		"op-nav":         {"bg-paper"},
		"op-nav-label":   {"text-ink/70"},
		"op-subnav-item": {"text-ink"},
		"op-tenant":      {"bg-saffron-lite", "text-ink"},
	} {
		m := regexp.MustCompile(`(?m)^\s*\.` + class + `\s*\{\s*@apply ([^;]+);`).FindSubmatch(css)
		if m == nil {
			t.Fatalf("PREMISE: input.css has no .%s rule", class)
		}
		for _, tone := range tones {
			if !slices.Contains(strings.Fields(string(m[1])), tone) {
				t.Errorf("PREMISE: .%s does not apply %s", class, tone)
			}
		}
		for _, f := range strings.Fields(string(m[1])) {
			if (strings.Contains(f, "text-") || strings.Contains(f, "bg-")) && !slices.Contains(tones, f) &&
				!strings.HasPrefix(f, "hover:") && !regexp.MustCompile(`text-(\[|xs|sm|base|lg|xl)`).MatchString(f) {
				t.Errorf(".%s applies %s, a tone this test does not compute", class, f)
			}
		}
	}
}

// TestFormValue_PrintsNoValue measures the redacting holder of form credentials
// (form.go) on the paths a mistaken print takes: the fmt verbs this test names, both
// slog formats, and encoding/json via MarshalText. CONTROL: the plain value is found by
// the same search.
func TestFormValue_PrintsNoValue(t *testing.T) {
	const plain = "FAKEformValueFAKE"
	v := operator.FormValueForTest(plain)
	var out bytes.Buffer
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%X", "%d", "%p", "%T"} {
		fmt.Fprintf(&out, verb+"\n", v)
		fmt.Fprintf(&out, verb+"\n", struct{ F any }{v})
		fmt.Fprintf(&out, verb+"\n", &v)
	}
	slog.New(slog.NewTextHandler(&out, nil)).Info("x", "v", v)
	slog.New(slog.NewJSONHandler(&out, nil)).Info("x", "v", v)
	if strings.Contains(out.String(), plain) {
		t.Fatalf("a formValue printed its value:\n%s", out.String())
	}
	var control bytes.Buffer
	control.WriteString(plain)
	if !strings.Contains(control.String(), plain) {
		t.Fatal("CONTROL FAILED")
	}
}

// TestHostGate_AnOperatorHostThatIsACustomerHostServesOnlyTheOperator measures, in-process and
// with a hand-built Config, an operator host set to another host the ingress routes to this
// Service (www.taptime.mt). In-process the operator side wins on that host -- the operator
// surface answers there and the customer route driven (/admin) is the router's 404; the cost is
// that host's customer pages. The canonical customer host keeps /admin. (Since T71 config.Load
// refuses this operator host -- www.taptime.mt is a redirect host -- and a Config built by Load
// carries RedirectHosts, which this one does not: the row measures the two-way gate alone.)
func TestHostGate_AnOperatorHostThatIsACustomerHostServesOnlyTheOperator(t *testing.T) {
	const collide = "www.taptime.mt"
	if !slices.Contains(ingressHosts(t), collide) {
		t.Fatalf("PREMISE: %s is not an ingress host any more; pick one that is", collide)
	}
	g := newRig(t)
	s, err := operator.New(g.auth, g.store, g.store, g.store, g.store, g.store, g.store, g.store, g.store, g.apps, noDeletions{}, testSecrets, g.vies, g.texts, nil, collide,
		opBase, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	h := httpx.NewRouter(&config.Config{OperatorHost: collide, BaseURL: opBase}, nil, customer{}, s)
	serveOn := func(host, path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "http://"+host+path, nil)
		r.Host = host
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := serveOn(collide, "/admin"); w.Code != http.StatusNotFound {
		t.Errorf("GET /admin on the colliding host = %d, want 404", w.Code)
	}
	if w := serveOn(collide, "/operator/login"); w.Code != http.StatusOK {
		t.Errorf("GET /operator/login on the colliding host = %d, want the operator sign-in", w.Code)
	}
	if w := serveOn(custHost, "/admin"); w.Code != http.StatusOK || w.Body.String() != "customer" {
		t.Errorf("CONTROL: GET /admin on the canonical host = %d", w.Code)
	}
	if w := serveOn(custHost, "/operator/login"); w.Code != http.StatusNotFound {
		t.Errorf("GET /operator/login on the canonical host = %d, want 404", w.Code)
	}
}

// TestHostGate_TheUnavailableSurfaceKeepsItsAnswerOnEveryHost: OP-7's unavailable state
// is unchanged by OP-8 on the paths it answers -- /operator is its designed 503 on the
// operator host AND on the customer host (the operator half of the gate is the
// configured surface's) -- while the customer half, which needs the configured host,
// answers the customer route driven on the operator host with 404.
func TestHostGate_TheUnavailableSurfaceKeepsItsAnswerOnEveryHost(t *testing.T) {
	h := httpx.NewRouter(&config.Config{OperatorHost: opHost, BaseURL: opBase}, nil, customer{}, operator.Unavailable())
	for _, c := range []struct {
		host, path string
		want       int
	}{
		{opHost, "/operator", 503}, {opHost, "/operator/login", 503}, {custHost, "/operator", 503},
		{custHost, "/operator/login", 503}, {opHost, "/admin", 404}, {custHost, "/admin", 200},
	} {
		r := httptest.NewRequest(http.MethodGet, "http://"+c.host+c.path, nil)
		r.Host = c.host
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != c.want {
			t.Errorf("GET %s on %s with the surface unavailable = %d, want %d", c.path, c.host, w.Code, c.want)
		}
		if c.want == 503 && !strings.Contains(w.Body.String(), "unavailable:") {
			t.Errorf("GET %s on %s: not the unavailable body", c.path, c.host)
		}
	}
}

// TestSurface_TheScreensOfLaterTasksAreNotMounted: ADR 0020 §4's platform-wide billing
// screen, /operator/billing, is not this phase's (the orchestrator's K12-1 (a): OP-12's B
// phase mounts one tenant's billing months under /operator/tenants/{id}/billing); the
// surface does not register it, so it answers the router's OWN 404 on the operator host --
// the bytes of a path no feature registered, not a page of the surface (a mounted route's
// 404, a tenant's "no such id" page, is HTML) -- and no screen links to it
// (TestOperatorScreens_EveryActionAndLinkIsAMountedRoute). (OP-10 took /operator/legal off
// this list, OP-11 the tenant list and overview, OP-13 the tenant's plaques under
// /operator/tenants/{id}/plaques, OP-14 /operator/audit and OP-12's B phase the tenant's
// billing under /operator/tenants/{id}/billing: they are mounted, with the definers 00027,
// 00029, 00030, 00031 and 00032 added; OP-16's B phase mounts the tenant's VAT number under
// /operator/tenants/{id}/vat, 00034's two. ADR 0020 §4's earlier spelling /operator/plaques
// stays unmounted and stays here; so do the audit log's paths below it -- it has one page,
// posted to, and no per-tenant view (the orchestrator's K14-5: no tenant filter in v1) --
// and the billing screen's -- it has five pages, posted to, and no per-month path or export
// (K12-4, K12-5) -- each the router's own 404; and the VAT screen's -- it has one page and one
// form, and no platform-wide VAT list or per-check path -- likewise; and the holdings' (M11
// API-1a) -- one list with forms, and no page per holding, no GET on a membership and no holding
// path under a tenant -- likewise. OP-15's C phase mounts two POSTs under /operator/tenants/{id} --
// suspend and reinstate -- and no platform-wide list of suspensions, no suspension screen of its
// own and nothing below either path.)
func TestSurface_TheScreensOfLaterTasksAreNotMounted(t *testing.T) {
	g := newRig(t)
	live := g.signIn(g.active())
	want := g.get("/operator/no-such-screen", live)
	if want.Code != http.StatusNotFound || strings.Contains(want.Body.String(), "<html") {
		t.Fatalf("PREMISE: an unregistered path = %d %q, want the router's plain 404", want.Code, want.Body.String())
	}
	for _, p := range []string{"/operator/billing", "/operator/plaques", "/operator/audit/", "/operator/audit/x",
		"/operator/tenants/" + uuidString(t) + "/billing/", "/operator/tenants/" + uuidString(t) + "/billing/2026-09",
		"/operator/tenants/" + uuidString(t) + "/billing.csv", "/operator/tenants/" + uuidString(t) + "/audit",
		"/operator/vat", "/operator/tenants/" + uuidString(t) + "/vat/", "/operator/tenants/" + uuidString(t) + "/vat/check",
		"/operator/holdings/", "/operator/holdings/" + uuidString(t), "/operator/holdings/" + uuidString(t) + "/members/" + uuidString(t),
		"/operator/holdings/" + uuidString(t) + "/members/" + uuidString(t) + "/remove/", "/operator/tenants/" + uuidString(t) + "/holding",
		"/operator/holding",
		"/operator/suspensions", "/operator/tenants/" + uuidString(t) + "/suspension", "/operator/tenants/" + uuidString(t) + "/suspend/",
		"/operator/tenants/" + uuidString(t) + "/reinstate/"} {
		if w := g.get(p, live); w.Code != http.StatusNotFound || w.Body.String() != want.Body.String() {
			t.Errorf("GET %s = %d %q, want the router's own 404", p, w.Code, w.Body.String())
		}
	}
}

func uuidString(t *testing.T) string {
	t.Helper()
	b := randBytes(t, 16)
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// TestSessionGate_ABudgetPerSession: the session gate's own budget (100 requests per
// session per window -- OP-11 had re-derived it to 200 while a read charged it twice;
// OP-13 phase B moved the read's second unit to the read budget and re-derived it by
// requests) refuses the 101st console request of ONE session with 429, and another
// operator session afterwards still renders (CONTROL). The requests come from distinct
// addresses so the flood budget is not what refuses.
func TestSessionGate_ABudgetPerSession(t *testing.T) {
	g := newRig(t)
	a, b := g.signIn(g.active()), g.signIn(g.active())
	var w *httptest.ResponseRecorder
	for i := 0; i < 101; i++ {
		w = g.do(req{method: http.MethodGet, host: opHost, path: "/operator", cookies: []*http.Cookie{a},
			remote: fmt.Sprintf("198.18.%d.%d:1", i/200, i%200+1), header: map[string]string{"Sec-Fetch-Site": "same-origin"}})
		if i < 100 && w.Code != http.StatusOK {
			t.Fatalf("request %d of one session = %d, want 200", i+1, w.Code)
		}
	}
	if w.Code != http.StatusTooManyRequests || !strings.Contains(g.logs.String(), "operator session budget reached") {
		t.Fatalf("the 101st request of one session = %d, want 429 and the budget's WARN line", w.Code)
	}
	// The budget is charged AFTER the predicate: all 101 requests ran op_touch_session,
	// the refused one included (surface.go's sessionLimit comment).
	if n := g.store.count("TouchOperatorSession"); n != 101 {
		t.Errorf("%d session predicate call(s) for 101 requests, want 101 -- the budget does not bound the predicate", n)
	}
	if w := g.get("/operator", b); w.Code != http.StatusOK {
		t.Fatalf("CONTROL: another session = %d, want 200", w.Code)
	}
}

// TestSignIn_TheCodeStepClearsTheChallenge: the challenge is a bearer value for further
// code attempts (operatorauth's challenge is not single-use), so the response that
// issues the session also expires the challenge cookie.
func TestSignIn_TheCodeStepClearsTheChallenge(t *testing.T) {
	g := newRig(t)
	f := g.active()
	w := g.post("/operator/login", url.Values{"email": {f.email}, "password": {f.password}})
	ch := cookie(w, operatorauth.ChallengeCookieName)
	if ch == nil || ch.MaxAge <= 0 || !ch.Secure || !ch.HttpOnly || ch.SameSite != http.SameSiteStrictMode || ch.Path != "/" || ch.Domain != "" {
		t.Fatalf("the challenge cookie as set: %+v", ch != nil)
	}
	w = g.post("/operator/login/totp", url.Values{"code": {totpAt(f.key, g.now)}}, ch)
	sc, cleared := cookie(w, operatorauth.SessionCookieName), cookie(w, operatorauth.ChallengeCookieName)
	if sc == nil || cleared == nil || cleared.MaxAge >= 0 || cleared.Value != "" {
		t.Fatalf("the code step: session %v, challenge cleared %v", sc != nil, cleared != nil && cleared.MaxAge < 0)
	}
}

// TestSignIn_ReadsTheBodyNeverTheQuery: credentials put in the query string (where the
// ingress logs them) are not credentials here -- the right address and password in the
// query, an empty body, is a refused sign-in. CONTROL: the same values in the body sign in.
func TestSignIn_ReadsTheBodyNeverTheQuery(t *testing.T) {
	g := newRig(t)
	f := g.active()
	q := "/operator/login?email=" + url.QueryEscape(f.email) + "&password=" + url.QueryEscape(f.password)
	if w := g.post(q, url.Values{}); w.Code != http.StatusUnauthorized || cookie(w, operatorauth.ChallengeCookieName) != nil {
		t.Errorf("credentials in the query string = %d, challenge %v; want a refusal", w.Code, cookie(w, operatorauth.ChallengeCookieName) != nil)
	}
	if w := g.post("/operator/login", url.Values{"email": {f.email}, "password": {f.password}}); w.Code != http.StatusSeeOther {
		t.Fatalf("CONTROL: the same credentials in the body = %d", w.Code)
	}
}

// TestEscapes_CookieNamesDuplicatesExpiryAndOddMethods drives four escape shapes the
// gates above do not name:
//
//   - a live session token under the cookie name in another case (`__host-…`, which a
//     sibling host could set with a Domain attribute where a browser applies the prefix
//     rule case-sensitively) is not read: net/http matches cookie names exactly;
//   - two session cookies in one header: net/http hands the FIRST to the gate -- junk
//     first is the sign-in redirect, live first renders (that the junk-first response
//     also clears the cookie is sessionGate's code, read, and the 5th-round security
//     audit's measurement; this test checks the status only);
//   - a challenge past its five minutes is the sign-in again, and the challenge cookie is
//     cleared (the code is not checked: no store call for the account);
//   - a method chi does not know answers the router's 405 on a customer host for an
//     operator path and for an unknown path alike -- no difference to learn from.
func TestEscapes_CookieNamesDuplicatesExpiryAndOddMethods(t *testing.T) {
	g := newRig(t)
	f := g.active()
	live := g.signIn(f)
	if w := g.get("/operator", &http.Cookie{Name: strings.ToLower(operatorauth.SessionCookieName), Value: live.Value}); w.Code != http.StatusSeeOther {
		t.Errorf("a live token under the lower-case name = %d, want 303 (not read)", w.Code)
	}
	junk := &http.Cookie{Name: operatorauth.SessionCookieName, Value: strings.Repeat("J", 43)}
	if w := g.get("/operator", junk, live); w.Code != http.StatusSeeOther {
		t.Errorf("junk then live = %d, want 303 (the first is read)", w.Code)
	}
	if w := g.get("/operator", live, junk); w.Code != http.StatusOK {
		t.Errorf("live then junk = %d, want 200 (the first is read)", w.Code)
	}
	ch := cookie(g.post("/operator/login", url.Values{"email": {f.email}, "password": {f.password}}), operatorauth.ChallengeCookieName)
	g.now = g.now.Add(6 * time.Minute)
	n := g.store.count("OperatorByID")
	w := g.post("/operator/login/totp", url.Values{"code": {totpAt(f.key, g.now)}}, ch)
	if c := cookie(w, operatorauth.ChallengeCookieName); w.Code != http.StatusUnauthorized || c == nil || c.MaxAge >= 0 ||
		!strings.Contains(w.Body.String(), "That sign-in step expired") || g.store.count("OperatorByID") != n {
		t.Errorf("an expired challenge = %d, cleared %v, account lookups %d", w.Code, c != nil && c.MaxAge < 0, g.store.count("OperatorByID")-n)
	}
	a := g.do(req{method: "FOO", host: custHost, path: "/operator/login"})
	b := g.do(req{method: "FOO", host: custHost, path: "/no-such-route"})
	if a.Code != b.Code || a.Body.String() != b.Body.String() {
		t.Errorf("an unknown method: operator path %d %q, unknown path %d %q", a.Code, a.Body.String(), b.Code, b.Body.String())
	}
}
