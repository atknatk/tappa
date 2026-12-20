package handler

// employeecard_test.go -- M17-06 at the panel's boundary (docs/plan/m17-ik.md M17-06): the card's screens through the
// real router and the real scope gate, over a fake card service that answers like the domain (a person the view does
// not show is ErrUnknownEmployee). The domain's own halves -- the scoped statement, the belt, the self_decided stamp,
// the update that writes only what it was given, the directory's counts -- are measured on real Postgres
// (internal/domain/tenant card_db_test.go).

import (
	"bytes"
	"context"
	"errors"
	"html"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/permission"
)

// The personal values the card's fake holds: each is a string no other part of a page can print, so its presence
// in a body or a log line is the value's.
const (
	cardPrivateID       = "IDC-7741-PRIVATE"
	cardPrivatePassport = "PSP-9930-PRIVATE"
	cardPrivateMobile   = "+35699112233"
	cardPrivateAddress  = "12 Quiet Street"
	cardPrivateNickname = "Nicky-Private"
)

var (
	cardPersonHome  = uuid.MustParse("00000000-0000-4000-8000-0000000006a1") // at branchHome
	cardPersonOther = uuid.MustParse("00000000-0000-4000-8000-0000000006a2") // at branchOther
)

// fakeCard is panelCard over two people, one per branch. Card answers like the domain: a person the view does not
// show, and one that does not exist, are both ErrUnknownEmployee.
type fakeCard struct {
	mu          sync.Mutex
	cards       map[uuid.UUID]tenant.Card
	personal    tenant.PersonalDetails
	personalErr error
	setErr      error

	renames     []string
	employments []tenant.Employment
	bases       []tenant.Employment
	payTypes    []string
	personals   []tenant.PersonalDetails
	// personalBases are the drawn values each personal save carried (was_*), next to personals.
	personalBases []tenant.PersonalDetails
	filters       []tenant.DirectoryFilter
	counts        tenant.DirectoryCounts
	listOps       []string
}

func newFakeCard() *fakeCard {
	str := func(s string) *string { return &s }
	birth := time.Date(1990, 5, 4, 0, 0, 0, 0, time.UTC)
	hire := time.Date(2025, 9, 1, 0, 0, 0, 0, time.UTC)
	home, other := branchHome, branchOther
	card := func(id uuid.UUID, name string, at *uuid.UUID) tenant.Card {
		return tenant.Card{ID: id, Name: name, Status: "active", Code: "E-0042", LocationID: at, LocationName: "Branch",
			Employment: tenant.Employment{HireDate: &hire, EmploymentType: str(tenant.EmploymentFullTime),
				RegistrationStatus: str(tenant.RegistrationRegistered), FixedHours: "40", StandardHoursPerDay: "8",
				DefaultPayType: tenant.PayHourly},
			TypeLabels: map[string]string{}, Zone: time.UTC}
	}
	return &fakeCard{
		cards: map[uuid.UUID]tenant.Card{
			cardPersonHome:  card(cardPersonHome, "Hana Home", &home),
			cardPersonOther: card(cardPersonOther, "Otto Other", &other),
		},
		personal: tenant.PersonalDetails{Nickname: str(cardPrivateNickname), Gender: str("female"), BirthDate: &birth,
			IDCardNumber: str(cardPrivateID), PassportNumber: str(cardPrivatePassport), PhonePrimary: str(cardPrivateMobile),
			Address: str(cardPrivateAddress), GreetingsEnabled: true},
		counts: tenant.DirectoryCounts{Total: 17, OnBooks: 13, Units: 4, NewHires: 2, UpcomingBirthdays: 3},
	}
}

func (f *fakeCard) Card(_ context.Context, _, id uuid.UUID, view permission.View) (tenant.Card, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, ok := f.cards[id]
	if !ok || (!view.All() && (c.LocationID == nil || !slices.Contains(view.Locations(), *c.LocationID))) {
		return tenant.Card{}, tenant.ErrUnknownEmployee
	}
	return c, nil
}

func (f *fakeCard) PersonalDetails(context.Context, uuid.UUID, uuid.UUID) (tenant.PersonalDetails, error) {
	return f.personal, f.personalErr
}

func (f *fakeCard) UpdatePersonalDetails(_ context.Context, _ tenant.CardActor, _ uuid.UUID, base, next tenant.PersonalDetails) (tenant.PersonalDetails, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.personalBases = append(f.personalBases, base)
	f.personals = append(f.personals, next)
	return next, f.setErr
}

func (f *fakeCard) Rename(_ context.Context, _ tenant.CardActor, _ uuid.UUID, name string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.renames = append(f.renames, name)
	return name, f.setErr
}

// UpdateEmployment records what the handler handed the domain: the drawn values (bases) and the sent ones.
func (f *fakeCard) UpdateEmployment(_ context.Context, _ tenant.CardActor, _ uuid.UUID, base, next tenant.Employment) (tenant.Employment, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.bases = append(f.bases, base)
	f.employments = append(f.employments, next)
	return next, f.setErr
}

func (f *fakeCard) SetPayType(_ context.Context, _ tenant.CardActor, _ uuid.UUID, payType string, _ time.Time) ([]tenant.PayPeriod, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.payTypes = append(f.payTypes, payType)
	return nil, f.setErr
}

func (f *fakeCard) Positions(context.Context, uuid.UUID) ([]tenant.Position, error) {
	return []tenant.Position{{ID: uuid.MustParse("00000000-0000-4000-8000-0000000006b1"), Name: "Cook", IsActive: true}}, nil
}

func (f *fakeCard) CompanyLabels(context.Context, uuid.UUID) ([]tenant.CompanyLabel, error) {
	return nil, nil
}

