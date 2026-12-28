-- 00125 -- M17-05: VALIDATE the employee card's constraints 00124 added NOT VALID.
--
-- The hot-table rule (docs/plan/m17-ik.md M17-05; CLAUDE.md §6): 00124's ALTER held ACCESS EXCLUSIVE on
-- employees for a catalogue change only. VALIDATE scans the rows under SHARE UPDATE EXCLUSIVE, which taps
-- and panel writes pass through; a FOREIGN KEY's validation takes ROW SHARE on the dictionary it names.
-- Every row was born NULL or with the DEFAULT, so nothing here can fail on data 00124 found.
--
-- The Down cannot "unvalidate": it puts each constraint back as 00124 wrote it, NOT VALID (the card's
-- table: "NOT VALID hâline döner").

-- +goose Up
SET LOCAL lock_timeout = '1s';

ALTER TABLE employees VALIDATE CONSTRAINT employees_employment_type_known;
ALTER TABLE employees VALIDATE CONSTRAINT employees_registration_status_known;
ALTER TABLE employees VALIDATE CONSTRAINT employees_probation_has_no_registration;
ALTER TABLE employees VALIDATE CONSTRAINT employees_fixed_hours_not_negative;
ALTER TABLE employees VALIDATE CONSTRAINT employees_standard_hours_per_day_sane;
ALTER TABLE employees VALIDATE CONSTRAINT employees_default_pay_type_known;
ALTER TABLE employees VALIDATE CONSTRAINT employees_position_fk;
ALTER TABLE employees VALIDATE CONSTRAINT employees_company_label_fk;

-- +goose Down
SET LOCAL lock_timeout = '1s';

ALTER TABLE public.employees
    DROP CONSTRAINT employees_company_label_fk,
    DROP CONSTRAINT employees_position_fk,
    DROP CONSTRAINT employees_default_pay_type_known,
    DROP CONSTRAINT employees_standard_hours_per_day_sane,
    DROP CONSTRAINT employees_fixed_hours_not_negative,
    DROP CONSTRAINT employees_probation_has_no_registration,
    DROP CONSTRAINT employees_registration_status_known,
    DROP CONSTRAINT employees_employment_type_known,
    ADD CONSTRAINT employees_employment_type_known
        CHECK (employment_type IN ('full_time', 'part_time', 'probation')) NOT VALID,
    ADD CONSTRAINT employees_registration_status_known
        CHECK (registration_status IN ('registered', 'unregistered')) NOT VALID,
    ADD CONSTRAINT employees_probation_has_no_registration
        CHECK (employment_type IS DISTINCT FROM 'probation' OR registration_status IS NULL) NOT VALID,
    ADD CONSTRAINT employees_fixed_hours_not_negative CHECK (fixed_hours >= 0) NOT VALID,
    ADD CONSTRAINT employees_standard_hours_per_day_sane
        CHECK (standard_hours_per_day > 0 AND standard_hours_per_day <= 24) NOT VALID,
    ADD CONSTRAINT employees_default_pay_type_known
        CHECK (default_pay_type IN ('hourly', 'daily', 'monthly')) NOT VALID,
    ADD CONSTRAINT employees_position_fk FOREIGN KEY (position_id, tenant_id)
        REFERENCES public.positions (id, tenant_id) ON DELETE RESTRICT NOT VALID,
    ADD CONSTRAINT employees_company_label_fk FOREIGN KEY (company_label_id, tenant_id)
        REFERENCES public.company_labels (id, tenant_id) ON DELETE RESTRICT NOT VALID;
