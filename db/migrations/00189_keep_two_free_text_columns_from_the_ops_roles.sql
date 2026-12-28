-- 00189 -- Q13, Parti 29 (the coordinator's decision for the USER, 2026-12-28): ADR 0048's two human ops roles,
-- tappa_readonly and tappa_readwrite (BYPASSRLS), do not read transaction_voids.reason (00147, M17-29: a void's free-text
-- reason) or business_deletion_requests.confirm_to (00185, M16-55: a plain e-mail address). Every other column of both
-- tables stays readable to them -- who voided which record and when, and a deletion request's existence, state and dates.
--
-- 🔴 APPLYING THIS IS THE USER'S WORD, NOT A DEPLOY'S (the USER, 2026-12-27: "not now, later"). On a cluster where the roles
-- hold the two tables, this narrows a live privilege. The branch that carries it is kept out of a main merge until the USER
-- says so (deploy/README.md, "Kapsamli erisim (ADR 0048)", (a′)).
--
-- HOW THE ROLES READ THE TWO COLUMNS WITHOUT THIS FILE. Neither 00147 nor 00185 names either role: 00147 takes the table
-- from tappa_app only (REVOKE ALL ... FROM tappa_app, then column grants), 00185 from PUBLIC, tappa_app and tappa_opdefiner.
-- On production deploy/db/scoped-access.sql (run by the operator out of band, 2026-11-17) left a default ACL --
-- ALTER DEFAULT PRIVILEGES FOR ROLE tappa_owner IN SCHEMA public GRANT SELECT ON TABLES TO tappa_readonly, tappa_readwrite
-- -- so every table a migration creates as tappa_owner is born with TABLE-level SELECT for both roles, these two included,
-- and a table-level SELECT covers every column. It stays until the file runs again; a run of a version of the file without
-- its free-text columns part (GRANT SELECT ON ALL TABLES, nothing taken back) hands it back. The file on this branch does
-- withhold the two columns (its header, "THE FREE-TEXT COLUMNS"), but only from the moment someone runs it. This file
-- closes the gap in the deploy's own transaction: 00123, 00144 and 00182 did the same for their tables (a DO block per
-- role, the file's permanent exception beside it).
--
-- WHAT THIS DOES, per role that exists (a cluster without the role -- none today, 01-roles.sql creates both everywhere --
-- skips its half) and per table:
--   * where the role holds TABLE-level SELECT (the default ACL's, or an earlier run of the file's): that SELECT is taken
--     back and given again as a column list of every OTHER column -- the shape the file leaves, so its withheld check
--     (which reads these two tables column by column) passes and its next run converges. The GRANT is never wider than
--     what the role held one statement before; a role that held nothing is given nothing;
--   * every privilege on the column itself -- SELECT, INSERT, UPDATE, REFERENCES -- is taken back (tappa_readwrite may hold
--     a column INSERT or UPDATE copied from tappa_app by an earlier run of the file). Writes on other columns are left as
--     they are: they are the file's to copy, and the file's own postconditions (11) and (12) re-measure them.
-- In development and CI both roles exist and hold nothing on either table (internal/db privCatalogAllowed has no table line
-- for them): every branch is skipped and nothing changes.
--
-- THE SELF-CHECK (00144's; 55000): after the blocks, neither role reaches either column, also through a role membership
-- (scoped-access.sql's postcondition (11) chain), and a role that reads any column of either table reads every other one.
-- Either failure aborts the migration with nothing changed.
--
-- THE DOWN DOES NOT GIVE THE TWO COLUMNS BACK (00061's precedent for a narrowing Down). What it would restore is a BYPASSRLS
-- person's read of a free-text reason and an e-mail address, which the decision withholds and the file withholds again
-- on every run; ADR 0048 gives these roles their privileges from the file alone, and a migration that hands a BYPASSRLS role
-- a withheld column is what privCatalogAllowed's note on these roles exists to catch. The Down asserts the state it leaves
-- instead: the two tables exist, so 00185's and 00147's Downs and this Up can run. goose down + up is a clean cycle because
-- the Up is idempotent (a role holding the column list takes no branch that grants).
--
-- Locks: GRANT and REVOKE write pg_class and pg_attribute rows, not a relation lock on the two tables; lock_timeout is set
-- first all the same (transaction_voids is read on the tap path, M17-52; 00185's rule).

-- +goose Up
SET LOCAL lock_timeout = '1s';

-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_catalog.pg_roles WHERE rolname = 'tappa_readonly') THEN
        IF EXISTS (SELECT 1 FROM pg_catalog.pg_class c CROSS JOIN LATERAL pg_catalog.aclexplode(c.relacl) x
                    WHERE c.oid = 'public.transaction_voids'::pg_catalog.regclass
                      AND x.grantee = 'tappa_readonly'::pg_catalog.regrole AND x.privilege_type = 'SELECT') THEN
            REVOKE SELECT ON public.transaction_voids FROM tappa_readonly;
            GRANT SELECT (id, tenant_id, transaction_id, voided_by, created_at) ON public.transaction_voids TO tappa_readonly;
        END IF;
        REVOKE SELECT (reason), INSERT (reason), UPDATE (reason), REFERENCES (reason) ON public.transaction_voids FROM tappa_readonly;
        IF EXISTS (SELECT 1 FROM pg_catalog.pg_class c CROSS JOIN LATERAL pg_catalog.aclexplode(c.relacl) x
                    WHERE c.oid = 'public.business_deletion_requests'::pg_catalog.regclass
                      AND x.grantee = 'tappa_readonly'::pg_catalog.regrole AND x.privilege_type = 'SELECT') THEN
            REVOKE SELECT ON public.business_deletion_requests FROM tappa_readonly;
            GRANT SELECT (id, tenant_id, requested_by, requested_at, approved_at, completed_at, cancelled_at, confirm_attempts)
                ON public.business_deletion_requests TO tappa_readonly;
        END IF;
        REVOKE SELECT (confirm_to), INSERT (confirm_to), UPDATE (confirm_to), REFERENCES (confirm_to)
            ON public.business_deletion_requests FROM tappa_readonly;
    END IF;
    IF EXISTS (SELECT 1 FROM pg_catalog.pg_roles WHERE rolname = 'tappa_readwrite') THEN
        IF EXISTS (SELECT 1 FROM pg_catalog.pg_class c CROSS JOIN LATERAL pg_catalog.aclexplode(c.relacl) x
                    WHERE c.oid = 'public.transaction_voids'::pg_catalog.regclass
                      AND x.grantee = 'tappa_readwrite'::pg_catalog.regrole AND x.privilege_type = 'SELECT') THEN
            REVOKE SELECT ON public.transaction_voids FROM tappa_readwrite;
            GRANT SELECT (id, tenant_id, transaction_id, voided_by, created_at) ON public.transaction_voids TO tappa_readwrite;
        END IF;
        REVOKE SELECT (reason), INSERT (reason), UPDATE (reason), REFERENCES (reason) ON public.transaction_voids FROM tappa_readwrite;
        IF EXISTS (SELECT 1 FROM pg_catalog.pg_class c CROSS JOIN LATERAL pg_catalog.aclexplode(c.relacl) x
                    WHERE c.oid = 'public.business_deletion_requests'::pg_catalog.regclass
                      AND x.grantee = 'tappa_readwrite'::pg_catalog.regrole AND x.privilege_type = 'SELECT') THEN
            REVOKE SELECT ON public.business_deletion_requests FROM tappa_readwrite;
            GRANT SELECT (id, tenant_id, requested_by, requested_at, approved_at, completed_at, cancelled_at, confirm_attempts)
                ON public.business_deletion_requests TO tappa_readwrite;
        END IF;
        REVOKE SELECT (confirm_to), INSERT (confirm_to), UPDATE (confirm_to), REFERENCES (confirm_to)
            ON public.business_deletion_requests FROM tappa_readwrite;
    END IF;
END
$$;
-- +goose StatementEnd

-- --- the reach, read back (00144's self-check; 55000) ----------------------------------------------------------------
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (
        WITH RECURSIVE up(member, via) AS (
            SELECT r.oid, r.oid FROM pg_catalog.pg_roles r WHERE r.rolname IN ('tappa_readonly', 'tappa_readwrite')
            UNION
            SELECT up.member, m.roleid FROM up JOIN pg_catalog.pg_auth_members m ON m.member = up.via
        )
        SELECT 1
          FROM up
         CROSS JOIN (VALUES ('public.transaction_voids', 'reason'), ('public.business_deletion_requests', 'confirm_to')) AS f(tab, col)
         CROSS JOIN (VALUES ('SELECT'), ('INSERT'), ('UPDATE'), ('REFERENCES')) AS v(verb)
         WHERE pg_catalog.has_column_privilege(up.via, f.tab::pg_catalog.regclass, f.col, v.verb)) THEN
        RAISE EXCEPTION 'migration 00189 (Q13): tappa_readonly or tappa_readwrite reaches transaction_voids.reason or business_deletion_requests.confirm_to -- also through a role membership or a table-level write. Take it back by hand, then migrate again. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF EXISTS (
        SELECT 1
          FROM pg_catalog.pg_roles r
         CROSS JOIN (VALUES ('public.transaction_voids', 'reason'), ('public.business_deletion_requests', 'confirm_to')) AS f(tab, col)
          JOIN pg_catalog.pg_attribute a ON a.attrelid = f.tab::pg_catalog.regclass AND a.attname <> f.col
                                        AND a.attnum > 0 AND NOT a.attisdropped
         WHERE r.rolname IN ('tappa_readonly', 'tappa_readwrite')
           AND pg_catalog.has_any_column_privilege(r.oid, f.tab::pg_catalog.regclass, 'SELECT')
           AND NOT pg_catalog.has_column_privilege(r.oid, a.attrelid, a.attnum, 'SELECT')) THEN
        RAISE EXCEPTION 'migration 00189 (Q13): tappa_readonly or tappa_readwrite reads transaction_voids or business_deletion_requests but not every column besides the withheld one -- a column this file does not list. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

-- +goose Down
-- The two columns are NOT given back (the header says why). The Down asserts the state it leaves: both tables exist, so
-- 00185's and 00147's Downs and this Up can run.
-- +goose StatementBegin
DO $$
BEGIN
    IF pg_catalog.to_regclass('public.transaction_voids') IS NULL
       OR pg_catalog.to_regclass('public.business_deletion_requests') IS NULL THEN
        RAISE EXCEPTION 'migration 00189 Down (Q13): transaction_voids or business_deletion_requests is missing -- the earlier migrations that create them did not run. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd
