package fixtures

// scope.go — a branch manager's scope rows for DB tests (M17-04).
//
// Since 00136 a manager is born `locations` with no scope row: they see no branch. A test that means a branch
// manager who sees a branch gives them the rows here; a test that means head office writes scope_mode = 'all' in
// its own INSERT. The rows go through the same arm as the panel's (00126): an owner of the business who can sign
// in is the transaction's actor and the rows' writer -- the fixture never disables a trigger. The actor mark is the
// CALLER's: it is set in the caller's _test.go transaction (redline R5d -- product code and this package set it
// nowhere but internal/adminauth/actor.go).

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
)

// Execer is the one method GiveScope needs: a *pgx.Conn, a pgx.Tx or a pool.
type Execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// giveScopeSQL sets the tenant's context (transaction-local: the arm's owner resolver answers only there) and writes
// one row per location in the same statement.
const giveScopeSQL = `WITH ctx AS (SELECT set_config('app.tenant_id', $1::uuid::text, true) AS t)
INSERT INTO admin_user_scopes (tenant_id, admin_user_id, location_id, created_by)
SELECT $1::uuid, $2, l, $3::uuid FROM ctx, unnest($4::uuid[]) AS l`

// GiveScope gives manager (a `locations` manager of tenantID) the listed branches, written by owner (an active
// owner of tenantID). tx is a transaction allowed to write admin_user_scopes in tenantID (the owner connection's or
// tappa_app's) whose actor mark the caller has already set to owner.
func GiveScope(ctx context.Context, tx Execer, tenantID, manager, owner uuid.UUID, locations ...uuid.UUID) error {
	if len(locations) == 0 {
		return fmt.Errorf("fixtures: GiveScope with no location writes nothing; a scopeless manager is the default")
	}
	if _, err := tx.Exec(ctx, giveScopeSQL, tenantID, manager, owner, locations); err != nil {
		return fmt.Errorf("fixtures: give the manager a scope: %w", err)
	}
	return nil
}
