package leave

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/domain/leaverules"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
)

// TestConfirmDB (choice 3, third eye O3).
func TestConfirmDB(t *testing.T) {
	w := newLeaveWorld(t)
	ctx := context.Background()

	t.Run("an unknown record and one out of view get the same 404", func(t *testing.T) {
		label := w.planned(w.employee, "weekly_off", w.day(0), w.owner)
		_, unknown := w.svc.Confirm(ctx, w.as(w.branchB), uuid.New())
		_, hidden := w.svc.Confirm(ctx, w.as(w.branchB), label)
		wantIs(t, unknown, ErrUnknownRecord, "an unknown record")
		wantIs(t, hidden, ErrUnknownRecord, "a record of branch A, asked by branch B")
		// CONTROL: branch A confirms it; the record itself is no overlap.
		if got, err := w.svc.Confirm(ctx, w.as(w.branchA), label); err != nil || got != leaverules.Approved {
			t.Errorf("CONTROL: branch A's weekly off: %v, %v; want approved", got, err)
		}
		if s := w.state(label); s != stateApproved {
			t.Errorf("the confirmed label is %q", s)
		}
		// Already confirmed: 409.
		_, err := w.svc.Confirm(ctx, w.as(w.branchA), label)
		wantIs(t, err, ErrNotPlanned, "a second confirmation")
	})

	t.Run("a cancelled label is 409", func(t *testing.T) {
		label := w.planned(w.employee, "weekly_off", w.day(7), w.owner)
		w.step(label, "cancelled", w.owner)
		_, err := w.svc.Confirm(ctx, w.as(w.branchA), label)
		wantIs(t, err, ErrNotPlanned, "a cancelled label")
	})

	t.Run("a branch manager's crediting label is confirmed pending", func(t *testing.T) {
		label := w.planned(w.employee, "annual", w.day(8), w.owner)
		got, err := w.svc.Confirm(ctx, w.as(w.branchA), label)
		if err != nil || got != leaverules.Pending || w.state(label) != statePending {
			t.Errorf("branch A's annual label: %v, %v, state %q; want pending", got, err, w.state(label))
		}
	})

	t.Run("the annual gate does not count the label twice; the sick limit counts it as new", func(t *testing.T) {
		a := newLeaveWorld(t)
		a.exec(`INSERT INTO annual_leave_entitlements (tenant_id, employee_id, days, effective_from, created_by) VALUES ($1, $2, 1, $3, $4)`,
			a.tenant, a.employee, pgDay(workweek.Date{Year: a.base.Year, Month: time.January, Day: 1}), a.owner)
		label := a.planned(a.employee, "annual", a.day(0), a.owner)
		if _, err := a.svc.Confirm(ctx, a.as(a.owner), label); err != nil {
			t.Errorf("the one annual day's label: %v, want it confirmed (counted once)", err)
		}

		s := newLeaveWorld(t)
		s.types(sickLimit(1))
		s.record(rec{person: s.employee, code: "sick", from: s.day(1), to: s.day(1), born: "approved"})
		sick := s.planned(s.employee, "sick", s.day(0), s.owner)
		var g *GateError
		if _, err := s.svc.Confirm(ctx, s.as(s.owner), sick); !errors.As(err, &g) || g.Reason != leaverules.ReasonSickLimit {
			t.Errorf("a sick label before the one full day: %v, want the sick limit", err)
		}
	})

	t.Run("an archived person is 409", func(t *testing.T) {
		p := uuid.New()
		w.person(p, &w.venueA, "active", "full_time", nil)
		w.unit(p, w.venueA, w.base.AddDays(-7*60))
		label := w.planned(p, "weekly_off", w.day(9), w.owner)
		w.exec(`UPDATE employees SET status = 'deactivated', deactivated_at = now() WHERE tenant_id = $1 AND id = $2`, w.tenant, p)
		_, err := w.svc.Confirm(ctx, w.as(w.branchA), label)
		wantIs(t, err, ErrArchived, "an archived person's label")
	})
}

