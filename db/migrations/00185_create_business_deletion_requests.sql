-- 00185 -- M16-55 (ADR 0051 §2.9, K-A, K-D; Q57 (a)): an owner asks to DELETE THEIR BUSINESS -- the request
-- table, its one-way state, and the operator's half: the read kind 'deletion_requests', four audit kinds,
-- op_read_deletion_requests, op_approve_business_deletion, op_cancel_business_deletion,
-- op_renotify_business_deletion, and op_reinstate_tenant's new definition.
--
-- WRITTEN 2026-11-30 AS 00121 on the M16 branch (never on main, never applied in production); Q13-S2 (2026-12-26) renumbered it
-- 00185 and rebuilt it on 00167's operator bodies and kind set (00166's RMS kinds and 00167's
-- 'oauth_client_scopes_changed' came first): its Up guards 00167's digests and CHECK text, its Down gives
-- 00167's back, not 00107's.
--
-- NORMATIVE SOURCES: docs/adr/0051-magaza-uyumu-parolayla-giris.md §2.9.4 (the table, its state machine,
-- the full grant list), §2.9.5 (the request transaction is tappa_app's), §2.9.6 (the operator: void
-- writes, the FOUND pattern, the lock order request row -> tenants, the read's columns, op_reinstate_tenant's
-- named deviation), §2.9.10 (confirm_to and confirm_attempts); docs/plan/m16-mobil.md M16-55; ADR 0021
-- §1-§3 (the op_* contract) and 00063 / 00167 (the bodies this file replaces). The ERASURE itself
-- (identity_erase_member, the inventory, the confirmation e-mail) is M16-61's and is NOT here: no
-- identity definer is named, no identity table is touched.
--
-- ONE ROW IS ONE REQUEST. requested_by is the owner's admin_users id in the business; confirm_to is the
-- address the completion e-mail goes to (plain text -- ADR 0051 §2.9.10: at most 30 days here, the
-- deleted person's own address), set at the request and only ever cleared; confirm_attempts counts the
-- completion e-mail's sends (<= 5). One OPEN request per business (the partial UNIQUE). tenants gains
-- NO column and there is NO sweeper (§2.9.4, §2.9.7).
--
-- THE STATE MACHINE IS A TRIGGER (§2.9.4): born with the three stamps NULL; every stamp NULL -> value
-- once; approved_at only while not cancelled; completed_at only once approved and not cancelled;
-- cancelled_at only while not completed; confirm_to only value -> NULL; a cancellation clears confirm_to
-- itself (the definer cannot write that column -- a BEFORE trigger's own assignment needs no grant).
-- requested_at is the database's: the trigger writes it at INSERT whatever the INSERT named (CLAUDE.md §6:
-- the 30-day count reads it, so the application never writes it -- the grant list is §2.9.4's, the
-- value is the trigger's).
--
-- 🔴 THE OPERATOR WRITES ARE ADR 0021'S CLASS (0021:558-565): RETURNS void, the answer depends on the
-- session and the arguments only; EVERY accepted call writes the operator's row naming p_tenant_id
-- (detail {}, operator_audit_log_tenant_write_shape) -- an unknown id too; only the EFFECT depends on
-- the state, and the state filters are in the WHEREs, so the one-way trigger never raises inside them.
-- The lock order is the request row, then tenants (§2.9.6). The approval suspends ONLY while
-- suspended_at IS NULL (op_suspend_tenant's body, reason customer_request); the cancellation lifts the
-- approval's suspension ONLY while the reason is still customer_request (op_reinstate_tenant's body).
-- 🔴 op_reinstate_tenant: after the tenants lock, a plain read of an approved, not cancelled request
-- makes the call a SILENT NO-OP -- the same void, nothing on tenants, the operator's row only (a named
-- deviation from K15-11, ADR 0051 §2.9.6).
-- 🔴 §4.5 -- crossed in the one place ADR 0021 allows: the functions belong to tappa_opdefiner
-- (BYPASSRLS); p_tenant_id is in every statement that names a tenant (the belt). tappa_opdefiner gains
-- SELECT and UPDATE (approved_at, cancelled_at) on THIS TABLE ALONE (ADR 0021 §1 "Tutar"); nothing on
-- tenants changes (opDefinerTenantsUpd63 holds).
--
-- CLOCKS (ADR 0021 §2 vii): one clock_timestamp() per write call, after the row lock. SECRETS: constant
-- messages; LOG lines carry a constraint name and a SQLSTATE; the read never returns the address --
-- only confirm_pending (confirm_to IS NOT NULL).

-- +goose Up
SET LOCAL lock_timeout = '1s';

-- ---------------------------------------------------------------------------
-- 1. PRECONDITION: the two operator roles, the operator surface as 00167 left it, op_reinstate_tenant as 00063
--    left it.
-- ---------------------------------------------------------------------------
-- +goose StatementBegin
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_roles WHERE rolname = 'tappa_opdefiner')
       OR NOT EXISTS (SELECT 1 FROM pg_catalog.pg_roles WHERE rolname = 'tappa_operator') THEN
        RAISE EXCEPTION 'migration 00185 (M16-55) needs the cluster roles tappa_operator and tappa_opdefiner and deliberately does not create them. Run the one-time step in deploy/README.md, section "Operator roles (M10 OP-5)", then migrate again. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF EXISTS (SELECT 1 FROM pg_catalog.pg_roles
                WHERE rolname = 'tappa_opdefiner'
                  AND (rolsuper OR NOT rolbypassrls OR rolcanlogin
                       OR rolcreaterole OR rolcreatedb OR rolreplication))
       OR EXISTS (SELECT 1 FROM pg_catalog.pg_auth_members m
                    JOIN pg_catalog.pg_roles r ON r.oid = m.roleid OR r.oid = m.member
                   WHERE r.rolname = 'tappa_opdefiner' AND NOT (m.roleid = r.oid AND m.member = 'tappa_owner'::pg_catalog.regrole AND ((m.admin_option AND NOT m.inherit_option AND NOT m.set_option) OR (m.grantor = m.member AND NOT m.admin_option)))) THEN
        RAISE EXCEPTION 'migration 00185 (M16-55): role tappa_opdefiner must be NOLOGIN NOSUPERUSER BYPASSRLS NOCREATEDB NOCREATEROLE NOREPLICATION, with no member and a member of nothing (ADR 0021 §1). Re-run the OPERATOR ROLES block of scripts/db-init/01-roles.sql. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;

    IF pg_catalog.to_regclass('public.business_deletion_requests') IS NOT NULL
       OR pg_catalog.to_regprocedure('public.op_read_deletion_requests(text, text)') IS NOT NULL
       OR pg_catalog.to_regprocedure('public.op_approve_business_deletion(text, uuid, uuid)') IS NOT NULL
       OR pg_catalog.to_regprocedure('public.op_cancel_business_deletion(text, uuid, uuid)') IS NOT NULL
       OR pg_catalog.to_regprocedure('public.op_renotify_business_deletion(text, uuid, uuid)') IS NOT NULL
       OR EXISTS (SELECT 1 FROM pg_catalog.pg_proc p WHERE p.proname = 'business_deletion_requests_state_is_one_way') THEN
        RAISE EXCEPTION 'migration 00185 (M16-55) creates business_deletion_requests, its trigger function and four op_* functions, and one of them is already there. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;

    -- THE THREE BODIES THIS FILE REPLACES WHOLE, BY DIGEST: op_begin_read and op_read_audit as 00167 left
    -- them, op_reinstate_tenant as 00063 left it. This file's Down gives them back verbatim.
    IF (SELECT pg_catalog.md5(p.prosrc) FROM pg_catalog.pg_proc p
         WHERE p.oid = pg_catalog.to_regprocedure('public.op_begin_read(text, text, jsonb)'))
         IS DISTINCT FROM '249022403cc087e7768d7a905141328e'
       OR (SELECT pg_catalog.md5(p.prosrc) FROM pg_catalog.pg_proc p
            WHERE p.oid = pg_catalog.to_regprocedure('public.op_read_audit(text, text, text, integer, integer)'))
         IS DISTINCT FROM 'ebfdc1eef70a4cd36188ac61c6fd0eda'
       OR (SELECT pg_catalog.md5(p.prosrc) FROM pg_catalog.pg_proc p
            WHERE p.oid = pg_catalog.to_regprocedure('public.op_reinstate_tenant(text, uuid)'))
         IS DISTINCT FROM '099c3128f3157387eca7c501aad413cf' THEN
        RAISE EXCEPTION 'migration 00185 (M16-55) replaces op_begin_read and op_read_audit as migration 00167 left them and op_reinstate_tenant as migration 00063 left it, and a live body is not that -- a migration between them and this one changed it; rebase this file onto it. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;

    IF (SELECT pg_catalog.replace(pg_catalog.pg_get_constraintdef(c.oid), ' NOT VALID', '')
          FROM pg_catalog.pg_constraint c
         WHERE c.conrelid = 'public.operator_audit_log'::regclass
           AND c.conname = 'operator_audit_log_kind_check')
         IS DISTINCT FROM 'CHECK ((kind = ANY (ARRAY[''login_failed''::text, ''unknown_email''::text, ''totp_failed''::text, ''locked''::text, ''enrollment_failed''::text, ''password_ok''::text, ''login''::text, ''enrollment''::text, ''logout''::text, ''read''::text, ''legal_publish''::text, ''operator_created''::text, ''operator_mfa_reset''::text, ''operator_disabled''::text, ''tenant_vat_checked''::text, ''tenant_api_enabled''::text, ''tenant_api_disabled''::text, ''holding_created''::text, ''holding_member_added''::text, ''holding_member_removed''::text, ''tenant_suspended''::text, ''tenant_reinstated''::text, ''oauth_client_registered''::text, ''oauth_client_secret_rotated''::text, ''oauth_client_redirects_changed''::text, ''oauth_client_disabled''::text, ''rms_connected_set''::text, ''rms_connected_cleared''::text, ''feed_corrections_opened''::text, ''feed_corrections_closed''::text, ''oauth_client_scopes_changed''::text])))'
       OR (SELECT pg_catalog.replace(pg_catalog.pg_get_constraintdef(c.oid), ' NOT VALID', '')
             FROM pg_catalog.pg_constraint c
            WHERE c.conrelid = 'public.operator_read_tickets'::regclass
              AND c.conname = 'operator_read_tickets_kind_check')
         IS DISTINCT FROM 'CHECK ((kind = ANY (ARRAY[''legal_versions''::text, ''tenants''::text, ''tenant_detail''::text, ''tenant_plaques''::text, ''operator_audit''::text, ''tenant_billing''::text, ''tenant_vat''::text, ''holdings''::text, ''oauth_clients''::text])))'
       OR (SELECT pg_catalog.pg_get_constraintdef(c.oid)
             FROM pg_catalog.pg_constraint c
            WHERE c.conrelid = 'public.operator_audit_log'::regclass
              AND c.conname = 'operator_audit_log_tenant_write_shape')
         IS DISTINCT FROM 'CHECK (((kind <> ALL (ARRAY[''tenant_vat_checked''::text, ''tenant_api_enabled''::text, ''tenant_api_disabled''::text, ''tenant_suspended''::text, ''tenant_reinstated''::text])) OR ((target_tenant_id IS NOT NULL) AND (target_admin_id IS NULL) AND (target_scope IS NULL) AND (page_number IS NULL) AND (page_size IS NULL) AND (detail = ''{}''::jsonb))))' THEN
        RAISE EXCEPTION 'migration 00185 (M16-55) widens operator_audit_log_kind_check as migration 00167 left it, operator_read_tickets_kind_check as migration 00107 left it and operator_audit_log_tenant_write_shape as migration 00063 left it, and the constraints are not in that state -- rebase this file onto the migration that changed them. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

