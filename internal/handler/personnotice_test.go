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

// splitNoticeDirectory answers DIFFERENT recipients for an employee and for an administrator, and records
// which read each call made -- so a kind that reads the wrong one sends to the wrong address (M16-55).
type splitNoticeDirectory struct {
	mu            sync.Mutex
	person, admin adminauth.StaffNoticeRecipient
	reads         []string
}

func (d *splitNoticeDirectory) NoticePerson(_ context.Context, _, employee uuid.UUID) (adminauth.StaffNoticeRecipient, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.reads = append(d.reads, "person "+employee.String())
	return d.person, nil
}

func (d *splitNoticeDirectory) NoticeAdmin(_ context.Context, _, admin uuid.UUID) (adminauth.StaffNoticeRecipient, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.reads = append(d.reads, "admin "+admin.String())
	return d.admin, nil
}

// TestPersonNotices_TheBusinessDeletionReceiptReadsTheAdministrator [M16-55, review F1]: the receipt reads
// NoticeAdmin with the AdminUserID (never NoticePerson), goes to the administrator's address, links the
// page, names the business only as the read gave it, and its row targets the administrator.
func TestPersonNotices_TheBusinessDeletionReceiptReadsTheAdministrator(t *testing.T) {
	dir := &splitNoticeDirectory{
		person: adminauth.StaffNoticeRecipient{Email: "employee@example.test", BusinessName: "Wrong Read Ltd", BusinessVerified: true},
		admin:  adminauth.StaffNoticeRecipient{Email: "owner@example.test", BusinessName: "Kebab Factory", BusinessVerified: true, Timezone: "Europe/Malta"},
	}
	relay, trail := &exemptRelay{}, &fakeAudit{}
	p, err := newPersonNotices(relay, dir, staffTestBase, trail, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	n := PersonNotice{Kind: personNoticeBusinessDeletionRequested, TenantID: uuid.New(), AdminUserID: uuid.New(), EmployeeID: uuid.New(), At: time.Now()}
	p.Submit(context.Background(), n)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := p.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	if len(dir.reads) != 1 || dir.reads[0] != "admin "+n.AdminUserID.String() {
		t.Fatalf("the receipt read %v, want NoticeAdmin of the administrator only", dir.reads)
	}
	if len(relay.sent) != 1 || relay.sent[0].To != "owner@example.test" {
		t.Fatalf("the receipt went to %v, want the administrator's address", relay.sent)
	}
	m := relay.sent[0]
	if !strings.Contains(m.Text, "Kebab Factory") || strings.Contains(m.Text, "Wrong Read") || !strings.Contains(m.Text, staffTestBase+accountDeletionPath) {
		t.Errorf("the receipt does not name the business from the administrator's read or link the page:\n%s", m.Text)
	}
	if len(trail.events) != 1 || trail.events[0].Action != ActionBusinessDeletionReceiptSent || trail.events[0].Target != n.AdminUserID.String() ||
		trail.events[0].TenantID != n.TenantID {
		t.Errorf("the receipt's row is %+v, want one sent row targeting the administrator", trail.events)
	}
}
