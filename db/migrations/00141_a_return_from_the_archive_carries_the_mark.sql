-- 00141 -- M17-07 (security round 3, finding ORTA; user decision 2026-12-19, "Kalıcı işaret"; ADR 0052's M17-07 note
-- item 7, ADR 0010's M17-07 note): a way out of the archive carries the returned mark -- the guard's other direction.
--
-- THE FINDING. 00139's guard runs WHEN (OLD.returned_at IS DISTINCT FROM NEW.returned_at): it refuses a mark written
-- or changed the wrong way, but a statement that never names the column -- `SET status = 'invited'` on a
-- 'deactivated' row, deploy/README.md's manual maintenance path among them -- leaves the archive WITHOUT a mark. A
-- second archive then makes the row agree with its stamps again (both COALESCE'd) and the person drops out of the
-- unstamped count (db/queries/billing.sql's preview and close, 00140's op_read_tenant_billing): exactly the lever
-- 00139 closed.
--
-- THE RULE. Leaving 'deactivated' requires NEW.returned_at to be set (23514, CONSTRAINT
-- employees_leaving_the_archive_needs_the_returned_mark). With 00139's guard the two together say: the mark is
-- written on that transition, at that transaction's now(), and never otherwise. UnarchiveEmployee writes it
-- (`returned_at = COALESCE(returned_at, now())`); a second unarchive keeps the first instant and passes here.
--
-- WHY A TRIGGER OF ITS OWN, not a clause in 00137's employees_archive_safety_net: deploy/README.md's maintenance path
-- for a LINKED row disables that trigger for one transaction, and this rule must hold then too. BEFORE UPDATE OF
-- status: leaving 'deactivated' always names status. Its name sorts after every other employees trigger
-- (employees_was_returned_when_* > employees_was_returned_on_*), so it reads the row as it will be stored. SECURITY
-- INVOKER, EXECUTE in its owner alone, body asserting its binding (TG_RELID). A superuser who disables triggers is
-- beyond it, as with 00132, 00137 and 00139.
--
-- THE LINEAGE (00138 and 00139 are applied and are not edited): 00138 bills a returned person over the first period;
-- 00139 adds the permanent mark and refuses a wrong one; 00140 makes the operator's read count it; this file makes
-- the mark unavoidable on the way back.
--
-- Not walked by the operator or holding Down walks (opAtVersionSkips): no operator object, and its Down takes a strong
-- lock on employees. The Down drops the trigger and its function after checking the body is this file's.

-- +goose Up
SET LOCAL lock_timeout = '1s';

-- +goose StatementBegin
CREATE FUNCTION public.employees_require_the_returned_mark()
    RETURNS trigger
    LANGUAGE plpgsql
    SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    IF TG_WHEN <> 'BEFORE' OR TG_LEVEL <> 'ROW' OR TG_OP <> 'UPDATE'
       OR TG_RELID <> 'public.employees'::pg_catalog.regclass THEN
        RAISE EXCEPTION 'employees_require_the_returned_mark: bound to a table or an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF OLD.status = 'deactivated' AND NEW.status IS DISTINCT FROM 'deactivated' AND NEW.returned_at IS NULL THEN
        RAISE EXCEPTION 'bringing a person back from the archive writes their returned mark (returned_at = COALESCE(returned_at, now()))'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'employees_leaving_the_archive_needs_the_returned_mark';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION public.employees_require_the_returned_mark() FROM PUBLIC;

CREATE TRIGGER employees_was_returned_when_leaving_the_archive
    BEFORE UPDATE OF status ON public.employees
    FOR EACH ROW
    WHEN (OLD.status = 'deactivated' AND NEW.status IS DISTINCT FROM 'deactivated' AND NEW.returned_at IS NULL)
    EXECUTE FUNCTION public.employees_require_the_returned_mark();

-- +goose Down
-- Locked first, then the body checked: a changed function is not this file's to drop. After the Down a way out of the
-- archive may again leave without a mark (00139's guard still refuses a wrong one).
SET LOCAL lock_timeout = '1s';

LOCK TABLE public.employees IN ACCESS EXCLUSIVE MODE;

-- +goose StatementBegin
DO $$
BEGIN
    IF (SELECT pg_catalog.md5(p.prosrc) FROM pg_catalog.pg_proc p
         WHERE p.oid = 'public.employees_require_the_returned_mark()'::pg_catalog.regprocedure)
       IS DISTINCT FROM 'fa7f5e45d855af1dd6c588907118c4e2' THEN
        RAISE EXCEPTION 'migration 00141 Down drops employees_require_the_returned_mark, and its body is not 00141''s. Another change reached it after 00141: undo that first. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

DROP TRIGGER employees_was_returned_when_leaving_the_archive ON public.employees;
DROP FUNCTION public.employees_require_the_returned_mark();
