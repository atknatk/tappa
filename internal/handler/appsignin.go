package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/invite"
	"github.com/atknatk/tappa/internal/store"
)

// POST /app/v1/signin -- THE STAFF PASSWORD SIGN-IN (M16-52, ADR 0051 §2.4).
//
// The app's "Sign in" sends {"email": string, "password": string}. Success is NOT a session and NOT a
// device: for every workplace the password opens, a fresh activation invitation (origin 'password', a
// day's life) is issued and its code goes back in the answer; the app then walks the ordinary activation
// -- lookup, bind, complete -- and the phone is bound to the employer only at its first plaque, live QR
// or manager approval (ADR 0026's rule; CLAUDE.md §5).
//
// THE WIRE CONTRACT (ADR 0051 §2.4.1, [A3-N18]):
//
//	200 {"workplaces":[{"code": <43 characters of base64url>, "businessName": string}]}   1-3 entries
//	401 {"error":"signin_failed"}     every address and password that opens nothing -- ONE answer (§4.7)
//	429 {"error":"rate_limited"}      + Retry-After: a budget of this source (or of the person) is spent
//	503 {"error":"busy"}              + Retry-After: 60 -- the password work gate is full
//	404 {"error":"not_found"}         TAPPA_STAFF_PASSWORD_TENANTS empty: the route does not exist
//
// THE ORDER (ADR 0051 §2.4.1): the source's budgets, each in one locked step -- the failure budget
// RESERVED first (10 / 10 min: a request in flight holds its unit, so N simultaneous guesses cannot all
// pass it; anything but a failure gives it back), the body, then the comparisons' budget charged (30 / 10
// min, whatever the outcome; an unreadable body never reaches it) -- then adminauth.Signin (the work gate, the resolver, exactly K comparisons), then the
// decision. A failure writes staff.signin.failed into each candidate's business (target the person; at
// most 10 / 10 min per person, then ONE row saying the rest were not written -- it never locks anybody
// out) and one log line of the same name. A success issues the invitations (invite.IssueAndDeliver with
// adminauth.IssueGate: the person's 5 an hour, and the sign-in re-asked under the invitation lock).
//
// LOG LINES CARRY IDS AND FIXED WORDS ONLY (§7): never the address, the password or a code (redline R7's
// application-surface arm scans app*.go for those words).

// AppSigninPath is the route.
const AppSigninPath = "/app/v1/signin"

// The sign-in's budgets (ADR 0051 §2.5).
const (
	staffSigninFailLimit     = 10
	staffSigninFailPeriod    = 10 * time.Minute
	staffSigninReachLimit    = 30
	staffSigninReachPeriod   = 10 * time.Minute
	staffSigninAccountLimit  = 10
	staffSigninAccountPeriod = 10 * time.Minute
	// staffSigninBusyRetry is the 503's Retry-After (ADR 0051 §2.4.1).
	staffSigninBusyRetry = 60
)

// The sign-in's trail.
const (
	// ActionStaffSigninFailed is the failure's audit action AND its log line's message (ADR 0051 §2.4.7,
	// [A4-D7]: one name, so M16-62's SigNoz rules count either).
	ActionStaffSigninFailed = "staff.signin.failed"
)

// staffSigninService is the sign-in's slice of adminauth.StaffPasswords (§7).
type staffSigninService interface {
	Signin(ctx context.Context, email, password string) (adminauth.StaffSignin, error)
	IssueGate(m adminauth.StaffSigninMatch) func(ctx context.Context, q *store.Queries) error
}

// signinIssuer is the slice of invite.Manager the sign-in issues through (§7).
type signinIssuer interface {
	IssueAndDeliver(ctx context.Context, p invite.IssueParams, ch invite.Channel) (invite.Invite, error)
	ActivationContext(ctx context.Context, tenantID, employeeID uuid.UUID) (invite.Context, error)
}

