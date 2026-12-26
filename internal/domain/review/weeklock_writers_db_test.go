package review

// weeklock_writers_db_test.go -- M17-31 choice 9 for the decision of a flagged record (Reviewer.Record), on real
// Postgres through the domain: in a locked unit-week the decision of a flagged tap and of a flagged manual record is
// tenant.ErrWeekLocked and writes nothing (no decision row, no review.recorded or review.refused row); and the order
// pin -- another branch's record in a locked week is ErrNotReviewable (the "gone" answer), never ErrWeekLocked.
//
// The week is locked through the real lock (worklock.Service.Lock) with a numbers-only stand-in for M17-32's figures,
// as worklock_db_test.go does. The records sit at noon on the Wednesday of last week in the business's zone, so no
// business-day cutoff and no Monday boundary moves them out of the locked week.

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

	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/worklock"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/store"
	"github.com/atknatk/tappa/test/dbenv"
)

// wlActor is a verified actor of its own business: it marks the transaction the way adminauth.Actor does (a _test.go
// may set the marker -- redline R5d).
type wlActor struct{ tenant, admin uuid.UUID }

func (a wlActor) TenantID() uuid.UUID    { return a.tenant }
func (a wlActor) AdminUserID() uuid.UUID { return a.admin }
func (a wlActor) Mark(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `SELECT set_config('tappa.admin_actor', $1, true)`, a.admin.String())
	return err
}

// wlFreezer stands in for M17-32's figures: every person of the membership with their raw rows seen, no minutes.
type wlFreezer struct{}

func (wlFreezer) Freeze(_ context.Context, _ *store.Queries, _ uuid.UUID, _ tenant.Unit, _ workweek.Week, people []workhours.Person) (worklock.Snapshot, error) {
	var s worklock.Snapshot
	for _, p := range people {
		s.People = append(s.People, worklock.SnapshotPerson{EmployeeID: p.EmployeeID, RowsSeen: int32(p.RowsSeen()), Home: p.Home})
	}
	return s, nil
}

// weekLocks is the world's lock service (the parity switch on for this business alone).
func (w *rvWorld) weekLocks() *worklock.Service {
	w.t.Helper()
	trail, err := audit.New(w.data)
	if err != nil {
		w.t.Fatal(err)
	}
	svc, err := worklock.New(w.data, trail, func(id uuid.UUID) bool { return id == w.tenant }, wlFreezer{}, slog.New(slog.DiscardHandler))
	if err != nil {
		w.t.Fatal(err)
	}
	return svc
}

// lastWeek is the week before this one in the business's zone (the world's default, Europe/Malta) and noon on its
// Wednesday.
func (w *rvWorld) lastWeek() (workweek.Week, time.Time) {
	w.t.Helper()
	zone, err := time.LoadLocation("Europe/Malta")
	if err != nil {
		w.t.Fatal(err)
	}
	wk := workweek.WeekAt(time.Now(), zone).Prev()
	return wk, workweek.StartOfDay(wk.Monday().AddDays(2), zone).Add(12 * time.Hour)
}

// homeUnit gives person a dated home unit at venue from long before the test's weeks (the owner's backfill row).
func (w *rvWorld) homeUnit(person, venue uuid.UUID) {
	w.t.Helper()
	w.exec(`INSERT INTO employee_unit_assignments (tenant_id, employee_id, location_id, effective_from, source) VALUES ($1, $2, $3, '2020-01-06', 'backfill')`,
		w.tenant, person, venue)
}

// flaggedAt writes a flagged record of person at venue at `at`: a tap (qr) when by is uuid.Nil, else a manual one
// entered by by.
func (w *rvWorld) flaggedAt(person, venue, by uuid.UUID, at time.Time) uuid.UUID {
	w.t.Helper()
	var id uuid.UUID
	var err error
	if by == uuid.Nil {
		err = w.owner.QueryRow(w.ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type)
		                               VALUES ($1, $2, $3, $4, 'flag', 'qr', 'in') RETURNING id`, w.tenant, person, venue, at).Scan(&id)
	} else {
		err = w.owner.QueryRow(w.ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type, entered_by, trust)
		                               VALUES ($1, $2, $3, $4, 'flag', 'manual', 'in', $5, 20) RETURNING id`, w.tenant, person, venue, at, by).Scan(&id)
	}
	if err != nil {
		w.t.Fatalf("a flagged record: %v", err)
	}
	return id
}

