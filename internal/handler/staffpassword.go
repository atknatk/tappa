package handler

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/a-h/templ"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/invite"
	"github.com/atknatk/tappa/internal/mail"
	"github.com/atknatk/tappa/web/templates/email"
	"github.com/atknatk/tappa/web/templates/pages"
)

// THE STAFF APP PASSWORD'S HTTP SURFACE (M16-51, ADR 0051 §2.3): the link request the app sends
// (apppassword.go, POST /app/v1/password/request) and the page the e-mailed link opens (this file,
// GET/POST /staff/password), with the link outbox and the "password set" notice behind them.
//
// BOTH EXIST ONLY WHILE TAPPA_STAFF_PASSWORD_TENANTS NAMES A BUSINESS: cmd/tappa builds this type only then
// (StaffPasswordsEnabled), so with the list empty the three paths are unknown -- the app surface's
// not_found, the site's 404 ([H51-k]).
//
// THE PAGE (adminreset.go's link flow, for adminreset.go's reasons):
//   - GET with ?t= puts the token in a short-lived HttpOnly cookie (path /staff/password) and answers 303
//     to the token-less address: the token leaves the address bar, history and any Referer after one hop;
//     every answer carries Referrer-Policy: no-referrer (adminreset.go:909) [B2-O1]. A GET never spends
//     anything and reads no database ([H51-e]).
//   - POST is same-origin, synchronizer-tokened, size-bounded and metered (per address and per link); the
//     form is checked before anything costs a bcrypt; then adminauth.SetPassword's one transaction.
//   - the bare page -- no token, no cookie -- is where the "password set" notice links: it says how to
//     set a new password, and changes nothing.

// The page's path, its cookie and their numbers.
const (
	// staffPasswordPagePath is the page's route and its cookie's path: adminauth.StaffPasswordPath written
	// a second time, as a literal, so the cookie net's route derivation reads it (admincookiepath_test.go);
	// TestStaffPasswordPage_ThePathIsTheLinksPath holds the two equal -- the base of every link this
	// deployment has e-mailed (renaming it kills links already in inboxes).
	staffPasswordPagePath   = "/staff/password"
	staffPasswordCookieName = "tappa_staff_password_link"
	// staffPasswordCookieMaxAge is the link's own life (adminResetLinkCookieMaxAge's rule): a browser
	// must not hold a value that looks usable after the server would refuse it.
	staffPasswordCookieMaxAge = int(adminauth.StaffPasswordLinkTTL / time.Second)
	staffPasswordMaxFormBytes = 8 << 10
	// The page's two meters (ADR 0051 §2.5: "parola sayfası -- link başına geçersiz form 10 / 10 dk"),
	// and the address meter the reset page's submit has (each POST may cost a bcrypt).
	staffPasswordLinkLimit    = 10
	staffPasswordLinkPeriod   = 10 * time.Minute
	staffPasswordSubmitLimit  = 10
	staffPasswordSubmitPeriod = 10 * time.Minute
)

// The trail's names for the flow.
const (
	ActionStaffPasswordLinkSent        = "staff.password_link.sent"
	ActionStaffPasswordLinkUndelivered = "staff.password_link.undelivered"
	ActionStaffPasswordSet             = "staff.password.set"
	ActionStaffPasswordRefused         = "staff.password.refused"
)

// staffPasswordService is the slice of adminauth.StaffPasswords this surface needs (§7).
type staffPasswordService interface {
	RequestLinks(ctx context.Context, email string, admit adminauth.StaffLinkAdmit) (adminauth.StaffLinkRequest, error)
	Withdraw(ctx context.Context, g adminauth.StaffLinkGrant) error
	SetPassword(ctx context.Context, t adminauth.StaffPasswordToken, chosen string) (adminauth.StaffPasswordSet, *adminauth.StaffLinkRefusal, error)
}

// staffLinkSender is the link e-mail's one send: *mail.Breaker's REFUSABLE Send -- the request is
// anonymous, so the process-wide window may refuse it (the reset link's rule).
type staffLinkSender interface {
	Send(ctx context.Context, m mail.Message) (mail.Receipt, error)
}

// StaffLinkMailer is the link e-mail's transport: the one breaker's refusable Send, or -- the zero value --
// none. Built by NewEmailStaffLinks, so cmd/tappa hands the breaker to a handler.NewEmail… constructor
// like every other e-mail flow (TestBreakerWiring_TheTransportReachesTheChannelsOnlyThroughOneBreaker).
type StaffLinkMailer struct{ send staffLinkSender }

