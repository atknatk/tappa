package handler

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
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
	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/web/templates/pages"
)

// "DELETE A BUSINESS ACCOUNT" (M16-55; ADR 0051 §2.9.2-§2.9.5; Q57 (a); Apple 5.1.1(v), Play's one deletion
// URL): GET/POST /account-deletion.
//
// TWO SECTIONS. The EMPLOYEE section (always drawn) says how a person deletes their account from the app.
// The OWNER form exists only while TAPPA_BUSINESS_DELETION is on (cfg.BusinessDeletion): off, the POST is
// not mounted, no password is ever compared and the prover is not even wired ([H55-j]).
//
// THE OWNER FORM, three screens on one path:
//
//	GET            the page; with the flag on it mints the synchronizer token into the STEP COOKIE
//	               (signed, 10 minutes, no proof yet).
//	POST step=1    e-mail + password -> adminauth.ProveOwnership: the panel sign-in's work, timing and
//	               budgets (the SAME flood, attempt and work limiters as POST /admin/login -- SignInBudgets),
//	               one answer for every failure (a manager, a disabled owner, a wrong password -- [H55-a]).
//	               Success re-mints the step cookie WITH the proof: the owned (tenant, admin) pairs.
//	POST step=2    the business (one of the proof's tenants) and its name typed out ->
//	               tenant.BusinessDeletions.Request in one transaction; then the requester's receipt
//	               (personNotices) and the other owners' notice (ownerNotices, the requester excluded).
//
// EVERY POST is same-origin (Origin / Sec-Fetch-Site), size-bounded, and carries the token in the cookie AND
// the form; a POST without a valid, unexpired cookie is "that step expired" ([H55-k]). Every answer carries
// Referrer-Policy: no-referrer and no-store.
//
// 🔴 NEVER LOGGED (§7, the card): the e-mail, the password, the cookie's value, the token. Log lines carry
// the client address, ids and fixed words.
//
// APP MODE (M16-54, ADR 0051 §2.6): ?client=app or the app's view cookie draws the page in the app's chrome
// (render only); ?client=app also sets that cookie.

// The page's path, its cookie and their numbers.
const (
	// accountDeletionPath is pages.AccountDeletionPath, written again for the cookie's path and the e-mail's
	// link (TestAccountDeletion_ThePathIsThePagesPath holds the copies equal).
	accountDeletionPath       = "/account-deletion"
	accountDeletionCookieName = "tappa_account_deletion"
	// accountDeletionStepTTL is how long a step stays valid -- ADR 0051 §2.9.3's ten minutes.
	accountDeletionStepTTL      = 10 * time.Minute
	accountDeletionCookieMaxAge = int(accountDeletionStepTTL / time.Second)
	accountDeletionMaxFormBytes = 8 << 10
	// accountDeletionKeyLabel separates the step cookie's key from every other key derived from
	// TAPPA_SESSION_HMAC_KEY (adminChoiceKeyLabel's rule).
	accountDeletionKeyLabel = "tappa/account-deletion-step/v1"
	accountDeletionVersion  = "1"
	// accountDeletionMaxOwned bounds the pairs a cookie carries (adminauth.MaxCandidates compares at most
	// that many rows).
	accountDeletionMaxOwned = adminauth.MaxCandidates
)

// accountDeletionLink is the page's absolute address (the receipt's one link).
func accountDeletionLink(baseURL string) string {
	return strings.TrimRight(baseURL, "/") + accountDeletionPath
}

// ownershipProver is adminauth.Manager's proof, declared at the consumer (§7).
type ownershipProver interface {
	ProveOwnership(ctx context.Context, email, password string) ([]adminauth.OwnedBusiness, adminauth.Authentication, error)
}

// businessDeletionRequester is tenant.BusinessDeletions' request.
type businessDeletionRequester interface {
	Request(ctx context.Context, a tenant.BusinessDeletionAsk) (tenant.BusinessDeletionAsked, error)
}

