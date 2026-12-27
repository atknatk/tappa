package handler

// scope_test.go -- M17-04 at the panel's boundary (docs/plan/m17-ik.md M17-04, ADR 0052 Ç1): the route inventory's
// gate refuses what its class refuses, the request's view is the selected branch inside the scope or nothing, and
// a view that cannot be decided is a 503 -- never "all". The application-wide half of the inventory (every route
// run() serves is in exactly one class) is cmd/tappa's TestRouteInventory_EveryPanelRouteIsInExactlyOneClass; the
// filters and the in-write checks are measured on real Postgres (scope_db_test.go and the domain packages).

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"encoding/json"
	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/domain/manual"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/invite"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/web/templates/pages"
)

// scopedBrowser is a signed-in panel browser for role/scope, with prefs as the panel's preference service (nil: none).
func scopedBrowser(t *testing.T, role string, scope permission.Scope, prefs panelPreferences) *browser {
	t.Helper()
	b, _ := scopedBrowserWith(t, role, scope, prefs)
	return b
}

// scopedBrowserWith is scopedBrowser with the ledger the pages read, so a test sees the view each read was given.
func scopedBrowserWith(t *testing.T, role string, scope permission.Scope, prefs panelPreferences) (*browser, *fakeLedger) {
	t.Helper()
	return scopedBrowserOf(t, role, scope, prefs, &fakeStaff{}, &fakeTrail{})
}

// scopedBrowserOf is scopedBrowserWith with the staff service and the trail a test reads.
func scopedBrowserOf(t *testing.T, role string, scope permission.Scope, prefs panelPreferences, staff *fakeStaff, trail *fakeTrail) (*browser, *fakeLedger) {
	t.Helper()
	admins := &fakeAdmins{verify: func() (adminauth.Resolved, error) {
		return adminauth.Resolved{SessionID: panelTestSession, TenantID: panelTestTenant, AdminUserID: panelTestAdmin,
			Role: role, FullName: "KF Admin", Scope: scope}, nil
	}}
	records := newFakeLedger()
	var opts []AdminAuthOption
	if prefs != nil {
		opts = append(opts, PanelPreferences(prefs))
	}
	h, err := NewAdminAuth(admins, trail, records, records, &fakeReviewer{}, staff, &fakeInviter{}, &fakeVenues{},
		&fakePlaques{}, &fakeRecorder{}, newFakeRules(), newFakeScribe(), newFakeBooks(), newFakeAccount(), newFakeBrands(),
		newFakeBrandWriter(), nil, &fakeNotices{}, adminTestConfig(), slog.New(slog.DiscardHandler), opts...)
	if err != nil {
		t.Fatalf("NewAdminAuth: %v", err)
	}
	r := chi.NewRouter()
	h.Mount(r)
	registerPanel(r, h)
	b := newBrowser(t, r)
	b.cookies[adminauth.CookieName] = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	return b, records
}

// fakePrefs answers the branch preference.
type fakePrefs struct {
	choice adminauth.UnitChoice
	err    error
	set    []adminauth.PanelUnit
}

func (f *fakePrefs) Unit(context.Context, adminauth.Resolved, adminauth.UnitKey) (adminauth.UnitChoice, error) {
	return f.choice, f.err
}

func (f *fakePrefs) SetUnit(_ context.Context, _ adminauth.Resolved, _ adminauth.UnitKey, u adminauth.PanelUnit) error {
	f.set = append(f.set, u)
	return f.err
}

var (
	branchHome  = uuid.MustParse("00000000-0000-4000-8000-0000000000a1")
	branchOther = uuid.MustParse("00000000-0000-4000-8000-0000000000a2")
)

