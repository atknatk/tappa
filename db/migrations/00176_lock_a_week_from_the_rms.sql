-- 00176 -- M17-47 (ADR 0054 D6; ADR 0047 §8.2; docs/plan/m17-ik.md M17-47): the connected system (the business's RMS)
-- locks and unlocks a location's weeks through /v1, and the OAuth scope weeks:write joins the closed set.
--
-- NORMATIVE SOURCES: docs/plan/m17-ik.md M17-47 (choices 5, 6, 7 (y), 9, 14; Kabul 4, 6, 13); the coordinator's
-- decisions K-a, K-b (2026-12-25) and 10 (ii) (a new route gets a new scope); the USER's answers U6, U10, U12
-- (2026-12-26: yes); CLAUDE.md §4.5, §6 (NOT VALID then VALIDATE; lock_timeout).
--
-- 1. THE SCOPE. weeks:write is appended to the set's six SQL places: the four CHECKs (oauth_clients_allowed_scopes_shape,
--    oauth_grants_scopes_shape, oauth_codes_scopes_shape, oauth_tokens_scopes_shape) and the subset test of
--    op_register_oauth_client and op_set_oauth_client_scopes. No grant, code or token is written. Its consent sentence
--    is the card's choice 14 (USER 2026-12-26: yes); internal/oauth carries it.
--    THE CHAIN (the coordinator's numbering, 2026-12-25): 00173, 00175 and this file rewrite the same six places in
--    turn; this file starts from 00175's bodies and CHECKs and its Down gives them back byte for byte. M17-44b's 00177
--    starts from this file's.
--
-- 2. A LOCK'S SOURCE (choice 7 (y)). work_week_locks.source ('panel' | 'api') joins the event; actor_id is NULL exactly
--    when the source is 'api'. The application has no privilege to write source: its DEFAULT reads the /v1 runner's
--    transaction-local marker (tappa.admin_actor_source, whose one product writer is internal/apikey's Writes --
--    redline R5d), 00167's pattern. So an event written inside a /v1 write is 'api' and every other one 'panel'; a
--    marked transaction cannot name a panel actor, an unmarked one cannot write an actor-less row
--    (work_week_locks_panel_names_an_actor).
--
-- 3. THE BELT'S TWO ARMS (choices 5, 6, 7; K-a). work_week_locks_belt is 00161's body with the connected system's arm
--    beside the panel's. Both run for tappa_app alone, as 00161's actor checks did:
--    - the 'api' arm: the transaction names no panel actor (the actor marker is empty), the business is connected
--      (tenants.rms_connected_at), and an unlock never takes back a lock made in the panel;
--    - the 'panel' arm: 00161's verified actor and head office rule, unchanged, then two refusals for a connected
--      business: no panel lock, and no panel unlock of a lock that came from the connected system. Once the operator
--      has taken the connection away the panel unlocks every lock -- the escape route.
--    The unit pair's check is 00161's and runs for every role. The newest event is read as ReadUnitWeekEvent reads it.
--
-- LOCKS. The four OAuth tables and work_week_locks are taken first, in one statement, behind lock_timeout. Every
-- panel write that holds a unit-week reads work_week_locks, so it waits for this file. The Down takes the same five
-- tables.

-- +goose Up
SET LOCAL lock_timeout = '1s';

LOCK TABLE public.oauth_clients, public.oauth_grants, public.oauth_codes, public.oauth_tokens, public.work_week_locks
    IN ACCESS EXCLUSIVE MODE;

-- 00126's rule for every reader of a marker -- here source's DEFAULT reads tappa.admin_actor_source and the belt reads
-- the actor marker: no role or database default may name either, or every session would carry a standing one.
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_catalog.pg_db_role_setting AS s, pg_catalog.unnest(s.setconfig) AS c(kv)
                WHERE pg_catalog.lower(pg_catalog.split_part(c.kv, '=', 1)) IN ('tappa.admin_actor', 'tappa.admin_actor_source')) THEN
        RAISE EXCEPTION 'migration 00176 (M17-47): a role or database default names an actor marker; every session would carry a standing one and a week lock''s source would read it. Reset it, then migrate again. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

