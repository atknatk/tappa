-- 00179 -- M17-54 (docs/plan/m17-ik.md M17-54, S3 "yes"; the user's U8 of 2026-12-26; ADR 0054 D1): on a business the
-- operator marked connected to its RMS (00166's tenants.rms_connected_at), the database refuses the panel's write of a
-- field /v1 writes, on a row /v1 can reach (an external_ref). The Go gates (internal/domain/tenant/rmsowned.go) refuse
-- first; this is the belt behind them, in 00132's pattern: against a binary that forgets its gate (ADR 0037 §5, Threat
-- 2), not against a compromised tappa_app, which can set the source marker itself.
--
-- NORMATIVE SOURCES: the M17-54 card (choices 1-9, S3); 00132 (the belt's shape: INVOKER, bound to NEW.tenant_id, the
-- transaction-local markers, 42501); 00166 (the mark); M17-44b's K-b (the belt runs for tappa_app alone).
--
-- THE CLOSED FIELDS, field by field (the card's table), each on a CONNECTED business and a row WITH A REF:
--   employees            employment_type, registration_status, fixed_hours, standard_hours_per_day, hire_date --
--                        refused when one REALLY changes (IS DISTINCT FROM; SetEmployeeEmployment writes every card
--                        column on each save, and a change of the position alone must pass);
--                        location_id -- refused when it changes to a venue that HAS a ref (the RMS places a person
--                        there with locationRef); a venue with no ref, NULL (a removed venue's ON DELETE) and the same
--                        venue pass (choice 3: the department at the same venue stays the panel's);
--   employee_pay_periods every INSERT and UPDATE of a person with a ref (the dated pay type is /v1's putPayType);
--   locations            name, when it changes (PutVenueTx names it); the evidence, the shift, the Wi-Fi and the
--                        removal are the panel's (/v1 names none of them).
-- OPEN, by not being named: termination_date and the archive, the name and the address of a person (U8-a), day_cutoff,
-- the position, the company, the default pay type, every ref (U8-c: the owner removing a ref returns the row to the
-- panel -- UPDATE OF external_ref alone fires nothing here), and every INSERT of employees and locations (the panel's
-- add opens a row with no ref).
--
-- WHO PASSES. The /v1 write runner ('api') and a migration ('migration') -- the source marker
-- current_setting('tappa.admin_actor_source', true), with no panel actor beside it -- pass. Every other writer is
-- refused on a connected row with a ref: a panel actor and a write with no marker alike
-- (fail-closed: the venue save names no actor, and no marker is not read as a system write). A business with no mark
-- and a row with no ref are never refused.
-- THE ROLE. The belts run for tappa_app ALONE (current_user; INVOKER, so the writer) -- M17-44b's K-b. The owner role,
-- the superuser and the definers are the maintenance path (a hand-written fix of a connected row needs no trigger
-- dance), and none of them is the binary this belt watches. Named cost: a hand-written change as the owner is not
-- refused here.
--
-- THE UNIT ROW IS NOT BELTED (named): employee_unit_assignments is append-only and Staff.Move writes its row from the
-- profile it has just updated in the same transaction, so the profile's location_id is where a forgotten move gate
-- meets this belt. A writer that inserted a unit row alone, at another venue than the profile's, would not be.
--
-- THE RACE (choice 6, S1: a named cost, no FOR SHARE). Each belt reads the mark with a plain SELECT in the row's own
-- statement: a mark the operator commits after that statement lets that one write commit; the next is refused, and
-- the RMS's next PUT writes the field again (`dc kararı` 10 (i), "replaces"). The ref is the row's own (OLD or NEW,
-- so "remove the ref and edit in one statement" is caught); a venue's ref and a pay period's person are plain reads.
--
-- THE ORDERING (goose without -allow-missing): 00176 (M17-47) and 00177-00178 (M17-44b) are reserved below this
-- number and are on no branch yet; this file can reach a database only after those three have, or after they are
-- renumbered above it (deploy/README.md, "Migration numarası ayırma tablosu").
--
-- SECURITY INVOKER written out, owned by tappa_owner, search_path pinned, EXECUTE in the owner alone (T138's shape): a
-- trigger fires without an EXECUTE check (00061, measured), and runs as the writer.
--
-- lock_timeout 1 s, THE FIRST STATEMENT (00054's rule): CREATE TRIGGER takes SHARE ROW EXCLUSIVE on employees,
-- employee_pay_periods and locations until the commit -- every panel write and activation of employees waits; a tap's
-- read and its FOR KEY SHARE do not. Behind a long transaction the file gives up instead of queueing everyone behind it.

-- +goose Up
SET LOCAL lock_timeout = '1s';

-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_catalog.pg_proc
                WHERE proname IN ('employees_follow_the_connected_system', 'employee_pay_periods_follow_the_connected_system',
                                  'locations_follow_the_connected_system')) THEN
        RAISE EXCEPTION 'migration 00179 (M17-54) creates the connected system''s belts, and one of their functions is already there. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_attribute
                    WHERE attrelid = 'public.tenants'::pg_catalog.regclass AND attname = 'rms_connected_at' AND NOT attisdropped) THEN
        RAISE EXCEPTION 'migration 00179 (M17-54) follows 00166: tenants.rms_connected_at is not there. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    -- 00126's guard, again: a role or database default of either marker would hand every session a standing actor or
    -- source, and the belt would read a standing 'api' as the transaction's (fail-open).
    IF EXISTS (SELECT 1 FROM pg_catalog.pg_db_role_setting AS s, pg_catalog.unnest(s.setconfig) AS c(kv)
                WHERE pg_catalog.lower(pg_catalog.split_part(c.kv, '=', 1)) IN ('tappa.admin_actor', 'tappa.admin_actor_source')) THEN
        RAISE EXCEPTION 'migration 00179 (M17-54): a role or database default (ALTER ROLE / ALTER DATABASE ... SET) names the actor marker or its source; every session would carry a standing marker and the belt would pass on it. Reset it, then migrate again. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

-- --------------------------------------------------------------------------------- 1. employees --
-- +goose StatementBegin
CREATE FUNCTION public.employees_follow_the_connected_system()
    RETURNS trigger
    LANGUAGE plpgsql
    SECURITY INVOKER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_connected boolean;
    v_venue_ref text;
BEGIN
    IF TG_WHEN <> 'BEFORE' OR TG_LEVEL <> 'ROW' OR TG_OP <> 'UPDATE'
       OR TG_RELID <> 'public.employees'::pg_catalog.regclass THEN
        RAISE EXCEPTION 'employees_follow_the_connected_system: bound to a table or an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF current_user <> 'tappa_app' THEN
        RETURN NEW;
    END IF;
    IF NEW.employment_type IS NOT DISTINCT FROM OLD.employment_type
       AND NEW.registration_status IS NOT DISTINCT FROM OLD.registration_status
       AND NEW.fixed_hours IS NOT DISTINCT FROM OLD.fixed_hours
       AND NEW.standard_hours_per_day IS NOT DISTINCT FROM OLD.standard_hours_per_day
       AND NEW.hire_date IS NOT DISTINCT FROM OLD.hire_date
       AND NEW.location_id IS NOT DISTINCT FROM OLD.location_id THEN
        RETURN NEW;
    END IF;
    IF NULLIF(pg_catalog.current_setting('tappa.admin_actor', true), '') IS NULL
       AND NULLIF(pg_catalog.current_setting('tappa.admin_actor_source', true), '') IN ('api', 'migration') THEN
        RETURN NEW;
    END IF;
    SELECT t.rms_connected_at IS NOT NULL INTO v_connected
      FROM public.tenants AS t
     WHERE t.id = NEW.tenant_id;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'a field the connected system may write needs the business''s row, and it cannot be read in this context'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
    IF NOT v_connected THEN
        RETURN NEW;
    END IF;
    IF NEW.employment_type IS DISTINCT FROM OLD.employment_type
       OR NEW.registration_status IS DISTINCT FROM OLD.registration_status
       OR NEW.fixed_hours IS DISTINCT FROM OLD.fixed_hours
       OR NEW.standard_hours_per_day IS DISTINCT FROM OLD.standard_hours_per_day
       OR NEW.hire_date IS DISTINCT FROM OLD.hire_date THEN
        RAISE EXCEPTION 'this employee''s employment fields come from the business''s connected system; the panel does not write them'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
    IF NEW.location_id IS NOT NULL AND NEW.location_id IS DISTINCT FROM OLD.location_id THEN
        SELECT l.external_ref INTO v_venue_ref
          FROM public.locations AS l
         WHERE l.id = NEW.location_id
           AND l.tenant_id = NEW.tenant_id;
        IF v_venue_ref IS NOT NULL THEN
            RAISE EXCEPTION 'this employee''s placement at a venue with a ref comes from the business''s connected system; the panel does not write it'
                USING ERRCODE = 'insufficient_privilege';
        END IF;
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION public.employees_follow_the_connected_system() FROM PUBLIC;

-- The name sorts before employees_own_card_on_update (00132): PostgreSQL fires a table's BEFORE triggers in name order,
-- so the connected system's refusal comes first (choice 8: the row's fact, not the actor's).
CREATE TRIGGER employees_connected_system_fields
    BEFORE UPDATE OF employment_type, registration_status, fixed_hours, standard_hours_per_day, hire_date, location_id
    ON public.employees
    FOR EACH ROW
    WHEN (OLD.external_ref IS NOT NULL OR NEW.external_ref IS NOT NULL)
    EXECUTE FUNCTION public.employees_follow_the_connected_system();

-- ---------------------------------------------------------------------- 2. employee_pay_periods --
-- +goose StatementBegin
CREATE FUNCTION public.employee_pay_periods_follow_the_connected_system()
    RETURNS trigger
    LANGUAGE plpgsql
    SECURITY INVOKER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_connected boolean;
    v_ref       text;
BEGIN
    IF TG_WHEN <> 'BEFORE' OR TG_LEVEL <> 'ROW' OR TG_OP NOT IN ('INSERT', 'UPDATE')
       OR TG_RELID <> 'public.employee_pay_periods'::pg_catalog.regclass THEN
        RAISE EXCEPTION 'employee_pay_periods_follow_the_connected_system: bound to a table or an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF current_user <> 'tappa_app' THEN
        RETURN NEW;
    END IF;
    IF NULLIF(pg_catalog.current_setting('tappa.admin_actor', true), '') IS NULL
       AND NULLIF(pg_catalog.current_setting('tappa.admin_actor_source', true), '') IN ('api', 'migration') THEN
        RETURN NEW;
    END IF;
    SELECT t.rms_connected_at IS NOT NULL INTO v_connected
      FROM public.tenants AS t
     WHERE t.id = NEW.tenant_id;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'a pay period the connected system may write needs the business''s row, and it cannot be read in this context'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
    IF NOT v_connected THEN
        RETURN NEW;
    END IF;
    SELECT e.external_ref INTO v_ref
      FROM public.employees AS e
     WHERE e.id = NEW.employee_id
       AND e.tenant_id = NEW.tenant_id;
    IF v_ref IS NOT NULL THEN
        RAISE EXCEPTION 'this employee''s pay type comes from the business''s connected system; the panel does not write it'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION public.employee_pay_periods_follow_the_connected_system() FROM PUBLIC;

-- The name sorts before employee_pay_periods_own_card (00132), for the reason above.
CREATE TRIGGER employee_pay_periods_connected_system
    BEFORE INSERT OR UPDATE ON public.employee_pay_periods
    FOR EACH ROW
    EXECUTE FUNCTION public.employee_pay_periods_follow_the_connected_system();

-- --------------------------------------------------------------------------------- 3. locations --
-- +goose StatementBegin
CREATE FUNCTION public.locations_follow_the_connected_system()
    RETURNS trigger
    LANGUAGE plpgsql
    SECURITY INVOKER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_connected boolean;
BEGIN
    IF TG_WHEN <> 'BEFORE' OR TG_LEVEL <> 'ROW' OR TG_OP <> 'UPDATE'
       OR TG_RELID <> 'public.locations'::pg_catalog.regclass THEN
        RAISE EXCEPTION 'locations_follow_the_connected_system: bound to a table or an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF current_user <> 'tappa_app' OR NEW.name IS NOT DISTINCT FROM OLD.name THEN
        RETURN NEW;
    END IF;
    IF NULLIF(pg_catalog.current_setting('tappa.admin_actor', true), '') IS NULL
       AND NULLIF(pg_catalog.current_setting('tappa.admin_actor_source', true), '') IN ('api', 'migration') THEN
        RETURN NEW;
    END IF;
    SELECT t.rms_connected_at IS NOT NULL INTO v_connected
      FROM public.tenants AS t
     WHERE t.id = NEW.tenant_id;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'a venue name the connected system may write needs the business''s row, and it cannot be read in this context'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
    IF v_connected THEN
        RAISE EXCEPTION 'this venue''s name comes from the business''s connected system; the panel does not write it'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION public.locations_follow_the_connected_system() FROM PUBLIC;

CREATE TRIGGER locations_connected_system_name
    BEFORE UPDATE OF name ON public.locations
    FOR EACH ROW
    WHEN (OLD.external_ref IS NOT NULL OR NEW.external_ref IS NOT NULL)
    EXECUTE FUNCTION public.locations_follow_the_connected_system();

-- +goose Down
-- The belts write no row, so their removal loses nothing: the Go gates stay. lock_timeout first; the trigger drops
-- take ACCESS EXCLUSIVE on the three tables until the commit.
SET LOCAL lock_timeout = '1s';

DROP TRIGGER locations_connected_system_name ON public.locations;
DROP FUNCTION public.locations_follow_the_connected_system();
DROP TRIGGER employee_pay_periods_connected_system ON public.employee_pay_periods;
DROP FUNCTION public.employee_pay_periods_follow_the_connected_system();
DROP TRIGGER employees_connected_system_fields ON public.employees;
DROP FUNCTION public.employees_follow_the_connected_system();
