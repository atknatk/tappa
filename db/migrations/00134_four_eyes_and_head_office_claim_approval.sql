-- 00134 -- M17-50 (ADR 0037 §10 T148-3; ADR 0052 Ç1, Ç2 and the user decisions of 2026-12-09; docs/plan/m17-ik.md
-- M17-50): four eyes on a manual record, the owner's one narrow exception, every reviewer an active membership,
-- and a claim approved by head office alone -- in the database, under the domain's gates.
--
-- NORMATIVE SOURCES: the M17-50 card ("Kanal ayrımı SQL'de" -> "Dört göz (kemer)", "İki katman"; "Talep kararı");
-- ADR 0052 Ç2 ("Dört göz", its "tek, dar bir istisna"), open topic 17 -> (a); ADR 0037 §13's notes; M17-49's
-- hand-over (c): a tap record's review read neither the reviewer's membership nor its status.
--
-- 1. tappa_check_transaction_review -- redefined over 00133's body (same signature, same trigger). 00133's
--    clauses stay word for word and in their order (00005's checks and its forged-id clause, the link clause,
--    the manual record's head-office clause manual_review_needs_head_office). Two clauses follow them:
--      review_needs_active_reviewer  EVERY review (a tap record's too): the reviewer is an ACTIVE membership of
--                                    the record's business with a role. A reviewer that is no membership of it
--                                    (role NULL) or a disabled one is refused (fail-closed). A manual record's
--                                    reviewer met the stricter head-office clause already, so this one answers
--                                    for tap records in practice; it stands after that clause so a manual
--                                    record's refusal keeps 00133's name.
--      manual_review_four_eyes       a MANUAL record is not decided by its writer: the reviewer must be
--                                    distinct from transactions.entered_by (both admin_users ids, one space),
--                                    so somebody who later gained head-office rights still decides nothing
--                                    they wrote. ONE NARROW EXCEPTION (the user's decision of 2026-12-09, ADR
--                                    0052 Ç2): the reviewer is an OWNER and, at the moment of the decision,
--                                    there is NO OTHER eligible approver -- another owner who can sign in
--                                    (resolve_admin_owners_by_tenant, 00081) or another ACTIVE manager in 'all'
--                                    mode who is NOT the record's own person's login (that one cannot
--                                    decide this record -- the link clause -- so they are no approver of it:
--                                    the card's correction of 2026-12-13). An owner linked to the person stays
--                                    in the set: an owner decides their own record (self_decided, ADR 0037 §4).
--                                    The set is read AFTER the owners' lock (FOR SHARE on the business's
--                                    active owner rows, in id order -- the rows Memberships.Change and
--                                    Scopes.Set lock FOR NO KEY UPDATE first, so a role change or a widening to
--                                    'all' and this decision serialise: whichever commits second sees the
--                                    first). unlinked_at is not read (ADR 0031 R16 -- tappa_app cannot): a
--                                    refused 'all' manager row still counts as an approver and closes the
--                                    exception (the named cost; the owner disables that row and it opens), a
--                                    refused owner does not count (the resolver filters it). The exception is
--                                    taken only in the record's own business's context (app.tenant_id =
--                                    NEW.tenant_id): the resolver answers nothing outside it, and an empty
--                                    answer must not read as "no other approver" -- fail-closed.
--    Its stamp (self_reviewed_own_entry) is the domain's trail row, not this trigger's.
-- 2. tappa_check_punch_claim_decision -- redefined over 00133's body: an APPROVAL needs a decider who is an
--    ACTIVE owner or an ACTIVE manager in 'all' mode (claim_approval_needs_head_office; open topic 17 -> (a):
--    a branch manager does not approve a claim). A REJECTION passes in every mode, as before. The decider's
--    role, mode and status are read in 00133's one statement (the person held FOR SHARE). An approval writes
--    its manual record first (ADR 0032 §C.4), and 00133's manual trigger refuses a 'locations' writer's 'ok'
--    record already (manual_record_ok_writer); this arm refuses the approval that names a record written any
--    other way. And EVERY decision -- a rejection too -- needs an ACTIVE membership of the business with a role
--    (claim_decision_needs_active_decider, the review's review_needs_active_reviewer's twin).
--
-- The new refusals carry no id (23514 with a CONSTRAINT name: internal/domain maps them by the name). SECURITY
-- INVOKER written out, search_path pinned, EXECUTE in the owner alone (CREATE OR REPLACE keeps the ACL; the
-- REVOKE is written again). lock_timeout first (00054's rule); the two CREATE OR REPLACE take no table lock.
-- The Down puts 00133's two bodies back, character for character.

-- +goose Up
SET LOCAL lock_timeout = '1s';

-- +goose StatementBegin
DO $$
BEGIN
    IF pg_catalog.to_regprocedure('public.tappa_check_manual_transaction()') IS NULL
       OR pg_catalog.to_regprocedure('public.resolve_admin_owners_by_tenant(uuid)') IS NULL THEN
        RAISE EXCEPTION 'migration 00134 (M17-50) follows 00133 and 00081: tappa_check_manual_transaction or resolve_admin_owners_by_tenant is not there. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF EXISTS (SELECT 1 FROM pg_catalog.pg_proc
                WHERE oid = 'public.tappa_check_transaction_review()'::pg_catalog.regprocedure
                  AND prosrc LIKE '%manual_review_four_eyes%') THEN
        RAISE EXCEPTION 'migration 00134 (M17-50) adds the four-eyes clause to tappa_check_transaction_review, and it is already there. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

-- ------------------------------------------------------------------- 1. the flagged record's review --
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION public.tappa_check_transaction_review()
    RETURNS trigger
    LANGUAGE plpgsql
    SECURITY INVOKER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_verdict     text;
    v_employee_id uuid;
    v_channel     text;
    v_entered_by  uuid;
    v_link        uuid;
    v_role        text;
    v_mode        text;
    v_status      text;
    v_other       boolean;
BEGIN
    IF TG_WHEN <> 'BEFORE' OR TG_LEVEL <> 'ROW' OR TG_OP <> 'INSERT'
       OR TG_RELID <> 'public.transaction_reviews'::pg_catalog.regclass THEN
        RAISE EXCEPTION 'tappa_check_transaction_review: bound to a table or an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;

    SELECT t.verdict, t.employee_id, t.channel, t.entered_by
      INTO v_verdict, v_employee_id, v_channel, v_entered_by
      FROM public.transactions AS t
     WHERE t.id = NEW.transaction_id
       AND t.tenant_id = NEW.tenant_id;

    IF NOT FOUND THEN
        RAISE EXCEPTION
            'review target transaction % not found in tenant %',
            NEW.transaction_id, NEW.tenant_id
            USING ERRCODE = 'foreign_key_violation';
    END IF;

    IF v_verdict <> 'flag' THEN
        RAISE EXCEPTION
            'only flag transactions are reviewable; % has verdict %',
            NEW.transaction_id, v_verdict
            USING ERRCODE = 'check_violation';
    END IF;

    -- 00005's clause, kept: it compares an admin id with an employee id and holds only for a forged one.
    IF NEW.reviewer_id = v_employee_id THEN
        RAISE EXCEPTION
            'self-review forbidden: reviewer equals the reviewed employee'
            USING ERRCODE = 'check_violation';
    END IF;

    -- The record's person, their link and the reviewer's membership: one statement, the person held (00133).
    SELECT e.admin_user_id, a.role, a.scope_mode, a.status
      INTO v_link, v_role, v_mode, v_status
      FROM public.employees AS e
      LEFT JOIN public.admin_users AS a
             ON a.id = NEW.reviewer_id
            AND a.tenant_id = NEW.tenant_id
     WHERE e.id = v_employee_id
       AND e.tenant_id = NEW.tenant_id
       FOR SHARE OF e;

    IF v_link = NEW.reviewer_id AND v_role IS DISTINCT FROM 'owner' THEN
        RAISE EXCEPTION
            'self-review forbidden: the reviewer''s login is linked to the reviewed employee'
            USING ERRCODE = 'check_violation';
    END IF;

    -- A manual record's reviewer is an ACTIVE owner or an ACTIVE manager in 'all' mode (00133).
    IF v_channel = 'manual'
       AND NOT coalesce(v_role IS NOT NULL AND v_status = 'active' AND (v_role = 'owner' OR v_mode = 'all'), false) THEN
        RAISE EXCEPTION
            'manual record review: the reviewer is not an active owner or an active manager of the whole business'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'manual_review_needs_head_office';
    END IF;

    -- M17-50 (M17-49's hand-over (c)): EVERY review's reviewer is an active membership of this business.
    IF NOT coalesce(v_role IS NOT NULL AND v_status = 'active', false) THEN
        RAISE EXCEPTION
            'review: the reviewer is not an active manager login of the record''s business'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'review_needs_active_reviewer';
    END IF;

    -- M17-50: four eyes on a manual record; the owner's one narrow exception.
    IF v_channel = 'manual' AND NOT (NEW.reviewer_id IS DISTINCT FROM v_entered_by) THEN
        v_other := true;
        IF v_role = 'owner'
           AND NEW.tenant_id = NULLIF(pg_catalog.current_setting('app.tenant_id', true), '')::uuid THEN
            -- The owners' lock first, then the set (M17-03's order).
            PERFORM 1
               FROM public.admin_users AS o
              WHERE o.tenant_id = NEW.tenant_id
                AND o.role = 'owner'
                AND o.status = 'active'
              ORDER BY o.id
                FOR SHARE;
            v_other := EXISTS (SELECT 1
                                 FROM public.resolve_admin_owners_by_tenant(NEW.tenant_id) AS r
                                WHERE r.admin_user_id <> NEW.reviewer_id)
                    OR EXISTS (SELECT 1
                                 FROM public.admin_users AS m
                                WHERE m.tenant_id = NEW.tenant_id
                                  AND m.id <> NEW.reviewer_id
                                  AND m.role = 'manager'
                                  AND m.status = 'active'
                                  AND m.scope_mode = 'all'
                                  -- not the record's own person's login: they cannot decide this record
                                  -- (the link clause above), so they are no approver of it (M17-50 fix
                                  -- round 1, the card's correction of 2026-12-13). v_link was read with
                                  -- the person held FOR SHARE.
                                  AND m.id IS DISTINCT FROM v_link);
        END IF;
        IF v_other THEN
            RAISE EXCEPTION
                'manual record review: its writer does not decide it while another owner or head-office manager can'
                USING ERRCODE = 'check_violation', CONSTRAINT = 'manual_review_four_eyes';
        END IF;
    END IF;

    RETURN NEW;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION public.tappa_check_transaction_review() FROM PUBLIC;

-- ---------------------------------------------------------------------- 2. the claim's decision --
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION public.tappa_check_punch_claim_decision()
    RETURNS trigger
    LANGUAGE plpgsql
    SECURITY INVOKER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_ctx        uuid;
    v_employee   uuid;
    v_kind       text;
    v_anchor     uuid;
    v_created    timestamptz;
    v_anchor_at  timestamptz;
    v_link       uuid;
    v_role       text;
    v_mode       text;
    v_status     text;
    t_employee   uuid;
    t_type       text;
    t_channel    text;
    t_at         timestamptz;
    t_by         uuid;
    t_created    timestamptz;
BEGIN
    IF TG_WHEN <> 'BEFORE' OR TG_LEVEL <> 'ROW' OR TG_OP <> 'INSERT'
       OR TG_RELID <> 'public.punch_claim_decisions'::pg_catalog.regclass THEN
        RAISE EXCEPTION 'tappa_check_punch_claim_decision: bound to a table or an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    v_ctx := NULLIF(current_setting('app.tenant_id', true), '')::uuid;

    SELECT c.employee_id, c.kind, c.anchor_transaction_id, c.created_at
      INTO v_employee, v_kind, v_anchor, v_created
      FROM public.punch_claims AS c
     WHERE c.id = NEW.claim_id
       AND c.tenant_id = NEW.tenant_id;
    IF NOT FOUND THEN
        -- the header: refused in the decision's own tenant's context, else the WITH CHECK's or the FK's
        IF NEW.tenant_id = v_ctx THEN
            RAISE EXCEPTION 'punch claim decision: the claim is not visible in its own tenant''s context'
                USING ERRCODE = 'check_violation';
        END IF;
        RETURN NEW;
    END IF;

    -- 00068's clause, kept: an admin id against an employee id, it holds only for a forged one.
    IF NEW.decided_by = v_employee THEN
        RAISE EXCEPTION 'punch claim decision: the decider is the claimant'
            USING ERRCODE = 'check_violation';
    END IF;

    -- M17-49: the claimant's row linked to the decider, who is not an owner -- an approval and a rejection
    -- alike. The person and the decider's membership in one statement, the person held.
    SELECT e.admin_user_id, a.role, a.scope_mode, a.status
      INTO v_link, v_role, v_mode, v_status
      FROM public.employees AS e
      LEFT JOIN public.admin_users AS a
             ON a.id = NEW.decided_by
            AND a.tenant_id = NEW.tenant_id
     WHERE e.id = v_employee
       AND e.tenant_id = NEW.tenant_id
       FOR SHARE OF e;
    IF v_link = NEW.decided_by AND v_role IS DISTINCT FROM 'owner' THEN
        RAISE EXCEPTION 'punch claim decision: the decider is the claimant (their login is linked to the claimant''s employee row)'
            USING ERRCODE = 'check_violation';
    END IF;

    -- M17-50 (open topic 17 -> (a)): an approval is head office's -- an active owner or an active manager in
    -- 'all' mode. A rejection passes in every mode.
    IF NEW.outcome = 'approved'
       AND NOT coalesce(v_role IS NOT NULL AND v_status = 'active' AND (v_role = 'owner' OR v_mode = 'all'), false) THEN
        RAISE EXCEPTION 'punch claim decision: an approval needs an active owner or an active manager of the whole business'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'claim_approval_needs_head_office';
    END IF;

    -- M17-50 (fix round 1): EVERY decision -- a rejection too -- is an active membership's of this business
    -- (the review's review_needs_active_reviewer, its twin). An approval met the stricter arm above already.
    IF NOT coalesce(v_role IS NOT NULL AND v_status = 'active', false) THEN
        RAISE EXCEPTION 'punch claim decision: the decider is not an active manager login of the claim''s business'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'claim_decision_needs_active_decider';
    END IF;

    IF NEW.transaction_id IS NULL THEN
        -- a rejection; the shape CHECK holds the rest
        RETURN NEW;
    END IF;

    SELECT t.employee_id, t.type, t.channel, t.occurred_at, t.entered_by, t.created_at
      INTO t_employee, t_type, t_channel, t_at, t_by, t_created
      FROM public.transactions AS t
     WHERE t.id = NEW.transaction_id
       AND t.tenant_id = NEW.tenant_id;
    IF NOT FOUND THEN
        IF NEW.tenant_id = v_ctx THEN
            RAISE EXCEPTION 'punch claim decision: the approving record is not visible in its own tenant''s context'
                USING ERRCODE = 'check_violation';
        END IF;
        RETURN NEW;
    END IF;

    IF t_channel <> 'manual' THEN
        RAISE EXCEPTION 'punch claim decision: an approval names the manual record it wrote'
            USING ERRCODE = 'check_violation';
    END IF;
    IF t_employee IS DISTINCT FROM v_employee THEN
        RAISE EXCEPTION 'punch claim decision: the approving record is another person''s'
            USING ERRCODE = 'check_violation';
    END IF;
    IF t_type IS DISTINCT FROM v_kind THEN
        RAISE EXCEPTION 'punch claim decision: the approving record is not the claimed direction'
            USING ERRCODE = 'check_violation';
    END IF;
    IF t_at IS DISTINCT FROM NEW.approved_at THEN
        RAISE EXCEPTION 'punch claim decision: the approving record is not at the approved moment'
            USING ERRCODE = 'check_violation';
    END IF;
    IF t_by IS DISTINCT FROM NEW.decided_by THEN
        RAISE EXCEPTION 'punch claim decision: the approving record was entered by somebody else'
            USING ERRCODE = 'check_violation';
    END IF;
    IF NOT t_created >= v_created THEN
        RAISE EXCEPTION 'punch claim decision: the approving record was written before the claim'
            USING ERRCODE = 'check_violation';
    END IF;

    -- The claim's anchor is its tenant's (the claim's composite FK) and immutable; the claim was
    -- visible, so an unseen anchor is a policy hiding it -- refused whatever the context.
    SELECT a.occurred_at
      INTO v_anchor_at
      FROM public.transactions AS a
     WHERE a.id = v_anchor
       AND a.tenant_id = NEW.tenant_id;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'punch claim decision: the claim''s anchor is not visible'
            USING ERRCODE = 'check_violation';
    END IF;
    -- tappa_check_punch_claim's rule on claimed_at, again on the approved moment: an out after the
    -- open in, an in before the orphan out, both strictly.
    IF (v_kind = 'out' AND NOT NEW.approved_at > v_anchor_at)
       OR (v_kind = 'in' AND NOT NEW.approved_at < v_anchor_at) THEN
        RAISE EXCEPTION 'punch claim decision: the approved moment is on the wrong side of the anchor'
            USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION public.tappa_check_punch_claim_decision() FROM PUBLIC;

-- +goose Down
-- 00133's two bodies, character for character (TestFourEyes00134_TheDownGivesBack00133sBodies compares them with
-- 00133's file). No refusal: the Down only takes away checks 00134 added; 00133's refusals stay.
SET LOCAL lock_timeout = '1s';

-- 00133's tappa_check_punch_claim_decision.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION public.tappa_check_punch_claim_decision()
    RETURNS trigger
    LANGUAGE plpgsql
    SECURITY INVOKER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_ctx        uuid;
    v_employee   uuid;
    v_kind       text;
    v_anchor     uuid;
    v_created    timestamptz;
    v_anchor_at  timestamptz;
    v_link       uuid;
    v_role       text;
    t_employee   uuid;
    t_type       text;
    t_channel    text;
    t_at         timestamptz;
    t_by         uuid;
    t_created    timestamptz;
BEGIN
    IF TG_WHEN <> 'BEFORE' OR TG_LEVEL <> 'ROW' OR TG_OP <> 'INSERT'
       OR TG_RELID <> 'public.punch_claim_decisions'::pg_catalog.regclass THEN
        RAISE EXCEPTION 'tappa_check_punch_claim_decision: bound to a table or an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    v_ctx := NULLIF(current_setting('app.tenant_id', true), '')::uuid;

    SELECT c.employee_id, c.kind, c.anchor_transaction_id, c.created_at
      INTO v_employee, v_kind, v_anchor, v_created
      FROM public.punch_claims AS c
     WHERE c.id = NEW.claim_id
       AND c.tenant_id = NEW.tenant_id;
    IF NOT FOUND THEN
        -- the header: refused in the decision's own tenant's context, else the WITH CHECK's or the FK's
        IF NEW.tenant_id = v_ctx THEN
            RAISE EXCEPTION 'punch claim decision: the claim is not visible in its own tenant''s context'
                USING ERRCODE = 'check_violation';
        END IF;
        RETURN NEW;
    END IF;

    -- 00068's clause, kept: an admin id against an employee id, it holds only for a forged one.
    IF NEW.decided_by = v_employee THEN
        RAISE EXCEPTION 'punch claim decision: the decider is the claimant'
            USING ERRCODE = 'check_violation';
    END IF;

    -- M17-49: the claimant's row linked to the decider, who is not an owner -- an approval and a rejection
    -- alike. The person and the decider's membership in one statement, the person held.
    SELECT e.admin_user_id, a.role
      INTO v_link, v_role
      FROM public.employees AS e
      LEFT JOIN public.admin_users AS a
             ON a.id = NEW.decided_by
            AND a.tenant_id = NEW.tenant_id
     WHERE e.id = v_employee
       AND e.tenant_id = NEW.tenant_id
       FOR SHARE OF e;
    IF v_link = NEW.decided_by AND v_role IS DISTINCT FROM 'owner' THEN
        RAISE EXCEPTION 'punch claim decision: the decider is the claimant (their login is linked to the claimant''s employee row)'
            USING ERRCODE = 'check_violation';
    END IF;

    IF NEW.transaction_id IS NULL THEN
        -- a rejection; the shape CHECK holds the rest
        RETURN NEW;
    END IF;

    SELECT t.employee_id, t.type, t.channel, t.occurred_at, t.entered_by, t.created_at
      INTO t_employee, t_type, t_channel, t_at, t_by, t_created
      FROM public.transactions AS t
     WHERE t.id = NEW.transaction_id
       AND t.tenant_id = NEW.tenant_id;
    IF NOT FOUND THEN
        IF NEW.tenant_id = v_ctx THEN
            RAISE EXCEPTION 'punch claim decision: the approving record is not visible in its own tenant''s context'
                USING ERRCODE = 'check_violation';
        END IF;
        RETURN NEW;
    END IF;

    IF t_channel <> 'manual' THEN
        RAISE EXCEPTION 'punch claim decision: an approval names the manual record it wrote'
            USING ERRCODE = 'check_violation';
    END IF;
    IF t_employee IS DISTINCT FROM v_employee THEN
        RAISE EXCEPTION 'punch claim decision: the approving record is another person''s'
            USING ERRCODE = 'check_violation';
    END IF;
    IF t_type IS DISTINCT FROM v_kind THEN
        RAISE EXCEPTION 'punch claim decision: the approving record is not the claimed direction'
            USING ERRCODE = 'check_violation';
    END IF;
    IF t_at IS DISTINCT FROM NEW.approved_at THEN
        RAISE EXCEPTION 'punch claim decision: the approving record is not at the approved moment'
            USING ERRCODE = 'check_violation';
    END IF;
    IF t_by IS DISTINCT FROM NEW.decided_by THEN
        RAISE EXCEPTION 'punch claim decision: the approving record was entered by somebody else'
            USING ERRCODE = 'check_violation';
    END IF;
    IF NOT t_created >= v_created THEN
        RAISE EXCEPTION 'punch claim decision: the approving record was written before the claim'
            USING ERRCODE = 'check_violation';
    END IF;

    -- The claim's anchor is its tenant's (the claim's composite FK) and immutable; the claim was
    -- visible, so an unseen anchor is a policy hiding it -- refused whatever the context.
    SELECT a.occurred_at
      INTO v_anchor_at
      FROM public.transactions AS a
     WHERE a.id = v_anchor
       AND a.tenant_id = NEW.tenant_id;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'punch claim decision: the claim''s anchor is not visible'
            USING ERRCODE = 'check_violation';
    END IF;
    -- tappa_check_punch_claim's rule on claimed_at, again on the approved moment: an out after the
    -- open in, an in before the orphan out, both strictly.
    IF (v_kind = 'out' AND NOT NEW.approved_at > v_anchor_at)
       OR (v_kind = 'in' AND NOT NEW.approved_at < v_anchor_at) THEN
        RAISE EXCEPTION 'punch claim decision: the approved moment is on the wrong side of the anchor'
            USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION public.tappa_check_punch_claim_decision() FROM PUBLIC;

-- 00133's tappa_check_transaction_review.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION public.tappa_check_transaction_review()
    RETURNS trigger
    LANGUAGE plpgsql
    SECURITY INVOKER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_verdict     text;
    v_employee_id uuid;
    v_channel     text;
    v_link        uuid;
    v_role        text;
    v_mode        text;
    v_status      text;
BEGIN
    IF TG_WHEN <> 'BEFORE' OR TG_LEVEL <> 'ROW' OR TG_OP <> 'INSERT'
       OR TG_RELID <> 'public.transaction_reviews'::pg_catalog.regclass THEN
        RAISE EXCEPTION 'tappa_check_transaction_review: bound to a table or an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;

    SELECT t.verdict, t.employee_id, t.channel
      INTO v_verdict, v_employee_id, v_channel
      FROM public.transactions AS t
     WHERE t.id = NEW.transaction_id
       AND t.tenant_id = NEW.tenant_id;

    IF NOT FOUND THEN
        RAISE EXCEPTION
            'review target transaction % not found in tenant %',
            NEW.transaction_id, NEW.tenant_id
            USING ERRCODE = 'foreign_key_violation';
    END IF;

    IF v_verdict <> 'flag' THEN
        RAISE EXCEPTION
            'only flag transactions are reviewable; % has verdict %',
            NEW.transaction_id, v_verdict
            USING ERRCODE = 'check_violation';
    END IF;

    -- 00005's clause, kept: it compares an admin id with an employee id and holds only for a forged one.
    IF NEW.reviewer_id = v_employee_id THEN
        RAISE EXCEPTION
            'self-review forbidden: reviewer equals the reviewed employee'
            USING ERRCODE = 'check_violation';
    END IF;

    -- The record's person, their link and the reviewer's membership (its status read, not joined on: the
    -- link clause below is a tap record's rule too, and a tap record's review is not this file's to
    -- change): one statement, the person held.
    SELECT e.admin_user_id, a.role, a.scope_mode, a.status
      INTO v_link, v_role, v_mode, v_status
      FROM public.employees AS e
      LEFT JOIN public.admin_users AS a
             ON a.id = NEW.reviewer_id
            AND a.tenant_id = NEW.tenant_id
     WHERE e.id = v_employee_id
       AND e.tenant_id = NEW.tenant_id
       FOR SHARE OF e;

    IF v_link = NEW.reviewer_id AND v_role IS DISTINCT FROM 'owner' THEN
        RAISE EXCEPTION
            'self-review forbidden: the reviewer''s login is linked to the reviewed employee'
            USING ERRCODE = 'check_violation';
    END IF;

    -- A manual record's reviewer is an ACTIVE owner or an ACTIVE manager in 'all' mode. No membership row
    -- (role NULL) and a disabled one are neither: coalesce turns the unknown into a refusal (fail-closed).
    IF v_channel = 'manual'
       AND NOT coalesce(v_role IS NOT NULL AND v_status = 'active' AND (v_role = 'owner' OR v_mode = 'all'), false) THEN
        RAISE EXCEPTION
            'manual record review: the reviewer is not an active owner or an active manager of the whole business'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'manual_review_needs_head_office';
    END IF;

    RETURN NEW;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION public.tappa_check_transaction_review() FROM PUBLIC;
