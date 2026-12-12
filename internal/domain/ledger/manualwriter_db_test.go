package ledger

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/db"
)

// manualWriter is an active owner of tenantID -- the writer a manual fixture row names: since migration 00133
// (M17-49) a manual record's entered_by must be an active login of its own business, or the row is refused
// (manual_record_writer). The oldest such owner, or one written in the business's context when it has none.
func manualWriter(t *testing.T, data *db.DB, tenantID uuid.UUID) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	err := data.WithTenant(context.Background(), tenantID, func(ctx context.Context, tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `SELECT id FROM admin_users WHERE tenant_id = $1 AND role = 'owner' AND status = 'active'
		                         ORDER BY created_at, id LIMIT 1`, tenantID).Scan(&id)
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		id = uuid.New()
		_, err = tx.Exec(ctx, `INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role) VALUES ($1, $2, 'Owner', $3, $4, 'owner')`,
			id, tenantID, "owner-"+id.String()[:12]+"@example.test", "$2a$12$"+strings.Repeat("h", 53))
		return err
	})
	if err != nil {
		t.Fatalf("a manual record's writer: %v", err)
	}
	return id
}

// writerFor is manualWriter for a manual row and NULL for every other channel.
func writerFor(t *testing.T, data *db.DB, tenantID uuid.UUID, channel string) any {
	t.Helper()
	if channel != "manual" {
		return nil
	}
	return manualWriter(t, data, tenantID)
}
