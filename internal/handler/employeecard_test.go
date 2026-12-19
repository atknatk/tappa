package handler

// employeecard_test.go -- M17-06 at the panel's boundary (docs/plan/m17-ik.md M17-06): the card's screens through the
// real router and the real scope gate, over a fake card service that answers like the domain (a person the view does
// not show is ErrUnknownEmployee). The domain's own halves -- the scoped statement, the belt, the self_decided stamp,
// the update that writes only what it was given, the directory's counts -- are measured on real Postgres
// (internal/domain/tenant card_db_test.go).

import (
	"bytes"
	"context"
	"html"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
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
	payTypes    []string
	personals   []tenant.PersonalDetails
	filters     []tenant.DirectoryFilter
	counts      tenant.DirectoryCounts
	listOps     []string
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

func (f *fakeCard) SetPersonalDetails(_ context.Context, _ tenant.CardActor, _ uuid.UUID, p tenant.PersonalDetails) (tenant.PersonalDetails, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.personals = append(f.personals, p)
	return p, f.setErr
}

func (f *fakeCard) Rename(_ context.Context, _ tenant.CardActor, _ uuid.UUID, name string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.renames = append(f.renames, name)
	return name, f.setErr
}

func (f *fakeCard) SetEmployment(_ context.Context, _ tenant.CardActor, _ uuid.UUID, e tenant.Employment) (tenant.Employment, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.employments = append(f.employments, e)
	return e, f.setErr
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

func (f *fakeCard) op(name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.listOps = append(f.listOps, name)
	return nil
}

func (f *fakeCard) CreatePosition(context.Context, tenant.CardActor, string) (uuid.UUID, error) {
	return uuid.New(), f.op("position-add")
}
func (f *fakeCard) SetPositionActive(context.Context, tenant.CardActor, uuid.UUID, bool) error {
	return f.op("position-active")
}
func (f *fakeCard) DeletePosition(context.Context, tenant.CardActor, uuid.UUID) error {
	return f.op("position-delete")
}
func (f *fakeCard) CreateCompanyLabel(context.Context, tenant.CardActor, string, string) (uuid.UUID, error) {
	return uuid.New(), f.op("company-add")
}
func (f *fakeCard) SetCompanyLabelActive(context.Context, tenant.CardActor, uuid.UUID, bool) error {
	return f.op("company-active")
}
func (f *fakeCard) DeleteCompanyLabel(context.Context, tenant.CardActor, uuid.UUID) error {
	return f.op("company-delete")
}
func (f *fakeCard) SetEmploymentTypeLabel(context.Context, tenant.CardActor, string, string) error {
	return f.op("type-label")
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
		PanelPreferences(prefs), EmployeeCard(card))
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
		"pay_type": {"daily"}, "start_date": {"2026-01-05"}, "nickname": {"x"}, "do": {"position-add"}, "name": {"x"},
		"to_location": {branchHome.String()}}
	for _, path := range []string{employeeCardNameHref, employeeCardEmploymentHref, employeeCardPersonalHref,
		employeeCardPayHref, employeeListsHref, employeeMoveHref} {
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
