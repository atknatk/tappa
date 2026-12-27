package handler

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/a-h/templ"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/brand"
	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/httpx"
	"github.com/atknatk/tappa/internal/pdf/fonts"
	"github.com/atknatk/tappa/web/templates/pages"
)

// adminAuthenticator is the slice of adminauth.Manager this package needs,
// declared HERE at the consumer (section 7).
type adminAuthenticator interface {
	Authenticate(ctx context.Context, email, password string) (adminauth.Authentication, error)
	// AuthenticatePerson is the identity path of the sign-in (ADR 0031 §5.6, M14-09): asked only
	// while adminauth.SurfaceLoginIdentity is open (adminloginidentity.go).
	AuthenticatePerson(ctx context.Context, email, password string, want uuid.UUID, budget adminauth.FailureBudget) (adminauth.PersonSignIn, error)
	TenantChoices(ctx context.Context, verified []adminauth.Verified) ([]adminauth.Choice, error)
	Issue(ctx context.Context, v adminauth.Verified) (adminauth.Issued, error)
	Verify(ctx context.Context, t adminauth.Token) (adminauth.Resolved, error)
	Revoke(ctx context.Context, tenantID, sessionID uuid.UUID) error
	// ChangeOwnPassword rotates the signed-in admin's own credential (M7-05, T73). It
	// takes exceptSessionID -- the CURRENT session's id -- so the change keeps this
	// device signed in and revokes the others (K3), and returns how many it revoked.
	// session is the request's own cookie token (M14-08): a row linked to an identity
	// changes through the identity, keyed by that token's hash (adminauth.PasswordChange
	// says which path ran and whether the database already wrote the trail).
	ChangeOwnPassword(ctx context.Context, tenantID, adminID, exceptSessionID uuid.UUID, session adminauth.Token, current, next string) (adminauth.PasswordChange, error)
	// RevokeAll signs the person behind the cookie out everywhere (M14-11, ADR 0031 §5.2): through
	// the identity when the row is linked (every business; the database writes each its sign-out
	// rows), this admin in this business otherwise (the caller writes those rows -- Sessions).
	// linked is the verified session's Resolved.Linked: a linked session never takes the one-business
	// fallback.
	RevokeAll(ctx context.Context, tenantID, adminID, sessionID uuid.UUID, linked bool, current adminauth.Token, keepCurrent bool) (adminauth.Revocation, error)
	// Switch moves the cookie's session to another business of the same person (M14-10, ADR 0031
	// §5.4): a new session there, the old one revoked, the two ordinary audit rows -- all the
	// database's. ErrSwitchRefused is its one refusal; the caller then touches no cookie.
	Switch(ctx context.Context, current adminauth.Token, target uuid.UUID) (adminauth.Issued, error)
	// Memberships lists the businesses of the person behind the cookie's session (the switch
	// page, M14-10), keyed by the token like Switch.
	Memberships(ctx context.Context, current adminauth.Token) ([]adminauth.Membership, error)
	// The account page's identity acts (M14-18, accountidentity.go): each keyed by the verified
	// session (and the cookie's token, or a fresh session adminauth opens after the password is
	// typed again).
	ConfirmWindow(ctx context.Context, current adminauth.Token) (adminauth.Window, error)
	KeepAll(ctx context.Context, current adminauth.Token) error
	RequestVerification(ctx context.Context, s adminauth.Resolved, current adminauth.Token) (adminauth.IssuedVerification, error)
	VerifyEmail(ctx context.Context, raw string, current adminauth.Token) (bool, error)
	Unlink(ctx context.Context, s adminauth.Resolved, password string, target uuid.UUID, budget adminauth.FailureBudget) (adminauth.FreshAct, bool, error)
	Relink(ctx context.Context, s adminauth.Resolved, password string, target uuid.UUID, budget adminauth.FailureBudget) (adminauth.FreshAct, error)
	AccountBucket(ctx context.Context, s adminauth.Resolved) (string, error)
	// The link by e-mail (M14-22, accountlinkbusinesses.go): the banner's yes or no, the mailed link,
	// and its press -- keyed by the verified session and the cookie's token.
	HasBusinessToAdd(ctx context.Context, s adminauth.Resolved) (bool, error)
	LinkBucket(ctx context.Context, s adminauth.Resolved) (string, error)
	RequestLink(ctx context.Context, s adminauth.Resolved, current adminauth.Token) (adminauth.IssuedLink, error)
	LinkByEmail(ctx context.Context, raw string, current adminauth.Token) (adminauth.LinkedBusinesses, error)
	// The sign-in address change (T173, accountemail.go): the request, the press, the undo.
	RequestEmailChange(ctx context.Context, s adminauth.Resolved, current adminauth.Token, password, newEmail string) (adminauth.EmailChangeRequested, error)
	ConfirmEmailChange(ctx context.Context, s adminauth.Resolved, raw string, current adminauth.Token) (adminauth.EmailChanged, error)
	UndoEmailChange(ctx context.Context, raw string) (adminauth.EmailRestored, error)
}

// Audit actions written by the panel auth flow. The vocabulary is free text by
// schema decision (00005), so these constants are the vocabulary.
const (
	ActionAdminLoginSucceeded = "admin.login.succeeded"
	ActionAdminLoginFailed    = "admin.login.failed"
	ActionAdminLoginLimited   = "admin.login.rate_limited"
	ActionAdminLoginRefused   = "admin.login.tenant_refused"
	ActionAdminLoggedOut      = "admin.logout"
	// ActionAdminLoginTruncated marks a SUCCESSFUL sign-in whose candidate list was
	// cut by the per-request cap — the signature of the probe recordCandidateProbe
	// documents, and a channel M7-02 opened and counted rather than closed.
	ActionAdminLoginTruncated = "admin.login.candidates_truncated"
)

