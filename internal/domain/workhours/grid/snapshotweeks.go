package grid

// snapshotweeks.go -- THE LOCKED WEEK'S OVERTIME INPUT (M17-38 choice 11; T7 (a), T10 (a), the user's answer 2026-12-24):
// a week whose person's home unit-week is locked is scored from that lock's snapshot, never from the live chain (ADR 0053
// §2.2's one rule). The worked minutes, the punches no day took and the credit days are the snapshot's; the eligibility
// and the obligation are its frozen bit and owed minutes (overtime.Locked). Whether the week is over and the employment
// window stay the live read's.

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/overtime"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/store"
)

// SnapshotWeeks is the WeekSource that reads the lock snapshot (cmd/tappa's wiring): each person's week whose home
// unit-week's newest event is a lock with a Phase E row (figures_version set, 00163) takes the row's figures; every
// other week keeps its live input. A person who is not in the snapshot -- added after the lock -- is live, as on the grid
// (ADR 0053 §2.2). A Phase D row (figures_version NULL) has no figures: its week is PreLock, NotComputed (T8 (a)), never
// the live read.
type SnapshotWeeks struct{}

// Inputs replaces live's locked weeks with their snapshot's figures, in q (the reader's transaction).
func (SnapshotWeeks) Inputs(ctx context.Context, q *store.Queries, tenantID uuid.UUID, month workweek.Month, live map[uuid.UUID][]overtime.Input) (map[uuid.UUID][]overtime.Input, error) {
	weeks := month.Weeks()
	if len(live) == 0 || len(weeks) == 0 {
		return live, nil
	}
	ids := make([]uuid.UUID, 0, len(live))
	for id := range live {
		ids = append(ids, id)
	}
	rows, err := q.ListLockedHomeWeeks(ctx, store.ListLockedHomeWeeksParams{TenantID: tenantID,
		FromWeek: pgDate(weeks[0].Monday()), ThroughWeek: pgDate(weeks[len(weeks)-1].Monday()), EmployeeIds: ids})
	if err != nil {
		return nil, fmt.Errorf("workhours: read the locked weeks: %w", err)
	}
	if len(rows) == 0 {
		return live, nil
	}
	locked := map[uuid.UUID]map[workweek.Date]store.ListLockedHomeWeeksRow{}
	for _, r := range rows {
		if locked[r.EmployeeID] == nil {
			locked[r.EmployeeID] = map[workweek.Date]store.ListLockedHomeWeeksRow{}
		}
		locked[r.EmployeeID][dateOfPg(r.WeekStart)] = r
	}
	out := make(map[uuid.UUID][]overtime.Input, len(live))
	for id, ins := range live {
		byWeek, ok := locked[id]
		if !ok {
			out[id] = ins
			continue
		}
		cp := make([]overtime.Input, len(ins))
		copy(cp, ins)
		for k := range cp {
			r, ok := byWeek[cp[k].Week.Monday()]
			if !ok {
				continue
			}
			in, err := lockedInput(cp[k], r)
			if err != nil {
				return nil, err
			}
			cp[k] = in
		}
		out[id] = cp
	}
	return out, nil
}

// lockedInput is in with a Phase E home row's figures. 00163's CHECKs give a home row with a version every one of
// them (and the owed minutes exactly when the bit is on), so a missing one is a defect, never a live fallback. A Phase D
// row (no version) is the week locked before Phase E: PreLock, and the engine scores nothing (T8 (a)).
func lockedInput(in overtime.Input, r store.ListLockedHomeWeeksRow) (overtime.Input, error) {
	if r.FiguresVersion == nil {
		in.PreLock = true
		return in, nil
	}
	if r.WorkedMinutes == nil || r.Unbucketed == nil || r.CreditDays == nil || r.OvertimeApplies == nil ||
		(*r.OvertimeApplies && r.OwedMinutes == nil) {
		return in, fmt.Errorf("workhours: a locked week's snapshot row lacks a Phase E figure")
	}
	in.Worked, in.Unbucketed, in.CreditDays = *r.WorkedMinutes, int(*r.Unbucketed), int(*r.CreditDays)
	l := overtime.Locked{Applies: *r.OvertimeApplies}
	if l.Applies {
		l.Owed = *r.OwedMinutes
	}
	in.Locked = &l
	return in, nil
}

var _ WeekSource = SnapshotWeeks{}
