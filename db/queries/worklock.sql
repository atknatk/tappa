-- worklock.sql -- M17-31 (ADR 0053 §2.1-§2.4; docs/plan/m17-ik.md M17-31): a unit's week lock (00161's work_week_locks and
-- its two snapshot tables) and the unit advisory keys every stopped write holds against it. Every statement carries the
-- explicit tenant predicate beside RLS (§4.5).
--
-- THE KEY OF A UNIT is hashtextextended('hr-unit:' || tenant || ':' || location || ':' || coalesce(department, '-'), 0),
-- written here (a unit is 'location:department-or-dash', internal/domain/tenant's UnitWeek.unitText) and in 00161's
-- belt the same way (the belt takes it shared without waiting). Writers take it SHARED
-- (HoldUnitWeeks), the locker EXCLUSIVE (LockUnitForLocking) -- one key, so the locker cannot be in a cycle.

-- name: BoundLockTimeout :one
-- The bound of Hold's (and the locker's) wait (choice 6): the value in force before, then 5s for this transaction. Hold
-- puts the previous value back after its keys (RestoreLockTimeout), so a later wait keeps today's bound.
SELECT current_setting('lock_timeout')::text AS previous, set_config('lock_timeout', '5s', true)::text AS bounded;

-- name: RestoreLockTimeout :exec
SELECT set_config('lock_timeout', sqlc.arg('previous')::text, true);

-- name: HoldUnitWeeks :one
-- Hold's one statement (choice 6): every unit's key SHARED, in the caller's order (the keys' byte order, deduplicated by
-- the caller; a unit is 'location:department-or-dash'), then -- in the same statement, after the keys -- the
-- transaction's declaration of the unit-weeks it checked (tappa.hr_unit_weeks, transaction-local: the belt reads it).
-- Only internal/domain/worklock calls this (redline R5g). The subquery's ORDER BY is the acquisition order: a volatile
-- target is evaluated after the sort.
SELECT count(*)::bigint AS held,
       set_config('tappa.hr_unit_weeks', sqlc.arg('declaration')::text, true)::text AS declared
FROM (SELECT pg_advisory_xact_lock_shared(hashtextextended('hr-unit:' || sqlc.arg('tenant_id')::uuid::text || ':' || u.unit, 0))
        FROM unnest(sqlc.arg('units')::text[]) WITH ORDINALITY AS u(unit, ord)
       ORDER BY u.ord) AS keys;

-- name: LockUnitForLocking :exec
-- The lock and unlock transactions' one key (choice 10), EXCLUSIVE: it waits for every writer holding the unit shared,
-- and every later writer queues behind it.
SELECT pg_advisory_xact_lock(hashtextextended(
    'hr-unit:' || sqlc.arg('tenant_id')::uuid::text || ':' || sqlc.arg('location_id')::uuid::text || ':'
    || coalesce(sqlc.narg('department_id')::uuid::text, '-'), 0));

-- name: ListUnitWeekStates :many
-- The newest event of each asked unit-week: units[i] ('location:department-or-dash'), weeks[i] and onward[i] (every week
-- from weeks[i] on). Hold reads it after its keys; the caller keeps the ones whose newest action is 'lock'.
SELECT DISTINCT ON (l.location_id, l.department_id, l.week_start)
       l.location_id, l.department_id, l.week_start, l.action
FROM work_week_locks l
JOIN generate_subscripts(sqlc.arg('units')::text[], 1) AS i
  ON l.location_id::text || ':' || coalesce(l.department_id::text, '-') = (sqlc.arg('units')::text[])[i]
 AND (l.week_start = (sqlc.arg('weeks')::date[])[i]
      OR ((sqlc.arg('onward')::bool[])[i] AND l.week_start > (sqlc.arg('weeks')::date[])[i]))
WHERE l.tenant_id = sqlc.arg('tenant_id')
ORDER BY l.location_id, l.department_id, l.week_start, l.created_at DESC, l.id DESC;

-- name: ReadUnitWeekEvent :one
-- One unit-week's newest event (its state, its moment, its actor and its source): the lock transaction's idempotent
-- short-circuit, the unlock rule's source (M17-47 choice 5: 'panel' | 'api', 00176) and the page's state. actor_id is
-- NULL exactly for an event from the connected system.
SELECT l.id, l.action, l.actor_id, l.created_at, l.source
FROM work_week_locks l
WHERE l.tenant_id = sqlc.arg('tenant_id')
  AND l.location_id = sqlc.arg('location_id')
  AND l.department_id IS NOT DISTINCT FROM sqlc.narg('department_id')::uuid
  AND l.week_start = sqlc.arg('week_start')
