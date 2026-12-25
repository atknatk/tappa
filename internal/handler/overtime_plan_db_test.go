package handler

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/domain/leave"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workhours/grid"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/test/dbenv"
)

// overtimePageSummary appends one line to the CI job's summary when the runner offers one (GITHUB_STEP_SUMMARY), the
// grid package's overtimeSummary pattern: best-effort, never a failure.
func overtimePageSummary(t *testing.T, line string) {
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

// overtimeSQLState names a failure by its SQLSTATE alone (m17-39's sqlState): Postgres's message can quote a
// statement's values, a connect error the DSN's host and user, and the summary is a CI page.
func overtimeSQLState(err error) string {
	var pg *pgconn.PgError
	switch {
	case err == nil:
		return "no error"
	case errors.As(err, &pg):
		return "SQLSTATE " + pg.Code
	}
	return "not a Postgres error"
}

// overtimeSent counts the statements the page's two readers send.
type overtimeSent struct {
	mu sync.Mutex
	n  int
}

func (s *overtimeSent) add() { s.mu.Lock(); s.n++; s.mu.Unlock() }

func (s *overtimeSent) take() int { s.mu.Lock(); defer s.mu.Unlock(); n := s.n; s.n = 0; return n }

// overtimeRecordingTx is a reader's transaction with every statement it sends counted.
type overtimeRecordingTx struct {
	pgx.Tx
	sent *overtimeSent
}

func (r overtimeRecordingTx) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	r.sent.add()
	return r.Tx.Exec(ctx, sql, args...)
}

func (r overtimeRecordingTx) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	r.sent.add()
	return r.Tx.Query(ctx, sql, args...)
}

func (r overtimeRecordingTx) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	r.sent.add()
	return r.Tx.QueryRow(ctx, sql, args...)
}

// overtimeRecordingDB hands a reader an overtimeRecordingTx.
type overtimeRecordingDB struct {
	data *db.DB
	sent *overtimeSent
}

func (r overtimeRecordingDB) WithTenant(ctx context.Context, tenantID uuid.UUID, fn db.TxFunc) error {
	return r.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		return fn(ctx, overtimeRecordingTx{Tx: tx, sent: r.sent})
	})
}

// TestOvertimePlan_ThePageOnTheSeed (M17-40 choice 11) MEASURES, IT DOES NOT GATE: on the demo fixture's Kebab Factory
// (loaded by CI's `make seed`), the current month of the Overtime page -- the row read for head office and for the
// largest branch (people, statements, time), and the whole page for head office (status, statements, time: the row
// read, the overtime reader once and the render). The figures go to the CI job's summary; the card cites the run.
// The reader's own plan is M17-38 Kabul 12's (TestOvertimePlan_ABranchsMonthOnTheSeed). Every failure is logged,
// never an error.
func TestOvertimePlan_ThePageOnTheSeed(t *testing.T) {
	appDSN := os.Getenv("DATABASE_URL")
	if appDSN == "" {
		dbenv.Skip(t, "DATABASE_URL is required (real Postgres, seeded)")
	}
	seed := uuid.MustParse(demoTenant)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	data, err := db.New(ctx, &config.Config{DatabaseURL: config.NewDSN(appDSN)})
	if err != nil {
		t.Logf("overtime page plan: connect: %s", overtimeSQLState(err)) // the DSN's host and user stay out of the log
		return
	}
	defer data.Close()
	trail, err := audit.New(data)
	if err != nil {
		t.Logf("overtime page plan: audit: %s", overtimeSQLState(err))
		return
	}
	var venue uuid.UUID
	err = data.WithTenant(ctx, seed, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT location_id FROM employee_unit_assignments WHERE tenant_id = $1
		                         GROUP BY location_id ORDER BY count(DISTINCT employee_id) DESC, location_id LIMIT 1`, seed).Scan(&venue)
	})
	if err != nil {
		t.Skipf("the seed is not loaded (%s): nothing to measure", overtimeSQLState(err))
	}
	sent := &overtimeSent{}
	rec := overtimeRecordingDB{data: data, sent: sent}
	staff, err := tenant.NewStaff(rec, trail, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Logf("overtime page plan: staff: %s", overtimeSQLState(err))
		return
	}
	zone, err := time.LoadLocation("Europe/Malta")
	if err != nil {
		t.Logf("overtime page plan: zone: %s", overtimeSQLState(err))
		return
	}
	now := time.Now()
	month := workweek.MonthOf(workweek.DateIn(now, zone))
	for _, c := range []struct {
		name string
		view permission.View
	}{{"head office", permission.ViewAll()}, {"largest branch", permission.ViewOf(venue)}} {
		start := time.Now()
		rows, err := staff.OvertimeRows(ctx, seed, month, c.view)
		took := time.Since(start)
		if err != nil {
			t.Logf("overtime page plan: %s's rows: %s", c.name, overtimeSQLState(err))
			return
		}
		overtimePageSummary(t, fmt.Sprintf("M17-40 choice 11 -- the Overtime page's row read, the seed's %s, %d-%02d: %d rows, "+
			"%d statements, %s", c.name, month.Year, month.Month, len(rows), sent.take(), took.Round(time.Millisecond)))
	}

	reader, err := grid.New(rec, nil, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Logf("overtime page plan: grid: %s", overtimeSQLState(err))
		return
	}
	credits, err := leave.New(data, trail)
	if err != nil {
		t.Logf("overtime page plan: leave: %s", overtimeSQLState(err))
		return
	}
	reader.UseOvertime(func(id uuid.UUID) bool { return id == seed }, credits, grid.LiveWeeks{})
	o := headOffice()
	o.tenant = seed
	b := newOvertimePanel(t, o, staff, reader, func() time.Time { return now })
	path := fmt.Sprintf("/admin/overtime?month=%d-%02d", month.Year, month.Month)
	sent.take()
	start := time.Now()
	res := b.do(http.MethodGet, path, nil)
	took := time.Since(start)
	overtimePageSummary(t, fmt.Sprintf("M17-40 choice 11 -- the whole Overtime page for head office, %d-%02d: status %d, "+
		"%d statements through the row read and the overtime reader, %s", month.Year, month.Month, res.Code, sent.take(),
		took.Round(time.Millisecond)))
}
