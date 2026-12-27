package tenant

// businesserase_db_test.go -- Q13-S5 (M16-61) against real Postgres: the business eraser runs an approved deletion
// request to completion.
//
// TWO SHAPES OF FIXTURE. The inventory, the refusals, the cap, the readback, the retry, the approval requests and the
// billing run inside ONE owner transaction that is rolled back (beOwnerTx): the world is seeded as the owner, the
// transaction becomes tappa_app in the business's context (esAsApp), and the eraser's transaction is a SAVEPOINT of it
// (beTxData) -- nothing of the connected app's registry or the requests is left behind. The races (a cancellation, two
// pods) need two connections to see the rows, so they commit, on fresh fixture businesses (newStaffFixture, never
// cleaned up), every request ending completed or cancelled.
//
// NO IDENTITY HERE. The membership rows of this package's fixtures are plain rows of no identity (cmd/opadmin's
// TestTablesLock_AdminRowsAreWrittenUnderTheHolder: this directory commits only plain INSERTs into admin_users). What
// the eraser does with identities -- the lock order with a second eraser and with an acceptance [H61-n] -- is measured
// on committed identities in internal/db, the EXCLUSIVE side (businesserase_external_test.go); 00186's own identity
// rules are internal/db's identityerase_test.go.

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
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/store"
	"github.com/atknatk/tappa/test/fixtures"
)

// beDigest is a bcrypt-shaped digest at cost 12 for the seeded rows.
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

// beMember writes one membership row of no identity as the owner (a plain INSERT: the file's head).
func beMember(t *testing.T, ctx context.Context, q beQuerier, tenant uuid.UUID, email, role string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	beExec(t, ctx, q, `INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role)
	                   VALUES ($1, $2, 'Q13-S5 Member Name', $3, $4, $5)`, id, tenant, email, beDigest, role)
	return id
}

// beWorld is one business being deleted (tenant) and one other business (other) whose owner has the manager's address.
type beWorld struct {
	tenant, other, venue               uuid.UUID
	ownerRow, manager, otherRow        uuid.UUID
	ownerEmail, sharedEmail            string
	person, linked, homeless           uuid.UUID
	personEmail, inviteEmail           string
	request, grant                     uuid.UUID
	transactions, punchEvents, plaques int64
}

// beSeed writes the whole inventory of ADR 0051 §2.9.9 as the owner, and a request of the business in state.
//
//	ownerRow  the requesting owner
//	manager   a manager; otherRow, the other business's owner, has the same address (kept as it is)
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
	w.ownerRow = beMember(t, ctx, tx, w.tenant, w.ownerEmail, "owner")
	w.manager = beMember(t, ctx, tx, w.tenant, w.sharedEmail, "manager")
	w.otherRow = beMember(t, ctx, tx, w.other, w.sharedEmail, "owner")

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
	// punch_feed writes the record's event in the transaction's tenant context (it refuses another).
	beExec(t, ctx, tx, `SELECT set_config('app.tenant_id', $1, true)`, w.tenant.String())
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
// request's state, as one text. members false leaves the membership rows, their sessions and their admin.erased rows
// out (a read of the rest of the business alone).
func beSnapshot(t *testing.T, ctx context.Context, q beQuerier, w beWorld, members bool) string {
	t.Helper()
	return beText(t, ctx, q, `SELECT concat_ws('|',
	    (SELECT string_agg(email::text || ',' || full_name || ',' || status, ';' ORDER BY id) FROM admin_users WHERE tenant_id = $1 AND $2),
	    (SELECT string_agg(full_name || ',' || status || ',' || coalesce(email::text, '-'), ';' ORDER BY id) FROM employees WHERE tenant_id = $1),
	    (SELECT string_agg(coalesce(nickname, '-'), ';') FROM employee_personal_details WHERE tenant_id = $1),
	    (SELECT count(*) FROM sessions WHERE tenant_id = $1 AND revoked_at IS NULL),
	    (SELECT count(*) FROM admin_sessions WHERE tenant_id = $1 AND revoked_at IS NULL AND $2),
	    (SELECT count(*) FROM api_keys WHERE tenant_id = $1 AND revoked_at IS NULL),
	    (SELECT count(*) FROM admin_invites WHERE tenant_id = $1 AND cancelled_at IS NULL),
	    (SELECT staff_password_signin::text FROM tenants WHERE id = $1),
	    (SELECT string_agg(coalesce(completed_at::text, '-') || ',' || coalesce(cancelled_at::text, '-'), ';') FROM business_deletion_requests WHERE tenant_id = $1),
	    (SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND (action IN ('admin.invites.erased', 'tenant.deletion_completed') OR (action = 'admin.erased' AND $2))))`,
		w.tenant, members)
}

