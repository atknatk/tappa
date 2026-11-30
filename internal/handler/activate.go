// Package handler is the HTTP surface: parse the request, call a domain, render
// the answer (CLAUDE.md §3). No business rule and no SQL lives here — the
// activation decision is internal/invite's, the session is internal/session's,
// and the trail is internal/audit's.
package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/a-h/templ"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/httpx"
	"github.com/atknatk/tappa/internal/invite"
	"github.com/atknatk/tappa/internal/session"
	"github.com/atknatk/tappa/internal/sun"
	"github.com/atknatk/tappa/web/templates/pages"
)

// Consumer-side interfaces (§7): this package declares the narrow slice it needs
// of each dependency, so the handlers can be tested against fakes and so a
// producer cannot widen what the HTTP layer may do.
type (
	inviteManager interface {
		Lookup(ctx context.Context, c invite.Code) (invite.Context, error)
		RecordConsent(ctx context.Context, c invite.Code, b invite.Binding) (invite.Context, error)
		Activate(ctx context.Context, c invite.Code, b invite.Binding) (invite.Activation, error)
		ActivationContext(ctx context.Context, tenantID, employeeID uuid.UUID) (invite.Context, error)
		// The manager-approved activation (M16-23, internal/invite approval.go): the gate, the
		// request, its state, and the consumption that collects an approval.
		ApprovalOffered(ctx context.Context, tenantID, locationID uuid.UUID) (bool, error)
		OpenApproval(ctx context.Context, c invite.Code, b invite.Binding, client string) (invite.Approval, error)
		ApprovalState(ctx context.Context, c invite.Code, b invite.Binding) (invite.Approval, error)
		ActivateApproved(ctx context.Context, c invite.Code, b invite.Binding) (invite.ApprovedActivation, error)
	}
	// activationVerifier is the ADVANCING half of internal/sun (ADR 0026). The
	// activating tap is a GET with no button after it, so the replay guard runs
	// HERE — the atomic ctr advance of §4.4 — and never the preview path. This is
	// the one handler besides the check-in POST that may advance a counter, and
	// it is a separate interface so the Tap page's tapPreviewer still cannot.
	activationVerifier interface {
		PreviewWithoutReplayProtection(ctx context.Context, p sun.Params) (sun.Preview, error)
		Verify(ctx context.Context, p sun.Params) (sun.Result, error)
	}
	sessionManager interface {
		Issue(ctx context.Context, p session.IssueParams) (session.Issued, error)
		Verify(ctx context.Context, t session.Token) (session.Resolved, error)
		RevokeAllForEmployee(ctx context.Context, tenantID, employeeID uuid.UUID) (int, error)
	}
	auditRecorder interface {
		Record(ctx context.Context, e audit.Event) (uuid.UUID, error)
	}
	// activationBrands is the slice of tenant.BrandReader the activation family needs
	// (M10 WL-13): the brand its six branded screens draw, and the logo's bytes for the
	// wizard's own logo route. Both reads keep the VIES gate (user decision 2 of
	// 2026-10-09): ActivationBrand returns no logo for a business VIES did not verify,
	// and ActivationLogo has no bytes for one (internal/domain/tenant,
	// activationbrand.go).
	activationBrands interface {
		ActivationBrand(ctx context.Context, tenantID uuid.UUID) (tenant.PageBrand, error)
		ActivationLogo(ctx context.Context, tenantID uuid.UUID, digest string) (tenant.StoredLogo, error)
	}
)

// Audit actions written by this flow. The vocabulary is free text by schema
// decision (00005), so the constants are the vocabulary.
const (
	ActionActivationCompleted = "activation.completed"
	// ActionActivationConsented is the wizard's consent (ADR 0026). It is NOT an
	// activation: nothing is consumed and no session exists after it.
	ActionActivationConsented = "activation.consented"
	ActionActivationFailed    = "activation.failed"
	ActionActivationLimited   = "activation.rate_limited"
	ActionActivationBlocked   = "activation.blocked"
	ActionDeviceReplaced      = "activation.device_replaced"
	// ActionApprovalRequested is "My phone can't tap" (M16-23): a request opened for a manager to
	// approve. Like the consent it activates nothing.
	ActionApprovalRequested = "activation.approval_requested"
)

// The proofs an activation can complete on (activationDetail.Proof). Empty is the NFC plaque
// tap -- every row written before M16-23 reads the same.
const (
	proofLiveQR          = "live_qr"
	proofManagerApproval = "manager_approval"
)

// Activation serves the invite flow: a short wizard, a consent, and the first NFC
// tap that completes it (ADR 0026).
//
//	GET  /activate          the link the employee was sent. Validates the code,
//	                        moves it into an HttpOnly cookie and redirects to
//	                        itself with a clean URL; then renders wizard step
//	                        ?step=1..3 (welcome + privacy + agree, get ready,
//	                        "now tap the plaque").
//	POST /activate          the same-site confirmation behind the cross-site guard.
//	POST /api/activate      RECORDS CONSENT and binds it to this browser. It spends
//	                        nothing and issues no session.
//	GET  /activate/status   the waiting screen's poll: waiting / done / none.
//	GET  /t (via Tap)       a browser holding a consented activation completes it
//	                        on its first genuine NFC tap: a NON-advancing plaque
//	                        pre-check (same tenant, active, mounted), sun.Verify
//	                        (CMAC, then the atomic ctr), the plaque belt, consume,
//	                        issue (CompleteByTap -- its ORDER comment is the detail).
//	GET  /q (via Tap)       M16-23: the same, with a venue screen's live QR token
//	                        where sun.Verify stands (CompleteByLiveQR).
//	/activate/approval      M16-23: "My phone can't tap" -- a manager's approval
//	                        instead of a proof of presence (activateapproval.go).
//
// WHY THE SESSION IS BORN ON THE TAP AND NOT ON THE FORM. The form proves somebody
// opened a link; the tap proves this phone stood at one of the employer's plaques.
// Issuing on the tap makes "activated" mean "has physically been at work with this
// phone" and retires the practice tap (the activation IS the training moment).
//
// §5 ROW 3 still holds for the whole flow: no path here writes a `transactions`
// row — the activating tap included.
//
// ⚠️ "WRITES NOTHING UNTIL A CODE IS SPENT" IS FALSE and an earlier version of
// this comment said it. Measured: GET /activate?code=<consumed> writes an
// activation.failed row without consuming anything. That WRITE IS CORRECT — §4.6
// wants a refused attempt to leave a trace — so it is the sentence that was
// wrong, not the behaviour. What §5 row 3 actually forbids is a TRANSACTION for a
// tap with no session, and this flow writes none: nothing here touches
// `transactions`.
type Activation struct {
	invites  inviteManager
	sessions sessionManager
	sun      activationVerifier
	audit    auditRecorder
	// brands reads the business's brand for the wizard, "Activation complete" and
	// "already set up", and the wizard's logo bytes (M10 WL-13).
	brands activationBrands
	// cookies writes the SESSION cookie (internal/session owns its attributes).
	cookies session.Cookies
	// codes writes the short-lived ACTIVATION cookie carrying the invite code.
	codes codeCookies
	// baseURL is this deployment's own origin, for the Origin header check.
	baseURL string

	// See ratelimit.go for why there are three and what each one may refuse.
	floodLimiter   *limiter
	unknownLimiter *limiter
	inviteLimiter  *limiter
	// devTools marks renders for the DEV-ONLY simulate-tap strip. It is false
	// unless cmd/tappa calls EnableDevTools on a DevToolsEnabled deployment.
	devTools bool
	// statusLimiter meters the waiting screen's poll (Status) on its OWN budget,
	// so a tab left polling can never spend the flood ceiling that a real
	// activation on the same venue network needs.
	statusLimiter *limiter
	// approvalLimiter bounds how many manager-approval requests one invitation may open per
	// window (M16-23): a request row is never deleted (00115), so a stuck button or a script must
	// not grow the table without bound.
	approvalLimiter *limiter

	// now is injectable for tests; production leaves it nil and reads the wall
	// clock (tapContexts' pattern). It dates the cookie-check marker.
	now func() time.Time

	// setups is told of every consumption -- the browser's here, the app's through App.activation --
	// so a phone set up by app sign-in reaches the person and the owners (M16-52, passwordsetup.go).
	// nil: nobody is told (ReportPasswordSetups was not called).
	setups passwordSetupNotifier

	log *slog.Logger
}

// ReportPasswordSetups hands the consumptions to p (cmd/tappa; M16-52).
func (a *Activation) ReportPasswordSetups(p *PasswordSetups) error {
	if p == nil {
		return errors.New("handler: nil password set-up notices")
	}
	a.setups = p
	return nil
}

// passwordSetup reports one completed consumption (a no-op without ReportPasswordSetups, and for every
// invitation that is not a password sign-in's).
func (a *Activation) passwordSetup(ctx context.Context, act invite.Activation) {
	if a.setups != nil {
		a.setups.Activated(ctx, act)
	}
}

// NewActivation wires the flow. Every dependency is required: a nil recorder
// would silently drop the §4.6 trail, and a nil manager cannot fail safely. A nil
// brand reader would draw every business's activation in Taptime's look without a
// word in any log, so it is refused here rather than read as "no brand" (M10 WL-13).
func NewActivation(inv inviteManager, sess sessionManager, verifier activationVerifier, rec auditRecorder, brands activationBrands, cfg *config.Config, log *slog.Logger) (*Activation, error) {
	switch {
	case inv == nil:
		return nil, errors.New("handler: nil invite manager")
	case sess == nil:
		return nil, errors.New("handler: nil session manager")
	case isNil(verifier):
		// Without it no activation can ever complete (ADR 0026): every pending
		// tap would fail. A startup error, not a first-tap panic.
		return nil, errors.New("handler: nil sun verifier")
	case rec == nil:
		return nil, errors.New("handler: nil audit recorder")
	case isNil(brands):
		return nil, errors.New("handler: nil brand reader")
	case cfg == nil:
		return nil, errors.New("handler: nil config")
	}
	if log == nil {
		log = slog.Default()
	}
	return &Activation{
		invites:         inv,
		sessions:        sess,
		sun:             verifier,
		audit:           rec,
		brands:          brands,
		cookies:         session.NewCookies(cfg),
		codes:           newCodeCookies(cfg),
		baseURL:         originOf(cfg.BaseURL),
		floodLimiter:    newLimiter(floodLimit, floodPeriod),
		unknownLimiter:  newLimiter(unknownLimit, unknownPeriod),
		inviteLimiter:   newLimiter(inviteFailureLimit, inviteFailurePeriod),
		statusLimiter:   newLimiter(statusLimit, statusPeriod),
		approvalLimiter: newLimiter(approvalOpenLimit, approvalOpenPeriod),
		log:             log,
	}, nil
}

// Mount registers the routes on r.
//
// /activate/tour and /activate/done ARE GONE (ADR 0026). The tour's teaching moved
// into the wizard, and "done" is now the screen the activating TAP
// renders — there is no moment after the form where a session exists to confirm.
// The activating tap itself is not a route of this handler: it arrives on GET /t
// and the Tap handler hands it here (Pending, CompleteByTap), so it sits behind
// the tap path's own address and session shields.
//
// GET /activate/logo/{sha} (M10 WL-13) is the wizard's logo: activationbrand.go.
func (a *Activation) Mount(r chi.Router) {
	r.Get("/activate", a.Page)
	r.Post("/activate", a.Continue)
	r.Get(ActivationStatusPath, a.Status)
	r.Get(ActivationCompletePath, a.Complete)
	r.Get(activationLogoRoute, a.Logo)
	r.Post("/api/activate", a.Submit)
	// The manager-approved activation (M16-23, activateapproval.go).
	r.Get(ActivationApprovalPath, a.ApprovalPage)
	r.Post(ActivationApprovalPath, a.RequestApproval)
	r.Post(ActivationApprovalCollectPath, a.CollectApproval)
	r.Get(ActivationApprovalStatusPath, a.ApprovalStatus)
}

// ActivationStatusPath is what the waiting screen's script polls. A constant
// because the template, the script's data attribute and the route must agree.
const ActivationStatusPath = "/activate/status"