// reviewTrail is the business's review.recorded and review.refused rows.
func (w *rvWorld) reviewTrail() int {
	w.t.Helper()
	var n int
	if err := w.owner.QueryRow(w.ctx, `SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND action IN ($2, $3)`, w.tenant, Action, ActionRefused).Scan(&n); err != nil {
		w.t.Fatal(err)
	}
	return n
}

// TestWeekLockDB_ADecisionInALockedWeekIsRefused (choice 9's "dokunuş ve manuel flag kararı"): head office decides a
// flagged tap (approve and reject) and a flagged manual record in a locked unit-week -- each is ErrWeekLocked, and no
// decision row and no trail row is written. CONTROL: after the unlock the tap's decision is written.
func TestWeekLockDB_ADecisionInALockedWeekIsRefused(t *testing.T) {
	w := newRVWorld(t)
	owner := w.admin("owner", "all", "active")
	head := w.admin("manager", "all", "active")
	person := w.person(uuid.Nil)
	w.homeUnit(person, w.venue)
	week, noon := w.lastWeek()
	tapped := w.flaggedAt(person, w.venue, uuid.Nil, noon)
	typed := w.flaggedAt(person, w.venue, owner, noon.Add(time.Hour))
	locks := w.weekLocks()
	unit := tenant.Unit{LocationID: w.venue}
	dbenv.RetryLockWait(t, "PREMISE: head office locks the week", worklock.ErrUnitBusy, func() error {
		_, err := locks.Lock(w.ctx, wlActor{w.tenant, head}, unit, week)
		return err
	})
	trail := w.reviewTrail()

	for _, c := range []struct {
		what    string
		record  uuid.UUID
		outcome Outcome
		manual  bool
	}{
		{"approve the flagged tap", tapped, Approved, false},
		{"reject the flagged tap", tapped, Rejected, false},
		{"approve the flagged manual record", typed, Approved, true},
		{"reject the flagged manual record", typed, Rejected, true},
	} {
		if err := w.decide(c.record, head, c.outcome, c.manual); !errors.Is(err, tenant.ErrWeekLocked) {
			t.Errorf("%s in the locked week: %v, want ErrWeekLocked", c.what, err)
		}
		if d := w.decisions(c.record); d != 0 {
			t.Errorf("%s: %d decisions written, want 0", c.what, d)
		}
	}
	if n := w.reviewTrail(); n != trail {
		t.Errorf("the refusals wrote %d review trail rows, want none", n-trail)
	}

	dbenv.RetryLockWait(t, "unlock", worklock.ErrUnitBusy, func() error {
		_, err := locks.Unlock(w.ctx, wlActor{w.tenant, head}, unit, week)
		return err
	})
	if err := w.decide(tapped, head, Approved, false); err != nil {
		t.Errorf("CONTROL: the tap's decision after the unlock: %v", err)
	}
	if d := w.decisions(tapped); d != 1 {
		t.Errorf("CONTROL: %d decisions after the unlock, want 1", d)
	}
}

