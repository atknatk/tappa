-- 00123 -- M17-05 (ADR 0052 K6, Ç6; Q78 -> (a), user decision 2026-12-10): the employee card's tables --
-- three dictionaries, the personal details, the dated pay type -- and the btree_gist extension the pay
-- type's non-overlap constraint stands on.
--
-- NORMATIVE SOURCES: docs/plan/m17-ik.md M17-05 (the card); docs/adr/0052-ik-modulu.md K6 (personal data
-- in a separate, narrow table the tap path, /v1 and the feed never name; removed from the BYPASSRLS ops
-- roles in the same migration) and its "M17-05 uygulama notu"; docs/adr/0028-dis-api-anahtar-akis-
-- webhook.md §1 (the `arwd` rule: REVOKE ALL from tappa_app, then the verbs and the columns it needs;
-- UPDATE always by column).
--
-- 🔴 THE FIRST CREATE EXTENSION IN db/migrations (the user approved it: Q78 -> (a), 2026-12-10). pgcrypto
-- and citext come from scripts/db-init/01-roles.sql, which runs only on an empty data directory: a line
-- there would never reach production, so this file creates the extension itself. Every environment runs
-- postgres:17-alpine (contrib inside) and migrates as tappa_owner, the bootstrap superuser; btree_gist is
-- also a TRUSTED extension (its control file), so a non-superuser owner of the database could create it
-- on a managed server. What it adds to the catalogue -- operators, operator classes and support functions
-- (PUBLIC EXECUTE, none SECURITY DEFINER, none a table) -- is the extension's: the privilege catalogue
-- (internal/db/privcatalog_test.go) and the backup inventories read extension members out on purpose, so
-- the one new line there is `extension btree_gist schema=public`. The plain dump carries the CREATE
-- EXTENSION before the tables and the EXCLUDE constraint after them, and the restore runs as tappa_owner.
--
-- THE TABLES.
--   positions               the business's job titles (a unique name, an active flag). employees.role --
--                           the free-text title of 00003 -- stays; nothing is migrated into this list
--                           (the card: an old title reads "not in the list" on the card).
--   company_labels          a registered company is a LABEL here, never a tenant (a unique code, a name,
--                           an active flag).
--   employment_type_labels  the business's own words for the three fixed employment types: the values
--                           are fixed (a CHECK), only the label is edited.
--   employee_personal_details  K6's fields, one row per employee. A table of its own so that the tap path,
--                           /v1 and the feed never name it, the hot employees row stays narrow, and its
--                           reach and its erasure are judged on their own (internal/domain/tenant's
--                           allow-list test). tappa_app reads, inserts and updates by column; it deletes
--                           nothing: erasure is M16-61's and Q13's (neither exists yet -- the shipping gate
--                           in the card). Nothing of the person's body and no verification-type column (§4.1).
--   employee_pay_periods    the dated pay type (hourly | daily | monthly), never an amount (Ç6). The
--                           periods of one employee never overlap: the EXCLUDE constraint below is the
--                           guarantee, in every isolation level (measured, M17-05 phase 1); the writer
--                           (internal/domain/tenant) also serialises on a namespaced per-employee advisory
--                           key so the end dates it computes are right -- a writer that forgot it meets
--                           23P01, never an overlap.
--
-- A deleted dictionary row in use is refused by the employees keys of 00124 (ON DELETE RESTRICT): a
-- position or a company label in use cannot be deleted.

-- +goose Up
SET LOCAL lock_timeout = '1s';

-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_catalog.pg_extension WHERE extname = 'btree_gist')
       OR pg_catalog.to_regclass('public.positions') IS NOT NULL
       OR pg_catalog.to_regclass('public.company_labels') IS NOT NULL
       OR pg_catalog.to_regclass('public.employment_type_labels') IS NOT NULL
       OR pg_catalog.to_regclass('public.employee_personal_details') IS NOT NULL
       OR pg_catalog.to_regclass('public.employee_pay_periods') IS NOT NULL THEN
        RAISE EXCEPTION 'migration 00123 (M17-05) creates the btree_gist extension and the five employee card tables, and one of them is already there. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

