-- 00128 -- M17-10 (ADR 0052; docs/plan/m17-ik.md M17-10): a panel member's own preferences -- the unit a
-- grid shows, the columns it hides or shows, the branch a scoped panel opens on -- kept on the server, per
-- MEMBERSHIP (an admin_users row: one person who belongs to two businesses has two sets, ADR 0031).
--
-- NORMATIVE SOURCES: docs/plan/m17-ik.md M17-10 (the card: a closed key set, a small value, the reader that
-- ignores a stored unit outside today's scope); docs/adr/0052-ik-modulu.md Ç1 (a scoped manager with no
-- selected branch sees NOTHING, never everything) and "M17-10 uygulama notu"; CLAUDE.md §4.5, §6 (the
-- five; the `arwd` rule of ADR 0028 §1).
--
-- 🔴 A PREFERENCE IS NEVER A PERMISSION. A row says which unit a manager last chose, not which units the
-- manager may read: the reader (internal/adminauth, preferences.go) offers a stored unit only while the
-- permission matrix lets the membership read it TODAY, and falls back otherwise (one location in scope ->
-- that location; several -> no selection; head office and the owner -> the first unit). Every read the
-- panel makes is still filtered by the scope on its own request (M17-04). So this table opens nothing, and
-- a scope that narrows after a choice leaks nothing through the old choice.
--
-- THE ROW. One per (membership, key) -- the primary key, which is also the card's UNIQUE (tenant_id,
-- admin_user_id, key) and the index led by tenant_id (CLAUDE.md §6). key is a CLOSED set (the CHECK below);
-- value is a small JSON object (the two CHECKs below: an object, at most 2 048 bytes of its text). The value's
-- shape per key is the Go reader's (internal/adminauth): a unit is {"location": id} or {"location": id,
-- "department": id} (M17-08's unit, a venue and the department within it), the branch is {"location": id},
-- and the columns are {"columns": {"<column>": true|false, ...}} -- the vocabulary of column names belongs to
-- the grid that draws them (M17-16 Shifts, M17-34 Work Hours), not to this table.
--   * A unit is an id INSIDE the value, not a key to locations or departments: a preference is not history,
--     so it never stops a venue from being deleted; a deleted unit reads as "no valid preference" and the
--     reader falls back.
--   * updated_at is the DATABASE's (the DEFAULT and the BEFORE trigger below, clock_timestamp() on every
--     INSERT and UPDATE); tappa_app can neither name it nor move it. No security or retention decision reads
--     it -- CLAUDE.md §6's rule does not demand this -- but a narrower grant costs one trigger and leaves the
--     column meaning one thing: when the row was last written.
--   * The membership key is ON DELETE RESTRICT, as every key to admin_users is: memberships are never
--     deleted today (they are unlinked or disabled, the row kept), and a path that one day deletes one (a
--     business's erasure -- M16-61 / Q13) names this table among the others rather than losing it silently.
--
-- CONFIGURATION, NOT EVIDENCE: tappa_app reads every column, inserts a row by naming its tenant, member, key
-- and value, and updates the value alone (one statement, INSERT ... ON CONFLICT DO UPDATE); no DELETE. No
-- audit row is written for a preference (a picker's choice is not a change of anybody's data). The two
-- production ops roles (ADR 0048) may read it like every other table: it carries no personal data, so the
-- plan's REVOKE rule for personal-data tables does not apply (00122's reasoning).
--
-- LOCKS: CREATE TABLE's two keys take SHARE ROW EXCLUSIVE on admin_users and tenants until the commit -- the
-- writers of admin_users (a sign-in stamp) wait for this file's few milliseconds. lock_timeout comes first.

-- +goose Up
SET LOCAL lock_timeout = '1s';

-- +goose StatementBegin
DO $$
BEGIN
    IF pg_catalog.to_regclass('public.admin_preferences') IS NOT NULL
       OR pg_catalog.to_regprocedure('public.admin_preferences_stamp_updated_at()') IS NOT NULL THEN
        RAISE EXCEPTION 'migration 00128 (M17-10) creates admin_preferences and its clock trigger, and one of them is already there. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

