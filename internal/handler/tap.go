package handler

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"reflect"
	"strings"
	"time"

	"github.com/a-h/templ"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/domain/tap"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/httpx"
	"github.com/atknatk/tappa/internal/session"
	"github.com/atknatk/tappa/internal/sun"
	"github.com/atknatk/tappa/web/templates/layout"
	"github.com/atknatk/tappa/web/templates/pages"
)

// Tap serves GET /t — the screen a wall plaque opens (M5-04).
//
// IT IS THE ONE SCREEN THE PRODUCT IS ABOUT, and CLAUDE.md §9 calls it sacred:
// one screen, one button, zero learning. No menu, no tabs, no settings, nothing
// to read but a name and a venue. Anything anyone wants to add here is a
// question for the product owner first.
//
// WHAT THIS ENDPOINT DOES NOT DO, and both absences are load-bearing:
//
//   - IT WRITES NO `transactions` ROW. Not for a dead tag, not for a bad CMAC,
//     not for a session-less visitor. §5 row 3 forbids a record for the
//     session-less case specifically, and for the rest the reason is simpler:
//     nothing has been decided yet. A person who opens this page has not
//     clocked in — they have looked at a button.
//   - IT DOES NOT ADVANCE THE CHIP'S COUNTER. That is the M5-04 card's central
//     requirement and the reason internal/sun grew a second entry point: an
//     employee who opens the page and walks away must not spend a counter value
//     that their real tap needs. See sun.PreviewWithoutReplayProtection, whose
//     name is as unfriendly as it is on purpose.
//
// 🔴 WHICH MEANS THE REPLAY GUARD IS ENTIRELY M5-05'S TO RUN. A page that has
// pre-checked the CMAC has established half of SUN validity (tapcontext.go
// states the contract in full); the other half — the strict, atomic advance of
// tags.last_ctr — happens on POST /api/checkin or it does not happen at all.
//
// ⚠️ ONE EXCEPTION, AND IT IS NOT THIS HANDLER'S CODE (ADR 0026): a browser holding
// a CONSENTED activation hands the whole GET to Activation.CompleteByTap, which
// runs the full sun.Verify — atomic advance included — because the activating tap
// has no button after it. That tap writes no `transactions` row either.
//
// ORDER OF CHECKS, and why identity comes before the tag:
//
//	· parse the SUN URL     pure, no state, and a malformed URL is not a tap.
//	· identity              §5 row 3: no session -> activation page, no record.
//	· SUN pre-check         resolve the tag, verify the CMAC, advance NOTHING.
//	· display facts         name + venue, inside the SESSION's tenant.
//	· mint the context      what the POST will be allowed to act on.
//
// Identity before the tag is deliberate. It costs nothing (the middleware
// already resolved it) and it closes an oracle: with the tag looked up first,
// an anonymous caller could tell "unknown plaque" apart from "activation
// page" and enumerate which uids exist. Since a session-less visitor can do
// nothing with any answer about a tag, there is no reason to give them one.
type Tap struct {
	sun       tapPreviewer
	directory tapDirectory
	sessions  sessionVerifier
	checkins  checkinRecorder
	// claims offers the result screen's claim card and takes its answer (ADR 0032 Faz C,
	// M15-17; claim.go). Required: without it the card could never be drawn or sent.
	claims tapClaims
	// activation completes a CONSENTED activation on its first NFC tap (ADR
	// 0026). It is the Activation handler, reached through the narrow interface
	// below: the advancing SUN verify it needs lives THERE, so this handler's
	// own vocabulary still holds only the non-advancing preview.
	activation tapActivation
	cookies    session.Cookies
	contexts   tapContexts
	// claimContexts signs the claim card's context under its own key and label
	// (claimcontext.go): a tap context does not verify as one, nor the other way round.
	claimContexts claimContexts
	limiter       *httpx.TapLimiter
	// devTools marks renders for the DEV-ONLY simulate-tap strip; false unless
	// cmd/tappa calls EnableDevTools on a DevToolsEnabled deployment.
	devTools bool
	// baseURL is this deployment's own origin, for the Origin check on the POST
	// (checkin.go). Reduced to scheme://host at construction, the way an Origin
	// header is written, so a BaseURL's trailing slash still compares.
	baseURL string
	// brandWait bounds the confirmation screen's brand read: resultBrandWait
	// (checkin.go), a field so a test can shorten it.
	brandWait time.Duration
	// claimWait bounds the result screen's claim-card read: resultClaimWait (claim.go), a
	// field so a test can shorten it.
	claimWait time.Duration
	// live is GET /q, the live QR tap page (M16-21, ADR 0045 §2.5): the screens' token keys
	// and the context-less screen resolver. nil while TAPPA_LIVE_QR_KEY is unset -- /q is
	// then not mounted (404) -- set by ServeLiveQR (cmd/tappa's openLiveQR, the one place
	// that reads the key, so the screen page and the tap page are on or off together).
	live *liveQRTap
	// hours is the browser's My hours (M16-32, myhours.go): nil until ServeMyHours, and GET /me/hours
	// then answers 404.
	hours myHoursReader
	// signedOut is T59 (a)'s trail of a signed-out phone's tap (M16-52, tapsignedout.go): nil until
	// ServeSignedOutPhones, and the revoked branch is then the WARN alone.
	signedOut *signedOutPhones
	log       *slog.Logger
}

// ⚠️ THE AUDIT RECORDER IS NOT A FIELD ON Tap, and that is not an oversight:
// nothing the tap page itself decides writes to audit_log. The ONE thing on this path
// that must leave a trail is a REFUSED tap, and the refusal happens in the
// middleware, above the handler — so the recorder is handed to TapLimiter at
// construction and lives there. See NewTap. The single exception is T59 (a)'s
// tap.signed_out_phone (M16-52): its recorder is signedOut's own, set by
// ServeSignedOutPhones, and it writes only in a business the staff password sign-in
// is open to.