// AdminAuth serves panel authentication: the login screen, the "which business?"
// picker, sign-out, and — since M6-02 — the protected panel shell those sign a
// person into (dashboard.go).
//
// ROUTES, AND WHY EACH EXISTS:
//
//	GET  /admin/login         the form. Mints the synchronizer token and the value
//	                          the choice blob is bound to.
//	POST /admin/login         resolves the email GLOBALLY, verifies the password
//	                          against every candidate it is willing to compare, and
//	                          either issues a session (one match) or hands off to
//	                          the picker (several).
//	GET  /admin/login/choose  the picker. Reads the SIGNED verified set from an
//	                          HttpOnly cookie and shows one row per business.
//	POST /admin/login/choose  re-proves membership of the signed set, then issues.
//	POST /admin/logout        revokes the session and clears the cookie.
//	GET  /admin               the panel. Transactions is the section sign-in lands
//	                          on; every other section is mounted beside it from
//	                          pages.PanelSections (dashboard.go).
//	POST /admin/review        the FLAGGED approval queue's decision (M6-04) — the
//	                          panel's one mutating route, and the only one besides
//	                          sign-out that carries sameOriginGate.
//
// EVERYTHING IS UNDER /admin, and that is a requirement rather than tidiness: the
// panel cookie is Path=/admin (adminauth.CookiePath), so a route outside that
// prefix would arrive with no cookie and look permanently signed out.
//
// WHY THE PICKER IS A SEPARATE GET RATHER THAN THE POST'S RESPONSE. A rendered POST
// means a refresh re-submits the PASSWORD. With the 303 the picker is a plain page
// load, refreshable, and the password exists for exactly one request.
//
// WHAT THIS FLOW DELIBERATELY DOES NOT DO:
//
//   - It does not tell anyone whether an email exists. See renderLoginFailure.
//   - It does not lock an account out. See adminratelimit.go for the two readings
//     and why the address is metered instead.
//
// GET /admin/login SENDS A SIGNED-IN VISITOR TO THE PANEL (T318, the user's call of
// 2026-11-15). This list used to say the page "does not read the panel cookie", to keep
// a resolver read plus an UPDATE off an unauthenticated endpoint; the user overrode that
// (a session existed and the form still opened -- the market pattern is the app). The
// cost is bounded, not free, and LoginPage carries how: no cookie, no database work;
// a cookie is resolved only behind the page's address shield (pinned by counting the
// resolver), by the gate Protect uses, and charged to the session budget like any panel
// load -- but a spent budget gets the FORM here, not a 429, because signing in again is
// how a session whose budget is spent gets a fresh one.
type AdminAuth struct {
	admins adminAuthenticator
	audit  auditRecorder
	// cookies writes the PANEL SESSION cookie (internal/adminauth owns its
	// attributes).
	cookies adminauth.Cookies
	// identityGate is TAPPA_ADMIN_IDENTITY's table of surfaces (ADR 0031 §8, M14-08): every
	// identity surface of the panel is mounted through mountGated (identitygate.go): a closed
	// surface is not mounted at all.
	identityGate adminauth.IdentityGate
	// short writes the two SHORT-LIVED auth cookies: the synchronizer token and
	// the signed verified-candidate set (logincontext.go).
	short   adminCookies
	choices adminChoices
	// confirm mints and verifies the deactivation confirmation (M6-05 phase B, user
	// decision 2026-08-08). It is a SEPARATE keyed value from choices — its own
	// label, its own TTL, its own bindings — so a blob minted for one purpose can
	// never be spent on the other.
	confirm adminConfirm
	// forms binds every panel form to the business it was rendered for (ADR 0031 §5.5,
	// M14-10a; formbinding.go): rendered into each POST form's action, checked by
	// formBindingGate in both writing chains before the body is read.
	forms adminauth.FormBinder
	// switches mints and checks the switch form's synchronizer token (M14-10, ADR 0031 §5.4;
	// adminswitch.go).
	switches adminauth.SwitchTokens
	// baseURL is this deployment's own origin, for the Origin header check.
	baseURL string

	// ledger is the panel's READ side (M6-03, internal/domain/ledger). It is on
	// this type rather than on one of its own for the reason dashboard.go gives:
	// the section handlers need a.render (which sets the policy, the cache header
	// and nosniff in ONE place) and the identity the Protect chain resolved, and
	// AdminAuth already owns both. A second type would either duplicate the header
	// block — two policies to keep in step, the failure class this repo has paid
	// for three times — or need render exported, which makes those headers
	// optional for whoever calls it next.
	ledger panelLedger

	// queue is the review queue's READ side and reviewer is its WRITE side (M6-04).
	// They are two fields rather than one because they are two packages: reading the
	// immutable record is internal/domain/ledger, and the one INSERT that records a
	// decision is internal/domain/review, which keeps "no store call in ledger is
	// not a SELECT" a fact grep can check.
	queue    panelQueue
	reviewer panelReviewer

	// staff is the employees section's WRITE side and invites mints activation
	// links (M6-05 phase B). Two more fields for the same reason queue and reviewer
	// are two: they are two PACKAGES (internal/domain/tenant writes employees,
	// internal/invite owns the code), and one wide field would let a change to one
	// break the other's wiring silently.
	staff   panelStaff
	invites panelInviter

	// venues is the locations section's venue and department side: its reads and its
	// writes (M6-06 phase A).
	//
	// ⚠️ IT IS A THIRD FIELD ON THE SAME PACKAGE AS staff, WHICH BENDS THE RULE
	// M6-04 SET ("a different package gets a different field") AND IS THEREFORE
	// STATED RATHER THAN SMUGGLED. That rule exists so "no store call in ledger is
	// not a SELECT" stays a fact grep can check — it separates READS from WRITES,
	// and both of these are internal/domain/tenant writes. What decides it here is
	// blast radius: one wide interface over both sides would let a change to
	// the venue side break the employee side's wiring with no compile error at the
	// call site. locationactions.go's panelVenues says the same from the consumer's
	// end.
	venues panelVenues

	// plaques is the wall-plaque half of the same section (M6-06 phase B): the
	// list, the mount and the replace.
	//
	// ⚠️ A FOURTH FIELD ON internal/domain/tenant, AND IT IS STATED FOR THE REASON
	// venues states the third. One wide interface carrying thirteen methods would
	// let a change to the plaque side break the employee or venue wiring with no
	// compile error at the call site. plaqueactions.go's panelPlaques says the same
	// from the consumer's end.
	plaques panelPlaques

	// entries is the manual record writer (M6-08, internal/domain/manual). It is a
	// FIFTH field rather than a method on one of the four above because it is a fifth
	// PACKAGE, and this one more than any of them: it is the second writer of
	// `transactions` in the product, and keeping it behind its own narrow interface is
	// what stops a change to the roster or the venue side reaching the one table
	// nobody can clean up.
	entries panelRecorder

	// rules is the policies section's READ side (M6-09 phase A,
	// internal/domain/tenant). It is its own field rather than a method on `venues`
	// or `staff` -- which are the same package -- for the blast-radius reason those
	// two already give, and for one more that is specific to this one: the OTHER
	// assembler of a policy set (internal/domain/checkin) WRITES, and keeping the
	// panel's reader behind a one-method interface is what makes "the policies
	// screen cannot materialise anything" a fact the compiler helps with rather
	// than a promise. See policies.go's panelRules.
	rules panelRules

	// scribe is the policies section's WRITE side (M6-09 phase B). It is a SECOND
	// field beside `rules` rather than a widening of it, and policies.go's panelRules
	// predicted exactly this: reading the rulebook and rewriting it are different
	// authorities and should not travel behind one value. The narrow read interface is
	// what keeps "a page view cannot write a policy row" a fact the compiler helps
	// with; folding the two together would give every reader a Save method.
	scribe panelScribe

	// books is the billing register (M6-12 phase B, internal/domain/billing). It is a
	// field of its own because it is a seventh PACKAGE, and this one carries the
	// heaviest write in the product: internal/domain/manual appends to a table §4.3
	// gives a correction shape for, while billing_periods has none — 0016 revokes
	// UPDATE and DELETE and refuses a second row per month, so a wrong figure is
	// permanent and uncorrectable.
	//
	// ⚠️ UNLIKE rules/scribe IT IS ONE FIELD OVER BOTH THE READS AND THE WRITE, AND
	// THAT IS STATED RATHER THAN SMUGGLED. The policies section split its two because
	// the split bought a compiler-checkable fact: the OTHER assembler of a policy set
	// materialises rows, so a narrow read interface made "a page view cannot write a
	// policy row" structural. There is no such second assembler here — one small
	// register, four methods, one table — so a split would put two fields on this
	// struct pointing at the same *billing.Book. billing.go's panelBooks says the same
	// from the consumer's end, and the property that matters (the read path freezes
	// nothing) is measured by a static call-graph test rather than implied by a type.
	books panelBooks

	// accounts is the business's own row: the settings section's read and its one
	// write (M7-05, internal/domain/tenant).
	//
	// ⚠️ A SIXTH FIELD ON internal/domain/tenant, AND IT IS STATED FOR THE REASON venues
	// STATES THE THIRD. One wide interface over that package would let a change to the
	// settings side break the employee, venue or plaque wiring with no compile error at
	// the call site. What this one adds to the argument: it is the ONLY value on this
	// struct that can write to `tenants`, the row every other tenant-scoped query in the
	// product is anchored to — so keeping it behind its own two-method interface is what
	// stops a change to the roster or the venue side reaching it.
	accounts panelAccounts
	// apiKeys is the integration API's keys service (M11 API-3), given by the IntegrationKeys
	// option. Nil draws the section with a sentence and refuses its writes (apikeys.go).
	apiKeys panelAPIKeys
	// webhook is the business's webhook endpoint service (M11 API-9), given by the
	// IntegrationWebhook option. Nil (a dev deployment without TAPPA_WEBHOOK_KEK) draws the API
	// keys section's webhook part with a sentence and refuses its writes (webhooks.go).
	webhook panelWebhook
	// businessDays is the business-day settings service (M15-07, daycutoff.go), given by the
	// BusinessDays option. Nil draws no business-day block, moves people without the cutoff
	// warning and answers the two business-day routes with 503.
	businessDays panelBusinessDays
	// claimQueue and claims are the Spike's "Time claims" (M15-18, claimqueue.go): the list read
	// (internal/domain/ledger) and the claim service (Inspect, Decide), given together by the
	// PunchClaims option. Nil draws no "Time claims" link and answers the section's routes with 503.
	claimQueue panelClaimQueue
	claims     panelClaims
	// liveQR is the venues' live QR screens (M16-20, liveqrpanel.go), given by the LiveQRScreens
	// option with the address a screen opens. Nil (no TAPPA_LIVE_QR_KEY) draws no screens block and
	// mounts neither of its routes. liveQRCreates is the per-business budget on adding one.
	liveQR          panelLiveQR
	liveQRScreenURL string
	liveQRCreates   *httpx.Limiter

	// prefs reads a branch manager's selected branch (M17-10's panel.branch) for the request's scoped reads and
	// writes it from the header's picker (M17-04, scope.go). Given by the PanelPreferences option; nil: a branch
	// manager has no selection and every scoped read of theirs is empty (fail-closed).
	prefs panelPreferences
	// card is the person card's service (M17-06, employeecard.go). Given by the EmployeeCard option; nil: the card's
	// routes answer "not available" and the People page draws no card filter, stat card or card link.
	card panelCard
	// scopes is the owner's mode-and-scope press on the Managers page (M17-04); nil: the press is not offered.
	scopes managerScopes
	// shifts is the shift plan's one write (M17-14, shiftwrite.go). Given by the ShiftPlan option; nil: the route
	// answers 503 and writes nothing.
	shifts panelShifts
	// leave is leave's write path (M17-22, leave.go). Given by the LeaveWrites option; nil: the four routes answer 503
	// and write nothing.
	leave panelLeave
	// voids is the void's write path (M17-29, voidwrite.go). Given by the PunchVoids option; nil: the route answers 503
	// and writes nothing.
	voids panelVoid
	// leaveScreens is the leave screens' reads and the allowance writes (M17-25, leavescreens.go): the card's annual
	// section, its two writes and the review page's pending block. Given by the LeaveScreens option; nil: the card draws no
	// annual section, the review page no block, and the two writes answer 503.
	leaveScreens panelLeaveScreens
	// hr is head office's HR settings screen (M17-24, hrsettings.go). Given by the HRSettings option; nil: the tab is not
	// drawn (PanelChrome.HR), the page says it is not available and the presses answer 503.
	hr panelHR
	// shiftGrid is the Shifts page's reads (M17-16, shifts.go). Given by the ShiftGrid option; nil: the tab is not
	// drawn (PanelChrome.Shifts) and the page says the plan is not available.
	shiftGrid panelShiftGrid
	// workHours is the Work Hours page's reads and the week lock (M17-34, workhours.go). Given by the WorkHours
	// option; without its grid, units or switch -- or for a business the parity switch is off for -- the tab is not
	// drawn (PanelChrome.WorkHours) and every route answers 404.
	workHours workHoursDeps
	// overtime is the Overtime page's reads (M17-40, overtime.go). Given by the Overtime option; without one of its
	// readers or its switch the tab is not drawn (PanelChrome.Overtime) and the route answers 404.
	overtime overtimeDeps
	// connection is the business's connection mark (M17-55, connected.go). Given by the Connection option; nil: no
	// business is connected, and the Work Hours and Overtime pages, the card's Work hours and the files are as before.
	// M17-54 reads it too (rmsowned.go): nil, every page draws the connected system's fields open and the handlers
	// refuse nothing early -- the domain's own read in the write's transaction still refuses.
	connection panelConnection
	// shiftBulk is the Shifts page's bulk presses and template list (M17-15, shiftbulk.go). Given by the ShiftBulk option;
	// nil: the tools are not drawn and the presses answer 503.
	shiftBulk panelShiftBulk
	// divisor is the business's leave divisor the Shifts page's contract split reads (M17-23 choice 6, shifts.go).
	// Given by the HRDivisor option; nil: the split uses workweek's default.
	divisor panelDivisor
	// pdfFaces are the schedule export's four typefaces (M17-18, shiftspdf.go), parsed once here and shared read-only
	// by every export.
	pdfFaces fonts.Faces
	// columns is the members' column preferences (M17-10, M17-16's column menu). Given by the PanelColumns option;
	// nil: the menu draws its defaults and a press writes nothing.
	columns panelColumns
	// announcements is the members' announcement dismissals (T21, announcement.go). Given by the PanelAnnouncements option; nil:
	// no announcement is drawn and a press writes nothing.
	announcements panelAnnouncements
	// shiftEditor is the shift editor's and the cover search's reads (M17-17, shiftedit.go). Given by the ShiftEditor
	// option; nil: no cell opens an editor and the Add Employee button is not drawn.
	shiftEditor panelShiftEditor
	// shiftLeave is the editor's leave half -- the day types, their badges and the other units' labels (M17-17). Given
	// by the ShiftLeave option; nil: the editor draws the day types closed ("not available") and the slices still save.
	shiftLeave panelShiftLeave
	// routes is the scope inventory scopeGate reads: panelRouteScopes, the one table (nil reads it too). A test that
	// mounts a probe route of its own classifies it on a copy (withProbeRoutes); product code never changes it.
	routes map[string]scopeClass
	// collisions is the per-actor budget on answering a business-wide unique-key collision (M17-04, ADR 0052
	// §5.5: an address already used in another branch -- the named, accepted cost; scope.go).
	collisions *httpx.Limiter

	// brands reads the business's brand for the chrome of every panel section (M10
	// WL-8, panelbrand.go): one more read per panel request. It is a field of its own,
	// not a method on accounts, for the reason WL-6 gave the reader its own type
	// (tenant.BrandReader, not tenant.Brands): a page view holds no value with a Save
	// method on it, and accounts carries the one write to `tenants`.
	brands panelBrands

	// brandWriter is the business's brand, WRITE side: the Account editor's three
	// routes (M10 WL-7, brandactions.go and brandupload.go). A field apart from brands
	// for the reason brands gives: the chrome's reader holds no Save method.
	brandWriter panelBrandWriter
	// logoGate is the process's one decode gate for uploaded logos (ADR 0024 §2.6,
	// brand.NewLogoGate(brand.LogoDecodeSlots)), built here because this value is
	// built once per process (cmd/tappa); uploads is the admission in front of the
	// body (brandupload.go, step 4) and brandUploadTimeout its read deadline (step 5) --
	// a field so a test can shorten it, set to brandUploadReadTimeout here.
	logoGate           logoNormalizer
	uploads            *uploadAdmission
	brandUploadTimeout time.Duration

	// encoder drives the plaque personalisation relay (M8-05 FAZ B2c-2b,
	// internal/encode). See plaqueencode.go for the whole surface.
	//
	// 🔴 IT IS THE ONE FIELD ON THIS TYPE THAT MAY BE NIL, AND THE EXCEPTION IS
	// ARGUED RATHER THAN SMUGGLED. Every constructor argument above is refused when
	// nil, for the M5-04 reason this file repeats nine times: a capability that is
	// delivered, tested and DEAD in the wired product. This one is different because
	// its absence is a DEPLOYMENT FACT rather than a wiring bug. encode.NewStore
	// refuses a base URL that is not https — sun.BuildTapNDEF's rule, and the right
	// one, because a plaque's NDEF must carry https — and TAPPA_BASE_URL defaults to
	// http://localhost:8080. Requiring it would make `make dev` fail to start, and
	// internal/db/pool.go already records where that ends: "a tool that refuses to
	// start in development is a tool somebody routes around".
	//
	// 🔴 WHAT IS NOT DONE INSTEAD, because both alternatives are worse. The routes are
	// NOT mounted conditionally — dashboard.go's own rule is that "the routing table
	// is complete or it is not, and a route that exists only in some deployments is a
	// route whose absence is indistinguishable from a 404 for a mistyped URL". And a
	// PLACEHOLDER host is not substituted: Q08 is open (ADR 0017 §6
	// md. 11) and a plaque encoded against the wrong host is a physical plaque swap,
	// so inventing one would be the most expensive possible way to keep a constructor
	// happy. A nil encoder answers 503 with a named fault, and cmd/tappa says so in
	// the log at start-up.
	encoder PlaqueEncoder

	// plaqueTapBase is the tap URL a plaque carries ("https://<host>/t"), the SAME value
	// cmd/tappa hands the encode relay, set by the PlaqueDrawingsFrom option. The plaque
	// drawing's QR code is built from it (M12-12); "" — or a base no plaque could be
	// encoded with — draws no QR code at all (plaqueDrawingOf).
	plaqueTapBase string

	// gpsRadiusM is the radius, in metres, within which a shared position counts as
	// "here" -- TAPPA_GPS_RADIUS_M as the decision engine holds it, handed over by
	// cmd/tappa through the GPSRadiusFrom option (M12-34). The Venues page prints it;
	// 0 means the panel was given none, and the page then prints no figure rather than
	// a number of its own.
	gpsRadiusM float64

	// notices sends the "your password was changed" notice after the Account section's
	// change-my-own-password commits (M10 EM-9, passwordnotice.go). It is REQUIRED, for
	// the M5-04 reason: a nil notifier would let a change go unannounced and unrecorded
	// while every test of the change stayed green. Whether anything is SENT is the
	// notifier's mode (TAPPA_RESET_DELIVERY), never this field's presence — "none" still
	// writes the notice row that says nothing was sent.
	notices passwordNotifier

	// inviteMail is the invitation's e-mail route (M10 EM-7B, inviteemail.go): set
	// exactly when TAPPA_INVITE_DELIVERY=email and nil in the panel mode, which
	// NewAdminAuth checks against the configuration both ways. Whether an invitation
	// is mailed or shown is decided by this field and nothing else.
	inviteMail *EmailInvitations

	// adminInvites is the manager invitation (M14-15, admininvites.go), given by the AdminInvitations
	// option; nil answers the gated routes with 503. inviteAcceptLimiter is the invitee's per-address
	// budget in front of the acceptance (its bcrypt).
	adminInvites        panelAdminInvites
	inviteAcceptLimiter *limiter
	// memberships is the membership management (M14-16, adminmembers.go), given by the
	// AdminMemberships option; nil answers its gated routes with 503.
	memberships panelMemberships
	// links is the owner's link between a panel login and its person's employee row (M17-51, ADR 0037 §4); nil:
	// the link routes answer 503 and the Managers page draws no link column.
	links panelLinks
	// anonymiser is the owner's "anonymise this person" (Q13 S6, anonymise.go); anonymiseOn is its switch, true only
	// while the retention period is configured. Off: the routes answer 404 and the card draws nothing of the step.
	anonymiser  panelAnonymiser
	anonymiseOn bool
	// retention is the owner's "anonymise people past retention" (Q13 S7, retention.go); retentionOn is its switch and
	// retentionDays the configured period, both from config.Retention. Off: the routes answer 404 and People draws
	// nothing of the step.
	retention     panelRetention
	retentionOn   bool
	retentionDays int

	// See adminratelimit.go for why there are three and what each may refuse.
	floodLimiter   *limiter
	attemptLimiter *limiter
	// workLimiter bounds every login that reaches the password loop, whatever its
	// outcome — see adminLoginWorkLimit for why the attempt budget alone was not
	// enough once M7-02 made a valid credential self-service.
	workLimiter    *limiter
	accountLimiter *limiter
	// verifyLimiter and identityActLimiter are the account page's per-person budgets (M14-18,
	// accountidentity.go): verification links asked for, and link / unlink / Undo presses.
	verifyLimiter      *limiter
	identityActLimiter *limiter
	// emailChangeLimiter is the address change request's per-PERSON budget and emailUndoLimiter the undo
	// press's per-address one (T173, adminratelimit.go).
	emailChangeLimiter *limiter
	emailUndoLimiter   *limiter
	// emailFloor is emailChangeRequestFloor, a field so a test can measure the exits without its wait;
	// emailLetters the change letters' own queue (nil when invitations are not e-mailed -- the letters go
	// through the same per-mailbox cap and breaker).
	emailFloor     time.Duration
	emailLetters   *emailLetterQueue
	sessionLimiter *limiter
	logoutLimiter  *limiter
	// switchLimiter is the switch's budget, keyed by the person and the address
	// (adminSwitchLimit says why not the session).
	switchLimiter *limiter
	// switchPersonLimiter is the switch's per-person cap across addresses
	// (adminSwitchPersonLimit).
	switchPersonLimiter *limiter
	// encodeLimiter is the plaque relay's own per-session ceiling. It is a SEVENTH
	// bucket rather than a share of sessionLimiter's, and plaqueencode.go's
	// adminEncodeLimit carries the arithmetic for why.
	encodeLimiter *limiter
	// The two brand budgets, keyed on the business (brandactions.go): logo uploads, and
	// accent saves and removals.
	brandUploadLimiter *limiter
	brandWriteLimiter  *limiter

	// oauth is the authorization server's consent half (issue #37, oauthconsent.go), given by the
	// OAuthConsent option; oauthClock is its pending request's clock (nil: time.Now -- a test ages a
	// cookie with it).
	oauth      panelOAuth
	oauthClock func() time.Time

	log *slog.Logger
}

