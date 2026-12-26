// Package api is the integration API's /v1 surface (M11 API-4; ADR 0028 §3, §8, §10, §13): its own
// host, the Bearer chain, the JSON error contract, the body bound, Idempotency-Key, the suspension
// checkpoint and the hand-written OpenAPI document. The endpoints mount into the authenticated group
// Mount builds: PUT /v1/locations/{ref} (API-5, locations.go) and the employee endpoints (API-6,
// employees.go), GET /v1/punches (API-7, punches.go), GET /v1/directory (API-8, directory.go) and
// GET /v1/timesheets (API-14, timesheets.go) and GET /v1/manual-records (M17-53, manualrecords.go);
// beside them, without a key, the OpenAPI document and the integration guide (API-12, guide.go).
//
// 🔴 IT IMPORTS NO PANEL. Like internal/handler/operator, this package is a surface of its own:
// it does not import internal/handler (the customer panel, the tap) and internal/handler does not
// import it (TestPackage_ImportsNoPanelAndNoPanelImportsIt). It sets no cookie and reads none -- the
// API host carries no cookie at all (the panel's and the tap's are host-bound), so there is no
// CSRF surface here (§13).
//
// 🔴 IT LOGS NO CREDENTIAL. The Authorization header is read once, by the chain, and deleted from
// the request before anything after the chain runs; the key travels as apikey.Token and its hash as
// apikey.Checked, both of which print a placeholder. A log line here carries a tenant or key id and
// an error at most (TestChain_NothingOfTheKeyReachesALogOrAResponse).
package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"
	"slices"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/apikey"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/httpx"
	"github.com/atknatk/tappa/internal/oauth"
)

// Prefix is the surface's path: httpx.APIPrefix, the one the router's half of the host gate reads.
const Prefix = httpx.APIPrefix

// The buckets (ADR 0028 §3). Both are in-memory, like every bucket of this single-replica product
// (httpx.Limiter). The ADDRESS bucket sits between the shape check and the resolver, so a flood of
// well-shaped junk keys costs the database at most addressLimit lookups per period per address; it
// also meters the unauthenticated openapi.yaml. The KEY bucket sits after the resolver: one leaked
// key, from however many addresses, is bounded too. An integration that synchronises a few thousand
// employees at the key bucket's rate takes minutes, which is the intended order of magnitude.
//
// An OAuth access token (issue #37, ADR 0047 §8.7) shares the ADDRESS bucket with the keys (Reserve,
// Keep on a refusal, Refund on an acceptance -- chain.go) and has two identity buckets: per GRANT, the
// key's number, and per APP across all its grants -- 6000/min, five addresses' worth of the address
// bucket: what an anonymous caller can already produce from five addresses, and no more for one app
// the operator approved.
const (
	addressLimit  = 1200
	addressPeriod = time.Minute
	keyLimit      = 600
	keyPeriod     = time.Minute
	grantLimit    = 600
	grantPeriod   = time.Minute
	clientLimit   = 6000
	clientPeriod  = time.Minute
)

// Keychain is the Bearer chain's blocks (*apikey.Authenticator), declared at the consumer (§7).
type Keychain interface {
	Check(t apikey.Token) (apikey.Checked, error)
	Resolve(ctx context.Context, c apikey.Checked) (apikey.Principal, error)
	Touch(ctx context.Context, p apikey.Principal) (bool, error)
}

// Grants is the OAuth access token's half of the chain (*oauth.Server; issue #37, ADR 0047 §8.1),
// declared at the consumer (§7).
type Grants interface {
	CheckAccess(v oauth.Value) (oauth.CheckedAccess, error)
	ResolveAccess(ctx context.Context, c oauth.CheckedAccess) (oauth.Access, error)
	TouchGrant(ctx context.Context, tenantID, grantID uuid.UUID) (bool, error)
}

// Writer is the write runner (*apikey.Writes).
type Writer interface {
	Run(ctx context.Context, req apikey.WriteRequest, work apikey.WorkFunc) (apikey.Outcome, bool, error)
}

// WorkNoticer is K-19's set of "tenants with work" (internal/webhook's worker): an authenticated
// request puts the key's tenant into it (ADR 0028 §6). It must not block.
type WorkNoticer interface {
	Notice(tenant uuid.UUID)
}

