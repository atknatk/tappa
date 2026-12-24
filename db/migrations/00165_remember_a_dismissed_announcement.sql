-- 00165 -- M17 Faz E, T21 (a) (docs/plan/m17-ik.md M17-41 "Kapsam — yayın" 3; ADR 0052 "Faz E kapandı" 11; kullanıcı kararı
-- 2026-12-24 (duyuru onay), koordinatör iletti): the overtime release's one-time panel announcement, dismissed per MEMBERSHIP.
--
-- THE NUMBER: 00163 and 00164 are taken on another branch (builder A); this file is 00165 so the two can land in either order.
--
-- THE SMALLEST HONEST STORAGE IS 00128's TABLE. A dismissal is a membership's own display preference -- like a grid's columns,
-- it changes nobody's data and opens nothing -- so it is one more key in admin_preferences' closed set, not a new table:
--   * key   'announce.overtime' -- the one announcement there is; a later announcement is a later migration's key;
--   * value {"dismissed": true}  -- the one value the Go writer (internal/adminauth, preferences.go: Dismiss) stores; the reader
--     counts the row as a dismissal only in that exact shape.
-- The table keeps everything 00128 gave it and this file touches nothing else: CLAUDE.md §6's five (tenant_id NOT NULL, ENABLE +
-- FORCE, the NULLIF policy, the index led by tenant_id), tappa_app's grants (SELECT every column, INSERT four, UPDATE the value;
-- no DELETE -- a dismissal is never undone by the product), the database's clock, the RESTRICT keys. No grant changes, so no
-- privCatalogAllowed row changes (the catalogue reads privileges, and a CHECK is none). No audit row is written for a preference
-- (00128's rule).
--
-- WHO SEES THE ANNOUNCEMENT is not this table's: the panel draws it while the business's Work Hours switch is on and the member is
-- the owner or head office (mode 'all'); a row here only says that THIS membership pressed Dismiss.
--
-- LOCKS: replacing a CHECK takes ACCESS EXCLUSIVE on admin_preferences alone (no other table is named), for the scan of its few
-- rows. Every head-office panel page reads this table, so lock_timeout comes first: a busy table fails the migration instead of
-- queueing the panel behind it.

-- +goose Up
SET LOCAL lock_timeout = '1s';

-- +goose StatementBegin
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_constraint
                    WHERE conrelid = 'public.admin_preferences'::pg_catalog.regclass
                      AND conname = 'admin_preferences_key_known' AND contype = 'c') THEN
        RAISE EXCEPTION 'migration 00165 (T21) widens admin_preferences_key_known, and the constraint is not there. Migrate in order (00128 first). Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF EXISTS (SELECT 1 FROM pg_catalog.pg_constraint
                WHERE conrelid = 'public.admin_preferences'::pg_catalog.regclass
                  AND conname = 'admin_preferences_key_known'
                  AND pg_catalog.pg_get_constraintdef(oid) LIKE '%announce.overtime%') THEN
        RAISE EXCEPTION 'migration 00165 (T21) adds the key announce.overtime, and admin_preferences_key_known already allows it. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

ALTER TABLE public.admin_preferences DROP CONSTRAINT admin_preferences_key_known;
-- THE CLOSED KEY SET (00128's card), one key wider. A new key is a new migration and a new reader.
ALTER TABLE public.admin_preferences ADD CONSTRAINT admin_preferences_key_known
    CHECK (key IN ('shifts.unit', 'shifts.columns', 'workhours.unit', 'workhours.columns', 'panel.branch', 'announce.overtime'));

-- +goose Down
-- Configuration, not evidence (00128's Down drops the whole table for the same reason): the Down removes every dismissal and
-- narrows the set back to 00128's five; a member's next head-office page draws the announcement again. The DELETE runs as the
-- migration's owner (tappa_app holds no DELETE here). Should a row survive it, the narrowed CHECK refuses to come back (23514) and
-- the Down fails whole -- a dismissal is never kept under a set that does not name it. The table is locked first, in one
-- statement, with lock_timeout.
SET LOCAL lock_timeout = '1s';

LOCK TABLE public.admin_preferences IN ACCESS EXCLUSIVE MODE;

DELETE FROM public.admin_preferences WHERE key = 'announce.overtime';
ALTER TABLE public.admin_preferences DROP CONSTRAINT admin_preferences_key_known;
ALTER TABLE public.admin_preferences ADD CONSTRAINT admin_preferences_key_known
    CHECK (key IN ('shifts.unit', 'shifts.columns', 'workhours.unit', 'workhours.columns', 'panel.branch'));