-- ---------------------------------------------------------------------------
-- 2. The table.
-- ---------------------------------------------------------------------------
CREATE TABLE business_deletion_requests (
    id               uuid        NOT NULL DEFAULT gen_random_uuid(),
    tenant_id        uuid        NOT NULL REFERENCES tenants (id) ON DELETE RESTRICT,
    requested_by     uuid        NOT NULL,
    requested_at     timestamptz NOT NULL DEFAULT now(),
    approved_at      timestamptz,
    completed_at     timestamptz,
    cancelled_at     timestamptz,
    confirm_to       citext,
    confirm_attempts smallint    NOT NULL DEFAULT 0,
    CONSTRAINT business_deletion_requests_pkey PRIMARY KEY (id),
    -- The requesting owner is the business's own (no owner of another business can ask for this one).
    CONSTRAINT business_deletion_requests_requested_by_fk FOREIGN KEY (requested_by, tenant_id)
        REFERENCES admin_users (id, tenant_id) ON DELETE RESTRICT,
    CONSTRAINT business_deletion_requests_confirm_attempts_range CHECK (confirm_attempts BETWEEN 0 AND 5),
    -- The shape of a row (the trigger holds its history): an approval, a completion, a cancellation
    -- each after the request; a completion only of an approval; never completed AND cancelled.
    CONSTRAINT business_deletion_requests_approved_after CHECK (approved_at IS NULL OR approved_at >= requested_at),
    CONSTRAINT business_deletion_requests_completed_approved CHECK (
        completed_at IS NULL OR (approved_at IS NOT NULL AND completed_at >= approved_at)),
    CONSTRAINT business_deletion_requests_cancelled_after CHECK (cancelled_at IS NULL OR cancelled_at >= requested_at),
    CONSTRAINT business_deletion_requests_one_end CHECK (completed_at IS NULL OR cancelled_at IS NULL),
    CONSTRAINT business_deletion_requests_cancelled_unaddressed CHECK (cancelled_at IS NULL OR confirm_to IS NULL),
    CONSTRAINT business_deletion_requests_confirm_to_shape CHECK (
        confirm_to IS NULL OR (char_length(confirm_to::text) BETWEEN 3 AND 254 AND strpos(confirm_to::text, '@') > 1))
);

