package tenant

// overtimerows_db_test.go -- the Overtime page's row read against REAL Postgres (M17-40 choices 2 and 4, Kabul 4's first
// two lines): the view is in the statement, the home unit is the resolver's on the month's last day, and the other
// business's person is in no answer.

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
)

// TestOvertimeRowsDB_TheViewIsInTheStatement: head office reads the business's three people -- the fixture's person
// has no unit row, so their row has no home unit --; St Julians' view reads its own person alone and Sliema's its own;
// an empty view reads nothing and fails nothing. The other business's person is in none of them.
func TestOvertimeRowsDB_TheViewIsInTheStatement(t *testing.T) {
	f := newStaffFixture(t)
	ctx := context.Background()
	f.at(t, "2054-06-03T10:00:00Z")
	here, err := f.staff.Add(ctx, f.addCmd("Overtime Here"))
	if err != nil {
		t.Fatalf("Add here: %v", err)
	}
	cmd := f.addCmd("Overtime There")
	cmd.LocationID = f.otherVenue
	there, err := f.staff.Add(ctx, cmd)
	if err != nil {
		t.Fatalf("Add there: %v", err)
	}
	d, err := workweek.ParseDate("2054-06-15")
	if err != nil {
		t.Fatal(err)
	}
	june := workweek.MonthOf(d)
	read := func(what string, view permission.View) map[uuid.UUID]OvertimeRow {
		t.Helper()
		rows, err := f.staff.OvertimeRows(ctx, f.tenantID, june, view)
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		out := map[uuid.UUID]OvertimeRow{}
		for _, r := range rows {
			out[r.EmployeeID] = r
		}
		if _, ok := out[f.foreignEmployee]; ok {
			t.Errorf("%s: the other business's person is a row", what)
		}
		return out
	}

	all := read("head office", permission.ViewAll())
	if len(all) != 3 {
		t.Fatalf("head office: %d rows, want 3 (two placed people and the fixture's unit-less person)", len(all))
	}
	if r := all[here.ID]; !r.HasHome || r.Home.LocationID != f.locationID || r.HomeName != "St Julians" {
		t.Errorf("head office: the St Julians person's home is %+v", r)
	}
	if r := all[there.ID]; !r.HasHome || r.Home.LocationID != f.otherVenue || r.HomeName != "Sliema" {
		t.Errorf("head office: the Sliema person's home is %+v", r)
	}
	if r, ok := all[f.employeeID]; !ok || r.HasHome {
		t.Errorf("head office: the unit-less person is %+v (in the answer: %v), want a row with no home unit", r, ok)
	}

	if got := read("St Julians", permission.ViewOf(f.locationID)); len(got) != 1 || got[here.ID].EmployeeID != here.ID {
		t.Errorf("St Julians' view: %v, want its own person alone", got)
	}
	if got := read("Sliema", permission.ViewOf(f.otherVenue)); len(got) != 1 || got[there.ID].EmployeeID != there.ID {
		t.Errorf("Sliema's view: %v, want its own person alone", got)
	}
	if got := read("an empty view", permission.View{}); len(got) != 0 {
		t.Errorf("an empty view: %d row(s), want none", len(got))
	}
	if _, err := f.staff.OvertimeRows(ctx, uuid.Nil, june, permission.ViewAll()); err == nil {
		t.Error("a read with no business answered, want a refusal")
	}
}