// TestScopeGate_RefusesWhatItsClassRefuses: a branch manager at a head-office route (class 1) gets the ONE refusal
// (403, problemHeadOfficeOnly) before the handler runs -- the Group tab included, whose refusal is not its "No group"
// empty state (#22 -> (a)); a head-office manager and an owner reach the same routes; a branch manager reaches a
// scoped (class 2) and a free (class 3) route. A route the inventory does not name is refused for EVERYBODY (500)
// and its handler never runs.
func TestScopeGate_RefusesWhatItsClassRefuses(t *testing.T) {
	branch := permission.Scope{Mode: permission.ModeLocations, Locations: []uuid.UUID{branchHome}}
	headOnly := []string{mustSectionHref(pages.TabPolicies), groupHref, mustSectionHref(pages.TabBilling), mustSectionHref(pages.TabAPIKeys)}
	b := scopedBrowser(t, "manager", branch, nil)
	for _, path := range headOnly {
		res := b.do(http.MethodGet, path, nil)
		body := res.Body.String()
		if res.Code != http.StatusForbidden || !strings.Contains(body, "Your sign-in manages your own branch") {
			t.Errorf("a branch manager at %s: %d, want 403 with the head-office page", path, res.Code)
		}
		if strings.Contains(body, "No group") {
			t.Errorf("the refusal at %s is the Group tab's empty state", path)
		}
	}
	if res := b.do(http.MethodPost, policyChangeHref, nil); res.Code != http.StatusForbidden {
		t.Errorf("a branch manager's head-office write: %d, want 403", res.Code)
	}
	for _, path := range []string{transactionsHref, mustSectionHref(pages.TabAccount)} {
		if res := b.do(http.MethodGet, path, nil); res.Code != http.StatusOK {
			t.Errorf("a branch manager at %s (scoped or free): %d, want 200", path, res.Code)
		}
	}
	for _, who := range []struct {
		role string
		mode permission.Mode
	}{{"owner", permission.ModeAll}, {"manager", permission.ModeAll}} {
		hb := scopedBrowser(t, who.role, permission.Scope{Mode: who.mode}, nil)
		if res := hb.do(http.MethodGet, mustSectionHref(pages.TabPolicies), nil); res.Code == http.StatusForbidden {
			t.Errorf("CONTROL: %s/%s at the rulebook: 403", who.role, who.mode)
		}
	}

	a := &AdminAuth{log: slog.New(slog.DiscardHandler)}
	ran := false
	r := chi.NewRouter()
	r.With(a.scopeGate).Get("/admin/an-unclassified-route", func(http.ResponseWriter, *http.Request) { ran = true })
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/an-unclassified-route", nil))
	if rec.Code != http.StatusInternalServerError || ran {
		t.Errorf("an unclassified route: %d (handler ran %v), want 500 and no handler", rec.Code, ran)
	}
}

// TestViewOf_TheSelectedBranchInsideTheScopeOrNothing: head office reads everything; a branch manager reads the
// selected branch when the scope holds it, and NOTHING with no selection, with a selection outside the scope, with
// a department unit, or with no preference service; a selection that cannot be read is an error -- the page is a
// 503, never "all". An actor the matrix does not know is an error too.
func TestViewOf_TheSelectedBranchInsideTheScopeOrNothing(t *testing.T) {
	branch := permission.Scope{Mode: permission.ModeLocations, Locations: []uuid.UUID{branchHome, branchOther}}
	dep := uuid.New()
	for _, c := range []struct {
		name    string
		role    string
		scope   permission.Scope
		prefs   *fakePrefs
		all     bool
		shows   []uuid.UUID
		wantErr bool
	}{
		{"head office", "manager", permission.Scope{Mode: permission.ModeAll}, nil, true, nil, false},
		{"the owner", "owner", permission.Scope{Mode: permission.ModeAll}, nil, true, nil, false},
		{"a selected branch in scope", "manager", branch,
			&fakePrefs{choice: adminauth.UnitChoice{Selected: true, Unit: adminauth.PanelUnit{LocationID: branchOther}}}, false, []uuid.UUID{branchOther}, false},
		{"no selection", "manager", branch, &fakePrefs{}, false, nil, false},
		{"a selection outside the scope", "manager", permission.Scope{Mode: permission.ModeLocations, Locations: []uuid.UUID{branchHome}},
			&fakePrefs{choice: adminauth.UnitChoice{Selected: true, Unit: adminauth.PanelUnit{LocationID: branchOther}}}, false, nil, false},
		{"a department unit", "manager", branch,
			&fakePrefs{choice: adminauth.UnitChoice{Selected: true, Unit: adminauth.PanelUnit{LocationID: branchHome, DepartmentID: &dep}}}, false, nil, false},
		{"no preference service", "manager", branch, nil, false, nil, false},
		{"a selection that cannot be read", "manager", branch, &fakePrefs{err: errors.New("connection reset")}, false, nil, true},
		{"an actor the matrix does not know", "clerk", permission.Scope{Mode: permission.ModeAll}, nil, false, nil, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			var prefs panelPreferences
			if c.prefs != nil {
				prefs = c.prefs
			}
			b, records := scopedBrowserWith(t, c.role, c.scope, prefs)
			res := b.do(http.MethodGet, transactionsHref, nil)
			if c.wantErr {
				if res.Code != http.StatusServiceUnavailable || !strings.Contains(res.Body.String(), problemPanelUnavailable.Title) {
					t.Fatalf("GET: %d, want 503 with the read-failure page", res.Code)
				}
				for _, f := range records.calls {
					if f.View.All() || len(f.View.Locations()) > 0 {
						t.Errorf("a view that could not be decided read %v", f.View)
					}
				}
				return
			}
			if res.Code != http.StatusOK || len(records.calls) == 0 {
				t.Fatalf("GET: %d with %d reads, want 200 and the day read", res.Code, len(records.calls))
			}
			v := records.calls[len(records.calls)-1].View
			if v.All() != c.all {
				t.Errorf("All() = %v, want %v", v.All(), c.all)
			}
			if !c.all {
				if got := v.Locations(); len(got) != len(c.shows) || (len(got) == 1 && got[0] != c.shows[0]) {
					t.Errorf("Locations() = %v, want %v", got, c.shows)
				}
			}
		})
	}

	// The page: a selection that cannot be read is the read-failure page (503), never the list.
	b := scopedBrowser(t, "manager", branch, &fakePrefs{err: errors.New("connection reset")})
	if res := b.do(http.MethodGet, transactionsHref, nil); res.Code != http.StatusServiceUnavailable ||
		!strings.Contains(res.Body.String(), problemPanelUnavailable.Title) {
		t.Errorf("a selection that cannot be read: %d, want 503 with the read-failure page", res.Code)
	}
}

