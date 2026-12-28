package grid_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/domain/leave"
	"github.com/atknatk/tappa/internal/domain/workhours/grid"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/test/dbenv"
)

// seedBusiness is the demo fixture's Kebab Factory (test/fixtures/seed.sql), loaded by CI's `make seed` step.
var seedBusiness = uuid.MustParse("10000000-0000-4000-8000-000000000001")

// overtimeSummary appends one line to the CI job's summary when the runner offers one (GITHUB_STEP_SUMMARY), the
// shifts package's ciSummary pattern: best-effort, never a failure.
func overtimeSummary(t *testing.T, line string) {
	t.Helper()
	t.Log(line)
	path := os.Getenv("GITHUB_STEP_SUMMARY")
	if path == "" {
		return
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Logf("the CI summary: %v", err)
		return
	}
	defer func() {
		if err := f.Close(); err != nil {
			t.Logf("close the CI summary: %v", err)
		}
	}()
	if _, err := fmt.Fprintln(f, line); err != nil {
		t.Logf("write the CI summary: %v", err)
	}
}

// statement is one statement the reader sent, with its arguments, for the EXPLAIN pass.
type statement struct {
	sql  string
	args []any
}

// recordingTx is the reader's transaction with every statement it sends written down (Exec, Query, QueryRow).
type recordingTx struct {
	pgx.Tx
	sent *[]statement
}

func (r recordingTx) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	*r.sent = append(*r.sent, statement{sql, args})
	return r.Tx.Exec(ctx, sql, args...)
}

func (r recordingTx) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	*r.sent = append(*r.sent, statement{sql, args})
	return r.Tx.Query(ctx, sql, args...)
}

func (r recordingTx) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	*r.sent = append(*r.sent, statement{sql, args})
	return r.Tx.QueryRow(ctx, sql, args...)
}

// recordingDB hands the reader a recordingTx.
type recordingDB struct {
	data *db.DB
	sent *[]statement
}

func (r recordingDB) WithTenant(ctx context.Context, tenantID uuid.UUID, fn db.TxFunc) error {
	return r.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		return fn(ctx, recordingTx{Tx: tx, sent: r.sent})
	})
}

// TestOvertimePlan_ABranchsMonthOnTheSeed (M17-38 Kabul 12) MEASURES AND GATES ONE THING: the overtime reader over the
// seed's largest branch for the current month -- the number of people, the number of statements and the wall time --
// then EXPLAIN ANALYZE of each statement it sent, in a second transaction of the same business with the same
// arguments (each a read). The figures go to the CI job's summary; the card cites the run. THE GATE (m17-batch-bdrows):
// with more than one person, no statement is sent more than once -- a per-person statement is a failure; so is the
// reader's own error. Every other failure (the connection, the EXPLAIN pass) is logged, never an error; without the
// seed the test is skipped. The seed carries no contract hours or pay periods, so every person scores no obligation,
// and the reader still sends every statement -- the cost does not depend on the eligibility.
func TestOvertimePlan_ABranchsMonthOnTheSeed(t *testing.T) {
	appDSN := os.Getenv("DATABASE_URL")
	if appDSN == "" {
		dbenv.Skip(t, "DATABASE_URL is required (real Postgres, seeded)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	data, err := db.New(ctx, &config.Config{DatabaseURL: config.NewDSN(appDSN)})
	if err != nil {
		t.Logf("plan: connect: %s", sqlState(err)) // the DSN's host and user stay out of the log
		return
	}
	defer data.Close()
	trail, err := audit.New(data)
	if err != nil {
		t.Logf("plan: audit: %v", err)
		return
	}
	credits, err := leave.New(data, trail)
	if err != nil {
		t.Logf("plan: leave: %v", err)
		return
	}

	var people []uuid.UUID
	var venue uuid.UUID
	err = data.WithTenant(ctx, seedBusiness, func(ctx context.Context, tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT location_id FROM employees WHERE tenant_id = $1 AND location_id IS NOT NULL
		                            GROUP BY location_id ORDER BY count(*) DESC, location_id LIMIT 1`, seedBusiness).Scan(&venue); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT id FROM employees WHERE tenant_id = $1 AND location_id = $2`, seedBusiness, venue)
		if err != nil {
			return err
		}
		people, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		return err
	})
	if err != nil || len(people) == 0 {
		t.Skipf("the seed is not loaded (%v, %d people): nothing to measure", err, len(people))
	}

	var sent []statement
	svc, err := grid.New(recordingDB{data: data, sent: &sent}, nil, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Logf("plan: grid: %v", err)
		return
	}
	svc.UseOvertime(func(uuid.UUID) bool { return true }, credits, grid.LiveWeeks{})
	zone, err := time.LoadLocation("Europe/Malta")
	if err != nil {
		t.Logf("plan: zone: %v", err)
		return
	}
	month := workweek.WeekAt(time.Now(), zone).OwningMonth()
	start := time.Now()
	got, err := svc.Overtime(ctx, grid.OvertimeQuery{TenantID: seedBusiness, Month: month, People: people,
		WeekOver: workweek.WeekOverSundayBusinessDay, Now: start, Partners: grid.PartnersCounted, CreditView: permission.ViewAll()})
	took := time.Since(start)
	if errors.Is(err, grid.ErrTooMany) {
		t.Fatalf("Kabul 12: PREMISE (the seed changed, not the reader): the seed branch's month %d-%02d is past the countable "+
			"cap -- the gate reads a month under it", month.Year, month.Month)
	}
	if err != nil {
		t.Errorf("plan: the reader: %s", sqlState(err))
		return
	}
	overtimeSummary(t, fmt.Sprintf("M17-38 Kabul 12 -- the overtime reader, the seed's largest branch, %d-%02d: %d people (%d scored), %d statements, %s",
		month.Year, month.Month, len(people), len(got), len(sent), took.Round(time.Millisecond)))
	if repeated := sentMoreThanOnce(sent); len(repeated) == 0 {
		overtimeSummary(t, "  every statement was sent once")
	} else {
		overtimeSummary(t, "  sent more than once: "+strings.Join(repeated, ", "))
		if len(people) < 2 {
			t.Fatalf("Kabul 12: PREMISE (the seed changed, not the reader): the seed's largest branch has %d person(s) -- the gate "+
				"needs two or more", len(people))
		} else {
			t.Errorf("Kabul 12: over %d people a statement was sent more than once (a per-person statement): %s",
				len(people), strings.Join(repeated, ", "))
		}
	}

	// EXPLAIN ANALYZE runs its statement: only a read is explained, each in its own savepoint (a failed one does not
	// abort the next), in a READ ONLY transaction that is rolled back. READ ONLY is the pass's first statement and is
	// read back before anything runs: a statement isRead lets through that still writes (a data-modifying CTE,
	// nextval) is refused by Postgres, not by the prefix check.
	errRollBack := errors.New("plan: roll the EXPLAIN pass back")
	err = data.WithTenant(ctx, seedBusiness, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SET TRANSACTION READ ONLY"); err != nil {
			overtimeSummary(t, "  EXPLAIN pass not run: the transaction could not be made read only: "+sqlState(err))
			return errRollBack
		}
		var ro string
		if err := tx.QueryRow(ctx, "SHOW transaction_read_only").Scan(&ro); err != nil || ro != "on" {
			overtimeSummary(t, "  EXPLAIN pass not run: the transaction is not read only")
			return errRollBack
		}
		for i, s := range sent {
			if !isRead(s.sql) {
				overtimeSummary(t, fmt.Sprintf("  statement %d (%s): not a read, not explained", i+1, firstWords(s.sql)))
				continue
			}
			lines, err := explain(ctx, tx, s)
			if err != nil || len(lines) == 0 {
				overtimeSummary(t, fmt.Sprintf("  statement %d (%s): EXPLAIN failed: %s", i+1, firstWords(s.sql), sqlState(err)))
				continue
			}
			line := fmt.Sprintf("  statement %d (%s): %s", i+1, firstWords(s.sql), strings.TrimSpace(lines[0]))
			for _, l := range lines {
				if strings.Contains(l, "Execution Time") {
					line += " · " + strings.TrimSpace(l)
				}
			}
			overtimeSummary(t, line)
		}
		return errRollBack
	})
	if err != nil && !errors.Is(err, errRollBack) {
		t.Logf("plan: EXPLAIN pass: %s", sqlState(err))
	}
}

