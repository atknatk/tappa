package db

// unitassignment_test.go -- migration 00127 (M17-08, ADR 0052 "M17-08 uygulama notu"): every employee's
// home unit, dated from a Monday, in an append-only history; the starting row of every employee with a home
// venue (the backfill) and the coverage query. Everything runs in opTx's transaction, rolled back; the
// product's statements run as tappa_app in the tenant's context.

import (
	"context"
	"errors"
	"fmt"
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
	unitFile = "00127_date_every_employees_home_unit.sql"
	// unitMigration is 00127's number: its Down refuses while a panel row exists, and the staff domain's
	// tests commit them (every Add and every unit-changing Move) -- the walks set them aside first
	// (aiLaterMigrations).
	unitMigration = 127
)

// unitSetAsideSQL lifts 00127's Down refusal inside a walk's transaction: every panel row. The table is
// append-only for every role (tappa_forbid_mutation), so the row trigger is set aside for the one
// statement; the rollback brings the rows back.
const unitSetAsideSQL = `SET LOCAL session_replication_role = replica;
DELETE FROM public.employee_unit_assignments WHERE source <> 'backfill';
SET LOCAL session_replication_role = origin;`

// unitCoverageSQL is the card's coverage query: employees with a home venue and no unit row. 00127's last
// block refuses the migration unless it is 0.
const unitCoverageSQL = `SELECT count(*) FROM public.employees AS e
 WHERE e.location_id IS NOT NULL
   AND NOT EXISTS (SELECT 1 FROM public.employee_unit_assignments AS a
                    WHERE a.tenant_id = e.tenant_id AND a.employee_id = e.id)`

// unitDownTables are what 00127's Down locks, in one statement.
var unitDownTables = []string{"admin_users", "departments", "employee_unit_assignments", "employees", "locations", "tenants"}

// unitWorld is one business (Europe/Malta, the column's default) with two venues, a department under the
// second, an owner and an employee at the first.
type unitWorld struct {
	tenant, venue, venue2, department, owner, employee uuid.UUID
}

func unitNewWorld(t *testing.T, ctx context.Context, tx pgx.Tx) unitWorld {
	t.Helper()
	w := unitWorld{tenant: aiTenant(t, ctx, tx), venue: uuid.New(), venue2: uuid.New(), department: uuid.New(), employee: uuid.New()}
	aiExec(t, ctx, tx, `INSERT INTO locations (id, tenant_id, name) VALUES ($1, $2, 'M17-08 Venue'), ($3, $2, 'M17-08 Venue Two')`,
		w.venue, w.tenant, w.venue2)
	aiExec(t, ctx, tx, `INSERT INTO departments (id, tenant_id, location_id, name) VALUES ($1, $2, $3, 'M17-08 Kitchen')`,
		w.department, w.tenant, w.venue2)
	w.owner = aiAdmin(t, ctx, tx, w.tenant, aiEmail())
	aiExec(t, ctx, tx, `INSERT INTO employees (id, tenant_id, location_id, full_name, status, invited_at)
	                    VALUES ($1, $2, $3, 'M17-08 Person', 'active', now())`, w.employee, w.tenant, w.venue)
	return w
}

// unitApp runs one statement as tappa_app in tenant's context with actor as the transaction's marked actor
// (uuid.Nil: no marker), inside a savepoint (a refusal does not abort the test's transaction).
func unitApp(t *testing.T, ctx context.Context, tx pgx.Tx, tenant, actor uuid.UUID, sql string, args ...any) error {
	t.Helper()
	return aiApp(t, ctx, tx, tenant, func(app pgx.Tx) error {
		if actor != uuid.Nil {
			if _, err := app.Exec(ctx, `SELECT set_config('tappa.admin_actor', $1, true)`, actor.String()); err != nil {
				return err
			}
		}
		_, err := app.Exec(ctx, sql, args...)
		if _, rerr := app.Exec(ctx, `SELECT set_config('tappa.admin_actor', '', true)`); rerr != nil && err == nil {
			err = rerr
		}
		return err
	})
}

// unitPanelInsert is the product's write as tappa_app would send it: the person's unit from monday,
// written by writer.
const unitPanelInsert = `INSERT INTO employee_unit_assignments (tenant_id, employee_id, location_id, department_id, effective_from, created_by)
VALUES ($1, $2, $3, $4, $5::date, $6)`

// unitWantConstraint fails unless err is code raised by constraint.
func unitWantConstraint(t *testing.T, err error, code, constraint, what string) {
	t.Helper()
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != code || pg.ConstraintName != constraint {
		t.Fatalf("%s: %v, want %s on %s", what, err, code, constraint)
	}
}

// ------------------------------------------------------------- the schema --

