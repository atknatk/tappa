-- 00132 -- M17-49 (ADR 0037 §4 "Bağ izi", §10 T148-1; docs/plan/m17-ik.md M17-49, "Bağ izi" and "M17 eki --
-- öz-kart kemeri", with the M17-05 hand-off note at its top): on employees, the link's database trail and the
-- self-card belt; on employee_pay_periods, the belt's third trigger.
--
-- NORMATIVE SOURCES: the M17-49 card; docs/plan/m17-ik.md M17-05 ("Öz-kart alanları": the protected fields)
-- and its "Denetim turu 1" note; docs/adr/0052-ik-modulu.md "M17-05 uygulama notu" item 4 (the actor marker)
-- and "M17-49 uygulama notu"; 00126 (the actor's shape: INVOKER, bound to NEW.tenant_id, fail-closed).
--
-- 1. THE LINK'S TRAIL (ADR 0037 §4). Two AFTER triggers write one audit_log row per change of
--    employees.admin_user_id -- the old and the new value, actor_id NULL (the row says WHAT changed; the
--    application writes the actor's own row beside it, M17-51). AFTER INSERT ... WHEN (NEW.admin_user_id IS
--    NOT NULL) and AFTER UPDATE OF admin_user_id ... WHEN (OLD.admin_user_id IS DISTINCT FROM NEW.
--    admin_user_id): one INSERT OR UPDATE trigger cannot be written -- PostgreSQL refuses OLD in an INSERT
--    trigger's WHEN (measured, ADR 0037 §4). The row is audit_log's: append-only for every role (00005's
--    tappa_forbid_mutation, 00021's TRUNCATE guard), tappa_app may insert six columns and nothing else
--    (00053) -- so the trail cannot be deleted or rewritten (TestManagerLink00132_TheTrailStaysAndCannotBeDeleted).
--    The body runs as the writer (INVOKER): tappa_app's insert into its own tenant's audit_log, under RLS.
--
-- 2. THE SELF-CARD BELT (M17 addition; ADR 0052, M17-05's protected list). A manager login linked to
--    an employee row may not change that row's protected card fields: fixed_hours, standard_hours_per_day
--    (the user's decision of 2026-12-12: with no fixed hours it is the leave day's value -- internal/domain/
--    workweek's Contract), employment_type, registration_status, hire_date, termination_date, day_cutoff on
--    employees, and the person's dated pay
--    type (employee_pay_periods). They move overtime, eligibility or the replay of the past (M17-51's ADR 0037
--    note, item 7). An owner may (ADR 0037 §2's owner default).
--    THE ACTOR is the transaction-local marker current_setting('tappa.admin_actor', true) -- internal/adminauth's
--    one helper writes it from a verified session (redline R5d) -- or, for a system writer, the source marker
--    current_setting('tappa.admin_actor_source', true): the /v1 write runner ('api') or a migration
--    ('migration'). It is an ATTRIBUTION, not an authentication (00097's tappa.plan_changed_by, Q84): this is
--    a belt against a binary that forgets its gate (ADR 0037 §5, Threat 2), not against a compromised
--    tappa_app (Threat 1), which can set the marker itself. FAIL-CLOSED: the belt never reads "no marker" as a
--    system write. It refuses (42501) when
--      * neither the actor nor the source is set,
--      * both are set,
--      * the source is not one of the two known writers,
--      * the actor is not an active (status = 'active') admin_users row of NEW.tenant_id -- the row's own
--        business, never current_setting('app.tenant_id'): the marker carries no tenant and a transaction's
--        context can be changed after the mark (the M17-05 note). tappa_app cannot read unlinked_at (M17-03's
--        measurement): a session's actor is not unlinked, and a refused identity has no session,
--      * the actor is the login the row is linked to -- OLD's or NEW's, so "unlink and edit in one statement"
--        is caught too -- and its role is not 'owner'.
--    ON employees, TWO triggers (one cannot be written -- the INSERT/OLD rule above; a subquery in WHEN is
--    refused too):
--      BEFORE INSERT ... WHEN (NEW.admin_user_id IS NOT NULL)
--      BEFORE UPDATE OF fixed_hours, standard_hours_per_day, employment_type, registration_status, hire_date,
--             termination_date, day_cutoff ... WHEN (OLD.admin_user_id IS NOT NULL OR NEW.admin_user_id IS NOT NULL)
--    so an unlinked row never enters the function -- the seed's, the sandbox's, a worker's INSERT, every row
--    today -- and neither does a write that names no protected column: the activation tap's status and
--    activated_at (db/queries/invites.sql's ConsumeEmployeeInvite, locked by invitequeue.sql's FOR SHARE), a
--    deactivation, a move, an address. Inside, a field counts only when it REALLY changes (IS DISTINCT FROM;
--    on an INSERT, a value other than the one the column is born with): SetEmployeeEmployment writes every card
--    column on each save, and a linked manager editing only another field would otherwise be refused.
--    ON employee_pay_periods, ONE trigger, BEFORE INSERT OR UPDATE, every row: the table has no link column,
--    so no WHEN can keep a write out -- the function reads the person's link itself and the fail-closed rule
--    holds for EVERY writer (no seed or sandbox exemption; neither writes a period -- measured, the card's
--    writer list). The link and the actor's role are read in ONE statement with FOR SHARE OF the employee row
--    (TOCTOU: a link written meanwhile waits for this transaction, or is seen). A race with a role change is
--    accepted (ADR 0037 §4: both acts are the owner's). No DELETE arm: tappa_app holds no DELETE on the table.
--
-- SECURITY INVOKER written out, owned by tappa_owner, search_path pinned, EXECUTE in the owner alone (T138's
-- shape): a trigger fires without an EXECUTE check (00061, measured), and runs as the writer.
--
-- THE MAINTENANCE PATH (named): the belts run for the superuser and tappa_owner too. A migration names its
-- source ('migration'); a hand-written change of a linked row's protected field (or of a pay period) cannot --
-- redline R5d keeps the source marker to the /v1 runner and the migrations -- so it takes 00126's path: in one
-- transaction it disables the one trigger, writes, enables it and checks pg_trigger.tgenabled = 'O' before COMMIT
-- (deploy/README.md, "M17-49").
--
-- lock_timeout 1 s, THE FIRST STATEMENT (00054's rule): CREATE TRIGGER takes SHARE ROW EXCLUSIVE on employees
-- and on employee_pay_periods until the commit -- every activation and panel write of employees waits, a tap's
-- read does not. Behind a long transaction the file gives up instead of queueing everyone behind itself.

-- +goose Up
SET LOCAL lock_timeout = '1s';

-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_catalog.pg_proc
                WHERE proname IN ('employees_record_the_manager_link', 'employees_belt_the_own_card',
                                  'employee_pay_periods_belt_the_own_card')) THEN
        RAISE EXCEPTION 'migration 00132 (M17-49) creates the link''s trail and the self-card belt, and one of their functions is already there. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_attribute
                    WHERE attrelid = 'public.employees'::pg_catalog.regclass AND attname = 'admin_user_id' AND NOT attisdropped)
       OR pg_catalog.to_regclass('public.employee_pay_periods') IS NULL THEN
        RAISE EXCEPTION 'migration 00132 (M17-49) follows 00129 and 00123: employees.admin_user_id or employee_pay_periods is not there. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    -- 00126's guard, again: a role or database default of either marker would hand every session a standing
    -- actor or source, and the belt would read it as the transaction's (fail-open).
    IF EXISTS (SELECT 1 FROM pg_catalog.pg_db_role_setting AS s, pg_catalog.unnest(s.setconfig) AS c(kv)
                WHERE pg_catalog.lower(pg_catalog.split_part(c.kv, '=', 1)) IN ('tappa.admin_actor', 'tappa.admin_actor_source')) THEN
        RAISE EXCEPTION 'migration 00132 (M17-49): a role or database default (ALTER ROLE / ALTER DATABASE ... SET) names the actor marker or its source; every session would carry a standing actor and the belt would pass on it. Reset it, then migrate again. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

-- ------------------------------------------------------------------------------- 1. the trail --
-- +goose StatementBegin
CREATE FUNCTION public.employees_record_the_manager_link()
    RETURNS trigger
    LANGUAGE plpgsql
    SECURITY INVOKER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_from uuid;
BEGIN
    IF TG_WHEN <> 'AFTER' OR TG_LEVEL <> 'ROW' OR TG_OP NOT IN ('INSERT', 'UPDATE')
       OR TG_RELID <> 'public.employees'::pg_catalog.regclass THEN
        RAISE EXCEPTION 'employees_record_the_manager_link: bound to a table or an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF TG_OP = 'UPDATE' THEN
        v_from := OLD.admin_user_id;
    END IF;
    INSERT INTO public.audit_log (tenant_id, actor_id, action, target, detail)
    VALUES (NEW.tenant_id, NULL, 'employee.manager_link_changed', NEW.id::text,
            pg_catalog.jsonb_build_object('from', v_from, 'to', NEW.admin_user_id));
    RETURN NULL;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION public.employees_record_the_manager_link() FROM PUBLIC;

CREATE TRIGGER employees_manager_link_born
    AFTER INSERT ON public.employees
    FOR EACH ROW
    WHEN (NEW.admin_user_id IS NOT NULL)
    EXECUTE FUNCTION public.employees_record_the_manager_link();

CREATE TRIGGER employees_manager_link_changed
    AFTER UPDATE OF admin_user_id ON public.employees
    FOR EACH ROW
    WHEN (OLD.admin_user_id IS DISTINCT FROM NEW.admin_user_id)
    EXECUTE FUNCTION public.employees_record_the_manager_link();

-- ------------------------------------------------------------------ 2. the belt on employees --
-- +goose StatementBegin
CREATE FUNCTION public.employees_belt_the_own_card()
    RETURNS trigger
    LANGUAGE plpgsql
    SECURITY INVOKER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_actor  uuid;
    v_source text;
    v_role   text;
BEGIN
    IF TG_WHEN <> 'BEFORE' OR TG_LEVEL <> 'ROW' OR TG_OP NOT IN ('INSERT', 'UPDATE')
       OR TG_RELID <> 'public.employees'::pg_catalog.regclass THEN
        RAISE EXCEPTION 'employees_belt_the_own_card: bound to a table or an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    -- Only a protected field that really changes is the belt's business: on an UPDATE against the row's
    -- old value, on an INSERT against the value the column is born with (00064, 00124: NULL, 0 fixed hours,
    -- an 8-hour standard day).
    IF TG_OP = 'UPDATE' THEN
        IF NEW.fixed_hours IS NOT DISTINCT FROM OLD.fixed_hours
           AND NEW.standard_hours_per_day IS NOT DISTINCT FROM OLD.standard_hours_per_day
           AND NEW.employment_type IS NOT DISTINCT FROM OLD.employment_type
           AND NEW.registration_status IS NOT DISTINCT FROM OLD.registration_status
           AND NEW.hire_date IS NOT DISTINCT FROM OLD.hire_date
           AND NEW.termination_date IS NOT DISTINCT FROM OLD.termination_date
           AND NEW.day_cutoff IS NOT DISTINCT FROM OLD.day_cutoff THEN
            RETURN NEW;
        END IF;
    ELSIF NEW.fixed_hours IS NOT DISTINCT FROM 0
          AND NEW.standard_hours_per_day IS NOT DISTINCT FROM 8
          AND NEW.employment_type IS NULL
          AND NEW.registration_status IS NULL
          AND NEW.hire_date IS NULL
          AND NEW.termination_date IS NULL
          AND NEW.day_cutoff IS NULL THEN
        RETURN NEW;
    END IF;

    v_actor := NULLIF(pg_catalog.current_setting('tappa.admin_actor', true), '')::uuid;
    v_source := NULLIF(pg_catalog.current_setting('tappa.admin_actor_source', true), '');
    IF v_actor IS NULL AND v_source IS NULL THEN
        RAISE EXCEPTION 'a protected card field of a linked employee row needs a panel actor or a system source, and neither is set'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
    IF v_actor IS NOT NULL AND v_source IS NOT NULL THEN
        RAISE EXCEPTION 'a protected card field of a linked employee row names both a panel actor and a system source'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
    IF v_source IS NOT NULL THEN
        IF v_source NOT IN ('api', 'migration') THEN
            RAISE EXCEPTION 'a protected card field of a linked employee row names an unknown system source'
                USING ERRCODE = 'insufficient_privilege';
        END IF;
        RETURN NEW;
    END IF;
    SELECT a.role INTO v_role
      FROM public.admin_users AS a
     WHERE a.id = v_actor
       AND a.tenant_id = NEW.tenant_id
       AND a.status = 'active';
    IF NOT FOUND THEN
        RAISE EXCEPTION 'a protected card field of a linked employee row needs an active manager login of its own business as the actor'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
    IF v_role <> 'owner'
       AND (v_actor = NEW.admin_user_id OR (TG_OP = 'UPDATE' AND v_actor = OLD.admin_user_id)) THEN
        RAISE EXCEPTION 'a manager cannot change the protected card fields of their own employee row'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION public.employees_belt_the_own_card() FROM PUBLIC;

CREATE TRIGGER employees_own_card_on_insert
    BEFORE INSERT ON public.employees
    FOR EACH ROW
    WHEN (NEW.admin_user_id IS NOT NULL)
    EXECUTE FUNCTION public.employees_belt_the_own_card();

CREATE TRIGGER employees_own_card_on_update
    BEFORE UPDATE OF fixed_hours, standard_hours_per_day, employment_type, registration_status, hire_date,
                     termination_date, day_cutoff
    ON public.employees
    FOR EACH ROW
    WHEN (OLD.admin_user_id IS NOT NULL OR NEW.admin_user_id IS NOT NULL)
    EXECUTE FUNCTION public.employees_belt_the_own_card();

-- ---------------------------------------------------------- 3. the belt on employee_pay_periods --
-- +goose StatementBegin
CREATE FUNCTION public.employee_pay_periods_belt_the_own_card()
    RETURNS trigger
    LANGUAGE plpgsql
    SECURITY INVOKER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_actor  uuid;
    v_source text;
    v_role   text;
    v_link   uuid;
BEGIN
    IF TG_WHEN <> 'BEFORE' OR TG_LEVEL <> 'ROW' OR TG_OP NOT IN ('INSERT', 'UPDATE')
       OR TG_RELID <> 'public.employee_pay_periods'::pg_catalog.regclass THEN
        RAISE EXCEPTION 'employee_pay_periods_belt_the_own_card: bound to a table or an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    v_actor := NULLIF(pg_catalog.current_setting('tappa.admin_actor', true), '')::uuid;
    v_source := NULLIF(pg_catalog.current_setting('tappa.admin_actor_source', true), '');
    IF v_actor IS NULL AND v_source IS NULL THEN
        RAISE EXCEPTION 'a pay period needs a panel actor or a system source, and neither is set'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
    IF v_actor IS NOT NULL AND v_source IS NOT NULL THEN
        RAISE EXCEPTION 'a pay period names both a panel actor and a system source'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
    IF v_source IS NOT NULL THEN
        IF v_source NOT IN ('api', 'migration') THEN
            RAISE EXCEPTION 'a pay period names an unknown system source'
                USING ERRCODE = 'insufficient_privilege';
        END IF;
        RETURN NEW;
    END IF;
    -- The person's link and the actor's role, one statement, the employee row held (TOCTOU).
    SELECT e.admin_user_id, a.role INTO v_link, v_role
      FROM public.employees AS e
      LEFT JOIN public.admin_users AS a
             ON a.id = v_actor AND a.tenant_id = NEW.tenant_id AND a.status = 'active'
     WHERE e.id = NEW.employee_id
       AND e.tenant_id = NEW.tenant_id
       FOR SHARE OF e;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'a pay period names an employee its writer cannot see'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
    IF v_role IS NULL THEN
        RAISE EXCEPTION 'a pay period needs an active manager login of its own business as the actor'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
    IF v_role <> 'owner' AND v_link = v_actor THEN
        RAISE EXCEPTION 'a manager cannot change the pay periods of their own employee row'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
    -- A row moved to another person (only the owner can: tappa_app may update pay_type and end_date alone)
    -- is checked against the person it left as well.
    IF TG_OP = 'UPDATE' AND (OLD.employee_id, OLD.tenant_id) IS DISTINCT FROM (NEW.employee_id, NEW.tenant_id) THEN
        SELECT e.admin_user_id INTO v_link
          FROM public.employees AS e
         WHERE e.id = OLD.employee_id
           AND e.tenant_id = OLD.tenant_id
           FOR SHARE OF e;
        IF v_role <> 'owner' AND v_link = v_actor THEN
            RAISE EXCEPTION 'a manager cannot change the pay periods of their own employee row'
                USING ERRCODE = 'insufficient_privilege';
        END IF;
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION public.employee_pay_periods_belt_the_own_card() FROM PUBLIC;

CREATE TRIGGER employee_pay_periods_own_card
    BEFORE INSERT OR UPDATE ON public.employee_pay_periods
    FOR EACH ROW
    EXECUTE FUNCTION public.employee_pay_periods_belt_the_own_card();

-- +goose Down
-- 🔴 A DOWN UNDER A LINK REFUSES (00129's Down and its reason): while an employee row is linked, the trail
-- and the belt that read the link stay. Locked first, in one statement: the trigger drops take ACCESS
-- EXCLUSIVE on employees and employee_pay_periods; only a role that sees every row may judge "no link"
-- (00082's guard).
SET LOCAL lock_timeout = '1s';

LOCK TABLE public.employees, public.employee_pay_periods IN ACCESS EXCLUSIVE MODE;

-- +goose StatementBegin
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_roles
                    WHERE rolname = current_user AND (rolsuper OR rolbypassrls)) THEN
        RAISE EXCEPTION 'migration 00132 Down: the running role is neither superuser nor BYPASSRLS; under FORCE ROW LEVEL SECURITY it would see no link. Run the migrations as tappa_owner. Nothing was changed.'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
    IF EXISTS (SELECT 1 FROM public.employees WHERE admin_user_id IS NOT NULL) THEN
        RAISE EXCEPTION 'migration 00132 Down: an employee row is linked to a manager login; the link''s trail and the self-card belt stay while one is. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

DROP TRIGGER employee_pay_periods_own_card ON public.employee_pay_periods;
DROP FUNCTION public.employee_pay_periods_belt_the_own_card();
DROP TRIGGER employees_own_card_on_update ON public.employees;
DROP TRIGGER employees_own_card_on_insert ON public.employees;
DROP FUNCTION public.employees_belt_the_own_card();
DROP TRIGGER employees_manager_link_changed ON public.employees;
DROP TRIGGER employees_manager_link_born ON public.employees;
DROP FUNCTION public.employees_record_the_manager_link();