// TestCancelDB (choice 5).
func TestCancelDB(t *testing.T) {
	w := newLeaveWorld(t)
	ctx := context.Background()
	for i, born := range []string{"planned", "pending", "approved"} {
		d := w.day(i)
		var id uuid.UUID
		if born == "planned" {
			id = w.planned(w.employee, "sick", d, w.owner)
		} else {
			id = w.record(rec{person: w.employee, code: "sick", from: d, to: d, born: born, by: w.branchA})
		}
		if err := w.svc.Cancel(ctx, w.as(w.branchA), id); err != nil {
			t.Errorf("cancel a %s record: %v", born, err)
		}
		if s := w.state(id); s != stateCancelled {
			t.Errorf("the %s record is %q after the cancel", born, s)
		}
		// A second cancel is told the record is gone -- not "not pending".
		err := w.svc.Cancel(ctx, w.as(w.branchA), id)
		wantIs(t, err, ErrNotLive, "a second cancel")
		if errors.Is(err, ErrNotPending) {
			t.Errorf("a second cancel answers not_pending: %v", err)
		}
	}
	t.Run("out of view is 404", func(t *testing.T) {
		id := w.record(rec{person: w.employee, code: "sick", from: w.day(5), to: w.day(5), born: "approved"})
		wantIs(t, w.svc.Cancel(ctx, w.as(w.branchB), id), ErrUnknownRecord, "branch B cancels branch A's record")
	})
	t.Run("a departed person's approved leave can be cancelled", func(t *testing.T) {
		p := uuid.New()
		last := w.day(-30)
		w.person(p, &w.venueA, "active", "full_time", &last)
		w.unit(p, w.venueA, w.base.AddDays(-7*60))
		id := w.record(rec{person: p, code: "annual", from: w.day(-31), to: w.day(-31), born: "approved"})
		if err := w.svc.Cancel(ctx, w.as(w.owner), id); err != nil {
			t.Errorf("cancel a leaver's approved leave: %v", err)
		}
	})
}

