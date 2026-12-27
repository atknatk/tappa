// Package operator is the platform operator's HTTP surface (M10; ADR 0020 §4, ADR 0021
// §3.6): the sign-in with its TOTP step, the enrollment, the sign-out and the console's
// front page (OP-8), Taptime's legal texts (OP-10, legal.go), the tenant list, its search
// and one tenant's overview (OP-11, tenants.go), one tenant's plaque inventory (OP-13,
// plaques.go), the operator's own audit log (OP-14, audit.go), one tenant's billing months
// (OP-12, billing.go), one tenant's VAT number and its re-check with VIES (OP-16, vat.go),
// the holdings and their memberships (M11 API-1a, holdings.go), one tenant's suspension and its
// lifting (OP-15 C, suspension.go), on the operator's own host, and
// the two 503 states OP-7 shipped.
//
// 🔴 IT IS NOT internal/handler, AND THE PACKAGE BOUNDARY IS THE POINT. ADR 0021 §3.6:
// the customer panel does not import the operator's packages. internal/handler is the
// customer panel; this package is a different one, so the rule is an import edge that
// does or does not exist rather than a convention inside one package
// (internal/handler's TestCustomerPanel_ImportsNoOperatorPackage pins the edge).
//
// WHAT IT SERVES. The operator's database role has five definers in 00026 --
// op_touch_session, op_record_auth_event, op_open_session, op_complete_enrollment,
// op_close_session --, three in 00027 -- op_begin_read, op_read_legal_versions,
// op_publish_legal --, two in 00029 -- op_read_tenants, op_read_tenant_detail, the two
// that read a tenant --, one in 00030 -- op_read_tenant_plaques, a tenant's plaques -- and
// one in 00031 -- op_read_audit, the operator's own audit log (00029, 00030 and 00031 also
// replaced op_begin_read, and 00031 op_record_auth_event; read from the five migrations).
// So the routes are the sign-in, the TOTP step, the enrollment, the sign-out, /operator
// itself, /operator/legal (OP-10), /operator/tenants with /operator/tenants/{id} (OP-11),
// /operator/tenants/{id}/plaques (OP-13), /operator/audit (OP-14) and
// /operator/tenants/{id}/billing (OP-12's B phase: 00032 added op_read_tenant_billing and
// replaced op_begin_read and op_read_audit once more) and /operator/tenants/{id}/vat (OP-16's B
// phase: 00034 added op_read_tenant_vat and op_record_vat_check, the first op_* that changes a
// tenant); /operator/holdings with its two membership routes (M11 API-1a: 00042 added
// op_create_holding, op_add_holding_member, op_remove_holding_member and op_read_holdings, and
// replaced op_begin_read and op_read_audit); and POST /operator/tenants/{id}/suspend and
// …/reinstate (OP-15's C phase: 00063 added op_suspend_tenant and op_reinstate_tenant, and the
// suspension to the overview's read). ADR 0020 §4's platform-wide
// /operator/billing is not registered (the orchestrator's K12-1 (a):
// TestSurface_TheScreensOfLaterTasksAreNotMounted drives it), and the renders of screens()
// do not link to it (TestOperatorScreens_EveryActionAndLinkIsAMountedRoute).
package operator

import (
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/atknatk/tappa/internal/httpx"
	"github.com/atknatk/tappa/internal/operatorauth"
)

// Prefix is the operator surface's path (ADR 0020 §4: /operator and everything under
// it). It IS internal/httpx's OperatorPrefix -- one definition, because the customer
// half of the host gate (httpx) and this surface must agree on which paths are the
// operator's (TestSurface_ThePrefixIsTheRoutersPrefix).
const Prefix = httpx.OperatorPrefix

