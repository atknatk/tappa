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

// rbVerbs is what would end or change the test's transaction from inside step 2's body, as words: the block's reason
// string (binary_rollback_below_m17_04) is not the verb.
var rbVerbs = regexp.MustCompile(`(?i)\b(BEGIN|COMMIT|ROLLBACK|SAVEPOINT|START\s+TRANSACTION|SET\s+TRANSACTION|SET\s+SESSION|ABORT|END)\b`)

// rbOpsBody is the ops block between its BEGIN; and its COMMIT;, checked to be one transaction with nothing in it that
// ends or splits it: what ran in the README's transaction is exactly what runs here inside the test's savepoint.
func rbOpsBody(t *testing.T, ops string) string {
	t.Helper()
	if !strings.HasPrefix(ops, "BEGIN;\n") || !strings.HasSuffix(ops, "\nCOMMIT;") {
		t.Fatalf("PREMISE: step 2's block is not one BEGIN; ... COMMIT; transaction:\n%s", ops)
	}
	body := strings.TrimSuffix(strings.TrimPrefix(ops, "BEGIN;\n"), "COMMIT;")
	if verb := rbVerbs.FindString(body); verb != "" {
		t.Fatalf("PREMISE: step 2's body carries %q, which would end or change the test's transaction", verb)
	}
	for _, must := range []string{"SET LOCAL lock_timeout", "LOCK TABLE public.admin_users IN SHARE ROW EXCLUSIVE MODE"} {
		if !strings.Contains(body, must) {
			t.Fatalf("PREMISE: step 2's body lost %q", must)
		}
	}
	return body
}

// rbRetryable is the SQLSTATEs the README tells the operator to answer by running the block again (lock_timeout, a
// deadlock with a concurrent acceptance) and the REPEATABLE READ conflict with another package's write to a row the
// global block updates: the database is shared with the other packages' tests.
var rbRetryable = []string{"55P03", "40P01", "40001"}

type rbRetry struct{ code string }

func (e rbRetry) Error() string { return "retryable SQLSTATE " + e.code }

// rbRun sends sql in one simple-protocol message (psql's way) and returns its results; a retryable server error comes
// back as rbRetry, any other error fails the test.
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

	w, err := rbFixture(t, conn)
	if err != nil {
		return w, err
	}
	if _, err := conn.Exec(ctx, `SAVEPOINT rb_rehearsal`); err != nil {
		t.Fatal(err)
	}

	// Step 1: every 'locations' row counted, whatever its status.
	results, err := rbRun(t, conn, "step 1", count)
	if err != nil {
		return w, err
	}
	if len(results) != 1 {
		t.Fatalf("step 1 returned %d results, want 1", len(results))
	}
	var rows, active = -1, -1
	for _, r := range results[0].Rows {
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
	results, err = rbRun(t, conn, "step 3", verify)
	if err != nil {
		return w, err
	}
	if len(results) != 3 {
		t.Fatalf("step 3 returned %d results, want 3 counts", len(results))
	}
	for i, r := range results {
		if len(r.Rows) != 1 || len(r.Rows[0]) != 1 {
			t.Fatalf("step 3's count %d: %d rows", i+1, len(r.Rows))
		}
		if n := rbInt(t, r.Rows[0][0]); n != 0 {
			t.Errorf("step 3's count %d is %d after step 2, want 0", i+1, n)
		}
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
// MUTATION: drop the sessions UPDATE from the README's block -> step 3's third count is 1 and the live sessions stay
// live -> red. Commit the transaction instead of rolling it back -> the new connection finds the business -> red.
func TestRollbackRehearsalDB_TheFourStepsLeaveNoBranchManagerAndPersistNothing(t *testing.T) {
	ownerDSN := os.Getenv("DATABASE_MIGRATE_URL")
	if ownerDSN == "" {
		t.Skip("DATABASE_MIGRATE_URL is required (real Postgres, the owner role)")
	}
	count, ops, verify, section := rbSteps(t)
	body := rbOpsBody(t, ops)
	if !strings.Contains(section, "4. **Bu y\u00f6neticiler ileri deploy'a kadar yeniden etkinle\u015ftirilmez.**") {
		t.Fatal("PREMISE: the section's step 4 is not the rule this test reads it as (no SQL: not re-enabled until the forward deploy)")
	}
	if n := strings.Count(verify, "SELECT count(*)"); n != 3 {
		t.Fatalf("PREMISE: step 3 holds %d counts, want 3", n)
	}

	ctx := context.Background()
	// THE OPERATOR-TABLES LOCK, SHARED, FOR THE WHOLE REHEARSAL (opTx's protocol, operatorTablesTestLock): a Down walk
	// holds ACCESS EXCLUSIVE on admin_users for longer than the block's 1 s lock_timeout and its retries; with the lock
	// held no walk starts until the rehearsal ends, and one already running is waited for here, before the block.
	lock, err := pgx.Connect(ctx, ownerDSN)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lock.Close(context.Background()) })
	if _, err := lock.Exec(ctx, `SELECT pg_advisory_lock_shared(hashtext($1))`, operatorTablesTestLock); err != nil {
		t.Fatalf("operator-tables test lock: %v", err)
	}
	conn, err := pgx.Connect(ctx, ownerDSN)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })

	const attempts = 8
	var w rbWorld
	for i := 1; ; i++ {
		w, err = rbAttempt(t, conn, count, body, verify)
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

	fresh, err := pgx.Connect(ctx, ownerDSN)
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
