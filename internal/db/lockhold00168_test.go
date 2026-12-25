package db

// lockhold00168_test.go -- readiness blocker B13: how long migration 00168 holds its ACCESS EXCLUSIVE locks, measured on
// synthetic data at three sizes. 00168's Up and Down both open with `SET LOCAL lock_timeout = '1s'` and then lock tenants,
// transaction_voids, punch_events and admin_preferences in one statement; goose commits at the section's end, so in
// production every tap, every feed read and every tenant lookup waits for the rest of the section. This test prints that
// rest, statement by statement, so the deploy can be planned on numbers rather than on the header's reading.
//
// WHAT IS MEASURED AND WHAT IS NOT.
//   - Each section runs as goose runs it: one statement at a time (lhStatements splits it the way goose's parser does, and
//     a premise check proves the split drops no line of SQL). Each statement's wall time is taken around its Exec.
//   - The hold is the sum of the statements AFTER the LOCK statement. The commit is not in it (the transaction is rolled
//     back: rollback is the contract with the shared database); a commit of catalogue changes is milliseconds.
//   - The wait FOR the lock is not measured: here lockForDowns already holds the four tables, as every Down-walking test
//     does, so the section's own LOCK is granted at once. In production that wait is bounded by the 1 s lock_timeout, and a
//     long reader makes the file give up with 55P03 and change nothing.
//   - A second connection samples pg_locks while each section runs and reports which relations this backend held in
//     ACCESS EXCLUSIVE mode -- the four tables, from the other side, not from the transaction's own view.
//
// THE SIZES ARE ASSUMPTIONS, NOT PRODUCTION'S (no live data, copy or row count was read): small 1,000 punch_events over 10
// tenants, medium 100,000 over 100, large 1,000,000 over 1,000. The CI database's own rows sit under the synthetic ones and
// are counted in the log. Large runs only with TAPPA_LOCKHOLD_LARGE=1, which CI does not set: a rolled-back million-row seed
// leaves a million dead tuples in the shared database's punch_events (other packages' scans read them until autovacuum), and
// the seed lengthens the window in which this test holds the tables every parallel package taps through. Without it the
// medium test's log prints large as a LINEAR EXTRAPOLATION from medium's Down, labelled as such: the only statements whose
// cost grows with the table are the Down's two full scans of punch_events (its refusal's EXISTS and punch_events_v1 added
// back VALID).
//
// ISOLATION. Each size is its own top-level test with its own opTx (REPEATABLE READ, rolled back), so the tables are held
// for one size at a time and released between sizes; a subtest may not take opTx (TestTablesLock_IsTakenOncePerTestTree).
// lockForDowns runs first, before any snapshot (its comment says why). The seed is written with session_replication_role =
// replica, which sets aside the feed's append-only and writer triggers and the foreign keys for the seed alone; the CHECKs
// still bind every row. The rollback removes the seed and the walked sections together -- nothing is truncated, nothing
// commits, and no column is dropped (00168 adds and drops none), so no attnum is spent.

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// lhLock is the statement both of 00168's sections hold their locks from.
const lhLock = "LOCK TABLE public.tenants, public.transaction_voids, public.punch_events, public.admin_preferences IN ACCESS EXCLUSIVE MODE;"

// lhCeiling is the only assertion on the numbers: generous on purpose, the numbers are the point.
const lhCeiling = 60 * time.Second

type lhSize struct {
	name    string
	events  int
	tenants int
}

var lhSizes = []lhSize{
	{"small", 1_000, 10},
	{"medium", 100_000, 100},
	{"large", 1_000_000, 1_000},
}

// lhStatements splits a goose section into the statements goose sends: a StatementBegin/End block is one statement, and
// outside a block a statement ends at a line whose code ends with a semicolon. Comment-only pieces are dropped.
func lhStatements(section string) []string {
	var out []string
	var cur strings.Builder
	in := false
	flush := func() {
		s := strings.TrimSpace(cur.String())
		cur.Reset()
		if len(lhCode(s)) > 0 {
			out = append(out, s)
		}
	}
	for _, line := range strings.Split(section, "\n") {
		tr := strings.TrimSpace(line)
		switch {
		case tr == "-- +goose StatementBegin":
			flush()
			in = true
			continue
		case tr == "-- +goose StatementEnd":
			in = false
			flush()
			continue
		case strings.HasPrefix(tr, "-- +goose"):
			continue
		}
		cur.WriteString(line)
		cur.WriteByte('\n')
		if !in && !strings.HasPrefix(tr, "--") && strings.HasSuffix(tr, ";") {
			flush()
		}
	}
	flush()
	return out
}

