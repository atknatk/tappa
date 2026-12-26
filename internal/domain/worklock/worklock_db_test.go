package worklock_test

// worklock_db_test.go -- M17-31 on real Postgres, through the domain: Hold takes the unit keys shared and returns the
// locked set without refusing; the lock writes its event, its sealed snapshot and its trail row in one transaction and
// is idempotent ("Already locked."); unlock is one step; only head office locks, and only with the switch and the
// figures' seam; a locker waits for a holder and a holder after a locker's key is ErrUnitBusy (5 s, never longer);
// a tap in a locked week is written and counted late; E1 through the writers -- a manual record, a void (single and in
// a batch) and a move are refused in a locked week.

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/domain/businessday"
	"github.com/atknatk/tappa/internal/domain/manual"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/void"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/worklock"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/store"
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

// countFreezer is the M17-32 seam's stand-in: every person of the membership with their raw rows seen and no minutes
// (the figures are M17-32's; this measures the snapshot's rows and seal, not a figure).
type countFreezer struct{}

func (countFreezer) Freeze(_ context.Context, _ *store.Queries, _ uuid.UUID, _ tenant.Unit, _ workweek.Week, people []workhours.Person) (worklock.Snapshot, error) {
	var s worklock.Snapshot
	for _, p := range people {
		s.People = append(s.People, worklock.SnapshotPerson{EmployeeID: p.EmployeeID, RowsSeen: int32(p.RowsSeen()), Home: p.Home})
	}
	return s, nil
}

type wlWorld struct {
	t             *testing.T
	ctx           context.Context
	data          *db.DB
	owner         *pgx.Conn
	ownerDSN      string
	trail         *audit.Recorder
	svc           *worklock.Service
	tenant, venue uuid.UUID
	own, head, br uuid.UUID
	person        uuid.UUID
	zone          *time.Location
	at            time.Time // a minute ago: the probes' moment
	week          workweek.Week
	unit          tenant.Unit
	on            bool
}

