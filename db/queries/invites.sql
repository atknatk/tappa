-- invites.sql -- the TENANT-SCOPED half of activation (M5-02): issuing an invite,
-- consuming it exactly once, and flipping the employee to 'active'.
--
-- Every query below is TENANT-SCOPED: each one names tenant_id explicitly
-- (CLAUDE.md section 4.5, belt + braces on top of RLS) and each is meant to run
-- inside db.(*DB).WithTenant, i.e. with app.tenant_id established. Precisely: the
-- three that READ or MUTATE existing rows carry tenant_id as a WHERE predicate;
-- CreateInvite is an INSERT, so it carries tenant_id as a VALUE instead -- there
-- is no row to filter yet, and the RLS WITH CHECK is what refuses a value that
-- disagrees with the context (the composite FK refuses a foreign employee on top).
-- The belt is the same in both shapes; only the syntax differs.
--
-- There is exactly ONE invite lookup in the codebase that carries no tenant scope
-- at all -- the context-less resolution path GetInviteByCodeHash
-- (db/queries/resolve.sql, ADR 0002 madde 7) -- because there the tenant is the
-- RESULT of the lookup, not an input. It is deliberately NOT duplicated here.
--
-- KIRMIZI CIZGI (section 4.7): the raw invite CODE appears nowhere in this file
-- and is not stored. Only code_hash (a hex HMAC-SHA256 computed by phase B with
-- the internal/session key pattern, SHAPE-enforced by a CHECK in 00009) is written
-- or matched, and NO query below RETURNS code_hash -- greppable: the column name
-- occurs in no SELECT or RETURNING list in db/queries. The column exists to be
-- matched, not to be handed back to Go, so a row read cannot leak it into a log.
-- The limit is stated in 00009 and repeated here because it matters at the call
-- site: the CHECK proves the value's SHAPE, never its PROVENANCE -- computing it
-- as an HMAC under a server-side key is the caller's obligation, not the
-- database's.
--
-- NO DELETE QUERIES BY DESIGN: migration 00009 REVOKEs DELETE on employee_invites
-- from tappa_app, so no application code path can destroy an invite row (section
-- 4.6). A consumed or expired invite stays readable as the audit answer to "which
-- code activated this person, and when".
--
-- THE TWO LIMITS OF THAT GUARANTEE, stated precisely (the sessions.sql wording
-- applies here for the same reasons).
--
--   1. DELETE is blocked for tappa_app -- that is, for every code path that serves
--      a request -- and NOT for tappa_owner, the migration superuser, which keeps
--      DELETE and bypasses RLS by definition (measured, not assumed). Closing that
--      too needs a BEFORE DELETE trigger in a NEW migration; 00005 does exactly
--      that for transactions/audit_log, but its trigger also blocks UPDATE, which
--      this table cannot afford (used_at). Deliberate non-goal, matching the
--      sessions/employees precedent.
--   2. WHICH COLUMN may be written is enforced by the DATABASE; WHAT VALUE it may
--      take is not. 00009 grants tappa_app column-level `UPDATE (used_at)` only, so
--      resurrecting an expired invite (expires_at), reassigning it to another
--      employee (employee_id) and rewriting its hash are all `permission denied` --
--      measured, not merely absent from this file. What a column grant cannot
--      express is a VALUE transition: `SET used_at = NULL` (un-consume) and
--      `SET used_at = <another instant>` remain permitted by the privilege system.
--      Against those the protection is that NO QUERY IN THIS FILE DOES IT --
--      ConsumeInviteAndActivate only ever moves used_at from NULL to now() -- which
--      is this file's discipline, not the database's. Anyone adding a query here
--      must keep it; making it structural needs a trigger in a NEW migration.

