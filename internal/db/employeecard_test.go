package db

// employeecard_test.go -- migrations 00123-00125 (M17-05, ADR 0052 K6, Ç6; Q78 -> (a)): the employee
// card's tables (three dictionaries, the personal details, the dated pay type and btree_gist's EXCLUDE),
// its employment columns on employees and their validation. Everything runs in opTx's transaction,
// rolled back; the product's statements run as tappa_app in the tenant's context.

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/test/dbenv"
)

const (
	cardTablesFile   = "00123_add_the_employee_card_tables.sql"
	cardColumnsFile  = "00124_add_the_employee_card_columns.sql"
	cardValidateFile = "00125_validate_the_employee_card_columns.sql"

	// employeeCardTablesMigration and employeeCardColumnsMigration are 00123's and 00124's numbers: their
	// Downs refuse over a row / a filled value, and the card's domain tests commit both -- the walks set
	// them aside first (aiLaterMigrations).
	employeeCardTablesMigration  = 123
	employeeCardColumnsMigration = 124

	sqlstateExclusionViolation = "23P01"
)

// employeeCardColumnsSetAsideSQL lifts 00124's Down refusal inside a walk's transaction: every filled card
// field back to what the row was born with. The employees triggers are set aside for the one statement
// (M17-49's self-card belts will refuse an unmarked write there); the rollback brings the values back.
const employeeCardColumnsSetAsideSQL = `SET LOCAL session_replication_role = replica;
UPDATE public.employees SET hire_date = NULL, termination_date = NULL, employment_type = NULL, registration_status = NULL,
       position_id = NULL, company_label_id = NULL, fixed_hours = 0, standard_hours_per_day = 8, default_pay_type = 'hourly'
 WHERE hire_date IS NOT NULL OR termination_date IS NOT NULL OR employment_type IS NOT NULL OR registration_status IS NOT NULL
    OR position_id IS NOT NULL OR company_label_id IS NOT NULL OR fixed_hours <> 0 OR standard_hours_per_day <> 8
    OR default_pay_type <> 'hourly';
SET LOCAL session_replication_role = origin;`

// cardPaySourceSQL names a system source for the test's transaction (M17-49): employee_pay_periods' belt (00132)
// refuses a period written with neither an actor nor a source -- for EVERY writer, the owner included. These
// tests are about the table's own rules, not the belt, so they write as a migration would (the belt's own
// tests: managerlink_test.go). Transaction-local: it ends with the test's transaction.
const cardPaySourceSQL = `SELECT set_config('tappa.admin_actor_source', 'migration', true)`

// employeeCardTablesSetAsideSQL lifts 00123's Down refusal: every row of the five tables (none is
// append-only, no trigger guards a delete; 00124's Down -- the employees keys -- ran before it).
const employeeCardTablesSetAsideSQL = `DELETE FROM public.employee_pay_periods;
DELETE FROM public.employee_personal_details;
DELETE FROM public.employment_type_labels;
DELETE FROM public.company_labels;
DELETE FROM public.positions;`

// cardTables are the five tables 00123 creates.
var cardTables = []string{"positions", "company_labels", "employment_type_labels", "employee_personal_details", "employee_pay_periods"}

// cardDownTables are what 00123's, 00124's and 00125's Downs LOCK (and 00126's, so a walk from HEAD can
// take it away first): one lockForDowns before anything is read.
var cardDownTables = []string{"admin_user_scopes", "admin_users", "company_labels", "employee_pay_periods", "employee_personal_details",
	"employees", "employment_type_labels", "locations", "positions", "tenants"} // locations: 00179's Down (mlWithoutTheBelt)

// cardWorld is one business with a venue and an employee.
type cardWorld struct {
	tenant, venue, employee uuid.UUID
}

func cardNewWorld(t *testing.T, ctx context.Context, tx pgx.Tx) cardWorld {
	t.Helper()
	w := cardWorld{tenant: aiTenant(t, ctx, tx), venue: uuid.New(), employee: uuid.New()}
	aiExec(t, ctx, tx, `INSERT INTO locations (id, tenant_id, name) VALUES ($1, $2, 'M17-05 Venue')`, w.venue, w.tenant)
	aiExec(t, ctx, tx, `INSERT INTO employees (id, tenant_id, location_id, full_name, status, invited_at)
	                    VALUES ($1, $2, $3, 'M17-05 Person', 'active', now())`, w.employee, w.tenant, w.venue)
	return w
}

// cardApp runs one statement as tappa_app in tenant's context, inside a savepoint (a refusal does not
// abort the test's transaction).
func cardApp(t *testing.T, ctx context.Context, tx pgx.Tx, tenant uuid.UUID, sql string, args ...any) error {
	t.Helper()
	return aiApp(t, ctx, tx, tenant, func(app pgx.Tx) error {
		_, err := app.Exec(ctx, sql, args...)
		return err
	})
}

// cardWantConstraint fails unless err is code raised by constraint.
func cardWantConstraint(t *testing.T, err error, code, constraint, what string) {
	t.Helper()
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != code || pg.ConstraintName != constraint {
		t.Fatalf("%s: %v, want %s on %s", what, err, code, constraint)
	}
}

// ------------------------------------------------------------- the schema --

