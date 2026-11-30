package handler

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/mail"
)

// fakeNoticeDirectory answers one person's recipient.
type fakeNoticeDirectory struct {
	who adminauth.StaffNoticeRecipient
}

func (f fakeNoticeDirectory) NoticePerson(context.Context, uuid.UUID, uuid.UUID) (adminauth.StaffNoticeRecipient, error) {
	return f.who, nil
}

// NoticeAdmin answers the same recipient for an administrator's notice (M16-55).
func (f fakeNoticeDirectory) NoticeAdmin(context.Context, uuid.UUID, uuid.UUID) (adminauth.StaffNoticeRecipient, error) {
	return f.who, nil
}

// exemptRelay records SendExempt's messages.
type exemptRelay struct {
	mu   sync.Mutex
	sent []mail.Message
}

func (r *exemptRelay) SendExempt(_ context.Context, m mail.Message) (mail.Receipt, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sent = append(r.sent, m)
	return mail.Receipt{MessageID: "fake"}, nil
}

// TestPersonNotices_PasswordSet (M16-51, the card's personNotices): the "password set" notice reads the
// person's address in their business when it runs, goes through SendExempt and writes one sent row
// naming the employee and no address; past personNoticeLimit a day for one person and kind it writes an
// undelivered row and sends nothing; with e-mail off every notice is an undelivered row.
func TestPersonNotices_PasswordSet(t *testing.T) {
	waitRows := func(trail *fakeAudit, n int) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			trail.mu.Lock()
			got := len(trail.events)
			trail.mu.Unlock()
			if got >= n || time.Now().After(deadline) {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	who := adminauth.StaffNoticeRecipient{Email: "maria@example.test", EmployeeName: "Maria Borg", BusinessName: "Kebab Factory", BusinessVerified: true}
	n := PersonNotice{Kind: personNoticePasswordSet, TenantID: uuid.New(), EmployeeID: uuid.New()}

	relay, trail := &exemptRelay{}, &fakeAudit{}
	p, err := newPersonNotices(relay, fakeNoticeDirectory{who}, staffTestBase, trail, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	for range personNoticeLimit + 1 {
		p.Submit(context.Background(), n)
	}
	waitRows(trail, personNoticeLimit+1)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := p.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	sent, undelivered := 0, 0
	for _, e := range trail.events {
		switch e.Action {
		case ActionStaffPasswordNoticeSent:
			sent++
		case ActionStaffPasswordNoticeUndelivered:
			undelivered++
		}
		if e.Target != n.EmployeeID.String() || e.TenantID != n.TenantID || e.ActorID != nil {
			t.Errorf("a row not on the employee, in the business, without an actor: %+v", e)
		}
	}
	if sent != personNoticeLimit || undelivered != 1 || len(relay.sent) != personNoticeLimit {
		t.Fatalf("%d sent rows, %d undelivered, %d e-mails; want %d, 1, %d", sent, undelivered, len(relay.sent), personNoticeLimit, personNoticeLimit)
	}
	m := relay.sent[0]
	if m.To != who.Email || !strings.Contains(m.Text, "Kebab Factory") || !strings.Contains(m.Text, staffTestBase+adminauth.StaffPasswordPath) {
		t.Errorf("the notice is not addressed to the person or does not link the bare page")
	}

	off, offTrail := &exemptRelay{}, &fakeAudit{}
	q, err := newPersonNotices(nil, fakeNoticeDirectory{who}, staffTestBase, offTrail, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	q.Submit(context.Background(), n)
	waitRows(offTrail, 1)
	if err := q.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	if len(offTrail.events) != 1 || offTrail.events[0].Action != ActionStaffPasswordNoticeUndelivered || len(off.sent) != 0 {
		t.Fatalf("e-mail off: rows %v", offTrail.actions())
	}
}
