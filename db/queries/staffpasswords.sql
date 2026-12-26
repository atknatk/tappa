-- staffpasswords.sql -- an employee's app password and the e-mailed link that sets it (M16-51, ADR 0051
-- §2.2, §2.3; migration 00182). Every statement runs inside WithTenant, under RLS, and names its tenant
-- explicitly too (§4.5, belt + braces). The cross-tenant half -- which businesses an address belongs to --
-- is 00182's resolver, called by hand from internal/db/staffpassword.go.
--
-- WHAT NEVER LEAVES A STATEMENT HERE: the token (only its HMAC goes in, and no statement returns it) and
-- the password (only its bcrypt digest goes in, and tappa_app cannot read it back).

-- name: LockTenantForStaffPasswordLimits :exec
-- SERIALISE ONE BUSINESS'S LINK REQUESTS (ADR 0051 §2.3.4): the business and person budgets and the
-- one-live-link rule are a read-then-decide (LockTenantForInviteLimits' reasoning, measured there), so
-- the lock is the FIRST statement of the transaction that re-reads the person, counts and mints. The key
-- is the tenant, namespaced apart from the invitation limits' lock: a link request and a panel
-- invitation of one business do not wait for each other. A hash collision serialises two unrelated
-- requests; it never mixes their data (every statement after it carries its own tenant predicate).
SELECT pg_advisory_xact_lock(hashtextextended('staff-password-limits:' || (sqlc.arg(tenant_id)::uuid)::text, 0));

-- name: GetStaffPasswordTarget :one
-- The resolver's row RE-READ in its own business, under the lock above: the resolver ran a moment
-- earlier and outside any transaction, so every one of its filters is asked again here -- the address
-- (citext, the column's own equality), the business not suspended and its switch on, the person's app
-- sign-in not revoked, active or invited with a live EMPLOYER invitation (Q59 (b)), and no active panel
-- administrator of this business holding the address. No row: something changed, and nothing is sent.
-- The address comes back in the spelling the business stored -- the one the link goes to.
SELECT e.id,
       e.email::text AS email,
       e.full_name,
       t.name AS business_name,
       t.vat_verified
FROM employees e
JOIN tenants t
  ON t.id = e.tenant_id
WHERE e.tenant_id = @tenant_id
  AND e.id = @employee_id
  AND e.email = @email::citext
  AND t.suspended_at IS NULL
  AND t.staff_password_signin
  AND e.app_signin_revoked_at IS NULL
  AND (e.status = 'active'
       OR (e.status = 'invited'
           AND EXISTS (SELECT 1
                         FROM employee_invites i
                        WHERE i.tenant_id = e.tenant_id
                          AND i.employee_id = e.id
                          AND i.origin = 'employer'
                          AND i.used_at IS NULL
                          AND i.cancelled_at IS NULL
                          AND i.expires_at > now())))
  AND NOT EXISTS (SELECT 1
                    FROM admin_users a
                   WHERE a.tenant_id = e.tenant_id
                     AND a.email = e.email
                     AND a.status = 'active');

-- name: HasLiveStaffPasswordLink :one
-- Whether the person holds a link that still works: then a request sends NOTHING (ADR 0051 §2.3,
-- [H51-d]) -- the link in their inbox is the answer, and a stranger asking again cannot replace it.
SELECT EXISTS (
    SELECT 1
    FROM employee_password_links
    WHERE tenant_id = @tenant_id
      AND employee_id = @employee_id
      AND used_at IS NULL
      AND revoked_at IS NULL
      AND expires_at > now()
)::boolean AS live;

-- name: CountStaffPasswordLinksForTenant :one
-- The business's link budget (ADR 0051 §2.5: 10 an hour, 30 a day), from the links themselves.
SELECT count(*) FILTER (WHERE created_at > now() - interval '1 hour')::int AS last_hour,
       count(*)::int AS last_day
FROM employee_password_links
WHERE tenant_id = @tenant_id
  AND created_at > now() - interval '1 day';

-- name: CountStaffPasswordLinksForEmployee :one
-- The person's link budget (ADR 0051 §2.5: 1 an hour, 3 a day).
SELECT count(*) FILTER (WHERE created_at > now() - interval '1 hour')::int AS last_hour,
       count(*)::int AS last_day
FROM employee_password_links
WHERE tenant_id = @tenant_id
  AND employee_id = @employee_id
  AND created_at > now() - interval '1 day';

-- name: RevokeExpiredStaffPasswordLinks :execrows
-- An expired link nobody spent or revoked still holds the one-live-link index (00182), so a mint first
-- revokes the person's expired live links, in its own transaction ([A3-N22], [H51-p]). A live one is not
-- touched: HasLiveStaffPasswordLink already stopped the request.
UPDATE employee_password_links
SET revoked_at = now()
WHERE tenant_id = @tenant_id
  AND employee_id = @employee_id
  AND used_at IS NULL
  AND revoked_at IS NULL
  AND expires_at <= now();

-- name: CreateStaffPasswordLink :one
-- Mints the link: the token's HMAC, the address it goes to (the employee's own, read here -- never the
-- request's spelling) and an expiry by the database's clock. ttl_seconds is the caller's (an hour);
-- 00182's CHECK refuses anything longer.
INSERT INTO employee_password_links (tenant_id, employee_id, token_hash, link_email, expires_at)
SELECT e.tenant_id, e.id, @token_hash, e.email, now() + make_interval(secs => @ttl_seconds::int)
FROM employees e
WHERE e.tenant_id = @tenant_id
  AND e.id = @employee_id
  AND e.email IS NOT NULL
RETURNING id, link_email::text AS link_email, expires_at;

-- name: WithdrawStaffPasswordLink :execrows
-- A minted link that could not be handed to its sender (the outbox full or closing, the relay refusing)
-- is DELETED, not revoked: a revoked row would still count against the business's and the person's link
-- budgets (CountStaffPasswordLinksFor*), and the person -- who received nothing -- could not ask again for
-- an hour. Deleting it gives both budgets back, so they may ask again at once. The link never left; the
-- trail keeps the attempt (staff.password_link.undelivered names the link's id). A link already spent is
-- never deleted here.
DELETE FROM employee_password_links
WHERE tenant_id = @tenant_id
  AND id = @id
  AND used_at IS NULL;

-- name: GetStaffPasswordLinkForUse :one
-- The page's POST: the link its token names, LOCKED, with the facts that decide whether it may set a
-- password. live and address_holds are computed here, by the database's clock and citext's equality:
-- the link must still work AND the address it went to must still be the employee's ([B2-H2]: an address
-- changed by any path kills the link). The digest of the token goes in; nothing secret comes out.
SELECT l.id,
       l.employee_id,
       (l.used_at IS NULL AND l.revoked_at IS NULL AND l.expires_at > now())::boolean AS live,
       (e.email IS NOT NULL AND e.email = l.link_email)::boolean AS address_holds,
       (e.status <> 'deactivated' AND e.app_signin_revoked_at IS NULL)::boolean AS person_allowed
FROM employee_password_links l
JOIN employees e
  ON e.tenant_id = l.tenant_id
 AND e.id = l.employee_id
WHERE l.tenant_id = @tenant_id
  AND l.token_hash = @token_hash
FOR UPDATE OF l;

-- name: UseStaffPasswordLink :one
-- Spends the link -- ONE statement whose WHERE carries the state test (§4.4's shape): two requests with
-- one token, one spends it.
UPDATE employee_password_links
SET used_at = now()
WHERE tenant_id = @tenant_id
  AND id = @id
  AND used_at IS NULL
  AND revoked_at IS NULL
  AND expires_at > now()
RETURNING employee_id;

-- name: RevokeOtherStaffPasswordLinks :execrows
-- With a password set, every other link of the person is dead.
UPDATE employee_password_links
SET revoked_at = now()
WHERE tenant_id = @tenant_id
  AND employee_id = @employee_id
  AND id <> @keep_id
  AND used_at IS NULL
  AND revoked_at IS NULL;

-- name: DeleteEmployeePasswordForUnarchive :execrows
-- Unarchiving a person (M17-07's tenant.Staff.Unarchive, M16-51's card: "M17-07'den devir") cuts their old
-- password in the same transaction as every other old bond: the person comes back through a new invitation,
-- and a password set before the archive must open nothing. tappa_app holds DELETE here (00182).
DELETE FROM employee_passwords
WHERE tenant_id = @tenant_id
  AND employee_id = @employee_id;

-- name: RevokeLiveStaffPasswordLinksForUnarchive :execrows
-- The same act's links: every link of the person that could still set a password is revoked (not deleted:
-- the row is the link's history and counts against the budgets, as RevokeOtherStaffPasswordLinks').
UPDATE employee_password_links
SET revoked_at = now()
WHERE tenant_id = @tenant_id
  AND employee_id = @employee_id
  AND used_at IS NULL
  AND revoked_at IS NULL
  AND expires_at > now();

-- name: UpdateEmployeePassword :execrows
-- A new password over an old one: the digest, the address it belongs to and the instant, together.
--
-- 🔴 THE ADDRESS IS THE LINK'S, NOT A FRESH READ OF employees.email ([B2-H2], the M16-51 security lens).
-- GetStaffPasswordLinkForUse locks only the link and checks link_email = employees.email; under READ
-- COMMITTED an address change committed between that statement and this one (the panel, /v1, an import)
-- would bind the password to the NEW address if this read employees.email again. Written from the link's
-- own link_email, such a race leaves a password bound to the OLD address -- one the sign-in's resolver no
-- longer matches (p.set_email = e.email): a dead password, the safe side.
UPDATE employee_passwords p
SET digest    = @digest,
    set_email = l.link_email,
    set_at    = now()
FROM employee_password_links l
WHERE p.tenant_id = @tenant_id
  AND p.employee_id = @employee_id
  AND l.tenant_id = p.tenant_id
  AND l.employee_id = p.employee_id
  AND l.id = @link_id;

-- name: InsertEmployeePassword :execrows
-- The first password. Run only when UpdateEmployeePassword changed nothing, under the business's lock
-- (LockTenantForInviteLimits), so two settings of one person cannot both insert. The address is the
-- link's link_email (UpdateEmployeePassword says why).
INSERT INTO employee_passwords (tenant_id, employee_id, digest, set_email)
SELECT l.tenant_id, l.employee_id, @digest, l.link_email
FROM employee_password_links l
WHERE l.tenant_id = @tenant_id
  AND l.employee_id = @employee_id
  AND l.id = @link_id;

-- name: GetStaffNoticeRecipient :one
-- Whom a person notice goes to, read when it is sent: the employee's address as stored ("": none any
-- more), their name and the business's name with its VIES verdict (ADR 0051 §2.3.6: a name is written
-- only for a verified business).
SELECT coalesce(e.email::text, '')::text AS email,
       e.full_name,
       t.name AS business_name,
       t.vat_verified
FROM employees e
JOIN tenants t
  ON t.id = e.tenant_id
WHERE e.tenant_id = @tenant_id
  AND e.id = @employee_id;
