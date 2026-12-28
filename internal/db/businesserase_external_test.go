package db_test

// businesserase_external_test.go -- Q13-S5 (M16-61): the business eraser (tenant.BusinessEraser) against COMMITTED
// identities, on the pool, beside a second eraser and beside an acceptance [H61-n]. It is here, in internal/db's test
// binary, because these rows are linked membership rows and identities that two connections must see: internal/db is
// the EXCLUSIVE side of the operator-tables lock (cmd/opadmin's tablesLockRowOutside: its sequential tests run one at a
// time, the Down walks among them), so nothing of this file is committed while a Down walk or a backfill test reads.
// Everything committed is taken back at the end (identities unlinked and deleted, invitations deleted); the
// businesses stay, as every fixture's do, each request ending completed or cancelled.
//
// NO HOOK, NO SLEEP DECIDES. The eraser is held at a known point by a lock the test holds: an owner transaction keeps a
// membership row's panel session FOR UPDATE, so the eraser's RevokeAdminSessionsForAdmin -- the statement right after
// identity_erase_member in the same transaction -- waits there, still holding that identity's locks (00186: its
// advisory key, the identity row, every membership row of it) and every lock the erasure's one transaction took
// before. The waits are read from pg_stat_activity and pg_locks, bounded.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/test/dbenv"
)

// bxDigest is a bcrypt-shaped digest at cost 12 for the seeded identities and rows.
var bxDigest = "$2a$12$" + strings.Repeat("q", 53)