-- THE STATE THIS FILE REPLACES (00175's way): the four CHECKs and the three bodies are replaced whole, so each must still
-- be the one before -- 00175's CHECKs and op_* bodies, 00161's belt. The CHECKs are compared in pg_get_constraintdef's
-- form against a scratch twin carrying 00175's four expressions, copied verbatim; the bodies by digest (md5(prosrc)).
-- The scratch table is dropped right after the check (ON COMMIT DROP is the belt; the explicit DROP keeps sqlc from
-- generating a model of it); the DROP is unqualified because sqlc cannot resolve pg_temp.
CREATE TEMP TABLE m00176_expected_scope_checks (
    allowed_scopes text[],
    scopes         text[],
    CONSTRAINT m00176_clients CHECK (
        array_ndims(allowed_scopes) = 1 AND cardinality(allowed_scopes) > 0
        AND array_position(allowed_scopes, NULL) IS NULL
        AND allowed_scopes <@ '{timesheets:read,employees:read,employees:write,locations:write,punches:read,employment:read,employment:write,manual-records:read,shifts:read,leave:read}'::text[]),
    CONSTRAINT m00176_grants_and_codes CHECK (
        array_ndims(scopes) = 1 AND cardinality(scopes) > 0
        AND array_position(scopes, NULL) IS NULL
        AND scopes <@ '{timesheets:read,employees:read,employees:write,locations:write,punches:read,employment:read,employment:write,manual-records:read,shifts:read,leave:read}'::text[]),
    CONSTRAINT m00176_tokens CHECK (
        scopes IS NULL
        OR (array_ndims(scopes) = 1 AND cardinality(scopes) > 0
            AND array_position(scopes, NULL) IS NULL
            AND scopes <@ '{timesheets:read,employees:read,employees:write,locations:write,punches:read,employment:read,employment:write,manual-records:read,shifts:read,leave:read}'::text[]))
) ON COMMIT DROP;

-- +goose StatementBegin
DO $$
BEGIN
    IF (SELECT pg_catalog.replace(pg_catalog.pg_get_constraintdef(c.oid), ' NOT VALID', '')
          FROM pg_catalog.pg_constraint c
         WHERE c.conrelid = 'public.oauth_clients'::pg_catalog.regclass AND c.conname = 'oauth_clients_allowed_scopes_shape')
         IS DISTINCT FROM
       (SELECT pg_catalog.pg_get_constraintdef(x.oid)
          FROM pg_catalog.pg_constraint x
         WHERE x.conrelid = 'pg_temp.m00176_expected_scope_checks'::pg_catalog.regclass AND x.conname = 'm00176_clients')
       OR (SELECT pg_catalog.replace(pg_catalog.pg_get_constraintdef(c.oid), ' NOT VALID', '')
          FROM pg_catalog.pg_constraint c
         WHERE c.conrelid = 'public.oauth_grants'::pg_catalog.regclass AND c.conname = 'oauth_grants_scopes_shape')
         IS DISTINCT FROM
       (SELECT pg_catalog.pg_get_constraintdef(x.oid)
          FROM pg_catalog.pg_constraint x
         WHERE x.conrelid = 'pg_temp.m00176_expected_scope_checks'::pg_catalog.regclass AND x.conname = 'm00176_grants_and_codes')
       OR (SELECT pg_catalog.replace(pg_catalog.pg_get_constraintdef(c.oid), ' NOT VALID', '')
          FROM pg_catalog.pg_constraint c
         WHERE c.conrelid = 'public.oauth_codes'::pg_catalog.regclass AND c.conname = 'oauth_codes_scopes_shape')
         IS DISTINCT FROM
       (SELECT pg_catalog.pg_get_constraintdef(x.oid)
          FROM pg_catalog.pg_constraint x
         WHERE x.conrelid = 'pg_temp.m00176_expected_scope_checks'::pg_catalog.regclass AND x.conname = 'm00176_grants_and_codes')
       OR (SELECT pg_catalog.replace(pg_catalog.pg_get_constraintdef(c.oid), ' NOT VALID', '')
          FROM pg_catalog.pg_constraint c
         WHERE c.conrelid = 'public.oauth_tokens'::pg_catalog.regclass AND c.conname = 'oauth_tokens_scopes_shape')
         IS DISTINCT FROM
       (SELECT pg_catalog.pg_get_constraintdef(x.oid)
          FROM pg_catalog.pg_constraint x
         WHERE x.conrelid = 'pg_temp.m00176_expected_scope_checks'::pg_catalog.regclass AND x.conname = 'm00176_tokens') THEN
        RAISE EXCEPTION 'migration 00176 (M17-47) widens the four scope CHECKs as migration 00175 left them, and a constraint is not in that state -- a migration in between changed it, and this file would silently undo that; rebase this file onto it. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF (SELECT pg_catalog.md5(p.prosrc) FROM pg_catalog.pg_proc p
            WHERE p.oid = pg_catalog.to_regprocedure('public.op_register_oauth_client(text, text, text[], text[], text, text)'))
         IS DISTINCT FROM '0a7d837e70c17b87f7745e9c675fb789'
       OR (SELECT pg_catalog.md5(p.prosrc) FROM pg_catalog.pg_proc p
            WHERE p.oid = pg_catalog.to_regprocedure('public.op_set_oauth_client_scopes(text, uuid, text[])'))
         IS DISTINCT FROM 'c5f0e5bfe7c9ef221023eee362d1c1a4' THEN
        RAISE EXCEPTION 'migration 00176 (M17-47) replaces op_register_oauth_client and op_set_oauth_client_scopes whole with the bodies migration 00175 left plus weeks:write, and a live body is not that -- a migration in between changed it, and this file would silently undo that; rebase this file onto it. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF (SELECT pg_catalog.md5(p.prosrc) FROM pg_catalog.pg_proc p
            WHERE p.oid = pg_catalog.to_regprocedure('public.work_week_locks_belt()'))
         IS DISTINCT FROM '6f27c284f62fabdfb7d118199778dbd3' THEN
        RAISE EXCEPTION 'migration 00176 (M17-47) replaces work_week_locks_belt whole with the body migration 00161 left plus the connected system''s arm, and the live body is not that -- a migration in between changed it, and this file would silently undo that; rebase this file onto it. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd
