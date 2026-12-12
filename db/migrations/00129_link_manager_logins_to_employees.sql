-- 00129 -- M17-49 (ADR 0037 §4 and §10's T148-1; docs/plan/m17-ik.md M17-49): the link between a panel
-- login and the employee row of the same person -- employees.admin_user_id.
--
-- NORMATIVE SOURCES: docs/adr/0037-yonetici-kendi-kaydina-karar-veremez.md §4 ("Bağ"), §5, §7; the M17-49
-- card (the hot-table rule: a file of its own, lock_timeout first, the key NOT VALID and its VALIDATE in
-- another transaction -- 00130 -- and the index CONCURRENTLY -- 00131, 00070's pattern); CLAUDE.md §6.
--
-- THE COLUMN. admin_user_id uuid NULL: NULL is "no link" -- every row today, and every row of a business
-- whose owner never links one. A link names an admin_users row OF THE SAME BUSINESS: the composite key
-- (admin_user_id, tenant_id) -> admin_users (id, tenant_id), so a cross-tenant link is refused by the key
-- itself (TestManagerLink00129_ACrossTenantLinkIsRefusedByTheKey). ON DELETE RESTRICT: a linked membership
-- row cannot be deleted from under its employee row (no product path deletes an admin_users row; the key
-- says so for every role).
--
-- WHO MAY WRITE IT. tappa_app holds table-level SELECT, INSERT and UPDATE on employees (00003), so the new
-- column is readable and writable to it the moment it exists -- by PostgreSQL's rule a table-level grant
-- covers every column, and no column REVOKE can take one column back out of it. Narrowing it would mean
-- rebuilding employees' grants as column lists, which ADR 0037 §4 weighed and refused ("Definer ve sütun
-- listesi önermiyorum": no gain against a compromised tappa_app -- Threat 1 of §5 -- and a new exception of
-- §4.5). The link's writers are pinned in the binary instead (ADR 0037 §4: the owner's link statement and
-- the carry on CreateEmployee; their scan test is M17-51's, T148-4) and every change of the value leaves a
-- database trail (00132's two triggers). Today NO statement writes the column: M17-49 ships the column, the
-- trail and the refusals; the link screen is M17-51's.
--
-- WHO MAY NOT. The product's other roles that read employees hold COLUMN grants on it only
-- (internal/db/privcatalog_test.go's `column employees` lines), so they reach none of the new column. The check at the end of the Up names the product's four definer/writer roles
-- and PUBLIC (00127's list and reason -- named roles, not "every role but"; the operator's two roles are
-- not named here, 00122's reason: a migration that names them is an operator migration for opAtVersion).
--
-- 🔴 lock_timeout 1 s, THE FIRST STATEMENT of the Up and of the Down (00054's rule): ADD COLUMN takes ACCESS
-- EXCLUSIVE on employees, which every tap reads, and the key's NOT VALID addition SHARE ROW EXCLUSIVE on
-- admin_users, which every panel request reads. Behind a long reader the file gives up with 55P03 instead of
-- queueing every tap behind its lock. A nullable column with no DEFAULT is a catalogue change (no rewrite);
-- NOT VALID keeps the key off the rows under that lock (00130 validates under SHARE UPDATE EXCLUSIVE).

-- +goose Up
SET LOCAL lock_timeout = '1s';

-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_catalog.pg_attribute a
                WHERE a.attrelid = 'public.employees'::pg_catalog.regclass AND a.attname = 'admin_user_id'
                  AND NOT a.attisdropped) THEN
        RAISE EXCEPTION 'migration 00129 (M17-49) adds employees.admin_user_id, and it is already there. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

ALTER TABLE employees
    ADD COLUMN admin_user_id uuid,
    ADD CONSTRAINT employees_admin_user_fk FOREIGN KEY (admin_user_id, tenant_id)
        REFERENCES admin_users (id, tenant_id) ON DELETE RESTRICT NOT VALID;

-- tappa_app reads and writes the column through its table-level grant (above); PUBLIC and the product's
-- four definer/writer roles reach nothing of it -- also through a role membership (has_column_privilege
-- reads the effective privilege).
-- +goose StatementBegin
DO $$
BEGIN
    IF NOT (pg_catalog.has_column_privilege('tappa_app', 'public.employees', 'admin_user_id', 'SELECT')
            AND pg_catalog.has_column_privilege('tappa_app', 'public.employees', 'admin_user_id', 'INSERT')
            AND pg_catalog.has_column_privilege('tappa_app', 'public.employees', 'admin_user_id', 'UPDATE'))
       OR EXISTS (SELECT 1 FROM (VALUES ('SELECT'), ('INSERT'), ('UPDATE'), ('REFERENCES')) AS v(verb)
                   WHERE pg_catalog.has_column_privilege('public', 'public.employees', 'admin_user_id', v.verb))
       OR EXISTS (SELECT 1 FROM pg_catalog.pg_roles AS r, (VALUES ('SELECT'), ('INSERT'), ('UPDATE'), ('REFERENCES')) AS v(verb)
                   WHERE r.rolname IN ('tappa_resolver', 'tappa_identitydefiner', 'tappa_holdingdefiner', 'tappa_feedwriter')
                     AND pg_catalog.has_column_privilege(r.oid, 'public.employees'::pg_catalog.regclass, 'admin_user_id', v.verb)) THEN
        RAISE EXCEPTION 'migration 00129 (M17-49): tappa_app must read, insert and update employees.admin_user_id (its table-level grant), and PUBLIC, tappa_resolver, tappa_identitydefiner, tappa_holdingdefiner and tappa_feedwriter may hold no privilege on it -- also through a role membership. Fix it by hand, then migrate again. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

-- +goose Down
-- 🔴 A DOWN OVER A LINK REFUSES: a link is the owner's decision (ADR 0037 §9 question 3) and nothing could
-- write it back; while one exists, the guards that read it (00132, 00133) stay too -- their Downs refuse
-- the same way, so `goose down` stops at the first of them and changes nothing. Locked first: the column
-- drop takes ACCESS EXCLUSIVE on employees and the key's drop on admin_users; only a role that sees every
-- row may judge "no link" (00082's guard).
SET LOCAL lock_timeout = '1s';

LOCK TABLE public.employees, public.admin_users IN ACCESS EXCLUSIVE MODE;

-- +goose StatementBegin
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_roles
                    WHERE rolname = current_user AND (rolsuper OR rolbypassrls)) THEN
        RAISE EXCEPTION 'migration 00129 Down: the running role is neither superuser nor BYPASSRLS; under FORCE ROW LEVEL SECURITY it would see no employee and drop a link unseen. Run the migrations as tappa_owner. Nothing was changed.'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
    IF EXISTS (SELECT 1 FROM public.employees WHERE admin_user_id IS NOT NULL) THEN
        RAISE EXCEPTION 'migration 00129 Down: an employee row is linked to a manager login; dropping the column would lose the link and the refusals that read it. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

-- The key goes with its column.
ALTER TABLE public.employees DROP COLUMN admin_user_id;