// TestBranchChoice_StoresOnlyThroughThePreferenceService: the header's press stores the branch named through the
// preference service (which refuses a branch outside the scope) and returns to an inventory page; a 'back' that is
// not a panel read returns to the panel's home; head office's press stores nothing.
func TestBranchChoice_StoresOnlyThroughThePreferenceService(t *testing.T) {
	branch := permission.Scope{Mode: permission.ModeLocations, Locations: []uuid.UUID{branchHome, branchOther}}
	prefs := &fakePrefs{}
	b := scopedBrowser(t, "manager", branch, prefs)
	res := b.do(http.MethodPost, panelBranchHref, url.Values{"location": {branchOther.String()}, "back": {claimsHref}})
	if res.Code != http.StatusSeeOther || res.Header().Get("Location") != claimsHref {
		t.Fatalf("the press: %d -> %q, want 303 -> %s", res.Code, res.Header().Get("Location"), claimsHref)
	}
	if len(prefs.set) != 1 || prefs.set[0].LocationID != branchOther || prefs.set[0].DepartmentID != nil {
		t.Errorf("stored %v, want the one branch", prefs.set)
	}
	res = b.do(http.MethodPost, panelBranchHref, url.Values{"location": {branchHome.String()}, "back": {"https://evil.example/admin"}})
	if res.Header().Get("Location") != transactionsHref {
		t.Errorf("a foreign 'back' returned to %q, want %s", res.Header().Get("Location"), transactionsHref)
	}
	head := &fakePrefs{}
	hb := scopedBrowser(t, "manager", permission.Scope{Mode: permission.ModeAll}, head)
	hb.do(http.MethodPost, panelBranchHref, url.Values{"location": {branchHome.String()}})
	if len(head.set) != 0 {
		t.Errorf("head office's press stored %v", head.set)
	}
}

// TestCollision_OneAnswerAValuelessRowAndABudget (M17-04, ADR 0052 §5.5, #23): a branch manager's add that meets the
// business-wide address key gets the one sentence every collision gets (it names no branch and no person), a trail
// row that carries the field's NAME and never the value, and a charge to the actor's budget; once collisionLimit
// collisions are spent, an add with an address is refused before the domain is asked. CONTROL: head office's
// collision gets the same sentence, no row and no budget (it sees every person anyway).
func TestCollision_OneAnswerAValuelessRowAndABudget(t *testing.T) {
	const typed = "taken-somewhere@example.mt"
	post := func(b *browser) string {
		form := addForm()
		form.Set("email", typed)
		rec := b.do(http.MethodPost, employeeAddHref, form)
		if rec.Code != http.StatusOK {
			t.Fatalf("a colliding add answered %d, want 200 with the form back", rec.Code)
		}
		return htmlOf(t, rec)
	}
	const sentence = "Somebody in this business already has that address"
	staff, trail := &fakeStaff{addErr: tenant.ErrEmailTaken}, &fakeTrail{}
	b, _ := scopedBrowserOf(t, "manager", permission.Scope{Mode: permission.ModeLocations, Locations: []uuid.UUID{panelTestLocation}}, nil, staff, trail)
	for i := 0; i < collisionLimit; i++ {
		if body := post(b); !strings.Contains(body, sentence) {
			t.Fatalf("collision %d: the page does not give the one collision sentence", i+1)
		}
	}
	rows := 0
	for _, e := range trail.events {
		if e.Action != ActionUniqueKeyCollision {
			continue
		}
		rows++
		raw, err := json.Marshal(e.Detail)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "taken-somewhere") || !strings.Contains(string(raw), `"field":"email"`) || e.ActorID == nil || *e.ActorID != panelTestAdmin {
			t.Errorf("the collision row is %s by %v, want the field's name and the actor, never the value", raw, e.ActorID)
		}
	}
	if rows != collisionLimit {
		t.Errorf("%d collision rows, want %d", rows, collisionLimit)
	}
	asked := len(staff.adds)
	if body := post(b); !strings.Contains(body, "Too many of the addresses you tried are already in use") {
		t.Errorf("past the budget the add is not refused with the budget's sentence")
	}
	if len(staff.adds) != asked {
		t.Errorf("past the budget the domain was asked %d more times", len(staff.adds)-asked)
	}

	headStaff, headTrail := &fakeStaff{addErr: tenant.ErrEmailTaken}, &fakeTrail{}
	head, _ := scopedBrowserOf(t, "manager", permission.Scope{Mode: permission.ModeAll}, nil, headStaff, headTrail)
	for i := 0; i <= collisionLimit; i++ {
		if body := post(head); !strings.Contains(body, sentence) {
			t.Fatalf("CONTROL: head office's collision %d does not give the collision sentence", i+1)
		}
	}
	for _, e := range headTrail.events {
		if e.Action == ActionUniqueKeyCollision {
			t.Errorf("CONTROL: head office's collision wrote a collision row")
		}
	}
}