// NewAdminAuth wires the flow. Every dependency is required: a nil recorder would
// silently drop the section 4.6 trail and a nil manager cannot fail safely.
// 🔴 encoder IS THE ONLY PARAMETER THAT MAY BE NIL. The field's own comment carries
// the argument; the short version is that its absence is a deployment fact (no https
// base URL, therefore no NDEF template) rather than a wiring bug, and the surface
// answers 503 with a named fault instead of 404.
//
// opts carries what only one delivery mode has (M10 EM-7B: InvitationsByEmail). It is
// variadic so the panel mode's construction is the call it always was; the mode it
// must match is cfg's, and a mismatch in either direction refuses construction
// (invitationMode).
func NewAdminAuth(admins adminAuthenticator, rec auditRecorder, records panelLedger, queue panelQueue, reviewer panelReviewer, staff panelStaff, invites panelInviter, venues panelVenues, plaques panelPlaques, entries panelRecorder, rules panelRules, scribe panelScribe, books panelBooks, accounts panelAccounts, brands panelBrands, brandWriter panelBrandWriter, encoder PlaqueEncoder, notices passwordNotifier, cfg *config.Config, log *slog.Logger, opts ...AdminAuthOption) (*AdminAuth, error) {
	switch {
	case admins == nil:
		return nil, errors.New("handler: nil admin authenticator")
	case rec == nil:
		return nil, errors.New("handler: nil audit recorder")
	// A NIL LEDGER IS REFUSED RATHER THAN TOLERATED, and the reason is section
	// 4.6 rather than tidiness: a panel that cannot read would have to render
	// SOMETHING for the transactions section, and the only thing it could render
	// is a page with no records on it — which is indistinguishable from a quiet
	// day. The wiring bug has to be impossible to construct, not merely unlikely.
	case records == nil:
		return nil, errors.New("handler: nil transaction ledger")
	// THE SAME ARGUMENT, TWICE MORE (M6-04). A nil queue would render "nothing is
	// waiting for review" — a claim — and a nil reviewer would put an Approve
	// button on a screen where pressing it panics. The M5-04 lesson is that a
	// capability can be delivered, tested and DEAD in the wired product because two
	// halves were never assembled; a constructor that refuses is the only check
	// that runs before a customer finds out.
	case queue == nil:
		return nil, errors.New("handler: nil review queue")
	case reviewer == nil:
		return nil, errors.New("handler: nil reviewer")
	// THE SAME ARGUMENT, TWICE MORE (M6-05 phase B). A nil staff would put Deactivate
	// and Move buttons on a screen where pressing them panics, and a nil inviter would
	// offer an invitation the server cannot mint. Both are the M5-04 shape — a
	// capability delivered, tested and DEAD in the wired product because two halves
	// were never assembled — and a constructor that refuses is the only check that
	// runs before a customer finds out.
	case staff == nil:
		return nil, errors.New("handler: nil employee staff")
	case invites == nil:
		return nil, errors.New("handler: nil inviter")
	// THE SAME ARGUMENT, ONCE MORE (M6-06 phase A). A nil venues would put Add and
	// Save buttons on a screen where pressing them panics, and would leave the
	// locations section unable to say anything true about where a business works.
	// The M5-04 lesson is that a capability can be delivered, tested and DEAD in the
	// wired product because two halves were never assembled; a constructor that
	// refuses is the only check that runs before a customer finds out.
	case venues == nil:
		return nil, errors.New("handler: nil venues")
	// THE SAME ARGUMENT, ONCE MORE (M6-06 phase B). A nil plaques would put Mount
	// and Replace buttons on a screen where pressing them panics, and would leave
	// the section unable to say anything true about which plaque is on which wall —
	// which is the one thing every tap is authenticated by. The M5-04 lesson is that
	// a capability can be delivered, tested and DEAD in the wired product because
	// two halves were never assembled.
	case plaques == nil:
		return nil, errors.New("handler: nil plaques")
	// THE SAME ARGUMENT, ONCE MORE (M6-08) — and here the dead-capability cost is the
	// highest it has been. A nil entries would put "Enter a record by hand" on the
	// roster and a Record it button under a warning screen, and pressing either would
	// panic; the manager whose employee has no phone, and the one closing the
	// forgotten checkout Q18 says the system will never write for itself, would both
	// find the panel's answer to their problem is a crash. The M5-04 lesson is that a
	// capability can be delivered, tested and DEAD in the wired product because two
	// halves were never assembled.
	case entries == nil:
		return nil, errors.New("handler: nil manual recorder")
	// THE SAME ARGUMENT, ONCE MORE (M6-09 phase A), and here the dead capability
	// would be the rulebook itself. A nil rules would put a Policies tab in the
	// navigation whose page panics -- on the ONE screen whose job is to tell a
	// customer which rules their attendance is judged by. The M5-04 lesson is that a
	// capability can be delivered, tested and DEAD in the wired product because two
	// halves were never assembled.
	case rules == nil:
		return nil, errors.New("handler: nil policy rulebook")
	// THE SAME ARGUMENT, ONCE MORE (M6-09 phase B), and this one refuses the gate as
	// well as the buttons. A nil scribe would put an on/off switch and a Save on the
	// policies screen whose handler panics -- and, worse, it would remove the ONLY
	// place `policy:edit` is enforced, because the gate lives inside the writer
	// (internal/domain/tenant.RuleWriter.authorise) rather than in this package.
	case scribe == nil:
		return nil, errors.New("handler: nil policy scribe")
	// THE SAME ARGUMENT, ONCE MORE (M6-12 phase B), and here the dead capability
	// would be the invoice. A nil books would put a Billing tab in the navigation
	// whose page panics, on the ONE screen that says what this product costs — and it
	// would put a "Freeze this month" button on it whose handler crashes. The M5-04
	// lesson is that a capability can be delivered, tested and DEAD in the wired
	// product because two halves were never assembled.
	case books == nil:
		return nil, errors.New("handler: nil billing register")
	// THE SAME ARGUMENT, ONCE MORE (M7-05). A nil accounts would put an Account tab in
	// every navigation whose page panics, on the ONE screen that says which timezone
	// every date in this panel is worked out in — and it would put a Save button under
	// a form whose handler crashes. The M5-04 lesson is that a capability can be
	// delivered, tested and DEAD in the wired product because two halves were never
	// assembled.
	case accounts == nil:
		return nil, errors.New("handler: nil business accounts")
	// A nil brands would make every panel section's chrome panic (M10 WL-8). Refused
	// here, typed nil included, for the M5-04 reason above.
	case isNil(brands):
		return nil, errors.New("handler: nil brand reader")
	// A nil brandWriter would put three forms on the Account section whose routes panic
	// (M10 WL-7) -- the M5-04 reason once more. Typed nil included.
	case isNil(brandWriter):
		return nil, errors.New("handler: nil brand writer")
	// A nil notices would let the Account section change a password with no notice and
	// no notice row (M10 EM-9) -- the M5-04 reason once more. Typed nil included.
	case isNil(notices):
		return nil, errors.New("handler: nil change notifier")
	case cfg == nil:
		return nil, errors.New("handler: nil config")
	}
	choices, err := newAdminChoices(cfg)
	if err != nil {
		return nil, err
	}
	confirm, err := newAdminConfirm(cfg)
	if err != nil {
		return nil, err
	}
	forms, err := adminauth.NewFormBinder(cfg.SessionHMACKey.Reveal())
	if err != nil {
		return nil, err
	}
	switches, err := adminauth.NewSwitchTokens(cfg.SessionHMACKey.Reveal())
	if err != nil {
		return nil, err
	}
	if log == nil {
		log = slog.Default()
	}
	// THE ONE LOGO DECODE GATE (ADR 0024 §2.6, WL-3's hand-off). N = brand.LogoDecodeSlots
	// is the rule's result, not a choice made here; TestBrandUpload_TheGateIsBuiltOnceWithTheRulesSlots
	// pins this call and its argument.
	logoGate, err := brand.NewLogoGate(brand.LogoDecodeSlots)
	if err != nil {
		return nil, err
	}
	pdfFaces, err := loadScheduleFaces()
	if err != nil {
		return nil, err
	}
	a := &AdminAuth{
		admins:         admins,
		audit:          rec,
		ledger:         records,
		queue:          queue,
		reviewer:       reviewer,
		staff:          staff,
		invites:        invites,
		venues:         venues,
		plaques:        plaques,
		entries:        entries,
		rules:          rules,
		scribe:         scribe,
		books:          books,
		accounts:       accounts,
		brands:         brands,
		brandWriter:    brandWriter,
		logoGate:       logoGate,
		pdfFaces:       pdfFaces,
		uploads:        newUploadAdmission(brandUploadsInFlight),
		encoder:        encoder,
		notices:        notices,
		cookies:        adminauth.NewCookies(cfg),
		identityGate:   adminauth.NewIdentityGate(cfg.AdminIdentity),
		short:          newAdminCookies(cfg),
		choices:        choices,
		confirm:        confirm,
		forms:          forms,
		switches:       switches,
		baseURL:        originOf(cfg.BaseURL),
		floodLimiter:   newLimiter(adminFloodLimit, adminFloodPeriod),
		attemptLimiter: newLimiter(adminAttemptLimit, adminAttemptPeriod),
		workLimiter:    newLimiter(adminLoginWorkLimit, adminLoginWorkPeriod),
		accountLimiter: newLimiter(adminAccountLimit, adminAccountPeriod),

		verifyLimiter:      newLimiter(adminVerifyRequestLimit, adminVerifyRequestPeriod),
		identityActLimiter: newLimiter(adminIdentityActLimit, adminIdentityActPeriod),
		emailChangeLimiter: newLimiter(adminEmailChangeLimit, adminEmailChangePeriod),
		emailUndoLimiter:   newLimiter(adminEmailUndoLimit, adminEmailUndoPeriod),
		emailFloor:         emailChangeRequestFloor,
		sessionLimiter:     newLimiter(adminSessionLimit, adminSessionPeriod),
		logoutLimiter:      newLimiter(adminLogoutLimit, adminLogoutPeriod),
		switchLimiter:      newLimiter(adminSwitchLimit, adminSwitchPeriod),

		inviteAcceptLimiter: newLimiter(adminInviteAcceptLimit, adminInviteAcceptPeriod),

		switchPersonLimiter: newLimiter(adminSwitchPersonLimit, adminSwitchPersonPeriod),
		encodeLimiter:       newLimiter(adminEncodeLimit, adminEncodePeriod),
		log:                 log,

		brandUploadLimiter: newLimiter(brandUploadLimit, brandUploadPeriod),
		brandWriteLimiter:  newLimiter(brandWriteLimit, brandWritePeriod),
		brandUploadTimeout: brandUploadReadTimeout,
		collisions:         newLimiter(collisionLimit, collisionPeriod),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(a)
		}
	}
	if err := invitationMode(cfg.InviteDelivery, a.inviteMail); err != nil {
		return nil, err
	}
	// The address change letters' queue and its worker (T173): only where the panel e-mails, and only
	// where the identity surface exists.
	if a.inviteMail != nil && a.identityGate.Open(adminauth.SurfaceAccountIdentity) {
		a.emailLetters = newEmailLetterQueue(emailLetterQueueSize, a.inviteMail, log)
	}
	// 🔴 A CONFIGURATION THAT HOLDS THE API KEY'S HMAC KEY IS ONE THAT ISSUES KEYS (M11 API-3, the
	// second round's D3): config.Load makes TAPPA_API_KEY_HMAC_KEY required, so every production
	// Config carries it, and a panel built from one WITHOUT the keys service would draw the
	// section with "not available" -- and with it take away the owner's revocation, the defence
	// K-26 keeps open. Refused here at start-up rather than discovered on an incident.
	// TestNewAdminAuth_TheKeysServiceMatchesTheConfiguration; cmd/tappa's wiring is pinned by
	// TestAPIKeyWiring_TheKeysServiceReachesThePanel.
	// 🔴 THE SAME FOR THE LIVE QR SCREENS (M16-20): a configuration that holds TAPPA_LIVE_QR_KEY serves
	// the screen page, and a panel built without the screens service could neither add a screen nor
	// REMOVE one -- a paired screen nobody can revoke. Refused at start-up.
	if cfg.LiveQRConfigured() && a.liveQR == nil {
		return nil, errors.New("handler: the configuration holds the live QR key and the panel was given no screens service (LiveQRScreens)")
	}
	if cfg.APIKeyHMACKey.Len() > 0 && a.apiKeys == nil {
		return nil, errors.New("handler: the configuration holds the API key's HMAC key and the panel was given no keys service (IntegrationKeys)")
	}
	// 🔴 THE SAME FOR THE WEBHOOK (M11 API-9): a configuration that holds TAPPA_WEBHOOK_KEK (every
	// production one -- config.Load requires it outside dev) is one that offers the webhook, and a
	// panel built without the service would take away the owner's switch-off (K-26). Pinned by
	// TestNewAdminAuth_TheWebhookServiceMatchesTheConfiguration and cmd/tappa's
	// TestWebhookWiring_TheEndpointServiceReachesThePanel.
	// 🔴 THE SAME FOR THE OAUTH CONSENT (issue #37, ADR 0047): TAPPA_OAUTH_HMAC_KEY is required by
	// config.Load, so every production Config carries it, and a panel without the authorization server
	// would answer every app's "Connect" with a 503. Refused at start-up (cmd/tappa passes OAuthConsent).
	if cfg.OAuthHMACKey.Len() > 0 && isNil(a.oauth) {
		return nil, errors.New("handler: the configuration holds the OAuth HMAC key and the panel was given no authorization server (OAuthConsent)")
	}
	if cfg.WebhookKEK.Len() > 0 && a.webhook == nil {
		return nil, errors.New("handler: the configuration holds the webhook KEK and the panel was given no webhook service (IntegrationWebhook)")
	}
	return a, nil
}

// adminLoginPath is where the panel's sign-in page is mounted.
//
// 🔴 IT BECAME A CONSTANT IN M7-01 BECAUSE A SECOND SURFACE STARTED LINKING TO IT.
// The string appeared four times in this file — two route registrations and two
// redirects — which was survivable while every user of it was in this file. The
// landing page's "Sign in" link is the fifth use and the first one in a different
// feature, and a marketing page pointing at a route somebody renamed is a dead
// button on the most public URL in the product. handler.Marketing reads this
// constant, so the link and the route are the same string at compile time rather
// than two strings a test has to notice have diverged.
//
// ⚠️ IT STAYS A STRING LITERAL, AND pages.AdminLoginPath IS ITS TWIN (M12-06). The
// sign-up wizard's header has no view field to carry this path, so pages holds the
// same string; TestSignupSurface_EverySignInLinkGoesToTheSignInPage fails if the two
// differ. Writing this as `= pages.AdminLoginPath` was tried and broke
// TestEmployeeRoutes_DerivationIsNotVacuous: that cookie-net scan resolves route
// names from literal constants only, and must not be loosened for a convenience.
const adminLoginPath = "/admin/login"

// Mount registers the routes on r.
//
// The protected group carries httpx.RequireAdmin, which is what M6-02 mounts the
// dashboard inside. Everything it guards costs one resolver read plus one UPDATE
// per request (adminauth.Manager.Verify), so it is applied to the group and never
// globally.
func (a *AdminAuth) Mount(r chi.Router) {
	r.Get(adminLoginPath, a.LoginPage)
	r.Post(adminLoginPath, a.Login)
	r.Get("/admin/login/choose", a.ChoosePage)
	r.Post("/admin/login/choose", a.Choose)
	// THE E-MAILED VERIFICATION LINK'S LANDING (M14-18, accountidentity.go): reachable without a
	// session -- it writes a short-lived cookie and redirects to the account page, it verifies nothing
	// (R19). Its own flood ceiling; mounted only while TAPPA_ADMIN_IDENTITY is on.
	a.mountGated(r, adminauth.SurfaceAccountIdentity, func(r chi.Router) {
		r.With(a.floodGate("admin_verify_link")).Get(verifyLinkPath, a.verifyLinkLanding)
		// M14-22: the link by e-mail's landing -- the same shape (a cookie and a redirect, nothing spent).
		r.With(a.floodGate("admin_link_landing")).Get(linkLandingPath, a.linkLanding)
		// T173: the address change link's landing -- the same shape (a cookie and a redirect, nothing
		// spent). The UNDO link's page and press are mounted by their own call (MountEmailUndo).
		r.With(a.floodGate("admin_email_change_link")).Get(emailChangeLandingPath, a.emailChangeLanding)
	})

	// THE OAUTH CONSENT'S READS (issue #37, oauthconsent.go): the two GETs, each on ADR 0047 §4.2's own
	// chain; the approval and the refusal are in mountWriting, the front door in internal/handler/oauthapi.
	a.mountOAuthReads(r)

	// THE DASHBOARD GROUP. Protect() carries the whole chain, so the panel mounts
	// inside this group — or uses Protect() in its own — and inherits every stage.
	//
	// M6-02 FILLED IT. mountSections (dashboard.go) registers one GET per
	// pages.PanelSection, /admin among them — Transactions is the section sign-in
	// lands on. There is no bare placeholder route left.
	r.Group(func(r chi.Router) {
		r.Use(a.Protect())
		a.mountSections(r)
	})

	// 🔴 THE PANEL'S MUTATING ROUTES ARE MOUNTED OUTSIDE THAT GROUP, on purpose.
	// They need the Origin check ahead of the resolver, and middleware added inside
	// the group above can only ever run after it. See AdminAuth.ProtectWriting for
	// the measurement that made this a separate mount rather than one more r.Use.
	a.mountWriting(r)

	// 🔴 THE ENCODE RELAY'S ONE READ (2026-11-10, plaqueencode.go → plaqueEncodeBusiness): which
	// business the app's session encodes for, asked before a plaque is touched. A GET, so it is not
	// in mountWriting (whose routes are the panel's writes, and whose two chains end in the form
	// binding and, for the main group, the suspension ring -- neither fits a read the app makes
	// without a page). It is not in the dashboard group either, because that chain has no Origin
	// check: the round routes refuse a caller that does not declare the panel's origin BEFORE the
	// resolver, and this read about the same session keeps that order. ProtectWriting's first four
	// stages, in its order, and nothing else.
	r.Group(func(r chi.Router) {
		r.Use(a.floodGate("admin_panel"))
		r.Use(a.sameOriginGate)
		r.Use(a.requireAdmin())
		r.Use(a.sessionGate)
		r.Use(a.scopeGate) // M17-04: the plaques are head office's
		r.Get(plaqueEncodeBusinessHref, a.plaqueEncodeBusiness)
	})

	// 🔴 SIGN-OUT IS A SEPARATE GROUP, AND THE REASON IS AN INVARIANT: ENDING YOUR
	// OWN SESSION MUST NOT BE REFUSABLE BY A THIRD PARTY.
	//
	// Round 12 put the refusing address gate in front of both protected routes. An
	// audit measured what that bought: an operator's own 100 page loads spent half
	// the window, somebody sharing the address key (one NAT, one IPv6 /64) spent the
	// rest, and the victim's POST /admin/logout came back 429 with the session still
	// LIVE. Nothing else could have ended it: "sign out everywhere" has no route
	// mounted, disabling an admin is M6-05, and there is no server-side expiry.
	//
	// 🔴 ROUND 14 THEN OVERCORRECTED, AND AN AUDIT MEASURED THAT TOO. Exempting
	// sign-out from refusal entirely did not make it "unbudgeted", it made it
	// UNBOUNDED — a different threat model and a worse one:
	//
	//	10000 anonymous POST /admin/logout, ONE address, Origin set
	//	  -> 10000 resolver reads, codes {303: 10000}, nothing refused
	//	CONTROL, 10000 anonymous GET /admin
	//	  -> 3000 reads, {303: 3000, 429: 7000}
	//
	// One route with no ceiling at all, on the SAME connection pool the tap surface
	// depends on. The choice had been framed as a binary — refuse (lockout) or never
	// refuse (unbounded) — and there is a third option, which is what this group now
	// does: sign-out gets its OWN ceiling, ten times the panel's.
	//
	// WHAT THAT TRADES, EXACTLY, because it is a weaker invariant than round 14's
	// and must not be described as the same one:
	//	BEFORE  a third party could never refuse your sign-out; an anonymous caller
	//	        could make unlimited resolver reads on this route.
	//	NOW     a third party must spend adminLogoutLimit requests in one window to
	//	        refuse your sign-out — 30000, ten times what it takes to deny the
	//	        rest of the panel, and loud in the flood log — and the amplifier is
	//	        bounded at the same number.
	// A legitimate operator signs out a handful of times per window and cannot
	// approach it (measured: TestAdminLogout_CannotBeBlockedByAThirdParty burns BOTH
	// the panel ceiling and 3000 sign-outs, and the victim still signs out).
	//
	// THE CHAIN:
	//	logoutGate      sign-out's own wide ceiling — the ONLY thing that may refuse
	//	                here, and it is deliberately not the panel's bucket.
	//	meterOnly       still charges the PANEL bucket so this route cannot be used
	//	                as a free amplifier for the routes that share it.
	//	sameOriginGate  a FREE refusal, BEFORE the resolver, so a browser-driven
	//	                cross-site flood costs zero database work. Defence in depth,
	//	                not the bound: curl sets an Origin header trivially.
	//	requireAdmin    the gate itself.
	r.Group(func(r chi.Router) {
		r.Use(a.logoutGate)
		r.Use(a.meterOnly("admin_logout"))
		r.Use(a.sameOriginGate)
		r.Use(a.requireAdmin())
		r.Post("/admin/logout", a.Logout)
	})
}

