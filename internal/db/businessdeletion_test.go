package db

// businessdeletion_test.go -- migration 00185 (M16-55, ADR 0051 §2.9.4, §2.9.6): the business deletion
// request table, its one-way state, and the operator's four functions. Every test runs inside opTx (the
// owner's REPEATABLE READ transaction, rolled back) -- no tenant, request or operator row is committed --
// except the read's, whose ticket must come from a COMMITTED transaction (opLiveFixture; the read itself
// and its fixtures are rolled back).

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const (
	approveRefusal  = "op_approve_business_deletion: approval refused"
	cancelRefusal   = "op_cancel_business_deletion: cancellation refused"
	renotifyRefusal = "op_renotify_business_deletion: renotification refused"
	bdReadRefusal   = "op_read_deletion_requests: read refused"
	bdAddress       = "owner-bd@example.test"

	// businessDeletionFile is M16-55's migration: written 2026-11-30 as 00121, renumbered 00185 by Q13-S2 and rebuilt
	// on 00167's operator bodies and kind set.
	businessDeletionFile = "00185_create_business_deletion_requests.sql"

	// businessDeletionSetAsideSQL is what a walk over 00185's Down runs first, inside its transaction (the table is
	// held: downTables names it): the Down refuses over an open or completed request, rows other packages' tests commit.
	// The rollback gives every row back.
	businessDeletionSetAsideSQL = `DELETE FROM public.business_deletion_requests`
)

// bdFixture is one business with an owner and (optionally) a suspension, inside the test's transaction.
type bdFixture struct {
	tenant, owner uuid.UUID
}

func bdNewBusiness(t *testing.T, ctx context.Context, tx pgx.Tx, at, reason string) bdFixture {
	t.Helper()
	f := opSuspTenant(t, ctx, tx, "bd "+opToken(t), at, reason)
	b := bdFixture{tenant: f.id, owner: uuid.New()}
	if _, err := tx.Exec(ctx, `INSERT INTO public.admin_users (id, tenant_id, full_name, email, password_hash, role, status)
	                           VALUES ($1, $2, 'Bd Owner', $3, $4, 'owner', 'active')`,
		b.owner, b.tenant, "bd-"+b.owner.String()[:8]+"@example.test", opFakeDigest("b")); err != nil {
		t.Fatalf("insert the owner: %v", err)
	}
	return b
}

// bdRequest inserts an open request as the owner role (the trigger stamps requested_at).
func bdRequest(t *testing.T, ctx context.Context, tx pgx.Tx, b bdFixture) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := tx.QueryRow(ctx, `INSERT INTO public.business_deletion_requests (tenant_id, requested_by, confirm_to)
	                              VALUES ($1, $2, $3) RETURNING id`, b.tenant, b.owner, bdAddress).Scan(&id); err != nil {
		t.Fatalf("insert the request: %v", err)
	}
	return id
}

// bdState is a request's row as the owner reads it.
type bdState struct {
	approved, completed, cancelled bool
	confirmTo                      *string
}

func bdStateOf(t *testing.T, ctx context.Context, tx pgx.Tx, id uuid.UUID) bdState {
	t.Helper()
	var s bdState
	if err := tx.QueryRow(ctx, `SELECT approved_at IS NOT NULL, completed_at IS NOT NULL, cancelled_at IS NOT NULL, confirm_to::text
	                              FROM public.business_deletion_requests WHERE id = $1`, id).Scan(&s.approved, &s.completed, &s.cancelled, &s.confirmTo); err != nil {
		t.Fatalf("read the request: %v", err)
	}
	return s
}

func bdSuspension(t *testing.T, ctx context.Context, tx pgx.Tx, tenant uuid.UUID) (bool, string) {
	t.Helper()
	var at *time.Time
	var reason *string
	if err := tx.QueryRow(ctx, `SELECT suspended_at, suspension_reason FROM public.tenants WHERE id = $1`, tenant).Scan(&at, &reason); err != nil {
		t.Fatal(err)
	}
	if reason == nil {
		return at != nil, ""
	}
	return at != nil, *reason
}

func bdOperatorRows(t *testing.T, ctx context.Context, tx pgx.Tx, session uuid.UUID, kind string, tenant *uuid.UUID) int64 {
	t.Helper()
	if tenant == nil {
		return opInt(t, ctx, tx, `SELECT count(*) FROM operator_audit_log WHERE session_id = $1 AND kind = $2`, session, kind)
	}
	return opInt(t, ctx, tx, `SELECT count(*) FROM operator_audit_log WHERE session_id = $1 AND kind = $2 AND target_tenant_id = $3
	                           AND target_admin_id IS NULL AND target_scope IS NULL AND detail = '{}'::jsonb`, session, kind, *tenant)
}

