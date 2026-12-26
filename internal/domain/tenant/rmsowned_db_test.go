package tenant

// rmsowned_db_test.go -- M17-54's Go walls on real Postgres (docs/plan/m17-ik.md M17-54, acceptance 1-3, 5, 7, 8):
// on a business connected to its RMS, the panel's writes of the employment fields, the pay type, a move to another
// venue with a ref and a venue's name are refused on a row with a ref and write nothing; the open fields, the rows with
// no ref and the business with no mark are written as before. 00179's belt behind these walls is internal/db's
// (connectedsystem00179_test.go).

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/store"
)

// rmsOwner runs one statement as the owner role (the mark is op_set_rms_connected's column, the refs are set here as
// the owner's form would).
func (f *staffFixture) rmsOwner(t *testing.T, sql string, args ...any) {
	t.Helper()
	conn := f.moveOwnerConn(t)
	defer func() { _ = conn.Close(context.Background()) }()
	if _, err := conn.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

// rmsConnect sets or clears the fixture business's mark.
func (f *staffFixture) rmsConnect(t *testing.T, on bool) {
	t.Helper()
	f.rmsOwner(t, `UPDATE tenants SET rms_connected_at = CASE WHEN $2::boolean THEN clock_timestamp() END WHERE id = $1`, f.tenantID, on)
}

// rmsPersonRef and rmsVenueRef set (or, with "", clear) a row's external ref.
func (f *staffFixture) rmsPersonRef(t *testing.T, id uuid.UUID, ref string) {
	t.Helper()
	f.rmsOwner(t, `UPDATE employees SET external_ref = NULLIF($3, '') WHERE tenant_id = $1 AND id = $2`, f.tenantID, id, ref)
}

func (f *staffFixture) rmsVenueRef(t *testing.T, id uuid.UUID, ref string) {
	t.Helper()
	f.rmsOwner(t, `UPDATE locations SET external_ref = NULLIF($3, '') WHERE tenant_id = $1 AND id = $2`, f.tenantID, id, ref)
}

// rmsHireDate is the fixture person's hire date ("" when none), read in the business's context.
func (f *staffFixture) rmsHireDate(t *testing.T, id uuid.UUID) string {
	t.Helper()
	var day string
	err := f.data.WithTenant(context.Background(), f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT coalesce(hire_date::text, '') FROM employees WHERE tenant_id = $1 AND id = $2`,
			f.tenantID, id).Scan(&day)
	})
	if err != nil {
		t.Fatal(err)
	}
	return day
}

// rmsBase is what a fresh row's employment form is drawn with.
func rmsBase() Employment {
	return Employment{FixedHours: "0", StandardHoursPerDay: "8", DefaultPayType: PayHourly}
}

func rmsHire(day string) Employment {
	e := rmsBase()
	d, err := time.Parse(time.DateOnly, day)
	if err != nil {
		panic(err)
	}
	e.HireDate = &d
	return e
}

// TestRMSOwnedDB_TheEmploymentFieldsAndThePayTypeOfARowWithARefAreClosed (acceptance 1, 2, 8): connected, a person
// with a ref -- a hire date and a pay type from the panel are ErrRMSOwned and write nothing (no value, no trail row);
// the default pay type (an open field) is written. CONTROL: with the mark cleared both refused writes go through
// (acceptance 8), and on a connected business a person with no ref is written.
func TestRMSOwnedDB_TheEmploymentFieldsAndThePayTypeOfARowWithARefAreClosed(t *testing.T) {
	f := newStaffFixture(t)
	ctx := context.Background()
	f.rmsConnect(t, true)
	f.rmsPersonRef(t, f.employeeID, "m1754-person")
	day := time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC)

	if _, err := f.staff.UpdateEmployment(ctx, f.actor(), f.employeeID, rmsBase(), rmsHire("2026-01-05")); !errors.Is(err, ErrRMSOwned) {
		t.Fatalf("a hire date on a connected row with a ref: %v, want ErrRMSOwned", err)
	}
	if _, err := f.staff.SetPayType(ctx, f.actor(), f.employeeID, PayMonthly, day); !errors.Is(err, ErrRMSOwned) {
		t.Fatalf("a pay type on a connected row with a ref: %v, want ErrRMSOwned", err)
	}
	if got := f.rmsHireDate(t, f.employeeID); got != "" {
		t.Errorf("the refused write left a hire date %q", got)
	}
	if n := f.auditRows(t, f.tenantID, ActionEmployeeEmploymentUpdated, f.employeeID); n != 0 {
		t.Errorf("the refused writes left %d employment trail rows, want 0", n)
	}
	if n := f.auditRows(t, f.tenantID, ActionEmployeePayTypeSet, f.employeeID); n != 0 {
		t.Errorf("the refused writes left %d pay type trail rows, want 0", n)
	}
	open := rmsBase()
	open.DefaultPayType = PayDaily
	if _, err := f.staff.UpdateEmployment(ctx, f.actor(), f.employeeID, rmsBase(), open); err != nil {
		t.Errorf("the default pay type (open) on a connected row with a ref: %v, want it written", err)
	}

	// Acceptance 8: the mark cleared, the panel writes again -- nothing was carried, nothing rewritten.
	f.rmsConnect(t, false)
	if _, err := f.staff.UpdateEmployment(ctx, f.actor(), f.employeeID, rmsBase(), rmsHire("2026-01-05")); err != nil {
		t.Errorf("a hire date after the mark is cleared: %v, want it written", err)
	}
	if _, err := f.staff.SetPayType(ctx, f.actor(), f.employeeID, PayMonthly, day); err != nil {
		t.Errorf("a pay type after the mark is cleared: %v, want it written", err)
	}

	// CONTROL: connected again, the person's ref removed (U8-c) -- the row is the panel's.
	f.rmsConnect(t, true)
	f.rmsPersonRef(t, f.employeeID, "")
	if _, err := f.staff.UpdateEmployment(ctx, f.actor(), f.employeeID, rmsHire("2026-01-05"), rmsHire("2025-12-29")); err != nil {
		t.Errorf("a hire date on a connected row with no ref: %v, want it written", err)
	}
	if got := f.rmsHireDate(t, f.employeeID); got != "2025-12-29" {
		t.Errorf("the hire date is %q, want 2025-12-29", got)
	}
}

// TestRMSOwnedDB_TheMoveArmsAndTheDepartment (acceptance 3): connected, a person with a ref -- a move to another venue
// with a ref is ErrRMSOwned and moves nothing (CONTROL: the target's ref is what closes it -- the same move to the
// venue with its ref removed is written); a department change at the person's own venue with a ref is written.
func TestRMSOwnedDB_TheMoveArmsAndTheDepartment(t *testing.T) {
	f := newStaffFixture(t)
	ctx := context.Background()
	f.rmsConnect(t, true)
	f.rmsPersonRef(t, f.employeeID, "m1754-person")
	f.rmsVenueRef(t, f.otherVenue, "m1754-other")
	move := func(to uuid.UUID, dept *uuid.UUID) error {
		_, err := f.staff.Move(ctx, MoveCommand{TenantID: f.tenantID, EmployeeID: f.employeeID, ActorID: f.actorID,
			Actor: f.actor(), LocationID: to, DepartmentID: dept})
		return err
	}
	trail, units := f.movedRows(t)
	if err := move(f.otherVenue, nil); !errors.Is(err, ErrRMSOwned) {
		t.Fatalf("a move to another venue with a ref: %v, want ErrRMSOwned", err)
	}
	if loc, _ := f.placementOf(t, f.employeeID); loc != f.locationID {
		t.Errorf("the refused move left the person at %s, want %s", loc, f.locationID)
	}
	if tr, un := f.movedRows(t); tr != trail || un != units {
		t.Errorf("the refused move wrote: trail %d -> %d, unit rows %d -> %d", trail, tr, units, un)
	}

	// CONTROL: the target's ref removed -- the same move is the panel's (no /v1 writer can name the venue).
	f.rmsVenueRef(t, f.otherVenue, "")
	if err := move(f.otherVenue, nil); err != nil {
		t.Fatalf("a move to a venue with no ref: %v, want it written", err)
	}
	// The venue gets its ref back: it is the person's own now, so a department there is a department change.
	f.rmsVenueRef(t, f.otherVenue, "m1754-other")
	dept := f.departmentID
	if err := move(f.otherVenue, &dept); err != nil {
		t.Errorf("a department at the person's own venue with a ref: %v, want it written", err)
	}
	// And the venue they came from, given a ref, is closed to them.
	f.rmsVenueRef(t, f.locationID, "m1754-home")
	if err := move(f.locationID, nil); !errors.Is(err, ErrRMSOwned) {
		t.Errorf("back to the first venue, now with a ref: %v, want ErrRMSOwned", err)
	}
}

// TestRMSOwnedDB_APersonWithNoHomeVenue (acceptance 3, K-14): connected, a person with a ref and no profile venue
// (the RMS has not sent a locationRef) -- a venue with a ref is ErrRMSOwned, a venue with no ref is written.
func TestRMSOwnedDB_APersonWithNoHomeVenue(t *testing.T) {
	f := newStaffFixture(t)
	ctx := context.Background()
	f.rmsConnect(t, true)
	f.rmsVenueRef(t, f.otherVenue, "m1754-other")
	person := uuid.New()
	f.rmsOwner(t, `INSERT INTO employees (id, tenant_id, full_name, status, invited_at, external_ref)
	               VALUES ($1, $2, 'Homeless Ref', 'active', now(), 'm1754-k14')`, person, f.tenantID)
	move := func(to uuid.UUID) error {
		_, err := f.staff.Move(ctx, MoveCommand{TenantID: f.tenantID, EmployeeID: person, ActorID: f.actorID,
			Actor: f.actor(), LocationID: to})
		return err
	}
	if err := move(f.otherVenue); !errors.Is(err, ErrRMSOwned) {
		t.Errorf("no home venue, a venue with a ref: %v, want ErrRMSOwned", err)
	}
	if err := move(f.locationID); err != nil {
		t.Errorf("no home venue, a venue with no ref: %v, want it written", err)
	}
}

// TestRMSOwnedDB_AVenuesNameIsClosedItsEvidenceAndRemovalAreNot (acceptance 5): connected, a venue with a ref -- a
// new name is ErrRMSOwned; the same name with new evidence is written, and the venue is removed (no /v1 writer has a
// removal). CONTROL: a venue with no ref is renamed.
func TestRMSOwnedDB_AVenuesNameIsClosedItsEvidenceAndRemovalAreNot(t *testing.T) {
	f := newStaffFixture(t)
	ctx := context.Background()
	venues, err := NewVenues(f.data, f.trail, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	f.rmsConnect(t, true)
	f.rmsVenueRef(t, f.otherVenue, "m1754-other")
	gps := &GPS{Lat: 35.918, Lng: 14.489}
	save := func(id uuid.UUID, name, wifi string) error {
		_, err := venues.SaveVenue(ctx, VenueCommand{TenantID: f.tenantID, VenueID: id, ActorID: f.actorID, Name: name, GPS: gps, WiFiSSID: wifi})
		return err
	}
	if err := save(f.otherVenue, "Sliema Renamed", ""); !errors.Is(err, ErrRMSOwned) {
		t.Errorf("a new name of a venue with a ref: %v, want ErrRMSOwned", err)
	}
	if err := save(f.otherVenue, "Sliema", "m1754-wifi"); err != nil {
		t.Errorf("the same name with new evidence: %v, want it written", err)
	}
	if err := save(f.locationID, "St Julians Renamed", ""); err != nil {
		t.Errorf("a new name of a venue with no ref: %v, want it written", err)
	}
	empty := uuid.New()
	f.rmsOwner(t, `INSERT INTO locations (id, tenant_id, name, external_ref) VALUES ($1, $2, 'M17-54 Empty', 'm1754-empty')`, empty, f.tenantID)
	if err := venues.DeleteVenue(ctx, DeleteCommand{TenantID: f.tenantID, ID: empty, ActorID: f.actorID}); err != nil {
		t.Errorf("the removal of a venue with a ref: %v, want it written", err)
	}
}

// TestRMSOwnedDB_AMarkCommittedAfterTheWriteLetsThatWriteThrough (acceptance 7, choice 6's named cost): the operator's
// mark is written in a transaction that is still open while the panel's write runs -- the write does not see it and is
// written; once the mark commits, the next write is refused.
func TestRMSOwnedDB_AMarkCommittedAfterTheWriteLetsThatWriteThrough(t *testing.T) {
	f := newStaffFixture(t)
	ctx := context.Background()
	f.rmsPersonRef(t, f.employeeID, "m1754-person")
	conn := f.moveOwnerConn(t)
	defer func() { _ = conn.Close(context.Background()) }()
	mark, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = mark.Rollback(context.Background()) }()
	if _, err := mark.Exec(ctx, `UPDATE tenants SET rms_connected_at = clock_timestamp() WHERE id = $1`, f.tenantID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.staff.UpdateEmployment(ctx, f.actor(), f.employeeID, rmsBase(), rmsHire("2026-01-05")); err != nil {
		t.Fatalf("the write beside an uncommitted mark: %v, want it written (the named race)", err)
	}
	if err := mark.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := f.staff.UpdateEmployment(ctx, f.actor(), f.employeeID, rmsHire("2026-01-05"), rmsHire("2026-02-02")); !errors.Is(err, ErrRMSOwned) {
		t.Errorf("the next write after the mark commits: %v, want ErrRMSOwned", err)
	}
	if got := f.rmsHireDate(t, f.employeeID); got != "2026-01-05" {
		t.Errorf("the hire date is %q, want the first write's 2026-01-05", got)
	}
}

// TestRMSOwnedDB_TheGoWallsRefuseWithTheBeltOff (choice 4: two walls, each enough alone): in one owner transaction that
// is rolled back, 00179's employees trigger is disabled and the transaction becomes tappa_app with a panel actor -- the
// premise is measured: the app's own write of a closed field on a connected row with a ref goes through. In that
// transaction the Go walls still refuse alone: refuseRMSOwned on the person's ref and refuseRMSMove to the other venue
// with a ref are ErrRMSOwned with no database error in the chain. CONTROL: a row with no ref and a move to the person's
// own venue pass. The rollback puts the trigger back.
func TestRMSOwnedDB_TheGoWallsRefuseWithTheBeltOff(t *testing.T) {
	f := newStaffFixture(t)
	ctx := context.Background()
	f.rmsConnect(t, true)
	f.rmsPersonRef(t, f.employeeID, "m1754-person")
	f.rmsVenueRef(t, f.otherVenue, "m1754-other")
	conn := f.moveOwnerConn(t)
	defer func() { _ = conn.Close(context.Background()) }()
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	for _, s := range []string{
		`SET LOCAL lock_timeout = '10s'`,
		`ALTER TABLE employees DISABLE TRIGGER employees_connected_system_fields`,
	} {
		if _, err := tx.Exec(ctx, s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	if _, err := tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true), set_config('tappa.admin_actor', $2, true)`,
		f.tenantID.String(), f.actorID.String()); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `SET LOCAL SESSION AUTHORIZATION tappa_app`); err != nil {
		t.Fatalf("become tappa_app: %v", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE employees SET hire_date = '2026-01-05' WHERE tenant_id = $1 AND id = $2`, f.tenantID, f.employeeID); err != nil {
		t.Fatalf("PREMISE: with the belt off the app writes the closed field: %v", err)
	}
	q := store.New(tx)
	var pg *pgconn.PgError
	ref := "m1754-person"
	if err := refuseRMSOwned(ctx, q, f.tenantID, &ref); !errors.Is(err, ErrRMSOwned) || errors.As(err, &pg) {
		t.Errorf("refuseRMSOwned with the belt off: %v, want ErrRMSOwned and no database error", err)
	}
	move := MoveCommand{TenantID: f.tenantID, EmployeeID: f.employeeID, ActorID: f.actorID, LocationID: f.otherVenue}
	if err := refuseRMSMove(ctx, q, move); !errors.Is(err, ErrRMSOwned) || errors.As(err, &pg) {
		t.Errorf("refuseRMSMove with the belt off: %v, want ErrRMSOwned and no database error", err)
	}
	if err := refuseRMSOwned(ctx, q, f.tenantID, nil); err != nil {
		t.Errorf("CONTROL: a row with no ref: %v, want nil", err)
	}
	move.LocationID = f.locationID
	if err := refuseRMSMove(ctx, q, move); err != nil {
		t.Errorf("CONTROL: a move to the person's own venue: %v, want nil", err)
	}
}

// TestRMSOwnedDB_ALinkedManagerOnTheirOwnRowWithARefMeetsTheConnectedSystemFirst (choice 8's order): a manager linked
// to their own row, which has a ref on a connected business -- their hire date and their pay type are ErrRMSOwned, not
// ErrOwnCardField: the connected system's refusal is the row's fact and comes first. CONTROL: with the mark cleared the
// same hire date is the own-card refusal.
func TestRMSOwnedDB_ALinkedManagerOnTheirOwnRowWithARefMeetsTheConnectedSystemFirst(t *testing.T) {
	f := newStaffFixture(t)
	ctx := context.Background()
	manager := ownCardManager(t, f, f.tenantID, f.employeeID)
	f.rmsConnect(t, true)
	f.rmsPersonRef(t, f.employeeID, "m1754-person")
	mine := newTestCardActor(f.tenantID, manager)
	if _, err := f.staff.UpdateEmployment(ctx, mine, f.employeeID, rmsBase(), rmsHire("2026-01-05")); !errors.Is(err, ErrRMSOwned) || errors.Is(err, ErrOwnCardField) {
		t.Errorf("the linked manager's own hire date on a connected row with a ref: %v, want ErrRMSOwned alone", err)
	}
	if _, err := f.staff.SetPayType(ctx, mine, f.employeeID, PayMonthly, time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC)); !errors.Is(err, ErrRMSOwned) || errors.Is(err, ErrOwnCardField) {
		t.Errorf("the linked manager's own pay type on a connected row with a ref: %v, want ErrRMSOwned alone", err)
	}
	f.rmsConnect(t, false)
	if _, err := f.staff.UpdateEmployment(ctx, mine, f.employeeID, rmsBase(), rmsHire("2026-01-05")); !errors.Is(err, ErrOwnCardField) {
		t.Errorf("CONTROL: the mark cleared, the own-card rule: %v, want ErrOwnCardField", err)
	}
}
