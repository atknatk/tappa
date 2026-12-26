package main

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/apikey"
	"github.com/atknatk/tappa/internal/appdevice"
	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/domain/billing"
	"github.com/atknatk/tappa/internal/domain/checkin"
	"github.com/atknatk/tappa/internal/domain/claim"
	"github.com/atknatk/tappa/internal/domain/leave"
	"github.com/atknatk/tappa/internal/domain/ledger"
	"github.com/atknatk/tappa/internal/domain/legal"
	"github.com/atknatk/tappa/internal/domain/manual"
	"github.com/atknatk/tappa/internal/domain/review"
	"github.com/atknatk/tappa/internal/domain/shifts"
	"github.com/atknatk/tappa/internal/domain/signup"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/void"
	"github.com/atknatk/tappa/internal/handler"
	"github.com/atknatk/tappa/internal/handler/api"
	"github.com/atknatk/tappa/internal/handler/myleave"
	"github.com/atknatk/tappa/internal/handler/oauthapi"
	"github.com/atknatk/tappa/internal/handler/operator"
	"github.com/atknatk/tappa/internal/httpx"
	"github.com/atknatk/tappa/internal/invite"
	"github.com/atknatk/tappa/internal/session"
	"github.com/atknatk/tappa/internal/sun"
)

// approuter_test.go -- ADR 0025 §3, "Hangi yönlendirici yürünür" (OP-15 phase B): the
// application's routes are walked on the router appRouter composes -- the function
// run() serves -- with every feature built the way run() builds it, over a database
// that answers nothing. Building a feature runs no query, so nothing here needs
// Postgres, and the walk sees exactly the routes the binary mounts.

// errSilent is every answer silentDB gives.
var errSilent = errors.New("silentDB: this walk builds routers and never queries")

// silentDB satisfies every Database the features' constructors take (session, invite,
// audit, tenant, checkin, adminauth and its resets, ledger, review, manual, billing,
// signup, legal, sun's tag resolver): the union of *db.DB's methods those name. It is
// never called while routes are walked.
type silentDB struct{}

func (silentDB) WithTenant(context.Context, uuid.UUID, db.TxFunc) error { return errSilent }
func (silentDB) GetTagByUID(context.Context, string) (db.ResolvedTag, error) {
	return db.ResolvedTag{}, errSilent
}
func (silentDB) GetEmployeeBySessionHash(context.Context, string) (db.ResolvedSession, error) {
	return db.ResolvedSession{}, errSilent
}
func (silentDB) GetInviteByCodeHash(context.Context, string) (db.ResolvedInvite, error) {
	return db.ResolvedInvite{}, errSilent
}
func (silentDB) GetAdminByEmail(context.Context, string) ([]db.ResolvedAdmin, error) {
	return nil, errSilent
}
func (silentDB) GetAdminSessionByTokenHash(context.Context, string) (db.ResolvedAdminSession, error) {
	return db.ResolvedAdminSession{}, errSilent
}
func (silentDB) GetPasswordResetByTokenHash(context.Context, string) (db.ResolvedPasswordReset, error) {
	return db.ResolvedPasswordReset{}, errSilent
}
func (silentDB) Ping(context.Context) error { return errSilent }
func (silentDB) GetLiveQRDisplayByPairingCodeHash(context.Context, string) (db.ResolvedLiveQRPairing, error) {
	return db.ResolvedLiveQRPairing{}, errSilent
}
func (silentDB) GetLiveQRDisplayBySessionHash(context.Context, string) (db.ResolvedLiveQRSession, error) {
	return db.ResolvedLiveQRSession{}, errSilent
}
func (silentDB) GetLiveQRDisplayByID(context.Context, uuid.UUID) (db.ResolvedLiveQRDisplay, error) {
	return db.ResolvedLiveQRDisplay{}, errSilent
}
func (silentDB) ResolveStaffPasswordTargets(context.Context, string, []uuid.UUID, bool) ([]db.StaffPasswordTarget, error) {
	return nil, errSilent
}
func (silentDB) GetAppDeviceByID(context.Context, uuid.UUID) (db.ResolvedAppDevice, error) {
	return db.ResolvedAppDevice{}, errSilent
}

// Issue #37: the authorization server's three resolvers (oauth.Store).
func (silentDB) GetOAuthClient(context.Context, uuid.UUID, *string) (db.ResolvedOAuthClient, error) {
	return db.ResolvedOAuthClient{}, errSilent
}
func (silentDB) GetOAuthCodeByHash(context.Context, string) (db.ResolvedOAuthCode, error) {
	return db.ResolvedOAuthCode{}, errSilent
}
func (silentDB) GetOAuthTokenByHash(context.Context, string) (db.ResolvedOAuthToken, error) {
	return db.ResolvedOAuthToken{}, errSilent
}

// M14-17: the registration drafts' four calls (adminauth.SignupClaimDatabase).
func (silentDB) OpenSignupClaim(context.Context, string, string, []byte, string, time.Time) (uuid.UUID, error) {
	return uuid.Nil, errSilent
}
func (silentDB) GetSignupClaimByTokenHash(context.Context, string) (db.ResolvedSignupClaim, error) {
	return db.ResolvedSignupClaim{}, errSilent
}
func (silentDB) SweepSignupClaims(context.Context) (int, error) { return 0, errSilent }
func (silentDB) GetAPIKeyByHash(context.Context, string) (db.ResolvedAPIKey, error) {
	return db.ResolvedAPIKey{}, errSilent
}

