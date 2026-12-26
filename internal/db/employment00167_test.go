package db

// employment00167_test.go -- M17-43's migration 00167 on real Postgres: a unit row's source 'api' comes from the /v1
// runner's marker (the DEFAULT) and names no writer; 00161's unit belt keeps a later api row from being backdated and
// checks an api FIRST row from its own week on, without an upper bound (W1 and W3 locked, W2 open: a row from W2 is
// refused for W3), while the panel's first row still passes unchecked; the closed scope set gains employment:read,
// employment:write and manual-records:read in op_register_oauth_client as in the four CHECKs; the Down refuses over an
// api row or a new-scope row (55000), refuses tappa_app (42501), and otherwise gives back 00127's, 00104's, 00107's and
// 00161's texts, and the Up takes them again. Since 00173 (M17-44) appended shifts:read, the four CHECKs and both op_*
// scope functions at HEAD are 00173's -- since 00175 (M17-45) appended leave:read on top, 00175's: the Down's walk runs
// 00175's and 00173's Downs first and their Ups last.

import (
	"context"
	"errors"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/store"
)

const (
	employmentFile = "00167_write_employment_from_the_api.sql"
	// employmentMigration is 00167's number: its Down refuses while a unit row is 'api' or an OAuth row carries a new
	// scope, and the /v1 employment tests commit both.
	employmentMigration = 167
	// employmentNewScopes is the literal of the three scopes 00167 adds.
	employmentNewScopes = `'{employment:read,employment:write,manual-records:read}'::text[]`
	// employmentSet is the closed set's literal as 00167's CHECKs name it (eight words; 00173 appends shifts:read, 00175
	// leave:read).
	employmentSet = `'{timesheets:read,employees:read,employees:write,locations:write,punches:read,employment:read,employment:write,manual-records:read}'::text[]`
	// setOAuthClientScopesSQL is op_set_oauth_client_scopes' call (00167, M17-43 S4). No product code issues it yet --
	// the operator's screen for it is not built, and operator.go holds no wrapper without a caller; its statement
	// joins operator.go's constants with the screen. Granting a scope to an app in production is the USER's word.
	setOAuthClientScopesSQL = `SELECT public.op_set_oauth_client_scopes($1, $2, $3)`
)

// employmentSetAsideSQL lifts 00167's Down refusal inside a walk's transaction: every api unit row and every OAuth row
// carrying one of the three scopes. The tables are append-only or one-way for every role, so the triggers are set
// aside for the statements; the rollback brings the rows back.
const employmentSetAsideSQL = `SET LOCAL session_replication_role = replica;
DELETE FROM public.employee_unit_assignments WHERE source = 'api';
DELETE FROM public.oauth_tokens WHERE scopes && ` + employmentNewScopes + `;
DELETE FROM public.oauth_codes WHERE scopes && ` + employmentNewScopes + `;
DELETE FROM public.oauth_grants WHERE scopes && ` + employmentNewScopes + `;
DELETE FROM public.oauth_clients WHERE allowed_scopes && ` + employmentNewScopes + `;
SET LOCAL session_replication_role = origin;`

// empCreate is the whole CREATE [OR REPLACE] FUNCTION statement of public.name in section, up to its closing "$$;".
func empCreate(t *testing.T, section, name string) string {
	t.Helper()
	m := regexp.MustCompile(`(?s)CREATE (?:OR REPLACE )?FUNCTION public\.` + regexp.QuoteMeta(name) + `\(.*?\n\$\$;`).FindString(section)
	if m == "" {
		t.Fatalf("the section defines no %s", name)
	}
	return m
}

// empBody is the body (prosrc) of public.name as section defines it.
func empBody(t *testing.T, section, name string) string {
	t.Helper()
	m := regexp.MustCompile(`(?s)CREATE (?:OR REPLACE )?FUNCTION public\.` + regexp.QuoteMeta(name) + `\(.*?\nAS \$\$(.*?)\$\$;`).FindStringSubmatch(section)
	if m == nil {
		t.Fatalf("the section defines no %s", name)
	}
	return m[1]
}

// empLocked fails unless err is 00161's week_locked refusal in state, naming week and venue (state undeclared names
// only the state's own week).
func empLocked(t *testing.T, err error, state, week string, venue uuid.UUID, what string) {
	t.Helper()
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != "55000" || pg.ConstraintName != "week_locked" {
		t.Errorf("%s: %v, want 55000 week_locked (state=%s)", what, err, state)
		return
	}
	want := "state=" + state + " week_start=" + week + " location_id=" + venue.String() + " department_id=-"
	if pg.Detail != want {
		t.Errorf("%s: DETAIL %q, want %q", what, pg.Detail, want)
	}
}

// empAPIRow writes a writer-less unit row of employee at venue from from, as tappa_app inside a /v1 write (the
// runner's source marker) with decl as the transaction's unit-week declaration ("" = none), in a savepoint that is
// always rolled back.
func empAPIRow(t *testing.T, ctx context.Context, tx pgx.Tx, tenant, employee, venue uuid.UUID, from, decl string) error {
	t.Helper()
	return mlApp(t, ctx, tx, tenant, mlMark{source: "api"}, func(app pgx.Tx) error {
		if decl != "" {
			if _, err := app.Exec(ctx, `SELECT set_config('tappa.hr_unit_weeks', $1, true)`, decl); err != nil {
				return err
			}
		}
		_, err := app.Exec(ctx, unitPanelInsert, tenant, employee, venue, nil, from, nil)
		return err
	})
}

