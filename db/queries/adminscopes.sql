-- adminscopes.sql -- a panel manager's location scope (M17-03, ADR 0052 Ç1; migration 00122): the ONE
-- reader of admin_user_scopes.
--
-- 🔴 THE ONLY sqlc STATEMENT THAT NAMES THE SCOPE TABLE, AND IT COUNTS ONLY THE CURRENT GENERATION.
-- A scope row counts while its scope_gen equals its manager's (admin_users.scope_gen): the trigger of
-- 00122 moves the manager's generation when a refused manager is revived and when head office is made a
-- branch manager, so the rows of an earlier period never come back. The three writes (the mode, a row,
-- the rows' removal) are raw SQL in internal/db/adminscope.go -- each carries the owners' predicate,
-- resolve_admin_owners_by_tenant, which no sqlc statement may name (cmd/tappa
-- TestResolverAccess_NoSqlcQueryNamesADefiner). internal/db TestAdminScope_EveryStatementNamingTheScopeIsListed
-- holds every statement naming the table or writing scope_mode to that closed list.
--
-- Nothing here names unlinked_at (R16: tappa_app cannot read it).

-- name: ReadAdminScope :one
-- One membership's mode and, when it is 'locations', the locations its current generation names (an
-- empty list is a branch manager with no scope: "nothing", fail-closed; an 'all' membership always
-- answers an empty list). pgx.ErrNoRows: no such membership in this business -- the caller treats that
-- as a failure, never as "everything". One row, so the per-request read is one QueryRow.
--
-- M17-04: and the membership's ROLE, from the same row of the same statement -- the matrix's actor (role x mode x
-- scope) is one snapshot, never a role read by one statement and a scope by another (READ COMMITTED takes a snapshot
-- per statement).
SELECT u.role,
       u.scope_mode,
       coalesce(array_agg(s.location_id ORDER BY s.location_id) FILTER (WHERE s.location_id IS NOT NULL),
                '{}')::uuid[] AS locations
FROM admin_users AS u
LEFT JOIN admin_user_scopes AS s
       ON s.tenant_id = u.tenant_id
      AND s.admin_user_id = u.id
      AND s.scope_gen = u.scope_gen
      AND u.scope_mode = 'locations'
WHERE u.tenant_id = @tenant_id
  AND u.id = @admin_user_id
GROUP BY u.id, u.role, u.scope_mode;
