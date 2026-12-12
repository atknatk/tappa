package handler

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/test/fixtures"
)

// seedManualWriter writes an active owner with the given id into tenantID and returns the id -- the writer a
// manual fixture row names: since migration 00133 (M17-49) a manual record's entered_by must be an active login of
// its own business, or the row is refused (manual_record_writer). Before it any uuid passed ("entered_by is not a
// key"). It runs as tappa_app in the business's context (its INSERT on admin_users), under the panel's
// operator-tables lock like every admin_users write of this package (cmd/opadmin's
// TestTablesLock_AdminRowsAreWrittenUnderTheHolder).
func seedManualWriter(t *testing.T, data *db.DB, tenantID, id uuid.UUID) uuid.UUID {
	t.Helper()
	release := holdPanelTablesLock(t)
	defer release()
	if err := data.WithTenant(context.Background(), tenantID, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role)
		                        VALUES ($1, $2, 'Manual Writer', $3, $4, 'owner')`,
			id, tenantID, "writer-"+id.String()+"@example.test", fixtures.UnusablePasswordHash)
		return err
	}); err != nil {
		t.Fatalf("a manual record's writer: %v", err)
	}
	return id
}