// Config is what New needs. Every field but the limits is required.
type Config struct {
	// Host is TAPPA_API_HOST: /v1 answers on it alone.
	Host string
	Keys Keychain
	// Grants resolves OAuth access tokens (*oauth.Server -- the authorization server the panel's
	// consent and the token endpoint share).
	Grants     Grants
	Writes     Writer
	Suspension Suspension
	Work       WorkNoticer
	// Locations is the venue domain (*tenant.Venues -- the panel's own) behind PUT /v1/locations.
	Locations Locations
	// Employees is the employee domain (*tenant.Staff -- the panel's own) behind /v1/employees.
	Employees Employees
	// Employment is the same domain's employment (*tenant.Staff) behind /v1/employees/{ref}/employment (M17-43).
	// Optional: without it the sub-resource answers the unknown-route 404, as it does for a business it is closed to.
	Employment Employment
	// Punches is the punch feed's reader (*tenant.PunchFeed) behind GET /v1/punches.
	Punches Punches
	// Directory is the directory's reader (*tenant.EmployeeDirectory) behind GET /v1/directory.
	Directory Directory
	// Timesheets is the report engine's timesheet read (*ledger.Reader -- the panel's own) behind
	// GET /v1/timesheets (API-14, ADR 0046).
	Timesheets Timesheets
	// ManualRecords is the same reader's manual records (*ledger.Reader) behind GET /v1/manual-records (M17-53).
	// Optional: without it every business answers the closed switch's 404, the answer a business whose switch is
	// closed gets.
	ManualRecords ManualRecords
	// Shifts is the same reader's shift plan (*ledger.Reader) behind GET /v1/shifts (M17-44).
	Shifts Shifts
	// Leave is the approved leave's reader (*leave.Service) behind GET /v1/leave (M17-45, mounted with migration 00175).
	// Optional: without it -- or without Employment, whose gate it shares -- every business answers the closed gate's
	// 404.
	Leave Leave
	// Weeks is the week lock (*worklock.Service) behind PUT /v1/locations/{ref}/weeks/{monday} (M17-47, mounted with
	// migration 00176). Optional: without it -- or without Employment, whose gate it shares -- every business answers
	// the closed gate's 404.
	Weeks Weeks
	// ShiftPlan is the plan's writer (*shifts.Service) behind PUT /v1/employees/{ref}/shifts (M17-44b, mounted with
	// migrations 00177 and 00178), and PlanEntries the reader of the slices one write created (*ledger.Reader).
	// Optional: without either -- or without Employment, whose gate it shares -- every business answers the closed
	// gate's 404.
	ShiftPlan   ShiftPlan
	PlanEntries PlanEntries
	// Business is the business card's reader (*tenant.BusinessCard) behind GET /v1/business (issue
	// #37, ADR 0047 §8.4).
	Business Business
	// DeactivationBudget is K-25's hourly budget per key; zero means tenant.DefaultDeactivationBudget
	// (20). A test lowers it.
	DeactivationBudget int
	Log                *slog.Logger
	// The buckets; zero means the shipped value. A test shrinks them.
	AddressLimit, KeyLimit, GrantLimit, ClientLimit     int
	AddressPeriod, KeyPeriod, GrantPeriod, ClientPeriod time.Duration
	// Extensions add routes to /v1 (extension.go): the sandbox build's simulation and nothing else.
	// The production build passes none.
	Extensions []Extension
}

// Surface is the /v1 surface.
type Surface struct {
	host        string
	keys        Keychain
	grants      Grants
	writes      Writer
	suspension  Suspension
	work        WorkNoticer
	locations   Locations
	employees   Employees
	employment  Employment
	punches     Punches
	directory   Directory
	timesheets  Timesheets
	manual      ManualRecords
	shifts      Shifts
	leaves      Leave
	weeks       Weeks
	plan        ShiftPlan
	planEntries PlanEntries
	business    Business
	budget      int
	byAddress   *httpx.Limiter
	byKey       *httpx.Limiter
	byGrant     *httpx.Limiter
	byClient    *httpx.Limiter
	extensions  []Extension
	log         *slog.Logger
	// testRoutes are routes a test mounts into the authenticated group (export_test.go). nil in
	// production: the shipped surface has no route a test invented.
	testRoutes func(r chi.Router)
}

