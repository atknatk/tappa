-- businessday.sql -- the DATED business day (M17-28; ADR 0052 K2; migration 00160): a person's history and
-- exceptions, the cascade's tier histories, and the one narrowed read the tap path and the panel resolve from.
--
-- THE RESOLVER IS GO'S (internal/domain/businessday): exception › person history › department › branch › business ›
-- the system default, each a workweek.Resolve over its own rows. These statements only NARROW the rows; none picks a
-- winner. The branch and the department are the person's UNIT ON THE DAY (employee_unit_assignments, M17-08), not the
-- profile (M17-28 choice 4; Q100 (a)).

-- name: ListBusinessDayRows :many
-- Every row the resolver needs to answer the person's cutoff on each day of [@from_day, @through_day] (the tap path's
-- window and the panel's), in ONE statement so the tap opens no second error path (M17-28 choice 7):
--
--   kind 'tenant' | 'location' | 'department'   the tier rows (day_cutoff_tier_history) of the business and of every
--                                                venue and department the person's units name in the window
--   kind 'person'                                the person's own history (employee_day_cutoff_history)
--   kind 'exception'                             the person's exceptions on a day of the window (effective_from = the day)
--   kind 'unit'                                  the person's unit assignments (location_id, department_id)
--
-- THE NARROWING, per dated subject: the rows that start in (@from_day, @through_day] and every row that starts on the
-- latest start at or before @from_day (ties included -- the resolver breaks them by created_at and id). A row starting
-- earlier can never be the latest start on a day of the window, so nothing the resolver would choose is dropped; the walk
-- test proves the narrowed answer equals the full one on every seed person and day.
--
-- The first branch fixes the column types (sqlc reads them there): its key columns and its cutoff are nullable.
--
-- TENANT SCOPE (section 4.5, belt + braces): every branch names @tenant_id beside RLS; the indexes of 00127 and 00160 lead
-- with it.
WITH units AS (
    SELECT a.id, a.location_id, a.department_id, a.effective_from, a.created_at
    FROM employee_unit_assignments AS a
    WHERE a.tenant_id = @tenant_id
      AND a.employee_id = @employee_id
      -- The FIRST-WRITTEN row too, wherever it starts (businessday.UnitOn, the M17-28 review's B5 and its re-review's
      -- LOW): a day before every start resolves to it -- the smallest created_at, then the smallest id. When a row starts
      -- at or before @from_day every day of the window resolves without it, and it is read only when it can be chosen.
      AND (a.effective_from <= @through_day::date
           OR a.id = (SELECT x.id FROM employee_unit_assignments AS x
                      WHERE x.tenant_id = @tenant_id AND x.employee_id = @employee_id
                      ORDER BY x.created_at, x.id LIMIT 1))
      AND a.effective_from >= coalesce((SELECT max(x.effective_from) FROM employee_unit_assignments AS x
                                         WHERE x.tenant_id = @tenant_id AND x.employee_id = @employee_id
                                           AND x.effective_from <= @from_day::date), '-infinity'::date)
)
SELECT h.level AS kind, h.location_id, h.department_id, h.effective_from, h.day_cutoff, h.created_at, h.id
FROM day_cutoff_tier_history AS h
WHERE h.tenant_id = @tenant_id
  AND h.effective_from <= @through_day::date
  AND (h.level = 'tenant'
       OR (h.level = 'location' AND h.location_id IN (SELECT u.location_id FROM units AS u))
       OR (h.level = 'department' AND h.department_id IN (SELECT u.department_id FROM units AS u)))
  AND h.effective_from >= coalesce((SELECT max(x.effective_from) FROM day_cutoff_tier_history AS x
                                     WHERE x.tenant_id = h.tenant_id
                                       AND x.level = h.level
                                       AND x.location_id IS NOT DISTINCT FROM h.location_id
                                       AND x.department_id IS NOT DISTINCT FROM h.department_id
                                       AND x.effective_from <= @from_day::date), '-infinity'::date)
UNION ALL
SELECT 'person'::text, NULL::uuid, NULL::uuid, p.effective_from, p.day_cutoff, p.created_at, p.id
FROM employee_day_cutoff_history AS p
WHERE p.tenant_id = @tenant_id
  AND p.employee_id = @employee_id
  AND p.effective_from <= @through_day::date
  AND p.effective_from >= coalesce((SELECT max(x.effective_from) FROM employee_day_cutoff_history AS x
                                     WHERE x.tenant_id = @tenant_id AND x.employee_id = @employee_id
                                       AND x.effective_from <= @from_day::date), '-infinity'::date)
UNION ALL
SELECT 'exception'::text, NULL::uuid, NULL::uuid, e.day, e.day_cutoff, e.created_at, e.id
FROM employee_day_cutoff_exceptions AS e
WHERE e.tenant_id = @tenant_id
  AND e.employee_id = @employee_id
  AND e.day >= @from_day::date
  AND e.day <= @through_day::date
UNION ALL
SELECT 'unit'::text, u.location_id, u.department_id, u.effective_from, NULL::time, u.created_at, u.id
FROM units AS u;