DROP TABLE m00176_expected_scope_checks;

-- --- 1. the scope ------------------------------------------------------------------------------------------------
ALTER TABLE public.oauth_clients
    DROP CONSTRAINT oauth_clients_allowed_scopes_shape,
    ADD CONSTRAINT oauth_clients_allowed_scopes_shape CHECK (
        array_ndims(allowed_scopes) = 1 AND cardinality(allowed_scopes) > 0
        AND array_position(allowed_scopes, NULL) IS NULL
        AND allowed_scopes <@ '{timesheets:read,employees:read,employees:write,locations:write,punches:read,employment:read,employment:write,manual-records:read,shifts:read,leave:read,weeks:write}'::text[]) NOT VALID;
ALTER TABLE public.oauth_grants
    DROP CONSTRAINT oauth_grants_scopes_shape,
    ADD CONSTRAINT oauth_grants_scopes_shape CHECK (
        array_ndims(scopes) = 1 AND cardinality(scopes) > 0
        AND array_position(scopes, NULL) IS NULL
        AND scopes <@ '{timesheets:read,employees:read,employees:write,locations:write,punches:read,employment:read,employment:write,manual-records:read,shifts:read,leave:read,weeks:write}'::text[]) NOT VALID;
ALTER TABLE public.oauth_codes
    DROP CONSTRAINT oauth_codes_scopes_shape,
    ADD CONSTRAINT oauth_codes_scopes_shape CHECK (
        array_ndims(scopes) = 1 AND cardinality(scopes) > 0
        AND array_position(scopes, NULL) IS NULL
        AND scopes <@ '{timesheets:read,employees:read,employees:write,locations:write,punches:read,employment:read,employment:write,manual-records:read,shifts:read,leave:read,weeks:write}'::text[]) NOT VALID;
ALTER TABLE public.oauth_tokens
    DROP CONSTRAINT oauth_tokens_scopes_shape,
    ADD CONSTRAINT oauth_tokens_scopes_shape CHECK (
        scopes IS NULL
        OR (array_ndims(scopes) = 1 AND cardinality(scopes) > 0
            AND array_position(scopes, NULL) IS NULL
            AND scopes <@ '{timesheets:read,employees:read,employees:write,locations:write,punches:read,employment:read,employment:write,manual-records:read,shifts:read,leave:read,weeks:write}'::text[])) NOT VALID;
ALTER TABLE public.oauth_clients VALIDATE CONSTRAINT oauth_clients_allowed_scopes_shape;
ALTER TABLE public.oauth_grants VALIDATE CONSTRAINT oauth_grants_scopes_shape;
ALTER TABLE public.oauth_codes VALIDATE CONSTRAINT oauth_codes_scopes_shape;
ALTER TABLE public.oauth_tokens VALIDATE CONSTRAINT oauth_tokens_scopes_shape;

-- 00175's body, weeks:write appended.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION public.op_register_oauth_client(p_session text, p_name text, p_redirect_uris text[],
                                                p_scopes text[], p_secret_hash text, p_secret_hint text)
    RETURNS uuid
    LANGUAGE plpgsql
    VOLATILE
    SECURITY DEFINER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_session    uuid;
    v_admin      uuid;
    v_client     uuid;
    v_scopes     text[];
    v_constraint text;
    v_state      text;
