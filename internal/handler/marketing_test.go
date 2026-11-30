package handler

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"go/scanner"
	"go/token"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/apiguide"
	"github.com/atknatk/tappa/internal/domain/ledger"
	"github.com/atknatk/tappa/internal/domain/legal"
	"github.com/atknatk/tappa/internal/domain/tap"
	"github.com/atknatk/tappa/internal/httpx"
	"github.com/atknatk/tappa/internal/liveqr"
	"github.com/atknatk/tappa/internal/store"
	"github.com/atknatk/tappa/web/templates/components"
	"github.com/atknatk/tappa/web/templates/layout"
	"github.com/atknatk/tappa/web/templates/pages"
)

// The PUBLIC surface's tests (M7-01).
//
// 🔴 WHAT THESE ARE FOR IS NOT THE USUAL THING. Nothing on this surface can lose a
// record or leak a tenant's rows — it holds no database and no cookie codec. What a
// marketing page CAN do, and what this repository has repeatedly shipped, is state
// a guarantee the product does not keep. So most of what follows measures COPY
// against CODE: the price against the migration that charges it, the free months
// against the function that grants them, the cookie table against the constants
// that write the cookies, and every link against the router that has to serve it.
//
// Every scanner below has a negative control. A regexp that matched nothing would
// leave the whole file green over a page full of invented claims, and the failure
// would look exactly like success.

// marketingRouter is the surface as it is actually served: the real router, with
// the real global middleware, and no panel or tap feature mounted.
//
// cfg is nil on purpose. httpx.NewRouter tolerates it (it reads only
// TrustedProxies), and passing nil is the strongest available statement that this
// feature reads no configuration — if it ever starts to, this stops compiling or
// starts panicking rather than quietly picking up a default.
// marketingRouter is the REAL router with the public surface on it.
//
// ✅ IT MOUNTS THE SIGN-UP WIZARD AS WELL AS OF M7-02, and that is what keeps
// TestMarketing_EveryInternalLinkResolves meaningful rather than merely green: the
// landing page's "Start free" button now points at signupPath, and a router without
// the wizard would answer 404 there. M7-01's card named this as one of the two
// things M7-02 owed ("rotayı mount etmek ve handler.Marketing.signupHref'i
// doldurmak"), and the link test is the mechanism that would have caught either half
// being skipped.
//
// The provisioner is a stub because NOTHING ON THE MARKETING SURFACE POSTS. These
// tests drive GETs; the wizard's own behaviour is driven in signup_test.go against
// the same real handler.
func marketingRouter(t *testing.T) http.Handler {
	t.Helper()
	// 🔴 NIL TEXTS, WHICH IS THE STATE THE PRODUCT SHIPS IN AND THE STATE EVERY
	// ASSERTION IN THIS FILE IS ABOUT (M7-06). Nothing has been published, so all four
	// legal pages render their skeleton and their "not in force" block — exactly what
	// M7-01 built and what these tests were written against. A helper that quietly
	// pre-published four documents would have silently deleted the skeleton coverage.
	// The published case has its own router below.
	return marketingRouterWithTexts(t, nil)
}

// marketingRouterWithTexts is marketingRouter with a legal-document snapshot.
func marketingRouterWithTexts(t *testing.T, texts legalReader) http.Handler {
	t.Helper()
	return marketingRouterFor(t, texts, "")
}

// marketingRouterFor is the marketing router with a legal-document snapshot and an API
// host (TAPPA_API_HOST, "" for none).
func marketingRouterFor(t *testing.T, texts legalReader, apiHost string) http.Handler {
	t.Helper()
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	wizard, err := NewSignup(&fakeProvisioner{}, newFakeSignupClaims(), nil, nil, signupTestConfig(), log)
	if err != nil {
		t.Fatalf("NewSignup: %v", err)
	}
	return httpx.NewRouter(nil, nil, NewMarketing(texts, log, apiHost, testBaseURL), wizard)
}

// marketingRouterWithBusinessDeletion is marketingRouter with TAPPA_BUSINESS_DELETION on (M16-55).
func marketingRouterWithBusinessDeletion(t *testing.T) http.Handler {
	t.Helper()
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	wizard, err := NewSignup(&fakeProvisioner{}, newFakeSignupClaims(), nil, nil, signupTestConfig(), log)
	if err != nil {
		t.Fatalf("NewSignup: %v", err)
	}
	m := NewMarketing(nil, log, "", testBaseURL)
	m.ServeBusinessDeletion(true)
	return httpx.NewRouter(nil, nil, m, wizard)
}

// TestCookieNotice_TheBusinessDeletionRowIsBehindTheFlag (M16-55, review F3): /legal/cookies lists
// tappa_account_deletion only with TAPPA_BUSINESS_DELETION on -- the owner form, and so its cookie, does not
// exist otherwise -- and changes nothing else.
func TestCookieNotice_TheBusinessDeletionRowIsBehindTheFlag(t *testing.T) {
	off := mustFetchMarketing(t, marketingRouter(t), cookieNoticePath)
	on := mustFetchMarketing(t, marketingRouterWithBusinessDeletion(t), cookieNoticePath)
	if strings.Contains(off, accountDeletionCookieName) {
		t.Error("the flag off: /legal/cookies lists the business deletion step cookie")
	}
	if !strings.Contains(on, accountDeletionCookieName) {
		t.Error("the flag on: /legal/cookies does not list the business deletion step cookie")
	}
	if len(cookieNoticeFor(false)) != len(cookieNotice())-1 || len(cookieNoticeFor(true)) != len(cookieNotice()) {
		t.Errorf("cookieNoticeFor drops %d row(s) off and %d on, want 1 and 0",
			len(cookieNotice())-len(cookieNoticeFor(false)), len(cookieNotice())-len(cookieNoticeFor(true)))
	}
}

// testAPIHost is the API host the structural scans run with besides none.
const testAPIHost = "api.example.test"

// structuralConfigs are the two configurations the public surface's STRUCTURAL scans
// run under (DOCS-1, low round): without an API host, as dev and every other test, and
// with one, as production -- where the integration guide's pages carry the one absolute
// href on the surface, the OpenAPI download on the API host. openAPI is that href, the
// constructor's own openAPIHrefFor(host) and never a string written here, so the
// exemption cannot widen to a host the constructor does not draw.
//
// shareImages is the other absolute URL the surface draws (LP-13): each page's og:image,
// on the configured origin. Both routers are built with testBaseURL, so both carry them.
// UNLIKE openAPI IT IS NOT THE CONSTRUCTOR'S OUTPUT: it is testBaseURL (an origin
// already) and each file pages.ShareImageFiles names, so a constructor that drew the
// image on any other host -- however it computed it -- is not exempted and goes red.
type structuralConfig struct {
	name        string
	r           http.Handler
	openAPI     string
	shareImages []string
}

func structuralConfigs(t *testing.T) []structuralConfig {
	t.Helper()
	share := shareImageURLs(expectedShareImages(testBaseURL))
	return []structuralConfig{
		{"no API host", marketingRouter(t), "", share},
		{"API host " + testAPIHost, marketingRouterFor(t, nil, testAPIHost), openAPIHrefFor(testAPIHost), share},
	}
}

// expectedShareImages is each share image's URL on origin, written from the file names
// alone -- what the constructor must draw, not what it does.
func expectedShareImages(origin string) pages.ShareImages {
	out := pages.ShareImageFiles
	v := reflect.ValueOf(&out).Elem()
	for i := 0; i < v.NumField(); i++ {
		v.Field(i).SetString(origin + "/static/" + v.Field(i).String())
	}
	return out
}

// shareImageURLs is every non-empty URL of imgs, each once.
func shareImageURLs(imgs pages.ShareImages) []string {
	v := reflect.ValueOf(imgs)
	seen := map[string]bool{}
	var out []string
	for i := 0; i < v.NumField(); i++ {
		if u := v.Field(i).String(); u != "" && !seen[u] {
			seen[u] = true
			out = append(out, u)
		}
	}
	return out
}

// withoutShareImages blanks the og:image lines that name exactly one of urls -- the whole
// meta element as the head writes it, so the same URL in any other attribute or element
// (a link, a script, a twitter:image, a second og:image on another host) is left for the
// scanner -- and reports how many it blanked.
func withoutShareImages(body string, urls []string) (string, int) {
	n := 0
	for _, u := range urls {
		tag := `<meta property="og:image" content="` + u + `">`
		n += strings.Count(body, tag)
		body = strings.ReplaceAll(body, tag, `<meta property="og:image" content="">`)
	}
	return body, n
}

// withoutCreditHref blanks the operator company's credit (layout.CreditURL, 2026-10-23)
// where it is written as exactly that href -- the head's <link rel="author"> and the
// footer's "Built by" anchor -- and reports how many it blanked. Any other attribute, a
// path below the site, or another host stays in front of the scanner.
func withoutCreditHref(body string) (string, int) {
	credit := `href="` + layout.CreditURL + `"`
	return strings.ReplaceAll(body, credit, `href=""`), strings.Count(body, credit)
}

// signupScreenLink is the "Check your inbox" screen's on-screen link (M14-17, ADR 0031 §5.10): only
// on a development or sandbox installation that sends no e-mail, as the invitation's `panel` mode
// does -- the registration's confirmation on this installation's OWN origin (TAPPA_BASE_URL), which a
// reader follows and the page never loads. The test driver is such an installation.
var signupScreenLink = regexp.MustCompile(`href="` + regexp.QuoteMeta(testBaseURL+pages.SignupConfirmPath) + `\?t=[A-Za-z0-9_-]+"`)

// withoutSignupScreenLink is body with every signupScreenLink anchor href emptied, and how many it held.
func withoutSignupScreenLink(body string) (string, int) {
	return signupScreenLink.ReplaceAllString(body, `href=""`), len(signupScreenLink.FindAllString(body, -1))
}

// marketingURLs is every URL this feature serves, derived from the same tables the
// chrome and Mount both read: the landing, the public site's own pages
// (pages.PublicPages, LP-06) and the four legal documents.
//
// THE PUBLIC 404 IS NOT ON THIS LIST, OR ON publicSurfaceURLs (LP-12): the scans over them
// ask for a 200. It goes through the same scanners -- the policy, no third party, every
// link resolving, the footer's red lines, one <h1>, the .lp root, the copy rules -- in
// TestPublicNotFound_IsTheChromeAndOneSentence. A new shared scanner added over these
// lists is added there too.
func marketingURLs() []string {
	out := []string{"/"}
	out = append(out, publicPagePaths()...)
	for _, p := range pages.LegalPages {
		out = append(out, p.Path)
	}
	return out
}

// publicPagePaths is the path of every row of pages.PublicPages, in order.
func publicPagePaths() []string {
	var out []string
	for _, p := range pages.PublicPages {
		out = append(out, p.Path)
	}
	return out
}

// siteURLs is the landing and the public site's own pages, the ones whose content is
// drawn in the public site's own classes. The legal documents, the guide and sign-up
// draw the same chrome around bodies of their own since LP-11 (chromeOnlyURLs).
func siteURLs() []string {
	return append([]string{"/"}, publicPagePaths()...)
}

// publicSurfaceURLs is marketingURLs plus the integration guide's two pages (M11
// DOCS-1). The guide is served by this surface, so the STRUCTURAL properties -- the
// same bytes for every visitor, cacheable, the policy, HEAD, no third party, every link
// resolving, nothing written -- are measured on it too. The COPY rules (no unmeasured
// claim, no capability word, the demo dialog) stay on marketingURLs: the guide is a
// technical contract, and "there is no order guarantee" is a denial a marketing-claim
// scanner reads as a promise.
func publicSurfaceURLs() []string {
	return append(marketingURLs(), pages.APIGuidePath, pages.APIGuideTRPath)
}

// fetchMarketing performs one GET against the real router.
func fetchMarketing(t *testing.T, r http.Handler, url string, decorate func(*http.Request)) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, url, nil)
	if decorate != nil {
		decorate(req)
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

// mustFetchMarketing is fetchMarketing with the status asserted, since a 404 body
// would satisfy most of the scans below by being empty.
func mustFetchMarketing(t *testing.T, r http.Handler, url string) string {
	t.Helper()
	rec := fetchMarketing(t, r, url, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d, want 200", url, rec.Code)
	}
	return rec.Body.String()
}

// repoFile reads a file from the repository root.
func repoFile(t *testing.T, parts ...string) string {
	t.Helper()
	p := filepath.Join(append([]string{"..", ".."}, parts...)...)
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("reading %s: %v", p, err)
	}
	return string(raw)
}

// --- the shape of the feature ----------------------------------------------

// TestMarketing_HandlerHoldsNoStatefulDependency is the reflection half of the
// argument on the Marketing type: the panel's protections do not apply here, and
// what replaces them is that there is nothing to protect.
//
// 🔴 IT ASSERTS THE FIELD SET RATHER THAN A BEHAVIOUR, on purpose. A test that
// drove the handlers and observed no query would pass on a handler that holds a
// pool and simply did not use it on the path the test took. A type with no pool
// FIELD cannot make a query on any path, and adding one is what this goes red on.
func TestMarketing_HandlerHoldsNoStatefulDependency(t *testing.T) {
	t.Parallel()
	typ := reflect.TypeOf(Marketing{})
	// Only these two kinds may appear: a plain string (a path this feature links
	// to) and the logger. Anything else -- a pool, a manager, a limiter, a cookie
	// codec -- is a capability this surface argued it does not have.
	//
	// ⚠️ []string USED TO BE ON THIS LIST AND NOTHING ON THE TYPE NEEDED IT. It was
	// pre-approval for a field nobody had asked for, in the one test whose entire
	// purpose is that a dependency must arrive with its own argument. Removed: if a
	// slice is ever genuinely needed here, adding it to this list is the argument.
	allowed := map[string]bool{
		"string":       true,
		"*slog.Logger": true,
		// 🔴 handler.legalReader, ADDED BY M7-06, AND THIS LINE IS THE ARGUMENT THE
		// COMMENT ABOVE DEMANDS. The four legal documents are published from the panel
		// into legal_documents (migration 00020) and this surface has to render them,
		// so it needs SOMETHING. What it was given is an interface with one method that
		// takes no context.Context and returns no error, reading an in-memory snapshot;
		// TestLegalReader_CannotReachTheDatabase asserts that signature, which is what
		// keeps "it touches no pool" true and therefore keeps the rate-limit reasoning
		// on this type intact. A *db.DB here would have retired that argument and put an
		// unmetered, unauthenticated path onto the pool check-in shares.
		"handler.legalReader": true,
		// 🔴 apiguide.Guide, ADDED BY M11 DOCS-1, AND THIS IS ITS ARGUMENT: the integration
		// guide's pages have to serve the converted Markdown, and converting it per request
		// would put goldmark on the unmetered path. So the conversion runs once, in
		// NewMarketing, and the type keeps the RESULT -- a value, not a dependency. That is
		// checked rather than named: plainData below walks the type and refuses any pointer,
		// interface, func, map or channel inside it, so a Guide that grew a capability would
		// go red here even though its name stayed on this list.
		"apiguide.Guide": true,
		// 🔴 pages.PricingFigures, ADDED BY LP-06, AND THIS IS ITS ARGUMENT: the pricing
		// page prints what four team sizes cost and a drawn frozen month, each the published
		// price times a headcount in integer cents. Computing them per request would be
		// harmless arithmetic, but the landing's example is computed once in NewMarketing
		// and the two pages must print the same figures from the same place -- so the
		// result is kept, as exampleMonthly's is. A value, not a dependency: plainData
		// below refuses it the day it holds anything but strings and numbers.
		"pages.PricingFigures": true,
		// 🔴 pages.SecurityFigures AND pages.SecurityText, ADDED BY LP-07, AND THIS IS THEIR
		// ARGUMENT: the security page prints numbers read from the product (the guardrail
		// count from the list itself, the window from policy.DefaultParams) and sentences
		// built from them. Both are computed once in NewMarketing and kept as the result,
		// as the pricing figures are. Values, not dependencies: plainData below refuses
		// either the day it holds anything but strings, numbers and slices of them.
		"pages.SecurityFigures": true,
		"pages.SecurityText":    true,
		// 🔴 pages.ProductFigures AND pages.ProductText, ADDED BY LP-08, AND THIS IS THEIR
		// ARGUMENT: the product tour prints the debounce window and the webhook header (the
		// security page's own figures, so the two pages cannot disagree) and sentences built
		// from them, computed once in NewMarketing and kept as the result. Values, not
		// dependencies: plainData below refuses either the day it holds anything but
		// strings, numbers, booleans and slices of them.
		"pages.ProductFigures": true,
		"pages.ProductText":    true,
		// 🔴 pages.ShareImages, ADDED BY LP-13, AND THIS IS ITS ARGUMENT: every public page
		// names its share image by a full URL (a crawler has no page address to resolve a
		// path against), and whether the embedded tree carries each file is fixed when the
		// binary is built -- so the URLs are resolved once in NewMarketing, as the demo
		// video's are, and the type keeps the result. Nine strings, a value rather than a
		// dependency: plainData below refuses it the day it holds anything else.
		"pages.ShareImages": true,
		// 🔴 handler.appViewCookie, ADDED BY M16-54, AND THIS IS ITS ARGUMENT: a legal page
		// opened by the native app (?client=app) sets the app's view cookie, so the app's view
		// survives a page whose URL lost the flag (ADR 0051 §2.6, the 2026-11-28 note). It is
		// not a codec: one bool (the Secure decision, made once in NewMarketing), a constant
		// value "1", no secret, no identity, read by render code only. plainData below refuses
		// it the day it holds anything else.
		"handler.appViewCookie": true,
		// 🔴 bool, ADDED BY M16-55 (businessDeletion), AND THIS IS ITS ARGUMENT: TAPPA_BUSINESS_DELETION,
		// set once by cmd/tappa (ServeBusinessDeletion), decides only whether /legal/cookies draws the
		// owner form's step cookie row. A configuration value, not a dependency: it reaches no database,
		// cookie or audit sink.
		"bool": true,
	}
	for _, v := range []any{pages.SecurityFigures{}, pages.SecurityText{}, pages.ProductFigures{}, pages.ProductText{}, pages.ShareImages{}, appViewCookie{}} {
		if g := reflect.TypeOf(v); !plainData(g) {
			t.Errorf("%v holds something other than strings, numbers and slices of them", g)
		}
	}
	if g := reflect.TypeOf(apiguide.Guide{}); !plainData(g) {
		t.Errorf("apiguide.Guide holds something other than strings, numbers and slices of them: %v", g)
	}
	if g := reflect.TypeOf(pages.PricingFigures{}); !plainData(g) {
		t.Errorf("pages.PricingFigures holds something other than strings, numbers and slices of them: %v", g)
	}
	if typ.NumField() == 0 {
		t.Fatal("handler.Marketing has no fields at all; this test would pass over anything")
	}
	for i := 0; i < typ.NumField(); i++ {
		f := typ.Field(i)
		if !allowed[f.Type.String()] {
			t.Errorf("handler.Marketing.%s is a %s.\n"+
				"This surface has no identity, so none of the panel's protections apply to "+
				"it; what stands in for them is that the type cannot reach a database, a "+
				"cookie or an audit sink because it has no field to reach one through. A "+
				"dependency here has to come with its own argument -- see the comment on "+
				"the type, and the rate-limit reasoning that depends on this being true.",
				f.Name, f.Type)
		}
	}
}

