-- 00177 -- M17-44b (ADR 0054 D5; ADR 0047 §8.2; docs/plan/m17-ik.md M17-44b choices 12, 13, 14): the OAuth scope
-- shifts:write joins the closed set, so a connected system may replace an employee's planned shifts through
-- PUT /v1/employees/{ref}/shifts. USER 2026-12-26: yes (S2: the name shifts:write and its consent sentence, word for
-- word; internal/oauth carries the sentence).
--
-- NORMATIVE SOURCES: docs/plan/m17-ik.md M17-44b (choices 12-14, K-e; Kabul 13, 14); the coordinator's decision 10 (ii)
-- (a new route gets a new scope); CLAUDE.md §6 (NOT VALID then VALIDATE; lock_timeout).
--
-- THE SCOPE. shifts:write is appended to the set's six SQL places: the four CHECKs (oauth_clients_allowed_scopes_shape,
-- oauth_grants_scopes_shape, oauth_codes_scopes_shape, oauth_tokens_scopes_shape) and the subset test of
-- op_register_oauth_client and op_set_oauth_client_scopes. No grant, code or token is written.
-- THE CHAIN (the coordinator's numbering, 2026-12-25): 00173, 00175 and 00176 rewrote the same six places in turn; this
-- file starts from 00176's bodies and CHECKs and its Down gives them back byte for byte. The plan's own half -- the
-- source columns and the closure -- is 00178, a file of its own: the plan tables are hot (00174's lesson), and no scope
-- walk may lock them (K-e).
--
-- LOCKS. The four OAuth tables are taken first, in one statement, behind lock_timeout (00173's pattern). The Down takes
-- the same four.

-- +goose Up
SET LOCAL lock_timeout = '1s';

LOCK TABLE public.oauth_clients, public.oauth_grants, public.oauth_codes, public.oauth_tokens IN ACCESS EXCLUSIVE MODE;

-- THE STATE THIS FILE REPLACES (00176's way): the four CHECKs and the two bodies are replaced whole, so each must still
-- be the one before -- 00176's. The CHECKs are compared in pg_get_constraintdef's form against a scratch twin carrying
-- 00176's four expressions, copied verbatim; the bodies by digest (md5(prosrc)). The scratch table is dropped right
-- after the check (ON COMMIT DROP is the belt; the explicit DROP keeps sqlc from generating a model of it); the DROP is
-- unqualified because sqlc cannot resolve pg_temp.
CREATE TEMP TABLE m00177_expected_scope_checks (
    allowed_scopes text[],
    scopes         text[],
    CONSTRAINT m00177_clients CHECK (
        array_ndims(allowed_scopes) = 1 AND cardinality(allowed_scopes) > 0
        AND array_position(allowed_scopes, NULL) IS NULL
        AND allowed_scopes <@ '{timesheets:read,employees:read,employees:write,locations:write,punches:read,employment:read,employment:write,manual-records:read,shifts:read,leave:read,weeks:write}'::text[]),
    CONSTRAINT m00177_grants_and_codes CHECK (
        array_ndims(scopes) = 1 AND cardinality(scopes) > 0
        AND array_position(scopes, NULL) IS NULL
        AND scopes <@ '{timesheets:read,employees:read,employees:write,locations:write,punches:read,employment:read,employment:write,manual-records:read,shifts:read,leave:read,weeks:write}'::text[]),
    CONSTRAINT m00177_tokens CHECK (
        scopes IS NULL
        OR (array_ndims(scopes) = 1 AND cardinality(scopes) > 0
            AND array_position(scopes, NULL) IS NULL
            AND scopes <@ '{timesheets:read,employees:read,employees:write,locations:write,punches:read,employment:read,employment:write,manual-records:read,shifts:read,leave:read,weeks:write}'::text[]))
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
         WHERE x.conrelid = 'pg_temp.m00177_expected_scope_checks'::pg_catalog.regclass AND x.conname = 'm00177_clients')
       OR (SELECT pg_catalog.replace(pg_catalog.pg_get_constraintdef(c.oid), ' NOT VALID', '')
          FROM pg_catalog.pg_constraint c
         WHERE c.conrelid = 'public.oauth_grants'::pg_catalog.regclass AND c.conname = 'oauth_grants_scopes_shape')
         IS DISTINCT FROM
       (SELECT pg_catalog.pg_get_constraintdef(x.oid)
          FROM pg_catalog.pg_constraint x
         WHERE x.conrelid = 'pg_temp.m00177_expected_scope_checks'::pg_catalog.regclass AND x.conname = 'm00177_grants_and_codes')
       OR (SELECT pg_catalog.replace(pg_catalog.pg_get_constraintdef(c.oid), ' NOT VALID', '')
          FROM pg_catalog.pg_constraint c
         WHERE c.conrelid = 'public.oauth_codes'::pg_catalog.regclass AND c.conname = 'oauth_codes_scopes_shape')
         IS DISTINCT FROM
       (SELECT pg_catalog.pg_get_constraintdef(x.oid)
          FROM pg_catalog.pg_constraint x
         WHERE x.conrelid = 'pg_temp.m00177_expected_scope_checks'::pg_catalog.regclass AND x.conname = 'm00177_grants_and_codes')
       OR (SELECT pg_catalog.replace(pg_catalog.pg_get_constraintdef(c.oid), ' NOT VALID', '')
          FROM pg_catalog.pg_constraint c
         WHERE c.conrelid = 'public.oauth_tokens'::pg_catalog.regclass AND c.conname = 'oauth_tokens_scopes_shape')
         IS DISTINCT FROM
       (SELECT pg_catalog.pg_get_constraintdef(x.oid)
          FROM pg_catalog.pg_constraint x
         WHERE x.conrelid = 'pg_temp.m00177_expected_scope_checks'::pg_catalog.regclass AND x.conname = 'm00177_tokens') THEN
        RAISE EXCEPTION 'migration 00177 (M17-44b) widens the four scope CHECKs as migration 00176 left them, and a constraint is not in that state -- a migration in between changed it, and this file would silently undo that; rebase this file onto it. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF (SELECT pg_catalog.md5(p.prosrc) FROM pg_catalog.pg_proc p
            WHERE p.oid = pg_catalog.to_regprocedure('public.op_register_oauth_client(text, text, text[], text[], text, text)'))
         IS DISTINCT FROM 'c70807547a39d0e58c6400e33fcf57f6'
       OR (SELECT pg_catalog.md5(p.prosrc) FROM pg_catalog.pg_proc p
            WHERE p.oid = pg_catalog.to_regprocedure('public.op_set_oauth_client_scopes(text, uuid, text[])'))
         IS DISTINCT FROM '76f4cd178c157cd5ef7412ef05ece16f' THEN
        RAISE EXCEPTION 'migration 00177 (M17-44b) replaces op_register_oauth_client and op_set_oauth_client_scopes whole with the bodies migration 00176 left plus shifts:write, and a live body is not that -- a migration in between changed it, and this file would silently undo that; rebase this file onto it. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd
DROP TABLE m00177_expected_scope_checks;

ALTER TABLE public.oauth_clients
    DROP CONSTRAINT oauth_clients_allowed_scopes_shape,
    ADD CONSTRAINT oauth_clients_allowed_scopes_shape CHECK (
        array_ndims(allowed_scopes) = 1 AND cardinality(allowed_scopes) > 0
        AND array_position(allowed_scopes, NULL) IS NULL
        AND allowed_scopes <@ '{timesheets:read,employees:read,employees:write,locations:write,punches:read,employment:read,employment:write,manual-records:read,shifts:read,leave:read,weeks:write,shifts:write}'::text[]) NOT VALID;
ALTER TABLE public.oauth_grants
    DROP CONSTRAINT oauth_grants_scopes_shape,
    ADD CONSTRAINT oauth_grants_scopes_shape CHECK (
        array_ndims(scopes) = 1 AND cardinality(scopes) > 0
        AND array_position(scopes, NULL) IS NULL
        AND scopes <@ '{timesheets:read,employees:read,employees:write,locations:write,punches:read,employment:read,employment:write,manual-records:read,shifts:read,leave:read,weeks:write,shifts:write}'::text[]) NOT VALID;
ALTER TABLE public.oauth_codes
    DROP CONSTRAINT oauth_codes_scopes_shape,
    ADD CONSTRAINT oauth_codes_scopes_shape CHECK (
        array_ndims(scopes) = 1 AND cardinality(scopes) > 0
        AND array_position(scopes, NULL) IS NULL
        AND scopes <@ '{timesheets:read,employees:read,employees:write,locations:write,punches:read,employment:read,employment:write,manual-records:read,shifts:read,leave:read,weeks:write,shifts:write}'::text[]) NOT VALID;
ALTER TABLE public.oauth_tokens
    DROP CONSTRAINT oauth_tokens_scopes_shape,
    ADD CONSTRAINT oauth_tokens_scopes_shape CHECK (
        scopes IS NULL
        OR (array_ndims(scopes) = 1 AND cardinality(scopes) > 0
            AND array_position(scopes, NULL) IS NULL
            AND scopes <@ '{timesheets:read,employees:read,employees:write,locations:write,punches:read,employment:read,employment:write,manual-records:read,shifts:read,leave:read,weeks:write,shifts:write}'::text[])) NOT VALID;
ALTER TABLE public.oauth_clients VALIDATE CONSTRAINT oauth_clients_allowed_scopes_shape;
ALTER TABLE public.oauth_grants VALIDATE CONSTRAINT oauth_grants_scopes_shape;
ALTER TABLE public.oauth_codes VALIDATE CONSTRAINT oauth_codes_scopes_shape;
ALTER TABLE public.oauth_tokens VALIDATE CONSTRAINT oauth_tokens_scopes_shape;

-- 00176's body, shifts:write appended.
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
                                          'weeks:write', 'shifts:write'])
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

-- 00176's body, shifts:write appended (the same twelve words as op_register_oauth_client and the CHECKs).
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
                                          'weeks:write', 'shifts:write']), true) THEN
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

