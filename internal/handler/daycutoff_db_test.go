package handler

// daycutoff_db_test.go -- the business day's two presses over HTTP against REAL Postgres, the
// real tenant.DayCutoffs behind the router (accountsection_db_test.go's argument: "Set was
// called zero times" against a double is a statement about the double). The test builds its
// OWN business; the shared seed tenants are never written.

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/test/dbenv"
)

type dayDBFixture struct {
	data   *db.DB
	router http.Handler
	tenant uuid.UUID
	admin  uuid.UUID
	// venues is the locations section's double: the venue page is drawn from it, the
	// business day block from the database.
	venues *fakeVenues
}

func newDayDBFixture(t *testing.T, role string) *dayDBFixture {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dbenv.Skip(t, "DATABASE_URL not set; skipping the business day end-to-end tests (real Postgres required)")
	}
	data, err := db.New(context.Background(), &config.Config{DatabaseURL: config.NewDSN(dsn)})
	if err != nil {
		t.Fatalf("db.New: %v", err)
	}
	t.Cleanup(data.Close)
	f := &dayDBFixture{data: data, tenant: uuid.New(), admin: uuid.New(), venues: &fakeVenues{}}
	f.exec(t, f.tenant, `INSERT INTO tenants (id, name, vat_number, business_type, structure)
	                     VALUES ($1, 'Business Day Fixture Ltd', $2, 'restaurant', 'multi')`, f.tenant, "VAT-"+f.tenant.String())
	trail, err := audit.New(data)
	if err != nil {
		t.Fatal(err)
	}
	dir, err := tenant.NewDirectory(data, nil)
	if err != nil {
		t.Fatal(err)
	}
	days, err := tenant.NewDayCutoffs(data, trail, dir, discardLogger())
	if err != nil {
		t.Fatal(err)
	}
	// A REAL ADMIN ROW AND A REAL SESSION (M17-28): since 00160 every level's write is a dated row whose writer is an
	// admin_users row of the business and the transaction's actor, so Set needs the verified session's Actor for the
	// business and the branch as it did for a person -- and only adminauth.Verify makes one (redline R5d). The fixture
	// signs its row in once through the real Manager and hands the panel's double that verified session. Its role is
	// the row's; its scope is cleared so the double gives it the fixture's 'all' as before (fakeAdmins.Verify): these
	// tests are about the business day's presses, not M17-04's branch scope (a manager is born 'locations', 00136).
	// The row is COMMITTED: hold the operator-tables lock shared while this fixture lives (holdPanelTablesLock says why).
	t.Cleanup(holdPanelTablesLock(t))
	email := "day-fixture-" + uuid.NewString() + "@example.test"
	f.exec(t, f.tenant, `INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role, status)
	                     VALUES ($1, $2, 'Fixture Admin', $3, $4, $5, 'active')`, f.admin, f.tenant, email, ownerDigest, role)
	mgr, err := adminauth.New(data, &config.Config{DatabaseURL: config.NewDSN(dsn),
		SessionHMACKey: config.NewKey([]byte("0123456789abcdef0123456789abcdef"))})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	signIn, err := mgr.Authenticate(ctx, email, ownerPassword)
	if err != nil {
		t.Fatalf("sign the fixture's admin in: %v", err)
	}
	var issued adminauth.Issued
	for _, v := range signIn.Verified() {
		if v.TenantID == f.tenant && v.AdminUserID == f.admin {
			if issued, err = mgr.Issue(ctx, v); err != nil {
				t.Fatalf("issue the fixture's session: %v", err)
			}
		}
	}
	if issued.Session.ID == uuid.Nil {
		t.Fatalf("the fixture's admin did not verify (%d candidate(s))", len(signIn.Verified()))
	}
	admins := &fakeAdmins{verify: func() (adminauth.Resolved, error) {
		r, err := mgr.Verify(context.Background(), issued.Token)
		if err != nil {
			return r, err
		}
		if r.Role != role || r.AdminUserID != f.admin || r.TenantID != f.tenant {
			return adminauth.Resolved{}, fmt.Errorf("the fixture's session resolved %s/%s in %s, want %s/%s in %s",
				r.AdminUserID, r.Role, r.TenantID, f.admin, role, f.tenant)
		}
		r.Scope = permission.Scope{}
		return r, nil
	}}
	records := newFakeLedger()
	h, err := NewAdminAuth(admins, trail, records, records, &fakeReviewer{}, &fakeStaff{}, &fakeInviter{}, f.venues,
		&fakePlaques{}, &fakeRecorder{}, newFakeRules(), newFakeScribe(), newFakeBooks(), newFakeAccount(), newFakeBrands(),
		newFakeBrandWriter(), nil, &fakeNotices{}, adminTestConfig(), discardLogger(), BusinessDays(days))
	if err != nil {
		t.Fatal(err)
	}
	r := chi.NewRouter()
	h.Mount(r)
	registerPanel(r, h)
	f.router = r
	return f
}