// TestUnitAssignments00127_TheFiveAndTheReach: the table is born with CLAUDE.md §6's five (tenant_id NOT
// NULL, ENABLE + FORCE, one USING + WITH CHECK policy on the NULLIF expression, a btree index led by
// tenant_id -- the card's (tenant_id, employee_id, effective_from) --, tappa_app's narrow grant); tappa_app
// reads every column and inserts six -- never id, source or created_at -- and holds no UPDATE, DELETE,
// TRUNCATE, TRIGGER or REFERENCES; PUBLIC and every other product role reach nothing; the three triggers
// are bound as the card says (row UPDATE OR DELETE and statement TRUNCATE to tappa_forbid_mutation, a row
// AFTER INSERT WHEN source = 'panel' to the actor check -- 00126's shape, so it reads the row as stored), and
// the actor check is an INVOKER function only its owner may execute.
func TestUnitAssignments00127_TheFiveAndTheReach(t *testing.T) {
	ctx, tx := opTx(t)
	const tb = "employee_unit_assignments"
	var enabled, forced bool
	if err := tx.QueryRow(ctx, `SELECT relrowsecurity, relforcerowsecurity FROM pg_class WHERE oid = 'public.employee_unit_assignments'::regclass`).Scan(&enabled, &forced); err != nil {
		t.Fatal(err)
	}
	if !enabled || !forced {
		t.Errorf("ENABLE=%v FORCE=%v, want both", enabled, forced)
	}
	var using, check string
	if err := tx.QueryRow(ctx, `SELECT pg_get_expr(polqual, polrelid), pg_get_expr(polwithcheck, polrelid) FROM pg_policy
	                             WHERE polrelid = 'public.employee_unit_assignments'::regclass`).Scan(&using, &check); err != nil {
		t.Fatalf("the one policy: %v", err)
	}
	for _, e := range []string{using, check} {
		if !strings.Contains(e, "NULLIF(current_setting('app.tenant_id'::text, true), ''::text)") || !strings.HasPrefix(e, "(tenant_id = ") {
			t.Errorf("the policy reads %q, want tenant_id against the NULLIF context (ADR 0002)", e)
		}
	}
	if opInt(t, ctx, tx, `SELECT count(*) FROM pg_attribute WHERE attrelid = 'public.employee_unit_assignments'::regclass AND attname = 'tenant_id' AND attnotnull`) != 1 {
		t.Error("tenant_id is not NOT NULL")
	}
	var idx string
	if err := tx.QueryRow(ctx, `SELECT pg_get_indexdef('public.employee_unit_assignments_tenant_employee_from_idx'::regclass)`).Scan(&idx); err != nil {
		t.Fatalf("the card's index: %v", err)
	}
	if !strings.HasSuffix(idx, "USING btree (tenant_id, employee_id, effective_from)") {
		t.Errorf("the card's index is %q", idx)
	}

	for _, c := range []struct{ priv, want string }{
		{"SELECT", "id,tenant_id,employee_id,location_id,department_id,effective_from,source,created_by,created_at"},
		{"INSERT", "tenant_id,employee_id,location_id,department_id,effective_from,created_by"},
		{"UPDATE", ""},
		{"REFERENCES", ""},
	} {
		if got := opColumns(t, ctx, tx, "tappa_app", tb, c.priv); got != c.want {
			t.Errorf("tappa_app %s on %s = %q, want %q", c.priv, tb, got, c.want)
		}
	}
	for _, verb := range []string{"DELETE", "TRUNCATE", "TRIGGER"} {
		if opInt(t, ctx, tx, `SELECT has_table_privilege('tappa_app', 'public.employee_unit_assignments', $1)::int`, verb) != 0 {
			t.Errorf("tappa_app holds %s on %s", verb, tb)
		}
	}
	for _, role := range []string{"public", "tappa_identitydefiner", "tappa_resolver", "tappa_opdefiner", "tappa_operator", "tappa_holdingdefiner", "tappa_feedwriter"} {
		if n := opInt(t, ctx, tx, `SELECT (has_any_column_privilege($1, 'public.employee_unit_assignments'::regclass, 'SELECT')
		                                  OR has_any_column_privilege($1, 'public.employee_unit_assignments'::regclass, 'INSERT')
		                                  OR has_any_column_privilege($1, 'public.employee_unit_assignments'::regclass, 'UPDATE')
		                                  OR has_table_privilege($1, 'public.employee_unit_assignments'::regclass, 'DELETE'))::int`, role); n != 0 {
			t.Errorf("%s reaches %s", role, tb)
		}
	}

	var triggers string
	if err := tx.QueryRow(ctx, `SELECT string_agg(pg_get_triggerdef(oid), E'\n' ORDER BY tgname) FROM pg_trigger
	                             WHERE tgrelid = 'public.employee_unit_assignments'::regclass AND NOT tgisinternal`).Scan(&triggers); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		// 00161 (M17-31): the week lock's belt on a unit row.
		"CREATE TRIGGER employee_unit_assignments_hr_week_is_open BEFORE INSERT ON public.employee_unit_assignments FOR EACH ROW EXECUTE FUNCTION tappa_hr_unit_assignment_week_is_open()",
		"CREATE TRIGGER employee_unit_assignments_name_the_actor AFTER INSERT ON public.employee_unit_assignments FOR EACH ROW WHEN ((new.source = 'panel'::text)) EXECUTE FUNCTION employee_unit_assignments_name_the_actor()",
		"CREATE TRIGGER employee_unit_assignments_no_mutation BEFORE DELETE OR UPDATE ON public.employee_unit_assignments FOR EACH ROW EXECUTE FUNCTION tappa_forbid_mutation()",
		"CREATE TRIGGER employee_unit_assignments_no_truncate BEFORE TRUNCATE ON public.employee_unit_assignments FOR EACH STATEMENT EXECUTE FUNCTION tappa_forbid_mutation()",
	} {
		if !strings.Contains(triggers, want) {
			t.Errorf("the table's triggers lack\n  %s\nthey are:\n%s", want, triggers)
		}
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM pg_trigger WHERE tgrelid = 'public.employee_unit_assignments'::regclass AND NOT tgisinternal`); n != 4 {
		t.Errorf("%d triggers on the table, want 4 (00127's three and 00161's week belt)", n)
	}
	var owner string
	var definer, appExec, publicExec bool
	if err := tx.QueryRow(ctx, `SELECT pg_get_userbyid(p.proowner), p.prosecdef,
	                                    has_function_privilege('tappa_app', p.oid, 'EXECUTE'),
	                                    EXISTS (SELECT 1 FROM aclexplode(coalesce(p.proacl, acldefault('f', p.proowner))) a WHERE a.grantee = 0)
	                               FROM pg_proc p WHERE p.oid = 'public.employee_unit_assignments_name_the_actor()'::regprocedure`).Scan(&owner, &definer, &appExec, &publicExec); err != nil {
		t.Fatal(err)
	}
	if owner != "tappa_owner" || definer || appExec || publicExec {
		t.Errorf("the actor check: owner=%s definer=%v tappa_app EXECUTE=%v PUBLIC EXECUTE=%v, want tappa_owner, INVOKER, neither", owner, definer, appExec, publicExec)
	}
}

// TestRLS_EmployeeUnitAssignments_TenantIsolation is the isolation test (CLAUDE.md §8), UNFILTERED: A's
// connection counts its own row and none of B's (the positive control is A's own row); a connection with
// no tenant context counts none; an insert naming B's tenant from A's context -- B's own admin marked as
// the actor, so the actor check passes -- is refused by the policy's WITH CHECK.
func TestRLS_EmployeeUnitAssignments_TenantIsolation(t *testing.T) {
	ctx, tx := opTx(t)
	a, b := unitNewWorld(t, ctx, tx), unitNewWorld(t, ctx, tx)
	for _, w := range []unitWorld{a, b} {
		if err := unitApp(t, ctx, tx, w.tenant, w.owner, unitPanelInsert, w.tenant, w.employee, w.venue, nil, "2026-12-07", w.owner); err != nil {
			t.Fatalf("PREMISE: the product's own write in its own business: %v", err)
		}
	}
	var seen int64
	if err := aiApp(t, ctx, tx, a.tenant, func(app pgx.Tx) error {
		return app.QueryRow(ctx, `SELECT count(*) FROM employee_unit_assignments`).Scan(&seen)
	}); err != nil {
		t.Fatal(err)
	}
	if seen != 1 {
		t.Errorf("A's connection sees %d rows with no filter, want 1 (its own)", seen)
	}
	if err := aiApp(t, ctx, tx, uuid.Nil, func(app pgx.Tx) error {
		return app.QueryRow(ctx, `SELECT count(*) FROM employee_unit_assignments`).Scan(&seen)
	}); err != nil {
		t.Fatal(err)
	}
	if seen != 0 {
		t.Errorf("a connection with no tenant context sees %d rows, want 0", seen)
	}
	opWant(t, unitApp(t, ctx, tx, a.tenant, b.owner, unitPanelInsert, b.tenant, b.employee, b.venue, nil, "2026-12-14", b.owner),
		sqlstateInsufficientPrivi, "A's context inserting a row of B")

	// M17-43 (00167): a /v1 row -- the runner's source marker, no writer, source 'api' from the DEFAULT -- is as isolated:
	// B's own is written, A's connection still sees only its own row, and A's context cannot write one of B's.
	next := planWeek(t, 1).Monday().String()
	apiInsert := func(in uuid.UUID, w unitWorld) error {
		return aiApp(t, ctx, tx, in, func(app pgx.Tx) error {
			if _, err := app.Exec(ctx, `SELECT set_config('tappa.admin_actor_source', 'api', true)`); err != nil {
				return err
			}
			_, err := app.Exec(ctx, unitPanelInsert, w.tenant, w.employee, w.venue, nil, next, nil)
			return err
		})
	}
	if err := apiInsert(b.tenant, b); err != nil {
		t.Fatalf("PREMISE: B's own api row: %v", err)
	}
	if err := aiApp(t, ctx, tx, a.tenant, func(app pgx.Tx) error {
		return app.QueryRow(ctx, `SELECT count(*) FROM employee_unit_assignments`).Scan(&seen)
	}); err != nil {
		t.Fatal(err)
	}
	if seen != 1 {
		t.Errorf("after B's api row A's connection sees %d rows with no filter, want 1 (its own)", seen)
	}
	if err := aiApp(t, ctx, tx, b.tenant, func(app pgx.Tx) error {
		return app.QueryRow(ctx, `SELECT count(*) FROM employee_unit_assignments WHERE source = 'api'`).Scan(&seen)
	}); err != nil {
		t.Fatal(err)
	}
	if seen != 1 {
		t.Errorf("B's connection sees %d api rows, want its one", seen)
	}
	opWant(t, apiInsert(a.tenant, b), sqlstateInsufficientPrivi, "A's context inserting an api row of B")
}

// TestUnitAssignments00127_RowsAreAppendOnlyForEveryRole: tappa_app may neither UPDATE nor DELETE a row
// (42501, the grant); the owner -- the role a deploy authenticates as -- is refused both by
// tappa_forbid_mutation (23001), and TRUNCATE too (appendonly_truncate_test.go's truncateTargets carries
// the table as well). The row is still there after every attempt.
func TestUnitAssignments00127_RowsAreAppendOnlyForEveryRole(t *testing.T) {
	ctx, tx := opTx(t)
	w := unitNewWorld(t, ctx, tx)
	if err := unitApp(t, ctx, tx, w.tenant, w.owner, unitPanelInsert, w.tenant, w.employee, w.venue, nil, "2026-12-07", w.owner); err != nil {
		t.Fatalf("PREMISE: %v", err)
	}
	opWant(t, unitApp(t, ctx, tx, w.tenant, w.owner, `UPDATE employee_unit_assignments SET effective_from = '2026-12-14' WHERE employee_id = $1`, w.employee),
		sqlstateInsufficientPrivi, "tappa_app UPDATE")
	opWant(t, unitApp(t, ctx, tx, w.tenant, w.owner, `DELETE FROM employee_unit_assignments WHERE employee_id = $1`, w.employee),
		sqlstateInsufficientPrivi, "tappa_app DELETE")
	opWant(t, opTry(t, ctx, tx, `UPDATE employee_unit_assignments SET effective_from = '2026-12-14' WHERE employee_id = $1`, w.employee),
		sqlstateRestrictViolation, "the owner's UPDATE")
	opWant(t, opTry(t, ctx, tx, `DELETE FROM employee_unit_assignments WHERE employee_id = $1`, w.employee),
		sqlstateRestrictViolation, "the owner's DELETE")
	opWant(t, opTry(t, ctx, tx, `TRUNCATE employee_unit_assignments`), sqlstateRestrictViolation, "the owner's TRUNCATE")
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM employee_unit_assignments WHERE employee_id = $1 AND effective_from = '2026-12-07'`, w.employee); n != 1 {
		t.Errorf("%d rows after the refused changes, want the one row as written", n)
	}
}

