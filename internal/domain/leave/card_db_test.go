package leave

// card_db_test.go -- M17-25's DB tests: the card's annual section (card.go), the allowance writes (entitlements.go) and
// head office's pending block (pending.go), as tappa_app against real Postgres.

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/domain/leaverules"
	"github.com/atknatk/tappa/internal/store"
)

// oneYear skips a test whose days would straddle New Year (the counter is the start year's).
func oneYear(t *testing.T, w *leaveWorld, last int) {
	t.Helper()
	if w.day(last).Year != w.day(0).Year {
		t.Skip("the fixture's days straddle New Year this week")
	}
}

// TestAnnualCardDB_TheCounterIsTheEditorsBadge: the card's counter is the editor's annual badge for the same year --
// for head office and for the branch -- planned labels and approved leave both counted.
func TestAnnualCardDB_TheCounterIsTheEditorsBadge(t *testing.T) {
	w := newLeaveWorld(t)
	oneYear(t, w, 3)
	w.annualAllowance(w.employee, 10)
	w.record(rec{person: w.employee, code: "annual", from: w.day(0), to: w.day(1), born: "approved"})
	w.planned(w.employee, "annual", w.day(3), w.owner)
	ctx := context.Background()
	for _, who := range []uuid.UUID{w.owner, w.head, w.branchA} {
		card, err := w.svc.AnnualCard(ctx, w.as(who), w.employee, w.at(w.day(0)))
		if err != nil {
			t.Fatalf("%s: %v", who, err)
		}
		dt, err := w.svc.DayTypes(ctx, w.as(who), w.employee, w.day(2), leaverules.Actual)
		if err != nil {
			t.Fatalf("%s: the day types: %v", who, err)
		}
		if card.Counter != dt.Annual {
			t.Errorf("%s: the card's counter %+v is not the editor's badge %+v", who, card.Counter, dt.Annual)
		}
		if !card.Counter.Shown || card.Counter.Used != 3 || card.Counter.Of != 10 || card.Remaining() != 7 {
			t.Errorf("%s: the counter %+v, want 3/10 (7 remaining)", who, card.Counter)
		}
		if len(card.Records) != 2 || card.Records[0].State != StateApproved || card.Records[1].State != StatePlanned {
			t.Errorf("%s: the records %+v", who, card.Records)
		}
	}
}

// TestAnnualCardDB_AnotherBranchsRecordIsCountedNotListed (M17-20's named cost, M17-17's audit): a person moved from A
// to B. B's card lists B's record alone and counts both -- the counter is the whole year's, read without the day's
// ActLeaveMark view (DayTypes would count nothing for B on A's week). A, no longer the profile branch, gets the card's
// one 404.
func TestAnnualCardDB_AnotherBranchsRecordIsCountedNotListed(t *testing.T) {
	w := newLeaveWorld(t)
	oneYear(t, w, 8)
	w.unit(w.employee, w.venueB, w.day(7))
	w.exec(`UPDATE employees SET location_id = $3 WHERE tenant_id = $1 AND id = $2`, w.tenant, w.employee, w.venueB)
	atA := w.record(rec{person: w.employee, code: "annual", from: w.day(0), to: w.day(0), born: "approved"})
	atB := w.record(rec{person: w.employee, code: "annual", from: w.day(8), to: w.day(8), born: "approved"})
	ctx := context.Background()
	card, err := w.svc.AnnualCard(ctx, w.as(w.branchB), w.employee, w.at(w.day(0)))
	if err != nil {
		t.Fatal(err)
	}
	if len(card.Records) != 1 || card.Records[0].ID != atB {
		t.Errorf("B's list: %+v, want B's record alone", card.Records)
	}
	if !card.Counter.Shown || card.Counter.Used != 2 {
		t.Errorf("B's counter %+v, want both days counted", card.Counter)
	}
	if card.HeadOffice || card.Allowances != nil {
		t.Error("the branch is given the allowance history")
	}
	head, err := w.svc.AnnualCard(ctx, w.as(w.head), w.employee, w.at(w.day(0)))
	if err != nil || len(head.Records) != 2 || head.Records[0].ID != atA {
		t.Errorf("head office: %v %+v, want both records", err, head.Records)
	}
	_, err = w.svc.AnnualCard(ctx, w.as(w.branchA), w.employee, w.at(w.day(0)))
	wantIs(t, err, ErrUnknownPerson, "the old branch")
	_, err = w.svc.AnnualCard(ctx, w.as(w.branchA), uuid.New(), w.at(w.day(0)))
	wantIs(t, err, ErrUnknownPerson, "CONTROL: a person who does not exist")
}