// lhCode is text's lines of SQL: neither blank, nor a comment, nor a goose marker.
func lhCode(text string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		tr := strings.TrimSpace(line)
		if tr == "" || strings.HasPrefix(tr, "--") {
			continue
		}
		out = append(out, tr)
	}
	return out
}

// lhIs reports whether stmt's SQL, without its comments, is exactly want.
func lhIs(stmt, want string) bool {
	return strings.Join(lhCode(stmt), "\n") == want
}

// lhReport logs one B13 line and, on a GitHub Actions runner, also writes it to the go command's own standard output
// (/proc/<parent>/fd/1, the step's log). go test in package list mode -- CI's `go test ./...` -- prints a passing test's
// t.Log lines nowhere, and the numbers are this file's point: measured on CI, they were in no log (run 51748062567). A
// failure to reach the runner's log is logged and passes: the measurement is not the test's verdict.
func lhReport(t *testing.T, format string, args ...any) {
	t.Helper()
	msg := fmt.Sprintf(format, args...)
	t.Log(msg)
	if os.Getenv("GITHUB_ACTIONS") != "true" {
		return
	}
	out, err := os.OpenFile(fmt.Sprintf("/proc/%d/fd/1", os.Getppid()), os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Logf("B13: the runner's log is out of reach (%v); the line stays in the test's own output", err)
		return
	}
	if _, err := fmt.Fprintln(out, msg); err != nil {
		t.Logf("B13: write to the runner's log: %v", err)
	}
	if err := out.Close(); err != nil {
		t.Logf("B13: close the runner's log: %v", err)
	}
}

// lhLabel is a statement's first line of SQL, shortened for the log.
func lhLabel(stmt string) string {
	code := lhCode(stmt)
	if len(code) == 0 {
		return "?"
	}
	l := strings.Join(code[:min(3, len(code))], " ")
	if len(l) > 90 {
		l = l[:90] + "..."
	}
	return l
}

type lhTiming struct {
	label string
	took  time.Duration
}

// lhWatch samples, from a second connection, the relations pid holds in ACCESS EXCLUSIVE mode, until stop is closed.
func lhWatch(ctx context.Context, dsn string, pid uint32, stop <-chan struct{}) (seen map[string]int, samples int, err error) {
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return nil, 0, fmt.Errorf("connect the lock watcher: %w", err)
	}
	defer func() {
		if cerr := conn.Close(context.Background()); cerr != nil && err == nil {
			err = fmt.Errorf("close the lock watcher: %w", cerr)
		}
	}()
	seen = map[string]int{}
	for {
		rows, qerr := conn.Query(ctx, `SELECT c.relname FROM pg_catalog.pg_locks AS l JOIN pg_catalog.pg_class AS c ON c.oid = l.relation
		                                 WHERE l.pid = $1 AND l.locktype = 'relation' AND l.mode = 'AccessExclusiveLock' AND l.granted`, int32(pid))
		if qerr != nil {
			return seen, samples, fmt.Errorf("sample pg_locks: %w", qerr)
		}
		names, cerr := pgx.CollectRows(rows, pgx.RowTo[string])
		if cerr != nil {
			return seen, samples, fmt.Errorf("sample pg_locks: %w", cerr)
		}
		samples++
		for _, n := range names {
			seen[n]++
		}
		select {
		case <-stop:
			return seen, samples, nil
		case <-time.After(2 * time.Millisecond):
		}
	}
}

