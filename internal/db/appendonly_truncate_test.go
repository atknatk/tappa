package db

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// ============================================================================
// Migration 00021 part 1 (F2) -- TRUNCATE is a mutation, and until 00021 the
// append-only family did not know it.
//
// 00005 wrote the pattern: REVOKE UPDATE/DELETE from tappa_app (privilege) plus a
// BEFORE UPDATE OR DELETE trigger that binds tappa_owner too. TRUNCATE is neither
// UPDATE nor DELETE, so it went through the trigger untouched -- measured on the
// dev database before 00021: all six append-only tables emptied inside a
// rolled-back transaction as tappa_owner, which is the identity every deploy
// authenticates as (cmd/migrate).
//
// 🔴 EVERY PROBE HERE RUNS INSIDE A TRANSACTION THAT IS ALWAYS ROLLED BACK, AND
// THAT IS NOT TIDINESS -- IT IS THE ONLY THING THAT MAKES A POSITIVE CONTROL
// SURVIVABLE. The point of this file is that TRUNCATE fails; the way anybody
// verifies such a test is by REMOVING the guard and watching the test go red, and
// on that run the statement SUCCEEDS. Without the rollback that run would delete
// every transactions row on the machine -- append-only rows that, by design, no
// product path can restore. tx.Rollback is deferred before the statement is
// issued, so it runs on t.Fatal (Goexit runs defers) as well as on success.
//
// 🔴 LOCK NOTE -- THIS IS BACKLOG T57, AND THE PARAGRAPH THAT USED TO STAND HERE
// WAS WRONG IN A WAY ONLY A FULL SUITE RUN COULD SHOW.
//
// TRUNCATE takes ACCESS EXCLUSIVE on the table AND on everything it cascades to
// -- for `TRUNCATE tenants CASCADE` that is tenants plus the sixteen tables that
// reference it -- while `go test ./...` runs every other package against the same
// database. The old note said lock_timeout would turn that contention into a
// diagnosable 55P03. IT COULD NOT, AND SAYING SO WAS THE WHOLE DEFECT: the wait
// was set to 30s and PostgreSQL runs its deadlock detector at deadlock_timeout,
// one second by default, so a cycle is broken twenty-nine seconds before
// lock_timeout has anything to say. The error that actually reached this test was
// `deadlock detected (SQLSTATE 40P01)`, which is not 55P03 and which
// assertAppendOnlyTrigger reported as "want the append-only trigger ... got
// deadlock" -- i.e. the one mitigation in the file was inert, and the failure it
// failed to prevent read like a section 4.3 breach.
//
// THE CYCLE, measured 2026-08-20 with two psql sessions and no rows written
// (LOCK TABLE / FOR KEY SHARE take the same locks an INSERT does):
//
//	session A   ROW EXCLUSIVE on transactions (the INSERT every other package makes)
//	            then ROW SHARE on tenants     (that INSERT's tenant_id FK check)
//	this probe  ACCESS EXCLUSIVE on tenants   (TRUNCATE locks the named table first)
//	            then ACCESS EXCLUSIVE on transactions
//
// -> each waits for what the other holds. 🔴 AND THE VICTIM IS WHICHEVER SESSION'S
// DETECTOR FIRES FIRST: in that measurement it was SESSION A, so a long wait here
// does not merely risk this test, it can fail an innocent one in another package.
//
// THE FIX IS THE INEQUALITY, NOT THE NUMBER. lock_timeout is now far BELOW
// deadlock_timeout instead of far above it, so the probe hands every lock back
// long before any waiter's detector can run and no cycle is ever observed; a lost
// race answers 55P03 in milliseconds and is retried, because "somebody else holds
// this table" says nothing whatsoever about append-only. Same two sessions, same
// order, only the timeout changed:
//
//	lock_timeout 30s  -> ERROR deadlock detected (40P01); session A was the victim
//	lock_timeout 25ms -> ERROR canceling statement due to lock timeout (55P03)
//	                     here, and session A completed normally
//
// The inequality is enforced at runtime rather than trusted, and by the widest
// probe's real lock count rather than a remembered one: see
// TestAppendOnly_TruncateProbeCannotOutwaitTheDeadlockDetector.
// ============================================================================