// The failure screens. They are PACKAGE-LEVEL CONSTANTS, and problemBadLink is
// ONE value used for four different internal outcomes (unknown code, expired
// code, consumed code, employee not activatable).
//
// THAT SHARING IS THE FEATURE (§4.7). Telling the visitor which one happened is
// an oracle: "expired" confirms a code existed, "unknown" says it never did, and
// someone holding a truncated or guessed link learns which half of the space
// they are in. Because all four render the same value with the same status, the
// bodies are byte-identical — asserted in activate_test.go rather than asserted
// here in a comment. The distinction is not lost, it is written to audit_log,
// which is where it belongs.
var (
	problemNoLink = pages.ProblemView{
		Title:   "You need your activation link",
		Message: "This page opens from the personal link your workplace sent you.",
		Hint:    "Ask your manager to send it again.",
	}
	problemBadLink = pages.ProblemView{
		Title:   "This link can't be used",
		Message: "It may already have been used, or it may have run out of time.",
		Hint:    "Ask your manager for a new one — it only takes a moment.",
	}
	problemTooMany = pages.ProblemView{
		Title:   "Too many attempts",
		Message: "We have stopped accepting activations from here for a few minutes.",
		Hint:    "Wait a little and open your link again.",
	}
	problemServer = pages.ProblemView{
		Title:   "Something went wrong on our side",
		Message: "Nothing was activated and nothing was recorded against you.",
		Hint:    "Try your link again in a minute.",
	}

	// problemFinishHere answers a tap from a browser that has no activation cookie
	// and no session — almost always because the link was opened inside a chat or
	// mail app and the plaque opened the phone's real browser. The link still
	// works, so the manager is NOT the answer (third eye #2).
	problemFinishHere = pages.ProblemView{
		Title:   "Finish setup in this browser",
		Message: "This browser hasn't been set up for Taptime yet.",
		Hint: "If you still have the link your workplace sent you, open it in this browser and go through the " +
			"steps here, then tap the plaque again. Otherwise, ask your manager for a new link.",
	}
	// problemSignedOut answers a tap from a phone whose session was REVOKED. Two
	// things revoke one: the account being set up on another phone (audit round 2,
	// C), and a manager's "Sign out their phones" (backlog T59). The page cannot tell
	// which, so ONE text covers both (user decision, 2026-11-09, §9): it names the
	// state and the remedy, never a cause. "Your link still works" would be false.
	problemSignedOut = pages.ProblemView{
		Title:   "This phone was signed out",
		Message: "This phone is no longer signed in to Taptime, so it can't record time.",
		Hint:    "Ask your manager for a new activation link.",
	}

	// The activating tap's refusals (ADR 0026). None of them activates anything
	// and none writes an attendance record; each one is in audit_log. They say
	// what to DO, because the person is standing at a plaque.
	// problemActivationTapFailed is ONE screen for an unknown plaque, another
	// employer's plaque, a plaque out of service and a signature that did not verify (§4.7, audit R5): the
	// advice is the same for all three and telling them apart would be an oracle.
	problemActivationTapFailed = pages.ProblemView{
		Title:   "That tap didn't finish setup",
		Message: "Your phone isn't activated yet, and nothing was recorded.",
		Hint:    "Hold the top of your phone against a Taptime plaque at your workplace and try again.",
	}
	problemActivationNeedsTouch = pages.ProblemView{
		Title:   "Hold your phone against the plaque",
		Message: "Activation needs a real tap on the plaque, so this didn't finish it.",
		Hint:    "Touch the top of your phone to the plaque to finish.",
	}
	problemActivationNotReady = pages.ProblemView{
		Title:   "Finish the setup steps first",
		Message: "This phone hasn't agreed to the privacy notice yet, so the tap didn't activate it.",
		Hint:    "Open your activation link again, go through the steps, then tap the plaque.",
	}
	// problemActivationScanFailed is the live QR twin of problemActivationTapFailed (M16-23):
	// ONE screen for a code that did not verify, a screen of another employer, a screen out of
	// service and a code that ran out of time (§4.7: telling them apart would be an oracle;
	// audit_log keeps the distinction). It says what to do: scan again, the code changes.
	problemActivationScanFailed = pages.ProblemView{
		Title:   "That scan didn't finish setup",
		Message: "Your phone isn't activated yet, and nothing was recorded.",
		Hint:    "Scan the code on the Taptime screen at your workplace again — it changes every few seconds.",
	}
	// problemApprovalScreenAvailable answers "My phone can't tap" where a live QR screen runs
	// (the card's gate, refused by the server): the stronger proof is a few steps away.
	problemApprovalScreenAvailable = pages.ProblemView{
		Title:   "Scan the screen's code instead",
		Message: "There's a Taptime screen at your workplace, so your manager can't approve this phone.",
		Hint:    "Open your camera and scan the code on the screen to finish setup.",
	}

	// problemCookieLost answers the cookie check (cookieCheckURL): a VALID
	// link moved its code into the activation cookie one response ago, and the
	// redirected GET came back without it. The link is still good, so "ask your
	// manager" is the wrong first advice — a re-sent invitation cancels the one in
	// hand and the new one meets the same browser (the 2026-11-11 incident, ADR
	// 0026). Which browsers do this was NOT measured; the copy names the remedy
	// that works for all of them: a real browser that keeps cookies.
	//
	// THE HINT SENDS THE PERSON BACK TO THE MESSAGE, not to this page: the address
	// bar here holds /activate?cookiecheck=…, and an in-app browser's "Open in
	// Chrome/Safari" opens THAT address, which cannot work in a browser that never
	// got the cookie.
	problemCookieLost = pages.ProblemView{
		Title:   "Open your activation link in your browser",
		Message: "This window can't finish setup — it didn't keep what setup needs.",
		Hint: "Go back to the message your workplace sent and copy the link from there — this page's address won't work. " +
			"Paste it into your phone's main browser (for example Chrome or Safari) and follow the steps there. " +
			"Your link still works — you don't need a new one. Already there? Allow cookies for this site and open the link again.",
	}
)

// cookieCheckURL is where startActivation sends the browser after writing the
// activation cookie: /activate?cookiecheck=<unix seconds>. The query is a MARKER,
// not data: it carries no code and nothing secret, only the server's own time of
// the response that set the cookie.
//
//   - With the cookie, Page redirects once more to the bare /activate, whatever the
//     marker's age: the marker must not stay in the address bar.
//   - Without the cookie, only a FRESH marker (freshCookieCheck) gets
//     problemCookieLost. Its "your link still works" is true only right after a
//     valid link set the cookie; a reload of an old tab, a bookmark or a hand-made
//     URL — stale, garbage or from the future — gets the ordinary problemNoLink.
func cookieCheckURL(at time.Time) string {
	return "/activate?" + cookieCheckParam + "=" + strconv.FormatInt(at.Unix(), 10)
}

const (
	cookieCheckParam = "cookiecheck"
	// cookieCheckMaxAge is how old a marker may be and still mean "the previous
	// response". The redirect is followed at once; two minutes covers a slow phone
	// network with room to spare and is far short of any reload days later.
	cookieCheckMaxAge = 2 * time.Minute
	// cookieCheckSkew tolerates a marker slightly AHEAD of this server's clock
	// (another replica's clock behind the same host). Further ahead is not ours.
	cookieCheckSkew = 30 * time.Second
)

// freshCookieCheck reports whether r carries a cookie-check marker minted within
// cookieCheckMaxAge of now (server clock only, cookieCheckSkew of slack ahead).
func freshCookieCheck(r *http.Request, now time.Time) bool {
	secs, err := strconv.ParseInt(r.URL.Query().Get(cookieCheckParam), 10, 64)
	if err != nil {
		return false
	}
	age := now.Sub(time.Unix(secs, 0))
	return age >= -cookieCheckSkew && age <= cookieCheckMaxAge
}

func (a *Activation) clock() time.Time {
	if a.now != nil {
		return a.now()
	}
	return time.Now()
}

// Page serves GET /activate.
//
// TWO SHAPES, ONE ROUTE:
//
//	/activate?code=…   validate, move the code into the cookie, 303 to
//	                   /activate?cookiecheck=<unix seconds> (cookieCheckURL).
//	/activate          read the cookie and render the form. With the marker it
//	                   303s to the bare /activate first, or — when the cookie did
//	                   not come back — says so (landWithoutLink).
//
// The redirect is what keeps the code out of the address bar, out of history and
// out of any Referer (cookies.go explains the rest of the reasoning).
func (a *Activation) Page(w http.ResponseWriter, r *http.Request) {
	r, settle := holdInviteBudget(r)
	defer settle()
	ip := clientIP(r)
	if a.flooded(w, r, ip, "activate_page") {
		return
	}

	if raw := r.URL.Query().Get("code"); raw != "" {
		ictx, err := a.invites.Lookup(r.Context(), invite.ParseCode(raw))
		if a.overInviteBudget(w, r, ip, ictx) {
			return
		}
		if errors.Is(err, invite.ErrCodeUsed) && a.alreadySetUpFor(w, r, ip, ictx) {
			return
		}
		if err != nil {
			a.rejectCode(w, r, ip, ictx, err, "activate_page")
			return
		}
		// MEASURE 3 (cookies.go): a CROSS-SITE navigation that would collide with
		// the session already on this phone gets no cookie. That is the exact
		// shape the audit drove — a victim's browser made to store a stranger's
		// code — and it is the case where refusing costs least, because a phone
		// carrying somebody else's live session is not a phone that is casually
		// activating. Everything else proceeds untouched, which matters because
		// the ORDINARY arrival is usually cross-site too: a link tapped in a chat
		// app or a mail client reports cross-site, while the same URL pasted into
		// the address bar or opened from a bookmark reports "none". Refusing every
		// cross-site arrival would therefore have refused the normal path.
		held, err := a.heldByOther(r, ictx.EmployeeID)
		if err != nil {
			a.log.Error("activation page: could not determine the phone's holder", "err", err)
			a.renderProblem(w, r, http.StatusInternalServerError, problemServer)
			return
		}
		if held != nil && crossSite(r) {
			a.recordConflict(r.Context(), ip, ictx, "cross_site_session_conflict")
			a.log.Warn("cross-site activation blocked", "ip", ip,
				"held_employee_id", held.EmployeeID, "offered_employee_id", ictx.EmployeeID)
			a.render(w, r, http.StatusOK, pages.Confirm(pages.ConfirmView{
				Code:         raw,
				EmployeeName: ictx.FullName,
				EmployerName: ictx.TenantName,
			}), false)
			return
		}
		a.startActivation(w, r, raw, ictx.ExpiresAt)
		return
	}

	st, ok := a.codes.read(r)
	if !ok {
		a.landWithoutLink(w, r)
		return
	}
	if r.URL.Query().Has(cookieCheckParam) {
		// The cookie came back: the check is done. Drop the marker before anything
		// is drawn, fresh or not (cookieCheckURL says why it must not linger).
		a.redirect(w, r, "/activate")
		return
	}
	ictx, err := a.invites.Lookup(r.Context(), st.code)
	if a.overInviteBudget(w, r, ip, ictx) {
		return
	}
	if err != nil {
		a.rejectCode(w, r, ip, ictx, err, "activate_page")
		return
	}
	held, err := a.heldByOther(r, ictx.EmployeeID)
	if err != nil {
		a.log.Error("activation page: could not determine the phone's holder", "err", err)
		a.renderProblem(w, r, http.StatusInternalServerError, problemServer)
		return
	}
	a.renderForm(w, r, http.StatusOK, ictx, st, formState{
		heldBy:          held,
		step:            wizardStep(r, st.pending()),
		switchConfirmed: held != nil && st.pending(),
	})
}

