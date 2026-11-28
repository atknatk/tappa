package handler

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/a-h/templ"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/domain/signup"
	"github.com/atknatk/tappa/web"
	"github.com/atknatk/tappa/web/templates/email"
	"github.com/atknatk/tappa/web/templates/layout"
	"github.com/atknatk/tappa/web/templates/pages"
)

// The routes of the sign-up wizard. They are constants because a second surface
// links to them — handler.Marketing's "Start free" button reads signupPath — and
// M7-01 already paid for the version of this that was a string: the landing page's
// "Sign in" link became adminLoginPath for exactly this reason, so a rename cannot
// leave a dead button on the most public URL in the product.
const (
	signupPath        = "/signup"
	signupPlacesPath  = "/signup/places"
	signupAccountPath = "/signup/account"
)

// signupProvisioner is the slice of signup.Provisioner this package needs, declared
// HERE at the consumer (§7). Since M14-17 it takes a CONFIRMED draft's proof
// (adminauth.ClaimProof), never the wizard's form.
type signupProvisioner interface {
	Provision(ctx context.Context, c signup.Claim) (signup.Result, error)
}

// vatChecker is the slice of signup.Checker this package needs (§7).
//
// IT RETURNS NO ERROR, and that is the interface enforcing Q09 rather than merely
// describing it: there is no error value for this handler to propagate, so "VIES was
// down" CANNOT become "your registration failed" through a branch somebody forgets
// to write. internal/domain/signup/vies.go states the same rule from the other side.
type vatChecker interface {
	Check(ctx context.Context, normalisedVAT string) signup.VATStatus
}

// Signup is the PUBLIC sign-up wizard (M7-02) — the flow that turns a stranger into
// a tenant.
//
// 🔴 UNTIL THIS TYPE EXISTED NOBODY COULD REGISTER. M7-01 opened the landing page
// and left its "Start free" button rendering as a sentence, because
// pages.LandingView.SignupHref was "" and a button that answers 404 is worse than
// no button. This is the other half.
//
// 🔴 AND IT IS THE FIRST UNAUTHENTICATED SURFACE IN THIS PRODUCT THAT **WRITES**.
// The activation flow writes, but only for somebody holding a 256-bit invitation
// this business issued; the tap flow writes, but only behind a chip's CMAC. Here
// there is no prior credential of any kind: the only thing between a stranger and
// two permanent rows is what this file does. So its security profile is DERIVED
// rather than copied, and the derivation is:
//
//	Origin        strict on every POST, checked before anything else costs money.
//	synchronizer  a token in an HttpOnly cookie, echoed by every form.
//	signed state  steps cannot be skipped; the VIES verdict cannot be chosen by the
//	              caller (signupstate.go).
//	four budgets  page loads, outbound VIES calls, bcrypt, and CREATED BUSINESSES
//	              are metered separately (signupratelimit.go).
//	bot defence   a honeypot field and a minimum fill time, with the reason a
//	              visible puzzle was rejected written down beside them.
//	no session    this type holds no session codec and issues no cookie a visitor
//	              could be authenticated by. See Done for why the wizard ends at the
//	              sign-in page rather than inside the panel.
//
// WHAT IT DELIBERATELY DOES NOT DO:
//
//   - NOTHING IT ANSWERS DEPENDS ON WHETHER AN EMAIL EXISTS (ADR 0031 §5.10, R18).
//     Since M14-17 the last step DOES resolve the address -- adminauth.SignupClaims.Open
//     asks resolve_identity_by_email which of the two letters the address gets -- and
//     that answer reaches the MAILBOX and nothing else: the response, its status, its
//     body and its time (signupClaimFloor) are the same for a new address and for one
//     that already has a sign-in, and so is every log line. The address's owner, who
//     reads the letter, is the only one told. signInBlocked and its
//     signup.sign_in_unreachable row -- the channel this paragraph used to count -- are
//     retired with the identity path (an address names at most one identity; there is
//     no candidate window to fall outside of).
//
//     The VAT number is treated differently again, and internal/domain/signup says
//     why: it is public data in a public register.
//
//   - IT DOES NOT SIGN ANYBODY IN. See ConfirmSubmit.
type Signup struct {
	provisioner signupProvisioner
	// claims opens, reads and proves registration drafts (M14-17, signupconfirm.go).
	claims signupClaimer
	// delivery is how a link reaches the address; mailer and outbox exist only by e-mail.
	delivery signupDelivery
	mailer   SignupMailSender
	outbox   *signupOutbox
	// confirmBase is the link's page (cfg.BaseURL + signupConfirmPath); mailBase the base the
	// letter renderer holds the link to.
	confirmBase, mailBase string
	// panelCookies reads the panel session of an existing identity's confirmation.
	panelCookies adminauth.Cookies
	// floor is signupClaimFloor; a field so a test can measure the arms without it.
	floor time.Duration
	// vat may be nil: every check then answers "not verified", which is stored as
	// such. It is OPTIONAL rather than required because a deployment with no
	// outbound network must still be able to register a customer — the whole point
	// of Q09's "best effort".
	vat vatChecker

	cookies signupCookies
	state   signupState
	// appView writes the app's view cookie (appview.go) -- presentation only.
	appView appViewCookie
	// baseURL is this deployment's own origin, for the Origin header check.
	baseURL string
	// shareImage is the full URL of the wizard's share image (LP-13), resolved once in
	// NewSignup from the configured origin, the way handler.Marketing resolves its
	// pages' (shareImagesFor). "" draws none.
	shareImage string

	// See signupratelimit.go for what each may refuse.
	floodLimiter   *limiter
	checkLimiter   *limiter
	attemptLimiter *limiter
	createLimiter  *limiter
	confirmLimiter *limiter
	// claimLinkLimiter gates the identity-password branch per registration link (signupClaimLinkLimit).
	claimLinkLimiter *limiter
	// claimIdentityLimiter is the identity-password branch's own per-identity counter
	// (signupClaimIdentityLimit; adminauth keys it per identity, never with the sign-in's key).
	claimIdentityLimiter *limiter

	log *slog.Logger
}

