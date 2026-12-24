package handler

import (
	"context"
	"errors"
	"html"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/domain/workhours/grid"
	"github.com/atknatk/tappa/internal/permission"
)

// The overtime release's one-time announcement (T21 (a)) through the real router, with a fake of the dismissal store: who is
// shown it, what a Dismiss press writes, and that a dismissal is the membership's own. The store itself (the key, RLS, the
// value's shape) is internal/adminauth's announcement_db_test.go and internal/db's adminpreferences00165_test.go.

// fakeAnnouncements is the dismissal store, per (tenant, membership), with its call counts.
type fakeAnnouncements struct {
	mu        sync.Mutex
	dismissed map[[2]uuid.UUID]bool
	reads     int
	writes    int
	readErr   error
}

func newFakeAnnouncements() *fakeAnnouncements {
	return &fakeAnnouncements{dismissed: map[[2]uuid.UUID]bool{}}
}

func (f *fakeAnnouncements) Dismissed(_ context.Context, r adminauth.Resolved, key adminauth.AnnouncementKey) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads++
	if key != adminauth.PrefOvertimeAnnouncement {
		return false, errors.New("unexpected key " + string(key))
	}
	return f.dismissed[[2]uuid.UUID{r.TenantID, r.AdminUserID}], f.readErr
}

func (f *fakeAnnouncements) Dismiss(_ context.Context, r adminauth.Resolved, key adminauth.AnnouncementKey) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.writes++
	if key != adminauth.PrefOvertimeAnnouncement {
		return errors.New("unexpected key " + string(key))
	}
	f.dismissed[[2]uuid.UUID{r.TenantID, r.AdminUserID}] = true
	return nil
}

func (f *fakeAnnouncements) counts() (reads, writes int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reads, f.writes
}