// TestEmployment00167_AnAPIRowAfterTheFirstIsNotBackdated: the backdating arm reads source IN ('panel', 'api'): a later
// api row two Mondays back is refused, from next Monday it passes. MUTANT: with 00161's belt (the arm is 'panel' only)
// the backdated api row passes -- the arm is what refuses it.
func TestEmployment00167_AnAPIRowAfterTheFirstIsNotBackdated(t *testing.T) {
	ctx, tx := opTx(t)
	w := wlNewWorld(t, ctx, tx)
	var back, next string
	if err := tx.QueryRow(ctx, `SELECT ($1::date - 14)::text, ($1::date + 7)::text`, w.monday).Scan(&back, &next); err != nil {
		t.Fatal(err)
	}
	mlRefused(t, empAPIRow(t, ctx, tx, w.km, w.eOther, w.kmVenue, back, ""), sqlstateCheckViolation, "unit_assignment_not_backdated",
		"a unit row after the first starts this week or later", "a later api row two Mondays back")
	mlPasses(t, empAPIRow(t, ctx, tx, w.km, w.eOther, w.kmVenue, next, ""), "a later api row from next Monday")

	up161, _ := opMigrationSections(t, weekLockFile)
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		aiExec(t, ctx, sp, strings.Replace(empCreate(t, up161, "tappa_hr_unit_assignment_week_is_open"),
			"CREATE FUNCTION", "CREATE OR REPLACE FUNCTION", 1))
		mlPasses(t, empAPIRow(t, ctx, sp, w.km, w.eOther, w.kmVenue, back, ""),
			"MUTANT (00161's belt, no api arm): the backdated api row is written")
	})
}

// TestEmployment00167_AnAPIFirstRowIsCheckedFromItsWeekOn (choice 5 (ii), Kabul 8): W1 and W3 are locked, W2 open. An
// api first row from W2, declared W1 onward, is refused naming W3 -- the first locked week at or after its own; from W4
// it passes; a declaration that misses the unit is refused as undeclared. The panel's first row from W2 still passes
// (Staff.Add is unchanged). MUTANTS: the arm checking only its own week (p_onward false) and no arm at all (00161's
// body) both write the W2 row.
func TestEmployment00167_AnAPIFirstRowIsCheckedFromItsWeekOn(t *testing.T) {
	ctx, tx := opTx(t)
	w := wlNewWorld(t, ctx, tx)
	var w1, w2, w3, w4 string
	if err := tx.QueryRow(ctx, `SELECT ($1::date - 21)::text, ($1::date - 14)::text, ($1::date - 7)::text, $1::date::text`,
		w.monday).Scan(&w1, &w2, &w3, &w4); err != nil {
		t.Fatal(err)
	}
	for _, week := range []string{w1, w3} {
		var id uuid.UUID
		if err := tx.QueryRow(ctx, weekLockEventSQL, w.km, w.kmVenue, week, "lock", w.owner).Scan(&id); err != nil {
			t.Fatalf("PREMISE: the lock of %s: %v", week, err)
		}
	}
	fresh := mlEmployee(t, ctx, tx, w.km, w.kmVenue)
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM employee_unit_assignments WHERE tenant_id = $1 AND employee_id = $2`, w.km, fresh); n != 0 {
		t.Fatalf("PREMISE: the fresh person has %d unit rows", n)
	}
	onward := "#" + w.kmVenue.String() + ":-:" + w1 + "+"
	empLocked(t, empAPIRow(t, ctx, tx, w.km, fresh, w.kmVenue, w2, onward), "locked", w3, w.kmVenue,
		"an api first row from W2 with W3 locked")
	empLocked(t, empAPIRow(t, ctx, tx, w.km, fresh, w.kmVenue, w2, ""), "locked", w3, w.kmVenue,
		"an undeclared api first row from W2 with W3 locked")
	empLocked(t, empAPIRow(t, ctx, tx, w.km, fresh, w.kmVenue, w4, "#"+w.kmVenue.String()+":-:2001-01-01"), "undeclared", w4, w.kmVenue,
		"an api first row whose declaration misses its unit-week")
	mlPasses(t, empAPIRow(t, ctx, tx, w.km, fresh, w.kmVenue, w4, onward), "an api first row from W4, after the last lock")
	mlPasses(t, mlExec(t, ctx, tx, w.km, mlActor(w.owner), unitPanelInsert, w.km, fresh, w.kmVenue, nil, w2, w.owner),
		"the panel's first row from W2 (Staff.Add's arm is unchanged)")

	up, _ := opMigrationSections(t, employmentFile)
	up161, _ := opMigrationSections(t, weekLockFile)
	ours := empCreate(t, up, "tappa_hr_unit_assignment_week_is_open")
	const onwardCall = "NEW.department_id, NEW.effective_from, true);"
	if strings.Count(ours, onwardCall) != 1 {
		t.Fatalf("PREMISE: 00167's belt calls tappa_hr_unit_week_open onward %d times, want once", strings.Count(ours, onwardCall))
	}
	for name, mutant := range map[string]string{
		"the arm checks its own week only": strings.Replace(ours, onwardCall, "NEW.department_id, NEW.effective_from, false);", 1),
		"no api arm (00161's body)": strings.Replace(empCreate(t, up161, "tappa_hr_unit_assignment_week_is_open"),
			"CREATE FUNCTION", "CREATE OR REPLACE FUNCTION", 1),
	} {
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
			aiExec(t, ctx, sp, mutant)
			mlPasses(t, empAPIRow(t, ctx, sp, w.km, fresh, w.kmVenue, w2, onward), "MUTANT ("+name+"): the W2 row is written")
		})
	}
}

// TestEmployment00167_TheScopeSetIsOneSet (Kabul 15): op_register_oauth_client registers an app with each new scope and
// still refuses webhooks:manage; its live subset test names the same words the CHECKs do (oauthScopeSet: 00167's eight
// and, since 00173 (M17-44) and 00175 (M17-45), shifts:read and leave:read).
func TestEmployment00167_TheScopeSetIsOneSet(t *testing.T) {
	ctx, tx := opTx(t)
	w := newOAuthWorld(t, ctx, tx)
	hash, _ := opNewSession(t, ctx, tx, w.operator.id, true)
	for _, s := range []string{"employment:read", "employment:write", "manual-records:read"} {
		if err := opExecAs(t, ctx, tx, "tappa_operator", registerOAuthClientSQL, hash, "App "+s, []string{oauthGoodRedirect},
			[]string{"timesheets:read", s}, randHash(t), "tt_cs_live_AbCd"); err != nil {
			t.Errorf("register an app with %s: %v", s, err)
		}
	}
	err := opExecAs(t, ctx, tx, "tappa_operator", registerOAuthClientSQL, hash, "App webhooks", []string{oauthGoodRedirect},
		[]string{"webhooks:manage"}, randHash(t), "tt_cs_live_AbCd")
	opWantClean(t, err, sqlstateInvalidParameter, "op_register_oauth_client: change refused", "register with webhooks:manage")
	var src string
	if err := tx.QueryRow(ctx, `SELECT prosrc FROM pg_proc WHERE proname = 'op_register_oauth_client'`).Scan(&src); err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?s)p_scopes <@ ARRAY\[(.*?)\]`).FindStringSubmatch(src)
	if m == nil {
		t.Fatal("op_register_oauth_client carries no subset test")
	}
	var words []string
	for _, q := range regexp.MustCompile(`'([^']*)'`).FindAllStringSubmatch(m[1], -1) {
		words = append(words, q[1])
	}
	if !slices.Equal(words, oauthScopeSet) {
		t.Errorf("op_register_oauth_client's set is %v, want the CHECKs' %v", words, oauthScopeSet)
	}
}