// NewSignup wires the wizard. The provisioner and the claims are required -- a nil one would put a
// button on a screen where pressing it panics, which is the M5-04 shape (a capability delivered,
// tested and DEAD in the wired product because two halves were never assembled). mailer is the
// registration letters' sender: required with TAPPA_RESET_DELIVERY=email, refused without it
// (signupDeliveryFor). With e-mail it starts the letters' one worker; Drain stops it.
func NewSignup(p signupProvisioner, claims signupClaimer, vat vatChecker, mailer SignupMailSender, cfg *config.Config, log *slog.Logger) (*Signup, error) {
	if p == nil {
		return nil, errors.New("handler: nil signup provisioner")
	}
	if claims == nil {
		return nil, errors.New("handler: nil signup claims")
	}
	if cfg == nil {
		return nil, errors.New("handler: nil config")
	}
	st, err := newSignupState(cfg)
	if err != nil {
		return nil, err
	}
	delivery, err := signupDeliveryFor(cfg, mailer)
	if err != nil {
		return nil, err
	}
	if log == nil {
		log = slog.Default()
	}
	base := strings.TrimRight(cfg.BaseURL, "/")
	s := &Signup{
		provisioner:    p,
		claims:         claims,
		delivery:       delivery,
		mailer:         mailer,
		confirmBase:    base + signupConfirmPath,
		mailBase:       cfg.BaseURL,
		panelCookies:   adminauth.NewCookies(cfg),
		floor:          signupClaimFloor,
		vat:            vat,
		cookies:        newSignupCookies(cfg),
		state:          st,
		appView:        newAppViewCookie(cfg.BaseURL),
		baseURL:        originOf(cfg.BaseURL),
		shareImage:     shareImageURL(web.Static(), shareOrigin(cfg.BaseURL), pages.ShareImageFiles.Signup),
		floodLimiter:   newLimiter(signupFloodLimit, signupFloodPeriod),
		checkLimiter:   newLimiter(signupCheckLimit, signupCheckPeriod),
		attemptLimiter: newLimiter(signupAttemptLimit, signupAttemptPeriod),
		createLimiter:  newLimiter(signupCreateLimit, signupCreatePeriod),
		confirmLimiter: newLimiter(signupConfirmLimit, signupConfirmPeriod),
		log:            log,
	}
	s.claimLinkLimiter = newLimiter(signupClaimLinkLimit, signupClaimLinkPeriod)
	s.claimIdentityLimiter = newLimiter(signupClaimIdentityLimit, signupClaimIdentityPeriod)
	if delivery == signupByEmail {
		// The letter must be buildable from TAPPA_BASE_URL, asked once at boot (NewEmailResetChannel's
		// reason): otherwise every draft would be opened and never delivered.
		if _, err := email.RenderSignupVerification(context.Background(), s.confirmBase+"?t=probe",
			email.SignupView{BaseURL: cfg.BaseURL, ValidFor: time.Hour}); err != nil {
			return nil, fmt.Errorf("handler: the registration letter cannot be built from TAPPA_BASE_URL: %w", err)
		}
		s.outbox = newSignupOutbox(signupOutboxSize)
		go s.work()
	}
	return s, nil
}

// Mount registers the routes.
//
// NINE ROUTES, FOUR FORMS, "CHECK YOUR INBOX" AND THE LINK'S PAGE (M14-17). Every POST answers 303 rather
// than rendering, which is the shape adminlogin.go argues for and it matters more
// here: a rendered POST means a refresh RE-SUBMITS, and on the last step that would
// mean a second registration attempt with the same password.
//
// NO HEAD ROUTES, UNLIKE handler.Marketing. That surface answers HEAD because
// crawlers and link checkers reach it; this one must not be crawled at all
// (layout.RobotsPrivate below), so a HEAD here would serve nobody and would widen
// the surface for a flow that writes.
func (s *Signup) Mount(r chi.Router) {
	r.Get(signupPath, s.Business)
	r.Post(signupPath, s.SubmitBusiness)
	r.Get(signupPlacesPath, s.Places)
	r.Post(signupPlacesPath, s.SubmitPlaces)
	r.Get(signupAccountPath, s.Account)
	r.Post(signupAccountPath, s.SubmitAccount)
	r.Get(signupSentPath, s.Sent)
	r.Get(signupConfirmPath, s.Confirm)
	r.Post(signupConfirmPath, s.ConfirmSubmit)
}

// The failure screens. They follow adminlogin.go's shape: ONE view used for several
// internal outcomes, because the distinction belongs in a log and not in a body.
var (
	// 🔴 THE WORDING IS DELIBERATELY CAUSE-FREE, AND IT DID NOT USED TO BE. It said "a
	// half-finished registration is only kept for half an hour, and this one is past
	// that" — and an audit measured a submission 1.118 s old getting this screen,
	// because the bot defence answers with it too. INDISTINGUISHABILITY IS THE RIGHT
	// DECISION (naming the mechanism tells whoever wrote the script what to change);
	// stating a cause the server knows to be false is not, and it is the same defect
	// class as the two blocking findings this task already carries: a sentence
	// declaring something the product does not provide.
	problemSignupRestart = pages.SignupProblemView{
		Title:   "We could not continue that registration",
		Message: "The form was not accepted. Nothing has been created and nothing has been charged.",
		Hint:    "Start again from the beginning — it takes a couple of minutes. A half-finished registration is also dropped after half an hour.",
		Retry:   signupPath,
	}
	problemSignupNoCookie = pages.SignupProblemView{
		Title:   "Your browser didn't keep the form",
		Message: "Taptime needs a cookie to carry your answers from one step to the next, and this browser is not storing one.",
		Hint:    "Allow cookies for this site, or turn off private browsing, then start again.",
		Retry:   signupPath,
	}
	problemSignupTooMany = pages.SignupProblemView{
		Title:   "Too many attempts",
		Message: "We have stopped accepting registrations from this connection for a few minutes.",
		Hint:    "Wait a little and try again. If you are setting up several businesses, they can be registered a few at a time.",
	}
	// problemSignupBusy is the answer when the process-wide password-work gate refused
	// (adminauth.ErrBusy, backlog T86). It is decided before the address is read, so it is the
	// same for every address (R18); nothing was stored.
	problemSignupBusy = pages.SignupProblemView{
		Title:   "Taptime is busy",
		Message: "Too many passwords are being checked right now, so this step was not saved.",
		Hint:    "Go back and try again in a minute.",
	}
	problemSignupServer = pages.SignupProblemView{
		Title:   "Something went wrong on our side",
		Message: "Your business was not created and nothing was saved.",
		Hint:    "Try again in a minute.",
		Retry:   signupPath,
	}
)