// lhRun runs a section's statements one by one on tx, timing each, while a second connection watches the locks. It
// returns the timings, the hold (the statements after lhLock) and the relations the watcher saw held exclusively.
func lhRun(t *testing.T, ctx context.Context, tx pgx.Tx, dsn, what string, stmts []string) ([]lhTiming, time.Duration, []string) {
	t.Helper()
	stop := make(chan struct{})
	var (
		wg      sync.WaitGroup
		seen    map[string]int
		samples int
		werr    error
	)
	wg.Add(1)
	go func() {
		defer wg.Done()
		seen, samples, werr = lhWatch(ctx, dsn, tx.Conn().PgConn().PID(), stop)
	}()
	var (
		timings []lhTiming
		hold    time.Duration
		locked  bool
	)
	for _, s := range stmts {
		start := time.Now()
		_, err := tx.Conn().PgConn().Exec(ctx, s).ReadAll()
		took := time.Since(start)
		if err != nil {
			close(stop)
			wg.Wait()
			t.Fatalf("%s: %q: %v", what, lhLabel(s), err)
		}
		timings = append(timings, lhTiming{lhLabel(s), took})
		if locked {
			hold += took
		}
		if lhIs(s, lhLock) {
			locked = true
		}
	}
	close(stop)
	wg.Wait()
	if werr != nil {
		t.Fatalf("%s: %v", what, werr)
	}
	if !locked {
		t.Fatalf("PREMISE: %s never ran the LOCK statement %q", what, lhLock)
	}
	var held []string
	for n := range seen {
		held = append(held, n)
	}
	slices.Sort(held)
	lhReport(t, "B13 %s: the watcher took %d samples of pg_locks; held in ACCESS EXCLUSIVE by this backend: %v",
		what, samples, held)
	return timings, hold, held
}

// lhSeed writes size's synthetic tenants and punch_events in tx, as the owner, with the triggers and foreign keys set
// aside for the seed alone. Every row is a version-1 'valid' event of its own tenant, so the Down's refusal never
// fires on the seed and its scans read every row.
func lhSeed(t *testing.T, ctx context.Context, tx pgx.Tx, size lhSize) time.Duration {
	t.Helper()
	run := uuid.NewString()
	start := time.Now()
	for _, s := range []struct {
		what string
		sql  string
		args []any
	}{
		{"set the triggers aside", `SET LOCAL session_replication_role = replica`, nil},
		{"seed the tenants", `INSERT INTO tenants (id, name, vat_number, business_type, structure)
		                      SELECT md5($2::text || '-' || g)::uuid, 'lockhold ' || g, 'VAT-LOCKHOLD-' || $2::text || '-' || g, 'cafe', 'single'
		                        FROM generate_series(1, $1::int) AS g`, []any{size.tenants, run}},
		{"seed the events", `INSERT INTO punch_events (tenant_id, seq, punch_id, punch_tenant_id, roles, punch_time, recorded_at,
		                                               channel, direction, employee_id)
		                     SELECT k.t, g, gen_random_uuid(), k.t, '{employer}', now() - g * interval '1 second', now(),
		                            'nfc', CASE WHEN g % 2 = 0 THEN 'in' ELSE 'out' END, gen_random_uuid()
		                       FROM generate_series(1, $1::int) AS g,
		                            LATERAL (SELECT md5($2::text || '-' || (1 + g % $3::int))::uuid AS t) AS k`,
			[]any{size.events, run, size.tenants}},
		{"put the triggers back", `SET LOCAL session_replication_role = origin`, nil},
	} {
		if _, err := tx.Exec(ctx, s.sql, s.args...); err != nil {
			t.Fatalf("%s (%s): %v", s.what, size.name, err)
		}
	}
	return time.Since(start)
}