func (f *fakeCard) EmploymentTypeLabels(context.Context, uuid.UUID) (map[string]string, error) {
	return map[string]string{}, nil
}

// op records one list write as its name and arguments ("position-add Grill").
func (f *fakeCard) op(name string, args ...string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.listOps = append(f.listOps, strings.Join(append([]string{name}, args...), " "))
	return nil
}

func (f *fakeCard) CreatePosition(_ context.Context, _ tenant.CardActor, name string) (uuid.UUID, error) {
	return uuid.New(), f.op("position-add", name)
}
func (f *fakeCard) SetPositionActive(_ context.Context, _ tenant.CardActor, id uuid.UUID, on bool) error {
	return f.op("position-active", id.String(), strconv.FormatBool(on))
}
func (f *fakeCard) DeletePosition(_ context.Context, _ tenant.CardActor, id uuid.UUID) error {
	return f.op("position-delete", id.String())
}
func (f *fakeCard) CreateCompanyLabel(_ context.Context, _ tenant.CardActor, code, name string) (uuid.UUID, error) {
	return uuid.New(), f.op("company-add", code, name)
}
func (f *fakeCard) SetCompanyLabelActive(_ context.Context, _ tenant.CardActor, id uuid.UUID, on bool) error {
	return f.op("company-active", id.String(), strconv.FormatBool(on))
}
func (f *fakeCard) DeleteCompanyLabel(_ context.Context, _ tenant.CardActor, id uuid.UUID) error {
	return f.op("company-delete", id.String())
}
func (f *fakeCard) SetEmploymentTypeLabel(_ context.Context, _ tenant.CardActor, employmentType, label string) error {
	return f.op("type-label", employmentType, label)
}

func (f *fakeCard) DirectoryCounts(_ context.Context, _ uuid.UUID, filter tenant.DirectoryFilter) (tenant.DirectoryCounts, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.filters = append(f.filters, filter)
	return f.counts, nil
}

// writes is how many card writes reached the service.
func (f *fakeCard) writes() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.renames) + len(f.employments) + len(f.payTypes) + len(f.personals) + len(f.listOps)
}

// cardWorld is a signed-in panel with the card's service, its log captured.
type cardWorld struct {
	b       *browser
	card    *fakeCard
	records *fakeLedger
	log     *bytes.Buffer
}

// newCardWorld signs in role/scope with the card's service; a branch manager's selected branch is branchHome.
// linked, when set, links the session to that person (ADR 0037's employees.admin_user_id).
func newCardWorld(t *testing.T, role string, scope permission.Scope, linked *uuid.UUID) *cardWorld {
	t.Helper()
	return newCardWorldWith(t, role, scope, linked)
}

// newCardWorldWith is newCardWorld with more panel options (a business-day service, say).
func newCardWorldWith(t *testing.T, role string, scope permission.Scope, linked *uuid.UUID, more ...AdminAuthOption) *cardWorld {
	t.Helper()
	admins := &fakeAdmins{verify: func() (adminauth.Resolved, error) {
		return adminauth.Resolved{SessionID: panelTestSession, TenantID: panelTestTenant, AdminUserID: panelTestAdmin,
			Role: role, FullName: "Card Admin", Scope: scope}, nil
	}}
	card := newFakeCard()
	if linked != nil {
		c := card.cards[*linked]
		admin := panelTestAdmin
		c.LinkedAdmin = &admin
		card.cards[*linked] = c
	}
	records := newFakeLedger()
	logs := &bytes.Buffer{}
	prefs := &fakePrefs{choice: adminauth.UnitChoice{Selected: true, Unit: adminauth.PanelUnit{LocationID: branchHome}}}
	staff := &fakeStaff{email: "card-person@example.com"}
	h, err := NewAdminAuth(admins, &fakeTrail{}, records, records, &fakeReviewer{}, staff, &fakeInviter{}, &fakeVenues{},
		&fakePlaques{}, &fakeRecorder{}, newFakeRules(), newFakeScribe(), newFakeBooks(), newFakeAccount(), newFakeBrands(),
		newFakeBrandWriter(), nil, &fakeNotices{}, adminTestConfig(), slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		append([]AdminAuthOption{PanelPreferences(prefs), EmployeeCard(card)}, more...)...)
	if err != nil {
		t.Fatalf("NewAdminAuth: %v", err)
	}
	r := chi.NewRouter()
	h.Mount(r)
	registerPanel(r, h)
	b := newBrowser(t, r)
	b.cookies[adminauth.CookieName] = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	return &cardWorld{b: b, card: card, records: records, log: logs}
}

var (
	cardBranchScope = permission.Scope{Mode: permission.ModeLocations, Locations: []uuid.UUID{branchHome}}
	cardAllScope    = permission.Scope{Mode: permission.ModeAll}
	// cardVolatile masks the per-request values of a page (per-request ids) so two answers can be compared.
	cardVolatile = regexp.MustCompile(`[A-Za-z0-9_\-]{22,}`)
)

