package ledger

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/domain/worklock"
	"github.com/atknatk/tappa/internal/permission"
)

// weekLocked is the queues' "Week locked" badge (M17-47q choice 2): of ids (the page's records, or the claims'
// anchors), the ones whose own unit-week is locked (worklock.LockedRecords), read in a SAVEPOINT on the queue's own
// transaction -- decidedToday's shape: the badge rides on the records' snapshot, and a failed read costs the badge,
// never the queue. Then every record is drawn with its buttons and the decision's gate decides: the rule is that a
// decidable record is never hidden, and a press the lock refuses gets the screen's own answer.
func (r *Reader) weekLocked(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, view permission.View, ids []uuid.UUID) map[uuid.UUID]bool {
	if len(ids) == 0 {
		return nil
	}
	var locked map[uuid.UUID]bool
	if err := inSavepointTx(ctx, tx, func(sp pgx.Tx) error {
		got, err := worklock.LockedRecords(ctx, sp, tenantID, view, ids)
		locked = got
		return err
	}); err != nil {
		r.log.Error("ledger: could not read which records' weeks are locked; the queue draws every decision",
			"err", err, "tenant_id", tenantID)
		return nil
	}
	return locked
}
