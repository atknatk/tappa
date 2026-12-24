package leave

// fixture_db_test.go -- a business of its own per test, against REAL Postgres (CLAUDE.md §8). Leave is written and read
// as tappa_app (DATABASE_URL), the connection the panel writes through, so 00144's belts bind every write under test.
// The business itself -- venues, members, people, their dated units, their punches, and the records a test starts
// from -- is written through the owner connection (DATABASE_MIGRATE_URL), as the shift plan's world does: 00144's
// belts are tappa_app's, so a fixture can lay down a state (a record born pending by a branch manager) the Go gate is
// about to judge. Leave rows are append-only for every role and are never cleaned up; each world is a new business.
//
// THE DATES. Work Hours records have no week lock in Phase C (M17-31's), so any date would do; a planned label
// (origin shift_plan) meets the plan lock (TS001), so every world's days sit in a week three weeks ahead of today
// (base), and the person's first unit row is far before it.

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/domain/leaverules"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/test/dbenv"
	"github.com/atknatk/tappa/test/fixtures"
)

// testActor is a verified actor of its own business: it marks the transaction the way adminauth.Actor does (a _test.go
// may set the marker -- redline R5d).
type testActor struct{ tenant, admin uuid.UUID }

func (a testActor) TenantID() uuid.UUID    { return a.tenant }
func (a testActor) AdminUserID() uuid.UUID { return a.admin }
func (a testActor) Mark(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `SELECT set_config('tappa.admin_actor', $1, true)`, a.admin.String())
	return err
}

// leaveWorld is one business: venues A and B; an owner, a head-office manager, a branch manager of A and one of B;
// a full-time person homed at A, whose unit is A from long before base.
type leaveWorld struct {
	t        *testing.T
	data     *db.DB
	ownerDB  *pgx.Conn // the fixture's writer; never used from two goroutines
	svc      *Service
	tenant   uuid.UUID
	owner    uuid.UUID
	head     uuid.UUID
	branchA  uuid.UUID
	branchB  uuid.UUID
	venueA   uuid.UUID
	venueB   uuid.UUID
	employee uuid.UUID
	zone     *time.Location
	base     workweek.Date // a Monday three weeks ahead
}

func appData(t *testing.T) *db.DB {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dbenv.Skip(t, "DATABASE_URL not set; skipping leave's write tests (real Postgres required -- CLAUDE.md §8)")
	}
	data, err := db.New(context.Background(), &config.Config{DatabaseURL: config.NewDSN(dsn)})
	if err != nil {
		t.Fatalf("db.New: %v", err)
	}
	t.Cleanup(data.Close)
	return data
}

func newLeaveWorld(t *testing.T) *leaveWorld {
	t.Helper()
	return newLeaveWorldWith(t, true)
}

// newLeaveWorldWith is newLeaveWorld; withHead false leaves the head-office manager out (the owner is then the one
// approver -- four eyes' narrow exception).
func newLeaveWorldWith(t *testing.T, withHead bool) *leaveWorld {
	t.Helper()
	ownerDSN := os.Getenv("DATABASE_MIGRATE_URL")
	if ownerDSN == "" {
		dbenv.Skip(t, "DATABASE_MIGRATE_URL not set; leave's world is written through the owner connection (real Postgres required)")
	}
	data := appData(t)
	trail, err := audit.New(data)
	if err != nil {
		t.Fatal(err)
	}
	svc, err := New(data, trail)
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
	zone, err := time.LoadLocation("Europe/Malta")
	if err != nil {
		t.Fatal(err)
	}
	w := &leaveWorld{t: t, data: data, ownerDB: conn, svc: svc, tenant: uuid.New(), owner: uuid.New(), head: uuid.New(),
		branchA: uuid.New(), branchB: uuid.New(), venueA: uuid.New(), venueB: uuid.New(), employee: uuid.New(), zone: zone}
	w.base = workweek.WeekAt(time.Now(), zone).Next().Next().Next().Monday()
	w.exec(`INSERT INTO tenants (id, name, vat_number, business_type, structure) VALUES ($1, 'Leave Test Ltd', $2, 'restaurant', 'multi')`,
		w.tenant, "VAT-LEAVE-"+w.tenant.String())
	w.exec(`INSERT INTO locations (id, tenant_id, name) VALUES ($1, $3, 'Venue A'), ($2, $3, 'Venue B')`, w.venueA, w.venueB, w.tenant)
	w.admin(w.owner, "owner", "all")
	if withHead {
		w.admin(w.head, "manager", "all")
	}
	w.admin(w.branchA, "manager", "locations", w.venueA)
	w.admin(w.branchB, "manager", "locations", w.venueB)
	w.person(w.employee, &w.venueA, "active", "full_time", nil)
	w.unit(w.employee, w.venueA, w.base.AddDays(-7*60))
	return w
}

