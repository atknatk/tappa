-- 00133 -- M17-49 (ADR 0037 §4 "Tetikleyiciler", §10 T148-1; docs/plan/m17-ik.md M17-49, "Karar
-- tetikleyicileri" and "M17 eki -- DB kemeri"): a manager login linked to an employee row decides nothing
-- about that row, in the database.
--
-- NORMATIVE SOURCES: the M17-49 card; ADR 0037 §4 (the table: a linked manager is refused on their own
-- flagged record and claim -- approval and rejection alike; their own manual record is never 'ok'; a linked
-- owner passes; an unlinked login is untouched); ADR 0052 Ç2 and its user decisions of 2026-12-09 (open topic
-- 16 -> (a): a linked head-office manager writes no own manual record at a partner's venue; no pending manual
-- record at a partner's venue -- a derivation); ADR 0037 §13.
--
-- WHAT A LINK IS: employees.admin_user_id (00129) -- the admin_users row of the same person. A record's
-- employee row is read with its link and the decider's membership in ONE statement, FOR SHARE OF the
-- employee row (ADR 0037 §4's TOCTOU: under READ COMMITTED a link written meanwhile either waits for this
-- transaction or is seen). A race with a role change is accepted: both acts are the owner's (ADR 0037 §4).
-- tappa_app reads admin_users.role, status and scope_mode (00017, 00122): the bodies run as the writer.
--
-- 1. tappa_check_transaction_review (00005, BEFORE INSERT ON transaction_reviews) -- redefined, same
--    signature, same trigger, same SQLSTATE (23514) and the same message PREFIX ("self-review forbidden":
--    internal/domain/review maps it to ErrSelfReview today):
--      * 00005's checks unchanged, its self-review clause kept as written (reviewer_id = the record's
--        employees.id: two id spaces, it holds only for a forged id -- ADR 0037 §1.1; the forged-id tests read it);
--      * NEW: the record's employee row is linked to the reviewer and the reviewer is not an owner -> refused,
--        whatever the outcome (approval and rejection);
--      * NEW (M17 addition, ADR 0052 Ç2's belt): on a MANUAL record the reviewer must be an ACTIVE owner or an
--        ACTIVE manager in 'all' mode -- a branch manager ('locations') decides no manual record. A reviewer
--        that is no membership of the business, or a disabled one, is neither, and is refused (fail-closed).
--        Tap records are untouched: their review checks neither the reviewer's membership nor its status (as
--        before M17-49; the card's M17-50 hand-off).
-- 2. tappa_check_punch_claim_decision (00068, BEFORE INSERT ON punch_claim_decisions) -- redefined, same
--    signature and trigger: the claimant's employee row is linked to the decider and the decider is not an
--    owner -> refused (23514, its message carries 00068's "the decider is the claimant": internal/domain/claim
--    maps it to ErrSelfDecision today), approval and rejection alike. An approval writes its manual record
--    first ('ok', entered_by = the decider, ADR 0032 §C.4), and 3. below refuses that record already: a
--    linked manager's own (manual_record_self_ok) and ANY branch manager's (manual_record_ok_writer -- so a
--    branch manager approves no claim). This arm is what refuses a linked manager's REJECTION, and the
--    approval when the record was written another way. A branch manager's REJECTION of somebody else's
--    claim still passes: no record is written and this function reads no scope -- M17-50's (the card).
-- 3. tappa_check_manual_transaction -- NEW, BEFORE INSERT ON transactions WHEN (NEW.channel = 'manual'):
--    the WHEN is in the trigger's definition, so a tap's INSERT (nfc, qr, qr_live) never enters the
--    function (TestSelfDecisions00133_ATapNeverEntersTheManualFunction measures it with the body replaced by
--    one that refuses everything); and should the WHEN be lost, the body returns a non-manual row
--    untouched -- it skips, it does not raise (§4.6; TestSelfDecisions00133_WithoutItsWhenATapIsStillWritten).
--    Its arms, in order -- each refusal names its arm (CONSTRAINT), so a test pins every arm by name even
--    where a later arm would refuse the same row too (defence in depth: the card asks for each):
--      manual_record_writer       entered_by is not an ACTIVE admin_users row of NEW.tenant_id (none, another
--                                 business's, disabled, NULL) -- the positive rule's root: no row names a writer
--                                 that cannot be resolved (ADR 0052 Ç2 "entered_by çözülmezse ret"). A row whose
--                                 person is not this business's is left to the composite key (23503), the
--                                 writer still read first;
--      manual_record_self_site    a linked non-owner's OWN record at a partner's venue (site_tenant_id set),
--                                 'ok' or 'flag' (open topic 16 -> (a), the user's decision 2026-12-09);
--      manual_record_branch_site  a 'locations' writer's record at a partner's venue, 'flag' too (00112's
--                                 holding manual row: a branch manager writes none);
--      manual_record_site_pending a 'flag' record at a partner's venue, whoever writes it -- an owner too: a
--                                 pending holding manual row's decision would reach the site's projection
--                                 (00112's holding_feed, approved/rejected), so none is born (a derivation of
--                                 Ç2 and open topic 16);
--      manual_record_ok_writer    an 'ok' record needs an owner or an 'all' manager as its writer (the
--                                 positive 'ok' rule; a branch manager's record is 'flag' only);
--      manual_record_self_ok      a linked non-owner's OWN record is never 'ok' (ADR 0037 §9 question 2 (a):
--                                 it is written 'flag' and waits for another decider).
--    A linked OWNER passes every self arm (ADR 0037 §2's owner default); the self_decided stamp of that
--    record is the domain's trail row (ADR 0037 §10, T148-3 -- M17-50), not this trigger's.
--
-- WHY 23514 WITH A CONSTRAINT NAME: the refusal of a manual record is a rule of the row, like 00005's; the
-- name lets M17-50's error mapping (ADR 0037 §10, T148-3) tell the arms apart without reading the message.
-- The messages this file adds carry no id; 00005's two kept messages (a record not found in the tenant, a
-- record that is not a flag) carry the record's and the tenant's ids, as they did before.
--
-- SECURITY INVOKER written out, owned by tappa_owner, search_path pinned, EXECUTE in the owner alone (T138's
-- shape; the two redefined functions keep their REVOKE -- CREATE OR REPLACE keeps the ACL, and the REVOKE is
-- written again). Bodies assert their binding (TG_RELID, TG_OP).
--
-- lock_timeout 1 s, THE FIRST STATEMENT (00054's rule): CREATE TRIGGER takes SHARE ROW EXCLUSIVE on
-- transactions -- every tap's INSERT waits behind it until the commit. The file is one short transaction; the
-- two CREATE OR REPLACE take no table lock.

-- +goose Up
SET LOCAL lock_timeout = '1s';

-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_catalog.pg_proc WHERE proname = 'tappa_check_manual_transaction') THEN
        RAISE EXCEPTION 'migration 00133 (M17-49) creates tappa_check_manual_transaction, and it is already there. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_attribute
                    WHERE attrelid = 'public.employees'::pg_catalog.regclass AND attname = 'admin_user_id' AND NOT attisdropped)
       OR pg_catalog.to_regprocedure('public.tappa_check_transaction_review()') IS NULL
       OR pg_catalog.to_regprocedure('public.tappa_check_punch_claim_decision()') IS NULL THEN
        RAISE EXCEPTION 'migration 00133 (M17-49) follows 00129, 00005 and 00068: employees.admin_user_id or one of the two decision checks is not there. Migrate in order. Nothing was changed.'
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

-- --------------------------------------------------------------------------- 3. the manual record --
-- +goose StatementBegin
CREATE FUNCTION public.tappa_check_manual_transaction()
    RETURNS trigger
    LANGUAGE plpgsql
    SECURITY INVOKER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_link uuid;
    v_role text;
    v_mode text;
    v_self boolean;
BEGIN
    IF TG_WHEN <> 'BEFORE' OR TG_LEVEL <> 'ROW' OR TG_OP <> 'INSERT'
       OR TG_RELID <> 'public.transactions'::pg_catalog.regclass THEN
        RAISE EXCEPTION 'tappa_check_manual_transaction: bound to a table or an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    -- The trigger's WHEN keeps every tap out; should the WHEN ever be lost (a hand-made trigger, a
    -- maintenance slip), a tap row is still written -- §4.6: a record is never lost to this check.
    IF NEW.channel IS DISTINCT FROM 'manual' THEN
        RETURN NEW;
    END IF;

    -- The record's person, their link and the writer's ACTIVE membership of this business: one statement,
    -- the person held.
    SELECT e.admin_user_id, a.role, a.scope_mode
      INTO v_link, v_role, v_mode
      FROM public.employees AS e
      LEFT JOIN public.admin_users AS a
             ON a.id = NEW.entered_by
            AND a.tenant_id = NEW.tenant_id
            AND a.status = 'active'
     WHERE e.id = NEW.employee_id
       AND e.tenant_id = NEW.tenant_id
       FOR SHARE OF e;
    IF NOT FOUND THEN
        -- No person of this business on the row (none named, or another business's): the composite key
        -- (transactions_employee_fk) or a CHECK refuses it after this trigger, with its own name -- this
        -- function does not answer for that. The writer is still read: every manual row names one.
        v_link := NULL;
        SELECT a.role, a.scope_mode
          INTO v_role, v_mode
          FROM public.admin_users AS a
         WHERE a.id = NEW.entered_by
           AND a.tenant_id = NEW.tenant_id
           AND a.status = 'active';
    END IF;

    IF v_role IS NULL THEN
        RAISE EXCEPTION 'a manual record names an active manager login of its own business as its writer'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'manual_record_writer';
    END IF;

    v_self := v_link = NEW.entered_by AND v_role <> 'owner';

    IF v_self AND NEW.site_tenant_id IS NOT NULL THEN
        RAISE EXCEPTION 'a manager cannot write their own manual record at a partner''s venue'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'manual_record_self_site';
    END IF;
    IF v_mode = 'locations' AND NEW.site_tenant_id IS NOT NULL THEN
        RAISE EXCEPTION 'a branch manager writes no manual record at a partner''s venue'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'manual_record_branch_site';
    END IF;
    IF NEW.site_tenant_id IS NOT NULL AND NEW.verdict = 'flag' THEN
        RAISE EXCEPTION 'a manual record at a partner''s venue is never written pending'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'manual_record_site_pending';
    END IF;
    IF NEW.verdict = 'ok' AND NOT (v_role = 'owner' OR v_mode = 'all') THEN
        RAISE EXCEPTION 'an approved manual record needs an owner or a manager of the whole business as its writer'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'manual_record_ok_writer';
    END IF;
    IF v_self AND NEW.verdict = 'ok' THEN
        RAISE EXCEPTION 'a manager''s own manual record is written pending, never approved'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'manual_record_self_ok';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION public.tappa_check_manual_transaction() FROM PUBLIC;

CREATE TRIGGER transactions_manual_names_its_writer
    BEFORE INSERT ON public.transactions
    FOR EACH ROW
    WHEN (NEW.channel = 'manual')
    EXECUTE FUNCTION public.tappa_check_manual_transaction();

-- +goose Down
-- 🔴 A DOWN UNDER A LINK REFUSES (00129's Down and its reason): while an employee row is linked, the refusals
-- that read the link stay. Otherwise the two checks go back to 00005's and 00068's bodies, word for word, and
-- the manual trigger goes. Locked first, before anything is looked at: DROP TRIGGER takes ACCESS EXCLUSIVE on
-- transactions, and employees is held in SHARE mode so no link is written between the check and the drops; the
-- employees read needs a role that sees every row (00082's guard).
SET LOCAL lock_timeout = '1s';

LOCK TABLE public.transactions IN ACCESS EXCLUSIVE MODE;
LOCK TABLE public.employees IN SHARE MODE;

-- +goose StatementBegin
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_roles
                    WHERE rolname = current_user AND (rolsuper OR rolbypassrls)) THEN
        RAISE EXCEPTION 'migration 00133 Down: the running role is neither superuser nor BYPASSRLS; under FORCE ROW LEVEL SECURITY it would see no link. Run the migrations as tappa_owner. Nothing was changed.'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
    IF EXISTS (SELECT 1 FROM public.employees WHERE admin_user_id IS NOT NULL) THEN
        RAISE EXCEPTION 'migration 00133 Down: an employee row is linked to a manager login; the refusals of its own decisions stay while one is. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

DROP TRIGGER transactions_manual_names_its_writer ON public.transactions;
DROP FUNCTION public.tappa_check_manual_transaction();

-- 00068's body, as 00068 wrote it.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION public.tappa_check_punch_claim_decision()
    RETURNS trigger
    LANGUAGE plpgsql
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_ctx        uuid;
    v_employee   uuid;
    v_kind       text;
    v_anchor     uuid;
    v_created    timestamptz;
    v_anchor_at  timestamptz;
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

    IF NEW.decided_by = v_employee THEN
        RAISE EXCEPTION 'punch claim decision: the decider is the claimant'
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

-- 00005's body, as 00005 wrote it.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION public.tappa_check_transaction_review()
    RETURNS trigger
    LANGUAGE plpgsql
    SET search_path = pg_catalog, pg_temp
    AS $$
    DECLARE
        v_verdict     text;
        v_employee_id uuid;
    BEGIN
        -- public.-nitelenmis (search_path sabit; injection'a kapali).
        SELECT t.verdict, t.employee_id
          INTO v_verdict, v_employee_id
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

        IF NEW.reviewer_id = v_employee_id THEN
            RAISE EXCEPTION
                'self-review forbidden: reviewer equals the reviewed employee'
                USING ERRCODE = 'check_violation';
        END IF;

        RETURN NEW;
    END;
    $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION public.tappa_check_transaction_review() FROM PUBLIC;