func bxHex(t *testing.T) string {
	t.Helper()
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

func bxEmail(kind string) string { return "q13s5-" + kind + "-" + uuid.NewString() + "@example.test" }

// bxOwnerConn is an owner connection of its own, closed with the test.
func bxOwnerConn(t *testing.T) *pgx.Conn {
	t.Helper()
	dsn := os.Getenv("DATABASE_MIGRATE_URL")
	if dsn == "" {
		dbenv.Skip(t, "DATABASE_MIGRATE_URL not set; the eraser's races need committed identities (real Postgres required)")
	}
	c, err := pgx.Connect(context.Background(), dsn)
	if err != nil {
		t.Fatalf("connect as the owner: %v", err)
	}
	t.Cleanup(func() { _ = c.Close(context.Background()) })
	return c
}

// bxEraser is the product's eraser on the application pool (tappa_app), with the product's trail.
func bxEraser(t *testing.T) *tenant.BusinessEraser {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dbenv.Skip(t, "DATABASE_URL not set; the eraser runs on the application pool (real Postgres required)")
	}
	data, err := db.New(context.Background(), &config.Config{DatabaseURL: config.NewDSN(dsn)})
	if err != nil {
		t.Fatalf("db.New: %v", err)
	}
	t.Cleanup(data.Close)
	trail, err := audit.New(data)
	if err != nil {
		t.Fatalf("audit.New: %v", err)
	}
	e, err := tenant.NewBusinessEraser(data, trail, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func bxExec(t *testing.T, ctx context.Context, q interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}, sql string, args ...any) {
	t.Helper()
	if _, err := q.Exec(ctx, sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func bxText(t *testing.T, ctx context.Context, c *pgx.Conn, sql string, args ...any) string {
	t.Helper()
	var s string
	if err := c.QueryRow(ctx, sql, args...).Scan(&s); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return s
}

func bxInt(t *testing.T, ctx context.Context, c *pgx.Conn, sql string, args ...any) int64 {
	t.Helper()
	var n int64
	if err := c.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return n
}

// bxBusiness commits one business with an owner row of no identity; approved, it also commits an approved, open
// deletion request by that owner (cancelled at the end if a failed test leaves it open: 00186's Down refuses over it).
func bxBusiness(t *testing.T, ctx context.Context, owner *pgx.Conn, approved bool) (business, ownerRow, request uuid.UUID) {
	t.Helper()
	business, ownerRow = uuid.New(), uuid.New()
	bxExec(t, ctx, owner, `INSERT INTO tenants (id, name, vat_number, business_type, structure) VALUES ($1, 'Q13-S5 business', $2, 'restaurant', 'single')`,
		business, "VAT-Q13S5X-"+business.String())
	bxExec(t, ctx, owner, `INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role) VALUES ($1, $2, 'Q13-S5 Owner', $3, $4, 'owner')`,
		ownerRow, business, bxEmail("owner"), bxDigest)
	if !approved {
		return business, ownerRow, uuid.Nil
	}
	if err := owner.QueryRow(ctx, `INSERT INTO business_deletion_requests (tenant_id, requested_by, confirm_to)
	                               VALUES ($1, $2, 'erasure-owner@example.test') RETURNING id`, business, ownerRow).Scan(&request); err != nil {
		t.Fatalf("PREMISE: a deletion request: %v", err)
	}
	bxExec(t, ctx, owner, `UPDATE business_deletion_requests SET approved_at = now() WHERE id = $1`, request)
	t.Cleanup(func() {
		if _, err := owner.Exec(context.Background(), `UPDATE business_deletion_requests SET cancelled_at = clock_timestamp()
		                                              WHERE tenant_id = $1 AND completed_at IS NULL AND cancelled_at IS NULL`, business); err != nil {
			t.Errorf("cleanup the open request: %v", err)
		}
	})
	return business, ownerRow, request
}

// bxIdentity commits an identity, taken back at the end: its rows unlinked, its rows of every identity table deleted.
func bxIdentity(t *testing.T, ctx context.Context, owner *pgx.Conn, email string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := owner.QueryRow(ctx, `INSERT INTO admin_identities (email, password_hash) VALUES ($1, $2) RETURNING id`, email, bxDigest).Scan(&id); err != nil {
		t.Fatalf("an identity: %v", err)
	}
	t.Cleanup(func() {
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
	})
	return id
}

// bxMember commits a manager row of business linked to identity, and a live panel session of it; it returns the row and
// the session's id and token hash.
func bxMember(t *testing.T, ctx context.Context, owner *pgx.Conn, business uuid.UUID, email string, identity uuid.UUID) (row, session uuid.UUID, token string) {
	t.Helper()
	return bxMemberAs(t, ctx, owner, uuid.New(), business, email, identity)
}

// bxMemberAs is bxMember with the row's id chosen (the erasure erases a business's rows by id).
func bxMemberAs(t *testing.T, ctx context.Context, owner *pgx.Conn, row, business uuid.UUID, email string, identity uuid.UUID) (uuid.UUID, uuid.UUID, string) {
	t.Helper()
	var session uuid.UUID
	bxExec(t, ctx, owner, `INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role) VALUES ($1, $2, 'Q13-S5 Member', $3, $4, 'manager')`,
		row, business, email, bxDigest)
	bxExec(t, ctx, owner, `UPDATE admin_users SET identity_id = $2, linked_via = 'backfill', linked_at = now() WHERE id = $1`, row, identity)
	token := bxHex(t)
	if err := owner.QueryRow(ctx, `INSERT INTO admin_sessions (tenant_id, admin_user_id, token_hash) VALUES ($1, $2, $3) RETURNING id`,
		business, row, token).Scan(&session); err != nil {
		t.Fatalf("a panel session: %v", err)
	}
	return row, session, token
}

// bxHoldSessions holds the sessions FOR UPDATE on a transaction of conn until release: an eraser transaction that
// erases one of their rows waits in RevokeAdminSessionsForAdmin, still holding that row's identity's locks.
func bxHoldSessions(t *testing.T, ctx context.Context, conn *pgx.Conn, sessions ...uuid.UUID) (release func()) {
	t.Helper()
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range sessions {
		bxExec(t, ctx, tx, `SELECT 1 FROM admin_sessions WHERE id = $1 FOR UPDATE`, s)
	}
	done := false
	release = func() {
		if !done {
			done = true
			_ = tx.Rollback(context.Background())
		}
	}
	t.Cleanup(release)
	return release
}

// bxWaitsBehind waits, bounded, until a backend whose statement holds fragment waits on a lock that backend blocker
// holds (pg_blocking_pids: another package's test on the shared database never matches); it returns that backend's pid.
func bxWaitsBehind(t *testing.T, ctx context.Context, watcher *pgx.Conn, fragment string, blocker uint32) (uint32, bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		var pid int32
		err := watcher.QueryRow(ctx, `SELECT a.pid FROM pg_stat_activity AS a
		                              WHERE a.wait_event_type = 'Lock' AND strpos(a.query, $1) > 0 AND $2 = ANY (pg_blocking_pids(a.pid))
		                              LIMIT 1`, fragment, int32(blocker)).Scan(&pid)
		switch {
		case err == nil:
			return uint32(pid), true
		case !errors.Is(err, pgx.ErrNoRows):
			t.Fatalf("read pg_stat_activity: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	return 0, false
}

// bxPidWaits waits, bounded, until backend pid waits on a lock (an ungranted pg_locks row).
func bxPidWaits(t *testing.T, ctx context.Context, watcher *pgx.Conn, pid uint32) bool {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if bxInt(t, ctx, watcher, `SELECT count(*) FROM pg_locks WHERE pid = $1 AND NOT granted`, int32(pid)) > 0 {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return false
}

type bxRun struct {
	out tenant.BusinessErasure
	err error
}

// bxOrdered is two fresh uuids, the smaller first (uuid byte order, Postgres's).
func bxOrdered() (lo, hi uuid.UUID) {
	lo, hi = uuid.New(), uuid.New()
	if string(lo[:]) > string(hi[:]) {
		lo, hi = hi, lo
	}
	return lo, hi
}

// TestBusinessEraserDB_TwoErasuresSharingIdentitiesBothComplete (constraint 2, coordinator decision: the erasure is ONE
// transaction, its membership rows by id): businesses A and B, each with an approved request, share identities X and Y
// (a membership of each in both), and the row ids are chosen so A erases X first and B erases Y first -- the opposite
// orders. A's eraser is held after X (bxHoldSessions), B's takes Y and waits on X; released, A asks for Y: a cycle,
// and Postgres refuses one with 40P01. That one rolls back whole and its retry runs after the other committed. Both
// complete -- exactly one retry between them -- and both identities end anonymised (no live link left).
// CONTROL: the same opposite orders without the retry -- two member calls in one transaction each, on two connections
// -- give exactly one 40P01: the deadlock the retry absorbs is real.
func TestBusinessEraserDB_TwoErasuresSharingIdentitiesBothComplete(t *testing.T) {
	ctx := context.Background()
	owner, blocker, watcher := bxOwnerConn(t), bxOwnerConn(t), bxOwnerConn(t)
	a, _, ra := bxBusiness(t, ctx, owner, true)
	b, _, rb := bxBusiness(t, ctx, owner, true)
	emailX, emailY := bxEmail("x"), bxEmail("y")
	x, y := bxIdentity(t, ctx, owner, emailX), bxIdentity(t, ctx, owner, emailY)
	aX, aY := bxOrdered() // A: X before Y
	bY, bX := bxOrdered() // B: Y before X
	_, heldAX, _ := bxMemberAs(t, ctx, owner, aX, a, emailX, x)
	bxMemberAs(t, ctx, owner, aY, a, emailY, y)
	bxMemberAs(t, ctx, owner, bY, b, emailY, y)
	bxMemberAs(t, ctx, owner, bX, b, emailX, x)
	// The owner rows (no identity) are erased too; whatever their place in the order, they take no identity lock.
	e1, e2 := bxEraser(t), bxEraser(t)
	release := bxHoldSessions(t, ctx, blocker, heldAX)
	d1, d2 := make(chan bxRun, 1), make(chan bxRun, 1)
	go func() { out, err := e1.Erase(ctx, a, ra); d1 <- bxRun{out, err} }()
	first, held := bxWaitsBehind(t, ctx, watcher, "RevokeAdminSessionsForAdmin", blocker.PgConn().PID())
	if !held {
		release()
		t.Fatal("PREMISE: A's eraser is not held after X")
	}
	go func() { out, err := e2.Erase(ctx, b, rb); d2 <- bxRun{out, err} }()
	_, waited := bxWaitsBehind(t, ctx, watcher, "identity_erase_member", first)
	release()
	if !waited {
		t.Error("B's eraser did not wait on X, which A's eraser holds -- the race was not run")
	}
	attempts := 0
	for i, d := range []chan bxRun{d1, d2} {
		select {
		case r := <-d:
			if r.err != nil || r.out.Attempts > 2 || r.out.Transactions != 1 {
				t.Errorf("eraser %d: %v after %d attempts, %d committed -- want completion, at most one retry", i+1, r.err, r.out.Attempts, r.out.Transactions)
			}
			attempts += r.out.Attempts
		case <-time.After(60 * time.Second):
			t.Fatalf("eraser %d did not finish", i+1)
		}
	}
	// The opposite orders deadlock for certain once A asks for Y: one 40P01, one retry -- three attempts in all.
	if attempts != 3 {
		t.Errorf("%d attempts in all, want exactly 3 (one deadlock, one retry)", attempts)
	}
	for _, id := range []uuid.UUID{x, y} {
		if e := bxText(t, ctx, owner, `SELECT email::text FROM admin_identities WHERE id = $1`, id); e != "deleted-"+id.String()+"@deleted.invalid" {
			t.Errorf("identity %v is %q after both erasures, want anonymised", id, e)
		}
	}
	for _, r := range []struct {
		business, request uuid.UUID
	}{{a, ra}, {b, rb}} {
		if n := bxInt(t, ctx, owner, `SELECT count(*) FROM business_deletion_requests WHERE tenant_id = $1 AND id = $2 AND completed_at IS NOT NULL`,
			r.business, r.request); n != 1 {
			t.Errorf("business %v's request is not completed", r.business)
		}
	}

	t.Run("CONTROL: without the retry, the opposite orders give one 40P01", func(t *testing.T) {
		c, _, _ := bxBusiness(t, ctx, owner, true)
		d, _, _ := bxBusiness(t, ctx, owner, true)
		var cRows, dRows []uuid.UUID
		for _, kind := range []string{"p", "q"} {
			email := bxEmail(kind)
			id := bxIdentity(t, ctx, owner, email)
			cr, _, _ := bxMember(t, ctx, owner, c, email, id)
			dr, _, _ := bxMember(t, ctx, owner, d, email, id)
			cRows, dRows = append(cRows, cr), append(dRows, dr)
		}
		connA, connB := bxOwnerConn(t), bxOwnerConn(t)
		begin := func(conn *pgx.Conn, business uuid.UUID) pgx.Tx {
			tx, err := conn.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
			bxExec(t, ctx, tx, `SET LOCAL lock_timeout = '30s'`)
			bxExec(t, ctx, tx, `SELECT set_config('app.tenant_id', $1, true)`, business.String())
			bxExec(t, ctx, tx, `SET LOCAL SESSION AUTHORIZATION tappa_app`)
			return tx
		}
		txA, txB := begin(connA, c), begin(connB, d)
		const call = `SELECT public.identity_erase_member($1, $2)`
		bxExec(t, ctx, txA, call, c, cRows[0]) // A: identity p first
		bxExec(t, ctx, txB, call, d, dRows[1]) // B: identity q first
		type res struct {
			who string
			err error
		}
		out := make(chan res, 2)
		go func() { _, err := txA.Exec(ctx, call, c, cRows[1]); out <- res{"A", err} }()
		if !bxPidWaits(t, ctx, watcher, connA.PgConn().PID()) {
			t.Fatal("PREMISE: A does not wait on B's identity")
		}
		go func() { _, err := txB.Exec(ctx, call, d, dRows[0]); out <- res{"B", err} }()
		first := <-out
		if first.err != nil {
			if first.who == "A" {
				_ = txA.Rollback(ctx)
			} else {
				_ = txB.Rollback(ctx)
			}
		}
		second := <-out
		dead := 0
		for _, r := range []res{first, second} {
			var pe *pgconn.PgError
			if errors.As(r.err, &pe) && pe.Code == "40P01" {
				dead++
			}
		}
		if dead != 1 {
			t.Errorf("the opposite orders gave %v and %v, want exactly one 40P01", first.err, second.err)
		}
	})
}

// TestBusinessEraserDB_AnAcceptanceAndTheEraserInEitherOrder [H61-n]: a person whose only membership is in the business
// being deleted accepts, at the same moment, an invitation to another business. (a) The acceptance holds the identity
// first: the eraser waits, then keeps the identity (it has a live link now) and the accepted membership stays. (b) The
// eraser holds it first: the acceptance waits, then is refused (no row) and no membership is born on the anonymised
// identity. The eraser completes both times, on its first attempt.
func TestBusinessEraserDB_AnAcceptanceAndTheEraserInEitherOrder(t *testing.T) {
	ctx := context.Background()
	type world struct {
		owner, connA, watch    *pgx.Conn
		deleted, other         uuid.UUID
		ident, member, session uuid.UUID
		email, token, invite   string
		request                uuid.UUID
	}
	newWorld := func(t *testing.T) world {
		w := world{owner: bxOwnerConn(t), connA: bxOwnerConn(t), watch: bxOwnerConn(t), email: bxEmail("accepting"), invite: bxHex(t)}
		var otherOwner uuid.UUID
		w.deleted, _, w.request = bxBusiness(t, ctx, w.owner, true)
		w.other, otherOwner, _ = bxBusiness(t, ctx, w.owner, false)
		w.ident = bxIdentity(t, ctx, w.owner, w.email)
		w.member, w.session, w.token = bxMember(t, ctx, w.owner, w.deleted, w.email, w.ident)
		bxExec(t, ctx, w.owner, `INSERT INTO admin_invites (tenant_id, email, full_name, role, token_hash, invited_by, expires_at)
		                         VALUES ($1, $2, 'Accepting Person', 'manager', $3, $4, now() + interval '1 day')`,
			w.other, w.email, w.invite, otherOwner)
		// 00077's Down refuses while any invitation exists.
		t.Cleanup(func() {
			for _, b := range []uuid.UUID{w.deleted, w.other} {
				if _, err := w.owner.Exec(context.Background(), `DELETE FROM admin_invites WHERE tenant_id = $1`, b); err != nil {
					t.Errorf("cleanup the invitations: %v", err)
				}
			}
		})
		return w
	}
	acceptTx := func(t *testing.T, w world) pgx.Tx {
		tx, err := w.connA.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
		bxExec(t, ctx, tx, `SET LOCAL lock_timeout = '30s'`)
		bxExec(t, ctx, tx, `SET LOCAL SESSION AUTHORIZATION tappa_app`)
		return tx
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
	inOther := func(t *testing.T, w world) int64 {
		return bxInt(t, ctx, w.owner, `SELECT count(*) FROM admin_users WHERE tenant_id = $1 AND identity_id = $2 AND unlinked_at IS NULL AND status = 'active'`,
			w.other, w.ident)
	}
	identityEmail := func(t *testing.T, w world) string {
		return bxText(t, ctx, w.owner, `SELECT email::text FROM admin_identities WHERE id = $1`, w.ident)
	}
	erasedMember := func(t *testing.T, w world) int64 {
		return bxInt(t, ctx, w.owner, `SELECT count(*) FROM admin_users WHERE id = $1 AND status = 'disabled' AND unlinked_at IS NOT NULL
		                               AND email::text = 'deleted-' || id::text || '@deleted.invalid'`, w.member)
	}

	t.Run("the acceptance first", func(t *testing.T) {
		w := newWorld(t)
		tx := acceptTx(t, w)
		if n, err := accept(tx, w); err != nil || n != 1 {
			t.Fatalf("PREMISE: the acceptance answered %d rows, %v", n, err)
		}
		e := bxEraser(t)
		done := make(chan bxRun, 1)
		go func() { out, err := e.Erase(ctx, w.deleted, w.request); done <- bxRun{out, err} }()
		_, waited := bxWaitsBehind(t, ctx, w.watch, "identity_erase_member", w.connA.PgConn().PID())
		if err := tx.Commit(ctx); err != nil {
			t.Fatalf("the acceptance commits: %v", err)
		}
		if r := <-done; r.err != nil || r.out.Attempts != 1 {
			t.Fatalf("the eraser: %v after %d attempts", r.err, r.out.Attempts)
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
		if erasedMember(t, w) != 1 {
			t.Error("the deleted business's membership is not erased")
		}
	})
	t.Run("the eraser first", func(t *testing.T) {
		w := newWorld(t)
		blocker := bxOwnerConn(t)
		release := bxHoldSessions(t, ctx, blocker, w.session)
		e := bxEraser(t)
		done := make(chan bxRun, 1)
		go func() { out, err := e.Erase(ctx, w.deleted, w.request); done <- bxRun{out, err} }()
		if _, held := bxWaitsBehind(t, ctx, w.watch, "RevokeAdminSessionsForAdmin", blocker.PgConn().PID()); !held {
			release()
			t.Fatal("PREMISE: the eraser is not held after the membership's call")
		}
		tx := acceptTx(t, w)
		type res struct {
			n   int
			err error
		}
		accepted := make(chan res, 1)
		go func() { n, err := accept(tx, w); accepted <- res{n, err} }()
		waited := bxPidWaits(t, ctx, w.watch, w.connA.PgConn().PID())
		release()
		if r := <-done; r.err != nil || r.out.Attempts != 1 {
			t.Fatalf("the eraser: %v after %d attempts", r.err, r.out.Attempts)
		}
		r := <-accepted
		if !waited {
			t.Error("the acceptance did not wait on the eraser's identity lock -- the race was not run")
		}
		if r.err != nil || r.n != 0 {
			t.Errorf("the acceptance after the erasure: %d rows, %v -- want refused (no row)", r.n, r.err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		if e := identityEmail(t, w); e != "deleted-"+w.ident.String()+"@deleted.invalid" {
			t.Errorf("the identity is %q, want anonymised", e)
		}
		if n := inOther(t, w); n != 0 {
			t.Errorf("a membership was born on the erased identity (%d)", n)
		}
		if erasedMember(t, w) != 1 {
			t.Error("the deleted business's membership is not erased")
		}
	})
}

// TestBusinessEraserDB_ARefusedRowAndARenewedInvitationInEitherOrder [H61-n, B7-M3a]: business A -- approved and
// suspended, as the operator's approval leaves it -- holds a refused membership row of identity X's address (no
// identity, unlinked_at set) and a pending re-invitation to that address; X has a live membership and session in
// business B. The acceptance (00085's identity_accept_invite) and the eraser race in both orders. Either way: the
// eraser completes on its first attempt (the invitations are erased after every member, so no cycle), the acceptance
// returns no row (A is suspended -- adminauth's ErrInviteNotNow), the invitation ends cancelled with the placeholders,
// no new membership row is born in A, and X is kept with its live link in B.
func TestBusinessEraserDB_ARefusedRowAndARenewedInvitationInEitherOrder(t *testing.T) {
	ctx := context.Background()
	type world struct {
		owner, connA, watch      *pgx.Conn
		a, b, request            uuid.UUID
		ident, refused, inB      uuid.UUID
		refusedSession           uuid.UUID
		email, token, inviteHash string
	}
	newWorld := func(t *testing.T) world {
		w := world{owner: bxOwnerConn(t), connA: bxOwnerConn(t), watch: bxOwnerConn(t), email: bxEmail("renewed"), inviteHash: bxHex(t)}
		var ownerA uuid.UUID
		w.a, ownerA, w.request = bxBusiness(t, ctx, w.owner, true)
		bxExec(t, ctx, w.owner, `UPDATE tenants SET suspended_at = now(), suspension_reason = 'customer_request' WHERE id = $1`, w.a)
		w.b, _, _ = bxBusiness(t, ctx, w.owner, false)
		w.ident = bxIdentity(t, ctx, w.owner, w.email)
		w.inB, _, w.token = bxMember(t, ctx, w.owner, w.b, w.email, w.ident)
		// The refused row: X's address, no identity, unlinked_at set (00085's "refused" shape), with a panel session the
		// eraser-first order holds.
		w.refused = uuid.New()
		bxExec(t, ctx, w.owner, `INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role) VALUES ($1, $2, 'Q13-S5 Refused', $3, $4, 'manager')`,
			w.refused, w.a, w.email, bxDigest)
		bxExec(t, ctx, w.owner, `UPDATE admin_users SET unlinked_at = now() WHERE id = $1`, w.refused)
		if err := w.owner.QueryRow(ctx, `INSERT INTO admin_sessions (tenant_id, admin_user_id, token_hash) VALUES ($1, $2, $3) RETURNING id`,
			w.a, w.refused, bxHex(t)).Scan(&w.refusedSession); err != nil {
			t.Fatalf("the refused row's session: %v", err)
		}
		bxExec(t, ctx, w.owner, `INSERT INTO admin_invites (tenant_id, email, full_name, role, token_hash, invited_by, expires_at)
		                         VALUES ($1, $2, 'Renewed Person', 'manager', $3, $4, now() + interval '1 day')`, w.a, w.email, w.inviteHash, ownerA)
		// 00077's Down refuses while any invitation exists.
		t.Cleanup(func() {
			for _, b := range []uuid.UUID{w.a, w.b} {
				if _, err := w.owner.Exec(context.Background(), `DELETE FROM admin_invites WHERE tenant_id = $1`, b); err != nil {
					t.Errorf("cleanup the invitations: %v", err)
				}
			}
		})
		return w
	}
	acceptTx := func(t *testing.T, w world) pgx.Tx {
		tx, err := w.connA.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
		bxExec(t, ctx, tx, `SET LOCAL lock_timeout = '30s'`)
		bxExec(t, ctx, tx, `SET LOCAL SESSION AUTHORIZATION tappa_app`)
		return tx
	}
	accept := func(tx pgx.Tx, w world) (int, error) {
		rows, err := tx.Query(ctx, `SELECT * FROM identity_accept_invite($1, $2)`, w.inviteHash, w.token)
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
	outcome := func(t *testing.T, w world) {
		t.Helper()
		if n := bxInt(t, ctx, w.owner, `SELECT count(*) FROM admin_invites WHERE tenant_id = $1 AND cancelled_at IS NOT NULL AND used_at IS NULL
		                                AND full_name = $2 AND email::text = 'deleted-' || id::text || '@deleted.invalid'`, w.a, tenant.ErasedName); n != 1 {
			t.Errorf("the re-invitation is not cancelled with the placeholders (%d)", n)
		}
		if n := bxInt(t, ctx, w.owner, `SELECT count(*) FROM admin_users WHERE tenant_id = $1`, w.a); n != 2 {
			t.Errorf("business A has %d membership rows, want its owner and the refused row", n)
		}
		if n := bxInt(t, ctx, w.owner, `SELECT count(*) FROM admin_users WHERE tenant_id = $1 AND id = $2 AND identity_id IS NULL AND status = 'disabled'
		                                AND email::text = 'deleted-' || id::text || '@deleted.invalid'`, w.a, w.refused); n != 1 {
			t.Error("the refused row is not erased, or it was linked")
		}
		if e := bxText(t, ctx, w.owner, `SELECT email::text FROM admin_identities WHERE id = $1`, w.ident); e != w.email {
			t.Errorf("identity X is %q, want kept (it has a live link in B)", e)
		}
		if n := bxInt(t, ctx, w.owner, `SELECT count(*) FROM admin_users WHERE tenant_id = $1 AND id = $2 AND identity_id = $3 AND unlinked_at IS NULL
		                                AND status = 'active'`, w.b, w.inB, w.ident); n != 1 {
			t.Error("X's membership in B changed")
		}
		if n := bxInt(t, ctx, w.owner, `SELECT count(*) FROM business_deletion_requests WHERE tenant_id = $1 AND id = $2 AND completed_at IS NOT NULL`,
			w.a, w.request); n != 1 {
			t.Error("A's request is not completed")
		}
	}

	t.Run("the acceptance first", func(t *testing.T) {
		w := newWorld(t)
		tx := acceptTx(t, w)
		if n, err := accept(tx, w); err != nil || n != 0 {
			t.Fatalf("the acceptance in a suspended business: %d rows, %v -- want none", n, err)
		}
		// Its transaction stays open, holding the refused row and the invitation FOR UPDATE.
		e := bxEraser(t)
		done := make(chan bxRun, 1)
		go func() { out, err := e.Erase(ctx, w.a, w.request); done <- bxRun{out, err} }()
		_, waited := bxWaitsBehind(t, ctx, w.watch, "identity_erase_member", w.connA.PgConn().PID())
		if err := tx.Commit(ctx); err != nil {
			t.Fatalf("the acceptance commits: %v", err)
		}
		if r := <-done; r.err != nil || r.out.Attempts != 1 {
			t.Fatalf("the eraser: %v after %d attempts, want completion on the first", r.err, r.out.Attempts)
		}
		if !waited {
			t.Error("the eraser did not wait on the acceptance's lock of the refused row -- the race was not run")
		}
		outcome(t, w)
	})
	t.Run("the eraser first", func(t *testing.T) {
		w := newWorld(t)
		blocker := bxOwnerConn(t)
		release := bxHoldSessions(t, ctx, blocker, w.refusedSession)
		e := bxEraser(t)
		done := make(chan bxRun, 1)
		go func() { out, err := e.Erase(ctx, w.a, w.request); done <- bxRun{out, err} }()
		if _, held := bxWaitsBehind(t, ctx, w.watch, "RevokeAdminSessionsForAdmin", blocker.PgConn().PID()); !held {
			release()
			t.Fatal("PREMISE: the eraser is not held after the refused row's call")
		}
		tx := acceptTx(t, w)
		type res struct {
			n   int
			err error
		}
		accepted := make(chan res, 1)
		go func() { n, err := accept(tx, w); accepted <- res{n, err} }()
		waited := bxPidWaits(t, ctx, w.watch, w.connA.PgConn().PID())
		release()
		if r := <-done; r.err != nil || r.out.Attempts != 1 {
			t.Fatalf("the eraser: %v after %d attempts, want completion on the first", r.err, r.out.Attempts)
		}
		r := <-accepted
		if !waited {
			t.Error("the acceptance did not wait on the eraser's lock of the refused row -- the race was not run")
		}
		if r.err != nil || r.n != 0 {
			t.Errorf("the acceptance after the erasure: %d rows, %v -- want none", r.n, r.err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		outcome(t, w)
	})
}