// TestCollision_AnAdministratorsAddressIsATakenOneForABranchManager (M17-04 audit S1): for a branch manager the
// domain's two administrator-address refusals (ErrEmailIsAnAdministrators, ErrBornLinkRefused) are the SAME page as
// a taken address -- the one collision sentence, a value-free collision row, a charge to the budget -- so the
// Managers list cannot be walked through the add form. CONTROL: head office keeps the two named sentences.
func TestCollision_AnAdministratorsAddressIsATakenOneForABranchManager(t *testing.T) {
	const typed = "signs-in@example.mt"
	const sentence = "Somebody in this business already has that address"
	for _, arm := range []struct {
		name  string
		err   error
		named string
	}{
		{"a panel login's address", tenant.ErrEmailIsAnAdministrators, "That address belongs to somebody who signs in"},
		{"a carried link", tenant.ErrBornLinkRefused, "That address was linked to somebody who signs in"},
	} {
		t.Run(arm.name, func(t *testing.T) {
			post := func(b *browser) string {
				form := addForm()
				form.Set("email", typed)
				rec := b.do(http.MethodPost, employeeAddHref, form)
				if rec.Code != http.StatusOK {
					t.Fatalf("answered %d, want 200 with the form back", rec.Code)
				}
				return htmlOf(t, rec)
			}
			staff, trail := &fakeStaff{addErr: arm.err}, &fakeTrail{}
			b, _ := scopedBrowserOf(t, "manager", permission.Scope{Mode: permission.ModeLocations, Locations: []uuid.UUID{panelTestLocation}}, nil, staff, trail)
			for i := 0; i < collisionLimit; i++ {
				body := post(b)
				if !strings.Contains(body, sentence) || strings.Contains(body, arm.named) {
					t.Fatalf("try %d: the page is not the one collision sentence", i+1)
				}
			}
			rows := 0
			for _, e := range trail.events {
				switch e.Action {
				case ActionUniqueKeyCollision:
					rows++
					raw, err := json.Marshal(e.Detail)
					if err != nil {
						t.Fatal(err)
					}
					if strings.Contains(string(raw), "signs-in") || !strings.Contains(string(raw), `"field":"email"`) {
						t.Errorf("the collision row is %s, want the field's name, never the value", raw)
					}
				case tenant.ActionAdministratorAddressRefused:
					t.Errorf("a branch manager's try wrote the named administrator-address row")
				}
			}
			if rows != collisionLimit {
				t.Errorf("%d collision rows, want %d", rows, collisionLimit)
			}
			asked := len(staff.adds)
			if body := post(b); !strings.Contains(body, "Too many of the addresses you tried are already in use") || len(staff.adds) != asked {
				t.Errorf("past the budget the try was not refused before the domain")
			}

			headStaff := &fakeStaff{addErr: arm.err}
			head, _ := scopedBrowserOf(t, "manager", permission.Scope{Mode: permission.ModeAll}, nil, headStaff, &fakeTrail{})
			if body := post(head); !strings.Contains(body, arm.named) {
				t.Errorf("CONTROL: head office does not get the named sentence")
			}
		})
	}
}

// TestOwnCard_ABranchManagersAddIsToldToAskTheOwner (M17 Phase A audit, third eye B1): a linked branch manager
// re-adding their own archived row meets 00132's belt (ErrOwnCardField). Their add is born on probation with a
// required hire date, so the page names only the owner as the remedy -- never "leave them blank". CONTROL: head office
// keeps the sentence that offers leaving the fields blank.
func TestOwnCard_ABranchManagersAddIsToldToAskTheOwner(t *testing.T) {
	post := func(b *browser) string {
		rec := b.do(http.MethodPost, employeeAddHref, addForm())
		if rec.Code != http.StatusOK {
			t.Fatalf("answered %d, want 200 with the form back", rec.Code)
		}
		return htmlOf(t, rec)
	}
	branch, _ := scopedBrowserOf(t, "manager", permission.Scope{Mode: permission.ModeLocations, Locations: []uuid.UUID{panelTestLocation}},
		nil, &fakeStaff{addErr: tenant.ErrOwnCardField}, &fakeTrail{})
	if body := post(branch); !strings.Contains(body, "so the owner adds them back") || strings.Contains(body, "Leave them blank") {
		t.Errorf("the branch manager's page does not name the owner as the only remedy")
	}
	head, _ := scopedBrowserOf(t, "manager", permission.Scope{Mode: permission.ModeAll}, nil, &fakeStaff{addErr: tenant.ErrOwnCardField}, &fakeTrail{})
	if body := post(head); !strings.Contains(body, "Leave them blank, or ask the owner") {
		t.Errorf("CONTROL: head office does not get the sentence that offers leaving the fields blank")
	}
}