// Consumer-side interfaces (§7): the narrow slice of each dependency this
// screen needs, declared here so a producer cannot widen what the HTTP layer
// may do and so the handler is testable against fakes.
type (
	// tapPreviewer is the NON-ADVANCING half of internal/sun. The interface
	// mentions only that method, so a Tap handler CANNOT reach sun.Verify even
	// by accident — advancing the counter is not in its vocabulary.
	tapPreviewer interface {
		PreviewWithoutReplayProtection(ctx context.Context, p sun.Params) (sun.Preview, error)
	}
	// predict, on both page reads, is the plaque-and-channel half of the prediction's gate
	// (predictionAllowed, ADR 0032 §B.2): the directory reads the person's day only when it is
	// set, and answers the rest of the gate -- the person active, the switch on -- itself.
	tapDirectory interface {
		TapPage(ctx context.Context, tenantID, employeeID, locationID uuid.UUID, predict bool) (tenant.TapPageFacts, error)
		// PeerTapPage is the page's facts for a plaque of a PEER business of the session's
		// (M11 API-1b, ADR 0027 §5/§10, K-1c): the peer's venue and brand, read through
		// holding_tap_site on the session's context, and the peer business (uuid.Nil: not
		// a peer) -- an id to compare, never to render.
		PeerTapPage(ctx context.Context, tenantID, employeeID uuid.UUID, uid string, predict bool) (tenant.TapPageFacts, uuid.UUID, error)
		// ResultBrand is the confirmation screen's half of the business's brand: its
		// logo and name, never its accent (user decision D-C; checkin.go).
		ResultBrand(ctx context.Context, tenantID uuid.UUID) (tenant.PageBrand, error)
	}
	sessionVerifier interface {
		Verify(ctx context.Context, t session.Token) (session.Resolved, error)
	}
	// tapActivation is the slice of the activation flow the tap page needs.
	tapActivation interface {
		Pending(r *http.Request) bool
		CompleteByTap(w http.ResponseWriter, r *http.Request, p sun.Params)
		// CompleteByLiveQR is the activating SCAN (M16-23): GET /q's twin of CompleteByTap.
		CompleteByLiveQR(w http.ResponseWriter, r *http.Request, open liveQROpener)
		HolderDeactivated(ctx context.Context, tenantID, employeeID uuid.UUID) (bool, error)
		// PendingTenant is the business of the pending invitation (K-35): the tap page
		// asks it only for a live session in front of another business's plaque.
		PendingTenant(r *http.Request) (uuid.UUID, bool)
	}
)

// NewTap wires the screen. Every dependency is required: a nil one cannot fail
// safely on a path whose failure mode is a missing hour on a payslip.
func NewTap(preview tapPreviewer, dir tapDirectory, sess sessionVerifier, checkins checkinRecorder, claims tapClaims, activation tapActivation, rec auditRecorder, cfg *config.Config, log *slog.Logger) (*Tap, error) {
	switch {
	case preview == nil:
		return nil, errors.New("handler: nil sun previewer")
	case isNil(activation):
		// REQUIRED: without it a consented activation can never complete, and
		// every tap from such a phone would bounce to the waiting screen forever
		// (ADR 0026). A boot error, not a silent loop.
		return nil, errors.New("handler: nil activation flow")
	case dir == nil:
		return nil, errors.New("handler: nil directory")
	case sess == nil:
		return nil, errors.New("handler: nil session manager")
	case isNil(checkins):
		// REQUIRED for the same reason the recorder is: this is the production
		// path, and the ONE thing POST /api/checkin exists to do is write an
		// attendance record. A nil here would not degrade the endpoint, it would
		// delete it — and it would do so at the first tap, as a panic, rather than
		// at boot. isNil rather than == nil because a TYPED nil in an interface
		// parameter is not nil (the same trap the recorder check documents).
		return nil, errors.New("handler: nil checkin service")
	case isNil(claims):
		// REQUIRED (M15-17): the result screen's card and POST /api/claim both need it, and
		// a nil one would be found at the first card, as a panic, rather than at boot.
		return nil, errors.New("handler: nil claim service")
	case isNil(rec):
		// REQUIRED, not optional. httpx.TapLimiter accepts a nil recorder
		// because it must be constructible before a database is (tests, a future
		// read-only surface) — but THIS constructor is the production path, and
		// a nil here would silently delete half of an ACCEPTED M5-03 criterion:
		// "a refused tap whose session resolved leaves one audit_log row per
		// window". An audit measured the first version of this file doing
		// exactly that (285 served, 15 refused, audit_log unchanged at 4145),
		// so the omission is now a startup error rather than a quiet gap.
		//
		// isNil, not `rec == nil`: a TYPED nil — (*audit.Recorder)(nil) handed to
		// an interface parameter — is a non-nil interface holding a nil pointer,
		// so the plain comparison lets it through and the failure resurfaces at
		// the first refusal as a panic instead of at boot. Unreachable in
		// production today (audit.New never returns a nil recorder without an
		// error, and main stops on the error), which is exactly why the earlier
		// version of this check survived review while claiming more than it did.
		return nil, errors.New("handler: nil audit recorder")
	case cfg == nil:
		return nil, errors.New("handler: nil config")
	}
	if log == nil {
		log = slog.Default()
	}
	ctxs, err := newTapContexts(cfg)
	if err != nil {
		return nil, err
	}
	claimCtxs, err := newClaimContexts(cfg)
	if err != nil {
		return nil, err
	}
	t := &Tap{
		sun:           preview,
		directory:     dir,
		sessions:      sess,
		checkins:      checkins,
		claims:        claims,
		activation:    activation,
		cookies:       session.NewCookies(cfg),
		contexts:      ctxs,
		claimContexts: claimCtxs,
		baseURL:       originOf(cfg.BaseURL),
		brandWait:     resultBrandWait,
		claimWait:     resultClaimWait,
		log:           log,
	}
	t.limiter = httpx.NewTapLimiter(httpx.TapLimitParams{
		Log: log,
		// 🔴 THE HALF THAT WAS MISSING. TapLimiter's own documentation states the
		// mounting contract as NewTapLimiter(TapLimitParams{Audit: rec, Log: log})
		// and promises that a refusal with a resolved session writes one
		// audit_log row per window; the M5-03 card carries that as an accepted
		// criterion. M5-03 shipped the CAPABILITY and handed the MOUNTING here
		// (state.md hand-off 1), and the first version of this file mounted it
		// without the recorder — so the criterion was true of the middleware and
		// false of the product. Measured after wiring: N refusals against one
		// resolved session produce exactly ONE row (FirstOverLimit), and a
		// refusal with no session produces none, because audit_log.tenant_id is
		// NOT NULL and no "system tenant" is invented (db/queries/audit.sql).
		Audit: rec,
		// The abuse shield answers with the brand's own page rather than the
		// plain text httpx falls back to. state.md carried this as a hand-off
		// from M5-03: "the 429 body is plain text — a branded page is
		// tappa-brand's work and belongs with the screen it sits beside", and
		// this is that screen. The renderer is INJECTED rather than imported by
		// internal/httpx, so the middleware layer still does not depend on
		// templates.
		Refused: t.renderTooManyRequests,
	})
	return t, nil
}