// landWithoutLink answers GET /activate for a browser with no activation cookie
// (audit round 1, third eye #2 and #3). Three different people arrive here and
// each is told the thing that is true for them:
//
//	a phone that is ALREADY set up    "already set up — tap a plaque". This is the
//	                                  waiting tab reloaded after success, or the
//	                                  link opened again. Sending them to their
//	                                  manager would be wrong advice.
//	a tap from a browser that never   ?from=tap: the NFC tap opened a browser that
//	ran the wizard                    is not the one the link was opened in (the
//	                                  in-app-browser case). The link still works —
//	                                  open it HERE.
//	a fresh marker, no cookie         ?cookiecheck=<recent unix seconds>
//	                                  (cookieCheckURL): a response moments ago
//	                                  set the cookie from a VALID link and this
//	                                  request came without it. The link still
//	                                  works — open it in the phone's main browser.
//	                                  Checked AFTER the session, so a set-up
//	                                  phone is still told it is set up. A stale
//	                                  or malformed marker is "anybody else".
//	anybody else                      the original "you need your activation link".
func (a *Activation) landWithoutLink(w http.ResponseWriter, r *http.Request) {
	held, err := a.heldBy(r)
	if err != nil {
		a.log.Error("activation page: could not determine the phone's holder", "err", err)
		a.renderProblem(w, r, http.StatusInternalServerError, problemServer)
		return
	}
	if held != nil {
		a.renderAlreadySetUp(w, r, held)
		return
	}
	switch r.URL.Query().Get("from") {
	case "tap":
		a.logFinishHere(r)
		a.renderProblem(w, r, http.StatusOK, problemFinishHere)
		return
	case "signedout":
		a.renderProblem(w, r, http.StatusOK, problemSignedOut)
		return
	}
	if freshCookieCheck(r, a.clock()) {
		a.logCookieLost(r)
		a.renderProblem(w, r, http.StatusOK, problemCookieLost)
		return
	}
	a.renderProblem(w, r, http.StatusOK, problemNoLink)
}

// logCookieLost writes the one line that can tell, next time, which browsers end
// up here — on 2026-11-11 the access log showed only that one did, because the
// user agent is not logged. It carries the address and a coarse label from a
// closed vocabulary (coarseDevice, embeddedBrowser), never the user agent itself,
// the code or the cookie (§7, §4.1).
//
// WHAT THE LINE MEANS: a fresh marker arrived WITHOUT the cookie. That alone does
// not prove this browser dropped a cookie it was given. An in-app browser's "Open
// in Chrome/Safari" hand-off carries the marker URL into a browser that never got
// the cookie, and that request logs here too — typically embedded_browser=false.
//
// It is bounded by the unknown budget, like anonFail: the marker is a public URL,
// so without a bound a loop on it would be a free log writer. Past the budget the
// answer is unchanged; only the line stops.
func (a *Activation) logCookieLost(r *http.Request) {
	a.logArrivingBrowser(r, "activation cookie did not return", "activate_cookie_check")
}

// logFinishHere names the browser an NFC tap opened when that browser holds no
// consented activation (?from=tap). On 2026-11-17 one employee's iPhone produced six
// activation.consented rows and six /t -> ?from=tap finish-here renders while the
// consenting tabs kept polling /activate/status; nothing named the browsers on
// either side, so which ones were involved (in-app mail browser? private tabs?) was
// not measured. This line is the tap side; the consent side is the device label on
// activation.consented (Submit). Same vocabulary and same bound as logCookieLost:
// ?from=tap is a public URL.
//
// It is written only when the browser has NO readable activation cookie: one holding
// an unconsented cookie is shown the wizard (Page) and logs nothing, so a missing
// line does not mean the tap reached the consenting browser.
func (a *Activation) logFinishHere(r *http.Request) {
	a.logArrivingBrowser(r, "activation tap reached a browser without a consented activation", "activate_from_tap")
}

// logArrivingBrowser is the shared body of the two browser-naming lines above:
// address plus the closed-vocabulary labels, charged to the unknown budget so a
// loop on a public URL is not a free log writer. Past the budget the caller's
// answer is unchanged; only the line stops, after one WARN saying so.
func (a *Activation) logArrivingBrowser(r *http.Request, msg, at string) {
	ip := clientIP(r)
	n := a.unknownLimiter.Charge(ip)
	switch {
	case n <= unknownLimit:
		ua := r.UserAgent()
		a.log.Info(msg, "ip", ip,
			"device", coarseDevice(ua), "embedded_browser", embeddedBrowser(ua))
	case a.unknownLimiter.FirstOverLimit(n):
		a.log.Warn("activation: further unattributable refusals from this address will not be logged this window",
			"ip", ip, "at", at, "limit", unknownLimit, "period", unknownPeriod.String())
	}
}

// alreadySetUpFor handles a SPENT invitation opened on the phone that holds that
// very employee's live session: the person is fine, and "this link can't be used,
// ask your manager" would send them away for nothing. The attempt is still
// recorded (§4.6) but charged to the IP window only — it is not abuse. It reports
// whether it answered.
func (a *Activation) alreadySetUpFor(w http.ResponseWriter, r *http.Request, ip string, ictx invite.Context) bool {
	held, err := a.heldBy(r)
	if err != nil || held == nil || held.EmployeeID != ictx.EmployeeID {
		return false
	}
	a.failAttempt(r.Context(), ip, ictx, "already_used_on_this_phone", againstIPOnly)
	a.renderAlreadySetUp(w, r, held)
	return true
}

// renderAlreadySetUp draws "already set up" in the brand of the business whose live
// session this phone holds (M10 WL-13). The logo is the tap route's: the session that
// answers this page is the one /t/logo/ serves.
func (a *Activation) renderAlreadySetUp(w http.ResponseWriter, r *http.Request, held *heldSession) {
	look := a.lookFor(r.Context(), held.TenantID, sessionLogo)
	a.render(w, r, http.StatusOK, pages.AlreadySetUp(pages.AlreadySetUpView{EmployeeName: held.FullName}, look), look.Logo().Drawn())
}

// wizardStep reads ?step= for the activation wizard (ADR 0026) and decides which
// screen this visit gets.
//
//	1  welcome, privacy notice and the agree button (the only form)
//	2  get ready — Wi-Fi and "stay in this browser"
//	3  the waiting screen: "now tap the plaque"
//
// Navigation is plain GET links, so the wizard works with JavaScript off. Steps 2
// and 3 exist only AFTER consent — they describe what happens next, and showing
// them to somebody who has not agreed would skip the one step that matters — so
// an unconsented visit is clamped to step 1. A bare /activate lands on step 1, or
// on the waiting screen once this browser has consented: that is the state a
// person returning to the tab is in. So does a number past the waiting screen,
// which is how a link from the four-step wizard (?step=4, before 2026-11-02) stays
// harmless.
func wizardStep(r *http.Request, consented bool) int {
	n, err := strconv.Atoi(r.URL.Query().Get("step"))
	if err != nil || n < 1 || n > pages.ActivateStepTap {
		if consented {
			return pages.ActivateStepTap
		}
		return 1
	}
	if !consented {
		return 1
	}
	return n
}

// Continue is the same-site confirmation step behind the cross-site guard in
// Page. It exists so that a phone which already carries somebody's session does
// not get a stranger's code planted on it by a single cross-site navigation —
// completing the switch takes a deliberate click on OUR page.
//
// ⚠️ IT IS NOT "THE ONLY WAY PAST" THE GUARD, and saying so would repeat the
// mistake this round was called for. The guard fires on `crossSite(r)`, which
// reads Sec-Fetch-Site and treats an ABSENT header as same-site (see crossSite
// for why that direction is the safe default). So a browser that does not send
// the header reaches the ordinary path directly, without this page. That is the
// documented fail-open in measure 3, and it is why measures 1 and 2 — which
// depend on no header at all — are the load-bearing ones.
//
// It is a POST because the ORIGIN HEADER IS SENT ON CROSS-ORIGIN POSTS by every
// browser this product targets, which makes sameOrigin a real check here rather
// than an optimistic one. A GET would have no such header.
func (a *Activation) Continue(w http.ResponseWriter, r *http.Request) {
	r, settle := holdInviteBudget(r)
	defer settle()
	ip := clientIP(r)
	if a.flooded(w, r, ip, "activate_continue") {
		return
	}
	if !a.sameOrigin(r, true) {
		// STRICT here, unlike Submit: this endpoint exists only to gate a switch
		// that is already suspicious, and every browser that can reach it sends
		// Origin on a cross-origin POST. Refusing an unlabelled request costs an
		// ancient browser a device switch; allowing it would give the attack its
		// step back.
		a.anonFail(ip, "activate_continue", "not same-origin")
		a.renderProblem(w, r, http.StatusBadRequest, problemBadLink)
		return
	}
	if err := r.ParseForm(); err != nil {
		a.renderProblem(w, r, http.StatusBadRequest, problemServer)
		return
	}
	raw := r.PostFormValue("code")
	if raw == "" {
		a.renderProblem(w, r, http.StatusBadRequest, problemNoLink)
		return
	}
	ictx, err := a.invites.Lookup(r.Context(), invite.ParseCode(raw))
	if a.overInviteBudget(w, r, ip, ictx) {
		return
	}
	if err != nil {
		a.rejectCode(w, r, ip, ictx, err, "activate_continue")
		return
	}
	a.startActivation(w, r, raw, ictx.ExpiresAt)
}

// startActivation mints a synchronizer token, parks it with the code in the
// cookie and redirects to a URL without the code (cookieCheckURL). The
// cookie lives until the invitation expires (ADR 0026).
//
// IT ALWAYS STARTS UNCONSENTED: a fresh arrival writes "<csrf>.<code>" with no
// binding, even when this browser had consented to the same invitation before.
// Opening the link again is a fresh start; the consent step is one press away.
func (a *Activation) startActivation(w http.ResponseWriter, r *http.Request, raw string, expires time.Time) {
	token, err := newCSRFToken()
	if err != nil {
		// The message says "csrf" rather than the word redline R7 watches for:
		// the scanner matches that word anywhere inside a log call, and an innocent
		// MESSAGE tripping CI is how a net gets loosened under pressure (the same
		// reasoning that narrowed the `code` pattern in M5-02 phase A). Nothing but
		// the error is logged here.
		a.log.Error("activation: minting the csrf value failed", "err", err)
		a.renderProblem(w, r, http.StatusInternalServerError, problemServer)
		return
	}
	a.codes.set(w, token, raw, "", expires)
	a.codes.clearDone(w)
	// The marker is added HERE, so both callers carry it: Page's ?code= arrival and
	// Continue's confirmed switch each just wrote the cookie in this response.
	// Submit's redirect does not: it ran only because the cookie DID come back.
	a.redirect(w, r, cookieCheckURL(a.clock()))
}