// floodGate is the per-address ceiling as a middleware, so it can be mounted in
// front of the resolver rather than called from inside a handler.
//
// It is the same budget and the same counter the four unauthenticated auth routes
// charge (a.flooded); nothing new is introduced. M6-02 mounts the dashboard inside
// this group and inherits it.
func (a *AdminAuth) floodGate(where string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if a.flooded(w, r, clientIP(r), where) {
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// meterOnly charges the address budget and NEVER refuses. It keeps a route from
// being a free amplifier for the budget the other routes rely on, without letting
// a third party turn that budget into a lockout.
func (a *AdminAuth) meterOnly(where string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if n := a.floodLimiter.Charge(clientIP(r)); a.floodLimiter.FirstOverLimit(n) {
				a.log.Warn("panel auth flood ceiling reached (metered, not refused)",
					"ip", clientIP(r), "at", where, "limit", adminFloodLimit)
			}
			next.ServeHTTP(w, r)
		})
	}
}

// logoutGate is sign-out's own address ceiling: very wide, and separate from the
// panel's so that burning one cannot deny the other. See the sign-out group for
// the invariant it trades and the measurement behind it.
func (a *AdminAuth) logoutGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := clientIP(r)
		if n := a.logoutLimiter.Charge(ip); n > adminLogoutLimit {
			if a.logoutLimiter.FirstOverLimit(n) {
				a.log.Warn("panel sign-out ceiling reached", "ip", ip,
					"limit", adminLogoutLimit, "period", adminLogoutPeriod.String())
			}
			a.renderProblem(w, r, http.StatusTooManyRequests, problemAdminTooMany)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// sameOriginGate refuses a cross-origin request BEFORE the resolver runs, so the
// refusal is free. Defence in depth only — an attacker who is not a browser sets
// the header themselves.
//
// ⚠️ THE LOG LINE NAMES THE ROUTE, and it did not until M6-04 added a second user
// of this gate. It said "panel sign-out refused" whatever it had refused, so a
// cross-origin attack on the decision endpoint would have appeared in the log as a
// sign-out event and sent an incident response at the wrong route. The method and
// path are what distinguish them, so both are printed.
func (a *AdminAuth) sameOriginGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !a.sameOrigin(r) {
			a.log.Warn("panel request refused: not same-origin",
				"method", r.Method, "path", r.URL.Path, "ip", clientIP(r))
			a.redirect(w, "/admin")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// sessionGate is the THIRD stage: a per-session budget, applied AFTER the identity
// is known and keyed on the session's own UUID. It bounds what one session can do
// without letting anybody else spend that budget.
func (a *AdminAuth) sessionGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if a.sessionSpent(r) {
			a.renderProblem(w, r, http.StatusTooManyRequests, problemAdminTooMany)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// sessionSpent charges the request's live session one unit of its budget and reports
// whether the budget is now exceeded (logged once per window). No live session: no
// charge, false. sessionGate answers true with 429; the sign-in page answers it with the
// form (loginPageSignedIn), because signing in again is the way out of a spent budget.
func (a *AdminAuth) sessionSpent(r *http.Request) bool {
	id := httpx.AdminOf(r)
	if !id.Live() {
		return false
	}
	key := id.Admin.SessionID.String()
	n := a.sessionLimiter.Charge(key)
	if n <= adminSessionLimit {
		return false
	}
	if a.sessionLimiter.FirstOverLimit(n) {
		a.log.Warn("panel session budget reached", "session_id", key,
			"limit", adminSessionLimit, "period", adminSessionPeriod.String())
	}
	return true
}

// requireAdmin is the bare gate, without any budget. Only the sign-out group uses
// it directly; everything else goes through Protect.
func (a *AdminAuth) requireAdmin() func(http.Handler) http.Handler {
	return httpx.RequireAdmin(a.cookies, a.admins, http.HandlerFunc(a.requireLogin))
}

// Protect is the middleware M6-02 puts in front of every dashboard route. It is
// exported so the dashboard does not have to know how an admin is resolved, and so
// there is exactly ONE place that decides what an unauthenticated panel request
// gets.
// 🔴 IT CARRIES THE BUDGETS, NOT JUST THE GATE, and that is a correction. Round 12
// added the address shield inside Mount's own group while leaving this EXPORTED
// symbol as the bare gate — so an M6-02 that mounted the dashboard in its own
// group with a.Protect() would have reinstated the unbudgeted resolver read that
// round 12 existed to close. The guarantee lived in a comment saying "M6-02 mounts
// inside this group"; nothing enforced it, and the exported symbol was the one
// WITHOUT the protection. Composing here makes the safe thing the only thing a
// caller can reach.
func (a *AdminAuth) Protect() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		// Order is tap.go's, and it is load-bearing: shield -> identity -> session
		// budget. The shield must precede the resolver (it is what bounds the cost
		// of an anonymous caller) and the session budget must follow it (it needs
		// an identity to key on).
		//
		// scopeGate is LAST (M17-04): it needs the identity, and a route it refuses reads nothing.
		return a.floodGate("admin_panel")(a.requireAdmin()(a.sessionGate(a.scopeGate(next))))
	}
}

// ProtectWriting is Protect with the Origin check inserted BEFORE the resolver. It
// is what a state-changing panel route mounts (today: POST /admin/review, M6-04).
//
// 🔴 THE POSITION OF sameOriginGate IS THE WHOLE DIFFERENCE, AND THE FIRST VERSION
// PUT IT IN THE WRONG PLACE. M6-04 shipped the gate INSIDE the protected group,
// i.e. after requireAdmin and after sessionGate, while its own comment said it was
// "the same defence POST /admin/logout uses". Measured, it was not — sign-out mounts
// the gate ahead of the resolver on purpose, and adminlogin.go states the reason in
// one line: "a FREE refusal, BEFORE the resolver, so a browser-driven cross-site
// flood costs zero database work".
//
// WHAT THE WRONG ORDER COST, MEASURED with a resolver counter on the real router:
//
//	cross-origin POST /admin/review  -> 303, resolver calls 1   <- the defect
//	cross-origin POST /admin/logout  -> 303, resolver calls 0
//	300 cross-origin POSTs           -> 429 at #301, and then the operator's OWN
//	                                    GET /admin answered 429 as well
//
// So a page on a DIFFERENT ORIGIN OF THE SAME SITE — a subdomain with an XSS, a
// subdomain takeover, the http twin of the https origin; SameSite=Lax stops a true
// cross-site page but not these — could spend a signed-in manager's whole session
// budget and lock them out of their own panel for ten minutes, unable to clear the
// approval queue, while charging us 301 unbudgeted session lookups.
//
// 🔴 IT IS ALSO THE SAME MISTAKE THIS FILE ALREADY RECORDS AT adminFloodLimit:
// copying a pattern without COUNTING ITS PARTS. tap.go's shape is
// ByAddress -> Identify -> BySession and round 12 copied only the first stage;
// M6-04 copied sign-out's gate without copying its POSITION.
//
// 🔴 ITS LAST RING IS THE SUSPENSION GATE (ADR 0025 §3, OP-15 phase B), so every
// route mounted behind this chain — today mountWriting's main group with its two
// nested groups, tomorrow whatever is added there — is refused for a suspended
// business without a line of its own. It sits after sessionGate because it writes a
// row per refusal, and suspension.go carries why that order bounds the rows. The
// routes a suspension must NOT stop are not exempted by path: they hang off
// protectWritingThroughSuspension, which is this chain without that ring.
func (a *AdminAuth) ProtectWriting() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return a.floodGate("admin_panel")(
			a.sameOriginGate(
				a.requireAdmin()(
					a.sessionGate(
						a.formBindingGate(
							// M17-04: the scope's class before the suspension ring, so that ring stays the last.
							a.scopeGate(
								a.suspensionGate(next)))))))
	}
}

// protectWritingThroughSuspension is ProtectWriting WITHOUT the suspension ring, and
// nothing else differs: the Origin check ahead of the resolver, the address shield,
// the identity and the session budget are the same four stages in the same order.
//
// 🔴 IT IS THE NAMED CHAIN OF ADR 0025 §3's CLOSED EXCEPTION LIST, and it has exactly
// one user: the sibling group at the end of mountWriting, which holds the admin's own
// password, the four record paths (adding a person, re-inviting, and the manual
// record's two steps), K-26's defences (revoking API keys, switching the webhook
// off) and, while TAPPA_ADMIN_IDENTITY is on, signing yourself out everywhere, switching
// businesses, and the two membership presses that narrow who can act for the business -- disabling a
// membership and making an owner a manager (ADR 0025's M14 note, M14-11, M14-10, M14-16). The record paths are not the business's settings but how an attendance record
// gets written or recovered (§4.3, §4.6) -- a suspension stops writes, not evidence --
// and the defences only take away what the business exposes. An exception made by PATH
// would open or close silently on a rename; made by GROUP, it is a visible edit in one
// function, and TestSuspensionRoutes_EveryPanelWriteIsGatedOrANamedException derives
// the whole set from the router rather than from this comment.
func (a *AdminAuth) protectWritingThroughSuspension() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return a.floodGate("admin_panel")(
			a.sameOriginGate(
				a.requireAdmin()(
					a.sessionGate(
						a.formBindingGate(
							a.scopeGate(next))))))
	}
}

// requireLogin is what an unauthenticated panel request lands on: a 303 to the
// login form.
//
// A DATABASE FAILURE GETS THE SAME REDIRECT but a different LOG LINE. Telling the
// visitor two stories would mean the panel announcing its own outage to anyone who
// asks; not telling OURSELVES would mean an outage looking like a wave of expired
// sessions.
func (a *AdminAuth) requireLogin(w http.ResponseWriter, r *http.Request) {
	if a.scopeUnavailable(w, r) {
		return
	}
	if err := httpx.AdminOf(r).Err; err != nil {
		a.log.Error("panel: could not resolve the admin session", "err", err)
	}
	a.redirect(w, adminLoginPath)
}

// scopeUnavailable answers a request whose session was proved but whose scope could not be read
// (adminauth.ErrScopeUnavailable, M17-03, ADR 0052 Ç1): a 503 and the read-failure page, before any
// handler ran -- never the sign-in page (an outage must not read as a lost password) and never the
// request served as if the person could see everything. It reports whether it answered.
func (a *AdminAuth) scopeUnavailable(w http.ResponseWriter, r *http.Request) bool {
	err := httpx.AdminOf(r).Err
	if !errors.Is(err, adminauth.ErrScopeUnavailable) {
		return false
	}
	a.log.Error("panel: could not read the admin's scope", "err", err)
	a.renderProblem(w, r, http.StatusServiceUnavailable, problemPanelUnavailable)
	return true
}

// The failure screens. problemAdminRestart is ONE value used for several internal
// outcomes, exactly as problemBadLink is in the activation flow, and for the same
// reason: the distinction belongs in audit_log, not in a response body.
var (
	problemAdminNoCookie = pages.ProblemView{
		Title:   "Your browser didn't keep the sign-in",
		Message: "Taptime needs a cookie to sign you in, and this browser is not storing one.",
		Hint:    "Allow cookies for this site, or turn off private browsing, then try again.",
	}
	problemAdminRestart = pages.ProblemView{
		Title:   "That sign-in step expired",
		Message: "The choice of business is only valid for a few minutes.",
		Hint:    "Start again from the sign-in page.",
	}
	problemAdminTooMany = pages.ProblemView{
		Title:   "Too many attempts",
		Message: "We have stopped accepting sign-ins from here for a few minutes.",
		Hint:    "Wait a little and try again.",
	}
	// problemAdminBusy is the answer when the process-wide password-work gate refused
	// (adminauth.ErrBusy, backlog T86): too many password checks at once across all callers.
	// ONE value for every gated panel act and every address typed -- it is decided before the
	// address is read -- so it says nothing about the address; and nothing was checked, so
	// nothing was changed.
	problemAdminBusy = pages.ProblemView{
		Title:   "Taptime is busy",
		Message: "Too many passwords are being checked right now, so yours was not checked. Nothing was changed.",
		Hint:    "Try again in a minute.",
	}
	problemAdminServer = pages.ProblemView{
		Title:   "Something went wrong on our side",
		Message: "You were not signed in and nothing was changed.",
		Hint:    "Try again in a minute.",
	}
	// 🔴 THIS SCREEN EXISTS SO THAT A FAILED READ CANNOT LOOK LIKE A QUIET DAY
	// (section 4.6, and the class M5-11 closed). When the panel cannot reach the
	// database the honest answer is "we could not look", never a page listing no
	// records — those are different facts and only one of them is measured.
	// The wording says explicitly that nothing is missing FROM THE RECORD, because
	// the first thing a manager fears on this screen is that a day was lost.
	problemPanelUnavailable = pages.ProblemView{
		Title:   "We could not read your records",
		Message: "The panel could not reach the database, so this page is not showing anything. Nothing has been changed and no record has been lost.",
		Hint:    "Try again in a minute.",
	}
	// problemPanelWriteFailed is the same outage told to somebody who was WRITING.
	//
	// 🔴 THE SENTENCE ABOVE IS WRONG ON A WRITE PATH, and an audit measured how wrong:
	// a manager who pressed a button is told "this page is not showing anything", which
	// describes a screen they were not reading and says nothing about the act they just
	// attempted. The two facts they need are whether it happened and whether to press
	// again.
	//
	// ✅ "NOTHING WAS WRITTEN" IS A MEASURED CLAIM, NOT A COMFORT. Every panel write
	// runs inside db.WithTenant, so a failed statement rolls the whole transaction back
	// — the record AND its audit row — which is asserted for this task's own path by
	// TestManualDB_TheRecordAndItsAuditRowSHAREATransaction (it breaks the trail side
	// and counts rows). A security lens confirmed the same for the shipped sentence's
	// last clause.
	//
	// ✅ SINCE BACKLOG T21 EVERY PANEL WRITE ROUTE ANSWERS A DATABASE FAILURE WITH THIS
	// PAGE, OR WITH problemPanelWriteUnfinished BELOW -- never with the reader's page. The
	// call sites were classified one by one: a read before the write (nothing reached
	// the write, so nothing was written), the write itself (one db.WithTenant
	// transaction or one SECURITY DEFINER call: the act and its trail row roll back
	// together, measured for the manual entry by
	// TestManualDB_TheRecordAndItsAuditRowSHAREATransaction and for the address change by
	// TestEmployeeEmailDB_AFailedChangeWritesNothingAndARetryWritesOnce, read for the
	// rest), and the few that fail AFTER something was committed, which get the other
	// page. A helper shared with a GET picks by method (readFailedProblem).
	//
	// 🔴 THE CENSUS IS DERIVED BY
	// TestPanelProblemPages_CountTheWriteRoutesStillTellingReadersTheirPageIsEmpty,
	// which parses this package and classifies every call site against the routes
	// mountWriting registers, and now fails on any write handler that names the reader's
	// page. An integer written here would be a second representation of a set the code
	// owns.
	problemPanelWriteFailed = pages.ProblemView{
		Title:   "We could not save that",
		Message: "The panel could not reach the database, so nothing was written: no record, no change and no trail entry. What you were looking at before is unchanged.",
		Hint:    "Try again in a minute — pressing again will not enter it twice.",
	}
	// problemPanelWriteUnfinished is a write that failed AFTER part of it was committed
	// (T21): an invitation whose row committed and whose link was never shown, and an
	// identity act whose fresh session left its trail before the act itself failed.
	// "Nothing was written" would be false there, and "Nothing has been changed" too; what
	// stays true is §4.6's -- nothing is deleted and no record is lost.
	// problemExportNotRecorded is a bulk export (hours or billing CSV) refused because its
	// audit row could not be written (backlog T18). Both halves are true by construction:
	// the row is written before any header of the file, so nothing was downloaded, and the
	// route is a read, so nothing was changed.
	problemExportNotRecorded = pages.ProblemView{
		Title:   "We couldn't record this export",
		Message: "Every export is logged before it downloads, and this time the log entry could not be saved. Nothing was downloaded and your records are unchanged.",
		Hint:    "Try again in a minute.",
	}
	problemPanelWriteUnfinished = pages.ProblemView{
		Title:   "We could not finish that",
		Message: "Something failed part-way through, so part of it may already be saved. Nothing has been deleted and no record has been lost.",
		Hint:    "Open the page again to see what was saved before you press again.",
	}
)

