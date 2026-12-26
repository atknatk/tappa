package handler

// anonymise_test.go -- Q13 step S6 over HTTP, without a database: the switch (404 and no word while off), the owner
// alone (head office 403, the service never reached), the card's button and marker, the confirmation page and the
// press's answers. The domain and the database are internal/domain/tenant's anonymise_db_test.go.

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/web/templates/pages"
)

// fakeAnonymiser records the commands it is given and answers err; AnonymiseCosts answers costs (or costsErr) and
// records who was asked about.
type fakeAnonymiser struct {
	mu       sync.Mutex
	calls    []tenant.AnonymiseCommand
	err      error
	costs    tenant.AnonymiseCosts
	costsErr error
	asked    [][2]uuid.UUID
}

func (f *fakeAnonymiser) AnonymiseCosts(_ context.Context, tenantID, employeeID uuid.UUID) (tenant.AnonymiseCosts, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, [2]uuid.UUID{tenantID, employeeID})
	return f.costs, f.costsErr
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

// TestAnonymise_TheTwoConditionalCosts (security M2, lens B1; per person since the delta's MEDIUM-1/2): the group
// sentence is drawn exactly when a record of the person is at a partner's site, the connected-system sentence exactly
// when their feed events carry a reference or code OR the business ever had a connected system -- every combination,
// the read asked with the session's tenant and the page's person. The read failing fails the page (500) rather than
// drawing it without the cost.
func TestAnonymise_TheTwoConditionalCosts(t *testing.T) {
	for _, c := range []tenant.AnonymiseCosts{
		{}, {AtPartnerSites: true}, {InFeed: true}, {EverConnected: true}, {InFeed: true, EverConnected: true},
		{AtPartnerSites: true, InFeed: true}, {AtPartnerSites: true, EverConnected: true},
		{AtPartnerSites: true, InFeed: true, EverConnected: true},
	} {
		w, svc := anWorld(t, "owner", cardAllScope, true, false)
		svc.costs = c
		page := w.b.do(http.MethodGet, anonymiseHref(cardPersonHome), nil)
		if page.Code != http.StatusOK {
			t.Fatalf("%+v: the page answered %d", c, page.Code)
		}
		body := page.Body.String()
		if got := strings.Contains(body, pages.AnonymiseGroupNote); got != c.AtPartnerSites {
			t.Errorf("%+v: the group sentence drawn %v", c, got)
		}
		if got, want := strings.Contains(body, pages.AnonymiseConnectedNote), c.InFeed || c.EverConnected; got != want {
			t.Errorf("%+v: the connected-system sentence drawn %v, want %v", c, got, want)
		}
		if len(svc.asked) != 1 || svc.asked[0] != [2]uuid.UUID{panelTestTenant, cardPersonHome} {
			t.Errorf("%+v: AnonymiseCosts was asked %v", c, svc.asked)
		}
		if !strings.Contains(body, pages.AnonymiseExplanation[2][:40]) {
			t.Errorf("CONTROL: %+v: the explanation is not drawn", c)
		}
	}
	w, svc := anWorld(t, "owner", cardAllScope, true, false)
	svc.costsErr = errors.New("the costs read failed")
	if res := w.b.do(http.MethodGet, anonymiseHref(cardPersonHome), nil); res.Code != http.StatusInternalServerError {
		t.Errorf("a failed costs read answered %d, want 500", res.Code)
	}
}

