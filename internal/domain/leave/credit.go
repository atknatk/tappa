package leave

// credit.go -- THE OVERTIME ENGINE'S CREDIT SOURCE (M17-38 choice 7): the one producer of the Work Hours reader's
// consumer interface (grid.Credits), wired in cmd/tappa. One call reads, in the caller's transaction, everything the
// engine's credit days are counted from (overtime.Book):
//
//   - the business's leave divisor and holiday credit setting -- configTx without the materialiser, so the preset's
//     values when there is no row, and nothing is written;
//   - its live PAID holidays in the window (a deleted or unpaid one credits nothing; Q69 (a), Q89 (a));
//   - the people's APPROVED leave days in the window, each with its day class (leaverules.ClassOf: a rest label is
//     marked Rest and never credits; unpaid and every paid code are a whole day, whatever the tier). Planned and
//     pending records credit nothing (Ç4).
//
// THE VIEW IS A PARAMETER, AS IN EVERY LEAVE READER (view.go, Y2a): a record is read only when it is in the given view
// over all its days (viewShows). WHICH view the overtime reader passes -- every venue or the viewer's -- is an open
// question (T9), decided at the caller, not here.
//
// No type, reason or name leaves this file: a leave day is a date and a rest bit (M17-38 choice 13). Nothing is logged.

import (
	"bytes"
	"context"
	"fmt"
	"slices"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/leaverules"
	"github.com/atknatk/tappa/internal/domain/overtime"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
)

// Credits is grid.Credits: the credit facts of people over days, in view, read through q (the caller's transaction --
// the week lock's freezer reads in the lock's).
func (s *Service) Credits(ctx context.Context, q *store.Queries, tenantID uuid.UUID, view permission.View, people []uuid.UUID, days workweek.Range) (overtime.Book, error) {
	if q == nil || tenantID == uuid.Nil || !days.From.Valid() || !days.Through.Valid() || days.Through.Before(days.From) {
		return overtime.Book{}, ErrInvalid
	}
	cfg, err := configTx(ctx, q, tenantID, false)
	if err != nil {
		return overtime.Book{}, fmt.Errorf("leave: read the credit: %w", err)
	}
	book := overtime.Book{Divisor: cfg.Settings.LeaveDivisor, HolidayCredit: cfg.Settings.HolidayCredit}
	holidays, err := q.ListPublicHolidays(ctx, store.ListPublicHolidaysParams{
		TenantID: tenantID, FromDay: pgDay(days.From), ThroughDay: pgDay(days.Through),
	})
	if err != nil {
		return overtime.Book{}, fmt.Errorf("leave: read the credit's holidays: %w", err)
	}
	for _, h := range holidays {
		if h.Paid {
			book.Holidays = append(book.Holidays, dateOf(h.HolidayDate))
		}
	}

	ids := slices.Clone(people)
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	ids = slices.Compact(ids)
	if len(ids) == 0 {
		return book, nil
	}
	rows, err := q.ListLivePeopleLeave(ctx, store.ListLivePeopleLeaveParams{
		TenantID: tenantID, EmployeeIds: ids, FromDay: pgDay(days.From), ThroughDay: pgDay(days.Through),
	})
	if err != nil {
		return overtime.Book{}, fmt.Errorf("leave: read the credit's records: %w", err)
	}
	if len(rows) == 0 {
		return book, nil
	}
	units, err := peopleUnits(ctx, q, tenantID, ids)
	if err != nil {
		return overtime.Book{}, fmt.Errorf("leave: read the credit's records: %w", err)
	}
	for _, r := range rows {
		if stateFrom(r.BornStatus, r.Submitted, r.Approved, false, false) != stateApproved {
			continue
		}
		class, ok := leaverules.ClassOf(leaverules.Code(r.TypeCode))
		if !ok {
			continue
		}
		from, through := dateOf(r.StartDate), dateOf(r.EndDate)
		if !s.viewShows(view, units[r.EmployeeID], from, through) {
			continue
		}
		for d := from; !d.After(through); d = d.AddDays(1) {
			if !days.Contains(d) {
				continue
			}
			if book.Leave == nil {
				book.Leave = make(map[[16]byte][]overtime.LeaveDay)
			}
			key := [16]byte(r.EmployeeID)
			book.Leave[key] = append(book.Leave[key], overtime.LeaveDay{Day: d, Rest: class == leaverules.Rest})
		}
	}
	return book, nil
}