// TestDecideDB (choice 4).
func TestDecideDB(t *testing.T) {
	ctx := context.Background()

	t.Run("partial success and every failure class", func(t *testing.T) {
		w := newLeaveWorld(t)
		w.types(sickLimit(1))
		ok := w.record(rec{person: w.employee, code: "annual", from: w.day(0), to: w.day(0), born: "pending", by: w.branchA})
		notPending := w.record(rec{person: w.employee, code: "annual", from: w.day(1), to: w.day(1), born: "approved"})
		own := w.record(rec{person: w.employee, code: "annual", from: w.day(2), to: w.day(2), born: "pending", by: w.head})
		// limit: two pending sick days with a limit of one -- the second's approval goes past it once the first is
		// approved? Both count on the actual side already, so the limit is met by the approved sick day before them.
		w.record(rec{person: w.employee, code: "sick", from: w.day(3), to: w.day(3), born: "approved"})
		limit := w.record(rec{person: w.employee, code: "sick", from: w.day(4), to: w.day(4), born: "pending", by: w.branchA})
		leaver := uuid.New()
		last := w.day(5)
		w.person(leaver, &w.venueA, "active", "full_time", &last)
		w.unit(leaver, w.venueA, w.base.AddDays(-7*60))
		outside := w.record(rec{person: leaver, code: "annual", from: w.day(6), to: w.day(6), born: "pending", by: w.branchA})
		linked := uuid.New()
		w.person(linked, &w.venueA, "active", "full_time", nil)
		w.unit(linked, w.venueA, w.base.AddDays(-7*60))
		w.link(linked, w.head)
		ownRow := w.record(rec{person: linked, code: "annual", from: w.day(7), to: w.day(7), born: "pending", by: w.branchA})

		got, err := w.svc.Decide(ctx, w.as(w.head), DecideCmd{IDs: []uuid.UUID{ok, notPending, own, limit, outside, ownRow}, Approve: true})
		if err != nil {
			t.Fatalf("the batch: %v", err)
		}
		if len(got.Succeeded) != 1 || got.Succeeded[0] != ok {
			t.Errorf("succeeded %v, want only %s", got.Succeeded, ok)
		}
		want := map[uuid.UUID]Failure{notPending: FailNotPending, own: FailWrittenByYou, limit: FailLimit, outside: FailEmployment, ownRow: FailOwnRow}
		for _, f := range got.Failed {
			if want[f.ID] != f.Reason {
				t.Errorf("%s failed %q, want %q", f.ID, f.Reason, want[f.ID])
			}
			delete(want, f.ID)
		}
		if len(want) != 0 {
			t.Errorf("missing failures: %v", want)
		}
		if w.state(ok) != stateApproved || w.state(own) != statePending {
			t.Errorf("states after the batch: %q and %q", w.state(ok), w.state(own))
		}
	})

	t.Run("an unknown id or another business's drops the whole batch with the same 404", func(t *testing.T) {
		w := newLeaveWorld(t)
		other := newLeaveWorld(t)
		pending := w.record(rec{person: w.employee, code: "annual", from: w.day(0), to: w.day(0), born: "pending", by: w.branchA})
		foreign := other.record(rec{person: other.employee, code: "annual", from: other.day(0), to: other.day(0), born: "pending", by: other.branchA})
		_, e1 := w.svc.Decide(ctx, w.as(w.head), DecideCmd{IDs: []uuid.UUID{pending, uuid.New()}, Approve: true})
		_, e2 := w.svc.Decide(ctx, w.as(w.head), DecideCmd{IDs: []uuid.UUID{pending, foreign}, Approve: true})
		wantIs(t, e1, ErrUnknownRecord, "an unknown id")
		wantIs(t, e2, ErrUnknownRecord, "another business's id")
		if e1 != nil && e2 != nil && e1.Error() != e2.Error() {
			t.Errorf("the answers differ: %q, %q", e1, e2)
		}
		if w.state(pending) != statePending {
			t.Errorf("the visible record was decided: %q", w.state(pending))
		}
	})

	t.Run("an out-of-view id drops the batch too (a widened matrix)", func(t *testing.T) {
		w := newLeaveWorld(t)
		pending := w.record(rec{person: w.employee, code: "annual", from: w.day(0), to: w.day(0), born: "pending"})
		// ActLeaveDecide is head office's today, so no decision meets a record out of its view. The rule is written
		// all the same: a matrix widened to let a branch manager decide within its branch must still drop a batch
		// naming another branch's record with the one 404.
		w.svc.matrix = func(a permission.Actor, act permission.Act, target permission.Target) permission.Decision {
			if act == permission.ActLeaveDecide && permission.Branch(a) {
				return permission.Decide(a, permission.ActLeaveMark, target)
			}
			return permission.Decide(a, act, target)
		}
		defer func() { w.svc.matrix = permission.Decide }()
		_, err := w.svc.Decide(ctx, w.as(w.branchB), DecideCmd{IDs: []uuid.UUID{pending}, Approve: true})
		wantIs(t, err, ErrUnknownRecord, "branch B decides branch A's record")
		// CONTROL: branch A's own record passes the lookup -- and meets 00144's belt, which knows no widened matrix.
		_, err = w.svc.Decide(ctx, w.as(w.branchA), DecideCmd{IDs: []uuid.UUID{pending}, Approve: true})
		if errors.Is(err, ErrUnknownRecord) || !errors.Is(err, ErrHeadOfficeOnly) {
			t.Errorf("CONTROL: branch A: %v, want past the lookup and refused by the belt", err)
		}
		if w.state(pending) != statePending {
			t.Errorf("the record was decided: %q", w.state(pending))
		}
	})

	t.Run("the writer does not decide; another head office does; the lone owner decides stamped", func(t *testing.T) {
		w := newLeaveWorld(t)
		w.types(func(code string) (bool, bool, any, any) {
			active, _, full, half := preset(code)
			return active, code == "weekly_off", full, half
		})
		mine := w.mustMark(w.head, w.employee, "weekly_off", w.day(0))
		if mine.Status != leaverules.Pending {
			t.Fatalf("PREMISE: head office's weekly off with approval required is %v", mine.Status)
		}
		got, err := w.svc.Decide(ctx, w.as(w.head), DecideCmd{IDs: []uuid.UUID{mine.RecordID}, Approve: true})
		if err != nil || len(got.Failed) != 1 || got.Failed[0].Reason != FailWrittenByYou {
			t.Errorf("the writer's own decision: %+v, %v; want written_by_you", got, err)
		}
		second := uuid.New()
		w.admin(second, "manager", "all")
		if got, err := w.svc.Decide(ctx, w.as(second), DecideCmd{IDs: []uuid.UUID{mine.RecordID}, Approve: true}); err != nil || len(got.Succeeded) != 1 {
			t.Errorf("another head office: %+v, %v", got, err)
		}

		lone := newLeaveWorldWith(t, false)
		lone.types(func(code string) (bool, bool, any, any) {
			active, _, full, half := preset(code)
			return active, code == "weekly_off", full, half
		})
		own := lone.mustMark(lone.owner, lone.employee, "weekly_off", lone.day(0))
		got, err = lone.svc.Decide(ctx, lone.as(lone.owner), DecideCmd{IDs: []uuid.UUID{own.RecordID}, Approve: true})
		if err != nil || len(got.Succeeded) != 1 {
			t.Fatalf("the lone owner's decision: %+v, %v", got, err)
		}
		if d := lone.trailDetails()[ActionApproved]; len(d) != 1 || !strings.Contains(d[0], `"self_reviewed_own_entry": true`) {
			t.Errorf("the lone owner's approval trail %v, want self_reviewed_own_entry", d)
		}
	})

	t.Run("the writer is whoever put the record to pending", func(t *testing.T) {
		w := newLeaveWorld(t)
		w.types(func(code string) (bool, bool, any, any) {
			active, _, full, half := preset(code)
			return active, code == "weekly_off", full, half
		})
		label := w.planned(w.employee, "weekly_off", w.day(0), w.owner)
		if got, err := w.svc.Confirm(ctx, w.as(w.head), label); err != nil || got != leaverules.Pending {
			t.Fatalf("PREMISE: head office confirms the owner's label pending: %v, %v", got, err)
		}
		got, err := w.svc.Decide(ctx, w.as(w.head), DecideCmd{IDs: []uuid.UUID{label}, Approve: true})
		if err != nil || len(got.Failed) != 1 || got.Failed[0].Reason != FailWrittenByYou {
			t.Errorf("the submitter's decision: %+v, %v; want written_by_you", got, err)
		}
		got, err = w.svc.Decide(ctx, w.as(w.owner), DecideCmd{IDs: []uuid.UUID{label}, Approve: true})
		if err != nil || len(got.Succeeded) != 1 {
			t.Fatalf("the planner's decision: %+v, %v", got, err)
		}
		if d := w.trailDetails()[ActionApproved]; len(d) != 1 || strings.Contains(d[0], "self_reviewed_own_entry") {
			t.Errorf("the planner's approval trail %v, want no self-review stamp", d)
		}
	})

	t.Run("a branch manager is refused; a rejection carries its reason", func(t *testing.T) {
		w := newLeaveWorld(t)
		pending := w.record(rec{person: w.employee, code: "annual", from: w.day(0), to: w.day(0), born: "pending", by: w.branchA})
		_, err := w.svc.Decide(ctx, w.as(w.branchA), DecideCmd{IDs: []uuid.UUID{pending}, Approve: true})
		wantIs(t, err, ErrHeadOfficeOnly, "a branch manager's decision")
		if got, err := w.svc.Decide(ctx, w.as(w.head), DecideCmd{IDs: []uuid.UUID{pending}, Reason: "Too many at once"}); err != nil || len(got.Succeeded) != 1 {
			t.Fatalf("head office's rejection: %+v, %v", got, err)
		}
		if w.state(pending) != stateRejected {
			t.Errorf("the rejected record is %q", w.state(pending))
		}
	})
}

