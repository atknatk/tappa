package db

// anonymisecosts_test.go -- Q13 step S6's two confirmation-page reads on real Postgres (security delta MEDIUM-1,
// MEDIUM-2, LOW-2, LOW-5), read as tappa_app in the business's own context:
//   - GetTenantEverConnected: each of its five arms (a revoked API key, a revoked OAuth grant, an inactive webhook
//     endpoint, the RMS mark as it is, the RMS mark's trail row) turns it true alone, and none of them is false; another business's rows are
//     invisible (RLS) even when the statement is asked about that business;
//   - GetPersonAnonymiseCosts: at_partner_sites is true exactly when a record of the person names a partner's site,
//     in_feed exactly when an event of theirs in the business's own feed carries a reference or a staff code; another
//     person's rows do not count, and another business's are invisible.
// The rows are the shapes the product leaves, written as the owner with the triggers and keys set aside
// (session_replication_role): the reads are under test, not the writers.

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/store"
)

// acReplica runs the statement as the owner with the triggers and the foreign keys set aside.
func acReplica(t *testing.T, ctx context.Context, sp pgx.Tx, sql string, args ...any) {
	t.Helper()
	aiExec(t, ctx, sp, `SET LOCAL session_replication_role = replica`)
	aiExec(t, ctx, sp, sql, args...)
	aiExec(t, ctx, sp, `SET LOCAL session_replication_role = origin`)
}

// acConnectedArms are GetTenantEverConnected's five arms, each a row that turns it true for tenant.
func acConnectedArms(t *testing.T) []struct {
	name string
	sql  string
	args func(tenant uuid.UUID) []any
} {
	t.Helper()
	return []struct {
		name string
		sql  string
		args func(tenant uuid.UUID) []any
	}{
		{"a revoked API key", `INSERT INTO api_keys (tenant_id, name, token_hash, prefix_hint, created_by, revoked_at)
		                VALUES ($1, 'q13 key', $2, 'tt_live_AbCd', $3, now())`,
			func(tenant uuid.UUID) []any { return []any{tenant, randHash(t), uuid.New()} }},
		// Revoked the way the owner's Disconnect revokes (DisconnectOAuthGrant): the moment, the reason
		// 'owner' and the membership, since 00104's CHECK wants the moment and the reason together.
		{"a revoked OAuth grant", `INSERT INTO oauth_grants (tenant_id, client_id, scopes, created_by,
		                                       revoked_at, revoked_reason, revoked_by)
		                   VALUES ($1, $2, '{timesheets:read}', $3, now(), 'owner', $3)`,
			func(tenant uuid.UUID) []any { return []any{tenant, uuid.New(), uuid.New()} }},
		{"an inactive webhook endpoint", `INSERT INTO webhook_endpoints (tenant_id, url, signing_key_sealed, active)
		                       VALUES ($1, 'https://hooks.example.test/tappa', '\x00'::bytea, false)`,
			func(tenant uuid.UUID) []any { return []any{tenant} }},
		{"the RMS mark as it is", `UPDATE tenants SET rms_connected_at = now() WHERE id = $1`,
			func(tenant uuid.UUID) []any { return []any{tenant} }},
		{"the RMS mark's trail row (the mark since cleared)", `INSERT INTO audit_log (tenant_id, action, target, detail)
		                       VALUES ($1, 'tenant.rms_connected_set', 'q13-anonymise-costs', '{"actor_kind": "operator"}'::jsonb)`,
			func(tenant uuid.UUID) []any { return []any{tenant} }},
	}
}

// acEverConnected asks GetTenantEverConnected about asked, as tappa_app in the business in's context.
func acEverConnected(t *testing.T, ctx context.Context, sp pgx.Tx, in, asked uuid.UUID) bool {
	t.Helper()
	var got bool
	if err := mlApp(t, ctx, sp, in, mlMark{}, func(app pgx.Tx) error {
		var err error
		got, err = store.New(app).GetTenantEverConnected(ctx, asked)
		return err
	}); err != nil {
		t.Fatalf("GetTenantEverConnected: %v", err)
	}
	return got
}

// acCosts asks GetPersonAnonymiseCosts about (tenant, person), as tappa_app in the business in's context.
func acCosts(t *testing.T, ctx context.Context, sp pgx.Tx, in, tenant, person uuid.UUID) store.GetPersonAnonymiseCostsRow {
	t.Helper()
	var got store.GetPersonAnonymiseCostsRow
	if err := mlApp(t, ctx, sp, in, mlMark{}, func(app pgx.Tx) error {
		var err error
		got, err = store.New(app).GetPersonAnonymiseCosts(ctx, store.GetPersonAnonymiseCostsParams{TenantID: tenant, EmployeeID: person})
		return err
	}); err != nil {
		t.Fatalf("GetPersonAnonymiseCosts: %v", err)
	}
	return got
}