-- name: CreateInvite :one
-- Issues an invitation for one employee. tenant_id is supplied explicitly and the
-- RLS WITH CHECK confirms it equals the transaction context, so a mismatched
-- tenant is refused by the DATABASE, not merely by the caller. The composite FK
-- additionally refuses an employee_id belonging to another tenant.
--
-- code_hash is the HMAC of a code this query never sees. expires_at is REQUIRED
-- (NOT NULL) and cannot be 'infinity' (CHECK employee_invites_expiry_finite), so
-- neither an omitted nor a literally-never expiry can be written. A finite but
-- absurd expiry (year 9999) IS still writable -- that is a TTL policy question and
-- the TTL value is the caller's (phase B) decision; see 00009 for the exact limit.
--
-- code_hash is written, never returned (section 4.7).
--
-- origin (00118; M16-52, ADR 0051 §2.4.4) says who asked for the code: 'employer' -- a manager's
-- press, the K-17 queue, the API -- or 'password', the invitation a staff password sign-in issues. A
-- NULL argument is the employer's (the column's own default, spelled here so the value never depends
-- on which caller forgot it); the CHECK refuses anything else.
INSERT INTO employee_invites (tenant_id, employee_id, code_hash, expires_at, origin)
VALUES (@tenant_id, @employee_id, @code_hash, @expires_at, coalesce(sqlc.narg(origin)::text, 'employer'))
RETURNING id, tenant_id, employee_id, created_at, expires_at, used_at;