// Mount registers GET /t behind the tap middleware, IN THE ORDER TapLimiter's
// documentation fixes as a contract (state.md hand-off 1 to M5-04/M5-05):
//
//	ByAddress  -> Identify -> BySession
//
// The order is not cosmetic. ByAddress must run BEFORE any database work, since
// a shield that has already made a query has shed nothing; BySession must run
// AFTER Identify, because there is no session to meter until one is resolved —
// and mounting it before Identify is now a LOUD failure (500 + an error log)
// rather than a silent unmetered pass, which is what an audit measured the last
// version doing 100 times out of 100.
//
// ⚠️ RESIDUAL, INHERITED AND NOT FIXED HERE (state.md hand-off 2). If a hostile
// device spends a venue's shared address budget, that venue's LEGITIMATE taps
// get 429 — and a 429 from the shield produces neither a `transactions` row nor
// a `flag`, because the request never reaches the decision engine. That is a
// real tension with §4.6, it was bounded rather than resolved in M5-03, and
// mounting the shield here does not change it either way. What would resolve it
// is a shared store plus per-venue keying (M8).
//
// POST /api/checkin IS MOUNTED HERE, in the same group and behind the same
// limiter INSTANCE — which is the point rather than a convenience. A tap costs
// two requests (the page, then the button), and metering them against separate
// budgets would mean neither budget describes a tap. It also means the shield the
// M5-03 audit measured is the one both endpoints get, rather than a second one
// somebody wired up later with different arguments.
// TapPath is the route a plaque's NDEF record opens.
//
// 🔴 IT BECAME A CONSTANT IN M8-05 FAZ B2c-2b, FOR THE REASON adminLoginPath BECAME
// ONE: a second surface started depending on it. The encode relay burns
// TAPPA_BASE_URL + this path into a PHYSICAL PLAQUE (ADR 0017 §5.1 step 5), and a
// plaque whose URL no longer matches the router is not a redirect somebody fixes —
// it is a plaque swap in the field. The route and the thing written to the chip are
// now the same string at compile time.
const TapPath = "/t"

// PlaqueTapBase is the URL a plaque carries before its query: the configured
// TAPPA_BASE_URL without a trailing slash, then TapPath. It is the ONE place that
// joins the two. cmd/tappa calls it once and hands the result both to the encode relay
// (what the chip's NDEF template is built from) and to the panel (what the plaque
// drawing's QR code is built from, M12-12), so the chip and the drawing cannot name two
// hosts or two routes.
func PlaqueTapBase(baseURL string) string {
	return strings.TrimRight(baseURL, "/") + TapPath
}

func (t *Tap) Mount(r chi.Router) {
	r.Group(func(r chi.Router) {
		r.Use(t.chain()...)
		r.Get(TapPath, t.Page)
		// GET /q, the live QR tap page (M16-21): the same chain and limiter instance as GET /t
		// -- a live QR scan is a tap and its button is the same POST /api/checkin -- mounted
		// only while the live QR screens are on (ServeLiveQR).
		if t.live != nil {
			r.Get(LiveQRPath, t.LivePage)
		}
		// GET /me/hours, the browser's My hours (M16-32): the same chain, so the person comes from the
		// tap's session cookie and the page is metered with the tap. Mounted always (the app's routes'
		// rule): until ServeMyHours it answers the router's own 404.
		r.Get(MyHoursPath, t.MyHours)
		r.Post("/api/checkin", t.Checkin)
		// The claim card's answer (M15-17): the same chain, the same limiter instance -- a
		// claim is the tail of a tap, metered with it -- and, like the tap, no suspension
		// gate (ADR 0025, ADR 0032 §C.4).
		r.Post(ClaimPath, t.Claim)
	})
}

// chain is the tap surface's middleware in the order TapLimiter's contract fixes:
// ByAddress -> Identify -> BySession. Mount and the tap logo route (brandlogo.go) both
// take it from here, so the order is written once and the logo request is metered by
// the SAME limiter instance as the page and the button (ADR 0024 §5) rather than by a
// second one built with other arguments.
func (t *Tap) chain() []func(http.Handler) http.Handler {
	return []func(http.Handler) http.Handler{
		t.limiter.ByAddress,
		httpx.Identify(t.cookies, t.sessions),
		t.limiter.BySession,
	}
}

// The failure screens for this endpoint. Package-level constants for the same
// reason the activation flow's are (activate.go): a screen assembled at the
// call site drifts, and two screens that must be indistinguishable stop being
// so the moment somebody adds a helpful detail to one of them.
var (
	tapProblemBadURL = pages.ProblemView{
		Title:   "That link didn't work",
		Message: "This page opens when you hold your phone to the plaque at the door.",
		Hint:    "Try tapping the plaque again.",
	}
	tapProblemUnknownTag = pages.ProblemView{
		Title:   "We don't know that plaque",
		Message: "This plaque isn't set up with Taptime, or it has been replaced.",
		Hint:    "Tell your manager which door you tapped.",
	}
	tapProblemServer = pages.ProblemView{
		Title:   "Something went wrong on our side",
		Message: "Nothing was recorded. This is not your fault and it is not your time.",
		Hint:    "Tap the plaque again in a moment.",
	}
	tapProblemTooMany = pages.ProblemView{
		Title:   "Too many taps from here",
		Message: "We have paused requests from this network for a few minutes.",
		Hint:    "Wait a moment and tap the plaque again. Tell your manager if it keeps happening.",
	}
	// tapProblemStale answers a tap whose signed context did not verify — expired,
	// tampered with, or minted for another phone. The three are DELIBERATELY
	// indistinguishable to the visitor (§4.7: no oracle); the distinction is in
	// the log. The advice is the same in all three cases and it works: touch the
	// plaque again and a fresh context is minted.
	tapProblemStale = pages.ProblemView{
		Title:   "That tap has expired",
		Message: "Nothing was recorded. Tap pages are only good for a few minutes.",
		Hint:    "Hold your phone to the plaque again.",
	}
	// tapProblemForeignTenant answers sys:tenant-mismatch: a real session for one
	// organisation, in front of another organisation's plaque. It names NEITHER
	// organisation — one tenant's venue is not disclosed to another tenant's
	// employee (§4.5) — and it does not send them to activation, because their
	// session is perfectly good.
	tapProblemForeignTenant = pages.ProblemView{
		Title:   "That plaque isn't yours",
		Message: "This plaque belongs to a different employer, so nothing was recorded.",
		Hint:    "Use your own workplace's plaque, or tell your manager.",
	}

	// THE LIVE QR VARIANTS (M16-23 §9 (b), M16-21's follow-up): the same refusals on GET /q and on
	// the press of a page GET /q drew, in words that fit a screen's code -- the person scanned, they
	// did not tap. Titles and messages stay the plaque versions' where they say nothing about the
	// plaque; only what to DO changes. The two apps carry the same sentences (TapCopy, strings.xml).
	tapProblemLiveServer = pages.ProblemView{
		Title:   tapProblemServer.Title,
		Message: tapProblemServer.Message,
		Hint:    "Scan the code on the screen again in a moment.",
	}
	tapProblemLiveTooMany = pages.ProblemView{
		Title:   tapProblemTooMany.Title,
		Message: tapProblemTooMany.Message,
		Hint:    "Wait a moment and scan the screen's code again. Tell your manager if it keeps happening.",
	}
	tapProblemLiveStale = pages.ProblemView{
		Title:   tapProblemStale.Title,
		Message: tapProblemStale.Message,
		Hint:    "Scan the code on the screen again.",
	}
	tapProblemLiveForeignTenant = pages.ProblemView{
		Title:   "That screen isn't yours",
		Message: "This screen belongs to a different employer, so nothing was recorded.",
		Hint:    "Use your own workplace's screen, or tell your manager.",
	}
)