// TestScopeGate_EveryHeadOfficeWriteRefusesABranchManagerOnItsOwnBranch (M17-04, Ç1's closed writes): every POST the
// inventory files as class 1 answers a branch manager -- scoped to the very venue the form names -- with the one
// refusal, before its handler runs: no domain service is asked anything. A route this panel does not mount without
// its option (404) must be one of the two families named below.
func TestScopeGate_EveryHeadOfficeWriteRefusesABranchManagerOnItsOwnBranch(t *testing.T) {
	staff, trail := &fakeStaff{}, &fakeTrail{}
	b, records := scopedBrowserOf(t, "manager", permission.Scope{Mode: permission.ModeLocations, Locations: []uuid.UUID{panelTestLocation}}, nil, staff, trail)
	refused, unmounted := 0, []string{}
	for key, class := range panelRouteScopes {
		method, pattern, _ := strings.Cut(key, " ")
		if class != scopeHeadOffice || method != http.MethodPost {
			continue
		}
		path := strings.NewReplacer("{id}", panelTestLocation.String(), "{uid}", "04A1B2C3D4E5F6").Replace(pattern)
		form := url.Values{"location_id": {panelTestLocation.String()}, "employee_id": {panelTestEmployee.String()}}
		rec := b.do(http.MethodPost, path, form)
		switch {
		case rec.Code == http.StatusForbidden && strings.Contains(rec.Body.String(), "Your sign-in manages your own branch"):
			refused++
		case rec.Code == http.StatusNotFound:
			unmounted = append(unmounted, key)
		default:
			t.Errorf("%s answered a branch manager %d, want the one refusal", key, rec.Code)
		}
	}
	if len(staff.adds)+len(staff.moves)+len(staff.deactivations)+len(staff.unarchives)+len(staff.emailChanges)+len(staff.refChanges) != 0 || len(records.calls) != 0 {
		t.Errorf("a refused head-office write reached a domain service")
	}
	// Unmounted here only: the Managers page's writes (the identity flag) and the live QR screen's (its option);
	// both carry the same gate where they are mounted (cmd/tappa's inventory walk).
	for _, k := range unmounted {
		if !strings.Contains(k, " /admin/account/managers/") && !strings.Contains(k, " /admin/locations/live-qr") {
			t.Errorf("%s is not mounted by the panel's test router", k)
		}
	}
	if refused < 39 {
		t.Errorf("only %d head-office writes refused (unmounted here: %v)", refused, unmounted)
	}
	t.Logf("%d head-office writes refused; unmounted without their option: %v", refused, unmounted)
}