// New builds the surface. A missing dependency or an empty host is refused: an API that answered
// without its chain, its runner or its checkpoint would be worse than none.
func New(c Config) (*Surface, error) {
	switch {
	case c.Host == "":
		return nil, errors.New("api: no host (TAPPA_API_HOST); without one there is no API to build")
	case c.Keys == nil:
		return nil, errors.New("api: nil keychain")
	case c.Grants == nil:
		return nil, errors.New("api: nil OAuth access token resolver")
	case c.Writes == nil:
		return nil, errors.New("api: nil write runner")
	case c.Suspension == nil:
		return nil, errors.New("api: nil suspension checkpoint")
	case c.Work == nil:
		return nil, errors.New("api: nil work set")
	case c.Locations == nil:
		return nil, errors.New("api: nil venue domain")
	case c.Employees == nil:
		return nil, errors.New("api: nil employee domain")
	case c.Punches == nil:
		return nil, errors.New("api: nil punch feed")
	case c.Directory == nil:
		return nil, errors.New("api: nil directory")
	case c.Timesheets == nil:
		return nil, errors.New("api: nil timesheet reader")
	case c.Shifts == nil:
		return nil, errors.New("api: nil shift plan reader")
	case c.Business == nil:
		return nil, errors.New("api: nil business reader")
	case slices.Contains(c.Extensions, nil):
		return nil, errors.New("api: nil extension")
	}
	log := c.Log
	if log == nil {
		log = slog.Default()
	}
	pick := func(v, def int) int {
		if v <= 0 {
			return def
		}
		return v
	}
	pickd := func(v, def time.Duration) time.Duration {
		if v <= 0 {
			return def
		}
		return v
	}
	return &Surface{
		host: c.Host, keys: c.Keys, grants: c.Grants, writes: c.Writes, suspension: c.Suspension, work: c.Work, locations: c.Locations,
		employees: c.Employees, employment: c.Employment, punches: c.Punches, directory: c.Directory, timesheets: c.Timesheets, manual: c.ManualRecords, shifts: c.Shifts, leaves: c.Leave, weeks: c.Weeks, plan: c.ShiftPlan, planEntries: c.PlanEntries, business: c.Business, budget: pick(c.DeactivationBudget, tenant.DefaultDeactivationBudget), log: log,
		byAddress:  httpx.NewLimiter(pick(c.AddressLimit, addressLimit), pickd(c.AddressPeriod, addressPeriod)),
		byKey:      httpx.NewLimiter(pick(c.KeyLimit, keyLimit), pickd(c.KeyPeriod, keyPeriod)),
		byGrant:    httpx.NewLimiter(pick(c.GrantLimit, grantLimit), pickd(c.GrantPeriod, grantPeriod)),
		byClient:   httpx.NewLimiter(pick(c.ClientLimit, clientLimit), pickd(c.ClientPeriod, clientPeriod)),
		extensions: slices.Clone(c.Extensions),
	}, nil
}

// Mount registers /v1. Every request passes, in order: the host gate (404 off the API host), the
// response headers, the body bound, the guard (a panic or a missed deadline is 503); then either
// the address bucket alone (the public documents: openapi.yaml and the two guides) or the whole chain
// and then the write's query rule (everything else: writesTakeNoQuery refuses a query string on every
// route that is not a GET). Unknown paths and methods answer the JSON 404.
func (s *Surface) Mount(r chi.Router) {
	r.Route(Prefix, func(r chi.Router) {
		r.Use(s.hostGate, s.headers, s.bodyBound, s.guard)
		r.NotFound(s.notFound)
		r.MethodNotAllowed(s.notFound)
		r.Group(func(r chi.Router) {
			r.Use(s.addressOnly)
			r.Get(openAPIPath, s.openAPI)
			r.Get(guidePath, s.serveGuide(guideEnglish))
			r.Get(guideTRPath, s.serveGuide(guideTurkish))
			for _, e := range s.extensions {
				e.MountPublic(r)
			}
		})
		r.Group(func(r chi.Router) {
			r.Use(s.authenticate, s.scopeGate, s.writesTakeNoQuery)
			r.Get(businessPath, s.getBusiness)
			r.Put(locationPath, s.putLocation)
			r.Put(weeksPath, s.putWeek)
			r.Get(employeesPath, s.listEmployees)
			r.Get(employeePath, s.getEmployee)
			r.Put(employeePath, s.putEmployee)
			r.Delete(employeePath, s.deleteEmployee)
			r.Post(employeeResend, s.resendActivation)
			r.Get(employmentPath, s.getEmployment)
			r.Put(employmentPath, s.putEmployment)
			r.Put(shiftsWritePath, s.putShifts)
			r.Get(punchesPath, s.listPunches)
			r.Get(directoryPath, s.listDirectory)
			r.Get(timesheetsPath, s.listTimesheets)
			r.Get(manualRecordsPath, s.listManualRecords)
			r.Get(shiftsPath, s.listShifts)
			r.Get(leavePath, s.listLeave)
			for _, e := range s.extensions {
				e.MountAuthenticated(r, s.write)
			}
			if s.testRoutes != nil {
				s.testRoutes(r)
			}
		})
	})
}