// TestEmployeeCard00123_TheFiveAndTheReach: each of the five tables is born with CLAUDE.md §6's five
// (tenant_id NOT NULL, ENABLE + FORCE, one USING + WITH CHECK policy on the NULLIF expression, an index
// led by tenant_id, tappa_app's narrow grant); tappa_app's verbs and columns are exactly the card's (no id
// or created_at written, a period's start and employee never updated, no DELETE on the personal details,
// the pay periods or the employment labels); PUBLIC and every other product role reach none of them; the
// pay periods carry the EXCLUDE constraint over (tenant, employee, daterange) and btree_gist is installed.
func TestEmployeeCard00123_TheFiveAndTheReach(t *testing.T) {
	ctx, tx := opTx(t)
	for _, tb := range cardTables {
		var enabled, forced bool
		if err := tx.QueryRow(ctx, `SELECT relrowsecurity, relforcerowsecurity FROM pg_class WHERE oid = ('public.' || $1)::regclass`, tb).Scan(&enabled, &forced); err != nil {
			t.Fatal(err)
		}
		if !enabled || !forced {
			t.Errorf("%s: ENABLE=%v FORCE=%v, want both", tb, enabled, forced)
		}
		var using, check string
		if err := tx.QueryRow(ctx, `SELECT pg_get_expr(polqual, polrelid), pg_get_expr(polwithcheck, polrelid) FROM pg_policy
		                             WHERE polrelid = ('public.' || $1)::regclass`, tb).Scan(&using, &check); err != nil {
			t.Fatalf("%s: the one policy: %v", tb, err)
		}
		for _, e := range []string{using, check} {
			if !strings.Contains(e, "NULLIF(current_setting('app.tenant_id'::text, true), ''::text)") || !strings.HasPrefix(e, "(tenant_id = ") {
				t.Errorf("%s: the policy reads %q, want tenant_id against the NULLIF context (ADR 0002)", tb, e)
			}
		}
		if opInt(t, ctx, tx, `SELECT count(*) FROM pg_attribute WHERE attrelid = ('public.' || $1)::regclass AND attname = 'tenant_id' AND attnotnull`, tb) != 1 {
			t.Errorf("%s: tenant_id is not NOT NULL", tb)
		}
		if opInt(t, ctx, tx, `SELECT count(*) FROM pg_index i JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = i.indkey[0]
		                       WHERE i.indrelid = ('public.' || $1)::regclass AND a.attname = 'tenant_id' AND i.indexrelid IN
		                             (SELECT oid FROM pg_class WHERE relam = (SELECT oid FROM pg_am WHERE amname = 'btree'))`, tb) < 1 {
			t.Errorf("%s: no btree index leads with tenant_id", tb)
		}
	}

	for _, c := range []struct{ table, priv, want string }{
		{"positions", "SELECT", "id,tenant_id,name,is_active,created_at"},
		{"positions", "INSERT", "tenant_id,name,is_active"},
		{"positions", "UPDATE", "name,is_active"},
		{"company_labels", "SELECT", "id,tenant_id,code,name,is_active,created_at"},
		{"company_labels", "INSERT", "tenant_id,code,name,is_active"},
		{"company_labels", "UPDATE", "code,name,is_active"},
		{"employment_type_labels", "SELECT", "tenant_id,employment_type,label"},
		{"employment_type_labels", "INSERT", "tenant_id,employment_type,label"},
		{"employment_type_labels", "UPDATE", "label"},
		{"employee_personal_details", "SELECT", "employee_id,tenant_id,nickname,gender,birth_date,nationality,id_card_number,passport_number,address,phone_primary,phone_secondary,greeting_language,greetings_enabled"},
		{"employee_personal_details", "INSERT", "employee_id,tenant_id,nickname,gender,birth_date,nationality,id_card_number,passport_number,address,phone_primary,phone_secondary,greeting_language,greetings_enabled"},
		{"employee_personal_details", "UPDATE", "nickname,gender,birth_date,nationality,id_card_number,passport_number,address,phone_primary,phone_secondary,greeting_language,greetings_enabled"},
		{"employee_pay_periods", "SELECT", "id,tenant_id,employee_id,pay_type,start_date,end_date,created_at"},
		{"employee_pay_periods", "INSERT", "tenant_id,employee_id,pay_type,start_date,end_date"},
		{"employee_pay_periods", "UPDATE", "pay_type,end_date"},
	} {
		if got := opColumns(t, ctx, tx, "tappa_app", c.table, c.priv); got != c.want {
			t.Errorf("tappa_app %s on %s = %q, want %q", c.priv, c.table, got, c.want)
		}
	}
	for tb, del := range map[string]int64{"positions": 1, "company_labels": 1, "employment_type_labels": 0,
		"employee_personal_details": 0, "employee_pay_periods": 0} {
		if got := opInt(t, ctx, tx, `SELECT has_table_privilege('tappa_app', ('public.' || $1)::regclass, 'DELETE')::int`, tb); got != del {
			t.Errorf("tappa_app DELETE on %s = %d, want %d", tb, got, del)
		}
		if got := opInt(t, ctx, tx, `SELECT (has_table_privilege('tappa_app', ('public.' || $1)::regclass, 'TRUNCATE')
		                                     OR has_table_privilege('tappa_app', ('public.' || $1)::regclass, 'TRIGGER')
		                                     OR has_table_privilege('tappa_app', ('public.' || $1)::regclass, 'REFERENCES'))::int`, tb); got != 0 {
			t.Errorf("tappa_app holds TRUNCATE, TRIGGER or REFERENCES on %s", tb)
		}
	}
	for _, role := range []string{"public", "tappa_identitydefiner", "tappa_resolver", "tappa_opdefiner", "tappa_operator", "tappa_holdingdefiner", "tappa_feedwriter"} {
		for _, tb := range cardTables {
			if n := opInt(t, ctx, tx, `SELECT (has_any_column_privilege($1, ('public.' || $2)::regclass, 'SELECT')
			                                  OR has_any_column_privilege($1, ('public.' || $2)::regclass, 'INSERT')
			                                  OR has_any_column_privilege($1, ('public.' || $2)::regclass, 'UPDATE')
			                                  OR has_table_privilege($1, ('public.' || $2)::regclass, 'DELETE'))::int`, role, tb); n != 0 {
				t.Errorf("%s reaches %s", role, tb)
			}
		}
	}
	var def string
	if err := tx.QueryRow(ctx, `SELECT pg_get_constraintdef(oid) FROM pg_constraint WHERE conname = 'employee_pay_periods_no_overlap'`).Scan(&def); err != nil {
		t.Fatalf("the non-overlap constraint: %v", err)
	}
	if def != "EXCLUDE USING gist (tenant_id WITH =, employee_id WITH =, daterange(start_date, end_date, '[]'::text) WITH &&)" {
		t.Errorf("employee_pay_periods_no_overlap is %q", def)
	}
	if opInt(t, ctx, tx, `SELECT count(*) FROM pg_extension WHERE extname = 'btree_gist' AND extnamespace = 'public'::regnamespace`) != 1 {
		t.Error("btree_gist is not installed in public")
	}
}