CREATE TABLE admin_preferences (
    tenant_id     uuid        NOT NULL REFERENCES tenants (id) ON DELETE RESTRICT,
    admin_user_id uuid        NOT NULL,
    key           text        NOT NULL,
    value         jsonb       NOT NULL,
    updated_at    timestamptz NOT NULL DEFAULT clock_timestamp(),
    -- The card's UNIQUE (tenant_id, admin_user_id, key), as the primary key: tenant_id leads (RLS and §6's
    -- index), and the write's ON CONFLICT names it.
    CONSTRAINT admin_preferences_pkey PRIMARY KEY (tenant_id, admin_user_id, key),
    -- The member is the row's own tenant's.
    CONSTRAINT admin_preferences_admin_user_fk FOREIGN KEY (admin_user_id, tenant_id)
        REFERENCES admin_users (id, tenant_id) ON DELETE RESTRICT,
    -- THE CLOSED KEY SET (the card). A new key is a new migration and a new reader.
    CONSTRAINT admin_preferences_key_known CHECK (key IN ('shifts.unit', 'shifts.columns', 'workhours.unit',
                                                           'workhours.columns', 'panel.branch')),
    CONSTRAINT admin_preferences_value_is_an_object CHECK (pg_catalog.jsonb_typeof(value) = 'object'),
    -- SMALL: the text of the value, in bytes. The Go writer's largest value (32 column names of 32
    -- characters) is under it; jsonb's own storage size is not used because TOAST compression would make it
    -- a bound on the compressed bytes.
    CONSTRAINT admin_preferences_value_small CHECK (pg_catalog.octet_length(value::text) <= 2048)
);