// day is base plus n days.
func (w *leaveWorld) day(n int) workweek.Date { return w.base.AddDays(n) }

// ownerTx runs fn in one committed owner transaction in the business's context; with marked, the owner is the
// transaction's actor first.
func (w *leaveWorld) ownerTx(marked bool, fn func(ctx context.Context, tx pgx.Tx) error) error {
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

// exec runs one statement through the owner connection in the business's context, marked, committed.
func (w *leaveWorld) exec(sql string, args ...any) {
	w.t.Helper()
	if err := w.ownerTx(true, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, sql, args...)
		return err
	}); err != nil {
		w.t.Fatalf("fixture: %v", err)
	}
}

// returning runs one INSERT ... RETURNING id through the owner connection.
func (w *leaveWorld) returning(sql string, args ...any) uuid.UUID {
	w.t.Helper()
	var id uuid.UUID
	if err := w.ownerTx(true, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, sql, args...).Scan(&id)
	}); err != nil {
		w.t.Fatalf("fixture: %v", err)
	}
	return id
}

// admin writes an active membership; a 'locations' manager gets the branches given.
func (w *leaveWorld) admin(id uuid.UUID, role, mode string, branches ...uuid.UUID) {
	w.t.Helper()
	w.exec(`INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role, status, scope_mode) VALUES ($1, $2, 'leave-admin', $3, $4, $5, 'active', $6)`,
		id, w.tenant, "leave-"+id.String()+"@example.test", fixtures.UnusablePasswordHash, role, mode)
	if len(branches) == 0 {
		return
	}
	if err := w.ownerTx(true, func(ctx context.Context, tx pgx.Tx) error {
		return fixtures.GiveScope(ctx, tx, w.tenant, id, w.owner, branches...)
	}); err != nil {
		w.t.Fatalf("fixture scope: %v", err)
	}
}

// person writes an employee: venue nil is no home venue; employmentType "" is unset; hire and termination nil are
// unrecorded (hire is otherwise a year before base).
func (w *leaveWorld) person(id uuid.UUID, venue *uuid.UUID, status, employmentType string, termination *workweek.Date) {
	w.t.Helper()
	var et any
	if employmentType != "" {
		et = employmentType
	}
	var term any
	if termination != nil {
		term = pgDay(*termination)
	}
	w.exec(`INSERT INTO employees (id, tenant_id, location_id, full_name, status, invited_at, activated_at, deactivated_at, hire_date, termination_date, employment_type)
	        VALUES ($1, $2, $3, 'Leave Person', $4::text, now(), now(), CASE WHEN $4::text = 'deactivated' THEN now() END, $5, $6, $7)`,
		id, w.tenant, venue, status, pgDay(w.base.AddDays(-400)), term, et)
}

// link binds the panel login admin to the person's row (ADR 0037).
func (w *leaveWorld) link(person, admin uuid.UUID) {
	w.t.Helper()
	w.exec(`UPDATE employees SET admin_user_id = $3 WHERE tenant_id = $1 AND id = $2`, w.tenant, person, admin)
}

// unit writes a dated home unit row from monday.
func (w *leaveWorld) unit(person, venue uuid.UUID, monday workweek.Date) {
	w.t.Helper()
	w.exec(`INSERT INTO employee_unit_assignments (tenant_id, employee_id, location_id, effective_from, created_by) VALUES ($1, $2, $3, $4, $5)`,
		w.tenant, person, venue, pgDay(monday), w.owner)
}

// at is 10:00 of d in the business's zone.
func (w *leaveWorld) at(d workweek.Date) time.Time {
	return workweek.StartOfDay(d, w.zone).Add(10 * time.Hour)
}