// plainData reports whether t is made of strings, numbers, booleans, and structs, slices
// and arrays of those only: data, with nothing in it that can reach anything.
func plainData(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.String, reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Float32, reflect.Float64:
		return true
	case reflect.Slice, reflect.Array:
		return plainData(t.Elem())
	case reflect.Struct:
		for i := 0; i < t.NumField(); i++ {
			if !plainData(t.Field(i).Type) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

// TestMarketing_TheSameBytesForEveryVisitor is the PREMISE of the cacheable
// response, measured rather than asserted in a comment.
//
// The panel sends Cache-Control: no-store because its bodies carry an operator's
// name and a synchronizer token. This surface sends `public` instead, and that is
// only safe if nothing in a body belongs to one visitor. So the same URLs are
// driven with different cookies, different client addresses and different
// forwarding headers, and the bodies must be byte-identical.
func TestMarketing_TheSameBytesForEveryVisitor(t *testing.T) {
	t.Parallel()
	r := marketingRouter(t)
	for _, url := range publicSurfaceURLs() {
		plain := fetchMarketing(t, r, url, nil)
		loaded := fetchMarketing(t, r, url, func(req *http.Request) {
			req.AddCookie(&http.Cookie{Name: adminauthCookieNameForTest, Value: "not-a-real-token"})
			req.AddCookie(&http.Cookie{Name: "tappa_session", Value: "also-not-real"})
			req.Header.Set("X-Forwarded-For", "203.0.113.9")
			req.Header.Set("Accept-Language", "mt-MT")
			req.RemoteAddr = "198.51.100.4:44444"
		})
		if plain.Code != http.StatusOK || loaded.Code != http.StatusOK {
			t.Fatalf("GET %s = %d and %d, want 200 twice", url, plain.Code, loaded.Code)
		}
		if plain.Body.String() != loaded.Body.String() {
			t.Errorf("GET %s answers different bytes to two visitors. The Cache-Control on "+
				"this surface is `public`, which is only correct while nothing in a body "+
				"belongs to one caller. Either the difference is a mistake, or this page "+
				"must stop being publicly cacheable.", url)
		}
	}
}

// adminauthCookieNameForTest is a literal on purpose: the point of the test above
// is to send cookies the surface has no business reading, so it must not be tied
// to the constant the product uses.
const adminauthCookieNameForTest = "tappa_admin_session"

// TestMarketing_IsCacheableAndCarriesNoPanelHeaders is the Cache-Control decision.
//
// ⚠️ THE PANEL'S HEADER BLOCK WAS NOT COPIED WHOLE, and this is the half of that
// decision a test can hold. Cache-Control: no-store belongs to a surface that
// renders somebody's name; bringing it here would have cost every visitor a full
// render on every view for no protection at all.
func TestMarketing_IsCacheableAndCarriesNoPanelHeaders(t *testing.T) {
	t.Parallel()
	r := marketingRouter(t)
	for _, url := range publicSurfaceURLs() {
		rec := fetchMarketing(t, r, url, nil)
		if got := rec.Header().Get("Cache-Control"); got != marketingCacheControl {
			t.Errorf("GET %s Cache-Control = %q, want %q", url, got, marketingCacheControl)
		}
		if strings.Contains(rec.Header().Get("Cache-Control"), "no-store") {
			t.Errorf("GET %s sends no-store. That is the PANEL's header and it is here by "+
				"copying rather than by argument: a page with nothing per-visitor in it "+
				"gains nothing from being uncacheable.", url)
		}
		if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("GET %s X-Content-Type-Options = %q, want nosniff", url, got)
		}
		if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/html") {
			t.Errorf("GET %s Content-Type = %q, want text/html", url, got)
		}
	}
}

// TestMarketing_PolicyNamesWhatThePageLoadsAndNothingElse checks the policy
// DIRECTIVE BY DIRECTIVE rather than comparing it with the panel's.
//
// 🔴 COMPARING THE TWO STRINGS WOULD BE THE WRONG TEST even though they are equal
// today. It would turn a widening of the PANEL's policy into a silent widening of
// the public one, and it would make an intentional divergence look like a
// regression. What is actually required of this surface is that every directive is
// justified by something the page loads, and that nothing it does not load is
// named.
//
// 🔴 THE LANDING PAGE IS THE ONE EXCEPTION AND IT IS HELD TO EXACTLY ONE
// WIDENING (2026-09-14). / loads ONE self-hosted script (the user's design
// rotates the ticket in the hero), so its header is the marketing policy plus
// `script-src 'self'` — and, only in a build that carries the demo recording, the
// media directives TestLandingDemo_PolicyNamesMediaOnlyWhenTheBuildCarriesTheDemo
// holds. Nothing else on the surface — the four legal pages, the wizard's first
// screen — carries a script-src, because nothing else carries a script.
func TestMarketing_PolicyNamesWhatThePageLoadsAndNothingElse(t *testing.T) {
	t.Parallel()
	want := map[string]string{
		"default-src":     "'none'",
		"style-src":       "'self'",
		"font-src":        "'self'",
		"form-action":     "'self'",
		"base-uri":        "'none'",
		"frame-ancestors": "'none'",
	}
	directives := func(policy string) map[string]string {
		got := map[string]string{}
		for _, d := range strings.Split(policy, ";") {
			fields := strings.Fields(strings.TrimSpace(d))
			if len(fields) == 0 {
				continue
			}
			got[fields[0]] = strings.Join(fields[1:], " ")
		}
		return got
	}
	got := directives(marketingCSP)
	for name, value := range want {
		if got[name] != value {
			t.Errorf("marketingCSP %s = %q, want %q", name, got[name], value)
		}
	}
	for name := range got {
		if _, ok := want[name]; !ok {
			t.Errorf("marketingCSP names %s, which nothing on this surface loads. A directive "+
				"added for something that is not there makes the next addition a silent "+
				"inheritance instead of a visible edit.", name)
		}
	}

	// THE LEGAL PAGES AND THE WIZARD'S FIRST SCREEN AGREE WITH IT, and render
	// nothing the policy would refuse.
	r := marketingRouter(t)
	plain := []string{}
	for _, url := range publicSurfaceURLs() {
		if url != "/" {
			plain = append(plain, url)
		}
	}
	plain = append(plain, signupPath)
	for _, url := range plain {
		rec := fetchMarketing(t, r, url, nil)
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s = %d, want 200", url, rec.Code)
			continue
		}
		header := rec.Header().Get("Content-Security-Policy")
		if _, ok := directives(header)["script-src"]; ok {
			t.Errorf("GET %s policy = %q names script-src; only / carries a script", url, header)
		}
		if header != marketingCSP && header != signupCSP {
			t.Errorf("GET %s policy = %q, want the marketing policy", url, header)
		}
		body := strings.ToLower(rec.Body.String())
		for _, forbidden := range []string{"<script", "<img", "<iframe", "<object", "<embed"} {
			if strings.Contains(body, forbidden) {
				t.Errorf("GET %s renders %s, which the policy does not permit. Either the "+
					"element goes or the directive it needs has to be argued for.", url, forbidden)
			}
		}
	}

	// AND / CARRIES THE MARKETING POLICY PLUS script-src 'self' AND NOTHING ELSE
	// (media-src / img-src aside, which the demo test holds to the build).
	rec := fetchMarketing(t, r, "/", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / = %d, want 200", rec.Code)
	}
	landing := directives(rec.Header().Get("Content-Security-Policy"))
	for name, value := range want {
		if landing[name] != value {
			t.Errorf("GET / policy %s = %q, want the marketing policy's %q", name, landing[name], value)
		}
	}
	if landing["script-src"] != "'self'" {
		t.Errorf("GET / policy script-src = %q, want 'self': the page loads one self-hosted "+
			"script and may load nothing wider", landing["script-src"])
	}
	for name := range landing {
		switch name {
		case "script-src", "media-src", "img-src":
			continue
		}
		if _, ok := want[name]; !ok {
			t.Errorf("GET / policy names %s, which nothing on the page loads", name)
		}
	}
	body := rec.Body.String()
	lower := strings.ToLower(body)
	if n := strings.Count(lower, "<script"); n != 1 {
		t.Errorf("GET / renders %d <script> element(s); the policy was widened for exactly one", n)
	}
	if !strings.Contains(body, `<script src="/static/js/landing.js"`) {
		t.Error("GET / does not load /static/js/landing.js as its one script; 'self' was granted for it")
	}
	if strings.Contains(lower, "<script>") {
		t.Error("GET / carries an inline <script>, which script-src 'self' refuses and this test refuses first")
	}
	for _, forbidden := range []string{"<iframe", "<object", "<embed"} {
		if strings.Contains(lower, forbidden) {
			t.Errorf("GET / renders %s, which the policy does not permit", forbidden)
		}
	}
	if _, ok := landing["img-src"]; !ok && strings.Contains(lower, "<img") {
		t.Error("GET / renders <img> and names no img-src, so the image cannot load")
	}
}

// TestMarketing_AnswersHeadWithNoBodyAndTheSameHeaders.
//
// 🔴 IT DRIVES A REAL SERVER, NOT A RECORDER, AND THAT IS THE WHOLE POINT OF THE
// TEST. httptest.ResponseRecorder does not implement the body suppression that
// net/http performs for a HEAD response, so the same assertion written against a
// recorder would report a body on the wire that a real client never receives — it
// would look like a defect that is not there, or hide one that is.
//
// WHY HEAD AT ALL: measured before it was added — HEAD / answered 405 with
// Allow: GET, as every chi r.Get route in this product does. Crawlers, uptime
// monitors and link checkers HEAD the site root before they GET it, and this is the
// first surface in the product any of them reaches.
func TestMarketing_AnswersHeadWithNoBodyAndTheSameHeaders(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(marketingRouter(t))
	defer srv.Close()

	for _, path := range publicSurfaceURLs() {
		get, err := srv.Client().Get(srv.URL + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		body, _ := io.ReadAll(get.Body)
		_ = get.Body.Close()

		req, err := http.NewRequestWithContext(t.Context(), http.MethodHead, srv.URL+path, nil)
		if err != nil {
			t.Fatalf("building HEAD %s: %v", path, err)
		}
		head, err := srv.Client().Do(req)
		if err != nil {
			t.Fatalf("HEAD %s: %v", path, err)
		}
		hb, _ := io.ReadAll(head.Body)
		_ = head.Body.Close()

		if head.StatusCode != http.StatusOK {
			t.Errorf("HEAD %s = %d, want 200. It was 405 before M7-01 mounted the method, "+
				"which is what a link checker sees first.", path, head.StatusCode)
			continue
		}
		if len(hb) != 0 {
			t.Errorf("HEAD %s returned %d body bytes; a HEAD response carries none", path, len(hb))
		}
		if len(body) == 0 {
			t.Errorf("GET %s returned an empty body, so this comparison is vacuous", path)
		}
		// THE HEADERS A CACHE AND A CRAWLER ACT ON MUST MATCH, or HEAD becomes a
		// second, quieter answer that disagrees with the real one.
		for _, h := range []string{"Content-Type", "Cache-Control", "Content-Security-Policy", "X-Content-Type-Options"} {
			if g, hd := get.Header.Get(h), head.Header.Get(h); g != hd {
				t.Errorf("%s: GET sends %s=%q and HEAD sends %q", path, h, g, hd)
			}
		}
	}
}

// failingWriter is a ResponseWriter whose Write fails with a chosen error, which
// is how the two branches of render's error handling are driven without a real
// socket. A cancelled request against httptest does not necessarily fail a write,
// so triggering the branch directly is the only way to measure which severity it
// takes.
type failingWriter struct {
	http.ResponseWriter
	err error
}

func (f failingWriter) Write([]byte) (int, error) { return 0, f.err }

// TestMarketing_AVisitorLeavingIsNotAnError.
//
// 🔴 A SECURITY AUDIT MEASURED THIS AS AN UNBUDGETED WRITE INTO THE PROCESS LOG:
// 200 cancelled page loads produced 200 ERROR lines, where 2000 equivalent attempts
// against /activate produced 1, because that flow has a budget whose stated job is
// to bound the log. This surface has no budget by design, so the fix is at the
// source.
//
// ⚠️ AND THE REASON IS NOT THE ATTACK. An ordinary visitor on a slow connection who
// navigates away mid-render produces the identical line. It was never a report of a
// fault, and filing it at the severity reserved for faults is how a real render
// failure stops being findable.
func TestMarketing_AVisitorLeavingIsNotAnError(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		err       error
		wantLevel slog.Level
	}{
		{"a visitor who navigated away", context.Canceled, slog.LevelDebug},
		{"a wrapped cancellation", fmt.Errorf("writing the page: %w", context.Canceled), slog.LevelDebug},
		{"a genuine failure this server caused", errors.New("template blew up"), slog.LevelError},
	} {
		var buf bytes.Buffer
		m := NewMarketing(nil, slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})), "", "")
		rec := httptest.NewRecorder()
		m.render(failingWriter{ResponseWriter: rec, err: tc.err},
			httptest.NewRequest(http.MethodGet, "/", nil), pages.Landing(pages.LandingView{}))

		out := buf.String()
		gotError := strings.Contains(out, "level=ERROR")
		wantError := tc.wantLevel == slog.LevelError
		if gotError != wantError {
			t.Errorf("%s: logged at ERROR = %v, want %v.\nGot: %s", tc.name, gotError, wantError, out)
		}
		// NEITHER BRANCH IS SILENT. §7 forbids swallowing; what changed is severity.
		if strings.TrimSpace(out) == "" {
			t.Errorf("%s: nothing was logged at all. A failed render must never be "+
				"swallowed — the distinction being made here is severity, not silence.", tc.name)
		}
	}
}

// --- nothing leaves this origin ---------------------------------------------

// externalReference matches a reference to somewhere that is not this origin: an
// absolute URL in any attribute or stylesheet function, and a protocol-relative
// one. mailto: and tel: are NOT matched -- they open a mail client rather than
// making a request. Since ADR 0033 a PUBLISHED legal text can carry them, and http(s)
// anchors too: those are links the operator typed and a reader follows, never a
// resource the page loads, and the public suite's fake texts carry none, so this scan
// still sees only what the product itself renders.
var externalReference = regexp.MustCompile(
	`(?i)(?:href|src|srcset|action|data|poster|content)\s*=\s*["']\s*(?:[a-z][a-z0-9+.-]*:)?//|` +
		`url\(\s*["']?\s*(?:[a-z][a-z0-9+.-]*:)?//|` +
		`@import\s+["']?\s*(?:[a-z][a-z0-9+.-]*:)?//|` +
		`rel\s*=\s*["'](?:preconnect|dns-prefetch|prefetch|preload|prerender)`)