// Business serves GET /signup — step one of three.
func (s *Signup) Business(w http.ResponseWriter, r *http.Request) {
	if s.flooded(w, r, "signup_business") || s.closed(w, r) {
		return
	}
	// Read from THIS request, before its cookies are replaced below.
	app := s.appMode(r)
	// A FRESH synchronizer pair on every render of the FIRST step, and only there. It
	// costs 64 bytes of randomness and it means a token left in a shared browser is
	// superseded the moment anybody opens the wizard again. Re-minting it on a LATER
	// step would invalidate the state blob bound to the old one.
	st, err := newSignupLoginState()
	if err != nil {
		// The message says "csrf" rather than the word redline R7 matches inside a
		// log call (activate.go states the same reasoning).
		s.log.Error("signup: minting the csrf value failed", "err", err)
		s.problem(w, r, http.StatusInternalServerError, problemSignupServer)
		return
	}
	s.cookies.setLogin(w, st)
	// Any state from an abandoned attempt is dead the moment a new wizard starts:
	// leaving it would let a stale draft survive into a new registration. The app's
	// wizard gets a NEW state in its place that carries the flag and nothing else
	// (signupAppOnlyStep), so the steps after this one know whose browser they are in.
	if app {
		blob, err := s.state.mint(signupDraft{Step: signupAppOnlyStep, App: true}, st.bind)
		if err != nil {
			s.log.Error("signup: minting the wizard state failed", "err", err)
			s.problem(w, r, http.StatusInternalServerError, problemSignupServer)
			return
		}
		s.cookies.set(w, signupStateCookieName, blob)
		// And the session cookie that keeps the app's view once the wizard's own cookies
		// have run out (appview.go).
		s.appView.set(w)
	} else {
		s.cookies.clear(w, signupStateCookieName)
	}
	s.render(w, r, http.StatusOK, pages.SignupBusiness(pages.SignupBusinessView{
		// The share card is the wizard's first screen only: it is the address a link
		// to sign-up names, and the later steps and the refused re-renders are
		// answers to a form, not pages anybody shares.
		Share:     layout.Share{Description: pages.SignOffLine(foundingFreeMonths), Image: s.shareImage},
		CSRFToken: st.csrf,
		Types:     businessTypeOptions(),
		App:       app,
	}))
}

// SubmitBusiness serves POST /signup.
//
// ORDER OF CHECKS, and why each is where it is:
//
//	flood ceiling  BEFORE anything; the only position a limiter can shed load.
//	Origin         strict. A cross-origin POST here is not merely CSRF — it is a
//	               third-party page starting a registration in somebody's browser.
//	cookie + form + synchronizer   the shared preamble (beginSignupPost).
//	validation     server-side and complete (the card's criterion). The browser's
//	               own validation is convenience only and nothing here trusts it.
//	VIES           LAST, and only for a number that passed the FORMAT check, so
//	               garbage costs no outbound request.
func (s *Signup) SubmitBusiness(w http.ResponseWriter, r *http.Request) {
	if s.flooded(w, r, "signup_business_post") || s.closed(w, r) {
		return
	}
	st, ok := s.beginPost(w, r, "signup_business_post")
	if !ok {
		return
	}

	typed := signup.Business{
		Name:         r.PostFormValue("name"),
		VATNumber:    r.PostFormValue("vat_number"),
		BusinessType: r.PostFormValue("business_type"),
		Structure:    r.PostFormValue("structure"),
	}
	app := s.appMode(r)
	b, errs := signup.ValidateBusiness(typed)
	if errs.Any() {
		s.render(w, r, http.StatusUnprocessableEntity, pages.SignupBusiness(pages.SignupBusinessView{
			CSRFToken: st.csrf,
			Types:     businessTypeOptions(),
			// echoSafe: the refused value goes back into the form so the visitor does
			// not lose their typing, but never carries a byte we just declared
			// unstorable onto the wire.
			Name:         echoSafe(b.Name),
			VATNumber:    echoSafe(b.VATNumber),
			BusinessType: b.BusinessType,
			Structure:    b.Structure,
			Errors:       map[string]string(errs),
			App:          app,
		}))
		return
	}

	b.VAT = s.checkVAT(r, b.VATNumber)

	// A VENUE LIST ALREADY TYPED IS CARRIED FORWARD, AND THE STEP IS RESET TO 1
	// REGARDLESS. Somebody who reaches step three, is told the VAT number is taken
	// and comes back here has already named their venues; making them type them
	// again would be gratuitous. Resetting the step is what keeps that safe: the
	// venue list is re-validated against the (possibly changed) structure when
	// /signup/places is posted again, which is the only route out of here.
	//
	// THE ISSUED STAMP IS CARRIED TOO, so correcting a field does not extend the
	// wizard's overall lifetime — signupTTL bounds the whole registration, not the
	// current step.
	//
	// 🔴 BUT NOT FROM THE APP'S FLAG-ONLY STATE (signupAppOnlyStep). That one was minted
	// when the first PAGE LOADED, and the minimum fill time (signupratelimit.go) reads
	// the stamp: carried forward, it would start the app's clock earlier than every
	// browser's and let a script that waited on the empty form post the rest at machine
	// speed. The stamp is taken from the first POST for everybody ([H54-c]).
	prior, hasPrior := s.priorDraft(r, st)
	next := signupDraft{
		Name:         b.Name,
		VATNumber:    b.VATNumber,
		BusinessType: b.BusinessType,
		Structure:    b.Structure,
		VATCheck:     b.VAT.String(),
		Step:         1,
		App:          app,
	}
	if hasPrior && prior.Step >= 1 {
		next.Venues = prior.Venues
		next.Issued = prior.Issued
	}
	blob, err := s.state.mint(next, st.bind)
	if err != nil {
		s.log.Error("signup: minting the wizard state failed", "err", err)
		s.problem(w, r, http.StatusInternalServerError, problemSignupServer)
		return
	}
	s.cookies.set(w, signupStateCookieName, blob)
	s.redirect(w, signupPlacesPath)
}