// bdAsApp runs fn as tappa_app in the tenant's context, inside a savepoint.
func bdAsApp(t *testing.T, ctx context.Context, tx pgx.Tx, tenant uuid.UUID, fn func(pgx.Tx) error) error {
	t.Helper()
	return opAs(t, ctx, tx, "tappa_app", func(sp pgx.Tx) error {
		if _, err := sp.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true)`, tenant.String()); err != nil {
			return err
		}
		return fn(sp)
	})
}

// TestBusinessDeletion_TheStateIsOneWay [H55-d]: tappa_app cannot write approved_at or cancelled_at
// (42501, the column grant); a stamp is written once and never changes; completed_at after cancelled_at
// is refused, and so is a completion of a request never approved; an INSERT naming a stamp is refused;
// confirm_to is only ever cleared, and a cancellation clears it. MUTATION: with the UPDATE trigger dropped
// (in a savepoint) the second approval and the late completion go through -- the trigger is what refuses.
func TestBusinessDeletion_TheStateIsOneWay(t *testing.T) {
	ctx, tx := opTx(t)
	b := bdNewBusiness(t, ctx, tx, "", "")
	if err := bdAsApp(t, ctx, tx, b.tenant, func(sp pgx.Tx) error {
		_, err := sp.Exec(ctx, `INSERT INTO business_deletion_requests (tenant_id, requested_by, confirm_to) VALUES ($1, $2, $3)`,
			b.tenant, b.owner, bdAddress)
		return err
	}); err != nil {
		t.Fatalf("tappa_app's request: %v", err)
	}
	var id uuid.UUID
	if err := tx.QueryRow(ctx, `SELECT id FROM business_deletion_requests WHERE tenant_id = $1`, b.tenant).Scan(&id); err != nil {
		t.Fatal(err)
	}
	for _, col := range []string{"approved_at", "cancelled_at"} {
		opWant(t, bdAsApp(t, ctx, tx, b.tenant, func(sp pgx.Tx) error {
			_, err := sp.Exec(ctx, `UPDATE business_deletion_requests SET `+col+` = clock_timestamp() WHERE id = $1 AND tenant_id = $2`, id, b.tenant)
			return err
		}), "42501", "tappa_app writing "+col)
	}
	opWant(t, bdAsApp(t, ctx, tx, b.tenant, func(sp pgx.Tx) error {
		_, err := sp.Exec(ctx, `UPDATE business_deletion_requests SET completed_at = clock_timestamp() WHERE id = $1 AND tenant_id = $2`, id, b.tenant)
		return err
	}), "23001", "a completion of a request never approved")
	opWant(t, opTry(t, ctx, tx, `UPDATE business_deletion_requests SET confirm_to = 'other@example.test' WHERE id = $1`, id),
		"23001", "confirm_to rewritten")
	opWant(t, opTry(t, ctx, tx, `INSERT INTO business_deletion_requests (tenant_id, requested_by, approved_at) VALUES ($1, $2, now())`,
		b.tenant, b.owner), "23001", "an INSERT naming approved_at")
	opWant(t, opTry(t, ctx, tx, `INSERT INTO business_deletion_requests (tenant_id, requested_by, completed_at) VALUES ($1, $2, now())`,
		b.tenant, b.owner), "23001", "an INSERT naming completed_at")

	if err := opTry(t, ctx, tx, `UPDATE business_deletion_requests SET approved_at = clock_timestamp() WHERE id = $1`, id); err != nil {
		t.Fatalf("the approval: %v", err)
	}
	opWant(t, opTry(t, ctx, tx, `UPDATE business_deletion_requests SET approved_at = clock_timestamp() + interval '1 day' WHERE id = $1`, id),
		"23001", "a second approval")
	if err := opTry(t, ctx, tx, `UPDATE business_deletion_requests SET cancelled_at = clock_timestamp() WHERE id = $1`, id); err != nil {
		t.Fatalf("the cancellation: %v", err)
	}
	if s := bdStateOf(t, ctx, tx, id); s.confirmTo != nil {
		t.Errorf("the cancellation left confirm_to %q; the trigger clears it", *s.confirmTo)
	}
	opWant(t, opTry(t, ctx, tx, `UPDATE business_deletion_requests SET completed_at = clock_timestamp() WHERE id = $1`, id),
		"23001", "a completion after the cancellation")
	opWant(t, opTry(t, ctx, tx, `UPDATE business_deletion_requests SET cancelled_at = clock_timestamp() + interval '1 day' WHERE id = $1`, id),
		"23001", "a second cancellation")

	// MUTATION: the trigger dropped, the late completion goes through (the CHECKs alone hold only a row's
	// shape -- here business_deletion_requests_one_end refuses, so use the second approval instead).
	sp, err := tx.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sp.Exec(ctx, `DROP TRIGGER business_deletion_requests_state_one_way ON business_deletion_requests`); err != nil {
		t.Fatal(err)
	}
	if _, err := sp.Exec(ctx, `UPDATE business_deletion_requests SET approved_at = clock_timestamp() + interval '1 day' WHERE id = $1`, id); err != nil {
		t.Errorf("MUTATION: without the trigger the second approval still failed (%v): something else is refusing it", err)
	}
	if err := sp.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
}

// TestBusinessDeletion_RLSHidesAnotherBusinessesRequest [H55-e]: A's connection, with no filter of its
// own, sees A's request and not B's.
func TestBusinessDeletion_RLSHidesAnotherBusinessesRequest(t *testing.T) {
	ctx, tx := opTx(t)
	a, b := bdNewBusiness(t, ctx, tx, "", ""), bdNewBusiness(t, ctx, tx, "", "")
	ra, rb := bdRequest(t, ctx, tx, a), bdRequest(t, ctx, tx, b)
	var seen []uuid.UUID
	if err := bdAsApp(t, ctx, tx, a.tenant, func(sp pgx.Tx) error {
		rows, err := sp.Query(ctx, `SELECT id FROM business_deletion_requests`) // no WHERE: RLS alone
		if err != nil {
			return err
		}
		seen, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if len(seen) != 1 || seen[0] != ra {
		t.Errorf("A's connection sees %v, want exactly A's request %s (B's is %s)", seen, ra, rb)
	}
}

// TestBusinessDeletion_TheReadNeedsATicket [H55-f]: without a committed ticket the read is 28000 and writes
// nothing.
func TestBusinessDeletion_TheReadNeedsATicket(t *testing.T) {
	ctx, tx := opTx(t)
	a := opNewActive(t, ctx, tx)
	hash, session := opNewSession(t, ctx, tx, a.id, true)
	opWantClean(t, opExecAs(t, ctx, tx, "tappa_operator", readDeletionRequestsSQL, hash, opRandHex(t)), sqlstateInvalidAuthorization,
		bdReadRefusal, "a read without a ticket", hash)
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM operator_audit_log WHERE session_id = $1`, session); n != 0 {
		t.Errorf("a refused read wrote %d operator row(s)", n)
	}
}

