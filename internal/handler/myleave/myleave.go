// Package myleave is the browser's own leave request page (M17-56, U5; docs/plan/m17-ik.md M17-56): GET and POST
// /me/leave on the main host, for the person whose phone carries the tap's session cookie. It does HTTP alone -- the
// session, the form, the words -- and hands the request to internal/domain/leave (request.go), which writes it, born
// pending, in one transaction marked with the requester.
//
// WHO: the tappa_session cookie, resolved by this page's own chain (the tap surface's order: the address bucket,
// Identify, the session bucket). The Requester is built here from that session alone (leave.NewRequester; this package
// is its one caller); no request value names a person or a business.
//
//	no live session (none, or revoked)   a plain page, 200, nothing read and nothing written
//	a cross-origin post                  403, a problem page, nothing written
//	a token that is not this session's   the form again with its sentence (400), nothing written
//	a refusal of the request             the form again with the person's own sentence, nothing written
//	a request written                    303 to the page, which says "Request sent."
//
// The page is separate from the tap: the tap and result screens are not touched and do not link here (CLAUDE.md §9),
// and the page links nowhere (the card's named cost, until U5's links). No logo, no accent, no script, no location
// call (§4.2). Cache-Control: no-store on every answer. LOGS carry opaque ids and a closed class word only -- never the
// type, a date or a reason (§7, M17-20's log rule).
package myleave

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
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

	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/domain/leave"
	"github.com/atknatk/tappa/internal/domain/leaverules"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/httpx"
	"github.com/atknatk/tappa/internal/session"
	"github.com/atknatk/tappa/web/templates/pages"
)

// Path is the page.
const Path = "/me/leave"

// sentQuery is the redirect's mark after a written request.
const sentQuery = "sent"

// HoursPath is My hours (internal/handler's MyHoursPath, pinned equal by its test): the page links back to it (U5 YES,
// the mutual link).
const HoursPath = "/me/hours"

// Heading is the page's heading (textHeading, GIVEN), the words My hours links to the page with (internal/handler's
// myHoursLeaveText, pinned equal by its test): one sentence, one source.
const Heading = textHeading

// maxBody bounds the form (three short fields and the token).
const maxBody = 4 << 10

// pageCSP is the tap screens' policy (one stylesheet, the layout's script, no image, forms to this origin only).
const pageCSP = "default-src 'none'; script-src 'self'; style-src 'self'; font-src 'self'; " +
	"form-action 'self'; base-uri 'none'; frame-ancestors 'none'"

// Requests is the consumer's view of leave.Service (CLAUDE.md §7).
type Requests interface {
	Request(ctx context.Context, r leave.Requester, cmd leave.RequestCmd) (uuid.UUID, error)
	OwnRequests(ctx context.Context, r leave.Requester) ([]leave.OwnRequest, error)
}

// Page serves /me/leave.
type Page struct {
	requests Requests
	cookies  session.Cookies
	sessions httpx.SessionVerifier
	limiter  *httpx.TapLimiter
	tokens   tokens
	baseURL  string
	log      *slog.Logger
}

// New wires the page: the leave service, the tap's session verifier and audit recorder (the limiter's one row per
// window), and the configuration (the cookie's codec, the session HMAC key the form token's key is derived from, the
// base URL the Origin check compares).
func New(requests Requests, sessions httpx.SessionVerifier, rec httpx.AuditRecorder, cfg *config.Config, log *slog.Logger) (*Page, error) {
	switch {
	case requests == nil:
		return nil, errors.New("myleave: nil leave requests")
	case sessions == nil:
		return nil, errors.New("myleave: nil session verifier")
	case rec == nil:
		return nil, errors.New("myleave: nil audit recorder")
	case cfg == nil:
		return nil, errors.New("myleave: nil config")
	}
	if log == nil {
		log = slog.Default()
	}
	tk, err := newTokens(cfg)
	if err != nil {
		return nil, err
	}
	p := &Page{requests: requests, cookies: session.NewCookies(cfg), sessions: sessions, tokens: tk,
		baseURL: strings.TrimRight(cfg.BaseURL, "/"), log: log}
	p.limiter = httpx.NewTapLimiter(httpx.TapLimitParams{Audit: rec, Log: log, Refused: p.tooMany})
	return p, nil
}

