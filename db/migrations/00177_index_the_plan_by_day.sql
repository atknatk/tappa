-- 00177 -- M17-44 (Kabul 14): the shift plan's period index, planned_shifts_tenant_date_idx (tenant_id, work_date,
-- start_time, id).
--
-- WHAT READS IT. GET /v1/shifts' whole-business read (db/queries/apishifts.sql, ListAPIShiftsPage) walks a business's
-- live slices whose work_date is in a range, in (work_date, start_time, id) order from a position. No index of 00142
-- or 00143 has work_date right after tenant_id: (tenant_id, location_id, work_date) puts an unconstrained location_id
-- between them and (tenant_id, employee_id, work_date) an unconstrained person, so the range was no index condition on
-- columns that equality leads to. Here tenant_id is the equality, work_date the range, and (work_date, start_time, id)
-- the page's order and its cursor's row comparison, so a page reads the page however deep in the plan it is (00056's
-- shape). The pin is internal/handler/api's TestShiftsAPI_TheRangeIsAnIndexCondition, over seeded rows and ANALYZE.
--
-- A FILE OF ITS OWN (CLAUDE.md §6's hot-table rule): its Down takes ACCESS EXCLUSIVE on planned_shifts (DROP INDEX),
-- the table the panel's replace-day writes; kept apart from 00173, no scope walk locks the plan (opAtVersion skips it,
-- no operator object).
--
-- Built inside goose's transaction (not CONCURRENTLY): it takes a SHARE lock on planned_shifts for the build, so a
-- replace-day waits for it; taps never read the plan and do not. lock_timeout bounds only the wait for the lock: once
-- held, the SHARE lock lasts the whole build. No threshold is measured for planned_shifts yet (00054/00056/00059 have
-- theirs in deploy/README.md). The table is append-only and a replace-day rewrites a day under new ids, so it grows
-- faster than the plan; count its rows in production before the deploy, and if the build would hold replace-days for
-- more than a few seconds, a CONCURRENTLY file of its own comes first (deploy/README.md's 00056 rule).
--
-- 🔴 lock_timeout 1 s, THE FIRST STATEMENT (00054's rule, deploy/README.md): behind an open plan write the build gives
-- up with 55P03 instead of queueing every later replace-day behind its SHARE lock
-- (TestShifts00177_GivesUpAfterASecondBehindAnOpenWrite).

-- +goose Up
SET LOCAL lock_timeout = '1s';
CREATE INDEX planned_shifts_tenant_date_idx ON public.planned_shifts (tenant_id, work_date, start_time, id);

-- +goose Down
SET LOCAL lock_timeout = '1s';
DROP INDEX public.planned_shifts_tenant_date_idx;