// Submit serves POST /api/activate — the wizard's consent step (ADR 0026).
//
// IT NO LONGER ACTIVATES ANYTHING. Until ADR 0026 this endpoint spent the code
// and issued the session; now it RECORDS CONSENT on the invitation, binds that
// consent to this browser, and sends the person on to the "get ready" step.
// Nothing is consumed, the employee's status does not move and no session cookie
// is written. The first genuine NFC tap from this browser completes the
// activation (CompleteByTap).
//
// ORDER OF CHECKS, and why each one is where it is:
//
//	· per-IP window      BEFORE any database work; it is the only position from
//	                     which a limiter can actually shed load.
//	· activation cookie  no cookie means no code (and, thanks to SameSite=Lax,
//	                     also means a cross-site POST) — refused before anything.
//	· lookup             resolves the tenant. Everything after this point can be
//	                     written to audit_log, because a tenant is known.
//	· per-invite window  now attributable, so a trip writes a row rather than
//	                     vanishing (§4.6).
//	· csrf               the synchronizer token (measure 1, cookies.go).
//	· holder             another employee's session on this phone needs an
//	                     explicit "switch" tick (measure 2).
//	· consent            the GDPR gate; the refusal is itself recorded.
//	· record + bind      the consent row and the new binding, then the cookie
//	                     that carries the binding.
func (a *Activation) Submit(w http.ResponseWriter, r *http.Request) {
	r, settle := holdInviteBudget(r)
	defer settle()
	ip := clientIP(r)
	if a.flooded(w, r, ip, "activate_submit") {
		return
	}

	st, ok := a.codes.read(r)
	if !ok {
		// No cookie: either the link was never opened on this browser, or the
		// POST came from somewhere else entirely. Same answer for both.
		a.anonFail(ip, "activate_submit", "no activation cookie")
		a.renderProblem(w, r, http.StatusBadRequest, problemNoLink)
		return
	}
	code := st.code

	if !a.sameOrigin(r, false) {
		// A belt over the synchronizer token's braces. Not strict (an absent
		// Origin is allowed) because the token below is the load-bearing check
		// and an over-eager origin rule would break browsers that omit the
		// header; the strict version lives on Continue, where it can afford to be.
		// Same-site and cross-site are refused here all the same (GATE-1, K-37).
		a.anonFail(ip, "activate_submit", "foreign origin")
		a.renderProblem(w, r, http.StatusBadRequest, problemBadLink)
		return
	}

	ictx, lookErr := a.invites.Lookup(r.Context(), code)
	// The per-invite gate runs as soon as the invitation is IDENTIFIED, which is
	// the earliest possible moment — and it runs whether the lookup succeeded or
	// failed, because a loop replaying a dead code is exactly what it is for.
	if a.overInviteBudget(w, r, ip, ictx) {
		return
	}
	if lookErr != nil {
		a.rejectCode(w, r, ip, ictx, lookErr, "activate_submit")
		return
	}

	if err := r.ParseForm(); err != nil {
		a.failAttempt(r.Context(), ip, ictx, "malformed_form", againstInvite)
		a.renderProblem(w, r, http.StatusBadRequest, problemServer)
		return
	}

	// MEASURE 1 (cookies.go): the synchronizer token. An attacker can plant the
	// cookie with a cross-site navigation, but the token the server minted while
	// doing so went into the VICTIM's browser, behind HttpOnly and the same-origin
	// policy — a token the attacker obtained by opening the same link in their own
	// browser belongs to their own cookie and does not match this one. So the
	// forged submission fails; what remains is PHISHING (the victim submitting the
	// form themselves, on a page bearing a stranger's name), which measure 2
	// addresses and which is NOT claimed to be closed here.
	//
	// It matters MORE since ADR 0026, not less: this POST is now what mints the
	// consent binding, and the binding is what lets a later tap activate. A forged
	// consent would turn a planted code into a pending activation.
	//
	// A mismatch is an ATTACK signal, not a user slip, so it does count against
	// the invitation's budget (see budgetScope).
	if !st.csrfMatches(r.PostFormValue("csrf")) {
		a.failAttempt(r.Context(), ip, ictx, "csrf_mismatch", againstInvite)
		a.log.Warn("activation submit rejected: csrf mismatch", "ip", ip, "invite_id", nonNil(ictx.InviteID))
		a.renderProblem(w, r, http.StatusBadRequest, problemBadLink)
		return
	}

	// MEASURE 2 (cookies.go): never bind this phone to a different employee
	// without being told to. The session already on the phone is EVIDENCE of who
	// it belongs to. The switch is confirmed HERE, where a person is reading a
	// page, because the tap that completes it has no screen to confirm on.
	held, err := a.heldByOther(r, ictx.EmployeeID)
	if err != nil {
		// FAIL CLOSED: we cannot tell whether this would replace someone, so we do
		// not do it. Nothing is recorded and the visitor is told to try again.
		a.log.Error("activation submit: could not determine the phone's holder", "err", err)
		a.renderProblem(w, r, http.StatusInternalServerError, problemServer)
		return
	}
	if held != nil && r.PostFormValue("switch") == "" {
		a.recordConflict(r.Context(), ip, ictx, "session_conflict_unconfirmed")
		a.log.Warn("activation would replace another employee's session", "ip", ip,
			"held_employee_id", held.EmployeeID, "offered_employee_id", ictx.EmployeeID)
		a.renderForm(w, r, http.StatusConflict, ictx, st, formState{heldBy: held, switchMissing: true, step: 1})
		return
	}

	if r.PostFormValue("consent") == "" {
		// NOT AN ATTACK SIGNAL. The agree button carries this value, so only a
		// hand-made POST lacks it today, and that must still not spend the
		// invitation's budget: an old tab's stale form would lock an employee out of
		// their own link with a 429. It still counts against the IP window (which
		// is 600 and would take real determination to reach) and it is still
		// recorded — §4.6 wants the refusal visible, it does not want it punished.
		a.failAttempt(r.Context(), ip, ictx, "consent_missing", againstIPOnly)
		a.renderForm(w, r, http.StatusBadRequest, ictx, st, formState{
			heldBy: held, consentMissing: true, switchConfirmed: held != nil, step: 1,
		})
		return
	}

	// The binding is minted fresh on EVERY consent, including a repeated one, so
	// the browser that agreed last is the one whose tap counts (invites.sql,
	// RecordInviteConsent). Same generator and size as the synchronizer token:
	// 256 bits of crypto/rand, base64url.
	rawBinding, err := newCSRFToken()
	if err != nil {
		a.log.Error("activation: minting the consent binding failed", "err", err)
		a.renderProblem(w, r, http.StatusInternalServerError, problemServer)
		return
	}
	consented, err := a.invites.RecordConsent(r.Context(), code, invite.ParseBinding(rawBinding))
	if err != nil {
		a.rejectCode(w, r, ip, consented, err, "activate_submit")
		return
	}

	// The cookie now carries the binding. Its raw value exists as a local in this
	// function and as a header on this response, nowhere else.
	a.codes.rebind(w, r, rawBinding, consented.ExpiresAt)
	// A previous activation's marker in this browser belongs to a previous
	// waiting tab (audit round 2, A).
	a.codes.clearDone(w)

	// Device and EmbeddedBrowser name the browser that agreed, so a later
	// "finish setup in this browser" tap (logFinishHere) can be compared with it:
	// on 2026-11-17 six consents and six such taps could not be told apart.
	ua := r.UserAgent()
	embedded := embeddedBrowser(ua)
	a.record(r.Context(), audit.Event{
		TenantID: consented.TenantID,
		Action:   ActionActivationConsented,
		Target:   consented.EmployeeID.String(),
		Detail: activationDetail{
			InviteID:        consented.InviteID.String(),
			Outcome:         "ok",
			SecondDevice:    consented.SecondDevice(),
			Device:          coarseDevice(ua),
			EmbeddedBrowser: &embedded,
		},
	})
	a.redirect(w, r, "/activate?step=2")
}

// Pending reports whether this request's browser holds a CONSENTED activation —
// one whose next NFC tap completes it (ADR 0026). It reads the cookie only: no
// database, so the tap path can ask it on every request for free.
//
// A cookie WITHOUT a binding is not pending. That is the planted-cookie case
// (cookies.go, measure 3): a cross-site GET can store a code in a stranger's
// browser, but never a binding, so a planted code makes the tap fall through to
// the ordinary §5 row 3 redirect — onto the wizard, which names the employer and
// the employee — rather than activating anybody.
func (a *Activation) Pending(r *http.Request) bool {
	st, ok := a.codes.read(r)
	return ok && st.pending()
}

// CompleteByTap is the activating tap (ADR 0026): GET /t from a browser holding a
// consented activation. The Tap handler calls it when Pending is true, after the
// SUN URL has parsed and after the session middleware has run.
//
// WHAT IT WRITES, and what it does not:
//
//   - NO `transactions` ROW, ever. This tap is not attendance — it proves the
//     person stood at one of their employer's plaques with this phone — so it is
//     treated like §5 row 3: the tap that finds no usable session records no
//     attendance. The NEXT tap is an ordinary, non-practice check-in (ADR 0026
//     replaces the practice tap).
//   - tags.last_ctr IS ADVANCED, atomically, by sun.Verify (§4.4). A replayed
//     activation URL therefore fails exactly like a replayed check-in.
//   - audit_log: activation.completed with the plaque's uid and wall on success;
//     activation.failed with a reason on every refusal that has a tenant.
//
// ORDER, and why:
//
//	· flood ceiling       before any database work.
//	· lookup              the invitation must still be usable; a dead one also
//	                      clears the cookie so the next tap is an ordinary one.
//	· NFC only            a QR URL carries no proof of a touch, so it cannot
//	                      activate (and advances nothing).
//	· plaque pre-check    NON-advancing (PreviewWithoutReplayProtection): a known
//	                      uid, the SAME tenant as the invitation, active and
//	                      mounted -- judged before any counter moves (audit R5).
//	                      Any active plaque of that employer is acceptable.
//	· sun.Verify          CMAC first, THEN the atomic ctr advance — inside Verify.
//	· plaque belt         what Verify resolved is still that tenant's active,
//	                      mounted plaque; then the SUN verdict itself.
//	· finishActivation    consume (consent + binding in the same statement),
//	                      revoke a replaced phone, issue, set the cookie.
func (a *Activation) CompleteByTap(w http.ResponseWriter, r *http.Request, p sun.Params) {
	r, settle := holdInviteBudget(r)
	defer settle()
	ip := clientIP(r)
	if a.flooded(w, r, ip, "activate_tap") {
		return
	}
	st, ok := a.codes.read(r)
	if !ok || !st.pending() {
		// The Tap handler asks Pending first, so this is a wiring slip rather than
		// a visitor's state. Answer like an unconsented phone: back to the wizard.
		a.redirect(w, r, "/activate")
		return
	}

	ictx, err := a.invites.Lookup(r.Context(), st.code)
	if a.overInviteBudget(w, r, ip, ictx) {
		return
	}
	if err != nil {
		if _, classified := inviteFailureReason(err); classified || errors.Is(err, invite.ErrUnknownCode) {
			// A dead invitation will never complete; keep it from hijacking this
			// phone's taps any longer (a live session underneath would otherwise
			// be overruled by a cookie that can no longer do anything).
			a.codes.clear(w)
		}
		a.rejectCode(w, r, ip, ictx, err, "activate_tap")
		return
	}

	if !p.HasSUN() {
		a.failTap(r.Context(), ip, ictx, "no_sun", "")
		a.renderProblem(w, r, http.StatusBadRequest, problemActivationNeedsTouch)
		return
	}

	// THE PLAQUE IS JUDGED BEFORE ANYTHING ADVANCES (audit R5). The preview resolves
	// the tag's tenant and status WITHOUT touching tags.last_ctr; only a plaque of
	// the invitation's own tenant that is in service goes on to sun.Verify. Without
	// this, an invitee of tenant A tapping tenant B's plaque moved B's counter while
	// leaving no row in B's trail — the gap checkin.go's tenant gate closes for an
	// ordinary tap.
	//
	// ONE ANSWER FOR THREE REFUSALS (§4.7): an unknown uid, another tenant's plaque
	// and a signature that does not verify all render problemActivationTapFailed
	// with the same status, so a pending invitee cannot use the activation path to
	// learn which uids exist or whose they are. audit_log keeps the distinction.
	pv, err := a.sun.PreviewWithoutReplayProtection(r.Context(), p)
	if err != nil {
		if errors.Is(err, sun.ErrUnknownTag) {
			a.failTap(r.Context(), ip, ictx, "unknown_tag", "")
			a.log.Warn("activation tap: unknown plaque", "tag_uid", p.UID, "invite_id", nonNil(ictx.InviteID))
			a.renderProblem(w, r, http.StatusBadRequest, problemActivationTapFailed)
			return
		}
		a.log.Error("activation tap: plaque pre-check failed", "tag_uid", p.UID, "err", err)
		a.renderProblem(w, r, http.StatusInternalServerError, problemServer)
		return
	}
	// The foreign plaque's uid is NOT written into this tenant's trail (§4.5).
	if pv.TenantID != ictx.TenantID {
		a.failTap(r.Context(), ip, ictx, "foreign_tenant_tag", "")
		a.log.Warn("activation tap: plaque of another tenant", "tag_uid", p.UID,
			"invite_tenant_id", ictx.TenantID, "tag_tenant_id", pv.TenantID)
		a.renderProblem(w, r, http.StatusBadRequest, problemActivationTapFailed)
		return
	}
	// A plaque out of service gets the SAME answer too (audit round 2, security
	// LOW 1): its status is known before any signature is checked — sun.Verify
	// never unwraps a key for a dead tag — so a specific screen here would tell an
	// unsigned URL whether a uid is retired, lost or in the box.
	if pv.TagStatus != "active" || pv.Location == nil {
		a.failTap(r.Context(), ip, ictx, "tag_not_active", p.UID)
		a.renderProblem(w, r, http.StatusBadRequest, problemActivationTapFailed)
		return
	}

	// Only now the advancing path: CMAC first, then the atomic counter (§4.4).
	res, err := a.sun.Verify(r.Context(), p)
	if err != nil {
		if errors.Is(err, sun.ErrUnknownTag) {
			a.failTap(r.Context(), ip, ictx, "unknown_tag", "")
			a.renderProblem(w, r, http.StatusBadRequest, problemActivationTapFailed)
			return
		}
		a.log.Error("activation tap: sun verification failed", "tag_uid", p.UID, "err", err)
		a.renderProblem(w, r, http.StatusInternalServerError, problemServer)
		return
	}
	// Belt over the pre-check: what Verify resolved must still be our tenant's
	// active, mounted plaque. Unreachable unless the row changed in between.
	if res.Tag.TenantID != ictx.TenantID || res.Tag.Status != "active" || res.Location == nil {
		a.failTap(r.Context(), ip, ictx, "tag_changed", "")
		a.renderProblem(w, r, http.StatusBadRequest, problemActivationTapFailed)
		return
	}
	if !res.SUNValid {
		// A CMAC that did not verify, or a counter that did not advance (a replayed
		// or reloaded activation URL). The two are one refusal on purpose (§4.7).
		a.failTap(r.Context(), ip, ictx, "sun_invalid", p.UID)
		a.renderProblem(w, r, http.StatusBadRequest, problemActivationTapFailed)
		return
	}

	a.finishActivation(w, r, ip, st, activationTap{UID: res.Tag.UID, LocationID: *res.Location})
}

