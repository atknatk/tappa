package db

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// adminbackfill_test.go -- migration 00073 (M14-06, ADR 0031 §5.8) against real Postgres: the
// backfill that gives every filled e-mail group of admin_users one identity and links the group's
// oldest ACTIVE row (else its oldest) to it; its role assertion, its closing assertion with the
// empty-database exemption (R11), its digest guard, its idempotency and its Down.
//
// 🔴 NOTHING HERE COMMITS. Every case runs the file's sections in a savepoint of bfTx's transaction
// and rolls it back -- 00069's Down refuses while an identity exists, so a committed fixture would
// lock every development database's Down walk. The savepoints are kept short on purpose: the
// backfill locks every candidate row of the shared database FOR UPDATE (committed rows of other
// packages included), and a row lock taken in a savepoint is released when the savepoint rolls
// back.
//
// bfTx is READ COMMITTED, not opTx's REPEATABLE READ: the backfill locks committed rows FOR UPDATE,
// and under REPEATABLE READ a row another package's test updated after this transaction's snapshot
// would answer 40001 -- a flake that says nothing about the file.

const bfFile = "00073_backfill_admin_identities.sql"

func bfTx(t *testing.T) (context.Context, pgx.Tx) {
	t.Helper()
	guard := newBfUpgradeGuard(t, opOwnerDSN(t), "admin_users") // created first: its cleanups run after the transaction's (LIFO)
	return bfTxOpen(t, guard, func(ctx context.Context, tx pgx.Tx) {
		if _, err := tx.Exec(ctx, `LOCK TABLE admin_users IN EXCLUSIVE MODE`); err != nil {
			t.Fatalf("lock admin_users: %v", err)
		}
	})
}

// bfTxForDDL is bfTx for a test that changes admin_users' definition (an ALTER TABLE: ACCESS
// EXCLUSIVE). It takes ACCESS EXCLUSIVE as the table's FIRST lock, through lockForDowns, instead of
// EXCLUSIVE: asking for it on top of a held EXCLUSIVE is an UPGRADE, and a session that has read
// admin_users (ACCESS SHARE) and then asks for ROW SHARE (an FK check, FOR NO KEY UPDATE) waits on our
// EXCLUSIVE while we wait on its ACCESS SHARE -- 40P01 (the third test-infra card's re-audit; measured:
// TestAdminBackfill00073_ADigestTheIdentityRefusesStopsItByCount beside a read-then-FOR-NO-KEY-UPDATE
// loop, 3 of 3 deadlocked with the upgrade). ACCESS EXCLUSIVE keeps every writer out as EXCLUSIVE does.
func bfTxForDDL(t *testing.T) (context.Context, pgx.Tx) {
	t.Helper()
	return bfTxLocking(t, func(ctx context.Context, tx pgx.Tx) {
		lockForDowns(t, ctx, tx, []string{"admin_users"})
	})
}

// bfTxAccessExclusive is bfTxForDDL with one blocking LOCK instead of lockForDowns' NOWAIT tries:
// ACCESS EXCLUSIVE as admin_users' first lock again (never an upgrade), waiting in the table's queue.
// The wait gets lockForDowns' budget (90 s: a reader may be a whole test's open transaction), then
// bfLockTimeout. T185 added it because a miss in lockNowait left the test inside a subtransaction, and
// bfTxForDDL failed both identity exercise tests at "M14-08 create for signup: 0 rows". T191 ended that
// (lockUndoSavepoint): measured beside a loop that only reads admin_users, the three users of this
// helper on bfTxForDDL went from red, 3 runs of 3, to green, 2 full runs of 2 (a third stopped at the
// measurement's own 180 s). So it is no longer NEEDED, and the two could be one; they stay two because
// merging them would only rewrite green tests.
func bfTxAccessExclusive(t *testing.T) (context.Context, pgx.Tx) {
	t.Helper()
	return bfTxLocking(t, func(ctx context.Context, tx pgx.Tx) {
		for _, q := range []string{
			`SET LOCAL lock_timeout = '90s'`,
			`LOCK TABLE admin_users IN ACCESS EXCLUSIVE MODE`,
			`SET LOCAL lock_timeout = '` + bfLockTimeout + `'`,
		} {
			if _, err := tx.Exec(ctx, q); err != nil {
				t.Fatalf("%s: %v", q, err)
			}
		}
	})
}

// bfTxLocking opens bfTx's transaction and takes admin_users' table lock with lock.
func bfTxLocking(t *testing.T, lock func(ctx context.Context, tx pgx.Tx)) (context.Context, pgx.Tx) {
	t.Helper()
	return bfTxOpen(t, nil, lock)
}

// bfTxOpen is bfTxLocking; a non-nil guard is armed once lock has returned (bfTx's EXCLUSIVE).
func bfTxOpen(t *testing.T, guard *bfUpgradeGuard, lock func(ctx context.Context, tx pgx.Tx)) (context.Context, pgx.Tx) {
	t.Helper()
	dsn := opOwnerDSN(t)
	// THE TEST'S THREE MINUTES START ONCE THE LOCK IS HELD (M14-09's third-eye audit): the wait for
	// the operator-tables lock runs on its own, longer context, because the packages that hold it
	// SHARED keep it for a whole test -- ~120 s for a cost-12 HTTP timing sample under -race -- and a
	// wait counted against the test's own budget left the Downs' table locks too little of it.
	lockCtx, lockCancel := context.WithTimeout(context.Background(), opLockWait)
	t.Cleanup(lockCancel)
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("parse the owner connection string: %v", err)
	}
	cfg.RuntimeParams["application_name"] = opAppName(t)
	conn, err := pgx.ConnectConfig(lockCtx, cfg)
	if err != nil {
		t.Fatalf("connect as the owner: %v", err)
	}
	t.Cleanup(func() {
		if err := conn.Close(context.Background()); err != nil {
			t.Logf("close owner connection: %v", err)
		}
	})
	// The operator-tables test lock, EXCLUSIVE like opTx's (M14-07's audit): the backfill reads and
	// locks every committed admin_users row of the shared database, and another package's committed
	// identity world (internal/adminauth's, which holds the lock SHARED) made its postcondition and
	// its Down see identities that are not its own -- measured as FAILs when the two ran in parallel.
	if _, err := conn.Exec(lockCtx, `SELECT pg_advisory_lock(hashtext($1))`, operatorTablesTestLock); err != nil {
		t.Fatalf("operator-tables test lock: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	t.Cleanup(cancel)
	tx, err := conn.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		t.Fatalf("BEGIN: %v", err)
	}
	t.Cleanup(func() {
		if err := tx.Rollback(context.Background()); err != nil && !errors.Is(err, pgx.ErrTxClosed) {
			t.Logf("rollback: %v", err)
		}
	})
	if _, err := tx.Exec(ctx, `SET LOCAL lock_timeout = '`+bfLockTimeout+`'`); err != nil {
		t.Fatalf("set lock_timeout: %v", err)
	}
	// No other session may commit an admin_users row while the test runs (the third test-infra card's
	// audit, measured): the advisory lock keeps out the packages that take it, but a dozen others commit
	// plain admin rows without it (cmd/opadmin's tablesLockRowOutside), and the backfill reads every
	// committed row (READ COMMITTED) -- TestAdminBackfill00073_TheClosingAssertion beside a ~200/s plain
	// INSERT loop failed 8 runs of 8 ("7-40 identities born from no filled e-mail"), 8 of 8 passed with
	// this lock. EXCLUSIVE, not SHARE (M14-09's third-eye audit): SHARE let a sign-in take its row lock
	// (SELECT ... FOR NO KEY UPDATE takes ROW SHARE, which SHARE admits) and then wait on this table lock
	// for its UPDATE, while the backfill waited on that row -- 40P01 / 55P03 against
	// TestIssue_ConcurrentSignInsOfOneAdminDoNotDeadlock, 6 rounds of 6. EXCLUSIVE also refuses ROW
	// SHARE, so such a sign-in waits before it holds anything; plain reads still pass. A writer waits
	// for the test's transaction; this lock waits at most lock_timeout for a writer already open. A test
	// that needs a stronger lock on admin_users takes it here, first (bfTxForDDL): never as an upgrade
	// (TestAdminBackfill00073_NoTestUpgradesItsTableLock reads this file; bfUpgradeGuard, at run time,
	// every bfTx test).
	lock(ctx, tx)
	if guard != nil {
		guard.arm(t, ctx, tx)
	}
	return ctx, tx
}

