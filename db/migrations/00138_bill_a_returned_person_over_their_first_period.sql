-- 00138 -- M17-07 (user decisions 2026-12-17, option 1, and 2026-12-19, "visible to the operator"; ADR 0052's M17-07
-- note, ADR 0010's M17-07 note): billing keeps a person brought back from the archive in the months they worked, and
-- the operator still sees them.
--
-- THE PROBLEM, MEASURED (the M17-07 full run, 2026-12-15). 00016 bills a person when their status AGREES with their
-- stamps and [activated_at, deactivated_at) overlaps the month; a disagreeing row is excluded and counted into
-- unstamped_employees. 00016 itself named the limit: "if a reactivation path is ever added, a person gets SEVERAL
-- intervals, this function stops being able to describe them". M17-07 added that path. An unarchive that cleared
-- the stamps dropped the person from every unfrozen month they had worked (and broke the pricing page's fact that a
-- stamp is written only as COALESCE(..., now())); one that kept them left a row whose status ('invited', later
-- 'active') disagrees with its stamps -- excluded from the same months.
--
-- THE DECISION. The unarchive keeps both stamps (db/queries/employees.sql, UnarchiveEmployee), and this file makes
-- the returned shape BILLABLE over its first period: deactivated_at IS NOT NULL AND (status = 'invited' OR (status =
-- 'active' AND activated_at IS NOT NULL)). A returned person who never activated before the archive (activated_at
-- NULL) is never billable -- as before. "Marked invited but carrying an activation date" (activated_at set,
-- deactivated_at NULL) is still excluded (TestBillingDB_BillableDefinition).
--
-- THE UNSTAMPED COUNT IS NOT TOUCHED (user decision 2026-12-19, security finding D1). The returned row's status
-- still disagrees with its stamps, so it stays in unstamped_employees -- in the panel's preview and close
-- (db/queries/billing.sql) and in op_read_tenant_billing (00098's body, unchanged). That count is how the operator
-- sees THE LEVER this path opens: AN OWNER CAN STOP BILLING FOR STAFF BY ARCHIVE -> UNARCHIVE (the new working
-- period is never billed); the operator sees it as unstamped_employees until docs/backlog.md T328 (a lifecycle
-- events table, 00016's own "honest fix") bills every period.
--
-- NAMED COST: the returned person's new working period is not billed until T328 -- toward the customer, the side
-- 00016's predicate errs on by design -- and the lever above.
--
-- WHAT IT REPLACES, in one transaction (goose's): tappa_employee_is_billable -- 00016's body with the agreement
-- conjunct widened (the panel's preview and close, and the operator's read, all call it). CREATE OR REPLACE: same
-- signature, owner, ACL, IMMUTABLE, search_path. No signature, grant or table changes: privCatalogAllowed is
-- unchanged. No table lock (CREATE OR REPLACE FUNCTION locks the function's catalog row only); lock_timeout first
-- anyway (00054's rule).
--
-- THE GUARD: the body this file replaces must be the one it was written against (00098's md5 precedent) -- a body
-- changed by another hand would be overwritten silently. The Down checks it replaces THIS file's body.

-- +goose Up
SET LOCAL lock_timeout = '1s';

-- +goose StatementBegin
DO $$
BEGIN
    IF (SELECT pg_catalog.md5(p.prosrc) FROM pg_catalog.pg_proc p
         WHERE p.oid = 'public.tappa_employee_is_billable(text, timestamptz, timestamptz, timestamptz, timestamptz)'::pg_catalog.regprocedure)
       IS DISTINCT FROM '057e22e2cb8b7620ce6a06ba2d5fdb4c' THEN
        RAISE EXCEPTION 'migration 00138 (M17-07) replaces tappa_employee_is_billable (00016''s body), and it is not that body. Another change reached it first: rebase this file on it. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION public.tappa_employee_is_billable(
        p_status         text,
        p_activated_at   timestamptz,
        p_deactivated_at timestamptz,
        p_from           timestamptz,
        p_to             timestamptz)
    RETURNS boolean
    LANGUAGE sql
    IMMUTABLE
    SET search_path = pg_catalog, pg_temp
    AS $$
        -- public.-qualified because search_path is pinned above and does NOT
        -- include public: the same discipline 0005's trigger bodies follow, and
        -- the reason an unqualified call fails at CREATE time rather than
        -- resolving to whatever a caller's search_path happens to hold.
        SELECT (public.tappa_employee_lifecycle_status(p_activated_at, p_deactivated_at) = p_status
                -- 🔴 M17-07 (00138, user decision 2026-12-17): A PERSON BROUGHT BACK FROM THE ARCHIVE. The
                -- unarchive writes status 'invited' and leaves both stamps as they were -- the stamps'
                -- one writer stays COALESCE(..., now()) -- so the row still describes its FIRST period,
                -- [activated_at, deactivated_at), and is billed over it: a finished month does not move
                -- when somebody comes back. The same row after its new activation is 'active' with the
                -- old stamps (ConsumeInviteAndActivate's COALESCE keeps activated_at). NAMED COST: the
                -- new working period is not billed until a lifecycle events table exists (00016's own
                -- "honest fix", backlog) -- an error toward the customer, the side this predicate errs on.
                OR (p_deactivated_at IS NOT NULL
                    AND (p_status = 'invited' OR (p_status = 'active' AND p_activated_at IS NOT NULL))))
           AND p_activated_at IS NOT NULL
           -- 🔴 BOTH INTERVALS ARE HALF-OPEN AND BOTH COMPARISONS ARE STRICT, and
           -- that pairing is the whole of the boundary rule. Employment is
           -- [activated_at, deactivated_at) and the period is [p_from, p_to), so
           -- they overlap exactly when each STARTS BEFORE the other ENDS:
           -- activated_at < p_to and deactivated_at > p_from.
           --
           -- The second one was written `>=` in the first draft of this migration
           -- and it was wrong by one instant in the direction that costs a customer
           -- money: somebody deactivated at exactly local midnight on the 1st has a
           -- last active instant of 23:59:59 on the previous month's last day --
           -- they belong to the month that already billed them, not to this one.
           -- Pinned from both sides by the two boundary rows in
           -- TestBillingDB_BillableDefinition (deactivated AT the boundary is not
           -- billable; one microsecond later is).
           AND p_activated_at < p_to
           AND (p_deactivated_at IS NULL OR p_deactivated_at > p_from);
    $$;
-- +goose StatementEnd

-- +goose Down
-- 00016's body goes back VERBATIM; owner and ACL stay (CREATE OR REPLACE keeps them). Nothing refuses: no row is
-- touched. After it a returned person's row disagrees again -- excluded from the months of its first period, and
-- still counted as unstamped (as it is with this file).
SET LOCAL lock_timeout = '1s';

-- +goose StatementBegin
DO $$
BEGIN
    IF (SELECT pg_catalog.md5(p.prosrc) FROM pg_catalog.pg_proc p
         WHERE p.oid = 'public.tappa_employee_is_billable(text, timestamptz, timestamptz, timestamptz, timestamptz)'::pg_catalog.regprocedure)
       IS DISTINCT FROM '0a127b6fa94f46add9aca73b0b864429' THEN
        RAISE EXCEPTION 'migration 00138 (M17-07) Down restores 00016''s tappa_employee_is_billable, and the body in place is not 00138''s. Another change reached it after 00138: undo that first. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION public.tappa_employee_is_billable(
        p_status         text,
        p_activated_at   timestamptz,
        p_deactivated_at timestamptz,
        p_from           timestamptz,
        p_to             timestamptz)
    RETURNS boolean
    LANGUAGE sql
    IMMUTABLE
    SET search_path = pg_catalog, pg_temp
    AS $$
        -- public.-qualified because search_path is pinned above and does NOT
        -- include public: the same discipline 0005's trigger bodies follow, and
        -- the reason an unqualified call fails at CREATE time rather than
        -- resolving to whatever a caller's search_path happens to hold.
        SELECT public.tappa_employee_lifecycle_status(p_activated_at, p_deactivated_at) = p_status
           AND p_activated_at IS NOT NULL
           -- 🔴 BOTH INTERVALS ARE HALF-OPEN AND BOTH COMPARISONS ARE STRICT, and
           -- that pairing is the whole of the boundary rule. Employment is
           -- [activated_at, deactivated_at) and the period is [p_from, p_to), so
           -- they overlap exactly when each STARTS BEFORE the other ENDS:
           -- activated_at < p_to and deactivated_at > p_from.
           --
           -- The second one was written `>=` in the first draft of this migration
           -- and it was wrong by one instant in the direction that costs a customer
           -- money: somebody deactivated at exactly local midnight on the 1st has a
           -- last active instant of 23:59:59 on the previous month's last day --
           -- they belong to the month that already billed them, not to this one.
           -- Pinned from both sides by the two boundary rows in
           -- TestBillingDB_BillableDefinition (deactivated AT the boundary is not
           -- billable; one microsecond later is).
           AND p_activated_at < p_to
           AND (p_deactivated_at IS NULL OR p_deactivated_at > p_from);
    $$;
-- +goose StatementEnd