// TestMarketing_ReachesNoThirdParty is the GDPR criterion on the M7-01 card,
// measured rather than reasoned about: the fonts have been self-hosted since M5-04
// (web/static/fonts, declared in input.css against our own origin), and this task's
// obligation was to not break that and to prove it.
//
// It scans for ANY absolute or protocol-relative reference, not just for a list of
// known font hosts: a page that contacts a third party is a page that hands that
// party the visitor's address, and which party it is does not change the answer.
//
// ⚠️ THE ONE EXEMPTION, BY CONSTRUCTION (DOCS-1): with an API host configured, as in
// production, the integration guide's pages link the OpenAPI document on that host --
// a link a reader follows, to this product's own API host, not a resource the page
// loads. It is admitted only as the exact anchor href openAPIHrefFor(host) returns
// (the adminLoginPath pattern below), and its count is pinned: it is drawn on the
// guide's two pages, nowhere else.
//
// ⚠️ AND THE SECOND, SHAPED THE SAME WAY (LP-13): each page's og:image is a full URL,
// because a crawler reading a pasted link has no page address to resolve a path
// against. It names this product's own configured origin (TAPPA_BASE_URL) and a file
// under /static/og, and the visitor's browser never loads it -- a preview is drawn by
// whatever the link is pasted into. It is admitted only as the whole og:image element
// with exactly the URL shareImagesFor resolves (withoutShareImages), and its count is
// pinned: once on every page of the surface and once on the wizard's first screen.
// TestShareImageExemption_IsNarrow is its control.
//
// ⚠️ AND THE OPERATOR COMPANY'S CREDIT (2026-10-23, user request): layout.CreditURL,
// once as the footer's "Built by" anchor and once as the head's <link rel="author">.
// Neither is a request -- an anchor is followed by a reader and a browser fetches no
// rel="author" link -- so the cookie notice's "no third party is contacted" holds. It is
// admitted only as that constant's exact href and its count is pinned: exactly two on
// every page of the public surface, the public 404 and every sign-up screen
// (withoutCreditHref). TestCreditExemption_IsNarrow is its control.
//
// ⚠️ AND THE SIGN-UP SCREEN LINK (M14-17, beside LP-11 since the merge of main into M14):
// on a development or sandbox installation that sends no e-mail, "Check your inbox" shows
// the registration's confirmation link -- on this installation's OWN origin
// (TAPPA_BASE_URL + /admin/signup/confirm?t=...), followed by a reader, never loaded by the
// page; production never draws it. It is admitted only in that shape (withoutSignupScreenLink)
// and its count is pinned: once on the sent screen, on no other sign-up screen.
// TestSignupScreenLinkExemption_IsNarrow is its control.
//
// The three exemptions on the public surface do not overlap: the share exemption admits a
// whole og:image element, the credit one exact href, the screen link one href of one shape
// (and the OpenAPI link above is the guide's, by its own exact href).
func TestMarketing_ReachesNoThirdParty(t *testing.T) {
	t.Parallel()
	for _, c := range structuralConfigs(t) {
		exempted := 0
		if len(c.shareImages) != 9 {
			t.Fatalf("%s: the constructor resolved %d share image(s), want 9 -- the share exemption "+
				"below would be measuring nothing", c.name, len(c.shareImages))
		}
		for _, url := range publicSurfaceURLs() {
			body := mustFetchMarketing(t, c.r, url)
			body, shared := withoutShareImages(body, c.shareImages)
			if shared != 1 {
				t.Errorf("%s: GET %s carries %d share image(s) on the configured origin, want 1", c.name, url, shared)
			}
			body, credits := withoutCreditHref(body)
			if credits != 2 {
				t.Errorf("%s: GET %s carries the credit href %d time(s), want 2 (the head's "+
					"rel=\"author\" and the footer's \"Built by\")", c.name, url, credits)
			}
			if c.openAPI != "" {
				exempt := `href="` + c.openAPI + `"`
				exempted += strings.Count(body, exempt)
				body = strings.ReplaceAll(body, exempt, `href=""`)
			}
			if hit := externalReference.FindString(body); hit != "" {
				t.Errorf("%s: GET %s reaches outside this origin: %q.\n"+
					"Every asset this product serves is embedded in the binary and served from "+
					"/static -- the brand faces included, since M5-04. A runtime request to a "+
					"third party hands that party the visitor's address and the page they were "+
					"reading.", c.name, url, hit)
			}
		}
		// The sign-up wizard is served beside these pages and draws the same chrome
		// (LP-11); its screens are rendered by the wizard's own driver.
		sharedScreens := 0
		for name, body := range signupSurfaceScreens(t) {
			body, shared := withoutShareImages(body, c.shareImages)
			sharedScreens += shared
			body, credits := withoutCreditHref(body)
			if credits != 2 {
				t.Errorf("%s: the sign-up %s screen carries the credit href %d time(s), want 2", c.name, name, credits)
			}
			// THE THIRD EXEMPTION (M14-17, brought beside LP-11 by the merge of main into M14): the sent
			// screen's on-screen link, on this installation's own origin, once, and on no other screen.
			body, links := withoutSignupScreenLink(body)
			if want := map[bool]int{true: 1, false: 0}[name == "sent"]; links != want {
				t.Errorf("%s: the sign-up %s screen carries the on-screen confirmation link %d time(s), want %d", c.name, name, links, want)
			}
			if hit := externalReference.FindString(body); hit != "" {
				t.Errorf("%s: the sign-up %s screen reaches outside this origin: %q", c.name, name, hit)
			}
		}
		// The wizard's share card is on its first screen only (Signup.Business).
		if sharedScreens != 1 {
			t.Errorf("%s: the sign-up screens carry %d share image(s), want 1 (the first step's)", c.name, sharedScreens)
		}
		// Anti-vacuity for the production half: the exemption is used, on the guide's two
		// pages (the download link, at least once each), so the API-host router is really
		// the configuration it names.
		if c.openAPI != "" && exempted < 2 {
			t.Errorf("%s: the OpenAPI link was exempted %d time(s), want at least one per guide page", c.name, exempted)
		}
	}

	// AND THE STYLESHEET THE PAGES LOAD. The scan above cannot see a url() inside
	// app.css, which is where an @font-face pointing at a CDN would live.
	css := repoFile(t, "web", "static", "css", "input.css")
	if hit := externalReference.FindString(css); hit != "" {
		t.Errorf("input.css reaches outside this origin: %q. The six woff2 files are in "+
			"web/static/fonts with their sources, sizes and sha256 sums recorded beside "+
			"them; an @font-face with a remote url() is the red line those files exist "+
			"to keep.", hit)
	}

	// 🔴 AND EVERY OTHER TEMPLATE IN THE PRODUCT, BECAUSE THE SENTENCE ON
	// /legal/cookies SPEAKS PRODUCT-WIDE: "every stylesheet, typeface and script
	// THIS PRODUCT loads is served from this domain". That is true today — htmx is
	// vendored into web/static/vendor with its version and sha256, and the tap
	// page's script is ours — but until this loop the net only covered the five
	// MARKETING bodies. An audit named the consequence exactly: a CDN <script>
	// added to the transactions section would falsify a LEGAL PAGE with nothing
	// going red.
	//
	// THE CLAIM WAS WIDENED RATHER THAN THE SENTENCE NARROWED, which was the choice
	// offered and is the right way round for a legal disclosure: the promise is the
	// one worth keeping, so the net is made to cover it.
	//
	// It reads the .templ SOURCES rather than rendering every screen, and that is
	// what makes it affordable — the panel and tap screens need a database, a
	// session and a tenant to render, and a net that only covers the screens a test
	// can cheaply drive is the net that missed this. Measured before it was added:
	// zero absolute or protocol-relative references across every template, and zero
	// bare URLs in their comments, so it starts clean rather than with exemptions.
	templates := 0
	err := filepath.Walk(filepath.Join("..", "..", "web", "templates"), func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() || !strings.HasSuffix(p, ".templ") {
			return nil
		}
		raw, e := os.ReadFile(p)
		if e != nil {
			return e
		}
		templates++
		if hit := externalReference.FindString(string(raw)); hit != "" {
			t.Errorf("%s reaches outside this origin: %q.\n"+
				"/legal/cookies tells visitors that every stylesheet, typeface and script "+
				"this product loads is served from this domain. That is a legal disclosure "+
				"about the WHOLE product, so one external reference on any screen makes the "+
				"page wrong — vendor the asset (web/static/vendor, with its source and "+
				"sha256) or change what the page says.", p, hit)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walking the templates: %v", err)
	}
	// ANTI-VACUITY: a walk that read nothing would clear the whole product.
	if templates < 10 {
		t.Fatalf("scanned %d template(s); this product has more, so the product-wide half of "+
			"this test is reading the wrong directory", templates)
	}
	t.Logf("templates scanned for external references: %d", templates)
}

// TestExternalReferenceScanner_CatchesWhatItExistsToCatch is the negative control.
// Without it a broken alternation would leave the test above green over a page
// full of CDN links.
func TestExternalReferenceScanner_CatchesWhatItExistsToCatch(t *testing.T) {
	t.Parallel()
	mustCatch := []string{
		`<link rel="stylesheet" href="https://fonts.googleapis.com/css2?family=X">`,
		`<link rel="stylesheet" href="//fonts.googleapis.com/css2">`,
		`<script src="https://cdn.example.com/a.js"></script>`,
		`<img src="http://tracker.example.net/pixel.gif">`,
		`<link rel="preconnect" href="https://fonts.gstatic.com">`,
		`@font-face { src: url('https://fonts.gstatic.com/s/a.woff2'); }`,
		`@import url("//example.com/x.css");`,
		`<form action="https://evil.example/collect">`,
	}
	for _, s := range mustCatch {
		if externalReference.FindString(s) == "" {
			t.Errorf("the scanner accepted %q, so it would accept it on the landing page too", s)
		}
	}
	mustPass := []string{
		`<link rel="stylesheet" href="/static/css/app.css">`,
		`<a href="/legal/privacy">Privacy</a>`,
		`<a href="#main">Skip to content</a>`,
		`src: url('/static/fonts/space-grotesk-v22-latin-wght.woff2') format('woff2');`,
	}
	for _, s := range mustPass {
		if hit := externalReference.FindString(s); hit != "" {
			t.Errorf("the scanner rejected %q as external (%q); it would fail on our own assets", s, hit)
		}
	}
}

// TestCreditExemption_IsNarrow is the control for the credit exemption
// (withoutCreditHref): it admits the head's and the footer's exact href to
// layout.CreditURL and nothing else -- a path below that site, another host, the same
// URL as a src or as a stylesheet's url() all stay in front of the scanner.
func TestCreditExemption_IsNarrow(t *testing.T) {
	t.Parallel()
	for _, ok := range []string{
		`<link rel="author" href="` + layout.CreditURL + `">`,
		`<a href="` + layout.CreditURL + `" rel="noopener">` + layout.CreditName + `</a>`,
	} {
		if body, n := withoutCreditHref(ok); n != 1 || externalReference.FindString(body) != "" {
			t.Errorf("the exact credit href was not admitted in %q (%d, %q)", ok, n, body)
		}
	}
	for _, planted := range []string{
		`<a href="` + layout.CreditURL + `/x">x</a>`,
		`<a href="` + layout.CreditURL + `.evil.example">x</a>`,
		`<a href="https://evil.example">` + layout.CreditName + `</a>`,
		`<script src="` + layout.CreditURL + `"></script>`,
		`<img src="` + layout.CreditURL + `">`,
		`<meta name="author" content="` + layout.CreditURL + `">`,
		`@import url("` + layout.CreditURL + `");`,
	} {
		body, _ := withoutCreditHref(planted)
		if externalReference.FindString(body) == "" {
			t.Errorf("CONTROL: %q passed the scanner after the exemption", planted)
		}
	}
}

// TestSignupScreenLinkExemption_IsNarrow is the control of the sign-up screen link's exemption: the
// confirmation link on the installation's own origin is admitted, and nothing that only looks like
// it -- another host, another path, a token of another alphabet, a resource the page would load.
func TestSignupScreenLinkExemption_IsNarrow(t *testing.T) {
	t.Parallel()
	link := testBaseURL + pages.SignupConfirmPath + "?t=AbC_d-9"
	if body, n := withoutSignupScreenLink(`<a href="` + link + `" class="x">` + link + `</a>`); n != 1 || externalReference.FindString(body) != "" {
		t.Errorf("the screen link was not admitted (%d, %q)", n, body)
	}
	for _, planted := range []string{
		`<a href="https://evil.example` + pages.SignupConfirmPath + `?t=AbC">x</a>`,
		`<a href="` + testBaseURL + `.evil.example` + pages.SignupConfirmPath + `?t=AbC">x</a>`,
		`<a href="` + testBaseURL + `/admin/signup/other?t=AbC">x</a>`,
		`<a href="` + testBaseURL + pages.SignupConfirmPath + `">x</a>`,
		`<a href="` + testBaseURL + pages.SignupConfirmPath + `?t=AbC&amp;next=https://evil.example">x</a>`,
		`<img src="` + link + `">`,
		`<script src="` + link + `"></script>`,
	} {
		body, _ := withoutSignupScreenLink(planted)
		if externalReference.FindString(body) == "" {
			t.Errorf("CONTROL: %q passed the scanner after the exemption", planted)
		}
	}
}

// --- every link goes somewhere ----------------------------------------------

// The anchor scanner is employees_test.go's hrefRE, reused rather than repeated:
// it matches href only inside an <a>, which is what "a link" means here — the
// stylesheet's <link> is an asset, not a link a visitor follows.
//
// ✅ AND EXCLUDING IT IS NOT A GAP — MEASURED, because "covered somewhere else" is
// the kind of claim this file has had to retract before. There is exactly ONE
// <link> element in the whole product (layout/base.templ, inside documentHead),
// all three shells render that same component — shell, PanelWithScript and
// Marketing — so a marketing page structurally cannot carry a different
// stylesheet href than a panel page, and
// TestPanelStylesheet_IsVendoredAndServedFromOurOwnOrigin already asserts that
// href is present in the EMBEDDED static tree rather than merely prefixed with
// /static (M6-12 phase B, which shipped for exactly this trap: app.css is
// gitignored, so a binary can serve a page whose stylesheet 404s).
// (DOCS-1: documentHead now also writes the integration guide's two
// <link rel="alternate" hreflang> lines, and only on its pages; their hrefs are
// fetched and must answer 200 in TestAPIGuidePages_NameBothTranslationsInTheHead.)
//
// ⚠️ THE RESIDUAL, STATED: a <link> added directly to layout.Marketing, bypassing
// documentHead, would be checked by neither — an EXTERNAL one is caught by
// TestMarketing_ReachesNoThirdParty below, so what could slip is a same-origin
// href pointing at nothing. Nothing renders such a link today.

// TestMarketing_EveryInternalLinkResolves follows every link on the public surface
// against the REAL router.
//
// 🔴 THIS IS THE TEST THE "Start free" BUTTON EXISTS UNDER. The sign-up wizard is
// M7-02 and is not mounted, so the landing page renders a sentence instead of a
// button. That is a copy decision anybody could undo by pasting an href, and this
// is what would catch it: a link to /signup answers 404 today and goes red here.
//
// ⚠️ ONE HREF IS NOT SERVED BY THIS ROUTER AND IS HANDLED SEPARATELY. The panel's
// sign-in page belongs to AdminAuth, which cannot be constructed without a
// database. It is admitted by CONSTANT rather than by string -- the landing view is
// given adminLoginPath, which is the same constant AdminAuth.Mount registers -- and
// the registration itself is asserted below so the constant cannot become a path
// nothing serves.
//
// IT RUNS TWICE (DOCS-1): without an API host and with one, as production. With one,
// the integration guide's pages carry the ONLY absolute href on the public surface --
// the OpenAPI document on the API host, which this router does not serve (the API host
// is its own surface, with its own tests). It is admitted only as openAPIHrefFor(host)'s
// exact output, like adminLoginPath, and only on the guide's two pages: any other
// absolute href, on any page, is red.
//
// 🔴 A LINK WITH A FRAGMENT IS TWO CLAIMS, AND BOTH ARE FOLLOWED (LP-06). From LP-06 the
// header's sections are written "/#how" so they work from every public page, and
// LP-07's "/security#proofs" is the same shape. Handed to the router as written, the
// fragment stays in the path -- httptest.NewRequest("GET", "/#how", nil) asks chi for
// the path "/#how", which answers 404 -- so the fragment is split off: the PATH must
// answer 200, and a non-empty fragment must be the id of an element on THAT page
// (internalLinkProblem). A section renamed without its links going with it is red here
// rather than a link that lands at the top of the page. In-page links ("#main") are not
// followed; the skip link's target is the chrome's own.
func TestMarketing_EveryInternalLinkResolves(t *testing.T) {
	t.Parallel()
	for _, c := range structuralConfigs(t) {
		seen, openAPI := 0, 0
		for _, url := range publicSurfaceURLs() {
			body := mustFetchMarketing(t, c.r, url)
			problems, followed, offSite := pageLinkProblems(t, c, url, body)
			for _, p := range problems {
				t.Errorf("%s: %s", c.name, p)
			}
			seen += followed
			openAPI += offSite
		}
		// ANTI-VACUITY: a page whose links stopped rendering would pass everything above.
		if seen < len(pages.LegalPages)+1 {
			t.Fatalf("%s: followed %d link(s) across the public surface; the footer alone carries %d, "+
				"so this scan is not reading the pages", c.name, seen, len(pages.LegalPages))
		}
		// The production half reached the exemption: the download link, on both guide pages.
		if c.openAPI != "" && openAPI < 2 {
			t.Errorf("%s: the OpenAPI link appeared %d time(s) on the guide pages, want at least one per page", c.name, openAPI)
		}
	}

	// The one href this router does not serve. adminLoginPath is shared at compile
	// time, so the LINK cannot drift from the constant; what could drift is the
	// constant no longer being registered as a route.
	src := repoFile(t, "internal", "handler", "adminlogin.go")
	if !strings.Contains(src, "r.Get(adminLoginPath,") {
		t.Errorf("adminlogin.go no longer registers a GET on adminLoginPath, so the landing " +
			"page's \"Sign in\" link points at a route nothing serves.")
	}
}

// pageLinkProblems follows every link in body, the page served at url under c, and
// says which do not resolve. followed counts the links it checked (the anti-vacuity
// floor's input) and offSite the OpenAPI downloads it admitted on the guide's pages.
// The footer's credit link (layout.CreditURL) is admitted by constant and must appear
// exactly once.
func pageLinkProblems(t *testing.T, c structuralConfig, url, body string) (problems []string, followed, offSite int) {
	t.Helper()
	guidePages := map[string]bool{pages.APIGuidePath: true, pages.APIGuideTRPath: true}
	credits := 0
	for _, m := range hrefRE.FindAllStringSubmatch(body, -1) {
		href := m[1]
		switch {
		case href == "" || strings.HasPrefix(href, "#"):
			continue
		case href == layout.CreditURL:
			// The operator company's credit in the footer (2026-10-23); an external
			// site this router does not serve, admitted by constant and counted below.
			credits++
			continue
		case c.openAPI != "" && href == c.openAPI && guidePages[url]:
			// The API host's document; this router does not serve it.
			offSite++
			continue
		case !strings.HasPrefix(href, "/") || strings.HasPrefix(href, "//"):
			problems = append(problems, fmt.Sprintf("%s links to %q, which is neither an in-page anchor "+
				"nor a path on this site", url, href))
			continue
		case href == adminLoginPath:
			// Served by AdminAuth; see the registration assertion in the caller.
			followed++
			continue
		}
		followed++
		if why := internalLinkProblem(t, c.r, href); why != "" {
			problems = append(problems, fmt.Sprintf("%s links to %s: %s. A dead link on the most public "+
				"URL in the product is a promise the router does not keep.", url, href, why))
		}
	}
	if credits != 1 {
		problems = append(problems, fmt.Sprintf("%s links the operator's company %d time(s), want once (the footer)", url, credits))
	}
	return problems, followed, offSite
}

// internalLinkProblem says why href -- a path on this site, perhaps with a fragment --
// does not resolve on r, or "" when it does: the path answers GET with 200 and, when a
// fragment is named, the page at that path renders an element carrying that id.
func internalLinkProblem(t *testing.T, r http.Handler, href string) string {
	t.Helper()
	path, fragment, _ := strings.Cut(href, "#")
	rec := fetchMarketing(t, r, path, nil)
	if rec.Code != http.StatusOK {
		return fmt.Sprintf("%s answers %d", path, rec.Code)
	}
	if fragment == "" {
		return ""
	}
	for _, m := range idAttrRE.FindAllStringSubmatch(rec.Body.String(), -1) {
		if m[1] == fragment {
			return ""
		}
	}
	return fmt.Sprintf("%s answers 200 and renders no element with id=%q, so the link lands at the top "+
		"of the page instead of the section it names", path, fragment)
}

// TestMarketing_LinkCheckFollowsTheFragmentToItsSection is the control for the
// fragment handling above (LP-06): a link to a section the landing does not have is
// red, a link to a page that is not mounted is red even when the fragment exists on the
// landing, and the header's own "/#how" is green -- each on its own and as a link
// planted on the real landing page.
func TestMarketing_LinkCheckFollowsTheFragmentToItsSection(t *testing.T) {
	t.Parallel()
	c := structuralConfigs(t)[0]
	for _, tc := range []struct {
		href string
		ok   bool
	}{
		{"/#yok", false},
		{"/yok#how", false},
		{"/#how", true},
		{"/#", true},
		{pages.PricingPath + "#billing", true},
		{pages.PricingPath + "#how", false},
	} {
		why := internalLinkProblem(t, c.r, tc.href)
		if (why == "") != tc.ok {
			t.Errorf("CONTROL %s: resolves=%v (%q), want %v", tc.href, why == "", why, tc.ok)
		}
	}
	landing := mustFetchMarketing(t, c.r, "/")
	base, _, _ := pageLinkProblems(t, c, "/", landing)
	if len(base) != 0 {
		t.Fatalf("PREMISE: the landing's own links do not resolve: %v", base)
	}
	for href, red := range map[string]bool{"/#yok": true, "/yok#how": true, "/#how": false} {
		planted := strings.Replace(landing, "</main>", `<a href="`+href+`">x</a></main>`, 1)
		if planted == landing {
			t.Fatal("PREMISE: the landing renders no </main> to plant a link before")
		}
		got, _, _ := pageLinkProblems(t, c, "/", planted)
		if (len(got) > 0) != red {
			t.Errorf("CONTROL: a link to %s planted on the landing: problems %q, want red=%v", href, got, red)
		}
	}
}

// TestMarketing_MountsEveryLegalDocumentAndLinksToIt is Q23's "footer'dan
// erişilebilir", in both directions: a document with a route and no footer link is
// unreachable, and a footer link with no route is a 404.
func TestMarketing_MountsEveryLegalDocumentAndLinksToIt(t *testing.T) {
	t.Parallel()
	if len(pages.LegalPages) != 4 {
		t.Fatalf("pages.LegalPages has %d entries; Q23 names four documents (privacy policy, "+
			"terms of service, company details, cookie notice)", len(pages.LegalPages))
	}
	r := marketingRouter(t)
	landing := mustFetchMarketing(t, r, "/")
	for _, p := range pages.LegalPages {
		if code := fetchMarketing(t, r, p.Path, nil).Code; code != http.StatusOK {
			t.Errorf("GET %s = %d; the footer links to it", p.Path, code)
		}
		if !strings.Contains(landing, `href="`+p.Path+`"`) {
			t.Errorf("the landing page's footer does not link to %s", p.Path)
		}
	}
}

// --- the numbers on the page match the numbers in the product ---------------

var (
	priceDefaultRE = regexp.MustCompile(`price_per_employee_month\s+numeric\(10,\s*2\)\s+NOT NULL\s+DEFAULT\s+([0-9.]+)`)
	freeMonthsRE   = regexp.MustCompile(`p_plan\s*=\s*'founding'\s+THEN\s+interval\s+'(\d+)\s+months?'`)
)

// TestLanding_PriceMatchesTheSchemaItIsCharged.
//
// 🔴 THE PAGE AND THE DATABASE CARRY THE SAME NUMBER IN TWO PLACES AND ONE OF THEM
// IS AN INVOICE. Migration 00016 makes 1.50 the DEFAULT of
// tenants.price_per_employee_month, so it is what a new tenant is created with; the
// landing page publishes the offer. If the two ever disagree, the first invoice
// contradicts the page that sold it, and both halves look right on their own --
// which is why this is a test rather than a comment.
func TestLanding_PriceMatchesTheSchemaItIsCharged(t *testing.T) {
	t.Parallel()
	mig := repoFile(t, "db", "migrations", "00016_add_billing_price_and_periods.sql")
	m := priceDefaultRE.FindStringSubmatch(mig)
	if m == nil {
		t.Fatal("migration 00016 no longer declares a DEFAULT for " +
			"tenants.price_per_employee_month in a shape this test can read. It is the price " +
			"a new tenant is created with; find it and compare it by hand before changing " +
			"this test.")
	}
	schema, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		t.Fatalf("migration 00016's default price %q is not a number", m[1])
	}
	published, err := strconv.ParseFloat(publishedPricePerEmployeeMonth, 64)
	if err != nil {
		t.Fatalf("publishedPricePerEmployeeMonth %q is not a number", publishedPricePerEmployeeMonth)
	}
	if schema != published {
		t.Errorf("the landing page publishes %s per employee per month; migration 00016 "+
			"creates a tenant at %s. One of them is wrong and a customer will find out "+
			"on their first invoice.", publishedPricePerEmployeeMonth, m[1])
	}

	// Both pages that print the price card print it (LP-06: / and /pricing).
	r := marketingRouter(t)
	for _, url := range []string{"/", pages.PricingPath} {
		if !strings.Contains(screenText(t, mustFetchMarketing(t, r, url)), "€"+publishedPricePerEmployeeMonth) {
			t.Errorf("%s does not print the price at all; the price card is required by the M7-01 "+
				"card and by handoff §11", url)
		}
	}
}