// TestAnonymiseCosts_EverConnectedReadsEachArm: a business with none of the five is not connected (CONTROL); each arm
// alone makes it so; in another business's context the same question about it is false (RLS), and that business's
// own answer is unchanged.
func TestAnonymiseCosts_EverConnectedReadsEachArm(t *testing.T) {
	ctx, tx := opTx(t)
	other, _, _ := sfStandalone(t, ctx, tx)
	for _, arm := range acConnectedArms(t) {
		t.Run(arm.name, func(t *testing.T) {
			aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
				tenant, _, _ := sfStandalone(t, ctx, sp)
				if acEverConnected(t, ctx, sp, tenant, tenant) {
					t.Fatal("CONTROL: a business with no connected system answered connected")
				}
				acReplica(t, ctx, sp, arm.sql, arm.args(tenant)...)
				if !acEverConnected(t, ctx, sp, tenant, tenant) {
					t.Errorf("%s did not make the business connected", arm.name)
				}
				if acEverConnected(t, ctx, sp, other, tenant) {
					t.Errorf("%s: another business's context sees it (RLS)", arm.name)
				}
				if acEverConnected(t, ctx, sp, other, other) {
					t.Errorf("%s: it turned another business connected", arm.name)
				}
			})
		})
	}
}

// TestAnonymiseCosts_ThePersonsOwnRecords: at_partner_sites and in_feed are false for a person with neither
// (CONTROL), each true exactly for its own row of the person -- a site record; a feed event with a reference, with a
// staff code -- and a feed event with neither is not counted; another person's rows do not count for this one, and in
// another business's context both are false (RLS).
func TestAnonymiseCosts_ThePersonsOwnRecords(t *testing.T) {
	ctx, tx := opTx(t)
	other, _, _ := sfStandalone(t, ctx, tx)
	site := `INSERT INTO transactions (tenant_id, employee_id, occurred_at, verdict, channel, type, sun_valid, ctr,
	                                  site_tenant_id, site_location_id, site_tag_uid)
	         VALUES ($1, $2, now(), 'ok', 'nfc', 'in', true, 100, $3, $4, '04A1B2C3D4E5F6')`
	local := `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type)
	          VALUES ($1, $2, $3, now(), 'ok', 'qr', 'in')`
	event := `INSERT INTO punch_events (tenant_id, seq, punch_id, punch_tenant_id, roles, punch_time, recorded_at, channel,
	                                    direction, employee_id, employee_ref, employee_code)
	          VALUES ($1, $5, $2, $1, '{employer}', now(), now(), 'qr', 'in', $3, $4, $6)`
	type want struct{ sites, feed bool }
	for _, c := range []struct {
		name string
		rows func(sp pgx.Tx, tenant, person, venue uuid.UUID)
		want want
	}{
		{"CONTROL: a local record and an event with neither identifier", func(sp pgx.Tx, tenant, person, venue uuid.UUID) {
			acReplica(t, ctx, sp, local, tenant, person, venue)
			acReplica(t, ctx, sp, event, tenant, uuid.New(), person, nil, 1, nil)
		}, want{false, false}},
		{"a record at a partner's site", func(sp pgx.Tx, tenant, person, _ uuid.UUID) {
			acReplica(t, ctx, sp, site, tenant, person, other, uuid.New())
		}, want{true, false}},
		{"a feed event with the reference", func(sp pgx.Tx, tenant, person, _ uuid.UUID) {
			acReplica(t, ctx, sp, event, tenant, uuid.New(), person, "HR-77", 1, nil)
		}, want{false, true}},
		{"a feed event with the staff code", func(sp pgx.Tx, tenant, person, _ uuid.UUID) {
			acReplica(t, ctx, sp, event, tenant, uuid.New(), person, nil, 1, "E-0042")
		}, want{false, true}},
		{"another person's site record and coded event", func(sp pgx.Tx, tenant, _, venue uuid.UUID) {
			someone := mlEmployee(t, ctx, sp, tenant, venue)
			acReplica(t, ctx, sp, site, tenant, someone, other, uuid.New())
			acReplica(t, ctx, sp, event, tenant, uuid.New(), someone, "HR-78", 1, "E-0043")
		}, want{false, false}},
	} {
		t.Run(c.name, func(t *testing.T) {
			aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
				tenant, person, _ := sfStandalone(t, ctx, sp)
				var venue uuid.UUID
				if err := sp.QueryRow(ctx, `SELECT location_id FROM employees WHERE id = $1`, person).Scan(&venue); err != nil {
					t.Fatalf("PREMISE: the person's venue: %v", err)
				}
				c.rows(sp, tenant, person, venue)
				got := acCosts(t, ctx, sp, tenant, tenant, person)
				if got.AtPartnerSites != c.want.sites || got.InFeed != c.want.feed {
					t.Errorf("answered sites %v, feed %v; want %v, %v", got.AtPartnerSites, got.InFeed, c.want.sites, c.want.feed)
				}
				if rls := acCosts(t, ctx, sp, other, tenant, person); rls.AtPartnerSites || rls.InFeed {
					t.Errorf("another business's context sees the person's rows (RLS): %+v", rls)
				}
			})
		})
	}
}
