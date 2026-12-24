package grid

// weekovertime.go -- THE GRID'S FIXED AND OVERTIME (M17-39 choices 1, 2): the columns are M17-38's reader's answer
// for the drawn rows' week, read in the grid's own transaction. Neither this file nor the handler nor the template
// does contract or credit arithmetic (Kabul 3); a row's Overtime is its own Total less the reader's Fixed.

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/overtime"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
)

// weekColumns is the grid's Fixed and Overtime read: each drawn person's week, whether the columns were read, and the
// holiday credit switch the credit read found (the Fixed Hours hint's rule).
type weekColumns struct {
	weeks         map[uuid.UUID]overtime.WeekResult
	state         workhours.OvertimeState
	holidayCredit bool
}

// weekOvertime is each drawn person's week from the overtime reader, and whether the columns were read. The people are
// the drawn rows' -- no other set -- less a limited visitor, who is not read: their cells are "—" (T14 (a), the user's
// decision of 2026-12-24: neither the contract nor the eligibility of a person homed outside the view is read for it).
//
// EVERY VIEW READS THE ONE FIGURE (T6 (a), T9 (a), the user's decision of 2026-12-24). A branch's Fixed and Overtime
// are head office's: the worked minutes count every venue's punches, a partner venue's included (PartnersCounted), and
// the credit counts every approved leave record of the person (CreditView: ViewAll), so a person has one number
// whoever looks. What a branch learns past its own view is that one duration -- never a partner venue's name, day or
// hours, nor a leave record's type, days or reason: the reader hands back minutes per week, and nothing else of the
// place reaches the grid.
//
// Two of the reader's answers are not the grid's failure: ErrNotAvailable (the business has no overtime reader) is a
// grid without the columns, and ErrTooMany (the month passed the countable cap) is a grid without the columns that says
// so -- the week's own minutes are read under their own cap and stand. The handler's switch check stays in front of
// the grid as it is; this mapping is the reader's own answer, so a page whose switch and reader disagree draws no
// column rather than failing.
func (s *Service) weekOvertime(ctx context.Context, q *store.Queries, gq workhours.GridQuery, w workhours.WeekRead,
	limited func(workhours.Person) bool, locked bool) (weekColumns, error) {
	switch {
	case gq.Overtime == nil:
		return weekColumns{}, nil
	case locked:
		// Bekleyen: T7, T10 -- a locked week's Fixed and Overtime are the snapshot's (choice 6); none until then.
		return weekColumns{}, nil
	}
	var ids []uuid.UUID
	for _, p := range w.People {
		if !limited(p) {
			ids = append(ids, p.EmployeeID)
		}
	}
	if len(ids) == 0 {
		return weekColumns{state: workhours.OvertimeRead}, nil
	}
	read, err := s.overtimeTx(ctx, q, OvertimeQuery{
		TenantID: gq.TenantID,
		Month:    gq.Week.OwningMonth(),
		People:   ids,
		// T5 (b): the grid's caller's rule and instant, passed through (GridQuery.Overtime).
		WeekOver: gq.Overtime.WeekOver,
		Now:      gq.Overtime.Now,
		// T6 (a): a partner venue's punches count in every view.
		Partners: PartnersCounted,
		// T9 (a): the credit is the person's whole leave, whatever view draws the row.
		CreditView: permission.ViewAll(),
	})
	switch {
	case errors.Is(err, ErrNotAvailable):
		return weekColumns{}, nil
	case errors.Is(err, ErrTooMany):
		return weekColumns{state: workhours.OvertimeTooMany}, nil
	case err != nil:
		return weekColumns{}, fmt.Errorf("workhours: %w", err)
	}
	out := weekColumns{weeks: make(map[uuid.UUID]overtime.WeekResult, len(read.people)), state: workhours.OvertimeRead,
		holidayCredit: read.holidayCredit}
	for _, p := range read.people {
		for _, r := range p.Month.Weeks {
			if r.Week == gq.Week {
				out.weeks[p.EmployeeID] = r
			}
		}
	}
	return out, nil
}

// setOvertime draws the reader's week on the row, after its Total is final: GC-03's gate first (no obligation, or a
// week the person was not employed in: "—"), then Fixed on a home row and the signed Overtime.
func setOvertime(row *workhours.Row, r overtime.WeekResult, home bool) {
	if r.State == overtime.NotEmployed || r.Reason != "" {
		return
	}
	over := row.Total
	if home {
		fixed := r.Owed
		row.Fixed = &fixed
		over -= fixed
	}
	row.Overtime = &over
	row.WeekNotOver, row.MidWeek = r.State == overtime.NotOver, r.Partial
}

// addTotal adds v to the footer sum at *sum (nil until the first drawn value).
func addTotal(sum **int64, v *int64) {
	if v == nil {
		return
	}
	if *sum == nil {
		*sum = new(int64)
	}
	**sum += *v
}