// TestBusinessEraserDB_EveryRowOfTheInventoryTakesItsErasedValue [H61-a, H61-c, H61-f, H61-p]: one run over the seeded
// inventory completes the request in ONE transaction, and every row of ADR 0051 §2.9.9 holds its erased value; the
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
	if out.Attempts != 1 || out.Transactions != 1 || data.calls != 1 || out.Members != 2 || out.Employees != 3 || out.Archived != 3 ||
		out.ActivationRequests != 1 ||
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
	if n := beInt(t, ctx, tx, `SELECT count(*) FROM admin_users WHERE tenant_id = $1 AND id = $2 AND email = $3::citext AND status = 'active'
	                            AND full_name = 'Q13-S5 Member Name' AND password_hash = $4`, w.other, w.otherRow, w.sharedEmail, beDigest); n != 1 {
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
	if fields["members"] != float64(2) || fields["employees"] != float64(3) || fields["oauth_grants_revoked"] != float64(1) ||
		fields["attempts"] != float64(1) || fields["commits"] != float64(1) {
		t.Errorf("the trail row's counts: %s", detail)
	}
	for _, secret := range []string{w.ownerEmail, w.sharedEmail, w.personEmail, w.inviteEmail, "Erase Me", "Homeless", "123456M", "@"} {
		if strings.Contains(detail, secret) || strings.Contains(log.String(), secret) {
			t.Errorf("the trail row or the log carries %q", secret)
		}
	}

	// A second run: the request is completed -- nothing more is written.
	esAsApp(t, ctx, tx, w.tenant)
	before := beSnapshot(t, ctx, tx, w, true)
	again, err := beDBEraser(t, f, data, &bytes.Buffer{}).Erase(ctx, w.tenant, w.request)
	if !errors.Is(err, ErrNoOpenErasure) || again.Transactions != 0 {
		t.Errorf("a second run: %v, %d transactions committed, want ErrNoOpenErasure and none", err, again.Transactions)
	}
	if after := beSnapshot(t, ctx, tx, w, true); after != before {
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
	// One OPEN request per business (00185's partial unique index): the open one ("requested") is written last.
	for _, state := range []string{"cancelled", "completed", "requested"} {
		ids["a request "+state] = esRequest(t, ctx, tx, w.tenant, w.ownerRow, state)
	}
	esAsApp(t, ctx, tx, w.tenant)
	before := beSnapshot(t, ctx, tx, w, true)
	for name, id := range ids {
		t.Run(name, func(t *testing.T) {
			out, err := beDBEraser(t, f, &beTxData{tx: tx}, &bytes.Buffer{}).Erase(ctx, w.tenant, id)
			if !errors.Is(err, ErrNoOpenErasure) || out.Transactions != 0 || out.Attempts != 1 {
				t.Errorf("Erase: %v after %d attempts, %d committed -- want ErrNoOpenErasure, 1, 0", err, out.Attempts, out.Transactions)
			}
			if after := beSnapshot(t, ctx, tx, w, true); after != before {
				t.Errorf("the business changed:\n%s\n%s", before, after)
			}
		})
	}
}

// TestBusinessEraserDB_TheReadbackRefusesToComplete (constraint 5): a row written between the last write and the
// readback -- a membership's name, a panel invitation with an address, the staff password switch back on -- makes the
// run ErrErasureIncomplete naming the arm; the whole transaction rolls back (the request is not completed; the
// memberships, people, invitations, keys and switch are as they were); the next run without the stray write
// completes. CONTROL: a hook that writes nothing completes.
func TestBusinessEraserDB_TheReadbackRefusesToComplete(t *testing.T) {
	f := newStaffFixture(t)
	for _, c := range []struct {
		name, arm string
		write     func(ctx context.Context, tx pgx.Tx, w beWorld) error
	}{
		{"a membership row's name", "admin_users", func(ctx context.Context, tx pgx.Tx, w beWorld) error {
			// The product's own rename, with another name: the row no longer holds the placeholder.
			_, err := store.New(tx).RenameErasedAdminUser(ctx, store.RenameErasedAdminUserParams{Placeholder: "Stray Name", TenantID: w.tenant, ID: w.ownerRow})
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
			before := beSnapshot(t, ctx, tx, w, true)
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
			if after := beSnapshot(t, ctx, tx, w, true); after != before {
				t.Errorf("the refused transaction kept writes:\n%s\n%s", before, after)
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
	// The completion's trail row records the retry: attempts 2, never a fixed 1.
	beAsOwner(t, ctx, tx)
	if got := beText(t, ctx, tx, `SELECT detail->>'attempts' FROM audit_log WHERE tenant_id = $1 AND action = $2 AND target = $3`,
		w.tenant, ActionTenantDeletionCompleted, w.request.String()); got != "2" {
		t.Errorf("the completion's trail row carries attempts %s, want 2", got)
	}
}

// TestBusinessEraserDB_EveryMembershipRowIsErasedInTheOneTransaction (ADR 0051 §2.9.7): with four membership rows,
// every row is erased inside the one transaction (the one WithTenant call), each once, in id order.
func TestBusinessEraserDB_EveryMembershipRowIsErasedInTheOneTransaction(t *testing.T) {
	f := newStaffFixture(t)
	ctx, tx := beOwnerTx(t, f)
	w := beSeed(t, ctx, tx, "approved")
	rows := []uuid.UUID{w.ownerRow, w.manager}
	for _, kind := range []string{"third", "fourth"} {
		rows = append(rows, beMember(t, ctx, tx, w.tenant, beEmail(kind), "manager"))
	}
	slices.SortFunc(rows, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	esAsApp(t, ctx, tx, w.tenant)
	data := &beTxData{tx: tx}
	e := beDBEraser(t, f, data, &bytes.Buffer{})
	var order []uuid.UUID
	e.hooks.memberErased = func(_ context.Context, _ pgx.Tx, id uuid.UUID) error {
		if data.calls != 1 {
			t.Errorf("membership row %v erased in transaction %d, want the one", id, data.calls)
		}
		order = append(order, id)
		return nil
	}
	out, err := e.Erase(ctx, w.tenant, w.request)
	if err != nil {
		t.Fatalf("Erase: %v", err)
	}
	if !slices.Equal(order, rows) {
		t.Errorf("the rows were erased in the order %v, want by id %v", order, rows)
	}
	if out.Members != len(rows) || out.Transactions != 1 || data.calls != 1 {
		t.Errorf("%d members, %d committed, %d begun -- want %d, 1, 1", out.Members, out.Transactions, data.calls, len(rows))
	}
}

// beMembersUpTo writes plain membership rows into w's business until it holds n.
func beMembersUpTo(t *testing.T, ctx context.Context, tx pgx.Tx, w beWorld, n int) {
	t.Helper()
	have := int(beInt(t, ctx, tx, `SELECT count(*) FROM admin_users WHERE tenant_id = $1`, w.tenant))
	for i := have; i < n; i++ {
		beMember(t, ctx, tx, w.tenant, beEmail("cap"), "manager")
	}
}

// TestBusinessEraserDB_MoreMembershipRowsThanTheCapEraseNothing (the bcrypt bound, ADR 0051 §11): a business of
// erasureMemberCap + 1 membership rows is refused before the first write -- ErrErasureMemberCap, the business byte for
// byte as it was, the request approved and open (the operator's list keeps "Approved, not completed"), and the
// business's trail holds one tenant.deletion_refused row of the closed class and the cap only. CONTROL: exactly
// erasureMemberCap rows complete.
func TestBusinessEraserDB_MoreMembershipRowsThanTheCapEraseNothing(t *testing.T) {
	f := newStaffFixture(t)
	t.Run("one over the cap", func(t *testing.T) {
		ctx, tx := beOwnerTx(t, f)
		w := beSeed(t, ctx, tx, "approved")
		beMembersUpTo(t, ctx, tx, w, erasureMemberCap+1)
		esAsApp(t, ctx, tx, w.tenant)
		before := beSnapshot(t, ctx, tx, w, true)
		var log bytes.Buffer
		e := beDBEraser(t, f, &beTxData{tx: tx}, &log)
		erased := 0
		e.hooks.memberErased = func(context.Context, pgx.Tx, uuid.UUID) error { erased++; return nil }
		out, err := e.Erase(ctx, w.tenant, w.request)
		if !errors.Is(err, ErrErasureMemberCap) || erasureErrorClass(err) != "member_cap" || out.Attempts != 1 || out.Transactions != 0 || out.Members != 0 {
			t.Fatalf("Erase: %v (%+v), want ErrErasureMemberCap after one attempt and nothing erased", err, out)
		}
		if erased != 0 {
			t.Errorf("%d membership rows were erased before the refusal", erased)
		}
		if after := beSnapshot(t, ctx, tx, w, true); after != before {
			t.Errorf("the refusal changed the business:\n%s\n%s", before, after)
		}
		beAsOwner(t, ctx, tx)
		if n := beInt(t, ctx, tx, `SELECT count(*) FROM business_deletion_requests WHERE tenant_id = $1 AND id = $2
		                           AND approved_at IS NOT NULL AND completed_at IS NULL AND cancelled_at IS NULL`, w.tenant, w.request); n != 1 {
			t.Error("the request is not approved and open after the refusal")
		}
		detail := beText(t, ctx, tx, `SELECT detail::text FROM audit_log WHERE tenant_id = $1 AND action = $2 AND target = $3`,
			w.tenant, ActionTenantDeletionRefused, w.request.String())
		var fields map[string]any
		if err := json.Unmarshal([]byte(detail), &fields); err != nil {
			t.Fatal(err)
		}
		if len(fields) != 2 || fields["class"] != "member_cap" || fields["cap"] != float64(erasureMemberCap) {
			t.Errorf("the refusal's trail row: %s", detail)
		}
		if strings.Contains(log.String(), "@") {
			t.Errorf("the log carries an address:\n%s", log.String())
		}
	})
	t.Run("CONTROL: exactly the cap completes", func(t *testing.T) {
		ctx, tx := beOwnerTx(t, f)
		w := beSeed(t, ctx, tx, "approved")
		beMembersUpTo(t, ctx, tx, w, erasureMemberCap)
		esAsApp(t, ctx, tx, w.tenant)
		out, err := beDBEraser(t, f, &beTxData{tx: tx}, &bytes.Buffer{}).Erase(ctx, w.tenant, w.request)
		if err != nil || out.Members != erasureMemberCap {
			t.Fatalf("Erase at the cap: %v, %d members -- want completion over %d", err, out.Members, erasureMemberCap)
		}
	})
}

// TestBusinessEraserDB_EveryOpenApprovalRequestIsWithdrawn (the security review's HIGH): an approval request left open
// on an invitation cutOldBonds does not cancel -- the request expired, the invitation used (activated by NFC),
// cancelled, or expired -- is withdrawn by the erasure; each run completes (an open one would block the readback's
// activation_requests arm for good). PREMISE per case: the invitation is not one CancelPendingInvitesForEmployee
// cancels (except the expired request's, the case 00115's trigger must allow withdrawing).
func TestBusinessEraserDB_EveryOpenApprovalRequestIsWithdrawn(t *testing.T) {
	f := newStaffFixture(t)
	for _, c := range []struct {
		name, invite string // the invitation's columns after the consent
		expired      bool   // the request itself expired
	}{
		{"an expired request", "expires_at = now() + interval '7 days'", true},
		{"the invitation used (activated by NFC)", "used_at = now()", false},
		{"the invitation cancelled", "cancelled_at = now()", false},
		{"the invitation expired", "expires_at = now() - interval '1 day'", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx, tx := beOwnerTx(t, f)
			w := beSeed(t, ctx, tx, "approved")
			worker := uuid.New()
			beExec(t, ctx, tx, `INSERT INTO employees (id, tenant_id, location_id, full_name, status, invited_at) VALUES ($1, $2, $3, 'Approval Person', 'invited', now())`,
				worker, w.tenant, w.venue)
			var invite uuid.UUID
			if err := tx.QueryRow(ctx, `INSERT INTO employee_invites (tenant_id, employee_id, code_hash, expires_at, consented_at, consent_binding_hash)
			                            VALUES ($1, $2, $3, now() + interval '7 days', now(), $4) RETURNING id`, w.tenant, worker, summaryHex(t), summaryHex(t)).Scan(&invite); err != nil {
				t.Fatal(err)
			}
			created, expires := "now()", "now() + interval '15 minutes'"
			if c.expired {
				created, expires = "now() - interval '2 hours'", "now() - interval '110 minutes'"
			}
			var req uuid.UUID
			if err := tx.QueryRow(ctx, `INSERT INTO activation_requests (tenant_id, employee_id, invite_id, client, binding_hash, pairing_code, created_at, expires_at)
			                            VALUES ($1, $2, $3, 'browser', $4, '654321', `+created+`, `+expires+`) RETURNING id`,
				w.tenant, worker, invite, summaryHex(t)).Scan(&req); err != nil {
				t.Fatalf("the approval request: %v", err)
			}
			beExec(t, ctx, tx, `UPDATE employee_invites SET `+c.invite+` WHERE id = $1`, invite)
			// The other business's open approval request (same shape) stays exactly as it is.
			otherPerson := uuid.New()
			beExec(t, ctx, tx, `INSERT INTO employees (id, tenant_id, full_name, external_ref, status, invited_at) VALUES ($1, $2, 'Other Person', 'q13s5-other-1', 'invited', now())`,
				otherPerson, w.other)
			var otherInvite uuid.UUID
			if err := tx.QueryRow(ctx, `INSERT INTO employee_invites (tenant_id, employee_id, code_hash, expires_at, consented_at, consent_binding_hash)
			                            VALUES ($1, $2, $3, now() + interval '7 days', now(), $4) RETURNING id`, w.other, otherPerson, summaryHex(t), summaryHex(t)).Scan(&otherInvite); err != nil {
				t.Fatal(err)
			}
			beExec(t, ctx, tx, `INSERT INTO activation_requests (tenant_id, employee_id, invite_id, client, binding_hash, pairing_code, expires_at)
			                    VALUES ($1, $2, $3, 'browser', $4, '111111', now() + interval '15 minutes')`, w.other, otherPerson, otherInvite, summaryHex(t))
			beExec(t, ctx, tx, `UPDATE employee_invites SET `+c.invite+` WHERE id = $1`, otherInvite)
			otherBefore := beOtherSnapshot(t, ctx, tx, w)
			pending := beInt(t, ctx, tx, `SELECT count(*) FROM employee_invites WHERE id = $1 AND used_at IS NULL AND cancelled_at IS NULL AND now() < expires_at`, invite)
			if (pending == 1) != c.expired {
				t.Fatalf("PREMISE: the invitation is pending=%d -- the case is not the one named", pending)
			}
			esAsApp(t, ctx, tx, w.tenant)
			out, err := beDBEraser(t, f, &beTxData{tx: tx}, &bytes.Buffer{}).Erase(ctx, w.tenant, w.request)
			if err != nil {
				t.Fatalf("Erase: %v", err)
			}
			if out.ActivationRequests != 2 {
				t.Errorf("%d approval requests withdrawn, want 2 (the seeded one and this one)", out.ActivationRequests)
			}
			beAsOwner(t, ctx, tx)
			if n := beInt(t, ctx, tx, `SELECT count(*) FROM activation_requests WHERE tenant_id = $1 AND id = $2 AND withdrawn_at IS NOT NULL AND decision IS NULL`,
				w.tenant, req); n != 1 {
				t.Error("the approval request is not withdrawn")
			}
			if n := beInt(t, ctx, tx, `SELECT count(*) FROM business_deletion_requests WHERE tenant_id = $1 AND id = $2 AND completed_at IS NOT NULL`,
				w.tenant, w.request); n != 1 {
				t.Error("the request is not completed")
			}
			if after := beOtherSnapshot(t, ctx, tx, w); after != otherBefore {
				t.Errorf("the other business changed:\n%s\n%s", otherBefore, after)
			}
			if n := beInt(t, ctx, tx, `SELECT count(*) FROM activation_requests WHERE tenant_id = $1 AND decision IS NULL AND withdrawn_at IS NULL`, w.other); n != 1 {
				t.Errorf("the other business has %d open approval requests, want its 1", n)
			}
		})
	}
}

// beOtherSnapshot is the other business of w as one text (read as the owner): its membership rows, employees and
// approval requests -- what no erasure of w's business may move.
func beOtherSnapshot(t *testing.T, ctx context.Context, q beQuerier, w beWorld) string {
	t.Helper()
	return beText(t, ctx, q, `SELECT concat_ws('|',
	    (SELECT string_agg(email::text || ',' || full_name || ',' || status, ';' ORDER BY id) FROM admin_users WHERE tenant_id = $1),
	    (SELECT string_agg(full_name || ',' || status || ',' || coalesce(external_ref, '-'), ';' ORDER BY id) FROM employees WHERE tenant_id = $1),
	    (SELECT string_agg(id::text || ',' || coalesce(withdrawn_at::text, '-') || ',' || coalesce(decision, '-'), ';' ORDER BY id)
	       FROM activation_requests WHERE tenant_id = $1))`, w.other)
}

// TestBusinessEraserDB_TheRenameTouchesOnlyAnErasedRow (L6): RenameErasedAdminUser's predicate is exact -- an active
// row, a disabled row with its real address, and another business's erased-shaped row are not renamed (0 rows, which
// the eraser refuses); only the row identity_erase_member has just erased is. CONTROL: the erased-shaped row of the
// business itself is renamed (1).
func TestBusinessEraserDB_TheRenameTouchesOnlyAnErasedRow(t *testing.T) {
	f := newStaffFixture(t)
	ctx, tx := beOwnerTx(t, f)
	w := beSeed(t, ctx, tx, "")
	row := func(tenant uuid.UUID, erasedAddress bool) uuid.UUID {
		id := uuid.New()
		email := beEmail("disabled")
		if erasedAddress {
			email = "deleted-" + id.String() + "@deleted.invalid"
		}
		beExec(t, ctx, tx, `INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role, status)
		                    VALUES ($1, $2, 'Q13-S5 Member Name', $3, $4, 'manager', 'disabled')`, id, tenant, email, beDigest)
		return id
	}
	disabled, erasedShape, otherShape := row(w.tenant, false), row(w.tenant, true), row(w.other, true)
	esAsApp(t, ctx, tx, w.tenant)
	q := store.New(tx)
	for _, c := range []struct {
		name string
		id   uuid.UUID
		want int64
	}{
		{"an active row", w.manager, 0},
		{"a disabled row with its real address", disabled, 0},
		{"another business's erased-shaped row", otherShape, 0},
		{"CONTROL: the business's erased-shaped row", erasedShape, 1},
	} {
		n, err := q.RenameErasedAdminUser(ctx, store.RenameErasedAdminUserParams{Placeholder: ErasedName, TenantID: w.tenant, ID: c.id})
		if err != nil || n != c.want {
			t.Errorf("%s: %d rows, %v -- want %d", c.name, n, err, c.want)
		}
	}
}

// TestBusinessEraserDB_BillingCountsTheArchivedStaffInTheErasureMonthAndNoneAfter (M2, measured; billing is not changed
// -- coordinator recommendation: bill normally; the USER decides): the erasure archives every employee row (DeactivateEmployee stamps
// deactivated_at = now()), and tappa_employee_is_billable (00138) bills a row over [activated_at, deactivated_at). So
// in the month of the erasure the billable count is the same before and after it -- the archived staff who were
// activated stay billable for the partial month -- and in the next month it is 0. The invited row never activated is
// billable in neither.
func TestBusinessEraserDB_BillingCountsTheArchivedStaffInTheErasureMonthAndNoneAfter(t *testing.T) {
	f := newStaffFixture(t)
	ctx, tx := beOwnerTx(t, f)
	w := beSeed(t, ctx, tx, "approved")
	// Two activated employees (person and linked), activated well before this month; homeless stays invited.
	beExec(t, ctx, tx, `SET LOCAL session_replication_role = replica`)
	beExec(t, ctx, tx, `UPDATE employees SET activated_at = now() - interval '40 days' WHERE tenant_id = $1 AND id IN ($2, $3)`, w.tenant, w.person, w.linked)
	beExec(t, ctx, tx, `SET LOCAL session_replication_role = origin`)
	month := beText(t, ctx, tx, `SELECT date_trunc('month', now() AT TIME ZONE timezone)::date::text FROM tenants WHERE id = $1`, w.tenant)
	next := beText(t, ctx, tx, `SELECT (date_trunc('month', now() AT TIME ZONE timezone) + interval '1 month')::date::text FROM tenants WHERE id = $1`, w.tenant)
	esAsApp(t, ctx, tx, w.tenant)
	count := func(m string) int32 {
		t.Helper()
		day, err := time.Parse(time.DateOnly, m)
		if err != nil {
			t.Fatal(err)
		}
		row, err := store.New(tx).PreviewBillingPeriod(ctx, store.PreviewBillingPeriodParams{PeriodMonth: pgtype.Date{Time: day, Valid: true}, TenantID: w.tenant})
		if err != nil {
			t.Fatalf("PreviewBillingPeriod %s: %v", m, err)
		}
		return row.EmployeeCount
	}
	thisBefore, nextBefore := count(month), count(next)
	if thisBefore != 2 || nextBefore != 2 {
		t.Fatalf("PREMISE: billable before the erasure %d this month, %d next -- want 2 and 2", thisBefore, nextBefore)
	}
	if _, err := beDBEraser(t, f, &beTxData{tx: tx}, &bytes.Buffer{}).Erase(ctx, w.tenant, w.request); err != nil {
		t.Fatalf("Erase: %v", err)
	}
	if got := count(month); got != thisBefore {
		t.Errorf("billable in the erasure's month after it: %d, want %d (as before)", got, thisBefore)
	}
	if got := count(next); got != 0 {
		t.Errorf("billable in the month after the erasure: %d, want 0", got)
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

// The op_cancel_business_deletion imitation's three statements (00185's order). The function itself needs an operator
// session (op_touch_session), which would leave committed operator rows; the race is about the row locks and their
// order, which these statements are. Each carries the clauses it copies from the live body (beCancelClauses) --
// TestBusinessEraserDB_TheCancellationImitationIsOpCancelsBody reads them out of pg_get_functiondef, in this order.
const (
	beCancelLockSQL = `SELECT r.approved_at IS NOT NULL
	  FROM public.business_deletion_requests AS r
	 WHERE r.id = $1 AND r.tenant_id = $2 AND r.cancelled_at IS NULL AND r.completed_at IS NULL FOR UPDATE`
	beCancelWriteSQL  = `UPDATE public.business_deletion_requests AS r SET cancelled_at = clock_timestamp() WHERE r.id = $1 AND r.tenant_id = $2`
	beCancelTenantSQL = `SELECT t.id
	  FROM public.tenants AS t WHERE t.id = $1 AND t.suspension_reason = 'customer_request' FOR NO KEY UPDATE`
)

// beCancelClauses are the imitation's clauses as the live body spells them (in the request's two statements $1 is the
// request and $2 the business; in the business row's, $1 is the business), in the body's order.
var beCancelClauses = []struct{ imitation, live string }{
	{beCancelLockSQL, `FROM public.business_deletion_requests AS r WHERE r.id = p_request_id AND r.tenant_id = p_tenant_id AND r.cancelled_at IS NULL AND r.completed_at IS NULL FOR UPDATE`},
	{beCancelWriteSQL, `UPDATE public.business_deletion_requests AS r SET cancelled_at =`},
	{beCancelWriteSQL, `WHERE r.id = p_request_id AND r.tenant_id = p_tenant_id`},
	{beCancelTenantSQL, `FROM public.tenants AS t WHERE t.id = p_tenant_id AND t.suspension_reason = 'customer_request' FOR NO KEY UPDATE`},
}

// beCancelFirstHalf is the imitation's first two statements, on the operator's side of the race: the request FOR
// UPDATE where it is neither cancelled nor completed, then cancelled_at. found reports whether the row was still open.
func beCancelFirstHalf(ctx context.Context, tx pgx.Tx, tenant, request uuid.UUID) (found bool, err error) {
	var approved bool
	err = tx.QueryRow(ctx, beCancelLockSQL, request, tenant).Scan(&approved)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	_, err = tx.Exec(ctx, beCancelWriteSQL, request, tenant)
	return true, err
}

// beCancelSecondHalf is the rest of it: the business row FOR NO KEY UPDATE when the suspension is the customer's.
func beCancelSecondHalf(ctx context.Context, tx pgx.Tx, tenant uuid.UUID) error {
	_, err := tx.Exec(ctx, beCancelTenantSQL, tenant)
	return err
}

// beSQLWords drops -- comments and collapses whitespace.
func beSQLWords(sql string) string {
	var lines []string
	for _, l := range strings.Split(sql, "\n") {
		if i := strings.Index(l, "--"); i >= 0 {
			l = l[:i]
		}
		lines = append(lines, l)
	}
	return strings.Join(strings.Fields(strings.Join(lines, " ")), " ")
}

// beCancelFindings: every clause the imitation does not carry, or the live body does not carry in order.
func beCancelFindings(live string) []string {
	var out []string
	body, at := beSQLWords(live), 0
	for _, c := range beCancelClauses {
		mine := strings.NewReplacer("p_request_id", "$1", "p_tenant_id", "$2").Replace(c.live)
		if c.imitation == beCancelTenantSQL {
			mine = strings.ReplaceAll(c.live, "p_tenant_id", "$1")
		}
		if !strings.Contains(beSQLWords(c.imitation), mine) {
			out = append(out, "the imitation does not carry "+mine)
		}
		i := strings.Index(body[at:], c.live)
		if i < 0 {
			out = append(out, "op_cancel_business_deletion does not carry, after the clause before, "+c.live)
			continue
		}
		at += i + len(c.live)
	}
	return out
}

// TestBusinessEraserDB_TheCancellationImitationIsOpCancelsBody: the race tests' cancellation is the live function's --
// each clause of the imitation is in pg_get_functiondef('op_cancel_business_deletion'), in the imitation's order (the
// request's lock, its cancelled_at, then the business row). CONTROL: a body with the business row locked first is named.
func TestBusinessEraserDB_TheCancellationImitationIsOpCancelsBody(t *testing.T) {
	f := newStaffFixture(t)
	c := f.moveOwnerConn(t)
	t.Cleanup(func() { _ = c.Close(context.Background()) })
	var live string
	if err := c.QueryRow(context.Background(), `SELECT pg_get_functiondef('public.op_cancel_business_deletion(text, uuid, uuid)'::regprocedure)`).Scan(&live); err != nil {
		t.Fatal(err)
	}
	for _, f := range beCancelFindings(live) {
		t.Error(f)
	}
	lock := strings.Index(live, "FROM public.business_deletion_requests")
	tenant := strings.Index(live, "FROM public.tenants")
	if lock < 0 || tenant < 0 {
		t.Fatal("PREMISE: the live body's two locks are not found")
	}
	swapped := live[:lock] + "FROM public.tenants AS t WHERE t.id = p_tenant_id AND t.suspension_reason = 'customer_request' FOR NO KEY UPDATE; " + live[lock:tenant]
	if len(beCancelFindings(swapped)) == 0 {
		t.Error("CONTROL: a body locking the business row first is not named")
	}
}

// TestBusinessEraserDB_TheEraserAndACancellationOneWins (constraint 2's cancellation race, [H61-n]'s op_cancel variant):
// on two connections, the operator's cancellation (its statements, in its order) and the eraser on the pool -- exactly
// one wins, and the loser changes nothing. (a) The cancellation commits first: the eraser waits on its lock of the
// request, then answers ErrNoOpenErasure with nothing written (the person and the owner's row as they were, no
// completion). (b) The eraser holds the request first (right after MarkErasureSource): the cancellation waits, then
// finds the request completed and writes nothing. (c) The cancellation arrives in the middle of the erasure (the
// employees and a membership row erased, the rest not): it waits on the one transaction's lock, the erasure completes
// whole, and the cancellation finds nothing to cancel.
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
			once.Do(func() { close(locked); <-release })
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
			t.Fatal("the eraser's transaction did not take the request")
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
	t.Run("a cancellation in the middle of the erasure", func(t *testing.T) {
		f := newStaffFixture(t)
		setup, connA, watcher := f.moveOwnerConn(t), f.moveOwnerConn(t), f.moveOwnerConn(t)
		for _, c := range []*pgx.Conn{setup, connA, watcher} {
			t.Cleanup(func() { _ = c.Close(context.Background()) })
		}
		request := esCommittedRequest(t, ctx, f, setup)
		t.Cleanup(func() { beCloseOpenRequests(t, setup, f.tenantID) })
		e := beDBEraser(t, f, f.data, &bytes.Buffer{})
		erased, release := make(chan struct{}), make(chan struct{})
		var once sync.Once
		e.hooks.memberErased = func(context.Context, pgx.Tx, uuid.UUID) error {
			once.Do(func() { close(erased); <-release })
			return nil
		}
		type result struct {
			out BusinessErasure
			err error
		}
		done := make(chan result, 1)
		go func() {
			out, err := e.Erase(ctx, f.tenantID, request)
			done <- result{out, err}
		}()
		select {
		case <-erased:
		case <-time.After(15 * time.Second):
			close(release)
			t.Fatal("the eraser erased no membership row")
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
			t.Fatal("the cancellation did not wait on the erasure's lock of the request")
		}
		r := <-done
		if r.err != nil || r.out.Transactions != 1 {
			t.Fatalf("the eraser: %v, %d committed -- want the completion", r.err, r.out.Transactions)
		}
		h := <-cancelled
		if h.err != nil || h.found {
			t.Fatalf("the cancellation after the erasure: found=%v, %v -- want the request gone from its predicate", h.found, h.err)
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

// TestBusinessEraserDB_TwoPodsOnOneNoticeCompleteOnce [H61-h]: two erasers (two pods handed the same pair) on the pool
// -- the second waits on the first's lock of the request, then answers ErrNoOpenErasure and writes nothing: exactly one
// completion and one tenant.deletion_completed row.
func TestBusinessEraserDB_TwoPodsOnOneNoticeCompleteOnce(t *testing.T) {
	ctx := context.Background()
	f := newStaffFixture(t)
	setup, watcher := f.moveOwnerConn(t), f.moveOwnerConn(t)
	for _, c := range []*pgx.Conn{setup, watcher} {
		t.Cleanup(func() { _ = c.Close(context.Background()) })
	}
	request := esCommittedRequest(t, ctx, f, setup)
	t.Cleanup(func() { beCloseOpenRequests(t, setup, f.tenantID) })
	first, second := beDBEraser(t, f, f.data, &bytes.Buffer{}), beDBEraser(t, f, f.data, &bytes.Buffer{})
	locked, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	first.hooks.locked = func(context.Context, pgx.Tx) error {
		once.Do(func() { close(locked); <-release })
		return nil
	}
	type result struct {
		out BusinessErasure
		err error
	}
	a, b := make(chan result, 1), make(chan result, 1)
	go func() { out, err := first.Erase(ctx, f.tenantID, request); a <- result{out, err} }()
	select {
	case <-locked:
	case <-time.After(15 * time.Second):
		close(release)
		t.Fatal("the first pod did not take the request")
	}
	go func() { out, err := second.Erase(ctx, f.tenantID, request); b <- result{out, err} }()
	waited := beWaitForLock(t, watcher, "open_request")
	close(release)
	if !waited {
		t.Fatal("the second pod did not wait on the first's lock of the request")
	}
	ra, rb := <-a, <-b
	if ra.err != nil || ra.out.Transactions != 1 {
		t.Errorf("the first pod: %v, %d committed -- want the completion", ra.err, ra.out.Transactions)
	}
	if !errors.Is(rb.err, ErrNoOpenErasure) || rb.out.Transactions != 0 || rb.out.Members != 0 {
		t.Errorf("the second pod: %v, %+v -- want ErrNoOpenErasure and nothing", rb.err, rb.out)
	}
	if n := f.countRows(t, f.tenantID, `SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND action = $2 AND target = $3`,
		f.tenantID, ActionTenantDeletionCompleted, request.String()); n != 1 {
		t.Errorf("%d completion rows, want 1", n)
	}
}