// staffSignin is the route's own state, set by ServeSignin.
type staffSignin struct {
	svc     staffSigninService
	invites signinIssuer
	// The budgets: the source's failures (reserved), the source's comparisons, the person's trail rows.
	fail, reach, account *limiter
	// trail writes the failure rows off the answer (signinFailed); drained with the surface.
	trail *mailJobQueue
}

// ServeSignin turns POST /app/v1/signin on (cmd/tappa, beside the link request -- the same switch).
func (s *StaffPasswords) ServeSignin(svc staffSigninService, invites signinIssuer) error {
	switch {
	case isNil(svc):
		return errors.New("handler: nil staff sign-in service")
	case isNil(invites):
		return errors.New("handler: nil invitation issuer")
	}
	s.signin = &staffSignin{
		svc: svc, invites: invites,
		fail:    newLimiter(staffSigninFailLimit, staffSigninFailPeriod),
		reach:   newLimiter(staffSigninReachLimit, staffSigninReachPeriod),
		account: newLimiter(staffSigninAccountLimit, staffSigninAccountPeriod),
		trail:   newMailJobQueue("staff sign-in trail", staffSigninTrailSize, 1, invite.EmailSendGrace, s.log),
	}
	return nil
}

// signinServed says whether ServeSignin ran (App.Mount mounts the route only then).
func (s *StaffPasswords) signinServed() bool { return s != nil && s.signin != nil }

type appSigninRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type appSigninWorkplace struct {
	Code         string `json:"code"`
	BusinessName string `json:"businessName"`
}

type appSigninResponse struct {
	Workplaces []appSigninWorkplace `json:"workplaces"`
}

// Signin serves POST /app/v1/signin.
func (s *StaffPasswords) Signin(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context() // see checkin.go: one level of paren depth for redline R7.
	ip := clientIP(r)
	g := s.signin
	// THE SOURCE'S FAILURE BUDGET, RESERVED (Limiter.Reserve, T90): settled below -- kept on a failure,
	// given back on anything else.
	fail, within, first, _ := g.fail.Reserve(ip)
	if !within {
		if first {
			s.log.Warn("staff sign-in rate limited", "scope", "address", "ip", ip)
		}
		w.Header().Set("Retry-After", strconv.Itoa(int(staffSigninFailPeriod/time.Second)))
		writeAppError(w, appErrTooMany)
		return
	}
	defer fail.Refund() // a no-op once kept
	body, ok := readAppBody(w, r)
	if !ok {
		return
	}
	var in appSigninRequest
	if !decodeAppJSON(body, &in) {
		writeAppError(w, appErrBadRequest)
		return
	}
	// THE COMPARISONS' BUDGET: every request that will reach the work gate, whatever its outcome (a
	// body this surface cannot read never does, so it is not charged).
	if ok, n := g.reach.TryCharge(ip); !ok {
		if g.reach.FirstOverLimit(n) {
			s.log.Warn("staff sign-in rate limited", "scope", "address-work", "ip", ip)
		}
		w.Header().Set("Retry-After", strconv.Itoa(int(staffSigninReachPeriod/time.Second)))
		writeAppError(w, appErrTooMany)
		return
	}
	// FROM HERE EVERY ANSWER BUT THE 200 PAYS THE FLOOR (refuse): the work behind a failure differs with
	// the address -- the stamp reads and the second resolution run only when it has candidates -- and the
	// floor sits above all of it, so a known and an unknown address answer at the same instant.
	started := time.Now()
	refuse := func(code appError, retryAfter int) {
		if rest := staffSigninFloor - time.Since(started); rest > 0 {
			s.sleep(rest)
		}
		if retryAfter > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
		}
		writeAppError(w, code)
	}
	res, err := g.svc.Signin(ctx, in.Email, in.Password)
	switch {
	case errors.Is(err, adminauth.ErrBusy):
		refuse(appErrBusy, staffSigninBusyRetry)
		return
	case err != nil:
		// A database failure: nothing was decided. Answered as the full gate is -- try again in a
		// minute -- so the contract stays the five answers above.
		s.log.ErrorContext(ctx, "staff sign-in failed on our side", "ip", ip, "err_type", fmt.Sprintf("%T", err))
		refuse(appErrBusy, staffSigninBusyRetry)
		return
	}
	if len(res.Matches) == 0 {
		fail.Keep()
		// The trail's rows are written OFF the answer (signinFailed hands them to a queue): a row per
		// candidate would otherwise make a known address slower than an unknown one.
		s.signinFailed(ctx, ip, res.Misses)
		refuse(appErrSigninFailed, 0)
		return
	}
	places, out := s.issueForSignin(ctx, res.Matches)
	switch {
	case len(places) > 0:
		s.writeSigninJSON(w, r, appSigninResponse{Workplaces: places})
	case out.limited:
		refuse(appErrTooMany, int(time.Hour/time.Second))
	case out.failed:
		// The issue failed on our side: nothing was handed out; try again in a minute.
		refuse(appErrBusy, staffSigninBusyRetry)
	default:
		// Every workplace changed between the comparison and the issue -- a new password, a revocation,
		// the switch, the business suspended: the password no longer opens it, which is the ONE failure.
		refuse(appErrSigninFailed, 0)
	}
}

