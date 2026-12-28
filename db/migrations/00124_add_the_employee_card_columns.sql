-- 00124 -- M17-05 (ADR 0052; HR-REF §1.1.1, §1.2.8): the employee card's employment fields on employees.
--
-- NORMATIVE SOURCES: docs/plan/m17-ik.md M17-05 (the table of fields and the hot-table rule: a file of its
-- own, a lock_timeout, every CHECK and FOREIGN KEY NOT VALID, the VALIDATE in 00125); CLAUDE.md §6 (a hot
-- table's lock); deploy/README.md (00054's rule).
--
-- THE FIELDS. Nothing is backfilled: every existing row reads NULL, or the constant DEFAULT -- a catalogue
-- change, no table rewrite.
--   hire_date, termination_date   date, NULL (termination_date's writer is M17-07)
--   employment_type               full_time | part_time | probation, NULL
--   registration_status           registered | unregistered, NULL; and probation => NULL (a CHECK of the
--                                 row: the cross rule)
--   fixed_hours                   numeric(6,2) NOT NULL DEFAULT 0, >= 0
--   standard_hours_per_day        numeric(4,2) NOT NULL DEFAULT 8, above 0 and at most 24; only a fallback
--                                 value (HR-REF §2.12/11, §3.4/7)
--   position_id, company_label_id the business's own dictionary rows (00123), NULL; ON DELETE RESTRICT is
--                                 the "a row in use cannot be deleted" rule
--   default_pay_type              hourly | daily | monthly, NOT NULL DEFAULT 'hourly'; only the default of a
--                                 new pay period (employee_pay_periods holds the dated type)
-- The person's business-day cutoff is NOT a new column: it is employees.day_cutoff and its tiers (ADR 0052
-- K2). tappa_app holds table-level SELECT, INSERT and UPDATE on employees (00003), so the new columns need
-- no grant; the feed writer and the holding definer hold column grants only, so they reach none of them.
--
-- 🔴 lock_timeout 1 s, THE FIRST STATEMENT of the Up and of the Down (00054's rule): the ALTER takes ACCESS
-- EXCLUSIVE on employees, which every tap reads. Behind a long reader the file gives up with 55P03 (the
-- migrate Job fails, nothing rolls out) instead of queueing every tap behind its lock. NOT VALID keeps the
-- ALTER to the catalogue: no row is scanned under that lock (00125 validates under SHARE UPDATE EXCLUSIVE).

-- +goose Up
SET LOCAL lock_timeout = '1s';

-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_catalog.pg_attribute a
                WHERE a.attrelid = 'public.employees'::pg_catalog.regclass AND NOT a.attisdropped
                  AND a.attname IN ('hire_date', 'termination_date', 'employment_type', 'registration_status',
                                    'fixed_hours', 'standard_hours_per_day', 'position_id', 'company_label_id',
                                    'default_pay_type')) THEN
        RAISE EXCEPTION 'migration 00124 (M17-05) adds the employee card columns to employees, and one of them is already there. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF pg_catalog.to_regclass('public.positions') IS NULL OR pg_catalog.to_regclass('public.company_labels') IS NULL THEN
        RAISE EXCEPTION 'migration 00124 (M17-05) follows 00123: the two dictionaries its keys name are not there. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

ALTER TABLE employees
    ADD COLUMN hire_date              date,
    ADD COLUMN termination_date       date,
    ADD COLUMN employment_type        text,
    ADD COLUMN registration_status    text,
    ADD COLUMN fixed_hours            numeric(6,2) NOT NULL DEFAULT 0,
    ADD COLUMN standard_hours_per_day numeric(4,2) NOT NULL DEFAULT 8,
    ADD COLUMN position_id            uuid,
    ADD COLUMN company_label_id       uuid,
    ADD COLUMN default_pay_type       text NOT NULL DEFAULT 'hourly',
    ADD CONSTRAINT employees_employment_type_known
        CHECK (employment_type IN ('full_time', 'part_time', 'probation')) NOT VALID,
    ADD CONSTRAINT employees_registration_status_known
        CHECK (registration_status IN ('registered', 'unregistered')) NOT VALID,
    -- The cross rule: a person on probation has no registration status.
    ADD CONSTRAINT employees_probation_has_no_registration
        CHECK (employment_type IS DISTINCT FROM 'probation' OR registration_status IS NULL) NOT VALID,
    ADD CONSTRAINT employees_fixed_hours_not_negative CHECK (fixed_hours >= 0) NOT VALID,
    ADD CONSTRAINT employees_standard_hours_per_day_sane
        CHECK (standard_hours_per_day > 0 AND standard_hours_per_day <= 24) NOT VALID,
    ADD CONSTRAINT employees_default_pay_type_known
        CHECK (default_pay_type IN ('hourly', 'daily', 'monthly')) NOT VALID,
    ADD CONSTRAINT employees_position_fk FOREIGN KEY (position_id, tenant_id)
        REFERENCES positions (id, tenant_id) ON DELETE RESTRICT NOT VALID,
    ADD CONSTRAINT employees_company_label_fk FOREIGN KEY (company_label_id, tenant_id)
        REFERENCES company_labels (id, tenant_id) ON DELETE RESTRICT NOT VALID;

-- +goose Down
-- 🔴 A DOWN OVER A FILLED VALUE REFUSES (the card). "Filled" is a value that is not what every row was born
-- with: a non-NULL in a nullable field, a non-DEFAULT in a defaulted one. Locked first (the column drops
-- take ACCESS EXCLUSIVE on employees and the keys' on the two dictionaries); only a role that sees every
-- row may judge (00082's guard).
SET LOCAL lock_timeout = '1s';

LOCK TABLE public.employees, public.positions, public.company_labels IN ACCESS EXCLUSIVE MODE;

-- +goose StatementBegin
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_roles
                    WHERE rolname = current_user AND (rolsuper OR rolbypassrls)) THEN
        RAISE EXCEPTION 'migration 00124 Down: the running role is neither superuser nor BYPASSRLS; under FORCE ROW LEVEL SECURITY it would see no employee and drop filled card fields unseen. Run the migrations as tappa_owner. Nothing was changed.'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
    IF EXISTS (SELECT 1 FROM public.employees
                WHERE hire_date IS NOT NULL OR termination_date IS NOT NULL OR employment_type IS NOT NULL
                   OR registration_status IS NOT NULL OR position_id IS NOT NULL OR company_label_id IS NOT NULL
                   OR fixed_hours <> 0 OR standard_hours_per_day <> 8 OR default_pay_type <> 'hourly') THEN
        RAISE EXCEPTION 'migration 00124 Down: an employee carries a filled card field; dropping the columns would lose it. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

-- The constraints go with their columns.
ALTER TABLE public.employees
    DROP COLUMN default_pay_type,
    DROP COLUMN company_label_id,
    DROP COLUMN position_id,
    DROP COLUMN standard_hours_per_day,
    DROP COLUMN fixed_hours,
    DROP COLUMN registration_status,
    DROP COLUMN employment_type,
    DROP COLUMN termination_date,
    DROP COLUMN hire_date;
