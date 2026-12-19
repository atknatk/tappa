-- 00139 -- M17-07 (user decision 2026-12-19, "Kalıcı işaret"; security round 2 of M17-07, finding ORTA; ADR 0052's
-- M17-07 note item 7, ADR 0010's M17-07 note): a person brought back from the archive carries a PERMANENT mark.
--
-- THE FINDING, MEASURED (the security auditor, on a real row). 00138 bills a returned person over their FIRST period
-- and leaves them in unstamped_employees, because their status disagrees with the stamps -- that count is how the
-- operator sees the lever (an owner can stop billing for staff by archive -> unarchive). But the stamps are written
-- only as COALESCE(..., now()): archived AGAIN, the row is 'deactivated' with its first activated_at and its FIRST
-- deactivated_at, so it AGREES once more and leaves the count -- unstamped went 3 -> 3 -> 4 -> 4 -> 3 across
-- deactivate -> unarchive -> activate -> deactivate. The second working period was never billed, and months closed
-- after the second archive froze no trace of it.
--
-- THE DECISION. The unarchive writes employees.returned_at -- once, never overwritten, never cleared -- and the
-- unstamped count reads "status disagrees with the stamps OR returned_at IS NOT NULL" (db/queries/billing.sql's
-- preview and close; the operator's read in 00140). Billing is unchanged: 00138's tappa_employee_is_billable still
-- bills the first period only. The honest fix stays docs/backlog.md T328 (a lifecycle events table).
--
-- 1. THE COLUMN. Nullable, no default: ADD COLUMN rewrites nothing and takes ACCESS EXCLUSIVE on employees for a
--    catalog change only; lock_timeout first (employees is a hot table, CLAUDE.md section 6). tappa_app's
--    table-level UPDATE and SELECT already cover a new column (privcatalog: "table employees tappa_app
--    SELECT,INSERT,UPDATE"), so no grant moves here -- THE TRIGGER BELOW IS THE GUARD. No /v1 statement and no
--    panel statement reads it: it is a billing fact, not a card field (the only reader besides the two counts is
--    the operator's, 00140).
--
-- 2. THE GUARD, on every statement and every role (tappa_app, a hand-written repair as the owner, a migration):
--      * an INSERT carrying a mark is refused -- a row is born unmarked (no product statement inserts one);
--      * a mark, once written, cannot change or be cleared;
--      * a mark is written only on the unarchive's own transition (status 'deactivated' -> 'invited'), and only as
--        the transaction's now() -- UnarchiveEmployee's COALESCE(returned_at, now()). A second unarchive keeps the
--        first instant (the COALESCE writes OLD's value: no change, the trigger's WHEN is false).
--    All three are 23514 with a constraint name of their own. It is a belt against a forgetful writer and a stray
--    repair, not against a superuser who disables triggers (the same reach 00132 and 00137 have).
--    THE ORDER: BEFORE triggers fire in name order and a WHEN is evaluated just before its function would run, so
--    an earlier trigger that changed NEW.returned_at would be seen. The names sort after every other employees
--    trigger (employees_was_returned_* > employees_the_link_needs_an_owner) -- none of which writes the column
--    today -- so the guard reads the row as it will be stored.
--
-- 3. THE DOWN locks employees first and refuses (42501) under a role that cannot see every row, and (55000) while
--    any row carries a mark: dropping the column would erase the only trace of a
--    returned person, and the operator's count would lose them silently. The way back for a binary rollback is the
--    previous binary with the column left in place (deploy/README.md). With no marked row the Down drops the two
--    triggers, the function and the column, lock_timeout first. Not walked by the operator or holding Down walks
--    (opAtVersionSkips): its lock on employees and its refusal are the wrong things inside those tests.

-- +goose Up
SET LOCAL lock_timeout = '1s';

ALTER TABLE public.employees ADD COLUMN returned_at timestamptz;

COMMENT ON COLUMN public.employees.returned_at IS
    'M17-07 (00139): when the person was first brought back from the archive. Written once by UnarchiveEmployee, never changed or cleared (employees_keep_the_returned_mark); read by the unstamped count only.';

-- +goose StatementBegin
CREATE FUNCTION public.employees_keep_the_returned_mark()
    RETURNS trigger
    LANGUAGE plpgsql
    SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    IF TG_WHEN <> 'BEFORE' OR TG_LEVEL <> 'ROW' OR TG_OP NOT IN ('INSERT', 'UPDATE')
       OR TG_RELID <> 'public.employees'::pg_catalog.regclass THEN
        RAISE EXCEPTION 'employees_keep_the_returned_mark: bound to a table or an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF TG_OP = 'INSERT' THEN
        RAISE EXCEPTION 'an employee row is born without a returned mark; only bringing a person back from the archive writes it'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'employees_returned_at_is_written_by_the_unarchive';
    END IF;
    IF OLD.returned_at IS NOT NULL THEN
        RAISE EXCEPTION 'a returned mark is permanent: it cannot be changed or cleared'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'employees_returned_at_is_permanent';
    END IF;
    IF NOT (OLD.status = 'deactivated' AND NEW.status = 'invited' AND NEW.returned_at = pg_catalog.now()) THEN
        RAISE EXCEPTION 'a returned mark is written only when an archived person is brought back, at that transaction''s time'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'employees_returned_at_is_written_by_the_unarchive';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION public.employees_keep_the_returned_mark() FROM PUBLIC;

CREATE TRIGGER employees_was_returned_on_insert
    BEFORE INSERT ON public.employees
    FOR EACH ROW
    WHEN (NEW.returned_at IS NOT NULL)
    EXECUTE FUNCTION public.employees_keep_the_returned_mark();

CREATE TRIGGER employees_was_returned_on_update
    BEFORE UPDATE ON public.employees
    FOR EACH ROW
    WHEN (OLD.returned_at IS DISTINCT FROM NEW.returned_at)
    EXECUTE FUNCTION public.employees_keep_the_returned_mark();

-- +goose Down
-- Locked first, in one statement (00132's order): the drops take ACCESS EXCLUSIVE on employees, and a mark written
-- between the check and the drop would be erased. Only a role that sees every row may judge "no mark" (00082's guard).
SET LOCAL lock_timeout = '1s';

LOCK TABLE public.employees IN ACCESS EXCLUSIVE MODE;

-- +goose StatementBegin
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_roles
                    WHERE rolname = current_user AND (rolsuper OR rolbypassrls)) THEN
        RAISE EXCEPTION 'migration 00139 Down: the running role is neither superuser nor BYPASSRLS; under FORCE ROW LEVEL SECURITY it would see no mark. Run the migrations as tappa_owner. Nothing was changed.'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
    IF EXISTS (SELECT 1 FROM public.employees WHERE returned_at IS NOT NULL) THEN
        RAISE EXCEPTION 'migration 00139 Down would erase the returned mark of people brought back from the archive, and the unstamped count would lose them. Roll the binary back instead and leave the column (deploy/README.md, M17-07). Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

DROP TRIGGER employees_was_returned_on_update ON public.employees;
DROP TRIGGER employees_was_returned_on_insert ON public.employees;
DROP FUNCTION public.employees_keep_the_returned_mark();
ALTER TABLE public.employees DROP COLUMN returned_at;