BEGIN
    SELECT t.session_id, t.admin_id
      INTO v_session, v_admin
      FROM public.op_touch_session(p_session) AS t;

    IF coalesce(p_name IS NULL OR p_name <> btrim(p_name) OR char_length(p_name) NOT BETWEEN 1 AND 64
                OR p_name ~ '[\u0001-\u001F\u007F-\u009F\u2028\u2029\u202A-\u202E\u2066-\u2069]'
                OR (p_redirect_uris IS NULL OR array_ndims(p_redirect_uris) IS DISTINCT FROM 1
                 OR array_lower(p_redirect_uris, 1) IS DISTINCT FROM 1
                 OR cardinality(p_redirect_uris) NOT BETWEEN 1 AND 5
                 OR EXISTS (SELECT 1 FROM unnest(p_redirect_uris) AS u(v)
                             WHERE u.v IS NULL OR octet_length(u.v) > 512
                                OR u.v !~ '^(https://([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]([a-z0-9-]{0,61}[a-z0-9])?(:443)?|http://(localhost|127\.0\.0\.1):[1-9][0-9]{0,4})/[A-Za-z0-9._~!$&()*+,;=:%/-]*$')
                 OR (SELECT count(DISTINCT u.v) FROM unnest(p_redirect_uris) AS u(v)) <> cardinality(p_redirect_uris))
                OR p_scopes IS NULL OR array_ndims(p_scopes) IS DISTINCT FROM 1 OR cardinality(p_scopes) = 0
                OR array_position(p_scopes, NULL) IS NOT NULL
                OR NOT (p_scopes <@ ARRAY['timesheets:read', 'employees:read', 'employees:write', 'locations:write',
                                          'punches:read', 'employment:read', 'employment:write',
                                          'manual-records:read', 'shifts:read', 'leave:read',
                                          'weeks:write'])
                OR p_secret_hash IS NULL OR p_secret_hash !~ '^[0-9a-f]{64}$'
                OR p_secret_hint IS NULL OR p_secret_hint !~ '^tt_cs_(live|test)_[A-Za-z0-9_-]{4}$', true) THEN
        RAISE EXCEPTION 'op_register_oauth_client: change refused'
            USING ERRCODE = 'invalid_parameter_value';
    END IF;
    v_scopes := (SELECT array_agg(DISTINCT s.v ORDER BY s.v) FROM unnest(p_scopes) AS s(v));

    BEGIN
        INSERT INTO public.oauth_clients (name, redirect_uris, allowed_scopes, secret_hash, secret_hint, created_by)
        VALUES (p_name, p_redirect_uris, v_scopes, p_secret_hash, p_secret_hint, v_admin)
        RETURNING id INTO v_client;

        INSERT INTO public.operator_audit_log (kind, session_id, actor_admin_id, detail)
        VALUES ('oauth_client_registered', v_session, v_admin, jsonb_build_object('client_id', v_client));
    EXCEPTION
        WHEN integrity_constraint_violation THEN
            GET STACKED DIAGNOSTICS v_constraint = CONSTRAINT_NAME,
                                    v_state      = RETURNED_SQLSTATE;
            RAISE LOG 'op_register_oauth_client: a write failed constraint "%" (SQLSTATE %); refused',
                v_constraint, v_state;
            RAISE EXCEPTION 'op_register_oauth_client: change refused'
                USING ERRCODE = 'invalid_parameter_value';
    END;

    RETURN v_client;
