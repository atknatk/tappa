-- 00126 -- M17-05 (orchestrator decisions 2026-12-10; M17-03's handover, M17-04's precondition): the two
-- WIDENING paths of a manager's scope need an owner as the transaction's actor, in the database too.
--
-- NORMATIVE SOURCES: docs/plan/m17-ik.md M17-05, "Kip/kapsam tetikleyicisi" (both arms, their conditions,
-- the reasons for AFTER and no column list, the maintenance path, the tests); docs/adr/0052-ik-modulu.md
-- "M17-03 uygulama notu" item 2 and "M17-05 uygulama notu"; 00122 (the mode, the scope table, the mode
-- trigger admin_users_scope_mode_follows_role); 00081 (resolve_admin_owners_by_tenant).
--
-- THE ACTOR is the transaction-local setting current_setting('tappa.admin_actor', true) reads:
-- internal/adminauth's one helper writes it from a session that passed Verify (set_config(..., true): it
-- never outlives the transaction). It is an
-- ATTRIBUTION, not an authentication (00097's tappa.plan_changed_by): a role that can set it itself can
-- name an owner's id (Q84). What these arms add is that a write which widens a scope without going through
-- the panel's path -- a forgotten predicate, a hand-written statement, a future writer -- is refused unless
-- the transaction names an owner who can sign in and who is not the row being widened. No marker, or an
-- empty one, refuses (fail-closed).
--
-- THE TWO ARMS.
--   admin_users     AFTER UPDATE, no column list, WHEN the row went 'locations' -> 'all' OR a non-owner
--                   became an owner (the widening the orchestrator chose, 2026-12-10). Refused when the
--                   actor is not in resolve_admin_owners_by_tenant(NEW.tenant_id) OR NEW.id is the actor.
--                   * AFTER, so the arm sees the row's last state whatever the BEFORE triggers did: 00122's
--                     follows_role writes 'all' on SET role = 'owner', and UPDATE OF scope_mode would not
--                     fire on that (a BEFORE trigger's change to NEW is not in the SET list), nor would a
--                     BEFORE arm that sorts before follows_role see it.
--                   * The owners are read after the statement: a manager who widens their own row has
--                     become an owner by then -- hence the NEW.id condition. No legitimate path trips it:
--                     an owner's own row is already an owner and already 'all'.
--                   * The role half closes the two named residues of the location half alone: an 'all'
--                     manager's own promotion, and one statement promoting the actor and a target together
--                     (the actor's row is refused by the NEW.id condition, so the whole statement is).
--                   * The WHEN keeps the resolver off every other admin_users write (password, status,
--                     sign-in stamps) and off the identity definer's (it neither moves a row to 'all' nor
--                     writes role, and holds no EXECUTE on the resolver).
--   admin_user_scopes  AFTER INSERT, every row: refused when the actor is not in the owners set OR
--                   NEW.created_by is not the actor.
-- Not covered, on purpose: a scope row's DELETE and 'all' -> 'locations' only narrow; the writes' own
-- predicates and M17-03's closed-list scan bind them.
--
-- SECURITY INVOKER, owned by tappa_owner, search_path pinned, EXECUTE in the owner alone (T138's shape):
-- a trigger fires without an EXECUTE check, and as the writer it calls the resolver with the writer's
-- privilege -- tappa_app's EXECUTE, in the writer's tenant context (the resolver answers only for that).
--
-- THE MAINTENANCE PATH (named): the arms run for the superuser and for tappa_owner too. A hand-written
-- widening -- an ops exit that turns 'locations' rows 'all' -- disables the one arm, writes, enables it and
-- checks pg_trigger.tgenabled = 'O' before COMMIT, in one transaction with its own lock_timeout
-- (deploy/README.md). The Downs below this file run after its arms are gone and need no path.

-- +goose Up
SET LOCAL lock_timeout = '1s';

-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_catalog.pg_proc
                WHERE proname IN ('admin_users_widening_needs_an_owner', 'admin_user_scopes_need_an_owner')) THEN
        RAISE EXCEPTION 'migration 00126 (M17-05) creates the two scope-widening arms, and one of them is already there. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF pg_catalog.to_regclass('public.admin_user_scopes') IS NULL
       OR pg_catalog.to_regprocedure('public.resolve_admin_owners_by_tenant(uuid)') IS NULL THEN
        RAISE EXCEPTION 'migration 00126 (M17-05) follows 00122 and 00081: the scope table or the owners'' resolver is not there. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

-- 🔴 NO ROLE OR DATABASE DEFAULT OF THE MARKER (1st audit round). The arms read the marker as the
-- transaction left it; an `ALTER ROLE ... SET` or `ALTER DATABASE ... SET` of either marker would hand every
-- session of that role or database a standing actor -- the arms would read it as the transaction's and pass
-- (fail-open). pg_db_role_setting holds every such default; the Up refuses while one names either marker.
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_catalog.pg_db_role_setting AS s, pg_catalog.unnest(s.setconfig) AS c(kv)
                WHERE pg_catalog.lower(pg_catalog.split_part(c.kv, '=', 1)) IN ('tappa.admin_actor', 'tappa.admin_actor_source')) THEN
        RAISE EXCEPTION 'migration 00126 (M17-05): a role or database default (ALTER ROLE / ALTER DATABASE ... SET) names the actor marker or its source; every session would carry a standing actor and the arms would pass on it. Reset it, then migrate again. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION public.admin_users_widening_needs_an_owner()
    RETURNS trigger
    LANGUAGE plpgsql
    SECURITY INVOKER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_actor uuid;
BEGIN
    IF TG_WHEN <> 'AFTER' OR TG_LEVEL <> 'ROW' OR TG_OP <> 'UPDATE'
       OR TG_RELID <> 'public.admin_users'::pg_catalog.regclass THEN
        RAISE EXCEPTION 'admin_users_widening_needs_an_owner: bound to a table or an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    v_actor := NULLIF(pg_catalog.current_setting('tappa.admin_actor', true), '')::uuid;
    IF v_actor IS NULL THEN
        RAISE EXCEPTION 'widening a manager''s scope needs an owner as the transaction''s actor, and none is set'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
    IF v_actor = NEW.id
       OR NOT EXISTS (SELECT 1 FROM public.resolve_admin_owners_by_tenant(NEW.tenant_id) AS o
                       WHERE o.admin_user_id = v_actor) THEN
        RAISE EXCEPTION 'widening a manager''s scope needs an owner who can sign in, other than the membership widened'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION public.admin_users_widening_needs_an_owner() FROM PUBLIC;

CREATE TRIGGER admin_users_widening_needs_an_owner
    AFTER UPDATE ON public.admin_users
    FOR EACH ROW
    WHEN ((OLD.scope_mode = 'locations' AND NEW.scope_mode = 'all') OR (OLD.role <> 'owner' AND NEW.role = 'owner'))
    EXECUTE FUNCTION public.admin_users_widening_needs_an_owner();

-- +goose StatementBegin
CREATE FUNCTION public.admin_user_scopes_need_an_owner()
    RETURNS trigger
    LANGUAGE plpgsql
    SECURITY INVOKER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_actor uuid;
BEGIN
    IF TG_WHEN <> 'AFTER' OR TG_LEVEL <> 'ROW' OR TG_OP <> 'INSERT'
       OR TG_RELID <> 'public.admin_user_scopes'::pg_catalog.regclass THEN
        RAISE EXCEPTION 'admin_user_scopes_need_an_owner: bound to a table or an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    v_actor := NULLIF(pg_catalog.current_setting('tappa.admin_actor', true), '')::uuid;
    IF v_actor IS NULL THEN
        RAISE EXCEPTION 'a location scope row needs an owner as the transaction''s actor, and none is set'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
    IF NEW.created_by IS DISTINCT FROM v_actor
       OR NOT EXISTS (SELECT 1 FROM public.resolve_admin_owners_by_tenant(NEW.tenant_id) AS o
                       WHERE o.admin_user_id = v_actor) THEN
        RAISE EXCEPTION 'a location scope row needs an owner who can sign in as its writer'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION public.admin_user_scopes_need_an_owner() FROM PUBLIC;

CREATE TRIGGER admin_user_scopes_need_an_owner
    AFTER INSERT ON public.admin_user_scopes
    FOR EACH ROW
    EXECUTE FUNCTION public.admin_user_scopes_need_an_owner();

-- +goose Down
-- Taking a guard away widens nothing that is stored: no refusal. admin_users is read on every panel
-- request; the DROPs give up after a second behind a long reader.
SET LOCAL lock_timeout = '1s';

DROP TRIGGER admin_user_scopes_need_an_owner ON public.admin_user_scopes;
DROP FUNCTION public.admin_user_scopes_need_an_owner();
DROP TRIGGER admin_users_widening_needs_an_owner ON public.admin_users;
DROP FUNCTION public.admin_users_widening_needs_an_owner();
