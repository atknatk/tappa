package ledger

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/domain/shiftplan"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/store"
)

// THE SHIFT PLAN'S PERIOD READ (M17-44; docs/plan/m17-ik.md M17-44): the business's live planned slices whose work_date
// is in a range of the plan's own calendar days, for GET /v1/shifts. Read-only: the plan's tables stay append-only and
// this read writes nothing (§4.3); the tap path never reads the plan, so the decision engine is not touched (§5).
//
// WHY HERE (choice 8): /v1's period reads -- the timesheet, the manual records -- are this package's. The panel's plan
// domain is the write path and the Shifts page's reads, and this file does not reach it: the plan's arithmetic it needs
// is shiftplan's (a wall clock) and workweek's (the instant).
//
// THE PLAN'S SOURCE (S7): whether the operator marked the business connected to its RMS is read in the SAME transaction
// as the rows (GetTenantRMSConnected, M17-43's read). A connected business's plan of record is its RMS's, so the page
// says it is not authoritative; nothing is gated on it (S2: every business whose API is open reads). The transaction is
// READ COMMITTED (WithTenant's): the mark and the rows are two statements' snapshots -- a mark the operator flips between
// them is the next read's (named, a window of one statement).
//
// THE INSTANTS (choice 14): startsAt and endsAt are derived from the wall clock by workweek.InstantAt in the business's
// zone -- the autumn repeat's earlier instant, the spring gap's transition. A slice whose end is at or before its start
// ends on the next day (00:00 is the next day's start). The plan's own fields stay work_date, start and end.

// ShiftsMaxDays is the most plan days one read covers -- /v1/timesheets' (TimesheetMaxDays).
const ShiftsMaxDays = TimesheetMaxDays

// ShiftsMaxLimit is the most slices one page holds (the API's 1..1000): a larger Limit would wrap in the statement's
// int32 LIMIT and answer a short page that says it is the last.
const ShiftsMaxLimit = 1000

var (
	// ErrShiftsUnbounded is a query without a statement bound.
	ErrShiftsUnbounded = errors.New("ledger: a shifts read needs a statement bound")
	// ErrShiftsLocationUnknown: no venue of this business holds the location reference -- a reference another business
	// holds, a holding peer's included, is the same answer. Nothing else was read.
	ErrShiftsLocationUnknown = errors.New("ledger: this business has no location with that reference")
	// ErrShiftShape is a planned row the read cannot state: a time that is not a whole minute of a day, a day that is
	// no date, a department id with no department. 00142's checks forbid each; such a row is refused, never guessed.
	ErrShiftShape = errors.New("ledger: a planned shift whose day, times or unit cannot be read")
)

// ShiftsCursor is the last slice of a page: the read continues after it in (work date, start, id) order.
type ShiftsCursor struct {
	WorkDate Date
	// Start is the slice's start, minutes after midnight (0..1439).
	Start shiftplan.Clock
	ID    uuid.UUID
}

// ShiftsQuery is one page of the read.
type ShiftsQuery struct {
	// From and To are the range's first and last plan days, inclusive (1..ShiftsMaxDays days).
	From, To Date
	// LocationRef, when set, is one venue's reference (locations.external_ref): the read is that venue's units alone.
	LocationRef *string
	// After is the previous page's last slice; nil is the first page.
	After *ShiftsCursor
	// Limit is the most slices the page holds (1..ShiftsMaxLimit).
	Limit int
	// Bound is every statement's timeout (the API's tenant.APIReadTimeout); required.
	Bound time.Duration
	// Admit, when set, is called once the venue is resolved -- its id, uuid.Nil for a read without LocationRef --
	// before the mark and the rows are read: the caller's check of what depends on the resolved venue (the API's
	// cursor binding). Its error ends the read and is returned wrapped.
	Admit func(location uuid.UUID) error
}

// ShiftEmployee is whose slice it is, on the API's identifiers, as the employee row is at the read.
type ShiftEmployee struct {
	ID           uuid.UUID
	ExternalRef  *string
	EmployeeCode *string
}

// ShiftLocation is the slice's venue. ExternalRef is nil for a venue the panel opened and no integrator bound.
type ShiftLocation struct {
	ID          uuid.UUID
	ExternalRef *string
	Name        string
}

// ShiftDepartment is the slice's department; a venue unit has none.
type ShiftDepartment struct {
	ID   uuid.UUID
	Name string
}

// PlannedShift is one live slice of the page.
type PlannedShift struct {
	// ID is this VERSION's id: a replace-day removes the cell's rows and writes new ones, an unchanged slice included
	// (choice 6) -- a slice is matched by its fields, not by it.
	ID         uuid.UUID
	Employee   ShiftEmployee
	Location   ShiftLocation
	Department *ShiftDepartment
	WorkDate   Date
	Start, End shiftplan.Clock
	// EndsNextDay: the end is at or before the start (00:00 among them), so it is on WorkDate + 1.
	EndsNextDay bool
	// StartsAt and EndsAt are the two wall clocks' instants in the business's zone (workweek.InstantAt).
	StartsAt, EndsAt time.Time
}