// TestEmployeeCard_AnotherBranchsPersonAnswersAsNobody: a branch manager's card of another branch's person is the
// SAME answer as a person who does not exist -- status and page, the other person's name nowhere; their own branch's
// person opens (CONTROL), and head office opens both.
func TestEmployeeCard_AnotherBranchsPersonAnswersAsNobody(t *testing.T) {
	w := newCardWorld(t, "manager", cardBranchScope, nil)
	own := w.b.do(http.MethodGet, cardHref(cardPersonHome), nil)
	if own.Code != http.StatusOK || !strings.Contains(own.Body.String(), "Hana Home") {
		t.Fatalf("CONTROL: their own branch's card: %d", own.Code)
	}
	other := w.b.do(http.MethodGet, cardHref(cardPersonOther), nil)
	nobody := w.b.do(http.MethodGet, cardHref(uuid.MustParse("00000000-0000-4000-8000-0000000006ff")), nil)
	if other.Code != http.StatusNotFound || nobody.Code != http.StatusNotFound {
		t.Fatalf("another branch's person %d, nobody %d, want 404 and 404", other.Code, nobody.Code)
	}
	if strings.Contains(other.Body.String(), "Otto Other") {
		t.Error("the refusal names the other branch's person")
	}
	if a, b := cardVolatile.ReplaceAllString(other.Body.String(), "X"), cardVolatile.ReplaceAllString(nobody.Body.String(), "X"); a != b {
		t.Error("another branch's person and a person who does not exist are answered differently")
	}
	if !strings.Contains(other.Body.String(), html.EscapeString(problemCardUnknown.Title)) {
		t.Errorf("the refusal is not the card's one page")
	}
	head := newCardWorld(t, "manager", cardAllScope, nil)
	for _, id := range []uuid.UUID{cardPersonHome, cardPersonOther} {
		if res := head.b.do(http.MethodGet, cardHref(id), nil); res.Code != http.StatusOK {
			t.Errorf("CONTROL: head office's card of %s: %d", id, res.Code)
		}
	}
}

// TestEmployeeCard_ABranchManagerIsDrawnNoEditMoveOrArchiveAndTheirPressIsRefused: the card page of a branch manager
// carries no edit link, no move form and no archive control (head office's does -- CONTROL); the edit page and every
// card write answer the scope gate's one refusal and reach no service.
func TestEmployeeCard_ABranchManagerIsDrawnNoEditMoveOrArchiveAndTheirPressIsRefused(t *testing.T) {
	w := newCardWorld(t, "manager", cardBranchScope, nil)
	body := w.b.do(http.MethodGet, cardHref(cardPersonHome), nil).Body.String()
	for _, s := range []string{employeeCardEditHref, "Edit card", ">Archive<", employeeMoveHref, "confirm=deactivate"} {
		if strings.Contains(body, s) {
			t.Errorf("a branch manager's card carries %q", s)
		}
	}
	head := newCardWorld(t, "manager", cardAllScope, nil)
	hb := head.b.do(http.MethodGet, cardHref(cardPersonHome), nil).Body.String()
	for _, s := range []string{employeeCardEditHref, "Edit card", ">Archive<"} {
		if !strings.Contains(hb, s) {
			t.Errorf("CONTROL: head office's card lacks %q", s)
		}
	}
	const refusal = "Your sign-in manages your own branch"
	if res := w.b.do(http.MethodGet, cardEditHref(cardPersonHome), nil); res.Code != http.StatusForbidden || !strings.Contains(res.Body.String(), refusal) {
		t.Errorf("the edit page answered a branch manager %d", res.Code)
	}
	if res := w.b.do(http.MethodGet, employeeListsHref, nil); res.Code != http.StatusForbidden {
		t.Errorf("the lists answered a branch manager %d", res.Code)
	}
	form := url.Values{"id": {cardPersonHome.String()}, "full_name": {"Renamed"}, "fixed_hours": {"10"},
		"pay_type": {"daily"}, "start_date": {"2026-01-05"}, "nickname": {"x"}, "do": {"position-add"}, "name": {"x"}}
	// The unit move is M17-04's own route and its own tests (TestScopeGate_EveryHeadOfficeWriteRefusesABranchManagerOnItsOwnBranch);
	// the card only links to it, so it is not counted here against the card's service.
	for _, path := range []string{employeeCardNameHref, employeeCardEmploymentHref, employeeCardPersonalHref,
		employeeCardPayHref, employeeListsHref} {
		if res := w.b.do(http.MethodPost, path, form); res.Code != http.StatusForbidden || !strings.Contains(res.Body.String(), refusal) {
			t.Errorf("POST %s answered a branch manager %d, want the one refusal", path, res.Code)
		}
	}
	if n := w.card.writes(); n != 0 {
		t.Errorf("%d refused writes reached the card's service", n)
	}
}

// TestEmployeeCard_TheProbationCrossRuleIsTheServers: a press of probation WITH a registration status reaches the
// domain with no registration (the form hides it with a stylesheet rule; the server is what enforces it), and the
// domain's own refusal comes back as the form's sentence -- never a 500.
func TestEmployeeCard_TheProbationCrossRuleIsTheServers(t *testing.T) {
	w := newCardWorld(t, "owner", cardAllScope, nil)
	res := w.b.do(http.MethodPost, employeeCardEmploymentHref, url.Values{"id": {cardPersonHome.String()},
		"employment_type": {tenant.EmploymentProbation}, "registration_status": {tenant.RegistrationRegistered},
		"fixed_hours": {"40"}, "standard_hours_per_day": {"8"}, "default_pay_type": {tenant.PayHourly}})
	if res.Code != http.StatusSeeOther || len(w.card.employments) != 1 {
		t.Fatalf("the press: %d with %d writes", res.Code, len(w.card.employments))
	}
	if got := w.card.employments[0]; got.RegistrationStatus != nil || got.EmploymentType == nil || *got.EmploymentType != tenant.EmploymentProbation {
		t.Errorf("the domain was handed %+v, want probation and no registration", got)
	}
	w.card.setErr = tenant.ErrProbationRegistration
	res = w.b.do(http.MethodPost, employeeCardEmploymentHref, url.Values{"id": {cardPersonHome.String()},
		"employment_type": {tenant.EmploymentFullTime}, "fixed_hours": {"40"}})
	if loc := res.Header().Get("Location"); res.Code != http.StatusSeeOther || !strings.Contains(loc, "problem=probation") {
		t.Errorf("the domain's refusal: %d to %q, want the form with problem=probation", res.Code, loc)
	}
	page := w.b.do(http.MethodGet, cardEditHref(cardPersonHome)+"&problem=probation&field=registration_status", nil).Body.String()
	if !strings.Contains(page, "A person on probation has no registration status") || !strings.Contains(page, `class="card-employment `) {
		t.Error("the edit page does not say the cross rule, or its form lost the stylesheet's hook")
	}
}