// annPanel is a signed-in panel for one membership (member) of panelTestTenant, the Overtime page wired behind the switch (on),
// and the announcements given store.
func annPanel(t *testing.T, role string, scope permission.Scope, member uuid.UUID, on bool, store *fakeAnnouncements, suspended ...*adminauth.Suspension) *browser {
	t.Helper()
	admins := &fakeAdmins{verify: func() (adminauth.Resolved, error) {
		r := adminauth.Resolved{SessionID: panelTestSession, TenantID: panelTestTenant, AdminUserID: member,
			Role: role, FullName: "KF Admin", Scope: scope}
		if len(suspended) > 0 {
			r.Suspended = suspended[0]
		}
		return r, nil
	}}
	deps := OvertimeDeps{Rows: otRows(), Figures: &fakeOvertimeFigures{}, Today: newGrid(), TooMany: grid.ErrTooMany,
		On: func(id uuid.UUID) bool { return on && id == panelTestTenant }}
	records := newFakeLedger()
	h, err := NewAdminAuth(admins, &fakeTrail{}, records, records, &fakeReviewer{}, &fakeStaff{}, &fakeInviter{}, &fakeVenues{},
		&fakePlaques{}, &fakeRecorder{}, newFakeRules(), newFakeScribe(), newFakeBooks(), newFakeAccount(), newFakeBrands(),
		newFakeBrandWriter(), nil, &fakeNotices{}, adminTestConfig(), slog.New(slog.DiscardHandler),
		ShiftGrid(newGrid()), PanelPreferences(&fakePrefs{}), EmployeeCard(newFakeCard()), Overtime(deps), PanelAnnouncements(store))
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

// annText is the announcement's words as the page carries them, entities decoded.
const (
	annHeading = "Overtime is here."
	annFirst   = "Work Hours now shows <strong>Fixed Hours</strong> and <strong>Overtime</strong> for monthly, full-time staff with " +
		"contract hours. Fixed Hours is the week's contract hours less approved leave and paid public holidays. Overtime is what " +
		"was worked beyond that; a negative figure is a shortfall. The new <strong>Overtime</strong> page nets each person's " +
		"finished weeks into one monthly figure."
	annSecond = "Paid public holidays reduce Fixed Hours by default. You can turn this off in HR settings."
	annThird  = "Weeks locked before today don't carry these figures. To include one, unlock the week, check it and lock it again."
)

// annHome is the panel's home page, as the member sees it.
func annHome(t *testing.T, b *browser) string {
	t.Helper()
	rec := b.do(http.MethodGet, transactionsHref, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s: %d\n%s", transactionsHref, rec.Code, rec.Body.String())
	}
	return html.UnescapeString(rec.Body.String())
}

func annShown(body string) bool { return strings.Contains(body, `action="`+overtimeAnnouncementHref) }

// TestOvertimeAnnouncement_ShownToTheOwnerAndHeadOffice: the owner and a manager whose mode is 'all' see the announcement on
// the panel's sections while the switch is on -- the user's approved words verbatim, its three bold phrases bold, one Dismiss
// control bound to the press -- and on the Overtime page itself too.
func TestOvertimeAnnouncement_ShownToTheOwnerAndHeadOffice(t *testing.T) {
	for _, c := range []struct{ name, role string }{{"the owner", "owner"}, {"head office", "manager"}} {
		store := newFakeAnnouncements()
		b := annPanel(t, c.role, ownerScope(), panelTestAdmin, true, store)
		body := annHome(t, b)
		if !annShown(body) {
			t.Fatalf("%s: the announcement is not drawn", c.name)
		}
		for _, want := range []string{annHeading, annFirst, annSecond, annThird, `<input type="hidden" name="back" value="` + transactionsHref + `"`} {
			if !strings.Contains(body, want) {
				t.Errorf("%s: the page does not carry %q", c.name, want)
			}
		}
		if n := strings.Count(body, ">Dismiss</button>"); n != 1 {
			t.Errorf("%s: %d Dismiss buttons, want one", c.name, n)
		}
		if reads, writes := store.counts(); reads != 1 || writes != 0 {
			t.Errorf("%s: %d reads, %d writes for one page; want 1, 0", c.name, reads, writes)
		}
		ot := b.do(http.MethodGet, overtimeHref+"?month=2026-06", nil)
		if ot.Code != http.StatusOK || !annShown(ot.Body.String()) {
			t.Errorf("%s: the Overtime page (%d) does not draw the announcement", c.name, ot.Code)
		}
	}
}

// TestOvertimeAnnouncement_OpensWithItsHeading (coordinator decision 2026-12-24): nothing is added before the approved words --
// the notice's first text is "Overtime is here.", with none of the panel notice's opening words before it.
func TestOvertimeAnnouncement_OpensWithItsHeading(t *testing.T) {
	body := annHome(t, annPanel(t, "owner", ownerScope(), panelTestAdmin, true, newFakeAnnouncements()))
	end := strings.Index(body, `action="`+overtimeAnnouncementHref)
	if end < 0 {
		t.Fatal("PREMISE: the announcement is not drawn")
	}
	start := strings.LastIndex(body[:end], `<div role="status"`)
	if start < 0 {
		t.Fatal("the announcement is not a polite status notice")
	}
	block := body[start:end]
	for _, label := range []string{"Heads up", "Done", "Not done"} {
		if strings.Contains(block, label) {
			t.Errorf("the announcement carries the label %q", label)
		}
	}
	first := regexp.MustCompile(`(?s)</span>\s*<div[^>]*>\s*<p[^>]*>([^<]*)</p>`).FindStringSubmatch(block)
	if first == nil || first[1] != annHeading {
		t.Errorf("the announcement's first text is %q, want %q", first, annHeading)
	}
}

// TestOvertimeAnnouncement_NotShownToABranchManager: a manager whose mode is 'locations' is never shown it -- with one branch
// or several -- and its chrome does not even ask the store; its press writes nothing.
func TestOvertimeAnnouncement_NotShownToABranchManager(t *testing.T) {
	for name, scope := range map[string]permission.Scope{
		"one branch":      branchScope(gridVenue),
		"several":         branchScope(gridVenue, uuid.New()),
		"an empty branch": branchScope(),
	} {
		store := newFakeAnnouncements()
		b := annPanel(t, "manager", scope, panelTestAdmin, true, store)
		if body := annHome(t, b); annShown(body) || strings.Contains(body, annHeading) {
			t.Errorf("%s: a branch manager is shown the announcement", name)
		}
		rec := b.do(http.MethodPost, overtimeAnnouncementHref, url.Values{"back": {transactionsHref}})
		if rec.Code != http.StatusSeeOther {
			t.Errorf("%s: a branch manager's press answered %d, want 303", name, rec.Code)
		}
		if reads, writes := store.counts(); reads != 0 || writes != 0 {
			t.Errorf("%s: a branch manager's panel read %d and wrote %d dismissals; want none", name, reads, writes)
		}
	}
}

// TestOvertimeAnnouncement_NotShownWhenTheSwitchIsOff: a business off the Work Hours switch draws no announcement for the
// owner, reads nothing for it, and its press is the router's own 404 (the Overtime page's gate); the positive control is the
// same panel with the switch on.
func TestOvertimeAnnouncement_NotShownWhenTheSwitchIsOff(t *testing.T) {
	store := newFakeAnnouncements()
	off := annPanel(t, "owner", ownerScope(), panelTestAdmin, false, store)
	if body := annHome(t, off); annShown(body) || strings.Contains(body, annHeading) {
		t.Error("the switch off: the owner is shown the announcement")
	}
	if rec := off.do(http.MethodPost, overtimeAnnouncementHref, url.Values{"back": {transactionsHref}}); rec.Code != http.StatusNotFound {
		t.Errorf("the switch off: the press answered %d, want 404", rec.Code)
	}
	if reads, writes := store.counts(); reads != 0 || writes != 0 {
		t.Errorf("the switch off: %d reads, %d writes; want none", reads, writes)
	}
	if !annShown(annHome(t, annPanel(t, "owner", ownerScope(), panelTestAdmin, true, newFakeAnnouncements()))) {
		t.Error("CONTROL: the switch on does not draw the announcement")
	}
}

// TestOvertimeAnnouncement_GoneAfterDismissal: Dismiss writes the membership's dismissal once and returns to the page it was
// pressed on; from then on no section draws the announcement. A crafted back address does not leave the panel.
func TestOvertimeAnnouncement_GoneAfterDismissal(t *testing.T) {
	store := newFakeAnnouncements()
	b := annPanel(t, "owner", ownerScope(), panelTestAdmin, true, store)
	if !annShown(annHome(t, b)) {
		t.Fatal("PREMISE: the announcement is not drawn before the press")
	}
	rec := b.do(http.MethodPost, overtimeAnnouncementHref, url.Values{"back": {overtimeHref}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != overtimeHref {
		t.Fatalf("the press: %d to %q, want 303 to %s", rec.Code, rec.Header().Get("Location"), overtimeHref)
	}
	if _, writes := store.counts(); writes != 1 {
		t.Fatalf("the press wrote %d dismissals, want 1", writes)
	}
	if body := annHome(t, b); annShown(body) || strings.Contains(body, annHeading) {
		t.Error("the announcement is drawn after its dismissal")
	}
	if ot := b.do(http.MethodGet, overtimeHref+"?month=2026-06", nil); annShown(ot.Body.String()) {
		t.Error("the Overtime page draws the announcement after its dismissal")
	}
	for _, crafted := range []string{"https://example.com/", "//example.com/admin", "/admin/../t"} {
		rec := b.do(http.MethodPost, overtimeAnnouncementHref, url.Values{"back": {crafted}})
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != transactionsHref {
			t.Errorf("back %q: %d to %q, want 303 to the panel's home", crafted, rec.Code, rec.Header().Get("Location"))
		}
	}
}

// TestOvertimeAnnouncement_OneMembershipsDismissalIsItsOwn: two head-office memberships of one business share the store; the
// first one's press hides the announcement for it alone -- the second still sees it until it presses too.
func TestOvertimeAnnouncement_OneMembershipsDismissalIsItsOwn(t *testing.T) {
	store := newFakeAnnouncements()
	other := uuid.MustParse("00000000-0000-4000-8000-0000000021a2")
	owner := annPanel(t, "owner", ownerScope(), panelTestAdmin, true, store)
	head := annPanel(t, "manager", ownerScope(), other, true, store)
	if rec := owner.do(http.MethodPost, overtimeAnnouncementHref, url.Values{"back": {transactionsHref}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("the owner's press: %d", rec.Code)
	}
	if annShown(annHome(t, owner)) {
		t.Error("the owner still sees the announcement it dismissed")
	}
	if !annShown(annHome(t, head)) {
		t.Fatal("the owner's dismissal hid the announcement from another membership")
	}
	if rec := head.do(http.MethodPost, overtimeAnnouncementHref, url.Values{"back": {transactionsHref}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("the second membership's press: %d", rec.Code)
	}
	if annShown(annHome(t, head)) {
		t.Error("the second membership still sees the announcement it dismissed")
	}
}

// TestOvertimeAnnouncement_NotDrawnWhileSuspended (lens, 2026-12-24): a suspended business's chrome draws no announcement --
// its Dismiss is a write the suspension refuses -- and reads nothing for it; the same membership, not dismissed, sees it again
// once the suspension lifts.
func TestOvertimeAnnouncement_NotDrawnWhileSuspended(t *testing.T) {
	store := newFakeAnnouncements()
	held := &adminauth.Suspension{Since: suspendedSince, Reason: string(db.SuspensionNonPayment)}
	if body := annHome(t, annPanel(t, "owner", ownerScope(), panelTestAdmin, true, store, held)); annShown(body) || strings.Contains(body, annHeading) {
		t.Error("a suspended business draws the announcement")
	}
	if reads, writes := store.counts(); reads != 0 || writes != 0 {
		t.Errorf("a suspended business's chrome read %d and wrote %d dismissals; want none", reads, writes)
	}
	if !annShown(annHome(t, annPanel(t, "owner", ownerScope(), panelTestAdmin, true, store))) {
		t.Error("after the suspension lifts the announcement, never dismissed, is not drawn again")
	}
}

// TestOvertimeAnnouncement_AFailedReadDrawsNothing: the chrome's rule -- a dismissal that cannot be read draws no
// announcement (never "dismissed" in the store) and the page still renders.
func TestOvertimeAnnouncement_AFailedReadDrawsNothing(t *testing.T) {
	store := newFakeAnnouncements()
	store.readErr = errors.New("read failed")
	if annShown(annHome(t, annPanel(t, "owner", ownerScope(), panelTestAdmin, true, store))) {
		t.Error("a failed read drew the announcement")
	}
	if _, writes := store.counts(); writes != 0 {
		t.Errorf("a failed read wrote %d dismissals", writes)
	}
}

// TestOvertimeAnnouncement_TheRouteIsInTheInventory: the press is class "free" (one's own preference, as the column menus).
// That the suspension gate stops it is not checked here: the generic walk proves it for every inventoried write
// (TestSuspensionRoutes_EveryPanelWriteIsGatedOrANamedException, with TestPanelWrites_EveryInventoriedWriteIsInTheSuspensionWalk
// holding the route to that walk).
func TestOvertimeAnnouncement_TheRouteIsInTheInventory(t *testing.T) {
	if got := panelRouteScopes[routeKey(http.MethodPost, overtimeAnnouncementHref)]; got != scopeFree {
		t.Errorf("POST %s is %s, want %s", overtimeAnnouncementHref, got, scopeFree)
	}
}
