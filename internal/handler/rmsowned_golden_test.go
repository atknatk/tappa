package handler

// rmsowned_golden_test.go -- M17-54's acceptance 4 (docs/plan/m17-ik.md M17-54): a row with no external ref, and a
// business that is not connected to its RMS, answer byte for byte what they answered before the card. Four pages
// are held, each for a row with a ref and for one without: the People page with the person's action card open (the
// move form), the person card's edit page (the employment, pay and unit forms), Locations and the venue's edit form
// (its name).
//
// THE GOLDENS ARE CI'S AND THEY WERE RECORDED BEFORE THE CARD'S CODE. This file's first commit used nothing M17-54
// adds; CI ran it on the tree M17-54 was cut from (92c3282a), every golden was missing, and each failure printed the
// page gzipped and base64-encoded on one line ("GOLDEN <file> <data>") -- cardgolden_test.go's rule. The files in
// testdata/m1754/ are those lines, committed in a visible edit, and are never rewritten from later code.
//
// WHAT IS MASKED: today's date (scopeGoldenMask).

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/domain/ledger"
	"github.com/atknatk/tappa/internal/domain/manual"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/permission"
)

// The refs the "ref" variant gives the person and the first venue.
const (
	rmsGoldenPersonRef = "emp-ana"
	rmsGoldenVenueRef  = "loc-alpha"
)

// rmsGoldenWorld is an owner's panel over fixed fakes: two venues (Alpha, Beta) and a department at Alpha, a person
// at Alpha, the card's service wired with that person's card. refs gives the person and Alpha an external ref; Beta
// has one only when betaRef is set (never in a golden). tweak, when set, sees the fakes before the panel is built
// (rmsowned_test.go reads what the panel handed them).
type rmsGoldenWorld struct {
	refs    bool
	betaRef bool
	more    []AdminAuthOption
	tweak   func(rmsGoldenFakes)
}

// rmsGoldenFakes are the panel's fakes a test reads after a press.
type rmsGoldenFakes struct {
	venues *fakeVenues
	staff  *fakeStaff
	card   *fakeCard
}