// PendingTenant is the business of this browser's CONSENTED invitation (K-35, ADR 0027 §5):
// the tap page asks it for a live session in front of another business's plaque, to tell
// the invitation's own plaque (the activation completes) from a peer's (a holding tap). It
// reads the cookie and resolves the invitation -- no write, no budget charged; an invitation
// that no longer resolves to a business answers false, and the activation flow then gives
// its own answer.
func (a *Activation) PendingTenant(r *http.Request) (uuid.UUID, bool) {
	st, ok := a.codes.read(r)
	if !ok || !st.pending() {
		return uuid.Nil, false
	}
	// Lookup returns the invitation's business even with a refusal (a used, cancelled or
	// expired code) -- it is still THAT business's invitation; only an unknown one has none.
	ictx, err := a.invites.Lookup(r.Context(), st.code)
	if ictx.TenantID == uuid.Nil {
		if err != nil {
			a.log.Info("tap page: the pending invitation does not resolve", "err", err)
		}
		return uuid.Nil, false
	}
	return ictx.TenantID, true
}

// HolderDeactivated reports whether the employee a live session belongs to has
// been deactivated. The Tap handler asks it before letting a pending activation
// take over a live session (§5 row 4 must still fire for that person).
func (a *Activation) HolderDeactivated(ctx context.Context, tenantID, employeeID uuid.UUID) (bool, error) {
	ictx, err := a.invites.ActivationContext(ctx, tenantID, employeeID)
	if err != nil {
		return false, fmt.Errorf("handler: session holder status: %w", err)
	}
	return ictx.Status == "deactivated", nil
}

// EnableDevTools turns on the DEV-ONLY simulate-tap strip on this flow's screens
// (ADR 0026, "Geliştirme aracı"). It is a no-op unless DevToolsEnabled(cfg): the
// caller cannot switch it on for a deployment that is not dev on loopback. Call it
// before serving.
func (a *Activation) EnableDevTools(cfg *config.Config) { a.devTools = DevToolsEnabled(cfg) }

// activationTap is what completed an activation, for the audit row: the plaque (UID and its
// venue), or -- M16-23 -- a live QR screen (Proof live_qr, DisplayID and its venue) or a manager's
// approval (Proof manager_approval; RequestID and ApprovedBy are filled by finishActivation from
// the collection).
type activationTap struct {
	UID        string
	LocationID uuid.UUID
	Proof      string
	DisplayID  uuid.UUID
	RequestID  uuid.UUID
	ApprovedBy uuid.UUID
}

// failTap records one refused activating tap. It is failAttempt plus the plaque's
// uid when that uid belongs to the invitation's own tenant (the caller passes ""
// otherwise). Charged to the invitation's window: a loop of bad taps is exactly
// what that window bounds, and every row here is permanent (audit_log is
// append-only).
func (a *Activation) failTap(ctx context.Context, ip string, ictx invite.Context, reason, tagUID string) {
	if ictx.InviteID != uuid.Nil {
		a.chargeInvite(ctx, ictx.InviteID.String())
	}
	if ictx.TenantID == uuid.Nil {
		return
	}
	a.record(ctx, audit.Event{
		TenantID: ictx.TenantID,
		Action:   ActionActivationFailed,
		Target:   ictx.EmployeeID.String(),
		Detail: activationDetail{
			InviteID: nonNil(ictx.InviteID),
			Outcome:  "rejected",
			Reason:   reason,
			TagUID:   tagUID,
		},
	})
	a.log.Info("activation tap rejected", "reason", reason, "ip", ip,
		"employee_id", ictx.EmployeeID, "invite_id", nonNil(ictx.InviteID))
}

// finishActivation is THE activation: consume the invitation, revoke a replaced
// phone's sessions, issue this phone's session, swap the cookies, write the trail,
// render the confirmation. It was the second half of Submit until ADR 0026 moved
// activation onto the tap; it is one function so there is exactly one place where
// a session is born from an invitation.
func (a *Activation) finishActivation(w http.ResponseWriter, r *http.Request, ip string, st activationState, tap activationTap) {
	act, err := a.consumeFor(r.Context(), st, &tap)
	if errors.Is(err, invite.ErrApprovalNotGranted) {
		// The status read said "approved" a moment ago and the collection found nothing: it ran
		// out between the two. NOTHING was consumed (one transaction); the approval page says
		// where the request stands now.
		a.failTap(r.Context(), ip, act.Context, "approval_not_granted", "")
		a.redirect(w, r, ActivationApprovalPath)
		return
	}
	if err != nil {
		if errors.Is(err, invite.ErrConsentMissing) {
			// Another browser consented since, or the row never recorded this
			// one. Drop the stale binding so the next GET /activate shows the
			// wizard again instead of a waiting screen that cannot finish.
			a.failTap(r.Context(), ip, act.Context, "consent_missing", tap.UID)
			a.codes.rebind(w, r, "", act.ExpiresAt)
			a.renderProblem(w, r, http.StatusConflict, problemActivationNotReady)
			return
		}
		if _, classified := inviteFailureReason(err); classified {
			a.codes.clear(w)
		}
		a.rejectCode(w, r, ip, act.Context, err, "activate_tap")
		return
	}

	// A second device replaces the first: kill the old sessions BEFORE issuing
	// the new one. ORDER IS LOAD-BEARING: RevokeAllForEmployee kills every live
	// session of the employee, so issuing first would kill the session just issued.
	// revoked counts the other phones actually signed out; the confirmation only
	// says "your other phone has been signed out" when it is > 0. An employee
	// who was 'active' but held no live session (lost phone, cleared browser) has
	// no other phone to sign out, and telling them otherwise is false.
	revoked := 0
	if act.SecondDeviceReplaced {
		n, err := a.sessions.RevokeAllForEmployee(r.Context(), act.TenantID, act.EmployeeID)
		revoked = n
		if err != nil {
			// The invitation is already spent, so failing here would leave the
			// employee unable to retry with a dead code. The activation stands,
			// the old sessions do not get revoked, and that is LOUD: an error log
			// plus an audit row saying the revocation failed.
			a.log.Error("second activation: revoking previous sessions failed",
				"employee_id", act.EmployeeID, "err", err)
			a.record(r.Context(), audit.Event{
				TenantID: act.TenantID,
				Action:   ActionDeviceReplaced,
				Target:   act.EmployeeID.String(),
				Detail: activationDetail{
					InviteID: act.InviteID.String(),
					Outcome:  "revoke_failed",
					Reason:   "previous sessions could not be revoked",
				},
			})
		} else {
			a.record(r.Context(), audit.Event{
				TenantID: act.TenantID,
				Action:   ActionDeviceReplaced,
				Target:   act.EmployeeID.String(),
				Detail: activationDetail{
					InviteID:        act.InviteID.String(),
					Outcome:         "ok",
					SessionsRevoked: n,
				},
			})
		}
	}

	issued, err := a.sessions.Issue(r.Context(), session.IssueParams{
		TenantID:   act.TenantID,
		EmployeeID: act.EmployeeID,
		DeviceInfo: coarseDevice(r.UserAgent()),
	})
	if err != nil {
		// The code is spent and the employee is active, but they have no cookie.
		// Recovery is a new invitation, so this must be visible: error log AND an
		// audit row. It is NOT presented as "your link is invalid" — that would
		// send the employee to their manager with the wrong story.
		a.log.Error("activation: issuing the session failed", "employee_id", act.EmployeeID, "err", err)
		a.record(r.Context(), audit.Event{
			TenantID: act.TenantID,
			Action:   ActionActivationFailed,
			Target:   act.EmployeeID.String(),
			Detail: activationDetail{
				InviteID: act.InviteID.String(),
				Outcome:  "session_issue_failed",
				Reason:   "the invitation was consumed but no session could be issued",
				TagUID:   tap.UID,
			},
		})
		a.renderProblem(w, r, http.StatusInternalServerError, problemServer)
		return
	}

	if err := a.cookies.Set(w, issued.Token); err != nil {
		// SYMMETRIC WITH THE BRANCH ABOVE: both leave the SAME state — the
		// invitation is spent, the employee is 'active', and nobody holds a usable
		// session — so both leave the same trail (§4.6). Unreachable in practice
		// (Cookies.Set fails only on an empty token, which Issue never returns).
		a.log.Error("activation: writing the session cookie failed", "employee_id", act.EmployeeID, "err", err)
		a.record(r.Context(), audit.Event{
			TenantID: act.TenantID,
			Action:   ActionActivationFailed,
			Target:   act.EmployeeID.String(),
			Detail: activationDetail{
				InviteID: act.InviteID.String(),
				Outcome:  "session_cookie_failed",
				Reason:   "the invitation was consumed but the session cookie could not be written",
				TagUID:   tap.UID,
			},
		})
		a.renderProblem(w, r, http.StatusInternalServerError, problemServer)
		return
	}
	// The credential is spent; do not leave a dead one in the browser.
	a.codes.clear(w)
	// The marker the waiting tab's poll needs to say "done" for THIS activation.
	a.codes.setDone(w, issued.Session.ID.String())

	a.record(r.Context(), audit.Event{
		TenantID: act.TenantID,
		Action:   ActionActivationCompleted,
		Target:   act.EmployeeID.String(),
		Detail: activationDetail{
			InviteID:     act.InviteID.String(),
			Outcome:      "ok",
			SecondDevice: act.SecondDeviceReplaced,
			SessionID:    issued.Session.ID.String(),
			Device:       issued.Session.DeviceInfo,
			TagUID:       tap.UID,
			LocationID:   nonNil(tap.LocationID),
			// Q40 (a): the consuming transaction signed the person's app out (invite.Activate).
			AppDevicesRevoked: act.AppDevicesRevoked,
			Proof:             tap.Proof,
			DisplayID:         nonNil(tap.DisplayID),
			RequestID:         nonNil(tap.RequestID),
			ApprovedBy:        nonNil(tap.ApprovedBy),
		},
	})

	// 303 TO A PAGE OF ITS OWN (audit round 2, B). The confirmation used to be
	// rendered at the plaque's /t?… URL, and that was WRONG, not merely untidy: a
	// reload or a restored tab re-opened a spent counter as the ordinary tap page,
	// whose button could only produce a recorded sun-invalid reject — and that
	// reject then debounced the person's real tap seconds later. The completion
	// page is idempotent and has no button.
	dest := ActivationCompletePath
	if revoked > 0 {
		dest += "?replaced=1"
	}
	a.redirect(w, r, dest)
}

