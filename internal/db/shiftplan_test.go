package db

// shiftplan_test.go -- migration 00142 (M17-12, ADR 0052 "M17-12 uygulama notu"): a unit's shift plan as day
// rows (planned_shifts), its parent/child log (shift_log), its named templates (shift_templates and their
// slots), and their belts -- the actor and the plan lock (the tappa_app session alone, the card's choice 6),
// append-only, the child's fit and the created entry (every role). Everything runs in opTx's transaction,
// rolled back, unless a test says otherwise; the product's statements run as tappa_app in the tenant's context.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/domain/workweek"
)

const (
	shiftPlanFile = "00142_plan_shifts_per_unit.sql"
	// shiftPlanMigration is 00142's number: its Down refuses while one of the four tables holds a row, and the
	// venue domain's tests commit them (the delete refusal) -- the walks set them aside first (aiLaterMigrations).
	shiftPlanMigration = 142
	// sqlstateWeekLocked is the plan lock's SQLSTATE (00142's choice; M17-14 maps it to ErrWeekLocked).
	sqlstateWeekLocked = "TS001"
)

// shiftPlanSetAsideSQL lifts 00142's Down refusal inside a walk's transaction: every row of the four tables.
// The plan and the log are append-only for every role (tappa_forbid_mutation), so the triggers are set aside
// for the statements (the keys' triggers with them, so the order does not matter); the rollback brings the rows
// back.
const shiftPlanSetAsideSQL = `SET LOCAL session_replication_role = replica;
DELETE FROM public.shift_log;
DELETE FROM public.shift_template_slots;
DELETE FROM public.planned_shifts;
DELETE FROM public.shift_templates;
SET LOCAL session_replication_role = origin;`

// shiftPlanDownTables are what 00142's Down locks, in one statement (sorted).
var shiftPlanDownTables = []string{"admin_users", "departments", "employees", "locations", "planned_shifts", "shift_log",
	"shift_template_slots", "shift_templates", "tenants"}

// shiftPlanTables are the four, with tappa_app's reach on each at HEAD (attnum order; "" for none). 00178 (M17-44b)
// appends source to the plan's and the log's SELECT, never to their INSERT (every row writes its DEFAULT).
var shiftPlanTables = []struct {
	name                   string
	selectCols, insertCols string
	updateCols             string
	appendOnly             bool
}{
	{"planned_shifts", "id,tenant_id,employee_id,location_id,department_id,work_date,start_time,end_time,created_by,created_at,source",
		"tenant_id,employee_id,location_id,department_id,work_date,start_time,end_time,created_by", "", true},
	{"shift_log", "id,tenant_id,parent_id,kind,location_id,department_id,shift_id,template_id,source_monday,created_by,created_at,source",
		"tenant_id,parent_id,kind,location_id,department_id,shift_id,template_id,source_monday,created_by", "", true},
	{"shift_templates", "id,tenant_id,location_id,department_id,name,source_monday,created_by,created_at,deleted_by,deleted_at",
		"tenant_id,location_id,department_id,name,source_monday,created_by", "deleted_by", false},
	{"shift_template_slots", "id,tenant_id,template_id,employee_id,day_offset,start_time,end_time,off_code",
		"tenant_id,template_id,employee_id,day_offset,start_time,end_time,off_code", "", false},
}

// planWorld is one business (Europe/Malta, the column's default) with two venues, a department under the
// second, an owner, a colleague admin and an employee at the first.
type planWorld struct {
	tenant, venue, venue2, department, owner, colleague, employee uuid.UUID
}

func planNewWorld(t *testing.T, ctx context.Context, tx pgx.Tx) planWorld {
	t.Helper()
	w := planWorld{tenant: aiTenant(t, ctx, tx), venue: uuid.New(), venue2: uuid.New(), department: uuid.New(), employee: uuid.New()}
	aiExec(t, ctx, tx, `INSERT INTO locations (id, tenant_id, name) VALUES ($1, $2, 'M17-12 Venue'), ($3, $2, 'M17-12 Venue Two')`,
		w.venue, w.tenant, w.venue2)
	aiExec(t, ctx, tx, `INSERT INTO departments (id, tenant_id, location_id, name) VALUES ($1, $2, $3, 'M17-12 Kitchen')`,
		w.department, w.tenant, w.venue2)
	w.owner = aiAdmin(t, ctx, tx, w.tenant, aiEmail())
	w.colleague = aiAdmin(t, ctx, tx, w.tenant, aiEmail())
	aiExec(t, ctx, tx, `INSERT INTO employees (id, tenant_id, location_id, full_name, status, invited_at)
	                    VALUES ($1, $2, $3, 'M17-12 Person', 'active', now())`, w.employee, w.tenant, w.venue)
	return w
}