// ShiftsPage is one page: the plan's source, the zone, the slices and where the next page starts.
type ShiftsPage struct {
	// Authoritative: Taptime holds this business's plan of record -- the business is not marked connected to its RMS.
	Authoritative bool
	Zone          *time.Location
	// Location is the venue LocationRef resolved to; uuid.Nil for the whole business's read.
	Location uuid.UUID
	Shifts   []PlannedShift
	// Next is set exactly when HasMore is.
	Next    *ShiftsCursor
	HasMore bool
}

// Shifts reads one page. Its errors: ErrShiftsUnbounded, ErrTimesheetRange (the range), ErrShiftsLocationUnknown,
// Admit's error, ErrShiftShape, and the database's.
func (r *Reader) Shifts(ctx context.Context, tenantID uuid.UUID, q ShiftsQuery) (ShiftsPage, error) {
	if q.Limit < 1 || q.Limit > ShiftsMaxLimit {
		return ShiftsPage{}, fmt.Errorf("ledger: shifts: a page of %d slices", q.Limit)
	}
	if q.Bound <= 0 {
		return ShiftsPage{}, ErrShiftsUnbounded
	}
	if q.From.Zero() || q.To.Zero() {
		return ShiftsPage{}, ErrTimesheetRange
	}
	if n := DaysBetween(q.From, q.To) + 1; n < 1 || n > ShiftsMaxDays {
		return ShiftsPage{}, ErrTimesheetRange
	}
	var out ShiftsPage
	err := r.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		if err := db.BoundStatements(ctx, tx, q.Bound); err != nil {
			return err
		}
		qs := store.New(tx)
		location := uuid.Nil
		if q.LocationRef != nil {
			ref := *q.LocationRef
			id, err := qs.GetLocationIDByExternalRef(ctx, store.GetLocationIDByExternalRefParams{TenantID: tenantID, ExternalRef: &ref})
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrShiftsLocationUnknown
			}
			if err != nil {
				return fmt.Errorf("resolve the location: %w", err)
			}
			location = id
		}
		if q.Admit != nil {
			if err := q.Admit(location); err != nil {
				return err
			}
		}
		connected, err := qs.GetTenantRMSConnected(ctx, tenantID)
		if err != nil {
			return fmt.Errorf("read the RMS mark: %w", err)
		}
		zone, err := planZone(ctx, qs, tenantID)
		if err != nil {
			return err
		}
		out.Authoritative, out.Zone, out.Location = !connected, zone, location

		after := ShiftsCursor{WorkDate: q.From, ID: uuid.Nil}
		if q.After != nil {
			after = *q.After
		}
		rows, err := shiftRows(ctx, qs, tenantID, location, q, after)
		if err != nil {
			return err
		}
		if len(rows) > q.Limit {
			rows = rows[:q.Limit]
			out.HasMore = true
		}
		out.Shifts = make([]PlannedShift, 0, len(rows))
		for _, row := range rows {
			s, err := plannedShiftOf(row, zone)
			if err != nil {
				return err
			}
			out.Shifts = append(out.Shifts, s)
		}
		if out.HasMore {
			last := out.Shifts[len(out.Shifts)-1]
			out.Next = &ShiftsCursor{WorkDate: last.WorkDate, Start: last.Start, ID: last.ID}
		}
		return nil
	})
	if err != nil {
		return ShiftsPage{}, fmt.Errorf("ledger: shifts: %w", err)
	}
	return out, nil
}

// planZone is the business's zone for the plan's instants. The panel's loadZone falls back to UTC with a log line;
// here the instants leave the system and an RMS would file 09:00 Malta as 09:00Z, so a zone that does not load is a
// failed read (503), never a guess.
func planZone(ctx context.Context, qs *store.Queries, tenantID uuid.UUID) (*time.Location, error) {
	clock, err := qs.GetTenantClock(ctx, tenantID)
	if err != nil {
		return nil, fmt.Errorf("load tenant clock: %w", err)
	}
	if clock.Timezone == "" {
		return nil, errors.New("the business has no time zone")
	}
	zone, err := time.LoadLocation(clock.Timezone)
	if err != nil {
		return nil, fmt.Errorf("load the business's time zone: %w", err)
	}
	return zone, nil
}