// TestEmployment00167_OpensWithASecondsLockTimeout (the hot table rule): the Up and the Down open with lock_timeout and
// take every table they alter in their next statement. The Down's one allowed step between them is its runner guard
// (00166's order: a role that cannot lock the tables is told why), and that guard reads the catalog, no table.
func TestEmployment00167_OpensWithASecondsLockTimeout(t *testing.T) {
	up, down := opMigrationSections(t, employmentFile)
	for name, section := range map[string]string{"Up": up, "Down": down} {
		want := 2
		if name == "Down" {
			want = 3
		}
		var stmts []string
		var block []string
		for _, line := range strings.Split(section, "\n")[1:] {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "--") {
				continue
			}
			if block != nil || line == "DO $$" {
				block = append(block, line)
				if line != "$$;" {
					continue
				}
				line, block = strings.Join(block, "\n"), nil
			}
			stmts = append(stmts, line)
			if len(stmts) == want {
				break
			}
		}
		ok := len(stmts) == want && stmts[0] == "SET LOCAL lock_timeout = '1s';" &&
			strings.HasPrefix(stmts[want-1], "LOCK TABLE public.employee_unit_assignments,")
		if ok && name == "Down" {
			guard := stmts[1]
			ok = strings.HasPrefix(guard, "DO $$") && strings.Contains(guard, "rolsuper OR rolbypassrls") &&
				strings.Contains(guard, "'insufficient_privilege'") && !strings.Contains(guard, "public.")
		}
		if !ok {
			t.Errorf("00167's %s opens with %q, want lock_timeout, (the Down's runner guard,) then the one LOCK TABLE", name, stmts)
		}
	}
	got := downTables(down)
	slices.Sort(got)
	got = slices.Compact(got)
	want := []string{"employee_unit_assignments", "oauth_clients", "oauth_codes", "oauth_grants", "oauth_tokens", "operator_audit_log"}
	if !slices.Equal(got, want) {
		t.Errorf("00167's Down names %v, want %v", got, want)
	}
}