-- name: ConsumeInviteAndActivate :one
-- THE activation statement, and the most critical query in M5-02. ONE statement
-- does BOTH halves -- consume the invite and flip the employee to 'active' -- so
-- that "this employee was activated" IMPLIES "an invite was consumed for them".
--
-- WHY THEY ARE FUSED (third-eye finding, 2026-07-31). Two separate queries made
-- that implication a property of the CALL ORDER, not of the schema: a phase-B
-- code path could activate any 'invited'/'active' employee in the tenant WITHOUT
-- consuming anything, which is precisely the "manager activates a ghost employee"
-- shape the M5-02 card warns about. There is deliberately NO standalone activate
-- query and NO standalone consume query in this file.
--
-- THE SCOPE OF THAT, exactly: this is the only statement in db/queries that writes
-- employees.status = 'active'. ⚠️ THE SENTENCE HERE USED TO BE WIDER AND M6-05
-- PHASE B MADE IT FALSE: it said this was the only statement writing
-- employees.status at all, and that `UPDATE employees` appeared exactly once in the
-- whole directory. The panel now deactivates and re-places people, so the count is
-- three and the header of db/queries/employees.sql lists them with the command that
-- produces the list. The narrowed claim is the one that was doing the work --
-- nothing else can turn an employee 'active', so "activated" still implies "an
-- invite was consumed". It is NOT a privilege-level guarantee: 00003 grants tappa_app
-- table-wide UPDATE on employees, which it needs for the rest of the employee
-- lifecycle, so hand-written SQL outside the generated store could still flip the
-- column. What this buys is that the generated Querier -- the only DB surface
-- handlers are supposed to touch (CLAUDE.md section 3: no raw SQL in handlers) --
-- offers no way to activate without spending an invite.
--
-- KEYED BY code_hash, NOT BY invite id -- ON PURPOSE. An id-keyed consumption
-- would make KNOWING THE CODE UNNECESSARY: ListPendingInvitesForEmployee hands the
-- id to any caller in the tenant, so an endpoint taking an id from a request body
-- would activate an employee for someone who never had the link. Matching on the
-- HASH means the caller must present a value that -- given phase B derives it as
-- an HMAC under a server-side key, as internal/session does -- only the code's
-- holder can produce. The binding is exactly as strong as that derivation, which
-- is why the derivation is not optional.
-- (✅ CANCELLATION EXISTS SINCE 2026-08-08 AND IT DID NOT REUSE used_at, exactly as
-- this paragraph demanded: migration 00012 added cancelled_at plus its own
-- column-level GRANT, and two statements write it: CancelPendingInvitesForEmployee
-- below, and RetireUndeliveredInvites (M11 API-6: the queue gives up on the links it
-- never delivered). Every query that decides whether a code may be spent now
-- eliminates the two facts SEPARATELY -- `used_at IS NULL AND cancelled_at IS NULL`.
-- Cancelling an invite from the panel -- which legitimately knows only the id --
-- is a DIFFERENT operation and must NOT reuse used_at: that stamp means "the code
-- was used", and overloading it would corrupt the audit answer. Cancellation gets
-- its own column in a NEW migration when M6 needs it.)
--
-- WHY ATOMICITY MATTERS. A read ("is used_at NULL?") followed by a write ("stamp
-- it") is a race: two requests carrying the SAME code -- the link opened on two
-- devices, or replayed deliberately -- can both read NULL and both stamp,
-- producing TWO activations and TWO session cookies for one invitation. The
-- consumed CTE is a single UPDATE whose WHERE carries the state test, so under
-- READ COMMITTED the second one blocks on the row lock, re-reads the committed
-- row, finds `used_at IS NULL` false, updates 0 rows and returns nothing. EXACTLY
-- ONE caller can win. Proven with N concurrent goroutines under -race in
-- internal/db/invites_test.go, next to a negative control showing the naive
-- read-then-write producing many winners.
--
-- ORDER OF EFFECTS, stated exactly. A data-modifying CTE always executes, even
-- when the outer statement matches no row -- so the ONLY thing that keeps a
-- non-activatable employee's invite from being consumed is the EXISTS guard below
-- (see the two-tests note). With it, a deactivated employee yields 0 rows from the
-- CTE, 0 rows from the outer UPDATE, no stamp at all, and sqlc returns
-- pgx.ErrNoRows. This now holds whether the caller propagates the error or
-- swallows it and commits -- both were measured. Propagating remains correct (the
-- activation did not happen) and db.WithTenant's rollback is still a second belt,
-- but the invite's survival no longer depends on it.
--
-- Both invite failure modes collapse into "0 rows" on purpose: an already-consumed
-- invite and an expired one are equally unusable and the caller MUST NOT be able to
-- tell them apart from this outcome (that would be an oracle). When the difference
-- matters -- phase B's "already active: new phone or attack?" decision -- it comes
-- from the resolver, which returns used_at and expires_at as FACTS without
-- filtering (00009), and the caller decides.
--
-- WHY 'invited' OR 'active' AND NOT 'deactivated': re-activating a deactivated
-- employee through an invite would be a privilege-escalation path around the
-- manager-only deactivation decision (section 5 row 4 rejects that person's taps).
-- 'active' IS included so a SECOND activation (a new phone) is not an error at this
-- layer; the "new device or attack?" decision belongs to phase B
-- (ListPendingInvitesForEmployee + ListSessionsForEmployee +
-- RevokeSessionsForEmployee, M5-01).
--
-- activated_at IS NEVER OVERWRITTEN -- COALESCE keeps the FIRST stamp. Two reasons,
-- stated at the strength each one actually has:
--
--   1. It is an audit stamp: "when this person first came online". Rewriting it on
--      a later, unrelated event is a quiet history edit, which is what section 4.6
--      exists to prevent, and every reader (reports, review queue, the M6 anomaly
--      list) takes it to mean the first activation.
--   2. It is a load-bearing INPUT to the practice (TRAINING) rule: tap.isPracticeTap
--      (M4-06) marks a tap as practice -- never counted toward worked hours -- when
--      Employee.ActivatedAt is non-zero AND the person has no prior tap. MEASURED
--      LIMIT, not a claim: because that rule ALSO requires no prior tap, resetting
--      activated_at does NOT by itself hand a second practice tap to someone who has
--      already tapped (internal/domain/tap/decide.go, isPracticeTap). So this
--      COALESCE is not what closes the hours-inflation hole today -- the "no prior
--      tap" condition is. It keeps the field's MEANING stable for the rule that reads
--      it. It does not by itself PREVENT a future change from re-opening that hole
--      -- nothing in SQL could -- it removes the silent way to do it.
--
-- CALL ORDER (phase B): GetInviteByCodeHash (context-less, ADR 0002 madde 7)
-- recovers the tenant -> WithTenant establishes app.tenant_id -> THIS statement
-- runs inside that transaction -> the returned employee id is what the session is
-- issued for. The explicit tenant_id predicates are kept on BOTH halves (section
-- 4.5 belt + braces); they are satisfiable because the tenant is known by then and
-- is not an input the client supplies.
--
-- THE EMPLOYEE STATUS IS TESTED TWICE, AND THAT IS NOT A DUPLICATE. The two tests
-- guard two different writes, so removing either one loses something real:
--
--   * The EXISTS inside the CTE guards THE STAMP. A data-modifying CTE runs
--     unconditionally -- it does not care whether the outer statement matches --
--     so without it a deactivated employee's invite got consumed while nobody was
--     activated. Nothing was corrupted (the outer UPDATE returned 0 rows and the
--     caller sees pgx.ErrNoRows), but the code was BURNED, and the employee stayed
--     locked out until a manager issued a new one. That was survivable only because
--     WithTenant rolls the transaction back on error -- i.e. the protection was the
--     CALLER'S discipline. One `row, _ := q.ConsumeInviteAndActivate(...)` would
--     have burned it (measured under COMMIT). The EXISTS makes the stamp
--     conditional in the DATABASE, so no caller -- careless or not -- can spend an
--     invite belonging to an employee who is ALREADY non-activatable when the
--     statement runs. (Not "can never spend an invite for nothing": see the race
--     window below, which is narrower and is documented rather than claimed away.)
--   * The status test in the OUTER statement guards THE ACTIVATION, and it is a
--     RACE guard, not a repeat. Under READ COMMITTED the outer UPDATE re-evaluates
--     its WHERE against the row version committed by any concurrent transaction it
--     waited on. If someone deactivates the employee between the CTE and the outer
--     UPDATE, the EXISTS has already passed on the older snapshot; only the outer
--     `status IN (...)` sees the new row and refuses. Drop it and a just-deactivated
--     employee gets reactivated.
--
-- THE WINDOW THAT REMAINS, measured rather than waved away. In exactly that race --
-- a deactivation committing BETWEEN the CTE's EXISTS and the outer UPDATE's
-- re-check -- the stamp IS written while the activation is refused, so a caller
-- that commits anyway spends the code for nothing (measured with two concurrent
-- sessions: outer UPDATE 0 rows, employee still 'deactivated', used_at set). What
-- is NOT possible in that window is a deactivated employee becoming active; the
-- failure mode is a wasted invite, not an unauthorised activation, and propagating
-- the error (WithTenant's rollback) still saves the code. The steady-state case --
-- an employee who is ALREADY deactivated when the request arrives, which is the one
-- a careless caller hits deterministically -- is fully closed by the EXISTS.
--
-- Closing the race too would mean locking the employee row from inside the CTE
-- (`EXISTS (... FOR SHARE)`). Postgres accepts it, and it was REJECTED after
-- measuring what it costs: both halves of this statement would then touch the same
-- employee row as SHARE-then-EXCLUSIVE, so two concurrent activations of the SAME
-- employee (two devices, two valid invites -- a case the card explicitly expects)
-- deadlock on the lock upgrade. Measured: `ERROR: deadlock detected` (40P01), one
-- transaction aborted. Trading a wasted code for a deadlock class that surfaces as
-- a 500 is a bad trade, so the window is documented instead of closed.
--
-- This is the ONLY statement in db/queries that writes employee_invites.used_at
-- (greppable), which is what makes the un-consume limit in the header hold.
--
-- CONSENT IS PART OF THE PREDICATE (ADR 0026, migration 00035). Activation now
-- happens on the first NFC tap, not on the form, so the statement also requires
-- the consent the wizard recorded AND the binding of the browser that recorded
-- it. Both live in the same WHERE as used_at for the reason the rest of this
-- statement does: a read-then-write ("was consent given?" in Go, then consume)
-- would be the tags.last_ctr TOCTOU again. No path through the generated store
-- can activate an employee whose invitation was not consented to by the browser
-- presenting it.
--
-- 🔴 A PASSWORD SIGN-IN'S CODE IS REFUSED WHILE THE PERSON'S APP SIGN-IN IS REVOKED (M16-52, ADR 0051
-- §2.4.5, [B3-N-M2]). employees.app_signin_revoked_at is written by the person's own "Delete my account"
-- (internal/domain/tenant, RequestDeletion), which also cancels their pending password codes -- but a
-- code minted just before the request and spent just after must not set a phone up either. The test
-- sits in BOTH places the status test does, for the same two reasons (the stamp and the race): in the
-- CTE's EXISTS and in the outer WHERE. An EMPLOYER's code is never refused by it -- and spending one
-- CLEARS the revocation, in this same statement: a new invitation the employer sent and the person
-- completed at a plaque is the way back to password sign-in (ADR 0051 §2.3.2, §2.9.1). origin is
-- returned so the caller knows which kind it spent (the panel's and the notices' "set up by app
-- sign-in").
WITH consumed AS (
    UPDATE employee_invites
    SET used_at = now()
    WHERE code_hash = @code_hash
      AND tenant_id = @tenant_id
      AND used_at IS NULL
      AND cancelled_at IS NULL
      AND now() < expires_at
      AND consented_at IS NOT NULL
      AND consent_binding_hash = @consent_binding_hash::text
      AND EXISTS (SELECT 1 FROM employees e
                  WHERE e.id = employee_invites.employee_id
                    AND e.tenant_id = employee_invites.tenant_id
                    AND e.status IN ('invited', 'active')
                    AND (employee_invites.origin = 'employer' OR e.app_signin_revoked_at IS NULL))
    RETURNING id, tenant_id, employee_id, origin
)
UPDATE employees e
SET status       = 'active',
    activated_at = COALESCE(e.activated_at, now()),
    app_signin_revoked_at = CASE WHEN c.origin = 'employer' THEN NULL ELSE e.app_signin_revoked_at END
FROM consumed c
WHERE e.id = c.employee_id
  AND e.tenant_id = c.tenant_id
  AND e.tenant_id = @tenant_id
  AND e.status IN ('invited', 'active')
  AND (c.origin = 'employer' OR e.app_signin_revoked_at IS NULL)
RETURNING e.id, e.tenant_id, e.location_id, e.department_id, e.full_name,
          e.status, e.invited_at, e.activated_at, c.id AS invite_id, c.origin;

-- name: GetInviteActivationFacts :one
-- What the activation needs to know about ONE invitation beyond the resolver's facts (M16-52), read in
-- the invitation's own business: who asked for it (origin -- the lookup narrows a password sign-in's
-- answer, ADR 0051 §2.4.6) and whether the person's app sign-in is revoked (the label a refused
-- password code is classified with -- the consuming statement above is the gate, this is a READ).
-- TENANT SCOPE (section 4.5): explicit predicate on both tables beside RLS.
SELECT i.origin,
       (e.app_signin_revoked_at IS NOT NULL)::boolean AS signin_revoked
FROM employee_invites i
JOIN employees e
  ON e.id = i.employee_id
 AND e.tenant_id = i.tenant_id
WHERE i.tenant_id = @tenant_id
  AND e.tenant_id = @tenant_id
  AND i.id = @invite_id;

-- name: RecordInviteConsent :one
-- The wizard's consent POST (ADR 0026). It records WHEN the employee agreed to the
-- GDPR Art. 13 notice and WHICH browser did (the HMAC of a token that lives only in
-- that browser's HttpOnly cookie). It consumes NOTHING and activates NOBODY:
-- used_at is not in its SET list and employees is not touched.
--
-- The same liveness predicate as the consuming statement, so consent cannot be
-- recorded against an invitation that could never be completed (spent, retired,
-- expired, or an employee who is deactivated). Re-consenting from another browser
-- is allowed and MOVES the binding: the last browser to agree is the one whose tap
-- can complete the activation. That is deliberate -- the person may have started
-- in a chat app's in-app browser and finished in the phone's real one.
--
-- code_hash and consent_binding_hash are matched or written, never returned
-- (section 4.7).
UPDATE employee_invites
SET consented_at         = now(),
    consent_binding_hash = @consent_binding_hash::text
WHERE employee_invites.code_hash = @code_hash
  AND employee_invites.tenant_id = @tenant_id
  AND employee_invites.used_at IS NULL
  AND employee_invites.cancelled_at IS NULL
  AND now() < employee_invites.expires_at
  AND EXISTS (SELECT 1 FROM employees e
              WHERE e.id = employee_invites.employee_id
                AND e.tenant_id = employee_invites.tenant_id
                AND e.status IN ('invited', 'active'))
RETURNING employee_invites.id, employee_invites.consented_at;

-- name: InviteConsentMatches :one
-- A READ used to label a refused activation for audit_log (internal/invite
-- classify): "nobody consented / another browser consented" versus the other
-- refusals. It is NOT the gate -- the gate is the consuming statement's own WHERE.
-- Its one other reader (M16-07, invite.Manager.ConsentBound) is the app
-- activation's NON-ADVANCING pre-check: an unbound key is refused before
-- sun.Verify moves the plaque's counter. A stale "true" only lets the request
-- reach the consuming statement, which then refuses it; nothing is ever
-- accepted on this value.
SELECT (consented_at IS NOT NULL
        AND consent_binding_hash IS NOT DISTINCT FROM @consent_binding_hash::text)::boolean AS matches
FROM employee_invites
WHERE code_hash = @code_hash
  AND tenant_id = @tenant_id;

-- name: ListPendingInvitesForEmployee :many
-- The invites of one employee that are still usable RIGHT NOW: not consumed and
-- not expired. Phase B reads this for the "this employee is already active --
-- is this a new phone or an attack?" decision, and the panel uses it to show
-- whether an invitation is outstanding.
--
-- "Pending" is defined by the same two conditions ConsumeInviteAndActivate tests,
-- so a row listed here is one that could be consumed at this instant (a row can
-- still expire or be consumed between the two statements -- the activation
-- statement is the authority, this is a view). Consumed and expired rows are excluded on purpose;
-- they are NOT lost (nothing deletes them, section 4.6) and a future history view
-- gets its own query rather than a filter flag on this one.
--
-- used_at is not selected: the WHERE pins it to NULL for every returned row.
-- code_hash is not selected either (section 4.7).
SELECT id, tenant_id, employee_id, created_at, expires_at
FROM employee_invites
WHERE tenant_id = @tenant_id
  AND employee_id = @employee_id
  AND used_at IS NULL
  AND cancelled_at IS NULL
  AND now() < expires_at
ORDER BY created_at DESC;

-- name: CancelPendingInvitesForEmployee :many
-- Retires every invitation of one employee that could still be spent, and returns
-- the ids it retired (empty when there was nothing to retire -- idempotent).
--
-- 🔴 IT EXISTS BECAUSE SPENDING ONE INVITATION DID NOT RETIRE ITS SIBLINGS, and
-- that was measured end to end over HTTP (M6-05 phase B): two presses of the panel's
-- Send invite produced two simultaneously valid links, activating with the newer one
-- left the older one PENDING, and the older one still activated afterwards -- taking
-- the second-device path, which revokes the real employee's sessions and issues one
-- to whoever held the stale link. A manager who presses twice because "the first one
-- did not arrive" leaves a live account-takeover credential in a chat history.
--
-- 🔴 cancelled_at IS NOT used_at AND THE TWO ARE NEVER SWAPPED. This file's header
-- says so from the other side: "Cancelling an invite from the panel ... must NOT
-- reuse used_at: that stamp means 'the code was used', and overloading it would
-- corrupt the audit answer." Migration 00012 added the column and the column-level
-- GRANT precisely so this statement could exist; before it, tappa_app could write
-- used_at and nothing else (measured: `UPDATE ... SET expires_at` -> permission
-- denied, DELETE -> permission denied).
--
-- THE DIRECTION IS ONE-WAY, AS A PROPERTY OF THIS FILE. cancelled_at moves
-- NULL -> now() and never back: the WHERE requires IS NULL, so a second run writes
-- nothing and cannot rewrite the instant. That is discipline rather than
-- enforcement -- 00012 says the same, and making it structural needs a trigger,
-- which would have to answer for used_at at the same time.
--
-- IT DOES NOT TOUCH used_at OR expires_at, so a cancelled invitation keeps saying
-- what it always said: never consumed, and it would have died on this date. A
-- consumed one is left alone too (used_at IS NULL in the WHERE) -- retiring it would
-- overwrite history with a fact that is not true.
--
-- 🔴 AND NEITHER IS AN EXPIRED ONE (now() < expires_at). The first version of this
-- statement lacked that predicate while its own first line promised "every
-- invitation that COULD STILL BE SPENT", and an audit measured the gap: two invites
-- that had died an hour earlier were both stamped cancelled_at by a single press,
-- and the screen reported "The 2 earlier links no longer work" when the press had
-- retired ZERO spendable links. Two things were wrong and only one was cosmetic --
-- the trail was answering "why is this invitation dead?" with "it was cancelled"
-- about a code that had simply run out, which is the same conflation this file
-- forbids for used_at. An expired invitation needs no retiring: it is already
-- unspendable, and expires_at already says why.
--
-- TENANT SCOPE (section 4.5, belt + braces): explicit tenant_id predicate on top of
-- RLS. A foreign employee id retires nothing.
UPDATE employee_invites
SET cancelled_at = now()
WHERE tenant_id = @tenant_id
  AND employee_id = @employee_id
  AND used_at IS NULL
  AND cancelled_at IS NULL
  AND now() < expires_at
RETURNING id;

-- name: CancelPendingPasswordInvitesForEmployee :many
-- Retires every spendable invitation of one employee that a PASSWORD SIGN-IN issued (origin
-- 'password', 00118; M16-52 issues them) and returns their ids (M16-51, ADR 0051 §2.3.5, [A2-A18]).
-- A new password -- and an employee's deletion request (M16-52) -- must kill the codes the old password
-- bought: whoever signed in with it before must not finish setting up a phone afterwards. The
-- employer's invitations are NOT touched (origin 'employer'): a manager's link stays the manager's.
-- The same one-way stamp and the same three conditions as CancelPendingInvitesForEmployee above.
UPDATE employee_invites
SET cancelled_at = now()
WHERE tenant_id = @tenant_id
  AND employee_id = @employee_id
  AND origin = 'password'
  AND used_at IS NULL
  AND cancelled_at IS NULL
  AND now() < expires_at
RETURNING id;

-- name: LockTenantForInviteLimits :exec
-- SERIALISE ONE BUSINESS'S E-MAILED INVITATIONS (M10 EM-7B, ADR 0022 §9).
--
-- 🔴 THE LIMITS ARE A READ-THEN-DECIDE, and without this they lose the way the
-- debounce did (LockEmployeeForTap's comment, measured there): N concurrent issuers
-- all count BEFORE any of them has committed, so every one of them sees the same old
-- number and every one of them mints. The lock is taken as the FIRST statement of the
-- transaction that counts, mints and reads the address, so the count each issuer sees
-- includes every invitation committed by the issuer that held the lock before it
-- (READ COMMITTED takes a fresh snapshot per statement, and a transaction-scoped
-- advisory lock is released only after its COMMIT is visible).
--
-- THE KEY IS THE TENANT, NAMESPACED. The tenant limits (hour, day) are per business,
-- and the per-person limit lives inside one business, so one key per business covers
-- all three. Advisory locks live in one cluster-wide space and RLS does not scope
-- them, hence the tenant id in the key; the 'invite-limits:' prefix keeps the key
-- apart from LockEmployeeForTap's "<tenant>:<employee>" string. A hash collision
-- serialises two unrelated issuers -- it can never mix their data, every statement
-- after it still carries its own tenant predicate and runs under RLS.
--
-- WHAT IT COSTS: two managers of ONE business pressing at once take turns for the
-- few statements of the issuing transaction (the e-mail itself is sent after the
-- commit, outside the lock). Issuers in different businesses never wait on it.
-- Only the e-mail mode takes it (internal/invite); the panel mode's issuing
-- transaction is unchanged.
SELECT pg_advisory_xact_lock(hashtextextended('invite-limits:' || (sqlc.arg(tenant_id)::uuid)::text, 0));

-- name: CountRecentInvites :one
-- How many invitations this business minted in the last hour and the last day, and
-- how many of those were for ONE person in the last hour (M10 EM-7B, ADR 0022 §9:
-- 50 an hour and 300 a day per business, 3 an hour per person -- the numbers live in
-- internal/invite, this statement only counts).
--
-- ONLY THE EMPLOYER'S ROWS COUNT (M16-52, ADR 0051 §2.5): a password sign-in's invitation
-- (origin 'password') has its own budget (CountRecentPasswordInvitesForEmployee), so a person
-- signing in on their phone never spends the manager's presses, nor the other way round.
--
-- EVERY EMPLOYER ROW COUNTS, whatever became of it: spent, retired, expired, minted in the
-- panel mode before the deployment switched to e-mail. A row is one press that
-- minted a code, which is what the limits bound; a REFUSED press leaves no row (its
-- transaction rolls back), so refusals cannot exhaust the budget they are refused by.
--
-- now() is the transaction's start, the same clock created_at's default writes.
-- It runs AFTER LockTenantForInviteLimits in the same transaction -- see there.
--
-- TENANT SCOPE (section 4.5, belt + braces): explicit predicate on top of RLS. The
-- index employee_invites_tenant_idx (tenant_id, employee_id) serves the predicate.
SELECT count(*) FILTER (WHERE created_at > now() - interval '1 hour')::int AS tenant_last_hour,
       count(*)::int AS tenant_last_day,
       count(*) FILTER (WHERE employee_id = @employee_id
                          AND created_at > now() - interval '1 hour')::int AS employee_last_hour
FROM employee_invites
WHERE tenant_id = @tenant_id
  AND origin = 'employer'
  AND created_at > now() - interval '1 day';

-- name: CountRecentPasswordInvitesForEmployee :one
-- How many invitations a PASSWORD SIGN-IN minted for one person in the last hour (M16-52, ADR 0051
-- §2.5: 5 an hour -- the number lives in internal/invite). Every such row counts, whatever became of it,
-- for CountRecentInvites' reason; it runs after LockTenantForInviteLimits in the same transaction (the
-- password path's Gate takes the lock). TENANT SCOPE (section 4.5): explicit predicate beside RLS.
SELECT count(*)::int AS last_hour
FROM employee_invites
WHERE tenant_id = @tenant_id
  AND employee_id = @employee_id
  AND origin = 'password'
  AND created_at > now() - interval '1 hour';

-- name: GetInviteRecipient :one
-- Where an e-mailed invitation goes and what it may say (M10 EM-7B, ADR 0022 §7).
--
-- 🔴 IT RUNS INSIDE THE TRANSACTION THAT MINTS THE INVITATION, AFTER CreateInvite --
-- the closed form of EM-6's counted limit 1. CreateInvite's foreign-key check takes
-- FOR KEY SHARE on the employee row, which conflicts with the FOR UPDATE an address
-- change takes (LockEmployeeForEmailChange). So this read either sees an address
-- change that committed first, or the change waits for this transaction and then
-- retires the invitation it minted (Staff.ChangeEmail's second cancellation). Read
-- before the mint, in a separate transaction, it could read the old address, let
-- the change commit, and send a live code to an address that is no longer on file.
--
-- ONE STATEMENT, so the address, the names and the verification state describe the
-- same instant (a second read would be a race between them):
--   email             the address on file, NULL when there is none (00003);
--   full_name         the greeting's name;
--   tenant_name       the inviter's name;
--   tenant_verified   VIES confirmed the business's VAT number -- vat_verified IS
--                     TRUE, so FALSE and NULL (never asked, or no answer -- 00017's
--                     states) are both "not verified". The e-mail shows the two
--                     names only when this is true (user decision 2026-10-09);
--   is_admin_address  the address equals, as citext (case-insensitive -- the
--                     column's own equality), the address of ANY administrator row
--                     of this business. An activation link mailed to the panel's
--                     own inbox is ADR 0005 Y-D with one step fewer.
--
-- TENANT SCOPE (section 4.5, belt + braces): every table carries an explicit
-- predicate bound to the parameter, on top of RLS -- employees, tenants and the
-- admin_users sub-query alike.
SELECT e.email,
       e.full_name,
       t.name AS tenant_name,
       (t.vat_verified IS TRUE)::boolean AS tenant_verified,
       EXISTS (
           SELECT 1
           FROM admin_users a
           WHERE a.tenant_id = @tenant_id
             AND a.email = e.email
       ) AS is_admin_address
FROM employees e
JOIN tenants t ON t.id = e.tenant_id
WHERE e.tenant_id = @tenant_id
  AND t.id = @tenant_id
  AND e.id = @employee_id;

-- name: RetireUndeliveredInvites :execrows
-- Retires every invitation of ONE person that could still be spent and was NEVER DELIVERED -- no
-- invite.code_emailed (or, in the panel mode, invite.code_shown_to_manager) row names it (M11 API-6,
-- K-17, internal/invite queue.go): the queue gives up on the person (five failed sends, or a request
-- older than its lifetime), and a live link nobody received is neither "sent" nor safe to leave
-- standing. A link with a RECORDED delivery -- its invite.code_emailed / code_shown_to_manager row
-- written -- is never touched; nor is a spent, retired or expired one. ⚠️ "Recorded", not "sent": a
-- panel press minted and committed but whose e-mail row is not written yet (the send is after the
-- commit) looks undelivered here and is retired if the queue gives up at that moment (API-6 review
-- D-g, named in ADR 0028). The same one-way discipline as CancelPendingInvitesForEmployee
-- (cancelled_at NULL -> now(), never back). It writes cancelled_at only.
--
-- ONLY THE EMPLOYER'S (M16-52 review): a password sign-in's code (origin 'password') was handed to the
-- app in the sign-in's own answer -- its delivery row is invite.code_issued_by_signin, never one of the
-- two above -- so the queue giving up on the person must not retire it.
--
-- TENANT SCOPE (section 4.5, belt + braces): explicit predicates on top of RLS, the sub-query's too.
UPDATE employee_invites i
SET cancelled_at = now()
WHERE i.tenant_id = @tenant_id
  AND i.employee_id = @employee_id
  AND i.origin = 'employer'
  AND i.used_at IS NULL
  AND i.cancelled_at IS NULL
  AND now() < i.expires_at
  AND NOT EXISTS (SELECT 1
                    FROM audit_log d
                   WHERE d.tenant_id = @tenant_id
                     AND d.target = (@employee_id::uuid)::text
                     AND d.action IN ('invite.code_emailed', 'invite.code_shown_to_manager')
                     AND d.detail->>'invite_id' = i.id::text);
