package db

// rollbackrehearsal_test.go -- the rehearsal of deploy/README.md's "Binary geri alma on kosulu" (00136; M17-04's rollback
// precondition) as a CI database test instead of a run on a developer's database. The four steps are read from the README,
// never copied here: a change to the runbook is a change to what this test runs.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/test/dbenv"
)

// rbHeading is the section's heading, its one anchor in the README; the section ends at the next "### ".
const rbHeading = "### \U0001f534 Binary geri alma \u00f6n ko\u015fulu"

// rbReason is the reason the ops block writes into every audit row it adds: the rehearsal's rows are found by it.
const rbReason = "binary_rollback_below_m17_04"

// rbSteps is the section's three SQL blocks in order -- step 1's count, step 2's ops block, step 3's three counts -- and
// the section's text, for the premises on step 4, which carries no SQL.
func rbSteps(t *testing.T) (count, ops, verify, section string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "deploy", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	doc := string(b)
	if n := strings.Count(doc, rbHeading); n != 1 {
		t.Fatalf("PREMISE: deploy/README.md holds %q %d times, want 1", rbHeading, n)
	}
	section = doc[strings.Index(doc, rbHeading):]
	if end := strings.Index(section[len(rbHeading):], "\n### "); end >= 0 {
		section = section[:len(rbHeading)+end]
	}
	var blocks []string
	rest := section
	for {
		at := strings.Index(rest, "```sql\n")
		if at < 0 {
			break
		}
		rest = rest[at+len("```sql\n"):]
		end := strings.Index(rest, "```")
		if end < 0 {
			t.Fatal("PREMISE: an unterminated ```sql block in the section")
		}
		blocks = append(blocks, rbDedent(rest[:end]))
		rest = rest[end+len("```"):]
	}
	if len(blocks) != 3 {
		t.Fatalf("PREMISE: the section holds %d SQL blocks, want 3 (step 1's count, step 2's ops block, step 3's counts)", len(blocks))
	}
	return blocks[0], blocks[1], blocks[2], section
}