func (g rmsGoldenWorld) panel(t *testing.T) *browser {
	t.Helper()
	admins := &fakeAdmins{verify: func() (adminauth.Resolved, error) {
		return adminauth.Resolved{SessionID: panelTestSession, TenantID: panelTestTenant, AdminUserID: panelTestAdmin,
			Role: "owner", FullName: "Golden Admin", Scope: permission.Scope{Mode: permission.ModeAll}}, nil
	}}
	personRef, venueRef := "", ""
	if g.refs {
		personRef, venueRef = rmsGoldenPersonRef, rmsGoldenVenueRef
	}
	records := newFakeLedger()
	records.roster = ledger.RosterScreen{
		RosterPage: ledger.RosterPage{Queried: true, Zone: time.UTC, People: []ledger.Person{
			{ID: goldenPersonA, Name: "Ana Abela", Status: "active", Role: "Cook", HasHome: true, LocationName: "Alpha"},
			{ID: goldenPersonB, Name: "Ben Borg", Status: "invited", HasHome: true, LocationName: "Beta"},
		}},
		Options: ledger.Options{
			Locations:   []ledger.Option{{ID: goldenVenueA, Label: "Alpha"}, {ID: goldenVenueB, Label: "Beta"}},
			Departments: []ledger.Option{{ID: goldenDept, Label: "Kitchen"}},
		},
	}
	venues := &fakeVenues{screen: tenant.VenueScreen{
		Venues: []tenant.Venue{
			{ID: goldenVenueA, Name: "Alpha", CreatedAt: goldenAt, DepartmentCount: 1, ExternalRef: venueRef},
			{ID: goldenVenueB, Name: "Beta", CreatedAt: goldenAt},
		},
		Departments: []tenant.Department{{ID: goldenDept, LocationID: goldenVenueA, LocationName: "Alpha", Name: "Kitchen", CreatedAt: goldenAt}},
	}}
	entries := &fakeRecorder{subject: manual.Subject{EmployeeID: goldenPersonA, Name: "Ana Abela", Status: "active", LocationName: "Alpha",
		Venues: []manual.Venue{{ID: goldenVenueA, Name: "Alpha"}, {ID: goldenVenueB, Name: "Beta"}}, Zone: "UTC"}}
	home := goldenVenueA
	staff := &fakeStaff{person: &tenant.Person{ID: goldenPersonA, Name: "Ana Abela", Status: "active", LocationID: &home,
		LocationName: "Alpha", ExternalRef: personRef}}
	card := newFakeCard()
	c := card.cards[cardPersonHome]
	c.ID, c.Name, c.LocationID, c.LocationName, c.ExternalRef = goldenPersonA, "Ana Abela", &home, "Alpha", personRef
	card.cards = map[uuid.UUID]tenant.Card{goldenPersonA: c}
	if g.betaRef {
		venues.screen.Venues[1].ExternalRef = "loc-beta"
	}
	if g.tweak != nil {
		g.tweak(rmsGoldenFakes{venues: venues, staff: staff, card: card})
	}
	h, err := NewAdminAuth(admins, &fakeTrail{}, records, records, &fakeReviewer{}, staff, &fakeInviter{}, venues,
		&fakePlaques{}, entries, newFakeRules(), newFakeScribe(), newFakeBooks(), newFakeAccount(), newFakeBrands(),
		newFakeBrandWriter(), nil, &fakeNotices{}, adminTestConfig(), slog.New(slog.DiscardHandler),
		append([]AdminAuthOption{EmployeeCard(card)}, g.more...)...)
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

// rmsGoldenPages are the four pages, by golden name.
func rmsGoldenPages() []struct{ name, href string } {
	return []struct{ name, href string }{
		{"people-card", employeesHref + "?manage=" + goldenPersonA.String()},
		{"card-edit", employeeCardEditHref + "?id=" + goldenPersonA.String()},
		{"locations", locationsHref},
		{"venue-form", locationsHref + "?venue=" + goldenVenueA.String()},
	}
}

// rmsGoldenFile is a page's golden: <name>-owner.html, or <name>-ref-owner.html for the ref variant.
func rmsGoldenFile(name string, refs bool) string {
	if refs {
		name += "-ref"
	}
	return filepath.Join("testdata", "m1754", name+"-owner.html")
}

// rmsGoldenGet answers one page, masked; a non-200 is the test's failure.
func rmsGoldenGet(t *testing.T, b *browser, name, href string) []byte {
	t.Helper()
	res := b.do(http.MethodGet, href, nil)
	if res.Code != http.StatusOK {
		t.Fatalf("%s: %d, want 200", name, res.Code)
	}
	return scopeGoldenMask(res.Body.Bytes())
}

// rmsGoldenCompare holds got against the golden at path; a missing golden prints it (CI's rule, above).
func rmsGoldenCompare(t *testing.T, name, path string, got []byte) {
	t.Helper()
	want, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		var z bytes.Buffer
		gz := gzip.NewWriter(&z)
		if _, err := gz.Write(got); err != nil {
			t.Fatal(err)
		}
		if err := gz.Close(); err != nil {
			t.Fatal(err)
		}
		t.Errorf("GOLDEN %s %s", path, base64.StdEncoding.EncodeToString(z.Bytes()))
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		i := 0
		for i < len(got) && i < len(want) && got[i] == want[i] {
			i++
		}
		lo := max(0, i-200)
		t.Errorf("%s: %d bytes, golden %d; first difference at byte %d:\n got: %q\nwant: %q", name,
			len(got), len(want), i, got[lo:min(len(got), i+200)], want[lo:min(len(want), i+200)])
	}
}

// TestRMSOwnedGolden_TheFourPagesBeforeTheCard records (and from then on holds) the four pages for a row with a
// ref and one without, in a panel that reads no RMS mark -- the tree the card was cut from.
func TestRMSOwnedGolden_TheFourPagesBeforeTheCard(t *testing.T) {
	for _, refs := range []bool{false, true} {
		b := rmsGoldenWorld{refs: refs}.panel(t)
		for _, p := range rmsGoldenPages() {
			rmsGoldenCompare(t, p.name, rmsGoldenFile(p.name, refs), rmsGoldenGet(t, b, p.name, p.href))
		}
	}
}
