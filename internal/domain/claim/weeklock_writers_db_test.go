package claim

// weeklock_writers_db_test.go -- M17-31 choice 9 for a claim's decision (Service.Decide), on real Postgres through the
// domain: with the anchor's unit-week locked, an approval and a rejection are tenant.ErrWeekLocked and write nothing --
// no manual record, no decision row, no claim.decided and no record.entered row -- and the claim stays pending; the
// order pin -- another branch's manager is told ErrUnknownClaim (the claim's scope comes first), never ErrWeekLocked.
//
// The week is locked through the real lock (worklock.Service.Lock) with a numbers-only stand-in for M17-32's figures,
// as worklock_db_test.go does. The world's claimant gets a dated home unit at the home venue (newWorld writes none: a
// unit-less person is untouched by the lock, FD-7).

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/domain/manual"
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
func (w *world) weekLocks() *worklock.Service {
	w.t.Helper()
	svc, err := worklock.New(w.data, w.trail, func(id uuid.UUID) bool { return id == w.tenant }, wlFreezer{}, slog.New(slog.DiscardHandler))
	if err != nil {
		w.t.Fatal(err)
	}
	return svc
}

// scenarioWeek is the world's scenario week (its Monday two weeks back, the business's zone UTC) and the home unit.
func (w *world) scenarioWeek() (workweek.Week, tenant.Unit) {
	return workweek.WeekOf(workweek.DateIn(w.monday, time.UTC)), tenant.Unit{LocationID: w.home}
}

// homeUnit gives the claimant a dated home unit at the home venue from long before the scenario (the owner's backfill
// row).
func (w *world) homeUnit() {
	w.t.Helper()
	w.exec(`INSERT INTO employee_unit_assignments (tenant_id, employee_id, location_id, effective_from, source) VALUES ($1, $2, $3, '2020-01-06', 'backfill')`,
		w.tenant, w.who, w.home)
}

// TestWeekLockDB_AClaimDecisionInALockedWeekIsRefused: Mon 09:00 in at home, a checkout claim at 17:00 sent while the
// week was open; head office then locks the week. The owner's approval and rejection are each ErrWeekLocked, nothing is
// written and the claim is still undecided. CONTROL: after the unlock the rejection is written.
func TestWeekLockDB_AClaimDecisionInALockedWeekIsRefused(t *testing.T) {
	w := newWorld(t)
	w.homeUnit()
	week, unit := w.scenarioWeek()
	c := w.mustSubmit(w.tapAt("in", w.at(0, 9, 0), w.home), KindOut, w.at(0, 17, 0))
	locks := w.weekLocks()
	dbenv.RetryLockWait(t, "PREMISE: the owner locks the scenario week", worklock.ErrUnitBusy, func() error {
		_, err := locks.Lock(w.ctx, wlActor{w.tenant, w.admin}, unit, week)
		return err
	})
	for _, o := range []Outcome{Approved, Rejected} {
		if _, err := w.decide(c.ID, o, nil, true); !errors.Is(err, tenant.ErrWeekLocked) {
			t.Errorf("%s in the locked week: %v, want ErrWeekLocked", o, err)
		}
	}
	if m, d, a, r := w.manualRows(), w.decisions(), w.trailRows(ActionDecided), w.trailRows(manual.Action); m+d+a+r != 0 {
		t.Errorf("the refusals wrote %d records, %d decisions, %d claim.decided and %d record.entered rows", m, d, a, r)
	}
	if in, err := w.svc.Inspect(w.ctx, w.tenant, c.ID, nil); err != nil || in.State == StateDecided {
		t.Errorf("the claim after the refusals: %+v (%v), want it undecided", in, err)
	}

	dbenv.RetryLockWait(t, "unlock", worklock.ErrUnitBusy, func() error {
		_, err := locks.Unlock(w.ctx, wlActor{w.tenant, w.admin}, unit, week)
		return err
	})
	if _, err := w.decide(c.ID, Rejected, nil, false); err != nil {
		t.Errorf("CONTROL: the rejection after the unlock: %v", err)
	}
	if d := w.decisions(); d != 1 {
		t.Errorf("CONTROL: %d decisions after the unlock, want 1", d)
	}
}

// TestWeekLockDB_AnotherBranchsClaimInALockedWeekIsUnknown (choice 9: the week step after the claim's scope): a branch
// manager of the other venue decides the home venue's claim in the locked week -- ErrUnknownClaim for both outcomes (a
// claim that does not exist answers the same), never ErrWeekLocked, and nothing is written. CONTROL: the owner's
// rejection of the same claim is ErrWeekLocked.
func TestWeekLockDB_AnotherBranchsClaimInALockedWeekIsUnknown(t *testing.T) {
	w := newWorld(t)
	w.homeUnit()
	week, unit := w.scenarioWeek()
	stranger := uuid.New()
	w.exec(`INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role, scope_mode) VALUES ($1, $2, 'M17-31', $3, $4, 'manager', 'locations')`,
		stranger, w.tenant, "s-"+stranger.String()[:12]+"@example.test", "$2a$12$"+strings.Repeat("h", 53))
	if err := giveScopeAs(w.ctx, w.owner, w.tenant, stranger, w.admin, w.other); err != nil {
		t.Fatal(err)
	}
	c := w.mustSubmit(w.tapAt("in", w.at(0, 9, 0), w.home), KindOut, w.at(0, 17, 0))
	dbenv.RetryLockWait(t, "PREMISE: the owner locks the scenario week", worklock.ErrUnitBusy, func() error {
		_, err := w.weekLocks().Lock(w.ctx, wlActor{w.tenant, w.admin}, unit, week)
		return err
	})
	for _, o := range []Outcome{Rejected, Approved} {
		_, err := w.decideAs(stranger, c.ID, o)
		if !errors.Is(err, ErrUnknownClaim) || errors.Is(err, tenant.ErrWeekLocked) {
			t.Errorf("another branch's manager, %s, in the locked week: %v, want ErrUnknownClaim", o, err)
		}
		if _, unknown := w.decideAs(stranger, uuid.New(), o); !errors.Is(unknown, ErrUnknownClaim) {
			t.Errorf("%s of no claim: %v, want ErrUnknownClaim", o, unknown)
		}
	}
	if m, d, a, r := w.manualRows(), w.decisions(), w.trailRows(ActionDecided), w.trailRows(ActionDecideRefused); m+d+a+r != 0 {
		t.Errorf("the refusals wrote %d records, %d decisions, %d+%d trail rows", m, d, a, r)
	}
	if _, err := w.decideAs(w.admin, c.ID, Rejected); !errors.Is(err, tenant.ErrWeekLocked) {
		t.Errorf("CONTROL: the owner's rejection of the same claim: %v, want ErrWeekLocked", err)
	}
}