-- tenant_id leads (CLAUDE.md §6): RLS and the business's own read of its requests.
CREATE INDEX business_deletion_requests_tenant_idx ON business_deletion_requests (tenant_id, requested_at);
-- One OPEN request per business (§2.9.4): two racing requests leave one (23505 for the other).
CREATE UNIQUE INDEX business_deletion_requests_one_open_key ON business_deletion_requests (tenant_id)
    WHERE completed_at IS NULL AND cancelled_at IS NULL;

ALTER TABLE business_deletion_requests ENABLE ROW LEVEL SECURITY;
ALTER TABLE business_deletion_requests FORCE ROW LEVEL SECURITY;
CREATE POLICY business_deletion_requests_tenant_isolation ON business_deletion_requests
    USING      (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

-- --- the one-way state (§2.9.4; 00115's shape) -------------------------------------------------------
-- +goose StatementBegin
CREATE FUNCTION public.business_deletion_requests_state_is_one_way()
    RETURNS trigger
    LANGUAGE plpgsql
    SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    IF TG_WHEN <> 'BEFORE' OR TG_LEVEL <> 'ROW' OR TG_OP NOT IN ('INSERT', 'UPDATE')
       OR TG_RELID <> 'public.business_deletion_requests'::pg_catalog.regclass THEN
        RAISE EXCEPTION 'business_deletion_requests_state_is_one_way: bound to a table or an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF TG_OP = 'INSERT' THEN
        IF NEW.approved_at IS NOT NULL OR NEW.completed_at IS NOT NULL OR NEW.cancelled_at IS NOT NULL
           OR NEW.confirm_attempts <> 0 THEN
            RAISE EXCEPTION 'a business deletion request is born open: not approved, not completed, not cancelled, no send counted'
                USING ERRCODE = 'restrict_violation';
        END IF;
        -- The 30 days are counted from the database's clock, never from a value the INSERT named.
        NEW.requested_at := pg_catalog.now();
        RETURN NEW;
    END IF;
    IF NEW.id IS DISTINCT FROM OLD.id OR NEW.tenant_id IS DISTINCT FROM OLD.tenant_id
       OR NEW.requested_by IS DISTINCT FROM OLD.requested_by OR NEW.requested_at IS DISTINCT FROM OLD.requested_at THEN
        RAISE EXCEPTION 'a business deletion request''s business, owner and time never change'
            USING ERRCODE = 'restrict_violation';
    END IF;
    IF NEW.approved_at IS DISTINCT FROM OLD.approved_at THEN
        IF OLD.approved_at IS NOT NULL OR NEW.approved_at IS NULL THEN
            RAISE EXCEPTION 'a business deletion request is approved once and the approval never changes'
                USING ERRCODE = 'restrict_violation';
        END IF;
        IF OLD.cancelled_at IS NOT NULL THEN
            RAISE EXCEPTION 'a cancelled business deletion request is not approved'
                USING ERRCODE = 'restrict_violation';
        END IF;
    END IF;
    IF NEW.completed_at IS DISTINCT FROM OLD.completed_at THEN
        IF OLD.completed_at IS NOT NULL OR NEW.completed_at IS NULL THEN
            RAISE EXCEPTION 'a business deletion request is completed once and the completion never changes'
                USING ERRCODE = 'restrict_violation';
        END IF;
        IF NEW.approved_at IS NULL OR OLD.cancelled_at IS NOT NULL OR NEW.cancelled_at IS NOT NULL THEN
            RAISE EXCEPTION 'only an approved, not cancelled business deletion request is completed'
                USING ERRCODE = 'restrict_violation';
        END IF;
    END IF;
    IF NEW.cancelled_at IS DISTINCT FROM OLD.cancelled_at THEN
        IF OLD.cancelled_at IS NOT NULL OR NEW.cancelled_at IS NULL THEN
            RAISE EXCEPTION 'a business deletion request is cancelled once and the cancellation never changes'
                USING ERRCODE = 'restrict_violation';
        END IF;
        IF OLD.completed_at IS NOT NULL THEN
            RAISE EXCEPTION 'a completed business deletion request is not cancelled'
                USING ERRCODE = 'restrict_violation';
        END IF;
        -- A cancelled request is sent nothing: its address goes with it (§2.9.10).
        NEW.confirm_to := NULL;
    END IF;
    IF NEW.confirm_to IS DISTINCT FROM OLD.confirm_to AND NEW.confirm_to IS NOT NULL THEN
        RAISE EXCEPTION 'a business deletion request''s confirmation address is only ever cleared'
            USING ERRCODE = 'restrict_violation';
    END IF;
    IF NEW.confirm_attempts < OLD.confirm_attempts THEN
        RAISE EXCEPTION 'a business deletion request''s confirmation sends are counted up, never down'
            USING ERRCODE = 'restrict_violation';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION public.business_deletion_requests_state_is_one_way() FROM PUBLIC;

CREATE TRIGGER business_deletion_requests_born_open
    BEFORE INSERT ON public.business_deletion_requests
    FOR EACH ROW
    EXECUTE FUNCTION public.business_deletion_requests_state_is_one_way();

CREATE TRIGGER business_deletion_requests_state_one_way
    BEFORE UPDATE ON public.business_deletion_requests
    FOR EACH ROW
    EXECUTE FUNCTION public.business_deletion_requests_state_is_one_way();

-- ---------------------------------------------------------------------------
-- 3. The grants -- §2.9.4's full list for the two roles this card names (tappa_identitydefiner's
--    column SELECT is M16-61's, with the function that needs it).
-- ---------------------------------------------------------------------------
-- REVOKE FIRST (CLAUDE.md §6, ADR 0028 §1): 00007's default privileges give tappa_app the four DML verbs.
REVOKE ALL ON business_deletion_requests FROM PUBLIC;
REVOKE ALL ON business_deletion_requests FROM tappa_app;
GRANT SELECT ON business_deletion_requests TO tappa_app;
GRANT INSERT (id, tenant_id, requested_by, requested_at, confirm_to) ON business_deletion_requests TO tappa_app;
GRANT UPDATE (completed_at, confirm_to, confirm_attempts) ON business_deletion_requests TO tappa_app;
-- tappa_opdefiner: the read's columns and the two operator stamps, on THIS TABLE ALONE (ADR 0021 §1 "Tutar").
REVOKE ALL ON business_deletion_requests FROM tappa_opdefiner;
GRANT SELECT ON business_deletion_requests TO tappa_opdefiner;
GRANT UPDATE (approved_at, cancelled_at) ON business_deletion_requests TO tappa_opdefiner;

-- +goose StatementBegin
DO $$
BEGIN
    IF pg_catalog.has_table_privilege('tappa_app', 'public.business_deletion_requests', 'DELETE')
       OR pg_catalog.has_table_privilege('tappa_app', 'public.business_deletion_requests', 'TRUNCATE')
       OR EXISTS (SELECT 1 FROM pg_catalog.pg_attribute a
                   WHERE a.attrelid = 'public.business_deletion_requests'::pg_catalog.regclass AND a.attnum > 0 AND NOT a.attisdropped
                     AND a.attname NOT IN ('completed_at', 'confirm_to', 'confirm_attempts')
                     AND pg_catalog.has_column_privilege('tappa_app', a.attrelid, a.attnum, 'UPDATE'))
       OR EXISTS (SELECT 1 FROM pg_catalog.pg_attribute a
                   WHERE a.attrelid = 'public.business_deletion_requests'::pg_catalog.regclass AND a.attnum > 0 AND NOT a.attisdropped
                     AND a.attname NOT IN ('id', 'tenant_id', 'requested_by', 'requested_at', 'confirm_to')
                     AND pg_catalog.has_column_privilege('tappa_app', a.attrelid, a.attnum, 'INSERT'))
       OR pg_catalog.has_function_privilege('tappa_app', 'public.business_deletion_requests_state_is_one_way()', 'EXECUTE')
       OR pg_catalog.has_table_privilege('tappa_opdefiner', 'public.business_deletion_requests', 'INSERT')
       OR pg_catalog.has_table_privilege('tappa_opdefiner', 'public.business_deletion_requests', 'DELETE')
       OR EXISTS (SELECT 1 FROM pg_catalog.pg_attribute a
                   WHERE a.attrelid = 'public.business_deletion_requests'::pg_catalog.regclass AND a.attnum > 0 AND NOT a.attisdropped
                     AND a.attname NOT IN ('approved_at', 'cancelled_at')
                     AND pg_catalog.has_column_privilege('tappa_opdefiner', a.attrelid, a.attnum, 'UPDATE'))
       OR pg_catalog.has_any_column_privilege('tappa_operator', 'public.business_deletion_requests', 'SELECT')
       OR pg_catalog.has_table_privilege('tappa_resolver', 'public.business_deletion_requests', 'SELECT') THEN
        RAISE EXCEPTION 'migration 00185 (M16-55): tappa_app must not delete, truncate, update anything but completed_at, confirm_to and confirm_attempts, insert a stamp, or run the trigger function; tappa_opdefiner must not insert, delete or update anything but approved_at and cancelled_at; tappa_operator and tappa_resolver read nothing of it -- through PUBLIC or a role membership one of these does not hold. Fix it by hand, then migrate again. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

-- ---------------------------------------------------------------------------
-- 4. The four audit kinds, their shapes, and the read kind.
-- ---------------------------------------------------------------------------
--   'business_deletion_read'        op_read_deletion_requests: every consumed read -- a SESSION kind
--                                   naming nothing (operator_audit_log_deletion_read_shape);
--   'business_deletion_approved'    op_approve_business_deletion: every accepted call;
--   'business_deletion_cancelled'   op_cancel_business_deletion: every accepted call;
--   'business_deletion_renotified'  op_renotify_business_deletion: every accepted call.
-- The three writes are TENANT-WRITE kinds: operator_audit_log_tenant_write_shape names them, so the
-- row names its tenant and nothing else -- detail exactly {} (the request id is not in it: the tenant's
-- open request is one, and the operator's list names it). NOT VALID only when a row of a kind outside
-- the new set exists (00031's rule, as 00034-00167 applied it).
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
                                         'feed_corrections_closed', 'oauth_client_scopes_changed',
                                         'business_deletion_read', 'business_deletion_approved',
                                         'business_deletion_cancelled', 'business_deletion_renotified'])) THEN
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
                            'feed_corrections_closed', 'oauth_client_scopes_changed',
                            'business_deletion_read', 'business_deletion_approved',
                            'business_deletion_cancelled', 'business_deletion_renotified'))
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
                            'feed_corrections_closed', 'oauth_client_scopes_changed',
                            'business_deletion_read', 'business_deletion_approved',
                            'business_deletion_cancelled', 'business_deletion_renotified'));
    END IF;