// NewEmailStaffLinks is the link e-mail's transport: the breaker when on (TAPPA_INVITE_DELIVERY=email --
// the switch of every letter to an employee's own address), none otherwise.
func NewEmailStaffLinks(sender *mail.Breaker, on bool) StaffLinkMailer {
	if on && sender != nil {
		return StaffLinkMailer{send: sender}
	}
	return StaffLinkMailer{}
}

// personNotifier is the notices queue this surface hands "password set" to.
type personNotifier interface {
	Submit(ctx context.Context, n PersonNotice)
}

// StaffPasswords serves the staff app password's request and page. Dependencies are struct fields (§7).
type StaffPasswords struct {
	svc     staffPasswordService
	send    staffLinkSender // nil: this deployment sends no e-mail, so no link is minted
	notices personNotifier
	audit   auditRecorder
	log     *slog.Logger
	cookies adminCookies
	baseURL string

	// The request's meters (ADR 0051 §2.5): the source address 5 / 10 min and 20 / day, the process 100
	// / hour (asked last, inside the mint -- adminauth.StaffLinkAdmit).
	sourceShort, sourceDay, process *limiter
	// The page's meters.
	submitLimiter, linkLimiter *limiter

	outbox *mailJobQueue
	// sleep is time.Sleep in production; a field for the band's tests.
	sleep func(time.Duration)

	// signin is POST /app/v1/signin's state (M16-52, appsignin.go): nil until ServeSignin.
	signin *staffSignin
}

// The request's budgets.
const (
	staffRequestShortLimit  = 5
	staffRequestShortPeriod = 10 * time.Minute
	staffRequestDayLimit    = 20
	staffRequestDayPeriod   = 24 * time.Hour
	staffRequestProcessMax  = 100
	staffRequestProcessPer  = time.Hour
	// staffLinkOutboxSize / staffLinkSendGrace: the reset outbox's numbers (adminresetoutbox.go).
	staffLinkOutboxSize = 32
)

// StaffPasswordsEnabled reports whether this deployment serves the staff password sign-in at all: the
// configured list names a business or `*`. cmd/tappa builds NewStaffPasswords only then.
func StaffPasswordsEnabled(cfg *config.Config) bool {
	return cfg != nil && cfg.StaffPasswordTenants.Enabled()
}

// NewStaffPasswords wires the surface and starts the link outbox's worker. links without a sender (no
// e-mail in this deployment) mints no link: the request still answers 202 after the band, and nothing is resolved.
func NewStaffPasswords(svc staffPasswordService, links StaffLinkMailer, notices personNotifier, rec auditRecorder, cfg *config.Config, log *slog.Logger) (*StaffPasswords, error) {
	switch {
	case isNil(svc):
		return nil, errors.New("handler: nil staff password service")
	case isNil(notices):
		return nil, errors.New("handler: nil person notices")
	case isNil(rec):
		return nil, errors.New("handler: nil audit recorder")
	case cfg == nil:
		return nil, errors.New("handler: nil config")
	}
	if log == nil {
		log = slog.Default()
	}
	send := links.send
	if send != nil {
		// Built once with a probe, so a TAPPA_BASE_URL the letter cannot carry refuses to boot.
		probe := staffPasswordPageLink(cfg.BaseURL) + "?" + adminauth.StaffPasswordParam + "=probe"
		if _, err := email.RenderStaffPasswordLink(context.Background(), probe, email.StaffPasswordLinkView{BaseURL: cfg.BaseURL, ValidFor: time.Hour}); err != nil {
			return nil, fmt.Errorf("handler: the staff link e-mail cannot be built from TAPPA_BASE_URL: %w", err)
		}
	}
	return &StaffPasswords{
		svc: svc, send: send, notices: notices, audit: rec, log: log,
		cookies:       newAdminCookies(cfg),
		baseURL:       cfg.BaseURL,
		sourceShort:   newLimiter(staffRequestShortLimit, staffRequestShortPeriod),
		sourceDay:     newLimiter(staffRequestDayLimit, staffRequestDayPeriod),
		process:       newLimiter(staffRequestProcessMax, staffRequestProcessPer),
		submitLimiter: newLimiter(staffPasswordSubmitLimit, staffPasswordSubmitPeriod),
		linkLimiter:   newLimiter(staffPasswordLinkLimit, staffPasswordLinkPeriod),
		outbox:        newMailJobQueue("staff link outbox", staffLinkOutboxSize, 1, invite.EmailSendGrace, log),
		sleep:         time.Sleep,
	}, nil
}

// staffPasswordPageLink is the bare page's absolute address (the notice's one link).
func staffPasswordPageLink(baseURL string) string {
	return strings.TrimRight(baseURL, "/") + adminauth.StaffPasswordPath
}