// TestOwnRowDB (ADR 0037; 00144's leave_not_on_own_row).
func TestOwnRowDB(t *testing.T) {
	w := newLeaveWorld(t)
	ctx := context.Background()
	linked := uuid.New()
	w.person(linked, &w.venueA, "active", "full_time", nil)
	w.unit(linked, w.venueA, w.base.AddDays(-7*60))
	w.link(linked, w.branchA)

	_, err := w.mark(w.branchA, linked, "annual", w.day(0), w.day(0))
	wantIs(t, err, ErrOwnRow, "a linked manager's own mark")
	label := w.planned(linked, "weekly_off", w.day(1), w.owner)
	_, err = w.svc.Confirm(ctx, w.as(w.branchA), label)
	wantIs(t, err, ErrOwnRow, "a linked manager confirms their own label")
	real := w.record(rec{person: linked, code: "annual", from: w.day(2), to: w.day(2), born: "approved"})
	wantIs(t, w.svc.Cancel(ctx, w.as(w.branchA), real), ErrOwnRow, "a linked manager cancels their own real leave")

	t.Run("the belt refuses when the Go gate is skipped", func(t *testing.T) {
		err := w.data.WithTenant(ctx, w.tenant, func(ctx context.Context, tx pgx.Tx) error {
			if err := w.as(w.branchA).Mark(ctx, tx); err != nil {
				return err
			}
			_, err := store.New(tx).InsertLeaveRecord(ctx, store.InsertLeaveRecordParams{TenantID: w.tenant, EmployeeID: linked,
				TypeCode: "weekly_off", StartDay: pgDay(w.day(3)), EndDay: pgDay(w.day(3)), BornStatus: "approved", CreatedBy: w.branchA})
			return err
		})
		wantIs(t, leaveRefusal(err), ErrOwnRow, "the belt")
	})

	t.Run("an owner's own row passes, stamped self_decided", func(t *testing.T) {
		o := newLeaveWorld(t)
		mine := uuid.New()
		o.person(mine, &o.venueA, "active", "full_time", nil)
		o.unit(mine, o.venueA, o.base.AddDays(-7*60))
		o.link(mine, o.owner)
		o.mustMark(o.owner, mine, "annual", o.day(0))
		if d := o.trailDetails()[ActionMarked]; len(d) != 1 || !strings.Contains(d[0], `"self_decided": true`) {
			t.Errorf("the owner's own mark trail %v, want self_decided", d)
		}
	})
}

