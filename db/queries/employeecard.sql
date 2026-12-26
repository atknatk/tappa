-- employeecard.sql -- the employee card (M17-05, ADR 0052 K6): the employment fields on employees, the
-- three dictionaries, the dated pay type and the personal details (00123, 00124).
--
-- internal/domain/tenant is the one caller (employeecard.go, payperiods.go, employeepersonal.go); every
-- statement binds its own subject's tenant_id to @tenant_id beside RLS (§4.5's belt -- the package's
-- query_test.go), and a write's tenant is SELECTED from a row of that tenant, never assigned.
--
-- 🔴 THE PERSONAL DETAILS ARE NAMED BY THREE STATEMENTS AND NO OTHER (GetEmployeePersonalDetails,
-- InsertEmployeePersonalDetails, UpdateEmployeePersonalDetails): the tap path, /v1, the feed, the ledger's
-- readers and the CSV / XLSX / PDF writers never name the table (internal/domain/tenant's
-- TestPersonalDetails_EveryNamingIsOnTheClosedList).

-- ---------------------------------------------------------------- the employment fields --

-- name: GetEmployeeEmployment :one
-- The card's employment fields of one employee. The hours come as text: numeric is never a float here
-- (CLAUDE.md §6), and the domain reads the decimal as written.
-- Q13 S6: the marker rides along so LockEmployeeEmployment's row converts to this one (employmentOf); unread here.
SELECT e.id,
       e.hire_date,
       e.termination_date,
       e.employment_type,
       e.registration_status,
       e.fixed_hours::text            AS fixed_hours,
       e.standard_hours_per_day::text AS standard_hours_per_day,
       e.position_id,
       e.company_label_id,
       e.default_pay_type,
       (e.anonymised_at IS NOT NULL)::boolean AS anonymised
FROM employees e
WHERE e.tenant_id = @tenant_id
  AND e.id = @id;

-- name: LockEmployeeEmployment :one
-- The same row, FOR NO KEY UPDATE until the card write's transaction ends: the change is decided
-- against the values it locked (the trail names what changed), and two saves of one card serialise.
-- NO KEY: a tap's foreign-key check (FOR KEY SHARE) does not wait on it.
-- Q13 S6: an anonymised person's card takes no write (tenant.ErrAlreadyAnonymised), read under the lock.
SELECT e.id,
       e.hire_date,
       e.termination_date,
       e.employment_type,
       e.registration_status,
       e.fixed_hours::text            AS fixed_hours,
       e.standard_hours_per_day::text AS standard_hours_per_day,
       e.position_id,
       e.company_label_id,
       e.default_pay_type,
       (e.anonymised_at IS NOT NULL)::boolean AS anonymised
FROM employees e
WHERE e.tenant_id = @tenant_id
  AND e.id = @id
FOR NO KEY UPDATE;

-- name: SetEmployeeEmployment :one
-- Writes the card's employment fields. NOT termination_date (its writer is M17-07's archive) and nothing
-- else of the row. The hours arrive as decimal text the domain checked; the database's CHECKs (00124) are
-- the authority on every value: the cross rule (probation => no registration status) by name.
UPDATE employees
SET hire_date              = sqlc.narg('hire_date')::date,
    employment_type        = sqlc.narg('employment_type')::text,
    registration_status    = sqlc.narg('registration_status')::text,
    fixed_hours            = (sqlc.arg(fixed_hours)::text)::numeric(6,2),
    standard_hours_per_day = (sqlc.arg(standard_hours_per_day)::text)::numeric(4,2),
    position_id            = sqlc.narg('position_id')::uuid,
    company_label_id       = sqlc.narg('company_label_id')::uuid,
    default_pay_type       = sqlc.arg(default_pay_type)::text
WHERE tenant_id = @tenant_id
  AND id = @id
RETURNING id;

-- ---------------------------------------------------------------------- the dictionaries --

