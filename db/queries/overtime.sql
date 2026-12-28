-- M17-38 (ADR 0052): the overtime reader's two person reads (internal/domain/workhours/grid, Service.Overtime), for a
-- set of people at once. The people are the caller's: the viewer's view picks the set, never the minutes (M17-38
-- choice 6), and these statements carry no view of their own -- like the grid's ListShiftGridPeople. They return
-- numbers and dates only: no name, no personal field (ADR 0052 K6). Every statement names the business itself
-- (CLAUDE.md §4.5, belt and braces).

-- name: ListOvertimePeople :many
-- The contract and employment fields the engine reads (choice 3, choice 8): the weekly contract and the standard day
-- as text (numeric is never a float here, CLAUDE.md §6), the employment type (NULL is "not set") and the employment
-- window. A person of another business is no row.
SELECT e.id,
       e.employment_type,
       e.fixed_hours::text            AS fixed_hours,
       e.standard_hours_per_day::text AS standard_hours_per_day,
       e.hire_date,
       e.termination_date
FROM employees e
WHERE e.tenant_id = @tenant_id
  AND e.id = ANY (@employee_ids::uuid[])
ORDER BY e.id;

-- name: ListOvertimePayPeriods :many
-- The people's dated pay periods, with the resolver's two tie-breaks (created_at, id): the week is scored under the
-- period in force on its Monday (T1 (a)), resolved in Go by workweek.Resolve.
SELECT p.id, p.employee_id, p.pay_type, p.start_date, p.end_date, p.created_at
FROM employee_pay_periods p
WHERE p.tenant_id = @tenant_id
  AND p.employee_id = ANY (@employee_ids::uuid[])
ORDER BY p.employee_id, p.start_date, p.id;
