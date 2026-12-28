package tenant

// venueunit_db_test.go -- M17-43's first measured premise (docs/plan/m17-ik.md M17-43, Kabul 5's first item and choice 4),
// written and run BEFORE the card's code: /v1's branch change writes the unit (new venue, no department) and leaves the
// department to the panel, so a venue unit must be a valid unit in a business that HAS departments.

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/store"
)

// venueUnitMutantInsert is InsertEmployeeUnitAssignment with ONE mutant predicate: a person with no department at a
// venue that has departments gets no row. It is the CONTROL's rule, never the product's.
const venueUnitMutantInsert = `INSERT INTO employee_unit_assignments (tenant_id, employee_id, location_id, department_id, effective_from, created_by)
SELECT e.tenant_id, e.id, e.location_id, e.department_id, $3::date, $4::uuid
FROM employees e
WHERE e.tenant_id = $1
  AND e.id = $2
  AND e.location_id IS NOT NULL
  AND (e.department_id IS NOT NULL
       OR NOT EXISTS (SELECT 1 FROM departments d WHERE d.tenant_id = e.tenant_id AND d.location_id = e.location_id))`

// TestUnitsDB_AVenueUnitInADepartmentalBusinessIsResolved (M17-43 Kabul 5's first test): in a business with departments --
// the fixture's other venue holds f.departmentID -- a unit row naming the venue ALONE is written by both of today's writers
// and the one resolver (UnitsOn) answers it as the venue unit: DepartmentID nil, Key the venue.
//   - a first row: Add at the venue with no department, from the add week's Monday;
//   - a move's row: from the venue's department unit to the venue unit, from the next Monday; the week before still reads
//     the department unit.
//
// CONTROL: the writer's statement with a mutant predicate that refuses a department-less unit at a venue with
// departments writes no row for such a person and the resolver answers "no unit" -- the check below reads that as red;
// the product's statement (InsertEmployeeUnitAssignment) then writes the same person's row and the resolver answers it.
func TestUnitsDB_AVenueUnitInADepartmentalBusinessIsResolved(t *testing.T) {
	f := newStaffFixture(t)
	ctx := context.Background()
	venueUnit := Unit{LocationID: f.otherVenue}
	date := func(s string) workweek.Date {
		t.Helper()
		d, err := workweek.ParseDate(s)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	isVenueUnit := func(day string, person uuid.UUID) (string, bool) {
		t.Helper()
		got, err := f.staff.UnitsOn(ctx, f.tenantID, date(day))
		if err != nil {
			t.Fatalf("UnitsOn %s: %v", day, err)
		}
		a, ok := got[person]
		switch {
		case !ok:
			return "no unit", false
		case a.LocationID != venueUnit.LocationID || a.DepartmentID != nil || a.Key() != f.otherVenue:
			return a.LocationID.String() + "/" + idText(a.DepartmentID), false
		}
		return "", true
	}

	// A first row.
	f.at(t, "2054-12-02T10:00:00Z")
	cmd := f.addCmd("Venue Unit First Row")
	cmd.LocationID, cmd.DepartmentID = f.otherVenue, nil
	first, err := f.staff.Add(ctx, cmd)
	if err != nil {
		t.Fatalf("Add at a departmental venue with no department: %v", err)
	}
	rows := f.unitRows(t, first.ID)
	if len(rows) != 1 || rows[0].loc != f.otherVenue || rows[0].dep != nil || rows[0].from != "2054-11-30" {
		t.Fatalf("the first row: %+v, want one row (%s, no department) from 2054-11-30", rows, f.otherVenue)
	}
	if got, ok := isVenueUnit("2054-11-30", first.ID); !ok {
		t.Errorf("UnitsOn the first row's Monday: %s, want the venue unit", got)
	}

	// A move's row: the department unit, then the venue unit from the next Monday.
	f.at(t, "2054-01-07T10:00:00Z")
	cmd = f.addCmd("Venue Unit Moved")
	cmd.LocationID, cmd.DepartmentID = f.otherVenue, &f.departmentID
	moved, err := f.staff.Add(ctx, cmd)
	if err != nil {
		t.Fatalf("Add in the department: %v", err)
	}
	f.at(t, "2054-12-02T10:00:00Z")
	if _, err := f.staff.Move(ctx, MoveCommand{TenantID: f.tenantID, EmployeeID: moved.ID, ActorID: f.actorID, Actor: f.actor(),
		LocationID: f.otherVenue}); err != nil {
		t.Fatalf("Move to the venue unit: %v", err)
	}
	if got, ok := isVenueUnit("2054-12-07", moved.ID); !ok {
		t.Errorf("UnitsOn the move's Monday: %s, want the venue unit", got)
	}
	got, err := f.staff.UnitsOn(ctx, f.tenantID, date("2054-12-06"))
	if err != nil {
		t.Fatal(err)
	}
	if a, ok := got[moved.ID]; !ok || a.DepartmentID == nil || *a.DepartmentID != f.departmentID {
		t.Errorf("UnitsOn the day before the move's Monday: %+v (%v), want the department unit", a, ok)
	}

	// CONTROL.
	person := uuid.New()
	if err := f.data.WithTenant(ctx, f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO employees (id, tenant_id, location_id, full_name, status)
		                        VALUES ($1, $2, $3, 'Venue Unit Control', 'invited')`, person, f.tenantID, f.otherVenue)
		return err
	}); err != nil {
		t.Fatalf("fixture: %v", err)
	}
	write := func(what string, run func(ctx context.Context, tx pgx.Tx) (int64, error)) int64 {
		t.Helper()
		var n int64
		if err := f.data.WithTenant(ctx, f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
			if err := f.actor().Mark(ctx, tx); err != nil {
				return err
			}
			var err error
			n, err = run(ctx, tx)
			return err
		}); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		return n
	}
	if n := write("the mutant", func(ctx context.Context, tx pgx.Tx) (int64, error) {
		tag, err := tx.Exec(ctx, venueUnitMutantInsert, f.tenantID, person, "2054-11-30", f.actorID)
		return tag.RowsAffected(), err
	}); n != 0 {
		t.Fatalf("CONTROL: the mutant wrote %d rows, want none (its predicate is what makes it the mutant)", n)
	}
	if got, ok := isVenueUnit("2054-11-30", person); ok || got != "no unit" {
		t.Fatalf("CONTROL: under the mutant the check reads %q (ok=%v), want \"no unit\" -- the check could not go red", got, ok)
	}
	if n := write("the product's statement", func(ctx context.Context, tx pgx.Tx) (int64, error) {
		_, err := store.New(tx).InsertEmployeeUnitAssignment(ctx, store.InsertEmployeeUnitAssignmentParams{
			TenantID: f.tenantID, EmployeeID: person, EffectiveFrom: pgDay(date("2054-11-30")), CreatedBy: f.actorID,
		})
		return 1, err
	}); n != 1 {
		t.Fatal("the product's statement wrote nothing")
	}
	if got, ok := isVenueUnit("2054-11-30", person); !ok {
		t.Errorf("after the product's statement: %s, want the venue unit", got)
	}
}