// TestViewDB (M17-20's definition, third eye Y1, second round Y1, fourth round O2).
func TestViewDB(t *testing.T) {
	ctx := context.Background()

	t.Run("after a transfer the new branch does not see the old branch's record", func(t *testing.T) {
		w := newLeaveWorld(t)
		old := w.record(rec{person: w.employee, code: "sick", from: w.day(0), to: w.day(0), born: "approved"})
		label := w.planned(w.employee, "weekly_off", w.day(1), w.owner)
		w.unit(w.employee, w.venueB, w.base.AddDays(7))
		wantIs(t, w.svc.Cancel(ctx, w.as(w.branchB), old), ErrUnknownRecord, "branch B cancels A's old record")
		_, err := w.svc.Confirm(ctx, w.as(w.branchB), label)
		wantIs(t, err, ErrUnknownRecord, "branch B confirms A's old label")
		if _, err := w.svc.Confirm(ctx, w.as(w.branchA), label); err != nil {
			t.Errorf("CONTROL: branch A confirms its own week's label: %v", err)
		}
		got, err := w.svc.PersonLeave(ctx, w.as(w.branchB), w.employee, workweek.Range{From: w.day(0), Through: w.day(14)})
		if err != nil || len(got) != 0 {
			t.Errorf("branch B's reader: %v, %v; want nothing", got, err)
		}
		got, err = w.svc.PersonLeave(ctx, w.as(w.branchA), w.employee, workweek.Range{From: w.day(0), Through: w.day(14)})
		if err != nil || len(got) != 2 {
			t.Errorf("branch A's reader: %v, %v; want the record and the confirmed label", got, err)
		}
	})

	t.Run("a record before the first row resolves to the earliest row", func(t *testing.T) {
		w := newLeaveWorld(t)
		p := uuid.New()
		w.person(p, &w.venueA, "active", "full_time", nil)
		w.unit(p, w.venueA, w.base) // the first row: X = A, from base
		early := w.record(rec{person: p, code: "sick", from: w.day(-3), to: w.day(-3), born: "approved"})
		w.unit(p, w.venueB, w.base.AddDays(7)) // moved to Y = B
		w.exec(`UPDATE employees SET location_id = $3 WHERE tenant_id = $1 AND id = $2`, w.tenant, p, w.venueB)
		wantIs(t, w.svc.Cancel(ctx, w.as(w.branchB), early), ErrUnknownRecord, "Y's manager")
		got, err := w.svc.PersonLeave(ctx, w.as(w.branchA), p, workweek.Range{From: w.day(-7), Through: w.day(0)})
		if err != nil || len(got) != 1 {
			t.Errorf("X's reader: %v, %v; want the record", got, err)
		}
		// POSITIVE CONTROL: a definition that falls to the profile venue would show it to Y.
		w.svc.home = func([]tenant.UnitAssignment, workweek.Date) uuid.UUID { return w.venueB }
		got, err = w.svc.PersonLeave(ctx, w.as(w.branchB), p, workweek.Range{From: w.day(-7), Through: w.day(0)})
		if err != nil || len(got) != 1 {
			t.Errorf("CONTROL: the profile twin shows Y the record: %v, %v", got, err)
		}
		w.svc.home = homeUnit
	})

	t.Run("a person with no unit row is head office's alone", func(t *testing.T) {
		w := newLeaveWorld(t)
		p := uuid.New()
		w.person(p, &w.venueA, "active", "full_time", nil) // homed at A, but no dated row (before M17-43, a /v1 placement)
		id := w.record(rec{person: p, code: "sick", from: w.day(0), to: w.day(0), born: "approved"})
		wantIs(t, w.svc.Cancel(ctx, w.as(w.branchA), id), ErrUnknownRecord, "branch A")
		for _, who := range []uuid.UUID{w.head, w.owner} {
			got, err := w.svc.PersonLeave(ctx, w.as(who), p, workweek.Range{From: w.day(0), Through: w.day(0)})
			if err != nil || len(got) != 1 {
				t.Errorf("%s's reader: %v, %v", who, got, err)
			}
		}
		_, err := w.mark(w.branchA, p, "weekly_off", w.day(1), w.day(1))
		wantIs(t, err, ErrDaysOutOfView, "branch A's mark of a row-less person")

		// CONTROL: a first row AFTER the record's last Monday is a row, not none: the record resolves to it.
		q := uuid.New()
		w.person(q, &w.venueA, "active", "full_time", nil)
		w.unit(q, w.venueA, w.base.AddDays(21))
		early := w.record(rec{person: q, code: "sick", from: w.day(0), to: w.day(0), born: "approved"})
		got, err := w.svc.PersonLeave(ctx, w.as(w.branchA), q, workweek.Range{From: w.day(0), Through: w.day(0)})
		if err != nil || len(got) != 1 || got[0].ID != early {
			t.Errorf("CONTROL: the earliest row's branch: %v, %v", got, err)
		}
	})

	// M17-43 lifts M17-22's named cost (Kabul 12): a /v1 placement now writes the person's first unit row (source 'api',
	// no writer -- 00167), and that row is a row like any other: the record is its branch's, not head office's alone.
	t.Run("a /v1 placement's api row is its branch's", func(t *testing.T) {
		w := newLeaveWorld(t)
		p := uuid.New()
		w.person(p, &w.venueA, "active", "full_time", nil)
		w.exec(`INSERT INTO employee_unit_assignments (tenant_id, employee_id, location_id, effective_from, source) VALUES ($1, $2, $3, $4, 'api')`,
			w.tenant, p, w.venueA, pgDay(w.base))
		id := w.record(rec{person: p, code: "sick", from: w.day(0), to: w.day(0), born: "approved"})
		got, err := w.svc.PersonLeave(ctx, w.as(w.branchA), p, workweek.Range{From: w.day(0), Through: w.day(0)})
		if err != nil || len(got) != 1 || got[0].ID != id {
			t.Errorf("branch A's reader of an api-placed person: %v, %v; want the record", got, err)
		}
		if got, err := w.svc.PersonLeave(ctx, w.as(w.branchB), p, workweek.Range{From: w.day(0), Through: w.day(0)}); err != nil || len(got) != 0 {
			t.Errorf("CONTROL: branch B's reader: %v, %v; want nothing", got, err)
		}
	})

	t.Run("one read of the unit rows", func(t *testing.T) {
		w := newLeaveWorld(t)
		w.record(rec{person: w.employee, code: "sick", from: w.day(0), to: w.day(20), born: "approved"})
		other := uuid.New()
		w.person(other, &w.venueA, "active", "full_time", nil)
		w.unit(other, w.venueA, w.base.AddDays(-7))
		w.record(rec{person: other, code: "annual", from: w.day(1), to: w.day(1), born: "approved"})
		var counter unitReads
		w.svc.wrap = counter.wrap
		defer func() { w.svc.wrap = nil }()
		if _, err := w.svc.PersonLeave(ctx, w.as(w.branchA), w.employee, workweek.Range{From: w.day(0), Through: w.day(20)}); err != nil {
			t.Fatal(err)
		}
		if n := counter.n(); n != 1 {
			t.Errorf("a ranged record's view read the unit rows %d times, want 1", n)
		}
		counter.reset()
		if _, err := w.svc.PeopleLeave(ctx, w.as(w.branchA), []uuid.UUID{w.employee, other}, workweek.WeekOf(w.day(0)).Range()); err != nil {
			t.Fatal(err)
		}
		if n := counter.n(); n != 1 {
			t.Errorf("a grid week read the unit rows %d times, want 1", n)
		}
		// The lookup (view.go) reads them once too: a Confirm and a Cancel each read the rows one time.
		label := w.planned(w.employee, "weekly_off", w.day(21), w.owner)
		counter.reset()
		if _, err := w.svc.Confirm(ctx, w.as(w.branchA), label); err != nil {
			t.Fatal(err)
		}
		if n := counter.n(); n != 1 {
			t.Errorf("a Confirm read the unit rows %d times, want 1", n)
		}
		counter.reset()
		if err := w.svc.Cancel(ctx, w.as(w.branchA), label); err != nil {
			t.Fatal(err)
		}
		if n := counter.n(); n != 1 {
			t.Errorf("a Cancel read the unit rows %d times, want 1", n)
		}
	})
}