// readFailedProblem is the problem page for a failed read in a helper a GET and a POST
// share (T21): to a reader it is problemPanelUnavailable; to somebody who pressed a
// button -- whose write was refused before the read, so nothing was written -- it is
// problemPanelWriteFailed.
func readFailedProblem(r *http.Request) pages.ProblemView {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return problemPanelUnavailable
	}
	return problemPanelWriteFailed
}

// LoginPage serves GET /admin/login: a visitor already signed in is sent to the
// panel; anybody else gets the synchronizer token minted and the form rendered.
//
// THE SIGNED-IN CHECK (T318) RUNS ONLY WHEN A PANEL COOKIE IS PRESENT, after the
// address shield and before anything is minted:
//
//	no cookie       the form, exactly as before -- zero database work.
//	live session    303 to where a completed sign-in lands (landAfterSignIn: the
//	                panel, or a pending app consent), no sign-in state minted. Even
//	                with ?recovered=1: the sentence is for somebody about to sign in.
//	                A pending request cookie that does not open is cleared and
//	                answered with the consent's 400 "start again" page instead.
//	dead cookie     the form, and the cookie is cleared. requireLogin sends a dead
//	                cookie here without clearing it; clearing it HERE is what keeps
//	                GET /admin -> login from resolving it again on every load.
//	outage          the form, cookie kept, logged as requireLogin logs it: the
//	                sign-in page must keep working through a database blip.
//	live, budget    the FORM, not sessionGate's 429 (round 2 of T318's review): a
//	spent           session whose budget is spent can only get a fresh one by
//	                signing in again, and the POST needs the state this GET mints.
//	                The charge still happens (sessionSpent), so the budget counts
//	                this page; the resolve already ran, so the form costs nothing
//	                more, and the address shield still bounds the anonymous load.
//
// THE SHIELD COMES FIRST and that order is pinned (TestAdminAuth_FloodCeilingRefusesEveryUnauthenticatedRoute
// counts the resolver on an exhausted address): moved after the resolve, an
// exhausted address would buy a resolver read per request on a cookie it invented.
//
// IT IS httpx.RequireAdmin, THE GATE Protect USES, not a second resolver: whatever
// the panel accepts as signed in this accepts, whatever it refuses this refuses, in
// either TAPPA_ADMIN_IDENTITY setting.
func (a *AdminAuth) LoginPage(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	if a.flooded(w, r, ip, "admin_login_page") {
		return
	}
	if _, err := a.cookies.Read(r); err == nil {
		httpx.RequireAdmin(a.cookies, a.admins, http.HandlerFunc(a.loginPageWithoutSession))(
			http.HandlerFunc(a.loginPageSignedIn)).ServeHTTP(w, r)
		return
	}
	a.renderLoginForm(w, r)
}

// loginPageSignedIn is LoginPage's answer to a live session: where a sign-in lands,
// or the form when the session's budget is spent (see LoginPage).
func (a *AdminAuth) loginPageSignedIn(w http.ResponseWriter, r *http.Request) {
	if a.sessionSpent(r) {
		a.renderLoginForm(w, r)
		return
	}
	a.landAfterSignIn(w, r, "/admin")
}

// loginPageWithoutSession is LoginPage's answer to a panel cookie that did not
// resolve to a live session. See LoginPage for the dead-cookie and outage rows.
func (a *AdminAuth) loginPageWithoutSession(w http.ResponseWriter, r *http.Request) {
	if a.scopeUnavailable(w, r) {
		return
	}
	if err := httpx.AdminOf(r).Err; err != nil {
		a.log.Error("panel: could not resolve the admin session on the sign-in page", "err", err)
	} else {
		a.cookies.Clear(w)
	}
	a.renderLoginForm(w, r)
}

// renderLoginForm mints the synchronizer token and renders the form.
func (a *AdminAuth) renderLoginForm(w http.ResponseWriter, r *http.Request) {
	// A FRESH pair on every render, rather than reusing an existing cookie. It
	// costs 64 bytes of randomness and it means a token left in a shared browser is
	// superseded the moment anyone loads the page again.
	st, err := newAdminLoginState()
	if err != nil {
		// The message says "csrf" rather than the word redline R7 matches
		// inside a log call: an innocent MESSAGE reddening CI is how a net gets
		// loosened under pressure (activate.go states the same reasoning).
		a.log.Error("panel: minting the sign-in csrf value failed", "err", err)
		a.renderProblem(w, r, http.StatusInternalServerError, problemAdminServer)
		return
	}
	a.short.setLogin(w, st)
	// Any choice blob from an abandoned attempt is dead the moment a new login
	// starts: leaving it would let a stale verified set survive into a new attempt.
	a.short.clear(w, adminChoiceCookieName)
	a.renderLoginScreen(w, r, http.StatusOK, pages.AdminLoginView{
		CSRFToken: st.csrf,
		ResetHref: adminResetPath,
		// THE SAME TWO CONSTANTS THE LANDING PAGE IS BUILT FROM, and that is the
		// point of passing them rather than writing "/signup" and "3" into the
		// markup: marketing.go's Landing reads signupPath and foundingFreeMonths for
		// the reasons LandingView records, and a free period advertised here that
		// disagrees with the one migration 00016 actually grants is the worst kind of
		// wrong page, because both halves look right on their own.
		SignupHref: signupPath,
		FreeMonths: foundingFreeMonths,
		// 🔴 THE QUERY IS READ, NOT BELIEVED. It decides one sentence and nothing
		// else — no cookie is cleared, no row is read, no state changes — which is
		// why a value anybody can type is safe to act on here. See
		// adminResetDoneQuery.
		Recovered: r.URL.Query().Get("recovered") == "1",
	})
}

// Login serves POST /admin/login.
//
// ORDER OF CHECKS, and why each is where it is:
//
//	flood ceiling     BEFORE anything; the only position a limiter can shed load.
//	Origin            strict. A cross-origin POST here would be login CSRF, whose
//	                  result is the VICTIM signed in as the ATTACKER.
//	login cookie      no cookie means no synchronizer token to compare.
//	form parse
//	synchronizer      the load-bearing CSRF check.
//	attempt budget    BEFORE the password work, because the password work is the
//	                  expensive thing it exists to bound (~380 ms per candidate).
//	Authenticate      the resolver, the bcrypt loop and the dummy, all inside
//	                  adminauth so no handler can skip one.
func (a *AdminAuth) Login(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	if a.flooded(w, r, ip, "admin_login") {
		return
	}
	st, ok := a.beginPost(w, r, ip, "admin_login")
	if !ok {
		return
	}

	// THE BUDGET IS RESERVED BEFORE THE PASSWORD WORK AND SETTLED AFTER IT (backlog T90), so exactly
	// adminAttemptLimit failures are answered normally and the next one is refused -- rather than the
	// limit-th request being the one that trips. It used to be Allowed here and Charge in failLogin,
	// two locked steps with a ~2 s sign-in between them: N simultaneous wrong passwords all read
	// Allowed and the budget of 10 admitted N. Now the unit is taken here, in one locked step; failLogin
	// keeps it, and every other exit (a sign-in, the picker, a 500, a busy gate) gives it back, so only a
	// failure is counted -- the budget's meaning is unchanged. The decision reads the ADDRESS's count
	// only, before the email is looked up, so it says nothing about the address typed.
	attempt, within, first, _ := a.attemptLimiter.Reserve(ip)
	if !within {
		// The refusal itself is charged (ratelimit.go's rule: a limiter whose own
		// refusals are free is a cheaper way to reach the thing it protects), and
		// the log line is written once per window.
		if first {
			a.log.Warn("panel sign-in rate limited", "scope", "address", "ip", ip,
				"limit", adminAttemptLimit, "period", adminAttemptPeriod.String())
		}
		a.renderProblem(w, r, http.StatusTooManyRequests, problemAdminTooMany)
		return
	}
	// A no-op once failLogin kept it.
	defer attempt.Refund()

	// 🔴 THE WORK BUDGET, CHARGED WHATEVER THE OUTCOME. The attempt budget above is
	// charged only by FAILURES (failLogin), which left a successful sign-in bounded
	// solely by the flood ceiling — 3000 per window, each costing MaxCandidates bcrypt
	// comparisons since the padding landed. A security audit measured 18 consecutive
	// successful sign-ins with zero refusals. See adminLoginWorkLimit for the
	// arithmetic and for why this is keyed on the address rather than the account.
	//
	// IT IS CHECKED HERE, BEFORE Authenticate, because the password loop is the
	// expensive thing it exists to bound — the same position the attempt budget takes.
	//
	// ONE LOCKED STEP (TryCharge, backlog T90): with Allowed then Charge, N simultaneous sign-ins all
	// read "room left" before any of them charged.
	if within, n := a.workLimiter.TryCharge(ip); !within {
		if a.workLimiter.FirstOverLimit(n) {
			a.log.Warn("panel sign-in rate limited", "scope", "work", "ip", ip,
				"limit", adminLoginWorkLimit, "period", adminLoginWorkPeriod.String())
		}
		a.renderProblem(w, r, http.StatusTooManyRequests, problemAdminTooMany)
		return
	}

	// The email is normalised only by trimming surrounding whitespace. CASE IS NOT
	// touched here: admin_users.email is citext and migration 00011's resolver
	// compares with OPERATOR(public.=), so the DATABASE is the single authority on
	// what "the same address" means. Lower-casing in Go would be a SECOND
	// canonicalisation, which is the M5-01/02/03 failure class ("a check and its
	// consumer must see the same representation; the fix is to delete the second
	// representation, not to teach it twice").
	email := strings.TrimSpace(r.PostFormValue("email"))
	password := r.PostFormValue("password")

	// THE IDENTITY PATH (ADR 0031 §5.6, M14-09) while its row of §8's table is open; today's
	// sign-in, byte for byte, while it is closed. Everything above -- the three budgets, Origin,
	// the synchronizer token -- is the same for both.
	if a.identityPath() {
		a.loginAsPerson(w, r, ip, st, attempt, email, password)
		return
	}

	auth, err := a.admins.Authenticate(r.Context(), email, password)
	if errors.Is(err, adminauth.ErrBusy) {
		a.workBusy(w, r)
		return
	}
	if err != nil && !errors.Is(err, adminauth.ErrBadCredentials) {
		// A database or internal failure is NOT bad credentials: saying so would
		// tell every operator at once that their password stopped working, and would
		// hide an outage behind a UX message.
		a.log.Error("panel sign-in failed", "err", err)
		a.renderProblem(w, r, http.StatusInternalServerError, problemAdminServer)
		return
	}
	a.concludeLogin(w, r, ip, st, attempt, auth, err)
}

// concludeLogin is the sign-in's tail once the passwords were compared: the failure, the one
// verified business, or the picker. auth is Authenticate's -- or, on the identity path, the legacy
// arm's (adminauth.PersonSignIn.Legacy) -- and err is nil or adminauth.ErrBadCredentials.
func (a *AdminAuth) concludeLogin(w http.ResponseWriter, r *http.Request, ip string, st adminLoginState, attempt *httpx.Reservation, auth adminauth.Authentication, err error) {
	if auth.Truncated() {
		// The one signal that keeps the lockout named at adminauth.MaxCandidates
		// from being invisible. No email in the line (section 4.7 spirit: an address
		// is personal data and this line is written on an unauthenticated path).
		//
		// 🔴 IT NOW SAYS WHETHER THE ATTEMPT SUCCEEDED, and the difference is the whole
		// value of the line. Truncation with a FAILURE is an operator with too many
		// businesses, or noise. Truncation with a SUCCESS is the signature of the
		// probe documented at recordCandidateProbe below, and the two used to be
		// indistinguishable in the log.
		a.log.Warn("panel sign-in: candidate list was truncated by the per-request cap",
			"ip", ip, "resolved", auth.Resolved, "compared", len(auth.Attempts),
			"authenticated", err == nil)
	}
	if err != nil {
		a.failLogin(w, r, ip, st, attempt, auth)
		return
	}

	verified := auth.Verified()
	if auth.Truncated() {
		a.recordCandidateProbe(r, ip, auth, verified)
	}
	if len(verified) == 1 {
		// The ordinary path, and the reason the signed blob is off it entirely.
		a.completeLogin(w, r, ip, verified[0])
		return
	}

	// 🔴 THE PICKER IS BUILT FROM Offered(), NOT Verified() — adminauth.PickerCap.
	// Offering one fewer business than the window compares is what makes the picker's
	// ROW COUNT independent of whether the address already had an account, which is a
	// channel migration 00017 opened and four other closures failed to shut. It is
	// still a SUBSET of the verified set, so PHASE B OBLIGATION 5 (never wider than
	// what verified) holds by construction — narrowing can only refuse access.
	offered := auth.Offered()
	if len(offered) == 1 {
		// Capping can reduce a two-entry picker to one only if PickerCap were 1, which
		// it is not; the branch exists so a future cap cannot silently produce a
		// one-row picker that the ordinary path would have handled better.
		a.completeLogin(w, r, ip, offered[0])
		return
	}

	blob, err := a.choices.mint(offered, st.bind)
	if err != nil {
		a.log.Error("panel sign-in: minting the business choice failed", "err", err)
		a.renderProblem(w, r, http.StatusInternalServerError, problemAdminServer)
		return
	}
	a.short.set(w, adminChoiceCookieName, blob, adminChoiceCookieMaxAge)
	a.redirect(w, "/admin/login/choose")
}

// ChoosePage serves GET /admin/login/choose: the "which business?" screen.
//
// THE BUSINESS NAMES ARE READ HERE AND NOT EARLIER, which is migration 00011's
// requirement and not an implementation detail: resolve_admin_by_email
// deliberately does not touch `tenants`, because a business name reachable before
// authentication is itself an enumeration signal. GetAdminForTenantChoice runs
// inside each tenant's own context and only after a password has verified.
func (a *AdminAuth) ChoosePage(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	if a.flooded(w, r, ip, "admin_choose_page") {
		return
	}
	st, verified, ok := a.readChoice(w, r)
	if !ok {
		return
	}
	choices, err := a.admins.TenantChoices(r.Context(), verified)
	if err != nil {
		a.log.Error("panel sign-in: reading the business list failed", "err", err)
		a.renderProblem(w, r, http.StatusInternalServerError, problemAdminServer)
		return
	}
	if len(choices) == 0 {
		// Every verified identity was disabled between the password check and this
		// read. There is nothing to offer and nothing to explain to the visitor.
		//
		// 🔴 BUT IT MUST NOT BE SILENT, AND FOR ONE ROUND IT WAS. This branch used to
		// end with "the audit trail already carries the successful comparison", and a
		// closing audit measured that to be FALSE: the multi-candidate branch of
		// Login mints the blob and answers 303 without a.record or a.log,
		// internal/adminauth writes no audit rows at all, and every a.record call
		// site is on a different path. So a password that VERIFIED against two or
		// more real accounts left no trace anywhere if those accounts were disabled
		// between the two steps.
		//
		// That is the M5-11 class exactly — a sentence declaring a trail the system
		// does not produce, which tells the next reader not to look. The row is
		// written instead of the sentence being softened, because section 4.6 wants
		// a refused attempt visible and this one is genuinely interesting: somebody
		// held a correct password for accounts that have just been switched off.
		//
		// It is attributable: verified[0] is an identity whose digest verified, so
		// the tenant is one this request authenticated against — never a tenant the
		// caller merely named.
		if len(verified) > 0 {
			a.record(r.Context(), audit.Event{
				TenantID: verified[0].TenantID,
				ActorID:  &verified[0].AdminUserID,
				Action:   ActionAdminLoginFailed,
				Target:   verified[0].AdminUserID.String(),
				Detail: a.loginDetail(adminLoginDetail{
					Outcome:          "rejected",
					Reason:           reasonDisabledByChoice,
					VerifiedBusiness: len(verified),
				}),
			})
		}
		a.log.Warn("panel sign-in: every verified business was disabled before the choice",
			"ip", clientIP(r), "verified", len(verified))
		a.resetLogin(w)
		a.renderProblem(w, r, http.StatusOK, problemAdminRestart)
		return
	}
	// The paragraph names the panel's switch only where it exists (ADR 0031 §8).
	v := pages.AdminChooseView{CSRFToken: st.csrf, PanelSwitch: a.identityGate.Open(adminauth.SurfaceSwitch)}
	for _, c := range choices {
		v.Businesses = append(v.Businesses, pages.AdminBusiness{
			TenantID:   c.TenantID.String(),
			TenantName: c.TenantName,
			Role:       c.Role,
		})
	}
	a.render(w, r, http.StatusOK, pages.AdminChoose(v))
}