// staffSigninFloor is the instant, after the request reached the work gate, before which no answer but
// the 200 leaves (M16-52 review: flat in time, not only in body and in K). The link request's band
// (staffRequestFloor, 250 ms) is the pattern; its NUMBER cannot be reused, because a sign-in's own work
// -- K = 3 cost-12 comparisons, about 0.6-0.9 s, and a few queries -- is longer than 250 ms, and a floor
// under the work pads nothing. 1.5 s sits above it with room for load; beyond it (a slow host) both
// arms are slow alike, and the difference left is the queries' milliseconds.
const staffSigninFloor = 1500 * time.Millisecond

// staffSigninTrailSize bounds the failure rows waiting for their write (one worker); a full queue
// drops the rows with a WARN -- the log line staff.signin.failed was already written.
const staffSigninTrailSize = 32

// signinIssues is what issuing found besides the workplaces: a person's spent hourly budget, a failure
// on our side.
type signinIssues struct{ limited, failed bool }

// issueForSignin issues one invitation per workplace the password opened.
func (s *StaffPasswords) issueForSignin(ctx context.Context, matches []adminauth.StaffSigninMatch) (places []appSigninWorkplace, out signinIssues) {
	g := s.signin
	for _, m := range matches {
		ids := []any{"tenant_id", m.TenantID, "employee_id", m.EmployeeID}
		ch, err := invite.NewSigninChannel(s.audit)
		if err != nil {
			out.failed = true
			s.log.ErrorContext(ctx, "staff sign-in: building the delivery failed", ids...)
			continue
		}
		_, err = g.invites.IssueAndDeliver(ctx, invite.IssueParams{
			TenantID: m.TenantID, EmployeeID: m.EmployeeID, TTL: invite.PasswordInviteTTL,
			Origin: invite.OriginPassword, Gate: g.svc.IssueGate(m),
		}, ch)
		switch {
		case errors.Is(err, adminauth.ErrPasswordInviteLimit):
			out.limited = true
			s.log.InfoContext(ctx, "staff sign-in: no invitation", append(ids, "reason", "the person's password invitations of the hour are spent")...)
			continue
		case errors.Is(err, adminauth.ErrSigninChanged):
			s.log.InfoContext(ctx, "staff sign-in: no invitation", append(ids, "reason", "the sign-in changed since the comparison")...)
			continue
		case err != nil:
			out.failed = true
			s.log.ErrorContext(ctx, "staff sign-in: issuing the invitation failed", append(ids, "err_type", fmt.Sprintf("%T", err))...)
			continue
		}
		code := ch.CodeForApp()
		if code == "" {
			out.failed = true
			s.log.ErrorContext(ctx, "staff sign-in: the invitation was issued without a code to answer", ids...)
			continue
		}
		name := ""
		if c, err := g.invites.ActivationContext(ctx, m.TenantID, m.EmployeeID); err == nil {
			name = c.TenantName
		} else {
			s.log.ErrorContext(ctx, "staff sign-in: reading the business's name failed", append(ids, "err_type", fmt.Sprintf("%T", err))...)
		}
		s.log.InfoContext(ctx, "staff sign-in: invitation issued", ids...)
		places = append(places, appSigninWorkplace{Code: code, BusinessName: name})
	}
	return places, out
}