// The identity sign-in's five (adminauth.Database, M14-07).
func (silentDB) ResolveIdentityByEmail(context.Context, string) (db.ResolvedIdentity, error) {
	return db.ResolvedIdentity{}, errSilent
}
func (silentDB) OpenIdentitySession(context.Context, uuid.UUID, uuid.UUID, string, db.PasswordHash) (db.IdentitySession, error) {
	return db.IdentitySession{}, errSilent
}
func (silentDB) IdentitySessionDecoy(context.Context) error { return errSilent }
func (silentDB) LinkLegacySession(context.Context, string, string) (db.LinkedMembership, error) {
	return db.LinkedMembership{}, errSilent
}
func (silentDB) RecordFailedIdentityLogin(context.Context, uuid.UUID, string) (bool, error) {
	return false, errSilent
}

// The session-keyed four and the legacy link's dual-write (adminauth.Database / ResetDatabase, M14-08).
func (silentDB) SwitchIdentitySession(context.Context, string, uuid.UUID, string) (db.IdentitySession, error) {
	return db.IdentitySession{}, errSilent
}
func (silentDB) IdentityMemberships(context.Context, string) ([]db.IdentityMembership, error) {
	return nil, errSilent
}
func (silentDB) RevokeIdentitySessions(context.Context, string, bool) (int, error) {
	return 0, errSilent
}
func (silentDB) IdentityPasswordForSession(context.Context, string) (db.PasswordHash, error) {
	return db.PasswordHash{}, errSilent
}
func (silentDB) SetIdentityPassword(context.Context, string, string) (int, error) {
	return 0, errSilent
}

// The account page's identity acts (M14-18).
func (silentDB) RequestIdentityVerification(context.Context, string, string) (db.IdentityVerification, error) {
	return db.IdentityVerification{}, errSilent
}
func (silentDB) VerifyIdentityEmail(context.Context, string, string) (bool, error) {
	return false, errSilent
}
func (silentDB) ConfirmWindow(context.Context, string) ([]db.ConfirmWindowRow, error) {
	return nil, errSilent
}
func (silentDB) KeepAll(context.Context, string) error { return errSilent }
func (silentDB) UnlinkMembership(context.Context, string, uuid.UUID) (db.UnlinkedMembership, error) {
	return db.UnlinkedMembership{}, errSilent
}
func (silentDB) RelinkMembership(context.Context, string, uuid.UUID) (uuid.UUID, error) {
	return uuid.Nil, errSilent
}
func (silentDB) RequestIdentityLink(context.Context, string, string) (db.IdentityVerification, error) {
	return db.IdentityVerification{}, errSilent
}
func (silentDB) LinkByEmail(context.Context, string, string) (db.LinkedByEmail, error) {
	return db.LinkedByEmail{}, errSilent
}
func (silentDB) RequestEmailChange(context.Context, string, db.PasswordHash, string, string) (db.EmailChangeRequest, error) {
	return db.EmailChangeRequest{}, errSilent
}
func (silentDB) ChangeEmail(context.Context, string, string, string) (db.ChangedEmail, error) {
	return db.ChangedEmail{}, errSilent
}
func (silentDB) RevertEmailChange(context.Context, string) (db.RevertedEmail, error) {
	return db.RevertedEmail{}, errSilent
}
func (silentDB) ConsumeIdentityRowReset(context.Context, string, string) (db.ConsumedIdentityRowReset, error) {
	return db.ConsumedIdentityRowReset{}, errSilent
}
func (silentDB) OpenIdentityReset(context.Context, uuid.UUID, string, time.Time, string, time.Duration) (db.OpenedIdentityReset, error) {
	return db.OpenedIdentityReset{}, errSilent
}
func (silentDB) WithdrawIdentityReset(context.Context, string) (bool, error) { return false, errSilent }
func (silentDB) ConsumeIdentityReset(context.Context, string, string) (db.ConsumedIdentityReset, error) {
	return db.ConsumedIdentityReset{}, errSilent
}
func (silentDB) GetIdentityResetByTokenHash(context.Context, string) (db.ResolvedIdentityReset, error) {
	return db.ResolvedIdentityReset{}, errSilent
}

// appFeatures is every feature appRouter takes, built as run() builds it, plus the
// feature names the walk attributes routes to.
type appFeatures struct {
	activation *handler.Activation
	tap        *handler.Tap
	app        *handler.App
	panel      *handler.AdminAuth
	logos      *handler.BrandLogos
	marketing  *handler.Marketing
	signupFlow *handler.Signup
	resetFlow  *handler.AdminReset
	ready      *handler.Health
	theme      *handler.BrandTheme
	operator   *operator.Surface
	// api and devTools are nil interfaces when off, exactly as run() hands them.
	api      httpx.Mounter
	devTools httpx.Mounter
	// oauth is the authorization server's surface (issue #37): on in both walks.
	oauth *oauthapi.Surface
	// appLinks mounts the files whose platform walkConfig configured: none off, both on.
	appLinks *handler.AppLinks
	// liveScreen is the live QR screen page (M16-20): a nil interface off, as run() hands it.
	liveScreen httpx.Mounter
	// myLeave is the browser's own leave request page (M17-56): on in both walks.
	myLeave *myleave.Page
	// staffPassword is the staff app password page (M16-51): a nil interface off, as run() hands it.
	staffPassword httpx.Mounter
	// accountDeletion is "Delete a business account" (M16-55): always mounted; its POST only with the owner
	// form on (walkConfig's on sets TAPPA_BUSINESS_DELETION).
	accountDeletion *handler.AccountDeletion
}