func newWLWorld(t *testing.T) *wlWorld {
	t.Helper()
	appDSN, ownerDSN := os.Getenv("DATABASE_URL"), os.Getenv("DATABASE_MIGRATE_URL")
	if appDSN == "" || ownerDSN == "" {
		dbenv.Skip(t, "DATABASE_URL and DATABASE_MIGRATE_URL are both required (real Postgres)")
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
	t.Cleanup(func() { _ = owner.Close(context.Background()) })
	w := &wlWorld{t: t, ctx: ctx, data: data, owner: owner, ownerDSN: ownerDSN, trail: trail, tenant: uuid.New(), on: true}
	if w.zone, err = time.LoadLocation("Europe/Malta"); err != nil {
		t.Fatal(err)
	}
	w.at = time.Now().Add(-time.Minute).UTC().Truncate(time.Microsecond)
	w.week = workweek.WeekAt(w.at, w.zone)
	w.exec(`INSERT INTO tenants (id, name, vat_number, business_type, structure, timezone) VALUES ($1, 'm17-31 week lock', $2, 'restaurant', 'multi', 'Europe/Malta')`,
		w.tenant, "VAT-M1731-"+w.tenant.String())
	if err := owner.QueryRow(ctx, `INSERT INTO locations (tenant_id, name) VALUES ($1, 'm17-31 venue') RETURNING id`, w.tenant).Scan(&w.venue); err != nil {
		t.Fatal(err)
	}
	w.unit = tenant.Unit{LocationID: w.venue}
	w.own, w.head = w.admin("owner", "all"), w.admin("manager", "all")
	w.br = w.admin("manager", "locations")
	w.person = w.employee()
	if w.svc, err = worklock.New(data, trail, func(id uuid.UUID) bool { return w.on && id == w.tenant }, countFreezer{}, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	return w
}

func (w *wlWorld) exec(sql string, args ...any) {
	w.t.Helper()
	if _, err := w.owner.Exec(w.ctx, sql, args...); err != nil {
		w.t.Fatalf("%s: %v", sql, err)
	}
}

func (w *wlWorld) count(sql string, args ...any) int {
	w.t.Helper()
	var n int
	if err := w.owner.QueryRow(w.ctx, sql, args...).Scan(&n); err != nil {
		w.t.Fatalf("%s: %v", sql, err)
	}
	return n
}

func (w *wlWorld) admin(role, mode string) uuid.UUID {
	w.t.Helper()
	id := uuid.New()
	w.exec(`INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role, status, scope_mode) VALUES ($1, $2, 'M17-31 Admin', $3, $4, $5, 'active', $6)`,
		id, w.tenant, "wl-"+id.String()[:12]+"@example.test", "$2a$12$"+strings.Repeat("h", 53), role, mode)
	if mode == "locations" {
		tx, err := w.owner.Begin(w.ctx)
		if err != nil {
			w.t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(w.ctx) }()
		if _, err := tx.Exec(w.ctx, `SELECT set_config('tappa.admin_actor', $1, true)`, w.own.String()); err != nil {
			w.t.Fatal(err)
		}
		if err := fixtures.GiveScope(w.ctx, tx, w.tenant, id, w.own, w.venue); err != nil {
			w.t.Fatal(err)
		}
		if err := tx.Commit(w.ctx); err != nil {
			w.t.Fatal(err)
		}
	}
	return id
}

// employee adds a person homed at the venue with a dated unit row from eight weeks back (the owner's backfill row).
func (w *wlWorld) employee() uuid.UUID {
	w.t.Helper()
	id := uuid.New()
	w.exec(`INSERT INTO employees (id, tenant_id, location_id, full_name, status, invited_at) VALUES ($1, $2, $3, 'M17-31 Person', 'active', now())`,
		id, w.tenant, w.venue)
	from := w.week.Monday().AddDays(-56)
	w.exec(`INSERT INTO employee_unit_assignments (tenant_id, employee_id, location_id, effective_from, source) VALUES ($1, $2, $3, $4::date, 'backfill')`,
		w.tenant, id, w.venue, from.String())
	return id
}

// tap writes a tap (qr) row of the person at the probes' moment, as the owner.
// ownerTx runs fn in one owner transaction in the business's context (app.tenant_id: punch_feed's rule) and marked
// with the head-office actor (tappa.admin_actor: a panel-sourced row's rule), then commits.
func (w *wlWorld) ownerTx(fn func(tx pgx.Tx) error) error {
	w.t.Helper()
	tx, err := w.owner.Begin(w.ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(w.ctx) }()
	if _, err := tx.Exec(w.ctx, `SELECT set_config('app.tenant_id', $1, true), set_config('tappa.admin_actor', $2, true)`,
		w.tenant.String(), w.own.String()); err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(w.ctx)
}

func (w *wlWorld) tap(conn *pgx.Conn) uuid.UUID {
	w.t.Helper()
	tx, err := conn.Begin(w.ctx)
	if err != nil {
		w.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(w.ctx) }()
	if _, err := tx.Exec(w.ctx, `SELECT set_config('app.tenant_id', $1, true)`, w.tenant.String()); err != nil {
		w.t.Fatal(err)
	}
	var id uuid.UUID
	if err := tx.QueryRow(w.ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type)
	                              VALUES ($1, $2, $3, $4, 'ok', 'qr', 'in') RETURNING id`, w.tenant, w.person, w.venue, w.at).Scan(&id); err != nil {
		w.t.Fatalf("a tap: %v", err)
	}
	if err := tx.Commit(w.ctx); err != nil {
		w.t.Fatal(err)
	}
	return id
}

func (w *wlWorld) lock() worklock.State {
	w.t.Helper()
	var st worklock.State
	retries := dbenv.RetryLockWait(w.t, "PREMISE: head office locks the week", worklock.ErrUnitBusy, func() error {
		var err error
		st, err = w.svc.Lock(w.ctx, testActor{w.tenant, w.head}, w.unit, w.week)
		return err
	})
	if retries > 0 {
		// Some callers assert this Lock's own success path (event, snapshot, trail): a lock timeout inside Lock itself
		// would be absorbed by the retry, so it is said out loud (not a failure: a parallel Down test is the usual cause).
		w.t.Logf("NOTE: head office's lock of the week was retried %d time(s) past a lock timeout", retries)
	}
	return st
}

// pinLastWeek moves the probes' moment to noon on the Wednesday of the week before (lastWeekNoon) and the world's week
// with it. The snapshot and the late counter read a row's business day (05:00 cutoff), so a tap at "a minute ago"
// between Monday 00:00 and 05:00 belongs to the previous week; a test that counts the locked week's rows (or writes into
// it) taps at a moment whose business day is its calendar day, whatever the clock says.
func (w *wlWorld) pinLastWeek() {
	w.t.Helper()
	week, at := w.lastWeekNoon()
	w.week, w.at = week, at.UTC()
}

// unitKey is the unit's advisory key, as 00161 and worklock.sql spell it.
func (w *wlWorld) unitKey() string { return "hr-unit:" + w.tenant.String() + ":" + w.unit.UnitText() }

// TestWorklockDB_HoldReturnsTheLockedSetAndRefusesNothing: Hold in an open week returns nothing, declares the set in the
// transaction and puts the lock_timeout back; in a locked week it returns that unit-week -- and the transaction goes on.
func TestWorklockDB_HoldReturnsTheLockedSetAndRefusesNothing(t *testing.T) {
	w := newWLWorld(t)
	set := []tenant.UnitWeek{{Unit: w.unit, Week: w.week}, {Unit: w.unit, Week: w.week.Next()}, {Unit: w.unit, Week: w.week}}
	hold := func() ([]tenant.UnitWeek, string, string) {
		var locked []tenant.UnitWeek
		var decl, timeout string
		if err := w.data.WithTenant(w.ctx, w.tenant, func(ctx context.Context, tx pgx.Tx) error {
			var err error
			if locked, err = worklock.Hold(ctx, tx, w.tenant, set); err != nil {
				return err
			}
			return tx.QueryRow(ctx, `SELECT current_setting('tappa.hr_unit_weeks'), current_setting('lock_timeout')`).Scan(&decl, &timeout)
		}); err != nil {
			t.Fatalf("Hold: %v", err)
		}
		return locked, decl, timeout
	}
	locked, decl, timeout := hold()
	if len(locked) != 0 {
		t.Errorf("Hold in an open week returned %v, want nothing", locked)
	}
	want := "#" + w.unit.UnitText() + ":" + w.week.Monday().String() + "," + w.unit.UnitText() + ":" + w.week.Next().Monday().String()
	if decl != want {
		t.Errorf("the declaration is %q, want %q (sorted, without repeats)", decl, want)
	}
	if timeout == "5s" {
		t.Errorf("lock_timeout is still Hold's 5s after it; want the previous value back")
	}
	w.lock()
	locked, _, _ = hold()
	if len(locked) != 1 || locked[0].Week != w.week || locked[0].Unit.UnitText() != w.unit.UnitText() {
		t.Errorf("Hold in a locked week returned %v, want the one locked unit-week", locked)
	}
}

// TestWorklockDB_AWaitAfterHoldKeepsItsOwnBound (M17-31 choice 6: "Bir test Hold'dan sonraki bir beklemenin 5 sn'ye
// bağlanmadığını ölçer"): a transaction whose lock_timeout is 8 s calls Hold, which binds its own statement to 5 s and
// puts 8 s back; a later wait on a key another connection holds for 6 s FROM THE MOMENT HOLD RETURNED then commits after
// more than 5 s, with no 55P03 -- Hold's bound would have refused it at 5 s. The holder's clock starts at Hold's return,
// not at its own lock, so the setup and Hold's own time (slow under CI load) do not eat into the measured wait.
func TestWorklockDB_AWaitAfterHoldKeepsItsOwnBound(t *testing.T) {
	w := newWLWorld(t)
	const held = 6 * time.Second
	key := "m17-31-after-hold:" + uuid.NewString()
	locker, err := pgx.Connect(w.ctx, w.ownerDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = locker.Close(context.Background()) }()
	ltx, err := locker.Begin(w.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ltx.Exec(w.ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, key); err != nil {
		_ = ltx.Rollback(context.Background())
		t.Fatal(err)
	}
	// The holder lets go `held` after Hold returned (armed), from its own goroutine; the test joins it (released) before
	// it touches ltx again, so -race sees the order the database alone would carry. arm also runs once the transaction
	// is over, so a call that failed before Hold still frees the holder.
	armed, released := make(chan struct{}), make(chan struct{})
	var once sync.Once
	arm := func() { once.Do(func() { close(armed) }) }
	go func() {
		defer close(released)
		select {
		case <-armed:
		case <-w.ctx.Done():
		}
		select {
		case <-time.After(held):
		case <-w.ctx.Done():
		}
		_ = ltx.Rollback(context.Background())
	}()
	var restored string
	var waited time.Duration
	err = w.data.WithTenant(w.ctx, w.tenant, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT set_config('lock_timeout', '8s', true)`); err != nil {
			return err
		}
		if _, err := worklock.Hold(ctx, tx, w.tenant, []tenant.UnitWeek{{Unit: w.unit, Week: w.week}}); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT current_setting('lock_timeout')`).Scan(&restored); err != nil {
			return err
		}
		arm()
		start := time.Now()
		_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, key)
		waited = time.Since(start)
		return err
	})
	arm()
	<-released
	if err != nil {
		t.Fatalf("the wait after Hold: %v (after %v), want it to wait out the holder", err, waited)
	}
	if restored != "8s" {
		t.Errorf("lock_timeout after Hold is %q, want the previous 8s back", restored)
	}
	if waited <= 5*time.Second {
		t.Errorf("the wait after Hold took %v, want more than Hold's 5s (the holder kept the key %v after Hold returned)", waited, held)
	}
}

// TestWorklockDB_TheLockWritesItsEventSnapshotAndTrail: the event, a snapshot person (the home person, their raw rows
// seen), the trail row (ids and a count, no name); a second lock is ErrAlreadyLocked and writes nothing; unlock writes
// its event and trail and the snapshot stays; a second unlock is ErrNotLocked.
func TestWorklockDB_TheLockWritesItsEventSnapshotAndTrail(t *testing.T) {
	w := newWLWorld(t)
	w.pinLastWeek()
	w.tap(w.owner)
	st := w.lock()
	if !st.Locked || st.LockID == uuid.Nil {
		t.Fatalf("the lock's state %+v", st)
	}
	if n := w.count(`SELECT count(*) FROM work_week_lock_people WHERE tenant_id = $1 AND lock_id = $2 AND employee_id = $3 AND rows_seen = 1 AND home`,
		w.tenant, st.LockID, w.person); n != 1 {
		t.Errorf("%d snapshot rows of the home person with one raw row seen, want 1", n)
	}
	var detail string
	if err := w.owner.QueryRow(w.ctx, `SELECT detail::text FROM audit_log WHERE tenant_id = $1 AND action = 'week.locked' AND target = $2`, w.tenant, st.LockID.String()).Scan(&detail); err != nil {
		t.Fatalf("the trail row: %v", err)
	}
	if !strings.Contains(detail, w.week.Monday().String()) || strings.Contains(detail, "M17-31 Person") || strings.Contains(detail, w.person.String()) {
		t.Errorf("the trail's detail %s: want the week, never the person", detail)
	}
	if _, err := w.svc.Lock(w.ctx, testActor{w.tenant, w.head}, w.unit, w.week); !errors.Is(err, worklock.ErrAlreadyLocked) {
		t.Errorf("a second lock: %v, want ErrAlreadyLocked", err)
	}
	if n := w.count(`SELECT count(*) FROM work_week_locks WHERE tenant_id = $1`, w.tenant); n != 1 {
		t.Errorf("%d events after the idempotent second lock, want 1", n)
	}
	dbenv.RetryLockWait(t, "unlock", worklock.ErrUnitBusy, func() error {
		_, err := w.svc.Unlock(w.ctx, testActor{w.tenant, w.head}, w.unit, w.week)
		return err
	})
	if _, err := w.svc.Unlock(w.ctx, testActor{w.tenant, w.head}, w.unit, w.week); !errors.Is(err, worklock.ErrNotLocked) {
		t.Errorf("a second unlock: %v, want ErrNotLocked", err)
	}
	if n := w.count(`SELECT count(*) FROM work_week_lock_people WHERE tenant_id = $1`, w.tenant); n != 1 {
		t.Errorf("%d snapshot rows after the unlock, want the lock's 1 (the snapshot stays)", n)
	}
	if n := w.count(`SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND action IN ('week.locked', 'week.unlocked')`, w.tenant); n != 2 {
		t.Errorf("%d trail rows, want the lock's and the unlock's", n)
	}
}

// TestWorklockDB_ARelockWritesANewSnapshotAndTheNewestIsRead (M17-31 Kabul 2, 3): lock, a late tap, unlock, lock again --
// two lock events and two snapshot sets; the first stays as it was (one raw row seen), the relock's holds the late tap
// (two), and the state reads the relock with nothing late.
func TestWorklockDB_ARelockWritesANewSnapshotAndTheNewestIsRead(t *testing.T) {
	w := newWLWorld(t)
	w.pinLastWeek()
	w.tap(w.owner)
	first := w.lock()
	w.tap(w.owner)
	if st, err := w.svc.StateOf(w.ctx, w.tenant, w.unit, w.week); err != nil || st.LockID != first.LockID || st.Late != 1 {
		t.Fatalf("PREMISE: after a late tap the state is %+v (%v), want the first lock with one late row", st, err)
	}
	dbenv.RetryLockWait(t, "unlock", worklock.ErrUnitBusy, func() error {
		_, err := w.svc.Unlock(w.ctx, testActor{w.tenant, w.head}, w.unit, w.week)
		return err
	})
	second := w.lock()
	if second.LockID == uuid.Nil || second.LockID == first.LockID {
		t.Fatalf("the relock's event %v, want a new one beside the first lock's %v", second.LockID, first.LockID)
	}
	for _, c := range []struct {
		name string
		lock uuid.UUID
		seen int
	}{
		{"the first lock's snapshot stays as it was", first.LockID, 1},
		{"the relock's snapshot holds the late tap", second.LockID, 2},
	} {
		if n := w.count(`SELECT count(*) FROM work_week_lock_people WHERE tenant_id = $1 AND lock_id = $2 AND employee_id = $3 AND rows_seen = $4 AND home`,
			w.tenant, c.lock, w.person, c.seen); n != 1 {
			t.Errorf("%s: %d home rows with %d raw rows seen, want 1", c.name, n, c.seen)
		}
	}
	if n := w.count(`SELECT count(*) FROM work_week_locks WHERE tenant_id = $1 AND action = 'lock'`, w.tenant); n != 2 {
		t.Errorf("%d lock events, want 2", n)
	}
	st, err := w.svc.StateOf(w.ctx, w.tenant, w.unit, w.week)
	if err != nil {
		t.Fatal(err)
	}
	if !st.Locked || st.LockID != second.LockID || st.Late != 0 {
		t.Errorf("the state after the relock: %+v, want the relock (%v) with nothing late", st, second.LockID)
	}
}

// TestWorklockDB_OnlyHeadOfficeLocksAndOnlyWhenAvailable: a branch manager is ErrNotAllowed; the switch off and a
// missing Freezer (M17-32's seam) are ErrNotAvailable; none writes an event.
func TestWorklockDB_OnlyHeadOfficeLocksAndOnlyWhenAvailable(t *testing.T) {
	w := newWLWorld(t)
	if _, err := w.svc.Lock(w.ctx, testActor{w.tenant, w.br}, w.unit, w.week); !errors.Is(err, worklock.ErrNotAllowed) {
		t.Errorf("a branch manager's lock: %v, want ErrNotAllowed", err)
	}
	w.on = false
	if _, err := w.svc.Lock(w.ctx, testActor{w.tenant, w.head}, w.unit, w.week); !errors.Is(err, worklock.ErrNotAvailable) {
		t.Errorf("a lock with the switch off: %v, want ErrNotAvailable", err)
	}
	w.on = true
	bare, err := worklock.New(w.data, w.trail, func(uuid.UUID) bool { return true }, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bare.Lock(w.ctx, testActor{w.tenant, w.head}, w.unit, w.week); !errors.Is(err, worklock.ErrNotAvailable) {
		t.Errorf("a lock with no figures yet: %v, want ErrNotAvailable", err)
	}
	if n := w.count(`SELECT count(*) FROM work_week_locks WHERE tenant_id = $1`, w.tenant); n != 0 {
		t.Errorf("%d events after three refused locks, want 0", n)
	}
}

// TestWorklockDB_ALockerWaitsForAHolderAndAHolderAfterALockerIsBusy (choice 10, the named cost "kilitleme yönetici
// yazmalarını bekletir"): with a writer's Hold open, the lock waits on the unit key (pg_locks) and finishes once the
// writer commits; with a locker's exclusive key held, Hold answers ErrUnitBusy within its 5 s and no later.
func TestWorklockDB_ALockerWaitsForAHolderAndAHolderAfterALockerIsBusy(t *testing.T) {
	w := newWLWorld(t)
	release, held, holderDone := make(chan struct{}), make(chan error, 1), make(chan error, 1)
	go func() {
		holderDone <- w.data.WithTenant(w.ctx, w.tenant, func(ctx context.Context, tx pgx.Tx) error {
			_, err := worklock.Hold(ctx, tx, w.tenant, []tenant.UnitWeek{{Unit: w.unit, Week: w.week}})
			held <- err
			if err != nil {
				return err
			}
			<-release
			return nil
		})
	}()
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	if err := <-held; err != nil {
		t.Fatalf("the writer's Hold: %v", err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := w.svc.Lock(w.ctx, testActor{w.tenant, w.head}, w.unit, w.week)
		done <- err
	}()
	for deadline := time.Now().Add(20 * time.Second); ; {
		if w.count(`SELECT count(*) FROM pg_locks WHERE locktype = 'advisory' AND NOT granted AND mode = 'ExclusiveLock'
		             AND ((classid::bigint << 32) | objid::bigint) = hashtextextended($1, 0)`, w.unitKey()) == 1 {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("the lock finished without waiting for the writer: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("the lock never waited on the unit key")
		}
		time.Sleep(20 * time.Millisecond)
	}
	close(release)
	if err := <-holderDone; err != nil {
		t.Fatalf("the writer's commit: %v", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("the lock after the writer's commit: %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the lock did not finish after the writer's commit")
	}

	locker, err := pgx.Connect(w.ctx, w.ownerDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = locker.Close(context.Background()) }()
	ltx, err := locker.Begin(w.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ltx.Rollback(w.ctx) }()
	if _, err := ltx.Exec(w.ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, w.unitKey()); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	err = w.data.WithTenant(w.ctx, w.tenant, func(ctx context.Context, tx pgx.Tx) error {
		_, err := worklock.Hold(ctx, tx, w.tenant, []tenant.UnitWeek{{Unit: w.unit, Week: w.week}})
		return err
	})
	if !errors.Is(err, worklock.ErrUnitBusy) {
		t.Errorf("Hold behind a locker's key: %v, want ErrUnitBusy", err)
	}
	if took := time.Since(start); took < 4*time.Second || took > 15*time.Second {
		t.Errorf("Hold waited %v behind the locker, want about its 5 s", took)
	}
}

// TestWorklockDB_ATapIsWrittenWhileTheWeekIsLockedOrBeingLocked (§4.6, "beklemez"): with the locker's exclusive key
// held, a tap of the unit's week is written at once; in the locked week it is written and the late counter counts it.
func TestWorklockDB_ATapIsWrittenWhileTheWeekIsLockedOrBeingLocked(t *testing.T) {
	w := newWLWorld(t)
	w.pinLastWeek()
	locker, err := pgx.Connect(w.ctx, w.ownerDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = locker.Close(context.Background()) }()
	ltx, err := locker.Begin(w.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ltx.Exec(w.ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, w.unitKey()); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	w.tap(w.owner)
	t.Logf("tap took %v", time.Since(start))
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("a tap waited %v behind the locker's key; the tap waits on no unit key", took)
	}
	if err := ltx.Rollback(w.ctx); err != nil {
		t.Fatal(err)
	}
	w.lock()
	w.tap(w.owner)
	st, err := w.svc.StateOf(w.ctx, w.tenant, w.unit, w.week)
	if err != nil {
		t.Fatal(err)
	}
	if !st.Locked || st.Late != 1 {
		t.Errorf("the state after a tap in the locked week: %+v, want locked and one late row", st)
	}
}

// TestWorklockDB_E1_TheWritersRefuseALockedWeek: in the locked week a manual record is ErrWeekLocked and writes
// nothing; a void alone is ErrWeekLocked, in a batch its row is 'failed: week locked' and the other record's void is
// written; CONTROL: after the unlock the manual record is written.
func TestWorklockDB_E1_TheWritersRefuseALockedWeek(t *testing.T) {
	w := newWLWorld(t)
	w.pinLastWeek()
	rec, err := manual.NewRecorder(w.data, w.trail, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	voids, err := void.New(w.data, w.trail, func(id uuid.UUID) bool { return id == w.tenant }, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	inWeek := w.tap(w.owner)
	lastWeek := w.at.AddDate(0, 0, -7)
	var outside uuid.UUID
	if err := w.ownerTx(func(tx pgx.Tx) error {
		return tx.QueryRow(w.ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type)
		                           VALUES ($1, $2, $3, $4, 'ok', 'qr', 'in') RETURNING id`, w.tenant, w.person, w.venue, lastWeek).Scan(&outside)
	}); err != nil {
		t.Fatalf("a tap of last week: %v", err)
	}
	w.lock()
	entry := manual.Entry{TenantID: w.tenant, EmployeeID: w.person, EnteredBy: w.head, Direction: manual.Out, At: w.at.Add(30 * time.Second)}
	if _, err := rec.Record(w.ctx, entry); !errors.Is(err, tenant.ErrWeekLocked) {
		t.Errorf("a manual record in the locked week: %v, want ErrWeekLocked", err)
	}
	if n := w.count(`SELECT count(*) FROM transactions WHERE tenant_id = $1 AND channel = 'manual'`, w.tenant); n != 0 {
		t.Errorf("%d manual rows after the refusal, want 0", n)
	}
	if _, err := voids.Void(w.ctx, testActor{w.tenant, w.head}, inWeek, "typed twice"); !errors.Is(err, tenant.ErrWeekLocked) {
		t.Errorf("a void in the locked week: %v, want ErrWeekLocked", err)
	}
	rows, err := voids.VoidMany(w.ctx, testActor{w.tenant, w.head}, void.Request{IDs: []uuid.UUID{inWeek, outside}, Reason: "typed twice"})
	if err != nil {
		t.Fatalf("a batch across the locked week: %v", err)
	}
	if len(rows) != 2 || rows[0].Class != void.ClassWeekLocked || rows[1].Class != void.ClassVoided {
		t.Errorf("the batch's rows %+v, want [week locked, voided]", rows)
	}
	dbenv.RetryLockWait(t, "unlock", worklock.ErrUnitBusy, func() error {
		_, err := w.svc.Unlock(w.ctx, testActor{w.tenant, w.head}, w.unit, w.week)
		return err
	})
	if _, err := rec.Record(w.ctx, entry); err != nil {
		t.Errorf("CONTROL: the manual record after the unlock: %v", err)
	}
}

