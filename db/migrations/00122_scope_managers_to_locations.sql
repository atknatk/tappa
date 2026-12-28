-- 00122 -- M17-03 (ADR 0052 Ç1): a panel manager scoped to locations -- the scope's schema.
--
-- NORMATIVE SOURCES: docs/plan/m17-ik.md M17-03 (the card: an explicit mode, a scope table, a trigger
-- that keeps an owner unscoped and brings a revived manager back with an EMPTY scope, the owners'
-- predicate on every write); docs/adr/0052-ik-modulu.md Ç1 (the absence of a row is no authority;
-- a scope that cannot be read is a 503, never "everything"); docs/adr/0031-tek-kimlik-cok-isletme.md
-- (R16: tappa_app never reads unlinked_at; the identity definer's matrix does not widen);
-- docs/adr/0028-dis-api-anahtar-akis-webhook.md §1 (the `arwd` rule).
--
-- WHAT A MEMBERSHIP NOW SAYS. admin_users.scope_mode is 'all' or 'locations':
--   owner                  -> unscoped (the trigger writes 'all' on every write; the CHECK holds it);
--   manager + 'all'        -> head office: every manager today, and every row this file meets;
--   manager + 'locations'  -> a branch manager: only the locations its CURRENT-GENERATION scope rows
--                             name -- and ZERO rows is a legal, fail-closed "nothing" (no "last row"
--                             trigger: deleting the last row narrows, it never widens).
-- The DEFAULT stays 'all' in this file: a manager born before M17-04 is head office, exactly as
-- today, because no handler applies the scope yet. M17-04's migration moves the DEFAULT to
-- 'locations' in the card where a branch manager can first be born.
--
-- 🔴 THE GENERATION, NOT A CLOCK (the card's choice between scope_epoch and a counter). Every scope
-- row carries the scope_gen its manager had when the row was written -- the BEFORE INSERT trigger
-- below reads it from admin_users, nobody else writes it -- and the one reader counts only the rows
-- whose scope_gen equals the manager's. The admin_users trigger moves scope_gen on exactly two
-- events: a manager REVIVED (unlinked_at NOT NULL -> NULL: the invitation's acceptance, 00085, and
-- identity_relink_refused, 00072 -- both SET unlinked_at = NULL; no other writer revives a refused
-- row, measured in M17-03) and a manager moved 'all' -> 'locations'. So old scope rows never come
-- back to a revived or a re-branched manager. A timestamp epoch (clock_timestamp() against
-- created_at) would answer the same on a steady clock and wrongly after a backward NTP step: rows
-- written before the step could sit after the new epoch and be counted again (fail-open). A counter
-- has no clock to step back.
--   * "Mode first, rows after", in one transaction: a row written before the 'all' -> 'locations'
--     write carries the old generation and is not counted. The product's insert also refuses a row
--     while the manager is 'all' (internal/db/adminscope.go), so the wrong order fails loudly there.
--   * scope_gen is not writable by tappa_app (no INSERT or UPDATE on it in either table).
--
-- 🔴 NO GRANT TO THE IDENTITY DEFINER, AND NONE IS NEEDED. tappa_identitydefiner revives a row in
-- place and its SET lists never name scope_mode or scope_gen; the trigger changes NEW, which takes no
-- privilege, and reads only OLD/NEW -- row values, not columns -- so the trigger also runs when the
-- writer cannot SELECT unlinked_at (measured in the card). ADR 0031's matrices do not move.
--
-- 🔴 00102's check_violation branch. identity_unlink_backfilled disables a row when its UPDATE trips a
-- CHECK whose name it does not know (contract B's). The new CHECKs below are not on its list; they
-- never trip on that UPDATE, because this trigger writes 'all' to an owner on every write and leaves a
-- manager's mode and generation as they were (TestAdminScope_AnOwnersUnlinkLeavesItUnlinkedNotDisabled).
--
-- admin_users is small and is read on every panel request (TouchAdminSession): every statement that
-- locks it runs under the file's lock_timeout (1 s) and gives up with 55P03 instead of queueing the
-- panel behind it. The CHECKs scan a handful of rows; no index is added to admin_users.

-- +goose Up
SET LOCAL lock_timeout = '1s';

-- +goose StatementBegin
DO $$
BEGIN
    IF pg_catalog.to_regclass('public.admin_user_scopes') IS NOT NULL
       OR EXISTS (SELECT 1 FROM pg_catalog.pg_attribute a
                   WHERE a.attrelid = 'public.admin_users'::pg_catalog.regclass
                     AND a.attname IN ('scope_mode', 'scope_gen') AND NOT a.attisdropped)
       OR EXISTS (SELECT 1 FROM pg_catalog.pg_proc p
                   WHERE p.proname IN ('admin_users_scope_mode_follows_role', 'admin_user_scopes_take_the_generation')) THEN
        RAISE EXCEPTION 'migration 00122 (M17-03) creates admin_users.scope_mode, admin_users.scope_gen, admin_user_scopes and their two trigger functions, and one of them is already there. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF pg_catalog.to_regprocedure('public.resolve_admin_owners_by_tenant(uuid)') IS NULL THEN
        RAISE EXCEPTION 'migration 00122 (M17-03) follows 00081: every scope write is bound to resolve_admin_owners_by_tenant, and it is not there. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

-- One ALTER, one ACCESS EXCLUSIVE: the two columns are a catalogue change (constant DEFAULTs), and
-- every existing row reads 'all' and generation 0 -- today's behaviour, head office.
ALTER TABLE admin_users
    ADD COLUMN scope_mode text NOT NULL DEFAULT 'all',
    ADD COLUMN scope_gen bigint NOT NULL DEFAULT 0,
    ADD CONSTRAINT admin_users_scope_mode_known CHECK (scope_mode IN ('all', 'locations')),
    ADD CONSTRAINT admin_users_owner_scope_is_all CHECK (role <> 'owner' OR scope_mode = 'all'),
    ADD CONSTRAINT admin_users_scope_gen_not_negative CHECK (scope_gen >= 0);

-- --- the mode follows the role and the revival ------------------------------------------------------
-- SECURITY INVOKER: it changes NEW and reads OLD/NEW alone (no table), so it needs nothing of the
-- writer -- tappa_app, tappa_identitydefiner or the owner. EXECUTE in its owner alone (a trigger fires
-- without an EXECUTE check); its body asserts its table and its events.
-- +goose StatementBegin
CREATE FUNCTION public.admin_users_scope_mode_follows_role()
    RETURNS trigger
    LANGUAGE plpgsql
    SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    IF TG_WHEN <> 'BEFORE' OR TG_LEVEL <> 'ROW' OR TG_OP NOT IN ('INSERT', 'UPDATE')
       OR TG_RELID <> 'public.admin_users'::pg_catalog.regclass THEN
        RAISE EXCEPTION 'admin_users_scope_mode_follows_role: bound to a table or an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    -- An owner is never scoped, on every write: a new owner row (whatever the DEFAULT says once M17-04
    -- moves it), a promotion, and the definer's own writes (the unlink, the relink). The scope rows a
    -- promoted manager held are the promotion's to delete, in its transaction (internal/adminauth).
    IF NEW.role = 'owner' THEN
        NEW.scope_mode := 'all';
        IF TG_OP = 'UPDATE' THEN
            NEW.scope_gen := OLD.scope_gen;
        END IF;
        RETURN NEW;
    END IF;
    IF TG_OP = 'UPDATE' THEN
        IF OLD.unlinked_at IS NOT NULL AND NEW.unlinked_at IS NULL AND NEW.role = 'manager' THEN
            -- REVIVED: a refused manager taken back in place. It comes back a branch manager with
            -- an empty scope, whatever it was before -- its old rows are a past generation.
            NEW.scope_mode := 'locations';
            NEW.scope_gen := OLD.scope_gen + 1;
        ELSIF OLD.scope_mode = 'all' AND NEW.scope_mode = 'locations' THEN
            -- Head office made a branch manager: rows of an earlier branch period do not come back.
            NEW.scope_gen := OLD.scope_gen + 1;
        ELSE
            NEW.scope_gen := OLD.scope_gen;
        END IF;
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION public.admin_users_scope_mode_follows_role() FROM PUBLIC;

CREATE TRIGGER admin_users_scope_mode_follows_role
    BEFORE INSERT OR UPDATE OF role, unlinked_at, scope_mode ON public.admin_users
    FOR EACH ROW
    EXECUTE FUNCTION public.admin_users_scope_mode_follows_role();

-- --- the scope rows ---------------------------------------------------------------------------------
-- One row is one location in one manager's scope, in one generation. Configuration, not evidence: a
-- row is deleted when the scope is set again (tappa_app holds DELETE, never UPDATE), and every change
-- is an audit_log row of the business (internal/adminauth).
--   * created_at is the DATABASE's (clock_timestamp()), outside tappa_app's INSERT (CLAUDE.md §6).
--   * scope_gen is the trigger's, outside tappa_app's INSERT.
--   * The location key is ON DELETE RESTRICT: a venue in a scope cannot be deleted from under it, so a
--     deleted branch never leaves its manager seeing "everything" (internal/domain/tenant answers it
--     with a sentence, not a 500).
--   * One row per (manager, location, generation): a row of an older generation does not block the
--     same location being given again after a revival or a re-branching.
CREATE TABLE admin_user_scopes (
    id            uuid        NOT NULL DEFAULT gen_random_uuid(),
    tenant_id     uuid        NOT NULL REFERENCES tenants (id) ON DELETE RESTRICT,
    admin_user_id uuid        NOT NULL,
    location_id   uuid        NOT NULL,
    scope_gen     bigint      NOT NULL,
    created_by    uuid        NOT NULL,
    created_at    timestamptz NOT NULL DEFAULT clock_timestamp(),
    CONSTRAINT admin_user_scopes_pkey PRIMARY KEY (id),
    -- The manager, the location and the owner who wrote the row are all the row's own tenant's.
    CONSTRAINT admin_user_scopes_admin_user_fk FOREIGN KEY (admin_user_id, tenant_id)
        REFERENCES admin_users (id, tenant_id) ON DELETE RESTRICT,
    CONSTRAINT admin_user_scopes_location_fk FOREIGN KEY (location_id, tenant_id)
        REFERENCES locations (id, tenant_id) ON DELETE RESTRICT,
    CONSTRAINT admin_user_scopes_created_by_fk FOREIGN KEY (created_by, tenant_id)
        REFERENCES admin_users (id, tenant_id) ON DELETE RESTRICT,
    CONSTRAINT admin_user_scopes_scope_gen_not_negative CHECK (scope_gen >= 0),
    CONSTRAINT admin_user_scopes_one_per_generation UNIQUE (tenant_id, admin_user_id, location_id, scope_gen)
);

-- tenant_id leads (CLAUDE.md §6): RLS, and the one reader's (tenant, manager, generation) lookup goes
-- through the UNIQUE above. This one serves a location's RESTRICT check and "who is scoped here".
CREATE INDEX admin_user_scopes_tenant_location_idx ON admin_user_scopes (tenant_id, location_id);

ALTER TABLE admin_user_scopes ENABLE ROW LEVEL SECURITY;
ALTER TABLE admin_user_scopes FORCE ROW LEVEL SECURITY;
CREATE POLICY admin_user_scopes_tenant_isolation ON admin_user_scopes
    USING      (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

-- --- a row takes its manager's generation -----------------------------------------------------------
-- SECURITY INVOKER (00115's shape): as tappa_app it reads admin_users (id, tenant_id, role,
-- scope_gen) under RLS in the transaction's tenant -- a manager of another tenant is not found and the
-- row is refused. It also refuses a row for anybody but a manager: an owner is never scoped. EXECUTE
-- in its owner alone; its body asserts its table and its event.
-- +goose StatementBegin
CREATE FUNCTION public.admin_user_scopes_take_the_generation()
    RETURNS trigger
    LANGUAGE plpgsql
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_role  text;
    v_gen   bigint;
    v_found boolean;
BEGIN
    IF TG_WHEN <> 'BEFORE' OR TG_LEVEL <> 'ROW' OR TG_OP <> 'INSERT'
       OR TG_RELID <> 'public.admin_user_scopes'::pg_catalog.regclass THEN
        RAISE EXCEPTION 'admin_user_scopes_take_the_generation: bound to a table or an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    SELECT u.role, u.scope_gen INTO v_role, v_gen
      FROM public.admin_users AS u
     WHERE u.id = NEW.admin_user_id
       AND u.tenant_id = NEW.tenant_id;
    v_found := FOUND;
    IF NOT v_found THEN
        RAISE EXCEPTION 'a location scope names a manager of its own tenant'
            USING ERRCODE = 'foreign_key_violation';
    END IF;
    IF v_role IS DISTINCT FROM 'manager' THEN
        RAISE EXCEPTION 'a location scope belongs to a manager: an owner is never scoped'
            USING ERRCODE = 'restrict_violation';
    END IF;
    NEW.scope_gen := v_gen;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION public.admin_user_scopes_take_the_generation() FROM PUBLIC;

CREATE TRIGGER admin_user_scopes_take_the_generation
    BEFORE INSERT ON public.admin_user_scopes
    FOR EACH ROW
    EXECUTE FUNCTION public.admin_user_scopes_take_the_generation();

-- --- tappa_app (ADR 0028 §1's `arwd` rule) --------------------------------------------------------
-- admin_users: tappa_app reads the two new columns and writes the mode alone (the generation is the
-- trigger's); nothing on INSERT -- a new membership takes the DEFAULT. admin_users has no table-level
-- SELECT, INSERT or UPDATE for tappa_app (00017, 00069), so a new column is reachable only by name.
GRANT SELECT (scope_mode, scope_gen) ON admin_users TO tappa_app;
GRANT UPDATE (scope_mode) ON admin_users TO tappa_app;

-- admin_user_scopes: reads every column, inserts a row by naming its tenant, manager, location and
-- writer (id, scope_gen and created_at are the database's), deletes rows (the scope is set again by
-- replacing its rows), never updates.
REVOKE ALL ON admin_user_scopes FROM tappa_app;
GRANT SELECT (id, tenant_id, admin_user_id, location_id, scope_gen, created_by, created_at)
    ON admin_user_scopes TO tappa_app;
GRANT INSERT (tenant_id, admin_user_id, location_id, created_by) ON admin_user_scopes TO tappa_app;
GRANT DELETE ON admin_user_scopes TO tappa_app;

-- The reach, measured rather than assumed: tappa_app writes no generation, no created_at and no id,
-- updates and truncates nothing of the scope, inserts neither new admin_users column and updates only
-- the mode; and the product's other roles -- the resolver, the identity definer, the holding definer, the
-- feed writer -- and PUBLIC hold no privilege (any verb but PostgreSQL 17's MAINTAIN) on the scope table
-- or the two new columns, through no membership (a named role this cluster does not have is skipped). In
-- production nothing else checks these roles at deploy time -- CI's catalogue tests do not run there.
-- TestAdminScope00122_TheUpRefusesAProductRoleOrPublicThatReachesTheScope refuses through each part on its
-- own: the named-role EXISTS through SELECT, TRUNCATE, REFERENCES and TRIGGER on the table, INSERT on the
-- new columns and one membership case (DELETE and UPDATE have no case of their own); and -- with the four
-- roles renamed away and a verb no tappa_app clause checks (SELECT) -- PUBLIC's table clause and PUBLIC's
-- column clause.
--
-- 🔴 NAMED ROLES, NOT "EVERY ROLE BUT" (the 00107 / 00108 / 00111 / 00115 precedent). Production carries
-- ADR 0048's two BYPASSRLS human ops roles, tappa_readonly and tappa_readwrite (ADR 0051 §1 item 15): a
-- table-level SELECT on every table and a default ACL that hands them SELECT on every new table -- so
-- admin_users.scope_mode / scope_gen and admin_user_scopes are readable to them the moment this file
-- runs, and an assertion over "every role but tappa_app" refused this Up there (measured, M17-03 audit;
-- TestAdminScope00122_TheUpRunsBesideTheOpsRoles). That read is intended: neither the table nor the two
-- columns carry personal data, so the plan's REVOKE rule (docs/plan/m17-ik.md, "Her kartın miras aldığı
-- kısıtlar" -> "Kişisel veri", personal-data tables only) does not apply. The operator's two roles are not
-- named here either: a migration that names them is an operator migration for opAtVersion
-- (operatorapi_test.go's TestOpAtVersion_SkipsOnlyMigrationsWithoutAnOperatorObject); their reach on the
-- new objects, like every role's, is pinned role by role by m11schema_test.go's matrix and
-- privcatalog_test.go's allowlist.
-- +goose StatementBegin
DO $$
BEGIN
    IF pg_catalog.has_table_privilege('tappa_app', 'public.admin_user_scopes', 'UPDATE')
       OR pg_catalog.has_table_privilege('tappa_app', 'public.admin_user_scopes', 'TRUNCATE')
       OR pg_catalog.has_any_column_privilege('tappa_app', 'public.admin_user_scopes', 'UPDATE')
       OR EXISTS (SELECT 1 FROM pg_catalog.pg_attribute a
                   WHERE a.attrelid = 'public.admin_user_scopes'::pg_catalog.regclass AND a.attnum > 0 AND NOT a.attisdropped
                     AND a.attname NOT IN ('tenant_id', 'admin_user_id', 'location_id', 'created_by')
                     AND pg_catalog.has_column_privilege('tappa_app', a.attrelid, a.attnum, 'INSERT'))
       OR pg_catalog.has_column_privilege('tappa_app', 'public.admin_users', 'scope_mode', 'INSERT')
       OR pg_catalog.has_column_privilege('tappa_app', 'public.admin_users', 'scope_gen', 'INSERT')
       OR pg_catalog.has_column_privilege('tappa_app', 'public.admin_users', 'scope_gen', 'UPDATE')
       OR pg_catalog.has_function_privilege('tappa_app', 'public.admin_users_scope_mode_follows_role()', 'EXECUTE')
       OR pg_catalog.has_function_privilege('tappa_app', 'public.admin_user_scopes_take_the_generation()', 'EXECUTE')
       -- PUBLIC, every verb a table and a column carry (MAINTAIN aside: PostgreSQL 17's).
       OR pg_catalog.has_any_column_privilege('public', 'public.admin_user_scopes', 'SELECT')
       OR pg_catalog.has_any_column_privilege('public', 'public.admin_user_scopes', 'INSERT')
       OR pg_catalog.has_any_column_privilege('public', 'public.admin_user_scopes', 'UPDATE')
       OR pg_catalog.has_any_column_privilege('public', 'public.admin_user_scopes', 'REFERENCES')
       OR pg_catalog.has_table_privilege('public', 'public.admin_user_scopes', 'DELETE')
       OR pg_catalog.has_table_privilege('public', 'public.admin_user_scopes', 'TRUNCATE')
       OR pg_catalog.has_table_privilege('public', 'public.admin_user_scopes', 'TRIGGER')
       OR EXISTS (SELECT 1 FROM (VALUES ('scope_mode'), ('scope_gen')) AS c(col), (VALUES ('SELECT'), ('INSERT'), ('UPDATE'), ('REFERENCES')) AS v(verb)
                   WHERE pg_catalog.has_column_privilege('public', 'public.admin_users', c.col, v.verb))
       -- The product's other roles, the same verbs. A grant to PUBLIC is every role's, so this half also
       -- sees one; the PUBLIC half above is what stands where none of the four exists.
       OR EXISTS (SELECT 1 FROM pg_catalog.pg_roles r
                   WHERE r.rolname IN ('tappa_resolver', 'tappa_identitydefiner', 'tappa_holdingdefiner', 'tappa_feedwriter')
                     AND (pg_catalog.has_any_column_privilege(r.oid, 'public.admin_user_scopes'::pg_catalog.regclass, 'SELECT')
                          OR pg_catalog.has_any_column_privilege(r.oid, 'public.admin_user_scopes'::pg_catalog.regclass, 'INSERT')
                          OR pg_catalog.has_any_column_privilege(r.oid, 'public.admin_user_scopes'::pg_catalog.regclass, 'UPDATE')
                          OR pg_catalog.has_any_column_privilege(r.oid, 'public.admin_user_scopes'::pg_catalog.regclass, 'REFERENCES')
                          OR pg_catalog.has_table_privilege(r.oid, 'public.admin_user_scopes'::pg_catalog.regclass, 'DELETE')
                          OR pg_catalog.has_table_privilege(r.oid, 'public.admin_user_scopes'::pg_catalog.regclass, 'TRUNCATE')
                          OR pg_catalog.has_table_privilege(r.oid, 'public.admin_user_scopes'::pg_catalog.regclass, 'TRIGGER')
                          OR EXISTS (SELECT 1 FROM (VALUES ('scope_mode'), ('scope_gen')) AS c(col), (VALUES ('SELECT'), ('INSERT'), ('UPDATE'), ('REFERENCES')) AS v(verb)
                                      WHERE pg_catalog.has_column_privilege(r.oid, 'public.admin_users'::pg_catalog.regclass, c.col, v.verb)))) THEN
        RAISE EXCEPTION 'migration 00122 (M17-03): tappa_app must not write a scope row''s generation, created_at or id, update or truncate a scope row, insert admin_users.scope_mode or scope_gen, update scope_gen, or run either trigger function; and PUBLIC, tappa_resolver, tappa_identitydefiner, tappa_holdingdefiner and tappa_feedwriter may hold no privilege on admin_user_scopes (SELECT, INSERT, UPDATE, REFERENCES, DELETE, TRUNCATE, TRIGGER) or on the two new admin_users columns (SELECT, INSERT, UPDATE, REFERENCES) -- also through a role membership one of these holds. Fix it by hand, then migrate again. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

-- +goose Down
-- 🔴 A DOWN THAT WOULD WIDEN A MANAGER REFUSES (the 00068 / 00108 / 00115 precedent). Dropping the mode
-- while a membership is 'locations', or the table while it holds a scope row, would turn a branch
-- manager into head office the moment the previous binary reads the row: so while either exists this
-- Down stops and changes nothing; on a database with neither it takes everything this file added
-- away. After the first branch manager the way back is the binary, not the schema.
--
-- Every table the Down touches is LOCKED BEFORE IT IS LOOKED AT, in one statement, child first:
-- between an unlocked EXISTS and the DROP a scope row or a revival could commit. The DROP TABLE takes
-- ACCESS EXCLUSIVE on the three tables its keys name (their key triggers), the column drops on
-- admin_users; so all four are taken here and the Down either holds every lock it needs before it
-- reads anything or gives up with 55P03 having done nothing.
SET LOCAL lock_timeout = '1s';

LOCK TABLE public.admin_user_scopes, public.admin_users, public.locations, public.tenants IN ACCESS EXCLUSIVE MODE;

-- 🔴 ONLY A ROLE THAT SEES EVERY ROW MAY JUDGE "NO ROW" (00082's guard, security audit of M17-03). Both
-- tables are FORCE ROW LEVEL SECURITY: a non-superuser, non-BYPASSRLS runner -- even their owner, with no
-- tenant context -- would see 0 rows in both EXISTS below and drop a populated scope. Such a runner is
-- refused first.
-- +goose StatementBegin
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_roles
                    WHERE rolname = current_user AND (rolsuper OR rolbypassrls)) THEN
        RAISE EXCEPTION 'migration 00122 Down: the running role is neither superuser nor BYPASSRLS; under FORCE ROW LEVEL SECURITY it would see no scope row and no ''locations'' membership and drop them unseen. Run the migrations as tappa_owner. Nothing was changed.'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
    IF EXISTS (SELECT 1 FROM public.admin_user_scopes)
       OR EXISTS (SELECT 1 FROM public.admin_users WHERE scope_mode = 'locations') THEN
        RAISE EXCEPTION 'migration 00122 Down: a membership is scoped to locations or a scope row exists; dropping the scope would make a branch manager head office. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

DROP TABLE public.admin_user_scopes;
DROP FUNCTION public.admin_user_scopes_take_the_generation();
DROP TRIGGER admin_users_scope_mode_follows_role ON public.admin_users;
DROP FUNCTION public.admin_users_scope_mode_follows_role();
-- The column grants go with the columns.
ALTER TABLE public.admin_users
    DROP CONSTRAINT admin_users_scope_gen_not_negative,
    DROP CONSTRAINT admin_users_owner_scope_is_all,
    DROP CONSTRAINT admin_users_scope_mode_known,
    DROP COLUMN scope_gen,
    DROP COLUMN scope_mode;