// TestRLS_EmployeeCardTables_TenantIsolation is the isolation test (CLAUDE.md §8), UNFILTERED: A's
// connection counts its own row in each of the five tables and none of B's (the positive control is A's
// own row); a connection with no tenant context counts none; an insert naming B's tenant from A's context
// is refused by the policy's WITH CHECK.
func TestRLS_EmployeeCardTables_TenantIsolation(t *testing.T) {
	ctx, tx := opTx(t)
	aiExec(t, ctx, tx, cardPaySourceSQL)
	a, b := cardNewWorld(t, ctx, tx), cardNewWorld(t, ctx, tx)
	for _, w := range []cardWorld{a, b} {
		aiExec(t, ctx, tx, `INSERT INTO positions (tenant_id, name) VALUES ($1, 'Cook')`, w.tenant)
		aiExec(t, ctx, tx, `INSERT INTO company_labels (tenant_id, code, name) VALUES ($1, 'KF', 'Kebab Factory Ltd')`, w.tenant)
		aiExec(t, ctx, tx, `INSERT INTO employment_type_labels (tenant_id, employment_type, label) VALUES ($1, 'probation', 'Trial')`, w.tenant)
		aiExec(t, ctx, tx, `INSERT INTO employee_personal_details (employee_id, tenant_id, nickname) VALUES ($1, $2, 'Nick')`, w.employee, w.tenant)
		aiExec(t, ctx, tx, `INSERT INTO employee_pay_periods (tenant_id, employee_id, pay_type, start_date) VALUES ($1, $2, 'hourly', '2026-01-01')`, w.tenant, w.employee)
	}
	for _, tb := range cardTables {
		var seen int64
		if err := aiApp(t, ctx, tx, a.tenant, func(app pgx.Tx) error {
			return app.QueryRow(ctx, `SELECT count(*) FROM `+tb).Scan(&seen)
		}); err != nil {
			t.Fatal(err)
		}
		if seen != 1 {
			t.Errorf("%s: A's connection sees %d rows with no filter, want 1 (its own)", tb, seen)
		}
		if err := aiApp(t, ctx, tx, uuid.Nil, func(app pgx.Tx) error {
			return app.QueryRow(ctx, `SELECT count(*) FROM `+tb).Scan(&seen)
		}); err != nil {
			t.Fatal(err)
		}
		if seen != 0 {
			t.Errorf("%s: a connection with no tenant context sees %d rows, want 0", tb, seen)
		}
	}
	for _, c := range []struct{ what, sql string }{
		{"a position", `INSERT INTO positions (tenant_id, name) VALUES ($1, 'Waiter')`},
		{"a company label", `INSERT INTO company_labels (tenant_id, code, name) VALUES ($1, 'XX', 'Other')`},
		{"an employment label", `INSERT INTO employment_type_labels (tenant_id, employment_type, label) VALUES ($1, 'full_time', 'Full')`},
	} {
		opWant(t, cardApp(t, ctx, tx, a.tenant, c.sql, b.tenant), sqlstateInsufficientPrivi, "A's context inserting "+c.what+" of B")
	}
	opWant(t, cardApp(t, ctx, tx, a.tenant, `INSERT INTO employee_pay_periods (tenant_id, employee_id, pay_type, start_date)
	                                         VALUES ($1, $2, 'daily', '2027-01-01')`, b.tenant, b.employee),
		sqlstateInsufficientPrivi, "A's context inserting a pay period of B")
}