// Surface is mounted on the router like every other feature (httpx.Mounter).
//
// ITS ZERO VALUE IS THE SAFE STATE: no Authenticator means "not configured", and an
// unconfigured surface answers 503 on every /operator path (Off). The configured state
// is reached through New, which refuses what it cannot do without -- so a Surface that
// was declared and not filled is not mistaken for a working one. The
// third state, Unavailable, is also a 503: configured, but the operator's database could
// not be reached at start-up.
type Surface struct {
	// auth is the operator's Authenticator, built once by cmd/tappa and held here for
	// the life of the process (m10-platform.md, OP-4 block, OP-7 rule (3): the
	// *Authenticator is what is held; operatorauth.Config is never kept as a value).
	auth *operatorauth.Authenticator
	// legalStore and texts are the legal screen's (legal.go): the operator database's
	// version list and publication, and the public pages' snapshot with its refresh.
	legalStore LegalStore
	texts      LegalTexts
	// tenantStore is the tenant screens' (tenants.go): the operator database's tenant
	// list and tenant overview, each a two-phase read.
	tenantStore TenantStore
	// plaqueStore is the plaque screen's (plaques.go): one tenant's plaque inventory, a
	// two-phase read.
	plaqueStore PlaqueStore
	// auditStore is the audit screen's (audit.go): a page of the operator's own audit log,
	// a two-phase read.
	auditStore AuditStore
	// billingStore is the billing screen's (billing.go): a page of one tenant's billing
	// months, a two-phase read.
	billingStore BillingStore
	// vatStore and vies are the VAT screen's (vat.go): one tenant's number and verdict, a
	// two-phase read, and the recording of VIES's answer; and the VIES client, the sign-up
	// wizard's own, adapted by cmd/tappa.
	vatStore VATStore
	vies     VATChecker
	// holdingStore is the holdings screen's (holdings.go): the holdings and their memberships,
	// a two-phase read, and the three one-phase writes of a membership.
	holdingStore HoldingStore
	// work is K-19's set (tenantapi.go, NoticeWorkTo): an accepted API open notices its business.
	// nil -- never handed one -- notices nothing.
	work WorkNoticer
	// suspensionStore is the overview's two writes' (suspension.go): suspending the tenant and
	// lifting the suspension, one statement each.
	suspensionStore SuspensionStore
	// appStore and secrets are the app registry's (apps.go, issue #37): the registry's read and four
	// writes, and the client secret's minting and hash under TAPPA_OAUTH_HMAC_KEY.
	appStore OAuthClientStore
	secrets  ClientSecrets
	// deletionStore and erasure are the business deletion requests' (deletions.go, M16-55): the requests'
	// ticketed read and three void writes, and the one id pair handed to the application side after an
	// approval or "Run the erasure" (a no-op until M16-61 -- erasureOrNone).
	deletionStore DeletionRequestStore
	erasure       ErasureNotice
	// host is TAPPA_OPERATOR_HOST, validated by internal/config: the host gate's
	// comparison (httpx.OnHost).
	host string
	// origin is the operator host's web origin -- the scheme and port of
	// TAPPA_BASE_URL with the operator host in it (operatorOrigin). sameOriginGate
	// compares a request's Origin with it, and the enrollment page's script-src names
	// a path under it.
	origin string
	log    *slog.Logger
	// sessions is the per-session request budget (sessionGate), reads the per-session
	// READ budget (spendRead, OP-13), viesAsks the per-session VIES budget (spendVIES, OP-16)
	// and signOuts sign-out's own per-address ceiling (logoutGate). All four are
	// httpx.Limiter, the panel's primitive; the numbers are below Mount.
	sessions *httpx.Limiter
	reads    *httpx.Limiter
	viesAsks *httpx.Limiter
	signOuts *httpx.Limiter
	// originRefusals counts sameOriginGate's refusals under ONE process-wide key, so
	// the first of each window is logged at WARN and the rest at Debug.
	originRefusals *httpx.Limiter
	// unavailable distinguishes Unavailable from Off: both answer 503, and the body
	// must not say "not configured" about a surface that is.
	unavailable bool
}

// Off is the surface of a deployment with no operator configuration: every request
// under Prefix answers 503 with a named reason (ADR 0020 §4, ADR 0021 §4), and nothing
// else on the router changes.
func Off() *Surface { return &Surface{} }

// Unavailable is the surface of a deployment whose operator configuration is complete
// but whose operator database could not be reached at start-up (cmd/tappa logs why):
// /operator answers 503 as Off does, with a body that does not claim "not configured",
// and the customer product serves as usual. The process does not retry; a restart
// after the cause is fixed is what brings the surface up (deploy/README.md, the
// operator surface runbook).
func Unavailable() *Surface { return &Surface{unavailable: true} }