// TestUnitAssignments00127_TheChecksAndTheKeys: a row starts on a Monday (23514 on
// employee_unit_assignments_from_a_monday for every other weekday and for 'infinity' and '-infinity' -- their
// ISODOW is NULL, and a NULL CHECK would pass; a Monday passes); a panel row names a
// writer and a backfill or an api row names none (23514 on employee_unit_assignments_panel_rows_name_a_writer,
// both ways); the source is one of three (00167); the writer, the employee and the unit are this business's (23503 on the
// composite keys -- another business's admin, venue or department is refused).
func TestUnitAssignments00127_TheChecksAndTheKeys(t *testing.T) {
	ctx, tx := opTx(t)
	w, other := unitNewWorld(t, ctx, tx), unitNewWorld(t, ctx, tx)
	monday := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	for d := 1; d < 7; d++ {
		day := monday.AddDate(0, 0, d).Format(time.DateOnly)
		unitWantConstraint(t, unitApp(t, ctx, tx, w.tenant, w.owner, unitPanelInsert, w.tenant, w.employee, w.venue, nil, day, w.owner),
			sqlstateCheckViolation, "employee_unit_assignments_from_a_monday", "a row from "+day)
	}
	for _, day := range []string{"infinity", "-infinity"} {
		unitWantConstraint(t, unitApp(t, ctx, tx, w.tenant, w.owner, unitPanelInsert, w.tenant, w.employee, w.venue, nil, day, w.owner),
			sqlstateCheckViolation, "employee_unit_assignments_from_a_monday", "a row from "+day)
	}
	if err := unitApp(t, ctx, tx, w.tenant, w.owner, unitPanelInsert, w.tenant, w.employee, w.venue, nil, "2026-12-07", w.owner); err != nil {
		t.Fatalf("a row from Monday 2026-12-07: %v", err)
	}
	// The owner's own inserts name source. The CHECK is evaluated before the AFTER actor check, so a panel row
	// naming no writer meets the CHECK itself (no marker set); and with the triggers set aside it still does --
	// the CHECK holds on its own.
	const owned = `INSERT INTO employee_unit_assignments (tenant_id, employee_id, location_id, department_id, effective_from, source, created_by)
	               VALUES ($1, $2, $3, NULL, '2026-12-14', $4, $5)`
	unitWantConstraint(t, opTry(t, ctx, tx, owned, w.tenant, w.employee, w.venue, "backfill", w.owner),
		sqlstateCheckViolation, "employee_unit_assignments_panel_rows_name_a_writer", "a backfill row naming a writer")
	unitWantConstraint(t, opTry(t, ctx, tx, owned, w.tenant, w.employee, w.venue, "panel", nil),
		sqlstateCheckViolation, "employee_unit_assignments_panel_rows_name_a_writer", "a panel row naming no writer")
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		aiExec(t, ctx, sp, `SET LOCAL session_replication_role = replica`)
		unitWantConstraint(t, opTry(t, ctx, sp, owned, w.tenant, w.employee, w.venue, "panel", nil),
			sqlstateCheckViolation, "employee_unit_assignments_panel_rows_name_a_writer", "a panel row naming no writer (triggers aside)")
	})
	// M17-43 (00167): 'api' joined the set; like a backfill row it names no writer (the same CHECK, both ways).
	unitWantConstraint(t, opTry(t, ctx, tx, owned, w.tenant, w.employee, w.venue, "sandbox", nil),
		sqlstateCheckViolation, "employee_unit_assignments_source_known", "a source outside the three")
	unitWantConstraint(t, opTry(t, ctx, tx, owned, w.tenant, w.employee, w.venue, "api", w.owner),
		sqlstateCheckViolation, "employee_unit_assignments_panel_rows_name_a_writer", "an api row naming a writer")
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		if err := opTry(t, ctx, sp, owned, w.tenant, w.employee, w.venue, "api", nil); err != nil {
			t.Errorf("the owner's api row (no writer): %v", err)
		}
	})
	if err := opTry(t, ctx, tx, owned, w.tenant, w.employee, w.venue, "backfill", nil); err != nil {
		t.Fatalf("the owner's backfill row (no writer): %v", err)
	}

	// The keys, as tappa_app: the actor check passes (the marker is the writer named), the key refuses. These are
	// the person's rows after the first, so 00161's belt (tappa_hr_unit_assignment_week_is_open) refuses any that
	// starts before this week's Monday in the business's zone -- and it runs before the keys. The day is therefore
	// the product's own Move day on the transaction's clock (the now() the belt reads), never a fixed date: a fixed
	// Monday ages into the past and the belt's 23514 masks the key's 23503 (CI, Monday 2026-12-28).
	var txNow time.Time
	if err := tx.QueryRow(ctx, `SELECT now()`).Scan(&txNow); err != nil {
		t.Fatal(err)
	}
	later := unitMoveMonday(txNow, planMalta(t)).String()
	unitWantConstraint(t, unitApp(t, ctx, tx, w.tenant, other.owner, unitPanelInsert, w.tenant, w.employee, w.venue, nil, later, other.owner),
		sqlstateForeignKeyViolation, "employee_unit_assignments_created_by_fk", "a writer of another business")
	unitWantConstraint(t, unitApp(t, ctx, tx, w.tenant, w.owner, unitPanelInsert, w.tenant, w.employee, other.venue, nil, later, w.owner),
		sqlstateForeignKeyViolation, "employee_unit_assignments_location_fk", "a venue of another business")
	unitWantConstraint(t, unitApp(t, ctx, tx, w.tenant, w.owner, unitPanelInsert, w.tenant, w.employee, w.venue2, other.department, later, w.owner),
		sqlstateForeignKeyViolation, "employee_unit_assignments_department_fk", "a department of another business")
	unitWantConstraint(t, unitApp(t, ctx, tx, w.tenant, w.owner, unitPanelInsert, w.tenant, other.employee, w.venue, nil, later, w.owner),
		sqlstateForeignKeyViolation, "employee_unit_assignments_employee_fk", "an employee of another business")
	// The positive control for the four: the same row with this business's own ids.
	if err := unitApp(t, ctx, tx, w.tenant, w.owner, unitPanelInsert, w.tenant, w.employee, w.venue2, w.department, later, w.owner); err != nil {
		t.Fatalf("the control (this business's writer, employee, venue and department): %v", err)
	}
}

