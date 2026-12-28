package shifts

// fixture_db_test.go -- a business of its own per test, against REAL Postgres. The plan is written and read as
// tappa_app (DATABASE_URL), the connection the panel writes through: 00142's actor and plan-lock belts bind it (choice
// 6), so every write under test meets them. The business itself (its venues, departments, members and people) is
// written through the owner connection (DATABASE_MIGRATE_URL), as the other domain worlds do: tappa_app may not name a
// membership's scope_mode. Plan rows are append-only for every role and are never cleaned up; each world is a new
// business, so no test reads another's rows.
//
// THE DATES. The database's plan lock reads its own clock (clock_timestamp()), which no test moves: a week that has
// begun is locked for every tappa_app write, whatever the service's injected clock says. So the vectors' dates
// (SH-12's 2026-06-01, SH-16's 2026-06-02) are moved to the same weekday of a week two weeks ahead of today
// (planWeek) -- the card's dates are its example, the vectors' content is the times and the units. The literal SL
// values are measured on the Go gate (TestLockedWeek_SL) and, where the answer is a refusal the Go gate gives before
// any write, end to end here (TestReplaceDaysDB_TheLock).

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/domain/shiftplan"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/test/dbenv"
	"github.com/atknatk/tappa/test/fixtures"
)

// testActor is a verified actor of its own business: it marks the transaction the way adminauth.Actor does (the
// marker's one product writer is internal/adminauth/actor.go; a _test.go may set it -- redline R5d).
type testActor struct{ tenant, admin uuid.UUID }

func (a testActor) TenantID() uuid.UUID    { return a.tenant }
func (a testActor) AdminUserID() uuid.UUID { return a.admin }
func (a testActor) Mark(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `SELECT set_config('tappa.admin_actor', $1, true)`, a.admin.String())
	return err
}

// planWorld is one business: two venues (A, B), a department under each, an owner and a person homed at A.
type planWorld struct {
	t        *testing.T
	data     *db.DB
	ownerDB  *pgx.Conn // the fixture's writer; never used from two goroutines
	svc      *Service
	tenant   uuid.UUID
	owner    uuid.UUID
	venueA   uuid.UUID
	venueB   uuid.UUID
	depA     uuid.UUID // under venue A
	depB     uuid.UUID // under venue B
	employee uuid.UUID
	zone     *time.Location
}

func appData(t *testing.T) *db.DB {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dbenv.Skip(t, "DATABASE_URL not set; skipping the shift plan's write tests (real Postgres required -- CLAUDE.md §8)")
	}
	data, err := db.New(context.Background(), &config.Config{DatabaseURL: config.NewDSN(dsn)})
	if err != nil {
		t.Fatalf("db.New: %v", err)
	}
	t.Cleanup(data.Close)
	return data
}

func newPlanWorld(t *testing.T) *planWorld {
	t.Helper()
	ownerDSN := os.Getenv("DATABASE_MIGRATE_URL")
	if ownerDSN == "" {
		dbenv.Skip(t, "DATABASE_MIGRATE_URL not set; the shift plan's world is written through the owner connection (real Postgres required)")
	}
	data := appData(t)
	svc, err := New(data)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := pgx.Connect(context.Background(), ownerDSN)
	if err != nil {
		t.Fatalf("connect as the owner: %v", err)
	}
	t.Cleanup(func() {
		if err := conn.Close(context.Background()); err != nil {
			t.Logf("close the owner connection: %v", err)
		}
	})
	w := &planWorld{t: t, data: data, ownerDB: conn, svc: svc, tenant: uuid.New(), owner: uuid.New(), venueA: uuid.New(),
		venueB: uuid.New(), depA: uuid.New(), depB: uuid.New(), employee: uuid.New(), zone: malta(t)}
	w.exec(`INSERT INTO tenants (id, name, vat_number, business_type, structure) VALUES ($1, 'Plan Test Ltd', $2, 'restaurant', 'multi')`,
		w.tenant, "VAT-PLAN-"+w.tenant.String())
	w.exec(`INSERT INTO locations (id, tenant_id, name) VALUES ($1, $3, 'Venue A'), ($2, $3, 'Venue B')`, w.venueA, w.venueB, w.tenant)
	w.exec(`INSERT INTO departments (id, tenant_id, location_id, name) VALUES ($1, $3, $4, 'Kitchen A'), ($2, $3, $5, 'Kitchen B')`,
		w.depA, w.depB, w.tenant, w.venueA, w.venueB)
	w.admin(w.owner, "owner", "all")
	w.person(w.employee, w.venueA, "active", "", "")
	return w
}