func (f appFeatures) router(cfg *config.Config) http.Handler {
	return appRouter(cfg, nil, f.activation, f.tap, f.app, f.panel, f.panel.InviteAcceptance(), f.panel.EmailUndo(), f.logos, f.marketing, f.signupFlow, f.resetFlow, f.ready, f.theme, f.operator, f.api, f.oauth, f.devTools, f.appLinks, f.liveScreen, f.myLeave, f.staffPassword, f.accountDeletion)
}

func (f appFeatures) named() []struct {
	name string
	m    httpx.Mounter
} {
	return []struct {
		name string
		m    httpx.Mounter
	}{
		{"activation", f.activation}, {"tap", f.tap}, {"app", f.app}, {"panel", f.panel}, {"invite", f.panel.InviteAcceptance()}, {"undo", f.panel.EmailUndo()}, {"logos", f.logos},
		{"marketing", f.marketing}, {"signup", f.signupFlow}, {"reset", f.resetFlow},
		{"ready", f.ready}, {"theme", f.theme}, {"operator", f.operator},
		{"api", f.api}, {"oauth", f.oauth}, {"devtools", f.devTools}, {"applinks", f.appLinks},
		{"livescreen", f.liveScreen}, {"myleave", f.myLeave}, {"staffpassword", f.staffPassword}, {"accountdeletion", f.accountDeletion},
	}
}

// walkConfig is a configuration every constructor accepts: keys of the right sizes,
// the decision engine's thresholds, and -- when on -- the three optional surfaces'
// settings: the operator surface's three, the integration API's host and key (M11
// API-4), and the dev-only tap simulator's opt-in on a loopback base URL (ADR 0026).
func walkConfig(t *testing.T, on bool) *config.Config {
	t.Helper()
	cfg := &config.Config{
		Env: config.EnvDev, BaseURL: "https://taptime.mt",
		SessionHMACKey: config.NewKey(randBytes(t, 32)), InviteHMACKey: config.NewKey(randBytes(t, 32)), TagKEK: config.NewKey(randBytes(t, 32)),
		APIKeyHMACKey: config.NewKey(randBytes(t, 32)), OAuthHMACKey: config.NewKey(randBytes(t, 32)),
		GPSRadiusMeters: 150, Debounce: 60 * time.Second, Freshness: 180 * time.Second, RetentionYears: 2,
	}
	if on {
		cfg.BusinessDeletion = true
		cfg.OperatorTOTPKEK, cfg.OperatorTokenHMACKey, cfg.OperatorHost = config.NewKey(randBytes(t, 32)), config.NewKey(randBytes(t, 32)), "ops.taptime.mt"
		cfg.APIHost = "api.taptime.mt"
		cfg.DevTools, cfg.BaseURL = true, "http://localhost:8080"
		// The panel identity flag (ADR 0031 §8): on, the panel mounts its identity surfaces, and
		// the walk must classify them too (M14-11).
		cfg.AdminIdentity = true
		// The native app's two association files (M16-08), with fake values of the right shapes.
		cfg.AppAppleTeamID = "ABCDE12345"
		cfg.AppAndroidSignerSHA256 = []string{"14:6D:E9:83:C5:73:06:50:D8:EE:B9:95:2F:34:FC:64:16:A0:83:42:E6:1D:BE:A8:8A:04:96:B2:3F:CF:44:E5"}
		// The live QR screens (M16-20): on, the panel mounts their two writes and the screen page
		// its three routes.
		cfg.LiveQRKey = config.NewKey(randBytes(t, 32))
		// The staff app password (M16-51): on, the app mounts the link request and the page its two routes.
		cfg.StaffPasswordTenants = config.NewStaffPasswordTenants(true)
	}
	return cfg
}

