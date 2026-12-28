package leave

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/store"
)

// WeekOpen is the week lock's pre-lock leave figures (M17-31 choice 13 (3) and (4)): of the given people's live records
// with a day in the week, the pending ones and the planned labels the plan left unconfirmed. Counted, never shown: the
// list is head office's (ActWeekLock), whose view looks at no unit, and it names no record, type or reason. In the
// caller's transaction (tx).
func (s *Service) WeekOpen(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, people []uuid.UUID, week workweek.Week) (pending, planned int, err error) {
	if tenantID == uuid.Nil || !week.Monday().Valid() {
		return 0, 0, ErrInvalid
	}
	if len(people) == 0 {
		return 0, 0, nil
	}
	rows, err := s.queries(tx).ListLivePeopleLeave(ctx, store.ListLivePeopleLeaveParams{
		TenantID: tenantID, EmployeeIds: people, FromDay: pgDay(week.Monday()), ThroughDay: pgDay(week.Sunday()),
	})
	if err != nil {
		return 0, 0, fmt.Errorf("leave: read the week's leave: %w", err)
	}
	for _, r := range rows {
		switch {
		case r.Submitted && !r.Approved:
			pending++
		case r.BornStatus == "planned" && !r.Submitted && !r.Approved:
			planned++
		}
	}
	return pending, planned, nil
}