// unitMoveMonday is the Monday a panel row after the person's first starts from, worked out as the product
// works it out (Staff.Move: workweek.TransferWeek of today, today being now in the business's zone). It is
// always after this week's Monday in that zone, so 00161's not-backdated belt passes it on every weekday.
func unitMoveMonday(now time.Time, zone *time.Location) workweek.Date {
	return workweek.TransferWeek(workweek.DateIn(now, zone)).Monday()
}

// TestUnitAssignments00127_TheMoveMondayClearsTheBelt pins unitMoveMonday on an injected clock (no database):
// on a Sunday, on a Monday, and on both sides of the Sunday->Monday midnight in Europe/Malta -- the first hour of
// a Maltese Monday is still Sunday in UTC. The Move day is the next Monday after the business's today and is
// strictly after this week's Monday as 00161's belt counts it (today - (ISODOW - 1), in the business's zone);
// 2026-12-21, the date the keys case once fixed, is refused from Malta's Monday 2026-12-28 on.
func TestUnitAssignments00127_TheMoveMondayClearsTheBelt(t *testing.T) {
	malta := planMalta(t)
	at := func(s string) time.Time {
		v, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	// beltMonday is the belt's "this week's Monday": today - (ISODOW - 1), Sunday being ISODOW 7.
	beltMonday := func(now time.Time) workweek.Date {
		today := workweek.DateIn(now, malta)
		isodow := int(today.Weekday())
		if isodow == 0 {
			isodow = 7
		}
		return today.AddDays(-(isodow - 1))
	}
	stale, err := workweek.ParseDate("2026-12-21")
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name, now, belt, move string
		staleRefused          bool
	}{
		{"a Sunday afternoon", "2026-12-27T13:00:00Z", "2026-12-21", "2026-12-28", false},
		{"the last second of Sunday in Malta", "2026-12-27T22:59:59Z", "2026-12-21", "2026-12-28", false},
		{"Malta's Monday midnight, still Sunday in UTC", "2026-12-27T23:00:00Z", "2026-12-28", "2027-01-04", true},
		{"a Monday afternoon", "2026-12-28T13:00:00Z", "2026-12-28", "2027-01-04", true},
		{"the last second of Monday in Malta", "2026-12-28T22:59:59Z", "2026-12-28", "2027-01-04", true},
		{"a summer Sunday->Monday midnight (CEST)", "2026-06-28T22:00:00Z", "2026-06-29", "2026-07-06", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			now := at(tc.now)
			move, belt := unitMoveMonday(now, malta), beltMonday(now)
			if belt.String() != tc.belt || move.String() != tc.move {
				t.Fatalf("at %s: belt Monday %s, Move Monday %s; want %s, %s", tc.now, belt, move, tc.belt, tc.move)
			}
			if move.Weekday() != time.Monday || !move.After(belt) {
				t.Errorf("at %s: the Move day %s (%s) is not a Monday after the belt's %s", tc.now, move, move.Weekday(), belt)
			}
			if refused := stale.Before(belt); refused != tc.staleRefused {
				t.Errorf("at %s: the belt refuses 2026-12-21 = %v, want %v", tc.now, refused, tc.staleRefused)
			}
		})
	}
}

