package tenant

// units_db_test.go -- M17-08's writers and reader against REAL Postgres (migration 00127): Add dates the first
// unit from the hire week's Monday, Move dates a changed unit from the next Monday, both in the business's
// zone and both naming the verified actor; the resolver reads a week on its Monday and a month on its last
// day; a unit seen in the history is not deleted, and the panel's delete paths say so in their own words.

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/domain/workweek"
)

// unitRow is one stored row of a person's unit history.
type unitRow struct {
	loc       uuid.UUID
	dep       *uuid.UUID
	from      string
	source    string
	createdBy *uuid.UUID
}

// unitRows reads one person's unit rows in the order the resolver ranks them (oldest first), in the
// tenant's own context.
func (f *staffFixture) unitRows(t *testing.T, employeeID uuid.UUID) []unitRow {
	t.Helper()
	var out []unitRow
	err := f.data.WithTenant(context.Background(), f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT location_id, department_id, effective_from::text, source, created_by
		                              FROM employee_unit_assignments WHERE tenant_id = $1 AND employee_id = $2
		                             ORDER BY effective_from, created_at, id`, f.tenantID, employeeID)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (unitRow, error) {
			var x unitRow
			err := r.Scan(&x.loc, &x.dep, &x.from, &x.source, &x.createdBy)
			return x, err
		})
		return err
	})
	if err != nil {
		t.Fatalf("read the unit rows: %v", err)
	}
	return out
}

// instant parses an RFC 3339 instant.
func instant(t *testing.T, s string) time.Time {
	t.Helper()
	v, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// at sets the fixture's server clock.
//
// ⚠️ THE CLOCKS ARE 2054's (M17-31): 00161's belt refuses a tappa_app unit row after the first that starts before the
// REAL current Monday (unit_assignment_not_backdated), so a move on a past fake clock -- these tests' 2026 instants --
// is refused. Every instant and date is shifted by 28 years: the Gregorian calendar repeats every 28 years between 1901
// and 2099, so each date keeps its weekday and Malta's EU summer-time Sundays fall on the same dates (the last Sundays
// of March and October). The comments keep the card's 2026 examples. A named, time-bounded cost: in 2054 these tests
// move again.
func (f *staffFixture) at(t *testing.T, s string) {
	t.Helper()
	v := instant(t, s)
	f.staff.now = func() time.Time { return v }
}

func wantPanelRow(t *testing.T, what string, r unitRow, loc uuid.UUID, dep *uuid.UUID, from string, actor uuid.UUID) {
	t.Helper()
	if r.loc != loc || !sameDepartment(r.dep, dep) || r.from != from || r.source != "panel" || r.createdBy == nil || *r.createdBy != actor {
		t.Errorf("%s: row (%s, %v, %s, %s, writer %v), want (%s, %v, %s, panel, writer %s)",
			what, r.loc, r.dep, r.from, r.source, r.createdBy, loc, dep, from, actor)
	}
}

// TestUnitsDB_AddDatesTheFirstUnitFromTheHireWeeksMonday (HR-REF §1.2.1 (4)): the add form has no hire date,
// so the first row counts from THIS week's Monday -- in the business's zone (the fixture's: Europe/Malta),
// never UTC: an add at 2026-06-14T22:30Z is Monday 00:30 in Malta and counts from 2026-06-15, one at
// 21:30Z is still Sunday there and counts from 2026-06-08 (PW-06's shape). The row is the unit the person
// was placed in (a department unit when there is one), source panel, and names the verified actor; the
// trail says the Monday.
func TestUnitsDB_AddDatesTheFirstUnitFromTheHireWeeksMonday(t *testing.T) {
	f := newStaffFixture(t)
	for _, c := range []struct {
		name, now, want string
		dept            bool
	}{
		{"a Wednesday counts from its week's Monday", "2054-12-02T10:00:00Z", "2054-11-30", false},
		{"a Monday morning counts from that Monday", "2054-12-07T08:00:00Z", "2054-12-07", false},
		{"Sunday in UTC is Monday in Malta", "2054-06-14T22:30:00Z", "2054-06-15", false},
		{"Sunday night in Malta stays in its week", "2054-06-14T21:30:00Z", "2054-06-08", false},
		{"a department unit", "2054-12-02T10:00:00Z", "2054-11-30", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			f.at(t, c.now)
			cmd := f.addCmd("Unit " + c.name)
			loc, dep := f.locationID, (*uuid.UUID)(nil)
			if c.dept {
				cmd.LocationID, cmd.DepartmentID = f.otherVenue, &f.departmentID
				loc, dep = f.otherVenue, &f.departmentID
			}
			p, err := f.staff.Add(context.Background(), cmd)
			if err != nil {
				t.Fatalf("Add: %v", err)
			}
			rows := f.unitRows(t, p.ID)
			if len(rows) != 1 {
				t.Fatalf("%d unit rows after the add, want 1", len(rows))
			}
			wantPanelRow(t, "the first row", rows[0], loc, dep, c.want, f.actorID)
			detail, _ := f.auditDetail(t, f.tenantID, ActionEmployeeAdded, p.ID)
			if !containsJSONField(detail, "unit_from", c.want) {
				t.Errorf("the add's trail %s does not say unit_from %s", detail, c.want)
			}
		})
	}
}

// TestUnitsDB_AMoveDatesTheNewUnitFromTheNextMonday (HR-REF §1.2.2): a move that changes the unit writes
// one row from the NEXT Monday in the business's zone -- the card's example, a move on Wednesday
// 2026-12-02, counts from 2026-12-07; a Monday's move waits a week; the first hours of a Maltese Monday
// (Sunday in UTC) are Monday's. The person's profile moves at once (the employees row) while the unit
// waits: the two differ until that Monday. The row is the new unit, names the actor; the trail says the
// Monday.
func TestUnitsDB_AMoveDatesTheNewUnitFromTheNextMonday(t *testing.T) {
	f := newStaffFixture(t)
	for _, c := range []struct{ name, now, want string }{
		{"the card's example: Wednesday 2026-12-02", "2054-12-02T10:00:00Z", "2054-12-07"},
		{"a Monday's move waits a week", "2054-12-07T09:00:00Z", "2054-12-14"},
		{"Sunday in UTC is Monday in Malta", "2054-06-14T22:30:00Z", "2054-06-22"},
		{"Sunday night in Malta is still the week before", "2054-06-14T21:30:00Z", "2054-06-15"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f.at(t, "2054-01-07T10:00:00Z")
			p, err := f.staff.Add(context.Background(), f.addCmd("Move "+c.name))
			if err != nil {
				t.Fatalf("Add: %v", err)
			}
			f.at(t, c.now)
			if _, err := f.staff.Move(context.Background(), MoveCommand{
				TenantID: f.tenantID, EmployeeID: p.ID, ActorID: f.actorID, Actor: f.actor(),
				LocationID: f.otherVenue, DepartmentID: &f.departmentID,
			}); err != nil {
				t.Fatalf("Move: %v", err)
			}
			if loc, dep := f.placementOf(t, p.ID); loc != f.otherVenue || dep == nil || *dep != f.departmentID {
				t.Errorf("the profile is %s/%v right after the move, want the new placement at once", loc, dep)
			}
			rows := f.unitRows(t, p.ID)
			if len(rows) != 2 {
				t.Fatalf("%d unit rows after the add and the move, want 2", len(rows))
			}
			wantPanelRow(t, "the starting row", rows[0], f.locationID, nil, "2054-01-05", f.actorID)
			wantPanelRow(t, "the move's row", rows[1], f.otherVenue, &f.departmentID, c.want, f.actorID)
			detail, _ := f.auditDetail(t, f.tenantID, ActionEmployeeMoved, p.ID)
			if !containsJSONField(detail, "unit_from", c.want) {
				t.Errorf("the move's trail %s does not say unit_from %s", detail, c.want)
			}
		})
	}
}

// TestUnitsDB_AVenuelessPersonsFirstMoveCountsFromTheNextMonday (K-14; audit round 1): an API-managed
// person has no home venue and no unit row (the backfill and Add never write one). The panel's first move gives
// them a venue AND their first unit row -- from the NEXT Monday, like every move (a Wednesday 2026-12-02 move
// counts from 2026-12-07), panel, naming the actor: they are unit-less until then, by the rule.
func TestUnitsDB_AVenuelessPersonsFirstMoveCountsFromTheNextMonday(t *testing.T) {
	f := newStaffFixture(t)
	ctx := context.Background()
	person := uuid.New()
	if err := f.data.WithTenant(ctx, f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO employees (id, tenant_id, location_id, full_name, status, external_ref)
		                        VALUES ($1, $2, NULL, 'Managed By The API', 'invited', $3)`, person, f.tenantID, "k14-"+person.String()[:8])
		return err
	}); err != nil {
		t.Fatalf("fixture: %v", err)
	}
	if rows := f.unitRows(t, person); len(rows) != 0 {
		t.Fatalf("PREMISE: a venue-less person has %d unit rows, want none", len(rows))
	}
	f.at(t, "2054-12-02T10:00:00Z")
	if _, err := f.staff.Move(ctx, MoveCommand{TenantID: f.tenantID, EmployeeID: person, ActorID: f.actorID, Actor: f.actor(),
		LocationID: f.locationID}); err != nil {
		t.Fatalf("Move: %v", err)
	}
	rows := f.unitRows(t, person)
	if len(rows) != 1 {
		t.Fatalf("%d unit rows after the first move, want 1", len(rows))
	}
	wantPanelRow(t, "the first move's row", rows[0], f.locationID, nil, "2054-12-07", f.actorID)
	got, err := f.staff.WeekUnits(ctx, f.tenantID, workweek.WeekAt(instant(t, "2054-12-02T10:00:00Z"), time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got[person]; ok {
		t.Error("the move's own week names a unit for the person; they are unit-less until the next Monday")
	}
}

// TestUnitsDB_ARefusedMoveWritesNoUnitRow: the same placement is the same unit and is refused
// (ErrSamePlacement) -- no row; a move to another business's venue is refused -- no row; a move or an add
// without the verified actor of the command's business and admin is ErrNoCardActor before anything is
// written (the placement and the history stay as they were).
func TestUnitsDB_ARefusedMoveWritesNoUnitRow(t *testing.T) {
	f := newStaffFixture(t)
	ctx := context.Background()
	f.at(t, "2054-12-02T10:00:00Z")
	p, err := f.staff.Add(ctx, f.addCmd("Refused Moves"))
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	move := func(loc uuid.UUID, dep *uuid.UUID, a CardActor) error {
		_, err := f.staff.Move(ctx, MoveCommand{TenantID: f.tenantID, EmployeeID: p.ID, ActorID: f.actorID, Actor: a,
			LocationID: loc, DepartmentID: dep})
		return err
	}
	if err := move(f.locationID, nil, f.actor()); !errors.Is(err, ErrSamePlacement) {
		t.Fatalf("the same placement: %v, want ErrSamePlacement", err)
	}
	if err := move(f.foreignVenue, nil, f.actor()); !errors.Is(err, ErrUnknownPlacement) {
		t.Fatalf("another business's venue: %v, want ErrUnknownPlacement", err)
	}
	for _, c := range []struct {
		what string
		a    CardActor
	}{
		{"no actor", nil},
		{"another admin than the command's", newTestCardActor(f.tenantID, f.foreignActorID)},
		{"another business's actor", newTestCardActor(f.foreignTenant, f.actorID)},
	} {
		if err := move(f.otherVenue, &f.departmentID, c.a); !errors.Is(err, ErrNoCardActor) {
			t.Errorf("a move with %s: %v, want ErrNoCardActor", c.what, err)
		}
		cmd := f.addCmd("Never Added")
		cmd.Actor = c.a
		if _, err := f.staff.Add(ctx, cmd); !errors.Is(err, ErrNoCardActor) {
			t.Errorf("an add with %s: %v, want ErrNoCardActor", c.what, err)
		}
	}
	if loc, dep := f.placementOf(t, p.ID); loc != f.locationID || dep != nil {
		t.Errorf("the refused moves changed the placement to %s/%v", loc, dep)
	}
	if rows := f.unitRows(t, p.ID); len(rows) != 1 {
		t.Errorf("%d unit rows after refused moves, want the starting row alone", len(rows))
	}
}

// TestUnitsDB_TheResolverReadsTheWeekAndTheMonth: ONE resolver (UnitsOn, workweek.Resolve's rule) answers the
// grids' read (WeekUnits: the week's Monday) and the monthly read (MonthUnits: the month's last day). A
// person hired on Wednesday 2026-06-03 is in A from 2026-06-01; moved on Wednesday 2026-06-24 to B, they
// are in B from 2026-06-29:
//   - the week of 06-22 is A's, the week of 06-29 is B's;
//   - M17-09'S NAMED COST, as a row: June's last day (06-30) sits in July's week of 06-29, so June's monthly
//     read is B although every week June owns was spent in A (the document's rule, user decision 2026-12-09);
//   - before the hire there is no unit (May's read does not name the person).
//
// Three moves in one week share a Monday: the newest row wins (created_at, the database's clock), so the
// last move of the week is the unit from the next Monday. A person with no row is never in the answer.
func TestUnitsDB_TheResolverReadsTheWeekAndTheMonth(t *testing.T) {
	f := newStaffFixture(t)
	ctx := context.Background()
	f.at(t, "2054-06-03T10:00:00Z")
	p, err := f.staff.Add(ctx, f.addCmd("Resolver Person"))
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	move := func(now string, loc uuid.UUID, dep *uuid.UUID) {
		t.Helper()
		f.at(t, now)
		if _, err := f.staff.Move(ctx, MoveCommand{TenantID: f.tenantID, EmployeeID: p.ID, ActorID: f.actorID, Actor: f.actor(),
			LocationID: loc, DepartmentID: dep}); err != nil {
			t.Fatalf("Move at %s: %v", now, err)
		}
	}
	move("2054-06-24T10:00:00Z", f.otherVenue, &f.departmentID)

	a, b := Unit{LocationID: f.locationID}, Unit{LocationID: f.otherVenue, DepartmentID: &f.departmentID}
	date := func(s string) workweek.Date {
		d, err := workweek.ParseDate(s)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	check := func(what string, got map[uuid.UUID]UnitAssignment, err error, want *Unit) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		if _, ok := got[f.employeeID]; ok {
			t.Errorf("%s: the fixture's person, who has no unit row, is in the answer", what)
		}
		r, ok := got[p.ID]
		switch {
		case want == nil && ok:
			t.Errorf("%s: %s/%v, want no unit", what, r.LocationID, r.DepartmentID)
		case want != nil && !ok:
			t.Errorf("%s: no unit, want %s/%v", what, want.LocationID, want.DepartmentID)
		case want != nil && (r.LocationID != want.LocationID || !sameDepartment(r.DepartmentID, want.DepartmentID) || r.Key() != want.Key()):
			t.Errorf("%s: %s/%v, want %s/%v", what, r.LocationID, r.DepartmentID, want.LocationID, want.DepartmentID)
		}
	}
	for _, c := range []struct {
		what string
		week string
		want *Unit
	}{
		{"the week of 06-22 (the move's own week)", "2054-06-24", &a},
		{"the week of 06-29", "2054-07-01", &b},
		{"the hire week (06-01)", "2054-06-03", &a},
		{"the week before the hire", "2054-05-27", nil},
	} {
		got, err := f.staff.WeekUnits(ctx, f.tenantID, workweek.WeekOf(date(c.week)))
		check("WeekUnits: "+c.what, got, err, c.want)
	}
	for _, c := range []struct {
		what  string
		month string
		want  *Unit
	}{
		{"M17-09's named cost: June is read on 06-30, in July's week of 06-29", "2054-06-15", &b},
		{"May, before the hire", "2054-05-15", nil},
		{"July", "2054-07-15", &b},
	} {
		got, err := f.staff.MonthUnits(ctx, f.tenantID, workweek.MonthOf(date(c.month)))
		check("MonthUnits: "+c.what, got, err, c.want)
	}
	// The one function behind both: the week's Monday and the month's last day, asked directly.
	got, err := f.staff.UnitsOn(ctx, f.tenantID, date("2054-06-28"))
	check("UnitsOn 06-28", got, err, &a)
	got, err = f.staff.UnitsOn(ctx, f.tenantID, date("2054-06-29"))
	check("UnitsOn 06-29", got, err, &b)

	// Three moves in the week of 07-06 (from 07-13): B -> A on Monday, A -> B on Tuesday, B -> A on Wednesday.
	move("2054-07-06T08:00:00Z", f.locationID, nil)
	move("2054-07-07T08:00:00Z", f.otherVenue, &f.departmentID)
	move("2054-07-08T08:00:00Z", f.locationID, nil)
	got, err = f.staff.WeekUnits(ctx, f.tenantID, workweek.WeekOf(date("2054-07-13")))
	check("three moves in one week: the newest row on the same Monday", got, err, &a)
	got, err = f.staff.WeekUnits(ctx, f.tenantID, workweek.WeekOf(date("2054-07-08")))
	check("the week of the three moves is still B's", got, err, &b)
	if _, err := f.staff.UnitsOn(ctx, f.tenantID, workweek.Date{}); err == nil {
		t.Error("UnitsOn with no day answered, want a refusal")
	}
}

// TestUnitsDB_AUnitInTheHistoryIsNotDeleted (HR-REF §1.1.3): once a person's history names a venue or a
// department it cannot be deleted, even after everybody has moved away -- DeleteVenue and DeleteDepartment
// answer ErrVenueInUnitHistory / ErrDepartmentInUnitHistory (00127's keys, by name), not the race's
// ErrVenueInUse and not a failure; nothing was removed and no trail row was written. The positive control:
// a department nothing names is removed.
func TestUnitsDB_AUnitInTheHistoryIsNotDeleted(t *testing.T) {
	f := newStaffFixture(t)
	ctx := context.Background()
	venues, err := NewVenues(f.data, f.trail, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	venue3, spare := uuid.New(), uuid.New()
	if err := f.data.WithTenant(ctx, f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO locations (id, tenant_id, name) VALUES ($1, $2, 'Gzira')`, venue3, f.tenantID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO departments (id, tenant_id, location_id, name) VALUES ($1, $2, $3, 'Spare')`, spare, f.tenantID, f.otherVenue)
		return err
	}); err != nil {
		t.Fatalf("fixture: %v", err)
	}
	f.at(t, "2054-12-02T10:00:00Z")
	placed := func(name string, loc uuid.UUID, dep *uuid.UUID) {
		t.Helper()
		cmd := f.addCmd(name)
		cmd.LocationID, cmd.DepartmentID = loc, dep
		p, err := f.staff.Add(ctx, cmd)
		if err != nil {
			t.Fatalf("Add: %v", err)
		}
		if _, err := f.staff.Move(ctx, MoveCommand{TenantID: f.tenantID, EmployeeID: p.ID, ActorID: f.actorID, Actor: f.actor(),
			LocationID: f.locationID}); err != nil {
			t.Fatalf("Move away: %v", err)
		}
	}
	placed("Was At Gzira", venue3, nil)
	placed("Was In The Kitchen", f.otherVenue, &f.departmentID)

	if err := venues.DeleteVenue(ctx, DeleteCommand{TenantID: f.tenantID, ID: venue3, ActorID: f.actorID}); !errors.Is(err, ErrVenueInUnitHistory) {
		t.Errorf("deleting a venue the history names: %v, want ErrVenueInUnitHistory", err)
	}
	if err := venues.DeleteDepartment(ctx, DeleteCommand{TenantID: f.tenantID, ID: f.departmentID, ActorID: f.actorID}); !errors.Is(err, ErrDepartmentInUnitHistory) {
		t.Errorf("deleting a department the history names: %v, want ErrDepartmentInUnitHistory", err)
	}
	for _, target := range []uuid.UUID{venue3, f.departmentID} {
		for _, action := range []string{ActionLocationDeleted, ActionDepartmentDeleted} {
			if n := f.auditRows(t, f.tenantID, action, target); n != 0 {
				t.Errorf("%d %s trail rows for a refused removal", n, action)
			}
		}
	}
	if err := venues.DeleteDepartment(ctx, DeleteCommand{TenantID: f.tenantID, ID: spare, ActorID: f.actorID}); err != nil {
		t.Fatalf("the control (a department nothing names): %v", err)
	}
	if !strings.Contains(ErrVenueInUnitHistory.Error(), "unit history") || !strings.Contains(ErrDepartmentInUnitHistory.Error(), "unit history") {
		t.Error("the two refusals do not name the unit history")
	}
}