// EntryShifts is EntryShiftsTx in a transaction of its own: a replayed /v1 plan write's answer (M17-44b choice 9).
func (r *Reader) EntryShifts(ctx context.Context, tenantID, entry uuid.UUID) ([]PlannedShift, error) {
	var out []PlannedShift
	err := r.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		out, err = r.EntryShiftsTx(ctx, tx, tenantID, entry)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// EntryShiftsTx reads the slices one /v1 plan write created -- its parent entry's 'created' children -- in GET
// /v1/shifts' item shape and order (M17-44b choice 1): the write's answer, read in its own transaction, and its
// replay's. The rows are the entry's whether or not a later write replaced them (ListAPIShiftsOfEntry reads history),
// so a replay answers what the write did. A panel entry's id, or one of another business, reads no slice.
func (r *Reader) EntryShiftsTx(ctx context.Context, tx pgx.Tx, tenantID, entry uuid.UUID) ([]PlannedShift, error) {
	qs := store.New(tx)
	zone, err := planZone(ctx, qs, tenantID)
	if err != nil {
		return nil, fmt.Errorf("ledger: entry shifts: %w", err)
	}
	rows, err := qs.ListAPIShiftsOfEntry(ctx, store.ListAPIShiftsOfEntryParams{TenantID: tenantID, EntryID: entry})
	if err != nil {
		return nil, fmt.Errorf("ledger: entry shifts: %w", err)
	}
	out := make([]PlannedShift, 0, len(rows))
	for _, row := range rows {
		// The two rows carry the same columns in the same order (apishifts.sql): one conversion, one mapper.
		s, err := plannedShiftOf(store.ListAPIShiftsPageRow(row), zone)
		if err != nil {
			return nil, fmt.Errorf("ledger: entry shifts: %w", err)
		}
		out = append(out, s)
	}
	return out, nil
}

// shiftRows runs the page's one statement: the venue's when one was resolved (location != uuid.Nil), the whole business's
// otherwise -- the venue is the statement's only optional predicate, written `IS NULL OR` (apishifts.sql, Kabul 14).
func shiftRows(ctx context.Context, qs *store.Queries, tenantID, location uuid.UUID, q ShiftsQuery, after ShiftsCursor) ([]store.ListAPIShiftsPageRow, error) {
	var venue *uuid.UUID
	if location != uuid.Nil {
		venue = &location
	}
	rows, err := qs.ListAPIShiftsPage(ctx, store.ListAPIShiftsPageParams{TenantID: tenantID, LocationID: venue,
		FromDate: pgPlanDay(q.From), ToDate: pgPlanDay(q.To), AfterDate: pgPlanDay(after.WorkDate),
		AfterStart: pgtype.Time{Microseconds: int64(after.Start) * microsPerMinute, Valid: true}, AfterID: after.ID,
		PageSize: int32(q.Limit + 1)})
	if err != nil {
		return nil, fmt.Errorf("list the plan: %w", err)
	}
	return rows, nil
}

// microsPerMinute: a time column carries microseconds after midnight.
const microsPerMinute = 60_000_000

// pgPlanDay is a plan day as a date parameter (the driver carries a DATE as midnight UTC).
func pgPlanDay(d Date) pgtype.Date {
	return pgtype.Date{Time: time.Date(d.Year, d.Month, d.Day, 0, 0, 0, 0, time.UTC), Valid: true}
}

// planClock reads a time column as a wall clock; anything but a whole minute below 24:00 is ErrShiftShape.
func planClock(t pgtype.Time) (shiftplan.Clock, error) {
	if !t.Valid || t.Microseconds%microsPerMinute != 0 {
		return 0, ErrShiftShape
	}
	c, err := shiftplan.ClockAt(int(t.Microseconds / microsPerMinute))
	if err != nil {
		return 0, ErrShiftShape
	}
	return c, nil
}

// plannedShiftOf is one row as the read answers it, its instants in zone.
func plannedShiftOf(row store.ListAPIShiftsPageRow, zone *time.Location) (PlannedShift, error) {
	if !row.WorkDate.Valid {
		return PlannedShift{}, ErrShiftShape
	}
	start, err := planClock(row.StartTime)
	if err != nil {
		return PlannedShift{}, err
	}
	end, err := planClock(row.EndTime)
	if err != nil {
		return PlannedShift{}, err
	}
	day := workweek.DateIn(row.WorkDate.Time, time.UTC)
	s := PlannedShift{
		ID:       row.ID,
		Employee: ShiftEmployee{ID: row.EmployeeID, ExternalRef: row.EmployeeExternalRef, EmployeeCode: row.EmployeeCode},
		Location: ShiftLocation{ID: row.LocationID, ExternalRef: row.LocationExternalRef, Name: row.LocationName},
		WorkDate: day,
		Start:    start,
		End:      end,
		// 00:00 is the start of the next day: it is at or before every start, so the one comparison holds both.
		EndsNextDay: end <= start,
	}
	if row.DepartmentID != nil {
		if row.DepartmentName == nil {
			return PlannedShift{}, ErrShiftShape
		}
		s.Department = &ShiftDepartment{ID: *row.DepartmentID, Name: *row.DepartmentName}
	}
	s.StartsAt = workweek.InstantAt(day, int(start), zone)
	endDay := day
	if s.EndsNextDay {
		endDay = day.AddDays(1)
	}
	s.EndsAt = workweek.InstantAt(endDay, int(end), zone)
	return s, nil
}
