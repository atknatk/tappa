package handler

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/invite"
	"github.com/atknatk/tappa/internal/mail"
	"github.com/atknatk/tappa/web/templates/email"
)

// THE PERSON NOTICES (M16-51, ADR 0051 §2.3.6; the card defines them here, M16-52 and M16-55 add kinds).
//
// An event an EMPLOYEE must hear of at their own address -- today one kind, "your app password was set" --
// is handed to personNotices, and the request that caused it answers at once. A bounded background job
// reads the person's address and names IN THEIR BUSINESS when it runs (never from the request) and sends
// one e-mail: a queue of personNoticeQueueSize, personNoticeWorkers workers, each send inside
// invite.EmailSendGrace.
//
// THE BREAKER COUNTS IT AND NEVER REFUSES IT (Breaker.SendExempt, the password notice's rule): the
// anonymous traffic that can fill the process-wide window must not silence a notice whose job is the case
// where somebody else used the person's mailbox. Its own cap is per person and kind: personNoticeLimit a
// day, in this process's memory (TryCharge -- two jobs for one person cannot both read "allowed").
//
// 🔴 A KIND IS A ROW OF personNoticeLetters, NOT A BRANCH (ownerNoticeLetters' rule): its two audit actions
// and its renderer. Names are printed only for a VIES-verified business (ADR 0051 §2.3.6) -- the renderer's
// view takes the verdict and the email package gates the names again.
//
// EVERY OUTCOME IS AN AUDIT ROW IN THE BUSINESS (target = the employee, no actor, detail = fixed words and
// a failed send's class and code -- personNoticeDetail has no field an address could travel in): sent, or
// undelivered with its reason (e-mail off, the cap spent, no address, the address unreadable, the relay
// refusing, the queue full or closed, the drain, a panic).

// The person notices' sizes.
const (
	personNoticeQueueSize = 32
	personNoticeWorkers   = 2
	personNoticeLimit     = 5
	personNoticePeriod    = 24 * time.Hour
)

// personNoticeKind chooses a notice's audit actions and letter.
type personNoticeKind string

// personNoticePasswordSet is "your app password was set" (M16-51).
const personNoticePasswordSet personNoticeKind = "password_set"

// personNoticeBusinessDeletionRequested is the receipt of an owner's request to delete the business
// (M16-55, ADR 0051 §2.9.5): addressed to the requesting ADMINISTRATOR (PersonNotice.AdminUserID), not to
// an employee -- its letter row says so (admin).
const personNoticeBusinessDeletionRequested personNoticeKind = "business_deletion_requested"

// The "password set" notice's audit actions.
const (
	ActionStaffPasswordNoticeSent        = "staff.password_notice.sent"
	ActionStaffPasswordNoticeUndelivered = "staff.password_notice.undelivered"
)

// The business deletion receipt's audit actions (target = the requesting admin_users row).
const (
	ActionBusinessDeletionReceiptSent        = "tenant.deletion_receipt.sent"
	ActionBusinessDeletionReceiptUndelivered = "tenant.deletion_receipt.undelivered"
)

type personNoticeLetter struct {
	sent, undelivered string
	// admin says the notice's person is an administrator (AdminUserID, read by NoticeAdmin), not an
	// employee (EmployeeID, read by NoticePerson).
	admin  bool
	render func(ctx context.Context, baseURL string, r adminauth.StaffNoticeRecipient, n PersonNotice) (mail.Message, error)
}

var personNoticeLetters = map[personNoticeKind]personNoticeLetter{
	personNoticePasswordSet: {
		sent:        ActionStaffPasswordNoticeSent,
		undelivered: ActionStaffPasswordNoticeUndelivered,
		render: func(ctx context.Context, baseURL string, r adminauth.StaffNoticeRecipient, _ PersonNotice) (mail.Message, error) {
			return email.RenderStaffPasswordSet(ctx, staffPasswordPageLink(baseURL), email.StaffPasswordSetView{
				BaseURL: baseURL, EmployeeName: r.EmployeeName, BusinessName: r.BusinessName, BusinessVerified: r.BusinessVerified,
			})
		},
	},
	personNoticeBusinessDeletionRequested: {
		sent:        ActionBusinessDeletionReceiptSent,
		undelivered: ActionBusinessDeletionReceiptUndelivered,
		admin:       true,
		render: func(ctx context.Context, baseURL string, r adminauth.StaffNoticeRecipient, n PersonNotice) (mail.Message, error) {
			return email.RenderBusinessDeletionRequested(ctx, accountDeletionLink(baseURL), email.BusinessDeletionView{
				BaseURL: baseURL, BusinessName: r.BusinessName, BusinessVerified: r.BusinessVerified,
				RequestedAt: n.At, Zone: ownerZone(r.Timezone),
			})
		},
	},
}

