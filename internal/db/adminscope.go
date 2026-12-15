package db

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// The three writes of a panel manager's location scope (M17-03, ADR 0052 Ç1; migration 00122): the
// mode (admin_users.scope_mode), a scope row, and the removal of a manager's scope rows. The one
// reader is sqlc's ReadAdminScope (db/queries/adminscopes.sql).
//
// WHY HAND-WRITTEN: each write carries its actor's authority in its OWN predicate, and that predicate
// is resolve_admin_owners_by_tenant (00081, tappa_resolver's, read-only) -- a sqlc statement may not
// name a resolve_* definer (cmd/tappa TestResolverAccess_NoSqlcQueryNamesADefiner), so the statements
// live here, beside SignInOwners, the other caller of the same function.
//
// 🔴 THE PREDICATE, THREE CONDITIONS, IN EVERY WRITE (the card; the SetOwnAdminPassword precedent):
//
//  1. the actor is an owner WHO CAN SIGN IN: actor ∈ resolve_admin_owners_by_tenant(tenant) -- never
//     `role = 'owner' AND status = 'active'`, which also counts an owner row the person REFUSED
//     (unlinked_at stamped, still active before contract B; backlog T171/T179). tappa_app cannot read
//     unlinked_at (ADR 0031 R16) and no statement here names it;
//  2. the target is not the actor;
//  3. the target is a manager (an owner is never scoped).
//
// A write that fails any of them changes nothing and answers pgx.ErrNoRows (the caller rolls the whole
// transaction back). The owners' set is read INSIDE the statement, so it is read after whatever the
// caller locked first: internal/adminauth takes the business's active owners' rows (FOR NO KEY
// UPDATE), then the target's, then writes -- an unlink or a relink updates the row, so on a locked
// owner row unlinked_at cannot change before the write commits.
//
// 🔴 ORDER INSIDE ONE TRANSACTION: THE MODE FIRST, THE ROWS AFTER. Moving a manager 'all' ->
// 'locations' starts a new scope generation (00122's trigger); a row takes the generation its manager
// has when it is written, and the reader counts only the current one. So a row written before the mode
// is a past generation and never counts -- and InsertAdminScopeRow refuses outright while the manager
// is 'all', so the wrong order fails loudly here instead of silently there.
//
// Every statement runs in the caller's tenant transaction (WithTenant) and names tenant_id (§4.5, belt
// and braces); the resolver itself answers only for the transaction's own tenant.

// Scope modes (admin_users.scope_mode; the CHECK of 00122 holds the pair).
const (
	ScopeModeAll       = "all"
	ScopeModeLocations = "locations"
)

// setAdminScopeModeSQL writes one manager's mode. scope_gen is the trigger's: 'all' -> 'locations'
// moves it, nothing else here does.
const setAdminScopeModeSQL = `UPDATE admin_users AS u
SET scope_mode = $4
WHERE u.tenant_id = $1
  AND u.id = $3
  AND u.id <> $2
  AND u.role = 'manager'
  AND u.scope_mode <> $4
  AND EXISTS (SELECT 1 FROM resolve_admin_owners_by_tenant($1) AS o WHERE o.admin_user_id = $2)
RETURNING u.scope_gen`

// insertAdminScopeRowSQL adds one location to one manager's scope, in the manager's current
// generation (the BEFORE INSERT trigger stamps it). The location is the business's (the composite key)
// and the manager must already be 'locations' (the order rule above).
const insertAdminScopeRowSQL = `INSERT INTO admin_user_scopes (tenant_id, admin_user_id, location_id, created_by)
SELECT u.tenant_id, u.id, l.id, $2
FROM admin_users AS u
JOIN locations AS l ON l.tenant_id = u.tenant_id AND l.id = $4
WHERE u.tenant_id = $1
  AND u.id = $3
  AND u.id <> $2
  AND u.role = 'manager'
  AND u.scope_mode = 'locations'
  AND EXISTS (SELECT 1 FROM resolve_admin_owners_by_tenant($1) AS o WHERE o.admin_user_id = $2)
RETURNING id`

// deleteAdminScopeRowsSQL removes EVERY scope row of one manager -- every generation, so a past one
// cannot hold a location's RESTRICT key -- under the same predicate. It narrows and never widens, but
// managing a scope is an owner's act (the matrix) and the database says so too. Zero rows deleted is
// not a refusal here (a manager with no row); the caller tells a refusal by DeleteAdminScopeRows'
// second result.
const deleteAdminScopeRowsSQL = `WITH target AS (
    SELECT u.id
    FROM admin_users AS u
    WHERE u.tenant_id = $1
      AND u.id = $3
      AND u.id <> $2
      AND u.role = 'manager'
      AND EXISTS (SELECT 1 FROM resolve_admin_owners_by_tenant($1) AS o WHERE o.admin_user_id = $2)
), gone AS (
    DELETE FROM admin_user_scopes AS s
    USING target
    WHERE s.tenant_id = $1
      AND s.admin_user_id = target.id
    RETURNING s.location_id
)
SELECT (SELECT count(*) FROM target) AS allowed, (SELECT count(*) FROM gone) AS deleted`

