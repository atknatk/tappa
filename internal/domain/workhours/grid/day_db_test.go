package grid_test

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/parity"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/workhours/grid"
	"github.com/atknatk/tappa/internal/permission"
)

// dayQuery is the day modal's read of person on the world's week's day i at A.
func (w *gridWorld) dayQuery(person uuid.UUID, i int, mode workhours.DayMode, view permission.View) workhours.DayQuery {
	return workhours.DayQuery{
		GridQuery:  workhours.GridQuery{TenantID: w.tenant, Unit: tenant.Unit{LocationID: w.a}, Week: w.week, View: view, CardView: view},
		EmployeeID: person, Day: w.week.Monday().AddDays(i), Mode: mode,
	}
}

// TestDayDB_TheModalsFiguresAreTheGridRows: the modal's footer is the grid row's figure (one path): Wednesday's 240 at
// A in unit mode, the elsewhere box's 180 at B in elsewhere mode (scoped to B, its one other venue); the list is the
// recorded directions' picture and the window is the resolver's (the default cutoff on both ends).
func TestDayDB_TheModalsFiguresAreTheGridRows(t *testing.T) {
	w, svc, _ := newGridWorld(t)
	p := w.person(w.a)
	w.tap(p, w.a, 2, 9, "in")
	w.tap(p, w.a, 2, 13, "out")
	w.tap(p, w.b, 2, 14, "in")
	w.tap(p, w.b, 2, 17, "out")
	g, err := svc.Grid(w.ctx, workhours.GridQuery{TenantID: w.tenant, Unit: tenant.Unit{LocationID: w.a}, Week: w.week,
		View: permission.ViewAll(), CardView: permission.ViewAll()})
	if err != nil {
		t.Fatal(err)
	}
	row := rowOf(t, g, p)

	d, err := svc.Day(w.ctx, w.dayQuery(p, 2, workhours.DayUnit, permission.ViewAll()))
	if err != nil {
		t.Fatal(err)
	}
	if d.Worked != 240 || d.Row.Total != row.Total || d.Row.Cells != row.Cells || d.Locked {
		t.Errorf("unit mode: worked %d, row total %d (grid %d), locked %v; want the grid row's 240", d.Worked, d.Row.Total, row.Total, d.Locked)
	}
	if len(d.Rows) != 1 || d.Rows[0].In == nil || d.Rows[0].Out == nil || d.Rows[0].In.Direction != parity.In ||
		d.Rows[0].In.At.In(w.zone).Hour() != 9 || d.Rows[0].Out.At.In(w.zone).Hour() != 13 {
		t.Errorf("unit mode's list %+v, want one 09:00 → 13:00 pair", d.Rows)
	}
	if !d.Window || !d.End.After(d.Start) || d.End.Sub(d.Start) < 23*time.Hour {
		t.Errorf("the window %v → %v (%v), want a resolved business day", d.Start, d.End, d.Window)
	}

	e, err := svc.Day(w.ctx, w.dayQuery(p, 2, workhours.DayElsewhere, permission.ViewAll()))
	if err != nil {
		t.Fatal(err)
	}
	if e.Worked != 180 || e.ScopedTo != "m17-34 B" || len(e.Rows) != 1 || e.Rows[0].In.VenueID != w.b {
		t.Errorf("elsewhere mode: worked %d, scoped to %q, %d rows; want 180 at m17-34 B, one pair", e.Worked, e.ScopedTo, len(e.Rows))
	}
}

// TestDayDB_OnePersonAnswerForTheThreeCases is Kabul 1's reader half: a person out of the branch reader's scope, a
// person in no row of A's week and a person who does not exist get the same error (the handler's one 404), and a unit
// outside the view is the reader's refusal.
func TestDayDB_OnePersonAnswerForTheThreeCases(t *testing.T) {
	w, svc, _ := newGridWorld(t)
	outOfScope := w.person(w.b)
	w.tap(outOfScope, w.b, 2, 9, "in")
	w.tap(outOfScope, w.b, 2, 13, "out")
	noRow := w.person(w.b)
	for name, id := range map[string]uuid.UUID{"out of scope": outOfScope, "in no row": noRow, "not there": uuid.New()} {
		if _, err := svc.Day(w.ctx, w.dayQuery(id, 2, workhours.DayUnit, permission.ViewOf(w.a))); !errors.Is(err, grid.ErrUnknownPerson) {
			t.Errorf("%s: %v, want ErrUnknownPerson", name, err)
		}
	}
	if _, err := svc.Day(w.ctx, w.dayQuery(noRow, 2, workhours.DayUnit, permission.ViewOf(w.b))); !errors.Is(err, grid.ErrInvalid) {
		t.Errorf("a unit out of view: %v, want ErrInvalid", err)
	}
}

// TestDayDB_ABranchInALockedWeekReadsItsLiveElsewhere is security requirement (a) on the database: the week is locked
// with 180 elsewhere minutes, then a late pair at B adds 60. Head office's elsewhere footer is the snapshot's 180; a
// branch reader of A gets its live box (240) -- never the snapshot's elsewhere figure, which is head office's.
func TestDayDB_ABranchInALockedWeekReadsItsLiveElsewhere(t *testing.T) {
	w, svc, locks := newGridWorld(t)
	p := w.person(w.a)
	w.tap(p, w.a, 2, 9, "in")
	w.tap(p, w.a, 2, 13, "out")
	w.tap(p, w.b, 2, 14, "in")
	w.tap(p, w.b, 2, 17, "out")
	if _, err := locks.Lock(w.ctx, gridActor{w.tenant, w.head}, tenant.Unit{LocationID: w.a}, w.week); err != nil {
		t.Fatalf("PREMISE: head office locks the week: %v", err)
	}
	w.tap(p, w.b, 2, 18, "in")
	w.tap(p, w.b, 2, 19, "out")

	head, err := svc.Day(w.ctx, w.dayQuery(p, 2, workhours.DayElsewhere, permission.ViewAll()))
	if err != nil {
		t.Fatal(err)
	}
	branch, err := svc.Day(w.ctx, w.dayQuery(p, 2, workhours.DayElsewhere, permission.ViewOf(w.a)))
	if err != nil {
		t.Fatal(err)
	}
	if !head.Locked || !branch.Locked {
		t.Fatalf("PREMISE: the modal obeys the home unit's lock (head %v, branch %v)", head.Locked, branch.Locked)
	}
	if head.Worked != 180 {
		t.Errorf("head office's elsewhere footer %d, want the snapshot's 180", head.Worked)
	}
	if branch.Worked != 240 {
		t.Errorf("the branch's elsewhere footer %d, want its live 240 (the snapshot's 180 is head office's)", branch.Worked)
	}
	if len(branch.Hidden) != 1 || branch.Hidden[0].Minutes != 240 || len(branch.Rows) != 0 {
		t.Errorf("the branch's elsewhere read %+v rows, %+v sentences; want B's sentence with 240 and no rows", branch.Rows, branch.Hidden)
	}
}