// TestOtherApproverDB (third eye Y2, round 2): the four-eyes exception's Go half, measured alone -- 00144's belt reads
// the same set again, and failureOf maps its refusal to the same class, so through Decide the belt masks this one.
func TestOtherApproverDB(t *testing.T) {
	ctx := context.Background()
	ask := func(t *testing.T, w *leaveWorld, decider, person uuid.UUID) bool {
		t.Helper()
		var got bool
		if err := w.data.WithTenant(ctx, w.tenant, func(ctx context.Context, tx pgx.Tx) error {
			var err error
			got, err = otherApprover(ctx, tx, store.New(tx), w.tenant, decider, person)
			return err
		}); err != nil {
			t.Fatalf("otherApprover: %v", err)
		}
		return got
	}

	t.Run("a head-office manager is another approver; the person's own linked login is not", func(t *testing.T) {
		w := newLeaveWorld(t)
		if !ask(t, w, w.owner, w.employee) {
			t.Error("the owner's other approver: a head-office manager is not counted")
		}
		w.link(w.employee, w.head)
		if ask(t, w, w.owner, w.employee) {
			t.Error("the person's own linked head-office login is counted as another approver")
		}
	})

	t.Run("the owner alone: branch managers are not approvers", func(t *testing.T) {
		w := newLeaveWorldWith(t, false)
		if ask(t, w, w.owner, w.employee) {
			t.Error("the lone owner has another approver (two branch managers exist)")
		}
	})

	t.Run("the owner's own entry with another approver is refused before the belt", func(t *testing.T) {
		w := newLeaveWorld(t)
		id := w.record(rec{person: w.employee, code: "sick", from: w.day(0), to: w.day(0), born: "pending", by: w.owner})
		steps := unitReads{match: "INSERT INTO leave_steps"}
		w.svc.wrap = steps.wrap
		defer func() { w.svc.wrap = nil }()
		got, err := w.svc.Decide(ctx, w.as(w.owner), DecideCmd{IDs: []uuid.UUID{id}, Approve: true})
		if err != nil || len(got.Succeeded) != 0 || len(got.Failed) != 1 || got.Failed[0].Reason != FailWrittenByYou {
			t.Fatalf("the owner's own entry: %+v, %v; want written_by_you", got, err)
		}
		if n := steps.n(); n != 0 {
			t.Errorf("the step INSERT ran %d time(s): the refusal was the belt's, not the Go gate's", n)
		}
		// CONTROL: the counter sees the INSERT -- the head-office manager decides the same record.
		got, err = w.svc.Decide(ctx, w.as(w.head), DecideCmd{IDs: []uuid.UUID{id}, Approve: true})
		if err != nil || len(got.Succeeded) != 1 {
			t.Fatalf("CONTROL: head office decides: %+v, %v", got, err)
		}
		if n := steps.n(); n != 1 {
			t.Errorf("CONTROL: the step INSERT counted %d time(s), want 1", n)
		}
	})
}

