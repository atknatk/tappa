-- 00145 -- M17-28 (ADR 0052 K2; docs/plan/m17-ik.md M17-28): the business day's cutoff becomes DATED -- a person's
-- history ("from this day on") and their one-day exceptions, and the cascade's three tiers (business, branch,
-- department) each with a history of their own -- in three append-only tables, with the starting row of every level
-- that carries a value today.
--
-- NORMATIVE SOURCES: docs/plan/m17-ik.md M17-28 (choices 1, 2, 5, 8, 10, 11 and Kapsam); docs/adr/0052-ik-modulu.md K2 and
-- its "M17-28 uygulama notu"; CLAUDE.md §4.3 (the append-only family: 00021's pattern), §4.5, §6 (the five; the `arwd`
-- rule of ADR 0028 §1; the hot table rule).
--
-- THE ROWS CARRY A START AND NOTHING ELSE (FD-13). A row says "from this day the value is X" and holds until the next
-- start; there is no end date, so a reversed range cannot exist (HR-REF §1.5/4's corruption is impossible by shape). An
-- "edit in place" is a new row on the same start, and the resolver's rule makes it win: the latest start, then the newest
-- created_at, then the largest id (internal/domain/workweek's Resolve -- the one resolver). created_at is the database's
-- clock_timestamp() and no writer may name it: it is a resolver input (CLAUDE.md §6).
--
--   employee_day_cutoff_history     a person's own value from effective_from; day_cutoff NULL = back to the cascade
--   employee_day_cutoff_exceptions  one day of one person; the newest row of a day wins; day_cutoff NULL = withdrawn
--                                   (a tombstone -- the append-only form of the reference's "upsert")
--   day_cutoff_tier_history         a tier's value from effective_from: level 'tenant' (NOT NULL), 'location' or
--                                   'department' (NULL = inherit); the level names which key column is set
--
-- A cutoff is a minute of the day below 24:00, exactly 00064's CHECK. The resolver is Go's (internal/domain/businessday);
-- the SQL only narrows the rows it reads. The four columns 00064 added (tenants/locations/departments/employees.day_cutoff)
-- stay and become a MIRROR: every write sets the column to today's value in the same transaction, so an older binary rolled
-- back to reads today's value; the resolver never reads them.
--
-- WHO (00127's shape). A panel row names the admin it was written for (created_by, a composite key to admin_users in the
-- same business) and that admin must be the transaction's actor -- current_setting('tappa.admin_actor', true), which only
-- internal/adminauth's one helper writes from a verified session. The check binds the tappa_app session alone (00144's
-- form): the seed and the Faz D/E fixtures write as the owner, who cannot mark an actor (R5d). A backfill row has no
-- writer (the CHECK ties source and created_by); an exception is always a panel row, so it has no source column and its
-- writer is NOT NULL. tappa_app cannot write source, id or created_at.
--
-- THE OWN ROW (choice 10; ADR 0037 §4, ADR 0052 Ç3): a manager login linked to the person (employees.admin_user_id) may not
-- write the person's history or exception unless it is an owner's (who may; the trail says self_decided). The Go field gate
-- refuses first; the trigger is the second layer (00144's leave_not_on_own_row form, AFTER INSERT so it reads the row as
-- stored; the tappa_app session alone). Its message carries "of their own employee row", the phrase internal/domain/tenant's
-- ownCardBelt names ErrOwnCardField. The tier table names no person: a linked head-office manager may change their own
-- department's cutoff, as today -- a named cost (ADR 0037 §7 does not list it).
--
-- APPEND-ONLY, for every role (00021's pattern): no UPDATE or DELETE for tappa_app; tappa_forbid_mutation() refuses an
-- UPDATE or a DELETE by the owner too, and a TRUNCATE (also one reached by CASCADE).
--
-- THE KEYS ARE KEPT (ON DELETE RESTRICT): a venue or a department that a tier row names cannot be deleted -- a deleted tier
-- would turn history into a dangling id. A level that never carried a value writes no row (the row's absence IS
-- "inherit"), so a venue whose cutoff was never set is deleted as before.
--
-- THE BACKFILL (choice 5): every business gets a 'backfill' row for tenants.day_cutoff, and every venue, department and
-- employee whose day_cutoff is set gets one for that value -- each from the day the BUSINESS was created, in its zone (no
-- punch is older than its business). NULL writes nothing. The starting rows reproduce today's coalesce exactly, so no past
-- week is re-bucketed by this file (the one named deviation is M17-28 choice 4's -- the branch and the department are read
-- from the day's unit assignment, not the profile -- and it is the reader's, not this file's). A business created after
-- this file has no row and resolves to the system default 05:00 until its first write: tenants.day_cutoff is born '05:00'
-- (00064's DEFAULT; CreateTenant names no cutoff) and every later change goes through a writer that dates it, so the two
-- agree. The COVERAGE QUERY at the end refuses the migration unless every set column has its row (internal/db's walk test
-- runs the same query).
--
-- LOCKS (the hot table rule): the backfill only READS its sources (ACCESS SHARE), but CREATE TABLE's composite keys take
-- SHARE ROW EXCLUSIVE on their parents -- tenants, employees, locations, departments, admin_users -- until the commit. That
-- blocks their writers for the length of this transaction and nothing else: a tap's FOR KEY SHARE (ROW SHARE) does not
-- conflict with it. lock_timeout comes first (00127's measurement and argument). The tables are new and empty, so their
-- indexes are created here; no index is added to a hot table. The tap path also reads employee_unit_assignments now (choice
-- 4): its (tenant_id, employee_id, effective_from) index is 00127's and serves that read.

-- +goose Up
SET LOCAL lock_timeout = '1s';

-- +goose StatementBegin
DO $$
BEGIN
    IF pg_catalog.to_regclass('public.employee_unit_assignments') IS NULL
       OR pg_catalog.to_regprocedure('public.tappa_forbid_mutation()') IS NULL THEN
        RAISE EXCEPTION 'migration 00145 (M17-28) follows 00127: employee_unit_assignments or tappa_forbid_mutation is not there. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF pg_catalog.to_regclass('public.employee_day_cutoff_history') IS NOT NULL
       OR pg_catalog.to_regclass('public.employee_day_cutoff_exceptions') IS NOT NULL
       OR pg_catalog.to_regclass('public.day_cutoff_tier_history') IS NOT NULL
       OR EXISTS (SELECT 1 FROM pg_catalog.pg_proc
                   WHERE proname IN ('day_cutoff_names_the_actor', 'day_cutoff_not_on_own_row')) THEN
        RAISE EXCEPTION 'migration 00145 (M17-28) creates the business-day history tables and their two trigger functions, and one of them is already there. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    -- The backfill reads four FORCE ROW LEVEL SECURITY tables: a runner that is neither superuser nor BYPASSRLS would see
    -- nothing, backfill nothing and pass the coverage query vacuously (00082's guard).
    IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_roles
                    WHERE rolname = current_user AND (rolsuper OR rolbypassrls)) THEN
        RAISE EXCEPTION 'migration 00145 (M17-28): the running role is neither superuser nor BYPASSRLS; under FORCE ROW LEVEL SECURITY it would see no business and backfill nothing. Run the migrations as tappa_owner. Nothing was changed.'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
    -- 00126's rule for every trigger that reads the actor: no role or database default may name it.
    IF EXISTS (SELECT 1 FROM pg_catalog.pg_db_role_setting AS s, pg_catalog.unnest(s.setconfig) AS c(kv)
                WHERE pg_catalog.lower(pg_catalog.split_part(c.kv, '=', 1)) IN ('tappa.admin_actor', 'tappa.admin_actor_source')) THEN
        RAISE EXCEPTION 'migration 00145 (M17-28): a role or database default (ALTER ROLE / ALTER DATABASE ... SET) names the actor marker or its source; every session would carry a standing actor. Reset it, then migrate again. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

-- --- the person's history ------------------------------------------------------------------------------------------
CREATE TABLE employee_day_cutoff_history (
    id             uuid        NOT NULL DEFAULT gen_random_uuid(),
    tenant_id      uuid        NOT NULL REFERENCES tenants (id) ON DELETE RESTRICT,
    employee_id    uuid        NOT NULL,
    effective_from date        NOT NULL,
    day_cutoff     time,
    source         text        NOT NULL DEFAULT 'panel',
    created_by     uuid,
    created_at     timestamptz NOT NULL DEFAULT clock_timestamp(),
    CONSTRAINT employee_day_cutoff_history_pkey PRIMARY KEY (id),
    CONSTRAINT employee_day_cutoff_history_employee_fk FOREIGN KEY (employee_id, tenant_id)
        REFERENCES employees (id, tenant_id) ON DELETE RESTRICT,
    -- The writer is an admin of the same business (MATCH SIMPLE: a backfill row has none).
    CONSTRAINT employee_day_cutoff_history_created_by_fk FOREIGN KEY (created_by, tenant_id)
        REFERENCES admin_users (id, tenant_id) ON DELETE RESTRICT,
    -- isfinite: an infinite start is no day.
    CONSTRAINT employee_day_cutoff_history_from_a_day CHECK (isfinite(effective_from)),
    CONSTRAINT employee_day_cutoff_history_is_a_minute_of_the_day
        CHECK (date_part('second', day_cutoff) = 0 AND day_cutoff < '24:00'),
    CONSTRAINT employee_day_cutoff_history_source_known CHECK (source IN ('panel', 'backfill')),
    CONSTRAINT employee_day_cutoff_history_panel_rows_name_a_writer CHECK ((source = 'panel') = (created_by IS NOT NULL))
);
-- tenant_id leads (CLAUDE.md §6); (employee, effective_from) is the resolver's order and the tap's narrowed read.
CREATE INDEX employee_day_cutoff_history_tenant_employee_from_idx
    ON employee_day_cutoff_history (tenant_id, employee_id, effective_from);

-- --- the person's one-day exceptions -------------------------------------------------------------------------------
CREATE TABLE employee_day_cutoff_exceptions (
    id          uuid        NOT NULL DEFAULT gen_random_uuid(),
    tenant_id   uuid        NOT NULL REFERENCES tenants (id) ON DELETE RESTRICT,
    employee_id uuid        NOT NULL,
    day         date        NOT NULL,
    day_cutoff  time,
    created_by  uuid        NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT clock_timestamp(),
    CONSTRAINT employee_day_cutoff_exceptions_pkey PRIMARY KEY (id),
    CONSTRAINT employee_day_cutoff_exceptions_employee_fk FOREIGN KEY (employee_id, tenant_id)
        REFERENCES employees (id, tenant_id) ON DELETE RESTRICT,
    CONSTRAINT employee_day_cutoff_exceptions_created_by_fk FOREIGN KEY (created_by, tenant_id)
        REFERENCES admin_users (id, tenant_id) ON DELETE RESTRICT,
    CONSTRAINT employee_day_cutoff_exceptions_a_day CHECK (isfinite(day)),
    CONSTRAINT employee_day_cutoff_exceptions_is_a_minute_of_the_day
        CHECK (date_part('second', day_cutoff) = 0 AND day_cutoff < '24:00')
);
CREATE INDEX employee_day_cutoff_exceptions_tenant_employee_day_idx
    ON employee_day_cutoff_exceptions (tenant_id, employee_id, day);

-- --- the cascade's tiers -------------------------------------------------------------------------------------------
CREATE TABLE day_cutoff_tier_history (
    id             uuid        NOT NULL DEFAULT gen_random_uuid(),
    tenant_id      uuid        NOT NULL REFERENCES tenants (id) ON DELETE RESTRICT,
    level          text        NOT NULL,
    location_id    uuid,
    department_id  uuid,
    effective_from date        NOT NULL,
    day_cutoff     time,
    source         text        NOT NULL DEFAULT 'panel',
    created_by     uuid,
    created_at     timestamptz NOT NULL DEFAULT clock_timestamp(),
    CONSTRAINT day_cutoff_tier_history_pkey PRIMARY KEY (id),
    -- MATCH SIMPLE: a business or department row is not checked against locations, a business or venue row not against
    -- departments.
    CONSTRAINT day_cutoff_tier_history_location_fk FOREIGN KEY (location_id, tenant_id)
        REFERENCES locations (id, tenant_id) ON DELETE RESTRICT,
    CONSTRAINT day_cutoff_tier_history_department_fk FOREIGN KEY (department_id, tenant_id)
        REFERENCES departments (id, tenant_id) ON DELETE RESTRICT,
    CONSTRAINT day_cutoff_tier_history_created_by_fk FOREIGN KEY (created_by, tenant_id)
        REFERENCES admin_users (id, tenant_id) ON DELETE RESTRICT,
    -- The level names its one key: the business is tenant_id itself, a branch its venue, a department its department.
    CONSTRAINT day_cutoff_tier_history_level_names_its_key CHECK (
        (level = 'tenant' AND location_id IS NULL AND department_id IS NULL)
        OR (level = 'location' AND location_id IS NOT NULL AND department_id IS NULL)
        OR (level = 'department' AND department_id IS NOT NULL AND location_id IS NULL)),
    -- The business level never inherits: it is the end of the cascade (00064's NOT NULL).
    CONSTRAINT day_cutoff_tier_history_business_has_a_value CHECK (level <> 'tenant' OR day_cutoff IS NOT NULL),
    CONSTRAINT day_cutoff_tier_history_from_a_day CHECK (isfinite(effective_from)),
    CONSTRAINT day_cutoff_tier_history_is_a_minute_of_the_day
        CHECK (date_part('second', day_cutoff) = 0 AND day_cutoff < '24:00'),
    CONSTRAINT day_cutoff_tier_history_source_known CHECK (source IN ('panel', 'backfill')),
    CONSTRAINT day_cutoff_tier_history_panel_rows_name_a_writer CHECK ((source = 'panel') = (created_by IS NOT NULL))
);
CREATE INDEX day_cutoff_tier_history_tenant_level_from_idx
    ON day_cutoff_tier_history (tenant_id, level, effective_from);
CREATE INDEX day_cutoff_tier_history_tenant_location_from_idx
    ON day_cutoff_tier_history (tenant_id, location_id, effective_from) WHERE level = 'location';
CREATE INDEX day_cutoff_tier_history_tenant_department_from_idx
    ON day_cutoff_tier_history (tenant_id, department_id, effective_from) WHERE level = 'department';

-- --- RLS: the five (CLAUDE.md §6) ------------------------------------------------------------------------------------
ALTER TABLE employee_day_cutoff_history ENABLE ROW LEVEL SECURITY;
ALTER TABLE employee_day_cutoff_history FORCE ROW LEVEL SECURITY;
CREATE POLICY employee_day_cutoff_history_tenant_isolation ON employee_day_cutoff_history
    USING      (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

ALTER TABLE employee_day_cutoff_exceptions ENABLE ROW LEVEL SECURITY;
ALTER TABLE employee_day_cutoff_exceptions FORCE ROW LEVEL SECURITY;
CREATE POLICY employee_day_cutoff_exceptions_tenant_isolation ON employee_day_cutoff_exceptions
    USING      (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

ALTER TABLE day_cutoff_tier_history ENABLE ROW LEVEL SECURITY;
ALTER TABLE day_cutoff_tier_history FORCE ROW LEVEL SECURITY;
CREATE POLICY day_cutoff_tier_history_tenant_isolation ON day_cutoff_tier_history
    USING      (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

-- --- append-only for every role (00021's pattern) --------------------------------------------------------------------
CREATE TRIGGER employee_day_cutoff_history_no_mutation
    BEFORE UPDATE OR DELETE ON employee_day_cutoff_history
    FOR EACH ROW EXECUTE FUNCTION tappa_forbid_mutation();
CREATE TRIGGER employee_day_cutoff_history_no_truncate
    BEFORE TRUNCATE ON employee_day_cutoff_history
    FOR EACH STATEMENT EXECUTE FUNCTION tappa_forbid_mutation();
CREATE TRIGGER employee_day_cutoff_exceptions_no_mutation
    BEFORE UPDATE OR DELETE ON employee_day_cutoff_exceptions
    FOR EACH ROW EXECUTE FUNCTION tappa_forbid_mutation();
CREATE TRIGGER employee_day_cutoff_exceptions_no_truncate
    BEFORE TRUNCATE ON employee_day_cutoff_exceptions
    FOR EACH STATEMENT EXECUTE FUNCTION tappa_forbid_mutation();
CREATE TRIGGER day_cutoff_tier_history_no_mutation
    BEFORE UPDATE OR DELETE ON day_cutoff_tier_history
    FOR EACH ROW EXECUTE FUNCTION tappa_forbid_mutation();
CREATE TRIGGER day_cutoff_tier_history_no_truncate
    BEFORE TRUNCATE ON day_cutoff_tier_history
    FOR EACH STATEMENT EXECUTE FUNCTION tappa_forbid_mutation();

-- --- a panel row names the transaction's actor (the tappa_app session alone; 00144's form) ---------------------------
-- SECURITY INVOKER, owned by tappa_owner, search_path pinned, EXECUTE in the owner alone (T138's shape; a trigger fires
-- without an EXECUTE check). It reads no table. No marker, an empty one, or one that is not created_by refuses (42501); a
-- marker that is not a uuid fails the cast (22P02) -- refused either way. AFTER INSERT: it reads the row as stored.
-- +goose StatementBegin
CREATE FUNCTION public.day_cutoff_names_the_actor()
    RETURNS trigger
    LANGUAGE plpgsql
    SECURITY INVOKER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_actor uuid;
BEGIN
    IF TG_WHEN <> 'AFTER' OR TG_LEVEL <> 'ROW' OR TG_OP <> 'INSERT'
       OR TG_RELID NOT IN ('public.employee_day_cutoff_history'::pg_catalog.regclass,
                           'public.employee_day_cutoff_exceptions'::pg_catalog.regclass,
                           'public.day_cutoff_tier_history'::pg_catalog.regclass) THEN
        RAISE EXCEPTION 'day_cutoff_names_the_actor: bound to a table or an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF current_user <> 'tappa_app' THEN
        RETURN NULL;
    END IF;
    v_actor := NULLIF(pg_catalog.current_setting('tappa.admin_actor', true), '')::uuid;
    IF v_actor IS NULL OR NEW.created_by IS DISTINCT FROM v_actor THEN
        RAISE EXCEPTION 'a business-day change written from the panel names the transaction''s verified actor as its writer'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION public.day_cutoff_names_the_actor() FROM PUBLIC;

-- --- the own row (the tappa_app session alone; 00144's leave_not_on_own_row form) -----------------------------------
-- The person and the writer's role in one statement, the person held FOR SHARE (00132's read).
-- +goose StatementBegin
CREATE FUNCTION public.day_cutoff_not_on_own_row()
    RETURNS trigger
    LANGUAGE plpgsql
    SECURITY INVOKER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_link uuid;
    v_role text;
BEGIN
    IF TG_WHEN <> 'AFTER' OR TG_LEVEL <> 'ROW' OR TG_OP <> 'INSERT'
       OR TG_RELID NOT IN ('public.employee_day_cutoff_history'::pg_catalog.regclass,
                           'public.employee_day_cutoff_exceptions'::pg_catalog.regclass) THEN
        RAISE EXCEPTION 'day_cutoff_not_on_own_row: bound to a table or an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF current_user <> 'tappa_app' THEN
        RETURN NULL;
    END IF;
    SELECT e.admin_user_id, a.role INTO v_link, v_role
      FROM public.employees AS e
      LEFT JOIN public.admin_users AS a
             ON a.id = NEW.created_by
            AND a.tenant_id = NEW.tenant_id
     WHERE e.id = NEW.employee_id
       AND e.tenant_id = NEW.tenant_id
       FOR SHARE OF e;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'a business-day change names a person its writer cannot see'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF v_link = NEW.created_by AND v_role IS DISTINCT FROM 'owner' THEN
        RAISE EXCEPTION 'a manager writes no business-day history or exception of their own employee row'
            USING ERRCODE = 'insufficient_privilege', CONSTRAINT = 'day_cutoff_not_on_own_row';
    END IF;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION public.day_cutoff_not_on_own_row() FROM PUBLIC;

-- --- the bindings --------------------------------------------------------------------------------------------------
-- AFTER triggers of one moment fire by NAME: "name_the_actor" < "not_on_own_row", so a write breaking both is refused by
-- the actor.
CREATE TRIGGER employee_day_cutoff_history_name_the_actor
    AFTER INSERT ON employee_day_cutoff_history
    FOR EACH ROW EXECUTE FUNCTION public.day_cutoff_names_the_actor();
CREATE TRIGGER employee_day_cutoff_history_not_on_own_row
    AFTER INSERT ON employee_day_cutoff_history
    FOR EACH ROW EXECUTE FUNCTION public.day_cutoff_not_on_own_row();
CREATE TRIGGER employee_day_cutoff_exceptions_name_the_actor
    AFTER INSERT ON employee_day_cutoff_exceptions
    FOR EACH ROW EXECUTE FUNCTION public.day_cutoff_names_the_actor();
CREATE TRIGGER employee_day_cutoff_exceptions_not_on_own_row
    AFTER INSERT ON employee_day_cutoff_exceptions
    FOR EACH ROW EXECUTE FUNCTION public.day_cutoff_not_on_own_row();
CREATE TRIGGER day_cutoff_tier_history_name_the_actor
    AFTER INSERT ON day_cutoff_tier_history
    FOR EACH ROW EXECUTE FUNCTION public.day_cutoff_names_the_actor();

-- --- tappa_app (ADR 0028 §1's `arwd` rule) ---------------------------------------------------------------------------
-- Production's default ACL hands a new table to tappa_app with four verbs: these start from nothing. tappa_app reads every
-- column -- the tap path reads all three (a missing GRANT is visible only to a test that runs as tappa_app) -- and inserts
-- a row by naming its subject, its day, its value and its writer; id, source and created_at are the database's. No UPDATE,
-- no DELETE.
REVOKE ALL ON employee_day_cutoff_history FROM tappa_app;
GRANT SELECT (id, tenant_id, employee_id, effective_from, day_cutoff, source, created_by, created_at)
    ON employee_day_cutoff_history TO tappa_app;
GRANT INSERT (tenant_id, employee_id, effective_from, day_cutoff, created_by)
    ON employee_day_cutoff_history TO tappa_app;

REVOKE ALL ON employee_day_cutoff_exceptions FROM tappa_app;
GRANT SELECT (id, tenant_id, employee_id, day, day_cutoff, created_by, created_at)
    ON employee_day_cutoff_exceptions TO tappa_app;
GRANT INSERT (tenant_id, employee_id, day, day_cutoff, created_by)
    ON employee_day_cutoff_exceptions TO tappa_app;

REVOKE ALL ON day_cutoff_tier_history FROM tappa_app;
GRANT SELECT (id, tenant_id, level, location_id, department_id, effective_from, day_cutoff, source, created_by, created_at)
    ON day_cutoff_tier_history TO tappa_app;
GRANT INSERT (tenant_id, level, location_id, department_id, effective_from, day_cutoff, created_by)
    ON day_cutoff_tier_history TO tappa_app;

-- --- THE BACKFILL ----------------------------------------------------------------------------------------------------
-- The migration role bypasses RLS. The start is the business's creation day in its own zone. The NOT EXISTS makes each
-- statement safe to run again. No unique index holds "one starting row per subject": the owner's fixtures (seed, tests)
-- date a value by adding another owner row, and the resolver's tie-breaks make the newest win.
INSERT INTO day_cutoff_tier_history (tenant_id, level, effective_from, day_cutoff, source)
SELECT t.id, 'tenant', (t.created_at AT TIME ZONE t.timezone)::date, t.day_cutoff, 'backfill'
FROM tenants AS t
WHERE NOT EXISTS (SELECT 1 FROM day_cutoff_tier_history AS h
                   WHERE h.tenant_id = t.id AND h.level = 'tenant' AND h.source = 'backfill');

INSERT INTO day_cutoff_tier_history (tenant_id, level, location_id, effective_from, day_cutoff, source)
SELECT l.tenant_id, 'location', l.id, (t.created_at AT TIME ZONE t.timezone)::date, l.day_cutoff, 'backfill'
FROM locations AS l
JOIN tenants AS t ON t.id = l.tenant_id
WHERE l.day_cutoff IS NOT NULL
  AND NOT EXISTS (SELECT 1 FROM day_cutoff_tier_history AS h
                   WHERE h.tenant_id = l.tenant_id AND h.level = 'location' AND h.location_id = l.id
                     AND h.source = 'backfill');

INSERT INTO day_cutoff_tier_history (tenant_id, level, department_id, effective_from, day_cutoff, source)
SELECT d.tenant_id, 'department', d.id, (t.created_at AT TIME ZONE t.timezone)::date, d.day_cutoff, 'backfill'
FROM departments AS d
JOIN tenants AS t ON t.id = d.tenant_id
WHERE d.day_cutoff IS NOT NULL
  AND NOT EXISTS (SELECT 1 FROM day_cutoff_tier_history AS h
                   WHERE h.tenant_id = d.tenant_id AND h.level = 'department' AND h.department_id = d.id
                     AND h.source = 'backfill');

INSERT INTO employee_day_cutoff_history (tenant_id, employee_id, effective_from, day_cutoff, source)
SELECT e.tenant_id, e.id, (t.created_at AT TIME ZONE t.timezone)::date, e.day_cutoff, 'backfill'
FROM employees AS e
JOIN tenants AS t ON t.id = e.tenant_id
WHERE e.day_cutoff IS NOT NULL
  AND NOT EXISTS (SELECT 1 FROM employee_day_cutoff_history AS h
                   WHERE h.tenant_id = e.tenant_id AND h.employee_id = e.id AND h.source = 'backfill');

-- --- the reach and the coverage, measured ----------------------------------------------------------------------------
-- tappa_app may not update, delete, truncate, trigger or reference the three tables, nor write id, source or created_at;
-- PUBLIC and the product's other roles reach nothing (named roles: 00122's reason). Then the coverage query: a set column
-- without its starting row refuses the migration.
-- +goose StatementBegin
DO $$
DECLARE
    v_table   text;
    v_missing bigint;
    v_rows    bigint;
BEGIN
    FOREACH v_table IN ARRAY ARRAY['public.employee_day_cutoff_history', 'public.employee_day_cutoff_exceptions',
                                   'public.day_cutoff_tier_history'] LOOP
        IF pg_catalog.has_table_privilege('tappa_app', v_table, 'UPDATE')
           OR pg_catalog.has_any_column_privilege('tappa_app', v_table, 'UPDATE')
           OR pg_catalog.has_table_privilege('tappa_app', v_table, 'DELETE')
           OR pg_catalog.has_table_privilege('tappa_app', v_table, 'TRUNCATE')
           OR pg_catalog.has_table_privilege('tappa_app', v_table, 'TRIGGER')
           OR pg_catalog.has_any_column_privilege('tappa_app', v_table, 'REFERENCES')
           OR pg_catalog.has_column_privilege('tappa_app', v_table, 'id', 'INSERT')
           OR pg_catalog.has_column_privilege('tappa_app', v_table, 'created_at', 'INSERT')
           -- CASE, not AND: the exceptions table has no source column, and only CASE promises the order. In
           -- parentheses: PL/pgSQL ends an IF condition at its first top-level THEN, the CASE's own included.
           OR (CASE WHEN v_table = 'public.employee_day_cutoff_exceptions' THEN false
                    ELSE pg_catalog.has_column_privilege('tappa_app', v_table, 'source', 'INSERT') END)
           OR EXISTS (SELECT 1 FROM (VALUES ('SELECT'), ('INSERT'), ('UPDATE'), ('REFERENCES')) AS v(verb)
                       WHERE pg_catalog.has_any_column_privilege('public', v_table, v.verb))
           OR EXISTS (SELECT 1 FROM (VALUES ('DELETE'), ('TRUNCATE'), ('TRIGGER')) AS v(verb)
                       WHERE pg_catalog.has_table_privilege('public', v_table, v.verb))
           OR EXISTS (SELECT 1 FROM pg_catalog.pg_roles AS r
                       WHERE r.rolname IN ('tappa_resolver', 'tappa_identitydefiner', 'tappa_holdingdefiner', 'tappa_feedwriter')
                         AND (pg_catalog.has_any_column_privilege(r.oid, v_table::pg_catalog.regclass, 'SELECT')
                              OR pg_catalog.has_any_column_privilege(r.oid, v_table::pg_catalog.regclass, 'INSERT')
                              OR pg_catalog.has_any_column_privilege(r.oid, v_table::pg_catalog.regclass, 'UPDATE')
                              OR pg_catalog.has_any_column_privilege(r.oid, v_table::pg_catalog.regclass, 'REFERENCES')
                              OR pg_catalog.has_table_privilege(r.oid, v_table::pg_catalog.regclass, 'DELETE')
                              OR pg_catalog.has_table_privilege(r.oid, v_table::pg_catalog.regclass, 'TRUNCATE')
                              OR pg_catalog.has_table_privilege(r.oid, v_table::pg_catalog.regclass, 'TRIGGER'))) THEN
            RAISE EXCEPTION 'migration 00145 (M17-28): tappa_app must not update, delete, truncate, trigger or reference %, or write its id, source or created_at; PUBLIC, tappa_resolver, tappa_identitydefiner, tappa_holdingdefiner and tappa_feedwriter may hold no privilege on it -- also through a role membership. Fix it by hand, then migrate again. Nothing was changed.', v_table
                USING ERRCODE = 'object_not_in_prerequisite_state';
        END IF;
    END LOOP;

    SELECT (SELECT count(*) FROM public.tenants AS t
             WHERE NOT EXISTS (SELECT 1 FROM public.day_cutoff_tier_history AS h
                                WHERE h.tenant_id = t.id AND h.level = 'tenant'))
         + (SELECT count(*) FROM public.locations AS l
             WHERE l.day_cutoff IS NOT NULL
               AND NOT EXISTS (SELECT 1 FROM public.day_cutoff_tier_history AS h
                                WHERE h.tenant_id = l.tenant_id AND h.level = 'location' AND h.location_id = l.id))
         + (SELECT count(*) FROM public.departments AS d
             WHERE d.day_cutoff IS NOT NULL
               AND NOT EXISTS (SELECT 1 FROM public.day_cutoff_tier_history AS h
                                WHERE h.tenant_id = d.tenant_id AND h.level = 'department' AND h.department_id = d.id))
         + (SELECT count(*) FROM public.employees AS e
             WHERE e.day_cutoff IS NOT NULL
               AND NOT EXISTS (SELECT 1 FROM public.employee_day_cutoff_history AS h
                                WHERE h.tenant_id = e.tenant_id AND h.employee_id = e.id))
      INTO v_missing;
    IF v_missing <> 0 THEN
        RAISE EXCEPTION 'migration 00145 (M17-28): % business-day level(s) carry a cutoff and no starting row after the backfill. Nothing was changed.', v_missing
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;

    SELECT (SELECT count(*) FROM public.day_cutoff_tier_history) + (SELECT count(*) FROM public.employee_day_cutoff_history)
      INTO v_rows;
    RAISE NOTICE 'migration 00145 (M17-28): % starting business-day row(s) written', v_rows;
END
$$;
-- +goose StatementEnd

-- +goose Down
-- 🔴 A DOWN OVER A PANEL ROW REFUSES (the card: "backfill dışında satır varken reddeder"): a panel row is a manager's
-- dated decision and nothing could write it back (the mirror holds only today's value); a backfill row is this file's and
-- its Up writes it again. Every exception is a panel row. The DROPs take ACCESS EXCLUSIVE on the tables and on every parent
-- their keys name -- taken first, in one statement, with lock_timeout.
SET LOCAL lock_timeout = '1s';

LOCK TABLE public.employee_day_cutoff_history, public.employee_day_cutoff_exceptions, public.day_cutoff_tier_history,
           public.employees, public.locations, public.departments, public.admin_users, public.tenants
    IN ACCESS EXCLUSIVE MODE;

-- Only a role that sees every row may judge "no panel row" (00082's guard): the tables are FORCE RLS.
-- +goose StatementBegin
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_roles
                    WHERE rolname = current_user AND (rolsuper OR rolbypassrls)) THEN
        RAISE EXCEPTION 'migration 00145 Down: the running role is neither superuser nor BYPASSRLS; under FORCE ROW LEVEL SECURITY it would see no business-day row and drop them unseen. Run the migrations as tappa_owner. Nothing was changed.'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
    IF EXISTS (SELECT 1 FROM public.employee_day_cutoff_history WHERE source <> 'backfill')
       OR EXISTS (SELECT 1 FROM public.employee_day_cutoff_exceptions)
       OR EXISTS (SELECT 1 FROM public.day_cutoff_tier_history WHERE source <> 'backfill') THEN
        RAISE EXCEPTION 'migration 00145 Down: the business-day history holds a row written from the panel (a dated change or an exception); dropping it would lose it. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

DROP TABLE public.employee_day_cutoff_history;
DROP TABLE public.employee_day_cutoff_exceptions;
DROP TABLE public.day_cutoff_tier_history;
DROP FUNCTION public.day_cutoff_names_the_actor();
DROP FUNCTION public.day_cutoff_not_on_own_row();
