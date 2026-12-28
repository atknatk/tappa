-- 00163 -- M17-38 choice 10 (ADR 0052; ADR 0053 §2.2 and its Phase E note): the lock snapshot's overtime columns.
--
-- A locked week's overtime is read from its snapshot, never from the live chain (choice 11; T7 (a), the user's answer
-- 2026-12-24): the snapshot's person row gains the week's frozen figures -- the full run's worked minutes, the punches no
-- business day took, the leave credit days (a count: no leave type, no reason), the frozen obligation and the frozen
-- eligibility bit (T10 (a): monthly pay + full time + a contract, at the lock). The pay type itself, the leave type and
-- the name are still not carried (ADR 0053 §3.2's Phase E sentence).
--
-- figures_version is THE ANSWER to "is this row Phase D's?": NULL = a Phase D snapshot (none of these columns), 1 = this
-- migration's columns. M17-39's 00164 widens the set. A reader reads a column's presence from the version, never from
-- a NULL's guess.
--
-- The CHECKs, by name (a home row is the unit's own staff; a visitor's week is scored at their home unit):
--   _version_known         the version is NULL or 1;
--   _pre_phase_e           no version: every column of this file is NULL;
--   _home_frozen           a version on a home row: worked, unbucketed, credit days and the eligibility bit are set;
--   _owed_iff_applies      a version on a home row: the obligation is set exactly when the bit is (an ineligible week
--                          owes nothing to freeze);
--   _visitor_has_no_week   a visitor row carries no week figure and, with a version, the bit (GC-03's gate reads it);
--   _ranges                credit days 0..7, minutes and counts never negative.
--
-- The table stays append-only for every role (00161's triggers) and its rows sealed to the lock's own transaction; the
-- grants stay column-level SELECT and INSERT, never UPDATE (ADR 0028 §1's `arwd` rule: the table-level REVOKE first).
--
-- 🔴 THE DOWN LOSES FROZEN FIGURES, SO IT REFUSES ONCE ONE EXISTS -- FOR GOOD. The snapshot is append-only: an unlock
-- writes an event and removes no row, and the release switch turned back removes none either. After the first Phase E
-- snapshot, a rollback is a forward migration or a code rollback that leaves the columns in place (the old code neither
-- reads nor writes them), never this Down (deploy/README.md).

-- +goose Up
SET LOCAL lock_timeout = '1s';

ALTER TABLE public.work_week_lock_people
    ADD COLUMN figures_version  smallint,
    ADD COLUMN worked_minutes   bigint,
    ADD COLUMN unbucketed       integer,
    ADD COLUMN credit_days      smallint,
    ADD COLUMN owed_minutes     bigint,
    ADD COLUMN overtime_applies boolean,
    ADD CONSTRAINT work_week_lock_people_version_known
        CHECK (figures_version IS NULL OR figures_version IN (1)),
    ADD CONSTRAINT work_week_lock_people_pre_phase_e
        CHECK (figures_version IS NOT NULL
               OR (worked_minutes IS NULL AND unbucketed IS NULL AND credit_days IS NULL
                   AND owed_minutes IS NULL AND overtime_applies IS NULL)),
    ADD CONSTRAINT work_week_lock_people_home_frozen
        CHECK (figures_version IS NULL OR NOT home
               OR (worked_minutes IS NOT NULL AND unbucketed IS NOT NULL AND credit_days IS NOT NULL
                   AND overtime_applies IS NOT NULL)),
    ADD CONSTRAINT work_week_lock_people_owed_iff_applies
        CHECK (figures_version IS NULL OR NOT home
               OR (owed_minutes IS NOT NULL) = coalesce(overtime_applies, false)),
    ADD CONSTRAINT work_week_lock_people_visitor_has_no_week
        CHECK (home
               OR (worked_minutes IS NULL AND unbucketed IS NULL AND credit_days IS NULL AND owed_minutes IS NULL
                   AND (figures_version IS NULL OR overtime_applies IS NOT NULL))),
    ADD CONSTRAINT work_week_lock_people_ranges
        CHECK ((credit_days IS NULL OR credit_days BETWEEN 0 AND 7)
               AND (worked_minutes IS NULL OR worked_minutes >= 0)
               AND (unbucketed IS NULL OR unbucketed >= 0)
               AND (owed_minutes IS NULL OR owed_minutes >= 0));

-- --- tappa_app (ADR 0028 §1's `arwd` rule) ---------------------------------------------------------------------------
-- 00161's reach, widened by this file's columns: SELECT every column, INSERT every column but id and created_at.
REVOKE ALL ON public.work_week_lock_people FROM tappa_app;
GRANT SELECT (id, tenant_id, lock_id, employee_id, total_minutes, rows_seen, home, created_at,
              figures_version, worked_minutes, unbucketed, credit_days, owed_minutes, overtime_applies)
    ON public.work_week_lock_people TO tappa_app;
GRANT INSERT (tenant_id, lock_id, employee_id, total_minutes, rows_seen, home,
              figures_version, worked_minutes, unbucketed, credit_days, owed_minutes, overtime_applies)
    ON public.work_week_lock_people TO tappa_app;

-- +goose Down
-- The runner check first (the table is FORCE RLS: only a role that sees every row judges "no row"), then the row guard
-- under the table's own lock, with lock_timeout (the lock's write path inserts here).
SET LOCAL lock_timeout = '1s';

-- +goose StatementBegin
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_roles
                    WHERE rolname = current_user AND (rolsuper OR rolbypassrls)) THEN
        RAISE EXCEPTION 'migration 00163 Down: the running role is neither superuser nor BYPASSRLS; under FORCE ROW LEVEL SECURITY it would see no snapshot row and drop the Phase E figures unseen. Run the migrations as tappa_owner. Nothing was changed.'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
END
$$;
-- +goose StatementEnd

LOCK TABLE public.work_week_lock_people IN ACCESS EXCLUSIVE MODE;

-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM public.work_week_lock_people WHERE figures_version IS NOT NULL) THEN
        RAISE EXCEPTION 'migration 00163 Down: work_week_lock_people holds Phase E figures; going down would lose them. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

-- The columns' grants go with them; the rest are 00161's again.
ALTER TABLE public.work_week_lock_people
    DROP CONSTRAINT work_week_lock_people_ranges,
    DROP CONSTRAINT work_week_lock_people_visitor_has_no_week,
    DROP CONSTRAINT work_week_lock_people_owed_iff_applies,
    DROP CONSTRAINT work_week_lock_people_home_frozen,
    DROP CONSTRAINT work_week_lock_people_pre_phase_e,
    DROP CONSTRAINT work_week_lock_people_version_known,
    DROP COLUMN overtime_applies,
    DROP COLUMN owed_minutes,
    DROP COLUMN credit_days,
    DROP COLUMN unbucketed,
    DROP COLUMN worked_minutes,
    DROP COLUMN figures_version;
