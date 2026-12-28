package db_test

// worklock_belts_test.go -- M17-31's week-lock BELTS (00161, 00162) on real Postgres, driven where a writer exists by
// the REAL Go writers and elsewhere by raw INSERTs as the owner and as tappa_app: the busy arm (d) refuses a write that
// took no Hold at once while a locker holds the unit's key exclusive; the business-day belt's coarse reach
// (tappa_hr_day_cutoff_weeks_are_open over tappa_hr_weeks_open_from) and the exceptions' exact one, through
// DayCutoffs.SetPersonFrom, Set and SetException with and without Go's check (worklock.CutoffCheck) -- a refusal writes
// nothing and both layers name the same unit-week; E1/E1′ on leave (a plan label and its Remove pass a locked week, a
// confirmation and the end of a confirmed label do not); the Monday boundary of a manual record under a 05:00 cutoff,
// declared (Hold's declaration) and undeclared.
//
// WHY package db_test. The real writers (internal/domain/tenant, manual, leave, worklock) import internal/db, so package
// db cannot import them (an import cycle); this file is the package's external test, as *_external_test.go are. It
// cannot see package db's unexported fixtures, so it builds its own: every test writes a NEW business through the owner
// connection and commits it (the writers run their own transactions through the tappa_app pool). Lock events and the
// dated rows are append-only for every role and are never cleaned up; no seed row is touched, no transactions row is
// updated or deleted, no tags row is written, the feed-counter marker is never set.
//
// THE REFUSAL (00161): ERRCODE object_not_in_prerequisite_state (55000), CONSTRAINT week_locked, MESSAGE "week is
// locked", DETAIL "state=<busy|locked|undeclared> week_start=YYYY-MM-DD location_id=<uuid> department_id=<uuid|->".
// tenant.WeekBelt maps it: locked -> *tenant.WeekLockedError naming the DETAIL's unit-week, busy -> tenant.ErrUnitBusy,
// undeclared -> tenant.ErrUnitChanged. The panel's sentence (internal/handler/weeklock.go weekLockedSentence) reads only
// WeekLockedError.At.Week, so "the same At" is "the same sentence".

import (
	"context"
	"errors"
	"log/slog"
	"os"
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
	"github.com/atknatk/tappa/internal/domain/manual"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/worklock"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/store"
	"github.com/atknatk/tappa/test/dbenv"
)

const (
	// beltManualSQL is a manual record (00162 binds the belt WHEN channel = 'manual'), written approved by the owner
	// login (00133: an owner may write 'ok').
	beltManualSQL = `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type, entered_by, trust)
	                 VALUES ($1, $2, $3, $4, 'ok', 'manual', $5, $6, 0)`
	beltHistorySQL = `INSERT INTO employee_day_cutoff_history (tenant_id, employee_id, effective_from, day_cutoff, created_by)
	                  VALUES ($1, $2, $3::date, $4::time, $5)`
	beltTierSQL = `INSERT INTO day_cutoff_tier_history (tenant_id, level, effective_from, day_cutoff, created_by)
	               VALUES ($1, 'tenant', $2::date, $3::time, $4)`
	beltEntrySQL = `INSERT INTO shift_log (tenant_id, kind, location_id, department_id, created_by)
	                VALUES ($1, 'replace_days', $2, NULL, $3) RETURNING id`
	beltLabelSQL = `INSERT INTO leave_records (tenant_id, employee_id, type_code, start_date, end_date, born_status, origin, location_id, plan_entry_id, created_by)
	                VALUES ($1, $2, 'day_off', $3::date, $3::date, 'planned', 'shift_plan', $4, $5, $6) RETURNING id`
	beltWorkHoursSQL = `INSERT INTO leave_records (tenant_id, employee_id, type_code, start_date, end_date, born_status, origin, created_by)
	                    VALUES ($1, $2, 'day_off', $3::date, $3::date, 'pending', 'work_hours', $4)`
	beltStepSQL = `INSERT INTO leave_steps (tenant_id, record_id, step, created_by) VALUES ($1, $2, $3, $4)`
	// beltProbeTimeout bounds every probe's lock wait: a belt whose try-lock became a blocking lock answers 55P03
	// after it instead of hanging the test.
	beltProbeTimeout = "3s"
)

// errBeltRollback ends a tappa_app probe that passed: WithTenant rolls back on fn's error.
var errBeltRollback = errors.New("belt test: roll the passing probe back")

// beltActor is a verified actor of its own business: it marks the transaction the way adminauth.Actor does (a _test.go
// may set the marker -- redline R5d).
type beltActor struct{ tenant, admin uuid.UUID }

func (a beltActor) TenantID() uuid.UUID    { return a.tenant }
func (a beltActor) AdminUserID() uuid.UUID { return a.admin }
func (a beltActor) Mark(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `SELECT set_config('tappa.admin_actor', $1, true)`, a.admin.String())
	return err
}

// beltWorld is one fresh business (Europe/Malta): one venue, its owner login, one active person homed at the venue by a
// dated unit row from twelve weeks back.
type beltWorld struct {
	t        *testing.T
	ctx      context.Context
	data     *db.DB
	trail    *audit.Recorder
	owner    *pgx.Conn
	ownerDSN string
	zone     *time.Location
	tenant   uuid.UUID
	venue    uuid.UUID
	admin    uuid.UUID
	person   uuid.UUID
	today    workweek.Date
	this     workweek.Week
}

