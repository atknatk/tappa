-- adminpreferences.sql -- a panel member's own preferences (M17-10, ADR 0052; migration 00128): the unit a
-- grid shows, the columns it hides or shows, the branch a scoped panel opens on.
--
-- 🔴 A PREFERENCE IS NEVER A PERMISSION. These statements read and write ONE membership's choice; which units
-- that membership may read is the scope's (internal/permission over adminauth.ReadScope), decided again on
-- every request. The Go reader (internal/adminauth, preferences.go) offers a stored unit only while the matrix
-- lets the membership read it today and falls back otherwise -- nothing here filters by scope, and nothing
-- here needs to: the value read is a suggestion the reader checks, never a filter a page applies.
--
-- THE MEMBERSHIP IS THE VERIFIED SESSION'S. Every statement names @tenant_id and @admin_user_id, and the Go
-- callers take both from adminauth.Actor -- which only Verify makes -- never from a request.
--
-- TENANT SCOPE (CLAUDE.md §4.5, belt + braces on RLS): every statement binds tenant_id to @tenant_id as a
-- top-level conjunct of its own WHERE (or as the VALUE an INSERT writes, and again in the upsert's DO UPDATE).

-- name: ReadAdminPreference :one
-- One membership's value for one key. pgx.ErrNoRows: nothing stored -- the reader's default, never an error
-- the page shows.
SELECT value
FROM admin_preferences
WHERE tenant_id = @tenant_id
  AND admin_user_id = @admin_user_id
  AND key = @key;

-- name: WriteAdminPreference :one
-- One membership's value for one key, in ONE statement: the first write inserts the row, a later one replaces
-- its value (tappa_app's only UPDATE privilege). updated_at is the database's (00128's trigger), returned so a
-- write that changed nothing is still seen to have happened. The DO UPDATE's WHERE repeats the membership: an
-- upsert touches only the caller's own row (the conflict key already says so; the belt says it out loud).
INSERT INTO admin_preferences (tenant_id, admin_user_id, key, value)
VALUES (@tenant_id, @admin_user_id, @key, @value)
ON CONFLICT (tenant_id, admin_user_id, key) DO UPDATE
SET value = EXCLUDED.value
WHERE admin_preferences.tenant_id = @tenant_id
  AND admin_preferences.admin_user_id = @admin_user_id
RETURNING updated_at;

-- name: ListPanelUnits :many
-- The business's units in the panel's ONE order (M17-08: a unit is a venue, or a department within it):
-- venues by name, then id -- the order of ListPanelLocations -- and under each venue the venue's own unit
-- first, then its departments by name, then id, GROUPED under their venue. (ListPanelDepartments sorts by venue
-- name, department name, id, with no venue id: for two venues of one name its departments interleave; here they
-- do not -- location_id is the tie-break before any department.) The preference reader's
-- "first unit" (head office's and the owner's default) is this list's first row, and a stored unit counts only
-- while it is one of these rows (a venue or a department deleted since is not).
--
-- ⚠️ IT IS NOT A SCOPED LIST. It names every unit of the business; the reader passes each row it uses through
-- the permission matrix before it offers it. A page that SHOWS units to a branch manager (M17-16's picker)
-- filters them by the scope (M17-04's rule: in the query, before any LIMIT) -- it does not render this list.
--
-- THE TWO BRANCHES ARE PARENTHESISED for the §4.5 belt (internal/adminauth query_test.go): its WHERE reader
-- ends a clause at its block's closing paren, and an unparenthesised first branch's WHERE ran on into the
-- UNION ALL and could not be read (measured). Each branch carries its own tenant_id = @tenant_id.
(SELECT l.id AS location_id, NULL::uuid AS department_id, l.name AS location_name, NULL::text AS department_name
   FROM locations AS l
  WHERE l.tenant_id = @tenant_id)
UNION ALL
(SELECT d.location_id, d.id, l.name, d.name
   FROM departments AS d
   JOIN locations AS l ON l.tenant_id = @tenant_id AND l.id = d.location_id
  WHERE d.tenant_id = @tenant_id)
ORDER BY location_name, location_id, department_name NULLS FIRST, department_id NULLS FIRST;
