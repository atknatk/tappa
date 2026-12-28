package handler

import (
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/domain/ledger"
	"github.com/atknatk/tappa/internal/domain/manual"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/web/templates/pages"
)

// branchThird is a venue outside the two-branch scope of the tests below.
var branchThird = uuid.MustParse("00000000-0000-4000-8000-0000000000a3")

// twoBranchWorld is the real router over fakes that log the view of every read (M17-04 audit Y3): a manager whose
// scope is two branches (panelTestLocation and branchOther), with panelTestLocation selected in the header.
type twoBranchWorld struct {
	b       *browser
	records *fakeLedger
	staff   *fakeStaff
	venues  *fakeVenues
	plaques *fakePlaques
	entries *fakeRecorder
	claims  *fakeClaimQueue
	invites *fakeInviter
}

func newTwoBranchWorld(t *testing.T, role string, scope permission.Scope, opts ...AdminAuthOption) *twoBranchWorld {
	t.Helper()
	w := &twoBranchWorld{records: newFakeLedger(), staff: signedInStaff(0), venues: &fakeVenues{}, plaques: &fakePlaques{},
		entries: &fakeRecorder{}, claims: newFakeClaimQueue(time.UTC), invites: &fakeInviter{}}
	admins := &fakeAdmins{verify: func() (adminauth.Resolved, error) {
		return adminauth.Resolved{SessionID: panelTestSession, TenantID: panelTestTenant, AdminUserID: panelTestAdmin,
			Role: role, FullName: "KF Admin", Scope: scope}, nil
	}}
	prefs := &fakePrefs{choice: adminauth.UnitChoice{Selected: true, Unit: adminauth.PanelUnit{LocationID: panelTestLocation}}}
	h, err := NewAdminAuth(admins, &fakeTrail{}, w.records, w.records, &fakeReviewer{}, w.staff, w.invites, w.venues,
		w.plaques, w.entries, newFakeRules(), newFakeScribe(), newFakeBooks(), newFakeAccount(), newFakeBrands(),
		newFakeBrandWriter(), nil, &fakeNotices{}, adminTestConfig(), slog.New(slog.DiscardHandler),
		append([]AdminAuthOption{PanelPreferences(prefs), PunchClaims(w.claims, w.claims)}, opts...)...)
	if err != nil {
		t.Fatalf("NewAdminAuth: %v", err)
	}
	r := chi.NewRouter()
	h.Mount(r)
	registerPanel(r, h)
	w.b = newBrowser(t, r)
	w.b.cookies[adminauth.CookieName] = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	return w
}

// views is every view the world's fakes were asked in.
func (w *twoBranchWorld) views() []seenView {
	var out []seenView
	for _, s := range []*seenViews{&w.records.seen, &w.staff.seen, &w.venues.seen, &w.plaques.seen, &w.claims.seen} {
		out = append(out, s.all()...)
	}
	return out
}

// TestBranchView_EverySectionReadsTheSelectedBranch (M17-04 audit Y3): a branch manager of two branches, with one
// selected, gets every section through the real handlers -- the Pass and its badge, the review queue (and its decision
// banner), the claim queue, the people list and its phone approvals, one person's card and last-taps strip, The Roll
// and its CSV, Odd shapes, the venues and plaques -- and EVERY read the handlers make is asked in the selected
// branch's view: never all, never the other branch. Each named read is asked at least once (the log is not vacuous).
// The one read in the whole scope is the header's branch selector (it names both branches); it is told apart by its
// view, and the Locations page's own venue read must still be the selected branch's.
func TestBranchView_EverySectionReadsTheSelectedBranch(t *testing.T) {
	w := newTwoBranchWorld(t, "manager", permission.Scope{Mode: permission.ModeLocations, Locations: []uuid.UUID{panelTestLocation, branchOther}})
	here := uuid.New()
	w.staff.person = &tenant.Person{Name: "Home Person", Status: ledger.StatusActive, LocationID: &panelTestLocation}
	for _, path := range []string{
		transactionsHref,
		docketFragmentPath, // the HTMX next page of the dockets (audit round 2, item 6)
		reviewHref,
		claimsHref,
		employeesHref,
		employeesHref + "?manage=" + here.String(),
		reportsHref,
		reportsCSVHref,
		anomaliesHref,
		locationsHref,
	} {
		rec := w.b.do(http.MethodGet, path, nil)
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s answered %d", path, rec.Code)
		}
		if path == employeesHref && !strings.Contains(rec.Body.String(), `name="location"`) {
			t.Errorf("GET %s: a manager of two branches is drawn no branch selector", path)
		}
	}
	asked := map[string]bool{}
	selector := permission.ViewOf(panelTestLocation, branchOther)
	for _, s := range w.views() {
		if s.what == "venues" && slices.Equal(s.view.Locations(), selector.Locations()) {
			asked["the selector"] = true
			continue
		}
		asked[s.what] = true
		if s.view.All() || !s.view.Shows(panelTestLocation) || s.view.Shows(branchOther) {
			t.Errorf("%s was read in %+v, want the selected branch alone", s.what, s.view)
		}
	}
	for _, what := range []string{"the selector", "records", "badge", "review queue", "claim queue", "roster", "phone approvals",
		"recent taps", "hours", "anomalies", "venues", "plaques"} {
		if !asked[what] {
			t.Errorf("%s was never read: the log proves nothing about it", what)
		}
	}
}