// New is the configured surface. It refuses the values a configured surface cannot do
// without rather than degrade to Off silently: the Authenticator, the legal screen's
// store and texts, the tenant screens' store, the plaque screen's store, the audit
// screen's store, the billing screen's store, the VAT screen's store, the holdings screen's store
// (M11 API-1a), the suspension's store (OP-15 C) and the VAT screen's VIES client, the operator
// host, a base URL it can take the operator origin's scheme and port from, and a logger.
func New(auth *operatorauth.Authenticator, legalStore LegalStore, tenantStore TenantStore, plaqueStore PlaqueStore,
	auditStore AuditStore, billingStore BillingStore, vatStore VATStore, holdingStore HoldingStore,
	suspensionStore SuspensionStore, appStore OAuthClientStore, deletionStore DeletionRequestStore, secrets ClientSecrets,
	vies VATChecker, texts LegalTexts, erasure ErasureNotice, host, baseURL string, log *slog.Logger) (*Surface, error) {
	if auth == nil {
		return nil, errors.New("operator: a configured surface needs its Authenticator")
	}
	if legalStore == nil {
		return nil, errors.New("operator: a configured surface needs its legal store (the operator database)")
	}
	if tenantStore == nil {
		return nil, errors.New("operator: a configured surface needs its tenant store (the operator database)")
	}
	if plaqueStore == nil {
		return nil, errors.New("operator: a configured surface needs its plaque store (the operator database)")
	}
	if auditStore == nil {
		return nil, errors.New("operator: a configured surface needs its audit store (the operator database)")
	}
	if billingStore == nil {
		return nil, errors.New("operator: a configured surface needs its billing store (the operator database)")
	}
	if vatStore == nil {
		return nil, errors.New("operator: a configured surface needs its VAT store (the operator database)")
	}
	if holdingStore == nil {
		return nil, errors.New("operator: a configured surface needs its holding store (the operator database)")
	}
	if suspensionStore == nil {
		return nil, errors.New("operator: a configured surface needs its suspension store (the operator database)")
	}
	if appStore == nil {
		return nil, errors.New("operator: a configured surface needs its app registry store (the operator database)")
	}
	if deletionStore == nil {
		return nil, errors.New("operator: a configured surface needs its deletion request store (the operator database)")
	}
	if secrets == nil {
		return nil, errors.New("operator: a configured surface needs the client secret minter (TAPPA_OAUTH_HMAC_KEY)")
	}
	if vies == nil {
		return nil, errors.New("operator: a configured surface needs its VIES client")
	}
	if texts == nil {
		return nil, errors.New("operator: a configured surface needs the legal texts' snapshot")
	}
	if host == "" {
		return nil, errors.New("operator: a configured surface needs TAPPA_OPERATOR_HOST")
	}
	if log == nil {
		return nil, errors.New("operator: a configured surface needs a logger")
	}
	origin, err := operatorOrigin(baseURL, host)
	if err != nil {
		return nil, err
	}
	return &Surface{
		auth:            auth,
		legalStore:      legalStore,
		texts:           texts,
		tenantStore:     tenantStore,
		plaqueStore:     plaqueStore,
		auditStore:      auditStore,
		billingStore:    billingStore,
		vatStore:        vatStore,
		vies:            vies,
		holdingStore:    holdingStore,
		suspensionStore: suspensionStore,
		appStore:        appStore,
		deletionStore:   deletionStore,
		erasure:         erasureOrNone(erasure),
		secrets:         secrets,
		host:            host,
		origin:          origin,
		log:             log,
		sessions:        httpx.NewLimiter(sessionLimit, sessionPeriod),
		reads:           httpx.NewLimiter(readLimit, readPeriod),
		viesAsks:        httpx.NewLimiter(viesLimit, viesPeriod),
		signOuts:        httpx.NewLimiter(signOutLimit, signOutPeriod),
		// limit 0: the window's first refusal is the first over the limit.
		originRefusals: httpx.NewLimiter(0, originRefusalPeriod),
	}, nil
}

