package review

// rollback_db_test.go -- M17-37's rollback rehearsal (ADR 0053 §2.6; deploy/README.md "M17-37 — Faz D"), on real
// Postgres through the domain: the parity switch is turned off for a business only after its locked weeks are
// unlocked. With the order kept, a pending flag of a once-locked week is decided after the switch is off. With the
// order skipped, the unlock is ErrNotAvailable and the same decision is tenant.ErrWeekLocked (the named behaviour: the
// writers' lock step and the DB belt keep refusing); the recovery order (back on the list, unlock, count 0, off again)
// lets the decision through. The count is deploy/README.md's statement, run as the document writes it.

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/worklock"
)

// rbRunbookCount is deploy/README.md's open-lock count: the statement holding "AS locked_unit_weeks", from its SELECT
// to its semicolon, with psql's :'tenant_id' as the query's one parameter. The marker must be in the document once.
func rbRunbookCount(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "deploy", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	doc, marker := string(b), "AS locked_unit_weeks"
	if n := strings.Count(doc, marker); n != 1 {
		t.Fatalf("PREMISE: deploy/README.md holds %q %d times, want 1", marker, n)
	}
	at := strings.Index(doc, marker)
	from := strings.LastIndex(doc[:at], "SELECT ")
	end := strings.Index(doc[at:], ";\n")
	if from < 0 || end < 0 {
		t.Fatalf("PREMISE: %q is not inside a SELECT ... ; statement", marker)
	}
	stmt := doc[from : at+end]
	if n := strings.Count(stmt, ":'tenant_id'"); n != 1 {
		t.Fatalf("PREMISE: the count names the business %d times, want once (:'tenant_id')", n)
	}
	return strings.Replace(stmt, ":'tenant_id'", "$1", 1)
}

// openLocks runs the runbook's count for the world's business as the runbook does: tappa_owner, explicit tenant_id.
func (w *rvWorld) openLocks(stmt string) int {
	w.t.Helper()
	var n int
	if err := w.owner.QueryRow(w.ctx, stmt, w.tenant).Scan(&n); err != nil {
		w.t.Fatalf("the runbook's count: %v", err)
	}
	return n
}

// switchedLocks is the world's lock service with a parity switch the test turns off and on again.
func (w *rvWorld) switchedLocks(on *atomic.Bool) *worklock.Service {
	w.t.Helper()
	trail, err := audit.New(w.data)
	if err != nil {
		w.t.Fatal(err)
	}
	svc, err := worklock.New(w.data, trail, func(id uuid.UUID) bool { return id == w.tenant && on.Load() }, wlFreezer{}, slog.New(slog.DiscardHandler))
	if err != nil {
		w.t.Fatal(err)
	}
	return svc
}

// TestRollbackDB_TheUnlockComesBeforeTheList (M17-37 acceptance, "geri dönüş provası"): a locked unit-week with a
// pending flag. Kept order: unlock while the switch is on, the runbook's count reads 0 (1 while locked -- the count's
// positive control), switch off, the flag is decided. Skipped order: switch off with the week locked -- the unlock is
// ErrNotAvailable, the decision is ErrWeekLocked and writes nothing, the count still reads 1; recovery (on, unlock,
// count 0, off) and the decision is written.
func TestRollbackDB_TheUnlockComesBeforeTheList(t *testing.T) {
	w := newRVWorld(t)
	head := w.admin("manager", "all", "active")
	person := w.person(uuid.Nil)
	w.homeUnit(person, w.venue)
	week, noon := w.lastWeek()
	unit := tenant.Unit{LocationID: w.venue}
	actor := wlActor{w.tenant, head}
	count := rbRunbookCount(t)
	var on atomic.Bool
	on.Store(true)
	locks := w.switchedLocks(&on)

	if n := w.openLocks(count); n != 0 {
		t.Fatalf("PREMISE: the new business has %d locked unit-weeks", n)
	}

	t.Run("kept order", func(t *testing.T) {
		on.Store(true)
		kept := w.flaggedAt(person, w.venue, uuid.Nil, noon)
		if _, err := locks.Lock(w.ctx, actor, unit, week); err != nil {
			t.Fatalf("PREMISE: head office locks the week: %v", err)
		}
		if n := w.openLocks(count); n != 1 {
			t.Fatalf("the count while the week is locked: %d, want 1", n)
		}
		if _, err := locks.Unlock(w.ctx, actor, unit, week); err != nil {
			t.Fatalf("the unlock with the switch on: %v", err)
		}
		if n := w.openLocks(count); n != 0 {
			t.Fatalf("the count after the unlock: %d, want 0", n)
		}
		on.Store(false)
		if err := w.decide(kept, head, Approved, false); err != nil {
			t.Errorf("the decision after the switch is off: %v, want it written", err)
		}
		if d := w.decisions(kept); d != 1 {
			t.Errorf("%d decisions, want 1", d)
		}
	})

	t.Run("skipped order and the recovery", func(t *testing.T) {
		on.Store(true)
		skipped := w.flaggedAt(person, w.venue, uuid.Nil, noon.Add(2*time.Hour))
		if _, err := locks.Lock(w.ctx, actor, unit, week); err != nil {
			t.Fatalf("PREMISE: head office locks the week again: %v", err)
		}
		on.Store(false)
		if _, err := locks.Unlock(w.ctx, actor, unit, week); !errors.Is(err, worklock.ErrNotAvailable) {
			t.Errorf("the unlock with the switch off: %v, want ErrNotAvailable", err)
		}
		if err := w.decide(skipped, head, Approved, false); !errors.Is(err, tenant.ErrWeekLocked) {
			t.Errorf("the decision with the week still locked: %v, want ErrWeekLocked", err)
		}
		if d := w.decisions(skipped); d != 0 {
			t.Errorf("the refused decision wrote %d decisions, want 0", d)
		}
		if n := w.openLocks(count); n != 1 {
			t.Errorf("the count with the switch off and the week locked: %d, want 1", n)
		}

		on.Store(true)
		if _, err := locks.Unlock(w.ctx, actor, unit, week); err != nil {
			t.Fatalf("the recovery's unlock: %v", err)
		}
		if n := w.openLocks(count); n != 0 {
			t.Fatalf("the count after the recovery's unlock: %d, want 0", n)
		}
		on.Store(false)
		if err := w.decide(skipped, head, Approved, false); err != nil {
			t.Errorf("the decision after the recovery: %v, want it written", err)
		}
		if d := w.decisions(skipped); d != 1 {
			t.Errorf("%d decisions after the recovery, want 1", d)
		}
	})
}
