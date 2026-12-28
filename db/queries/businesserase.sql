-- businesserase.sql -- Q13-S5 / M16-61 (ADR 0051 §2.9.7-§2.9.9, K-A, K-D): the business eraser's own statements
-- (internal/domain/tenant/businesserase.go). Every one runs inside an eraser transaction of tappa_app in the deleted
-- business's own context (SET LOCAL app.tenant_id), after MarkErasureSource has locked the approved, open request
-- (erasuresource.go) -- and names its tenant_id explicitly beside RLS (CLAUDE.md §4.5's belt and braces). The rest
-- of the inventory is done by statements that already exist (DeactivateEmployee, cutOldBonds' four, the
-- anonymisation's personal row and password deletes, RevokeAdminSessionsForAdmin, RevokeAllAPIKeys,
-- DisconnectOAuthGrant, SetTenantStaffPasswordSignin) and by the two identity functions of 00186, which the eraser
-- calls by hand (a definer is never named here).
--
-- 🔴 NO STATEMENT HERE READS OR WRITES transactions, punch_events, site_punches, leave_records, leave_steps or tags
-- (CLAUDE.md §4.3, K-D; the plaque keys are never touched). NONE HANDS A PERSONAL VALUE BACK TO GO: the lists are ids
-- and a status, the readback is counts.

-- name: GetErasureRequester :one
-- The owner's membership that asked for the deletion (requested_by): the actor DisconnectOAuthGrant records for
-- every grant the erasure ends (ADR 0051 §2.9.9, B4-D11). The row stays -- anonymised, disabled -- so the grants'
-- revoked_by key holds.
SELECT r.requested_by
FROM business_deletion_requests r
WHERE r.tenant_id = @tenant_id
  AND r.id = @request_id;

-- name: ListAdminUsersToErase :many
-- The business's membership rows that do not hold the erasure's placeholders yet (the address
-- 'deleted-<id>@deleted.invalid' identity_erase_member writes, the placeholder name, status 'disabled'), by id -- the
-- order the erasure's one transaction erases them in. The readable identity lock order is not this statement's to read
-- (ADR 0031 §5.1, R16): two erasures sharing identities can deadlock, Postgres refuses one with 40P01, and the eraser
-- runs it again (bounded). row_limit is the member cap + 1: more rows than the cap and the erasure is refused before
-- its first write (each identity_erase_member is one bcrypt at cost 12 under the locks of the calls before it).
SELECT a.id
FROM admin_users a
WHERE a.tenant_id = @tenant_id
  AND ((a.email::text) IS DISTINCT FROM ('deleted-' || a.id::text || '@deleted.invalid')
       OR a.full_name IS DISTINCT FROM sqlc.arg(placeholder)::text
       OR a.status IS DISTINCT FROM 'disabled')
ORDER BY a.id
LIMIT sqlc.arg(row_limit)::int;

-- name: RenameErasedAdminUser :execrows
-- The membership row's name, AFTER identity_erase_member in the same transaction (ADR 0051 B6-M2: the other order
-- deadlocked on PG17 -- the definer has no full_name grant, tappa_app has). Exact: only a row identity_erase_member
-- has just erased (disabled, its placeholder address); the eraser requires one row and rolls back otherwise.
UPDATE admin_users
SET full_name = sqlc.arg(placeholder)::text
WHERE tenant_id = @tenant_id
  AND id = @id
  AND status = 'disabled'
  AND email::text = 'deleted-' || id::text || '@deleted.invalid';

-- name: ListEmployeesToErase :many
-- Every employee row of the business, any status, by id: the eraser archives the ones not archived yet and writes the
-- placeholders on all of them (a second run writes the same values).
SELECT e.id, e.status
FROM employees e
WHERE e.tenant_id = @tenant_id
ORDER BY e.id;