// deleteStaleAdminScopeRowsAtSQL removes the scope rows that name one venue and count for nobody -- an EARLIER
// generation's (ReadAdminScope reads the current generation alone), or any row of a manager now in 'all' (the reader
// joins rows only for 'locations', and 00122 bumps the generation when 'all' goes back to 'locations', so they never
// count again) -- rows which only hold the venue's RESTRICT key -- under
// the same predicate: the actor is an owner who can sign in, the rows are a manager's and not the actor's own. It
// narrows nothing anybody can see (M17-04: the venue removal's "a manager's scope still names this venue" was
// otherwise unanswerable when only an old generation named it -- the M17-03 hand-over). allowed is 0 when the actor
// is not such an owner; nothing is removed then.
const deleteStaleAdminScopeRowsAtSQL = `WITH owner AS (
    SELECT 1 FROM resolve_admin_owners_by_tenant($1) AS o WHERE o.admin_user_id = $2
), gone AS (
    DELETE FROM admin_user_scopes AS s
    USING admin_users AS u
    WHERE s.tenant_id = $1
      AND u.tenant_id = $1
      AND u.id = s.admin_user_id
      AND u.id <> $2
      AND u.role = 'manager'
      AND s.location_id = $3
      AND (s.scope_gen < u.scope_gen OR u.scope_mode = 'all')
      AND EXISTS (SELECT 1 FROM owner)
    RETURNING s.location_id
)
SELECT (SELECT count(*) FROM owner) AS allowed, (SELECT count(*) FROM gone) AS deleted`

// DeleteStaleAdminScopeRowsAt removes, on behalf of actor, the earlier-generation scope rows that name location and
// returns how many it removed. allowed is false when actor is not an owner who can sign in (nothing was removed).
func DeleteStaleAdminScopeRowsAt(ctx context.Context, q AdminScopeQuerier, tenantID, actorID, locationID uuid.UUID) (deleted int64, allowed bool, err error) {
	var n int64
	if err := q.QueryRow(ctx, deleteStaleAdminScopeRowsAtSQL, tenantID, actorID, locationID).Scan(&n, &deleted); err != nil {
		return 0, false, fmt.Errorf("db: delete stale admin scope rows: %w", err)
	}
	return deleted, n > 0, nil
}

// AdminScopeQuerier is the slice of a pgx transaction these writes need (pgx.Tx satisfies it).
type AdminScopeQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// SetAdminScopeMode writes mode on target's membership on behalf of actor and returns the
// membership's scope generation after the write. pgx.ErrNoRows: refused (the predicate) or the
// membership already holds mode.
func SetAdminScopeMode(ctx context.Context, q AdminScopeQuerier, tenantID, actorID, targetID uuid.UUID, mode string) (int64, error) {
	if mode != ScopeModeAll && mode != ScopeModeLocations {
		return 0, errors.New("db: set admin scope mode: unknown mode")
	}
	var gen int64
	if err := q.QueryRow(ctx, setAdminScopeModeSQL, tenantID, actorID, targetID, mode).Scan(&gen); err != nil {
		return 0, fmt.Errorf("db: set admin scope mode: %w", err)
	}
	return gen, nil
}

// InsertAdminScopeRow adds location to target's scope on behalf of actor and returns the row's id.
// pgx.ErrNoRows: refused (the predicate), the manager is not 'locations', or the location is not
// this business's.
func InsertAdminScopeRow(ctx context.Context, q AdminScopeQuerier, tenantID, actorID, targetID, locationID uuid.UUID) (uuid.UUID, error) {
	var id uuid.UUID
	if err := q.QueryRow(ctx, insertAdminScopeRowSQL, tenantID, actorID, targetID, locationID).Scan(&id); err != nil {
		return uuid.Nil, fmt.Errorf("db: insert admin scope row: %w", err)
	}
	return id, nil
}

// DeleteAdminScopeRows removes every scope row of target on behalf of actor and returns how many it
// removed. pgx.ErrNoRows: refused (the predicate) -- nothing was removed.
func DeleteAdminScopeRows(ctx context.Context, q AdminScopeQuerier, tenantID, actorID, targetID uuid.UUID) (int64, error) {
	var allowed, deleted int64
	if err := q.QueryRow(ctx, deleteAdminScopeRowsSQL, tenantID, actorID, targetID).Scan(&allowed, &deleted); err != nil {
		return 0, fmt.Errorf("db: delete admin scope rows: %w", err)
	}
	if allowed != 1 {
		return 0, fmt.Errorf("db: delete admin scope rows: %w", pgx.ErrNoRows)
	}
	return deleted, nil
}
