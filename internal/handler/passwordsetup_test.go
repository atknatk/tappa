package handler

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/invite"
	"github.com/atknatk/tappa/web/templates/email"
)

// passwordsetup_test.go -- [H52-g] (M16-52, ADR 0051 §2.4.7): a phone set up with a password sign-in's
// invitation tells the person at once and the owners once an hour; an employer's invitation tells
// nobody; every consuming handler reports to it.

// fakeOwnerNotices records the owners' notices submitted.
type fakeOwnerNotices struct {
	mu      sync.Mutex
	notices []OwnerNotice
}

func (f *fakeOwnerNotices) Submit(_ context.Context, n OwnerNotice) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.notices = append(f.notices, n)
}

func (f *fakeOwnerNotices) all() []OwnerNotice {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]OwnerNotice(nil), f.notices...)
}

// manualTimer is a timer the test fires by hand.
type manualTimer struct {
	mu      sync.Mutex
	f       func()
	stopped bool
}

func (m *manualTimer) Stop() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	was := !m.stopped
	m.stopped = true
	return was
}

func (m *manualTimer) fire() {
	m.mu.Lock()
	f, stopped := m.f, m.stopped
	m.mu.Unlock()
	if !stopped {
		f()
	}
}

// TestPasswordSetups_H52g_ThePersonAtOnceTheOwnersHourly is [H52-g]: each password-sign-in set-up hands
// the person a phone_set_up notice; the first in a business opens an hour, the rest join it, and when it
// closes ONE owners' notice names them all (targeting the business); a second business has its own hour;
// an employer's invitation tells nobody; the drain hands an open hour over at once.
func TestPasswordSetups_H52g_ThePersonAtOnceTheOwnersHourly(t *testing.T) {
	persons, owners, trail := &fakePersonNotices{}, &fakeOwnerNotices{}, &fakeAudit{}
	p, err := NewPasswordSetups(persons, owners, trail, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	var timers []*manualTimer
	var windows []time.Duration
	p.after = func(d time.Duration, f func()) interface{ Stop() bool } {
		m := &manualTimer{f: f}
		timers, windows = append(timers, m), append(windows, d)
		return m
	}
	a, b := uuid.New(), uuid.New()
	ctx := context.Background()
	act := func(tenantID uuid.UUID, name, origin string) invite.Activation {
		return invite.Activation{Context: invite.Context{TenantID: tenantID, EmployeeID: uuid.New(), FullName: name, Origin: origin}}
	}
	p.Activated(ctx, act(a, "Maria Borg", invite.OriginPassword))
	p.Activated(ctx, act(a, "Joe Camilleri", invite.OriginPassword))
	p.Activated(ctx, act(a, "Rita Vella", invite.OriginEmployer))
	p.Activated(ctx, act(b, "Anna Zammit", invite.OriginPassword))
	if len(persons.notices) != 3 {
		t.Fatalf("%d person notice(s), want 3 (one per password set-up, none for the employer's)", len(persons.notices))
	}
	for _, n := range persons.notices {
		if n.Kind != personNoticePhoneSetUp {
			t.Errorf("a person notice of kind %q", n.Kind)
		}
	}
	if len(timers) != 2 || windows[0] != time.Hour {
		t.Fatalf("%d hour(s) opened (%v), want 2 of an hour", len(timers), windows)
	}
	if len(owners.all()) != 0 {
		t.Fatal("the owners heard before the hour closed")
	}
	timers[0].fire()
	got := owners.all()
	if len(got) != 1 || got[0].Kind != ownerNoticePasswordSetups || got[0].TenantID != a || got[0].Target != a.String() ||
		strings.Join(got[0].Names, ",") != "Maria Borg,Joe Camilleri" {
		t.Fatalf("the first hour's summary = %+v", got)
	}
	// A set-up after the hour closed opens a new one.
	p.Activated(ctx, act(a, "Paul Grech", invite.OriginPassword))
	if len(timers) != 3 {
		t.Fatalf("a set-up after the hour opened %d hour(s) in all, want 3", len(timers))
	}
	if err := p.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	got = owners.all()
	if len(got) != 3 {
		t.Fatalf("after the drain %d summary(ies), want 3 (b's and a's second, handed over at once)", len(got))
	}
	p.Activated(ctx, act(a, "Late", invite.OriginPassword))
	if len(owners.all()) != 3 || len(timers) != 3 {
		t.Error("a set-up after the drain opened an hour")
	}
	// ...and leaves a durable trace instead of only a WARN (the review's shutdown finding).
	var stopped []string
	for _, e := range trail.events {
		if e.Action == ActionPasswordSetupNoticeUndelivered && e.Target == a.String() {
			stopped = append(stopped, e.Detail.(ownerNoticeDetail).Reason)
		}
	}
	if len(stopped) != 1 || stopped[0] != passwordSetupReasonStopping {
		t.Errorf("a set-up after the drain wrote %v, want one undelivered row", stopped)
	}
	// The letters render (the summary through the owners' renderer, the person's through theirs).
	if _, err := ownerNoticeLetters[ownerNoticePasswordSetups].render(ctx, staffTestBase, got[0]); err != nil {
		t.Errorf("the summary does not render: %v", err)
	}
	if _, err := email.RenderStaffPhoneSetUp(ctx, staffPasswordPageLink(staffTestBase), email.StaffPhoneSetUpView{BaseURL: staffTestBase}); err != nil {
		t.Errorf("the person's notice does not render: %v", err)
	}
}

// TestPasswordSetups_EveryConsumptionReportsIt reads this package's source (go/ast): every function that
// calls one of the invitation manager's consuming methods (Activate, ActivateApproved, ActivateDevice,
// ActivateDeviceApproved) reaches passwordSetup -- itself or through the functions it calls -- so no
// completion path, browser or app, can skip the person's and the owners' notice. MUTANT (measured):
// remove the call from recordDeviceActivation -- red.
func TestPasswordSetups_EveryConsumptionReportsIt(t *testing.T) {
	consuming := map[string]bool{"Activate": true, "ActivateApproved": true, "ActivateDevice": true, "ActivateDeviceApproved": true}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	callsOf := map[string][]string{}
	var consumers []string
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(fset, name, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			key := fn.Name.Name
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				c, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				switch f := c.Fun.(type) {
				case *ast.SelectorExpr:
					callsOf[key] = append(callsOf[key], f.Sel.Name)
					// a.invites.<Consuming>(...): the receiver chain ends in "invites".
					if inner, ok := f.X.(*ast.SelectorExpr); ok && inner.Sel.Name == "invites" && consuming[f.Sel.Name] {
						consumers = append(consumers, key)
					}
				case *ast.Ident:
					callsOf[key] = append(callsOf[key], f.Name)
				}
				return true
			})
		}
	}
	var reaches func(name string, seen map[string]bool) bool
	reaches = func(name string, seen map[string]bool) bool {
		if name == "passwordSetup" {
			return true
		}
		if seen[name] {
			return false
		}
		seen[name] = true
		for _, c := range callsOf[name] {
			if reaches(c, seen) {
				return true
			}
		}
		return false
	}
	if len(consumers) < 4 {
		t.Fatalf("found %d consuming call site(s) %v; the walk is reading the wrong thing", len(consumers), consumers)
	}
	for _, c := range consumers {
		if !reaches(c, map[string]bool{}) {
			t.Errorf("%s consumes an invitation and never reaches passwordSetup: a phone set up by app sign-in there tells nobody", c)
		}
	}
	t.Logf("consuming call sites: %v", consumers)
}