// TestAnnualCardDB_SickIsNeverOnTheCard: the list reads annual records alone -- the person's sick and maternity are
// not drawn, for head office either.
func TestAnnualCardDB_SickIsNeverOnTheCard(t *testing.T) {
	w := newLeaveWorld(t)
	oneYear(t, w, 4)
	w.record(rec{person: w.employee, code: "sick", from: w.day(0), to: w.day(1), born: "approved"})
	w.record(rec{person: w.employee, code: "maternity", from: w.day(3), to: w.day(3), born: "approved"})
	annual := w.record(rec{person: w.employee, code: "annual", from: w.day(4), to: w.day(4), born: "approved"})
	for _, who := range []uuid.UUID{w.owner, w.branchA} {
		card, err := w.svc.AnnualCard(context.Background(), w.as(who), w.employee, w.at(w.day(0)))
		if err != nil || len(card.Records) != 1 || card.Records[0].ID != annual {
			t.Errorf("%s: %v %+v, want the annual record alone", who, err, card.Records)
		}
	}
}

// TestAnnualCardDB_Q77ReadsTheEmploymentType: full time is counted; not full time and an unset type are not (the
// counter is not shown -- Q77 (a)'s sentence says why).
func TestAnnualCardDB_Q77ReadsTheEmploymentType(t *testing.T) {
	w := newLeaveWorld(t)
	for _, c := range []struct {
		employment string
		want       leaverules.Staffing
		shown      bool
	}{
		{"full_time", leaverules.FullTime, true},
		{"part_time", leaverules.NotFullTime, false},
		{"", leaverules.StaffingUnset, false},
	} {
		id := uuid.New()
		w.person(id, &w.venueA, "active", c.employment, nil)
		w.unit(id, w.venueA, w.day(-7))
		card, err := w.svc.AnnualCard(context.Background(), w.as(w.owner), id, w.at(w.day(0)))
		if err != nil || card.Staffing != c.want || card.Counter.Shown != c.shown {
			t.Errorf("%q: %v staffing %v counter %+v", c.employment, err, card.Staffing, card.Counter)
		}
	}
}

// TestAnnualCardDB_Q92aAPunchedDayIsNotCounted (Q92 (a), the user's decision of 2026-12-21): a countable punch on an
// annual day takes it out of the counter, and the record says how many of its days were punched.
func TestAnnualCardDB_Q92aAPunchedDayIsNotCounted(t *testing.T) {
	w := newLeaveWorld(t)
	oneYear(t, w, 1)
	w.annualAllowance(w.employee, 10)
	w.record(rec{person: w.employee, code: "annual", from: w.day(0), to: w.day(1), born: "approved"})
	w.punch(punchRow{person: w.employee, venue: w.venueA, at: w.at(w.day(0)), verdict: "ok"})
	card, err := w.svc.AnnualCard(context.Background(), w.as(w.owner), w.employee, w.at(w.day(0)))
	if err != nil {
		t.Fatal(err)
	}
	if card.Counter.Used != 1 || len(card.Records) != 1 || card.Records[0].Punched != 1 {
		t.Errorf("counter %+v, records %+v: want 1 day counted and 1 punched", card.Counter, card.Records)
	}
}

// TestAnnualCardDB_TheAllowanceHistory: head office reads the live rows newest first, the one 31 December resolves to
// marked Current -- and the counter's allowance is that row's.
func TestAnnualCardDB_TheAllowanceHistory(t *testing.T) {
	w := newLeaveWorld(t)
	oneYear(t, w, 0)
	w.annualAllowance(w.employee, 10)
	ctx := context.Background()
	id, err := w.svc.AddEntitlement(ctx, w.as(w.head), EntitlementCmd{EmployeeID: w.employee, Days: 12, From: w.day(0)})
	if err != nil {
		t.Fatal(err)
	}
	card, err := w.svc.AnnualCard(ctx, w.as(w.owner), w.employee, w.at(w.day(0)))
	if err != nil {
		t.Fatal(err)
	}
	if !card.HeadOffice || len(card.Allowances) != 2 || card.Allowances[0].ID != id || !card.Allowances[0].Current ||
		card.Allowances[1].Current || card.Counter.Of != 12 {
		t.Errorf("the history %+v, counter %+v", card.Allowances, card.Counter)
	}
	if err := w.svc.DeleteEntitlement(ctx, w.as(w.owner), w.employee, id); err != nil {
		t.Fatal(err)
	}
	card, err = w.svc.AnnualCard(ctx, w.as(w.owner), w.employee, w.at(w.day(0)))
	if err != nil || len(card.Allowances) != 1 || !card.Allowances[0].Current || card.Counter.Of != 10 {
		t.Errorf("after the deletion: %v %+v %+v", err, card.Allowances, card.Counter)
	}
}