// truncateTargets are the append-only tables -- 00021's six, 00068's two, 00097's one, 00127's one, 00142's two,
// 00144's two and 00160's three -- and the statement that empties each. Six of them are written with CASCADE because a FK child would
// otherwise refuse the statement before any trigger could fire (transaction_reviews under
// transactions; transactions under policy_versions; punch_claim_decisions under punch_claims; shift_log under
// planned_shifts; leave_records and leave_steps under shift_log (00144); leave_steps under leave_records --
// measured at 00068: "cannot truncate a table referenced in a foreign key constraint") -- and CASCADE is also the
// interesting shape, see TestAppendOnly_TruncateCascadeIsRefusedToo.
var truncateTargets = []struct {
	name string
	stmt string
}{
	{"transactions", "TRUNCATE transactions CASCADE"},
	{"audit_log", "TRUNCATE audit_log"},
	{"transaction_reviews", "TRUNCATE transaction_reviews"},
	{"billing_periods", "TRUNCATE billing_periods"},
	{"policy_versions", "TRUNCATE policy_versions CASCADE"},
	{"legal_documents", "TRUNCATE legal_documents"},
	// 00068 (M15-15, ADR 0032 §C.2). With CASCADE the decisions' guard would refuse too, which is why
	// the assertion below wants the message to name the table itself (measured at 00068: with
	// punch_claims_no_truncate dropped, the refusal names punch_claim_decisions).
	{"punch_claims", "TRUNCATE punch_claims CASCADE"},
	{"punch_claim_decisions", "TRUNCATE punch_claim_decisions"},
	// 00097 (T27): the plan each billing month is priced under. No table references it.
	{"tenant_plan_history", "TRUNCATE tenant_plan_history"},
	// 00127 (M17-08): every employee's dated home unit. No table references it.
	{"employee_unit_assignments", "TRUNCATE employee_unit_assignments"},
	// 00142 (M17-12): the shift plan and its log. The log's children name a planned row, hence CASCADE; the
	// named table's guard fires first, so the message names planned_shifts. The log references only itself.
	{"planned_shifts", "TRUNCATE planned_shifts CASCADE"},
	// 00144 (M17-20) keys leave_records and leave_steps to shift_log (a plan label's parent entry), hence CASCADE
	// here too; the named table's guard fires first.
	{"shift_log", "TRUNCATE shift_log CASCADE"},
	// 00144 (M17-20): a person's leave and its lifecycle. The steps name a record, hence CASCADE on the record.
	{"leave_records", "TRUNCATE leave_records CASCADE"},
	{"leave_steps", "TRUNCATE leave_steps"},
	// 00147 (M17-29): a record's void. No table references it.
	{"transaction_voids", "TRUNCATE transaction_voids"},
	// 00160 (M17-28): the dated business day -- a person's cutoff history, their one-day exceptions and the cascade's
	// tier history. No table references them.
	{"employee_day_cutoff_history", "TRUNCATE employee_day_cutoff_history"},
	{"employee_day_cutoff_exceptions", "TRUNCATE employee_day_cutoff_exceptions"},
	{"day_cutoff_tier_history", "TRUNCATE day_cutoff_tier_history"},
	// 00161 (M17-31): a unit's week lock and its snapshot. The snapshot's rows name an event, hence CASCADE on the event;
	// the named table's guard fires first.
	{"work_week_locks", "TRUNCATE work_week_locks CASCADE"},
	{"work_week_lock_days", "TRUNCATE work_week_lock_days"},
	{"work_week_lock_people", "TRUNCATE work_week_lock_people"},
}

// SQLSTATEs the retry loop classifies on, named rather than matched on message
// text: a message can be reworded, a code cannot.
const (
	sqlstateLockNotAvailable = "55P03" // lock_timeout fired -- somebody else holds the table
	sqlstateDeadlockDetected = "40P01" // the detector broke a cycle and picked a victim
)

