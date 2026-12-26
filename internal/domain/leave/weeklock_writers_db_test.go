package leave

// weeklock_writers_db_test.go -- M17-31 choice 9 for leave's writers, on real Postgres through the domain (the
// leaveWorld): in a locked unit-week Mark, Confirm, Cancel (of a pending and of an approved record) are
// tenant.ErrWeekLocked and Decide's record fails `week_locked`, and nothing is written -- no record, no step, no leave
// trail row -- including a record whose range crosses the week's boundary with only one of its two weeks locked; the
// order pin -- out of the actor's view the answer is the 404 a record or a person that does not exist gets, never
// ErrWeekLocked; and E1's "kilitli haftada yazılanlar" -- the plan's writes (a label, the end of a label by another
// label, the slice arm) and a planned label's Remove are written in the locked week, its Confirm is refused.
//
// The week is locked through the real lock (worklock.Service.Lock) with a numbers-only stand-in for M17-32's figures,
// as worklock_db_test.go does. Every record a test starts from is laid down while the week is still open (00161's belt
// binds the owner's fixture too). The world's days sit three weeks ahead: a Work Hours week may be locked in the future,
// and the plan's own lock (TS001) is far off.

import (
	"context"
	"errors"
	"log/slog"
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

// weekLocks is the world's lock service (the parity switch on for this business alone).
func (w *leaveWorld) weekLocks() *worklock.Service {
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

// lockBase locks base's week at venue A's unit as head office and returns the service, the unit and the week.
func (w *leaveWorld) lockBase() (*worklock.Service, tenant.Unit, workweek.Week) {
	w.t.Helper()
	svc := w.weekLocks()
	unit, week := tenant.Unit{LocationID: w.venueA}, workweek.WeekOf(w.base)
	dbenv.RetryLockWait(w.t, "PREMISE: head office locks base's week at A", worklock.ErrUnitBusy, func() error {
		_, err := svc.Lock(context.Background(), w.as(w.head), unit, week)
		return err
	})
	return svc, unit, week
}

// homedAtA adds an active full-time person homed at A, whose unit is A from long before base.
func (w *leaveWorld) homedAtA() uuid.UUID {
	w.t.Helper()
	p := uuid.New()
	w.person(p, &w.venueA, "active", "full_time", nil)
	w.unit(p, w.venueA, w.base.AddDays(-7*60))
	return p
}

// leaveWrites is everything a leave write leaves: the business's records, steps and leave trail rows.
func (w *leaveWorld) leaveWrites() (records, steps, trail int) {
	w.t.Helper()
	if err := w.ownerTx(false, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM leave_records WHERE tenant_id = $1),
		                                (SELECT count(*) FROM leave_steps WHERE tenant_id = $1),
		                                (SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND action LIKE 'leave.%')`, w.tenant).
			Scan(&records, &steps, &trail)
	}); err != nil {
		w.t.Fatalf("count the leave writes: %v", err)
	}
	return records, steps, trail
}

// nothingWritten fails the test when the leave writes moved from (records, steps, trail).
func (w *leaveWorld) nothingWritten(records, steps, trail int, what string) {
	w.t.Helper()
	if r, s, a := w.leaveWrites(); r != records || s != steps || a != trail {
		w.t.Errorf("%s wrote %d records, %d steps and %d trail rows, want none", what, r-records, s-steps, a-trail)
	}
}

// oneFailed asserts a one-record decision failed with class and decided nothing.
func oneFailed(t *testing.T, got Decided, err error, id uuid.UUID, class Failure, what string) {
	t.Helper()
	if err != nil {
		t.Errorf("%s: %v, want the record failed %q", what, err, class)
		return
	}
	if len(got.Succeeded) != 0 || len(got.Failed) != 1 || got.Failed[0].ID != id || got.Failed[0].Reason != class {
		t.Errorf("%s: %+v, want only %s failed %q", what, got, id, class)
	}
}

// TestWeekLockDB_LeaveWritersRefuseALockedWeek (choice 9's "izin Mark, Confirm, bekleyen ya da onaylı kaydın Cancel'ı,
// Decide"): with base's week locked at A, head office's
//   - Mark of a day in the week, and of two ranges that cross its boundary (the Sunday before → its Monday; its Sunday →
//     the Monday after -- the other week open each time): ErrWeekLocked;
//   - Confirm of a planned label in the week: ErrWeekLocked;
//   - Cancel of a pending record, an approved one, and an approved one crossing into the open week after: ErrWeekLocked;
//   - Decide (approve and reject) of a pending record, and approve of two pending records crossing the boundary either
//     way: each fails `week_locked`;
//
// and none writes a record, a step or a trail row. CONTROL: after the unlock the Mark and the Cancel are written.
func TestWeekLockDB_LeaveWritersRefuseALockedWeek(t *testing.T) {
	w := newLeaveWorld(t)
	ctx := context.Background()
	crosser, decider := w.homedAtA(), w.homedAtA()
	pending := w.record(rec{person: w.employee, code: "sick", from: w.day(1), to: w.day(1), born: "pending", by: w.branchA})
	approved := w.record(rec{person: w.employee, code: "sick", from: w.day(2), to: w.day(2), born: "approved"})
	label := w.planned(w.employee, "weekly_off", w.day(3), w.owner)
	approvedAcross := w.record(rec{person: crosser, code: "sick", from: w.day(6), to: w.day(7), born: "approved"})
	pendingFromBefore := w.record(rec{person: decider, code: "sick", from: w.day(-1), to: w.day(0), born: "pending", by: w.branchA})
	pendingBefore := w.record(rec{person: crosser, code: "sick", from: w.day(-2), to: w.day(-1), born: "pending", by: w.branchA})
	pendingAcrossAfter := w.record(rec{person: decider, code: "sick", from: w.day(6), to: w.day(7), born: "pending", by: w.branchA})
	locks, unit, week := w.lockBase()
	head := w.as(w.head)
	records, steps, trail := w.leaveWrites()

	for _, c := range []struct {
		what     string
		from, to workweek.Date
	}{
		{"a day in the locked week", w.day(4), w.day(4)},
		{"the Sunday before into the locked Monday", w.day(-1), w.day(0)},
		{"the locked Sunday into the Monday after", w.day(6), w.day(7)},
	} {
		_, err := w.svc.Mark(ctx, head, MarkCmd{EmployeeID: w.employee, Code: leaveCode("sick"), From: c.from, Through: c.to})
		wantIs(t, err, tenant.ErrWeekLocked, "Mark: "+c.what)
	}
	_, err := w.svc.Confirm(ctx, head, label)
	wantIs(t, err, tenant.ErrWeekLocked, "Confirm of a planned label in the locked week")
	for _, c := range []struct {
		what string
		id   uuid.UUID
	}{
		{"a pending record", pending},
		{"an approved record", approved},
		{"an approved record from the locked Sunday into the Monday after", approvedAcross},
	} {
		wantIs(t, w.svc.Cancel(ctx, head, c.id), tenant.ErrWeekLocked, "Cancel of "+c.what)
	}
	got, err := w.svc.Decide(ctx, head, DecideCmd{IDs: []uuid.UUID{pending}, Approve: true})
	oneFailed(t, got, err, pending, FailWeekLocked, "approve a pending record")
	got, err = w.svc.Decide(ctx, head, DecideCmd{IDs: []uuid.UUID{pending}, Reason: "not this week"})
	oneFailed(t, got, err, pending, FailWeekLocked, "reject a pending record")
	got, err = w.svc.Decide(ctx, head, DecideCmd{IDs: []uuid.UUID{pendingFromBefore}, Approve: true})
	oneFailed(t, got, err, pendingFromBefore, FailWeekLocked, "approve a record from the Sunday before into the locked Monday")
	got, err = w.svc.Decide(ctx, head, DecideCmd{IDs: []uuid.UUID{pendingAcrossAfter}, Approve: true})
	oneFailed(t, got, err, pendingAcrossAfter, FailWeekLocked, "approve a record from the locked Sunday into the Monday after")
	w.nothingWritten(records, steps, trail, "the refusals")
	for id, want := range map[uuid.UUID]string{pending: statePending, approved: stateApproved, label: statePlanned,
		approvedAcross: stateApproved, pendingFromBefore: statePending, pendingAcrossAfter: statePending} {
		if s := w.state(id); s != want {
			t.Errorf("record %s is %q after the refusals, want %q", id, s, want)
		}
	}
	// CONTROL: a record wholly in the open week before is decided -- the lock is the week's, not the person's.
	got, err = w.svc.Decide(ctx, head, DecideCmd{IDs: []uuid.UUID{pendingBefore}, Approve: true})
	if err != nil || len(got.Succeeded) != 1 {
		t.Errorf("CONTROL: a record of the open week before: %+v, %v; want it decided", got, err)
	}

	dbenv.RetryLockWait(t, "unlock", worklock.ErrUnitBusy, func() error {
		_, err := locks.Unlock(ctx, head, unit, week)
		return err
	})
	if _, err := w.svc.Mark(ctx, head, MarkCmd{EmployeeID: w.employee, Code: leaveCode("sick"), From: w.day(4), Through: w.day(4)}); err != nil {
		t.Errorf("CONTROL: the Mark after the unlock: %v", err)
	}
	if err := w.svc.Cancel(ctx, head, pending); err != nil {
		t.Errorf("CONTROL: the Cancel after the unlock: %v", err)
	}
}

// TestWeekLockDB_LeaveOutOfViewInALockedWeekIsTheSame404 (choice 9: the week step after the record's view and the
// person step): with base's week locked at A, branch B's
//   - Mark of A's person: ErrUnknownPerson, the answer a person who does not exist gets;
//   - Confirm of A's planned label, Cancel of A's pending and approved records: ErrUnknownRecord, the answer a record
//     that does not exist gets;
//   - Decide of A's pending record: ErrHeadOfficeOnly (deciding is head office's; the matrix answers before any record
//     is read);
//
// never ErrWeekLocked, and nothing is written. CONTROL: head office's same Mark, Confirm and Cancel are ErrWeekLocked.
func TestWeekLockDB_LeaveOutOfViewInALockedWeekIsTheSame404(t *testing.T) {
	w := newLeaveWorld(t)
	ctx := context.Background()
	pending := w.record(rec{person: w.employee, code: "sick", from: w.day(1), to: w.day(1), born: "pending", by: w.branchA})
	approved := w.record(rec{person: w.employee, code: "sick", from: w.day(2), to: w.day(2), born: "approved"})
	label := w.planned(w.employee, "weekly_off", w.day(3), w.owner)
	w.lockBase()
	branch, head := w.as(w.branchB), w.as(w.head)
	records, steps, trail := w.leaveWrites()
	notLocked := func(err error, want error, what string) {
		t.Helper()
		wantIs(t, err, want, what)
		if errors.Is(err, tenant.ErrWeekLocked) {
			t.Errorf("%s: the answer says the week is locked: %v", what, err)
		}
	}
	same := func(a, b error, what string) {
		t.Helper()
		if a != nil && b != nil && a.Error() != b.Error() {
			t.Errorf("%s: the out-of-view answer %q differs from the unknown one's %q", what, a, b)
		}
	}

	day := w.day(4)
	_, hidden := w.svc.Mark(ctx, branch, MarkCmd{EmployeeID: w.employee, Code: leaveCode("sick"), From: day, Through: day})
	_, unknown := w.svc.Mark(ctx, branch, MarkCmd{EmployeeID: uuid.New(), Code: leaveCode("sick"), From: day, Through: day})
	notLocked(hidden, ErrUnknownPerson, "branch B marks A's person in the locked week")
	same(hidden, unknown, "Mark")

	_, hidden = w.svc.Confirm(ctx, branch, label)
	_, unknown = w.svc.Confirm(ctx, branch, uuid.New())
	notLocked(hidden, ErrUnknownRecord, "branch B confirms A's label in the locked week")
	same(hidden, unknown, "Confirm")

	unknown = w.svc.Cancel(ctx, branch, uuid.New())
	for _, id := range []uuid.UUID{pending, approved} {
		hidden = w.svc.Cancel(ctx, branch, id)
		notLocked(hidden, ErrUnknownRecord, "branch B cancels A's record in the locked week")
		same(hidden, unknown, "Cancel")
	}

	_, err := w.svc.Decide(ctx, branch, DecideCmd{IDs: []uuid.UUID{pending}, Approve: true})
	notLocked(err, ErrHeadOfficeOnly, "branch B decides A's record in the locked week")
	w.nothingWritten(records, steps, trail, "the out-of-view refusals")

	_, err = w.svc.Mark(ctx, head, MarkCmd{EmployeeID: w.employee, Code: leaveCode("sick"), From: day, Through: day})
	wantIs(t, err, tenant.ErrWeekLocked, "CONTROL: head office's Mark")
	_, err = w.svc.Confirm(ctx, head, label)
	wantIs(t, err, tenant.ErrWeekLocked, "CONTROL: head office's Confirm")
	wantIs(t, w.svc.Cancel(ctx, head, pending), tenant.ErrWeekLocked, "CONTROL: head office's Cancel")
	w.nothingWritten(records, steps, trail, "the controls' refusals")
}

// TestWeekLockDB_ThePlanStillWritesInALockedWeek (E1, the card's "kilitli haftada yazılanlar"; ADR 0053 §2.5): with
// base's Work Hours week locked at A, through the real shift plan with this world's leave half (main.go's wiring),
//   - a label is written (an origin shift_plan record);
//   - another label on the same day ends it (the cancelled step naming the plan entry) and is written;
//   - the slice arm writes a slice on another day;
//   - the planned label's Remove (Cancel of a planned record) is written;
//   - CONTROL: a planned label's Confirm is ErrWeekLocked and writes no step.
//
// The week is still locked at the end.
func TestWeekLockDB_ThePlanStillWritesInALockedWeek(t *testing.T) {
	w := newLeaveWorld(t)
	ctx := context.Background()
	locks, unit, week := w.lockBase()
	p := w.plan()

	first := w.mustPress(p, w.owner, w.employee, w.venueA, "weekly_off", one(w.day(0)))
	if len(first.Labelled) != 1 {
		t.Fatalf("a label in the locked week: %+v, want one label written", first)
	}
	second := w.mustPress(p, w.owner, w.employee, w.venueA, "sick", one(w.day(0)))
	if len(second.Labelled) != 1 || len(second.Unlabelled) != 1 || second.Unlabelled[0] != first.Labelled[0] {
		t.Fatalf("another label in the locked week: %+v, want the first ended and one new", second)
	}
	if e := w.cancelEntry(first.Labelled[0]); e != second.Entry {
		t.Errorf("the first label's end names entry %s, want the plan write's %s", e, second.Entry)
	}
	if sl := w.mustPress(p, w.owner, w.employee, w.venueA, "", one(w.day(1)), nineToFive); len(sl.Created) != 1 {
		t.Errorf("the slice arm in the locked week: %+v, want one slice", sl)
	}
	if err := w.svc.Cancel(ctx, w.as(w.owner), second.Labelled[0]); err != nil {
		t.Errorf("the Remove of a planned label in the locked week: %v, want it written", err)
	}
	if s := w.state(second.Labelled[0]); s != stateCancelled {
		t.Errorf("the removed label is %q, want cancelled", s)
	}

	third := w.mustPress(p, w.owner, w.employee, w.venueA, "weekly_off", one(w.day(2)))
	if len(third.Labelled) != 1 {
		t.Fatalf("a third label: %+v", third)
	}
	_, err := w.svc.Confirm(ctx, w.as(w.owner), third.Labelled[0])
	wantIs(t, err, tenant.ErrWeekLocked, "CONTROL: the Confirm of a planned label in the locked week")
	if n := w.stepCount(third.Labelled[0]); n != 0 {
		t.Errorf("the refused Confirm left %d steps, want 0", n)
	}
	if st, err := locks.StateOf(ctx, w.tenant, unit, week); err != nil || !st.Locked {
		t.Errorf("the week after the plan's writes: %+v (%v), want still locked", st, err)
	}
}