// consumeFor spends the invitation for the proof tap names: Activate for a plaque or a live QR
// screen, ActivateApproved -- the same consumption plus the approval's collection, one
// transaction -- for a manager's approval, which also fills tap's request and approver.
func (a *Activation) consumeFor(ctx context.Context, st activationState, tap *activationTap) (invite.Activation, error) {
	if tap.Proof != proofManagerApproval {
		act, err := a.invites.Activate(ctx, st.code, st.binding)
		if err == nil {
			a.passwordSetup(ctx, act)
		}
		return act, err
	}
	aa, err := a.invites.ActivateApproved(ctx, st.code, st.binding)
	tap.RequestID, tap.ApprovedBy = aa.RequestID, aa.ApprovedBy
	if err == nil {
		a.passwordSetup(ctx, aa.Activation)
	}
	return aa.Activation, err
}

// ActivationCompletePath is where a completed activation lands.
const ActivationCompletePath = "/activate/complete"

// Complete serves GET /activate/complete — the "Activation complete" screen.
//
// IDEMPOTENT ON RELOAD and GATED: while the tappa_activated marker names the
// live session this browser holds, it shows the confirmation; afterwards (marker
// expired) a phone with a live session sees "already set up"; anybody else gets
// the ordinary no-link landing. It writes nothing.
func (a *Activation) Complete(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	if a.flooded(w, r, ip, "activate_complete") {
		return
	}
	if marker, ok := a.codes.readDone(r); ok {
		if tok, err := a.cookies.Read(r); err == nil {
			res, err := a.sessions.Verify(r.Context(), tok)
			switch {
			case err == nil && res.ID.String() == marker:
				name := ""
				if ictx, cerr := a.invites.ActivationContext(r.Context(), res.TenantID, res.EmployeeID); cerr == nil {
					name = ictx.FullName
				} else {
					a.log.Error("activation complete: loading the employee failed", "err", cerr)
				}
				// The brand of the business the new session belongs to (M10 WL-13); its
				// logo through the tap route, which this session can fetch.
				look := a.lookFor(r.Context(), res.TenantID, sessionLogo)
				a.render(w, r, http.StatusOK, pages.Activated(pages.ActivatedView{
					EmployeeName: name,
					SecondDevice: r.URL.Query().Get("replaced") == "1",
				}, look), look.Logo().Drawn())
				return
			case err != nil && !errors.Is(err, session.ErrNoSession) && !errors.Is(err, session.ErrRevoked):
				a.log.Error("activation complete: verifying the session failed", "err", err)
				a.renderProblem(w, r, http.StatusInternalServerError, problemServer)
				return
			}
		}
	}
	a.landWithoutLink(w, r)
}

// Status serves GET /activate/status — what the waiting screen's script polls to
// notice that the activation finished in ANOTHER TAB (the NFC tap opens the
// phone's default browser in a new tab; the cookies are shared).
//
//	{"state":"waiting"}  this browser still holds a consented activation
//	{"state":"done"}     the activation THIS browser completed: the tappa_activated
//	                     marker names the live session it holds
//	{"state":"none"}     neither: nothing to wait for (expired, cleared, other)
//
// IT IS CHEAP ON PURPOSE. "waiting" is answered from the cookie alone; only the
// other two states cost one session lookup. It writes nothing, records nothing
// and is metered on its own budget, so a forgotten tab cannot eat the flood
// ceiling that a colleague's real activation on the same network needs.
//
// It says nothing about WHO: no name, no employer, no ids. A script on this
// origin could read it, and it does not need to know.
func (a *Activation) Status(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if n := a.statusLimiter.Charge(clientIP(r)); n > statusLimit {
		w.Header().Set("Retry-After", strconv.Itoa(int(statusPeriod/time.Second)))
		a.writeStatus(w, http.StatusTooManyRequests, "slow_down")
		return
	}
	if a.Pending(r) {
		a.writeStatus(w, http.StatusOK, "waiting")
		return
	}
	// "done" ONLY for the activation this browser just completed: the marker the
	// activating tap set must name the session the browser now holds. Any other
	// live session — the previous holder's on a phone being handed over, an older
	// one of the same person — is "none" (third eye, audit round 1).
	// An activation cookie WITHOUT a binding means a newer activation is under way
	// in this browser and has not been consented yet: whatever marker is still
	// around belongs to an older one (audit round 2, A).
	if _, has := a.codes.read(r); has {
		a.writeStatus(w, http.StatusOK, "none")
		return
	}
	marker, ok := a.codes.readDone(r)
	if !ok {
		a.writeStatus(w, http.StatusOK, "none")
		return
	}
	tok, err := a.cookies.Read(r)
	if err != nil {
		a.writeStatus(w, http.StatusOK, "none")
		return
	}
	res, err := a.sessions.Verify(r.Context(), tok)
	if err != nil {
		if errors.Is(err, session.ErrNoSession) || errors.Is(err, session.ErrRevoked) {
			a.writeStatus(w, http.StatusOK, "none")
			return
		}
		a.log.Error("activation status: verifying the session failed", "err", err)
		a.writeStatus(w, http.StatusServiceUnavailable, "unknown")
		return
	}
	if res.ID.String() != marker {
		a.writeStatus(w, http.StatusOK, "none")
		return
	}
	a.writeStatus(w, http.StatusOK, "done")
}

func (a *Activation) writeStatus(w http.ResponseWriter, status int, state string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(struct {
		State string `json:"state"`
	}{state}); err != nil {
		// The status line is already sent; a log is all that is left (§7). The
		// value is a fixed word, so nothing sensitive is lost here.
		a.log.Error("activation status: writing the body failed", "err", err)
	}
}

// activationDetail is the audit payload for this flow.
//
// IT IS A PURPOSE-BUILT STRUCT, NOT A MAP — internal/audit's package doc explains
// why: there is no field here that could carry the invite code or its hash, so no
// later edit adds one by accident, and the §4.7 promise is a property of the type
// rather than of the author's memory. Everything in it is an opaque id, a fixed
// string from this file, or the coarse device label that sessions.device_info
// already stores.
type activationDetail struct {
	InviteID        string `json:"invite_id,omitempty"`
	Outcome         string `json:"outcome"`
	Reason          string `json:"reason,omitempty"`
	SecondDevice    bool   `json:"second_device,omitempty"`
	SessionsRevoked int    `json:"sessions_revoked,omitempty"`
	SessionID       string `json:"session_id,omitempty"`
	// Device is the coarse label ("iPhone Safari"), never a user agent
	// (device.go). It is here because ADR 0005 Y-D's detection signal is "N
	// employees activated from one device", and that report needs the field.
	Device string `json:"device,omitempty"`
	// EmbeddedBrowser is embeddedBrowser's hint (device.go), written on
	// activation.consented only. A pointer so that row says false explicitly
	// rather than by omission, while every other activation row keeps its shape.
	EmbeddedBrowser *bool `json:"embedded_browser,omitempty"`
	// TagUID and LocationID name the plaque whose tap completed (or failed to
	// complete) the activation (ADR 0026). The uid is not a secret — the chip
	// prints it in the address bar — and it is only written for a plaque of the
	// SAME tenant as the row.
	TagUID     string `json:"tag_uid,omitempty"`
	LocationID string `json:"location_id,omitempty"`
	// Client is "app" on a row the native app's activation wrote (M16-07); empty for the
	// browser's, so every row written before the app existed reads the same.
	Client string `json:"client,omitempty"`
	// AppDevicesRevoked is how many of the person's app devices an activation revoked (Q40 (a),
	// 2026-11-14: one "who" credential per person); AppDeviceID the device an app activation
	// created.
	AppDevicesRevoked int    `json:"app_devices_revoked,omitempty"`
	AppDeviceID       string `json:"app_device_id,omitempty"`
	// Proof is what completed the activation when it was not an NFC plaque tap (M16-23):
	// "live_qr" (a venue screen's code; DisplayID names the screen, LocationID its venue) or
	// "manager_approval" (RequestID names the request, ApprovedBy the panel account). Empty for
	// the plaque, so every row written before M16-23 reads the same.
	Proof      string `json:"proof,omitempty"`
	DisplayID  string `json:"display_id,omitempty"`
	RequestID  string `json:"request_id,omitempty"`
	ApprovedBy string `json:"approved_by,omitempty"`
}

// rejectCode is the single exit for every unusable-code outcome: it records the
// attempt where it can, counts it against both windows, and renders the ONE
// generic page.
//
// ictx may be the zero Context (ErrUnknownCode), which is exactly the case that
// cannot be audited — audit_log.tenant_id is NOT NULL and there is no tenant to
// attribute the attempt to (db/queries/audit.sql states this limit at length).
// Those attempts are counted and logged instead. That gap is real and is not
// claimed away.
func (a *Activation) rejectCode(w http.ResponseWriter, r *http.Request, ip string, ictx invite.Context, err error, where string) {
	switch {
	case errors.Is(err, invite.ErrUnknownCode):
		// No tenant: nothing can be written to audit_log, so this charges the
		// UNKNOWN budget, which bounds the log instead. Logged WITHOUT the code
		// and without its hash (§4.7).
		a.anonFail(ip, where, "unknown code")
	default:
		reason, classified := inviteFailureReason(err)
		if !classified {
			// 🔴 AN UNCLASSIFIED FAILURE IS STILL RECORDED, AND IT USED TO BE LOST.
			// This branch is a database or internal failure — NOT an invalid link, so
			// the visitor gets a 500 rather than "your link is bad", which would send
			// them to their manager for a code that fails the same way. What changed
			// (round 5) is that it no longer returns without writing anything: an
			// audit measured that deleting ONE case above dropped a presented
			// credential into here, where there was no audit row, no budget charge and
			// a "server broken" page — a §4.6 record loss produced by a one-line edit.
			//
			// The reason is deliberately not invented from the error's text: err.Error()
			// can quote values (encoding/json does, and net/url does), so what is stored
			// is a fixed word and the detail goes to the process log.
			a.failAttempt(r.Context(), ip, ictx, "unclassified", againstInvite)
			a.log.Error("activation lookup failed", "at", where, "err", err)
			a.renderProblem(w, r, http.StatusInternalServerError, problemServer)
			return
		}
		a.failAttempt(r.Context(), ip, ictx, reason, againstInvite)
	}
	a.renderProblem(w, r, http.StatusBadRequest, problemBadLink)
}

// inviteFailureReasons maps every refusal of SPENDING a link that internal/invite can
// name onto the word audit_log stores for it. (Refusals of MINTING one — M10 EM-7B's
// e-mail route and on-screen fallback — have their words in internal/invite's
// refusalReasons and inviteemail.go's showRefusalReasons; the coverage test holds the
// three tables together.)
//
// 🔴 IT IS A TABLE RATHER THAN A SWITCH BECAUSE A TEST HAS TO BE ABLE TO READ IT.
// The switch that used to be here shipped a new sentinel — ErrCodeCancelled, the one
// migration 00012 exists to make visible — with NO test of any kind: the audited-
// reason table in activate_test.go was a closed list, and a closed list is a change
// detector rather than a net (M5-10's lesson, in the brief). Deleting the case left
// every package green while a presented takeover credential became an unrecorded 500.
//
// TestActivationReasons_CoverEverySentinel now DERIVES the sentinel set by parsing
// internal/invite for `Err… = errors.New(` and requires each one to appear here, so a
// sentinel added without a reason is a red test rather than a silent gap.
//
// ⚠️ ErrUnknownCode IS NOT IN IT, and that absence is the one exception this file
// argues for: it resolves to no tenant, so there is nothing to attribute an audit row
// to (db/queries/audit.sql states the limit). It is handled above and the derivation
// test names it as the single expected omission.
var inviteFailureReasons = map[error]string{
	invite.ErrCodeExpired:    "expired",
	invite.ErrCodeUsed:       "already_used",
	invite.ErrCodeCancelled:  "cancelled",
	invite.ErrNotActivatable: "employee_not_activatable",
	invite.ErrConsentMissing: "consent_missing",
	// M16-52: a password sign-in's code after the person's own "Delete my account".
	invite.ErrSigninRevoked: "app_signin_revoked",
	// M16-07: the app activation's key is already registered; nothing was consumed.
	invite.ErrDeviceKeyTaken: "device_key_taken",
	// M16-23, the manager-approved activation: a screen runs where the person works (the gate);
	// the binding never asked; the approval was gone when the phone collected it.
	invite.ErrScreenAvailable:    "screen_available",
	invite.ErrNoApproval:         "no_approval_request",
	invite.ErrApprovalNotGranted: "approval_not_granted",
}

