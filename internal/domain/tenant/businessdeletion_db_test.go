package tenant

// businessdeletion_db_test.go -- M16-55 against real Postgres (ADR 0051 §2.9.5): [H55-b] an owner's request
// writes one row and one trail row and revokes only the requester's sessions in this business; [H55-c] a
// second request while one is open writes nothing; [H55-i] a suspended business's owner may ask; the
// refusals (another owner's business, a manager, a mistyped name) write nothing.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/test/dbenv"
)

// bdOwnerConn is the owner role's connection: tappa_app cannot insert admin rows or panel sessions.
func bdOwnerConn(t *testing.T) *pgx.Conn {
	t.Helper()
	dsn := os.Getenv("DATABASE_MIGRATE_URL")
	if dsn == "" {
		dbenv.Skip(t, "DATABASE_MIGRATE_URL not set; the business deletion fixture inserts admin rows as the owner (real Postgres required)")
	}
	c, err := pgx.Connect(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close(context.Background()) })
	return c
}

type bdAdmins struct {
	owner, otherOwner, manager, ownerElsewhere uuid.UUID
}

func bdSeedAdmins(t *testing.T, c *pgx.Conn, f *staffFixture) bdAdmins {
	t.Helper()
	a := bdAdmins{owner: uuid.New(), otherOwner: uuid.New(), manager: uuid.New(), ownerElsewhere: uuid.New()}
	digest := "$2a$04$" + strings.Repeat("a", 53)
	for _, r := range []struct {
		id, tenant uuid.UUID
		role       string
	}{{a.owner, f.tenantID, "owner"}, {a.otherOwner, f.tenantID, "owner"}, {a.manager, f.tenantID, "manager"},
		{a.ownerElsewhere, f.foreignTenant, "owner"}} {
		if _, err := c.Exec(context.Background(), `INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role)
		                                            VALUES ($1, $2, 'Bd Person', $3, $4, $5)`,
			r.id, r.tenant, "bd-"+r.id.String()[:8]+"@example.test", digest, r.role); err != nil {
			t.Fatalf("seed an admin: %v", err)
		}
	}
	return a
}

func bdSeedPanelSession(t *testing.T, c *pgx.Conn, tenant, admin uuid.UUID) {
	t.Helper()
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Exec(context.Background(), `INSERT INTO admin_sessions (tenant_id, admin_user_id, token_hash) VALUES ($1, $2, $3)`,
		tenant, admin, hex.EncodeToString(b)); err != nil {
		t.Fatalf("seed a panel session: %v", err)
	}
}