// planMalta is the business's zone.
func planMalta(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Malta")
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

// planWeek is this week in Malta, shifted by weeks (-1 last week, 0 this week, 2 an open week with room).
func planWeek(t *testing.T, weeks int) workweek.Week {
	t.Helper()
	w := workweek.WeekAt(time.Now(), planMalta(t))
	for ; weeks > 0; weeks-- {
		w = w.Next()
	}
	for ; weeks < 0; weeks++ {
		w = w.Prev()
	}
	return w
}

// planApp runs fn as tappa_app in tenant's context with actor as the transaction's marked actor (uuid.Nil: no
// marker), inside a savepoint (a refusal does not abort the test's transaction).
func planApp(t *testing.T, ctx context.Context, tx pgx.Tx, tenant, actor uuid.UUID, fn func(app pgx.Tx) error) error {
	t.Helper()
	return aiApp(t, ctx, tx, tenant, func(app pgx.Tx) error {
		if actor != uuid.Nil {
			if _, err := app.Exec(ctx, `SELECT set_config('tappa.admin_actor', $1, true)`, actor.String()); err != nil {
				return err
			}
		}
		err := fn(app)
		if _, rerr := app.Exec(ctx, `SELECT set_config('tappa.admin_actor', '', true)`); rerr != nil && err == nil {
			err = rerr
		}
		return err
	})
}

// planAppExec is planApp for one statement.
func planAppExec(t *testing.T, ctx context.Context, tx pgx.Tx, tenant, actor uuid.UUID, sql string, args ...any) error {
	t.Helper()
	return planApp(t, ctx, tx, tenant, actor, func(app pgx.Tx) error {
		_, err := app.Exec(ctx, sql, args...)
		return err
	})
}

const (
	planParentSQL = `INSERT INTO shift_log (tenant_id, kind, location_id, department_id, created_by)
	                 VALUES ($1, 'replace_days', $2, $3, $4) RETURNING id`
	planRowSQL = `INSERT INTO planned_shifts (tenant_id, employee_id, location_id, department_id, work_date, start_time, end_time, created_by)
	              VALUES ($1, $2, $3, $4, $5::date, '09:00', '17:00', $6) RETURNING id`
	planChildSQL = `INSERT INTO shift_log (tenant_id, parent_id, kind, location_id, department_id, shift_id, created_by)
	                VALUES ($1, $2, $3, $4, $5, $6, $7)`
)

// planWrite is one replace write as the product sends it: the parent entry, the row on day and its 'created'
// child, in q (the caller's role and context), written by writer.
func planWrite(ctx context.Context, q pgx.Tx, tenant, employee, loc uuid.UUID, dep any, day string, writer uuid.UUID) (parent, shift uuid.UUID, err error) {
	if err = q.QueryRow(ctx, planParentSQL, tenant, loc, dep, writer).Scan(&parent); err != nil {
		return
	}
	if err = q.QueryRow(ctx, planRowSQL, tenant, employee, loc, dep, day, writer).Scan(&shift); err != nil {
		return
	}
	_, err = q.Exec(ctx, planChildSQL, tenant, parent, "created", loc, dep, shift, writer)
	return
}

// planOwnerWrite is planWrite as the owner (no belt but the child's fit and the created entry binds it).
func planOwnerWrite(t *testing.T, ctx context.Context, tx pgx.Tx, w planWorld, loc uuid.UUID, dep any, day string) (parent, shift uuid.UUID) {
	t.Helper()
	parent, shift, err := planWrite(ctx, tx, w.tenant, w.employee, loc, dep, day, w.owner)
	if err != nil {
		t.Fatalf("PREMISE: the owner's plan write on %s: %v", day, err)
	}
	return parent, shift
}

// ------------------------------------------------------------- the schema --

// TestShiftPlan00142_TheFiveAndTheReach: each of the four tables is born with CLAUDE.md §6's five (tenant_id
// NOT NULL, ENABLE + FORCE, one USING + WITH CHECK policy on the NULLIF expression, an index led by tenant_id,
// tappa_app's narrow grant); tappa_app's columns per verb are the card's lists exactly, it holds no DELETE,
// TRUNCATE, TRIGGER or REFERENCES; PUBLIC and every other product role reach nothing; the triggers are bound as
// the migration says; and the six functions are INVOKER, owned by tappa_owner, EXECUTE in the owner alone but
// tappa_local_day_start's, which tappa_app executes.
func TestShiftPlan00142_TheFiveAndTheReach(t *testing.T) {
	ctx, tx := opTx(t)
	for _, tb := range shiftPlanTables {
		rel := "public." + tb.name
		var enabled, forced bool
		if err := tx.QueryRow(ctx, `SELECT relrowsecurity, relforcerowsecurity FROM pg_class WHERE oid = $1::regclass`, rel).Scan(&enabled, &forced); err != nil {
			t.Fatal(err)
		}
		if !enabled || !forced {
			t.Errorf("%s: ENABLE=%v FORCE=%v, want both", tb.name, enabled, forced)
		}
		var using, check string
		if err := tx.QueryRow(ctx, `SELECT pg_get_expr(polqual, polrelid), pg_get_expr(polwithcheck, polrelid) FROM pg_policy
		                             WHERE polrelid = $1::regclass`, rel).Scan(&using, &check); err != nil {
			t.Fatalf("%s: the one policy: %v", tb.name, err)
		}
		for _, e := range []string{using, check} {
			if !strings.Contains(e, "NULLIF(current_setting('app.tenant_id'::text, true), ''::text)") || !strings.HasPrefix(e, "(tenant_id = ") {
				t.Errorf("%s: the policy reads %q, want tenant_id against the NULLIF context (ADR 0002)", tb.name, e)
			}
		}
		if opInt(t, ctx, tx, `SELECT count(*) FROM pg_attribute WHERE attrelid = $1::regclass AND attname = 'tenant_id' AND attnotnull`, rel) != 1 {
			t.Errorf("%s: tenant_id is not NOT NULL", tb.name)
		}
		if opInt(t, ctx, tx, `SELECT count(*) FROM pg_index i
		                        JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = i.indkey[0]
		                       WHERE i.indrelid = $1::regclass AND a.attname = 'tenant_id'`, rel) == 0 {
			t.Errorf("%s: no index is led by tenant_id", tb.name)
		}
		for _, c := range []struct{ priv, want string }{
			{"SELECT", tb.selectCols}, {"INSERT", tb.insertCols}, {"UPDATE", tb.updateCols}, {"REFERENCES", ""},
		} {
			if got := opColumns(t, ctx, tx, "tappa_app", tb.name, c.priv); got != c.want {
				t.Errorf("tappa_app %s on %s = %q, want %q", c.priv, tb.name, got, c.want)
			}
		}
		for _, verb := range []string{"DELETE", "TRUNCATE", "TRIGGER"} {
			if opInt(t, ctx, tx, `SELECT has_table_privilege('tappa_app', $1::regclass, $2)::int`, rel, verb) != 0 {
				t.Errorf("tappa_app holds %s on %s", verb, tb.name)
			}
		}
		for _, role := range []string{"public", "tappa_identitydefiner", "tappa_resolver", "tappa_opdefiner", "tappa_operator", "tappa_holdingdefiner", "tappa_feedwriter"} {
			if n := opInt(t, ctx, tx, `SELECT (has_any_column_privilege($1, $2::regclass, 'SELECT')
			                                  OR has_any_column_privilege($1, $2::regclass, 'INSERT')
			                                  OR has_any_column_privilege($1, $2::regclass, 'UPDATE')
			                                  OR has_table_privilege($1, $2::regclass, 'DELETE'))::int`, role, rel); n != 0 {
				t.Errorf("%s reaches %s", role, tb.name)
			}
		}
	}

	wantTriggers := map[string][]string{
		"planned_shifts": {
			"CREATE CONSTRAINT TRIGGER planned_shifts_carry_a_created_entry AFTER INSERT ON public.planned_shifts DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION planned_shifts_carry_a_created_entry()",
			// 00178 (M17-44b): the closure's belt.
			"CREATE TRIGGER planned_shifts_follow_the_connection AFTER INSERT ON public.planned_shifts FOR EACH ROW EXECUTE FUNCTION shift_plan_follows_the_connection()",
			"CREATE TRIGGER planned_shifts_name_the_actor AFTER INSERT ON public.planned_shifts FOR EACH ROW EXECUTE FUNCTION shift_plan_names_the_actor()",
			"CREATE TRIGGER planned_shifts_no_mutation BEFORE DELETE OR UPDATE ON public.planned_shifts FOR EACH ROW EXECUTE FUNCTION tappa_forbid_mutation()",
			"CREATE TRIGGER planned_shifts_no_truncate BEFORE TRUNCATE ON public.planned_shifts FOR EACH STATEMENT EXECUTE FUNCTION tappa_forbid_mutation()",
			"CREATE TRIGGER planned_shifts_week_is_open AFTER INSERT ON public.planned_shifts FOR EACH ROW EXECUTE FUNCTION shift_plan_week_is_open()",
			// 00143 (D2): the same measurement again at commit.
			"CREATE CONSTRAINT TRIGGER planned_shifts_week_is_still_open AFTER INSERT ON public.planned_shifts DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION shift_plan_week_is_open()",
		},
		"shift_log": {
			"CREATE TRIGGER shift_log_child_fits_its_parent AFTER INSERT ON public.shift_log FOR EACH ROW WHEN ((new.parent_id IS NOT NULL)) EXECUTE FUNCTION shift_log_child_fits_its_parent()",
			"CREATE TRIGGER shift_log_follows_the_connection AFTER INSERT ON public.shift_log FOR EACH ROW EXECUTE FUNCTION shift_plan_follows_the_connection()",
			"CREATE TRIGGER shift_log_name_the_actor AFTER INSERT ON public.shift_log FOR EACH ROW EXECUTE FUNCTION shift_plan_names_the_actor()",
			"CREATE TRIGGER shift_log_no_mutation BEFORE DELETE OR UPDATE ON public.shift_log FOR EACH ROW EXECUTE FUNCTION tappa_forbid_mutation()",
			"CREATE TRIGGER shift_log_no_truncate BEFORE TRUNCATE ON public.shift_log FOR EACH STATEMENT EXECUTE FUNCTION tappa_forbid_mutation()",
			"CREATE TRIGGER shift_log_week_is_open AFTER INSERT ON public.shift_log FOR EACH ROW WHEN ((new.kind = 'removed'::text)) EXECUTE FUNCTION shift_plan_week_is_open()",
			"CREATE CONSTRAINT TRIGGER shift_log_week_is_still_open AFTER INSERT ON public.shift_log DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN ((new.kind = 'removed'::text)) EXECUTE FUNCTION shift_plan_week_is_open()",
		},
		"shift_templates": {
			"CREATE TRIGGER shift_templates_name_the_actor AFTER INSERT OR UPDATE ON public.shift_templates FOR EACH ROW EXECUTE FUNCTION shift_plan_names_the_actor()",
			"CREATE TRIGGER shift_templates_stamp_the_deletion BEFORE INSERT OR UPDATE ON public.shift_templates FOR EACH ROW EXECUTE FUNCTION shift_templates_stamp_the_deletion()",
		},
		"shift_template_slots": {},
	}
	for tb, want := range wantTriggers {
		rows, err := tx.Query(ctx, `SELECT pg_get_triggerdef(oid) FROM pg_trigger WHERE tgrelid = $1::regclass AND NOT tgisinternal ORDER BY tgname`, "public."+tb)
		if err != nil {
			t.Fatal(err)
		}
		got, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s's triggers are\n  %s\nwant\n  %s", tb, strings.Join(got, "\n  "), strings.Join(want, "\n  "))
		}
	}

	for _, fn := range []struct {
		sig     string
		appExec bool
	}{
		{"public.tappa_local_day_start(date, text)", true},
		{"public.shift_plan_names_the_actor()", false},
		{"public.shift_plan_week_is_open()", false},
		{"public.shift_log_child_fits_its_parent()", false},
		{"public.planned_shifts_carry_a_created_entry()", false},
		{"public.shift_templates_stamp_the_deletion()", false},
		{"public.shift_plan_follows_the_connection()", false}, // 00178 (M17-44b)
	} {
		var owner string
		var definer, appExec, publicExec bool
		var config []string
		if err := tx.QueryRow(ctx, `SELECT pg_get_userbyid(p.proowner), p.prosecdef, coalesce(p.proconfig, '{}'),
		                                    has_function_privilege('tappa_app', p.oid, 'EXECUTE'),
		                                    EXISTS (SELECT 1 FROM aclexplode(coalesce(p.proacl, acldefault('f', p.proowner))) a WHERE a.grantee = 0)
		                               FROM pg_proc p WHERE p.oid = $1::regprocedure`, fn.sig).Scan(&owner, &definer, &config, &appExec, &publicExec); err != nil {
			t.Fatalf("%s: %v", fn.sig, err)
		}
		if owner != "tappa_owner" || definer || appExec != fn.appExec || publicExec || !slices.Contains(config, "search_path=pg_catalog, pg_temp") {
			t.Errorf("%s: owner=%s definer=%v tappa_app EXECUTE=%v PUBLIC EXECUTE=%v config=%v, want tappa_owner, INVOKER, %v, none, the pinned search_path",
				fn.sig, owner, definer, appExec, publicExec, config, fn.appExec)
		}
	}
}

// TestRLS_ShiftPlan_TenantIsolation is the isolation test (CLAUDE.md §8), UNFILTERED, for each of the four
// tables: A's connection counts its own rows and none of B's (the positive control is A's own rows); a
// connection with no tenant context counts none; the owner sees both (the premise); an insert naming B's
// tenant from A's context -- B's own admin marked as the actor -- is refused by the policy's WITH CHECK.
func TestRLS_ShiftPlan_TenantIsolation(t *testing.T) {
	ctx, tx := opTx(t)
	a, b := planNewWorld(t, ctx, tx), planNewWorld(t, ctx, tx)
	day := planWeek(t, 2).Monday().String()
	monday := planWeek(t, 0).Monday().String()
	templates := map[uuid.UUID]uuid.UUID{}
	for _, w := range []planWorld{a, b} {
		if err := planApp(t, ctx, tx, w.tenant, w.owner, func(app pgx.Tx) error {
			if _, _, err := planWrite(ctx, app, w.tenant, w.employee, w.venue, nil, day, w.owner); err != nil {
				return err
			}
			var tpl uuid.UUID
			if err := app.QueryRow(ctx, `INSERT INTO shift_templates (tenant_id, location_id, name, source_monday, created_by)
			                             VALUES ($1, $2, 'Week A', $3::date, $4) RETURNING id`, w.tenant, w.venue, monday, w.owner).Scan(&tpl); err != nil {
				return err
			}
			templates[w.tenant] = tpl
			_, err := app.Exec(ctx, `INSERT INTO shift_template_slots (tenant_id, template_id, employee_id, day_offset, start_time, end_time)
			                         VALUES ($1, $2, $3, 0, '09:00', '17:00')`, w.tenant, tpl, w.employee)
			return err
		}); err != nil {
			t.Fatalf("PREMISE: the product's own writes in its own business: %v", err)
		}
	}
	own := map[string]int64{"planned_shifts": 1, "shift_log": 2, "shift_templates": 1, "shift_template_slots": 1}
	for _, tb := range shiftPlanTables {
		if n := opInt(t, ctx, tx, `SELECT count(*) FROM `+tb.name+` WHERE tenant_id = ANY ($1)`, []uuid.UUID{a.tenant, b.tenant}); n != 2*own[tb.name] {
			t.Fatalf("PREMISE: the owner sees %d rows of %s for the two businesses, want %d", n, tb.name, 2*own[tb.name])
		}
		var seen int64
		if err := aiApp(t, ctx, tx, a.tenant, func(app pgx.Tx) error {
			return app.QueryRow(ctx, `SELECT count(*) FROM `+tb.name).Scan(&seen)
		}); err != nil {
			t.Fatal(err)
		}
		if seen != own[tb.name] {
			t.Errorf("A's connection sees %d rows of %s with no filter, want %d (its own)", seen, tb.name, own[tb.name])
		}
		if err := aiApp(t, ctx, tx, uuid.Nil, func(app pgx.Tx) error {
			return app.QueryRow(ctx, `SELECT count(*) FROM `+tb.name).Scan(&seen)
		}); err != nil {
			t.Fatal(err)
		}
		if seen != 0 {
			t.Errorf("a connection with no tenant context sees %d rows of %s, want 0", seen, tb.name)
		}
	}
	for _, c := range []struct {
		table string
		sql   string
		args  []any
	}{
		{"planned_shifts", planRowSQL, []any{b.tenant, b.employee, b.venue, nil, day, b.owner}},
		{"shift_log", planParentSQL, []any{b.tenant, b.venue, nil, b.owner}},
		{"shift_templates", `INSERT INTO shift_templates (tenant_id, location_id, name, source_monday, created_by) VALUES ($1, $2, 'Week B', $3::date, $4)`,
			[]any{b.tenant, b.venue, monday, b.owner}},
		{"shift_template_slots", `INSERT INTO shift_template_slots (tenant_id, template_id, employee_id, day_offset, off_code) VALUES ($1, $2, $3, 1, 'weekly_off')`,
			[]any{b.tenant, templates[b.tenant], b.employee}},
	} {
		opWant(t, planAppExec(t, ctx, tx, a.tenant, b.owner, c.sql, c.args...), sqlstateInsufficientPrivi, "A's context inserting a row of B into "+c.table)
	}
}