// Mount registers the page. It is outside every panel chain: the person has no panel session.
func (s *StaffPasswords) Mount(r chi.Router) {
	r.Get(staffPasswordPagePath, s.Page)
	r.Post(staffPasswordPagePath, s.Submit)
}

// Drain stops the link outbox inside ctx's deadline (cmd/tappa's shutdown, beside the reset outbox). A nil
// surface -- the sign-in off -- has nothing to drain.
func (s *StaffPasswords) Drain(ctx context.Context) error {
	if s == nil {
		return nil
	}
	if s.signin != nil {
		// The sign-in's failure rows (M16-52) drain beside the link outbox, on the same budget.
		errs := make(chan error, 1)
		go func() { errs <- s.signin.trail.drain(ctx) }()
		return errors.Join(s.outbox.drain(ctx), <-errs)
	}
	return s.outbox.drain(ctx)
}

// The page's refusals.
var (
	staffProblemNoLink = pages.StaffPasswordView{State: pages.StaffPasswordProblem,
		Title:   "Open the link from your email",
		Message: "To choose or change your app password, you need the link we email you.",
		Hint:    "In the Taptime app, tap \"Forgot password? First time here?\" and open the newest email you receive.",
	}
	staffProblemUnusable = pages.StaffPasswordView{State: pages.StaffPasswordProblem,
		Title:   "That link no longer works",
		Message: "A link to set your app password works once, and only for an hour. This one has been used, has expired, or has been replaced by a newer one.",
		Hint:    "Ask for a new link in the Taptime app and use the newest email you receive.",
	}
	staffProblemRestart = pages.StaffPasswordView{State: pages.StaffPasswordProblem,
		Title:   "That step expired",
		Message: "This form is only valid for a short time.",
		Hint:    "Open the link from your email again.",
	}
	staffProblemTooMany = pages.StaffPasswordView{State: pages.StaffPasswordProblem,
		Title:   "Too many attempts",
		Message: "We have stopped accepting attempts from here for a few minutes.",
		Hint:    "Wait a little and try again.",
	}
	staffProblemBusy = pages.StaffPasswordView{State: pages.StaffPasswordProblem,
		Title:   "Taptime is busy",
		Message: "Too many passwords are being set right now, so yours was not. Your link has not been used.",
		Hint:    "Try again in a minute.",
	}
	staffProblemServer = pages.StaffPasswordView{State: pages.StaffPasswordProblem,
		Title:   "Something went wrong on our side",
		Message: "Nothing was changed and no password was set.",
		Hint:    "Try again in a minute.",
	}
)

// Page serves GET /staff/password. It reads no database (adminreset.go's NewPage: a check here would
// answer "does this link exist" for free).
func (s *StaffPasswords) Page(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Referrer-Policy", "no-referrer")
	if t := r.URL.Query().Get(adminauth.StaffPasswordParam); t != "" {
		// The transport gate (adminreset.go's three refusals): a value that may not be put in a cookie.
		// The shape gate is adminauth's.
		if strings.ContainsAny(t, ".") || len(t) > 200 || !cookieSafe(t) {
			s.render(w, r, http.StatusBadRequest, staffProblemUnusable)
			return
		}
		csrf, err := newCSRFToken()
		if err != nil {
			s.log.Error("staff app sign-in page: minting the csrf value failed", "err", err)
			s.render(w, r, http.StatusInternalServerError, staffProblemServer)
			return
		}
		s.setLink(w, csrf+"."+t)
		s.redirect(w, adminauth.StaffPasswordPath)
		return
	}
	csrf, _, ok := s.readLink(r)
	if !ok {
		s.render(w, r, http.StatusOK, staffProblemNoLink)
		return
	}
	s.render(w, r, http.StatusOK, pages.StaffPasswordView{State: pages.StaffPasswordForm, CSRFToken: csrf, MinChars: adminauth.MinStaffPasswordRunes})
}

