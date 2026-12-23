package leave

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/domain/overtime"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
)

// credits reads the credit source in the business's own transaction, as the overtime reader will.
func (w *leaveWorld) credits(view permission.View, people []uuid.UUID, days workweek.Range) overtime.Book {
	w.t.Helper()
	var book overtime.Book
	if err := w.data.WithTenant(context.Background(), w.tenant, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		book, err = w.svc.Credits(ctx, w.svc.queries(tx), w.tenant, view, people, days)
		return err
	}); err != nil {
		w.t.Fatalf("Credits: %v", err)
	}
	return book
}

// holiday writes a live public holiday on d.
func (w *leaveWorld) holiday(d workweek.Date, paid bool) uuid.UUID {
	w.t.Helper()
	return w.returning(`INSERT INTO public_holidays (tenant_id, holiday_date, name, kind, paid, created_by) VALUES ($1, $2, 'Test day', 'public', $3, $4) RETURNING id`,
		w.tenant, pgDay(d), paid, w.owner)
}

// TestCreditDB_ReadsApprovedLeaveWithItsClass (M17-38 choice 7, acceptance 2): every approved code reaches the book
// with its day class -- annual, sick, maternity and unpaid as credit days, weekly off and day off as rest -- and a
// planned, pending or rejected record not at all. Days outside the window are cut.
func TestCreditDB_ReadsApprovedLeaveWithItsClass(t *testing.T) {
	w := newLeaveWorld(t)
	w.annualAllowance(w.employee, 10)
	for i, code := range []string{"annual", "sick", "maternity", "unpaid", "weekly_off", "day_off"} {
		w.record(rec{person: w.employee, code: code, from: w.day(i), to: w.day(i), born: "approved"})
	}
	w.record(rec{person: w.employee, code: "sick", from: w.day(7), to: w.day(7), born: "pending"})
	w.planned(w.employee, "annual", w.day(8), w.owner)
	rejected := w.record(rec{person: w.employee, code: "maternity", from: w.day(9), to: w.day(9), born: "pending"})
	w.step(rejected, "rejected", w.owner)
	// Runs from the window's last day into the next week: only the first day is read.
	w.record(rec{person: w.employee, code: "sick", from: w.day(13), to: w.day(15), born: "approved"})

	book := w.credits(permission.ViewAll(), []uuid.UUID{w.employee}, workweek.Range{From: w.day(0), Through: w.day(13)})
	got := book.Leave[[16]byte(w.employee)]
	slices.SortFunc(got, func(a, b overtime.LeaveDay) int { return a.Day.Compare(b.Day) })
	want := []overtime.LeaveDay{
		{Day: w.day(0)}, {Day: w.day(1)}, {Day: w.day(2)}, {Day: w.day(3)},
		{Day: w.day(4), Rest: true}, {Day: w.day(5), Rest: true},
		{Day: w.day(13)},
	}
	if !slices.Equal(got, want) {
		t.Errorf("the leave days:\n got %+v\nwant %+v", got, want)
	}
	if len(book.Leave) != 1 {
		t.Errorf("the book holds %d people; want the one", len(book.Leave))
	}
	// The engine's count over the first week: four credit days, the two rest days none.
	if n := overtime.CreditDays(workweek.WeekOf(w.day(0)), workweek.Employment{}, book.For([16]byte(w.employee), nil)); n != 4 {
		t.Errorf("the first week credits %d days; want 4", n)
	}
}

// TestCreditDB_HolidaysAndSettings: the live paid holidays in the window, never an unpaid or a deleted one; the
// divisor and the holiday setting are the preset's without a settings row and the row's with one.
func TestCreditDB_HolidaysAndSettings(t *testing.T) {
	w := newLeaveWorld(t)
	w.holiday(w.day(1), true)
	w.holiday(w.day(2), false)
	gone := w.holiday(w.day(3), true)
	w.exec(`UPDATE public_holidays SET deleted_by = $3 WHERE tenant_id = $1 AND id = $2`, w.tenant, gone, w.owner)
	w.holiday(w.day(20), true) // outside the window

	window := workweek.Range{From: w.day(0), Through: w.day(6)}
	book := w.credits(permission.ViewAll(), nil, window)
	if !slices.Equal(book.Holidays, []workweek.Date{w.day(1)}) {
		t.Errorf("the holidays %v; want only the live paid one on %v", book.Holidays, w.day(1))
	}
	if book.Divisor != workweek.DefaultLeaveDivisor || !book.HolidayCredit || book.Leave != nil {
		t.Errorf("without a settings row: divisor %d, holiday credit %v, leave %v; want the preset's (6, on) and none",
			book.Divisor, book.HolidayCredit, book.Leave)
	}

	w.exec(`INSERT INTO hr_settings (tenant_id, leave_divisor, weekly_off_cap, annual_default_days, badge_amber_days, holiday_credit) VALUES ($1, 7, 1, 24, 3, false)`, w.tenant)
	book = w.credits(permission.ViewAll(), nil, window)
	if book.Divisor != 7 || book.HolidayCredit {
		t.Errorf("with a settings row: divisor %d, holiday credit %v; want 7 and off", book.Divisor, book.HolidayCredit)
	}
	if n := overtime.CreditDays(workweek.WeekOf(w.day(0)), workweek.Employment{}, book.For([16]byte(w.employee), nil)); n != 0 {
		t.Errorf("with the setting off the holiday credits %d days; want 0", n)
	}
}