// staffSigninDetail is a failure row's payload: fixed words and, on the person's one rate-limited row,
// the ordinal of the first attempt not written. No address, no password.
type staffSigninDetail struct {
	Outcome        string `json:"outcome"`
	SuppressedFrom int    `json:"suppressed_from,omitempty"`
}

// signinFailed writes the failure's trail: one log line for the request, and a row in the business of
// each candidate the password did not open -- within the person's trail budget, then one row saying the
// rest are not written (it gates nothing: no lockout).
func (s *StaffPasswords) signinFailed(ctx context.Context, ip string, misses []adminauth.StaffSigninMiss) {
	s.log.InfoContext(ctx, ActionStaffSigninFailed, "ip", ip, "candidates", len(misses))
	g := s.signin
	var rows []signinRow
	for _, m := range misses {
		within, n := g.account.TryCharge(m.TenantID.String() + ":" + m.EmployeeID.String())
		d := staffSigninDetail{Outcome: "wrong_password"}
		switch {
		case within:
		case g.account.FirstOverLimit(n):
			d = staffSigninDetail{Outcome: "rate_limited", SuppressedFrom: n}
		default:
			continue
		}
		rows = append(rows, signinRow{tenantID: m.TenantID, employeeID: m.EmployeeID, d: staffPasswordDetailOf(d)})
	}
	if len(rows) == 0 {
		return
	}
	base := context.WithoutCancel(ctx)
	g.trail.offer(mailJob{
		base: base,
		run:  func(context.Context) { s.writeSigninRows(base, rows) },
		dropped: func(reason string) {
			s.log.WarnContext(base, "staff sign-in: failure rows not written", "rows", len(rows), "reason", reason)
		},
	})
}

// writeSigninRows is the trail worker's job: each row on its own bounded context. base is the request's
// context WITHOUT its cancellation (signinFailed), and each row's grace ends with the drain's budget
// (rowContext) -- the link outbox's row shape (apppassword.go linkRow).
func (s *StaffPasswords) writeSigninRows(base context.Context, rows []signinRow) {
	for _, row := range rows {
		rctx, cancel := s.signin.trail.rowContext(base)
		if _, err := s.audit.Record(rctx, audit.Event{TenantID: row.tenantID, Action: ActionStaffSigninFailed,
			Target: row.employeeID.String(), Detail: row.d}); err != nil {
			s.log.ErrorContext(rctx, audit.EventWriteFailed, "action", ActionStaffSigninFailed, "err_type", fmt.Sprintf("%T", err))
		}
		cancel()
	}
}

// signinRow is one failure row waiting for the trail's worker.
type signinRow struct {
	tenantID, employeeID uuid.UUID
	d                    staffPasswordDetail
}

// staffPasswordDetailOf adapts the failure's payload to record's (the page's) signature.
func staffPasswordDetailOf(d staffSigninDetail) staffPasswordDetail {
	return staffPasswordDetail{Outcome: d.Outcome, SuppressedFrom: d.SuppressedFrom}
}

// writeSigninJSON writes the 200 (App.writeAppJSON's shape, for a surface without an App): encoded
// first, so a failure is a clean server_error and never half a body.
func (s *StaffPasswords) writeSigninJSON(w http.ResponseWriter, r *http.Request, v appSigninResponse) {
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(v); err != nil {
		s.log.ErrorContext(r.Context(), "staff sign-in: encoding the answer failed", "err_type", fmt.Sprintf("%T", err))
		writeAppError(w, appErrServer)
		return
	}
	setAppHeaders(w)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(buf.Bytes()); err != nil {
		s.log.InfoContext(r.Context(), "staff sign-in: writing the answer failed", "err_type", fmt.Sprintf("%T", err))
	}
}
