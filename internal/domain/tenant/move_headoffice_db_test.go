package tenant

// move_headoffice_db_test.go -- M17-37 gate 11 (M17-31's named choice, defence in depth): Staff.Move asks the matrix
// inside its own transaction whether the actor is the owner or head office. The panel's route (scopeHeadOffice)
// refuses a branch manager first; this pins the second wall the route does not replace.

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/test/dbenv"
	"github.com/atknatk/tappa/test/fixtures"
)

// moveManager writes an active manager login of the fixture's business in mode (as the owner role: the scope mode is
// not tappa_app's to write) and returns its id. venues are the branch manager's scope rows, in its current generation.
func (f *staffFixture) moveManager(t *testing.T, mode string, venues ...uuid.UUID) uuid.UUID {
	t.Helper()
	conn := f.moveOwnerConn(t)
	defer func() { _ = conn.Close(context.Background()) }()
	id := uuid.New()
	if _, err := conn.Exec(context.Background(),
		`INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role, status, scope_mode)
		 VALUES ($1, $2, 'move-manager', $3, $4, 'manager', 'active', $5)`,
		id, f.tenantID, "move-manager-"+id.String()+"@iso.example", fixtures.UnusablePasswordHash, mode); err != nil {
		t.Fatalf("a %s manager: %v", mode, err)
	}
	if len(venues) == 0 {
		return id
	}
	// The fixture's owner is the transaction's actor, as adminauth.Scopes.Set names it (00126 refuses a scope row whose
	// writer is not the marked owner) -- the _test.go exception of redline R5d.
	err := f.data.WithTenant(context.Background(), f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		if _, e := tx.Exec(ctx, `SELECT set_config('tappa.admin_actor', $1, true)`, f.actorID.String()); e != nil {
			return e
		}
		for _, v := range venues {
			if _, e := db.InsertAdminScopeRow(ctx, tx, f.tenantID, f.actorID, id, v); e != nil {
				return e
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("the branch manager's scope rows: %v", err)
	}
	return id
}

func (f *staffFixture) moveOwnerConn(t *testing.T) *pgx.Conn {
	t.Helper()
	dsn := os.Getenv("DATABASE_MIGRATE_URL")
	if dsn == "" {
		dbenv.Skip(t, "DATABASE_MIGRATE_URL not set; the branch manager is written as the owner role")
	}
	conn, err := pgx.Connect(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	return conn
}

// placement is the fixture person's profile venue and department, read as the owner role.
func (f *staffFixture) placement(t *testing.T) (venue uuid.UUID, dept *uuid.UUID) {
	t.Helper()
	conn := f.moveOwnerConn(t)
	defer func() { _ = conn.Close(context.Background()) }()
	if err := conn.QueryRow(context.Background(),
		`SELECT location_id, department_id FROM employees WHERE tenant_id = $1 AND id = $2`,
		f.tenantID, f.employeeID).Scan(&venue, &dept); err != nil {
		t.Fatal(err)
	}
	return venue, dept
}

// movedRows is the fixture person's move trail and dated unit rows: what a refused move must not add to.
func (f *staffFixture) movedRows(t *testing.T) (trail, units int) {
	t.Helper()
	err := f.data.WithTenant(context.Background(), f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND action = $2 AND target = $3`,
			f.tenantID, ActionEmployeeMoved, f.employeeID.String()).Scan(&trail); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `SELECT count(*) FROM employee_unit_assignments WHERE tenant_id = $1 AND employee_id = $2`,
			f.tenantID, f.employeeID).Scan(&units)
	})
	if err != nil {
		t.Fatal(err)
	}
	return trail, units
}

// TestStaffMove_ABranchManagerIsRefusedInTheDomain: a branch manager's move is ErrHeadOfficeOnly and writes nothing
// (no move trail row, no unit row, the profile placement as it was) -- with an empty scope and with a scope that holds
// both venues. The refusal comes before the person is read: an unknown person and the person's own placement (which
// would otherwise answer ErrUnknownEmployee and a no-op), and a linked branch manager's own row (ErrOwnLinkedRow
// otherwise), are the same ErrHeadOfficeOnly. CONTROL: a head-office
// manager's identical move is written -- the refusal is the mode's, not the command's.
func TestStaffMove_ABranchManagerIsRefusedInTheDomain(t *testing.T) {
	f := newStaffFixture(t)
	empty := f.moveManager(t, "locations")
	covering := f.moveManager(t, "locations", f.locationID, f.otherVenue)
	head := f.moveManager(t, "all")
	venue, dept := f.placement(t)
	move := func(actor, person, to uuid.UUID, toDept *uuid.UUID) error {
		_, err := f.staff.Move(context.Background(), MoveCommand{
			TenantID: f.tenantID, EmployeeID: person, ActorID: actor,
			Actor: newTestCardActor(f.tenantID, actor), LocationID: to, DepartmentID: toDept,
		})
		return err
	}
	trail, units := f.movedRows(t)

	for _, branch := range []struct {
		name string
		id   uuid.UUID
	}{{"empty scope", empty}, {"scope holding both venues", covering}} {
		for _, c := range []struct {
			name   string
			person uuid.UUID
			to     uuid.UUID
			toDept *uuid.UUID
		}{
			{"a move to the other venue", f.employeeID, f.otherVenue, nil},
			{"an unknown person", uuid.New(), f.otherVenue, nil},
			{"the person's own placement", f.employeeID, venue, dept},
		} {
			if err := move(branch.id, c.person, c.to, c.toDept); !errors.Is(err, ErrHeadOfficeOnly) {
				t.Errorf("%s, %s: %v, want ErrHeadOfficeOnly", branch.name, c.name, err)
			}
		}
	}
	// A branch manager linked to a row of their own (ADR 0037): the head-office refusal comes before
	// refuseOwnLinkedRow, so their own row's move is ErrHeadOfficeOnly, not ErrOwnLinkedRow.
	own := f.newEmployee(t)
	if err := f.data.WithTenant(context.Background(), f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		if e := f.actor().Mark(ctx, tx); e != nil {
			return e
		}
		_, e := tx.Exec(ctx, `UPDATE employees SET admin_user_id = $2 WHERE tenant_id = $3 AND id = $1`, own, covering, f.tenantID)
		return e
	}); err != nil {
		t.Fatalf("the branch manager's link: %v", err)
	}
	if err := move(covering, own, f.otherVenue, nil); !errors.Is(err, ErrHeadOfficeOnly) || errors.Is(err, ErrOwnLinkedRow) {
		t.Errorf("the linked branch manager's own row: %v, want ErrHeadOfficeOnly", err)
	}
	if gotTrail, gotUnits := f.movedRows(t); gotTrail != trail || gotUnits != units {
		t.Errorf("the refused moves wrote %d trail and %d unit rows, want none", gotTrail-trail, gotUnits-units)
	}
	if v, d := f.placement(t); v != venue || !sameDepartment(d, dept) {
		t.Errorf("the refused moves changed the placement to %v/%v", v, d)
	}

	if err := move(head, f.employeeID, f.otherVenue, nil); err != nil {
		t.Fatalf("CONTROL: head office's move: %v", err)
	}
	if gotTrail, _ := f.movedRows(t); gotTrail != trail+1 {
		t.Errorf("CONTROL: head office's move wrote %d trail rows, want 1", gotTrail-trail)
	}
	if v, _ := f.placement(t); v != f.otherVenue {
		t.Errorf("CONTROL: head office's move left the placement at %v", v)
	}
}
