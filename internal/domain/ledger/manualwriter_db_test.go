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
// (manual_record_writer). The business's DEDICATED fixture writer (named manualWriterName), written in the
// business's context on first use -- never "the oldest owner": that pick can be the owner a test then
// reviews the row with, which 00134's four eyes refuses (M17-50 fix round 1).
func manualWriter(t *testing.T, data *db.DB, tenantID uuid.UUID) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	err := data.WithTenant(context.Background(), tenantID, func(ctx context.Context, tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `SELECT id FROM admin_users WHERE tenant_id = $1 AND full_name = $2 AND role = 'owner' AND status = 'active'`,
			tenantID, manualWriterName).Scan(&id)
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		id = uuid.New()
		_, err = tx.Exec(ctx, `INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role) VALUES ($1, $2, $3, $4, $5, 'owner')`,
			id, tenantID, manualWriterName, "writer-"+id.String()[:12]+"@example.test", "$2a$12$"+strings.Repeat("h", 53))
		return err
	})
	if err != nil {
		t.Fatalf("a manual record's writer: %v", err)
	}
	return id
}

// manualWriterName names the dedicated fixture writer (manualWriter).
const manualWriterName = "M17-50 Manual Fixture Writer"

// writerFor is manualWriter for a manual row and NULL for every other channel.
func writerFor(t *testing.T, data *db.DB, tenantID uuid.UUID, channel string) any {
	t.Helper()
	if channel != "manual" {
		return nil
	}
	return manualWriter(t, data, tenantID)
}