// sqlState names a failed statement by its SQLSTATE alone: Postgres's message can quote the statement's values (a
// key, a row), and the summary is a CI page.
func sqlState(err error) string {
	var pg *pgconn.PgError
	switch {
	case err == nil:
		return "no plan lines"
	case errors.As(err, &pg):
		return "SQLSTATE " + pg.Code
	}
	return "not a Postgres error"
}

// explain is EXPLAIN ANALYZE of s in a savepoint of tx, rolled back.
func explain(ctx context.Context, tx pgx.Tx, s statement) ([]string, error) {
	sp, err := tx.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = sp.Rollback(ctx) }()
	rows, err := sp.Query(ctx, "EXPLAIN (ANALYZE, FORMAT TEXT) "+s.sql, s.args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// isRead is whether a statement, past its comment lines, is a SELECT or a WITH (sqlc's text starts with "-- name:").
func isRead(sql string) bool {
	for _, line := range strings.Split(sql, "\n") {
		l := strings.TrimSpace(line)
		if l == "" || strings.HasPrefix(l, "--") {
			continue
		}
		u := strings.ToUpper(l)
		return strings.HasPrefix(u, "SELECT") || strings.HasPrefix(u, "WITH")
	}
	return false
}

// sentMoreThanOnce is every statement name (firstWords) sent more than once, with its count, in name order.
func sentMoreThanOnce(sent []statement) []string {
	counts := map[string]int{}
	for _, s := range sent {
		counts[firstWords(s.sql)]++
	}
	var out []string
	for n, c := range counts {
		if c > 1 {
			out = append(out, fmt.Sprintf("%s ×%d", n, c))
		}
	}
	sort.Strings(out)
	return out
}

// firstWords is a statement's sqlc name when it carries one ("-- name: X"), or its first words.
func firstWords(sql string) string {
	if i := strings.Index(sql, "-- name: "); i >= 0 {
		name := sql[i+len("-- name: "):]
		if j := strings.IndexAny(name, " \n"); j >= 0 {
			name = name[:j]
		}
		return name
	}
	f := strings.Fields(sql)
	if len(f) > 4 {
		f = f[:4]
	}
	return strings.Join(f, " ")
}