// unitReads counts the statements that read employee_unit_assignments -- or, with match set, that carry match.
type unitReads struct {
	mu    sync.Mutex
	count int
	match string
}

func (u *unitReads) wrap(inner store.DBTX) store.DBTX { return countingDBTX{inner: inner, u: u} }
func (u *unitReads) n() int                           { u.mu.Lock(); defer u.mu.Unlock(); return u.count }
func (u *unitReads) reset()                           { u.mu.Lock(); defer u.mu.Unlock(); u.count = 0 }
func (u *unitReads) see(sql string) {
	match := u.match
	if match == "" {
		match = "employee_unit_assignments"
	}
	if strings.Contains(sql, match) {
		u.mu.Lock()
		u.count++
		u.mu.Unlock()
	}
}

type countingDBTX struct {
	inner store.DBTX
	u     *unitReads
}

func (c countingDBTX) Exec(ctx context.Context, sql string, args ...interface{}) (pgconn.CommandTag, error) {
	c.u.see(sql)
	return c.inner.Exec(ctx, sql, args...)
}

func (c countingDBTX) Query(ctx context.Context, sql string, args ...interface{}) (pgx.Rows, error) {
	c.u.see(sql)
	return c.inner.Query(ctx, sql, args...)
}

func (c countingDBTX) QueryRow(ctx context.Context, sql string, args ...interface{}) pgx.Row {
	c.u.see(sql)
	return c.inner.QueryRow(ctx, sql, args...)
}

// TestConcurrencyDB (-race; choices 6 and 10).
func TestConcurrencyDB(t *testing.T) {
	ctx := context.Background()

	t.Run("N writes of one day: exactly one", func(t *testing.T) {
		w := newLeaveWorld(t)
		const n = 8
		var wg sync.WaitGroup
		errs := make([]error, n)
		for i := range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, errs[i] = w.mark(w.owner, w.employee, "weekly_off", w.day(0), w.day(0))
			}()
		}
		wg.Wait()
		ok := 0
		for _, err := range errs {
			switch {
			case err == nil:
				ok++
			case !errors.Is(err, ErrOverlap):
				t.Errorf("a losing write: %v, want the overlap", err)
			}
		}
		if ok != 1 {
			t.Errorf("%d writes passed, want exactly 1", ok)
		}
	})

	t.Run("two writes of the limit's last day: exactly one", func(t *testing.T) {
		w := newLeaveWorld(t)
		w.types(sickLimit(1))
		var wg sync.WaitGroup
		errs := make([]error, 2)
		for i := range 2 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, errs[i] = w.mark(w.owner, w.employee, "sick", w.day(i), w.day(i))
			}()
		}
		wg.Wait()
		ok := 0
		for _, err := range errs {
			if err == nil {
				ok++
			} else if !errors.Is(err, ErrGate) {
				t.Errorf("the losing write: %v, want the sick limit", err)
			}
		}
		if ok != 1 {
			t.Errorf("%d writes passed, want exactly 1", ok)
		}
	})

	t.Run("two first writes of two people materialise without a deadlock", func(t *testing.T) {
		w := newLeaveWorld(t)
		second := uuid.New()
		w.person(second, &w.venueA, "active", "full_time", nil)
		w.unit(second, w.venueA, w.base.AddDays(-7*60))
		var wg sync.WaitGroup
		errs := make([]error, 2)
		for i, p := range []uuid.UUID{w.employee, second} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, errs[i] = w.mark(w.owner, p, "weekly_off", w.day(0), w.day(0))
			}()
		}
		wg.Wait()
		for i, err := range errs {
			if err != nil {
				t.Errorf("first write %d: %v", i, err)
			}
		}
		_ = ctx
	})
}