// TestAnonymise_AnAnonymisedCardTakesNoWrite (security M1, lens B2): the edit page of an anonymised person is the
// "Already anonymised" page (409) for head office as for the owner, and every card write the domain refuses with
// tenant.ErrAlreadyAnonymised is that page too -- never a 500, never "saved".
func TestAnonymise_AnAnonymisedCardTakesNoWrite(t *testing.T) {
	for _, role := range []string{"owner", "manager"} {
		w, _ := anWorld(t, role, cardAllScope, true, true)
		res := w.b.do(http.MethodGet, cardEditHref(cardPersonHome), nil)
		if res.Code != http.StatusConflict || !strings.Contains(res.Body.String(), pages.AnonymiseAlreadyTitle) {
			t.Errorf("%s: the edit page of an anonymised person answered %d", role, res.Code)
		}
		w.card.setErr = tenant.ErrAlreadyAnonymised
		form := url.Values{"id": {cardPersonHome.String()}, "full_name": {"Back Again"}, "fixed_hours": {"10"},
			"pay_type": {"daily"}, "start_date": {"2026-01-05"}, "nickname": {"x"}}
		for _, path := range []string{employeeCardNameHref, employeeCardEmploymentHref, employeeCardPersonalHref, employeeCardPayHref} {
			res := w.b.do(http.MethodPost, path, form)
			if res.Code != http.StatusConflict || !strings.Contains(res.Body.String(), pages.AnonymiseAlready) {
				t.Errorf("%s: POST %s on an anonymised person answered %d, want 409 and the sentence", role, path, res.Code)
			}
		}
	}
	w, _ := anWorld(t, "owner", cardAllScope, true, false)
	if res := w.b.do(http.MethodGet, cardEditHref(cardPersonHome), nil); res.Code != http.StatusOK {
		t.Errorf("CONTROL: the edit page of an archived, not anonymised person answered %d", res.Code)
	}
}

// TestAnonymise_TheUnarchiveRefusalIsItsPage (lens B6): the domain's tenant.ErrUnarchiveAnonymised is 409 with the
// step's own page (problemUnarchiveAnon) -- not a roster word, not a 500.
func TestAnonymise_TheUnarchiveRefusalIsItsPage(t *testing.T) {
	person := uuid.New()
	home := panelTestLocation
	staff := &fakeStaff{person: &tenant.Person{ID: person, Name: pages.AnonymisedName, Status: "deactivated",
		LocationID: &home, LocationName: "Alpha", Anonymised: true}}
	staff.unarchiveErr = tenant.ErrUnarchiveAnonymised
	b := panelBrowserWithActions(t, staff, &fakeInviter{})
	c, err := newAdminConfirm(adminTestConfig())
	if err != nil {
		t.Fatal(err)
	}
	v, err := c.mint(confirmActionUnarchive, person.String(), panelTestSession)
	if err != nil {
		t.Fatal(err)
	}
	b.cookies[adminConfirmCookieName] = v
	res := b.do(http.MethodPost, employeeUnarchiveHref, url.Values{"id": {person.String()}, confirmField: {v}})
	body := res.Body.String()
	if res.Code != http.StatusConflict || !strings.Contains(body, problemUnarchiveAnon.Title) ||
		!strings.Contains(body, pages.UnarchiveAnonymised[:40]) {
		t.Errorf("ErrUnarchiveAnonymised answered %d; want 409 with the step's page", res.Code)
	}
}

// anRosterBrowser is the People section, signed in as role, with one person and the step wired (on or off).
func anRosterBrowser(t *testing.T, role string, p tenant.Person, on bool) *browser {
	t.Helper()
	admins := &fakeAdmins{verify: func() (adminauth.Resolved, error) {
		return adminauth.Resolved{SessionID: panelTestSession, TenantID: panelTestTenant, AdminUserID: panelTestAdmin,
			Role: role, FullName: "KF Admin", Scope: cardAllScope}, nil
	}}
	records := newFakeLedger()
	h, err := NewAdminAuth(admins, &fakeTrail{}, records, records, &fakeReviewer{}, &fakeStaff{person: &p}, &fakeInviter{},
		&fakeVenues{}, &fakePlaques{}, &fakeRecorder{}, newFakeRules(), newFakeScribe(), newFakeBooks(), newFakeAccount(),
		newFakeBrands(), newFakeBrandWriter(), nil, &fakeNotices{}, adminTestConfig(), slog.New(slog.DiscardHandler),
		PersonAnonymisation(&fakeAnonymiser{}, on))
	if err != nil {
		t.Fatalf("NewAdminAuth: %v", err)
	}
	r := chi.NewRouter()
	h.Mount(r)
	registerPanel(r, h)
	b := newBrowser(t, r)
	b.cookies[adminauth.CookieName] = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	return b
}

