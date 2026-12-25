-- THE SHIFT PLAN'S PERIOD READ (M17-44; docs/plan/m17-ik.md M17-44 choices 1, 2, 7, 8 and 12): GET /v1/shifts.
--
-- A page of the business's LIVE planned slices whose work_date is in [from_date, to_date] -- the plan's own calendar
-- days, no zone conversion (choice 1: a slice belongs to the day it starts, shiftplan's rule). A row is live while no
-- shift_log 'removed' child names it (00142; the predicate is shifts.sql's readers' own). Every person with a row is
-- listed, archived or outside the employment window included (choice 3): the read is the plan, not the grid's drawing.
--
-- TWO STATEMENTS, NOT ONE WITH AN OPTIONAL FILTER (choice 8, Kabul 14): an optional `location_id = coalesce(@x, ...)`
-- turns into a filter in a generic plan (CLAUDE.md §6, API-8's measurement), so the venue's read is its own statement
-- and the whole business's is another. The whole business's range is an index condition on planned_shifts_tenant_date_idx
-- (00177: tenant_id, then the page's order); both are measured by EXPLAIN over seeded rows in internal/handler/api's
-- shifts_db_test.go (TestShiftsAPI_TheRangeIsAnIndexCondition).
--
-- THE CURSOR IS A POSITION IN (work_date, start_time, id) ORDER, the bounds bare parameters (§6). The first page passes
-- after_date = from_date, after_start = 00:00 and after_id = the nil uuid: no gen_random_uuid() value is below it, so
-- every row of from_date itself is on the page (manualrecords.sql's rule). A cell rewritten while a reader walks is the
-- next read's (choice 7's named cost).
--
-- 🔴 NOTHING ELSE LEAVES: no created_by, no created_at, no log parent, no contract figure, no label (choice 2). Every
-- table carries an explicit tenant_id predicate on top of RLS (§4.5). There is no peer's row: the slice's person and
-- venue are the business's own (00142's foreign keys), so no holding function is called.
--
-- name: ListAPIShiftsPage :many
SELECT s.id,
       s.employee_id,
       e.external_ref  AS employee_external_ref,
       e.employee_code AS employee_code,
       s.location_id,
       l.external_ref  AS location_external_ref,
       l.name          AS location_name,
       s.department_id,
       d.name          AS department_name,
       s.work_date,
       s.start_time,
       s.end_time
FROM planned_shifts AS s
JOIN employees e
  ON e.tenant_id = @tenant_id
 AND e.id = s.employee_id
JOIN locations l
  ON l.tenant_id = @tenant_id
 AND l.id = s.location_id
LEFT JOIN departments d
       ON d.tenant_id = @tenant_id
      AND d.id = s.department_id
WHERE s.tenant_id = @tenant_id
  AND s.work_date BETWEEN @from_date::date AND @to_date::date
  AND (s.work_date, s.start_time, s.id) > (@after_date::date, @after_start::time, @after_id::uuid)
  AND NOT EXISTS (SELECT 1 FROM shift_log AS r WHERE r.tenant_id = @tenant_id AND r.kind = 'removed' AND r.shift_id = s.id)
ORDER BY s.work_date, s.start_time, s.id
LIMIT @page_size;

-- name: ListAPIShiftsPageAtLocation :many
-- ListAPIShiftsPage for one venue: every unit of it -- the venue unit (department_id NULL) and each of its departments
-- (choice 1). The venue is the one GetLocationIDByExternalRef resolved in the same transaction; an inactive venue is a
-- venue (K-20: `active` is a label).
SELECT s.id,
       s.employee_id,
       e.external_ref  AS employee_external_ref,
       e.employee_code AS employee_code,
       s.location_id,
       l.external_ref  AS location_external_ref,
       l.name          AS location_name,
       s.department_id,
       d.name          AS department_name,
       s.work_date,
       s.start_time,
       s.end_time
FROM planned_shifts AS s
JOIN employees e
  ON e.tenant_id = @tenant_id
 AND e.id = s.employee_id
JOIN locations l
  ON l.tenant_id = @tenant_id
 AND l.id = s.location_id
LEFT JOIN departments d
       ON d.tenant_id = @tenant_id
      AND d.id = s.department_id
WHERE s.tenant_id = @tenant_id
  AND s.location_id = @location_id
  AND s.work_date BETWEEN @from_date::date AND @to_date::date
  AND (s.work_date, s.start_time, s.id) > (@after_date::date, @after_start::time, @after_id::uuid)
  AND NOT EXISTS (SELECT 1 FROM shift_log AS r WHERE r.tenant_id = @tenant_id AND r.kind = 'removed' AND r.shift_id = s.id)
ORDER BY s.work_date, s.start_time, s.id
LIMIT @page_size;