// TestBusinessDeletion_ACommittedTicketReadsTheListWithoutTheAddress [H55-f, H55-p]: the live half -- the
// ticket from a committed transaction (opLiveFixture holds the operator-tables lock SHARED, so it cannot run
// inside opTx); the read and its fixtures are rolled back.
func TestBusinessDeletion_ACommittedTicketReadsTheListWithoutTheAddress(t *testing.T) {
	lctx, live := opLiveFixture(t)
	c := live.connect(t, lctx)
	begin := asOperatorTx(t, lctx, c)
	var ticket string
	if err := begin.QueryRow(lctx, beginOperatorReadSQL, live.hash, deletionRequestsReadKind, []byte(`{}`)).Scan(&ticket); err != nil {
		t.Fatalf("op_begin_read: %v", err)
	}
	if err := begin.Commit(lctx); err != nil {
		t.Fatal(err)
	}
	read, err := c.BeginTx(lctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = read.Rollback(context.Background()) }()
	b := bdNewBusiness(t, lctx, read, "", "")
	id := bdRequest(t, lctx, read, b)
	// [review F7] 205 COMPLETED requests whose confirmation is pending, all OLDER than the open one -- more than
	// the read's 200: the open request must still be returned (open first, the cap drops only closed rows).
	// The birth trigger stamps requested_at with now(), so it is set aside inside this rolled-back
	// transaction to date the closed rows back.
	old := bdNewBusiness(t, lctx, read, "", "")
	for _, s := range []string{
		`ALTER TABLE business_deletion_requests DISABLE TRIGGER business_deletion_requests_born_open`,
		// Born completed (the birth trigger is off): never two OPEN rows for one business.
		`INSERT INTO business_deletion_requests (tenant_id, requested_by, requested_at, approved_at, completed_at, confirm_to)
		 SELECT $1, $2, x.at, x.at + interval '1 minute', x.at + interval '2 minutes', 'old@example.test'
		   FROM (SELECT now() - (g || ' minutes')::interval - interval '1 day' AS at FROM generate_series(1, 205) AS g) AS x`,
		`ALTER TABLE business_deletion_requests ENABLE TRIGGER business_deletion_requests_born_open`,
	} {
		var args []any
		if strings.Contains(s, "$2") {
			args = []any{old.tenant, old.owner}
		}
		if _, err := read.Exec(lctx, s, args...); err != nil {
			t.Fatalf("the closed rows: %v", err)
		}
	}
	if _, err := read.Exec(lctx, `SET LOCAL SESSION AUTHORIZATION tappa_operator`); err != nil {
		t.Fatal(err)
	}
	rows, err := read.Query(lctx, `SELECT to_jsonb(r) FROM public.op_read_deletion_requests($1, $2) AS r`, live.hash, ticket)
	if err != nil {
		t.Fatalf("the read: %v", err)
	}
	docs, err := pgx.CollectRows(rows, pgx.RowTo[json.RawMessage])
	if err != nil {
		t.Fatalf("the read: %v", err)
	}
	found := false
	for _, d := range docs {
		if strings.Contains(string(d), bdAddress) || strings.Contains(string(d), "confirm_to") {
			t.Errorf("a row of the read carries the address or its column: %s", d)
		}
		var r struct {
			ID      uuid.UUID `json:"id"`
			Pending bool      `json:"confirm_pending"`
			Days    *int      `json:"days_left"`
		}
		if err := json.Unmarshal(d, &r); err != nil {
			t.Fatal(err)
		}
		if r.ID == id {
			found = true
			if !r.Pending || r.Days == nil || *r.Days != 30 {
				t.Errorf("the open request reads confirm_pending=%v days_left=%v, want true and 30", r.Pending, r.Days)
			}
		}
	}
	if !found {
		t.Errorf("the read did not return the open request (%d rows): an open request fell off the cap", len(docs))
	}
	if len(docs) != 200 {
		t.Errorf("the read returned %d rows, want the cap of 200 (PREMISE: more than 200 rows qualify)", len(docs))
	}
	if _, err := read.Exec(lctx, `SET LOCAL SESSION AUTHORIZATION DEFAULT`); err != nil {
		t.Fatal(err)
	}
	if n := opInt(t, lctx, read, `SELECT count(*) FROM operator_audit_log WHERE session_id = $1 AND kind = 'business_deletion_read'
	                                AND target_tenant_id IS NULL AND target_scope IS NULL AND detail = '{}'::jsonb`, live.session); n != 1 {
		t.Errorf("the read wrote %d 'business_deletion_read' row(s) of the empty shape, want 1", n)
	}
	// The ticket is spent: a second read with it is refused.
	if _, err := read.Exec(lctx, `SAVEPOINT again; SET LOCAL SESSION AUTHORIZATION tappa_operator`); err != nil {
		t.Fatal(err)
	}
	if _, err := read.Exec(lctx, readDeletionRequestsSQL, live.hash, ticket); err == nil {
		t.Error("a spent ticket read the list again")
	}
}