// liveOr picks the live QR variant of a refusal when the tap came from a venue screen's code.
func liveOr(live bool, plaque, screen pages.ProblemView) pages.ProblemView {
	if live {
		return screen
	}
	return plaque
}

// Page serves GET /t.
func (t *Tap) Page(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context() // see internal/handler/checkin.go: since round 4 this buys R7/R7b/R7c one extra level of paren depth, not visibility itself.
	// The SUN URL is validated at the HTTP boundary, so the domain layer below
	// only ever sees valid data (§7). sun.Parse never panics on hostile input
	// (FuzzParse) and its error names a parameter and a failure KIND, never a
	// value — safe to log (§4.7).
	p, err := sun.Parse(r.URL.Query())
	if err != nil {
		t.log.InfoContext(ctx, "tap page: unusable url", "err", err)
		t.renderProblem(w, r, http.StatusBadRequest, tapProblemBadURL)
		return
	}

	id := httpx.IdentityOf(r)
	if id.State == httpx.SessionUnresolved {
		// 🔴 THIS IS NOT "NO SESSION", and conflating the two is the trap
		// state.md hand-off 3 names: Identity's ZERO VALUE has Err == nil AND
		// Live() == false, so `if id.Err != nil {500} else if !id.Live()
		// {activate}` would read a middleware that was never mounted — or a
		// database outage — as a genuine session-less tap, and answer an outage
		// with a stream of activation redirects. Unresolved means "nobody
		// looked, or looking failed"; both are conditions under which we do not
		// know who this is, so we say so loudly instead of guessing.
		t.log.ErrorContext(ctx, "tap page: no resolved identity on the request",
			"hint", "mount httpx.Identify in front of GET /t",
			"err", id.Err, "path", r.URL.Path)
		// Retryable: one of the two things this state means is "looking FAILED",
		// which is a database that may be back in a second.
		t.renderRetryableProblem(w, r, http.StatusInternalServerError, tapProblemServer)
		return
	}

	// A CONSENTED ACTIVATION TAKES THE TAP (ADR 0026). A browser that agreed to
	// the notice in the wizard and holds the consent binding completes its
	// activation with this touch — whatever session it carries, because the
	// wizard already made the person confirm replacing another employee's one
	// (Submit, measure 2). No `transactions` row is written on this path; the
	// next tap is an ordinary check-in. A planted cookie has no binding and is not
	// pending, so it falls through to the branches below.
	//
	// ONLY A TAP THAT CAN ACTIVATE TAKES OVER A LIVE SESSION (audit R6, user
	// decision): a QR scan carries no proof of a touch and can never complete an
	// activation, so for somebody who already has a working session it stays an
	// ordinary check-in rather than becoming a stream of activation refusals.
	// Without a live session a QR tap still reaches CompleteByTap, which tells the
	// person to hold the phone to the plaque.
	//
	// AND NOT OVER A DEACTIVATED EMPLOYEE'S LIVE SESSION (audit round 2, security
	// LOW 2): that session is kept alive on purpose so the attempt reaches §5 row 4
	// and is RECORDED with a security alert (ADR 0010). Handing the tap to the
	// activation flow instead would let a deactivated person's touch end as an
	// activation refusal that no manager is alerted to. Asked only in the rare
	// pending-plus-live case, so ordinary taps pay nothing for it.
	if t.activation.Pending(r) && (p.HasSUN() || id.State != httpx.SessionLive) {
		if id.State == httpx.SessionLive {
			deactivated, err := t.activation.HolderDeactivated(ctx, id.Session.TenantID, id.Session.EmployeeID)
			if err != nil {
				t.log.ErrorContext(ctx, "tap page: reading the session holder's status failed", "err", err)
				t.renderRetryableProblem(w, r, http.StatusInternalServerError, tapProblemServer)
				return
			}
			if !deactivated && !t.peerTapInstead(ctx, r, p, id) {
				t.activation.CompleteByTap(w, r, p)
				return
			}
			// fall through: the ordinary page -- whose POST records row 4 for a
			// deactivated holder, or (K-35) records a holding tap on a peer's plaque
		} else {
			t.activation.CompleteByTap(w, r, p)
			return
		}
	}

	switch id.State {
	case httpx.SessionAbsent, httpx.SessionRevoked:
		// §5 ROW 3: no session, or an invalid one -> the activation page, and NO
		// RECORD. This redirect is the wiring M5-02 could not do (it built the
		// destination and said so); it is done here.
		//
		// A REVOKED session belongs on this branch and a DEACTIVATED EMPLOYEE
		// does NOT — the distinction session.Verify's API trap is about. A
		// revoked session means this phone was signed out (a stolen handset, a
		// second device), so there is genuinely no session and row 3 applies. A
		// deactivated employee still holds a LIVE session on purpose (M5-01:
		// deactivation deliberately does not revoke, so that the attempt reaches
		// row 4 and gets RECORDED) — they fall through to the page, press the
		// button, and sys:employee-deactivated writes the rejected attempt.
		// Turning either of those into the other would lose a record (§4.6).
		if id.State == httpx.SessionRevoked {
			// A SIGNED-OUT PHONE TOUCHED A PLAQUE (T59 security review, DÜŞÜK-1): still no
			// record, no audit row and no counter spent, but no longer no trace. Three keys and
			// nothing else -- no plaque uid, no GPS, no cookie, no hash (§7).
			t.log.WarnContext(ctx, "tap page: a signed-out phone tapped",
				"tenant_id", id.Session.TenantID, "employee_id", id.Session.EmployeeID, "channel", string(p.Channel))
			// T59 (a), M16-52: in a business the staff password sign-in is open to, one audit row too.
			t.signedOutPhone(ctx, p, id)
		}
		t.redirectToActivation(w, r)
		return

	case httpx.SessionLive:
		// fall through

	default:
		// A SessionState this file does not know cannot be reasoned about, so it
		// is not guessed at. Unreachable today; the branch exists so that adding
		// a state does not silently pick a behaviour.
		t.log.ErrorContext(ctx, "tap page: unknown session state", "state", int(id.State))
		// NO retry: this is a code path that does not exist yet being taken, which
		// re-fetching reproduces exactly. Offering a button here would be the fake
		// affordance renderRetryableProblem's comment refuses.
		t.renderProblem(w, r, http.StatusInternalServerError, tapProblemServer)
		return
	}

	// SUN PRE-CHECK. This resolves the tag, checks the chip's MAC against the
	// tag's key, and ADVANCES NOTHING (M5-04's central requirement). It cannot
	// tell a fresh touch from a replay and does not pretend to; POST /api/checkin
	// runs the atomic advance.
	pv, err := t.sun.PreviewWithoutReplayProtection(r.Context(), p)
	if err != nil {
		if errors.Is(err, sun.ErrUnknownTag) {
			// A uid that matches no tag carries no tenant and no location, so
			// there is nothing to render a page around and nothing to record
			// against (internal/sun states the same reasoning where the sentinel
			// is defined). It is also a security-relevant event — somebody is
			// holding a URL that names a plaque we do not have — so it is
			// logged, with the uid, which is not a secret: the chip prints it in
			// the address bar.
			t.log.WarnContext(ctx, "tap page: unknown plaque", "tag_uid", p.UID, "employee_id", id.EmployeeID())
			t.renderProblem(w, r, http.StatusNotFound, tapProblemUnknownTag)
			return
		}
		t.log.ErrorContext(ctx, "tap page: sun pre-check failed", "tag_uid", p.UID, "err", err)
		// Retry offered on a MIXED error class — an outage and a corrupt key ref
		// arrive here identically (internal/sun/preview.go). Stated at
		// renderRetryableProblem rather than claimed away.
		t.renderRetryableProblem(w, r, http.StatusInternalServerError, tapProblemServer)
		return
	}

	// THE PAGE RENDERS EVEN WHEN THE PRE-CHECK SAYS NO — for a retired or lost
	// plaque (§5 row 1) and for a CMAC that did not verify (§5 row 2). That
	// looks wrong for about ten seconds and then it is the only thing §4.6
	// allows: every one of those outcomes is a `reject` that MUST BE RECORDED,
	// the record is written by POST /api/checkin, and a page that refused to
	// render would mean the button is never pressed and the rejected attempt
	// leaves no trace at all. So the outcome travels in the signed context, the
	// person presses one button, and the decision engine says no in writing.
	// (The only case that cannot work this way is an unknown uid above, which
	// has no tenant to record against.)

	// 🔴 THE PLAQUE'S WALL IS NULLABLE AND IS FLATTENED HERE, ONCE, WITH A NAME.
	// sun.Preview.Location is a *uuid.UUID because migration 00013 made tags.location_id
	// nullable and the driver reports a SQL NULL as uuid.Nil without an error
	// (db.ResolvedTag.LocationID carries the measurement). uuid.Nil is exactly what
	// TapPage already treats as ErrForeignLocation — "render without a venue name" —
	// so a plaque still in its box takes the path a plaque belonging to another
	// tenant takes: the page renders, the button is pressed, and the POST RECORDS the
	// refusal (§4.6) instead of the page silently dropping it.
	wall := tappedWallOf(pv)
	predict := predictionAllowed(p, pv)
	facts, err := t.directory.TapPage(r.Context(), id.Session.TenantID, id.Session.EmployeeID, wall, predict)
	if errors.Is(err, tenant.ErrForeignLocation) && pv.TenantID != id.Session.TenantID {
		// A PEER'S PLAQUE (M11 API-1b; ADR 0027 §5, §10; K-1c): another business of the
		// session's holding. holding_tap_site answers on the session's context, and the
		// page then names the peer's venue and draws the peer's brand -- the plaque is
		// theirs. Not a peer: the ordinary foreign-plaque page below, and the POST's
		// sys:tenant-mismatch refuses it.
		peerFacts, site, perr := t.directory.PeerTapPage(r.Context(), id.Session.TenantID, id.Session.EmployeeID, p.UID, predict)
		switch {
		case perr != nil && !errors.Is(perr, tenant.ErrBrandUnread):
			err = perr
		case site != uuid.Nil:
			facts, err = peerFacts, perr
		}
	}
	// look is the business's brand as this page draws it (M10 WL-9). It stays the
	// zero value -- Taptime's own screen -- unless the directory answered without an
	// error, so the two cases below that keep the page also keep it unbranded no
	// matter what facts.Brand holds. direction follows the same rule (M15-12): the
	// direction-neutral "Tap" unless the directory answered without an error.
	var (
		look      layout.Brand
		direction pages.TapDirection
	)
	switch {
	case errors.Is(err, tenant.ErrForeignLocation):
		// The plaque belongs to another tenant. The page renders WITHOUT a venue
		// name — one tenant's venue is not shown to another tenant's employee —
		// and the tap proceeds to the POST, where sys:tenant-mismatch is the
		// authority once M5-05 feeds it both tenants (hand-off N5). Refusing
		// here would decide it, and would decide it without a record.
		//
		// AND WITHOUT A BRAND (ADR 0023 §2, the mismatch rule): either business's
		// logo or colour would be the wrong one in front of this plaque.
		t.log.WarnContext(ctx, "tap page: plaque belongs to another tenant",
			"tag_uid", p.UID, "employee_id", id.EmployeeID(),
			"session_tenant_id", id.TenantID(), "tag_tenant_id", pv.TenantID)
	case errors.Is(err, tenant.ErrBrandUnread):
		// The greeting and the venue were read; the brand was not. §4.6: the page
		// renders with Taptime's look and the failure is loud in the log (ADR 0024
		// §7) -- including a logo row only partly described, which is a read error
		// and not "no logo" (ADR 0024's WL-6 hand-off).
		t.log.ErrorContext(ctx, "tap page: reading the business's brand failed; drawing Taptime's",
			"tenant_id", id.TenantID(), "employee_id", id.EmployeeID(), "err", err)
	case err != nil:
		t.log.ErrorContext(ctx, "tap page: loading the employee failed", "employee_id", id.EmployeeID(), "err", err)
		t.renderRetryableProblem(w, r, http.StatusInternalServerError, tapProblemServer)
		return
	default:
		if facts.Brand.AccentRefused {
			// The panel chrome's rule (panelbrand.go), from the same read-side gate:
			// the palette moved after the accent was saved, the screen draws no accent
			// -- the theme route would 404 it -- and keeps the logo.
			t.log.WarnContext(ctx, "tap page: the stored accent does not pass the legibility gate today; the screen draws no accent",
				"tenant_id", id.TenantID())
		}
		look = tapBrandOf(facts.Brand)
		if facts.PredictionErr != nil {
			// §4.6: a prediction never costs the page. The button is the
			// direction-neutral "Tap" and the engine decides at POST time.
			t.log.ErrorContext(ctx, "tap page: reading the predicted direction failed; the button says Tap",
				"tenant_id", id.TenantID(), "employee_id", id.EmployeeID(), "err", facts.PredictionErr)
		}
		direction = tapDirectionOf(facts.Prediction)
	}

	signed, err := t.contexts.mint(tapContext{
		UID:     p.UID,
		Ctr:     p.Ctr,
		Channel: p.Channel,
		// Half of SUN validity; the atomic advance at POST time is the other
		// half (tapcontext.go carries the full contract).
		CMACVerified: pv.CMACValid,
		// Carried, never compared: the tag half of the N5 hand-off.
		TagTenantID: pv.TenantID,
		LocationID:  wall,
	}, id.Session.ID)
	if err != nil {
		t.log.ErrorContext(ctx, "tap page: minting the tap context failed", "tag_uid", p.UID, "err", err)
		// NO retry: mint fails on exactly two DETERMINISTIC conditions (an
		// unconfigured signing key, a nil session id — tapcontext.go), and a second
		// fetch changes neither. Same reasoning as the unknown-session-state branch.
		t.renderProblem(w, r, http.StatusInternalServerError, tapProblemServer)
		return
	}

	t.render(w, r, http.StatusOK, pages.Tap(pages.TapView{
		EmployeeName: facts.EmployeeName,
		LocationName: facts.LocationName,
		TapContext:   signed,
		Direction:    direction,
		QR:           p.Channel == sun.ChannelQR,
	}, look), look.Logo().Drawn())
}