-- +goose Down
-- A DOWN THAT WOULD NARROW UNDER A ROW REFUSES (00175's rule): while an app, a grant, a code or a token carries
-- shifts:write, this Down stops and changes nothing. The runner is judged first, then the tables are LOCKED BEFORE
-- THEY ARE LOOKED AT, in the Up's order. The functions come back by 00176's bodies, byte for byte, and the CHECKs by
-- 00176's texts, VALID as they were.
SET LOCAL lock_timeout = '1s';

-- +goose StatementBegin
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_roles
                    WHERE rolname = current_user AND (rolsuper OR rolbypassrls)) THEN
        RAISE EXCEPTION 'migration 00177 Down: the running role is neither superuser nor BYPASSRLS; under FORCE ROW LEVEL SECURITY it would see no row and narrow the set unseen. Run the migrations as tappa_owner. Nothing was changed.'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
END
$$;
-- +goose StatementEnd

LOCK TABLE public.oauth_clients, public.oauth_grants, public.oauth_codes, public.oauth_tokens IN ACCESS EXCLUSIVE MODE;

-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM public.oauth_clients WHERE allowed_scopes && '{shifts:write}'::text[])
       OR EXISTS (SELECT 1 FROM public.oauth_grants WHERE scopes && '{shifts:write}'::text[])
       OR EXISTS (SELECT 1 FROM public.oauth_codes WHERE scopes && '{shifts:write}'::text[])
       OR EXISTS (SELECT 1 FROM public.oauth_tokens WHERE scopes && '{shifts:write}'::text[]) THEN
        RAISE EXCEPTION 'migration 00177 Down: an app, a grant, a code or a token carries shifts:write; the scope set cannot narrow under it. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

