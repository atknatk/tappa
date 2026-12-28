-- overtimepage.sql -- the Overtime page's row set (M17-40 choices 3 and 4). The figures are the overtime reader's
-- (overtime.sql, M17-38); this file names who is a row, never a minute.

-- name: ListOvertimeRowPeople :many
-- The month's candidates in the reader's view, with the fields the row set reads in Go (internal/domain/tenant,
-- overtimerows.go): the name and code the person cell draws, the status (archived or not) and the employment window.
-- The profile venue (e.location_id) answers ONE question -- does the person card's own route open for the view (its
-- scope reads that venue, GetEmployeeCardInView; tenant.CardOpensIn is its Go form)? It decides only whether the name
-- links the card; the row's own view is the dated unit's (M17-08), never the profile venue's.
--
-- THE VIEW IS IN THE STATEMENT (M17-04): head office (scope_all) reads every person of the business, a person with no
-- unit row included; a branch reads a person only when one of their unit rows in force by @as_of (the month's last
-- calendar day) is at a venue of the view. That is a SUPERSET of the rows: which row is in force on @as_of is the one
-- resolver's (workweek.Resolve through tenant.ResolveUnits), and Go keeps a person only when THAT unit's venue is in
-- the view. A person with no unit row is never a branch's candidate.
--
-- THE SHAPE is M17-04's canonical PLACE predicate (internal/db/scopefilter_test.go) over the LEFT JOINed unit rows:
-- head office's arm keeps every person, a person with no unit row too (the join's NULL row); a branch's arm keeps a
-- person once a unit row's venue is in the list, so an empty list (= ANY('{}')) and a NULL venue read nothing. DISTINCT
-- folds a person's several unit rows back to one.
--
-- TENANT SCOPE (section 4.5, belt + braces): each block carries its own tenant_id = @tenant_id beside RLS.
SELECT DISTINCT e.id,
       e.full_name,
       e.employee_code,
       e.status,
       e.hire_date,
       e.termination_date,
       e.location_id
FROM employees e
LEFT JOIN employee_unit_assignments a
       ON a.tenant_id = @tenant_id
      AND a.employee_id = e.id
      AND a.effective_from <= @as_of::date
WHERE e.tenant_id = @tenant_id
  AND (sqlc.arg('scope_all')::boolean OR a.location_id = ANY(sqlc.arg('scope_locations')::uuid[]))
ORDER BY e.id;

-- name: ListOvertimeRowUnits :many
-- The unit rows the resolver chooses from on @as_of (the month's last calendar day) for the month's candidates
-- alone: ListEmployeeUnitAssignmentsUpTo's columns and order, narrowed to @employee_ids so that a branch's month does
-- not read the unit history of the whole business. tenant.ResolveUnits picks each person's row.
--
-- TENANT SCOPE (section 4.5, belt + braces): explicit predicate beside RLS; rides
-- employee_unit_assignments_tenant_employee_from_idx (tenant_id, employee_id, effective_from).
SELECT a.id, a.employee_id, a.location_id, a.department_id, a.effective_from, a.created_at
FROM employee_unit_assignments a
WHERE a.tenant_id = @tenant_id
  AND a.employee_id = ANY (@employee_ids::uuid[])
  AND a.effective_from <= @as_of::date
ORDER BY a.employee_id, a.effective_from, a.created_at, a.id;

-- name: ListOvertimeRowVenues :many
-- The venues each row person has a worked record at in the month's span (choice 10, the amber line of a person who
-- worked at more than one unit): one row per (person, venue). The caller passes the rows' ids and the span's two
-- instants, the first Monday's 00:00 and the day after the last Sunday's 00:00 in the business's zone.
--
-- A WORKED RECORD is the countable set's (ListCountablePunches': a direction, no practice, no void) less a refused
-- flag -- a flag the review rejected is listed, never worked (ledger's endpointState, HoursRefused). A flag still
-- waiting is kept: the person was there.
--
-- A PARTNER VENUE (a holding row: no location_id, the venue in site_location_id) is read only when @with_partners is
-- true -- head office's view; a branch's view reads no partner punch (M17-04, GRP-1 2026-12-09; Work Hours' Q99 (b)),
-- so its line names only the business's own venues (CLAUDE.md §9, K-39).
--
-- TENANT SCOPE (section 4.5, belt + braces): tenant_id = @tenant_id on each table beside RLS.
SELECT t.employee_id::uuid AS employee_id,
       t.location_id,
       t.site_location_id
FROM transactions t
LEFT JOIN transaction_reviews rv
       ON rv.tenant_id = t.tenant_id AND rv.transaction_id = t.id
WHERE t.tenant_id = @tenant_id
  AND t.employee_id = ANY (@employee_ids::uuid[])
  AND t.type IS NOT NULL
  AND NOT t.practice
  AND NOT EXISTS (SELECT 1 FROM public.transaction_voids v WHERE v.tenant_id = @tenant_id AND v.transaction_id = t.id)
  AND NOT (t.verdict = 'flag' AND rv.outcome IS NOT DISTINCT FROM 'rejected')
  AND t.occurred_at >= @from_at
  AND t.occurred_at < @until_at
  AND (t.location_id IS NOT NULL OR (@with_partners::bool AND t.site_location_id IS NOT NULL))
GROUP BY t.employee_id, t.location_id, t.site_location_id
ORDER BY t.employee_id, t.location_id, t.site_location_id;