// ownerTx runs fn in one committed owner transaction in the business's context; with marked, the business's owner
// is the transaction's actor first (00132's belt on the protected card fields; the scope rows' writer).
func (w *planWorld) ownerTx(marked bool, fn func(ctx context.Context, tx pgx.Tx) error) error {
	ctx := context.Background()
	tx, err := w.ownerDB.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() {
		if err := tx.Rollback(ctx); err != nil && !errors.Is(err, pgx.ErrTxClosed) {
			w.t.Logf("rollback the fixture: %v", err)
		}
	}()
	if _, err := tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true)`, w.tenant.String()); err != nil {
		return err
	}
	if marked {
		if _, err := tx.Exec(ctx, `SELECT set_config('tappa.admin_actor', $1, true)`, w.owner.String()); err != nil {
			return err
		}
	}
	if err := fn(ctx, tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// exec runs one statement through the owner connection in the business's context, committed.
func (w *planWorld) exec(sql string, args ...any) {
	w.t.Helper()
	if err := w.ownerTx(false, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, sql, args...)
		return err
	}); err != nil {
		w.t.Fatalf("fixture: %v", err)
	}
}

// admin writes an active membership: an owner, head office (manager, 'all') or a branch manager ('locations', with
// the given branches -- none is a manager who sees nothing).
func (w *planWorld) admin(id uuid.UUID, role, mode string, branches ...uuid.UUID) {
	w.t.Helper()
	// One plain INSERT of a fresh row, the mode in it (cmd/opadmin TestTablesLock_AdminRowsAreWrittenUnderTheHolder).
	w.exec(`INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role, status, scope_mode) VALUES ($1, $2, 'plan-admin', $3, $4, $5, 'active', $6)`,
		id, w.tenant, "plan-"+id.String()+"@example.test", fixtures.UnusablePasswordHash, role, mode)
	if len(branches) == 0 {
		return
	}
	if err := w.ownerTx(true, func(ctx context.Context, tx pgx.Tx) error {
		return fixtures.GiveScope(ctx, tx, w.tenant, id, w.owner, branches...)
	}); err != nil {
		w.t.Fatalf("fixture scope: %v", err)
	}
}

// person writes an employee homed at venue; hire and termination are ISO dates or "". The owner is the transaction's
// actor (00132's belt on the protected card fields).
func (w *planWorld) person(id, venue uuid.UUID, status, hire, termination string) {
	w.t.Helper()
	opt := func(s string) pgtype.Date {
		if s == "" {
			return pgtype.Date{}
		}
		return pgDay(mustDate(w.t, s))
	}
	if err := w.ownerTx(true, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO employees (id, tenant_id, location_id, full_name, status, invited_at, activated_at, deactivated_at, hire_date, termination_date)
		                        VALUES ($1, $2, $3, 'Plan Person', $4::text, now(), now(), CASE WHEN $4::text = 'deactivated' THEN now() END, $5, $6)`,
			id, w.tenant, venue, status, opt(hire), opt(termination))
		return err
	}); err != nil {
		w.t.Fatalf("fixture person: %v", err)
	}
}

func (w *planWorld) ownerActor() testActor { return testActor{tenant: w.tenant, admin: w.owner} }

// planWeek is the week n weeks after this one in the business's zone. Two and more weeks ahead are open for the
// database's clock as long as the test runs.
func (w *planWorld) planWeek(n int) workweek.Week {
	wk := workweek.WeekAt(time.Now(), w.zone)
	for range n {
		wk = wk.Next()
	}
	return wk
}

func (w *planWorld) unitA() Unit { return Unit{LocationID: w.venueA} }
func (w *planWorld) unitB() Unit { return Unit{LocationID: w.venueB} }

func slice(t *testing.T, start, end string) shiftplan.Shift {
	t.Helper()
	s, err := shiftplan.ParseClock(start)
	if err != nil {
		t.Fatal(err)
	}
	e, err := shiftplan.ParseClock(end)
	if err != nil {
		t.Fatal(err)
	}
	return shiftplan.Shift{Start: s, End: e}
}

// write is a replace of days by actor, for the world's person unless who is set.
func (w *planWorld) write(actor Actor, u Unit, days []workweek.Date, slices ...shiftplan.Shift) (Written, error) {
	return w.writeFor(w.employee, actor, u, days, slices...)
}

func (w *planWorld) writeFor(who uuid.UUID, actor Actor, u Unit, days []workweek.Date, slices ...shiftplan.Shift) (Written, error) {
	return w.svc.ReplaceDays(context.Background(), actor, ReplaceDays{EmployeeID: who, Unit: u, Dates: days, Slices: slices})
}

// mustWrite is write that must pass (a test's premise).
func (w *planWorld) mustWrite(u Unit, days []workweek.Date, slices ...shiftplan.Shift) Written {
	w.t.Helper()
	got, err := w.write(w.ownerActor(), u, days, slices...)
	if err != nil {
		w.t.Fatalf("PREMISE: the write of %v at %v: %v", slices, u, err)
	}
	return got
}

// live is the unit's live rows of week wk (the service's own reader).
func (w *planWorld) live(u Unit, wk workweek.Week) []Row {
	w.t.Helper()
	rows, err := w.svc.UnitWeek(context.Background(), w.tenant, u, wk)
	if err != nil {
		w.t.Fatalf("read the unit's week: %v", err)
	}
	return rows
}

// counts are the business's plan rows and log entries, removed ones included (a refused write must leave neither).
func (w *planWorld) counts() (rows, entries int64) {
	w.t.Helper()
	if err := w.data.WithTenant(context.Background(), w.tenant, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM planned_shifts WHERE tenant_id = $1),
		                                (SELECT count(*) FROM shift_log WHERE tenant_id = $1)`, w.tenant).Scan(&rows, &entries)
	}); err != nil {
		w.t.Fatalf("count the plan: %v", err)
	}
	return rows, entries
}

// unchanged fails the test when the plan's counts moved from (rows, entries).
func (w *planWorld) unchanged(rows, entries int64, what string) {
	w.t.Helper()
	if r, e := w.counts(); r != rows || e != entries {
		w.t.Errorf("%s left %d plan rows and %d log entries, want %d and %d (nothing written)", what, r, e, rows, entries)
	}
}

// children counts the entry's children by kind.
func (w *planWorld) children(entry uuid.UUID) (created, removed int64) {
	w.t.Helper()
	if err := w.data.WithTenant(context.Background(), w.tenant, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT count(*) FILTER (WHERE kind = 'created'), count(*) FILTER (WHERE kind = 'removed')
		                           FROM shift_log WHERE tenant_id = $1 AND parent_id = $2`, w.tenant, entry).Scan(&created, &removed)
	}); err != nil {
		w.t.Fatalf("count the entry's children: %v", err)
	}
	return created, removed
}

func wantErr(t *testing.T, err, want error, what string) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Errorf("%s: %v, want %v", what, err, want)
	}
}