// TestWeekLockDB_AnotherBranchsRecordInALockedWeekIsNotReviewable (choice 9: the week step after the record's scope):
// a branch manager of another venue decides a flagged record of the world's venue in a locked week -- ErrNotReviewable
// for both outcomes (a record that does not exist answers the same), never ErrWeekLocked, and nothing is written.
// CONTROL: head office's decision of the same record is ErrWeekLocked.
func TestWeekLockDB_AnotherBranchsRecordInALockedWeekIsNotReviewable(t *testing.T) {
	w := newRVWorld(t)
	owner := w.admin("owner", "all", "active")
	head := w.admin("manager", "all", "active")
	var other uuid.UUID
	if err := w.owner.QueryRow(w.ctx, `INSERT INTO locations (tenant_id, name) VALUES ($1, 'm17-31 other branch') RETURNING id`, w.tenant).Scan(&other); err != nil {
		t.Fatal(err)
	}
	branch := uuid.New()
	w.exec(`INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role, status, scope_mode) VALUES ($1, $2, 'M17-31', $3, $4, 'manager', 'active', 'locations')`,
		branch, w.tenant, "rv-"+branch.String()[:12]+"@example.test", "$2a$12$"+strings.Repeat("h", 53))
	if err := giveScopeAs(w.ctx, w.owner, w.tenant, branch, owner, other); err != nil {
		t.Fatal(err)
	}
	person := w.person(uuid.Nil)
	w.homeUnit(person, w.venue)
	week, noon := w.lastWeek()
	record := w.flaggedAt(person, w.venue, uuid.Nil, noon)
	dbenv.RetryLockWait(t, "PREMISE: head office locks the week", worklock.ErrUnitBusy, func() error {
		_, err := w.weekLocks().Lock(w.ctx, wlActor{w.tenant, head}, tenant.Unit{LocationID: w.venue}, week)
		return err
	})
	trail := w.reviewTrail()

	for _, o := range []Outcome{Approved, Rejected} {
		err := w.decide(record, branch, o, false)
		if !errors.Is(err, ErrNotReviewable) || errors.Is(err, tenant.ErrWeekLocked) {
			t.Errorf("another branch's record in the locked week, %s: %v, want ErrNotReviewable", o, err)
		}
		unknown := w.decide(uuid.New(), branch, o, false)
		if err != nil && unknown != nil && err.Error() != unknown.Error() {
			t.Errorf("%s: the out-of-scope answer %q differs from the unknown record's %q", o, err, unknown)
		}
	}
	if d := w.decisions(record); d != 0 {
		t.Errorf("%d decisions after the refusals, want 0", d)
	}
	if n := w.reviewTrail(); n != trail {
		t.Errorf("the refusals wrote %d review trail rows, want none", n-trail)
	}
	if err := w.decide(record, head, Rejected, true); !errors.Is(err, tenant.ErrWeekLocked) {
		t.Errorf("CONTROL: head office's decision of the same record: %v, want ErrWeekLocked", err)
	}
}

// TestWeekLockDB_AnOutOfScopeRecordTakesNoKeyWhileALockIsInProgress (M17-31 security LOW 1, tenant.InScope): while
// head office's lock is in progress -- a locker's connection holds the venue unit's key EXCLUSIVE -- a branch manager
// of another venue decides a flagged record of the locked venue. The answer is ErrNotReviewable at once (the "gone"
// answer, as for a record that does not exist), never ErrUnitBusy after Hold's 5 s bound and never ErrUnitChanged:
// the write took no key of a unit it cannot see, so its answer tells nothing of the person or of the lock. CONTROL:
// head office's decision of the same record under the same locker waits and is ErrUnitBusy.
func TestWeekLockDB_AnOutOfScopeRecordTakesNoKeyWhileALockIsInProgress(t *testing.T) {
	w := newRVWorld(t)
	owner := w.admin("owner", "all", "active")
	head := w.admin("manager", "all", "active")
	var other uuid.UUID
	if err := w.owner.QueryRow(w.ctx, `INSERT INTO locations (tenant_id, name) VALUES ($1, 'm17-31 other branch') RETURNING id`, w.tenant).Scan(&other); err != nil {
		t.Fatal(err)
	}
	branch := uuid.New()
	w.exec(`INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role, status, scope_mode) VALUES ($1, $2, 'M17-31', $3, $4, 'manager', 'active', 'locations')`,
		branch, w.tenant, "rv-"+branch.String()[:12]+"@example.test", "$2a$12$"+strings.Repeat("h", 53))
	if err := giveScopeAs(w.ctx, w.owner, w.tenant, branch, owner, other); err != nil {
		t.Fatal(err)
	}
	person := w.person(uuid.Nil)
	w.homeUnit(person, w.venue)
	_, noon := w.lastWeek()
	record := w.flaggedAt(person, w.venue, uuid.Nil, noon)

	locker, err := pgx.Connect(w.ctx, os.Getenv("DATABASE_MIGRATE_URL"))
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
	defer func() {
		if err := ltx.Rollback(context.Background()); err != nil && !errors.Is(err, pgx.ErrTxClosed) {
			t.Logf("release the locker: %v", err)
		}
	}()
	key := "hr-unit:" + w.tenant.String() + ":" + tenant.Unit{LocationID: w.venue}.UnitText()
	if _, err := ltx.Exec(w.ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, key); err != nil {
		t.Fatalf("PREMISE: the locker's exclusive key: %v", err)
	}

	for _, o := range []Outcome{Approved, Rejected} {
		began := time.Now()
		err := w.decide(record, branch, o, false)
		took := time.Since(began)
		if !errors.Is(err, ErrNotReviewable) || errors.Is(err, tenant.ErrUnitBusy) || errors.Is(err, tenant.ErrUnitChanged) {
			t.Errorf("another branch's record during the lock, %s: %v, want ErrNotReviewable", o, err)
		}
		if took > 2*time.Second {
			t.Errorf("another branch's record during the lock, %s: answered after %s -- it waited on the unit key", o, took)
		}
		if unknown := w.decide(uuid.New(), branch, o, false); err != nil && unknown != nil && err.Error() != unknown.Error() {
			t.Errorf("%s: the out-of-scope answer %q differs from the unknown record's %q", o, err, unknown)
		}
	}
	if d := w.decisions(record); d != 0 {
		t.Errorf("%d decisions after the refusals, want 0", d)
	}
	if err := w.decide(record, head, Rejected, false); !errors.Is(err, tenant.ErrUnitBusy) {
		t.Errorf("CONTROL: head office's decision under the locker: %v, want ErrUnitBusy", err)
	}
}

