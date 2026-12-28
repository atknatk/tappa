package leave

// editor_db_test.go -- the shift editor's leave half (M17-17) against REAL Postgres, as tappa_app: who may mark the
// day, which badges a reader is drawn, the unit's own label of the day, and the other units' labels by the reader's
// view (Q85 (a)).

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/leaverules"
	"github.com/atknatk/tappa/internal/domain/shifts"
	"github.com/atknatk/tappa/internal/domain/workweek"
)

func (w *leaveWorld) editor(admin, person, venue uuid.UUID, d workweek.Date) (EditorLeave, error) {
	return w.svc.EditorLeave(context.Background(), w.as(admin), EditorQuery{
		EmployeeID: person, Day: d, Unit: shifts.Unit{LocationID: venue}, Side: leaverules.Planning,
	})
}

func (w *leaveWorld) mustEditor(admin, person, venue uuid.UUID, d workweek.Date) EditorLeave {
	w.t.Helper()
	got, err := w.editor(admin, person, venue, d)
	if err != nil {
		w.t.Fatalf("the editor's leave half: %v", err)
	}
	return got
}

// TestEditorDB_ACoverFromAnotherBranch: a person homed at B, opened by A's branch manager in A's grid, is not A's to
// mark -- six closed buttons, no badge -- and their label at B is drawn untyped; head office sees the type and the
// badges. CONTROL: A's own person is markable for A's manager, without the sick badge.
func TestEditorDB_ACoverFromAnotherBranch(t *testing.T) {
	w := newLeaveWorld(t)
	guest := uuid.New()
	w.person(guest, &w.venueB, "active", "full_time", nil)
	w.unit(guest, w.venueB, w.base.AddDays(-7*60))
	w.plannedAt(guest, "sick", w.day(0), w.owner, w.venueB)

	branch := w.mustEditor(w.branchA, guest, w.venueA, w.day(2))
	if branch.Markable || branch.Annual.Shown || branch.Sick.Shown || branch.Maternity.Shown {
		t.Errorf("branch A on B's person: markable %v, badges %+v %+v %+v; want none", branch.Markable, branch.Annual, branch.Sick, branch.Maternity)
	}
	for _, c := range branch.Types {
		if c.Open || c.Reason != leaverules.NoReason {
			t.Errorf("branch A on B's person: %s %+v, want closed with no reason", c.Code, c)
		}
	}
	if len(branch.Others) != 1 || branch.Others[0].Code != "" || branch.Others[0].Venue != "Venue B" || branch.Others[0].Day != w.day(0) {
		t.Errorf("branch A's other units: %+v, want B's day untyped", branch.Others)
	}

	head := w.mustEditor(w.owner, guest, w.venueA, w.day(2))
	if !head.Markable || !head.Sick.Shown || !head.Annual.Shown {
		t.Errorf("head office: markable %v, sick %+v, annual %+v", head.Markable, head.Sick, head.Annual)
	}
	if len(head.Others) != 1 || head.Others[0].Code != leaverules.Sick {
		t.Errorf("head office's other units: %+v, want B's sick label typed", head.Others)
	}

	own := w.mustEditor(w.branchA, w.employee, w.venueA, w.day(2))
	if !own.Markable || own.Sick.Shown || own.Maternity.Shown || !own.Annual.Shown {
		t.Errorf("CONTROL: branch A on its own person: markable %v, sick %+v, annual %+v", own.Markable, own.Sick, own.Annual)
	}
}

// TestEditorDB_TheUnitsOwnLabel: the day's label is Current only in the unit that wrote it; in another unit's editor
// it is one of the other units' lines. The annual badge counts the planned day (the gate's own counter).
func TestEditorDB_TheUnitsOwnLabel(t *testing.T) {
	w := newLeaveWorld(t)
	w.annualAllowance(w.employee, 5)
	w.planned(w.employee, "annual", w.day(1), w.owner)

	at := w.mustEditor(w.owner, w.employee, w.venueA, w.day(1))
	if at.Current != leaverules.Annual || at.Active != leaverules.Annual || len(at.Others) != 0 {
		t.Errorf("A's editor: current %q active %q others %+v; want A's annual label", at.Current, at.Active, at.Others)
	}
	if at.Annual.Used != 1 || at.Annual.Of != 5 {
		t.Errorf("the annual badge: %+v, want 1/5", at.Annual)
	}
	elsewhere := w.mustEditor(w.owner, w.employee, w.venueB, w.day(1))
	if elsewhere.Current != "" || len(elsewhere.Others) != 1 || elsewhere.Others[0].Code != leaverules.Annual {
		t.Errorf("B's editor: current %q others %+v; want none and A's label as another unit's", elsewhere.Current, elsewhere.Others)
	}
	if _, err := w.editor(w.owner, uuid.New(), w.venueA, w.day(1)); !errors.Is(err, ErrUnknownPerson) {
		t.Errorf("no one: %v, want ErrUnknownPerson", err)
	}
}

// TestEditorDB_APunchedDayIsNotCounted (Q92 (a), the read half): a planned annual day with a countable punch is not
// used leave. The badge is AnnualFor over the same records and punches -- the editor reads the punches for the
// counters (editorNeed); without that read the badge would count the day.
func TestEditorDB_APunchedDayIsNotCounted(t *testing.T) {
	w := newLeaveWorld(t)
	w.annualAllowance(w.employee, 5)
	d := w.day(1)
	w.planned(w.employee, "annual", d, w.owner)
	w.punch(punchRow{person: w.employee, venue: w.venueA, at: w.at(d), verdict: "ok"})

	got := w.mustEditor(w.owner, w.employee, w.venueA, d)
	records := []leaverules.Record{{Code: leaverules.Annual, From: d, Through: d, Status: leaverules.Planned}}
	want := leaverules.AnnualFor(d.Year, leaverules.FullTime, nil, 5, records, []workweek.Date{d})
	unpunched := leaverules.AnnualFor(d.Year, leaverules.FullTime, nil, 5, records, nil)
	if want.Used == unpunched.Used {
		t.Fatalf("PREMISE: the punch changes nothing (%d)", want.Used)
	}
	if got.Annual.Used != want.Used || got.Annual.Of != 5 {
		t.Errorf("the annual badge %+v, want AnnualFor's %d/5 (the punched day not counted)", got.Annual, want.Used)
	}
}

// TestEditorDB_TheOtherUnitsAreTheWeeksOwn (Q85 (a)'s boundary): another unit's labels on the previous week's Sunday
// and the next week's Monday are not the week's; the one inside it is.
func TestEditorDB_TheOtherUnitsAreTheWeeksOwn(t *testing.T) {
	w := newLeaveWorld(t)
	for _, n := range []int{-1, 3, 7} {
		w.plannedAt(w.employee, "annual", w.day(n), w.owner, w.venueB)
	}
	got := w.mustEditor(w.owner, w.employee, w.venueA, w.day(2))
	if len(got.Others) != 1 || got.Others[0].Day != w.day(3) {
		t.Errorf("the other units: %+v, want only B's label of %v", got.Others, w.day(3))
	}
}