// operatorOrigin is the operator host's web origin: TAPPA_BASE_URL's scheme and port
// with the operator host in place of its host -- https://ops.taptime.mt in production
// (base https://taptime.mt), http://ops.localhost:8080 in development (base
// http://localhost:8080).
//
// WHY DERIVED AND NOT A FIFTH VARIABLE. The operator host is served by the SAME process
// on the SAME listener behind the SAME ingress as the customer product, so its scheme
// and port are the customer product's; a separate origin variable would be one more
// value that can disagree with the deployment it describes. A default port (443 for
// https, 80 for http) is dropped: a browser serialises Origin without it.
//
// The base URL must parse with an http or https scheme. config.Load refuses any other shape
// (backlog T5), so this branch serves a base handed in without Load, and a bad value refuses
// the boot here too.
func operatorOrigin(baseURL, host string) (string, error) {
	u, err := url.Parse(baseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", errors.New("operator: TAPPA_BASE_URL must be an http or https URL; the operator origin takes its " +
			"scheme and port (the value is not repeated here)")
	}
	port := u.Port()
	if (u.Scheme == "https" && port == "443") || (u.Scheme == "http" && port == "80") {
		port = ""
	}
	origin := u.Scheme + "://" + host
	if port != "" {
		origin += ":" + port
	}
	return origin, nil
}

// Configured reports whether this surface was built by New.
func (s *Surface) Configured() bool { return s != nil && s.auth != nil }

// Mount registers the surface's routes.
//
// OFF OR UNAVAILABLE: Prefix and the paths under it answer 503 -- OP-7's two states;
// measured on the methods, paths and hosts TestSurface_OffAnswers503UnderThePrefixAndNowhereElse
// and TestHostGate_TheUnavailableSurfaceKeepsItsAnswerOnEveryHost drive.
//
// CONFIGURED: the operator routes, each behind the chain ADR 0020 §4 orders (routes.go).
func (s *Surface) Mount(r chi.Router) {
	if s.Configured() {
		s.mount(r)
		return
	}
	body := offBody
	if s != nil && s.unavailable {
		body = unavailableBody
	}
	h := serviceUnavailable(body)
	r.Handle(Prefix, h)
	r.Handle(Prefix+"/*", h)
}

// The two 503 bodies name the fault and no value: the unconfigured state has none to
// name, and the unavailable one keeps its cause in the process log, which is the
// operator's channel -- not a page any stranger can fetch.
const (
	offBody = "503 operator surface not configured: this deployment sets none of the TAPPA_OPERATOR_* " +
		"variables, so there is no operator sign-in here. The customer product is unaffected.\n"
	unavailableBody = "503 operator surface unavailable: it is configured, but its database could not be " +
		"reached when this process started. The customer product is unaffected.\n"
)

// serviceUnavailable answers 503 with body. no-store, because a cached 503 would
// outlive the state that caused it; nosniff, because the body is text and must stay
// text.
//
// The 503 is DECLARED designed (httpx.AnswerAsDesigned, 2c): it is this state answering
// as built, not the server failing, so the access log writes no ERROR record for it and
// deploy/README.md's 5xx rule cannot be paged by anyone fetching /operator. The state
// itself is logged once, at start-up, by cmd/tappa. (The CONFIGURED surface's 503s --
// a database fault during a sign-in -- are not declared and are recorded as usual.)
func serviceUnavailable(body string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpx.AnswerAsDesigned(r, http.StatusServiceUnavailable)
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(body))
	})
}