// probeLockTimeout is how long ONE lock acquisition inside a TRUNCATE probe may
// wait. It is small on purpose, and the purpose is deadlock_timeout: see the LOCK
// NOTE above. The bound it has to satisfy is
//
//	(relations the widest probe locks) x probeLockTimeout  <  deadlock_timeout
//
// because in the worst case the probe waits that long for each lock in turn while
// holding the ones it already took; if that product exceeded deadlock_timeout a
// waiter could still see the cycle. Measured 2026-08-20: the closure is 17
// relations and deadlock_timeout is 1s, so the worst case is 425ms, the ceiling on
// this constant is 1000/17 = ~58ms, and 25ms goes on holding until the closure
// reaches 40 relations. NOT REMEMBERED, MEASURED, on every run --
// TestAppendOnly_TruncateProbeCannotOutwaitTheDeadlockDetector reads both
// operands from the live database and fails if the inequality stops holding.
//
// 25 -> 20ms (2026-11-18): main's OAuth tables (00104-00107) and M16's app_devices
// and app_request_nonces (00108) took the closure to exactly 40, and the gate went
// red as predicted (CI run 44256973388: 40 x 25ms = 1s, not below 1s). 20ms holds
// until 50 relations. The retry budget barely moves: probeBackoff caps at 200ms
// after attempt 10 instead of 8, so 180 attempts still span ~33s.
//
// 20 -> 15ms (2026-12-12): M17-10's admin_preferences (00128, a tenant table with
// keys to tenants and admin_users) took the closure to exactly 50, and the gate went
// red as predicted (50 x 20ms = 1s, not below 1s; measured on the M17-10 scratch
// database). 15ms holds until 66 relations -- room for M17's later tenant tables;
// probeBackoff now caps at 200ms after attempt 14, the same ~33s budget.
//
// M17-12 (00142, 2026-12-20) adds four tenant tables keyed to tenants, employees, locations, departments and
// admin_users: about 54 relations, still under 66 -- the constant stays.
//
// M17-20 (00144, 2026-12-21) adds six tenant tables keyed to tenants, employees, locations, departments, admin_users
// and shift_log: about 60 relations, still under 66 -- the constant stays. The next phase's tables will cross it;
// the gate below says so by name.
//
// M17-28 (00160, 2026-12-22) adds three tenant tables keyed to tenants, employees, locations, departments and
// admin_users: 63 relations, 63 x 15ms = 945ms. M17-29 (00147) takes it to 64.
//
// DERIVED FROM THE COUNT (M17-31, 00161, 2026-12-22): the week lock's three tables (the event keyed to tenants,
// locations, departments and admin_users; the two snapshot tables to tenants and the event) take the closure to 67,
// measured on the M17-31 scratch database -- 67 x 15ms = 1005ms, not below 1s, the crossing m17-devir.md §5 named. The
// constant is no longer a remembered number moved by hand: it is probeHeadroom of deadlock_timeout spread over the
// measured closure, in whole milliseconds -- 750ms / 67 = 11ms (737ms worst case). A card that adds a tenant table
// writes the new count into tenantsClosureRelations (the gate below fails on a stale one, naming the count) and the
// constant follows; the inequality gate still reads both operands from the live database.
const (
	probeDeadlockTimeout = time.Second // the server's deadlock_timeout; the gate below reads it and fails if it moved
	probeHeadroom        = 3           // of 4: a quarter of the detector's window is left to the rest of the probe
	probeLockTimeout     = probeDeadlockTimeout * probeHeadroom / 4 / tenantsClosureRelations / time.Millisecond * time.Millisecond
)

// tenantsClosureRelations is the closure as measured, written down (the third eye's round 2: a bound alone hides the
// number). A migration that adds a table keyed to the closure updates it -- the gate's message names the new count.
// 60 at 00144; 00160's three tables, each keyed to tenants and referenced by nothing, make it 63; 00147's
// transaction_voids (keyed to tenants, referenced by nothing) makes the stack of M17-28 and M17-29 64 -- each branch
// counted its own +n from 60, the merge adds both: 60 + 3 + 1; 00161's three (M17-31) make it 67; Q13-S2's three --
// 00182's employee_passwords and employee_password_links and 00185's business_deletion_requests (M16-51, M16-55) --
// make it 70.
const tenantsClosureRelations = 70

// probeAttempts is the retry budget, and it is dated rather than derived because
// nothing mechanical can pin "generous enough".
//
// 🔴 IT IS A CONTENTION BUDGET AND NOT A GATE: it carries no verdict on section 4.3. This test
// only rules once it HAS the locks, and a guard that is gone answers on the first attempt that
// gets them (the statement succeeds and the assertion goes red). More attempts cannot let a
// missing trigger through. What a larger budget costs is the time to report a really jammed
// database, and one probeLockTimeout waiter per lock in the queue of the other packages' statements.
//
// 40 -> 180 (T195, 2026-11-04). 40 attempts took 6.93 s on CI, and a TRUNCATE tenants CASCADE
// probe needs every table of the closure free at once. internal/domain/checkin's lock tests hold
// them with sleeps, so they do not shrink when the machine gets faster:
// TestHoldingWindow_GateLockWaitIsWrittenOnceMore and
// TestHoldingWindow_GateLockHeldThroughBothWaitsIsTheNamedCost are 10.5 s back to back and, with
// TestHoldingWindow_ProjectionLockWaitIsWrittenOnceMore and its twin 0.3 s later, 18 s (CI run
// 41766454159). `make test` compiling regexp and blowfish without the race detector moved
// internal/db up beside them: the probe ran 21 s after that window on the run without it
// (41739040505), inside it on 41746424472, 1 s before its 10.5 s stretch on 41766454159, and
// 41763980771 went red after 40 attempts. Measured with a side session holding one table of the
// closure: 180 attempts take 33 s, above the whole 18 s; a 12 s hold is answered at 12.1 s (attempt 69)
// where 40 attempts go red at 7 s.
//
// The earlier reasoning stands for the short holders it was about (2026-08-20: a session holding
// ROW EXCLUSIVE on transactions 60 % of the time leaves 0.6^40 ~ 1e-9): probeBackoff spreads the
// attempts over independent moments. It simply never met one holder longer than the whole budget.
// Exhausting the budget now does not mean "unlucky", and the message names who held the locks.
const probeAttempts = 180