// TestEmployeeCard_ALinkedManagerCannotEditTheirOwnProtectedFields (ADR 0037, M17-49): on their own card a linked
// manager is drawn the protected fields read only and no pay form; a press that changes one is refused (403, nothing
// handed to the domain); a press that leaves them as they are passes; the owner, linked to their own card, is drawn
// and passes all of it (the domain stamps self_decided -- measured on real Postgres).
func TestEmployeeCard_ALinkedManagerCannotEditTheirOwnProtectedFields(t *testing.T) {
	own := cardPersonHome
	w := newCardWorld(t, "manager", cardAllScope, &own)
	page := w.b.do(http.MethodGet, cardEditHref(own), nil).Body.String()
	for _, re := range []string{`name="employment_type" disabled`, `name="registration_status" disabled`,
		`name="hire_date" value="[^"]*" disabled`, `name="fixed_hours" value="[^"]*" readonly`,
		`name="standard_hours_per_day" value="[^"]*" readonly`} {
		if !regexp.MustCompile(re).MatchString(page) {
			t.Errorf("the linked manager's own form does not match %s", re)
		}
	}
	if strings.Contains(page, `name="pay_type"`) || !strings.Contains(page, "the pay type is the owner's to change") {
		t.Error("the linked manager is drawn a pay form on their own card")
	}
	for _, press := range []url.Values{
		{"fixed_hours": {"10"}},
		{"standard_hours_per_day": {"6"}},
		{"hire_date": {"2024-01-01"}},
		{"employment_type": {tenant.EmploymentPartTime}},
		{"registration_status": {tenant.RegistrationUnregistered}},
	} {
		press.Set("id", own.String())
		if res := w.b.do(http.MethodPost, employeeCardEmploymentHref, press); res.Code != http.StatusForbidden ||
			!strings.Contains(res.Body.String(), html.EscapeString(problemOwnCard.Title)) {
			t.Errorf("%v on their own card: %d, want the own-card refusal", press, res.Code)
		}
	}
	if res := w.b.do(http.MethodPost, employeeCardPayHref, url.Values{"id": {own.String()}, "pay_type": {"daily"}, "start_date": {"2026-01-05"}}); res.Code != http.StatusForbidden {
		t.Errorf("their own pay type: %d, want 403", res.Code)
	}
	if n := len(w.card.employments) + len(w.card.payTypes); n != 0 {
		t.Fatalf("%d refused own-card writes reached the domain", n)
	}
	// The same form sent back as drawn (the disabled fields absent, the read-only ones unchanged) with only the
	// position changed passes: the rule is about the protected fields, not the card.
	if res := w.b.do(http.MethodPost, employeeCardEmploymentHref, url.Values{"id": {own.String()},
		"position_id": {"00000000-0000-4000-8000-0000000006b1"}, "fixed_hours": {"40.00"}, "standard_hours_per_day": {"8"}}); res.Code != http.StatusSeeOther {
		t.Errorf("CONTROL: a non-protected change on their own card: %d", res.Code)
	}
	// Another person's card: the same manager may.
	if res := w.b.do(http.MethodPost, employeeCardEmploymentHref, url.Values{"id": {cardPersonOther.String()}, "fixed_hours": {"10"}}); res.Code != http.StatusSeeOther {
		t.Errorf("CONTROL: another person's hours: %d", res.Code)
	}
	// The domain's own refusal (the belt, wrapped as ErrOwnCardField) is the same page.
	w.card.setErr = tenant.ErrOwnCardField
	if res := w.b.do(http.MethodPost, employeeCardEmploymentHref, url.Values{"id": {cardPersonOther.String()}, "fixed_hours": {"11"}}); res.Code != http.StatusForbidden {
		t.Errorf("the domain's own-card refusal: %d, want 403", res.Code)
	}

	owner := newCardWorld(t, "owner", cardAllScope, &own)
	op := owner.b.do(http.MethodGet, cardEditHref(own), nil).Body.String()
	if strings.Contains(op, `name="employment_type" disabled`) || !strings.Contains(op, `name="pay_type"`) {
		t.Error("CONTROL: the owner's own card is drawn read only")
	}
	if res := owner.b.do(http.MethodPost, employeeCardEmploymentHref, url.Values{"id": {own.String()}, "fixed_hours": {"10"}}); res.Code != http.StatusSeeOther || len(owner.card.employments) != 1 {
		t.Errorf("CONTROL: the owner's own hours: %d", res.Code)
	}
	if res := owner.b.do(http.MethodPost, employeeCardPayHref, url.Values{"id": {own.String()}, "pay_type": {"daily"}, "start_date": {"2026-01-05"}}); res.Code != http.StatusSeeOther || len(owner.card.payTypes) != 1 {
		t.Errorf("CONTROL: the owner's own pay type: %d", res.Code)
	}
}

