-- overtimepage.sql -- the Overtime page's row set (M17-40 choices 3 and 4). The figures are the overtime reader's
-- (overtime.sql, M17-38); this file names who is a row, never a minute.

-- name: ListOvertimeRowPeople :many
-- The month's candidates in the reader's view, with the fields the row set reads in Go (internal/domain/tenant,
-- overtimerows.go): the name and code the person cell draws, the status (archived or not) and the employment window.
--
-- THE VIEW IS IN THE STATEMENT (M17-04): head office (scope_all) reads every person of the business, a person with no
-- unit row included; a branch reads a person only when one of their unit rows in force by @as_of (the month's last
-- calendar day) is at a venue of the view. That is a SUPERSET of the rows: which row is in force on @as_of is the one
-- resolver's (workweek.Resolve through tenant.ResolveUnits), and Go keeps a person only when THAT unit's venue is in
-- the view. A person with no unit row is never a branch's candidate.
--
-- TENANT SCOPE (section 4.5, belt + braces): each block carries its own tenant_id = @tenant_id beside RLS.
SELECT e.id,
       e.full_name,
       e.employee_code,
       e.status,
       e.hire_date,
       e.termination_date
FROM employees e
WHERE e.tenant_id = @tenant_id
  AND (@scope_all::bool
       OR EXISTS (SELECT 1
                  FROM employee_unit_assignments a
                  WHERE a.tenant_id = @tenant_id
                    AND a.employee_id = e.id
                    AND a.effective_from <= @as_of::date
                    AND a.location_id = ANY (@scope_locations::uuid[])))
ORDER BY e.id;