// bfUpgradeGuard is the run-time half of "a bfTx test never upgrades its table lock" (T185, T191): a
// connection of its own holds ACCESS SHARE on admin_users in an open transaction for the whole test.
// That mode conflicts with ACCESS EXCLUSIVE and with nothing else, so bfTx's EXCLUSIVE and all a test
// may do beside it pass untouched, while a request for ACCESS EXCLUSIVE from the test's transaction --
// the upgrade bfTxForDDL's comment describes, which deadlocks (40P01) beside a session that read the
// table and then asks for a row lock -- cannot be granted: it WAITS, on any path, until its
// lock_timeout fails the statement. While it waits a poller sees it in pg_locks, and the test's cleanup
// fails the test naming the statement, even if the test swallowed the 55P03.
//
// WHY NOT LOOK AT WHAT THE TRANSACTION HOLDS, as this guard first did after every traced statement:
// measured (T191), an upgrade through PgConn().Exec (opRunSection, afRun) was not traced, and one in a
// section that goes on to fail was gone by the next look -- an aborted subtransaction releases its locks
// when the error happens, not at ROLLBACK TO. Here the lock is never granted, so no path and no rollback
// can hide it. Reached so far: a helper in another file
// (TestAdminBackfill00073_NoTestUpgradesItsTableLock reads only that file; two identity exercise tests
// upgraded through identityExerciseSteps, CI runs 41313723393 and 41318525388), a statement built at
// run time, a migration section, a Batch, a DO block that catches lock_not_available
// (locksavepoint_test.go's bfGuardCase drives each).
//
// WHY THE LOCK IS TAKEN AFTER bfTx's OWN. Before it, an ACCESS EXCLUSIVE request from another session
// queued on this connection would put bfTx's EXCLUSIVE behind itself, and this connection does not let go
// until bfTx's test ends: a wait no deadlock check can see. Taken after, the same request queues on
// bfTx's lock and this one queues behind it, bounded by bfGuardLockTimeout and failing by name. No other
// session's wait grows: bfTx's EXCLUSIVE keeps every ACCESS EXCLUSIVE out already, for as long.
// bfTxForDDL and bfTxAccessExclusive carry no guard: ACCESS EXCLUSIVE is their first lock, and a guard
// would block it.
//
// STILL BLIND, by name:
//   - a request that never waits, or not for long: LOCK ... NOWAIT whose 55P03 the test swallows, or a
//     wait that ends between two reads of pg_locks. That gap is bfGuardPoll plus the read's round trip,
//     so it has no fixed bound and grows under load. Never granted, so it deadlocks nothing and changes
//     nothing the test reads; a test that needs the lock goes red by itself (lockForDowns on bfTx: its
//     90 s, then "still busy").
//   - an early deadlock: a session that read the table is already queued on bfTx's lock, so the request
//     fails with 40P01 at once, before it joins the queue (PostgreSQL's ProcSleep, no deadlock_timeout).
//     Measured (T191): an upgrade whose error the test swallows, beside a read-then-row-lock loop, stayed
//     green 3 runs of 3, and red with no such session. The statement's own error is the signal there.
//   - other tables: only admin_users' lock is the one bfTx exists to hold.
//
// MUTANT (measured): TestIdentityDefiner_EveryGrantIsUsed back on bfTx -- red with no other session
// running, naming the ALTER.
type bfUpgradeGuard struct {
	table    string
	side     *pgx.Conn
	report   func(format string, args ...any)
	armed    bool
	finished bool
	stop     chan struct{}
	done     chan struct{}
	found    atomic.Pointer[string]
}

// bfGuardPoll is the guard's pause between two reads of pg_locks. A wait is seen only if it outlasts the
// pause plus the read's round trip, which has no fixed bound under load; the shortest waits on the table
// are lockInTurn's 200 ms and the migration sections' 1 s. bfGuardLockTimeout bounds its own LOCK.
const (
	bfGuardPoll        = 50 * time.Millisecond
	bfGuardLockTimeout = "30s"
)

func newBfUpgradeGuard(t *testing.T, dsn, table string) *bfUpgradeGuard {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	side, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("bfTx's upgrade guard: connect: %v", err)
	}
	g := &bfUpgradeGuard{table: table, side: side, report: t.Errorf, stop: make(chan struct{}), done: make(chan struct{})}
	t.Cleanup(func() {
		if err := side.Close(context.Background()); err != nil {
			t.Logf("close the upgrade guard's connection: %v", err)
		}
	})
	t.Cleanup(g.finish)
	return g
}

// finish ends the guard, once, and reports what it saw. The test's cleanup calls it, which is what turns
// a seen upgrade into a red test.
func (g *bfUpgradeGuard) finish() {
	if g.finished {
		return
	}
	g.finished = true
	g.halt()
	if f := g.found.Load(); f != nil {
		g.report("bfTx's transaction holds %s IN EXCLUSIVE MODE and asked for ACCESS EXCLUSIVE "+
			"(an upgrade: the 40P01 bfTxForDDL describes) -- open this test with bfTxForDDL or "+
			"bfTxAccessExclusive instead. First seen during: %s", g.table, *f)
	}
}

// arm takes the guard's lock and starts the poller, once bfTx's own EXCLUSIVE lock is held.
func (g *bfUpgradeGuard) arm(t *testing.T, ctx context.Context, tx pgx.Tx) {
	t.Helper()
	var pid uint32
	if err := tx.QueryRow(ctx, `SELECT pg_catalog.pg_backend_pid()`).Scan(&pid); err != nil {
		t.Fatalf("bfTx's upgrade guard: backend pid: %v", err)
	}
	lockCtx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	for _, q := range []string{
		`BEGIN`,
		`SET LOCAL lock_timeout = '` + bfGuardLockTimeout + `'`,
		`LOCK TABLE public.` + g.table + ` IN ACCESS SHARE MODE`,
	} {
		if _, err := g.side.Exec(lockCtx, q); err != nil {
			t.Fatalf("bfTx's upgrade guard: %s: %v", q, err)
		}
	}
	g.armed = true
	go g.poll(pid)
}