// buildAppFeatures mirrors run()'s construction, feature by feature, over silentDB.
// The encoder is nil (a deployment without an https base URL: the three relay routes
// are mounted either way), the reset channel is "none", and the panel gets the one option
// run() always passes (API keys -- NewAdminAuth refuses a configured key without it) and
// not the two it passes by deployment (e-mailed invitations, the webhook): mountWriting
// registers every route unconditionally and an option changes what a route DOES, not
// which routes exist.
// The integration API is built as openAPISurface builds it (that function takes the real
// pool, so its body is mirrored here -- the suspension reader included, tenant.WriteSuspension
// since API-4b) with no sandbox extension -- the production build's.
func buildAppFeatures(t *testing.T, cfg *config.Config, on bool) appFeatures {
	t.Helper()
	log := slog.New(slog.DiscardHandler)
	data := silentDB{}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	sessions, err := session.New(data, cfg)
	must(err)
	invites, err := invite.New(data, cfg)
	must(err)
	trail, err := audit.New(data)
	must(err)
	verifier := sun.NewVerifier(data, cfg.TagKEK, cfg.TagKEKPrevious)
	brandReader, err := tenant.NewBrandReader(data)
	must(err)
	activation, err := handler.NewActivation(invites, sessions, verifier, trail, brandReader, cfg, log)
	must(err)
	directory, err := tenant.NewDirectory(data, cfg.BusinessDayFrom)
	must(err)
	checkins, err := checkin.New(data, trail, cfg, log)
	must(err)
	entries, err := manual.NewRecorder(data, trail, log)
	must(err)
	claims, err := claim.New(data, trail, entries, cfg.BusinessDayFrom, log)
	must(err)
	tap, err := handler.NewTap(verifier, directory, sessions, checkins, claims, activation, trail, cfg, log)
	must(err)
	devices, err := appdevice.New(data)
	must(err)
	app, err := handler.NewApp(devices, invites, verifier, directory, checkins, activation, trail, cfg, log)
	must(err)
	admins, err := adminauth.New(data, cfg)
	must(err)
	records, err := ledger.NewReader(data, log)
	must(err)
	reviewer, err := review.NewReviewer(data, trail, log)
	must(err)
	staff, err := tenant.NewStaff(data, trail, log)
	must(err)
	venues, err := tenant.NewVenues(data, trail, log)
	must(err)
	plaques, err := tenant.NewPlaques(data, trail, log)
	must(err)
	rules, err := tenant.NewRulebook(data, checkins.Params(), checkins.GPSRadiusM(), log)
	must(err)
	ruleWriter, err := tenant.NewRuleWriter(data, trail, checkins, checkins.Params(), log)
	must(err)
	books, err := billing.NewBook(data, trail, log)
	must(err)
	accounts, err := tenant.NewAccounts(data, trail, log)
	must(err)
	brandWriter, err := tenant.NewBrands(data, trail, log)
	must(err)
	resets, err := adminauth.NewResets(data, cfg)
	must(err)
	resetFlow, err := handler.NewAdminReset(resets, nil, trail, cfg, log)
	must(err)
	apiKeys, err := apikey.NewKeys(apiKeyPrefix, cfg.APIKeyHMACKey.Reveal(), data, trail)
	must(err)
	oauthServer, oauthTokens, err := openOAuth(cfg, data, trail, log)
	must(err)
	liveQROptions, liveScreen, err := openLiveQR(cfg, data, trail, tap, app, log)
	must(err)
	panelPrefs, err := adminauth.NewPreferences(data)
	must(err)
	managerScopes, err := adminauth.NewScopes(data, trail)
	must(err)
	leaveWrites, err := leave.New(data, trail)
	must(err)
	myLeave, err := myleave.New(leaveWrites, sessions, trail, cfg, log)
	must(err)
	shiftPlan, err := shifts.New(data, shifts.WithLabels(leaveWrites), shifts.WithLeave(leaveWrites), shifts.WithLogLabels(leaveWrites), shifts.WithTrail(trail))
	must(err)
	punchVoids, err := void.New(data, trail, cfg.Parity.On, log)
	must(err)
	panelOptions := append([]handler.AdminAuthOption{handler.PunchVoids(punchVoids), handler.IntegrationKeys(apiKeys), handler.OAuthConsent(oauthServer),
		handler.PanelPreferences(panelPrefs), handler.ManagerScopes(managerScopes), handler.ShiftPlan(shiftPlan),
		handler.ShiftGrid(shiftPlan), handler.ShiftBulk(shiftPlan), handler.PanelColumns(panelPrefs), handler.LeaveWrites(leaveWrites), handler.HRDivisor(leaveWrites),
		handler.ShiftEditor(shiftPlan), handler.ShiftLeave(leaveWrites), handler.LeaveScreens(leaveWrites)}, liveQROptions...)
	panel, err := handler.NewAdminAuth(admins, trail, records, records, reviewer, staff, invites, venues, plaques, entries, rules, ruleWriter, books, accounts, brandReader, brandWriter, nil, resetFlow, cfg, log, panelOptions...)
	must(err)
	logos, err := handler.NewBrandLogos(brandReader, panel, tap, log)
	must(err)
	texts, err := legal.NewStore(data)
	must(err)
	provisioner, err := signup.NewProvisioner(data, log)
	must(err)
	signupClaims, err := adminauth.NewSignupClaims(data, cfg)
	must(err)
	signupFlow, err := handler.NewSignup(provisioner, signupClaims, noCheck{}, nil, cfg, log)
	must(err)
	ready, err := handler.NewHealth(data.Ping, log)
	must(err)
	// As run() builds them (M16-51): the service and the person notices always, the surface by the list.
	staffPasswords, err := adminauth.NewStaffPasswords(data, cfg)
	must(err)
	personNotices, err := handler.NewEmailPersonNotices(nil, false, staffPasswords, cfg.BaseURL, trail, log)
	must(err)
	staffFlow, err := openStaffPasswords(cfg, staffPasswords, handler.StaffLinkMailer{}, personNotices, trail, app, log)
	must(err)
	// As run() builds it (M16-55): the owner form's dependencies only with the flag on.
	var accountDeletion *handler.AccountDeletion
	if cfg.BusinessDeletion {
		ownerNotices, err := handler.NewEmailOwnerNotices(nil, false, resets, cfg.BaseURL, trail, log)
		must(err)
		deletions, err := tenant.NewBusinessDeletions(data, trail, log)
		must(err)
		accountDeletion, err = handler.NewAccountDeletion(cfg, admins, deletions, personNotices, ownerNotices, panel.SignInBudgets(), log)
		must(err)
	} else {
		accountDeletion, err = handler.NewAccountDeletion(cfg, nil, nil, nil, nil, handler.SignInBudgets{}, log)
		must(err)
	}
	f := appFeatures{
		accountDeletion: accountDeletion,
		activation:      activation, tap: tap, app: app, panel: panel, logos: logos,
		marketing: handler.NewMarketing(texts, log, cfg.APIHost, cfg.BaseURL), signupFlow: signupFlow, resetFlow: resetFlow,
		ready: ready, theme: handler.NewBrandTheme(), operator: operator.Off(), oauth: oauthTokens,
		liveScreen: liveScreen, myLeave: myLeave,
	}
	if staffFlow != nil {
		f.staffPassword = staffFlow
	}
	// As run() builds it, from the configuration: walkConfig sets both platforms only when on.
	f.appLinks, err = handler.NewAppLinks(cfg.BaseURL, cfg.AppAppleTeamID, cfg.AppAndroidSignerSHA256)
	must(err)
	if !on {
		return f
	}
	f.operator, err = configuredSurface(noStore{}, noTexts{}, noCheck{}, nil, cfg, log)
	must(err)
	chain, err := apikey.NewAuthenticator(apiKeyPrefix, cfg.APIKeyHMACKey.Reveal(), data, data)
	must(err)
	writes, err := apikey.NewWrites(data)
	must(err)
	punches, err := tenant.NewPunchFeed(data)
	must(err)
	employees, err := tenant.NewEmployeeDirectory(data)
	must(err)
	business, err := tenant.NewBusinessCard(data)
	must(err)
	surface, err := api.New(api.Config{
		Host: cfg.APIHost, Keys: chain, Grants: oauthServer, Writes: writes, Suspension: tenant.WriteSuspension{}, Work: noWork{},
		Locations: venues, Employees: staff, Punches: punches, Directory: employees, Timesheets: records, Shifts: records, Business: business, Log: log,
	})
	must(err)
	f.api = surface
	if !handler.DevToolsEnabled(cfg) {
		t.Fatal("the walk's configuration does not enable the dev tools")
	}
	minter, err := verifier.WithDevelopmentMinting(cfg)
	must(err)
	devTap, err := handler.NewDevTap(minter, plaques, invites, sessions, cfg, log)
	must(err)
	f.devTools = devTap
	return f
}