// The fixed reasons a person notice's undelivered row carries.
const (
	personReasonOff        = "this deployment sends no e-mail, so the person was not e-mailed"
	personReasonLimited    = "too many notices of this kind to this person today, so the person was not e-mailed"
	personReasonNoAddress  = "the person has no address to send the notice to"
	personReasonReadFailed = "the person's address could not be read, so the person was not e-mailed"
	personReasonRenderFail = "the notice could not be built, so the person was not e-mailed"
	personReasonSendFailed = "the notice could not be handed to the delivery channel"
	personReasonCut        = "the notice ran out of time before the person was e-mailed"
)

// PersonNotice is one event a person hears of. It carries no address and no name: the job reads both. The
// person is an employee (EmployeeID) or -- for a kind whose letter says admin -- an administrator
// (AdminUserID). At is when the event happened (a letter that prints the day reads it).
type PersonNotice struct {
	Kind                 personNoticeKind
	TenantID, EmployeeID uuid.UUID
	AdminUserID          uuid.UUID
	At                   time.Time
}

// person is the notice's person id: the administrator's for an admin kind, the employee's otherwise.
func (n PersonNotice) person(l personNoticeLetter) uuid.UUID {
	if l.admin {
		return n.AdminUserID
	}
	return n.EmployeeID
}

// personNoticeDirectory is what a job reads, declared at the consumer (§7). *adminauth.StaffPasswords is it.
type personNoticeDirectory interface {
	NoticePerson(ctx context.Context, tenantID, employeeID uuid.UUID) (adminauth.StaffNoticeRecipient, error)
	NoticeAdmin(ctx context.Context, tenantID, adminUserID uuid.UUID) (adminauth.StaffNoticeRecipient, error)
}

// personNoticeDetail is an outcome row's payload: fixed words and a failed send's class and reply code.
type personNoticeDetail struct {
	Outcome  string `json:"outcome"`
	Kind     string `json:"kind"`
	Reason   string `json:"reason,omitempty"`
	Class    string `json:"class,omitempty"`
	SMTPCode int    `json:"smtp_code,omitempty"`
}

// PersonNotices is the queue. Build it with NewEmailPersonNotices; drain it at shutdown (Drain).
type PersonNotices struct {
	dir     personNoticeDirectory
	send    ownerNoticeSender // nil: this deployment sends no e-mail
	baseURL string
	audit   auditRecorder
	log     *slog.Logger
	limiter *limiter
	queue   *mailJobQueue
}

// NewEmailPersonNotices builds the person notices around the process-wide breaker and starts its workers.
// on says this deployment e-mails an employee's own address (TAPPA_INVITE_DELIVERY=email -- the switch of
// every letter to an employee); off, or with no breaker, nothing is sent and every notice gets a row saying
// so. With e-mail on each kind is rendered once with a probe, so a TAPPA_BASE_URL the letters cannot carry
// refuses to boot.
func NewEmailPersonNotices(sender *mail.Breaker, on bool, dir personNoticeDirectory, baseURL string, trail auditRecorder, log *slog.Logger) (*PersonNotices, error) {
	var s ownerNoticeSender
	if on && sender != nil {
		s = sender
	}
	return newPersonNotices(s, dir, baseURL, trail, log)
}

func newPersonNotices(s ownerNoticeSender, dir personNoticeDirectory, baseURL string, trail auditRecorder, log *slog.Logger) (*PersonNotices, error) {
	if isNil(dir) {
		return nil, errors.New("handler: nil person notice directory")
	}
	if isNil(trail) {
		return nil, errors.New("handler: nil person notice trail")
	}
	if log == nil {
		log = slog.Default()
	}
	if s != nil {
		for kind, l := range personNoticeLetters {
			if _, err := l.render(context.Background(), baseURL, adminauth.StaffNoticeRecipient{}, PersonNotice{Kind: kind, At: time.Now()}); err != nil {
				return nil, fmt.Errorf("handler: the %s person notice cannot be built from TAPPA_BASE_URL: %w", kind, err)
			}
		}
	}
	return &PersonNotices{
		dir: dir, send: s, baseURL: baseURL, audit: trail, log: log,
		limiter: newLimiter(personNoticeLimit, personNoticePeriod),
		queue:   newMailJobQueue("person notices", personNoticeQueueSize, personNoticeWorkers, invite.EmailSendGrace, log),
	}, nil
}

// personNoticeBudgetKey is the cap's key: the kind and the person.
func personNoticeBudgetKey(n PersonNotice, l personNoticeLetter) string {
	return "person-notice:" + string(n.Kind) + ":" + n.TenantID.String() + ":" + n.person(l).String()
}

