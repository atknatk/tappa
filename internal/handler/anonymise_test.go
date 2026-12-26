package handler

// anonymise_test.go -- Q13 step S6 over HTTP, without a database: the switch (404 and no word while off), the owner
// alone (head office 403, the service never reached), the card's button and marker, the confirmation page and the
// press's answers. The domain and the database are internal/domain/tenant's anonymise_db_test.go.

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/web/templates/pages"
)

// fakeAnonymiser records the commands it is given and answers err.
type fakeAnonymiser struct {
	mu    sync.Mutex
	calls []tenant.AnonymiseCommand
	err   error
}

func (f *fakeAnonymiser) Anonymise(_ context.Context, c tenant.AnonymiseCommand) (tenant.Anonymised, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, c)
	if f.err != nil {
		return tenant.Anonymised{}, f.err
	}
	return tenant.Anonymised{Fields: []string{"full_name"}}, nil
}

// anWorld is a card world with the step wired (on or off) and cardPersonHome archived.
func anWorld(t *testing.T, role string, scope permission.Scope, on bool, anonymised bool) (*cardWorld, *fakeAnonymiser) {
	t.Helper()
	svc := &fakeAnonymiser{}
	w := newCardWorldWith(t, role, scope, nil, PersonAnonymisation(svc, on))
	c := w.card.cards[cardPersonHome]
	c.Status = "deactivated"
	if anonymised {
		at := time.Now()
		c.AnonymisedAt = &at
		c.Name = pages.AnonymisedName
	}
	w.card.cards[cardPersonHome] = c
	return w, svc
}

func anPress(id string, typed string) url.Values {
	return url.Values{"id": {id}, "confirm_name": {typed}}
}

// TestAnonymise_OffIsNotFoundAndDrawsNothing: with the retention switch off -- the option given with on=false, and no
// option at all -- both routes answer 404, the service is never reached, and the owner's card of an archived person
// carries neither the button nor the step's words.
func TestAnonymise_OffIsNotFoundAndDrawsNothing(t *testing.T) {
	off, svc := anWorld(t, "owner", cardAllScope, false, false)
	bare := newCardWorld(t, "owner", cardAllScope, nil)
	c := bare.card.cards[cardPersonHome]
	c.Status = "deactivated"
	bare.card.cards[cardPersonHome] = c
	for name, w := range map[string]*cardWorld{"switched off": off, "not wired": bare} {
		if res := w.b.do(http.MethodGet, anonymiseHref(cardPersonHome), nil); res.Code != http.StatusNotFound {
			t.Errorf("%s: the confirmation page answered %d, want 404", name, res.Code)
		}
		if res := w.b.do(http.MethodPost, employeeCardAnonymiseHref, anPress(cardPersonHome.String(), "Hana Home")); res.Code != http.StatusNotFound {
			t.Errorf("%s: the press answered %d, want 404", name, res.Code)
		}
		card := w.b.do(http.MethodGet, cardHref(cardPersonHome), nil)
		if card.Code != http.StatusOK {
			t.Fatalf("CONTROL: %s: the card answered %d", name, card.Code)
		}
		body := card.Body.String()
		for _, word := range []string{employeeCardAnonymiseHref, ">" + pages.AnonymiseButton + "<", pages.AnonymisedMarker} {
			if strings.Contains(body, word) {
				t.Errorf("%s: the card carries %q while the switch is off", name, word)
			}
		}
	}
	if len(svc.calls) != 0 {
		t.Errorf("the service was reached %d times while off", len(svc.calls))
	}
}

// TestAnonymise_TheOwnerAlone: head office and a branch manager are refused both routes and the service is never
// reached; neither is drawn the button. CONTROL: the owner is drawn it.
func TestAnonymise_TheOwnerAlone(t *testing.T) {
	for _, c := range []struct {
		role  string
		scope permission.Scope
		want  int
	}{
		{"manager", cardAllScope, http.StatusForbidden},    // head office: owner-only inside
		{"manager", cardBranchScope, http.StatusForbidden}, // a branch manager: the class-1 gate
	} {
		w, svc := anWorld(t, c.role, c.scope, true, false)
		if res := w.b.do(http.MethodGet, anonymiseHref(cardPersonHome), nil); res.Code != c.want {
			t.Errorf("%s %v: the confirmation page answered %d, want %d", c.role, c.scope.Mode, res.Code, c.want)
		}
		if res := w.b.do(http.MethodPost, employeeCardAnonymiseHref, anPress(cardPersonHome.String(), "Hana Home")); res.Code != c.want {
			t.Errorf("%s %v: the press answered %d, want %d", c.role, c.scope.Mode, res.Code, c.want)
		}
		if len(svc.calls) != 0 {
			t.Errorf("%s %v: the service was reached", c.role, c.scope.Mode)
		}
		if body := w.b.do(http.MethodGet, cardHref(cardPersonHome), nil).Body.String(); strings.Contains(body, employeeCardAnonymiseHref) {
			t.Errorf("%s %v: the card draws the button", c.role, c.scope.Mode)
		}
	}
	owner, _ := anWorld(t, "owner", cardAllScope, true, false)
	body := owner.b.do(http.MethodGet, cardHref(cardPersonHome), nil).Body.String()
	if !strings.Contains(body, `href="`+anonymiseHref(cardPersonHome)+`"`) || !strings.Contains(body, ">"+pages.AnonymiseButton+"<") {
		t.Error("CONTROL: the owner's card of an archived person does not draw the button")
	}
}

