-- 00143 -- M17-12 round 2 (ADR 0052 "M17-12 uygulama notu", madde 12): the security review's findings on 00142, which
-- is applied and is not edited.
--
-- (D2) THE PLAN LOCK AT COMMIT. 00142's lock belt measures clock_timestamp() when the row is inserted: a write at
-- Sunday 23:59:59.9 whose transaction commits after Monday 00:00 would leave a row in a week that has just locked.
-- Two DEFERRABLE INITIALLY DEFERRED constraint triggers bind the same function, shift_plan_week_is_open(), again
-- -- on planned_shifts and on shift_log's 'removed' children -- so the week is measured once more at commit. The
-- INSERT-time triggers stay: they give the early, clear refusal. Same SQLSTATE (TS001) and the same constraint
-- name (shift_plan_week_is_open), so M17-14 maps one error. Same scope (the card's choice 6): the tappa_app session
-- alone -- a deferred trigger runs as the role current at commit.
--
-- (D1, D6) THE KEYS ARE INDEXED ON THE REFERENCING SIDE. 00142 left shift_templates with a PARTIAL tenant_id index
-- alone (live names), and the department and writer keys of the plan, the log and the templates -- and the template
-- slots' employee key -- without an index that leads with their columns: a RESTRICT check on deleting a department,
-- an admin or an employee would scan. shift_log's writer key is already led by shift_log_tenant_writer_at_idx
-- (tenant_id, created_by, created_at), its parent key by shift_log_tenant_parent_idx, and every location key and
-- the plan's employee key by 00142's indexes. Two keys stay unindexed, by name: shift_log's shift key (a plan row is
-- never deleted -- append-only for every role) and its template key (a template is never deleted outright -- no
-- DELETE grant, a soft delete; only the owner's hand could, and the walk's set-aside).
--
-- (D3) A SELF-CHECK OF THE REACH, the way 00123 and 00127 check theirs: after this file, the four tables are ENABLE
-- and FORCE ROW LEVEL SECURITY with their policy, tappa_app holds exactly 00142's reach (no UPDATE but
-- shift_templates.deleted_by, no DELETE, TRUNCATE, TRIGGER or REFERENCES, no INSERT of an id, a created_at or a
-- deletion), and PUBLIC and the product's other roles (the resolver, the identity definer, the holding definer, the feed
-- writer: 00127's named roles) reach nothing -- also through a role membership. Otherwise
-- the migration refuses (55000) and nothing is changed.
--
-- LOCKS. The four tables are new and written by no deployed binary yet (M17-14 is their first writer); the indexes
-- take SHARE on them and the constraint triggers SHARE ROW EXCLUSIVE, until the commit. No other table is touched
-- (a constraint trigger with no FROM names no second table). lock_timeout comes first.

-- +goose Up
SET LOCAL lock_timeout = '1s';

-- +goose StatementBegin
DO $$
BEGIN
    IF pg_catalog.to_regclass('public.planned_shifts') IS NULL OR pg_catalog.to_regclass('public.shift_log') IS NULL
       OR pg_catalog.to_regclass('public.shift_templates') IS NULL OR pg_catalog.to_regclass('public.shift_template_slots') IS NULL
       OR pg_catalog.to_regprocedure('public.shift_plan_week_is_open()') IS NULL THEN
        RAISE EXCEPTION 'migration 00143 (M17-12) holds 00142''s plan lock at commit, and 00142''s tables or its lock function are not there. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF pg_catalog.to_regclass('public.shift_templates_tenant_location_idx') IS NOT NULL
       OR EXISTS (SELECT 1 FROM pg_catalog.pg_trigger AS g
                   WHERE g.tgname IN ('planned_shifts_week_is_still_open', 'shift_log_week_is_still_open')) THEN
        RAISE EXCEPTION 'migration 00143 (M17-12): its indexes or its commit-time triggers are already there. Migrate in order. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