// SignInBudgets are the panel sign-in's three address budgets (adminlogin.go): the flood ceiling, the failed
// attempts and the password work. The deletion page charges the SAME limiters, so it is not a second,
// independent guessing window on the panel's passwords.
type SignInBudgets struct {
	flood, attempt, work *limiter
}

// SignInBudgets hands the sign-in's budgets to the deletion page (cmd/tappa wires the two).
func (a *AdminAuth) SignInBudgets() SignInBudgets {
	return SignInBudgets{flood: a.floodLimiter, attempt: a.attemptLimiter, work: a.workLimiter}
}

// AccountDeletion serves /account-deletion. Dependencies are struct fields (§7).
type AccountDeletion struct {
	// owner is TAPPA_BUSINESS_DELETION: false mounts the GET alone and draws the employee section.
	owner     bool
	prover    ownershipProver
	deletions businessDeletionRequester
	persons   personNotifier
	owners    ownerNotifier
	budgets   SignInBudgets
	steps     deletionSteps
	cookies   adminCookies
	appView   appViewCookie
	baseURL   string
	log       *slog.Logger
}

// NewAccountDeletion wires the page. With the flag off only cfg and log are read: the prover, the requester
// and the notices may be nil (and are, in cmd/tappa -- no password comparison can be reached). With it on,
// every one is required.
func NewAccountDeletion(cfg *config.Config, prover ownershipProver, deletions businessDeletionRequester, persons personNotifier,
	owners ownerNotifier, budgets SignInBudgets, log *slog.Logger) (*AccountDeletion, error) {
	if cfg == nil {
		return nil, errors.New("handler: nil config")
	}
	if log == nil {
		log = slog.Default()
	}
	d := &AccountDeletion{owner: cfg.BusinessDeletion, cookies: newAdminCookies(cfg), appView: newAppViewCookie(cfg.BaseURL),
		baseURL: cfg.BaseURL, log: log}
	if !d.owner {
		return d, nil
	}
	switch {
	case isNil(prover):
		return nil, errors.New("handler: nil ownership prover")
	case isNil(deletions):
		return nil, errors.New("handler: nil business deletions")
	case isNil(persons):
		return nil, errors.New("handler: nil person notices")
	case isNil(owners):
		return nil, errors.New("handler: nil owner notices")
	case budgets.flood == nil || budgets.attempt == nil || budgets.work == nil:
		return nil, errors.New("handler: the panel sign-in's budgets are missing")
	}
	steps, err := newDeletionSteps(cfg)
	if err != nil {
		return nil, err
	}
	d.prover, d.deletions, d.persons, d.owners, d.budgets, d.steps = prover, deletions, persons, owners, budgets, steps
	return d, nil
}

// Mount registers the page; the POST only with the owner form on. Outside every panel chain: the person
// has no panel session here.
func (d *AccountDeletion) Mount(r chi.Router) {
	r.Get(accountDeletionPath, d.Page)
	if d.owner {
		r.Post(accountDeletionPath, d.Submit)
	}
}

// The owner form's refusals and messages. ⚠️ DRAFT WORDING, pending the user's approval.
var (
	deletionProblemExpired = pages.AccountDeletionView{State: pages.AccountDeletionProblem,
		Title:   "That step expired",
		Message: "For your security, each step of this form is only valid for 10 minutes. Nothing was sent.",
		Hint:    "Start again and sign in once more.",
	}
	deletionProblemTooMany = pages.AccountDeletionView{State: pages.AccountDeletionProblem,
		Title:   "Too many attempts",
		Message: "We have stopped accepting sign-ins from here for a few minutes. Nothing was sent.",
		Hint:    "Wait a little and try again.",
	}
	deletionProblemBusy = pages.AccountDeletionView{State: pages.AccountDeletionProblem,
		Title:   "Taptime is busy",
		Message: "Too many sign-ins are being checked right now. Nothing was sent.",
		Hint:    "Try again in a minute.",
	}
	deletionProblemServer = pages.AccountDeletionView{State: pages.AccountDeletionProblem,
		Title:   "Something went wrong on our side",
		Message: "Nothing was sent.",
		Hint:    "Try again in a minute.",
	}
)