func newBeltWorld(t *testing.T) *beltWorld {
	t.Helper()
	appDSN, ownerDSN := os.Getenv("DATABASE_URL"), os.Getenv("DATABASE_MIGRATE_URL")
	if appDSN == "" || ownerDSN == "" {
		dbenv.Skip(t, "DATABASE_URL and DATABASE_MIGRATE_URL are both required (real Postgres -- CLAUDE.md §8)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	t.Cleanup(cancel)
	data, err := db.New(ctx, &config.Config{DatabaseURL: config.NewDSN(appDSN)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(data.Close)
	trail, err := audit.New(data)
	if err != nil {
		t.Fatal(err)
	}
	owner, err := pgx.Connect(ctx, ownerDSN)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := owner.Close(context.Background()); err != nil {
			t.Logf("close the owner connection: %v", err)
		}
	})
	zone, err := time.LoadLocation("Europe/Malta")
	if err != nil {
		t.Fatal(err)
	}
	w := &beltWorld{t: t, ctx: ctx, data: data, trail: trail, owner: owner, ownerDSN: ownerDSN, zone: zone,
		tenant: uuid.New(), venue: uuid.New(), admin: uuid.New(), person: uuid.New()}
	w.today = workweek.DateIn(time.Now(), zone)
	w.this = workweek.WeekOf(w.today)
	w.exec(`INSERT INTO tenants (id, name, vat_number, business_type, structure, timezone) VALUES ($1, 'm17-31 belts', $2, 'restaurant', 'multi', 'Europe/Malta')`,
		w.tenant, "VAT-M1731B-"+w.tenant.String())
	w.exec(`INSERT INTO locations (id, tenant_id, name) VALUES ($1, $2, 'm17-31 belt venue')`, w.venue, w.tenant)
	w.exec(`INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role, status, scope_mode) VALUES ($1, $2, 'M17-31 Owner', $3, $4, 'owner', 'active', 'all')`,
		w.admin, w.tenant, "wlb-"+w.admin.String()[:12]+"@example.test", "$2a$12$"+strings.Repeat("h", 53))
	w.exec(`INSERT INTO employees (id, tenant_id, location_id, full_name, status, invited_at) VALUES ($1, $2, $3, 'M17-31 Person', 'active', now())`,
		w.person, w.tenant, w.venue)
	w.exec(`INSERT INTO employee_unit_assignments (tenant_id, employee_id, location_id, effective_from, source) VALUES ($1, $2, $3, $4::date, 'backfill')`,
		w.tenant, w.person, w.venue, w.this.Monday().AddDays(-84).String())
	return w
}

func (w *beltWorld) actor() beltActor { return beltActor{w.tenant, w.admin} }

func (w *beltWorld) unit() tenant.Unit { return tenant.Unit{LocationID: w.venue} }

// key is the venue unit's advisory key text, as 00161 and worklock.sql spell it.
func (w *beltWorld) key() string { return "hr-unit:" + w.tenant.String() + ":" + w.unit().UnitText() }

// local is hour:00 on d in the business's zone.
func (w *beltWorld) local(d workweek.Date, hour int) time.Time {
	return time.Date(d.Year, d.Month, d.Day, hour, 0, 0, 0, w.zone).UTC()
}

// exec runs one statement through the owner connection, committed.
func (w *beltWorld) exec(sql string, args ...any) {
	w.t.Helper()
	if _, err := w.owner.Exec(w.ctx, sql, args...); err != nil {
		w.t.Fatalf("fixture %q: %v", sql, err)
	}
}

func (w *beltWorld) count(sql string, args ...any) int {
	w.t.Helper()
	var n int
	if err := w.owner.QueryRow(w.ctx, sql, args...).Scan(&n); err != nil {
		w.t.Fatalf("%s: %v", sql, err)
	}
	return n
}

func (w *beltWorld) text(sql string, args ...any) string {
	w.t.Helper()
	var s string
	if err := w.owner.QueryRow(w.ctx, sql, args...).Scan(&s); err != nil {
		w.t.Fatalf("%s: %v", sql, err)
	}
	return s
}

// lock writes a lock event of the venue unit's week as the owner, committed (a fixture: the event is not under test).
func (w *beltWorld) lock(week workweek.Week) {
	w.t.Helper()
	w.exec(`INSERT INTO work_week_locks (tenant_id, location_id, department_id, week_start, action, actor_id) VALUES ($1, $2, NULL, $3::date, 'lock', $4)`,
		w.tenant, w.venue, week.Monday().String(), w.admin)
}

// ownerTx runs fn in an owner transaction in the business's context, the owner login marked, lock waits bounded; it is
// committed when commit and fn succeed, rolled back otherwise. It returns fn's error.
func (w *beltWorld) ownerTx(commit bool, fn func(ctx context.Context, tx pgx.Tx) error) error {
	w.t.Helper()
	tx, err := w.owner.Begin(w.ctx)
	if err != nil {
		w.t.Fatal(err)
	}
	defer func() {
		if err := tx.Rollback(context.Background()); err != nil && !errors.Is(err, pgx.ErrTxClosed) {
			w.t.Logf("roll the owner probe back: %v", err)
		}
	}()
	if _, err := tx.Exec(w.ctx, `SELECT set_config('app.tenant_id', $1, true), set_config('tappa.admin_actor', $2, true), set_config('lock_timeout', $3, true)`,
		w.tenant.String(), w.admin.String(), beltProbeTimeout); err != nil {
		w.t.Fatal(err)
	}
	if err := fn(w.ctx, tx); err != nil {
		return err
	}
	if commit {
		if err := tx.Commit(w.ctx); err != nil {
			w.t.Fatalf("commit the owner fixture: %v", err)
		}
	}
	return nil
}

// ownerTry is one statement as the owner, rolled back; its error.
func (w *beltWorld) ownerTry(sql string, args ...any) error {
	w.t.Helper()
	return w.ownerTx(false, beltStatement(sql, args...))
}

// appTx runs fn as tappa_app (the product's pool) in the business's context, the owner login marked, lock waits
// bounded; committed when commit, rolled back otherwise. It returns fn's error.
func (w *beltWorld) appTx(commit bool, fn func(ctx context.Context, tx pgx.Tx) error) error {
	w.t.Helper()
	err := w.data.WithTenant(w.ctx, w.tenant, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT set_config('tappa.admin_actor', $1, true), set_config('lock_timeout', $2, true)`,
			w.admin.String(), beltProbeTimeout); err != nil {
			return err
		}
		if err := fn(ctx, tx); err != nil {
			return err
		}
		if !commit {
			return errBeltRollback
		}
		return nil
	})
	if errors.Is(err, errBeltRollback) {
		return nil
	}
	return err
}

// appTry is one statement as tappa_app, rolled back; its error.
func (w *beltWorld) appTry(sql string, args ...any) error {
	w.t.Helper()
	return w.appTx(false, beltStatement(sql, args...))
}

func beltStatement(sql string, args ...any) func(ctx context.Context, tx pgx.Tx) error {
	return func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, sql, args...)
		return err
	}
}

// cutoffs is the business-day writers as production wires them (checked: CheckWeeks(worklock.CutoffCheck),
// cmd/tappa/main.go) or with Go's check left out (bare: 00161's belt is then the only layer that can refuse).
func (w *beltWorld) cutoffs(checked bool) *tenant.DayCutoffs {
	w.t.Helper()
	dir, err := tenant.NewDirectory(w.data, nil)
	if err != nil {
		w.t.Fatal(err)
	}
	c, err := tenant.NewDayCutoffs(w.data, w.trail, dir, slog.New(slog.DiscardHandler))
	if err != nil {
		w.t.Fatal(err)
	}
	if checked {
		c.CheckWeeks(worklock.CutoffCheck)
	}
	return c
}

func (w *beltWorld) setPersonFrom(c *tenant.DayCutoffs, from workweek.Date, value time.Duration) error {
	return w.setPersonFromIn(w.ctx, c, from, value)
}

// setPersonFromIn is setPersonFrom under ctx (the busy probes bound it: a belt that waited would hang on the locker).
func (w *beltWorld) setPersonFromIn(ctx context.Context, c *tenant.DayCutoffs, from workweek.Date, value time.Duration) error {
	_, err := c.SetPersonFrom(ctx, tenant.PersonCutoffCommand{TenantID: w.tenant, ActorID: w.admin, Actor: w.actor(),
		EmployeeID: w.person, From: from, Value: &value})
	return err
}

func (w *beltWorld) setException(c *tenant.DayCutoffs, day workweek.Date, value time.Duration) error {
	_, err := c.SetException(w.ctx, tenant.ExceptionCutoffCommand{TenantID: w.tenant, ActorID: w.admin, Actor: w.actor(),
		EmployeeID: w.person, Day: day, Value: &value})
	return err
}

func (w *beltWorld) setBusiness(c *tenant.DayCutoffs, value time.Duration) error {
	w.t.Helper()
	ver, err := c.Version(w.ctx, w.tenant, tenant.CutoffBusiness, w.tenant)
	if err != nil {
		w.t.Fatalf("PREMISE: the business level's version: %v", err)
	}
	_, err = c.Set(w.ctx, tenant.SetCutoffCommand{TenantID: w.tenant, ActorID: w.admin, Actor: w.actor(),
		Level: tenant.CutoffBusiness, SubjectID: w.tenant, Value: &value, ExpectedVersion: ver})
	return err
}

// cutoffRows is what a business-day write could leave: the person's history, their exceptions, the tier rows, the
// trail, and the two mirrored columns.
type cutoffRows struct {
	history, exceptions, tiers, trail int
	personColumn, businessColumn      string
}

func (w *beltWorld) cutoffRows() cutoffRows {
	w.t.Helper()
	return cutoffRows{
		history:        w.count(`SELECT count(*) FROM employee_day_cutoff_history WHERE tenant_id = $1 AND employee_id = $2`, w.tenant, w.person),
		exceptions:     w.count(`SELECT count(*) FROM employee_day_cutoff_exceptions WHERE tenant_id = $1 AND employee_id = $2`, w.tenant, w.person),
		tiers:          w.count(`SELECT count(*) FROM day_cutoff_tier_history WHERE tenant_id = $1`, w.tenant),
		trail:          w.count(`SELECT count(*) FROM audit_log WHERE tenant_id = $1`, w.tenant),
		personColumn:   w.text(`SELECT coalesce(day_cutoff::text, '') FROM employees WHERE tenant_id = $1 AND id = $2`, w.tenant, w.person),
		businessColumn: w.text(`SELECT day_cutoff::text FROM tenants WHERE id = $1`, w.tenant),
	}
}

// beltRefused fails unless err is 00161's refusal in state; with week, the DETAIL names it and the venue unit.
func beltRefused(t *testing.T, err error, w *beltWorld, state string, week *workweek.Week, what string) {
	t.Helper()
	var pg *pgconn.PgError
	if !errors.As(err, &pg) {
		t.Errorf("%s: %v, want 55000 week_locked (state=%s)", what, err, state)
		return
	}
	if pg.Code != "55000" || pg.ConstraintName != "week_locked" || pg.Message != "week is locked" {
		t.Errorf("%s: %s %q (constraint %q), want 55000 \"week is locked\" (week_locked)", what, pg.Code, pg.Message, pg.ConstraintName)
	}
	want := "state=" + state
	if week != nil {
		want += " week_start=" + week.Monday().String() + " location_id=" + w.venue.String() + " department_id=-"
	}
	if !strings.HasPrefix(pg.Detail, want) {
		t.Errorf("%s: DETAIL %q, want it to start %q", what, pg.Detail, want)
	}
	if strings.Contains(pg.Detail, w.person.String()) {
		t.Errorf("%s: the DETAIL names the person: %q", what, pg.Detail)
	}
}

func beltPasses(t *testing.T, err error, what string) {
	t.Helper()
	if err != nil {
		t.Errorf("%s: %v, want it written", what, err)
	}
}

// beltLockedAt fails unless err is tenant.ErrWeekLocked naming the venue unit's week; it returns the concrete error.
func beltLockedAt(t *testing.T, err error, w *beltWorld, week workweek.Week, what string) *tenant.WeekLockedError {
	t.Helper()
	var wl *tenant.WeekLockedError
	if !errors.As(err, &wl) || !errors.Is(err, tenant.ErrWeekLocked) {
		t.Errorf("%s: %v, want ErrWeekLocked naming the week of %s", what, err, week)
		return nil
	}
	if wl.At.Week != week || wl.At.Unit.UnitText() != w.unit().UnitText() {
		t.Errorf("%s: names the week of %s at %s, want %s at %s", what, wl.At.Week, wl.At.Unit.UnitText(), week, w.unit().UnitText())
	}
	return wl
}

// beltSameAnswer fails unless Go's refusal and the belt's name one unit-week -- the one input of the panel's sentence.
func beltSameAnswer(t *testing.T, goErr, dbErr *tenant.WeekLockedError, what string) {
	t.Helper()
	if goErr == nil || dbErr == nil {
		return
	}
	if goErr.At.Week != dbErr.At.Week || goErr.At.Unit.UnitText() != dbErr.At.Unit.UnitText() {
		t.Errorf("%s: Go names %s at %s, the belt %s at %s; one refusal, one sentence", what,
			goErr.At.Week, goErr.At.Unit.UnitText(), dbErr.At.Week, dbErr.At.Unit.UnitText())
	}
}

// beltQuick fails unless the probe answered well under a second: the belt's arm (d) is a TRY-lock, so a lock that
// became a blocking one would wait for the locker (or for beltProbeTimeout, then 55P03).
func beltQuick(t *testing.T, took time.Duration, what string) {
	t.Helper()
	if took >= time.Second {
		t.Errorf("%s answered after %v; the busy arm refuses at once (pg_try_advisory_xact_lock_shared, never a wait)", what, took)
	}
}

// TestWeekLockBelt_TheBusyArmRefusesAtOnce is arm (d): while a locker's connection holds the venue unit's key
// EXCLUSIVE, a write that took no Hold is refused at once with state=busy -- a raw manual record as the owner and as
// tappa_app (tappa_hr_unit_week_open's try-lock), a raw history row as the owner and the real writers that hold no
// unit key: manual.Recorder.Within (no Hold; it has no product caller -- a claim's approval goes through WithinWeeks, which
// declares its weeks -- so it stands for any writer that reaches the belt undeclared) and DayCutoffs.SetPersonFrom with and without
// Go's check (the business-day writers take no key; their belt's try-lock is tappa_hr_weeks_open_from's). Each answers
// in under a second and writes nothing. CONTROL: the same records pass before the locker and after it lets go.
func TestWeekLockBelt_TheBusyArmRefusesAtOnce(t *testing.T) {
	w := newBeltWorld(t)
	at := time.Now().Add(-time.Minute).UTC().Truncate(time.Microsecond)
	recordWeek := workweek.WeekAt(at, w.zone)
	cutoffWeek := workweek.WeekOf(w.today.AddDays(-1))
	rec, err := manual.NewRecorder(w.data, w.trail, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	bare, checked := w.cutoffs(false), w.cutoffs(true)

	// CONTROL (and the pool's first connection, so no connect lands in a timed probe).
	beltPasses(t, w.ownerTry(beltManualSQL, w.tenant, w.person, w.venue, at, "in", w.admin), "CONTROL: the owner's manual record before the locker")
	beltPasses(t, w.appTry(beltManualSQL, w.tenant, w.person, w.venue, at, "in", w.admin), "CONTROL: tappa_app's manual record before the locker")
	before := w.cutoffRows()

	locker, err := pgx.Connect(w.ctx, w.ownerDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := locker.Close(context.Background()); err != nil {
			t.Logf("close the locker: %v", err)
		}
	}()
	ltx, err := locker.Begin(w.ctx)
	if err != nil {
		t.Fatal(err)
	}
	released := false
	defer func() {
		if !released {
			if err := ltx.Rollback(context.Background()); err != nil {
				t.Logf("release the locker: %v", err)
			}
		}
	}()
	if _, err := ltx.Exec(w.ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, w.key()); err != nil {
		t.Fatalf("PREMISE: the locker's exclusive key: %v", err)
	}

	raw := []struct {
		what  string
		probe func() error
		week  workweek.Week
	}{
		{"the owner's undeclared manual record", func() error {
			return w.ownerTry(beltManualSQL, w.tenant, w.person, w.venue, at, "in", w.admin)
		}, recordWeek},
		{"tappa_app's undeclared manual record", func() error {
			return w.appTry(beltManualSQL, w.tenant, w.person, w.venue, at, "in", w.admin)
		}, recordWeek},
		{"the owner's history row from today", func() error {
			return w.ownerTry(beltHistorySQL, w.tenant, w.person, w.today.String(), "08:00", w.admin)
		}, cutoffWeek},
	}
	for _, c := range raw {
		start := time.Now()
		err := c.probe()
		beltQuick(t, time.Since(start), c.what)
		week := c.week
		beltRefused(t, err, w, "busy", &week, c.what+" behind the locker's key")
	}

	writers := []struct {
		what  string
		write func(ctx context.Context) error
	}{
		{"manual.Recorder.Within (no Hold)", func(ctx context.Context) error {
			return rec.Within(ctx, w.tenant, w.person, func(ctx context.Context, tx pgx.Tx, write manual.Write) error {
				_, err := write(manual.Entry{TenantID: w.tenant, EmployeeID: w.person, EnteredBy: w.admin, Direction: manual.Out, At: at})
				return err
			})
		}},
		{"SetPersonFrom without Go's check", func(ctx context.Context) error { return w.setPersonFromIn(ctx, bare, w.today, 8*time.Hour) }},
		{"SetPersonFrom with Go's check", func(ctx context.Context) error { return w.setPersonFromIn(ctx, checked, w.today, 8*time.Hour) }},
	}
	for _, c := range writers {
		ctx, cancel := context.WithTimeout(w.ctx, 10*time.Second)
		start := time.Now()
		err := c.write(ctx)
		took := time.Since(start)
		cancel()
		beltQuick(t, took, c.what)
		if !errors.Is(err, tenant.ErrUnitBusy) {
			t.Errorf("%s behind the locker's key: %v, want ErrUnitBusy (the belt's state=busy)", c.what, err)
		}
	}
	if n := w.count(`SELECT count(*) FROM transactions WHERE tenant_id = $1 AND channel = 'manual'`, w.tenant); n != 0 {
		t.Errorf("%d manual records after the busy refusals, want 0", n)
	}
	if after := w.cutoffRows(); after != before {
		t.Errorf("the busy refusals left %+v, was %+v", after, before)
	}

	if err := ltx.Rollback(w.ctx); err != nil {
		t.Fatal(err)
	}
	released = true
	beltPasses(t, w.ownerTry(beltManualSQL, w.tenant, w.person, w.venue, at, "in", w.admin), "CONTROL: the owner's manual record after the locker let go")
	beltPasses(t, w.setPersonFrom(checked, w.today, 8*time.Hour), "CONTROL: SetPersonFrom with Go's check after the locker let go")
	if after := w.cutoffRows(); after.history != before.history+1 {
		t.Errorf("CONTROL: %d history rows after the written change, want %d", after.history, before.history+1)
	}
}

// TestWeekLockBelt_TheBusinessDaysReach drives the business-day belt (tappa_hr_day_cutoff_weeks_are_open: the history
// and the tiers coarse from D−1's week on through tappa_hr_weeks_open_from, an exception exact through
// tappa_hr_week_open(date)) with the real writers, each case in a business of its own. Each refusal is asked twice --
// with Go's check left out (only the belt can refuse; tenant.WeekBelt names its DETAIL) and as production wires it
// (worklock.CutoffCheck refuses first) -- and both name the same unit-week and write nothing. Raw INSERTs as the owner
// and as tappa_app meet the same belt.
func TestWeekLockBelt_TheBusinessDaysReach(t *testing.T) {
	refusedTwice := func(t *testing.T, w *beltWorld, week workweek.Week, what string, write func(c *tenant.DayCutoffs) error) {
		t.Helper()
		before := w.cutoffRows()
		dbErr := beltLockedAt(t, write(w.cutoffs(false)), w, week, what+", the belt alone")
		goErr := beltLockedAt(t, write(w.cutoffs(true)), w, week, what+", Go's check")
		beltSameAnswer(t, goErr, dbErr, what)
		if after := w.cutoffRows(); after != before {
			t.Errorf("%s: the refusals left %+v, was %+v", what, after, before)
		}
	}

	t.Run("a Monday's change from 05:00 to 08:00 reaches the week before", func(t *testing.T) {
		w := newBeltWorld(t)
		prev := w.this.Prev()
		d := w.this.Monday() // D−1 is the Sunday of prev
		w.lock(prev)
		refusedTwice(t, w, prev, "the person's history from this Monday", func(c *tenant.DayCutoffs) error {
			return w.setPersonFrom(c, d, 8*time.Hour)
		})
		beltRefused(t, w.ownerTry(beltHistorySQL, w.tenant, w.person, d.String(), "08:00", w.admin), w, "locked", &prev, "the owner's history row from this Monday")
		beltRefused(t, w.appTry(beltHistorySQL, w.tenant, w.person, d.String(), "08:00", w.admin), w, "locked", &prev, "tappa_app's history row from this Monday")
		// The exception's belt is exact: a Monday's checks the week before, a Tuesday's does not.
		refusedTwice(t, w, prev, "an exception on this Monday", func(c *tenant.DayCutoffs) error {
			return w.setException(c, d, 8*time.Hour)
		})
		before := w.cutoffRows()
		beltPasses(t, w.setException(w.cutoffs(false), d.AddDays(1), 8*time.Hour), "an exception on this Tuesday, the belt alone")
		if after := w.cutoffRows(); after.exceptions != before.exceptions+1 {
			t.Errorf("%d exceptions after this Tuesday's, want %d", after.exceptions, before.exceptions+1)
		}
	})

	t.Run("the business tier reaches a locked week in the future", func(t *testing.T) {
		w := newBeltWorld(t)
		future := w.this.Next().Next()
		w.lock(future)
		refusedTwice(t, w, future, "the business's cutoff from today", func(c *tenant.DayCutoffs) error {
			return w.setBusiness(c, 6*time.Hour)
		})
		beltRefused(t, w.ownerTry(beltTierSQL, w.tenant, w.today.String(), "06:00", w.admin), w, "locked", &future, "the owner's business tier row")
		beltRefused(t, w.appTry(beltTierSQL, w.tenant, w.today.String(), "06:00", w.admin), w, "locked", &future, "tappa_app's business tier row")
	})

	t.Run("a lock before the week of D-1 is not reached", func(t *testing.T) {
		w := newBeltWorld(t)
		lastWeek := w.this.Prev()
		twoBack := lastWeek.Prev()
		d := lastWeek.Monday().AddDays(1) // a Tuesday: D−1 is lastWeek's Monday
		w.lock(twoBack)
		before := w.cutoffRows()
		beltPasses(t, w.setPersonFrom(w.cutoffs(false), d, 8*time.Hour), "the history from last Tuesday, the belt alone")
		beltPasses(t, w.setPersonFrom(w.cutoffs(true), d, 9*time.Hour), "the history from last Tuesday, Go's check")
		if after := w.cutoffRows(); after.history != before.history+2 {
			t.Errorf("%d history rows after the two written changes, want %d", after.history, before.history+2)
		}
		beltPasses(t, w.ownerTry(beltHistorySQL, w.tenant, w.person, d.String(), "10:00", w.admin), "the owner's history row from last Tuesday")
		// CONTRAST: one day earlier, D−1 is a Sunday of the locked week.
		beltRefused(t, w.ownerTry(beltHistorySQL, w.tenant, w.person, lastWeek.Monday().String(), "10:00", w.admin), w, "locked", &twoBack,
			"the owner's history row from last Monday")
	})

	t.Run("a locked week past a later break is refused (the named over-refusal)", func(t *testing.T) {
		w := newBeltWorld(t)
		lastWeek := w.this.Prev()
		brk := lastWeek.Prev().Monday().AddDays(2) // Wednesday two weeks back: the person's own value changes there
		beltPasses(t, w.setPersonFrom(w.cutoffs(true), brk, 7*time.Hour), "PREMISE: the later break, written before any lock")
		w.lock(lastWeek)
		d := lastWeek.Prev().Prev().Monday().AddDays(2) // Wednesday three weeks back: its meaning ends at the break
		refusedTwice(t, w, lastWeek, "the history from three Wednesdays back", func(c *tenant.DayCutoffs) error {
			return w.setPersonFrom(c, d, 8*time.Hour)
		})
		beltRefused(t, w.ownerTry(beltHistorySQL, w.tenant, w.person, d.String(), "08:00", w.admin), w, "locked", &lastWeek,
			"the owner's history row from three Wednesdays back")
	})
}

// TestWeekLockBelt_E1PrimeLeaveInALockedWeek is E1/E1′ on leave (tappa_hr_leave_week_is_open): in a locked week a plan
// label is written (leave_records' WHEN origin <> 'shift_plan': as the owner and as tappa_app) and its Remove through
// the real leave.Service.Cancel is written (a planned label's cancellation passes the belt; Go holds nothing for it) --
// in a locked future week and in a locked past one;
// its confirmation is refused -- leave.Service.Confirm by Go, a raw 'submitted' step by the belt (owner and tappa_app);
// a Work Hours record is refused; the end of a CONFIRMED planned label (planned + submitted) is refused -- the owner's
// and tappa_app's raw 'cancelled' step by the belt, leave.Service.Cancel by Go. CONTROL: in an unlocked week the same
// chain (label, submitted, cancelled) is written, raw and through Cancel.
func TestWeekLockBelt_E1PrimeLeaveInALockedWeek(t *testing.T) {
	w := newBeltWorld(t)
	svc, err := leave.New(w.data, w.trail)
	if err != nil {
		t.Fatal(err)
	}
	locked := w.this.Next().Next() // a future week: tappa_app's plan lock (TS001) is open there
	open := locked.Next()
	label := func(day workweek.Date, asApp bool) (uuid.UUID, error) {
		var entry, id uuid.UUID
		if err := w.ownerTx(true, func(ctx context.Context, tx pgx.Tx) error {
			return tx.QueryRow(ctx, beltEntrySQL, w.tenant, w.venue, w.admin).Scan(&entry)
		}); err != nil {
			t.Fatalf("PREMISE: a plan entry: %v", err)
		}
		insert := func(ctx context.Context, tx pgx.Tx) error {
			return tx.QueryRow(ctx, beltLabelSQL, w.tenant, w.person, day.String(), w.venue, entry, w.admin).Scan(&id)
		}
		// The write first, then id: a return's operands are read left to right.
		var err error
		if asApp {
			err = w.appTx(true, insert)
		} else {
			err = w.ownerTx(true, insert)
		}
		return id, err
	}
	steps := func(record uuid.UUID) int {
		return w.count(`SELECT count(*) FROM leave_steps WHERE tenant_id = $1 AND record_id = $2`, w.tenant, record)
	}

	// The confirmed label, confirmed before the week is locked.
	confirmed, err := label(locked.Monday().AddDays(4), false)
	if err != nil {
		t.Fatalf("PREMISE: the label to confirm: %v", err)
	}
	if err := w.ownerTx(true, beltStatement(beltStepSQL, w.tenant, confirmed, "submitted", w.admin)); err != nil {
		t.Fatalf("PREMISE: its confirmation before the lock: %v", err)
	}
	w.lock(locked)

	// E1′: plan labels are written in the locked week.
	removable, err := label(locked.Monday().AddDays(2), false)
	beltPasses(t, err, "the owner's plan label in the locked week")
	confirmable, err := label(locked.Monday().AddDays(3), true)
	beltPasses(t, err, "tappa_app's plan label in the locked week")
	// E1: a Work Hours record is not.
	beltRefused(t, w.ownerTry(beltWorkHoursSQL, w.tenant, w.person, locked.Monday().AddDays(1).String(), w.admin), w, "locked", &locked,
		"the owner's Work Hours record in the locked week")
	beltRefused(t, w.appTry(beltWorkHoursSQL, w.tenant, w.person, locked.Monday().AddDays(1).String(), w.admin), w, "locked", &locked,
		"tappa_app's Work Hours record in the locked week")

	// E1′: the label's Remove, through the real writer.
	if removable != uuid.Nil {
		beltPasses(t, svc.Cancel(w.ctx, w.actor(), removable), "leave.Service.Cancel of a plan label in the locked week")
		if n := steps(removable); n != 1 {
			t.Errorf("%d steps on the removed label, want its one cancellation", n)
		}
	}
	// E1′ in the shape payroll meets it: last week locked, a label the plan left there (the owner's write: tappa_app's
	// plan lock, TS001, refuses a label in a week whose Monday has begun) and its Remove through the real writer.
	lastWeek := w.this.Prev()
	w.lock(lastWeek)
	past, err := label(lastWeek.Monday().AddDays(2), false)
	beltPasses(t, err, "the owner's plan label in last week, locked")
	if past != uuid.Nil {
		beltPasses(t, svc.Cancel(w.ctx, w.actor(), past), "leave.Service.Cancel of a plan label in last week, locked")
		if n := steps(past); n != 1 {
			t.Errorf("%d steps on last week's removed label, want its one cancellation", n)
		}
	}

	// E1: its confirmation is refused, by Go and by the belt.
	if confirmable != uuid.Nil {
		_, err := svc.Confirm(w.ctx, w.actor(), confirmable)
		beltLockedAt(t, err, w, locked, "leave.Service.Confirm of a plan label in the locked week")
		beltRefused(t, w.ownerTry(beltStepSQL, w.tenant, confirmable, "submitted", w.admin), w, "locked", &locked, "the owner's 'submitted' step in the locked week")
		beltRefused(t, w.appTry(beltStepSQL, w.tenant, confirmable, "submitted", w.admin), w, "locked", &locked, "tappa_app's 'submitted' step in the locked week")
		if n := steps(confirmable); n != 0 {
			t.Errorf("%d steps on the label after the refused confirmations, want 0", n)
		}
	}

	// E1: the end of a confirmed label is a figure the lock froze.
	beltRefused(t, w.ownerTry(beltStepSQL, w.tenant, confirmed, "cancelled", w.admin), w, "locked", &locked, "the owner's 'cancelled' step on a confirmed label")
	beltRefused(t, w.appTry(beltStepSQL, w.tenant, confirmed, "cancelled", w.admin), w, "locked", &locked, "tappa_app's 'cancelled' step on a confirmed label")
	beltLockedAt(t, svc.Cancel(w.ctx, w.actor(), confirmed), w, locked, "leave.Service.Cancel of a confirmed label in the locked week")
	if n := steps(confirmed); n != 1 {
		t.Errorf("%d steps on the confirmed label after the refused ends, want its one confirmation", n)
	}

	// CONTROL: the same chain in a week that is not locked.
	if err := w.ownerTx(false, func(ctx context.Context, tx pgx.Tx) error {
		var entry, id uuid.UUID
		if err := tx.QueryRow(ctx, beltEntrySQL, w.tenant, w.venue, w.admin).Scan(&entry); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, beltLabelSQL, w.tenant, w.person, open.Monday().AddDays(2).String(), w.venue, entry, w.admin).Scan(&id); err != nil {
			return err
		}
		for _, step := range []string{"submitted", "cancelled"} {
			if _, err := tx.Exec(ctx, beltStepSQL, w.tenant, id, step, w.admin); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Errorf("CONTROL: the owner's label, confirmation and end in an unlocked week: %v", err)
	}
	openConfirmed, err := label(open.Monday().AddDays(4), false)
	if err != nil {
		t.Fatalf("PREMISE: an unlocked week's label: %v", err)
	}
	if err := w.ownerTx(true, beltStatement(beltStepSQL, w.tenant, openConfirmed, "submitted", w.admin)); err != nil {
		t.Fatalf("PREMISE: its confirmation: %v", err)
	}
	beltPasses(t, svc.Cancel(w.ctx, w.actor(), openConfirmed), "CONTROL: leave.Service.Cancel of a confirmed label in an unlocked week")
	if n := steps(openConfirmed); n != 2 {
		t.Errorf("CONTROL: %d steps on the unlocked week's label, want its confirmation and its end", n)
	}
}

// TestWeekLockBelt_TheMondayBoundary: last week's Monday under the default 05:00 cutoff, the week before it locked.
// 03:00 belongs to Sunday's business day (the locked week), 06:00 to Monday's. With Hold's declaration (the real
// worklock.Hold over the real tenant.RecordWeeks, then a raw INSERT, as the owner and as tappa_app) 03:00 is refused and
// 06:00 is written; with NO declaration (arm (c): a writer that held nothing) both candidate weeks -- the local day's
// and the day before's -- are checked, so both are refused. The real writers: manual.Recorder.Record refuses 03:00 and
// writes 06:00; manual.Recorder.Within (no Hold) is refused at 06:30 by the belt.
func TestWeekLockBelt_TheMondayBoundary(t *testing.T) {
	w := newBeltWorld(t)
	monday := w.this.Prev().Monday()
	lockedWeek := w.this.Prev().Prev()
	w.lock(lockedWeek)
	early, late := w.local(monday, 3), w.local(monday, 6)

	weeksOf := func(at time.Time) []tenant.UnitWeek {
		var out []tenant.UnitWeek
		if err := w.appTx(false, func(ctx context.Context, tx pgx.Tx) error {
			var err error
			out, err = tenant.RecordWeeks(ctx, store.New(tx), w.tenant, tenant.Punch{EmployeeID: w.person, At: at})
			return err
		}); err != nil {
			t.Fatalf("PREMISE: the record's week: %v", err)
		}
		return out
	}
	for _, c := range []struct {
		at   time.Time
		want workweek.Week
		what string
	}{{early, lockedWeek, "03:00"}, {late, w.this.Prev(), "06:00"}} {
		if got := weeksOf(c.at); len(got) != 1 || got[0].Week != c.want || got[0].Unit.UnitText() != w.unit().UnitText() {
			t.Fatalf("PREMISE: Monday %s's unit-weeks are %+v, want the week of %s at the venue", c.what, got, c.want)
		}
	}

	declared := func(at time.Time) func(ctx context.Context, tx pgx.Tx) error {
		return func(ctx context.Context, tx pgx.Tx) error {
			weeks, err := tenant.RecordWeeks(ctx, store.New(tx), w.tenant, tenant.Punch{EmployeeID: w.person, At: at})
			if err != nil {
				return err
			}
			if _, err := worklock.Hold(ctx, tx, w.tenant, weeks); err != nil {
				return err
			}
			_, err = tx.Exec(ctx, beltManualSQL, w.tenant, w.person, w.venue, at, "in", w.admin)
			return err
		}
	}
	beltRefused(t, w.ownerTx(false, declared(early)), w, "locked", &lockedWeek, "the owner's declared record at Monday 03:00")
	beltRefused(t, w.appTx(false, declared(early)), w, "locked", &lockedWeek, "tappa_app's declared record at Monday 03:00")
	beltPasses(t, w.ownerTx(false, declared(late)), "the owner's declared record at Monday 06:00")
	beltPasses(t, w.appTx(false, declared(late)), "tappa_app's declared record at Monday 06:00")

	for _, at := range []struct {
		at   time.Time
		what string
	}{{early, "03:00"}, {late, "06:00"}} {
		beltRefused(t, w.ownerTry(beltManualSQL, w.tenant, w.person, w.venue, at.at, "in", w.admin), w, "locked", &lockedWeek,
			"the owner's undeclared record at Monday "+at.what)
		beltRefused(t, w.appTry(beltManualSQL, w.tenant, w.person, w.venue, at.at, "in", w.admin), w, "locked", &lockedWeek,
			"tappa_app's undeclared record at Monday "+at.what)
	}

	rec, err := manual.NewRecorder(w.data, w.trail, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	manuals := func() int {
		return w.count(`SELECT count(*) FROM transactions WHERE tenant_id = $1 AND channel = 'manual'`, w.tenant)
	}
	entry := func(at time.Time, d manual.Direction) manual.Entry {
		return manual.Entry{TenantID: w.tenant, EmployeeID: w.person, EnteredBy: w.admin, Direction: d, At: at}
	}
	_, err = rec.Record(w.ctx, entry(early, manual.In))
	beltLockedAt(t, err, w, lockedWeek, "manual.Recorder.Record at Monday 03:00")
	if n := manuals(); n != 0 {
		t.Errorf("%d manual records after the refusal, want 0", n)
	}
	_, err = rec.Record(w.ctx, entry(late, manual.In))
	beltPasses(t, err, "manual.Recorder.Record at Monday 06:00")
	if n := manuals(); n != 1 {
		t.Errorf("%d manual records after Monday 06:00's, want 1", n)
	}
	err = rec.Within(w.ctx, w.tenant, w.person, func(ctx context.Context, tx pgx.Tx, write manual.Write) error {
		_, err := write(entry(late.Add(30*time.Minute), manual.Out))
		return err
	})
	beltLockedAt(t, err, w, lockedWeek, "manual.Recorder.Within (undeclared) at Monday 06:30")
	if n := manuals(); n != 1 {
		t.Errorf("%d manual records after the undeclared refusal, want 1", n)
	}
}

// TestWeekLockBelt_ALockEventIsHeadOfficesAlone (M17-31 security LOW 2, work_week_lock_needs_head_office): as
// tappa_app, with the transaction marked by the event's own actor, a lock and an unlock event are refused when the
// actor is a branch manager ('locations' mode), a disabled owner or a login of another business -- the belt's own
// constraint name, nothing written. CONTROL: an active owner and an active head-office manager ('all' mode) pass
// (rolled back), and the owner session is not belted (the fixtures' lock events).
func TestWeekLockBelt_ALockEventIsHeadOfficesAlone(t *testing.T) {
	w := newBeltWorld(t)
	member := func(role, status, mode string, tenantID uuid.UUID) uuid.UUID {
		id := uuid.New()
		w.exec(`INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role, status, scope_mode) VALUES ($1, $2, 'M17-31 member', $3, $4, $5, $6, $7)`,
			id, tenantID, "wlh-"+id.String()[:12]+"@example.test", "$2a$12$"+strings.Repeat("h", 53), role, status, mode)
		return id
	}
	elsewhere := uuid.New()
	w.exec(`INSERT INTO tenants (id, name, vat_number, business_type, structure, timezone) VALUES ($1, 'm17-31 belts other', $2, 'restaurant', 'multi', 'Europe/Malta')`,
		elsewhere, "VAT-M1731H-"+elsewhere.String())
	branch := member("manager", "active", "locations", w.tenant)
	head := member("manager", "active", "all", w.tenant)
	disabled := member("owner", "disabled", "all", w.tenant)
	stranger := member("owner", "active", "all", elsewhere)
	week := w.this.Prev()
	insert := func(actor uuid.UUID, action string) error {
		return w.data.WithTenant(w.ctx, w.tenant, func(ctx context.Context, tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `SELECT set_config('tappa.admin_actor', $1, true), set_config('lock_timeout', $2, true)`,
				actor.String(), beltProbeTimeout); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO work_week_locks (tenant_id, location_id, department_id, week_start, action, actor_id) VALUES ($1, $2, NULL, $3::date, $4, $5)`,
				w.tenant, w.venue, week.Monday().String(), action, actor); err != nil {
				return err
			}
			return errBeltRollback
		})
	}
	events := func() int {
		return w.count(`SELECT count(*) FROM work_week_locks WHERE tenant_id = $1`, w.tenant)
	}
	before := events()
	for _, c := range []struct {
		who   string
		actor uuid.UUID
	}{{"a branch manager", branch}, {"a disabled owner", disabled}, {"another business's owner", stranger}} {
		for _, action := range []string{"lock", "unlock"} {
			err := insert(c.actor, action)
			var pg *pgconn.PgError
			if !errors.As(err, &pg) || pg.ConstraintName != "work_week_lock_needs_head_office" {
				t.Errorf("%s's %s event: %v, want the belt's work_week_lock_needs_head_office", c.who, action, err)
			}
		}
	}
	for _, c := range []struct {
		who   string
		actor uuid.UUID
	}{{"the owner", w.admin}, {"a head-office manager", head}} {
		for _, action := range []string{"lock", "unlock"} {
			if err := insert(c.actor, action); !errors.Is(err, errBeltRollback) {
				t.Errorf("CONTROL: %s's %s event: %v, want it written (then rolled back)", c.who, action, err)
			}
		}
	}
	if n := events(); n != before {
		t.Errorf("%d events written, want none", n-before)
	}
}