// TestEntitlementDB_WhoMayWrite: head office adds and deletes; a branch may not; a deleted row and another person's
// row are the same unknown; an archived person is refused; the trail carries ids, never the days.
func TestEntitlementDB_WhoMayWrite(t *testing.T) {
	w := newLeaveWorld(t)
	ctx := context.Background()
	cmd := EntitlementCmd{EmployeeID: w.employee, Days: 17, From: w.day(0)}
	_, err := w.svc.AddEntitlement(ctx, w.as(w.branchA), cmd)
	wantIs(t, err, ErrSettingsHeadOffice, "a branch manager adds")
	id, err := w.svc.AddEntitlement(ctx, w.as(w.head), cmd)
	if err != nil {
		t.Fatalf("head office adds: %v", err)
	}
	wantIs(t, w.svc.DeleteEntitlement(ctx, w.as(w.branchA), w.employee, id), ErrSettingsHeadOffice, "a branch manager deletes")
	other := uuid.New()
	w.person(other, &w.venueA, "active", "full_time", nil)
	wantIs(t, w.svc.DeleteEntitlement(ctx, w.as(w.head), other, id), ErrUnknownEntitlement, "another person's row")
	if err := w.svc.DeleteEntitlement(ctx, w.as(w.head), w.employee, id); err != nil {
		t.Fatalf("head office deletes: %v", err)
	}
	wantIs(t, w.svc.DeleteEntitlement(ctx, w.as(w.head), w.employee, id), ErrUnknownEntitlement, "a deleted row")
	gone := uuid.New()
	w.person(gone, &w.venueA, "deactivated", "full_time", nil)
	_, err = w.svc.AddEntitlement(ctx, w.as(w.head), EntitlementCmd{EmployeeID: gone, Days: 1, From: w.day(0)})
	wantIs(t, err, ErrArchived, "an archived person")
	_, err = w.svc.AddEntitlement(ctx, w.as(w.head), EntitlementCmd{EmployeeID: uuid.New(), Days: 1, From: w.day(0)})
	wantIs(t, err, ErrUnknownPerson, "nobody")
	trail := w.trailDetails()
	if len(trail[ActionEntitlementAdded]) != 1 || len(trail[ActionEntitlementDeleted]) != 1 {
		t.Fatalf("the trail: %v", trail)
	}
	for _, details := range trail {
		for _, d := range details {
			if strings.Contains(d, "days") || !strings.Contains(d, id.String()) {
				t.Errorf("a trail detail says more than the ids: %s", d)
			}
		}
	}
}

// TestEntitlementDB_ALinkedManagersOwnAllowance (ADR 0037): a linked head-office manager may not change their own
// allowance -- the Go gate, and 00144's belt when the gate is skipped; a linked owner may, stamped self_decided.
func TestEntitlementDB_ALinkedManagersOwnAllowance(t *testing.T) {
	w := newLeaveWorld(t)
	ctx := context.Background()
	w.link(w.employee, w.head)
	_, err := w.svc.AddEntitlement(ctx, w.as(w.head), EntitlementCmd{EmployeeID: w.employee, Days: 30, From: w.day(0)})
	wantIs(t, err, ErrOwnRow, "the linked manager adds their own")
	t.Run("the belt refuses when the Go gate is skipped", func(t *testing.T) {
		err := w.data.WithTenant(ctx, w.tenant, func(ctx context.Context, tx pgx.Tx) error {
			if err := w.as(w.head).Mark(ctx, tx); err != nil {
				return err
			}
			_, err := store.New(tx).InsertAnnualEntitlement(ctx, store.InsertAnnualEntitlementParams{TenantID: w.tenant,
				EmployeeID: w.employee, Days: 30, EffectiveFrom: pgDay(w.day(0)), CreatedBy: w.head})
			return err
		})
		wantIs(t, leaveRefusal(err), ErrOwnRow, "the belt")
	})
	t.Run("a linked owner's own allowance is stamped self_decided", func(t *testing.T) {
		o := newLeaveWorld(t)
		o.link(o.employee, o.owner)
		if _, err := o.svc.AddEntitlement(ctx, o.as(o.owner), EntitlementCmd{EmployeeID: o.employee, Days: 30, From: o.day(0)}); err != nil {
			t.Fatal(err)
		}
		if d := o.trailDetails()[ActionEntitlementAdded]; len(d) != 1 || !strings.Contains(d[0], `"self_decided": true`) {
			t.Errorf("the trail: %v", d)
		}
	})
}