// halt stops the poller and gives the guard's lock back; a guard that was never armed has neither.
func (g *bfUpgradeGuard) halt() {
	if !g.armed {
		return
	}
	close(g.stop)
	<-g.done
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := g.side.Exec(ctx, `ROLLBACK`); err != nil {
		g.report("bfTx's upgrade guard: give its lock back: %v", err)
	}
}

func (g *bfUpgradeGuard) poll(pid uint32) {
	defer close(g.done)
	tick := time.NewTicker(bfGuardPoll)
	defer tick.Stop()
	for {
		select {
		case <-g.stop:
			return
		case <-tick.C:
		}
		what, err := g.look(pid)
		if err != nil {
			msg := fmt.Sprintf("(the guard could not read pg_locks: %v)", err)
			g.found.CompareAndSwap(nil, &msg)
			return
		}
		if what != nil {
			g.found.CompareAndSwap(nil, what)
			return
		}
	}
}

// look answers the statement of the backend's ACCESS EXCLUSIVE request on the table, nil for none. Two
// steps, and pg_stat_activity only once a request is there: this connection stays in one transaction, and
// inside one the first read of pg_stat_activity is cached until the transaction ends (pg_locks is live) --
// read at every poll, it would name whatever the backend was running at the first one.
func (g *bfUpgradeGuard) look(pid uint32) (*string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var asked bool
	if err := g.side.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_catalog.pg_locks
	  WHERE pid = $1 AND locktype = 'relation' AND relation = ('public.' || $2)::regclass
	    AND mode = 'AccessExclusiveLock')`, int64(pid), g.table).Scan(&asked); err != nil {
		return nil, err
	}
	if !asked {
		return nil, nil
	}
	var what string
	if err := g.side.QueryRow(ctx, `SELECT coalesce(query, '') FROM pg_catalog.pg_stat_activity WHERE pid = $1`, int64(pid)).Scan(&what); err != nil {
		return nil, err
	}
	if len(what) > 300 {
		what = what[:300] + "..."
	}
	return &what, nil
}

// bfLockTimeout is the lock_timeout of bfTx's transaction. 00073's sections set their own 1 s with
// SET LOCAL, which outlives the section for the rest of the savepoint; bfRunSection puts this back.
const bfLockTimeout = "10s"

// bfRunSection runs one of 00073's sections like opRunSection and then restores the test's
// lock_timeout: the section's `SET LOCAL lock_timeout = '1s'` is the migration's rule for its OWN
// statements, and left in place it bounded every later statement of the test at 1 s too (T177).
func bfRunSection(t *testing.T, ctx context.Context, sp pgx.Tx, sql, what string) {
	t.Helper()
	opRunSection(t, ctx, sp, sql, what)
	if _, err := sp.Exec(ctx, `SET LOCAL lock_timeout = '`+bfLockTimeout+`'`); err != nil {
		t.Fatalf("%s: restore lock_timeout: %v", what, err)
	}
}

// bfLockAdminTenants takes FOR KEY SHARE, under the test's own lock_timeout, on every tenants row an
// admin_users row points at -- the lock the Down's (and the Up-again's) foreign-key checks ask for
// under the sections' 1 s (T177, measured). An UPDATE of a row whose version this transaction wrote
// re-checks admin_users_tenant_id_fkey even with tenant_id unchanged (PostgreSQL's RI trigger skips
// the check only for a row version another transaction wrote), and the Up writes every candidate row
// of the shared database, other packages' committed rows included -- so the Down's UPDATE asks for
// KEY SHARE on THEIR tenants rows, and internal/domain/checkin's holdSiteTenant holds one FOR UPDATE
// for ~2 s: 55P03. Taken here first it waits that out under bfLockTimeout; the sections' own checks
// then find the lock already held. bfTx's EXCLUSIVE on admin_users keeps the set from growing. The
// locks go with the savepoint.
func bfLockAdminTenants(t *testing.T, ctx context.Context, sp pgx.Tx) {
	t.Helper()
	if _, err := sp.Exec(ctx, `SELECT 1 FROM tenants WHERE id IN (SELECT tenant_id FROM admin_users) ORDER BY id FOR KEY SHARE`); err != nil {
		t.Fatalf("lock the admins' tenants rows FOR KEY SHARE: %v", err)
	}
}

// bfSections returns 00073's Up, its closing assertion (the Up's last DO block, as goose runs it)
// and its Down.
func bfSections(t *testing.T) (up, post, down string) {
	t.Helper()
	up, down = opMigrationSections(t, bfFile)
	i := strings.LastIndex(up, "DO $$")
	j := strings.LastIndex(up, "-- +goose StatementEnd")
	if i < 0 || j < i || !strings.Contains(up[i:j], "postcondition") {
		t.Fatalf("%s's Up does not end with the closing assertion's DO block", bfFile)
	}
	return up, up[i:j], down
}

// bfAdmin inserts an admin_users row as the owner: email nil = NULL; createdDaysAgo before the
// transaction's now(); digest a bcrypt-shaped synthetic value.
func bfAdmin(t *testing.T, ctx context.Context, q pgx.Tx, tenant uuid.UUID, email any, status string, createdDaysAgo int, digest string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	aiExec(t, ctx, q, `INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role, status, created_at)
	                   VALUES ($1, $2, 'M14-06 Admin', $3, $4, 'owner', $5, now() - make_interval(days => $6))`,
		id, tenant, email, digest, status, createdDaysAgo)
	return id
}

func bfEmail(tag string) string {
	return "m14-06-" + tag + "-" + uuid.NewString() + "@backfill.example"
}

// bfRow is one admin_users row as the backfill leaves it: its link, and the identity it points at.
func bfRow(t *testing.T, ctx context.Context, q pgx.Tx, id uuid.UUID) string {
	t.Helper()
	var s string
	if err := q.QueryRow(ctx, `
		SELECT format('identity=%s via=%s at_now=%s id_email=%s digest_copied=%s untouched=%s',
		              coalesce(a.identity_id::text, '-'), coalesce(a.linked_via, '-'),
		              coalesce((a.linked_at = now())::text, '-'), coalesce(i.email::text, '-'),
		              coalesce((a.password_hash = i.password_hash)::text, '-'),
		              coalesce((i.email_verified_at IS NULL AND i.confirm_opened_at IS NULL AND i.confirm_scope IS NULL
		                        AND i.last_login_at IS NULL AND i.last_used_tenant IS NULL)::text, '-'))
		  FROM admin_users a LEFT JOIN admin_identities i ON i.id = a.identity_id
		 WHERE a.id = $1`, id).Scan(&s); err != nil {
		t.Fatalf("read row %s: %v", id, err)
	}
	return s
}

// bfLinked reports whether a row is linked by the backfill, with its identity carrying the row's
// own address and digest, linked_at = the transaction's now(), and nothing else set on the identity.
func bfLinked(t *testing.T, ctx context.Context, q pgx.Tx, id uuid.UUID) bool {
	t.Helper()
	s := bfRow(t, ctx, q, id)
	var email string
	if err := q.QueryRow(ctx, `SELECT email::text FROM admin_users WHERE id = $1`, id).Scan(&email); err != nil {
		t.Fatal(err)
	}
	return !strings.HasPrefix(s, "identity=-") &&
		strings.Contains(s, " via=backfill at_now=true id_email="+email+" digest_copied=true untouched=true")
}

func bfUnlinked(t *testing.T, ctx context.Context, q pgx.Tx, id uuid.UUID) bool {
	t.Helper()
	return strings.HasPrefix(bfRow(t, ctx, q, id), "identity=- via=- at_now=- id_email=-")
}

// bfIdentities counts the identities whose address is one of emails.
func bfIdentities(t *testing.T, ctx context.Context, q pgx.Tx, emails ...string) int64 {
	t.Helper()
	return opInt(t, ctx, q, `SELECT count(*) FROM admin_identities WHERE email = ANY ($1::citext[])`, emails)
}

// bfWantRefusal fails unless err is 55000 carrying want in its message and, when given, none of the
// addresses in its message, detail or hint (CLAUDE.md §7: an address never reaches a log).
func bfWantRefusal(t *testing.T, err error, want, what string, addresses ...string) {
	t.Helper()
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != sqlstatePrerequisiteState || !strings.Contains(pg.Message, want) {
		t.Fatalf("%s: %v, want 55000 carrying %q", what, err, want)
	}
	for _, a := range addresses {
		for _, part := range []string{pg.Message, pg.Detail, pg.Hint} {
			if strings.Contains(strings.ToLower(part), strings.ToLower(a)) {
				t.Errorf("%s: the refusal names an e-mail address", what)
			}
		}
	}
}

// TestAdminBackfill00073_OldestActiveAccountBirthsTheIdentity is the card's fixture (ADR 0031 §5.8):
//   - KF / KM owners (seed.sql's shape: one active owner each, distinct digests): each is linked,
//     its identity carries its address and digest, linked_via = 'backfill', linked_at = now(), the
//     identity is unverified with no window, login or last-used business; and when the database
//     carries seed.sql's own KF and KM owners unlinked (CI seeds after migrating), they are linked
//     too;
//   - the same address in two businesses (the case differs -- citext is one address): the OLDER
//     active row is linked, the LATER one -- an attacker's business carrying the victim's address --
//     is not;
//   - an EARLIER row of the address that is disabled does not birth the identity: the later ACTIVE
//     row does;
//   - a group with no active row falls back to its oldest; equal created_at goes by tenant_id;
//   - a row with no e-mail, an empty one and a blank one get nothing;
//   - a group whose address already has an identity, or that holds a linked or a refused row, is
//     left alone;
//   - the trigger (00069) is in force over the links the backfill made: the owner cannot change a
//     backfilled row's password, and the backfill itself was not refused by it.
func TestAdminBackfill00073_OldestActiveAccountBirthsTheIdentity(t *testing.T) {
	ctx, tx := bfTx(t)
	up, _, _ := bfSections(t)
	d := func(c string) string { return opFakeDigest(c) }

	kf, km := aiTenant(t, ctx, tx), aiTenant(t, ctx, tx)
	kfOwner := bfAdmin(t, ctx, tx, kf, bfEmail("kf-owner"), "active", 90, d("k"))
	kmOwner := bfAdmin(t, ctx, tx, km, bfEmail("km-owner"), "active", 90, d("m"))

	victimMail := bfEmail("victim")
	vt, at := aiTenant(t, ctx, tx), aiTenant(t, ctx, tx)
	victim := bfAdmin(t, ctx, tx, vt, victimMail, "active", 200, d("v"))
	laterAttacker := bfAdmin(t, ctx, tx, at, strings.ToUpper(victimMail), "active", 10, d("x"))

	quietMail := bfEmail("quiet")
	qa, qb := aiTenant(t, ctx, tx), aiTenant(t, ctx, tx)
	earlierDisabled := bfAdmin(t, ctx, tx, qa, quietMail, "disabled", 300, d("e"))
	laterActive := bfAdmin(t, ctx, tx, qb, quietMail, "active", 100, d("l"))

	goneMail := bfEmail("gone")
	ga, gb := aiTenant(t, ctx, tx), aiTenant(t, ctx, tx)
	oldestDisabled := bfAdmin(t, ctx, tx, ga, goneMail, "disabled", 50, d("o"))
	newerDisabled := bfAdmin(t, ctx, tx, gb, goneMail, "disabled", 40, d("n"))

	tieMail := bfEmail("tie")
	t1, t2 := aiTenant(t, ctx, tx), aiTenant(t, ctx, tx)
	if t2.String() < t1.String() {
		t1, t2 = t2, t1
	}
	tieFirst := bfAdmin(t, ctx, tx, t1, tieMail, "active", 30, d("f"))
	tieSecond := bfAdmin(t, ctx, tx, t2, tieMail, "active", 30, d("s"))

	nt := aiTenant(t, ctx, tx)
	noMail := bfAdmin(t, ctx, tx, nt, nil, "active", 500, d("q"))
	emptyMail := bfAdmin(t, ctx, tx, aiTenant(t, ctx, tx), "", "active", 500, d("r"))
	blankMail := bfAdmin(t, ctx, tx, aiTenant(t, ctx, tx), "   ", "active", 500, d("u"))

	// Groups the backfill must leave alone: an address that already has an identity (signup, M14-17),
	// a group holding a linked row, a group holding a refused row.
	ownMail := bfEmail("own")
	ownIdentity := aiIdentity(t, ctx, tx, ownMail)
	ownUnlinked := bfAdmin(t, ctx, tx, aiTenant(t, ctx, tx), ownMail, "active", 400, d("a"))

	refusedMail := bfEmail("refused")
	refused := bfAdmin(t, ctx, tx, aiTenant(t, ctx, tx), refusedMail, "active", 400, d("a"))
	aiExec(t, ctx, tx, `UPDATE admin_users SET unlinked_at = now() WHERE id = $1`, refused)
	refusedSibling := bfAdmin(t, ctx, tx, aiTenant(t, ctx, tx), refusedMail, "active", 300, d("b"))

	// A group holding a row linked to an identity under ANOTHER address. No path in this tree makes
	// one yet (M14-18's "Link a business" may), so it is built as the owner: the row is unlinked when
	// it is linked, so the trigger does not fire, and it carries the identity's digest, so the
	// closing assertion's invariant holds.
	linkedMail := bfEmail("linked")
	elsewhereIdentity := aiIdentity(t, ctx, tx, bfEmail("elsewhere"))
	linkedRow := bfAdmin(t, ctx, tx, aiTenant(t, ctx, tx), linkedMail, "active", 400, d("a"))
	aiExec(t, ctx, tx, `UPDATE admin_users SET identity_id = $2, linked_via = 'account', linked_at = now() WHERE id = $1`, linkedRow, elsewhereIdentity)
	linkedSibling := bfAdmin(t, ctx, tx, aiTenant(t, ctx, tx), linkedMail, "active", 300, d("b"))

	var seedOwners []uuid.UUID
	rows, err := tx.Query(ctx, `SELECT id FROM admin_users
	                             WHERE id IN ('10000000-0000-4000-8000-000000000401', '20000000-0000-4000-8000-000000000401')
	                               AND identity_id IS NULL AND unlinked_at IS NULL`)
	if err != nil {
		t.Fatal(err)
	}
	seedOwners, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		t.Fatal(err)
	}

	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		opRunSection(t, ctx, sp, up, "00073 Up")

		for _, c := range []struct {
			what string
			id   uuid.UUID
		}{
			{"the KF owner", kfOwner}, {"the KM owner", kmOwner},
			{"the older active row of a shared address (the victim)", victim},
			{"the later ACTIVE row after an earlier disabled one", laterActive},
			{"the oldest row of a group with no active row", oldestDisabled},
			{"the lower tenant_id of two rows born at the same instant", tieFirst},
		} {
			if !bfLinked(t, ctx, sp, c.id) {
				t.Errorf("%s is not linked by the backfill: %s", c.what, bfRow(t, ctx, sp, c.id))
			}
		}
		for i, id := range seedOwners {
			if !bfLinked(t, ctx, sp, id) {
				t.Errorf("seed.sql's owner %d is not linked by the backfill: %s", i, bfRow(t, ctx, sp, id))
			}
		}
		for _, c := range []struct {
			what string
			id   uuid.UUID
		}{
			{"a LATER active row carrying the victim's address (the attacker)", laterAttacker},
			{"an EARLIER disabled row of the address", earlierDisabled},
			{"the newer row of a group with no active row", newerDisabled},
			{"the higher tenant_id of two rows born at the same instant", tieSecond},
			{"a row with no e-mail", noMail}, {"a row with an empty e-mail", emptyMail}, {"a row with a blank e-mail", blankMail},
			{"a row whose address already has an identity", ownUnlinked},
			{"a refused row", refused}, {"the sibling of a refused row", refusedSibling},
			{"the sibling of a row linked under another address", linkedSibling},
		} {
			if !bfUnlinked(t, ctx, sp, c.id) {
				t.Errorf("%s is linked: %s", c.what, bfRow(t, ctx, sp, c.id))
			}
		}
		if n := bfIdentities(t, ctx, sp, victimMail, quietMail, goneMail, tieMail); n != 4 {
			t.Errorf("the four shared addresses have %d identities, want one each", n)
		}
		if n := bfIdentities(t, ctx, sp, refusedMail); n != 0 {
			t.Errorf("a group holding a refused row got %d identities, want 0", n)
		}
		if n := bfIdentities(t, ctx, sp, linkedMail); n != 0 {
			t.Errorf("a group holding a linked row got %d identities, want 0", n)
		}
		if got := opInt(t, ctx, sp, `SELECT count(*) FROM admin_users WHERE id = $1 AND identity_id = $2 AND linked_via = 'account'`, linkedRow, elsewhereIdentity); got != 1 {
			t.Error("the backfill moved a row linked by another way")
		}
		if n := opInt(t, ctx, sp, `SELECT count(*) FROM admin_identities WHERE id = $1 AND password_hash = $2`, ownIdentity, d("a")); n != 1 {
			t.Error("the backfill changed an identity it did not make")
		}
		if n := opInt(t, ctx, sp, `SELECT count(*) FROM admin_identities WHERE email = '' OR btrim(email::text) = ''`); n != 0 {
			t.Errorf("%d identities under an empty or blank address", n)
		}
		var victimDigest string
		if err := sp.QueryRow(ctx, `SELECT password_hash FROM admin_identities WHERE email = $1`, victimMail).Scan(&victimDigest); err != nil {
			t.Fatal(err)
		}
		if victimDigest != d("v") {
			t.Error("the shared address's identity does not carry the victim's digest")
		}

		// The trigger is in force over a backfilled link (00069): the owner cannot write its password.
		opWant(t, opTry(t, ctx, sp, `UPDATE admin_users SET password_hash = $2 WHERE id = $1`, victim, d("z")),
			sqlstateRestrictViolation, "the owner changing a backfilled row's password_hash")
	})
}

// TestAdminBackfill00073_ItIsIdempotent: a second run of the Up changes nothing -- the same rows
// linked to the same identities with the same linked_at, no new identity, the closing assertion
// green again.
func TestAdminBackfill00073_ItIsIdempotent(t *testing.T) {
	ctx, tx := bfTx(t)
	up, _, _ := bfSections(t)
	shared, single := bfEmail("twice-shared"), bfEmail("twice-single")
	ids := []uuid.UUID{
		bfAdmin(t, ctx, tx, aiTenant(t, ctx, tx), shared, "active", 20, opFakeDigest("a")),
		bfAdmin(t, ctx, tx, aiTenant(t, ctx, tx), shared, "active", 10, opFakeDigest("b")),
		bfAdmin(t, ctx, tx, aiTenant(t, ctx, tx), single, "disabled", 5, opFakeDigest("c")),
		bfAdmin(t, ctx, tx, aiTenant(t, ctx, tx), nil, "active", 5, opFakeDigest("d")),
	}
	snapshot := func(q pgx.Tx) string {
		var b strings.Builder
		for _, id := range ids {
			b.WriteString(bfRow(t, ctx, q, id) + "\n")
		}
		// Every identity born in this transaction (created_at = its now()), not only the fixture's: the
		// second run must birth none anywhere. Another session's identity has another now().
		fmt.Fprintf(&b, "identities=%d born_here=%d", bfIdentities(t, ctx, q, shared, single),
			opInt(t, ctx, q, `SELECT count(*) FROM admin_identities WHERE created_at = now()`))
		return b.String()
	}
	// No other session may commit an admin_users row between the two runs: a row another package's
	// test commits in between would legitimately birth an identity in the second run and read as "not
	// idempotent" (measured beside internal/adminauth's tests, M14-07's audit). bfTx holds admin_users
	// IN EXCLUSIVE MODE for the whole test (it says why).
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		opRunSection(t, ctx, sp, up, "00073 Up")
		first := snapshot(sp)
		if !strings.Contains(first, "identities=2 ") {
			t.Fatalf("PREMISE: the first run made no identity per address:\n%s", first)
		}
		opRunSection(t, ctx, sp, up, "00073 Up, again")
		if second := snapshot(sp); second != first {
			t.Errorf("the second run changed the state:\n%s\nwant\n%s", second, first)
		}
	})
}

// TestAdminBackfill00073_TheRunnerMustSeeEveryRow is the role assertion (ADR 0031 §5.8): a runner
// that is neither superuser nor BYPASSRLS -- here a role that inherits tappa_owner's ownership, so
// nothing but FORCE ROW LEVEL SECURITY stands between it and the rows -- is refused before it
// reads a row (without the assertion it would see 0 rows, link nothing and pass); a BYPASSRLS
// runner that is not superuser back-fills; the Down refuses the same runner.
func TestAdminBackfill00073_TheRunnerMustSeeEveryRow(t *testing.T) {
	ctx, tx := bfTx(t)
	up, _, down := bfSections(t)
	mail := bfEmail("runner")
	row := bfAdmin(t, ctx, tx, aiTenant(t, ctx, tx), mail, "active", 7, opFakeDigest("a"))

	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		aiExec(t, ctx, sp, `CREATE ROLE zz_m14_06_rls_runner NOLOGIN NOSUPERUSER NOBYPASSRLS`)
		aiExec(t, ctx, sp, `GRANT tappa_owner TO zz_m14_06_rls_runner`)
		aiExec(t, ctx, sp, `CREATE ROLE zz_m14_06_bypass_runner NOLOGIN NOSUPERUSER BYPASSRLS`)
		aiExec(t, ctx, sp, `GRANT tappa_owner TO zz_m14_06_bypass_runner`)

		aiExec(t, ctx, sp, `SET LOCAL SESSION AUTHORIZATION zz_m14_06_rls_runner`)
		// PREMISE: the runner reaches the table and sees nothing in it -- the silent zero.
		if n := opInt(t, ctx, sp, `SELECT count(*) FROM admin_users WHERE id = $1`, row); n != 0 {
			t.Fatalf("PREMISE: a runner that obeys RLS sees the row (%d)", n)
		}
		bfWantRefusal(t, holdingNestedRun(t, ctx, sp, up), "neither superuser nor BYPASSRLS", "the Up as a runner that obeys RLS", mail)
		bfWantRefusal(t, holdingNestedRun(t, ctx, sp, down), "neither superuser nor BYPASSRLS", "the Down as a runner that obeys RLS")
		aiExec(t, ctx, sp, `SET LOCAL SESSION AUTHORIZATION DEFAULT`)
		if !bfUnlinked(t, ctx, sp, row) {
			t.Fatalf("the refused run linked the row: %s", bfRow(t, ctx, sp, row))
		}

		aiExec(t, ctx, sp, `SET LOCAL SESSION AUTHORIZATION zz_m14_06_bypass_runner`)
		opRunSection(t, ctx, sp, up, "00073 Up as a BYPASSRLS runner that is not superuser")
		aiExec(t, ctx, sp, `SET LOCAL SESSION AUTHORIZATION DEFAULT`)
		if !bfLinked(t, ctx, sp, row) {
			t.Errorf("a BYPASSRLS runner did not link the row: %s", bfRow(t, ctx, sp, row))
		}
	})
}

// TestAdminBackfill00073_TheClosingAssertion is R11 and §5.1's invariants, each branch:
//   - a database with no filled e-mail (every address set aside in the savepoint, plus an e-mail-
//     less, an empty and a blank row): the whole Up passes and makes no identity;
//   - rows with an e-mail and none linked: the closing assertion alone refuses;
//   - a linked row whose digest is not its identity's: refused;
//   - an identity linked through two backfill rows: refused.
func TestAdminBackfill00073_TheClosingAssertion(t *testing.T) {
	ctx, tx := bfTx(t)
	up, post, _ := bfSections(t)
	setAside := func(sp pgx.Tx) {
		// Links and identities other packages committed, and every address, set aside in the
		// savepoint; the rollback restores them.
		aiExec(t, ctx, sp, `UPDATE admin_users SET identity_id = NULL, linked_via = NULL, linked_at = NULL, unlinked_at = NULL
		                     WHERE identity_id IS NOT NULL OR unlinked_at IS NOT NULL OR linked_via IS NOT NULL`)
		aiExec(t, ctx, sp, `DELETE FROM admin_identities`)
	}

	t.Run("no filled e-mail: the Up passes and makes nothing", func(t *testing.T) {
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
			setAside(sp)
			aiExec(t, ctx, sp, `UPDATE admin_users SET email = NULL WHERE email IS NOT NULL`)
			bfAdmin(t, ctx, sp, aiTenant(t, ctx, sp), nil, "active", 3, opFakeDigest("a"))
			bfAdmin(t, ctx, sp, aiTenant(t, ctx, sp), "", "active", 3, opFakeDigest("b"))
			bfAdmin(t, ctx, sp, aiTenant(t, ctx, sp), " ", "active", 3, opFakeDigest("c"))
			opRunSection(t, ctx, sp, up, "00073 Up over a database with no filled e-mail")
			if n := opInt(t, ctx, sp, `SELECT count(*) FROM admin_identities`); n != 0 {
				t.Errorf("%d identities born from no filled e-mail", n)
			}
		})
	})

	t.Run("filled e-mail, none linked: refused", func(t *testing.T) {
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
			setAside(sp)
			mail := bfEmail("closing")
			bfAdmin(t, ctx, sp, aiTenant(t, ctx, sp), mail, "active", 3, opFakeDigest("a"))
			bfWantRefusal(t, holdingNestedRun(t, ctx, sp, post), "none of them is linked", "the closing assertion over unlinked rows", mail)
			opRunSection(t, ctx, sp, up, "00073 Up")
			if err := holdingNestedRun(t, ctx, sp, post); err != nil {
				t.Errorf("the closing assertion after the backfill: %v", err)
			}
		})
	})

	t.Run("a linked row without its identity's digest: refused", func(t *testing.T) {
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
			row := bfAdmin(t, ctx, sp, aiTenant(t, ctx, sp), bfEmail("digest"), "active", 3, opFakeDigest("a"))
			opRunSection(t, ctx, sp, up, "00073 Up")
			aiExec(t, ctx, sp, `UPDATE admin_identities SET password_hash = $2
			                     WHERE id = (SELECT identity_id FROM admin_users WHERE id = $1)`, row, opFakeDigest("b"))
			bfWantRefusal(t, holdingNestedRun(t, ctx, sp, post), "does not carry its identity's password digest", "the closing assertion over a digest mismatch")
		})
	})

	t.Run("an identity linked through two backfill rows: refused", func(t *testing.T) {
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
			mail := bfEmail("twice")
			row := bfAdmin(t, ctx, sp, aiTenant(t, ctx, sp), mail, "active", 3, opFakeDigest("a"))
			other := bfAdmin(t, ctx, sp, aiTenant(t, ctx, sp), bfEmail("elsewhere"), "active", 1, opFakeDigest("a"))
			opRunSection(t, ctx, sp, up, "00073 Up")
			aiExec(t, ctx, sp, `UPDATE admin_users SET identity_id = NULL, linked_via = NULL, linked_at = NULL WHERE id = $1`, other)
			aiExec(t, ctx, sp, `UPDATE admin_users SET identity_id = (SELECT identity_id FROM admin_users WHERE id = $1),
			                                           linked_via = 'backfill', linked_at = now()
			                     WHERE id = $2`, row, other)
			bfWantRefusal(t, holdingNestedRun(t, ctx, sp, post), "more than one backfill row", "the closing assertion over a doubled link")
		})
	})
}

// TestAdminBackfill00073_ADigestTheIdentityRefusesStopsItByCount: admin_users' bcrypt CHECK is NOT
// VALID (00018), admin_identities' is not. A chosen row older than 00018 with a digest of another
// shape stops the Up with 55000 and a COUNT -- not the INSERT's check_violation, whose detail would
// print the failing row and its address -- and nothing is written. (The CHECK is dropped inside the
// savepoint to write such a row; the rollback restores it.)
func TestAdminBackfill00073_ADigestTheIdentityRefusesStopsItByCount(t *testing.T) {
	ctx, tx := bfTxForDDL(t)
	up, _, _ := bfSections(t)
	mail := bfEmail("legacy")
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		aiExec(t, ctx, sp, `ALTER TABLE admin_users DROP CONSTRAINT admin_users_password_hash_is_bcrypt`)
		row := bfAdmin(t, ctx, sp, aiTenant(t, ctx, sp), mail, "active", 3, "legacy-"+opRandHex(t))
		bfWantRefusal(t, holdingNestedRun(t, ctx, sp, up), "1 chosen admin_users row(s) carry a password digest that is not bcrypt-shaped",
			"the Up over a chosen row with a legacy digest", mail)
		if !bfUnlinked(t, ctx, sp, row) || bfIdentities(t, ctx, sp, mail) != 0 {
			t.Errorf("the refused Up wrote something: %s", bfRow(t, ctx, sp, row))
		}
	})
}

// TestAdminBackfill00073_DownUndoesOnlyItsOwnAndUpAgain is the card's Down criterion (bulgu 22):
//   - the Down unlinks the backfill's rows and deletes their identities -- a row linked by another
//     way (signup) and its identity stay; the trigger (00069) fires on the unlink and lets it pass
//     (no credential changes);
//   - the Up again links the same rows to identities with the same addresses and digests;
//   - the Down refuses, changing nothing, when an identity the backfill made has lived: another
//     row linked to it (password), a verified address, a login, an opened confirmation window, a
//     last-used business, a refused row of its address, a row of another table pointing at it; and
//     when a foreign key onto admin_identities would cascade.
func TestAdminBackfill00073_DownUndoesOnlyItsOwnAndUpAgain(t *testing.T) {
	ctx, tx := bfTx(t)
	up, _, down := bfSections(t)
	shared := bfEmail("down-shared")
	first := bfAdmin(t, ctx, tx, aiTenant(t, ctx, tx), shared, "active", 20, opFakeDigest("a"))
	second := bfAdmin(t, ctx, tx, aiTenant(t, ctx, tx), shared, "active", 10, opFakeDigest("b"))
	single := bfAdmin(t, ctx, tx, aiTenant(t, ctx, tx), bfEmail("down-single"), "active", 5, opFakeDigest("c"))

	signupMail := bfEmail("down-signup")
	signupIdentity := aiIdentity(t, ctx, tx, signupMail)
	signupRow := bfAdmin(t, ctx, tx, aiTenant(t, ctx, tx), signupMail, "active", 1, opFakeDigest("a"))
	aiExec(t, ctx, tx, `UPDATE admin_users SET identity_id = $2, linked_via = 'signup', linked_at = now() WHERE id = $1`, signupRow, signupIdentity)
	signupBefore := bfRow(t, ctx, tx, signupRow)

	shape := func(q pgx.Tx, id uuid.UUID) string { // the row's link without the identity's id
		s := bfRow(t, ctx, q, id)
		return s[strings.Index(s, " via="):]
	}
	backfilled := func(q pgx.Tx) string {
		return shape(q, first) + "\n" + shape(q, second) + "\n" + shape(q, single)
	}
	identityOf := func(q pgx.Tx, id uuid.UUID) uuid.UUID {
		var i uuid.UUID
		if err := q.QueryRow(ctx, `SELECT identity_id FROM admin_users WHERE id = $1`, id).Scan(&i); err != nil {
			t.Fatal(err)
		}
		return i
	}

	t.Run("the Down undoes the backfill alone and the Up does it again", func(t *testing.T) {
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
			bfLockAdminTenants(t, ctx, sp)
			bfRunSection(t, ctx, sp, up, "00073 Up")
			after := backfilled(sp)
			born := []uuid.UUID{identityOf(sp, first), identityOf(sp, single)}
			if !bfLinked(t, ctx, sp, first) || !bfUnlinked(t, ctx, sp, second) || !bfLinked(t, ctx, sp, single) {
				t.Fatalf("PREMISE: the Up's links:\n%s", after)
			}
			bfRunSection(t, ctx, sp, down, "00073 Down")
			for _, id := range []uuid.UUID{first, second, single} {
				if !bfUnlinked(t, ctx, sp, id) {
					t.Errorf("after the Down a backfilled row is still linked: %s", bfRow(t, ctx, sp, id))
				}
			}
			if n := opInt(t, ctx, sp, `SELECT count(*) FROM admin_identities WHERE id = ANY ($1)`, born); n != 0 {
				t.Errorf("after the Down %d of the backfill's identities remain", n)
			}
			if got := bfRow(t, ctx, sp, signupRow); got != signupBefore {
				t.Errorf("the Down touched a row linked by signup: %s, was %s", got, signupBefore)
			}
			bfRunSection(t, ctx, sp, up, "00073 Up again")
			if again := backfilled(sp); again != after {
				t.Errorf("the Up again:\n%s\nwant\n%s", again, after)
			}
		})
	})

	refusals := []struct {
		what, want string
		do         func(sp pgx.Tx)
	}{
		{"another row linked to the identity by password", "has lived", func(sp pgx.Tx) {
			aiExec(t, ctx, sp, `UPDATE admin_users SET identity_id = $2, linked_via = 'password', linked_at = now(), password_hash = $3 WHERE id = $1`,
				second, identityOf(sp, first), opFakeDigest("a"))
		}},
		{"a verified address", "has lived", func(sp pgx.Tx) {
			aiExec(t, ctx, sp, `UPDATE admin_identities SET email_verified_at = now() WHERE id = $1`, identityOf(sp, single))
		}},
		{"a refused row of the identity's address", "has lived", func(sp pgx.Tx) {
			aiExec(t, ctx, sp, `UPDATE admin_users SET unlinked_at = now() WHERE id = $1`, second)
		}},
		{"a row of another table pointing at the identity", "a row of another table points", func(sp pgx.Tx) {
			aiExec(t, ctx, sp, `CREATE TABLE zz_m14_06_points (identity_id uuid NOT NULL REFERENCES admin_identities (id) ON DELETE RESTRICT)`)
			aiExec(t, ctx, sp, `INSERT INTO zz_m14_06_points VALUES ($1)`, identityOf(sp, single))
		}},
		{"a login", "has lived", func(sp pgx.Tx) {
			aiExec(t, ctx, sp, `UPDATE admin_identities SET last_login_at = now() WHERE id = $1`, identityOf(sp, single))
		}},
		{"an opened confirmation window", "has lived", func(sp pgx.Tx) {
			// All three columns: 00069's confirm_window_whole CHECK.
			aiExec(t, ctx, sp, `UPDATE admin_identities SET confirm_opened_at = now(), confirm_open_until = now() + interval '7 days',
			                                                 confirm_scope = 'first_verify'
			                     WHERE id = $1`, identityOf(sp, single))
		}},
		{"a last-used business", "has lived", func(sp pgx.Tx) {
			aiExec(t, ctx, sp, `UPDATE admin_identities SET last_used_tenant = (SELECT tenant_id FROM admin_users WHERE id = $2)
			                     WHERE id = $1`, identityOf(sp, single), single)
		}},
		{"a foreign key that cascades", "cascades or nulls a delete", func(sp pgx.Tx) {
			aiExec(t, ctx, sp, `CREATE TABLE zz_m14_06_cascades (identity_id uuid REFERENCES admin_identities (id) ON DELETE CASCADE)`)
		}},
	}
	for _, r := range refusals {
		t.Run("refused: "+r.what, func(t *testing.T) {
			aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
				bfLockAdminTenants(t, ctx, sp)
				bfRunSection(t, ctx, sp, up, "00073 Up")
				r.do(sp)
				before := backfilled(sp)
				bfWantRefusal(t, holdingNestedRun(t, ctx, sp, down), r.want, "the Down over "+r.what, shared)
				if after := backfilled(sp); after != before {
					t.Errorf("the refused Down changed the rows:\n%s\nwant\n%s", after, before)
				}
			})
		})
	}
}

// TestAdminBackfill00073_TheDownLocksTheIdentitiesBeforeItReadsThem pins, in the Down's text, the
// lock a suite cannot exercise without committing an identity: the backfill's identities are taken
// FOR UPDATE after `theirs` is filled and BEFORE the first check that reads them ("has it lived").
// Without it, a verification, a login or a window committed between that unlocked check and the
// DELETE would be deleted with the identity (proved by hand with two sessions in the M14-06 audit).
func TestAdminBackfill00073_TheDownLocksTheIdentitiesBeforeItReadsThem(t *testing.T) {
	_, _, down := bfSections(t)
	var b strings.Builder
	for _, line := range strings.Split(down, "\n") {
		if i := strings.Index(line, "--"); i >= 0 {
			line = line[:i]
		}
		b.WriteString(line + "\n")
	}
	code := b.String()
	filled := regexp.MustCompile(`(?i)\bINTO\s+backfilled\s*,\s*theirs\b`).FindStringIndex(code)
	lock := regexp.MustCompile(`(?i)\bPERFORM\s+1\s+FROM\s+public\.admin_identities\s+WHERE\s+id\s*=\s*ANY\s*\(\s*theirs\s*\)\s+ORDER\s+BY\s+id\s+FOR\s+UPDATE\s*;`).FindStringIndex(code)
	if filled == nil {
		t.Fatal("the Down does not fill theirs (INTO backfilled, theirs)")
	}
	if lock == nil {
		t.Fatal("the Down does not lock the backfill's identities: PERFORM 1 FROM public.admin_identities WHERE id = ANY (theirs) ORDER BY id FOR UPDATE")
	}
	firstCheck := -1
	for _, m := range regexp.MustCompile(`(?is)\bIF\s+EXISTS\b(.*?)\bTHEN\b`).FindAllStringSubmatchIndex(code, -1) {
		if regexp.MustCompile(`\btheirs\b`).MatchString(code[m[2]:m[3]]) {
			firstCheck = m[0]
			break
		}
	}
	if firstCheck < 0 {
		t.Fatal("PREMISE: the Down has no IF EXISTS check that reads theirs")
	}
	if !(filled[1] <= lock[0] && lock[1] <= firstCheck) {
		t.Errorf("the identity lock is at %d, want after theirs is filled (%d) and before the first check that reads them (%d)",
			lock[0], filled[1], firstCheck)
	}
}

// TestAdminBackfill00073_NoTestUpgradesItsTableLock: a test on bfTx (which holds admin_users IN
// EXCLUSIVE MODE) asks for no stronger lock on the table later -- no lockForDowns, and no LOCK, ALTER,
// DROP, TRUNCATE, VACUUM, CLUSTER or REINDEX statement naming admin_users: that would be an upgrade, the
// deadlock bfTxForDDL describes. Such a test opens with bfTxForDDL instead. Read from this file's
// source. CONTROL first: a source with each shape. NO COMPLETENESS CLAIM: a statement built at run
// time, a helper in another file, and a lock taken inside a migration section are not read.
func TestAdminBackfill00073_NoTestUpgradesItsTableLock(t *testing.T) {
	const control = `package p