// TestLanding_ExampleTeamCostIsThePriceTimesTheHeadcount.
//
// 🔴 THE PRICE CARD'S "A 60-person chain runs on €90/month" IS ARITHMETIC ON THE
// PRICE, and the user's draft carried the ninety as a literal — a second copy of
// the price that nothing compared, beside the one that is compared. The figure is
// now computed in cents by exampleTeamMonthly and rendered from the view; this
// test holds the function to its arithmetic on constructed prices, and holds the
// page to the product of the SCHEMA's price and the headcount.
func TestLanding_ExampleTeamCostIsThePriceTimesTheHeadcount(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		price     string
		headcount int
		want      string
		wantErr   bool
	}{
		{"1.50", 60, "90", false},
		{"1.50", 61, "91.50", false},
		{"2.00", 10, "20", false},
		{"0.99", 3, "2.97", false},
		{"1.5", 60, "", true},   // not <euros>.<cents>
		{"1.505", 60, "", true}, // three decimals is not a price
		{"abc", 60, "", true},
		{"1.50", 0, "", true},
	} {
		got, err := exampleTeamMonthly(tc.price, tc.headcount)
		if (err != nil) != tc.wantErr || got != tc.want {
			t.Errorf("exampleTeamMonthly(%q, %d) = %q, %v; want %q, err=%v", tc.price, tc.headcount, got, err, tc.want, tc.wantErr)
		}
	}

	// The page: the headcount the user chose, times the price migration 00016 charges.
	mig := repoFile(t, "db", "migrations", "00016_add_billing_price_and_periods.sql")
	m := priceDefaultRE.FindStringSubmatch(mig)
	if m == nil {
		t.Fatal("migration 00016 no longer declares a DEFAULT for tenants.price_per_employee_month in a shape this test can read")
	}
	want, err := exampleTeamMonthly(m[1], exampleHeadcount)
	if err != nil {
		t.Fatalf("the schema's price %q cannot be multiplied: %v", m[1], err)
	}
	r := marketingRouter(t)
	sentence := "A " + strconv.Itoa(exampleHeadcount) + "-person chain runs on €" + want + "/month."
	for _, url := range []string{"/", pages.PricingPath} {
		text := screenText(t, mustFetchMarketing(t, r, url))
		if !strings.Contains(text, sentence) {
			t.Errorf("%s: the price card does not say %q; the worked example has come apart from the price", url, sentence)
		}
		if strings.Contains(strings.ToLower(text), "about €") {
			t.Errorf("%s: the price card hedges the example with \"about\"; it is exact arithmetic on the published price", url)
		}
	}

	// THE PRICING PAGE'S TABLE AND DRAWN MONTH (LP-06) are the same arithmetic on the
	// schema's price, in the Billing screen's two-decimal format: each size's row, and the
	// drawn month's price and total.
	text := screenText(t, mustFetchMarketing(t, r, pages.PricingPath))
	if len(pricingExampleSizes) < 2 {
		t.Fatalf("PREMISE: the pricing page prices %d team size(s)", len(pricingExampleSizes))
	}
	cents := func(headcount int) string {
		c, err := monthlyCents(m[1], headcount)
		if err != nil {
			t.Fatalf("the schema's price %q: %v", m[1], err)
		}
		return fmt.Sprintf("€%d.%02d", c/100, c%100)
	}
	for _, n := range pricingExampleSizes {
		row := strconv.Itoa(n) + " people " + cents(n)
		if !strings.Contains(text, row) {
			t.Errorf("the pricing table does not say %q; a row has come apart from the price", row)
		}
	}
	for _, want := range []string{
		"People " + strconv.Itoa(exampleHeadcount),
		"Price " + cents(1),
		"TOTAL " + cents(exampleHeadcount),
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the drawn frozen month does not say %q; its figures have come apart from the price", want)
		}
	}
	// A figure that cannot be computed draws no examples section at all: no table, no
	// drawn month, and no heading or sentence over nothing.
	var pb strings.Builder
	if err := pages.Pricing(pages.PricingView{SignupHref: signupPath, SignInHref: adminLoginPath,
		PricePerEmployeeMonth: publishedPricePerEmployeeMonth, FreeMonths: foundingFreeMonths,
		ExampleHeadcount: exampleHeadcount}).Render(t.Context(), &pb); err != nil {
		t.Fatalf("rendering the pricing page without figures: %v", err)
	}
	for _, absent := range []string{`id="examples"`, "What a month costs at your size.", pages.PricingExamplesLede.Text,
		`class="lp-sizesTable"`, "FROZEN", "-person chain runs on"} {
		if strings.Contains(pb.String(), absent) {
			t.Errorf("a pricing page with no computed figures still renders %q", absent)
		}
	}
	if _, err := pricingFigures("1.5", pricingExampleSizes, exampleHeadcount); err == nil {
		t.Error("pricingFigures accepts a price that is not <euros>.<cents>")
	}
	// AND THE EMPTY BRANCH RENDERS NO EXAMPLE rather than a wrong one.
	var sb strings.Builder
	v := pages.LandingView{SignupHref: signupPath, SignInHref: adminLoginPath,
		PricePerEmployeeMonth: publishedPricePerEmployeeMonth, FreeMonths: foundingFreeMonths,
		ExampleHeadcount: exampleHeadcount, ExampleMonthly: ""}
	if err := pages.Landing(v).Render(t.Context(), &sb); err != nil {
		t.Fatalf("rendering the landing page without an example: %v", err)
	}
	if strings.Contains(sb.String(), "-person chain runs on") {
		t.Error("an empty LandingView.ExampleMonthly still renders the example sentence, so a " +
			"deployment whose price could not be read would print a figure from nowhere")
	}
}

// TestLanding_FreeMonthsMatchTheFunctionThatGrantsThem.
//
// The founding offer is the one commercial promise on this page that the PRODUCT
// keeps rather than a human: tappa_first_chargeable_month adds three months to the
// SIGNUP month's start for plan='founding', db/queries/billing.sql calls it and the
// panel's billing screen shows the result. Because the signup month is the first of
// the three, the pages say "Your signup month and the two after it are free." (user
// decision K6, 2026-10-22) and never "first 3 months free", which left a mid-month
// signup to guess whether its first, partial month was one of them.
func TestLanding_FreeMonthsMatchTheFunctionThatGrantsThem(t *testing.T) {
	t.Parallel()
	mig := repoFile(t, "db", "migrations", "00016_add_billing_price_and_periods.sql")
	m := freeMonthsRE.FindStringSubmatch(mig)
	if m == nil {
		t.Fatal("tappa_first_chargeable_month no longer grants a founding tenant a whole " +
			"number of free months in a shape this test can read. The landing page " +
			"advertises that period; check it by hand before changing this test.")
	}
	granted, err := strconv.Atoi(m[1])
	if err != nil {
		t.Fatalf("free months %q is not a number", m[1])
	}
	if granted != foundingFreeMonths {
		t.Errorf("the landing page offers %d free months; migration 00016 grants %d",
			foundingFreeMonths, granted)
	}
	// And both pages that carry the founding chip say it in the code's terms (LP-06,
	// K6), and say the price lock of founding customers only (K5).
	r := marketingRouter(t)
	sentence := pages.LandingFreeMonthsLine(foundingFreeMonths).Text
	if sentence == "" {
		t.Fatal("PREMISE: the founding offer's free months render no sentence")
	}
	for _, url := range siteURLs() {
		text := screenText(t, mustFetchMarketing(t, r, url))
		if (url == "/" || url == pages.PricingPath) && !strings.Contains(text, sentence) {
			t.Errorf("%s does not say %q", url, sentence)
		}
		for _, why := range freeMonthsCopyProblems(text) {
			t.Errorf("%s: %s", url, why)
		}
	}
	// The sentence counts the signup month as the first free one, for any count.
	for n, want := range map[int]string{
		0: "",
		1: "Your signup month is free.",
		2: "Your signup month and the one after it are free.",
		3: "Your signup month and the two after it are free.",
		4: "Your signup month and the three after it are free.",
	} {
		if got := pages.LandingFreeMonthsLine(n).Text; got != want {
			t.Errorf("LandingFreeMonthsLine(%d) = %q, want %q", n, got, want)
		}
	}
	// CONTROL: the two phrasings the pages used to carry are refused.
	for _, old := range []string{
		"FOUNDING OFFER: first 3 months free · pricing locked for life",
		"Start yourself today — first 3 months free.",
		"Start free — 3 months on us",
	} {
		if len(freeMonthsCopyProblems(old)) == 0 {
			t.Errorf("CONTROL: %q passed the free-months copy check", old)
		}
	}
	if p := freeMonthsCopyProblems(pages.FoundingChip(foundingFreeMonths)); len(p) != 0 {
		t.Errorf("CONTROL: today's chip fails the copy check: %v", p)
	}
}

// TestFreeMonths_NoUserFacingSourceCountsThemTheOldWay widens the K6 copy check from
// the rendered public pages to every source a person reads text from: every template
// (comments left out), the e-mail templates among them, every string literal in the
// Go that builds screens and mails, and the integration guide and its OpenAPI document
// (docs/api). No "first N months free", "N months on us" or "Start free — N months"
// survives anywhere a user could read it. CONTROL: a planted literal of each kind is red.
func TestFreeMonths_NoUserFacingSourceCountsThemTheOldWay(t *testing.T) {
	t.Parallel()
	root := filepath.Join("..", "..")
	read := 0
	scan := func(rel, text string) []string {
		var out []string
		if hit := oldFreeMonthsRE.FindString(text); hit != "" {
			out = append(out, fmt.Sprintf("%s says %q; the free months are the signup month and the ones after it (K6)", rel, hit))
		}
		return out
	}
	// web/static/js is read too: landing.js writes its words with textContent. The
	// vendored scripts under web/static/vendor are other people's code and carry no copy
	// of ours (the same line tailwind.config.js draws).
	for _, dir := range []string{"web/templates", "internal", "cmd", "docs/api", "web/static/js"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			rel, _ := filepath.Rel(root, path)
			name := d.Name()
			var text string
			switch {
			case strings.HasSuffix(name, "_test.go") || strings.HasSuffix(name, "_templ.go"):
				return nil
			case strings.HasSuffix(name, ".templ"):
				text = templCommentRE.ReplaceAllString(mustRead(t, path), "")
			case strings.HasSuffix(name, ".go"):
				text = goStringLiterals(t, path, mustRead(t, path))
			case strings.HasSuffix(name, ".js") || strings.HasSuffix(name, ".md") || strings.HasSuffix(name, ".yaml") || strings.HasSuffix(name, ".yml") ||
				strings.HasSuffix(name, ".txt") || strings.HasSuffix(name, ".html"):
				text = mustRead(t, path)
			default:
				return nil
			}
			read++
			for _, why := range scan(rel, text) {
				t.Error(why)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walking %s: %v", dir, err)
		}
	}
	if read < 200 {
		t.Fatalf("PREMISE: read %d source file(s); this scan is not reading the tree", read)
	}
	// CONTROL: the old link, in each shape the scan reads -- and a comment is not text.
	for planted, red := range map[string]bool{
		templCommentRE.ReplaceAllString("<a>Start now — first 3 months free →</a>\n", ""):                                                    true,
		goStringLiterals(t, "planted.go", "package x\n// \"first 3 months free\" said a comment\nvar x = \"Start free — 3 months on us\"\n"): true,
		goStringLiterals(t, "planted.go", "package x\n// \"first 3 months free\" said a comment\nvar x = 1\n"):                               false,
		"Your first three months are free.":                                                            true,
		"Your signup month and the two after it are free.":                                             false,
		"## Trial\nThe first three months free.":                                                       true,
		"el.textContent = 'Start free — 3 months on us';":                                              true,
		templCommentRE.ReplaceAllString("// it used to say first 3 months free\n<a>Start now</a>", ""): false,
	} {
		if got := len(scan("planted", planted)) > 0; got != red {
			t.Errorf("CONTROL: the scan on %q is red=%v, want %v", planted, got, red)
		}
	}
}

// templCommentRE is a templ line comment.
var templCommentRE = regexp.MustCompile(`(?m)^\s*//.*$`)

// goStringLiterals is every string literal in a Go source, read by the Go scanner so a
// quotation inside a comment is not one.
func goStringLiterals(t *testing.T, name, src string) string {
	t.Helper()
	var sc scanner.Scanner
	fset := token.NewFileSet()
	sc.Init(fset.AddFile(name, -1, len(src)), []byte(src), nil, 0)
	var out []string
	for {
		_, tok, lit := sc.Scan()
		if tok == token.EOF {
			break
		}
		if tok == token.STRING {
			out = append(out, lit)
		}
	}
	return strings.Join(out, "\n")
}

// mustRead reads one file or stops the test.
func mustRead(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	return string(b)
}

// oldFreeMonthsRE is a count of free months that does not say where it starts ("first
// 3 months free", "3 months on us", "Start free — 3 months") -- the phrasing K6 retired.
var oldFreeMonthsRE = regexp.MustCompile(`(?i)\b(?:first\s+)?(?:\d+|two|three|four)\s+months?\s+(?:free|on us)\b|` +
	`\bfirst\s+(?:\d+|two|three|four)\s+months?\b|start free\s*[—–-]\s*\d+\s+months?`)

// freeMonthsCopyProblems says how text departs from K5 and K6: no free-month count that
// does not start at the signup month, and no "locked for life" that is not the founding
// customers' own.
func freeMonthsCopyProblems(text string) []string {
	var out []string
	if hit := oldFreeMonthsRE.FindString(text); hit != "" {
		out = append(out, fmt.Sprintf("says %q; the free months are the signup month and the ones after it (K6)", hit))
	}
	lower := strings.ToLower(text)
	if all, founding := strings.Count(lower, "locked for life"),
		strings.Count(lower, strings.ToLower(pages.LandingPriceLockedForLife.Text)); all != founding {
		out = append(out, fmt.Sprintf("says \"locked for life\" %d time(s), %d of them as the founding customers' "+
			"(K5: the lock is the founding offer's only)", all, founding))
	}
	return out
}

// --- the claims ---------------------------------------------------------------

// TestLanding_CarriesTheSlogan is the M7-01 card's first acceptance criterion.
func TestLanding_CarriesTheSlogan(t *testing.T) {
	t.Parallel()
	text := screenText(t, mustFetchMarketing(t, marketingRouter(t), "/"))
	const slogan = "No app. No device. No fingerprints. Just tap."
	if !strings.Contains(text, slogan) {
		t.Errorf("the landing page does not carry %q as readable text.\nGot: %s", slogan, text)
	}
}