// TestAnonymise_TheRosterDrawsNoWayBack (lens B4/B5): an anonymised person's People card draws no "Bring them back"
// -- with or without a home venue (a locationless one carries a placeholder reference, and is drawn neither the way
// back nor the integration's sentence) -- and draws the "Anonymised" pill, with the step's switch on or off (the
// security delta's LOW-3: the pill is the row's fact). CONTROL: an archived, not anonymised person is drawn the way
// back and no pill.
func TestAnonymise_TheRosterDrawsNoWayBack(t *testing.T) {
	home := panelTestLocation
	pill := ">" + pages.AnonymisedMarker + "</span>"
	for _, c := range []struct {
		name string
		p    tenant.Person
	}{
		{"with a home venue", tenant.Person{Name: pages.AnonymisedName, Status: "deactivated", LocationID: &home,
			LocationName: "Alpha", Anonymised: true}},
		{"without one", tenant.Person{Name: pages.AnonymisedName, Status: "deactivated", ExternalRef: "deleted-x",
			Anonymised: true}},
	} {
		c.p.ID = uuid.New()
		for _, on := range []bool{true, false} {
			page := anRosterBrowser(t, "owner", c.p, on).do(http.MethodGet, employeesHref+"?manage="+c.p.ID.String(), nil)
			body := page.Body.String()
			if page.Code != http.StatusOK || !strings.Contains(body, pages.AnonymisedName) {
				t.Fatalf("PREMISE: %s, on %v: the card did not open (%d)", c.name, on, page.Code)
			}
			if strings.Contains(body, ">Bring them back</a>") || strings.Contains(body, "confirm=unarchive") {
				t.Errorf("%s, on %v: an anonymised person is drawn the way back", c.name, on)
			}
			if strings.Contains(body, "Your connected system manages this person") {
				t.Errorf("%s, on %v: an anonymised person is drawn the integration's sentence", c.name, on)
			}
			if !strings.Contains(body, pill) {
				t.Errorf("%s, on %v: the pill is not drawn", c.name, on)
			}
		}
	}
	p := tenant.Person{ID: uuid.New(), Name: "Ana Abela", Status: "deactivated", LocationID: &home, LocationName: "Alpha"}
	body := anRosterBrowser(t, "owner", p, true).do(http.MethodGet, employeesHref+"?manage="+p.ID.String(), nil).Body.String()
	if !strings.Contains(body, ">Bring them back</a>") || strings.Contains(body, pill) {
		t.Error("CONTROL: an archived, not anonymised person is not drawn the way back, or is drawn the pill")
	}
}

// TestAnonymise_TheEmailAndReferenceRefusalsArePages (lens delta F4): the address change and the integration reference
// change on an anonymised person (the domain's tenant.ErrAlreadyAnonymised) are the "Already anonymised" page, 409 --
// not a roster word, not a 500.
func TestAnonymise_TheEmailAndReferenceRefusalsArePages(t *testing.T) {
	for path, refuse := range map[string]func(s *fakeStaff){
		employeeEmailHref:       func(s *fakeStaff) { s.changeErr = tenant.ErrAlreadyAnonymised },
		employeeExternalRefHref: func(s *fakeStaff) { s.refErr = tenant.ErrAlreadyAnonymised },
	} {
		staff := &fakeStaff{email: "card-person@example.com"}
		refuse(staff)
		b, _, _ := emailBrowser(t, "owner", staff, &fakeTrail{})
		rec := b.do(http.MethodPost, path, url.Values{"id": {uuid.NewString()}, "email": {"back@example.com"},
			"external_ref": {"HR-BACK"}})
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), pages.AnonymiseAlready) {
			t.Errorf("POST %s on an anonymised person answered %d, want 409 and the sentence", path, rec.Code)
		}
	}
}
