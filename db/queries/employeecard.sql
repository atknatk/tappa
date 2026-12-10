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
SELECT e.id,
       e.hire_date,
       e.termination_date,
       e.employment_type,
       e.registration_status,
       e.fixed_hours::text            AS fixed_hours,
       e.standard_hours_per_day::text AS standard_hours_per_day,
       e.position_id,
       e.company_label_id,
       e.default_pay_type
FROM employees e
WHERE e.tenant_id = @tenant_id
  AND e.id = @id;

-- name: LockEmployeeEmployment :one
-- The same row, FOR NO KEY UPDATE until the card write's transaction ends: the change is decided
-- against the values it locked (the trail names what changed), and two saves of one card serialise.
-- NO KEY: a tap's foreign-key check (FOR KEY SHARE) does not wait on it.
SELECT e.id,
       e.hire_date,
       e.termination_date,
       e.employment_type,
       e.registration_status,
       e.fixed_hours::text            AS fixed_hours,
       e.standard_hours_per_day::text AS standard_hours_per_day,
       e.position_id,
       e.company_label_id,
       e.default_pay_type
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
SELECT e.id,
       e.default_pay_type,
       (pg_advisory_xact_lock(hashtextextended('pay-periods:' || e.tenant_id::text || ':' || e.id::text, 0)) IS NULL)::boolean AS unlocked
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
SELECT e.id,
       (pg_advisory_xact_lock(hashtextextended('personal-details:' || e.tenant_id::text || ':' || e.id::text, 0)) IS NULL)::boolean AS unlocked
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
