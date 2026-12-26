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
-- the other unit, its date and its time (Q85 (a)). The person × day reader. location_external_ref is for /v1's clash
-- answer alone (M17-44b choice 8 B8: the other unit's venue by its ref); the panel's sentence names the venue.
SELECT s.id,
       s.location_id,
       s.department_id,
       s.work_date,
       s.start_time,
       s.end_time,
       l.name AS location_name,
       d.name AS department_name,
       l.external_ref AS location_external_ref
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
-- are not its rows. created_by is NULL for a row the connected system wrote through /v1 (00178).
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
-- child belt). The panel's writer is named (the ::uuid keeps it a value: since 00178 the column is nullable, NULL
-- exactly for an 'api' row, whose writer is apishifts.sql's).
INSERT INTO shift_log (tenant_id, kind, location_id, department_id, created_by)
VALUES (@tenant_id, 'replace_days', @location_id, sqlc.narg(department_id), @created_by::uuid)
RETURNING id;

-- name: InsertShiftLogChild :exec
-- A child of a parent entry: 'created' for a row the write inserted, 'removed' for a live row it replaced.
INSERT INTO shift_log (tenant_id, parent_id, kind, location_id, department_id, shift_id, created_by)
VALUES (@tenant_id, @parent_id, @kind, @location_id, sqlc.narg(department_id), @shift_id, @created_by::uuid);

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

