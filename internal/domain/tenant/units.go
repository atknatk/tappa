package tenant

// units.go -- the HOME UNIT and its dated history (M17-08; docs/plan/m17-ik.md M17-08, ADR 0052 "M17-08
// uygulama notu", migration 00127).
//
// A UNIT is a (venue, department) pair: the department's unit when the person has one, else the venue's. It
// is the venue or the department row itself -- nothing is matched by name, and a department always sits under
// a venue (00002), so the venue half is never missing.
//
// THE HISTORY IS APPEND-ONLY (00127: tappa_forbid_mutation for every role). Each row says "from this Monday,
// this person belongs to this unit"; a week's unit is read on its Monday, a month's on its last day, through
// ONE resolver -- internal/domain/workweek's Resolve (the latest start, then the newest created_at, then the
// largest id). Two writers, both in the transaction of the employees write they follow:
//
//	Add   the first row, from the hire week's Monday -- with no hire date (the add form has none), this
//	      week's Monday (HR-REF §1.2.1 (4); workweek.HireWeek);
//	Move  a row from the NEXT Monday whenever the unit changes (HR-REF §1.2.2; workweek.TransferWeek): a move
//	      on Wednesday 2026-12-02 counts from 2026-12-07; the same unit, or no venue at all, writes nothing.
//
// 🔴 THE PROFILE MOVES NOW, THE UNIT FROM NEXT MONDAY. employees.location_id changes the moment a move is
// saved, and the tap path's business-day cascade reads that profile branch (ADR 0032 §A.2); the dated unit
// changes on the next Monday. The two can differ for up to a week, and which one a reader means is that
// reader's decision (M17-28 decides it for the business-day cascade). This file only keeps both true.
//
// "TODAY" IS THE BUSINESS'S. The Monday is worked out in the tenant's zone (tenants.timezone): the first
// hours of a Maltese Monday are still Sunday in UTC (HR-REF §1.5/8). The clock is the server's (Staff.now).
//
// A ROW NAMES ITS WRITER: created_by is the verified panel actor the write was made for (CardActor -- in
// production adminauth.Actor, which only Verify makes), and the actor is marked in the transaction first, so
// 00127's trigger can check the two are the same admin.

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/store"
)

// Unit is a home unit: a venue, and the department within it when there is one.
type Unit struct {
	LocationID uuid.UUID
	// DepartmentID is nil for a venue unit.
	DepartmentID *uuid.UUID
}

// Key is the unit's own row: the department when there is one, else the venue.
func (u Unit) Key() uuid.UUID {
	if u.DepartmentID != nil {
		return *u.DepartmentID
	}
	return u.LocationID
}

// UnitAssignment is one row of a person's unit history.
type UnitAssignment struct {
	ID         uuid.UUID
	EmployeeID uuid.UUID
	Unit
	// EffectiveFrom is the Monday the row counts from.
	EffectiveFrom workweek.Date
	// CreatedAt is the database's clock when the row was written (a tie-break, never a writer's value).
	CreatedAt time.Time
}

func (a UnitAssignment) effective() workweek.Effective {
	return workweek.Effective{From: a.EffectiveFrom, CreatedAt: a.CreatedAt, ID: a.ID}
}

// ResolveUnits is the resolver over rows already read: for every employee among rows, the row in force on
// day -- workweek.Resolve, per employee. An employee with no row in force on day is absent from the answer
// (unit-less on that day: hired later, or API-managed with no venue). The order of rows does not matter.
func ResolveUnits(rows []UnitAssignment, day workweek.Date) map[uuid.UUID]UnitAssignment {
	byEmployee := map[uuid.UUID][]UnitAssignment{}
	for _, r := range rows {
		byEmployee[r.EmployeeID] = append(byEmployee[r.EmployeeID], r)
	}
	out := make(map[uuid.UUID]UnitAssignment, len(byEmployee))
	for id, rs := range byEmployee {
		if r, ok := workweek.Resolve(rs, day, UnitAssignment.effective); ok {
			out[id] = r
		}
	}
	return out
}

// UnitsOn is THE unit read (one function for both of the card's reads): every employee's unit on day, from
// the business's history -- keyed by employee id. WeekUnits and MonthUnits only choose the day.
func (s *Staff) UnitsOn(ctx context.Context, tenantID uuid.UUID, day workweek.Date) (map[uuid.UUID]UnitAssignment, error) {
	if tenantID == uuid.Nil {
		return nil, errors.New("tenant: tenant id is required")
	}
	if !day.Valid() {
		return nil, errors.New("tenant: the unit read needs a real day")
	}
	var rows []UnitAssignment
	err := s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		got, err := store.New(tx).ListEmployeeUnitAssignmentsUpTo(ctx, store.ListEmployeeUnitAssignmentsUpToParams{
			TenantID: tenantID, AsOf: pgDay(day),
		})
		if err != nil {
			return err
		}
		rows = make([]UnitAssignment, 0, len(got))
		for _, g := range got {
			rows = append(rows, UnitAssignment{
				ID: g.ID, EmployeeID: g.EmployeeID,
				Unit:          Unit{LocationID: g.LocationID, DepartmentID: g.DepartmentID},
				EffectiveFrom: workweek.DateIn(g.EffectiveFrom.Time, time.UTC),
				CreatedAt:     g.CreatedAt,
			})
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("tenant: read the unit history: %w", err)
	}
	return ResolveUnits(rows, day), nil
}