// Choose serves POST /admin/login/choose — the second half of PHASE B OBLIGATION
// 5.
//
// The posted tenant is checked against the AUTHENTICATED set (selectVerified), so
// a client that posts a tenant it did not authenticate for is refused. That check
// is the whole reason this endpoint exists as a separate step rather than trusting
// the picker's markup.
func (a *AdminAuth) Choose(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	if a.flooded(w, r, ip, "admin_choose") {
		return
	}
	if !a.sameOrigin(r) {
		a.log.Warn("panel business choice refused: not same-origin", "ip", ip)
		a.renderProblem(w, r, http.StatusBadRequest, problemAdminRestart)
		return
	}
	if err := r.ParseForm(); err != nil {
		a.renderProblem(w, r, http.StatusBadRequest, problemAdminServer)
		return
	}
	st, verified, ok := a.readChoice(w, r)
	if !ok {
		return
	}
	if !st.csrfMatches(r.PostFormValue("csrf")) {
		a.log.Warn("panel business choice refused: csrf mismatch", "ip", ip)
		a.renderProblem(w, r, http.StatusBadRequest, problemAdminRestart)
		return
	}

	tenantID, err := uuid.Parse(r.PostFormValue("tenant_id"))
	if err != nil {
		a.renderProblem(w, r, http.StatusBadRequest, problemAdminRestart)
		return
	}
	chosen, ok := selectVerified(verified, tenantID)
	if !ok {
		// 🔴 THE CROSS-TENANT AUTHENTICATION BYPASS, REFUSED. Somebody posted a
		// tenant that is not in the set their password verified against. It is
		// loud: an error-level log AND an audit row.
		//
		// THE ROW IS WRITTEN INTO A TENANT WE DID AUTHENTICATE FOR, never into the
		// posted one. Writing into the posted tenant would BE the cross-tenant
		// write this endpoint exists to refuse — it would hand an unauthenticated
		// caller a way to append rows to any tenant's undeletable audit_log.
		a.log.Error("panel business choice refused: tenant not in the verified set",
			"ip", ip, "attempted_tenant_id", tenantID)
		if len(verified) > 0 {
			a.record(r.Context(), audit.Event{
				TenantID: verified[0].TenantID,
				ActorID:  &verified[0].AdminUserID,
				Action:   ActionAdminLoginRefused,
				Target:   verified[0].AdminUserID.String(),
				Detail: a.loginDetail(adminLoginDetail{
					Outcome:          "refused",
					Reason:           reasonChoiceRefused,
					AttemptedTenant:  tenantID.String(),
					VerifiedBusiness: len(verified),
				}),
			})
		}
		a.resetLogin(w)
		a.renderProblem(w, r, http.StatusBadRequest, problemAdminRestart)
		return
	}
	a.completeLogin(w, r, ip, chosen)
}

// completeLogin issues the session, writes the cookie and sends the operator to the
// panel; the success row is the database's (identity_open_row_session, ADR 0036).
//
// THE SHORT-LIVED COOKIES ARE CLEARED HERE, on the path that completes the login.
// A choice blob is a bearer credential for the accounts inside it
// (logincontext.go), and leaving one in a browser is a habit worth not forming.
//
// ⚠️ CLEARING IS NOT INVALIDATING, and the earlier wording ("the one path that
// SPENDS them") implied it was. The blob carries no server-side use count: a caller
// that kept a copy can present it again until the five-minute TTL expires, and
// TestAdminChoose_BlobIsNotSingleUse measures exactly that (session count 1 -> 2).
// What does not change is the SET — every replay is still confined to businesses
// whose password verified in the same attempt, which is the obligation.
func (a *AdminAuth) completeLogin(w http.ResponseWriter, r *http.Request, ip string, v adminauth.Verified) {
	issued, err := a.admins.Issue(r.Context(), v)
	if err != nil && adminauth.SignInLapsed(err) {
		// The credential this sign-in verified no longer held when its session was written:
		// the password changed, the row was disabled or refused, or the write lost a deadlock
		// to that change (M14-07's proof, §5.2's predicate). Nothing was signed in, and it is
		// not an outage: the person signs in again (M14-09).
		a.signInAgain(w, r, v.AdminUserID, err)
		return
	}
	if err != nil {
		// The password was right and the account is active, but no session exists.
		// This must be visible: it is not "wrong credentials" and telling the
		// operator so would send them looking for a password problem they do not
		// have.
		a.log.Error("panel sign-in: issuing the session failed",
			"admin_user_id", v.AdminUserID, "err", err)
		a.renderProblem(w, r, http.StatusInternalServerError, problemAdminServer)
		return
	}
	if err := a.cookies.Set(w, issued.Token); err != nil {
		// Unreachable in practice (Set fails only on an empty token, and Issue has
		// already refused to return one), and recorded anyway: it leaves the same
		// state as the branch above — a live session row nobody can use — so it must
		// leave the same trail (section 4.6). An unreachable branch still teaches
		// the next reader what the rule is.
		a.log.Error("panel sign-in: writing the session cookie failed",
			"admin_user_id", v.AdminUserID, "err", err)
		a.record(r.Context(), audit.Event{
			TenantID: v.TenantID,
			ActorID:  &v.AdminUserID,
			Action:   ActionAdminLoginFailed,
			Target:   v.AdminUserID.String(),
			Detail: adminLoginDetail{
				Outcome: "session_cookie_failed",
				Reason:  "the session was created but its cookie could not be written",
			},
		})
		a.renderProblem(w, r, http.StatusInternalServerError, problemAdminServer)
		return
	}
	a.resetLogin(w)
	// 🔴 NO admin.login.succeeded ROW HERE (T187, ADR 0036): identity_open_row_session wrote it inside
	// Issue's transaction, in the session's business, byte for byte adminLoginSucceededEvent -- as
	// identity_open_session does for completePersonLogin. A second one would double the trail
	// (TestPanelE2E_SignInAndOut counts exactly one in the database).
	// path names the arm for M14-19's counters (deploy/README.md, "M14-19 -- bayrak"): every sign-in
	// that ends here is the per-business (legacy) arm, the flag off or on; the identity path's line is
	// completePersonLogin's, path=identity. The contract is talked about when this one nears zero
	// (ADR 0031 §5.15).
	a.log.Info("panel sign-in", "admin_user_id", v.AdminUserID, "ip", ip, "path", "legacy")
	// A pending app consent (issue #37, ADR 0047 §4.2) lands on its ONE fixed continue path.
	a.landAfterSignIn(w, r, "/admin")
}

// failLogin is the SINGLE exit for every credential failure.
//
// 🔴 PHASE B OBLIGATION 1 LIVES IN THIS FUNCTION. "Unknown email", "wrong
// password" and "disabled admin" reach it through one call site with one argument
// they cannot influence, and it renders ONE view with ONE status. The three are
// distinguishable in adminauth.Authentication.Attempts — which is written to
// audit_log, where the distinction belongs — and nowhere in the response.
//
// The BODY is identical byte for byte apart from the synchronizer token, which is
// per-cookie rather than per-outcome; TestAdminLogin_ThreeFailuresAreByteIdentical
// pins both readings (same cookie -> literally identical bytes; different cookies
// -> identical after normalising the one named field).
//
// attempt is the unit Login reserved for this request (backlog T90); a failure keeps it.
func (a *AdminAuth) failLogin(w http.ResponseWriter, r *http.Request, ip string, st adminLoginState, attempt *httpx.Reservation, auth adminauth.Authentication) {
	keepOrCharge(a.attemptLimiter, attempt, ip)

	// ⚠️ THE AUDIT TRAIL IS ATTRIBUTABLE ONLY WHEN THE EMAIL RESOLVED, AND THAT GAP
	// IS REAL. The MECHANISM is directly below: with no candidates the loop does not
	// execute, so nothing is written. The SCHEMA is why the gap is not closed rather
	// than why it exists — audit_log.tenant_id is NOT NULL with an FK to tenants
	// (migration 00005), so there is no tenant to attribute an unknown address to,
	// and db/queries/audit.sql explains at length why no "system tenant" is invented
	// to paper over it. Those attempts exist in the process log and in the address
	// budget, and nowhere else.
	//
	// (An earlier wording made the NOT NULL constraint the cause of the zero. An
	// audit separated the two: both facts are true, the causality was shifted.)
	//
	// So the M6-01 card's criterion "failed sign-ins are rate limited and written to
	// audit_log" is met for attempts against a KNOWN address and is NOT met for
	// attempts against an unknown one. That is stated here rather than left for a
	// reader to discover from an empty table.
	for _, at := range auth.Attempts {
		key := at.AdminUserID.String()
		// ONE LOCKED STEP (TryCharge, backlog T90): with Allowed then Charge, simultaneous failures
		// against one account all read "room left", wrote more than adminAccountLimit rows, and the
		// charge that crossed the line could belong to an allowed caller -- then no rate_limited row
		// was written at all.
		within, n := a.accountLimiter.TryCharge(key)
		if !within {
			if a.accountLimiter.FirstOverLimit(n) {
				// ONE row saying the trail is being throttled, then silence. The
				// M5-02 lesson: an append-only table nobody can delete from must
				// never be reachable without a budget.
				a.record(r.Context(), audit.Event{
					TenantID: at.TenantID,
					ActorID:  &at.AdminUserID,
					Action:   ActionAdminLoginLimited,
					Target:   key,
					Detail: adminLoginDetail{
						Outcome: "rate_limited",
						Reason:  "too many failed sign-ins against this account",
						// The ordinal of the FIRST suppressed attempt. It is the
						// only count the database can be given at this moment —
						// see the limit at adminAccountLimit.
						SuppressedFrom: n,
					},
				})
				a.log.Warn("panel sign-in rate limited", "scope", "account",
					"admin_user_id", at.AdminUserID, "ip", ip)
			}
			continue
		}
		reason := "wrong password"
		if at.PasswordMatched && !at.Active {
			// A genuinely different security event: the CORRECT password on a
			// disabled account. The visitor is told nothing extra; the owner's trail
			// says exactly what happened.
			reason = "correct password on a disabled account"
		}
		a.record(r.Context(), audit.Event{
			TenantID: at.TenantID,
			ActorID:  &at.AdminUserID,
			Action:   ActionAdminLoginFailed,
			Target:   key,
			Detail: adminLoginDetail{
				Outcome:          "rejected",
				Reason:           reason,
				VerifiedBusiness: 0,
			},
		})
	}
	if len(auth.Attempts) == 0 {
		// Unattributable. Logged WITHOUT the address that was tried (section 4.7
		// spirit: an email is personal data and this path is unauthenticated, so a
		// flood of guesses would otherwise write a list of guessed addresses into
		// the process log).
		//
		// On the identity path "no such admin" would be false for a person whose rows are all
		// linked: their failure is the identity's own event row (admin_identity_events), and no
		// UNLINKED row was compared here.
		reason := "no such admin"
		if a.identityPath() {
			reason = "no unlinked admin row compared"
		}
		a.log.Info("panel sign-in refused", "reason", reason, "ip", ip)
	}
	a.renderLoginFailure(w, r, st)
}

// recordCandidateProbe leaves a trail for a SUCCESSFUL login whose candidate list
// was truncated.
//
// 🔴 WHAT IT IS FOR. ⚠️ THIS PARAGRAPH USED TO OPEN "THE ONE CHANNEL M7-02 OPENED AND
// COULD NOT CLOSE", AND THAT IS NOW FALSE IN TWO DIRECTIONS: the picker count WAS
// closed (adminauth.PickerCap — "THE FIFTH CLOSURE", and migration 00017's "✅ AND THE
// PICKER COUNT IS CLOSED TOO"), and it is not "the one" channel either — the sign-up
// wizard's reachability check is a second, priced and counted in
// internal/domain/signup. What survives, and what this function is actually for, is
// the OBSERVATION: a truncated candidate list is the SIGNATURE of an address that has
// been stuffed, whether or not any channel is reading it.
//
// (The word is "signature" and not the other one on purpose. redline-check.sh's R1
// rule matches that word literally and line-locally, and ADR 0012's exemption is
// scoped to the marketing files — so a metaphor here would redden CI. activate.go and
// password.go set the precedent: REWORD rather than widen the net, because "CI reddens
// on an innocent line" is how a red-line scanner gets relaxed under pressure and the
// real branch goes with it.) Migration
// 00017 made the resolver incumbent-first so an existing customer can no longer be
// pushed out of the compared window. That fixed the LOCKOUT and, in doing so, made a
// different signal DETERMINISTIC: an attacker who plants exactly
// adminauth.MaxCandidates rows for an address and signs in with their own password
// sees the picker offer 8 businesses if the address was unknown and 7 if somebody
// was already there — because the incumbent now reliably occupies the first slot and
// reliably fails to verify. Measured on this stack, 3 of 3 runs: 8 / 7.
//
// That answers the question migration 00011's OBLIGATION 1 spends a dummy bcrypt
// refusing to answer. Four closures were built and measured, and every one is worse
// (the numbers are in ADR 0013 and in migration 00017); the honest position is
// therefore to COUNT the channel rather than claim it closed — and a counted channel
// should at least be VISIBLE.
//
// 🔴 THE SIGNATURE IS NOT WHAT THIS COMMENT FIRST CLAIMED, AND THE CORRECTION MATTERS
// BECAUSE IT IS WRONG IN EXACTLY THE CASE THE MECHANISM EXISTS FOR. It said the shape
// "has almost no legitimate occurrence — a real operator would need nine businesses".
// Measured: with eight rows planted against a victim's address, THE VICTIM'S OWN
// CORRECT SIGN-IN produces truncated=true with one verified identity — their own. So
// the row is written on every one of the victim's logins, into the VICTIM's tenant.
//
// WHAT THAT MEANS, STATED PLAINLY RATHER THAN LEFT AS AN INFERENCE:
//
//   - THE SIGNATURE IS "THIS ADDRESS IS OVER-SUBSCRIBED", NOT "SOMEBODY IS PROBING".
//     Both the attacker's probe and the victim's ordinary sign-in produce it, and
//     nothing here can tell them apart. What it is good for is noticing that an
//     address has been stuffed AT ALL, which is the condition every channel M7-02
//     counted depends on.
//   - AN ATTACKER CAN THEREFORE CAUSE PERMANENT ROWS IN A THIRD PARTY'S audit_log,
//     INDIRECTLY, by stuffing that party's address and letting them log in. It is the
//     weak form of the shape the next paragraph forbids: the caller cannot DIRECT a
//     row anywhere (the tenant comes from a verified digest, never from a request),
//     and the account budget bounds it at adminAccountLimit per window, but "a
//     stranger's action puts rows in your trail" is true and is not claimed away.
//   - THE FORENSIC CHAIN RUNS THE OTHER WAY IN THAT CASE. "It ties the probe to a
//     tenant id" is true when the ATTACKER is the one authenticating; when the victim
//     is, the row names the victim. An investigator reads it as "this address was
//     over-subscribed at this time", never as "this tenant did something".
//
// WHERE THE ROW GOES: into a tenant whose digest ACTUALLY VERIFIED. Never into a
// tenant the caller merely named, which would hand an unauthenticated caller a way to
// append rows to any tenant's undeletable audit_log; ChoosePage's refusal branch draws
// the same line.
//
// IT IS BOUNDED BY THE ACCOUNT BUDGET, and it had to be. A successful login charges
// no attempt budget, so an unbounded row here would be a write primitive into an
// append-only table repeatable at will — the M5-02 shape, in the one table not even
// tappa_owner can delete from. adminAccountLimit already bounds exactly this kind of
// write; using it here widens what that budget meters (failures, and now this) and
// not what it protects (audit_log alone, never a request).
//
// ⚠️ WHAT IT IS NOT: a defence. It does not slow the probe down, does not refuse it
// and does not narrow it. It makes it observable.
func (a *AdminAuth) recordCandidateProbe(r *http.Request, ip string, auth adminauth.Authentication, verified []adminauth.Verified) {
	if len(verified) == 0 {
		return
	}
	// 🔴 A SEPARATE KEY, NOT THE ACCOUNT'S OWN — AND THE INTERACTION IS NAMED BECAUSE
	// IT WAS NOT. This used to charge adminAccountLimit under the bare admin_user_id,
	// which is the SAME counter failLogin spends to write that account's real
	// `admin.login.failed` rows. A security audit followed it through: an attacker
	// stuffs a victim's address (about three hours, see internal/domain/signup), after
	// which EVERY correct sign-in by the victim is truncated and burns one unit — and
	// once ten are gone in a window, failed sign-in attempts AGAINST THE VICTIM stop
	// being written to audit_log at all. A third party could suppress somebody else's
	// trail from outside, which is the M5-02 shape pointed at the one table nobody can
	// delete from.
	//
	// THE PREFIX MAKES IT A DIFFERENT BUCKET WITH THE SAME CEILING AND THE SAME
	// SEMANTICS: still per-account, still bounding audit_log alone, still never
	// refusing a request. What it no longer does is spend a budget that something else
	// depends on. No new mechanism — the same limiter, a namespaced key.
	key := "probe:" + verified[0].AdminUserID.String()
	// One locked step (TryCharge, backlog T90). A refusal is now charged too, which moves no decision
	// inside the window (httpx.Limiter.TryCharge).
	if within, _ := a.accountLimiter.TryCharge(key); !within {
		return
	}
	a.record(r.Context(), audit.Event{
		TenantID: verified[0].TenantID,
		ActorID:  &verified[0].AdminUserID,
		Action:   ActionAdminLoginTruncated,
		Target:   verified[0].AdminUserID.String(),
		Detail: a.loginDetail(adminLoginDetail{
			Outcome:          "ok",
			Reason:           reasonTruncated,
			VerifiedBusiness: len(verified),
			Resolved:         auth.Resolved,
			Compared:         len(auth.Attempts),
		}),
	})
	a.log.Warn("panel sign-in: an address resolved past the per-request cap AND authenticated",
		"ip", ip, "resolved", auth.Resolved, "compared", len(auth.Attempts),
		"verified", len(verified), "admin_user_id", verified[0].AdminUserID)
}