// TestBusinessDeletion_ApproveIsVoidAndNamesItsTenantOnEveryCall [H55-m]: an open request is approved and
// the business suspended (customer_request) with its 'tenant.suspended' row; an approved, a cancelled and a
// completed request, an unknown id and another tenant's pair change nothing -- the trigger never raises --
// and every accepted call writes the operator's row naming p_tenant_id. A NULL is 22023.
func TestBusinessDeletion_ApproveIsVoidAndNamesItsTenantOnEveryCall(t *testing.T) {
	ctx, tx := opTx(t)
	a := opNewActive(t, ctx, tx)
	hash, session := opNewSession(t, ctx, tx, a.id, true)
	approve := func(tenant, request any) error {
		return opExecAs(t, ctx, tx, "tappa_operator", approveBusinessDeletionSQL, hash, tenant, request)
	}
	b := bdNewBusiness(t, ctx, tx, "", "")
	id := bdRequest(t, ctx, tx, b)
	if err := approve(b.tenant, id); err != nil {
		t.Fatalf("the approval: %v", err)
	}
	if s := bdStateOf(t, ctx, tx, id); !s.approved || s.cancelled || s.completed {
		t.Errorf("after the approval the request is %+v", s)
	}
	if on, why := bdSuspension(t, ctx, tx, b.tenant); !on || why != "customer_request" {
		t.Errorf("after the approval the business is suspended=%v reason=%q, want customer_request", on, why)
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND action = 'tenant.suspended'
	                            AND detail = '{"actor_kind": "operator", "reason": "customer_request"}'::jsonb`, b.tenant); n != 1 {
		t.Errorf("the approval wrote %d 'tenant.suspended' row(s), want 1", n)
	}
	// Again: nothing changes, the row is written again.
	if err := approve(b.tenant, id); err != nil {
		t.Fatalf("a second approval: %v", err)
	}
	// A cancelled request, a completed one, an unknown id, a pair naming another tenant.
	c := bdNewBusiness(t, ctx, tx, "", "")
	cancelled := bdRequest(t, ctx, tx, c)
	if err := opTry(t, ctx, tx, `UPDATE business_deletion_requests SET cancelled_at = clock_timestamp() WHERE id = $1`, cancelled); err != nil {
		t.Fatal(err)
	}
	d := bdNewBusiness(t, ctx, tx, "", "")
	completed := bdRequest(t, ctx, tx, d)
	for _, col := range []string{"approved_at", "completed_at"} {
		if err := opTry(t, ctx, tx, `UPDATE business_deletion_requests SET `+col+` = clock_timestamp() WHERE id = $1`, completed); err != nil {
			t.Fatal(err)
		}
	}
	e := bdNewBusiness(t, ctx, tx, "", "")
	other := bdRequest(t, ctx, tx, e)
	for _, x := range []struct {
		what            string
		tenant, request uuid.UUID
	}{
		{"a cancelled request", c.tenant, cancelled}, {"a completed request", d.tenant, completed},
		{"an unknown id", e.tenant, uuid.New()}, {"another tenant's request under this tenant", c.tenant, other},
	} {
		if err := approve(x.tenant, x.request); err != nil {
			t.Errorf("%s: %v, want void", x.what, err)
		}
	}
	if s := bdStateOf(t, ctx, tx, other); s.approved {
		t.Error("the approval of a pair naming another tenant approved that tenant's request")
	}
	for _, x := range []struct {
		tenant uuid.UUID
		want   bool
	}{{c.tenant, false}, {d.tenant, false}, {e.tenant, false}} {
		if on, _ := bdSuspension(t, ctx, tx, x.tenant); on != x.want {
			t.Errorf("tenant %s suspended=%v after an approval that should change nothing", x.tenant, on)
		}
	}
	for tenant, want := range map[uuid.UUID]int64{b.tenant: 2, c.tenant: 2, d.tenant: 1, e.tenant: 1} {
		tid := tenant
		if n := bdOperatorRows(t, ctx, tx, session, "business_deletion_approved", &tid); n != want {
			t.Errorf("tenant %s: %d 'business_deletion_approved' row(s), want %d (one per accepted call)", tenant, n, want)
		}
	}
	opWantClean(t, approve(nil, id), sqlstateInvalidParameter, approveRefusal, "a NULL tenant", hash)
	opWantClean(t, approve(b.tenant, nil), sqlstateInvalidParameter, approveRefusal, "a NULL request", hash)
}

// TestBusinessDeletion_ReinstateIsASilentNoOpWhileApproved [H55-m, B6-M1]: while the business has an
// approved, not cancelled request, op_reinstate_tenant is the same void and the suspension stays -- no tenant
// row -- but its operator row is written; once the request is cancelled it reinstates as before.
func TestBusinessDeletion_ReinstateIsASilentNoOpWhileApproved(t *testing.T) {
	ctx, tx := opTx(t)
	a := opNewActive(t, ctx, tx)
	hash, session := opNewSession(t, ctx, tx, a.id, true)
	b := bdNewBusiness(t, ctx, tx, "", "")
	id := bdRequest(t, ctx, tx, b)
	if err := opExecAs(t, ctx, tx, "tappa_operator", approveBusinessDeletionSQL, hash, b.tenant, id); err != nil {
		t.Fatal(err)
	}
	if err := opReinstate(t, ctx, tx, hash, b.tenant); err != nil {
		t.Fatalf("the reinstatement: %v, want void", err)
	}
	if on, why := bdSuspension(t, ctx, tx, b.tenant); !on || why != "customer_request" {
		t.Errorf("an approved deletion's business was reinstated (suspended=%v reason=%q)", on, why)
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND action = 'tenant.reinstated'`, b.tenant); n != 0 {
		t.Errorf("the no-op wrote %d 'tenant.reinstated' row(s)", n)
	}
	tid := b.tenant
	if n := bdOperatorRows(t, ctx, tx, session, "tenant_reinstated", &tid); n != 1 {
		t.Errorf("the no-op wrote %d operator row(s), want 1", n)
	}
	if err := opExecAs(t, ctx, tx, "tappa_operator", cancelBusinessDeletionSQL, hash, b.tenant, id); err != nil {
		t.Fatal(err)
	}
	if on, _ := bdSuspension(t, ctx, tx, b.tenant); on {
		t.Error("the cancellation of the approval left its customer_request suspension")
	}
}