// TestDirectory_TheStatusFilterAndTheCountsAreTheFilteredSets: the People page's filters reach the server's read
// AND the counts -- status, name, employment (type and registration), pay type and the request's view -- and the
// cards print the counts of that filtered set; an unknown filter word narrows nothing.
func TestDirectory_TheStatusFilterAndTheCountsAreTheFilteredSets(t *testing.T) {
	w := newCardWorld(t, "manager", cardBranchScope, nil)
	res := w.b.do(http.MethodGet, employeesHref+"?status=deactivated&name=ana&employment=full_time.registered&pay=monthly", nil)
	if res.Code != http.StatusOK {
		t.Fatalf("the People page: %d", res.Code)
	}
	if len(w.card.filters) != 1 || len(w.records.rosterFilters) == 0 {
		t.Fatalf("%d counts and %d roster reads", len(w.card.filters), len(w.records.rosterFilters))
	}
	got, list := w.card.filters[0], w.records.rosterFilters[len(w.records.rosterFilters)-1]
	if got.Status != "deactivated" || got.Name != "ana" || got.EmploymentType != tenant.EmploymentFullTime ||
		got.RegistrationStatus != tenant.RegistrationRegistered || got.PayType != tenant.PayMonthly {
		t.Errorf("the counts were asked for %+v", got)
	}
	if list.Status != got.Status || list.Name != got.Name || list.EmploymentType != got.EmploymentType ||
		list.RegistrationStatus != got.RegistrationStatus || list.PayType != got.PayType {
		t.Errorf("the list read %+v and the counts %+v: not the same set", list, got)
	}
	if got.View.All() || !slices.Equal(got.View.Locations(), []uuid.UUID{branchHome}) {
		t.Errorf("the counts were asked in the view %v, want the selected branch", got.View)
	}
	body := res.Body.String()
	for _, n := range []string{">17<", ">13<", ">4<", ">2<", ">3<"} {
		if !strings.Contains(body, n) {
			t.Errorf("the stat cards do not print %s", n)
		}
	}
	w.b.do(http.MethodGet, employeesHref+"?employment=casual&pay=weekly", nil)
	if f := w.card.filters[len(w.card.filters)-1]; f.EmploymentType != "" || f.RegistrationStatus != "" || f.PayType != "" {
		t.Errorf("unknown filter words narrowed the set: %+v", f)
	}
	// Head office: the view is everything and the lists are offered.
	head := newCardWorld(t, "owner", cardAllScope, nil)
	hb := head.b.do(http.MethodGet, employeesHref+"?status=active", nil).Body.String()
	if f := head.card.filters[0]; !f.View.All() || f.Status != "active" {
		t.Errorf("head office's counts were asked for %+v", f)
	}
	if !strings.Contains(hb, employeeListsHref) || strings.Contains(body, employeeListsHref) {
		t.Error("the lists' link is not head office's alone")
	}
}

// TestEmployeeCard_PersonalFieldsOnlyInTheAuthorisedViewAndNeverInTheLog (ADR 0052 K6, CLAUDE.md §7): head office's
// card shows every personal field; a branch manager's card of their own branch's person shows them without the ID
// card and passport numbers; another branch's person shows none; the edit page (head office) carries them in its
// form. No value reaches the log -- not on a read, not on a save, not on a refused save.
func TestEmployeeCard_PersonalFieldsOnlyInTheAuthorisedViewAndNeverInTheLog(t *testing.T) {
	all := []string{cardPrivateID, cardPrivatePassport, cardPrivateMobile, cardPrivateAddress, cardPrivateNickname}
	head := newCardWorld(t, "manager", cardAllScope, nil)
	hb := head.b.do(http.MethodGet, cardHref(cardPersonHome), nil).Body.String()
	for _, v := range all {
		if !strings.Contains(hb, v) {
			t.Errorf("CONTROL: head office's card does not show %q", v)
		}
	}
	branch := newCardWorld(t, "manager", cardBranchScope, nil)
	bb := branch.b.do(http.MethodGet, cardHref(cardPersonHome), nil).Body.String()
	for _, v := range []string{cardPrivateID, cardPrivatePassport} {
		if strings.Contains(bb, v) {
			t.Errorf("a branch manager's card shows %q (the ID card and passport numbers are hidden from them)", v)
		}
	}
	if !strings.Contains(bb, cardPrivateMobile) {
		t.Error("CONTROL: a branch manager's card of their own person does not show the mobile")
	}
	ob := branch.b.do(http.MethodGet, cardHref(cardPersonOther), nil).Body.String()
	for _, v := range all {
		if strings.Contains(ob, v) {
			t.Errorf("another branch's person: the page shows %q", v)
		}
	}
	edit := head.b.do(http.MethodGet, cardEditHref(cardPersonHome), nil).Body.String()
	if !strings.Contains(edit, `value="`+cardPrivateID+`"`) {
		t.Error("CONTROL: the edit page's form does not carry the ID card number")
	}
	form := url.Values{"id": {cardPersonHome.String()}, "nickname": {cardPrivateNickname}, "id_card_number": {cardPrivateID},
		"passport_number": {cardPrivatePassport}, "phone_primary": {cardPrivateMobile}, "address": {cardPrivateAddress}}
	head.b.do(http.MethodPost, employeeCardPersonalHref, form)
	head.card.setErr = &tenant.CardFieldError{Field: "phone_primary", Err: tenant.ErrCardField}
	res := head.b.do(http.MethodPost, employeeCardPersonalHref, form)
	if loc := res.Header().Get("Location"); !strings.Contains(loc, "field=phone_primary") || strings.Contains(loc, "35699") {
		t.Errorf("the refusal points at %q, want the field's name and no value", loc)
	}
	head.card.setErr = context.DeadlineExceeded
	head.b.do(http.MethodPost, employeeCardPersonalHref, form)
	for _, w := range []*cardWorld{head, branch} {
		for _, v := range all {
			if strings.Contains(w.log.String(), v) {
				t.Errorf("the log carries %q", v)
			}
		}
	}
	if !strings.Contains(head.log.String(), "phone_primary") {
		t.Error("ANTI-VACUITY: the refused save's log line does not name the field -- the log was not captured")
	}
}