// TestShiftPlan00142_ThePlanAndTheLogAreAppendOnlyForEveryRole: tappa_app may neither UPDATE nor DELETE a row of
// planned_shifts or shift_log (42501, the grant); the owner -- the role a deploy authenticates as -- is refused
// both by tappa_forbid_mutation (23001), and TRUNCATE too, CASCADE included (appendonly_truncate_test.go's
// truncateTargets carries both tables as well). The rows are still there after every attempt.
func TestShiftPlan00142_ThePlanAndTheLogAreAppendOnlyForEveryRole(t *testing.T) {
	ctx, tx := opTx(t)
	w := planNewWorld(t, ctx, tx)
	if err := planApp(t, ctx, tx, w.tenant, w.owner, func(app pgx.Tx) error {
		_, _, err := planWrite(ctx, app, w.tenant, w.employee, w.venue, nil, planWeek(t, 2).Monday().String(), w.owner)
		return err
	}); err != nil {
		t.Fatalf("PREMISE: %v", err)
	}
	for _, c := range []struct{ table, update string }{
		{"planned_shifts", `UPDATE planned_shifts SET end_time = '18:00' WHERE tenant_id = $1`},
		{"shift_log", `UPDATE shift_log SET kind = 'copy_week' WHERE tenant_id = $1`},
	} {
		opWant(t, planAppExec(t, ctx, tx, w.tenant, w.owner, c.update, w.tenant), sqlstateInsufficientPrivi, "tappa_app UPDATE on "+c.table)
		opWant(t, planAppExec(t, ctx, tx, w.tenant, w.owner, `DELETE FROM `+c.table+` WHERE tenant_id = $1`, w.tenant),
			sqlstateInsufficientPrivi, "tappa_app DELETE on "+c.table)
		opWant(t, opTry(t, ctx, tx, c.update, w.tenant), sqlstateRestrictViolation, "the owner's UPDATE on "+c.table)
		opWant(t, opTry(t, ctx, tx, `DELETE FROM `+c.table+` WHERE tenant_id = $1`, w.tenant), sqlstateRestrictViolation, "the owner's DELETE on "+c.table)
	}
	// The row's created entry and (00143) its week at commit are DEFERRED constraint triggers' pending events, and
	// PostgreSQL refuses to TRUNCATE a table with pending trigger events (55006, measured in CI) before any TRUNCATE
	// trigger runs. The events are fired now (the row has its child and its week is open, so they pass), so the
	// guard itself is what answers.
	aiExec(t, ctx, tx, `SET CONSTRAINTS ALL IMMEDIATE`)
	// 00144 (M17-20): leave_records and leave_steps key shift_log, so a plain TRUNCATE would be refused by the key
	// check (0A000) before any trigger; CASCADE names shift_log first, so its own guard answers.
	opWant(t, opTry(t, ctx, tx, `TRUNCATE shift_log CASCADE`), sqlstateRestrictViolation, "the owner's TRUNCATE ... CASCADE of the log")
	opWant(t, opTry(t, ctx, tx, `TRUNCATE planned_shifts CASCADE`), sqlstateRestrictViolation, "the owner's TRUNCATE ... CASCADE of the plan")
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM planned_shifts WHERE tenant_id = $1 AND end_time = '17:00'`, w.tenant); n != 1 {
		t.Errorf("%d plan rows after the refused changes, want the one row as written", n)
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM shift_log WHERE tenant_id = $1`, w.tenant); n != 2 {
		t.Errorf("%d log rows after the refused changes, want the parent and its child", n)
	}
}

