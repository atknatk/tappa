package manual

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/domain/dayread"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/store"
)

// The day modal's instant (M17-30 choice 5; PAGES §B.14/9): a work day and a wall clock, never a calendar date.
var (
	// ErrNotInWorkDay: the instant built from the work day and the wall clock is bucketed into another business day
	// (the day start changed between the two days the clock could fall on). Nothing is written; the panel answers
	// 422 "That time doesn't fall in this work day."
	ErrNotInWorkDay = errors.New("manual: that time doesn't fall in this work day")
	// ErrNoSuchWallClock: the wall clock does not exist on that calendar day (a spring DST gap). The panel answers 400.
	ErrNoSuchWallClock = errors.New("manual: that wall clock does not exist on that day")
	// ErrWorkDayUnresolved: the person's day start does not resolve for the days the instant depends on -- no
	// business day, never a guessed 05:00 (workweek.BusinessDayAt's rule).
	ErrWorkDayUnresolved = errors.New("manual: the work day does not resolve")
)

// WallClock is THE conversion of a manager's typed date and HH:MM into an instant in the business's zone, for the
// Transactions form and the day modal alike, so a wall clock that happens twice (the autumn hour) is the same
// instant on both: time.ParseInLocation's choice. exists is false when the wall clock is not on that day at all (the
// spring gap, which ParseInLocation normalises to another wall clock rather than refusing); the form keeps its
// counted behaviour (internal/handler/manualentry.go manualInstant) and the modal refuses it (ErrNoSuchWallClock).
func WallClock(date, clock string, loc *time.Location) (at time.Time, exists bool, err error) {
	if loc == nil {
		return time.Time{}, false, errors.New("manual: no zone")
	}
	const layout = "2006-01-02 15:04"
	at, err = time.ParseInLocation(layout, date+" "+clock, loc)
	if err != nil {
		return time.Time{}, false, err
	}
	return at.UTC(), at.In(loc).Format(layout) == date+" "+clock, nil
}

// WorkDayInstant is the modal's instant: the wall clock `clock` (HH:MM, 24 h) of work day `day` in loc. A clock
// earlier than the day's start belongs to the NEXT calendar day (a night shift's 02:30 on Monday's work day is
// Tuesday 02:30 -- the "→ 3 Nov" hint); the instant is then read back through workweek.BusinessDayAt, the one
// bucketing rule, and must be bucketed into `day` (ErrNotInWorkDay otherwise). The hint the browser shows is never
// read: the server builds the instant itself.
func WorkDayInstant(day workweek.Date, clock string, loc *time.Location, cutoffOf workweek.CutoffOf) (time.Time, error) {
	typed, err := time.Parse("15:04", clock)
	if err != nil || len(clock) != len("15:04") {
		return time.Time{}, ErrNoSuchWallClock
	}
	if loc == nil || cutoffOf == nil {
		return time.Time{}, ErrWorkDayUnresolved
	}
	start, ok := cutoffOf(day)
	if !ok {
		return time.Time{}, ErrWorkDayUnresolved
	}
	calendar := day
	if time.Duration(typed.Hour())*time.Hour+time.Duration(typed.Minute())*time.Minute < start {
		calendar = day.AddDays(1)
	}
	at, exists, err := WallClock(calendar.String(), clock, loc)
	if err != nil {
		return time.Time{}, ErrNoSuchWallClock
	}
	if !exists {
		return time.Time{}, ErrNoSuchWallClock
	}
	if err := inWorkDay(at, day, loc, cutoffOf); err != nil {
		return time.Time{}, err
	}
	return at, nil
}

// inWorkDay is the readback: at's business day under cutoffOf is day.
func inWorkDay(at time.Time, day workweek.Date, loc *time.Location, cutoffOf workweek.CutoffOf) error {
	bd, ok := workweek.BusinessDayAt(at, loc, cutoffOf)
	if !ok {
		return ErrWorkDayUnresolved
	}
	if bd.Day != day {
		return ErrNotInWorkDay
	}
	return nil
}

// workDaySpan is the days around a work day the readback reads: BusinessDayAt asks d−1 … d+3 around the instant's
// local date, which is day or day+1 (dayread.Tap's reasoning, one day wider for an offset change at the edges).
var workDaySpan = dayread.Span{Before: 4, After: 5}

// cutoffsAround reads the person's dated day start (M17-28's one reader, internal/domain/dayread) for the days
// day's readback depends on, and the business's zone, in tx.
func cutoffsAround(ctx context.Context, q *store.Queries, tenantID, employeeID uuid.UUID, day workweek.Date) (*time.Location, workweek.CutoffOf, error) {
	clock, err := q.GetTenantClock(ctx, tenantID)
	if err != nil {
		return nil, nil, fmt.Errorf("read the business's zone: %w", err)
	}
	loc, err := time.LoadLocation(clock.Timezone)
	if err != nil {
		return nil, nil, ErrWorkDayUnresolved
	}
	facts, err := dayread.Read(ctx, q, tenantID, employeeID, day.AddDays(-workDaySpan.Before), day.AddDays(workDaySpan.After))
	if err != nil {
		return nil, nil, err
	}
	return loc, facts.CutoffOf(), nil
}

// WorkDayInstant is the dialog's instant for the person, with their day start read as the write will read it: the
// handler builds Entry.At with it and sets Entry.WorkDay, and the write reads it back again under the person's lock
// (a day start changed meanwhile is ErrNotInWorkDay there, never a record filed on the wrong day).
func (r *Recorder) WorkDayInstant(ctx context.Context, tenantID, employeeID uuid.UUID, day workweek.Date, clock string) (time.Time, error) {
	var at time.Time
	err := r.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		loc, cutoffOf, err := cutoffsAround(ctx, store.New(tx), tenantID, employeeID, day)
		if err != nil {
			return err
		}
		at, err = WorkDayInstant(day, clock, loc, cutoffOf)
		return err
	})
	switch {
	case err == nil:
		return at, nil
	case errors.Is(err, ErrNotInWorkDay), errors.Is(err, ErrNoSuchWallClock), errors.Is(err, ErrWorkDayUnresolved):
		return time.Time{}, err
	default:
		return time.Time{}, fmt.Errorf("manual: work day instant: %w", err)
	}
}

// ActiveVenues answers which of ids are this business's ACTIVE venues (M17-30 choice 3): the day modal's dialog offers
// only a venue InsertManualTransactionAtVenue files at, so no option of the list always refuses. An id of another
// business, an unknown one or an inactive venue is absent from the map. It is a read and only a read, in the tenant's
// own transaction.
func (r *Recorder) ActiveVenues(ctx context.Context, tenantID uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]bool, error) {
	out := map[uuid.UUID]bool{}
	if len(ids) == 0 {
		return out, nil
	}
	err := r.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		active, err := store.New(tx).ListActiveVenuesAmong(ctx, store.ListActiveVenuesAmongParams{TenantID: tenantID, Ids: ids})
		for _, id := range active {
			out[id] = true
		}
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("manual: active venues: %w", err)
	}
	return out, nil
}