// predictionAllowed is the plaque-and-channel half of the prediction's gate (ADR 0032 §B.2;
// security lens G-O3, F-1; K5). The page renders for a plaque that is out of service and for a
// CMAC that did not verify -- the refusal's RECORD is written by the POST (§4.6) -- but the
// prediction says whether this person is at work right now, so it is shown only for:
//
//	an NFC URL whose CMAC verified, or
//	a QR URL (K5: a QR has no CMAC to verify -- internal/sun's preview reports none for it;
//	  this function is reached only after PreviewWithoutReplayProtection answered without an
//	  error, which is the QR half of the gate),
//
// on a plaque whose status is active. The other half -- the person active, the business-day
// switch on at the server's clock -- is the directory's (tenant.TapPageFacts.Prediction), where
// the switch is the ONE gate the decision also asks (Directory.DayCutoff -> SwitchedDayCutoff).
//
// NO COUNTER IS COMPARED, AND NONE CAN BE (ADR 0032 §B.2): sun.Preview carries none on purpose
// (§4.4's TOCTOU), so a saved NFC URL shows its holder a prediction -- an accepted risk, as is a
// photographed QR with a stolen session cookie (security lens v4 O-3): what it shows is the
// session holder's own state, and the cookie can already tap.
func predictionAllowed(p sun.Params, pv sun.Preview) bool {
	if pv.TagStatus != string(tap.TagActive) {
		return false
	}
	switch p.Channel {
	case sun.ChannelNFC:
		return pv.CMACValid
	case sun.ChannelQR:
		return true
	default:
		return false
	}
}