// TestShiftPlan00142_TheChecks: every CHECK refuses its own negative (23514 on its own name; each negative
// breaks that one CHECK alone) and passes its positive control -- the minute, 24:00, start = end and an infinite
// date on a plan row; the kind against parent_id / shift_id / template_id / source_monday on a log entry; hours
// and a code at once, neither, a code outside the six and a day outside the week on a template slot; a name of
// 121 characters, an empty one, one that starts or ends with a space and a source week that is not a Monday on a
// template. The unit is mandatory: a plan row with no venue is 23502. Written as the owner, whom neither the actor
// nor the lock binds (a CHECK is evaluated before every AFTER trigger in any case).
func TestShiftPlan00142_TheChecks(t *testing.T) {
	ctx, tx := opTx(t)
	w := planNewWorld(t, ctx, tx)
	day := planWeek(t, 2).Monday().String()
	monday := planWeek(t, 0).Monday().String()
	const row = `INSERT INTO planned_shifts (tenant_id, employee_id, location_id, department_id, work_date, start_time, end_time, created_by)
	             VALUES ($1, $2, $3, NULL, $4::date, $5::time, $6::time, $7)`
	for _, c := range []struct {
		what, day, start, end, constraint string
	}{
		{"seconds on the start", day, "09:00:30", "17:00", "planned_shifts_times_on_the_minute"},
		{"a fraction on the end", day, "09:00", "17:00:00.5", "planned_shifts_times_on_the_minute"},
		{"24:00 as the start", day, "24:00", "09:00", "planned_shifts_times_within_a_day"},
		{"24:00 as the end", day, "09:00", "24:00", "planned_shifts_times_within_a_day"},
		{"start = end", day, "09:00", "09:00", "planned_shifts_start_is_not_the_end"},
		{"an infinite date", "infinity", "09:00", "17:00", "planned_shifts_work_date_finite"},
		{"a minus infinite date", "-infinity", "09:00", "17:00", "planned_shifts_work_date_finite"},
	} {
		unitWantConstraint(t, opTry(t, ctx, tx, row, w.tenant, w.employee, w.venue, c.day, c.start, c.end, w.owner),
			sqlstateCheckViolation, c.constraint, "a plan row with "+c.what)
	}
	for _, c := range []struct{ what, start, end string }{
		{"a day slice", "09:00", "17:00"}, {"an overnight slice (its end before its start)", "22:00", "06:00"}, {"midnight to the last minute", "00:00", "23:59"},
	} {
		if err := opTry(t, ctx, tx, row, w.tenant, w.employee, w.venue, day, c.start, c.end, w.owner); err != nil {
			t.Errorf("the control (%s): %v", c.what, err)
		}
	}
	opWant(t, opTry(t, ctx, tx, `INSERT INTO planned_shifts (tenant_id, employee_id, location_id, work_date, start_time, end_time, created_by)
	                            VALUES ($1, $2, NULL, $3::date, '09:00', '17:00', $4)`, w.tenant, w.employee, day, w.owner),
		sqlstateNotNullViolation, "a plan row with no venue (the unit is mandatory)")

	// The log. A real parent, a real row and a real template, so that the controls pass the keys too.
	parent, shift := planOwnerWrite(t, ctx, tx, w, w.venue, nil, day)
	var tpl uuid.UUID
	if err := tx.QueryRow(ctx, `INSERT INTO shift_templates (tenant_id, location_id, name, source_monday, created_by)
	                            VALUES ($1, $2, 'Checks', $3::date, $4) RETURNING id`, w.tenant, w.venue, monday, w.owner).Scan(&tpl); err != nil {
		t.Fatal(err)
	}
	const entry = `INSERT INTO shift_log (tenant_id, parent_id, kind, location_id, shift_id, template_id, source_monday, created_by)
	               VALUES ($1, $2, $3, $4, $5, $6, $7::date, $8)`
	tuesday := planWeek(t, 0).Monday().AddDays(1).String()
	for _, c := range []struct {
		what       string
		parent     any
		kind       string
		shift, tpl any
		source     any
		constraint string
	}{
		{"a kind outside the five", parent, "moved", nil, nil, nil, "shift_log_kind_known"},
		{"a parent kind naming a parent", parent, "replace_days", nil, nil, nil, "shift_log_parents_stand_alone"},
		{"a child kind naming none", nil, "created", shift, nil, nil, "shift_log_parents_stand_alone"},
		{"a child naming no row", parent, "removed", nil, nil, nil, "shift_log_children_name_a_shift"},
		{"a parent naming a row", nil, "replace_days", shift, nil, nil, "shift_log_children_name_a_shift"},
		{"a template entry with no template", nil, "apply_template", nil, nil, nil, "shift_log_template_on_apply_only"},
		{"a replace entry naming a template", nil, "replace_days", nil, tpl, nil, "shift_log_template_on_apply_only"},
		{"a copy entry with no source week", nil, "copy_week", nil, nil, nil, "shift_log_source_week_on_copy_only"},
		{"a replace entry naming a source week", nil, "replace_days", nil, nil, monday, "shift_log_source_week_on_copy_only"},
		{"a copy entry from a Tuesday", nil, "copy_week", nil, nil, tuesday, "shift_log_source_week_is_a_monday"},
		{"a copy entry from infinity", nil, "copy_week", nil, nil, "infinity", "shift_log_source_week_is_a_monday"},
	} {
		unitWantConstraint(t, opTry(t, ctx, tx, entry, w.tenant, c.parent, c.kind, w.venue, c.shift, c.tpl, c.source, w.owner),
			sqlstateCheckViolation, c.constraint, "a log entry: "+c.what)
	}
	for _, c := range []struct {
		what   string
		kind   string
		tpl    any
		source any
	}{
		{"a replace entry", "replace_days", nil, nil}, {"a copy entry from a Monday", "copy_week", nil, monday}, {"a template entry", "apply_template", tpl, nil},
	} {
		if err := opTry(t, ctx, tx, entry, w.tenant, nil, c.kind, w.venue, nil, c.tpl, c.source, w.owner); err != nil {
			t.Errorf("the control (%s): %v", c.what, err)
		}
	}

	// The template.
	const template = `INSERT INTO shift_templates (tenant_id, location_id, name, source_monday, created_by) VALUES ($1, $2, $3, $4::date, $5)`
	for _, c := range []struct{ what, name, source, constraint string }{
		{"121 characters", strings.Repeat("n", 121), monday, "shift_templates_name_length"},
		{"no name", "", monday, "shift_templates_name_length"},
		{"a leading space", " Week B", monday, "shift_templates_name_trimmed"},
		{"a trailing tab", "Week B\t", monday, "shift_templates_name_trimmed"},
		{"a source week from a Tuesday", "Week B", tuesday, "shift_templates_source_week_is_a_monday"},
		{"a source week from infinity", "Week B", "infinity", "shift_templates_source_week_is_a_monday"},
	} {
		unitWantConstraint(t, opTry(t, ctx, tx, template, w.tenant, w.venue, c.name, c.source, w.owner),
			sqlstateCheckViolation, c.constraint, "a template with "+c.what)
	}
	if err := opTry(t, ctx, tx, template, w.tenant, w.venue, strings.Repeat("n", 120), monday, w.owner); err != nil {
		t.Errorf("the control (a name of 120 characters): %v", err)
	}
	if err := opTry(t, ctx, tx, template, w.tenant, w.venue, "Week B", monday, w.owner); err != nil {
		t.Errorf("the control (a trimmed name from a Monday): %v", err)
	}

	// The slot.
	const slot = `INSERT INTO shift_template_slots (tenant_id, template_id, employee_id, day_offset, start_time, end_time, off_code)
	              VALUES ($1, $2, $3, $4, $5::time, $6::time, $7)`
	for _, c := range []struct {
		what       string
		offset     int
		start, end any
		code       any
		constraint string
	}{
		{"hours and a code", 0, "09:00", "17:00", "weekly_off", "shift_template_slots_hours_or_a_code"},
		{"neither hours nor a code", 0, nil, nil, nil, "shift_template_slots_hours_or_a_code"},
		{"one time alone", 0, "09:00", nil, nil, "shift_template_slots_hours_or_a_code"},
		// 00144's narrower CHECK (shift_template_slots_off_code_is_a_rest_label) sorts before this file's by name and
		// answers first; 00142's own one stays as the backstop of the six codes.
		{"a code outside the six", 0, nil, nil, "holiday", "shift_template_slots_off_code_is_a_rest_label"},
		{"a day outside the week", 7, "09:00", "17:00", nil, "shift_template_slots_day_in_the_week"},
		{"seconds", 0, "09:00:30", "17:00", nil, "shift_template_slots_times_on_the_minute"},
		{"24:00", 0, "09:00", "24:00", nil, "shift_template_slots_times_within_a_day"},
		{"start = end", 0, "09:00", "09:00", nil, "shift_template_slots_start_is_not_the_end"},
	} {
		unitWantConstraint(t, opTry(t, ctx, tx, slot, w.tenant, tpl, w.employee, c.offset, c.start, c.end, c.code),
			sqlstateCheckViolation, c.constraint, "a slot with "+c.what)
	}
	// 00142's own code CHECK, pinned by itself (the third eye's round 2): 00144's narrower one answers the out-of-set code
	// above first, so the backstop of the six is read from the catalogue -- its codes exactly the six.
	var codesDef string
	if err := tx.QueryRow(ctx, `SELECT pg_get_constraintdef(oid) FROM pg_constraint
	                             WHERE conrelid = 'public.shift_template_slots'::regclass AND conname = 'shift_template_slots_off_code_known'`).Scan(&codesDef); err != nil {
		t.Fatalf("00142's code CHECK: %v", err)
	}
	var codes []string
	for _, m := range regexp.MustCompile(`'([a-z_]+)'::text`).FindAllStringSubmatch(codesDef, -1) {
		codes = append(codes, m[1])
	}
	slices.Sort(codes)
	if want := []string{"annual", "day_off", "maternity", "sick", "unpaid", "weekly_off"}; !slices.Equal(codes, want) {
		t.Errorf("shift_template_slots_off_code_known allows %v (%s), want the six %v", codes, codesDef, want)
	}
	// 00144 (M17-20) narrows the codes to the two rest labels (shift_template_slots_off_code_is_a_rest_label); the four
	// leave labels are TestLeave00144_ATemplateKeepsTheRestLabelsAlone's.
	for _, code := range []string{"weekly_off", "day_off"} {
		if err := opTry(t, ctx, tx, slot, w.tenant, tpl, w.employee, 6, nil, nil, code); err != nil {
			t.Errorf("the control (a %s slot): %v", code, err)
		}
	}
	if err := opTry(t, ctx, tx, slot, w.tenant, tpl, w.employee, 0, "22:00", "06:00", nil); err != nil {
		t.Errorf("the control (an overnight slice on Monday): %v", err)
	}
}

// TestShiftPlan00142_TheKeysKeepABusinessAndAUnit: every key is composite on tenant_id -- another business's
// employee, venue, department or writer is refused (23503, named), as tappa_app with the writer marked; a
// template's live name is unique per unit, case-insensitively, a venue unit included (NULLS NOT DISTINCT), and a
// deleted template frees its name; and a venue or department the plan names is not deleted (RESTRICT, named).
func TestShiftPlan00142_TheKeysKeepABusinessAndAUnit(t *testing.T) {
	ctx, tx := opTx(t)
	w, other := planNewWorld(t, ctx, tx), planNewWorld(t, ctx, tx)
	day := planWeek(t, 2).Monday().String()
	monday := planWeek(t, 0).Monday().String()
	for _, c := range []struct {
		what, constraint string
		employee, loc    uuid.UUID
		dep              any
		writer           uuid.UUID
	}{
		{"an employee of another business", "planned_shifts_employee_fk", other.employee, w.venue, nil, w.owner},
		{"a venue of another business", "planned_shifts_location_fk", w.employee, other.venue, nil, w.owner},
		{"a department of another business", "planned_shifts_department_fk", w.employee, w.venue2, other.department, w.owner},
		{"a writer of another business", "planned_shifts_created_by_fk", w.employee, w.venue, nil, other.owner},
	} {
		unitWantConstraint(t, planAppExec(t, ctx, tx, w.tenant, c.writer, planRowSQL, w.tenant, c.employee, c.loc, c.dep, day, c.writer),
			sqlstateForeignKeyViolation, c.constraint, "a plan row naming "+c.what)
	}

	const template = `INSERT INTO shift_templates (tenant_id, location_id, department_id, name, source_monday, created_by) VALUES ($1, $2, $3, $4, $5::date, $6)`
	if err := opTry(t, ctx, tx, template, w.tenant, w.venue, nil, "Week A", monday, w.owner); err != nil {
		t.Fatalf("PREMISE: %v", err)
	}
	unitWantConstraint(t, opTry(t, ctx, tx, template, w.tenant, w.venue, nil, "week a", monday, w.owner),
		sqlstateUniqueViolation, "shift_templates_live_name_key", "a second live 'Week A' of a venue unit, in lower case")
	if err := opTry(t, ctx, tx, template, w.tenant, w.venue2, w.department, "Week A", monday, w.owner); err != nil {
		t.Errorf("the control (the same name in another unit): %v", err)
	}
	unitWantConstraint(t, opTry(t, ctx, tx, template, w.tenant, w.venue2, w.department, "WEEK A", monday, w.owner),
		sqlstateUniqueViolation, "shift_templates_live_name_key", "a second live 'Week A' of a department unit")
	aiExec(t, ctx, tx, `UPDATE shift_templates SET deleted_by = $1 WHERE tenant_id = $2 AND location_id = $3 AND department_id IS NULL`, w.owner, w.tenant, w.venue)
	if err := opTry(t, ctx, tx, template, w.tenant, w.venue, nil, "Week A", monday, w.owner); err != nil {
		t.Errorf("the control (a deleted template frees its name): %v", err)
	}

	// RESTRICT: the plan names venue3 (a venue unit) and the department.
	venue3 := uuid.New()
	aiExec(t, ctx, tx, `INSERT INTO locations (id, tenant_id, name) VALUES ($1, $2, 'M17-12 Venue Three')`, venue3, w.tenant)
	planOwnerWrite(t, ctx, tx, w, venue3, nil, day)
	planOwnerWrite(t, ctx, tx, w, w.venue2, w.department, day)
	var pg *pgconn.PgError
	err := planAppExec(t, ctx, tx, w.tenant, uuid.Nil, `DELETE FROM locations WHERE tenant_id = $1 AND id = $2`, w.tenant, venue3)
	if !errors.As(err, &pg) || pg.Code != sqlstateForeignKeyViolation || !slices.Contains([]string{"planned_shifts_location_fk", "shift_log_location_fk"}, pg.ConstraintName) {
		t.Errorf("tappa_app deleting a venue the plan names: %v, want 23503 on one of the plan's venue keys", err)
	}
	err = planAppExec(t, ctx, tx, w.tenant, uuid.Nil, `DELETE FROM departments WHERE tenant_id = $1 AND id = $2`, w.tenant, w.department)
	if !errors.As(err, &pg) || pg.Code != sqlstateForeignKeyViolation || !slices.Contains([]string{"planned_shifts_department_fk", "shift_log_department_fk", "shift_templates_department_fk"}, pg.ConstraintName) {
		t.Errorf("tappa_app deleting a department the plan names: %v, want 23503 on one of the plan's department keys", err)
	}
	spare := uuid.New()
	aiExec(t, ctx, tx, `INSERT INTO departments (id, tenant_id, location_id, name) VALUES ($1, $2, $3, 'M17-12 Spare')`, spare, w.tenant, venue3)
	if err := planAppExec(t, ctx, tx, w.tenant, uuid.Nil, `DELETE FROM departments WHERE tenant_id = $1 AND id = $2`, w.tenant, spare); err != nil {
		t.Errorf("the control (a department nothing names): %v", err)
	}
}