// TestScopeGate_EveryHeadOfficeReadRefusesABranchManager (M17-04 audit O3): the GET half of the test above -- every GET
// the inventory files as class 1 answers a branch manager with the one refusal, and head office (the same request, a
// manager in 'all') never gets it. A route this panel does not mount without its option (404) -- or, for the consent
// page, answers its missing option (503) ahead of the identity -- must be one of the named families. The requests say
// they are the panel's own (Sec-Fetch-Site): the encode relay's read checks that before the identity.
func TestScopeGate_EveryHeadOfficeReadRefusesABranchManager(t *testing.T) {
	branch, _ := scopedBrowserOf(t, "manager", permission.Scope{Mode: permission.ModeLocations, Locations: []uuid.UUID{panelTestLocation}}, nil, &fakeStaff{}, &fakeTrail{})
	head, _ := scopedBrowserOf(t, "manager", permission.Scope{Mode: permission.ModeAll}, nil, &fakeStaff{}, &fakeTrail{})
	branch.fetchSite, head.fetchSite = "same-origin", "same-origin"
	const refusal = "Your sign-in manages your own branch"
	refused, unmounted := 0, []string{}
	for key, class := range panelRouteScopes {
		method, pattern, _ := strings.Cut(key, " ")
		if class != scopeHeadOffice || method != http.MethodGet {
			continue
		}
		path := strings.NewReplacer("{id}", panelTestLocation.String(), "{uid}", "04A1B2C3D4E5F6").Replace(pattern)
		rec := branch.do(http.MethodGet, path, nil)
		switch {
		case rec.Code == http.StatusForbidden && strings.Contains(rec.Body.String(), refusal):
			refused++
		case rec.Code == http.StatusNotFound || (rec.Code == http.StatusServiceUnavailable && pattern == oauthAuthorizeHref):
			unmounted = append(unmounted, key)
			continue
		default:
			t.Errorf("%s answered a branch manager %d, want the one refusal", key, rec.Code)
		}
		if rec := head.do(http.MethodGet, path, nil); strings.Contains(rec.Body.String(), refusal) {
			t.Errorf("CONTROL: %s refused head office", key)
		}
	}
	for _, k := range unmounted {
		if !strings.Contains(k, " /admin/account/managers") && k != routeKey(http.MethodGet, oauthAuthorizeHref) {
			t.Errorf("%s is not mounted by the panel's test router", k)
		}
	}
	// PINNED, not a floor (audit O3): a read moved out of class 1 leaves this loop, and only the count can see it go.
	// Fifteen class-1 GETs: twelve mounted here (M17-06 added the card's edit page and the lists, M17-24 the HR settings
	// page -- mounted with or without its service, which answers its own "not available"), three not.
	// 2026-12-22 (M17-34): thirteen -- the week lock's confirmation is class 1 and mounted always; the gate refuses a
	// branch manager before the handler asks the parity switch.
	// 2026-12-26 (Q13 S6): fourteen -- the anonymisation's confirmation is class 1 and mounted always; the gate refuses
	// a branch manager before the handler asks the retention switch.
	// 2026-12-27 (Q13 S7): fifteen -- the retention action's confirmation is class 1 and mounted always; the gate refuses
	// a branch manager before the handler asks the retention switch.
	if refused != 15 || len(unmounted) != 3 {
		t.Errorf("%d head-office reads refused and %d unmounted, want 15 and 3 (unmounted here: %v)", refused, len(unmounted), unmounted)
	}
	t.Logf("%d head-office reads refused; unmounted without their option: %v", refused, unmounted)
}

// withProbeRoutes classifies a test's own probe routes on a copy of the inventory (the routes are the test's, not the
// panel's): scopeGate refuses an unclassified route to everybody, which is not what a probe of another chain tests.
func withProbeRoutes(a *AdminAuth, class scopeClass, keys ...string) {
	routes := make(map[string]scopeClass, len(panelRouteScopes)+len(keys))
	for k, c := range panelRouteScopes {
		routes[k] = c
	}
	for _, k := range keys {
		routes[k] = class
	}
	a.routes = routes
}

// TestWriteFailed_AScopeReadOutageIsA503 (M17-04 audit D5): a write whose own transaction could not read the actor's
// scope (adminauth.ErrScopeUnavailable, wrapped by the domain) answers 503 -- the outage Verify answers too -- not 500,
// and never the write's success; any other failure stays a 500 (CONTROL). Four writes: adding a person, a phone
// approval, a flagged record's decision and a claim's decision.
func TestWriteFailed_AScopeReadOutageIsA503(t *testing.T) {
	outage := fmt.Errorf("tenant: add: read the adding account: %w", adminauth.ScopeUnavailable(errors.New("conn reset")))
	plain := errors.New("tenant: add: conn reset")
	for _, c := range []struct {
		err  error
		want int
	}{{outage, http.StatusServiceUnavailable}, {plain, http.StatusInternalServerError}} {
		staff := signedInStaff(1)
		staff.addErr, staff.decideErr, staff.signOutErr = c.err, c.err, c.err
		b := panelBrowserWithActions(t, staff, &fakeInviter{})
		if rec := b.do(http.MethodPost, employeeAddHref, addForm()); rec.Code != c.want {
			t.Errorf("add, %v: %d, want %d", c.err, rec.Code, c.want)
		}
		if rec := b.do(http.MethodPost, employeeSignOutHref, signOutConfirmed(t, b, uuid.New())); rec.Code != c.want {
			t.Errorf("phone sign-out, %v: %d, want %d", c.err, rec.Code, c.want)
		}
		mrec := &fakeRecorder{subject: manual.Subject{LocationName: "KF St Julians"}, recordErr: c.err}
		mb := panelBrowserWithRecorder(t, mrec)
		mform := url.Values{"id": {uuid.NewString()}, "direction": {"in"}, "date": {"2026-08-05"}, "time": {"09:00"}}
		mform.Set(confirmField, confirmTokenIn(t, htmlOf(t, mb.do(http.MethodPost, manualEntryHref, mform))))
		if rec := mb.do(http.MethodPost, manualRecordHref, mform); rec.Code != c.want {
			t.Errorf("manual record, %v: %d, want %d", c.err, rec.Code, c.want)
		}
		if rec := b.do(http.MethodPost, employeeApprovalHref, url.Values{"id": {uuid.NewString()}, "decision": {"approve"}}); rec.Code != c.want {
			t.Errorf("phone approval, %v: %d, want %d", c.err, rec.Code, c.want)
		}
		rb := panelBrowserWithReviewer(t, queueWith(1), &fakeReviewer{err: c.err})
		if rec := rb.do(http.MethodPost, reviewHref, url.Values{"id": {uuid.NewString()}, "outcome": {"approved"}}); rec.Code != c.want {
			t.Errorf("review decision, %v: %d, want %d", c.err, rec.Code, c.want)
		}
		cl := outClaim(claimDay(0, 9, 5), claimDay(0, 17, 0), nil)
		q := newFakeClaimQueue(time.UTC, cl)
		q.err = c.err
		cb := claimPanel(t, &fakeAdmins{verify: func() (adminauth.Resolved, error) {
			return adminauth.Resolved{SessionID: panelTestSession, TenantID: panelTestTenant, AdminUserID: panelTestAdmin,
				Role: "owner", FullName: "KF Admin", Scope: permission.Scope{Mode: permission.ModeAll}}, nil
		}}, q)
		if rec := cb.do(http.MethodPost, claimsHref, decisionForm(cl.in.ClaimID, "rejected")); rec.Code != c.want {
			t.Errorf("claim decision, %v: %d, want %d", c.err, rec.Code, c.want)
		}
	}
}