END;
$$;
-- +goose StatementEnd
ALTER FUNCTION public.op_register_oauth_client(text, text, text[], text[], text, text) OWNER TO tappa_opdefiner;
REVOKE ALL ON FUNCTION public.op_register_oauth_client(text, text, text[], text[], text, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION public.op_register_oauth_client(text, text, text[], text[], text, text) TO tappa_operator;

-- 00175's body, weeks:write appended (the same eleven words as op_register_oauth_client and the CHECKs).
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION public.op_set_oauth_client_scopes(p_session text, p_client_id uuid, p_scopes text[])
    RETURNS void
    LANGUAGE plpgsql
    VOLATILE
    SECURITY DEFINER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_session    uuid;
    v_admin      uuid;
    v_before     text[];
    v_after      text[];
    v_constraint text;
    v_state      text;
BEGIN
    SELECT t.session_id, t.admin_id
      INTO v_session, v_admin
      FROM public.op_touch_session(p_session) AS t;

    IF coalesce(p_client_id IS NULL
                OR p_scopes IS NULL OR array_ndims(p_scopes) IS DISTINCT FROM 1 OR cardinality(p_scopes) = 0
                OR array_position(p_scopes, NULL) IS NOT NULL
                OR NOT (p_scopes <@ ARRAY['timesheets:read', 'employees:read', 'employees:write', 'locations:write',
                                          'punches:read', 'employment:read', 'employment:write',
                                          'manual-records:read', 'shifts:read', 'leave:read',
                                          'weeks:write']), true) THEN
        RAISE EXCEPTION 'op_set_oauth_client_scopes: change refused'
            USING ERRCODE = 'invalid_parameter_value';
    END IF;
    v_after := (SELECT array_agg(DISTINCT s.v ORDER BY s.v) FROM unnest(p_scopes) AS s(v));

    BEGIN
        SELECT c.allowed_scopes INTO v_before
          FROM public.oauth_clients AS c
         WHERE c.id = p_client_id AND c.disabled_at IS NULL
           FOR UPDATE;

        UPDATE public.oauth_clients AS c
           SET allowed_scopes = v_after
         WHERE c.id = p_client_id AND c.disabled_at IS NULL;

        INSERT INTO public.operator_audit_log (kind, session_id, actor_admin_id, detail)
        VALUES ('oauth_client_scopes_changed', v_session, v_admin,
                jsonb_build_object('client_id', p_client_id, 'before', pg_catalog.to_jsonb(v_before),
                                   'after', pg_catalog.to_jsonb(v_after)));
    EXCEPTION
        WHEN integrity_constraint_violation THEN
            GET STACKED DIAGNOSTICS v_constraint = CONSTRAINT_NAME,
                                    v_state      = RETURNED_SQLSTATE;
            RAISE LOG 'op_set_oauth_client_scopes: a write failed constraint "%" (SQLSTATE %); refused',
                v_constraint, v_state;
            RAISE EXCEPTION 'op_set_oauth_client_scopes: change refused'
                USING ERRCODE = 'invalid_parameter_value';
    END;
END;
$$;
-- +goose StatementEnd
ALTER FUNCTION public.op_set_oauth_client_scopes(text, uuid, text[]) OWNER TO tappa_opdefiner;
REVOKE ALL ON FUNCTION public.op_set_oauth_client_scopes(text, uuid, text[]) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION public.op_set_oauth_client_scopes(text, uuid, text[]) TO tappa_operator;

-- --- 2. the lock's source (choice 7 (y)) --------------------------------------------------------------------------
-- Added with a constant default first (every row today is the panel's; no rewrite), then the default moves to the
-- marker. The two CHECKs are added NOT VALID and validated: every row today names its actor.
ALTER TABLE public.work_week_locks ADD COLUMN source text NOT NULL DEFAULT 'panel';
ALTER TABLE public.work_week_locks
    ALTER COLUMN source SET DEFAULT CASE WHEN pg_catalog.current_setting('tappa.admin_actor_source', true) = 'api'
                                         THEN 'api' ELSE 'panel' END;
ALTER TABLE public.work_week_locks
    ADD CONSTRAINT work_week_locks_source_known CHECK (source IN ('panel', 'api')) NOT VALID,
    ADD CONSTRAINT work_week_locks_panel_names_an_actor CHECK ((source = 'panel') = (actor_id IS NOT NULL)) NOT VALID;
ALTER TABLE public.work_week_locks VALIDATE CONSTRAINT work_week_locks_source_known;
ALTER TABLE public.work_week_locks VALIDATE CONSTRAINT work_week_locks_panel_names_an_actor;
ALTER TABLE public.work_week_locks ALTER COLUMN actor_id DROP NOT NULL;
-- tappa_app reads source and never writes it: INSERT stays 00161's six columns.
GRANT SELECT (source) ON public.work_week_locks TO tappa_app;

-- --- 3. the belt's two arms (choices 5, 6, 7) ----------------------------------------------------------------------
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION public.work_week_locks_belt()
    RETURNS trigger
    LANGUAGE plpgsql
    SECURITY INVOKER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_actor     uuid;
    v_connected boolean;
    v_newest    text;
BEGIN
    IF TG_WHEN <> 'BEFORE' OR TG_LEVEL <> 'ROW' OR TG_OP <> 'INSERT'
       OR TG_RELID <> 'public.work_week_locks'::pg_catalog.regclass THEN
        RAISE EXCEPTION 'work_week_locks_belt: bound to a table or an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF current_user = 'tappa_app' THEN
        v_actor := NULLIF(pg_catalog.current_setting('tappa.admin_actor', true), '')::uuid;
        -- M17-47 (choices 5, 6, 7): the business's connection, and the unit-week's newest event as ReadUnitWeekEvent
        -- reads it -- the source of a lock; NULL when the newest is an unlock or there is none.
        SELECT t.rms_connected_at IS NOT NULL INTO v_connected
          FROM public.tenants AS t
         WHERE t.id = NEW.tenant_id;
        SELECT CASE WHEN l.action = 'lock' THEN l.source END INTO v_newest
          FROM public.work_week_locks AS l
         WHERE l.tenant_id = NEW.tenant_id AND l.location_id = NEW.location_id
           AND l.department_id IS NOT DISTINCT FROM NEW.department_id AND l.week_start = NEW.week_start
         ORDER BY l.created_at DESC, l.id DESC
         LIMIT 1;
        IF NEW.source = 'api' THEN
            -- The connected system's arm. /v1's runner marks the transaction and calls no Actor.Mark, so the event
            -- names no panel actor; only a connected business takes one; it never unlocks a lock made in Taptime.
            IF v_actor IS NOT NULL OR NEW.actor_id IS NOT NULL THEN
                RAISE EXCEPTION 'a week lock from the connected system names no panel actor'
                    USING ERRCODE = 'insufficient_privilege', CONSTRAINT = 'work_week_lock_api_names_no_actor';
            END IF;
            IF NOT coalesce(v_connected, false) THEN
                RAISE EXCEPTION 'a week lock from the connected system is a connected business''s'
                    USING ERRCODE = 'insufficient_privilege', CONSTRAINT = 'work_week_lock_api_needs_the_connection';
            END IF;
            IF NEW.action = 'unlock' AND v_newest = 'panel' THEN
                RAISE EXCEPTION 'a week lock is unlocked from where it was made'
                    USING ERRCODE = 'insufficient_privilege', CONSTRAINT = 'work_week_lock_unlocks_its_own_source';
            END IF;
        ELSE
            -- The panel's arm: 00161's actor and head office rule, then the connection's two refusals.
            IF v_actor IS NULL OR NEW.actor_id IS DISTINCT FROM v_actor THEN
                RAISE EXCEPTION 'a week lock names the transaction''s verified actor'
                    USING ERRCODE = 'insufficient_privilege', CONSTRAINT = 'work_week_lock_names_its_actor';
            END IF;
            -- Locking and unlocking are head office's (ActWeekLock; M17-31 security LOW 2, 00134's
            -- claim_approval_needs_head_office pattern): the actor is an ACTIVE owner or an ACTIVE manager in 'all' mode
            -- of the event's business. A branch manager's event, a disabled login's and another business's are refused.
            IF NOT EXISTS (
                   SELECT 1 FROM public.admin_users AS a
                    WHERE a.id = v_actor AND a.tenant_id = NEW.tenant_id AND a.status = 'active'
                      AND (a.role = 'owner' OR (a.role = 'manager' AND a.scope_mode = 'all'))) THEN
                RAISE EXCEPTION 'a week lock is head office''s: an active owner or an active manager of the whole business'
                    USING ERRCODE = 'insufficient_privilege', CONSTRAINT = 'work_week_lock_needs_head_office';
            END IF;
            -- A connected business's week is locked by its connected system (choice 6), and that lock is unlocked
            -- there; once the connection is gone the panel unlocks every lock (the escape route, choice 5).
            IF coalesce(v_connected, false) AND NEW.action = 'lock' THEN
                RAISE EXCEPTION 'a connected business''s week is locked by its connected system'
                    USING ERRCODE = 'insufficient_privilege', CONSTRAINT = 'work_week_lock_follows_the_connection';
            END IF;
            IF coalesce(v_connected, false) AND NEW.action = 'unlock' AND v_newest = 'api' THEN
                RAISE EXCEPTION 'a week lock is unlocked from where it was made'
                    USING ERRCODE = 'insufficient_privilege', CONSTRAINT = 'work_week_lock_unlocks_its_own_source';
            END IF;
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

-- +goose Down
-- A DOWN THAT WOULD NARROW UNDER A ROW REFUSES (00175's rule): while an app, a grant, a code or a token carries
-- weeks:write, or a week lock came from the connected system (actor_id NULL: NOT NULL could not come back over it),
-- this Down stops and changes nothing. The runner is judged first, then the tables are LOCKED BEFORE THEY ARE LOOKED
-- AT, in the Up's order. The belt comes back by 00161's body, the functions by 00175's, byte for byte, and the CHECKs
-- by 00175's texts, VALID as they were.
SET LOCAL lock_timeout = '1s';

-- +goose StatementBegin
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_roles
                    WHERE rolname = current_user AND (rolsuper OR rolbypassrls)) THEN
        RAISE EXCEPTION 'migration 00176 Down: the running role is neither superuser nor BYPASSRLS; under FORCE ROW LEVEL SECURITY it would see no row and narrow the set unseen. Run the migrations as tappa_owner. Nothing was changed.'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
END
$$;
-- +goose StatementEnd

LOCK TABLE public.oauth_clients, public.oauth_grants, public.oauth_codes, public.oauth_tokens, public.work_week_locks
    IN ACCESS EXCLUSIVE MODE;

-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM public.oauth_clients WHERE allowed_scopes && '{weeks:write}'::text[])
       OR EXISTS (SELECT 1 FROM public.oauth_grants WHERE scopes && '{weeks:write}'::text[])
       OR EXISTS (SELECT 1 FROM public.oauth_codes WHERE scopes && '{weeks:write}'::text[])
       OR EXISTS (SELECT 1 FROM public.oauth_tokens WHERE scopes && '{weeks:write}'::text[]) THEN
        RAISE EXCEPTION 'migration 00176 Down: an app, a grant, a code or a token carries weeks:write; the scope set cannot narrow under it. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF EXISTS (SELECT 1 FROM public.work_week_locks WHERE source = 'api') THEN
        RAISE EXCEPTION 'migration 00176 Down: work_week_locks holds an event from the connected system; it names no panel actor and actor_id cannot be NOT NULL again under it. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION public.work_week_locks_belt()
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