// THE SURFACE'S OWN BUDGETS. The flood, work, account and enrollment budgets are
// operatorauth's (limits.go, OP-6); these three are the HTTP surface's, on the panel's
// primitive (httpx.Limiter), sized for ADR 0020's population -- one to three people --
// and the window of sameOriginGate's log line.
const (
	// sessionLimit: REQUESTS per operator SESSION past the session predicate -- ADR 0020
	// §4's "oturum bütçesi kimlikten sonra (anahtarı oturumdur)", the panel's
	// sessionGate. Keyed on the session's id, so spending it takes that session's
	// cookie. sessionGate charges one unit per request after the predicate, so it bounds
	// the requests one session gets past the gate to a handler -- not the predicate's
	// database work. Measured: one session, 101 console requests from 101 addresses ->
	// 100 x 200, 1 x 429 and 101 predicate calls (TestSessionGate_ABudgetPerSession).
	// The predicate's work per address is bounded by the flood gate in front: an
	// exhausted address with a live cookie gets 429 and 0 store calls
	// (TestFloodGate_AnExhaustedAddressReachesNoConsolePredicate).
	//
	// SINCE OP-13 PHASE B IT COUNTS REQUESTS AND NOTHING ELSE. From OP-10 to OP-11 a read
	// charged this budget a second unit (it costs two definer transactions), and OP-11
	// re-derived the number to 200 for that; the read's second unit is now its own budget,
	// readLimit below, so a read costs one unit of each and this number went back to
	// OP-10's 100, re-derived by requests:
	//
	//	one operator x (~30 reads -- readLimit's model below
	//	                + ~5 console views + ~2 publications
	//	                + ~3 refused or malformed requests)     ~40 requests per window
	//	x ~2.5 headroom                                          100
	//
	// It has to stay above readLimit: at 60 reads a session still has 40 requests for the
	// console, a publication or a refused form. Measured on one session: 60 reads of the
	// five read routes, 5 more refused by the read budget, then the console until the
	// 101st request is the gate's 429
	// (TestReadBudget_TheReadsOfEveryScreenShareOneBudgetPerSession).
	//
	// OP-14 PHASE B RE-COUNTED IT WITH THE AUDIT LOG, AND IT STANDS. The log adds no request
	// that is not a read or one of its refusals, so the three windows of readLimit's comment
	// below are, in requests:
	//
	//	a support window      ~30 reads + ~5 console + ~2 publications + ~3 refused   ~40 -> 2.5 headroom
	//	an audit review       ~20 reads + ~5 console + ~3 refused                     ~28 -> 3.6
	//	the two mixed         ~38 reads + ~5 console + ~2 publications + ~3 refused   ~48 -> 2.08
	//
	// Measured on one session: 30 plaque views and 30 views of the audit log (GET and POST
	// alike) are 60 x 200, the 61st audit view of either method is 429 from the read budget,
	// and the session's 101st request is the gate's 429
	// (TestAuditBudget_EachViewIsOneReadOfTheSessionsSharedBudget).
	//
	// OP-12 PHASE B ADDED A TENANT'S BILLING MONTHS, AND IT STANDS. A billing view is a read
	// and its refusals are requests like the others', so the billing windows of readLimit's
	// comment are, in requests:
	//
	//	a billing check     ~20 reads + ~5 console + ~3 refused                       ~28 -> 3.6
	//	support + billing   ~40 reads + ~5 console + ~2 publications + ~3 refused      ~50 -> 2.0
	//
	// Measured on one session: 20 plaque views, 20 billing GETs and 20 billing POSTs are 60 x
	// 200, the 61st billing view of either method is 429 from the read budget, and the
	// session's 101st request is the gate's 429
	// (TestBillingBudget_EachViewIsOneReadOfTheSessionsSharedBudget).
	//
	// OP-16 PHASE B ADDED A TENANT'S VAT RE-CHECK, AND IT STANDS. A re-check is three requests
	// and three reads -- the screen (GET), the ask (POST) and the screen again after it (the
	// POST's 303 lands on a GET) -- and its refusals are requests like the others', so the VAT
	// windows of readLimit's comment are, in requests:
	//
	//	a VAT check         ~25 reads + ~5 console + ~3 refused                       ~33 -> 3.0
	//	support + VAT       ~39 reads + ~5 console + ~2 publications + ~3 refused      ~49 -> 2.04
	//
	// Measured on one session: TestVATBudget_ARecheckIsThreeReadsAndOneVIESUnit.
	//
	// M11 API-1a ADDED THE HOLDINGS, AND IT STANDS. A membership change is two requests and one
	// read -- the write (POST, no read) and the list after it (its 303 lands on a GET that reads)
	// -- and a refused form is one request and one read (the list again), so the holdings window
	// of readLimit's comment is, in requests:
	//
	//	a holdings session  ~8 writes + ~8 lists after them + ~2 views + ~3 refused   ~21 -> 4.7
	//	support + holdings  ~40 reads + ~5 writes + ~5 console + ~3 refused         ~53 -> 1.89
	//
	// Measured on one session: TestHoldingsBudget_AViewIsOneReadAndAWriteIsNone.
	// OP-15 PHASE C ADDED A TENANT'S SUSPENSION AND ITS LIFTING, AND IT STANDS. Either write is ONE
	// request and no read (it reads nothing; ADR 0025 §5: "yazma bir istek birimidir"); its 303
	// lands on the overview, which is a read like any other. A suspension is a rare act -- a
	// payment chased, a breach, an incident, a request -- so its window, in requests, is
	//
	//	a suspension case   ~10 reads (the list, the overview, its plaques and audit log,
	//	                    the overview after each write) + ~3 writes (suspend, a reason
	//	                    changed, reinstate) + ~5 console + ~3 refused             ~21 -> 4.8
	//	support + one case  ~40 reads + ~3 writes + ~5 console + ~3 refused           ~51 -> 1.96
	//
	// and the read budget below needs no new window: each write's own read is the overview's.
	// Measured on one session: TestSuspensionBudget_AWriteIsOneRequestAndNoRead.
	//
	// WHAT THE TWO NUMBERS BOUND IN THE DATABASE. A read request is THREE definer
	// transactions -- sessionGate's op_touch_session, op_begin_read and op_read_* (the leak
	// test's harvest counts all three) -- so the requests the two budgets ADMIT in a window
	// are at most 100 predicate calls and 60 reads (120 more definer transactions, 60
	// 'read' rows). A request either budget refuses has already run the predicate (Verify
	// runs before both charges), so the predicate's own work is bounded per address by the
	// flood gate, not by these numbers -- the first paragraph's point.
	sessionLimit  = 100
	sessionPeriod = 10 * time.Minute

	// readLimit: READS per operator SESSION (OP-11 phase B's hand-over, built in OP-13
	// phase B) -- every request whose handler makes a two-phase op_* read: legalPage,
	// listTenants (the list and every page of a search), tenantOverview, tenantPlaques,
	// (OP-14) readAudit (the audit log's first page and every filter or page after it),
	// (OP-12) readBilling (a tenant's billing months, every page), (OP-16) readVAT (a
	// tenant's VAT screen and every ask of VIES from it) and (M11 API-1a) readHoldings (the
	// holdings list, every page of it, and a refused holdings form that shows it again; the three
	// holding writes read nothing).
	// The handler charges it ONCE, after the request's own refusals and before the store
	// call (spendRead), so a malformed id, a refused term, page or form spends no read.
	// Keyed on the session's id, like sessionLimit.
	//
	//	one operator x (~4 support cases x ~5 reads (a list or search page, a second
	//	                search, an overview, its plaques, one Back that re-sends the
	//	                search)                                   ~20
	//	                + ~5 legal page views (open, publish -> the screen again, check)
	//	                + ~5 more list pages)                     ~30 reads per window
	//	x 2 headroom                                              60
	//
	// THE MODEL IS AN ESTIMATE, NOT A MEASUREMENT OF USE (there is no usage data of the
	// operator surface yet), and it is not OP-11's: that one counted ~15 overviews and ~15
	// list or search pages in a window -- an operator walking tenant after tenant -- and with
	// ~10 plaque views added it is ~45 reads, against which 60 is 1.33 headroom. Under that
	// walk, a sweep of more than about 30 tenants (an overview and its plaques each) in one
	// window answers 429 and waits for the next. That is the narrower ceiling's price; the
	// orchestrator's brief asked for this shape (60 per 10 minutes, headroom at least 2 by
	// the derivation it is written with).
	//
	// ITS COST, A STOLEN SESSION COOKIE: 60 reads per window -- at most 3 000 list rows (60
	// pages of 50), or 60 plaque inventories of at most 200 plaques (12 000 plaque rows), or
	// a mix -- each leaving one 'read' row in operator_audit_log, and 40 more requests that
	// read nothing. (OP-11's 200 let it make 100 reads.) A fixed window lets a burst of
	// twice that straddle the boundary (httpx.Limiter's own limit, its doc comment).
	//
	// OP-14 PHASE B ADDED THE AUDIT LOG'S READS AND KEPT THE NUMBER, re-derived with a
	// second kind of window: reviewing the log is not a support case, and the larger of the
	// two windows sets the ceiling --
	//
	//	a support window (above)                                       ~30 reads
	//	an audit review: ~1 first page + ~4 kinds filtered
	//	                 + ~10 older pages + one support case (~5)     ~20 reads
	//	x 2 headroom over the larger                                   60
	//
	// A window that mixes them -- a support window with a look at the log after each of its
	// ~4 cases (a first page and one filter: ~8 reads) -- is ~38 reads, against which 60 is
	// 1.58 headroom; OP-11's walk above stays the narrowest (1.33). Again an estimate, not a
	// measurement of use. A stolen cookie's 60 reads may now be 60 pages of the log: at most
	// 3 000 audit rows a window (60 pages of 50), each view itself one more 'read' row.
	//
	// OP-12 PHASE B ADDED A TENANT'S BILLING MONTHS AND KEPT THE NUMBER, with a third kind of
	// window built on the card's line of ~10 billing views:
	//
	//	a support window (above)                                         ~30 reads
	//	a billing check: ~10 billing views (a handful of tenants, a page
	//	                 or two each) + their ~5 overviews + ~5 list or
	//	                 search pages                                    ~20 reads
	//	x 2 headroom over the larger                                     60
	//
	// A window that mixes them -- a support window that also opens the billing of each of its
	// ~4 cases and pages back through ~6 more -- is ~40 reads, against which 60 is 1.5
	// headroom (the audit mix above: 1.58; OP-11's walk stays the narrowest, 1.33). Again an
	// estimate, not a measurement of use. A stolen cookie's 60 reads may now be 60 billing
	// pages: at most 720 months of counts and amounts a window, each view one more 'read' row
	// naming the tenant. A billing read is bounded in time as well (db.TenantBillingReadTimeout,
	// 15 s), so 60 of them hold the database for at most 15 minutes of statement time a window
	// -- on today's rosters, seconds.
	//
	// OP-16 PHASE B ADDED A TENANT'S VAT SCREEN AND KEPT THE NUMBER. Every view of it is a
	// read, and so is every ask: the POST reads the number it sends to VIES through its own
	// audited read (the orchestrator's K16-1), and its 303 lands on a GET that reads again. A
	// re-check is therefore THREE reads (the screen, the ask, the screen after it), one unit of
	// the VIES budget below and, when VIES answers, one write. A fourth kind of window:
	//
	//	a support window (above)                                         ~30 reads
	//	a VAT check: ~5 re-checks (a handful of tenants whose verdict
	//	             is wrong or missing, a retry after an outage)
	//	             x 3 reads + their ~5 overviews + ~5 list pages      ~25 reads
	//	x 2 headroom over the larger                                     60
	//
	// A window that mixes them -- a support window that also re-checks three of its tenants --
	// is ~39 reads, against which 60 is 1.54 headroom (OP-11's walk stays the narrowest, 1.33).
	// Again an estimate, not a measurement of use. A stolen cookie's 60 reads may now be 60 VAT
	// views: 60 numbers a window, each view one more 'read' row naming the tenant; its asks are
	// bounded first by viesLimit below.
	//
	// M11 API-1a ADDED THE HOLDINGS AND KEPT THE NUMBER. A view of the list is a read; a write is
	// not, and the list its 303 lands on is. A fifth kind of window, setting up a group:
	//
	//	a support window (above)                                         ~30 reads
	//	a holdings session: ~2 holdings created and ~6 memberships
	//	                    changed, each followed by the list (~8),
	//	                    ~2 more views, ~5 overviews to copy the
	//	                    businesses' ids from                         ~15 reads
	//	x 2 headroom over the larger                                     60
	//
	// A window that mixes them -- a support window that also sets up one group -- is ~38 reads,
	// against which 60 is 1.58 headroom (OP-11's walk stays the narrowest, 1.33). Again an
	// estimate, not a measurement of use. A stolen cookie's 60 reads may now be 60 pages of the
	// list: at most 12 000 membership rows a window (60 pages of 200 -- each a holding, a business's
	// name, timezone and API code), each view one more 'read' row; its writes are bounded by
	// sessionLimit alone, and each leaves the operator's row naming the holding.
	//
	// NO READ-THEN-WRITE WINDOW: Charge is one locked increment that returns the count, and
	// the refusal is decided on the count it returned -- measured with 100 concurrent reads
	// of one session: 60 reach the store, 40 answer 429
	// (TestReadBudget_ConcurrentReadsOfOneSessionStopAtTheLimit).
	readLimit  = 60
	readPeriod = 10 * time.Minute

	// viesLimit: VIES LOOKUPS per operator SESSION (OP-16 phase B; the orchestrator's K16-5) --
	// every POST /operator/tenants/{id}/vat that reaches the VIES call. recheckVAT charges it
	// ONCE, after the read and the format check and before the call (spendVIES), so a refused
	// session, a malformed id, an unknown tenant and a number VIES does not take spend none --
	// the sign-up wizard's outbound budget's rule (internal/handler/signupratelimit.go: "charged
	// only when a lookup actually happens"). Keyed on the session's id, like the two above.
	//
	//	one operator x (~3 support cases that need a fresh answer
	//	                + ~2 retries after VIES did not answer)        ~5 lookups per window
	//	x 2 headroom                                                    10
	//
	// THE MODEL IS AN ESTIMATE, NOT A MEASUREMENT OF USE (the operator surface has none yet). A
	// sweep of more than ten tenants' verdicts in one window answers 429 and waits for the next
	// -- the ceiling's price, and the point: a VIES lookup is an outbound request from this
	// deployment's address to a third party, the same address the sign-up wizard asks from
	// (20 per address per window there), and VIES refuses an address that asks too fast
	// (IP_BLOCKED and the *_MAX_CONCURRENT_REQ codes, which OP-16C reads as no answer).
	//
	// ITS COST, A STOLEN SESSION COOKIE: 10 outbound VIES lookups per window, each also one of
	// the session's 60 reads and one 'read' row naming the tenant, and each answered one a
	// 'tenant_vat_checked' row and, when the number still matched, a row in the tenant's own
	// audit log. A fixed window lets a burst of twice that straddle the boundary (httpx.Limiter).
	// Measured on one session: the eleventh lookup of a window is 429 with no VIES call, while
	// the read budget beside it keeps its own count
	// (TestVATBudget_ARecheckIsThreeReadsAndOneVIESUnit).
	viesLimit  = 10
	viesPeriod = 10 * time.Minute

	// signOutLimit: the per-address ceiling of a sign-out that carries a session cookie
	// (requireOperator answers a cookieless one first). The panel measured why sign-out
	// does not share the flood budget (internal/handler/adminlogin.go, the sign-out
	// group): a third party sharing the operator's rate key (one NAT, one IPv6 /64) who
	// spent the shared budget would make the operator's own sign-out answer 429. So
	// sign-out charges the flood budget without being refused by it, and logoutGate
	// refuses past ten times that number -- the panel's ratio and the panel's weaker
	// invariant: a third party who sends this many cookie-bearing sign-outs in a window
	// makes the operator's answer 429 (routes.go, mount;
	// TestLogout_PastTheCeilingTheBrowserStillForgetsTheSession).
	//
	//	floodLimit (operatorauth, 300 per 10 min) x 10            3000
	//
	// COST: a cookie-bearing sign-out is one definer call (op_close_session); 3000 per
	// window per address bounds it.
	signOutLimit  = 3000
	signOutPeriod = 10 * time.Minute

	// originRefusalPeriod is the window of sameOriginGate's WARN record (routes.go):
	// the window's first refusal is the WARN. The key is a constant, so the window is
	// process-wide.
	originRefusalPeriod = 10 * time.Minute
	originRefusalKey    = "origin"
)