// Submit serves POST /staff/password: check the form, spend the link, set the password, tell the person.
func (s *StaffPasswords) Submit(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Referrer-Policy", "no-referrer")
	ip := clientIP(r)
	if !sameOriginAs(r, s.baseURL) {
		s.log.Warn("staff app sign-in page refused: not same-origin", "ip", ip)
		s.render(w, r, http.StatusBadRequest, staffProblemRestart)
		return
	}
	csrf, raw, ok := s.readLink(r)
	if !ok {
		s.render(w, r, http.StatusBadRequest, staffProblemNoLink)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, staffPasswordMaxFormBytes)
	if err := r.ParseForm(); err != nil {
		s.render(w, r, http.StatusBadRequest, staffProblemRestart)
		return
	}
	if !constantTimeMatch(csrf, r.PostFormValue("csrf")) {
		s.log.Warn("staff app sign-in page refused: csrf mismatch", "ip", ip)
		s.render(w, r, http.StatusBadRequest, staffProblemRestart)
		return
	}
	// Per link: every POST counts, a refused form included ("geçersiz form"). The key is the token's
	// digest, never the token.
	if within, n := s.linkLimiter.TryCharge(staffLinkMeterKey(raw)); !within {
		if s.linkLimiter.FirstOverLimit(n) {
			s.log.Warn("staff app sign-in page rate limited", "scope", "link", "ip", ip)
		}
		s.render(w, r, http.StatusTooManyRequests, staffProblemTooMany)
		return
	}
	chosen := r.PostFormValue("password")
	if msg := checkStaffPassword(chosen, r.PostFormValue("password_confirm")); msg != "" {
		// Re-rendered with the message and BOTH boxes empty; no digest was computed, nothing was read.
		s.render(w, r, http.StatusUnprocessableEntity, pages.StaffPasswordView{State: pages.StaffPasswordForm,
			CSRFToken: csrf, MinChars: adminauth.MinStaffPasswordRunes, Error: msg})
		return
	}
	submit, within, first, _ := s.submitLimiter.Reserve(ip)
	if !within {
		if first {
			s.log.Warn("staff app sign-in page rate limited", "scope", "submit", "ip", ip)
		}
		s.render(w, r, http.StatusTooManyRequests, staffProblemTooMany)
		return
	}
	defer submit.Keep()

	set, refusal, err := s.svc.SetPassword(r.Context(), adminauth.ParseStaffPasswordToken(raw), chosen)
	switch {
	case errors.Is(err, adminauth.ErrBusy):
		// Before the link was looked up: it says nothing about it, and the unit goes back.
		submit.Refund()
		w.Header().Set("Retry-After", "60")
		s.render(w, r, http.StatusServiceUnavailable, staffProblemBusy)
	case err == nil:
		s.clearLink(w)
		s.record(r.Context(), set.TenantID, ActionStaffPasswordSet, set.EmployeeID, staffPasswordDetail{
			Outcome: "set", LinkID: set.LinkID.String(), CancelledInvites: set.CancelledInvites,
		})
		s.log.Info("staff app sign-in set", "tenant_id", set.TenantID, "employee_id", set.EmployeeID, "cancelled_invites", set.CancelledInvites)
		s.notices.Submit(r.Context(), PersonNotice{Kind: personNoticePasswordSet, TenantID: set.TenantID, EmployeeID: set.EmployeeID})
		s.render(w, r, http.StatusOK, pages.StaffPasswordView{State: pages.StaffPasswordDone})
	case errors.Is(err, adminauth.ErrStaffLinkUnusable):
		s.clearLink(w)
		if refusal != nil {
			s.record(r.Context(), refusal.TenantID, ActionStaffPasswordRefused, refusal.EmployeeID, staffPasswordDetail{
				Outcome: "refused", LinkID: refusal.LinkID.String(), Reason: refusal.Reason,
			})
		} else {
			s.log.Info("staff app sign-in page refused", "reason", "the link did not resolve", "ip", ip)
		}
		s.render(w, r, http.StatusBadRequest, staffProblemUnusable)
	case errors.Is(err, adminauth.ErrStaffPasswordShort), errors.Is(err, adminauth.ErrStaffPasswordLong), errors.Is(err, adminauth.ErrStaffPasswordCommon):
		// Unreachable past checkStaffPassword; answered as the form would be.
		s.render(w, r, http.StatusUnprocessableEntity, pages.StaffPasswordView{State: pages.StaffPasswordForm,
			CSRFToken: csrf, MinChars: adminauth.MinStaffPasswordRunes, Error: staffPasswordMessage(err)})
	default:
		s.log.Error("staff app sign-in page: setting it failed", "ip", ip, "err", err)
		s.render(w, r, http.StatusInternalServerError, staffProblemServer)
	}
}

// checkStaffPassword is the form's check, before anything costs a bcrypt: both boxes, equal, and
// adminauth's rules. "" means it may go on.
func checkStaffPassword(chosen, confirm string) string {
	switch {
	case chosen == "":
		return "Choose a password."
	case confirm == "":
		return "Type the password again to confirm it."
	case chosen != confirm:
		return "The two passwords are not the same."
	}
	if err := adminauth.CheckStaffPassword(chosen); err != nil {
		return staffPasswordMessage(err)
	}
	return ""
}