REVOKE SELECT (source) ON public.work_week_locks FROM tappa_app;
ALTER TABLE public.work_week_locks ALTER COLUMN actor_id SET NOT NULL;
ALTER TABLE public.work_week_locks
    DROP CONSTRAINT work_week_locks_panel_names_an_actor,
    DROP CONSTRAINT work_week_locks_source_known;
ALTER TABLE public.work_week_locks DROP COLUMN source;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION public.op_set_oauth_client_scopes(p_session text, p_client_id uuid, p_scopes text[])
    RETURNS void
    LANGUAGE plpgsql
    VOLATILE
    SECURITY DEFINER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_session    uuid;
    v_admin      uuid;
    v_before     text[];
    v_after      text[];
    v_constraint text;
    v_state      text;
BEGIN
    SELECT t.session_id, t.admin_id
      INTO v_session, v_admin
      FROM public.op_touch_session(p_session) AS t;

    IF coalesce(p_client_id IS NULL
                OR p_scopes IS NULL OR array_ndims(p_scopes) IS DISTINCT FROM 1 OR cardinality(p_scopes) = 0
                OR array_position(p_scopes, NULL) IS NOT NULL
                OR NOT (p_scopes <@ ARRAY['timesheets:read', 'employees:read', 'employees:write', 'locations:write',
                                          'punches:read', 'employment:read', 'employment:write',
                                          'manual-records:read', 'shifts:read', 'leave:read']), true) THEN
        RAISE EXCEPTION 'op_set_oauth_client_scopes: change refused'
            USING ERRCODE = 'invalid_parameter_value';
    END IF;
    v_after := (SELECT array_agg(DISTINCT s.v ORDER BY s.v) FROM unnest(p_scopes) AS s(v));

    BEGIN
        SELECT c.allowed_scopes INTO v_before
          FROM public.oauth_clients AS c
         WHERE c.id = p_client_id AND c.disabled_at IS NULL
           FOR UPDATE;

        UPDATE public.oauth_clients AS c
           SET allowed_scopes = v_after
         WHERE c.id = p_client_id AND c.disabled_at IS NULL;

        INSERT INTO public.operator_audit_log (kind, session_id, actor_admin_id, detail)
        VALUES ('oauth_client_scopes_changed', v_session, v_admin,
                jsonb_build_object('client_id', p_client_id, 'before', pg_catalog.to_jsonb(v_before),
                                   'after', pg_catalog.to_jsonb(v_after)));
    EXCEPTION
        WHEN integrity_constraint_violation THEN
            GET STACKED DIAGNOSTICS v_constraint = CONSTRAINT_NAME,
                                    v_state      = RETURNED_SQLSTATE;
            RAISE LOG 'op_set_oauth_client_scopes: a write failed constraint "%" (SQLSTATE %); refused',
                v_constraint, v_state;
            RAISE EXCEPTION 'op_set_oauth_client_scopes: change refused'
                USING ERRCODE = 'invalid_parameter_value';
    END;