// Mount registers the page behind its chain, in TapLimiter's order: ByAddress -> Identify -> BySession.
func (p *Page) Mount(r chi.Router) {
	r.Group(func(r chi.Router) {
		r.Use(p.limiter.ByAddress, httpx.Identify(p.cookies, p.sessions), p.limiter.BySession)
		r.Get(Path, p.get)
		r.Post(Path, p.post)
	})
}

// who is the request's live person; ok false when the answer has been written.
func (p *Page) who(w http.ResponseWriter, r *http.Request) (httpx.Identity, bool) {
	id := httpx.IdentityOf(r)
	switch id.State {
	case httpx.SessionLive:
		return id, true
	case httpx.SessionAbsent, httpx.SessionRevoked:
		p.render(w, r, http.StatusOK, pages.MyLeaveSignedOut(signedOutView))
		return id, false
	default:
		p.log.ErrorContext(r.Context(), "my leave: the session could not be resolved", "err", id.Err)
		p.problem(w, r, http.StatusInternalServerError, problemServer)
		return id, false
	}
}

func (p *Page) get(w http.ResponseWriter, r *http.Request) {
	id, ok := p.who(w, r)
	if !ok {
		return
	}
	sent := r.URL.Query().Get(sentQuery) == "1"
	p.page(w, r, id, http.StatusOK, form{}, sent, "")
}