ORDER BY l.created_at DESC, l.id DESC
LIMIT 1;

-- name: ReadUnitPair :one
-- Whether the unit is this business's: the venue, and the department under it (the pair read from departments, M17-08).
SELECT EXISTS (
    SELECT 1 FROM locations l
    WHERE l.tenant_id = sqlc.arg('tenant_id') AND l.id = sqlc.arg('location_id')
      AND (sqlc.narg('department_id')::uuid IS NULL
           OR EXISTS (SELECT 1 FROM departments d
                      WHERE d.tenant_id = sqlc.arg('tenant_id') AND d.id = sqlc.narg('department_id')::uuid
                        AND d.location_id = l.id))
) AS known;

-- name: InsertWorkWeekLock :one
INSERT INTO work_week_locks (tenant_id, location_id, department_id, week_start, action, actor_id)
VALUES (@tenant_id, @location_id, sqlc.narg('department_id'), @week_start,
        @action, @actor_id)
RETURNING id, created_at;

-- name: InsertWorkWeekLockDay :exec
-- A snapshot row, person x day (00161's seal: only the lock's own transaction writes it). Numbers only.
INSERT INTO work_week_lock_days (tenant_id, lock_id, employee_id, work_date, unit_minutes, elsewhere_minutes)
VALUES (@tenant_id, @lock_id, @employee_id, @work_date,
        @unit_minutes, @elsewhere_minutes);

