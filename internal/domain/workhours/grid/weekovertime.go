package grid

// weekovertime.go -- THE GRID'S FIXED AND OVERTIME (M17-39 choices 1, 2): the columns are M17-38's reader's answer
// for the drawn rows' week, read in the grid's own transaction. Neither this file nor the handler nor the template
// does contract or credit arithmetic (Kabul 3); a row's Overtime is its own Total less the reader's Fixed.

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/overtime"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
)

// weekOvertime is each drawn person's week from the overtime reader, or nil when the grid draws no Fixed and Overtime
// for this read. The people are the drawn rows' -- no other set -- less a limited visitor, who is not read (T14).
func (s *Service) weekOvertime(ctx context.Context, q *store.Queries, gq workhours.GridQuery, w workhours.WeekRead,
	limited func(workhours.Person) bool, locked bool) (map[uuid.UUID]overtime.WeekResult, error) {
	switch {
	case gq.Overtime == nil:
		return nil, nil
	case locked:
		// Bekleyen: T7, T10 -- a locked week's Fixed and Overtime are the snapshot's (choice 6); none until then.
		return nil, nil
	case !gq.View.All():
		// Bekleyen: T6, T9 -- a branch view's Fixed and Overtime (the card's codable block is head office's view,
		// where every answer of both reads the same figure).
		return nil, nil
	}
	var ids []uuid.UUID
	for _, p := range w.People {
		if !limited(p) {
			ids = append(ids, p.EmployeeID)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	people, err := s.overtimeTx(ctx, q, OvertimeQuery{
		TenantID: gq.TenantID,
		Month:    gq.Week.OwningMonth(),
		People:   ids,
		// Bekleyen: T5 -- the grid's caller's answer, passed through (GridQuery.Overtime.Finished).
		Finished: gq.Overtime.Finished,
		// Bekleyen: T6 -- today's grid rule (Q99 (b), figures.go's full run), which is T6 (b): head office counts a
		// partner venue's punches, a branch does not.
		Partners: partnersOf(gq.View),
		// Bekleyen: T9 -- the grid's own view (head office's here, where T9 (a) and (b) read the same credit).
		CreditView: gq.View,
	})
	if err != nil {
		return nil, fmt.Errorf("workhours: %w", err)
	}
	out := make(map[uuid.UUID]overtime.WeekResult, len(people))
	for _, p := range people {
		for _, r := range p.Month.Weeks {
			if r.Week == gq.Week {
				out[p.EmployeeID] = r
			}
		}
	}
	return out, nil
}

// partnersOf is T6 (b) as the grid reads it today: a partner venue's punch counts in head office's view alone.
func partnersOf(v permission.View) PartnerRule {
	if v.All() {
		return PartnersCounted
	}
	return PartnersDropped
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
