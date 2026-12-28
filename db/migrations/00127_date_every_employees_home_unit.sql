-- 00127 -- M17-08 (ADR 0052; docs/plan/m17-ik.md M17-08): every employee's HOME UNIT, dated from a Monday, in
-- an append-only history -- and the starting row of every employee who has a home venue today.
--
-- NORMATIVE SOURCES: docs/plan/m17-ik.md M17-08 (the card, and its dated correction: M17-02 deferred, so the
-- backfill writes the starting row only); docs/adr/0052-ik-modulu.md "M17-08 uygulama notu"; CLAUDE.md §4.3
-- (the append-only family: 00021's pattern), §4.5, §6 (the five; the `arwd` rule of ADR 0028 §1; the hot
-- table rule).
--
-- THE UNIT is the pair (location_id, department_id): the department's unit when there is one, else the
-- venue's (a department always sits under a venue -- 00002 -- so there is no venue-less department here).
-- A unit is the venue or the department row itself; nothing is matched by name.
--
-- THE ROW. effective_from is a DATE and a MONDAY (the CHECK), the first day of the week from which the
-- employee belongs to the unit. A unit on day X is the row in force on X: of the rows with
-- effective_from <= X, the latest start; on the same start the newest created_at, then the largest id --
-- internal/domain/workweek's Resolve, which internal/domain/tenant applies to these rows (the one resolver;
-- a week reads its Monday, a month its last day). created_at is the database's own clock_timestamp() and no
-- writer may name it: it is a resolver input (CLAUDE.md §6, "the application does not write a time a
-- decision reads"), and clock_timestamp() rather than now() orders two rows written in one transaction.
--
-- WHO. source is 'panel' or 'backfill'. A panel row names the admin it was written for (created_by, a
-- composite key to admin_users in the same business) and that admin must be the transaction's actor --
-- current_setting('tappa.admin_actor', true), which only internal/adminauth's one helper writes from a
-- verified session: the trigger below refuses anything else (attribution, not authentication: 00126's
-- argument). A backfill row has no actor (the CHECK ties the two together) -- the named exception to the
-- plan's "a new actor column is NOT NULL" rule. tappa_app cannot write source at all (no INSERT on the
-- column), so every row the application writes is a panel row; backfill rows come from this file, the seed
-- and the runbook's re-run (deploy/README.md), all as the owner.
--
-- APPEND-ONLY, for every role (00021's pattern): no UPDATE or DELETE for tappa_app; tappa_forbid_mutation()
-- refuses an UPDATE or a DELETE by the owner too, and a TRUNCATE (also one reached by CASCADE). A change of
-- unit is a new row; a wrong row is corrected by a later row, never edited.
--
-- THE UNITS ARE KEPT (ON DELETE RESTRICT): a venue or a department that any row names cannot be deleted --
-- a deleted unit would turn history into a dangling id (HR-REF §1.1.3). The panel's delete paths answer that
-- with a sentence of their own (internal/domain/tenant ErrVenueInUnitHistory / ErrDepartmentInUnitHistory).
--
-- THE BACKFILL (the card, corrected 2026-12-11: M17-02's measurements are deferred, so ONLY the starting row):
-- every employee with a home venue -- active, invited and deactivated alike -- gets one 'backfill' row for
-- the unit they hold now, from the Monday of the week their row was created in, in the business's zone.
-- An employee with no home venue (location_id NULL: an API-managed row, K-14) stays WITHOUT a unit and is
-- counted (the NOTICE below). No employee.moved history is rebuilt from audit_log.
--   Measured on the development seed (2026-12-11): Kebab Factory 25 employees, 25 starting rows (all venue
--   units, no department), 0 without a unit; Kebab Manufacturing 11 employees, 11 starting rows (10
--   department units, 1 venue unit), 0 without a unit. The production count is what this file's NOTICE
--   prints when it runs; it cannot be known here.
--
-- LOCKS (the hot table rule; measured 2026-12-11 on PostgreSQL 16, inside the transaction): the backfill only
-- READS employees (ACCESS SHARE), but CREATE TABLE's four composite keys take SHARE ROW EXCLUSIVE on their
-- parents -- employees, locations, departments, admin_users (and tenants') -- until the commit. That blocks
-- their writers (an activation's UPDATE employees, a panel move, a sign-in stamp on admin_users) for the
-- length of this transaction and nothing else: a tap's FOR KEY SHARE (ROW SHARE) does not conflict with it.
-- lock_timeout comes first, so the file gives up after a second behind a long transaction instead of queueing
-- everyone behind itself. The length, measured: deploy/README.md "M17-08".
--
-- THE COVERAGE QUERY runs at the end and refuses the migration unless every employee with a home venue has a
-- row (internal/db's walk test runs the same query).

-- +goose Up
SET LOCAL lock_timeout = '1s';

-- +goose StatementBegin
DO $$
BEGIN
    IF pg_catalog.to_regclass('public.employee_unit_assignments') IS NOT NULL
       OR pg_catalog.to_regprocedure('public.employee_unit_assignments_name_the_actor()') IS NOT NULL THEN
        RAISE EXCEPTION 'migration 00127 (M17-08) creates employee_unit_assignments and its actor trigger, and one of them is already there. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    -- The backfill reads employees, which is FORCE ROW LEVEL SECURITY: a runner that is neither superuser nor
    -- BYPASSRLS would see no employee, backfill nothing and pass the coverage query vacuously (00082's guard).
    IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_roles
                    WHERE rolname = current_user AND (rolsuper OR rolbypassrls)) THEN
        RAISE EXCEPTION 'migration 00127 (M17-08): the running role is neither superuser nor BYPASSRLS; under FORCE ROW LEVEL SECURITY it would see no employee and backfill nothing. Run the migrations as tappa_owner. Nothing was changed.'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
    -- 00126's rule for every trigger that reads the actor: no role or database default may name it (a
    -- standing marker would make every session's rows carry it).
    IF EXISTS (SELECT 1 FROM pg_catalog.pg_db_role_setting AS s, pg_catalog.unnest(s.setconfig) AS c(kv)
                WHERE pg_catalog.lower(pg_catalog.split_part(c.kv, '=', 1)) IN ('tappa.admin_actor', 'tappa.admin_actor_source')) THEN
        RAISE EXCEPTION 'migration 00127 (M17-08): a role or database default (ALTER ROLE / ALTER DATABASE ... SET) names the actor marker or its source; every session would carry a standing actor. Reset it, then migrate again. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

CREATE TABLE employee_unit_assignments (
    id             uuid        NOT NULL DEFAULT gen_random_uuid(),
    tenant_id      uuid        NOT NULL REFERENCES tenants (id) ON DELETE RESTRICT,
    employee_id    uuid        NOT NULL,
    location_id    uuid        NOT NULL,
    department_id  uuid,
    effective_from date        NOT NULL,
    source         text        NOT NULL DEFAULT 'panel',
    created_by     uuid,
    created_at     timestamptz NOT NULL DEFAULT clock_timestamp(),
    CONSTRAINT employee_unit_assignments_pkey PRIMARY KEY (id),
    CONSTRAINT employee_unit_assignments_employee_fk FOREIGN KEY (employee_id, tenant_id)
        REFERENCES employees (id, tenant_id) ON DELETE RESTRICT,
    CONSTRAINT employee_unit_assignments_location_fk FOREIGN KEY (location_id, tenant_id)
        REFERENCES locations (id, tenant_id) ON DELETE RESTRICT,
    -- MATCH SIMPLE: a venue unit (department_id NULL) is not checked against departments.
    CONSTRAINT employee_unit_assignments_department_fk FOREIGN KEY (department_id, tenant_id)
        REFERENCES departments (id, tenant_id) ON DELETE RESTRICT,
    -- The writer is an admin of the same business (MATCH SIMPLE: a backfill row has none).
    CONSTRAINT employee_unit_assignments_created_by_fk FOREIGN KEY (created_by, tenant_id)
        REFERENCES admin_users (id, tenant_id) ON DELETE RESTRICT,
    -- ISO day of week 1 = Monday, whatever the server's DateStyle or locale. isfinite first: EXTRACT of
    -- 'infinity' / '-infinity' is NULL, and a NULL CHECK passes -- an infinite date is no Monday.
    CONSTRAINT employee_unit_assignments_from_a_monday CHECK (isfinite(effective_from) AND EXTRACT(ISODOW FROM effective_from) = 1),
    CONSTRAINT employee_unit_assignments_source_known CHECK (source IN ('panel', 'backfill')),
    CONSTRAINT employee_unit_assignments_panel_rows_name_a_writer CHECK ((source = 'panel') = (created_by IS NOT NULL))
);

-- tenant_id leads (CLAUDE.md §6); (employee, effective_from) is the resolver's order.
CREATE INDEX employee_unit_assignments_tenant_employee_from_idx
    ON employee_unit_assignments (tenant_id, employee_id, effective_from);
-- One starting row per employee: the backfill, the seed and the runbook's re-run cannot write a second.
CREATE UNIQUE INDEX employee_unit_assignments_one_backfill_key
    ON employee_unit_assignments (tenant_id, employee_id) WHERE source = 'backfill';

-- --- RLS: the five (CLAUDE.md §6) -------------------------------------------------------------------
ALTER TABLE employee_unit_assignments ENABLE ROW LEVEL SECURITY;
ALTER TABLE employee_unit_assignments FORCE ROW LEVEL SECURITY;
CREATE POLICY employee_unit_assignments_tenant_isolation ON employee_unit_assignments
    USING      (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

-- --- append-only for every role (00021's pattern) ----------------------------------------------------
CREATE TRIGGER employee_unit_assignments_no_mutation
    BEFORE UPDATE OR DELETE ON employee_unit_assignments
    FOR EACH ROW EXECUTE FUNCTION tappa_forbid_mutation();
CREATE TRIGGER employee_unit_assignments_no_truncate
    BEFORE TRUNCATE ON employee_unit_assignments
    FOR EACH STATEMENT EXECUTE FUNCTION tappa_forbid_mutation();

-- --- a panel row names the transaction's actor --------------------------------------------------------
-- SECURITY INVOKER, owned by tappa_owner, search_path pinned, EXECUTE in the owner alone (T138's shape; a
-- trigger fires without an EXECUTE check). It reads no table. No marker, an empty one, or one that is not
-- created_by refuses (42501); a marker that is not a uuid fails the cast (22P02) -- refused either way.
-- AFTER INSERT, like 00126's arms: it reads the row as stored, after every BEFORE trigger, so a BEFORE
-- trigger that sorts after it cannot rewrite created_by (or source) past the check.
-- +goose StatementBegin
CREATE FUNCTION public.employee_unit_assignments_name_the_actor()
    RETURNS trigger
    LANGUAGE plpgsql
    SECURITY INVOKER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_actor uuid;
BEGIN
    IF TG_WHEN <> 'AFTER' OR TG_LEVEL <> 'ROW' OR TG_OP <> 'INSERT'
       OR TG_RELID <> 'public.employee_unit_assignments'::pg_catalog.regclass THEN
        RAISE EXCEPTION 'employee_unit_assignments_name_the_actor: bound to a table or an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF NEW.source <> 'panel' THEN
        RETURN NULL;
    END IF;
    v_actor := NULLIF(pg_catalog.current_setting('tappa.admin_actor', true), '')::uuid;
    IF v_actor IS NULL OR NEW.created_by IS DISTINCT FROM v_actor THEN
        RAISE EXCEPTION 'a unit assignment written from the panel names the transaction''s verified actor as its writer'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION public.employee_unit_assignments_name_the_actor() FROM PUBLIC;

CREATE TRIGGER employee_unit_assignments_name_the_actor
    AFTER INSERT ON employee_unit_assignments
    FOR EACH ROW
    WHEN (NEW.source = 'panel')
    EXECUTE FUNCTION public.employee_unit_assignments_name_the_actor();

-- --- tappa_app (ADR 0028 §1's `arwd` rule) ----------------------------------------------------------
-- Production's default ACL hands a new table to tappa_app with four verbs: this one starts from nothing.
-- tappa_app reads every column and inserts a row by naming the employee, the unit, the Monday and the
-- writer; id, source and created_at are the database's (source's DEFAULT is 'panel'). No UPDATE, no DELETE.
REVOKE ALL ON employee_unit_assignments FROM tappa_app;
GRANT SELECT (id, tenant_id, employee_id, location_id, department_id, effective_from, source, created_by, created_at)
    ON employee_unit_assignments TO tappa_app;
GRANT INSERT (tenant_id, employee_id, location_id, department_id, effective_from, created_by)
    ON employee_unit_assignments TO tappa_app;

-- --- THE BACKFILL ------------------------------------------------------------------------------------
-- The migration role bypasses RLS. date_trunc('week', ...) of the local wall time is that week's Monday
-- 00:00 (ISO weeks start on Monday) -- calendar arithmetic on a zone-less timestamp, so a DST day changes
-- nothing; the zone is the business's, never UTC (2026-06-14T22:30Z is Monday the 15th in Malta). The NOT
-- EXISTS makes this exact statement safe to run again (deploy/README.md "M17-08": the rollout window).
INSERT INTO employee_unit_assignments (tenant_id, employee_id, location_id, department_id, effective_from, source)
SELECT e.tenant_id, e.id, e.location_id, e.department_id,
       date_trunc('week', e.created_at AT TIME ZONE t.timezone)::date,
       'backfill'
FROM employees AS e
JOIN tenants AS t ON t.id = e.tenant_id
WHERE e.location_id IS NOT NULL
  AND NOT EXISTS (SELECT 1 FROM employee_unit_assignments AS a
                   WHERE a.tenant_id = e.tenant_id AND a.employee_id = e.id);

-- --- the reach and the coverage, measured -------------------------------------------------------------
-- tappa_app may not update, delete, truncate, trigger or reference the table, nor write id, source or
-- created_at; PUBLIC and the product's other roles -- the resolver, the identity definer, the holding
-- definer, the feed writer -- reach nothing (named roles, not "every role but": 00122's reason). Then the
-- coverage query: an employee with a home venue and no row refuses the migration.
-- +goose StatementBegin
DO $$
DECLARE
    v_missing  bigint;
    v_assigned bigint;
    v_unitless bigint;
BEGIN
    IF pg_catalog.has_table_privilege('tappa_app', 'public.employee_unit_assignments', 'UPDATE')
       OR pg_catalog.has_any_column_privilege('tappa_app', 'public.employee_unit_assignments', 'UPDATE')
       OR pg_catalog.has_table_privilege('tappa_app', 'public.employee_unit_assignments', 'DELETE')
       OR pg_catalog.has_table_privilege('tappa_app', 'public.employee_unit_assignments', 'TRUNCATE')
       OR pg_catalog.has_table_privilege('tappa_app', 'public.employee_unit_assignments', 'TRIGGER')
       OR pg_catalog.has_any_column_privilege('tappa_app', 'public.employee_unit_assignments', 'REFERENCES')
       OR pg_catalog.has_column_privilege('tappa_app', 'public.employee_unit_assignments', 'id', 'INSERT')
       OR pg_catalog.has_column_privilege('tappa_app', 'public.employee_unit_assignments', 'source', 'INSERT')
       OR pg_catalog.has_column_privilege('tappa_app', 'public.employee_unit_assignments', 'created_at', 'INSERT')
       OR EXISTS (SELECT 1 FROM (VALUES ('SELECT'), ('INSERT'), ('UPDATE'), ('REFERENCES')) AS v(verb)
                   WHERE pg_catalog.has_any_column_privilege('public', 'public.employee_unit_assignments', v.verb))
       OR EXISTS (SELECT 1 FROM (VALUES ('DELETE'), ('TRUNCATE'), ('TRIGGER')) AS v(verb)
                   WHERE pg_catalog.has_table_privilege('public', 'public.employee_unit_assignments', v.verb))
       OR EXISTS (SELECT 1 FROM pg_catalog.pg_roles AS r
                   WHERE r.rolname IN ('tappa_resolver', 'tappa_identitydefiner', 'tappa_holdingdefiner', 'tappa_feedwriter')
                     AND (pg_catalog.has_any_column_privilege(r.oid, 'public.employee_unit_assignments'::pg_catalog.regclass, 'SELECT')
                          OR pg_catalog.has_any_column_privilege(r.oid, 'public.employee_unit_assignments'::pg_catalog.regclass, 'INSERT')
                          OR pg_catalog.has_any_column_privilege(r.oid, 'public.employee_unit_assignments'::pg_catalog.regclass, 'UPDATE')
                          OR pg_catalog.has_any_column_privilege(r.oid, 'public.employee_unit_assignments'::pg_catalog.regclass, 'REFERENCES')
                          OR pg_catalog.has_table_privilege(r.oid, 'public.employee_unit_assignments'::pg_catalog.regclass, 'DELETE')
                          OR pg_catalog.has_table_privilege(r.oid, 'public.employee_unit_assignments'::pg_catalog.regclass, 'TRUNCATE')
                          OR pg_catalog.has_table_privilege(r.oid, 'public.employee_unit_assignments'::pg_catalog.regclass, 'TRIGGER'))) THEN
        RAISE EXCEPTION 'migration 00127 (M17-08): tappa_app must not update, delete, truncate, trigger or reference employee_unit_assignments, or write its id, source or created_at; PUBLIC, tappa_resolver, tappa_identitydefiner, tappa_holdingdefiner and tappa_feedwriter may hold no privilege on it -- also through a role membership. Fix it by hand, then migrate again. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;

    SELECT count(*) INTO v_missing
      FROM public.employees AS e
     WHERE e.location_id IS NOT NULL
       AND NOT EXISTS (SELECT 1 FROM public.employee_unit_assignments AS a
                        WHERE a.tenant_id = e.tenant_id AND a.employee_id = e.id);
    IF v_missing <> 0 THEN
        RAISE EXCEPTION 'migration 00127 (M17-08): % employee(s) with a home venue have no unit assignment after the backfill. Nothing was changed.', v_missing
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;

    SELECT count(*) INTO v_assigned FROM public.employee_unit_assignments;
    SELECT count(*) INTO v_unitless FROM public.employees WHERE location_id IS NULL;
    RAISE NOTICE 'migration 00127 (M17-08): % starting unit row(s) written; % employee(s) without a home venue (API-managed, K-14) stay without a unit', v_assigned, v_unitless;
END
$$;
-- +goose StatementEnd

-- +goose Down
-- 🔴 A DOWN OVER A PANEL ROW REFUSES (the card: "geri doldurma dışında satır varken reddeder"): a panel row is
-- a manager's dated decision and nothing could write it back; a backfill row is this file's and its Up writes
-- it again. The DROP takes ACCESS EXCLUSIVE on the table and on every parent its keys name (measured: the
-- four composite keys' parents, and tenants') -- taken first, in one statement, with lock_timeout.
SET LOCAL lock_timeout = '1s';

LOCK TABLE public.employee_unit_assignments, public.employees, public.locations, public.departments,
           public.admin_users, public.tenants IN ACCESS EXCLUSIVE MODE;

-- Only a role that sees every row may judge "no panel row" (00082's guard): the table is FORCE RLS.
-- +goose StatementBegin
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_roles
                    WHERE rolname = current_user AND (rolsuper OR rolbypassrls)) THEN
        RAISE EXCEPTION 'migration 00127 Down: the running role is neither superuser nor BYPASSRLS; under FORCE ROW LEVEL SECURITY it would see no row of employee_unit_assignments and drop it unseen. Run the migrations as tappa_owner. Nothing was changed.'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
    IF EXISTS (SELECT 1 FROM public.employee_unit_assignments WHERE source <> 'backfill') THEN
        RAISE EXCEPTION 'migration 00127 Down: employee_unit_assignments holds a row written from the panel (a dated move or a hire); dropping it would lose it. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

DROP TABLE public.employee_unit_assignments;
DROP FUNCTION public.employee_unit_assignments_name_the_actor();