func bdLivePanelSessions(t *testing.T, c *pgx.Conn, tenant, admin uuid.UUID) int {
	t.Helper()
	var n int
	if err := c.QueryRow(context.Background(), `SELECT count(*) FROM admin_sessions WHERE tenant_id = $1 AND admin_user_id = $2 AND revoked_at IS NULL`,
		tenant, admin).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func bdCount(t *testing.T, c *pgx.Conn, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := c.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return n
}

func newBusinessDeletionsFixture(t *testing.T) (*staffFixture, *pgx.Conn, *BusinessDeletions, bdAdmins) {
	t.Helper()
	f := newStaffFixture(t)
	c := bdOwnerConn(t)
	d, err := NewBusinessDeletions(f.data, f.trail, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	return f, c, d, bdSeedAdmins(t, c, f)
}

// TestBusinessDeletionDB_TheRequestRevokesOnlyTheRequestersSessionsHere [H55-b, H55-c].
func TestBusinessDeletionDB_TheRequestRevokesOnlyTheRequestersSessionsHere(t *testing.T) {
	f, c, d, a := newBusinessDeletionsFixture(t)
	for range 2 {
		bdSeedPanelSession(t, c, f.tenantID, a.owner)
	}
	bdSeedPanelSession(t, c, f.tenantID, a.otherOwner)
	bdSeedPanelSession(t, c, f.foreignTenant, a.ownerElsewhere)
	f.seedSessions(t, f.tenantID, f.employeeID, 2)
	f.addAppDevice(t, f.tenantID, f.employeeID)
	f.addAppDevice(t, f.foreignTenant, f.foreignEmployee)
	txBefore, billBefore := bdCount(t, c, `SELECT count(*) FROM transactions WHERE tenant_id = $1`, f.tenantID),
		bdCount(t, c, `SELECT count(*) FROM billing_periods WHERE tenant_id = $1`, f.tenantID)

	got, err := d.Request(context.Background(), BusinessDeletionAsk{TenantID: f.tenantID, AdminUserID: a.owner, TypedName: "  kebab factory ltd "})
	if err != nil {
		t.Fatalf("the request: %v", err)
	}
	if got.Repeat || got.RequestID == uuid.Nil || got.Sessions != 2 || got.TenantName != "Kebab Factory Ltd" {
		t.Fatalf("the request answered %+v, want a new request and 2 sessions revoked", got)
	}
	if n := bdCount(t, c, `SELECT count(*) FROM business_deletion_requests WHERE tenant_id = $1`, f.tenantID); n != 1 {
		t.Errorf("%d request row(s), want 1", n)
	}
	var confirmTo string
	if err := c.QueryRow(context.Background(), `SELECT confirm_to::text FROM business_deletion_requests WHERE id = $1`, got.RequestID).Scan(&confirmTo); err != nil {
		t.Fatal(err)
	}
	if confirmTo != "bd-"+a.owner.String()[:8]+"@example.test" {
		t.Errorf("confirm_to is not the requester's address")
	}
	if n := f.auditRows(t, f.tenantID, ActionTenantDeletionRequested, got.RequestID); n != 1 {
		t.Errorf("%d trail row(s), want 1", n)
	}
	if n := bdLivePanelSessions(t, c, f.tenantID, a.owner); n != 0 {
		t.Errorf("the requester keeps %d live session(s) in this business", n)
	}
	if n := bdLivePanelSessions(t, c, f.tenantID, a.otherOwner); n != 1 {
		t.Errorf("the other owner's session was revoked (%d live)", n)
	}
	if n := bdLivePanelSessions(t, c, f.foreignTenant, a.ownerElsewhere); n != 1 {
		t.Errorf("a session in another business was revoked (%d live)", n)
	}
	if n := f.liveSessions(t, f.tenantID, f.employeeID); n != 2 {
		t.Errorf("the staff's sessions were revoked (%d live, want 2)", n)
	}
	// [H55-b] "cihazları duruyor": the staff's app devices, here and in the requester's other business, stay.
	if n := f.liveAppDevices(t, f.tenantID, f.employeeID); n != 1 {
		t.Errorf("the staff's app device was revoked (%d live, want 1)", n)
	}
	if n := f.liveAppDevices(t, f.foreignTenant, f.foreignEmployee); n != 1 {
		t.Errorf("an app device in another business was revoked (%d live, want 1)", n)
	}
	if bdCount(t, c, `SELECT count(*) FROM transactions WHERE tenant_id = $1`, f.tenantID) != txBefore ||
		bdCount(t, c, `SELECT count(*) FROM billing_periods WHERE tenant_id = $1`, f.tenantID) != billBefore {
		t.Error("the request changed the transactions or the billing periods")
	}

	// [H55-c] A second request -- by the other owner -- while the first is open: nothing written, the same answer.
	bdSeedPanelSession(t, c, f.tenantID, a.otherOwner)
	again, err := d.Request(context.Background(), BusinessDeletionAsk{TenantID: f.tenantID, AdminUserID: a.otherOwner, TypedName: "Kebab Factory Ltd"})
	if err != nil || !again.Repeat || again.RequestID != uuid.Nil {
		t.Fatalf("a second request answered %+v %v, want a repeat", again, err)
	}
	if n := bdCount(t, c, `SELECT count(*) FROM business_deletion_requests WHERE tenant_id = $1`, f.tenantID); n != 1 {
		t.Errorf("a repeat wrote a request row (%d)", n)
	}
	if n := bdCount(t, c, `SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND action = $2`, f.tenantID, ActionTenantDeletionRequested); n != 1 {
		t.Errorf("a repeat wrote a trail row (%d)", n)
	}
	if n := bdLivePanelSessions(t, c, f.tenantID, a.otherOwner); n != 2 {
		t.Errorf("a repeat revoked sessions (%d live, want 2)", n)
	}
}

// TestBusinessDeletionDB_RefusalsWriteNothing: a manager, an owner of another business, a mistyped name.
func TestBusinessDeletionDB_RefusalsWriteNothing(t *testing.T) {
	f, c, d, a := newBusinessDeletionsFixture(t)
	for _, x := range []struct {
		what string
		ask  BusinessDeletionAsk
		want error
	}{
		{"a manager", BusinessDeletionAsk{TenantID: f.tenantID, AdminUserID: a.manager, TypedName: "Kebab Factory Ltd"}, ErrNotOwnerAnyMore},
		{"another business's owner", BusinessDeletionAsk{TenantID: f.tenantID, AdminUserID: a.ownerElsewhere, TypedName: "Kebab Factory Ltd"}, ErrNotOwnerAnyMore},
		{"a mistyped name", BusinessDeletionAsk{TenantID: f.tenantID, AdminUserID: a.owner, TypedName: "Kebab Factory"}, ErrBusinessNameMismatch},
		{"an empty name", BusinessDeletionAsk{TenantID: f.tenantID, AdminUserID: a.owner, TypedName: "  "}, ErrBusinessNameMismatch},
	} {
		if _, err := d.Request(context.Background(), x.ask); !errors.Is(err, x.want) {
			t.Errorf("%s: %v, want %v", x.what, err, x.want)
		}
	}
	if n := bdCount(t, c, `SELECT count(*) FROM business_deletion_requests WHERE tenant_id = $1`, f.tenantID); n != 0 {
		t.Errorf("a refusal wrote %d request row(s)", n)
	}
}

// TestBusinessDeletionDB_ASuspendedBusinessesOwnerMayAsk [H55-i].
func TestBusinessDeletionDB_ASuspendedBusinessesOwnerMayAsk(t *testing.T) {
	f, c, d, a := newBusinessDeletionsFixture(t)
	if _, err := c.Exec(context.Background(), `UPDATE tenants SET suspended_at = now(), suspension_reason = 'non_payment' WHERE id = $1`, f.tenantID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		// No committed suspension is left behind for another package's test to meet.
		_, _ = c.Exec(context.Background(), `UPDATE tenants SET suspended_at = NULL, suspension_reason = NULL WHERE id = $1`, f.tenantID)
	})
	got, err := d.Request(context.Background(), BusinessDeletionAsk{TenantID: f.tenantID, AdminUserID: a.owner, TypedName: "Kebab Factory Ltd"})
	if err != nil || got.Repeat {
		t.Fatalf("a suspended business's owner: %+v %v, want the request written", got, err)
	}
}
