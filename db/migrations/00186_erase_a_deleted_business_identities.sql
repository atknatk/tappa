-- 00186 -- Q13-S3 / M16-61 (ADR 0051 §2.9.7-§2.9.9, K-A, K-D): the IDENTITY SIDE of completing a business
-- deletion. Two functions join ADR 0031 §5.2's closed list -- CLAUDE.md §4.5 (3)'s FIFTH named exception (the
-- user's approval of 2026-11-25, M16-50; ADR 0051 §9, ADR 0031's "Not -- ADR 0051"):
--
--   identity_erase_member(p_tenant_id uuid, p_admin_user_id uuid) RETURNS void
--       one membership row of the business: its email -> 'deleted-<admin_users id>@deleted.invalid', its
--       password_hash -> a random bcrypt digest made here, status -> 'disabled', unlinked_at -> now();
--       identity_id STAYS (history; the link is cut by
--       unlinked_at, so K-14's mirror no longer writes the row -- 00102). If the row was a LIVE link
--       (identity_id set, unlinked_at NULL) and the identity has NO OTHER linked membership -- any row of the
--       same identity_id with unlinked_at NULL, whatever its status (ADR 0051 A4-D9) -- the identity is
--       anonymised too: its email -> 'deleted-<identity id>@deleted.invalid', its digest -> the same random
--       digest, its live admin_identity_resets and admin_identity_verifications -> cancelled_at (no DELETE:
--       ADR 0031 §5.1's deleters do not change). One admin.erased audit row of the business; its detail is
--       {} -- it never says whether the identity went too (ADR 0051 B5-low3).
--   identity_erase_tenant_invites(p_tenant_id uuid) RETURNS void
--       EVERY admin_invites row of the business (used, cancelled, pending): email ->
--       'deleted-<invite id>@deleted.invalid', full_name -> 'Deleted person'; the pending ones ->
--       cancelled_at. Called ONCE, after every membership row (ADR 0051 B7-M3a). One admin.invites.erased
--       audit row of the business (CLAUDE.md §4.5 (3): a function that writes a tenant writes its trail).
--
-- full_name is NOT in identity_erase_member's contract: tappa_app writes it ('Deleted person') AFTER the call,
-- in the same transaction, with RevokeAdminSessionsForAdmin (ADR 0051 B6-M2: the other order deadlocked on
-- PG17). The caller is the Go eraser of internal/domain/tenant (S5), bound by its type; this file writes no Go.
--
-- THE STRUCTURAL PREDICATES (identity_create_for_signup's precedent, ADR 0031 §5.2), the same in both, each a
-- silent return with nothing written (void: no answer depends on the state):
--   (1) p_tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid -- the transaction's own
--       business, the expression every RLS policy reads; NULL on either side returns;
--   (2) business_deletion_requests holds an APPROVED, OPEN request of that business (approved_at IS NOT NULL,
--       completed_at IS NULL, cancelled_at IS NULL), re-read with a PLAIN, UNLOCKED SELECT: the definer holds
--       a column SELECT only, and FOR UPDATE / FOR SHARE would need UPDATE (ADR 0051 B5-O1, measured on PG17).
--       The LOCK is the Go eraser's FOR UPDATE on the request row in the same transaction; the last guard is
--       00185's one-way trigger (completed_at only once approved and not cancelled);
--   (3) identity_erase_member only: the membership row is the business's (id AND tenant_id).
--
-- LOCK ORDER (ADR 0051 B5-O3, B7-M3a; 00072:985-990): per member, the identity's RESET advisory lock
-- ('admin-identity-reset:' || id -- identity_open_reset's, 00072/00102: it reads its recipient under that lock, so a
-- reset opened while the erasure runs either commits first and is cancelled by it, or runs after it and finds the
-- address gone -- 0 rows; 00102's S-1, in identity_change_email's order) -> the identity row FOR UPDATE -> EVERY
-- membership row of the identity FOR UPDATE -> the row itself FOR UPDATE (already among them when it is linked)
-- -> the decision -> the writes. The sentinel digest is made BEFORE the locks. The
-- row's identity_id is read once without a lock (to know which identity to lock first) and again under the
-- row's lock; if it moved in between (a link or an unlink committed), the call raises serialization_failure
-- (40001) and writes nothing -- the eraser's transaction is retried; the order is never inverted. Business
-- level: every membership row of the business FOR UPDATE -> the invitations.
--
-- THE SENTINEL (S20; 00079/00102's expression): bcrypt cost 12 of 32 random bytes discarded in the same
-- expression -- no constant in the repository, no digest from the caller (a caller's digest could fail 00069's
-- bcrypt CHECK, whose DETAIL prints the row).
--
-- GRANTS (ADR 0051 §2.9.4, §2.9.8; ADR 0031's "Not -- ADR 0051" items (4) and (5) -- nothing beyond them):
--   tappa_identitydefiner: SELECT (id, tenant_id, approved_at, completed_at, cancelled_at) ON
--   business_deletion_requests (predicate 2) and UPDATE (email, full_name, cancelled_at) ON admin_invites (the
--   second function; NOT tappa_app's -- identity_accept_invite matches the invitation's address against the
--   identity's, 00085:676, :712). Every other cell the bodies use is already the definer's (00071, 00072,
--   00077, 00101). EXECUTE on both: tappa_app alone (and the owner). No operator role reaches either.
--
-- SECRETS (CLAUDE.md §7): no address, digest or identity in a message, a LOG line or an audit detail.

-- +goose Up
SET LOCAL lock_timeout = '1s';

-- ---------------------------------------------------------------------------
-- 1. PRECONDITION
-- ---------------------------------------------------------------------------
-- +goose StatementBegin
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_roles WHERE rolname = 'tappa_identitydefiner') THEN
        RAISE EXCEPTION 'migration 00186 (Q13-S3) needs the cluster role tappa_identitydefiner and deliberately does not create it (ADR 0031 §5.2). Run the IDENTITY ROLE block of scripts/db-init/01-roles.sql, then migrate again. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF pg_catalog.to_regclass('public.business_deletion_requests') IS NULL
       OR pg_catalog.to_regclass('public.admin_invites') IS NULL THEN
        RAISE EXCEPTION 'migration 00186 (Q13-S3) reads business_deletion_requests (00185) and writes admin_invites (00077), and one of them is not there. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF pg_catalog.to_regprocedure('public.identity_erase_member(uuid, uuid)') IS NOT NULL
       OR pg_catalog.to_regprocedure('public.identity_erase_tenant_invites(uuid)') IS NOT NULL
       OR EXISTS (SELECT 1 FROM pg_catalog.pg_proc p WHERE p.proname IN ('identity_erase_member', 'identity_erase_tenant_invites')) THEN
        RAISE EXCEPTION 'migration 00186 (Q13-S3) creates identity_erase_member and identity_erase_tenant_invites, and one of them is already there. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    -- The sentinel digest is computed in SQL (S20): pgcrypto from scripts/db-init/01-roles.sql.
    IF pg_catalog.to_regprocedure('public.crypt(text,text)') IS NULL
       OR pg_catalog.to_regprocedure('public.gen_salt(text,integer)') IS NULL
       OR pg_catalog.to_regprocedure('public.gen_random_bytes(integer)') IS NULL
       OR NOT pg_catalog.has_function_privilege('tappa_identitydefiner', 'public.crypt(text,text)', 'EXECUTE')
       OR NOT pg_catalog.has_function_privilege('tappa_identitydefiner', 'public.gen_salt(text,integer)', 'EXECUTE')
       OR NOT pg_catalog.has_function_privilege('tappa_identitydefiner', 'public.gen_random_bytes(integer)', 'EXECUTE') THEN
        RAISE EXCEPTION 'migration 00186 (Q13-S3) computes the erasure sentinel with pgcrypto (crypt, gen_salt, gen_random_bytes in schema public, executable by tappa_identitydefiner) and they are not there. scripts/db-init/01-roles.sql creates the extension. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    -- The two new cells are this file's to give: no other path holds them yet.
    IF pg_catalog.has_column_privilege('tappa_identitydefiner', 'public.admin_invites', 'email', 'UPDATE')
       OR pg_catalog.has_column_privilege('tappa_identitydefiner', 'public.admin_invites', 'full_name', 'UPDATE')
       OR pg_catalog.has_column_privilege('tappa_identitydefiner', 'public.admin_invites', 'cancelled_at', 'UPDATE')
       OR pg_catalog.has_any_column_privilege('tappa_identitydefiner', 'public.business_deletion_requests', 'SELECT') THEN
        RAISE EXCEPTION 'migration 00186 (Q13-S3): tappa_identitydefiner already holds UPDATE on an admin_invites column this file grants, or SELECT on business_deletion_requests -- a grant made by hand. Revoke it, then migrate again. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

-- ---------------------------------------------------------------------------
-- 2. The definer's two new cells (ADR 0051 §2.9.4, §2.9.8)
-- ---------------------------------------------------------------------------
GRANT SELECT (id, tenant_id, approved_at, completed_at, cancelled_at) ON business_deletion_requests TO tappa_identitydefiner;
GRANT UPDATE (email, full_name, cancelled_at) ON admin_invites TO tappa_identitydefiner;

-- ---------------------------------------------------------------------------
-- 3. identity_erase_member
-- ---------------------------------------------------------------------------
-- +goose StatementBegin
CREATE FUNCTION public.identity_erase_member(p_tenant_id uuid, p_admin_user_id uuid)
    RETURNS void
    LANGUAGE plpgsql
    VOLATILE
    SECURITY DEFINER
    SET search_path = pg_catalog, pg_temp
AS $$
#variable_conflict error
DECLARE
    v_request  uuid;
    v_identity uuid;
    v_locked   uuid;
    v_unlinked timestamptz;
    v_alone    boolean;
    v_address  text;
    v_sentinel text;
BEGIN
    IF p_tenant_id IS NULL OR p_admin_user_id IS NULL THEN
        RETURN;
    END IF;

    -- (1) The caller's own business and no other: the transaction's tenant context.
    IF (p_tenant_id = NULLIF(pg_catalog.current_setting('app.tenant_id', true), '')::uuid) IS NOT TRUE THEN
        RETURN;
    END IF;

    -- (2) An approved, open request of that business -- a plain read (the lock is the eraser's).
    SELECT r.id INTO v_request
      FROM public.business_deletion_requests AS r
     WHERE r.tenant_id = p_tenant_id
       AND r.approved_at IS NOT NULL
       AND r.completed_at IS NULL
       AND r.cancelled_at IS NULL;
    IF NOT FOUND THEN
        RETURN;
    END IF;

    -- (3) The row is the business's. Read without a lock: which identity to lock first.
    SELECT a.identity_id INTO v_identity
      FROM public.admin_users AS a
     WHERE a.id = p_admin_user_id
       AND a.tenant_id = p_tenant_id;
    IF NOT FOUND THEN
        RETURN;
    END IF;

    -- The sentinel BEFORE the locks: bcrypt at cost 12 takes ~250 ms, and no sign-in of the person in another
    -- business should wait for it behind the identity's row. Random per call, used only if the call writes.
    v_sentinel := public.crypt(pg_catalog.encode(public.gen_random_bytes(32), 'hex'), public.gen_salt('bf', 12));

    -- The lock order: the identity's reset lock, the identity, every membership of it, then the row.
    IF v_identity IS NOT NULL THEN
        PERFORM pg_catalog.pg_advisory_xact_lock(pg_catalog.hashtextextended('admin-identity-reset:' || v_identity::text, 0));
        PERFORM 1 FROM public.admin_identities AS i WHERE i.id = v_identity FOR UPDATE;
        PERFORM 1 FROM public.admin_users AS m WHERE m.identity_id = v_identity FOR UPDATE;
    END IF;
    SELECT a.identity_id, a.unlinked_at INTO v_locked, v_unlinked
      FROM public.admin_users AS a
     WHERE a.id = p_admin_user_id
       AND a.tenant_id = p_tenant_id
       FOR UPDATE;
    -- A link or an unlink committed between the two reads: never lock a second identity after the row.
    IF coalesce(v_locked = v_identity, v_locked IS NULL AND v_identity IS NULL) IS NOT TRUE THEN
        RAISE EXCEPTION 'identity_erase_member: the membership changed while it was being erased; run the erasure again'
            USING ERRCODE = 'serialization_failure';
    END IF;

    -- The decision: a LIVE link whose identity holds no other linked membership, whatever its status.
    v_alone := false;
    IF v_identity IS NOT NULL AND v_unlinked IS NULL THEN
        PERFORM 1
          FROM public.admin_users AS o
         WHERE o.identity_id = v_identity
           AND o.unlinked_at IS NULL
           AND o.id <> p_admin_user_id;
        v_alone := NOT FOUND;
    END IF;
    IF v_alone THEN
        v_address := 'deleted-' || v_identity::text || '@deleted.invalid';
        -- 6b. THE ADDRESS RULE (M14-08a, 00076's predicate) on the placeholder the identity takes -- held like
        -- every other write of an identity's address (00102); a uuid's text always passes. NULL fails closed, and
        -- LOUDLY: a silent return would let the eraser complete over a row it did not erase.
        IF (pg_catalog.octet_length(v_address) <= 254
            AND pg_catalog.strpos(v_address, '=?') = 0
            AND v_address ~ '^[-A-Za-z0-9!#$%&''*+/=?^_`{|}~]+(\.[-A-Za-z0-9!#$%&''*+/=?^_`{|}~]+)*@([-A-Za-z0-9!#$%&''*+/=?^_`{|}~]+(\.[-A-Za-z0-9!#$%&''*+/=?^_`{|}~]+)*|\[((25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9][0-9]|[0-9])\.(25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9][0-9]|[0-9])\.(25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9][0-9]|[0-9])\.(25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9][0-9]|[0-9])|(([0-9A-Fa-f]{1,4}:){7}[0-9A-Fa-f]{1,4}|([0-9A-Fa-f]{1,4}:){6}(25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9][0-9]|[0-9])\.(25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9][0-9]|[0-9])\.(25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9][0-9]|[0-9])\.(25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9][0-9]|[0-9])|::([0-9A-Fa-f]{1,4}(:[0-9A-Fa-f]{1,4}){0,6})?|[0-9A-Fa-f]{1,4}::([0-9A-Fa-f]{1,4}(:[0-9A-Fa-f]{1,4}){0,5})?|[0-9A-Fa-f]{1,4}:[0-9A-Fa-f]{1,4}::([0-9A-Fa-f]{1,4}(:[0-9A-Fa-f]{1,4}){0,4})?|([0-9A-Fa-f]{1,4}:){2}[0-9A-Fa-f]{1,4}::([0-9A-Fa-f]{1,4}(:[0-9A-Fa-f]{1,4}){0,3})?|([0-9A-Fa-f]{1,4}:){3}[0-9A-Fa-f]{1,4}::([0-9A-Fa-f]{1,4}(:[0-9A-Fa-f]{1,4}){0,2})?|([0-9A-Fa-f]{1,4}:){4}[0-9A-Fa-f]{1,4}::([0-9A-Fa-f]{1,4}(:[0-9A-Fa-f]{1,4}){0,1})?|([0-9A-Fa-f]{1,4}:){5}[0-9A-Fa-f]{1,4}::([0-9A-Fa-f]{1,4})?|([0-9A-Fa-f]{1,4}:){6}[0-9A-Fa-f]{1,4}::|::([0-9A-Fa-f]{1,4}:){0,5}(25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9][0-9]|[0-9])\.(25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9][0-9]|[0-9])\.(25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9][0-9]|[0-9])\.(25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9][0-9]|[0-9])|[0-9A-Fa-f]{1,4}::([0-9A-Fa-f]{1,4}:){0,4}(25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9][0-9]|[0-9])\.(25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9][0-9]|[0-9])\.(25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9][0-9]|[0-9])\.(25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9][0-9]|[0-9])|[0-9A-Fa-f]{1,4}:[0-9A-Fa-f]{1,4}::([0-9A-Fa-f]{1,4}:){0,3}(25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9][0-9]|[0-9])\.(25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9][0-9]|[0-9])\.(25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9][0-9]|[0-9])\.(25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9][0-9]|[0-9])|([0-9A-Fa-f]{1,4}:){2}[0-9A-Fa-f]{1,4}::([0-9A-Fa-f]{1,4}:){0,2}(25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9][0-9]|[0-9])\.(25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9][0-9]|[0-9])\.(25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9][0-9]|[0-9])\.(25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9][0-9]|[0-9])|([0-9A-Fa-f]{1,4}:){3}[0-9A-Fa-f]{1,4}::([0-9A-Fa-f]{1,4}:){0,1}(25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9][0-9]|[0-9])\.(25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9][0-9]|[0-9])\.(25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9][0-9]|[0-9])\.(25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9][0-9]|[0-9])|([0-9A-Fa-f]{1,4}:){4}[0-9A-Fa-f]{1,4}::(25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9][0-9]|[0-9])\.(25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9][0-9]|[0-9])\.(25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9][0-9]|[0-9])\.(25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9][0-9]|[0-9])))\])$') IS NOT TRUE THEN
            RAISE EXCEPTION 'identity_erase_member: the placeholder address breaks the address rule, and nothing was written'
                USING ERRCODE = 'check_violation';
        END IF;
    END IF;

    UPDATE public.admin_users AS a
       SET email = 'deleted-' || p_admin_user_id::text || '@deleted.invalid',
           password_hash = v_sentinel,
           status = 'disabled',
           unlinked_at = pg_catalog.now()
     WHERE a.id = p_admin_user_id
       AND a.tenant_id = p_tenant_id;

    IF v_alone THEN
        UPDATE public.admin_identities AS i
           SET email = v_address,
               password_hash = v_sentinel
         WHERE i.id = v_identity;
        UPDATE public.admin_identity_resets AS r
           SET cancelled_at = pg_catalog.now()
         WHERE r.identity_id = v_identity
           AND r.used_at IS NULL
           AND r.cancelled_at IS NULL;
        UPDATE public.admin_identity_verifications AS v
           SET cancelled_at = pg_catalog.now()
         WHERE v.identity_id = v_identity
           AND v.used_at IS NULL
           AND v.cancelled_at IS NULL;
    END IF;

    -- The business's trail: the row, nothing about the identity.
    INSERT INTO public.audit_log (tenant_id, action, target, detail)
    VALUES (p_tenant_id, 'admin.erased', p_admin_user_id::text, '{}'::jsonb);
END;
$$;
-- +goose StatementEnd
ALTER FUNCTION public.identity_erase_member(uuid, uuid) OWNER TO tappa_identitydefiner;
REVOKE ALL ON FUNCTION public.identity_erase_member(uuid, uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION public.identity_erase_member(uuid, uuid) TO tappa_app;

-- ---------------------------------------------------------------------------
-- 4. identity_erase_tenant_invites
-- ---------------------------------------------------------------------------
-- +goose StatementBegin
CREATE FUNCTION public.identity_erase_tenant_invites(p_tenant_id uuid)
    RETURNS void
    LANGUAGE plpgsql
    VOLATILE
    SECURITY DEFINER
    SET search_path = pg_catalog, pg_temp
AS $$
#variable_conflict error
DECLARE
    v_request uuid;
BEGIN
    IF p_tenant_id IS NULL THEN
        RETURN;
    END IF;

    -- (1) The caller's own business and no other.
    IF (p_tenant_id = NULLIF(pg_catalog.current_setting('app.tenant_id', true), '')::uuid) IS NOT TRUE THEN
        RETURN;
    END IF;

    -- (2) An approved, open request of that business -- a plain read (the lock is the eraser's).
    SELECT r.id INTO v_request
      FROM public.business_deletion_requests AS r
     WHERE r.tenant_id = p_tenant_id
       AND r.approved_at IS NOT NULL
       AND r.completed_at IS NULL
       AND r.cancelled_at IS NULL;
    IF NOT FOUND THEN
        RETURN;
    END IF;

    -- The lock order: every membership row of the business, then the invitations.
    PERFORM 1 FROM public.admin_users AS a WHERE a.tenant_id = p_tenant_id FOR UPDATE;

    -- The pending ones close first (an invitation is never both used and cancelled -- 00077).
    UPDATE public.admin_invites AS i
       SET cancelled_at = pg_catalog.now()
     WHERE i.tenant_id = p_tenant_id
       AND i.used_at IS NULL
       AND i.cancelled_at IS NULL;
    -- Every row carries the placeholders (email_ascii, filled, <= 120 -- 00077:154-163).
    UPDATE public.admin_invites AS i
       SET email = 'deleted-' || i.id::text || '@deleted.invalid',
           full_name = 'Deleted person'
     WHERE i.tenant_id = p_tenant_id;

    INSERT INTO public.audit_log (tenant_id, action, target, detail)
    VALUES (p_tenant_id, 'admin.invites.erased', p_tenant_id::text, '{}'::jsonb);
END;
$$;
-- +goose StatementEnd
ALTER FUNCTION public.identity_erase_tenant_invites(uuid) OWNER TO tappa_identitydefiner;
REVOKE ALL ON FUNCTION public.identity_erase_tenant_invites(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION public.identity_erase_tenant_invites(uuid) TO tappa_app;

-- +goose Down
SET LOCAL lock_timeout = '1s';

-- 🔴 A DOWN THAT WOULD STRAND AN ERASURE REFUSES: while an APPROVED request that is neither completed nor
-- cancelled exists, the eraser still owes it these two functions, and this Down stops and changes nothing.
-- Otherwise it drops both functions and takes the definer's two cells back. The table is locked first (before
-- it is looked at -- an approval could commit between an unlocked EXISTS and the DROP).
LOCK TABLE public.business_deletion_requests IN SHARE MODE;

-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM public.business_deletion_requests
                WHERE approved_at IS NOT NULL AND completed_at IS NULL AND cancelled_at IS NULL) THEN
        RAISE EXCEPTION 'migration 00186 Down refused: an approved business deletion request is not completed, and its erasure needs identity_erase_member and identity_erase_tenant_invites. Complete or cancel it first. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

DROP FUNCTION public.identity_erase_tenant_invites(uuid);
DROP FUNCTION public.identity_erase_member(uuid, uuid);
REVOKE UPDATE (email, full_name, cancelled_at) ON admin_invites FROM tappa_identitydefiner;
REVOKE SELECT (id, tenant_id, approved_at, completed_at, cancelled_at) ON business_deletion_requests FROM tappa_identitydefiner;