-- name: ListPositions :many
SELECT p.id, p.name, p.is_active
FROM positions p
WHERE p.tenant_id = @tenant_id
ORDER BY lower(p.name), p.id
LIMIT 500;

-- name: CreatePosition :one
-- THE TENANT IS SELECTED, NOT ASSIGNED (CreateLocationFromAPI's shape: the belt reads a WHERE). A name
-- the business already has, in any case, is 23505 on positions_tenant_name_key.
INSERT INTO positions (tenant_id, name, is_active)
SELECT t.id, @name, true
FROM tenants t
WHERE t.id = @tenant_id
RETURNING id;

-- name: SetPositionActive :one
UPDATE positions
SET is_active = @is_active
WHERE tenant_id = @tenant_id
  AND id = @id
RETURNING id;

-- name: DeletePosition :one
-- A position in use is refused by employees_position_fk (ON DELETE RESTRICT, 23503) -- by name.
DELETE FROM positions
WHERE tenant_id = @tenant_id
  AND id = @id
RETURNING id;

-- name: ListCompanyLabels :many
SELECT c.id, c.code, c.name, c.is_active
FROM company_labels c
WHERE c.tenant_id = @tenant_id
ORDER BY lower(c.code), c.id
LIMIT 500;

-- name: CreateCompanyLabel :one
-- A code the business already has, in any case, is 23505 on company_labels_tenant_code_key.
INSERT INTO company_labels (tenant_id, code, name, is_active)
SELECT t.id, @code, @name, true
FROM tenants t
WHERE t.id = @tenant_id
RETURNING id;

-- name: SetCompanyLabelActive :one
UPDATE company_labels
SET is_active = @is_active
WHERE tenant_id = @tenant_id
  AND id = @id
RETURNING id;

-- name: DeleteCompanyLabel :one
-- A label in use is refused by employees_company_label_fk (ON DELETE RESTRICT, 23503) -- by name.
DELETE FROM company_labels
WHERE tenant_id = @tenant_id
  AND id = @id
RETURNING id;

-- name: ListEmploymentTypeLabels :many
SELECT l.employment_type, l.label
FROM employment_type_labels l
WHERE l.tenant_id = @tenant_id
ORDER BY l.employment_type;

-- name: GetEmploymentTypeLabel :one
SELECT l.label
FROM employment_type_labels l
WHERE l.tenant_id = @tenant_id
  AND l.employment_type = @employment_type;

-- name: InsertEmploymentTypeLabel :one
INSERT INTO employment_type_labels (tenant_id, employment_type, label)
SELECT t.id, @employment_type, @label
FROM tenants t
WHERE t.id = @tenant_id
RETURNING employment_type;

-- name: UpdateEmploymentTypeLabel :one
-- The value never moves; only its label does.
UPDATE employment_type_labels
SET label = @label
WHERE tenant_id = @tenant_id
  AND employment_type = @employment_type
RETURNING employment_type;

-- -------------------------------------------------------------------------- the pay type --

-- name: LockEmployeePayPeriods :one
-- SERIALISE ONE PERSON'S PAY TYPE WRITES (M17-05): the write reads the periods, decides which to close
-- and where the new one ends, and writes -- a read-then-decide. The EXCLUDE constraint
-- (employee_pay_periods_no_overlap) is the guarantee that no two periods share a day; this lock is what
-- makes the end dates the writer computes right, so two concurrent writes do not meet 23P01 for nothing.
-- It is the transaction's first statement after the actor's mark (which takes no lock).
--
-- THE KEY IS NAMESPACED ('pay-periods:' keeps it apart from LockEmployeeForTap's bare
-- "<tenant>:<employee>" -- a pay type write never waits behind a tap) and taken by this statement alone.
-- IT READS THE PERSON'S ROW (LockEmployeeForDeletionRequest's shape): a person not on this business's
-- roster returns NO ROW and takes no lock.
-- Q13 S6: the panel's pay type write refuses an anonymised person (tenant.ErrAlreadyAnonymised).
SELECT e.id,
       e.default_pay_type,
       (pg_advisory_xact_lock(hashtextextended('pay-periods:' || e.tenant_id::text || ':' || e.id::text, 0)) IS NULL)::boolean AS unlocked,
       (e.anonymised_at IS NOT NULL)::boolean AS anonymised
