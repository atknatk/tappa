package grid

// weekplanned.go -- THE GRID'S PLANNED HOURS AND DIFFERENCE (M17-39 choice 3): each drawn person's planned minutes in
// the grid's unit, from the Shifts grid's own path (shifts.PlannedMinutes) in the grid's transaction, so the two pages
// cannot draw two planned figures for one person's unit-week. This package never lays a plan out itself (Kabul 3).

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/shifts"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/store"
)

// weekPlanned is each drawn person's planned minutes in the grid's unit (a person with no live row is absent), and
// whether the plan was read: only when asked and in head office's view (T16 (a): a branch has no Planned and no
// Difference). A locked week's Planned is the snapshot's planned_minutes (choice 6), not the live plan: a plan written
// after the lock moves neither Planned nor Difference; a person added after the lock reads the live plan. A snapshot row
// before version 2 (00164) has no planned minutes: the person is in the second map, and the cells say "Not computed when
// the week was locked", never the live plan (T8 (a)). No limited visitor reaches the read: a visitor is limited when the
// view does not show their home venue or they have none on the Monday, and head office's view limits no one; the filter
// below keeps that true if the gate ever widens (T14 itself is about Overtime).
func weekPlanned(ctx context.Context, q *store.Queries, gq workhours.GridQuery, w workhours.WeekRead,
	limited func(workhours.Person) bool, snap gridSnapshot) (map[uuid.UUID]int64, map[uuid.UUID]bool, bool, error) {
	if !gq.Planned || !gq.View.All() {
		return nil, nil, false, nil
	}
	out := map[uuid.UUID]int64{}
	notComputed := map[uuid.UUID]bool{}
	var live []uuid.UUID
	for _, p := range w.People {
		if limited(p) {
			continue
		}
		if row, ok := snap.people[p.EmployeeID]; ok && snap.locked {
			if row.PlannedMinutes == nil {
				notComputed[p.EmployeeID] = true
			} else {
				out[p.EmployeeID] = *row.PlannedMinutes
			}
			continue
		}
		live = append(live, p.EmployeeID)
	}
	if len(live) == 0 {
		return out, notComputed, true, nil
	}
	plan, err := shifts.PlannedMinutes(ctx, q, gq.TenantID, shifts.Unit{LocationID: gq.Unit.LocationID, DepartmentID: gq.Unit.DepartmentID},
		gq.Week, live)
	if err != nil {
		return nil, nil, false, fmt.Errorf("workhours: the planned hours: %w", err)
	}
	for id, p := range plan {
		out[id] = p.Minutes
	}
	return out, notComputed, true, nil
}

// setPlanned draws the person's planned minutes on the row, after its Total is final: none or 0 is no plan ("—" in
// both cells); else Planned, and Difference = Total − Planned, signed.
func setPlanned(row *workhours.Row, minutes int64) {
	if minutes <= 0 {
		return
	}
	planned, diff := minutes, row.Total-minutes
	row.Planned, row.Difference = &planned, &diff
}