-- name: InsertWorkWeekLockPerson :exec
-- A snapshot row, person x week: the total, the raw rows the snapshot read (the late counter's input), the home flag and
-- the Phase E figures (00163, 00164: all NULL on a Phase D row; the CHECKs say which are set for which version and row).
INSERT INTO work_week_lock_people (tenant_id, lock_id, employee_id, total_minutes, rows_seen, home,
                                   figures_version, worked_minutes, unbucketed, credit_days, owed_minutes,
                                   overtime_applies, planned_minutes)
VALUES (@tenant_id, @lock_id, @employee_id, @total_minutes,
        @rows_seen, @home,
        sqlc.narg('figures_version')::smallint, sqlc.narg('worked_minutes')::bigint, sqlc.narg('unbucketed')::integer,
        sqlc.narg('credit_days')::smallint, sqlc.narg('owed_minutes')::bigint,
        sqlc.narg('overtime_applies')::boolean, sqlc.narg('planned_minutes')::bigint);

-- name: ListWeekLockPeople :many
-- A lock's snapshot of people (the late counter: Σ max(0, live raw rows − rows_seen) over them) and their Phase E figures
-- (figures_version NULL: a Phase D row).
SELECT p.employee_id, p.total_minutes, p.rows_seen, p.home,
       p.figures_version, p.worked_minutes, p.unbucketed, p.credit_days, p.owed_minutes, p.overtime_applies,
       p.planned_minutes
FROM work_week_lock_people p
WHERE p.tenant_id = sqlc.arg('tenant_id') AND p.lock_id = sqlc.arg('lock_id')
ORDER BY p.employee_id;

-- name: ListLockedHomeWeeks :many
-- The overtime reader's locked weeks (M17-38 choice 11, T7 (a)): each asked person's home row in the snapshot of a
-- unit-week whose newest event is a lock, for the weeks from @from_week through @through_week (Mondays). A person is home
-- at one unit a week (the dated unit; a locked week's unit rows cannot move), so a second row is not expected; should
-- one appear, the newest lock's row is the one (DISTINCT ON). Rides work_week_locks_tenant_unit_week_idx.
SELECT DISTINCT ON (p.employee_id, n.week_start)
       p.employee_id, n.week_start, p.figures_version, p.worked_minutes, p.unbucketed, p.credit_days, p.owed_minutes,
       p.overtime_applies
FROM (SELECT DISTINCT ON (l.location_id, l.department_id, l.week_start)
             l.id, l.action, l.week_start, l.created_at
      FROM work_week_locks l
      WHERE l.tenant_id = sqlc.arg('tenant_id')
        AND l.week_start >= sqlc.arg('from_week')::date
        AND l.week_start <= sqlc.arg('through_week')::date
      ORDER BY l.location_id, l.department_id, l.week_start, l.created_at DESC, l.id DESC) n
JOIN work_week_lock_people p ON p.tenant_id = sqlc.arg('tenant_id') AND p.lock_id = n.id
WHERE n.action = 'lock'
  AND p.home
  AND p.employee_id = ANY (sqlc.arg('employee_ids')::uuid[])
ORDER BY p.employee_id, n.week_start, n.created_at DESC, n.id DESC;

-- name: ListUnitWeekRawPunches :many
-- The raw rows a unit's week can hold (choice 4, FD-10), in ONE statement: every row of the home staff (every venue) and
-- every row at the unit's venue, in [from_at, through_at) -- the week's business days read with a day's margin each side
-- (the caller buckets each row into its read-time business day and keeps the week's). reject, ignored, practice and
-- voided rows are not raw rows; a pending or a rejected flag is. The venue is the row's own or, on a holding row, its
-- site's (FD-19).
SELECT t.id, t.employee_id, coalesce(t.location_id, t.site_location_id) AS venue_id, t.occurred_at, t.type, t.verdict,
       EXISTS (SELECT 1 FROM transaction_reviews r WHERE r.tenant_id = t.tenant_id AND r.transaction_id = t.id)::boolean AS reviewed
FROM transactions t
WHERE t.tenant_id = sqlc.arg('tenant_id')
  AND t.employee_id IS NOT NULL
  AND t.occurred_at >= sqlc.arg('from_at')
  AND t.occurred_at < sqlc.arg('through_at')
  AND (t.employee_id = ANY (sqlc.arg('home_ids')::uuid[])
       OR coalesce(t.location_id, t.site_location_id) = sqlc.arg('location_id'))
  AND t.verdict NOT IN ('reject', 'ignored')
  AND NOT t.practice
  AND NOT EXISTS (SELECT 1 FROM transaction_voids v WHERE v.tenant_id = t.tenant_id AND v.transaction_id = t.id)
ORDER BY t.employee_id, t.occurred_at, t.id;

-- name: ListPeopleEmployment :many
-- The employment window of the asked people (M17-09): the home staff is the dated unit intersected with it.
SELECT e.id, e.hire_date, e.termination_date
FROM employees e
WHERE e.tenant_id = sqlc.arg('tenant_id') AND e.id = ANY (sqlc.arg('ids')::uuid[]);

-- name: CountPendingClaimsOnRecords :one
-- The pre-lock list's pending claims (choice 13 (2)): claims anchored on the week's raw rows that no decision closed.
SELECT count(*)::bigint AS pending
FROM punch_claims c
WHERE c.tenant_id = sqlc.arg('tenant_id')
  AND c.anchor_transaction_id = ANY (sqlc.arg('ids')::uuid[])
  AND NOT EXISTS (SELECT 1 FROM punch_claim_decisions d WHERE d.tenant_id = c.tenant_id AND d.claim_id = c.id);

-- name: ListLockedUnitWeeksFrom :many
-- The business's locked unit-weeks from @from_week on (each unit-week's newest event is a lock): the business-day
-- writers' lock check (M17-31 choice 11, coarse by level). Rides work_week_locks_tenant_unit_week_idx.
SELECT DISTINCT ON (l.location_id, l.department_id, l.week_start)
       l.location_id, l.department_id, l.week_start, l.action
FROM work_week_locks l
WHERE l.tenant_id = sqlc.arg('tenant_id')
  AND l.week_start >= sqlc.arg('from_week')::date
ORDER BY l.location_id, l.department_id, l.week_start, l.created_at DESC, l.id DESC;

-- name: ListLockedRecordsOfPage :many
-- The queues' "Week locked" badge (M17-47q choice 2): of the page's records (@transaction_ids), the candidate unit-weeks
-- that are locked. A candidate is the week of the record's local day, of the day before and of the day after (the
-- business's zone; workweek.BusinessDayAt answers one of the three), on the person's home unit on that week's Monday
-- (the belt's tappa_hr_home_unit, written out: the latest effective_from, then the newest created_at, then the largest
-- id), locked when that unit-week's newest event is 'lock'. The caller keeps a record only when its READ-TIME business
-- day (tenant.RecordDays, RecordDay's step) falls in one of its rows' weeks: the set is wider than the badge, never
-- narrower. A unit-less week has no row. ONE statement per page; the view (M17-04) is inside it twice: the queues' own
-- predicate on the record, and the home unit's location -- a lock on a unit outside the view is not this reader's to
-- name. The explicit tenant predicate is on every table it reads (§4.5).
SELECT t.id AS transaction_id,
       t.employee_id,
       t.occurred_at,
       w.week_start::date AS week_start
  FROM transactions AS t
 CROSS JOIN LATERAL (
       SELECT DISTINCT (c.day - (EXTRACT(ISODOW FROM c.day)::int - 1)) AS week_start
         FROM (SELECT ((t.occurred_at AT TIME ZONE coalesce((SELECT tn.timezone FROM tenants AS tn WHERE tn.id = @tenant_id), 'UTC'))::date + k.k) AS day
                 FROM generate_series(-1, 1) AS k(k)) AS c
       ) AS w
 CROSS JOIN LATERAL (
       SELECT a.location_id, a.department_id
         FROM employee_unit_assignments AS a
        WHERE a.tenant_id = @tenant_id
          AND a.employee_id = t.employee_id
          AND a.effective_from <= w.week_start
        ORDER BY a.effective_from DESC, a.created_at DESC, a.id DESC
        LIMIT 1
       ) AS h
 WHERE t.tenant_id = @tenant_id
   AND t.id = ANY(sqlc.arg('transaction_ids')::uuid[])
   AND t.employee_id IS NOT NULL
   AND (sqlc.arg('scope_all')::boolean OR (t.location_id = ANY(sqlc.arg('scope_locations')::uuid[]) AND EXISTS (SELECT 1 FROM public.employees se WHERE se.tenant_id = @tenant_id AND se.id = t.employee_id AND se.location_id = ANY(sqlc.arg('scope_locations')::uuid[]))))
   AND (sqlc.arg('scope_all')::boolean OR h.location_id = ANY(sqlc.arg('scope_locations')::uuid[]))
   AND (SELECT l.action
          FROM work_week_locks AS l
         WHERE l.tenant_id = @tenant_id
           AND l.location_id = h.location_id
           AND l.department_id IS NOT DISTINCT FROM h.department_id
           AND l.week_start = w.week_start
         ORDER BY l.created_at DESC, l.id DESC
         LIMIT 1) = 'lock'
 ORDER BY t.id, week_start;

-- name: ReadPersonWeekLockedForTap :many
-- The tap's week lock facts (M17-47, ADR 0054 D6; the checkin decision's one read for its step after the verdict): the
-- tap's candidate weeks -- the week of its local day and of the day before, in the business's zone (00161's
-- tappa_hr_week_open, the belt's model; one row when both days are in one week) -- each with whether the person had a
-- home unit on its Monday (the belt's tappa_hr_home_unit, written out: the latest effective_from, then the newest
-- created_at, then the largest id) and whether that unit-week's newest event is 'lock' -- of either source: the read does
-- not ask work_week_locks.source, so a panel lock set before the business connected counts as well as the connected
-- system's (more review, never less). A unit-less week is a row with homed false. A plain read: no row lock, no unit key, no function that raises -- the tap waits on nothing here, and a
-- lock committed after it is the late counter's (M17-31). The location's own week is not read. The explicit tenant
-- predicate is on every table it reads (§4.5).
SELECT c.week_start::date AS week_start,
       (h.location_id IS NOT NULL)::boolean AS homed,
       coalesce((SELECT l.action = 'lock'
                   FROM work_week_locks AS l
                  WHERE l.tenant_id = @tenant_id
                    AND l.location_id = h.location_id
                    AND l.department_id IS NOT DISTINCT FROM h.department_id
                    AND l.week_start = c.week_start
                  ORDER BY l.created_at DESC, l.id DESC
                  LIMIT 1), false)::boolean AS locked
  FROM (SELECT DISTINCT (x.day - (EXTRACT(ISODOW FROM x.day)::int - 1)) AS week_start
          FROM (SELECT ((sqlc.arg('at')::timestamptz AT TIME ZONE coalesce((SELECT tn.timezone FROM tenants AS tn WHERE tn.id = @tenant_id), 'UTC'))::date + k.k) AS day
                  FROM generate_series(-1, 0) AS k(k)) AS x) AS c
  LEFT JOIN LATERAL (
       SELECT a.location_id, a.department_id
         FROM employee_unit_assignments AS a
        WHERE a.tenant_id = @tenant_id
          AND a.employee_id = @employee_id
          AND a.effective_from <= c.week_start
        ORDER BY a.effective_from DESC, a.created_at DESC, a.id DESC
        LIMIT 1
       ) AS h ON true
 ORDER BY c.week_start DESC;