// unmeasuredNumber matches the shapes of a claim nobody in this repository has
// measured: a percentage, a "9 out of 10", an uptime figure, a guarantee.
//
// It deliberately does NOT match every number. The page prints a price, a free
// period and a clock time, and all three are checked against the product
// elsewhere in this file.
var unmeasuredNumber = regexp.MustCompile(
	`(?i)\d+\s*%|\b\d+(?:\.\d+)?\s*(?:percent|x faster|x more)\b|` +
		`\b(?:99|100)(?:\.\d+)?\b|\bout of (?:ten|10)\b|\buptime\b|\bsla\b|` +
		`\bguarantee(?:d|s)?\b|\bnever fails?\b|\bzero errors?\b|\b100% accurate\b`)

// TestLanding_MakesNoUnmeasuredNumericClaim.
//
// 🔴 THE PAGE CARRIES NO ACCURACY FIGURE, NO UPTIME FIGURE AND NO GUARANTEE, and
// the reason is that nobody here has measured one. A number on a marketing page is
// read as a commitment; a number nobody produced is a commitment nobody can keep.
func TestLanding_MakesNoUnmeasuredNumericClaim(t *testing.T) {
	t.Parallel()
	r := marketingRouter(t)
	for _, url := range marketingURLs() {
		text := screenText(t, mustFetchMarketing(t, r, url))
		if hit := unmeasuredNumber.FindString(text); hit != "" {
			t.Errorf("%s claims %q. Nothing in this repository measures that. If a figure "+
				"is real, cite what produced it and pin it against that source the way "+
				"the price and the free period are pinned; otherwise it does not go on "+
				"the page.", url, hit)
		}
	}
}

// superiorityClaim matches a verdict about being better than something else, which
// is the shape the comparison table was written to avoid.
var superiorityClaim = regexp.MustCompile(
	`(?i)\b(?:safer|better|more accurate|more reliable|more secure|faster|cheaper|superior)\s+than\b|` +
		`\bthe (?:best|safest|most accurate|most reliable)\b|\bindustry[- ]leading\b|\bunbeatable\b`)

// TestLanding_ComparesMechanismsAndDeclaresNoWinner.
//
// The comparison table is the section this repository was most likely to get
// wrong. CLAUDE.md §4.1's ban is a FACT about Tappa and a perfectly good reason to
// buy it. "Safer than a fingerprint terminal" is a different sentence: it is a
// comparison, and nobody here has run one. The table
// compares mechanisms, and it says so on the page rather than only in a comment.
func TestLanding_ComparesMechanismsAndDeclaresNoWinner(t *testing.T) {
	t.Parallel()
	r := marketingRouter(t)
	// Every page of the public site is held to it, not only the one with the table
	// (LP-06; README §4.6).
	for _, url := range siteURLs() {
		if hit := superiorityClaim.FindString(screenText(t, mustFetchMarketing(t, r, url))); hit != "" {
			t.Errorf("%s claims %q. That is a measurement nobody made. State what "+
				"Taptime does and let the reader compare.", url, hit)
		}
	}
	text := screenText(t, mustFetchMarketing(t, r, "/"))
	const disclaimer = "It is not a benchmark"
	if !strings.Contains(text, disclaimer) {
		t.Errorf("the comparison table no longer carries its footnote (%q). Without it the "+
			"table reads as a performance claim, which is exactly what it is not.", disclaimer)
	}
	// ANTI-VACUITY: the table has to be there for the footnote to be about anything.
	if len(pages.LandingComparison) < 3 {
		t.Fatalf("pages.LandingComparison has %d rows; the section this footnote belongs to "+
			"is not being rendered", len(pages.LandingComparison))
	}
	for _, row := range pages.LandingComparison {
		if !strings.Contains(text, row.Aspect) {
			t.Errorf("comparison row %q is in the table and not on the page", row.Aspect)
		}
	}
}

// TestClaimScanners_RejectTheThingsTheyExistToReject is the negative control for
// the two scanners above.
func TestClaimScanners_RejectTheThingsTheyExistToReject(t *testing.T) {
	t.Parallel()
	for _, s := range []string{
		"99.9% uptime", "accurate 100 times out of 100", "we guarantee your records",
		"3x faster than a terminal", "a 99 percent match rate", "backed by an SLA",
	} {
		if unmeasuredNumber.FindString(s) == "" {
			t.Errorf("the numeric-claim scanner accepted %q", s)
		}
	}
	for _, s := range []string{
		"safer than a fingerprint terminal", "more accurate than a punch clock",
		"the best time clock in Malta", "industry-leading attendance",
	} {
		if superiorityClaim.FindString(s) == "" {
			t.Errorf("the superiority scanner accepted %q", s)
		}
	}
	// And the things the page legitimately says must NOT be flagged, or the
	// scanners would force the copy to be wrong in the other direction.
	for _, s := range []string{
		"1.50 per employee per month", "3 months free", "14:03:22", "365 days",
		"nothing — no fingerprints, no face, no voice, no biometric data of any kind",
	} {
		if hit := unmeasuredNumber.FindString(s); hit != "" {
			t.Errorf("the numeric-claim scanner flagged %q (as %q), which the page legitimately says", s, hit)
		}
		if hit := superiorityClaim.FindString(s); hit != "" {
			t.Errorf("the superiority scanner flagged %q (as %q)", s, hit)
		}
	}
}

// TestLanding_OffersTheWizardItMounts.
//
// 🔴 THIS TEST WAS INVERTED BY M7-02 AND THAT IS THE POINT OF IT. Until this
// milestone it was TestLanding_OffersNoLinkToAWizardThatIsNotMounted: the sign-up
// flow did not exist, so the landing page said so in words and rendered no button,
// and this test held the page to that. M7-01's card named the two things that had to
// change together — "rotayı mount etmek VE handler.Marketing.signupHref'i doldurmak
// — ikisi de yapılmazsa ... kırmızıya döner" — and the inversion is what makes that
// prediction true rather than decorative.
//
// SO IT NOW ASSERTS BOTH HALVES AND THE ABSENCE OF THE OLD SENTENCE. Half a change
// is the failure this file exists to catch: a button pointing at an unmounted route
// is a 404 on the most public URL in the product, and a mounted route with the page
// still apologising for not having one is a feature nobody can reach.
func TestLanding_OffersTheWizardItMounts(t *testing.T) {
	t.Parallel()
	body := mustFetchMarketing(t, marketingRouter(t), "/")
	if !strings.Contains(body, `href="`+signupPath+`"`) {
		t.Errorf("the landing page carries no link to %s, so the wizard M7-02 mounted is "+
			"unreachable from the page that sells it", signupPath)
	}
	text := screenText(t, body)
	// THE APOLOGY MUST BE GONE. A page that offers the button AND still says
	// self-service sign-up is closed contradicts itself, and the sentence is the half
	// a careless edit leaves behind.
	if strings.Contains(text, "Self-service sign-up is not open yet") {
		t.Error("the landing page still says self-service sign-up is not open while linking " +
			"to the wizard; the two halves of M7-02 disagree on the same page")
	}

	// The OTHER branch is driven too, because a branch nothing renders is a branch
	// that stops compiling correctly without anybody noticing. It is what a
	// deployment that ever unmounts the wizard would fall back to.
	var sb strings.Builder
	v := pages.LandingView{
		SignupHref:            "",
		SignInHref:            adminLoginPath,
		PricePerEmployeeMonth: publishedPricePerEmployeeMonth,
		FreeMonths:            foundingFreeMonths,
	}
	if err := pages.Landing(v).Render(t.Context(), &sb); err != nil {
		t.Fatalf("rendering the landing page without a sign-up href: %v", err)
	}
	if strings.Contains(sb.String(), `href="`+signupPath+`"`) {
		t.Error("an empty LandingView.SignupHref still produces a link, so a deployment " +
			"without the wizard would ship a button that answers 404")
	}
}

// --- the two-shapes block rests on the product, not on memory -------------------

// createTableBlock returns the body of `CREATE TABLE <name> ( … );` out of a
// migration, so a claim about the LOCATIONS table cannot be satisfied by a column
// on the DEPARTMENTS table two definitions below it. Both live in migration 00002
// and both have a shift, which is exactly the confusion a whole-file grep makes.
// hasColumn reports whether a CREATE TABLE body declares `col` with a type
// matching typ (a regexp fragment). Package level so the negative control below
// can prove it says no to a column that is not there.
func hasColumn(block, col, typ string) bool {
	return regexp.MustCompile(`(?im)^\s*` + regexp.QuoteMeta(col) + `\s+` + typ).MatchString(block)
}

// fieldNames maps a struct's field names to their types. Same reason as above.
func fieldNames(v any) map[string]reflect.Type {
	out := map[string]reflect.Type{}
	typ := reflect.TypeOf(v)
	for i := 0; i < typ.NumField(); i++ {
		out[typ.Field(i).Name] = typ.Field(i).Type
	}
	return out
}

// TestAnchorMechanisms_SayNoWhenTheCapabilityIsAbsent is the negative control for
// the two mechanisms every anchor is built from.
//
// 🔴 IT EXISTS BECAUSE TWO ANCHORS COULD NOT BE MUTATION-TESTED THE ORDINARY WAY.
// Removing ledger.Report.Venues or components.FilterBarView.DepartmentID does not
// produce a red test — it produces a BUILD FAILURE, because the report builder and
// the filter template use both. That is a STRONGER gate than a test and it was
// measured (the compiler names six use sites for Venues, one for DepartmentID),
// but it means the derivation itself never got to say no. So the mechanisms are
// exercised here against synthetic inputs instead: a scan that could not recognise
// an absent column, or an absent field, would let a future anchor pass over
// nothing while looking exactly like the ones that work.
func TestAnchorMechanisms_SayNoWhenTheCapabilityIsAbsent(t *testing.T) {
	t.Parallel()
	const block = `
    id          uuid PRIMARY KEY,
    tenant_id   uuid NOT NULL,
    shift_start time,
    static_ips  cidr[] NOT NULL DEFAULT '{}',
    overnight   boolean NOT NULL DEFAULT false,
`
	for _, tc := range []struct {
		col, typ string
		want     bool
	}{
		{"shift_start", "time", true},
		{"static_ips", `cidr\[\]`, true},
		{"overnight", "boolean", true},
		{"tenant_id", `uuid\s+NOT NULL`, true},
		{"shift_end", "time", false},     // absent column
		{"department_id", "uuid", false}, // absent column
		{"static_ips", `uuid`, false},    // present column, wrong type
		{"id", `uuid\s+NOT NULL`, false}, // present column, constraint not there
	} {
		if got := hasColumn(block, tc.col, tc.typ); got != tc.want {
			t.Errorf("hasColumn(%q, %q) = %v, want %v — the schema half of every anchor is "+
				"this function, so a wrong answer here makes those anchors decorative",
				tc.col, tc.typ, got, tc.want)
		}
	}

	type withVenues struct {
		People []int
		Venues []string
	}
	type withoutVenues struct {
		People []int
	}
	if f, ok := fieldNames(withVenues{})["Venues"]; !ok || f.Kind() != reflect.Slice {
		t.Error("fieldNames cannot see a slice field that is present; the report and filter " +
			"anchors are built on it")
	}
	if _, ok := fieldNames(withoutVenues{})["Venues"]; ok {
		t.Error("fieldNames reports a field that is NOT on the struct, so the reflection " +
			"anchors would pass over a removed capability")
	}
	// AND THE LIVE ANCHORS ALL PASS TODAY, which is what makes the two checks above
	// a control rather than a separate universe.
	for anchor, derive := range anchorDerivations(t) {
		if why := derive(); why != "" {
			t.Errorf("anchor %q does not hold: %s", anchor, why)
		}
	}
}

func createTableBlock(t *testing.T, sql, name string) string {
	t.Helper()
	re := regexp.MustCompile(`(?is)CREATE TABLE (?:IF NOT EXISTS )?` + regexp.QuoteMeta(name) + `\s*\((.*?)\n\s*\);`)
	m := re.FindStringSubmatch(sql)
	if m == nil {
		t.Fatalf("no CREATE TABLE %s found; the anchor this feeds cannot be derived", name)
	}
	return m[1]
}

// anchorDerivations maps every pages.Anchor to a check that READS THE PRODUCT.
//
// 🔴 NOT ONE OF THEM COMPARES A SENTENCE. That is the whole point: a test that
// asserted the expected copy would agree with whatever was written beside it,
// including the claim that shipped wrong. Each function below fails when the
// CAPABILITY goes away, whatever the page happens to say about it.
//
// Each returns "" when the capability is present, or the reason it is not.
func anchorDerivations(t *testing.T) map[pages.Anchor]func() string {
	t.Helper()
	mig02 := repoFile(t, "db", "migrations", "00002_create_locations_departments.sql")
	mig04 := repoFile(t, "db", "migrations", "00004_create_tags.sql")
	mig05 := repoFile(t, "db", "migrations", "00005_create_transactions_audit_reviews.sql")
	tapSrc := repoFile(t, "internal", "domain", "tap", "decide.go")
	businessDay := loadBusinessDaySources(t)

	// The two shift-carrying tables, isolated from each other.
	locations := createTableBlock(t, mig02, "locations")
	departments := createTableBlock(t, mig02, "departments")
	transactions := createTableBlock(t, mig05, "transactions")
	tags := createTableBlock(t, mig04, "tags")

	return map[pages.Anchor]func() string{
		pages.AnchorPlaqueBelongsToVenue: func() string {
			if !hasColumn(tags, "location_id", `uuid\s+NOT NULL`) {
				return "tags.location_id is no longer `uuid NOT NULL` in migration 00004, so a " +
					"plaque is no longer tied to exactly one venue"
			}
			return ""
		},
		pages.AnchorVenueShiftAndAddress: func() string {
			switch {
			case !hasColumn(locations, "shift_start", "time"), !hasColumn(locations, "shift_end", "time"):
				return "the locations table no longer carries its own shift"
			case !hasColumn(locations, "static_ips", `cidr\[\]`):
				return "locations.static_ips is gone, so a venue no longer has its own network address"
			}
			return ""
		},
		pages.AnchorDirectionFollowsLastOpenEntry: func() string {
			if _, ok := fieldNames(tap.Input{})["LastOpenIn"]; !ok {
				return "tap.Input no longer carries LastOpenIn, so direction cannot toggle against the last open entry"
			}
			if !strings.Contains(tapSrc, "func resolveDirection(") {
				return "internal/domain/tap no longer has resolveDirection; the direction rule the page describes is gone"
			}
			return ""
		},
		pages.AnchorDirectionPairsWithinTheBusinessDay: func() string {
			// The restaurants page's FactDirectionPairsWithinTheBusinessDay, over the same
			// sources: the cutoff run through tap.Decide, its default, the owner's form, the
			// gather's switch and production's manifest.
			return businessDayProblem(businessDay)
		},
		pages.AnchorPerVenueReport: func() string {
			f, ok := fieldNames(ledger.Report{})["Venues"]
			if !ok {
				return "ledger.Report has no Venues field, so the report has no per-venue total"
			}
			if f.Kind() != reflect.Slice {
				return "ledger.Report.Venues is a " + f.String() + " rather than a list of venues"
			}
			return ""
		},
		pages.AnchorDepartmentShift: func() string {
			switch {
			case !hasColumn(departments, "shift_start", "time"), !hasColumn(departments, "shift_end", "time"):
				return "the departments table no longer carries its own shift"
			case !hasColumn(departments, "overnight", "boolean"):
				return "departments.overnight is gone, so a department shift can no longer cross midnight"
			}
			return ""
		},
		pages.AnchorLatenessFollowsDepartment: func() string {
			// HALF ONE: the query really does read BOTH shifts. Derived from the sqlc
			// output, which is derived from db/queries — so this fails if the query
			// stops selecting either.
			row := fieldNames(store.ListWorkedShiftEventsRow{})
			for _, want := range []string{"DepartmentShiftStart", "DepartmentShiftEnd", "LocationShiftStart", "LocationShiftEnd"} {
				if _, ok := row[want]; !ok {
					return "the worked-shift query no longer selects " + want +
						", so the two shifts cannot both be in play"
				}
			}
			// HALF TWO: the department is tested FIRST. The claim is about which one
			// WINS, and two fields on a row cannot say that. resolveShift is
			// unexported, so this reads the order of the two checks in its body.
			src := repoFile(t, "internal", "domain", "ledger", "report.go")
			body := regexp.MustCompile(`(?s)func resolveShift\(.*?\n}`).FindString(src)
			if body == "" {
				return "ledger's resolveShift is gone or renamed; which shift wins can no longer be derived"
			}
			dept := strings.Index(body, "DepartmentShiftStart")
			loc := strings.Index(body, "LocationShiftStart")
			if dept < 0 || loc < 0 {
				return "resolveShift no longer consults both shifts"
			}
			if dept > loc {
				return "resolveShift tests the LOCATION's shift before the department's, so " +
					"lateness follows the site rather than the person's own team"
			}
			return ""
		},
		pages.AnchorDepartmentOnEveryRecord: func() string {
			if !hasColumn(transactions, "department_id", "uuid") {
				return "transactions.department_id is gone, so a record no longer carries a department"
			}
			if _, ok := fieldNames(components.FilterBarView{})["DepartmentID"]; !ok {
				return "the transactions filter bar has no DepartmentID, so the list cannot be " +
					"narrowed to one department"
			}
			return ""
		},
	}
}