// TestCreditDB_TheViewIsTheCallers (T9 is open): the reader applies the view it is given, as every leave reader does
// -- a branch's view leaves out the record of a person homed at the other branch, head office's view reads it.
func TestCreditDB_TheViewIsTheCallers(t *testing.T) {
	w := newLeaveWorld(t)
	guest := uuid.New()
	w.person(guest, &w.venueB, "active", "full_time", nil)
	w.unit(guest, w.venueB, w.base.AddDays(-7*60))
	w.record(rec{person: guest, code: "sick", from: w.day(1), to: w.day(1), born: "approved"})
	w.record(rec{person: w.employee, code: "sick", from: w.day(2), to: w.day(2), born: "approved"})
	people := []uuid.UUID{guest, w.employee}
	window := workweek.WeekOf(w.day(0)).Range()

	branch := w.credits(permission.ViewOf(w.venueA), people, window)
	if _, ok := branch.Leave[[16]byte(guest)]; ok || len(branch.Leave[[16]byte(w.employee)]) != 1 {
		t.Errorf("branch A's view: %+v; want only the employee homed at A", branch.Leave)
	}
	head := w.credits(permission.ViewAll(), people, window)
	if len(head.Leave[[16]byte(guest)]) != 1 || len(head.Leave[[16]byte(w.employee)]) != 1 {
		t.Errorf("head office's view: %+v; want both", head.Leave)
	}
}

// TestCreditDB_ReadsOneBusiness is two cases (CLAUDE.md §6: the isolation test and the production query want different
// shapes):
//   - RLS: inside business A's transaction the reader is asked for business B by name. Only RLS can hide B's rows
//     there -- every statement's tenant predicate names B -- so B's record, holiday and settings row stay unseen and
//     the answer is the preset's.
//   - Belt: asked for A, the reader's own tenant predicate leaves out B's person. This case stays green with RLS off.
func TestCreditDB_ReadsOneBusiness(t *testing.T) {
	a, b := newLeaveWorld(t), newLeaveWorld(t)
	b.record(rec{person: b.employee, code: "sick", from: b.day(1), to: b.day(1), born: "approved"})
	b.holiday(b.day(2), true)
	b.exec(`INSERT INTO hr_settings (tenant_id, leave_divisor, weekly_off_cap, annual_default_days, badge_amber_days, holiday_credit) VALUES ($1, 7, 1, 24, 3, false)`, b.tenant)
	window := workweek.Range{From: b.day(0), Through: b.day(6)}

	var leaked overtime.Book
	if err := a.data.WithTenant(context.Background(), a.tenant, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		leaked, err = a.svc.Credits(ctx, a.svc.queries(tx), b.tenant, permission.ViewAll(), []uuid.UUID{b.employee}, window)
		return err
	}); err != nil {
		t.Fatalf("Credits for B in A's transaction: %v", err)
	}
	if leaked.Leave != nil || leaked.Holidays != nil ||
		leaked.Divisor != workweek.DefaultLeaveDivisor || !leaked.HolidayCredit {
		t.Errorf("RLS: business A's transaction read business B's credit: %+v; want no leave, no holiday and the preset (6, on)", leaked)
	}

	if belt := a.credits(permission.ViewAll(), []uuid.UUID{b.employee}, window); belt.Leave != nil || belt.Holidays != nil {
		t.Errorf("belt: asked for A, the reader returned B's credit: %+v", belt)
	}
	if control := b.credits(permission.ViewAll(), []uuid.UUID{b.employee}, window); control.Leave == nil || len(control.Holidays) != 1 ||
		control.Divisor != 7 || control.HolidayCredit {
		t.Errorf("CONTROL: business B does not read its own credit: %+v", control)
	}
}

// TestCreditDB_RefusesABadCall: no business, no queries or a reversed window is ErrInvalid before any read.
func TestCreditDB_RefusesABadCall(t *testing.T) {
	w := newLeaveWorld(t)
	window := workweek.Range{From: w.day(0), Through: w.day(6)}
	if _, err := w.svc.Credits(context.Background(), nil, w.tenant, permission.ViewAll(), nil, window); !errors.Is(err, ErrInvalid) {
		t.Errorf("no queries: %v; want ErrInvalid", err)
	}
	if err := w.data.WithTenant(context.Background(), w.tenant, func(ctx context.Context, tx pgx.Tx) error {
		q := w.svc.queries(tx)
		if _, err := w.svc.Credits(ctx, q, uuid.Nil, permission.ViewAll(), nil, window); !errors.Is(err, ErrInvalid) {
			t.Errorf("no business: %v; want ErrInvalid", err)
		}
		if _, err := w.svc.Credits(ctx, q, w.tenant, permission.ViewAll(), nil, workweek.Range{From: w.day(6), Through: w.day(0)}); !errors.Is(err, ErrInvalid) {
			t.Errorf("a reversed window: %v; want ErrInvalid", err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