const (
	deletionErrorCredentials = "We could not confirm that this email address and password belong to the owner of a business."
	deletionErrorName        = "That is not the business's name. Type it exactly as it is shown."
)

// Page serves GET /account-deletion. It reads no database.
func (d *AccountDeletion) Page(w http.ResponseWriter, r *http.Request) {
	flagged, app := d.appMode(r)
	v := pages.AccountDeletionView{App: app, Owner: d.owner}
	if flagged {
		d.appView.set(w)
	}
	if d.owner {
		csrf, err := newCSRFToken()
		if err != nil {
			d.log.Error("account deletion page: minting the csrf value failed", "err", err)
			d.render(w, r, http.StatusInternalServerError, withApp(deletionProblemServer, v))
			return
		}
		value, err := d.steps.mint(deletionStep{csrf: csrf})
		if err != nil {
			d.log.Error("account deletion page: minting the step failed", "err", err)
			d.render(w, r, http.StatusInternalServerError, withApp(deletionProblemServer, v))
			return
		}
		d.setStep(w, value)
		v.CSRFToken = csrf
	}
	d.render(w, r, http.StatusOK, v)
}

// appMode is RENDER CODE ONLY (M16-54's rule, [H54-c]): whether the request carries the app's flag
// (?client=app, which also sets the app's view cookie) and whether the page is drawn for the app (the flag
// or the cookie). No check reads it -- not the Origin rule, the token, the step or a budget.
func (d *AccountDeletion) appMode(r *http.Request) (flagged, app bool) {
	flagged = pages.AppClientRequested(r.URL.Query())
	return flagged, flagged || appViewed(r)
}

// withApp is a problem view drawn for the request's chrome, with the owner section on.
func withApp(p, base pages.AccountDeletionView) pages.AccountDeletionView {
	p.App, p.Owner = base.App, true
	return p
}

// Submit serves POST /account-deletion (mounted only with the flag on).
func (d *AccountDeletion) Submit(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	_, app := d.appMode(r)
	base := pages.AccountDeletionView{App: app, Owner: true}
	if n := d.budgets.flood.Charge(ip); n > adminFloodLimit {
		if d.budgets.flood.FirstOverLimit(n) {
			d.log.Warn("account deletion: flood ceiling reached", "ip", ip)
		}
		d.render(w, r, http.StatusTooManyRequests, withApp(deletionProblemTooMany, base))
		return
	}
	if !sameOriginAs(r, d.baseURL) {
		d.log.Warn("account deletion refused: not same-origin", "ip", ip)
		d.render(w, r, http.StatusBadRequest, withApp(deletionProblemExpired, base))
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, accountDeletionMaxFormBytes)
	if err := r.ParseForm(); err != nil {
		d.render(w, r, http.StatusBadRequest, withApp(deletionProblemExpired, base))
		return
	}
	step, ok := d.readStep(r)
	if !ok || !constantTimeMatch(step.csrf, r.PostFormValue("csrf")) {
		d.log.Info("account deletion refused: no valid step", "ip", ip)
		d.clearStep(w)
		d.render(w, r, http.StatusBadRequest, withApp(deletionProblemExpired, base))
		return
	}
	switch r.PostFormValue("step") {
	case "1":
		d.prove(w, r, ip, base, step)
	case "2":
		d.request(w, r, ip, base, step)
	default:
		d.clearStep(w)
		d.render(w, r, http.StatusBadRequest, withApp(deletionProblemExpired, base))
	}
}