// TestEmployment00167_TheDown (Kabul 11, 15): over an api unit row and over a grant carrying a new scope it refuses
// (55000) and changes nothing; as tappa_app it refuses at its runner guard (42501); run, source's set, its DEFAULT, the
// four scope CHECKs and the functions are 00127's, 00104's, 00105's, 00107's and 00161's again, the scope writer, its
// grant and its shape are gone and the audit kinds are 00166's; the Up takes them back. 00173 (M17-44) rewrites the
// four CHECKs and both op_* scope functions on top of 00167's, so the run goes in goose's order: 00173's Down before
// 00167's, 00167's Up and then 00173's after -- and HEAD is compared only once 00173's Up has run. The refusals are
// read at HEAD: 00167's refusal block reads only its own three scopes and stops before anything is changed. Since 00175
// (M17-45) rewrote the same six places on top of 00173's, its Down runs before 00173's and its Up after; since 00176
// (M17-47) did on top of 00175's, its Down runs first and its Up last. Since Q13-S2, 00185 (M16-55, written as 00121)
// replaces op_begin_read, op_read_audit and the kind CHECK on top of 00167's: its Down runs before all of them and its Up
// after.
func TestEmployment00167_TheDown(t *testing.T) {
	ctx, tx := opTx(t)
	up, down := opMigrationSections(t, employmentFile)
	up173, down173 := opMigrationSections(t, shiftsReadFile)
	up175, down175 := opMigrationSections(t, leaveReadFile)
	up176, down176 := opMigrationSections(t, weekLockAPIFile)
	up177, down177 := opMigrationSections(t, shiftsWriteScopeFile)
	up185, down185 := opMigrationSections(t, businessDeletionFile)
	tables := slices.Concat(downTables(down), downTables(down173), downTables(down175), downTables(down176), downTables(down177),
		downTables(down185))
	slices.Sort(tables)
	lockForDowns(t, ctx, tx, slices.Compact(tables))
	aiExec(t, ctx, tx, employmentSetAsideSQL)
	aiExec(t, ctx, tx, shiftsReadSetAsideSQL)
	aiExec(t, ctx, tx, leaveReadSetAsideSQL)
	aiExec(t, ctx, tx, weekLockAPISetAsideSQL)
	aiExec(t, ctx, tx, shiftsWriteScopeSetAsideSQL)
	aiExec(t, ctx, tx, businessDeletionSetAsideSQL)
	state := func() (source, def string) {
		t.Helper()
		source, _ = opConstraint(t, ctx, tx, "employee_unit_assignments", "employee_unit_assignments_source_known")
		if err := tx.QueryRow(ctx, `SELECT pg_get_expr(d.adbin, d.adrelid) FROM pg_attrdef d JOIN pg_attribute a
		                             ON a.attrelid = d.adrelid AND a.attnum = d.adnum
		                             WHERE d.adrelid = 'public.employee_unit_assignments'::regclass AND a.attname = 'source'`).Scan(&def); err != nil {
			t.Fatal(err)
		}
		return source, def
	}
	headSource, headDefault := state()
	if !strings.Contains(headSource, "'api'") || !strings.Contains(headDefault, "tappa.admin_actor_source") {
		t.Fatalf("PREMISE: at HEAD source is %s with DEFAULT %s", headSource, headDefault)
	}

	w := wlNewWorld(t, ctx, tx)
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		aiExec(t, ctx, sp, `INSERT INTO employee_unit_assignments (tenant_id, employee_id, location_id, effective_from, source)
		                    VALUES ($1, $2, $3, $4::date + 7, 'api')`, w.km, w.eOther, w.kmVenue, w.monday)
		opWant(t, opTry(t, ctx, sp, down), "55000", "the Down over an api unit row")
	})
	o := newOAuthWorld(t, ctx, tx)
	for _, s := range []string{"employment:read", "employment:write", "manual-records:read"} {
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
			o.grant(t, ctx, sp, []string{s})
			opWant(t, opTry(t, ctx, sp, down), "55000", "the Down over a grant with "+s)
		})
	}
	if s, d := state(); s != headSource || d != headDefault {
		t.Fatalf("after the refused Downs source is %s with DEFAULT %s, want HEAD's", s, d)
	}
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		err := opAs(t, ctx, sp, "tappa_app", func(app pgx.Tx) error {
			_, err := app.Conn().PgConn().Exec(ctx, down).ReadAll()
			return err
		})
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != sqlstateInsufficientPrivi || !strings.Contains(pg.Message, "migration 00167 Down: the running role") {
			t.Fatalf("the Down as tappa_app answered %v, want 42501 naming 00167's runner guard", err)
		}
	})

	live := func(fn string) string {
		t.Helper()
		var src string
		if err := tx.QueryRow(ctx, `SELECT prosrc FROM pg_proc WHERE proname = $1 AND pronamespace = 'public'::regnamespace`, fn).Scan(&src); err != nil {
			t.Fatal(err)
		}
		return src
	}
	scopes := func() map[string]string {
		t.Helper()
		out := map[string]string{}
		for _, c := range [][2]string{{"oauth_clients", "oauth_clients_allowed_scopes_shape"}, {"oauth_grants", "oauth_grants_scopes_shape"},
			{"oauth_codes", "oauth_codes_scopes_shape"}, {"oauth_tokens", "oauth_tokens_scopes_shape"}} {
			def, valid := opConstraint(t, ctx, tx, c[0], c[1])
			if !valid {
				t.Errorf("%s is not validated", c[1])
			}
			out[c[1]] = def
		}
		return out
	}
	headScopes := scopes()
	headRegister := live("op_register_oauth_client")
	up104, _ := opMigrationSections(t, "00104_create_the_oauth_tables.sql")
	up107, _ := opMigrationSections(t, "00107_register_oauth_clients_from_the_operator.sql")
	up161, _ := opMigrationSections(t, weekLockFile)

	opMustHoldTheTablesLockExclusive(t, ctx, tx)
	aiExec(t, ctx, tx, `ALTER TABLE public.operator_audit_log DISABLE TRIGGER operator_audit_log_append_only;
DELETE FROM public.operator_audit_log WHERE kind IN ('oauth_client_scopes_changed', 'business_deletion_read',
    'business_deletion_approved', 'business_deletion_cancelled', 'business_deletion_renotified');
ALTER TABLE public.operator_audit_log ENABLE TRIGGER operator_audit_log_append_only`)
	opRunSection(t, ctx, tx, down185, "00185's Down")
	opRunSection(t, ctx, tx, down177, "00177's Down")
	opRunSection(t, ctx, tx, down176, "00176's Down")
	opRunSection(t, ctx, tx, down175, "00175's Down")
	opRunSection(t, ctx, tx, down173, "00173's Down")
	opRunSection(t, ctx, tx, down, "00167's Down")
	source, def := state()
	if !strings.Contains(source, "'panel'::text, 'backfill'::text]") || strings.Contains(source, "'api'") || def != "'panel'::text" {
		t.Errorf("after the Down source is %s with DEFAULT %s, want 00127's", source, def)
	}
	for name, d := range scopes() {
		if !strings.Contains(d, "'{timesheets:read,employees:read,employees:write,locations:write,punches:read}'::text[]") {
			t.Errorf("after the Down %s is %s, want 00104's set", name, d)
		}
	}
	if !strings.Contains(up104, "'{timesheets:read,employees:read,employees:write,locations:write,punches:read}'::text[]") {
		t.Error("PREMISE: 00104 names the five-word set")
	}
	if live("op_register_oauth_client") != empBody(t, up107, "op_register_oauth_client") {
		t.Error("after the Down op_register_oauth_client is not 00107's body")
	}
	if live("tappa_hr_unit_assignment_week_is_open") != empBody(t, up161, "tappa_hr_unit_assignment_week_is_open") {
		t.Error("after the Down the unit belt is not 00161's body")
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM pg_proc WHERE proname = 'op_set_oauth_client_scopes'`); n != 0 {
		t.Error("after the Down op_set_oauth_client_scopes is still there")
	}
	if kinds, _ := opConstraint(t, ctx, tx, "operator_audit_log", "operator_audit_log_kind_check"); kinds != opKindCheckDef(opAuditKinds166) {
		t.Errorf("after the Down the audit kinds are %s, want 00166's", kinds)
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM pg_constraint WHERE conname = 'operator_audit_log_oauth_client_scopes_shape'`); n != 0 {
		t.Error("after the Down the scope change's shape is still there")
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) WHERE has_column_privilege('tappa_opdefiner', 'public.oauth_clients', 'allowed_scopes', 'UPDATE')`); n != 0 {
		t.Error("after the Down tappa_opdefiner still updates allowed_scopes")
	}

	// The Up's precondition (00166's way): a kind CHECK or a replaced body that changed after 00166 is 55000 naming
	// the rebase, before anything is written -- source's DEFAULT is still 00127's after each refusal.
	up166, _ := opMigrationSections(t, op00166File)
	for _, c := range []struct{ what, drift string }{
		{"a kind CHECK changed in between", `ALTER TABLE public.operator_audit_log DROP CONSTRAINT operator_audit_log_kind_check;
