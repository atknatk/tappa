package worklock

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
)

// LockedRecords is the queues' "Week locked" badge (M17-47q choices 2 and 3): of the page's records (ids, transactions),
// the ones whose own unit-week is locked -- the week of the record's READ-TIME business day (tenant.RecordDays: the step
// RecordDay takes, the day the decision's gate reads -- review, claim and manual all read tenant.RecordWeeks), on the
// person's home unit on its Monday. The stored business_day_start is never read: a cutoff changed since the tap cannot
// make the badge hide a record the gate would let a manager decide.
//
// THE RULE IS "READ NARROW; NEVER HIDE A DECIDABLE RECORD". The belt's two candidates (the day and the day before) are
// not the badge's: a record whose own week is open is drawn with its buttons even when the day before's week is locked,
// and a press the lock refuses gets the screen's own answer (never a 500). Every other doubt -- the person changed unit
// between this read and the press, the read failed -- leaves the buttons drawn, and the decision's gate decides.
//
// ONE statement when no candidate week of the page is locked (ListLockedRecordsOfPage); otherwise two more, whatever the
// page's size: the zone and every candidate person's cutoffs (tenant.RecordDays). Never one call per record. The view is
// inside the statement (M17-04): a record outside it is never in the answer.
func LockedRecords(ctx context.Context, db store.DBTX, tenantID uuid.UUID, view permission.View, ids []uuid.UUID) (map[uuid.UUID]bool, error) {
	out := map[uuid.UUID]bool{}
	if len(ids) == 0 {
		return out, nil
	}
	q := store.New(db)
	rows, err := q.ListLockedRecordsOfPage(ctx, store.ListLockedRecordsOfPageParams{
		TenantID: tenantID, TransactionIds: ids, ScopeAll: view.All(), ScopeLocations: view.Locations(),
	})
	if err != nil {
		return nil, fmt.Errorf("worklock: read the page's locked weeks: %w", err)
	}
	weeks := map[uuid.UUID]map[workweek.Date]bool{}
	var order []uuid.UUID
	var punches []tenant.Punch
	for _, r := range rows {
		if r.EmployeeID == nil || !r.WeekStart.Valid {
			continue
		}
		if weeks[r.TransactionID] == nil {
			weeks[r.TransactionID] = map[workweek.Date]bool{}
			order = append(order, r.TransactionID)
			punches = append(punches, tenant.Punch{EmployeeID: *r.EmployeeID, At: r.OccurredAt})
		}
		weeks[r.TransactionID][workweek.DateIn(r.WeekStart.Time, time.UTC)] = true
	}
	if len(order) == 0 {
		return out, nil
	}
	days, err := tenant.RecordDays(ctx, q, tenantID, punches...)
	if err != nil {
		return nil, fmt.Errorf("worklock: read the page's business days: %w", err)
	}
	for i, id := range order {
		if days[i].Valid() && weeks[id][workweek.WeekOf(days[i]).Monday()] {
			out[id] = true
		}
	}
	return out, nil
}

// Badges is LockedRecords as ledger.WeekLocks, the queues' reader wires it (run()).
type Badges struct{}

// LockedRecords is the package's LockedRecords on the queue's own transaction.
func (Badges) LockedRecords(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, view permission.View, ids []uuid.UUID) (map[uuid.UUID]bool, error) {
	return LockedRecords(ctx, tx, tenantID, view, ids)
}