// prove is step 1: the panel sign-in's budgets, then the proof.
func (d *AccountDeletion) prove(w http.ResponseWriter, r *http.Request, ip string, base pages.AccountDeletionView, step deletionStep) {
	// The panel sign-in's order (adminlogin.go Login): the attempt unit reserved before the password work and
	// kept only by a failure; the work unit charged whatever the outcome.
	attempt, within, first, _ := d.budgets.attempt.Reserve(ip)
	if !within {
		if first {
			d.log.Warn("account deletion rate limited", "scope", "address", "ip", ip)
		}
		d.render(w, r, http.StatusTooManyRequests, withApp(deletionProblemTooMany, base))
		return
	}
	defer attempt.Refund()
	if within, n := d.budgets.work.TryCharge(ip); !within {
		if d.budgets.work.FirstOverLimit(n) {
			d.log.Warn("account deletion rate limited", "scope", "work", "ip", ip)
		}
		d.render(w, r, http.StatusTooManyRequests, withApp(deletionProblemTooMany, base))
		return
	}
	email := strings.TrimSpace(r.PostFormValue("email"))
	owned, _, err := d.prover.ProveOwnership(r.Context(), email, r.PostFormValue("password"))
	switch {
	case errors.Is(err, adminauth.ErrBusy):
		w.Header().Set("Retry-After", "60")
		d.render(w, r, http.StatusServiceUnavailable, withApp(deletionProblemBusy, base))
		return
	case errors.Is(err, adminauth.ErrBadCredentials):
		attempt.Keep()
		d.log.Info("account deletion: the owner was not proven", "ip", ip)
		v := base
		v.State, v.CSRFToken, v.Error = pages.AccountDeletionCredentials, step.csrf, deletionErrorCredentials
		d.render(w, r, http.StatusUnauthorized, v)
		return
	case err != nil:
		d.log.Error("account deletion: proving the owner failed", "ip", ip, "err", err)
		d.render(w, r, http.StatusInternalServerError, withApp(deletionProblemServer, base))
		return
	}
	if len(owned) > accountDeletionMaxOwned {
		owned = owned[:accountDeletionMaxOwned]
	}
	next := deletionStep{}
	if next.csrf, err = newCSRFToken(); err != nil {
		d.log.Error("account deletion: minting the csrf value failed", "err", err)
		d.render(w, r, http.StatusInternalServerError, withApp(deletionProblemServer, base))
		return
	}
	v := base
	v.State = pages.AccountDeletionBusiness
	for _, o := range owned {
		next.owned = append(next.owned, deletionOwned{tenantID: o.TenantID, adminUserID: o.AdminUserID})
		v.Businesses = append(v.Businesses, pages.AccountDeletionChoice{TenantID: o.TenantID.String(), Name: o.TenantName})
	}
	value, err := d.steps.mint(next)
	if err != nil {
		d.log.Error("account deletion: minting the step failed", "err", err)
		d.render(w, r, http.StatusInternalServerError, withApp(deletionProblemServer, base))
		return
	}
	d.setStep(w, value)
	v.CSRFToken = next.csrf
	d.log.Info("account deletion: an owner was proven", "ip", ip, "businesses", len(owned))
	d.render(w, r, http.StatusOK, v)
}