// TestUnitAssignments00127_APanelRowNamesTheTransactionsActor: a panel row's writer is the transaction's
// marked actor, for tappa_app and for the owner alike (42501 otherwise): no marker, an empty one, another
// admin's -- even one of this business -- are refused, and a marker that is not a uuid fails its cast
// (22P02); the marked writer passes. tappa_app cannot name source, id or created_at at all (42501, the column
// grant), so every row it writes is a panel row. A backfill row, the owner's, needs no actor. The check is an
// AFTER trigger (audit round 1): a BEFORE trigger that sorts after its name and rewrites created_by to a
// colleague is still refused -- the check reads the row as stored. (With the check as a BEFORE trigger the
// rewrite ran after it and the colleague's row landed: the mutation below.)
func TestUnitAssignments00127_APanelRowNamesTheTransactionsActor(t *testing.T) {
	ctx, tx := opTx(t)
	w := unitNewWorld(t, ctx, tx)
	colleague := aiAdmin(t, ctx, tx, w.tenant, aiEmail())
	opWant(t, unitApp(t, ctx, tx, w.tenant, uuid.Nil, unitPanelInsert, w.tenant, w.employee, w.venue, nil, "2026-12-07", w.owner),
		sqlstateInsufficientPrivi, "tappa_app with no marker")
	opWant(t, unitApp(t, ctx, tx, w.tenant, colleague, unitPanelInsert, w.tenant, w.employee, w.venue, nil, "2026-12-07", w.owner),
		sqlstateInsufficientPrivi, "tappa_app marking a colleague and naming the owner")
	opWant(t, aiApp(t, ctx, tx, w.tenant, func(app pgx.Tx) error {
		if _, err := app.Exec(ctx, `SELECT set_config('tappa.admin_actor', 'not-a-uuid', true)`); err != nil {
			return err
		}
		_, err := app.Exec(ctx, unitPanelInsert, w.tenant, w.employee, w.venue, nil, "2026-12-07", w.owner)
		return err
	}), "22P02", "a marker that is not a uuid")
	for _, c := range []struct{ what, sql string }{
		{"source", `INSERT INTO employee_unit_assignments (tenant_id, employee_id, location_id, effective_from, source) VALUES ($1, $2, $3, '2026-12-07', 'backfill')`},
		{"id", `INSERT INTO employee_unit_assignments (id, tenant_id, employee_id, location_id, effective_from, created_by) VALUES (gen_random_uuid(), $1, $2, $3, '2026-12-07', $4)`},
		{"created_at", `INSERT INTO employee_unit_assignments (tenant_id, employee_id, location_id, effective_from, created_by, created_at) VALUES ($1, $2, $3, '2026-12-07', $4, now())`},
	} {
		args := []any{w.tenant, w.employee, w.venue}
		if c.what != "source" {
			args = append(args, w.owner)
		}
		opWant(t, unitApp(t, ctx, tx, w.tenant, w.owner, c.sql, args...), sqlstateInsufficientPrivi, "tappa_app naming "+c.what)
	}
	// The owner too: a panel row needs the marker.
	opWant(t, opTry(t, ctx, tx, unitPanelInsert, w.tenant, w.employee, w.venue, nil, "2026-12-07", w.owner),
		sqlstateInsufficientPrivi, "the owner's panel row with no marker")
	// A later BEFORE trigger rewrites the writer after the marked one was named.
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		aiExec(t, ctx, sp, fmt.Sprintf(`CREATE FUNCTION public.zz_unit_rewrite_writer() RETURNS trigger LANGUAGE plpgsql AS $f$
		    BEGIN NEW.created_by := %s; RETURN NEW; END $f$`, pgQuote(colleague.String())+"::uuid"))
		aiExec(t, ctx, sp, `CREATE TRIGGER zz_unit_rewrite_writer BEFORE INSERT ON public.employee_unit_assignments
		                    FOR EACH ROW EXECUTE FUNCTION public.zz_unit_rewrite_writer()`)
		opWant(t, unitApp(t, ctx, sp, w.tenant, w.owner, unitPanelInsert, w.tenant, w.employee, w.venue, nil, "2026-12-14", w.owner),
			sqlstateInsufficientPrivi, "a later BEFORE trigger rewriting the marked writer to a colleague")
	})
	if err := unitApp(t, ctx, tx, w.tenant, w.owner, unitPanelInsert, w.tenant, w.employee, w.venue, nil, "2026-12-07", w.owner); err != nil {
		t.Fatalf("tappa_app marking the writer it names: %v", err)
	}
	var source string
	if err := tx.QueryRow(ctx, `SELECT source FROM employee_unit_assignments WHERE employee_id = $1`, w.employee).Scan(&source); err != nil || source != "panel" {
		t.Fatalf("tappa_app's row: source %q (%v), want panel", source, err)
	}
	// M17-43 (00167): inside a /v1 write -- the runner's transaction-local source marker -- tappa_app's writer-less row
	// is 'api' (source's DEFAULT); the same row unmarked is a panel row naming no writer, and a marked row naming an
	// admin is an api row naming one: both refused by the one CHECK. From next Monday: a later row is not backdated.
	next := planWeek(t, 1).Monday().String()
	apiRow := func(mark bool, writer any) error {
		return aiApp(t, ctx, tx, w.tenant, func(app pgx.Tx) error {
			if mark {
				if _, err := app.Exec(ctx, `SELECT set_config('tappa.admin_actor_source', 'api', true)`); err != nil {
					return err
				}
			}
			_, err := app.Exec(ctx, unitPanelInsert, w.tenant, w.employee, w.venue, nil, next, writer)
			return err
		})
	}
	unitWantConstraint(t, apiRow(false, nil), sqlstateCheckViolation, "employee_unit_assignments_panel_rows_name_a_writer",
		"tappa_app's writer-less row with no source marker")
	unitWantConstraint(t, apiRow(true, w.owner), sqlstateCheckViolation, "employee_unit_assignments_panel_rows_name_a_writer",
		"tappa_app's marked row naming an admin")
	if err := apiRow(true, nil); err != nil {
		t.Fatalf("tappa_app's marked, writer-less row: %v", err)
	}
	var writer *uuid.UUID
	if err := tx.QueryRow(ctx, `SELECT source, created_by FROM employee_unit_assignments WHERE employee_id = $1 AND effective_from = $2::date`,
		w.employee, next).Scan(&source, &writer); err != nil || source != "api" || writer != nil {
		t.Fatalf("the marked row: source %q, created_by %v (%v), want api and none", source, writer, err)
	}
}