// TestLandingAudiences_EveryClaimRestsOnAProductAnchor is the pin the block that
// shipped a false sentence did not have.
//
// 🔴 IT CHECKS FOUR THINGS, AND THE FOURTH IS THE ONE THAT WOULD HAVE CAUGHT THE
// DEFECT: every claim names at least one anchor, every named anchor has a
// derivation, every derivation holds against the product, and every anchor DECLARED
// IN pages is actually claimed by something — so an anchor cannot be defined,
// pass, and pin nothing.
//
// ⚠️ THAT FOURTH CHECK WAS WRITTEN AGAINST THE WRONG SET AND AN AUDIT MEASURED IT.
// It walked `derivations` — the map in THIS FILE — while the doc comment promised
// it walked the constants in pages. The difference is the whole gate: adding
// `AnchorInventedCapability Anchor = "schema:nothing.at.all"` to landingview.go,
// with no derivation and no claim, left the package GREEN and go vet silent,
// because a constant the test file never mentions cannot appear in the test file's
// own map. The set is now DERIVED FROM pages' SOURCE (declaredAnchors), which is
// where the promise always pointed.
func TestLandingAudiences_EveryClaimRestsOnAProductAnchor(t *testing.T) {
	t.Parallel()
	derivations := anchorDerivations(t)
	declared := declaredAnchors(t)

	claims := 0
	used := map[pages.Anchor]bool{}
	for _, a := range pages.LandingAudiences {
		for _, c := range append(append([]pages.Claim{}, a.Points...), a.Example) {
			claims++
			if len(c.Anchors) == 0 {
				t.Errorf("the claim %q rests on no product anchor.\n"+
					"Every sentence in this block has to name the capability it depends on, or "+
					"be deleted. A sentence with no anchor is how \"Reports and the monthly "+
					"headcount split by department\" shipped on a page that sells the product.",
					c.Text)
				continue
			}
			for _, anchor := range c.Anchors {
				used[anchor] = true
				derive, ok := derivations[anchor]
				if !ok {
					t.Errorf("the claim %q names the anchor %q, which has no derivation here. "+
						"An anchor nothing derives is a comment, not a pin.", c.Text, anchor)
					continue
				}
				if why := derive(); why != "" {
					t.Errorf("the landing page claims:\n    %q\n"+
						"and the product no longer supports it: %s\n"+
						"(anchor %q)\n"+
						"Fix the product or delete the sentence — a marketing page may not "+
						"describe a capability that is not there.", c.Text, why, anchor)
				}
			}
		}
	}

	// ANTI-VACUITY. A block that lost its claims would satisfy every loop above.
	if claims < 6 {
		t.Fatalf("the two-shapes block carries %d claim(s); it had six, so either the section "+
			"shrank without this test being reconsidered or the scan is reading nothing", claims)
	}
	// AND EVERY ANCHOR DECLARED IN pages IS BOTH DERIVED AND CLAIMED. The set comes
	// from pages' own source, so an anchor that this test file has never heard of
	// still has to answer for itself.
	for anchor, where := range declared {
		if _, ok := derivations[anchor]; !ok {
			t.Errorf("pages declares the anchor %s = %q (%s) and nothing in anchorDerivations "+
				"derives it. An anchor with no derivation is a comment: a claim could name "+
				"it and be pinned by nothing.", where, anchor, "landingview.go")
		}
		if !used[anchor] {
			t.Errorf("pages declares the anchor %s = %q and NO claim rests on it. Either a "+
				"sentence was deleted and its pin left behind, or the pin was written for a "+
				"sentence that was never added.", where, anchor)
		}
	}
	// And nothing is derived here that pages does not declare, or this file could
	// carry checks for a vocabulary the page no longer speaks.
	for anchor := range derivations {
		if _, ok := declared[anchor]; !ok {
			t.Errorf("anchorDerivations derives %q, which pages does not declare as an Anchor "+
				"constant", anchor)
		}
	}
}

// anchorConstRE matches a declaration in pages' Anchor const block.
var anchorConstRE = regexp.MustCompile(`(?m)^\s*(\w+)\s+Anchor\s*=\s*"([^"]+)"`)

// declaredAnchors reads the Anchor constants OUT OF pages' OWN SOURCE, returning
// value -> constant name.
//
// 🔴 IT READS THE SOURCE RATHER THAN REFLECTING, and that is not a shortcut — it is
// the only way to see the set. Go has no runtime enumeration of a package's
// constants: a `const` that nothing references is invisible to reflect, invisible
// to the linker and invisible to go vet. Reading the declaration is what makes
// "declared but unclaimed" a detectable state at all, which is exactly the hole an
// audit walked through by adding a constant no test file mentioned.
func declaredAnchors(t *testing.T) map[pages.Anchor]string {
	t.Helper()
	src := pagesViewSource(t)
	out := map[pages.Anchor]string{}
	for _, m := range anchorConstRE.FindAllStringSubmatch(src, -1) {
		out[pages.Anchor(m[2])] = m[1]
	}
	// ANTI-VACUITY: a regexp that stopped matching would report a package with no
	// anchors and agree with everything.
	if len(out) < 6 {
		t.Fatalf("read %d Anchor constant(s) out of landingview.go; there are at least six, "+
			"so this scan is not seeing the const block and every check built on it would "+
			"pass over anything", len(out))
	}
	return out
}

// TestLandingAudiences_EveryClaimIsActuallyRendered closes the other half: a claim
// can be perfectly anchored and never reach a visitor, in which case the anchor
// guards nothing. Text-matching is legitimate HERE — the question is "did this
// exact sentence reach the page", not "is this sentence true".
func TestLandingAudiences_EveryClaimIsActuallyRendered(t *testing.T) {
	t.Parallel()
	text := screenText(t, mustFetchMarketing(t, marketingRouter(t), "/"))
	for _, a := range pages.LandingAudiences {
		if !strings.Contains(text, a.Title) {
			t.Errorf("the audience %q is not on the page", a.Title)
		}
		if a.Kicker == "" || !strings.Contains(text, a.Kicker) {
			t.Errorf("the audience %q's kicker %q is not on the page", a.Title, a.Kicker)
		}
		for _, c := range append(append([]pages.Claim{}, a.Points...), a.Example) {
			if !strings.Contains(text, c.Text) {
				t.Errorf("the claim %q is anchored and is NOT rendered, so its pin guards "+
					"nothing.\nGot: %s", c.Text, text)
			}
		}
	}
}

// TestLandingAudiences_SayNothingAboutTheTwoBreakdownsThatDoNotExist is the
// tripwire for the exact defect, kept as a NAMED regression rather than trusted to
// the anchors.
//
// 🔴 THE ANCHORS ABOVE WOULD NOT HAVE CAUGHT THE ORIGINAL SENTENCE, and saying so
// is the honest part. "Reports and the monthly headcount split by department" was
// wrong because it described a breakdown that does not exist; an anchor system
// catches a claim whose capability DISAPPEARS, not one that was never there. What
// stops the same sentence coming back is this: the two surfaces are measured for
// the word, and if either ever grows a department dimension this test fails and
// tells the next reader they may now write the sentence.
func TestLandingAudiences_SayNothingAboutTheTwoBreakdownsThatDoNotExist(t *testing.T) {
	t.Parallel()

	// ⚠️ THE FIRST VERSION OF THIS TRIPWIRE WAS TOO COARSE AND FIRED ON A TRUE
	// CAPABILITY. It scanned internal/domain/ledger/report.go for the word
	// "department" and went red, because resolveShift reads the DEPARTMENT'S SHIFT —
	// which is the LATENESS rule, a different capability, one the page legitimately
	// claims two bullets earlier and which is pinned by
	// AnchorLatenessFollowsDepartment. The subject here is the report's BREAKDOWNS,
	// so the report half is checked on the TYPES that carry them rather than on the
	// word appearing anywhere in a 900-line file.
	reportFields := map[string]bool{}
	rt := reflect.TypeOf(ledger.Report{})
	for i := 0; i < rt.NumField(); i++ {
		reportFields[rt.Field(i).Name] = true
	}
	person := reflect.TypeOf(ledger.PersonHours{})
	personFields := map[string]bool{}
	for i := 0; i < person.NumField(); i++ {
		personFields[person.Field(i).Name] = true
	}
	// ANTI-VACUITY: the breakdowns this is reasoning about must still be there.
	if !reportFields["People"] || !reportFields["Venues"] {
		t.Fatal("ledger.Report no longer carries People and Venues; this tripwire is " +
			"reasoning about a report shape that is gone")
	}
	for _, grown := range []string{"Departments", "DepartmentHours"} {
		if reportFields[grown] {
			t.Errorf("ledger.Report has grown a %s breakdown. GOOD NEWS, and this is where it "+
				"is noticed: the landing page's two-shapes block deliberately does NOT claim "+
				"a per-department report, because on 2026-08-13 there was none. Add the "+
				"sentence back with an anchor and delete this arm.", grown)
		}
	}
	if personFields["Department"] {
		t.Error("ledger.PersonHours has grown a Department field, so the report can now be " +
			"read per department. The landing page does not say so; add the sentence back " +
			"with an anchor and delete this arm.")
	}
	// The rendered reports section, which is where a breakdown would have to appear.
	if strings.Contains(strings.ToLower(repoFile(t, "web", "templates", "pages", "reports.templ")), "department") {
		t.Error("the reports template now mentions a department. See above: the page may now " +
			"claim it, with an anchor.")
	}

	// The billing surface is checked by text across all five of its files, because
	// there the measurement was zero in every one of them -- domain, handler, CSV,
	// view and template -- so any mention at all is the news.
	for _, f := range [][]string{
		{"internal", "domain", "billing", "billing.go"},
		{"internal", "handler", "billing.go"},
		{"internal", "handler", "billingcsv.go"},
		{"web", "templates", "pages", "billingview.go"},
		{"web", "templates", "pages", "billing.templ"},
	} {
		if strings.Contains(strings.ToLower(repoFile(t, f...)), "department") {
			t.Errorf("%s now mentions a department, so the monthly headcount may have grown a "+
				"department dimension. The landing page deliberately does not claim one "+
				"(it was zero across all five billing files on 2026-08-13). Re-read the "+
				"surface, and if it is real, say so with an anchor.", filepath.Join(f...))
		}
	}
	// And the page does not claim it today.
	text := strings.ToLower(screenText(t, mustFetchMarketing(t, marketingRouter(t), "/")))
	for _, phrase := range []string{"split by department", "headcount by department", "report by department",
		"reports by department", "per-department reports", "shifts & reports", "shifts and reports"} {
		if strings.Contains(text, phrase) {
			t.Errorf("the landing page says %q. Neither the reports section nor the monthly "+
				"headcount has a department dimension.", phrase)
		}
	}
}

// --- the legal surface --------------------------------------------------------

// TestLegalPages_SkeletonsAreNotIndexedAndSayWhatTheyAreWaitingFor.
//
// 🔴 THE ROBOTS VALUE IS DERIVED FROM WHETHER THE DOCUMENT HAS A TEXT, and the
// reason is that an unpublished policy in a search index is read as the published
// one. Both directions are driven: today's skeletons must be private, and a page
// whose list of needed facts is empty must become public without anybody
// remembering to flip anything.
//
// ⚠️ THE FIRST VERSION OF THIS TEST SURVIVED THE MUTATION IT EXISTS FOR, and the
// hole is worth recording because it is the shape every conditional test has.
// Every per-document assertion sat behind `if p.Published() { continue }`, so
// forcing Published() to return true made the loop skip all four documents and the
// count that would have noticed was a t.Logf rather than an assertion — a green run
// over four unpublished policies asking to be indexed. The derivation is now
// checked on CONSTRUCTED values first, where no product state can make the
// assertion vacuous, and the loop asserts both arms instead of skipping one.
func TestLegalPages_SkeletonsAreNotIndexedAndSayWhatTheyAreWaitingFor(t *testing.T) {
	t.Parallel()

	// 1. THE DERIVATION ITSELF, on values this test builds. Nothing about the
	//    product's current state can make these vacuous.
	//
	// ⚠️ THE DEFINITION MOVED IN M7-06 AND THIS BLOCK MOVED WITH IT. It used to read
	// LegalPage.Needs — "a document is published when nothing is left to supply" —
	// which was the only definition available while the texts lived in Go source.
	// They now live in legal_documents, so publication is "a text was published" and
	// the fact lives on the VIEW rather than on the route table.
	waiting := pages.LegalPageView{Page: pages.LegalPage{Path: "/legal/x", Title: "X", Needs: []string{"a fact somebody has to supply"}}}
	finished := pages.LegalPageView{Page: pages.LegalPage{Path: "/legal/x", Title: "X"}, Body: legal.Paragraphs("The finished text.")}
	if waiting.Published() {
		t.Error("a document with no published text reports itself as published. Publication " +
			"is defined as \"somebody published a text\" precisely so that it cannot be " +
			"reached by editing a flag.")
	}
	if !finished.Published() {
		t.Error("a document that carries a published text reports itself as unpublished, so " +
			"no legal text could ever be indexed")
	}
	if got := waiting.Robots(); got != "noindex, nofollow" {
		t.Errorf("an unpublished document renders robots %q, want noindex", got)
	}
	if got := finished.Robots(); got != "index, follow" {
		t.Errorf("a published document renders robots %q, want index", got)
	}

	// 2. THE LANDING PAGE IS THE ONE PAGE THAT ASKS TO BE FOUND.
	r := marketingRouter(t)
	if got := mustFetchMarketing(t, r, "/"); !strings.Contains(got, `content="index, follow"`) {
		t.Error("the landing page asks not to be indexed. It is the one page in this product " +
			"whose whole purpose is to be found; every other screen is reached from a " +
			"personal link and stays private.")
	}

	// 3. NOTHING PUBLISHED: every document is a skeleton and says so. This is the
	//    state a fresh deployment is in and the state marketingRouter builds.
	const draftNotice = "This text has not been published yet"
	for _, p := range pages.LegalPages {
		body := mustFetchMarketing(t, r, p.Path)
		text := screenText(t, body)
		if !strings.Contains(body, `content="noindex, nofollow"`) {
			t.Errorf("%s is a skeleton and asks to be indexed. A policy that is not in force "+
				"must not appear in a search result as though it were.", p.Path)
		}
		if !strings.Contains(text, draftNotice) {
			t.Errorf("%s does not say that it is unfinished. A placeholder that looks ready "+
				"is worse than no page at all.", p.Path)
		}
		if len(p.Needs) == 0 {
			t.Errorf("%s is unpublished and names nothing it is waiting for", p.Path)
		}
		for _, n := range p.Needs {
			if !strings.Contains(text, n) {
				t.Errorf("%s is waiting on %q and does not print it. The list is rendered so "+
					"the person who can supply the facts can see them.", p.Path, n)
			}
		}
	}
}

// TestLegalPages_PublishingOneDocumentChangesThatDocumentAndNoOther is the other
// arm, and it is the one the M7-06 brief asks for by name: what does the page say
// when the texts are PARTLY entered?
//
// 🔴 THE ANSWER IS "EACH PAGE SPEAKS ONLY FOR ITSELF", AND IT IS ASSERTED RATHER
// THAN CLAIMED. Exactly one of the four documents is published; that page must lose
// the "not in force" block and become indexable, and the OTHER THREE must be
// byte-for-byte what they were before — because a page that changed its language
// because a different document was published would be speaking for a document it is
// not.
//
// ⚠️ ONE BYTE RANGE IS EXEMPT, AND IT IS NAMED RATHER THAN TOLERATED (M12-46). The
// redesign's document navigation lists all four documents and marks each one that is
// "Not in force yet" — a statement about THAT document, read from the same snapshot.
// So on the other three pages exactly one thing may change: the privacy entry of that
// navigation loses its mark. Everything else, the document's own words included, is
// still compared byte for byte, and the mark has to have been there before and gone
// after, or this fails.
// legalNavMarkRE finds a document navigation entry and the "Not in force yet" mark
// inside it. The footer's links carry no mark, so the first match is the navigation.
func legalNavMarkRE(path string) *regexp.Regexp {
	return regexp.MustCompile(`(?s)(<a href="` + regexp.QuoteMeta(path) + `"[^>]*>(?:[^<]|<span[^>]*>[^<]*</span>)*?)<span class="[^"]*">Not in force yet</span>`)
}

// withoutNavMark returns body with the navigation mark of path removed, and whether
// there was one to remove.
func withoutNavMark(body, path string) (string, bool) {
	loc := legalNavMarkRE(path).FindStringSubmatchIndex(body)
	if loc == nil {
		return body, false
	}
	return body[:loc[3]] + body[loc[1]:], true
}

func TestLegalPages_PublishingOneDocumentChangesThatDocumentAndNoOther(t *testing.T) {
	t.Parallel()
	const draftNotice = "This text has not been published yet"
	const published = "Kebab Factory Ltd is the controller of this fictional example."

	before := marketingRouter(t)
	texts := newFakeTexts()
	texts.put("privacy", published)
	after := marketingRouterWithTexts(t, texts)

	for _, p := range pages.LegalPages {
		was := mustFetchMarketing(t, before, p.Path)
		now := mustFetchMarketing(t, after, p.Path)
		if p.Path != "/legal/privacy" {
			expected, ok := withoutNavMark(was, "/legal/privacy")
			if !ok {
				t.Errorf("%s: before publication the navigation's privacy entry carries no "+
					"\"Not in force yet\" mark, so this comparison is not exercising it", p.Path)
			}
			if _, still := withoutNavMark(now, "/legal/privacy"); still {
				t.Errorf("%s still marks the published privacy policy as not in force", p.Path)
			}
			if expected != now {
				t.Errorf("%s changed when a DIFFERENT document was published. Each legal page "+
					"speaks for one document; publishing the privacy policy must not alter a "+
					"word of the terms.", p.Path)
			}
			continue
		}
		text := screenText(t, now)
		if !strings.Contains(text, published) {
			t.Errorf("%s was published and does not print its text", p.Path)
		}
		if strings.Contains(text, draftNotice) {
			t.Errorf("%s carries its text and still says it is a placeholder. That sentence was "+
				"honest while there was nothing to show; leaving it up over a published "+
				"policy is the product claiming less than it does, on the one page where a "+
				"reader has to know which it is.", p.Path)
		}
		for _, n := range p.Needs {
			if strings.Contains(text, n) {
				t.Errorf("%s is published and still prints %q as something it is waiting for", p.Path, n)
			}
		}
		if !strings.Contains(now, `content="index, follow"`) {
			t.Errorf("%s carries its text and still asks not to be indexed", p.Path)
		}
	}
}

// TestLegalPage_PublishedTextIsEscapedAndNeverRaw is the injection half.
//
// 🔴 THE ONE SCREEN IN THIS PRODUCT WHERE A PERSON PASTES FREE PROSE INTO A PAGE A
// STRANGER LOADS. templ escapes `{ }` through html.EscapeString, and the whole
// paragraph design exists so that this text never reaches templ.Raw — measured:
// templ.Raw has ZERO call sites here and not one of the twelve tests that scan
// .templ files would notice a first one appearing. So the guarantee is asserted on
// the rendered bytes rather than trusted to a comment.
func TestLegalPage_PublishedTextIsEscapedAndNeverRaw(t *testing.T) {
	t.Parallel()
	const attack = `<script>alert(1)</script> and an "attribute" break & an <img src=x onerror=1>`
	texts := newFakeTexts()
	texts.put("terms", attack)
	body := mustFetchMarketing(t, marketingRouterWithTexts(t, texts), "/legal/terms")

	// ⚠️ THE PATTERNS ARE THE ONES THAT ONLY EXIST UNESCAPED. `onerror=` was in the
	// first draft of this list and it is a FALSE POSITIVE: escaping turns
	// `<img src=x onerror=1>` into `&lt;img src=x onerror=1&gt;`, so the attribute
	// NAME survives as harmless text and the assertion would have failed on correct
	// output. What cannot survive escaping is the angle bracket that opens a tag.
	for _, raw := range []string{"<script>", "</script>", "<img ", "<img src=x"} {
		if strings.Contains(body, raw) {
			t.Fatalf("the published legal text put %q into the page verbatim. This is the one "+
				"screen where somebody types prose that a stranger's browser executes; it "+
				"must go through templ's escaping and never through templ.Raw.", raw)
		}
	}
	if !strings.Contains(body, "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Error("the escaped form of the pasted text is not on the page, so the assertion above " +
			"may be passing because the text never rendered at all")
	}
	// Single escaping: a body that arrived double-escaped would be safe and WRONG,
	// and a legal document whose ampersands read `&amp;amp;` is not the text somebody
	// published.
	if strings.Contains(body, "&amp;amp;") {
		t.Error("the published text was escaped twice; the document a reader sees is not the one that was published")
	}
}