// noWork is K-19's set for a walk: nothing is noticed because nothing is served.
type noWork struct{}

func (noWork) Notice(uuid.UUID) {}

// walkOf is every "METHOD /pattern" a router serves.
func walkOf(t *testing.T, h http.Handler) []string {
	t.Helper()
	routes, ok := h.(chi.Routes)
	if !ok {
		t.Fatalf("%T is not a chi router", h)
	}
	var out []string
	if err := chi.Walk(routes, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		out = append(out, method+" "+route)
		return nil
	}); err != nil {
		t.Fatalf("chi.Walk: %v", err)
	}
	sort.Strings(out)
	return out
}

// TestAppRoutes_EveryNonReadRouteHasOneOfFourClasses is ADR 0025 §3's application-wide
// classification, over the router appRouter composes (the one run() serves), with the
// three optional surfaces -- the operator's, the integration API's and the dev-only
// tap simulator -- all off, and all configured. Every (method, route) the walk reports
// for a method other than GET and HEAD -- every method, not only POST: chi reports a
// route registered without a method once per method it knows -- falls into exactly one
// class:
//
//	1 panel write       mounted by the panel (AdminAuth) and not an exception: behind
//	                    ProtectWriting, whose last ring is the suspension gate. That
//	                    each of these answers 403 for a suspended business is measured
//	                    by internal/handler's
//	                    TestSuspensionRoutes_EveryPanelWriteIsGatedOrANamedException.
//	2 panel exception   ADR 0025's exceptions, by name: its eight, and K-26's three
//	                    defences (ADR 0025's M11 note; plan §4.7); with the panel identity
//	                    flag on (the configured walk), its M14 note's routes (M14-11).
//	3 outside the panel the tap, activation, password recovery, invitation acceptance (M14-15) and sign-up routes and
//	                    the dev-only simulator, by name; the configured operator surface's
//	                    routes (its own host, its own identity -- ADR 0020; classified
//	                    route by route by internal/handler/operator's own header classes);
//	                    and the integration API's /v1 routes (its own host, its own key
//	                    identity and its OWN suspension checkpoint -- ADR 0028 §10,
//	                    internal/handler/api's WriteClass, API-4b's to measure).
//	4 methodless, no    /static/* and /favicon.ico (the embedded read-only file server,
//	  writes            one handler under two patterns), and /operator and /operator/*
//	                    while the operator surface is off (503 to every method) -- by
//	                    name, and required to answer EVERY method.
//
// The walked routes must also be exactly the union of what each feature mounts on its
// own plus the router's own (/healthz, /static/*, /favicon.ico), so a route with no
// owner is red.
// A route in no class is red; a name in a class that the walk does not report is red.
//
// PART II -- what it catches: a POST (or PUT, DELETE...) added to any feature outside
// the panel's writing chain; a further panel exception; a methodless route added; the
// walk narrowed to one method; a feature added to run() without being added to appRouter
// (it would not compile here) or composed outside it (TestAppRouter_IsTheOnlyComposition).
// PART III: a form not on that list is code review's -- no completeness claim; the
// sandbox build's /v1 extensions are not walked (this file builds without the tag).
func TestAppRoutes_EveryNonReadRouteHasOneOfFourClasses(t *testing.T) {
	panelExceptions := map[string]bool{
		"POST /admin/login": true, "POST /admin/login/choose": true, "POST /admin/logout": true,
		"POST /admin/account/password": true, "POST /admin/employees/add": true,
		"POST /admin/employees/invite": true, "POST /admin/records/new": true, "POST /admin/records": true,
		"POST /admin/api-keys/revoke": true, "POST /admin/api-keys/revoke-all": true,
		"POST /admin/api-keys/webhook/disable": true,
		// T59 (ADR 0025 §3, user decision 2026-11-09): signing a person's phones out, a defence.
		"POST /admin/employees/sign-out": true,
		// Issue #37 (ADR 0047 §4.2, §4.5): refusing an app's consent writes nothing (class 2); its
		// approval, POST /admin/oauth/authorize, is class 1 -- behind ProtectWriting.
		"POST /admin/oauth/authorize/deny": true,
		// Issue #37 phase 3 (ADR 0047 §11.2, §12): the owner's Disconnect of a connected app -- a
		// defence (K-26: it narrows what the business exposes), behind protectWritingThroughSuspension.
		"POST /admin/api-keys/apps/disconnect": true,
	}
	outsidePanel := map[string]string{
		"POST /activate":     "activation",
		"POST /api/activate": "activation",
		// M16-23: "My phone can't tap" and the approval's collection -- the wizard's own POSTs (the
		// activation cookie's synchronizer token), like /api/activate.
		"POST " + handler.ActivationApprovalPath:        "activation",
		"POST " + handler.ActivationApprovalCollectPath: "activation",
		"POST /api/checkin":                             "tap",
		"POST /api/claim":                               "tap",
		// M17-56: the employee's own leave request -- the tap session's page, outside the panel; the business's
		// suspension refuses it inside the write's transaction (U5-d), not at the router.
		"POST " + myleave.Path: "myleave",
		// M16-07: the native app's signed surface -- the tap's and the activation's twin, outside
		// the panel and, like the tap, without a suspension gate (ADR 0025, ADR 0045 §2.3).
		"POST " + handler.AppActivateLookupPath:   "app",
		"POST " + handler.AppActivateBindPath:     "app",
		"POST " + handler.AppActivateCompletePath: "app",
		// M16-23: the app's manager-approval request and its status read (signed by the bound key).
		"POST " + handler.AppActivateApprovalPath:       "app",
		"POST " + handler.AppActivateApprovalStatusPath: "app",
		"POST " + handler.AppNoncePath:                  "app",
		"POST " + handler.AppTapStartPath:               "app",
		"POST " + handler.AppTapPath:                    "app",
		"POST " + handler.AppRevokePath:                 "app",
		// M16-43: "Missing times" -- POST /api/claim's twin, outside the panel and, like it, without a
		// suspension gate (a claim writes no record; the manager's decision is the panel's, behind it).
		"POST " + handler.AppClaimsPath:        "app",
		"POST " + handler.AppHoursPath:         "app",
		"POST " + handler.AppAccountDeletePath: "app",
		"POST " + handler.AppClaimsSendPath:    "app",
		"POST /admin/reset":                    "reset",
		"POST /admin/reset/new":                "reset",
		"POST /signup":                         "signup",
		"POST /signup/places":                  "signup",
		"POST /signup/account":                 "signup",
		// M14-17: the registration link's confirmation -- it creates a NEW business (no tenant's
		// writing chain to gate: the business does not exist until this POST), like the wizard's
		// own POSTs; under /admin only because the existing identity's proof is the panel cookie.
		"POST /admin/signup/confirm": "signup",
		// Issue #37 (ADR 0047 §5, §6): the authorization server's server-to-server endpoints -- no
		// cookie, no panel identity; the client's own Basic credentials, the address bucket.
		"POST /oauth/token":  "oauth",
		"POST /oauth/revoke": "oauth",
	}
	// Panel exceptions that exist only with the panel identity flag on (ADR 0025's M14 note):
	// signing yourself out everywhere (M14-11), switching businesses (M14-10), the account page's
	// identity acts (M14-18) and the two membership presses that narrow who can act for the business --
	// disabling a membership and making an owner a manager (M14-16, K-26's reasoning).
	panelExceptionsWhenOn := map[string]bool{"POST /admin/account/sign-out-everywhere": true, "POST /admin/switch": true,
		// M14-18: the account page's identity acts (ADR 0025's M14 note).
		"POST /admin/account/verify-email": true, "POST /admin/account/verify-email/confirm": true,
		"POST /admin/account/confirm/keep-all": true, "POST /admin/account/confirm/unlink": true,
		"POST /admin/account/confirm/undo": true,
		// M14-22: the link by e-mail's request and press replace M14-18's two-password "Link a business".
		"POST /admin/account/link-businesses": true, "POST /admin/account/link-businesses/confirm": true,
		// M14-16: the two narrowing membership presses.
		"POST /admin/account/managers/disable": true, "POST /admin/account/managers/make-manager": true,
		// M17-51 (ADR 0037 §4, ADR 0025's M17-51 note): linking a manager's sign-in to their employee row narrows
		// what that manager may decide -- K-26's defence; unlinking widens it and stays in class 1.
		"POST /admin/account/managers/link": true}
	// Named routes that exist only with the optional surfaces on.
	outsidePanelWhenOn := map[string]string{
		"POST " + handler.DevSimulateTapPath: "devtools",
		// M14-15: the invitee's acceptance -- mounted beside the panel, outside its chains (no session
		// of the inviting business), only with the panel identity flag on.
		"POST /admin/invite": "invite",
		// T173: the sign-in address change's undo -- sessionless (ADR 0044 §5.3), mounted beside the
		// panel and outside its chains, only with the panel identity flag on.
		"POST /admin/undo-email-change": "undo",
		// M16-20: the live QR screen's pairing -- the code is the credential (no session, no tenant
		// known before it resolves), so no panel chain applies; only with TAPPA_LIVE_QR_KEY set.
		"POST " + handler.LiveScreenPairPath: "livescreen",
		// M16-51: the staff app password's link request (unauthenticated, the app's surface) and the page
		// its link opens (the link is the credential; the person has no panel session) -- outside the panel,
		// and like the tap and the reset page without a suspension gate; only with
		// TAPPA_STAFF_PASSWORD_TENANTS set.
		"POST " + handler.AppPasswordRequestPath: "app",
		"POST /staff/password":                   "staffpassword",
		// M16-55: "Delete a business account"'s owner form -- the panel's e-mail and password are the
		// credential (no session); outside the panel and, like the reset page, without a suspension gate
		// (a suspended business's owner may ask, ADR 0051 §2.9.3 [H55-i]); only with TAPPA_BUSINESS_DELETION=on.
		"POST /account-deletion": "accountdeletion",
	}
	methodless := map[string]string{"/static/*": "router", httpx.FaviconPath: "router", "/operator": "operator", "/operator/*": "operator"}
	// The router's own methodless routes are methodless in both walks; the operator's only while it is off.
	routerMethodless := func(route string) bool { return methodless[route] == "router" }
	// chi's own method list, less the two reads: what a methodless route is reported under.
	allWrites := []string{"CONNECT", "DELETE", "OPTIONS", "PATCH", "POST", "PUT", "QUERY", "TRACE"}

	for _, on := range []bool{false, true} {
		name := map[bool]string{false: "optional surfaces off", true: "optional surfaces configured"}[on]
		t.Run(name, func(t *testing.T) {
			cfg := walkConfig(t, on)
			f := buildAppFeatures(t, cfg, on)
			if f.operator.Configured() != on || (f.api != nil) != on || (f.devTools != nil) != on {
				t.Fatalf("the optional surfaces' state is operator %v, api %v, dev tools %v; want all %v",
					f.operator.Configured(), f.api != nil, f.devTools != nil, on)
			}
			named := map[string]string{}
			for mr, who := range outsidePanel {
				named[mr] = who
			}
			exceptions := maps.Clone(panelExceptions)
			if on {
				for mr, who := range outsidePanelWhenOn {
					named[mr] = who
				}
				maps.Copy(exceptions, panelExceptionsWhenOn)
			}

			owner := map[string]string{}
			for _, feat := range f.named() {
				if feat.m == nil {
					continue
				}
				r := chi.NewRouter()
				feat.m.Mount(r)
				for _, mr := range walkOf(t, r) {
					if prev, ok := owner[mr]; ok {
						t.Errorf("%s is mounted by both %s and %s", mr, prev, feat.name)
					}
					owner[mr] = feat.name
				}
			}
			for _, mr := range walkOf(t, httpx.NewRouter(cfg, nil)) {
				if _, ok := owner[mr]; !ok {
					owner[mr] = "router"
				}
			}

			app := walkOf(t, f.router(cfg))
			var unowned, missing []string
			seen := map[string]bool{}
			for _, mr := range app {
				seen[mr] = true
				if _, ok := owner[mr]; !ok {
					unowned = append(unowned, mr)
				}
			}
			for mr := range owner {
				if !seen[mr] {
					missing = append(missing, mr)
				}
			}
			if len(unowned) > 0 || len(missing) > 0 {
				t.Fatalf("the composed router and its features disagree: unowned %v, mounted by a feature "+
					"but not served %v", unowned, missing)
			}

			counts := map[int]int{}
			api := 0
			methodlessSeen := map[string][]string{}
			found := map[string]bool{}
			for _, mr := range app {
				if strings.HasPrefix(mr, "GET ") || strings.HasPrefix(mr, "HEAD ") {
					continue
				}
				method, route, _ := strings.Cut(mr, " ")
				who := owner[mr]
				switch {
				case who == "panel" && exceptions[mr]:
					counts[2]++
					found[mr] = true
				case who == "panel":
					counts[1]++
				case named[mr] != "" && named[mr] == who:
					counts[3]++
					found[mr] = true
				case who == "operator" && on && strings.HasPrefix(route, "/operator"):
					counts[3]++
				case who == "api" && on && strings.HasPrefix(route, "/v1"):
					counts[3]++
					api++
				case methodless[route] == who && (routerMethodless(route) || !on):
					counts[4]++
					methodlessSeen[route] = append(methodlessSeen[route], method)
				default:
					t.Errorf("%s (mounted by %s) is in no class: a write route outside the panel's writing "+
						"chain that ADR 0025 §3 has not named", mr, who)
				}
			}
			for mr := range exceptions {
				if !found[mr] {
					t.Errorf("the panel exception %s is not served", mr)
				}
			}
			for mr := range named {
				if !found[mr] {
					t.Errorf("the outside-the-panel route %s is not served", mr)
				}
			}
			for route := range methodless {
				if !routerMethodless(route) && on {
					continue
				}
				got := methodlessSeen[route]
				sort.Strings(got)
				if !slices.Equal(got, allWrites) {
					t.Errorf("the methodless route %s is reported under %v, want every method %v -- "+
						"either it gained a method or this walk stopped looking at every method", route, got, allWrites)
				}
			}
			if counts[1] < 20 || counts[2] != len(exceptions) || (on && api == 0) {
				t.Fatalf("classes %v (/v1 %d): the panel's writes or the API's were not walked", counts, api)
			}
			t.Logf("%s: class 1 (panel, gated) %d · class 2 (named exceptions) %d · class 3 (outside the panel) %d, of them /v1 %d · class 4 (methodless) %d",
				name, counts[1], counts[2], counts[3], api, counts[4])
		})
	}
}