-- (D1) An unconditional tenant-led index on the templates (CLAUDE.md §6's fifth); a unit's templates, deleted ones too.
CREATE INDEX shift_templates_tenant_location_idx ON shift_templates (tenant_id, location_id);
-- (D6) The referencing side of the department and writer keys.
CREATE INDEX planned_shifts_tenant_department_idx ON planned_shifts (tenant_id, department_id);
CREATE INDEX planned_shifts_tenant_writer_idx ON planned_shifts (tenant_id, created_by);
CREATE INDEX shift_log_tenant_department_idx ON shift_log (tenant_id, department_id);
CREATE INDEX shift_templates_tenant_department_idx ON shift_templates (tenant_id, department_id);
CREATE INDEX shift_templates_tenant_writer_idx ON shift_templates (tenant_id, created_by);
CREATE INDEX shift_templates_tenant_deleter_idx ON shift_templates (tenant_id, deleted_by);
CREATE INDEX shift_template_slots_tenant_employee_idx ON shift_template_slots (tenant_id, employee_id);

-- (D2) The week, measured again at commit. 00142's function asserts AFTER, ROW, INSERT and the two tables, which a
-- constraint trigger is.
CREATE CONSTRAINT TRIGGER planned_shifts_week_is_still_open
    AFTER INSERT ON planned_shifts
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW EXECUTE FUNCTION public.shift_plan_week_is_open();
CREATE CONSTRAINT TRIGGER shift_log_week_is_still_open
    AFTER INSERT ON shift_log
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW
    WHEN (NEW.kind = 'removed')
    EXECUTE FUNCTION public.shift_plan_week_is_open();

-- (D3) The reach, read back.
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM (VALUES ('public.planned_shifts'), ('public.shift_log'), ('public.shift_templates'),
                                     ('public.shift_template_slots')) AS t(name)
                 JOIN pg_catalog.pg_class AS c ON c.oid = t.name::pg_catalog.regclass
                WHERE NOT c.relrowsecurity OR NOT c.relforcerowsecurity
                   OR NOT EXISTS (SELECT 1 FROM pg_catalog.pg_policy AS p WHERE p.polrelid = c.oid)) THEN
        RAISE EXCEPTION 'migration 00143 (M17-12): one of the shift plan''s four tables is not ENABLE and FORCE ROW LEVEL SECURITY with its policy. Fix it by hand, then migrate again. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF EXISTS (SELECT 1 FROM (VALUES ('public.planned_shifts'), ('public.shift_log'), ('public.shift_templates'),
                                     ('public.shift_template_slots')) AS t(name)
                WHERE pg_catalog.has_table_privilege('tappa_app', t.name, 'DELETE')
                   OR pg_catalog.has_table_privilege('tappa_app', t.name, 'TRUNCATE')
                   OR pg_catalog.has_table_privilege('tappa_app', t.name, 'TRIGGER')
                   OR pg_catalog.has_any_column_privilege('tappa_app', t.name, 'REFERENCES'))
       OR pg_catalog.has_any_column_privilege('tappa_app', 'public.planned_shifts', 'UPDATE')
       OR pg_catalog.has_any_column_privilege('tappa_app', 'public.shift_log', 'UPDATE')
       OR pg_catalog.has_any_column_privilege('tappa_app', 'public.shift_template_slots', 'UPDATE')
       OR EXISTS (SELECT 1 FROM pg_catalog.pg_attribute AS a
                   WHERE a.attrelid = 'public.shift_templates'::pg_catalog.regclass AND a.attnum > 0 AND NOT a.attisdropped
                     AND a.attname <> 'deleted_by'
                     AND pg_catalog.has_column_privilege('tappa_app', a.attrelid, a.attnum, 'UPDATE'))
       OR EXISTS (SELECT 1 FROM (VALUES ('public.planned_shifts', 'id'), ('public.planned_shifts', 'created_at'),
                                        ('public.shift_log', 'id'), ('public.shift_log', 'created_at'),
                                        ('public.shift_templates', 'id'), ('public.shift_templates', 'created_at'),
                                        ('public.shift_templates', 'deleted_by'), ('public.shift_templates', 'deleted_at'),
                                        ('public.shift_template_slots', 'id')) AS v(rel, col)
                   WHERE pg_catalog.has_column_privilege('tappa_app', v.rel, v.col, 'INSERT')) THEN
        RAISE EXCEPTION 'migration 00143 (M17-12): tappa_app reaches the shift plan beyond 00142''s grants (an UPDATE but shift_templates.deleted_by, a DELETE, TRUNCATE, TRIGGER or REFERENCES, or an insert of an id, a created_at or a deletion). Fix it by hand, then migrate again. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
    IF EXISTS (SELECT 1 FROM (VALUES ('public.planned_shifts'), ('public.shift_log'), ('public.shift_templates'),
                                     ('public.shift_template_slots')) AS t(name)
                CROSS JOIN (VALUES ('SELECT'), ('INSERT'), ('UPDATE'), ('REFERENCES')) AS v(verb)
                WHERE pg_catalog.has_any_column_privilege('public', t.name, v.verb))
       OR EXISTS (SELECT 1 FROM (VALUES ('public.planned_shifts'), ('public.shift_log'), ('public.shift_templates'),
                                        ('public.shift_template_slots')) AS t(name)
                   CROSS JOIN (VALUES ('DELETE'), ('TRUNCATE'), ('TRIGGER')) AS v(verb)
                   WHERE pg_catalog.has_table_privilege('public', t.name, v.verb))
       OR EXISTS (SELECT 1 FROM (VALUES ('public.planned_shifts'), ('public.shift_log'), ('public.shift_templates'),
                                        ('public.shift_template_slots')) AS t(name)
                   CROSS JOIN pg_catalog.pg_roles AS r
                   WHERE r.rolname IN ('tappa_resolver', 'tappa_identitydefiner', 'tappa_holdingdefiner', 'tappa_feedwriter')
                     AND (pg_catalog.has_any_column_privilege(r.oid, t.name::pg_catalog.regclass, 'SELECT')
                          OR pg_catalog.has_any_column_privilege(r.oid, t.name::pg_catalog.regclass, 'INSERT')
                          OR pg_catalog.has_any_column_privilege(r.oid, t.name::pg_catalog.regclass, 'UPDATE')
                          OR pg_catalog.has_any_column_privilege(r.oid, t.name::pg_catalog.regclass, 'REFERENCES')
                          OR pg_catalog.has_table_privilege(r.oid, t.name::pg_catalog.regclass, 'DELETE')
                          OR pg_catalog.has_table_privilege(r.oid, t.name::pg_catalog.regclass, 'TRUNCATE')
                          OR pg_catalog.has_table_privilege(r.oid, t.name::pg_catalog.regclass, 'TRIGGER'))) THEN
        RAISE EXCEPTION 'migration 00143 (M17-12): PUBLIC, tappa_resolver, tappa_identitydefiner, tappa_holdingdefiner or tappa_feedwriter holds a privilege on the shift plan''s tables -- also through a role membership. Fix it by hand, then migrate again. Nothing was changed.'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;
END
$$;
-- +goose StatementEnd

-- +goose Down
-- Takes the commit-time re-check and the key indexes away; 00142's INSERT-time belt and the tables stay. The four
-- tables are taken first, in one statement; no other table is touched.
SET LOCAL lock_timeout = '1s';
LOCK TABLE public.planned_shifts, public.shift_log, public.shift_templates, public.shift_template_slots IN ACCESS EXCLUSIVE MODE;
DROP TRIGGER shift_log_week_is_still_open ON public.shift_log;
DROP TRIGGER planned_shifts_week_is_still_open ON public.planned_shifts;
DROP INDEX public.shift_template_slots_tenant_employee_idx;
DROP INDEX public.shift_templates_tenant_deleter_idx;
DROP INDEX public.shift_templates_tenant_writer_idx;
DROP INDEX public.shift_templates_tenant_department_idx;
DROP INDEX public.shift_log_tenant_department_idx;
DROP INDEX public.planned_shifts_tenant_writer_idx;
DROP INDEX public.planned_shifts_tenant_department_idx;
DROP INDEX public.shift_templates_tenant_location_idx;