// checkVAT asks VIES, best effort (Q09).
//
// THREE WAYS IT ANSWERS "not verified", and none of them stops the registration:
// no checker is wired, this address is over its outbound budget, or the lookup
// itself failed. The distinction is in the log, never in the response, because a
// visitor can do nothing with any of it.
func (s *Signup) checkVAT(r *http.Request, normalisedVAT string) signup.VATStatus {
	if s.vat == nil {
		return signup.VATUnknown
	}
	ip := clientIP(r)
	if n := s.checkLimiter.Charge(ip); n > signupCheckLimit {
		if s.checkLimiter.FirstOverLimit(n) {
			// Once per window: a shield whose own log lines are unbounded is a disk
			// writer (internal/handler/ratelimit.go's rule).
			s.log.Warn("signup: outbound VAT-check budget reached; registrations continue unverified",
				"ip", ip, "limit", signupCheckLimit, "period", signupCheckPeriod.String())
		}
		return signup.VATUnknown
	}
	status := s.vat.Check(r.Context(), normalisedVAT)
	// The VAT NUMBER IS NOT IN THIS LINE. It identifies a business, this request is
	// unauthenticated, and a flood of guesses would otherwise write a list of them
	// into the process log — the same rule adminlogin.go applies to email addresses
	// on its unauthenticated path.
	s.log.Debug("signup: vat check", "result", status.String())
	return status
}

// Places serves GET /signup/places — step two.
func (s *Signup) Places(w http.ResponseWriter, r *http.Request) {
	if s.flooded(w, r, "signup_places") || s.closed(w, r) {
		return
	}
	st, d, ok := s.readState(w, r, 1)
	if !ok {
		return
	}
	s.render(w, r, http.StatusOK, pages.SignupPlaces(s.placesView(st, d, nil, nil)))
}

// SubmitPlaces serves POST /signup/places.
func (s *Signup) SubmitPlaces(w http.ResponseWriter, r *http.Request) {
	if s.flooded(w, r, "signup_places_post") || s.closed(w, r) {
		return
	}
	st, ok := s.beginPost(w, r, "signup_places_post")
	if !ok {
		return
	}
	_, d, ok := s.readState(w, r, 1)
	if !ok {
		return
	}

	// The form posts one `venue` field per row. r.PostForm gives them in document
	// order, which is the order they are created in and the order the done screen
	// prints back.
	//
	// THE SLICE IS BOUNDED BEFORE IT IS COPIED. Without this, a caller posting fifty
	// thousand `venue` fields would make this process allocate fifty thousand strings
	// before the domain's MaxVenues check ran. The domain still applies its own bound
	// — that one protects the WRITE — and this one protects the allocation.
	posted := r.PostForm["venue"]
	if len(posted) > signup.MaxVenues+1 {
		posted = posted[:signup.MaxVenues+1]
	}
	typed := make([]signup.Venue, 0, len(posted))
	for _, n := range posted {
		typed = append(typed, signup.Venue{Name: n})
	}

	venues, errs := signup.ValidateVenues(d.Structure, typed)
	if errs.Any() {
		s.render(w, r, http.StatusUnprocessableEntity,
			pages.SignupPlaces(s.placesView(st, d, venues, errs)))
		return
	}

	names := make([]string, 0, len(venues))
	for _, v := range venues {
		names = append(names, v.Name)
	}
	// THE ISSUED STAMP IS CARRIED FORWARD, NOT REFRESHED. signupstate.go says why:
	// it makes signupTTL a bound on the whole wizard and it is what the minimum fill
	// time reads.
	d.Venues = names
	d.Step = 2
	blob, err := s.state.mint(d, st.bind)
	if err != nil {
		s.log.Error("signup: minting the wizard state failed", "err", err)
		s.problem(w, r, http.StatusInternalServerError, problemSignupServer)
		return
	}
	s.cookies.set(w, signupStateCookieName, blob)
	s.redirect(w, signupAccountPath)
}

// Account serves GET /signup/account — step three.
func (s *Signup) Account(w http.ResponseWriter, r *http.Request) {
	if s.flooded(w, r, "signup_account") || s.closed(w, r) {
		return
	}
	st, d, ok := s.readState(w, r, 2)
	if !ok {
		return
	}
	s.render(w, r, http.StatusOK, pages.SignupAccount(pages.SignupAccountView{
		CSRFToken:     st.csrf,
		BusinessName:  d.Name,
		Venues:        d.Venues,
		HoneypotField: signupHoneypotField,
		App:           d.App,
	}))
}

