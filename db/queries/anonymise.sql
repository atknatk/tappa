-- anonymise.sql -- Q13 step S6: the owner's "anonymise this person" (internal/domain/tenant/anonymise.go). The step's
-- four statements run in ONE transaction by tenant.Staff.Anonymise, after the actor's mark and with the employee row
-- locked (refuseOwnLinkedRow's FOR NO KEY UPDATE), beside staffpasswords.sql's DeleteEmployeePasswordForUnarchive.
-- None of them reads or writes transactions, punch_events, site_punches, leave_records or leave_steps (CLAUDE.md
-- section 4.3; U4, U5): those keep employee_id. Two more statements are the confirmation page's reads
-- (GetTenantEverConnected, GetPersonAnonymiseCosts): EXISTS tests only, writing nothing; the last two are Q13 S7's
-- retention action and job (CountRetentionEligible, LockRetentionBatch -- see their block at the end), which read and
-- lock and write nothing themselves. The name is anonymised on the
-- employee row, which every screen of this business reads it from; it is NOT the only copy -- a holding peer's
-- site_punches keeps a snapshot (name, external_ref, employee_code; 00046) and punch_events keeps external_ref and
-- employee_code (00048), both append-only, and the confirmation page names them where they hold for the person.
--
-- 🔴 NO VALUE COMES BACK. The before-image each write needs (which fields held something, for the trail's list of
-- changed field NAMES -- ADR 0052 K6, CLAUDE.md section 7) is returned as booleans, computed in the statement. Go
-- never holds a personal value of the person it anonymises.
--
-- TENANT SCOPE (section 4.5, belt + braces): every statement carries the explicit tenant_id predicate beside RLS.

-- name: LockEmployeeForAnonymise :one
-- The person as the step judges them, under the transaction's row lock: the status (an archived person only), the
-- marker (a second press), and the name the owner typed to confirm -- compared in the statement, so the name does not
-- come back to Go either. The confirmation compares the trimmed text case-insensitively (lower() on both sides).
SELECT e.status,
       (e.anonymised_at IS NOT NULL)::boolean                                                  AS anonymised,
       (lower(btrim(e.full_name)) = lower(btrim(sqlc.arg(confirm_name)::text)))::boolean       AS name_matches
FROM employees e
WHERE e.tenant_id = @tenant_id
  AND e.id = @id
FOR NO KEY UPDATE;

-- name: AnonymiseEmployee :one
-- The employee row's direct identifiers, the link and the marker, on an archived row that is not anonymised yet: a
-- second run finds no row (the caller reads ErrAlreadyAnonymised from LockEmployeeForAnonymise before it gets here).
-- full_name takes the caller's fixed placeholder (NOT NULL, 00003). first_name, last_name, email, employee_code and role
-- are cleared (each CHECK holds only on a value, 00037). external_ref is cleared, or on a row with no home venue becomes
-- 'deleted-<id>' (00037's employees_home_or_external_ref; the shape regex holds; a deactivated row is outside
-- employees_tenant_external_ref_key). admin_user_id, the ADR 0037 link, is cleared: 00135's arm admits the change only
-- under an owner's mark, which the domain writes first, and 00132's trigger writes the link's own trail row; admin_users
-- is not touched (U2). anonymised_at is the transaction's now() (00181), and employees_anonymised_stays_archived keeps
-- the row deactivated. The booleans say which field held something before (the trail names them; it never carries a
-- value).
WITH old AS (
    SELECT o.id, o.full_name, o.first_name, o.last_name, o.email, o.employee_code, o.role, o.external_ref,
           o.admin_user_id
    FROM employees o
    WHERE o.tenant_id = @tenant_id
      AND o.id = @id
      AND o.status = 'deactivated'
      AND o.anonymised_at IS NULL
    FOR NO KEY UPDATE
)
UPDATE employees AS e
SET full_name     = sqlc.arg(placeholder)::text,
    first_name    = NULL,
    last_name     = NULL,
    email         = NULL,
    employee_code = NULL,
    role          = NULL,
    external_ref  = CASE WHEN e.location_id IS NULL THEN 'deleted-' || e.id::text END,
    admin_user_id = NULL,
    anonymised_at = now()
FROM old
WHERE e.tenant_id = @tenant_id
  AND e.id = old.id
RETURNING (old.full_name IS DISTINCT FROM e.full_name)::boolean       AS full_name_changed,
          (old.first_name IS NOT NULL)::boolean                       AS first_name_changed,
          (old.last_name IS NOT NULL)::boolean                        AS last_name_changed,
          (old.email IS NOT NULL)::boolean                            AS email_changed,
          (old.employee_code IS NOT NULL)::boolean                    AS employee_code_changed,
          (old.role IS NOT NULL)::boolean                             AS role_changed,
          (old.external_ref IS DISTINCT FROM e.external_ref)::boolean AS external_ref_changed,
          (old.admin_user_id IS NOT NULL)::boolean                    AS admin_user_id_changed;

-- name: AnonymiseEmployeePersonalDetails :one
-- The person's K6 row (00123): every personal field NULL and the greeting flag back to its default (true). The row is
-- kept -- tappa_app has no DELETE on the table, and its column-listed UPDATE (privcatalog) is all this needs. No row:
-- the person never had personal details (pgx.ErrNoRows -- nothing to clear). The booleans say which field held
-- something before.
WITH old AS (
    SELECT o.employee_id, o.nickname, o.gender, o.birth_date, o.nationality, o.id_card_number, o.passport_number,
           o.address, o.phone_primary, o.phone_secondary, o.greeting_language, o.greetings_enabled
    FROM employee_personal_details o
    WHERE o.tenant_id = @tenant_id
      AND o.employee_id = @employee_id
    FOR UPDATE
)
UPDATE employee_personal_details AS p
SET nickname          = NULL,
    gender            = NULL,
    birth_date        = NULL,
    nationality       = NULL,
    id_card_number    = NULL,
    passport_number   = NULL,
    address           = NULL,
    phone_primary     = NULL,
    phone_secondary   = NULL,
    greeting_language = NULL,
    greetings_enabled = DEFAULT
FROM old
WHERE p.tenant_id = @tenant_id
  AND p.employee_id = old.employee_id
RETURNING (old.nickname IS NOT NULL)::boolean          AS nickname_changed,
          (old.gender IS NOT NULL)::boolean            AS gender_changed,
          (old.birth_date IS NOT NULL)::boolean        AS birth_date_changed,
          (old.nationality IS NOT NULL)::boolean       AS nationality_changed,
          (old.id_card_number IS NOT NULL)::boolean    AS id_card_number_changed,
          (old.passport_number IS NOT NULL)::boolean   AS passport_number_changed,
          (old.address IS NOT NULL)::boolean           AS address_changed,
          (old.phone_primary IS NOT NULL)::boolean     AS phone_primary_changed,
          (old.phone_secondary IS NOT NULL)::boolean   AS phone_secondary_changed,
          (old.greeting_language IS NOT NULL)::boolean AS greeting_language_changed,
          (NOT old.greetings_enabled)::boolean         AS greetings_enabled_changed;

-- name: DeleteStaffPasswordLinksForAnonymise :execrows
-- Every app password link of the person, live, spent, revoked or expired: each row keeps the address it went to
-- (link_email, 00182), so revoking would leave the old address behind -- the approved text says the step removes the
-- email. Unarchive revokes instead (RevokeLiveStaffPasswordLinksForUnarchive) because its person comes back and the rows
-- are the budgets' history; an anonymised person never asks again (email is NULL, the row stays deactivated, 00181).
-- The business's link budget (CountStaffPasswordLinksFor*) gets these rows back: at most a few links of one person.
-- tappa_app holds DELETE here (00182).
DELETE FROM employee_password_links
WHERE tenant_id = @tenant_id
  AND employee_id = @employee_id;

-- name: GetTenantEverConnected :one
-- Whether this business has EVER had a connected system -- one half of the confirmation page's second conditional
-- sentence (GetPersonAnonymiseCosts below is the other). The set is closed and read in this one statement:
--   api_keys           any key ever created, revoked included (revocation is an UPDATE; tappa_app has no DELETE, 00051)
--   oauth_grants       any grant ever made, revoked included (the same; 00104)
--   webhook_endpoints  any endpoint ever set, active or not (00048; tappa_app has no DELETE)
--   tenants.rms_connected_at  the operator's connected-system mark (00166) as it is now -- op_set_rms_connected(off)
--                      NULLs it, so it alone does not say "ever";
--   audit_log 'tenant.rms_connected_set'  the business's own trail row of every mark the operator ever set (00166
--                      writes it with each accepted "on" that changed the row; tappa_app SELECTs audit_log and has no
--                      UPDATE or DELETE on it) -- the "ever" of the RMS mark after it was cleared.
-- Each is a way a person's external_ref, employee_code or name can have left the panel (/v1 reads, webhook bodies, the
-- RMS). "Ever" is the measure because what was sent stays sent. A business that does not exist (or RLS hides) answers
-- false: every arm is an EXISTS. §4.5: every arm carries the explicit tenant predicate beside RLS.
SELECT (EXISTS (SELECT 1 FROM api_keys k WHERE k.tenant_id = @tenant_id)
     OR EXISTS (SELECT 1 FROM oauth_grants g WHERE g.tenant_id = @tenant_id)
     OR EXISTS (SELECT 1 FROM webhook_endpoints w WHERE w.tenant_id = @tenant_id)
     OR EXISTS (SELECT 1 FROM tenants t WHERE t.id = @tenant_id AND t.rms_connected_at IS NOT NULL)
     OR EXISTS (SELECT 1 FROM audit_log a WHERE a.tenant_id = @tenant_id AND a.action = 'tenant.rms_connected_set'))::boolean AS connected;

