-- 00164 -- M17-39 choice 6 (ADR 0052; ADR 0053 §2.2 and its Phase E note): the lock snapshot's planned minutes.
--
-- A locked week's Planned and Difference are the snapshot's, not the live plan's: the plan can still be written in a
-- locked week (ADR 0053 §2.2), so a change after the lock moves neither figure. planned_minutes is on EVERY row, a
-- visitor's included (the plan is per unit); 0 = no plan. Overtime is not stored: it is the frozen unit minutes less the
-- frozen Fixed, and Fixed is 00163's owed_minutes (T7 (a)) -- no second copy that could drift.
--
-- figures_version 2 = this migration's column too (00163's 1 stays a valid version: its rows carry no plan). The
-- freezer writes 2 from this migration on.
--
-- The CHECKs, by name (added to 00163's, which this file leaves alone but _version_known, redefined):
--   _version_known          the version is NULL, 1 or 2;
--   _planned_from_v2        the version is 2 exactly when planned_minutes is set (NULL and 1 rows carry no plan);
--   _visitor_has_no_fixed   a visitor row carries no Fixed (owed_minutes);
--   _planned_range          planned minutes are never negative.
--
-- 🔴 THE DOWN LOSES FROZEN PLANNED MINUTES, SO IT REFUSES ONCE A VERSION 2 ROW EXISTS -- FOR GOOD (00163's rule: the
-- snapshot is append-only). After the first version 2 snapshot a rollback is a forward migration or a code rollback that
-- leaves the column in place, never this Down (deploy/README.md).

-- +goose Up
SET LOCAL lock_timeout = '1s';

ALTER TABLE public.work_week_lock_people
    ADD COLUMN planned_minutes bigint,
    DROP CONSTRAINT work_week_lock_people_version_known,
    ADD CONSTRAINT work_week_lock_people_version_known
        CHECK (figures_version IS NULL OR figures_version IN (1, 2)),
    ADD CONSTRAINT work_week_lock_people_planned_from_v2
        CHECK ((figures_version IS NOT DISTINCT FROM 2) = (planned_minutes IS NOT NULL)),
    ADD CONSTRAINT work_week_lock_people_visitor_has_no_fixed
        CHECK (home OR owed_minutes IS NULL),
    ADD CONSTRAINT work_week_lock_people_planned_range
        CHECK (planned_minutes IS NULL OR planned_minutes >= 0);

-- --- tappa_app (ADR 0028 §1's `arwd` rule) ---------------------------------------------------------------------------
-- 00163's reach, widened by planned_minutes: SELECT every column, INSERT every column but id and created_at.
REVOKE ALL ON public.work_week_lock_people FROM tappa_app;
GRANT SELECT (id, tenant_id, lock_id, employee_id, total_minutes, rows_seen, home, created_at,
              figures_version, worked_minutes, unbucketed, credit_days, owed_minutes, overtime_applies, planned_minutes)
    ON public.work_week_lock_people TO tappa_app;
GRANT INSERT (tenant_id, lock_id, employee_id, total_minutes, rows_seen, home,
              figures_version, worked_minutes, unbucketed, credit_days, owed_minutes, overtime_applies, planned_minutes)
    ON public.work_week_lock_people TO tappa_app;

-- +goose Down
-- 00163's two guards: the runner first (FORCE RLS), then the row guard under the table's own lock, with lock_timeout.
SET LOCAL lock_timeout = '1s';

-- +goose StatementBegin
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_roles
                    WHERE rolname = current_user AND (rolsuper OR rolbypassrls)) THEN
        RAISE EXCEPTION 'migration 00164 Down: the running role is neither superuser nor BYPASSRLS; under FORCE ROW LEVEL SECURITY it would see no snapshot row and drop the planned minutes unseen. Run the migrations as tappa_owner. Nothing was changed.'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
END
$$;
-- +goose StatementEnd

LOCK TABLE public.work_week_lock_people IN ACCESS EXCLUSIVE MODE;

-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM public.work_week_lock_people WHERE figures_version = 2) THEN
        RAISE EXCEPTION 'migration 00164 Down: work_week_lock_people holds version 2 Phase E figures; going down would lose them. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

-- The column's grants go with it; the rest are 00163's again.
ALTER TABLE public.work_week_lock_people
    DROP CONSTRAINT work_week_lock_people_planned_range,
    DROP CONSTRAINT work_week_lock_people_visitor_has_no_fixed,
    DROP CONSTRAINT work_week_lock_people_planned_from_v2,
    DROP CONSTRAINT work_week_lock_people_version_known,
    DROP COLUMN planned_minutes,
    ADD CONSTRAINT work_week_lock_people_version_known
        CHECK (figures_version IS NULL OR figures_version IN (1));