END;
$$;
-- +goose StatementEnd
-- CREATE OR REPLACE keeps the owner and the ACL; they are written again so this file, read alone, shows the whole
-- contract of the functions it (re)defines (ADR 0021 §2 vi).
ALTER FUNCTION public.op_set_oauth_client_scopes(text, uuid, text[]) OWNER TO tappa_opdefiner;
REVOKE ALL ON FUNCTION public.op_set_oauth_client_scopes(text, uuid, text[]) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION public.op_set_oauth_client_scopes(text, uuid, text[]) TO tappa_operator;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION public.op_register_oauth_client(p_session text, p_name text, p_redirect_uris text[],
                                                p_scopes text[], p_secret_hash text, p_secret_hint text)
    RETURNS uuid
    LANGUAGE plpgsql
    VOLATILE
    SECURITY DEFINER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_session    uuid;
    v_admin      uuid;
    v_client     uuid;
    v_scopes     text[];
    v_constraint text;
    v_state      text;
BEGIN
    SELECT t.session_id, t.admin_id
      INTO v_session, v_admin
      FROM public.op_touch_session(p_session) AS t;

    IF coalesce(p_name IS NULL OR p_name <> btrim(p_name) OR char_length(p_name) NOT BETWEEN 1 AND 64
                OR p_name ~ '[\u0001-\u001F\u007F-\u009F\u2028\u2029\u202A-\u202E\u2066-\u2069]'
                OR (p_redirect_uris IS NULL OR array_ndims(p_redirect_uris) IS DISTINCT FROM 1
                 OR array_lower(p_redirect_uris, 1) IS DISTINCT FROM 1
                 OR cardinality(p_redirect_uris) NOT BETWEEN 1 AND 5
                 OR EXISTS (SELECT 1 FROM unnest(p_redirect_uris) AS u(v)
                             WHERE u.v IS NULL OR octet_length(u.v) > 512
                                OR u.v !~ '^(https://([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]([a-z0-9-]{0,61}[a-z0-9])?(:443)?|http://(localhost|127\.0\.0\.1):[1-9][0-9]{0,4})/[A-Za-z0-9._~!$&()*+,;=:%/-]*$')
                 OR (SELECT count(DISTINCT u.v) FROM unnest(p_redirect_uris) AS u(v)) <> cardinality(p_redirect_uris))
                OR p_scopes IS NULL OR array_ndims(p_scopes) IS DISTINCT FROM 1 OR cardinality(p_scopes) = 0
                OR array_position(p_scopes, NULL) IS NOT NULL
                OR NOT (p_scopes <@ ARRAY['timesheets:read', 'employees:read', 'employees:write', 'locations:write',
                                          'punches:read', 'employment:read', 'employment:write',
                                          'manual-records:read', 'shifts:read', 'leave:read'])
                OR p_secret_hash IS NULL OR p_secret_hash !~ '^[0-9a-f]{64}$'
                OR p_secret_hint IS NULL OR p_secret_hint !~ '^tt_cs_(live|test)_[A-Za-z0-9_-]{4}$', true) THEN
        RAISE EXCEPTION 'op_register_oauth_client: change refused'
            USING ERRCODE = 'invalid_parameter_value';
    END IF;
    v_scopes := (SELECT array_agg(DISTINCT s.v ORDER BY s.v) FROM unnest(p_scopes) AS s(v));

    BEGIN
        INSERT INTO public.oauth_clients (name, redirect_uris, allowed_scopes, secret_hash, secret_hint, created_by)
        VALUES (p_name, p_redirect_uris, v_scopes, p_secret_hash, p_secret_hint, v_admin)
        RETURNING id INTO v_client;

        INSERT INTO public.operator_audit_log (kind, session_id, actor_admin_id, detail)
        VALUES ('oauth_client_registered', v_session, v_admin, jsonb_build_object('client_id', v_client));
    EXCEPTION
        WHEN integrity_constraint_violation THEN
            GET STACKED DIAGNOSTICS v_constraint = CONSTRAINT_NAME,
                                    v_state      = RETURNED_SQLSTATE;
            RAISE LOG 'op_register_oauth_client: a write failed constraint "%" (SQLSTATE %); refused',
                v_constraint, v_state;
            RAISE EXCEPTION 'op_register_oauth_client: change refused'
                USING ERRCODE = 'invalid_parameter_value';
    END;

    RETURN v_client;
