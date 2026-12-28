-- workhours.sql -- the Work Hours grid's reads (M17-34; internal/domain/workhours grid.go). Every statement names
-- @tenant_id beside RLS (section 4.5); none writes, none calls a definer.

-- name: ListWeekLockDays :many
-- A lock's snapshot of days: the unit's and the elsewhere minutes of each person's day, the figures a locked week draws
-- (ADR 0053 §2.2).
SELECT d.employee_id, d.work_date, d.unit_minutes, d.elsewhere_minutes
FROM work_week_lock_days AS d
WHERE d.tenant_id = sqlc.arg('tenant_id') AND d.lock_id = sqlc.arg('lock_id')
ORDER BY d.employee_id, d.work_date;

-- name: ReadWorkHoursLockActor :one
-- The name of the panel login that locked a week (the band's "Locked by"): the business's own admin row.
SELECT a.full_name
FROM admin_users AS a
WHERE a.tenant_id = sqlc.arg('tenant_id') AND a.id = sqlc.arg('id');
