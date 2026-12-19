-- 00137 -- M17-07 (ADR 0052 K3, HR-REF §1.2.3's "safety net at the persistence layer"; docs/plan/m17-ik.md M17-07
-- and its kart düzeltmesi): the archive's safety net on employees -- a status that enters 'deactivated' carries a
-- termination date, a status that leaves it carries none -- and, on the same two transitions, the self-card check.
--
-- NORMATIVE SOURCES: the M17-07 card (its "Güvenlik ağı tetikleyicisi" item and its trap on UPDATE OF); the
-- state.md hand-off ("M17'ye devralınan", M17-07: the self-card check runs only on transitions of 'deactivated'
-- -- the activation writes status with no actor, invites.sql's ConsumeInviteAndActivate); 00132 (the self-card
-- belt, whose actor rule this file repeats word for word); ADR 0052's "M17-05 uygulama notu" item 4 (the marker).
--
-- 1. THE SAFETY NET (HR-REF §1.2.3; ADR 0052 K3). Whatever path writes the status -- the panel's archive, the /v1
--    deactivation (K-25), a hand-written repair -- the same transaction:
--      * status ENTERS 'deactivated' and termination_date is NULL -> it is stamped with TODAY IN THE BUSINESS'S
--        ZONE (tenants.timezone, the transaction's now()). A supplied date stands. The /v1 deactivation supplies
--        none; the panel's archive supplies its form's date (and names the column -- see 2).
--      * status LEAVES 'deactivated' -> termination_date is cleared, and the new status must be 'invited'
--        (23514, CONSTRAINT employees_unarchive_returns_to_invited): unarchiving brings a person back through a NEW
--        activation (ADR 0052 K3's sub-decision -- 'active' is written by the invitation's consumption alone, Q59),
--        so no path leaves 'deactivated' for 'active'.
--    An INSERT is not a transition and is not here: no product statement inserts a 'deactivated' row
--    (CreateEmployee and CreateEmployeeFromAPI do not name status; the schema's DEFAULT is 'invited').
--    THE ZONE is read as the writer (SECURITY INVOKER: tappa_app reads its own business's row under RLS); a row it
--    cannot read -- a context that is not NEW.tenant_id's -- is a refusal (55000), never a UTC guess: the date is a
--    payroll fact (HR-REF §1.2.3's inclusion predicate) and a wrong day is silent.
--
-- 2. THE SELF-CARD CHECK, ON THE SAME TWO TRANSITIONS (the card's trap, option 1 -- orchestrator decision
--    2026-12-15). A BEFORE UPDATE OF trigger runs only for the columns in the statement's SET list: when this file
--    stamps termination_date for a `SET status = 'deactivated'` that does not name it, 00132's
--    employees_own_card_on_update does not fire, and a linked manager's self-deactivation would pass the database.
--    So this function repeats 00132's rule on a row linked to a login (OLD's or NEW's admin_user_id):
--      refused (42501) when neither the actor marker nor its source is set, when both are, when the
--      source is not 'api' or 'migration', when the actor is not an active admin_users row of NEW.tenant_id, and
--      when the actor IS the row's linked login and its role is not 'owner' (ADR 0037: an owner may).
--    It runs on the two transitions of 'deactivated' and on NO other status change: the activation
--    (invited -> active, ConsumeInviteAndActivate) writes status with no actor, and a linked manager's own row must
--    still activate (M17-49's activation test). An unlinked row never enters the check -- every row today but the
--    linked ones, the seed's, the sandbox's.
--    It is an ATTRIBUTION, not an authentication (00132, Q84): a belt against a binary that forgets its gate
--    (ADR 0037 §5, Threat 2), not against a compromised tappa_app.
--
-- THE WHEN: (OLD.status = 'deactivated') IS DISTINCT FROM (NEW.status = 'deactivated') -- exactly the two
-- transitions; a statement that names status and keeps it, and invited <-> active, never enter the function.
-- TRIGGER ORDER: BEFORE row triggers fire in name order; employees_archive_safety_net sorts before
-- employees_directory_clock (00037) and 00132's employees_own_card_on_update, so both see the stamped NEW.
--
-- SECURITY INVOKER written out, owned by tappa_owner, search_path pinned, EXECUTE in the owner alone (T138's
-- shape): a trigger fires without an EXECUTE check (00061, measured).
--
-- THE MAINTENANCE PATH (named, 00132's): the net runs for the superuser and tappa_owner too. A hand-written
-- transition of a LINKED row names its source ('migration' is a migration's); otherwise it disables the one trigger,
-- writes, enables it and checks pg_trigger.tgenabled = 'O' before COMMIT (deploy/README.md, "M17-07").
--
-- lock_timeout 1 s, THE FIRST STATEMENT (00054's rule; employees is the hot table, CLAUDE.md §6): CREATE TRIGGER
-- takes SHARE ROW EXCLUSIVE on employees until the commit -- every activation and panel write of employees waits, a
-- tap's read does not. Behind a long transaction the file gives up instead of queueing everyone behind itself.

-- +goose Up
SET LOCAL lock_timeout = '1s';

-- +goose StatementBegin
DO $$
BEGIN
    IF pg_catalog.to_regprocedure('public.employees_archive_safety_net()') IS NOT NULL THEN
        RAISE EXCEPTION 'migration 00137 (M17-07) creates the archive''s safety net, and it is already there. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_attribute
                    WHERE attrelid = 'public.employees'::pg_catalog.regclass AND attname = 'termination_date' AND NOT attisdropped)
       OR NOT EXISTS (SELECT 1 FROM pg_catalog.pg_attribute
                       WHERE attrelid = 'public.employees'::pg_catalog.regclass AND attname = 'admin_user_id' AND NOT attisdropped) THEN
        RAISE EXCEPTION 'migration 00137 (M17-07) follows 00124 and 00129: employees.termination_date or employees.admin_user_id is not there. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    -- 00126's guard, again: a role or database default of either marker would hand every session a standing actor
    -- (or source), and the check would read it as the transaction's (fail-open).
    IF EXISTS (SELECT 1 FROM pg_catalog.pg_db_role_setting AS s, pg_catalog.unnest(s.setconfig) AS c(kv)
                WHERE pg_catalog.lower(pg_catalog.split_part(c.kv, '=', 1)) IN ('tappa.admin_actor', 'tappa.admin_actor_source')) THEN
        RAISE EXCEPTION 'migration 00137 (M17-07): a role or database default (ALTER ROLE / ALTER DATABASE ... SET) names the actor marker or its source; every session would carry a standing actor and the check would pass on it. Reset it, then migrate again. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION public.employees_archive_safety_net()
    RETURNS trigger
    LANGUAGE plpgsql
    SECURITY INVOKER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_entering boolean;
    v_leaving  boolean;
    v_actor    uuid;
    v_source   text;
    v_role     text;
    v_zone     text;
BEGIN
    IF TG_WHEN <> 'BEFORE' OR TG_LEVEL <> 'ROW' OR TG_OP <> 'UPDATE'
       OR TG_RELID <> 'public.employees'::pg_catalog.regclass THEN
        RAISE EXCEPTION 'employees_archive_safety_net: bound to a table or an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    v_entering := NEW.status = 'deactivated' AND OLD.status IS DISTINCT FROM 'deactivated';
    v_leaving := OLD.status = 'deactivated' AND NEW.status IS DISTINCT FROM 'deactivated';
    IF NOT v_entering AND NOT v_leaving THEN
        -- The WHEN keeps every other write out; a binding without it changes nothing.
        RETURN NEW;
    END IF;
    IF v_leaving AND NEW.status IS DISTINCT FROM 'invited' THEN
        RAISE EXCEPTION 'an archived employee comes back as invited and activates again; % is not written by unarchiving', NEW.status
            USING ERRCODE = 'check_violation', CONSTRAINT = 'employees_unarchive_returns_to_invited';
    END IF;

    -- 2. The self-card check, 00132's rule, on a linked row.
    IF OLD.admin_user_id IS NOT NULL OR NEW.admin_user_id IS NOT NULL THEN
        v_actor := NULLIF(pg_catalog.current_setting('tappa.admin_actor', true), '')::uuid;
        v_source := NULLIF(pg_catalog.current_setting('tappa.admin_actor_source', true), '');
        IF v_actor IS NULL AND v_source IS NULL THEN
            RAISE EXCEPTION 'archiving or unarchiving a linked employee row needs a panel actor or a system source, and neither is set'
                USING ERRCODE = 'insufficient_privilege';
        END IF;
        IF v_actor IS NOT NULL AND v_source IS NOT NULL THEN
            RAISE EXCEPTION 'archiving or unarchiving a linked employee row names both a panel actor and a system source'
                USING ERRCODE = 'insufficient_privilege';
        END IF;
        IF v_source IS NOT NULL THEN
            IF v_source NOT IN ('api', 'migration') THEN
                RAISE EXCEPTION 'archiving or unarchiving a linked employee row names an unknown system source'
                    USING ERRCODE = 'insufficient_privilege';
            END IF;
        ELSE
            SELECT a.role INTO v_role
              FROM public.admin_users AS a
             WHERE a.id = v_actor
               AND a.tenant_id = NEW.tenant_id
               AND a.status = 'active';
            IF NOT FOUND THEN
                RAISE EXCEPTION 'archiving or unarchiving a linked employee row needs an active manager login of its own business as the actor'
                    USING ERRCODE = 'insufficient_privilege';
            END IF;
            IF v_role <> 'owner' AND (v_actor = NEW.admin_user_id OR v_actor = OLD.admin_user_id) THEN
                RAISE EXCEPTION 'a manager cannot archive or unarchive their own employee row'
                    USING ERRCODE = 'insufficient_privilege';
            END IF;
        END IF;
    END IF;

    -- 1. The safety net.
    IF v_leaving THEN
        NEW.termination_date := NULL;
    ELSIF NEW.termination_date IS NULL THEN
        SELECT t.timezone INTO v_zone
          FROM public.tenants AS t
         WHERE t.id = NEW.tenant_id;
        IF v_zone IS NULL THEN
            RAISE EXCEPTION 'archiving an employee stamps today in the business''s zone, and the business''s row cannot be read in this context'
                USING ERRCODE = 'object_not_in_prerequisite_state';
        END IF;
        NEW.termination_date := (pg_catalog.now() AT TIME ZONE v_zone)::date;
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION public.employees_archive_safety_net() FROM PUBLIC;

CREATE TRIGGER employees_archive_safety_net
    BEFORE UPDATE OF status ON public.employees
    FOR EACH ROW
    WHEN ((OLD.status = 'deactivated') IS DISTINCT FROM (NEW.status = 'deactivated'))
    EXECUTE FUNCTION public.employees_archive_safety_net();

-- +goose Down
-- The net is dropped whatever the data (the card's migration table: "tetikleyiciyi düşürür"): the dates it wrote
-- stay on their rows, and a status written after the Down is the application's alone again. lock_timeout first:
-- DROP TRIGGER takes ACCESS EXCLUSIVE on employees.
SET LOCAL lock_timeout = '1s';

DROP TRIGGER employees_archive_safety_net ON public.employees;
DROP FUNCTION public.employees_archive_safety_net();