func (p *Page) post(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, ok := p.who(w, r)
	if !ok {
		return
	}
	// The tap's Origin rule: depth, not the defence (the session-bound token is).
	if origin := r.Header.Get("Origin"); origin != "" && origin != "null" &&
		!strings.EqualFold(strings.TrimRight(origin, "/"), p.baseURL) {
		p.log.WarnContext(ctx, "my leave: refusing a cross-origin post", "employee_id", id.EmployeeID())
		p.problem(w, r, http.StatusForbidden, problemForeign)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	if err := r.ParseForm(); err != nil {
		p.log.InfoContext(ctx, "my leave: unusable form body", "employee_id", id.EmployeeID())
		p.page(w, r, id, http.StatusBadRequest, form{}, false, textBadForm)
		return
	}
	f := form{kind: r.PostFormValue("kind"), from: r.PostFormValue("from"), through: r.PostFormValue("through")}
	if !p.tokens.verify(r.PostFormValue("token"), id.Session.ID) {
		p.log.InfoContext(ctx, "my leave: unusable form signature", "employee_id", id.EmployeeID())
		p.page(w, r, id, http.StatusBadRequest, f, false, textExpired)
		return
	}
	cmd, err := leave.ParseRequest(f.kind, f.from, f.through)
	if err != nil {
		p.page(w, r, id, http.StatusBadRequest, f, false, textBadForm)
		return
	}
	_, err = p.requests.Request(ctx, leave.NewRequester(id.TenantID(), id.EmployeeID()), cmd)
	if err == nil {
		http.Redirect(w, r, Path+"?"+sentQuery+"=1", http.StatusSeeOther)
		return
	}
	if errors.Is(err, leave.ErrNoRequester) {
		p.render(w, r, http.StatusOK, pages.MyLeaveSignedOut(signedOutView))
		return
	}
	status, sentence, class := refusalOf(err)
	if sentence == "" {
		p.log.ErrorContext(ctx, "my leave: the request failed", "employee_id", id.EmployeeID(), "err", err)
		p.problem(w, r, http.StatusInternalServerError, problemServer)
		return
	}
	// The class word alone: never the type, a date or a reason (§7).
	p.log.InfoContext(ctx, "my leave: the request was refused", "employee_id", id.EmployeeID(), "class", class)
	p.page(w, r, id, status, f, false, sentence)
}

// refusalOf is a refusal as the person is told it, with its status and its log class; "" for a failure that is not a
// refusal (500).
func refusalOf(err error) (status int, sentence, class string) {
	switch {
	case errors.Is(err, leave.ErrBeyondHorizon):
		return http.StatusBadRequest, textBeyondHorizon, "invalid"
	case errors.Is(err, leave.ErrInvalid):
		return http.StatusBadRequest, textBadForm, "invalid"
	case errors.Is(err, leave.ErrSuspended):
		return http.StatusForbidden, textSuspended, "suspended"
	case errors.Is(err, leave.ErrTypeOff):
		return http.StatusBadRequest, textTypeOff, "type_off"
	case errors.Is(err, leave.ErrOutsideEmployment):
		return http.StatusConflict, textOutside, "outside_employment"
	case errors.Is(err, tenant.ErrWeekLocked):
		return http.StatusConflict, textWeekLocked, "week_locked"
	case errors.Is(err, leave.ErrPunchesOnDay):
		return http.StatusConflict, textPunched, "punched"
	case errors.Is(err, leave.ErrOverlap):
		return http.StatusConflict, textOverlap, "overlap"
	case errors.Is(err, leave.ErrGate), errors.Is(err, leave.ErrGateWithheld):
		return http.StatusBadRequest, textGate, "gate"
	case errors.Is(err, tenant.ErrUnitChanged), errors.Is(err, tenant.ErrUnitBusy):
		return http.StatusConflict, textTryAgain, "unit_changed"
	}
	return 0, "", ""
}

// form is what the person typed, shown again with a problem.
type form struct{ kind, from, through string }

var (
	signedOutView  = pages.MyLeaveSignedOutView{Title: textTitle, Heading: textHeading, Message: textSignedOut}
	problemServer  = pages.ProblemView{Title: textProblemTitle, Message: textProblemBody, Hint: textProblemHint}
	problemForeign = pages.ProblemView{Title: textForeignTitle, Message: textForeignBody, Hint: textForeignHint}
	problemTooMany = pages.ProblemView{Title: textTooManyTitle, Message: textTooManyBody}
)

// kindWords are the kinds a request takes, in the person's words (leave.RequestCodes' order).
var kindWords = map[leaverules.Code]string{leaverules.Annual: textAnnual, leaverules.Unpaid: textUnpaid, leaverules.DayOff: textDayOff}

// stateWords are a request's state in the person's words (U5-a: a refusal is "Not approved", never why).
var stateWords = map[leave.RequestState]string{
	leave.RequestWaiting: textWaiting, leave.RequestApproved: textApproved,
	leave.RequestNotApproved: textNotApproved, leave.RequestCancelled: textCancelled,
}

// page draws the form and the person's own requests.
func (p *Page) page(w http.ResponseWriter, r *http.Request, id httpx.Identity, status int, f form, sent bool, problem string) {
	ctx := r.Context()
	requester := leave.NewRequester(id.TenantID(), id.EmployeeID())
	own, err := p.requests.OwnRequests(ctx, requester)
	if err != nil {
		p.log.ErrorContext(ctx, "my leave: reading the person's requests failed", "employee_id", id.EmployeeID(), "err", err)
		p.problem(w, r, http.StatusInternalServerError, problemServer)
		return
	}
	token, err := p.tokens.mint(id.Session.ID)
	if err != nil {
		p.log.ErrorContext(ctx, "my leave: signing the form failed", "err", err)
		p.problem(w, r, http.StatusInternalServerError, problemServer)
		return
	}
	v := pages.MyLeaveView{
		Title: textTitle, Heading: textHeading, Problem: problem, Token: token,
		TypeLabel: textTypeLabel, FromLabel: textFromLabel, ThroughLabel: textThroughLabel,
		From: f.from, Through: f.through, Submit: textSubmit, Help: textHelp,
		ListHeading: textListHeading, Empty: textEmpty, HoursHref: HoursPath, HoursText: textMyHours,
	}
	if sent && problem == "" {
		v.Sent = textSent
	}
	for _, c := range leave.RequestCodes() {
		v.Types = append(v.Types, pages.MyLeaveOption{Value: string(c), Label: kindWords[c], Selected: string(c) == f.kind})
	}
	for _, rq := range own {
		v.Requests = append(v.Requests, pages.MyLeaveRequest{Kind: kindWords[rq.Code], Dates: dates(rq.From, rq.Through), State: stateWords[rq.State]})
	}
	p.render(w, r, status, pages.MyLeave(v))
}

// dates is a request's day, or its range.
func dates(from, through workweek.Date) string {
	day := func(d workweek.Date) time.Time { return time.Date(d.Year, d.Month, d.Day, 0, 0, 0, 0, time.UTC) }
	if from == through {
		return day(from).Format("Mon 2 Jan 2006")
	}
	return day(from).Format("Mon 2 Jan") + " – " + day(through).Format("Mon 2 Jan 2006")
}

func (p *Page) tooMany(w http.ResponseWriter, r *http.Request) {
	p.problem(w, r, http.StatusTooManyRequests, problemTooMany)
}

func (p *Page) problem(w http.ResponseWriter, r *http.Request, status int, v pages.ProblemView) {
	p.render(w, r, status, pages.Problem(v))
}

// render writes one component with the headers every answer here carries.
func (p *Page) render(w http.ResponseWriter, r *http.Request, status int, c templ.Component) {
	ctx := r.Context()
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", pageCSP)
	w.WriteHeader(status)
	if err := c.Render(ctx, w); err != nil {
		// The status line is on the wire; a log line is all that is left (§7: never swallowed).
		p.log.ErrorContext(ctx, "my leave: rendering the page failed", "err", err)
	}
}

// THE FORM TOKEN: the form's synchronizer value, bound to this phone's session (claimcontext.go's construction). Its
// key is derived from the session HMAC key under its own label; it carries only the moment it was minted, and its MAC
// covers that moment and the session id, so another phone's token, a tampered one and one past tokenTTL are refused.
const (
	tokenMACLabel = "tappa/my-leave-form/v1|"
	tokenKeyLabel = "tappa/my-leave-form/v1/key-derivation"
	tokenTTL      = 2 * time.Hour
)

type tokens struct {
	key config.Key
	now func() time.Time
}

func newTokens(cfg *config.Config) (tokens, error) {
	if cfg.SessionHMACKey.Len() != 32 {
		return tokens{}, fmt.Errorf("myleave: session hmac key must be 32 bytes, got %d", cfg.SessionHMACKey.Len())
	}
	m := hmac.New(sha256.New, cfg.SessionHMACKey.Reveal())
	_, _ = m.Write([]byte(tokenKeyLabel)) // hash writes never fail (documented)
	return tokens{key: config.NewKey(m.Sum(nil))}, nil
}

func (t tokens) clock() time.Time {
	if t.now != nil {
		return t.now()
	}
	return time.Now()
}

func (t tokens) sign(issued string, sessionID uuid.UUID) []byte {
	m := hmac.New(sha256.New, t.key.Reveal())
	_, _ = m.Write([]byte(tokenMACLabel))
	_, _ = m.Write([]byte(issued))
	_, _ = m.Write([]byte("|"))
	_, _ = m.Write([]byte(sessionID.String()))
	return m.Sum(nil)
}

func (t tokens) mint(sessionID uuid.UUID) (string, error) {
	if sessionID == uuid.Nil {
		return "", errors.New("myleave: refusing to sign a form token with no session")
	}
	issued := strconv.FormatInt(t.clock().Unix(), 10)
	return issued + "." + base64.RawURLEncoding.EncodeToString(t.sign(issued, sessionID)), nil
}

// verify reports whether v is a token this session minted less than tokenTTL ago. Shape, signature, then expiry.
func (t tokens) verify(v string, sessionID uuid.UUID) bool {
	if sessionID == uuid.Nil {
		return false
	}
	issued, mac, ok := strings.Cut(v, ".")
	if !ok || issued == "" {
		return false
	}
	at, err := strconv.ParseInt(issued, 10, 64)
	if err != nil {
		return false
	}
	got, err := base64.RawURLEncoding.DecodeString(mac)
	if err != nil || subtle.ConstantTimeCompare(got, t.sign(issued, sessionID)) != 1 {
		return false
	}
	age := t.clock().Sub(time.Unix(at, 0))
	return age >= -time.Minute && age <= tokenTTL
}
