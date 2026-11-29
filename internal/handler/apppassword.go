package handler

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/web/templates/email"
)

// POST /app/v1/password/request -- THE STAFF APP PASSWORD'S LINK REQUEST (M16-51, ADR 0051 §2.3.1).
//
// The app's "Forgot password? First time here?" sends {"email": string}. The answer is ONE answer: 202 with
// an empty body, never earlier than staffRequestFloor (so it sits in the [250, 300] ms band whatever was
// found), and the address that matches nobody receives nothing. The one exception is the source address's
// bucket -- 429 {"error":"rate_limited"} with Retry-After -- which is decided before the address is read,
// so it says nothing about it. A body this surface cannot read is 400 bad_request, also before the address.
//
// WHAT RUNS BEHIND THE ANSWER: adminauth.RequestLinks (the resolver, then each person in their own business
// under its lock: re-read, live link, budgets, mint) and, for each link minted, a hand-over to the link
// outbox -- the send is never on this request. A link the outbox will not take, or that cannot be sent, is
// withdrawn at once -- deleted, so neither the person's budget nor the business's counts it and the person
// may ask again at once -- and recorded undelivered. A database failure is logged with ids only and still
// answered 202 after the band: an error answer that appeared only for a matching address would be the
// oracle this route refuses.
//
// LOG LINES CARRY IDS AND FIXED WORDS ONLY (§7): never the address, the token or the link (redline R7's
// application-surface arm scans this file's name -- app*.go -- for the address words too).

// AppPasswordRequestPath is the route (the signed surface's constants are the app's and the router's).
const AppPasswordRequestPath = "/app/v1/password/request"

// staffRequestFloor is the band's lower edge (the reset form's resetRequestFloor, ADR 0049 §2.2).
const staffRequestFloor = resetRequestFloor

// ServeStaffPasswords mounts the link request on /app/v1 (cmd/tappa calls it only while
// TAPPA_STAFF_PASSWORD_TENANTS names a business; without it the route is the surface's not_found).
func (a *App) ServeStaffPasswords(s *StaffPasswords) error {
	if s == nil {
		return errors.New("handler: nil staff sign-in surface")
	}
	a.staffPasswords = s
	return nil
}

// ServesStaffPasswords says whether ServeStaffPasswords turned the route on (cmd/tappa's wiring test).
func (a *App) ServesStaffPasswords() bool { return a.staffPasswords != nil }

// PasswordRequest serves POST /app/v1/password/request.
func (s *StaffPasswords) PasswordRequest(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	// THE SOURCE BUCKETS FIRST, each in one locked step (TryCharge): the refusal is charged too.
	for _, b := range []struct {
		l      *limiter
		period time.Duration
		scope  string
	}{{s.sourceShort, staffRequestShortPeriod, "address"}, {s.sourceDay, staffRequestDayPeriod, "address-day"}} {
		if within, n := b.l.TryCharge(ip); !within {
			if b.l.FirstOverLimit(n) {
				s.log.Warn("staff link request rate limited", "scope", b.scope, "ip", ip)
			}
			w.Header().Set("Retry-After", strconv.Itoa(int(b.period/time.Second)))
			writeAppError(w, appErrTooMany)
			return
		}
	}
	body, ok := readAppBody(w, r)
	if !ok {
		return
	}
	var req struct {
		Email string `json:"email"`
	}
	if !decodeAppJSON(body, &req) {
		writeAppError(w, appErrBadRequest)
		return
	}
	// FROM HERE EVERY EXIT PAYS THE FLOOR.
	started := time.Now()
	defer func() {
		if rest := staffRequestFloor - time.Since(started); rest > 0 {
			s.sleep(rest)
		}
		setAppHeaders(w)
		w.WriteHeader(http.StatusAccepted)
	}()
	if s.send == nil {
		// This deployment sends no e-mail: nothing is resolved or minted (a link nobody can receive would
		// only block the person's next request for an hour). The same answer.
		return
	}
	res, err := s.svc.RequestLinks(r.Context(), req.Email, s.admit)
	if err != nil {
		s.log.Error("staff link request failed", "ip", ip, "err_type", fmt.Sprintf("%T", err))
		return
	}
	for _, sk := range res.Skipped {
		s.log.Info("staff link request: no link", "tenant_id", sk.TenantID, "employee_id", sk.EmployeeID, "reason", sk.Reason)
	}
	for _, g := range res.Grants {
		s.dispatch(r.Context(), g)
	}
}