// TestBranchView_AnotherBranchsThingsAreAnsweredAsAbsent (M17-04 audit Y3): what a branch manager names by its id --
// a decided record of another branch in the banner, a person of another branch in the card and the manual form, a
// venue past the list -- is answered as nothing; an invitation of a person outside the scope is refused before it is
// minted. CONTROLS: the same for head office (a manager in 'all') shows or mints it.
func TestBranchView_AnotherBranchsThingsAreAnsweredAsAbsent(t *testing.T) {
	for _, c := range []struct {
		name   string
		scope  permission.Scope
		branch bool
	}{
		{"branch", permission.Scope{Mode: permission.ModeLocations, Locations: []uuid.UUID{panelTestLocation, branchOther}}, true},
		{"head office", permission.Scope{Mode: permission.ModeAll}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newTwoBranchWorld(t, "manager", c.scope)
			// The banner: a record of the other branch, decided.
			txn := uuid.New()
			w.records.decided(txn, "approved")
			w.records.mu.Lock()
			w.records.decisionVenue = map[uuid.UUID]uuid.UUID{txn: branchOther}
			w.records.mu.Unlock()
			page := htmlOf(t, w.b.do(http.MethodGet, reviewHref+"?done=approved&for="+txn.String(), nil))
			if says := strings.Contains(page, "Recorded as approved"); says == c.branch {
				t.Errorf("the banner on another branch's decided record drawn: %v", says)
			}

			// The person card and the last-taps strip: a person of the other branch.
			w.staff.person = &tenant.Person{Name: "Elsewhere Person", Status: ledger.StatusActive, LocationID: &branchOther}
			page = htmlOf(t, w.b.do(http.MethodGet, employeesHref+"?manage="+uuid.NewString(), nil))
			if says := strings.Contains(page, "Elsewhere Person"); says == c.branch {
				t.Errorf("the card of another branch's person drawn: %v", says)
			}
			strip := slices.ContainsFunc(w.views(), func(s seenView) bool { return s.what == "recent taps" })
			if strip == c.branch {
				t.Errorf("another branch's person's last taps were read: %v", strip)
			}

			// The manual form: a person of the other branch.
			w.entries.mu.Lock()
			w.entries.subject = manual.Subject{Name: "Elsewhere Person", LocationID: &branchOther}
			w.entries.mu.Unlock()
			rec := w.b.do(http.MethodGet, manualEntryHref+"?id="+uuid.NewString(), nil)
			unknown := rec.Code == http.StatusSeeOther && strings.Contains(rec.Header().Get("Location"), "problem=unknown")
			if unknown != c.branch {
				t.Errorf("the manual form for another branch's person: %d %q", rec.Code, rec.Header().Get("Location"))
			}
			// The manual form for the branch's own person (audit round 3): a partner venue is head office's.
			w.entries.mu.Lock()
			w.entries.subject = manual.Subject{Name: "Home Person", LocationID: &panelTestLocation,
				PartnerVenues: []manual.Venue{{ID: uuid.New(), Name: "Partner Floor"}}}
			w.entries.mu.Unlock()
			page = htmlOf(t, w.b.do(http.MethodGet, manualEntryHref+"?id="+uuid.NewString(), nil))
			if strings.Contains(page, "Partner Floor") == c.branch {
				t.Errorf("the manual form offers the partner venue: %v", strings.Contains(page, "Partner Floor"))
			}

			// A venue past the list: the by-id read is head office's.
			past := uuid.New()
			w.venues.mu.Lock()
			w.venues.beyondVenues = map[uuid.UUID]tenant.Venue{past: {ID: past, Name: "Past The Cap"}}
			w.venues.mu.Unlock()
			page = htmlOf(t, w.b.do(http.MethodGet, locationsHref+"?at="+past.String(), nil))
			w.venues.mu.Lock()
			calls := w.venues.byIDCalls
			w.venues.mu.Unlock()
			if (calls == 0) != c.branch || strings.Contains(page, "Past The Cap") == c.branch {
				t.Errorf("a venue the list did not hold: %d by-id reads, named %v", calls, strings.Contains(page, "Past The Cap"))
			}

			// A department and a plaque past the list (audit round 3): the same rule. The department's form is head
			// office's whole (round 3, item 2), so its by-id read is a belt; the plaque's card is the branch's.
			pastDept := uuid.New()
			w.venues.mu.Lock()
			w.venues.beyondDepts = map[uuid.UUID]tenant.Department{pastDept: {ID: pastDept, LocationID: past, LocationName: "Past The Cap", Name: "Past Kitchen"}}
			before := w.venues.byIDCalls
			w.venues.mu.Unlock()
			page = htmlOf(t, w.b.do(http.MethodGet, locationsHref+"?department="+pastDept.String(), nil))
			w.venues.mu.Lock()
			calls = w.venues.byIDCalls - before
			w.venues.mu.Unlock()
			if (calls == 0) != c.branch || strings.Contains(page, "Past Kitchen") == c.branch {
				t.Errorf("a department the list did not hold: %d by-id reads, named %v", calls, strings.Contains(page, "Past Kitchen"))
			}
			const pastUID = "04A1B2C3D4E5F6"
			w.plaques.mu.Lock()
			w.plaques.beyond = map[string]tenant.Plaque{pastUID: {UID: pastUID, Status: tenant.PlaqueActive, LocationID: &past}}
			w.plaques.mu.Unlock()
			page = htmlOf(t, w.b.do(http.MethodGet, locationsHref+"?plaque="+pastUID, nil))
			w.plaques.mu.Lock()
			uidCalls := w.plaques.byUIDCalls
			w.plaques.mu.Unlock()
			if (uidCalls == 0) != c.branch || strings.Contains(page, pastUID) == c.branch {
				t.Errorf("a plaque the list did not hold: %d by-uid reads, shown %v", uidCalls, strings.Contains(page, pastUID))
			}

			// The invitation of a person outside the scope.
			w.staff.person = &tenant.Person{Name: "Third Person", Status: ledger.StatusActive, LocationID: &branchThird}
			rec = w.b.do(http.MethodPost, employeeInviteHref, url.Values{"id": {uuid.NewString()}})
			w.invites.mu.Lock()
			minted := len(w.invites.issued)
			w.invites.mu.Unlock()
			if (minted == 0) != c.branch {
				t.Errorf("an invitation of a person outside the scope: %d minted (%d %q)", minted, rec.Code, rec.Header().Get("Location"))
			}
		})
	}
}