CREATE EXTENSION btree_gist WITH SCHEMA public;

-- --- the dictionaries -------------------------------------------------------------------------------
CREATE TABLE positions (
    id         uuid        NOT NULL DEFAULT gen_random_uuid(),
    tenant_id  uuid        NOT NULL REFERENCES tenants (id) ON DELETE RESTRICT,
    name       text        NOT NULL,
    is_active  boolean     NOT NULL DEFAULT true,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT positions_pkey PRIMARY KEY (id),
    -- The employees key of 00124 names the tenant too: a position is its own business's.
    CONSTRAINT positions_id_tenant_key UNIQUE (id, tenant_id),
    CONSTRAINT positions_name_shape CHECK (char_length(name) BETWEEN 1 AND 120
                                           AND name = btrim(name) AND name !~ '[[:cntrl:]]')
);
-- tenant_id leads (CLAUDE.md §6); one name per business, regardless of case.
CREATE UNIQUE INDEX positions_tenant_name_key ON positions (tenant_id, lower(name));

CREATE TABLE company_labels (
    id         uuid        NOT NULL DEFAULT gen_random_uuid(),
    tenant_id  uuid        NOT NULL REFERENCES tenants (id) ON DELETE RESTRICT,
    code       text        NOT NULL,
    name       text        NOT NULL,
    is_active  boolean     NOT NULL DEFAULT true,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT company_labels_pkey PRIMARY KEY (id),
    CONSTRAINT company_labels_id_tenant_key UNIQUE (id, tenant_id),
    CONSTRAINT company_labels_code_shape CHECK (char_length(code) BETWEEN 1 AND 32
                                                AND code = btrim(code) AND code !~ '[[:cntrl:]]'),
    CONSTRAINT company_labels_name_shape CHECK (char_length(name) BETWEEN 1 AND 120
                                                AND name = btrim(name) AND name !~ '[[:cntrl:]]')
);
CREATE UNIQUE INDEX company_labels_tenant_code_key ON company_labels (tenant_id, lower(code));

CREATE TABLE employment_type_labels (
    tenant_id       uuid NOT NULL REFERENCES tenants (id) ON DELETE RESTRICT,
    employment_type text NOT NULL,
    label           text NOT NULL,
    CONSTRAINT employment_type_labels_pkey PRIMARY KEY (tenant_id, employment_type),
    CONSTRAINT employment_type_labels_type_known CHECK (employment_type IN ('full_time', 'part_time', 'probation')),
    CONSTRAINT employment_type_labels_label_shape CHECK (char_length(label) BETWEEN 1 AND 60
                                                         AND label = btrim(label) AND label !~ '[[:cntrl:]]')
);