// TestAppRouter_IsTheOnlyComposition holds the other half of ADR 0025 §3's decision:
// across cmd/tappa's shipped sources, httpx.NewRouter is called exactly once, inside
// appRouter, with cfg, log and then appRouter's every feature parameter in declaration
// order, each once; appRouter is called exactly once, from run(). So the router the
// walk classifies and the router the binary serves are composed by one body, and a
// feature cannot reach the serving router without passing through appRouter's
// signature -- which the walk's own call must then fill.
func TestAppRouter_IsTheOnlyComposition(t *testing.T) {
	dir := filepath.Join(repoRoot, "cmd", "tappa")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	type call struct {
		in   string
		call *ast.CallExpr
	}
	var routers, composes []call
	var decl *ast.FuncDecl
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), filepath.Join(dir, e.Name()), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			if fd.Recv == nil && fd.Name.Name == "appRouter" {
				decl = fd
			}
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				c, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				switch qualName(c.Fun) {
				case "httpx.NewRouter":
					routers = append(routers, call{fd.Name.Name, c})
				case "appRouter":
					composes = append(composes, call{fd.Name.Name, c})
				}
				return true
			})
		}
	}
	if decl == nil {
		t.Fatal("cmd/tappa declares no appRouter; this test reads it by name")
	}
	if len(routers) != 1 || routers[0].in != "appRouter" {
		var where []string
		for _, r := range routers {
			where = append(where, r.in)
		}
		t.Fatalf("httpx.NewRouter is called from %v; want exactly once, from appRouter -- a router "+
			"composed anywhere else is one the route walk never sees", where)
	}
	if len(composes) != 1 || composes[0].in != "run" {
		var where []string
		for _, c := range composes {
			where = append(where, c.in)
		}
		t.Fatalf("appRouter is called from %v; want exactly once, from run()", where)
	}
	var params []string
	for _, field := range decl.Type.Params.List {
		for _, n := range field.Names {
			params = append(params, n.Name)
		}
	}
	var args []string
	for _, a := range routers[0].call.Args {
		id, ok := a.(*ast.Ident)
		if !ok {
			t.Fatalf("appRouter hands httpx.NewRouter an expression (%T), not one of its parameters", a)
		}
		args = append(args, id.Name)
	}
	if !slices.Equal(args, params) {
		t.Errorf("appRouter passes %v to httpx.NewRouter, want its parameters in order %v", args, params)
	}
	if len(params) < 14 {
		t.Errorf("appRouter declares %d parameter(s); cfg, log and the twelve features the binary mounts "+
			"are at least fourteen", len(params))
	}
	if len(composes[0].call.Args) != len(params) {
		t.Errorf("run() passes appRouter %d argument(s) for %d parameter(s)", len(composes[0].call.Args), len(params))
	}
}