// TestBranchView_TheHeadOfficeTabsAreHeadOffices (M17-04, #22 -> (a); audit round 2, item 5): in a business that is
// a live holding member, a branch manager's chrome draws no Group tab and asks nothing about the group, and draws no
// Rules tab (the rulebook's route is class 1); an owner's and head office's draw both.
func TestBranchView_TheHeadOfficeTabsAreHeadOffices(t *testing.T) {
	group := `href="` + mustSectionHref(pages.TabGroup) + `"`
	rules := `href="` + mustSectionHref(pages.TabPolicies) + `"`
	for _, c := range []struct {
		role  string
		scope permission.Scope
		drawn bool
	}{
		{"manager", permission.Scope{Mode: permission.ModeLocations, Locations: []uuid.UUID{panelTestLocation}}, false},
		{"manager", permission.Scope{Mode: permission.ModeAll}, true},
		{"owner", permission.Scope{Mode: permission.ModeAll}, true},
	} {
		w := newTwoBranchWorld(t, c.role, c.scope)
		w.records.mu.Lock()
		w.records.inGroup = true
		w.records.mu.Unlock()
		page := htmlOf(t, w.b.do(http.MethodGet, employeesHref, nil))
		if drawn := strings.Contains(page, group); drawn != c.drawn {
			t.Errorf("%s/%s: the Group tab drawn %v, want %v", c.role, c.scope.Mode, drawn, c.drawn)
		}
		if drawn := strings.Contains(page, rules); drawn != c.drawn {
			t.Errorf("%s/%s: the Rules tab drawn %v, want %v", c.role, c.scope.Mode, drawn, c.drawn)
		}
		w.records.mu.Lock()
		asked := len(w.records.inGroupTenant)
		w.records.mu.Unlock()
		if (asked > 0) != c.drawn {
			t.Errorf("%s/%s: the group asked %d times", c.role, c.scope.Mode, asked)
		}
	}
}

