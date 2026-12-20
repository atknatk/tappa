-- 00142 -- M17-12 (ADR 0052 "M17-12 uygulama notu"; docs/plan/m17-ik.md M17-12): a unit's shift plan as concrete
-- day rows, the unit's named weekly templates, and the parent/child log of every plan write.
--
-- NORMATIVE SOURCES: docs/plan/m17-ik.md M17-12 (the card and its eight choices) and Faz B's "Liste düzeltmesi";
-- CLAUDE.md §4.3 (the append-only family: 00021's pattern), §4.5, §6 (the five; the `arwd` rule of ADR 0028 §1;
-- a new actor column is NOT NULL with a composite key; the application does not write a time a decision reads).
--
-- FOUR TABLES.
--   planned_shifts        one worked slice of one day: the employee, the unit, the date, start and end. A day may hold
--                         several rows (a split shift, two units -- no uniqueness). Only worked slices: a day's leave
--                         label (weekly off, day off, annual ...) is the leave record's (Liste düzeltmesi 1), so there is
--                         no off_type column and no second store of the same fact.
--   shift_log             the plan's log: a PARENT entry per write (replace_days | copy_week | apply_template) and a
--                         CHILD per row it touched (created | removed). A replaced row is never deleted or updated: it
--                         is REMOVED by its 'removed' child (the card's choice 1 (d)), so the live plan is "rows with no
--                         removed child" and the log is part of the state -- it is never pruned.
--   shift_templates       a unit's named weekly template (soft delete: deleted_by; deleted_at is the trigger's).
--   shift_template_slots  a template's frozen slices: an employee, a day offset (0 = Monday) and either two times or
--                         one leave code of the closed six (a template is a snapshot, not a fact; HR-REF §2.10 keeps
--                         the label). Configuration, not evidence: SELECT and INSERT only, no trigger.
--
-- THE UNIT is M17-08's pair (location_id NOT NULL, department_id NULL). That the department sits under that venue is
-- the writer's query's to hold (M17-08 hand-over (b): INSERT ... SELECT from departments), not a key here -- a new
-- unique key on departments would touch a parent of the tap path. Named cost: the owner or an ops connection can
-- write a mismatched pair.
--
-- TIMES are `time`, to the minute, with no sentinel (locations.shift_start/shift_end's precedent): the seconds are
-- zero, the value is below 24:00 (`time` accepts 24:00), start <> end (the source refuses it in its UI alone;
-- Tappa refuses it on the server too). A slice whose end is before its start runs past midnight and stays on the
-- date it starts. The 15-minute step is the input's rule, not the schema's.
--
-- THE THREE BELTS (the card's choice 6: the actor and the plan lock bind the tappa_app session alone; append-only,
-- the child's fit and the created entry bind every role):
--   * THE ACTOR. A row's created_by (a template's deleted_by on its deletion) is the transaction's verified actor,
--     the marker read by current_setting('tappa.admin_actor', true) -- 00127's check. Only for tappa_app: the seed
--     and the later phases' past-week fixtures write as the owner, who cannot set the marker (R5d) and can disable
--     any trigger anyway. A NAMED DEPARTURE from 00127's "the owner too".
--   * THE PLAN LOCK. A planned row, and a 'removed' child (read through the row it names), may not land in a week
--     whose plan has locked: the week's Monday 00:00 in tenants.timezone, clock_timestamp() >= that instant
--     (HR-REF §2.5; workweek.Week.Locked). The rule is Go's (M17-14); this holds the same ban in the database. The
--     instant is tappa_local_day_start, which is internal/domain/workweek.StartOfDay's search written in SQL: a
--     plain `monday::timestamp AT TIME ZONE zone` answers the LATER of two midnights where clocks go back at
--     midnight (PostgreSQL reads an ambiguous wall time in the offset after the change), which would be a belt
--     looser than the rule. Refused with SQLSTATE TS001 (constraint shift_plan_week_is_open); M17-14 maps it to
--     ErrWeekLocked. Only for tappa_app (choice 6): named cost, an owner connection can write into a locked week.
--   * THE CHILD'S FIT. A child names a parent entry of its own business and writer, and the unit it names is both
--     the parent's and the row's: one unit's write removes only its own rows (HR-REF §2.12/2), so every log entry
--     belongs to exactly one unit and M17-16's view reads the scope from the unit.
--   * THE CREATED ENTRY. A planned row is not committed without its 'created' child: a DEFERRABLE INITIALLY
--     DEFERRED constraint trigger looks for it at commit. The log covers every row, not only the removals.
--
-- THE BELTS ARE AFTER ROW TRIGGERS (the card wrote BEFORE for the lock and the child): they read the row as
-- stored, after every BEFORE trigger and every CHECK -- a BEFORE trigger sorting after them cannot rewrite the date
-- or the unit past the check (00127's audit round 1), and a CHECK has already refused an infinite date.
--
-- THE LOG IS IN THE SAME TRANSACTION (a named departure from HR-REF §2.2, which swallows a log failure): here the
-- log is the removal itself, so a log write that fails fails the plan write (CLAUDE.md §7, no swallowing).
-- Templates write no log: their save and delete are one audit_log row each (shift_template.saved / .deleted; the
-- detail carries ids and the slot count, never the name) -- M17-15's.
--
-- KEPT UNITS (ON DELETE RESTRICT): a venue or department a plan row, a log entry or a template names cannot be
-- deleted; the panel answers with a sentence of its own (internal/domain/tenant ErrVenueInShiftPlan /
-- ErrDepartmentInShiftPlan). No personal data: none of K6's fields is here, so the two ops roles are not taken back
-- (M17-03 and M17-08's precedent). The template's name is the manager's free text and stays out of audit_log.
-- Holding: the plan is one business's; every key is composite on tenant_id, so a partner's person or venue cannot
-- be planned (ADR 0027 is untouched).
--
-- LOCKS (measured by TestShiftPlan00142_TheUpTakesNoLockATapWaitsFor): the composite keys take SHARE ROW EXCLUSIVE on
-- their parents -- tenants, employees, locations, departments, admin_users -- until the commit, and nothing stronger
-- on any existing table. A tap's FOR KEY SHARE (ROW SHARE) does not conflict with it; their writers wait for the
-- length of this file, which writes no row. lock_timeout comes first. deploy/README.md "M17-12".

-- +goose Up
SET LOCAL lock_timeout = '1s';

-- +goose StatementBegin
DO $$
BEGIN
    IF pg_catalog.to_regclass('public.planned_shifts') IS NOT NULL
       OR pg_catalog.to_regclass('public.shift_log') IS NOT NULL
       OR pg_catalog.to_regclass('public.shift_templates') IS NOT NULL
       OR pg_catalog.to_regclass('public.shift_template_slots') IS NOT NULL
       OR pg_catalog.to_regprocedure('public.tappa_local_day_start(date, text)') IS NOT NULL
       OR pg_catalog.to_regprocedure('public.shift_plan_names_the_actor()') IS NOT NULL
       OR pg_catalog.to_regprocedure('public.shift_plan_week_is_open()') IS NOT NULL
       OR pg_catalog.to_regprocedure('public.shift_log_child_fits_its_parent()') IS NOT NULL
       OR pg_catalog.to_regprocedure('public.planned_shifts_carry_a_created_entry()') IS NOT NULL
       OR pg_catalog.to_regprocedure('public.shift_templates_stamp_the_deletion()') IS NOT NULL THEN
        RAISE EXCEPTION 'migration 00142 (M17-12) creates the shift plan''s four tables and their functions, and one of them is already there. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    -- 00126's rule for every trigger that reads the actor: no role or database default may name it (a standing
    -- marker would make every session's rows carry it).
    IF EXISTS (SELECT 1 FROM pg_catalog.pg_db_role_setting AS s, pg_catalog.unnest(s.setconfig) AS c(kv)
                WHERE pg_catalog.lower(pg_catalog.split_part(c.kv, '=', 1)) IN ('tappa.admin_actor', 'tappa.admin_actor_source')) THEN
        RAISE EXCEPTION 'migration 00142 (M17-12): a role or database default (ALTER ROLE / ALTER DATABASE ... SET) names the actor marker or its source; every session would carry a standing actor. Reset it, then migrate again. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

-- --- the first instant of a local day ----------------------------------------------------------------------------
-- internal/domain/workweek.StartOfDay in SQL: local midnight when that is the day's first instant, otherwise a
-- bisection over whole seconds of the 96 hours around it for the first instant whose local date is the day (the
-- local date never runs backwards; zone transitions fall on whole seconds). Sao Paulo 2018-11-04 and Tehran
-- 2021-03-22 skip midnight (the day begins at 01:00), Amman 2021-10-29 repeats it (the day begins at the FIRST
-- one). STABLE, not IMMUTABLE: a tzdata release changes the rules. tappa_app executes it because the plan lock --
-- an INVOKER trigger -- calls it as the writer; it reads no table and takes no tenant.
-- +goose StatementBegin
CREATE FUNCTION public.tappa_local_day_start(p_day date, p_zone text)
    RETURNS timestamptz
    LANGUAGE plpgsql
    STABLE
    STRICT
    SECURITY INVOKER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_first timestamptz;
    v_lo    bigint;
    v_hi    bigint;
    v_mid   bigint;
BEGIN
    IF NOT pg_catalog.isfinite(p_day) THEN
        RAISE EXCEPTION 'tappa_local_day_start: an infinite date has no first instant'
            USING ERRCODE = 'invalid_parameter_value';
    END IF;
    v_first := p_day::timestamp AT TIME ZONE p_zone;
    IF (v_first AT TIME ZONE p_zone)::date = p_day
       AND ((v_first - interval '1 microsecond') AT TIME ZONE p_zone)::date < p_day THEN
        RETURN v_first;
    END IF;
    v_lo := pg_catalog.floor(EXTRACT(EPOCH FROM v_first - interval '48 hours'))::bigint;
    v_hi := pg_catalog.floor(EXTRACT(EPOCH FROM v_first + interval '48 hours'))::bigint;
    WHILE v_hi - v_lo > 1 LOOP
        v_mid := v_lo + (v_hi - v_lo) / 2;
        IF (pg_catalog.to_timestamp(v_mid::double precision) AT TIME ZONE p_zone)::date >= p_day THEN
            v_hi := v_mid;
        ELSE
            v_lo := v_mid;
        END IF;
    END LOOP;
    RETURN pg_catalog.to_timestamp(v_hi::double precision);
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION public.tappa_local_day_start(date, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION public.tappa_local_day_start(date, text) TO tappa_app;

-- --- the tables ----------------------------------------------------------------------------------------------------
CREATE TABLE planned_shifts (
    id            uuid        NOT NULL DEFAULT gen_random_uuid(),
    tenant_id     uuid        NOT NULL REFERENCES tenants (id) ON DELETE RESTRICT,
    employee_id   uuid        NOT NULL,
    location_id   uuid        NOT NULL,
    department_id uuid,
    work_date     date        NOT NULL,
    start_time    time        NOT NULL,
    end_time      time        NOT NULL,
    created_by    uuid        NOT NULL,
    created_at    timestamptz NOT NULL DEFAULT clock_timestamp(),
    CONSTRAINT planned_shifts_pkey PRIMARY KEY (id),
    -- The log's children name a row with this pair.
    CONSTRAINT planned_shifts_id_tenant_key UNIQUE (id, tenant_id),
    CONSTRAINT planned_shifts_employee_fk FOREIGN KEY (employee_id, tenant_id)
        REFERENCES employees (id, tenant_id) ON DELETE RESTRICT,
    CONSTRAINT planned_shifts_location_fk FOREIGN KEY (location_id, tenant_id)
        REFERENCES locations (id, tenant_id) ON DELETE RESTRICT,
    -- MATCH SIMPLE: a venue unit (department_id NULL) is not checked against departments.
    CONSTRAINT planned_shifts_department_fk FOREIGN KEY (department_id, tenant_id)
        REFERENCES departments (id, tenant_id) ON DELETE RESTRICT,
    CONSTRAINT planned_shifts_created_by_fk FOREIGN KEY (created_by, tenant_id)
        REFERENCES admin_users (id, tenant_id) ON DELETE RESTRICT,
    -- EXTRACT and comparisons of 'infinity' answer NULL or pass, and a NULL CHECK passes (00127's measurement).
    CONSTRAINT planned_shifts_work_date_finite CHECK (isfinite(work_date)),
    -- EXTRACT(SECOND ...) carries the fraction too: 09:00:00.5 is refused with 09:00:30.
    CONSTRAINT planned_shifts_times_on_the_minute CHECK (EXTRACT(SECOND FROM start_time) = 0 AND EXTRACT(SECOND FROM end_time) = 0),
    CONSTRAINT planned_shifts_times_within_a_day CHECK (start_time < time '24:00' AND end_time < time '24:00'),
    CONSTRAINT planned_shifts_start_is_not_the_end CHECK (start_time <> end_time)
);

-- tenant_id leads (CLAUDE.md §6): a unit's week, and one person's day (the cross-unit overlap, "also scheduled at
-- other branches").
CREATE INDEX planned_shifts_tenant_location_date_idx ON planned_shifts (tenant_id, location_id, work_date);
CREATE INDEX planned_shifts_tenant_employee_date_idx ON planned_shifts (tenant_id, employee_id, work_date);

CREATE TABLE shift_templates (
    id            uuid        NOT NULL DEFAULT gen_random_uuid(),
    tenant_id     uuid        NOT NULL REFERENCES tenants (id) ON DELETE RESTRICT,
    location_id   uuid        NOT NULL,
    department_id uuid,
    name          text        NOT NULL,
    source_monday date        NOT NULL,
    created_by    uuid        NOT NULL,
    created_at    timestamptz NOT NULL DEFAULT clock_timestamp(),
    deleted_by    uuid,
    deleted_at    timestamptz,
    CONSTRAINT shift_templates_pkey PRIMARY KEY (id),
    CONSTRAINT shift_templates_id_tenant_key UNIQUE (id, tenant_id),
    CONSTRAINT shift_templates_location_fk FOREIGN KEY (location_id, tenant_id)
        REFERENCES locations (id, tenant_id) ON DELETE RESTRICT,
    CONSTRAINT shift_templates_department_fk FOREIGN KEY (department_id, tenant_id)
        REFERENCES departments (id, tenant_id) ON DELETE RESTRICT,
    CONSTRAINT shift_templates_created_by_fk FOREIGN KEY (created_by, tenant_id)
        REFERENCES admin_users (id, tenant_id) ON DELETE RESTRICT,
    CONSTRAINT shift_templates_deleted_by_fk FOREIGN KEY (deleted_by, tenant_id)
        REFERENCES admin_users (id, tenant_id) ON DELETE RESTRICT,
    CONSTRAINT shift_templates_name_length CHECK (char_length(name) BETWEEN 1 AND 120),
    CONSTRAINT shift_templates_name_trimmed CHECK (name !~ '(^[[:space:]]|[[:space:]]$)'),
    -- The week it was saved from (PAGES §A.14/10's "from which week").
    CONSTRAINT shift_templates_source_week_is_a_monday CHECK (isfinite(source_monday) AND EXTRACT(ISODOW FROM source_monday) = 1),
    CONSTRAINT shift_templates_deleted_together CHECK ((deleted_by IS NULL) = (deleted_at IS NULL))
);

-- A unit lists its live templates by name, and two of them are never told apart by case alone. NULLS NOT DISTINCT
-- (PG15+; the repository runs PG17): two venue-unit templates (department_id NULL) of one name collide too.
CREATE UNIQUE INDEX shift_templates_live_name_key ON shift_templates (tenant_id, location_id, department_id, lower(name)) NULLS NOT DISTINCT WHERE deleted_at IS NULL;

CREATE TABLE shift_template_slots (
    id          uuid     NOT NULL DEFAULT gen_random_uuid(),
    tenant_id   uuid     NOT NULL REFERENCES tenants (id) ON DELETE RESTRICT,
    template_id uuid     NOT NULL,
    employee_id uuid     NOT NULL,
    day_offset  smallint NOT NULL,
    start_time  time,
    end_time    time,
    off_code    text,
    CONSTRAINT shift_template_slots_pkey PRIMARY KEY (id),
    CONSTRAINT shift_template_slots_template_fk FOREIGN KEY (template_id, tenant_id)
        REFERENCES shift_templates (id, tenant_id) ON DELETE RESTRICT,
    CONSTRAINT shift_template_slots_employee_fk FOREIGN KEY (employee_id, tenant_id)
        REFERENCES employees (id, tenant_id) ON DELETE RESTRICT,
    CONSTRAINT shift_template_slots_day_in_the_week CHECK (day_offset BETWEEN 0 AND 6),
    -- Either the two times or one code -- never both, never neither.
    CONSTRAINT shift_template_slots_hours_or_a_code CHECK (
        (start_time IS NOT NULL AND end_time IS NOT NULL AND off_code IS NULL)
        OR (start_time IS NULL AND end_time IS NULL AND off_code IS NOT NULL)),
    CONSTRAINT shift_template_slots_times_on_the_minute CHECK (EXTRACT(SECOND FROM start_time) = 0 AND EXTRACT(SECOND FROM end_time) = 0),
    CONSTRAINT shift_template_slots_times_within_a_day CHECK (start_time < time '24:00' AND end_time < time '24:00'),
    CONSTRAINT shift_template_slots_start_is_not_the_end CHECK (start_time <> end_time),
    -- The source's leave type codes (HR-REF §3.1.1), not the roster's short names.
    CONSTRAINT shift_template_slots_off_code_known CHECK (off_code IN ('weekly_off', 'day_off', 'annual', 'unpaid', 'sick', 'maternity'))
);

CREATE INDEX shift_template_slots_tenant_template_idx ON shift_template_slots (tenant_id, template_id);

CREATE TABLE shift_log (
    id            uuid        NOT NULL DEFAULT gen_random_uuid(),
    tenant_id     uuid        NOT NULL REFERENCES tenants (id) ON DELETE RESTRICT,
    parent_id     uuid,
    kind          text        NOT NULL,
    location_id   uuid        NOT NULL,
    department_id uuid,
    shift_id      uuid,
    template_id   uuid,
    source_monday date,
    created_by    uuid        NOT NULL,
    created_at    timestamptz NOT NULL DEFAULT clock_timestamp(),
    CONSTRAINT shift_log_pkey PRIMARY KEY (id),
    CONSTRAINT shift_log_id_tenant_key UNIQUE (id, tenant_id),
    CONSTRAINT shift_log_parent_fk FOREIGN KEY (parent_id, tenant_id)
        REFERENCES shift_log (id, tenant_id) ON DELETE RESTRICT,
    CONSTRAINT shift_log_location_fk FOREIGN KEY (location_id, tenant_id)
        REFERENCES locations (id, tenant_id) ON DELETE RESTRICT,
    CONSTRAINT shift_log_department_fk FOREIGN KEY (department_id, tenant_id)
        REFERENCES departments (id, tenant_id) ON DELETE RESTRICT,
    CONSTRAINT shift_log_shift_fk FOREIGN KEY (shift_id, tenant_id)
        REFERENCES planned_shifts (id, tenant_id) ON DELETE RESTRICT,
    CONSTRAINT shift_log_template_fk FOREIGN KEY (template_id, tenant_id)
        REFERENCES shift_templates (id, tenant_id) ON DELETE RESTRICT,
    CONSTRAINT shift_log_created_by_fk FOREIGN KEY (created_by, tenant_id)
        REFERENCES admin_users (id, tenant_id) ON DELETE RESTRICT,
    CONSTRAINT shift_log_kind_known CHECK (kind IN ('replace_days', 'copy_week', 'apply_template', 'created', 'removed')),
    -- A parent stands alone; a child names its parent and the row it created or removed.
    CONSTRAINT shift_log_parents_stand_alone CHECK ((parent_id IS NULL) = (kind IN ('replace_days', 'copy_week', 'apply_template'))),
    CONSTRAINT shift_log_children_name_a_shift CHECK ((shift_id IS NOT NULL) = (kind IN ('created', 'removed'))),
    CONSTRAINT shift_log_template_on_apply_only CHECK ((template_id IS NOT NULL) = (kind = 'apply_template')),
    CONSTRAINT shift_log_source_week_on_copy_only CHECK ((source_monday IS NOT NULL) = (kind = 'copy_week')),
    CONSTRAINT shift_log_source_week_is_a_monday CHECK (source_monday IS NULL OR (isfinite(source_monday) AND EXTRACT(ISODOW FROM source_monday) = 1))
);

-- One 'created' and one 'removed' per row. The second is the live read's anti-join index: every reader writes
-- NOT EXISTS (SELECT 1 FROM shift_log ... kind = 'removed' AND shift_id = s.id).
CREATE UNIQUE INDEX shift_log_one_created_key ON shift_log (tenant_id, shift_id) WHERE kind = 'created';
CREATE UNIQUE INDEX shift_log_one_removed_key ON shift_log (tenant_id, shift_id) WHERE kind = 'removed';
-- The log view's filters (HR-REF §2.2, §2.11): the unit and the date range, the writer, a parent's children.
CREATE INDEX shift_log_tenant_unit_at_idx ON shift_log (tenant_id, location_id, created_at);
CREATE INDEX shift_log_tenant_writer_at_idx ON shift_log (tenant_id, created_by, created_at);
CREATE INDEX shift_log_tenant_parent_idx ON shift_log (tenant_id, parent_id);

-- --- RLS: the five (CLAUDE.md §6) ---------------------------------------------------------------------------------
ALTER TABLE planned_shifts ENABLE ROW LEVEL SECURITY;
ALTER TABLE planned_shifts FORCE ROW LEVEL SECURITY;
CREATE POLICY planned_shifts_tenant_isolation ON planned_shifts
    USING      (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

ALTER TABLE shift_log ENABLE ROW LEVEL SECURITY;
ALTER TABLE shift_log FORCE ROW LEVEL SECURITY;
CREATE POLICY shift_log_tenant_isolation ON shift_log
    USING      (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

ALTER TABLE shift_templates ENABLE ROW LEVEL SECURITY;
ALTER TABLE shift_templates FORCE ROW LEVEL SECURITY;
CREATE POLICY shift_templates_tenant_isolation ON shift_templates
    USING      (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

ALTER TABLE shift_template_slots ENABLE ROW LEVEL SECURITY;
ALTER TABLE shift_template_slots FORCE ROW LEVEL SECURITY;
CREATE POLICY shift_template_slots_tenant_isolation ON shift_template_slots
    USING      (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

-- --- append-only for every role (00021's pattern): the plan and its log ------------------------------------------
CREATE TRIGGER planned_shifts_no_mutation
    BEFORE UPDATE OR DELETE ON planned_shifts
    FOR EACH ROW EXECUTE FUNCTION tappa_forbid_mutation();
CREATE TRIGGER planned_shifts_no_truncate
    BEFORE TRUNCATE ON planned_shifts
    FOR EACH STATEMENT EXECUTE FUNCTION tappa_forbid_mutation();
CREATE TRIGGER shift_log_no_mutation
    BEFORE UPDATE OR DELETE ON shift_log
    FOR EACH ROW EXECUTE FUNCTION tappa_forbid_mutation();
CREATE TRIGGER shift_log_no_truncate
    BEFORE TRUNCATE ON shift_log
    FOR EACH STATEMENT EXECUTE FUNCTION tappa_forbid_mutation();

-- --- the trigger functions ----------------------------------------------------------------------------------------
-- Each: SECURITY INVOKER written out, owned by tappa_owner, search_path pinned, EXECUTE in the owner alone (T138's
-- shape; a trigger fires without an EXECUTE check), body asserting the tables and events it is bound to.

-- THE ACTOR (choice 6: the tappa_app session alone). An insert's created_by, a template deletion's deleted_by, is the
-- marker; no marker, an empty one or another admin's refuses (42501), one that is not a uuid fails its cast (22P02).
-- +goose StatementBegin
CREATE FUNCTION public.shift_plan_names_the_actor()
    RETURNS trigger
    LANGUAGE plpgsql
    SECURITY INVOKER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_actor  uuid;
    v_writer uuid;
BEGIN
    IF TG_WHEN <> 'AFTER' OR TG_LEVEL <> 'ROW' OR TG_OP NOT IN ('INSERT', 'UPDATE')
       OR TG_RELID NOT IN ('public.planned_shifts'::pg_catalog.regclass, 'public.shift_log'::pg_catalog.regclass,
                           'public.shift_templates'::pg_catalog.regclass)
       OR (TG_OP = 'UPDATE' AND TG_RELID <> 'public.shift_templates'::pg_catalog.regclass) THEN
        RAISE EXCEPTION 'shift_plan_names_the_actor: bound to a table or an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF current_user <> 'tappa_app' THEN
        RETURN NULL;
    END IF;
    IF TG_OP = 'UPDATE' THEN
        v_writer := NEW.deleted_by;
    ELSE
        v_writer := NEW.created_by;
    END IF;
    v_actor := NULLIF(pg_catalog.current_setting('tappa.admin_actor', true), '')::uuid;
    IF v_actor IS NULL OR v_writer IS DISTINCT FROM v_actor THEN
        RAISE EXCEPTION 'a shift plan write from the panel names the transaction''s verified actor as its writer'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION public.shift_plan_names_the_actor() FROM PUBLIC;

-- THE PLAN LOCK (choice 6: the tappa_app session alone). The day is the row's; for a 'removed' child, the day of the
-- row it names. The week locks at its Monday's first instant in the business's zone, inclusive. A day or a zone that
-- cannot be read in this context refuses (fail closed).
-- +goose StatementBegin
CREATE FUNCTION public.shift_plan_week_is_open()
    RETURNS trigger
    LANGUAGE plpgsql
    SECURITY INVOKER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_day  date;
    v_zone text;
    v_lock timestamptz;
BEGIN
    IF TG_WHEN <> 'AFTER' OR TG_LEVEL <> 'ROW' OR TG_OP <> 'INSERT'
       OR TG_RELID NOT IN ('public.planned_shifts'::pg_catalog.regclass, 'public.shift_log'::pg_catalog.regclass) THEN
        RAISE EXCEPTION 'shift_plan_week_is_open: bound to a table or an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF current_user <> 'tappa_app' THEN
        RETURN NULL;
    END IF;
    IF TG_RELID = 'public.planned_shifts'::pg_catalog.regclass THEN
        v_day := NEW.work_date;
    ELSE
        IF NEW.kind <> 'removed' THEN
            RETURN NULL;
        END IF;
        SELECT s.work_date INTO v_day
          FROM public.planned_shifts AS s
         WHERE s.tenant_id = NEW.tenant_id AND s.id = NEW.shift_id;
    END IF;
    SELECT t.timezone INTO v_zone FROM public.tenants AS t WHERE t.id = NEW.tenant_id;
    IF v_day IS NULL OR v_zone IS NULL THEN
        RAISE EXCEPTION 'the shift plan''s week is checked against the business''s zone, and the row or the business cannot be read in this context'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    v_lock := public.tappa_local_day_start(v_day - (EXTRACT(ISODOW FROM v_day)::integer - 1), v_zone);
    IF v_lock IS NULL OR pg_catalog.clock_timestamp() >= v_lock THEN
        RAISE EXCEPTION 'the shift plan of the week of % is locked: its Monday has begun in the business''s zone', v_day
            USING ERRCODE = 'TS001', CONSTRAINT = 'shift_plan_week_is_open';
    END IF;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION public.shift_plan_week_is_open() FROM PUBLIC;

-- THE CHILD'S FIT (every role). The parent is found by its id alone and its tenant compared, so a parent of another
-- business is refused for the owner too (tappa_app does not see it at all).
-- +goose StatementBegin
CREATE FUNCTION public.shift_log_child_fits_its_parent()
    RETURNS trigger
    LANGUAGE plpgsql
    SECURITY INVOKER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_parent_tenant uuid;
    v_parent_kind   text;
    v_parent_writer uuid;
    v_parent_loc    uuid;
    v_parent_dep    uuid;
    v_shift_loc     uuid;
    v_shift_dep     uuid;
BEGIN
    IF TG_WHEN <> 'AFTER' OR TG_LEVEL <> 'ROW' OR TG_OP <> 'INSERT'
       OR TG_RELID <> 'public.shift_log'::pg_catalog.regclass THEN
        RAISE EXCEPTION 'shift_log_child_fits_its_parent: bound to a table or an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF NEW.parent_id IS NULL THEN
        RETURN NULL;
    END IF;
    SELECT l.tenant_id, l.kind, l.created_by, l.location_id, l.department_id
      INTO v_parent_tenant, v_parent_kind, v_parent_writer, v_parent_loc, v_parent_dep
      FROM public.shift_log AS l
     WHERE l.id = NEW.parent_id;
    IF v_parent_tenant IS NULL OR v_parent_tenant <> NEW.tenant_id
       OR v_parent_kind NOT IN ('replace_days', 'copy_week', 'apply_template') THEN
        RAISE EXCEPTION 'a shift log child names a replace, copy or template entry of its own business as its parent'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'shift_log_child_has_a_parent_entry';
    END IF;
    IF v_parent_writer IS DISTINCT FROM NEW.created_by THEN
        RAISE EXCEPTION 'a shift log child is written by the writer of its parent entry'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'shift_log_child_shares_its_parents_writer';
    END IF;
    IF v_parent_loc IS DISTINCT FROM NEW.location_id OR v_parent_dep IS DISTINCT FROM NEW.department_id THEN
        RAISE EXCEPTION 'a shift log child names the unit of its parent entry'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'shift_log_child_names_its_parents_unit';
    END IF;
    SELECT s.location_id, s.department_id INTO v_shift_loc, v_shift_dep
      FROM public.planned_shifts AS s
     WHERE s.tenant_id = NEW.tenant_id AND s.id = NEW.shift_id;
    IF v_shift_loc IS NULL OR v_shift_loc <> NEW.location_id OR v_shift_dep IS DISTINCT FROM NEW.department_id THEN
        RAISE EXCEPTION 'a shift log child names the unit of the row it created or removed: one unit''s write touches only its own rows'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'shift_log_child_names_its_shifts_unit';
    END IF;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION public.shift_log_child_fits_its_parent() FROM PUBLIC;

-- THE CREATED ENTRY (every role), at commit.
-- +goose StatementBegin
CREATE FUNCTION public.planned_shifts_carry_a_created_entry()
    RETURNS trigger
    LANGUAGE plpgsql
    SECURITY INVOKER
    SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    IF TG_WHEN <> 'AFTER' OR TG_LEVEL <> 'ROW' OR TG_OP <> 'INSERT'
       OR TG_RELID <> 'public.planned_shifts'::pg_catalog.regclass THEN
        RAISE EXCEPTION 'planned_shifts_carry_a_created_entry: bound to a table or an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF NOT EXISTS (SELECT 1 FROM public.shift_log AS l
                    WHERE l.tenant_id = NEW.tenant_id AND l.shift_id = NEW.id AND l.kind = 'created') THEN
        RAISE EXCEPTION 'a planned shift is written with its created entry in the shift log, in the same transaction'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'planned_shifts_carry_a_created_entry';
    END IF;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION public.planned_shifts_carry_a_created_entry() FROM PUBLIC;

-- A TEMPLATE IS BORN LIVE AND IS DELETED ONCE (every role). deleted_at's one writer is this trigger: the first
-- deleted_by stamps clock_timestamp(); any other change, a second deletion or a named deleted_at is refused.
-- +goose StatementBegin
CREATE FUNCTION public.shift_templates_stamp_the_deletion()
    RETURNS trigger
    LANGUAGE plpgsql
    SECURITY INVOKER
    SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    IF TG_WHEN <> 'BEFORE' OR TG_LEVEL <> 'ROW' OR TG_OP NOT IN ('INSERT', 'UPDATE')
       OR TG_RELID <> 'public.shift_templates'::pg_catalog.regclass THEN
        RAISE EXCEPTION 'shift_templates_stamp_the_deletion: bound to a table or an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF TG_OP = 'INSERT' THEN
        IF NEW.deleted_by IS NOT NULL OR NEW.deleted_at IS NOT NULL THEN
            RAISE EXCEPTION 'a shift template is born live'
                USING ERRCODE = 'check_violation', CONSTRAINT = 'shift_templates_born_live';
        END IF;
        RETURN NEW;
    END IF;
    IF OLD.deleted_by IS NOT NULL THEN
        RAISE EXCEPTION 'a deleted shift template stays deleted'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'shift_templates_deleted_once';
    END IF;
    IF NEW.deleted_by IS NULL OR NEW.deleted_at IS DISTINCT FROM OLD.deleted_at
       OR (pg_catalog.to_jsonb(NEW) - 'deleted_by' - 'deleted_at') <> (pg_catalog.to_jsonb(OLD) - 'deleted_by' - 'deleted_at') THEN
        RAISE EXCEPTION 'the one change to a shift template is its deletion'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'shift_templates_only_a_deletion';
    END IF;
    NEW.deleted_at := pg_catalog.clock_timestamp();
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION public.shift_templates_stamp_the_deletion() FROM PUBLIC;

-- --- the bindings ----------------------------------------------------------------------------------------------------
CREATE TRIGGER planned_shifts_name_the_actor
    AFTER INSERT ON planned_shifts
    FOR EACH ROW EXECUTE FUNCTION public.shift_plan_names_the_actor();
CREATE TRIGGER planned_shifts_week_is_open
    AFTER INSERT ON planned_shifts
    FOR EACH ROW EXECUTE FUNCTION public.shift_plan_week_is_open();
CREATE CONSTRAINT TRIGGER planned_shifts_carry_a_created_entry
    AFTER INSERT ON planned_shifts
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW EXECUTE FUNCTION public.planned_shifts_carry_a_created_entry();

CREATE TRIGGER shift_log_child_fits_its_parent
    AFTER INSERT ON shift_log
    FOR EACH ROW
    WHEN (NEW.parent_id IS NOT NULL)
    EXECUTE FUNCTION public.shift_log_child_fits_its_parent();
CREATE TRIGGER shift_log_name_the_actor
    AFTER INSERT ON shift_log
    FOR EACH ROW EXECUTE FUNCTION public.shift_plan_names_the_actor();
CREATE TRIGGER shift_log_week_is_open
    AFTER INSERT ON shift_log
    FOR EACH ROW
    WHEN (NEW.kind = 'removed')
    EXECUTE FUNCTION public.shift_plan_week_is_open();

CREATE TRIGGER shift_templates_stamp_the_deletion
    BEFORE INSERT OR UPDATE ON shift_templates
    FOR EACH ROW EXECUTE FUNCTION public.shift_templates_stamp_the_deletion();
CREATE TRIGGER shift_templates_name_the_actor
    AFTER INSERT OR UPDATE ON shift_templates
    FOR EACH ROW EXECUTE FUNCTION public.shift_plan_names_the_actor();

-- --- tappa_app (ADR 0028 §1's `arwd` rule) ----------------------------------------------------------------------------
-- Production's default ACL hands a new table to tappa_app with four verbs: each starts from nothing. tappa_app reads
-- every column and inserts every column but id and created_at (the database's). The plan and its log: no UPDATE, no
-- DELETE. A template: UPDATE (deleted_by) alone -- its deletion --, never deleted_at. A slot: SELECT and INSERT.
REVOKE ALL ON planned_shifts FROM tappa_app;
GRANT SELECT (id, tenant_id, employee_id, location_id, department_id, work_date, start_time, end_time, created_by, created_at)
    ON planned_shifts TO tappa_app;
GRANT INSERT (tenant_id, employee_id, location_id, department_id, work_date, start_time, end_time, created_by)
    ON planned_shifts TO tappa_app;

REVOKE ALL ON shift_log FROM tappa_app;
GRANT SELECT (id, tenant_id, parent_id, kind, location_id, department_id, shift_id, template_id, source_monday, created_by, created_at)
    ON shift_log TO tappa_app;
GRANT INSERT (tenant_id, parent_id, kind, location_id, department_id, shift_id, template_id, source_monday, created_by)
    ON shift_log TO tappa_app;

REVOKE ALL ON shift_templates FROM tappa_app;
GRANT SELECT (id, tenant_id, location_id, department_id, name, source_monday, created_by, created_at, deleted_by, deleted_at)
    ON shift_templates TO tappa_app;
GRANT INSERT (tenant_id, location_id, department_id, name, source_monday, created_by)
    ON shift_templates TO tappa_app;
GRANT UPDATE (deleted_by) ON shift_templates TO tappa_app;

REVOKE ALL ON shift_template_slots FROM tappa_app;
GRANT SELECT (id, tenant_id, template_id, employee_id, day_offset, start_time, end_time, off_code)
    ON shift_template_slots TO tappa_app;
GRANT INSERT (tenant_id, template_id, employee_id, day_offset, start_time, end_time, off_code)
    ON shift_template_slots TO tappa_app;

-- +goose Down
-- 🔴 A DOWN OVER A ROW REFUSES (the card): a plan row, a log entry or a template is a manager's decision and nothing
-- could write it back. The runner check comes first (00082's and 00127's guard: the tables are FORCE RLS, so only a
-- role that sees every row may judge "no row"); then the tables the DROP keys -- the four, employees, locations,
-- departments, admin_users and tenants -- are taken in one statement, with lock_timeout.
SET LOCAL lock_timeout = '1s';

-- +goose StatementBegin
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_roles
                    WHERE rolname = current_user AND (rolsuper OR rolbypassrls)) THEN
        RAISE EXCEPTION 'migration 00142 Down: the running role is neither superuser nor BYPASSRLS; under FORCE ROW LEVEL SECURITY it would see no row of the shift plan and remove it unseen. Run the migrations as tappa_owner. Nothing was changed.'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
END
$$;
-- +goose StatementEnd

LOCK TABLE public.shift_log, public.shift_template_slots, public.planned_shifts, public.shift_templates,
           public.employees, public.locations, public.departments, public.admin_users, public.tenants IN ACCESS EXCLUSIVE MODE;

-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM public.planned_shifts) OR EXISTS (SELECT 1 FROM public.shift_log)
       OR EXISTS (SELECT 1 FROM public.shift_templates) OR EXISTS (SELECT 1 FROM public.shift_template_slots) THEN
        RAISE EXCEPTION 'migration 00142 Down: the shift plan holds a row (a planned shift, a log entry or a template); going down would lose it. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

DROP TABLE public.shift_log, public.shift_template_slots, public.planned_shifts, public.shift_templates;
DROP FUNCTION public.shift_plan_names_the_actor();
DROP FUNCTION public.shift_plan_week_is_open();
DROP FUNCTION public.shift_log_child_fits_its_parent();
DROP FUNCTION public.planned_shifts_carry_a_created_entry();
DROP FUNCTION public.shift_templates_stamp_the_deletion();
DROP FUNCTION public.tappa_local_day_start(date, text);
