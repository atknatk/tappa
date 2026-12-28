-- 00167 -- M17-43 (ADR 0052; ADR 0047 §8.2; ADR 0054; docs/plan/m17-ik.md M17-43): /v1 writes an employee's
-- employment and their first unit row, and three new OAuth scopes join the closed set.
--
-- NORMATIVE SOURCES: docs/plan/m17-ik.md M17-43 (choices 1, 5, 8, 12; Kabul 7, 8, 11, 15); the coordinator's
-- decisions 10 (ii) and EK 2 (C) (2026-12-24); CLAUDE.md §4.5, §6 (the hot table rule; NOT VALID then VALIDATE).
--
-- 1. A UNIT ROW'S SOURCE. 00127 knew 'panel' and 'backfill'; 'api' joins them. The application still has no
--    privilege on source: its DEFAULT reads the /v1 runner's transaction-local marker (tappa.admin_actor_source,
--    whose one product writer is internal/apikey's Writes -- redline R5d), so a row written inside a /v1 write is
--    'api' and every other row the application writes is 'panel'. 00127's
--    employee_unit_assignments_panel_rows_name_a_writer is NOT changed: (source = 'panel') = (created_by IS NOT
--    NULL) already says "panel names a writer, api and backfill name none" (the card's rule, choice 8). So:
--    a marked transaction cannot write an api row that names an admin, an unmarked one cannot write a writer-less
--    row (it would be 'panel' with no created_by), and tappa_app still cannot write 'backfill'. The api row's
--    writer is the key, named in audit_log (via = api); 00127's actor trigger stays WHEN (source = 'panel').
--
-- 2. 00161'S UNIT BELT. Two edits to tappa_hr_unit_assignment_week_is_open, the rest byte for byte 00161's:
--    the backdating arm reads source IN ('panel', 'api'), and a person's FIRST row, when it is 'api', is checked
--    before the RETURN NEW that lets every first row pass: declared, then open from its own week ON with no
--    upper bound (tappa_hr_unit_week_open(..., true)). A lock is an event, not a range: W1 and W3 locked with
--    W2 open, a first row clamped to W2 would reach W3 and a one-week check would not see it (choice 5 (ii)).
--    The panel's first row (Staff.Add) is unchanged.
--
-- 3. THE SCOPES. employment:read and employment:write (M17-43, decision 10 (ii): employees:write does not
--    widen, a grant made before this file cannot reach the new sub-resource) and manual-records:read (M17-53's,
--    the coordinator's addition 2026-12-24; its route comes later). 00104's four CHECKs and
--    op_register_oauth_client's subset test name the same set; internal/oauth's KnownScopes changes with them.
--    op_register_oauth_client's body is 00107's with the one array changed.
--
-- 4. AN APP'S SCOPES CHANGE (S4, the coordinator's decision as the USER's proxy, 2026-12-24; ADR 0021, ADR 0047
--    §10.2): op_set_oauth_client_scopes replaces an app's allowed set within the closed set -- before it only
--    op_register_oauth_client wrote allowed_scopes, so a connected app could never ask for a new scope. Its row is
--    a new kind, 'oauth_client_scopes_changed', with its own shape (the app and the sets before and after);
--    op_begin_read's filter and op_read_audit's recognition gain it (00166's bodies, the kind added to their lists
--    and one recognition arm). tappa_opdefiner gains UPDATE (allowed_scopes) on oauth_clients and nothing else.
--    NO GRANT WIDENS: a grant's and a token's scopes are never written; a widening reaches only an authorization
--    the owner consents to afterwards. A NARROWING BITES AT ONCE: resolve_oauth_token_by_hash answers a token's
--    scopes cut to its app's live allowed set (same signature, same columns, a narrower answer; 00105's body
--    otherwise), so a removed scope is refused on the next /v1 request of every token that carried it. Named
--    consequence: an app widened again gets back, on an old token, a scope its owner had already consented to --
--    never one the owner did not.
--
-- LOCKS. Every table this file alters is taken first, in one statement, behind lock_timeout. The CHECKs are
-- added NOT VALID and validated after (the hot table rule): the new sets are wider than the old ones, so the
-- scans find nothing; the validation leaves them as 00104 and 00127 had them, VALID.

-- +goose Up
SET LOCAL lock_timeout = '1s';

LOCK TABLE public.employee_unit_assignments, public.oauth_clients, public.oauth_grants, public.oauth_codes,
           public.oauth_tokens, public.operator_audit_log IN ACCESS EXCLUSIVE MODE;

-- 00126's rule for every reader of a marker -- here source's DEFAULT reads tappa.admin_actor_source: no role or
-- database default may name it, or every session would carry a standing one.
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_catalog.pg_db_role_setting AS s, pg_catalog.unnest(s.setconfig) AS c(kv)
                WHERE pg_catalog.lower(pg_catalog.split_part(c.kv, '=', 1)) IN ('tappa.admin_actor', 'tappa.admin_actor_source')) THEN
        RAISE EXCEPTION 'migration 00167 (M17-43): a role or database default names an actor marker; every session would carry a standing one and the unit row''s source would read it. Reset it, then migrate again. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

-- THE STATE THIS FILE REPLACES (00166's way): the audit kind CHECK as 00166 left it, and every body this file replaces
-- whole, by digest (md5(prosrc)) -- 00166's op_begin_read and op_read_audit, 00107's op_register_oauth_client, 00105's
-- resolver, 00161's unit belt. A migration in between that changed one of them would be silently undone; the Down
-- gives each back verbatim.
-- +goose StatementBegin
DO $$
BEGIN
    IF (SELECT pg_catalog.replace(pg_catalog.pg_get_constraintdef(c.oid), ' NOT VALID', '')
          FROM pg_catalog.pg_constraint c
         WHERE c.conrelid = 'public.operator_audit_log'::pg_catalog.regclass
           AND c.conname = 'operator_audit_log_kind_check')
         IS DISTINCT FROM 'CHECK ((kind = ANY (ARRAY[''login_failed''::text, ''unknown_email''::text, ''totp_failed''::text, ''locked''::text, ''enrollment_failed''::text, ''password_ok''::text, ''login''::text, ''enrollment''::text, ''logout''::text, ''read''::text, ''legal_publish''::text, ''operator_created''::text, ''operator_mfa_reset''::text, ''operator_disabled''::text, ''tenant_vat_checked''::text, ''tenant_api_enabled''::text, ''tenant_api_disabled''::text, ''holding_created''::text, ''holding_member_added''::text, ''holding_member_removed''::text, ''tenant_suspended''::text, ''tenant_reinstated''::text, ''oauth_client_registered''::text, ''oauth_client_secret_rotated''::text, ''oauth_client_redirects_changed''::text, ''oauth_client_disabled''::text, ''rms_connected_set''::text, ''rms_connected_cleared''::text, ''feed_corrections_opened''::text, ''feed_corrections_closed''::text])))' THEN
        RAISE EXCEPTION 'migration 00167 (M17-43) widens operator_audit_log_kind_check as migration 00166 left it, and the constraint is not in that state -- a migration between 00166 and this one changed it; rebase this file onto it. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF (SELECT pg_catalog.md5(p.prosrc) FROM pg_catalog.pg_proc p
            WHERE p.oid = pg_catalog.to_regprocedure('public.op_begin_read(text, text, jsonb)'))
         IS DISTINCT FROM '285269c8fd36e41bfd2cd5bcf03603f2'
       OR (SELECT pg_catalog.md5(p.prosrc) FROM pg_catalog.pg_proc p
            WHERE p.oid = pg_catalog.to_regprocedure('public.op_read_audit(text, text, text, integer, integer)'))
         IS DISTINCT FROM '11af52c9b90b76a7e66163b5bba454c4'
       OR (SELECT pg_catalog.md5(p.prosrc) FROM pg_catalog.pg_proc p
            WHERE p.oid = pg_catalog.to_regprocedure('public.op_register_oauth_client(text, text, text[], text[], text, text)'))
         IS DISTINCT FROM '6de0fb4e096b1c3704f181c7eec95f0c'
       OR (SELECT pg_catalog.md5(p.prosrc) FROM pg_catalog.pg_proc p
            WHERE p.oid = pg_catalog.to_regprocedure('public.resolve_oauth_token_by_hash(text)'))
         IS DISTINCT FROM '9786140c2976ec9d42e3981a17a0cfb7'
       OR (SELECT pg_catalog.md5(p.prosrc) FROM pg_catalog.pg_proc p
            WHERE p.oid = pg_catalog.to_regprocedure('public.tappa_hr_unit_assignment_week_is_open()'))
         IS DISTINCT FROM '2a7adf7167449b9ac84eb4b7a39c22bd' THEN
        RAISE EXCEPTION 'migration 00167 (M17-43) replaces op_begin_read, op_read_audit, op_register_oauth_client, resolve_oauth_token_by_hash and tappa_hr_unit_assignment_week_is_open whole with the bodies migrations 00166, 00107, 00105 and 00161 left plus its edits, and a live body is not that -- a migration in between changed it, and this file would silently undo that; rebase this file onto it. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

