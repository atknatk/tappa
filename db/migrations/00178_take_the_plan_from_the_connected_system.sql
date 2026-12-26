-- 00178 -- M17-44b (ADR 0052; ADR 0054 D5 (a); docs/plan/m17-ik.md M17-44b choices 4, 5, 6 and 14): the plan part of
-- RMS's shift plan write. A plan or log row now carries its source, and a business connected to its RMS takes its
-- slices from /v1 alone.
--
-- USER 2026-12-26: yes (S1 (a): RMS writes the plan through /v1; S3 yes: the panel's slice arm closes, its label arm
-- stays open).
--
-- NORMATIVE SOURCES: docs/plan/m17-ik.md M17-44b (choices 4, 5, 6, 14; Kabul 5, 6, 14); CLAUDE.md §4.3 (both tables
-- stay append-only), §4.5, §6 (the hot table rule: a file of its own, NOT VALID then VALIDATE, the column's default
-- added without a rewrite).
--
-- 1. A ROW'S SOURCE (choice 4, K-a (y); 00167's pattern). planned_shifts.source and shift_log.source ('panel' | 'api')
--    come with every row's writer: created_by is NULL exactly when the source is 'api'. The application has no
--    privilege on source but SELECT: its DEFAULT reads the /v1 runner's transaction-local marker
--    (tappa.admin_actor_source, whose one product writer is internal/apikey's Writes -- redline R5d), so a row the
--    runner writes is 'api' and every other row the application writes is 'panel'. The CHECK pairs the two: a marked
--    transaction cannot write a row that names an admin, an unmarked one cannot write a writer-less row. created_by's
--    NOT NULL moves into that CHECK. The column comes in with the constant 'panel' (no table rewrite: every row
--    today is the panel's) and its DEFAULT then moves to the marker.
--
-- 2. THE ACTOR BELT NARROWS TO THE PANEL ROWS (choice 4, O4 (b)). shift_plan_names_the_actor is 00142's body with one
--    arm added: on planned_shifts and shift_log a row whose source is not 'panel' returns before the actor rule. The
--    shift_templates arm is 00142's, byte for byte -- a template's save still names the transaction's actor.
--
-- 3. THE CLOSURE'S BELT (choice 5, O4 (c), (d)): a trigger function of its own, shift_plan_follows_the_connection,
--    on planned_shifts and shift_log, for the tappa_app session alone: a 'panel' plan row at a connected business is
--    refused, and an 'api' plan or log row at a business that is not connected is refused. The panel's log rows pass
--    at a connected business (the label arm). The refusals name the trigger's function as their constraint, so the
--    Go side maps them by name.
--
-- GOOSE ORDER (named risk): 00176 (M17-47) and 00177 (this card's scope part) are reserved below this number and are
-- not in this branch yet. goose runs without -allow-missing, so a database that applies this file before those two
-- cannot take them afterwards. CI builds a fresh database on every run; no local or shared dev database takes this
-- file before 00176 and 00177 are in the chain.
--
-- LOCKS. Both tables are taken first, in one statement, behind lock_timeout (D3), and held to the commit. The CHECKs
-- are added NOT VALID and validated after (00167's shape): every row today is 'panel' with a writer, so the scans find
-- nothing, but the ACCESS EXCLUSIVE lock is held while they read both tables whole -- every replace-day and every plan
-- read waits for them. No threshold is measured for planned_shifts or shift_log (00174's header says the same); count
-- both in production before the deploy.

-- +goose Up
SET LOCAL lock_timeout = '1s';

LOCK TABLE public.planned_shifts, public.shift_log IN ACCESS EXCLUSIVE MODE;

-- 00126's rule for every reader of a marker -- source's DEFAULT reads tappa.admin_actor_source: no role or database
-- default may name either marker, or every session would carry a standing one.
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_catalog.pg_db_role_setting AS s, pg_catalog.unnest(s.setconfig) AS c(kv)
                WHERE pg_catalog.lower(pg_catalog.split_part(c.kv, '=', 1)) IN ('tappa.admin_actor', 'tappa.admin_actor_source')) THEN
        RAISE EXCEPTION 'migration 00178 (M17-44b): a role or database default names an actor marker; every session would carry a standing one and a plan row''s source would read it. Reset it, then migrate again. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

-- THE STATE THIS FILE REPLACES (00167's way): the actor belt as 00142 left it, by digest (md5(prosrc)). A migration in
-- between that changed it would be silently undone; the Down gives 00142's body back verbatim.
-- +goose StatementBegin
DO $$
BEGIN
    IF (SELECT pg_catalog.md5(p.prosrc) FROM pg_catalog.pg_proc p
         WHERE p.oid = pg_catalog.to_regprocedure('public.shift_plan_names_the_actor()'))
         IS DISTINCT FROM '93da5760e4205a067e3d85a5fa0acc6e' THEN
        RAISE EXCEPTION 'migration 00178 (M17-44b) replaces shift_plan_names_the_actor whole with the body migration 00142 left plus one arm, and the live body is not that -- a migration in between changed it, and this file would silently undo that; rebase this file onto it. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

-- --- 1. the rows' source ---------------------------------------------------------------------------------------
ALTER TABLE public.planned_shifts ADD COLUMN source text NOT NULL DEFAULT 'panel';
ALTER TABLE public.shift_log ADD COLUMN source text NOT NULL DEFAULT 'panel';

ALTER TABLE public.planned_shifts
    ALTER COLUMN source SET DEFAULT CASE WHEN pg_catalog.current_setting('tappa.admin_actor_source', true) = 'api' THEN 'api' ELSE 'panel' END;
ALTER TABLE public.shift_log
    ALTER COLUMN source SET DEFAULT CASE WHEN pg_catalog.current_setting('tappa.admin_actor_source', true) = 'api' THEN 'api' ELSE 'panel' END;

ALTER TABLE public.planned_shifts
    ADD CONSTRAINT planned_shifts_source_known CHECK (source IN ('panel', 'api')) NOT VALID,
    ADD CONSTRAINT planned_shifts_panel_rows_name_a_writer CHECK ((source = 'panel') = (created_by IS NOT NULL)) NOT VALID;
ALTER TABLE public.shift_log
    ADD CONSTRAINT shift_log_source_known CHECK (source IN ('panel', 'api')) NOT VALID,
    ADD CONSTRAINT shift_log_panel_rows_name_a_writer CHECK ((source = 'panel') = (created_by IS NOT NULL)) NOT VALID;
ALTER TABLE public.planned_shifts VALIDATE CONSTRAINT planned_shifts_source_known;
ALTER TABLE public.planned_shifts VALIDATE CONSTRAINT planned_shifts_panel_rows_name_a_writer;
ALTER TABLE public.shift_log VALIDATE CONSTRAINT shift_log_source_known;
ALTER TABLE public.shift_log VALIDATE CONSTRAINT shift_log_panel_rows_name_a_writer;

-- The CHECK now says when a writer is named; the column's own NOT NULL would refuse the 'api' row.
ALTER TABLE public.planned_shifts ALTER COLUMN created_by DROP NOT NULL;
ALTER TABLE public.shift_log ALTER COLUMN created_by DROP NOT NULL;

-- SELECT alone: no INSERT or UPDATE on source -- every path writes the DEFAULT (O4 (a)).
GRANT SELECT (source) ON public.planned_shifts TO tappa_app;
GRANT SELECT (source) ON public.shift_log TO tappa_app;

-- --- 2. the actor belt, narrowed to the panel rows ------------------------------------------------------------
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION public.shift_plan_names_the_actor()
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
    -- 00178 (M17-44b): the actor rule is the panel rows' alone. A plan or log row the /v1 runner wrote is 'api' and
    -- names no writer (the source CHECK pairs them); shift_templates has no source and its arm is 00142's.
    IF TG_RELID <> 'public.shift_templates'::pg_catalog.regclass THEN
        IF NEW.source <> 'panel' THEN
            RETURN NULL;
        END IF;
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

-- --- 3. the closure's belt ----------------------------------------------------------------------------------
-- +goose StatementBegin
CREATE FUNCTION public.shift_plan_follows_the_connection()
    RETURNS trigger
    LANGUAGE plpgsql
    SECURITY INVOKER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_connected boolean;
BEGIN
    IF TG_WHEN <> 'AFTER' OR TG_LEVEL <> 'ROW' OR TG_OP <> 'INSERT'
       OR TG_RELID NOT IN ('public.planned_shifts'::pg_catalog.regclass, 'public.shift_log'::pg_catalog.regclass) THEN
        RAISE EXCEPTION 'shift_plan_follows_the_connection: bound to a table or an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF current_user <> 'tappa_app' THEN
        RETURN NULL;
    END IF;
    -- The business's mark, read as the writer (the writers hold it FOR SHARE since their first statements, so this is
    -- the value they read). No row in this context refuses: fail closed, never "not connected".
    SELECT t.rms_connected_at IS NOT NULL INTO v_connected
      FROM public.tenants AS t
     WHERE t.id = NEW.tenant_id;
    IF v_connected IS NULL THEN
        RAISE EXCEPTION 'a shift plan write cannot read its business''s connection'
            USING ERRCODE = 'insufficient_privilege', CONSTRAINT = 'shift_plan_follows_the_connection';
    END IF;
    IF NEW.source = 'api' AND NOT v_connected THEN
        RAISE EXCEPTION 'a shift plan row from the API needs a business with a connected system'
            USING ERRCODE = 'insufficient_privilege', CONSTRAINT = 'shift_plan_follows_the_connection';
    END IF;
    -- The panel's slices close at a connected business; its log rows do not (the label arm removes slices with the
    -- same 'removed' children -- no database fact tells the two apart, so the slice arm's emptying is Go's alone).
    IF TG_RELID = 'public.planned_shifts'::pg_catalog.regclass AND NEW.source = 'panel' AND v_connected THEN
        RAISE EXCEPTION 'a business with a connected system takes its shift plan from it'
            USING ERRCODE = 'insufficient_privilege', CONSTRAINT = 'shift_plan_follows_the_connection';
    END IF;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION public.shift_plan_follows_the_connection() FROM PUBLIC;

CREATE TRIGGER planned_shifts_follow_the_connection
    AFTER INSERT ON public.planned_shifts
    FOR EACH ROW EXECUTE FUNCTION public.shift_plan_follows_the_connection();
CREATE TRIGGER shift_log_follows_the_connection
    AFTER INSERT ON public.shift_log
    FOR EACH ROW EXECUTE FUNCTION public.shift_plan_follows_the_connection();

-- +goose Down
-- A DOWN THAT WOULD PUT created_by's NOT NULL BACK UNDER AN 'api' ROW REFUSES (the card's choice 14): while a plan or a
-- log row is 'api', this Down stops and changes nothing. The runner is judged first, then the tables are LOCKED BEFORE
-- THEY ARE LOOKED AT, in the Up's order. Only a role that sees every row may judge "no such row": both tables are
-- FORCE RLS. goose runs this Down before 00177's.
--
-- The closure's belt goes, the actor belt comes back as 00142's body, byte for byte, and the columns, the CHECKs and
-- the grant go with it.
SET LOCAL lock_timeout = '1s';

-- +goose StatementBegin
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_roles
                    WHERE rolname = current_user AND (rolsuper OR rolbypassrls)) THEN
        RAISE EXCEPTION 'migration 00178 Down: the running role is neither superuser nor BYPASSRLS; under FORCE ROW LEVEL SECURITY it would see no row and drop the source unseen. Run the migrations as tappa_owner. Nothing was changed.'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
END
$$;
-- +goose StatementEnd

LOCK TABLE public.planned_shifts, public.shift_log IN ACCESS EXCLUSIVE MODE;

-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM public.planned_shifts WHERE source = 'api')
       OR EXISTS (SELECT 1 FROM public.shift_log WHERE source = 'api') THEN
        RAISE EXCEPTION 'migration 00178 Down: a plan or a log row came from the API and names no writer; created_by cannot be NOT NULL again under it. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

DROP TRIGGER shift_log_follows_the_connection ON public.shift_log;
DROP TRIGGER planned_shifts_follow_the_connection ON public.planned_shifts;
DROP FUNCTION public.shift_plan_follows_the_connection();

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION public.shift_plan_names_the_actor()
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

REVOKE SELECT (source) ON public.shift_log FROM tappa_app;
REVOKE SELECT (source) ON public.planned_shifts FROM tappa_app;

ALTER TABLE public.shift_log ALTER COLUMN created_by SET NOT NULL;
ALTER TABLE public.planned_shifts ALTER COLUMN created_by SET NOT NULL;

ALTER TABLE public.shift_log
    DROP CONSTRAINT shift_log_panel_rows_name_a_writer,
    DROP CONSTRAINT shift_log_source_known,
    DROP COLUMN source;
ALTER TABLE public.planned_shifts
    DROP CONSTRAINT planned_shifts_panel_rows_name_a_writer,
    DROP CONSTRAINT planned_shifts_source_known,
    DROP COLUMN source;
