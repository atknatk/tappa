-- +goose NO TRANSACTION
-- 00131 -- M17-49: the index of the link 00129 added -- employees_tenant_admin_user_idx on
-- employees (tenant_id, admin_user_id), partial WHERE admin_user_id IS NOT NULL.
--
-- WHAT IT SERVES. The link key's ON DELETE RESTRICT check (a delete of an admin_users row looks for an
-- employee naming it: equality on both columns), and "which employee row is this login linked to"
-- (M17-51's screen). The checks of 00132 and 00133 do not need it: they read the link off the record's own
-- employee row, by its primary key. It
-- is NOT UNIQUE: two rows linked to one login are a warning on the owner's screen, not a refusal (ADR 0037
-- §4, "İki aktif satır aynı yöneticiye bağlanınca uyarı"). Partial: almost every row is NULL and stays out
-- of it; `admin_user_id = $1` implies NOT NULL, so the key check and the reads can use it.
--
-- A FILE OF ITS OWN, CONCURRENTLY, OUTSIDE A TRANSACTION (00070's pattern; CLAUDE.md §6's hot-table rule):
-- employees is read on every tap, and a plain CREATE INDEX holds SHARE on it for the build -- every
-- activation's UPDATE, every panel move would queue behind it. CONCURRENTLY takes SHARE UPDATE EXCLUSIVE,
-- which no DML waits for. No lock_timeout here: the build blocks no request, and in a NO TRANSACTION file a
-- session setting would outlive the statement on goose's pooled connection.
--
-- RE-RUNNABLE: an interrupted CONCURRENTLY build leaves an INVALID index behind, and goose records a NO
-- TRANSACTION file only at its end -- so the Up first drops a leftover of that name (only this file ever
-- makes it) and builds it again.
--
-- THE DOWN DROPS IT WHATEVER THE DATA: the index is not UNIQUE, so taking it away admits no row the schema
-- would refuse (00070's guard was for a UNIQUE index) and loses nothing -- a rebuild gives it back. The Downs
-- that would lose a link (00129) or the refusals that read it (00132, 00133) refuse while one exists; this
-- one is a plain DROP, which keeps the file a pure CONCURRENTLY file (the identity walks skip it --
-- internal/db's aiLaterSkips).

-- +goose Up
DROP INDEX CONCURRENTLY IF EXISTS public.employees_tenant_admin_user_idx;
CREATE INDEX CONCURRENTLY employees_tenant_admin_user_idx ON public.employees (tenant_id, admin_user_id)
    WHERE admin_user_id IS NOT NULL;

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS public.employees_tenant_admin_user_idx;