// wlMoveClearOfMonday is how far from Malta's Monday 00:00 TestWorklockDB_E1_AMoveIntoALockedWeekIsRefused starts
// (fixtures.StayClearOf).
const wlMoveClearOfMonday = 2 * time.Minute

// TestWorklockDB_E1_AMoveIntoALockedWeekIsRefused: a move's unit row counts from next Monday; with that week locked in
// the person's old unit the move is ErrWeekLocked and changes nothing -- neither the profile nor the unit history.
// CONTROL: unlocked, the same move is written.
func TestWorklockDB_E1_AMoveIntoALockedWeekIsRefused(t *testing.T) {
	// The test's next week (the one it locks) and the move's own next Monday must be one week: a run across Malta's
	// Monday 00:00 would lock one week and move into the next. The test is a world, a lock, two moves and an unlock.
	malta, err := time.LoadLocation("Europe/Malta")
	if err != nil {
		t.Fatal(err)
	}
	if waited := fixtures.StayClearOf(fixtures.Monday, wlMoveClearOfMonday, malta); waited > 0 {
		t.Logf("waited %v past Malta's Monday 00:00", waited)
	}
	w := newWLWorld(t)
	var other uuid.UUID
	if err := w.owner.QueryRow(w.ctx, `INSERT INTO locations (tenant_id, name) VALUES ($1, 'm17-31 other venue') RETURNING id`, w.tenant).Scan(&other); err != nil {
		t.Fatal(err)
	}
	staff, err := tenant.NewStaff(w.data, w.trail, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	staff.HoldWeeks(worklock.Holder{})
	next := workweek.TransferWeek(workweek.DateIn(time.Now(), w.zone))
	dbenv.RetryLockWait(t, "PREMISE: lock next week", worklock.ErrUnitBusy, func() error {
		_, err := w.svc.Lock(w.ctx, testActor{w.tenant, w.head}, w.unit, next)
		return err
	})
	move := tenant.MoveCommand{TenantID: w.tenant, EmployeeID: w.person, ActorID: w.own, Actor: testActor{w.tenant, w.own}, LocationID: other}
	if _, err := staff.Move(w.ctx, move); !errors.Is(err, tenant.ErrWeekLocked) {
		t.Errorf("a move into the locked week: %v, want ErrWeekLocked", err)
	}
	if n := w.count(`SELECT count(*) FROM employees WHERE id = $1 AND location_id = $2`, w.person, w.venue); n != 1 {
		t.Error("the refused move changed the person's venue")
	}
	if n := w.count(`SELECT count(*) FROM employee_unit_assignments WHERE tenant_id = $1 AND employee_id = $2`, w.tenant, w.person); n != 1 {
		t.Errorf("%d unit rows after the refused move, want the one", n)
	}
	dbenv.RetryLockWait(t, "unlock next week", worklock.ErrUnitBusy, func() error {
		_, err := w.svc.Unlock(w.ctx, testActor{w.tenant, w.head}, w.unit, next)
		return err
	})
	if _, err := staff.Move(w.ctx, move); err != nil {
		t.Errorf("CONTROL: the move after the unlock: %v", err)
	}
}

// TestWorklockDB_TheCutoffCheckIsChoice11sSet: the business-day writers' check (CutoffCheck, the M17-28 review's B1)
// refuses exactly choice 11's set -- 00161's belt's -- around one locked venue-unit week: a department tier only its own
// unit (neither a department of the locked venue nor one elsewhere is refused), a branch tier its venue's units, the
// business every unit, a person only their own units (today's and any they move into later), each from the week of
// Day−1 on (next Monday's write reaches the locked week through its Sunday); an exception its day's week and, on a
// Monday, the week before.
func TestWorklockDB_TheCutoffCheckIsChoice11sSet(t *testing.T) {
	w := newWLWorld(t)
	var v2, inVenue, elsewhere uuid.UUID
	if err := w.owner.QueryRow(w.ctx, `INSERT INTO locations (tenant_id, name) VALUES ($1, 'm17-31 second') RETURNING id`, w.tenant).Scan(&v2); err != nil {
		t.Fatal(err)
	}
	for _, d := range []struct {
		venue uuid.UUID
		out   *uuid.UUID
	}{{w.venue, &inVenue}, {v2, &elsewhere}} {
		if err := w.owner.QueryRow(w.ctx, `INSERT INTO departments (tenant_id, location_id, name) VALUES ($1, $2, 'm17-31 dept') RETURNING id`,
			w.tenant, d.venue).Scan(d.out); err != nil {
			t.Fatal(err)
		}
	}
	homedAt := func(venue uuid.UUID) uuid.UUID {
		id := uuid.New()
		w.exec(`INSERT INTO employees (id, tenant_id, location_id, full_name, status, invited_at) VALUES ($1, $2, $3, 'M17-31 Person', 'active', now())`,
			id, w.tenant, venue)
		w.exec(`INSERT INTO employee_unit_assignments (tenant_id, employee_id, location_id, effective_from, source) VALUES ($1, $2, $3, $4::date, 'backfill')`,
			w.tenant, id, venue, w.week.Monday().AddDays(-56).String())
		return id
	}
	other := homedAt(v2)
	mover := homedAt(v2)
	if err := w.ownerTx(func(tx pgx.Tx) error {
		_, err := tx.Exec(w.ctx, `INSERT INTO employee_unit_assignments (tenant_id, employee_id, location_id, effective_from, created_by) VALUES ($1, $2, $3, $4::date, $5)`,
			w.tenant, mover, w.venue, w.week.Monday().AddDays(14).String(), w.own)
		return err
	}); err != nil {
		t.Fatalf("the mover's move: %v", err)
	}
	w.lock()

	inWeek := w.week.Monday().AddDays(2)
	nextMonday := w.week.Monday().AddDays(7)
	person := func(kind tenant.LockKind, id uuid.UUID, day workweek.Date) tenant.LockAsk {
		p := id
		return tenant.LockAsk{TenantID: w.tenant, Kind: kind, Level: tenant.CutoffPerson, Subject: id, EmployeeID: &p, Day: day,
			Reach: businessday.Reach{From: day, Open: true}, Heirs: []uuid.UUID{id}}
	}
	tier := func(level tenant.CutoffLevel, subject uuid.UUID) tenant.LockAsk {
		return tenant.LockAsk{TenantID: w.tenant, Kind: tenant.LockTier, Level: level, Subject: subject, Day: inWeek,
			Reach: businessday.Reach{From: inWeek, Open: true}}
	}
	tests := []struct {
		name   string
		ask    tenant.LockAsk
		locked bool
	}{
		{"a department of the locked venue is another unit", tier(tenant.CutoffDepartment, inVenue), false},
		{"a department elsewhere", tier(tenant.CutoffDepartment, elsewhere), false},
		{"the locked venue's branch", tier(tenant.CutoffBranch, w.venue), true},
		{"another branch", tier(tenant.CutoffBranch, v2), false},
		{"the business", tier(tenant.CutoffBusiness, w.tenant), true},
		{"the locked unit's person", person(tenant.LockPerson, w.person, inWeek), true},
		{"a person of another unit", person(tenant.LockPerson, other, inWeek), false},
		{"a person who moves into the locked unit later", person(tenant.LockPerson, mover, inWeek), true},
		{"next Monday reaches the locked week through its Sunday", person(tenant.LockPerson, w.person, nextMonday), true},
		{"next Tuesday does not", person(tenant.LockPerson, w.person, nextMonday.AddDays(1)), false},
		{"an exception in the locked week", person(tenant.LockException, w.person, inWeek), true},
		{"an exception on next Monday checks the week before", person(tenant.LockException, w.person, nextMonday), true},
		{"an exception next Tuesday", person(tenant.LockException, w.person, nextMonday.AddDays(1)), false},
		{"an exception of another unit's person", person(tenant.LockException, other, inWeek), false},
	}
	type probe = struct {
		name   string
		ask    tenant.LockAsk
		locked bool
	}
	check := func(phase string, tests []probe) {
		for _, tc := range tests {
			err := w.data.WithTenant(w.ctx, w.tenant, func(ctx context.Context, tx pgx.Tx) error {
				return worklock.CutoffCheck(ctx, tx, tc.ask)
			})
			if got := errors.Is(err, tenant.ErrWeekLocked); got != tc.locked || (err != nil && !got) {
				t.Errorf("%s, %s: %v; want locked=%v", phase, tc.name, err, tc.locked)
			}
		}
	}
	check("the venue unit locked", tests)

	// The department side: the same week of the (venue, department) unit locked too -- its tier is refused, a department
	// elsewhere still is not.
	depUnit := tenant.Unit{LocationID: w.venue, DepartmentID: &inVenue}
	dbenv.RetryLockWait(t, "PREMISE: head office locks the department unit's week", worklock.ErrUnitBusy, func() error {
		_, err := w.svc.Lock(w.ctx, testActor{w.tenant, w.head}, depUnit, w.week)
		return err
	})
	check("both units locked", []probe{
		{"the locked department's tier", tier(tenant.CutoffDepartment, inVenue), true},
		{"a department elsewhere", tier(tenant.CutoffDepartment, elsewhere), false},
	})

	// Only the department unit locked: the branch tier still reaches it (a branch's units are the venue AND its
	// departments); the venue unit's own person is no longer refused.
	dbenv.RetryLockWait(t, "PREMISE: head office unlocks the venue unit's week", worklock.ErrUnitBusy, func() error {
		_, err := w.svc.Unlock(w.ctx, testActor{w.tenant, w.head}, w.unit, w.week)
		return err
	})
	check("only the department unit locked", []probe{
		{"the venue's branch reaches its department's unit", tier(tenant.CutoffBranch, w.venue), true},
		{"the locked department's tier", tier(tenant.CutoffDepartment, inVenue), true},
		{"a department elsewhere", tier(tenant.CutoffDepartment, elsewhere), false},
		{"another branch", tier(tenant.CutoffBranch, v2), false},
		{"the business reaches every unit, a department's alone included", tier(tenant.CutoffBusiness, w.tenant), true},
		{"the venue unit's person, its week open", person(tenant.LockPerson, w.person, inWeek), false},
	})
}
