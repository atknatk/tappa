package handler

// apikeys_db_test.go -- the API keys section (M11 API-3) driven over HTTP against REAL Postgres,
// with the real internal/apikey service and the real trail behind it. The admin is a real
// admin_users row (the domain re-reads the role), the session is a fake resolution of it.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/apikey"
	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/store"
	"github.com/atknatk/tappa/test/dbenv"
	"github.com/atknatk/tappa/test/fixtures"
)

// liveKeyRE finds anything of a live key's shape in a response or a log.
var liveKeyRE = regexp.MustCompile(`tt_(live|test)_[A-Za-z0-9_-]{43}`)

type apiKeysDBFixture struct {
	data           *db.DB
	keys           *apikey.Keys
	auth           *apikey.Authenticator
	tenantID       uuid.UUID
	owner, manager uuid.UUID
	logs           *bytes.Buffer
	macKey         []byte
}

func newAPIKeysDBFixture(t *testing.T) *apiKeysDBFixture {
	t.Helper()
	dsn, owner := os.Getenv("DATABASE_URL"), os.Getenv("DATABASE_MIGRATE_URL")
	if dsn == "" || owner == "" {
		dbenv.Skip(t, "DATABASE_URL / DATABASE_MIGRATE_URL not set; skipping the API keys section's end-to-end tests")
	}
	data, err := db.New(context.Background(), &config.Config{DatabaseURL: config.NewDSN(dsn)})
	if err != nil {
		t.Fatalf("db.New: %v", err)
	}
	t.Cleanup(data.Close)
	f := &apiKeysDBFixture{data: data, tenantID: uuid.New(), owner: uuid.New(), manager: uuid.New(), logs: &bytes.Buffer{}}
	// The two admins are COMMITTED: written under the operator-tables lock, held shared around this
	// transaction (holdPanelTablesLock; cmd/opadmin's TestTablesLock_AdminRowsAreWrittenUnderTheHolder).
	release := holdPanelTablesLock(t)
	err = data.WithTenant(context.Background(), f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		if _, e := tx.Exec(ctx, `INSERT INTO tenants (id, name, vat_number, business_type, structure, timezone)
		                          VALUES ($1, 'API Keys Fixture Ltd', $2, 'restaurant', 'multi', 'Europe/Malta')`,
			f.tenantID, "VAT-"+f.tenantID.String()); e != nil {
			return e
		}
		for _, a := range []struct {
			id   uuid.UUID
			role string
		}{{f.owner, "owner"}, {f.manager, "manager"}} {
			if _, e := tx.Exec(ctx, `INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role, status)
			                          VALUES ($1, $2, 'Keys Admin', $3, $4, $5, 'active')`,
				a.id, f.tenantID, "keys-"+a.id.String()+"@m11.example", fixtures.UnusablePasswordHash, a.role); e != nil {
				return e
			}
		}
		return nil
	})
	release()
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	f.setAPI(t, true)
	trail, err := audit.New(data)
	if err != nil {
		t.Fatal(err)
	}
	f.macKey = []byte(strings.Repeat("k", 32))
	if f.keys, err = apikey.NewKeys(apikey.LivePrefix, f.macKey, data, trail); err != nil {
		t.Fatal(err)
	}
	if f.auth, err = apikey.NewAuthenticator(apikey.LivePrefix, f.macKey, data, data); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *apiKeysDBFixture) setAPI(t *testing.T, open bool) {
	t.Helper()
	c, err := pgx.Connect(context.Background(), os.Getenv("DATABASE_MIGRATE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close(context.Background()) }()
	sql := `UPDATE tenants SET api_code = 'KEYS', api_enabled_at = now() WHERE id = $1`
	if !open {
		sql = `UPDATE tenants SET api_enabled_at = NULL WHERE id = $1`
	}
	if _, err := c.Exec(context.Background(), sql, f.tenantID); err != nil {
		t.Fatal(err)
	}
}

// browserAs is a signed-in panel browser for one of the two admins.
func (f *apiKeysDBFixture) browserAs(t *testing.T, adminID uuid.UUID, role string) *browser {
	t.Helper()
	trail, err := audit.New(f.data)
	if err != nil {
		t.Fatal(err)
	}
	accounts, err := tenant.NewAccounts(f.data, trail, discardLogger())
	if err != nil {
		t.Fatal(err)
	}
	admins := &fakeAdmins{verify: func() (adminauth.Resolved, error) {
		return adminauth.Resolved{SessionID: uuid.New(), TenantID: f.tenantID, AdminUserID: adminID, Role: role, FullName: "Keys Admin"}, nil
	}}
	records := newFakeLedger()
	log := slog.New(slog.NewTextHandler(f.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	h, err := NewAdminAuth(admins, trail, records, records, &fakeReviewer{}, &fakeStaff{}, &fakeInviter{}, &fakeVenues{},
		&fakePlaques{}, &fakeRecorder{}, newFakeRules(), newFakeScribe(), newFakeBooks(), accounts, newFakeBrands(),
		newFakeBrandWriter(), nil, &fakeNotices{}, adminTestConfig(), log, IntegrationKeys(f.keys))
	if err != nil {
		t.Fatal(err)
	}
	r := chi.NewRouter()
	h.Mount(r)
	registerPanel(r, h)
	b := newBrowser(t, r)
	b.cookies[adminauth.CookieName] = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	return b
}

func (f *apiKeysDBFixture) keysOnFile(t *testing.T) []apikey.Key {
	t.Helper()
	l, err := f.keys.List(context.Background(), f.tenantID, f.owner)
	if err != nil {
		t.Fatal(err)
	}
	return l.Keys
}

func (f *apiKeysDBFixture) trail(t *testing.T, action string) []string {
	t.Helper()
	var out []string
	if err := f.data.WithTenant(context.Background(), f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT detail::text FROM audit_log WHERE tenant_id = $1 AND action = $2`, f.tenantID, action)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var d string
			if err := rows.Scan(&d); err != nil {
				return err
			}
			out = append(out, d)
		}
		return rows.Err()
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

// TestApiKeyPanel_ManagerIs403EverywhereAndLeavesATrail: a manager of the business gets 403 at the
// section and at its three writes; each refused WRITE leaves one api_key.refused row naming the act
// and the role (nothing posted); nothing is created or revoked. The owner's own key survives the
// manager's revoke and revoke-all. The tab is not drawn for the manager.
func TestApiKeyPanel_ManagerIs403EverywhereAndLeavesATrail(t *testing.T) {
	f := newAPIKeysDBFixture(t)
	owner := f.browserAs(t, f.owner, "owner")
	rec := owner.do(http.MethodPost, apiKeysHref, url.Values{"name": {"Owner's"}})
	if rec.Code != http.StatusOK {
		t.Fatalf("the owner's create: %d", rec.Code)
	}
	ownerKey := f.keysOnFile(t)[0]

	m := f.browserAs(t, f.manager, "manager")
	if rec := m.do(http.MethodGet, apiKeysHref, nil); rec.Code != http.StatusForbidden || strings.Contains(rec.Body.String(), "Owner&#39;s") {
		t.Fatalf("GET as a manager: %d", rec.Code)
	}
	if rec := m.do(http.MethodGet, "/admin", nil); strings.Contains(rec.Body.String(), `href="`+apiKeysHref+`"`) {
		t.Fatal("the API keys tab is drawn for a manager")
	}
	for _, c := range []struct {
		path string
		form url.Values
	}{
		{apiKeysHref, url.Values{"name": {"Manager's"}}},
		{apiKeyRevokeHref, url.Values{"key_id": {ownerKey.ID.String()}}},
		{apiKeyRevokeAllHref, url.Values{"confirm": {"yes"}}},
	} {
		if rec := m.do(http.MethodPost, c.path, c.form); rec.Code != http.StatusForbidden {
			t.Errorf("POST %s as a manager: %d, want 403", c.path, rec.Code)
		}
	}
	keys := f.keysOnFile(t)
	if len(keys) != 1 || keys[0].RevokedAt != nil {
		t.Fatalf("after the manager's attempts: %d keys, the owner's revoked %v", len(keys), keys[0].RevokedAt)
	}
	refused := f.trail(t, ActionAPIKeyRefused)
	if len(refused) != 3 {
		t.Fatalf("%d api_key.refused rows, want 3", len(refused))
	}
	for _, d := range refused {
		if !strings.Contains(d, `"role": "manager"`) || strings.Contains(d, "Manager's") {
			t.Errorf("a refusal row %s: want the role and nothing posted", d)
		}
	}
}

// TestApiKeyPanel_TheKeyIsShownOnceAndNeverAgain is K-10's "ham anahtar yalnız oluşturma yanıtında,
// bir kez": the create answer is 200, no-store, and carries exactly one value of the key's shape --
// a real key, which the chain resolves to this business; the section read afterwards carries none
// (the hint, not the key); re-posting the same form (a reload, the back button) is refused with 422
// by the live-name rule and issues no second key and shows no key; the trail has one created row
// whose detail holds the name and the hint, never the key.
func TestApiKeyPanel_TheKeyIsShownOnceAndNeverAgain(t *testing.T) {
	f := newAPIKeysDBFixture(t)
	b := f.browserAs(t, f.owner, "owner")
	form := url.Values{"name": {"Payroll"}}
	rec := b.do(http.MethodPost, apiKeysHref, form)
	if rec.Code != http.StatusOK {
		t.Fatalf("create: %d", rec.Code)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("the response carrying the key is Cache-Control %q, want no-store", cc)
	}
	found := liveKeyRE.FindAllString(rec.Body.String(), -1)
	if len(found) != 1 {
		t.Fatalf("the create answer carries %d values of the key's shape, want 1", len(found))
	}
	raw := found[0]
	tok, err := apikey.ParseBearer("Bearer " + raw)
	if err != nil {
		t.Fatal(err)
	}
	checked, err := f.auth.Check(tok)
	if err != nil {
		t.Fatal(err)
	}
	p, err := f.auth.Resolve(context.Background(), checked)
	if err != nil || p.TenantID != f.tenantID {
		t.Fatalf("the shown key does not resolve to this business: %v %v", p.TenantID, err)
	}

	page := b.do(http.MethodGet, apiKeysHref, nil)
	if page.Code != http.StatusOK || liveKeyRE.MatchString(page.Body.String()) || strings.Contains(page.Body.String(), raw[len(apikey.LivePrefix):]) {
		t.Fatalf("the section read afterwards: %d, carries the key", page.Code)
	}
	if !strings.Contains(page.Body.String(), raw[:len(apikey.LivePrefix)+4]) {
		t.Fatal("CONTROL: the section does not show the key's hint")
	}

	again := b.do(http.MethodPost, apiKeysHref, form)
	if again.Code != http.StatusUnprocessableEntity || liveKeyRE.MatchString(again.Body.String()) {
		t.Fatalf("the re-posted form: %d (a key in the answer: %v), want 422 and none", again.Code, liveKeyRE.MatchString(again.Body.String()))
	}
	if n := len(f.keysOnFile(t)); n != 1 {
		t.Fatalf("%d keys after the re-post, want 1", n)
	}
	created := f.trail(t, apikey.ActionCreated)
	if len(created) != 1 || !strings.Contains(created[0], "Payroll") || strings.Contains(created[0], raw[len(apikey.LivePrefix):]) {
		t.Fatalf("created rows %v: want one, with the name and without the key", created)
	}
	if strings.Contains(f.logs.String(), raw[len(apikey.LivePrefix):]) || liveKeyRE.MatchString(f.logs.String()) {
		t.Fatal("the process log carries the key")
	}
	if !strings.Contains(f.logs.String(), "panel api key created") {
		t.Fatal("CONTROL: the creation was not logged at all")
	}
}

// TestApiKeyPanel_AnotherBusinessCannotRevokeByGuessingTheID: the owner of A posts a revocation
// naming B's key id -> 303 "unknown-key", B's key still resolves, no revoked row anywhere.
func TestApiKeyPanel_AnotherBusinessCannotRevokeByGuessingTheID(t *testing.T) {
	a, bb := newAPIKeysDBFixture(t), newAPIKeysDBFixture(t)
	if rec := bb.browserAs(t, bb.owner, "owner").do(http.MethodPost, apiKeysHref, url.Values{"name": {"B's ERP"}}); rec.Code != http.StatusOK {
		t.Fatalf("B's create: %d", rec.Code)
	}
	bKey := bb.keysOnFile(t)[0]
	rec := a.browserAs(t, a.owner, "owner").do(http.MethodPost, apiKeyRevokeHref, url.Values{"key_id": {bKey.ID.String()}})
	if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "problem=unknown-key") {
		t.Fatalf("A revoking B's key: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	if k := bb.keysOnFile(t)[0]; k.RevokedAt != nil {
		t.Fatal("B's key was revoked by A's owner")
	}
	if len(a.trail(t, apikey.ActionRevoked)) != 0 || len(bb.trail(t, apikey.ActionRevoked)) != 0 {
		t.Fatal("a revoked row was written")
	}
}

// TestApiKeyPanel_CrossSiteWritesAreRefusedBeforeTheResolver is GATE-1's chain on the three new
// writes: a POST whose Origin is another site creates and revokes nothing, and is answered before
// the role gate (no refusal row either); the same POSTs from the panel's own origin land.
func TestApiKeyPanel_CrossSiteWritesAreRefusedBeforeTheResolver(t *testing.T) {
	f := newAPIKeysDBFixture(t)
	owner := f.browserAs(t, f.owner, "owner")
	if rec := owner.do(http.MethodPost, apiKeysHref, url.Values{"name": {"Kept"}}); rec.Code != http.StatusOK {
		t.Fatalf("CONTROL create: %d", rec.Code)
	}
	kept := f.keysOnFile(t)[0]
	evil := f.browserAs(t, f.owner, "owner")
	evil.origin = "https://evil.example"
	for _, c := range []struct {
		path string
		form url.Values
	}{
		{apiKeysHref, url.Values{"name": {"Evil"}}},
		{apiKeyRevokeHref, url.Values{"key_id": {kept.ID.String()}}},
		{apiKeyRevokeAllHref, url.Values{"confirm": {"yes"}}},
	} {
		rec := evil.do(http.MethodPost, c.path, c.form)
		if rec.Code == http.StatusOK || liveKeyRE.MatchString(rec.Body.String()) {
			t.Errorf("cross-site POST %s: %d", c.path, rec.Code)
		}
	}
	keys := f.keysOnFile(t)
	if len(keys) != 1 || keys[0].RevokedAt != nil {
		t.Fatalf("after cross-site POSTs: %d keys, revoked %v", len(keys), keys[0].RevokedAt)
	}
	if n := len(f.trail(t, ActionAPIKeyRefused)); n != 0 {
		t.Fatalf("%d refusal rows: the cross-site POST reached the role gate", n)
	}
	if rec := owner.do(http.MethodPost, apiKeyRevokeAllHref, url.Values{"confirm": {"yes"}}); rec.Code != http.StatusSeeOther ||
		!strings.Contains(rec.Header().Get("Location"), "done=revoked-all") {
		t.Fatalf("CONTROL revoke-all from the panel's origin: %d %s", rec.Code, rec.Header().Get("Location"))
	}
}

// TestApiKeyPanel_AClosedAPIOffersNoCreateAndStillRevokes: with the operator's gate closed the
// section says so, draws no create form, refuses a posted create (303 api-closed, no key), and
// still revokes an existing key (K-26).
func TestApiKeyPanel_AClosedAPIOffersNoCreateAndStillRevokes(t *testing.T) {
	f := newAPIKeysDBFixture(t)
	b := f.browserAs(t, f.owner, "owner")
	if rec := b.do(http.MethodPost, apiKeysHref, url.Values{"name": {"Before"}}); rec.Code != http.StatusOK {
		t.Fatalf("create: %d", rec.Code)
	}
	f.setAPI(t, false)
	page := b.do(http.MethodGet, apiKeysHref, nil).Body.String()
	if !strings.Contains(page, "API access is off for this business") || strings.Contains(page, `name="name"`) {
		t.Fatal("a closed API: the note is missing or the create form is drawn")
	}
	rec := b.do(http.MethodPost, apiKeysHref, url.Values{"name": {"After"}})
	if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "problem=api-closed") {
		t.Fatalf("create on a closed API: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	key := f.keysOnFile(t)[0]
	if rec := b.do(http.MethodPost, apiKeyRevokeHref, url.Values{"key_id": {key.ID.String()}}); !strings.Contains(rec.Header().Get("Location"), "done=revoked") {
		t.Fatalf("revoke on a closed API: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	if keys := f.keysOnFile(t); len(keys) != 1 || keys[0].RevokedAt == nil {
		t.Fatal("the key was not revoked, or a second appeared")
	}
}

// TestApiKeyPanel_TheDeactivationBudgetAlertIsShownToTheOwner (M11 API-6; ADR 0028 §12, K-25: "owner'a
// panelde görünür uyarı"): a key that ran out of its deactivation budget -- the
// api.deactivation_budget_exceeded row internal/domain/tenant writes -- is named on the owner's API
// keys section with the time, in the business's zone; an alert older than a day is not; another
// business's alert never is; and without an alert the notice is absent (CONTROL).
func TestApiKeyPanel_TheDeactivationBudgetAlertIsShownToTheOwner(t *testing.T) {
	f := newAPIKeysDBFixture(t)
	other := newAPIKeysDBFixture(t)
	b := f.browserAs(t, f.owner, "owner")
	const heading = "A key reached its limit for deactivating employees"
	if page := b.do(http.MethodGet, apiKeysHref, nil); page.Code != 200 || strings.Contains(page.Body.String(), heading) {
		t.Fatalf("CONTROL: the section without an alert: %d, notice drawn %v", page.Code, strings.Contains(page.Body.String(), heading))
	}
	mk := func(fx *apiKeysDBFixture, name string) uuid.UUID {
		t.Helper()
		c, err := fx.keys.Create(context.Background(), apikey.CreateCommand{TenantID: fx.tenantID, ActorID: fx.owner, Name: name})
		if err != nil {
			t.Fatal(err)
		}
		return c.ID
	}
	recent, old, foreign := mk(f, "Payroll-recent"), mk(f, "Payroll-old"), mk(other, "Foreign-key")
	trail, err := audit.New(f.data)
	if err != nil {
		t.Fatal(err)
	}
	staff, err := tenant.NewStaff(f.data, trail, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if err := staff.RecordDeactivationBudgetExceeded(context.Background(), f.tenantID, recent, "api", "", 20); err != nil {
		t.Fatal(err)
	}
	if err := staff.RecordDeactivationBudgetExceeded(context.Background(), other.tenantID, foreign, "api", "", 20); err != nil {
		t.Fatal(err)
	}
	// `at` is the database's alone (00053); the owner dates the old alert.
	ownerConn, err := pgx.Connect(context.Background(), os.Getenv("DATABASE_MIGRATE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ownerConn.Close(context.Background()) }()
	if _, err := ownerConn.Exec(context.Background(), `INSERT INTO audit_log (tenant_id, actor_id, action, target, detail, at)
	                      VALUES ($1, $2, 'api.deactivation_budget_exceeded', $3, '{"via":"api","budget":20,"window_seconds":3600}', now() - interval '25 hours')`,
		f.tenantID, old, old.String()); err != nil {
		t.Fatal(err)
	}
	body := b.do(http.MethodGet, apiKeysHref, nil).Body.String()
	if !strings.Contains(body, heading) || !strings.Contains(body, "Payroll-recent") {
		t.Fatal("the owner's section does not name the key that reached its budget")
	}
	alert := body[strings.Index(body, heading):]
	alert = alert[:strings.Index(alert, "</ul>")]
	if strings.Contains(alert, "Payroll-old") || strings.Contains(alert, "Foreign-key") {
		t.Fatal("the alert names a key past the day's window or another business's key")
	}
}

// TestPanelHome_TheKeyBudgetBannerIsTheOwnersAlone (the user's decision, 2026-10-15; ADR 0028 §12): the
// panel's home (/admin) draws the owner a banner when an integration key reached its deactivation
// budget in the last day, linking to the API keys section; before the alert it draws none, and the
// page's bytes are the same as a render whose banner field is set but empty (the banner adds nothing
// when it is absent); a manager of the same business never sees it -- the handler asks for the
// owner alone and the domain refuses another role. The API keys section shows the budget each
// alert recorded (detail.budget), not a number written into the page.
//
// MUTANT (measured): the owner check removed from the handler -> the manager's home asks the domain,
// which refuses, so the banner stays absent; the domain's own owner check removed as well -> the
// manager sees it, red.
func TestPanelHome_TheKeyBudgetBannerIsTheOwnersAlone(t *testing.T) {
	f := newAPIKeysDBFixture(t)
	owner, manager := f.browserAs(t, f.owner, "owner"), f.browserAs(t, f.manager, "manager")
	const heading = "An integration key reached its limit for deactivating employees"
	home := func(b *browser) string {
		t.Helper()
		rec := b.do(http.MethodGet, "/admin", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("the home page: %d", rec.Code)
		}
		return rec.Body.String()
	}
	if strings.Contains(home(owner), heading) {
		t.Fatal("CONTROL: the banner is drawn with no alert")
	}
	c, err := f.keys.Create(context.Background(), apikey.CreateCommand{TenantID: f.tenantID, ActorID: f.owner, Name: "HR sync"})
	if err != nil {
		t.Fatal(err)
	}
	trail, err := audit.New(f.data)
	if err != nil {
		t.Fatal(err)
	}
	staff, err := tenant.NewStaff(f.data, trail, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if err := staff.RecordDeactivationBudgetExceeded(context.Background(), f.tenantID, c.ID, "api", "", 7); err != nil {
		t.Fatal(err)
	}
	body := home(owner)
	if !strings.Contains(body, heading) || !strings.Contains(body, `href="`+apiKeysHref+`"`) {
		t.Fatal("the owner's home does not draw the banner with its link to the API keys section")
	}
	if strings.Contains(home(manager), heading) {
		t.Fatal("a manager's home draws the owner's banner")
	}
	keysPage := owner.do(http.MethodGet, apiKeysHref, nil).Body.String()
	if !strings.Contains(keysPage, `<span class="font-mono">7</span> an hour`) || strings.Contains(keysPage, "at most 20") {
		t.Fatal("the API keys section does not show the budget the alert recorded")
	}
}

// TestApiKeyPanel_AMalformedBudgetIsReadAsNone (API-6 review D-4: a detail.budget that is not a whole
// number failed the whole read -- a 500 on the owner's section and no home banner): alert rows whose
// budget is text, a number written as a string ("20"), a fraction, negative or past nine digits (ten
// and eleven) are listed with no limit shown, the section answers 200 and names every key; a
// well-formed one shows its limit.
//
// MUTANTS (measured): the plain ::int cast back -> 500; the jsonb_typeof check removed -> "20" shows
// a limit; the digit bound widened to ten -> 1234567890 shows one. Each red.
func TestApiKeyPanel_AMalformedBudgetIsReadAsNone(t *testing.T) {
	f := newAPIKeysDBFixture(t)
	b := f.browserAs(t, f.owner, "owner")
	trail, err := audit.New(f.data)
	if err != nil {
		t.Fatal(err)
	}
	// The edges (API-6 review): a NUMBER in a string ("20") is not a number; ten digits is past the
	// nine the read allows (1234567890 still fits an int, so only the bound refuses it).
	for i, budget := range []any{"twenty", 2.5, -3, 12345678901, "20", 1234567890, 9} {
		c, err := f.keys.Create(context.Background(), apikey.CreateCommand{TenantID: f.tenantID, ActorID: f.owner, Name: fmt.Sprintf("odd-%d", i)})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := trail.Record(context.Background(), audit.Event{TenantID: f.tenantID, ActorID: &c.ID, Action: "api.deactivation_budget_exceeded",
			Target: c.ID.String(), Detail: map[string]any{"via": "api", "budget": budget, "window_seconds": 3600}}); err != nil {
			t.Fatal(err)
		}
	}
	rec := b.do(http.MethodGet, apiKeysHref, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("the section with malformed budgets: %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for i := range 7 {
		if !strings.Contains(body, fmt.Sprintf("odd-%d", i)) {
			t.Errorf("the alert of odd-%d is missing", i)
		}
	}
	if strings.Count(body, "</span> an hour") != 1 || !strings.Contains(body, `<span class="font-mono">9</span> an hour`) {
		t.Fatal("only the well-formed budget (9) may show a limit")
	}
	if home := b.do(http.MethodGet, "/admin", nil); home.Code != 200 || !strings.Contains(home.Body.String(), "reached its limit for deactivating employees") {
		t.Fatalf("the home page with malformed budgets: %d, want 200 with the banner", home.Code)
	}
}

// TestApiKeyPanel_ADisabledCreatorIsMarkedAndTheKeyKeepsWorking (T174; user decision 2026-11-01,
// ADR 0028's note of that day): the manager is made an owner, creates a key, and is disabled (the
// membership writes as the panel's path makes them -- f.setMembership). The key still authenticates; the owner's list names the creator
// and marks it "Creator disabled" on both renderings (the desk table and the list below it) with the
// sentence that says the key keeps working; the owner's own key carries no marker (CONTROL) and no
// creator's address is printed. The owner revokes it as before and it is refused from then on.
//
// MUTANTS (measured): the marker not drawn -> red; a "creator must be active" check in
// apikey.Authenticator.Resolve -> red; ListAPIKeys printing another admin's name -> red.
func TestApiKeyPanel_ADisabledCreatorIsMarkedAndTheKeyKeepsWorking(t *testing.T) {
	f := newAPIKeysDBFixture(t)
	ctx := context.Background()
	creator := f.manager
	// A name of its own: both fixture admins are "Keys Admin", which would let a list printing the
	// OTHER admin's name pass. Written under the operator-tables lock like the fixture's rows.
	release := holdPanelTablesLock(t)
	err := f.data.WithTenant(ctx, f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE admin_users SET full_name = 'Payroll Owner' WHERE tenant_id = $1 AND id = $2`, f.tenantID, creator)
		return err
	})
	release()
	if err != nil {
		t.Fatalf("name the creator: %v", err)
	}
	f.setMembership(t, creator, "role", "owner")
	theirs, err := f.keys.Create(ctx, apikey.CreateCommand{TenantID: f.tenantID, ActorID: creator, Name: "Payroll"})
	if err != nil {
		t.Fatalf("create by the second owner: %v", err)
	}
	if _, err := f.keys.Create(ctx, apikey.CreateCommand{TenantID: f.tenantID, ActorID: f.owner, Name: "ERP"}); err != nil {
		t.Fatalf("create by the owner: %v", err)
	}
	f.setMembership(t, creator, "status", "disabled")
	authenticate := func() error {
		tok, err := apikey.ParseBearer("Bearer " + theirs.Key.RevealToTheOwnerOnce())
		if err != nil {
			return err
		}
		c, err := f.auth.Check(tok)
		if err != nil {
			return err
		}
		_, err = f.auth.Resolve(ctx, c)
		return err
	}
	if err := authenticate(); err != nil {
		t.Fatalf("the key of a disabled creator: %v, want it to keep working (T174)", err)
	}

	b := f.browserAs(t, f.owner, "owner")
	page := b.do(http.MethodGet, apiKeysHref, nil).Body.String()
	if n := strings.Count(page, `<span class="mono-pill border-line">Creator disabled</span>`); n != 2 {
		t.Errorf("%d \"Creator disabled\" markers, want 2 (the disabled creator's one key, table and list)", n)
	}
	for line, want := range map[string]int{"by Payroll Owner": 2, "by Keys Admin": 2} {
		if n := strings.Count(page, line); n != want {
			t.Errorf("%q is drawn %d times, want %d (its one key, table and list)", line, n, want)
		}
	}
	// The marker sits beside the DISABLED creator's name -- counts alone hold when two rows swap
	// their creators' names.
	beside := func(name string) int {
		return len(regexp.MustCompile(`by `+name+`</span>\s*<span class="mono-pill border-line">Creator disabled</span>`).FindAllString(page, -1))
	}
	if n, m := beside("Payroll Owner"), beside("Keys Admin"); n != 2 || m != 0 {
		t.Errorf("the marker is beside the disabled creator's name %d times (want 2) and beside the active owner's %d times (want 0)", n, m)
	}
	if !strings.Contains(page, "it keeps working") {
		t.Error("the sentence that a disabled creator's key keeps working is missing")
	}
	if strings.Contains(page, "@m11.example") {
		t.Error("the page prints a creator's address")
	}

	if rec := b.do(http.MethodPost, apiKeyRevokeHref, url.Values{"key_id": {theirs.ID.String()}}); !strings.Contains(rec.Header().Get("Location"), "done=revoked") {
		t.Fatalf("the owner revokes the disabled creator's key: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	if err := authenticate(); !errors.Is(err, apikey.ErrRevoked) {
		t.Fatalf("after the revocation: %v, want ErrRevoked", err)
	}
	if page := b.do(http.MethodGet, apiKeysHref, nil).Body.String(); strings.Contains(page, "it keeps working") {
		t.Error("the sentence stays when no live key has a disabled creator")
	}
}

// addKeyCreator commits one more active owner row of this business, with a name of its own, the way
// the fixture commits its two admins.
func (f *apiKeysDBFixture) addKeyCreator(t *testing.T, name string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	release := holdPanelTablesLock(t)
	defer release()
	err := f.data.WithTenant(context.Background(), f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		_, e := tx.Exec(ctx, `INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role, status)
		                      VALUES ($1, $2, $3, $4, $5, 'owner', 'active')`,
			id, f.tenantID, name, "keys-"+id.String()+"@m11.example", fixtures.UnusablePasswordHash)
		return e
	})
	if err != nil {
		t.Fatalf("add a key creator: %v", err)
	}
	return id
}

// refuseMembership stamps what the person's "this is not me" leaves on the row (role and status
// untouched, unlinked_at set). Only the owner can write it: tappa_app has no privilege on the column.
func (f *apiKeysDBFixture) refuseMembership(t *testing.T, row uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	c, err := pgx.Connect(ctx, os.Getenv("DATABASE_MIGRATE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close(context.Background()) })
	release := holdPanelTablesLock(t)
	defer release()
	if _, err := c.Exec(ctx, `UPDATE admin_users SET identity_id = NULL, linked_via = NULL, linked_at = NULL, unlinked_at = now() WHERE id = $1`, row); err != nil {
		t.Fatalf("refuse the membership: %v", err)
	}
	t.Cleanup(func() {
		release := holdPanelTablesLock(t)
		defer release()
		if _, err := c.Exec(context.Background(), `UPDATE admin_users SET unlinked_at = NULL WHERE id = $1`, row); err != nil {
			t.Errorf("cleanup: clear the refusal: %v", err)
		}
	})
}

// TestApiKeyPanel_ARefusedCreatorIsMarkedAndTheKeyKeepsWorking (T189, T174's family): an owner the
// person refused on the confirmation list stays role='owner', status='active' with unlinked_at
// stamped, which tappa_app cannot read. The key keeps working; the owner's list marks the creator with
// the members page's words ("can't sign in") on both renderings, says nothing about why, prints no
// address, and agrees with the members page's own read row by row. Three creators beside it are not
// so marked: the owner (CONTROL), an owner demoted to manager (absent from the resolver's answer too,
// and can sign in) and a disabled owner (the T174 pill, not this one). Another business's refused
// creator and key are not on the page, and that business's page marks its own alone.
//
// MUTANTS (measured): the marker not drawn -> red; every creator marked -> red; the role or the status
// test dropped from Keys.List -> red; the question put to another tenant -> red; the sentence not
// counting this creator -> red.
func TestApiKeyPanel_ARefusedCreatorIsMarkedAndTheKeyKeepsWorking(t *testing.T) {
	const cannotSignIn = `<span class="mono-pill border-line">Creator can&#39;t sign in</span>`
	const disabledPill = `<span class="mono-pill border-line">Creator disabled</span>`
	f := newAPIKeysDBFixture(t)
	ctx := context.Background()
	trail, err := audit.New(f.data)
	if err != nil {
		t.Fatal(err)
	}
	members, err := adminauth.NewMemberships(f.data, trail)
	if err != nil {
		t.Fatal(err)
	}
	refused := f.addKeyCreator(t, "Refused Owner")
	demoted := f.addKeyCreator(t, "Demoted Owner")
	gone := f.addKeyCreator(t, "Gone Owner")
	create := func(k *apiKeysDBFixture, actor uuid.UUID, name string) apikey.Created {
		t.Helper()
		c, err := k.keys.Create(ctx, apikey.CreateCommand{TenantID: k.tenantID, ActorID: actor, Name: name})
		if err != nil {
			t.Fatalf("create %q: %v", name, err)
		}
		return c
	}
	refusedKey := create(f, refused, "Payroll")
	create(f, demoted, "Stock")
	goneKey := create(f, gone, "Rota")
	create(f, f.owner, "ERP")
	f.setMembership(t, demoted, "role", "manager")
	f.setMembership(t, gone, "status", "disabled")
	f.refuseMembership(t, refused)

	other := newAPIKeysDBFixture(t)
	elsewhere := other.addKeyCreator(t, "Elsewhere Owner")
	otherKey := create(other, elsewhere, "Elsewhere Payroll")
	other.refuseMembership(t, elsewhere)

	authenticate := func() error {
		tok, err := apikey.ParseBearer("Bearer " + refusedKey.Key.RevealToTheOwnerOnce())
		if err != nil {
			return err
		}
		c, err := f.auth.Check(tok)
		if err != nil {
			return err
		}
		_, err = f.auth.Resolve(ctx, c)
		return err
	}
	if err := authenticate(); err != nil {
		t.Fatalf("the key of a refused creator: %v, want it to keep working (T174)", err)
	}

	// The two lists agree on every creator: the members page's read is the reference.
	list, err := members.List(ctx, f.tenantID)
	if err != nil {
		t.Fatal(err)
	}
	refusedOnMembers := map[uuid.UUID]bool{}
	for _, m := range list {
		refusedOnMembers[m.ID] = m.RefusedOwner
	}
	if !refusedOnMembers[refused] {
		t.Fatal("PREMISE: the members page does not mark the refused owner")
	}
	onFile := f.keysOnFile(t)
	if len(onFile) != 4 {
		t.Fatalf("%d keys on file, want this business's 4", len(onFile))
	}
	for _, k := range onFile {
		if k.CreatorCannotSignIn != refusedOnMembers[k.CreatedBy] {
			t.Errorf("key %q of %q: the key list says %v, the members page %v", k.Name, k.CreatorName, k.CreatorCannotSignIn, refusedOnMembers[k.CreatedBy])
		}
		if k.CreatorActive != (k.CreatedBy != gone) {
			t.Errorf("key %q of %q reads CreatorActive %v: a refused row is not a disabled one", k.Name, k.CreatorName, k.CreatorActive)
		}
	}

	b := f.browserAs(t, f.owner, "owner")
	page := b.do(http.MethodGet, apiKeysHref, nil).Body.String()
	if n := strings.Count(page, cannotSignIn); n != 2 {
		t.Errorf("%d markers, want 2 (the refused creator's one key, table and list)", n)
	}
	if n := strings.Count(page, disabledPill); n != 2 {
		t.Errorf("%d \"Creator disabled\" pills, want 2 (the disabled creator's one key, table and list)", n)
	}
	beside := func(name, pill string) int {
		return len(regexp.MustCompile(`by `+name+`</span>\s*`+regexp.QuoteMeta(pill)+`\s*</span>`).FindAllString(page, -1))
	}
	for _, c := range []struct {
		name, pill string
		want       int
	}{
		{"Refused Owner", cannotSignIn, 2}, {"Refused Owner", disabledPill, 0},
		{"Gone Owner", disabledPill, 2}, {"Gone Owner", cannotSignIn, 0},
		{"Demoted Owner", cannotSignIn, 0}, {"Keys Admin", cannotSignIn, 0},
	} {
		if n := beside(c.name, c.pill); n != c.want {
			t.Errorf("%q beside %s: %d times, want %d", c.pill, c.name, n, c.want)
		}
	}
	if strings.Contains(page, "@m11.example") {
		t.Error("the page prints a creator's address")
	}
	for _, why := range []string{"unlink", "not me", "confirmation list"} {
		if strings.Contains(strings.ToLower(page), why) {
			t.Errorf("the page says why the creator cannot sign in (%q): the members page does not", why)
		}
	}
	for _, foreign := range []string{"Elsewhere Owner", "Elsewhere Payroll", otherKey.PrefixHint} {
		if strings.Contains(page, foreign) {
			t.Errorf("another business's %q is on the page", foreign)
		}
	}
	otherPage := other.browserAs(t, other.owner, "owner").do(http.MethodGet, apiKeysHref, nil).Body.String()
	if n := strings.Count(otherPage, cannotSignIn); n != 2 || !strings.Contains(otherPage, "by Elsewhere Owner") || strings.Contains(otherPage, "Refused Owner") {
		t.Errorf("the other business's page: %d markers (want 2, its own creator's), this business's creator named: %v", n, strings.Contains(otherPage, "Refused Owner"))
	}

	// With the disabled creator's key revoked, only the refused creator's live key is left to explain.
	if rec := b.do(http.MethodPost, apiKeyRevokeHref, url.Values{"key_id": {goneKey.ID.String()}}); !strings.Contains(rec.Header().Get("Location"), "done=revoked") {
		t.Fatalf("revoke the disabled creator's key: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	if page := b.do(http.MethodGet, apiKeysHref, nil).Body.String(); !strings.Contains(page, "it keeps working") {
		t.Error("a live key of a creator who cannot sign in: the sentence that it keeps working is missing")
	}
	if rec := b.do(http.MethodPost, apiKeyRevokeHref, url.Values{"key_id": {refusedKey.ID.String()}}); !strings.Contains(rec.Header().Get("Location"), "done=revoked") {
		t.Fatalf("the owner revokes the refused creator's key: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	if err := authenticate(); !errors.Is(err, apikey.ErrRevoked) {
		t.Fatalf("after the revocation: %v, want ErrRevoked", err)
	}
	if page := b.do(http.MethodGet, apiKeysHref, nil).Body.String(); strings.Contains(page, "it keeps working") {
		t.Error("the sentence stays when no live key has a creator without access")
	}
}

// setMembership changes one membership's role or status with the store statement the panel's membership
// path runs (store.SetAdminMemberRole / SetAdminMemberStatus -- adminauth.Memberships.Change's writes), in
// the business's context with the owner named as the transaction's actor (M17-05: 00126 refuses a promotion
// that names no owner -- the _test.go exception of redline R5d). The path itself takes a verified session's
// actor since M17-05, which this fixture has no session to give; its owner check and trail row are
// internal/adminauth's tests'. What these tests pin is the API key list.
func (f *apiKeysDBFixture) setMembership(t *testing.T, member uuid.UUID, column, value string) {
	t.Helper()
	err := f.data.WithTenant(context.Background(), f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT set_config('tappa.admin_actor', $1, true)`, f.owner.String()); err != nil {
			return err
		}
		q := store.New(tx)
		var err error
		switch column {
		case "role":
			_, err = q.SetAdminMemberRole(ctx, store.SetAdminMemberRoleParams{Role: value, TenantID: f.tenantID, ID: member})
		case "status":
			_, err = q.SetAdminMemberStatus(ctx, store.SetAdminMemberStatusParams{Status: value, TenantID: f.tenantID, ID: member})
		default:
			t.Fatalf("setMembership: no write for %q", column)
		}
		return err
	})
	if err != nil {
		t.Fatalf("set the membership's %s to %s: %v", column, value, err)
	}
}
