-- 00181 -- Q13 step S6 (docs/plan/open-questions.md Q13; the coordinator's S6 design, U2/U4/U5/U7, 2026-12-26): the
-- owner's "anonymise this person" leaves a PERMANENT marker on the employee row.
--
-- WHAT THE STEP DOES (internal/domain/tenant/anonymise.go, db/queries/anonymise.sql): in one transaction, on an archived
-- person only, it replaces the row's direct identifiers (full_name with a fixed placeholder; first_name, last_name,
-- email, employee_code, role and external_ref cleared -- external_ref to 'deleted-<id>' on a row with no home venue,
-- 00037's employees_home_or_external_ref), clears the ADR 0037 link (00135's owner arm reads the transaction's actor),
-- sets every K6 field of employee_personal_details to NULL and the greeting flag to its default, cuts the person's
-- sessions, app devices, pending invitations and approval requests, and writes this column. transactions, punch_events,
-- site_punches, leave_records and leave_steps are not touched (CLAUDE.md section 4.3, U4, U5): they keep employee_id.
-- THE NAME DOES NOT LIVE ONLY ON THIS ROW, and the step says so on its page: a holding peer's site_punches keeps a
-- snapshot of the person's name, external_ref and employee_code for each shift worked at its sites (00046, written by
-- the holding feed), and punch_events keeps external_ref and employee_code (00048), which /v1 and the webhooks may
-- already have sent. Every one of them is append-only (section 4.3) and stays as it is.
--
-- 1. THE COLUMN. Nullable, no default: ADD COLUMN rewrites nothing. It is written once, by AnonymiseEmployee alone,
--    as the transaction's now(), and only on a row with anonymised_at IS NULL -- so a second press finds no row and
--    writes nothing (the step is idempotent). tappa_app's table-level UPDATE and SELECT on employees already cover a
--    new column (privcatalog: "table employees tappa_app SELECT,INSERT,UPDATE"), so no grant moves here: a column
--    GRANT would add nothing a table grant does not already give, and no column REVOKE can narrow a table grant
--    (00129's note).
--
-- 2. THE CHECK, employees_anonymised_stays_archived: an anonymised row is a deactivated row, for every writer and every
--    role. It is what keeps a nameless row from coming back as a live person (tenant.Staff.Unarchive reads the marker
--    first and refuses with tenant.ErrUnarchiveAnonymised before any write; this is the belt). It refuses nothing a
--    later deletion step could need: a DELETE is not an UPDATE, and an erasure that writes the row again (M16-61's
--    business deletion: status 'deactivated', full_name 'Deleted person') keeps it deactivated. NO TRIGGER guards the
--    column. A BEFORE UPDATE trigger refusing anonymised_at's NOT NULL -> NULL would not touch a DELETE either; it is
--    left out of this file only because every writer of the marker is in Go (AnonymiseEmployee alone writes it; no
--    statement clears it) and the catalogue lists a new trigger function would move are a separate change.
--
-- 3. THE LOCK. employees is a hot table (CLAUDE.md section 6). ADD COLUMN and ADD CONSTRAINT take ACCESS EXCLUSIVE on
--    employees until the commit; the CHECK is validated by one scan of employees under that lock (every row passes:
--    the column is born NULL). lock_timeout is the first statement: behind a long transaction the file gives up
--    (55P03) instead of queueing every tap's FOR KEY SHARE behind it. No index is added (an index on a hot table goes
--    in its own file; none is needed -- the column is read with the row by its primary key).
--
-- 4. THE DOWN locks employees first and refuses (42501) under a role that cannot see every row, and (55000) while any
--    row carries the marker: dropping the column would erase the only trace that a person was anonymised, and the
--    screens would show a placeholder name with no explanation. The way back for a binary rollback is the previous
--    binary with the column left in place (deploy/README.md, Q13). With no marked row the Down drops the CHECK and the
--    column, lock_timeout first. Not walked by the operator or holding Down walks (opAtVersionSkips): its lock on
--    employees and its refusal are the wrong things inside those tests.

-- +goose Up
SET LOCAL lock_timeout = '1s';

ALTER TABLE public.employees ADD COLUMN anonymised_at timestamptz;

ALTER TABLE public.employees ADD CONSTRAINT employees_anonymised_stays_archived
    CHECK (anonymised_at IS NULL OR status = 'deactivated');

COMMENT ON COLUMN public.employees.anonymised_at IS
    'Q13 S6 (00181): when the person was anonymised from the panel. Written once by AnonymiseEmployee; an anonymised row stays deactivated (employees_anonymised_stays_archived).';

-- +goose Down
-- Locked first, in one statement (00139's order): the drops take ACCESS EXCLUSIVE on employees, and a marker written
-- between the check and the drop would be erased. Only a role that sees every row may judge "no marker" (00082's guard).
SET LOCAL lock_timeout = '1s';

LOCK TABLE public.employees IN ACCESS EXCLUSIVE MODE;

-- +goose StatementBegin
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_roles
                    WHERE rolname = current_user AND (rolsuper OR rolbypassrls)) THEN
        RAISE EXCEPTION 'migration 00181 Down: the running role is neither superuser nor BYPASSRLS; under FORCE ROW LEVEL SECURITY it would see no marker. Run the migrations as tappa_owner. Nothing was changed.'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
    IF EXISTS (SELECT 1 FROM public.employees WHERE anonymised_at IS NOT NULL) THEN
        RAISE EXCEPTION 'migration 00181 Down would erase the marker of people anonymised from the panel. Roll the binary back instead and leave the column (deploy/README.md, Q13). Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

ALTER TABLE public.employees DROP CONSTRAINT employees_anonymised_stays_archived;
ALTER TABLE public.employees DROP COLUMN anonymised_at;