// TestBranchView_TheVenueAndDepartmentFormsAreHeadOffices (M17-04 audit round 3): the four forms an address opens --
// a venue's edit, a new venue, a new department, a department's edit -- are drawn to head office alone. A branch
// manager gets one sentence for every such address (its own venue, another branch's, "new", a department), no form,
// and the edit form's business-day card is never reviewed -- the review reads the whole business and named another
// branch's venue and shift band. Head office opens the other branch's venue with its business-day card (CONTROL).
func TestBranchView_TheVenueAndDepartmentFormsAreHeadOffices(t *testing.T) {
	kitchen := uuid.New()
	world := func(scope permission.Scope) (*twoBranchWorld, *fakeBusinessDays) {
		days := &fakeBusinessDays{review: tenant.CutoffReview{Conflicts: []tenant.CutoffConflict{{
			Shift: tenant.CutoffShift{Owner: "Rusty Other", Start: 18 * time.Hour, End: 2 * time.Hour, Overnight: true}, Cutoff: time.Hour}}}}
		w := newTwoBranchWorld(t, "manager", scope, BusinessDays(days))
		w.venues.screen = tenant.VenueScreen{Venues: []tenant.Venue{{ID: panelTestLocation, Name: "Home Venue"}},
			Departments: []tenant.Department{{ID: kitchen, LocationID: panelTestLocation, LocationName: "Home Venue", Name: "Home Kitchen"}}}
		w.venues.beyondVenues = map[uuid.UUID]tenant.Venue{branchOther: {ID: branchOther, Name: "Rusty Other"}}
		return w, days
	}
	branch, days := world(permission.Scope{Mode: permission.ModeLocations, Locations: []uuid.UUID{panelTestLocation}})
	for _, q := range []string{"?venue=" + panelTestLocation.String(), "?venue=" + branchOther.String(), "?venue=new",
		"?department=new", "?department=" + kitchen.String()} {
		page := htmlOf(t, branch.b.do(http.MethodGet, locationsHref+q, nil))
		if !strings.Contains(page, htmlText("Venues and departments are head office's")) {
			t.Errorf("%s: the branch manager is not told the forms are head office's", q)
		}
		for _, leak := range []string{`action="` + venueSaveHref + `"`, `action="` + departmentSaveHref + `"`, "Rusty Other"} {
			if strings.Contains(page, leak) {
				t.Errorf("%s: the branch manager's page carries %q", q, leak)
			}
		}
	}
	if len(days.reviews) != 0 {
		t.Errorf("the business-day card was reviewed %d time(s) for a branch manager", len(days.reviews))
	}
	head, headDays := world(permission.Scope{Mode: permission.ModeAll})
	page := htmlOf(t, head.b.do(http.MethodGet, locationsHref+"?venue="+branchOther.String(), nil))
	if !strings.Contains(page, `action="`+venueSaveHref+`"`) || !strings.Contains(page, "Rusty Other") || len(headDays.reviews) == 0 {
		t.Errorf("CONTROL: head office's venue form drawn %v, names the venue %v, business day reviewed %d time(s)",
			strings.Contains(page, `action="`+venueSaveHref+`"`), strings.Contains(page, "Rusty Other"), len(headDays.reviews))
	}
}

// TestBranchView_ThePlaqueGapSentenceIsTheViews (M17-04 audit round 7): in a branch view a plaque's gap is counted from
// the view's own reads, so a gap can be another branch's record; the card's sentence says so. Head office's sentence
// (CONTROL, both an owner and a manager in 'all') is the one it always had.
func TestBranchView_ThePlaqueGapSentenceIsTheViews(t *testing.T) {
	const (
		branch = "A gap means reads this view doesn't show — another branch's record, or a read that never became a check-in."
		head   = "A gap means reads happened that never became"
	)
	for _, c := range []struct {
		role   string
		scope  permission.Scope
		branch bool
	}{
		{"manager", permission.Scope{Mode: permission.ModeLocations, Locations: []uuid.UUID{panelTestLocation, branchOther}}, true},
		{"manager", permission.Scope{Mode: permission.ModeAll}, false},
		{"owner", permission.Scope{Mode: permission.ModeAll}, false},
	} {
		w := newTwoBranchWorld(t, c.role, c.scope)
		w.records.mu.Lock()
		w.records.anomalies.Plaques = []ledger.AnomalyPlaque{{TagUID: "04AAAAAAAAAA01", LocationName: "Venue A", Records: 3, CounterGaps: 1, LargestGap: 2}}
		w.records.mu.Unlock()
		rec := w.b.do(http.MethodGet, anomaliesHref, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s/%s: GET the anomalies page answered %d", c.role, c.scope.Mode, rec.Code)
		}
		page := strings.Join(strings.Fields(rec.Body.String()), " ")
		if !strings.Contains(page, "Plaque counter gaps") {
			t.Fatalf("PREMISE: %s/%s: the plaque card is not drawn", c.role, c.scope.Mode)
		}
		if got := strings.Contains(page, branch); got != c.branch {
			t.Errorf("%s/%s: the branch sentence drawn %v, want %v", c.role, c.scope.Mode, got, c.branch)
		}
		if got := strings.Contains(page, head); got == c.branch {
			t.Errorf("%s/%s: head office's sentence drawn %v, want %v", c.role, c.scope.Mode, got, !c.branch)
		}
	}
}