// TestEmployeeCard_TheCardHasNoProvisioningNoSalaryAndNoReveal (the card's traps): the card and its edit page carry
// no "Retry provisioning", no provider badge, no salary panel and no "Reveal" control; the pay panel names types only.
func TestEmployeeCard_TheCardHasNoProvisioningNoSalaryAndNoReveal(t *testing.T) {
	w := newCardWorld(t, "owner", cardAllScope, nil)
	for _, path := range []string{cardHref(cardPersonHome), cardEditHref(cardPersonHome)} {
		body := strings.ToLower(w.b.do(http.MethodGet, path, nil).Body.String())
		for _, s := range []string{"provisioning", "salary", "reveal", "€"} {
			if strings.Contains(body, s) {
				t.Errorf("%s carries %q", path, s)
			}
		}
	}
}

// TestEmployeeCard_TheArchiveSeamIsOneComponent: the card's archive controls are drawn by ONE component and lead to
// M17-07's own confirmations on the People card -- the archive's (which takes the last working day) for a person on the
// books, the unarchive's for an archived one; an archived person whose row an integration owns (external_ref) is
// drawn neither, and the employment panel of an archived person says "Last working day". A branch manager is drawn
// no control at all (class 1).
func TestEmployeeCard_TheArchiveSeamIsOneComponent(t *testing.T) {
	w := newCardWorld(t, "owner", cardAllScope, nil)
	body := w.b.do(http.MethodGet, cardHref(cardPersonHome), nil).Body.String()
	if strings.Count(body, "confirm=deactivate") != 1 || strings.Contains(body, "confirm=unarchive") {
		t.Errorf("a person on the books: the archive link appears %d times (want once), unarchive %v",
			strings.Count(body, "confirm=deactivate"), strings.Contains(body, "confirm=unarchive"))
	}
	c := w.card.cards[cardPersonHome]
	c.Status = "deactivated"
	end := time.Date(2026, 3, 31, 0, 0, 0, 0, time.UTC)
	c.Employment.TerminationDate = &end
	w.card.cards[cardPersonHome] = c
	body = w.b.do(http.MethodGet, cardHref(cardPersonHome), nil).Body.String()
	if strings.Contains(body, "confirm=deactivate") || !strings.Contains(body, "Archived") ||
		!strings.Contains(body, "Last working day") || !strings.Contains(body, "31 Mar 2026") {
		t.Error("an archived person's card: an archive control, or no Archived badge, or no last working day")
	}
	if strings.Count(body, "confirm=unarchive") != 1 || !strings.Contains(body, "Bring them back") {
		t.Errorf("an archived person's card: the unarchive link appears %d times, want once", strings.Count(body, "confirm=unarchive"))
	}
	c.ExternalRef = "HR-0042"
	w.card.cards[cardPersonHome] = c
	if body = w.b.do(http.MethodGet, cardHref(cardPersonHome), nil).Body.String(); strings.Contains(body, "confirm=unarchive") {
		t.Error("an integration-owned archived person is drawn the unarchive")
	}
	c.ExternalRef = ""
	w.card.cards[cardPersonHome] = c
	branch := newCardWorld(t, "manager", cardBranchScope, nil)
	branch.card.cards[cardPersonHome] = c
	if body = branch.b.do(http.MethodGet, cardHref(cardPersonHome), nil).Body.String(); strings.Contains(body, "confirm=unarchive") ||
		strings.Contains(body, "confirm=deactivate") {
		t.Error("a branch manager is drawn an archive control")
	}
}

// TestEmployeeCard_TheFormSendsOnlyWhatItChanged (B4): the owner's press carries the values the page was drawn with
// (was_*); a field the form did not send -- the position here -- reaches the domain unchanged from the drawn value,
// so the domain writes nothing for it (dropping the has() guard would hand it an empty position: red).
func TestEmployeeCard_TheFormSendsOnlyWhatItChanged(t *testing.T) {
	w := newCardWorld(t, "owner", cardAllScope, nil)
	pos := uuid.MustParse("00000000-0000-4000-8000-0000000006b1")
	c := w.card.cards[cardPersonHome]
	c.Employment.PositionID = &pos
	c.PositionName = "Cook"
	w.card.cards[cardPersonHome] = c
	page := w.b.do(http.MethodGet, cardEditHref(cardPersonHome), nil).Body.String()
	for _, hidden := range []string{`name="was_position_id" value="` + pos.String() + `"`, `name="was_hire_date" value="2025-09-01"`,
		`name="was_fixed_hours" value="40"`, `name="was_default_pay_type" value="hourly"`} {
		if !strings.Contains(page, hidden) {
			t.Errorf("the edit page does not carry %s", hidden)
		}
	}
	res := w.b.do(http.MethodPost, employeeCardEmploymentHref, url.Values{"id": {cardPersonHome.String()},
		"was_position_id": {pos.String()}, "was_hire_date": {"2025-09-01"}, "hire_date": {"2025-10-06"},
		"was_fixed_hours": {"40"}, "fixed_hours": {"40"}})
	if res.Code != http.StatusSeeOther || len(w.card.employments) != 1 {
		t.Fatalf("the press: %d with %d writes", res.Code, len(w.card.employments))
	}
	base, next := w.card.bases[0], w.card.employments[0]
	if next.PositionID == nil || *next.PositionID != pos || base.PositionID == nil || *base.PositionID != pos {
		t.Errorf("an unsent position reached the domain as base %v next %v, want the drawn one twice", base.PositionID, next.PositionID)
	}
	if next.HireDate == nil || next.HireDate.Format(time.DateOnly) != "2025-10-06" || base.HireDate.Format(time.DateOnly) != "2025-09-01" {
		t.Errorf("the hire date: base %v next %v", base.HireDate, next.HireDate)
	}
	// A stale page: drawn with no position, sent back with none -- no change of the position (the domain keeps
	// whatever the row has now).
	w.b.do(http.MethodPost, employeeCardEmploymentHref, url.Values{"id": {cardPersonHome.String()},
		"was_position_id": {""}, "position_id": {""}, "was_fixed_hours": {"40"}, "fixed_hours": {"32"}})
	if base, next := w.card.bases[1], w.card.employments[1]; base.PositionID != nil || next.PositionID != nil || next.FixedHours != "32" {
		t.Errorf("a stale page's press: base %+v next %+v", base, next)
	}
}