-- ---------------------------------------------------------------- the Shifts page (M17-16) --
--
-- THE GRID AND THE LOG ARE READS IN THE REQUEST'S SCOPE (ADR 0052 Ç1, M17-04's rule): the picker's units and the
-- log's entries are filtered by the view INSIDE the statement (the canonical scope predicates of
-- internal/db/scopefilter_test.go); the grid's people and rows are read only for a unit the scope has already allowed
-- (the handler asks permission.Decide(ActShiftRead) on the unit's venue first, the domain reads after it).

-- name: ListShiftUnitsInView :many
-- The units the Shifts picker offers (M17-16; PAGES §A.3): ListPanelUnits' order -- venues by name then id, each
-- venue's own unit first, then its departments by name then id, grouped under their venue -- FILTERED BY THE VIEW IN
-- THE STATEMENT. ListPanelUnits is the unfiltered list and is never drawn (M17-10's hand-over). A department is
-- offered when its venue is in the view (a department always sits under a venue). The two branches are parenthesised
-- for the §4.5 belt, as ListPanelUnits' are; each carries its own tenant_id = @tenant_id.
(SELECT l.id AS location_id, NULL::uuid AS department_id, l.name AS location_name, NULL::text AS department_name
   FROM locations l
  WHERE l.tenant_id = @tenant_id
    AND (sqlc.arg('scope_all')::boolean OR l.id = ANY(sqlc.arg('scope_locations')::uuid[])))
UNION ALL
(SELECT d.location_id, d.id, dl.name, d.name
   FROM departments AS d
   JOIN locations AS dl ON dl.tenant_id = @tenant_id AND dl.id = d.location_id
  WHERE d.tenant_id = @tenant_id
    AND (sqlc.arg('scope_all')::boolean OR d.location_id = ANY(sqlc.arg('scope_locations')::uuid[])))
ORDER BY location_name, location_id, department_name NULLS FIRST, department_id NULLS FIRST;

-- name: ListShiftGridPeople :many
-- The people a unit's grid draws (M17-16): the home staff the grid chose from the dated unit history and the visitors
-- with a live row in the unit that week -- by id, in the grid's order (full_name, then id; HR-REF §2.3). The profile
-- venue (location_id) decides only whether the person's card is linked (the card's own scope reads it, M17-04); the
-- grid's membership is the dated unit's, never the profile's (HR-REF §2.12/2). The contract fields feed the Fixed
-- and Overtime split (M17-13); a visitor whose home is outside the scope is drawn with its name, code and home unit
-- alone (the handler drops the position -- permission.LimitedFields' three fields).
SELECT e.id,
       e.full_name,
       e.employee_code,
       e.location_id,
       p.name                         AS position_name,
       e.fixed_hours::text            AS fixed_hours,
       e.standard_hours_per_day::text AS standard_hours_per_day,
       e.hire_date,
       e.termination_date
FROM employees e
LEFT JOIN positions p ON p.tenant_id = e.tenant_id AND p.id = e.position_id
WHERE e.tenant_id = @tenant_id
  AND e.id = ANY(@ids::uuid[])
ORDER BY e.full_name, e.id;

-- name: ListLivePeopleShiftsInWeek :many
-- The given people's live rows of one week at EVERY unit: the contract split's input (M17-13's Allocate spends the
-- weekly budget home first, then the other units, so a unit's Fixed and Overtime need the person's whole week).
-- Head office's grid alone reads it -- a branch manager's grid draws "Sum" and no split (PAGES §A.10).
SELECT s.employee_id,
       s.location_id,
       s.department_id,
       s.work_date,
       s.start_time,
       s.end_time
FROM planned_shifts AS s
WHERE s.tenant_id = @tenant_id
  AND s.employee_id = ANY(@employee_ids::uuid[])
  AND s.work_date BETWEEN @monday::date AND @sunday::date
  AND NOT EXISTS (SELECT 1 FROM shift_log AS r WHERE r.tenant_id = s.tenant_id AND r.kind = 'removed' AND r.shift_id = s.id)
ORDER BY s.employee_id, s.work_date, s.start_time, s.id;

-- name: ListShiftLogEntries :many
-- The shift log's parent entries in the view (M17-16; HR-REF §2.2, §2.11), newest first, at most @max_entries: the
-- writer's NAME (never an address -- CLAUDE.md §7), the unit's names, and what the entry did as two counts. Every
-- entry belongs to one unit (M17-12), so the view's predicate on its venue is the whole scope rule: no "audit read"
-- act is opened in the matrix. The filters are bare parameters (CLAUDE.md §6): the range is [@from_at, @until_at),
-- the writer and the kind are optional. THE WRITER IS A LEFT JOIN (M17-44b choice 15): an 'api' entry (00178) names
-- no member, so it comes back with no name and its source, and the reader labels it; a writer filter selects members'
-- entries alone.
SELECT g.id,
       g.kind,
       g.location_id,
       g.department_id,
       l.name       AS location_name,
       d.name       AS department_name,
       g.created_by,
       a.full_name  AS created_by_name,
       g.source,
       g.created_at,
       (SELECT count(*) FROM shift_log AS c WHERE c.tenant_id = g.tenant_id AND c.parent_id = g.id AND c.kind = 'created')::int AS created_count,
       (SELECT count(*) FROM shift_log AS c WHERE c.tenant_id = g.tenant_id AND c.parent_id = g.id AND c.kind = 'removed')::int AS removed_count
FROM shift_log AS g
JOIN locations AS l ON l.tenant_id = g.tenant_id AND l.id = g.location_id
LEFT JOIN departments AS d ON d.tenant_id = g.tenant_id AND d.id = g.department_id
LEFT JOIN admin_users AS a ON a.tenant_id = g.tenant_id AND a.id = g.created_by
WHERE g.tenant_id = @tenant_id
  AND g.parent_id IS NULL
  AND (sqlc.arg('scope_all')::boolean OR g.location_id = ANY(sqlc.arg('scope_locations')::uuid[]))
  AND g.created_at >= sqlc.arg('from_at')::timestamptz
  AND g.created_at < sqlc.arg('until_at')::timestamptz
  AND (sqlc.narg('created_by')::uuid IS NULL OR g.created_by = sqlc.narg('created_by')::uuid)
  AND (sqlc.narg('kind')::text IS NULL OR g.kind = sqlc.narg('kind')::text)
ORDER BY g.created_at DESC, g.id DESC
LIMIT sqlc.arg('max_entries')::int;

-- name: ListShiftLogChildren :many
-- The children of the given parent entries (a parent row opens its children, HR-REF §2.11): what each 'created' and
-- 'removed' child names -- the person, the day and the times. A child names its parent's unit (00142's child belt);
-- the view's predicate is restated here anyway. IT READS REMOVED ROWS ON PURPOSE: a 'removed' child's row is the
-- log's own subject, so this statement is history, not the live plan (internal/db plannedShiftWriters names it).
SELECT c.parent_id,
       c.kind,
       s.employee_id,
       e.full_name AS employee_name,
       s.work_date,
       s.start_time,
       s.end_time
FROM shift_log AS c
JOIN planned_shifts AS s ON s.tenant_id = c.tenant_id AND s.id = c.shift_id
JOIN employees AS e ON e.tenant_id = c.tenant_id AND e.id = s.employee_id
WHERE c.tenant_id = @tenant_id
  AND c.parent_id = ANY(@parent_ids::uuid[])
  AND (sqlc.arg('scope_all')::boolean OR c.location_id = ANY(sqlc.arg('scope_locations')::uuid[]))
ORDER BY c.parent_id, c.kind DESC, s.work_date, s.start_time, c.id;

-- name: ListShiftLogWriters :many
-- The log's "User" filter (HR-REF §2.11): the panel members who wrote an entry in the view, by name -- names only.
-- An INNER join on purpose (M17-44b): an 'api' entry (00178) names no member, and a NULL choice could select nothing
-- (ListShiftLogEntries' writer filter is NULL for "every writer"), so the connected system is not offered here.
SELECT DISTINCT a.id, a.full_name
FROM shift_log AS g
JOIN admin_users AS a ON a.tenant_id = g.tenant_id AND a.id = g.created_by
WHERE g.tenant_id = @tenant_id
  AND g.parent_id IS NULL
  AND (sqlc.arg('scope_all')::boolean OR g.location_id = ANY(sqlc.arg('scope_locations')::uuid[]))
ORDER BY a.full_name, a.id;

-- ------------------------------------------------- templates and copying a week (M17-15) --
--
-- A COPY AND A TEMPLATE ARE THE EDITOR'S WRITE REPLAYED (HR-REF §2.10, §2.12/6): their rows are written by
-- InsertPlannedShift and their children by InsertShiftLogChild, under a parent of their own kind. A template is the
-- unit's configuration, not evidence: its slots are written once, by the transaction that writes the template, and
-- never after (the card's D5 hand-over); its one change is its deletion (00142's shift_templates_stamp_the_deletion).

-- name: InsertCopyWeekEntry :one
-- A copy's parent entry (kind copy_week): the unit and the week it was copied from.
INSERT INTO shift_log (tenant_id, kind, location_id, department_id, source_monday, created_by)
VALUES (@tenant_id, 'copy_week', @location_id, sqlc.narg(department_id), @source_monday, @created_by::uuid)
RETURNING id;

-- name: InsertApplyTemplateEntry :one
-- A template application's parent entry (kind apply_template). ITS UNIT IS THE TEMPLATE'S, READ IN THE STATEMENT, AND
-- THE TEMPLATE IS LIVE (the D5 hand-over: an entry names only its own unit's live template) -- a deleted template, or
-- one of another business, writes NO ROW, which the writer reads as the template's absence.
INSERT INTO shift_log (tenant_id, kind, location_id, department_id, template_id, created_by)
SELECT t.tenant_id, 'apply_template', t.location_id, t.department_id, t.id, @created_by::uuid
FROM shift_templates AS t
WHERE t.tenant_id = @tenant_id
  AND t.id = @template_id
  AND t.deleted_at IS NULL
RETURNING id;

-- name: ListLiveUnitShiftsOnDays :many
-- One unit's live rows of the given people on the given days: a bulk write's conflicts (a target day that already
-- holds this unit's row of the person).
SELECT s.employee_id,
       s.work_date
FROM planned_shifts AS s
WHERE s.tenant_id = @tenant_id
  AND s.location_id = @location_id
  AND s.department_id IS NOT DISTINCT FROM sqlc.narg(department_id)::uuid
  AND s.employee_id = ANY (@employee_ids::uuid[])
  AND s.work_date = ANY (@days::date[])
  AND NOT EXISTS (SELECT 1 FROM shift_log AS r WHERE r.tenant_id = s.tenant_id AND r.kind = 'removed' AND r.shift_id = s.id)
ORDER BY s.work_date, s.employee_id;

-- name: GetLiveShiftTemplate :one
-- A live template of this business: its unit, its name and the week it was saved from. Its deletion reads it first,
-- for the unit's scope; the UPDATE then names deleted_at IS NULL again.
SELECT t.id,
       t.location_id,
       t.department_id,
       t.source_monday
FROM shift_templates AS t
WHERE t.tenant_id = @tenant_id
  AND t.id = @id
  AND t.deleted_at IS NULL;

-- name: LockLiveShiftTemplate :one
-- GetLiveShiftTemplate for its application: FOR SHARE holds the row against a deletion until the application commits,
-- so a template is never applied after its deletion has committed (tappa_app's UPDATE (deleted_by) is the privilege
-- FOR SHARE needs).
SELECT t.id,
       t.location_id,
       t.department_id,
       t.source_monday
FROM shift_templates AS t
WHERE t.tenant_id = @tenant_id
  AND t.id = @id
  AND t.deleted_at IS NULL
FOR SHARE;

-- name: ListShiftTemplateSlots :many
-- A template's slots, by person, day and start (a code slot after the worked ones of its day).
SELECT s.employee_id,
       s.day_offset,
       s.start_time,
       s.end_time,
       s.off_code
FROM shift_template_slots AS s
WHERE s.tenant_id = @tenant_id
  AND s.template_id = @template_id
ORDER BY s.employee_id, s.day_offset, s.start_time NULLS LAST, s.id;

-- name: ListLiveShiftTemplates :many
-- A unit's live templates (PAGES §A.7.4, §A.14/10): the name, the week it was saved from and its worked and label
-- slots, by name.
SELECT t.id,
       t.name,
       t.source_monday,
       (SELECT count(*) FROM shift_template_slots AS s WHERE s.tenant_id = t.tenant_id AND s.template_id = t.id AND s.off_code IS NULL)::int AS worked_slots,
       (SELECT count(*) FROM shift_template_slots AS s WHERE s.tenant_id = t.tenant_id AND s.template_id = t.id AND s.off_code IS NOT NULL)::int AS label_slots
FROM shift_templates AS t
WHERE t.tenant_id = @tenant_id
  AND t.location_id = @location_id
  AND t.department_id IS NOT DISTINCT FROM sqlc.narg(department_id)::uuid
  AND t.deleted_at IS NULL
ORDER BY lower(t.name), t.id;

-- name: InsertShiftTemplate :one
-- A template. Its name is unique among the unit's live templates whatever the case (shift_templates_live_name_key):
-- a duplicate is 23505 on that index, which the writer answers 409.
INSERT INTO shift_templates (tenant_id, location_id, department_id, name, source_monday, created_by)
VALUES (@tenant_id, @location_id, sqlc.narg(department_id), @name, @source_monday, @created_by)
RETURNING id;

-- name: InsertShiftTemplateSlot :exec
-- One slot of a template, in the transaction that wrote the template (its only writer: SaveTemplate).
INSERT INTO shift_template_slots (tenant_id, template_id, employee_id, day_offset, start_time, end_time, off_code)
VALUES (@tenant_id, @template_id, @employee_id, @day_offset, sqlc.narg(start_time), sqlc.narg(end_time), sqlc.narg(off_code));

-- name: DeleteShiftTemplate :one
-- A template's soft deletion: its one change (00142's trigger stamps deleted_at). A template already deleted writes no
-- row.
UPDATE shift_templates
SET deleted_by = @deleted_by
WHERE tenant_id = @tenant_id
  AND id = @id
  AND deleted_at IS NULL
RETURNING id;

-- name: SearchCoverPeople :many
-- The Add Employee modal's cover search (M17-17; PAGES §A.7.2, HR-REF §1.2.11's exception): the business's people
-- whose name, code or department name contains the query, case-insensitive, at most 20, the grid's own people left out
-- (@exclude). ONLY THE THREE LIMITED FIELDS (permission.LimitedFields): the name, the code and the department's name --
-- no position, no address, no personal-details table, no card. The pattern arrives escaped (the caller's
-- shifts.coverPattern: a backslash, % and _ are literal), and the ESCAPE clause names the escape character. An
-- archived person is not offered: the write would refuse them.
SELECT e.id,
       e.full_name,
       e.employee_code,
       d.name AS department_name
FROM employees e
LEFT JOIN departments d ON d.tenant_id = e.tenant_id AND d.id = e.department_id
WHERE e.tenant_id = @tenant_id
  AND e.status <> 'deactivated'
  AND NOT (e.id = ANY (@exclude::uuid[]))
  AND (e.full_name ILIKE @pattern::text ESCAPE '\'
       OR e.employee_code ILIKE @pattern::text ESCAPE '\'
       OR d.name ILIKE @pattern::text ESCAPE '\')
ORDER BY e.full_name, e.id
LIMIT 20;