// rbDedent takes away the list item's indentation the README's blocks carry (the SQL is unchanged: no literal in these
// blocks spans a line).
func rbDedent(block string) string {
	lines := strings.Split(strings.Trim(block, "\n"), "\n")
	cut := -1
	for _, l := range lines {
		if strings.TrimSpace(l) == "" {
			continue
		}
		if n := len(l) - len(strings.TrimLeft(l, " ")); cut < 0 || n < cut {
			cut = n
		}
	}
	for i, l := range lines {
		if len(l) >= cut {
			lines[i] = l[cut:]
		}
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// rbGuardOut is block without its role guard -- the DO $$ ... $$; block T22's count carries too, which stops a role that
// is neither superuser nor BYPASSRLS with 42501 before FORCE ROW LEVEL SECURITY could make it read a false 0 -- and
// whether the guard is there, whole.
func rbGuardOut(block string) (string, bool) {
	at := strings.Index(block, "DO $$\n")
	if at < 0 {
		return block, false
	}
	end := strings.Index(block[at:], "\n$$;")
	if end < 0 {
		return block, false
	}
	guard := block[at : at+end+len("\n$$;")]
	whole := strings.Contains(guard, "(rolsuper OR rolbypassrls)") && strings.Contains(guard, "USING ERRCODE = 'insufficient_privilege'") &&
		strings.Count(block, "DO $$") == 1
	return block[:at] + block[at+end+len("\n$$;"):], whole
}

// rbRowsOf is the results that return rows: a block's DO guard answers with none.
func rbRowsOf(results []*pgconn.Result) []*pgconn.Result {
	var out []*pgconn.Result
	for _, r := range results {
		if len(r.FieldDescriptions) > 0 {
			out = append(out, r)
		}
	}
	return out
}

// rbCounts is step 3's three counts, in the README's order.
func rbCounts(t *testing.T, results []*pgconn.Result) []int {
	t.Helper()
	rows := rbRowsOf(results)
	if len(rows) != 3 {
		t.Fatalf("step 3 returned %d counts, want 3", len(rows))
	}
	var out []int
	for i, r := range rows {
		if len(r.Rows) != 1 || len(r.Rows[0]) != 1 {
			t.Fatalf("step 3's count %d: %d rows", i+1, len(r.Rows))
		}
		out = append(out, rbInt(t, r.Rows[0][0]))
	}
	return out
}

// rbVerbs is what would end or change the test's transaction from inside step 2's body, as words: the block's reason
// string (binary_rollback_below_m17_04) is not the verb.
var rbVerbs = regexp.MustCompile(`(?i)\b(BEGIN|COMMIT|ROLLBACK|SAVEPOINT|START\s+TRANSACTION|SET\s+TRANSACTION|SET\s+SESSION|ABORT|END)\b`)

// rbTxBody is a block between its opening (BEGIN; for step 2's ops block, BEGIN READ ONLY; for the read-only steps 1
// and 3, as T22's count) and its end (COMMIT; or ROLLBACK;), checked to be that one transaction with its whole role
// guard and nothing else in it that ends or splits it: what ran in the README's transaction is exactly what runs here
// inside the test's own -- whose fixture the block's own ROLLBACK would take away.
func rbTxBody(t *testing.T, name, block, begin, end string) string {
	t.Helper()
	if !strings.HasPrefix(block, begin+"\n") || !strings.HasSuffix(block, "\n"+end) {
		t.Fatalf("PREMISE: %s's block is not one %s ... %s transaction:\n%s", name, begin, end, block)
	}
	body := strings.TrimSuffix(strings.TrimPrefix(block, begin+"\n"), end)
	scan, guarded := rbGuardOut(body)
	if !guarded {
		t.Fatalf("PREMISE: %s's block lost its role guard", name)
	}
	if verb := rbVerbs.FindString(scan); verb != "" {
		t.Fatalf("PREMISE: %s's block carries %q inside its transaction, which would end or change the test's", name, verb)
	}
	return body
}

// rbRetryable is the SQLSTATEs the README tells the operator to answer by running the block again (lock_timeout, a
// deadlock with a concurrent acceptance) and the REPEATABLE READ conflict with another package's write to a row the
// global block updates: the database is shared with the other packages' tests.
//
// A deadlock's victim is the server's choice: it can be the other package's transaction, which then fails in its own
// test instead of this one. That is rare: the block takes its table lock first (SHARE ROW EXCLUSIVE on admin_users,
// under a 1 s lock_timeout), so the likely cycles are two. A transaction that locked an invite or session row first (an
// acceptance, a panel request's session stamp) and then writes admin_users waits on this block's table lock while the
// block's UPDATE waits on its row. A transaction that locked an admin_users row with SELECT ... FOR UPDATE (a row
// lock, which SHARE ROW EXCLUSIVE does not block) and then wants a row this block has written waits on the block while
// the block's UPDATE of admin_users waits on its row. Either must fall inside the block's few milliseconds; the shared
// operator-tables lock keeps the Down walks, the long holders of these tables, out of the window.
var rbRetryable = []string{"55P03", "40P01", "40001"}

type rbRetry struct{ code string }

func (e rbRetry) Error() string { return "retryable SQLSTATE " + e.code }

// rbRun sends sql in one simple-protocol message and returns its results; a retryable server error comes back as
// rbRetry, any other error fails the test. One message stops at its first error, as the README's invocation does
// (psql -X -v ON_ERROR_STOP=1); plain psql sends statement after statement and runs on past an error, which the
// blocks' own transactions answer (an aborted transaction runs no later statement).
func rbRun(t *testing.T, conn *pgx.Conn, what, sql string) ([]*pgconn.Result, error) {
	t.Helper()
	results, err := conn.PgConn().Exec(context.Background(), sql).ReadAll()
	if err == nil {
		return results, nil
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) && slices.Contains(rbRetryable, pg.Code) {
		return nil, rbRetry{pg.Code}
	}
	t.Fatalf("%s: %v", what, err)
	return nil, nil
}

func rbInt(t *testing.T, v []byte) int {
	t.Helper()
	n, err := strconv.Atoi(string(v))
	if err != nil {
		t.Fatalf("a count %q: %v", v, err)
	}
	return n
}

func rbHex(t *testing.T) string {
	t.Helper()
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

// rbWorld is one attempt's fixture, written inside the test's transaction: a business with an owner, two branch managers
// ('locations': one active, one already disabled -- step 1 counts every row, whatever its status), a head-office manager
// ('all': the control the block must not touch), live and revoked sessions, and a pending and an expired manager invite.
type rbWorld struct {
	tenant, owner, active, disabled, head                               uuid.UUID
	activeLive, activeRevoked, disabledLive, headLive, pending, expired uuid.UUID
}

func rbFixture(t *testing.T, conn *pgx.Conn) (rbWorld, error) {
	t.Helper()
	ctx := context.Background()
	w := rbWorld{tenant: uuid.New(), owner: uuid.New(), active: uuid.New(), disabled: uuid.New(), head: uuid.New()}
	exec := func(sql string, args ...any) error {
		_, err := conn.Exec(ctx, sql, args...)
		var pg *pgconn.PgError
		if errors.As(err, &pg) && slices.Contains(rbRetryable, pg.Code) {
			return rbRetry{pg.Code}
		}
		if err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		return nil
	}
	if err := exec(`INSERT INTO tenants (id, name, vat_number, business_type, structure, timezone) VALUES ($1, 'rollback rehearsal', $2, 'restaurant', 'multi', 'Europe/Malta')`,
		w.tenant, "VAT-RB-"+w.tenant.String()); err != nil {
		return w, err
	}
	member := func(id uuid.UUID, role, status, mode string) error {
		return exec(`INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role, status, scope_mode) VALUES ($1, $2, 'RB Member', $3, $4, $5, $6, $7)`,
			id, w.tenant, "rb-"+id.String()[:12]+"@example.test", "$2a$12$"+strings.Repeat("h", 53), role, status, mode)
	}
	for _, m := range []struct {
		id                 uuid.UUID
		role, status, mode string
	}{
		{w.owner, "owner", "active", "all"},
		{w.active, "manager", "active", "locations"},
		{w.disabled, "manager", "disabled", "locations"},
		{w.head, "manager", "active", "all"},
	} {
		if err := member(m.id, m.role, m.status, m.mode); err != nil {
			return w, err
		}
	}
	session := func(admin uuid.UUID, revoked bool) (uuid.UUID, error) {
		id := uuid.New()
		var at *time.Time
		if revoked {
			r := time.Now().Add(-time.Hour)
			at = &r
		}
		return id, exec(`INSERT INTO admin_sessions (id, tenant_id, admin_user_id, token_hash, revoked_at) VALUES ($1, $2, $3, $4, $5)`,
			id, w.tenant, admin, rbHex(t), at)
	}
	var err error
	if w.activeLive, err = session(w.active, false); err != nil {
		return w, err
	}
	if w.activeRevoked, err = session(w.active, true); err != nil {
		return w, err
	}
	if w.disabledLive, err = session(w.disabled, false); err != nil {
		return w, err
	}
	if w.headLive, err = session(w.head, false); err != nil {
		return w, err
	}
	invite := func(created, expires string) (uuid.UUID, error) {
		id := uuid.New()
		return id, exec(`INSERT INTO admin_invites (id, tenant_id, email, full_name, role, token_hash, invited_by, created_at, expires_at)
		                 VALUES ($1, $2, $3, 'RB Invitee', 'manager', $4, $5, now() + $6::text::interval, now() + $7::text::interval)`,
			id, w.tenant, "rb-invite-"+id.String()[:12]+"@example.test", rbHex(t), w.owner, created, expires)
	}
	if w.pending, err = invite("0 seconds", "1 day"); err != nil {
		return w, err
	}
	if w.expired, err = invite("-2 days", "-1 day"); err != nil {
		return w, err
	}
	return w, nil
}

// rbState is the fixture's rows as the block leaves them, read inside the transaction.
type rbState struct {
	status             map[uuid.UUID]string
	sessionLive        map[uuid.UUID]bool
	inviteCancelled    map[uuid.UUID]bool
	inviteAudits       []int       // admin.invite.cancelled rows' counts, the rehearsal's reason
	membershipAudits   []uuid.UUID // admin.membership.disabled rows' targets, the rehearsal's reason
	membershipWasValue map[uuid.UUID]string
}

func rbRead(t *testing.T, conn *pgx.Conn, w rbWorld) rbState {
	t.Helper()
	ctx := context.Background()
	s := rbState{status: map[uuid.UUID]string{}, sessionLive: map[uuid.UUID]bool{}, inviteCancelled: map[uuid.UUID]bool{},
		membershipWasValue: map[uuid.UUID]string{}}
	scan := func(sql string, each func(pgx.Rows) error) {
		t.Helper()
		rows, err := conn.Query(ctx, sql, w.tenant)
		if err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		defer rows.Close()
		for rows.Next() {
			if err := each(rows); err != nil {
				t.Fatal(err)
			}
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
	}
	scan(`SELECT id, status FROM admin_users WHERE tenant_id = $1`, func(r pgx.Rows) error {
		var id uuid.UUID
		var st string
		err := r.Scan(&id, &st)
		s.status[id] = st
		return err
	})
	scan(`SELECT id, revoked_at IS NULL FROM admin_sessions WHERE tenant_id = $1`, func(r pgx.Rows) error {
		var id uuid.UUID
		var live bool
		err := r.Scan(&id, &live)
		s.sessionLive[id] = live
		return err
	})
	scan(`SELECT id, cancelled_at IS NOT NULL FROM admin_invites WHERE tenant_id = $1`, func(r pgx.Rows) error {
		var id uuid.UUID
		var c bool
		err := r.Scan(&id, &c)
		s.inviteCancelled[id] = c
		return err
	})
	scan(`SELECT action, target, coalesce(detail->>'count', ''), coalesce(detail->>'was', '') FROM audit_log
	       WHERE tenant_id = $1 AND detail->>'reason' = '`+rbReason+`' ORDER BY target`, func(r pgx.Rows) error {
		var action, target, count, was string
		if err := r.Scan(&action, &target, &count, &was); err != nil {
			return err
		}
		switch action {
		case "admin.invite.cancelled":
			s.inviteAudits = append(s.inviteAudits, rbInt(t, []byte(count)))
		case "admin.membership.disabled":
			id, err := uuid.Parse(target)
			if err != nil {
				return err
			}
			s.membershipAudits = append(s.membershipAudits, id)
			s.membershipWasValue[id] = was
		default:
			t.Errorf("an audit row %q with the rehearsal's reason", action)
		}
		return nil
	})
	return s
}

// rbAttempt is one rehearsal: fixture, then steps 1 to 3 inside a savepoint, the savepoint rolled back, the transaction
// rolled back. A retryable SQLSTATE anywhere ends the attempt (rolled back whole) as rbRetry.
func rbAttempt(t *testing.T, conn *pgx.Conn, count, body, verify string) (rbWorld, error) {
	t.Helper()
	ctx := context.Background()
	if _, err := conn.Exec(ctx, `BEGIN ISOLATION LEVEL REPEATABLE READ`); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = conn.Exec(context.Background(), `ROLLBACK`) }()

	// The baseline: step 3's counts as the transaction's first statement, which fixes the snapshot (T22's technique).
	// Every row they count that is not the fixture's is here, so the counts after the savepoint's rollback are this
	// plus the fixture's alone.
	results, err := rbRun(t, conn, "step 3's baseline", verify)
	if err != nil {
		return rbWorld{}, err
	}
	base := rbCounts(t, results)

	w, err := rbFixture(t, conn)
	if err != nil {
		return w, err
	}
	if _, err := conn.Exec(ctx, `SAVEPOINT rb_rehearsal`); err != nil {
		t.Fatal(err)
	}

	// Step 1: every 'locations' row counted, whatever its status.
	if results, err = rbRun(t, conn, "step 1", count); err != nil {
		return w, err
	}
	tables := rbRowsOf(results)
	if len(tables) != 1 {
		t.Fatalf("step 1 returned %d tables, want 1", len(tables))
	}
	var rows, active = -1, -1
	for _, r := range tables[0].Rows {
		if string(r[0]) == w.tenant.String() {
			rows, active = rbInt(t, r[1]), rbInt(t, r[2])
		}
	}
	if rows != 2 || active != 1 {
		t.Errorf("step 1 for the fixture's business: rows %d, active %d; want 2 and 1 (the disabled branch manager counted too, the head office one not)", rows, active)
	}

	// Step 2: the ops block's body, as the README's one transaction runs it.
	if _, err := rbRun(t, conn, "step 2", body); err != nil {
		return w, err
	}

	// Step 3: the three counts, each 0. The transaction's snapshot holds every row step 2 saw; another package's row
	// committed after it is not in the snapshot, so a count here is the block's own outcome, not a race.
	if results, err = rbRun(t, conn, "step 3", verify); err != nil {
		return w, err
	}
	if after := rbCounts(t, results); !slices.Equal(after, []int{0, 0, 0}) {
		t.Errorf("step 3's counts after step 2 are %v, want [0 0 0]", after)
	}

	got := rbRead(t, conn, w)
	for id, want := range map[uuid.UUID]string{w.owner: "active", w.active: "disabled", w.disabled: "disabled", w.head: "active"} {
		if got.status[id] != want {
			t.Errorf("after step 2 a member's status is %q, want %q", got.status[id], want)
		}
	}
	for id, want := range map[uuid.UUID]bool{w.activeLive: false, w.activeRevoked: false, w.disabledLive: false, w.headLive: true} {
		if got.sessionLive[id] != want {
			t.Errorf("after step 2 a session's liveness is %v, want %v (the head office manager's stays live)", got.sessionLive[id], want)
		}
	}
	if !got.inviteCancelled[w.pending] || got.inviteCancelled[w.expired] {
		t.Errorf("after step 2: pending invite cancelled %v, expired invite cancelled %v; want true and false",
			got.inviteCancelled[w.pending], got.inviteCancelled[w.expired])
	}
	if !slices.Equal(got.inviteAudits, []int{1}) {
		t.Errorf("the business's admin.invite.cancelled rows carry the counts %v, want [1] (one row per business)", got.inviteAudits)
	}
	wantTargets := []uuid.UUID{w.active, w.disabled}
	slices.SortFunc(wantTargets, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
	if !slices.Equal(got.membershipAudits, wantTargets) {
		t.Errorf("admin.membership.disabled targets %v, want the two branch managers %v", got.membershipAudits, wantTargets)
	}
	if got.membershipWasValue[w.active] != "active" || got.membershipWasValue[w.disabled] != "disabled" {
		t.Errorf("the audit rows' was: %v, want active and disabled", got.membershipWasValue)
	}

	// Nothing outlives the block's transaction once it is rolled back: the savepoint stands in for it.
	if _, err := conn.Exec(ctx, `ROLLBACK TO SAVEPOINT rb_rehearsal`); err != nil {
		t.Fatal(err)
	}
	back := rbRead(t, conn, w)
	if back.status[w.active] != "active" || back.status[w.disabled] != "disabled" || !back.sessionLive[w.activeLive] ||
		!back.sessionLive[w.disabledLive] || back.inviteCancelled[w.pending] || len(back.inviteAudits)+len(back.membershipAudits) != 0 {
		t.Errorf("after the rollback the fixture is not as written: %+v", back)
	}
	// Step 3 sees what it is there to see: with the block undone the same three counts read the baseline plus the
	// fixture's exactly -- its one active branch manager, its one pending manager invite and its two live branch-manager
	// sessions (the join reads scope_mode, not status: the disabled manager's live session counts). A count that could
	// not see these rows would have read 0 above too.
	if results, err = rbRun(t, conn, "step 3 after the rollback", verify); err != nil {
		return w, err
	}
	again := rbCounts(t, results)
	if added := []int{again[0] - base[0], again[1] - base[1], again[2] - base[2]}; !slices.Equal(added, []int{1, 1, 2}) {
		t.Errorf("step 3 with the block undone counts the fixture as %v (baseline %v, now %v), want [1 1 2]", added, base, again)
	}
	if _, err := conn.Exec(ctx, `ROLLBACK`); err != nil {
		t.Fatal(err)
	}
	return w, nil
}

// TestRollbackRehearsalDB_TheFourStepsLeaveNoBranchManagerAndPersistNothing (00136, M17-04's rollback precondition):
// deploy/README.md's four steps, read from the README, run under the owner (tappa_owner, as the README says; RLS would
// hide rows from tappa_app) on the migrated schema, inside a transaction that is rolled back.
//
//   - Step 1 counts the fixture's two 'locations' rows, the disabled one too, and not the head office manager.
//   - Step 2 (the ops block, between its BEGIN and COMMIT) disables both branch managers, revokes their live sessions,
//     cancels the pending manager invite and writes one admin.invite.cancelled row for the business and one
//     admin.membership.disabled row per branch manager; the owner, the head office manager, its session and the
//     expired invite are untouched.
//   - Step 3's three counts are 0.
//   - Step 4 is a rule with no SQL ("not re-enabled until the forward deploy"); the test holds the section to it.
//   - Nothing persists: rolled back to the savepoint before the steps, the fixture is as written and no audit row has the
//     rehearsal's reason; after the transaction's rollback a new connection finds no row of the fixture's business.
//
// The block is global (every business's 'locations' rows): in the shared CI database it locks admin_users for a few
// milliseconds and touches other packages' rows inside a transaction that is never committed. The operator-tables test
// lock is held shared, so no Down walk runs beside it; its lock_timeout, a deadlock and a REPEATABLE READ conflict with
// another package's write are retried, as the README says to run the block again.
//
//   - Step 3 detects what it is there to detect: run first as the baseline and again after the savepoint's rollback,
//     it counts the fixture's 1 active branch manager, 1 pending invite and 2 live branch-manager sessions exactly.
//   - The role belt: under tappa_app (RLS, FORCE) each of the three blocks, whole, stops at its guard with 42501 and
//     prints no count; the owner's run above is the control. Steps 1 and 3 are READ ONLY transactions (a write spliced
//     in is refused with 25006), so a guard's error leaves no later statement to print a false 0 even when psql runs on
//     past errors. The attempt runs each block's body inside its own transaction: the blocks' BEGIN ... ROLLBACK and
//     BEGIN ... COMMIT would end the test's.
//
// MUTATION: drop the sessions UPDATE from the README's block -> step 3's third count is at least 2 (the fixture's two
// live branch-manager sessions, one of a disabled manager: the join does not read status) and the live sessions stay
// live -> red. Break step 3's session join (a predicate that matches nothing) -> it still reads 0 after step 2 but
// not the fixture's 2 after the rollback -> red. Commit the transaction instead of rolling it back -> the new
// connection finds the business -> red. Drop a block's guard -> the role belt is red.
func TestRollbackRehearsalDB_TheFourStepsLeaveNoBranchManagerAndPersistNothing(t *testing.T) {
	ownerDSN := os.Getenv("DATABASE_MIGRATE_URL")
	if ownerDSN == "" {
		dbenv.Skip(t, "DATABASE_MIGRATE_URL is required (real Postgres, the owner role)")
	}
	count, ops, verify, section := rbSteps(t)
	countBody := rbTxBody(t, "step 1", count, "BEGIN READ ONLY;", "ROLLBACK;")
	body := rbTxBody(t, "step 2", ops, "BEGIN;", "COMMIT;")
	verifyBody := rbTxBody(t, "step 3", verify, "BEGIN READ ONLY;", "ROLLBACK;")
	for _, must := range []string{"SET LOCAL lock_timeout", "LOCK TABLE public.admin_users IN SHARE ROW EXCLUSIVE MODE"} {
		if !strings.Contains(body, must) {
			t.Fatalf("PREMISE: step 2's body lost %q", must)
		}
	}
	if !strings.Contains(section, "psql -X -v ON_ERROR_STOP=1") {
		t.Fatal("PREMISE: the section no longer names the invocation that stops at the first error")
	}
	if !strings.Contains(section, "4. **Bu y\u00f6neticiler ileri deploy'a kadar yeniden etkinle\u015ftirilmez.**") {
		t.Fatal("PREMISE: the section's step 4 is not the rule this test reads it as (no SQL: not re-enabled until the forward deploy)")
	}
	if n := strings.Count(verify, "SELECT count(*)"); n != 3 {
		t.Fatalf("PREMISE: step 3 holds %d counts, want 3", n)
	}

	// Steps 1 and 3 write nothing: their READ ONLY holds -- the same block with a write spliced before its ROLLBACK is
	// refused with 25006 (T22's probe).
	t.Run("the read-only steps write nothing", func(t *testing.T) {
		for _, b := range []struct{ name, sql string }{{"step 1", count}, {"step 3", verify}} {
			owner, err := pgx.Connect(context.Background(), ownerDSN)
			if err != nil {
				t.Fatal(err)
			}
			probe := strings.TrimSuffix(b.sql, "ROLLBACK;") + "CREATE TABLE zz_rb_read_only_probe ();\nROLLBACK;"
			_, err = owner.PgConn().Exec(context.Background(), probe).ReadAll()
			_ = owner.Close(context.Background())
			var pg *pgconn.PgError
			if !errors.As(err, &pg) || pg.Code != "25006" {
				t.Errorf("CONTROL: %s with a write spliced before its ROLLBACK: %v, want 25006 (read-only transaction)", b.name, err)
			}
		}
	})

	t.Run("the role belt", func(t *testing.T) {
		appDSN := os.Getenv("DATABASE_URL")
		if appDSN == "" {
			dbenv.Skip(t, "DATABASE_URL is required (the tappa_app role)")
		}
		for _, b := range []struct{ name, sql string }{{"step 1", count}, {"step 2", ops}, {"step 3", verify}} {
			app, err := pgx.Connect(context.Background(), appDSN)
			if err != nil {
				t.Fatal(err)
			}
			results, err := app.PgConn().Exec(context.Background(), b.sql).ReadAll()
			_ = app.Close(context.Background())
			var pg *pgconn.PgError
			if !errors.As(err, &pg) || pg.Code != "42501" || !strings.Contains(pg.Message, "neither superuser nor BYPASSRLS") {
				t.Errorf("%s under tappa_app: %v, want its guard's 42501", b.name, err)
			}
			if len(rbRowsOf(results)) != 0 {
				t.Errorf("%s under tappa_app printed a result", b.name)
			}
		}
	})

	ctx := context.Background()
	// THE OPERATOR-TABLES LOCK, SHARED, FOR THE WHOLE REHEARSAL (opTx's protocol, operatorTablesTestLock): a Down walk
	// holds ACCESS EXCLUSIVE on admin_users for longer than the block's 1 s lock_timeout and its retries; with the lock
	// held no walk starts until the rehearsal ends, and one already running is waited for here, before the block.
	// Each connection of the rehearsal carries the test's name (opAppName): internal/handler's lock recorder then
	// names this test, not "no application", when its block holds admin_users.
	ownerCfg, err := pgx.ParseConfig(ownerDSN)
	if err != nil {
		t.Fatalf("parse the owner connection string: %v", err)
	}
	ownerCfg.RuntimeParams["application_name"] = opAppName(t)
	lock, err := pgx.ConnectConfig(ctx, ownerCfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lock.Close(context.Background()) })
	if _, err := lock.Exec(ctx, `SELECT pg_advisory_lock_shared(hashtext($1))`, operatorTablesTestLock); err != nil {
		t.Fatalf("operator-tables test lock: %v", err)
	}
	conn, err := pgx.ConnectConfig(ctx, ownerCfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })

	const attempts = 8
	var w rbWorld
	for i := 1; ; i++ {
		w, err = rbAttempt(t, conn, countBody, body, verifyBody)
		var retry rbRetry
		if err == nil {
			break
		}
		if !errors.As(err, &retry) || i == attempts {
			t.Fatalf("attempt %d: %v", i, err)
		}
		t.Logf("attempt %d ended on SQLSTATE %s (another package's write); running the block again", i, retry.code)
		time.Sleep(time.Duration(i) * 100 * time.Millisecond)
	}

	fresh, err := pgx.ConnectConfig(ctx, ownerCfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = fresh.Close(context.Background()) }()
	var left int
	if err := fresh.QueryRow(ctx, `SELECT (SELECT count(*) FROM tenants WHERE id = $1) + (SELECT count(*) FROM admin_users WHERE tenant_id = $1)
	                                     + (SELECT count(*) FROM admin_sessions WHERE tenant_id = $1) + (SELECT count(*) FROM admin_invites WHERE tenant_id = $1)
	                                     + (SELECT count(*) FROM audit_log WHERE tenant_id = $1)`, w.tenant).Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left != 0 {
		t.Errorf("%d row(s) of the rehearsal's business persist after its transaction was rolled back, want 0", left)
	}
}