// WeekUnits is the grids' read (Shifts, Work Hours, the week lock): the unit on the week's Monday.
func (s *Staff) WeekUnits(ctx context.Context, tenantID uuid.UUID, w workweek.Week) (map[uuid.UUID]UnitAssignment, error) {
	return s.UnitsOn(ctx, tenantID, w.Monday())
}

// MonthUnits is the monthly read (Overtime, M17-40): the unit on the month's LAST calendar day (HR-REF
// §1.2.5), the current month included -- a dated move later in the month carries the whole month.
//
// ⚠️ A NAMED COST (M17-09's note, user decision 2026-12-09: the document's rule holds): under the Thursday
// rule the last day can sit in the next month's first week -- 2026-06-30 is in July's week of 06-29 -- so a
// move effective 2026-06-29 takes all of June to the new unit although every week June owns was spent in the
// old one.
func (s *Staff) MonthUnits(ctx context.Context, tenantID uuid.UUID, m workweek.Month) (map[uuid.UUID]UnitAssignment, error) {
	return s.UnitsOn(ctx, tenantID, m.Last())
}

// ErrNoUnitDay: the business's zone could not be loaded, so no Monday can be worked out. A dated row is
// append-only; it is not written in a zone guessed at (UTC would move a Monday-morning write a week back).
var ErrNoUnitDay = errors.New("tenant: the business's time zone cannot be loaded, so the unit's Monday is unknown")

// businessToday is today in the business's zone, read inside tx.
func (s *Staff) businessToday(ctx context.Context, q *store.Queries, tenantID uuid.UUID) (workweek.Date, error) {
	clock, err := q.GetTenantClock(ctx, tenantID)
	if err != nil {
		return workweek.Date{}, fmt.Errorf("read the business's zone: %w", err)
	}
	if clock.Timezone == "" || clock.Timezone == "Local" {
		return workweek.Date{}, ErrNoUnitDay
	}
	loc, err := time.LoadLocation(clock.Timezone)
	if err != nil {
		return workweek.Date{}, fmt.Errorf("%w: %w", ErrNoUnitDay, err)
	}
	return workweek.DateIn(s.now(), loc), nil
}

// writeUnit writes the person's CURRENT unit (the employees row as it stands in tx) as a panel row from
// monday, written for a. written is false when the person has no home venue (no row: a unit-less person).
func writeUnit(ctx context.Context, q *store.Queries, a CardActor, tenantID, employeeID uuid.UUID, monday workweek.Date) (written bool, err error) {
	if monday.Weekday() != time.Monday {
		// 00127's CHECK would refuse it too; a Monday that is not one is this file's defect, said here.
		return false, fmt.Errorf("tenant: a unit row starts on a Monday, not on %s", monday.Weekday())
	}
	_, err = q.InsertEmployeeUnitAssignment(ctx, store.InsertEmployeeUnitAssignmentParams{
		TenantID: tenantID, EmployeeID: employeeID, EffectiveFrom: pgDay(monday), CreatedBy: a.AdminUserID(),
	})
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, pgx.ErrNoRows):
		return false, nil
	default:
		return false, fmt.Errorf("write the unit row: %w", err)
	}
}

// sameUnit reports whether two placements are the same unit; a missing venue is no unit at all.
func sameUnit(aLoc, aDep, bLoc, bDep *uuid.UUID) bool {
	if aLoc == nil || bLoc == nil {
		return aLoc == nil && bLoc == nil
	}
	return *aLoc == *bLoc && sameDepartment(aDep, bDep)
}

// unitActor checks that a write's verified actor is the command's tenant and actor: the audit row names
// ActorID and the unit row names a, so the two must be one admin. A person's day cutoff (DayCutoffs.Set,
// M17-49) asks the same of its command: its trail row names ActorID and its transaction is marked with a.
func unitActor(a CardActor, tenantID, actorID uuid.UUID) error {
	if a == nil || a.TenantID() == uuid.Nil || a.AdminUserID() == uuid.Nil ||
		a.TenantID() != tenantID || a.AdminUserID() != actorID {
		return ErrNoCardActor
	}
	return nil
}

// pgDay is a Date as the driver carries a DATE: midnight UTC.
func pgDay(d workweek.Date) pgtype.Date {
	return pgtype.Date{Time: time.Date(d.Year, d.Month, d.Day, 0, 0, 0, 0, time.UTC), Valid: true}
}

// unitHistoryKeys are 00127's keys from employee_unit_assignments to the two unit tables.
const (
	venueUnitHistoryKey      = "employee_unit_assignments_location_fk"
	departmentUnitHistoryKey = "employee_unit_assignments_department_fk"
)

// isUnitHistoryKey reports whether err is 00127's RESTRICT key from the unit history to the named table.
func isUnitHistoryKey(err error, constraint string) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "23503" && pg.ConstraintName == constraint
}