// isLockContention answers whether err is the database saying "somebody else is
// holding this table", which is the one class of failure that says NOTHING about
// append-only and may therefore be retried.
//
// 🔴 THE GUARD'S OWN SQLSTATE MUST NEVER LAND HERE. If 23001 were classified as
// contention the loop would retry a working refusal forty times and then report a
// jammed database -- a red test, so not silent, but pointing at the wrong thing,
// which is exactly the misdiagnosis T57 exists to remove. TestIsLockContention
// pins the membership of this set.
func isLockContention(err error) bool {
	pg := asPgErr(err)
	if pg == nil {
		return false
	}
	return pg.Code == sqlstateLockNotAvailable || pg.Code == sqlstateDeadlockDetected
}

// probeBackoff spreads retries out instead of hot-spinning inside one holder's
// window. The JITTER is the load-bearing half, not the ramp: a holder that takes
// and releases on a fixed cycle (the 300ms-in-500ms amplifier above) would be
// sampled at the same phase every time by evenly spaced retries.
func probeBackoff(attempt int) time.Duration {
	d := probeLockTimeout * time.Duration(attempt)
	if d > 200*time.Millisecond {
		d = 200 * time.Millisecond
	}
	return d/2 + time.Duration(rand.Int63n(int64(d/2)+1))
}

// tryTruncate issues stmt inside a transaction that is ALWAYS rolled back and
// returns the error the statement produced (nil means it succeeded, which is the
// regression this file exists to catch). A lost lock race is retried rather than
// returned, so the caller's assertions only ever see an answer about append-only.
func tryTruncate(t *testing.T, d *DB, stmt string) error {
	t.Helper()
	var err error
	for attempt := 1; attempt <= probeAttempts; attempt++ {
		err = truncateOnce(t, d, stmt)
		if !isLockContention(err) {
			if attempt > 1 {
				t.Logf("%s: answered on attempt %d of %d (earlier attempts lost the lock race, which is not a verdict on the guard)",
					stmt, attempt, probeAttempts)
			}
			return err
		}
		time.Sleep(probeBackoff(attempt))
	}
	// 🔴 FATAL, NOT SKIP, AND THAT IS A DELIBERATE READING OF THIS REPOSITORY'S OWN
	// HISTORY. `make test`'s require-db-env gate exists because silently skipped
	// database tests let a green run hide four red-line proofs; adding a skip to the
	// section 4.3 TRUNCATE guard would rebuild that hole on the very test that
	// guards the red line. The message names the cause instead, so the failure
	// cannot be read as "append-only broke".
	// The holder is NOT named as a concurrent package (T63): on 2026-08-20 it was an abandoned agent
	// probe, a server-side BEGIN ... still open after its client gave up. The list below tells them
	// apart: a test's transaction is seconds old, a leftover is idle in transaction for minutes.
	t.Fatalf("%s: %d attempts in a row could not take the locks (last: %v). This is LOCK CONTENTION "+
		"-- the statement never reached the append-only trigger, so this is NOT a section 4.3 regression "+
		"and NOT a verdict on the guard. Something is holding these tables far longer than the suite does: "+
		"a concurrent package's test, or a session left open (an abandoned probe; see each holder's state "+
		"and transaction age). Holding them now: %s",
		stmt, probeAttempts, err, truncateLockHolders(t, d, stmt))
	return nil // unreachable: t.Fatalf calls runtime.Goexit
}

// truncateTarget is the table a TRUNCATE probe names.
var truncateTarget = regexp.MustCompile(`^TRUNCATE\s+(\w+)`)