END
$$;
-- +goose StatementEnd
ALTER TABLE operator_audit_log DROP CONSTRAINT operator_audit_log_tenant_write_shape;
ALTER TABLE operator_audit_log ADD CONSTRAINT operator_audit_log_tenant_write_shape CHECK (
    kind <> ALL (ARRAY['tenant_vat_checked', 'tenant_api_enabled', 'tenant_api_disabled', 'tenant_suspended',
                       'tenant_reinstated', 'business_deletion_approved', 'business_deletion_cancelled',
                       'business_deletion_renotified'])
    OR (target_tenant_id IS NOT NULL AND target_admin_id IS NULL AND target_scope IS NULL
        AND page_number IS NULL AND page_size IS NULL AND detail = '{}'::jsonb)
);
ALTER TABLE operator_audit_log ADD CONSTRAINT operator_audit_log_deletion_read_shape CHECK (
    kind <> 'business_deletion_read'
    OR (target_tenant_id IS NULL AND target_admin_id IS NULL AND target_scope IS NULL
        AND page_number IS NULL AND page_size IS NULL AND detail = '{}'::jsonb)
);

ALTER TABLE operator_read_tickets DROP CONSTRAINT operator_read_tickets_kind_check;
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM public.operator_read_tickets
                WHERE kind <> ALL (ARRAY['legal_versions', 'tenants', 'tenant_detail', 'tenant_plaques',
                                         'operator_audit', 'tenant_billing', 'tenant_vat', 'holdings',
                                         'oauth_clients', 'deletion_requests'])) THEN
        ALTER TABLE public.operator_read_tickets ADD CONSTRAINT operator_read_tickets_kind_check
            CHECK (kind IN ('legal_versions', 'tenants', 'tenant_detail', 'tenant_plaques',
                            'operator_audit', 'tenant_billing', 'tenant_vat', 'holdings', 'oauth_clients',
                            'deletion_requests'))
            NOT VALID;
    ELSE
        ALTER TABLE public.operator_read_tickets ADD CONSTRAINT operator_read_tickets_kind_check
            CHECK (kind IN ('legal_versions', 'tenants', 'tenant_detail', 'tenant_plaques',
                            'operator_audit', 'tenant_billing', 'tenant_vat', 'holdings', 'oauth_clients',
                            'deletion_requests'));
    END IF;