-- 00176's bodies, byte for byte.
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

ALTER TABLE public.oauth_clients
    DROP CONSTRAINT oauth_clients_allowed_scopes_shape,
    ADD CONSTRAINT oauth_clients_allowed_scopes_shape CHECK (
        array_ndims(allowed_scopes) = 1 AND cardinality(allowed_scopes) > 0
        AND array_position(allowed_scopes, NULL) IS NULL
        AND allowed_scopes <@ '{timesheets:read,employees:read,employees:write,locations:write,punches:read,employment:read,employment:write,manual-records:read,shifts:read,leave:read,weeks:write}'::text[]);
ALTER TABLE public.oauth_grants
    DROP CONSTRAINT oauth_grants_scopes_shape,
    ADD CONSTRAINT oauth_grants_scopes_shape CHECK (
        array_ndims(scopes) = 1 AND cardinality(scopes) > 0
        AND array_position(scopes, NULL) IS NULL
        AND scopes <@ '{timesheets:read,employees:read,employees:write,locations:write,punches:read,employment:read,employment:write,manual-records:read,shifts:read,leave:read,weeks:write}'::text[]);
ALTER TABLE public.oauth_codes
    DROP CONSTRAINT oauth_codes_scopes_shape,
    ADD CONSTRAINT oauth_codes_scopes_shape CHECK (
        array_ndims(scopes) = 1 AND cardinality(scopes) > 0
        AND array_position(scopes, NULL) IS NULL
        AND scopes <@ '{timesheets:read,employees:read,employees:write,locations:write,punches:read,employment:read,employment:write,manual-records:read,shifts:read,leave:read,weeks:write}'::text[]);
ALTER TABLE public.oauth_tokens
    DROP CONSTRAINT oauth_tokens_scopes_shape,
    ADD CONSTRAINT oauth_tokens_scopes_shape CHECK (
        scopes IS NULL
        OR (array_ndims(scopes) = 1 AND cardinality(scopes) > 0
            AND array_position(scopes, NULL) IS NULL
            AND scopes <@ '{timesheets:read,employees:read,employees:write,locations:write,punches:read,employment:read,employment:write,manual-records:read,shifts:read,leave:read,weeks:write}'::text[]));