// request is step 2: the business must be one the proof owns; then the request and its notices.
func (d *AccountDeletion) request(w http.ResponseWriter, r *http.Request, ip string, base pages.AccountDeletionView, step deletionStep) {
	if len(step.owned) == 0 {
		d.clearStep(w)
		d.render(w, r, http.StatusBadRequest, withApp(deletionProblemExpired, base))
		return
	}
	chosen, err := uuid.Parse(r.PostFormValue("tenant"))
	var who deletionOwned
	found := false
	for _, o := range step.owned {
		if err == nil && o.tenantID == chosen {
			who, found = o, true
		}
	}
	if !found {
		d.log.Info("account deletion refused: a business the proof does not own", "ip", ip)
		d.clearStep(w)
		d.render(w, r, http.StatusBadRequest, withApp(deletionProblemExpired, base))
		return
	}
	asked, err := d.deletions.Request(r.Context(), tenant.BusinessDeletionAsk{
		TenantID: who.tenantID, AdminUserID: who.adminUserID, TypedName: r.PostFormValue("name"),
	})
	switch {
	case errors.Is(err, tenant.ErrBusinessNameMismatch):
		v := base
		v.State, v.CSRFToken, v.Error = pages.AccountDeletionBusiness, step.csrf, deletionErrorName
		// The step carries ids only; the refusal names the business the person chose (its active owner,
		// re-read in the request's transaction), so the form offers that one again.
		v.Businesses = []pages.AccountDeletionChoice{{TenantID: who.tenantID.String(), Name: asked.TenantName}}
		d.render(w, r, http.StatusUnprocessableEntity, v)
		return
	case errors.Is(err, tenant.ErrNotOwnerAnyMore):
		d.log.Info("account deletion refused: the requester is no longer an active owner", "ip", ip, "tenant_id", who.tenantID)
		d.clearStep(w)
		d.render(w, r, http.StatusBadRequest, withApp(deletionProblemExpired, base))
		return
	case err != nil:
		d.log.Error("account deletion: the request failed", "ip", ip, "tenant_id", who.tenantID, "err", err)
		d.render(w, r, http.StatusInternalServerError, withApp(deletionProblemServer, base))
		return
	}
	d.clearStep(w)
	if !asked.Repeat {
		d.persons.Submit(r.Context(), PersonNotice{Kind: personNoticeBusinessDeletionRequested, TenantID: who.tenantID,
			AdminUserID: who.adminUserID, At: asked.At})
		d.owners.Submit(r.Context(), OwnerNotice{Kind: ownerNoticeBusinessDeletionRequest, TenantID: who.tenantID,
			RequestID: asked.RequestID, Exclude: who.adminUserID, TenantName: asked.TenantName, TenantVerified: asked.TenantVerified,
			At: asked.At, Zone: ownerZone(asked.Timezone)})
	}
	v := base
	v.State, v.Repeat = pages.AccountDeletionDone, asked.Repeat
	d.render(w, r, http.StatusOK, v)
}

func (d *AccountDeletion) render(w http.ResponseWriter, r *http.Request, status int, v pages.AccountDeletionView) {
	var c templ.Component = pages.AccountDeletion(v)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", adminCSP)
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.WriteHeader(status)
	if err := c.Render(r.Context(), w); err != nil && !errors.Is(err, context.Canceled) {
		d.log.Error("rendering the account deletion page failed", "err", err)
	}
}

// setStep, readStep and clearStep are the step cookie: HttpOnly, on the page's path alone.
func (d *AccountDeletion) setStep(w http.ResponseWriter, value string) {
	http.SetCookie(w, &http.Cookie{
		Name:     accountDeletionCookieName,
		Value:    value,
		Path:     accountDeletionPath,
		MaxAge:   accountDeletionCookieMaxAge,
		HttpOnly: true,
		Secure:   d.cookies.secure(),
		SameSite: http.SameSiteLaxMode,
	})
}

func (d *AccountDeletion) clearStep(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     accountDeletionCookieName,
		Value:    "",
		Path:     accountDeletionPath,
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   d.cookies.secure(),
		SameSite: http.SameSiteLaxMode,
	})
}

func (d *AccountDeletion) readStep(r *http.Request) (deletionStep, bool) {
	ck, err := r.Cookie(accountDeletionCookieName)
	if err != nil || ck.Value == "" {
		return deletionStep{}, false
	}
	return d.steps.parse(ck.Value)
}