// TestRouteInventory_EveryPanelRouteIsInExactlyOneClass is M17-04's route inventory (docs/plan/m17-ik.md M17-04, ADR
// 0052 Ç1), over the router run() serves with every optional surface configured: every GET and POST the panel
// mounts behind a session is in exactly one of the inventory's three classes (head-office, scoped, free --
// internal/handler scope.go), and every inventory entry is a route the panel really mounts. The panel's routes
// that run before a session (sign-in, sign-out, the e-mailed links' landings) are named here, each with its reason: the scope gate is not on
// their chain because there is no manager to scope. A route in neither list is red, and so is a stale entry.
// internal/handler TestScopeGate_RefusesWhatItsClassRefuses measures that the gate refuses an unclassified route
// for everybody.
func TestRouteInventory_EveryPanelRouteIsInExactlyOneClass(t *testing.T) {
	beforeSession := map[string]string{
		"GET /admin/login": "sign-in", "POST /admin/login": "sign-in",
		"GET /admin/login/choose": "sign-in", "POST /admin/login/choose": "sign-in",
		"POST /admin/logout": "sign-out",
		// The e-mailed links' landings (M14-18, M14-22, T173): a cookie and a redirect, no session read.
		"GET /admin/verify-email": "a link's landing", "GET /admin/link-businesses": "a link's landing",
		"GET /admin/change-email": "a link's landing",
	}
	cfg := walkConfig(t, true)
	f := buildAppFeatures(t, cfg, true)
	inventory := handler.PanelRouteInventory()
	// The panel's own routes, and the business's logo the panel's chrome draws (the logos feature mounts it behind
	// the panel's Protect chain, the scope gate included).
	r := chi.NewRouter()
	mounted := 0
	for _, feat := range f.named() {
		if feat.name == "panel" || feat.name == "logos" {
			feat.m.Mount(r)
			mounted++
		}
	}
	if mounted != 2 {
		t.Fatal("PREMISE: the walk's features have no panel or no logos")
	}
	counts := map[string]int{}
	walked := map[string]bool{}
	for _, mr := range walkOf(t, r) {
		if !strings.HasPrefix(mr, "GET ") && !strings.HasPrefix(mr, "POST ") || strings.HasPrefix(mr, "GET /t/") {
			continue // the tap screen's logo route is the tap's chain, not the panel's
		}
		walked[mr] = true
		class, classified := inventory[mr]
		_, before := beforeSession[mr]
		switch {
		case classified && before:
			t.Errorf("%s is both in the inventory (%s) and named as a route before a session", mr, class)
		case classified:
			counts[class]++
		case before:
			counts["before a session"]++
		default:
			t.Errorf("%s is a panel route in no class of the scope inventory (internal/handler scope.go routeScopes)", mr)
		}
	}
	for mr := range inventory {
		if !walked[mr] {
			t.Errorf("the inventory names %s, which the panel does not mount", mr)
		}
	}
	for mr := range beforeSession {
		if !walked[mr] {
			t.Errorf("the route before a session %s is not mounted", mr)
		}
	}
	if counts["head-office"] < 20 || counts["scoped"] < 10 || counts["free"] < 5 {
		t.Fatalf("classes %v: the panel's routes were not walked", counts)
	}
	t.Logf("panel routes: head-office %d · scoped %d · free %d · before a session %d",
		counts["head-office"], counts["scoped"], counts["free"], counts["before a session"])
}