// tapDirectionOf is what the button says for the directory's prediction: the direction only
// when there is a prediction WITH a business day. A prediction without one (a zone the server
// cannot load) is the engine's "no business day", in which the decision drops a request (ADR
// 0032 §B.5; tap.resolveDirection), so the screen offers none either -- the M15-10 lens's
// hand-off: a "Not right?" the engine would ignore is a promise the record does not keep.
func tapDirectionOf(pr *tap.Prediction) pages.TapDirection {
	if pr == nil || pr.BusinessDayStart == nil {
		return pages.TapUndirected
	}
	switch pr.Direction {
	case tap.TypeIn:
		return pages.TapClockIn
	case tap.TypeOut:
		return pages.TapClockOut
	default:
		return pages.TapUndirected
	}
}

// tapBrandOf maps the domain's brand onto the tap screen's two slots: the logo
// (digest, stored box, the business's name as alt) and the accent's theme stylesheet
// -- layout.ThemeOf, the panel shell's mechanism (M10 WL-8), from the colour the read
// side has passed through brand.Check. layout refuses a logo of any other shape and
// draws nothing for it.
func tapBrandOf(b tenant.PageBrand) layout.Brand {
	var theme layout.Theme
	if b.HasAccent {
		theme = layout.ThemeOf(b.Accent)
	}
	return layout.TapBrand(logoOf(b), theme)
}

// logoOf is the logo half of a page brand, for either screen. A peer business's logo (M11
// API-1b) is drawn from the tap route's peer form, which asks holding_logo for the plaque's
// business.
func logoOf(b tenant.PageBrand) layout.Logo {
	if !b.HasLogo {
		return layout.Logo{}
	}
	if b.PeerTag != "" {
		return layout.PeerTapLogo(b.PeerTag, b.Logo.SHA256, b.Logo.Width, b.Logo.Height, b.Name)
	}
	return layout.TapLogo(b.Logo.SHA256, b.Logo.Width, b.Logo.Height, b.Name)
}

// peerTapInstead is K-35 (ADR 0027 §5): a browser holding a CONSENTED activation and a LIVE
// session, in front of a plaque of another business, taps as the HOLDING tap it is -- not as an
// activation -- when that business is a peer of the session's and is NOT the invitation's
// business. The invitation's own plaque still completes the activation (K-1b, ADR 0026 is
// unchanged), and every other plaque goes to the activation flow as before.
//
// It reads the invitation's business (no write, no budget) and the plaque through
// holding_tap_site on the session's context -- which answers only for a PEER's plaque and names
// its business -- and nothing else: no preview, no context minted (ADR 0026's activating tap
// still runs neither). Any failure answers false: the activation flow then runs and gives its
// own answer.
func (t *Tap) peerTapInstead(ctx context.Context, r *http.Request, p sun.Params, id httpx.Identity) bool {
	if !p.HasSUN() {
		return false
	}
	_, site, err := t.directory.PeerTapPage(ctx, id.Session.TenantID, id.Session.EmployeeID, p.UID, false)
	if err != nil && !errors.Is(err, tenant.ErrBrandUnread) {
		t.log.ErrorContext(ctx, "tap page: reading a peer's plaque for a pending activation failed", "tag_uid", p.UID, "err", err)
		return false
	}
	if site == uuid.Nil {
		return false // the session's own plaque, or not a peer's: the activation flow answers
	}
	invited, ok := t.activation.PendingTenant(r)
	return ok && site != invited
}