// TestScopeGate_TheHeadOfficeRoutesArePinned (M17-04 audit round 2, item 1): the class-1 set -- the routes a branch
// manager is refused before the handler runs -- is written out here a second time, literally, and must equal the
// inventory's. The two loops above can only refuse what the test router mounts (the live QR screen's writes and the
// Managers page's are mounted by their options), so a route moved out of class 1 among those would leave them green;
// it cannot leave this list green. Adding a class-1 route is a deliberate edit of both.
func TestScopeGate_TheHeadOfficeRoutesArePinned(t *testing.T) {
	want := []string{
		"GET /admin/account/managers", "GET /admin/account/managers/link", "GET /admin/api-keys", "GET /admin/api-keys/apps",
		"GET /admin/billing", "GET /admin/billing.csv", "GET /admin/group", "GET /admin/oauth/authorize",
		"GET /admin/oauth/authorize/continue", "GET /admin/plaques/encode/business", "GET /admin/policies",
		"GET /admin/policies/version",
		"POST /admin/account", "POST /admin/account/brand/accent", "POST /admin/account/brand/logo",
		"POST /admin/account/brand/reset", "POST /admin/account/managers/cancel", "POST /admin/account/managers/disable",
		"POST /admin/account/managers/enable", "POST /admin/account/managers/invite", "POST /admin/account/managers/link",
		"POST /admin/account/managers/make-manager", "POST /admin/account/managers/make-owner",
		"POST /admin/account/managers/scope", "POST /admin/account/managers/unlink", "POST /admin/account/staff-hours",
		"POST /admin/account/staff-app-sign-in", // M16-51 (Q13-S2): the staff app sign-in switch, owner-only
		"POST /admin/account/staff-shifts", "POST /admin/api-keys", "POST /admin/api-keys/apps/disconnect",
		"POST /admin/api-keys/revoke", "POST /admin/api-keys/revoke-all", "POST /admin/api-keys/webhook",
		"POST /admin/api-keys/webhook/address", "POST /admin/api-keys/webhook/disable", "POST /admin/api-keys/webhook/enable",
		"POST /admin/api-keys/webhook/ping", "POST /admin/api-keys/webhook/resend", "POST /admin/api-keys/webhook/rotate",
		"POST /admin/billing/close", "POST /admin/billing/close/apply", "POST /admin/business-day",
		"POST /admin/business-day/apply", "POST /admin/business-day/exception", "POST /admin/business-day/exception/withdraw",
		"POST /admin/business-day/history", "POST /admin/employees/deactivate", "POST /admin/employees/email",
		"GET /admin/employees/card/edit", "GET /admin/employees/lists", "POST /admin/employees/card/employment",
		"POST /admin/employees/card/name", "POST /admin/employees/card/pay-type", "POST /admin/employees/card/personal",
		"POST /admin/employees/lists",
		"POST /admin/employees/external-ref", "POST /admin/employees/move", "POST /admin/employees/unarchive", "POST /admin/locations/department",
		"POST /admin/locations/department/delete", "POST /admin/locations/live-qr", "POST /admin/locations/live-qr/revoke",
		"POST /admin/locations/plaque/mount", "POST /admin/locations/plaque/replace", "POST /admin/locations/plaque/unmount",
		"POST /admin/leave/decide", // M17-22: a pending record is decided by an owner or head office (Ç4)
		// M17-25: the card's annual allowance is a leave setting -- head office's (ActLeaveSettings).
		"POST /admin/employees/card/annual", "POST /admin/employees/card/annual/delete",
		// Q13 S6: anonymising an archived person -- the confirmation and the press (owner-only inside, 404 while off).
		"GET /admin/employees/card/anonymise", "POST /admin/employees/card/anonymise",
		// Q13 S7: anonymising the people past retention -- the confirmation and the press (owner-only inside, 404 while off).
		"GET /admin/employees/retention", "POST /admin/employees/retention",
		// M17-24: head office's HR settings -- the page and its six presses (ActLeaveSettings).
		"GET /admin/hr", "POST /admin/hr/settings", "POST /admin/hr/types", "POST /admin/hr/holidays",
		"POST /admin/hr/holidays/edit", "POST /admin/hr/holidays/remove", "POST /admin/hr/holidays/seed",
		// M17-34: the week lock's confirmation, the lock and the unlock -- head office's (ActWeekLock).
		"GET /admin/work-hours/lock", "POST /admin/work-hours/lock", "POST /admin/work-hours/unlock",
		// M17-35: the day modal's "Day starts at" presses -- head office's (ActBusinessDayWrite, as M17-28's).
		"POST /admin/work-hours/day/start/only", "POST /admin/work-hours/day/start/onward",
		"POST /admin/locations/venue", "POST /admin/locations/venue/delete", "POST /admin/locations/venue/external-ref",
		"POST /admin/oauth/authorize", "POST /admin/plaques/encode", "POST /admin/plaques/encode/abort",
		"POST /admin/plaques/encode/step", "POST /admin/policies/apply", "POST /admin/policies/change",
	}
	var got []string
	for k, c := range panelRouteScopes {
		if c == scopeHeadOffice {
			got = append(got, k)
		}
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		for _, k := range got {
			if !slices.Contains(want, k) {
				t.Errorf("%s is class 1 and not in the pinned list", k)
			}
		}
		for _, k := range want {
			if !slices.Contains(got, k) {
				t.Errorf("%s is pinned as class 1 and the inventory files it elsewhere", k)
			}
		}
	}
}