END;
$$;
-- +goose StatementEnd
ALTER FUNCTION public.op_register_oauth_client(text, text, text[], text[], text, text) OWNER TO tappa_opdefiner;
REVOKE ALL ON FUNCTION public.op_register_oauth_client(text, text, text[], text[], text, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION public.op_register_oauth_client(text, text, text[], text[], text, text) TO tappa_operator;

ALTER TABLE public.oauth_clients
    DROP CONSTRAINT oauth_clients_allowed_scopes_shape,
    ADD CONSTRAINT oauth_clients_allowed_scopes_shape CHECK (
        array_ndims(allowed_scopes) = 1 AND cardinality(allowed_scopes) > 0
        AND array_position(allowed_scopes, NULL) IS NULL
        AND allowed_scopes <@ '{timesheets:read,employees:read,employees:write,locations:write,punches:read,employment:read,employment:write,manual-records:read,shifts:read,leave:read}'::text[]);
ALTER TABLE public.oauth_grants
    DROP CONSTRAINT oauth_grants_scopes_shape,
    ADD CONSTRAINT oauth_grants_scopes_shape CHECK (
        array_ndims(scopes) = 1 AND cardinality(scopes) > 0
        AND array_position(scopes, NULL) IS NULL
        AND scopes <@ '{timesheets:read,employees:read,employees:write,locations:write,punches:read,employment:read,employment:write,manual-records:read,shifts:read,leave:read}'::text[]);
ALTER TABLE public.oauth_codes
    DROP CONSTRAINT oauth_codes_scopes_shape,
    ADD CONSTRAINT oauth_codes_scopes_shape CHECK (
        array_ndims(scopes) = 1 AND cardinality(scopes) > 0
        AND array_position(scopes, NULL) IS NULL
        AND scopes <@ '{timesheets:read,employees:read,employees:write,locations:write,punches:read,employment:read,employment:write,manual-records:read,shifts:read,leave:read}'::text[]);
ALTER TABLE public.oauth_tokens
    DROP CONSTRAINT oauth_tokens_scopes_shape,
    ADD CONSTRAINT oauth_tokens_scopes_shape CHECK (
        scopes IS NULL
        OR (array_ndims(scopes) = 1 AND cardinality(scopes) > 0
            AND array_position(scopes, NULL) IS NULL
            AND scopes <@ '{timesheets:read,employees:read,employees:write,locations:write,punches:read,employment:read,employment:write,manual-records:read,shifts:read,leave:read}'::text[]));