// TestEmployeeCard00124_TheCrossRuleAndTheChecks: the cross rule in the database -- a person on probation
// with a registration status is refused (23514, employees_probation_has_no_registration), as tappa_app --
// with its positive controls (probation and no status; full time and registered; part time and
// unregistered); the other CHECKs refuse an unknown type, status or pay type, negative fixed hours and a
// standard day outside (0, 24]; a key to another business's position is refused. Rows born before 00124
// read NULL and the DEFAULTs.
func TestEmployeeCard00124_TheCrossRuleAndTheChecks(t *testing.T) {
	ctx, tx := opTx(t)
	w := cardNewWorld(t, ctx, tx)
	var fixed, std, pay string
	if err := tx.QueryRow(ctx, `SELECT fixed_hours::text, standard_hours_per_day::text, default_pay_type FROM employees WHERE id = $1`, w.employee).Scan(&fixed, &std, &pay); err != nil {
		t.Fatal(err)
	}
	if fixed != "0.00" || std != "8.00" || pay != "hourly" {
		t.Errorf("a new employee's card defaults are %s / %s / %s, want 0.00 / 8.00 / hourly", fixed, std, pay)
	}
	set := func(cols string, args ...any) error {
		return cardApp(t, ctx, tx, w.tenant, `UPDATE employees SET `+cols+` WHERE tenant_id = $1 AND id = $2`, append([]any{w.tenant, w.employee}, args...)...)
	}
	cardWantConstraint(t, set(`employment_type = 'probation', registration_status = 'registered'`),
		sqlstateCheckViolation, "employees_probation_has_no_registration", "probation and registered")
	cardWantConstraint(t, set(`employment_type = 'probation', registration_status = 'unregistered'`),
		sqlstateCheckViolation, "employees_probation_has_no_registration", "probation and unregistered")
	for _, ok := range []string{
		`employment_type = 'probation', registration_status = NULL`,
		`employment_type = 'full_time', registration_status = 'registered'`,
		`employment_type = 'part_time', registration_status = 'unregistered'`,
		`employment_type = NULL, registration_status = 'registered'`,
	} {
		if err := set(ok); err != nil {
			t.Errorf("CONTROL %s: %v", ok, err)
		}
	}
	for _, c := range []struct{ cols, constraint string }{
		{`employment_type = 'casual'`, "employees_employment_type_known"},
		{`registration_status = 'pending'`, "employees_registration_status_known"},
		{`default_pay_type = 'weekly'`, "employees_default_pay_type_known"},
		{`fixed_hours = -1`, "employees_fixed_hours_not_negative"},
		{`standard_hours_per_day = 0`, "employees_standard_hours_per_day_sane"},
		{`standard_hours_per_day = 24.5`, "employees_standard_hours_per_day_sane"},
	} {
		cardWantConstraint(t, set(c.cols), sqlstateCheckViolation, c.constraint, c.cols)
	}
	other := cardNewWorld(t, ctx, tx)
	var theirs uuid.UUID
	if err := tx.QueryRow(ctx, `INSERT INTO positions (tenant_id, name) VALUES ($1, 'Theirs') RETURNING id`, other.tenant).Scan(&theirs); err != nil {
		t.Fatal(err)
	}
	cardWantConstraint(t, set(`position_id = $3`, theirs), sqlstateForeignKeyViolation, "employees_position_fk", "another business's position")
}

// TestEmployeeCard00124_ADictionaryRowInUseIsNotDeleted: a position and a company label a card names are
// refused at DELETE (23503, ON DELETE RESTRICT), as tappa_app; the unused ones go (the positive control).
func TestEmployeeCard00124_ADictionaryRowInUseIsNotDeleted(t *testing.T) {
	ctx, tx := opTx(t)
	w := cardNewWorld(t, ctx, tx)
	var used, unused, label, spare uuid.UUID
	for _, p := range []struct {
		dst *uuid.UUID
		sql string
	}{
		{&used, `INSERT INTO positions (tenant_id, name) VALUES ($1, 'Cook') RETURNING id`},
		{&unused, `INSERT INTO positions (tenant_id, name) VALUES ($1, 'Runner') RETURNING id`},
		{&label, `INSERT INTO company_labels (tenant_id, code, name) VALUES ($1, 'KF', 'KF Ltd') RETURNING id`},
		{&spare, `INSERT INTO company_labels (tenant_id, code, name) VALUES ($1, 'KM', 'KM Ltd') RETURNING id`},
	} {
		if err := tx.QueryRow(ctx, p.sql, w.tenant).Scan(p.dst); err != nil {
			t.Fatal(err)
		}
	}
	aiExec(t, ctx, tx, `UPDATE employees SET position_id = $2, company_label_id = $3 WHERE id = $1`, w.employee, used, label)
	cardWantConstraint(t, cardApp(t, ctx, tx, w.tenant, `DELETE FROM positions WHERE tenant_id = $1 AND id = $2`, w.tenant, used),
		sqlstateForeignKeyViolation, "employees_position_fk", "a position in use")
	cardWantConstraint(t, cardApp(t, ctx, tx, w.tenant, `DELETE FROM company_labels WHERE tenant_id = $1 AND id = $2`, w.tenant, label),
		sqlstateForeignKeyViolation, "employees_company_label_fk", "a company label in use")
	if err := cardApp(t, ctx, tx, w.tenant, `DELETE FROM positions WHERE tenant_id = $1 AND id = $2`, w.tenant, unused); err != nil {
		t.Errorf("CONTROL: an unused position: %v", err)
	}
	if err := cardApp(t, ctx, tx, w.tenant, `DELETE FROM company_labels WHERE tenant_id = $1 AND id = $2`, w.tenant, spare); err != nil {
		t.Errorf("CONTROL: an unused company label: %v", err)
	}
	cardWantConstraint(t, cardApp(t, ctx, tx, w.tenant, `INSERT INTO positions (tenant_id, name) VALUES ($1, 'COOK')`, w.tenant),
		sqlstateUniqueViolation, "positions_tenant_name_key", "the same position name in another case")
}