// admit is the process's link budget (ADR 0051 §2.5: 100 an hour), asked inside each mint, after every
// database gate; a mint that rolls back gives its unit back.
func (s *StaffPasswords) admit() (func(bool), bool) {
	res, within, first, _ := s.process.Reserve("process")
	if !within {
		if first {
			s.log.Warn("staff link request rate limited", "scope", "process")
		}
		return nil, false
	}
	return func(kept bool) {
		if kept {
			res.Keep()
			return
		}
		res.Refund()
	}, true
}

// dispatch hands one minted link to the outbox, or -- when it will not take it -- withdraws the link and
// writes its undelivered row here.
func (s *StaffPasswords) dispatch(ctx context.Context, g adminauth.StaffLinkGrant) {
	base := context.WithoutCancel(ctx)
	s.outbox.offer(mailJob{
		base: base,
		run:  func(sendCtx context.Context) { s.deliver(sendCtx, base, g) },
		dropped: func(reason string) {
			s.withdraw(base, g)
			s.linkRow(base, g, ActionStaffPasswordLinkUndelivered, staffPasswordDetail{Outcome: "undelivered", Reason: reason})
		},
	})
}

// deliver renders and sends one link (the outbox's worker), then writes its one row. A failed send
// withdraws the link, so the person can ask again at once.
func (s *StaffPasswords) deliver(sendCtx, base context.Context, g adminauth.StaffLinkGrant) {
	ids := []any{"tenant_id", g.TenantID, "employee_id", g.EmployeeID, "link_id", g.LinkID}
	m, err := email.RenderStaffPasswordLink(sendCtx, g.Link(s.baseURL), email.StaffPasswordLinkView{
		BaseURL: s.baseURL, EmployeeName: g.EmployeeName, BusinessName: g.BusinessName, BusinessVerified: g.BusinessVerified,
		// Rounded to the minute (the verification letter's rule): the queue's milliseconds must not turn
		// "1 hour" into "59 minutes".
		ValidFor: time.Until(g.ExpiresAt).Round(time.Minute),
	})
	if err != nil {
		s.log.ErrorContext(base, "staff link: building the e-mail failed", ids...)
		s.withdraw(base, g)
		s.linkRow(base, g, ActionStaffPasswordLinkUndelivered, staffPasswordDetail{Outcome: "undelivered", Reason: "the e-mail could not be built"})
		return
	}
	m.To = g.Recipient
	m.Ref = g.LinkID.String()
	receipt, err := s.send.Send(sendCtx, m)
	if err != nil {
		d := staffPasswordDetail{Outcome: "undelivered", Reason: "the e-mail could not be handed to the delivery channel"}
		extra := []any{"err_type", fmt.Sprintf("%T", err)}
		if class, code, ok := sendErrorClass(err); ok {
			d.Class, d.SMTPCode = class, code
			extra = append(extra, "class", class, "smtp_code", code)
		}
		s.log.ErrorContext(base, "staff link: delivery failed", append(ids, extra...)...)
		s.withdraw(base, g)
		s.linkRow(base, g, ActionStaffPasswordLinkUndelivered, d)
		return
	}
	s.log.InfoContext(base, "staff link: the relay accepted the e-mail", append(ids, "message_id", receipt.MessageID)...)
	s.linkRow(base, g, ActionStaffPasswordLinkSent, staffPasswordDetail{Outcome: "sent"})
}

// withdraw deletes a link that did not leave (adminauth.Withdraw: both budgets get it back), on its own
// bounded context.
func (s *StaffPasswords) withdraw(base context.Context, g adminauth.StaffLinkGrant) {
	ctx, cancel := s.outbox.rowContext(base)
	defer cancel()
	if err := s.svc.Withdraw(ctx, g); err != nil {
		s.log.ErrorContext(base, "staff link: withdrawing an undelivered link failed", "tenant_id", g.TenantID,
			"employee_id", g.EmployeeID, "link_id", g.LinkID, "err_type", fmt.Sprintf("%T", err))
	}
}

// linkRow writes a link's one outcome row on its own bounded context: base is the request's context
// WITHOUT its cancellation (dispatch), and the row's grace ends with the drain's budget (rowContext) --
// the owners' notices' write, the same shape.
func (s *StaffPasswords) linkRow(base context.Context, g adminauth.StaffLinkGrant, action string, d staffPasswordDetail) {
	ctx, cancel := s.outbox.rowContext(base)
	defer cancel()
	d.LinkID = g.LinkID.String()
	if _, err := s.audit.Record(ctx, audit.Event{TenantID: g.TenantID, Action: action, Target: g.EmployeeID.String(), Detail: d}); err != nil {
		s.log.ErrorContext(ctx, audit.EventWriteFailed, "action", action, "err_type", fmt.Sprintf("%T", err))
	}
}
