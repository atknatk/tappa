-- 00135 -- M17-51 (ADR 0037 §4, §5, §10 T148-4; docs/plan/m17-ik.md M17-51 and its two hand-off notes): a change of
-- employees.admin_user_id needs an owner who can sign in as the transaction's actor, in the database too.
--
-- NORMATIVE SOURCES: the M17-51 card (the M17-49 hand-off's proposal -- "00126 biçiminde DB kemeri, BEFORE UPDATE OF
-- admin_user_id, aktör NEW.tenant_id'nin aktif bir sahibine çözülmüyorsa ret; eklemede taşıma serbest" -- taken by the
-- orchestrator, 2026-12-14); ADR 0052 "M17-50 uygulama notu" (c) (the lock order) and (g) (the link is the lever of the
-- owner's four-eyes exception); 00126 (the actor's shape: INVOKER, bound to NEW.tenant_id, fail-closed); 00081
-- (resolve_admin_owners_by_tenant); 00132 (the link's trail, which this file does not touch).
--
-- WHY. The link decides who may not decide their own record (00133, 00134) and who counts as another approver of the
-- owner's own manual entry (00134's exception: a manager linked to the record's person is no approver). tappa_app holds
-- the column through its table-level UPDATE (00129: no column REVOKE can narrow it, and ADR 0037 §4 refused rebuilding
-- employees' grants), and the binary pins its two writers (internal/db TestManagerLink_TheTwoWritersAreTheOnlyOnes).
-- This arm is the belt under that pin -- ADR 0037 §5's Threat 2, a binary that forgets its gate: a write that changes
-- a link without going through the owner's screen is refused unless the transaction names an owner of the row's own
-- business who can sign in. Like 00126 it is an ATTRIBUTION, not an authentication (Q84): a compromised tappa_app
-- (Threat 1) can set the marker itself.
--
-- THE ARM. employees BEFORE UPDATE OF admin_user_id, WHEN (OLD.admin_user_id IS DISTINCT FROM NEW.admin_user_id): a
-- statement that names the column and leaves its value as it was (SET admin_user_id = admin_user_id) never enters the
-- function. Inside, refused (23514, CONSTRAINT manager_link_needs_an_owner -- internal/domain/tenant maps the refusal by
-- that name, as 00133 and 00134's are) when
--   * no actor marker is set (current_setting('tappa.admin_actor', true), NULL or ''),
--   * a system source marker is set (tappa.admin_actor_source): the /v1 runner ('api') never carries a link (ADR 0037
--     §6: "API taşımaz"), and a migration that must touch a link takes the maintenance path below,
--   * the actor is not in resolve_admin_owners_by_tenant(NEW.tenant_id): an active owner of the row's OWN business who
--     can still get a session. The resolver answers only for the transaction's tenant context (app.tenant_id =
--     NEW.tenant_id); any other context -- or none -- is an empty answer and a refusal (fail-closed).
-- Linking and unlinking are both an owner's: a manager unlinking their own row is refused here too (ADR 0037 §5's
-- accepted "unlink -> decide -> relink" now needs an owner's hand at both ends).
-- THE BORN ARM (M17-51 round 1, orchestrator decision 2026-12-14): employees BEFORE INSERT, WHEN (NEW.admin_user_id IS
-- NOT NULL), the same function. A row born linked passes when its link is THE CARRY the function computes by
-- CreateEmployee's own rule (ADR 0037 §6: the newest deactivated row of this business with this address,
-- deactivated_at DESC NULLS LAST, then the greatest id) -- the panel's add is open to every manager and copies the
-- owner's earlier decision -- or when the actor is an owner who can sign in (the update arm's rule). Otherwise the same
-- 23514. A system source marker is refused on both arms: the API never carries (ADR 0037 §6). Without this arm an
-- INSERT INTO employees SELECT ... naming a link passed the statement scan and the database alike (the round 1 audit).
-- 00132's employees_own_card_on_insert and the trail's employees_manager_link_born still run on it.
--
-- THE ADDRESS IS COMPARED AS citext, BY NAME: OPERATOR(public.=). The function's search_path is pg_catalog and
-- pg_temp, so a bare "=" between two citext values resolves to pg_catalog's text = text through the implicit cast --
-- CASE-SENSITIVE -- while CreateEmployee's subquery (the application's search_path) compares as citext. The two
-- carries then disagreed on an address that differs only in its capitals, and a manager's add was refused (measured,
-- round 2 of the M17-51 audit; ADR 0031's identity functions name the operator the same way).
--
-- TRIGGER ORDER. PostgreSQL fires BEFORE row triggers in name order: employees_the_link_needs_an_owner sorts after
-- 00132's employees_own_card_on_update, so a linked manager's "unlink and edit a protected field in one statement" is
-- still refused by the self-card belt with its own message (TestOwnCardBelt00132_UnlinkAndEditInOneStatementIsRefused).
--
-- LOCKS. The function reads (the resolver's SELECT, the carry's SELECT) and locks nothing: the row's own lock is the
-- statement's. So the lock
-- order of ADR 0052's M17-50 note (c) holds for the writer -- employees first, the owners' rows never before it.
--
-- SECURITY INVOKER written out, owned by tappa_owner, search_path pinned, EXECUTE in the owner alone (T138's shape): a
-- trigger fires without an EXECUTE check (00061, measured) and calls the resolver with the writer's EXECUTE -- tappa_app
-- holds it (00081).
--
-- THE MAINTENANCE PATH (named, 00126's): the arm runs for the superuser and tappa_owner too. A hand-written link change
-- (a Q13 anonymisation that NULLs a link, an ops repair) disables the one trigger, writes, enables it and checks
-- pg_trigger.tgenabled = 'O' before COMMIT, in one transaction with its own lock_timeout (deploy/README.md, "M17-51").
--
-- lock_timeout 1 s, THE FIRST STATEMENT (00054's rule): CREATE TRIGGER takes SHARE ROW EXCLUSIVE on employees until the
-- commit -- every activation and panel write of employees waits, a tap's read does not.

-- +goose Up
SET LOCAL lock_timeout = '1s';

-- +goose StatementBegin
DO $$
BEGIN
    IF pg_catalog.to_regprocedure('public.employees_the_link_needs_an_owner()') IS NOT NULL THEN
        RAISE EXCEPTION 'migration 00135 (M17-51) creates the manager link''s owner arm, and it is already there. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_attribute
                    WHERE attrelid = 'public.employees'::pg_catalog.regclass AND attname = 'admin_user_id' AND NOT attisdropped)
       OR pg_catalog.to_regprocedure('public.resolve_admin_owners_by_tenant(uuid)') IS NULL THEN
        RAISE EXCEPTION 'migration 00135 (M17-51) follows 00129 and 00081: employees.admin_user_id or resolve_admin_owners_by_tenant is not there. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    -- 00126's guard, again: a role or database default of either marker would hand every session a standing actor
    -- (or source), and the arm would read it as the transaction's.
    IF EXISTS (SELECT 1 FROM pg_catalog.pg_db_role_setting AS s, pg_catalog.unnest(s.setconfig) AS c(kv)
                WHERE pg_catalog.lower(pg_catalog.split_part(c.kv, '=', 1)) IN ('tappa.admin_actor', 'tappa.admin_actor_source')) THEN
        RAISE EXCEPTION 'migration 00135 (M17-51): a role or database default (ALTER ROLE / ALTER DATABASE ... SET) names the actor marker or its source; every session would carry a standing actor and the arm would pass on it. Reset it, then migrate again. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION public.employees_the_link_needs_an_owner()
    RETURNS trigger
    LANGUAGE plpgsql
    SECURITY INVOKER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_actor uuid;
    v_carry uuid;
BEGIN
    IF TG_WHEN <> 'BEFORE' OR TG_LEVEL <> 'ROW' OR TG_OP NOT IN ('UPDATE', 'INSERT')
       OR TG_RELID <> 'public.employees'::pg_catalog.regclass THEN
        RAISE EXCEPTION 'employees_the_link_needs_an_owner: bound to a table or an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF NULLIF(pg_catalog.current_setting('tappa.admin_actor_source', true), '') IS NOT NULL THEN
        RAISE EXCEPTION 'linking a manager login to an employee row is an owner''s act; a system writer does not carry it'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'manager_link_needs_an_owner';
    END IF;
    IF TG_OP = 'INSERT' THEN
        -- The carry (ADR 0037 §6), computed here by CreateEmployee's own rule: the link of the newest deactivated
        -- row of this business with this address (deactivated_at DESC NULLS LAST, then the greatest id). A row born
        -- with exactly that link copies the owner's earlier decision; any other born link is an owner's act. The
        -- read takes no lock (the M17-50 lock order: nothing before the row's own write).
        SELECT c.admin_user_id INTO v_carry
          FROM public.employees AS c
         WHERE c.tenant_id = NEW.tenant_id
           AND NEW.email IS NOT NULL
           AND c.email OPERATOR(public.=) NEW.email
           AND c.status = 'deactivated'
           AND c.admin_user_id IS NOT NULL
         ORDER BY c.deactivated_at DESC NULLS LAST, c.id DESC
         LIMIT 1;
        IF v_carry IS NOT NULL AND v_carry = NEW.admin_user_id THEN
            RETURN NEW;
        END IF;
    END IF;
    v_actor := NULLIF(pg_catalog.current_setting('tappa.admin_actor', true), '')::uuid;
    IF v_actor IS NULL THEN
        RAISE EXCEPTION 'linking a manager login to an employee row needs an owner as the transaction''s actor, and none is set'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'manager_link_needs_an_owner';
    END IF;
    IF NOT EXISTS (SELECT 1 FROM public.resolve_admin_owners_by_tenant(NEW.tenant_id) AS o
                    WHERE o.admin_user_id = v_actor) THEN
        RAISE EXCEPTION 'linking a manager login to an employee row needs an owner of the row''s business who can sign in'
            USING ERRCODE = 'check_violation', CONSTRAINT = 'manager_link_needs_an_owner';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION public.employees_the_link_needs_an_owner() FROM PUBLIC;

CREATE TRIGGER employees_the_link_needs_an_owner
    BEFORE UPDATE OF admin_user_id ON public.employees
    FOR EACH ROW
    WHEN (OLD.admin_user_id IS DISTINCT FROM NEW.admin_user_id)
    EXECUTE FUNCTION public.employees_the_link_needs_an_owner();

-- The born arm (M17-51 round 1): a row born linked is the carry or an owner's act.
CREATE TRIGGER employees_the_born_link_needs_an_owner_or_the_carry
    BEFORE INSERT ON public.employees
    FOR EACH ROW
    WHEN (NEW.admin_user_id IS NOT NULL)
    EXECUTE FUNCTION public.employees_the_link_needs_an_owner();

-- +goose Down
-- Taking the arm away widens nothing that is stored: no refusal (00126's Down). employees is read by every tap; the
-- DROPs give up after a second behind a long reader.
SET LOCAL lock_timeout = '1s';

DROP TRIGGER employees_the_born_link_needs_an_owner_or_the_carry ON public.employees;
DROP TRIGGER employees_the_link_needs_an_owner ON public.employees;
DROP FUNCTION public.employees_the_link_needs_an_owner();
