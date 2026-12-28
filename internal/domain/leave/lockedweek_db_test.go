package leave

import (
	"context"
	"errors"
	"testing"

	"github.com/atknatk/tappa/internal/domain/tenant"
)

// TestLeaveDB_ALockedWeekStopsMarksAndLetsAPlanLabelGo (M17-35 Kabul 5, the 31 merge; security LOW): venue A's week of
// w.base is locked. A Mark on its day is refused with the lock's ErrWeekLocked and writes no record; a planned label
// on that day is removed -- a plan label is no figure, the lock does not stop it (FD-6, M17-31 choice 8) -- and the
// Remove of approved REAL leave in the same week is refused with the same ErrWeekLocked and writes no step. The
// controls run first, in an unlocked week, so each refusal is the lock's.
func TestLeaveDB_ALockedWeekStopsMarksAndLetsAPlanLabelGo(t *testing.T) {
	w := newLeaveWorld(t)
	ctx := context.Background()
	label := w.planned(w.employee, "day_off", w.day(1), w.owner)
	real := w.record(rec{person: w.employee, code: "annual", from: w.day(2), to: w.day(2), born: "approved", by: w.owner})
	// CONTROL: the week next to it is unlocked and takes a mark.
	w.mustMark(w.owner, w.employee, "weekly_off", w.day(7))

	w.exec(`INSERT INTO work_week_locks (tenant_id, location_id, department_id, week_start, action, actor_id)
	        VALUES ($1, $2, NULL, $3, 'lock', $4)`, w.tenant, w.venueA, pgDay(w.base), w.owner)

	before := w.recordCount()
	if _, err := w.mark(w.owner, w.employee, "weekly_off", w.day(3), w.day(3)); !errors.Is(err, tenant.ErrWeekLocked) {
		t.Errorf("a mark in the locked week: %v, want tenant.ErrWeekLocked", err)
	}
	if n := w.recordCount(); n != before {
		t.Errorf("the refused mark wrote %d record(s)", n-before)
	}

	if err := w.svc.Cancel(ctx, w.as(w.owner), label); err != nil {
		t.Errorf("the planned label's Remove in the locked week: %v, want it through", err)
	}
	if s := w.state(label); s != stateCancelled {
		t.Errorf("the planned label after its Remove: %q, want cancelled", s)
	}

	steps := w.stepCount(real)
	if err := w.svc.Cancel(ctx, w.as(w.owner), real); !errors.Is(err, tenant.ErrWeekLocked) {
		t.Errorf("approved real leave's Remove in the locked week: %v, want tenant.ErrWeekLocked", err)
	}
	if n := w.stepCount(real); n != steps {
		t.Errorf("the refused Remove wrote %d step(s)", n-steps)
	}
	if s := w.state(real); s != stateApproved {
		t.Errorf("the real leave after the refused Remove: %q, want approved", s)
	}
}
