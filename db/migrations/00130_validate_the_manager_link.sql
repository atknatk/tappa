-- 00130 -- M17-49: VALIDATE the link's key 00129 added NOT VALID.
--
-- The hot-table rule (docs/plan/m17-ik.md M17-49; ADR 0037 §10, T148-1: "FK NOT VALID ve VALIDATE ayrı
-- işlemlerde"; CLAUDE.md §6): 00129's ALTER held ACCESS EXCLUSIVE on employees for a catalogue change only.
-- VALIDATE scans the rows under SHARE UPDATE EXCLUSIVE, which taps and panel writes pass through, and takes
-- ROW SHARE on admin_users. Every row was born NULL (00129 wrote no value), so nothing here can fail on data
-- 00129 found; a row linked between the two files was checked by the key at its own write.
--
-- The Down cannot "unvalidate": it puts the key back as 00129 wrote it, NOT VALID (00125's pattern).

-- +goose Up
SET LOCAL lock_timeout = '1s';

ALTER TABLE employees VALIDATE CONSTRAINT employees_admin_user_fk;

-- +goose Down
SET LOCAL lock_timeout = '1s';

ALTER TABLE public.employees
    DROP CONSTRAINT employees_admin_user_fk,
    ADD CONSTRAINT employees_admin_user_fk FOREIGN KEY (admin_user_id, tenant_id)
        REFERENCES public.admin_users (id, tenant_id) ON DELETE RESTRICT NOT VALID;
