package tenant

// businesserase_db_test.go -- Q13-S5 (M16-61) against real Postgres: the business eraser runs an approved deletion
// request to completion.
//
// TWO SHAPES OF FIXTURE. The inventory, the refusals, the readback, the retry and the batches run inside ONE owner
// transaction that is rolled back (beOwnerTx): the world is seeded as the owner, the transaction becomes tappa_app in
// the business's context (esAsApp), and every eraser transaction is a SAVEPOINT of it (beTxData) -- nothing of the
// connected app's registry, the identities or the requests is left behind. The races need two connections to see the
// rows, so they commit: on fresh fixture businesses (newStaffFixture, never cleaned up), with their identities removed
// in the cleanup (beForgetIdentity) and every request ending completed or cancelled.

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/store"
	"github.com/atknatk/tappa/test/fixtures"
)

// beDigest is a bcrypt-shaped digest at cost 12 for the seeded identities and their rows.
var beDigest = "$2a$12$" + strings.Repeat("q", 53)

// beTxData runs each eraser transaction as a savepoint of tx (already tappa_app), in tenantID's context, the way
// db.WithTenant runs it on the pool: fn's error rolls the savepoint back. calls counts the transactions begun.
type beTxData struct {
	tx    pgx.Tx
	calls int
}

func (d *beTxData) WithTenant(ctx context.Context, tenantID uuid.UUID, fn db.TxFunc) error {
	d.calls++
	sp, err := d.tx.Begin(ctx)
	if err != nil {
		return err
	}
	if _, err := sp.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true)`, tenantID.String()); err != nil {
		_ = sp.Rollback(ctx)
		return err
	}
	if err := fn(ctx, sp); err != nil {
		_ = sp.Rollback(ctx)
		return err
	}
	return sp.Commit(ctx)
}

func beOwnerTx(t *testing.T, f *staffFixture) (context.Context, pgx.Tx) {
	t.Helper()
	ctx := context.Background()
	conn := f.moveOwnerConn(t)
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
	return ctx, tx
}

type beQuerier interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

func beExec(t *testing.T, ctx context.Context, q beQuerier, sql string, args ...any) {
	t.Helper()
	if _, err := q.Exec(ctx, sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func beInt(t *testing.T, ctx context.Context, q beQuerier, sql string, args ...any) int64 {
	t.Helper()
	var n int64
	if err := q.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return n
}

func beText(t *testing.T, ctx context.Context, q beQuerier, sql string, args ...any) string {
	t.Helper()
	var s string
	if err := q.QueryRow(ctx, sql, args...).Scan(&s); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return s
}

func beEmail(kind string) string { return "q13s5-" + kind + "-" + uuid.NewString() + "@example.test" }

func beIdentity(t *testing.T, ctx context.Context, q beQuerier, email string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := q.QueryRow(ctx, `INSERT INTO admin_identities (email, password_hash) VALUES ($1, $2) RETURNING id`, email, beDigest).Scan(&id); err != nil {
		t.Fatalf("an identity: %v", err)
	}
	return id
}

// beMember writes one membership row (linked to identity unless it is uuid.Nil) as the owner.
func beMember(t *testing.T, ctx context.Context, q beQuerier, tenant uuid.UUID, email, role string, identity uuid.UUID) uuid.UUID {
	t.Helper()
	id := uuid.New()
	beExec(t, ctx, q, `INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role)
	                   VALUES ($1, $2, 'Q13-S5 Member Name', $3, $4, $5)`, id, tenant, email, beDigest, role)
	if identity != uuid.Nil {
		beExec(t, ctx, q, `UPDATE admin_users SET identity_id = $2, linked_via = 'backfill', linked_at = now() WHERE id = $1`, id, identity)
	}
	return id
}

// beWorld is one business being deleted (tenant) and one other business (other) sharing an identity with it.
type beWorld struct {
	tenant, other, venue               uuid.UUID
	ownerRow, manager, otherRow        uuid.UUID
	identOwner, identShared            uuid.UUID
	ownerEmail, sharedEmail            string
	person, linked, homeless           uuid.UUID
	personEmail, inviteEmail           string
	request, grant                     uuid.UUID
	transactions, punchEvents, plaques int64
}

// beSeed writes the whole inventory of ADR 0051 §2.9.9 as the owner, and a request of the business in state.
//
//	ownerRow  the requesting owner, linked to identOwner (its only link: the identity is anonymised)
//	manager   a manager linked to identShared, which also holds otherRow in the other business (kept)
//	person    active, every identifier, every K6 field, two browser sessions, an app device, a consented invitation
//	          with an open approval request, an app password and a live link, and a time record
//	linked    active and linked to manager (00129) -- archived under the 'erasure' source (00187)
//	homeless  invited, no home venue (an external reference), a pending invitation and a queued request
//
// and the business's panel sessions, a live reset link, a pending panel invitation, an API key, a connected app's
// grant, an active webhook endpoint and the staff password switch on.
func beSeed(t *testing.T, ctx context.Context, tx pgx.Tx, state string) beWorld {
	t.Helper()
	w := beWorld{tenant: uuid.New(), other: uuid.New(), venue: uuid.New(), person: uuid.New(), linked: uuid.New(), homeless: uuid.New(),
		ownerEmail: beEmail("owner"), sharedEmail: beEmail("shared"), personEmail: beEmail("person"), inviteEmail: beEmail("invitee")}
	for _, b := range []uuid.UUID{w.tenant, w.other} {
		beExec(t, ctx, tx, `INSERT INTO tenants (id, name, vat_number, business_type, structure) VALUES ($1, 'Q13-S5 business', $2, 'restaurant', 'single')`,
			b, "VAT-Q13S5-"+b.String())
	}
	beExec(t, ctx, tx, `UPDATE tenants SET staff_password_signin = true WHERE id = $1`, w.tenant)
	beExec(t, ctx, tx, `INSERT INTO locations (id, tenant_id, name, gps_lat, gps_lng) VALUES ($1, $2, 'Q13-S5 venue', 35.918, 14.489)`, w.venue, w.tenant)
	w.identOwner, w.identShared = beIdentity(t, ctx, tx, w.ownerEmail), beIdentity(t, ctx, tx, w.sharedEmail)
	w.ownerRow = beMember(t, ctx, tx, w.tenant, w.ownerEmail, "owner", w.identOwner)
	w.manager = beMember(t, ctx, tx, w.tenant, w.sharedEmail, "manager", w.identShared)
	w.otherRow = beMember(t, ctx, tx, w.other, w.sharedEmail, "owner", w.identShared)

	beExec(t, ctx, tx, `INSERT INTO employees (id, tenant_id, location_id, full_name, status, invited_at) VALUES ($1, $2, $3, 'Erase Me Person', 'active', now())`,
		w.person, w.tenant, w.venue)
	beExec(t, ctx, tx, `UPDATE employees SET email = $2, first_name = 'Erase', last_name = 'Person', employee_code = 'E-0042', role = 'Cook' WHERE id = $1`,
		w.person, w.personEmail)
	beExec(t, ctx, tx, `INSERT INTO employees (id, tenant_id, location_id, full_name, status, invited_at) VALUES ($1, $2, $3, 'Linked Manager Person', 'active', now())`,
		w.linked, w.tenant, w.venue)
	// The link is the owner's act in the product (00135); the fixture writes it with the row triggers off.
	beExec(t, ctx, tx, `SET LOCAL session_replication_role = replica`)
	beExec(t, ctx, tx, `UPDATE employees SET admin_user_id = $2 WHERE id = $1`, w.linked, w.manager)
	beExec(t, ctx, tx, `SET LOCAL session_replication_role = origin`)
	beExec(t, ctx, tx, `INSERT INTO employees (id, tenant_id, location_id, full_name, external_ref, status, invited_at)
	                    VALUES ($1, $2, NULL, 'Homeless Person', 'q13s5-ref-1', 'invited', now())`, w.homeless, w.tenant)

	beExec(t, ctx, tx, `INSERT INTO employee_personal_details (employee_id, tenant_id, nickname, gender, birth_date, nationality, id_card_number,
	                        passport_number, address, phone_primary, phone_secondary, greeting_language, greetings_enabled)
	                    VALUES ($1, $2, 'Mar', 'female', '1990-05-04', 'MLT', '123456M', 'P1234567', '1 Old Street', '+356 2100 0000',
	                            '+356 7900 0000', 'mt', false)`, w.person, w.tenant)
	for range 2 {
		beExec(t, ctx, tx, `INSERT INTO sessions (tenant_id, employee_id, token_hash) VALUES ($1, $2, $3)`, w.tenant, w.person, summaryHex(t))
	}
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := k.PublicKey.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.New(tx).CreateAppDevice(ctx, store.CreateAppDeviceParams{TenantID: w.tenant, EmployeeID: w.person, Platform: "android", PublicKey: pub}); err != nil {
		t.Fatalf("an app device: %v", err)
	}
	var invite uuid.UUID
	if err := tx.QueryRow(ctx, `INSERT INTO employee_invites (tenant_id, employee_id, code_hash, expires_at, consented_at, consent_binding_hash)
	                            VALUES ($1, $2, $3, now() + interval '7 days', now(), $4) RETURNING id`, w.tenant, w.person, summaryHex(t), summaryHex(t)).Scan(&invite); err != nil {
		t.Fatal(err)
	}
	beExec(t, ctx, tx, `INSERT INTO activation_requests (tenant_id, employee_id, invite_id, client, binding_hash, pairing_code, expires_at)
	                    VALUES ($1, $2, $3, 'browser', $4, '123456', now() + interval '15 minutes')`, w.tenant, w.person, invite, summaryHex(t))
	beExec(t, ctx, tx, `INSERT INTO employee_invites (tenant_id, employee_id, code_hash, expires_at) VALUES ($1, $2, $3, now() + interval '7 days')`,
		w.tenant, w.homeless, summaryHex(t))
	beExec(t, ctx, tx, `INSERT INTO invite_requests (tenant_id, employee_id) VALUES ($1, $2)`, w.tenant, w.homeless)
	beExec(t, ctx, tx, `INSERT INTO employee_passwords (tenant_id, employee_id, digest, set_email) VALUES ($1, $2, $3, $4)`,
		w.tenant, w.person, fixtures.UnusablePasswordHash, w.personEmail)
	beExec(t, ctx, tx, `INSERT INTO employee_password_links (tenant_id, employee_id, token_hash, link_email, expires_at)
	                    VALUES ($1, $2, $3, $4, now() + interval '30 minutes')`, w.tenant, w.person, summaryHex(t), w.personEmail)
	beExec(t, ctx, tx, `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type)
	                    VALUES ($1, $2, $3, now() - interval '2 days', 'ok', 'qr', 'in')`, w.tenant, w.person, w.venue)

	for _, a := range []uuid.UUID{w.ownerRow, w.manager} {
		beExec(t, ctx, tx, `INSERT INTO admin_sessions (tenant_id, admin_user_id, token_hash) VALUES ($1, $2, $3)`, w.tenant, a, summaryHex(t))
	}
	beExec(t, ctx, tx, `INSERT INTO password_resets (tenant_id, admin_user_id, token_hash, expires_at) VALUES ($1, $2, $3, now() + interval '1 hour')`,
		w.tenant, w.manager, summaryHex(t))
	beExec(t, ctx, tx, `INSERT INTO admin_invites (tenant_id, email, full_name, role, token_hash, invited_by, expires_at)
	                    VALUES ($1, $2, 'Invitee Person', 'manager', $3, $4, now() + interval '1 day')`, w.tenant, w.inviteEmail, summaryHex(t), w.ownerRow)
	beExec(t, ctx, tx, `INSERT INTO api_keys (tenant_id, name, token_hash, prefix_hint, created_by) VALUES ($1, 'Q13-S5 key', $2, 'tt_live_AbCd', $3)`,
		w.tenant, summaryHex(t), w.ownerRow)
	var registrar, client uuid.UUID
	if err := tx.QueryRow(ctx, `INSERT INTO platform_admins (email, display_name, status) VALUES ($1, 'Q13-S5 registrar', 'disabled') RETURNING id`,
		beEmail("registrar")).Scan(&registrar); err != nil {
		t.Fatalf("the registrar: %v", err)
	}
	if err := tx.QueryRow(ctx, `INSERT INTO oauth_clients (name, redirect_uris, allowed_scopes, secret_hash, secret_hint, created_by)
	                            VALUES ('Q13-S5 app', $1, '{timesheets:read}', $2, 'tt_cs_test_Q13s', $3) RETURNING id`,
		[]string{"https://apps.example.test/q13s5/callback"}, summaryHex(t), registrar).Scan(&client); err != nil {
		t.Fatalf("the connected app: %v", err)
	}
	if err := tx.QueryRow(ctx, `INSERT INTO oauth_grants (tenant_id, client_id, scopes, created_by) VALUES ($1, $2, '{timesheets:read}', $3) RETURNING id`,
		w.tenant, client, w.ownerRow).Scan(&w.grant); err != nil {
		t.Fatalf("the grant: %v", err)
	}
	beExec(t, ctx, tx, `INSERT INTO webhook_endpoints (tenant_id, url, signing_key_sealed, active)
	                    VALUES ($1, 'https://hooks.example.test/q13s5', decode(repeat('ab', 48), 'hex'), true)`, w.tenant)
	if state != "" {
		w.request = esRequest(t, ctx, tx, w.tenant, w.ownerRow, state)
	}
	w.transactions = beInt(t, ctx, tx, `SELECT count(*) FROM transactions WHERE tenant_id = $1`, w.tenant)
	w.punchEvents = beInt(t, ctx, tx, `SELECT count(*) FROM punch_events WHERE tenant_id = $1`, w.tenant)
	w.plaques = beInt(t, ctx, tx, `SELECT count(*) FROM tags WHERE tenant_id = $1`, w.tenant)
	return w
}

// beAsOwner gives the rolled-back transaction the owner role back (it left it for tappa_app in esAsApp).
func beAsOwner(t *testing.T, ctx context.Context, tx pgx.Tx) {
	t.Helper()
	beExec(t, ctx, tx, `RESET SESSION AUTHORIZATION`)
}

func beDBEraser(t *testing.T, f *staffFixture, data Database, log *bytes.Buffer) *BusinessEraser {
	t.Helper()
	e, err := NewBusinessEraser(data, f.trail, slog.New(slog.NewTextHandler(log, nil)))
	if err != nil {
		t.Fatal(err)
	}
	e.hooks.wait = func(int) time.Duration { return 0 }
	return e
}

// beSnapshot is what an eraser that writes nothing must leave as it was: the business's personal values and the
// request's state, as one text.
func beSnapshot(t *testing.T, ctx context.Context, q beQuerier, w beWorld) string {
	t.Helper()
	return beText(t, ctx, q, `SELECT concat_ws('|',
	    (SELECT string_agg(email::text || ',' || full_name || ',' || status, ';' ORDER BY id) FROM admin_users WHERE tenant_id = $1),
	    (SELECT string_agg(full_name || ',' || status || ',' || coalesce(email::text, '-'), ';' ORDER BY id) FROM employees WHERE tenant_id = $1),
	    (SELECT string_agg(coalesce(nickname, '-'), ';') FROM employee_personal_details WHERE tenant_id = $1),
	    (SELECT count(*) FROM sessions WHERE tenant_id = $1 AND revoked_at IS NULL),
	    (SELECT count(*) FROM admin_sessions WHERE tenant_id = $1 AND revoked_at IS NULL),
	    (SELECT count(*) FROM api_keys WHERE tenant_id = $1 AND revoked_at IS NULL),
	    (SELECT count(*) FROM admin_invites WHERE tenant_id = $1 AND cancelled_at IS NULL),
	    (SELECT staff_password_signin::text FROM tenants WHERE id = $1),
	    (SELECT string_agg(coalesce(completed_at::text, '-') || ',' || coalesce(cancelled_at::text, '-'), ';') FROM business_deletion_requests WHERE tenant_id = $1),
	    (SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND action IN ('admin.erased', 'admin.invites.erased', 'tenant.deletion_completed')))`, w.tenant)
}

// TestBusinessEraserDB_EveryRowOfTheInventoryTakesItsErasedValue [H61-a, H61-c, H61-f, H61-p]: one run over the seeded
// inventory completes the request in one transaction, and every row of ADR 0051 §2.9.9 holds its erased value; the
// time record, the feed, the plaques and the other business are as they were; the trail row carries counts only and
// the log no address or name. A second run is ErrNoOpenErasure and writes nothing.
func TestBusinessEraserDB_EveryRowOfTheInventoryTakesItsErasedValue(t *testing.T) {
	f := newStaffFixture(t)
	ctx, tx := beOwnerTx(t, f)
	w := beSeed(t, ctx, tx, "approved")
	esAsApp(t, ctx, tx, w.tenant)
	var log bytes.Buffer
	data := &beTxData{tx: tx}
	out, err := beDBEraser(t, f, data, &log).Erase(ctx, w.tenant, w.request)
	if err != nil {
		t.Fatalf("Erase: %v", err)
	}
	if out.Attempts != 1 || out.Transactions != 1 || out.Members != 2 || out.Employees != 3 || out.Archived != 3 ||
		out.PersonalRows != 1 || out.APIKeys != 1 || out.OAuthGrants != 1 || out.WebhookEndpoints != 1 || out.StaffPasswords != 1 ||
		out.StaffPasswordLinks != 1 || out.PasswordResets != 1 || out.InviteRequests != 1 || out.Sessions != 2 || out.AppDevices != 1 ||
		out.AdminSessions != 2 {
		t.Errorf("the run's counts: %+v", out)
	}
	beAsOwner(t, ctx, tx)
	q := func(sql string, args ...any) int64 {
		return beInt(t, ctx, tx, sql, append([]any{w.tenant}, args...)...)
	}
	for _, c := range []struct {
		name string
		got  int64
		want int64
	}{
		{"membership rows with their placeholders, disabled, unlinked, a new cost-12 digest", q(`SELECT count(*) FROM admin_users WHERE tenant_id = $1
		    AND email::text = 'deleted-' || id::text || '@deleted.invalid' AND full_name = $2 AND status = 'disabled'
		    AND unlinked_at IS NOT NULL AND password_hash ~ '^\$2[aby]\$12\$' AND password_hash <> $3`, ErasedName, beDigest), 2},
		{"live panel sessions", q(`SELECT count(*) FROM admin_sessions WHERE tenant_id = $1 AND revoked_at IS NULL`), 0},
		{"live reset links", q(`SELECT count(*) FROM password_resets WHERE tenant_id = $1 AND used_at IS NULL AND cancelled_at IS NULL`), 0},
		{"panel invitations with placeholders and closed", q(`SELECT count(*) FROM admin_invites WHERE tenant_id = $1 AND full_name = $2
		    AND email::text = 'deleted-' || id::text || '@deleted.invalid' AND cancelled_at IS NOT NULL`, ErasedName), 1},
		{"employee rows archived, marked, with the placeholder and no identifier", q(`SELECT count(*) FROM employees WHERE tenant_id = $1
		    AND status = 'deactivated' AND anonymised_at IS NOT NULL AND termination_date IS NOT NULL AND full_name = $2 AND first_name IS NULL
		    AND last_name IS NULL AND email IS NULL AND employee_code IS NULL AND role IS NULL`, ErasedName), 3},
		{"the homeless row's reference is its placeholder", q(`SELECT count(*) FROM employees WHERE tenant_id = $1 AND id = $2
		    AND external_ref = 'deleted-' || id::text`, w.homeless), 1},
		{"the homed rows carry no reference", q(`SELECT count(*) FROM employees WHERE tenant_id = $1 AND location_id IS NOT NULL AND external_ref IS NULL`), 2},
		{"the linked row keeps its link (00135, 00187)", q(`SELECT count(*) FROM employees WHERE tenant_id = $1 AND id = $2 AND admin_user_id = $3`, w.linked, w.manager), 1},
		{"the K6 row holds no value", q(`SELECT count(*) FROM employee_personal_details WHERE tenant_id = $1 AND nickname IS NULL AND gender IS NULL
		    AND birth_date IS NULL AND nationality IS NULL AND id_card_number IS NULL AND passport_number IS NULL AND address IS NULL
		    AND phone_primary IS NULL AND phone_secondary IS NULL AND greeting_language IS NULL AND greetings_enabled`), 1},
		{"live browser sessions", q(`SELECT count(*) FROM sessions WHERE tenant_id = $1 AND revoked_at IS NULL`), 0},
		{"live app devices", q(`SELECT count(*) FROM app_devices WHERE tenant_id = $1 AND revoked_at IS NULL`), 0},
		{"spendable staff invitations", q(`SELECT count(*) FROM employee_invites WHERE tenant_id = $1 AND used_at IS NULL AND cancelled_at IS NULL`), 0},
		{"open approval requests", q(`SELECT count(*) FROM activation_requests WHERE tenant_id = $1 AND decision IS NULL AND withdrawn_at IS NULL`), 0},
		{"queued invitation requests", q(`SELECT count(*) FROM invite_requests WHERE tenant_id = $1`), 0},
		{"app passwords", q(`SELECT count(*) FROM employee_passwords WHERE tenant_id = $1`), 0},
		{"app password links", q(`SELECT count(*) FROM employee_password_links WHERE tenant_id = $1`), 0},
		{"live API keys", q(`SELECT count(*) FROM api_keys WHERE tenant_id = $1 AND revoked_at IS NULL`), 0},
		{"the grant ended by the owner's statement, the requester as revoker", q(`SELECT count(*) FROM oauth_grants WHERE tenant_id = $1 AND id = $2
		    AND revoked_at IS NOT NULL AND revoked_reason = 'owner' AND revoked_by = $3`, w.grant, w.ownerRow), 1},
		{"active webhook endpoints", q(`SELECT count(*) FROM webhook_endpoints WHERE tenant_id = $1 AND active`), 0},
		{"the staff password switch", q(`SELECT count(*) FROM tenants WHERE id = $1 AND staff_password_signin`), 0},
		{"the request completed, not cancelled", q(`SELECT count(*) FROM business_deletion_requests WHERE tenant_id = $1 AND id = $2
		    AND completed_at IS NOT NULL AND cancelled_at IS NULL`, w.request), 1},
		{"the time records stay", q(`SELECT count(*) FROM transactions WHERE tenant_id = $1`), w.transactions},
		{"the feed stays", q(`SELECT count(*) FROM punch_events WHERE tenant_id = $1`), w.punchEvents},
		{"the plaques stay", q(`SELECT count(*) FROM tags WHERE tenant_id = $1`), w.plaques},
		{"the trail: one row per member, one for the invitations, one completion", q(`SELECT count(*) FROM audit_log WHERE tenant_id = $1
		    AND action IN ('admin.erased', 'admin.invites.erased', 'tenant.deletion_completed')`), 4},
	} {
		if c.got != c.want {
			t.Errorf("%s: %d, want %d", c.name, c.got, c.want)
		}
	}
	if e := beText(t, ctx, tx, `SELECT email::text FROM admin_identities WHERE id = $1`, w.identOwner); e != "deleted-"+w.identOwner.String()+"@deleted.invalid" {
		t.Errorf("the owner's identity (no other link) is %q, want anonymised", e)
	}
	if e := beText(t, ctx, tx, `SELECT email::text FROM admin_identities WHERE id = $1`, w.identShared); e != w.sharedEmail {
		t.Errorf("the shared identity (a link in the other business) is %q, want kept", e)
	}
	if n := beInt(t, ctx, tx, `SELECT count(*) FROM admin_users WHERE tenant_id = $1 AND id = $2 AND email = $3::citext AND status = 'active'
	                            AND unlinked_at IS NULL AND identity_id = $4`, w.other, w.otherRow, w.sharedEmail, w.identShared); n != 1 {
		t.Error("the other business's membership changed")
	}
	// The trail row: counts only, under the request's id; the log: no address, no name.
	detail := beText(t, ctx, tx, `SELECT detail::text FROM audit_log WHERE tenant_id = $1 AND action = $2 AND target = $3`,
		w.tenant, ActionTenantDeletionCompleted, w.request.String())
	var fields map[string]any
	if err := json.Unmarshal([]byte(detail), &fields); err != nil {
		t.Fatal(err)
	}
	for k, v := range fields {
		if _, ok := v.(float64); !ok {
			t.Errorf("the trail row's %s is %v, not a count", k, v)
		}
	}
	if fields["members"] != float64(2) || fields["employees"] != float64(3) || fields["oauth_grants_revoked"] != float64(1) {
		t.Errorf("the trail row's counts: %s", detail)
	}
	for _, secret := range []string{w.ownerEmail, w.sharedEmail, w.personEmail, w.inviteEmail, "Erase Me", "Homeless", "123456M", "@"} {
		if strings.Contains(detail, secret) || strings.Contains(log.String(), secret) {
			t.Errorf("the trail row or the log carries %q", secret)
		}
	}

	// A second run: the request is completed -- nothing more is written.
	esAsApp(t, ctx, tx, w.tenant)
	before := beSnapshot(t, ctx, tx, w)
	again, err := beDBEraser(t, f, data, &bytes.Buffer{}).Erase(ctx, w.tenant, w.request)
	if !errors.Is(err, ErrNoOpenErasure) || again.Transactions != 0 {
		t.Errorf("a second run: %v, %d transactions committed, want ErrNoOpenErasure and none", err, again.Transactions)
	}
	if after := beSnapshot(t, ctx, tx, w); after != before {
		t.Errorf("the second run changed the business:\n%s\n%s", before, after)
	}
}

// TestBusinessEraserDB_ARequestNotApprovedAndOpenErasesNothing: a request only asked for, cancelled, completed, another
// business's approved request, and an unknown id -- each is ErrNoOpenErasure and the business is byte for byte as it
// was (no member, employee, session, key, invitation, switch, request or trail row moved).
func TestBusinessEraserDB_ARequestNotApprovedAndOpenErasesNothing(t *testing.T) {
	f := newStaffFixture(t)
	ctx, tx := beOwnerTx(t, f)
	w := beSeed(t, ctx, tx, "")
	otherApproved := esRequest(t, ctx, tx, w.other, w.otherRow, "approved")
	ids := map[string]uuid.UUID{"another business's approved request": otherApproved, "an unknown id": uuid.New()}
	for _, state := range []string{"requested", "cancelled", "completed"} {
		ids["a request "+state] = esRequest(t, ctx, tx, w.tenant, w.ownerRow, state)
	}
	esAsApp(t, ctx, tx, w.tenant)
	before := beSnapshot(t, ctx, tx, w)
	for name, id := range ids {
		t.Run(name, func(t *testing.T) {
			out, err := beDBEraser(t, f, &beTxData{tx: tx}, &bytes.Buffer{}).Erase(ctx, w.tenant, id)
			if !errors.Is(err, ErrNoOpenErasure) || out.Transactions != 0 || out.Attempts != 1 {
				t.Errorf("Erase: %v after %d attempts, %d committed -- want ErrNoOpenErasure, 1, 0", err, out.Attempts, out.Transactions)
			}
			if after := beSnapshot(t, ctx, tx, w); after != before {
				t.Errorf("the business changed:\n%s\n%s", before, after)
			}
		})
	}
}

// TestBusinessEraserDB_TheReadbackRefusesToComplete (constraint 5): a row written between the last write and the
// readback -- a membership's name, a panel invitation with an address, the staff password switch back on -- makes the
// run ErrErasureIncomplete naming the arm; the whole last transaction rolls back (the request is not completed, the
// people are as they were); the next run without the stray write completes. CONTROL: a hook that writes nothing
// completes.
func TestBusinessEraserDB_TheReadbackRefusesToComplete(t *testing.T) {
	f := newStaffFixture(t)
	for _, c := range []struct {
		name, arm string
		write     func(ctx context.Context, tx pgx.Tx, w beWorld) error
	}{
		{"a membership row's name", "admin_users", func(ctx context.Context, tx pgx.Tx, w beWorld) error {
			_, err := tx.Exec(ctx, `UPDATE admin_users SET full_name = 'Stray Name' WHERE tenant_id = $1 AND id = $2`, w.tenant, w.ownerRow)
			return err
		}},
		{"a panel invitation with an address", "admin_invites", func(ctx context.Context, tx pgx.Tx, w beWorld) error {
			_, err := tx.Exec(ctx, `INSERT INTO admin_invites (tenant_id, email, full_name, role, token_hash, invited_by, expires_at)
			                        VALUES ($1, $2, 'Stray Invitee', 'manager', $3, $4, now() + interval '1 day')`,
				w.tenant, beEmail("stray"), summaryHex(t), w.ownerRow)
			return err
		}},
		{"the staff password switch", "staff_password_signin", func(ctx context.Context, tx pgx.Tx, w beWorld) error {
			_, err := tx.Exec(ctx, `UPDATE tenants SET staff_password_signin = true WHERE id = $1`, w.tenant)
			return err
		}},
		{"CONTROL: nothing", "", func(context.Context, pgx.Tx, beWorld) error { return nil }},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx, tx := beOwnerTx(t, f)
			w := beSeed(t, ctx, tx, "approved")
			esAsApp(t, ctx, tx, w.tenant)
			before := beSnapshot(t, ctx, tx, w)
			e := beDBEraser(t, f, &beTxData{tx: tx}, &bytes.Buffer{})
			e.hooks.beforeReadback = func(ctx context.Context, tx pgx.Tx) error { return c.write(ctx, tx, w) }
			_, err := e.Erase(ctx, w.tenant, w.request)
			if c.arm == "" {
				if err != nil {
					t.Fatalf("CONTROL: Erase with a hook that writes nothing: %v", err)
				}
				return
			}
			if !errors.Is(err, ErrErasureIncomplete) || !strings.Contains(err.Error(), c.arm) {
				t.Fatalf("Erase: %v, want ErrErasureIncomplete naming %s", err, c.arm)
			}
			if after := beSnapshot(t, ctx, tx, w); after != before {
				t.Errorf("the refused run kept writes:\n%s\n%s", before, after)
			}
			e.hooks.beforeReadback = nil
			if _, err := e.Erase(ctx, w.tenant, w.request); err != nil {
				t.Errorf("the run after the refusal: %v", err)
			}
		})
	}
}

// TestBusinessEraserDB_ARolledBackTransactionIsRunAgain (constraint 1, on the database): a 40001 in the eraser's
// transaction rolls it back and the run starts again -- the request completes on the second attempt, and the log
// names the class and not the error's text.
func TestBusinessEraserDB_ARolledBackTransactionIsRunAgain(t *testing.T) {
	f := newStaffFixture(t)
	ctx, tx := beOwnerTx(t, f)
	w := beSeed(t, ctx, tx, "approved")
	esAsApp(t, ctx, tx, w.tenant)
	var log bytes.Buffer
	e := beDBEraser(t, f, &beTxData{tx: tx}, &log)
	failed := false
	e.hooks.locked = func(context.Context, pgx.Tx) error {
		if !failed {
			failed = true
			return bePgErr("40001")
		}
		return nil
	}
	out, err := e.Erase(ctx, w.tenant, w.request)
	if err != nil || out.Attempts != 2 || out.Transactions != 1 {
		t.Fatalf("Erase: %v after %d attempts, %d committed -- want completion on the second", err, out.Attempts, out.Transactions)
	}
	if !strings.Contains(log.String(), "sqlstate=40001") || strings.Contains(log.String(), "canary") {
		t.Errorf("the log:\n%s", log.String())
	}
}

// TestBusinessEraserDB_MembersGoInIdentityOrderAtMostABatchATransaction (constraints 2 and 6): the membership rows are
// erased in identity_id order (uuid byte order, the rows of no identity last), and no transaction erases more than the
// batch -- with a batch of 1 and four rows, four transactions commit, the last one with the inventory.
func TestBusinessEraserDB_MembersGoInIdentityOrderAtMostABatchATransaction(t *testing.T) {
	f := newStaffFixture(t)
	ctx, tx := beOwnerTx(t, f)
	w := beSeed(t, ctx, tx, "approved")
	thirdEmail := beEmail("third")
	third := beIdentity(t, ctx, tx, thirdEmail)
	rows := map[uuid.UUID]uuid.UUID{ // membership row -> identity
		w.ownerRow: w.identOwner, w.manager: w.identShared,
		beMember(t, ctx, tx, w.tenant, thirdEmail, "manager", third):             third,
		beMember(t, ctx, tx, w.tenant, beEmail("unlinked"), "manager", uuid.Nil): uuid.Nil,
	}
	want := make([]uuid.UUID, 0, len(rows))
	for r := range rows {
		want = append(want, r)
	}
	slices.SortFunc(want, func(a, b uuid.UUID) int {
		ia, ib := rows[a], rows[b]
		switch {
		case ia == uuid.Nil && ib == uuid.Nil:
			return bytes.Compare(a[:], b[:])
		case ia == uuid.Nil:
			return 1
		case ib == uuid.Nil:
			return -1
		}
		if c := bytes.Compare(ia[:], ib[:]); c != 0 {
			return c
		}
		return bytes.Compare(a[:], b[:])
	})
	esAsApp(t, ctx, tx, w.tenant)
	data := &beTxData{tx: tx}
	e := beDBEraser(t, f, data, &bytes.Buffer{})
	e.hooks.batch = 1
	var got []uuid.UUID
	perTx := map[int]int{}
	e.hooks.memberErased = func(_ context.Context, _ pgx.Tx, id uuid.UUID) error {
		got = append(got, id)
		perTx[data.calls]++
		return nil
	}
	out, err := e.Erase(ctx, w.tenant, w.request)
	if err != nil {
		t.Fatalf("Erase: %v", err)
	}
	if !slices.Equal(got, want) {
		t.Errorf("the rows went in the order %v, want %v (identity order, unlinked last)", got, want)
	}
	for call, n := range perTx {
		if n > 1 {
			t.Errorf("transaction %d erased %d membership rows, want at most the batch (1)", call, n)
		}
	}
	if out.Transactions != len(rows) || out.Members != len(rows) {
		t.Errorf("%d transactions and %d members, want %d of each", out.Transactions, out.Members, len(rows))
	}
}

// --- the races: committed rows, two connections ---------------------------------------------------------------------

// beWaitForLock waits, bounded, until some backend whose statement holds fragment waits on a lock.
func beWaitForLock(t *testing.T, watcher *pgx.Conn, fragment string) bool {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		var n int64
		if err := watcher.QueryRow(context.Background(), `SELECT count(*) FROM pg_stat_activity WHERE wait_event_type = 'Lock' AND strpos(query, $1) > 0`,
			fragment).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n > 0 {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return false
}

// beForgetIdentity removes committed identities at the end of a race test (internal/db's ecForget, here).
func beForgetIdentity(t *testing.T, owner *pgx.Conn, ids ...uuid.UUID) {
	t.Helper()
	for _, id := range ids {
		for _, s := range []string{
			`UPDATE admin_users SET identity_id = NULL, linked_via = NULL, linked_at = NULL, unlinked_at = NULL WHERE identity_id = $1`,
			`DELETE FROM admin_identity_verifications WHERE identity_id = $1`,
			`DELETE FROM admin_identity_resets WHERE identity_id = $1`,
			`DELETE FROM admin_identity_events WHERE identity_id = $1`,
			`DELETE FROM admin_identities WHERE id = $1`,
		} {
			if _, err := owner.Exec(context.Background(), s, id); err != nil {
				t.Errorf("cleanup %s: %v", s, err)
			}
		}
	}
}

// beCloseOpenRequests cancels what a failed race leaves approved and open (00186's Down refuses over it).
func beCloseOpenRequests(t *testing.T, owner *pgx.Conn, tenants ...uuid.UUID) {
	t.Helper()
	for _, tenant := range tenants {
		if _, err := owner.Exec(context.Background(), `UPDATE business_deletion_requests SET cancelled_at = clock_timestamp()
		                                               WHERE tenant_id = $1 AND completed_at IS NULL AND cancelled_at IS NULL`, tenant); err != nil {
			t.Errorf("cleanup the open requests: %v", err)
		}
	}
}

// beCancelFirstHalf is op_cancel_business_deletion's first statements, in its order (00185), on the operator's side
// of the race: the request FOR UPDATE where it is neither cancelled nor completed, then cancelled_at. The function itself
// needs an operator session (op_touch_session), which would leave committed operator rows; the race is about the row
// lock and the order, which these statements are. found reports whether the row was still open.
func beCancelFirstHalf(ctx context.Context, tx pgx.Tx, tenant, request uuid.UUID) (found bool, err error) {
	var approved bool
	err = tx.QueryRow(ctx, `SELECT r.approved_at IS NOT NULL FROM business_deletion_requests AS r
	                        WHERE r.id = $1 AND r.tenant_id = $2 AND r.cancelled_at IS NULL AND r.completed_at IS NULL
	                        FOR UPDATE`, request, tenant).Scan(&approved)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	_, err = tx.Exec(ctx, `UPDATE business_deletion_requests AS r SET cancelled_at = clock_timestamp() WHERE r.id = $1 AND r.tenant_id = $2`, request, tenant)
	return true, err
}

// beCancelSecondHalf is the rest of it: the business row FOR NO KEY UPDATE when the suspension is the customer's.
func beCancelSecondHalf(ctx context.Context, tx pgx.Tx, tenant uuid.UUID) error {
	_, err := tx.Exec(ctx, `SELECT t.id FROM tenants AS t WHERE t.id = $1 AND t.suspension_reason = 'customer_request' FOR NO KEY UPDATE`, tenant)
	return err
}

// TestBusinessEraserDB_TheEraserAndACancellationOneWins (constraint 2's cancellation race): on two connections, the
// operator's cancellation (its statements, in its order) and the eraser on the pool -- exactly one wins, and the loser
// changes nothing. (a) The cancellation holds the request first: the eraser waits on it, then answers
// ErrNoOpenErasure with nothing written (the person and the owner's row as they were, no completion). (b) The eraser
// holds it first: the cancellation waits, then finds the request completed and writes nothing.
func TestBusinessEraserDB_TheEraserAndACancellationOneWins(t *testing.T) {
	ctx := context.Background()
	t.Run("the cancellation first", func(t *testing.T) {
		f := newStaffFixture(t)
		setup, connA, watcher := f.moveOwnerConn(t), f.moveOwnerConn(t), f.moveOwnerConn(t)
		for _, c := range []*pgx.Conn{setup, connA, watcher} {
			t.Cleanup(func() { _ = c.Close(context.Background()) })
		}
		request := esCommittedRequest(t, ctx, f, setup)
		t.Cleanup(func() { beCloseOpenRequests(t, setup, f.tenantID) })
		txA, err := connA.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = txA.Rollback(context.Background()) }()
		if found, err := beCancelFirstHalf(ctx, txA, f.tenantID, request); err != nil || !found {
			t.Fatalf("PREMISE: the cancellation takes the open request: %v, %v", found, err)
		}
		e := beDBEraser(t, f, f.data, &bytes.Buffer{})
		type result struct {
			out BusinessErasure
			err error
		}
		done := make(chan result, 1)
		go func() {
			out, err := e.Erase(ctx, f.tenantID, request)
			done <- result{out, err}
		}()
		if !beWaitForLock(t, watcher, "open_request") {
			t.Fatal("the eraser did not wait on the cancellation's lock of the request")
		}
		if err := beCancelSecondHalf(ctx, txA, f.tenantID); err != nil {
			t.Fatal(err)
		}
		if err := txA.Commit(ctx); err != nil {
			t.Fatalf("the cancellation commits: %v", err)
		}
		r := <-done
		if !errors.Is(r.err, ErrNoOpenErasure) || r.out.Transactions != 0 {
			t.Fatalf("the eraser after the cancellation: %v, %d committed -- want ErrNoOpenErasure and nothing", r.err, r.out.Transactions)
		}
		if r := f.anRowOf(t, f.tenantID, f.employeeID); r.name != "Maria Borg" || r.status != "active" || r.anonymised {
			t.Errorf("the person changed: %+v", r)
		}
		if n := f.countRows(t, f.tenantID, `SELECT count(*) FROM admin_users WHERE tenant_id = $1 AND id = $2 AND status = 'active' AND email = $3::citext`,
			f.tenantID, f.actorID, "staff-actor-"+f.actorID.String()+"@iso.example"); n != 1 {
			t.Error("the owner's membership changed")
		}
		if n := f.countRows(t, f.tenantID, `SELECT count(*) FROM business_deletion_requests WHERE tenant_id = $1 AND id = $2
		                                    AND cancelled_at IS NOT NULL AND completed_at IS NULL`, f.tenantID, request); n != 1 {
			t.Error("the request is not cancelled and open")
		}
	})
	t.Run("the eraser first", func(t *testing.T) {
		f := newStaffFixture(t)
		setup, connA, watcher := f.moveOwnerConn(t), f.moveOwnerConn(t), f.moveOwnerConn(t)
		for _, c := range []*pgx.Conn{setup, connA, watcher} {
			t.Cleanup(func() { _ = c.Close(context.Background()) })
		}
		request := esCommittedRequest(t, ctx, f, setup)
		t.Cleanup(func() { beCloseOpenRequests(t, setup, f.tenantID) })
		e := beDBEraser(t, f, f.data, &bytes.Buffer{})
		locked, release := make(chan struct{}), make(chan struct{})
		var once sync.Once
		e.hooks.locked = func(context.Context, pgx.Tx) error {
			once.Do(func() { close(locked) })
			<-release
			return nil
		}
		done := make(chan error, 1)
		go func() {
			_, err := e.Erase(ctx, f.tenantID, request)
			done <- err
		}()
		select {
		case <-locked:
		case <-time.After(15 * time.Second):
			close(release)
			t.Fatal("the eraser did not take the request")
		}
		txA, err := connA.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = txA.Rollback(context.Background()) }()
		esLockTimeout(t, ctx, txA)
		type half struct {
			found bool
			err   error
		}
		cancelled := make(chan half, 1)
		go func() {
			found, err := beCancelFirstHalf(ctx, txA, f.tenantID, request)
			cancelled <- half{found, err}
		}()
		waited := esAwaitLockWait(t, ctx, watcher, connA.PgConn().PID(), 15*time.Second)
		close(release)
		if !waited {
			t.Fatal("the cancellation did not wait on the eraser's lock of the request")
		}
		if err := <-done; err != nil {
			t.Fatalf("the eraser: %v", err)
		}
		h := <-cancelled
		if h.err != nil || h.found {
			t.Fatalf("the cancellation after the eraser's commit: found=%v, %v -- want the request gone from its predicate", h.found, h.err)
		}
		if err := txA.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		if n := f.countRows(t, f.tenantID, `SELECT count(*) FROM business_deletion_requests WHERE tenant_id = $1 AND id = $2
		                                    AND completed_at IS NOT NULL AND cancelled_at IS NULL`, f.tenantID, request); n != 1 {
			t.Error("the request is not completed and uncancelled")
		}
		if r := f.anRowOf(t, f.tenantID, f.employeeID); r.name != ErasedName || r.status != statusDeactivated || !r.anonymised {
			t.Errorf("the person is not erased: %+v", r)
		}
	})
}

// TestBusinessEraserDB_TwoErasuresSharingIdentitiesDoNotDeadlock (constraint 2): two businesses, each with an approved
// request, share two identities (a membership of each in both). Their erasers run at once on the pool; the first holds
// the first identity's locks while the second starts -- the second waits for it (it takes the identities in the same
// order) and both complete on their first attempt, no 40P01. Afterwards both identities are anonymised (no link left).
// CONTROL: the same two calls in OPPOSITE orders on two connections deadlock -- the order is what prevents it.
func TestBusinessEraserDB_TwoErasuresSharingIdentitiesDoNotDeadlock(t *testing.T) {
	ctx := context.Background()
	f1, f2 := newStaffFixture(t), newStaffFixture(t)
	owner, watcher := f1.moveOwnerConn(t), f1.moveOwnerConn(t)
	for _, c := range []*pgx.Conn{owner, watcher} {
		t.Cleanup(func() { _ = c.Close(context.Background()) })
	}
	type shared struct {
		ident uuid.UUID
		email string
	}
	seedShared := func(t *testing.T, fs ...*staffFixture) []shared {
		out := []shared{{email: beEmail("a")}, {email: beEmail("b")}}
		for i := range out {
			out[i].ident = beIdentity(t, ctx, owner, out[i].email)
			t.Cleanup(func() { beForgetIdentity(t, owner, out[i].ident) })
			for _, f := range fs {
				beMember(t, ctx, owner, f.tenantID, out[i].email, "manager", out[i].ident)
			}
		}
		return out
	}
	ids := seedShared(t, f1, f2)
	r1, r2 := esCommittedRequest(t, ctx, f1, owner), esCommittedRequest(t, ctx, f2, owner)
	t.Cleanup(func() { beCloseOpenRequests(t, owner, f1.tenantID, f2.tenantID) })

	e1, e2 := beDBEraser(t, f1, f1.data, &bytes.Buffer{}), beDBEraser(t, f2, f2.data, &bytes.Buffer{})
	first, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	e1.hooks.memberErased = func(context.Context, pgx.Tx, uuid.UUID) error {
		once.Do(func() { close(first); <-release })
		return nil
	}
	type result struct {
		out BusinessErasure
		err error
	}
	d1, d2 := make(chan result, 1), make(chan result, 1)
	go func() { out, err := e1.Erase(ctx, f1.tenantID, r1); d1 <- result{out, err} }()
	select {
	case <-first:
	case <-time.After(30 * time.Second):
		close(release)
		t.Fatal("the first eraser erased no member")
	}
	go func() { out, err := e2.Erase(ctx, f2.tenantID, r2); d2 <- result{out, err} }()
	waited := beWaitForLock(t, watcher, "identity_erase_member")
	close(release)
	if !waited {
		t.Error("the second eraser did not wait on the first's identity locks -- the race was not run")
	}
	for i, d := range []chan result{d1, d2} {
		r := <-d
		if r.err != nil || r.out.Attempts != 1 {
			t.Errorf("eraser %d: %v after %d attempts, want completion on the first", i+1, r.err, r.out.Attempts)
		}
	}
	for _, s := range ids {
		if e := beText(t, ctx, owner, `SELECT email::text FROM admin_identities WHERE id = $1`, s.ident); e != "deleted-"+s.ident.String()+"@deleted.invalid" {
			t.Errorf("identity %v is %q after both erasures, want anonymised", s.ident, e)
		}
	}

	t.Run("CONTROL: the opposite orders deadlock", func(t *testing.T) {
		f3, f4 := newStaffFixture(t), newStaffFixture(t)
		cs := seedShared(t, f3, f4)
		esCommittedRequest(t, ctx, f3, owner)
		esCommittedRequest(t, ctx, f4, owner)
		t.Cleanup(func() { beCloseOpenRequests(t, owner, f3.tenantID, f4.tenantID) })
		row := func(f *staffFixture, s shared) uuid.UUID {
			var id uuid.UUID
			if err := owner.QueryRow(ctx, `SELECT id FROM admin_users WHERE tenant_id = $1 AND identity_id = $2`, f.tenantID, s.ident).Scan(&id); err != nil {
				t.Fatal(err)
			}
			return id
		}
		connA, connB := f3.moveOwnerConn(t), f3.moveOwnerConn(t)
		for _, c := range []*pgx.Conn{connA, connB} {
			t.Cleanup(func() { _ = c.Close(context.Background()) })
		}
		txA, err := connA.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = txA.Rollback(context.Background()) }()
		txB, err := connB.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = txB.Rollback(context.Background()) }()
		esLockTimeout(t, ctx, txA)
		esLockTimeout(t, ctx, txB)
		esAsApp(t, ctx, txA, f3.tenantID)
		esAsApp(t, ctx, txB, f4.tenantID)
		c3, d3, c4, d4 := row(f3, cs[0]), row(f3, cs[1]), row(f4, cs[0]), row(f4, cs[1])
		beExec(t, ctx, txA, eraseMemberSQL, f3.tenantID, c3)
		beExec(t, ctx, txB, eraseMemberSQL, f4.tenantID, d4)
		type res struct {
			who string
			err error
		}
		out := make(chan res, 2)
		go func() { _, err := txA.Exec(ctx, eraseMemberSQL, f3.tenantID, d3); out <- res{"A", err} }()
		if !esAwaitLockWait(t, ctx, watcher, connA.PgConn().PID(), 15*time.Second) {
			t.Fatal("PREMISE: A does not wait on B's identity")
		}
		go func() { _, err := txB.Exec(ctx, eraseMemberSQL, f4.tenantID, c4); out <- res{"B", err} }()
		a := <-out
		if a.err != nil {
			if a.who == "A" {
				_ = txA.Rollback(ctx)
			} else {
				_ = txB.Rollback(ctx)
			}
		}
		b := <-out
		var dead int
		for _, r := range []res{a, b} {
			var pe *pgconn.PgError
			if errors.As(r.err, &pe) && pe.Code == "40P01" {
				dead++
			}
		}
		if dead != 1 {
			t.Errorf("the opposite orders gave %v and %v, want exactly one 40P01", a.err, b.err)
		}
	})
}

// TestBusinessEraserDB_AnAcceptanceAndTheEraserInEitherOrder [H61-n]: a person whose only membership is in the
// business being deleted accepts, at the same moment, an invitation to another business. (a) The acceptance holds the
// identity first: the eraser waits, then keeps the identity (it has a live link now) and the accepted membership stays.
// (b) The eraser holds it first: the acceptance waits, then is refused (no row) and no membership is born on the
// anonymised identity. Both on the pool's eraser, no deadlock.
func TestBusinessEraserDB_AnAcceptanceAndTheEraserInEitherOrder(t *testing.T) {
	ctx := context.Background()
	type world struct {
		f                    *staffFixture
		owner, connA, watch  *pgx.Conn
		ident, member        uuid.UUID
		email, invite, token string
		request              uuid.UUID
	}
	newWorld := func(t *testing.T) world {
		f := newStaffFixture(t)
		w := world{f: f, owner: f.moveOwnerConn(t), connA: f.moveOwnerConn(t), watch: f.moveOwnerConn(t), email: beEmail("accepting")}
		for _, c := range []*pgx.Conn{w.owner, w.connA, w.watch} {
			t.Cleanup(func() { _ = c.Close(context.Background()) })
		}
		w.ident = beIdentity(t, ctx, w.owner, w.email)
		t.Cleanup(func() { beForgetIdentity(t, w.owner, w.ident) })
		w.member = beMember(t, ctx, w.owner, f.tenantID, w.email, "manager", w.ident)
		w.token = summaryHex(t)
		beExec(t, ctx, w.owner, `INSERT INTO admin_sessions (tenant_id, admin_user_id, token_hash) VALUES ($1, $2, $3)`, f.tenantID, w.member, w.token)
		w.invite = summaryHex(t)
		beExec(t, ctx, w.owner, `INSERT INTO admin_invites (tenant_id, email, full_name, role, token_hash, invited_by, expires_at)
		                         VALUES ($1, $2, 'Accepting Person', 'manager', $3, $4, now() + interval '1 day')`,
			f.foreignTenant, w.email, w.invite, f.foreignActorID)
		w.request = esCommittedRequest(t, ctx, f, w.owner)
		t.Cleanup(func() { beCloseOpenRequests(t, w.owner, f.tenantID) })
		return w
	}
	accept := func(tx pgx.Tx, w world) (int, error) {
		rows, err := tx.Query(ctx, `SELECT * FROM identity_accept_invite($1, $2)`, w.invite, w.token)
		if err != nil {
			return 0, err
		}
		n := 0
		for rows.Next() {
			n++
		}
		rows.Close()
		return n, rows.Err()
	}
	asApp := func(t *testing.T, tx pgx.Tx) {
		esLockTimeout(t, ctx, tx)
		beExec(t, ctx, tx, `SET LOCAL SESSION AUTHORIZATION tappa_app`)
	}
	inOther := func(t *testing.T, w world) int64 {
		return beInt(t, ctx, w.owner, `SELECT count(*) FROM admin_users WHERE tenant_id = $1 AND identity_id = $2 AND unlinked_at IS NULL AND status = 'active'`,
			w.f.foreignTenant, w.ident)
	}
	identityEmail := func(t *testing.T, w world) string {
		return beText(t, ctx, w.owner, `SELECT email::text FROM admin_identities WHERE id = $1`, w.ident)
	}

	t.Run("the acceptance first", func(t *testing.T) {
		w := newWorld(t)
		txA, err := w.connA.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = txA.Rollback(context.Background()) }()
		asApp(t, txA)
		if n, err := accept(txA, w); err != nil || n != 1 {
			t.Fatalf("PREMISE: the acceptance answered %d rows, %v", n, err)
		}
		e := beDBEraser(t, w.f, w.f.data, &bytes.Buffer{})
		done := make(chan error, 1)
		go func() { _, err := e.Erase(ctx, w.f.tenantID, w.request); done <- err }()
		waited := beWaitForLock(t, w.watch, "identity_erase_member")
		if err := txA.Commit(ctx); err != nil {
			t.Fatalf("the acceptance commits: %v", err)
		}
		if err := <-done; err != nil {
			t.Fatalf("the eraser: %v", err)
		}
		if !waited {
			t.Error("the eraser did not wait on the acceptance's identity lock -- the race was not run")
		}
		if e := identityEmail(t, w); e != w.email {
			t.Errorf("the identity was anonymised although it was just accepted elsewhere (%q)", e)
		}
		if n := inOther(t, w); n != 1 {
			t.Errorf("the accepted membership: %d rows, want 1", n)
		}
		if n := beInt(t, ctx, w.owner, `SELECT count(*) FROM admin_users WHERE id = $1 AND status = 'disabled' AND unlinked_at IS NOT NULL
		                                 AND email::text = 'deleted-' || id::text || '@deleted.invalid'`, w.member); n != 1 {
			t.Error("the deleted business's membership is not erased")
		}
	})
	t.Run("the eraser first", func(t *testing.T) {
		w := newWorld(t)
		e := beDBEraser(t, w.f, w.f.data, &bytes.Buffer{})
		erased, release := make(chan struct{}), make(chan struct{})
		var once sync.Once
		e.hooks.memberErased = func(_ context.Context, _ pgx.Tx, id uuid.UUID) error {
			if id == w.member {
				once.Do(func() { close(erased); <-release })
			}
			return nil
		}
		done := make(chan error, 1)
		go func() { _, err := e.Erase(ctx, w.f.tenantID, w.request); done <- err }()
		select {
		case <-erased:
		case <-time.After(30 * time.Second):
			close(release)
			t.Fatal("the eraser did not erase the membership")
		}
		txA, err := w.connA.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = txA.Rollback(context.Background()) }()
		asApp(t, txA)
		type res struct {
			n   int
			err error
		}
		accepted := make(chan res, 1)
		go func() { n, err := accept(txA, w); accepted <- res{n, err} }()
		waited := esAwaitLockWait(t, ctx, w.watch, w.connA.PgConn().PID(), 15*time.Second)
		close(release)
		if err := <-done; err != nil {
			t.Fatalf("the eraser: %v", err)
		}
		r := <-accepted
		if !waited {
			t.Error("the acceptance did not wait on the eraser's identity lock -- the race was not run")
		}
		if r.err != nil || r.n != 0 {
			t.Errorf("the acceptance after the erasure: %d rows, %v -- want refused (no row)", r.n, r.err)
		}
		if err := txA.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		if e := identityEmail(t, w); e != "deleted-"+w.ident.String()+"@deleted.invalid" {
			t.Errorf("the identity is %q, want anonymised", e)
		}
		if n := inOther(t, w); n != 0 {
			t.Errorf("a membership was born on the erased identity (%d)", n)
		}
	})
}
