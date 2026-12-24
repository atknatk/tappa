package grid_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
)

// TestGridDB_ABranchDrawsHeadOfficesFigures (T6 (a), T9 (a), the user's decision of 2026-12-24): A's grid of the
// world's week, asked for the columns in head office's view and in A's branch view, on 40 h contracts (a leave day 400
// minutes). Both views draw the same Fixed and Overtime for A's own people:
//   - away: Monday to Thursday at A, Friday in at A and out on a holding partner's plaque;
//   - straddling: homed at B the week before and at A from the world's Monday, an approved annual record from the
//     Friday before to the world's Monday, then Tuesday to Friday at A (2160 minutes). The record has days in both
//     branches, so A's view would not show it (a record is in view only when every day is): read in the viewer's view
//     the credit would vanish from A's grid (Fixed 2400, Overtime -240) -- T9 (b)'s second figure. Read in the whole
//     business it is Monday's credit in both views: Fixed 2000, Overtime +160.
//
// What stays closed: A's grid names no partner venue anywhere (Q99 (b)), and away's branch row carries no elsewhere
// day. Only the duration reaches the branch.
func TestGridDB_ABranchDrawsHeadOfficesFigures(t *testing.T) {
	w, svc, _ := newGridWorld(t)
	svc = w.overtimeService(svc)
	peerTenant, peerVenue, plaque := w.partner()
	away, straddling := w.person(w.a), w.person(w.b)
	w.staff(away, "monthly")
	w.staff(straddling, "monthly")
	w.exec(`INSERT INTO employee_unit_assignments (tenant_id, employee_id, location_id, effective_from, source) VALUES ($1, $2, $3, $4::date, 'backfill')`,
		w.tenant, straddling, w.a, w.week.Monday().String())
	w.workDays(away, 0, 1, 2, 3)
	w.tap(away, w.a, 4, 9, "in")
	w.partnerPunch(away, peerTenant, peerVenue, plaque, 4, 18)
	w.workDays(straddling, 1, 2, 3, 4)
	w.leaveDays(straddling, "annual", -3, 0)

	ask := &workhours.OvertimeAsk{WeekOver: workweek.WeekOverSundayBusinessDay, Now: w.over()}
	q := workhours.GridQuery{TenantID: w.tenant, Unit: tenant.Unit{LocationID: w.a}, Week: w.week, View: permission.ViewAll(),
		CardView: permission.ViewAll(), Overtime: ask}
	head, err := svc.Grid(w.ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	q.View, q.CardView = permission.ViewOf(w.a), permission.ViewOf(w.a)
	branch, err := svc.Grid(w.ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if head.Overtime != workhours.OvertimeRead || branch.Overtime != workhours.OvertimeRead {
		t.Fatalf("the columns' state: head office %v, branch %v; want both read", head.Overtime, branch.Overtime)
	}
	if r := rowOf(t, head, straddling); num(r.Fixed) != "2000" || num(r.Overtime) != "160" {
		t.Errorf("POSITIVE CONTROL: head office's straddling row: Fixed %s, Overtime %s; want 2000 and 160 (Monday credited)",
			num(r.Fixed), num(r.Overtime))
	}
	for name, id := range map[string]uuid.UUID{"away": away, "straddling": straddling} {
		h, b := rowOf(t, head, id), rowOf(t, branch, id)
		if num(h.Fixed) != num(b.Fixed) || num(h.Overtime) != num(b.Overtime) || h.WeekNotOver != b.WeekNotOver || h.MidWeek != b.MidWeek {
			t.Errorf("%s: head office draws Fixed %s, Overtime %s; the branch Fixed %s, Overtime %s; want the same figure",
				name, num(h.Fixed), num(h.Overtime), num(b.Fixed), num(b.Overtime))
		}
		if h.Total != b.Total {
			t.Errorf("PREMISE: %s's Total differs by view (%d, %d): the unit's own punches are the same", name, h.Total, b.Total)
		}
	}
	if num(head.FixedTotal) != num(branch.FixedTotal) || num(head.OvertimeTotal) != num(branch.OvertimeTotal) {
		t.Errorf("the footer: head office Fixed %s, Overtime %s; the branch Fixed %s, Overtime %s; want the same",
			num(head.FixedTotal), num(head.OvertimeTotal), num(branch.FixedTotal), num(branch.OvertimeTotal))
	}
	if r := rowOf(t, branch, away); len(r.Elsewhere) != 0 || r.ElsewhereTotal != 0 {
		t.Errorf("the branch's away row carries elsewhere days %+v (%d minutes); want none", r.Elsewhere, r.ElsewhereTotal)
	}
	if strings.Contains(fmt.Sprintf("%+v", branch), partnerVenueName) {
		t.Error("the branch's grid names the partner venue")
	}
}

// TestGridDB_ALimitedVisitorsColumnsAreADashInABranch (T14 (a), the user's decision of 2026-12-24): a visitor homed at
// B who worked a day at A is drawn in A's branch view with "—" in both columns -- the reader is not asked for a person
// homed outside the view, so neither the contract nor the eligibility is read for them -- while head office's view
// draws the same visitor's Overtime as the whole Total (540) and Fixed "—" (a visitor's Fixed is never drawn).
func TestGridDB_ALimitedVisitorsColumnsAreADashInABranch(t *testing.T) {
	w, svc, _ := newGridWorld(t)
	svc = w.overtimeService(svc)
	visitor, home := w.person(w.b), w.person(w.a)
	w.staff(visitor, "monthly")
	w.staff(home, "monthly")
	w.workDays(visitor, 1)
	w.workDays(home, 0, 1, 2, 3, 4)
	q := workhours.GridQuery{TenantID: w.tenant, Unit: tenant.Unit{LocationID: w.a}, Week: w.week, View: permission.ViewAll(),
		CardView: permission.ViewAll(), Overtime: &workhours.OvertimeAsk{WeekOver: workweek.WeekOverSundayBusinessDay, Now: w.over()}}
	head, err := svc.Grid(w.ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if r := rowOf(t, head, visitor); num(r.Fixed) != "—" || num(r.Overtime) != "540" {
		t.Errorf("POSITIVE CONTROL: head office's visitor: Fixed %s, Overtime %s; want — and 540", num(r.Fixed), num(r.Overtime))
	}
	q.View, q.CardView = permission.ViewOf(w.a), permission.ViewOf(w.a)
	branch, err := svc.Grid(w.ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if branch.Overtime != workhours.OvertimeRead {
		t.Fatalf("the branch's columns: state %v; want read", branch.Overtime)
	}
	if r := rowOf(t, branch, visitor); r.Fixed != nil || r.Overtime != nil || r.WeekNotOver || r.MidWeek {
		t.Errorf("the branch's limited visitor: Fixed %s, Overtime %s, hints %v %v; want — both and no hint",
			num(r.Fixed), num(r.Overtime), r.WeekNotOver, r.MidWeek)
	}
	if r := rowOf(t, branch, home); num(r.Fixed) != "2400" || num(r.Overtime) != "300" {
		t.Errorf("CONTROL: the branch's own person: Fixed %s, Overtime %s; want 2400 and 300", num(r.Fixed), num(r.Overtime))
	}
}
