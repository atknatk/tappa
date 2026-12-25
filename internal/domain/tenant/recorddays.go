package tenant

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/dayread"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/store"
)

// RecordDays is RecordDay for a set of punches (M17-47q: a queue page's badge reads the day the queue's gate reads): the
// zone read once and every person's dated cutoffs in ONE statement (dayread.ReadPeople, which is Read for each person --
// TestReadPeopleDB_IsReadForEveryPersonAndDay), over one window that holds every punch's RecordDay window. Each answer is
// recordDayFrom's, RecordDay's own step; out[i] answers punches[i]. A punch without a person or a moment answers the
// zero Date. TestRecordDaysDB_IsRecordDayForEveryPunch holds the two together.
func RecordDays(ctx context.Context, q *store.Queries, tenantID uuid.UUID, punches ...Punch) ([]workweek.Date, error) {
	out := make([]workweek.Date, len(punches))
	var people []uuid.UUID
	var lo, hi workweek.Date
	zone, err := recordZone(ctx, q, tenantID)
	if err != nil {
		return nil, err
	}
	for _, p := range punches {
		if p.EmployeeID == uuid.Nil || p.At.IsZero() {
			continue
		}
		d := workweek.DateIn(p.At, zone)
		if !lo.Valid() || d.Before(lo) {
			lo = d
		}
		if !hi.Valid() || d.After(hi) {
			hi = d
		}
		people = append(people, p.EmployeeID)
	}
	if len(people) == 0 {
		return out, nil
	}
	facts, err := dayread.ReadPeople(ctx, q, tenantID, people, lo.AddDays(-dayread.Tap.Before), hi.AddDays(dayread.Tap.After))
	if err != nil {
		return nil, fmt.Errorf("tenant: read the business days for the weeks: %w", err)
	}
	for i, p := range punches {
		if p.EmployeeID == uuid.Nil || p.At.IsZero() {
			continue
		}
		out[i] = recordDayFrom(p.At, zone, facts[p.EmployeeID])
	}
	return out, nil
}