// TestEmployeeCard_ThePersonalSaveKeepsWhatItDidNotSend (B4, B6): a field the form did not send keeps its stored
// value; nationality and greeting language posted equal to the stored value in another case come back byte for byte
// the stored ones (no change), and a different value goes through; an unticked greeting box (its hidden "off") turns
// greetings off, a form without the box leaves them as they are.
func TestEmployeeCard_ThePersonalSaveKeepsWhatItDidNotSend(t *testing.T) {
	w := newCardWorld(t, "owner", cardAllScope, nil)
	str := func(s string) *string { return &s }
	w.card.personal.Nationality, w.card.personal.GreetingLanguage = str("MLT"), str("en")
	w.b.do(http.MethodPost, employeeCardPersonalHref, url.Values{"id": {cardPersonHome.String()},
		"nationality": {"mlt"}, "greeting_language": {"EN"}, "nickname": {"Nicky"}})
	if len(w.card.personals) != 1 {
		t.Fatalf("PREMISE: %d saves", len(w.card.personals))
	}
	got := w.card.personals[0]
	if got.Nationality == nil || *got.Nationality != "MLT" || got.GreetingLanguage == nil || *got.GreetingLanguage != "en" {
		t.Errorf("a case-only difference changed the stored value: %v %v", got.Nationality, got.GreetingLanguage)
	}
	if got.IDCardNumber == nil || *got.IDCardNumber != cardPrivateID || got.PhonePrimary == nil || *got.PhonePrimary != cardPrivateMobile ||
		got.Address == nil || got.BirthDate == nil || !got.GreetingsEnabled {
		t.Errorf("an unsent field was cleared: %+v", got)
	}
	if got.Nickname == nil || *got.Nickname != "Nicky" {
		t.Errorf("the sent nickname: %v", got.Nickname)
	}
	w.b.do(http.MethodPost, employeeCardPersonalHref, url.Values{"id": {cardPersonHome.String()},
		"nationality": {"ITA"}, "greetings_enabled": {"off"}, "address": {""}})
	got = w.card.personals[1]
	if got.Nationality == nil || *got.Nationality != "ITA" || got.GreetingsEnabled || got.Address != nil {
		t.Errorf("the sent changes: nationality %v greetings %v address %v", got.Nationality, got.GreetingsEnabled, got.Address)
	}
	w.b.do(http.MethodPost, employeeCardPersonalHref, url.Values{"id": {cardPersonHome.String()},
		"greetings_enabled": {"off", "on"}})
	if !w.card.personals[2].GreetingsEnabled {
		t.Error("a ticked box (hidden off, then on) did not turn greetings on")
	}
	// The page as drawn (was_*): base is the drawn values, next the sent ones; a field sent as drawn is no change for
	// the domain, whatever the stored value is now.
	page := w.b.do(http.MethodGet, cardEditHref(cardPersonHome), nil).Body.String()
	for _, hidden := range []string{`name="was_nickname" value="` + cardPrivateNickname + `"`, `name="was_nationality" value="MLT"`,
		`name="was_greetings_enabled" value="on"`, `name="was_birth_date" value="1990-05-04"`} {
		if !strings.Contains(page, hidden) {
			t.Errorf("the edit page does not carry %s", hidden)
		}
	}
	w.b.do(http.MethodPost, employeeCardPersonalHref, url.Values{"id": {cardPersonHome.String()},
		"was_nickname": {"Old Nick"}, "nickname": {"Old Nick"}, "was_nationality": {"ITA"}, "nationality": {"ita"},
		"was_address": {""}, "address": {"1 New Street"}})
	base, next := w.card.personalBases[3], w.card.personals[3]
	if base.Nickname == nil || *base.Nickname != "Old Nick" || next.Nickname == nil || *next.Nickname != "Old Nick" {
		t.Errorf("a nickname sent as drawn: base %v next %v, want both the drawn one", base.Nickname, next.Nickname)
	}
	if next.Nationality == nil || *next.Nationality != "ITA" {
		t.Errorf("a case-only difference from the drawn nationality: %v, want the drawn ITA", next.Nationality)
	}
	if base.Address != nil || next.Address == nil || *next.Address != "1 New Street" {
		t.Errorf("the changed address: base %v next %v", base.Address, next.Address)
	}
}

// TestEmployeeCard_TheCardsOwnDictionaryEntryIsAlwaysAChoice (security DÜŞÜK): a position the dictionary read did not
// carry (its 500-row bound) is still the select's chosen option, from the card's own name -- the page never sends the
// empty choice for it.
func TestEmployeeCard_TheCardsOwnDictionaryEntryIsAlwaysAChoice(t *testing.T) {
	w := newCardWorld(t, "owner", cardAllScope, nil)
	beyond := uuid.MustParse("00000000-0000-4000-8000-0000000006c9")
	c := w.card.cards[cardPersonHome]
	c.Employment.PositionID = &beyond
	c.PositionName = "Night Porter"
	w.card.cards[cardPersonHome] = c
	page := w.b.do(http.MethodGet, cardEditHref(cardPersonHome), nil).Body.String()
	if !strings.Contains(page, `<option value="`+beyond.String()+`" selected>Night Porter</option>`) {
		t.Error("the card's own position is not the select's chosen option")
	}
	if !strings.Contains(page, `>Cook</option>`) {
		t.Error("CONTROL: the dictionary's own entry is gone")
	}
}