// Submit hands one notice to the queue WITHOUT BLOCKING. It never returns an error: the event it is about
// has committed.
func (p *PersonNotices) Submit(ctx context.Context, n PersonNotice) {
	base := context.WithoutCancel(ctx)
	l, ok := personNoticeLetters[n.Kind]
	if !ok {
		p.log.ErrorContext(base, "person notice: an unknown kind was submitted; nobody was e-mailed",
			"tenant_id", n.TenantID)
		return
	}
	p.queue.offer(mailJob{
		base: base,
		run:  func(sendCtx context.Context) { p.notify(sendCtx, base, n, l) },
		dropped: func(reason string) {
			p.record(base, n, l.undelivered, personNoticeDetail{Outcome: "undelivered", Reason: reason})
		},
	})
}

// notify is one job: the cap, the person's address, the letter, the send, the row.
func (p *PersonNotices) notify(sendCtx, base context.Context, n PersonNotice, l personNoticeLetter) {
	ids := []any{"kind", string(n.Kind), "tenant_id", n.TenantID, "person_id", n.person(l)}
	undelivered := func(d personNoticeDetail) {
		d.Outcome = "undelivered"
		p.record(base, n, l.undelivered, d)
	}
	if p.send == nil {
		undelivered(personNoticeDetail{Reason: personReasonOff})
		return
	}
	if within, count := p.limiter.TryCharge(personNoticeBudgetKey(n, l)); !within {
		if p.limiter.FirstOverLimit(count) {
			p.log.WarnContext(base, "person notice rate limited", ids...)
		}
		undelivered(personNoticeDetail{Reason: personReasonLimited})
		return
	}
	read := p.dir.NoticePerson
	if l.admin {
		read = p.dir.NoticeAdmin
	}
	who, err := read(sendCtx, n.TenantID, n.person(l))
	if err != nil {
		if sendCtx.Err() != nil {
			undelivered(personNoticeDetail{Reason: personReasonCut})
			return
		}
		p.log.ErrorContext(base, "person notice: reading the person's address failed", append(ids, "err_type", fmt.Sprintf("%T", err))...)
		undelivered(personNoticeDetail{Reason: personReasonReadFailed})
		return
	}
	if who.Email == "" {
		undelivered(personNoticeDetail{Reason: personReasonNoAddress})
		return
	}
	m, err := l.render(sendCtx, p.baseURL, who, n)
	if err != nil {
		p.log.ErrorContext(base, "person notice: building the e-mail failed", ids...)
		undelivered(personNoticeDetail{Reason: personReasonRenderFail})
		return
	}
	m.To = who.Email
	receipt, err := p.send.SendExempt(sendCtx, m)
	if err != nil {
		if sendCtx.Err() != nil {
			undelivered(personNoticeDetail{Reason: personReasonCut})
			return
		}
		// THE CHANNEL'S TEXT IS NOT LOGGED: its class and reply code, or its Go type.
		d := personNoticeDetail{Reason: personReasonSendFailed}
		extra := []any{"err_type", fmt.Sprintf("%T", err)}
		if class, code, ok := sendErrorClass(err); ok {
			d.Class, d.SMTPCode = class, code
			extra = append(extra, "class", class, "smtp_code", code)
		}
		p.log.ErrorContext(base, "person notice: delivery failed", append(ids, extra...)...)
		undelivered(d)
		return
	}
	p.log.InfoContext(base, "person notice: the relay accepted the e-mail", append(ids, "message_id", receipt.MessageID)...)
	p.record(base, n, l.sent, personNoticeDetail{Outcome: "sent"})
}

// record writes one outcome row on its own bounded context: target the person (the employee, or the
// administrator for an admin kind), no actor.
func (p *PersonNotices) record(base context.Context, n PersonNotice, action string, d personNoticeDetail) {
	d.Kind = string(n.Kind)
	ctx, cancel := p.queue.rowContext(base)
	defer cancel()
	target := n.EmployeeID
	if l, ok := personNoticeLetters[n.Kind]; ok {
		target = n.person(l)
	}
	if _, err := p.audit.Record(ctx, audit.Event{TenantID: n.TenantID, Action: action, Target: target.String(), Detail: d}); err != nil {
		p.log.ErrorContext(ctx, audit.EventWriteFailed, "action", action, "err_type", fmt.Sprintf("%T", err))
	}
}

// Drain stops the queue and waits for its workers inside ctx's deadline (cmd/tappa passes ResetDrainGrace).
func (p *PersonNotices) Drain(ctx context.Context) error { return p.queue.drain(ctx) }