// TestUnitAssignments00127_AUnitSeenInHistoryIsNotDeleted (HR-REF §1.1.3): once a row names a venue or a
// department, deleting it is refused by 00127's ON DELETE RESTRICT keys (23503, named), even after the
// employee has moved away -- as tappa_app (the product's delete) and as the owner. The positive control: a
// department no row names, and no employee, is deleted.
func TestUnitAssignments00127_AUnitSeenInHistoryIsNotDeleted(t *testing.T) {
	ctx, tx := opTx(t)
	w := unitNewWorld(t, ctx, tx)
	venue3 := uuid.New()
	aiExec(t, ctx, tx, `INSERT INTO locations (id, tenant_id, name) VALUES ($1, $2, 'M17-08 Venue Three')`, venue3, w.tenant)
	// From next Monday: a panel row after the person's first may not start before this week (00161's unit belt, M17-31
	// choice 12), and the history's dates are this test's to choose.
	next := planWeek(t, 1).Monday()
	for _, c := range []struct {
		loc  uuid.UUID
		dep  any
		from string
	}{{venue3, nil, next.String()}, {w.venue2, w.department, next.AddDays(7).String()}, {w.venue, nil, next.AddDays(14).String()}} {
		if err := unitApp(t, ctx, tx, w.tenant, w.owner, unitPanelInsert, w.tenant, w.employee, c.loc, c.dep, c.from, w.owner); err != nil {
			t.Fatalf("PREMISE: %v", err)
		}
	}
	// The employees row is back at the first venue: nothing but the history names venue3 or the department.
	unitWantConstraint(t, unitApp(t, ctx, tx, w.tenant, uuid.Nil, `DELETE FROM locations WHERE tenant_id = $1 AND id = $2`, w.tenant, venue3),
		sqlstateForeignKeyViolation, "employee_unit_assignments_location_fk", "tappa_app deleting a venue in the history")
	unitWantConstraint(t, unitApp(t, ctx, tx, w.tenant, uuid.Nil, `DELETE FROM departments WHERE tenant_id = $1 AND id = $2`, w.tenant, w.department),
		sqlstateForeignKeyViolation, "employee_unit_assignments_department_fk", "tappa_app deleting a department in the history")
	unitWantConstraint(t, opTry(t, ctx, tx, `DELETE FROM locations WHERE id = $1`, venue3),
		sqlstateForeignKeyViolation, "employee_unit_assignments_location_fk", "the owner deleting a venue in the history")
	spare := uuid.New()
	aiExec(t, ctx, tx, `INSERT INTO departments (id, tenant_id, location_id, name) VALUES ($1, $2, $3, 'M17-08 Spare')`, spare, w.tenant, venue3)
	if err := unitApp(t, ctx, tx, w.tenant, uuid.Nil, `DELETE FROM departments WHERE tenant_id = $1 AND id = $2`, w.tenant, spare); err != nil {
		t.Fatalf("the control: a department nothing names: %v", err)
	}
}

// ----------------------------------------------------------- the migration --

// TestUnitAssignments00127_OpensWithASecondsLockTimeout (the hot table rule): the Up and the Down open with
// lock_timeout -- the Up's keys take SHARE ROW EXCLUSIVE on employees and three more parents, the Down's
// DROP ACCESS EXCLUSIVE on them, and neither may queue everyone behind a long transaction.
func TestUnitAssignments00127_OpensWithASecondsLockTimeout(t *testing.T) {
	const want = "SET LOCAL lock_timeout = '1s';"
	up, down := opMigrationSections(t, unitFile)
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
			t.Errorf("%s's %s opens with %q, want %q", unitFile, name, first, want)
		}
	}
}

// unitFixture is one employee of the walk's world: where they are, when their row was created (the
// instant whose Monday, in the business's zone, the backfill writes) and the Monday expected.
type unitFixture struct {
	id, tenant  uuid.UUID
	loc, dep    *uuid.UUID
	status, ref string
	created     time.Time
	zone        string
	monday      string // "" = no row: no home venue
}