-- name: ListBusinessDayRowsOfPeople :many
-- ListBusinessDayRows for a SET of people in one statement (the single path's cutoffs, ledger.ParityCutoffs): the same
-- rows, the same narrowing, per person -- each person's units, own history and exceptions are narrowed by that person's
-- own starts (the correlated subqueries name the row's employee_id). A tier row ('tenant' | 'location' | 'department')
-- carries no person: it is read once for every venue and department any person's units name, and the caller hands each
-- person only the subjects their own units name (dayread.ReadPeople), so each person's facts are ListBusinessDayRows'.
--
-- THE PERSON SET IS THE CALLER'S (@employee_ids) and the statement carries no view: like the overtime readers, a caller
-- hands it only people it may read (the M17-41 audit's named cost).
--
-- TENANT SCOPE (section 4.5, belt + braces): every table it touches, every subquery included, names @tenant_id beside
-- RLS; the indexes of 00127 and 00160 lead with it.
WITH units AS (
    SELECT a.employee_id, a.id, a.location_id, a.department_id, a.effective_from, a.created_at
    FROM employee_unit_assignments AS a
    WHERE a.tenant_id = @tenant_id
      AND a.employee_id = ANY(@employee_ids::uuid[])
      AND (a.effective_from <= @through_day::date
           OR a.id = (SELECT x.id FROM employee_unit_assignments AS x
                      WHERE x.tenant_id = @tenant_id AND x.employee_id = a.employee_id
                      ORDER BY x.created_at, x.id LIMIT 1))
      AND a.effective_from >= coalesce((SELECT max(x.effective_from) FROM employee_unit_assignments AS x
                                         WHERE x.tenant_id = @tenant_id AND x.employee_id = a.employee_id
                                           AND x.effective_from <= @from_day::date), '-infinity'::date)
)
SELECT h.level AS kind, NULL::uuid AS employee_id, h.location_id, h.department_id, h.effective_from, h.day_cutoff,
       h.created_at, h.id
FROM day_cutoff_tier_history AS h
WHERE h.tenant_id = @tenant_id
  AND h.effective_from <= @through_day::date
  AND (h.level = 'tenant'
       OR (h.level = 'location' AND h.location_id IN (SELECT u.location_id FROM units AS u))
       OR (h.level = 'department' AND h.department_id IN (SELECT u.department_id FROM units AS u)))
  AND h.effective_from >= coalesce((SELECT max(x.effective_from) FROM day_cutoff_tier_history AS x
                                     WHERE x.tenant_id = @tenant_id
                                       AND x.level = h.level
                                       AND x.location_id IS NOT DISTINCT FROM h.location_id
                                       AND x.department_id IS NOT DISTINCT FROM h.department_id
                                       AND x.effective_from <= @from_day::date), '-infinity'::date)
UNION ALL
SELECT 'person'::text, p.employee_id, NULL::uuid, NULL::uuid, p.effective_from, p.day_cutoff, p.created_at, p.id
FROM employee_day_cutoff_history AS p
WHERE p.tenant_id = @tenant_id
  AND p.employee_id = ANY(@employee_ids::uuid[])
  AND p.effective_from <= @through_day::date
  AND p.effective_from >= coalesce((SELECT max(x.effective_from) FROM employee_day_cutoff_history AS x
                                     WHERE x.tenant_id = @tenant_id AND x.employee_id = p.employee_id
                                       AND x.effective_from <= @from_day::date), '-infinity'::date)
UNION ALL
SELECT 'exception'::text, e.employee_id, NULL::uuid, NULL::uuid, e.day, e.day_cutoff, e.created_at, e.id
FROM employee_day_cutoff_exceptions AS e
WHERE e.tenant_id = @tenant_id
  AND e.employee_id = ANY(@employee_ids::uuid[])
  AND e.day >= @from_day::date
  AND e.day <= @through_day::date
UNION ALL
SELECT 'unit'::text, u.employee_id, u.location_id, u.department_id, u.effective_from, NULL::time, u.created_at, u.id
FROM units AS u;

-- name: ListDayCutoffWorldRows :many
-- The business-day screen's world on ONE day, @as_of (today in the business's zone): every row the resolver needs to
-- answer every person's cutoff that day, for the whole business in one statement (the M17-28 review's B2 and B4). The
-- review, its heirs, the person card, the move preview and Set's "the value is already this" read the dated rows
-- through it, as the tap does, not the 00064 columns (their mirror):
--
--   kind 'tenant' | 'location' | 'department'   every tier row starting on or before @as_of
--   kind 'person'                                every person's history row starting on or before @as_of
--   kind 'unit'                                  EVERY unit row, later ones too: a day before a person's first row
--                                                reads the earliest (businessday.UnitOn, B5)
--
-- @employee_id narrows the person and unit rows to one person (the person level's read); NULL reads everybody. The
-- resolver picks; this statement only reads.
--
-- TENANT SCOPE (section 4.5, belt + braces): every branch names @tenant_id beside RLS; the indexes of 00127 and 00160 lead
-- with it. Every branch's row is r: the belt scan reads a UNION as one statement and its first table's alias as the
-- subject every WHERE binds (internal/domain/tenant's TestStaffQueries_CarryAnExplicitTenantPredicate).
SELECT r.level AS kind, NULL::uuid AS employee_id, r.location_id, r.department_id, r.effective_from, r.day_cutoff,
       r.created_at, r.id
FROM day_cutoff_tier_history AS r
WHERE r.tenant_id = @tenant_id
  AND r.effective_from <= @as_of::date
UNION ALL
SELECT 'person'::text, r.employee_id, NULL::uuid, NULL::uuid, r.effective_from, r.day_cutoff, r.created_at, r.id
FROM employee_day_cutoff_history AS r
WHERE r.tenant_id = @tenant_id
  AND r.effective_from <= @as_of::date
  AND (sqlc.narg('employee_id')::uuid IS NULL OR r.employee_id = sqlc.narg('employee_id')::uuid)
UNION ALL
SELECT 'unit'::text, r.employee_id, r.location_id, r.department_id, r.effective_from, NULL::time, r.created_at, r.id
FROM employee_unit_assignments AS r
WHERE r.tenant_id = @tenant_id
  AND (sqlc.narg('employee_id')::uuid IS NULL OR r.employee_id = sqlc.narg('employee_id')::uuid);

-- name: ListEmployeeDayCutoffHistory :many
-- A person's whole history, oldest start first: the writer's reach (the next break after a day) and its "the value is
-- already this" check read it in the write's transaction (M17-28 choices 2 and 9).
SELECT h.id, h.effective_from, h.day_cutoff, h.source, h.created_by, h.created_at
FROM employee_day_cutoff_history AS h
WHERE h.tenant_id = @tenant_id
  AND h.employee_id = @employee_id
ORDER BY h.effective_from, h.created_at, h.id;

-- name: ListEmployeeDayCutoffExceptionsOn :many
-- The exception rows of one person's one day; the newest is in force (the resolver's rule).
SELECT e.id, e.day, e.day_cutoff, e.created_by, e.created_at
FROM employee_day_cutoff_exceptions AS e
WHERE e.tenant_id = @tenant_id
  AND e.employee_id = @employee_id
  AND e.day = @day::date
ORDER BY e.created_at, e.id;

-- name: ListDayCutoffTierHistory :many
-- One tier subject's whole history, oldest start first: the business (@level 'tenant', both keys NULL), a venue or a
-- department. The tier writer's reach and its same-value check read it.
SELECT h.id, h.effective_from, h.day_cutoff, h.source, h.created_by, h.created_at
FROM day_cutoff_tier_history AS h
WHERE h.tenant_id = @tenant_id
  AND h.level = @level
  AND h.location_id IS NOT DISTINCT FROM sqlc.narg('location_id')::uuid
  AND h.department_id IS NOT DISTINCT FROM sqlc.narg('department_id')::uuid
ORDER BY h.effective_from, h.created_at, h.id;

-- name: InsertEmployeeDayCutoffHistory :one
-- A person's value from @effective_from (NULL = back to the cascade). source and created_at are the database's; 00160's
-- belts check the writer is the transaction's actor and not the person's own linked manager login.
INSERT INTO employee_day_cutoff_history (tenant_id, employee_id, effective_from, day_cutoff, created_by)
VALUES (@tenant_id, @employee_id, @effective_from::date, sqlc.narg('day_cutoff')::time, @created_by)
RETURNING id, created_at;

-- name: InsertEmployeeDayCutoffException :one
-- One day's exception (NULL = the exception withdrawn: a tombstone).
INSERT INTO employee_day_cutoff_exceptions (tenant_id, employee_id, day, day_cutoff, created_by)
VALUES (@tenant_id, @employee_id, @day::date, sqlc.narg('day_cutoff')::time, @created_by)
RETURNING id, created_at;

-- name: InsertDayCutoffTierHistory :one
-- A tier's value from @effective_from ("from today" -- the writer refuses any other day; ADR 0052 K2).
INSERT INTO day_cutoff_tier_history (tenant_id, level, location_id, department_id, effective_from, day_cutoff, created_by)
VALUES (@tenant_id, @level, sqlc.narg('location_id')::uuid, sqlc.narg('department_id')::uuid, @effective_from::date,
        sqlc.narg('day_cutoff')::time, @created_by)
RETURNING id, created_at;

-- name: LockEmployeeForDayCutoff :one
-- The person a history or exception write is for, held FOR NO KEY UPDATE until the write commits: two writes of one
-- person's business day queue here, so the second reads the first's row before it judges "the value is already this"
-- (SDH-06). NO KEY: a tap's foreign-key check (FOR KEY SHARE) does not wait on it.
SELECT e.id, e.status
FROM employees AS e
WHERE e.tenant_id = @tenant_id
  AND e.id = @employee_id
FOR NO KEY UPDATE;