// TestBusinessDeletion_CancelLiftsOnlyTheApprovalsOwnSuspension [H55-n, B6-M3, B7-M2]:
//   - approved, reason still customer_request: the cancellation lifts the suspension, confirm_to NULL;
//   - approved, then suspended again for non_payment: the cancellation leaves the suspension and its reason;
//   - suspended for non_payment BEFORE the approval: the approval keeps both columns, the cancellation too;
//   - a request never approved: cancelled, nothing on tenants.
func TestBusinessDeletion_CancelLiftsOnlyTheApprovalsOwnSuspension(t *testing.T) {
	ctx, tx := opTx(t)
	a := opNewActive(t, ctx, tx)
	hash, session := opNewSession(t, ctx, tx, a.id, true)
	call := func(sql string, b bdFixture, id uuid.UUID) {
		t.Helper()
		if err := opExecAs(t, ctx, tx, "tappa_operator", sql, hash, b.tenant, id); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}

	own := bdNewBusiness(t, ctx, tx, "", "")
	ownID := bdRequest(t, ctx, tx, own)
	call(approveBusinessDeletionSQL, own, ownID)
	call(cancelBusinessDeletionSQL, own, ownID)
	if on, _ := bdSuspension(t, ctx, tx, own.tenant); on {
		t.Error("customer_request: the cancellation did not lift the approval's suspension")
	}
	if s := bdStateOf(t, ctx, tx, ownID); !s.cancelled || s.confirmTo != nil {
		t.Errorf("after the cancellation the request is %+v, want cancelled with confirm_to NULL", s)
	}

	between := bdNewBusiness(t, ctx, tx, "", "")
	betweenID := bdRequest(t, ctx, tx, between)
	call(approveBusinessDeletionSQL, between, betweenID)
	if err := opSuspend(t, ctx, tx, hash, between.tenant, "non_payment"); err != nil {
		t.Fatal(err)
	}
	call(cancelBusinessDeletionSQL, between, betweenID)
	if on, why := bdSuspension(t, ctx, tx, between.tenant); !on || why != "non_payment" {
		t.Errorf("a suspension put on in between: suspended=%v reason=%q after the cancellation, want non_payment kept", on, why)
	}

	before := bdNewBusiness(t, ctx, tx, "2025-04-05 06:07:08.123456+00", "non_payment")
	beforeID := bdRequest(t, ctx, tx, before)
	var at0 time.Time
	if err := tx.QueryRow(ctx, `SELECT suspended_at FROM tenants WHERE id = $1`, before.tenant).Scan(&at0); err != nil {
		t.Fatal(err)
	}
	call(approveBusinessDeletionSQL, before, beforeID)
	var at1 time.Time
	if err := tx.QueryRow(ctx, `SELECT suspended_at FROM tenants WHERE id = $1`, before.tenant).Scan(&at1); err != nil {
		t.Fatal(err)
	}
	if on, why := bdSuspension(t, ctx, tx, before.tenant); !on || why != "non_payment" || !at1.Equal(at0) {
		t.Errorf("suspended before the approval: suspended=%v reason=%q at %v (was %v), want both columns untouched", on, why, at1, at0)
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND action = 'tenant.suspended'`, before.tenant); n != 0 {
		t.Errorf("an approval of a suspended business wrote %d 'tenant.suspended' row(s)", n)
	}
	call(cancelBusinessDeletionSQL, before, beforeID)
	if on, why := bdSuspension(t, ctx, tx, before.tenant); !on || why != "non_payment" {
		t.Errorf("suspended before the approval: suspended=%v reason=%q after the cancellation, want non_payment kept", on, why)
	}

	pending := bdNewBusiness(t, ctx, tx, "", "")
	pendingID := bdRequest(t, ctx, tx, pending)
	call(cancelBusinessDeletionSQL, pending, pendingID)
	if s := bdStateOf(t, ctx, tx, pendingID); !s.cancelled || s.approved {
		t.Errorf("a pending request's cancellation left %+v", s)
	}
	for _, b := range []bdFixture{own, between, before, pending} {
		tid := b.tenant
		if n := bdOperatorRows(t, ctx, tx, session, "business_deletion_cancelled", &tid); n != 1 {
			t.Errorf("tenant %s: %d 'business_deletion_cancelled' row(s), want 1", b.tenant, n)
		}
	}
	// A cancelled request cancelled again, and an unknown id: void, the row all the same.
	call(cancelBusinessDeletionSQL, own, ownID)
	call(cancelBusinessDeletionSQL, own, uuid.New())
	tid := own.tenant
	if n := bdOperatorRows(t, ctx, tx, session, "business_deletion_cancelled", &tid); n != 3 {
		t.Errorf("own: %d cancellation rows after three calls, want 3", n)
	}
	opWantClean(t, opExecAs(t, ctx, tx, "tappa_operator", cancelBusinessDeletionSQL, hash, nil, ownID), sqlstateInvalidParameter,
		cancelRefusal, "a NULL tenant", hash)
}

// bdFullState is a request's whole row, stamps compared as values (a renotify may change none).
type bdFullState struct {
	approved, completed, cancelled *time.Time
	confirmTo                      *string
	attempts                       int16
}

func bdFullStateOf(t *testing.T, ctx context.Context, tx pgx.Tx, id uuid.UUID) bdFullState {
	t.Helper()
	var s bdFullState
	if err := tx.QueryRow(ctx, `SELECT approved_at, completed_at, cancelled_at, confirm_to::text, confirm_attempts
	                              FROM public.business_deletion_requests WHERE id = $1`, id).Scan(&s.approved, &s.completed, &s.cancelled,
		&s.confirmTo, &s.attempts); err != nil {
		t.Fatal(err)
	}
	return s
}

func (a bdFullState) equal(b bdFullState) bool {
	same := func(x, y *time.Time) bool { return (x == nil) == (y == nil) && (x == nil || x.Equal(*y)) }
	sameS := func(x, y *string) bool { return (x == nil) == (y == nil) && (x == nil || *x == *y) }
	return same(a.approved, b.approved) && same(a.completed, b.completed) && same(a.cancelled, b.cancelled) &&
		sameS(a.confirmTo, b.confirmTo) && a.attempts == b.attempts
}

// TestBusinessDeletion_RenotifyWritesItsRowAndNothingElse [H55-o, the database's half; review]: for an OPEN, an
// APPROVED, a COMPLETED and a CANCELLED request and an UNKNOWN id, the call is void, writes exactly one
// 'business_deletion_renotified' row naming the tenant, and leaves every column of every request and the
// tenant's suspension exactly as they were.
func TestBusinessDeletion_RenotifyWritesItsRowAndNothingElse(t *testing.T) {
	ctx, tx := opTx(t)
	a := opNewActive(t, ctx, tx)
	hash, session := opNewSession(t, ctx, tx, a.id, true)
	set := func(id uuid.UUID, cols ...string) {
		t.Helper()
		for _, c := range cols {
			if err := opTry(t, ctx, tx, `UPDATE business_deletion_requests SET `+c+` = clock_timestamp() WHERE id = $1`, id); err != nil {
				t.Fatal(err)
			}
		}
	}
	type kase struct {
		what    string
		b       bdFixture
		request uuid.UUID
		known   bool
	}
	var cases []kase
	for _, c := range []struct {
		what  string
		stamp []string
	}{{"open", nil}, {"approved", []string{"approved_at"}}, {"completed", []string{"approved_at", "completed_at"}},
		{"cancelled", []string{"cancelled_at"}}} {
		b := bdNewBusiness(t, ctx, tx, "", "")
		id := bdRequest(t, ctx, tx, b)
		set(id, c.stamp...)
		cases = append(cases, kase{c.what, b, id, true})
	}
	cases = append(cases, kase{"unknown", bdNewBusiness(t, ctx, tx, "", ""), uuid.New(), false})
	for _, c := range cases {
		var before bdFullState
		if c.known {
			before = bdFullStateOf(t, ctx, tx, c.request)
		}
		on0, why0 := bdSuspension(t, ctx, tx, c.b.tenant)
		if err := opExecAs(t, ctx, tx, "tappa_operator", renotifyBusinessDeletionSQL, hash, c.b.tenant, c.request); err != nil {
			t.Fatalf("%s: renotify: %v", c.what, err)
		}
		if c.known {
			if after := bdFullStateOf(t, ctx, tx, c.request); !after.equal(before) {
				t.Errorf("%s: renotify changed the request: %+v -> %+v", c.what, before, after)
			}
		}
		if on, why := bdSuspension(t, ctx, tx, c.b.tenant); on != on0 || why != why0 {
			t.Errorf("%s: renotify changed the suspension", c.what)
		}
		tid := c.b.tenant
		if n := bdOperatorRows(t, ctx, tx, session, "business_deletion_renotified", &tid); n != 1 {
			t.Errorf("%s: %d 'business_deletion_renotified' row(s), want exactly 1", c.what, n)
		}
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM audit_log WHERE tenant_id = ANY($1)`,
		[]uuid.UUID{cases[0].b.tenant, cases[1].b.tenant, cases[2].b.tenant, cases[3].b.tenant, cases[4].b.tenant}); n != 0 {
		t.Errorf("renotify wrote %d tenant audit row(s)", n)
	}
	opWantClean(t, opExecAs(t, ctx, tx, "tappa_operator", renotifyBusinessDeletionSQL, hash, cases[0].b.tenant, nil), sqlstateInvalidParameter,
		renotifyRefusal, "a NULL request", hash)
}