-- --- 1. the unit row's source ---------------------------------------------------------------------------------
ALTER TABLE public.employee_unit_assignments
    DROP CONSTRAINT employee_unit_assignments_source_known,
    ADD CONSTRAINT employee_unit_assignments_source_known CHECK (source IN ('panel', 'backfill', 'api')) NOT VALID;
ALTER TABLE public.employee_unit_assignments VALIDATE CONSTRAINT employee_unit_assignments_source_known;

ALTER TABLE public.employee_unit_assignments
    ALTER COLUMN source SET DEFAULT CASE WHEN pg_catalog.current_setting('tappa.admin_actor_source', true) = 'api'
                                         THEN 'api' ELSE 'panel' END;

-- --- 2. the unit belt ---------------------------------------------------------------------------------------
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION public.tappa_hr_unit_assignment_week_is_open()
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
        -- M17-43 (choice 5 (ii)): an api first row is checked from its own week ON, without an upper bound -- locks
        -- are events, not a range, so a row clamped past one locked week may still reach a later one. The panel's
        -- first row (Staff.Add) still passes unchecked.
        IF NEW.source = 'api' THEN
            v_declared := public.tappa_hr_declared(NEW.location_id, NEW.department_id, NEW.effective_from);
            IF v_declared IS NOT NULL AND NOT v_declared THEN
                RAISE EXCEPTION 'week is locked'
                    USING ERRCODE = 'object_not_in_prerequisite_state', CONSTRAINT = 'week_locked',
                          DETAIL = 'state=undeclared week_start=' || pg_catalog.to_char(NEW.effective_from, 'YYYY-MM-DD')
                                || ' location_id=' || NEW.location_id::text || ' department_id=' || coalesce(NEW.department_id::text, '-');
            END IF;
            PERFORM public.tappa_hr_unit_week_open(NEW.tenant_id, NEW.location_id, NEW.department_id, NEW.effective_from, true);
        END IF;
        RETURN NEW;                       -- the person's first row (Staff.Add, or /v1's after the check above)
    END IF;
    IF current_user = 'tappa_app' AND NEW.source IN ('panel', 'api') THEN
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

-- --- 3. the scopes -------------------------------------------------------------------------------------------
ALTER TABLE public.oauth_clients
    DROP CONSTRAINT oauth_clients_allowed_scopes_shape,
    ADD CONSTRAINT oauth_clients_allowed_scopes_shape CHECK (
        array_ndims(allowed_scopes) = 1 AND cardinality(allowed_scopes) > 0
        AND array_position(allowed_scopes, NULL) IS NULL
        AND allowed_scopes <@ '{timesheets:read,employees:read,employees:write,locations:write,punches:read,employment:read,employment:write,manual-records:read}'::text[]) NOT VALID;
ALTER TABLE public.oauth_grants
    DROP CONSTRAINT oauth_grants_scopes_shape,
    ADD CONSTRAINT oauth_grants_scopes_shape CHECK (
        array_ndims(scopes) = 1 AND cardinality(scopes) > 0
        AND array_position(scopes, NULL) IS NULL
        AND scopes <@ '{timesheets:read,employees:read,employees:write,locations:write,punches:read,employment:read,employment:write,manual-records:read}'::text[]) NOT VALID;
ALTER TABLE public.oauth_codes
    DROP CONSTRAINT oauth_codes_scopes_shape,
    ADD CONSTRAINT oauth_codes_scopes_shape CHECK (
        array_ndims(scopes) = 1 AND cardinality(scopes) > 0
        AND array_position(scopes, NULL) IS NULL
        AND scopes <@ '{timesheets:read,employees:read,employees:write,locations:write,punches:read,employment:read,employment:write,manual-records:read}'::text[]) NOT VALID;
ALTER TABLE public.oauth_tokens
    DROP CONSTRAINT oauth_tokens_scopes_shape,
    ADD CONSTRAINT oauth_tokens_scopes_shape CHECK (
        scopes IS NULL
        OR (array_ndims(scopes) = 1 AND cardinality(scopes) > 0
            AND array_position(scopes, NULL) IS NULL
            AND scopes <@ '{timesheets:read,employees:read,employees:write,locations:write,punches:read,employment:read,employment:write,manual-records:read}'::text[])) NOT VALID;
ALTER TABLE public.oauth_clients VALIDATE CONSTRAINT oauth_clients_allowed_scopes_shape;
ALTER TABLE public.oauth_grants VALIDATE CONSTRAINT oauth_grants_scopes_shape;
ALTER TABLE public.oauth_codes VALIDATE CONSTRAINT oauth_codes_scopes_shape;
ALTER TABLE public.oauth_tokens VALIDATE CONSTRAINT oauth_tokens_scopes_shape;

-- The scopes must be a non-empty subset of the closed set (webhooks:manage is still not in it, ADR 0047 §13).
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
                                          'manual-records:read'])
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

-- --- 4. an app's scopes change ----------------------------------------------------------------------------------
-- The kind CHECK: 00166's set and 'oauth_client_scopes_changed', NOT VALID only when a row of a kind outside it
-- exists (00031's rule); the new kind's own shape; the read's filter and the log's recognition.
ALTER TABLE operator_audit_log DROP CONSTRAINT operator_audit_log_kind_check;
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM public.operator_audit_log
                WHERE kind <> ALL (ARRAY['login_failed', 'unknown_email', 'totp_failed', 'locked',
                                         'enrollment_failed', 'password_ok', 'login', 'enrollment',
                                         'logout', 'read', 'legal_publish', 'operator_created',
                                         'operator_mfa_reset', 'operator_disabled', 'tenant_vat_checked', 'tenant_api_enabled',
                                         'tenant_api_disabled', 'holding_created', 'holding_member_added',
                                         'holding_member_removed', 'tenant_suspended', 'tenant_reinstated',
                                         'oauth_client_registered', 'oauth_client_secret_rotated',
                                         'oauth_client_redirects_changed', 'oauth_client_disabled',
                                         'rms_connected_set', 'rms_connected_cleared', 'feed_corrections_opened',
                                         'feed_corrections_closed', 'oauth_client_scopes_changed'])) THEN
        ALTER TABLE public.operator_audit_log ADD CONSTRAINT operator_audit_log_kind_check
            CHECK (kind IN ('login_failed', 'unknown_email', 'totp_failed', 'locked',
                            'enrollment_failed', 'password_ok', 'login', 'enrollment',
                            'logout', 'read', 'legal_publish', 'operator_created',
                            'operator_mfa_reset', 'operator_disabled', 'tenant_vat_checked', 'tenant_api_enabled',
                            'tenant_api_disabled', 'holding_created', 'holding_member_added',
                            'holding_member_removed', 'tenant_suspended', 'tenant_reinstated',
                            'oauth_client_registered', 'oauth_client_secret_rotated',
                            'oauth_client_redirects_changed', 'oauth_client_disabled',
                            'rms_connected_set', 'rms_connected_cleared', 'feed_corrections_opened',
                            'feed_corrections_closed', 'oauth_client_scopes_changed'))
            NOT VALID;
    ELSE
        ALTER TABLE public.operator_audit_log ADD CONSTRAINT operator_audit_log_kind_check
            CHECK (kind IN ('login_failed', 'unknown_email', 'totp_failed', 'locked',
                            'enrollment_failed', 'password_ok', 'login', 'enrollment',
                            'logout', 'read', 'legal_publish', 'operator_created',
                            'operator_mfa_reset', 'operator_disabled', 'tenant_vat_checked', 'tenant_api_enabled',
                            'tenant_api_disabled', 'holding_created', 'holding_member_added',
                            'holding_member_removed', 'tenant_suspended', 'tenant_reinstated',
                            'oauth_client_registered', 'oauth_client_secret_rotated',
                            'oauth_client_redirects_changed', 'oauth_client_disabled',
                            'rms_connected_set', 'rms_connected_cleared', 'feed_corrections_opened',
                            'feed_corrections_closed', 'oauth_client_scopes_changed'));
    END IF;
