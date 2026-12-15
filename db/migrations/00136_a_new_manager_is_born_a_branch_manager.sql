-- 00136 -- M17-04 (ADR 0052 Ç1; docs/plan/m17-ik.md M17-04): a manager row written after this file is born a branch
-- manager with no scope ('locations', no scope row: it sees nothing until an owner gives it a branch).
--
-- NORMATIVE SOURCES: ADR 0052 Ç1 ("göçten sonra yeni bir manager satırının varsayılanı locations'tır"; "the default
-- moves in the migration of the card where a branch manager can first be born" -- this card, where every panel surface
-- applies the scope); 00122 (the mode, the generation, the trigger that holds an owner to 'all' on every write and
-- brings a revived manager back as 'locations'); the M17-04 card's "Down kemeri".
--
-- WHY THE DEFAULT. The identity definer writes a manager's row without naming scope_mode (the invitation's acceptance,
-- 00085), and so does every other INSERT that does not name it: with the DEFAULT 'all' every new manager would be born
-- head office, silently. From here on the panel filters by the scope (M17-04), so the DEFAULT can be the fail-closed
-- one. An owner row is unaffected: 00122's BEFORE trigger writes 'all' on every owner write, whatever the DEFAULT says.
-- Rows that exist when this runs are NOT touched: a manager born between M17-03 and this file stays head office ('all'),
-- as ADR 0052 Ç1 says.
--
-- WHAT IT DOES NOT CHANGE. Demoting an owner to a manager ("Make manager", an UPDATE of role) does not read the DEFAULT:
-- 00122's trigger keeps the row's 'all' (the user's decision of 2026-12-14 -- the demotion writes no mode and no new
-- generation; the owner narrows it on the Managers page). internal/adminauth TestMemberships_MakeManagerKeepsAll pins it.
--
-- A catalogue change only (a constant DEFAULT): no row is rewritten. ACCESS EXCLUSIVE on admin_users for the ALTER,
-- given up after a second behind a long reader (every panel request reads admin_users).

-- +goose Up
SET LOCAL lock_timeout = '1s';

ALTER TABLE public.admin_users ALTER COLUMN scope_mode SET DEFAULT 'locations';

-- +goose Down
-- 🔴 A BELT, NOT THE CONTROL (the card). This Down only moves the DEFAULT back to 'all'; it changes no row. What would
-- leak after a rollback is the PREVIOUS BINARY, which does not filter by the scope: every branch manager would read the
-- whole business. So while ANY membership is 'locations' -- whatever its status, whatever its unlinked_at (a disabled or
-- refused row can come back) -- this Down refuses and changes nothing. The predicate is scope_mode alone; it is not a
-- tappa_app predicate (the migration runs as tappa_owner). The control is M17-11's precondition for rolling the binary
-- back.
SET LOCAL lock_timeout = '1s';

-- Locked before it is looked at: between an unlocked EXISTS and the ALTER a manager could be born 'locations'.
LOCK TABLE public.admin_users IN ACCESS EXCLUSIVE MODE;

-- 🔴 ONLY A ROLE THAT SEES EVERY ROW MAY JUDGE "NO ROW" (00082's and 00122's guard): admin_users is FORCE ROW LEVEL
-- SECURITY, so a runner that is neither superuser nor BYPASSRLS would see no row and pass.
-- +goose StatementBegin
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_roles
                    WHERE rolname = current_user AND (rolsuper OR rolbypassrls)) THEN
        RAISE EXCEPTION 'migration 00136 Down: the running role is neither superuser nor BYPASSRLS; under FORCE ROW LEVEL SECURITY it would see no ''locations'' membership. Run the migrations as tappa_owner. Nothing was changed.'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
    IF EXISTS (SELECT 1 FROM public.admin_users WHERE scope_mode = 'locations') THEN
        RAISE EXCEPTION 'migration 00136 Down: a membership is scoped to locations; a binary that does not apply the scope would show it the whole business. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

ALTER TABLE public.admin_users ALTER COLUMN scope_mode SET DEFAULT 'all';