// inviteFailureReason resolves err against the table with errors.Is, so a wrapped
// sentinel still classifies.
func inviteFailureReason(err error) (string, bool) {
	for sentinel, reason := range inviteFailureReasons {
		if errors.Is(err, sentinel) {
			return reason, true
		}
	}
	return "", false
}

// budgetScope says which rate-limit windows a failure is charged to.
//
// THE DISTINCTION IS THE POINT (audit finding B4). Charging every failure to the
// invitation's window meant a legitimate employee whose submit lacked consent ten
// times (the form had a box to tick until 2026-11-02) got a 429 on THEIR OWN link — the limiter punishing user error instead of
// abuse, and the "a legitimate flow structurally never touches the limit" claim
// was only true for a flawless flow. A slip now costs the (generous, 60-wide) IP
// window and nothing else; an attack signal — a bad form token, a replayed or
// expired code — still costs the invitation.
type budgetScope int

const (
	againstInvite budgetScope = iota // abuse: charge both windows
	againstIPOnly                    // user slip: charge only the wide IP window
)

// failAttempt records one ATTRIBUTABLE failure: audit row, the window the scope
// names, one log line without secrets.
//
// It charges the INVITE budget, not a per-IP one. That is what bounds audit_log:
// the rows this path writes all name a tenant and an invitation, so the
// invitation is the right meter — and metering them per IP was what let an
// anonymous flood starve a legitimate activation (ratelimit.go).
func (a *Activation) failAttempt(ctx context.Context, ip string, ictx invite.Context, reason string, scope budgetScope) {
	if scope == againstInvite && ictx.InviteID != uuid.Nil {
		a.chargeInvite(ctx, ictx.InviteID.String())
	}
	if ictx.TenantID == uuid.Nil {
		return
	}
	a.record(ctx, audit.Event{
		TenantID: ictx.TenantID,
		Action:   ActionActivationFailed,
		Target:   ictx.EmployeeID.String(),
		Detail: activationDetail{
			InviteID: nonNil(ictx.InviteID),
			Outcome:  "rejected",
			Reason:   reason,
		},
	})
	a.log.Info("activation attempt rejected", "reason", reason, "ip", ip,
		"employee_id", ictx.EmployeeID, "invite_id", nonNil(ictx.InviteID))
}

// inviteHoldKey and inviteHold carry the invitation budget's reservation (backlog T90) from
// overInviteBudget, where the request is admitted, to the failure that keeps it (chargeInvite). The
// request's context is the carrier because the failures are reached through many helpers that all
// take ctx and none of which takes the reservation.
type inviteHoldKey struct{}

type inviteHold struct {
	// invite is the invitation id the reservation was charged under.
	invite string
	res    *httpx.Reservation
}

// holdInviteBudget gives the request a place for that reservation. The four entry points that run
// overInviteBudget call it first and defer the returned settle, which gives the unit back unless a
// failure kept it: a request that did not fail costs the invitation nothing, as before.
func holdInviteBudget(r *http.Request) (*http.Request, func()) {
	h := &inviteHold{}
	return r.WithContext(context.WithValue(r.Context(), inviteHoldKey{}, h)), func() { h.res.Refund() }
}

// chargeInvite counts one failure against the invitation key: it keeps the request's reservation for
// that invitation, or charges when there is none to keep (a second failure in one request, a caller
// with no hold) -- each failure is still exactly one unit.
func (a *Activation) chargeInvite(ctx context.Context, key string) {
	var res *httpx.Reservation
	if h, ok := ctx.Value(inviteHoldKey{}).(*inviteHold); ok && h.invite == key {
		res = h.res
	}
	keepOrCharge(a.inviteLimiter, res, key)
}

// overInviteBudget is the per-invitation gate. It reports true (and has already
// answered the request) when this invitation has burned through its window.
//
// IT IS RESERVED BEFORE THE FAILURE IS COUNTED, so exactly inviteFailureLimit
// failures are answered normally and the next one is refused — rather than the
// limit-th request being the one that trips, which is the off-by-one this shape
// avoids.
//
// 🔴 ONE LOCKED STEP, SETTLED LATER (backlog T90). It used to be Allowed here and Charge in the
// failure, two locked steps with the request's work between them: simultaneous requests against one
// invitation all read Allowed, wrote more than inviteFailureLimit activation.failed rows, and the
// charge that crossed the line could be an admitted caller's -- then the rate_limited row was never
// written. Now the unit is reserved here (httpx.Limiter.Reserve), kept by the failure (chargeInvite)
// and given back when the request did not fail (holdInviteBudget's settle); the single rate_limited
// row is Reserve's `first`, a flag on the window, so a refund cannot make it twice.
//
// A zero InviteID means the code resolved to nothing: there is no invitation to
// budget, and such attempts are bounded by the per-IP window alone (ratelimit.go
// explains why that is sound only because the code is 256 bits).
func (a *Activation) overInviteBudget(w http.ResponseWriter, r *http.Request, ip string, ictx invite.Context) bool {
	if !a.inviteBudgetSpent(r, ip, ictx) {
		return false
	}
	a.renderProblem(w, r, http.StatusTooManyRequests, problemTooMany)
	return true
}

// inviteBudgetSpent is overInviteBudget without the answer: the reservation, the once-per-window
// row and log line, and true when the invitation is over its window. The browser's wizard renders
// its page on true; the native app's /app/v1/activate/* routes (M16-07) answer JSON -- ONE budget
// per invitation whichever client presents it.
func (a *Activation) inviteBudgetSpent(r *http.Request, ip string, ictx invite.Context) bool {
	if ictx.InviteID == uuid.Nil {
		return false
	}
	key := ictx.InviteID.String()
	res, within, first, _ := a.inviteLimiter.Reserve(key)
	if within {
		if h, ok := r.Context().Value(inviteHoldKey{}).(*inviteHold); ok && h.res == nil {
			h.invite, h.res = key, res
		} else {
			// Nowhere to hold it (an entry point without holdInviteBudget): the check alone, as Allowed
			// was -- the unit goes back at once and the failure, if any, charges.
			res.Refund()
		}
		return false
	}
	// THE REFUSAL ITSELF IS CHARGED, AND THE ROW IS WRITTEN ONCE. An audit found
	// that this branch wrote a row per request and charged nothing: 400 POSTs
	// against one dead invitation produced 390 x 429 AND 400 audit rows, from a
	// client holding nothing but a spent link. audit_log is append-only at the
	// DATABASE level — measured: even tappa_owner gets "append-only table
	// audit_log: DELETE is forbidden" — so those rows are PERMANENT, and the trail
	// §4.6 exists to protect becomes the thing being filled with noise.
	//
	// first is true exactly once per window (Reserve charged this refusal), so the
	// trail records THAT this invitation was throttled without recording every
	// request that hit the wall. The count keeps climbing, so the window still
	// expires normally.
	if first {
		a.record(r.Context(), audit.Event{
			TenantID: ictx.TenantID,
			Action:   ActionActivationLimited,
			Target:   ictx.EmployeeID.String(),
			Detail: activationDetail{
				InviteID: key,
				Outcome:  "rate_limited",
				Reason:   "too many failed attempts against this invitation",
			},
		})
		a.log.Warn("activation rate limited", "scope", "invite", "invite_id", key, "ip", ip)
	}
	return true
}

// flooded is the entry gate on every handler: the flood ceiling, charged on every
// request. It reports true (and has already answered) when this address is over.
//
// IT WRITES NO AUDIT ROW, and that is a stated limit rather than an oversight:
// the check runs before the code is resolved, so no tenant is known, and
// resolving one first would defeat the only purpose of a pre-database shield.
// The trail for a flooded caller exists at the process log level, and the log
// line itself is written once per window so the shield cannot be turned into an
// unbounded disk writer.
//
// ⚠️ THIS IS THE ONE BUDGET THAT CAN REFUSE A VALID ACTIVATION. It takes
// floodLimit requests from the same address in the window, and behind a reverse
// proxy "the same address" is everyone (clientIP; M5-03 owns the fix).
func (a *Activation) flooded(w http.ResponseWriter, r *http.Request, ip, where string) bool {
	if !a.floodSpent(ip, where) {
		return false
	}
	a.renderProblem(w, r, http.StatusTooManyRequests, problemTooMany)
	return true
}

// floodSpent is flooded without the answer: it charges the address and reports true when it is
// over the ceiling (logging that once per window). The app's activation routes share this
// ceiling with the wizard -- one address, one budget (M16-07).
func (a *Activation) floodSpent(ip, where string) bool {
	n := a.floodLimiter.Charge(ip)
	if n <= floodLimit {
		return false
	}
	if a.floodLimiter.FirstOverLimit(n) {
		a.log.Warn("activation flood ceiling reached", "ip", ip, "at", where,
			"limit", floodLimit, "period", floodPeriod.String())
	}
	return true
}

// anonFail records an UNATTRIBUTABLE refusal — one with no tenant, so no
// audit_log row is possible (db/queries/audit.sql states why no "system tenant"
// is invented). It charges the unknown budget, which bounds the PROCESS LOG:
// past the limit the branch answers identically and stops writing lines, after
// one final line saying it has.
//
// It gates nothing. That is deliberate and is the fix for the lockout an audit
// measured: an unknown-code flood must not be able to refuse a request that
// carries a real invitation.
func (a *Activation) anonFail(ip, where, reason string) {
	n := a.unknownLimiter.Charge(ip)
	switch {
	case n <= unknownLimit:
		a.log.Info("activation attempt refused", "reason", reason, "at", where, "ip", ip)
	case a.unknownLimiter.FirstOverLimit(n):
		a.log.Warn("activation: further unattributable refusals from this address will not be logged this window",
			"ip", ip, "at", where, "limit", unknownLimit, "period", unknownPeriod.String())
	}
}

// record writes an audit event and never lets its failure change the outcome of
// the request — but never swallows it either (§7): a trail that cannot be written
// is an ERROR-level event, because it means §4.6 is not being kept.
func (a *Activation) record(ctx context.Context, e audit.Event) {
	ctx, cancel := audit.Detached(ctx) // T284 (a): the client leaving does not take the row with it
	defer cancel()
	if _, err := a.audit.Record(ctx, e); err != nil {
		a.log.Error(audit.EventWriteFailed, "action", e.Action, "err", err)
	}
}

func nonNil(id uuid.UUID) string {
	if id == uuid.Nil {
		return ""
	}
	return id.String()
}

// formState is the transient, per-render half of the activation form: what went
// wrong last time and whose session is in the way.
type formState struct {
	// step is the wizard screen to render (wizardStep).
	step           int
	consentMissing bool
	switchMissing  bool
	// switchConfirmed keeps a confirmed switch checked when the form comes back
	// for an unrelated reason, so the employee does not have to tick it twice.
	switchConfirmed bool
	heldBy          *heldSession
}

func (a *Activation) renderForm(w http.ResponseWriter, r *http.Request, status int, ictx invite.Context, st activationState, fs formState) {
	v := pages.ActivateView{
		EmployeeName:    ictx.FullName,
		EmployerName:    ictx.TenantName,
		LocationName:    ictx.LocationName,
		WiFiSSID:        ictx.WiFiSSID,
		SecondDevice:    ictx.SecondDevice(),
		ConsentMissing:  fs.consentMissing,
		SwitchMissing:   fs.switchMissing,
		SwitchConfirmed: fs.switchConfirmed,
		Step:            fs.step,
		StatusURL:       ActivationStatusPath,
		// CSRFToken is rendered ON PURPOSE — it is the synchronizer token, not a
		// secret in the §4.7 sense. The invite code, which IS one, is not here.
		CSRFToken: st.csrf,
	}
	if fs.heldBy != nil {
		v.HeldByName = fs.heldBy.FullName
		v.HeldByEmployer = fs.heldBy.TenantName
	}
	// The brand is the INVITATION's business -- the one this wizard sets the phone up
	// for -- never the business of a session already on the phone (M10 WL-13). Its logo
	// comes through the wizard's own route: there is no session yet.
	if v.Step == pages.ActivateStepTap && st.pending() {
		v.ApprovalOffered = a.approvalOffered(r.Context(), ictx)
	}
	look := a.lookFor(r.Context(), ictx.TenantID, wizardLogo)
	a.render(w, r, status, pages.Activate(v, look), look.Logo().Drawn())
}