// TestPasswordSetups_ASummaryPastTheListCarriesTheTrueCount: past passwordSetupMaxNames set-ups in one
// hour the summary lists the first ones and says how many there were in all (the review's finding 5).
func TestPasswordSetups_ASummaryPastTheListCarriesTheTrueCount(t *testing.T) {
	owners := &fakeOwnerNotices{}
	p, err := NewPasswordSetups(&fakePersonNotices{}, owners, &fakeAudit{}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	var fire func()
	p.after = func(_ time.Duration, f func()) interface{ Stop() bool } { fire = f; return &manualTimer{f: f} }
	tenantID := uuid.New()
	for range passwordSetupMaxNames + 7 {
		p.Activated(context.Background(), invite.Activation{Context: invite.Context{TenantID: tenantID, EmployeeID: uuid.New(),
			FullName: "Maria Borg", Origin: invite.OriginPassword}})
	}
	fire()
	got := owners.all()
	if len(got) != 1 || len(got[0].Names) != passwordSetupMaxNames || got[0].Total != passwordSetupMaxNames+7 {
		t.Fatalf("the summary carries %d name(s) and a total of %d, want %d and %d", len(got[0].Names), got[0].Total, passwordSetupMaxNames, passwordSetupMaxNames+7)
	}
	m, err := ownerNoticeLetters[ownerNoticePasswordSetups].render(context.Background(), staffTestBase, got[0])
	if err != nil {
		t.Fatal(err)
	}
	if want := "In the last hour, 57 phones were set up"; !strings.Contains(m.Text, want) || !strings.Contains(m.Text, "The first 50 are listed here") {
		t.Errorf("the letter does not say the true count and the cut: %q", m.Text)
	}
}