// SubmitAccount serves POST /signup/account — the request that creates a business.
//
// IT IS THE ONLY EXPENSIVE REQUEST IN THE FLOW: one bcrypt at cost 12 (~380 ms) and
// one write transaction. Everything before it is a form render. That is why the
// attempt budget is checked here and nowhere else, and why the create budget is
// charged only after the transaction commits.
func (s *Signup) SubmitAccount(w http.ResponseWriter, r *http.Request) {
	if s.flooded(w, r, "signup_account_post") || s.closed(w, r) {
		return
	}
	st, ok := s.beginPost(w, r, "signup_account_post")
	if !ok {
		return
	}
	_, d, ok := s.readState(w, r, 2)
	if !ok {
		return
	}

	// THE BUDGET IS RESERVED BEFORE THE ATTEMPT IS COUNTED AND SETTLED WHEN IT IS (backlog T90), so
	// exactly signupAttemptLimit attempts are answered normally and the next one is refused -- rather
	// than the limit-th request being the one that trips. It used to be Allowed here and Charge further
	// down, two locked steps with a bcrypt and a write between them, so simultaneous submits all read
	// Allowed. WHAT COUNTS IS UNCHANGED: the two bot refusals and every submit that reaches the create
	// step keep the unit; a form re-rendered for its own errors, and a submit the create budget
	// refuses, give it back (they were never charged here). adminlogin.go uses the same shape.
	ip := clientIP(r)
	attempt, within, first, _ := s.attemptLimiter.Reserve(ip)
	if !within {
		// The refusal itself is charged: a limiter whose own refusals are free is a
		// cheaper way to reach the thing it protects (ratelimit.go's rule).
		if first {
			s.log.Warn("signup rate limited", "scope", "attempt", "ip", ip,
				"limit", signupAttemptLimit, "period", signupAttemptPeriod.String())
		}
		s.problem(w, r, http.StatusTooManyRequests, problemSignupTooMany)
		return
	}
	// A no-op once the attempt was kept below.
	defer attempt.Refund()

	// THE BOT DEFENCE, BOTH HALVES, BEFORE ANY EXPENSIVE WORK — see
	// signupratelimit.go for what each catches and for the honest limit of both.
	//
	// A REFUSAL LOOKS LIKE AN EXPIRED WIZARD rather than like a detection. Telling an
	// automated caller which mechanism caught it is telling whoever wrote it what to
	// change; the person who somehow triggered it gets a screen that says to start
	// again, which is true and actionable.
	if r.PostFormValue(signupHoneypotField) != "" {
		keepOrCharge(s.attemptLimiter, attempt, ip)
		s.log.Warn("signup refused: the honeypot field was filled in", "ip", ip)
		s.problem(w, r, http.StatusBadRequest, problemSignupRestart)
		return
	}
	if age := s.state.age(d); age.Seconds() < signupMinFillSeconds {
		keepOrCharge(s.attemptLimiter, attempt, ip)
		s.log.Warn("signup refused: the form was completed faster than a person can type",
			"ip", ip, "seconds", age.Seconds(), "minimum", signupMinFillSeconds)
		s.problem(w, r, http.StatusBadRequest, problemSignupRestart)
		return
	}

	typed := signup.Account{
		FullName: r.PostFormValue("full_name"),
		Email:    signup.NewAddress(r.PostFormValue("email")),
		Password: config.NewKey([]byte(r.PostFormValue("password"))),
	}
	account, errs := signup.ValidateAccount(typed)
	if errs.Any() {
		// The form is re-rendered WITHOUT the password: the field comes back empty and
		// the person types it again. A password echoed into a body is a password in
		// the browser's back/forward cache and in "save page".
		s.render(w, r, http.StatusUnprocessableEntity, pages.SignupAccount(pages.SignupAccountView{
			CSRFToken:     st.csrf,
			BusinessName:  d.Name,
			Venues:        d.Venues,
			HoneypotField: signupHoneypotField,
			FullName:      echoSafe(account.FullName),
			Email:         echoSafe(account.Email.Reveal()),
			Errors:        map[string]string(errs),
			App:           d.App,
		}))
		return
	}

	// The create budget is RESERVED before the draft is opened and KEPT only once it is (backlog T90:
	// a reservation instead of Allowed-then-Charge, so simultaneous submits cannot all read "room
	// left" during the bcrypt), so a refused attempt costs no row and a failed one costs no budget.
	// Since M14-17 it counts DRAFTS (ADR 0031 §5.10: signupCreateLimit + the per-recipient cap).
	create, within, first, _ := s.createLimiter.Reserve(ip)
	if !within {
		if first {
			s.log.Warn("signup rate limited", "scope", "create", "ip", ip,
				"limit", signupCreateLimit, "period", signupCreatePeriod.String())
		}
		s.problem(w, r, http.StatusTooManyRequests, problemSignupTooMany)
		return
	}
	// A no-op once the draft was opened and the unit kept.
	defer create.Refund()

	// 🔴 FROM HERE TO THE RESPONSE THE TWO ADDRESSES ARE ONE (R18): a new address and one
	// that already has a sign-in pay the same bcrypt, the same resolver read and the same
	// insert (adminauth.SignupClaims.Open), the letter is chosen in memory and sent by the
	// outbox, and the response waits for the same floor. Nothing below branches on which.
	start := time.Now()
	draft, valid, err := signup.EncodeDraft(signup.Draft{Business: d.business(), Venues: d.venues(), Account: account})
	if err != nil {
		// Unreachable through the wizard (every step validated as it was posted).
		s.log.Error("signup: the registration did not encode", "err", err)
		s.problem(w, r, http.StatusInternalServerError, problemSignupServer)
		return
	}
	grant, err := s.claims.Open(r.Context(), valid.Account.Email.Reveal(), string(account.Password.Reveal()), draft)
	// The attempt counts once the request reached the draft -- unless the work gate refused it, which
	// compared and wrote nothing (backlog T86, the 2026-11-07 audit: ten busy submits spent the attempt
	// budget and the eleventh got 429). Kept here, after the call, so the unit is held while it runs.
	if !errors.Is(err, adminauth.ErrBusy) {
		keepOrCharge(s.attemptLimiter, attempt, ip)
	}
	switch {
	case errors.Is(err, adminauth.ErrBusy):
		// Refused before the address was read (R18 holds) and before anything was written: the create
		// and attempt units go back with the deferred refunds.
		w.Header().Set("Retry-After", "60")
		s.problem(w, r, http.StatusServiceUnavailable, problemSignupBusy)
		return
	case errors.Is(err, pgx.ErrNoRows):
		// The database refused the draft: an address it will not store (the ASCII address rule --
		// the caller's bytes decide this, never server state, so the answer reveals nothing).
		s.render(w, r, http.StatusUnprocessableEntity, pages.SignupAccount(pages.SignupAccountView{
			CSRFToken:     st.csrf,
			BusinessName:  d.Name,
			Venues:        d.Venues,
			HoneypotField: signupHoneypotField,
			FullName:      echoSafe(account.FullName),
			Email:         echoSafe(account.Email.Reveal()),
			Errors:        map[string]string{"email": "We cannot send email to that address. Use one written in plain letters, without accents."},
			App:           d.App,
		}))
		return
	case err != nil:
		s.log.Error("signup: opening the registration draft failed", "err", err)
		s.problem(w, r, http.StatusInternalServerError, problemSignupServer)
		return
	}
	keepOrCharge(s.createLimiter, create, ip)
	// Logged BEFORE the hand-over, so the worker's line can only follow it: the two addresses' logs are
	// the same lines in the same order (CI run 40475667781 measured the race the other order left).
	s.log.Info("signup: a registration draft was opened", "claim_id", grant.ClaimID, "ip", ip)
	link := s.dispatch(r, grant)

	// The "Check your inbox" page is a redirect target (a refresh must not open a second
	// draft). The signed state carries the business name and -- only where the link is
	// shown on screen -- the link; never the address and never which letter.
	sent := signupDraft{
		Name:      d.Name,
		VATNumber: d.VATNumber,
		VATCheck:  d.VATCheck,
		Structure: d.Structure,
		Link:      link,
		Step:      signupDoneStep,
		// A FRESH stamp: from here it measures how long "Check your inbox" stays readable.
		Issued: 0,
		// "Check your inbox" is the app's last page (ADR 0051 §2.6), so it is drawn as one.
		App: d.App,
	}
	blob, err := s.state.mint(sent, st.bind)
	if err != nil {
		s.log.Error("signup: the draft was opened but its page could not be minted", "claim_id", grant.ClaimID, "err", err)
	} else {
		s.cookies.set(w, signupStateCookieName, blob)
	}
	if wait := s.floor - time.Since(start); wait > 0 {
		t := time.NewTimer(wait)
		select {
		case <-t.C:
		case <-r.Context().Done():
			t.Stop()
		}
	}
	s.redirect(w, signupSentPath)
}