// heldSession is who this phone currently belongs to, as far as its session
// cookie says.
type heldSession struct {
	// TenantID is the session's business: "already set up" is drawn in its brand
	// (M10 WL-13).
	TenantID   uuid.UUID
	EmployeeID uuid.UUID
	FullName   string
	TenantName string
}

// heldBy resolves the session cookie on the request, if any.
//
// A REVOKED session counts as NOT HELD. That is right here and would be wrong on
// the tap path: §5 rows 3 and 4 differ because a tap must leave a record, and
// session.Verify's API TRAP is about exactly that. Nothing is recorded on this
// page, so a dead session is simply not evidence of anybody.
//
// A DATABASE FAILURE IS NOT "not held" — it is "I do not know", and this
// function says so by returning an error. An earlier version collapsed the two
// and an audit measured the consequence: with the session lookup failing, Submit
// skipped the 409 and issued a session, i.e. the takeover protection switched
// itself off exactly when the system was already unwell. Failing CLOSED costs a
// legitimate activation a "try again" during an outage; failing open costs
// somebody their shift.
func (a *Activation) heldBy(r *http.Request) (*heldSession, error) {
	tok, err := a.cookies.Read(r)
	if err != nil {
		return nil, nil // no cookie at all: nobody holds this phone
	}
	res, err := a.sessions.Verify(r.Context(), tok)
	if err != nil {
		if errors.Is(err, session.ErrNoSession) || errors.Is(err, session.ErrRevoked) {
			// An unknown or revoked session is not evidence of anybody. That is
			// right HERE and would be wrong on the tap path, where §5 rows 3 and 4
			// differ because a tap must leave a record; nothing is recorded here.
			return nil, nil
		}
		return nil, fmt.Errorf("handler: reading the phone's current session: %w", err)
	}
	held := &heldSession{TenantID: res.TenantID, EmployeeID: res.EmployeeID, FullName: "another employee"}
	ictx, err := a.invites.ActivationContext(r.Context(), res.TenantID, res.EmployeeID)
	if err != nil {
		// The CONFLICT is already established — we know a different employee holds
		// this phone — so the failure to NAME them is not a reason to let the
		// takeover through. Keep the conflict, use a neutral label, be loud.
		a.log.Error("activation: naming the phone's current holder failed", "err", err)
		return held, nil
	}
	held.FullName = ictx.FullName
	held.TenantName = ictx.TenantName
	return held, nil
}

// heldByOther returns the current session holder only when it is SOMEONE ELSE.
// Re-activating the same employee on the same phone is not a conflict. An error
// means the answer is unknown and the caller must fail closed.
func (a *Activation) heldByOther(r *http.Request, offered uuid.UUID) (*heldSession, error) {
	held, err := a.heldBy(r)
	if err != nil {
		return nil, err
	}
	if held == nil || held.EmployeeID == offered {
		return nil, nil
	}
	return held, nil
}

// recordConflict writes the trail for a refused takeover. The row names only
// ids: the OTHER tenant must not learn who this phone belonged to, so the held
// employee's name and employer stay out of it (they are shown to the person
// holding the phone, who already knows).
//
// IT CHARGES THE INVITE WINDOW, for the reason overInviteBudget spells out: an
// audit measured 500 cross-site GETs producing 500 permanent audit rows and ZERO
// counted failures. A blocked takeover is a failure, and an unbounded writer into
// an append-only table is a denial-of-service against the trail itself. Once the
// window trips, overInviteBudget answers the next request and writes nothing.
//
// The invitation is the meter rather than the address because these rows all name
// one — metering them per IP is what let an anonymous flood starve a legitimate
// activation from the same address (ratelimit.go).
func (a *Activation) recordConflict(ctx context.Context, ip string, ictx invite.Context, reason string) {
	_ = ip // the address is logged by the caller; the METER is the invitation
	if ictx.TenantID == uuid.Nil {
		return
	}
	if ictx.InviteID != uuid.Nil {
		a.chargeInvite(ctx, ictx.InviteID.String())
	}
	a.record(ctx, audit.Event{
		TenantID: ictx.TenantID,
		Action:   ActionActivationBlocked,
		Target:   ictx.EmployeeID.String(),
		Detail: activationDetail{
			InviteID: nonNil(ictx.InviteID),
			Outcome:  "blocked",
			Reason:   reason,
		},
	})
}

// crossSite reports whether the browser said this navigation came from another
// site.
//
// LIMIT, and it is why this is measure 3 of 3 rather than the defence:
// Sec-Fetch-Site is absent on older browsers and on anything that is not a
// browser, and an ABSENT header is read as same-site here — fail-open, because
// reading it as cross-site would break every activation from a browser that does
// not send it. The synchronizer token and the session check do not depend on any
// header.
// The comparison is CASE-INSENSITIVE. The header's grammar is lowercase, but so
// is a URL scheme, and M5-01 already shipped a bug where `HTTPS://` slipped past
// a case-sensitive prefix test and bought a weaker cookie. Measured before the
// fix: "Cross-Site" and "CROSS-SITE" both planted the cookie that "cross-site"
// refused.
func crossSite(r *http.Request) bool {
	switch strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site"))) {
	case "cross-site", "cross-origin":
		return true
	default:
		return false
	}
}

// sameOrigin checks the Origin header against this deployment's own.
//
// Origin IS sent by every current browser on a cross-origin POST, which makes
// this a real check for form submissions (unlike Sec-Fetch-Site, which older
// browsers omit entirely). The `strict` argument decides what an ABSENT header
// means: Continue refuses it, Submit allows it and leans on the synchronizer
// token instead. Both positions are stated at their call sites.
//
// SAME-SITE AND CROSS-SITE ARE REFUSED ON EVERY BRANCH, strict=false included
// (GATE-1, K-37, ADR 0028 §11), for the reason adminlogin.go gives: `strict` decides
// what an absent header means, and a browser that says same-site or cross-site has
// not sent an absent one.
//
// A malformed configured BaseURL cannot reach this comparison through config.Load (backlog T5), and
// from a Config that skipped Load it matches no Origin (originOf).
func (a *Activation) sameOrigin(r *http.Request, strict bool) bool {
	switch strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site"))) {
	case "same-site", "cross-site":
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" || origin == "null" {
		if !strict {
			return true
		}
		// Fall back to the fetch metadata when there is no Origin at all.
		// Case-sensitive on purpose: a non-canonical "Same-Origin" fails closed (GATE-1 grid).
		switch r.Header.Get("Sec-Fetch-Site") {
		case "same-origin":
			return true
		default:
			return false
		}
	}
	return strings.EqualFold(strings.TrimRight(origin, "/"), strings.TrimRight(a.baseURL, "/"))
}

// renderProblem draws a failure screen in Taptime's own look. pages.Problem takes no
// brand, so none can reach it: a business's look is known only from a USABLE
// invitation, and a failure screen in its colours would tell a live link from a dead
// one (§4.7; M10 WL-13). No failure screen draws an image.
func (a *Activation) renderProblem(w http.ResponseWriter, r *http.Request, status int, v pages.ProblemView) {
	a.render(w, r, status, pages.Problem(v), false)
}

// render writes one component with the headers every screen in this flow needs.
//
// Cache-Control: no-store on ALL of them, including the failure pages. These
// responses are personal (a name, an employer, a venue) and they are reached
// from a credential-bearing URL; a shared phone's back button must not resurrect
// them from a cache, and no intermediary should keep a copy.
//
// THE CONTENT SECURITY POLICY IS NOW SET HERE TOO (ADR 0026). tap.go's tapCSP note
// deferred extending it to this flow "as its own task"; the wizard rewrite is that
// task. The pages already have the shape it wants — one stylesheet, one script of
// our own, self-hosted fonts, forms that post to this origin, no inline anything —
// plus one fetch to /activate/status, which is what connect-src 'self' is for.
// frame-ancestors 'none' matters here for the same reason as on the tap page: the
// consent form is a single button worth clickjacking.
//
// drawsLogo is THIS response's answer to "does c draw the business's logo" (M10 WL-13),
// and it widens the policy by img-src 'self' only then (activationCSPFor) -- the tap
// screen's rule (tap.go, render). Each call site states it: the branded screens pass
// their header's Logo().Drawn(), the failure screens and the confirmation false.
func (a *Activation) render(w http.ResponseWriter, r *http.Request, status int, c templ.Component, drawsLogo bool) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", activationCSPFor(drawsLogo))
	w.WriteHeader(status)
	if err := c.Render(devToolsContext(r.Context(), a.devTools), w); err != nil {
		// The status line is already on the wire, so there is nothing to send but
		// a log line. Never swallowed (§7).
		a.log.Error("rendering the activation page failed", "err", err)
	}
}

// redirect answers 303 See Other. 303 rather than 302 on purpose: it tells the
// browser to follow with GET, which is what turns the POST into a plain page load
// and makes a refresh harmless.
func (a *Activation) redirect(w http.ResponseWriter, r *http.Request, to string) {
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// activationCSP is tapCSP plus connect-src 'self' for the waiting screen's poll.
const activationCSP = tapCSP + "; connect-src 'self'"

// activationCSPFor is the policy an activation response is sent with: activationCSP,
// plus img-src 'self' when that response draws the business's logo (M10 WL-13; the
// tapCSPFor shape, brandlogo.go's logoImagePolicy). With false it is activationCSP byte
// for byte, which is what every screen of a business with no logo -- and every failure
// screen -- is sent with (TestUnbrandedScreens_AreByteIdenticalToTheGolden).
func activationCSPFor(hasLogo bool) string { return logoImagePolicy(activationCSP, hasLogo) }

// noOrigin is what originOf returns for a base with no origin. It is not the empty string: the
// checks trim '/' from both sides, so an empty base would match `Origin: /`. A NUL is what no request
// can carry, because net/http refuses a header value with a control character before any handler.
const noOrigin = "\x00"

// originOf reduces a configured base URL to its scheme://host origin, which is
// the form an Origin header takes. config.Load leaves a trailing slash as the only thing to
// reduce (it refuses a path, backlog T5).
//
// The branch for a base without a scheme and a host is dead in production, because config.Load
// refuses such a value at startup (validBaseURL, backlog T5). It stays because every same-origin
// check in this package reads this result and a Config can be built without Load; it fails closed,
// where it used to return the malformed base for the checks to compare against
// (TestOriginOf_AMalformedBaseMatchesNoOrigin).
func originOf(base string) string {
	u, err := url.Parse(base)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return noOrigin
	}
	return u.Scheme + "://" + u.Host
}

// clientIP is the rate-limiter key for this flow.
//
// M5-03 CLOSED THE HAND-OFF THIS FUNCTION USED TO CARRY. It read r.RemoteAddr
// and nothing else, which behind the planned reverse proxy meant ONE key for
// every caller on earth: the flood ceiling — the single budget that can refuse a
// VALID activation — was global, so an outsider could spend it and keep every
// venue from activating until the window rolled, and the unknown budget's log
// suppression was global with it.
//
// It now asks httpx.ClientIP, the one authority on the client address. That
// resolver honours X-Forwarded-For ONLY across hops inside cfg.TrustedProxies
// and walks the chain from the right, so a caller still cannot pick its own
// bucket — which was always the reason not to read the header naively. The key
// is httpx.RateKey's, so an IPv6 caller is metered by /64 rather than by an
// address it can change at will.
//
// WHAT REMAINS, stated rather than claimed away: an address is still shared by
// everyone behind one NAT, so a hostile device on a venue's own wifi can spend
// that venue's ceiling. No address-keyed budget can do better; the other two
// budgets exist because of it.
func clientIP(r *http.Request) string {
	return httpx.RateKey(httpx.ClientIP(r))
}
