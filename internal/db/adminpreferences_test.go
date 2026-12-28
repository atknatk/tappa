package db

// adminpreferences_test.go -- migration 00128 (M17-10, ADR 0052 "M17-10 uygulama notu"): a panel member's own
// preferences. The table (CLAUDE.md §6's five, tappa_app's narrow reach, the database's clock), the closed key
// set and the size bound held by the DATABASE, tenant isolation unfiltered, the membership key, and the Down.
// Everything runs in opTx's transaction, rolled back; the product's statements run as tappa_app in the
// tenant's context, through internal/store itself. The reader's rule (a stored unit outside today's scope is
// ignored) is internal/adminauth's preferences_test.go and preferences_db_test.go.

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/store"
)

const prefFile = "00128_remember_manager_preferences.sql"

// prefDownTables are what 00128's Down locks, in one statement.
var prefDownTables = []string{"admin_preferences", "admin_users", "tenants"}

// prefKeys are 00128's closed key set.
var prefKeys = []string{"shifts.unit", "shifts.columns", "workhours.unit", "workhours.columns", "panel.branch"}

// prefWrite runs the product's write (db/queries/adminpreferences.sql WriteAdminPreference) as tappa_app in
// tenant's context, in a savepoint (a refusal does not abort the test's transaction).
func prefWrite(t *testing.T, ctx context.Context, tx pgx.Tx, tenant, member uuid.UUID, key, value string) error {
	t.Helper()
	return aiApp(t, ctx, tx, tenant, func(app pgx.Tx) error {
		_, err := store.New(app).WriteAdminPreference(ctx, store.WriteAdminPreferenceParams{
			TenantID: tenant, AdminUserID: member, Key: key, Value: []byte(value),
		})
		return err
	})
}

// prefWantConstraint fails unless err is code raised by constraint.
func prefWantConstraint(t *testing.T, err error, code, constraint, what string) {
	t.Helper()
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != code || pg.ConstraintName != constraint {
		t.Fatalf("%s: %v, want %s on %s", what, err, code, constraint)
	}
}

