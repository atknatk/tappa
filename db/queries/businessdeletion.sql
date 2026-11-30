-- businessdeletion.sql -- an owner's request to delete their business (M16-55, migration 00121, ADR
-- 0051 §2.9.4-§2.9.5). Every statement runs inside the business's own context (SET LOCAL
-- app.tenant_id) AND names its tenant_id explicitly (CLAUDE.md §4.5's belt and braces). The operator's
-- half -- approval, cancellation, the list -- is op_* (operator.sql); the erasure is M16-61's.

-- name: GetBusinessDeletionOwner :one
-- The requesting owner in this business, re-read inside the request's transaction (the proof of
-- step 1 is up to ten minutes old): the row's role and status, the address the completion e-mail
-- will go to (confirm_to, §2.9.10), and the business's name (step 2's typed name) and VIES verdict
-- (the notices print names only for a verified business). FOR SHARE: a disable or a role change
-- committing meanwhile waits for this request, or this request reads it.
SELECT a.role,
       a.status,
       a.email,
       t.name AS tenant_name,
       t.vat_verified,
       t.timezone
FROM admin_users a
JOIN tenants t ON t.id = a.tenant_id
WHERE a.id = @admin_user_id
  AND a.tenant_id = @tenant_id
  AND t.id = @tenant_id
FOR SHARE OF a;

-- name: InsertBusinessDeletionRequest :one
-- One OPEN request per business (business_deletion_requests_one_open_key): while one is open this
-- inserts nothing and returns no row (pgx.ErrNoRows -- the repeat: no write, no notice, the same
-- answer). requested_at is the trigger's (now()), the stamps are born NULL.
INSERT INTO business_deletion_requests (tenant_id, requested_by, confirm_to)
VALUES (@tenant_id, @requested_by, @confirm_to)
ON CONFLICT (tenant_id) WHERE completed_at IS NULL AND cancelled_at IS NULL DO NOTHING
RETURNING id, requested_at;

-- name: GetAdminNoticeRecipient :one
-- A person notice addressed to an ADMINISTRATOR of the business (internal/handler's personNotices, the
-- business deletion receipt -- M16-55): the address the business stores for the row now, the business's
-- name and VIES verdict (names are printed only for a verified business) and its zone (the day). Read by
-- the notice's job when it runs, never carried by the request.
SELECT a.email,
       t.name AS business_name,
       t.vat_verified,
       t.timezone
FROM admin_users a
JOIN tenants t ON t.id = a.tenant_id
WHERE a.id = @admin_user_id
  AND a.tenant_id = @tenant_id
  AND t.id = @tenant_id;