// --- the cookie notice ---------------------------------------------------------

// cookieNameLiteral matches a cookie name written into Go source: the customer
// product's `tappa_` names and -- since M10 OP-8 widened it -- the platform operator's
// `__Host-taptime_` names (internal/operatorauth/cookie.go). The scan reads a string
// literal of one of the two shapes in non-test Go source as a cookie name, except the
// entries of cookieScanNonCookies below.
//
// THE WIDENING IS OP-8's (m10-platform.md, OP-7 card correction md. 9 (vii)): until it,
// the scan read `tappa_` alone, so the operator's two cookies were invisible to it and
// their absence from /legal/cookies was nobody's decision. Now the scan sees them and
// cookiesNotOnTheNotice says, by name and with the reason, that they are left off.
var cookieNameLiteral = regexp.MustCompile(`"(tappa_[a-z_]+|__Host-taptime_[a-z_]+)"`)

// cookiesNotOnTheNotice are cookies the product DOES set and /legal/cookies DELIBERATELY
// does not list (M10 OP-8 decision). Each is bound to the ONE file that sets it, like
// cookieScanNonCookies: the same literal in another file the scan reads is read as a
// cookie the notice must carry, an entry whose file no longer holds it is red, and the
// page is held NOT to print it.
//
// WHY THE OPERATOR'S TWO ARE LEFT OFF -- the reason this test gives for the other
// direction ("will never receive" is its own wording): a notice row for a cookie a
// visitor does not receive is wrong. Both are `__Host-` cookies (Secure, Path=/, no
// Domain), so a browser returns them to the host that set them: the operator's host
// (TAPPA_OPERATOR_HOST, ops.taptime.mt -- ADR 0020 §2), where the customer half of the
// host gate answers customer routes with 404 (internal/httpx, operatorHostOnly). They are
// set for Taptime's own staff signing in to the platform console; that disclosure is an
// employer's, not this page's.
var cookiesNotOnTheNotice = map[string]struct{ file, why string }{
	"__Host-taptime_op": {
		file: filepath.Join("internal", "operatorauth", "cookie.go"),
		why:  "the platform operator's session cookie (ADR 0020 §2), a __Host- cookie of the operator host",
	},
	"__Host-taptime_op_login": {
		file: filepath.Join("internal", "operatorauth", "cookie.go"),
		why:  "the platform operator's login challenge between the password and the code (ADR 0020 §3), a __Host- cookie of the operator host",
	},
}

// cookieScanNonCookies are the `tappa_`-shaped literals in non-test Go source that are
// NOT cookie names. Each is bound to the ONE file that holds it and carries its reason;
// the scan logs every exemption it applies on every run, an exemption whose literal is
// no longer in its file is a red test (it cannot outlive its reason), and the same
// literal in any OTHER file is still read as a cookie.
var cookieScanNonCookies = map[string]struct{ file, why string }{
	"tappa_app": {
		file: filepath.Join("internal", "db", "pool.go"),
		why: "the PostgreSQL role a production customer pool must be (backlog T82), compared with " +
			"current_user at start-up; no cookie carries it",
	},
	"tappa_operator": {
		file: filepath.Join("internal", "db", "operatorpool.go"),
		why: "the PostgreSQL role the operator's pool must sign in as (M10 OP-7), compared with " +
			"session_user and current_user at start-up; no cookie carries it",
	},
}

// cookieLiteralsIn splits the `tappa_`-shaped literals of one source file (rel, relative
// to the repository root) into cookie names and the exemptions of cookieScanNonCookies
// that apply to THAT file. TestCookieScanNonCookies_AreBoundToTheirFile drives it.
func cookieLiteralsIn(rel, text string) (cookies, exempt []string) {
	for _, m := range cookieNameLiteral.FindAllStringSubmatch(text, -1) {
		if ex, ok := cookieScanNonCookies[m[1]]; ok && ex.file == rel {
			exempt = append(exempt, m[1])
			continue
		}
		cookies = append(cookies, m[1])
	}
	return cookies, exempt
}

// TestCookieScanNonCookies_AreBoundToTheirFile pins the exemption's binding: the same
// literal in its own file is exempted, and in ANY OTHER file is a cookie the notice
// must disclose (OP-7 2nd round, B5e: dropping the file condition stayed green).
func TestCookieScanNonCookies_AreBoundToTheirFile(t *testing.T) {
	t.Parallel()
	if len(cookieScanNonCookies) == 0 {
		t.Fatal("PREMISE: no exemption to test")
	}
	for lit, ex := range cookieScanNonCookies {
		src := `const x = "` + lit + `"`
		if cookies, exempt := cookieLiteralsIn(ex.file, src); len(cookies) != 0 || len(exempt) != 1 {
			t.Errorf("%q in its own file %s: cookies %v exempt %v, want it exempted", lit, ex.file, cookies, exempt)
		}
		for _, other := range []string{filepath.Join("cmd", "tappa", "operator.go"), filepath.Join("internal", "db", "pool.go"), "x.go"} {
			if other == ex.file {
				continue
			}
			if cookies, exempt := cookieLiteralsIn(other, src); len(cookies) != 1 || len(exempt) != 0 {
				t.Errorf("%q in %s: cookies %v exempt %v, want it read as a cookie", lit, other, cookies, exempt)
			}
		}
	}
}

// TestCookieNotice_ListsExactlyTheCookiesTheProductSets.
//
// 🔴 A DISCLOSURE KEPT BY HAND GOES STALE ON THE NEXT FEATURE, and a cookie notice
// that omits a cookie is the one page on this surface with a legal consequence. So
// the set is DERIVED from the source of every package that writes one and compared
// with the table -- in both directions, because a table naming a cookie the product
// no longer sets is wrong in the other way.
func TestCookieNotice_ListsExactlyTheCookiesTheProductSets(t *testing.T) {
	t.Parallel()
	inSource := map[string]string{}
	exempted := map[string]bool{}
	offNotice := map[string]bool{}
	setCookieCalls := 0
	root := filepath.Join("..", "..")
	for _, dir := range []string{"internal", "cmd"} {
		err := filepath.Walk(filepath.Join(root, dir), func(p string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			if info.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return nil
			}
			raw, e := os.ReadFile(p)
			if e != nil {
				return e
			}
			text := string(raw)
			setCookieCalls += strings.Count(text, "http.SetCookie(")
			rel := strings.TrimPrefix(p, root+string(filepath.Separator))
			cookies, exempt := cookieLiteralsIn(rel, text)
			for _, name := range cookies {
				if offTheNoticeIn(rel, name) {
					if !offNotice[name] {
						t.Logf("cookie scan: %q in %s is set and deliberately NOT on the notice -- %s", name, rel,
							cookiesNotOnTheNotice[name].why)
					}
					offNotice[name] = true
					continue
				}
				inSource[name] = rel
			}
			for _, name := range exempt {
				if !exempted[name] {
					t.Logf("cookie scan: %q in %s is exempted -- %s", name, rel, cookieScanNonCookies[name].why)
				}
				exempted[name] = true
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walking %s: %v", dir, err)
		}
	}
	// An exemption that no longer matches anything has lost its reason.
	for lit, ex := range cookieScanNonCookies {
		if !exempted[lit] {
			t.Errorf("cookieScanNonCookies exempts %q in %s, and that file no longer holds it; remove the "+
				"exemption", lit, ex.file)
		}
	}
	// Each deliberate omission is still a cookie the source sets, in its own file.
	for name, ex := range cookiesNotOnTheNotice {
		if !offNotice[name] {
			t.Errorf("cookiesNotOnTheNotice leaves %q off the notice, and %s no longer sets it; remove the entry",
				name, ex.file)
		}
	}
	// ANTI-VACUITY, both halves. A walk that read nothing would report a product
	// with no cookies at all and agree with an empty table.
	if setCookieCalls < 6 {
		t.Fatalf("found %d http.SetCookie call(s) in non-test source; this product writes "+
			"more than that, so this scan is reading the wrong files", setCookieCalls)
	}
	if len(inSource) < 6 {
		t.Fatalf("derived %d cookie name(s) from the source (%v); the product sets six",
			len(inSource), sortedCookieNames(inSource))
	}

	inNotice := map[string]bool{}
	for _, row := range cookieNotice() {
		if inNotice[row.Name] {
			t.Errorf("the cookie notice lists %s twice", row.Name)
		}
		inNotice[row.Name] = true
		for field, value := range map[string]string{
			"purpose": row.Purpose, "lifetime": row.Lifetime, "scope": row.Scope, "flags": row.Flags,
		} {
			if strings.TrimSpace(value) == "" {
				t.Errorf("the cookie notice gives %s no %s", row.Name, field)
			}
		}
	}
	for name, where := range inSource {
		if !inNotice[name] {
			t.Errorf("%s is set by %s and is NOT in the cookie notice. Every cookie this "+
				"product writes has to be disclosed with its purpose and its lifetime; a "+
				"new one is not finished until it is on /legal/cookies.", name, where)
		}
	}
	for name := range inNotice {
		if _, ok := inSource[name]; !ok {
			t.Errorf("the cookie notice lists %s and nothing in the source sets it; the page "+
				"is telling visitors about a cookie they will never receive", name)
		}
	}

	// AND THE PAGE PRINTS THEM. A table built correctly and rendered nowhere
	// discloses nothing.
	// (With TAPPA_BUSINESS_DELETION on: the owner form's step cookie is drawn only then -- M16-55,
	// TestCookieNotice_TheBusinessDeletionRowIsBehindTheFlag.)
	body := mustFetchMarketing(t, marketingRouterWithBusinessDeletion(t), cookieNoticePath)
	for name := range inNotice {
		if !strings.Contains(body, name) {
			t.Errorf("%s is in the table and not on %s", name, cookieNoticePath)
		}
	}
	// And the deliberate omissions are omitted -- from the table and from the page.
	for name := range cookiesNotOnTheNotice {
		if inNotice[name] || strings.Contains(body, name) {
			t.Errorf("%s is listed on %s, and cookiesNotOnTheNotice leaves it off on purpose: remove one or the other",
				name, cookieNoticePath)
		}
	}
}

// offTheNoticeIn reports whether the cookie name, found in the source file rel, is one
// of the deliberate omissions -- in ITS OWN file.
func offTheNoticeIn(rel, name string) bool {
	ex, ok := cookiesNotOnTheNotice[name]
	return ok && ex.file == rel
}

// TestCookiesNotOnTheNotice_AreBoundToTheirFile: an omission applies to its literal in
// its own file; the test's other file holding the same literal is read as a cookie the
// notice must carry -- the binding cookieScanNonCookies has.
func TestCookiesNotOnTheNotice_AreBoundToTheirFile(t *testing.T) {
	t.Parallel()
	if len(cookiesNotOnTheNotice) == 0 {
		t.Fatal("PREMISE: no omission to test")
	}
	for name, ex := range cookiesNotOnTheNotice {
		src := `const x = "` + name + `"`
		if cookies, _ := cookieLiteralsIn(ex.file, src); len(cookies) != 1 || cookies[0] != name {
			t.Fatalf("PREMISE: the scanner does not read %q as a cookie name (%v)", name, cookies)
		}
		if _, err := os.Stat(filepath.Join("..", "..", ex.file)); err != nil {
			t.Errorf("%q is bound to %s, which does not exist", name, ex.file)
		}
		if !offTheNoticeIn(ex.file, name) {
			t.Errorf("%q in its own file %s is not omitted", name, ex.file)
		}
		for _, other := range []string{filepath.Join("internal", "handler", "cookies.go"), filepath.Join("internal", "operatorauth", "flow.go"), "x.go"} {
			if offTheNoticeIn(other, name) {
				t.Errorf("%q in %s is omitted from the notice; its own file's literal is the omitted one", name, other)
			}
		}
	}
}

// TestCookieNameScanner_CatchesANewCookie is the negative control: a seventh cookie
// added tomorrow must be visible to the scan above.
func TestCookieNameScanner_CatchesANewCookie(t *testing.T) {
	t.Parallel()
	for _, s := range []string{
		`const newThingCookieName = "tappa_new_thing"`,
		`http.SetCookie(w, &http.Cookie{Name: "tappa_ad_tracker", Value: v})`,
		`	name := "tappa_preferences"`,
		`const OperatorTheme = "__Host-taptime_op_theme"`,
	} {
		if cookieNameLiteral.FindString(s) == "" {
			t.Errorf("the cookie-name scanner would not see %q, so a cookie declared that "+
				"way could ship undisclosed", s)
		}
	}
}

// cookieWriter is the function that actually writes one cookie: which file it is
// in, and the name of the method whose body carries the http.Cookie literal.
type cookieWriter struct {
	file   []string
	method string
}

// cookieWriters maps each disclosed cookie to the code that writes it.
//
// ⚠️ IT IS A HAND-WRITTEN MAPPING AND IT IS BOUNDED BY ONE THAT IS NOT.
// TestCookieNotice_ListsExactlyTheCookiesTheProductSets derives the SET of cookie
// names from the source of every package that writes one, so a seventh cookie
// fails there; this map only says WHERE each of them is written, and the test
// below refuses a notice row with no entry here. A new cookie therefore cannot
// reach the page without somebody naming its writer.
var cookieWriters = map[string]cookieWriter{
	"tappa_session":       {[]string{"internal", "session", "cookie.go"}, "Set"},
	"tappa_admin_session": {[]string{"internal", "adminauth", "cookie.go"}, "set"}, // T183: Set and SetIssued both write through set
	"tappa_activation":    {[]string{"internal", "handler", "cookies.go"}, "set"},
	"tappa_activated":     {[]string{"internal", "handler", "cookies.go"}, "setDone"},
	// The three short panel cookies all go through ONE setter, which is why they
	// share a writer: adminCookies.set takes the name as a parameter and applies
	// the same attributes to all three.
	"tappa_admin_login":   {[]string{"internal", "handler", "logincontext.go"}, "set"},
	"tappa_admin_choice":  {[]string{"internal", "handler", "logincontext.go"}, "set"},
	"tappa_admin_confirm": {[]string{"internal", "handler", "logincontext.go"}, "set"},
	// M14-18: the e-mail verification link's cookie, through the same setter.
	"tappa_admin_verify": {[]string{"internal", "handler", "logincontext.go"}, "set"},
	// M14-22: the link by e-mail's cookie, through the same setter.
	"tappa_admin_link": {[]string{"internal", "handler", "logincontext.go"}, "set"},
	// Issue #37: the app connection request's cookie, through the short setter (ADR 0047 §4.2).
	"tappa_oauth_request": {[]string{"internal", "handler", "logincontext.go"}, "set"},
	// M14-15: the invitation link's cookie (its own narrow path, like the recovery link's).
	"tappa_admin_invite": {[]string{"internal", "handler", "admininvites.go"}, "setInviteLink"},
	// T173: the address change link's cookie (the short setter) and the undo page's (its own path).
	"tappa_admin_email_change": {[]string{"internal", "handler", "logincontext.go"}, "set"},
	"tappa_admin_email_undo":   {[]string{"internal", "handler", "accountemail.go"}, "setEmailUndo"},
	// The two the sign-up wizard sets (M7-02). They share a setter for the same
	// reason the three above do: signupCookies.set takes the name as a parameter and
	// applies the same attributes to both.
	"tappa_signup":       {[]string{"internal", "handler", "signupstate.go"}, "set"},
	"tappa_signup_state": {[]string{"internal", "handler", "signupstate.go"}, "set"},
	// M14-17: the registration link's cookie, its own writer (a narrower Path, the link's page).
	"tappa_signup_claim": {[]string{"internal", "handler", "signupconfirm.go"}, "setConfirmCookie"},
	// The two the recovery flow sets (M7-04 phase B), and they name DIFFERENT
	// writers, which is the disclosure this map exists to keep honest. The
	// synchronizer cookie goes through the shared adminCookies.set like the three
	// above; the one carrying the recovery LINK has its own writer because it has a
	// NARROWER Path — /admin/reset/new rather than /admin — so the raw token does not
	// ride along on every authenticated panel request for an hour. If both had stayed
	// on one writer the Scope column would have disclosed the wrong path for one of
	// them, silently.
	"tappa_admin_reset":      {[]string{"internal", "handler", "logincontext.go"}, "set"},
	"tappa_admin_reset_link": {[]string{"internal", "handler", "logincontext.go"}, "setResetLink"},
	// M16-20: the live QR screen's session, its own writer (its own Path, the screen page).
	"tappa_screen": {[]string{"internal", "liveqr", "session.go"}, "Set"},
	// M16-54: the native app's view, its own writer (a session cookie on "/").
	"tappa_app_view": {[]string{"internal", "handler", "appview.go"}, "set"},
	// M16-51: the staff app password page's link cookie, its own writer (its own Path, the page).
	"tappa_staff_password_link": {[]string{"internal", "handler", "staffpassword.go"}, "setLink"},
	// M16-55: "Delete a business account"'s step cookie.
	"tappa_account_deletion": {[]string{"internal", "handler", "accountdeletion.go"}, "setStep"},
}

var (
	cookieLiteralRE = regexp.MustCompile(`(?s)http\.SetCookie\(w, &http\.Cookie\{(.*?)\n\t\}\)`)
	cookieFieldRE   = regexp.MustCompile(`(?m)^\s*(\w+):\s*(.+?),\s*$`)
)

// setCookieAttrs extracts the http.Cookie literal written by file's `method` and
// returns its field assignments as written.
func setCookieAttrs(t *testing.T, w cookieWriter) map[string]string {
	t.Helper()
	src := repoFile(t, w.file...)
	// The setter, from its receiver line to the closing brace at column 0.
	fnRE := regexp.MustCompile(`(?s)\nfunc \([^)]*\) ` + regexp.QuoteMeta(w.method) + `\(.*?\n\}`)
	body := fnRE.FindString(src)
	if body == "" {
		t.Fatalf("no func %s in %s; the cookie notice's attributes are derived from it",
			w.method, filepath.Join(w.file...))
	}
	lit := cookieLiteralRE.FindStringSubmatch(body)
	if lit == nil {
		t.Fatalf("func %s in %s no longer writes an http.Cookie literal this test can read",
			w.method, filepath.Join(w.file...))
	}
	out := map[string]string{}
	for _, m := range cookieFieldRE.FindAllStringSubmatch(lit[1], -1) {
		out[m[1]] = strings.TrimSpace(m[2])
	}
	return out
}

// TestCookieNotice_FlagsAndScopeMatchTheCookieTheCodeWrites.
//
// 🔴 THE LIFETIMES WERE PINNED AND THESE TWO COLUMNS WERE NOT, ON A LEGAL DOCUMENT.
// An audit measured the gap: Flags was a flat constant in marketing.go and two
// rows' Scope was a mirror, and the only thing checking either was "is it
// non-empty". A seventh cookie carrying SameSite=Strict, or a Path change in
// internal/session, would have left /legal/cookies quietly WRONG — the same drift
// the price and the lifetimes are held against, on the one page that carries a
// legal consequence.
//
// So every attribute the notice prints is now read out of the http.Cookie literal
// that writes it.
func TestCookieNotice_FlagsAndScopeMatchTheCookieTheCodeWrites(t *testing.T) {
	t.Parallel()
	rows := cookieNotice()
	if len(rows) < 6 {
		t.Fatalf("the notice carries %d row(s); this test would pass over almost nothing", len(rows))
	}
	for _, row := range rows {
		w, ok := cookieWriters[row.Name]
		if !ok {
			t.Errorf("%s is disclosed on /legal/cookies and no writer is named for it, so its "+
				"attributes and its scope are unchecked. Add it to cookieWriters.", row.Name)
			continue
		}
		attrs := setCookieAttrs(t, w)
		where := filepath.Join(w.file...) + " " + w.method

		// --- Flags -------------------------------------------------------------
		// The notice claims HttpOnly, SameSite=Lax and Secure. Each is compared
		// with what the literal assigns.
		if got := attrs["HttpOnly"]; got != "true" {
			t.Errorf("%s: the notice says HttpOnly and %s writes HttpOnly: %s", row.Name, where, got)
		}
		if got := attrs["SameSite"]; got != "http.SameSiteLaxMode" {
			t.Errorf("%s: the notice says SameSite=Lax and %s writes SameSite: %s.\n"+
				"The cookie notice is a legal disclosure; either the code or the page is "+
				"wrong, and a visitor cannot tell which.", row.Name, where, got)
		}
		// Secure must be BOUND TO THE CODEC rather than a literal. `Secure: false`
		// would ship a credential over plain http while the page promised otherwise.
		sec := attrs["Secure"]
		if !strings.Contains(sec, "ecure()") {
			t.Errorf("%s: the notice says Secure is set outside development and %s writes "+
				"Secure: %s, which is not the codec's own decision", row.Name, where, sec)
		}
		for _, claim := range []string{"HttpOnly", "SameSite=Lax", "Secure"} {
			if !strings.Contains(row.Flags, claim) {
				t.Errorf("%s: the code writes %s and the notice's Flags column (%q) does not "+
					"say so", row.Name, claim, row.Flags)
			}
		}

		// --- Scope -------------------------------------------------------------
		// The Path as WRITTEN, resolved through the one constant it may name.
		wantPath := map[string]string{
			`"/"`:                  "/",
			"CookiePath":           adminauth.CookiePath,
			"adminauth.CookiePath": adminauth.CookiePath,
			// M7-02. The wizard's two cookies are scoped away from both the tap
			// surface and the panel, which is the property the Scope column discloses.
			"signupCookiePath": signupCookiePath,
			// M7-04. The recovery LINK cookie is narrower than every other panel
			// cookie: it is the only one carrying a §4.7 secret, so it is scoped to
			// the single route that reads it.
			"adminResetLinkCookiePath": adminResetLinkCookiePath,
			// M14-17. The registration LINK cookie: the confirmation page alone.
			"signupConfirmPath": signupConfirmPath,
			// M14-15. The invitation LINK cookie, scoped to the one page that reads it.
			"adminInvitePath": adminInvitePath,
			// T173. The address change's UNDO link cookie, scoped to its own page.
			"emailUndoPath": emailUndoPath,
			// M16-20. The live QR screen's session: the screen page alone.
			"ScreenCookiePath": liveqr.ScreenCookiePath,
			// M16-54. The native app's view: every page the app opens.
			"appViewCookiePath": appViewCookiePath,
			// M16-51. The staff app password LINK cookie, scoped to its own page.
			"staffPasswordPagePath": staffPasswordPagePath,
			"accountDeletionPath":   accountDeletionPath,
		}[attrs["Path"]]
		if wantPath == "" {
			t.Errorf("%s: %s writes Path: %s, which this test cannot resolve. Resolve it here "+
				"rather than leaving the notice's scope column unchecked.", row.Name, where, attrs["Path"])
			continue
		}
		if row.Scope != wantPath {
			t.Errorf("%s: %s sends the cookie to %q and the notice tells visitors %q.\n"+
				"Scope is the difference between a cookie that accompanies the tap pages "+
				"and one that only reaches the dashboard.", row.Name, where, wantPath, row.Scope)
		}
	}
}

// TestSetCookieAttrReader_SeesTheFieldsItIsAskedFor is the negative control for the
// parser above: a reader that returned an empty map would make every comparison in
// that test compare "" with "" and pass.
func TestSetCookieAttrReader_SeesTheFieldsItIsAskedFor(t *testing.T) {
	t.Parallel()
	for name, w := range cookieWriters {
		attrs := setCookieAttrs(t, w)
		for _, field := range []string{"Name", "Path", "MaxAge", "HttpOnly", "Secure", "SameSite"} {
			if attrs[field] == "" {
				t.Errorf("%s: the reader saw no %s in %s's cookie literal, so any assertion "+
					"about it is vacuous", name, field, filepath.Join(w.file...))
			}
		}
	}
}

var maxAgeLiteralRE = regexp.MustCompile(`cookieMaxAgeSeconds\s*=\s*([0-9\s*]+?)\n`)

// TestCookieNotice_LifetimesMatchTheCodeThatWritesThem.
//
// Four of the six lifetimes are constants in THIS package and cannot drift -- the
// notice uses them directly. The employee session's year and the panel session's
// twelve hours are unexported in internal/session and internal/adminauth, and
// handler.Marketing mirrors them. This re-reads both literals and compares, so the
// mirrors are held by arithmetic rather than by the comment beside them.
func TestCookieNotice_LifetimesMatchTheCodeThatWritesThem(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		file   []string
		mirror int
		what   string
	}{
		{[]string{"internal", "session", "cookie.go"}, sessionCookieMaxAge, "the employee session cookie"},
		{[]string{"internal", "adminauth", "cookie.go"}, adminSessionCookieMaxAge, "the panel session cookie"},
	} {
		src := repoFile(t, tc.file...)
		m := maxAgeLiteralRE.FindStringSubmatch(src)
		if m == nil {
			t.Errorf("%s no longer declares cookieMaxAgeSeconds in a shape this test can "+
				"read; the cookie notice mirrors that number and cannot be left unchecked",
				filepath.Join(tc.file...))
			continue
		}
		got, ok := evalProduct(m[1])
		if !ok {
			t.Errorf("%s declares cookieMaxAgeSeconds as %q, which this test cannot evaluate", filepath.Join(tc.file...), m[1])
			continue
		}
		if got != tc.mirror {
			t.Errorf("%s: %s lasts %d seconds; the cookie notice says %d (%s). The notice "+
				"mirrors an unexported constant, so the two have to be compared rather "+
				"than trusted.", filepath.Join(tc.file...), tc.what, got, tc.mirror,
				humanSeconds(tc.mirror))
		}
	}

	// The four this package owns, printed from the constants themselves. Asserted
	// so a wrong FORMATTER cannot make a right number read wrongly.
	//
	// ⚠️ THE WORD "FOUR" WAS TRUE OF THE PROSE AND FALSE OF THE TABLE: this listed
	// three of them and left adminConfirmMaxAge unasserted, so the one cookie whose
	// lifetime is derived from a TTL rather than written as a literal was the one
	// nothing checked. It is here now.
	for _, tc := range []struct {
		sec  int
		want string
	}{
		{int(activationCookieCeiling.Seconds()), "30 days"},
		{adminLoginCookieMaxAge, "15 minutes"},
		{adminChoiceCookieMaxAge, "5 minutes"},
		{adminConfirmMaxAge, "10 minutes"},
		{sessionCookieMaxAge, "365 days"},
		{adminSessionCookieMaxAge, "12 hours"},
		{90, "90 seconds"},
		{3600, "1 hour"},
		{86400, "1 day"},
		{60, "1 minute"},
	} {
		if got := humanSeconds(tc.sec); got != tc.want {
			t.Errorf("humanSeconds(%d) = %q, want %q", tc.sec, got, tc.want)
		}
	}
}

