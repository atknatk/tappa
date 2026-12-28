package checkin

import (
	"github.com/google/uuid"

	"github.com/atknatk/tappa/test/fixtures"
)

// manualWriter writes an active owner of tenant on the world's owner connection and returns its id -- the writer
// a manual fixture record names: since migration 00133 (M17-49) a manual record's entered_by must be an active
// login of its own business, or the row is refused (manual_record_writer). Before it any uuid passed.
func (w *holdingWorld) manualWriter(tenant uuid.UUID) uuid.UUID {
	w.t.Helper()
	id := uuid.New()
	if _, err := w.owner.Exec(w.ctx, `INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role)
	                                   VALUES ($1, $2, 'Manual Writer', $3, $4, 'owner')`,
		id, tenant, "writer-"+id.String()+"@example.test", fixtures.UnusablePasswordHash); err != nil {
		w.t.Fatalf("a manual record's writer: %v", err)
	}
	return id
}
