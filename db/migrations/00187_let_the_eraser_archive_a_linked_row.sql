-- 00187 -- Q13-S4 (the user's decision U3, 2026-12-26, "as proposed": narrow and bound to the request): a named
-- system source, 'erasure', that lets the business eraser archive a LINKED employee row -- and nothing else.
--
-- NORMATIVE SOURCES: U3; docs/adr/0037's "Q13-S4 notu" (the new named source); ADR 0051 §2.9 item 9 (the inventory:
-- employees.status -> 'deactivated' through the existing DeactivateEmployee path, the personal columns nulled);
-- 00132 (the self-card belt) and 00137 (the archive's safety net and its self-card check), whose rule this file
-- repeats word for word and widens by one arm each; 00185 (business_deletion_requests and its one-way state).
--
-- THE PROBLEM, MEASURED (git grep on this branch, every reader of the two markers). A linked row
-- (employees.admin_user_id, 00129) is archived by DeactivateEmployee: SET status = 'deactivated', deactivated_at,
-- termination_date. Two belts read the markers on that statement:
--   * 00137's employees_archive_safety_net (BEFORE UPDATE OF status, the 'deactivated' transitions): on a linked
--     row it refuses (42501) unless the actor marker or a known source ('api', 'migration') is set;
--   * 00132's employees_own_card_on_update (BEFORE UPDATE OF ... termination_date ...): the statement names
--     termination_date and the net has stamped it, so the protected field REALLY changes and the belt refuses the
--     same way.
-- The eraser has no panel actor and is not the /v1 runner. Every other reader stays as it is, because the eraser's
-- set does not reach it or must not:
--   * the personal columns of employees (full_name, first_name, last_name, employee_code, role, email,
--     external_ref): no trigger reads a marker on them (employees_directory_clock only stamps updated_at; 00179's
--     belt fires on the employment columns and location_id, never on external_ref);
--   * admin_user_id: the inventory does not unlink (the admin_users row stays, erased by identity_erase_member);
--     00135's owner arm refuses EVERY source and keeps doing so -- 'erasure' included;
--   * employee_personal_details (00123): no trigger reads a marker; whether its rows are nulled or deleted is the
--     lawyer's question and is not here;
--   * the actor-only belts (00126 scope, 00127 unit rows, 00142/00178 shift plan, 00144/00180 leave, 00147 voids,
--     00160 day cutoff, 00161/00176 week locks): they read the actor marker alone (or the 'api' DEFAULT), so a source
--     of 'erasure' meets "no actor" there and is refused as before;
--   * 00179's three connected-system belts: they let 'api' and 'migration' through and nothing else;
--   * 00133's manual-row check reads entered_by, never a marker; transactions stay append-only for every role.
--
-- THE ARM, ON THE TWO BELTS ALONE. With the source marker current_setting('tappa.admin_actor_source', true) =
-- 'erasure' and no actor beside it (both set is refused first, as before), each belt passes a linked row ONLY when
--   * the write ARCHIVES it -- an UPDATE whose status enters 'deactivated' (the net refuses the way back, the card
--     belt refuses an INSERT and a status that does not enter the archive), and on the card belt no protected field
--     but termination_date changes (the date the net stamps, or the one the statement names);
--   * the ROW'S OWN BUSINESS (NEW.tenant_id, never the transaction's context alone) has an APPROVED request that is
--     neither completed nor cancelled -- business_deletion_requests read as the writer, under RLS, FOR SHARE: a
--     context that is not the row's business sees no request and is refused; the operator's cancellation waits for
--     this transaction instead of slipping in between the check and the commit.
-- Refusals are 42501 with their own sentence and no id, as every other refusal of the two belts.
-- It is an ATTRIBUTION, not an authentication (00132, Q84): a belt against a binary that forgets its gate (ADR 0037
-- §5, Threat 2). The binary's one writer of the source (internal/domain/tenant/erasuresource.go, redline R5d) takes
-- the request id and re-checks the same predicate under FOR UPDATE in the same transaction before it sets the
-- marker. The eraser completes its request (completed_at) LAST: after that the arm refuses the transaction's
-- further archives.
--
-- SECURITY INVOKER, owner, search_path and EXECUTE are 00132's and 00137's: CREATE OR REPLACE keeps the owner and
-- the ACL, and each body is REVOKEd from PUBLIC again. No table, column or grant moves. tappa_app reads
-- business_deletion_requests (00185's SELECT) and may lock its rows (its UPDATE of completed_at, confirm_to and
-- confirm_attempts is the privilege FOR SHARE needs).
--
-- THE UP REFUSES (55000) when either live body is not the one 00132 / 00137 wrote (a migration between them and
-- this one changed it: rebase this file onto it), when business_deletion_requests is not there (00185 first), or
-- when a role or database default names a marker (00126's guard, again).
--
-- lock_timeout 1 s, THE FIRST STATEMENT (00054's rule; employees is the hot table, CLAUDE.md §6): CREATE OR
-- REPLACE FUNCTION takes no table lock, but the file keeps the rule of every file that touches the employees belts.

-- +goose Up
SET LOCAL lock_timeout = '1s';

-- +goose StatementBegin
DO $$
BEGIN
    IF pg_catalog.to_regclass('public.business_deletion_requests') IS NULL THEN
        RAISE EXCEPTION 'migration 00187 (Q13-S4) follows 00185: business_deletion_requests is not there. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF (SELECT pg_catalog.md5(p.prosrc) FROM pg_catalog.pg_proc p
         WHERE p.oid = pg_catalog.to_regprocedure('public.employees_belt_the_own_card()'))
         IS DISTINCT FROM '77b9a2244a62a14e2a6bd199d22c33e2'
       OR (SELECT pg_catalog.md5(p.prosrc) FROM pg_catalog.pg_proc p
            WHERE p.oid = pg_catalog.to_regprocedure('public.employees_archive_safety_net()'))
         IS DISTINCT FROM '13bdf8370d522326c44ff46a679f925c' THEN
        RAISE EXCEPTION 'migration 00187 (Q13-S4) replaces employees_belt_the_own_card as migration 00132 left it and employees_archive_safety_net as migration 00137 left it, and a live body is not that -- a migration between them and this one changed it; rebase this file onto it. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    -- 00126's guard, again: a role or database default of either marker would hand every session a standing
    -- actor or source -- a standing 'erasure' too -- and the belts would read it as the transaction's.
    IF EXISTS (SELECT 1 FROM pg_catalog.pg_db_role_setting AS s, pg_catalog.unnest(s.setconfig) AS c(kv)
                WHERE pg_catalog.lower(pg_catalog.split_part(c.kv, '=', 1)) IN ('tappa.admin_actor', 'tappa.admin_actor_source')) THEN
        RAISE EXCEPTION 'migration 00187 (Q13-S4): a role or database default (ALTER ROLE / ALTER DATABASE ... SET) names the actor marker or its source; every session would carry a standing marker and the belts would pass on it. Reset it, then migrate again. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION public.employees_belt_the_own_card()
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
    IF v_source = 'erasure' THEN
        -- Q13-S4 (U3): the business eraser archives a linked row and writes nothing else this belt guards. The
        -- archive's own statement (DeactivateEmployee) names termination_date, and 00137's net has stamped it by now.
        IF TG_OP <> 'UPDATE' THEN
            RAISE EXCEPTION 'the erasure source writes no new employee row'
                USING ERRCODE = 'insufficient_privilege';
        END IF;
        IF NEW.status IS DISTINCT FROM 'deactivated' OR OLD.status IS NOT DISTINCT FROM 'deactivated'
           OR NEW.fixed_hours IS DISTINCT FROM OLD.fixed_hours
           OR NEW.standard_hours_per_day IS DISTINCT FROM OLD.standard_hours_per_day
           OR NEW.employment_type IS DISTINCT FROM OLD.employment_type
           OR NEW.registration_status IS DISTINCT FROM OLD.registration_status
           OR NEW.hire_date IS DISTINCT FROM OLD.hire_date
           OR NEW.day_cutoff IS DISTINCT FROM OLD.day_cutoff THEN
            RAISE EXCEPTION 'the erasure source writes a linked employee row''s termination date only as it archives the row'
                USING ERRCODE = 'insufficient_privilege';
        END IF;
        PERFORM 1
           FROM public.business_deletion_requests AS r
          WHERE r.tenant_id = NEW.tenant_id
            AND r.approved_at IS NOT NULL
            AND r.completed_at IS NULL
            AND r.cancelled_at IS NULL
            FOR SHARE OF r;
        IF NOT FOUND THEN
            RAISE EXCEPTION 'the erasure source writes a linked employee row''s protected card field only under an approved deletion request of the row''s own business that is neither completed nor cancelled'
                USING ERRCODE = 'insufficient_privilege';
        END IF;
        RETURN NEW;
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

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION public.employees_archive_safety_net()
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
        IF v_source = 'erasure' THEN
            -- Q13-S4 (U3): the business eraser archives; it never brings a row back.
            IF v_leaving THEN
                RAISE EXCEPTION 'the erasure source archives a linked employee row and never brings one back'
                    USING ERRCODE = 'insufficient_privilege';
            END IF;
            PERFORM 1
               FROM public.business_deletion_requests AS r
              WHERE r.tenant_id = NEW.tenant_id
                AND r.approved_at IS NOT NULL
                AND r.completed_at IS NULL
                AND r.cancelled_at IS NULL
                FOR SHARE OF r;
            IF NOT FOUND THEN
                RAISE EXCEPTION 'the erasure source archives a linked employee row only under an approved deletion request of the row''s own business that is neither completed nor cancelled'
                    USING ERRCODE = 'insufficient_privilege';
            END IF;
        ELSIF v_source IS NOT NULL THEN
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

-- +goose Down
-- 00132's and 00137's bodies, verbatim: the 'erasure' arm goes and the source is an unknown one again. No refusal:
-- taking the arm away widens nothing -- an eraser that runs after it is refused (42501) and writes nothing, its
-- transaction rolls back whole, and the request stays approved and open for the next binary (00135's and 00137's
-- Downs, the same reason). lock_timeout first, the Up's rule.
SET LOCAL lock_timeout = '1s';


-- +goose StatementBegin
CREATE OR REPLACE FUNCTION public.employees_archive_safety_net()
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

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION public.employees_belt_the_own_card()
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