// TestEmployeeLists_EveryActReachesItsWriter (B8): each of the lists' acts reaches its own writer with what was sent,
// and lands back on the lists with "saved".
func TestEmployeeLists_EveryActReachesItsWriter(t *testing.T) {
	w := newCardWorld(t, "owner", cardAllScope, nil)
	entry := uuid.MustParse("00000000-0000-4000-8000-0000000006d1").String()
	for _, c := range []struct {
		form url.Values
		want string
	}{
		{url.Values{"do": {"position-add"}, "name": {"Grill"}}, "position-add Grill"},
		{url.Values{"do": {"position-off"}, "entry": {entry}}, "position-active " + entry + " false"},
		{url.Values{"do": {"position-on"}, "entry": {entry}}, "position-active " + entry + " true"},
		{url.Values{"do": {"position-delete"}, "entry": {entry}}, "position-delete " + entry},
		{url.Values{"do": {"company-add"}, "code": {"KF"}, "name": {"Kebab Factory Ltd"}}, "company-add KF Kebab Factory Ltd"},
		{url.Values{"do": {"company-off"}, "entry": {entry}}, "company-active " + entry + " false"},
		{url.Values{"do": {"company-on"}, "entry": {entry}}, "company-active " + entry + " true"},
		{url.Values{"do": {"company-delete"}, "entry": {entry}}, "company-delete " + entry},
		{url.Values{"do": {"type-label"}, "entry": {tenant.EmploymentPartTime}, "label": {"Part-timer"}}, "type-label part_time Part-timer"},
	} {
		before := len(w.card.listOps)
		res := w.b.do(http.MethodPost, employeeListsHref, c.form)
		if res.Code != http.StatusSeeOther || res.Header().Get("Location") != employeeListsHref+"?done=saved" {
			t.Errorf("%s: %d -> %q", c.form.Get("do"), res.Code, res.Header().Get("Location"))
		}
		if len(w.card.listOps) != before+1 || w.card.listOps[before] != c.want {
			t.Errorf("%s reached %v, want %q", c.form.Get("do"), w.card.listOps[before:], c.want)
		}
	}
}

// TestEmployeeCard_AMaskedUnitRowIsAnotherBranch (security ORTA): a unit row the statement masked is drawn
// "Another branch" with its date and no name.
func TestEmployeeCard_AMaskedUnitRowIsAnotherBranch(t *testing.T) {
	w := newCardWorld(t, "manager", cardBranchScope, nil)
	c := w.card.cards[cardPersonHome]
	c.Units = []tenant.UnitHistoryRow{
		{EffectiveFrom: time.Date(2026, 3, 2, 0, 0, 0, 0, time.UTC), InView: true, LocationName: "Home Branch"},
		{EffectiveFrom: time.Date(2025, 9, 1, 0, 0, 0, 0, time.UTC)},
	}
	w.card.cards[cardPersonHome] = c
	body := w.b.do(http.MethodGet, cardHref(cardPersonHome), nil).Body.String()
	if !strings.Contains(body, "Home Branch") || !strings.Contains(body, "Another branch") || !strings.Contains(body, "Mon 1 Sep 2025") {
		t.Error("the unit history does not draw the masked row as another branch with its date")
	}
}

// TestEmployeeCard_ThePayPanelAndTheBusinessDay: the pay panel (B1) and the business day line (B3): with no period
// the card says so and names the default as the default for new periods -- never that it applies; the person's
// business day is a read-only line with its source, and only who may change it is drawn the link.
func TestEmployeeCard_ThePayPanelAndTheBusinessDay(t *testing.T) {
	// The line is the card's own (Card.BusinessDay, read in the card's transaction); the business-day service is
	// wired only for the link to its block, and its own reader is never asked.
	days := &fakeBusinessDays{personErr: errors.New("the card page asked DayCutoffs.Person")}
	head := newCardWorldWith(t, "owner", cardAllScope, nil, BusinessDays(days))
	setDay := func(w *cardWorld) {
		c := w.card.cards[cardPersonHome]
		c.BusinessDay = &tenant.PersonCutoff{Value: 6 * time.Hour, Source: tenant.CutoffSource{Level: tenant.CutoffPerson}, Zone: "Europe/Malta"}
		w.card.cards[cardPersonHome] = c
	}
	setDay(head)
	body := head.b.do(http.MethodGet, cardHref(cardPersonHome), nil).Body.String()
	for _, want := range []string{"No pay type period yet.", "Default for new periods", "Business day starts", "06:00 — set for this person", "Change the business day"} {
		if !strings.Contains(body, want) {
			t.Errorf("the card does not say %q", want)
		}
	}
	if strings.Contains(body, "could not be read") {
		t.Error("the card page asked the business-day service for the line")
	}
	if strings.Contains(body, "default pay type applies") {
		t.Error("the card says the default pay type applies")
	}
	branch := newCardWorldWith(t, "manager", cardBranchScope, nil, BusinessDays(days))
	setDay(branch)
	bb := branch.b.do(http.MethodGet, cardHref(cardPersonHome), nil).Body.String()
	if !strings.Contains(bb, "06:00 — set for this person") || strings.Contains(bb, "Change the business day") {
		t.Error("a branch manager: the line is missing, or the change link is drawn")
	}
	if strings.Contains(body, `name="cutoff"`) || strings.Contains(bb, `name="cutoff"`) {
		t.Error("the card carries a business day form (it is read only here)")
	}
}