// punchRow is a transactions row a test lays down.
type punchRow struct {
	person   uuid.UUID
	venue    uuid.UUID
	at       time.Time
	verdict  string // ok, flag, reject, ignored
	channel  string // nfc, qr, manual
	practice bool
	review   string     // "", approved, rejected (a flag's)
	dayStart *time.Time // business_day_start
}

func (w *leaveWorld) punch(p punchRow) uuid.UUID {
	w.t.Helper()
	if p.channel == "" {
		p.channel = "nfc"
	}
	var direction, enteredBy any
	if p.verdict == "ok" || p.verdict == "flag" {
		direction = "in"
	}
	if p.channel == "manual" {
		enteredBy = w.owner
	}
	id := w.returning(`INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, created_at, verdict, channel, type, practice, business_day_start, entered_by)
	                   VALUES ($1, $2, $3, $4, $4, $5, $6, $7, $8, $9, $10) RETURNING id`,
		w.tenant, p.person, p.venue, p.at, p.verdict, p.channel, direction, p.practice, p.dayStart, enteredBy)
	if p.review != "" {
		w.exec(`INSERT INTO transaction_reviews (tenant_id, transaction_id, reviewer_id, outcome) VALUES ($1, $2, $3, $4)`,
			w.tenant, id, w.owner, p.review)
	}
	return id
}

// rec is a leave record a test lays down through the owner connection (00144's belts are tappa_app's).
type rec struct {
	person   uuid.UUID
	code     string
	from, to workweek.Date
	born     string
	by       uuid.UUID
}

// record writes a Work Hours record.
func (w *leaveWorld) record(r rec) uuid.UUID {
	w.t.Helper()
	if r.by == uuid.Nil {
		r.by = w.owner
	}
	return w.returning(`INSERT INTO leave_records (tenant_id, employee_id, type_code, start_date, end_date, born_status, origin, created_by)
	                    VALUES ($1, $2, $3, $4, $5, $6, 'work_hours', $7) RETURNING id`,
		w.tenant, r.person, r.code, pgDay(r.from), pgDay(r.to), r.born, r.by)
}

// planned writes a roster label of person on d at venue A, from a plan entry written by by.
func (w *leaveWorld) planned(person uuid.UUID, code string, d workweek.Date, by uuid.UUID) uuid.UUID {
	w.t.Helper()
	return w.plannedAt(person, code, d, by, w.venueA)
}

// plannedAt is planned at venue.
func (w *leaveWorld) plannedAt(person uuid.UUID, code string, d workweek.Date, by, venue uuid.UUID) uuid.UUID {
	w.t.Helper()
	entry := w.returning(`INSERT INTO shift_log (tenant_id, kind, location_id, department_id, created_by) VALUES ($1, 'replace_days', $2, NULL, $3) RETURNING id`,
		w.tenant, venue, by)
	return w.returning(`INSERT INTO leave_records (tenant_id, employee_id, type_code, start_date, end_date, born_status, origin, location_id, plan_entry_id, created_by)
	                    VALUES ($1, $2, $3, $4, $4, 'planned', 'shift_plan', $5, $6, $7) RETURNING id`,
		w.tenant, person, code, pgDay(d), venue, entry, by)
}