// TestAdminPreferences00128_TheFiveAndTheReach: the table is born with CLAUDE.md §6's five (tenant_id NOT NULL,
// ENABLE + FORCE, one USING + WITH CHECK policy on the NULLIF expression, the primary key -- the card's UNIQUE
// (tenant_id, admin_user_id, key) -- as the index led by tenant_id, tappa_app's narrow grant): tappa_app reads
// every column, inserts four -- never updated_at -- updates the value alone, and holds no DELETE, TRUNCATE,
// TRIGGER or REFERENCES; PUBLIC and every other product role reach nothing; the one trigger stamps updated_at
// (BEFORE INSERT OR UPDATE), an INVOKER function only its owner may execute; both keys are ON DELETE RESTRICT.
func TestAdminPreferences00128_TheFiveAndTheReach(t *testing.T) {
	ctx, tx := opTx(t)
	const tb = "admin_preferences"
	var enabled, forced bool
	if err := tx.QueryRow(ctx, `SELECT relrowsecurity, relforcerowsecurity FROM pg_class WHERE oid = 'public.admin_preferences'::regclass`).Scan(&enabled, &forced); err != nil {
		t.Fatal(err)
	}
	if !enabled || !forced {
		t.Errorf("ENABLE=%v FORCE=%v, want both", enabled, forced)
	}
	var using, check string
	if err := tx.QueryRow(ctx, `SELECT pg_get_expr(polqual, polrelid), pg_get_expr(polwithcheck, polrelid) FROM pg_policy
	                             WHERE polrelid = 'public.admin_preferences'::regclass`).Scan(&using, &check); err != nil {
		t.Fatalf("the one policy: %v", err)
	}
	for _, e := range []string{using, check} {
		if !strings.Contains(e, "NULLIF(current_setting('app.tenant_id'::text, true), ''::text)") || !strings.HasPrefix(e, "(tenant_id = ") {
			t.Errorf("the policy reads %q, want tenant_id against the NULLIF context (ADR 0002)", e)
		}
	}
	if opInt(t, ctx, tx, `SELECT count(*) FROM pg_attribute WHERE attrelid = 'public.admin_preferences'::regclass AND attname = 'tenant_id' AND attnotnull`) != 1 {
		t.Error("tenant_id is not NOT NULL")
	}
	var idx string
	if err := tx.QueryRow(ctx, `SELECT pg_get_indexdef(i.indexrelid) FROM pg_index i
	                             WHERE i.indrelid = 'public.admin_preferences'::regclass AND i.indisprimary AND i.indisunique`).Scan(&idx); err != nil {
		t.Fatalf("the primary key: %v", err)
	}
	if !strings.HasSuffix(idx, "USING btree (tenant_id, admin_user_id, key)") {
		t.Errorf("the primary key is %q, want (tenant_id, admin_user_id, key)", idx)
	}

	for _, c := range []struct{ priv, want string }{
		{"SELECT", "tenant_id,admin_user_id,key,value,updated_at"},
		{"INSERT", "tenant_id,admin_user_id,key,value"},
		{"UPDATE", "value"},
		{"REFERENCES", ""},
	} {
		if got := opColumns(t, ctx, tx, "tappa_app", tb, c.priv); got != c.want {
			t.Errorf("tappa_app %s on %s = %q, want %q", c.priv, tb, got, c.want)
		}
	}
	for _, verb := range []string{"DELETE", "TRUNCATE", "TRIGGER"} {
		if opInt(t, ctx, tx, `SELECT has_table_privilege('tappa_app', 'public.admin_preferences', $1)::int`, verb) != 0 {
			t.Errorf("tappa_app holds %s on %s", verb, tb)
		}
	}
	for _, role := range []string{"public", "tappa_identitydefiner", "tappa_resolver", "tappa_opdefiner", "tappa_operator", "tappa_holdingdefiner", "tappa_feedwriter"} {
		if n := opInt(t, ctx, tx, `SELECT (has_any_column_privilege($1, 'public.admin_preferences'::regclass, 'SELECT')
		                                  OR has_any_column_privilege($1, 'public.admin_preferences'::regclass, 'INSERT')
		                                  OR has_any_column_privilege($1, 'public.admin_preferences'::regclass, 'UPDATE')
		                                  OR has_table_privilege($1, 'public.admin_preferences'::regclass, 'DELETE'))::int`, role); n != 0 {
			t.Errorf("%s reaches %s", role, tb)
		}
	}

	var triggers string
	if err := tx.QueryRow(ctx, `SELECT string_agg(pg_get_triggerdef(oid), E'\n' ORDER BY tgname) FROM pg_trigger
	                             WHERE tgrelid = 'public.admin_preferences'::regclass AND NOT tgisinternal`).Scan(&triggers); err != nil {
		t.Fatal(err)
	}
	const wantTrigger = "CREATE TRIGGER admin_preferences_stamp_updated_at BEFORE INSERT OR UPDATE ON public.admin_preferences FOR EACH ROW EXECUTE FUNCTION admin_preferences_stamp_updated_at()"
	if triggers != wantTrigger {
		t.Errorf("the table's triggers are\n%s\nwant exactly\n%s", triggers, wantTrigger)
	}
	var owner string
	var definer, appExec, publicExec bool
	if err := tx.QueryRow(ctx, `SELECT pg_get_userbyid(p.proowner), p.prosecdef,
	                                    has_function_privilege('tappa_app', p.oid, 'EXECUTE'),
	                                    EXISTS (SELECT 1 FROM aclexplode(coalesce(p.proacl, acldefault('f', p.proowner))) a WHERE a.grantee = 0)
	                               FROM pg_proc p WHERE p.oid = 'public.admin_preferences_stamp_updated_at()'::regprocedure`).Scan(&owner, &definer, &appExec, &publicExec); err != nil {
		t.Fatal(err)
	}
	if owner != "tappa_owner" || definer || appExec || publicExec {
		t.Errorf("the clock trigger: owner=%s definer=%v tappa_app EXECUTE=%v PUBLIC EXECUTE=%v, want tappa_owner, INVOKER, neither", owner, definer, appExec, publicExec)
	}
	var keys string
	if err := tx.QueryRow(ctx, `SELECT string_agg(conname || ':' || confdeltype::text, ',' ORDER BY conname) FROM pg_constraint
	                             WHERE conrelid = 'public.admin_preferences'::regclass AND contype = 'f'`).Scan(&keys); err != nil {
		t.Fatal(err)
	}
	if keys != "admin_preferences_admin_user_fk:r,admin_preferences_tenant_id_fkey:r" {
		t.Errorf("the keys are %q, want the membership's and the tenant's, both ON DELETE RESTRICT", keys)
	}
}