// ---------------------------------------------------------------------------------------------------------
// THE STEP COOKIE: "<base64url(payload)>.<hex(mac)>", payload "1|<issued unix>|<csrf>|<tenant>:<admin>,...",
// MAC = HMAC-SHA256(key, len(payload) as 8 bytes big-endian || payload), the key derived from
// TAPPA_SESSION_HMAC_KEY under accountDeletionKeyLabel. The separators cannot occur in a field (a digit, a
// decimal, base64url, UUIDs); the length prefix removes adminChoices' concatenation ambiguity. A value older
// than accountDeletionStepTTL, from the future, malformed or badly signed parses as nothing.

// deletionOwned is one proven (business, owner row) pair.
type deletionOwned struct {
	tenantID, adminUserID uuid.UUID
}

// deletionStep is what a step cookie carries: the synchronizer token and -- after step 1 -- the proof.
type deletionStep struct {
	csrf  string
	owned []deletionOwned
}

// deletionSteps mints and parses step cookies.
type deletionSteps struct {
	key config.Key
	now func() time.Time
}

func newDeletionSteps(cfg *config.Config) (deletionSteps, error) {
	if cfg.SessionHMACKey.Len() != 32 {
		return deletionSteps{}, fmt.Errorf("handler: session hmac key must be 32 bytes, got %d", cfg.SessionHMACKey.Len())
	}
	m := hmac.New(sha256.New, cfg.SessionHMACKey.Reveal())
	_, _ = m.Write([]byte(accountDeletionKeyLabel)) // hash writes never fail (documented)
	return deletionSteps{key: config.NewKey(m.Sum(nil))}, nil
}

func (s deletionSteps) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

func (s deletionSteps) mac(payload string) []byte {
	m := hmac.New(sha256.New, s.key.Reveal())
	var n [8]byte
	binary.BigEndian.PutUint64(n[:], uint64(len(payload)))
	_, _ = m.Write(n[:])
	_, _ = m.Write([]byte(payload))
	return m.Sum(nil)
}

func (s deletionSteps) mint(st deletionStep) (string, error) {
	if st.csrf == "" || strings.ContainsAny(st.csrf, "|,:") || len(st.owned) > accountDeletionMaxOwned {
		return "", errors.New("handler: account deletion: a step that cannot be signed")
	}
	pairs := make([]string, 0, len(st.owned))
	for _, o := range st.owned {
		pairs = append(pairs, o.tenantID.String()+":"+o.adminUserID.String())
	}
	payload := strings.Join([]string{accountDeletionVersion, strconv.FormatInt(s.clock().Unix(), 10), st.csrf,
		strings.Join(pairs, ",")}, "|")
	return base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." + hex.EncodeToString(s.mac(payload)), nil
}

func (s deletionSteps) parse(value string) (deletionStep, bool) {
	enc, sig, ok := strings.Cut(value, ".")
	if !ok || len(value) > 4096 {
		return deletionStep{}, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(enc)
	if err != nil {
		return deletionStep{}, false
	}
	got, err := hex.DecodeString(sig)
	if err != nil || !hmac.Equal(got, s.mac(string(raw))) {
		return deletionStep{}, false
	}
	parts := strings.Split(string(raw), "|")
	if len(parts) != 4 || parts[0] != accountDeletionVersion || parts[2] == "" {
		return deletionStep{}, false
	}
	issued, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return deletionStep{}, false
	}
	age := s.clock().Sub(time.Unix(issued, 0))
	if age < -time.Minute || age > accountDeletionStepTTL {
		return deletionStep{}, false
	}
	st := deletionStep{csrf: parts[2]}
	if parts[3] != "" {
		for _, pair := range strings.Split(parts[3], ",") {
			t, a, ok := strings.Cut(pair, ":")
			if !ok {
				return deletionStep{}, false
			}
			tid, err1 := uuid.Parse(t)
			aid, err2 := uuid.Parse(a)
			if err1 != nil || err2 != nil {
				return deletionStep{}, false
			}
			st.owned = append(st.owned, deletionOwned{tenantID: tid, adminUserID: aid})
		}
	}
	if len(st.owned) > accountDeletionMaxOwned {
		return deletionStep{}, false
	}
	return st, true
}