-- name: EraseEmployeeIdentifiers :execrows
-- The employee row's direct identifiers (ADR 0051 §2.9.9): full_name the placeholder (NOT NULL, 00003); first_name,
-- last_name, email, employee_code and role cleared (each CHECK holds only on a value, 00037); external_ref cleared, or
-- on a row with no home venue 'deleted-<id>' (00037's employees_home_or_external_ref; the shape regex holds; a
-- deactivated row is outside employees_tenant_external_ref_key). Only an ARCHIVED row: the eraser archives it first,
-- through DeactivateEmployee. anonymised_at (00181) is the transaction's now() unless the owner anonymised the person
-- before (the mark is written once, 00181's employees_keep_the_anonymised_mark): it keeps the row archived for good
-- (employees_anonymised_stays_archived). admin_user_id, the ADR 0037 link, STAYS -- 00135's owner arm refuses every
-- source, 'erasure' included, and the admin_users row is erased by identity_erase_member instead (00187's note).
UPDATE employees AS e
SET full_name     = sqlc.arg(placeholder)::text,
    first_name    = NULL,
    last_name     = NULL,
    email         = NULL,
    employee_code = NULL,
    role          = NULL,
    external_ref  = CASE WHEN e.location_id IS NULL THEN 'deleted-' || e.id::text END,
    anonymised_at = coalesce(e.anonymised_at, now())
WHERE e.tenant_id = @tenant_id
  AND e.id = @id
  AND e.status = 'deactivated';

-- name: CancelLivePasswordResetsForErasure :execrows
-- Every live panel password-reset link of the business (00006's password_resets, one per admin row): cancelled_at,
-- the one-way stamp of this table's discipline (used_at and cancelled_at both NULL in the WHERE; nothing deleted).
UPDATE password_resets
SET cancelled_at = now()
WHERE tenant_id = @tenant_id
  AND used_at IS NULL
  AND cancelled_at IS NULL;

-- name: WithdrawActivationRequestsForErasure :execrows
-- Every open approval request of the business (no decision, not withdrawn) is withdrawn -- whatever its invitation's
-- state: expired, the invitation used (activated by NFC), cancelled or expired. cutOldBonds withdraws only the requests
-- of the invitations it cancels; one left open would block the readback's activation_requests arm for good. 00115's
-- trigger stamps the withdrawal now() (allowed on an expired request); tappa_app has UPDATE (withdrawn_at).
UPDATE activation_requests AS r
SET withdrawn_at = now()
WHERE r.tenant_id = @tenant_id
  AND r.decision IS NULL
  AND r.withdrawn_at IS NULL;

-- name: ListLiveOAuthGrantsForErasure :many
-- The business's live connected-app grants, by id: each ends through DisconnectOAuthGrant (reason 'owner', the
-- requester as revoked_by), which every token of the grant stops resolving with.
SELECT g.id
FROM oauth_grants g
WHERE g.tenant_id = @tenant_id
  AND g.revoked_at IS NULL
ORDER BY g.id;

-- name: CloseWebhookEndpointsForErasure :execrows
-- The business's webhook endpoint switched off (ADR 0051 §2.9.9: the suspension does not stop deliveries). The row,
-- its address and its sealed key stay; nothing is delivered to an inactive endpoint.
UPDATE webhook_endpoints
SET active = false
WHERE tenant_id = @tenant_id
  AND active;

-- name: ReadErasureLeftovers :one
-- THE READBACK BEFORE completed_at (Q13-S5): in the erasure's own transaction, after every write, what of the business
-- still does NOT hold the erasure's state -- counts only, no value. The eraser completes the request only when every
-- count is 0 -- and CountAdminInvitesNotErased (admininvites.sql, the one file that names the panel invitations) is 0
-- too. Each arm is one table of ADR 0051 §2.9.9's inventory that the eraser clears for every row:
--   admin_users          a row without the placeholder address, the placeholder name or status 'disabled';
--   admin_sessions       a panel session not revoked;
--   password_resets      a live panel reset link;
--   employees            a row not archived, without the placeholder name, with an identifier, or without the mark;
--   personal_details     a K6 row holding any value (or the greeting flag off);
--   staff_passwords, staff_password_links  any row (they hold an address);
--   staff_sessions, app_devices  a live one;
--   staff_invites        a spendable invitation;
--   activation_requests  an open approval request (no decision, not withdrawn);
--   invite_requests      any queued request;
--   api_keys, oauth_grants  a live one;
--   webhook_endpoints    an active one;
--   staff_password_signin  the business's switch still on.
SELECT
    (SELECT count(*) FROM admin_users a
      WHERE a.tenant_id = @tenant_id
        AND ((a.email::text) IS DISTINCT FROM ('deleted-' || a.id::text || '@deleted.invalid')
             OR a.full_name IS DISTINCT FROM sqlc.arg(placeholder)::text
             OR a.status IS DISTINCT FROM 'disabled'))::bigint AS admin_users,
    (SELECT count(*) FROM admin_sessions s
      WHERE s.tenant_id = @tenant_id AND s.revoked_at IS NULL)::bigint AS admin_sessions,
    (SELECT count(*) FROM password_resets p
      WHERE p.tenant_id = @tenant_id AND p.used_at IS NULL AND p.cancelled_at IS NULL)::bigint AS password_resets,
    (SELECT count(*) FROM employees e
      WHERE e.tenant_id = @tenant_id
        AND (e.status <> 'deactivated'
             OR e.full_name <> sqlc.arg(placeholder)::text
             OR e.first_name IS NOT NULL OR e.last_name IS NOT NULL OR e.email IS NOT NULL
             OR e.employee_code IS NOT NULL OR e.role IS NOT NULL
             OR e.external_ref IS DISTINCT FROM (CASE WHEN e.location_id IS NULL THEN 'deleted-' || e.id::text END)
             OR e.anonymised_at IS NULL))::bigint AS employees,
    (SELECT count(*) FROM employee_personal_details d
      WHERE d.tenant_id = @tenant_id
        AND (d.nickname IS NOT NULL OR d.gender IS NOT NULL OR d.birth_date IS NOT NULL OR d.nationality IS NOT NULL
             OR d.id_card_number IS NOT NULL OR d.passport_number IS NOT NULL OR d.address IS NOT NULL
             OR d.phone_primary IS NOT NULL OR d.phone_secondary IS NOT NULL OR d.greeting_language IS NOT NULL
             OR NOT d.greetings_enabled))::bigint AS personal_details,
    (SELECT count(*) FROM employee_passwords w
      WHERE w.tenant_id = @tenant_id)::bigint AS staff_passwords,
    (SELECT count(*) FROM employee_password_links l
      WHERE l.tenant_id = @tenant_id)::bigint AS staff_password_links,
    (SELECT count(*) FROM sessions s
      WHERE s.tenant_id = @tenant_id AND s.revoked_at IS NULL)::bigint AS staff_sessions,
    (SELECT count(*) FROM app_devices v
      WHERE v.tenant_id = @tenant_id AND v.revoked_at IS NULL)::bigint AS app_devices,
    (SELECT count(*) FROM employee_invites n
      WHERE n.tenant_id = @tenant_id AND n.used_at IS NULL AND n.cancelled_at IS NULL
        AND now() < n.expires_at)::bigint AS staff_invites,
    (SELECT count(*) FROM activation_requests r
      WHERE r.tenant_id = @tenant_id AND r.decision IS NULL AND r.withdrawn_at IS NULL)::bigint AS activation_requests,
    (SELECT count(*) FROM invite_requests q
      WHERE q.tenant_id = @tenant_id)::bigint AS invite_requests,
    (SELECT count(*) FROM api_keys k
      WHERE k.tenant_id = @tenant_id AND k.revoked_at IS NULL)::bigint AS api_keys,
    (SELECT count(*) FROM oauth_grants g
      WHERE g.tenant_id = @tenant_id AND g.revoked_at IS NULL)::bigint AS oauth_grants,
    (SELECT count(*) FROM webhook_endpoints h
      WHERE h.tenant_id = @tenant_id AND h.active)::bigint AS webhook_endpoints,
    (SELECT count(*) FROM tenants t
      WHERE t.id = @tenant_id AND t.staff_password_signin)::bigint AS staff_password_signin;

-- name: CompleteBusinessDeletionRequest :execrows
-- THE LAST WRITE of the erasure (Q13-S5): completed_at, in the transaction that made the final state and read it back
-- (ReadErasureLeftovers, every count 0). Only an approved request that is neither completed nor cancelled -- 00185's
-- one-way trigger says the same, and the row is the transaction's own lock (MarkErasureSource's FOR UPDATE). After it
-- 00187's arm refuses the transaction's further archives, and the identity functions answer nothing (no approved,
-- open request any more).
UPDATE business_deletion_requests
SET completed_at = now()
WHERE tenant_id = @tenant_id
  AND id = @request_id
  AND approved_at IS NOT NULL
  AND completed_at IS NULL
  AND cancelled_at IS NULL;