// TestAnonymise_TheConfirmationAndThePress: the page names the person and asks for the name; the press hands the
// service the session's tenant and actor, the typed name and the one placeholder, and goes back to the card; a typed
// name that is not the card's comes back to the page with its sentence; an active person is refused the page.
func TestAnonymise_TheConfirmationAndThePress(t *testing.T) {
	w, svc := anWorld(t, "owner", cardAllScope, true, false)
	page := w.b.do(http.MethodGet, anonymiseHref(cardPersonHome), nil)
	if page.Code != http.StatusOK {
		t.Fatalf("the confirmation page answered %d", page.Code)
	}
	body := page.Body.String()
	for _, want := range []string{"Hana Home", pages.AnonymiseConfirmLabel, pages.AnonymiseSubmit, `name="confirm_name"`,
		pages.AnonymiseExplanation[1][:40]} {
		if !strings.Contains(body, want) {
			t.Errorf("the confirmation page does not carry %q", want)
		}
	}
	if strings.Count(body, "<h1") != 1 {
		t.Errorf("the confirmation page has %d h1, want 1", strings.Count(body, "<h1"))
	}
	res := w.b.do(http.MethodPost, employeeCardAnonymiseHref, anPress(cardPersonHome.String(), "Hana Home"))
	if res.Code != http.StatusSeeOther || res.Header().Get("Location") != cardHref(cardPersonHome)+"&done=anonymised" {
		t.Fatalf("the press answered %d to %q", res.Code, res.Header().Get("Location"))
	}
	if len(svc.calls) != 1 {
		t.Fatalf("the service was reached %d times", len(svc.calls))
	}
	got := svc.calls[0]
	if got.TenantID != panelTestTenant || got.ActorID != panelTestAdmin || got.EmployeeID != cardPersonHome ||
		got.ConfirmName != "Hana Home" || got.Placeholder != pages.AnonymisedName || got.Actor == nil {
		t.Errorf("the service was given %+v", got)
	}

	svc.err = tenant.ErrAnonymiseNameMismatch
	res = w.b.do(http.MethodPost, employeeCardAnonymiseHref, anPress(cardPersonHome.String(), "Somebody Else"))
	if res.Code != http.StatusSeeOther || res.Header().Get("Location") != anonymiseHref(cardPersonHome)+"&problem=name" {
		t.Fatalf("a mismatch answered %d to %q", res.Code, res.Header().Get("Location"))
	}
	again := w.b.do(http.MethodGet, anonymiseHref(cardPersonHome)+"&problem=name", nil).Body.String()
	if !strings.Contains(again, pages.AnonymiseNameMismatch[:30]) || !strings.Contains(again, `aria-invalid="true"`) {
		t.Error("the page after a mismatch does not say so")
	}
	for err, want := range map[error]int{
		tenant.ErrAnonymiseActive:       http.StatusConflict,
		tenant.ErrAlreadyAnonymised:     http.StatusConflict,
		tenant.ErrUnknownEmployee:       http.StatusNotFound,
		tenant.ErrAnonymiseNotPermitted: http.StatusForbidden,
		tenant.ErrOwnLinkedRow:          http.StatusForbidden,
	} {
		svc.err = err
		if res := w.b.do(http.MethodPost, employeeCardAnonymiseHref, anPress(cardPersonHome.String(), "Hana Home")); res.Code != want {
			t.Errorf("%v answered %d, want %d", err, res.Code, want)
		}
	}

	active := w.card.cards[cardPersonHome]
	active.Status = "active"
	w.card.cards[cardPersonHome] = active
	if res := w.b.do(http.MethodGet, anonymiseHref(cardPersonHome), nil); res.Code != http.StatusConflict {
		t.Errorf("an active person's confirmation page answered %d, want 409", res.Code)
	}
}

// TestAnonymise_TheCardOfAnAnonymisedPerson: the marker and the placeholder name; no edit, no archive control, no
// button; the confirmation page is refused (409).
func TestAnonymise_TheCardOfAnAnonymisedPerson(t *testing.T) {
	w, _ := anWorld(t, "owner", cardAllScope, true, true)
	body := w.b.do(http.MethodGet, cardHref(cardPersonHome)+"&done=anonymised", nil).Body.String()
	for _, want := range []string{">" + pages.AnonymisedMarker + "<", pages.AnonymisedName, pages.AnonymiseDoneHeading} {
		if !strings.Contains(body, want) {
			t.Errorf("the anonymised card does not carry %q", want)
		}
	}
	for _, not := range []string{cardEditHref(cardPersonHome), "Bring them back", employeeCardAnonymiseHref} {
		if strings.Contains(body, not) {
			t.Errorf("the anonymised card carries %q", not)
		}
	}
	if res := w.b.do(http.MethodGet, anonymiseHref(cardPersonHome), nil); res.Code != http.StatusConflict {
		t.Errorf("the confirmation page of an anonymised person answered %d, want 409", res.Code)
	}
}
