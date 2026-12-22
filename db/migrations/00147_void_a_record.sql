-- 00147 -- M17-29 (ADR 0052 Ç3 and its "M17-29 uygulama notu"; ADR 0053 §2.4; docs/plan/m17-ik.md M17-29): a record is
-- voided by a second, append-only row beside it -- the record stays in transactions (CLAUDE.md §4.3), leaves the hours
-- and the day's list, and keeps its history with the reason.
--
-- NORMATIVE SOURCES: the M17-29 card (choices 1, 2, 5; its acceptance criteria); CLAUDE.md §4.3 (00021's append-only
-- pattern), §4.5 and §6 (the five, the `arwd` rule of ADR 0028 §1, an actor column NOT NULL with a composite key, the
-- application does not write a time a decision reads), §7 (the reason is never logged; no refusal here carries it).
--
-- ONE TABLE.
--   transaction_voids   one row per voided record (UNIQUE (tenant_id, transaction_id): a second void is a 23505 of
--                       this business's own key, never a collision with another business's id). The reason is
--                       mandatory, trimmed, 1-500 characters (the review note's ceiling: the two are printed side by
--                       side in the record's history). voided_by is NOT NULL with its composite key into admin_users;
--                       created_at is the database's alone (outside the INSERT grant).
--
-- THE BELT (BEFORE INSERT, every role; the domain gates first, in the card's order -- this re-checks what a row can
-- know). In order, each a 23514 with a CONSTRAINT name the domain maps (internal/domain/void's refusal), no id and no
-- reason in any message:
--   void_names_its_writer        the tappa_app session's voided_by is the transaction's verified actor (the setting
--                                Actor.Mark writes -- 00127/00132's pattern); another role (a migration, a test's owner
--                                connection) is not asked
--   void_record_unknown          the record is not this business's (the composite FK says the same; this names it)
--   void_not_on_a_holding_record a holding peer's record (site_tenant_id set) -- the void would not reach site_punches
--                                (ADR 0052 Ç3, the user's decision of 2026-12-09)
--   void_record_not_voidable     a `reject` or an `ignored` record, or a practice row: none is in the raw count, a void
--                                means nothing on it
--   void_not_own_record          the record's person is linked to voided_by (employees.admin_user_id) and the membership is
--                                not an owner's; the person and the membership in one statement, the person held FOR
--                                SHARE (00133's read). An owner passes (self_decided, ADR 0037 §4)
--   void_needs_active_writer     voided_by is no active membership of the business
-- M17-31 adds the week lock to this function.
--
-- AND A VOIDED RECORD TAKES NO DECISION: tappa_check_transaction_review is redefined over 00134's body with one clause
-- after the verdict check (review_of_voided_record). The Down puts 00134's body back, character for character.
--
-- lock_timeout first (00054's rule): the composite key into transactions takes SHARE ROW EXCLUSIVE on it.

-- +goose Up
SET LOCAL lock_timeout = '1s';

-- +goose StatementBegin
DO $$
BEGIN
    IF pg_catalog.to_regclass('public.transaction_voids') IS NOT NULL
       OR pg_catalog.to_regprocedure('public.transaction_voids_belt()') IS NOT NULL THEN
        RAISE EXCEPTION 'migration 00147 (M17-29) creates transaction_voids and its belt, and one of them is already there. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_proc
                    WHERE oid = 'public.tappa_check_transaction_review()'::pg_catalog.regprocedure
                      AND prosrc LIKE '%manual_review_four_eyes%') THEN
        RAISE EXCEPTION 'migration 00147 (M17-29) redefines tappa_check_transaction_review over 00134''s body, and 00134 is not there. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    -- 00126's rule for every trigger that reads the actor: no role or database default may name it.
    IF EXISTS (SELECT 1 FROM pg_catalog.pg_db_role_setting AS s, pg_catalog.unnest(s.setconfig) AS c(kv)
                WHERE pg_catalog.lower(pg_catalog.split_part(c.kv, '=', 1)) IN ('tappa.admin_actor', 'tappa.admin_actor_source')) THEN
        RAISE EXCEPTION 'migration 00147 (M17-29): a role or database default (ALTER ROLE / ALTER DATABASE ... SET) names the actor marker or its source; every session would carry a standing actor. Reset it, then migrate again. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

CREATE TABLE transaction_voids (
    id             uuid        NOT NULL DEFAULT gen_random_uuid(),
    tenant_id      uuid        NOT NULL REFERENCES tenants (id) ON DELETE RESTRICT,
    transaction_id uuid        NOT NULL,
    reason         text        NOT NULL,
    voided_by      uuid        NOT NULL,
    created_at     timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT transaction_voids_pkey PRIMARY KEY (id),
    -- One void per record, keyed by the business (the card's Tuzaklar: a bare UNIQUE (transaction_id) could report
    -- another business's id as a 23505). Its index leads tenant_id (§6) and is the anti-join's.
    CONSTRAINT transaction_voids_one_per_record UNIQUE (tenant_id, transaction_id),
    CONSTRAINT transaction_voids_record_fk FOREIGN KEY (transaction_id, tenant_id)
        REFERENCES transactions (id, tenant_id) ON DELETE RESTRICT,
    CONSTRAINT transaction_voids_voided_by_fk FOREIGN KEY (voided_by, tenant_id)
        REFERENCES admin_users (id, tenant_id) ON DELETE RESTRICT,
    -- The reason: 00144's leave_steps shape, with the review note's ceiling (internal/handler maxReviewNote).
    CONSTRAINT transaction_voids_reason_length CHECK (char_length(reason) BETWEEN 1 AND 500),
    CONSTRAINT transaction_voids_reason_trimmed CHECK (reason !~ '(^[[:space:]]|[[:space:]]$)')
);

CREATE INDEX transaction_voids_tenant_writer_idx ON transaction_voids (tenant_id, voided_by);

ALTER TABLE transaction_voids ENABLE ROW LEVEL SECURITY;
ALTER TABLE transaction_voids FORCE ROW LEVEL SECURITY;
CREATE POLICY transaction_voids_tenant_isolation ON transaction_voids
    USING      (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

-- --- append-only for every role (00021's pattern) ------------------------------------------------------------------
CREATE TRIGGER transaction_voids_no_mutation
    BEFORE UPDATE OR DELETE ON transaction_voids
    FOR EACH ROW EXECUTE FUNCTION tappa_forbid_mutation();
CREATE TRIGGER transaction_voids_no_truncate
    BEFORE TRUNCATE ON transaction_voids
    FOR EACH STATEMENT EXECUTE FUNCTION tappa_forbid_mutation();

-- --- the belt -------------------------------------------------------------------------------------------------------
-- SECURITY INVOKER written out, owned by tappa_owner, search_path pinned, EXECUTE in the owner alone (a trigger fires
-- without an EXECUTE check); the body asserts the table and the event it is bound to. Every tenant read carries an
-- explicit tenant_id predicate (§4.5) beside RLS.
-- +goose StatementBegin
CREATE FUNCTION public.transaction_voids_belt()
    RETURNS trigger
    LANGUAGE plpgsql
    SECURITY INVOKER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_actor     uuid;
    v_employee  uuid;
    v_verdict   text;
    v_practice  boolean;
    v_site      uuid;
    v_link      uuid;
    v_role      text;
    v_status    text;
BEGIN
    IF TG_WHEN <> 'BEFORE' OR TG_LEVEL <> 'ROW' OR TG_OP <> 'INSERT'
       OR TG_RELID <> 'public.transaction_voids'::pg_catalog.regclass THEN
        RAISE EXCEPTION 'transaction_voids_belt: bound to a table or an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;

    -- (a) the panel's writer is the transaction's verified actor (the tappa_app session alone: 00144's rule).
    IF current_user = 'tappa_app' THEN
        v_actor := NULLIF(pg_catalog.current_setting('tappa.admin_actor', true), '')::uuid;
        IF v_actor IS NULL OR NEW.voided_by IS DISTINCT FROM v_actor THEN
            RAISE EXCEPTION 'a void names the transaction''s verified actor as its writer'
                USING ERRCODE = 'check_violation', CONSTRAINT = 'void_names_its_writer';
        END IF;
    END IF;

    -- (b) the record, this business's.
    SELECT t.employee_id, t.verdict, t.practice, t.site_tenant_id
      INTO v_employee, v_verdict, v_practice, v_site
      FROM public.transactions AS t
     WHERE t.id = NEW.transaction_id
       AND t.tenant_id = NEW.tenant_id;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'a void names a record of its own business'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'void_record_unknown';
    END IF;

    -- (c) a holding peer's record is not voidable in M17 (ADR 0052 Ç3).
    IF v_site IS NOT NULL THEN
        RAISE EXCEPTION 'a holding record is not voidable'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'void_not_on_a_holding_record';
    END IF;

    -- (d) a refused or ignored tap, or a practice row: in no count, so a void would mean nothing.
    IF v_verdict IN ('reject', 'ignored') OR v_practice THEN
        RAISE EXCEPTION 'this record is not voidable'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'void_record_not_voidable';
    END IF;

    -- (e) + (f): the person's link and the writer's membership in one statement, the person held (00133's read). A
    -- record without a person reads the membership alone.
    IF v_employee IS NOT NULL THEN
        SELECT e.admin_user_id, a.role, a.status
          INTO v_link, v_role, v_status
          FROM public.employees AS e
          LEFT JOIN public.admin_users AS a
                 ON a.id = NEW.voided_by
                AND a.tenant_id = NEW.tenant_id
         WHERE e.id = v_employee
           AND e.tenant_id = NEW.tenant_id
           FOR SHARE OF e;
    ELSE
        SELECT a.role, a.status
          INTO v_role, v_status
          FROM public.admin_users AS a
         WHERE a.id = NEW.voided_by
           AND a.tenant_id = NEW.tenant_id;
    END IF;

    IF v_link = NEW.voided_by AND v_role IS DISTINCT FROM 'owner' THEN
        RAISE EXCEPTION 'a void of one''s own record is refused'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'void_not_own_record';
    END IF;

    IF NOT coalesce(v_role IS NOT NULL AND v_status = 'active', false) THEN
        RAISE EXCEPTION 'a void''s writer is an active manager login of the record''s business'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'void_needs_active_writer';
    END IF;

    RETURN NEW;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION public.transaction_voids_belt() FROM PUBLIC;

CREATE TRIGGER transaction_voids_belt
    BEFORE INSERT ON transaction_voids
    FOR EACH ROW EXECUTE FUNCTION public.transaction_voids_belt();

-- --- a voided record takes no decision: 00134's body and one clause ------------------------------------------------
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

    -- M17-29 (ADR 0052 Ç3): a voided record takes no decision. The review's domain gate refuses it first, under the
    -- record's 'punch-decision:' key (the void takes the same key); this is the belt.
    IF EXISTS (SELECT 1 FROM public.transaction_voids AS v
                WHERE v.tenant_id = NEW.tenant_id AND v.transaction_id = NEW.transaction_id) THEN
        RAISE EXCEPTION 'review: the record was voided'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'review_of_voided_record';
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

-- --- the grants (ADR 0028 §1: nothing from the `arwd` default) -----------------------------------------------------
REVOKE ALL ON transaction_voids FROM tappa_app;
GRANT SELECT (id, tenant_id, transaction_id, reason, voided_by, created_at) ON transaction_voids TO tappa_app;
GRANT INSERT (tenant_id, transaction_id, reason, voided_by) ON transaction_voids TO tappa_app;

-- +goose Down
-- 🔴 A DOWN OVER A ROW REFUSES: a void is a manager's decision with its reason and nothing could write it back. The
-- runner check comes first (00144's guard: the table is FORCE RLS, so only a role that sees every row may judge "no
-- row"); then the tables, with lock_timeout.
SET LOCAL lock_timeout = '1s';

-- +goose StatementBegin
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_roles
                    WHERE rolname = current_user AND (rolsuper OR rolbypassrls)) THEN
        RAISE EXCEPTION 'migration 00147 Down: the running role is neither superuser nor BYPASSRLS; under FORCE ROW LEVEL SECURITY it would see no void and remove them unseen. Run the migrations as tappa_owner. Nothing was changed.'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
END
$$;
-- +goose StatementEnd

-- The table and the three its keys reach, in one statement (00144's shape): the DROP takes them all.
LOCK TABLE public.transaction_voids, public.transactions, public.admin_users, public.tenants IN ACCESS EXCLUSIVE MODE;

-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM public.transaction_voids) THEN
        RAISE EXCEPTION 'migration 00147 Down: transaction_voids holds a void; going down would lose it. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

-- 00134's tappa_check_transaction_review, character for character.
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

DROP TABLE transaction_voids;
DROP FUNCTION public.transaction_voids_belt();
