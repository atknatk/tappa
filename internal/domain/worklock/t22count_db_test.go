package worklock_test

// t22count_db_test.go -- M17-41 row 11: T22 (a)'s count of the unit-weeks locked before Phase E, run as deploy/README.md
// writes it ("T22 (a) sayımı"). The text is read from the README, never copied here.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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

// t22Marker is the count's column, the block's one anchor in the README.
const t22Marker = "AS pre_phase_e_locked_unit_weeks"

// t22Block is deploy/README.md's whole read-only block around the count, from its BEGIN READ ONLY to its ROLLBACK, the
// role guard included, exactly as psql would send it (the block takes no parameter).
func t22Block(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "deploy", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	doc := string(b)
	if n := strings.Count(doc, t22Marker); n != 1 {
		t.Fatalf("PREMISE: deploy/README.md holds %q %d times, want 1", t22Marker, n)
	}
	at := strings.Index(doc, t22Marker)
	from := strings.LastIndex(doc[:at], "BEGIN READ ONLY;")
	end := strings.Index(doc[at:], "ROLLBACK;")
	if from < 0 || end < 0 {
		t.Fatal("PREMISE: the count is not inside a BEGIN READ ONLY; ... ROLLBACK; block")
	}
	return doc[from : at+end+len("ROLLBACK;")]
}

// t22Statement is the block's count statement alone, from its SELECT to its semicolon: the baseline read.
func t22Statement(t *testing.T, block string) string {
	t.Helper()
	at := strings.Index(block, t22Marker)
	from := strings.LastIndex(block[:at], "SELECT ")
	end := strings.Index(block[at:], ";")
	if from < 0 || end < 0 {
		t.Fatalf("PREMISE: %q is not inside a SELECT ... ; statement", t22Marker)
	}
	return block[from : at+end]
}

// t22Run sends sql in one simple-protocol message on conn (psql's way: statement after statement, the first error stops
// the rest) and returns every result it got and the first error's SQLSTATE ("" when it ran).
func t22Run(t *testing.T, conn *pgx.Conn, sql string) (results []*pgconn.Result, code string) {
	t.Helper()
	results, err := conn.PgConn().Exec(context.Background(), sql).ReadAll()
	if err == nil {
		return results, ""
	}
	var pg *pgconn.PgError
	if !errors.As(err, &pg) {
		t.Fatalf("the block: %v, want a server error or none", err)
	}
	return results, pg.Code
}

// t22Counts is the count's output among results: the column names of the result that carries the marker's column, and
// its rows in order; found false when no result carries it.
func t22Counts(t *testing.T, results []*pgconn.Result) (columns []string, counts []int, found bool) {
	t.Helper()
	for _, r := range results {
		var names []string
		for _, f := range r.FieldDescriptions {
			names = append(names, f.Name)
		}
		if !slices.Contains(names, "pre_phase_e_locked_unit_weeks") {
			continue
		}
		for _, row := range r.Rows {
			if len(row) != 1 {
				t.Fatalf("a count row with %d values", len(row))
			}
			n, err := strconv.Atoi(string(row[0]))
			if err != nil {
				t.Fatalf("a count row %q: %v", row[0], err)
			}
			counts = append(counts, n)
		}
		return names, counts, true
	}
	return nil, nil, false
}

// t22RunOwner is t22Run under the owner on a fresh connection per attempt, retried while the block's own lock_timeout
// (2 s, deploy/README.md) runs out: the block reads work_week_locks and work_week_lock_people, on which internal/db's
// Down tests hold ACCESS EXCLUSIVE until their transaction ends (lockForDowns, holdingDownTables, the Down walks), and
// the packages share one database (CI 52260035342: 55P03 after 2.06 s). A 55P03 is the block stopping as the runbook
// says it does, not an answer, so only that code is retried; every other outcome -- none, 25006, anything else -- is
// returned for the caller to assert exactly. The retry count is logged, so an absorbed wait is seen.
func t22RunOwner(t *testing.T, ownerDSN, sql, what string) (results []*pgconn.Result, code string) {
	t.Helper()
	retries := dbenv.RetryLockWait(t, what, nil, func() error {
		conn := t22Connect(t, ownerDSN)
		defer func() { _ = conn.Close(context.Background()) }()
		results, code = t22Run(t, conn, sql)
		if code == "55P03" {
			return fmt.Errorf("the block: lock timeout (SQLSTATE %s)", code)
		}
		return nil
	})
	if retries > 0 {
		t.Logf("NOTE: %s was retried %d time(s) past the block's lock_timeout", what, retries)
	}
	return results, code
}