// truncateLockHolders names the sessions holding a lock on a table stmt would have to lock: the
// table and everything that references it, at any depth (T63: a message that says only "contention"
// sent a reader after the wrong cause on 2026-08-20). It reads pg_locks and pg_stat_activity at the
// moment of asking, so a holder that has just gone is not in it, and it says so.
//
// IT DOES NOT PRINT THE HOLDER'S STATEMENT, and it did: a statement carrying literals brings them along,
// a test's message reaches CI's logs, the repository is public, and section 7 keeps addresses and tokens
// out of logs (T190's re-audit measured a fake address and a fake token landing in the message). The pid,
// the role, the state, the transaction's age and each lock with its table are enough to find the test.
func truncateLockHolders(t *testing.T, d *DB, stmt string) string {
	t.Helper()
	m := truncateTarget.FindStringSubmatch(stmt)
	if m == nil {
		return "(not a TRUNCATE probe: " + stmt + ")"
	}
	rows, err := d.pool.Query(context.Background(), `
		WITH RECURSIVE closure(oid) AS (
			SELECT to_regclass($1)::oid
			UNION
			SELECT con.conrelid FROM pg_constraint con JOIN closure c ON con.confrelid = c.oid WHERE con.contype = 'f'
		)
		SELECT a.pid, a.usename, a.state,
		       round(extract(epoch FROM clock_timestamp() - a.xact_start))::int,
		       string_agg(DISTINCT c.relname || ' ' || l.mode, ', ')
		  FROM pg_locks l
		  JOIN closure z ON z.oid = l.relation
		  JOIN pg_class c ON c.oid = l.relation
		  JOIN pg_stat_activity a ON a.pid = l.pid
		 WHERE l.granted AND a.pid <> pg_backend_pid()
		 GROUP BY a.pid, a.usename, a.state, a.xact_start
		 ORDER BY a.xact_start
		 LIMIT 12`, "public."+m[1])
	if err != nil {
		return fmt.Sprintf("(could not read pg_locks: %v)", err)
	}
	defer rows.Close()
	var lines []string
	for rows.Next() {
		var pid int32
		var age *int32
		var user, state, locks *string
		if err := rows.Scan(&pid, &user, &state, &age, &locks); err != nil {
			return fmt.Sprintf("(could not read pg_locks: %v)", err)
		}
		lines = append(lines, fmt.Sprintf("pid %d (%s, %s, transaction open %ds) holds %s",
			pid, deref(user), deref(state), derefInt(age), deref(locks)))
	}
	if err := rows.Err(); err != nil {
		return fmt.Sprintf("(could not read pg_locks: %v)", err)
	}
	if len(lines) == 0 {
		return "(nobody at this instant: the holder has just gone)"
	}
	return strings.Join(lines, " | ")
}

func deref(s *string) string {
	if s == nil {
		return "-"
	}
	return *s
}

func derefInt(n *int32) int32 {
	if n == nil {
		return -1
	}
	return *n
}

// TestAppendOnly_TruncateProbeNamesWhoHoldsTheLock is the message's own proof: a session holding a
// lock on the probe's table is named with its pid and its lock, and it is gone once it has let go. A
// lock on a table the probe has no business with is not reported against it. And what the holder last
// ran stays out of the message: a literal in it is the shape that would carry an address to CI's log.
func TestAppendOnly_TruncateProbeNamesWhoHoldsTheLock(t *testing.T) {
	owner := ownerDB(t)
	ctx := context.Background()
	hold := func(statements ...string) (pid string, release func()) {
		tx, err := owner.pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, q := range statements {
			if _, err := tx.Exec(ctx, q); err != nil {
				_ = tx.Rollback(ctx)
				t.Fatal(err)
			}
		}
		return fmt.Sprintf("pid %d ", tx.Conn().PgConn().PID()), func() {
			if err := tx.Rollback(ctx); err != nil {
				t.Fatal(err)
			}
		}
	}

	const literal = "t195-literal-of-the-holder@example.invalid"
	pid, release := hold(`LOCK TABLE legal_documents IN ACCESS SHARE MODE`, `SELECT '`+literal+`'`)
	got := truncateLockHolders(t, owner, "TRUNCATE legal_documents")
	if !strings.Contains(got, pid) || !strings.Contains(got, "legal_documents AccessShareLock") {
		t.Errorf("the message does not name the holder %q and its lock: %s", pid, got)
	}
	if strings.Contains(got, literal) || strings.Contains(got, "SELECT") {
		t.Errorf("the message carries what the holder ran, and with it the statement's literals: %s", got)
	}
	release()
	if got := truncateLockHolders(t, owner, "TRUNCATE legal_documents"); strings.Contains(got, pid) {
		t.Errorf("the message names %q after it let go: %s", pid, got)
	}

	pid, release = hold(`LOCK TABLE billing_periods IN ACCESS SHARE MODE`)
	defer release()
	if got := truncateLockHolders(t, owner, "TRUNCATE legal_documents"); strings.Contains(got, pid) {
		t.Errorf("a lock on another table is reported against the probe: %s", got)
	}
	if got := truncateLockHolders(t, owner, "TRUNCATE tenants CASCADE"); !strings.Contains(got, pid) {
		t.Errorf("a lock in the CASCADE's closure (billing_periods references tenants) is not named: %s", got)
	}
}

