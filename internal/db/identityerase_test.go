package db

// identityerase_test.go -- migration 00186 (Q13-S3 / M16-61; ADR 0051 §2.9.7-§2.9.9, CLAUDE.md §4.5 (3)'s fifth
// named exception): the identity side of completing a business deletion, against real Postgres, in opTx's
// transaction (rolled back). The functions are called as tappa_app -- their one caller -- in the business's own
// context, the way the Go eraser of internal/domain/tenant (S5) will; the eraser, its mail and its runbook are
// not this file's. The card's tests here: [H61-b], [H61-e], [H61-k], [H61-n] PARTIAL -- the interleavings with an
// acceptance run one after the other in one transaction, the lock order is read from the bodies, and two
// two-connection cases are committed (a reset opened while the erasure runs; a membership that moves under the
// eraser); gerçek eşzamanlı yarış ve kilitlenme ölçümü S5'te (the eraser's transaction is S5's) --, [H61-p], and
// the Down.

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const (
	ie00186File        = "00186_erase_a_deleted_business_identities.sql"
	ieEraseMemberSQL   = `SELECT public.identity_erase_member($1, $2)`
	ieEraseInvitesSQL  = `SELECT public.identity_erase_tenant_invites($1)`
	ieAcceptInviteSQL  = `SELECT * FROM identity_accept_invite($1, $2)`
	ieDeletedPerson    = "Deleted person"
	ieSentinelCost12RE = `^\$2[aby]\$12\$`
)

// ieWorld: business D (the one being deleted) and business O (another), each with an owner row; one identity
// whose address has a membership row in D (md) and one in O (mo), both linked.
type ieWorld struct {
	d, o, ownerD, ownerO uuid.UUID
	ident                uuid.UUID
	email                string
	md, mo               uuid.UUID
}

func ieNewWorld(t *testing.T, ctx context.Context, tx pgx.Tx) ieWorld {
	t.Helper()
	w := ieWorld{d: idTenant(t, ctx, tx, "Q13-S3 deleted"), o: idTenant(t, ctx, tx, "Q13-S3 other"), email: aiEmail()}
	w.ownerD, w.ownerO = aiAdmin(t, ctx, tx, w.d, aiEmail()), aiAdmin(t, ctx, tx, w.o, aiEmail())
	w.ident = aiIdentity(t, ctx, tx, w.email)
	w.md, w.mo = aiAdmin(t, ctx, tx, w.d, w.email), aiAdmin(t, ctx, tx, w.o, w.email)
	aiLink(t, ctx, tx, w.md, w.ident)
	aiLink(t, ctx, tx, w.mo, w.ident)
	return w
}

// ieRequest writes a deletion request of tenant as the owner role, in the state named: "open" (requested
// only), "approved", "cancelled" (approved, then cancelled) or "completed" (approved, then completed).
func ieRequest(t *testing.T, ctx context.Context, tx pgx.Tx, tenant, by uuid.UUID, state string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := tx.QueryRow(ctx, `INSERT INTO business_deletion_requests (tenant_id, requested_by, confirm_to) VALUES ($1, $2, $3) RETURNING id`,
		tenant, by, "q13-s3-"+uuid.NewString()[:8]+"@example.test").Scan(&id); err != nil {
		t.Fatalf("insert the deletion request: %v", err)
	}
	if state == "open" {
		return id
	}
	aiExec(t, ctx, tx, `UPDATE business_deletion_requests SET approved_at = clock_timestamp() WHERE id = $1`, id)
	switch state {
	case "approved":
	case "cancelled":
		aiExec(t, ctx, tx, `UPDATE business_deletion_requests SET cancelled_at = clock_timestamp() WHERE id = $1`, id)
	case "completed":
		aiExec(t, ctx, tx, `UPDATE business_deletion_requests SET completed_at = clock_timestamp() WHERE id = $1`, id)
	default:
		t.Fatalf("no request state %q", state)
	}
	return id
}

// ieCall makes one call as tappa_app in context's tenant context (uuid.Nil: none).
func ieCall(t *testing.T, ctx context.Context, tx pgx.Tx, context uuid.UUID, sql string, args ...any) error {
	t.Helper()
	return aiApp(t, ctx, tx, context, func(sp pgx.Tx) error {
		_, err := sp.Exec(ctx, sql, args...)
		return err
	})
}