// ------------------------------------------------------------- the belts --

// TestShiftPlan00142_AWriteFromThePanelNamesTheTransactionsActor (choice 6's two halves): in the tappa_app
// session a plan row, a log entry and a template whose writer is not the marked actor -- no marker, an empty
// one, a colleague's -- are refused (42501), a marker that is not a uuid fails its cast (22P02), and a template's
// deletion names the actor in deleted_by the same way; the marked writer passes. In the owner's session the
// unmarked writes are accepted (the seed and the later phases' past-week fixtures). The belt is an AFTER trigger:
// a BEFORE trigger that sorts after its name and rewrites created_by to a colleague is still refused.
func TestShiftPlan00142_AWriteFromThePanelNamesTheTransactionsActor(t *testing.T) {
	ctx, tx := opTx(t)
	w := planNewWorld(t, ctx, tx)
	day := planWeek(t, 2).Monday().String()
	monday := planWeek(t, 0).Monday().String()
	const template = `INSERT INTO shift_templates (tenant_id, location_id, name, source_monday, created_by) VALUES ($1, $2, $3, $4::date, $5)`
	for _, c := range []struct {
		what string
		sql  string
		args []any
	}{
		{"a plan row", planRowSQL, []any{w.tenant, w.employee, w.venue, nil, day, w.owner}},
		{"a log entry", planParentSQL, []any{w.tenant, w.venue, nil, w.owner}},
		{"a template", template, []any{w.tenant, w.venue, "Actor", monday, w.owner}},
	} {
		opWant(t, planAppExec(t, ctx, tx, w.tenant, uuid.Nil, c.sql, c.args...), sqlstateInsufficientPrivi, "tappa_app with no marker: "+c.what)
		opWant(t, planAppExec(t, ctx, tx, w.tenant, w.colleague, c.sql, c.args...), sqlstateInsufficientPrivi, "tappa_app marking a colleague and naming the owner: "+c.what)
		opWant(t, planApp(t, ctx, tx, w.tenant, uuid.Nil, func(app pgx.Tx) error {
			if _, err := app.Exec(ctx, `SELECT set_config('tappa.admin_actor', 'not-a-uuid', true)`); err != nil {
				return err
			}
			_, err := app.Exec(ctx, c.sql, c.args...)
			return err
		}), "22P02", "a marker that is not a uuid: "+c.what)
		if err := planAppExec(t, ctx, tx, w.tenant, w.owner, c.sql, c.args...); err != nil {
			t.Errorf("tappa_app marking the writer it names (%s): %v", c.what, err)
		}
	}
	// The owner's half: no marker, accepted (a whole write, so the created entry is there too).
	if _, _, err := planWrite(ctx, tx, w.tenant, w.employee, w.venue, nil, day, w.colleague); err != nil {
		t.Errorf("the owner's unmarked plan write: %v", err)
	}
	if err := opTry(t, ctx, tx, template, w.tenant, w.venue, "Owner's", monday, w.colleague); err != nil {
		t.Errorf("the owner's unmarked template: %v", err)
	}

	// The deletion names its actor.
	var tpl uuid.UUID
	if err := tx.QueryRow(ctx, `SELECT id FROM shift_templates WHERE tenant_id = $1 AND name = 'Actor'`, w.tenant).Scan(&tpl); err != nil {
		t.Fatal(err)
	}
	const del = `UPDATE shift_templates SET deleted_by = $1 WHERE tenant_id = $2 AND id = $3`
	opWant(t, planAppExec(t, ctx, tx, w.tenant, uuid.Nil, del, w.owner, w.tenant, tpl), sqlstateInsufficientPrivi, "tappa_app deleting with no marker")
	opWant(t, planAppExec(t, ctx, tx, w.tenant, w.colleague, del, w.owner, w.tenant, tpl), sqlstateInsufficientPrivi, "tappa_app deleting in another admin's name")
	if err := planAppExec(t, ctx, tx, w.tenant, w.owner, del, w.owner, w.tenant, tpl); err != nil {
		t.Errorf("tappa_app deleting as the marked actor: %v", err)
	}

	// A later BEFORE trigger rewrites the writer after the marked one was named.
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		aiExec(t, ctx, sp, fmt.Sprintf(`CREATE FUNCTION public.zz_plan_rewrite_writer() RETURNS trigger LANGUAGE plpgsql AS $f$
		    BEGIN NEW.created_by := %s; RETURN NEW; END $f$`, pgQuote(w.colleague.String())+"::uuid"))
		aiExec(t, ctx, sp, `CREATE TRIGGER zz_plan_rewrite_writer BEFORE INSERT ON public.planned_shifts
		                    FOR EACH ROW EXECUTE FUNCTION public.zz_plan_rewrite_writer()`)
		opWant(t, planAppExec(t, ctx, sp, w.tenant, w.owner, planRowSQL, w.tenant, w.employee, w.venue, nil, day, w.owner),
			sqlstateInsufficientPrivi, "a later BEFORE trigger rewriting the marked writer to a colleague")
	})
}

// TestShiftPlan00142_ALockedWeekTakesNoPlanWrite (HR-REF §2.5; the card's plan lock): in the tappa_app session a
// plan row in last week or in this week -- its Monday, its Sunday -- is refused with TS001 on
// shift_plan_week_is_open, and so is a 'removed' child naming a row of a locked week (the row written by the owner,
// whom the lock does not bind); next week takes both. The SQL instant this week locked at is Go's
// workweek.Week.LockInstant.
func TestShiftPlan00142_ALockedWeekTakesNoPlanWrite(t *testing.T) {
	ctx, tx := opTx(t)
	w := planNewWorld(t, ctx, tx)
	malta := planMalta(t)
	last, this, next := planWeek(t, -1), planWeek(t, 0), planWeek(t, 1)
	want := func(err error, what string) {
		t.Helper()
		unitWantConstraint(t, err, sqlstateWeekLocked, "shift_plan_week_is_open", what)
	}
	for _, c := range []struct{ what, day string }{
		{"last week's Wednesday", last.Monday().AddDays(2).String()},
		{"this week's Monday", this.Monday().String()},
		{"this week's Sunday", this.Sunday().String()},
	} {
		want(planApp(t, ctx, tx, w.tenant, w.owner, func(app pgx.Tx) error {
			_, _, err := planWrite(ctx, app, w.tenant, w.employee, w.venue, nil, c.day, w.owner)
			return err
		}), "a plan row on "+c.what)
	}
	var nextShift uuid.UUID
	if err := planApp(t, ctx, tx, w.tenant, w.owner, func(app pgx.Tx) error {
		var err error
		_, nextShift, err = planWrite(ctx, app, w.tenant, w.employee, w.venue, nil, next.Monday().AddDays(2).String(), w.owner)
		return err
	}); err != nil {
		t.Fatalf("a plan row on next week's Wednesday: %v", err)
	}

	// A removal: the row of this week (and of last week) is the owner's, the removal tappa_app's.
	_, lockedShift := planOwnerWrite(t, ctx, tx, w, w.venue, nil, this.Monday().AddDays(3).String())
	_, lastShift := planOwnerWrite(t, ctx, tx, w, w.venue, nil, last.Sunday().String())
	remove := func(shift uuid.UUID) error {
		return planApp(t, ctx, tx, w.tenant, w.owner, func(app pgx.Tx) error {
			var parent uuid.UUID
			if err := app.QueryRow(ctx, planParentSQL, w.tenant, w.venue, nil, w.owner).Scan(&parent); err != nil {
				return err
			}
			_, err := app.Exec(ctx, planChildSQL, w.tenant, parent, "removed", w.venue, nil, shift, w.owner)
			return err
		})
	}
	want(remove(lockedShift), "a removal of this week's row")
	want(remove(lastShift), "a removal of last week's row")
	if err := remove(nextShift); err != nil {
		t.Errorf("a removal of next week's row: %v", err)
	}

	var instant time.Time
	if err := tx.QueryRow(ctx, `SELECT public.tappa_local_day_start($1::date, t.timezone) FROM tenants AS t WHERE t.id = $2`,
		this.Monday().String(), w.tenant).Scan(&instant); err != nil {
		t.Fatal(err)
	}
	if goInstant := this.LockInstant(malta); !instant.Equal(goInstant) {
		t.Errorf("this week locked at %s in SQL, %s in Go", instant.UTC().Format(time.RFC3339), goInstant.UTC().Format(time.RFC3339))
	}
}

