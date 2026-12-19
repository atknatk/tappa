package handler

// scopegolden_test.go -- M17-04's acceptance criterion "for the owner and head office the goldens are byte for byte
// the same": the five sections the card filters -- the people list, the approval queue, the claim queue, the manual
// entry form and Locations -- answered through the real router over fixed fakes, for an owner and for a head-office
// manager (kip `all`).
//
// The people list is answered twice: as a list, and with a person's action card open (?manage=) -- the card is
// where M17-04 withholds the move and the deactivation from a branch manager, so its owner bytes are held too.
//
// THE GOLDENS WERE WRITTEN BEFORE THE CARD. This file was copied into a `git worktree` of 0adbb591 (the tree M17-04
// was built on) and run there with TAPPA_WRITE_SCOPE_GOLDEN=1; testdata/m1704/ holds what that tree answered, and is
// never rewritten from later code. The file uses nothing M17-04 added, so the same copy compiles in both trees.
// The write mode writes only files that do not exist and then fails (the unbranded golden's rule): replacing a
// golden means deleting it first, in a visible edit.
//
// ONE NAMED EDIT SINCE (M17-07, 2026-12-15): the card's deactivation offer said "Asks first. It cannot be undone
// afterwards." -- untrue once an archive can be undone (ADR 0052 K3) -- and now says "Asks first, and asks for their
// last working day." The two card goldens were edited by that one substitution and nothing else (the measured
// difference was exactly its 5 bytes); every other byte is still 0adbb591's.
//
// WHAT IS MASKED: today's date. The manual entry form prefills it (`value="YYYY-MM-DD"`), so the response carries
// the clock; every occurrence of today's and yesterday's date in UTC (the fakes' zone) is replaced by a fixed word
// before the comparison. Every other time on these pages is a fixed instant far in the past, which queueWhen and the
// roster print as a date, not as "today".

import (
	"bytes"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/domain/claim"
	"github.com/atknatk/tappa/internal/domain/ledger"
	"github.com/atknatk/tappa/internal/domain/manual"
	"github.com/atknatk/tappa/internal/domain/tap"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/permission"
)

var (
	goldenVenueA  = uuid.MustParse("a0000000-0000-4000-8000-00000000000a")
	goldenVenueB  = uuid.MustParse("b0000000-0000-4000-8000-00000000000b")
	goldenPersonA = uuid.MustParse("a1000000-0000-4000-8000-0000000000a1")
	goldenPersonB = uuid.MustParse("b1000000-0000-4000-8000-0000000000b1")
	goldenRecA    = uuid.MustParse("a2000000-0000-4000-8000-0000000000a2")
	goldenRecB    = uuid.MustParse("b2000000-0000-4000-8000-0000000000b2")
	goldenClaim   = uuid.MustParse("c3000000-0000-4000-8000-0000000000c3")
	goldenAnchor  = uuid.MustParse("c4000000-0000-4000-8000-0000000000c4")
	goldenDept    = uuid.MustParse("d5000000-0000-4000-8000-0000000000d5")
	goldenAt      = time.Date(2026, 3, 4, 9, 30, 0, 0, time.UTC)
)

// scopeGoldenPanel is one panel over fixed fakes: two venues, a person at each, a flagged record of each, one claim,
// a department, the manual form's subject.
func scopeGoldenPanel(t *testing.T, role string, scope permission.Scope) *browser {
	t.Helper()
	return scopeGoldenPanelWith(t, role, scope)
}