func ieMustCall(t *testing.T, ctx context.Context, tx pgx.Tx, context uuid.UUID, sql string, args ...any) {
	t.Helper()
	if err := ieCall(t, ctx, tx, context, sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

// ieMember is a membership row as the owner reads it.
type ieMember struct {
	email, status, identity, digest string
	unlinked                        bool
}

func ieMemberOf(t *testing.T, ctx context.Context, tx pgx.Tx, id uuid.UUID) ieMember {
	t.Helper()
	var m ieMember
	if err := tx.QueryRow(ctx, `SELECT email::text, status, coalesce(identity_id::text, ''), password_hash, unlinked_at IS NOT NULL
	                              FROM admin_users WHERE id = $1`, id).Scan(&m.email, &m.status, &m.identity, &m.digest, &m.unlinked); err != nil {
		t.Fatalf("read the membership: %v", err)
	}
	return m
}

func ieIdentityOf(t *testing.T, ctx context.Context, tx pgx.Tx, id uuid.UUID) (email, digest string) {
	t.Helper()
	if err := tx.QueryRow(ctx, `SELECT email::text, password_hash FROM admin_identities WHERE id = $1`, id).Scan(&email, &digest); err != nil {
		t.Fatalf("read the identity: %v", err)
	}
	return email, digest
}

// ieErasedRow: the row's four contract columns (ADR 0051 §2.9.8) and the identity it still names.
func ieErasedRow(t *testing.T, ctx context.Context, tx pgx.Tx, id uuid.UUID, before ieMember, identity string) {
	t.Helper()
	got := ieMemberOf(t, ctx, tx, id)
	if want := "deleted-" + id.String() + "@deleted.invalid"; got.email != want {
		t.Errorf("the erased row's email is %q, want %q", got.email, want)
	}
	if got.status != "disabled" || !got.unlinked {
		t.Errorf("the erased row is %s, unlinked %v; want disabled and unlinked", got.status, got.unlinked)
	}
	if got.identity != identity {
		t.Errorf("the erased row names identity %q, want %q (identity_id stays, for history)", got.identity, identity)
	}
	if got.digest == before.digest || !regexp.MustCompile(ieSentinelCost12RE).MatchString(got.digest) {
		t.Errorf("the erased row's digest is unchanged or not a cost-12 bcrypt digest")
	}
}

// ieAudit is the business's erasure trail: the admin.erased rows for target, and their details.
func ieAudit(t *testing.T, ctx context.Context, tx pgx.Tx, tenant uuid.UUID, action, target string) []string {
	t.Helper()
	rows, err := tx.Query(ctx, `SELECT detail::text FROM audit_log WHERE tenant_id = $1 AND action = $2 AND target = $3 AND actor_id IS NULL`,
		tenant, action, target)
	if err != nil {
		t.Fatal(err)
	}
	details, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return details
}

// ieLiveLinks counts the identity's live reset and verification links.
func ieLiveLinks(t *testing.T, ctx context.Context, tx pgx.Tx, identity uuid.UUID) int64 {
	t.Helper()
	return opInt(t, ctx, tx, `SELECT (SELECT count(*) FROM admin_identity_resets WHERE identity_id = $1 AND used_at IS NULL AND cancelled_at IS NULL)
	                               + (SELECT count(*) FROM admin_identity_verifications WHERE identity_id = $1 AND used_at IS NULL AND cancelled_at IS NULL)`, identity)
}

// TestIdentityErase00186_AnIdentityWithAnotherLinkIsKept [H61-b]: the identity holds another LINKED membership
// (in business O; active, and -- ADR 0051 A4-D9, "whatever its status" -- disabled): only D's row closes -- its
// email the row placeholder, its digest a fresh cost-12 sentinel, disabled, unlinked, identity_id kept -- and the
// identity keeps its address, its digest and its live links; O's row is untouched. One admin.erased row in D, {}.
func TestIdentityErase00186_AnIdentityWithAnotherLinkIsKept(t *testing.T) {
	ctx, tx := opTx(t)
	w := ieNewWorld(t, ctx, tx)
	aiExec(t, ctx, tx, `INSERT INTO admin_identity_resets (identity_id, token_hash, expires_at) VALUES ($1, $2, now() + interval '1 hour')`, w.ident, opRandHex(t))
	aiExec(t, ctx, tx, `INSERT INTO admin_identity_verifications (identity_id, token_hash, expires_at) VALUES ($1, $2, now() + interval '1 hour')`, w.ident, opRandHex(t))
	ieRequest(t, ctx, tx, w.d, w.ownerD, "approved")
	for _, status := range []string{"active", "disabled"} {
		t.Run("the other row "+status, func(t *testing.T) {
			aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
				aiExec(t, ctx, sp, `UPDATE admin_users SET status = $2 WHERE id = $1`, w.mo, status)
				before, other := ieMemberOf(t, ctx, sp, w.md), ieMemberOf(t, ctx, sp, w.mo)
				email, digest := ieIdentityOf(t, ctx, sp, w.ident)
				ieMustCall(t, ctx, sp, w.d, ieEraseMemberSQL, w.d, w.md)
				ieErasedRow(t, ctx, sp, w.md, before, w.ident.String())
				if e, d := ieIdentityOf(t, ctx, sp, w.ident); e != email || d != digest {
					t.Errorf("the identity was anonymised although its row in O is still linked (%s)", status)
				}
				if n := ieLiveLinks(t, ctx, sp, w.ident); n != 2 {
					t.Errorf("the identity's live links are %d, want its 2 untouched", n)
				}
				if got := ieMemberOf(t, ctx, sp, w.mo); got != other {
					t.Errorf("the row in O changed: %+v, was %+v", got, other)
				}
				if d := ieAudit(t, ctx, sp, w.d, "admin.erased", w.md.String()); len(d) != 1 || d[0] != "{}" {
					t.Errorf("D's admin.erased rows: %v, want one with {}", d)
				}
			})
		})
	}
}