END
$$;
-- +goose StatementEnd
ALTER TABLE operator_audit_log ADD CONSTRAINT operator_audit_log_oauth_client_scopes_shape CHECK (
    kind <> 'oauth_client_scopes_changed'
    OR (target_admin_id IS NULL AND target_tenant_id IS NULL AND target_scope IS NULL
        AND page_number IS NULL AND page_size IS NULL
        AND detail ?& ARRAY['after', 'before', 'client_id']
        AND (detail - 'after' - 'before' - 'client_id') = '{}'::jsonb
        AND jsonb_typeof(detail -> 'client_id') = 'string'
        AND (detail ->> 'client_id') ~ '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$'
        AND jsonb_typeof(detail -> 'before') IN ('array', 'null')
        AND jsonb_typeof(detail -> 'after') = 'array')
);

GRANT UPDATE (allowed_scopes) ON oauth_clients TO tappa_opdefiner;

-- op_set_oauth_client_scopes (M17-43 S4, the coordinator's decision as the USER's proxy, 2026-12-24): the app's
-- whole allowed set is replaced -- widened or narrowed -- within the closed set (the same eight words as
-- op_register_oauth_client and 00104's CHECKs). ONE PHASE, ADR 0021's class: the change and the operator's
-- 'oauth_client_scopes_changed' row are one call, on EVERY accepted call; the row's detail is the app's id and the
-- set before and after (before is null when no live app has the id -- the answer still tells nothing, ADR 0021 §2
-- v 7). A disabled app is not changed. No grant, code or token is written: a widening reaches only an
-- authorization the owner consents to afterwards (the consent page offers the app's live set), and a narrowing
-- takes effect at once through resolve_oauth_token_by_hash, which answers a token's scopes cut to the app's live
-- set. Arguments are refused with one constant 22023 BEFORE anything is read or written.
-- +goose StatementBegin
CREATE FUNCTION public.op_set_oauth_client_scopes(p_session text, p_client_id uuid, p_scopes text[])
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
                                          'manual-records:read']), true) THEN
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

-- op_begin_read: 00166's body, the new kind in the log filter's closed list.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION public.op_begin_read(p_session text, p_kind text, p_params jsonb)
    RETURNS text
    LANGUAGE plpgsql
    VOLATILE
    SECURITY DEFINER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_session     uuid;
    v_admin       uuid;
    v_keys        text[];
    v_want        text[];
    v_page_number integer;
    v_page_size   integer;
    v_query       text;
    v_filter      text;
    v_tenant      uuid;
    v_detail      jsonb := '{}'::jsonb;
    v_bound       jsonb;
    v_ticket      text;
    v_rows        bigint;
    v_constraint  text;
    v_state       text;