// TestRLS_AdminPreferences_TenantIsolation is the isolation test (CLAUDE.md §8), UNFILTERED: A's connection
// counts its own row and none of B's (the positive control is A's own row); a connection with no tenant context
// counts none; a plain INSERT (no RETURNING) naming B's tenant and B's member from A's context is refused by the
// policy's WITH CHECK alone (42501), and so is the product's upsert (whose RETURNING also meets USING); an
// unfiltered UPDATE from A's context touches A's row only (USING hides B's).
func TestRLS_AdminPreferences_TenantIsolation(t *testing.T) {
	ctx, tx := opTx(t)
	a, b := aiTenant(t, ctx, tx), aiTenant(t, ctx, tx)
	ma, mb := aiAdmin(t, ctx, tx, a, aiEmail()), aiAdmin(t, ctx, tx, b, aiEmail())
	for _, w := range []struct{ tenant, member uuid.UUID }{{a, ma}, {b, mb}} {
		if err := prefWrite(t, ctx, tx, w.tenant, w.member, "shifts.columns", `{"columns": {}}`); err != nil {
			t.Fatalf("PREMISE: the product's own write in its own business: %v", err)
		}
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM admin_preferences WHERE tenant_id IN ($1, $2)`, a, b); n != 2 {
		t.Fatalf("PREMISE: the owner sees %d of the two rows", n)
	}
	var seen int64
	if err := aiApp(t, ctx, tx, a, func(app pgx.Tx) error {
		return app.QueryRow(ctx, `SELECT count(*) FROM admin_preferences`).Scan(&seen)
	}); err != nil {
		t.Fatal(err)
	}
	if seen != 1 {
		t.Errorf("A's connection sees %d rows with no filter, want 1 (its own)", seen)
	}
	if err := aiApp(t, ctx, tx, uuid.Nil, func(app pgx.Tx) error {
		return app.QueryRow(ctx, `SELECT count(*) FROM admin_preferences`).Scan(&seen)
	}); err != nil {
		t.Fatal(err)
	}
	if seen != 0 {
		t.Errorf("a connection with no tenant context sees %d rows, want 0", seen)
	}
	opWant(t, aiApp(t, ctx, tx, a, func(app pgx.Tx) error {
		_, err := app.Exec(ctx, `INSERT INTO admin_preferences (tenant_id, admin_user_id, key, value) VALUES ($1, $2, 'panel.branch', '{}')`, b, mb)
		return err
	}), sqlstateInsufficientPrivi, "A's context inserting a row of B (no RETURNING: the WITH CHECK alone)")
	opWant(t, aiApp(t, ctx, tx, a, func(app pgx.Tx) error {
		_, err := store.New(app).WriteAdminPreference(ctx, store.WriteAdminPreferenceParams{
			TenantID: b, AdminUserID: mb, Key: "shifts.unit", Value: []byte(`{"location": "` + uuid.NewString() + `"}`),
		})
		return err
	}), sqlstateInsufficientPrivi, "A's context writing a row of B")
	var touched int64
	if err := aiApp(t, ctx, tx, a, func(app pgx.Tx) error {
		var err error
		touched, err = aiRows(ctx, app, `UPDATE admin_preferences SET value = '{"columns": {"x": true}}'`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if touched != 1 {
		t.Errorf("A's unfiltered UPDATE touched %d rows, want 1 (its own; B's is hidden)", touched)
	}
	if v := opInt(t, ctx, tx, `SELECT count(*) FROM admin_preferences WHERE tenant_id = $1 AND value = '{"columns": {}}'`, b); v != 1 {
		t.Error("B's row was changed from A's context")
	}
}

// TestAdminPreferences00128_TheKeySetAndTheSizeAreTheDatabases (the card's acceptance criterion): through the
// product's own write, as tappa_app -- a key outside the closed set is 23514 on admin_preferences_key_known
// (a neighbour, a capitalised key, a trailing space, an empty key); a value whose text is over 2 048 bytes is
// 23514 on admin_preferences_value_small; a value that is not an object is 23514 on
// admin_preferences_value_is_an_object. The positive controls: each of the five keys, a value of exactly 2 048
// bytes, and the largest value internal/adminauth's writer allows (32 column names of 32 characters).
func TestAdminPreferences00128_TheKeySetAndTheSizeAreTheDatabases(t *testing.T) {
	ctx, tx := opTx(t)
	tenant := aiTenant(t, ctx, tx)
	member := aiAdmin(t, ctx, tx, tenant, aiEmail())
	for _, key := range prefKeys {
		if err := prefWrite(t, ctx, tx, tenant, member, key, `{"columns": {}}`); err != nil {
			t.Fatalf("the key %q: %v", key, err)
		}
	}
	for _, key := range []string{"payroll.columns", "Shifts.unit", "shifts.unit ", "", "shifts", "panel.branches"} {
		prefWantConstraint(t, prefWrite(t, ctx, tx, tenant, member, key, `{"columns": {}}`),
			sqlstateCheckViolation, "admin_preferences_key_known", "the key "+pgQuote(key))
	}

	// {"pad": "<n x a>"} is 11 + n bytes of jsonb text ({"pad": ""} is 11).
	pad := func(n int) string { return `{"pad": "` + strings.Repeat("a", n) + `"}` }
	if n := opInt(t, ctx, tx, `SELECT octet_length($1::jsonb::text)`, pad(2037)); n != 2048 {
		t.Fatalf("PREMISE: the padded value's text is %d bytes, want 2048", n)
	}
	if err := prefWrite(t, ctx, tx, tenant, member, "shifts.unit", pad(2037)); err != nil {
		t.Fatalf("a value of exactly 2048 bytes: %v", err)
	}
	prefWantConstraint(t, prefWrite(t, ctx, tx, tenant, member, "shifts.unit", pad(2038)),
		sqlstateCheckViolation, "admin_preferences_value_small", "a value of 2049 bytes")
	prefWantConstraint(t, prefWrite(t, ctx, tx, tenant, member, "workhours.unit", pad(100000)),
		sqlstateCheckViolation, "admin_preferences_value_small", "a value of 100 011 bytes (TOAST would compress it)")
	for _, v := range []string{`[]`, `"x"`, `1`, `null`, `true`} {
		prefWantConstraint(t, prefWrite(t, ctx, tx, tenant, member, "shifts.unit", v),
			sqlstateCheckViolation, "admin_preferences_value_is_an_object", "the value "+v)
	}

	var widest strings.Builder
	widest.WriteString(`{"columns":{`)
	for i := 0; i < 32; i++ {
		if i > 0 {
			widest.WriteString(",")
		}
		widest.WriteString(`"` + string(rune('a'+i%26)) + strings.Repeat("x", 29) + string(rune('a'+i/26)) + `y":false`)
	}
	widest.WriteString(`}}`)
	if err := prefWrite(t, ctx, tx, tenant, member, "workhours.columns", widest.String()); err != nil {
		t.Fatalf("the writer's largest value: %v", err)
	}
	if n := opInt(t, ctx, tx, `SELECT octet_length(value::text) FROM admin_preferences WHERE admin_user_id = $1 AND key = 'workhours.columns'`, member); n > 2048 || n < 1300 {
		t.Errorf("the writer's largest value is %d bytes of text: the fixture is not the widest", n)
	}
}

// TestAdminPreferences00128_TheAppWritesTheValueAloneAndTheClockIsTheDatabases: the product's write inserts
// once and then replaces the value (one row per key), and each write moves updated_at -- the trigger's
// clock_timestamp(), also over an owner who names another time. tappa_app cannot name updated_at, change the
// key, the member or the clock, or delete (42501, the column grant); a plain UPDATE of the value is its one
// update (the control).
func TestAdminPreferences00128_TheAppWritesTheValueAloneAndTheClockIsTheDatabases(t *testing.T) {
	ctx, tx := opTx(t)
	tenant := aiTenant(t, ctx, tx)
	member := aiAdmin(t, ctx, tx, tenant, aiEmail())
	if err := prefWrite(t, ctx, tx, tenant, member, "shifts.columns", `{"columns": {"code": true}}`); err != nil {
		t.Fatal(err)
	}
	stamp := func() string {
		var s string
		if err := tx.QueryRow(ctx, `SELECT updated_at::text FROM admin_preferences WHERE admin_user_id = $1 AND key = 'shifts.columns'`, member).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	first := stamp()
	if err := prefWrite(t, ctx, tx, tenant, member, "shifts.columns", `{"columns": {"code": false}}`); err != nil {
		t.Fatal(err)
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM admin_preferences WHERE admin_user_id = $1`, member); n != 1 {
		t.Fatalf("%d rows after two writes of one key, want 1", n)
	}
	if opInt(t, ctx, tx, `SELECT count(*) FROM admin_preferences WHERE admin_user_id = $1 AND value = '{"columns": {"code": false}}'`, member) != 1 {
		t.Error("the second write did not replace the value")
	}
	second := stamp()
	if second <= first {
		t.Errorf("updated_at did not move: %s -> %s", first, second)
	}

	for _, c := range []struct{ what, sql string }{
		{"naming updated_at on INSERT", `INSERT INTO admin_preferences (tenant_id, admin_user_id, key, value, updated_at) VALUES ($1, $2, 'shifts.unit', '{}', '2000-01-01')`},
		{"moving updated_at", `UPDATE admin_preferences SET updated_at = '2000-01-01' WHERE tenant_id = $1 AND admin_user_id = $2`},
		{"changing the key", `UPDATE admin_preferences SET key = 'panel.branch' WHERE tenant_id = $1 AND admin_user_id = $2`},
		{"changing the member", `UPDATE admin_preferences SET admin_user_id = admin_user_id WHERE tenant_id = $1 AND admin_user_id = $2`},
		{"deleting", `DELETE FROM admin_preferences WHERE tenant_id = $1 AND admin_user_id = $2`},
	} {
		opWant(t, aiApp(t, ctx, tx, tenant, func(app pgx.Tx) error {
			_, err := app.Exec(ctx, c.sql, tenant, member)
			return err
		}), sqlstateInsufficientPrivi, "tappa_app "+c.what)
	}
	if err := aiApp(t, ctx, tx, tenant, func(app pgx.Tx) error {
		_, err := app.Exec(ctx, `UPDATE admin_preferences SET value = '{"columns": {}}' WHERE tenant_id = $1 AND admin_user_id = $2`, tenant, member)
		return err
	}); err != nil {
		t.Fatalf("the control: tappa_app updating the value: %v", err)
	}
	if third := stamp(); third <= second {
		t.Errorf("a plain UPDATE of the value did not move updated_at: %s -> %s", second, third)
	}
	aiExec(t, ctx, tx, `INSERT INTO admin_preferences (tenant_id, admin_user_id, key, value, updated_at) VALUES ($1, $2, 'panel.branch', '{}', '2000-01-01')`, tenant, member)
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM admin_preferences WHERE admin_user_id = $1 AND key = 'panel.branch' AND updated_at > '2001-01-01'`, member); n != 1 {
		t.Error("the owner's named updated_at was kept: the clock is not the database's")
	}
}

// TestAdminPreferences00128_TheMemberIsOfTheRowsBusinessAndIsKept: from A's context, naming A's tenant and B's
// member is refused by the composite key (23503 on admin_preferences_admin_user_fk; the policy passes, it is A's
// tenant); a member with a stored preference cannot be deleted (ON DELETE RESTRICT, the same key) -- the control:
// a member with none is.
func TestAdminPreferences00128_TheMemberIsOfTheRowsBusinessAndIsKept(t *testing.T) {
	ctx, tx := opTx(t)
	a, b := aiTenant(t, ctx, tx), aiTenant(t, ctx, tx)
	ma, mb := aiAdmin(t, ctx, tx, a, aiEmail()), aiAdmin(t, ctx, tx, b, aiEmail())
	prefWantConstraint(t, prefWrite(t, ctx, tx, a, mb, "shifts.unit", `{}`),
		sqlstateForeignKeyViolation, "admin_preferences_admin_user_fk", "A's tenant naming B's member")
	if err := prefWrite(t, ctx, tx, a, ma, "shifts.unit", `{}`); err != nil {
		t.Fatalf("the control: A's own member: %v", err)
	}
	prefWantConstraint(t, opTry(t, ctx, tx, `DELETE FROM admin_users WHERE id = $1`, ma),
		sqlstateForeignKeyViolation, "admin_preferences_admin_user_fk", "deleting a member with a preference")
	spare := aiAdmin(t, ctx, tx, a, aiEmail())
	if err := opTry(t, ctx, tx, `DELETE FROM admin_users WHERE id = $1`, spare); err != nil {
		t.Fatalf("the control: deleting a member with none: %v", err)
	}
}

// TestAdminPreferences00128_OpensWithASecondsLockTimeout: the Up's two keys take SHARE ROW EXCLUSIVE on
// admin_users and tenants, the Down's DROP ACCESS EXCLUSIVE on them; neither may queue the panel behind a long
// transaction.
func TestAdminPreferences00128_OpensWithASecondsLockTimeout(t *testing.T) {
	const want = "SET LOCAL lock_timeout = '1s';"
	up, down := opMigrationSections(t, prefFile)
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
			t.Errorf("%s's %s opens with %q, want %q", prefFile, name, first, want)
		}
	}
}

// TestAdminPreferences00128_TheDownAndTheUp, in this test's transaction (rolled back), with the tables the Down
// locks taken first: the Down drops the table -- preferences are configuration, not evidence: with rows in it
// too -- and its function, taking no strong lock outside the tables it names; the Up builds them again
// (the reach as before), refuses to run twice (55000 naming 00128), and refuses a database whose default ACL
// would hand a product role or PUBLIC the new table (55000 naming the reach) -- the control is the same Up
// under the normal default ACL.
func TestAdminPreferences00128_TheDownAndTheUp(t *testing.T) {
	ctx, tx := opTx(t)
	up, down := opMigrationSections(t, prefFile)
	got := downTables(down)
	slices.Sort(got)
	got = slices.Compact(got)
	if !slices.Equal(got, prefDownTables) {
		t.Fatalf("PREMISE: downTables found %v in 00128's Down, want %v", got, prefDownTables)
	}
	lockForDowns(t, ctx, tx, prefDownTables)

	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		tenant := aiTenant(t, ctx, sp)
		member := aiAdmin(t, ctx, sp, tenant, aiEmail())
		aiExec(t, ctx, sp, `INSERT INTO admin_preferences (tenant_id, admin_user_id, key, value) VALUES ($1, $2, 'shifts.unit', '{}')`, tenant, member)
		opRunSection(t, ctx, sp, down, "00128 Down")
		if opInt(t, ctx, sp, `SELECT count(*) FROM pg_class WHERE relname = 'admin_preferences'`) != 0 ||
			opInt(t, ctx, sp, `SELECT count(*) FROM pg_proc WHERE proname = 'admin_preferences_stamp_updated_at'`) != 0 {
			t.Fatal("after 00128's Down the table or its function is still there")
		}
		if extra := strongTableLocksOutside(t, ctx, sp, prefDownTables); len(extra) > 0 {
			t.Errorf("the Down took a strong lock on %v, outside the tables it names", extra)
		}

		for _, c := range []struct{ what, acl string }{
			{"a product role", `ALTER DEFAULT PRIVILEGES FOR ROLE tappa_owner IN SCHEMA public GRANT SELECT ON TABLES TO tappa_feedwriter`},
			{"PUBLIC", `ALTER DEFAULT PRIVILEGES FOR ROLE tappa_owner IN SCHEMA public GRANT DELETE ON TABLES TO PUBLIC`},
		} {
			aiSavepoint(t, ctx, sp, func(inner pgx.Tx) {
				aiExec(t, ctx, inner, c.acl)
				err := holdingNestedRun(t, ctx, inner, up)
				var pg *pgconn.PgError
				if !errors.As(err, &pg) || pg.Code != sqlstatePrerequisiteState || !strings.Contains(pg.Message, "migration 00128 (M17-10): tappa_app must not") {
					t.Fatalf("the Up beside a default ACL reaching %s answered %v, want 55000 naming the reach", c.what, err)
				}
			})
		}

		opRunSection(t, ctx, sp, up, "00128 Up again")
		if got := opColumns(t, ctx, sp, "tappa_app", "admin_preferences", "UPDATE"); got != "value" {
			t.Errorf("after the Up again tappa_app updates %q, want value", got)
		}
		err := holdingNestedRun(t, ctx, sp, up)
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != sqlstatePrerequisiteState || !strings.Contains(pg.Message, "migration 00128 (M17-10) creates admin_preferences") {
			t.Fatalf("a second Up answered %v, want 55000 naming 00128", err)
		}
	})
}