FROM employees e
WHERE e.tenant_id = @tenant_id
  AND e.id = @employee_id;

-- name: ListEmployeePayPeriods :many
-- One person's periods, by start. The reader's order is the database's, never the order of the writes.
SELECT p.id, p.pay_type, p.start_date, p.end_date
FROM employee_pay_periods p
WHERE p.tenant_id = @tenant_id
  AND p.employee_id = @employee_id
ORDER BY p.start_date;

-- name: InsertEmployeePayPeriod :one
INSERT INTO employee_pay_periods (tenant_id, employee_id, pay_type, start_date, end_date)
SELECT e.tenant_id, e.id, @pay_type::text, @start_date::date, sqlc.narg('end_date')::date
FROM employees e
WHERE e.tenant_id = @tenant_id
  AND e.id = @employee_id
RETURNING id;

-- name: SetEmployeePayPeriodType :one
-- "The same start": the period's type changes in place, its dates do not.
UPDATE employee_pay_periods
SET pay_type = @pay_type::text
WHERE tenant_id = @tenant_id
  AND employee_id = @employee_id
  AND id = @id
RETURNING id;

-- name: CloseEmployeePayPeriod :one
-- Ends a period covering a new start on the day before it. end_date >= start_date is the table's CHECK;
-- the writer only ever closes a period that starts before the new start.
UPDATE employee_pay_periods
SET end_date = @end_date::date
WHERE tenant_id = @tenant_id
  AND employee_id = @employee_id
  AND id = @id
RETURNING id;

-- ------------------------------------------------------------------- the personal details --

-- name: LockEmployeePersonalDetails :one
-- SERIALISE ONE PERSON'S PERSONAL DETAILS WRITES: read-then-insert-or-update under a namespaced key
-- ('personal-details:'), the person's row read in the same statement (no row, no lock).
-- Q13 S6: no personal value is written back onto an anonymised person (tenant.ErrAlreadyAnonymised).
SELECT e.id,
       (pg_advisory_xact_lock(hashtextextended('personal-details:' || e.tenant_id::text || ':' || e.id::text, 0)) IS NULL)::boolean AS unlocked,
       (e.anonymised_at IS NOT NULL)::boolean AS anonymised
FROM employees e
WHERE e.tenant_id = @tenant_id
  AND e.id = @employee_id;

-- name: GetEmployeePersonalDetails :one
SELECT d.employee_id, d.nickname, d.gender, d.birth_date, d.nationality, d.id_card_number, d.passport_number,
       d.address, d.phone_primary, d.phone_secondary, d.greeting_language, d.greetings_enabled
FROM employee_personal_details d
WHERE d.tenant_id = @tenant_id
  AND d.employee_id = @employee_id;

-- name: InsertEmployeePersonalDetails :one
INSERT INTO employee_personal_details (employee_id, tenant_id, nickname, gender, birth_date, nationality,
                                       id_card_number, passport_number, address, phone_primary, phone_secondary,
                                       greeting_language, greetings_enabled)
SELECT e.id, e.tenant_id, sqlc.narg('nickname')::text, sqlc.narg('gender')::text, sqlc.narg('birth_date')::date,
       sqlc.narg('nationality')::text, sqlc.narg('id_card_number')::text, sqlc.narg('passport_number')::text,
       sqlc.narg('address')::text, sqlc.narg('phone_primary')::text, sqlc.narg('phone_secondary')::text,
       sqlc.narg('greeting_language')::text, sqlc.arg(greetings_enabled)::boolean
FROM employees e
WHERE e.tenant_id = @tenant_id
  AND e.id = @employee_id
RETURNING employee_id;