// TestShiftPlan00142_TheLockInstantIsGos: tappa_local_day_start is workweek.StartOfDay in SQL, measured on the
// card's two Malta weeks (SL-02 summer, SL-03 winter) and on M17-09's DST days -- a skipped midnight (Sao Paulo
// 2018-11-04, Havana 2024-03-10, Tehran 2021-03-22), a repeated one (Havana 2024-11-03, Amman 2021-10-29) and
// Malta's two changes. The SQL instant is never later than Go's (the belt is never looser than the rule) and is
// equal to it; the naive `day::timestamp AT TIME ZONE zone` is logged beside it -- on a repeated midnight it
// answers the later of the two.
func TestShiftPlan00142_TheLockInstantIsGos(t *testing.T) {
	ctx, tx := opTx(t)
	for _, c := range []struct{ zone, day, want string }{
		{"Europe/Malta", "2026-06-15", "2026-06-14T22:00:00Z"}, // SL-02
		{"Europe/Malta", "2026-01-12", "2026-01-11T23:00:00Z"}, // SL-03
		{"America/Sao_Paulo", "2018-11-04", "2018-11-04T03:00:00Z"},
		{"America/Havana", "2024-03-10", "2024-03-10T05:00:00Z"},
		{"America/Havana", "2024-11-03", "2024-11-03T04:00:00Z"},
		{"Asia/Amman", "2021-10-29", "2021-10-28T21:00:00Z"},
		{"Asia/Tehran", "2021-03-22", "2021-03-21T20:30:00Z"},
		{"Europe/Malta", "2026-03-29", "2026-03-28T23:00:00Z"},
		{"Europe/Malta", "2026-10-25", "2026-10-24T22:00:00Z"},
	} {
		loc, err := time.LoadLocation(c.zone)
		if err != nil {
			t.Fatal(err)
		}
		d, err := workweek.ParseDate(c.day)
		if err != nil {
			t.Fatal(err)
		}
		goInstant := workweek.StartOfDay(d, loc)
		if want, _ := time.Parse(time.RFC3339, c.want); !goInstant.Equal(want) {
			t.Fatalf("PREMISE: workweek.StartOfDay(%s, %s) = %s, M17-09 measured %s", c.day, c.zone, goInstant.UTC().Format(time.RFC3339), c.want)
		}
		var sqlInstant, naive time.Time
		if err := tx.QueryRow(ctx, `SELECT public.tappa_local_day_start($1::date, $2), ($1::date::timestamp AT TIME ZONE $2)`, c.day, c.zone).Scan(&sqlInstant, &naive); err != nil {
			t.Fatal(err)
		}
		t.Logf("%s %s: Go %s, tappa_local_day_start %s, naive AT TIME ZONE %s", c.zone, c.day,
			goInstant.UTC().Format(time.RFC3339), sqlInstant.UTC().Format(time.RFC3339), naive.UTC().Format(time.RFC3339))
		if sqlInstant.After(goInstant) {
			t.Errorf("%s %s: the SQL instant %s is LATER than Go's %s -- the belt would be looser than the rule (the card stops here)",
				c.zone, c.day, sqlInstant.UTC().Format(time.RFC3339), goInstant.UTC().Format(time.RFC3339))
		} else if !sqlInstant.Equal(goInstant) {
			t.Errorf("%s %s: the SQL instant %s differs from Go's %s", c.zone, c.day, sqlInstant.UTC().Format(time.RFC3339), goInstant.UTC().Format(time.RFC3339))
		}
	}
	var pg *pgconn.PgError
	if err := opTry(t, ctx, tx, `SELECT public.tappa_local_day_start('infinity'::date, 'Europe/Malta')`); !errors.As(err, &pg) || pg.Code != "22023" {
		t.Errorf("an infinite day: %v, want 22023", err)
	}
}

// TestShiftPlan00142_AChildFitsItsParent (every role): a child naming a row of another unit, a parent of another
// writer, a parent that is itself a child, or a unit other than its parent's is refused (23514, each on its own
// name) -- as tappa_app with the writer marked; a second 'removed' (and a second 'created') of one row is 23505;
// the fitting removal passes.
func TestShiftPlan00142_AChildFitsItsParent(t *testing.T) {
	ctx, tx := opTx(t)
	w := planNewWorld(t, ctx, tx)
	day := planWeek(t, 2).Monday().String()
	var parentA, shiftA, childA, parentB, shiftB uuid.UUID
	if err := planApp(t, ctx, tx, w.tenant, w.owner, func(app pgx.Tx) error {
		var err error
		if parentA, shiftA, err = planWrite(ctx, app, w.tenant, w.employee, w.venue, nil, day, w.owner); err != nil {
			return err
		}
		if err = app.QueryRow(ctx, `SELECT id FROM shift_log WHERE tenant_id = $1 AND parent_id = $2`, w.tenant, parentA).Scan(&childA); err != nil {
			return err
		}
		parentB, shiftB, err = planWrite(ctx, app, w.tenant, w.employee, w.venue2, w.department, day, w.owner)
		return err
	}); err != nil {
		t.Fatalf("PREMISE: two units' writes: %v", err)
	}
	var colleagueParent uuid.UUID
	if err := planApp(t, ctx, tx, w.tenant, w.colleague, func(app pgx.Tx) error {
		return app.QueryRow(ctx, planParentSQL, w.tenant, w.venue, nil, w.colleague).Scan(&colleagueParent)
	}); err != nil {
		t.Fatalf("PREMISE: the colleague's parent: %v", err)
	}
	child := func(actor, parent uuid.UUID, kind string, loc uuid.UUID, dep any, shift uuid.UUID) error {
		return planAppExec(t, ctx, tx, w.tenant, actor, planChildSQL, w.tenant, parent, kind, loc, dep, shift, actor)
	}
	for _, c := range []struct {
		what, constraint string
		actor, parent    uuid.UUID
		loc              uuid.UUID
		dep              any
		shift            uuid.UUID
	}{
		{"removing another unit's row", "shift_log_child_names_its_shifts_unit", w.owner, parentA, w.venue, nil, shiftB},
		{"under another writer's parent", "shift_log_child_shares_its_parents_writer", w.owner, colleagueParent, w.venue, nil, shiftA},
		{"under a child", "shift_log_child_has_a_parent_entry", w.owner, childA, w.venue, nil, shiftA},
		{"in a unit other than its parent's", "shift_log_child_names_its_parents_unit", w.owner, parentA, w.venue2, w.department, shiftB},
	} {
		unitWantConstraint(t, child(c.actor, c.parent, "removed", c.loc, c.dep, c.shift), sqlstateCheckViolation, c.constraint, "a child "+c.what)
	}
	// The same refusal for the owner (the fit binds every role).
	unitWantConstraint(t, opTry(t, ctx, tx, planChildSQL, w.tenant, parentA, "removed", w.venue, nil, shiftB, w.owner),
		sqlstateCheckViolation, "shift_log_child_names_its_shifts_unit", "the owner's child removing another unit's row")

	if err := child(w.owner, parentB, "removed", w.venue2, w.department, shiftB); err != nil {
		t.Fatalf("the fitting removal: %v", err)
	}
	unitWantConstraint(t, child(w.owner, parentB, "removed", w.venue2, w.department, shiftB),
		sqlstateUniqueViolation, "shift_log_one_removed_key", "a second removal of one row")
	unitWantConstraint(t, child(w.owner, parentA, "created", w.venue, nil, shiftA),
		sqlstateUniqueViolation, "shift_log_one_created_key", "a second created entry of one row")
}