END
$$;
-- +goose StatementEnd

-- ===========================================================================
-- 5. op_begin_read, REPLACED: the read kind 'deletion_requests' (its parameters are EXACTLY {}) and the
--    four kinds in the log-read filter list -- 00167's body otherwise.
-- ===========================================================================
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
    IF p_kind IS NULL OR p_kind NOT IN ('legal_versions', 'tenants', 'tenant_detail', 'tenant_plaques', 'operator_audit', 'tenant_billing', 'tenant_vat', 'holdings', 'oauth_clients', 'deletion_requests') THEN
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
    ELSIF p_kind = 'deletion_requests' THEN
        -- The business deletion requests (00185, written as 00121; ADR 0051 §2.9.6): one short list, no page
        -- and no tenant -- EXACTLY {} (an object with no key), bound as {}.
        IF v_keys IS NOT NULL THEN
            RAISE EXCEPTION 'op_begin_read: read parameters refused'
                USING ERRCODE = 'invalid_parameter_value';
        END IF;
        v_bound := '{}'::jsonb;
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
                                                   'oauth_client_scopes_changed', 'business_deletion_read',
                                                   'business_deletion_approved',
                                                   'business_deletion_cancelled',
                                                   'business_deletion_renotified') THEN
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
-- 6. op_read_audit, REPLACED: the four kinds in an 'operator_audit' read's filter shape and the read
--    scope 'deletion_requests' -- 00167's body otherwise. The four new rows carry detail {} with no
--    scope, so the ELSE arm recognises them.
-- ===========================================================================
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
                                                            'oauth_client_scopes_changed', 'business_deletion_read',
                                                            'business_deletion_approved',
                                                            'business_deletion_cancelled',
                                                            'business_deletion_renotified')
                       WHEN p.kind = 'read' THEN
                            p.target_scope IN ('legal_versions', 'tenant_detail', 'tenant_plaques', 'tenant_billing',
                                                'tenant_vat', 'holdings', 'oauth_clients', 'deletion_requests')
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
                                            'tenant_vat', 'holdings', 'oauth_clients', 'deletion_requests')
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
-- 7. op_read_deletion_requests -- the operator's list (§2.9.6): the second phase of a 'deletion_requests'
--    read. The ticket is bound to {} and consumed once; every consumed read writes the operator's
--    'business_deletion_read' row. The rows: every OPEN request (pending or approved, not completed),
--    every completed one whose confirmation is still pending or failed, and every request that ended
--    in the last 30 days -- the OPEN ones first (so the 200-row cap of ADR 0021 §2 iii can only drop a
--    closed one), each group oldest first. confirm_pending says only
--    whether an address is held -- NEVER the address. days_left counts the 30 days of K-A from
--    requested_at for an open request, NULL otherwise (may be negative: overdue).
-- ===========================================================================
-- +goose StatementBegin
CREATE FUNCTION public.op_read_deletion_requests(p_session text, p_ticket text)
    RETURNS TABLE (id uuid, tenant_id uuid, tenant_name text, requested_at timestamptz,
                   approved_at timestamptz, completed_at timestamptz, cancelled_at timestamptz,
                   confirm_pending boolean, confirm_attempts smallint, days_left integer)
    LANGUAGE plpgsql
    VOLATILE
    SECURITY DEFINER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_session uuid;
    v_admin   uuid;
    v_now     timestamptz;
BEGIN
    SELECT t.session_id, t.admin_id
      INTO v_session, v_admin
      FROM public.op_touch_session(p_session) AS t;

    UPDATE public.operator_read_tickets AS k
       SET consumed_at = clock_timestamp()
     WHERE k.ticket_hash = encode(sha256(convert_to(p_ticket || jsonb_build_object()::text, 'UTF8')), 'hex')
       AND k.session_id = v_session
       AND k.kind = 'deletion_requests'
       AND k.consumed_at IS NULL
       AND k.expires_at > clock_timestamp()
       AND pg_xact_status(k.created_xact) = 'committed';

    IF NOT FOUND THEN
        RAISE EXCEPTION 'op_read_deletion_requests: read refused'
            USING ERRCODE = 'invalid_authorization_specification';
    END IF;

    INSERT INTO public.operator_audit_log (kind, session_id, actor_admin_id)
    VALUES ('business_deletion_read', v_session, v_admin);

    v_now := clock_timestamp();

    RETURN QUERY
        SELECT r.id, r.tenant_id, t.name, r.requested_at, r.approved_at, r.completed_at, r.cancelled_at,
               r.confirm_to IS NOT NULL, r.confirm_attempts,
               CASE WHEN r.completed_at IS NULL AND r.cancelled_at IS NULL
                    THEN 30 - floor(extract(epoch FROM (v_now - r.requested_at)) / 86400)::integer END
          FROM public.business_deletion_requests AS r
          JOIN public.tenants AS t ON t.id = r.tenant_id
         WHERE (r.completed_at IS NULL AND r.cancelled_at IS NULL)
            OR (r.completed_at IS NOT NULL AND (r.confirm_to IS NOT NULL OR r.confirm_attempts >= 5))
            OR coalesce(r.completed_at, r.cancelled_at) > v_now - interval '30 days'
         ORDER BY (r.completed_at IS NULL AND r.cancelled_at IS NULL) DESC, r.requested_at, r.id
         LIMIT 200;