// TestLocksDB (choice 8 -- Q70; third eye D4, fourth round O3).
func TestLocksDB(t *testing.T) {
	w := newLeaveWorld(t)
	ctx := context.Background()
	marked := w.mustMark(w.owner, w.employee, "weekly_off", w.day(0))

	// An open leave write of the person: the leave lock and the belt's FOR SHARE of the person row, uncommitted --
	// as tappa_app (the belts are its), on a connection of its own.
	app, err := pgx.Connect(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		t.Fatalf("connect as tappa_app: %v", err)
	}
	t.Cleanup(func() {
		if err := app.Close(context.Background()); err != nil {
			t.Logf("close the app connection: %v", err)
		}
	})
	held, err := app.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := held.Rollback(ctx); err != nil && !errors.Is(err, pgx.ErrTxClosed) {
			t.Logf("rollback: %v", err)
		}
	}()
	if _, err := held.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true)`, w.tenant.String()); err != nil {
		t.Fatal(err)
	}
	if err := w.as(w.owner).Mark(ctx, held); err != nil {
		t.Fatal(err)
	}
	q := store.New(held)
	if _, err := q.LockLeavePerson(ctx, store.LockLeavePersonParams{TenantID: w.tenant, EmployeeID: w.employee}); err != nil {
		t.Fatal(err)
	}
	if _, err := q.InsertLeaveRecord(ctx, store.InsertLeaveRecordParams{TenantID: w.tenant, EmployeeID: w.employee, TypeCode: "weekly_off",
		StartDay: pgDay(w.day(1)), EndDay: pgDay(w.day(1)), BornStatus: "approved", CreatedBy: w.owner}); err != nil {
		t.Fatal(err)
	}

	t.Run("Q70: a punch on the leave day commits while the leave lock is held", func(t *testing.T) {
		err := w.ownerTx(false, func(ctx context.Context, tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `SET LOCAL lock_timeout = '2s'`); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, created_at, verdict, channel, type, practice)
			                        VALUES ($1, $2, $3, $4, $4, 'ok', 'nfc', 'in', false)`, w.tenant, w.employee, w.venueA, w.at(w.day(0)))
			return err
		})
		if err != nil {
			t.Errorf("the punch under a held leave lock: %v, want it committed (no 55P03)", err)
		}
		if s := w.trailDetails()[ActionMarked]; len(s) != 1 {
			t.Errorf("the leave trail moved: %v", s)
		}
		// The committed punch changed no leave row: the record is as it was born, with no step (append-only; Q70 is
		// the punch's, the record stays and M17-27 counts the day).
		if s := w.state(marked.RecordID); s != stateApproved {
			t.Errorf("the record under the punch is %q, want approved", s)
		}
		if n := w.stepCount(marked.RecordID); n != 0 {
			t.Errorf("the record under the punch has %d step(s), want none", n)
		}
	})

	t.Run("the person row's FOR SHARE: an activation's UPDATE waits", func(t *testing.T) {
		err := w.ownerTx(false, func(ctx context.Context, tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `SET LOCAL lock_timeout = '500ms'`); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, `UPDATE employees SET activated_at = now() WHERE tenant_id = $1 AND id = $2`, w.tenant, w.employee)
			return err
		})
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != "55P03" {
			t.Errorf("the UPDATE under the open write: %v, want 55P03", err)
		}
	})

	if err := held.Commit(ctx); err != nil {
		t.Fatalf("commit the held write: %v", err)
	}
	t.Run("after the commit the UPDATE passes", func(t *testing.T) {
		w.exec(`UPDATE employees SET activated_at = now() WHERE tenant_id = $1 AND id = $2`, w.tenant, w.employee)
	})
}

// TestConfirmDB_ABranchsLabelPastTheLimitIsWithheld (third eye, round 3): a branch confirming a planned sick label whose
// limit is reached meets the same neutral refusal as a mark (leave.RefusalFor); head office is told the typed reason.
func TestConfirmDB_ABranchsLabelPastTheLimitIsWithheld(t *testing.T) {
	ctx := context.Background()
	w := newLeaveWorld(t)
	w.types(sickLimit(1))
	off := 0
	if w.day(13).Year != w.day(0).Year {
		off = 14 // the two days in one calendar year (sick's period)
	}
	w.record(rec{person: w.employee, code: "sick", from: w.day(off + 1), to: w.day(off + 1), born: "approved"})
	label := w.planned(w.employee, "sick", w.day(off+2), w.owner)
	_, err := w.svc.Confirm(ctx, w.as(w.branchA), label)
	wantIs(t, err, ErrGateWithheld, "branch A confirms a sick label past the limit")
	var g *GateError
	if errors.As(err, &g) || errors.Is(err, ErrGate) {
		t.Errorf("the branch's refusal carries a reason: %v", err)
	}
	if s := w.state(label); s != statePlanned {
		t.Errorf("the refused label is %q, want it still planned", s)
	}
	_, err = w.svc.Confirm(ctx, w.as(w.head), label)
	if !errors.As(err, &g) || g.Reason != leaverules.ReasonSickLimit {
		t.Errorf("head office's refusal: %v, want the typed sick limit", err)
	}
}