// TestBusinessDeletion_ReinstateStaysANoOpOnceCompleted [review S3]: after the erasure completed (approved,
// then completed_at), op_reinstate_tenant is still the silent no-op -- the business stays suspended.
func TestBusinessDeletion_ReinstateStaysANoOpOnceCompleted(t *testing.T) {
	ctx, tx := opTx(t)
	a := opNewActive(t, ctx, tx)
	hash, session := opNewSession(t, ctx, tx, a.id, true)
	b := bdNewBusiness(t, ctx, tx, "", "")
	id := bdRequest(t, ctx, tx, b)
	if err := opExecAs(t, ctx, tx, "tappa_operator", approveBusinessDeletionSQL, hash, b.tenant, id); err != nil {
		t.Fatal(err)
	}
	if err := opTry(t, ctx, tx, `UPDATE business_deletion_requests SET completed_at = clock_timestamp() WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if s := bdStateOf(t, ctx, tx, id); !s.completed {
		t.Fatal("PREMISE: the request is not completed")
	}
	if err := opReinstate(t, ctx, tx, hash, b.tenant); err != nil {
		t.Fatalf("the reinstatement: %v, want void", err)
	}
	if on, why := bdSuspension(t, ctx, tx, b.tenant); !on || why != "customer_request" {
		t.Errorf("a completed deletion's business was reinstated (suspended=%v reason=%q)", on, why)
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND action = 'tenant.reinstated'`, b.tenant); n != 0 {
		t.Errorf("the no-op wrote %d 'tenant.reinstated' row(s)", n)
	}
	tid := b.tenant
	if n := bdOperatorRows(t, ctx, tx, session, "tenant_reinstated", &tid); n != 1 {
		t.Errorf("the no-op wrote %d operator row(s), want 1", n)
	}
}