// staffPasswordMessage is a policy refusal in the form's words.
func staffPasswordMessage(err error) string {
	switch {
	case errors.Is(err, adminauth.ErrStaffPasswordShort):
		return "Use at least " + strconv.Itoa(adminauth.MinStaffPasswordRunes) + " characters. A few words you will remember beats a short one you will not."
	case errors.Is(err, adminauth.ErrStaffPasswordLong):
		return "That password is too long — keep it under 72 bytes."
	case errors.Is(err, adminauth.ErrStaffPasswordCommon):
		return "That password is too easy to guess. Choose another one."
	}
	return "Choose another password."
}

// staffLinkMeterKey is a link's meter key: its digest, so no token is held in the limiter's map.
func staffLinkMeterKey(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return "staff-link:" + hex.EncodeToString(sum[:])
}

// staffPasswordDetail is a page row's payload: ids, fixed words, a count. No address, no token.
type staffPasswordDetail struct {
	Outcome          string `json:"outcome"`
	LinkID           string `json:"link_id,omitempty"`
	Reason           string `json:"reason,omitempty"`
	CancelledInvites int    `json:"cancelled_invites,omitempty"`
	// SuppressedFrom: on a sign-in failure's one rate-limited row, the first attempt not written (M16-52).
	SuppressedFrom int    `json:"suppressed_from,omitempty"`
	Class          string `json:"class,omitempty"`
	SMTPCode       int    `json:"smtp_code,omitempty"`
}

// record writes one row of the page's in the person's business: target the employee, no actor (the
// person acts on themselves). Its own transaction (audit.Recorder.Record's reason), detached from the
// request (T284 (a): the client leaving does not take the row with it).
func (s *StaffPasswords) record(ctx context.Context, tenantID uuid.UUID, action string, employeeID uuid.UUID, d staffPasswordDetail) {
	ctx, cancel := audit.Detached(ctx)
	defer cancel()
	if _, err := s.audit.Record(ctx, audit.Event{TenantID: tenantID, Action: action, Target: employeeID.String(), Detail: d}); err != nil {
		s.log.ErrorContext(ctx, audit.EventWriteFailed, "action", action, "err_type", fmt.Sprintf("%T", err))
	}
}

// setLink, readLink and clearLink are the page's cookie: "<csrf>.<token>", HttpOnly, on the page's path
// alone (adminreset.go's link cookie).
func (s *StaffPasswords) setLink(w http.ResponseWriter, value string) {
	http.SetCookie(w, &http.Cookie{
		Name:     staffPasswordCookieName,
		Value:    value,
		Path:     staffPasswordPagePath,
		MaxAge:   staffPasswordCookieMaxAge,
		HttpOnly: true,
		Secure:   s.cookies.secure(),
		SameSite: http.SameSiteLaxMode,
	})
}

func (s *StaffPasswords) clearLink(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     staffPasswordCookieName,
		Value:    "",
		Path:     staffPasswordPagePath,
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   s.cookies.secure(),
		SameSite: http.SameSiteLaxMode,
	})
}

func (s *StaffPasswords) readLink(r *http.Request) (csrf, token string, ok bool) {
	ck, err := r.Cookie(staffPasswordCookieName)
	if err != nil || ck.Value == "" {
		return "", "", false
	}
	csrf, token, found := strings.Cut(ck.Value, ".")
	if !found || csrf == "" || token == "" {
		return "", "", false
	}
	return csrf, token, true
}

func (s *StaffPasswords) render(w http.ResponseWriter, r *http.Request, status int, v pages.StaffPasswordView) {
	var c templ.Component = pages.StaffPassword(v)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", adminCSP)
	w.WriteHeader(status)
	if err := c.Render(r.Context(), w); err != nil && !errors.Is(err, context.Canceled) {
		s.log.Error("rendering the staff app sign-in page failed", "err", err)
	}
}

func (s *StaffPasswords) redirect(w http.ResponseWriter, to string) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Location", to)
	w.WriteHeader(http.StatusSeeOther)
}

// sameOriginAs is AdminReset.sameOrigin for a surface with its own base: Sec-Fetch-Site same-site or
// cross-site refuses; without Origin only Sec-Fetch-Site same-origin passes; else Origin must be the base.
func sameOriginAs(r *http.Request, baseURL string) bool {
	site := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")))
	if site == "same-site" || site == "cross-site" {
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" || origin == "null" {
		return site == "same-origin"
	}
	return strings.EqualFold(strings.TrimRight(origin, "/"), strings.TrimRight(originOf(baseURL), "/"))
}