func lhCount(t *testing.T, ctx context.Context, tx pgx.Tx, table string) int64 {
	t.Helper()
	var n int64
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM public.`+table).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

// lhSections returns 00168's Up and Down split as goose sends them, after the premises: the split drops no line of SQL,
// and each section opens with the 1 s lock_timeout and holds lhLock.
func lhSections(t *testing.T) (up, down []string) {
	t.Helper()
	upText, downText := opMigrationSections(t, fvFile)
	up, down = lhStatements(upText), lhStatements(downText)
	for _, c := range []struct {
		name    string
		section string
		stmts   []string
	}{{"Up", upText, up}, {"Down", downText, down}} {
		var joined []string
		for _, s := range c.stmts {
			joined = append(joined, lhCode(s)...)
		}
		if want := lhCode(c.section); !slices.Equal(joined, want) {
			t.Fatalf("PREMISE: the split of 00168's %s does not cover its SQL: %d lines split, %d in the section", c.name, len(joined), len(want))
		}
		if len(c.stmts) < 3 || !lhIs(c.stmts[0], "SET LOCAL lock_timeout = '1s';") ||
			!slices.ContainsFunc(c.stmts, func(s string) bool { return lhIs(s, lhLock) }) {
			t.Fatalf("PREMISE: 00168's %s does not open with the lock_timeout and hold %q", c.name, lhLock)
		}
	}
	return up, down
}

// lhMeasure seeds size in its own opTx (rolled back), walks 00168's Down and then its Up statement by statement, logs
// each section's hold and slowest statements, and asserts the ceiling. It reaches the tables lock once, through opTx, and
// never from a loop or a func literal (TestTablesLock_IsTakenOncePerTestTree): each size is its own top-level test, so
// the tables are held for one size at a time. It returns the Down's hold and the punch_events rows it scanned.
func lhMeasure(t *testing.T, size lhSize) (downHold time.Duration, rows int64) {
	t.Helper()
	upStmts, downStmts := lhSections(t)
	dsn := opOwnerDSN(t)
	ctx, tx := opTx(t)
	lockForDowns(t, ctx, tx, fvDownTables)
	opRunSection(t, ctx, tx, fvSetAsideSQL, "set the committed corrections aside")
	base := lhCount(t, ctx, tx, "punch_events")
	seed := lhSeed(t, ctx, tx, size)
	rows = lhCount(t, ctx, tx, "punch_events")
	lhReport(t, "B13 %s: seeded %d events over %d tenants in %s; punch_events now %d rows (%d the CI database's own), tenants %d",
		size.name, size.events, size.tenants, seed.Round(time.Millisecond), rows, base, lhCount(t, ctx, tx, "tenants"))
	for _, sec := range []struct {
		name  string
		stmts []string
	}{{"Down", downStmts}, {"Up", upStmts}} {
		timings, hold, held := lhRun(t, ctx, tx, dsn, "00168 "+sec.name+" ("+size.name+")", sec.stmts)
		for _, tb := range fvDownTables {
			if !slices.Contains(held, tb) {
				t.Errorf("the watcher never saw %s held in ACCESS EXCLUSIVE during the %s", tb, sec.name)
			}
		}
		var total time.Duration
		for _, tm := range timings {
			total += tm.took
		}
		slowest := slices.Clone(timings)
		slices.SortFunc(slowest, func(a, b lhTiming) int { return int(b.took - a.took) })
		var top []string
		for _, tm := range slowest[:min(3, len(slowest))] {
			top = append(top, fmt.Sprintf("%s %q", tm.took.Round(10*time.Microsecond), tm.label))
		}
		lhReport(t, "B13 %s %s: %d statements, %s in all; HELD after the LOCK %s (commit not included); slowest: %s",
			size.name, sec.name, len(timings), total.Round(10*time.Microsecond), hold.Round(10*time.Microsecond),
			strings.Join(top, "; "))
		if hold > lhCeiling {
			t.Errorf("00168's %s held its locks %s at %s, above the %s ceiling", sec.name, hold, size.name, lhCeiling)
		}
		if sec.name == "Down" {
			downHold = hold
		}
	}
	return downHold, rows
}

// TestFeedVoids00168_HowLongItsLocksAreHeld_Small (B13): 1,000 events over 10 tenants.
func TestFeedVoids00168_HowLongItsLocksAreHeld_Small(t *testing.T) {
	lhMeasure(t, lhSizes[0])
}

// TestFeedVoids00168_HowLongItsLocksAreHeld_Medium (B13): 100,000 events over 100 tenants. It also logs large's linear
// extrapolation from its own Down, since large is measured only on demand.
func TestFeedVoids00168_HowLongItsLocksAreHeld_Medium(t *testing.T) {
	hold, rows := lhMeasure(t, lhSizes[1])
	large := lhSizes[2]
	at := int64(large.events) + (rows - int64(lhSizes[1].events))
	est := time.Duration(float64(hold) * float64(at) / float64(rows))
	lhReport(t, "B13 %s: LINEAR EXTRAPOLATION from medium's Down, not a measurement: %d punch_events rows -> Down hold ~%s; "+
		"the Up's hold does not grow with the tables (no scan of them)", large.name, at, est.Round(time.Millisecond))
}

// TestFeedVoids00168_HowLongItsLocksAreHeld_Large (B13): 1,000,000 events over 1,000 tenants, only with
// TAPPA_LOCKHOLD_LARGE=1 (the file's header says why CI does not set it).
func TestFeedVoids00168_HowLongItsLocksAreHeld_Large(t *testing.T) {
	if os.Getenv("TAPPA_LOCKHOLD_LARGE") != "1" {
		t.Skip("large is measured only with TAPPA_LOCKHOLD_LARGE=1; medium's log carries its linear extrapolation")
	}
	lhMeasure(t, lhSizes[2])
}