// TestUnitAssignments00127_TheBackfillAndTheDown is the card's migration criteria, in this test's
// transaction (rolled back), with the tables the Down locks taken first (lockForDowns):
//
//   - a panel row: the Down is 55000 naming 00127 and changes nothing (the table stays);
//   - a runner that is neither superuser nor BYPASSRLS: the Up is 42501 before it creates anything;
//   - otherwise the Down drops the table and its function, taking no strong lock outside the tables it
//     names; the employees written then -- active, invited and deactivated, a department unit and venue
//     units, two zones, one with no home venue (API-managed, K-14) -- are what the Up backfills: one
//     'backfill' row each, no writer, the unit the row holds, from the Monday of the week the row was
//     created in, IN THE BUSINESS'S ZONE (2026-06-14T22:30Z is Monday in Malta, Sunday in UTC; 2026-06-15T02:30Z
//     is still Sunday in New York), the same Monday internal/domain/workweek's WeekAt gives; the
//     venue-less employee gets none and is the one counted without a unit;
//   - the coverage query is 0 after the Up -- over the whole database, not only the fixtures.
func TestUnitAssignments00127_TheBackfillAndTheDown(t *testing.T) {
	ctx, tx := opTx(t)
	up, down := opMigrationSections(t, unitFile)
	got := downTables(down)
	slices.Sort(got)
	got = slices.Compact(got)
	if !slices.Equal(got, unitDownTables) {
		t.Fatalf("PREMISE: downTables found %v in 00127's Down, want %v", got, unitDownTables)
	}
	lockForDowns(t, ctx, tx, unitDownTables)
	aiExec(t, ctx, tx, unitSetAsideSQL)

	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		w := unitNewWorld(t, ctx, sp)
		if err := unitApp(t, ctx, sp, w.tenant, w.owner, unitPanelInsert, w.tenant, w.employee, w.venue, nil, "2026-12-07", w.owner); err != nil {
			t.Fatalf("PREMISE: %v", err)
		}
		err := holdingNestedRun(t, ctx, sp, down)
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != sqlstatePrerequisiteState || !strings.Contains(pg.Message, "migration 00127 Down") {
			t.Fatalf("the Down over a panel row answered %v, want 55000 naming 00127", err)
		}
		if opInt(t, ctx, sp, `SELECT count(*) FROM pg_class WHERE oid = to_regclass('public.employee_unit_assignments')`) != 1 {
			t.Error("the refused Down dropped the table")
		}
	})

	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		opRunSection(t, ctx, sp, down, "00127 Down")
		if opInt(t, ctx, sp, `SELECT count(*) FROM pg_class WHERE relname = 'employee_unit_assignments'`) != 0 ||
			opInt(t, ctx, sp, `SELECT count(*) FROM pg_proc WHERE proname = 'employee_unit_assignments_name_the_actor'`) != 0 {
			t.Fatal("after 00127's Down the table or its function is still there")
		}
		if extra := strongTableLocksOutside(t, ctx, sp, unitDownTables); len(extra) > 0 {
			t.Errorf("the Down took a strong lock on %v, outside the tables it names", extra)
		}

		// The runner guard: as tappa_app, the Up refuses before it creates anything.
		err := opAs(t, ctx, sp, "tappa_app", func(app pgx.Tx) error {
			_, err := app.Conn().PgConn().Exec(ctx, up).ReadAll()
			return err
		})
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != sqlstateInsufficientPrivi || !strings.Contains(pg.Message, "migration 00127 (M17-08): the running role") {
			t.Fatalf("the Up as tappa_app answered %v, want 42501 naming 00127's runner guard", err)
		}

		malta := aiTenant(t, ctx, sp)
		york := aiTenant(t, ctx, sp)
		aiExec(t, ctx, sp, `UPDATE tenants SET timezone = 'America/New_York' WHERE id = $1`, york)
		mVenue, mVenue2, mDept, yVenue := uuid.New(), uuid.New(), uuid.New(), uuid.New()
		aiExec(t, ctx, sp, `INSERT INTO locations (id, tenant_id, name) VALUES ($1, $2, 'M17-08 Malta'), ($3, $2, 'M17-08 Malta Two'), ($4, $5, 'M17-08 York')`,
			mVenue, malta, mVenue2, yVenue, york)
		aiExec(t, ctx, sp, `INSERT INTO departments (id, tenant_id, location_id, name) VALUES ($1, $2, $3, 'M17-08 Bakery')`, mDept, malta, mVenue2)
		at := func(s string) time.Time {
			v, err := time.Parse(time.RFC3339, s)
			if err != nil {
				t.Fatal(err)
			}
			return v
		}
		fx := []unitFixture{
			{id: uuid.New(), tenant: malta, loc: &mVenue, status: "active", created: at("2026-06-14T22:30:00Z"), zone: "Europe/Malta", monday: "2026-06-15"},
			{id: uuid.New(), tenant: malta, loc: &mVenue2, dep: &mDept, status: "invited", created: at("2026-12-02T10:00:00Z"), zone: "Europe/Malta", monday: "2026-11-30"},
			{id: uuid.New(), tenant: malta, loc: &mVenue, status: "deactivated", created: at("2026-12-06T23:30:00Z"), zone: "Europe/Malta", monday: "2026-12-07"},
			{id: uuid.New(), tenant: malta, status: "active", ref: "m1708-" + uuid.NewString()[:8], created: at("2026-12-02T10:00:00Z"), zone: "Europe/Malta"},
			{id: uuid.New(), tenant: york, loc: &yVenue, status: "active", created: at("2026-06-15T02:30:00Z"), zone: "America/New_York", monday: "2026-06-08"},
		}
		for _, f := range fx {
			var ref any
			if f.ref != "" {
				ref = f.ref
			}
			aiExec(t, ctx, sp, `INSERT INTO employees (id, tenant_id, location_id, department_id, full_name, status, external_ref, invited_at,
			                                           activated_at, deactivated_at, created_at)
			                    VALUES ($1, $2, $3, $4, 'M17-08 Walk', $5, $6, $7,
			                            CASE WHEN $5 <> 'invited' THEN $7::timestamptz END, CASE WHEN $5 = 'deactivated' THEN $7::timestamptz END, $7)`,
				f.id, f.tenant, f.loc, f.dep, f.status, ref, f.created)
			// The test's own arithmetic agrees with the card's helper (M17-09) before the SQL is asked.
			if f.monday != "" {
				loc, err := time.LoadLocation(f.zone)
				if err != nil {
					t.Fatal(err)
				}
				if got := workweek.WeekAt(f.created, loc).Monday().String(); got != f.monday {
					t.Fatalf("PREMISE: workweek.WeekAt(%s, %s) = %s, the fixture expects %s", f.created.Format(time.RFC3339), f.zone, got, f.monday)
				}
			}
		}

		opRunSection(t, ctx, sp, up, "00127 Up again")
		for _, f := range fx {
			rows, err := sp.Query(ctx, `SELECT location_id, department_id, effective_from::text, source, created_by
			                              FROM employee_unit_assignments WHERE tenant_id = $1 AND employee_id = $2`, f.tenant, f.id)
			if err != nil {
				t.Fatal(err)
			}
			type row struct {
				loc       uuid.UUID
				dep, by   *uuid.UUID
				from, src string
			}
			got, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (row, error) {
				var x row
				err := r.Scan(&x.loc, &x.dep, &x.from, &x.src, &x.by)
				return x, err
			})
			if err != nil {
				t.Fatal(err)
			}
			if f.monday == "" {
				if len(got) != 0 {
					t.Errorf("the employee with no home venue got %d rows, want none (unit-less)", len(got))
				}
				continue
			}
			if len(got) != 1 {
				t.Fatalf("%s (%s, created %s): %d rows, want exactly one starting row", f.status, f.zone, f.created.Format(time.RFC3339), len(got))
			}
			r := got[0]
			if r.loc != *f.loc || !uuidPtrEqual(r.dep, f.dep) || r.from != f.monday || r.src != "backfill" || r.by != nil {
				t.Errorf("%s (%s, created %s): row (%s, %v, %s, %s, writer %v), want (%s, %v, %s, backfill, no writer)",
					f.status, f.zone, f.created.Format(time.RFC3339), r.loc, r.dep, r.from, r.src, r.by, *f.loc, f.dep, f.monday)
			}
		}
		if n := opInt(t, ctx, sp, `SELECT count(*) FROM employees WHERE tenant_id = ANY ($1) AND location_id IS NULL`, []uuid.UUID{malta, york}); n != 1 {
			t.Errorf("%d fixture employees without a unit, want 1 (the API-managed one)", n)
		}
		if n := opInt(t, ctx, sp, unitCoverageSQL); n != 0 {
			t.Errorf("the coverage query found %d employees with a home venue and no unit row after the Up, want 0", n)
		}
	})
}