// EnableDevTools turns on the DEV-ONLY simulate-tap strip on the result page
// (ADR 0026). A no-op unless DevToolsEnabled(cfg). Call it before serving.
func (t *Tap) EnableDevTools(cfg *config.Config) { t.devTools = DevToolsEnabled(cfg) }

// tappedWallOf is where the plaque's nullable wall becomes a plain id for this
// page, and it is a named function rather than two dereferences so the answer to
// "what does the page do with a plaque that has no wall" lives in one place.
//
// 🔴 uuid.Nil IS THE ANSWER ON PURPOSE, AND IT IS NOT A HOLE. tenant.TapPage
// already returns ErrForeignLocation for it — a case that has its own test
// (TestTapPage_NilLocationIsForeignNotAnError) — so the page renders WITHOUT a
// venue name and the tap proceeds to the POST, where the decision engine refuses
// it at §5 row 1 and WRITES the refusal. Refusing to render here would decide the
// tap on the page, and decide it without a record (§4.6).
func tappedWallOf(pv sun.Preview) uuid.UUID {
	if pv.Location == nil {
		return uuid.Nil
	}
	return *pv.Location
}

// tapCSP is the content policy for this screen.
//
// DEFENCE IN DEPTH, NOT A FIX. A security audit went looking for an injection
// vector here and did not find one — templ escapes every interpolated value and
// a live XSS attempt came back escaped — so this closes nothing that is
// currently open. It is cheap because the page already has the shape a strict
// policy wants: one external stylesheet, one external script, self-hosted
// fonts, no inline anything.
//
//	default-src 'none'     nothing loads unless named below
//	script-src / style-src / font-src 'self'
//	                       our own origin only; there is no CDN to allow
//	form-action 'self'     a browser that honours the policy will not let the
//	                       one button be repointed at another host
//	base-uri 'none'        a <base> tag cannot re-root the relative asset paths
//	frame-ancestors 'none' THE ONE WITH A CONCRETE THREAT BEHIND IT: this page's
//	                       whole content is a single large button that records
//	                       attendance, which is the ideal thing to frame
//	                       invisibly under someone else's page and have them
//	                       click. Refusing to be framed removes that outright.
//
// SCOPE: this header is set on THIS package's tap responses. Since ADR 0026 the
// activation screens carry it too, plus connect-src 'self' for the waiting
// screen's poll (activationCSP, activate.go), and since M10 WL-13 img-src 'self' on an
// activation screen that draws the business's logo (activationCSPFor).
const tapCSP = "default-src 'none'; script-src 'self'; style-src 'self'; font-src 'self'; " +
	"form-action 'self'; base-uri 'none'; frame-ancestors 'none'"

// tapCSPFor is the policy a tap response is sent with: tapCSP, plus img-src 'self' when
// that response draws the business's logo (ADR 0023 §4, ADR 0024 §5; brandlogo.go's
// logoImagePolicy). It is a function of the RESPONSE rather than a third constant for
// landingCSPFor's reason (marketing.go): a directive named for an image the page does
// not load turns the next addition into a silent inheritance.
//
// render takes each response's own answer (M10 WL-9): the tap and result screens pass
// their logo's Drawn -- the same predicate the header draws the <img> from -- and the
// failure screens pass false. The screens share render, so the policy is decided per
// render and not per surface.
func tapCSPFor(hasLogo bool) string { return logoImagePolicy(tapCSP, hasLogo) }

// isNil reports whether v is nil OR a nil pointer wrapped in a non-nil
// interface. See the audit recorder check in NewTap for why the distinction
// matters at a constructor boundary.
func isNil(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Ptr, reflect.Interface, reflect.Map, reflect.Slice, reflect.Func, reflect.Chan:
		return rv.IsNil()
	default:
		return false
	}
}

