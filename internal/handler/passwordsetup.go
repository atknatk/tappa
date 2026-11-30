package handler

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/invite"
)

// THE VISIBILITY OF A PHONE SET UP BY APP SIGN-IN (M16-52, ADR 0051 §2.4.7; ADR 0049 §2.6's visibility,
// handed to origin 'password').
//
// When a PASSWORD SIGN-IN's invitation is spent -- at a plaque, a live QR screen or a manager's approval,
// in the browser or the app -- two things are told, off the request path:
//
//   - THE PERSON, at once (personNotices, kind phone_set_up): "a phone was set up with your app
//     password". The address is the business's; if it was not them, they set a new password -- which kills
//     every code the old one bought -- and tell their manager.
//   - THE OWNERS, ONCE AN HOUR AT MOST (ownerNotices, kind password_setups): the first set-up in a
//     business opens an hour; every set-up in that hour joins it; when it closes, one letter names them
//     all. The panel's two durable signals -- the People card's "Set up by app sign-in on <date>" and Odd
//     shapes' list -- do not wait for it.
//
// COUNTED LIMITS: the hour lives in this process's memory. A process that dies loses the summaries it
// was collecting (the panel's signals are unaffected: they read employee_invites); the drain hands every
// open summary to the owners' queue at once, which records it undelivered if it is already closed.
// Every consuming handler calls Activated (TestPasswordSetups_EveryConsumptionReportsIt reads them).

// passwordSetupReasonStopping is the undelivered row's reason for a set-up after the drain began.
const passwordSetupReasonStopping = "the process was stopping, so the owners' hourly summary does not include this phone"

// passwordSetupWindow is the summary's hour.
const passwordSetupWindow = time.Hour

// passwordSetupMaxNames bounds one summary's list (a business's own staff; the letter stays readable).
const passwordSetupMaxNames = 50

// passwordSetupNotifier is what a consuming handler reports a consumption to (§7).
type passwordSetupNotifier interface {
	Activated(ctx context.Context, act invite.Activation)
}

// passwordSetupDigest is one business's open hour.
type passwordSetupDigest struct {
	base  context.Context
	names []string
	// total is every set-up of the hour; names stops at passwordSetupMaxNames.
	total int
	timer interface{ Stop() bool }
}

// PasswordSetups collects the notices of phones set up by app sign-in. Build it with NewPasswordSetups;
// drain it at shutdown.
type PasswordSetups struct {
	persons personNotifier
	owners  ownerNotifier
	audit   auditRecorder
	log     *slog.Logger
	window  time.Duration
	// after is time.AfterFunc in production; a field so the summary's tests need not wait an hour.
	after func(d time.Duration, f func()) interface{ Stop() bool }

	mu      sync.Mutex
	pending map[uuid.UUID]*passwordSetupDigest
	closed  bool
}

// NewPasswordSetups wires the two queues.
func NewPasswordSetups(persons personNotifier, owners ownerNotifier, trail auditRecorder, log *slog.Logger) (*PasswordSetups, error) {
	switch {
	case isNil(persons):
		return nil, errors.New("handler: nil person notices")
	case isNil(owners):
		return nil, errors.New("handler: nil owner notices")
	case isNil(trail):
		return nil, errors.New("handler: nil audit recorder")
	}
	if log == nil {
		log = slog.Default()
	}
	return &PasswordSetups{
		persons: persons, owners: owners, audit: trail, log: log, window: passwordSetupWindow,
		after:   func(d time.Duration, f func()) interface{ Stop() bool } { return time.AfterFunc(d, f) },
		pending: map[uuid.UUID]*passwordSetupDigest{},
	}, nil
}

// Activated reports one consumption. Only a password sign-in's invitation is told; every other one
// returns at once. It never blocks and never fails: the activation has committed.
func (p *PasswordSetups) Activated(ctx context.Context, act invite.Activation) {
	if p == nil || act.Origin != invite.OriginPassword {
		return
	}
	p.persons.Submit(ctx, PersonNotice{Kind: personNoticePhoneSetUp, TenantID: act.TenantID, EmployeeID: act.EmployeeID})
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		// The drain already handed the open hours over: this set-up (a completion still in the HTTP drain)
		// joins none. Its durable trace is the owners' undelivered row, written here.
		p.log.WarnContext(ctx, "app sign-in set-up summary: the process is stopping; the owners will not hear of this one",
			"tenant_id", act.TenantID, "employee_id", act.EmployeeID)
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), ownerNoticeRecordGrace)
		defer cancel()
		row := audit.Event{TenantID: act.TenantID, Action: ActionPasswordSetupNoticeUndelivered,
			Target: act.TenantID.String(), Detail: ownerNoticeDetail{Outcome: "undelivered", Reason: passwordSetupReasonStopping}}
		if _, err := p.audit.Record(rctx, row); err != nil {
			p.log.ErrorContext(rctx, audit.EventWriteFailed, "action", row.Action, "err_type", fmt.Sprintf("%T", err))
		}
		return
	}
	defer p.mu.Unlock()
	if d, ok := p.pending[act.TenantID]; ok {
		d.total++
		if len(d.names) < passwordSetupMaxNames {
			d.names = append(d.names, act.FullName)
		}
		return
	}
	tenantID := act.TenantID
	d := &passwordSetupDigest{base: context.WithoutCancel(ctx), names: []string{act.FullName}, total: 1}
	d.timer = p.after(p.window, func() { p.flush(tenantID) })
	p.pending[tenantID] = d
}

// flush closes one business's hour and hands its summary to the owners.
func (p *PasswordSetups) flush(tenantID uuid.UUID) {
	p.mu.Lock()
	d, ok := p.pending[tenantID]
	delete(p.pending, tenantID)
	p.mu.Unlock()
	if !ok {
		return
	}
	p.submit(tenantID, d)
}

func (p *PasswordSetups) submit(tenantID uuid.UUID, d *passwordSetupDigest) {
	p.owners.Submit(d.base, OwnerNotice{
		Kind: ownerNoticePasswordSetups, TenantID: tenantID, Names: d.names, Total: d.total, At: time.Now(),
		Target: tenantID.String(),
	})
}

// Drain closes every open hour at once and hands each summary to the owners' queue (which records it
// undelivered if it is already closed). It takes no time worth bounding; ctx is the drainers' contract.
func (p *PasswordSetups) Drain(ctx context.Context) error {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	p.closed = true
	open := p.pending
	p.pending = map[uuid.UUID]*passwordSetupDigest{}
	p.mu.Unlock()
	for tenantID, d := range open {
		d.timer.Stop()
		p.submit(tenantID, d)
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("handler: app sign-in set-up summaries: %w", err)
	}
	return nil
}
