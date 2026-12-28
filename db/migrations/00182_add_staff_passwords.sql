-- 00182 -- M16-51 (ADR 0051 §2.2, §2.3, §2.8; Q56 (b), Q59 (b)): an employee's app password, the
-- e-mailed link that sets it, and the two resolvers the link request (M16-51) and the password sign-in
-- (M16-52) read.
--
-- WRITTEN 2026-11-28 AS 00118 on the M16 branch (never on main, never applied in production); Q13-S2 (2026-12-26) renumbered it,
-- 00119 and 00120 to 00182-00184 in the same order. Checked against 00122-00180: none grants tappa_resolver
-- anything on employees, tenants or employee_invites, and none names the three new columns.
--
-- NORMATIVE SOURCES: docs/adr/0051-magaza-uyumu-parolayla-giris.md §2.2 (the credential: per employee
-- row, bound to the address it was set for), §2.3 (the link: one flow for the first password and a reset;
-- the resolver's filters and order), §2.4.2 (the sign-in candidates: the same filters and order plus the
-- password row), §2.8 (the owner's switch: existing businesses off, new ones on -- signup.Provision writes
-- it in the registration's own transaction); docs/plan/m16-mobil.md M16-51 (this file's exact grants and
-- its Down); CLAUDE.md §4.5, §4.7, §6; ADR 0028 §1 (the `arwd` rule: REVOKE ALL from tappa_app, then the
-- verbs and the columns it needs; UPDATE always by column).
--
-- WHAT IS NEW:
--   employee_passwords       one row per employee row: the bcrypt digest, the address it was set for
--                            (set_email) and when. THE PASSWORD WORKS ONLY WHILE set_email IS THE
--                            EMPLOYEE'S CURRENT ADDRESS -- whichever path changes employees.email (the
--                            panel, /v1, an import), the password stops working, because the sign-in
--                            resolver joins on `p.set_email = e.email` (ADR 0051 §2.2, [B2-H2]).
--   employee_password_links  the e-mailed link: a token's HMAC (never the token), the address it went
--                            to (link_email -- spending it requires that this is still the employee's
--                            address), an expiry of at most one hour, used_at / revoked_at. ONE LIVE LINK
--                            PER PERSON: the partial UNIQUE below. An expired link that nobody revoked
--                            would still hold that index, so minting first revokes the person's expired
--                            live links in the same transaction (db/queries/staffpasswords.sql, [A3-N22]).
--   employees.app_signin_revoked_at   set by the employee's own deletion request (M16-52): no link and no
--                            password sign-in while it is set. NULL, NO DEFAULT -- a catalogue-only change.
--   employee_invites.origin  'employer' (every invitation so far, the DEFAULT) or 'password' (M16-52's
--                            invitation a password sign-in issues). The CHECK is NOT VALID here and
--                            validated in 00183 (employee_invites is written by every invitation).
--   tenants.staff_password_signin     the owner's switch (Q56 (b)): false for every existing business;
--                            a new business is switched on by signup.Provision, in the same transaction.
--   resolve_staff_password_targets / resolve_staff_signin_candidates   tappa_resolver's, below.
--
-- 🔴 THE TWO TABLES HOLD SECRETS' DIGESTS, SO NO BYPASSRLS READER GETS THEM (ADR 0051 §2.2, [B3-N11]).
-- ADR 0048's scoped-access.sql gives tappa_readonly and tappa_readwrite SELECT on every new table through
-- ALTER DEFAULT PRIVILEGES -- the moment the table is created. Those roles exist on the production cluster
-- only (scripts/db-init/01-roles.sql does not create them), so a DO block, after the CREATE TABLEs, takes
-- ALL privileges on the two tables from each of them that exists, and does nothing in development. The
-- permanent exception in scoped-access.sql (so a re-run does not hand them back) is a gate of its own.
--
-- THE RESOLVERS (ADR 0002 md. 7). A link request and a sign-in carry only an address, so the tenant is
-- the RESULT: both run without a tenant context, owned by tappa_resolver (NOLOGIN, BYPASSRLS, column
-- grants only), EXECUTE to tappa_app alone. Every filter is applied BEFORE the LIMIT -- the business in
-- the list (or every business, `*`), not suspended, the owner's switch on, the person's app sign-in not
-- revoked, the person active OR invited with a live invitation of the EMPLOYER (Q59 (b)), and the address
-- not an active panel administrator's in that business -- and the order is the oldest business, then the
-- oldest row, then the id. That order is what keeps an attacker's freshly registered businesses, each
-- holding the victim's address on an ACTIVE row, from pushing the victim's real (older) workplace out of
-- the window of three ([B2-H2], [A2-A10]; the first proposal's "active first" key let exactly that
-- happen). The candidates resolver also joins the password row on its address, inside the LIMIT, so a row
-- without a password -- every row an attacker can create -- takes no place in the sign-in's window.
-- tappa_resolver is given only the new columns those bodies read (the card's full list):
--   employees (id, tenant_id, email, status, created_at, app_signin_revoked_at) -- none of employees today;
--   employee_passwords (tenant_id, employee_id, digest, set_email);
--   tenants (suspended_at, staff_password_signin, created_at) -- beside its id, api_enabled_at, api_code;
--   employee_invites (origin) -- beside the seven 00009 / 00012 give it.
-- admin_users (tenant_id, email, status) it reads since 00011. Nothing of employee_password_links: the link
-- page reaches its row from the tenant its token names, under RLS (no resolver).
--
-- 🔴 lock_timeout 1 s, the FIRST statement of the Up and of the Down (00054's rule). tenants, employees and
-- employee_invites are written by every panel and API path and read by every tap; the three are taken in
-- ONE statement before anything is changed, parent first, so the file either holds every lock it needs or
-- gives up with 55P03 having changed nothing.

-- +goose Up
SET LOCAL lock_timeout = '1s';

LOCK TABLE public.tenants, public.employees, public.employee_invites IN ACCESS EXCLUSIVE MODE;

-- +goose StatementBegin
DO $$
BEGIN
    IF pg_catalog.to_regclass('public.employee_passwords') IS NOT NULL
       OR pg_catalog.to_regclass('public.employee_password_links') IS NOT NULL
       OR EXISTS (SELECT 1 FROM pg_catalog.pg_proc p
                   WHERE p.proname IN ('resolve_staff_password_targets', 'resolve_staff_signin_candidates'))
       OR EXISTS (SELECT 1 FROM pg_catalog.pg_attribute a
                   WHERE NOT a.attisdropped AND a.attnum > 0
                     AND ((a.attrelid = 'public.employees'::pg_catalog.regclass AND a.attname = 'app_signin_revoked_at')
                       OR (a.attrelid = 'public.employee_invites'::pg_catalog.regclass AND a.attname = 'origin')
                       OR (a.attrelid = 'public.tenants'::pg_catalog.regclass AND a.attname = 'staff_password_signin'))) THEN
        RAISE EXCEPTION 'migration 00182 (M16-51) creates the staff password tables, their resolvers and three columns, and one of them is already there. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_roles
                    WHERE rolname = 'tappa_resolver' AND rolbypassrls AND NOT rolsuper AND NOT rolcanlogin) THEN
        RAISE EXCEPTION 'migration 00182 (M16-51): role tappa_resolver must exist, NOLOGIN, NOSUPERUSER and BYPASSRLS (scripts/db-init/01-roles.sql). Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    -- A column grant cannot narrow a wider privilege some other hand gave (00024 measured it), and the
    -- Down revokes exactly the columns this file grants -- so none of them may be held already.
    IF pg_catalog.has_table_privilege('tappa_resolver', 'public.employees', 'SELECT')
       OR pg_catalog.has_table_privilege('tappa_resolver', 'public.tenants', 'SELECT')
       OR pg_catalog.has_table_privilege('tappa_resolver', 'public.employee_invites', 'SELECT')
       OR EXISTS (SELECT 1 FROM pg_catalog.pg_attribute a
                   WHERE a.attrelid = 'public.employees'::pg_catalog.regclass AND a.attnum > 0 AND NOT a.attisdropped
                     AND pg_catalog.has_column_privilege('tappa_resolver', a.attrelid, a.attnum, 'SELECT'))
       OR pg_catalog.has_column_privilege('tappa_resolver', 'public.tenants', 'suspended_at', 'SELECT')
       OR pg_catalog.has_column_privilege('tappa_resolver', 'public.tenants', 'created_at', 'SELECT') THEN
        RAISE EXCEPTION 'migration 00182 (M16-51) gives tappa_resolver named columns of employees and tenants, and it already reads one of them (or the whole table). A column grant cannot narrow that, and this file''s Down would take back a grant it did not give. Revoke it by hand, then migrate again. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

-- --- the three columns --------------------------------------------------------------------------------
-- employees and employee_invites hand tappa_app table-level privileges (00003: SELECT, INSERT, UPDATE;
-- 00009: SELECT, INSERT), which the new columns fall under: M16-52's deletion request writes
-- app_signin_revoked_at, its invitation names origin. tenants hands tappa_app UPDATE column by column
-- (00024, 00064, 00116, 00117): staff_password_signin joins the list -- the owner's switch and
-- signup.Provision. No INSERT on tenants: a new business is switched on by an UPDATE in its own
-- registration's transaction.
ALTER TABLE employees
    ADD COLUMN app_signin_revoked_at timestamptz;

ALTER TABLE employee_invites
    ADD COLUMN origin text NOT NULL DEFAULT 'employer',
    ADD CONSTRAINT employee_invites_origin_known CHECK (origin IN ('employer', 'password')) NOT VALID;

ALTER TABLE tenants
    ADD COLUMN staff_password_signin boolean NOT NULL DEFAULT false;

GRANT UPDATE (staff_password_signin) ON tenants TO tappa_app;

-- --- employee_passwords ---------------------------------------------------------------------------------
CREATE TABLE employee_passwords (
    tenant_id   uuid        NOT NULL REFERENCES tenants (id) ON DELETE RESTRICT,
    employee_id uuid        NOT NULL,
    digest      text        NOT NULL,
    set_email   citext      NOT NULL,
    set_at      timestamptz NOT NULL DEFAULT now(),
    -- tenant_id leads (CLAUDE.md §6): RLS, and one password per employee row.
    CONSTRAINT employee_passwords_pkey PRIMARY KEY (tenant_id, employee_id),
    -- The password's person is its own tenant's.
    CONSTRAINT employee_passwords_employee_fk FOREIGN KEY (employee_id, tenant_id)
        REFERENCES employees (id, tenant_id) ON DELETE RESTRICT,
    -- A bcrypt digest and nothing else (00018's shape): the application hashes, never the database.
    CONSTRAINT employee_passwords_digest_shape CHECK (digest ~ '^\$2[aby]\$(0[4-9]|1[0-4])\$[./A-Za-z0-9]{53}$'),
    CONSTRAINT employee_passwords_set_email_shape CHECK (btrim(set_email::text) <> '' AND char_length(set_email::text) <= 254)
);

ALTER TABLE employee_passwords ENABLE ROW LEVEL SECURITY;
ALTER TABLE employee_passwords FORCE ROW LEVEL SECURITY;
CREATE POLICY employee_passwords_tenant_isolation ON employee_passwords
    USING      (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

-- --- employee_password_links ----------------------------------------------------------------------------
CREATE TABLE employee_password_links (
    id          uuid        NOT NULL DEFAULT gen_random_uuid(),
    tenant_id   uuid        NOT NULL REFERENCES tenants (id) ON DELETE RESTRICT,
    employee_id uuid        NOT NULL,
    token_hash  text        NOT NULL,
    link_email  citext      NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    expires_at  timestamptz NOT NULL,
    used_at     timestamptz,
    revoked_at  timestamptz,
    CONSTRAINT employee_password_links_pkey PRIMARY KEY (id),
    CONSTRAINT employee_password_links_employee_fk FOREIGN KEY (employee_id, tenant_id)
        REFERENCES employees (id, tenant_id) ON DELETE RESTRICT,
    -- GLOBAL: a digest names at most one link.
    CONSTRAINT employee_password_links_token_hash_key UNIQUE (token_hash),
    CONSTRAINT employee_password_links_token_hash_shape CHECK (token_hash ~ '^[0-9a-f]{64}$'),
    CONSTRAINT employee_password_links_link_email_shape CHECK (btrim(link_email::text) <> '' AND char_length(link_email::text) <= 254),
    -- At most one hour, by the DATABASE clock: created_at is not writable by tappa_app.
    CONSTRAINT employee_password_links_lifetime CHECK (expires_at > created_at AND expires_at <= created_at + interval '1 hour'),
    -- A link is spent or revoked, never both; spent only while it lived.
    CONSTRAINT employee_password_links_used_or_revoked CHECK (used_at IS NULL OR revoked_at IS NULL),
    CONSTRAINT employee_password_links_used_while_live CHECK (used_at IS NULL OR (used_at >= created_at AND used_at < expires_at)),
    CONSTRAINT employee_password_links_revoked_after_created CHECK (revoked_at IS NULL OR revoked_at >= created_at)
);

-- tenant_id leads (CLAUDE.md §6): RLS, and the business's link budget (10 an hour, 30 a day).
CREATE INDEX employee_password_links_tenant_idx ON employee_password_links (tenant_id, created_at);
-- The person's link budget (1 an hour, 3 a day) and their live link.
CREATE INDEX employee_password_links_employee_idx ON employee_password_links (tenant_id, employee_id, created_at);
-- ONE LIVE LINK PER PERSON. An expired one still holds it until the next mint revokes it ([A3-N22]).
CREATE UNIQUE INDEX employee_password_links_one_live_key ON employee_password_links (tenant_id, employee_id)
    WHERE used_at IS NULL AND revoked_at IS NULL;

ALTER TABLE employee_password_links ENABLE ROW LEVEL SECURITY;
ALTER TABLE employee_password_links FORCE ROW LEVEL SECURITY;
CREATE POLICY employee_password_links_tenant_isolation ON employee_password_links
    USING      (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

-- --- tappa_app (ADR 0028 §1's `arwd` rule) ----------------------------------------------------------------
-- employee_passwords: reads everything but the digest (only the sign-in resolver compares it, as
-- tappa_resolver); inserts a row by naming its tenant, employee, digest and address (set_at is the
-- database's); updates the digest, the address and the instant together (a new password); deletes a row
-- (M16-52: the employee's deletion request takes the password away). RLS bounds all four.
REVOKE ALL ON employee_passwords FROM tappa_app;
GRANT SELECT (tenant_id, employee_id, set_email, set_at) ON employee_passwords TO tappa_app;
GRANT INSERT (tenant_id, employee_id, digest, set_email) ON employee_passwords TO tappa_app;
GRANT UPDATE (digest, set_email, set_at) ON employee_passwords TO tappa_app;
GRANT DELETE ON employee_passwords TO tappa_app;

-- employee_password_links: reads every column (token_hash because the page's WHERE names it -- no query
-- returns it); inserts a link by naming its tenant, employee, digest, address and expiry (id and
-- created_at are the database's -- the lifetime CHECK is bounded by its clock); stamps used_at and
-- revoked_at alone; deletes a link (M16-52: the deletion request).
REVOKE ALL ON employee_password_links FROM tappa_app;
GRANT SELECT (id, tenant_id, employee_id, token_hash, link_email, created_at, expires_at, used_at, revoked_at)
    ON employee_password_links TO tappa_app;
GRANT INSERT (tenant_id, employee_id, token_hash, link_email, expires_at) ON employee_password_links TO tappa_app;
GRANT UPDATE (used_at, revoked_at) ON employee_password_links TO tappa_app;
GRANT DELETE ON employee_password_links TO tappa_app;

-- --- the BYPASSRLS readers of ADR 0048 ([B3-N11], [B4-D3]) ------------------------------------------------
-- Each role on its own: either may exist without the other. ALL privileges, read and write --
-- scoped-access.sql copies tappa_app's writes to tappa_readwrite too.
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_catalog.pg_roles WHERE rolname = 'tappa_readonly') THEN
        REVOKE ALL ON public.employee_passwords, public.employee_password_links FROM tappa_readonly;
    END IF;
    IF EXISTS (SELECT 1 FROM pg_catalog.pg_roles WHERE rolname = 'tappa_readwrite') THEN
        REVOKE ALL ON public.employee_passwords, public.employee_password_links FROM tappa_readwrite;
    END IF;
END
$$;
-- +goose StatementEnd

-- --- tappa_resolver: the new columns its two bodies read, and nothing else --------------------------------
GRANT SELECT (id, tenant_id, email, status, created_at, app_signin_revoked_at) ON employees TO tappa_resolver;
GRANT SELECT (tenant_id, employee_id, digest, set_email) ON employee_passwords TO tappa_resolver;
GRANT SELECT (suspended_at, staff_password_signin, created_at) ON tenants TO tappa_resolver;
GRANT SELECT (origin) ON employee_invites TO tappa_resolver;

-- The link request's targets (ADR 0051 §2.3.3): at most three rows, oldest business first. The citext
-- comparisons name public's operator: with search_path pinned to pg_catalog a bare `=` would resolve to
-- text's, which is case-SENSITIVE (00011's lesson).
-- +goose StatementBegin
CREATE FUNCTION public.resolve_staff_password_targets(p_email citext, p_tenants uuid[], p_all boolean)
    RETURNS TABLE (
        tenant_id   uuid,
        employee_id uuid
    )
    LANGUAGE sql
    STABLE
    SECURITY DEFINER
    SET search_path = pg_catalog, pg_temp
AS $$
    SELECT e.tenant_id, e.id
      FROM public.employees AS e
      JOIN public.tenants AS t
        ON t.id = e.tenant_id
     WHERE e.email OPERATOR(public.=) p_email
       AND (coalesce(p_all, false) OR e.tenant_id = ANY (p_tenants))
       AND t.suspended_at IS NULL
       AND t.staff_password_signin
       AND e.app_signin_revoked_at IS NULL
       AND (e.status = 'active'
            OR (e.status = 'invited'
                AND EXISTS (SELECT 1
                              FROM public.employee_invites AS i
                             WHERE i.tenant_id = e.tenant_id
                               AND i.employee_id = e.id
                               AND i.origin = 'employer'
                               AND i.used_at IS NULL
                               AND i.cancelled_at IS NULL
                               AND i.expires_at > pg_catalog.now())))
       AND NOT EXISTS (SELECT 1
                         FROM public.admin_users AS a
                        WHERE a.tenant_id = e.tenant_id
                          AND a.email OPERATOR(public.=) e.email
                          AND a.status = 'active')
     ORDER BY t.created_at, e.created_at, e.id
     LIMIT 3;
$$;
-- +goose StatementEnd
ALTER FUNCTION public.resolve_staff_password_targets(citext, uuid[], boolean) OWNER TO tappa_resolver;
REVOKE ALL ON FUNCTION public.resolve_staff_password_targets(citext, uuid[], boolean) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION public.resolve_staff_password_targets(citext, uuid[], boolean) TO tappa_app;

-- The sign-in's candidates (ADR 0051 §2.4.2, M16-52): the same filters and order, and the password row
-- joined on its address, all inside the LIMIT.
-- +goose StatementBegin
CREATE FUNCTION public.resolve_staff_signin_candidates(p_email citext, p_tenants uuid[], p_all boolean)
    RETURNS TABLE (
        tenant_id   uuid,
        employee_id uuid,
        digest      text
    )
    LANGUAGE sql
    STABLE
    SECURITY DEFINER
    SET search_path = pg_catalog, pg_temp
AS $$
    SELECT e.tenant_id, e.id, p.digest
      FROM public.employees AS e
      JOIN public.tenants AS t
        ON t.id = e.tenant_id
      JOIN public.employee_passwords AS p
        ON p.tenant_id = e.tenant_id
       AND p.employee_id = e.id
       AND p.set_email OPERATOR(public.=) e.email
     WHERE e.email OPERATOR(public.=) p_email
       AND (coalesce(p_all, false) OR e.tenant_id = ANY (p_tenants))
       AND t.suspended_at IS NULL
       AND t.staff_password_signin
       AND e.app_signin_revoked_at IS NULL
       AND (e.status = 'active'
            OR (e.status = 'invited'
                AND EXISTS (SELECT 1
                              FROM public.employee_invites AS i
                             WHERE i.tenant_id = e.tenant_id
                               AND i.employee_id = e.id
                               AND i.origin = 'employer'
                               AND i.used_at IS NULL
                               AND i.cancelled_at IS NULL
                               AND i.expires_at > pg_catalog.now())))
       AND NOT EXISTS (SELECT 1
                         FROM public.admin_users AS a
                        WHERE a.tenant_id = e.tenant_id
                          AND a.email OPERATOR(public.=) e.email
                          AND a.status = 'active')
     ORDER BY t.created_at, e.created_at, e.id
     LIMIT 3;
$$;
-- +goose StatementEnd
ALTER FUNCTION public.resolve_staff_signin_candidates(citext, uuid[], boolean) OWNER TO tappa_resolver;
REVOKE ALL ON FUNCTION public.resolve_staff_signin_candidates(citext, uuid[], boolean) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION public.resolve_staff_signin_candidates(citext, uuid[], boolean) TO tappa_app;

-- --- the witness: what this file grants is what the roles hold ------------------------------------------
-- +goose StatementBegin
DO $$
BEGIN
    IF pg_catalog.has_column_privilege('tappa_app', 'public.employee_passwords', 'digest', 'SELECT')
       OR pg_catalog.has_table_privilege('tappa_app', 'public.employee_passwords', 'TRUNCATE')
       OR pg_catalog.has_table_privilege('tappa_app', 'public.employee_password_links', 'TRUNCATE')
       OR EXISTS (SELECT 1 FROM pg_catalog.pg_attribute a
                   WHERE a.attrelid = 'public.employee_passwords'::pg_catalog.regclass AND a.attnum > 0 AND NOT a.attisdropped
                     AND a.attname NOT IN ('digest', 'set_email', 'set_at')
                     AND pg_catalog.has_column_privilege('tappa_app', a.attrelid, a.attnum, 'UPDATE'))
       OR EXISTS (SELECT 1 FROM pg_catalog.pg_attribute a
                   WHERE a.attrelid = 'public.employee_password_links'::pg_catalog.regclass AND a.attnum > 0 AND NOT a.attisdropped
                     AND a.attname NOT IN ('used_at', 'revoked_at')
                     AND pg_catalog.has_column_privilege('tappa_app', a.attrelid, a.attnum, 'UPDATE'))
       OR pg_catalog.has_column_privilege('tappa_app', 'public.employee_passwords', 'set_at', 'INSERT')
       OR pg_catalog.has_column_privilege('tappa_app', 'public.employee_password_links', 'id', 'INSERT')
       OR pg_catalog.has_column_privilege('tappa_app', 'public.employee_password_links', 'created_at', 'INSERT')
       OR pg_catalog.has_column_privilege('tappa_app', 'public.employee_password_links', 'used_at', 'INSERT')
       OR pg_catalog.has_column_privilege('tappa_app', 'public.employee_password_links', 'revoked_at', 'INSERT')
       OR pg_catalog.has_table_privilege('tappa_resolver', 'public.employee_password_links', 'SELECT')
       OR pg_catalog.has_column_privilege('tappa_resolver', 'public.employee_passwords', 'set_at', 'SELECT')
       OR pg_catalog.has_function_privilege('public', 'public.resolve_staff_password_targets(citext, uuid[], boolean)', 'EXECUTE')
       OR pg_catalog.has_function_privilege('public', 'public.resolve_staff_signin_candidates(citext, uuid[], boolean)', 'EXECUTE')
       OR NOT pg_catalog.has_function_privilege('tappa_app', 'public.resolve_staff_password_targets(citext, uuid[], boolean)', 'EXECUTE')
       OR NOT pg_catalog.has_function_privilege('tappa_app', 'public.resolve_staff_signin_candidates(citext, uuid[], boolean)', 'EXECUTE') THEN
        RAISE EXCEPTION 'migration 00182 (M16-51): tappa_app must not read a password digest, truncate either table, update or insert anything but the columns this file names, and tappa_resolver reads nothing of the links and no set_at; the two resolvers run for tappa_app alone -- through PUBLIC or a role membership one of these does not hold. Fix it by hand, then migrate again. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

-- +goose Down
-- 🔴 A DOWN THAT WOULD ERASE A CREDENTIAL, A LINK OR A PERSON'S REVOCATION REFUSES (the 00108 / 00111 /
-- 00115 precedent). A password row is a person's way into the app, a link row is which address was sent
-- what and whether it was spent, an origin 'password' invitation says a phone was set up by app sign-in,
-- and app_signin_revoked_at is a person's own "Delete my account" -- dropping it and coming back up would
-- quietly let that person sign in by password again. So while any of the four is held this Down stops and
-- changes nothing. On a database with none it gives back exactly what the Up gave, in the card's order:
-- the grants first (tappa_resolver's columns -- id, api_enabled_at and api_code of tenants, and 00009 /
-- 00012's seven of employee_invites, are NOT touched), then the functions, the tables and the columns.
-- The owner's switch is configuration, not evidence (00116's rule): its history is audit_log's
-- (tenant.staff_password_signin_updated), and it goes with the column.
--
-- Every table is LOCKED BEFORE IT IS LOOKED AT, in one statement, children first: between an unlocked
-- EXISTS and a DROP a row could commit and be erased. The DROPs also take ACCESS EXCLUSIVE on tenants and
-- employees (the keys' triggers there), so those are named here too.
SET LOCAL lock_timeout = '1s';

LOCK TABLE public.employee_password_links, public.employee_passwords, public.employee_invites, public.employees, public.tenants
    IN ACCESS EXCLUSIVE MODE;

-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM public.employee_password_links)
       OR EXISTS (SELECT 1 FROM public.employee_passwords)
       OR EXISTS (SELECT 1 FROM public.employee_invites WHERE origin <> 'employer')
       OR EXISTS (SELECT 1 FROM public.employees WHERE app_signin_revoked_at IS NOT NULL) THEN
        RAISE EXCEPTION 'migration 00182 Down: the staff password tables hold rows, an invitation was issued by a password sign-in, or an employee''s app sign-in is revoked; dropping them would erase a credential, a link''s history or a person''s own revocation. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

REVOKE SELECT (id, tenant_id, email, status, created_at, app_signin_revoked_at) ON public.employees FROM tappa_resolver;
REVOKE SELECT (tenant_id, employee_id, digest, set_email) ON public.employee_passwords FROM tappa_resolver;
REVOKE SELECT (suspended_at, staff_password_signin, created_at) ON public.tenants FROM tappa_resolver;
REVOKE SELECT (origin) ON public.employee_invites FROM tappa_resolver;
REVOKE UPDATE (staff_password_signin) ON public.tenants FROM tappa_app;

DROP FUNCTION public.resolve_staff_signin_candidates(citext, uuid[], boolean);
DROP FUNCTION public.resolve_staff_password_targets(citext, uuid[], boolean);

DROP TABLE public.employee_password_links;
DROP TABLE public.employee_passwords;

ALTER TABLE public.tenants
    DROP COLUMN staff_password_signin;
ALTER TABLE public.employee_invites
    DROP CONSTRAINT employee_invites_origin_known,
    DROP COLUMN origin;
ALTER TABLE public.employees
    DROP COLUMN app_signin_revoked_at;