// hostGate is the /v1 half of the two-way host gate (ADR 0028 §13; httpx/apihost.go has the other):
// off the API host, /v1 is http.NotFound -- the router's own 404, the same bytes as any path no
// feature registered, so the main host does not even reveal that an API exists.
func (s *Surface) hostGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !httpx.OnHost(r, s.host) {
			http.NotFound(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// guard keeps /v1's two failures that no handler answers inside §8 (API-4 review, both lenses):
//
//	a panic     the router's Recoverer answers 500 with no body and no Content-Type; here the panic
//	            is logged WITH its stack (the request's context -- its request id; the Authorization
//	            header is already deleted by the chain, and a stack carries no header values) and
//	            answered 503 unavailable. http.ErrAbortHandler is re-raised: it is net/http's own
//	            "drop this connection", not a fault.
//	a deadline  the router's middleware.Timeout writes 504 with no body when a handler returns having
//	            written nothing after the request's deadline; here such a request is answered 503
//	            unavailable first, so Timeout's 504 is a superfluous WriteHeader.
//
// It is mounted AFTER bodyBound so http.MaxBytesReader is handed net/http's own writer (it signals a
// too-large body to the server through an unexported method a wrapper cannot carry).
//
// Either way, nothing is written when the handler already wrote a status: a second status line is
// impossible, and the access record keeps what the client got (TestGuard_PanicAndDeadlineAreSection8).
func (s *Surface) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gw := &guardWriter{ResponseWriter: w}
		defer func() {
			if v := recover(); v != nil {
				if v == http.ErrAbortHandler {
					panic(v)
				}
				s.log.ErrorContext(r.Context(), "api: a handler panicked", "panic", fmt.Sprint(v), "stack", string(debug.Stack()))
				if !gw.wrote {
					writeProblem(gw, problemUnavailable)
				}
				return
			}
			if !gw.wrote && r.Context().Err() != nil {
				writeProblem(gw, problemUnavailable)
			}
		}()
		next.ServeHTTP(gw, r)
	})
}

// guardWriter records whether a status was written.
type guardWriter struct {
	http.ResponseWriter
	wrote bool
}

func (g *guardWriter) WriteHeader(code int) {
	g.wrote = true
	g.ResponseWriter.WriteHeader(code)
}

func (g *guardWriter) Write(b []byte) (int, error) {
	g.wrote = true
	return g.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (g *guardWriter) Unwrap() http.ResponseWriter { return g.ResponseWriter }

// headers sets what every /v1 response carries: no caching (a response names a tenant's data), no
// sniffing, no referrer.
func (s *Surface) headers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

func (s *Surface) notFound(w http.ResponseWriter, _ *http.Request) { writeProblem(w, problemNotFound) }

// addressOnly meters a request by its client address (httpx.ClientIP -- the trusted-proxy rule of
// realip.go) and nothing else.
func (s *Surface) addressOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.chargeAddress(w, r) {
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Surface) chargeAddress(w http.ResponseWriter, r *http.Request) bool {
	if n := s.byAddress.Charge(httpx.RateKey(httpx.ClientIP(r))); n > s.byAddress.Limit() {
		writeProblem(w, rateLimited(s.byAddress.Period()))
		return false
	}
	return true
}

// unavailable answers 503 and logs the cause -- with the request's context (its request id), never
// with anything of the credential.
func (s *Surface) unavailable(w http.ResponseWriter, r *http.Request, what string, err error) {
	s.log.ErrorContext(r.Context(), "api: "+what, "err", err)
	writeProblem(w, problemUnavailable)
}
