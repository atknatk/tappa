-- 00166 -- M17-42 (Phase F; ADR 0054): the CONNECTED BUSINESS's two operator-set facts on tenants --
-- rms_connected_at (the business takes its units and employment fields from its RMS; M17-43 reads it)
-- and feed_corrections_from (the versioned void feed's switch; M17-46 builds the feed on it) -- and
-- their only writers, op_set_rms_connected and op_set_feed_corrections, with the operator's trail.
--
-- NORMATIVE SOURCE: docs/plan/m17-ik.md, M17-42 ("Bagli isletmenin isareti -- iki ayri olgu") and
-- M17-46 section 3 ("Anahtar"); docs/adr/0054-rms-taptime-veri-sahipligi.md; the coordinator's scope
-- of 2026-12-24 (BOTH columns in this file, 00166; 00168 stays M17-46's for its feed); ADR 0021 §1-§3
-- (the op_* contract: tappa_opdefiner, op_touch_session first, the derived actor, one-phase writes,
-- void answers with no state oracle, one wall-clock read per call, constant messages, the integrity
-- catch) and its OP-15 note (the row lock's FOUND as the B14 form). The precedent is tenants'
-- api_enabled_at (00038:53) and its writers (00039, 00042); the newest shape of a tenant-changing
-- op_* is 00063's op_suspend_tenant, and of a migration that adds audit kinds 00107's.
--
-- 🔴 TWO COLUMNS ON tenants, BOTH NULL BY DEFAULT, AND ONE INVARIANT THE DATABASE KEEPS:
--   rms_connected_at       when the operator FIRST marked the business connected; NULL = not
--                          connected (every business today). A second "connect" keeps the first
--                          instant (coalesce, 00039's api_enabled_at rule).
--   feed_corrections_from  the instant the versioned void feed was opened; NULL = closed. Opening
--                          an open feed keeps its instant; opening a closed one takes the new
--                          instant -- "re-opening moves _from to the new moment" (M17-46 section 3:
--                          the voids written while it was closed never flow, a named cost).
--   tenants_feed_corrections_need_rms  CHECK (feed_corrections_from IS NULL OR rms_connected_at IS
--                          NOT NULL): the feed cannot be open on a business that is not connected.
--                          A CHECK, not a trigger: it binds EVERY writer, the owner included, in one
--                          row's own columns -- no read of another row, no function to keep in step.
-- No DEFAULT and no NOT NULL: adding the columns rewrites nothing. NO INDEX: nothing searches by
-- them (the readers find the business by its id), and an indexed column would decide HOT by the
-- previous state (00063's ADR 0025 §1 argument).
--
-- 🔴 tappa_app READS THE TWO COLUMNS AND CANNOT WRITE THEM -- api_enabled_at's precedent, measured:
-- 00038 added api_enabled_at with no grant to tappa_app, which reads it through 00001's table-level
-- SELECT on tenants (the /v1 gate reads it: db/queries/tenants.sql), and writes it through nothing
-- (its UPDATE on tenants is a COLUMN list -- 00024, 00064, 00116, 00117 -- and so is its INSERT --
-- 00016/00017). M17-43's endpoint will read rms_connected_at the same way. The precondition refuses a
-- cluster where a table-level UPDATE or INSERT on tenants reaches tappa_app, tappa_operator or one of
-- M11's three definers through any role they can use (00063's drift check): a column added later
-- falls under such a grant by itself and no column grant can narrow it. A customer that could write
-- rms_connected_at would switch on behaviour that is the operator's to switch on.
--
-- 🔴 THE TWO WRITES -- op_set_rms_connected(p_session, p_tenant_id, p_on) and
-- op_set_feed_corrections(p_session, p_tenant_id, p_on), RETURNS void -- in 00063's order:
--   1. the session through op_touch_session (28000 for a dead one); the actor is derived;
--   2. p_tenant_id NULL or p_on NULL: one constant 22023, no DETAIL, before anything is read;
--   3. THE LOCK FIRST: the tenant's row by its primary key alone, FOR NO KEY UPDATE, nothing of it
--      returned; FOUND says only that the tenant exists;
--   4. only IF FOUND: one clock read after the lock, then ONE UPDATE by the primary key whose WHERE
--      also carries the rule the write obeys, and the tenant's own audit_log row (K6) only when that
--      UPDATE wrote the row (its FOUND):
--        op_set_rms_connected  on   rms_connected_at = coalesce(rms_connected_at, now-read);
--                                   tenant row 'tenant.rms_connected_set'
--                              off  rms_connected_at = NULL, WHERE feed_corrections_from IS NULL;
--                                   tenant row 'tenant.rms_connected_cleared'
--        op_set_feed_corrections on feed_corrections_from = coalesce(feed_corrections_from,
--                                   now-read), WHERE rms_connected_at IS NOT NULL;
--                                   tenant row 'tenant.feed_corrections_opened'
--                              off  feed_corrections_from = NULL; tenant row
--                                   'tenant.feed_corrections_closed'
--      each tenant row is detail exactly {"actor_kind": "operator"}, `at` the same clock read;
--   5. on EVERY accepted call, outside the IF: the operator's row -- 'rms_connected_set' /
--      'rms_connected_cleared' / 'feed_corrections_opened' / 'feed_corrections_closed' -- naming the
--      session, the operator and the tenant, detail {} (operator_audit_log_rms_shape below);
--   6. a constraint that refuses 3-5 is caught (00027's pattern): one 22023, a LOG line with the
--      constraint's name and SQLSTATE only.
-- 🔴 "REFUSES" IS A WRITE THAT DOES NOT HAPPEN, NOT AN ERROR (ADR 0021 §2 v 7, B14). Opening the feed
-- of a business that is not connected, and clearing the connection of a business whose feed is open,
-- write NOTHING on the tenant -- no column, no tenant row -- and answer the same void as a write that
-- happened; the operator's row of the accepted call is written as on every call (it records the ask,
-- the tenant's row records the change -- 00042's op_enable_tenant_api refuses a peer's API code in
-- this same way). A raising refusal would answer, through a rolled-back savepoint, whether a business
-- is connected: the state oracle §2 v 7 forbids. What happened is read back through
-- op_read_tenant_detail (both columns at the end of its row) -- the operator screen says "not
-- opened" from that read.
-- 🔴 CLEARING WHILE THE FEED IS OPEN IS REFUSED (the coordinator's recommendation, taken): the
-- connection can be cleared only after the feed is closed. The alternative -- clearing both in one
-- call -- would close an RMS's correction feed as a side effect of another switch, with no
-- 'feed_corrections_closed' row to say so; refusing keeps each switch to its own row and the CHECK is
-- never what stops the call (a CHECK refusal would surface as 22023 -- a state oracle).
-- NOT BOUND TO A COMMITTED READ, NO HOLDING LOCK: as 00063's pair, these compare no caller value with
-- a stored one and nothing with a peer (ADR 0025 §2).
--
-- §4.5 -- CROSSED ON PURPOSE, IN THE ONE PLACE ADR 0021 ALLOWS. The functions belong to
-- tappa_opdefiner (NOLOGIN, BYPASSRLS): no row level security applies inside them. What stands
-- instead is `p_tenant_id` in every statement that names a tenant -- the locking read's WHERE, the
-- UPDATE's WHERE, the tenant row's tenant_id and the operator row's target_tenant_id.
--
-- WHAT IT DOES, IN ORDER:
--   0. lock_timeout 1 s, the FIRST statement (00054's rule): the ALTERs take ACCESS EXCLUSIVE on
--      tenants, which every request reads, and on operator_audit_log;
--   1. the precondition: 00026's role checks (as 00027-00107 repeat them); 00165's operator surface
--      (op_begin_read and op_read_audit as 00107 left them and op_read_tenant_detail as 00063 left it,
--      by owner and md5(prosrc); the detail's result columns; the audit kind CHECK by its whole text);
--      nothing this file creates yet; the definer's reach on tenants and audit_log exactly what
--      00029-00063 left, and no table-level write on tenants for tappa_app, tappa_operator or an M11
--      definer (00063's drift check);
--   2. tenants gains the two columns and their CHECK;
--   3. tappa_opdefiner gains SELECT and UPDATE on the two columns -- nothing else;
--   4. the four audit kinds and operator_audit_log_rms_shape;
--   5. op_begin_read REPLACED (00107's body, the four kinds in its filter list);
--   6. op_read_audit REPLACED (00107's body, the four kinds in its filter shape);
--   7. op_read_tenant_detail DROPPED and CREATED (00063's body, the two columns at the END);
--   8. op_set_rms_connected; 9. op_set_feed_corrections.
--
-- No table is created: no redline waiver, no new RLS, no sequence. tappa_app gains nothing;
-- tappa_operator gains EXECUTE on the two writes and keeps it on the re-created read, and no
-- privilege on any table. tappa_feedwriter gains nothing here: M17-46 grants it SELECT on
-- feed_corrections_from with the feed that reads it.
--
-- CLOCKS (ADR 0021 §2 vii): every instant either write stores is ONE clock_timestamp() read per
-- call, taken after the row lock. The operator row's `at` is 00033's trigger's.
--
-- SECRETS (ADR 0021 §3.5, CLAUDE.md §7): every RAISE EXCEPTION carries a constant message; the
-- formatted ones are the precondition's (role names) and the writes' LOG lines (a constraint name
-- and a SQLSTATE). No argument value reaches a message.

-- +goose Up
SET LOCAL lock_timeout = '1s';

-- ---------------------------------------------------------------------------
-- 1. PRECONDITION: the roles, 00165's operator surface, and the reach on tenants and audit_log.
-- ---------------------------------------------------------------------------
-- +goose StatementBegin
DO $$
DECLARE
    v_missing text;
BEGIN
    SELECT string_agg(r.name, ', ' ORDER BY r.name)
      INTO v_missing
      FROM unnest(ARRAY['tappa_operator', 'tappa_opdefiner']) AS r(name)
     WHERE NOT EXISTS (SELECT 1 FROM pg_catalog.pg_roles p WHERE p.rolname = r.name);
    IF v_missing IS NOT NULL THEN
        RAISE EXCEPTION 'migration 00166 (M17-42) needs the cluster role(s) % and deliberately does not create them. Run the one-time step in deploy/README.md, section "Operator roles (M10 OP-5)" (it applies the OPERATOR ROLES block of scripts/db-init/01-roles.sql), then migrate again. Nothing was changed.', v_missing
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;

    IF EXISTS (SELECT 1 FROM pg_catalog.pg_roles
                WHERE rolname = 'tappa_opdefiner'
                  AND (rolsuper OR NOT rolbypassrls OR rolcanlogin
                       OR rolcreaterole OR rolcreatedb OR rolreplication)) THEN
        RAISE EXCEPTION 'migration 00166 (M17-42): role tappa_opdefiner must be NOLOGIN NOSUPERUSER BYPASSRLS NOCREATEDB NOCREATEROLE NOREPLICATION. Re-run the OPERATOR ROLES block of scripts/db-init/01-roles.sql (deploy/README.md, section "Operator roles (M10 OP-5)"). Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;

    IF EXISTS (SELECT 1 FROM pg_catalog.pg_roles
                WHERE rolname = 'tappa_operator'
                  AND (rolsuper OR rolbypassrls OR rolcreaterole OR rolcreatedb
                       OR rolreplication)) THEN
        RAISE EXCEPTION 'migration 00166 (M17-42): role tappa_operator must be NOSUPERUSER NOBYPASSRLS NOCREATEDB NOCREATEROLE NOREPLICATION. Re-run the OPERATOR ROLES block of scripts/db-init/01-roles.sql (deploy/README.md, section "Operator roles (M10 OP-5)"). Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;

    IF EXISTS (SELECT 1 FROM pg_catalog.pg_auth_members m
                 JOIN pg_catalog.pg_roles r ON r.oid = m.roleid
                WHERE r.rolname = 'tappa_opdefiner' AND NOT (m.member = 'tappa_owner'::pg_catalog.regrole AND ((m.admin_option AND NOT m.inherit_option AND NOT m.set_option) OR (m.grantor = m.member AND NOT m.admin_option)))) THEN
        RAISE EXCEPTION 'migration 00166 (M17-42): role tappa_opdefiner has members; membership is one SET ROLE away from BYPASSRLS (ADR 0021 §1). Revoke them, then migrate again. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;

    IF EXISTS (SELECT 1 FROM pg_catalog.pg_auth_members m
                 JOIN pg_catalog.pg_roles r ON r.oid = m.member
                WHERE r.rolname = 'tappa_opdefiner') THEN
        RAISE EXCEPTION 'migration 00166 (M17-42): role tappa_opdefiner is a member of another role; the op_* owner must be a member of nothing, or its functions inherit that role''s privileges (ADR 0021 §1). Revoke that membership, then migrate again. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;

    IF EXISTS (SELECT 1 FROM pg_catalog.pg_auth_members m
                 JOIN pg_catalog.pg_roles r ON r.oid = m.member
                WHERE r.rolname = 'tappa_operator') THEN
        RAISE EXCEPTION 'migration 00166 (M17-42): role tappa_operator is a member of another role; it must be a member of nothing (ADR 0021 §1). Revoke that membership, then migrate again. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;

    IF EXISTS (SELECT 1 FROM pg_catalog.pg_auth_members m
                 JOIN pg_catalog.pg_roles r ON r.oid = m.roleid
                WHERE r.rolname = 'tappa_operator') THEN
        RAISE EXCEPTION 'migration 00166 (M17-42): role tappa_operator has members; a member inherits EXECUTE on every op_* (ADR 0021 §1). Revoke them, then migrate again. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;

    IF (SELECT pg_catalog.pg_get_userbyid(p.proowner) FROM pg_catalog.pg_proc p
         WHERE p.oid = pg_catalog.to_regprocedure('public.op_begin_read(text, text, jsonb)'))
           IS DISTINCT FROM 'tappa_opdefiner'
       OR (SELECT pg_catalog.pg_get_userbyid(p.proowner) FROM pg_catalog.pg_proc p
            WHERE p.oid = pg_catalog.to_regprocedure('public.op_read_audit(text, text, text, integer, integer)'))
           IS DISTINCT FROM 'tappa_opdefiner'
       OR (SELECT pg_catalog.pg_get_userbyid(p.proowner) FROM pg_catalog.pg_proc p
            WHERE p.oid = pg_catalog.to_regprocedure('public.op_read_tenant_detail(text, text, uuid)'))
           IS DISTINCT FROM 'tappa_opdefiner'
       OR pg_catalog.pg_get_function_result(pg_catalog.to_regprocedure('public.op_read_tenant_detail(text, text, uuid)'))
           IS DISTINCT FROM 'TABLE(tenant_id uuid, tenant_name text, created_at timestamp with time zone, plan text, business_type text, location_count bigint, active_employee_count bigint, active_plaque_count bigint, active_admin_count bigint, api_enabled_at timestamp with time zone, api_code text, suspended_at timestamp with time zone, suspension_reason text)'
       OR pg_catalog.to_regprocedure('public.op_set_rms_connected(text, uuid, boolean)') IS NOT NULL
       OR pg_catalog.to_regprocedure('public.op_set_feed_corrections(text, uuid, boolean)') IS NOT NULL
       OR EXISTS (SELECT 1 FROM pg_catalog.pg_attribute a
                   WHERE a.attrelid = 'public.tenants'::pg_catalog.regclass AND NOT a.attisdropped
                     AND a.attname IN ('rms_connected_at', 'feed_corrections_from'))
       OR EXISTS (SELECT 1 FROM pg_catalog.pg_constraint c
                   WHERE (c.conrelid = 'public.tenants'::pg_catalog.regclass
                          AND c.conname = 'tenants_feed_corrections_need_rms')
                      OR (c.conrelid = 'public.operator_audit_log'::pg_catalog.regclass
                          AND c.conname = 'operator_audit_log_rms_shape')) THEN
        RAISE EXCEPTION 'migration 00166 (M17-42) replaces op_begin_read, op_read_audit and op_read_tenant_detail as migrations 00107 and 00063 left them and adds the connected business''s two columns, and that state is not there (the three functions with their owner, 00063''s overview columns, none of this file''s columns, constraints or functions yet). Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;

    IF (SELECT pg_catalog.replace(pg_catalog.pg_get_constraintdef(c.oid), ' NOT VALID', '')
          FROM pg_catalog.pg_constraint c
         WHERE c.conrelid = 'public.operator_audit_log'::pg_catalog.regclass
           AND c.conname = 'operator_audit_log_kind_check')
         IS DISTINCT FROM 'CHECK ((kind = ANY (ARRAY[''login_failed''::text, ''unknown_email''::text, ''totp_failed''::text, ''locked''::text, ''enrollment_failed''::text, ''password_ok''::text, ''login''::text, ''enrollment''::text, ''logout''::text, ''read''::text, ''legal_publish''::text, ''operator_created''::text, ''operator_mfa_reset''::text, ''operator_disabled''::text, ''tenant_vat_checked''::text, ''tenant_api_enabled''::text, ''tenant_api_disabled''::text, ''holding_created''::text, ''holding_member_added''::text, ''holding_member_removed''::text, ''tenant_suspended''::text, ''tenant_reinstated''::text, ''oauth_client_registered''::text, ''oauth_client_secret_rotated''::text, ''oauth_client_redirects_changed''::text, ''oauth_client_disabled''::text])))' THEN
        RAISE EXCEPTION 'migration 00166 (M17-42) widens operator_audit_log_kind_check as migration 00107 left it, and the constraint is not in that state -- a migration between 00107 and this one changed it; rebase this file onto it. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;

    -- THE THREE BODIES, BY DIGEST: md5(prosrc) of 00107's op_begin_read and op_read_audit and 00063's
    -- op_read_tenant_detail -- the bodies sections 5-7 replace whole. This file's Down gives them
    -- back verbatim.
    IF (SELECT pg_catalog.md5(p.prosrc) FROM pg_catalog.pg_proc p
         WHERE p.oid = pg_catalog.to_regprocedure('public.op_begin_read(text, text, jsonb)'))
         IS DISTINCT FROM '814fa8deb01819d8014bf0092e31ef1a'
       OR (SELECT pg_catalog.md5(p.prosrc) FROM pg_catalog.pg_proc p
            WHERE p.oid = pg_catalog.to_regprocedure('public.op_read_audit(text, text, text, integer, integer)'))
         IS DISTINCT FROM '27049ec5701bda1bba66abcd45d99572'
       OR (SELECT pg_catalog.md5(p.prosrc) FROM pg_catalog.pg_proc p
            WHERE p.oid = pg_catalog.to_regprocedure('public.op_read_tenant_detail(text, text, uuid)'))
         IS DISTINCT FROM '680d550d6c1310df17ec4c9c2e4d6bc0' THEN
        RAISE EXCEPTION 'migration 00166 (M17-42) replaces op_begin_read, op_read_audit and op_read_tenant_detail whole with the bodies migrations 00107 and 00063 left plus its edits, and a live body is not that -- a migration between 00107 and this one changed it, and this file would silently undo that; rebase this file onto it. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;

    -- THE REACH (00063's drift check, one step on): compared as SORTED column sets.
    IF (SELECT coalesce(string_agg(a.attname, ',' ORDER BY a.attname), '') FROM pg_catalog.pg_attribute a
         WHERE a.attrelid = 'public.tenants'::pg_catalog.regclass AND a.attnum > 0 AND NOT a.attisdropped
           AND pg_catalog.has_column_privilege('tappa_opdefiner', a.attrelid, a.attnum, 'SELECT'))
           IS DISTINCT FROM 'api_code,api_enabled_at,business_type,created_at,id,name,plan,price_per_employee_month,suspended_at,suspension_reason,timezone,vat_checked_at,vat_number,vat_verified'
       OR (SELECT coalesce(string_agg(a.attname, ',' ORDER BY a.attname), '') FROM pg_catalog.pg_attribute a
            WHERE a.attrelid = 'public.tenants'::pg_catalog.regclass AND a.attnum > 0 AND NOT a.attisdropped
              AND pg_catalog.has_column_privilege('tappa_opdefiner', a.attrelid, a.attnum, 'UPDATE'))
           IS DISTINCT FROM 'api_code,api_enabled_at,suspended_at,suspension_reason,vat_checked_at,vat_verified'
       OR pg_catalog.has_any_column_privilege('tappa_opdefiner', 'public.tenants', 'INSERT')
       OR pg_catalog.has_table_privilege('tappa_opdefiner', 'public.tenants', 'DELETE')
       OR pg_catalog.has_table_privilege('tappa_opdefiner', 'public.tenants', 'TRUNCATE')
       OR pg_catalog.has_table_privilege('tappa_opdefiner', 'public.tenants', 'REFERENCES')
       OR pg_catalog.has_table_privilege('tappa_opdefiner', 'public.tenants', 'TRIGGER')
       OR (SELECT coalesce(string_agg(a.attname, ',' ORDER BY a.attname), '') FROM pg_catalog.pg_attribute a
            WHERE a.attrelid = 'public.audit_log'::pg_catalog.regclass AND a.attnum > 0 AND NOT a.attisdropped
              AND pg_catalog.has_column_privilege('tappa_opdefiner', a.attrelid, a.attnum, 'INSERT'))
           IS DISTINCT FROM 'action,actor_id,at,detail,target,tenant_id'
       OR EXISTS (SELECT 1
                    FROM pg_catalog.pg_roles who
                    JOIN pg_catalog.pg_roles r ON pg_catalog.pg_has_role(who.oid, r.oid, 'MEMBER')
                   WHERE who.rolname IN ('tappa_app', 'tappa_operator', 'tappa_holdingdefiner',
                                         'tappa_feedwriter', 'tappa_resolver')
                     AND (pg_catalog.has_table_privilege(r.oid, 'public.tenants', 'UPDATE')
                          OR pg_catalog.has_table_privilege(r.oid, 'public.tenants', 'INSERT'))) THEN
        RAISE EXCEPTION 'migration 00166 (M17-42) grants tappa_opdefiner two column privileges on tenants and adds two columns tappa_app must not write, and a privilege no migration gave is already there (tappa_opdefiner reaches more or less of tenants or audit_log than 00029-00063 left it, or a table-level UPDATE or INSERT on tenants reaches tappa_app, tappa_operator, tappa_holdingdefiner, tappa_feedwriter or tappa_resolver through a role they can use). A column grant cannot narrow it. Revoke it by hand, then migrate again. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

-- ---------------------------------------------------------------------------
-- 2. tenants: the two columns and the invariant.
-- ---------------------------------------------------------------------------
-- One statement, so the CHECK is validated in ONE scan of the table (every row passes: both
-- columns are NULL at birth).
ALTER TABLE tenants
    ADD COLUMN rms_connected_at timestamptz,
    ADD COLUMN feed_corrections_from timestamptz,
    ADD CONSTRAINT tenants_feed_corrections_need_rms
        CHECK (feed_corrections_from IS NULL OR rms_connected_at IS NOT NULL);

-- ---------------------------------------------------------------------------
-- 3. Grants: the two columns, to the definer, and nothing else.
-- ---------------------------------------------------------------------------
--   tenants SELECT  rms_connected_at, feed_corrections_from -- the overview's two new columns, the
--                   coalesce of each "on" and the two writes' WHERE rules;
--   tenants UPDATE  rms_connected_at, feed_corrections_from -- the two writes.
-- Nothing on audit_log: 00034's INSERT (tenant_id, actor_id, action, target, detail, at) is what
-- the tenant row needs. tappa_operator gets nothing on tenants; tappa_app's grants are not touched
-- (it reads both columns through 00001's table-level SELECT and writes neither: section 1 refused
-- the cluster where it could).
GRANT SELECT (rms_connected_at, feed_corrections_from) ON tenants TO tappa_opdefiner;
GRANT UPDATE (rms_connected_at, feed_corrections_from) ON tenants TO tappa_opdefiner;

-- ---------------------------------------------------------------------------
-- 4. The four audit kinds and their row shape.
-- ---------------------------------------------------------------------------
--   'rms_connected_set'        op_set_rms_connected, p_on true: every accepted call;
--   'rms_connected_cleared'    op_set_rms_connected, p_on false: every accepted call;
--   'feed_corrections_opened'  op_set_feed_corrections, p_on true: every accepted call;
--   'feed_corrections_closed'  op_set_feed_corrections, p_on false: every accepted call.
-- SESSION kinds (actor_shape's third arm, unchanged). operator_audit_log_rms_shape makes the row
-- name its tenant and nothing else -- no admin, no scope, no page, detail exactly {} -- the body of
-- 00034's operator_audit_log_tenant_write_shape, in a constraint of its own (00107's way for its
-- registry kinds): 00063's shape and every test that pins it stay as they are, and this file's Down
-- drops one constraint instead of narrowing another's list. The kind CHECK is added NOT VALID only
-- when a row of a kind outside the new set exists (00031's rule); it keeps its name.
ALTER TABLE operator_audit_log DROP CONSTRAINT operator_audit_log_kind_check;
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM public.operator_audit_log
                WHERE kind <> ALL (ARRAY['login_failed', 'unknown_email', 'totp_failed', 'locked',
                                         'enrollment_failed', 'password_ok', 'login', 'enrollment',
                                         'logout', 'read', 'legal_publish', 'operator_created',
                                         'operator_mfa_reset', 'operator_disabled',
                                         'tenant_vat_checked', 'tenant_api_enabled',
                                         'tenant_api_disabled', 'holding_created',
                                         'holding_member_added', 'holding_member_removed',
                                         'tenant_suspended', 'tenant_reinstated',
                                         'oauth_client_registered', 'oauth_client_secret_rotated',
                                         'oauth_client_redirects_changed', 'oauth_client_disabled',
                                         'rms_connected_set', 'rms_connected_cleared',
                                         'feed_corrections_opened', 'feed_corrections_closed'])) THEN
        ALTER TABLE public.operator_audit_log ADD CONSTRAINT operator_audit_log_kind_check
            CHECK (kind IN ('login_failed', 'unknown_email', 'totp_failed', 'locked',
                            'enrollment_failed', 'password_ok', 'login', 'enrollment', 'logout',
                            'read', 'legal_publish', 'operator_created', 'operator_mfa_reset',
                            'operator_disabled', 'tenant_vat_checked', 'tenant_api_enabled',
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
                            'enrollment_failed', 'password_ok', 'login', 'enrollment', 'logout',
                            'read', 'legal_publish', 'operator_created', 'operator_mfa_reset',
                            'operator_disabled', 'tenant_vat_checked', 'tenant_api_enabled',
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
ALTER TABLE operator_audit_log ADD CONSTRAINT operator_audit_log_rms_shape CHECK (
    kind <> ALL (ARRAY['rms_connected_set', 'rms_connected_cleared', 'feed_corrections_opened',
                       'feed_corrections_closed'])
    OR (target_tenant_id IS NOT NULL AND target_admin_id IS NULL AND target_scope IS NULL
        AND page_number IS NULL AND page_size IS NULL AND detail = '{}'::jsonb)
);

-- ===========================================================================
-- 5. op_begin_read, REPLACED: the four kinds in the log filter
-- ===========================================================================
-- 00107's body but for ONE list: the 'operator_audit' read's filter names the four kinds (else a
-- read filtered to them would be refused with 22023). No read kind is added -- the overview's read
-- kind, 'tenant_detail', carries the two columns. The copies of the audit kind set (this list, the
-- CHECK, op_read_audit's filter shape, internal/db's OperatorAuditKinds, the viewer's words) are
-- held equal by TestOperatorAuditKinds_TheSchemaTheFunctionsAndTheGoListAgree and
-- TestAuditWords_NameEveryKindAndNothingElse.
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

-- ===========================================================================
-- 6. op_read_audit, REPLACED: the four kinds in its filter shape
-- ===========================================================================
-- 00107's body but for ONE list: the values an 'operator_audit' read's {"filter": ...} may hold gain
-- the four kinds. The four rows themselves need no arm: target_scope NULL and detail {} is the ELSE
-- arm's shape (section 4's CHECK makes it certain), so they come back recognised.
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

-- ===========================================================================
-- 7. op_read_tenant_detail: the two columns, at the END of the row
-- ===========================================================================
-- CREATE OR REPLACE cannot change a function's result type, so it is DROPPED and CREATED, and its
-- owner, its REVOKE and its GRANT are written again (ADR 0021 §2 vi). 00063's body otherwise -- the
-- consuming UPDATE, the belt, the zero rows for an unknown id; the new columns are LAST (Go scans by
-- position): + rms_connected_at, feed_corrections_from, after 00063's suspension.
-- 🔴 THE BELT: the columns come from the same `t` row the read already names by `t.id = p_tenant_id`.
DROP FUNCTION public.op_read_tenant_detail(text, text, uuid);
-- +goose StatementBegin
CREATE FUNCTION public.op_read_tenant_detail(p_session text, p_ticket text, p_tenant_id uuid)
    RETURNS TABLE (tenant_id uuid, tenant_name text, created_at timestamptz, plan text,
                   business_type text, location_count bigint,
                   active_employee_count bigint, active_plaque_count bigint,
                   active_admin_count bigint, api_enabled_at timestamptz,
                   api_code text, suspended_at timestamptz,
                   suspension_reason text, rms_connected_at timestamptz,
                   feed_corrections_from timestamptz)
    LANGUAGE plpgsql
    VOLATILE
    SECURITY DEFINER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_session uuid;
    v_admin   uuid;
BEGIN
    SELECT t.session_id, t.admin_id
      INTO v_session, v_admin
      FROM public.op_touch_session(p_session) AS t;

    UPDATE public.operator_read_tickets AS k
       SET consumed_at = clock_timestamp()
     WHERE k.ticket_hash = encode(sha256(convert_to(
               p_ticket || jsonb_build_object('tenant_id', p_tenant_id)::text,
               'UTF8')), 'hex')
       AND k.session_id = v_session
       AND k.kind = 'tenant_detail'
       AND k.consumed_at IS NULL
       AND k.expires_at > clock_timestamp()
       AND pg_xact_status(k.created_xact) = 'committed';

    IF NOT FOUND THEN
        RAISE EXCEPTION 'op_read_tenant_detail: read refused'
            USING ERRCODE = 'invalid_authorization_specification';
    END IF;

    RETURN QUERY
        SELECT t.id, t.name, t.created_at, t.plan, t.business_type,
               (SELECT count(*) FROM public.locations AS l
                 WHERE l.tenant_id = p_tenant_id),
               (SELECT count(*) FROM public.employees AS e
                 WHERE e.tenant_id = p_tenant_id AND e.status = 'active'),
               (SELECT count(*) FROM public.tags AS g
                 WHERE g.tenant_id = p_tenant_id AND g.status = 'active'),
               (SELECT count(*) FROM public.admin_users AS a
                 WHERE a.tenant_id = p_tenant_id AND a.status = 'active'),
               t.api_enabled_at, t.api_code, t.suspended_at, t.suspension_reason,
               t.rms_connected_at, t.feed_corrections_from
          FROM public.tenants AS t
         WHERE t.id = p_tenant_id;
END;
$$;
-- +goose StatementEnd
ALTER FUNCTION public.op_read_tenant_detail(text, text, uuid) OWNER TO tappa_opdefiner;
REVOKE ALL ON FUNCTION public.op_read_tenant_detail(text, text, uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION public.op_read_tenant_detail(text, text, uuid) TO tappa_operator;

-- ===========================================================================
-- 8. op_set_rms_connected -- the operator marks one business connected, or clears the mark
-- ===========================================================================
-- A ONE-PHASE WRITE (ADR 0021 §2 v 7), RETURNS void, in the order the header gives. Clearing is
-- written only while the feed is closed (the UPDATE's `feed_corrections_from IS NULL`): the header's
-- "CLEARING WHILE THE FEED IS OPEN IS REFUSED". Called again in the same direction, the call writes
-- its rows again (the tenant row says "the action was applied", not "the state changed" -- K15-11).
-- +goose StatementBegin
CREATE FUNCTION public.op_set_rms_connected(p_session text, p_tenant_id uuid, p_on boolean)
    RETURNS void
    LANGUAGE plpgsql
    VOLATILE
    SECURITY DEFINER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_session    uuid;
    v_admin      uuid;
    v_at         timestamptz;
    v_constraint text;
    v_state      text;
BEGIN
    SELECT t.session_id, t.admin_id
      INTO v_session, v_admin
      FROM public.op_touch_session(p_session) AS t;

    IF p_tenant_id IS NULL OR p_on IS NULL THEN
        RAISE EXCEPTION 'op_set_rms_connected: change refused'
            USING ERRCODE = 'invalid_parameter_value';
    END IF;

    BEGIN
        PERFORM t.id
           FROM public.tenants AS t
          WHERE t.id = p_tenant_id
            FOR NO KEY UPDATE;

        IF FOUND THEN
            v_at := clock_timestamp();

            IF p_on THEN
                UPDATE public.tenants AS t
                   SET rms_connected_at = coalesce(t.rms_connected_at, v_at)
                 WHERE t.id = p_tenant_id;
            ELSE
                UPDATE public.tenants AS t
                   SET rms_connected_at = NULL
                 WHERE t.id = p_tenant_id
                   AND t.feed_corrections_from IS NULL;
            END IF;

            IF FOUND THEN
                INSERT INTO public.audit_log (tenant_id, actor_id, action, target, detail, at)
                VALUES (p_tenant_id, v_admin,
                        CASE WHEN p_on THEN 'tenant.rms_connected_set' ELSE 'tenant.rms_connected_cleared' END,
                        p_tenant_id::text, jsonb_build_object('actor_kind', 'operator'), v_at);
            END IF;
        END IF;

        INSERT INTO public.operator_audit_log (kind, session_id, actor_admin_id, target_tenant_id)
        VALUES (CASE WHEN p_on THEN 'rms_connected_set' ELSE 'rms_connected_cleared' END,
                v_session, v_admin, p_tenant_id);
    EXCEPTION
        WHEN integrity_constraint_violation THEN
            GET STACKED DIAGNOSTICS v_constraint = CONSTRAINT_NAME,
                                    v_state      = RETURNED_SQLSTATE;
            RAISE LOG 'op_set_rms_connected: a write failed constraint "%" (SQLSTATE %); refused',
                v_constraint, v_state;
            RAISE EXCEPTION 'op_set_rms_connected: change refused'
                USING ERRCODE = 'invalid_parameter_value';
    END;
END;
$$;
-- +goose StatementEnd
ALTER FUNCTION public.op_set_rms_connected(text, uuid, boolean) OWNER TO tappa_opdefiner;
REVOKE ALL ON FUNCTION public.op_set_rms_connected(text, uuid, boolean) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION public.op_set_rms_connected(text, uuid, boolean) TO tappa_operator;

-- ===========================================================================
-- 9. op_set_feed_corrections -- the operator opens or closes one business's versioned void feed
-- ===========================================================================
-- op_set_rms_connected's shape. Opening is written only on a connected business (the UPDATE's
-- `rms_connected_at IS NOT NULL` -- the card's "refuses on a business that is not connected", in
-- §2 v 7's form); an open feed keeps its instant, a closed one takes the call's (M17-46 section 3:
-- re-opening moves _from to the new moment). Closing is always written.
-- +goose StatementBegin
CREATE FUNCTION public.op_set_feed_corrections(p_session text, p_tenant_id uuid, p_on boolean)
    RETURNS void
    LANGUAGE plpgsql
    VOLATILE
    SECURITY DEFINER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_session    uuid;
    v_admin      uuid;
    v_at         timestamptz;
    v_constraint text;
    v_state      text;
BEGIN
    SELECT t.session_id, t.admin_id
      INTO v_session, v_admin
      FROM public.op_touch_session(p_session) AS t;

    IF p_tenant_id IS NULL OR p_on IS NULL THEN
        RAISE EXCEPTION 'op_set_feed_corrections: change refused'
            USING ERRCODE = 'invalid_parameter_value';
    END IF;

    BEGIN
        PERFORM t.id
           FROM public.tenants AS t
          WHERE t.id = p_tenant_id
            FOR NO KEY UPDATE;

        IF FOUND THEN
            v_at := clock_timestamp();

            IF p_on THEN
                UPDATE public.tenants AS t
                   SET feed_corrections_from = coalesce(t.feed_corrections_from, v_at)
                 WHERE t.id = p_tenant_id
                   AND t.rms_connected_at IS NOT NULL;
            ELSE
                UPDATE public.tenants AS t
                   SET feed_corrections_from = NULL
                 WHERE t.id = p_tenant_id;
            END IF;

            IF FOUND THEN
                INSERT INTO public.audit_log (tenant_id, actor_id, action, target, detail, at)
                VALUES (p_tenant_id, v_admin,
                        CASE WHEN p_on THEN 'tenant.feed_corrections_opened' ELSE 'tenant.feed_corrections_closed' END,
                        p_tenant_id::text, jsonb_build_object('actor_kind', 'operator'), v_at);
            END IF;
        END IF;

        INSERT INTO public.operator_audit_log (kind, session_id, actor_admin_id, target_tenant_id)
        VALUES (CASE WHEN p_on THEN 'feed_corrections_opened' ELSE 'feed_corrections_closed' END,
                v_session, v_admin, p_tenant_id);
    EXCEPTION
        WHEN integrity_constraint_violation THEN
            GET STACKED DIAGNOSTICS v_constraint = CONSTRAINT_NAME,
                                    v_state      = RETURNED_SQLSTATE;
            RAISE LOG 'op_set_feed_corrections: a write failed constraint "%" (SQLSTATE %); refused',
                v_constraint, v_state;
            RAISE EXCEPTION 'op_set_feed_corrections: change refused'
                USING ERRCODE = 'invalid_parameter_value';
    END;
END;
$$;
-- +goose StatementEnd
ALTER FUNCTION public.op_set_feed_corrections(text, uuid, boolean) OWNER TO tappa_opdefiner;
REVOKE ALL ON FUNCTION public.op_set_feed_corrections(text, uuid, boolean) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION public.op_set_feed_corrections(text, uuid, boolean) TO tappa_operator;

-- +goose Down
SET LOCAL lock_timeout = '1s';

-- 🔴 lock_timeout 1 s, THE FIRST STATEMENT (00054's rule): the lock below waits at most a second
-- behind a long reader, and the file gives up with 55P03 instead of queueing every tenant read.
-- 🔴 THE RUNNER MUST SEE EVERY BUSINESS (00127's guard, CLAUDE.md §4.5): tenants is FORCE ROW LEVEL
-- SECURITY, so a runner that is neither superuser nor BYPASSRLS -- tappa_app among them -- would see
-- no business, find no mark and drop the columns over marks it cannot see. Such a runner is refused
-- with 42501 before anything is read or locked (the guard reads pg_roles only).
-- 🔴 A Down REFUSES WHILE A BUSINESS IS MARKED (the card's Kabul 3; 00112's form): dropping the
-- columns would disconnect a business, or close its feed, in silence -- a Down takes a door away, not
-- a fact. Clear the marks through the operator surface (op_set_feed_corrections off, then
-- op_set_rms_connected off -- the rows that say who cleared them), then migrate down again. The
-- tables are LOCKED BEFORE THEY ARE LOOKED AT, in one statement (between an unlocked EXISTS and the
-- DROP a write could commit a mark), ACCESS EXCLUSIVE: the DROPs below take it on both anyway. M17-46's
-- Down (00168) runs first and clears no mark. (internal/db's opAtVersion clears the marks INSIDE its
-- rolled-back test transaction before it runs this Down; nothing commits.)
-- 🔴 WHAT A SUCCESSFUL Down DOES, named (00030-00107's house style):
--   * the two writes go; op_read_tenant_detail goes back to 00063's definition VERBATIM (dropped and
--     created, so its owner, REVOKE and GRANT are written again); op_read_audit and op_begin_read go
--     back to 00107's Up bodies VERBATIM (replaced, so their owners and ACLs stay);
--   * operator_audit_log_rms_shape goes and operator_audit_log_kind_check goes back to 00107's
--     twenty-six -- NOT VALID when a row of a kind outside them exists (this file's, or a later one's),
--     VALIDATED when none does;
--   * tappa_opdefiner loses EXACTLY what section 3 granted, by column;
--   * the rows STAY: the operator's four kinds' rows (operator_audit_log is append-only, 00026) and
--     the businesses' 'tenant.rms_connected_*' / 'tenant.feed_corrections_*' rows (audit_log is
--     append-only, 00005);
--   * LAST, the CHECK and the two columns of tenants.
-- +goose StatementBegin
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_roles
                    WHERE rolname = current_user AND (rolsuper OR rolbypassrls)) THEN
        RAISE EXCEPTION 'migration 00166 (M17-42) Down: the running role is neither superuser nor BYPASSRLS; under FORCE ROW LEVEL SECURITY it would see no business and could drop the marks of every one. Run the migrations as tappa_owner. Nothing was changed.'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
END
$$;
-- +goose StatementEnd

LOCK TABLE public.tenants, public.operator_audit_log IN ACCESS EXCLUSIVE MODE;

-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM public.tenants AS t
                WHERE t.rms_connected_at IS NOT NULL OR t.feed_corrections_from IS NOT NULL) THEN
        RAISE EXCEPTION 'migration 00166 (M17-42) Down: a business is marked connected to its RMS or has its correction feed open, and dropping the columns would clear the mark in silence. Clear it through the operator surface (op_set_feed_corrections, then op_set_rms_connected), then migrate down again. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

DROP FUNCTION IF EXISTS public.op_set_feed_corrections(text, uuid, boolean);
DROP FUNCTION IF EXISTS public.op_set_rms_connected(text, uuid, boolean);

-- op_read_tenant_detail: 00063's definition, VERBATIM.
DROP FUNCTION public.op_read_tenant_detail(text, text, uuid);
-- +goose StatementBegin
CREATE FUNCTION public.op_read_tenant_detail(p_session text, p_ticket text, p_tenant_id uuid)
    RETURNS TABLE (tenant_id uuid, tenant_name text, created_at timestamptz, plan text,
                   business_type text, location_count bigint,
                   active_employee_count bigint, active_plaque_count bigint,
                   active_admin_count bigint, api_enabled_at timestamptz,
                   api_code text, suspended_at timestamptz,
                   suspension_reason text)
    LANGUAGE plpgsql
    VOLATILE
    SECURITY DEFINER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_session uuid;
    v_admin   uuid;
BEGIN
    SELECT t.session_id, t.admin_id
      INTO v_session, v_admin
      FROM public.op_touch_session(p_session) AS t;

    UPDATE public.operator_read_tickets AS k
       SET consumed_at = clock_timestamp()
     WHERE k.ticket_hash = encode(sha256(convert_to(
               p_ticket || jsonb_build_object('tenant_id', p_tenant_id)::text,
               'UTF8')), 'hex')
       AND k.session_id = v_session
       AND k.kind = 'tenant_detail'
       AND k.consumed_at IS NULL
       AND k.expires_at > clock_timestamp()
       AND pg_xact_status(k.created_xact) = 'committed';

    IF NOT FOUND THEN
        RAISE EXCEPTION 'op_read_tenant_detail: read refused'
            USING ERRCODE = 'invalid_authorization_specification';
    END IF;

    RETURN QUERY
        SELECT t.id, t.name, t.created_at, t.plan, t.business_type,
               (SELECT count(*) FROM public.locations AS l
                 WHERE l.tenant_id = p_tenant_id),
               (SELECT count(*) FROM public.employees AS e
                 WHERE e.tenant_id = p_tenant_id AND e.status = 'active'),
               (SELECT count(*) FROM public.tags AS g
                 WHERE g.tenant_id = p_tenant_id AND g.status = 'active'),
               (SELECT count(*) FROM public.admin_users AS a
                 WHERE a.tenant_id = p_tenant_id AND a.status = 'active'),
               t.api_enabled_at, t.api_code, t.suspended_at, t.suspension_reason
          FROM public.tenants AS t
         WHERE t.id = p_tenant_id;
END;
$$;
-- +goose StatementEnd
ALTER FUNCTION public.op_read_tenant_detail(text, text, uuid) OWNER TO tappa_opdefiner;
REVOKE ALL ON FUNCTION public.op_read_tenant_detail(text, text, uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION public.op_read_tenant_detail(text, text, uuid) TO tappa_operator;

-- op_read_audit and op_begin_read: 00107's Up bodies, VERBATIM.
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
                                                            'oauth_client_disabled')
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
                                                   'oauth_client_disabled') THEN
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
ALTER FUNCTION public.op_begin_read(text, text, jsonb) OWNER TO tappa_opdefiner;
REVOKE ALL ON FUNCTION public.op_begin_read(text, text, jsonb) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION public.op_begin_read(text, text, jsonb) TO tappa_operator;

ALTER TABLE operator_audit_log DROP CONSTRAINT IF EXISTS operator_audit_log_rms_shape;
ALTER TABLE operator_audit_log DROP CONSTRAINT operator_audit_log_kind_check;
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM public.operator_audit_log
                WHERE kind <> ALL (ARRAY['login_failed', 'unknown_email', 'totp_failed', 'locked',
                                         'enrollment_failed', 'password_ok', 'login', 'enrollment',
                                         'logout', 'read', 'legal_publish', 'operator_created',
                                         'operator_mfa_reset', 'operator_disabled',
                                         'tenant_vat_checked', 'tenant_api_enabled',
                                         'tenant_api_disabled', 'holding_created',
                                         'holding_member_added', 'holding_member_removed',
                                         'tenant_suspended', 'tenant_reinstated',
                                         'oauth_client_registered', 'oauth_client_secret_rotated',
                                         'oauth_client_redirects_changed', 'oauth_client_disabled'])) THEN
        ALTER TABLE public.operator_audit_log ADD CONSTRAINT operator_audit_log_kind_check
            CHECK (kind IN ('login_failed', 'unknown_email', 'totp_failed', 'locked',
                            'enrollment_failed', 'password_ok', 'login', 'enrollment', 'logout',
                            'read', 'legal_publish', 'operator_created', 'operator_mfa_reset',
                            'operator_disabled', 'tenant_vat_checked', 'tenant_api_enabled',
                            'tenant_api_disabled', 'holding_created', 'holding_member_added',
                            'holding_member_removed', 'tenant_suspended', 'tenant_reinstated',
                            'oauth_client_registered', 'oauth_client_secret_rotated',
                            'oauth_client_redirects_changed', 'oauth_client_disabled'))
            NOT VALID;
    ELSE
        ALTER TABLE public.operator_audit_log ADD CONSTRAINT operator_audit_log_kind_check
            CHECK (kind IN ('login_failed', 'unknown_email', 'totp_failed', 'locked',
                            'enrollment_failed', 'password_ok', 'login', 'enrollment', 'logout',
                            'read', 'legal_publish', 'operator_created', 'operator_mfa_reset',
                            'operator_disabled', 'tenant_vat_checked', 'tenant_api_enabled',
                            'tenant_api_disabled', 'holding_created', 'holding_member_added',
                            'holding_member_removed', 'tenant_suspended', 'tenant_reinstated',
                            'oauth_client_registered', 'oauth_client_secret_rotated',
                            'oauth_client_redirects_changed', 'oauth_client_disabled'));
    END IF;
END
$$;
-- +goose StatementEnd

REVOKE UPDATE (rms_connected_at, feed_corrections_from) ON tenants FROM tappa_opdefiner;
REVOKE SELECT (rms_connected_at, feed_corrections_from) ON tenants FROM tappa_opdefiner;

ALTER TABLE tenants
    DROP CONSTRAINT IF EXISTS tenants_feed_corrections_need_rms,
    DROP COLUMN IF EXISTS feed_corrections_from,
    DROP COLUMN IF EXISTS rms_connected_at;
