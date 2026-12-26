-- 00180 -- M17-56 (U5; ADR 0052 Ç4 and its M17-56 note; docs/plan/m17-ik.md M17-56): the employee asks for their own
-- leave from the browser, and head office decides it through the decision path that already exists.
--
-- NORMATIVE SOURCES: docs/plan/m17-ik.md M17-56 (choices 2, 3, 5; S1 and its coordinator decisions of 2026-12-25); the
-- USER's U5 answers of 2026-12-26 (U5-b: annual, unpaid and day off; U5-e: the request's own marker, one writer);
-- CLAUDE.md §4.5, §4.6, §6.
--
-- 1. THE REQUEST IS A RECORD (the card's model (a)). A new origin, 'employee': the row is born 'pending' (§4.6 -- no
--    silent approval, whatever the type's requires_approval says), names NO writer (created_by NULL: the person is no
--    panel login) and names only the three types the person may ask for (sick and maternity are health data).
--    CHECKs hold the shape: (origin = 'employee') = (created_by IS NULL); a request is pending; its type is one of three;
--    requester_link only on a request. A panel row still names its writer, exactly as before.
--
-- 2. requester_link IS THE PERSON'S PANEL LOGIN, FROZEN AT THE REQUEST (S1). A person whose employee row is bound to a
--    panel login (employees.admin_user_id, ADR 0037) asks as an employee; four eyes must still see that login as the
--    request's writer, or a linked owner would approve their own request while another approver exists. The domain
--    writes the column from the live link, read under the person row's share lock; leave_records_writer_may_decide
--    refuses a request whose column is not that link (leave_request_names_the_link), reading the same row FOR SHARE.
--    A later Unlink does not lift four eyes: the decision reads the column, never the live link. A person with no link
--    at the request has NULL there, and every head-office login may decide it (named cost: one who links themselves to
--    that row later decides it without four eyes).
--
-- 3. THE ACTOR BELT'S EMPLOYEE ARM (U5-e). leave_names_the_actor binds an 'employee' row to the transaction's request
--    marker -- transaction-local, its one product writer internal/domain/leave/request.go (redline R5d) -- which must
--    name the row's person, and to NO panel actor. The admin actor's source marker was NOT widened for this: 00132,
--    00135 and 00137 treat any non-empty source as a system writer, so an 'employee' source would have passed their
--    belts. A panel write in a transaction that carries the request marker is refused.
--
-- 4. FOUR EYES (leave_steps_writer_may_decide): the writer of a pending record is the birth's writer, else -- for a
--    request -- its frozen requester_link. The own-row rule (1.) keeps reading the live link, as before.
--
-- The rest of each body is 00144's, byte for byte; the Up checks the live bodies against 00144's digests first, and the
-- Down gives them back verbatim. LOCKS: leave_records and leave_steps are taken first, in one statement, behind
-- lock_timeout (the tap path reads neither); the key takes SHARE ROW EXCLUSIVE on admin_users until the commit. The
-- table is small and not hot (00175's note), so the CHECKs and the index are added in place.

-- +goose Up
SET LOCAL lock_timeout = '1s';

LOCK TABLE public.leave_records, public.leave_steps IN ACCESS EXCLUSIVE MODE;

-- 00126's rule for every reader of a marker, for the request's own: no role or database default may name it, or every
-- session would carry a standing requester.
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_catalog.pg_db_role_setting AS s, pg_catalog.unnest(s.setconfig) AS c(kv)
                WHERE pg_catalog.lower(pg_catalog.split_part(c.kv, '=', 1)) IN ('tappa.leave_requester')) THEN
        RAISE EXCEPTION 'migration 00180 (M17-56): a role or database default names the request marker; every session would carry a standing requester. Reset it, then migrate again. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

