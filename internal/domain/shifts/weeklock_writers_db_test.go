package shifts

// weeklock_writers_db_test.go -- M17-31's "plan yazmaları Hold çağırmaz ve kilidi denetlemez" (choice 9, the card's
// correction; ADR 0053 §2.5) on real Postgres through the domain (the planWorld): with the Work Hours week locked at a
// unit, the plan's writes there -- a replace of days (written, then replaced), a copy of a week into a locked week and a
// template applied to one -- are all written. TestReplaceDaysDB_TheLock keeps measuring the plan's OWN lock; this is its
// Work Hours twin. The label arm (a label, the end of a label, a planned label's Remove) is measured with the real leave
// half in internal/domain/leave (TestWeekLockDB_ThePlanStillWritesInALockedWeek): leave imports this package, so a test
// here cannot reach it.
//
// The week is locked through the real lock (worklock.Service.Lock) with a numbers-only stand-in for M17-32's figures,
// as worklock_db_test.go does. The world's person gets a dated home unit at A (newPlanWorld writes none: a unit-less
// person is untouched by the lock, FD-7, and the test would measure nothing).

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"testing"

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

// wlFreezer stands in for M17-32's figures: every person of the membership with their raw rows seen, no minutes.
type wlFreezer struct{}

func (wlFreezer) Freeze(_ context.Context, _ *store.Queries, _ uuid.UUID, _ tenant.Unit, _ workweek.Week, people []workhours.Person) (worklock.Snapshot, error) {
	var s worklock.Snapshot
	for _, p := range people {
		s.People = append(s.People, worklock.SnapshotPerson{EmployeeID: p.EmployeeID, RowsSeen: int32(p.RowsSeen()), Home: p.Home})
	}
	return s, nil
}

// TestWeekLockDB_ThePlanStillWritesInALockedWorkHoursWeek: weeks +2, +3 and +4 are locked at A (Work Hours); the
// person's replace of two days in +2 is written, a second replace of one of them removes and writes; +2 copied onto +3
// (overwrite) is written slice by slice; a template saved from +2 and applied to +4 is written. The three weeks are
// still locked at the end.
func TestWeekLockDB_ThePlanStillWritesInALockedWorkHoursWeek(t *testing.T) {
	w := newPlanWorld(t)
	w.withTrail()
	ctx := context.Background()
	if err := w.ownerTx(true, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO employee_unit_assignments (tenant_id, employee_id, location_id, effective_from, created_by) VALUES ($1, $2, $3, $4, $5)`,
			w.tenant, w.employee, w.venueA, pgDay(w.planWeek(0).Monday().AddDays(-7*60)), w.owner)
		return err
	}); err != nil {
		t.Fatalf("the person's unit: %v", err)
	}
	trail, err := audit.New(w.data)
	if err != nil {
		t.Fatal(err)
	}
	locks, err := worklock.New(w.data, trail, func(id uuid.UUID) bool { return id == w.tenant }, wlFreezer{}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	unit := tenant.Unit{LocationID: w.venueA}
	src, copied, applied := w.planWeek(2), w.planWeek(3), w.planWeek(4)
	for _, wk := range []workweek.Week{src, copied, applied} {
		dbenv.RetryLockWait(t, fmt.Sprintf("PREMISE: the owner locks %s at A", wk), worklock.ErrUnitBusy, func() error {
			_, err := locks.Lock(ctx, w.ownerActor(), unit, wk)
			return err
		})
	}

	d := src.Days()
	first := w.mustWrite(w.unitA(), []workweek.Date{d[0], d[2]}, slice(t, "08:00", "12:00"))
	if len(first.Created) != 2 || len(first.Removed) != 0 {
		t.Errorf("a replace of two days in the locked week: %+v, want two rows created", first)
	}
	again := w.mustWrite(w.unitA(), []workweek.Date{d[2]}, slice(t, "13:00", "17:00"))
	if len(again.Created) != 1 || len(again.Removed) != 1 {
		t.Errorf("a second replace in the locked week: %+v, want one removed and one created", again)
	}
	if n := len(w.live(w.unitA(), src)); n != 2 {
		t.Errorf("%d live rows in the locked source week, want 2", n)
	}

	got, err := w.copyWeek(w.ownerActor(), w.unitA(), src, copied, ModeOverwrite)
	if err != nil || got.Created != 2 {
		t.Errorf("a copy into the locked week: %+v, %v; want 2 days created", got, err)
	}
	if !slices.Equal(w.shape(w.unitA(), copied), w.shape(w.unitA(), src)) {
		t.Errorf("the copied week %v, want the source's %v", w.shape(w.unitA(), copied), w.shape(w.unitA(), src))
	}

	saved, err := w.svc.SaveTemplate(ctx, w.ownerActor(), SaveTemplate{Unit: w.unitA(), Source: src, Name: "M17-31 week"})
	if err != nil {
		t.Fatalf("save a template of the locked week: %v", err)
	}
	if got, err := w.svc.ApplyTemplate(ctx, w.ownerActor(), ApplyTemplate{TemplateID: saved.ID, Target: applied}); err != nil || got.Created != 2 {
		t.Errorf("a template applied to the locked week: %+v, %v; want 2 days created", got, err)
	}
	if !slices.Equal(w.shape(w.unitA(), applied), w.shape(w.unitA(), src)) {
		t.Errorf("the applied week %v, want the source's %v", w.shape(w.unitA(), applied), w.shape(w.unitA(), src))
	}

	for _, wk := range []workweek.Week{src, copied, applied} {
		if st, err := locks.StateOf(ctx, w.tenant, unit, wk); err != nil || !st.Locked {
			t.Errorf("%s after the plan's writes: %+v (%v), want still locked", wk, st, err)
		}
	}
}
