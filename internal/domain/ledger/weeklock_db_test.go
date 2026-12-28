package ledger

// weeklock_db_test.go -- M17-47q's badge as the two queues wire it (Reader.Queue for the flagged records, Reader.Claims
// for the claims' anchors), on real Postgres: a locked week marks the record and the claim -- the claim by its ANCHOR's
// week -- and a badge read that fails costs the badge and never the queue (the savepoint in weekLocked; decidedToday's
// method, decided_test.go). The lock is a temporary table shadowing work_week_locks in the read's own session (it
// comes first on the search path), so the queue reads a real 'lock' event without the lock's machinery; the failure
// is the same shadow without its action column -- a genuine statement error, 42703. The reader is wired as run() wires
// it (UseWeekLocks(worklock.Badges{})); an unwired one draws no badge even in a locked week.

import (
	"context"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/domain/worklock"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/test/dbenv"
)

// shadowLocksDB shadows work_week_locks for every read with one row: a 'lock' event of (venue, week) -- or, broken, a
// table without the action column.
type shadowLocksDB struct {
	real   *db.DB
	tenant uuid.UUID
	venue  uuid.UUID
	week   string // the locked week's Monday, YYYY-MM-DD
	broken bool
}

func (d shadowLocksDB) WithTenant(ctx context.Context, tenantID uuid.UUID, fn db.TxFunc) error {
	return d.real.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		if d.broken {
			if _, err := tx.Exec(ctx, `CREATE TEMP TABLE work_week_locks (tenant_id uuid, location_id uuid, department_id uuid,
			                           week_start date, created_at timestamptz, id uuid) ON COMMIT DROP`); err != nil {
				return err
			}
			return fn(ctx, tx)
		}
		if _, err := tx.Exec(ctx, `CREATE TEMP TABLE work_week_locks (tenant_id uuid, location_id uuid, department_id uuid,
		                           week_start date, action text, created_at timestamptz, id uuid) ON COMMIT DROP`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO work_week_locks VALUES ($1, $2, NULL, $3::date, 'lock', now(), gen_random_uuid())`,
			d.tenant, d.venue, d.week); err != nil {
			return err
		}
		return fn(ctx, tx)
	})
}

// TestQueueDB_TheBadgeIsWiredAndAFailedReadCostsOnlyTheBadge: the week of Monday 1 June 2026 is locked (the shadow). The
// flagged record of Wednesday 3 June carries WeekLocked on Queue, and the claim whose anchor is Thursday 4 June's
// check-in carries it on Claims. CONTROL: the same reads with no lock carry none. A broken shadow: both queues still
// answer with their row, WeekLocked false (the buttons are drawn and the gate decides), and each read logs one error.
func TestQueueDB_TheBadgeIsWiredAndAFailedReadCostsOnlyTheBadge(t *testing.T) {
	dsn, ownerDSN := os.Getenv("DATABASE_URL"), os.Getenv("DATABASE_MIGRATE_URL")
	if dsn == "" || ownerDSN == "" {
		dbenv.Skip(t, "DATABASE_URL and DATABASE_MIGRATE_URL are both required (real Postgres)")
	}
	ctx := context.Background()
	data, err := db.New(ctx, &config.Config{DatabaseURL: config.NewDSN(dsn)})
	if err != nil {
		t.Fatalf("db.New: %v", err)
	}
	t.Cleanup(data.Close)
	owner, err := pgx.Connect(ctx, ownerDSN)
	if err != nil {
		t.Fatalf("connect as the owner: %v", err)
	}
	t.Cleanup(func() { _ = owner.Close(context.Background()) })
	zone, err := time.LoadLocation(maltaTenantZone)
	if err != nil {
		t.Fatal(err)
	}

	tenantID, venue, employee := uuid.New(), uuid.New(), uuid.New()
	flagged := time.Date(2026, time.June, 3, 12, 0, 0, 0, zone)
	anchorAt := time.Date(2026, time.June, 4, 9, 0, 0, 0, zone)
	var claimID uuid.UUID
	if err := data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		for _, s := range []struct {
			sql  string
			args []any
		}{
			{`INSERT INTO tenants (id, name, vat_number, business_type, structure, timezone)
			  VALUES ($1, 'Badge Probe Ltd', $2, 'bar', 'single', $3)`, []any{tenantID, "VAT-" + tenantID.String(), maltaTenantZone}},
			{`INSERT INTO locations (id, tenant_id, name) VALUES ($1, $2, 'Badge Door')`, []any{venue, tenantID}},
			{`INSERT INTO employees (id, tenant_id, location_id, full_name, status) VALUES ($1, $2, $3, 'Badge Worker', 'active')`,
				[]any{employee, tenantID, venue}},
			{`INSERT INTO transactions (tenant_id, employee_id, location_id, type, occurred_at, verdict, channel, queued)
			  VALUES ($1, $2, $3, 'in', $4, 'flag', 'nfc', true)`, []any{tenantID, employee, venue, flagged}},
		} {
			if _, e := tx.Exec(ctx, s.sql, s.args...); e != nil {
				return e
			}
		}
		var anchor uuid.UUID
		// A claim's anchor carries the business day the tap path stamped (00068: an anchor without one is refused):
		// Thursday 4 June from 05:00, the default cutoff.
		if e := tx.QueryRow(ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, type, occurred_at, verdict, channel, trust, business_day_start)
		                          VALUES ($1, $2, $3, 'in', $4, 'ok', 'nfc', 100, $5) RETURNING id`,
			tenantID, employee, venue, anchorAt, time.Date(2026, time.June, 4, 5, 0, 0, 0, zone)).Scan(&anchor); e != nil {
			return e
		}
		return tx.QueryRow(ctx, `INSERT INTO punch_claims (tenant_id, employee_id, anchor_transaction_id, kind, claimed_at)
		                         VALUES ($1, $2, $3, 'out', $4) RETURNING id`, tenantID, employee, anchor, anchorAt.Add(8*time.Hour)).Scan(&claimID)
	}); err != nil {
		t.Fatalf("seeding: %v", err)
	}
	// The dated home unit (M17-08) the badge reads, written as the owner's backfill row.
	if _, err := owner.Exec(ctx, `INSERT INTO employee_unit_assignments (tenant_id, employee_id, location_id, effective_from, source)
	                              VALUES ($1, $2, $3, '2026-04-27'::date, 'backfill')`, tenantID, employee, venue); err != nil {
		t.Fatalf("the unit row: %v", err)
	}

	wire := true
	read := func(d Database, log *slog.Logger) (QueuePage, ClaimQueue) {
		t.Helper()
		r, err := NewReader(d, log)
		if err != nil {
			t.Fatal(err)
		}
		if wire {
			r.UseWeekLocks(worklock.Badges{})
		}
		q, err := r.Queue(ctx, tenantID, ChannelsBoth, permission.ViewAll(), nil)
		if err != nil {
			t.Fatalf("Queue returned %v: the badge's read took the queue away", err)
		}
		c, err := r.Claims(ctx, tenantID, permission.ViewAll())
		if err != nil {
			t.Fatalf("Claims returned %v: the badge's read took the queue away", err)
		}
		if len(q.Records) != 1 || len(c.Claims) != 1 || c.Claims[0].ID != claimID {
			t.Fatalf("PREMISE: %d record(s) and %d claim(s), want one of each", len(q.Records), len(c.Claims))
		}
		return q, c
	}

	q, c := read(data, slog.New(slog.DiscardHandler))
	if q.Records[0].WeekLocked || c.Claims[0].WeekLocked {
		t.Fatalf("CONTROL: no week is locked, yet record %v / claim %v carry the badge", q.Records[0].WeekLocked, c.Claims[0].WeekLocked)
	}

	q, c = read(shadowLocksDB{real: data, tenant: tenantID, venue: venue, week: "2026-06-01"}, slog.New(slog.DiscardHandler))
	if !q.Records[0].WeekLocked {
		t.Error("the flagged record of a locked week carries no badge on the queue")
	}
	if !c.Claims[0].WeekLocked {
		t.Error("the claim whose anchor is in a locked week carries no badge (read by the claim's id, not its anchor's?)")
	}
	wire = false
	q, c = read(shadowLocksDB{real: data, tenant: tenantID, venue: venue, week: "2026-06-01"}, slog.New(slog.DiscardHandler))
	if q.Records[0].WeekLocked || c.Claims[0].WeekLocked {
		t.Error("an unwired reader drew the badge")
	}
	wire = true

	var logged logCounter
	q, c = read(shadowLocksDB{real: data, tenant: tenantID, venue: venue, week: "2026-06-01", broken: true}, slog.New(&logged))
	if q.Records[0].WeekLocked || c.Claims[0].WeekLocked {
		t.Error("a failed badge read drew the badge")
	}
	if n := logged.errors(); n != 2 {
		t.Errorf("%d error(s) logged, want 2 -- one per failed badge read (§7: logged, not swallowed)", n)
	}
}