// renderLoginFailure writes THE one failure response. It is a separate function
// with no parameters carrying an outcome, so there is no argument through which a
// caller could vary what a failure looks like.
func (a *AdminAuth) renderLoginFailure(w http.ResponseWriter, r *http.Request, st adminLoginState) {
	a.renderLoginScreen(w, r, http.StatusUnauthorized, pages.AdminLoginView{
		CSRFToken: st.csrf,
		Failed:    true,
		// The refused render is the SAME page, chrome included — see LoginPage for
		// why these two values are constants rather than literals.
		SignupHref: signupPath,
		FreeMonths: foundingFreeMonths,
		// THE RECOVERY LINK IS ON THE FAILURE PAGE TOO, which is where somebody
		// actually needs it: adminratelimit.go's own sentence is "three is the usual
		// human maximum before they use the reset link (which M7-04 will provide;
		// today they ask another owner)". Leaving it off this render would hide it at
		// the one moment it is wanted.
		ResetHref: adminResetPath,
	})
}

// Logout serves POST /admin/logout.
//
// IT IS BEHIND THE GATE, so the session to revoke is the one the request proved it
// holds — there is no id to post and therefore nothing to forge.
//
// IT IS A POST AND IT CHECKS ORIGIN. A GET would let any page sign an operator out
// with an <img> tag; that is an annoyance rather than a breach, but it is free to
// refuse. There is no synchronizer token here because the login cookie that
// carries one is cleared at sign-in; the Origin check is the whole defence and is
// stated as such rather than implied.
func (a *AdminAuth) Logout(w http.ResponseWriter, r *http.Request) {
	id := httpx.AdminOf(r)
	if !a.sameOrigin(r) {
		a.log.Warn("panel sign-out refused: not same-origin", "ip", clientIP(r))
		a.redirect(w, "/admin")
		return
	}
	if err := a.admins.Revoke(r.Context(), id.Admin.TenantID, id.Admin.SessionID); err != nil {
		// Clearing the cookie without revoking would leave a live session behind a
		// browser that thinks it signed out — the worst of both. Say so and keep the
		// operator on a page that still works.
		a.log.Error("panel sign-out: revoking the session failed",
			"admin_user_id", id.Admin.AdminUserID, "err", err)
		a.renderProblem(w, r, http.StatusInternalServerError, problemAdminServer)
		return
	}
	a.cookies.Clear(w)
	a.record(r.Context(), adminLoggedOutEvent(id.Admin.TenantID, id.Admin.AdminUserID, id.Admin.SessionID))
	a.redirect(w, adminLoginPath)
}

// adminLoginSucceededEvent and adminLoggedOutEvent are the ORDINARY sign-in and sign-out rows: the
// two events every tenant's log already carries for its own administrators.
//
// Since T187 (ADR 0036, 00086) Go writes the sign-in row nowhere: identity_open_row_session writes it for
// the single-row sign-in, and adminLoginSucceededEvent is the reference shape the database's rows are
// measured against (identityaudit_db_test.go).
//
// 🔴 THE DATABASE WRITES THE SAME TWO ROWS (ADR 0031 §5.4, migration 00071): identity_open_session
// writes the sign-in row, identity_switch_session a sign-out in the business left and a sign-in in
// the business entered, identity_revoke_sessions a sign-out per session. They must be byte-identical
// to these -- action, actor, target, detail -- so a business's owner cannot tell from its own log that
// a person arrived from, or left for, another business (bulgu 17). identityaudit_db_test.go writes
// these events and the definers' rows side by side and compares them; a field added here, or there,
// is red.
func adminLoginSucceededEvent(tenant, admin, session uuid.UUID) audit.Event {
	return audit.Event{
		TenantID: tenant,
		ActorID:  ptr(admin),
		Action:   ActionAdminLoginSucceeded,
		Target:   admin.String(),
		Detail:   adminLoginDetail{Outcome: "ok", SessionID: session.String()},
	}
}

func adminLoggedOutEvent(tenant, admin, session uuid.UUID) audit.Event {
	return audit.Event{
		TenantID: tenant,
		ActorID:  ptr(admin),
		Action:   ActionAdminLoggedOut,
		Target:   admin.String(),
		Detail:   adminLoginDetail{Outcome: "ok", SessionID: session.String()},
	}
}

// adminLoginDetail is the audit payload for this flow.
//
// IT IS A PURPOSE-BUILT STRUCT, NOT A MAP (internal/audit's package doc explains
// why): there is no field here through which an email, a password or a digest
// could travel, so no later edit adds one by accident and the section 4.7 promise
// is a property of the type rather than of the author's memory. Everything in it
// is an opaque id or a fixed string written in this file.
//
// 🔴 ON THE IDENTITY PATH FOUR OF ITS FIELDS ARE NEVER WRITTEN (ADR 0031 §5.6, R21): AttemptedTenant,
// VerifiedBusiness, Resolved and Compared tell a business's owner about the person's OTHER businesses.
// Every row of this flow that can carry one passes through AdminAuth.loginDetail
// (adminloginidentity.go), which drops them while that path is open.
type adminLoginDetail struct {
	Outcome string `json:"outcome"`
	Reason  string `json:"reason,omitempty"`
	// SessionID is the panel session this event concerns. It is a row id, never a
	// token or a hash — neither of those has a field here.
	SessionID string `json:"session_id,omitempty"`
	// AttemptedTenant is the tenant a caller asked for and was refused. Present
	// only on ActionAdminLoginRefused, where it is the whole point of the row.
	AttemptedTenant string `json:"attempted_tenant,omitempty"`
	// SuppressedFrom is the attempt ordinal at which this account's audit budget
	// tripped, i.e. the first failure that was NOT written. It is present only on
	// ActionAdminLoginLimited and it is a START, not a total — see the limit
	// documented at adminAccountLimit.
	SuppressedFrom int `json:"suppressed_from,omitempty"`
	// VerifiedBusiness is how many businesses the password verified against.
	VerifiedBusiness int `json:"verified_businesses,omitempty"`
	// Resolved and Compared are how many candidate identities the address resolved
	// to and how many this request was willing to test. They are present only on
	// ActionAdminLoginTruncated, where the DIFFERENCE between them is the event.
	// Neither is a secret: both are counts, and the address they count is not here.
	Resolved int `json:"resolved,omitempty"`
	Compared int `json:"compared,omitempty"`
}

// beginPost runs the checks every state-changing panel auth POST shares: Origin,
// the login cookie, the form, and the synchronizer token.
//
// It returns ok=false having ALREADY answered the request.
func (a *AdminAuth) beginPost(w http.ResponseWriter, r *http.Request, ip, where string) (adminLoginState, bool) {
	if !a.sameOrigin(r) {
		a.log.Warn("panel auth refused: not same-origin", "at", where, "ip", ip)
		a.renderProblem(w, r, http.StatusBadRequest, problemAdminRestart)
		return adminLoginState{}, false
	}
	st, ok := a.short.readLogin(r)
	if !ok {
		// No cookie: either the form was never loaded in this browser, or cookies
		// are blocked. The screen says which to fix. This is NOT the credential
		// failure and does not have to look like one — it reveals nothing about any
		// account, because the branch is decided entirely by the caller's own
		// request.
		a.renderProblem(w, r, http.StatusBadRequest, problemAdminNoCookie)
		return adminLoginState{}, false
	}
	if err := r.ParseForm(); err != nil {
		a.renderProblem(w, r, http.StatusBadRequest, problemAdminServer)
		return adminLoginState{}, false
	}
	if !st.csrfMatches(r.PostFormValue("csrf")) {
		// An attack signal, not a user slip. It is NOT charged to the attempt
		// budget: that budget's meaning is "logins that made the server run bcrypt",
		// and this one is refused before any password work happens. The flood
		// ceiling has already been charged.
		a.log.Warn("panel auth refused: csrf mismatch", "at", where, "ip", ip)
		a.renderProblem(w, r, http.StatusBadRequest, problemAdminRestart)
		return adminLoginState{}, false
	}
	return st, true
}

// readChoice reads and verifies the signed candidate set for both halves of the
// picker. It returns ok=false having already answered.
func (a *AdminAuth) readChoice(w http.ResponseWriter, r *http.Request) (adminLoginState, []adminauth.Verified, bool) {
	st, ok := a.short.readLogin(r)
	if !ok {
		a.renderProblem(w, r, http.StatusBadRequest, problemAdminNoCookie)
		return adminLoginState{}, nil, false
	}
	ck, err := r.Cookie(adminChoiceCookieName)
	if err != nil || ck.Value == "" {
		a.renderProblem(w, r, http.StatusBadRequest, problemAdminRestart)
		return adminLoginState{}, nil, false
	}
	verified, err := a.choices.parse(ck.Value, st.bind)
	if err != nil {
		// A stale blob and a tampered one get the SAME screen; the difference is
		// only in what we log. A signature failure is worth an error line because it
		// means somebody presented a value this deployment did not mint (or minted
		// for a different browser); an expiry is ordinary.
		if errors.Is(err, errChoiceSignature) || errors.Is(err, errChoiceMalformed) {
			a.log.Error("panel business choice rejected", "ip", clientIP(r), "err", err)
		}
		a.resetLogin(w)
		a.renderProblem(w, r, http.StatusBadRequest, problemAdminRestart)
		return adminLoginState{}, nil, false
	}
	return st, verified, true
}

// resetLogin expires both short-lived cookies. Called when they are spent and when
// they are refused, so a dead credential never lingers in a browser.
func (a *AdminAuth) resetLogin(w http.ResponseWriter) {
	a.short.clear(w, adminChoiceCookieName)
	a.short.clear(w, adminLoginCookieName)
}

// flooded is the entry gate on every panel auth handler. It reports true (and has
// already answered) when this address is over the ceiling.
//
// IT WRITES NO AUDIT ROW, a stated limit rather than an oversight: the check runs
// before any credential is resolved, so no tenant is known, and resolving one
// first would defeat the only purpose of a pre-database shield. The trail for a
// flooded caller is the process log, written once per window so the shield cannot
// be turned into an unbounded disk writer.
func (a *AdminAuth) flooded(w http.ResponseWriter, r *http.Request, ip, where string) bool {
	n := a.floodLimiter.Charge(ip)
	if n <= adminFloodLimit {
		return false
	}
	if a.floodLimiter.FirstOverLimit(n) {
		a.log.Warn("panel auth flood ceiling reached", "ip", ip, "at", where,
			"limit", adminFloodLimit, "period", adminFloodPeriod.String())
	}
	a.renderProblem(w, r, http.StatusTooManyRequests, problemAdminTooMany)
	return true
}

// sameOrigin checks the Origin header against this deployment's own, STRICTLY: an
// absent Origin falls back to the fetch metadata and is refused if that is missing
// too.
//
// STRICT ON EVERY PANEL POST, unlike the activation flow's Submit, which allows an
// absent header and leans on its synchronizer token. Two reasons the trade is
// different here: the audience is a desktop browser signing into an administrative
// panel rather than an arbitrary phone at a plaque, and every browser that can run
// the panel sends Origin on a cross-origin POST. What refusing buys is the ONE
// attack the synchronizer token cannot stop — an attacker who completes step 1 in
// their own browser holds a matching (cookie, token) pair and can plant both, so
// the token matches and only the Origin does not.
//
// IT IS A SEPARATE FUNCTION FROM Activation.sameOrigin, DELIBERATELY. The two are
// near-identical and merging them would be the tidier diff, but the activation
// version carries a `strict` flag whose two settings were argued over four audit
// rounds, and re-shaping it as a side effect of adding a panel is how a settled
// flow acquires an unreviewed change. The duplication is named so it is a decision
// rather than an accident.
//
// SAME-SITE AND CROSS-SITE ARE REFUSED ON EVERY BRANCH, even beside a matching
// Origin (GATE-1, K-37, ADR 0028 §11). "same-site" names a DIFFERENT origin of the
// same site — a sibling subdomain with an XSS, or one taken over — which is exactly
// what this check exists to refuse, and the Origin-less branch used to accept it.
// Our own pages post same-origin; a no-referrer page posts `Origin: null` +
// same-origin and still passes. Every other combination answers as before
// (TestSameOrigin_EveryOtherHeaderCombinationIsUnchanged pins the grid).
//
// A malformed configured BaseURL cannot reach this comparison through config.Load (backlog T5), and
// from a Config that skipped Load it matches no Origin (originOf).
func (a *AdminAuth) sameOrigin(r *http.Request) bool {
	switch strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site"))) {
	case "same-site", "cross-site":
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" || origin == "null" {
		switch strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site"))) {
		case "same-origin":
			return true
		default:
			return false
		}
	}
	return strings.EqualFold(strings.TrimRight(origin, "/"), strings.TrimRight(a.baseURL, "/"))
}

// record writes an audit event and never lets its failure change the outcome of
// the request — but never swallows it either (section 7): a trail that cannot be
// written is an ERROR, because it means section 4.6 is not being kept.
func (a *AdminAuth) record(ctx context.Context, e audit.Event) {
	ctx, cancel := audit.Detached(ctx)
	defer cancel()
	if _, err := a.audit.Record(ctx, e); err != nil {
		a.log.Error(audit.EventWriteFailed, "action", e.Action, "err", err)
	}
}

// recordFirst writes an audit event whose existence is the CONDITION for what follows,
// and returns the failure so the caller can refuse (backlog T18, user decision
// 2026-11-08: a bulk export whose trail row cannot be written is not handed over).
// record keeps its own contract for every other caller, where the trail sits beside an
// outcome that has already happened.
//
// The line carries the class and the address-free cause only (readinessFailure), never the
// error's text: T208 already reduces a connection failure to its class, but this line is on a
// path any signed-in manager can drive, so it does not depend on every wrap below being right.
// A request the client itself abandoned (class "canceled") is a WARN: nothing failed on our
// side, and a manager cancelling a download must not be able to write ERROR lines. Since T284 (a)
// the write runs under audit.Detached, so a client leaving no longer cancels it; the WARN stays for
// a cancellation that still reaches the driver. The refusal is unchanged: a failed write refuses.
//
// The msg is audit.EventWriteFailed (T282; it was "audit write failed; the act it records was
// refused", which no rule read) and "refused" says the act did not happen. M8-03 rule 9 pages on
// that msg at level ERROR only, so the cancelled request's WARN stays off the pager.
func (a *AdminAuth) recordFirst(ctx context.Context, e audit.Event) error {
	ctx, cancel := audit.Detached(ctx)
	defer cancel()
	if _, err := a.audit.Record(ctx, e); err != nil {
		class, cause := readinessFailure(err)
		level := slog.LevelError
		if class == errClassCanceled {
			level = slog.LevelWarn
		}
		a.log.Log(ctx, level, audit.EventWriteFailed, "action", e.Action, "refused", true,
			LogErrClassKey, class, LogErrCauseKey, cause)
		return err
	}
	return nil
}

// refuseUnrecordedExport answers an export whose trail row could not be written: 503, the
// panel's problem page, and no byte of the file (T18). Retry-After is a hint.
func (a *AdminAuth) refuseUnrecordedExport(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Retry-After", "60")
	a.renderProblem(w, r, http.StatusServiceUnavailable, problemExportNotRecorded)
}

// ptr is the one-line helper for audit.Event.ActorID, which is a *uuid.UUID
// because migration 00005 makes the column polymorphic and nullable.
func ptr(id uuid.UUID) *uuid.UUID { return &id }