-- --- the personal details (K6) ----------------------------------------------------------------------
-- Every field is optional but the greeting flag. The shapes bound what a field can hold; the values are
-- never logged, never in an error message and never in an audit row's detail (only the field's NAME --
-- internal/domain/tenant).
CREATE TABLE employee_personal_details (
    employee_id       uuid    NOT NULL,
    tenant_id         uuid    NOT NULL REFERENCES tenants (id) ON DELETE RESTRICT,
    nickname          text,
    gender            text,
    birth_date        date,
    nationality       text,
    id_card_number    text,
    passport_number   text,
    address           text,
    phone_primary     text,
    phone_secondary   text,
    greeting_language text,
    greetings_enabled boolean NOT NULL DEFAULT true,
    CONSTRAINT employee_personal_details_pkey PRIMARY KEY (employee_id),
    CONSTRAINT employee_personal_details_employee_fk FOREIGN KEY (employee_id, tenant_id)
        REFERENCES employees (id, tenant_id) ON DELETE RESTRICT,
    CONSTRAINT employee_personal_details_nickname_shape CHECK (char_length(nickname) BETWEEN 1 AND 120
                                                              AND nickname = btrim(nickname) AND nickname !~ '[[:cntrl:]]'),
    CONSTRAINT employee_personal_details_gender_known CHECK (gender IN ('male', 'female', 'other')),
    CONSTRAINT employee_personal_details_birth_date_sane CHECK (birth_date >= DATE '1900-01-01'),
    -- ISO 3166-1 alpha-3, upper case (the card).
    CONSTRAINT employee_personal_details_nationality_shape CHECK (nationality ~ '^[A-Z]{3}$'),
    CONSTRAINT employee_personal_details_id_card_shape CHECK (char_length(id_card_number) BETWEEN 1 AND 64
                                                             AND id_card_number = btrim(id_card_number)
                                                             AND id_card_number !~ '[[:cntrl:]]'),
    CONSTRAINT employee_personal_details_passport_shape CHECK (char_length(passport_number) BETWEEN 1 AND 64
                                                              AND passport_number = btrim(passport_number)
                                                              AND passport_number !~ '[[:cntrl:]]'),
    CONSTRAINT employee_personal_details_address_shape CHECK (char_length(address) BETWEEN 1 AND 500
                                                             AND address = btrim(address) AND address !~ '[[:cntrl:]]'),
    CONSTRAINT employee_personal_details_phone_primary_shape CHECK (phone_primary ~ '^[0-9+() ./-]{3,32}$'),
    CONSTRAINT employee_personal_details_phone_secondary_shape CHECK (phone_secondary ~ '^[0-9+() ./-]{3,32}$'),
    -- ISO 639 (two or three lower-case letters).
    CONSTRAINT employee_personal_details_greeting_language_shape CHECK (greeting_language ~ '^[a-z]{2,3}$')
);
CREATE INDEX employee_personal_details_tenant_idx ON employee_personal_details (tenant_id, employee_id);

-- --- the dated pay type -----------------------------------------------------------------------------
-- [start_date, end_date] are calendar days in the business's time zone, both ends inclusive (end_date
-- NULL: open-ended). The write rule is internal/domain/tenant's (one transaction): a write on an
-- existing start updates that period's type in place; otherwise every period covering the new start is
-- closed the day before it, and the new period runs to the day before the next period's start (or stays
-- open). The CHECK below makes "end before start" unwritable whatever the writer does.
CREATE TABLE employee_pay_periods (
    id          uuid        NOT NULL DEFAULT gen_random_uuid(),
    tenant_id   uuid        NOT NULL REFERENCES tenants (id) ON DELETE RESTRICT,
    employee_id uuid        NOT NULL,
    pay_type    text        NOT NULL,
    start_date  date        NOT NULL,
    end_date    date,
    created_at  timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT employee_pay_periods_pkey PRIMARY KEY (id),
    CONSTRAINT employee_pay_periods_employee_fk FOREIGN KEY (employee_id, tenant_id)
        REFERENCES employees (id, tenant_id) ON DELETE RESTRICT,
    CONSTRAINT employee_pay_periods_type_known CHECK (pay_type IN ('hourly', 'daily', 'monthly')),
    CONSTRAINT employee_pay_periods_end_after_start CHECK (end_date IS NULL OR end_date >= start_date),
    -- tenant_id leads (CLAUDE.md §6) and serves the reader's (tenant, employee, start) order; one period
    -- per start is the "update in place" rule's key.
    CONSTRAINT employee_pay_periods_one_per_start UNIQUE (tenant_id, employee_id, start_date),
    -- The guarantee: no two periods of one employee share a day. daterange(start, end, '[]') is
    -- canonicalised to [start, end + 1), so "the next period starts the day after" is adjacent, not an
    -- overlap; a NULL end is unbounded. Under FORCE RLS a violation's DETAIL names no value.
    CONSTRAINT employee_pay_periods_no_overlap EXCLUDE USING gist (
        tenant_id WITH =, employee_id WITH =, daterange(start_date, end_date, '[]') WITH &&)
);