func t22Connect(t *testing.T, dsn string) *pgx.Conn {
	t.Helper()
	conn, err := pgx.Connect(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	return conn
}

// TestT22CountDB_TheBlockCountsPrePhaseELocksAndNamesNoBusiness (M17-41 row 11, T22 (a)): the README's block, whole.
//
//   - THE ROLE BELT: under tappa_app (RLS, FORCE) the block stops at its guard with 42501 and prints no count -- a role
//     RLS filters would read a false 0. CONTROL: the owner runs it and gets the count's result.
//   - IT WRITES NOTHING: the block is one READ ONLY transaction ended by ROLLBACK, with no other transaction statement
//     in it to lift the mode, and the mode holds -- the same block with a write spliced before its ROLLBACK is refused
//     with 25006. (Not by row counts before and after: the database is shared with the other packages' tests, which
//     write these tables while this one runs.)
//   - THE COUNT: two businesses' unit-weeks, written in one REPEATABLE READ owner transaction whose first statement is
//     the block's own count (the baseline: every business's committed locks, the other tests' included). The block then
//     runs whole in that transaction -- its BEGIN is a warning there, its ROLLBACK takes the fixture away -- and sees the
//     same snapshot plus the fixture, so its rows are the baseline's plus the fixture's alone. A's venue: a Phase D lock
//     (counted); a Phase E lock (version 1); an unlocked week; a lock with no person row; lock, unlock, lock again with a
//     Phase D row (counted); the same relocked with a Phase E row; a Phase E lock whose home row is frozen and whose
//     visitor's row is figure-less, as lockFigures writes it when the visitor's home week was locked before Phase E
//     (counted: the count is an upper bound, deploy/README.md says so). B's venue: a Phase D lock (counted) and a
//     version 2 lock. So the fixture adds exactly 3 and 1 -- one row per business, not per unit -- and every row is
//     ordered largest first. The output's one column is the count: no name, no id.
func TestT22CountDB_TheBlockCountsPrePhaseELocksAndNamesNoBusiness(t *testing.T) {
	appDSN, ownerDSN := os.Getenv("DATABASE_URL"), os.Getenv("DATABASE_MIGRATE_URL")
	if appDSN == "" || ownerDSN == "" {
		dbenv.Skip(t, "DATABASE_URL and DATABASE_MIGRATE_URL are both required (real Postgres)")
	}
	block := t22Block(t)
	ctx := context.Background()

	t.Run("the role belt", func(t *testing.T) {
		results, code := t22Run(t, t22Connect(t, appDSN), block)
		if code != "42501" {
			t.Fatalf("under tappa_app: SQLSTATE %q, want 42501", code)
		}
		if _, _, found := t22Counts(t, results); found {
			t.Error("under tappa_app the block printed a count")
		}
		results, code = t22RunOwner(t, ownerDSN, block, "CONTROL: the block under the owner")
		if code != "" {
			t.Fatalf("CONTROL: under the owner: SQLSTATE %q, want none", code)
		}
		if _, _, found := t22Counts(t, results); !found {
			t.Error("CONTROL: under the owner the block printed no count")
		}
	})

	t.Run("it writes nothing", func(t *testing.T) {
		if !strings.HasPrefix(block, "BEGIN READ ONLY;\n") || !strings.HasSuffix(block, "\nROLLBACK;") {
			t.Fatalf("the block is not one BEGIN READ ONLY; ... ROLLBACK; transaction:\n%s", block)
		}
		upper := strings.ToUpper(block)
		for _, verb := range []string{"COMMIT", "START TRANSACTION", "SET TRANSACTION", "SET SESSION", "SAVEPOINT", "ABORT", "BEGIN READ WRITE"} {
			if strings.Contains(upper, verb) {
				t.Errorf("the block carries %q, which can end or change its read-only transaction", verb)
			}
		}
		if n := strings.Count(upper, "BEGIN READ ONLY"); n != 1 {
			t.Errorf("the block opens %d read-only transactions, want 1", n)
		}
		probe := strings.TrimSuffix(block, "ROLLBACK;") + "CREATE TABLE zz_t22_read_only_probe ();\nROLLBACK;"
		if _, code := t22RunOwner(t, ownerDSN, probe, "CONTROL: the write probe under the owner"); code != "25006" {
			t.Errorf("CONTROL: a write spliced before the ROLLBACK: SQLSTATE %q, want 25006 (read-only transaction)", code)
		}
	})

	t.Run("the count", func(t *testing.T) {
		conn := t22Connect(t, ownerDSN)
		must := func(sql string, args ...any) {
			t.Helper()
			if _, err := conn.Exec(ctx, sql, args...); err != nil {
				t.Fatalf("%s: %v", sql, err)
			}
		}
		must(`BEGIN ISOLATION LEVEL REPEATABLE READ`)
		defer func() { _, _ = conn.Exec(context.Background(), `ROLLBACK`) }()
		// The first statement fixes the snapshot: every row the block counts below that is not the fixture's is here.
		baseline, code := t22Run(t, conn, t22Statement(t, block))
		if code != "" {
			t.Fatalf("the baseline count: SQLSTATE %q", code)
		}
		_, before, found := t22Counts(t, baseline)
		if !found {
			t.Fatal("PREMISE: the baseline count printed no result")
		}

		at := time.Now().Add(-time.Hour).UTC().Truncate(time.Microsecond)
		tick := func() time.Time { at = at.Add(time.Second); return at }
		business := func(name string) (tenantID, venue, actor uuid.UUID) {
			t.Helper()
			tenantID, actor = uuid.New(), uuid.New()
			must(`INSERT INTO tenants (id, name, vat_number, business_type, structure, timezone) VALUES ($1, $2, $3, 'restaurant', 'multi', 'Europe/Malta')`,
				tenantID, name, "VAT-T22-"+tenantID.String())
			if err := conn.QueryRow(ctx, `INSERT INTO locations (tenant_id, name) VALUES ($1, 't22 venue') RETURNING id`, tenantID).Scan(&venue); err != nil {
				t.Fatal(err)
			}
			must(`INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role, status, scope_mode) VALUES ($1, $2, 'T22 Admin', $3, $4, 'owner', 'active', 'all')`,
				actor, tenantID, "t22-"+actor.String()[:12]+"@example.test", "$2a$12$"+strings.Repeat("h", 53))
			return tenantID, venue, actor
		}
		event := func(tenantID, venue, actor uuid.UUID, week, action string) uuid.UUID {
			t.Helper()
			var id uuid.UUID
			if err := conn.QueryRow(ctx, `INSERT INTO work_week_locks (tenant_id, location_id, week_start, action, actor_id, created_at)
			                               VALUES ($1, $2, $3::date, $4, $5, $6) RETURNING id`, tenantID, venue, week, action, actor, tick()).Scan(&id); err != nil {
				t.Fatalf("a %s event: %v", action, err)
			}
			return id
		}
		// phaseD is a pre-Phase E person row: no version, no figure. visitor rows keep the Phase E rows' CHECKs small.
		phaseD := func(tenantID, lock uuid.UUID) {
			t.Helper()
			must(`INSERT INTO work_week_lock_people (tenant_id, lock_id, employee_id, total_minutes, rows_seen, home) VALUES ($1, $2, $3, 540, 2, true)`,
				tenantID, lock, uuid.New())
		}
		// visitorD is a visitor's figure-less row: what lockFigures writes in Phase E for a visitor whose home week is
		// locked before Phase E (overtime.NotComputed) beside the home rows it freezes.
		visitorD := func(tenantID, lock uuid.UUID) {
			t.Helper()
			must(`INSERT INTO work_week_lock_people (tenant_id, lock_id, employee_id, total_minutes, rows_seen, home) VALUES ($1, $2, $3, 120, 1, false)`,
				tenantID, lock, uuid.New())
		}
		// phaseEHome is a frozen home row of version 2: the week's figures, not eligible (no owed minutes), no plan.
		phaseEHome := func(tenantID, lock uuid.UUID) {
			t.Helper()
			must(`INSERT INTO work_week_lock_people (tenant_id, lock_id, employee_id, total_minutes, rows_seen, home, figures_version,
			                                         worked_minutes, unbucketed, credit_days, overtime_applies, planned_minutes)
			      VALUES ($1, $2, $3, 540, 2, true, 2, 540, 0, 0, false, 0)`, tenantID, lock, uuid.New())
		}
		phaseE := func(tenantID, lock uuid.UUID, version int) {
			t.Helper()
			var planned *int64
			if version == 2 {
				planned = new(int64)
			}
			must(`INSERT INTO work_week_lock_people (tenant_id, lock_id, employee_id, total_minutes, rows_seen, home, figures_version, overtime_applies, planned_minutes)
			      VALUES ($1, $2, $3, 540, 2, false, $4, false, $5)`, tenantID, lock, uuid.New(), version, planned)
		}

		a, aVenue, aActor := business("t22 business a")
		weeks := []string{"2026-09-07", "2026-09-14", "2026-09-21", "2026-09-28", "2026-10-05", "2026-10-12", "2026-10-19"}
		phaseD(a, event(a, aVenue, aActor, weeks[0], "lock"))    // counted
		phaseE(a, event(a, aVenue, aActor, weeks[1], "lock"), 1) // Phase E
		phaseD(a, event(a, aVenue, aActor, weeks[2], "lock"))
		event(a, aVenue, aActor, weeks[2], "unlock")          // unlocked
		event(a, aVenue, aActor, weeks[3], "lock")            // no person row
		phaseD(a, event(a, aVenue, aActor, weeks[4], "lock")) // relocked, Phase D: counted
		event(a, aVenue, aActor, weeks[4], "unlock")
		phaseD(a, event(a, aVenue, aActor, weeks[4], "lock"))
		phaseD(a, event(a, aVenue, aActor, weeks[5], "lock")) // relocked into Phase E
		event(a, aVenue, aActor, weeks[5], "unlock")
		phaseE(a, event(a, aVenue, aActor, weeks[5], "lock"), 1)
		mixed := event(a, aVenue, aActor, weeks[6], "lock") // a Phase E home row and a figure-less visitor: counted
		phaseEHome(a, mixed)
		visitorD(a, mixed)

		b, bVenue, bActor := business("t22 business b")
		phaseD(b, event(b, bVenue, bActor, weeks[0], "lock"))    // counted
		phaseE(b, event(b, bVenue, bActor, weeks[1], "lock"), 2) // Phase E, version 2

		results, code := t22Run(t, conn, block)
		if code != "" {
			t.Fatalf("the block in the fixture's transaction: SQLSTATE %q", code)
		}
		columns, after, found := t22Counts(t, results)
		if !found {
			t.Fatal("the block printed no count")
		}
		if !slices.Equal(columns, []string{"pre_phase_e_locked_unit_weeks"}) {
			t.Errorf("the output's columns %v, want the count alone (no name, no id)", columns)
		}
		if !slices.IsSortedFunc(after, func(x, y int) int { return y - x }) {
			t.Errorf("the rows %v are not largest first", after)
		}
		if added := t22Added(before, after); !slices.Equal(added, []int{3, 1}) {
			t.Errorf("the fixture added the rows %v (baseline %v, block %v); want [3 1]: A's Phase D lock, relocked Phase D week "+
				"and figure-less visitor beside a frozen home row, B's Phase D lock -- one row per business", added, before, after)
		}
	})
}

// t22Added is after less before as multisets, largest first: the rows the fixture's businesses added.
func t22Added(before, after []int) []int {
	left := map[int]int{}
	for _, n := range before {
		left[n]++
	}
	var added []int
	for _, n := range after {
		if left[n] > 0 {
			left[n]--
			continue
		}
		added = append(added, n)
	}
	for n, k := range left {
		for range k {
			added = append(added, -n) // a baseline row the block lost: never a fixture's, shown negative
		}
	}
	slices.SortFunc(added, func(x, y int) int { return y - x })
	return added
}