func (f *dayDBFixture) exec(t *testing.T, tenantID uuid.UUID, sql string, args ...any) {
	t.Helper()
	if err := f.data.WithTenant(context.Background(), tenantID, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, sql, args...)
		return err
	}); err != nil {
		t.Fatalf("fixture: %v", err)
	}
}

func (f *dayDBFixture) browser(t *testing.T) *browser {
	b := newBrowser(t, f.router)
	b.cookies[adminauth.CookieName] = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	return b
}

// venueCutoff and trailRows read back IN THE TENANT'S OWN CONTEXT.
func (f *dayDBFixture) venueCutoff(t *testing.T, tenantID, venue uuid.UUID) string {
	t.Helper()
	var v *string
	if err := f.data.WithTenant(context.Background(), tenantID, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT to_char(day_cutoff, 'HH24:MI') FROM locations WHERE tenant_id = $1 AND id = $2`, tenantID, venue).Scan(&v)
	}); err != nil {
		t.Fatal(err)
	}
	if v == nil {
		return ""
	}
	return *v
}

func (f *dayDBFixture) trailRows(t *testing.T, tenantID uuid.UUID, action string) int {
	t.Helper()
	var n int
	if err := f.data.WithTenant(context.Background(), tenantID, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND action = $2`, tenantID, action).Scan(&n)
	}); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestBusinessDayDB_TheReviewWritesNothingAndTheConfirmedPressWritesOneRow: against the real
// service, the review leaves the venue's cutoff NULL and the trail empty; the confirmed press
// stores 06:00 with exactly one location.day_cutoff_updated row; replaying the same form with
// the cookie re-printed meets "already on file" and adds no row; and the venue's card then
// shows the stored value.
func TestBusinessDayDB_TheReviewWritesNothingAndTheConfirmedPressWritesOneRow(t *testing.T) {
	f := newDayDBFixture(t, "manager")
	venue := uuid.New()
	f.exec(t, f.tenant, `INSERT INTO locations (id, tenant_id, name, shift_start, shift_end) VALUES ($1, $2, 'Sliema', '10:00', '22:00')`, venue, f.tenant)
	b := f.browser(t)
	rec := b.do(http.MethodPost, businessDayHref, url.Values{"level": {"branch"}, "id": {venue.String()}, "cutoff": {"06:00"}})
	if rec.Code != http.StatusOK {
		t.Fatalf("the review answered %d", rec.Code)
	}
	if got := f.venueCutoff(t, f.tenant, venue); got != "" || f.trailRows(t, f.tenant, tenant.ActionLocationDayCutoffUpdated) != 0 {
		t.Fatalf("the review wrote: cutoff %q", got)
	}
	form := formOf(t, htmlOf(t, rec), businessDayApplyHref)
	cookie := b.cookies[adminConfirmCookieName]
	if rec := b.do(http.MethodPost, businessDayApplyHref, form); rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "day=saved") {
		t.Fatalf("the confirmed press answered %d -> %q", rec.Code, rec.Header().Get("Location"))
	}
	if got := f.venueCutoff(t, f.tenant, venue); got != "06:00" {
		t.Fatalf("stored %q, want 06:00", got)
	}
	if n := f.trailRows(t, f.tenant, tenant.ActionLocationDayCutoffUpdated); n != 1 {
		t.Fatalf("%d trail row(s), want 1", n)
	}
	// The confirmation was bound to the version it was served against; the write moved it.
	b.cookies[adminConfirmCookieName] = cookie
	if rec := b.do(http.MethodPost, businessDayApplyHref, form); !strings.Contains(rec.Header().Get("Location"), "day=confirm-stale") {
		t.Fatalf("a replay answered %q", rec.Header().Get("Location"))
	}
	if n := f.trailRows(t, f.tenant, tenant.ActionLocationDayCutoffUpdated); n != 1 {
		t.Fatalf("a replay added a trail row (%d)", n)
	}
	f.venues.beyondVenues = map[uuid.UUID]tenant.Venue{venue: {ID: venue, Name: "Sliema"}}
	page := htmlOf(t, b.do(http.MethodGet, locationsHref+"?venue="+venue.String(), nil))
	if !strings.Contains(page, "06:00 — set for this venue") {
		t.Fatalf("the venue's card does not show the stored value")
	}
}