-- --- RLS: the five (CLAUDE.md §6) -------------------------------------------------------------------
ALTER TABLE admin_preferences ENABLE ROW LEVEL SECURITY;
ALTER TABLE admin_preferences FORCE ROW LEVEL SECURITY;
CREATE POLICY admin_preferences_tenant_isolation ON admin_preferences
    USING      (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

-- --- the clock is the database's ---------------------------------------------------------------------
-- SECURITY INVOKER, owned by tappa_owner, search_path pinned, EXECUTE in the owner alone (T138's shape; a
-- trigger fires without an EXECUTE check). It reads no table; its body asserts its table and its events. A
-- BEFORE trigger's change of NEW needs no column privilege, so tappa_app writes updated_at only through it.
-- +goose StatementBegin
CREATE FUNCTION public.admin_preferences_stamp_updated_at()
    RETURNS trigger
    LANGUAGE plpgsql
    SECURITY INVOKER
    SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    IF TG_WHEN <> 'BEFORE' OR TG_LEVEL <> 'ROW' OR TG_OP NOT IN ('INSERT', 'UPDATE')
       OR TG_RELID <> 'public.admin_preferences'::pg_catalog.regclass THEN
        RAISE EXCEPTION 'admin_preferences_stamp_updated_at: bound to a table or an event it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    NEW.updated_at := pg_catalog.clock_timestamp();
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION public.admin_preferences_stamp_updated_at() FROM PUBLIC;

CREATE TRIGGER admin_preferences_stamp_updated_at
    BEFORE INSERT OR UPDATE ON admin_preferences
    FOR EACH ROW
    EXECUTE FUNCTION public.admin_preferences_stamp_updated_at();

-- --- tappa_app (ADR 0028 §1's `arwd` rule) ----------------------------------------------------------
-- Production's default ACL hands a new table to tappa_app with four verbs: this one starts from nothing.
-- tappa_app reads every column, inserts a row by naming its tenant, member, key and value (updated_at is the
-- database's), and updates the value alone. No DELETE: a preference is replaced, never removed.
REVOKE ALL ON admin_preferences FROM tappa_app;
GRANT SELECT (tenant_id, admin_user_id, key, value, updated_at) ON admin_preferences TO tappa_app;
GRANT INSERT (tenant_id, admin_user_id, key, value) ON admin_preferences TO tappa_app;
GRANT UPDATE (value) ON admin_preferences TO tappa_app;

-- --- the reach, measured -------------------------------------------------------------------------------
-- tappa_app may not delete, truncate, trigger or reference the table, write updated_at, or update anything
-- but the value; PUBLIC and the product's other roles -- the resolver, the identity definer, the holding
-- definer, the feed writer -- reach nothing (named roles, not "every role but": 00122's reason -- production's
-- two ops roles read every table by design, and this table carries no personal data).
-- +goose StatementBegin
DO $$
BEGIN
    IF pg_catalog.has_table_privilege('tappa_app', 'public.admin_preferences', 'DELETE')
       OR pg_catalog.has_table_privilege('tappa_app', 'public.admin_preferences', 'TRUNCATE')
       OR pg_catalog.has_table_privilege('tappa_app', 'public.admin_preferences', 'TRIGGER')
       OR pg_catalog.has_table_privilege('tappa_app', 'public.admin_preferences', 'UPDATE')
       OR pg_catalog.has_any_column_privilege('tappa_app', 'public.admin_preferences', 'REFERENCES')
       OR pg_catalog.has_column_privilege('tappa_app', 'public.admin_preferences', 'updated_at', 'INSERT')
       OR EXISTS (SELECT 1 FROM pg_catalog.pg_attribute a
                   WHERE a.attrelid = 'public.admin_preferences'::pg_catalog.regclass AND a.attnum > 0 AND NOT a.attisdropped
                     AND a.attname <> 'value'
                     AND pg_catalog.has_column_privilege('tappa_app', a.attrelid, a.attnum, 'UPDATE'))
       OR pg_catalog.has_function_privilege('tappa_app', 'public.admin_preferences_stamp_updated_at()', 'EXECUTE')
       OR EXISTS (SELECT 1 FROM (VALUES ('SELECT'), ('INSERT'), ('UPDATE'), ('REFERENCES')) AS v(verb)
                   WHERE pg_catalog.has_any_column_privilege('public', 'public.admin_preferences', v.verb))
       OR EXISTS (SELECT 1 FROM (VALUES ('DELETE'), ('TRUNCATE'), ('TRIGGER')) AS v(verb)
                   WHERE pg_catalog.has_table_privilege('public', 'public.admin_preferences', v.verb))
       OR EXISTS (SELECT 1 FROM pg_catalog.pg_roles AS r
                   WHERE r.rolname IN ('tappa_resolver', 'tappa_identitydefiner', 'tappa_holdingdefiner', 'tappa_feedwriter')
                     AND (pg_catalog.has_any_column_privilege(r.oid, 'public.admin_preferences'::pg_catalog.regclass, 'SELECT')
                          OR pg_catalog.has_any_column_privilege(r.oid, 'public.admin_preferences'::pg_catalog.regclass, 'INSERT')
                          OR pg_catalog.has_any_column_privilege(r.oid, 'public.admin_preferences'::pg_catalog.regclass, 'UPDATE')
                          OR pg_catalog.has_any_column_privilege(r.oid, 'public.admin_preferences'::pg_catalog.regclass, 'REFERENCES')
                          OR pg_catalog.has_table_privilege(r.oid, 'public.admin_preferences'::pg_catalog.regclass, 'DELETE')
                          OR pg_catalog.has_table_privilege(r.oid, 'public.admin_preferences'::pg_catalog.regclass, 'TRUNCATE')
                          OR pg_catalog.has_table_privilege(r.oid, 'public.admin_preferences'::pg_catalog.regclass, 'TRIGGER'))) THEN
        RAISE EXCEPTION 'migration 00128 (M17-10): tappa_app must not delete, truncate, trigger or reference admin_preferences, write its updated_at, or update anything but its value; PUBLIC, tappa_resolver, tappa_identitydefiner, tappa_holdingdefiner and tappa_feedwriter may hold no privilege on it -- also through a role membership. Fix it by hand, then migrate again. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

-- +goose Down
-- Configuration, not evidence (the plan's table: "tabloyu düşürür"): the Down drops the table and every
-- preference with it; a manager's next visit falls back to the defaults. The DROP takes ACCESS EXCLUSIVE on
-- the table and on the two tables its keys name -- taken first, in one statement, with lock_timeout.
SET LOCAL lock_timeout = '1s';

LOCK TABLE public.admin_preferences, public.admin_users, public.tenants IN ACCESS EXCLUSIVE MODE;

DROP TABLE public.admin_preferences;
DROP FUNCTION public.admin_preferences_stamp_updated_at();
