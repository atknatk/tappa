-- 00144 -- M17-20 (ADR 0052 Ç4, Ç7 and its "M17-20 uygulama notu"; docs/plan/m17-ik.md M17-20): leave in one model --
-- a person's leave record and its append-only lifecycle, the business's six leave types and its HR settings, a
-- person's dated annual entitlement and the business's public holidays. Phase C's one migration.
--
-- EDITED IN PLACE (2026-12-21, security round 2 and the third eye's round 2; 00127's precedent): the file was pushed to
-- the feature branch only -- not on main, applied by no environment but CI and development. The second version adds the
-- commit-time belts' context check (leave_checked_in_its_own_business) and an approved birth's active writer. A local
-- database that applied the first version is rebuilt: `make db-reset`.
--
-- NORMATIVE SOURCES: docs/plan/m17-ik.md M17-20 (the card, its eleven choices, the visibility table, every acceptance
-- criterion) and Faz C's "Liste düzeltmesi"; CLAUDE.md §4.3 (the append-only family: 00021's pattern), §4.5, §6 (the
-- five; the `arwd` rule of ADR 0028 §1; an actor column is NOT NULL with a composite key; the application does not write
-- a time a decision reads), §7 (a new class of personal data: the leave type and the rejection reason).
--
-- SIX TABLES.
--   leave_records              one person's leave of one or more days (append-only). born_status is the BIRTH, never
--                              the current state: the state is derived from the birth and leave_steps (the card's choice
--                              1 (b)). origin = 'shift_plan' <-> born 'planned' <-> a unit and the shift_log parent that
--                              wrote it; a plan record is one day. A Work Hours record carries no unit and may span up
--                              to 366 days.
--   leave_steps                a record's transitions (append-only): submitted (planned -> pending), approved (planned
--                              or pending -> approved), rejected (pending -> rejected, a reason), cancelled (planned,
--                              pending or approved -> cancelled). Each at most once per record (the unique key, ADR
--                              0009's "a second decision cannot exist"); rejected and cancelled are final.
--   leave_types                the business's six types' numbers (configuration): approval, active, and the paid-day
--                              counts of the two limited types. The class and the limit period are the CODE's (Liste
--                              düzeltmesi 1), not columns.
--   hr_settings                the business's HR parameters, one row (configuration; Ç7: parameters, not policy -- not
--                              internal/policy). No column has a default: the value's one source is Go's Malta preset
--                              (M17-21), written by M17-22's materialiser (choice 9). A missing row is a value, not a
--                              permission: the reader answers the preset.
--   annual_leave_entitlements  a person's dated annual allowance (HR-REF §1.1.8). Soft delete: deleted_by; deleted_at is
--                              the trigger's (00142's shift_templates precedent).
--   public_holidays            the business's holidays (HR-REF §3.1.5). name, kind and paid are editable; the date never
--                              moves (delete and add again). Soft delete as above. No country column: the table is the
--                              business's.
--
-- THE BELTS (the card's choice 7: the actor, the self belt, Q90 (b)'s three and the plan lock bind the tappa_app session
-- alone -- the seed and the later phases' fixtures write as the owner; append-only, the lifecycle, "one live record a
-- day", the plan entry's fit and the deletion stamps bind every role, like 00142's child's fit):
--   * THE PERSON'S LEAVE LOCK. pg_advisory_xact_lock(hashtextextended('leave:' || tenant_id || ':' || employee_id, 0)),
--     the uuids in PostgreSQL's text form (Go's uuid.String() is the same). Its own namespace: the tap's person lock is
--     unprefixed (db/queries/transactions.sql) and the plan's is 'shift-plan:'. A plan write takes 'shift-plan:' then
--     'leave:'. M17-22 takes it in Go before it reads; the belts below take it again.
--   * THE LIFECYCLE (TL002, leave_steps_follow_the_lifecycle): a BEFORE INSERT trigger on leave_steps takes the person's
--     leave lock, derives the record's state from its birth and earlier steps and refuses a transition outside choice 2's
--     table. A step the record already carries is left to the unique key (23505): a second decision is the key's to
--     refuse, by name. The trigger does not change NEW.
--   * ONE LIVE RECORD A DAY (TL001, leave_one_live_record_a_day): a DEFERRABLE INITIALLY DEFERRED constraint trigger on
--     leave_records takes the same lock at COMMIT and refuses a record that overlaps another live record of the person
--     (live: no rejected or cancelled step). NAMED LIMIT: it holds under READ COMMITTED -- every application transaction
--     is (WithTenant); under REPEATABLE READ the snapshot predates the lock and a concurrent commit is not seen (M17-05's
--     measurement, Q78). The guarantee is Go's lock; this catches a writer that skipped it.
--   * THE ACTOR (choice 7; 00127/00142's check): created_by -- deleted_by on a deletion -- is the transaction's marker
--     current_setting('tappa.admin_actor', true). AFTER INSERT (and AFTER UPDATE OF deleted_by on the two soft-deleted
--     tables), RETURN NULL, 42501. Its trigger is named to sort first among each table's AFTER triggers.
--   * THE OWN ROW (choice 6, ADR 0037; 42501, leave_not_on_own_row): a manager login linked to the person (employees.
--     admin_user_id) writes no REAL leave of their own row -- a non-planned birth, a submitted / approved / rejected
--     step, the cancellation of a record that is not planned, an annual entitlement or its deletion. Their own planned
--     label and the cancellation of a planned record pass (a plan is gross, it credits nothing -- Ç4). An owner passes.
--   * Q90 (b) (choice 11; 23514 with a constraint name, no id in the message): a 'locations' writer births no approved
--     credit-giving record and approves no planned one (leave_approval_needs_head_office); a pending record is decided
--     by an owner or an 'all' manager (leave_decision_needs_head_office), every decision by an active membership
--     (leave_decision_needs_active_decider); the writer of a pending record -- the actor who put it to pending -- does
--     not decide it, but for an owner with no other eligible approver (leave_decision_four_eyes; 00134's exception,
--     its set read after the owners' lock, in the record's own business's context alone). Credit-giving types: annual,
--     sick, maternity, unpaid. The self belt and Q90's three are ONE AFTER function per table, in the card's order
--     (link -> mode -> membership -> four eyes); the person is read FOR SHARE with the writer's membership in one
--     statement (00133's read) and that row lock lasts until the commit (the named cost, deploy/README.md "M17-20").
--   * THE PLAN LOCK (choice 8; TS001, shift_plan_week_is_open -- the same as 00142, so M17-23 maps one error): a
--     shift_plan record, and a step naming a plan entry (a plan's cancellation), may not land in a week whose plan has
--     locked (its Monday's first instant, tappa_local_day_start). Measured at INSERT and again at COMMIT (00143's
--     lesson). Work Hours writes are not the plan lock's (their lock is M17-31's).
--   * THE PLAN ENTRY'S FIT (every role; 23514): a record's or a step's plan_entry_id names a replace / copy / template
--     parent of shift_log, of the same business and writer, whose unit is the record's -- one unit's plan write removes
--     only its own label (HR-REF §2.12/2).
--
-- ALL BELTS ARE AFTER ROW TRIGGERS but the lifecycle and the two deletion stamps: an AFTER trigger reads the row as
-- stored, after every BEFORE trigger, CHECK and WITH CHECK (M17-12's card correction). The two 00133/00134-shaped
-- bodies were BEFORE there by inheritance; here they assert TG_WHEN = 'AFTER'.
--
-- PERSONAL DATA (the card's visibility table; ADR 0052 K6's extension): a person's leave type -- sickness and maternity
-- above all -- is close to health data (GDPR art. 9) and the rejection reason is free text. The two ops roles
-- (tappa_readonly, tappa_readwrite: BYPASSRLS, production's default ACL hands them every new table) are taken back from
-- leave_records and leave_steps here (00123's DO block, per role). shift_template_slots.off_code is narrowed to the two
-- rest labels below, so no sick or maternity label is ever frozen into a template.
--
-- KEPT UNITS (ON DELETE RESTRICT): a venue or department a leave record names cannot be deleted; the panel says so in its
-- own words (internal/domain/tenant ErrVenueInLeave / ErrDepartmentInLeave). Holding: leave is one business's; every key
-- is composite on tenant_id, so a partner's person cannot be given leave (ADR 0027 is untouched).
--
-- LOCKS (measured by TestLeave00144_TheUpTakesNoLockATapWaitsFor): the composite keys take SHARE ROW EXCLUSIVE on tenants,
-- employees, locations, departments, admin_users and shift_log until the commit; the template CHECK takes ACCESS EXCLUSIVE
-- on shift_template_slots (no deployed binary writes it yet). A tap's FOR KEY SHARE does not conflict; the parents'
-- writers -- the activation's UPDATE employees among them -- wait for the length of this file, which writes no row.
-- lock_timeout comes first. deploy/README.md "M17-20".

-- +goose Up
SET LOCAL lock_timeout = '1s';

-- +goose StatementBegin
DO $$
BEGIN
    IF pg_catalog.to_regclass('public.shift_log') IS NULL OR pg_catalog.to_regclass('public.shift_template_slots') IS NULL
       OR pg_catalog.to_regprocedure('public.tappa_local_day_start(date, text)') IS NULL
       OR pg_catalog.to_regprocedure('public.resolve_admin_owners_by_tenant(uuid)') IS NULL THEN
        RAISE EXCEPTION 'migration 00144 (M17-20) follows 00142 and 00081: shift_log, shift_template_slots, tappa_local_day_start or resolve_admin_owners_by_tenant is not there. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF pg_catalog.to_regclass('public.leave_records') IS NOT NULL
       OR pg_catalog.to_regclass('public.leave_steps') IS NOT NULL
       OR pg_catalog.to_regclass('public.leave_types') IS NOT NULL
       OR pg_catalog.to_regclass('public.hr_settings') IS NOT NULL
       OR pg_catalog.to_regclass('public.annual_leave_entitlements') IS NOT NULL
       OR pg_catalog.to_regclass('public.public_holidays') IS NOT NULL
       OR EXISTS (SELECT 1 FROM pg_catalog.pg_proc
                   WHERE proname IN ('leave_names_the_actor', 'leave_steps_follow_the_lifecycle', 'leave_one_live_record_a_day',
                                     'leave_plan_entry_fits', 'leave_plan_week_is_open', 'leave_records_writer_may_decide',
                                     'leave_steps_writer_may_decide', 'annual_leave_entitlements_stamp_the_deletion',
                                     'annual_leave_entitlements_not_on_own_row', 'public_holidays_keep_their_day'))
       OR EXISTS (SELECT 1 FROM pg_catalog.pg_constraint WHERE conname = 'shift_template_slots_off_code_is_a_rest_label') THEN
        RAISE EXCEPTION 'migration 00144 (M17-20) creates the leave tables, their functions and the template rest-label check, and one of them is already there. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    -- 00126's rule for every trigger that reads the actor: no role or database default may name it.
    IF EXISTS (SELECT 1 FROM pg_catalog.pg_db_role_setting AS s, pg_catalog.unnest(s.setconfig) AS c(kv)
                WHERE pg_catalog.lower(pg_catalog.split_part(c.kv, '=', 1)) IN ('tappa.admin_actor', 'tappa.admin_actor_source')) THEN
        RAISE EXCEPTION 'migration 00144 (M17-20): a role or database default (ALTER ROLE / ALTER DATABASE ... SET) names the actor marker or its source; every session would carry a standing actor. Reset it, then migrate again. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

-- --- the tables ----------------------------------------------------------------------------------------------------
CREATE TABLE leave_records (
    id            uuid        NOT NULL DEFAULT gen_random_uuid(),
    tenant_id     uuid        NOT NULL REFERENCES tenants (id) ON DELETE RESTRICT,
    employee_id   uuid        NOT NULL,
    type_code     text        NOT NULL,
    start_date    date        NOT NULL,
    end_date      date        NOT NULL,
    born_status   text        NOT NULL,
    origin        text        NOT NULL,
    location_id   uuid,
    department_id uuid,
    plan_entry_id uuid,
    created_by    uuid        NOT NULL,
    created_at    timestamptz NOT NULL DEFAULT clock_timestamp(),
    CONSTRAINT leave_records_pkey PRIMARY KEY (id),
    -- The steps name a record with this pair.
    CONSTRAINT leave_records_id_tenant_key UNIQUE (id, tenant_id),
    CONSTRAINT leave_records_employee_fk FOREIGN KEY (employee_id, tenant_id)
        REFERENCES employees (id, tenant_id) ON DELETE RESTRICT,
    -- MATCH SIMPLE: a Work Hours record (no unit) is not checked against locations or departments.
    CONSTRAINT leave_records_location_fk FOREIGN KEY (location_id, tenant_id)
        REFERENCES locations (id, tenant_id) ON DELETE RESTRICT,
    CONSTRAINT leave_records_department_fk FOREIGN KEY (department_id, tenant_id)
        REFERENCES departments (id, tenant_id) ON DELETE RESTRICT,
    CONSTRAINT leave_records_plan_entry_fk FOREIGN KEY (plan_entry_id, tenant_id)
        REFERENCES shift_log (id, tenant_id) ON DELETE RESTRICT,
    CONSTRAINT leave_records_created_by_fk FOREIGN KEY (created_by, tenant_id)
        REFERENCES admin_users (id, tenant_id) ON DELETE RESTRICT,
    -- The source's leave type codes (HR-REF §3.1.1; Faz C's closed six). shift_template_slots' rest labels are a subset.
    CONSTRAINT leave_records_type_code_known CHECK (type_code IN ('weekly_off', 'day_off', 'annual', 'unpaid', 'sick', 'maternity')),
    -- Comparisons with 'infinity' pass, and a NULL CHECK passes (00127's measurement): finiteness first.
    CONSTRAINT leave_records_dates_finite CHECK (isfinite(start_date) AND isfinite(end_date)),
    CONSTRAINT leave_records_range_ordered CHECK (end_date >= start_date),
    -- At most 366 days (HR-REF §3.4/10 counts days, not records).
    -- Written as an addition, not a subtraction: a subtraction of an infinite date raises (22008) instead of answering.
    CONSTRAINT leave_records_range_within_a_year CHECK (end_date <= start_date + 365),
    CONSTRAINT leave_records_born_status_known CHECK (born_status IN ('planned', 'pending', 'approved')),
    CONSTRAINT leave_records_origin_known CHECK (origin IN ('shift_plan', 'work_hours')),
    -- The card's choice 3: a plan record is born planned, names the unit and the parent entry that wrote it, and is one
    -- day; a Work Hours record is none of these (it may be one day too -- the panel writes one day, HR-REF §3.1.2).
    CONSTRAINT leave_records_plan_is_born_planned CHECK ((origin = 'shift_plan') = (born_status = 'planned')),
    CONSTRAINT leave_records_plan_names_its_unit CHECK ((origin = 'shift_plan') = (location_id IS NOT NULL)),
    CONSTRAINT leave_records_plan_names_its_entry CHECK ((origin = 'shift_plan') = (plan_entry_id IS NOT NULL)),
    CONSTRAINT leave_records_plan_is_one_day CHECK (origin <> 'shift_plan' OR start_date = end_date),
    CONSTRAINT leave_records_department_under_a_venue CHECK (department_id IS NULL OR location_id IS NOT NULL)
);

-- tenant_id leads (CLAUDE.md §6). The person's range (overlap, counters, tiers); the plan log; the keys' referencing side
-- (00143's lesson: a RESTRICT check on deleting a venue, a department or an admin would scan otherwise).
CREATE INDEX leave_records_tenant_employee_start_idx ON leave_records (tenant_id, employee_id, start_date);
CREATE INDEX leave_records_tenant_plan_entry_idx ON leave_records (tenant_id, plan_entry_id);
CREATE INDEX leave_records_tenant_location_idx ON leave_records (tenant_id, location_id);
CREATE INDEX leave_records_tenant_department_idx ON leave_records (tenant_id, department_id);
CREATE INDEX leave_records_tenant_writer_idx ON leave_records (tenant_id, created_by);

CREATE TABLE leave_steps (
    id            uuid        NOT NULL DEFAULT gen_random_uuid(),
    tenant_id     uuid        NOT NULL REFERENCES tenants (id) ON DELETE RESTRICT,
    record_id     uuid        NOT NULL,
    step          text        NOT NULL,
    reason        text,
    plan_entry_id uuid,
    created_by    uuid        NOT NULL,
    created_at    timestamptz NOT NULL DEFAULT clock_timestamp(),
    CONSTRAINT leave_steps_pkey PRIMARY KEY (id),
    -- ADR 0009: a transition is written once; its index also leads the record's steps (the live read's anti-join).
    CONSTRAINT leave_steps_one_per_record_key UNIQUE (tenant_id, record_id, step),
    CONSTRAINT leave_steps_record_fk FOREIGN KEY (record_id, tenant_id)
        REFERENCES leave_records (id, tenant_id) ON DELETE RESTRICT,
    CONSTRAINT leave_steps_plan_entry_fk FOREIGN KEY (plan_entry_id, tenant_id)
        REFERENCES shift_log (id, tenant_id) ON DELETE RESTRICT,
    CONSTRAINT leave_steps_created_by_fk FOREIGN KEY (created_by, tenant_id)
        REFERENCES admin_users (id, tenant_id) ON DELETE RESTRICT,
    CONSTRAINT leave_steps_step_known CHECK (step IN ('submitted', 'approved', 'rejected', 'cancelled')),
    -- The one free text is a rejection's reason (HR-REF §3.2.5): mandatory there, nowhere else; trimmed, 1-1000.
    CONSTRAINT leave_steps_reason_on_rejection CHECK ((reason IS NOT NULL) = (step = 'rejected')),
    CONSTRAINT leave_steps_reason_length CHECK (reason IS NULL OR char_length(reason) BETWEEN 1 AND 1000),
    CONSTRAINT leave_steps_reason_trimmed CHECK (reason IS NULL OR reason !~ '(^[[:space:]]|[[:space:]]$)'),
    -- A plan entry names the plan write that removed a planned label: a cancellation alone.
    CONSTRAINT leave_steps_plan_entry_on_cancel_only CHECK (plan_entry_id IS NULL OR step = 'cancelled')
);

CREATE INDEX leave_steps_tenant_plan_entry_idx ON leave_steps (tenant_id, plan_entry_id);
CREATE INDEX leave_steps_tenant_writer_idx ON leave_steps (tenant_id, created_by);

CREATE TABLE leave_types (
    tenant_id         uuid     NOT NULL REFERENCES tenants (id) ON DELETE RESTRICT,
    code              text     NOT NULL,
    requires_approval boolean  NOT NULL,
    active            boolean  NOT NULL,
    full_pay_days     smallint,
    half_pay_days     smallint,
    CONSTRAINT leave_types_pkey PRIMARY KEY (tenant_id, code),
    CONSTRAINT leave_types_code_known CHECK (code IN ('weekly_off', 'day_off', 'annual', 'unpaid', 'sick', 'maternity')),
    -- The two limited types (sick: a calendar year, maternity: a period -- the code's, M17-21) carry both counts; the
    -- others carry neither.
    CONSTRAINT leave_types_days_on_limited_types CHECK (
        (full_pay_days IS NOT NULL) = (code IN ('sick', 'maternity'))
        AND (half_pay_days IS NOT NULL) = (code IN ('sick', 'maternity'))),
    CONSTRAINT leave_types_days_in_range CHECK (full_pay_days BETWEEN 0 AND 366 AND half_pay_days BETWEEN 0 AND 366)
);

CREATE TABLE hr_settings (
    tenant_id           uuid     NOT NULL REFERENCES tenants (id) ON DELETE RESTRICT,
    leave_divisor       smallint NOT NULL,
    weekly_off_cap      smallint NOT NULL,
    annual_default_days smallint NOT NULL,
    badge_amber_days    smallint NOT NULL,
    holiday_credit      boolean  NOT NULL,
    CONSTRAINT hr_settings_pkey PRIMARY KEY (tenant_id),
    CONSTRAINT hr_settings_leave_divisor_range CHECK (leave_divisor BETWEEN 1 AND 7),
    CONSTRAINT hr_settings_weekly_off_cap_range CHECK (weekly_off_cap BETWEEN 0 AND 7),
    CONSTRAINT hr_settings_annual_default_days_range CHECK (annual_default_days BETWEEN 0 AND 366),
    CONSTRAINT hr_settings_badge_amber_days_range CHECK (badge_amber_days BETWEEN 0 AND 366)
);

CREATE TABLE annual_leave_entitlements (
    id             uuid        NOT NULL DEFAULT gen_random_uuid(),
    tenant_id      uuid        NOT NULL REFERENCES tenants (id) ON DELETE RESTRICT,
    employee_id    uuid        NOT NULL,
    days           smallint    NOT NULL,
    effective_from date        NOT NULL,
    created_by     uuid        NOT NULL,
    created_at     timestamptz NOT NULL DEFAULT clock_timestamp(),
    deleted_by     uuid,
    deleted_at     timestamptz,
    CONSTRAINT annual_leave_entitlements_pkey PRIMARY KEY (id),
    CONSTRAINT annual_leave_entitlements_employee_fk FOREIGN KEY (employee_id, tenant_id)
        REFERENCES employees (id, tenant_id) ON DELETE RESTRICT,
    CONSTRAINT annual_leave_entitlements_created_by_fk FOREIGN KEY (created_by, tenant_id)
        REFERENCES admin_users (id, tenant_id) ON DELETE RESTRICT,
    CONSTRAINT annual_leave_entitlements_deleted_by_fk FOREIGN KEY (deleted_by, tenant_id)
        REFERENCES admin_users (id, tenant_id) ON DELETE RESTRICT,
    CONSTRAINT annual_leave_entitlements_days_range CHECK (days BETWEEN 0 AND 366),
    CONSTRAINT annual_leave_entitlements_effective_from_finite CHECK (isfinite(effective_from)),
    CONSTRAINT annual_leave_entitlements_deleted_together CHECK ((deleted_by IS NULL) = (deleted_at IS NULL))
);

-- The source's index (a person's dated allowance) and the two writers' keys.
CREATE INDEX annual_leave_entitlements_tenant_employee_from_idx ON annual_leave_entitlements (tenant_id, employee_id, effective_from);
CREATE INDEX annual_leave_entitlements_tenant_writer_idx ON annual_leave_entitlements (tenant_id, created_by);
CREATE INDEX annual_leave_entitlements_tenant_deleter_idx ON annual_leave_entitlements (tenant_id, deleted_by);

CREATE TABLE public_holidays (
    id           uuid        NOT NULL DEFAULT gen_random_uuid(),
    tenant_id    uuid        NOT NULL REFERENCES tenants (id) ON DELETE RESTRICT,
    holiday_date date        NOT NULL,
    name         text        NOT NULL,
    kind         text        NOT NULL,
    paid         boolean     NOT NULL,
    created_by   uuid        NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT clock_timestamp(),
    deleted_by   uuid,
    deleted_at   timestamptz,
    CONSTRAINT public_holidays_pkey PRIMARY KEY (id),
    CONSTRAINT public_holidays_created_by_fk FOREIGN KEY (created_by, tenant_id)
        REFERENCES admin_users (id, tenant_id) ON DELETE RESTRICT,
    CONSTRAINT public_holidays_deleted_by_fk FOREIGN KEY (deleted_by, tenant_id)
        REFERENCES admin_users (id, tenant_id) ON DELETE RESTRICT,
    CONSTRAINT public_holidays_date_finite CHECK (isfinite(holiday_date)),
    CONSTRAINT public_holidays_name_length CHECK (char_length(name) BETWEEN 1 AND 100),
    CONSTRAINT public_holidays_name_trimmed CHECK (name !~ '(^[[:space:]]|[[:space:]]$)'),
    -- For display alone; no rule reads it. `paid` is whether the day counts for the holiday credit (M17-38).
    CONSTRAINT public_holidays_kind_known CHECK (kind IN ('national', 'religious', 'public', 'in_lieu')),
    CONSTRAINT public_holidays_deleted_together CHECK ((deleted_by IS NULL) = (deleted_at IS NULL))
);

-- One live holiday a day. The unconditional tenant-led index is the writer's (00143's D1 lesson).
CREATE UNIQUE INDEX public_holidays_live_date_key ON public_holidays (tenant_id, holiday_date) WHERE deleted_at IS NULL;
CREATE INDEX public_holidays_tenant_writer_idx ON public_holidays (tenant_id, created_by);
CREATE INDEX public_holidays_tenant_deleter_idx ON public_holidays (tenant_id, deleted_by);

-- --- RLS: the five (CLAUDE.md §6) ---------------------------------------------------------------------------------
ALTER TABLE leave_records ENABLE ROW LEVEL SECURITY;
ALTER TABLE leave_records FORCE ROW LEVEL SECURITY;
CREATE POLICY leave_records_tenant_isolation ON leave_records
    USING      (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

ALTER TABLE leave_steps ENABLE ROW LEVEL SECURITY;
ALTER TABLE leave_steps FORCE ROW LEVEL SECURITY;
CREATE POLICY leave_steps_tenant_isolation ON leave_steps
    USING      (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

ALTER TABLE leave_types ENABLE ROW LEVEL SECURITY;
ALTER TABLE leave_types FORCE ROW LEVEL SECURITY;
CREATE POLICY leave_types_tenant_isolation ON leave_types
    USING      (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

ALTER TABLE hr_settings ENABLE ROW LEVEL SECURITY;
ALTER TABLE hr_settings FORCE ROW LEVEL SECURITY;
CREATE POLICY hr_settings_tenant_isolation ON hr_settings
    USING      (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

ALTER TABLE annual_leave_entitlements ENABLE ROW LEVEL SECURITY;
ALTER TABLE annual_leave_entitlements FORCE ROW LEVEL SECURITY;
CREATE POLICY annual_leave_entitlements_tenant_isolation ON annual_leave_entitlements
    USING      (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

ALTER TABLE public_holidays ENABLE ROW LEVEL SECURITY;
ALTER TABLE public_holidays FORCE ROW LEVEL SECURITY;
CREATE POLICY public_holidays_tenant_isolation ON public_holidays
    USING      (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

-- --- append-only for every role (00021's pattern): the record and its steps ---------------------------------------
CREATE TRIGGER leave_records_no_mutation
    BEFORE UPDATE OR DELETE ON leave_records
    FOR EACH ROW EXECUTE FUNCTION tappa_forbid_mutation();
CREATE TRIGGER leave_records_no_truncate
    BEFORE TRUNCATE ON leave_records
    FOR EACH STATEMENT EXECUTE FUNCTION tappa_forbid_mutation();
CREATE TRIGGER leave_steps_no_mutation
    BEFORE UPDATE OR DELETE ON leave_steps
    FOR EACH ROW EXECUTE FUNCTION tappa_forbid_mutation();
CREATE TRIGGER leave_steps_no_truncate
    BEFORE TRUNCATE ON leave_steps
    FOR EACH STATEMENT EXECUTE FUNCTION tappa_forbid_mutation();

-- --- the trigger functions ----------------------------------------------------------------------------------------
-- Each: SECURITY INVOKER written out, owned by tappa_owner, search_path pinned, EXECUTE in the owner alone (T138's
-- shape; a trigger fires without an EXECUTE check), body asserting the tables and events it is bound to. No refusal
-- this file adds carries an id or a reason.

-- THE ACTOR (choice 7: the tappa_app session alone). An insert's created_by, a soft deletion's deleted_by, is the
-- marker; no marker, an empty one or another admin's refuses (42501), one that is not a uuid fails its cast (22P02). An
-- UPDATE that leaves deleted_by as it was (a holiday's rename) names no actor.
-- +goose StatementBegin
CREATE FUNCTION public.leave_names_the_actor()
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
       OR TG_RELID NOT IN ('public.leave_records'::pg_catalog.regclass, 'public.leave_steps'::pg_catalog.regclass,
                           'public.annual_leave_entitlements'::pg_catalog.regclass, 'public.public_holidays'::pg_catalog.regclass)
       OR (TG_OP = 'UPDATE' AND TG_RELID NOT IN ('public.annual_leave_entitlements'::pg_catalog.regclass,
                                                 'public.public_holidays'::pg_catalog.regclass)) THEN
        RAISE EXCEPTION 'leave_names_the_actor: bound to a table or an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF current_user <> 'tappa_app' THEN
        RETURN NULL;
    END IF;
    IF TG_OP = 'UPDATE' THEN
        IF NEW.deleted_by IS NOT DISTINCT FROM OLD.deleted_by THEN
            RETURN NULL;
        END IF;
        v_writer := NEW.deleted_by;
    ELSE
        v_writer := NEW.created_by;
    END IF;
    v_actor := NULLIF(pg_catalog.current_setting('tappa.admin_actor', true), '')::uuid;
    IF v_actor IS NULL OR v_writer IS DISTINCT FROM v_actor THEN
        RAISE EXCEPTION 'a leave write from the panel names the transaction''s verified actor as its writer'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION public.leave_names_the_actor() FROM PUBLIC;

-- THE LIFECYCLE (every role). BEFORE INSERT on leave_steps: the person's leave lock, then the record's state from its
-- birth and its earlier steps, then choice 2's table. NEW is not changed.
-- +goose StatementBegin
CREATE FUNCTION public.leave_steps_follow_the_lifecycle()
    RETURNS trigger
    LANGUAGE plpgsql
    SECURITY INVOKER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_employee  uuid;
    v_born      text;
    v_submitted boolean;
    v_approved  boolean;
    v_rejected  boolean;
    v_cancelled boolean;
    v_again     boolean;
    v_state     text;
BEGIN
    IF TG_WHEN <> 'BEFORE' OR TG_LEVEL <> 'ROW' OR TG_OP <> 'INSERT'
       OR TG_RELID <> 'public.leave_steps'::pg_catalog.regclass THEN
        RAISE EXCEPTION 'leave_steps_follow_the_lifecycle: bound to a table or an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF NEW.step IS NULL OR NEW.step NOT IN ('submitted', 'approved', 'rejected', 'cancelled') THEN
        -- Not a transition at all: the CHECK (leave_steps_step_known) and NOT NULL refuse it by name.
        RETURN NEW;
    END IF;
    SELECT r.employee_id, r.born_status INTO v_employee, v_born
      FROM public.leave_records AS r
     WHERE r.tenant_id = NEW.tenant_id AND r.id = NEW.record_id;
    IF NOT FOUND THEN
        -- A record of another business: the policy's WITH CHECK (or, for the owner, the key) answers. A record unseen
        -- in its own business's context is refused here (fail closed).
        IF NEW.tenant_id IS DISTINCT FROM NULLIF(pg_catalog.current_setting('app.tenant_id', true), '')::uuid THEN
            RETURN NEW;
        END IF;
        RAISE EXCEPTION 'a leave step names a record its writer cannot see'
            USING ERRCODE = 'foreign_key_violation', CONSTRAINT = 'leave_steps_record_fk';
    END IF;
    PERFORM pg_catalog.pg_advisory_xact_lock(pg_catalog.hashtextextended('leave:' || NEW.tenant_id::text || ':' || v_employee::text, 0));
    SELECT coalesce(bool_or(s.step = 'submitted'), false), coalesce(bool_or(s.step = 'approved'), false),
           coalesce(bool_or(s.step = 'rejected'), false), coalesce(bool_or(s.step = 'cancelled'), false),
           coalesce(bool_or(s.step = NEW.step), false)
      INTO v_submitted, v_approved, v_rejected, v_cancelled, v_again
      FROM public.leave_steps AS s
     WHERE s.tenant_id = NEW.tenant_id AND s.record_id = NEW.record_id;
    IF v_again THEN
        -- The same transition again: the unique key refuses it by name (23505), a second decision cannot exist.
        RETURN NEW;
    END IF;
    v_state := CASE WHEN v_rejected THEN 'rejected'
                    WHEN v_cancelled THEN 'cancelled'
                    WHEN v_approved THEN 'approved'
                    WHEN v_submitted THEN 'pending'
                    ELSE v_born END;
    IF NOT ((NEW.step = 'submitted' AND v_state = 'planned')
            OR (NEW.step = 'approved' AND v_state IN ('planned', 'pending'))
            OR (NEW.step = 'rejected' AND v_state = 'pending')
            OR (NEW.step = 'cancelled' AND v_state IN ('planned', 'pending', 'approved'))) THEN
        RAISE EXCEPTION 'a leave record in state % takes no % step', v_state, NEW.step
            USING ERRCODE = 'TL002', CONSTRAINT = 'leave_steps_follow_the_lifecycle';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION public.leave_steps_follow_the_lifecycle() FROM PUBLIC;

-- ONE LIVE RECORD A DAY (every role), at commit: the context (its own business's, below), the person's leave lock, then
-- any other live record of the person that overlaps this one. A record that is no longer live itself (cancelled in its own transaction) is not checked.
-- +goose StatementBegin
CREATE FUNCTION public.leave_one_live_record_a_day()
    RETURNS trigger
    LANGUAGE plpgsql
    SECURITY INVOKER
    SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    IF TG_WHEN <> 'AFTER' OR TG_LEVEL <> 'ROW' OR TG_OP <> 'INSERT'
       OR TG_RELID <> 'public.leave_records'::pg_catalog.regclass THEN
        RAISE EXCEPTION 'leave_one_live_record_a_day: bound to a table or an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    -- THE CONTEXT (security round 2): this check reads through RLS, and at commit the session's context may be empty or
    -- another business's (WithTenantIn switches it inside one transaction) -- the reads would see nothing and pass. A
    -- role RLS binds is refused unless the transaction's context is the row's business (fail closed); a role that
    -- bypasses RLS (the owner, a superuser) reads every row.
    IF NEW.tenant_id IS DISTINCT FROM NULLIF(pg_catalog.current_setting('app.tenant_id', true), '')::uuid
       AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_roles AS g
                        WHERE g.rolname = current_user AND (g.rolsuper OR g.rolbypassrls)) THEN
        RAISE EXCEPTION 'a leave check runs in its own business''s context, and this transaction''s is another one or none'
            USING ERRCODE = 'insufficient_privilege', CONSTRAINT = 'leave_checked_in_its_own_business';
    END IF;
    PERFORM pg_catalog.pg_advisory_xact_lock(pg_catalog.hashtextextended('leave:' || NEW.tenant_id::text || ':' || NEW.employee_id::text, 0));
    IF EXISTS (SELECT 1 FROM public.leave_steps AS x
                WHERE x.tenant_id = NEW.tenant_id AND x.record_id = NEW.id AND x.step IN ('rejected', 'cancelled')) THEN
        RETURN NULL;
    END IF;
    IF EXISTS (SELECT 1 FROM public.leave_records AS r
                WHERE r.tenant_id = NEW.tenant_id AND r.employee_id = NEW.employee_id AND r.id <> NEW.id
                  AND r.start_date <= NEW.end_date AND r.end_date >= NEW.start_date
                  AND NOT EXISTS (SELECT 1 FROM public.leave_steps AS x
                                   WHERE x.tenant_id = r.tenant_id AND x.record_id = r.id AND x.step IN ('rejected', 'cancelled'))) THEN
        RAISE EXCEPTION 'a person holds one live leave record a day'
            USING ERRCODE = 'TL001', CONSTRAINT = 'leave_one_live_record_a_day';
    END IF;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION public.leave_one_live_record_a_day() FROM PUBLIC;

-- THE PLAN ENTRY'S FIT (every role). The parent is found by its id alone and its tenant compared, so a parent of another
-- business is refused for the owner too. For a step, the unit compared is its record's: a plan write cancels only its
-- own unit's label, and a Work Hours record (no unit) is never cancelled by a plan write.
-- +goose StatementBegin
CREATE FUNCTION public.leave_plan_entry_fits()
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
    v_loc           uuid;
    v_dep           uuid;
BEGIN
    IF TG_WHEN <> 'AFTER' OR TG_LEVEL <> 'ROW' OR TG_OP <> 'INSERT'
       OR TG_RELID NOT IN ('public.leave_records'::pg_catalog.regclass, 'public.leave_steps'::pg_catalog.regclass) THEN
        RAISE EXCEPTION 'leave_plan_entry_fits: bound to a table or an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF NEW.plan_entry_id IS NULL THEN
        RETURN NULL;
    END IF;
    SELECT l.tenant_id, l.kind, l.created_by, l.location_id, l.department_id
      INTO v_parent_tenant, v_parent_kind, v_parent_writer, v_parent_loc, v_parent_dep
      FROM public.shift_log AS l
     WHERE l.id = NEW.plan_entry_id;
    IF v_parent_tenant IS NULL OR v_parent_tenant <> NEW.tenant_id
       OR v_parent_kind NOT IN ('replace_days', 'copy_week', 'apply_template') THEN
        RAISE EXCEPTION 'a leave row names a replace, copy or template entry of its own business as its plan entry'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'leave_plan_entry_is_a_parent';
    END IF;
    IF v_parent_writer IS DISTINCT FROM NEW.created_by THEN
        RAISE EXCEPTION 'a leave row is written by the writer of its plan entry'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'leave_plan_entry_shares_the_writer';
    END IF;
    IF TG_RELID = 'public.leave_records'::pg_catalog.regclass THEN
        v_loc := NEW.location_id;
        v_dep := NEW.department_id;
    ELSE
        SELECT r.location_id, r.department_id INTO v_loc, v_dep
          FROM public.leave_records AS r
         WHERE r.tenant_id = NEW.tenant_id AND r.id = NEW.record_id;
    END IF;
    IF v_loc IS NULL OR v_loc <> v_parent_loc OR v_dep IS DISTINCT FROM v_parent_dep THEN
        RAISE EXCEPTION 'a leave row names a plan entry of its own record''s unit: one unit''s plan write touches only its own labels'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'leave_plan_entry_names_the_unit';
    END IF;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION public.leave_plan_entry_fits() FROM PUBLIC;

-- THE PLAN LOCK (choice 8: the tappa_app session alone), at INSERT and again at commit. The day is the plan record's
-- (one day); for a plan cancellation, its record's. 00142's measurement: the week's Monday's first instant in the
-- business's zone, inclusive; a context that is not the row's business, or a day or a zone that cannot be read, refuses
-- (fail closed). The INSERT-time belts need no context check of their own: INSERT-time readers refuse on an empty read
-- (fail closed) -- a person, a membership, a record or a plan entry they cannot see is refused, never passed, and the
-- four-eyes exception is read in the row's own business's context alone.
-- +goose StatementBegin
CREATE FUNCTION public.leave_plan_week_is_open()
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
       OR TG_RELID NOT IN ('public.leave_records'::pg_catalog.regclass, 'public.leave_steps'::pg_catalog.regclass) THEN
        RAISE EXCEPTION 'leave_plan_week_is_open: bound to a table or an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF current_user <> 'tappa_app' THEN
        RETURN NULL;
    END IF;
    -- THE CONTEXT (security round 2): this check reads through RLS, and at commit the session's context may be empty or
    -- another business's (WithTenantIn switches it inside one transaction) -- the reads would see nothing and pass. A
    -- role RLS binds is refused unless the transaction's context is the row's business (fail closed); a role that
    -- bypasses RLS (the owner, a superuser) reads every row.
    IF NEW.tenant_id IS DISTINCT FROM NULLIF(pg_catalog.current_setting('app.tenant_id', true), '')::uuid
       AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_roles AS g
                        WHERE g.rolname = current_user AND (g.rolsuper OR g.rolbypassrls)) THEN
        RAISE EXCEPTION 'a leave check runs in its own business''s context, and this transaction''s is another one or none'
            USING ERRCODE = 'insufficient_privilege', CONSTRAINT = 'leave_checked_in_its_own_business';
    END IF;
    IF TG_RELID = 'public.leave_records'::pg_catalog.regclass THEN
        IF NEW.origin <> 'shift_plan' THEN
            RETURN NULL;
        END IF;
        v_day := NEW.start_date;
    ELSE
        IF NEW.plan_entry_id IS NULL THEN
            RETURN NULL;
        END IF;
        SELECT r.start_date INTO v_day
          FROM public.leave_records AS r
         WHERE r.tenant_id = NEW.tenant_id AND r.id = NEW.record_id;
    END IF;
    SELECT t.timezone INTO v_zone FROM public.tenants AS t WHERE t.id = NEW.tenant_id;
    IF v_day IS NULL OR v_zone IS NULL THEN
        RAISE EXCEPTION 'the plan''s week is checked against the business''s zone, and the record or the business cannot be read in this context'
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
REVOKE ALL ON FUNCTION public.leave_plan_week_is_open() FROM PUBLIC;

-- THE RECORD'S WRITER (choices 6 and 11 on a birth; the tappa_app session alone). The person and the writer's membership
-- in one statement, the person held FOR SHARE until the commit (00133's read). Then, in the card's order: the own row
-- (a linked non-owner births no real leave of their own), the mode (a 'locations' writer births no approved
-- credit-giving record -- the domain writes it pending), the decider (a record born approved has an active writer).
-- +goose StatementBegin
CREATE FUNCTION public.leave_records_writer_may_decide()
    RETURNS trigger
    LANGUAGE plpgsql
    SECURITY INVOKER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_link   uuid;
    v_role   text;
    v_mode   text;
    v_status text;
BEGIN
    IF TG_WHEN <> 'AFTER' OR TG_LEVEL <> 'ROW' OR TG_OP <> 'INSERT'
       OR TG_RELID <> 'public.leave_records'::pg_catalog.regclass THEN
        RAISE EXCEPTION 'leave_records_writer_may_decide: bound to a table or an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF current_user <> 'tappa_app' THEN
        RETURN NULL;
    END IF;
    SELECT e.admin_user_id, a.role, a.scope_mode, a.status
      INTO v_link, v_role, v_mode, v_status
      FROM public.employees AS e
      LEFT JOIN public.admin_users AS a
             ON a.id = NEW.created_by
            AND a.tenant_id = NEW.tenant_id
     WHERE e.id = NEW.employee_id
       AND e.tenant_id = NEW.tenant_id
       FOR SHARE OF e;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'a leave record names a person its writer cannot see'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF NEW.born_status <> 'planned' AND v_link = NEW.created_by AND v_role IS DISTINCT FROM 'owner' THEN
        RAISE EXCEPTION 'a manager writes no real leave on their own employee row'
            USING ERRCODE = 'insufficient_privilege', CONSTRAINT = 'leave_not_on_own_row';
    END IF;
    IF NEW.born_status = 'approved' AND NEW.type_code IN ('annual', 'sick', 'maternity', 'unpaid')
       AND NOT coalesce(v_role IS NOT NULL AND (v_role = 'owner' OR v_mode = 'all'), false) THEN
        RAISE EXCEPTION 'leave approval: a credit-giving leave is approved by an owner or a manager of the whole business'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'leave_approval_needs_head_office';
    END IF;
    -- A record born approved is a decision (security round 2): its writer is an active membership, as a step's decider is.
    IF NEW.born_status = 'approved' AND v_status IS DISTINCT FROM 'active' THEN
        RAISE EXCEPTION 'leave decision: the decider is not an active manager login of the record''s business'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'leave_decision_needs_active_decider';
    END IF;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION public.leave_records_writer_may_decide() FROM PUBLIC;

-- THE STEP'S WRITER (choices 6 and 11 on a transition; the tappa_app session alone). Runs after the lifecycle's BEFORE
-- trigger, so the person's leave lock is held and the state read here is the one the lifecycle judged. Order: the own
-- row -> the mode -> the membership -> four eyes (00134's).
-- +goose StatementBegin
CREATE FUNCTION public.leave_steps_writer_may_decide()
    RETURNS trigger
    LANGUAGE plpgsql
    SECURITY INVOKER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_employee    uuid;
    v_born        text;
    v_type        text;
    v_born_by     uuid;
    v_submitted   boolean;
    v_approved    boolean;
    v_submit_by   uuid;
    v_state       text;
    v_put_pending uuid;
    v_link        uuid;
    v_role        text;
    v_mode        text;
    v_status      text;
    v_other       boolean;
BEGIN
    IF TG_WHEN <> 'AFTER' OR TG_LEVEL <> 'ROW' OR TG_OP <> 'INSERT'
       OR TG_RELID <> 'public.leave_steps'::pg_catalog.regclass THEN
        RAISE EXCEPTION 'leave_steps_writer_may_decide: bound to a table or an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF current_user <> 'tappa_app' THEN
        RETURN NULL;
    END IF;
    SELECT r.employee_id, r.born_status, r.type_code, r.created_by
      INTO v_employee, v_born, v_type, v_born_by
      FROM public.leave_records AS r
     WHERE r.tenant_id = NEW.tenant_id AND r.id = NEW.record_id;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'a leave step names a record its writer cannot see'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    -- The state before this step (rejected and cancelled are final: the lifecycle took no step after them).
    SELECT coalesce(bool_or(s.step = 'submitted'), false), coalesce(bool_or(s.step = 'approved'), false),
           max(s.created_by::text) FILTER (WHERE s.step = 'submitted')
      INTO v_submitted, v_approved, v_submit_by
      FROM public.leave_steps AS s
     WHERE s.tenant_id = NEW.tenant_id AND s.record_id = NEW.record_id AND s.id <> NEW.id;
    v_state := CASE WHEN v_approved THEN 'approved' WHEN v_submitted THEN 'pending' ELSE v_born END;

    SELECT e.admin_user_id, a.role, a.scope_mode, a.status
      INTO v_link, v_role, v_mode, v_status
      FROM public.employees AS e
      LEFT JOIN public.admin_users AS a
             ON a.id = NEW.created_by
            AND a.tenant_id = NEW.tenant_id
     WHERE e.id = v_employee
       AND e.tenant_id = NEW.tenant_id
       FOR SHARE OF e;

    -- 1. The own row (choice 6): every real step; the cancellation of a planned record passes.
    IF v_link = NEW.created_by AND v_role IS DISTINCT FROM 'owner'
       AND (NEW.step <> 'cancelled' OR v_state <> 'planned') THEN
        RAISE EXCEPTION 'a manager decides no leave on their own employee row'
            USING ERRCODE = 'insufficient_privilege', CONSTRAINT = 'leave_not_on_own_row';
    END IF;
    -- 2. The mode (Q90 (b) #1): a planned credit-giving record is approved by head office.
    IF NEW.step = 'approved' AND v_state = 'planned' AND v_type IN ('annual', 'sick', 'maternity', 'unpaid')
       AND NOT coalesce(v_role IS NOT NULL AND (v_role = 'owner' OR v_mode = 'all'), false) THEN
        RAISE EXCEPTION 'leave approval: a credit-giving leave is approved by an owner or a manager of the whole business'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'leave_approval_needs_head_office';
    END IF;
    -- 2. The mode (Q90 (b) #2): a pending record is decided by head office.
    IF NEW.step IN ('approved', 'rejected') AND v_state = 'pending'
       AND NOT coalesce(v_role IS NOT NULL AND (v_role = 'owner' OR v_mode = 'all'), false) THEN
        RAISE EXCEPTION 'leave decision: a pending leave is decided by an owner or a manager of the whole business'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'leave_decision_needs_head_office';
    END IF;
    -- 3. The membership: every decision is an active membership's of this business.
    IF NEW.step IN ('approved', 'rejected')
       AND NOT coalesce(v_role IS NOT NULL AND v_status = 'active', false) THEN
        RAISE EXCEPTION 'leave decision: the decider is not an active manager login of the record''s business'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'leave_decision_needs_active_decider';
    END IF;
    -- 4. Four eyes (Q90 (b) #3): the actor who put the record to pending does not decide it -- the birth's writer when it
    --    was born pending, else the submitter. The owner's one narrow exception: no other eligible approver at the
    --    moment of the decision -- another owner who can sign in, or another active 'all' manager who is not the
    --    person's own login; the decider and the writer are left out of the set. Read after the owners' lock, in the
    --    record's own business's context alone (an empty answer elsewhere is not "nobody else": fail closed).
    IF NEW.step IN ('approved', 'rejected') AND v_state = 'pending' THEN
        v_put_pending := CASE WHEN v_born = 'pending' THEN v_born_by ELSE v_submit_by::uuid END;
        IF NOT (NEW.created_by IS DISTINCT FROM v_put_pending) THEN
            v_other := true;
            IF v_role = 'owner'
               AND NEW.tenant_id = NULLIF(pg_catalog.current_setting('app.tenant_id', true), '')::uuid THEN
                PERFORM 1
                   FROM public.admin_users AS o
                  WHERE o.tenant_id = NEW.tenant_id
                    AND o.role = 'owner'
                    AND o.status = 'active'
                  ORDER BY o.id
                    FOR SHARE;
                v_other := EXISTS (SELECT 1
                                     FROM public.resolve_admin_owners_by_tenant(NEW.tenant_id) AS r
                                    WHERE r.admin_user_id <> NEW.created_by
                                      AND r.admin_user_id IS DISTINCT FROM v_put_pending)
                        OR EXISTS (SELECT 1
                                     FROM public.admin_users AS m
                                    WHERE m.tenant_id = NEW.tenant_id
                                      AND m.id <> NEW.created_by
                                      AND m.id IS DISTINCT FROM v_put_pending
                                      AND m.role = 'manager'
                                      AND m.status = 'active'
                                      AND m.scope_mode = 'all'
                                      AND m.id IS DISTINCT FROM v_link);
            END IF;
            IF v_other THEN
                RAISE EXCEPTION 'leave decision: its writer does not decide it while another owner or head-office manager can'
                    USING ERRCODE = 'check_violation', CONSTRAINT = 'leave_decision_four_eyes';
            END IF;
        END IF;
    END IF;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION public.leave_steps_writer_may_decide() FROM PUBLIC;

-- AN ENTITLEMENT IS BORN LIVE AND IS DELETED ONCE (every role; 00142's shift_templates_stamp_the_deletion). deleted_at's
-- one writer is this trigger: the first deleted_by stamps clock_timestamp(); any other change, a second deletion or a
-- named deleted_at is refused.
-- +goose StatementBegin
CREATE FUNCTION public.annual_leave_entitlements_stamp_the_deletion()
    RETURNS trigger
    LANGUAGE plpgsql
    SECURITY INVOKER
    SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    IF TG_WHEN <> 'BEFORE' OR TG_LEVEL <> 'ROW' OR TG_OP NOT IN ('INSERT', 'UPDATE')
       OR TG_RELID <> 'public.annual_leave_entitlements'::pg_catalog.regclass THEN
        RAISE EXCEPTION 'annual_leave_entitlements_stamp_the_deletion: bound to a table or an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF TG_OP = 'INSERT' THEN
        IF NEW.deleted_by IS NOT NULL OR NEW.deleted_at IS NOT NULL THEN
            RAISE EXCEPTION 'an annual entitlement is born live'
                USING ERRCODE = 'check_violation', CONSTRAINT = 'annual_leave_entitlements_born_live';
        END IF;
        RETURN NEW;
    END IF;
    IF OLD.deleted_by IS NOT NULL THEN
        RAISE EXCEPTION 'a deleted annual entitlement stays deleted'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'annual_leave_entitlements_deleted_once';
    END IF;
    IF NEW.deleted_by IS NULL OR NEW.deleted_at IS DISTINCT FROM OLD.deleted_at
       OR (pg_catalog.to_jsonb(NEW) - 'deleted_by' - 'deleted_at') <> (pg_catalog.to_jsonb(OLD) - 'deleted_by' - 'deleted_at') THEN
        RAISE EXCEPTION 'the one change to an annual entitlement is its deletion'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'annual_leave_entitlements_only_a_deletion';
    END IF;
    NEW.deleted_at := pg_catalog.clock_timestamp();
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION public.annual_leave_entitlements_stamp_the_deletion() FROM PUBLIC;

-- THE OWN ROW ON AN ENTITLEMENT (choice 6, a derivation: an annual allowance moves the annual counter and so the gates,
-- ADR 0037 note item 7's reason; the tappa_app session alone). AFTER INSERT OR UPDATE OF deleted_by: the writer is
-- created_by, or deleted_by on the deletion. 00132's read: the person and the writer's role in one statement, the person
-- held FOR SHARE.
-- +goose StatementBegin
CREATE FUNCTION public.annual_leave_entitlements_not_on_own_row()
    RETURNS trigger
    LANGUAGE plpgsql
    SECURITY INVOKER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_writer uuid;
    v_link   uuid;
    v_role   text;
BEGIN
    IF TG_WHEN <> 'AFTER' OR TG_LEVEL <> 'ROW' OR TG_OP NOT IN ('INSERT', 'UPDATE')
       OR TG_RELID <> 'public.annual_leave_entitlements'::pg_catalog.regclass THEN
        RAISE EXCEPTION 'annual_leave_entitlements_not_on_own_row: bound to a table or an event it is not for'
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
    SELECT e.admin_user_id, a.role INTO v_link, v_role
      FROM public.employees AS e
      LEFT JOIN public.admin_users AS a
             ON a.id = v_writer
            AND a.tenant_id = NEW.tenant_id
     WHERE e.id = NEW.employee_id
       AND e.tenant_id = NEW.tenant_id
       FOR SHARE OF e;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'an annual entitlement names a person its writer cannot see'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF v_link = v_writer AND v_role IS DISTINCT FROM 'owner' THEN
        RAISE EXCEPTION 'a manager writes no annual entitlement on their own employee row'
            USING ERRCODE = 'insufficient_privilege', CONSTRAINT = 'leave_not_on_own_row';
    END IF;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION public.annual_leave_entitlements_not_on_own_row() FROM PUBLIC;

-- A HOLIDAY KEEPS ITS DAY (every role). Born live; its name, kind and paid change in place; its date, business, id and
-- writer never move (delete it and add it again); deleted_at is this trigger's, a deleted holiday stays deleted and is
-- not edited.
-- +goose StatementBegin
CREATE FUNCTION public.public_holidays_keep_their_day()
    RETURNS trigger
    LANGUAGE plpgsql
    SECURITY INVOKER
    SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    IF TG_WHEN <> 'BEFORE' OR TG_LEVEL <> 'ROW' OR TG_OP NOT IN ('INSERT', 'UPDATE')
       OR TG_RELID <> 'public.public_holidays'::pg_catalog.regclass THEN
        RAISE EXCEPTION 'public_holidays_keep_their_day: bound to a table or an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF TG_OP = 'INSERT' THEN
        IF NEW.deleted_by IS NOT NULL OR NEW.deleted_at IS NOT NULL THEN
            RAISE EXCEPTION 'a public holiday is born live'
                USING ERRCODE = 'check_violation', CONSTRAINT = 'public_holidays_born_live';
        END IF;
        RETURN NEW;
    END IF;
    IF OLD.deleted_by IS NOT NULL THEN
        RAISE EXCEPTION 'a deleted public holiday stays deleted'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'public_holidays_deleted_once';
    END IF;
    IF NEW.deleted_at IS DISTINCT FROM OLD.deleted_at
       OR (pg_catalog.to_jsonb(NEW) - 'name' - 'kind' - 'paid' - 'deleted_by' - 'deleted_at')
          <> (pg_catalog.to_jsonb(OLD) - 'name' - 'kind' - 'paid' - 'deleted_by' - 'deleted_at') THEN
        RAISE EXCEPTION 'a public holiday keeps its date: delete it and add it again'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'public_holidays_keep_their_day';
    END IF;
    IF NEW.deleted_by IS NOT NULL THEN
        NEW.deleted_at := pg_catalog.clock_timestamp();
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION public.public_holidays_keep_their_day() FROM PUBLIC;

-- --- the bindings ----------------------------------------------------------------------------------------------------
-- PostgreSQL fires a moment's triggers by NAME: on each table the actor's name sorts first among its AFTER triggers
-- ("name_the_actor" < "not_on_own_row" < "plan_entry_fits" < "week_is_open" < "writer_may_decide"), so a write breaking
-- the actor rule and another is refused by the actor (TestLeave00144_TheBeltsAreAfterRowTriggersInTheirOrder).
CREATE TRIGGER leave_records_name_the_actor
    AFTER INSERT ON leave_records
    FOR EACH ROW EXECUTE FUNCTION public.leave_names_the_actor();
CREATE TRIGGER leave_records_plan_entry_fits
    AFTER INSERT ON leave_records
    FOR EACH ROW
    WHEN (NEW.plan_entry_id IS NOT NULL)
    EXECUTE FUNCTION public.leave_plan_entry_fits();
CREATE TRIGGER leave_records_week_is_open
    AFTER INSERT ON leave_records
    FOR EACH ROW
    WHEN (NEW.origin = 'shift_plan')
    EXECUTE FUNCTION public.leave_plan_week_is_open();
CREATE TRIGGER leave_records_writer_may_decide
    AFTER INSERT ON leave_records
    FOR EACH ROW EXECUTE FUNCTION public.leave_records_writer_may_decide();
CREATE CONSTRAINT TRIGGER leave_records_week_is_still_open
    AFTER INSERT ON leave_records
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW
    WHEN (NEW.origin = 'shift_plan')
    EXECUTE FUNCTION public.leave_plan_week_is_open();
CREATE CONSTRAINT TRIGGER leave_one_live_record_a_day
    AFTER INSERT ON leave_records
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW EXECUTE FUNCTION public.leave_one_live_record_a_day();

CREATE TRIGGER leave_steps_follow_the_lifecycle
    BEFORE INSERT ON leave_steps
    FOR EACH ROW EXECUTE FUNCTION public.leave_steps_follow_the_lifecycle();
CREATE TRIGGER leave_steps_name_the_actor
    AFTER INSERT ON leave_steps
    FOR EACH ROW EXECUTE FUNCTION public.leave_names_the_actor();
CREATE TRIGGER leave_steps_plan_entry_fits
    AFTER INSERT ON leave_steps
    FOR EACH ROW
    WHEN (NEW.plan_entry_id IS NOT NULL)
    EXECUTE FUNCTION public.leave_plan_entry_fits();
CREATE TRIGGER leave_steps_week_is_open
    AFTER INSERT ON leave_steps
    FOR EACH ROW
    WHEN (NEW.plan_entry_id IS NOT NULL)
    EXECUTE FUNCTION public.leave_plan_week_is_open();
CREATE TRIGGER leave_steps_writer_may_decide
    AFTER INSERT ON leave_steps
    FOR EACH ROW EXECUTE FUNCTION public.leave_steps_writer_may_decide();
CREATE CONSTRAINT TRIGGER leave_steps_week_is_still_open
    AFTER INSERT ON leave_steps
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW
    WHEN (NEW.plan_entry_id IS NOT NULL)
    EXECUTE FUNCTION public.leave_plan_week_is_open();

CREATE TRIGGER annual_leave_entitlements_stamp_the_deletion
    BEFORE INSERT OR UPDATE ON annual_leave_entitlements
    FOR EACH ROW EXECUTE FUNCTION public.annual_leave_entitlements_stamp_the_deletion();
CREATE TRIGGER annual_leave_entitlements_name_the_actor
    AFTER INSERT OR UPDATE OF deleted_by ON annual_leave_entitlements
    FOR EACH ROW EXECUTE FUNCTION public.leave_names_the_actor();
CREATE TRIGGER annual_leave_entitlements_not_on_own_row
    AFTER INSERT OR UPDATE OF deleted_by ON annual_leave_entitlements
    FOR EACH ROW EXECUTE FUNCTION public.annual_leave_entitlements_not_on_own_row();

CREATE TRIGGER public_holidays_keep_their_day
    BEFORE INSERT OR UPDATE ON public_holidays
    FOR EACH ROW EXECUTE FUNCTION public.public_holidays_keep_their_day();
CREATE TRIGGER public_holidays_name_the_actor
    AFTER INSERT OR UPDATE OF deleted_by ON public_holidays
    FOR EACH ROW EXECUTE FUNCTION public.leave_names_the_actor();

-- --- the template's rest labels (the card's "Şablon dilimleri yalnız dinlenme etiketi taşır") ----------------------
-- A template slot is a person's: a sick or maternity label frozen there would outlive the leave record and stand outside
-- the visibility table. Only the two rest labels stay. No slot carries a code today (M17-15 writes them after M17-23);
-- the guard refuses one that would not meet the CHECK, so the CHECK is added validated. The table is not hot.
LOCK TABLE public.shift_template_slots IN ACCESS EXCLUSIVE MODE;
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM public.shift_template_slots WHERE off_code IS NOT NULL AND off_code NOT IN ('weekly_off', 'day_off')) THEN
        RAISE EXCEPTION 'migration 00144 (M17-20): a template slot carries a paid or unpaid leave label (annual, unpaid, sick or maternity); a template keeps the two rest labels alone. Remove the slot by hand, then migrate again. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd
ALTER TABLE shift_template_slots
    ADD CONSTRAINT shift_template_slots_off_code_is_a_rest_label CHECK (off_code IS NULL OR off_code IN ('weekly_off', 'day_off'));

-- --- tappa_app (ADR 0028 §1's `arwd` rule) ----------------------------------------------------------------------------
-- Production's default ACL hands a new table to tappa_app with four verbs: each starts from nothing. The record and its
-- steps: SELECT every column, INSERT every column but id and created_at; no UPDATE, no DELETE. The types and the settings:
-- SELECT, INSERT (M17-22's materialiser) and UPDATE of their values. An entitlement: UPDATE (deleted_by) alone; a
-- holiday: UPDATE (name, kind, paid, deleted_by) -- deleted_at is the trigger's. No DELETE anywhere.
REVOKE ALL ON leave_records FROM tappa_app;
GRANT SELECT (id, tenant_id, employee_id, type_code, start_date, end_date, born_status, origin, location_id, department_id,
              plan_entry_id, created_by, created_at)
    ON leave_records TO tappa_app;
GRANT INSERT (tenant_id, employee_id, type_code, start_date, end_date, born_status, origin, location_id, department_id,
              plan_entry_id, created_by)
    ON leave_records TO tappa_app;

REVOKE ALL ON leave_steps FROM tappa_app;
GRANT SELECT (id, tenant_id, record_id, step, reason, plan_entry_id, created_by, created_at) ON leave_steps TO tappa_app;
GRANT INSERT (tenant_id, record_id, step, reason, plan_entry_id, created_by) ON leave_steps TO tappa_app;

REVOKE ALL ON leave_types FROM tappa_app;
GRANT SELECT (tenant_id, code, requires_approval, active, full_pay_days, half_pay_days) ON leave_types TO tappa_app;
GRANT INSERT (tenant_id, code, requires_approval, active, full_pay_days, half_pay_days) ON leave_types TO tappa_app;
GRANT UPDATE (requires_approval, active, full_pay_days, half_pay_days) ON leave_types TO tappa_app;

REVOKE ALL ON hr_settings FROM tappa_app;
GRANT SELECT (tenant_id, leave_divisor, weekly_off_cap, annual_default_days, badge_amber_days, holiday_credit)
    ON hr_settings TO tappa_app;
GRANT INSERT (tenant_id, leave_divisor, weekly_off_cap, annual_default_days, badge_amber_days, holiday_credit)
    ON hr_settings TO tappa_app;
GRANT UPDATE (leave_divisor, weekly_off_cap, annual_default_days, badge_amber_days, holiday_credit) ON hr_settings TO tappa_app;

REVOKE ALL ON annual_leave_entitlements FROM tappa_app;
GRANT SELECT (id, tenant_id, employee_id, days, effective_from, created_by, created_at, deleted_by, deleted_at)
    ON annual_leave_entitlements TO tappa_app;
GRANT INSERT (tenant_id, employee_id, days, effective_from, created_by) ON annual_leave_entitlements TO tappa_app;
GRANT UPDATE (deleted_by) ON annual_leave_entitlements TO tappa_app;

REVOKE ALL ON public_holidays FROM tappa_app;
GRANT SELECT (id, tenant_id, holiday_date, name, kind, paid, created_by, created_at, deleted_by, deleted_at)
    ON public_holidays TO tappa_app;
GRANT INSERT (tenant_id, holiday_date, name, kind, paid, created_by) ON public_holidays TO tappa_app;
GRANT UPDATE (name, kind, paid, deleted_by) ON public_holidays TO tappa_app;

-- --- the BYPASSRLS human ops roles (ADR 0051 §2's DO block, per role; 00123's shape) ---------------------------------
-- Production carries ADR 0048's tappa_readonly and tappa_readwrite: BYPASSRLS, and a default ACL that hands them every
-- new table the moment it is created (ADR 0051 §1 item 15). The person's leave records and their steps (the type, the
-- rejection reason: close to health data) are taken back from each of them, every privilege, each role tested on its
-- own -- a cluster without the role (development, CI) skips its half. scoped-access.sql (ADR 0048, an operator's gate,
-- not on this branch) needs a permanent exception for both tables so a re-run does not hand them back; that change and
-- its production measurement are the user's (deploy/README.md "M17-20"). The entitlements, holidays, types and settings
-- are not health data and stay readable.
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_catalog.pg_roles WHERE rolname = 'tappa_readonly') THEN
        REVOKE ALL ON public.leave_records, public.leave_steps FROM tappa_readonly;
    END IF;
    IF EXISTS (SELECT 1 FROM pg_catalog.pg_roles WHERE rolname = 'tappa_readwrite') THEN
        REVOKE ALL ON public.leave_records, public.leave_steps FROM tappa_readwrite;
    END IF;
END
$$;
-- +goose StatementEnd

-- --- the reach, read back (00123, 00127 and 00143's self-check; 55000) ------------------------------------------------
-- The six tables are ENABLE and FORCE ROW LEVEL SECURITY with their policy; tappa_app holds exactly the grants above (no
-- UPDATE of the record or its steps, no UPDATE outside the listed values, no DELETE, TRUNCATE, TRIGGER or REFERENCES, no
-- INSERT of an id, a created_at or a deletion); PUBLIC and the product's other roles reach nothing; the two ops roles,
-- where they exist, reach neither leave table -- each also through a role membership. Otherwise the migration refuses
-- and nothing is changed.
-- +goose StatementBegin
DO $$
DECLARE
    v_tables text[] := ARRAY['public.leave_records', 'public.leave_steps', 'public.leave_types', 'public.hr_settings',
                             'public.annual_leave_entitlements', 'public.public_holidays'];
BEGIN
    IF EXISTS (SELECT 1 FROM unnest(v_tables) AS t(name)
                 JOIN pg_catalog.pg_class AS c ON c.oid = t.name::pg_catalog.regclass
                WHERE NOT c.relrowsecurity OR NOT c.relforcerowsecurity
                   OR NOT EXISTS (SELECT 1 FROM pg_catalog.pg_policy AS p WHERE p.polrelid = c.oid)) THEN
        RAISE EXCEPTION 'migration 00144 (M17-20): one of the six leave tables is not ENABLE and FORCE ROW LEVEL SECURITY with its policy. Fix it by hand, then migrate again. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF EXISTS (SELECT 1 FROM unnest(v_tables) AS t(name)
                WHERE pg_catalog.has_table_privilege('tappa_app', t.name, 'DELETE')
                   OR pg_catalog.has_table_privilege('tappa_app', t.name, 'TRUNCATE')
                   OR pg_catalog.has_table_privilege('tappa_app', t.name, 'TRIGGER')
                   OR pg_catalog.has_any_column_privilege('tappa_app', t.name, 'REFERENCES'))
       OR pg_catalog.has_any_column_privilege('tappa_app', 'public.leave_records', 'UPDATE')
       OR pg_catalog.has_any_column_privilege('tappa_app', 'public.leave_steps', 'UPDATE')
       OR EXISTS (SELECT 1 FROM pg_catalog.pg_attribute AS a
                   WHERE a.attnum > 0 AND NOT a.attisdropped
                     AND ((a.attrelid = 'public.leave_types'::pg_catalog.regclass
                           AND a.attname NOT IN ('requires_approval', 'active', 'full_pay_days', 'half_pay_days'))
                       OR (a.attrelid = 'public.hr_settings'::pg_catalog.regclass AND a.attname = 'tenant_id')
                       OR (a.attrelid = 'public.annual_leave_entitlements'::pg_catalog.regclass AND a.attname <> 'deleted_by')
                       OR (a.attrelid = 'public.public_holidays'::pg_catalog.regclass
                           AND a.attname NOT IN ('name', 'kind', 'paid', 'deleted_by')))
                     AND pg_catalog.has_column_privilege('tappa_app', a.attrelid, a.attnum, 'UPDATE'))
       OR EXISTS (SELECT 1 FROM (VALUES ('public.leave_records', 'id'), ('public.leave_records', 'created_at'),
                                        ('public.leave_steps', 'id'), ('public.leave_steps', 'created_at'),
                                        ('public.annual_leave_entitlements', 'id'), ('public.annual_leave_entitlements', 'created_at'),
                                        ('public.annual_leave_entitlements', 'deleted_by'), ('public.annual_leave_entitlements', 'deleted_at'),
                                        ('public.public_holidays', 'id'), ('public.public_holidays', 'created_at'),
                                        ('public.public_holidays', 'deleted_by'), ('public.public_holidays', 'deleted_at')) AS v(rel, col)
                   WHERE pg_catalog.has_column_privilege('tappa_app', v.rel, v.col, 'INSERT')) THEN
        RAISE EXCEPTION 'migration 00144 (M17-20): tappa_app reaches the leave tables beyond this file''s grants (an UPDATE of a record or a step, an UPDATE outside the listed values, a DELETE, TRUNCATE, TRIGGER or REFERENCES, or an insert of an id, a created_at or a deletion). Fix it by hand, then migrate again. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF EXISTS (SELECT 1 FROM unnest(v_tables) AS t(name)
                CROSS JOIN (VALUES ('SELECT'), ('INSERT'), ('UPDATE'), ('REFERENCES')) AS v(verb)
                WHERE pg_catalog.has_any_column_privilege('public', t.name, v.verb))
       OR EXISTS (SELECT 1 FROM unnest(v_tables) AS t(name)
                   CROSS JOIN (VALUES ('DELETE'), ('TRUNCATE'), ('TRIGGER')) AS v(verb)
                   WHERE pg_catalog.has_table_privilege('public', t.name, v.verb))
       OR EXISTS (SELECT 1 FROM unnest(v_tables) AS t(name)
                   CROSS JOIN pg_catalog.pg_roles AS r
                   WHERE r.rolname IN ('tappa_resolver', 'tappa_identitydefiner', 'tappa_holdingdefiner', 'tappa_feedwriter')
                     AND (pg_catalog.has_any_column_privilege(r.oid, t.name::pg_catalog.regclass, 'SELECT')
                          OR pg_catalog.has_any_column_privilege(r.oid, t.name::pg_catalog.regclass, 'INSERT')
                          OR pg_catalog.has_any_column_privilege(r.oid, t.name::pg_catalog.regclass, 'UPDATE')
                          OR pg_catalog.has_any_column_privilege(r.oid, t.name::pg_catalog.regclass, 'REFERENCES')
                          OR pg_catalog.has_table_privilege(r.oid, t.name::pg_catalog.regclass, 'DELETE')
                          OR pg_catalog.has_table_privilege(r.oid, t.name::pg_catalog.regclass, 'TRUNCATE')
                          OR pg_catalog.has_table_privilege(r.oid, t.name::pg_catalog.regclass, 'TRIGGER'))) THEN
        RAISE EXCEPTION 'migration 00144 (M17-20): PUBLIC, tappa_resolver, tappa_identitydefiner, tappa_holdingdefiner or tappa_feedwriter holds a privilege on the leave tables -- also through a role membership. Fix it by hand, then migrate again. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF EXISTS (SELECT 1 FROM pg_catalog.pg_roles AS r
                CROSS JOIN (VALUES ('public.leave_records'), ('public.leave_steps')) AS t(name)
                CROSS JOIN (VALUES ('SELECT'), ('INSERT'), ('UPDATE'), ('REFERENCES')) AS v(verb)
                WHERE r.rolname IN ('tappa_readonly', 'tappa_readwrite')
                  AND pg_catalog.has_any_column_privilege(r.oid, t.name::pg_catalog.regclass, v.verb))
       OR EXISTS (SELECT 1 FROM pg_catalog.pg_roles AS r
                   CROSS JOIN (VALUES ('public.leave_records'), ('public.leave_steps')) AS t(name)
                   CROSS JOIN (VALUES ('DELETE'), ('TRUNCATE'), ('TRIGGER')) AS v(verb)
                   WHERE r.rolname IN ('tappa_readonly', 'tappa_readwrite')
                     AND pg_catalog.has_table_privilege(r.oid, t.name::pg_catalog.regclass, v.verb)) THEN
        RAISE EXCEPTION 'migration 00144 (M17-20): tappa_readonly or tappa_readwrite reaches leave_records or leave_steps -- also through a role membership. Take it back by hand, then migrate again. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

-- +goose Down
-- 🔴 A DOWN OVER A ROW REFUSES (the card): a leave record, a step, an entitlement or a holiday is a manager's decision
-- and nothing could write it back; the types and the settings are the business's numbers. The runner check comes first
-- (00082's and 00127's guard: the tables are FORCE RLS, so only a role that sees every row may judge "no row"); then the
-- tables the DROP keys and the template CHECK's table are taken in one statement, with lock_timeout.
SET LOCAL lock_timeout = '1s';

-- +goose StatementBegin
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_roles
                    WHERE rolname = current_user AND (rolsuper OR rolbypassrls)) THEN
        RAISE EXCEPTION 'migration 00144 Down: the running role is neither superuser nor BYPASSRLS; under FORCE ROW LEVEL SECURITY it would see no row of the leave tables and remove them unseen. Run the migrations as tappa_owner. Nothing was changed.'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
END
$$;
-- +goose StatementEnd

LOCK TABLE public.leave_steps, public.leave_records, public.leave_types, public.hr_settings, public.annual_leave_entitlements,
           public.public_holidays, public.shift_template_slots, public.shift_log, public.employees, public.locations,
           public.departments, public.admin_users, public.tenants IN ACCESS EXCLUSIVE MODE;

-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM public.leave_records) OR EXISTS (SELECT 1 FROM public.leave_steps)
       OR EXISTS (SELECT 1 FROM public.leave_types) OR EXISTS (SELECT 1 FROM public.hr_settings)
       OR EXISTS (SELECT 1 FROM public.annual_leave_entitlements) OR EXISTS (SELECT 1 FROM public.public_holidays) THEN
        RAISE EXCEPTION 'migration 00144 Down: a leave table holds a row (a record, a step, a type, the settings, an entitlement or a holiday); going down would lose it. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

ALTER TABLE public.shift_template_slots DROP CONSTRAINT shift_template_slots_off_code_is_a_rest_label;
DROP TABLE public.leave_steps, public.leave_records, public.leave_types, public.hr_settings, public.annual_leave_entitlements,
           public.public_holidays;
DROP FUNCTION public.leave_names_the_actor();
DROP FUNCTION public.leave_steps_follow_the_lifecycle();
DROP FUNCTION public.leave_one_live_record_a_day();
DROP FUNCTION public.leave_plan_entry_fits();
DROP FUNCTION public.leave_plan_week_is_open();
DROP FUNCTION public.leave_records_writer_may_decide();
DROP FUNCTION public.leave_steps_writer_may_decide();
DROP FUNCTION public.annual_leave_entitlements_stamp_the_deletion();
DROP FUNCTION public.annual_leave_entitlements_not_on_own_row();
DROP FUNCTION public.public_holidays_keep_their_day();