// TestBusinessDayDB_AnotherBusinesssVenueIsRefusedAndUntouched: a venue id of another tenant
// is the locations section's "unknown venue" at the review AND at the apply, and that venue's
// cutoff and trail stay as they were.
func TestBusinessDayDB_AnotherBusinesssVenueIsRefusedAndUntouched(t *testing.T) {
	f := newDayDBFixture(t, adminRoleOwner)
	other := newDayDBFixture(t, adminRoleOwner)
	venue := uuid.New()
	other.exec(t, other.tenant, `INSERT INTO locations (id, tenant_id, name) VALUES ($1, $2, 'Elsewhere')`, venue, other.tenant)
	b := f.browser(t)
	form := url.Values{"level": {"branch"}, "id": {venue.String()}, "cutoff": {"06:00"}}
	if rec := b.do(http.MethodPost, businessDayHref, form); rec.Header().Get("Location") != venueReturn("", "unknown-venue") {
		t.Fatalf("the review answered %d -> %q", rec.Code, rec.Header().Get("Location"))
	}
	if got := f.venueCutoff(t, other.tenant, venue); got != "" || f.trailRows(t, other.tenant, tenant.ActionLocationDayCutoffUpdated) != 0 {
		t.Fatalf("another business's venue was written: %q", got)
	}
}