-- THE STATE THIS FILE REPLACES (00167's way): the origin CHECK as 00144 left it, and the three bodies it replaces whole,
-- by digest. A migration in between that changed one of them would be silently undone; the Down gives each back verbatim.
-- +goose StatementBegin
DO $$
BEGIN
    IF to_regclass('public.leave_records') IS NULL
       OR (SELECT pg_catalog.pg_get_constraintdef(c.oid) FROM pg_catalog.pg_constraint c
            WHERE c.conrelid = 'public.leave_records'::pg_catalog.regclass AND c.conname = 'leave_records_origin_known')
         IS DISTINCT FROM 'CHECK ((origin = ANY (ARRAY[''shift_plan''::text, ''work_hours''::text])))'
       OR EXISTS (SELECT 1 FROM pg_catalog.pg_attribute a
                   WHERE a.attrelid = 'public.leave_records'::pg_catalog.regclass AND a.attname = 'requester_link') THEN
        RAISE EXCEPTION 'migration 00180 (M17-56) widens leave_records as migration 00144 left it, and the table is not in that state. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF (SELECT pg_catalog.md5(p.prosrc) FROM pg_catalog.pg_proc p
            WHERE p.oid = pg_catalog.to_regprocedure('public.leave_names_the_actor()'))
         IS DISTINCT FROM '3409609cd8d028a272ece7640574b9eb'
       OR (SELECT pg_catalog.md5(p.prosrc) FROM pg_catalog.pg_proc p
            WHERE p.oid = pg_catalog.to_regprocedure('public.leave_records_writer_may_decide()'))
         IS DISTINCT FROM 'bf48e9ff98d03803e818f9e7efb16418'
       OR (SELECT pg_catalog.md5(p.prosrc) FROM pg_catalog.pg_proc p
            WHERE p.oid = pg_catalog.to_regprocedure('public.leave_steps_writer_may_decide()'))
         IS DISTINCT FROM '0ed47f9900c4137ce407095cc947e636' THEN
        RAISE EXCEPTION 'migration 00180 (M17-56) replaces leave_names_the_actor, leave_records_writer_may_decide and leave_steps_writer_may_decide whole with the bodies migration 00144 left plus its edits, and a live body is not that -- a migration in between changed it, and this file would silently undo that; rebase this file onto it. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

-- --- 1. the request's columns and checks -----------------------------------------------------------------------
ALTER TABLE public.leave_records ALTER COLUMN created_by DROP NOT NULL;
ALTER TABLE public.leave_records ADD COLUMN requester_link uuid;
ALTER TABLE public.leave_records
    ADD CONSTRAINT leave_records_requester_link_fk FOREIGN KEY (requester_link, tenant_id)
        REFERENCES public.admin_users (id, tenant_id) ON DELETE RESTRICT,
    DROP CONSTRAINT leave_records_origin_known,
    ADD CONSTRAINT leave_records_origin_known CHECK (origin IN ('shift_plan', 'work_hours', 'employee')),
    -- A record names its writer, but the employee's own request, which names none (its requester is the person).
    ADD CONSTRAINT leave_records_writer_unless_requested CHECK ((origin = 'employee') = (created_by IS NULL)),
    -- A request is never approved by being written (§4.6): it waits for head office.
    ADD CONSTRAINT leave_records_request_is_pending CHECK (origin <> 'employee' OR born_status = 'pending'),
    -- U5-b: annual, unpaid and day off. Sick and maternity are health data; the person never names them here.
    ADD CONSTRAINT leave_records_request_types CHECK (origin <> 'employee' OR type_code IN ('annual', 'unpaid', 'day_off')),
    ADD CONSTRAINT leave_records_link_on_request_only CHECK (requester_link IS NULL OR origin = 'employee');
-- The key's referencing side (00143's lesson: a RESTRICT check on deleting an admin would scan otherwise).
CREATE INDEX leave_records_tenant_requester_link_idx ON public.leave_records (tenant_id, requester_link);

GRANT SELECT (requester_link) ON public.leave_records TO tappa_app;
GRANT INSERT (requester_link) ON public.leave_records TO tappa_app;