// truncateOnce is one attempt: begin, arm the timeout, issue the statement, roll
// back whatever happened.
func truncateOnce(t *testing.T, d *DB, stmt string) error {
	t.Helper()
	ctx := context.Background()
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	// Deferred BEFORE the statement runs: if the guard is gone and TRUNCATE
	// succeeds, this is what saves the database.
	defer func() {
		if e := tx.Rollback(ctx); e != nil && e != pgx.ErrTxClosed {
			t.Errorf("rollback after %q: %v", stmt, e)
		}
	}()
	if _, e := tx.Exec(ctx, "SET LOCAL lock_timeout = "+quoteMillis(probeLockTimeout)); e != nil {
		t.Fatalf("set lock_timeout: %v", e)
	}
	_, err = tx.Exec(ctx, stmt)
	return err
}

// quoteMillis renders d as a SQL string literal Postgres reads as milliseconds.
// SET does not take a bind parameter, so the value is formatted; it comes from a
// constant in this file and is integer milliseconds, never user input.
func quoteMillis(d time.Duration) string {
	return "'" + strconv.FormatInt(d.Milliseconds(), 10) + "ms'"
}

// countRows reads a table's size through the owner pool (which bypasses RLS, so
// the number is the whole table rather than one tenant's slice).
func countRows(t *testing.T, d *DB, table string) int64 {
	t.Helper()
	var n int64
	if err := d.pool.QueryRow(context.Background(), "SELECT count(*) FROM "+table).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

// TestAppendOnly_TruncateIsRefusedEvenForTheOwner is the F2 proof: the SUPERUSER
// that runs every migration cannot empty an append-only table.
//
// The role is proven at runtime (assertOwnerRole) for the reason case 5 in
// rls_test.go gives: naming a pool "owner" is not evidence, and a probe run as
// tappa_app would prove only that a privilege is missing -- the interesting claim
// is about the identity that HAS the privilege.
func TestAppendOnly_TruncateIsRefusedEvenForTheOwner(t *testing.T) {
	owner := ownerDB(t)
	assertOwnerRole(t, owner)

	for _, tc := range truncateTargets {
		t.Run(tc.name, func(t *testing.T) {
			before := countRows(t, owner, tc.name)

			err := tryTruncate(t, owner, tc.stmt)
			assertAppendOnlyTrigger(t, "owner "+tc.stmt, err)
			if pg := asPgErr(err); pg == nil || pg.Code != sqlstateRestrictViolation {
				t.Fatalf("%s: SQLSTATE = %v, want %s (the shared tappa_forbid_mutation RAISE)",
					tc.stmt, pg, sqlstateRestrictViolation)
			}

			// 🔴 THE MESSAGE MUST NAME THIS TABLE, AND A POSITIVE CONTROL IS WHY.
			// Dropping transactions_no_truncate left this subtest GREEN: the
			// statement carries CASCADE, so transaction_reviews' guard refused it
			// instead and the assertion above -- "some append-only table said no" --
			// was satisfied by the wrong table. Naming it makes each of the six
			// triggers individually load-bearing.
			if pg := asPgErr(err); !strings.Contains(pg.Message, "table "+tc.name+":") {
				t.Fatalf("%s was refused, but by %q -- the guard on %s itself is missing "+
					"and a neighbour's guard is covering for it", tc.stmt, pg.Message, tc.name)
			}

			// The rollback is belt; this is braces. A guard that raised AFTER the
			// rows were gone would still leave the table empty in this session.
			//
			// 🔴 THE ASSERTION IS ">=", NOT "==", AND THE FIRST DRAFT GOT THIS WRONG
			// IN A WAY THAT ONLY A FULL SUITE RUN COULD SHOW: `go test ./...` runs
			// other packages against the same database, and they INSERT audit rows
			// while this subtest runs. The first version demanded equality and went
			// red with "193 076 -> 193 077" -- a concurrent insert, not a truncation.
			// These tables are append-only, so their count can only GROW; a TRUNCATE
			// is the one thing that makes it FALL, which is exactly what this asks.
			if after := countRows(t, owner, tc.name); after < before {
				t.Fatalf("%s: row count FELL %d -> %d -- an append-only table lost rows",
					tc.stmt, before, after)
			}
		})
	}
}

// TestAppendOnly_TruncateCascadeIsRefusedToo is the finding the F2 measurement
// turned up and the reason six triggers are enough.
//
// A statement does not have to NAME an append-only table to empty it: TRUNCATE
// follows foreign keys when told to CASCADE, and this schema has two chains that
// end in section 4.3's own table --
//
//	policy_versions -> transactions -> transaction_reviews
//	tenants         -> (16 tables, among them transactions and audit_log)
//
// Measured before 00021 by creating the guard on the CHILD only, inside a rolled
// back transaction: the child's trigger fires on the cascaded truncation. So the
// guard on `transactions` is what refuses `TRUNCATE tenants CASCADE`, a statement
// that mentions neither transactions nor audit_log and would otherwise erase a
// whole business.
func TestAppendOnly_TruncateCascadeIsRefusedToo(t *testing.T) {
	owner := ownerDB(t)
	assertOwnerRole(t, owner)

	for _, tc := range []struct {
		name string
		stmt string
		// guardedBy is the append-only table the cascade reaches; the error must
		// name it, otherwise the statement was refused for some other reason (a
		// missing privilege, a FK) and this test would pass vacuously.
		guardedBy string
	}{
		{"policy_versions_cascade", "TRUNCATE policy_versions CASCADE", "policy_versions"},
		{"tenants_cascade", "TRUNCATE tenants CASCADE", "transactions"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			txnBefore := countRows(t, owner, "transactions")
			auditBefore := countRows(t, owner, "audit_log")

			err := tryTruncate(t, owner, tc.stmt)
			assertAppendOnlyTrigger(t, "owner "+tc.stmt, err)
			if pg := asPgErr(err); pg == nil || !strings.Contains(pg.Message, tc.guardedBy) {
				t.Fatalf("%s: error %v does not name %s -- the refusal must come from the "+
					"append-only guard, not from something else", tc.stmt, err, tc.guardedBy)
			}

			// ">=" for the reason spelled out in the previous test: concurrent
			// packages append to both tables while this runs, so equality is a
			// flake and a FALLING count is the real regression.
			if n := countRows(t, owner, "transactions"); n < txnBefore {
				t.Fatalf("transactions FELL %d -> %d after %s", txnBefore, n, tc.stmt)
			}
			if n := countRows(t, owner, "audit_log"); n < auditBefore {
				t.Fatalf("audit_log FELL %d -> %d after %s", auditBefore, n, tc.stmt)
			}
		})
	}
}