// redirectToActivation sends a session-less tap to the activation flow (§5 row
// 3). It writes NO record, which is what row 3 requires, and it is a 303 so the
// browser follows with GET.
//
// ⚠️ WHAT THIS REDIRECT WALKS INTO, evaluated rather than waved past
// (state.md hand-off 4, and internal/handler/cookies.go names M5-04 by name).
// M5-02's third measure is CONDITIONAL: on a phone with NO session, a
// cross-site GET can still plant a `tappa_activation` cookie, and /activate
// renders whatever that cookie holds. So a phone carrying a planted cookie that
// taps a plaque lands on a STRANGER'S activation form.
//
// MEASURED, not assumed: that is not a new capability. Planting the cookie
// already requires the victim to follow the attacker's link, and that same
// navigation ALREADY answers 303 to /activate and renders the form
// immediately — so the attacker never needed a plaque to show it. What this
// redirect changes is WHEN the form can appear (later, in a context where the
// person expects a Tappa screen), not WHETHER it can. The mitigation is the one
// M5-02 shipped: the form names the employer and the employee directly above
// the button, so the only thing between a planted cookie and a confused tap is
// a person reading a name they do not recognise.
//
// ✅ SINCE ADR 0026 a planted cookie cannot ACTIVATE anything through this page:
// completing an activation on a tap needs the consent binding, which no cross-site
// navigation can plant (Activation.Pending). What remains is the one below.
//
// Deliberately NOT done here: giving the redirect its own one-shot marker so
// /activate could refuse a planted cookie arriving this way. It would mean
// changing how the activation flow decides which cookie to believe — that flow
// is not this task's, its cookie handling took four audit rounds, and a change
// made from the outside is how a defence that was measured stops being the one
// that was measured. It is written down instead, here and on the card.
func (t *Tap) redirectToActivation(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	// ?from=tap lets /activate tell a browser that never ran the wizard to open
	// the link HERE, instead of sending the person to their manager (ADR 0026).
	// A REVOKED session is a different story (audit round 2, C): this phone was
	// signed out, almost always because the account was set up on another one,
	// and "your link still works" would be false — it gets its own landing.
	to := activationFromTap
	if httpx.IdentityOf(r).State == httpx.SessionRevoked {
		to = activationSignedOut
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// activationFromTap is where a session-less tap is sent; activationSignedOut is
// where a tap with a revoked session is sent.
const (
	activationFromTap   = "/activate?from=tap"
	activationSignedOut = "/activate?from=signedout"
)

// renderTooManyRequests is the branded 429 body, handed to httpx.TapLimiter at
// construction. The limiter has already set Retry-After, Cache-Control and
// X-Content-Type-Options; this writes the status and the page.
func (t *Tap) renderTooManyRequests(w http.ResponseWriter, r *http.Request) {
	// GET /q shares the tap surface's limiter (Mount): its refusal says "scan", not "tap".
	t.renderProblem(w, r, http.StatusTooManyRequests, liveOr(r.URL.Path == LiveQRPath, tapProblemTooMany, tapProblemLiveTooMany))
}

// renderProblem draws a failure screen. Taptime's own look on every one of them: no
// business's brand reaches a problem screen (ADR 0023 §2), so none draws a logo.
func (t *Tap) renderProblem(w http.ResponseWriter, r *http.Request, status int, v pages.ProblemView) {
	t.render(w, r, status, pages.Problem(v), false)
}

// renderRetryableProblem is renderProblem plus the M5-06 card's "Try again", and
// it exists as a SEPARATE entry point so that offering a retry is a decision
// somebody made at a call site rather than a default every screen inherits.
//
// 🔴 THE RULE IS NOT "THE FAILURE IS TRANSIENT", BECAUSE THIS HANDLER CANNOT
// KNOW THAT. An earlier version of this comment said it was, and an audit showed
// the classification is not one the code can make: the branch below that answers
// a failed SUN pre-check catches EVERY non-ErrUnknownTag error from
// PreviewWithoutReplayProtection, and that function's own contract
// (internal/sun/preview.go) lists a database outage and a CORRUPT aes_key_ref or
// wrong KEK in the same class. The permanent half is not hypothetical — the
// seeded plaques in this repo carry a key ref that is not KEK-wrapped and answer
// 500 on the NFC path every time (state.md hand-off from M5-05). So the honest
// rule is narrower and is about COST, not about diagnosis:
//
//	OFFER A RETRY ONLY WHERE (a) the address is a GET that writes no record and
//	advances no counter, and (b) the failure is not one this code can PROVE is
//	deterministic. Where a retry can help it costs one request; where it cannot,
//	it costs one wasted press and the instruction underneath still stands.
//
// Which is why two of the FIVE 500 branches on this page do NOT get a link. Five,
// not four: an earlier version of this list counted the branches it had opinions
// about and silently dropped the unknown-session-state one, which is the same
// class of error as a field-count comment that stopped matching its struct — so
// the enumeration below is exhaustive against the five CALL SITES in Page that
// render tapProblemServer. (Stated against call sites rather than "grep returns
// five": an earlier version said that, and then a later edit quoted the pattern
// inside this very comment and made its own count wrong. A sentence that measures
// the file it lives in is a sentence that breaks itself.) TestTapPage_EveryGetServerErrorBranchIsAccountedFor drives FOUR of
// the five; the unknown-session-state branch is not reachable from a test, because
// httpx.Identity's State is written by the middleware from a closed set and the
// context key is unexported, so nothing outside internal/httpx can hand this
// handler a value the switch does not know. That branch is verified by reading.
//
//	tapProblemServer on GET /t        FIVE branches; THREE carry a link. The
//	                                  plaque's own URL, re-fetched. GET /t writes
//	                                  no `transactions` row and advances no
//	                                  `tags.last_ctr` (this file's header states
//	                                  both, and the domain never runs), so the
//	                                  press is free; a database that was down a
//	                                  second ago may well be up. On a corrupt key
//	                                  ref it reproduces the 500 — a wasted press,
//	                                  said here rather than denied.
//	  · identity unresolved           RETRY. Through Mount, Identify is always in
//	                                  front, so in production this state means the
//	                                  lookup FAILED. (The other half — no
//	                                  middleware at all — is a wiring bug only a
//	                                  direct call can produce.)
//	  · unknown session state         NO. A SessionState this file does not know
//	                                  is a code path that does not exist yet being
//	                                  taken; re-fetching reproduces it exactly.
//	  · sun pre-check failed          RETRY, and this is the mixed one above.
//	  · directory read failed         RETRY. Its errors are query errors; the
//	                                  foreign-location case is handled separately
//	                                  and never reaches here.
//	  · mint failed                   NO — provably deterministic: tapcontext.go
//	                                  raises it on exactly two conditions (an
//	                                  unconfigured key, a nil session id), and a
//	                                  second fetch changes neither.
//
// Splitting the sun error class properly is internal/sun's job and a real task;
// it is not something a comment here can do, and pretending otherwise is what
// made an earlier version of this text false.
//
//	tapProblemServer on POST          NO. There is no address to offer: the tap
//	                                  context is single-use and the chip's SUN
//	                                  URL — the only thing that could mint a new
//	                                  one — is not in a POST request. The hint
//	                                  already says the true instruction.
//	tapProblemBadURL                  NO. The URL did not parse; re-fetching it
//	                                  reproduces the same failure exactly.
//	tapProblemUnknownTag              NO. A uid we do not have stays a uid we do
//	                                  not have. The screen sends them to a
//	                                  manager, which is the actionable answer.
//	tapProblemTooMany                 NO, AND THIS ONE IS DELIBERATE RATHER THAN
//	                                  MERELY USELESS: a retry button on a rate
//	                                  limit invites spending the budget the page
//	                                  is asking them to stop spending.
//	tapProblemStale                   NO. A fresh context comes from touching the
//	                                  plaque, not from re-fetching anything we
//	                                  could name.
//	tapProblemForeignTenant           NO. Their session is fine and the plaque is
//	                                  somebody else's; no number of retries makes
//	                                  that a tap.
//
// THE GET GUARD IS STRUCTURAL, not a comment. r.URL.RequestURI() on a POST is
// /api/checkin, and a link to it would be a 405 dressed as help — so a non-GET
// request silently gets the plain page instead. Fail-closed: the worst case is a
// screen that says what to do without a button, which is what the other six do.
func (t *Tap) renderRetryableProblem(w http.ResponseWriter, r *http.Request, status int, v pages.ProblemView) {
	if r.Method == http.MethodGet {
		v.RetryURL = r.URL.RequestURI()
	}
	t.renderProblem(w, r, status, v)
}

// render writes one component with the headers every screen on this path needs.
//
// Cache-Control: no-store on ALL of them, including the failure pages. The tap
// page greets somebody by name and carries a signed context; a shared phone's
// back button must not resurrect either from a cache, and no intermediary
// should keep a copy.
//
// drawsLogo is THIS response's answer to "does c draw the business's logo", and it
// widens the policy by img-src 'self' only then (tapCSPFor).
func (t *Tap) render(w http.ResponseWriter, r *http.Request, status int, c templ.Component, drawsLogo bool) {
	ctx := r.Context() // see internal/handler/checkin.go: since round 4 this buys R7/R7b/R7c one extra level of paren depth, not visibility itself.
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", tapCSPFor(drawsLogo))
	w.WriteHeader(status)
	if err := c.Render(devToolsContext(r.Context(), t.devTools), w); err != nil {
		// The status line is already on the wire, so there is nothing to send
		// but a log line. Never swallowed (§7).
		t.log.ErrorContext(ctx, "rendering the tap page failed", "err", err)
	}
}