func a(t *testing.T) { ctx, tx := bfTx(t); lockForDowns(t, ctx, tx, []string{"admin_users"}) }
func b(t *testing.T) { bfTx(t); exec("ALTER TABLE admin_users DROP CONSTRAINT x") }
func c(t *testing.T) { bfTx(t); exec("LOCK TABLE public.admin_users IN ACCESS EXCLUSIVE MODE") }
func d(t *testing.T) { ctx, tx := bfTxForDDL(t); lockForDowns(t, ctx, tx, nil); exec("ALTER TABLE admin_users DROP CONSTRAINT x") }
func e(t *testing.T) { bfTx(t); exec("SELECT * FROM admin_users FOR UPDATE") }
`
	upgrades := func(src string) []string {
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, "src.go", src, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		stronger := regexp.MustCompile(`(?is)\b(lock|alter|drop|truncate|vacuum|cluster|reindex)\b.*\badmin_users\b`)
		var bad []string
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			onBfTx, found := false, ""
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.CallExpr:
					if id, ok := x.Fun.(*ast.Ident); ok {
						onBfTx = onBfTx || id.Name == "bfTx"
						if id.Name == "lockForDowns" && found == "" {
							found = "lockForDowns"
						}
					}
				case *ast.BasicLit:
					if s, err := strconv.Unquote(x.Value); err == nil && x.Kind == token.STRING && stronger.MatchString(s) && found == "" {
						found = s
					}
				}
				return true
			})
			if onBfTx && found != "" {
				bad = append(bad, fd.Name.Name)
			}
		}
		return bad
	}
	if got := upgrades(control); !slices.Equal(got, []string{"a", "b", "c"}) {
		t.Fatalf("CONTROL: the scan names %v, want [a b c]", got)
	}
	src, err := os.ReadFile("adminbackfill_test.go")
	if err != nil {
		t.Fatal(err)
	}
	if got := upgrades(string(src)); len(got) > 0 {
		t.Errorf("tests on bfTx that ask for a stronger lock on admin_users later (an upgrade -- open them with bfTxForDDL): %v", got)
	}
	// The run-time half is only there if bfTx installs it. CONTROL first: each way of not doing so.
	for _, c := range []struct {
		name, src string
		want      bool
	}{
		{"wired", `package p; func bfTx(t *T) { g := newBfUpgradeGuard(t, d, "admin_users"); return bfTxOpen(t, g, l) }`, true},
		{"no guard", `package p; func bfTx(t *T) { g := newBfUpgradeGuard(t, d, "admin_users"); _ = g; return bfTxOpen(t, nil, l) }`, false},
		{"never built", `package p; func bfTx(t *T) { return bfTxOpen(t, nil, l) }`, false},
		{"another table", `package p; func bfTx(t *T) { g := newBfUpgradeGuard(t, d, "tenants"); return bfTxOpen(t, g, l) }`, false},
		{"another variable", `package p; func bfTx(t *T) { g := newBfUpgradeGuard(t, d, "admin_users"); h := other(); _ = g; return bfTxOpen(t, h, l) }`, false},
	} {
		if got := bfTxInstallsItsGuard(t, c.src); got != c.want {
			t.Fatalf("CONTROL %s: the scan answers %v, want %v", c.name, got, c.want)
		}
	}
	if !bfTxInstallsItsGuard(t, string(src)) {
		t.Error("bfTx does not build its guard on admin_users and pass it to bfTxOpen: nothing watches its tests for an upgrade")
	}
}

// bfTxInstallsItsGuard reads src's bfTx: a variable set from newBfUpgradeGuard(_, _, "admin_users") is
// bfTxOpen's second argument.
func bfTxInstallsItsGuard(t *testing.T, src string) bool {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), "src.go", src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range f.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok || fd.Name.Name != "bfTx" || fd.Body == nil {
			continue
		}
		guard, passed := "", ""
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.AssignStmt:
				if len(x.Lhs) != 1 || len(x.Rhs) != 1 {
					break
				}
				lhs, ok1 := x.Lhs[0].(*ast.Ident)
				call, ok2 := x.Rhs[0].(*ast.CallExpr)
				if !ok1 || !ok2 || len(call.Args) != 3 {
					break
				}
				fun, ok3 := call.Fun.(*ast.Ident)
				table, ok4 := call.Args[2].(*ast.BasicLit)
				if ok3 && ok4 && fun.Name == "newBfUpgradeGuard" && table.Value == `"admin_users"` {
					guard = lhs.Name
				}
			case *ast.CallExpr:
				if fun, ok := x.Fun.(*ast.Ident); ok && fun.Name == "bfTxOpen" && len(x.Args) == 3 {
					if arg, ok := x.Args[1].(*ast.Ident); ok {
						passed = arg.Name
					}
				}
			}
			return true
		})
		return guard != "" && guard == passed
	}
	return false
}
