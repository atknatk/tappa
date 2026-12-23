package tenant

// overtimerows.go -- THE OVERTIME PAGE'S ROW SET (M17-40 choices 3 and 4; docs/plan/m17-ik.md). Who is a row of a month,
// and the row's home unit. No minute is read here: the figures are the overtime reader's (internal/domain/workhours/grid,
// overtime.go), and the page hands it the ids this file returns.
//
// A ROW (choice 3) is a person employed (workweek.Employment.Employed) in at least one week the month OWNS
// (workweek.Month.Weeks, the Thursday rule) AND in payroll (workweek.Employment.InPayroll, active = not archived) over
// those weeks' span, the first Monday to the last Sunday -- not over the calendar month:
//   - a person who leaves on 2026-06-30 is a June row and a July row (06-29's week is July's);
//   - a person hired on 2026-08-01 is a July row (07-27 ... 08-02 is July's last week);
//   - a person employed on 2026-06-30 alone is a July row and not a June row -- a NAMED DEVIATION from HR-REF §4.4.1's
//     letter ("employed on any day of the month"): June owns no week that person is scored in;
//   - an archived person with no termination date is never a row (InPayroll needs a termination in or after the span).
//
// THE HOME UNIT (choice 4) is the unit row that applies on the month's LAST CALENDAR DAY (MonthUnits' rule, HR-REF §1.2.5),
// with its named cost: that day can sit in the next month's first week, so a move effective that week carries the whole
// month. A person with no unit row on that day has no home unit: only head office's view draws them (the "—" home cell);
// a branch's view never does (M17-08's and leave/view.go's named cost, until M17-43 dates /v1's unit writes).
//
// THE VIEW is in the statement (ListOvertimeRowPeople, M17-04) as a superset, and the resolved unit is asked of the view
// again here: a row is the view's when its home unit's venue is one the view shows.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
)

// OvertimeRow is one person of the Overtime page's month: the person cell's fields and the home unit.
type OvertimeRow struct {
	EmployeeID uuid.UUID
	Name       string
	// Code is employee_code, display only ("" when unset).
	Code string
	// Home is the unit row that applies on the month's last calendar day; HasHome false for a person with no unit then (a row
	// of head office's view only).
	Home    Unit
	HasHome bool
	// HomeName is the home unit as the panel names it ("Venue" or "Venue · Department"); "" without a home unit.
	HomeName string
}

// overtimeCandidate is a person the statement returned, before the row rule.
type overtimeCandidate struct {
	id         uuid.UUID
	name, code string
	active     bool
	employment workweek.Employment
}

// errOvertimeRowsInput is a call with no business or no month: a defect of the caller, never an empty page.
var errOvertimeRowsInput = errors.New("tenant: the overtime rows need a business and a month")

// OvertimeRows is the month's rows in view, by name then id. An empty view is no row and no read (a branch manager
// with no branch chosen).
func (s *Staff) OvertimeRows(ctx context.Context, tenantID uuid.UUID, m workweek.Month, view permission.View) ([]OvertimeRow, error) {
	if tenantID == uuid.Nil || !m.First().Valid() {
		return nil, errOvertimeRowsInput
	}
	if view.Empty() {
		return nil, nil
	}
	last := m.Last()
	var cands []overtimeCandidate
	var assignments []UnitAssignment
	names := map[uuid.UUID]string{}
	err := s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := store.New(tx)
		people, err := q.ListOvertimeRowPeople(ctx, store.ListOvertimeRowPeopleParams{
			TenantID: tenantID, AsOf: pgDay(last), ScopeAll: view.All(), ScopeLocations: view.Locations(),
		})
		if err != nil {
			return fmt.Errorf("read the month's people: %w", err)
		}
		if len(people) == 0 {
			return nil
		}
		for _, p := range people {
			cands = append(cands, overtimeCandidate{
				id: p.ID, name: p.FullName, code: deref(p.EmployeeCode), active: p.Status != statusDeactivated,
				employment: workweek.Employment{Hire: workDate(p.HireDate), Termination: workDate(p.TerminationDate)},
			})
		}
		ids := make([]uuid.UUID, len(cands))
		for i, c := range cands {
			ids[i] = c.id
		}
		rows, err := q.ListOvertimeRowUnits(ctx, store.ListOvertimeRowUnitsParams{TenantID: tenantID, EmployeeIds: ids, AsOf: pgDay(last)})
		if err != nil {
			return fmt.Errorf("read the unit history: %w", err)
		}
		for _, g := range rows {
			assignments = append(assignments, UnitAssignment{
				ID: g.ID, EmployeeID: g.EmployeeID, Unit: Unit{LocationID: g.LocationID, DepartmentID: g.DepartmentID},
				EffectiveFrom: workweek.DateIn(g.EffectiveFrom.Time, time.UTC), CreatedAt: g.CreatedAt,
			})
		}
		units, err := q.ListPanelUnits(ctx, tenantID)
		if err != nil {
			return fmt.Errorf("read the unit names: %w", err)
		}
		for _, u := range units {
			unit := Unit{LocationID: u.LocationID, DepartmentID: u.DepartmentID}
			name := u.LocationName
			if u.DepartmentName != nil {
				name += " · " + *u.DepartmentName
			}
			names[unit.Key()] = name
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("tenant: overtime rows: %w", err)
	}
	return overtimeRowSet(cands, ResolveUnits(assignments, last), names, m, view), nil
}

// overtimeRowSet is the row rule over what was read (the file comment): pure, so every boundary case is a table case.
func overtimeRowSet(cands []overtimeCandidate, units map[uuid.UUID]UnitAssignment, names map[uuid.UUID]string, m workweek.Month, view permission.View) []OvertimeRow {
	weeks := m.Weeks()
	if len(weeks) == 0 || view.Empty() {
		return nil
	}
	span := workweek.Range{From: weeks[0].Monday(), Through: weeks[len(weeks)-1].Sunday()}
	var out []OvertimeRow
	for _, c := range cands {
		if !slices.ContainsFunc(weeks, c.employment.Employed) || !c.employment.InPayroll(span, c.active) {
			continue
		}
		row := OvertimeRow{EmployeeID: c.id, Name: c.name, Code: c.code}
		if home, ok := units[c.id]; ok {
			if !view.Shows(home.LocationID) {
				continue
			}
			row.Home, row.HasHome, row.HomeName = home.Unit, true, names[home.Key()]
		} else if !view.All() {
			continue
		}
		out = append(out, row)
	}
	slices.SortFunc(out, func(a, b OvertimeRow) int {
		if c := strings.Compare(a.Name, b.Name); c != 0 {
			return c
		}
		return bytes.Compare(a.EmployeeID[:], b.EmployeeID[:])
	})
	return out
}

// workDate is a date column's day (stored as midnight UTC, M17-09's note); the zero Date for NULL.
func workDate(d pgtype.Date) workweek.Date {
	if !d.Valid {
		return workweek.Date{}
	}
	return workweek.DateIn(d.Time, time.UTC)
}
