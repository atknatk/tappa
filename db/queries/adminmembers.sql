-- adminmembers.sql -- the owner's side of a business's memberships (M14-16, ADR 0031 §5.12): the
-- people who run this business in the panel, disabling and enabling one, and moving a membership
-- between owner and manager (the two steps of an ownership transfer).
--
-- Every statement runs inside WithTenant and carries an explicit tenant_id filter (CLAUDE.md §4.5,
-- belt and braces). Nothing here names identity_id, linked_via, linked_at or unlinked_at (R16 --
-- tappa_app reads only the first, and only TouchAdminSession may select it): a membership is managed
-- per business (K-6), and no statement here reaches the person's identity or another business.
--
-- THE LAST-OWNER INVARIANT IS THE CALLER'S (internal/adminauth.Memberships), under the lock the first
-- statement below takes: every active owner row of the business, in id order, FOR NO KEY UPDATE --
-- the strength a login's identity_open_row_session takes on a row, so two membership changes of one
-- business serialise on the owners and a later one re-reads what an earlier one committed (READ
-- COMMITTED re-checks a locked row's WHERE against its newest version).

-- name: LockActiveAdminOwners :many
-- The business's active owners, locked in id order (one order for every caller: no lock cycle).
SELECT id
FROM admin_users
WHERE tenant_id = @tenant_id
  AND role = 'owner'
  AND status = 'active'
ORDER BY id
FOR NO KEY UPDATE;

-- name: LockAdminMember :one
-- One membership of this business, locked; no row: not a membership here.
SELECT id, role, status
FROM admin_users
WHERE tenant_id = @tenant_id
  AND id = @id
FOR NO KEY UPDATE;

-- name: ListAdminMembers :many
-- The owner's list: owners first, then by age. Bounded: a business's panel people are a handful.
SELECT id, full_name, email, role, status, created_at, last_login_at
FROM admin_users
WHERE tenant_id = @tenant_id
ORDER BY (role = 'owner') DESC, created_at, id
LIMIT 200;

-- name: SetAdminMemberStatus :one
-- active <-> disabled. No row when the membership is not here or already holds @status.
UPDATE admin_users
SET status = @status
WHERE tenant_id = @tenant_id
  AND id = @id
  AND status <> @status
RETURNING id;

-- name: SetAdminMemberRole :one
-- owner <-> manager, on an ACTIVE membership only. No row when it is not here, not active, or
-- already holds @role.
UPDATE admin_users
SET role = @role
WHERE tenant_id = @tenant_id
  AND id = @id
  AND status = 'active'
  AND role <> @role
RETURNING id;

-- name: ReadMembershipOnPerson :one
-- A decider's or a writer's membership of THIS business and whether a person is their own (M17-50, ADR
-- 0037 §4, ADR 0052 Ç2): the role and the status the domain's gates read (manual.VerdictFor, the claim's and
-- the review's gates), and own_record -- the person's employee row is linked to this
-- membership (employees.admin_user_id, 00129). No row: the id is no membership of this business, which the
-- caller refuses ("entered_by çözülmezse ret"). A person of another business, or none, is own_record false
-- (the LEFT JOIN carries the tenant), never a foreign read. The database re-reads all of it under the
-- person's FOR SHARE in its triggers (00133, 00134): this read names the refusal, the trigger is the belt.
SELECT a.role, a.status,
       coalesce(e.admin_user_id = a.id, false)::boolean AS own_record
FROM admin_users a
LEFT JOIN employees e
       ON e.tenant_id = @tenant_id
      AND e.id = sqlc.arg('employee_id')::uuid
WHERE a.tenant_id = @tenant_id
  AND a.id = sqlc.arg('admin_user_id')::uuid;

-- name: ListOtherActiveManagers :many
-- The ACTIVE managers of this business other than @admin_user_id, in id order: the candidates for "another
-- head-office manager" in ADR 0052 Ç2's narrow owner exception (the other half is the owners who can sign in,
-- internal/db.SignInOwners). Their mode is read through the one scope reader (adminauth.ReadScope ->
-- ReadAdminScope; internal/db TestAdminScope_EveryStatementNamingTheScopeIsListed), not here. unlinked_at is
-- not read (R16): a refused manager counts -- the named cost. A manager whose login is linked to the
-- record's person (@employee_id) is not one: they cannot decide that record (ADR 0037 §4), so they are no
-- approver of it (the card's correction of 2026-12-13; 00134's trigger reads the same).
SELECT a.id
FROM admin_users a
WHERE a.tenant_id = @tenant_id
  AND a.id <> sqlc.arg('admin_user_id')::uuid
  AND a.role = 'manager'
  AND a.status = 'active'
  AND NOT EXISTS (
      SELECT 1
      FROM employees e
      WHERE e.tenant_id = @tenant_id
        AND e.id = sqlc.arg('employee_id')::uuid
        AND e.admin_user_id = a.id
  )
ORDER BY a.id;