// TestBusinessDeletion_OperatorRolesReachOnlyThisTable [H55-l]: tappa_operator holds nothing on the table;
// tappa_opdefiner holds SELECT and UPDATE (approved_at, cancelled_at) and no INSERT, DELETE or TRUNCATE, and
// nothing on an identity table (the privilege matrix and the identity catalogue tests hold the rest).
func TestBusinessDeletion_OperatorRolesReachOnlyThisTable(t *testing.T) {
	ctx, tx := opTx(t)
	for _, c := range []struct {
		what string
		sql  string
		want bool
	}{
		{"tappa_operator SELECT", `SELECT has_any_column_privilege('tappa_operator', 'public.business_deletion_requests', 'SELECT')`, false},
		{"tappa_operator UPDATE", `SELECT has_any_column_privilege('tappa_operator', 'public.business_deletion_requests', 'UPDATE')`, false},
		{"tappa_opdefiner SELECT", `SELECT has_table_privilege('tappa_opdefiner', 'public.business_deletion_requests', 'SELECT')`, true},
		{"tappa_opdefiner INSERT", `SELECT has_any_column_privilege('tappa_opdefiner', 'public.business_deletion_requests', 'INSERT')`, false},
		{"tappa_opdefiner DELETE", `SELECT has_table_privilege('tappa_opdefiner', 'public.business_deletion_requests', 'DELETE')`, false},
		{"tappa_opdefiner UPDATE confirm_to", `SELECT has_column_privilege('tappa_opdefiner', 'public.business_deletion_requests', 'confirm_to', 'UPDATE')`, false},
		{"tappa_opdefiner UPDATE completed_at", `SELECT has_column_privilege('tappa_opdefiner', 'public.business_deletion_requests', 'completed_at', 'UPDATE')`, false},
		{"tappa_opdefiner UPDATE approved_at", `SELECT has_column_privilege('tappa_opdefiner', 'public.business_deletion_requests', 'approved_at', 'UPDATE')`, true},
		{"tappa_opdefiner UPDATE cancelled_at", `SELECT has_column_privilege('tappa_opdefiner', 'public.business_deletion_requests', 'cancelled_at', 'UPDATE')`, true},
		{"tappa_app DELETE", `SELECT has_table_privilege('tappa_app', 'public.business_deletion_requests', 'DELETE')`, false},
		{"tappa_app UPDATE approved_at", `SELECT has_column_privilege('tappa_app', 'public.business_deletion_requests', 'approved_at', 'UPDATE')`, false},
	} {
		var got bool
		if err := tx.QueryRow(ctx, c.sql).Scan(&got); err != nil {
			t.Fatalf("%s: %v", c.what, err)
		}
		if got != c.want {
			t.Errorf("%s = %v, want %v", c.what, got, c.want)
		}
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM pg_class c
	                            WHERE c.relname IN ('admin_identities', 'admin_identity_resets', 'admin_identity_verifications',
	                                                'admin_signup_claims', 'admin_identity_events')
	                              AND (has_any_column_privilege('tappa_opdefiner', c.oid, 'SELECT')
	                                   OR has_any_column_privilege('tappa_operator', c.oid, 'SELECT'))`); n != 0 {
		t.Errorf("an operator role reaches %d identity table(s)", n)
	}
}

// TestBusinessDeletion_DownGivesBackThePreviousDefinitions [H55-f]: opAtVersion(184) walks 00185's Down:
// the table and the four functions go, op_begin_read and op_read_audit are 00167's Up bodies and
// op_reinstate_tenant 00063's -- byte for byte -- the audit kinds are 00167's thirty-one, the read kinds
// 00107's nine and the tenant-write shape 00063's. The Up takes it again. The Down refuses while an open
// request exists. (Written as 00121's test over 00107's state; Q13-S2 moved the file after 00167.)
func TestBusinessDeletion_DownGivesBackThePreviousDefinitions(t *testing.T) {
	ctx, tx := opTx(t)
	opAtVersion(t, ctx, tx, 184, opKindsAt107...)
	up167, _ := opMigrationSections(t, employmentFile)
	up63, _ := opMigrationSections(t, op00063File)
	for fn, up := range map[string]string{"op_begin_read": up167, "op_read_audit": up167} {
		want, _ := opBodyOf(t, up, "CREATE OR REPLACE FUNCTION", fn)
		var live string
		if err := tx.QueryRow(ctx, `SELECT prosrc FROM pg_proc WHERE proname = $1`, fn).Scan(&live); err != nil {
			t.Fatal(err)
		}
		if live != want {
			t.Errorf("after 00185's Down %s is not 00167's Up body", fn)
		}
	}
	want63, _ := opBodyOf(t, up63, "CREATE FUNCTION", "op_reinstate_tenant")
	var live string
	if err := tx.QueryRow(ctx, `SELECT prosrc FROM pg_proc WHERE proname = 'op_reinstate_tenant'`).Scan(&live); err != nil {
		t.Fatal(err)
	}
	if live != want63 {
		t.Error("after 00185's Down op_reinstate_tenant is not 00063's body")
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM pg_class WHERE relname = 'business_deletion_requests'`) +
		opInt(t, ctx, tx, `SELECT count(*) FROM pg_proc WHERE proname IN ('op_read_deletion_requests', 'op_approve_business_deletion',
		                     'op_cancel_business_deletion', 'op_renotify_business_deletion', 'business_deletion_requests_state_is_one_way')`); n != 0 {
		t.Errorf("after 00185's Down %d of its objects remain", n)
	}
	if def, valid := opConstraint(t, ctx, tx, "operator_audit_log", "operator_audit_log_kind_check"); def != opKindCheckDef(opAuditKinds167) || !valid {
		t.Errorf("after 00185's Down the audit kinds are %s", def)
	}
	if def, _ := opConstraint(t, ctx, tx, "operator_read_tickets", "operator_read_tickets_kind_check"); def != opKindCheckDef(opKindsAt107) {
		t.Errorf("after 00185's Down the read kinds are %s", def)
	}
	if def, _ := opConstraint(t, ctx, tx, "operator_audit_log", opTenantWriteShape); def != opTenantWriteShapeDefOf(opTenantWriteKinds63) {
		t.Errorf("after 00185's Down the tenant-write shape is %s", def)
	}
	up185, down185 := opMigrationSections(t, businessDeletionFile)
	opRunSection(t, ctx, tx, up185, "00185 Up again")
	if def, _ := opConstraint(t, ctx, tx, "operator_audit_log", "operator_audit_log_kind_check"); def != opKindCheckDef(opAuditKinds) {
		t.Errorf("after 00185's Up again the audit kinds are %s", def)
	}
	// The refusal: an open request stops the Down, which changes nothing.
	b := bdNewBusiness(t, ctx, tx, "", "")
	bdRequest(t, ctx, tx, b)
	sp, err := tx.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, derr := sp.Conn().PgConn().Exec(ctx, down185).ReadAll()
	if derr == nil {
		t.Error("00185's Down ran over an open request")
	}
	_ = sp.Rollback(ctx)
}