// TestEmployeeCard00123_PayPeriodsNeverShareADay: the EXCLUDE constraint refuses a period that shares a
// day with another of the same person (23P01, by name) -- an open one, a closed one, one starting on the
// other's last day; a period starting the day after another ends is adjacent, not an overlap (the
// positive control); the same days for another person, or another business, are free; an end before its
// start is refused by the CHECK before anything else.
func TestEmployeeCard00123_PayPeriodsNeverShareADay(t *testing.T) {
	ctx, tx := opTx(t)
	aiExec(t, ctx, tx, cardPaySourceSQL)
	w, other := cardNewWorld(t, ctx, tx), cardNewWorld(t, ctx, tx)
	second := uuid.New()
	aiExec(t, ctx, tx, `INSERT INTO employees (id, tenant_id, location_id, full_name, status, invited_at)
	                    VALUES ($1, $2, $3, 'M17-05 Second', 'active', now())`, second, w.tenant, w.venue)
	insert := func(tenant, employee uuid.UUID, start string, end any) error {
		return cardApp(t, ctx, tx, tenant, `INSERT INTO employee_pay_periods (tenant_id, employee_id, pay_type, start_date, end_date)
		                                  VALUES ($1, $2, 'hourly', $3::date, $4::date)`, tenant, employee, start, end)
	}
	if err := insert(w.tenant, w.employee, "2026-01-01", "2026-01-31"); err != nil {
		t.Fatal(err)
	}
	if err := insert(w.tenant, w.employee, "2026-02-01", nil); err != nil {
		t.Fatalf("CONTROL: the day after the end (adjacent): %v", err)
	}
	for _, c := range []struct {
		start string
		end   any
	}{
		{"2026-01-31", "2026-01-31"}, // the first period's last day
		{"2025-12-01", "2026-01-01"}, // the first period's first day
		{"2026-03-01", "2026-03-31"}, // inside the open second period
		{"2025-01-01", nil},          // an open period under both
	} {
		cardWantConstraint(t, insert(w.tenant, w.employee, c.start, c.end), sqlstateExclusionViolation,
			"employee_pay_periods_no_overlap", "a period from "+c.start)
	}
	if err := insert(w.tenant, second, "2026-01-01", nil); err != nil {
		t.Errorf("CONTROL: the same days for another person: %v", err)
	}
	if err := insert(other.tenant, other.employee, "2026-01-01", nil); err != nil {
		t.Errorf("CONTROL: the same days in another business: %v", err)
	}
	cardWantConstraint(t, insert(w.tenant, second, "2030-05-02", "2030-05-01"), sqlstateCheckViolation,
		"employee_pay_periods_end_after_start", "an end before its start")
	// Widening a closed period over the open one is refused too (tappa_app may UPDATE end_date).
	cardWantConstraint(t, cardApp(t, ctx, tx, w.tenant, `UPDATE employee_pay_periods SET end_date = '2026-02-15'
	                                                 WHERE tenant_id = $1 AND employee_id = $2 AND start_date = '2026-01-01'`, w.tenant, w.employee),
		sqlstateExclusionViolation, "employee_pay_periods_no_overlap", "an end moved over the next period")
}