// scopeGoldenPanelWith is scopeGoldenPanel with more panel options (M17-06: the card's service).
func scopeGoldenPanelWith(t *testing.T, role string, scope permission.Scope, more ...AdminAuthOption) *browser {
	t.Helper()
	admins := &fakeAdmins{verify: func() (adminauth.Resolved, error) {
		return adminauth.Resolved{SessionID: panelTestSession, TenantID: panelTestTenant, AdminUserID: panelTestAdmin,
			Role: role, FullName: "Golden Admin", Scope: scope}, nil
	}}
	records := newFakeLedger()
	records.roster = ledger.RosterScreen{
		RosterPage: ledger.RosterPage{Queried: true, Zone: time.UTC, People: []ledger.Person{
			{ID: goldenPersonA, Name: "Ana Abela", Status: "active", Role: "Cook", HasHome: true, LocationName: "Alpha"},
			{ID: goldenPersonB, Name: "Ben Borg", Status: "invited", HasHome: true, LocationName: "Beta"},
		}},
		Options: ledger.Options{Locations: []ledger.Option{{ID: goldenVenueA, Label: "Alpha"}, {ID: goldenVenueB, Label: "Beta"}}},
	}
	trust := int16(20)
	records.queue = ledger.QueuePage{Queried: true, Zone: time.UTC, Records: []ledger.Record{
		{ID: goldenRecA, OccurredAt: goldenAt, Direction: "in", Trust: &trust, Verdict: "flag", Channel: "nfc", Queued: true},
		{ID: goldenRecB, OccurredAt: goldenAt.Add(time.Hour), Direction: "out", Trust: &trust, Verdict: "flag", Channel: "qr", Queued: true},
	}}
	claims := &fakeClaimQueue{zone: time.UTC, claims: []*fakeClaim{{
		in: claim.Inspection{ClaimID: goldenClaim, EmployeeID: goldenPersonA, Kind: claim.KindOut, ClaimedAt: goldenAt.Add(8 * time.Hour),
			CreatedAt: goldenAt.Add(9 * time.Hour), State: claim.StatePending,
			Anchor: claim.Event{ID: goldenAnchor, Direction: tap.TypeIn, At: goldenAt, Channel: tap.ChannelNFC}},
		shift: &tap.Shift{Start: 9 * time.Hour, End: 17 * time.Hour, Timezone: "UTC"},
	}}}
	venues := &fakeVenues{screen: tenant.VenueScreen{
		Venues: []tenant.Venue{
			{ID: goldenVenueA, Name: "Alpha", CreatedAt: goldenAt, DepartmentCount: 1},
			{ID: goldenVenueB, Name: "Beta", CreatedAt: goldenAt},
		},
		Departments: []tenant.Department{{ID: goldenDept, LocationID: goldenVenueA, LocationName: "Alpha", Name: "Kitchen", CreatedAt: goldenAt}},
	}}
	entries := &fakeRecorder{subject: manual.Subject{EmployeeID: goldenPersonA, Name: "Ana Abela", Status: "active", LocationName: "Alpha",
		Venues: []manual.Venue{{ID: goldenVenueA, Name: "Alpha"}, {ID: goldenVenueB, Name: "Beta"}}, Zone: "UTC"}}
	home := goldenVenueA
	staff := &fakeStaff{person: &tenant.Person{ID: goldenPersonA, Name: "Ana Abela", Status: "active", LocationID: &home, LocationName: "Alpha"}}
	h, err := NewAdminAuth(admins, &fakeTrail{}, records, records, &fakeReviewer{}, staff, &fakeInviter{}, venues,
		&fakePlaques{}, entries, newFakeRules(), newFakeScribe(), newFakeBooks(), newFakeAccount(), newFakeBrands(),
		newFakeBrandWriter(), nil, &fakeNotices{}, adminTestConfig(), slog.New(slog.DiscardHandler),
		append([]AdminAuthOption{PunchClaims(claims, claims)}, more...)...)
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

// scopeGoldenPages is the card's five sections.
func scopeGoldenPages() []struct{ name, href string } {
	return []struct{ name, href string }{
		{"people", employeesHref},
		{"card", employeesHref + "?manage=" + goldenPersonA.String()},
		{"review", reviewHref},
		{"claims", claimsHref},
		{"manual", manualEntryHref + "?id=" + goldenPersonA.String()},
		{"locations", locationsHref},
	}
}

// scopeGoldenMask replaces today's and yesterday's UTC date (the manual form's prefill) by a fixed word.
func scopeGoldenMask(body []byte) []byte {
	now := time.Now().UTC()
	for _, d := range []time.Time{now, now.AddDate(0, 0, -1), now.AddDate(0, 0, 1)} {
		body = bytes.ReplaceAll(body, []byte(d.Format("2006-01-02")), []byte("MASKED-DATE"))
	}
	return body
}

// TestScopeGolden_OwnerAndHeadOfficeAnswerAsBeforeTheCard: each section, for the owner and for a head-office
// manager, is byte for byte what 0adbb591 answered (testdata/m1704/).
func TestScopeGolden_OwnerAndHeadOfficeAnswerAsBeforeTheCard(t *testing.T) {
	write := os.Getenv("TAPPA_WRITE_SCOPE_GOLDEN") == "1"
	wrote := 0
	for _, who := range []struct {
		name  string
		role  string
		scope permission.Scope
	}{
		{"owner", "owner", permission.Scope{Mode: permission.ModeAll}},
		{"headoffice", "manager", permission.Scope{Mode: permission.ModeAll}},
	} {
		for _, p := range scopeGoldenPages() {
			res := scopeGoldenPanel(t, who.role, who.scope).do(http.MethodGet, p.href, nil)
			if res.Code != http.StatusOK {
				t.Errorf("%s %s: %d, want 200", who.name, p.name, res.Code)
				continue
			}
			got := scopeGoldenMask(res.Body.Bytes())
			path := filepath.Join("testdata", "m1704", p.name+"-"+who.name+".html")
			if write {
				if _, err := os.Stat(path); err == nil {
					continue
				}
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, got, 0o644); err != nil {
					t.Fatal(err)
				}
				wrote++
				continue
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("%s: %v (the goldens are written on 0adbb591, never from this tree)", path, err)
			}
			if !bytes.Equal(got, want) {
				i := 0
				for i < len(got) && i < len(want) && got[i] == want[i] {
					i++
				}
				lo := max(0, i-200)
				t.Errorf("%s %s: %d bytes, golden %d; first difference at byte %d:\n got: %q\nwant: %q", who.name, p.name,
					len(got), len(want), i, got[lo:min(len(got), i+200)], want[lo:min(len(want), i+200)])
			}
		}
	}
	if write {
		t.Fatalf("wrote %d golden(s); the write mode never passes", wrote)
	}
}
