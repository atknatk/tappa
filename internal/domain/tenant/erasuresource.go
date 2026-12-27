package tenant

// erasuresource.go -- the business eraser's source marker (Q13-S4; the user's decision U3, 2026-12-26: narrow and
// bound to the request; migration 00187, ADR 0037's "Q13-S4 notu").
//
// WHY. A linked employee row (employees.admin_user_id) is archived only by a verified panel actor, the /v1 write
// runner, or a migration: 00132's self-card belt and 00137's archive check refuse a write that names none of them.
// The business eraser has no actor. 00187 gives the two belts one more named system source, 'erasure', which they
// accept for ONE write -- the archive of a linked row (status into 'deactivated', with the termination date the
// archive stamps) -- and only while the row's own business has an APPROVED request that is neither completed nor
// cancelled. The belts check that request themselves; this setter does not ask them to trust it.
//
// WHAT THIS DOES. In the caller's transaction, one statement: the request is read in the transaction's tenant
// context (RLS, and the explicit tenant predicate beside it -- CLAUDE.md §4.5), locked FOR UPDATE (the operator's
// cancellation waits for the eraser's commit), and only if it is approved, not completed and not cancelled is the
// marker set, transaction-locally (the third argument the literal true: it ends with the transaction and never
// stays on a pooled connection). The lock is taken in a MATERIALIZED CTE so the marker is set only for a row that
// survived the lock's re-check: a cancellation committed while the lock was awaited drops the row and sets nothing.
//
// REDLINE R5d names this file as the source marker's second writer, beside internal/apikey/writes.go, in exactly
// this form and once. It takes a request id and nothing else: no tenant, no actor, no other source value.

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ErrNoOpenErasure: the request is not this business's, or not approved, or completed, or cancelled. Nothing was set.
var ErrNoOpenErasure = errors.New("tenant: no approved, open business deletion request")

// markErasureSourceSQL is the eraser's one statement (R5d's allowed form on its last line).
const markErasureSourceSQL = `WITH open_request AS MATERIALIZED (
    SELECT r.id
      FROM business_deletion_requests AS r
     WHERE r.id = $1
       AND r.tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid
       AND r.approved_at IS NOT NULL
       AND r.completed_at IS NULL
       AND r.cancelled_at IS NULL
       FOR UPDATE OF r)
SELECT set_config('tappa.admin_actor_source', 'erasure', true) FROM open_request`

// MarkErasureSource names the business eraser as the source of the rest of tx's writes, bound to the approved, open
// deletion request requestID of tx's tenant. tx must already carry the tenant context (internal/db's WithTenant).
func MarkErasureSource(ctx context.Context, tx pgx.Tx, requestID uuid.UUID) error {
	return markErasureSource(ctx, tx, markErasureSourceSQL, requestID)
}

// markErasureSource runs statement; only the race test hands it another (its FOR UPDATE taken out) to show its probe
// bites. Production has one caller and one statement.
func markErasureSource(ctx context.Context, tx pgx.Tx, statement string, requestID uuid.UUID) error {
	if requestID == uuid.Nil {
		return ErrNoOpenErasure
	}
	var set string
	err := tx.QueryRow(ctx, statement, requestID).Scan(&set)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNoOpenErasure
	}
	if err != nil {
		return fmt.Errorf("mark the erasure source: %w", err)
	}
	return nil
}