// TestAppendOnly_AppHasNoTruncatePrivilege is the privilege half of the belt, and
// it is a TEST rather than a REVOKE in the migration on purpose.
//
// Measured: tappa_app holds no TRUNCATE on any of the six, because db-init grants
// SELECT+INSERT by default and TRUNCATE is not one of the four DML privileges a
// pg_dump restore re-widens to (scripts/db-init/01-roles.sql measures that
// widening). A `REVOKE TRUNCATE` in 00021 would therefore be a no-op that READS
// like a working guard; an assertion cannot be a no-op -- it fails the day
// somebody grants it.
func TestAppendOnly_AppHasNoTruncatePrivilege(t *testing.T) {
	app := appDB(t)
	assertAppRole(t, app)

	for _, tc := range truncateTargets {
		t.Run(tc.name, func(t *testing.T) {
			var granted bool
			if err := app.pool.QueryRow(context.Background(),
				`SELECT has_table_privilege(current_user, $1, 'TRUNCATE')`, tc.name,
			).Scan(&granted); err != nil {
				t.Fatalf("has_table_privilege %s: %v", tc.name, err)
			}
			if granted {
				t.Fatalf("tappa_app holds TRUNCATE on %s -- the HTTP-facing role must not be "+
					"able to empty an append-only table (section 4.3)", tc.name)
			}
		})
	}
}

