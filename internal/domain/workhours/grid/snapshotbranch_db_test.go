package grid_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
)

// TestGridDB_ALockedWeekInABranchView (the lens's MEDIUM on the batch-3 carrier): the merge of T6 (a) + T9 (a) with
// T7 (a) + T8 (a) opens a path neither branch tested -- a locked week, A's branch view, the columns asked. On 40 h
// monthly full-time contracts, the week over:
//
//	(a) a Phase E lock: away works Monday to Thursday at A and Friday in at A, out on a holding partner's plaque. The
//	    branch draws head office's frozen Fixed and Overtime; head office's locked row carries the frozen elsewhere
//	    minutes with the partner venue named (POSITIVE CONTROL: 540), and the branch's locked row carries none and
//	    names the partner nowhere (Q99 (b): the frozen elsewhere figure is head office's, fromSnapshot). Then away's
//	    contract drops to 30 h through the owner connection: the locked branch row still draws the frozen Fixed and
//	    Overtime (a branch-only bypass of the snapshot would draw the live 1800); CONTROL: unlocked, the same branch read
//	    draws the changed figure.
//	(c) the same lock: a visitor homed at B who worked a day at A is limited in A's branch view -- "—" both and no hint
//	    (T14 (a)) -- while head office draws the visitor's Overtime (POSITIVE CONTROL: 540).
//	(b) a Phase D lock (no reader at the lock): the branch's row reads NotComputed, the columns read.
func TestGridDB_ALockedWeekInABranchView(t *testing.T) {
	t.Run("a Phase E lock", func(t *testing.T) {
		w, svc, locks := newGridWorld(t)
		w.snapshotService(svc)
		peerTenant, peerVenue, plaque := w.partner()
		away, visitor := w.person(w.a), w.person(w.b)
		w.staff(away, "monthly")
		w.staff(visitor, "monthly")
		w.workDays(away, 0, 1, 2, 3)
		w.tap(away, w.a, 4, 9, "in")
		w.partnerPunch(away, peerTenant, peerVenue, plaque, 4, 18)
		w.workDays(visitor, 1)
		unit := tenant.Unit{LocationID: w.a}
		gridLockWait(t, "PREMISE: head office locks A's week", func() error {
			_, err := locks.Lock(w.ctx, gridActor{w.tenant, w.head}, unit, w.week)
			return err
		})
		if f := w.frozenRows()[away]; f.version == nil || *f.version != 2 {
			t.Fatalf("PREMISE: away's snapshot row is version %s; want a Phase E row (2)", val(f.version))
		}
		q := workhours.GridQuery{TenantID: w.tenant, Unit: unit, Week: w.week, View: permission.ViewAll(),
			CardView: permission.ViewAll(), Overtime: &workhours.OvertimeAsk{WeekOver: workweek.WeekOverSundayBusinessDay, Now: w.over()}}
		head := mustGrid(t, svc, w, q)
		q.View, q.CardView = permission.ViewOf(w.a), permission.ViewOf(w.a)
		branch := mustGrid(t, svc, w, q)
		if !head.Lock.Locked || !branch.Lock.Locked || head.Overtime != workhours.OvertimeRead || branch.Overtime != workhours.OvertimeRead {
			t.Fatalf("locked %v/%v, columns %v/%v; want both locked and read", head.Lock.Locked, branch.Lock.Locked, head.Overtime, branch.Overtime)
		}

		h, b := rowOf(t, head, away), rowOf(t, branch, away)
		if h.Fixed == nil || h.Overtime == nil || h.NotComputed {
			t.Fatalf("PREMISE: head office's locked away row: Fixed %s, Overtime %s, not computed %v; want figures",
				num(h.Fixed), num(h.Overtime), h.NotComputed)
		}
		if num(h.Fixed) != num(b.Fixed) || num(h.Overtime) != num(b.Overtime) || b.NotComputed {
			t.Errorf("(a) the locked away row: head office Fixed %s, Overtime %s; the branch Fixed %s, Overtime %s (not computed %v); want the same figure",
				num(h.Fixed), num(h.Overtime), num(b.Fixed), num(b.Overtime), b.NotComputed)
		}
		named := false
		for _, e := range h.Elsewhere {
			named = named || slices.Contains(e.Venues, partnerVenueName)
		}
		if !named || h.ElsewhereTotal != 540 {
			t.Fatalf("(a) POSITIVE CONTROL: head office's locked away row: elsewhere %+v (%d minutes); want Friday's frozen partner pair, 540 minutes, %q named",
				h.Elsewhere, h.ElsewhereTotal, partnerVenueName)
		}
		if len(b.Elsewhere) != 0 || b.ElsewhereTotal != 0 {
			t.Errorf("(a) the branch's locked away row carries elsewhere days %+v (%d minutes); want none", b.Elsewhere, b.ElsewhereTotal)
		}
		if strings.Contains(fmt.Sprintf("%+v", branch), partnerVenueName) {
			t.Error("(a) the branch's locked grid names the partner venue")
		}

		if r := rowOf(t, head, visitor); num(r.Overtime) != "540" {
			t.Errorf("(c) POSITIVE CONTROL: head office's locked visitor: Overtime %s; want 540", num(r.Overtime))
		}
		if r := rowOf(t, branch, visitor); !r.Limited || r.Fixed != nil || r.Overtime != nil || r.WeekNotOver || r.MidWeek || r.NotComputed {
			t.Errorf("(c) the branch's limited visitor in the locked week: limited %v, Fixed %s, Overtime %s, hints %v %v, not computed %v; "+
				"want limited, — both and no hint", r.Limited, num(r.Fixed), num(r.Overtime), r.WeekNotOver, r.MidWeek, r.NotComputed)
		}

		// After the lock the live figure moves; the locked branch row must not.
		owed := w.frozenRows()[away].owed
		if owed == nil || *owed == 1800 {
			t.Fatalf("PREMISE: away's frozen obligation is %s; want a figure the 30 h contract would change", num(owed))
		}
		w.markedExec(w.head, `UPDATE employees SET fixed_hours = 30 WHERE tenant_id = $1 AND id = $2`, w.tenant, away)
		if r := rowOf(t, mustGrid(t, svc, w, q), away); num(r.Fixed) != num(owed) || num(r.Overtime) != num(b.Overtime) {
			t.Errorf("(a) the locked branch row after the contract change: Fixed %s, Overtime %s; want the frozen %s and %s",
				num(r.Fixed), num(r.Overtime), num(owed), num(b.Overtime))
		}
		gridLockWait(t, "CONTROL: head office unlocks A's week", func() error {
			_, err := locks.Unlock(w.ctx, gridActor{w.tenant, w.head}, unit, w.week)
			return err
		})
		if r := rowOf(t, mustGrid(t, svc, w, q), away); num(r.Fixed) != "1800" {
			t.Fatalf("CONTROL: the unlocked branch row: Fixed %s; want the live 1800 (the change did not reach the live read)", num(r.Fixed))
		}
	})

	t.Run("a Phase D lock", func(t *testing.T) {
		w, svc, locks := newGridWorld(t)
		p := w.person(w.a)
		w.staff(p, "monthly")
		w.workDays(p, 0, 1, 2, 3, 4)
		unit := tenant.Unit{LocationID: w.a}
		gridLockWait(t, "PREMISE: head office locks A's week", func() error {
			_, err := locks.Lock(w.ctx, gridActor{w.tenant, w.head}, unit, w.week)
			return err
		})
		if f := w.frozenRows()[p]; f.version != nil {
			t.Fatalf("PREMISE: the lock without an overtime reader wrote version %s; want a Phase D row", val(f.version))
		}
		w.snapshotService(svc)
		branch := mustGrid(t, svc, w, workhours.GridQuery{TenantID: w.tenant, Unit: unit, Week: w.week, View: permission.ViewOf(w.a),
			CardView: permission.ViewOf(w.a), Overtime: &workhours.OvertimeAsk{WeekOver: workweek.WeekOverSundayBusinessDay, Now: w.over()}})
		if r := rowOf(t, branch, p); branch.Overtime != workhours.OvertimeRead || !r.NotComputed || r.Fixed != nil || r.Overtime != nil {
			t.Errorf("(b) the branch's Phase D row: columns %v, not computed %v, Fixed %s, Overtime %s; want read, not computed, no value",
				branch.Overtime, r.NotComputed, num(r.Fixed), num(r.Overtime))
		}
		if branch.FixedTotal != nil || branch.OvertimeTotal != nil {
			t.Errorf("(b) the branch's footer over the Phase D row: Fixed %s, Overtime %s; want — and —", num(branch.FixedTotal), num(branch.OvertimeTotal))
		}
	})
}