-- --- RLS: the five (CLAUDE.md §6) -------------------------------------------------------------------
ALTER TABLE positions ENABLE ROW LEVEL SECURITY;
ALTER TABLE positions FORCE ROW LEVEL SECURITY;
CREATE POLICY positions_tenant_isolation ON positions
    USING      (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

ALTER TABLE company_labels ENABLE ROW LEVEL SECURITY;
ALTER TABLE company_labels FORCE ROW LEVEL SECURITY;
CREATE POLICY company_labels_tenant_isolation ON company_labels
    USING      (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

ALTER TABLE employment_type_labels ENABLE ROW LEVEL SECURITY;
ALTER TABLE employment_type_labels FORCE ROW LEVEL SECURITY;
CREATE POLICY employment_type_labels_tenant_isolation ON employment_type_labels
    USING      (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

ALTER TABLE employee_personal_details ENABLE ROW LEVEL SECURITY;
ALTER TABLE employee_personal_details FORCE ROW LEVEL SECURITY;
CREATE POLICY employee_personal_details_tenant_isolation ON employee_personal_details
    USING      (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

ALTER TABLE employee_pay_periods ENABLE ROW LEVEL SECURITY;
ALTER TABLE employee_pay_periods FORCE ROW LEVEL SECURITY;
CREATE POLICY employee_pay_periods_tenant_isolation ON employee_pay_periods
    USING      (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

-- --- tappa_app (ADR 0028 §1's `arwd` rule) --------------------------------------------------------
-- Production's default ACL hands every new table to tappa_app with four verbs: each table starts from
-- nothing and gets the verbs and the columns its writer needs. id and created_at are the database's.
REVOKE ALL ON positions FROM tappa_app;
GRANT SELECT (id, tenant_id, name, is_active, created_at) ON positions TO tappa_app;
GRANT INSERT (tenant_id, name, is_active) ON positions TO tappa_app;
GRANT UPDATE (name, is_active) ON positions TO tappa_app;
GRANT DELETE ON positions TO tappa_app;

REVOKE ALL ON company_labels FROM tappa_app;
GRANT SELECT (id, tenant_id, code, name, is_active, created_at) ON company_labels TO tappa_app;
GRANT INSERT (tenant_id, code, name, is_active) ON company_labels TO tappa_app;
GRANT UPDATE (code, name, is_active) ON company_labels TO tappa_app;
GRANT DELETE ON company_labels TO tappa_app;

-- The values are fixed: a label is added and edited, never re-typed or deleted.
REVOKE ALL ON employment_type_labels FROM tappa_app;
GRANT SELECT (tenant_id, employment_type, label) ON employment_type_labels TO tappa_app;
GRANT INSERT (tenant_id, employment_type, label) ON employment_type_labels TO tappa_app;
GRANT UPDATE (label) ON employment_type_labels TO tappa_app;

-- SELECT, INSERT and a column-listed UPDATE (the card); no DELETE -- clearing a field is an UPDATE to
-- NULL, erasing a person is M16-61's / Q13's.
REVOKE ALL ON employee_personal_details FROM tappa_app;
GRANT SELECT (employee_id, tenant_id, nickname, gender, birth_date, nationality, id_card_number, passport_number,
              address, phone_primary, phone_secondary, greeting_language, greetings_enabled)
    ON employee_personal_details TO tappa_app;
GRANT INSERT (employee_id, tenant_id, nickname, gender, birth_date, nationality, id_card_number, passport_number,
              address, phone_primary, phone_secondary, greeting_language, greetings_enabled)
    ON employee_personal_details TO tappa_app;
GRANT UPDATE (nickname, gender, birth_date, nationality, id_card_number, passport_number,
              address, phone_primary, phone_secondary, greeting_language, greetings_enabled)
    ON employee_personal_details TO tappa_app;

-- A period is inserted, its type changed in place and its end closed; its start and its employee never
-- move, and no period is deleted.
REVOKE ALL ON employee_pay_periods FROM tappa_app;
GRANT SELECT (id, tenant_id, employee_id, pay_type, start_date, end_date, created_at) ON employee_pay_periods TO tappa_app;
GRANT INSERT (tenant_id, employee_id, pay_type, start_date, end_date) ON employee_pay_periods TO tappa_app;
GRANT UPDATE (pay_type, end_date) ON employee_pay_periods TO tappa_app;

-- --- the BYPASSRLS human ops roles (ADR 0051 §2's DO block, per role) -------------------------------
-- Production carries ADR 0048's tappa_readonly and tappa_readwrite: BYPASSRLS, and a default ACL that
-- hands them every new table the moment it is created (ADR 0051 §1 item 15). The personal details are
-- taken back from each of them, every privilege, each role tested on its own -- a cluster without the
-- role (development, CI) skips its half. scoped-access.sql (ADR 0048, an operator's gate, not on this
-- branch) carries a permanent exception so a re-run does not hand the table back.
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_catalog.pg_roles WHERE rolname = 'tappa_readonly') THEN
        REVOKE ALL ON public.employee_personal_details FROM tappa_readonly;
    END IF;
    IF EXISTS (SELECT 1 FROM pg_catalog.pg_roles WHERE rolname = 'tappa_readwrite') THEN
        REVOKE ALL ON public.employee_personal_details FROM tappa_readwrite;
    END IF;
END
$$;
-- +goose StatementEnd

-- The reach, measured rather than assumed (00122's shape): tappa_app writes no id, created_at or start
-- of a period, deletes no personal row, period or employment label, truncates nothing; PUBLIC and the
-- product's other roles -- the resolver, the identity definer, the holding definer, the feed writer --
-- reach none of the five tables, through no membership; and the two ops roles, where they exist, reach
-- no personal row. Named roles, not "every role but" (a cluster without one skips it).
-- +goose StatementBegin
DO $$
DECLARE
    v_tables text[] := ARRAY['public.positions', 'public.company_labels', 'public.employment_type_labels',
                             'public.employee_personal_details', 'public.employee_pay_periods'];
BEGIN
    IF pg_catalog.has_table_privilege('tappa_app', 'public.employee_personal_details', 'DELETE')
       OR pg_catalog.has_table_privilege('tappa_app', 'public.employee_pay_periods', 'DELETE')
       OR pg_catalog.has_table_privilege('tappa_app', 'public.employment_type_labels', 'DELETE')
       OR EXISTS (SELECT 1 FROM unnest(v_tables) AS t(rel)
                   WHERE pg_catalog.has_table_privilege('tappa_app', t.rel, 'TRUNCATE')
                      OR pg_catalog.has_table_privilege('tappa_app', t.rel, 'TRIGGER')
                      OR pg_catalog.has_table_privilege('tappa_app', t.rel, 'REFERENCES'))
       OR pg_catalog.has_column_privilege('tappa_app', 'public.employee_pay_periods', 'start_date', 'UPDATE')
       OR pg_catalog.has_column_privilege('tappa_app', 'public.employee_pay_periods', 'employee_id', 'UPDATE')
       OR pg_catalog.has_column_privilege('tappa_app', 'public.employee_pay_periods', 'id', 'INSERT')
       OR pg_catalog.has_column_privilege('tappa_app', 'public.employee_pay_periods', 'created_at', 'INSERT')
       OR pg_catalog.has_column_privilege('tappa_app', 'public.employee_personal_details', 'employee_id', 'UPDATE')
       OR pg_catalog.has_column_privilege('tappa_app', 'public.employee_personal_details', 'tenant_id', 'UPDATE')
       OR pg_catalog.has_column_privilege('tappa_app', 'public.employment_type_labels', 'employment_type', 'UPDATE')
       OR EXISTS (SELECT 1 FROM unnest(v_tables) AS t(rel),
                                (VALUES ('SELECT'), ('INSERT'), ('UPDATE'), ('REFERENCES')) AS v(verb)
                   WHERE pg_catalog.has_any_column_privilege('public', t.rel, v.verb))
       OR EXISTS (SELECT 1 FROM unnest(v_tables) AS t(rel), (VALUES ('DELETE'), ('TRUNCATE'), ('TRIGGER')) AS v(verb)
                   WHERE pg_catalog.has_table_privilege('public', t.rel, v.verb))
       OR EXISTS (SELECT 1 FROM pg_catalog.pg_roles r, unnest(v_tables) AS t(rel)
                   WHERE r.rolname IN ('tappa_resolver', 'tappa_identitydefiner', 'tappa_holdingdefiner', 'tappa_feedwriter')
                     AND (pg_catalog.has_any_column_privilege(r.oid, t.rel::pg_catalog.regclass, 'SELECT')
                          OR pg_catalog.has_any_column_privilege(r.oid, t.rel::pg_catalog.regclass, 'INSERT')
                          OR pg_catalog.has_any_column_privilege(r.oid, t.rel::pg_catalog.regclass, 'UPDATE')
                          OR pg_catalog.has_any_column_privilege(r.oid, t.rel::pg_catalog.regclass, 'REFERENCES')
                          OR pg_catalog.has_table_privilege(r.oid, t.rel::pg_catalog.regclass, 'DELETE')
                          OR pg_catalog.has_table_privilege(r.oid, t.rel::pg_catalog.regclass, 'TRUNCATE')
                          OR pg_catalog.has_table_privilege(r.oid, t.rel::pg_catalog.regclass, 'TRIGGER')))
       OR EXISTS (SELECT 1 FROM pg_catalog.pg_roles r, (VALUES ('SELECT'), ('INSERT'), ('UPDATE'), ('REFERENCES')) AS v(verb)
                   WHERE r.rolname IN ('tappa_readonly', 'tappa_readwrite')
                     AND pg_catalog.has_any_column_privilege(r.oid, 'public.employee_personal_details'::pg_catalog.regclass, v.verb))
       OR EXISTS (SELECT 1 FROM pg_catalog.pg_roles r, (VALUES ('DELETE'), ('TRUNCATE'), ('TRIGGER')) AS v(verb)
                   WHERE r.rolname IN ('tappa_readonly', 'tappa_readwrite')
                     AND pg_catalog.has_table_privilege(r.oid, 'public.employee_personal_details'::pg_catalog.regclass, v.verb)) THEN
        RAISE EXCEPTION 'migration 00123 (M17-05): tappa_app must not delete a personal row, a pay period or an employment label, move a period''s start or employee, write an id or a created_at, or truncate, trigger or reference any of the five tables; PUBLIC, tappa_resolver, tappa_identitydefiner, tappa_holdingdefiner and tappa_feedwriter may hold no privilege on them; tappa_readonly and tappa_readwrite none on employee_personal_details -- also through a role membership. Fix it by hand, then migrate again. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

-- +goose Down
-- 🔴 A DOWN OVER A ROW REFUSES (the card: "dolu değer ya da satır varsa reddeder"). Each table is locked
-- before it is looked at, in one statement, children first; the parents its keys name (employees,
-- tenants) too, since the DROPs take their key triggers away. 00124's Down (the employees columns that
-- key the two dictionaries) runs before this one.
SET LOCAL lock_timeout = '1s';

LOCK TABLE public.employee_pay_periods, public.employee_personal_details, public.employment_type_labels,
           public.company_labels, public.positions, public.employees, public.tenants IN ACCESS EXCLUSIVE MODE;

-- Only a role that sees every row may judge "no row" (00082's guard): the five tables are FORCE RLS.
-- +goose StatementBegin
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_roles
                    WHERE rolname = current_user AND (rolsuper OR rolbypassrls)) THEN
        RAISE EXCEPTION 'migration 00123 Down: the running role is neither superuser nor BYPASSRLS; under FORCE ROW LEVEL SECURITY it would see no row of the employee card tables and drop them unseen. Run the migrations as tappa_owner. Nothing was changed.'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
    IF EXISTS (SELECT 1 FROM public.employee_pay_periods)
       OR EXISTS (SELECT 1 FROM public.employee_personal_details)
       OR EXISTS (SELECT 1 FROM public.employment_type_labels)
       OR EXISTS (SELECT 1 FROM public.company_labels)
       OR EXISTS (SELECT 1 FROM public.positions) THEN
        RAISE EXCEPTION 'migration 00123 Down: an employee card table holds a row (a pay period, personal details, a label or a position); dropping it would lose them. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

DROP TABLE public.employee_pay_periods;
DROP TABLE public.employee_personal_details;
DROP TABLE public.employment_type_labels;
DROP TABLE public.company_labels;
DROP TABLE public.positions;
-- After the table whose constraint used it.
DROP EXTENSION btree_gist;