// render writes one component with the headers every panel auth screen needs.
//
// Cache-Control: no-store on all of them, failure pages included. These responses
// carry an operator's name and a synchronizer token; a back button on a shared
// machine must not resurrect either, and no intermediary should keep a copy.
//
// THE CSP IS SET HERE, which the activation family does NOT do (tap.go sets it,
// the nine activation screens do not — a known asymmetry M5-02 left behind). These
// screens carry PASSWORD FORMS, so the new surface starts with the header rather
// than inheriting the gap. form-action 'self' is the one directive with a concrete
// threat behind it here: a browser that honours it will not let a password form be
// repointed at another host.
//
// IT IS FOR A PAGE OUTSIDE THE PANEL SHELL -- the business picker, the problem pages,
// the docket fragment -- which draws no logo. A page drawn in the panel shell goes
// through renderPanel (or renderScripted), which takes its chrome (M10 WL-8):
// TestPanelRenders_AShellPageIsRenderedWithItsChromesPolicy turns red on a shell page
// passed here by name.
func (a *AdminAuth) render(w http.ResponseWriter, r *http.Request, status int, c templ.Component) {
	a.renderWithPolicy(w, r, status, c, adminCSPFor(false))
}

// renderPanel is render for a page drawn in the panel shell (pages.PanelShell). Its
// policy names img-src exactly when chrome draws the business's logo --
// PanelChrome.DrawsLogo, the predicate the template draws the <img> by (M10 WL-8;
// ADR 0023 §4, ADR 0024 §5). chrome is the one the page's view carries, so the policy
// and the markup are decided by the same value.
func (a *AdminAuth) renderPanel(w http.ResponseWriter, r *http.Request, status int, chrome pages.PanelChrome, c templ.Component) {
	a.renderWithPolicy(w, r, status, c, adminCSPFor(chrome.DrawsLogo()))
}

// renderScripted is renderPanel for the panel pages that load a script: the transactions section (M6-03) and, since
// M17-17, the Shifts page in an open week the member may plan (the editor's dialogs; every other state of that page
// is renderPanel's).
//
// 🔴 IT IS A SEPARATE ENTRY POINT SO THAT THE WIDENING IS PER-PAGE RATHER THAN
// PER-PANEL. M6-03 needed a script on the transactions section; giving the whole
// panel script-src would have let every screen that loads nothing permit one.
// Both policies are DERIVED FROM ONE BASE STRING below, so this is a parameter on
// a single representation and not the "two policies to keep in step" shape that
// this file argues against elsewhere. Like renderPanel it takes the page's chrome,
// and names img-src when the chrome draws the logo (M10 WL-8).
func (a *AdminAuth) renderScripted(w http.ResponseWriter, r *http.Request, status int, chrome pages.PanelChrome, c templ.Component) {
	a.renderWithPolicy(w, r, status, c, logoImagePolicy(adminScriptedCSP, chrome.DrawsLogo()))
}

// ⚠️ LIMIT — NO Referrer-Policy HEADER (M6-03, informational). Measured on the
// wire across six panel URLs: none of them sends one. It has NO EFFECT TODAY,
// because the policy above is default-src 'none' with 'self' everywhere else, so
// these pages cannot generate a cross-origin request for a Referer to ride on --
// and layout.documentHead already sends <meta name="referrer" content="no-referrer">,
// which covers navigations.
//
// IT IS WRITTEN DOWN BECAUSE THE URL CHANGED SHAPE — THREE TIMES, AND THE THIRD
// CHANGE UNDID THE SECOND.
//
//	2026-08-06  the transactions URL began carrying a TYPED PERSON'S NAME in
//	            ?employee= — the reader's own query, typed by them about their own
//	            tenant.
//	2026-08-07  the employees section's "Next page" link carried
//	            ?after_name=<a real employee's full name>. A different thing: not
//	            something the reader typed, but a row the SERVER read out of the
//	            database and printed into an address — so it reached browser history
//	            and any shared screen without anybody choosing to put it there.
//	2026-08-07  ✅ that half is GONE. The roster's paging anchor is an id now
//	            (?after_id=<uuid>) and the server looks the name up. The change was
//	            made for a §4.6 defect — an unbounded name in a query string had to
//	            be length-bounded, and a dropped cursor repeated a page — and this
//	            disclosure closed with it.
//	            TestEmployeesSection_NoEmployeeNameTravelsInAPagingLink holds it.
//
// WHAT IS LEFT is the 2026-08-06 line: a name the reader typed themselves, about
// their own tenant, in their own address bar. That is the shape this note was
// originally comfortable with. No §4.7 breach and nothing leaves the origin — the
// policy above is default-src 'none' with 'self' everywhere else, so these pages
// cannot generate a cross-origin request for a Referer to ride on, and
// layout.documentHead already sends <meta name="referrer" content="no-referrer">.
// The header remains hardening worth doing the first time any panel page links or
// embeds anything external.
func (a *AdminAuth) renderWithPolicy(w http.ResponseWriter, r *http.Request, status int, c templ.Component, policy string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", policy)
	w.WriteHeader(status)
	if err := c.Render(a.formBindingContext(r), w); err != nil {
		// The status line is already on the wire, so there is nothing to send but a
		// log line. Never swallowed (section 7).
		a.log.Error("rendering the panel page failed", "err", err)
	}
}

// renderProblem answers a panel problem on the panel's own card (M12-10,
// pages.PanelProblem); pages.Problem stays the tap and activation screens' page.
//
// THE CARD IS BUILT FROM WHAT THIS CALL ALREADY HAS, and from nothing else: the code
// chip is status, the owner pill is the constant's OwnerOnly, the words are the
// constant's. The one way on depends on whether the request carried a live panel
// session -- the resolver's answer, not a claim the request makes. A request without
// one (the sign-in family, a refusal in front of the resolver, a session that did not
// resolve) is sent to the sign-in page and never to The Pass, which would only bounce
// it there.
//
// It is still render: no shell, no logo, adminCSP's literal policy.
func (a *AdminAuth) renderProblem(w http.ResponseWriter, r *http.Request, status int, v pages.ProblemView) {
	a.render(w, r, status, pages.PanelProblem(panelProblemOf(status, v, httpx.AdminOf(r).Live())))
}

// workBusy answers a request the password-work gate refused (adminauth.ErrBusy, backlog T86): 503,
// one fixed page, no audit row (nothing was checked and no tenant is known before the gate). The
// gate itself writes the one bounded WARN line. Retry-After is a hint, not a promise.
func (a *AdminAuth) workBusy(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Retry-After", "60")
	a.renderProblem(w, r, http.StatusServiceUnavailable, problemAdminBusy)
}

// panelHomeLabel is the name of the section transactionsHref opens ("The Pass"), read
// from the section table for the reason transactionsHref is.
var panelHomeLabel = func() string {
	for _, s := range pages.PanelSections {
		if s.Href == transactionsHref {
			return s.Label
		}
	}
	panic("handler: no panel section at " + transactionsHref)
}()

// panelProblemOf is renderProblem's view, a pure function so its three decisions are
// tested without a router.
func panelProblemOf(status int, v pages.ProblemView, signedIn bool) pages.PanelProblemView {
	out := pages.PanelProblemView{
		Status:    status,
		OwnerOnly: v.OwnerOnly,
		Title:     v.Title,
		Message:   v.Message,
		Hint:      v.Hint,
		CTAHref:   adminLoginPath,
		CTALabel:  "Go to sign in",
	}
	if signedIn {
		out.CTAHref, out.CTALabel = transactionsHref, "Back to "+panelHomeLabel
	}
	return out
}

// redirect answers 303 See Other: the browser follows with GET, which turns a POST
// into a plain page load and makes a refresh harmless.
func (a *AdminAuth) redirect(w http.ResponseWriter, to string) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Location", to)
	w.WriteHeader(http.StatusSeeOther)
}

// adminCSP is the content policy for every panel screen that loads NO script,
// which is all of them except the transactions section.
//
// It is tap.go's policy WITHOUT script-src: these screens load no script, so
// naming one would widen the policy for nothing. default-src 'none' already
// forbids scripts, and dropping the directive means adding a script is a visible
// edit here rather than a silent inheritance.
//
//	default-src 'none'      nothing loads unless named below
//	style-src / font-src    our own origin only; there is no CDN to allow
//	form-action 'self'      a password form cannot be repointed at another host
//	base-uri 'none'         a <base> tag cannot re-root the relative asset paths
//	frame-ancestors 'none'  the panel must not be framed under someone else's page
const adminCSP = "default-src 'none'; style-src 'self'; font-src 'self'; " +
	"form-action 'self'; base-uri 'none'; frame-ancestors 'none'"

// adminCSPFor is the policy a panel-shell response is sent with: adminCSP, plus
// img-src 'self' when that response draws the business's logo (ADR 0023 §4, ADR 0024
// §5; brandlogo.go's logoImagePolicy, landingCSPFor's precedent). The scripted section
// takes the same widening over adminScriptedCSP (renderScripted).
//
// render passes false: the pages it serves have no panel shell and draw no logo.
// renderPanel and renderScripted pass the page's chrome's DrawsLogo (M10 WL-8: the
// shell's header draws the logo on every section of a business that has one). WL-7's
// Account preview draws a second <img> only where the chrome draws the first
// (pages.PanelBrand.Preview, from the same read), so the chrome's answer covers it. The
// sign-in screens and the password-reset family never draw it (ADR 0023 §2 leaves them
// Taptime's) and keep their policies untouched.
func adminCSPFor(hasLogo bool) string { return logoImagePolicy(adminCSP, hasLogo) }

// adminScriptedCSP is adminCSP plus EXACTLY what HTMX needs, and nothing else.
//
// 🔴 THE WIDENING M6-03 OWED, WRITTEN DOWN WITH ITS SIZE. M6-02 shipped the panel
// with no script and recorded that adding one had to be a deliberate, visible edit
// rather than an inherited default. This is that edit.
//
// ⚠️ THIS PARAGRAPH NAMED A TEST THAT DOES NOT EXIST, and it is worth saying so
// here because this comment is the one thing somebody reads before widening the
// policy again. It said "TestPanelScreens_LoadNoScriptAndReachNoThirdParty turns
// red on the first <script> tag". That test was RENAMED BY THIS VERY TASK (its
// header had gone stale in the same way), and the round that renamed it fixed the
// duplicate sentence in dashboard_test.go while leaving THIS one -- a fix that left
// its own subject stale one file away.
//
// WHAT ACTUALLY GUARDS THIS, and what it does NOT guard:
//
//	TestPanelScreens_ScriptsAndPolicyAgreeAndReachNoThirdParty (dashboard_test.go)
//	  - a page names script-src IF AND ONLY IF it loads a script, and connect-src
//	    comes with it;
//	  - EXACTLY ONE panel URL sends the widened policy, and it is the transactions
//	    section.
//
// It does NOT "turn red on the first <script> tag" -- a new scripted page whose
// policy widens correctly is ACCEPTED by the correspondence and then caught by the
// cardinality. That is the design: adding a second scripted screen is allowed and
// must be argued for in that test, rather than being impossible.
//
// IT GROWS BY TWO DIRECTIVES. adminCSP names six directives; this names eight
// (counted, not eyeballed -- the earlier "five ... seven" was wrong in both
// figures, and the only job that number has is letting a reader COUNT the
// widening):
//
//	script-src 'self'   the vendored htmx.min.js, served from our own origin.
//	                    There is NO CDN entry: the file is in web/static/vendor/ with
//	                    its version, source URL and sha256 recorded beside it, and
//	                    embedded in the binary — the same discipline the brand
//	                    faces came in under (M5-04).
//	connect-src 'self'  htmx pages with XMLHttpRequest, and XHR is governed by
//	                    connect-src, which FALLS BACK TO default-src when it is
//	                    absent. default-src is 'none', so without this directive
//	                    the script would load and every paging request it made
//	                    would be blocked by the browser. Measured in a real
//	                    browser rather than reasoned about — see the M6-03 notes in
//	                    docs/plan/m6-dashboard.md.
//
// 🔴 WHAT IT DOES NOT GAIN, and these are the two that matter: no 'unsafe-inline'
// and no 'unsafe-eval'. hx-get / hx-target / hx-swap are ATTRIBUTES that htmx's own
// code reads with getAttribute; the browser never evaluates them, so they are not
// inline script. htmx does contain one `new Function` and one `eval`, and both are
// reachable only through syntaxes this product does not use — hx-on:* handlers,
// the `js:` prefix on hx-vals/hx-headers, and bracketed event filters. That
// abstinence is asserted rather than assumed (transactions_test.go).
//
// ⚠️ THE COST OF THE SPLIT, STATED: two constants exist where there was one. They
// are not two representations — the second is the first plus a named suffix, on
// the line below — and exactly one panel SECTION sends the second.
//
// 🔴 THAT LAST CLAUSE USED TO SAY "which is itself pinned by a test" AND IT WAS NOT
// TRUE WHEN IT WAS WRITTEN. The test measured only the per-page correspondence
// (a page names script-src iff it loads one), which every page satisfies when ALL
// of them load the script — an audit mutated exactly that and the package stayed
// green. The CARDINALITY is now asserted, in
// TestPanelScreens_ScriptsAndPolicyAgreeAndReachNoThirdParty, and this sentence is
// true because that test counts rather than because this comment says so.
//
// ⚠️ "SECTION" IS THE HONEST WORD, NOT "URL". The cardinality check walks
// pages.PanelSections, and /admin/dockets is deliberately not in that table — so a
// fragment route that started sending the scripted policy is caught by
// TestDocketFragment_UsesTheUnwidenedPolicy rather than by the count.
const adminScriptedCSP = adminCSP + "; script-src 'self'; connect-src 'self'"

// adminLoginCSP is the policy for /admin/login ALONE, and it is adminCSP plus ONE
// directive.
//
// 🔴 THIS IS THE VISIBLE EDIT adminCSP'S OWN COMMENT ASKED FOR. That comment says
// the panel screens name no script-src so that "adding a script is a visible edit
// here rather than a silent inheritance". The sign-in screen now loads one:
// web/static/js/adminpassword.js, which reveals the password field's show/hide
// button once somebody starts typing. The directive is therefore added where the
// script is, and nowhere else.
//
// WHAT WIDENED, EXACTLY ONE THING:
//
//	script-src 'self'   a file from our own origin, embedded in the binary by
//	                    web/embed.go and served from /static like every other asset
//	                    here.
//
// 🔴 WHAT DID NOT WIDEN, WHICH IS THE HALF THAT MATTERS ON A PASSWORD FORM:
//
//   - NOT 'unsafe-inline'. 'self' does not cover inline script -- that is the one
//     thing the keyword explicitly excludes -- so a string reflected into this page
//     still cannot become code. Reflected XSS on /admin/login remains impossible for
//     the same reason it was before this constant existed, and the toggle is a FILE
//     rather than an onclick precisely so that stays true.
//   - NOT 'unsafe-eval'. Nothing here builds code from a string.
//   - NOT connect-src. adminScriptedCSP carries one because htmx pages with XHR and
//     connect-src falls back to default-src 'none'; this script makes no request of
//     any kind, so naming the directive would permit something that does not happen.
//     That is the same argument adminCSP makes about script-src, one level down.
//   - NOT the other panel screens. /admin, /admin/login/choose, the password reset
//     family (adminreset.go sends adminCSP by reference) and every section keep the
//     unwidened six directives. TestAdminLoginPassword_OnlyTheSignInPageWidensIt
//     measures that on the wire rather than trusting this paragraph.
//
// WHY NOT REUSE adminScriptedCSP, which already names script-src. Because it also
// names connect-src, and htmx's needs are not this page's needs. Reusing it would
// have given a password form permission to open connections in order to avoid
// writing four lines -- and would have put /admin/login inside the cardinality
// dashboard_test.go counts for the TRANSACTIONS widening, where it does not belong.
//
// BOTH RENDERS OF THIS PAGE SEND IT. LoginPage and renderLoginFailure go through
// renderLoginScreen below, so the 401 re-render cannot drift back to adminCSP and
// ship a page whose one script the browser refuses.
const adminLoginCSP = adminCSP + "; script-src 'self'"

// renderLoginScreen writes the sign-in page. It exists so the policy is chosen ONCE
// for a page with two render sites -- the GET and the 401 -- rather than at each of
// them, which is how the failure render ends up one edit behind the success render.
func (a *AdminAuth) renderLoginScreen(w http.ResponseWriter, r *http.Request, status int, v pages.AdminLoginView) {
	a.renderWithPolicy(w, r, status, pages.AdminLogin(v), adminLoginCSP)
}
