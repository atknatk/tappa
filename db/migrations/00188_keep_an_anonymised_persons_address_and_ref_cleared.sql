-- 00188 -- Q13 (the coordinator's approval under the USER's delegation, 2026-12-28; docs/legal/q13-gate-draft.md §2 item 11,
-- option (b)): on an ANONYMISED employee row (00181's anonymised_at), the address and the integration reference only move
-- toward the anonymised state -- for every writer and every role.
--
-- WHY. A rollback keeps the schema and takes the binary back (deploy/README.md, the Q13 section on the old binary over the new schema). The
-- binary on main (95392f9e) does not know the marker, and two of its panel writes carry no status check: the address
-- (POST /admin/employees/email -> staffemail.go -> SetEmployeeEmail) and the reference (POST /admin/employees/external-ref
-- -> externalref.go -> SetEmployeeExternalRef). The rollback drill measured one write of each onto an anonymised row. The
-- new binary refuses both in Go (tenant.ErrAlreadyAnonymised, staffemail.go and externalref.go, under the row's lock);
-- this is the belt behind them that survives the rollback, because it lives in the schema.
--
-- THE RULE, on an UPDATE that names email or external_ref of a row whose OLD.anonymised_at IS NOT NULL:
--   email         NEW IS NULL, or NEW::text IS NOT DISTINCT FROM OLD::text (a no-op; byte equality, not citext's);
--   external_ref  NEW IS NULL, or NEW IS NOT DISTINCT FROM OLD, or NEW = 'deleted-' || OLD.id (00181's placeholder for a
--                 row with no home venue, 00037's employees_home_or_external_ref).
-- Anything else is refused: 23514, CONSTRAINT employees_anonymised_identifiers_stay_cleared -- 00181's convention for the
-- anonymisation's belts (check_violation with a constraint name). No id and no value in the message.
--
-- WHAT STILL PASSES, statement by statement (every UPDATE of the product that names either column, db/queries, measured
-- with grep on this branch; no migration body writes them):
--   AnonymiseEmployee (anonymise.sql, S6 and S7's retention): it runs on a row with anonymised_at IS NULL (its WHERE), so
--     OLD carries no marker and the rule does not apply -- it writes the marker in the same statement;
--   EraseEmployeeIdentifiers (businesserase.sql, S5's eraser), on a row anonymised before: email := NULL passes; external_ref
--     := NULL on a row with a home venue, 'deleted-<id>' on one without -- the third arm. That arm is NEEDED: a row anonymised
--     with no home venue holds 'deleted-<id>', and a reference written onto it by the old binary BEFORE this file (the
--     drill's write) leaves OLD different; without the arm the eraser's statement would be refused and the whole erasure
--     with it. The arm only lets the row go back to the placeholder;
--   SetEmployeeEmail and SetEmployeeExternalRef (employees.sql) on a row that is not anonymised: untouched. On an anonymised
--     row the new binary never sends them (the Go gates above); clearing and a no-op pass, which the old binary can send
--     and which reveal nothing;
--   the /v1 write (staffapi.go, both binaries): it refuses a deactivated row before any write, and an anonymised row is
--     always deactivated (00181's employees_anonymised_stays_archived);
--   INSERTs: no trigger here (a new row has no marker).
--
-- OTHER IDENTIFYING COLUMNS ARE NOT BELTED (named, not widened). The old binary's other writer of a person's identifiers
-- is /v1's UpdateEmployeeNamesFromAPI (full_name, first_name, last_name, employee_code), and its changeAPIEmployee refuses
-- a deactivated row in Go first (95392f9e:internal/domain/tenant/staffapi.go:630); role, the K6 table and the link have
-- no writer on main (employee_personal_details and admin_user_id are M17's). The drill measured 0 writes for each.
--
-- THE ROLE. Every role, as 00181's mark: an anonymisation is permanent, and a hand-written fix as the owner is refused
-- too (named cost). A superuser who sets session_replication_role = replica or disables the trigger is beyond it, as
-- with 00139, 00141 and 00181.
--
-- NO WHEN CLAUSE ON anonymised_at, on purpose: a trigger's WHEN makes the column a dependency, and 00181's Down (DROP
-- COLUMN anonymised_at) would then be refused at HEAD (TestAnonymise00181_TheDown runs it directly). The marker is read
-- in the body instead; the trigger fires only on statements that name email or external_ref -- four, none of them hot.
--
-- SECURITY INVOKER written out, owned by tappa_owner (the migration's runner), search_path pinned, EXECUTE in the owner
-- alone (T138's shape): a trigger fires without an EXECUTE check (00061, measured), and runs as the writer. The body
-- asserts its binding (TG_WHEN, TG_LEVEL, TG_OP, TG_RELID). It reads no table and writes no row.
--
-- lock_timeout 1 s, THE FIRST STATEMENT (00054's rule; employees is a hot table, CLAUDE.md §6): CREATE TRIGGER takes
-- SHARE ROW EXCLUSIVE on employees until the commit -- every panel write and activation of employees waits; a tap's read
-- and its FOR KEY SHARE do not. Behind a long transaction the file gives up (55P03) instead of queueing everyone behind it.
--
-- THE ORDERING (goose without -allow-missing): after 00187, on the shared branch's batch 27; no other branch holds 00188.

-- +goose Up
SET LOCAL lock_timeout = '1s';

-- +goose StatementBegin
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_attribute
                    WHERE attrelid = 'public.employees'::pg_catalog.regclass AND attname = 'anonymised_at' AND NOT attisdropped) THEN
        RAISE EXCEPTION 'migration 00188 (Q13) follows 00181: employees.anonymised_at is not there. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF pg_catalog.to_regprocedure('public.employees_keep_the_anonymised_identifiers_cleared()') IS NOT NULL THEN
        RAISE EXCEPTION 'migration 00188 (Q13) creates employees_keep_the_anonymised_identifiers_cleared, and it is already there. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION public.employees_keep_the_anonymised_identifiers_cleared()
    RETURNS trigger
    LANGUAGE plpgsql
    SECURITY INVOKER
    SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    IF TG_WHEN <> 'BEFORE' OR TG_LEVEL <> 'ROW' OR TG_OP <> 'UPDATE'
       OR TG_RELID <> 'public.employees'::pg_catalog.regclass THEN
        RAISE EXCEPTION 'employees_keep_the_anonymised_identifiers_cleared: bound to a table or an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF OLD.anonymised_at IS NULL THEN
        RETURN NEW;
    END IF;
    IF NEW.email IS NOT NULL AND NEW.email::text IS DISTINCT FROM OLD.email::text THEN
        RAISE EXCEPTION 'an anonymised person''s address is never written again; it may only be cleared'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'employees_anonymised_identifiers_stay_cleared';
    END IF;
    IF NEW.external_ref IS NOT NULL AND NEW.external_ref IS DISTINCT FROM OLD.external_ref
       AND NEW.external_ref IS DISTINCT FROM 'deleted-' || OLD.id::text THEN
        RAISE EXCEPTION 'an anonymised person''s external reference is never written again; it may only be cleared or set to its placeholder'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'employees_anonymised_identifiers_stay_cleared';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION public.employees_keep_the_anonymised_identifiers_cleared() FROM PUBLIC;

CREATE TRIGGER employees_anonymised_identifiers_stay_cleared
    BEFORE UPDATE OF email, external_ref ON public.employees
    FOR EACH ROW
    EXECUTE FUNCTION public.employees_keep_the_anonymised_identifiers_cleared();

-- +goose Down
-- The belt writes no row, so its removal loses nothing: the new binary's Go gates stay. lock_timeout first; DROP TRIGGER
-- takes ACCESS EXCLUSIVE on employees until the commit -- a tap's read waits too.
SET LOCAL lock_timeout = '1s';

DROP TRIGGER employees_anonymised_identifiers_stay_cleared ON public.employees;
DROP FUNCTION public.employees_keep_the_anonymised_identifiers_cleared();