// TestIdentityErase00186_AnIdentityWithNoOtherLinkIsAnonymised [H61-b, positive]: the identity's only other row
// is REFUSED (unlinked_at set, identity_id kept -- contract B's shape), which is no linked membership: the identity
// takes 'deleted-<identity id>@deleted.invalid' and the same fresh sentinel as the row, its live reset and
// verification links are cancelled (no DELETE), the spent ones untouched; the refused row is untouched; the
// audit detail is {} here too (it never says the identity went).
func TestIdentityErase00186_AnIdentityWithNoOtherLinkIsAnonymised(t *testing.T) {
	ctx, tx := opTx(t)
	w := ieNewWorld(t, ctx, tx)
	aiExec(t, ctx, tx, `UPDATE admin_users SET unlinked_at = now(), status = 'disabled' WHERE id = $1`, w.mo)
	liveR, usedR, liveV, usedV := opRandHex(t), opRandHex(t), opRandHex(t), opRandHex(t)
	for _, h := range []string{liveR, usedR} {
		aiExec(t, ctx, tx, `INSERT INTO admin_identity_resets (identity_id, token_hash, expires_at) VALUES ($1, $2, now() + interval '1 hour')`, w.ident, h)
	}
	for _, h := range []string{liveV, usedV} {
		aiExec(t, ctx, tx, `INSERT INTO admin_identity_verifications (identity_id, token_hash, expires_at) VALUES ($1, $2, now() + interval '1 hour')`, w.ident, h)
	}
	aiExec(t, ctx, tx, `UPDATE admin_identity_resets SET used_at = now() WHERE token_hash = $1`, usedR)
	aiExec(t, ctx, tx, `UPDATE admin_identity_verifications SET used_at = now() WHERE token_hash = $1`, usedV)
	ieRequest(t, ctx, tx, w.d, w.ownerD, "approved")
	before, refused := ieMemberOf(t, ctx, tx, w.md), ieMemberOf(t, ctx, tx, w.mo)
	_, digest := ieIdentityOf(t, ctx, tx, w.ident)

	ieMustCall(t, ctx, tx, w.d, ieEraseMemberSQL, w.d, w.md)

	ieErasedRow(t, ctx, tx, w.md, before, w.ident.String())
	email, newDigest := ieIdentityOf(t, ctx, tx, w.ident)
	if want := "deleted-" + w.ident.String() + "@deleted.invalid"; email != want {
		t.Errorf("the identity's address is %q, want %q", email, want)
	}
	if newDigest == digest || newDigest != ieMemberOf(t, ctx, tx, w.md).digest {
		t.Errorf("the identity's digest is unchanged or not the row's sentinel")
	}
	for _, c := range []struct {
		table, hash string
		cancelled   bool
	}{{"admin_identity_resets", liveR, true}, {"admin_identity_resets", usedR, false},
		{"admin_identity_verifications", liveV, true}, {"admin_identity_verifications", usedV, false}} {
		if got := opInt(t, ctx, tx, `SELECT count(*) FROM `+c.table+` WHERE token_hash = $1 AND cancelled_at IS NOT NULL`, c.hash) == 1; got != c.cancelled {
			t.Errorf("%s: a link (spent %v) is cancelled %v, want %v", c.table, !c.cancelled, got, c.cancelled)
		}
	}
	if n := ieLiveLinks(t, ctx, tx, w.ident); n != 0 {
		t.Errorf("%d live links remain", n)
	}
	if got := ieMemberOf(t, ctx, tx, w.mo); got != refused {
		t.Errorf("the refused row in O changed: %+v, was %+v", got, refused)
	}
	if d := ieAudit(t, ctx, tx, w.d, "admin.erased", w.md.String()); len(d) != 1 || d[0] != "{}" {
		t.Errorf("D's admin.erased rows: %v, want one with {}", d)
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM audit_log WHERE tenant_id = $1`, w.o); n != 0 {
		t.Errorf("business O's trail has %d rows, want none", n)
	}
}

// ieSnapshot is everything either function could write for the world: both businesses' rows, invitations and
// trail, the identity and its links -- as one digest.
func ieSnapshot(t *testing.T, ctx context.Context, q pgx.Tx, w ieWorld) string {
	t.Helper()
	var s string
	if err := q.QueryRow(ctx, `SELECT md5(coalesce(string_agg(x, E'\n' ORDER BY x), '')) FROM (
	      SELECT 'u ' || a::text FROM admin_users a WHERE a.tenant_id IN ($1, $2)
	      UNION ALL SELECT 'i ' || i::text FROM admin_identities i WHERE i.id = $3
	      UNION ALL SELECT 'r ' || r::text FROM admin_identity_resets r WHERE r.identity_id = $3
	      UNION ALL SELECT 'v ' || v::text FROM admin_identity_verifications v WHERE v.identity_id = $3
	      UNION ALL SELECT 'n ' || n::text FROM admin_invites n WHERE n.tenant_id IN ($1, $2)
	      UNION ALL SELECT 'a ' || l::text FROM audit_log l WHERE l.tenant_id IN ($1, $2)) AS t(x)`, w.d, w.o, w.ident).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

// TestIdentityErase00186_NothingChangesWithoutAnApprovedOpenRequest [H61-k]: both functions write nothing -- not
// the rows, the identity, its links, the invitations or the trail -- when D has no request, an open unapproved
// one, an approved and cancelled one, or an approved and completed one; when the call runs in O's context (O
// with an approved request of its own) or in no context; and identity_erase_member writes nothing for O's row
// called in D's context with D's approved request. CONTROL: with D's approved, open request in D's context the
// same snapshot changes (the cases are not blind).
func TestIdentityErase00186_NothingChangesWithoutAnApprovedOpenRequest(t *testing.T) {
	ctx, tx := opTx(t)
	w := ieNewWorld(t, ctx, tx)
	aiExec(t, ctx, tx, `INSERT INTO admin_identity_resets (identity_id, token_hash, expires_at) VALUES ($1, $2, now() + interval '1 hour')`, w.ident, opRandHex(t))
	aiInvite(t, ctx, tx, w.d, w.ownerD)
	aiInvite(t, ctx, tx, w.o, w.ownerO)
	cases := []struct {
		name        string
		state       string // D's request; "" = none
		oApproved   bool
		context     uuid.UUID
		member      uuid.UUID
		changes     bool
		skipInvites bool
	}{
		{name: "no request", context: w.d, member: w.md},
		{name: "open, not approved", state: "open", context: w.d, member: w.md},
		{name: "approved, then cancelled", state: "cancelled", context: w.d, member: w.md},
		{name: "approved, then completed", state: "completed", context: w.d, member: w.md},
		{name: "another business's context", state: "approved", oApproved: true, context: w.o, member: w.md},
		{name: "no context", state: "approved", context: uuid.Nil, member: w.md},
		{name: "another business's row", state: "approved", context: w.d, member: w.mo, skipInvites: true},
		{name: "CONTROL: approved and open, its own context", state: "approved", context: w.d, member: w.md, changes: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
				if c.state != "" {
					ieRequest(t, ctx, sp, w.d, w.ownerD, c.state)
				}
				if c.oApproved {
					ieRequest(t, ctx, sp, w.o, w.ownerO, "approved")
				}
				head := ieSnapshot(t, ctx, sp, w)
				ieMustCall(t, ctx, sp, c.context, ieEraseMemberSQL, w.d, c.member)
				afterMember := ieSnapshot(t, ctx, sp, w)
				if !c.skipInvites {
					ieMustCall(t, ctx, sp, c.context, ieEraseInvitesSQL, w.d)
				}
				afterInvites := ieSnapshot(t, ctx, sp, w)
				if c.changes {
					if afterMember == head || afterInvites == afterMember {
						t.Fatal("CONTROL: an approved, open request in its own context changed nothing -- the snapshot is blind")
					}
					return
				}
				if afterMember != head {
					t.Error("identity_erase_member wrote something")
				}
				if afterInvites != afterMember {
					t.Error("identity_erase_tenant_invites wrote something")
				}
			})
		})
	}
}

// TestIdentityErase00186_NoOtherRoleMayExecuteThem [H61-e]: every role but the superusers -- tappa_operator,
// tappa_opdefiner, the other definers (tappa_resolver, tappa_holdingdefiner, tappa_feedwriter), the scoped access
// roles -- and PUBLIC may execute neither function; tappa_app may (and the owner, tappa_identitydefiner).
func TestIdentityErase00186_NoOtherRoleMayExecuteThem(t *testing.T) {
	ctx, tx := opTx(t)
	rows, err := tx.Query(ctx, `SELECT r.r, f.f, has_function_privilege(r.r, f.f, 'EXECUTE')
	                              FROM (`+privCatalogRolesSQL+`) AS r
	                             CROSS JOIN (VALUES ('public.identity_erase_member(uuid,uuid)'), ('public.identity_erase_tenant_invites(uuid)')) AS f(f)
	                             ORDER BY 1, 2`)
	if err != nil {
		t.Fatal(err)
	}
	type cell struct {
		Role, Fn string
		May      bool
	}
	cells, err := pgx.CollectRows(rows, pgx.RowToStructByPos[cell])
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, c := range cells {
		seen[c.Role] = true
		want := c.Role == "tappa_app" || c.Role == "tappa_identitydefiner"
		if c.May != want {
			t.Errorf("%s may EXECUTE %s = %v, want %v", c.Role, c.Fn, c.May, want)
		}
	}
	for _, r := range []string{"public", "tappa_app", "tappa_operator", "tappa_opdefiner", "tappa_resolver", "tappa_holdingdefiner", "tappa_feedwriter"} {
		if !seen[r] {
			t.Errorf("anti-vacuity: role %s was not read", r)
		}
	}
}

// TestIdentityErase00186_AnAcceptanceAndTheErasureInEitherOrder [H61-n], the interleavings one after the other in
// one transaction (the eraser and an acceptance cannot both commit the other way round: each takes the identity
// row FOR UPDATE first): an acceptance into business G BEFORE the erasure leaves the identity linked in G, so it
// is not anonymised and the accepted membership survives; the erasure BEFORE the acceptance anonymises the
// identity and the acceptance answers nothing; and a REFUSED row of D with a re-invitation of its address
// (CONTROL: before the erasure the acceptance relinks it) is, after both functions, an invitation cancelled and
// renamed -- the acceptance answers nothing, the row is not relinked, and the identity that the row was refused
// from is not anonymised (the row was no link of it).
func TestIdentityErase00186_AnAcceptanceAndTheErasureInEitherOrder(t *testing.T) {
	ctx, tx := opTx(t)
	w := ieNewWorld(t, ctx, tx)
	aiExec(t, ctx, tx, `UPDATE admin_users SET identity_id = NULL, linked_via = NULL, linked_at = NULL WHERE id = $1`, w.mo) // D is the one link
	session := idSession(t, ctx, tx, w.d, w.md, nil)
	g := idTenant(t, ctx, tx, "Q13-S3 accepting")
	ownerG := aiAdmin(t, ctx, tx, g, aiEmail())
	toG := opRandHex(t)
	aiExec(t, ctx, tx, `INSERT INTO admin_invites (tenant_id, email, full_name, role, token_hash, invited_by, expires_at)
	                    VALUES ($1, $2, 'Q13-S3 Invitee', 'manager', $3, $4, now() + interval '1 day')`, g, w.email, toG, ownerG)
	ieRequest(t, ctx, tx, w.d, w.ownerD, "approved")
	inG := func(q pgx.Tx) int64 {
		return opInt(t, ctx, q, `SELECT count(*) FROM admin_users WHERE tenant_id = $1 AND identity_id = $2 AND unlinked_at IS NULL AND status = 'active'
		                            AND email = $3::citext`, g, w.ident, w.email)
	}

	t.Run("the acceptance first", func(t *testing.T) {
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
			if n := ipRows(t, ctx, sp, ieAcceptInviteSQL, toG, session); n != 1 {
				t.Fatalf("PREMISE: the acceptance answered %d rows", n)
			}
			ieMustCall(t, ctx, sp, w.d, ieEraseMemberSQL, w.d, w.md)
			if e, _ := ieIdentityOf(t, ctx, sp, w.ident); e != w.email {
				t.Errorf("the identity was anonymised although it was just accepted into G (address %q)", e)
			}
			if n := inG(sp); n != 1 {
				t.Errorf("the accepted membership in G: %d rows, want 1", n)
			}
		})
	})
	t.Run("the erasure first", func(t *testing.T) {
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
			ieMustCall(t, ctx, sp, w.d, ieEraseMemberSQL, w.d, w.md)
			if e, _ := ieIdentityOf(t, ctx, sp, w.ident); e != "deleted-"+w.ident.String()+"@deleted.invalid" {
				t.Fatalf("PREMISE: the identity was not anonymised (address %q)", e)
			}
			if n := ipRows(t, ctx, sp, ieAcceptInviteSQL, toG, session); n != 0 {
				t.Errorf("the acceptance after the erasure answered %d rows", n)
			}
			if n := opInt(t, ctx, sp, `SELECT count(*) FROM admin_users WHERE tenant_id = $1 AND identity_id = $2`, g, w.ident); n != 0 {
				t.Errorf("a membership in G was born after the erasure (%d)", n)
			}
		})
	})
	t.Run("a refused row and a re-invitation", func(t *testing.T) {
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
			f := idTenant(t, ctx, sp, "Q13-S3 refused from")
			email2 := aiEmail()
			ident2 := aiIdentity(t, ctx, sp, email2)
			mf := aiAdmin(t, ctx, sp, f, email2)
			aiLink(t, ctx, sp, mf, ident2)
			s2 := idSession(t, ctx, sp, f, mf, nil)
			refused := aiAdmin(t, ctx, sp, w.d, email2)
			aiExec(t, ctx, sp, `UPDATE admin_users SET unlinked_at = now(), role = 'manager' WHERE id = $1`, refused)
			toD := opRandHex(t)
			var invite uuid.UUID
			if err := sp.QueryRow(ctx, `INSERT INTO admin_invites (tenant_id, email, full_name, role, token_hash, invited_by, expires_at)
			                            VALUES ($1, $2, 'Q13-S3 Again', 'manager', $3, $4, now() + interval '1 day') RETURNING id`,
				w.d, email2, toD, w.ownerD).Scan(&invite); err != nil {
				t.Fatal(err)
			}
			aiSavepoint(t, ctx, sp, func(c pgx.Tx) {
				if n := ipRows(t, ctx, c, ieAcceptInviteSQL, toD, s2); n != 1 {
					t.Fatalf("CONTROL: before the erasure the re-invitation relinks nothing (%d rows) -- the case proves nothing", n)
				}
			})
			for _, row := range []uuid.UUID{w.md, w.ownerD, refused} {
				ieMustCall(t, ctx, sp, w.d, ieEraseMemberSQL, w.d, row)
			}
			ieMustCall(t, ctx, sp, w.d, ieEraseInvitesSQL, w.d)
			if n := ipRows(t, ctx, sp, ieAcceptInviteSQL, toD, s2); n != 0 {
				t.Errorf("the re-invitation was accepted after the erasure (%d rows)", n)
			}
			if got := ieMemberOf(t, ctx, sp, refused); got.identity != "" || got.email != "deleted-"+refused.String()+"@deleted.invalid" {
				t.Errorf("the refused row is %+v, want unlinked and renamed", got)
			}
			if n := opInt(t, ctx, sp, `SELECT count(*) FROM admin_invites WHERE id = $1 AND cancelled_at IS NOT NULL AND used_at IS NULL
			                             AND email = $2::citext AND full_name = $3`, invite, "deleted-"+invite.String()+"@deleted.invalid", ieDeletedPerson); n != 1 {
				t.Error("the re-invitation is not cancelled with its placeholders")
			}
			if e, _ := ieIdentityOf(t, ctx, sp, ident2); e != email2 {
				t.Errorf("the identity the row was refused from was anonymised (address %q)", e)
			}
		})
	})
}

// TestIdentityErase00186_TheLockOrderIsTheCards [H61-n, B5-O1, B5-O3, B7-M3a]: read from the live bodies (comments
// dropped). identity_erase_member: the request is read with no row lock (FOR UPDATE / FOR SHARE would need UPDATE
// -- the definer holds a column SELECT), the sentinel digest is made before any lock (bcrypt is ~250 ms), then the
// identity's reset advisory lock (00102's S-1 order), the identity FOR UPDATE, every membership of it FOR UPDATE,
// the row FOR UPDATE, and only then the first write. identity_erase_tenant_invites: every membership of the business FOR
// UPDATE before the first invitation write. CONTROL: the order checker names a body with the two identity locks
// swapped.
func TestIdentityErase00186_TheLockOrderIsTheCards(t *testing.T) {
	ctx, tx := opTx(t)
	body := func(fn string) string {
		var src string
		if err := tx.QueryRow(ctx, `SELECT prosrc FROM pg_proc WHERE oid = $1::regprocedure`, fn).Scan(&src); err != nil {
			t.Fatalf("%s: %v", fn, err)
		}
		return identityLineComment.ReplaceAllString(src, "")
	}
	order := func(src string, steps ...string) string {
		at := 0
		for _, step := range steps {
			loc := regexp.MustCompile(step).FindStringIndex(src[at:])
			if loc == nil {
				return "missing or out of order: " + step
			}
			at += loc[1]
		}
		return ""
	}
	const (
		sentinel     = "v_sentinel := public.crypt("
		resetLock    = "PERFORM pg_catalog.pg_advisory_xact_lock(pg_catalog.hashtextextended('admin-identity-reset:' || v_identity::text, 0));"
		identityLock = "PERFORM 1 FROM public.admin_identities AS i WHERE i.id = v_identity FOR UPDATE;"
		membersLock  = "PERFORM 1 FROM public.admin_users AS m WHERE m.identity_id = v_identity FOR UPDATE;"
		request      = `(?s)SELECT r\.id INTO v_request\s+FROM public\.business_deletion_requests AS r[^;]*;`
		row          = `(?s)SELECT a\.identity_id, a\.unlinked_at INTO v_locked, v_unlinked\s+FROM public\.admin_users AS a\s+WHERE a\.id = p_admin_user_id\s+AND a\.tenant_id = p_tenant_id\s+FOR UPDATE;`
		firstWrite   = `UPDATE public\.`
	)
	memberSteps := []string{request, regexp.QuoteMeta(sentinel), regexp.QuoteMeta(resetLock), regexp.QuoteMeta(identityLock),
		regexp.QuoteMeta(membersLock), row, firstWrite}
	member := body("public.identity_erase_member(uuid,uuid)")
	if f := order(member, memberSteps...); f != "" {
		t.Errorf("identity_erase_member: %s", f)
	}
	if n := strings.Count(member, sentinel); n != 1 {
		t.Errorf("identity_erase_member makes the sentinel %d times, want once (before the locks)", n)
	}
	if n := strings.Count(member, "UPDATE public."); n != 4 {
		t.Errorf("identity_erase_member holds %d writes, want 4 (the row, the identity, its two link tables)", n)
	}
	invites := body("public.identity_erase_tenant_invites(uuid)")
	if f := order(invites, request, regexp.QuoteMeta("PERFORM 1 FROM public.admin_users AS a WHERE a.tenant_id = p_tenant_id FOR UPDATE;"),
		regexp.QuoteMeta("UPDATE public.admin_invites AS i")); f != "" {
		t.Errorf("identity_erase_tenant_invites: %s", f)
	}
	for fn, src := range map[string]string{"identity_erase_member": member, "identity_erase_tenant_invites": invites} {
		stmt := regexp.MustCompile(request).FindString(src)
		if stmt == "" || regexp.MustCompile(`(?i)\bFOR\s+(UPDATE|SHARE|NO\s+KEY|KEY)\b`).MatchString(stmt) {
			t.Errorf("%s: the request is not read with a plain, unlocked SELECT: %q", fn, stmt)
		}
	}
	swapped := strings.Replace(member, identityLock, "@@", 1)
	swapped = strings.Replace(swapped, membersLock, identityLock, 1)
	swapped = strings.Replace(swapped, "@@", membersLock, 1)
	if order(swapped, memberSteps...) == "" {
		t.Error("CONTROL: the order checker does not name a body with the identity and membership locks swapped")
	}
	// The sentinel moved under the locks (after the membership lock): the bcrypt would run with the identity held.
	const sentinelLine = "v_sentinel := public.crypt(pg_catalog.encode(public.gen_random_bytes(32), 'hex'), public.gen_salt('bf', 12));"
	if strings.Count(member, sentinelLine) != 1 || strings.Count(member, membersLock) != 1 {
		t.Fatal("PREMISE: the body holds the sentinel line and the membership lock once each")
	}
	late := strings.Replace(strings.Replace(member, sentinelLine, "", 1), membersLock, membersLock+"\n"+sentinelLine, 1)
	if order(late, memberSteps...) == "" {
		t.Error("CONTROL: the order checker does not name a body whose sentinel is made after the membership lock")
	}
	if order(strings.Replace(member, resetLock, "", 1), memberSteps...) == "" {
		t.Error("CONTROL: the order checker does not name a body without the reset advisory lock")
	}
}

// TestIdentityErase00186_EveryInvitationTakesThePlaceholders [H61-p, H61-f]: every admin_invites row of D -- used,
// cancelled, pending and expired -- carries 'deleted-<invite id>@deleted.invalid' and 'Deleted person' (the table's
// email_ascii, filled and <= 120 CHECKs hold: the UPDATE ran, and the values are read back); the pending and the
// expired are cancelled now, the used one stays used and uncancelled, the cancelled one keeps its own stamp. O's
// invitation is untouched. One admin.invites.erased row in D, {}.
func TestIdentityErase00186_EveryInvitationTakesThePlaceholders(t *testing.T) {
	ctx, tx := opTx(t)
	w := ieNewWorld(t, ctx, tx)
	used, cancelled, pending := aiInvite(t, ctx, tx, w.d, w.ownerD), aiInvite(t, ctx, tx, w.d, w.ownerD), aiInvite(t, ctx, tx, w.d, w.ownerD)
	var expired uuid.UUID
	if err := tx.QueryRow(ctx, `INSERT INTO admin_invites (tenant_id, email, full_name, role, token_hash, invited_by, created_at, expires_at)
	                           VALUES ($1, $2, 'Q13-S3 Expired', 'manager', $3, $4, now() - interval '8 days', now() - interval '1 day') RETURNING id`,
		w.d, aiEmail(), opRandHex(t), w.ownerD).Scan(&expired); err != nil {
		t.Fatal(err)
	}
	other := aiInvite(t, ctx, tx, w.o, w.ownerO)
	aiExec(t, ctx, tx, `UPDATE admin_invites SET used_at = now() WHERE id = $1`, used)
	aiExec(t, ctx, tx, `UPDATE admin_invites SET cancelled_at = now() - interval '1 hour' WHERE id = $1`, cancelled)
	var stamp string
	if err := tx.QueryRow(ctx, `SELECT cancelled_at::text FROM admin_invites WHERE id = $1`, cancelled).Scan(&stamp); err != nil {
		t.Fatal(err)
	}
	var otherBefore string
	if err := tx.QueryRow(ctx, `SELECT n::text FROM admin_invites n WHERE id = $1`, other).Scan(&otherBefore); err != nil {
		t.Fatal(err)
	}
	ieRequest(t, ctx, tx, w.d, w.ownerD, "approved")

	ieMustCall(t, ctx, tx, w.d, ieEraseInvitesSQL, w.d)

	if n := opInt(t, ctx, tx, `SELECT count(*) FROM admin_invites WHERE tenant_id = $1`, w.d); n != 4 {
		t.Fatalf("PREMISE: D holds %d invitations, want 4", n)
	}
	for _, c := range []struct {
		name               string
		id                 uuid.UUID
		used, cancelledNow bool
	}{{"used", used, true, false}, {"cancelled", cancelled, false, false}, {"pending", pending, false, true}, {"expired", expired, false, true}} {
		var email, name, cancelledAt string
		var isUsed bool
		if err := tx.QueryRow(ctx, `SELECT email::text, full_name, coalesce(cancelled_at::text, ''), used_at IS NOT NULL FROM admin_invites WHERE id = $1`,
			c.id).Scan(&email, &name, &cancelledAt, &isUsed); err != nil {
			t.Fatal(err)
		}
		if email != "deleted-"+c.id.String()+"@deleted.invalid" || name != ieDeletedPerson {
			t.Errorf("the %s invitation is %q / %q, want its placeholders", c.name, email, name)
		}
		if !regexp.MustCompile(`^[\x21-\x7e]+$`).MatchString(email) || len(name) > 120 {
			t.Errorf("the %s invitation's placeholders break the table's rule", c.name)
		}
		if isUsed != c.used {
			t.Errorf("the %s invitation: used %v, want %v", c.name, isUsed, c.used)
		}
		switch {
		case c.name == "cancelled" && cancelledAt != stamp:
			t.Errorf("the cancelled invitation's stamp moved: %s, was %s", cancelledAt, stamp)
		case c.cancelledNow && cancelledAt == "":
			t.Errorf("the %s invitation is not cancelled", c.name)
		case c.used && cancelledAt != "":
			t.Errorf("the used invitation was cancelled")
		}
	}
	var otherAfter string
	if err := tx.QueryRow(ctx, `SELECT n::text FROM admin_invites n WHERE id = $1`, other).Scan(&otherAfter); err != nil || otherAfter != otherBefore {
		t.Errorf("O's invitation changed (%v)", err)
	}
	if d := ieAudit(t, ctx, tx, w.d, "admin.invites.erased", w.d.String()); len(d) != 1 || d[0] != "{}" {
		t.Errorf("D's admin.invites.erased rows: %v, want one with {}", d)
	}
}

// TestIdentityErase00186_DownRefusesAnApprovedOpenRequestAndOtherwiseWalksBackAndUp: with an approved request that
// is neither completed nor cancelled the Down is 55000 and changes nothing; without one it drops both functions
// and takes the definer's two new cells back (00077's UPDATE (used_at) on admin_invites stays); the Up gives HEAD's
// functions (owner, definer, search path, ACL, body) and cells back. The table the Down locks is taken first.
func TestIdentityErase00186_DownRefusesAnApprovedOpenRequestAndOtherwiseWalksBackAndUp(t *testing.T) {
	ctx, tx := opTx(t)
	up, down := opMigrationSections(t, ie00186File)
	lockForDowns(t, ctx, tx, downTables(down))
	catalogue := func(q pgx.Tx) string {
		t.Helper()
		var s string
		if err := q.QueryRow(ctx, `SELECT coalesce((SELECT string_agg(p.oid::regprocedure::text || ' ' || pg_get_userbyid(p.proowner) || ' ' || p.prosecdef || ' ' ||
		                                                   coalesce(array_to_string(p.proconfig, ','), '') || ' ' || coalesce(p.proacl::text, '-') || ' ' || md5(p.prosrc), E'\n' ORDER BY 1)
		                                      FROM pg_proc p WHERE p.proname IN ('identity_erase_member', 'identity_erase_tenant_invites')), '') || E'\n' ||
		                             (SELECT string_agg(c.t || '.' || c.c || ':' || c.v || '=' || has_column_privilege('tappa_identitydefiner', 'public.' || c.t, c.c, c.v)::text, ',' ORDER BY 1)
		                                FROM (VALUES ('admin_invites', 'email', 'UPDATE'), ('admin_invites', 'full_name', 'UPDATE'), ('admin_invites', 'cancelled_at', 'UPDATE'),
		                                             ('admin_invites', 'used_at', 'UPDATE'),
		                                             ('business_deletion_requests', 'id', 'SELECT'), ('business_deletion_requests', 'tenant_id', 'SELECT'),
		                                             ('business_deletion_requests', 'approved_at', 'SELECT'), ('business_deletion_requests', 'completed_at', 'SELECT'),
		                                             ('business_deletion_requests', 'cancelled_at', 'SELECT')) AS c(t, c, v))`).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	head := catalogue(tx)
	if strings.Count(head, "tappa_identitydefiner true") != 2 || strings.Count(head, "=true") != 9 {
		t.Fatalf("PREMISE at HEAD: %s", head)
	}
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		w := ieNewWorld(t, ctx, sp)
		ieRequest(t, ctx, sp, w.d, w.ownerD, "approved")
		err := holdingNestedRun(t, ctx, sp, down)
		if code, _ := opCode(err); code != sqlstatePrerequisiteState {
			t.Fatalf("the Down over an approved, open request answered %v, want 55000", err)
		}
		if got := catalogue(sp); got != head {
			t.Errorf("the refused Down changed the catalogue:\n%s\nwas\n%s", got, head)
		}
	})
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		aiExec(t, ctx, sp, businessDeletionSetAsideSQL)
		w := ieNewWorld(t, ctx, sp)
		ieRequest(t, ctx, sp, w.d, w.ownerD, "completed") // neither open nor approved-and-open: no refusal
		opRunSection(t, ctx, sp, down, "00186 Down")
		after := catalogue(sp)
		if !strings.HasPrefix(after, "\n") || strings.Count(after, "=true") != 1 || !strings.Contains(after, "admin_invites.used_at:UPDATE=true") {
			t.Errorf("after the Down: %s", after)
		}
		opRunSection(t, ctx, sp, up, "00186 Up again")
		if got := catalogue(sp); got != head {
			t.Errorf("after the Up again:\n%s\nwant\n%s", got, head)
		}
	})
}

// ieLive is a COMMITTED world for the two-connection cases: business D with an owner row and an approved, open
// deletion request, an identity, and D's row of its address (md) -- linked to it, or not. t.Cleanup removes the
// request and what the identity left (ecForget); the tenant, its rows and its audit rows stay, as
// identityemailchange_race_test.go's do.
type ieLive struct {
	d, md, ident uuid.UUID
	email        string
}

func newIELive(t *testing.T, owner *pgx.Conn, linked bool) ieLive {
	t.Helper()
	w := ieLive{d: uuid.New(), md: uuid.New(), email: ecNew()}
	if err := owner.QueryRow(context.Background(), `INSERT INTO admin_identities (email, password_hash) VALUES ($1, $2) RETURNING id`,
		w.email, ecDigest()).Scan(&w.ident); err != nil {
		t.Fatalf("commit the identity: %v", err)
	}
	t.Cleanup(func() { ecForget(t, owner, w.ident) })
	ownerRow := uuid.New()
	ecExec(t, owner, `INSERT INTO tenants (id, name, vat_number, business_type, structure) VALUES ($1, $2, $3, 'bar', 'single')`,
		w.d, "Q13-S3 race "+w.d.String()[:8], "VAT-Q13S3-"+w.d.String())
	ecExec(t, owner, `INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role) VALUES ($1, $2, 'Q13-S3 Owner', $3, $4, 'owner')`,
		ownerRow, w.d, aiEmail(), ecDigest())
	ecExec(t, owner, `INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role) VALUES ($1, $2, 'Q13-S3 Member', $3, $4, 'manager')`,
		w.md, w.d, w.email, ecDigest())
	if linked {
		ecExec(t, owner, `UPDATE admin_users SET identity_id = $2, linked_via = 'backfill', linked_at = now() - interval '2 days' WHERE id = $1`, w.md, w.ident)
	}
	t.Cleanup(func() {
		if _, err := owner.Exec(context.Background(), `DELETE FROM business_deletion_requests WHERE tenant_id = $1`, w.d); err != nil {
			t.Errorf("cleanup the deletion request: %v", err)
		}
	})
	var request uuid.UUID
	if err := owner.QueryRow(context.Background(), `INSERT INTO business_deletion_requests (tenant_id, requested_by, confirm_to) VALUES ($1, $2, $3) RETURNING id`,
		w.d, ownerRow, "q13-s3-race@example.test").Scan(&request); err != nil {
		t.Fatalf("commit the deletion request: %v", err)
	}
	ecExec(t, owner, `UPDATE business_deletion_requests SET approved_at = clock_timestamp() WHERE id = $1`, request)
	return w
}

// ieConn is an owner connection of its own (an eraser's), closed with the test.
func ieConn(t *testing.T) *pgx.Conn {
	t.Helper()
	conn, err := pgx.Connect(context.Background(), opOwnerDSN(t))
	if err != nil {
		t.Fatalf("connect as the owner: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	return conn
}

// ieEraseCommitted is the eraser's call on conn, as tappa_app in tenant's context, in a transaction of its own that
// commits -- safe to run from a goroutine (it touches no *testing.T). pre (owner statements, e.g. a mutated body)
// runs first in the same transaction, post (e.g. the body restored) after the call and before the commit, so a
// mutation never commits.
func ieEraseCommitted(ctx context.Context, conn *pgx.Conn, tenant, row uuid.UUID, pre, post []string) error {
	tx, err := conn.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	type stmt struct {
		sql  string
		args []any
	}
	var steps []stmt
	for _, p := range pre {
		steps = append(steps, stmt{p, nil})
	}
	steps = append(steps, stmt{`SET LOCAL SESSION AUTHORIZATION tappa_app`, nil}, stmt{`SELECT set_config('app.tenant_id', $1, true)`, []any{tenant.String()}},
		stmt{ieEraseMemberSQL, []any{tenant, row}}, stmt{`SET LOCAL SESSION AUTHORIZATION DEFAULT`, nil})
	for _, p := range post {
		steps = append(steps, stmt{p, nil})
	}
	for _, s := range steps {
		if _, err := tx.Exec(ctx, s.sql, s.args...); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// ieHeldErase runs the erasure as tappa_app in tenant's context inside h's open transaction.
func ieHeldErase(t *testing.T, h *ecHold, tenant, row uuid.UUID) int {
	t.Helper()
	if _, err := h.tx.Exec(context.Background(), `SELECT set_config('app.tenant_id', $1, true)`, tenant.String()); err != nil {
		t.Fatal(err)
	}
	return h.app(t, ieEraseMemberSQL, tenant, row)
}

// TestIdentityErase00186_AResetOpenedWhileTheIdentityIsErasedLeavesNoLiveLink (00102's S-1 for the erasure): a reset
// opened for the identity's address and the erasure of its last membership, each order made deterministic by a
// transaction held open (the waits are bounded by ecWaitFor's deadline): the open after the erasure answers 0 rows
// (its recipient is gone); the open before it is cancelled by it. Either way the anonymised identity keeps no live
// reset link. MUTATION: the erasure's reset advisory lock cut (inside the held transaction, the body restored before
// it commits) -> the open reads the old address before the erasure commits, waits on the identity's row, and its link
// outlives the erasure on the anonymised identity -- red.
func TestIdentityErase00186_AResetOpenedWhileTheIdentityIsErasedLeavesNoLiveLink(t *testing.T) {
	d, owner := appDB(t), ecOwner(t)
	ctx := context.Background()
	const (
		fn        = "public.identity_erase_member(uuid,uuid)"
		resetLock = "        PERFORM pg_catalog.pg_advisory_xact_lock(pg_catalog.hashtextextended('admin-identity-reset:' || v_identity::text, 0));\n"
	)
	live := func(w ieLive) int64 {
		return ecInt(t, owner, `SELECT count(*) FROM admin_identity_resets WHERE identity_id = $1 AND used_at IS NULL AND cancelled_at IS NULL`, w.ident)
	}
	anonymised := func(w ieLive) bool {
		return ecInt(t, owner, `SELECT count(*) FROM admin_identities WHERE id = $1 AND email::text = $2`, w.ident, "deleted-"+w.ident.String()+"@deleted.invalid") == 1
	}
	type opened struct {
		o   OpenedIdentityReset
		err error
	}
	open := func(w ieLive) chan opened {
		hash, done := opRandHex(t), make(chan opened, 1)
		go func() {
			o, err := d.OpenIdentityReset(ctx, w.ident, hash, time.Now().Add(time.Hour), w.email, 10*time.Second)
			done <- opened{o, err}
		}()
		return done
	}

	t.Run("erased first", func(t *testing.T) {
		w := newIELive(t, owner, true)
		h := ecBegin(t)
		if n := ieHeldErase(t, h, w.d, w.md); n != 1 {
			h.rollback(t)
			t.Fatalf("PREMISE: the erasure answered %d rows", n)
		}
		done := open(w)
		if !ecWaitFor(t, owner, "identity_open_reset") {
			h.rollback(t)
			<-done
			t.Fatal("the open never waited on the erasure")
		}
		h.commit(t)
		if r := <-done; !errors.Is(r.err, pgx.ErrNoRows) {
			t.Errorf("the open after the erasure answered %+v, %v; want pgx.ErrNoRows", r.o, r.err)
		}
		if !anonymised(w) {
			t.Fatal("PREMISE: the identity was not anonymised")
		}
		if n := live(w); n != 0 {
			t.Errorf("%d live reset links on the anonymised identity", n)
		}
	})
	t.Run("opened first", func(t *testing.T) {
		w := newIELive(t, owner, true)
		h := ecBegin(t)
		if n := h.app(t, `SELECT * FROM identity_open_reset($1, $2, now() + interval '1 hour', $3) WHERE issued`, w.ident, opRandHex(t), w.email); n != 1 {
			h.rollback(t)
			t.Fatalf("PREMISE: the open answered %d rows", n)
		}
		conn, done := ieConn(t), make(chan error, 1)
		go func() { done <- ieEraseCommitted(ctx, conn, w.d, w.md, nil, nil) }()
		if !ecWaitFor(t, owner, "identity_erase_member") {
			h.rollback(t)
			<-done
			t.Fatal("the erasure never waited on the open")
		}
		h.commit(t)
		if err := <-done; err != nil {
			t.Fatalf("the erasure after the open: %v", err)
		}
		if !anonymised(w) {
			t.Fatal("PREMISE: the identity was not anonymised")
		}
		if n := live(w); n != 0 {
			t.Errorf("%d live reset links on the anonymised identity (the open's link was not cancelled)", n)
		}
	})
	t.Run("mutation: no reset lock", func(t *testing.T) {
		w := newIELive(t, owner, true)
		orig, mutated := ecDef(t, owner, fn, resetLock, "")
		h := ecBegin(t, mutated)
		if n := ieHeldErase(t, h, w.d, w.md); n != 1 {
			h.rollback(t)
			t.Fatalf("PREMISE: the mutated erasure answered %d rows", n)
		}
		done := open(w)
		if !ecWaitFor(t, owner, "identity_open_reset") {
			h.rollback(t)
			<-done
			t.Fatal("PREMISE: without the lock the open did not even wait on the identity's row")
		}
		h.commit(t, orig) // the body restored in the same transaction: the mutation never commits
		r := <-done
		if r.err != nil || !r.o.Issued || live(w) != 1 {
			t.Errorf("MUTATION: without the reset lock the open answered %+v, %v and %d links live -- the lock is not what held the case", r.o, r.err, live(w))
		}
	})
}

// TestIdentityErase00186_AMembershipThatMovesUnderTheEraserIsRefused (the 40001 guard): the row's identity_id is
// read once without a lock and again under the row's lock. A link committed in between (the row was linked to
// nobody) or an unlink that clears identity_id (00072's refused shape: identity_id NULL, unlinked_at set; the row
// was linked) -- each held open by a second connection until the eraser waits on the row, with ecWaitFor's
// deadline -- makes the call exactly 40001, and nothing is written: the row keeps its address and status, the
// identity its address, the business no admin.erased row. MUTATION: the gate cut (in the eraser's own transaction,
// the body restored before it commits) -> the call completes and the row is written -- red.
func TestIdentityErase00186_AMembershipThatMovesUnderTheEraserIsRefused(t *testing.T) {
	owner := ecOwner(t)
	ctx := context.Background()
	const (
		fn   = "public.identity_erase_member(uuid,uuid)"
		gate = "    IF coalesce(v_locked = v_identity, v_locked IS NULL AND v_identity IS NULL) IS NOT TRUE THEN\n" +
			"        RAISE EXCEPTION 'identity_erase_member: the membership changed while it was being erased; run the erasure again'\n" +
			"            USING ERRCODE = 'serialization_failure';\n" +
			"    END IF;\n"
	)
	// race moves the row in a held transaction, lets the eraser (pre and post around its call) wait on it, commits
	// the move and returns the eraser's answer and whether the row, the identity and the audit were left alone.
	race := func(t *testing.T, linked bool, move string, withID bool, pre, post []string) (rowKept, identityKept bool, erased int64, err error) {
		w := newIELive(t, owner, linked)
		args := []any{w.md}
		if withID {
			args = append(args, w.ident)
		}
		h := ecBegin(t)
		if _, err := h.tx.Exec(ctx, move, args...); err != nil {
			h.rollback(t)
			t.Fatalf("PREMISE: the move: %v", err)
		}
		conn, done := ieConn(t), make(chan error, 1)
		go func() { done <- ieEraseCommitted(ctx, conn, w.d, w.md, pre, post) }()
		if !ecWaitFor(t, owner, "identity_erase_member") {
			h.rollback(t)
			<-done
			t.Fatal("the erasure never waited on the moving row")
		}
		h.commit(t)
		err = <-done
		rowKept = ecInt(t, owner, `SELECT count(*) FROM admin_users WHERE id = $1 AND email::text = $2 AND status = 'active'`, w.md, w.email) == 1
		identityKept = ecInt(t, owner, `SELECT count(*) FROM admin_identities WHERE id = $1 AND email::text = $2`, w.ident, w.email) == 1
		erased = ecInt(t, owner, `SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND action = 'admin.erased'`, w.d)
		return rowKept, identityKept, erased, err
	}
	for _, c := range []struct {
		name   string
		linked bool
		move   string
		withID bool
	}{
		{"linked meanwhile", false, `UPDATE admin_users SET identity_id = $2, linked_via = 'backfill', linked_at = now() WHERE id = $1`, true},
		{"unlinked meanwhile", true, `UPDATE admin_users SET identity_id = NULL, unlinked_at = now() WHERE id = $1`, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			rowKept, identityKept, erased, err := race(t, c.linked, c.move, c.withID, nil, nil)
			if code, _ := opCode(err); code != "40001" {
				t.Fatalf("the erasure over a row that moved answered %v, want SQLSTATE 40001", err)
			}
			if !rowKept {
				t.Error("the row was written")
			}
			if !identityKept {
				t.Error("the identity was written")
			}
			if erased != 0 {
				t.Errorf("%d admin.erased rows were written", erased)
			}
		})
		t.Run(c.name+"/mutation: no gate", func(t *testing.T) {
			orig, mutated := ecDef(t, owner, fn, gate, "")
			rowKept, _, _, err := race(t, c.linked, c.move, c.withID, []string{mutated}, []string{orig})
			if err != nil || rowKept {
				t.Errorf("MUTATION: without the gate the erasure answered %v and the row was kept %v -- want the row written, the gate is what held the case", err, rowKept)
			}
		})
	}
}