-- name: UpdateEmployeePersonalDetails :one
UPDATE employee_personal_details
SET nickname          = sqlc.narg('nickname')::text,
    gender            = sqlc.narg('gender')::text,
    birth_date        = sqlc.narg('birth_date')::date,
    nationality       = sqlc.narg('nationality')::text,
    id_card_number    = sqlc.narg('id_card_number')::text,
    passport_number   = sqlc.narg('passport_number')::text,
    address           = sqlc.narg('address')::text,
    phone_primary     = sqlc.narg('phone_primary')::text,
    phone_secondary   = sqlc.narg('phone_secondary')::text,
    greeting_language = sqlc.narg('greeting_language')::text,
    greetings_enabled = sqlc.arg(greetings_enabled)::boolean
WHERE tenant_id = @tenant_id
  AND employee_id = @employee_id
RETURNING employee_id;

-- ------------------------------------------------------------- the card's screens (M17-06) --

-- name: GetEmployeeCardInView :one
-- The person card's header and employment panel (M17-06, HR-REF §1.3.2), READ IN THE REQUEST'S VIEW: a branch
-- manager reads only a person whose home venue the view shows (ADR 0052 Ç1, M17-04's handover) -- inside the
-- statement, so a person of another branch is no row at all, exactly like a person who does not exist. Every other
-- read of the card runs after this one, in the same transaction, and only when it answered a row.
--
-- employee_code is DISPLAY ONLY here (Q75 stays deferred: only /v1 writes it). admin_user_id is the ADR 0037 link
-- (00129): the screen draws a linked manager's own protected fields read only. No personal detail, no address.
SELECT e.id,
       e.full_name,
       e.status,
       e.employee_code,
       e.external_ref,
       e.role,
       e.admin_user_id,
       e.location_id,
       l.name                         AS location_name,
       e.department_id,
       d.name                         AS department_name,
       e.hire_date,
       e.termination_date,
       e.employment_type,
       e.registration_status,
       e.fixed_hours::text            AS fixed_hours,
       e.standard_hours_per_day::text AS standard_hours_per_day,
       e.position_id,
       p.name                         AS position_name,
       e.company_label_id,
       c.code                         AS company_code,
       c.name                         AS company_name,
       e.default_pay_type,
       e.anonymised_at
FROM employees e
LEFT JOIN locations      l ON l.tenant_id = e.tenant_id AND l.id = e.location_id
LEFT JOIN departments    d ON d.tenant_id = e.tenant_id AND d.id = e.department_id
LEFT JOIN positions      p ON p.tenant_id = e.tenant_id AND p.id = e.position_id
LEFT JOIN company_labels c ON c.tenant_id = e.tenant_id AND c.id = e.company_label_id
WHERE e.tenant_id = @tenant_id
  AND e.id = @id
  AND (sqlc.arg('scope_all')::boolean OR e.location_id = ANY(sqlc.arg('scope_locations')::uuid[]));

-- name: ListEmployeeUnitHistory :many
-- One person's unit history (M17-08's append-only rows), newest first: the card's "Unit / Department history"
-- (HR-REF §1.3.2/8). It runs after GetEmployeeCardInView answered the person in the view, in the same transaction.
-- 🔴 THE VIEW IS IN THE STATEMENT (M17-06 round 2): the whole timeline is the person's and every row is returned with
-- its dates, but a row whose venue the view does not show comes back MASKED -- in_view false and no venue or department
-- name ('') -- so a branch manager never reads another branch's (or its department's) name from a person who moved.
-- A venue or a department in the history cannot be deleted (00127's RESTRICT keys), so an in-view name is always
-- there. Bounded: a decade of weekly moves is far below it.
SELECT ua.effective_from,
       ua.created_at,
       (sqlc.arg('scope_all')::boolean OR ua.location_id = ANY(sqlc.arg('scope_locations')::uuid[]))::boolean AS in_view,
       coalesce(CASE WHEN (sqlc.arg('scope_all')::boolean OR ua.location_id = ANY(sqlc.arg('scope_locations')::uuid[]))
                     THEN l.name END, '')::text AS location_name,
       coalesce(CASE WHEN (sqlc.arg('scope_all')::boolean OR ua.location_id = ANY(sqlc.arg('scope_locations')::uuid[]))
                     THEN d.name END, '')::text AS department_name
FROM employee_unit_assignments ua
JOIN locations        l ON l.tenant_id = ua.tenant_id AND l.id = ua.location_id
LEFT JOIN departments d ON d.tenant_id = ua.tenant_id AND d.id = ua.department_id
WHERE ua.tenant_id = @tenant_id
  AND ua.employee_id = @employee_id
ORDER BY ua.effective_from DESC, ua.created_at DESC, ua.id DESC
LIMIT 200;

-- name: ListEmployeeCardActivity :many
-- The card's "Recent activities" (HR-REF §1.3.2/8): the trail rows of one person's pay type, business-day and
-- employment changes, newest first. 🔴 THE VIEW IS IN THE STATEMENT (M17-06 round 2): the rows are read only while the
-- person is in it (the EXISTS over their home venue -- the card's own rule), so the feed never answers for a person
-- the view does not show, whatever the caller did first. The detail is the writers' own value-free payload (a type and
-- a date, a clock time, field NAMES) -- it names no venue, department or person, and the feed prints nothing else.
-- audit_log_tenant_target_idx (00021) serves the (tenant, target) probe. The detail travels as TEXT: the store
-- surface's []byte results are a pinned, §4.7-shaped set (cmd/tappa storekeyshape_test.go).
SELECT a.action,
       a.at,
       coalesce(a.detail::text, '')::text AS detail
FROM audit_log a
WHERE a.tenant_id = @tenant_id
  AND a.target = @target::text
  AND a.action = ANY(sqlc.arg('actions')::text[])
  AND EXISTS (SELECT 1 FROM employees e
              WHERE e.tenant_id = @tenant_id
                AND e.id = @employee_id
                AND (sqlc.arg('scope_all')::boolean OR e.location_id = ANY(sqlc.arg('scope_locations')::uuid[])))
ORDER BY a.at DESC, a.id DESC
LIMIT 20;

-- name: SetEmployeeFullName :one
-- The card's rename (M17-06): full_name and nothing else. The name arrives normalised and checked by the panel's
-- rule (tenant.panelPersonName); /v1's names (first_name, last_name) are not touched -- the panel has one name.
UPDATE employees
SET full_name = @full_name::text
WHERE tenant_id = @tenant_id
  AND id = @id
RETURNING id;

-- name: SetNewEmployeeHire :one
-- The add form's hire date and position (M17-06), written in the add's own transaction right after the row is
-- born -- the only other columns the add form carries. Not a card edit, but the row may already be linked:
-- CreateEmployee carries the link of the newest deactivated row of the address (00135), so 00132's own-card belt
-- refuses a linked manager's hire date on their own row (42501; tenant.employmentWriteErr names it ErrOwnCardField).
UPDATE employees
SET hire_date   = sqlc.narg('hire_date')::date,
    position_id = sqlc.narg('position_id')::uuid
WHERE tenant_id = @tenant_id
  AND id = @id
RETURNING id;

-- name: CountDirectory :one
-- The People directory's stat cards (M17-06, HR-REF §1.3.1), counted from THE SAME FILTERED SET the list shows: the
-- view, the status, the venue, the department, the search and the two card filters -- spelled exactly as
-- ListPanelEmployees spells them (internal/domain/tenant's TestDirectoryCounts_ShareTheListsPredicates) -- and no
-- cursor: a count is of the whole list, not of the page. No name, no address, no personal detail is selected.
--   total      the people the filters leave
--   on_books   of those, the ones not archived (status <> 'deactivated')
--   units      the distinct home units (venue, department) among them
--   new_hires  hired in [hired_since, today]
SELECT count(*)::bigint AS total,
       count(*) FILTER (WHERE e.status <> 'deactivated')::bigint AS on_books,
       count(DISTINCT (e.location_id, e.department_id)) FILTER (WHERE e.location_id IS NOT NULL)::bigint AS units,
       count(*) FILTER (WHERE e.hire_date >= sqlc.arg('hired_since')::date
                          AND e.hire_date <= sqlc.arg('today')::date)::bigint AS new_hires
FROM employees e
WHERE e.tenant_id = @tenant_id
  AND (sqlc.arg('scope_all')::boolean OR e.location_id = ANY(sqlc.arg('scope_locations')::uuid[]))
  AND (sqlc.narg('status')::text IS NULL
       OR e.status = sqlc.narg('status')::text)
  AND (sqlc.narg('location_id')::uuid IS NULL
       OR e.location_id = sqlc.narg('location_id')::uuid)
  AND (sqlc.narg('department_id')::uuid IS NULL
       OR e.department_id = sqlc.narg('department_id')::uuid)
  AND (sqlc.narg('full_name')::text IS NULL
       OR e.full_name ILIKE '%' || sqlc.narg('full_name')::text || '%'
       OR e.employee_code ILIKE '%' || sqlc.narg('full_name')::text || '%'
       OR e.role ILIKE '%' || sqlc.narg('full_name')::text || '%'
       OR EXISTS (SELECT 1 FROM positions sp WHERE sp.tenant_id = @tenant_id AND sp.id = e.position_id
                   AND sp.name ILIKE '%' || sqlc.narg('full_name')::text || '%'))
  AND (sqlc.narg('employment_type')::text IS NULL
       OR e.employment_type = sqlc.narg('employment_type')::text)
  AND (sqlc.narg('registration_status')::text IS NULL
       OR e.registration_status = sqlc.narg('registration_status')::text)
  AND (sqlc.narg('pay_type')::text IS NULL
       OR sqlc.narg('pay_type')::text = (SELECT pp.pay_type FROM employee_pay_periods pp
                                                  WHERE pp.tenant_id = @tenant_id AND pp.employee_id = e.id
                                                    AND pp.start_date <= current_date
                                                    AND (pp.end_date IS NULL OR pp.end_date >= current_date)
                                                  ORDER BY pp.start_date DESC LIMIT 1));

-- name: CountUpcomingBirthdays :one
-- The directory's "Upcoming birthdays" card (M17-06, HR-REF §1.3.1; ADR 0052 K6): A COUNT, NEVER A VALUE -- no birth
-- date, no name and no id leaves this statement, and no greeting is sent from it. The filtered set is CountDirectory's
-- (the same predicates); month_days are the coming days as 'MM-DD' in the business's zone, worked out by the caller
-- (the year boundary and 29 February included). One of the three statements beside the card's own that may name the
-- personal table (internal/domain/tenant's personaldetails_scan_test.go).
SELECT count(*)::bigint AS upcoming
FROM employees e
JOIN employee_personal_details pd ON pd.tenant_id = e.tenant_id AND pd.employee_id = e.id
WHERE e.tenant_id = @tenant_id
  AND (sqlc.arg('scope_all')::boolean OR e.location_id = ANY(sqlc.arg('scope_locations')::uuid[]))
  AND pd.birth_date IS NOT NULL
  AND to_char(pd.birth_date, 'MM-DD') = ANY(sqlc.arg('month_days')::text[])
  AND (sqlc.narg('status')::text IS NULL
       OR e.status = sqlc.narg('status')::text)
  AND (sqlc.narg('location_id')::uuid IS NULL
       OR e.location_id = sqlc.narg('location_id')::uuid)
  AND (sqlc.narg('department_id')::uuid IS NULL
       OR e.department_id = sqlc.narg('department_id')::uuid)
  AND (sqlc.narg('full_name')::text IS NULL
       OR e.full_name ILIKE '%' || sqlc.narg('full_name')::text || '%'
       OR e.employee_code ILIKE '%' || sqlc.narg('full_name')::text || '%'
       OR e.role ILIKE '%' || sqlc.narg('full_name')::text || '%'
       OR EXISTS (SELECT 1 FROM positions sp WHERE sp.tenant_id = @tenant_id AND sp.id = e.position_id
                   AND sp.name ILIKE '%' || sqlc.narg('full_name')::text || '%'))
  AND (sqlc.narg('employment_type')::text IS NULL
       OR e.employment_type = sqlc.narg('employment_type')::text)
  AND (sqlc.narg('registration_status')::text IS NULL
       OR e.registration_status = sqlc.narg('registration_status')::text)
  AND (sqlc.narg('pay_type')::text IS NULL
       OR sqlc.narg('pay_type')::text = (SELECT pp.pay_type FROM employee_pay_periods pp
                                                  WHERE pp.tenant_id = @tenant_id AND pp.employee_id = e.id
                                                    AND pp.start_date <= current_date
                                                    AND (pp.end_date IS NULL OR pp.end_date >= current_date)
                                                  ORDER BY pp.start_date DESC LIMIT 1));

-- name: GetEmployeeCardLink :one
-- The person's ADR 0037 link (00129), read inside a card write's own transaction after the row is locked: the
-- domain stamps an owner's own protected change self_decided; a linked manager's is the database's belt's (00132) to
-- refuse. A read: the link's two writers are elsewhere (managerlinks.sql's header).
SELECT e.admin_user_id
FROM employees e
WHERE e.tenant_id = @tenant_id
  AND e.id = @id;

-- name: LockEmployeeName :one
-- The person's name, FOR NO KEY UPDATE until the rename's transaction ends: the change is decided against the name
-- it locked, and two renames of one person serialise. A tap's FOR KEY SHARE does not wait on it.
-- Q13 S6: an anonymised person keeps the placeholder (tenant.ErrAlreadyAnonymised).
SELECT e.full_name,
       (e.anonymised_at IS NOT NULL)::boolean AS anonymised
FROM employees e
WHERE e.tenant_id = @tenant_id
  AND e.id = @id
FOR NO KEY UPDATE;

-- --------------------------------------------------------- the /v1 employment (M17-43) --

-- name: GetEmployeeEmploymentAPI :one
-- What GET and PUT /v1/employees/{ref}/employment answer, for one employee: the employment fields, the home venue and
-- the ref the integrator knows it by (NULL when the venue was opened in the panel and carries none). NOT the position,
-- the company label or the personal details: /v1 names none of them.
--
-- ⚠️ THE VENUE'S TENANT PREDICATE SITS IN A LEFT JOIN ... ON (ListPanelEmployees' counted note): the composite key
-- employees (location_id, tenant_id) -> locations is what makes another business's venue unreachable here.
SELECT e.id,
       e.status,
       e.location_id,
       e.department_id,
       l.external_ref                 AS location_ref,
       e.hire_date,
       e.termination_date,
       e.employment_type,
       e.registration_status,
       e.fixed_hours::text            AS fixed_hours,
       e.standard_hours_per_day::text AS standard_hours_per_day
FROM employees e
LEFT JOIN locations l ON l.tenant_id = e.tenant_id AND l.id = e.location_id
WHERE e.tenant_id = @tenant_id
  AND e.id = @id;

-- name: SetEmployeeLocationFromAPI :one
-- The /v1 employment PUT's new home venue (M17-43): the venue changes now and the department is cleared -- a department
-- sits under one venue, and /v1 names no department (the panel chooses one). The venue is JOINED inside the tenant, so a
-- venue of another business is zero rows, never a foreign write (MoveEmployee's argument; the composite key is the
-- second wall). status is not named.
UPDATE employees e
SET location_id   = l.id,
    department_id = NULL
FROM locations l
WHERE e.tenant_id = @tenant_id
  AND e.id = @id
  AND l.tenant_id = @tenant_id
  AND l.id = @location_id
RETURNING e.id, e.location_id;