// TestEmployeeCard00123_TwoConcurrentOverlappingPeriodsCannotBothCommit: the guarantee holds across
// transactions and in REPEATABLE READ (the isolation the shared test database uses; the product's is
// READ COMMITTED): two tappa_app transactions insert overlapping periods for one person at once; the second
// waits on the first and, when it commits, is refused with 23P01 -- exactly one period is stored. (A
// trigger with an advisory lock lets both commit under REPEATABLE READ -- measured in M17-05 phase 1; the
// constraint is why Q78 chose it.) The fixtures are committed and the periods removed after.
func TestEmployeeCard00123_TwoConcurrentOverlappingPeriodsCannotBothCommit(t *testing.T) {
	appDSN, ownerDSN := os.Getenv("DATABASE_URL"), os.Getenv("DATABASE_MIGRATE_URL")
	if appDSN == "" || ownerDSN == "" {
		dbenv.Skip(t, "DATABASE_URL / DATABASE_MIGRATE_URL not set; skipping (real Postgres required -- CLAUDE.md §8)")
	}
	ctx := context.Background()
	owner, err := pgx.Connect(ctx, ownerDSN)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = owner.Close(context.Background()) }) // LIFO: after the delete below
	tenant, venue, employee := uuid.New(), uuid.New(), uuid.New()
	for _, s := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO tenants (id, name, vat_number, business_type, structure) VALUES ($1, 'M17-05 race', $2, 'restaurant', 'single')`, []any{tenant, "VAT-M1705R-" + tenant.String()}},
		{`INSERT INTO locations (id, tenant_id, name) VALUES ($1, $2, 'M17-05 Race Venue')`, []any{venue, tenant}},
		{`INSERT INTO employees (id, tenant_id, location_id, full_name, status, invited_at) VALUES ($1, $2, $3, 'M17-05 Race', 'active', now())`, []any{employee, tenant, venue}},
	} {
		if _, err := owner.Exec(ctx, s.sql, s.args...); err != nil {
			t.Fatalf("%s: %v", s.sql, err)
		}
	}
	t.Cleanup(func() {
		if _, err := owner.Exec(context.Background(), `DELETE FROM employee_pay_periods WHERE tenant_id = $1`, tenant); err != nil {
			t.Errorf("cleanup: %v", err)
		}
	})
	begin := func() pgx.Tx {
		c, err := pgx.Connect(ctx, appDSN)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close(context.Background()) })
		tx, err := c.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true)`, tenant.String()); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, cardPaySourceSQL); err != nil {
			t.Fatal(err)
		}
		return tx
	}
	insert := `INSERT INTO employee_pay_periods (tenant_id, employee_id, pay_type, start_date) VALUES ($1, $2, $3, $4::date)`
	first, second := begin(), begin()
	if _, err := first.Exec(ctx, insert, tenant, employee, "hourly", "2026-01-01"); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var secondErr error
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, secondErr = second.Exec(ctx, insert, tenant, employee, "monthly", "2026-06-01")
	}()
	// The second insert is WAITING on the first (the index's in-progress entry) before the first commits:
	// the interleaving this test is about, not a second insert that simply came after.
	// (Without the constraint nothing makes it wait: the first then commits after the deadline and the
	// count below names the overlap.)
	waited := false
	for deadline := time.Now().Add(3 * time.Second); !waited && time.Now().Before(deadline); {
		var waiting int64
		if err := owner.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity
		                                WHERE wait_event_type = 'Lock' AND query LIKE 'INSERT INTO employee_pay_periods%'`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		waited = waiting > 0
		if !waited {
			time.Sleep(10 * time.Millisecond)
		}
	}
	if err := first.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	if secondErr == nil {
		secondErr = second.Commit(ctx) // a second period that got in is committed, so the count below sees it
	} else {
		_ = second.Rollback(ctx)
	}
	var n int64
	if err := owner.QueryRow(ctx, `SELECT count(*) FROM employee_pay_periods WHERE tenant_id = $1`, tenant).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("%d periods are stored for the person, want exactly 1", n)
	}
	var pg *pgconn.PgError
	if !errors.As(secondErr, &pg) || (pg.Code != sqlstateExclusionViolation && pg.Code != "40001") {
		t.Errorf("the second, overlapping period = %v, want 23P01 (or 40001) once the first committed", secondErr)
	}
	if !waited {
		t.Error("PREMISE: the second insert never waited on the first -- the interleaving was not the one under test")
	}
}

// ---------------------------------------------------------- the ops roles --

// cardToAt122 walks the card's four migrations back in the test's transaction (00126, 00125, 00124, 00123
// -- goose's order), lifting the two refusals first.
func cardToAt122(t *testing.T, ctx context.Context, tx pgx.Tx) (up123 string) {
	t.Helper()
	mlWithoutTheBelt(t, ctx, tx) // M17-49: 00132's belt names the card columns 00124's Down drops
	asWithoutTheArms(t, ctx, tx)
	_, down125 := opMigrationSections(t, cardValidateFile)
	_, down124 := opMigrationSections(t, cardColumnsFile)
	up123, down123 := opMigrationSections(t, cardTablesFile)
	opRunSection(t, ctx, tx, down125, "00125 Down")
	aiExec(t, ctx, tx, employeeCardColumnsSetAsideSQL)
	opRunSection(t, ctx, tx, down124, "00124 Down")
	aiExec(t, ctx, tx, employeeCardTablesSetAsideSQL)
	opRunSection(t, ctx, tx, down123, "00123 Down")
	return up123
}

// TestEmployeeCard00123_TheOpsRolesReachNoPersonalRow: production's two BYPASSRLS human ops roles (ADR
// 0048: tappa_readonly, tappa_readwrite) are created in the test's transaction at 00122, with the default
// ACL that hands them every new table (ADR 0051 §1 item 15) -- and, for tappa_readwrite, writes (Q84's
// measured copy). After 00123's Up neither holds ANY privilege on employee_personal_details
// (has_table_privilege: SELECT, INSERT, UPDATE, DELETE, TRUNCATE, REFERENCES, TRIGGER); the premise that
// the ACL did hand them the new tables is measured on positions. CONTROL, the cluster without the roles
// (development, CI): the DO block passes and changes nothing. MUTATION (in the test): the Up with its DO
// block cut out -- the roles keep the personal table and the Up's own assertion refuses (55000), so the
// block is what takes them back.
func TestEmployeeCard00123_TheOpsRolesReachNoPersonalRow(t *testing.T) {
	ctx, tx := opTx(t)
	asCanCreateRoles(t, ctx, tx)
	lockForDowns(t, ctx, tx, cardDownTables)
	up := cardToAt122(t, ctx, tx)
	block := cardDoBlock(t, up, "tappa_readonly")
	// CONTROL first, with neither role in the cluster: the block is a no-op.
	for _, r := range []string{"tappa_readonly", "tappa_readwrite"} {
		if opInt(t, ctx, tx, `SELECT count(*) FROM pg_roles WHERE rolname = $1`, r) != 0 {
			aiExec(t, ctx, tx, `ALTER ROLE `+r+` RENAME TO zz_m1705_was_`+strings.TrimPrefix(r, "tappa_"))
		}
	}
	if err := holdingNestedRun(t, ctx, tx, block); err != nil {
		t.Fatalf("CONTROL: the DO block on a cluster without the ops roles: %v", err)
	}
	for _, r := range []string{"tappa_readonly", "tappa_readwrite"} {
		aiExec(t, ctx, tx, `CREATE ROLE `+r+` NOLOGIN BYPASSRLS`)
	}
	aiExec(t, ctx, tx, `ALTER DEFAULT PRIVILEGES FOR ROLE tappa_owner IN SCHEMA public GRANT SELECT ON TABLES TO tappa_readonly, tappa_readwrite`)
	aiExec(t, ctx, tx, `ALTER DEFAULT PRIVILEGES FOR ROLE tappa_owner IN SCHEMA public GRANT INSERT, UPDATE, DELETE ON TABLES TO tappa_readwrite`)

	t.Run("mutation: the Up without its DO block refuses", func(t *testing.T) {
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
			cut := strings.Replace(up, block, "SELECT 1;\n", 1)
			if cut == up {
				t.Fatal("PREMISE: the DO block was not cut out")
			}
			err := holdingNestedRun(t, ctx, sp, cut)
			var pg *pgconn.PgError
			if !errors.As(err, &pg) || pg.Code != sqlstatePrerequisiteState || !strings.Contains(pg.Message, "migration 00123 (M17-05)") {
				t.Fatalf("the Up without the block = %v, want the reach assertion's 55000", err)
			}
		})
	})

	opRunSection(t, ctx, tx, up, "00123 Up beside the ops roles")
	for _, r := range []string{"tappa_readonly", "tappa_readwrite"} {
		if opInt(t, ctx, tx, `SELECT has_table_privilege($1, 'public.positions', 'SELECT')::int`, r) != 1 {
			t.Errorf("PREMISE: %s does not read positions -- the default ACL did not reach the new tables", r)
		}
		for _, verb := range []string{"SELECT", "INSERT", "UPDATE", "DELETE", "TRUNCATE", "REFERENCES", "TRIGGER"} {
			if opInt(t, ctx, tx, `SELECT has_table_privilege($1, 'public.employee_personal_details', $2)::int`, r, verb) != 0 {
				t.Errorf("%s holds %s on employee_personal_details after 00123", r, verb)
			}
		}
		if opInt(t, ctx, tx, `SELECT (has_any_column_privilege($1, 'public.employee_personal_details', 'SELECT')
		                              OR has_any_column_privilege($1, 'public.employee_personal_details', 'UPDATE'))::int`, r) != 0 {
			t.Errorf("%s holds a column privilege on employee_personal_details after 00123", r)
		}
	}
}

// cardDoBlock is the Up's DO block that names role, as the file holds it.
func cardDoBlock(t *testing.T, up, role string) string {
	t.Helper()
	for _, part := range strings.Split(up, "-- +goose StatementBegin") {
		body, _, ok := strings.Cut(part, "-- +goose StatementEnd")
		if ok && strings.Contains(body, "rolname = '"+role+"'") && strings.Contains(body, "REVOKE ALL") {
			return body
		}
	}
	t.Fatalf("PREMISE: 00123's Up has no DO block revoking from %s", role)
	return ""
}

// --------------------------------------------------------------- the Downs --

// TestEmployeeCard_DownsRefuseAFilledValueOrARowAndOtherwiseWalkBackAndUp: 00124's Down refuses while an
// employee carries a filled card field (a NULL field set, a DEFAULT changed) and 00123's while one of its
// tables holds a row -- 55000 naming the file, nothing changed; 00125's Down puts the eight constraints
// back NOT VALID (convalidated false) and its Up validates them again; with nothing filled the four files
// walk back to 00122 and up again to HEAD's catalogue -- the extension included. Every lock the Downs take
// is on a table they name.
func TestEmployeeCard_DownsRefuseAFilledValueOrARowAndOtherwiseWalkBackAndUp(t *testing.T) {
	ctx, tx := opTx(t)
	lockForDowns(t, ctx, tx, cardDownTables)
	catalogue := func(q pgx.Tx) string {
		var s string
		if err := q.QueryRow(ctx, `SELECT coalesce(string_agg(x, E'\n' ORDER BY x), '') FROM (
		    SELECT 'col ' || a.attname || ' ' || format_type(a.atttypid, a.atttypmod) || ' ' || coalesce(pg_get_expr(d.adbin, d.adrelid), '') AS x
		      FROM pg_attribute a LEFT JOIN pg_attrdef d ON d.adrelid = a.attrelid AND d.adnum = a.attnum
		     WHERE a.attrelid = 'public.employees'::regclass AND a.attnum > 0 AND NOT a.attisdropped
		    UNION ALL SELECT 'con ' || conname || ' ' || convalidated::text || ' ' || pg_get_constraintdef(oid) FROM pg_constraint
		     WHERE conrelid = ANY (ARRAY['public.employees'::regclass] || ARRAY(SELECT to_regclass('public.' || t) FROM unnest($1::text[]) AS t))
		    UNION ALL SELECT 'rel ' || c.relname FROM pg_class c WHERE c.relname = ANY ($1::text[])
		    UNION ALL SELECT 'ext ' || extname FROM pg_extension) s`, cardTables).Scan(&s); err != nil {
			t.Fatalf("read the catalogue: %v", err)
		}
		return s
	}
	head := catalogue(tx)
	mlWithoutTheBelt(t, ctx, tx) // M17-49: 00132's belt names the card columns 00124's Down drops
	asWithoutTheArms(t, ctx, tx)
	_, down125 := opMigrationSections(t, cardValidateFile)
	up125, _ := opMigrationSections(t, cardValidateFile)
	up124, down124 := opMigrationSections(t, cardColumnsFile)
	up123, down123 := opMigrationSections(t, cardTablesFile)
	upArms, _ := opMigrationSections(t, asArmsFile)

	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		opRunSection(t, ctx, sp, down125, "00125 Down")
		if n := opInt(t, ctx, sp, `SELECT count(*) FROM pg_constraint WHERE conrelid = 'public.employees'::regclass
		                            AND conname IN ('employees_employment_type_known', 'employees_registration_status_known',
		                                            'employees_probation_has_no_registration', 'employees_fixed_hours_not_negative',
		                                            'employees_standard_hours_per_day_sane', 'employees_default_pay_type_known',
		                                            'employees_position_fk', 'employees_company_label_fk') AND NOT convalidated`); n != 8 {
			t.Errorf("after 00125's Down %d of the eight constraints are NOT VALID, want 8", n)
		}
		opRunSection(t, ctx, sp, up125, "00125 Up again")
		if n := opInt(t, ctx, sp, `SELECT count(*) FROM pg_constraint WHERE conrelid = 'public.employees'::regclass AND NOT convalidated
		                            AND conname LIKE 'employees_%' AND conname IN ('employees_employment_type_known', 'employees_position_fk')`); n != 0 {
			t.Errorf("after 00125's Up %d constraints are still NOT VALID", n)
		}
	})

	opRunSection(t, ctx, tx, down125, "00125 Down")
	aiExec(t, ctx, tx, employeeCardColumnsSetAsideSQL)
	for _, filled := range []string{
		`hire_date = '2026-01-01'`, `employment_type = 'full_time'`, `fixed_hours = 10`, `standard_hours_per_day = 7.5`,
		`default_pay_type = 'monthly'`, `termination_date = '2026-12-31'`,
	} {
		t.Run("00124 over "+filled, func(t *testing.T) {
			aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
				w := cardNewWorld(t, ctx, sp)
				aiExec(t, ctx, sp, `UPDATE employees SET `+filled+` WHERE id = $1`, w.employee)
				before := catalogue(sp)
				err := holdingNestedRun(t, ctx, sp, down124)
				var pg *pgconn.PgError
				if !errors.As(err, &pg) || pg.Code != sqlstatePrerequisiteState || !strings.Contains(pg.Message, "migration 00124 Down") {
					t.Fatalf("00124's Down over %s = %v, want 55000 naming 00124", filled, err)
				}
				if catalogue(sp) != before {
					t.Error("the refused Down changed the catalogue")
				}
			})
		})
	}
	opRunSection(t, ctx, tx, down124, "00124 Down")
	aiExec(t, ctx, tx, employeeCardTablesSetAsideSQL)
	for _, c := range []struct{ what, sql string }{
		{"a position", `INSERT INTO positions (tenant_id, name) VALUES ($1, 'Cook')`},
		{"a company label", `INSERT INTO company_labels (tenant_id, code, name) VALUES ($1, 'KF', 'KF Ltd')`},
		{"an employment label", `INSERT INTO employment_type_labels (tenant_id, employment_type, label) VALUES ($1, 'part_time', 'Part')`},
		{"personal details", `INSERT INTO employee_personal_details (employee_id, tenant_id) SELECT id, tenant_id FROM employees WHERE tenant_id = $1`},
		{"a pay period", `INSERT INTO employee_pay_periods (tenant_id, employee_id, pay_type, start_date) SELECT tenant_id, id, 'daily', '2026-01-01' FROM employees WHERE tenant_id = $1`},
	} {
		t.Run("00123 over "+c.what, func(t *testing.T) {
			aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
				w := cardNewWorld(t, ctx, sp)
				aiExec(t, ctx, sp, c.sql, w.tenant)
				err := holdingNestedRun(t, ctx, sp, down123)
				var pg *pgconn.PgError
				if !errors.As(err, &pg) || pg.Code != sqlstatePrerequisiteState || !strings.Contains(pg.Message, "migration 00123 Down") {
					t.Fatalf("00123's Down over %s = %v, want 55000 naming 00123", c.what, err)
				}
			})
		})
	}
	opRunSection(t, ctx, tx, down123, "00123 Down")
	at122 := catalogue(tx)
	for _, gone := range []string{"hire_date", "default_pay_type", "employees_position_fk", "rel positions", "rel employee_pay_periods", "ext btree_gist"} {
		if strings.Contains(at122, gone) {
			t.Errorf("at 00122 the catalogue still holds %q", gone)
		}
	}
	if extra := strongTableLocksOutside(t, ctx, tx, cardDownTables); len(extra) > 0 {
		t.Errorf("the Downs took a strong lock on %v, outside the tables they name", extra)
	}
	for _, s := range []struct{ sql, what string }{{up123, "00123 Up"}, {up124, "00124 Up"}, {up125, "00125 Up"}, {upArms, "00126 Up"}} {
		opRunSection(t, ctx, tx, s.sql, s.what)
	}
	if again := catalogue(tx); again != head {
		t.Errorf("after the walk back up:\n%s\nwant HEAD's\n%s", again, head)
	}
}

// TestEmployeeCard00124And00125_OpenWithASecondsLockTimeout (00054's rule, CLAUDE.md §6's hot table):
// 00124 and 00125 lock employees -- every tap reads it -- so each section's FIRST statement is SET LOCAL
// lock_timeout = '1s' (00123's and 00126's too: their Downs lock employees and admin_users). MUTANTS: the
// SET LOCAL removed, moved below the first ALTER or DO, or a longer timeout -> red.
func TestEmployeeCard00124And00125_OpenWithASecondsLockTimeout(t *testing.T) {
	const want = "SET LOCAL lock_timeout = '1s';"
	for _, file := range []string{cardTablesFile, cardColumnsFile, cardValidateFile, asArmsFile} {
		up, down := opMigrationSections(t, file)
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
				t.Errorf("%s's %s opens with %q, want %q", file, name, first, want)
			}
		}
	}
}

// TestEmployeeCard00123_NoBodyOrVerificationColumn (CLAUDE.md §4.1, the card's pitfall): no column of the
// card -- the five tables and the employees columns 00124 adds -- names a part of the person's body or a
// verification type (redline R1 reads the words themselves; this reads the catalogue).
func TestEmployeeCard00123_NoBodyOrVerificationColumn(t *testing.T) {
	ctx, tx := opTx(t)
	rows, err := tx.Query(ctx, `SELECT a.attrelid::regclass::text || '.' || a.attname FROM pg_attribute a
	                             WHERE a.attnum > 0 AND NOT a.attisdropped
	                               AND a.attrelid = ANY (ARRAY(SELECT ('public.' || t)::regclass FROM unnest($1::text[]) AS t) || ARRAY['public.employees'::regclass])`, cardTables)
	if err != nil {
		t.Fatal(err)
	}
	cols, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cols {
		for _, bad := range []string{"bio", "face", "voice", "finger", "retina", "iris", "verif"} {
			if strings.Contains(strings.ToLower(c), bad) {
				t.Errorf("the card's column %s names %q (CLAUDE.md §4.1)", c, bad)
			}
		}
	}
	if !slices.Contains(cols, "employee_personal_details.nationality") {
		t.Fatalf("PREMISE: the scan did not read the personal table (%d columns)", len(cols))
	}
}