// ------------------------------------------------------------------ plumbing --

// priorDraft reads an existing wizard state WITHOUT answering the request on
// failure. It is the one place a missing or unreadable state is not an error: on
// step one there may genuinely not be one yet, and a corrupt one simply means the
// visitor starts from a blank venue list rather than seeing a screen about it.
//
// IT STILL VERIFIES THE SIGNATURE — this calls state.parse, so nothing unsigned can
// influence what is carried forward.
func (s *Signup) priorDraft(r *http.Request, st signupLoginState) (signupDraft, bool) {
	ck, err := r.Cookie(signupStateCookieName)
	if err != nil || ck.Value == "" {
		return signupDraft{}, false
	}
	d, err := s.state.parse(ck.Value, st.bind)
	if err != nil {
		return signupDraft{}, false
	}
	return d, true
}

// beginPost runs the checks every wizard POST shares: Origin, the synchronizer
// cookie, the form, and the token. It returns ok=false having ALREADY answered.
func (s *Signup) beginPost(w http.ResponseWriter, r *http.Request, where string) (signupLoginState, bool) {
	if !s.sameOrigin(r) {
		s.log.Warn("signup refused: not same-origin", "at", where, "ip", clientIP(r))
		s.problem(w, r, http.StatusBadRequest, problemSignupRestart)
		return signupLoginState{}, false
	}
	st, ok := s.cookies.readLogin(r)
	if !ok {
		// No cookie: either the wizard was never opened in this browser, or cookies
		// are blocked. The screen says which to fix. The branch is decided entirely by
		// the caller's own request, so it reveals nothing.
		s.problem(w, r, http.StatusBadRequest, problemSignupNoCookie)
		return signupLoginState{}, false
	}
	// A BOUNDED BODY. ParseForm reads the whole request into memory, and this is an
	// unauthenticated POST — without a limit a single request decides how much this
	// process allocates. 64 KB is far above the largest legitimate submission (a
	// company name, a VAT number, up to MaxVenues venue names and three account
	// fields).
	r.Body = http.MaxBytesReader(w, r.Body, signupMaxFormBytes)
	if err := r.ParseForm(); err != nil {
		s.problem(w, r, http.StatusBadRequest, problemSignupServer)
		return signupLoginState{}, false
	}
	if !st.csrfMatches(r.PostFormValue("csrf")) {
		// An attack signal, not a user slip.
		s.log.Warn("signup refused: csrf mismatch", "at", where, "ip", clientIP(r))
		s.problem(w, r, http.StatusBadRequest, problemSignupRestart)
		return signupLoginState{}, false
	}
	return st, true
}

// signupMaxFormBytes bounds a wizard submission. See beginPost.
const signupMaxFormBytes = 64 << 10

// echoSafe strips the bytes a re-rendered form must not carry back.
//
// 🔴 A 422 USED TO PUT A RAW NUL IN THE RESPONSE. The refused value is echoed into the
// form's value= so the visitor does not lose their typing, and internal/domain/signup
// refuses NUL and invalid UTF-8 precisely because the DATABASE cannot store them — so
// the product was declaring a byte unstorable and then writing it onto the wire. It is
// not XSS (templ escapes, and a browser maps U+0000 to U+FFFD), but it pollutes every
// byte-oriented thing between here and the reader: a WAF, a log shipper, a proxy that
// treats NUL as a terminator.
//
// INVALID UTF-8 GOES THE SAME WAY AND FOR THE SAME REASON. strings.ToValidUTF8
// replaces it rather than dropping the field, so the person still sees what they typed
// with the offending bytes removed and the error beside it.
func echoSafe(s string) string {
	return strings.ToValidUTF8(strings.ReplaceAll(s, "\x00", ""), "")
}