// stepCount is the record's transitions.
func (w *leaveWorld) stepCount(record uuid.UUID) int {
	w.t.Helper()
	var n int
	if err := w.ownerTx(false, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT count(*) FROM leave_steps WHERE tenant_id = $1 AND record_id = $2`, w.tenant, record).Scan(&n)
	}); err != nil {
		w.t.Fatalf("count the steps: %v", err)
	}
	return n
}

// step writes a transition through the owner connection.
func (w *leaveWorld) step(record uuid.UUID, step string, by uuid.UUID) {
	w.t.Helper()
	var reason any
	if step == "rejected" {
		reason = "fixture"
	}
	w.exec(`INSERT INTO leave_steps (tenant_id, record_id, step, reason, created_by) VALUES ($1, $2, $3, $4, $5)`, w.tenant, record, step, reason, by)
}

// types writes the business's six type rows: the preset, with the given changes.
func (w *leaveWorld) types(change func(code string) (active, approval bool, full, half any)) {
	w.t.Helper()
	for _, code := range []string{"weekly_off", "day_off", "annual", "unpaid", "sick", "maternity"} {
		active, approval, full, half := change(code)
		w.exec(`INSERT INTO leave_types (tenant_id, code, requires_approval, active, full_pay_days, half_pay_days) VALUES ($1, $2, $3, $4, $5, $6)`,
			w.tenant, code, approval, active, full, half)
	}
}

// preset is types' change for the preset's own values.
func preset(code string) (active, approval bool, full, half any) {
	switch code {
	case "sick":
		return true, false, 15, 36
	case "maternity":
		return true, false, 98, 0
	}
	return true, false, nil, nil
}

// sickLimit is the preset with sick's limit set to full days of full pay and none of half pay.
func sickLimit(full int) func(string) (bool, bool, any, any) {
	return func(code string) (bool, bool, any, any) {
		if code == "sick" {
			return true, false, full, 0
		}
		return preset(code)
	}
}

func (w *leaveWorld) as(admin uuid.UUID) testActor { return testActor{tenant: w.tenant, admin: admin} }

// mark is a one-day (or ranged) Mark by admin for person.
func (w *leaveWorld) mark(admin, person uuid.UUID, code string, from, through workweek.Date) (Marked, error) {
	return w.svc.Mark(context.Background(), w.as(admin), MarkCmd{EmployeeID: person, Code: leaveCode(code), From: from, Through: through})
}

// mustMark is mark that must pass (a test's premise).
func (w *leaveWorld) mustMark(admin, person uuid.UUID, code string, d workweek.Date) Marked {
	w.t.Helper()
	got, err := w.mark(admin, person, code, d, d)
	if err != nil {
		w.t.Fatalf("PREMISE: mark %s on %s: %v", code, d, err)
	}
	return got
}

// state is the record's derived state, read as the owner.
func (w *leaveWorld) state(id uuid.UUID) string {
	w.t.Helper()
	var born string
	var submitted, approved, rejected, cancelled bool
	if err := w.ownerTx(false, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT r.born_status,
		                                EXISTS (SELECT 1 FROM leave_steps s WHERE s.record_id = r.id AND s.step = 'submitted'),
		                                EXISTS (SELECT 1 FROM leave_steps s WHERE s.record_id = r.id AND s.step = 'approved'),
		                                EXISTS (SELECT 1 FROM leave_steps s WHERE s.record_id = r.id AND s.step = 'rejected'),
		                                EXISTS (SELECT 1 FROM leave_steps s WHERE s.record_id = r.id AND s.step = 'cancelled')
		                           FROM leave_records r WHERE r.tenant_id = $1 AND r.id = $2`, w.tenant, id).
			Scan(&born, &submitted, &approved, &rejected, &cancelled)
	}); err != nil {
		w.t.Fatalf("read the record's state: %v", err)
	}
	return stateFrom(born, submitted, approved, rejected, cancelled)
}

// recordCount is the business's leave records, live or not.
func (w *leaveWorld) recordCount() int {
	w.t.Helper()
	var n int
	if err := w.ownerTx(false, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT count(*) FROM leave_records WHERE tenant_id = $1`, w.tenant).Scan(&n)
	}); err != nil {
		w.t.Fatalf("count the records: %v", err)
	}
	return n
}

// trailDetails is every leave audit row's detail of the business, as text, with its action.
func (w *leaveWorld) trailDetails() map[string][]string {
	w.t.Helper()
	out := map[string][]string{}
	if err := w.ownerTx(false, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT action, coalesce(detail::text, '') FROM audit_log WHERE tenant_id = $1 AND action LIKE 'leave.%' ORDER BY at, id`, w.tenant)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var action, detail string
			if err := rows.Scan(&action, &detail); err != nil {
				return err
			}
			out[action] = append(out[action], detail)
		}
		return rows.Err()
	}); err != nil {
		w.t.Fatalf("read the trail: %v", err)
	}
	return out
}

func wantIs(t *testing.T, err, want error, what string) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Errorf("%s: %v, want %v", what, err, want)
	}
}

func leaveCode(s string) leaverules.Code { return leaverules.Code(s) }
