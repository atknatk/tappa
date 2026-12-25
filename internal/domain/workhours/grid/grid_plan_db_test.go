package grid_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/domain/leave"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/workhours/grid"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/test/dbenv"
)

// TestGridPlan_AUnitsWeekOnTheSeed (M17-39 choice 10) MEASURES AND GATES ONE THING: one Work Hours grid read as head
// office's page asks it -- Fixed Hours and Overtime (M17-38's reader, once for the week's people) and Planned Hours
// (shifts.PlannedMinutes) -- over the seed's largest branch for this week: the rows, the statements and the wall time,
// each named statement's count (a name sent more than once would be a per-person query), then EXPLAIN ANALYZE of each
// read, as TestOvertimePlan_ABranchsMonthOnTheSeed does. The figures go to the CI job's summary; the card cites the
// run. THE GATE (m17-batch-bdrows): with the columns and the plan read, every statement is sent once -- the grid's
// error, a grid that did not read them, or a name sent twice is a failure. Every other failure (the connection, the
// EXPLAIN pass) is logged, never an error; without the seed the test is skipped.
func TestGridPlan_AUnitsWeekOnTheSeed(t *testing.T) {
	appDSN := os.Getenv("DATABASE_URL")
	if appDSN == "" {
		dbenv.Skip(t, "DATABASE_URL is required (real Postgres, seeded)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	data, err := db.New(ctx, &config.Config{DatabaseURL: config.NewDSN(appDSN)})
	if err != nil {
		t.Logf("grid plan: connect: %s", sqlState(err)) // the DSN's host and user stay out of the log
		return
	}
	defer data.Close()
	trail, err := audit.New(data)
	if err != nil {
		t.Logf("grid plan: audit: %v", err)
		return
	}
	credits, err := leave.New(data, trail)
	if err != nil {
		t.Logf("grid plan: leave: %v", err)
		return
	}
	var venue uuid.UUID
	err = data.WithTenant(ctx, seedBusiness, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT location_id FROM employees WHERE tenant_id = $1 AND location_id IS NOT NULL
		                         GROUP BY location_id ORDER BY count(*) DESC, location_id LIMIT 1`, seedBusiness).Scan(&venue)
	})
	if err != nil {
		t.Skipf("the seed is not loaded (%s): nothing to measure", sqlState(err))
	}

	var sent []statement
	svc, err := grid.New(recordingDB{data: data, sent: &sent}, nil, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Logf("grid plan: grid: %v", err)
		return
	}
	svc.UseOvertime(func(uuid.UUID) bool { return true }, credits, grid.LiveWeeks{})
	zone, err := time.LoadLocation("Europe/Malta")
	if err != nil {
		t.Logf("grid plan: zone: %v", err)
		return
	}
	start := time.Now()
	week := workweek.WeekAt(start, zone)
	g, err := svc.Grid(ctx, workhours.GridQuery{TenantID: seedBusiness, Unit: tenant.Unit{LocationID: venue}, Week: week,
		View: permission.ViewAll(), CardView: permission.ViewAll(), Planned: true,
		Overtime: &workhours.OvertimeAsk{WeekOver: workweek.WeekOverSundayBusinessDay, Now: start}})
	took := time.Since(start)
	if err != nil {
		t.Errorf("grid plan: the grid: %s", sqlState(err))
		return
	}
	overtimeSummary(t, fmt.Sprintf("M17-39 choice 10 -- one Work Hours grid read, the seed's largest branch, week of %s: %d rows, "+
		"columns read %v, plan read %v, %d statements, %s", week.Monday(), len(g.Rows), g.Overtime == workhours.OvertimeRead,
		g.Planned, len(sent), took.Round(time.Millisecond)))
	// The gate's premises are the seed's, and a seed change reads as one, not as a regression of the reads.
	switch {
	case g.Lock.Locked:
		t.Fatalf("choice 10: PREMISE (the seed changed, not the reads): the seed branch's week of %s is locked -- the gate reads an "+
			"unlocked week", week.Monday())
	case g.Overtime == workhours.OvertimeTooMany || g.TooMany:
		t.Fatalf("choice 10: PREMISE (the seed changed, not the reads): the seed branch's month is past the countable cap -- the " +
			"gate reads a month under it")
	case g.Overtime != workhours.OvertimeRead || !g.Planned || len(g.Rows) == 0:
		t.Fatalf("choice 10: PREMISE (the seed changed, not the reads): the grid read %d rows, columns %v, plan %v -- the gate "+
			"needs rows with both read", len(g.Rows), g.Overtime == workhours.OvertimeRead, g.Planned)
	}
	if repeated := sentMoreThanOnce(sent); len(repeated) == 0 {
		overtimeSummary(t, "  every statement was sent once")
	} else {
		overtimeSummary(t, "  sent more than once: "+strings.Join(repeated, ", "))
		t.Errorf("choice 10: a statement was sent more than once: %s", strings.Join(repeated, ", "))
	}

	errRollBack := errors.New("grid plan: roll the EXPLAIN pass back")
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
		t.Logf("grid plan: EXPLAIN pass: %s", sqlState(err))
	}
}