-- name: GetPersonAnonymiseCosts :one
-- The two per-person facts behind the confirmation page's conditional sentences (security delta MEDIUM-1, MEDIUM-2),
-- read in the business's own context:
--   at_partner_sites  some record of this person is a holding tap at a partner's site (site_tenant_id set, 00043):
--                     the partner's site_punches projection (00046) keeps the name, and it stays after the membership
--                     ends -- so the measure is the person's own records, not today's membership;
--   in_feed           some event of this person's in the business's own punch feed carries their reference or staff
--                     code (punch_feed writes both on every ok tap, connected or not -- 00049); a key made later can
--                     page them out.
-- §4.5: both arms carry the explicit tenant predicate beside RLS. Neither reads an evidence or decision column.
SELECT EXISTS (SELECT 1 FROM transactions x
               WHERE x.tenant_id = @tenant_id AND x.employee_id = @employee_id::uuid AND x.site_tenant_id IS NOT NULL)::boolean AS at_partner_sites,
       EXISTS (SELECT 1 FROM punch_events f
               WHERE f.tenant_id = @tenant_id AND f.employee_id = @employee_id::uuid
                 AND (f.employee_ref IS NOT NULL OR f.employee_code IS NOT NULL))::boolean AS in_feed;

-- ------------------------------------------------------------------------------------------- Q13 S7 --
-- THE RETENTION ACTION (Q13 step S7, internal/domain/tenant/retention.go): the owner's "anonymise people past
-- retention" -- every archived person whose last working day is before the cutoff, in batches, each through
-- Staff.Anonymise's own write (AnonymiseEmployee, AnonymiseEmployeePersonalDetails, cutOldBonds and the person's trail
-- row). THE ELIGIBLE PERSON, one definition for the two statements below and for the dry run's left_people
-- (retention.sql's CountRetentionReach): status 'deactivated', not anonymised yet (00181), termination_date set and
-- before the cutoff. The cutoff is the caller's: the business's own date today (workweek.DateIn in tenants.timezone)
-- minus the period's days -- "termination_date + days < today" with no date arithmetic here. An UNDATED archive
-- (termination_date NULL, archived before 00137) is never eligible (U7): it is counted apart, for the page's sentence,
-- and is anonymised one by one from its card. Neither statement reads or writes a value of a person.
-- TENANT SCOPE (section 4.5): every arm carries the explicit tenant predicate beside RLS.

-- name: CountRetentionEligible :one
-- The retention page's figures, in the business's own context: how many people the period has reached (eligible),
-- how many archived people have no last working day and are left out (undated), how many of the eligible are linked to
-- a panel sign-in (linked: the automatic job leaves them for the owner's press, LockRetentionBatch's include_linked),
-- and the two set-wide facts behind the page's conditional costs -- GetPersonAnonymiseCosts' two arms over the eligible people (at_partner_sites: a record
-- of one of them is a holding tap at a partner's site; in_feed: an event of one of them in the business's own punch
-- feed carries a reference or a staff code). Reads only.
SELECT
    (SELECT count(*) FROM employees e
      WHERE e.tenant_id = @tenant_id AND e.status = 'deactivated' AND e.anonymised_at IS NULL
        AND e.termination_date IS NOT NULL AND e.termination_date < @cutoff::date)::bigint AS eligible,
    (SELECT count(*) FROM employees e
      WHERE e.tenant_id = @tenant_id AND e.status = 'deactivated' AND e.anonymised_at IS NULL
        AND e.termination_date IS NULL)::bigint AS undated,
    (SELECT count(*) FROM employees e
      WHERE e.tenant_id = @tenant_id AND e.status = 'deactivated' AND e.anonymised_at IS NULL
        AND e.termination_date IS NOT NULL AND e.termination_date < @cutoff::date
        AND e.admin_user_id IS NOT NULL)::bigint AS linked,
    EXISTS (SELECT 1 FROM transactions x
              JOIN employees e ON e.tenant_id = x.tenant_id AND e.id = x.employee_id
             WHERE x.tenant_id = @tenant_id AND x.site_tenant_id IS NOT NULL
               AND e.tenant_id = @tenant_id AND e.status = 'deactivated' AND e.anonymised_at IS NULL
               AND e.termination_date IS NOT NULL AND e.termination_date < @cutoff::date)::boolean AS at_partner_sites,
    EXISTS (SELECT 1 FROM punch_events f
              JOIN employees e ON e.tenant_id = f.tenant_id AND e.id = f.employee_id
             WHERE f.tenant_id = @tenant_id AND (f.employee_ref IS NOT NULL OR f.employee_code IS NOT NULL)
               AND e.tenant_id = @tenant_id AND e.status = 'deactivated' AND e.anonymised_at IS NULL
               AND e.termination_date IS NOT NULL AND e.termination_date < @cutoff::date)::boolean AS in_feed;

-- name: LockRetentionBatch :many
-- One batch of eligible people, locked FOR NO KEY UPDATE -- the lock refuseOwnLinkedRow and AnonymiseEmployee take on
-- each row anyway -- in id order (uuid byte order: two batches lock in one order and cannot close a cycle), at most
-- batch_size of them. SKIP LOCKED: a row another transaction holds (a second press, an unarchive in flight) is left
-- for the next batch, not waited on. include_linked false leaves out every row linked to a panel sign-in
-- (admin_user_id, ADR 0037): clearing a link needs an owner's mark (00135), so a writer without one never picks such a
-- row. The ids only; the domain re-reads nothing else of a person.
SELECT e.id
FROM employees e
WHERE e.tenant_id = @tenant_id
  AND e.status = 'deactivated'
  AND e.anonymised_at IS NULL
  AND e.termination_date IS NOT NULL
  AND e.termination_date < @cutoff::date
  AND (sqlc.arg(include_linked)::boolean OR e.admin_user_id IS NULL)
ORDER BY e.id
LIMIT sqlc.arg(batch_size)::int
FOR NO KEY UPDATE OF e SKIP LOCKED;
