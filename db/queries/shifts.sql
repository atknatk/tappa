-- shifts.sql -- the shift plan's write path and its one family of live reads (M17-14; docs/plan/m17-ik.md M17-14,
-- ADR 0052 "M17-12 uygulama notu" and "M17-14 uygulama notu"; migrations 00142, 00143).
--
-- THE LIVE SHAPE. A planned row is live while no 'removed' child names it (00142's choice 1 (d)): every statement
-- here that reads planned_shifts carries NOT EXISTS (SELECT 1 FROM shift_log ... kind = 'removed' AND shift_id =
-- s.id) -- TestShiftPlan00142_EveryPlanReadSkipsTheRemovedRows reads this file.
--
-- TENANT SCOPE (CLAUDE.md §4.5, belt and braces): every statement carries its own tenant_id predicate, and every
-- join restates it in its ON clause, although RLS is on.
--
-- NOTHING HERE DELETES OR UPDATES A ROW: a removal is an INSERT of a 'removed' child (00142: append-only for every
-- role).

-- name: LockPlanPerson :one
-- THE PERSON'S SHIFT-PLAN LOCK, and the facts the write checks about them, in one statement (the pay periods'
-- LockEmployeePayPeriods shape): a person not on this business's roster returns NO ROW and takes no lock. The
-- profile venue is the person's home branch for the scope question (tenant.PersonInScopeTx's rule): only an actor
-- who may read the person is told why a person cannot be planned (M17-14 round 2).
--
-- THE KEY IS NAMESPACED ('shift-plan:' keeps it apart from LockEmployeeForTap's bare "<tenant>:<employee>"): a plan
-- write never waits behind a tap and a tap never waits behind a plan write. Two writes of one person from two
-- units queue here, so the second reads the first's committed rows before it decides (a read-then-write that two
-- units could otherwise pass together).
SELECT e.status,
       e.location_id,
       e.hire_date,
       e.termination_date,
       (pg_advisory_xact_lock(hashtextextended('shift-plan:' || e.tenant_id::text || ':' || e.id::text, 0)) IS NULL)::boolean AS unlocked
FROM employees e
WHERE e.tenant_id = @tenant_id
  AND e.id = @employee_id;

-- name: GetShiftUnit :one
-- The unit a write names: its venue, and -- when a department is named -- the venue that department really sits
-- under (NULL when there is no such department in this business). The writer asks the scope about both venues and
-- refuses a pair whose two halves disagree (00142's named cost (b): the database holds no key for it).
SELECT l.id AS location_id,
       d.location_id AS department_location_id
FROM locations l
LEFT JOIN departments d ON d.tenant_id = l.tenant_id AND d.id = sqlc.narg(department_id)::uuid
WHERE l.tenant_id = @tenant_id
  AND l.id = @location_id;

-- name: ListLivePersonShiftsOnDays :many
-- One person's live rows on the given days, at EVERY unit, with the unit's names: the write's ownership split (a
-- row of the target unit is replaced, any other is kept) and its cross-unit clash (SH-12), whose sentence names
-- the other unit, its date and its time (Q85 (a)). The person × day reader.
SELECT s.id,
       s.location_id,
       s.department_id,
       s.work_date,
       s.start_time,
       s.end_time,
       l.name AS location_name,
       d.name AS department_name
FROM planned_shifts AS s
JOIN locations l ON l.tenant_id = s.tenant_id AND l.id = s.location_id
LEFT JOIN departments d ON d.tenant_id = s.tenant_id AND d.id = s.department_id
WHERE s.tenant_id = @tenant_id
  AND s.employee_id = @employee_id
  AND s.work_date = ANY (@days::date[])
  AND NOT EXISTS (SELECT 1 FROM shift_log AS r WHERE r.tenant_id = s.tenant_id AND r.kind = 'removed' AND r.shift_id = s.id)
ORDER BY s.work_date, s.start_time, s.id;

-- name: ListLiveUnitShiftsInWeek :many
-- One unit's live rows of one week (Monday to Sunday, both inclusive): the unit × week reader -- the grid's (M17-16)
-- and the write's own tests'. A venue unit (no department) is its own unit: a department's rows at the same venue
-- are not its rows.
SELECT s.id,
       s.employee_id,
       s.work_date,
       s.start_time,
       s.end_time,
       s.created_by,
       s.created_at
FROM planned_shifts AS s
WHERE s.tenant_id = @tenant_id
  AND s.location_id = @location_id
  AND s.department_id IS NOT DISTINCT FROM sqlc.narg(department_id)::uuid
  AND s.work_date BETWEEN @monday::date AND @sunday::date
  AND NOT EXISTS (SELECT 1 FROM shift_log AS r WHERE r.tenant_id = s.tenant_id AND r.kind = 'removed' AND r.shift_id = s.id)
ORDER BY s.work_date, s.employee_id, s.start_time, s.id;

-- name: InsertReplaceDaysEntry :one
-- The write's parent log entry (kind replace_days). Its unit is the write's: every child names it again (00142's
-- child belt).
INSERT INTO shift_log (tenant_id, kind, location_id, department_id, created_by)
VALUES (@tenant_id, 'replace_days', @location_id, sqlc.narg(department_id), @created_by)
RETURNING id;

-- name: InsertShiftLogChild :exec
-- A child of a parent entry: 'created' for a row the write inserted, 'removed' for a live row it replaced.
INSERT INTO shift_log (tenant_id, parent_id, kind, location_id, department_id, shift_id, created_by)
VALUES (@tenant_id, @parent_id, @kind, @location_id, sqlc.narg(department_id), @shift_id, @created_by);

-- name: InsertPlannedShift :one
-- One worked slice. THE UNIT PAIR IS CHECKED IN THE STATEMENT (00142's named cost (b); M17-12's hand-over D4): with a
-- department named, the row is written only when that department sits under the venue -- a mismatched pair writes
-- NO ROW, which the writer reads as the pair's refusal. The writer has already refused the pair from
-- GetShiftUnit; this is the belt under it.
INSERT INTO planned_shifts (tenant_id, employee_id, location_id, department_id, work_date, start_time, end_time, created_by)
SELECT @tenant_id::uuid, @employee_id::uuid, @location_id::uuid, sqlc.narg(department_id)::uuid,
       @work_date::date, @start_time::time, @end_time::time, @created_by::uuid
WHERE sqlc.narg(department_id)::uuid IS NULL
   OR EXISTS (SELECT 1 FROM departments AS d
               WHERE d.tenant_id = @tenant_id::uuid
                 AND d.id = sqlc.narg(department_id)::uuid
                 AND d.location_id = @location_id::uuid)
RETURNING id;