END;
$$;
-- +goose StatementEnd
ALTER FUNCTION public.op_read_deletion_requests(text, text) OWNER TO tappa_opdefiner;
REVOKE ALL ON FUNCTION public.op_read_deletion_requests(text, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION public.op_read_deletion_requests(text, text) TO tappa_operator;

-- ===========================================================================
-- 8. op_approve_business_deletion -- the operator approves one open request and suspends the business.
-- ===========================================================================
-- ONE PHASE, RETURNS void (ADR 0021 §2 v 7), in op_suspend_tenant's order:
--   (a) the session (28000 for a dead one; the actor is derived);
--   (b) p_tenant_id or p_request_id NULL: 22023, one constant message, before anything is read;
--   (c) THE REQUEST ROW FIRST (§2.9.6's lock order): by its id AND its tenant, OPEN -- not approved, not
--       cancelled, not completed -- FOR UPDATE; nothing of it returned;
--   (d) only IF FOUND: one clock read after the lock; approved_at; then the tenant's row FOR NO KEY
--       UPDATE, UNFILTERED, and suspended_at IS NULL decided under that lock; only if it is:
--       op_suspend_tenant's body -- the suspension (customer_request) and the tenant's 'tenant.suspended'
--       row. A tenant suspended already (any reason) keeps both columns as they are (B7-M2). The lock is
--       unfiltered because a filter is judged on the statement's snapshot: a row suspended there and
--       being reinstated right now does not match it, is skipped WITHOUT waiting, and the reinstatement
--       then commits under an approved request -- an approved deletion of a business that is not
--       suspended (M16-55's final review, Q13-S2). Locked whole, the read waits for the reinstatement
--       and sees its result;
--   (e) on EVERY accepted call, outside the IF: the operator's 'business_deletion_approved' row.
-- An approved, cancelled or completed request and an id naming nothing change nothing; the trigger never
-- raises here, because the state filter is the locking read's WHERE.
-- +goose StatementBegin
CREATE FUNCTION public.op_approve_business_deletion(p_session text, p_tenant_id uuid, p_request_id uuid)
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
    v_suspended  boolean;
BEGIN
    SELECT t.session_id, t.admin_id
      INTO v_session, v_admin
      FROM public.op_touch_session(p_session) AS t;

    IF p_tenant_id IS NULL OR p_request_id IS NULL THEN
        RAISE EXCEPTION 'op_approve_business_deletion: approval refused'
            USING ERRCODE = 'invalid_parameter_value';
    END IF;

    BEGIN
        PERFORM r.id
           FROM public.business_deletion_requests AS r
          WHERE r.id = p_request_id
            AND r.tenant_id = p_tenant_id
            AND r.approved_at IS NULL
            AND r.cancelled_at IS NULL
            AND r.completed_at IS NULL
            FOR UPDATE;

        IF FOUND THEN
            v_at := clock_timestamp();

            UPDATE public.business_deletion_requests AS r
               SET approved_at = v_at
             WHERE r.id = p_request_id
               AND r.tenant_id = p_tenant_id;

            SELECT t.suspended_at IS NOT NULL
              INTO v_suspended
              FROM public.tenants AS t
             WHERE t.id = p_tenant_id
               FOR NO KEY UPDATE;

            IF FOUND AND NOT v_suspended THEN
                UPDATE public.tenants AS t
                   SET suspended_at = v_at,
                       suspension_reason = 'customer_request'
                 WHERE t.id = p_tenant_id;

                INSERT INTO public.audit_log (tenant_id, actor_id, action, target, detail, at)
                VALUES (p_tenant_id, v_admin, 'tenant.suspended', p_tenant_id::text,
                        jsonb_build_object('actor_kind', 'operator', 'reason', 'customer_request'),
                        v_at);
            END IF;
        END IF;

        INSERT INTO public.operator_audit_log (kind, session_id, actor_admin_id, target_tenant_id)
        VALUES ('business_deletion_approved', v_session, v_admin, p_tenant_id);
    EXCEPTION
        WHEN integrity_constraint_violation THEN
            GET STACKED DIAGNOSTICS v_constraint = CONSTRAINT_NAME,
                                    v_state      = RETURNED_SQLSTATE;
            RAISE LOG 'op_approve_business_deletion: a write failed constraint "%" (SQLSTATE %); refused',
                v_constraint, v_state;
            RAISE EXCEPTION 'op_approve_business_deletion: approval refused'
                USING ERRCODE = 'invalid_parameter_value';
    END;
END;
$$;
-- +goose StatementEnd
ALTER FUNCTION public.op_approve_business_deletion(text, uuid, uuid) OWNER TO tappa_opdefiner;
REVOKE ALL ON FUNCTION public.op_approve_business_deletion(text, uuid, uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION public.op_approve_business_deletion(text, uuid, uuid) TO tappa_operator;

-- ===========================================================================
-- 9. op_cancel_business_deletion -- the operator cancels one request that is not completed.
-- ===========================================================================
-- op_approve_business_deletion's shape: (c) the request row by id AND tenant, not cancelled and not
-- completed, FOR UPDATE, its approval read into a variable under the lock; (d) only IF FOUND: one clock
-- read, cancelled_at (the trigger clears confirm_to); and, only when the request WAS approved, the
-- tenant's row FOR NO KEY UPDATE only while suspension_reason is still 'customer_request', and only IF
-- that FOUND: op_reinstate_tenant's body -- both columns cleared and the 'tenant.reinstated' row. A
-- suspension for another reason (another suspension overwrote the reason since -- 00063:975-978) stays
-- as it is, and the operator's screen says so (B6-M3). Two counted costs (§2.9.6, B7-M2): a business
-- suspended with customer_request BEFORE the approval is lifted here, and so is a customer_request
-- suspension the operator put on separately after it. (e) the operator's row on every accepted call.
-- +goose StatementBegin
CREATE FUNCTION public.op_cancel_business_deletion(p_session text, p_tenant_id uuid, p_request_id uuid)
    RETURNS void
    LANGUAGE plpgsql
    VOLATILE
    SECURITY DEFINER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_session    uuid;
    v_admin      uuid;
    v_approved   boolean;
    v_at         timestamptz;
    v_constraint text;
    v_state      text;
BEGIN
    SELECT t.session_id, t.admin_id
      INTO v_session, v_admin
      FROM public.op_touch_session(p_session) AS t;

    IF p_tenant_id IS NULL OR p_request_id IS NULL THEN
        RAISE EXCEPTION 'op_cancel_business_deletion: cancellation refused'
            USING ERRCODE = 'invalid_parameter_value';
    END IF;

    BEGIN
        SELECT r.approved_at IS NOT NULL
          INTO v_approved
          FROM public.business_deletion_requests AS r
         WHERE r.id = p_request_id
           AND r.tenant_id = p_tenant_id
           AND r.cancelled_at IS NULL
           AND r.completed_at IS NULL
           FOR UPDATE;

        IF FOUND THEN
            v_at := clock_timestamp();

            UPDATE public.business_deletion_requests AS r
               SET cancelled_at = v_at
             WHERE r.id = p_request_id
               AND r.tenant_id = p_tenant_id;

            IF v_approved THEN
                PERFORM t.id
                   FROM public.tenants AS t
                  WHERE t.id = p_tenant_id
                    AND t.suspension_reason = 'customer_request'
                    FOR NO KEY UPDATE;

                IF FOUND THEN
                    UPDATE public.tenants AS t
                       SET suspended_at = NULL,
                           suspension_reason = NULL
                     WHERE t.id = p_tenant_id;

                    INSERT INTO public.audit_log (tenant_id, actor_id, action, target, detail, at)
                    VALUES (p_tenant_id, v_admin, 'tenant.reinstated', p_tenant_id::text,
                            jsonb_build_object('actor_kind', 'operator'),
                            v_at);
                END IF;
            END IF;
        END IF;

        INSERT INTO public.operator_audit_log (kind, session_id, actor_admin_id, target_tenant_id)
        VALUES ('business_deletion_cancelled', v_session, v_admin, p_tenant_id);
    EXCEPTION
        WHEN integrity_constraint_violation THEN
            GET STACKED DIAGNOSTICS v_constraint = CONSTRAINT_NAME,
                                    v_state      = RETURNED_SQLSTATE;
            RAISE LOG 'op_cancel_business_deletion: a write failed constraint "%" (SQLSTATE %); refused',
                v_constraint, v_state;
            RAISE EXCEPTION 'op_cancel_business_deletion: cancellation refused'
                USING ERRCODE = 'invalid_parameter_value';
    END;
END;
$$;
-- +goose StatementEnd
ALTER FUNCTION public.op_cancel_business_deletion(text, uuid, uuid) OWNER TO tappa_opdefiner;
REVOKE ALL ON FUNCTION public.op_cancel_business_deletion(text, uuid, uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION public.op_cancel_business_deletion(text, uuid, uuid) TO tappa_operator;

-- ===========================================================================
-- 10. op_renotify_business_deletion -- "Run the erasure" (§2.9.6, A5-N11, B7-M1): the operator's row on
--     EVERY accepted call, and nothing else. The EFFECT is the handler's: from the ticketed read it
--     chooses the erasure notice (approved, open), the send-only notice (completed, confirmation
--     pending) or none -- the operator surface hands the application side an id pair and gains no write.
-- ===========================================================================
-- +goose StatementBegin
CREATE FUNCTION public.op_renotify_business_deletion(p_session text, p_tenant_id uuid, p_request_id uuid)
    RETURNS void
    LANGUAGE plpgsql
    VOLATILE
    SECURITY DEFINER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_session    uuid;
    v_admin      uuid;
    v_constraint text;
    v_state      text;
BEGIN
    SELECT t.session_id, t.admin_id
      INTO v_session, v_admin
      FROM public.op_touch_session(p_session) AS t;

    IF p_tenant_id IS NULL OR p_request_id IS NULL THEN
        RAISE EXCEPTION 'op_renotify_business_deletion: renotification refused'
            USING ERRCODE = 'invalid_parameter_value';
    END IF;

    BEGIN
        INSERT INTO public.operator_audit_log (kind, session_id, actor_admin_id, target_tenant_id)
        VALUES ('business_deletion_renotified', v_session, v_admin, p_tenant_id);
    EXCEPTION
        WHEN integrity_constraint_violation THEN
            GET STACKED DIAGNOSTICS v_constraint = CONSTRAINT_NAME,
                                    v_state      = RETURNED_SQLSTATE;
            RAISE LOG 'op_renotify_business_deletion: a write failed constraint "%" (SQLSTATE %); refused',
                v_constraint, v_state;
            RAISE EXCEPTION 'op_renotify_business_deletion: renotification refused'
                USING ERRCODE = 'invalid_parameter_value';
    END;
END;
$$;
-- +goose StatementEnd
ALTER FUNCTION public.op_renotify_business_deletion(text, uuid, uuid) OWNER TO tappa_opdefiner;
REVOKE ALL ON FUNCTION public.op_renotify_business_deletion(text, uuid, uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION public.op_renotify_business_deletion(text, uuid, uuid) TO tappa_operator;

-- ===========================================================================
-- 11. op_reinstate_tenant, REPLACED (§2.9.6, B6-M1, B7-M3b): 00063's body, and after the tenants lock a
--     PLAIN read of the business's deletion requests -- while one is approved and not cancelled the call
--     is a SILENT NO-OP: the same void, nothing on tenants, no tenant row, the operator's row only. A
--     named deviation from K15-11 (00063:1011-1013); a business with no such request is reinstated
--     exactly as before.
-- ===========================================================================
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION public.op_reinstate_tenant(p_session text, p_tenant_id uuid)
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

    IF p_tenant_id IS NULL THEN
        RAISE EXCEPTION 'op_reinstate_tenant: reinstatement refused'
            USING ERRCODE = 'invalid_parameter_value';
    END IF;

    BEGIN
        PERFORM t.id
           FROM public.tenants AS t
          WHERE t.id = p_tenant_id
            FOR NO KEY UPDATE;

        IF FOUND THEN
            v_at := clock_timestamp();

            IF NOT EXISTS (SELECT 1
                             FROM public.business_deletion_requests AS d
                            WHERE d.tenant_id = p_tenant_id
                              AND d.approved_at IS NOT NULL
                              AND d.cancelled_at IS NULL) THEN
                UPDATE public.tenants AS t
                   SET suspended_at = NULL,
                       suspension_reason = NULL
                 WHERE t.id = p_tenant_id;

                INSERT INTO public.audit_log (tenant_id, actor_id, action, target, detail, at)
                VALUES (p_tenant_id, v_admin, 'tenant.reinstated', p_tenant_id::text,
                        jsonb_build_object('actor_kind', 'operator'),
                        v_at);
            END IF;
        END IF;

        INSERT INTO public.operator_audit_log (kind, session_id, actor_admin_id, target_tenant_id)
        VALUES ('tenant_reinstated', v_session, v_admin, p_tenant_id);
    EXCEPTION
        WHEN integrity_constraint_violation THEN
            GET STACKED DIAGNOSTICS v_constraint = CONSTRAINT_NAME,
                                    v_state      = RETURNED_SQLSTATE;
            RAISE LOG 'op_reinstate_tenant: a write failed constraint "%" (SQLSTATE %); refused',
                v_constraint, v_state;
            RAISE EXCEPTION 'op_reinstate_tenant: reinstatement refused'
                USING ERRCODE = 'invalid_parameter_value';
    END;
END;
$$;
-- +goose StatementEnd
ALTER FUNCTION public.op_reinstate_tenant(text, uuid) OWNER TO tappa_opdefiner;
REVOKE ALL ON FUNCTION public.op_reinstate_tenant(text, uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION public.op_reinstate_tenant(text, uuid) TO tappa_operator;

-- +goose Down
SET LOCAL lock_timeout = '1s';

-- 🔴 A DOWN THAT WOULD ERASE A REQUEST REFUSES (00115's precedent): while an OPEN or COMPLETED request
-- exists (cancelled_at IS NULL) this Down stops and changes nothing -- an open one is a business's ask to
-- be deleted the operator owes an answer to, a completed one is the record that its erasure ran. With
-- only cancelled rows (or none) it takes everything back:
--   * the four functions go; op_reinstate_tenant goes back to 00063's body, op_begin_read and
--     op_read_audit to 00167's -- VERBATIM (replaced, so owners and ACLs stay);
--   * the read kind CHECK goes back to 00107's nine, the audit kind CHECK to 00167's thirty-one, the
--     tenant-write shape to 00063's five kinds -- each kind CHECK NOT VALID when a row of a kind outside
--     its set exists, VALIDATED when none does; the read shape goes;
--   * the table goes (with its trigger, its function and every grant that names it). The operator's
--     business_deletion_* rows STAY (operator_audit_log is append-only).
-- The tables are LOCKED FIRST, in one statement (downTables reads this list): the table itself (before it
-- is looked at -- a request could commit between an unlocked EXISTS and the DROP), the two operator tables
-- the ALTERs take, and the two the DROP's keys take.
LOCK TABLE public.business_deletion_requests, public.operator_audit_log, public.operator_read_tickets,
    public.admin_users, public.tenants
    IN ACCESS EXCLUSIVE MODE;

-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM public.business_deletion_requests WHERE cancelled_at IS NULL) THEN
        RAISE EXCEPTION 'migration 00185 Down refused: a business deletion request is open or completed, and dropping the table would erase it. The way back is the previous binary, not the schema. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

DROP FUNCTION IF EXISTS public.op_renotify_business_deletion(text, uuid, uuid);
DROP FUNCTION IF EXISTS public.op_cancel_business_deletion(text, uuid, uuid);
DROP FUNCTION IF EXISTS public.op_approve_business_deletion(text, uuid, uuid);
DROP FUNCTION IF EXISTS public.op_read_deletion_requests(text, text);

-- op_reinstate_tenant: 00063's Up body, VERBATIM.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION public.op_reinstate_tenant(p_session text, p_tenant_id uuid)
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

    IF p_tenant_id IS NULL THEN
        RAISE EXCEPTION 'op_reinstate_tenant: reinstatement refused'
            USING ERRCODE = 'invalid_parameter_value';
    END IF;

    BEGIN
        PERFORM t.id
           FROM public.tenants AS t
          WHERE t.id = p_tenant_id
            FOR NO KEY UPDATE;

        IF FOUND THEN
            v_at := clock_timestamp();

            UPDATE public.tenants AS t
               SET suspended_at = NULL,
                   suspension_reason = NULL
             WHERE t.id = p_tenant_id;

            INSERT INTO public.audit_log (tenant_id, actor_id, action, target, detail, at)
            VALUES (p_tenant_id, v_admin, 'tenant.reinstated', p_tenant_id::text,
                    jsonb_build_object('actor_kind', 'operator'),
                    v_at);
        END IF;

        INSERT INTO public.operator_audit_log (kind, session_id, actor_admin_id, target_tenant_id)
        VALUES ('tenant_reinstated', v_session, v_admin, p_tenant_id);
    EXCEPTION
        WHEN integrity_constraint_violation THEN
            GET STACKED DIAGNOSTICS v_constraint = CONSTRAINT_NAME,
                                    v_state      = RETURNED_SQLSTATE;
            RAISE LOG 'op_reinstate_tenant: a write failed constraint "%" (SQLSTATE %); refused',
                v_constraint, v_state;
            RAISE EXCEPTION 'op_reinstate_tenant: reinstatement refused'
                USING ERRCODE = 'invalid_parameter_value';
    END;
END;
$$;
-- +goose StatementEnd
ALTER FUNCTION public.op_reinstate_tenant(text, uuid) OWNER TO tappa_opdefiner;
REVOKE ALL ON FUNCTION public.op_reinstate_tenant(text, uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION public.op_reinstate_tenant(text, uuid) TO tappa_operator;

-- op_read_audit and op_begin_read: 00167's Up bodies, VERBATIM.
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

ALTER TABLE operator_read_tickets DROP CONSTRAINT operator_read_tickets_kind_check;
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM public.operator_read_tickets
                WHERE kind <> ALL (ARRAY['legal_versions', 'tenants', 'tenant_detail', 'tenant_plaques',
                                         'operator_audit', 'tenant_billing', 'tenant_vat', 'holdings',
                                         'oauth_clients'])) THEN
        ALTER TABLE public.operator_read_tickets ADD CONSTRAINT operator_read_tickets_kind_check
            CHECK (kind IN ('legal_versions', 'tenants', 'tenant_detail', 'tenant_plaques',
                            'operator_audit', 'tenant_billing', 'tenant_vat', 'holdings', 'oauth_clients'))
            NOT VALID;
    ELSE
        ALTER TABLE public.operator_read_tickets ADD CONSTRAINT operator_read_tickets_kind_check
            CHECK (kind IN ('legal_versions', 'tenants', 'tenant_detail', 'tenant_plaques',
                            'operator_audit', 'tenant_billing', 'tenant_vat', 'holdings', 'oauth_clients'));
    END IF;
END
$$;
-- +goose StatementEnd

ALTER TABLE operator_audit_log DROP CONSTRAINT IF EXISTS operator_audit_log_deletion_read_shape;
ALTER TABLE operator_audit_log DROP CONSTRAINT operator_audit_log_tenant_write_shape;
ALTER TABLE operator_audit_log ADD CONSTRAINT operator_audit_log_tenant_write_shape CHECK (
    kind <> ALL (ARRAY['tenant_vat_checked', 'tenant_api_enabled', 'tenant_api_disabled', 'tenant_suspended',
                       'tenant_reinstated'])
    OR (target_tenant_id IS NOT NULL AND target_admin_id IS NULL AND target_scope IS NULL
        AND page_number IS NULL AND page_size IS NULL AND detail = '{}'::jsonb)
);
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

DROP TABLE business_deletion_requests;
DROP FUNCTION IF EXISTS public.business_deletion_requests_state_is_one_way();