// TestWeekLockDB_TheQuestionWaitsOnNoLocker (the M17-35 final gate's LOW, void's twin; worklock.Peek): a head-office
// locker holds the unit's key exclusively, as a lock in progress does. The day modal's question (Decidable) answers at
// once -- the locked week's record tenant.ErrWeekLocked (no button), an open week's record nil (its buttons drawn) --
// while the decision itself still takes the unit's key and is refused behind the locker (tenant.ErrUnitBusy after
// Hold's 5 s), writing nothing.
func TestWeekLockDB_TheQuestionWaitsOnNoLocker(t *testing.T) {
	w := newRVWorld(t)
	head := w.admin("manager", "all", "active")
	person := w.person(uuid.Nil)
	w.homeUnit(person, w.venue)
	last, noon := w.lastWeek()
	// The week before last is locked; last week stays open (whatever hour of this week the test runs).
	locked := last.Prev()
	inLocked := w.flaggedAt(person, w.venue, uuid.Nil, noon.AddDate(0, 0, -7))
	inOpen := w.flaggedAt(person, w.venue, uuid.Nil, noon)
	dbenv.RetryLockWait(t, "PREMISE: head office locks the week", worklock.ErrUnitBusy, func() error {
		_, err := w.weekLocks().Lock(w.ctx, wlActor{w.tenant, head}, tenant.Unit{LocationID: w.venue}, locked)
		return err
	})
	trail := w.reviewTrail()

	locker, err := pgx.Connect(w.ctx, os.Getenv("DATABASE_MIGRATE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = locker.Close(context.Background()) }()
	ltx, err := locker.Begin(w.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ltx.Rollback(context.Background()) }()
	key := "hr-unit:" + w.tenant.String() + ":" + tenant.Unit{LocationID: w.venue}.UnitText()
	if _, err := ltx.Exec(w.ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, key); err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	got, err := w.rv.Decidable(w.ctx, w.tenant, head, true, []uuid.UUID{inLocked, inOpen})
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("the question waited %v behind a locker's key, want no wait", took)
	}
	if err != nil || !errors.Is(got[inLocked], tenant.ErrWeekLocked) || got[inOpen] != nil {
		t.Errorf("the question behind a locker: %v, %v; want the locked week's record ErrWeekLocked and the open one nil", got, err)
	}
	start = time.Now()
	if err := w.decide(inOpen, head, Approved, true); !errors.Is(err, tenant.ErrUnitBusy) {
		t.Errorf("the decision behind a locker's key: %v, want tenant.ErrUnitBusy", err)
	}
	if took := time.Since(start); took < 4*time.Second {
		t.Errorf("the decision answered in %v behind the locker: it did not take the unit key", took)
	}
	if err := ltx.Rollback(w.ctx); err != nil {
		t.Fatal(err)
	}
	for _, id := range []uuid.UUID{inLocked, inOpen} {
		if n := w.decisions(id); n != 0 {
			t.Errorf("the locker round wrote %d decision(s)", n)
		}
	}
	if n := w.reviewTrail(); n != trail {
		t.Errorf("the locker round wrote %d trail row(s)", n-trail)
	}
	// CONTROL: with the locker gone the open week's record is decided.
	if err := w.decide(inOpen, head, Approved, true); err != nil {
		t.Errorf("CONTROL: the open week's decision after the locker: %v", err)
	}
}