-- --- 2. the three belts -----------------------------------------------------------------------------------------
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION public.leave_names_the_actor()
    RETURNS trigger
    LANGUAGE plpgsql
    SECURITY INVOKER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_actor     uuid;
    v_writer    uuid;
    v_requester text;
BEGIN
    IF TG_WHEN <> 'AFTER' OR TG_LEVEL <> 'ROW' OR TG_OP NOT IN ('INSERT', 'UPDATE')
       OR TG_RELID NOT IN ('public.leave_records'::pg_catalog.regclass, 'public.leave_steps'::pg_catalog.regclass,
                           'public.annual_leave_entitlements'::pg_catalog.regclass, 'public.public_holidays'::pg_catalog.regclass)
       OR (TG_OP = 'UPDATE' AND TG_RELID NOT IN ('public.annual_leave_entitlements'::pg_catalog.regclass,
                                                 'public.public_holidays'::pg_catalog.regclass)) THEN
        RAISE EXCEPTION 'leave_names_the_actor: bound to a table or an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF current_user <> 'tappa_app' THEN
        RETURN NULL;
    END IF;
    v_requester := NULLIF(pg_catalog.current_setting('tappa.leave_requester', true), '');
    -- 00180 (M17-56): the employee's own request. It names no writer; the transaction carries the verified requester
    -- (the person's own id) and no panel actor.
    IF TG_OP = 'INSERT' AND TG_RELID = 'public.leave_records'::pg_catalog.regclass THEN
        IF NEW.origin = 'employee' THEN
            IF NULLIF(pg_catalog.current_setting('tappa.admin_actor', true), '') IS NOT NULL
               OR v_requester IS NULL OR v_requester IS DISTINCT FROM NEW.employee_id::text
               OR NEW.created_by IS NOT NULL THEN
                RAISE EXCEPTION 'an employee''s leave request names the transaction''s verified requester and no panel actor'
                    USING ERRCODE = 'insufficient_privilege';
            END IF;
            RETURN NULL;
        END IF;
    END IF;
    -- 00180: a panel write is never made in a requester's transaction.
    IF v_requester IS NOT NULL THEN
        RAISE EXCEPTION 'a leave write from the panel is not made in an employee''s request'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
    IF TG_OP = 'UPDATE' THEN
        IF NEW.deleted_by IS NOT DISTINCT FROM OLD.deleted_by THEN
            RETURN NULL;
        END IF;
        v_writer := NEW.deleted_by;
    ELSE
        v_writer := NEW.created_by;
    END IF;
    v_actor := NULLIF(pg_catalog.current_setting('tappa.admin_actor', true), '')::uuid;
    IF v_actor IS NULL OR v_writer IS DISTINCT FROM v_actor THEN
        RAISE EXCEPTION 'a leave write from the panel names the transaction''s verified actor as its writer'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION public.leave_records_writer_may_decide()
    RETURNS trigger
    LANGUAGE plpgsql
    SECURITY INVOKER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_link   uuid;
    v_role   text;
    v_mode   text;
    v_status text;
BEGIN
    IF TG_WHEN <> 'AFTER' OR TG_LEVEL <> 'ROW' OR TG_OP <> 'INSERT'
       OR TG_RELID <> 'public.leave_records'::pg_catalog.regclass THEN
        RAISE EXCEPTION 'leave_records_writer_may_decide: bound to a table or an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF current_user <> 'tappa_app' THEN
        RETURN NULL;
    END IF;
    SELECT e.admin_user_id, a.role, a.scope_mode, a.status
      INTO v_link, v_role, v_mode, v_status
      FROM public.employees AS e
      LEFT JOIN public.admin_users AS a
             ON a.id = NEW.created_by
            AND a.tenant_id = NEW.tenant_id
     WHERE e.id = NEW.employee_id
       AND e.tenant_id = NEW.tenant_id
       FOR SHARE OF e;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'a leave record names a person its writer cannot see'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    -- 00180 (M17-56): an employee's request names the person's panel login as it is now, read under the row's share
    -- lock above; four eyes reads it later (leave_steps_writer_may_decide), so a later Unlink cannot lift it.
    IF NEW.origin = 'employee' AND NEW.requester_link IS DISTINCT FROM v_link THEN
        RAISE EXCEPTION 'an employee''s leave request names the person''s panel login as it is at the request'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'leave_request_names_the_link';
    END IF;
    IF NEW.born_status <> 'planned' AND v_link = NEW.created_by AND v_role IS DISTINCT FROM 'owner' THEN
        RAISE EXCEPTION 'a manager writes no real leave on their own employee row'
            USING ERRCODE = 'insufficient_privilege', CONSTRAINT = 'leave_not_on_own_row';
    END IF;
    IF NEW.born_status = 'approved' AND NEW.type_code IN ('annual', 'sick', 'maternity', 'unpaid')
       AND NOT coalesce(v_role IS NOT NULL AND (v_role = 'owner' OR v_mode = 'all'), false) THEN
        RAISE EXCEPTION 'leave approval: a credit-giving leave is approved by an owner or a manager of the whole business'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'leave_approval_needs_head_office';
    END IF;
    -- A record born approved is a decision (security round 2): its writer is an active membership, as a step's decider is.
    IF NEW.born_status = 'approved' AND v_status IS DISTINCT FROM 'active' THEN
        RAISE EXCEPTION 'leave decision: the decider is not an active manager login of the record''s business'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'leave_decision_needs_active_decider';
    END IF;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION public.leave_steps_writer_may_decide()
    RETURNS trigger
    LANGUAGE plpgsql
    SECURITY INVOKER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_employee    uuid;
    v_born        text;
    v_type        text;
    v_born_by     uuid;
    v_requester   uuid;
    v_submitted   boolean;
    v_approved    boolean;
    v_submit_by   uuid;
    v_state       text;
    v_put_pending uuid;
    v_link        uuid;
    v_role        text;
    v_mode        text;
    v_status      text;
    v_other       boolean;
BEGIN
    IF TG_WHEN <> 'AFTER' OR TG_LEVEL <> 'ROW' OR TG_OP <> 'INSERT'
       OR TG_RELID <> 'public.leave_steps'::pg_catalog.regclass THEN
        RAISE EXCEPTION 'leave_steps_writer_may_decide: bound to a table or an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF current_user <> 'tappa_app' THEN
        RETURN NULL;
    END IF;
    SELECT r.employee_id, r.born_status, r.type_code, r.created_by, r.requester_link
      INTO v_employee, v_born, v_type, v_born_by, v_requester
      FROM public.leave_records AS r
     WHERE r.tenant_id = NEW.tenant_id AND r.id = NEW.record_id;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'a leave step names a record its writer cannot see'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    -- The state before this step (rejected and cancelled are final: the lifecycle took no step after them).
    SELECT coalesce(bool_or(s.step = 'submitted'), false), coalesce(bool_or(s.step = 'approved'), false),
           max(s.created_by::text) FILTER (WHERE s.step = 'submitted')
      INTO v_submitted, v_approved, v_submit_by
      FROM public.leave_steps AS s
     WHERE s.tenant_id = NEW.tenant_id AND s.record_id = NEW.record_id AND s.id <> NEW.id;
    v_state := CASE WHEN v_approved THEN 'approved' WHEN v_submitted THEN 'pending' ELSE v_born END;

    SELECT e.admin_user_id, a.role, a.scope_mode, a.status
      INTO v_link, v_role, v_mode, v_status
      FROM public.employees AS e
      LEFT JOIN public.admin_users AS a
             ON a.id = NEW.created_by
            AND a.tenant_id = NEW.tenant_id
     WHERE e.id = v_employee
       AND e.tenant_id = NEW.tenant_id
       FOR SHARE OF e;

    -- 1. The own row (choice 6): every real step; the cancellation of a planned record passes.
    IF v_link = NEW.created_by AND v_role IS DISTINCT FROM 'owner'
       AND (NEW.step <> 'cancelled' OR v_state <> 'planned') THEN
        RAISE EXCEPTION 'a manager decides no leave on their own employee row'
            USING ERRCODE = 'insufficient_privilege', CONSTRAINT = 'leave_not_on_own_row';
    END IF;
    -- 2. The mode (Q90 (b) #1): a planned credit-giving record is approved by head office.
    IF NEW.step = 'approved' AND v_state = 'planned' AND v_type IN ('annual', 'sick', 'maternity', 'unpaid')
       AND NOT coalesce(v_role IS NOT NULL AND (v_role = 'owner' OR v_mode = 'all'), false) THEN
        RAISE EXCEPTION 'leave approval: a credit-giving leave is approved by an owner or a manager of the whole business'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'leave_approval_needs_head_office';
    END IF;
    -- 2. The mode (Q90 (b) #2): a pending record is decided by head office.
    IF NEW.step IN ('approved', 'rejected') AND v_state = 'pending'
       AND NOT coalesce(v_role IS NOT NULL AND (v_role = 'owner' OR v_mode = 'all'), false) THEN
        RAISE EXCEPTION 'leave decision: a pending leave is decided by an owner or a manager of the whole business'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'leave_decision_needs_head_office';
    END IF;
    -- 3. The membership: every decision is an active membership's of this business.
    IF NEW.step IN ('approved', 'rejected')
       AND NOT coalesce(v_role IS NOT NULL AND v_status = 'active', false) THEN
        RAISE EXCEPTION 'leave decision: the decider is not an active manager login of the record''s business'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'leave_decision_needs_active_decider';
    END IF;
    -- 4. Four eyes (Q90 (b) #3): the actor who put the record to pending does not decide it -- the birth's writer when it
    --    was born pending, else the submitter. The owner's one narrow exception: no other eligible approver at the
    --    moment of the decision -- another owner who can sign in, or another active 'all' manager who is not the
    --    person's own login; the decider and the writer are left out of the set. Read after the owners' lock, in the
    --    record's own business's context alone (an empty answer elsewhere is not "nobody else": fail closed).
    IF NEW.step IN ('approved', 'rejected') AND v_state = 'pending' THEN
        -- 00180 (M17-56): an employee's request has no writer; its writer is the panel login frozen at the request.
        v_put_pending := CASE WHEN v_born = 'pending' THEN coalesce(v_born_by, v_requester) ELSE v_submit_by::uuid END;
        IF NOT (NEW.created_by IS DISTINCT FROM v_put_pending) THEN
            v_other := true;
            IF v_role = 'owner'
               AND NEW.tenant_id = NULLIF(pg_catalog.current_setting('app.tenant_id', true), '')::uuid THEN
                PERFORM 1
                   FROM public.admin_users AS o
                  WHERE o.tenant_id = NEW.tenant_id
                    AND o.role = 'owner'
                    AND o.status = 'active'
                  ORDER BY o.id
                    FOR SHARE;
                v_other := EXISTS (SELECT 1
                                     FROM public.resolve_admin_owners_by_tenant(NEW.tenant_id) AS r
                                    WHERE r.admin_user_id <> NEW.created_by
                                      AND r.admin_user_id IS DISTINCT FROM v_put_pending)
                        OR EXISTS (SELECT 1
                                     FROM public.admin_users AS m
                                    WHERE m.tenant_id = NEW.tenant_id
                                      AND m.id <> NEW.created_by
                                      AND m.id IS DISTINCT FROM v_put_pending
                                      AND m.role = 'manager'
                                      AND m.status = 'active'
                                      AND m.scope_mode = 'all'
                                      AND m.id IS DISTINCT FROM v_link);
            END IF;
            IF v_other THEN
                RAISE EXCEPTION 'leave decision: its writer does not decide it while another owner or head-office manager can'
                    USING ERRCODE = 'check_violation', CONSTRAINT = 'leave_decision_four_eyes';
            END IF;
        END IF;
    END IF;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd

-- +goose Down
-- 🔴 A DOWN OVER A REQUEST REFUSES: an employee's request names no writer and nothing could give it one; the column and
-- the NOT NULL could not come back over it. Only a role that sees every row may judge "no such row" (the table is FORCE
-- RLS). The bodies come back as 00144 wrote them, byte for byte; the CHECK by 00144's text.
SET LOCAL lock_timeout = '1s';

-- +goose StatementBegin
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_roles
                    WHERE rolname = current_user AND (rolsuper OR rolbypassrls)) THEN
        RAISE EXCEPTION 'migration 00180 Down: the running role is neither superuser nor BYPASSRLS; under FORCE ROW LEVEL SECURITY it would see no request and drop the column unseen. Run the migrations as tappa_owner. Nothing was changed.'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
END
$$;
-- +goose StatementEnd

-- admin_users with the two: dropping the key takes it, and a walk that locks first must see every table the Down takes.
LOCK TABLE public.admin_users, public.leave_records, public.leave_steps IN ACCESS EXCLUSIVE MODE;

-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM public.leave_records
                WHERE origin = 'employee' OR created_by IS NULL OR requester_link IS NOT NULL) THEN
        RAISE EXCEPTION 'migration 00180 Down: leave_records holds an employee''s request; going down would lose it. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION public.leave_names_the_actor()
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
       OR TG_RELID NOT IN ('public.leave_records'::pg_catalog.regclass, 'public.leave_steps'::pg_catalog.regclass,
                           'public.annual_leave_entitlements'::pg_catalog.regclass, 'public.public_holidays'::pg_catalog.regclass)
       OR (TG_OP = 'UPDATE' AND TG_RELID NOT IN ('public.annual_leave_entitlements'::pg_catalog.regclass,
                                                 'public.public_holidays'::pg_catalog.regclass)) THEN
        RAISE EXCEPTION 'leave_names_the_actor: bound to a table or an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF current_user <> 'tappa_app' THEN
        RETURN NULL;
    END IF;
    IF TG_OP = 'UPDATE' THEN
        IF NEW.deleted_by IS NOT DISTINCT FROM OLD.deleted_by THEN
            RETURN NULL;
        END IF;
        v_writer := NEW.deleted_by;
    ELSE
        v_writer := NEW.created_by;
    END IF;
    v_actor := NULLIF(pg_catalog.current_setting('tappa.admin_actor', true), '')::uuid;
    IF v_actor IS NULL OR v_writer IS DISTINCT FROM v_actor THEN
        RAISE EXCEPTION 'a leave write from the panel names the transaction''s verified actor as its writer'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION public.leave_records_writer_may_decide()
    RETURNS trigger
    LANGUAGE plpgsql
    SECURITY INVOKER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_link   uuid;
    v_role   text;
    v_mode   text;
    v_status text;
BEGIN
    IF TG_WHEN <> 'AFTER' OR TG_LEVEL <> 'ROW' OR TG_OP <> 'INSERT'
       OR TG_RELID <> 'public.leave_records'::pg_catalog.regclass THEN
        RAISE EXCEPTION 'leave_records_writer_may_decide: bound to a table or an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF current_user <> 'tappa_app' THEN
        RETURN NULL;
    END IF;
    SELECT e.admin_user_id, a.role, a.scope_mode, a.status
      INTO v_link, v_role, v_mode, v_status
      FROM public.employees AS e
      LEFT JOIN public.admin_users AS a
             ON a.id = NEW.created_by
            AND a.tenant_id = NEW.tenant_id
     WHERE e.id = NEW.employee_id
       AND e.tenant_id = NEW.tenant_id
       FOR SHARE OF e;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'a leave record names a person its writer cannot see'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF NEW.born_status <> 'planned' AND v_link = NEW.created_by AND v_role IS DISTINCT FROM 'owner' THEN
        RAISE EXCEPTION 'a manager writes no real leave on their own employee row'
            USING ERRCODE = 'insufficient_privilege', CONSTRAINT = 'leave_not_on_own_row';
    END IF;
    IF NEW.born_status = 'approved' AND NEW.type_code IN ('annual', 'sick', 'maternity', 'unpaid')
       AND NOT coalesce(v_role IS NOT NULL AND (v_role = 'owner' OR v_mode = 'all'), false) THEN
        RAISE EXCEPTION 'leave approval: a credit-giving leave is approved by an owner or a manager of the whole business'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'leave_approval_needs_head_office';
    END IF;
    -- A record born approved is a decision (security round 2): its writer is an active membership, as a step's decider is.
    IF NEW.born_status = 'approved' AND v_status IS DISTINCT FROM 'active' THEN
        RAISE EXCEPTION 'leave decision: the decider is not an active manager login of the record''s business'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'leave_decision_needs_active_decider';
    END IF;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION public.leave_steps_writer_may_decide()
    RETURNS trigger
    LANGUAGE plpgsql
    SECURITY INVOKER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_employee    uuid;
    v_born        text;
    v_type        text;
    v_born_by     uuid;
    v_submitted   boolean;
    v_approved    boolean;
    v_submit_by   uuid;
    v_state       text;
    v_put_pending uuid;
    v_link        uuid;
    v_role        text;
    v_mode        text;
    v_status      text;
    v_other       boolean;
BEGIN
    IF TG_WHEN <> 'AFTER' OR TG_LEVEL <> 'ROW' OR TG_OP <> 'INSERT'
       OR TG_RELID <> 'public.leave_steps'::pg_catalog.regclass THEN
        RAISE EXCEPTION 'leave_steps_writer_may_decide: bound to a table or an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF current_user <> 'tappa_app' THEN
        RETURN NULL;
    END IF;
    SELECT r.employee_id, r.born_status, r.type_code, r.created_by
      INTO v_employee, v_born, v_type, v_born_by
      FROM public.leave_records AS r
     WHERE r.tenant_id = NEW.tenant_id AND r.id = NEW.record_id;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'a leave step names a record its writer cannot see'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    -- The state before this step (rejected and cancelled are final: the lifecycle took no step after them).
    SELECT coalesce(bool_or(s.step = 'submitted'), false), coalesce(bool_or(s.step = 'approved'), false),
           max(s.created_by::text) FILTER (WHERE s.step = 'submitted')
      INTO v_submitted, v_approved, v_submit_by
      FROM public.leave_steps AS s
     WHERE s.tenant_id = NEW.tenant_id AND s.record_id = NEW.record_id AND s.id <> NEW.id;
    v_state := CASE WHEN v_approved THEN 'approved' WHEN v_submitted THEN 'pending' ELSE v_born END;

    SELECT e.admin_user_id, a.role, a.scope_mode, a.status
      INTO v_link, v_role, v_mode, v_status
      FROM public.employees AS e
      LEFT JOIN public.admin_users AS a
             ON a.id = NEW.created_by
            AND a.tenant_id = NEW.tenant_id
     WHERE e.id = v_employee
       AND e.tenant_id = NEW.tenant_id
       FOR SHARE OF e;

    -- 1. The own row (choice 6): every real step; the cancellation of a planned record passes.
    IF v_link = NEW.created_by AND v_role IS DISTINCT FROM 'owner'
       AND (NEW.step <> 'cancelled' OR v_state <> 'planned') THEN
        RAISE EXCEPTION 'a manager decides no leave on their own employee row'
            USING ERRCODE = 'insufficient_privilege', CONSTRAINT = 'leave_not_on_own_row';
    END IF;
    -- 2. The mode (Q90 (b) #1): a planned credit-giving record is approved by head office.
    IF NEW.step = 'approved' AND v_state = 'planned' AND v_type IN ('annual', 'sick', 'maternity', 'unpaid')
       AND NOT coalesce(v_role IS NOT NULL AND (v_role = 'owner' OR v_mode = 'all'), false) THEN
        RAISE EXCEPTION 'leave approval: a credit-giving leave is approved by an owner or a manager of the whole business'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'leave_approval_needs_head_office';
    END IF;
    -- 2. The mode (Q90 (b) #2): a pending record is decided by head office.
    IF NEW.step IN ('approved', 'rejected') AND v_state = 'pending'
       AND NOT coalesce(v_role IS NOT NULL AND (v_role = 'owner' OR v_mode = 'all'), false) THEN
        RAISE EXCEPTION 'leave decision: a pending leave is decided by an owner or a manager of the whole business'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'leave_decision_needs_head_office';
    END IF;
    -- 3. The membership: every decision is an active membership's of this business.
    IF NEW.step IN ('approved', 'rejected')
       AND NOT coalesce(v_role IS NOT NULL AND v_status = 'active', false) THEN
        RAISE EXCEPTION 'leave decision: the decider is not an active manager login of the record''s business'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'leave_decision_needs_active_decider';
    END IF;
    -- 4. Four eyes (Q90 (b) #3): the actor who put the record to pending does not decide it -- the birth's writer when it
    --    was born pending, else the submitter. The owner's one narrow exception: no other eligible approver at the
    --    moment of the decision -- another owner who can sign in, or another active 'all' manager who is not the
    --    person's own login; the decider and the writer are left out of the set. Read after the owners' lock, in the
    --    record's own business's context alone (an empty answer elsewhere is not "nobody else": fail closed).
    IF NEW.step IN ('approved', 'rejected') AND v_state = 'pending' THEN
        v_put_pending := CASE WHEN v_born = 'pending' THEN v_born_by ELSE v_submit_by::uuid END;
        IF NOT (NEW.created_by IS DISTINCT FROM v_put_pending) THEN
            v_other := true;
            IF v_role = 'owner'
               AND NEW.tenant_id = NULLIF(pg_catalog.current_setting('app.tenant_id', true), '')::uuid THEN
                PERFORM 1
                   FROM public.admin_users AS o
                  WHERE o.tenant_id = NEW.tenant_id
                    AND o.role = 'owner'
                    AND o.status = 'active'
                  ORDER BY o.id
                    FOR SHARE;
                v_other := EXISTS (SELECT 1
                                     FROM public.resolve_admin_owners_by_tenant(NEW.tenant_id) AS r
                                    WHERE r.admin_user_id <> NEW.created_by
                                      AND r.admin_user_id IS DISTINCT FROM v_put_pending)
                        OR EXISTS (SELECT 1
                                     FROM public.admin_users AS m
                                    WHERE m.tenant_id = NEW.tenant_id
                                      AND m.id <> NEW.created_by
                                      AND m.id IS DISTINCT FROM v_put_pending
                                      AND m.role = 'manager'
                                      AND m.status = 'active'
                                      AND m.scope_mode = 'all'
                                      AND m.id IS DISTINCT FROM v_link);
            END IF;
            IF v_other THEN
                RAISE EXCEPTION 'leave decision: its writer does not decide it while another owner or head-office manager can'
                    USING ERRCODE = 'check_violation', CONSTRAINT = 'leave_decision_four_eyes';
            END IF;
        END IF;
    END IF;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd

REVOKE SELECT (requester_link), INSERT (requester_link) ON public.leave_records FROM tappa_app;
DROP INDEX public.leave_records_tenant_requester_link_idx;
ALTER TABLE public.leave_records
    DROP CONSTRAINT leave_records_link_on_request_only,
    DROP CONSTRAINT leave_records_request_types,
    DROP CONSTRAINT leave_records_request_is_pending,
    DROP CONSTRAINT leave_records_writer_unless_requested,
    DROP CONSTRAINT leave_records_origin_known,
    ADD CONSTRAINT leave_records_origin_known CHECK (origin IN ('shift_plan', 'work_hours')),
    DROP CONSTRAINT leave_records_requester_link_fk;
ALTER TABLE public.leave_records DROP COLUMN requester_link;
ALTER TABLE public.leave_records ALTER COLUMN created_by SET NOT NULL;