// TestBusinessDeletion_TheOperatorBodiesAre00167sWithTheirEdits: 00185 replaces op_begin_read and op_read_audit whole,
// and they are 00167's Up bodies with exactly its edits -- the read kind 'deletion_requests' (op_begin_read's kind list
// and its parameter arm, op_read_audit's two scope lists) and the four audit kinds after 00167's last; its Down gives
// 00167's bodies back verbatim; the live bodies are the newest migration's. (Written as 00121 on 00107's bodies; Q13-S2
// rebuilt it on 00167's, and this test holds the rebuild to the same edits.)
func TestBusinessDeletion_TheOperatorBodiesAre00167sWithTheirEdits(t *testing.T) {
	ctx, tx := opTx(t)
	up, down := opMigrationSections(t, businessDeletionFile)
	up167, _ := opMigrationSections(t, employmentFile)
	kinds := func(indent string) string {
		return ", 'business_deletion_read',\n" + indent + "'business_deletion_approved',\n" + indent +
			"'business_deletion_cancelled',\n" + indent + "'business_deletion_renotified'"
	}
	i1, i2 := strings.Repeat(" ", 51), strings.Repeat(" ", 60)
	edits := map[string][][2]string{
		"op_begin_read": {
			{"'holdings', 'oauth_clients') THEN", "'holdings', 'oauth_clients', 'deletion_requests') THEN"},
			{"        v_bound := jsonb_build_object('tenant_id', v_tenant, 'page_number', v_page_number);\n    ELSE\n",
				"        v_bound := jsonb_build_object('tenant_id', v_tenant, 'page_number', v_page_number);\n" +
					"    ELSIF p_kind = 'deletion_requests' THEN\n" +
					"        -- The business deletion requests (00185, written as 00121; ADR 0051 §2.9.6): one short list, no page\n" +
					"        -- and no tenant -- EXACTLY {} (an object with no key), bound as {}.\n" +
					"        IF v_keys IS NOT NULL THEN\n" +
					"            RAISE EXCEPTION 'op_begin_read: read parameters refused'\n" +
					"                USING ERRCODE = 'invalid_parameter_value';\n" +
					"        END IF;\n" +
					"        v_bound := '{}'::jsonb;\n" +
					"    ELSE\n"},
			{i1 + "'oauth_client_scopes_changed') THEN", i1 + "'oauth_client_scopes_changed'" + kinds(i1) + ") THEN"},
		},
		"op_read_audit": {
			{i2 + "'oauth_client_scopes_changed')\n", i2 + "'oauth_client_scopes_changed'" + kinds(i2) + ")\n"},
			{"'tenant_vat', 'holdings', 'oauth_clients')\n                            AND p.detail = '{}'::jsonb",
				"'tenant_vat', 'holdings', 'oauth_clients', 'deletion_requests')\n                            AND p.detail = '{}'::jsonb"},
			{"'tenant_vat', 'holdings', 'oauth_clients')\n                    THEN s.target_scope END,",
				"'tenant_vat', 'holdings', 'oauth_clients', 'deletion_requests')\n                    THEN s.target_scope END,"},
		},
	}
	for fn, e := range edits {
		ours, base := empBody(t, up, fn), empBody(t, up167, fn)
		if undone, missing := opUndo(ours, e); len(missing) > 0 || undone != base {
			t.Errorf("00185's %s is not 00167's Up body with its edits (edits not held exactly once: %v)", fn, missing)
		}
		if empBody(t, down, fn) != base {
			t.Errorf("00185's Down does not give %s back as 00167's Up body", fn)
		}
		var live string
		if err := tx.QueryRow(ctx, `SELECT prosrc FROM pg_proc WHERE proname = $1 AND pronamespace = 'public'::regnamespace`, fn).Scan(&live); err != nil {
			t.Fatal(err)
		}
		if live != opNewestUpBody(t, fn) {
			t.Errorf("the live %s is not its newest migration's body", fn)
		}
	}
}

// TestBusinessDeletion_TheApprovalLocksTheTenantUnfiltered (M16-55's final review, Q13-S2): the approval's
// tenants lock carries no suspended_at filter, and suspended_at is read INTO a variable under that lock. A
// filter is judged on the statement's snapshot, so a row suspended there and being reinstated right now
// would be skipped without waiting, and the reinstatement would commit under an approved request (ADR 0051
// §2.9.6). Read off the live body; a race test would need committed businesses on the shared database.
func TestBusinessDeletion_TheApprovalLocksTheTenantUnfiltered(t *testing.T) {
	ctx, tx := opTx(t)
	var body string
	if err := tx.QueryRow(ctx, `SELECT prosrc FROM pg_proc WHERE proname = 'op_approve_business_deletion'
	        AND pronamespace = 'public'::regnamespace`).Scan(&body); err != nil {
		t.Fatal(err)
	}
	locks := regexp.MustCompile(`(?s)SELECT\s+t\.suspended_at IS NOT NULL\s+INTO v_suspended\s+FROM public\.tenants AS t\s+`+
		`WHERE t\.id = p_tenant_id\s+FOR NO KEY UPDATE;\s+IF FOUND AND NOT v_suspended THEN`).FindAllString(body, -1)
	if len(locks) != 1 {
		t.Errorf("the approval holds %d unfiltered tenants lock(s) read into v_suspended, want 1", len(locks))
	}
	for _, stmt := range regexp.MustCompile(`(?s)FROM public\.tenants AS t.*?FOR NO KEY UPDATE`).FindAllString(body, -1) {
		if strings.Contains(stmt, "suspended_at") {
			t.Errorf("the approval's tenants lock filters on the suspension: %q", stmt)
		}
	}
}
