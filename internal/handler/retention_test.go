package handler

// retention_test.go -- Q13 step S7 over HTTP, without a database: the switch (404, no link and the People page's bytes
// while off), the owner alone (head office 403, a branch manager the class-1 refusal, the service never reached), the
// confirmation page and the press's answers. The domain and the database are internal/domain/tenant's
// retention_db_test.go.

import (
	"bytes"
	"context"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/web/templates/pages"
)

// fakeRetention answers reach (or reachErr) and records the presses it is given, answering done (or err).
type fakeRetention struct {
	mu       sync.Mutex
	reach    tenant.RetentionReach
	reachErr error
	asked    []int
	calls    []tenant.RetentionCommand
	done     tenant.RetentionDone
	err      error
}

func (f *fakeRetention) RetentionReach(_ context.Context, _ uuid.UUID, afterDays int) (tenant.RetentionReach, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, afterDays)
	return f.reach, f.reachErr
}

func (f *fakeRetention) AnonymisePastRetention(_ context.Context, c tenant.RetentionCommand) (tenant.RetentionDone, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, c)
	return f.done, f.err
}

func (f *fakeRetention) reached() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.asked) + len(f.calls)
}

const rtDays = 365

func rtPress(typed string) url.Values { return url.Values{"confirm_count": {typed}} }

// TestRetention_OffIsNotFoundAndDrawsNothing: with the retention switch off -- the option with on=false, the option
// with a period below one day, and no option at all -- both routes answer 404, the service is never reached, and the
// owner's People page carries neither the link nor its words.
func TestRetention_OffIsNotFoundAndDrawsNothing(t *testing.T) {
	svc := &fakeRetention{reach: tenant.RetentionReach{Eligible: 3}}
	for name, opts := range map[string][]AdminAuthOption{
		"switched off": {RetentionAction(svc, rtDays, false)},
		"zero days":    {RetentionAction(svc, 0, true)},
		"not wired":    nil,
	} {
		b := scopeGoldenPanelWith(t, "owner", cardAllScope, opts...)
		if res := b.do(http.MethodGet, employeesRetentionHref, nil); res.Code != http.StatusNotFound {
			t.Errorf("%s: the confirmation page answered %d, want 404", name, res.Code)
		}
		if res := b.do(http.MethodPost, employeesRetentionHref, rtPress("3")); res.Code != http.StatusNotFound {
			t.Errorf("%s: the press answered %d, want 404", name, res.Code)
		}
		people := b.do(http.MethodGet, employeesHref, nil)
		if people.Code != http.StatusOK {
			t.Fatalf("CONTROL: %s: People answered %d", name, people.Code)
		}
		body := people.Body.String()
		for _, word := range []string{employeesRetentionHref, pages.RetentionLink} {
			if strings.Contains(body, word) {
				t.Errorf("%s: People carries %q while the switch is off", name, word)
			}
		}
	}
	if n := svc.reached(); n != 0 {
		t.Errorf("the service was reached %d times while off", n)
	}
}

// TestRetention_TheOwnerAlone: head office and a branch manager are refused both routes and the service is never
// reached; neither is drawn the link. CONTROL: the owner is drawn it.
func TestRetention_TheOwnerAlone(t *testing.T) {
	for _, c := range []struct {
		name  string
		scope permission.Scope
		word  string
	}{
		{"head office", cardAllScope, pages.AnonymiseOwnerTitle},
		{"a branch manager", cardBranchScope, "Your sign-in manages your own branch"},
	} {
		svc := &fakeRetention{reach: tenant.RetentionReach{Eligible: 3}}
		w := newCardWorldWith(t, "manager", c.scope, nil, RetentionAction(svc, rtDays, true))
		if res := w.b.do(http.MethodGet, employeesRetentionHref, nil); res.Code != http.StatusForbidden {
			t.Errorf("%s: the confirmation page answered %d, want 403", c.name, res.Code)
		}
		if res := w.b.do(http.MethodPost, employeesRetentionHref, rtPress("3")); res.Code != http.StatusForbidden {
			t.Errorf("%s: the press answered %d, want 403", c.name, res.Code)
		}
		if body := w.b.do(http.MethodGet, employeesRetentionHref, nil).Body.String(); !strings.Contains(body, c.word) {
			t.Errorf("%s: the refusal does not say %q", c.name, c.word)
		}
		if n := svc.reached(); n != 0 {
			t.Errorf("%s: the service was reached %d times", c.name, n)
		}
	}
	head := scopeGoldenPanelWith(t, "manager", cardAllScope, RetentionAction(&fakeRetention{}, rtDays, true))
	if body := head.do(http.MethodGet, employeesHref, nil).Body.String(); strings.Contains(body, employeesRetentionHref) {
		t.Error("head office's People page draws the link")
	}
	owner := scopeGoldenPanelWith(t, "owner", cardAllScope, RetentionAction(&fakeRetention{}, rtDays, true))
	body := owner.do(http.MethodGet, employeesHref, nil).Body.String()
	if !strings.Contains(body, `href="`+employeesRetentionHref+`"`) || !strings.Contains(body, ">"+pages.RetentionLink+"<") {
		t.Error("CONTROL: the owner's People page does not draw the link while the switch is on")
	}
}

