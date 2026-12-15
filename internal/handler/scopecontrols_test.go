package handler

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/liveqr"
	"github.com/atknatk/tappa/internal/permission"
)

// TestBranchControls_ABranchManagerIsDrawnNoHeadOfficeControl (M17-04, ADR 0052 Ç1): the writes a branch manager may
// not make -- a venue, a department, a plaque, a live QR screen, a person's move and deactivation -- are not drawn for
// it as buttons the server would refuse. On its own branch's Locations page there is no "Add venue", "Edit venue",
// department link, plaque "Open", live QR add or Remove; on its own person's card there is no "Save placement" and no
// "Deactivate", and one sentence says who can. CONTROL: the owner and a head-office manager are drawn every one.
func TestBranchControls_ABranchManagerIsDrawnNoHeadOfficeControl(t *testing.T) {
	now := time.Now()
	locationsControls := []string{"Add venue", "Edit venue", "Add a department", "Edit Kitchen", "Add a live QR screen",
		`name="display_id"`, "?plaque=04AABBCCDDEE01#plaque"}
	cardControls := []string{"Save placement", ">Deactivate</a>"}
	const cardSentence = "Only the owner or head office can move or deactivate somebody."
	for _, who := range []struct {
		name   string
		role   string
		scope  func(venue uuid.UUID) permission.Scope
		branch bool
	}{
		{"a branch manager", "manager", func(v uuid.UUID) permission.Scope {
			return permission.Scope{Mode: permission.ModeLocations, Locations: []uuid.UUID{v}}
		}, true},
		{"CONTROL: the owner", "owner", func(uuid.UUID) permission.Scope { return permission.Scope{Mode: permission.ModeAll} }, false},
		{"CONTROL: head office", "manager", func(uuid.UUID) permission.Scope { return permission.Scope{Mode: permission.ModeAll} }, false},
	} {
		t.Run(who.name, func(t *testing.T) {
			venues := twoVenues()
			venue := venues.screen.Venues[0]
			venues.beyondVenues = map[uuid.UUID]tenant.Venue{venue.ID: venue}
			venues.screen.Departments = append(venues.screen.Departments, tenant.Department{ID: uuid.New(), LocationID: venue.ID,
				LocationName: venue.Name, Name: "Kitchen", CreatedAt: now})
			wall := venue.ID
			plaques := &fakePlaques{screen: tenant.PlaqueScreen{Zone: time.UTC, Plaques: []tenant.Plaque{
				{UID: "04AABBCCDDEE01", Status: "active", LocationID: &wall}}}}
			svc := &fakeLiveQR{list: []liveqr.Listed{{ID: uuid.New(), State: liveqr.StateWaiting, CreatedAt: now, PairingExpiresAt: now.Add(9 * time.Minute)}}}
			scope := who.scope(venue.ID)
			admins := &fakeAdmins{verify: func() (adminauth.Resolved, error) {
				return adminauth.Resolved{SessionID: panelTestSession, TenantID: panelTestTenant, AdminUserID: panelTestAdmin,
					Role: who.role, FullName: "KF " + who.role, Scope: scope}, nil
			}}
			prefs := &fakePrefs{choice: adminauth.UnitChoice{Selected: true, Unit: adminauth.PanelUnit{LocationID: venue.ID}}}
			b := newBrowser(t, newAdminRouterWithPlaques(t, admins, venues, plaques, LiveQRScreens(svc, liveQRScreenURLForTest), PanelPreferences(prefs)))
			b.cookies[adminauth.CookieName] = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

			res := b.do(http.MethodGet, locationsHref+"?at="+venue.ID.String(), nil)
			if res.Code != http.StatusOK {
				t.Fatalf("Locations: %d", res.Code)
			}
			page := res.Body.String()
			if !strings.Contains(page, venue.Name) || !strings.Contains(page, "Live QR screens") {
				t.Fatalf("PREMISE: the venue's detail and its live QR block are not on the page")
			}
			for _, c := range locationsControls {
				if got := strings.Contains(page, c); got == who.branch {
					t.Errorf("Locations: %q drawn %v, want %v", c, got, !who.branch)
				}
			}
			// The venue's own form, reached by its address (audit round 2, item 6): its side column offers no
			// "Add a department" and no department's "Edit" to a branch manager either.
			res = b.do(http.MethodGet, locationsHref+"?venue="+venue.ID.String(), nil)
			if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "Kitchen") {
				t.Fatalf("PREMISE: the venue's form with its department: %d", res.Code)
			}
			for _, c := range []string{"Add a department", "Edit Kitchen"} {
				if got := strings.Contains(res.Body.String(), c); got == who.branch {
					t.Errorf("the venue's form: %q drawn %v, want %v", c, got, !who.branch)
				}
			}
		})
	}
	// The card, through the roster's own panel.
	for _, who := range []struct {
		name   string
		role   string
		scope  permission.Scope
		branch bool
	}{
		{"a branch manager", "manager", permission.Scope{Mode: permission.ModeLocations, Locations: []uuid.UUID{panelTestLocation}}, true},
		{"CONTROL: the owner", "owner", permission.Scope{Mode: permission.ModeAll}, false},
		{"CONTROL: head office", "manager", permission.Scope{Mode: permission.ModeAll}, false},
	} {
		t.Run("card, "+who.name, func(t *testing.T) {
			home := panelTestLocation
			person := uuid.New()
			staff := &fakeStaff{person: &tenant.Person{ID: person, Name: "Ana Abela", Status: "active", LocationID: &home, LocationName: "Alpha"}}
			prefs := &fakePrefs{choice: adminauth.UnitChoice{Selected: true, Unit: adminauth.PanelUnit{LocationID: panelTestLocation}}}
			b, _ := scopedBrowserOf(t, who.role, who.scope, prefs, staff, &fakeTrail{})
			res := b.do(http.MethodGet, employeesHref+"?manage="+person.String(), nil)
			if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "Ana Abela") {
				t.Fatalf("PREMISE: the card did not open (%d)", res.Code)
			}
			page := res.Body.String()
			for _, c := range cardControls {
				if got := strings.Contains(page, c); got == who.branch {
					t.Errorf("card: %q drawn %v, want %v", c, got, !who.branch)
				}
			}
			if got := strings.Contains(page, cardSentence); got != who.branch {
				t.Errorf("card: the who-can sentence drawn %v, want %v", got, who.branch)
			}
		})
	}
}
