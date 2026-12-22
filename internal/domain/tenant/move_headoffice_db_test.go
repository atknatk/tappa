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

	"github.com/atknatk/tappa/test/fixtures"
)

// moveManager writes an active manager login of the fixture's business in mode (as the owner role: the scope mode is
// not tappa_app's to write) and returns its id.
func (f *staffFixture) moveManager(t *testing.T, mode string) uuid.UUID {
	t.Helper()
	dsn := os.Getenv("DATABASE_MIGRATE_URL")
	if dsn == "" {
		t.Skip("DATABASE_MIGRATE_URL not set; the branch manager is written as the owner role")
	}
	conn, err := pgx.Connect(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	id := uuid.New()
	if _, err := conn.Exec(context.Background(),
		`INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role, status, scope_mode)
		 VALUES ($1, $2, 'move-manager', $3, $4, 'manager', 'active', $5)`,
		id, f.tenantID, "move-manager-"+id.String()+"@iso.example", fixtures.UnusablePasswordHash, mode); err != nil {
		t.Fatalf("a %s manager: %v", mode, err)
	}
	return id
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
// (no move trail row, no unit row, the placement unchanged). CONTROL: a head-office manager's identical move is
// written -- the refusal is the mode's, not the command's.
func TestStaffMove_ABranchManagerIsRefusedInTheDomain(t *testing.T) {
	f := newStaffFixture(t)
	branch := f.moveManager(t, "locations")
	head := f.moveManager(t, "all")
	move := func(actor uuid.UUID) error {
		_, err := f.staff.Move(context.Background(), MoveCommand{
			TenantID: f.tenantID, EmployeeID: f.employeeID, ActorID: actor,
			Actor: newTestCardActor(f.tenantID, actor), LocationID: f.otherVenue,
		})
		return err
	}
	trail, units := f.movedRows(t)

	if err := move(branch); !errors.Is(err, ErrHeadOfficeOnly) {
		t.Fatalf("the branch manager's move: %v, want ErrHeadOfficeOnly", err)
	}
	if gotTrail, gotUnits := f.movedRows(t); gotTrail != trail || gotUnits != units {
		t.Errorf("the refused move wrote %d trail and %d unit rows, want none", gotTrail-trail, gotUnits-units)
	}

	if err := move(head); err != nil {
		t.Fatalf("CONTROL: head office's move: %v", err)
	}
	if gotTrail, _ := f.movedRows(t); gotTrail != trail+1 {
		t.Errorf("CONTROL: head office's move wrote %d trail rows, want 1", gotTrail-trail)
	}
}
