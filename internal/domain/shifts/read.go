package shifts

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/domain/shiftplan"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/store"
)

// Row is one live planned row of a unit's week.
type Row struct {
	ID         uuid.UUID
	EmployeeID uuid.UUID
	Day        workweek.Date
	shiftplan.Shift
	// CreatedBy is the panel member who wrote the row; nil for a row the connected system wrote (00178).
	CreatedBy *uuid.UUID
	CreatedAt time.Time
}

// UnitWeek is the unit × week read (ListLiveUnitShiftsInWeek): the unit's LIVE rows of week w, by date, person and
// start. It decides no scope: the caller has already asked the scope about the unit's venue (the grid's handler,
// M17-16), as every scoped read does with the request's view.
func (s *Service) UnitWeek(ctx context.Context, tenantID uuid.UUID, u Unit, w workweek.Week) ([]Row, error) {
	if tenantID == uuid.Nil || u.LocationID == uuid.Nil {
		return nil, ErrInvalid
	}
	var out []Row
	err := s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		got, err := store.New(tx).ListLiveUnitShiftsInWeek(ctx, store.ListLiveUnitShiftsInWeekParams{
			TenantID: tenantID, LocationID: u.LocationID, DepartmentID: u.DepartmentID,
			Monday: pgDay(w.Monday()), Sunday: pgDay(w.Sunday()),
		})
		if err != nil {
			return err
		}
		out = make([]Row, 0, len(got))
		for _, g := range got {
			sh, err := shiftOf(g.StartTime, g.EndTime)
			if err != nil {
				return err
			}
			out = append(out, Row{ID: g.ID, EmployeeID: g.EmployeeID, Day: dateOf(g.WorkDate), Shift: sh,
				CreatedBy: g.CreatedBy, CreatedAt: g.CreatedAt})
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("shifts: read the unit's week: %w", err)
	}
	return out, nil
}
