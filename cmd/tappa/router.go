package main

import (
	"log/slog"
	"net/http"

	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/handler"
	"github.com/atknatk/tappa/internal/handler/oauthapi"
	"github.com/atknatk/tappa/internal/handler/operator"
	"github.com/atknatk/tappa/internal/httpx"
)

// appRouter is the HTTP surface's COMPOSITION — which features are mounted, and in
// which order — and the one place it is written down. run() calls it with the live
// features; TestAppRoutes_EveryNonReadRouteHasOneOfFourClasses calls it with the same
// features built over a database that answers nothing, and walks the result.
//
// 🔴 WHY IT EXISTS (ADR 0025 §3, "Hangi yönlendirici yürünür"; OP-15 phase B). The
// suspension gate covers what is mounted behind ProtectWriting by construction, and a
// POST mounted ANYWHERE ELSE is covered by nothing but a test that finds it. That test
// is only as good as the router it walks: before this function the production router
// was assembled inline inside run() and no test could reach it, so a walk would have
// walked a router somebody had rebuilt by hand — the "second representation" that
// drifts. Now the walked router and the served router are composed by this body.
//
// 🔴 EVERY FEATURE IS A NAMED PARAMETER, NOT A ...Mounter. A feature added to the
// product has to be added here (run() reaches httpx.NewRouter through nothing else —
// TestAppRouter_IsTheOnlyComposition holds that), which makes the walk's own call
// stop compiling until the feature is built there too; with a variadic list, run()
// could pass one more argument and the walk would never see it. Three are typed as
// httpx.Mounter rather than as their concrete type, because each is either a feature
// or NOTHING and NewRouter skips a nil interface (a nil *T inside one is not nil): the
// integration API (M11 API-4 -- openAPISurface answers nil without TAPPA_API_HOST), the
// dev-only tap simulator (ADR 0026 -- nil unless TAPPA_DEV_TOOLS passes its gate), the
// live QR screen page (M16-20 -- nil unless TAPPA_LIVE_QR_KEY is set) and the staff app password page
// (M16-51 -- nil unless TAPPA_STAFF_PASSWORD_TENANTS names a business).
// They are still positional and named, so a third feature is still a compile error in
// the walk.
//
// It does nothing else: no middleware, no route of its own. NewRouter owns those.
func appRouter(cfg *config.Config, log *slog.Logger,
	activation *handler.Activation,
	tap *handler.Tap,
	app *handler.App,
	panel *handler.AdminAuth,
	invite httpx.Mounter,
	undo httpx.Mounter,
	logos *handler.BrandLogos,
	marketing *handler.Marketing,
	signupFlow *handler.Signup,
	resetFlow *handler.AdminReset,
	ready *handler.Health,
	theme *handler.BrandTheme,
	operatorSurface *operator.Surface,
	integrationAPI httpx.Mounter,
	oauthTokens *oauthapi.Surface,
	devTools httpx.Mounter,
	appLinks *handler.AppLinks,
	liveScreen httpx.Mounter,
	myLeave httpx.Mounter,
	staffPassword httpx.Mounter,
	accountDeletion *handler.AccountDeletion,
) http.Handler {
	// invite is the manager invitation's page (M14-15, the panel's InviteAcceptance), mounted beside the
	// panel like the recovery flow: it is reached without a session of the inviting business, so it is
	// outside the panel's chains.
	// undo is the sign-in address change's undo page (T173, the panel's EmailUndo): sessionless, outside
	// the panel's chains, for the same reason.
	// oauthTokens is the authorization server's server-to-server surface (issue #37, ADR 0047 §5, §6):
	// POST /oauth/token, POST /oauth/revoke and the front door GET /oauth/authorize, on the main host,
	// outside the panel's chains. Always on (TAPPA_OAUTH_HMAC_KEY is required).
	// appLinks is the native app's two association files (M16-08): it mounts only the files whose
	// platform is configured, so with neither it mounts nothing.
	// liveScreen is the live QR screen page (M16-20): a nil Mounter unless TAPPA_LIVE_QR_KEY is set
	// (openLiveQR), which NewRouter skips.
	// myLeave is the browser's own leave request page (M17-56, internal/handler/myleave): GET and POST /me/leave on the
	// main host, behind its own tap-session chain -- beside the tap, never inside tap.go (the leave scan's closed set).
	// staffPassword is the staff app password page (M16-51): a nil Mounter unless
	// TAPPA_STAFF_PASSWORD_TENANTS names a business (openStaffPasswords), which NewRouter skips.
	// accountDeletion is "Delete a business account" (M16-55): always mounted -- the employee section is
	// always drawn; its POST exists only under TAPPA_BUSINESS_DELETION=on.
	return httpx.NewRouter(cfg, log, activation, tap, app, panel, invite, undo, logos, marketing, signupFlow, resetFlow, ready, theme, operatorSurface, integrationAPI, oauthTokens, devTools, appLinks, liveScreen, myLeave, staffPassword, accountDeletion)
}