// readState reads and verifies the signed draft and requires it to have completed
// at least `step`. It returns ok=false having already answered.
//
// 🔴 THE STEP CHECK IS WHAT MAKES THE SEQUENCE UNSKIPPABLE. Without it a caller
// could take a step-1 blob straight to POST /signup/account and register a business
// with no venues — the one write in this flow that must not be reachable early.
//
// IT REQUIRES AN EXACT STEP FOR THE CONFIRMATION (3) AND AT LEAST THE ASKED-FOR STEP
// OTHERWISE, which is deliberate in both directions: going BACK to the venue form
// after reaching the account form is ordinary (the wizard's own links do it), while
// a finished registration must not be able to walk back into a form and create a
// second business from the same cookie.
func (s *Signup) readState(w http.ResponseWriter, r *http.Request, step int) (signupLoginState, signupDraft, bool) {
	st, ok := s.cookies.readLogin(r)
	if !ok {
		s.problem(w, r, http.StatusBadRequest, problemSignupNoCookie)
		return signupLoginState{}, signupDraft{}, false
	}
	ck, err := r.Cookie(signupStateCookieName)
	if err != nil || ck.Value == "" {
		s.problem(w, r, http.StatusBadRequest, problemSignupRestart)
		return signupLoginState{}, signupDraft{}, false
	}
	d, err := s.state.parse(ck.Value, st.bind)
	if err != nil {
		// An expired draft and a tampered one get the SAME screen; the difference is
		// only in what we log. A signature failure is worth an error line because it
		// means somebody presented a value this deployment did not mint (or minted for
		// a different browser); an expiry is ordinary.
		if errors.Is(err, errSignupSignature) || errors.Is(err, errSignupMalformed) {
			s.log.Error("signup state rejected", "ip", clientIP(r), "err", err)
		}
		s.cookies.clear(w, signupStateCookieName)
		s.problem(w, r, http.StatusBadRequest, problemSignupRestart)
		return signupLoginState{}, signupDraft{}, false
	}
	if (step == signupDoneStep && d.Step != signupDoneStep) || (step != signupDoneStep && d.Step < step) {
		s.problem(w, r, http.StatusBadRequest, problemSignupRestart)
		return signupLoginState{}, signupDraft{}, false
	}
	return st, d, true
}

// signupDoneStep is the state a completed registration carries. It is named so the
// exact-match rule in readState reads as a rule rather than as a magic number.
const signupDoneStep = 3

// flooded is the entry gate on every wizard handler. It reports true (and has
// already answered) when this address is over the ceiling.
//
// IT WRITES NO AUDIT ROW, a stated limit rather than an oversight: nothing on this
// path has a tenant until the last statement of the last step, and audit_log.tenant_id
// is NOT NULL with an FK (00005). The trail for a flooded caller is the process log,
// written once per window so the shield cannot be turned into an unbounded disk
// writer.
func (s *Signup) flooded(w http.ResponseWriter, r *http.Request, where string) bool {
	ip := clientIP(r)
	n := s.floodLimiter.Charge(ip)
	if n <= signupFloodLimit {
		return false
	}
	if s.floodLimiter.FirstOverLimit(n) {
		s.log.Warn("signup flood ceiling reached", "ip", ip, "at", where,
			"limit", signupFloodLimit, "period", signupFloodPeriod.String())
	}
	s.problem(w, r, http.StatusTooManyRequests, problemSignupTooMany)
	return true
}

// sameOrigin checks the Origin header against this deployment's own, STRICTLY: an
// absent Origin falls back to the fetch metadata and is refused if that is missing
// too.
//
// STRICT, LIKE THE PANEL AND UNLIKE THE ACTIVATION FLOW. The activation version
// allows an absent header because its audience is an arbitrary phone opening a link
// from a chat app; this audience is somebody who arrived from our own landing page
// in a desktop or mobile browser, and every browser that can run this wizard sends
// Origin on a cross-origin POST. What refusing buys is the one attack the
// synchronizer token cannot stop — an attacker who loads the form in their own
// browser holds a matching (cookie, token) pair and can plant both.
//
// IT IS A THIRD COPY OF THIS FUNCTION AND THAT IS DELIBERATE, for the reason
// adminlogin.go gives about the second: the activation version carries a `strict`
// flag whose two settings were argued over four audit rounds, and re-shaping it as a
// side effect of adding a wizard is how a settled flow acquires an unreviewed change.
// The duplication is named so it is a decision rather than an accident.
//
// SAME-SITE AND CROSS-SITE ARE REFUSED ON EVERY BRANCH (GATE-1, K-37), for the
// reason adminlogin.go gives.
func (s *Signup) sameOrigin(r *http.Request) bool {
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
	return strings.EqualFold(strings.TrimRight(origin, "/"), strings.TrimRight(s.baseURL, "/"))
}

// placesView builds step two's view model.
func (s *Signup) placesView(st signupLoginState, d signupDraft, venues []signup.Venue, errs signup.Errors) pages.SignupPlacesView {
	names := d.Venues
	if venues != nil {
		names = make([]string, 0, len(venues))
		for _, v := range venues {
			// echoSafe for the reason given at its definition: a refused venue name is
			// echoed back into the form, and it is the field most likely to carry the
			// byte internal/domain/signup just refused.
			names = append(names, echoSafe(v.Name))
		}
	}
	if len(names) == 0 {
		// One empty row so the form is usable on first arrival. A `single` business
		// gets exactly one and no way to add more — the structure decided that in
		// step one, and offering an "add" button that the server would then refuse
		// would be a screen contradicting itself.
		names = []string{""}
	}
	back := signupPath
	if d.App {
		// Back starts the wizard again (Business mints a fresh pair), so it says whose
		// wizard it is in so many words rather than leaning on a state it replaces.
		back = pages.AppHref(signupPath)
	}
	return pages.SignupPlacesView{
		CSRFToken:    st.csrf,
		BusinessName: d.Name,
		Multi:        d.Structure == signup.StructureMulti,
		MaxVenues:    signup.MaxVenues,
		Venues:       names,
		Errors:       map[string]string(errs),
		BackHref:     back,
		App:          d.App,
	}
}