// TestBusinessDayDB_TheOwnersBusinessLevelIsOneRowAndAManagersIsARefusal: the business level
// through both presses writes tenants.day_cutoff and one tenant.day_cutoff_updated row; a
// manager's attempt writes nothing but one refusal row.
func TestBusinessDayDB_TheOwnersBusinessLevelIsOneRowAndAManagersIsARefusal(t *testing.T) {
	f := newDayDBFixture(t, adminRoleOwner)
	b := f.browser(t)
	rec := b.do(http.MethodPost, businessDayHref, url.Values{"level": {"business"}, "cutoff": {"23:00"}})
	if rec.Code != http.StatusOK {
		t.Fatalf("the owner's review answered %d", rec.Code)
	}
	if rec := b.do(http.MethodPost, businessDayApplyHref, formOf(t, htmlOf(t, rec), businessDayApplyHref)); !strings.Contains(rec.Header().Get("Location"), "day=saved") {
		t.Fatalf("the owner's apply answered %q", rec.Header().Get("Location"))
	}
	var got string
	if err := f.data.WithTenant(context.Background(), f.tenant, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT to_char(day_cutoff, 'HH24:MI') FROM tenants WHERE id = $1`, f.tenant).Scan(&got)
	}); err != nil || got != "23:00" {
		t.Fatalf("tenants.day_cutoff is %q (%v)", got, err)
	}
	if n := f.trailRows(t, f.tenant, tenant.ActionTenantDayCutoffUpdated); n != 1 {
		t.Fatalf("%d trail row(s), want 1", n)
	}

	m := newDayDBFixture(t, "manager")
	mb := m.browser(t)
	mb.do(http.MethodPost, businessDayHref, url.Values{"level": {"business"}, "cutoff": {"01:00"}})
	if m.trailRows(t, m.tenant, tenant.ActionTenantDayCutoffUpdated) != 0 || m.trailRows(t, m.tenant, ActionBusinessDayRefused) != 1 {
		t.Fatalf("a manager's attempt: %d update row(s), %d refusal row(s)",
			m.trailRows(t, m.tenant, tenant.ActionTenantDayCutoffUpdated), m.trailRows(t, m.tenant, ActionBusinessDayRefused))
	}

}

// TestBusinessDayDB_AShiftTheBusinessDayCutsIsWarnedOnItsForm: saving a department whose new
// shift (04:00-12:00) the business's 05:00 cuts lands on that department's form, and the form's
// business day block says what is cut and suggests a time outside the band -- the card's
// "first shift entered" warning. A shift it does not cut (09:00-17:00) lands where a save
// always did.
func TestBusinessDayDB_AShiftTheBusinessDayCutsIsWarnedOnItsForm(t *testing.T) {
	f := newDayDBFixture(t, "manager")
	venue, dept := uuid.New(), uuid.New()
	f.exec(t, f.tenant, `INSERT INTO locations (id, tenant_id, name) VALUES ($1, $2, 'Plant')`, venue, f.tenant)
	f.exec(t, f.tenant, `INSERT INTO departments (id, tenant_id, location_id, name, shift_start, shift_end)
	                     VALUES ($1, $2, $3, 'Pastry & Bakery', '04:00', '12:00')`, dept, f.tenant, venue)
	b := f.browser(t)
	rec := b.do(http.MethodPost, departmentSaveHref, url.Values{"id": {dept.String()}, "name": {"Pastry & Bakery"},
		"shift_start": {"04:00"}, "shift_end": {"12:00"}})
	want := "/admin/locations?day=cuts&department=" + dept.String() + "&done=department-saved#business-day"
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != want {
		t.Fatalf("the save answered %d -> %q, want %q", rec.Code, rec.Header().Get("Location"), want)
	}
	f.venues.beyondDepts = map[uuid.UUID]tenant.Department{dept: {ID: dept, LocationID: venue, LocationName: "Plant", Name: "Pastry & Bakery",
		Shift: &tenant.Shift{Start: 4 * time.Hour, End: 12 * time.Hour}}}
	// A browser never sends the fragment.
	page := htmlOf(t, b.do(http.MethodGet, strings.Split(want, "#")[0], nil))
	for _, s := range []string{
		"Department as it now stands",
		"Saved — but the business day cuts this shift",
		"05:00 falls inside Pastry &amp; Bakery&#39;s shift (04:00–12:00)",
		"Suggested: 20:30 — outside every shift.",
		"Not set — each person uses their branch&#39;s or the business&#39;s setting",
	} {
		if !strings.Contains(page, s) {
			t.Errorf("the department's form does not say %q", s)
		}
	}
	f.exec(t, f.tenant, `UPDATE departments SET shift_start = '09:00', shift_end = '17:00' WHERE tenant_id = $1 AND id = $2`, f.tenant, dept)
	rec = b.do(http.MethodPost, departmentSaveHref, url.Values{"id": {dept.String()}, "name": {"Pastry & Bakery"},
		"shift_start": {"09:00"}, "shift_end": {"17:00"}})
	if loc := rec.Header().Get("Location"); strings.Contains(loc, "day=cuts") || !strings.Contains(loc, "done=department-saved") {
		t.Fatalf("a shift the business day does not cut answered %q", loc)
	}
}

// TestBusinessDayDB_AConfirmationIsSpentByTheWriteAndStaleAfterAnyChange is review DÜŞÜK-1:
// a confirmation is bound to the value on file AND its change count, so (1) a confirmation
// for inherit -> 06:00, replayed after 06:00 -> inherit put the old value back (A -> B -> A),
// writes nothing, and (2) a confirmation served before somebody else changed the value is
// "confirm-stale" and leaves their value in place. Each refusal adds no trail row.
func TestBusinessDayDB_AConfirmationIsSpentByTheWriteAndStaleAfterAnyChange(t *testing.T) {
	f := newDayDBFixture(t, adminRoleOwner)
	venue := uuid.New()
	f.exec(t, f.tenant, `INSERT INTO locations (id, tenant_id, name) VALUES ($1, $2, 'Sliema')`, venue, f.tenant)
	b := f.browser(t)
	review := func(cutoff string) (url.Values, string) {
		rec := b.do(http.MethodPost, businessDayHref, url.Values{"level": {"branch"}, "id": {venue.String()}, "cutoff": {cutoff}})
		if rec.Code != http.StatusOK {
			t.Fatalf("review %q answered %d", cutoff, rec.Code)
		}
		return formOf(t, htmlOf(t, rec), businessDayApplyHref), b.cookies[adminConfirmCookieName]
	}
	apply := func(form url.Values, cookie string) string {
		b.cookies[adminConfirmCookieName] = cookie
		return b.do(http.MethodPost, businessDayApplyHref, form).Header().Get("Location")
	}
	toSix, toSixCookie := review("06:00")
	if loc := apply(toSix, toSixCookie); !strings.Contains(loc, "day=saved") {
		t.Fatalf("A -> B answered %q", loc)
	}
	back, backCookie := review("")
	if loc := apply(back, backCookie); !strings.Contains(loc, "day=saved") {
		t.Fatalf("B -> A answered %q", loc)
	}
	if loc := apply(toSix, toSixCookie); !strings.Contains(loc, "day=confirm-stale") {
		t.Fatalf("the A -> B confirmation replayed after B -> A answered %q", loc)
	}
	if got := f.venueCutoff(t, f.tenant, venue); got != "" || f.trailRows(t, f.tenant, tenant.ActionLocationDayCutoffUpdated) != 2 {
		t.Fatalf("the replay wrote: cutoff %q", got)
	}

	// (2) somebody else changes the value between this review and its press.
	pending, pendingCookie := review("07:00")
	other := f.browser(t)
	rec := other.do(http.MethodPost, businessDayHref, url.Values{"level": {"branch"}, "id": {venue.String()}, "cutoff": {"08:00"}})
	if loc := other.do(http.MethodPost, businessDayApplyHref, formOf(t, htmlOf(t, rec), businessDayApplyHref)).Header().Get("Location"); !strings.Contains(loc, "day=saved") {
		t.Fatalf("the other change answered %q", loc)
	}
	if loc := apply(pending, pendingCookie); !strings.Contains(loc, "day=confirm-stale") {
		t.Fatalf("a confirmation served before another change answered %q", loc)
	}
	if got := f.venueCutoff(t, f.tenant, venue); got != "08:00" || f.trailRows(t, f.tenant, tenant.ActionLocationDayCutoffUpdated) != 3 {
		t.Fatalf("the stale confirmation wrote over the other change: cutoff %q", got)
	}
}

// TestBusinessDayDB_TheOwnersCheckAndItsNoticeFollowTheConflict is M15-08 steps 3 and 3a over
// HTTP against the real service: a business whose 05:00 cuts a department's 04:00-12:00 shows
// the owner the "Business day check" card naming the cut and the notice on every section; the
// owner then moves the business to the suggestion through the ordinary two presses, and both
// are gone. A manager of a business with the same cut sees neither.
func TestBusinessDayDB_TheOwnersCheckAndItsNoticeFollowTheConflict(t *testing.T) {
	setUp := func(f *dayDBFixture) {
		venue := uuid.New()
		f.exec(t, f.tenant, `INSERT INTO locations (id, tenant_id, name) VALUES ($1, $2, 'Plant')`, venue, f.tenant)
		f.exec(t, f.tenant, `INSERT INTO departments (id, tenant_id, location_id, name, shift_start, shift_end)
		                     VALUES ($1, $2, $3, 'Pastry & Bakery', '04:00', '12:00')`, uuid.New(), f.tenant, venue)
	}
	notice := "Your business day setting cuts 1 shift — review it"
	f := newDayDBFixture(t, adminRoleOwner)
	setUp(f)
	b := f.browser(t)
	account := htmlOf(t, b.do(http.MethodGet, accountHref, nil))
	for _, want := range []string{">Business day check<", "The settings on file cut 1 shift.", "The business — 05:00",
		"05:00 falls inside Pastry &amp; Bakery&#39;s shift (04:00–12:00)", notice} {
		if !strings.Contains(account, want) {
			t.Errorf("the owner's Account does not carry %q", want)
		}
	}
	if page := htmlOf(t, b.do(http.MethodGet, anomaliesHref, nil)); !strings.Contains(page, notice) {
		t.Errorf("the owner's anomaly section does not carry the notice")
	}
	rec := b.do(http.MethodPost, businessDayHref, url.Values{"level": {"business"}, "cutoff": {"23:00"}})
	if rec := b.do(http.MethodPost, businessDayApplyHref, formOf(t, htmlOf(t, rec), businessDayApplyHref)); !strings.Contains(rec.Header().Get("Location"), "day=saved") {
		t.Fatalf("the owner's apply answered %q", rec.Header().Get("Location"))
	}
	account = htmlOf(t, b.do(http.MethodGet, accountHref, nil))
	if strings.Contains(account, "Your business day setting cuts") || !strings.Contains(account, "The settings on file cut no shift.") {
		t.Errorf("after 23:00 the owner's Account still carries the notice, or the card does not say nothing is cut")
	}
	if page := htmlOf(t, b.do(http.MethodGet, anomaliesHref, nil)); strings.Contains(page, "Your business day setting cuts") {
		t.Errorf("after 23:00 the anomaly section still carries the notice")
	}

	m := newDayDBFixture(t, "manager")
	setUp(m)
	mb := m.browser(t)
	for _, href := range []string{accountHref, anomaliesHref} {
		if page := htmlOf(t, mb.do(http.MethodGet, href, nil)); strings.Contains(page, "Business day check") || strings.Contains(page, "Your business day setting cuts") {
			t.Errorf("a manager's %s carries the owner's check or its notice", href)
		}
	}
}

// TestBusinessDayDB_APersonsCutoffIsWrittenWithTheSessionsActor (M17-49): a person's business day is a
// protected card field (00132's belt), so the write must carry the VERIFIED session's actor -- the
// handler's `Actor: id.Admin.Actor()`, which only a real sign-in makes (adminauth.Verify), so this runs
// on the panel harness rather than on dayDBFixture's double of the session. The person is the signed-in
// owner's own LINKED employee row: the belt runs on it and reads the transaction's actor. The review
// writes nothing; the confirmed press lands on day=saved; the row holds 06:00 and the one trail row names
// the session's admin. Without the handler's actor the domain refuses before its transaction
// (ErrNoCardActor) and the press is the 500 problem page, nothing written.
func TestBusinessDayDB_APersonsCutoffIsWrittenWithTheSessionsActor(t *testing.T) {
	p := newPanelHarnessWith(t, panelHarnessOptions{businessDays: true})
	p.signIn(t)
	venue, person := uuid.New(), uuid.New()
	if err := p.data.WithTenant(context.Background(), p.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		if _, e := tx.Exec(ctx, `INSERT INTO locations (id, tenant_id, name) VALUES ($1, $2, 'Day Bar')`, venue, p.tenantID); e != nil {
			return e
		}
		// 00135's born arm (M17-51): a row born linked is an owner's act -- the owner marks the transaction.
		if _, e := tx.Exec(ctx, `SELECT set_config('tappa.admin_actor', $1, true)`, p.adminID.String()); e != nil {
			return e
		}
		_, e := tx.Exec(ctx, `INSERT INTO employees (id, tenant_id, location_id, full_name, status, invited_at, admin_user_id)
		                      VALUES ($1, $2, $3, 'Day Person', 'active', now(), $4)`, person, p.tenantID, venue, p.adminID)
		return e
	}); err != nil {
		t.Fatalf("the owner's linked employee row: %v", err)
	}
	read := func() (cutoff string, rows int, actor *uuid.UUID) {
		t.Helper()
		err := p.data.WithTenant(context.Background(), p.tenantID, func(ctx context.Context, tx pgx.Tx) error {
			if e := tx.QueryRow(ctx, `SELECT coalesce(to_char(day_cutoff, 'HH24:MI'), '') FROM employees WHERE tenant_id = $1 AND id = $2`,
				p.tenantID, person).Scan(&cutoff); e != nil {
				return e
			}
			return tx.QueryRow(ctx, `SELECT count(*), max(actor_id::text)::uuid FROM audit_log WHERE tenant_id = $1 AND action = $2 AND target = $3`,
				p.tenantID, tenant.ActionEmployeeDayCutoffUpdated, person.String()).Scan(&rows, &actor)
		})
		if err != nil {
			t.Fatalf("read the person's cutoff and trail: %v", err)
		}
		return cutoff, rows, actor
	}
	res, body := p.post(t, businessDayHref, url.Values{"level": {"person"}, "id": {person.String()}, "cutoff": {"06:00"}})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("the person-level review answered %d", res.StatusCode)
	}
	if cutoff, rows, _ := read(); cutoff != "" || rows != 0 {
		t.Fatalf("the review wrote: cutoff %q, %d trail row(s)", cutoff, rows)
	}
	res, _ = p.post(t, businessDayApplyHref, formOf(t, body, businessDayApplyHref))
	if res.StatusCode != http.StatusSeeOther || !strings.Contains(res.Header.Get("Location"), "day=saved") {
		t.Fatalf("the confirmed person-level press answered %d -> %q", res.StatusCode, res.Header.Get("Location"))
	}
	cutoff, rows, actor := read()
	if cutoff != "06:00" || rows != 1 || actor == nil || *actor != p.adminID {
		t.Fatalf("stored %q with %d trail row(s) naming %v, want 06:00, one row, the session's admin %s", cutoff, rows, actor, p.adminID)
	}
}
