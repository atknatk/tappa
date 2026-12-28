-- THE SHIFT PLAN'S PERIOD READ (M17-44; docs/plan/m17-ik.md M17-44 choices 1, 2, 7, 8 and 12): GET /v1/shifts.
--
-- A page of the business's LIVE planned slices whose work_date is in [from_date, to_date] -- the plan's own calendar
-- days, no zone conversion (choice 1: a slice belongs to the day it starts, shiftplan's rule). A row is live while no
-- shift_log 'removed' child names it (00142; the predicate is shifts.sql's readers' own). Every person with a row is
-- listed, archived or outside the employment window included (choice 3): the read is the plan, not the grid's drawing.
--
-- ONE STATEMENT, THE VENUE OPTIONAL (choice 8, Kabul 14; karar (koordinatör yetkisiyle, 2026-12-25)): location_id NULL
-- reads the whole business, a uuid reads that venue -- every unit of it, the venue unit (department_id NULL) and each of
-- its departments (choice 1); the venue is the one GetLocationIDByExternalRef resolved in the same transaction, and an
-- inactive venue is a venue (K-20: `active` is a label). The venue is written `IS NULL OR`, not coalesce: measured by
-- EXPLAIN over seeded rows against two statements and coalesce (internal/handler/api's shifts_db_test.go,
-- TestShiftsAPI_TheRangeIsAnIndexCondition; CI run 51745142781), all three kept the range an index condition in every
-- plan, IS NULL OR read the two statements' buffers in every plan and coalesce more in the business's custom plan. Only
-- the venue is optional: the range and the cursor stay bare parameters (CLAUDE.md §6), and the whole business's range is
-- an index condition on planned_shifts_tenant_date_idx (00174: tenant_id, then the page's order). The venue itself is
-- a filter in every measured plan (the card's named cost).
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
  AND (sqlc.narg('location_id')::uuid IS NULL OR s.location_id = sqlc.narg('location_id')::uuid)
  AND s.work_date BETWEEN @from_date::date AND @to_date::date
  AND (s.work_date, s.start_time, s.id) > (@after_date::date, @after_start::time, @after_id::uuid)
  AND NOT EXISTS (SELECT 1 FROM shift_log AS r WHERE r.tenant_id = @tenant_id AND r.kind = 'removed' AND r.shift_id = s.id)
ORDER BY s.work_date, s.start_time, s.id
LIMIT @page_size;


-- ---------------------------------------------- the plan write from the API (M17-44b) --
--
-- THE CONNECTED SYSTEM'S REPLACE-DAY (docs/plan/m17-ik.md M17-44b choices 3, 4; migration 00178): the panel's three
-- statements (shifts.sql's InsertReplaceDaysEntry, InsertShiftLogChild, InsertPlannedShift) with NO WRITER. They run
-- only inside the /v1 runner's transaction (internal/apikey's Writes marks it 'api'), so every row's source DEFAULT is
-- 'api' and 00178's CHECK takes the NULL writer; in an unmarked transaction the same rows are 'panel' with no writer,
-- which the CHECK refuses. 00178's closure belt refuses them at a business that is not connected. §4.5: tenant_id is
-- named in every statement and every subquery.

-- name: InsertAPIReplaceDaysEntry :one
-- The API write's parent entry (kind replace_days): its unit is the write's; every child names it again (00142's
-- child belt -- its writer comparison holds NULL against NULL).
INSERT INTO shift_log (tenant_id, kind, location_id, department_id)
VALUES (@tenant_id, 'replace_days', @location_id, sqlc.narg(department_id))
RETURNING id;

-- name: InsertAPIShiftLogChild :exec
-- A child of the API write's parent: 'created' for a slice it inserted, 'removed' for a live slice it replaced.
INSERT INTO shift_log (tenant_id, parent_id, kind, location_id, department_id, shift_id)
VALUES (@tenant_id, @parent_id, @kind, @location_id, sqlc.narg(department_id), @shift_id);

-- name: InsertAPIPlannedShift :one
-- One worked slice from the connected system. THE UNIT PAIR IS CHECKED IN THE STATEMENT, as the panel's
-- InsertPlannedShift does: with a department named, the row is written only when that department sits under the
-- venue -- a mismatched pair writes NO ROW.
INSERT INTO planned_shifts (tenant_id, employee_id, location_id, department_id, work_date, start_time, end_time)
SELECT @tenant_id::uuid, @employee_id::uuid, @location_id::uuid, sqlc.narg(department_id)::uuid,
       @work_date::date, @start_time::time, @end_time::time
WHERE sqlc.narg(department_id)::uuid IS NULL
   OR EXISTS (SELECT 1 FROM departments AS d
               WHERE d.tenant_id = @tenant_id::uuid
                 AND d.id = sqlc.narg(department_id)::uuid
                 AND d.location_id = @location_id::uuid)
RETURNING id;

-- name: ListAPIShiftsOfEntry :many
-- The rows one API write created -- its parent entry's 'created' children -- in ListAPIShiftsPage's columns and order:
-- PUT /v1/employees/{ref}/shifts' answer and its replay's (M17-44b choice 9, O1: the runner stores the parent's id
-- alone). IT READS REPLACED ROWS ON PURPOSE: a later write may have removed a row this entry created, and the replay
-- answers what the write did (Kabul 11) -- so this is the entry's history, never the live plan (internal/db's
-- plannedShiftWriters names it). Only an API entry answers (kind replace_days, source 'api'); a panel entry's id
-- answers no row. §4.5: tenant_id in every join and the WHERE.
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
FROM shift_log AS g
JOIN shift_log AS c
  ON c.tenant_id = @tenant_id
 AND c.parent_id = g.id
 AND c.kind = 'created'
JOIN planned_shifts AS s
  ON s.tenant_id = @tenant_id
 AND s.id = c.shift_id
JOIN employees e
  ON e.tenant_id = @tenant_id
 AND e.id = s.employee_id
JOIN locations l
  ON l.tenant_id = @tenant_id
 AND l.id = s.location_id
LEFT JOIN departments d
       ON d.tenant_id = @tenant_id
      AND d.id = s.department_id
WHERE g.tenant_id = @tenant_id
  AND g.id = @entry_id
  AND g.kind = 'replace_days'
  AND g.source = 'api'
ORDER BY s.work_date, s.start_time, s.id;