// TestInvite_TheScopeGateAndItsOutage (M17-04 audit round 2, item 8): every way the panel mints an invitation -- the
// panel mode's link, the e-mail mode's send and its on-screen link -- hands the minting transaction the person gate
// (IssueParams.Gate: the in-write scope check, personGate), and a gate that could not read the actor's scope
// (nothing minted) answers 503 -- the outage, like writeFailed's -- where any other failure before the mint stays 500.
func TestInvite_TheScopeGateAndItsOutage(t *testing.T) {
	outage := fmt.Errorf("invite: issue: gate: %w", adminauth.ScopeUnavailable(errors.New("conn reset")))
	plain := errors.New("invite: issue: conn reset")
	recipient := invite.Recipient{Address: "maria@example.test", EmployeeName: "Maria Borg", TenantName: "Kebab Factory", TenantVerified: true}
	for _, mode := range []struct {
		name string
		open func(t *testing.T, inv *fakeInviter) *browser
		form url.Values
	}{
		{"the panel mode", func(t *testing.T, inv *fakeInviter) *browser { return panelBrowserWithActions(t, &fakeStaff{}, inv) },
			url.Values{"id": {uuid.NewString()}}},
		{"the e-mail mode", func(t *testing.T, inv *fakeInviter) *browser {
			b, _ := emailPanel(t, adminRoleOwner, &fakeStaff{}, inv, &fakeTrail{}, &fakeMailSender{})
			return b
		}, url.Values{"id": {uuid.NewString()}}},
		{"the e-mail mode's on-screen link", func(t *testing.T, inv *fakeInviter) *browser {
			b, _ := emailPanel(t, adminRoleOwner, &fakeStaff{}, inv, &fakeTrail{}, &fakeMailSender{})
			return b
		}, url.Values{"id": {uuid.NewString()}, inviteDeliverField: {inviteDeliverScreen}}},
	} {
		t.Run(mode.name, func(t *testing.T) {
			ok := &fakeInviter{recipient: recipient}
			mode.open(t, ok).do(http.MethodPost, employeeInviteHref, mode.form)
			if p := ok.issuedParams(); len(p) != 1 || p[0].Gate == nil {
				t.Fatalf("the invitation was minted with %d calls, gate set: %v -- want one, with the person gate", len(p), len(p) == 1 && p[0].Gate != nil)
			}
			for _, c := range []struct {
				err  error
				want int
			}{{outage, http.StatusServiceUnavailable}, {plain, http.StatusInternalServerError}} {
				inv := &fakeInviter{err: c.err, recipient: recipient}
				if rec := mode.open(t, inv).do(http.MethodPost, employeeInviteHref, mode.form); rec.Code != c.want {
					t.Errorf("%v: %d, want %d", c.err, rec.Code, c.want)
				}
			}
		})
	}
}