// TestUnitAssignments00127_TheUpRefusesWhatItCannotStandBeside (audit round 1): every refusal of 00127's Up
// is its own 55000 with its own sentence, and changes nothing (each run is rolled back):
//   - the table already there (the Up at HEAD);
//   - a standing actor marker -- a role default of the actor, the same in upper case, a database default of
//     its source (00126's rule: a standing marker would be read as every transaction's);
//   - a reach the table must not have -- tappa_app's UPDATE (effective_from), handed to it right after the
//     Up's own GRANT by an event trigger, and a product role's SELECT through the schema's default ACL;
//   - a gap after the backfill -- an event trigger arms a BEFORE INSERT trigger on the new table that drops
//     one employee's starting row, and the coverage block finds that employee;
//
// and the CONTROL: with none of them, the same Up runs.
func TestUnitAssignments00127_TheUpRefusesWhatItCannotStandBeside(t *testing.T) {
	ctx, tx := opTx(t)
	up, down := opMigrationSections(t, unitFile)
	lockForDowns(t, ctx, tx, unitDownTables)
	want := func(t *testing.T, err error, sentence, what string) {
		t.Helper()
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != sqlstatePrerequisiteState || !strings.Contains(pg.Message, sentence) {
			t.Fatalf("the Up beside %s = %v, want 55000 with %q", what, err, sentence)
		}
	}
	t.Run("the table is already there", func(t *testing.T) {
		want(t, holdingNestedRun(t, ctx, tx, up), "and one of them is already there", "the table at HEAD")
	})

	aiExec(t, ctx, tx, unitSetAsideSQL)
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		opRunSection(t, ctx, sp, down, "00127 Down")
		w := unitNewWorld(t, ctx, sp)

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

		t.Run("tappa_app UPDATE on effective_from", func(t *testing.T) {
			aiSavepoint(t, ctx, sp, func(sp2 pgx.Tx) {
				aiExec(t, ctx, sp2, `CREATE FUNCTION public.zz_unit_widen() RETURNS event_trigger LANGUAGE plpgsql AS $f$
				    BEGIN
				        IF to_regclass('public.employee_unit_assignments') IS NOT NULL
				           AND current_setting('zz_unit.widened', true) IS DISTINCT FROM 'yes' THEN
				            PERFORM set_config('zz_unit.widened', 'yes', true);
				            EXECUTE 'GRANT UPDATE (effective_from) ON public.employee_unit_assignments TO tappa_app';
				        END IF;
				    END $f$`)
				aiExec(t, ctx, sp2, `CREATE EVENT TRIGGER zz_unit_widen ON ddl_command_end WHEN TAG IN ('GRANT') EXECUTE FUNCTION public.zz_unit_widen()`)
				want(t, holdingNestedRun(t, ctx, sp2, up), "tappa_app must not update, delete, truncate, trigger or reference employee_unit_assignments", "tappa_app's UPDATE")
			})
		})
		t.Run("a product role through the default ACL", func(t *testing.T) {
			aiSavepoint(t, ctx, sp, func(sp2 pgx.Tx) {
				aiExec(t, ctx, sp2, `ALTER DEFAULT PRIVILEGES FOR ROLE tappa_owner IN SCHEMA public GRANT SELECT ON TABLES TO tappa_resolver`)
				want(t, holdingNestedRun(t, ctx, sp2, up), "tappa_app must not update, delete, truncate, trigger or reference employee_unit_assignments", "tappa_resolver's SELECT")
			})
		})
		t.Run("a gap after the backfill", func(t *testing.T) {
			aiSavepoint(t, ctx, sp, func(sp2 pgx.Tx) {
				aiExec(t, ctx, sp2, fmt.Sprintf(`CREATE FUNCTION public.zz_unit_gap_skip() RETURNS trigger LANGUAGE plpgsql AS $f$
				    BEGIN IF NEW.employee_id = %s::uuid THEN RETURN NULL; END IF; RETURN NEW; END $f$`, pgQuote(w.employee.String())))
				aiExec(t, ctx, sp2, `CREATE FUNCTION public.zz_unit_gap_arm() RETURNS event_trigger LANGUAGE plpgsql AS $f$
				    BEGIN
				        IF EXISTS (SELECT 1 FROM pg_event_trigger_ddl_commands()
				                    WHERE object_identity = 'public.employee_unit_assignments') THEN
				            EXECUTE 'CREATE TRIGGER zz_unit_gap BEFORE INSERT ON public.employee_unit_assignments
				                     FOR EACH ROW EXECUTE FUNCTION public.zz_unit_gap_skip()';
				        END IF;
				    END $f$`)
				aiExec(t, ctx, sp2, `CREATE EVENT TRIGGER zz_unit_gap ON ddl_command_end WHEN TAG IN ('CREATE TABLE') EXECUTE FUNCTION public.zz_unit_gap_arm()`)
				want(t, holdingNestedRun(t, ctx, sp2, up), "1 employee(s) with a home venue have no unit assignment after the backfill", "a dropped starting row")
			})
		})
		t.Run("CONTROL: none of them", func(t *testing.T) {
			if err := holdingNestedRun(t, ctx, sp, up); err != nil {
				t.Fatalf("the Up with nothing in its way: %v", err)
			}
		})
	})
}

// uuidPtrEqual reports whether two optional ids are the same (both absent, or equal).
func uuidPtrEqual(a, b *uuid.UUID) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// pgQuote is a SQL string literal of s (test fixtures only: the values are uuids this file made).
func pgQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