// TestShiftPlan00142_ARowIsCommittedWithItsCreatedEntry (every role): the created entry is looked for at commit.
// With the constraint made IMMEDIATE (SET CONSTRAINTS, in a savepoint) a row with no 'created' child is refused
// (23514 on planned_shifts_carry_a_created_entry) and a whole write passes; and a REAL commit of a row with no
// child -- on a connection of its own, the fixture with it -- fails, so nothing of it stays.
func TestShiftPlan00142_ARowIsCommittedWithItsCreatedEntry(t *testing.T) {
	ctx, tx := opTx(t)
	w := planNewWorld(t, ctx, tx)
	day := planWeek(t, 2).Monday().String()
	const name = "planned_shifts_carry_a_created_entry"
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		var parent uuid.UUID
		if err := sp.QueryRow(ctx, planParentSQL, w.tenant, w.venue, nil, w.owner).Scan(&parent); err != nil {
			t.Fatal(err)
		}
		if _, err := sp.Exec(ctx, planRowSQL, w.tenant, w.employee, w.venue, nil, day, w.owner); err != nil {
			t.Fatal(err)
		}
		unitWantConstraint(t, opTry(t, ctx, sp, `SET CONSTRAINTS `+name+` IMMEDIATE`), sqlstateCheckViolation, name, "a row with no created entry, checked now")
	})
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		if _, _, err := planWrite(ctx, sp, w.tenant, w.employee, w.venue, nil, day, w.owner); err != nil {
			t.Fatal(err)
		}
		if err := opTry(t, ctx, sp, `SET CONSTRAINTS `+name+` IMMEDIATE`); err != nil {
			t.Errorf("the control (a whole write, checked now): %v", err)
		}
		aiExec(t, ctx, sp, `SET CONSTRAINTS `+name+` DEFERRED`)
	})

	conn, err := pgx.Connect(ctx, opOwnerDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := conn.Close(context.Background()); err != nil {
			t.Logf("close: %v", err)
		}
	}()
	committing, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rw := planNewWorld(t, ctx, committing)
	if _, err := committing.Exec(ctx, planRowSQL, rw.tenant, rw.employee, rw.venue, nil, day, rw.owner); err != nil {
		t.Fatal(err)
	}
	err = committing.Commit(ctx)
	unitWantConstraint(t, err, sqlstateCheckViolation, name, "a real commit of a row with no created entry")
	var left int64
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM tenants WHERE id = $1`, rw.tenant).Scan(&left); err != nil || left != 0 {
		t.Errorf("the refused commit left its fixture behind (%d tenant rows, %v)", left, err)
	}
}

// TestShiftPlan00142_ATemplateIsDeletedOnce: a template is born live (a named deletion at INSERT is refused); its
// one change is the deletion, whose deleted_at the trigger stamps (the clock, not the writer); a second deletion,
// a deletion naming no one, a renamed or moved template and a written deleted_at are refused -- for the owner too.
func TestShiftPlan00142_ATemplateIsDeletedOnce(t *testing.T) {
	ctx, tx := opTx(t)
	w := planNewWorld(t, ctx, tx)
	monday := planWeek(t, 0).Monday().String()
	unitWantConstraint(t, opTry(t, ctx, tx, `INSERT INTO shift_templates (tenant_id, location_id, name, source_monday, created_by, deleted_by)
	                                          VALUES ($1, $2, 'Born', $3::date, $4, $4)`, w.tenant, w.venue, monday, w.owner),
		sqlstateCheckViolation, "shift_templates_born_live", "a template born deleted")
	unitWantConstraint(t, opTry(t, ctx, tx, `INSERT INTO shift_templates (tenant_id, location_id, name, source_monday, created_by, deleted_at)
	                                          VALUES ($1, $2, 'Born', $3::date, $4, now())`, w.tenant, w.venue, monday, w.owner),
		sqlstateCheckViolation, "shift_templates_born_live", "a template born with a deletion time")
	var tpl uuid.UUID
	if err := tx.QueryRow(ctx, `INSERT INTO shift_templates (tenant_id, location_id, name, source_monday, created_by)
	                            VALUES ($1, $2, 'Live', $3::date, $4) RETURNING id`, w.tenant, w.venue, monday, w.owner).Scan(&tpl); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ what, set string }{
		{"a rename", `name = 'Renamed'`},
		{"a move to another venue", `location_id = '` + w.venue2.String() + `'`},
		{"a written deletion time", `deleted_by = '` + w.owner.String() + `', deleted_at = now()`},
		{"a deletion naming no one", `deleted_by = NULL`},
	} {
		unitWantConstraint(t, opTry(t, ctx, tx, `UPDATE shift_templates SET `+c.set+` WHERE id = $1`, tpl),
			sqlstateCheckViolation, "shift_templates_only_a_deletion", "the owner's "+c.what)
	}
	before := time.Now().Add(-time.Minute)
	if err := planAppExec(t, ctx, tx, w.tenant, w.owner, `UPDATE shift_templates SET deleted_by = $1 WHERE tenant_id = $2 AND id = $3`, w.owner, w.tenant, tpl); err != nil {
		t.Fatalf("tappa_app's deletion: %v", err)
	}
	var at *time.Time
	if err := tx.QueryRow(ctx, `SELECT deleted_at FROM shift_templates WHERE id = $1`, tpl).Scan(&at); err != nil || at == nil || at.Before(before) {
		t.Fatalf("the deletion's time: %v (%v), want the trigger's clock", at, err)
	}
	unitWantConstraint(t, opTry(t, ctx, tx, `UPDATE shift_templates SET deleted_by = $1 WHERE id = $2`, w.colleague, tpl),
		sqlstateCheckViolation, "shift_templates_deleted_once", "a second deletion")
}

// --------------------------------------------------- the live read's shape --

// plannedShiftWriters are the db/queries statements that may name planned_shifts in FROM or JOIN without the
// removal anti-join, each with why.
var plannedShiftWriters = map[string]string{
	// M17-16: the shift log reads history. A 'removed' child names a row that is no longer live -- the very row the
	// log exists to show -- so this read must NOT skip removed rows. It is a log, never a plan read: nothing counts
	// from it.
	"ListShiftLogChildren": "the shift log reads history: a removed child's row is the row it names",
	// M17-44b: the /v1 plan write's answer and its replay read the rows one API entry created -- the write's history.
	// A row a later write replaced is still the row that write answered, so its Idempotency-Key replay is the same
	// bytes; it is never a plan read and nothing counts from it.
	"ListAPIShiftsOfEntry": "a write's answer and its replay: the rows its entry created, replaced since or not",
}

var (
	planLineComment  = regexp.MustCompile(`--[^\n]*`)
	planNameHeader   = regexp.MustCompile(`(?m)^\s*--\s*name:\s*([A-Za-z0-9_]+)`)
	planReference    = regexp.MustCompile(`(?i)\b(?:from|join)\s+(?:public\.)?planned_shifts\b(?:\s+(?:as\s+)?([a-z_][a-z0-9_]*))?`)
	planAntiJoin     = regexp.MustCompile(`(?is)\bnot\s+exists\s*\(\s*select\s+1\s+from\s+(?:public\.)?shift_log\s+(?:as\s+)?([a-z_][a-z0-9_]*)\s+where\s+([^()]*)\)`)
	planAliasStopper = map[string]bool{
		"where": true, "join": true, "left": true, "right": true, "inner": true, "full": true, "cross": true, "on": true,
		"using": true, "natural": true, "group": true, "order": true, "limit": true, "offset": true, "for": true,
		"union": true, "except": true, "intersect": true, "having": true, "window": true, "returning": true,
	}
)

// planLiveReadProblems lists every reference to planned_shifts in FROM or JOIN in stmt that does not carry its
// own removal anti-join: NOT EXISTS (SELECT 1 FROM shift_log x WHERE ... x.kind = 'removed' ... x.shift_id =
// alias.id ...). One anti-join per reference, named by the reference's alias.
func planLiveReadProblems(stmt string) []string {
	body := strings.ToLower(planLineComment.ReplaceAllString(stmt, ""))
	type join struct{ log, where string }
	var joins []join
	for _, m := range planAntiJoin.FindAllStringSubmatch(body, -1) {
		joins = append(joins, join{m[1], m[2]})
	}
	var problems []string
	for _, m := range planReference.FindAllStringSubmatch(body, -1) {
		alias := m[1]
		if alias == "" || planAliasStopper[alias] {
			alias = "planned_shifts"
		}
		ok := false
		for _, j := range joins {
			kind := regexp.MustCompile(`\b` + regexp.QuoteMeta(j.log) + `\.kind\s*=\s*'removed'`)
			shift := regexp.MustCompile(`\b` + regexp.QuoteMeta(j.log) + `\.shift_id\s*=\s*` + regexp.QuoteMeta(alias) + `\.id\b|\b` +
				regexp.QuoteMeta(alias) + `\.id\s*=\s*` + regexp.QuoteMeta(j.log) + `\.shift_id\b`)
			if kind.MatchString(j.where) && shift.MatchString(j.where) {
				ok = true
				break
			}
		}
		if !ok {
			problems = append(problems, "planned_shifts AS "+alias+" without NOT EXISTS (SELECT 1 FROM shift_log x WHERE x.kind = 'removed' AND x.shift_id = "+alias+".id)")
		}
	}
	return problems
}

// TestShiftPlan00142_EveryPlanReadSkipsTheRemovedRows (the card's one live shape): every db/queries statement
// that names planned_shifts in FROM or JOIN carries the removal anti-join, or stands by name in
// plannedShiftWriters (and every name there is a statement that does name the table -- a stale entry is red). The
// positive control: malformed statements written here are caught, the well-formed one is not.
func TestShiftPlan00142_EveryPlanReadSkipsTheRemovedRows(t *testing.T) {
	const live = `SELECT s.id FROM planned_shifts AS s
	               WHERE s.tenant_id = $1
	                 AND NOT EXISTS (SELECT 1 FROM shift_log AS r WHERE r.tenant_id = s.tenant_id AND r.kind = 'removed' AND r.shift_id = s.id)`
	for _, c := range []struct {
		what, stmt string
		bad        bool
	}{
		{"the live shape", live, false},
		{"the live shape, the comparison turned", strings.Replace(live, "r.shift_id = s.id", "s.id = r.shift_id", 1), false},
		{"no anti-join", `SELECT count(*) FROM planned_shifts s WHERE s.tenant_id = $1`, true},
		{"no alias, no anti-join", `SELECT count(*) FROM planned_shifts WHERE tenant_id = $1`, true},
		{"the created entries instead", strings.Replace(live, "'removed'", "'created'", 1), true},
		{"the anti-join on another alias", strings.Replace(live, "r.shift_id = s.id", "r.shift_id = x.id", 1), true},
		{"an anti-join in a comment only", "SELECT s.id FROM planned_shifts s -- NOT EXISTS (SELECT 1 FROM shift_log r WHERE r.kind = 'removed' AND r.shift_id = s.id)\n WHERE s.tenant_id = $1", true},
		{"a JOIN with no anti-join", live + ` UNION ALL SELECT p.id FROM employees e JOIN planned_shifts p ON p.employee_id = e.id`, true},
		{"a copy that reads its source week whole", `INSERT INTO planned_shifts (tenant_id) SELECT s.tenant_id FROM public.planned_shifts s WHERE s.tenant_id = $1`, true},
	} {
		if got := planLiveReadProblems(c.stmt); (len(got) > 0) != c.bad {
			t.Errorf("CONTROL %s: problems %q, want bad=%v", c.what, got, c.bad)
		}
	}

	files, err := filepath.Glob(filepath.Join("..", "..", "db", "queries", "*.sql"))
	if err != nil || len(files) == 0 {
		t.Fatalf("PREMISE: the queries: %v (%d files)", err, len(files))
	}
	named := map[string]bool{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		src := string(b)
		heads := planNameHeader.FindAllStringSubmatchIndex(src, -1)
		for i, h := range heads {
			end := len(src)
			if i+1 < len(heads) {
				end = heads[i+1][0]
			}
			name, stmt := src[h[2]:h[3]], src[h[1]:end]
			if !planReference.MatchString(planLineComment.ReplaceAllString(stmt, "")) {
				continue
			}
			named[name] = true
			if _, writer := plannedShiftWriters[name]; writer {
				continue
			}
			for _, p := range planLiveReadProblems(stmt) {
				t.Errorf("%s: %s reads %s", filepath.Base(f), name, p)
			}
		}
	}
	for name := range plannedShiftWriters {
		if !named[name] {
			t.Errorf("plannedShiftWriters names %s, which no db/queries statement reading planned_shifts is", name)
		}
	}
}

// ----------------------------------------------------------- the migration --

// TestShiftPlan00142_OpensWithASecondsLockTimeout: the Up and the Down open with lock_timeout -- the Up's keys take
// SHARE ROW EXCLUSIVE on employees and four more parents, the Down ACCESS EXCLUSIVE on them, and neither may queue
// everyone behind a long transaction.
func TestShiftPlan00142_OpensWithASecondsLockTimeout(t *testing.T) {
	const want = "SET LOCAL lock_timeout = '1s';"
	up, down := opMigrationSections(t, shiftPlanFile)
	for name, section := range map[string]string{"Up": up, "Down": down} {
		var first string
		for _, line := range strings.Split(section, "\n")[1:] {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "--") {
				continue
			}
			first = line
			break
		}
		if first != want {
			t.Errorf("%s's %s opens with %q, want %q", shiftPlanFile, name, first, want)
		}
	}
}

// TestShiftPlan00142_TheDown is the card's Down criteria, in this test's transaction (rolled back), with the tables
// the Down locks taken first (lockForDowns) and the committed rows set aside:
//   - a row in the plan: the Down is 55000 naming 00142 and changes nothing (the tables stay);
//   - a runner that is neither superuser nor BYPASSRLS (tappa_app): 42501 before anything;
//   - otherwise the Down drops the four tables and the six functions, taking no strong lock outside the tables it
//     names, and the Up builds them again.
func TestShiftPlan00142_TheDown(t *testing.T) {
	ctx, tx := opTx(t)
	up, down := opMigrationSections(t, shiftPlanFile)
	got := downTables(down)
	slices.Sort(got)
	got = slices.Compact(got)
	if !slices.Equal(got, shiftPlanDownTables) {
		t.Fatalf("PREMISE: downTables found %v in 00142's Down, want %v", got, shiftPlanDownTables)
	}
	// 00144 (M17-20) keys its leave tables to shift_log: its Down runs first (leaveDownFirst), so its tables are
	// locked from the start too.
	lockForDowns(t, ctx, tx, leaveWith(shiftPlanDownTables))
	aiExec(t, ctx, tx, shiftPlanSetAsideSQL)

	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		w := planNewWorld(t, ctx, sp)
		planOwnerWrite(t, ctx, sp, w, w.venue, nil, planWeek(t, 2).Monday().String())
		err := holdingNestedRun(t, ctx, sp, down)
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != sqlstatePrerequisiteState || !strings.Contains(pg.Message, "migration 00142 Down") {
			t.Fatalf("the Down over a plan row answered %v, want 55000 naming 00142", err)
		}
		if opInt(t, ctx, sp, `SELECT count(*) FROM pg_class WHERE oid = to_regclass('public.planned_shifts')`) != 1 {
			t.Error("the refused Down dropped the table")
		}
	})
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		err := opAs(t, ctx, sp, "tappa_app", func(app pgx.Tx) error {
			_, err := app.Conn().PgConn().Exec(ctx, down).ReadAll()
			return err
		})
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != sqlstateInsufficientPrivi || !strings.Contains(pg.Message, "migration 00142 Down: the running role") {
			t.Fatalf("the Down as tappa_app answered %v, want 42501 naming 00142's runner guard", err)
		}
	})
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		leaveDownFirst(t, ctx, sp)
		opRunSection(t, ctx, sp, down, "00142 Down")
		if n := opInt(t, ctx, sp, `SELECT count(*) FROM pg_class WHERE relname IN ('planned_shifts', 'shift_log', 'shift_templates', 'shift_template_slots')
		                              AND relnamespace = 'public'::regnamespace`); n != 0 {
			t.Fatalf("after 00142's Down %d of the four tables are still there", n)
		}
		if n := opInt(t, ctx, sp, `SELECT count(*) FROM pg_proc WHERE proname IN ('tappa_local_day_start', 'shift_plan_names_the_actor', 'shift_plan_week_is_open',
		                              'shift_log_child_fits_its_parent', 'planned_shifts_carry_a_created_entry', 'shift_templates_stamp_the_deletion')`); n != 0 {
			t.Fatalf("after 00142's Down %d of the six functions are still there", n)
		}
		if extra := strongTableLocksOutside(t, ctx, sp, leaveWith(shiftPlanDownTables)); len(extra) > 0 {
			t.Errorf("the Down took a strong lock on %v, outside the tables it (and 00144's Down before it) names", extra)
		}
		opRunSection(t, ctx, sp, up, "00142 Up again")
		if n := opInt(t, ctx, sp, `SELECT count(*) FROM pg_class WHERE relname IN ('planned_shifts', 'shift_log', 'shift_templates', 'shift_template_slots')
		                              AND relnamespace = 'public'::regnamespace`); n != 4 {
			t.Errorf("after the Up again %d of the four tables, want 4", n)
		}
	})
}

// TestShiftPlan00142_TheUpRefusesWhatItCannotStandBeside: every refusal of 00142's Up is 55000 with its own
// sentence and changes nothing -- the tables already there (the Up at HEAD), and a standing actor marker (a role
// default of the actor, the same in upper case, a database default of its source); and the CONTROL: with none of
// them, the same Up runs.
func TestShiftPlan00142_TheUpRefusesWhatItCannotStandBeside(t *testing.T) {
	ctx, tx := opTx(t)
	up, down := opMigrationSections(t, shiftPlanFile)
	lockForDowns(t, ctx, tx, leaveWith(shiftPlanDownTables))
	want := func(t *testing.T, err error, sentence, what string) {
		t.Helper()
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != sqlstatePrerequisiteState || !strings.Contains(pg.Message, sentence) {
			t.Fatalf("the Up beside %s = %v, want 55000 with %q", what, err, sentence)
		}
	}
	t.Run("the tables are already there", func(t *testing.T) {
		want(t, holdingNestedRun(t, ctx, tx, up), "and one of them is already there", "the tables at HEAD")
	})
	aiExec(t, ctx, tx, shiftPlanSetAsideSQL)
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		leaveDownFirst(t, ctx, sp)
		opRunSection(t, ctx, sp, down, "00142 Down")
		for _, c := range []struct{ what, setup string }{
			{"a role default of the actor", `ALTER ROLE tappa_app SET tappa.admin_actor = '00000000-0000-0000-0000-000000000001'`},
			{"a role default of the actor, upper case", `ALTER ROLE tappa_app SET "TAPPA.ADMIN_ACTOR" = 'x'`},
			{"a database default of the source", `DO $d$ BEGIN EXECUTE format('ALTER DATABASE %I SET tappa.admin_actor_source = %L', current_database(), 'api'); END $d$`},
		} {
			t.Run(c.what, func(t *testing.T) {
				aiSavepoint(t, ctx, sp, func(sp2 pgx.Tx) {
					aiExec(t, ctx, sp2, c.setup)
					want(t, holdingNestedRun(t, ctx, sp2, up), "a role or database default (ALTER ROLE / ALTER DATABASE ... SET) names the actor marker", c.what)
				})
			})
		}
		t.Run("CONTROL: none of them", func(t *testing.T) {
			if err := holdingNestedRun(t, ctx, sp, up); err != nil {
				t.Fatalf("the Up with nothing in its way: %v", err)
			}
		})
	})
}

// shiftPlanTablesSection is the Up's CREATE TABLE and CREATE INDEX statements -- every statement that touches an
// existing table -- with the four tables renamed zz_m1712_* (strongTableLocksOutside does not count zz_ tables,
// and the names do not collide with the tables at HEAD).
func shiftPlanTablesSection(t *testing.T, up string) string {
	t.Helper()
	from, to := strings.Index(up, "CREATE TABLE planned_shifts ("), strings.Index(up, "-- --- RLS: the five")
	if from < 0 || to < from {
		t.Fatalf("PREMISE: the Up's table section is not where this test reads it")
	}
	section := up[from:to]
	for _, tb := range []string{"shift_template_slots", "shift_templates", "shift_log", "planned_shifts"} {
		section = regexp.MustCompile(`\b`+tb).ReplaceAllString(section, "zz_m1712_"+tb)
	}
	return section
}

// TestShiftPlan00142_TheUpTakesNoLockATapWaitsFor (the card's lock measurement; deploy/README.md "M17-12"): the
// Up's statements that touch existing tables -- the four CREATE TABLEs with their composite keys and the indexes --
// take SHARE ROW EXCLUSIVE on exactly tenants, employees, locations, departments and admin_users, and nothing
// stronger on any existing table (read from pg_locks). While they are held, a second session's FOR KEY SHARE on
// each of the five -- a tap's key checks -- does not wait; the CONTROL: a writer's ROW EXCLUSIVE does.
func TestShiftPlan00142_TheUpTakesNoLockATapWaitsFor(t *testing.T) {
	ctx, tx := opTx(t)
	up, _ := opMigrationSections(t, shiftPlanFile)
	section := shiftPlanTablesSection(t, up)
	parents := []string{"admin_users", "departments", "employees", "locations", "tenants"}

	other, err := pgx.Connect(ctx, opOwnerDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := other.Close(context.Background()); err != nil {
			t.Logf("close: %v", err)
		}
	}()

	// A short lock_timeout, far below deadlock_timeout, and a retry: a parallel package's writer may hold one of
	// the parents (appendonly_truncate_test.go's LOCK NOTE: a waiter must give its locks back before any
	// detector runs).
	const sp = "m1712_locks"
	var ran bool
	for attempt := 0; attempt < 200 && !ran; attempt++ {
		aiExec(t, ctx, tx, `SAVEPOINT `+sp)
		aiExec(t, ctx, tx, `SET LOCAL lock_timeout = '100ms'`)
		_, err := tx.Conn().PgConn().Exec(ctx, section).ReadAll()
		if err == nil {
			ran = true
			break
		}
		if code, _ := opCode(err); code != sqlstateLockNotAvailable {
			t.Fatalf("the Up's table statements: %v", err)
		}
		lockUndoSavepoint(t, ctx, tx, sp)
		time.Sleep(50 * time.Millisecond)
	}
	if !ran {
		t.Fatal("the Up's table statements could not take their locks in 200 attempts")
	}
	defer lockUndoSavepoint(t, ctx, tx, sp)

	if extra := strongTableLocksOutside(t, ctx, tx, parents); len(extra) > 0 {
		t.Errorf("the Up took a strong lock on %v, outside the five parents", extra)
	}
	rows, err := tx.Query(ctx, `SELECT c.relname || ' ' || l.mode FROM pg_catalog.pg_locks l JOIN pg_catalog.pg_class c ON c.oid = l.relation
	                             WHERE l.locktype = 'relation' AND l.granted AND l.pid = pg_backend_pid() AND c.relname = ANY ($1)
	                               AND l.mode IN ('ShareRowExclusiveLock', 'ExclusiveLock', 'AccessExclusiveLock') ORDER BY 1`, parents)
	if err != nil {
		t.Fatal(err)
	}
	held, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, p := range parents {
		want = append(want, p+" ShareRowExclusiveLock")
	}
	if !slices.Equal(held, want) {
		t.Errorf("the parents' strong locks are %q, want SHARE ROW EXCLUSIVE on each of the five and nothing stronger: %q", held, want)
	}
	t.Logf("measured: %s", strings.Join(held, ", "))

	probe := func(sql string) error {
		ptx, err := other.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := ptx.Rollback(context.Background()); err != nil {
				t.Logf("rollback the probe: %v", err)
			}
		}()
		if _, err := ptx.Exec(ctx, `SET LOCAL lock_timeout = '2s'`); err != nil {
			t.Fatal(err)
		}
		_, err = ptx.Exec(ctx, sql)
		return err
	}
	for _, p := range parents {
		if err := probe(`SELECT 1 FROM public.` + p + ` LIMIT 1 FOR KEY SHARE SKIP LOCKED`); err != nil {
			t.Errorf("a tap's FOR KEY SHARE on %s waited behind the Up: %v", p, err)
		}
	}
	if err := probe(`LOCK TABLE public.tenants IN ROW EXCLUSIVE MODE NOWAIT`); err == nil {
		t.Error("CONTROL: a writer's ROW EXCLUSIVE on tenants did not wait -- the probe does not see the Up's locks")
	} else if code, _ := opCode(err); code != sqlstateLockNotAvailable {
		t.Errorf("CONTROL: a writer's ROW EXCLUSIVE on tenants: %v, want 55P03", err)
	}
}