// evalProduct evaluates "365 * 24 * 60 * 60" and nothing more adventurous.
func evalProduct(expr string) (int, bool) {
	n := 1
	for _, part := range strings.Split(expr, "*") {
		v, err := strconv.Atoi(strings.TrimSpace(part))
		if err != nil {
			return 0, false
		}
		n *= v
	}
	return n, true
}

// sortedCookieNames renders the derived set for an error message, in a stable
// order. It is not result_test.go's sortedKeys: that one takes a set (map to bool)
// and this map carries WHERE each name was found, which is the half of the message
// that tells somebody which file to open.
func sortedCookieNames(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k, where := range m {
		out = append(out, k+" ("+where+")")
	}
	sort.Strings(out)
	return out
}

// --- the animation --------------------------------------------------------------

// TestLanding_ReducedMotionLeavesTheDocketVisible is the card's
// prefers-reduced-motion criterion, checked as a SAFETY property rather than as the
// presence of a media query.
//
// 🔴 THE HAZARD IS NOT "the animation still plays". It is that the animation fades
// in from zero opacity, so the WRONG way to respect the preference -- declare the
// animation, then switch it off in a `reduce` block -- leaves a reader looking at
// an invisible card the moment that second rule is dropped, reordered or renamed.
// The rule is therefore declared only inside `no-preference`, and this asserts
// exactly that: every mention of the class in the stylesheet is inside such a
// block. A reader who asks for less motion, and any browser that does not support
// the query at all, gets the card painted normally.
func TestLanding_ReducedMotionLeavesTheDocketVisible(t *testing.T) {
	t.Parallel()
	checked := 0
	for _, f := range [][]string{
		{"web", "static", "css", "input.css"},
		{"web", "static", "css", "app.css"},
	} {
		p := filepath.Join(append([]string{"..", ".."}, f...)...)
		raw, err := os.ReadFile(p)
		if err != nil {
			// app.css is built by `make css` and is gitignored, so it is absent in CI.
			// input.css is committed and its absence is a real failure.
			if strings.HasSuffix(p, "app.css") {
				t.Logf("SKIPPING the compiled stylesheet: %s is not built here (make css)", p)
				continue
			}
			t.Fatalf("reading %s: %v", p, err)
		}
		// 🔴 COMMENTS ARE STRIPPED FIRST AND THE FIRST VERSION OF THIS TEST DID NOT
		// DO IT — measured, on the very file it guards. Both halves below count
		// braces, and a comment that carries neither a brace nor a semicolon makes
		// the prelude that follows it read as prose rather than as an at-rule, so the
		// enclosing @media disappeared and this reported a correct stylesheet as
		// broken. It is the same step dashboard_test.go's ink-tone scan takes over
		// the same file, for the same reason.
		css := cssCommentRE.ReplaceAllString(string(raw), " ")
		idx := strings.Index(css, "docket-print")
		if idx < 0 {
			t.Errorf("%s carries no docket-print rule at all; the hero's one animation is "+
				"either gone or renamed, and this test is guarding nothing", p)
			continue
		}
		checked++
		for ; idx >= 0; idx = indexFrom(css, "docket-print", idx+1) {
			rules := enclosingAtRules(css, idx)
			if !containsSubstring(rules, "prefers-reduced-motion") ||
				!containsSubstring(rules, "no-preference") {
				t.Errorf("%s mentions docket-print outside a "+
					"`prefers-reduced-motion: no-preference` block (enclosing at-rules: %v).\n"+
					"The animation fades in from zero opacity, so a rule that exists outside "+
					"that block needs a second rule to undo it -- and a reader who asks for "+
					"less motion must never be shown an invisible card.", p, rules)
				break
			}
		}
		// AND NOTHING SWITCHES IT OFF UNDER `reduce`, which is the shape that would
		// make the visible state depend on a second rule surviving. .tap-button
		// legitimately uses such a block, so the match is on the CONDITION being the
		// reduce one — spelled with its colon, because "prefers-reduced-motion"
		// contains the substring "reduce" and the first version of this check
		// therefore flagged the no-preference block as its own opposite.
		for _, block := range splitAtRuleBodies(css, "prefers-reduced-motion") {
			if !reduceConditionRE.MatchString(block.condition) {
				continue
			}
			if strings.Contains(block.body, "docket-print") {
				t.Errorf("%s switches docket-print off inside a `reduce` block. That is the "+
					"shape this rule was written to avoid: it makes the visible state "+
					"depend on a second rule surviving.", p)
			}
		}
	}
	if checked == 0 {
		t.Fatal("no stylesheet was checked; this test measured nothing")
	}
}

// reduceConditionRE matches the reduce arm of the preference query and NOT the
// no-preference arm. The colon is what separates them: without it, "reduce" is a
// substring of "prefers-reduced-motion" and every block matches.
var reduceConditionRE = regexp.MustCompile(`prefers-reduced-motion\s*:\s*reduce`)

func indexFrom(s, sub string, from int) int {
	if from >= len(s) {
		return -1
	}
	i := strings.Index(s[from:], sub)
	if i < 0 {
		return -1
	}
	return from + i
}

func containsSubstring(list []string, sub string) bool {
	for _, s := range list {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

// enclosingAtRules returns the @-rule preludes open at byte offset idx, outermost
// first. It counts braces from the start of the file, which is enough for a
// stylesheet and needs no CSS parser.
func enclosingAtRules(css string, idx int) []string {
	var stack []string
	start := 0
	for i := 0; i < idx && i < len(css); i++ {
		switch css[i] {
		case '{':
			prelude := strings.TrimSpace(css[start:i])
			if j := strings.LastIndexAny(prelude, "};"); j >= 0 {
				prelude = strings.TrimSpace(prelude[j+1:])
			}
			stack = append(stack, prelude)
			start = i + 1
		case '}':
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
			start = i + 1
		}
	}
	out := make([]string, 0, len(stack))
	for _, s := range stack {
		if strings.HasPrefix(s, "@") {
			out = append(out, s)
		}
	}
	return out
}

type atRuleBlock struct{ condition, body string }

// splitAtRuleBodies returns every at-rule whose prelude contains name, with its
// body. Brace-counted, same limitation and same sufficiency as above.
func splitAtRuleBodies(css, name string) []atRuleBlock {
	var out []atRuleBlock
	for i := 0; i < len(css); {
		j := indexFrom(css, "@media", i)
		if j < 0 {
			break
		}
		open := strings.Index(css[j:], "{")
		if open < 0 {
			break
		}
		open += j
		condition := strings.TrimSpace(css[j:open])
		depth, k := 1, open+1
		for ; k < len(css) && depth > 0; k++ {
			switch css[k] {
			case '{':
				depth++
			case '}':
				depth--
			}
		}
		if strings.Contains(condition, name) {
			out = append(out, atRuleBlock{condition: condition, body: css[open+1 : max(open+1, k-1)]})
		}
		i = open + 1
	}
	return out
}

// TestLegalPages_NavigationMarksTheCurrentDocumentAndWhatIsNotInForce is M12-46's
// document navigation and header, over the served pages: each page marks itself and
// only itself current, every document without a published text carries the "Not in
// force yet" mark and a published one does not, and the header's "Start free" goes to
// the wizard the handler mounts.
//
// Since LP-11 the page marks itself in two places: the document navigation, and the
// public chrome's footer, whose Legal column marks the document being read as it marks
// any page. So the navigation must mark exactly this page, and no mark anywhere on the
// page may point at another one.
func TestLegalPages_NavigationMarksTheCurrentDocumentAndWhatIsNotInForce(t *testing.T) {
	t.Parallel()
	texts := newFakeTexts()
	texts.put("privacy", "Kebab Factory Ltd is the controller of this fictional example.")
	r := marketingRouterWithTexts(t, texts)
	current := regexp.MustCompile(`<a\b[^>]*\bhref="([^"]*)"[^>]*aria-current="page"`)
	for _, p := range pages.LegalPages {
		body := mustFetchMarketing(t, r, p.Path)
		got := current.FindAllStringSubmatch(between(body, `<nav aria-label="Legal documents"`, "</nav>"), -1)
		if len(got) != 1 || got[0][1] != p.Path {
			t.Errorf("%s: the document navigation marks %v as the current document, want exactly %s", p.Path, got, p.Path)
		}
		all := current.FindAllStringSubmatch(body, -1)
		for _, m := range all {
			if m[1] != p.Path {
				t.Errorf("%s marks %s as the current page", p.Path, m[1])
			}
		}
		if len(all) != 2 {
			t.Errorf("%s carries %d current-page mark(s); want the navigation's and the footer's", p.Path, len(all))
		}
		for _, q := range pages.LegalPages {
			_, marked := withoutNavMark(body, q.Path)
			if want := q.Path != "/legal/privacy"; marked != want {
				t.Errorf("%s: the navigation's %s entry says not in force = %v, want %v",
					p.Path, q.Path, marked, want)
			}
		}
		if !regexp.MustCompile(`<a\b[^>]*\bhref="` + regexp.QuoteMeta(signupPath) + `"[^>]*>\s*Start free\s*</a>`).MatchString(body) {
			t.Errorf("%s offers no \"Start free\" to %s", p.Path, signupPath)
		}
	}
	// The cookie notice prints the shared attributes once, from the rows themselves.
	body := mustFetchMarketing(t, r, cookieNoticePath)
	flags := pages.AllFlags(cookieNotice())
	if flags == "" {
		t.Fatal("the cookie rows no longer share one attribute set; this check would read nothing")
	}
	if !strings.Contains(screenText(t, body), "Every cookie is "+flags) {
		t.Errorf("the cookie notice does not state the attributes every cookie shares (%q)", flags)
	}
}
