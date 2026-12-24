package shifts

// planned.go -- THE PLANNED MINUTES' ONE PATH (M17-39 choice 3): a unit's week of live plan rows by person, and each
// person's planned minutes in that unit, read in the caller's transaction. The Shifts grid takes its cells and its
// Planned Hours from it, and the Work Hours grid its Planned column, so the two grids cannot draw two planned figures
// for one person's unit-week; neither calls shiftplan.PlannedDays or Summarize for it itself.

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/shiftplan"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/store"
)

// UnitPlan is one person's live plan in one unit's week.
type UnitPlan struct {
	// Slices are the person's live rows in the unit, in the statement's order (the Shifts grid's cells).
	Slices []shiftplan.Planned
	// Minutes is the person's planned minutes in the unit (the Shifts grid's Planned Hours) and Shifts the slices the
	// footer counts.
	Minutes int64
	Shifts  int
}

// PlannedMinutes is unit's week of live plan rows by person, read in q (the caller's transaction): every person with a
// row when people is nil, else only those people. A person with no row is absent (no plan).
func PlannedMinutes(ctx context.Context, q *store.Queries, tenantID uuid.UUID, unit Unit, week workweek.Week, people []uuid.UUID) (map[uuid.UUID]UnitPlan, error) {
	rows, err := q.ListLiveUnitShiftsInWeek(ctx, store.ListLiveUnitShiftsInWeekParams{
		TenantID: tenantID, LocationID: unit.LocationID, DepartmentID: unit.DepartmentID,
		Monday: pgDay(week.Monday()), Sunday: pgDay(week.Sunday()),
	})
	if err != nil {
		return nil, fmt.Errorf("read the unit's week: %w", err)
	}
	var only map[uuid.UUID]bool
	if people != nil {
		only = make(map[uuid.UUID]bool, len(people))
		for _, id := range people {
			only[id] = true
		}
	}
	key := unit.Key()
	out := map[uuid.UUID]UnitPlan{}
	for _, r := range rows {
		if only != nil && !only[r.EmployeeID] {
			continue
		}
		sh, err := shiftOf(r.StartTime, r.EndTime)
		if err != nil {
			return nil, fmt.Errorf("read the unit's week: %w", err)
		}
		p := out[r.EmployeeID]
		p.Slices = append(p.Slices, shiftplan.Planned{Day: dateOf(r.WorkDate), Shift: sh, Unit: key})
		out[r.EmployeeID] = p
	}
	for id, p := range out {
		days, err := shiftplan.PlannedDays(p.Slices, nil, week.Range())
		if err != nil {
			return nil, fmt.Errorf("lay out the unit's days: %w", err)
		}
		uw := shiftplan.Summarize(days).Of(key)
		p.Minutes, p.Shifts = uw.PlannedMinutes, uw.Shifts
		out[id] = p
	}
	return out, nil
}