// TestPendingLeaveDB_HeadOfficesWaitingList: born pending and submitted labels wait, in waiting order, with their
// writer; approved, rejected and cancelled ones do not; a branch manager is refused.
func TestPendingLeaveDB_HeadOfficesWaitingList(t *testing.T) {
	w := newLeaveWorld(t)
	ctx := context.Background()
	born := w.record(rec{person: w.employee, code: "annual", from: w.day(0), to: w.day(0), born: "pending", by: w.branchA})
	label := w.planned(w.employee, "weekly_off", w.day(1), w.branchA)
	w.step(label, "submitted", w.branchA)
	approved := w.record(rec{person: w.employee, code: "annual", from: w.day(2), to: w.day(2), born: "pending", by: w.branchA})
	w.step(approved, "approved", w.owner)
	rejected := w.record(rec{person: w.employee, code: "annual", from: w.day(3), to: w.day(3), born: "pending", by: w.branchA})
	w.step(rejected, "rejected", w.owner)
	w.record(rec{person: w.employee, code: "annual", from: w.day(4), to: w.day(4), born: "approved"})
	_, err := w.svc.PendingLeave(ctx, w.as(w.branchA))
	wantIs(t, err, ErrHeadOfficeOnly, "a branch manager")
	got, err := w.svc.PendingLeave(ctx, w.as(w.head))
	if err != nil {
		t.Fatal(err)
	}
	if got.Total != 2 || len(got.Records) != 2 || got.Records[0].ID != born || got.Records[1].ID != label {
		t.Fatalf("the waiting list: %+v", got)
	}
	if r := got.Records[1]; r.Origin != "shift_plan" || r.Code != leaverules.WeeklyOff || r.Writer != "leave-admin" || r.Person != "Leave Person" {
		t.Errorf("the label's row: %+v", r)
	}
}

// TestPendingLeaveDB_TheCapComesAfterTheView: more than MaxBatch waiting -- the list is cut at MaxBatch and the total
// counts them all.
func TestPendingLeaveDB_TheCapComesAfterTheView(t *testing.T) {
	w := newLeaveWorld(t)
	n := MaxBatch + 5
	w.exec(`INSERT INTO leave_records (tenant_id, employee_id, type_code, start_date, end_date, born_status, origin, created_by)
	        SELECT $1, $2, 'weekly_off', d, d, 'pending', 'work_hours', $3
	        FROM generate_series($4::date, $4::date + ($5::int - 1), interval '1 day') AS g(d)`,
		w.tenant, w.employee, w.branchA, pgDay(w.day(0)), n)
	got, err := w.svc.PendingLeave(context.Background(), w.as(w.owner))
	if err != nil || got.Total != n || len(got.Records) != MaxBatch {
		t.Errorf("%v: %d listed of %d, want %d of %d", err, len(got.Records), got.Total, MaxBatch, n)
	}
}

// TestQuickLeaveDB_TheRealReader (third eye Y1, security): the quick component's read over real rows -- a
// branch-written pending record (its id and Pending: the ⏳), an approved one, a day with none, a record outside the
// reader's view (Active empty, no id) -- and its day types are DayTypes' own, case by case.
func TestQuickLeaveDB_TheRealReader(t *testing.T) {
	w := newLeaveWorld(t)
	ctx := context.Background()
	w.unit(w.employee, w.venueB, w.day(7))
	pending := w.record(rec{person: w.employee, code: "annual", from: w.day(0), to: w.day(0), born: "pending", by: w.branchA})
	approved := w.record(rec{person: w.employee, code: "weekly_off", from: w.day(1), to: w.day(1), born: "approved"})
	atB := w.record(rec{person: w.employee, code: "weekly_off", from: w.day(8), to: w.day(8), born: "approved"})
	for _, c := range []struct {
		name   string
		reader uuid.UUID
		day    int
		code   leaverules.Code
		id     uuid.UUID
		status leaverules.Status
	}{
		{"a branch-written pending record", w.branchA, 0, leaverules.Annual, pending, leaverules.Pending},
		{"an approved record", w.branchA, 1, leaverules.WeeklyOff, approved, leaverules.Approved},
		{"a day with no record", w.branchA, 2, "", uuid.Nil, 0},
		{"a record outside the reader's view", w.branchA, 8, "", uuid.Nil, 0},
		{"CONTROL: the same record for head office", w.head, 8, leaverules.WeeklyOff, atB, leaverules.Approved},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := w.svc.QuickLeave(ctx, w.as(c.reader), w.employee, w.day(c.day), false)
			if err != nil {
				t.Fatal(err)
			}
			if got.Active != c.code || got.ActiveID != c.id || (c.id != uuid.Nil && got.ActiveStatus != c.status) {
				t.Errorf("active %q %s %v, want %q %s %v", got.Active, got.ActiveID, got.ActiveStatus, c.code, c.id, c.status)
			}
			dt, err := w.svc.DayTypes(ctx, w.as(c.reader), w.employee, w.day(c.day), leaverules.Actual)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got.DayTypes, dt) {
				t.Errorf("the day types differ from DayTypes':\n got %+v\nwant %+v", got.DayTypes, dt)
			}
		})
	}
}
