-- 00161 -- M17-31 (ADR 0053 §2.1-§2.5; ADR 0052 Ç5; docs/plan/m17-ik.md M17-31): a unit's ISO week is locked by an
-- append-only EVENT, the lock freezes a numbers-only SNAPSHOT of the week in the same transaction, and every write the
-- lock stops is held against it -- in Go by the writers' unit advisory keys (internal/domain/worklock.Hold), and here by
-- a BEFORE INSERT belt on each of the tables those writes land in. transactions' belt is 00162's (the hot table rule).
--
-- NORMATIVE SOURCES: the M17-31 card (choices 2, 3, 7, 8, 11, 12 and its acceptance criteria); ADR 0053 §2.1 (the event),
-- §2.2 (the snapshot), §2.4 (the key and the belt), §2.5 (what the lock stops and what it does not); CLAUDE.md §4.3 (the
-- append-only family, 00021's pattern), §4.5 and §6 (the five, the `arwd` rule of ADR 0028 §1, an actor NOT NULL with a
-- composite key, the application does not write a time a rule reads).
--
-- THREE TABLES.
--   work_week_locks       the event: a unit (location_id, department_id NULL for a venue unit -- M17-08's pair) and a
--                         Monday, `lock` | `unlock`, its actor (NOT NULL, composite key into admin_users), its moment
--                         (clock_timestamp(), the database's alone) and its transaction (tx_id, the child belt's anchor).
--                         The unit-week's state is its newest event (created_at DESC, id DESC); an unlock deletes nothing.
--   work_week_lock_days   the snapshot, person x day: the unit's minutes and, on a home row, the minutes elsewhere.
--   work_week_lock_people the snapshot, person x week: the total, the raw rows the snapshot read (rows_seen, the late
--                         counter's input -- ADR 0053 §2.3) and whether the person was home staff.
-- Numbers only: no name, no code, no leave type, no reason -- so no health-adjacent data and no K6 field (ADR 0053 §2.2).
-- The children's employee_id has NO foreign key, on purpose (choice 3): a key would take FOR KEY SHARE on employees, and
-- a FOR UPDATE writer of that row (LockEmployeeForAPI) waiting behind it would queue the person's own tap behind it too.
-- The lock transaction's own read is the integrity (transaction_reviews.reviewer_id's precedent).
--
-- THE CHILD BELT (choice 3): a snapshot row joins a `lock` event written IN THIS TRANSACTION (tx_id =
-- pg_current_xact_id()) -- nothing is added to a snapshot afterwards, by any role.
--
-- THE WEEK BELT (choices 7, 8). tappa_hr_week_open asks, for a row about to be written, whether the weeks it belongs to
-- are open for the person's home unit. It does NOT re-run Go's business-day resolver (that would be a second copy that
-- drifts): a punch's CANDIDATE weeks are the week of its local calendar day and of the day before (a business day is at
-- most one day behind its calendar day). The writer's Hold declares, in the same statement that takes its unit keys, the
-- unit-weeks it checked (`tappa.hr_unit_weeks`, transaction-local; only internal/domain/worklock writes it -- redline
-- R5g). Then:
--   (b) declared: a candidate counts if its Monday's home unit is declared for it (or the person has no unit that
--       Monday); none counting is a refusal (state=undeclared -- the person's unit changed after the writer's read);
--   (c) not declared (a fixture, a forgotten writer): every candidate's unit-week must be open -- so a punch on ANY
--       Monday whose previous week is locked is refused (measured), the arm's over-refusal, and it falls only on a
--       writer that declares nothing;
--   (d) every unit-week checked takes the unit key SHARED without waiting (pg_try_advisory_xact_lock_shared): a locker
--       holding it exclusive is a refusal now (state=busy), never a wait;
--   (e) the newest event `lock` is a refusal (state=locked).
-- A person with no unit on the Monday passes both arms (FD-7: the lock does not touch them). Every refusal is ERRCODE
-- object_not_in_prerequisite_state, CONSTRAINT week_locked, and its DETAIL names the state, the week and the unit's ids
-- (no person, no name) so Go can say "Week of 2 Nov at {unit} is locked."; internal/domain/worklock maps it.
--
-- NAMED RESIDUAL: if Go picked the wrong candidate (a Monday boundary) the belt does not catch it; the resolver's own
-- tests and M17-28's SDH cases carry that.
--
-- THE BUSINESS-DAY TABLES' BELT IS COARSE (choice 11): from the week of D−1 on, every locked week of every affected
-- unit refuses -- a person's units on every Monday from then (past, present and future assignments), a tier's every unit
-- -- and every one of those units' keys is taken shared without waiting. Go declares and refuses the same coarse set, so
-- the two layers answer alike; the over-refusal (a locked week beyond a later break) is named (ADR 0053 §3.3). The
-- exceptions table gets the exact belt: D's week, and D−1's when D is a Monday, for the home unit of that Monday.
--
-- WHAT PASSES (ADR 0053 §2.5, FD-6): a tap (00162's trigger is WHEN manual -- a tap INSERT never enters the function); a
-- plan label (leave_records WHEN origin <> 'shift_plan'); a step naming a plan entry; the `cancelled` step of a record
-- born planned that has no `submitted` or `approved` step (its CURRENT state is planned -- internal/domain/leave's
-- stateFrom: a step makes the birth no longer the state); a person's FIRST unit row (Staff.Add, choice 12).
--
-- THE BACKDATED ASSIGNMENT (choice 12): a panel row of employee_unit_assignments written by the tappa_app session whose
-- effective_from is before this week's Monday in the business's zone is refused -- except a person's first row. The
-- tappa_app session alone (00144's precedent for its belts): the seed and the fixtures date rows as the owner.
--
-- PRIVILEGES. The helpers are SECURITY INVOKER (no definer: §4.5's exception list does not grow), REVOKE ALL FROM PUBLIC,
-- EXECUTE for tappa_app alone (the trigger functions run as the writer and call them); they read RLS tables in the
-- business's context only, every statement with an explicit tenant predicate. The trigger functions' EXECUTE stays in
-- their owner (§6).
--
-- LOCKS (the hot table rule): employee_unit_assignments and the three business-day tables are read on the tap path
-- (M17-28 choice 4), so CREATE TRIGGER's SHARE ROW EXCLUSIVE on them is bounded: lock_timeout comes first, in the Up and
-- in the Down. The new tables' keys take SHARE ROW EXCLUSIVE on tenants, locations, departments and admin_users until the
-- commit; a tap's FOR KEY SHARE does not conflict with it.

-- +goose Up
SET LOCAL lock_timeout = '1s';

-- +goose StatementBegin
DO $$
BEGIN
    IF pg_catalog.to_regclass('public.transaction_voids') IS NULL
       OR pg_catalog.to_regclass('public.employee_day_cutoff_history') IS NULL
       OR pg_catalog.to_regclass('public.leave_steps') IS NULL THEN
        RAISE EXCEPTION 'migration 00161 (M17-31) follows 00144, 00147 and 00160: leave_steps, transaction_voids or the business-day history is not there. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF pg_catalog.to_regclass('public.work_week_locks') IS NOT NULL
       OR EXISTS (SELECT 1 FROM pg_catalog.pg_proc WHERE proname LIKE 'tappa\_hr\_%') THEN
        RAISE EXCEPTION 'migration 00161 (M17-31) creates the week lock and its belt, and one of them is already there. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    -- 00126's rule for every trigger that reads a marker: no role or database default may name it.
    IF EXISTS (SELECT 1 FROM pg_catalog.pg_db_role_setting AS s, pg_catalog.unnest(s.setconfig) AS c(kv)
                WHERE pg_catalog.lower(pg_catalog.split_part(c.kv, '=', 1)) IN ('tappa.admin_actor', 'tappa.admin_actor_source')
                   OR pg_catalog.lower(pg_catalog.split_part(c.kv, '=', 1)) = 'tappa.hr_unit_weeks') THEN
        RAISE EXCEPTION 'migration 00161 (M17-31): a role or database default names an actor marker or the unit-week declaration; every session would carry a standing one. Reset it, then migrate again. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

-- --- the event -----------------------------------------------------------------------------------------------------
CREATE TABLE work_week_locks (
    id            uuid        NOT NULL DEFAULT gen_random_uuid(),
    tenant_id     uuid        NOT NULL REFERENCES tenants (id) ON DELETE RESTRICT,
    location_id   uuid        NOT NULL,
    department_id uuid,
    week_start    date        NOT NULL,
    action        text        NOT NULL,
    actor_id      uuid        NOT NULL,
    created_at    timestamptz NOT NULL DEFAULT clock_timestamp(),
    tx_id         xid8        NOT NULL DEFAULT pg_current_xact_id(),
    CONSTRAINT work_week_locks_pkey PRIMARY KEY (id),
    -- The snapshot's composite key target.
    CONSTRAINT work_week_locks_id_tenant_key UNIQUE (id, tenant_id),
    CONSTRAINT work_week_locks_location_fk FOREIGN KEY (location_id, tenant_id)
        REFERENCES locations (id, tenant_id) ON DELETE RESTRICT,
    -- MATCH SIMPLE: a venue unit (department_id NULL) is not checked against departments.
    CONSTRAINT work_week_locks_department_fk FOREIGN KEY (department_id, tenant_id)
        REFERENCES departments (id, tenant_id) ON DELETE RESTRICT,
    CONSTRAINT work_week_locks_actor_fk FOREIGN KEY (actor_id, tenant_id)
        REFERENCES admin_users (id, tenant_id) ON DELETE RESTRICT,
    -- ISO day 1 = Monday whatever the DateStyle; isfinite first (00127's measurement: EXTRACT of infinity is NULL).
    CONSTRAINT work_week_locks_week_is_a_monday CHECK (isfinite(week_start) AND EXTRACT(ISODOW FROM week_start) = 1),
    CONSTRAINT work_week_locks_action_known CHECK (action IN ('lock', 'unlock'))
);
-- tenant_id leads (§6); the unit-week's newest event is this index's read.
CREATE INDEX work_week_locks_tenant_unit_week_idx
    ON work_week_locks (tenant_id, location_id, week_start, created_at, id);
CREATE INDEX work_week_locks_tenant_department_idx ON work_week_locks (tenant_id, department_id);
CREATE INDEX work_week_locks_tenant_actor_idx ON work_week_locks (tenant_id, actor_id);

-- --- the snapshot ----------------------------------------------------------------------------------------------------
CREATE TABLE work_week_lock_days (
    id                uuid        NOT NULL DEFAULT gen_random_uuid(),
    tenant_id         uuid        NOT NULL REFERENCES tenants (id) ON DELETE RESTRICT,
    lock_id           uuid        NOT NULL,
    employee_id       uuid        NOT NULL,
    work_date         date        NOT NULL,
    unit_minutes      bigint      NOT NULL,
    elsewhere_minutes bigint      NOT NULL,
    created_at        timestamptz NOT NULL DEFAULT clock_timestamp(),
    CONSTRAINT work_week_lock_days_pkey PRIMARY KEY (id),
    CONSTRAINT work_week_lock_days_lock_fk FOREIGN KEY (lock_id, tenant_id)
        REFERENCES work_week_locks (id, tenant_id) ON DELETE RESTRICT,
    -- One row per person and day of a snapshot; tenant_id leads (§6).
    CONSTRAINT work_week_lock_days_one_per_day UNIQUE (tenant_id, lock_id, employee_id, work_date),
    CONSTRAINT work_week_lock_days_finite CHECK (isfinite(work_date)),
    CONSTRAINT work_week_lock_days_minutes CHECK (unit_minutes >= 0 AND elsewhere_minutes >= 0)
);

CREATE TABLE work_week_lock_people (
    id            uuid        NOT NULL DEFAULT gen_random_uuid(),
    tenant_id     uuid        NOT NULL REFERENCES tenants (id) ON DELETE RESTRICT,
    lock_id       uuid        NOT NULL,
    employee_id   uuid        NOT NULL,
    total_minutes bigint      NOT NULL,
    rows_seen     integer     NOT NULL,
    home          boolean     NOT NULL,
    created_at    timestamptz NOT NULL DEFAULT clock_timestamp(),
    CONSTRAINT work_week_lock_people_pkey PRIMARY KEY (id),
    CONSTRAINT work_week_lock_people_lock_fk FOREIGN KEY (lock_id, tenant_id)
        REFERENCES work_week_locks (id, tenant_id) ON DELETE RESTRICT,
    CONSTRAINT work_week_lock_people_one_per_person UNIQUE (tenant_id, lock_id, employee_id),
    CONSTRAINT work_week_lock_people_counts CHECK (total_minutes >= 0 AND rows_seen >= 0)
);

-- --- RLS: the five (§6) ---------------------------------------------------------------------------------------------
ALTER TABLE work_week_locks ENABLE ROW LEVEL SECURITY;
ALTER TABLE work_week_locks FORCE ROW LEVEL SECURITY;
CREATE POLICY work_week_locks_tenant_isolation ON work_week_locks
    USING      (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

ALTER TABLE work_week_lock_days ENABLE ROW LEVEL SECURITY;
ALTER TABLE work_week_lock_days FORCE ROW LEVEL SECURITY;
CREATE POLICY work_week_lock_days_tenant_isolation ON work_week_lock_days
    USING      (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

ALTER TABLE work_week_lock_people ENABLE ROW LEVEL SECURITY;
ALTER TABLE work_week_lock_people FORCE ROW LEVEL SECURITY;
CREATE POLICY work_week_lock_people_tenant_isolation ON work_week_lock_people
    USING      (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

-- --- append-only for every role (00021's pattern) --------------------------------------------------------------------
CREATE TRIGGER work_week_locks_no_mutation
    BEFORE UPDATE OR DELETE ON work_week_locks
    FOR EACH ROW EXECUTE FUNCTION tappa_forbid_mutation();
CREATE TRIGGER work_week_locks_no_truncate
    BEFORE TRUNCATE ON work_week_locks
    FOR EACH STATEMENT EXECUTE FUNCTION tappa_forbid_mutation();
CREATE TRIGGER work_week_lock_days_no_mutation
    BEFORE UPDATE OR DELETE ON work_week_lock_days
    FOR EACH ROW EXECUTE FUNCTION tappa_forbid_mutation();
CREATE TRIGGER work_week_lock_days_no_truncate
    BEFORE TRUNCATE ON work_week_lock_days
    FOR EACH STATEMENT EXECUTE FUNCTION tappa_forbid_mutation();
CREATE TRIGGER work_week_lock_people_no_mutation
    BEFORE UPDATE OR DELETE ON work_week_lock_people
    FOR EACH ROW EXECUTE FUNCTION tappa_forbid_mutation();
CREATE TRIGGER work_week_lock_people_no_truncate
    BEFORE TRUNCATE ON work_week_lock_people
    FOR EACH STATEMENT EXECUTE FUNCTION tappa_forbid_mutation();

-- --- the event's belt: the actor and the unit pair -------------------------------------------------------------------
-- The tappa_app session's actor_id is the transaction's verified actor (00127's form); a department unit's venue is the
-- department's own (M17-08 (b): the pair is read from departments, not trusted from the writer).
-- +goose StatementBegin
CREATE FUNCTION public.work_week_locks_belt()
    RETURNS trigger
    LANGUAGE plpgsql
    SECURITY INVOKER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_actor uuid;
BEGIN
    IF TG_WHEN <> 'BEFORE' OR TG_LEVEL <> 'ROW' OR TG_OP <> 'INSERT'
       OR TG_RELID <> 'public.work_week_locks'::pg_catalog.regclass THEN
        RAISE EXCEPTION 'work_week_locks_belt: bound to a table or an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF current_user = 'tappa_app' THEN
        v_actor := NULLIF(pg_catalog.current_setting('tappa.admin_actor', true), '')::uuid;
        IF v_actor IS NULL OR NEW.actor_id IS DISTINCT FROM v_actor THEN
            RAISE EXCEPTION 'a week lock names the transaction''s verified actor'
                USING ERRCODE = 'insufficient_privilege', CONSTRAINT = 'work_week_lock_names_its_actor';
        END IF;
        -- Locking and unlocking are head office's (ActWeekLock; M17-31 security LOW 2, 00134's
        -- claim_approval_needs_head_office pattern): the actor is an ACTIVE owner or an ACTIVE manager in 'all' mode of
        -- the event's business. A branch manager's event, a disabled login's and another business's are refused.
        IF NOT EXISTS (
               SELECT 1 FROM public.admin_users AS a
                WHERE a.id = v_actor AND a.tenant_id = NEW.tenant_id AND a.status = 'active'
                  AND (a.role = 'owner' OR (a.role = 'manager' AND a.scope_mode = 'all'))) THEN
            RAISE EXCEPTION 'a week lock is head office''s: an active owner or an active manager of the whole business'
                USING ERRCODE = 'insufficient_privilege', CONSTRAINT = 'work_week_lock_needs_head_office';
        END IF;
    END IF;
    IF NEW.department_id IS NOT NULL AND NOT EXISTS (
           SELECT 1 FROM public.departments AS d
            WHERE d.id = NEW.department_id AND d.tenant_id = NEW.tenant_id AND d.location_id = NEW.location_id) THEN
        RAISE EXCEPTION 'a week lock names a department of its own venue'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'work_week_lock_unit_pair';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION public.work_week_locks_belt() FROM PUBLIC;
CREATE TRIGGER work_week_locks_belt
    BEFORE INSERT ON work_week_locks
    FOR EACH ROW EXECUTE FUNCTION public.work_week_locks_belt();

-- --- the snapshot's belt: only its own lock transaction writes it ---------------------------------------------------
-- +goose StatementBegin
CREATE FUNCTION public.work_week_lock_snapshot_sealed()
    RETURNS trigger
    LANGUAGE plpgsql
    SECURITY INVOKER
    SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    IF TG_WHEN <> 'BEFORE' OR TG_LEVEL <> 'ROW' OR TG_OP <> 'INSERT'
       OR TG_RELID NOT IN ('public.work_week_lock_days'::pg_catalog.regclass,
                           'public.work_week_lock_people'::pg_catalog.regclass) THEN
        RAISE EXCEPTION 'work_week_lock_snapshot_sealed: bound to a table or an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF NOT EXISTS (SELECT 1 FROM public.work_week_locks AS l
                    WHERE l.id = NEW.lock_id AND l.tenant_id = NEW.tenant_id
                      AND l.action = 'lock' AND l.tx_id = pg_catalog.pg_current_xact_id()) THEN
        RAISE EXCEPTION 'a snapshot row joins a lock event written in its own transaction'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'work_week_lock_snapshot_sealed';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION public.work_week_lock_snapshot_sealed() FROM PUBLIC;
CREATE TRIGGER work_week_lock_days_sealed
    BEFORE INSERT ON work_week_lock_days
    FOR EACH ROW EXECUTE FUNCTION public.work_week_lock_snapshot_sealed();
CREATE TRIGGER work_week_lock_people_sealed
    BEFORE INSERT ON work_week_lock_people
    FOR EACH ROW EXECUTE FUNCTION public.work_week_lock_snapshot_sealed();

-- --- the belt's helpers ------------------------------------------------------------------------------------------------
-- tappa_hr_home_unit: the person's home unit on day -- 00127's resolver (workweek.Resolve's order: the latest
-- effective_from on or before day, then the newest created_at, then the largest id). No row: both NULL (unit-less).
-- +goose StatementBegin
CREATE FUNCTION public.tappa_hr_home_unit(p_tenant uuid, p_employee uuid, p_day date,
                                          OUT location_id uuid, OUT department_id uuid)
    LANGUAGE sql
    STABLE
    SECURITY INVOKER
    SET search_path = pg_catalog, pg_temp
AS $$
    SELECT a.location_id, a.department_id
      FROM public.employee_unit_assignments AS a
     WHERE a.tenant_id = p_tenant
       AND a.employee_id = p_employee
       AND a.effective_from <= p_day
     ORDER BY a.effective_from DESC, a.created_at DESC, a.id DESC
     LIMIT 1
$$;
-- +goose StatementEnd

-- tappa_hr_declared: whether the transaction's declaration covers the unit-week. A declaration is '#' followed by
-- comma-separated 'location:department-or-dash:YYYY-MM-DD' entries, '+' after the date meaning "and every later week"
-- (internal/domain/worklock writes it; nothing else does). NULL when the transaction declared nothing.
-- +goose StatementBegin
CREATE FUNCTION public.tappa_hr_declared(p_location uuid, p_department uuid, p_week date)
    RETURNS boolean
    LANGUAGE plpgsql
    STABLE
    SECURITY INVOKER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_raw  text := pg_catalog.current_setting('tappa.hr_unit_weeks', true);
    v_unit text := p_location::text || ':' || coalesce(p_department::text, '-') || ':';
    v_week text := pg_catalog.to_char(p_week, 'YYYY-MM-DD');
    v_e    text;
BEGIN
    IF v_raw IS NULL OR pg_catalog.left(v_raw, 1) <> '#' THEN
        RETURN NULL;
    END IF;
    FOREACH v_e IN ARRAY pg_catalog.string_to_array(pg_catalog.substr(v_raw, 2), ',') LOOP
        CONTINUE WHEN v_e IS NULL OR pg_catalog.left(v_e, pg_catalog.length(v_unit)) <> v_unit;
        v_e := pg_catalog.substr(v_e, pg_catalog.length(v_unit) + 1);
        IF v_e = v_week THEN
            RETURN true;
        END IF;
        IF pg_catalog.right(v_e, 1) = '+' AND pg_catalog.rtrim(v_e, '+') <= v_week THEN
            RETURN true;
        END IF;
    END LOOP;
    RETURN false;
END;
$$;
-- +goose StatementEnd

-- tappa_hr_unit_week_open: (d) and (e) for one unit-week -- the unit's key shared without waiting, then the newest event.
-- p_onward: every week from p_week on (the coarse belt). The first locked week is the one named.
-- +goose StatementBegin
CREATE FUNCTION public.tappa_hr_unit_week_open(p_tenant uuid, p_location uuid, p_department uuid, p_week date,
                                               p_onward boolean)
    RETURNS void
    LANGUAGE plpgsql
    SECURITY INVOKER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_locked date;
BEGIN
    IF NOT pg_catalog.pg_try_advisory_xact_lock_shared(pg_catalog.hashtextextended(
            'hr-unit:' || p_tenant::text || ':' || p_location::text || ':' || coalesce(p_department::text, '-'), 0)) THEN
        RAISE EXCEPTION 'week is locked'
            USING ERRCODE = 'object_not_in_prerequisite_state', CONSTRAINT = 'week_locked',
                  DETAIL = 'state=busy week_start=' || pg_catalog.to_char(p_week, 'YYYY-MM-DD')
                        || ' location_id=' || p_location::text || ' department_id=' || coalesce(p_department::text, '-');
    END IF;
    SELECT w.week_start INTO v_locked
      FROM (SELECT DISTINCT ON (l.week_start) l.week_start, l.action
              FROM public.work_week_locks AS l
             WHERE l.tenant_id = p_tenant
               AND l.location_id = p_location
               AND l.department_id IS NOT DISTINCT FROM p_department
               AND (l.week_start = p_week OR (p_onward AND l.week_start > p_week))
             ORDER BY l.week_start, l.created_at DESC, l.id DESC) AS w
     WHERE w.action = 'lock'
     ORDER BY w.week_start
     LIMIT 1;
    IF FOUND THEN
        RAISE EXCEPTION 'week is locked'
            USING ERRCODE = 'object_not_in_prerequisite_state', CONSTRAINT = 'week_locked',
                  DETAIL = 'state=locked week_start=' || pg_catalog.to_char(v_locked, 'YYYY-MM-DD')
                        || ' location_id=' || p_location::text || ' department_id=' || coalesce(p_department::text, '-');
    END IF;
END;
$$;
-- +goose StatementEnd

-- tappa_hr_week_open(timestamptz): a punch's two candidate weeks (its local day's and the day before's), arms (b)-(e).
-- +goose StatementBegin
CREATE FUNCTION public.tappa_hr_week_open(p_tenant uuid, p_employee uuid, p_anchor timestamptz)
    RETURNS void
    LANGUAGE plpgsql
    SECURITY INVOKER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_zone     text;
    v_day      date;
    v_week     date;
    v_loc      uuid;
    v_dep      uuid;
    v_declared boolean;
    v_any      boolean := false;
    v_first    date;
    v_first_l  uuid;
    v_first_d  uuid;
BEGIN
    IF p_employee IS NULL OR p_anchor IS NULL THEN
        RETURN;
    END IF;
    SELECT t.timezone INTO v_zone FROM public.tenants AS t WHERE t.id = p_tenant;
    v_day := (p_anchor AT TIME ZONE coalesce(v_zone, 'UTC'))::date;
    FOREACH v_week IN ARRAY ARRAY[v_day - (EXTRACT(ISODOW FROM v_day)::int - 1),
                                  (v_day - 1) - (EXTRACT(ISODOW FROM v_day - 1)::int - 1)] LOOP
        SELECT h.location_id, h.department_id INTO v_loc, v_dep FROM public.tappa_hr_home_unit(p_tenant, p_employee, v_week) AS h;
        IF v_loc IS NULL THEN
            v_any := true;                -- unit-less that week: the lock does not touch it
            CONTINUE;
        END IF;
        v_declared := public.tappa_hr_declared(v_loc, v_dep, v_week);
        IF v_declared IS NULL OR v_declared THEN
            -- (c) no declaration: every candidate is checked; (b) a declared candidate is checked.
            PERFORM public.tappa_hr_unit_week_open(p_tenant, v_loc, v_dep, v_week, false);
            v_any := true;
        ELSIF v_first IS NULL THEN
            v_first := v_week; v_first_l := v_loc; v_first_d := v_dep;
        END IF;
    END LOOP;
    IF NOT v_any THEN
        RAISE EXCEPTION 'week is locked'
            USING ERRCODE = 'object_not_in_prerequisite_state', CONSTRAINT = 'week_locked',
                  DETAIL = 'state=undeclared week_start=' || pg_catalog.to_char(v_first, 'YYYY-MM-DD')
                        || ' location_id=' || v_first_l::text || ' department_id=' || coalesce(v_first_d::text, '-');
    END IF;
END;
$$;
-- +goose StatementEnd

-- tappa_hr_week_open(date): a day's one week (a leave day, a Monday), the same arms; a declaration must cover it.
-- +goose StatementBegin
CREATE FUNCTION public.tappa_hr_week_open(p_tenant uuid, p_employee uuid, p_anchor date)
    RETURNS void
    LANGUAGE plpgsql
    SECURITY INVOKER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_week     date;
    v_loc      uuid;
    v_dep      uuid;
    v_declared boolean;
BEGIN
    IF p_employee IS NULL OR p_anchor IS NULL THEN
        RETURN;
    END IF;
    v_week := p_anchor - (EXTRACT(ISODOW FROM p_anchor)::int - 1);
    SELECT h.location_id, h.department_id INTO v_loc, v_dep FROM public.tappa_hr_home_unit(p_tenant, p_employee, v_week) AS h;
    IF v_loc IS NULL THEN
        RETURN;
    END IF;
    v_declared := public.tappa_hr_declared(v_loc, v_dep, v_week);
    IF v_declared IS NOT NULL AND NOT v_declared THEN
        RAISE EXCEPTION 'week is locked'
            USING ERRCODE = 'object_not_in_prerequisite_state', CONSTRAINT = 'week_locked',
                  DETAIL = 'state=undeclared week_start=' || pg_catalog.to_char(v_week, 'YYYY-MM-DD')
                        || ' location_id=' || v_loc::text || ' department_id=' || coalesce(v_dep::text, '-');
    END IF;
    PERFORM public.tappa_hr_unit_week_open(p_tenant, v_loc, v_dep, v_week, false);
END;
$$;
-- +goose StatementEnd

-- tappa_hr_weeks_open_from: the business-day writes' COARSE set (choice 11). From the week of p_from on, for every
-- affected unit: its key shared without waiting, and no locked week. p_level 'person' (p_employee's units on every Monday
-- from then: the one in force that Monday and every later row's), 'department', 'location' (the venue and its
-- departments) or 'tenant' (every unit). The first locked unit-week by week_start, then the unit's key bytes, is named --
-- the order Go names it in.
-- +goose StatementBegin
CREATE FUNCTION public.tappa_hr_weeks_open_from(p_tenant uuid, p_level text, p_employee uuid, p_location uuid,
                                                p_department uuid, p_from date)
    RETURNS void
    LANGUAGE plpgsql
    SECURITY INVOKER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_week date := p_from - (EXTRACT(ISODOW FROM p_from)::int - 1);
    v_locs uuid[];
    v_deps uuid[];
    v_i    int;
    v_hit  record;
BEGIN
    IF p_level NOT IN ('person', 'department', 'location', 'tenant') THEN
        RAISE EXCEPTION 'tappa_hr_weeks_open_from: unknown level' USING ERRCODE = 'invalid_parameter_value';
    END IF;
    -- The affected units, in the key's byte order (Unit.Key: the department's id, else the venue's).
    SELECT pg_catalog.array_agg(u.location_id ORDER BY coalesce(u.department_id, u.location_id)),
           pg_catalog.array_agg(u.department_id ORDER BY coalesce(u.department_id, u.location_id))
      INTO v_locs, v_deps
      FROM (SELECT h.location_id, h.department_id FROM public.tappa_hr_home_unit(p_tenant, p_employee, v_week) AS h
             WHERE p_level = 'person' AND h.location_id IS NOT NULL
            UNION
            SELECT a.location_id, a.department_id FROM public.employee_unit_assignments AS a
             WHERE p_level = 'person' AND a.tenant_id = p_tenant AND a.employee_id = p_employee AND a.effective_from > v_week
            UNION
            SELECT d.location_id, d.id FROM public.departments AS d
             WHERE d.tenant_id = p_tenant
               AND ((p_level = 'department' AND d.id = p_department)
                 OR (p_level = 'location' AND d.location_id = p_location)
                 OR p_level = 'tenant')
            UNION
            SELECT l.id, NULL::uuid FROM public.locations AS l
             WHERE l.tenant_id = p_tenant
               AND ((p_level = 'location' AND l.id = p_location) OR p_level = 'tenant')) AS u;
    IF v_locs IS NULL THEN
        RETURN;
    END IF;
    -- (d) every unit's key, shared, without waiting.
    FOR v_i IN 1 .. pg_catalog.array_length(v_locs, 1) LOOP
        IF NOT pg_catalog.pg_try_advisory_xact_lock_shared(pg_catalog.hashtextextended(
                'hr-unit:' || p_tenant::text || ':' || v_locs[v_i]::text || ':' || coalesce(v_deps[v_i]::text, '-'), 0)) THEN
            RAISE EXCEPTION 'week is locked'
                USING ERRCODE = 'object_not_in_prerequisite_state', CONSTRAINT = 'week_locked',
                      DETAIL = 'state=busy week_start=' || pg_catalog.to_char(v_week, 'YYYY-MM-DD')
                            || ' location_id=' || v_locs[v_i]::text || ' department_id=' || coalesce(v_deps[v_i]::text, '-');
        END IF;
    END LOOP;
    -- (e) the first locked unit-week from v_week on.
    SELECT w.week_start, w.location_id, w.department_id INTO v_hit
      FROM (SELECT DISTINCT ON (l.location_id, l.department_id, l.week_start)
                   l.location_id, l.department_id, l.week_start, l.action
              FROM public.work_week_locks AS l
              JOIN ROWS FROM (pg_catalog.unnest(v_locs), pg_catalog.unnest(v_deps)) AS u(location_id, department_id)
                ON u.location_id = l.location_id AND u.department_id IS NOT DISTINCT FROM l.department_id
             WHERE l.tenant_id = p_tenant
               AND l.week_start >= v_week
             ORDER BY l.location_id, l.department_id, l.week_start, l.created_at DESC, l.id DESC) AS w
     WHERE w.action = 'lock'
     ORDER BY w.week_start, coalesce(w.department_id, w.location_id)
     LIMIT 1;
    IF FOUND THEN
        RAISE EXCEPTION 'week is locked'
            USING ERRCODE = 'object_not_in_prerequisite_state', CONSTRAINT = 'week_locked',
                  DETAIL = 'state=locked week_start=' || pg_catalog.to_char(v_hit.week_start, 'YYYY-MM-DD')
                        || ' location_id=' || v_hit.location_id::text || ' department_id=' || coalesce(v_hit.department_id::text, '-');
    END IF;
END;
$$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION public.tappa_hr_home_unit(uuid, uuid, date) FROM PUBLIC;
REVOKE ALL ON FUNCTION public.tappa_hr_declared(uuid, uuid, date) FROM PUBLIC;
REVOKE ALL ON FUNCTION public.tappa_hr_unit_week_open(uuid, uuid, uuid, date, boolean) FROM PUBLIC;
REVOKE ALL ON FUNCTION public.tappa_hr_week_open(uuid, uuid, timestamptz) FROM PUBLIC;
REVOKE ALL ON FUNCTION public.tappa_hr_week_open(uuid, uuid, date) FROM PUBLIC;
REVOKE ALL ON FUNCTION public.tappa_hr_weeks_open_from(uuid, text, uuid, uuid, uuid, date) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION public.tappa_hr_home_unit(uuid, uuid, date) TO tappa_app;
GRANT EXECUTE ON FUNCTION public.tappa_hr_declared(uuid, uuid, date) TO tappa_app;
GRANT EXECUTE ON FUNCTION public.tappa_hr_unit_week_open(uuid, uuid, uuid, date, boolean) TO tappa_app;
GRANT EXECUTE ON FUNCTION public.tappa_hr_week_open(uuid, uuid, timestamptz) TO tappa_app;
GRANT EXECUTE ON FUNCTION public.tappa_hr_week_open(uuid, uuid, date) TO tappa_app;
GRANT EXECUTE ON FUNCTION public.tappa_hr_weeks_open_from(uuid, text, uuid, uuid, uuid, date) TO tappa_app;

-- --- the belts on the writes' tables ------------------------------------------------------------------------------
-- A punch decision: a review (the reviewed record's week), a claim's decision (the anchor's week, and the approved
-- record's), a void (the record's week). 00162 binds the same function on transactions, WHEN channel = 'manual'.
-- +goose StatementBegin
CREATE FUNCTION public.tappa_hr_punch_week_is_open()
    RETURNS trigger
    LANGUAGE plpgsql
    SECURITY INVOKER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_employee uuid;
    v_at       timestamptz;
    v_anchor   uuid;
BEGIN
    IF TG_WHEN <> 'BEFORE' OR TG_LEVEL <> 'ROW' OR TG_OP <> 'INSERT' THEN
        RAISE EXCEPTION 'tappa_hr_punch_week_is_open: bound to an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF TG_RELID = 'public.transactions'::pg_catalog.regclass THEN
        IF NEW.channel <> 'manual' THEN
            RAISE EXCEPTION 'tappa_hr_punch_week_is_open: bound to transactions without WHEN (NEW.channel = ''manual'')'
                USING ERRCODE = 'object_not_in_prerequisite_state';
        END IF;
        PERFORM public.tappa_hr_week_open(NEW.tenant_id, NEW.employee_id, NEW.occurred_at);
        RETURN NEW;
    ELSIF TG_RELID = 'public.transaction_reviews'::pg_catalog.regclass
          OR TG_RELID = 'public.transaction_voids'::pg_catalog.regclass THEN
        SELECT t.employee_id, t.occurred_at INTO v_employee, v_at
          FROM public.transactions AS t
         WHERE t.id = NEW.transaction_id AND t.tenant_id = NEW.tenant_id;
        PERFORM public.tappa_hr_week_open(NEW.tenant_id, v_employee, v_at);
        RETURN NEW;
    ELSIF TG_RELID = 'public.punch_claim_decisions'::pg_catalog.regclass THEN
        SELECT c.employee_id, c.anchor_transaction_id INTO v_employee, v_anchor
          FROM public.punch_claims AS c
         WHERE c.id = NEW.claim_id AND c.tenant_id = NEW.tenant_id;
        SELECT t.occurred_at INTO v_at
          FROM public.transactions AS t
         WHERE t.id = v_anchor AND t.tenant_id = NEW.tenant_id;
        PERFORM public.tappa_hr_week_open(NEW.tenant_id, v_employee, v_at);
        IF NEW.approved_at IS NOT NULL THEN
            PERFORM public.tappa_hr_week_open(NEW.tenant_id, v_employee, NEW.approved_at);
        END IF;
        RETURN NEW;
    END IF;
    RAISE EXCEPTION 'tappa_hr_punch_week_is_open: bound to a table it is not for'
        USING ERRCODE = 'object_not_in_prerequisite_state';
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION public.tappa_hr_punch_week_is_open() FROM PUBLIC;
CREATE TRIGGER transaction_reviews_hr_week_is_open
    BEFORE INSERT ON transaction_reviews
    FOR EACH ROW EXECUTE FUNCTION public.tappa_hr_punch_week_is_open();
CREATE TRIGGER punch_claim_decisions_hr_week_is_open
    BEFORE INSERT ON punch_claim_decisions
    FOR EACH ROW EXECUTE FUNCTION public.tappa_hr_punch_week_is_open();
CREATE TRIGGER transaction_voids_hr_week_is_open
    BEFORE INSERT ON transaction_voids
    FOR EACH ROW EXECUTE FUNCTION public.tappa_hr_punch_week_is_open();

-- Leave: every week of the record's days. A plan label never enters (WHEN on leave_records); a step naming a plan entry
-- and the cancellation of a record whose current state is still planned pass.
-- +goose StatementBegin
CREATE FUNCTION public.tappa_hr_leave_week_is_open()
    RETURNS trigger
    LANGUAGE plpgsql
    SECURITY INVOKER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_employee uuid;
    v_from     date;
    v_through  date;
    v_born     text;
    v_monday   date;
BEGIN
    IF TG_WHEN <> 'BEFORE' OR TG_LEVEL <> 'ROW' OR TG_OP <> 'INSERT' THEN
        RAISE EXCEPTION 'tappa_hr_leave_week_is_open: bound to an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF TG_RELID = 'public.leave_records'::pg_catalog.regclass THEN
        IF NEW.origin = 'shift_plan' THEN
            RAISE EXCEPTION 'tappa_hr_leave_week_is_open: bound to leave_records without WHEN (NEW.origin <> ''shift_plan'')'
                USING ERRCODE = 'object_not_in_prerequisite_state';
        END IF;
        v_employee := NEW.employee_id; v_from := NEW.start_date; v_through := NEW.end_date;
    ELSIF TG_RELID = 'public.leave_steps'::pg_catalog.regclass THEN
        IF NEW.plan_entry_id IS NOT NULL THEN
            RETURN NEW;                   -- the plan's own step (00144:215)
        END IF;
        SELECT r.employee_id, r.start_date, r.end_date, r.born_status INTO v_employee, v_from, v_through, v_born
          FROM public.leave_records AS r
         WHERE r.id = NEW.record_id AND r.tenant_id = NEW.tenant_id;
        IF NOT FOUND THEN
            RETURN NEW;                   -- the step's own key refuses it
        END IF;
        IF NEW.step = 'cancelled' AND v_born = 'planned'
           AND NOT EXISTS (SELECT 1 FROM public.leave_steps AS s
                            WHERE s.tenant_id = NEW.tenant_id AND s.record_id = NEW.record_id
                              AND s.step IN ('submitted', 'approved')) THEN
            RETURN NEW;                   -- a planned label's Remove
        END IF;
    ELSE
        RAISE EXCEPTION 'tappa_hr_leave_week_is_open: bound to a table it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    -- A BEFORE trigger runs ahead of the CHECKs: a range 00144 refuses (non-finite, reversed, past a year) is its CHECK's
    -- to name, and an infinite one would never end the walk below.
    IF NOT (pg_catalog.isfinite(v_from) AND pg_catalog.isfinite(v_through)) OR v_through < v_from
       OR v_through > v_from + 365 THEN
        RETURN NEW;
    END IF;
    v_monday := v_from - (EXTRACT(ISODOW FROM v_from)::int - 1);
    WHILE v_monday <= v_through LOOP
        PERFORM public.tappa_hr_week_open(NEW.tenant_id, v_employee, v_monday);
        v_monday := v_monday + 7;
    END LOOP;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION public.tappa_hr_leave_week_is_open() FROM PUBLIC;
CREATE TRIGGER leave_records_hr_week_is_open
    BEFORE INSERT ON leave_records
    FOR EACH ROW
    WHEN (NEW.origin <> 'shift_plan')
    EXECUTE FUNCTION public.tappa_hr_leave_week_is_open();
CREATE TRIGGER leave_steps_hr_week_is_open
    BEFORE INSERT ON leave_steps
    FOR EACH ROW EXECUTE FUNCTION public.tappa_hr_leave_week_is_open();

-- A unit row: the old unit (the resolver's, on the row's Monday, before this row) and the new one (the row's own), both
-- declared and open; a person's first row passes, and only it may be backdated (choice 12).
-- +goose StatementBegin
CREATE FUNCTION public.tappa_hr_unit_assignment_week_is_open()
    RETURNS trigger
    LANGUAGE plpgsql
    SECURITY INVOKER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_zone     text;
    v_today    date;
    v_loc      uuid;
    v_dep      uuid;
    v_declared boolean;
BEGIN
    IF TG_WHEN <> 'BEFORE' OR TG_LEVEL <> 'ROW' OR TG_OP <> 'INSERT'
       OR TG_RELID <> 'public.employee_unit_assignments'::pg_catalog.regclass THEN
        RAISE EXCEPTION 'tappa_hr_unit_assignment_week_is_open: bound to a table or an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    -- An infinite day is no week: 00127's employee_unit_assignments_from_a_monday refuses it once this BEFORE trigger
    -- returns (isfinite first -- EXTRACT and the week arithmetic below are meaningless on infinity).
    IF NOT pg_catalog.isfinite(NEW.effective_from) THEN
        RETURN NEW;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM public.employee_unit_assignments AS a
                    WHERE a.tenant_id = NEW.tenant_id AND a.employee_id = NEW.employee_id) THEN
        RETURN NEW;                       -- the person's first row (Staff.Add)
    END IF;
    IF current_user = 'tappa_app' AND NEW.source = 'panel' THEN
        SELECT t.timezone INTO v_zone FROM public.tenants AS t WHERE t.id = NEW.tenant_id;
        v_today := (pg_catalog.now() AT TIME ZONE coalesce(v_zone, 'UTC'))::date;
        IF NEW.effective_from < v_today - (EXTRACT(ISODOW FROM v_today)::int - 1) THEN
            RAISE EXCEPTION 'a unit row after the first starts this week or later'
                USING ERRCODE = 'check_violation', CONSTRAINT = 'unit_assignment_not_backdated';
        END IF;
    END IF;
    SELECT h.location_id, h.department_id INTO v_loc, v_dep
      FROM public.tappa_hr_home_unit(NEW.tenant_id, NEW.employee_id, NEW.effective_from) AS h;
    IF v_loc IS NOT NULL THEN
        v_declared := public.tappa_hr_declared(v_loc, v_dep, NEW.effective_from);
        IF v_declared IS NOT NULL AND NOT v_declared THEN
            RAISE EXCEPTION 'week is locked'
                USING ERRCODE = 'object_not_in_prerequisite_state', CONSTRAINT = 'week_locked',
                      DETAIL = 'state=undeclared week_start=' || pg_catalog.to_char(NEW.effective_from, 'YYYY-MM-DD')
                            || ' location_id=' || v_loc::text || ' department_id=' || coalesce(v_dep::text, '-');
        END IF;
        PERFORM public.tappa_hr_unit_week_open(NEW.tenant_id, v_loc, v_dep, NEW.effective_from, false);
    END IF;
    v_declared := public.tappa_hr_declared(NEW.location_id, NEW.department_id, NEW.effective_from);
    IF v_declared IS NOT NULL AND NOT v_declared THEN
        RAISE EXCEPTION 'week is locked'
            USING ERRCODE = 'object_not_in_prerequisite_state', CONSTRAINT = 'week_locked',
                  DETAIL = 'state=undeclared week_start=' || pg_catalog.to_char(NEW.effective_from, 'YYYY-MM-DD')
                        || ' location_id=' || NEW.location_id::text || ' department_id=' || coalesce(NEW.department_id::text, '-');
    END IF;
    PERFORM public.tappa_hr_unit_week_open(NEW.tenant_id, NEW.location_id, NEW.department_id, NEW.effective_from, false);
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION public.tappa_hr_unit_assignment_week_is_open() FROM PUBLIC;
CREATE TRIGGER employee_unit_assignments_hr_week_is_open
    BEFORE INSERT ON employee_unit_assignments
    FOR EACH ROW EXECUTE FUNCTION public.tappa_hr_unit_assignment_week_is_open();

-- The business day: the person's history and a tier's history coarse from D−1's week; an exception exact.
-- +goose StatementBegin
CREATE FUNCTION public.tappa_hr_day_cutoff_weeks_are_open()
    RETURNS trigger
    LANGUAGE plpgsql
    SECURITY INVOKER
    SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    IF TG_WHEN <> 'BEFORE' OR TG_LEVEL <> 'ROW' OR TG_OP <> 'INSERT' THEN
        RAISE EXCEPTION 'tappa_hr_day_cutoff_weeks_are_open: bound to an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF TG_RELID = 'public.employee_day_cutoff_history'::pg_catalog.regclass THEN
        PERFORM public.tappa_hr_weeks_open_from(NEW.tenant_id, 'person', NEW.employee_id, NULL, NULL, NEW.effective_from - 1);
    ELSIF TG_RELID = 'public.day_cutoff_tier_history'::pg_catalog.regclass THEN
        -- A level outside the three is 00160's CHECK to name (day_cutoff_tier_history_level_names_its_key; a BEFORE
        -- trigger runs ahead of it).
        IF NEW.level IS NULL OR NEW.level NOT IN ('tenant', 'location', 'department') THEN
            RETURN NEW;
        END IF;
        PERFORM public.tappa_hr_weeks_open_from(NEW.tenant_id, NEW.level, NULL, NEW.location_id, NEW.department_id,
                                                NEW.effective_from - 1);
    ELSIF TG_RELID = 'public.employee_day_cutoff_exceptions'::pg_catalog.regclass THEN
        PERFORM public.tappa_hr_week_open(NEW.tenant_id, NEW.employee_id, NEW.day);
        IF EXTRACT(ISODOW FROM NEW.day) = 1 THEN
            PERFORM public.tappa_hr_week_open(NEW.tenant_id, NEW.employee_id, NEW.day - 1);
        END IF;
    ELSE
        RAISE EXCEPTION 'tappa_hr_day_cutoff_weeks_are_open: bound to a table it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION public.tappa_hr_day_cutoff_weeks_are_open() FROM PUBLIC;
CREATE TRIGGER employee_day_cutoff_history_hr_weeks_are_open
    BEFORE INSERT ON employee_day_cutoff_history
    FOR EACH ROW EXECUTE FUNCTION public.tappa_hr_day_cutoff_weeks_are_open();
CREATE TRIGGER employee_day_cutoff_exceptions_hr_weeks_are_open
    BEFORE INSERT ON employee_day_cutoff_exceptions
    FOR EACH ROW EXECUTE FUNCTION public.tappa_hr_day_cutoff_weeks_are_open();
CREATE TRIGGER day_cutoff_tier_history_hr_weeks_are_open
    BEFORE INSERT ON day_cutoff_tier_history
    FOR EACH ROW EXECUTE FUNCTION public.tappa_hr_day_cutoff_weeks_are_open();

-- --- tappa_app (ADR 0028 §1's `arwd` rule) ---------------------------------------------------------------------------
-- tappa_app reads every column and inserts an event by naming its unit, its week, its action and its actor, a snapshot row
-- by naming its lock, its person and its numbers; id, created_at and tx_id are the database's. No UPDATE, DELETE or
-- TRUNCATE.
REVOKE ALL ON work_week_locks FROM tappa_app;
GRANT SELECT (id, tenant_id, location_id, department_id, week_start, action, actor_id, created_at, tx_id)
    ON work_week_locks TO tappa_app;
GRANT INSERT (tenant_id, location_id, department_id, week_start, action, actor_id) ON work_week_locks TO tappa_app;
REVOKE ALL ON work_week_lock_days FROM tappa_app;
GRANT SELECT (id, tenant_id, lock_id, employee_id, work_date, unit_minutes, elsewhere_minutes, created_at)
    ON work_week_lock_days TO tappa_app;
GRANT INSERT (tenant_id, lock_id, employee_id, work_date, unit_minutes, elsewhere_minutes) ON work_week_lock_days TO tappa_app;
REVOKE ALL ON work_week_lock_people FROM tappa_app;
GRANT SELECT (id, tenant_id, lock_id, employee_id, total_minutes, rows_seen, home, created_at)
    ON work_week_lock_people TO tappa_app;
GRANT INSERT (tenant_id, lock_id, employee_id, total_minutes, rows_seen, home) ON work_week_lock_people TO tappa_app;

-- +goose Down
-- 🔴 A DOWN OVER AN EVENT REFUSES: a lock is a manager's statement about a week, with its snapshot, and nothing could
-- write it back. The runner check first (the tables are FORCE RLS: only a role that sees every row judges "no row"), then
-- every table this file touched, in one statement, with lock_timeout (the tap path reads four of them).
SET LOCAL lock_timeout = '1s';

-- +goose StatementBegin
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_roles
                    WHERE rolname = current_user AND (rolsuper OR rolbypassrls)) THEN
        RAISE EXCEPTION 'migration 00161 Down: the running role is neither superuser nor BYPASSRLS; under FORCE ROW LEVEL SECURITY it would see no week lock and drop them unseen. Run the migrations as tappa_owner. Nothing was changed.'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
END
$$;
-- +goose StatementEnd

LOCK TABLE public.work_week_locks, public.work_week_lock_days, public.work_week_lock_people,
           public.transaction_reviews, public.punch_claim_decisions, public.transaction_voids,
           public.leave_records, public.leave_steps, public.employee_unit_assignments,
           public.employee_day_cutoff_history, public.employee_day_cutoff_exceptions, public.day_cutoff_tier_history,
           public.tenants, public.locations, public.departments, public.admin_users
    IN ACCESS EXCLUSIVE MODE;

-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM public.work_week_locks) THEN
        RAISE EXCEPTION 'migration 00161 Down: work_week_locks holds an event; going down would lose it and its snapshot. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

DROP TRIGGER day_cutoff_tier_history_hr_weeks_are_open ON public.day_cutoff_tier_history;
DROP TRIGGER employee_day_cutoff_exceptions_hr_weeks_are_open ON public.employee_day_cutoff_exceptions;
DROP TRIGGER employee_day_cutoff_history_hr_weeks_are_open ON public.employee_day_cutoff_history;
DROP TRIGGER employee_unit_assignments_hr_week_is_open ON public.employee_unit_assignments;
DROP TRIGGER leave_steps_hr_week_is_open ON public.leave_steps;
DROP TRIGGER leave_records_hr_week_is_open ON public.leave_records;
DROP TRIGGER transaction_voids_hr_week_is_open ON public.transaction_voids;
DROP TRIGGER punch_claim_decisions_hr_week_is_open ON public.punch_claim_decisions;
DROP TRIGGER transaction_reviews_hr_week_is_open ON public.transaction_reviews;
DROP FUNCTION public.tappa_hr_day_cutoff_weeks_are_open();
DROP FUNCTION public.tappa_hr_unit_assignment_week_is_open();
DROP FUNCTION public.tappa_hr_leave_week_is_open();
DROP FUNCTION public.tappa_hr_punch_week_is_open();
DROP FUNCTION public.tappa_hr_weeks_open_from(uuid, text, uuid, uuid, uuid, date);
DROP FUNCTION public.tappa_hr_week_open(uuid, uuid, date);
DROP FUNCTION public.tappa_hr_week_open(uuid, uuid, timestamptz);
DROP FUNCTION public.tappa_hr_unit_week_open(uuid, uuid, uuid, date, boolean);
DROP FUNCTION public.tappa_hr_declared(uuid, uuid, date);
DROP FUNCTION public.tappa_hr_home_unit(uuid, uuid, date);
DROP TABLE public.work_week_lock_days;
DROP TABLE public.work_week_lock_people;
DROP TABLE public.work_week_locks;
DROP FUNCTION public.work_week_lock_snapshot_sealed();
DROP FUNCTION public.work_week_locks_belt();
