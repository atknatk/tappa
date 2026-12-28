-- Tappa -- the privileges of tappa_readonly and tappa_readwrite (ADR 0048). PRODUCTION ONLY,
-- applied by the OPERATOR out of band, as tappa_owner, in ONE transaction, together with (and
-- after) the SCOPED ACCESS ROLES block of scripts/db-init/01-roles.sql:
--
--   { sed -n '/>>> SCOPED ACCESS ROLES (ADR 0048) >>>/,/<<< SCOPED ACCESS ROLES (ADR 0048) <<</p' \
--       scripts/db-init/01-roles.sql; cat deploy/db/scoped-access.sql; } \
--   | kubectl --context hetzner-k8s-1 -n tappa exec -i statefulset/tappa-postgres -- \
--       sh -c 'PGPASSWORD="$POSTGRES_PASSWORD" psql -X -q -v ON_ERROR_STOP=1 -1 -f - -U tappa_owner -d tappa'
--
-- (deploy/README.md -> "Kapsamli erisim (ADR 0048)" carries it; this header is the reference.)
-- It is the database's 01-rbac.yaml: every grant is here because the user asked for it, and every
-- grant that is NOT here was measured and withheld for a red line.
--
-- 🔴 WHY NOT A MIGRATION, AND WHY NOT AN INIT SCRIPT -- both measured, not assumed.
--   * Not a goose migration: migrations run in development, CI and the sandbox too, and these two
--     roles exist to let ONE PERSON past RLS in PRODUCTION. A migration that grants a BYPASSRLS
--     role every table is exactly what redline R5b exists to stop, and the right answer to that
--     is not a waiver.
--   * Not deploy/k8s/postgres-init: postgres's entrypoint runs /docker-entrypoint-initdb.d ONCE,
--     on an empty PGDATA. The production volume was initialised 93 days before this file
--     (tappa-postgres-0, AGE 93d, 2026-11-17), so an init script would never reach it -- and on
--     a fresh volume there are no tables yet to grant on.
--   So, like deploy/k8s/01-rbac.yaml: the operator's, idempotent, re-run whenever needed.
--
-- 🔴 THE MODEL: READ EVERYTHING; WRITE EXACTLY WHAT THE APPLICATION MAY WRITE, BUT WITHOUT RLS.
--   tappa_readonly  SELECT on every table (tags: a column list, below).
--   tappa_readwrite the same SELECT, plus every INSERT/UPDATE/DELETE that tappa_app ITSELF holds,
--                   at the same level (table or column), copied from pg_class.relacl and
--                   pg_attribute.attacl at the moment this file runs -- minus the tags
--                   exceptions and goose's ledger below, minus UPDATE of `id`/`tenant_id`
--                   (UPDATE is always granted as a column list), and minus any verb a
--                   RESTRICTIVE policy narrows for tappa_app (BYPASSRLS would skip the policy).
--   WHY tappa_app AND NOT "every table without an append-only trigger" (the first version of this
--   file, 2026-11-17). That rule was a DENY list, so it failed OPEN: the security review measured it
--   handing tappa_readwrite INSERT/UPDATE/DELETE on tables only a SECURITY DEFINER may write --
--     feed_counters   (tappa_feedwriter, tappa_holdingdefiner): rewinding last_seq makes punch_feed()
--                     hit punch_events' primary key (23505) and every ok tap of that tenant is
--                     dropped WITHOUT a record -- CLAUDE.md §4.6;
--     holding_members, holdings (op_* only): a cross-tenant peer membership with no audit row;
--     oauth_clients, platform_admins, platform_sessions, operator_read_tickets (op_* only): an
--                     unaudited OAuth client, an operator enrolment taken over;
--     admin_identities (identity_* only): the panel identity behind every membership.
--   tappa_app's own grants are an ALLOW list that every migration already reviews against its
--   matrix (internal/db privcatalog_test.go, m11schema_test.go), so the derivation inherits that
--   review and fails CLOSED: a table tappa_app cannot write, this role cannot write either. The
--   postconditions at the end re-measure it -- readwrite's writes are a subset of tappa_app's, the
--   eight tables above take no write, the append-only tables take no UPDATE/DELETE.
--   The append-only tables (§4.3) need no rule of their own under this model: tappa_app holds
--   neither UPDATE nor DELETE on any of them (measured, goose 107: audit_log, billing_periods,
--   legal_documents, operator_audit_log, policy_versions, punch_claim_decisions, punch_claims,
--   punch_events, site_punches, tenant_plan_history, transaction_reviews, transactions -- the tables
--   carrying a tappa_forbid_mutation row guard, which is pg-restore-verify.sh's trunc_tables and
--   redline-check.sh's APPEND_ONLY). The postcondition still reads the guard from pg_trigger.
--   Overlap: leave_records and leave_steps (00144) carry the guard AND are withheld below (THE M17
--   PERSONAL TABLES): neither role holds anything on them, which (3) still holds; the test's
--   append-only check (c) leaves the two to the withholding check (j).
--
-- 🔴 WHAT IS SUBTRACTED FROM tappa_app's SHAPE, EACH FOR A NAMED RULE:
--   * tags: no INSERT, no DELETE, no table-level privilege at all. A tags row is never deleted
--     (the plaque's key lives there; delete it and the chip is locked for good), and DELETE +
--     INSERT resets last_ctr to 0, i.e. replay protection (§4.4) -- measured for tappa_app in
--     pg-restore-verify.sh's header. Column grants instead, from tappa_app's own, minus:
--       aes_key_ref, app_key_ref -- the wrapped keys (§4.7). tappa_app can neither read nor write
--                                   them; neither can these roles.
--       last_ctr (UPDATE)       -- tappa_app HOLDS it (the atomic counter advance); this role does
--                                   not. tags_counter_monotonic refuses a rewind, but nothing
--                                   refuses a JUMP: one UPDATE to a huge value makes every later
--                                   genuine tap a replay, and the counter never comes back down.
--   * goose_db_version: SELECT only (tappa_app holds nothing there either).
--   * TRUNCATE, REFERENCES, TRIGGER, MAINTAIN: never. No CREATE on schema public (measured: only
--     pg_database_owner holds it), no table ownership, no membership in any role.
--   * EXECUTE on SECURITY DEFINER functions: none is granted, and the postcondition REFUSES to
--     finish if either role could execute one (through PUBLIC, say). The op_* / holding_* /
--     identity_* / resolve_* doors keep their own boundaries (ADR 0020/0021/0027/0031).
--   * THE M17 PERSONAL TABLES: no privilege at all, for either role -- not even SELECT. The
--     migrations take them back from both roles (each role on its own, where it exists); this
--     file's GRANT SELECT ON ALL TABLES and its copy of tappa_app's writes would hand them back on
--     every re-run, so the file takes them back again, after the copy. The set mirrors the
--     migrations' own REVOKE ALL exactly:
--       employee_personal_details -- 00123 (M17-05): ADR 0052 K6's personal fields;
--       leave_records, leave_steps -- 00144 (M17-20): the leave type is close to health data (GDPR
--                                     art. 9), the rejection reason is free text;
--       employee_passwords, employee_password_links -- 00182 (M16-51, ADR 0051 §2.2 [B3-N11]): a
--                                     staff app password's bcrypt digest, a link's token digest and
--                                     the address it went to. Never GRANTed (Q13-S2, 2026-12-26).
--     Every other table M17 creates stays readable on purpose (no personal data; the migrations
--     say so): 00122 admin_user_scopes; 00123 positions, company_labels, employment_type_labels,
--     employee_pay_periods; 00127 employee_unit_assignments; 00128 admin_preferences; 00142
--     planned_shifts, shift_templates, shift_template_slots, shift_log; 00144 leave_types,
--     hr_settings, annual_leave_entitlements, public_holidays (every CREATE TABLE of 00122-00144,
--     read 2026-12-22); 00160 employee_day_cutoff_history, employee_day_cutoff_exceptions,
--     day_cutoff_tier_history and 00161 work_week_locks, work_week_lock_days, work_week_lock_people
--     (ids, dates, times, minutes, counts, figures_version, overtime_applies, a level/source/action word, home,
--     tx_id -- read column by column, 00163/00164/00176's later ALTERs included; coordinator decision for the shared branch, 2026-12-26).
--   * THE FREE-TEXT COLUMNS: a column, not a table, withheld from both roles -- every privilege on
--     it; the table's SELECT becomes a column list of every OTHER column, so the row itself stays
--     readable. Today two:
--       transaction_voids.reason -- 00147 (M17-29): the void's free-text reason, like the leave
--                                   rejection reason above; id, tenant_id, transaction_id, voided_by
--                                   and created_at stay readable (who voided which record, when).
--                                   tappa_readwrite's copied INSERT loses the column too, and since
--                                   reason is NOT NULL it can no longer insert a void at all.
--       business_deletion_requests.confirm_to -- 00185 (M16-55): the address the completion's
--                                   confirmation goes to, a plain e-mail address; the request's
--                                   existence, state and dates stay readable. tappa_readwrite's
--                                   copied INSERT and UPDATE lose the column.
--     THE ERASURE JOB'S WRITE: no human role writes business_deletion_requests.completed_at. Only
--     the erasure job's role does, today tappa_app's UPDATE (completed_at, ...) grant; the copy would
--     hand it to tappa_readwrite, so that one column UPDATE is revoked after the copy (the rest of
--     the copied UPDATE, confirm_attempts, stays). Postcondition (12) refuses it back.
--     THE MIGRATION'S HALF (00189, Q13 Parti 29 -- branch q13-revoke-ops-cols, kept out of main until the user's
--     word): the default privileges below give a migration's new table TABLE-level SELECT for both roles the moment it
--     is created, so 00147's and 00185's tables reach the two columns from the deploy until this file runs again.
--     00189 closes that window in the deploy's own transaction, as 00123, 00144 and 00182 did for their tables: where a
--     role holds a table's SELECT table-level it becomes the column list this file leaves, and no verb is left on the
--     column. This file stays the permanent half (a re-run's GRANT SELECT ON ALL TABLES would hand the columns back);
--     its withheld check passes on 00189's shape, and internal/db opscolumns00189_test.go (f) runs it after 00189.
--     Coordinator decisions for the shared branch, acting for the user, 2026-12-26. ⚠️ NOT A LIVE
--     CHANGE BY ITSELF: the user deferred narrowing the live grants; if this part reaches a live run
--     of this file, that run is asked as a line of its own (deploy/README.md).
--     The column list is written in three places, each a VALUES row: the withheld check (which
--     skips the table's table-level SELECT, as for tags, and reads its other columns one by one),
--     the REVOKE block and postcondition (11).
--     The list is written ONCE, at the top of the file, into the transaction-local setting
--     scoped_access.withheld, next to scoped_access.txid = txid_current() of the writing
--     transaction; the withheld check, the REVOKE block and postcondition (9) read it, and each
--     refuses if it is empty (what they would read outside one transaction) or if scoped_access.txid
--     is not the reading transaction's own: a value left in the session by an earlier transaction,
--     or set by hand, is not trusted.
--     🔴 THE LIST IS A DENY LIST, SO THE FILE FAILS CLOSED ON ITS GAPS: before anything is revoked
--     or granted, it reads which tables either role lacks table-level SELECT on. The default
--     privileges below give both roles SELECT on every table tappa_owner creates, so after an
--     earlier run a table without it was withheld on purpose -- by a migration, by hand. If such a
--     table is neither in the list nor `tags` (column-level SELECT, above), the run refuses and
--     names it: add it to the list, or GRANT it to both roles deliberately and run again. A table
--     owned by a role the default privileges do not cover is refused the same way, by name and
--     owner (every table in public is tappa_owner's -- measured, goose 144: 69 of 69).
--     "An earlier run" is read from the mark that run leaves: the pg_default_acl row of tappa_owner
--     in public granting SELECT on tables to tappa_readonly (the ALTER DEFAULT PRIVILEGES below).
--     Without it -- the very first run, or a database whose default privileges were lost (a
--     restore with --no-acl / -x drops them with every GRANT) -- the check is skipped, because a
--     missing SELECT then says nothing; deploy/README.md says what to verify by hand in that case.
--     A mass REVOKE on the tables leaves the mark in place, so it is refused, not skipped.
--     ⚠️ The check sees a withheld SELECT only. A migration that takes only a WRITE back from the
--     ops roles while tappa_app keeps it would be copied back by parts 1-3 without a word; the one
--     such class today, Q84's scope writes, is guarded by its own explicit list below.
--   * THE SCOPE BOUNDARY (M17-04, Q84 -- deploy/README.md on the M17 branch, "Bekleyen ops adimi --
--     Q84"). Each of these eight writes lets tappa_readwrite widen a manager's branch scope without
--     the owner predicate and without a trail, so none is copied, whatever tappa_app holds.
--     User decision (a), 2026-12-14 -- four:
--       admin_user_scopes INSERT; admin_user_scopes DELETE; admin_users (scope_mode) UPDATE;
--       employees (admin_user_id) UPDATE -- the link behind the self-decision rules (M17-49/51).
--     Extensions beyond (a) -- four:
--       admin_user_scopes UPDATE, table or column (audit round 2: a row's location_id or scope_gen
--         changed in place widens the scope, and 00126 sees only INSERT);
--       admin_users (scope_gen) UPDATE (audit round 2: old-generation rows become current);
--       admin_users (role) UPDATE (orchestrator: a row turned `owner` is `all` -- 00122's
--         admin_users_scope_mode_follows_role);
--       admin_users (role) INSERT (audit round 3: a row born `owner` is `all`, and 00126's owner
--         check is AFTER UPDATE only).
--     🔴 RUNNING THIS IN PRODUCTION NEEDS THE USER'S APPROVAL FIRST: the only privileges that
--     change on 00117 are tappa_readwrite's admin_users (role) INSERT and UPDATE, which are
--     extensions beyond (a) (measured on a throwaway database, 2026-12-22).
--     How tappa_app holds them (throwaway database, goose 144, 2026-12-22): admin_users INSERT and
--     UPDATE column-level; admin_user_scopes INSERT column-level and DELETE table-level; employees
--     UPDATE table-level (since 00003). UPDATE is always copied as a column list (part 3), so the
--     column REVOKEs below always reach it; admin_user_scopes is revoked table-level, which reaches
--     its column grants too. The one copy a column REVOKE could miss is admin_users INSERT: if
--     tappa_app ever holds it table-level, part 1 copies it table-level, and postcondition (10)
--     refuses to finish -- closed, not silent.
--   Both sets are guarded by to_regclass / pg_attribute: production is at 00117 today, where none
--   of the M17 tables or columns exist (admin_users.role does); the file skips what is absent and
--   takes it back on the first run after the deploy that creates it.
--
-- 🔴 WHEN TO RE-RUN IT: after any deploy whose migrations CREATE a table or change tappa_app's
-- grants. The default privileges give a NEW table SELECT to both roles and NOTHING else: a write on
-- it reaches tappa_readwrite only when this file runs again and copies tappa_app's grant. Until
-- then: "permission denied" -- the closed direction, and noisy. (A default cannot know, at CREATE
-- TABLE, what the migration will grant or revoke a few lines later; copying is the only honest
-- source.)
--
-- 🔴 AND WHAT BYPASSRLS MEANS HERE, STATED: both roles read every tenant's rows and tappa_readwrite
-- changes them. Triggers still fire for them (they are not superusers and cannot change
-- session_replication_role), so the append-only guards, the tags write-once guards and every
-- other row trigger still refuse what they refuse.
--
-- OTHER DATABASES: PUBLIC loses CONNECT on `postgres` and `template1`, so these roles can open
-- only `tappa`. Measured before (2026-11-17): every DSN in tappa-secrets names /tappa
-- (tappa_app, tappa_operator, tappa_owner), pg_stat_database shows 2 sessions on `postgres`
-- since its statistics began and none live, and every script that connects to `postgres`
-- (deploy/README.md A YOLU 4) does so as tappa_owner -- a superuser, which CONNECT does not bind.
-- template0 already refuses connections (datallowconn = false). ⚠️ What CANNOT be hidden:
-- pg_database is readable by every role, so `\l` still LISTS the four names. On this instance
-- they are postgres, tappa, template0, template1 -- no other product's database exists here
-- (it is a dedicated StatefulSet). TEMPORARY on `tappa` stays with PUBLIC (both roles can make
-- session-private temp tables): measured, no application path creates one (the two temp tables in
-- the tree, cmd/opadmin and cmd/rotatekek, run as tappa_owner), so it is documented, not revoked.
-- See ADR 0048 "Sinirlar".

-- Precondition: the roles exist (the 01-roles.sql block ran first), have the shape that block
-- gives them, and hold nothing they should not. A failure here aborts the whole transaction.
DO $$
DECLARE
    bad text;
BEGIN
    SELECT string_agg(r.rolname || ' super=' || r.rolsuper || ' bypassrls=' || r.rolbypassrls
                      || ' createrole=' || r.rolcreaterole || ' createdb=' || r.rolcreatedb
                      || ' replication=' || r.rolreplication, '; ')
      INTO bad
      FROM pg_catalog.pg_roles r
     WHERE r.rolname IN ('tappa_readonly', 'tappa_readwrite')
       AND (r.rolsuper OR NOT r.rolbypassrls OR r.rolcreaterole OR r.rolcreatedb OR r.rolreplication);
    IF (SELECT count(*) FROM pg_catalog.pg_roles WHERE rolname IN ('tappa_readonly', 'tappa_readwrite')) <> 2 THEN
        RAISE EXCEPTION 'scoped-access: tappa_readonly and tappa_readwrite must both exist; run the SCOPED ACCESS ROLES block of scripts/db-init/01-roles.sql first (deploy/README.md)';
    END IF;
    IF bad IS NOT NULL THEN
        RAISE EXCEPTION 'scoped-access: wrong role attributes: %', bad;
    END IF;
    SELECT string_agg(pg_catalog.pg_get_userbyid(m.member) || ' in ' || pg_catalog.pg_get_userbyid(m.roleid), '; ')
      INTO bad
      FROM pg_catalog.pg_auth_members m
     WHERE m.member IN (SELECT oid FROM pg_catalog.pg_roles WHERE rolname IN ('tappa_readonly', 'tappa_readwrite'))
        OR m.roleid IN (SELECT oid FROM pg_catalog.pg_roles WHERE rolname IN ('tappa_readonly', 'tappa_readwrite'));
    IF bad IS NOT NULL THEN
        RAISE EXCEPTION 'scoped-access: a membership in either direction (a member inherits BYPASSRLS; a role it is a member of lends it privileges): %', bad;
    END IF;
    SELECT string_agg(c.oid::regclass::text, ', ')
      INTO bad
      FROM pg_catalog.pg_class c
     WHERE c.relowner IN (SELECT oid FROM pg_catalog.pg_roles WHERE rolname IN ('tappa_readonly', 'tappa_readwrite'));
    IF bad IS NOT NULL THEN
        RAISE EXCEPTION 'scoped-access: these roles own relations (an owner can ALTER, DROP and DISABLE TRIGGER): %', bad;
    END IF;
END
$$;


-- Only `tappa` can be opened (see the header).
REVOKE CONNECT ON DATABASE postgres FROM PUBLIC;
REVOKE CONNECT ON DATABASE template1 FROM PUBLIC;

-- THE WITHHELD LIST -- the one place it is written (header: "THE M17 PERSONAL TABLES"). Schema-
-- qualified names, comma-separated; local to this transaction, and stamped with its id: a reader
-- trusts the list only where scoped_access.txid is its own txid_current().
DO $$
BEGIN
    PERFORM pg_catalog.set_config('scoped_access.withheld',
                                  'public.employee_personal_details,public.leave_records,public.leave_steps,public.employee_passwords,public.employee_password_links',
                                  true);
    PERFORM pg_catalog.set_config('scoped_access.txid', pg_catalog.txid_current()::text, true);
END
$$;

-- Fail closed on a withheld table (header: "THE LIST IS A DENY LIST"). Read BEFORE the REVOKE below,
-- which would erase the evidence. Table-level SELECT, from relacl itself (not has_table_privilege:
-- a PUBLIC grant must not hide a revoke).
DO $$
DECLARE
    bad text;
    -- Trusted only if this transaction wrote it (header): another txid is treated as no list at all.
    withheld text[] := CASE WHEN pg_catalog.current_setting('scoped_access.txid', true) = pg_catalog.txid_current()::text
                            THEN pg_catalog.string_to_array(
                                     NULLIF(pg_catalog.current_setting('scoped_access.withheld', true), ''), ',') END;
BEGIN
    IF withheld IS NULL THEN
        RAISE EXCEPTION 'scoped-access: the withheld list (scoped_access.withheld) is not set by this transaction; run the whole file in ONE transaction (psql -1), as the header says';
    END IF;
    -- No earlier run's mark (header): the first run, or lost default privileges. Skip.
    IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_default_acl d CROSS JOIN LATERAL aclexplode(d.defaclacl) y
                    WHERE d.defaclrole = 'tappa_owner'::regrole AND d.defaclnamespace = 'public'::regnamespace
                      AND d.defaclobjtype = 'r'
                      AND y.grantee = 'tappa_readonly'::regrole AND y.privilege_type = 'SELECT') THEN
        RETURN;
    END IF;
    SELECT string_agg(format('%s (owner %s%s)', c.relname, pg_catalog.pg_get_userbyid(c.relowner),
                             CASE WHEN EXISTS (
                                    SELECT 1 FROM pg_catalog.pg_default_acl d CROSS JOIN LATERAL aclexplode(d.defaclacl) y
                                     WHERE d.defaclrole = c.relowner AND d.defaclobjtype = 'r'
                                       AND d.defaclnamespace IN (0, 'public'::regnamespace)
                                       AND y.grantee = 'tappa_readonly'::regrole AND y.privilege_type = 'SELECT')
                                  THEN '' ELSE ', which the default privileges do not cover' END), ', ' ORDER BY c.relname)
      INTO bad
      FROM pg_catalog.pg_class c
     WHERE c.relnamespace = 'public'::regnamespace AND c.relkind IN ('r', 'p', 'v', 'm', 'f')
       AND c.oid <> 'public.tags'::regclass
       -- THE FREE-TEXT COLUMNS (header): their table's SELECT is a column list on purpose, like tags'; the two
       -- tables are checked column by column below instead.
       AND c.relname NOT IN (SELECT v.tab FROM (VALUES ('transaction_voids'), ('business_deletion_requests')) AS v(tab))
       AND NOT EXISTS (SELECT 1 FROM unnest(withheld) AS w(name) WHERE pg_catalog.to_regclass(w.name) = c.oid)
       AND NOT (EXISTS (SELECT 1 FROM aclexplode(c.relacl) x WHERE x.grantee = 'tappa_readonly'::regrole AND x.privilege_type = 'SELECT')
            AND EXISTS (SELECT 1 FROM aclexplode(c.relacl) x WHERE x.grantee = 'tappa_readwrite'::regrole AND x.privilege_type = 'SELECT'));
    IF bad IS NOT NULL THEN
        RAISE EXCEPTION 'scoped-access: a migration (or a hand) withheld these from the ops roles: %. Add each to the withheld list (deploy/db/scoped-access.sql, scoped_access.withheld at the top), or GRANT SELECT on it to tappa_readonly and tappa_readwrite deliberately, then run again', bad;
    END IF;
    -- The free-text columns' tables (header), skipped above: an earlier run left both roles SELECT on every
    -- column but the withheld one, column-level (attacl) -- or table-level (relacl), where the table came after
    -- that run. A column either role lacks it on was withheld by a migration or a hand (a REVOKE, or a column
    -- added after the run): the GRANT below would hand it back. Read from the ACLs themselves, as above.
    SELECT string_agg(format('%s.%s (%s)', c.relname, a.attname, r.n), ', ' ORDER BY c.relname, a.attnum, r.n)
      INTO bad
      FROM (VALUES ('transaction_voids', 'reason'), ('business_deletion_requests', 'confirm_to')) AS f(tab, col)
      JOIN pg_catalog.pg_class c ON c.relname = f.tab AND c.relnamespace = 'public'::regnamespace
      JOIN pg_catalog.pg_attribute a ON a.attrelid = c.oid AND a.attname <> f.col AND a.attnum > 0 AND NOT a.attisdropped
     CROSS JOIN (VALUES ('tappa_readonly'), ('tappa_readwrite')) AS r(n)
     WHERE NOT EXISTS (SELECT 1 FROM aclexplode(c.relacl) x WHERE x.grantee = r.n::regrole AND x.privilege_type = 'SELECT')
       AND NOT EXISTS (SELECT 1 FROM aclexplode(a.attacl) x WHERE x.grantee = r.n::regrole AND x.privilege_type = 'SELECT');
    IF bad IS NOT NULL THEN
        RAISE EXCEPTION 'scoped-access: a migration (or a hand) withheld these columns from the ops roles: %. Add each to the free-text column list (the VALUES rows of deploy/db/scoped-access.sql, header "THE FREE-TEXT COLUMNS"), or GRANT SELECT on it to tappa_readonly and tappa_readwrite deliberately, then run again', bad;
    END IF;
END
$$;

-- Start from nothing on every existing object, so a re-run converges instead of accumulating.
-- (A table-level REVOKE also removes that table's column grants.)
REVOKE ALL ON ALL TABLES IN SCHEMA public FROM tappa_readonly, tappa_readwrite;
REVOKE ALL ON ALL SEQUENCES IN SCHEMA public FROM tappa_readonly, tappa_readwrite;
REVOKE ALL ON ALL FUNCTIONS IN SCHEMA public FROM tappa_readonly, tappa_readwrite;
REVOKE CREATE ON SCHEMA public FROM tappa_readonly, tappa_readwrite;

-- Reading: both roles, every table and sequence (tags through the column list below).
GRANT SELECT ON ALL TABLES IN SCHEMA public TO tappa_readonly, tappa_readwrite;
GRANT SELECT ON ALL SEQUENCES IN SCHEMA public TO tappa_readonly, tappa_readwrite;

DO $$
DECLARE
    t record;
    cols text;
BEGIN
    -- Writing, part 1: tappa_app's own TABLE-level INSERT and DELETE, verb by verb -- except a
    -- verb that a RESTRICTIVE policy narrows for tappa_app. BYPASSRLS skips every policy,
    -- restrictive ones included, so copying the verb would hand this role MORE than tappa_app has:
    -- measured (goose 107) oauth_codes_delete_expired, oauth_tokens_delete_expired and
    -- webhook_deliveries_delete_settled (tappa_app deletes only expired or settled rows; this role
    -- would delete any). Derived from pg_policy, not listed.
    FOR t IN
        SELECT DISTINCT c.relname, x.privilege_type
          FROM pg_catalog.pg_class c
         CROSS JOIN LATERAL aclexplode(c.relacl) x
         WHERE c.relnamespace = 'public'::regnamespace
           AND c.relkind IN ('r', 'p')
           AND c.relname NOT IN ('tags', 'goose_db_version')
           AND x.grantee = 'tappa_app'::regrole
           AND x.privilege_type IN ('INSERT', 'DELETE')
           AND NOT EXISTS (
                 SELECT 1 FROM pg_catalog.pg_policy pol
                  WHERE pol.polrelid = c.oid AND NOT pol.polpermissive
                    AND pol.polcmd IN ('*', CASE x.privilege_type WHEN 'INSERT' THEN 'a' ELSE 'd' END))
         ORDER BY 1, 2
    LOOP
        EXECUTE format('GRANT %s ON public.%I TO tappa_readwrite', t.privilege_type, t.relname);
    END LOOP;

    -- Writing, part 2: tappa_app's COLUMN-level INSERT, with the same column list.
    FOR t IN
        SELECT c.relname, string_agg(quote_ident(a.attname), ', ' ORDER BY a.attnum) AS cols
          FROM pg_catalog.pg_attribute a
          JOIN pg_catalog.pg_class c ON c.oid = a.attrelid
         CROSS JOIN LATERAL aclexplode(a.attacl) x
         WHERE c.relnamespace = 'public'::regnamespace
           AND c.relkind IN ('r', 'p')
           AND c.relname NOT IN ('tags', 'goose_db_version')
           AND a.attnum > 0 AND NOT a.attisdropped
           AND x.grantee = 'tappa_app'::regrole
           AND x.privilege_type = 'INSERT'
           AND NOT EXISTS (
                 SELECT 1 FROM pg_catalog.pg_policy pol
                  WHERE pol.polrelid = c.oid AND NOT pol.polpermissive AND pol.polcmd IN ('*', 'a'))
         GROUP BY c.relname
         ORDER BY 1
    LOOP
        EXECUTE format('GRANT INSERT (%s) ON public.%I TO tappa_readwrite', t.cols, t.relname);
    END LOOP;

    -- Writing, part 3: UPDATE, ALWAYS as a column list -- every column tappa_app may update
    -- (table- or column-level), minus `id` and `tenant_id`. tappa_app's own UPDATE of those is
    -- bounded by RLS (the row stays in the session's tenant: WITH CHECK); without RLS an UPDATE of
    -- tenant_id moves a row that nothing references into ANOTHER tenant. Measured (goose 107):
    -- tappa_app holds table-level UPDATE on employees, departments, locations, policies and
    -- policy_attachments, i.e. on their id and tenant_id. A RESTRICTIVE UPDATE policy withholds the
    -- verb (none exists today; the rule is the DELETE rule's).
    FOR t IN
        SELECT c.relname, string_agg(quote_ident(a.attname), ', ' ORDER BY a.attnum) AS cols
          FROM pg_catalog.pg_attribute a
          JOIN pg_catalog.pg_class c ON c.oid = a.attrelid
         WHERE c.relnamespace = 'public'::regnamespace
           AND c.relkind IN ('r', 'p')
           AND c.relname NOT IN ('tags', 'goose_db_version')
           AND a.attnum > 0 AND NOT a.attisdropped
           AND a.attname NOT IN ('id', 'tenant_id')
           AND has_column_privilege('tappa_app', c.oid, a.attnum, 'UPDATE')
           AND NOT EXISTS (
                 SELECT 1 FROM pg_catalog.pg_policy pol
                  WHERE pol.polrelid = c.oid AND NOT pol.polpermissive AND pol.polcmd IN ('*', 'w'))
         GROUP BY c.relname
         ORDER BY 1
    LOOP
        EXECUTE format('GRANT UPDATE (%s) ON public.%I TO tappa_readwrite', t.cols, t.relname);
    END LOOP;

    -- Sequences: USAGE only where tappa_app holds it.
    FOR t IN
        SELECT DISTINCT c.relname
          FROM pg_catalog.pg_class c
         CROSS JOIN LATERAL aclexplode(c.relacl) x
         WHERE c.relnamespace = 'public'::regnamespace AND c.relkind = 'S'
           AND x.grantee = 'tappa_app'::regrole AND x.privilege_type = 'USAGE'
    LOOP
        EXECUTE format('GRANT USAGE ON SEQUENCE public.%I TO tappa_readwrite', t.relname);
    END LOOP;

    -- tags: no table-level privilege; columns from tappa_app's own grants, minus the keys (and,
    -- for UPDATE, minus last_ctr).
    REVOKE ALL ON public.tags FROM tappa_readonly, tappa_readwrite;
    SELECT string_agg(quote_ident(a.attname), ', ' ORDER BY a.attnum) INTO cols
      FROM pg_catalog.pg_attribute a
     WHERE a.attrelid = 'public.tags'::regclass AND a.attnum > 0 AND NOT a.attisdropped
       AND a.attname NOT IN ('aes_key_ref', 'app_key_ref')
       AND has_column_privilege('tappa_app', 'public.tags'::regclass, a.attnum, 'SELECT');
    IF cols IS NULL THEN
        RAISE EXCEPTION 'scoped-access: tappa_app reads no column of tags; refusing to guess';
    END IF;
    EXECUTE format('GRANT SELECT (%s) ON public.tags TO tappa_readonly, tappa_readwrite', cols);
    SELECT string_agg(quote_ident(a.attname), ', ' ORDER BY a.attnum) INTO cols
      FROM pg_catalog.pg_attribute a
     WHERE a.attrelid = 'public.tags'::regclass AND a.attnum > 0 AND NOT a.attisdropped
       AND a.attname NOT IN ('aes_key_ref', 'app_key_ref', 'last_ctr')
       AND has_column_privilege('tappa_app', 'public.tags'::regclass, a.attnum, 'UPDATE');
    IF cols IS NOT NULL THEN
        EXECUTE format('GRANT UPDATE (%s) ON public.tags TO tappa_readwrite', cols);
    END IF;
END
$$;

-- Withheld after the copy (header: "THE M17 PERSONAL TABLES", "THE SCOPE BOUNDARY"). A table-level
-- REVOKE also removes that table's column grants. Each object is looked up first, so the block runs
-- unchanged on a database that does not have it yet (production at 00117).
DO $$
DECLARE
    rel regclass;
    w record;
    cols text;
    -- Trusted only if this transaction wrote it (header): another txid is treated as no list at all.
    withheld text[] := CASE WHEN pg_catalog.current_setting('scoped_access.txid', true) = pg_catalog.txid_current()::text
                            THEN pg_catalog.string_to_array(
                                     NULLIF(pg_catalog.current_setting('scoped_access.withheld', true), ''), ',') END;
BEGIN
    IF withheld IS NULL THEN
        RAISE EXCEPTION 'scoped-access: the withheld list (scoped_access.withheld) is not set by this transaction; run the whole file in ONE transaction (psql -1), as the header says';
    END IF;
    -- The personal tables: every privilege, both roles (00123's, 00144's and 00182's REVOKE ALL).
    FOR rel IN
        SELECT pg_catalog.to_regclass(t.name)
          FROM unnest(withheld) AS t(name)
         WHERE pg_catalog.to_regclass(t.name) IS NOT NULL
    LOOP
        EXECUTE format('REVOKE ALL ON %s FROM tappa_readonly, tappa_readwrite', rel);
    END LOOP;

    -- The free-text columns (header): the table's SELECT becomes every other column, and no verb is left on the
    -- column itself. A table-level REVOKE SELECT takes the column SELECTs with it; INSERT, UPDATE and REFERENCES
    -- are revoked on the column (a table-level grant of them would survive that, and postcondition (11) refuses it).
    -- One withheld column per table today; the SELECT list leaves out every listed column of its table all the same.
    FOR w IN
        SELECT c.oid::regclass AS rel, a.attname AS col
          FROM (VALUES ('transaction_voids', 'reason'), ('business_deletion_requests', 'confirm_to')) AS v(tab, col)
          JOIN pg_catalog.pg_class c ON c.relname = v.tab AND c.relnamespace = 'public'::regnamespace
          JOIN pg_catalog.pg_attribute a ON a.attrelid = c.oid AND a.attname = v.col AND a.attnum > 0 AND NOT a.attisdropped
    LOOP
        SELECT string_agg(quote_ident(b.attname), ', ' ORDER BY b.attnum) INTO cols
          FROM pg_catalog.pg_attribute b
         WHERE b.attrelid = w.rel AND b.attnum > 0 AND NOT b.attisdropped
           AND b.attname NOT IN (SELECT v.col
                                   FROM (VALUES ('transaction_voids', 'reason'), ('business_deletion_requests', 'confirm_to'))
                                        AS v(tab, col)
                                  WHERE pg_catalog.to_regclass('public.' || v.tab) = w.rel);
        IF cols IS NULL THEN
            RAISE EXCEPTION 'scoped-access: % has no column besides %; refusing to guess', w.rel, w.col;
        END IF;
        EXECUTE format('REVOKE SELECT ON %s FROM tappa_readonly, tappa_readwrite', w.rel);
        EXECUTE format('GRANT SELECT (%s) ON %s TO tappa_readonly, tappa_readwrite', cols, w.rel);
        EXECUTE format('REVOKE INSERT (%1$I), UPDATE (%1$I), REFERENCES (%1$I) ON %2$s FROM tappa_readonly, tappa_readwrite',
                       w.col, w.rel);
    END LOOP;

    -- The erasure job's write (header): completed_at, where the column exists.
    IF EXISTS (SELECT 1 FROM pg_catalog.pg_attribute a
                WHERE a.attrelid = pg_catalog.to_regclass('public.business_deletion_requests')
                  AND a.attname = 'completed_at' AND a.attnum > 0 AND NOT a.attisdropped) THEN
        REVOKE UPDATE (completed_at) ON public.business_deletion_requests FROM tappa_readonly, tappa_readwrite;
    END IF;

    -- The scope boundary (Q84): admin_user_scopes' three writes, table-level (column grants with them).
    IF pg_catalog.to_regclass('public.admin_user_scopes') IS NOT NULL THEN
        REVOKE INSERT, UPDATE, DELETE ON public.admin_user_scopes FROM tappa_readonly, tappa_readwrite;
    END IF;
    -- ... and the five column writes, each where its column exists.
    FOR w IN
        SELECT c.oid::regclass AS rel, quote_ident(a.attname) AS col, v.verb
          FROM (VALUES ('admin_users', 'scope_gen', 'UPDATE'), ('admin_users', 'scope_mode', 'UPDATE'),
                       ('admin_users', 'role', 'UPDATE'), ('admin_users', 'role', 'INSERT'),
                       ('employees', 'admin_user_id', 'UPDATE')) AS v(tab, col, verb)
          JOIN pg_catalog.pg_class c ON c.relname = v.tab AND c.relnamespace = 'public'::regnamespace
          JOIN pg_catalog.pg_attribute a ON a.attrelid = c.oid AND a.attname = v.col AND a.attnum > 0 AND NOT a.attisdropped
    LOOP
        EXECUTE format('REVOKE %s (%s) ON %s FROM tappa_readonly, tappa_readwrite', w.verb, w.col, w.rel);
    END LOOP;
END
$$;

-- 🔴 NO CONNECTION LOG, AND WHY (ADR 0048 §5 madde 12). The intended belt was role-level
-- `ALTER ROLE ... SET log_connections = on` / `log_disconnections = on`. Measured on PostgreSQL
-- 17.10 (this image), as the superuser, inside and outside a transaction: "ERROR: parameter
-- "log_connections" cannot be set after connection start" (55P02) -- both settings are
-- superuser-backend, and ALTER ROLE ... SET refuses them. The server-wide setting would log EVERY
-- connection, the pg_isready probes included, and is a decision of its own; log_statement would
-- print literal values -- e-mail addresses among them -- into the postgres container's log, which
-- the SigNoz agent collects (CLAUDE.md §7, ADR 0022 §10). So neither is set here.

-- Future objects created by the migration role (every table in public is owned by tappa_owner --
-- measured: `SELECT DISTINCT tableowner FROM pg_tables WHERE schemaname = 'public'` -> one row,
-- and DATABASE_MIGRATE_URL's user is tappa_owner). SELECT only, for both roles; a write is copied
-- from tappa_app by the next run of this file (header).
ALTER DEFAULT PRIVILEGES FOR ROLE tappa_owner IN SCHEMA public
  GRANT SELECT ON TABLES TO tappa_readonly, tappa_readwrite;
ALTER DEFAULT PRIVILEGES FOR ROLE tappa_owner IN SCHEMA public
  GRANT SELECT ON SEQUENCES TO tappa_readonly, tappa_readwrite;
ALTER DEFAULT PRIVILEGES FOR ROLE tappa_owner IN SCHEMA public
  REVOKE INSERT, UPDATE, DELETE, TRUNCATE, REFERENCES, TRIGGER, MAINTAIN ON TABLES FROM tappa_readonly, tappa_readwrite;
ALTER DEFAULT PRIVILEGES FOR ROLE tappa_owner IN SCHEMA public
  REVOKE USAGE, UPDATE ON SEQUENCES FROM tappa_readonly, tappa_readwrite;

-- Postconditions: measured on the result, not on the intent. Any one aborts the transaction.
DO $$
DECLARE
    bad text;
    -- Trusted only if this transaction wrote it (header): another txid is treated as no list at all.
    withheld text[] := CASE WHEN pg_catalog.current_setting('scoped_access.txid', true) = pg_catalog.txid_current()::text
                            THEN pg_catalog.string_to_array(
                                     NULLIF(pg_catalog.current_setting('scoped_access.withheld', true), ''), ',') END;
BEGIN
    IF withheld IS NULL THEN
        RAISE EXCEPTION 'scoped-access: the withheld list (scoped_access.withheld) is not set by this transaction; run the whole file in ONE transaction (psql -1), as the header says';
    END IF;
    -- (1) every write tappa_readwrite holds, tappa_app holds too (a subset), column by column.
    SELECT string_agg(c.relname || '.' || a.attname || ':' || v.p, ', ')
      INTO bad
      FROM pg_catalog.pg_class c
      JOIN pg_catalog.pg_attribute a ON a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped
     CROSS JOIN (VALUES ('INSERT'), ('UPDATE')) v(p)
     WHERE c.relnamespace = 'public'::regnamespace AND c.relkind IN ('r', 'p')
       AND has_column_privilege('tappa_readwrite', c.oid, a.attnum, v.p)
       AND NOT has_column_privilege('tappa_app', c.oid, a.attnum, v.p);
    IF bad IS NOT NULL THEN
        RAISE EXCEPTION 'scoped-access: tappa_readwrite writes columns tappa_app cannot: %', bad;
    END IF;
    SELECT string_agg(c.relname, ', ')
      INTO bad
      FROM pg_catalog.pg_class c
     WHERE c.relnamespace = 'public'::regnamespace AND c.relkind IN ('r', 'p')
       AND has_table_privilege('tappa_readwrite', c.oid, 'DELETE')
       AND NOT has_table_privilege('tappa_app', c.oid, 'DELETE');
    IF bad IS NOT NULL THEN
        RAISE EXCEPTION 'scoped-access: tappa_readwrite deletes from tables tappa_app cannot: %', bad;
    END IF;

    -- (2) the tables only a SECURITY DEFINER writes take no write at all (security review,
    -- 2026-11-17), whatever tappa_app's grants say one day.
    SELECT string_agg(c.relname || ':' || v.p, ', ')
      INTO bad
      FROM pg_catalog.pg_class c
     CROSS JOIN (VALUES ('INSERT'), ('UPDATE'), ('DELETE')) v(p)
     WHERE c.relnamespace = 'public'::regnamespace
       AND c.relname IN ('feed_counters', 'holding_members', 'holdings', 'platform_admins',
                         'platform_sessions', 'oauth_clients', 'operator_read_tickets', 'admin_identities')
       AND ((v.p = 'DELETE' AND has_table_privilege('tappa_readwrite', c.oid, 'DELETE'))
         OR (v.p <> 'DELETE' AND has_any_column_privilege('tappa_readwrite', c.oid, v.p)));
    IF bad IS NOT NULL THEN
        RAISE EXCEPTION 'scoped-access: tappa_readwrite can write a definer-only table: %', bad;
    END IF;

    -- (3) no UPDATE/DELETE on any table carrying the append-only row guard (§4.3).
    SELECT string_agg(DISTINCT c.relname, ', ')
      INTO bad
      FROM pg_catalog.pg_class c
      JOIN pg_catalog.pg_trigger g ON g.tgrelid = c.oid AND NOT g.tgisinternal
      JOIN pg_catalog.pg_proc p ON p.oid = g.tgfoid
     WHERE c.relnamespace = 'public'::regnamespace
       AND p.proname = 'tappa_forbid_mutation' AND p.pronamespace = 'public'::regnamespace
       AND (has_any_column_privilege('tappa_readwrite', c.oid, 'UPDATE')
         OR has_table_privilege('tappa_readwrite', c.oid, 'DELETE'));
    IF bad IS NOT NULL THEN
        RAISE EXCEPTION 'scoped-access: tappa_readwrite can UPDATE or DELETE an append-only table: %', bad;
    END IF;

    -- (4) tags: no key column for either role, no last_ctr UPDATE, no INSERT, no DELETE.
    SELECT string_agg(r.n || ':' || a.attname || ':' || v.p, ', ')
      INTO bad
      FROM pg_catalog.pg_attribute a
     CROSS JOIN (VALUES ('tappa_readonly'), ('tappa_readwrite')) r(n)
     CROSS JOIN (VALUES ('SELECT'), ('INSERT'), ('UPDATE')) v(p)
     WHERE a.attrelid = 'public.tags'::regclass AND a.attnum > 0 AND NOT a.attisdropped
       AND (a.attname IN ('aes_key_ref', 'app_key_ref') OR (v.p <> 'SELECT' AND a.attname = 'last_ctr')
            OR v.p = 'INSERT')
       AND has_column_privilege(r.n, 'public.tags'::regclass, a.attnum, v.p);
    IF bad IS NOT NULL OR has_table_privilege('tappa_readwrite', 'public.tags'::regclass, 'DELETE') THEN
        RAISE EXCEPTION 'scoped-access: tags is reachable beyond its column list: % (delete=%)', bad,
            has_table_privilege('tappa_readwrite', 'public.tags'::regclass, 'DELETE');
    END IF;

    -- (5) tappa_readonly writes nothing.
    SELECT string_agg(c.relname || ':' || v.p, ', ')
      INTO bad
      FROM pg_catalog.pg_class c
     CROSS JOIN (VALUES ('INSERT'), ('UPDATE'), ('DELETE')) v(p)
     WHERE c.relnamespace = 'public'::regnamespace AND c.relkind IN ('r', 'p')
       AND ((v.p = 'DELETE' AND has_table_privilege('tappa_readonly', c.oid, 'DELETE'))
         OR (v.p <> 'DELETE' AND has_any_column_privilege('tappa_readonly', c.oid, v.p)));
    IF bad IS NOT NULL THEN
        RAISE EXCEPTION 'scoped-access: tappa_readonly can write: %', bad;
    END IF;

    -- (7) no UPDATE of `id` or `tenant_id` anywhere: a row cannot be moved across tenants.
    SELECT string_agg(c.relname || '.' || a.attname, ', ')
      INTO bad
      FROM pg_catalog.pg_class c
      JOIN pg_catalog.pg_attribute a ON a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped
     WHERE c.relnamespace = 'public'::regnamespace AND c.relkind IN ('r', 'p')
       AND a.attname IN ('id', 'tenant_id')
       AND has_column_privilege('tappa_readwrite', c.oid, a.attnum, 'UPDATE');
    IF bad IS NOT NULL THEN
        RAISE EXCEPTION 'scoped-access: tappa_readwrite can UPDATE a key or tenant column: %', bad;
    END IF;

    -- (8) no verb that a RESTRICTIVE policy narrows for everyone else (BYPASSRLS would skip it).
    SELECT string_agg(c.relname || ':' || pol.polname, ', ')
      INTO bad
      FROM pg_catalog.pg_policy pol
      JOIN pg_catalog.pg_class c ON c.oid = pol.polrelid
     WHERE c.relnamespace = 'public'::regnamespace AND NOT pol.polpermissive
       AND ((pol.polcmd IN ('*', 'd') AND has_table_privilege('tappa_readwrite', c.oid, 'DELETE'))
         OR (pol.polcmd IN ('*', 'w') AND has_any_column_privilege('tappa_readwrite', c.oid, 'UPDATE'))
         OR (pol.polcmd IN ('*', 'a') AND has_any_column_privilege('tappa_readwrite', c.oid, 'INSERT')));
    IF bad IS NOT NULL THEN
        RAISE EXCEPTION 'scoped-access: tappa_readwrite holds a verb a RESTRICTIVE policy narrows: %', bad;
    END IF;

    -- (6) no SECURITY DEFINER function in public is executable by either role, whatever path
    -- (PUBLIC included) would have handed it over.
    SELECT string_agg(r.rolname || ':' || p.oid::regprocedure::text, ', ')
      INTO bad
      FROM pg_catalog.pg_proc p
     CROSS JOIN pg_catalog.pg_roles r
     WHERE p.pronamespace = 'public'::regnamespace
       AND p.prosecdef
       AND r.rolname IN ('tappa_readonly', 'tappa_readwrite')
       AND has_function_privilege(r.oid, p.oid, 'EXECUTE');
    IF bad IS NOT NULL THEN
        RAISE EXCEPTION 'scoped-access: these roles can EXECUTE a SECURITY DEFINER function (the doors of ADR 0020/0021/0027/0031 are not theirs): %', bad;
    END IF;

    -- (9) the M17 personal tables: no privilege at all, for either role, ALSO THROUGH A MEMBERSHIP.
    -- has_*_privilege(role, ...) counts only what the role INHERITS: after `GRANT tappa_app TO
    -- tappa_readwrite WITH INHERIT FALSE` every has_* of tappa_readwrite is false, yet `SET ROLE
    -- tappa_app` reaches the table (measured, deploy/README.md on the M17 branch, Q84). So the
    -- privilege is asked of every role in the pg_auth_members chain (via), inherited or not. The
    -- precondition already refuses any membership; this re-measures the result, not the intent.
    WITH RECURSIVE up(member, via) AS (
        SELECT r.oid, r.oid FROM pg_catalog.pg_roles r WHERE r.rolname IN ('tappa_readonly', 'tappa_readwrite')
        UNION
        SELECT up.member, m.roleid FROM up JOIN pg_catalog.pg_auth_members m ON m.member = up.via
    )
    SELECT string_agg(DISTINCT pg_catalog.pg_get_userbyid(up.member) || ' via ' || pg_catalog.pg_get_userbyid(up.via)
                      || ':' || t.name || ':' || v.verb, ', ')
      INTO bad
      FROM up
     CROSS JOIN unnest(withheld) AS t(name)
     CROSS JOIN (VALUES ('SELECT'), ('INSERT'), ('UPDATE'), ('DELETE'), ('TRUNCATE'), ('REFERENCES'), ('TRIGGER'),
                        ('MAINTAIN')) AS v(verb)
     WHERE pg_catalog.to_regclass(t.name) IS NOT NULL
       AND (pg_catalog.has_table_privilege(up.via, pg_catalog.to_regclass(t.name), v.verb)
            OR (v.verb IN ('SELECT', 'INSERT', 'UPDATE', 'REFERENCES')
                AND pg_catalog.has_any_column_privilege(up.via, pg_catalog.to_regclass(t.name), v.verb)));
    IF bad IS NOT NULL THEN
        RAISE EXCEPTION 'scoped-access: tappa_readonly or tappa_readwrite reaches an M17 personal table (00123, 00144, 00182): %', bad;
    END IF;

    -- (10) the scope boundary (Q84): none of the eight writes, for either role, through the same
    -- chain (a membership in tappa_app, tappa_owner or tappa_identitydefiner would lend one).
    WITH RECURSIVE up(member, via) AS (
        SELECT r.oid, r.oid FROM pg_catalog.pg_roles r WHERE r.rolname IN ('tappa_readonly', 'tappa_readwrite')
        UNION
        SELECT up.member, m.roleid FROM up JOIN pg_catalog.pg_auth_members m ON m.member = up.via
    )
    SELECT string_agg(DISTINCT pg_catalog.pg_get_userbyid(up.member) || ' via ' || pg_catalog.pg_get_userbyid(up.via)
                      || ':' || w.name || coalesce('(' || w.col || ')', '') || ':' || w.verb, ', ')
      INTO bad
      FROM up
     CROSS JOIN (VALUES ('public.admin_user_scopes', NULL, 'INSERT'), ('public.admin_user_scopes', NULL, 'UPDATE'),
                        ('public.admin_user_scopes', NULL, 'DELETE'), ('public.admin_users', 'scope_gen', 'UPDATE'),
                        ('public.admin_users', 'scope_mode', 'UPDATE'), ('public.admin_users', 'role', 'UPDATE'),
                        ('public.admin_users', 'role', 'INSERT'), ('public.employees', 'admin_user_id', 'UPDATE'))
                AS w(name, col, verb)
     WHERE pg_catalog.to_regclass(w.name) IS NOT NULL
       AND CASE WHEN w.col IS NULL AND w.verb = 'DELETE'
                     THEN pg_catalog.has_table_privilege(up.via, pg_catalog.to_regclass(w.name), 'DELETE')
                WHEN w.col IS NULL
                     THEN pg_catalog.has_any_column_privilege(up.via, pg_catalog.to_regclass(w.name), w.verb)
                ELSE EXISTS (SELECT 1 FROM pg_catalog.pg_attribute a
                              WHERE a.attrelid = pg_catalog.to_regclass(w.name) AND a.attname = w.col
                                AND a.attnum > 0 AND NOT a.attisdropped
                                AND pg_catalog.has_column_privilege(up.via, a.attrelid, a.attnum, w.verb))
           END;
    IF bad IS NOT NULL THEN
        RAISE EXCEPTION 'scoped-access: tappa_readonly or tappa_readwrite holds a write that widens a manager''s scope (M17-04, Q84): %', bad;
    END IF;

    -- (11) the free-text columns (header): no privilege on the column, for either role, through the same chain
    -- (has_column_privilege counts a table-level grant too); and every OTHER column of the table is readable by both
    -- roles, so the row itself is not withheld by accident.
    WITH RECURSIVE up(member, via) AS (
        SELECT r.oid, r.oid FROM pg_catalog.pg_roles r WHERE r.rolname IN ('tappa_readonly', 'tappa_readwrite')
        UNION
        SELECT up.member, m.roleid FROM up JOIN pg_catalog.pg_auth_members m ON m.member = up.via
    )
    SELECT string_agg(DISTINCT pg_catalog.pg_get_userbyid(up.member) || ' via ' || pg_catalog.pg_get_userbyid(up.via)
                      || ':' || c.relname || '.' || a.attname || ':' || v.verb, ', ')
      INTO bad
      FROM up
     CROSS JOIN (VALUES ('transaction_voids', 'reason'), ('business_deletion_requests', 'confirm_to')) AS f(tab, col)
      JOIN pg_catalog.pg_class c ON c.relname = f.tab AND c.relnamespace = 'public'::regnamespace
      JOIN pg_catalog.pg_attribute a ON a.attrelid = c.oid AND a.attname = f.col AND a.attnum > 0 AND NOT a.attisdropped
     CROSS JOIN (VALUES ('SELECT'), ('INSERT'), ('UPDATE'), ('REFERENCES')) AS v(verb)
     WHERE pg_catalog.has_column_privilege(up.via, c.oid, a.attnum, v.verb);
    IF bad IS NOT NULL THEN
        RAISE EXCEPTION 'scoped-access: tappa_readonly or tappa_readwrite reaches a withheld column (00147, 00185): %', bad;
    END IF;
    SELECT string_agg(r.n || ':' || c.relname || '.' || a.attname, ', ')
      INTO bad
      FROM (VALUES ('transaction_voids', 'reason'), ('business_deletion_requests', 'confirm_to')) AS f(tab, col)
      JOIN pg_catalog.pg_class c ON c.relname = f.tab AND c.relnamespace = 'public'::regnamespace
      JOIN pg_catalog.pg_attribute a ON a.attrelid = c.oid AND a.attname <> f.col AND a.attnum > 0 AND NOT a.attisdropped
     CROSS JOIN (VALUES ('tappa_readonly'), ('tappa_readwrite')) AS r(n)
     WHERE NOT pg_catalog.has_column_privilege(r.n, c.oid, a.attnum, 'SELECT');
    IF bad IS NOT NULL THEN
        RAISE EXCEPTION 'scoped-access: a free-text column''s table lost a column it keeps readable: %', bad;
    END IF;

    -- (12) the erasure job's write (header): neither role updates business_deletion_requests.completed_at, through
    -- the same chain.
    WITH RECURSIVE up(member, via) AS (
        SELECT r.oid, r.oid FROM pg_catalog.pg_roles r WHERE r.rolname IN ('tappa_readonly', 'tappa_readwrite')
        UNION
        SELECT up.member, m.roleid FROM up JOIN pg_catalog.pg_auth_members m ON m.member = up.via
    )
    SELECT string_agg(DISTINCT pg_catalog.pg_get_userbyid(up.member) || ' via ' || pg_catalog.pg_get_userbyid(up.via), ', ')
      INTO bad
      FROM up
      JOIN pg_catalog.pg_attribute a ON a.attrelid = pg_catalog.to_regclass('public.business_deletion_requests')
                                    AND a.attname = 'completed_at' AND a.attnum > 0 AND NOT a.attisdropped
     WHERE pg_catalog.has_column_privilege(up.via, a.attrelid, a.attnum, 'UPDATE');
    IF bad IS NOT NULL THEN
        RAISE EXCEPTION 'scoped-access: a human role can write business_deletion_requests.completed_at, the erasure job''s write (00185): %', bad;
    END IF;
END
$$;