// appMode reports whether this request belongs to a wizard the native app opened (M16-54,
// ADR 0051 §2.6). IT CHOOSES HOW A PAGE IS DRAWN AND NOTHING ELSE: no check in this file
// reads it, and a forged or stale answer costs only the chrome around a page ([H54-c]).
//
// THREE SOURCES, NO FOURTH:
//
//   - the first step's own query (GET /signup?client=app, the URL the app opens) -- no later
//     step reads a query;
//   - the app's view cookie (appview.go): a session cookie the first page sets, which outlives
//     the wizard's own cookies. THIS IS THE ONE THAT HOLDS ONCE THEY ARE GONE: the synchronizer
//     cookie is set on the first step only, with a thirty-minute Max-Age, so thirty minutes
//     after the app opened the wizard a real browser sends neither it nor (without it) a state
//     anybody can verify, and the "start again" page that follows is still the app's -- with
//     its Retry keeping the flag -- only because of this cookie (the M16-54 review measured the
//     page drawing the whole site without it);
//   - the wizard's signed state, through signupState.open: a value this deployment signed for
//     this browser, read while the synchronizer cookie it is bound to is still there.
//
// Never a form field, never the registration draft.
//
// ONLY UNDER /signup, the wizard cookies' own path: the link's page and the done page live
// under /admin and a browser never sends them the wizard's cookies, so they are never the
// app's (the e-mailed link opens in the system browser -- ADR 0051 §2.6). The view cookie's
// Path is "/" and does reach them; this rule keeps them the system browser's pages anyway,
// and spells it out so a client that ignores cookie paths cannot make it otherwise.
func (s *Signup) appMode(r *http.Request) bool {
	if r.URL.Path != signupCookiePath && !strings.HasPrefix(r.URL.Path, signupCookiePath+"/") {
		return false
	}
	if r.Method == http.MethodGet && r.URL.Path == signupPath && pages.AppClientRequested(r.URL.Query()) {
		return true
	}
	if appViewed(r) {
		return true
	}
	st, ok := s.cookies.readLogin(r)
	if !ok {
		return false
	}
	ck, err := r.Cookie(signupStateCookieName)
	if err != nil || ck.Value == "" {
		return false
	}
	d, err := s.state.open(ck.Value, st.bind)
	return err == nil && d.App
}

// businessTypeOptions maps the domain's chip set to the view's.
//
// IT IS A MAPPING RATHER THAN A SECOND LIST. internal/domain/signup.BusinessTypes is
// pinned against migration 00001's CHECK by a test; a literal here would be a third
// copy of a vocabulary the database owns.
func businessTypeOptions() []pages.SignupChoice {
	out := make([]pages.SignupChoice, 0, len(signup.BusinessTypes))
	for _, t := range signup.BusinessTypes {
		out = append(out, pages.SignupChoice{Value: t.Value, Label: t.Label})
	}
	return out
}

// render writes one component with the headers this surface needs.
//
// 🔴 Cache-Control: no-store, WHICH IS THE OPPOSITE OF THE MARKETING SURFACE NEXT
// DOOR AND IS THE POINT. handler.Marketing sends `public, max-age=300` and states
// the premise that makes it safe: "The bytes are the same for every caller". That is
// false here in every possible way — these responses carry a synchronizer token, a
// company name, a VAT number, venue names and, on a re-rendered form, somebody's own
// email address. Copying that header would have been "copied half the pattern"
// running in reverse: bringing across a header that belongs to a different threat
// model.
func (s *Signup) render(w http.ResponseWriter, r *http.Request, status int, c templ.Component) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", signupCSP)
	w.WriteHeader(status)
	if err := c.Render(r.Context(), w); err != nil {
		// A visitor who left mid-render is not a fault — handler.Marketing measured
		// what logging it at ERROR cost on a public URL (200 cancelled page loads,
		// 200 ERROR lines) and the same reasoning applies to a public form.
		if errors.Is(err, context.Canceled) {
			s.log.Debug("a visitor left before the page finished", "path", r.URL.Path)
			return
		}
		// The status line is already on the wire, so there is nothing to send but a
		// log line. Never swallowed (§7).
		s.log.Error("rendering a signup page failed", "err", err)
	}
}

// problem draws one of the wizard's problem screens. In the app's wizard it is the app's
// page, and its "Start again" restarts the app's wizard: Retry is the bare wizard path on
// every problem that offers one, and the state that carried the flag may be the very thing
// that just failed (readState clears it).
func (s *Signup) problem(w http.ResponseWriter, r *http.Request, status int, v pages.SignupProblemView) {
	if s.appMode(r) {
		v.App = true
		if v.Retry == signupPath {
			v.Retry = pages.AppHref(signupPath)
		}
	}
	s.render(w, r, status, pages.SignupProblem(v))
}

// redirect answers 303 See Other: the browser follows with GET, which turns a POST
// into a plain page load and makes a refresh harmless.
func (s *Signup) redirect(w http.ResponseWriter, to string) {
	w.Header().Set("Cache-Control", "no-store")
	// nosniff ON THE REDIRECT TOO, which adminlogin.go's twin does not do. It costs
	// nothing and it means EVERY response from this surface carries it rather than
	// most of them — a header set on some responses is a header nobody can assert
	// about the surface, and this one is asserted.
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Location", to)
	w.WriteHeader(http.StatusSeeOther)
}

// signupCSP is the content policy for the wizard.
//
// IT IS DERIVED DIRECTIVE BY DIRECTIVE FROM WHAT THESE PAGES LOAD, not inherited
// from the marketing surface or from the panel — the argument handler.Marketing
// makes about NOT writing `= adminCSP`, applied a third time:
//
//	default-src 'none'      nothing loads unless named below
//	style-src 'self'        one stylesheet, /static/css/app.css
//	font-src 'self'         the six woff2 files app.css declares, same origin
//	form-action 'self'      THE DIRECTIVE THAT EARNS ITS PLACE HERE. This is the one
//	                        surface in the product with a public form carrying a
//	                        PASSWORD, and form-action does not fall back to
//	                        default-src — without it a browser would let that form be
//	                        repointed at another host.
//	base-uri 'none'         a <base> tag cannot re-root the relative asset paths
//	frame-ancestors 'none'  the wizard must not be framed under somebody else's page,
//	                        which for a form that takes a password is clickjacking
//	                        with a keyboard.
//
// NO script-src AND NO img-src, because there is no script and no image: the
// wizard's chrome is the marketing chrome, whose plaque and docket are drawn with
// CSS. Naming a directive for something that does not load would make adding it a
// silent inheritance instead of a visible edit.
//
// ⚠️ IT IS BYTE-IDENTICAL TO marketingCSP AND adminCSP TODAY AND THAT IS NOT A
// DEPENDENCY. All three surfaces happen to load exactly one stylesheet and the brand
// faces, so the same six directives fall out of three separate derivations. The test
// checks the directives one at a time rather than comparing strings, so the three are
// free to diverge without a test having to be edited to permit it.
const signupCSP = "default-src 'none'; style-src 'self'; font-src 'self'; " +
	"form-action 'self'; base-uri 'none'; frame-ancestors 'none'"