ALTER TABLE public.operator_audit_log ADD CONSTRAINT operator_audit_log_kind_check CHECK (kind IS NOT NULL) NOT VALID`},
		{"a body changed in between", strings.Replace(empCreate(t, up166, "op_begin_read"), "\nBEGIN\n", "\nBEGIN\n    -- a later migration's edit\n", 1)},
	} {
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
			if !strings.Contains(c.drift, "a later migration") && !strings.Contains(c.drift, "kind IS NOT NULL") {
				t.Fatalf("PREMISE: the drift for %s changes nothing", c.what)
			}
			aiExec(t, ctx, sp, c.drift)
			err := opTry(t, ctx, sp, up)
			var pg *pgconn.PgError
			if !errors.As(err, &pg) || pg.Code != "55000" || !strings.Contains(pg.Message, "migration 00167 (M17-43)") ||
				!strings.Contains(pg.Message, "rebase this file onto it") {
				t.Errorf("the Up over %s answered %v, want 55000 naming 00167's precondition", c.what, err)
			}
			if _, d := state(); d != "'panel'::text" {
				t.Errorf("after the refused Up over %s source's DEFAULT is %s, want 00127's", c.what, d)
			}
		})
	}

	opRunSection(t, ctx, tx, up, "00167's Up again")
	if s, d := state(); s != headSource || d != headDefault {
		t.Errorf("after the Up source is %s with DEFAULT %s, want HEAD's", s, d)
	}
	for name, d := range scopes() {
		if !strings.Contains(d, employmentSet) || strings.Contains(d, "shifts:read") {
			t.Errorf("after 00167's Up %s is %s, want 00167's set", name, d)
		}
	}
	if !strings.Contains(up, employmentSet) {
		t.Error("PREMISE: 00167 names the eight-word set")
	}
	if live("op_register_oauth_client") != empBody(t, up, "op_register_oauth_client") ||
		live("tappa_hr_unit_assignment_week_is_open") != empBody(t, up, "tappa_hr_unit_assignment_week_is_open") {
		t.Error("after the Up a function is not 00167's body")
	}
	opRunSection(t, ctx, tx, up173, "00173's Up again")
	opRunSection(t, ctx, tx, up175, "00175's Up again")
	opRunSection(t, ctx, tx, up176, "00176's Up again")
	opRunSection(t, ctx, tx, up177, "00177's Up again")
	opRunSection(t, ctx, tx, up185, "00185's Up again")
	if got := scopes(); !maps.Equal(got, headScopes) {
		t.Errorf("after the Ups the scope CHECKs are %v, want HEAD's %v", got, headScopes)
	}
	if live("op_register_oauth_client") != headRegister {
		t.Error("after the Ups op_register_oauth_client is not HEAD's body")
	}
}

// ------------------------------------------------------------------------------- S4: an app's scopes change --

// empScopes reads an app's allowed set as the owner.
func empScopes(t *testing.T, ctx context.Context, tx pgx.Tx, client uuid.UUID) []string {
	t.Helper()
	var s []string
	if err := tx.QueryRow(ctx, `SELECT allowed_scopes FROM oauth_clients WHERE id = $1`, client).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

// empTokenScopes is what /v1's resolver answers for an access token: its scopes as resolve_oauth_token_by_hash gives
// them, read as tappa_app (the product's caller).
func empTokenScopes(t *testing.T, ctx context.Context, tx pgx.Tx, w oauthWorld, access uuid.UUID) []string {
	t.Helper()
	var hash string
	if err := tx.QueryRow(ctx, `SELECT token_hash FROM oauth_tokens WHERE id = $1`, access).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	var scopes []string
	if err := oauthAs(t, ctx, tx, w.tenant, func(_ *store.Queries, sp pgx.Tx) error {
		return sp.QueryRow(ctx, `SELECT token_scopes FROM resolve_oauth_token_by_hash($1)`, hash).Scan(&scopes)
	}); err != nil {
		t.Fatal(err)
	}
	return scopes
}

// empScopeRows counts the operator's 'oauth_client_scopes_changed' rows naming client.
func empScopeRows(t *testing.T, ctx context.Context, tx pgx.Tx, client uuid.UUID) int64 {
	t.Helper()
	return opInt(t, ctx, tx, `SELECT count(*) FROM operator_audit_log WHERE kind = 'oauth_client_scopes_changed' AND detail ->> 'client_id' = $1`,
		client.String())
}

// TestEmployment00167_AnAppsScopesWidenWithoutWidenAGrant (S4): op_set_oauth_client_scopes replaces the app's allowed
// set, sorted and without repeats, and writes the operator's row with the sets before and after; the app's grant and
// its token keep exactly their scopes (no grant widens). A disabled app and an id that names no app are not changed
// and still get their row, with before null (the answer tells nothing, ADR 0021 §2 v 7).
func TestEmployment00167_AnAppsScopesWidenWithoutWidenAGrant(t *testing.T) {
	ctx, tx := opTx(t)
	w := newOAuthWorld(t, ctx, tx)
	grant, _, access := w.grant(t, ctx, tx, []string{"timesheets:read"})
	hash, _ := opNewSession(t, ctx, tx, w.operator.id, true)
	set := func(client uuid.UUID, scopes []string) error {
		return opExecAs(t, ctx, tx, "tappa_operator", setOAuthClientScopesSQL, hash, client, scopes)
	}
	before := empScopes(t, ctx, tx, w.client)
	if err := set(w.client, []string{"timesheets:read", "employment:write", "employment:read", "employment:write", "employees:read"}); err != nil {
		t.Fatalf("widen the app: %v", err)
	}
	want := []string{"employees:read", "employment:read", "employment:write", "timesheets:read"}
	if got := empScopes(t, ctx, tx, w.client); !slices.Equal(got, want) {
		t.Errorf("the app's set is %v, want %v", got, want)
	}
	var detail map[string]any
	if err := tx.QueryRow(ctx, `SELECT detail FROM operator_audit_log WHERE kind = 'oauth_client_scopes_changed' AND detail ->> 'client_id' = $1
	                            AND session_id IS NOT NULL AND actor_admin_id = $2 AND target_tenant_id IS NULL`, w.client.String(), w.operator.id).Scan(&detail); err != nil {
		t.Fatalf("the operator's row: %v", err)
	}
	asWords := func(v any) []string {
		var out []string
		for _, x := range v.([]any) {
			out = append(out, x.(string))
		}
		return out
	}
	if !slices.Equal(asWords(detail["before"]), before) || !slices.Equal(asWords(detail["after"]), want) || len(detail) != 3 {
		t.Errorf("the row's detail is %v, want the app, %v before and %v after", detail, before, want)
	}
	var grantScopes []string
	if err := tx.QueryRow(ctx, `SELECT scopes FROM oauth_grants WHERE id = $1`, grant).Scan(&grantScopes); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(grantScopes, []string{"timesheets:read"}) {
		t.Errorf("the grant's scopes are %v after the widening, want its own [timesheets:read]", grantScopes)
	}
	if got := empTokenScopes(t, ctx, tx, w, access); !slices.Equal(got, []string{"timesheets:read"}) {
		t.Errorf("the old token resolves %v after the widening, want its own [timesheets:read]", got)
	}

	aiExec(t, ctx, tx, `UPDATE oauth_clients SET disabled_at = clock_timestamp() WHERE id = $1`, w.client)
	if err := set(w.client, []string{"timesheets:read"}); err != nil {
		t.Fatalf("the call on a disabled app: %v", err)
	}
	nobody := uuid.New()
	if err := set(nobody, []string{"timesheets:read"}); err != nil {
		t.Fatalf("the call on an id that names no app: %v", err)
	}
	if got := empScopes(t, ctx, tx, w.client); !slices.Equal(got, want) {
		t.Errorf("a disabled app's set changed to %v", got)
	}
	for _, c := range []uuid.UUID{w.client, nobody} {
		if n := opInt(t, ctx, tx, `SELECT count(*) FROM operator_audit_log WHERE kind = 'oauth_client_scopes_changed'
		                            AND detail ->> 'client_id' = $1 AND detail -> 'before' = 'null'::jsonb`, c.String()); n != 1 {
			t.Errorf("%d rows with before null for %s, want 1", n, c)
		}
	}
}

// TestEmployment00167_ANarrowingIsRefusedOnAnOldTokenAtOnce (S4): a token granted timesheets:read and employees:read
// resolves both; the app narrowed to timesheets:read, the same token resolves timesheets:read alone on the next read,
// and narrowed past every scope it carries it resolves none (internal/oauth refuses an empty set). The grant's row is
// not written. MUTANT: 00105's resolver (the token's own scopes) still answers employees:read after the narrowing.
func TestEmployment00167_ANarrowingIsRefusedOnAnOldTokenAtOnce(t *testing.T) {
	ctx, tx := opTx(t)
	w := newOAuthWorld(t, ctx, tx)
	grant, _, access := w.grant(t, ctx, tx, []string{"employees:read", "timesheets:read"})
	hash, _ := opNewSession(t, ctx, tx, w.operator.id, true)
	if got := empTokenScopes(t, ctx, tx, w, access); !slices.Equal(got, []string{"employees:read", "timesheets:read"}) {
		t.Fatalf("PREMISE: the token resolves %v", got)
	}
	if err := opExecAs(t, ctx, tx, "tappa_operator", setOAuthClientScopesSQL, hash, w.client, []string{"timesheets:read"}); err != nil {
		t.Fatalf("narrow the app: %v", err)
	}
	if got := empTokenScopes(t, ctx, tx, w, access); !slices.Equal(got, []string{"timesheets:read"}) {
		t.Errorf("after the narrowing the old token resolves %v, want [timesheets:read]", got)
	}
	up105, _ := opMigrationSections(t, "00105_resolve_the_oauth_credentials.sql")
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		aiExec(t, ctx, sp, strings.Replace(empCreate(t, up105, "resolve_oauth_token_by_hash"), "CREATE FUNCTION", "CREATE OR REPLACE FUNCTION", 1))
		if got := empTokenScopes(t, ctx, sp, w, access); !slices.Contains(got, "employees:read") {
			t.Errorf("MUTANT (00105's resolver): the narrowed token resolves %v -- the cut is not what refuses it", got)
		}
	})
	if err := opExecAs(t, ctx, tx, "tappa_operator", setOAuthClientScopesSQL, hash, w.client, []string{"punches:read"}); err != nil {
		t.Fatalf("narrow the app past the token: %v", err)
	}
	if got := empTokenScopes(t, ctx, tx, w, access); got == nil || len(got) != 0 {
		t.Errorf("narrowed past every scope, the token resolves %v, want an empty set", got)
	}
	var grantScopes []string
	if err := tx.QueryRow(ctx, `SELECT scopes FROM oauth_grants WHERE id = $1`, grant).Scan(&grantScopes); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(grantScopes, []string{"employees:read", "timesheets:read"}) {
		t.Errorf("the grant's row was written: %v", grantScopes)
	}
}

// TestEmployment00167_TheScopeWriterRefusesOutsideTheSetAndOtherCallers (S4): a word outside the closed set
// (webhooks:manage, a word never named), a NULL word, an empty set, no set and no app are one constant 22023 and
// write nothing -- no app change, no operator row; tappa_app, tappa_resolver and PUBLIC cannot execute it (42501),
// tappa_operator alone can. MUTANTS: with the function's subset test and the table's CHECK gone, webhooks:manage is
// written -- the refusal above is theirs; with EXECUTE granted to tappa_app, its call is no longer 42501.
func TestEmployment00167_TheScopeWriterRefusesOutsideTheSetAndOtherCallers(t *testing.T) {
	ctx, tx := opTx(t)
	w := newOAuthWorld(t, ctx, tx)
	hash, _ := opNewSession(t, ctx, tx, w.operator.id, true)
	before := empScopes(t, ctx, tx, w.client)
	for _, c := range []struct {
		what   string
		client any
		scopes any
	}{
		{"webhooks:manage", w.client, []string{"timesheets:read", "webhooks:manage"}},
		{"a word never named", w.client, []string{"employment:delete"}},
		{"a NULL word", w.client, []*string{nil}},
		{"an empty set", w.client, []string{}},
		{"no set", w.client, nil},
		{"no app", nil, []string{"timesheets:read"}},
	} {
		err := opExecAs(t, ctx, tx, "tappa_operator", setOAuthClientScopesSQL, hash, c.client, c.scopes)
		opWantClean(t, err, sqlstateInvalidParameter, "op_set_oauth_client_scopes: change refused", "set scopes with "+c.what)
	}
	if got := empScopes(t, ctx, tx, w.client); !slices.Equal(got, before) || empScopeRows(t, ctx, tx, w.client) != 0 {
		t.Errorf("a refused call changed the app (%v, want %v) or wrote a row", got, before)
	}
	for _, role := range []string{"tappa_app", "tappa_resolver", "public"} {
		var can bool
		if err := tx.QueryRow(ctx, `SELECT has_function_privilege($1, 'public.op_set_oauth_client_scopes(text, uuid, text[])', 'EXECUTE')`, role).Scan(&can); err != nil {
			t.Fatal(err)
		}
		if can {
			t.Errorf("%s may execute op_set_oauth_client_scopes", role)
		}
	}
	opWant(t, opExecAs(t, ctx, tx, "tappa_app", setOAuthClientScopesSQL, hash, w.client, []string{"timesheets:read"}),
		sqlstateInsufficientPrivi, "tappa_app calling op_set_oauth_client_scopes")

	up, _ := opMigrationSections(t, employmentFile)
	const subset = `OR NOT (p_scopes <@ ARRAY['timesheets:read', 'employees:read', 'employees:write', 'locations:write',
                                          'punches:read', 'employment:read', 'employment:write',
                                          'manual-records:read'])`
	fn := empCreate(t, up, "op_set_oauth_client_scopes")
	if strings.Count(fn, subset) != 1 {
		t.Fatal("PREMISE: op_set_oauth_client_scopes carries its subset test once")
	}
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		aiExec(t, ctx, sp, `ALTER TABLE oauth_clients DROP CONSTRAINT oauth_clients_allowed_scopes_shape`)
		aiExec(t, ctx, sp, strings.Replace(strings.Replace(fn, subset, "OR false", 1), "CREATE FUNCTION", "CREATE OR REPLACE FUNCTION", 1))
		if err := opExecAs(t, ctx, sp, "tappa_operator", setOAuthClientScopesSQL, hash, w.client, []string{"webhooks:manage"}); err != nil {
			t.Fatalf("MUTANT (no subset test, no CHECK): %v", err)
		}
		if got := empScopes(t, ctx, sp, w.client); !slices.Equal(got, []string{"webhooks:manage"}) {
			t.Errorf("MUTANT (no subset test, no CHECK): the app holds %v, want webhooks:manage written", got)
		}
	})
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		aiExec(t, ctx, sp, `GRANT EXECUTE ON FUNCTION public.op_set_oauth_client_scopes(text, uuid, text[]) TO tappa_app`)
		err := opExecAs(t, ctx, sp, "tappa_app", setOAuthClientScopesSQL, hash, w.client, []string{"timesheets:read"})
		var pg *pgconn.PgError
		if errors.As(err, &pg) && pg.Code == sqlstateInsufficientPrivi && strings.Contains(pg.Message, "permission denied for function") {
			t.Errorf("MUTANT (EXECUTE to tappa_app): the call is still refused for its privilege: %v", err)
		}
	})
}

// TestEmployment00167_TheOperatorBodiesAre00166sWithTheirEdits: op_begin_read and op_read_audit are 00166's Up bodies,
// op_register_oauth_client 00107's and resolve_oauth_token_by_hash 00105's, with exactly 00167's edits; 00167's Down gives each
// base body back verbatim; the live bodies are the newest migration's. Since 00173 (M17-44) op_register_oauth_client's
// newest was 00173's, and since 00175 (M17-45) it is 00175's, which TestLeaveRead00175_TheBodiesAre00173sWithTheOneEdit
// holds to 00173's plus its one edit; resolve_oauth_token_by_hash is still 00167's, and since Q13-S2 op_begin_read's and
// op_read_audit's newest is 00185's (M16-55), which TestBusinessDeletion_TheOperatorBodiesAre00167sWithTheirEdits holds to
// 00167's plus its edits.
func TestEmployment00167_TheOperatorBodiesAre00166sWithTheirEdits(t *testing.T) {
	ctx, tx := opTx(t)
	up, down := opMigrationSections(t, employmentFile)
	up107, _ := opMigrationSections(t, "00107_register_oauth_clients_from_the_operator.sql")
	up166, _ := opMigrationSections(t, op00166File)
	up105, _ := opMigrationSections(t, "00105_resolve_the_oauth_credentials.sql")
	const k = "'oauth_client_scopes_changed'"
	for fn, c := range map[string]struct {
		base  string
		edits [][2]string
	}{
		"op_begin_read": {up166, [][2]string{{
			"                                                   'feed_corrections_closed') THEN",
			"                                                   'feed_corrections_closed',\n                                                   " + k + ") THEN"}}},
		"op_read_audit": {up166, [][2]string{
			{"                                                            'feed_corrections_closed')\n",
				"                                                            'feed_corrections_closed',\n                                                            " + k + ")\n"},
			{"                       ELSE p.target_scope IS NULL AND p.detail = '{}'::jsonb",
				"                       WHEN p.kind = 'oauth_client_scopes_changed' THEN\n" +
					"                            p.target_scope IS NULL\n" +
					"                            AND p.detail ?& ARRAY['after', 'before', 'client_id']\n" +
					"                            AND (p.detail - 'after' - 'before' - 'client_id') = '{}'::jsonb\n" +
					"                            AND jsonb_typeof(p.detail -> 'client_id') = 'string'\n" +
					"                            AND (p.detail ->> 'client_id') ~ '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$'\n" +
					"                            AND jsonb_typeof(p.detail -> 'before') IN ('array', 'null')\n" +
					"                            AND jsonb_typeof(p.detail -> 'after') = 'array'\n" +
					"                       ELSE p.target_scope IS NULL AND p.detail = '{}'::jsonb"}}},
		"op_register_oauth_client": {up107, [][2]string{{
			"                                          'punches:read'])",
			"                                          'punches:read', 'employment:read', 'employment:write',\n                                          'manual-records:read'])"}}},
		"resolve_oauth_token_by_hash": {up105, [][2]string{{
			"    SELECT k.tenant_id, k.id, k.kind, k.grant_id, g.client_id, k.scopes, k.expires_at, k.used_at,",
			"    SELECT k.tenant_id, k.id, k.kind, k.grant_id, g.client_id,\n" +
				"           CASE WHEN k.scopes IS NULL THEN NULL\n" +
				"                ELSE ARRAY(SELECT s.v FROM unnest(k.scopes) WITH ORDINALITY AS s(v, n)\n" +
				"                            WHERE s.v = ANY (c.allowed_scopes) ORDER BY s.n) END,\n" +
				"           k.expires_at, k.used_at,"}}},
	} {
		ours, base := empBody(t, up, fn), empBody(t, c.base, fn)
		if undone, missing := opUndo(ours, c.edits); len(missing) > 0 || undone != base {
			t.Errorf("00167's %s is not its base body with its edits (edits not held exactly once: %v)", fn, missing)
		}
		if empBody(t, down, fn) != base {
			t.Errorf("00167's Down does not give %s back verbatim", fn)
		}
		var live string
		if err := tx.QueryRow(ctx, `SELECT prosrc FROM pg_proc WHERE proname = $1 AND pronamespace = 'public'::regnamespace`, fn).Scan(&live); err != nil {
			t.Fatal(err)
		}
		if live != opNewestUpBody(t, fn) {
			t.Errorf("the live %s is not its newest migration's body", fn)
		}
	}
}

// TestEmployment00167_TheUpRefusesAStandingMarker (00126's rule; the M17-43 audit's LOW finding): source's DEFAULT reads
// tappa.admin_actor_source, so the Up repeats 00126's pg_db_role_setting guard for both actor markers, before the
// DEFAULT is set. A role default naming the marker would make every session a standing /v1 writer.
func TestEmployment00167_TheUpRefusesAStandingMarker(t *testing.T) {
	up, _ := opMigrationSections(t, employmentFile)
	g, d := strings.Index(up, "pg_catalog.pg_db_role_setting"), strings.Index(up, "ALTER COLUMN source SET DEFAULT")
	if g < 0 || d < 0 || g > d || !strings.Contains(up[g:d], "IN ('tappa.admin_actor', 'tappa.admin_actor_source')") ||
		!strings.Contains(up[g:d], "object_not_in_prerequisite_state") {
		t.Errorf("00167's Up does not refuse a role or database default naming an actor marker before source's DEFAULT (%d, %d)", g, d)
	}
}