// TestAppendOnly_TruncateProbeCannotOutwaitTheDeadlockDetector is the gate under
// probeLockTimeout, and it exists because the number it guards was WRONG BY A
// FACTOR OF THIRTY in the shipped version of this file and nothing noticed.
//
// The old value was 30s against a 1s deadlock_timeout, i.e. the probe was
// guaranteed to sit in a cycle long enough for somebody's detector to fire, and
// the comment beside it asserted the opposite. A comment cannot hold an
// inequality; this reads BOTH operands from the live database and fails when it
// stops holding:
//
//	relations the widest probe locks  x  probeLockTimeout  <  deadlock_timeout
//
// The left operand is the transitive closure of "tables that reference tenants",
// which is what TRUNCATE ... CASCADE actually locks -- so ADDING A TENANT-SCOPED
// TABLE (CLAUDE.md section 6 makes tenant_id mandatory, so every new table joins
// this closure) walks the product toward the ceiling and this test says so before
// the flake comes back. Lowering the server's deadlock_timeout fails it too.
func TestAppendOnly_TruncateProbeCannotOutwaitTheDeadlockDetector(t *testing.T) {
	owner := ownerDB(t)
	ctx := context.Background()

	var deadlockMillis int64
	var unit string
	if err := owner.pool.QueryRow(ctx,
		`SELECT setting::bigint, unit FROM pg_settings WHERE name = 'deadlock_timeout'`,
	).Scan(&deadlockMillis, &unit); err != nil {
		t.Fatalf("read deadlock_timeout: %v", err)
	}
	// pg_settings reports this one in ms. Asserted rather than assumed: if a future
	// Postgres reported seconds, the comparison below would be off by 1000 and would
	// PASS, which is the direction that hurts.
	if unit != "ms" {
		t.Fatalf("deadlock_timeout is reported in %q, not ms -- the arithmetic below assumes ms", unit)
	}
	deadlock := time.Duration(deadlockMillis) * time.Millisecond

	// The closure TRUNCATE tenants CASCADE walks. UNION (not UNION ALL) so a
	// self-referencing FK terminates.
	var relations int64
	if err := owner.pool.QueryRow(ctx, `
		WITH RECURSIVE reached(rel) AS (
			SELECT 'tenants'::regclass
		  UNION
			SELECT c.conrelid
			FROM pg_constraint c JOIN reached r ON c.confrelid = r.rel
			WHERE c.contype = 'f'
		)
		SELECT count(*) FROM reached`,
	).Scan(&relations); err != nil {
		t.Fatalf("count cascade closure: %v", err)
	}
	if relations < 2 {
		t.Fatalf("the cascade closure of tenants is %d relation(s) -- the query has gone blind, "+
			"and a blind left operand makes this inequality pass for free", relations)
	}

	// probeLockTimeout is derived from tenantsClosureRelations and probeDeadlockTimeout (M17-31): both are checked
	// against the live database here, so a stale count or a moved deadlock_timeout is red by name.
	if deadlock != probeDeadlockTimeout {
		t.Errorf("deadlock_timeout is %v and probeDeadlockTimeout says %v: probeLockTimeout is derived from it -- "+
			"write the server's value down", deadlock, probeDeadlockTimeout)
	}
	if relations != tenantsClosureRelations {
		t.Errorf("the cascade closure of tenants is %d relations, and tenantsClosureRelations says %d: write the measured "+
			"count down (probeLockTimeout follows it; ADR 0052's M17-31 note)", relations, tenantsClosureRelations)
	}

	worst := time.Duration(relations) * probeLockTimeout
	t.Logf("widest probe locks %d relations x %v = %v worst-case hold, deadlock_timeout %v",
		relations, probeLockTimeout, worst, deadlock)
	if worst >= deadlock {
		t.Fatalf("probeLockTimeout %v x %d relations = %v, which is NOT below deadlock_timeout %v. "+
			"A waiter can see the cycle again and backlog T57 comes back -- lower probeLockTimeout "+
			"(the ceiling is %v) rather than raising the wait.",
			probeLockTimeout, relations, worst, deadlock, deadlock/time.Duration(relations))
	}
}

// TestIsLockContention pins WHICH failures may be retried, because that set is
// the whole safety argument for the retry loop: everything outside it reaches the
// caller's assertions unchanged.
//
// The case that matters is 23001. The append-only guard raises with it, and if it
// were ever classified as contention a working refusal would be retried away.
func TestIsLockContention(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"lock_timeout fired", &pgconn.PgError{Code: sqlstateLockNotAvailable, Message: "canceling statement due to lock timeout"}, true},
		{"detector picked us", &pgconn.PgError{Code: sqlstateDeadlockDetected, Message: "deadlock detected"}, true},
		{"the guard refusing -- MUST NOT be retried away", &pgconn.PgError{Code: sqlstateRestrictViolation, Message: "append-only table transactions: TRUNCATE is forbidden"}, false},
		{"permission denied", &pgconn.PgError{Code: sqlstateInsufficientPrivi, Message: "permission denied for table audit_log"}, false},
		{"TRUNCATE succeeded -- the regression this file catches", nil, false},
		{"not a Postgres error at all", errors.New("connection reset"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := isLockContention(tc.err); got != tc.want {
				t.Errorf("isLockContention(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}