// TestRetention_ThePageAndThePress: the page asks the service with the configured period, says how many and why, the
// undated sentence and the form; the press hands the service the session's tenant and actor, the period, the typed
// number and the one placeholder, and answers the result page re-read; every refusal has its answer.
func TestRetention_ThePageAndThePress(t *testing.T) {
	svc := &fakeRetention{reach: tenant.RetentionReach{Eligible: 3, Undated: 2, AtPartnerSites: true, EverConnected: true}}
	w := newCardWorldWith(t, "owner", cardAllScope, nil, RetentionAction(svc, rtDays, true))
	page := w.b.do(http.MethodGet, employeesRetentionHref, nil)
	if page.Code != http.StatusOK {
		t.Fatalf("the confirmation page answered %d", page.Code)
	}
	body := page.Body.String()
	for _, want := range []string{pages.RetentionCount(3, rtDays), pages.RetentionUndated(2), pages.RetentionConfirmLabel,
		pages.RetentionSubmit, `name="confirm_count"`, pages.RetentionExplanation[1][:40], pages.RetentionGroupNote[:40],
		pages.AnonymiseConnectedNote} {
		if !strings.Contains(body, want) {
			t.Errorf("the confirmation page does not carry %q", want)
		}
	}
	if strings.Count(body, "<h1") != 1 {
		t.Errorf("the confirmation page has %d h1, want 1", strings.Count(body, "<h1"))
	}
	if len(svc.asked) != 1 || svc.asked[0] != rtDays {
		t.Errorf("the page asked for %v, want the period once", svc.asked)
	}

	svc.done = tenant.RetentionDone{Anonymised: 3}
	svc.reach = tenant.RetentionReach{}
	res := w.b.do(http.MethodPost, employeesRetentionHref, rtPress("3"))
	if res.Code != http.StatusOK {
		t.Fatalf("the press answered %d", res.Code)
	}
	if got := res.Body.String(); !strings.Contains(got, pages.RetentionDoneHeading) || !strings.Contains(got, pages.RetentionDone(3)) ||
		!strings.Contains(got, pages.RetentionNobodyTitle) || strings.Contains(got, `name="confirm_count"`) {
		t.Error("the result page does not say what the press did and that nobody is left")
	}
	if len(svc.calls) != 1 {
		t.Fatalf("the service was pressed %d times", len(svc.calls))
	}
	got := svc.calls[0]
	if got.TenantID != panelTestTenant || got.ActorID != panelTestAdmin || got.AfterDays != rtDays ||
		got.ConfirmCount != "3" || got.Placeholder != pages.AnonymisedName || got.Actor == nil {
		t.Errorf("the service was given %+v", got)
	}

	svc.reach = tenant.RetentionReach{Eligible: 4}
	svc.err = tenant.ErrRetentionCountMismatch
	res = w.b.do(http.MethodPost, employeesRetentionHref, rtPress("3"))
	if again := res.Body.String(); res.Code != http.StatusConflict || !strings.Contains(again, pages.RetentionCountMismatch[:30]) ||
		!strings.Contains(again, `aria-invalid="true"`) || !strings.Contains(again, pages.RetentionCount(4, rtDays)) {
		t.Errorf("a mismatch answered %d without its sentence and the new count", res.Code)
	}
	for err, want := range map[error]int{
		tenant.ErrRetentionNobody:       http.StatusConflict,
		tenant.ErrRetentionBusy:         http.StatusConflict,
		tenant.ErrAnonymiseNotPermitted: http.StatusForbidden,
		tenant.ErrOwnLinkedRow:          http.StatusForbidden,
	} {
		svc.err = err
		if res := w.b.do(http.MethodPost, employeesRetentionHref, rtPress("4")); res.Code != want {
			t.Errorf("%v answered %d, want %d", err, res.Code, want)
		}
	}
}

// TestRetentionGolden_OffKeepsThePeoplePagesBytes: with the step wired and its switch off (and for head office with it
// on), the People page and its card are byte for byte M17-04's goldens (testdata/m1704) -- S7 adds nothing to a page
// it does not offer the step on. CONTROL: the owner's page with the switch on is not.
func TestRetentionGolden_OffKeepsThePeoplePagesBytes(t *testing.T) {
	for _, c := range []struct {
		name, role, golden string
		on                 bool
	}{
		{"owner, off", "owner", "owner", false},
		{"head office, on", "manager", "headoffice", true},
	} {
		b := scopeGoldenPanelWith(t, c.role, cardAllScope, RetentionAction(&fakeRetention{}, rtDays, c.on))
		for _, p := range scopeGoldenPages()[:2] {
			res := b.do(http.MethodGet, p.href, nil)
			if res.Code != http.StatusOK {
				t.Fatalf("%s %s: %d", c.name, p.name, res.Code)
			}
			want, err := os.ReadFile(filepath.Join("testdata", "m1704", p.name+"-"+c.golden+".html"))
			if err != nil {
				t.Fatal(err)
			}
			if got := scopeGoldenMask(res.Body.Bytes()); !bytes.Equal(got, want) {
				t.Errorf("%s %s: the page is not the golden (%d bytes, golden %d)", c.name, p.name, len(got), len(want))
			}
		}
	}
	b := scopeGoldenPanelWith(t, "owner", cardAllScope, RetentionAction(&fakeRetention{}, rtDays, true))
	want, err := os.ReadFile(filepath.Join("testdata", "m1704", "people-owner.html"))
	if err != nil {
		t.Fatal(err)
	}
	if got := scopeGoldenMask(b.do(http.MethodGet, employeesHref, nil).Body.Bytes()); bytes.Equal(got, want) {
		t.Error("CONTROL: the owner's People page with the switch on is the golden -- the comparison cannot see the link")
	}
}