BEGIN
    SELECT t.session_id, t.admin_id
      INTO v_session, v_admin
      FROM public.op_touch_session(p_session) AS t;

    -- Nested rather than one OR chain: SQL does not promise to evaluate OR's arms in
    -- order, jsonb_object_keys on a non-object raises instead of answering false, and a
    -- NULL arm would turn the whole condition NULL -- which IF reads as false.
    IF p_kind IS NULL OR p_kind NOT IN ('legal_versions', 'tenants', 'tenant_detail', 'tenant_plaques', 'operator_audit', 'tenant_billing', 'tenant_vat', 'holdings', 'oauth_clients') THEN
        RAISE EXCEPTION 'op_begin_read: read parameters refused'
            USING ERRCODE = 'invalid_parameter_value';
    END IF;
    IF jsonb_typeof(p_params) IS DISTINCT FROM 'object' THEN
        RAISE EXCEPTION 'op_begin_read: read parameters refused'
            USING ERRCODE = 'invalid_parameter_value';
    END IF;
    v_keys := (SELECT array_agg(k.key ORDER BY k.key) FROM jsonb_object_keys(p_params) AS k(key));

    IF p_kind IN ('tenant_detail', 'tenant_plaques', 'tenant_vat') THEN
        IF v_keys IS DISTINCT FROM ARRAY['tenant_id']
           OR jsonb_typeof(p_params -> 'tenant_id') IS DISTINCT FROM 'string' THEN
            RAISE EXCEPTION 'op_begin_read: read parameters refused'
                USING ERRCODE = 'invalid_parameter_value';
        END IF;
        IF ((p_params ->> 'tenant_id') ~* '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$') IS NOT TRUE THEN
            RAISE EXCEPTION 'op_begin_read: read parameters refused'
                USING ERRCODE = 'invalid_parameter_value';
        END IF;
        v_tenant := (p_params ->> 'tenant_id')::uuid;
        v_bound := jsonb_build_object('tenant_id', v_tenant);
    ELSIF p_kind = 'tenant_billing' THEN
        -- One tenant and a page of twelve local months: EXACTLY {tenant_id, page_number},
        -- the page 1..5 (sixty months).
        IF v_keys IS DISTINCT FROM ARRAY['page_number', 'tenant_id']
           OR jsonb_typeof(p_params -> 'tenant_id') IS DISTINCT FROM 'string'
           OR jsonb_typeof(p_params -> 'page_number') IS DISTINCT FROM 'number' THEN
            RAISE EXCEPTION 'op_begin_read: read parameters refused'
                USING ERRCODE = 'invalid_parameter_value';
        END IF;
        IF ((p_params ->> 'tenant_id') ~* '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$') IS NOT TRUE
           OR (p_params ->> 'page_number') !~ '^[1-9][0-9]{0,8}$' THEN
            RAISE EXCEPTION 'op_begin_read: read parameters refused'
                USING ERRCODE = 'invalid_parameter_value';
        END IF;
        v_tenant      := (p_params ->> 'tenant_id')::uuid;
        v_page_number := (p_params ->> 'page_number')::integer;
        IF v_page_number > 5 THEN
            RAISE EXCEPTION 'op_begin_read: read parameters refused'
                USING ERRCODE = 'invalid_parameter_value';
        END IF;
        v_page_size := 12;
        v_bound := jsonb_build_object('tenant_id', v_tenant, 'page_number', v_page_number);
    ELSE
        -- (Two IFs, not a CASE inside the condition: PL/pgSQL ends an IF condition at the
        -- first THEN it reads, a CASE's included.)
        IF p_kind = 'tenants' THEN
            v_want := ARRAY['page_number', 'page_size', 'query'];
        ELSIF p_kind = 'operator_audit' THEN
            v_want := ARRAY['kind', 'page_number', 'page_size'];
        ELSE
            v_want := ARRAY['page_number', 'page_size'];
        END IF;
        IF v_keys IS DISTINCT FROM v_want
           OR jsonb_typeof(p_params -> 'page_number') IS DISTINCT FROM 'number'
           OR jsonb_typeof(p_params -> 'page_size') IS DISTINCT FROM 'number' THEN
            RAISE EXCEPTION 'op_begin_read: read parameters refused'
                USING ERRCODE = 'invalid_parameter_value';
        END IF;
        -- Plain positive integers only: page_number 1..999999999, page_size 1..200 (the
        -- LIMIT ceiling of ADR 0021 §2 iii, and operator_audit_log's own CHECK).
        IF (p_params ->> 'page_number') !~ '^[1-9][0-9]{0,8}$'
           OR (p_params ->> 'page_size') !~ '^[1-9][0-9]{0,2}$' THEN
            RAISE EXCEPTION 'op_begin_read: read parameters refused'
                USING ERRCODE = 'invalid_parameter_value';
        END IF;
        v_page_number := (p_params ->> 'page_number')::integer;
        v_page_size   := (p_params ->> 'page_size')::integer;
        IF v_page_size > 200 THEN
            RAISE EXCEPTION 'op_begin_read: read parameters refused'
                USING ERRCODE = 'invalid_parameter_value';
        END IF;
        IF p_kind = 'tenants' THEN
            IF jsonb_typeof(p_params -> 'query') IS DISTINCT FROM 'string' THEN
                RAISE EXCEPTION 'op_begin_read: read parameters refused'
                    USING ERRCODE = 'invalid_parameter_value';
            END IF;
            v_query := p_params ->> 'query';
            IF char_length(v_query) > 254 THEN
                RAISE EXCEPTION 'op_begin_read: read parameters refused'
                    USING ERRCODE = 'invalid_parameter_value';
            END IF;
            v_bound := jsonb_build_object('page_number', v_page_number, 'page_size', v_page_size,
                                          'query', v_query);
            -- The search CLASS (section 3's rules, in their order).
            IF v_query = '' THEN
                v_detail := jsonb_build_object('search', 'none');
            ELSIF v_query ~* '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$' THEN
                v_detail := jsonb_build_object('search', 'id');
            ELSIF strpos(v_query, '@') > 0 THEN
                v_detail := jsonb_build_object('search', 'address');
            ELSE
                v_detail := jsonb_build_object('search', 'text');
            END IF;
        ELSIF p_kind = 'operator_audit' THEN
            -- The log's page bound and the kind filter: '' or a member of the audit kind set.
            IF v_page_number > 1000 THEN
                RAISE EXCEPTION 'op_begin_read: read parameters refused'
                    USING ERRCODE = 'invalid_parameter_value';
            END IF;
            IF jsonb_typeof(p_params -> 'kind') IS DISTINCT FROM 'string' THEN
                RAISE EXCEPTION 'op_begin_read: read parameters refused'
                    USING ERRCODE = 'invalid_parameter_value';
            END IF;
            v_filter := p_params ->> 'kind';
            IF v_filter <> '' AND v_filter NOT IN ('login_failed', 'unknown_email', 'totp_failed', 'locked',
                                                   'enrollment_failed', 'password_ok', 'login', 'enrollment',
                                                   'logout', 'read', 'legal_publish', 'operator_created',
                                                   'operator_mfa_reset', 'operator_disabled', 'tenant_vat_checked',
                                                   'tenant_api_enabled', 'tenant_api_disabled',
                                                   'holding_created', 'holding_member_added',
                                                   'holding_member_removed', 'tenant_suspended',
                                                   'tenant_reinstated', 'oauth_client_registered',
                                                   'oauth_client_secret_rotated',
                                                   'oauth_client_redirects_changed',
                                                   'oauth_client_disabled', 'rms_connected_set',
                                                   'rms_connected_cleared',
                                                   'feed_corrections_opened',
                                                   'feed_corrections_closed',
                                                   'oauth_client_scopes_changed') THEN
                RAISE EXCEPTION 'op_begin_read: read parameters refused'
                    USING ERRCODE = 'invalid_parameter_value';
            END IF;
            v_bound := jsonb_build_object('kind', v_filter, 'page_number', v_page_number,
                                          'page_size', v_page_size);
            IF v_filter = '' THEN
                v_detail := jsonb_build_object('filter', 'all');
            ELSE
                v_detail := jsonb_build_object('filter', v_filter);
            END IF;
        ELSE
            v_bound := jsonb_build_object('page_number', v_page_number, 'page_size', v_page_size);
        END IF;
    END IF;

    v_ticket := encode(sha256(uuid_send(pg_catalog.gen_random_uuid())
                              || uuid_send(pg_catalog.gen_random_uuid())
                              || uuid_send(pg_catalog.gen_random_uuid())), 'hex');

    BEGIN
        WITH audit AS (
            INSERT INTO public.operator_audit_log (kind, session_id, actor_admin_id, target_tenant_id,
                                                   target_scope, page_number, page_size, detail)
            VALUES ('read', v_session, v_admin, v_tenant, p_kind, v_page_number, v_page_size, v_detail)
            RETURNING id
        )
        INSERT INTO public.operator_read_tickets (ticket_hash, session_id, kind, target_tenant_id,
                                                  audit_id, expires_at)
        SELECT encode(sha256(convert_to(v_ticket || v_bound::text, 'UTF8')), 'hex'),
               v_session, p_kind, v_tenant, audit.id, clock_timestamp() + interval '30 seconds'
          FROM audit;

        GET DIAGNOSTICS v_rows = ROW_COUNT;
    EXCEPTION
        WHEN integrity_constraint_violation THEN
            GET STACKED DIAGNOSTICS v_constraint = CONSTRAINT_NAME,
                                    v_state      = RETURNED_SQLSTATE;
            RAISE LOG 'op_begin_read: a write failed constraint "%" (SQLSTATE %); refused',
                v_constraint, v_state;
            v_rows := 0;
    END;

    IF v_rows <> 1 THEN
        RAISE EXCEPTION 'op_begin_read: read refused'
            USING ERRCODE = 'invalid_authorization_specification';
    END IF;

    RETURN v_ticket;
END;
$$;
-- +goose StatementEnd
-- CREATE OR REPLACE keeps the owner and the ACL; they are written again so this file, read
-- alone, shows the whole contract of the function it (re)defines (ADR 0021 §2 vi).
ALTER FUNCTION public.op_begin_read(text, text, jsonb) OWNER TO tappa_opdefiner;
REVOKE ALL ON FUNCTION public.op_begin_read(text, text, jsonb) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION public.op_begin_read(text, text, jsonb) TO tappa_operator;

-- op_read_audit: 00166's body, the new kind in the filter's list and its row recognised by its shape.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION public.op_read_audit(p_session text, p_ticket text, p_kind text,
                                     p_page_number integer, p_page_size integer)
    RETURNS TABLE (audit_id uuid, at timestamptz, kind text, session_id uuid,
                   actor_admin_id uuid, actor_name text,
                   target_admin_id uuid, target_admin_name text,
                   target_tenant_id uuid, target_tenant_name text,
                   target_scope text, page_number integer, page_size integer,
                   search_class text, filter_kind text, legal_slug text, legal_bytes integer,
                   detail_recognised boolean)
    LANGUAGE plpgsql
    VOLATILE
    SECURITY DEFINER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_session uuid;
    v_admin   uuid;
    v_limit   integer;
BEGIN
    SELECT t.session_id, t.admin_id
      INTO v_session, v_admin
      FROM public.op_touch_session(p_session) AS t;

    UPDATE public.operator_read_tickets AS k
       SET consumed_at = clock_timestamp()
     WHERE k.ticket_hash = encode(sha256(convert_to(
               p_ticket || jsonb_build_object('kind', p_kind,
                                              'page_number', p_page_number,
                                              'page_size', p_page_size)::text,
               'UTF8')), 'hex')
       AND k.session_id = v_session
       AND k.kind = 'operator_audit'
       AND k.consumed_at IS NULL
       AND k.expires_at > clock_timestamp()
       AND pg_xact_status(k.created_xact) = 'committed';

    IF NOT FOUND THEN
        RAISE EXCEPTION 'op_read_audit: read refused'
            USING ERRCODE = 'invalid_authorization_specification';
    END IF;

    v_limit := least(p_page_size, 200);

    RETURN QUERY
        WITH page AS (
            SELECT l.id, l.at, l.kind, l.session_id, l.actor_admin_id, l.target_admin_id,
                   l.target_tenant_id, l.target_scope, l.page_number, l.page_size, l.detail
              FROM public.operator_audit_log AS l
             WHERE p_kind = '' OR l.kind = p_kind
             ORDER BY l.at DESC, l.id DESC
             LIMIT v_limit
            OFFSET (least(p_page_number, 1000) - 1)::bigint * v_limit
        ), shaped AS (
            SELECT p.*,
                   coalesce(CASE
                       WHEN jsonb_typeof(p.detail) IS DISTINCT FROM 'object' THEN false
                       WHEN p.kind = 'read' AND p.target_scope = 'tenants' THEN
                            p.detail ? 'search' AND (p.detail - 'search') = '{}'::jsonb
                            AND jsonb_typeof(p.detail -> 'search') = 'string'
                            AND (p.detail ->> 'search') IN ('none', 'text', 'address', 'id')
                       WHEN p.kind = 'read' AND p.target_scope = 'operator_audit' THEN
                            p.detail ? 'filter' AND (p.detail - 'filter') = '{}'::jsonb
                            AND jsonb_typeof(p.detail -> 'filter') = 'string'
                            AND (p.detail ->> 'filter') IN ('all', 'login_failed', 'unknown_email',
                                                            'totp_failed', 'locked', 'enrollment_failed',
                                                            'password_ok', 'login', 'enrollment',
                                                            'logout', 'read', 'legal_publish',
                                                            'operator_created', 'operator_mfa_reset',
                                                            'operator_disabled', 'tenant_vat_checked',
                                                            'tenant_api_enabled', 'tenant_api_disabled',
                                                            'holding_created', 'holding_member_added',
                                                            'holding_member_removed', 'tenant_suspended',
                                                            'tenant_reinstated', 'oauth_client_registered',
                                                            'oauth_client_secret_rotated',
                                                            'oauth_client_redirects_changed',
                                                            'oauth_client_disabled', 'rms_connected_set',
                                                            'rms_connected_cleared',
                                                            'feed_corrections_opened',
                                                            'feed_corrections_closed',
                                                            'oauth_client_scopes_changed')
                       WHEN p.kind = 'read' THEN
                            p.target_scope IN ('legal_versions', 'tenant_detail', 'tenant_plaques', 'tenant_billing',
                                                'tenant_vat', 'holdings', 'oauth_clients')
                            AND p.detail = '{}'::jsonb
                       WHEN p.kind = 'legal_publish' THEN
                            p.target_scope IS NULL
                            AND p.detail ?& ARRAY['bytes', 'document_id', 'slug']
                            AND (p.detail - ARRAY['bytes', 'document_id', 'slug']) = '{}'::jsonb
                            AND jsonb_typeof(p.detail -> 'slug') = 'string'
                            AND (p.detail ->> 'slug') IN ('privacy', 'terms', 'imprint', 'cookies')
                            AND jsonb_typeof(p.detail -> 'document_id') = 'string'
                            AND (p.detail ->> 'document_id') ~ '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$'
                            AND jsonb_typeof(p.detail -> 'bytes') = 'number'
                            AND CASE WHEN (p.detail ->> 'bytes') ~ '^[1-9][0-9]{0,5}$'
                                     THEN (p.detail ->> 'bytes')::integer <= 262144
                                     ELSE false
                                END
                       WHEN p.kind IN ('holding_created', 'holding_member_added', 'holding_member_removed') THEN
                            p.target_scope IS NULL
                            AND p.detail ? 'holding_id' AND (p.detail - 'holding_id') = '{}'::jsonb
                            AND jsonb_typeof(p.detail -> 'holding_id') = 'string'
                            AND (p.detail ->> 'holding_id') ~ '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$'
                       WHEN p.kind IN ('oauth_client_registered', 'oauth_client_secret_rotated',
                                       'oauth_client_redirects_changed', 'oauth_client_disabled') THEN
                            p.target_scope IS NULL
                            AND p.detail ? 'client_id' AND (p.detail - 'client_id') = '{}'::jsonb
                            AND jsonb_typeof(p.detail -> 'client_id') = 'string'
                            AND (p.detail ->> 'client_id') ~ '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$'
                       WHEN p.kind = 'oauth_client_scopes_changed' THEN
                            p.target_scope IS NULL
                            AND p.detail ?& ARRAY['after', 'before', 'client_id']
                            AND (p.detail - 'after' - 'before' - 'client_id') = '{}'::jsonb
                            AND jsonb_typeof(p.detail -> 'client_id') = 'string'
                            AND (p.detail ->> 'client_id') ~ '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$'
                            AND jsonb_typeof(p.detail -> 'before') IN ('array', 'null')
                            AND jsonb_typeof(p.detail -> 'after') = 'array'
                       ELSE p.target_scope IS NULL AND p.detail = '{}'::jsonb
                   END, false) AS recognised
              FROM page AS p
        )
        SELECT s.id, s.at, s.kind, s.session_id,
               s.actor_admin_id, actor_row.display_name,
               s.target_admin_id, target_row.display_name,
               s.target_tenant_id, tenant_row.name,
               CASE WHEN s.target_scope IN ('legal_versions', 'tenants', 'tenant_detail',
                                            'tenant_plaques', 'operator_audit', 'tenant_billing',
                                            'tenant_vat', 'holdings', 'oauth_clients')
                    THEN s.target_scope END,
               s.page_number, s.page_size,
               CASE WHEN s.recognised AND s.kind = 'read' AND s.target_scope = 'tenants'
                    THEN s.detail ->> 'search' END,
               CASE WHEN s.recognised AND s.kind = 'read' AND s.target_scope = 'operator_audit'
                    THEN s.detail ->> 'filter' END,
               CASE WHEN s.recognised AND s.kind = 'legal_publish'
                    THEN s.detail ->> 'slug' END,
               CASE WHEN s.recognised AND s.kind = 'legal_publish'
                    THEN (s.detail ->> 'bytes')::integer END,
               s.recognised
          FROM shaped AS s
          LEFT JOIN public.platform_admins AS actor_row ON actor_row.id = s.actor_admin_id
          LEFT JOIN public.platform_admins AS target_row ON target_row.id = s.target_admin_id
          LEFT JOIN public.tenants AS tenant_row ON tenant_row.id = s.target_tenant_id
         ORDER BY s.at DESC, s.id DESC;
END;
$$;
-- +goose StatementEnd
ALTER FUNCTION public.op_read_audit(text, text, text, integer, integer) OWNER TO tappa_opdefiner;
REVOKE ALL ON FUNCTION public.op_read_audit(text, text, text, integer, integer) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION public.op_read_audit(text, text, text, integer, integer) TO tappa_operator;

-- resolve_oauth_token_by_hash: 00105's body, a token's scopes cut to its app's live allowed set.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION public.resolve_oauth_token_by_hash(p_token_hash text)
    RETURNS TABLE (
        tenant_id          uuid,
        token_id           uuid,
        kind               text,
        grant_id           uuid,
        client_id          uuid,
        token_scopes       text[],
        expires_at         timestamptz,
        used_at            timestamptz,
        token_revoked_at   timestamptz,
        grant_revoked_at   timestamptz,
        client_disabled_at timestamptz,
        api_enabled_at     timestamptz,
        api_code           text
    )
    LANGUAGE sql
    STABLE
    SECURITY DEFINER
    SET search_path = pg_catalog, pg_temp
AS $$
    SELECT k.tenant_id, k.id, k.kind, k.grant_id, g.client_id,
           CASE WHEN k.scopes IS NULL THEN NULL
                ELSE ARRAY(SELECT s.v FROM unnest(k.scopes) WITH ORDINALITY AS s(v, n)
                            WHERE s.v = ANY (c.allowed_scopes) ORDER BY s.n) END,
           k.expires_at, k.used_at,
           k.revoked_at, g.revoked_at, c.disabled_at, t.api_enabled_at, t.api_code
      FROM public.oauth_tokens AS k
      JOIN public.oauth_grants AS g ON g.id = k.grant_id AND g.tenant_id = k.tenant_id
      JOIN public.oauth_clients AS c ON c.id = g.client_id
      JOIN public.tenants AS t ON t.id = k.tenant_id
     WHERE k.token_hash = p_token_hash;
$$;
-- +goose StatementEnd
ALTER FUNCTION public.resolve_oauth_token_by_hash(text) OWNER TO tappa_resolver;
REVOKE ALL ON FUNCTION public.resolve_oauth_token_by_hash(text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION public.resolve_oauth_token_by_hash(text) TO tappa_app;

-- +goose Down
-- 🔴 A DOWN THAT WOULD NARROW A SET UNDER A ROW REFUSES (00112's form, the card's choice 12): while a unit row is
-- 'api' (a /v1 write's dated decision, which nothing could write back) or an app, a grant, a code or a token
-- carries one of the three scopes, this Down stops and changes nothing -- the CHECKs could not be added back over
-- them. The tables are LOCKED BEFORE THEY ARE LOOKED AT, in the Up's order. Only a role that sees every row may
-- judge "no such row" (00127's guard): the tables are FORCE RLS.
--
-- The CHECKs come back by 00104's and 00127's texts, VALID as they were; the functions by 00161's, 00166's, 00107's
-- and 00105's bodies, byte for byte; source's DEFAULT is 00127's 'panel'; op_set_oauth_client_scopes, its UPDATE and
-- its shape go; the audit kind CHECK is 00166's again, NOT VALID when a row of the new kind stays (00107's own
-- rule: the operator's record is append-only and outlives the writer).
SET LOCAL lock_timeout = '1s';

-- The runner first, before anything is locked or read (00166's order): a role that cannot lock the tables is told why.
-- +goose StatementBegin
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_roles
                    WHERE rolname = current_user AND (rolsuper OR rolbypassrls)) THEN
        RAISE EXCEPTION 'migration 00167 Down: the running role is neither superuser nor BYPASSRLS; under FORCE ROW LEVEL SECURITY it would see no row and narrow the sets unseen. Run the migrations as tappa_owner. Nothing was changed.'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
END
$$;
-- +goose StatementEnd

LOCK TABLE public.employee_unit_assignments, public.oauth_clients, public.oauth_grants, public.oauth_codes,
           public.oauth_tokens, public.operator_audit_log IN ACCESS EXCLUSIVE MODE;

-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM public.employee_unit_assignments WHERE source = 'api') THEN
        RAISE EXCEPTION 'migration 00167 Down: employee_unit_assignments holds a row written from /v1; the source set cannot narrow under it. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF EXISTS (SELECT 1 FROM public.oauth_clients
                WHERE allowed_scopes && '{employment:read,employment:write,manual-records:read}'::text[])
       OR EXISTS (SELECT 1 FROM public.oauth_grants
                   WHERE scopes && '{employment:read,employment:write,manual-records:read}'::text[])
       OR EXISTS (SELECT 1 FROM public.oauth_codes
                   WHERE scopes && '{employment:read,employment:write,manual-records:read}'::text[])
       OR EXISTS (SELECT 1 FROM public.oauth_tokens
                   WHERE scopes && '{employment:read,employment:write,manual-records:read}'::text[]) THEN
        RAISE EXCEPTION 'migration 00167 Down: an app, a grant, a code or a token carries employment:read, employment:write or manual-records:read; the scope set cannot narrow under it. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

DROP FUNCTION public.op_set_oauth_client_scopes(text, uuid, text[]);
REVOKE UPDATE (allowed_scopes) ON oauth_clients FROM tappa_opdefiner;
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION public.resolve_oauth_token_by_hash(p_token_hash text)
    RETURNS TABLE (
        tenant_id          uuid,
        token_id           uuid,
        kind               text,
        grant_id           uuid,
        client_id          uuid,
        token_scopes       text[],
        expires_at         timestamptz,
        used_at            timestamptz,
        token_revoked_at   timestamptz,
        grant_revoked_at   timestamptz,
        client_disabled_at timestamptz,
        api_enabled_at     timestamptz,
        api_code           text
    )
    LANGUAGE sql
    STABLE
    SECURITY DEFINER
    SET search_path = pg_catalog, pg_temp
AS $$
    SELECT k.tenant_id, k.id, k.kind, k.grant_id, g.client_id, k.scopes, k.expires_at, k.used_at,
           k.revoked_at, g.revoked_at, c.disabled_at, t.api_enabled_at, t.api_code
      FROM public.oauth_tokens AS k
      JOIN public.oauth_grants AS g ON g.id = k.grant_id AND g.tenant_id = k.tenant_id
      JOIN public.oauth_clients AS c ON c.id = g.client_id
      JOIN public.tenants AS t ON t.id = k.tenant_id
     WHERE k.token_hash = p_token_hash;
$$;
-- +goose StatementEnd
ALTER FUNCTION public.resolve_oauth_token_by_hash(text) OWNER TO tappa_resolver;
REVOKE ALL ON FUNCTION public.resolve_oauth_token_by_hash(text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION public.resolve_oauth_token_by_hash(text) TO tappa_app;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION public.op_read_audit(p_session text, p_ticket text, p_kind text,
                                     p_page_number integer, p_page_size integer)
    RETURNS TABLE (audit_id uuid, at timestamptz, kind text, session_id uuid,
                   actor_admin_id uuid, actor_name text,
                   target_admin_id uuid, target_admin_name text,
                   target_tenant_id uuid, target_tenant_name text,
                   target_scope text, page_number integer, page_size integer,
                   search_class text, filter_kind text, legal_slug text, legal_bytes integer,
                   detail_recognised boolean)
    LANGUAGE plpgsql
    VOLATILE
    SECURITY DEFINER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_session uuid;
    v_admin   uuid;
    v_limit   integer;
BEGIN
    SELECT t.session_id, t.admin_id
      INTO v_session, v_admin
      FROM public.op_touch_session(p_session) AS t;

    UPDATE public.operator_read_tickets AS k
       SET consumed_at = clock_timestamp()
     WHERE k.ticket_hash = encode(sha256(convert_to(
               p_ticket || jsonb_build_object('kind', p_kind,
                                              'page_number', p_page_number,
                                              'page_size', p_page_size)::text,
               'UTF8')), 'hex')
       AND k.session_id = v_session
       AND k.kind = 'operator_audit'
       AND k.consumed_at IS NULL
       AND k.expires_at > clock_timestamp()
       AND pg_xact_status(k.created_xact) = 'committed';

    IF NOT FOUND THEN
        RAISE EXCEPTION 'op_read_audit: read refused'
            USING ERRCODE = 'invalid_authorization_specification';
    END IF;

    v_limit := least(p_page_size, 200);

    RETURN QUERY
        WITH page AS (
            SELECT l.id, l.at, l.kind, l.session_id, l.actor_admin_id, l.target_admin_id,
                   l.target_tenant_id, l.target_scope, l.page_number, l.page_size, l.detail
              FROM public.operator_audit_log AS l
             WHERE p_kind = '' OR l.kind = p_kind
             ORDER BY l.at DESC, l.id DESC
             LIMIT v_limit
            OFFSET (least(p_page_number, 1000) - 1)::bigint * v_limit
        ), shaped AS (
            SELECT p.*,
                   coalesce(CASE
                       WHEN jsonb_typeof(p.detail) IS DISTINCT FROM 'object' THEN false
                       WHEN p.kind = 'read' AND p.target_scope = 'tenants' THEN
                            p.detail ? 'search' AND (p.detail - 'search') = '{}'::jsonb
                            AND jsonb_typeof(p.detail -> 'search') = 'string'
                            AND (p.detail ->> 'search') IN ('none', 'text', 'address', 'id')
                       WHEN p.kind = 'read' AND p.target_scope = 'operator_audit' THEN
                            p.detail ? 'filter' AND (p.detail - 'filter') = '{}'::jsonb
                            AND jsonb_typeof(p.detail -> 'filter') = 'string'
                            AND (p.detail ->> 'filter') IN ('all', 'login_failed', 'unknown_email',
                                                            'totp_failed', 'locked', 'enrollment_failed',
                                                            'password_ok', 'login', 'enrollment',
                                                            'logout', 'read', 'legal_publish',
                                                            'operator_created', 'operator_mfa_reset',
                                                            'operator_disabled', 'tenant_vat_checked',
                                                            'tenant_api_enabled', 'tenant_api_disabled',
                                                            'holding_created', 'holding_member_added',
                                                            'holding_member_removed', 'tenant_suspended',
                                                            'tenant_reinstated', 'oauth_client_registered',
                                                            'oauth_client_secret_rotated',
                                                            'oauth_client_redirects_changed',
                                                            'oauth_client_disabled', 'rms_connected_set',
                                                            'rms_connected_cleared',
                                                            'feed_corrections_opened',
                                                            'feed_corrections_closed')
                       WHEN p.kind = 'read' THEN
                            p.target_scope IN ('legal_versions', 'tenant_detail', 'tenant_plaques', 'tenant_billing',
                                                'tenant_vat', 'holdings', 'oauth_clients')
                            AND p.detail = '{}'::jsonb
                       WHEN p.kind = 'legal_publish' THEN
                            p.target_scope IS NULL
                            AND p.detail ?& ARRAY['bytes', 'document_id', 'slug']
                            AND (p.detail - ARRAY['bytes', 'document_id', 'slug']) = '{}'::jsonb
                            AND jsonb_typeof(p.detail -> 'slug') = 'string'
                            AND (p.detail ->> 'slug') IN ('privacy', 'terms', 'imprint', 'cookies')
                            AND jsonb_typeof(p.detail -> 'document_id') = 'string'
                            AND (p.detail ->> 'document_id') ~ '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$'
                            AND jsonb_typeof(p.detail -> 'bytes') = 'number'
                            AND CASE WHEN (p.detail ->> 'bytes') ~ '^[1-9][0-9]{0,5}$'
                                     THEN (p.detail ->> 'bytes')::integer <= 262144
                                     ELSE false
                                END
                       WHEN p.kind IN ('holding_created', 'holding_member_added', 'holding_member_removed') THEN
                            p.target_scope IS NULL
                            AND p.detail ? 'holding_id' AND (p.detail - 'holding_id') = '{}'::jsonb
                            AND jsonb_typeof(p.detail -> 'holding_id') = 'string'
                            AND (p.detail ->> 'holding_id') ~ '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$'
                       WHEN p.kind IN ('oauth_client_registered', 'oauth_client_secret_rotated',
                                       'oauth_client_redirects_changed', 'oauth_client_disabled') THEN
                            p.target_scope IS NULL
                            AND p.detail ? 'client_id' AND (p.detail - 'client_id') = '{}'::jsonb
                            AND jsonb_typeof(p.detail -> 'client_id') = 'string'
                            AND (p.detail ->> 'client_id') ~ '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$'
                       ELSE p.target_scope IS NULL AND p.detail = '{}'::jsonb
                   END, false) AS recognised
              FROM page AS p
        )
        SELECT s.id, s.at, s.kind, s.session_id,
               s.actor_admin_id, actor_row.display_name,
               s.target_admin_id, target_row.display_name,
               s.target_tenant_id, tenant_row.name,
               CASE WHEN s.target_scope IN ('legal_versions', 'tenants', 'tenant_detail',
                                            'tenant_plaques', 'operator_audit', 'tenant_billing',
                                            'tenant_vat', 'holdings', 'oauth_clients')
                    THEN s.target_scope END,
               s.page_number, s.page_size,
               CASE WHEN s.recognised AND s.kind = 'read' AND s.target_scope = 'tenants'
                    THEN s.detail ->> 'search' END,
               CASE WHEN s.recognised AND s.kind = 'read' AND s.target_scope = 'operator_audit'
                    THEN s.detail ->> 'filter' END,
               CASE WHEN s.recognised AND s.kind = 'legal_publish'
                    THEN s.detail ->> 'slug' END,
               CASE WHEN s.recognised AND s.kind = 'legal_publish'
                    THEN (s.detail ->> 'bytes')::integer END,
               s.recognised
          FROM shaped AS s
          LEFT JOIN public.platform_admins AS actor_row ON actor_row.id = s.actor_admin_id
          LEFT JOIN public.platform_admins AS target_row ON target_row.id = s.target_admin_id
          LEFT JOIN public.tenants AS tenant_row ON tenant_row.id = s.target_tenant_id
         ORDER BY s.at DESC, s.id DESC;
END;
$$;
-- +goose StatementEnd
ALTER FUNCTION public.op_read_audit(text, text, text, integer, integer) OWNER TO tappa_opdefiner;
REVOKE ALL ON FUNCTION public.op_read_audit(text, text, text, integer, integer) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION public.op_read_audit(text, text, text, integer, integer) TO tappa_operator;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION public.op_begin_read(p_session text, p_kind text, p_params jsonb)
    RETURNS text
    LANGUAGE plpgsql
    VOLATILE
    SECURITY DEFINER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_session     uuid;
    v_admin       uuid;
    v_keys        text[];
    v_want        text[];
    v_page_number integer;
    v_page_size   integer;
    v_query       text;
    v_filter      text;
    v_tenant      uuid;
    v_detail      jsonb := '{}'::jsonb;
    v_bound       jsonb;
    v_ticket      text;
    v_rows        bigint;
    v_constraint  text;
    v_state       text;
BEGIN
    SELECT t.session_id, t.admin_id
      INTO v_session, v_admin
      FROM public.op_touch_session(p_session) AS t;

    -- Nested rather than one OR chain: SQL does not promise to evaluate OR's arms in
    -- order, jsonb_object_keys on a non-object raises instead of answering false, and a
    -- NULL arm would turn the whole condition NULL -- which IF reads as false.
    IF p_kind IS NULL OR p_kind NOT IN ('legal_versions', 'tenants', 'tenant_detail', 'tenant_plaques', 'operator_audit', 'tenant_billing', 'tenant_vat', 'holdings', 'oauth_clients') THEN
        RAISE EXCEPTION 'op_begin_read: read parameters refused'
            USING ERRCODE = 'invalid_parameter_value';
    END IF;
    IF jsonb_typeof(p_params) IS DISTINCT FROM 'object' THEN
        RAISE EXCEPTION 'op_begin_read: read parameters refused'
            USING ERRCODE = 'invalid_parameter_value';
    END IF;
    v_keys := (SELECT array_agg(k.key ORDER BY k.key) FROM jsonb_object_keys(p_params) AS k(key));

    IF p_kind IN ('tenant_detail', 'tenant_plaques', 'tenant_vat') THEN
        IF v_keys IS DISTINCT FROM ARRAY['tenant_id']
           OR jsonb_typeof(p_params -> 'tenant_id') IS DISTINCT FROM 'string' THEN
            RAISE EXCEPTION 'op_begin_read: read parameters refused'
                USING ERRCODE = 'invalid_parameter_value';
        END IF;
        IF ((p_params ->> 'tenant_id') ~* '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$') IS NOT TRUE THEN
            RAISE EXCEPTION 'op_begin_read: read parameters refused'
                USING ERRCODE = 'invalid_parameter_value';
        END IF;
        v_tenant := (p_params ->> 'tenant_id')::uuid;
        v_bound := jsonb_build_object('tenant_id', v_tenant);
    ELSIF p_kind = 'tenant_billing' THEN
        -- One tenant and a page of twelve local months: EXACTLY {tenant_id, page_number},
        -- the page 1..5 (sixty months).
        IF v_keys IS DISTINCT FROM ARRAY['page_number', 'tenant_id']
           OR jsonb_typeof(p_params -> 'tenant_id') IS DISTINCT FROM 'string'
           OR jsonb_typeof(p_params -> 'page_number') IS DISTINCT FROM 'number' THEN
            RAISE EXCEPTION 'op_begin_read: read parameters refused'
                USING ERRCODE = 'invalid_parameter_value';
        END IF;
        IF ((p_params ->> 'tenant_id') ~* '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$') IS NOT TRUE
           OR (p_params ->> 'page_number') !~ '^[1-9][0-9]{0,8}$' THEN
            RAISE EXCEPTION 'op_begin_read: read parameters refused'
                USING ERRCODE = 'invalid_parameter_value';
        END IF;
        v_tenant      := (p_params ->> 'tenant_id')::uuid;
        v_page_number := (p_params ->> 'page_number')::integer;
        IF v_page_number > 5 THEN
            RAISE EXCEPTION 'op_begin_read: read parameters refused'
                USING ERRCODE = 'invalid_parameter_value';
        END IF;
        v_page_size := 12;
        v_bound := jsonb_build_object('tenant_id', v_tenant, 'page_number', v_page_number);
    ELSE
        -- (Two IFs, not a CASE inside the condition: PL/pgSQL ends an IF condition at the
        -- first THEN it reads, a CASE's included.)
        IF p_kind = 'tenants' THEN
            v_want := ARRAY['page_number', 'page_size', 'query'];
        ELSIF p_kind = 'operator_audit' THEN
            v_want := ARRAY['kind', 'page_number', 'page_size'];
        ELSE
            v_want := ARRAY['page_number', 'page_size'];
        END IF;
        IF v_keys IS DISTINCT FROM v_want
           OR jsonb_typeof(p_params -> 'page_number') IS DISTINCT FROM 'number'
           OR jsonb_typeof(p_params -> 'page_size') IS DISTINCT FROM 'number' THEN
            RAISE EXCEPTION 'op_begin_read: read parameters refused'
                USING ERRCODE = 'invalid_parameter_value';
        END IF;
        -- Plain positive integers only: page_number 1..999999999, page_size 1..200 (the
        -- LIMIT ceiling of ADR 0021 §2 iii, and operator_audit_log's own CHECK).
        IF (p_params ->> 'page_number') !~ '^[1-9][0-9]{0,8}$'
           OR (p_params ->> 'page_size') !~ '^[1-9][0-9]{0,2}$' THEN
            RAISE EXCEPTION 'op_begin_read: read parameters refused'
                USING ERRCODE = 'invalid_parameter_value';
        END IF;
        v_page_number := (p_params ->> 'page_number')::integer;
        v_page_size   := (p_params ->> 'page_size')::integer;
        IF v_page_size > 200 THEN
            RAISE EXCEPTION 'op_begin_read: read parameters refused'
                USING ERRCODE = 'invalid_parameter_value';
        END IF;
        IF p_kind = 'tenants' THEN
            IF jsonb_typeof(p_params -> 'query') IS DISTINCT FROM 'string' THEN
                RAISE EXCEPTION 'op_begin_read: read parameters refused'
                    USING ERRCODE = 'invalid_parameter_value';
            END IF;
            v_query := p_params ->> 'query';
            IF char_length(v_query) > 254 THEN
                RAISE EXCEPTION 'op_begin_read: read parameters refused'
                    USING ERRCODE = 'invalid_parameter_value';
            END IF;
            v_bound := jsonb_build_object('page_number', v_page_number, 'page_size', v_page_size,
                                          'query', v_query);
            -- The search CLASS (section 3's rules, in their order).
            IF v_query = '' THEN
                v_detail := jsonb_build_object('search', 'none');
            ELSIF v_query ~* '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$' THEN
                v_detail := jsonb_build_object('search', 'id');
            ELSIF strpos(v_query, '@') > 0 THEN
                v_detail := jsonb_build_object('search', 'address');
            ELSE
                v_detail := jsonb_build_object('search', 'text');
            END IF;
        ELSIF p_kind = 'operator_audit' THEN
            -- The log's page bound and the kind filter: '' or a member of the audit kind set.
            IF v_page_number > 1000 THEN
                RAISE EXCEPTION 'op_begin_read: read parameters refused'
                    USING ERRCODE = 'invalid_parameter_value';
            END IF;
            IF jsonb_typeof(p_params -> 'kind') IS DISTINCT FROM 'string' THEN
                RAISE EXCEPTION 'op_begin_read: read parameters refused'
                    USING ERRCODE = 'invalid_parameter_value';
            END IF;
            v_filter := p_params ->> 'kind';
            IF v_filter <> '' AND v_filter NOT IN ('login_failed', 'unknown_email', 'totp_failed', 'locked',
                                                   'enrollment_failed', 'password_ok', 'login', 'enrollment',
                                                   'logout', 'read', 'legal_publish', 'operator_created',
                                                   'operator_mfa_reset', 'operator_disabled', 'tenant_vat_checked',
                                                   'tenant_api_enabled', 'tenant_api_disabled',
                                                   'holding_created', 'holding_member_added',
                                                   'holding_member_removed', 'tenant_suspended',
                                                   'tenant_reinstated', 'oauth_client_registered',
                                                   'oauth_client_secret_rotated',
                                                   'oauth_client_redirects_changed',
                                                   'oauth_client_disabled', 'rms_connected_set',
                                                   'rms_connected_cleared',
                                                   'feed_corrections_opened',
                                                   'feed_corrections_closed') THEN
                RAISE EXCEPTION 'op_begin_read: read parameters refused'
                    USING ERRCODE = 'invalid_parameter_value';
            END IF;
            v_bound := jsonb_build_object('kind', v_filter, 'page_number', v_page_number,
                                          'page_size', v_page_size);
            IF v_filter = '' THEN
                v_detail := jsonb_build_object('filter', 'all');
            ELSE
                v_detail := jsonb_build_object('filter', v_filter);
            END IF;
        ELSE
            v_bound := jsonb_build_object('page_number', v_page_number, 'page_size', v_page_size);
        END IF;
    END IF;

    v_ticket := encode(sha256(uuid_send(pg_catalog.gen_random_uuid())
                              || uuid_send(pg_catalog.gen_random_uuid())
                              || uuid_send(pg_catalog.gen_random_uuid())), 'hex');

    BEGIN
        WITH audit AS (
            INSERT INTO public.operator_audit_log (kind, session_id, actor_admin_id, target_tenant_id,
                                                   target_scope, page_number, page_size, detail)
            VALUES ('read', v_session, v_admin, v_tenant, p_kind, v_page_number, v_page_size, v_detail)
            RETURNING id
        )
        INSERT INTO public.operator_read_tickets (ticket_hash, session_id, kind, target_tenant_id,
                                                  audit_id, expires_at)
        SELECT encode(sha256(convert_to(v_ticket || v_bound::text, 'UTF8')), 'hex'),
               v_session, p_kind, v_tenant, audit.id, clock_timestamp() + interval '30 seconds'
          FROM audit;

        GET DIAGNOSTICS v_rows = ROW_COUNT;
    EXCEPTION
        WHEN integrity_constraint_violation THEN
            GET STACKED DIAGNOSTICS v_constraint = CONSTRAINT_NAME,
                                    v_state      = RETURNED_SQLSTATE;
            RAISE LOG 'op_begin_read: a write failed constraint "%" (SQLSTATE %); refused',
                v_constraint, v_state;
            v_rows := 0;
    END;

    IF v_rows <> 1 THEN
        RAISE EXCEPTION 'op_begin_read: read refused'
            USING ERRCODE = 'invalid_authorization_specification';
    END IF;

    RETURN v_ticket;
END;
$$;
-- +goose StatementEnd
-- CREATE OR REPLACE keeps the owner and the ACL; they are written again so this file, read
-- alone, shows the whole contract of the function it (re)defines (ADR 0021 §2 vi).
ALTER FUNCTION public.op_begin_read(text, text, jsonb) OWNER TO tappa_opdefiner;
REVOKE ALL ON FUNCTION public.op_begin_read(text, text, jsonb) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION public.op_begin_read(text, text, jsonb) TO tappa_operator;

ALTER TABLE operator_audit_log DROP CONSTRAINT operator_audit_log_oauth_client_scopes_shape;
ALTER TABLE operator_audit_log DROP CONSTRAINT operator_audit_log_kind_check;
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM public.operator_audit_log
                WHERE kind <> ALL (ARRAY['login_failed', 'unknown_email', 'totp_failed', 'locked',
                                         'enrollment_failed', 'password_ok', 'login', 'enrollment',
                                         'logout', 'read', 'legal_publish', 'operator_created',
                                         'operator_mfa_reset', 'operator_disabled', 'tenant_vat_checked', 'tenant_api_enabled',
                                         'tenant_api_disabled', 'holding_created', 'holding_member_added',
                                         'holding_member_removed', 'tenant_suspended', 'tenant_reinstated',
                                         'oauth_client_registered', 'oauth_client_secret_rotated',
                                         'oauth_client_redirects_changed', 'oauth_client_disabled',
                                         'rms_connected_set', 'rms_connected_cleared', 'feed_corrections_opened',
                                         'feed_corrections_closed'])) THEN
        ALTER TABLE public.operator_audit_log ADD CONSTRAINT operator_audit_log_kind_check
            CHECK (kind IN ('login_failed', 'unknown_email', 'totp_failed', 'locked',
                            'enrollment_failed', 'password_ok', 'login', 'enrollment',
                            'logout', 'read', 'legal_publish', 'operator_created',
                            'operator_mfa_reset', 'operator_disabled', 'tenant_vat_checked', 'tenant_api_enabled',
                            'tenant_api_disabled', 'holding_created', 'holding_member_added',
                            'holding_member_removed', 'tenant_suspended', 'tenant_reinstated',
                            'oauth_client_registered', 'oauth_client_secret_rotated',
                            'oauth_client_redirects_changed', 'oauth_client_disabled',
                            'rms_connected_set', 'rms_connected_cleared', 'feed_corrections_opened',
                            'feed_corrections_closed'))
            NOT VALID;
    ELSE
        ALTER TABLE public.operator_audit_log ADD CONSTRAINT operator_audit_log_kind_check
            CHECK (kind IN ('login_failed', 'unknown_email', 'totp_failed', 'locked',
                            'enrollment_failed', 'password_ok', 'login', 'enrollment',
                            'logout', 'read', 'legal_publish', 'operator_created',
                            'operator_mfa_reset', 'operator_disabled', 'tenant_vat_checked', 'tenant_api_enabled',
                            'tenant_api_disabled', 'holding_created', 'holding_member_added',
                            'holding_member_removed', 'tenant_suspended', 'tenant_reinstated',
                            'oauth_client_registered', 'oauth_client_secret_rotated',
                            'oauth_client_redirects_changed', 'oauth_client_disabled',
                            'rms_connected_set', 'rms_connected_cleared', 'feed_corrections_opened',
                            'feed_corrections_closed'));
    END IF;
END
$$;
-- +goose StatementEnd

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
                                          'punches:read'])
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
        AND allowed_scopes <@ '{timesheets:read,employees:read,employees:write,locations:write,punches:read}'::text[]);
ALTER TABLE public.oauth_grants
    DROP CONSTRAINT oauth_grants_scopes_shape,
    ADD CONSTRAINT oauth_grants_scopes_shape CHECK (
        array_ndims(scopes) = 1 AND cardinality(scopes) > 0
        AND array_position(scopes, NULL) IS NULL
        AND scopes <@ '{timesheets:read,employees:read,employees:write,locations:write,punches:read}'::text[]);
ALTER TABLE public.oauth_codes
    DROP CONSTRAINT oauth_codes_scopes_shape,
    ADD CONSTRAINT oauth_codes_scopes_shape CHECK (
        array_ndims(scopes) = 1 AND cardinality(scopes) > 0
        AND array_position(scopes, NULL) IS NULL
        AND scopes <@ '{timesheets:read,employees:read,employees:write,locations:write,punches:read}'::text[]);
ALTER TABLE public.oauth_tokens
    DROP CONSTRAINT oauth_tokens_scopes_shape,
    ADD CONSTRAINT oauth_tokens_scopes_shape CHECK (
        scopes IS NULL
        OR (array_ndims(scopes) = 1 AND cardinality(scopes) > 0
            AND array_position(scopes, NULL) IS NULL
            AND scopes <@ '{timesheets:read,employees:read,employees:write,locations:write,punches:read}'::text[]));

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION public.tappa_hr_unit_assignment_week_is_open()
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

ALTER TABLE public.employee_unit_assignments ALTER COLUMN source SET DEFAULT 'panel';
ALTER TABLE public.employee_unit_assignments
    DROP CONSTRAINT employee_unit_assignments_source_known,
    ADD CONSTRAINT employee_unit_assignments_source_known CHECK (source IN ('panel', 'backfill'));
