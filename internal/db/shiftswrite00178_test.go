package db

// shiftswrite00178_test.go -- M17-44b's migration 00178 on real Postgres (USER 2026-12-26: yes -- S1 (a)). A plan
// or log row carries its source ('panel' | 'api') from the /v1 runner's transaction-local marker, and created_by is NULL
// exactly when the source is 'api'; the actor belt narrows to the panel rows (the shift_templates arm stays 00142's);
// the closure's belt refuses a panel slice at a business connected to its RMS and an API plan or log row at one that is
// not. The Down refuses while a row is 'api' (55000) and refuses tappa_app at its runner guard (42501); otherwise it
// gives 00142's belt back byte for byte, and the Up takes HEAD's again -- over an empty and over a populated plan.
//
// GOOSE ORDER (the file's own header names it): 00176 and 00177 are reserved below 00178 and are not in this branch yet;
// no local or shared dev database takes 00178 before them. CI's database is fresh on every run.

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	shiftsWriteFile = "00178_take_the_plan_from_the_connected_system.sql"
	// shiftsWriteMigration is 00178's number: its Down refuses while a plan or log row is 'api', and the /v1 plan
	// write's tests commit such rows -- the walks set them aside first (aiLaterMigrations).
	shiftsWriteMigration = 178
	// shiftsWriteActor142Digest is md5(prosrc) of shift_plan_names_the_actor as 00142 wrote it -- the Up's guard and
	// what the Down gives back.
	shiftsWriteActor142Digest = "93da5760e4205a067e3d85a5fa0acc6e"
	// shiftsWriteClosure is the closure belt's function, the constraint name its three refusals carry.
	shiftsWriteClosure = "shift_plan_follows_the_connection"
)

// shiftsWriteActorArm is 00178's one edit to 00142's actor body, inserted right after its tappa_app-only return.
const shiftsWriteActorArm = "    -- 00178 (M17-44b): the actor rule is the panel rows' alone. A plan or log row the /v1 runner wrote is 'api' and\n" +
	"    -- names no writer (the source CHECK pairs them); shift_templates has no source and its arm is 00142's.\n" +
	"    IF TG_RELID <> 'public.shift_templates'::pg_catalog.regclass THEN\n" +
	"        IF NEW.source <> 'panel' THEN\n" +
	"            RETURN NULL;\n" +
	"        END IF;\n" +
	"    END IF;\n"

// shiftsWriteSetAsideSQL lifts 00178's Down refusal inside a walk's transaction: every 'api' row of the plan and the
// log. Both are append-only for every role (tappa_forbid_mutation), so the triggers are set aside for the statements
// (the keys' triggers with them -- a panel 'removed' child may name an api slice); the rollback brings the rows back.
const shiftsWriteSetAsideSQL = `SET LOCAL session_replication_role = replica;
DELETE FROM public.shift_log WHERE source = 'api';
DELETE FROM public.planned_shifts WHERE source = 'api';
SET LOCAL session_replication_role = origin;`

// shiftsWriteFireDeferred fires, inside the test's transaction, the plan's three deferred belts as a commit would: an
// ALTER TABLE refuses a table with pending trigger events (55006 -- 00174's populated test measured it in CI).
const shiftsWriteFireDeferred = `SET CONSTRAINTS planned_shifts_carry_a_created_entry, planned_shifts_week_is_still_open,
                                shift_log_week_is_still_open IMMEDIATE`

// shiftsWriteAPI runs fn as tappa_app in tenant's context inside a transaction the /v1 runner marked ('api'), with no
// admin actor -- as internal/apikey's Writes runs a route's work.
func shiftsWriteAPI(t *testing.T, ctx context.Context, tx pgx.Tx, tenant uuid.UUID, fn func(app pgx.Tx) error) error {
	t.Helper()
	return aiApp(t, ctx, tx, tenant, func(app pgx.Tx) error {
		if _, err := app.Exec(ctx, `SELECT set_config('tappa.admin_actor_source', 'api', true)`); err != nil {
			return err
		}
		err := fn(app)
		if _, rerr := app.Exec(ctx, `SELECT set_config('tappa.admin_actor_source', '', true)`); rerr != nil && err == nil {
			err = rerr
		}
		return err
	})
}

// shiftsWriteAPIWrite is one replace write as the /v1 plan write sends it: the parent entry, the slice on day and its
// 'created' child, none naming a writer.
func shiftsWriteAPIWrite(ctx context.Context, q pgx.Tx, tenant, employee, loc uuid.UUID, day string) (parent, shift uuid.UUID, err error) {
	if err = q.QueryRow(ctx, planParentSQL, tenant, loc, nil, nil).Scan(&parent); err != nil {
		return
	}
	if err = q.QueryRow(ctx, planRowSQL, tenant, employee, loc, nil, day, nil).Scan(&shift); err != nil {
		return
	}
	_, err = q.Exec(ctx, planChildSQL, tenant, parent, "created", loc, nil, shift, nil)
	return
}

// shiftsWriteConnect sets the business's RMS mark (00166's rms_connected_at) as the owner, inside the test's
// transaction: on marks it, off clears it.
func shiftsWriteConnect(t *testing.T, ctx context.Context, tx pgx.Tx, tenant uuid.UUID, on bool) {
	t.Helper()
	aiExec(t, ctx, tx, `UPDATE public.tenants SET rms_connected_at = CASE WHEN $2::boolean THEN clock_timestamp() END WHERE id = $1`, tenant, on)
}

// shiftsWriteWantClosure fails unless err is the closure belt's refusal (42501 naming its function) with sentence.
func shiftsWriteWantClosure(t *testing.T, err error, sentence, what string) {
	t.Helper()
	opWant(t, err, sqlstateInsufficientPrivi, what)
	var pg *pgconn.PgError
	if errors.As(err, &pg) && (pg.ConstraintName != shiftsWriteClosure || !strings.Contains(pg.Message, sentence)) {
		t.Fatalf("%s: refused by %q with %q, want %s with %q", what, pg.ConstraintName, pg.Message, shiftsWriteClosure, sentence)
	}
}

// shiftsWriteBody is fn's body in file's Up (the text between AS $$ and $$;), the last definition if there are more.
func shiftsWriteBody(t *testing.T, file, fn string) string {
	t.Helper()
	up, _ := opMigrationSections(t, file)
	re := regexp.MustCompile(`(?s)CREATE (?:OR REPLACE )?FUNCTION public\.` + regexp.QuoteMeta(fn) + `\(.*?\nAS \$\$(.*?)\$\$;`)
	all := re.FindAllStringSubmatch(up, -1)
	if len(all) == 0 {
		t.Fatalf("%s's Up does not define %s", file, fn)
	}
	return all[len(all)-1][1]
}

// shiftsWriteState is what 00178 changes, as one text: the two tables' columns (type, NOT NULL, DEFAULT) and column
// grants, their constraints (with validity) and triggers, and the two functions' digests and grants.
func shiftsWriteState(t *testing.T, ctx context.Context, q opQuerier) string {
	t.Helper()
	return fvStr(t, ctx, q, `
	WITH rels AS (SELECT unnest(ARRAY['public.planned_shifts'::regclass, 'public.shift_log'::regclass]) AS oid)
	SELECT concat_ws(E'\n',
	  (SELECT string_agg(a.attrelid::regclass::text || '.' || a.attname || ' ' || format_type(a.atttypid, a.atttypmod)
	                     || ' nn=' || a.attnotnull::text || ' def=' || coalesce(pg_get_expr(d.adbin, d.adrelid), '-')
	                     || ' acl=' || coalesce(array_to_string(a.attacl, ','), '-'), E'\n' ORDER BY a.attrelid::regclass::text, a.attnum)
	     FROM pg_attribute AS a LEFT JOIN pg_attrdef AS d ON d.adrelid = a.attrelid AND d.adnum = a.attnum
	    WHERE a.attrelid IN (SELECT oid FROM rels) AND a.attnum > 0 AND NOT a.attisdropped),
	  (SELECT string_agg(c.conrelid::regclass::text || ' ' || c.conname || ' ' || pg_get_constraintdef(c.oid) || ' valid=' || c.convalidated::text,
	                     E'\n' ORDER BY c.conrelid::regclass::text, c.conname)
	     FROM pg_constraint AS c WHERE c.conrelid IN (SELECT oid FROM rels)),
	  (SELECT string_agg(pg_get_triggerdef(g.oid), E'\n' ORDER BY g.tgrelid::regclass::text, g.tgname)
	     FROM pg_trigger AS g WHERE g.tgrelid IN (SELECT oid FROM rels) AND NOT g.tgisinternal),
	  (SELECT string_agg(p.proname || ' ' || md5(p.prosrc) || ' acl=' || coalesce(array_to_string(p.proacl, ','), '-'), E'\n' ORDER BY p.proname)
	     FROM pg_proc AS p WHERE p.pronamespace = 'public'::regnamespace
	      AND p.proname IN ('shift_plan_names_the_actor', 'shift_plan_follows_the_connection')))`)
}

// TestShiftsWrite00178_OpensWithASecondsLockTimeout (D3): the Up opens with lock_timeout and then the one LOCK TABLE of
// both tables; the Down with lock_timeout, its runner guard (no table read) and the same LOCK TABLE. The Down names
// those two tables alone. The standing-marker guard and the digest guard come before anything is changed.
func TestShiftsWrite00178_OpensWithASecondsLockTimeout(t *testing.T) {
	up, down := opMigrationSections(t, shiftsWriteFile)
	for name, section := range map[string]string{"Up": up, "Down": down} {
		want := 2
		if name == "Down" {
			want = 3
		}
		var stmts, block []string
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
			stmts[want-1] == "LOCK TABLE public.planned_shifts, public.shift_log IN ACCESS EXCLUSIVE MODE;"
		if ok && name == "Down" {
			guard := stmts[1]
			ok = strings.HasPrefix(guard, "DO $$") && strings.Contains(guard, "rolsuper OR rolbypassrls") &&
				strings.Contains(guard, "'insufficient_privilege'") && !strings.Contains(guard, "public.")
		}
		if !ok {
			t.Errorf("00178's %s opens with %q, want lock_timeout, (the Down's runner guard,) then the one LOCK TABLE", name, stmts)
		}
	}
	got := downTables(down)
	slices.Sort(got)
	if got = slices.Compact(got); !slices.Equal(got, []string{"planned_shifts", "shift_log"}) {
		t.Errorf("00178's Down names %v, want planned_shifts and shift_log", got)
	}
	first := strings.Index(up, "ALTER TABLE")
	for _, guard := range []string{"IN ('tappa.admin_actor', 'tappa.admin_actor_source')", "IS DISTINCT FROM '" + shiftsWriteActor142Digest + "'"} {
		if g := strings.Index(up, guard); g < 0 || first < 0 || g > first {
			t.Errorf("00178's Up does not carry %q before its first change (%d, %d)", guard, g, first)
		}
	}
}

// TestShiftsWrite00178_TheColumnsAndTheBelts (choice 4; Kabul 5): at HEAD both tables carry source, NOT NULL, with the
// marker's DEFAULT; the two CHECKs of each are VALID; created_by is nullable; tappa_app reads source and writes it in
// no verb. The live actor belt is 00178's body, which is 00142's with the one arm inserted and nothing else changed;
// the closure belt is INVOKER, EXECUTE in its owner alone.
func TestShiftsWrite00178_TheColumnsAndTheBelts(t *testing.T) {
	ctx, tx := opTx(t)
	for _, tb := range []string{"planned_shifts", "shift_log"} {
		var def string
		var notNull bool
		if err := tx.QueryRow(ctx, `SELECT coalesce(pg_get_expr(d.adbin, d.adrelid), ''), a.attnotnull FROM pg_attribute AS a
		                             LEFT JOIN pg_attrdef AS d ON d.adrelid = a.attrelid AND d.adnum = a.attnum
		                             WHERE a.attrelid = ('public.' || $1)::regclass AND a.attname = 'source' AND NOT a.attisdropped`, tb).Scan(&def, &notNull); err != nil {
			t.Fatalf("%s.source: %v", tb, err)
		}
		if !notNull || !strings.Contains(def, "current_setting('tappa.admin_actor_source'::text, true)") || !strings.Contains(def, "'api'") || !strings.Contains(def, "'panel'") {
			t.Errorf("%s.source: NOT NULL=%v DEFAULT %s, want NOT NULL with the marker's CASE", tb, notNull, def)
		}
		for name, want := range map[string]string{
			tb + "_source_known":             "CHECK ((source = ANY (ARRAY['panel'::text, 'api'::text])))",
			tb + "_panel_rows_name_a_writer": "CHECK (((source = 'panel'::text) = (created_by IS NOT NULL)))",
		} {
			if got, valid := opConstraint(t, ctx, tx, tb, name); got != want || !valid {
				t.Errorf("%s.%s is %s (valid=%v), want %s VALID", tb, name, got, valid, want)
			}
		}
		if opInt(t, ctx, tx, `SELECT count(*) FROM pg_attribute WHERE attrelid = ('public.' || $1)::regclass AND attname = 'created_by' AND attnotnull`, tb) != 0 {
			t.Errorf("%s.created_by is still NOT NULL; the CHECK says when a writer is named", tb)
		}
		var sel, ins, upd bool
		if err := tx.QueryRow(ctx, `SELECT has_column_privilege('tappa_app', ('public.' || $1)::regclass, 'source', 'SELECT'),
		                                    has_column_privilege('tappa_app', ('public.' || $1)::regclass, 'source', 'INSERT'),
		                                    has_column_privilege('tappa_app', ('public.' || $1)::regclass, 'source', 'UPDATE')`, tb).Scan(&sel, &ins, &upd); err != nil {
			t.Fatal(err)
		}
		if !sel || ins || upd {
			t.Errorf("tappa_app on %s.source: SELECT=%v INSERT=%v UPDATE=%v, want SELECT alone", tb, sel, ins, upd)
		}
	}

	body142 := shiftsWriteBody(t, shiftPlanFile, "shift_plan_names_the_actor")
	body178 := shiftsWriteBody(t, shiftsWriteFile, "shift_plan_names_the_actor")
	if fvStr(t, ctx, tx, `SELECT md5($1)`, body142) != shiftsWriteActor142Digest {
		t.Fatalf("PREMISE: 00142's actor body is not the digest 00178's Up guards on")
	}
	if strings.Count(body178, shiftsWriteActorArm) != 1 || strings.Replace(body178, shiftsWriteActorArm, "", 1) != body142 {
		t.Errorf("00178's actor body is not 00142's with the one arm inserted:\n%s", body178)
	}
	if live := fvStr(t, ctx, tx, `SELECT prosrc FROM pg_proc WHERE oid = 'public.shift_plan_names_the_actor()'::regprocedure`); live != body178 {
		t.Errorf("the live actor belt is not 00178's body")
	}
	if live := fvStr(t, ctx, tx, `SELECT prosrc FROM pg_proc WHERE oid = 'public.shift_plan_follows_the_connection()'::regprocedure`); live != shiftsWriteBody(t, shiftsWriteFile, shiftsWriteClosure) {
		t.Errorf("the live closure belt is not 00178's body")
	}
}

// TestShiftsWrite00178_TheBeltsWithoutTheGoGate (Kabul 5, 6): direct INSERTs in a tappa_app session, each refusal with
// its CONTROL. The writer: a marked transaction cannot write a row naming an admin and an unmarked one cannot write a
// writer-less row (the CHECK); nobody writes source by hand (no grant). The closure: at a business that is not
// connected an API plan or log row is refused, and the panel's write is today's; at a connected business the API's
// write passes with no writer, a panel slice is refused and a panel log entry passes. The owner -- whom neither belt
// binds -- writes a panel slice at the connected business.
func TestShiftsWrite00178_TheBeltsWithoutTheGoGate(t *testing.T) {
	ctx, tx := opTx(t)
	w := planNewWorld(t, ctx, tx)
	day := planWeek(t, 2).Monday().String()

	// --- not connected ---
	if err := planApp(t, ctx, tx, w.tenant, w.owner, func(app pgx.Tx) error {
		_, _, err := planWrite(ctx, app, w.tenant, w.employee, w.venue, nil, day, w.owner)
		return err
	}); err != nil {
		t.Fatalf("CONTROL: the panel's write at a business that is not connected: %v", err)
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM planned_shifts WHERE tenant_id = $1 AND source = 'panel' AND created_by = $2`, w.tenant, w.owner); n != 1 {
		t.Errorf("CONTROL: the panel's slice is %d rows of source 'panel' naming the owner, want 1", n)
	}
	shiftsWriteWantClosure(t, shiftsWriteAPI(t, ctx, tx, w.tenant, func(app pgx.Tx) error {
		_, err := app.Exec(ctx, planParentSQL, w.tenant, w.venue, nil, nil)
		return err
	}), "needs a business with a connected system", "an API log entry at a business that is not connected")
	shiftsWriteWantClosure(t, shiftsWriteAPI(t, ctx, tx, w.tenant, func(app pgx.Tx) error {
		_, err := app.Exec(ctx, planRowSQL, w.tenant, w.employee, w.venue, nil, day, nil)
		return err
	}), "needs a business with a connected system", "an API slice at a business that is not connected")

	// --- the writer, either way ---
	opWantConstraint(t, shiftsWriteAPI(t, ctx, tx, w.tenant, func(app pgx.Tx) error {
		_, err := app.Exec(ctx, planParentSQL, w.tenant, w.venue, nil, w.owner)
		return err
	}), "shift_log_panel_rows_name_a_writer", "a marked transaction naming an admin as the writer")
	opWantConstraint(t, planAppExec(t, ctx, tx, w.tenant, w.owner, planRowSQL, w.tenant, w.employee, w.venue, nil, day, nil),
		"planned_shifts_panel_rows_name_a_writer", "an unmarked transaction writing a writer-less slice")
	for _, tb := range []string{"planned_shifts", "shift_log"} {
		sql := `INSERT INTO shift_log (tenant_id, kind, location_id, created_by, source) VALUES ($1, 'replace_days', $2, $3, 'panel')`
		args := []any{w.tenant, w.venue, w.owner}
		if tb == "planned_shifts" {
			sql = `INSERT INTO planned_shifts (tenant_id, employee_id, location_id, work_date, start_time, end_time, created_by, source)
			       VALUES ($1, $2, $3, $4::date, '09:00', '17:00', $5, 'panel')`
			args = []any{w.tenant, w.employee, w.venue, day, w.owner}
		}
		err := planAppExec(t, ctx, tx, w.tenant, w.owner, sql, args...)
		opWant(t, err, sqlstateInsufficientPrivi, "tappa_app naming source on "+tb)
		if _, msg := opCode(err); !strings.Contains(msg, "permission denied for table "+tb) {
			t.Errorf("tappa_app naming source on %s was refused by %q, want the missing grant", tb, msg)
		}
	}

	// --- connected ---
	shiftsWriteConnect(t, ctx, tx, w.tenant, true)
	var parent, shift uuid.UUID
	if err := shiftsWriteAPI(t, ctx, tx, w.tenant, func(app pgx.Tx) error {
		var err error
		parent, shift, err = shiftsWriteAPIWrite(ctx, app, w.tenant, w.employee, w.venue, day)
		return err
	}); err != nil {
		t.Fatalf("CONTROL: the API's write at a connected business: %v", err)
	}
	if n := opInt(t, ctx, tx, `SELECT (SELECT count(*) FROM planned_shifts WHERE id = $1 AND source = 'api' AND created_by IS NULL)
	                                 + (SELECT count(*) FROM shift_log WHERE id = $2 AND source = 'api' AND created_by IS NULL)
	                                 + (SELECT count(*) FROM shift_log WHERE parent_id = $2 AND shift_id = $1 AND source = 'api' AND created_by IS NULL)`,
		shift, parent); n != 3 {
		t.Errorf("the API's write is %d rows of source 'api' with no writer, want 3 (the slice, the parent, the child)", n)
	}
	shiftsWriteWantClosure(t, planAppExec(t, ctx, tx, w.tenant, w.owner, planRowSQL, w.tenant, w.employee, w.venue, nil, day, w.owner),
		"takes its shift plan from it", "a panel slice at a connected business")
	if err := planAppExec(t, ctx, tx, w.tenant, w.owner, planParentSQL, w.tenant, w.venue, nil, w.owner); err != nil {
		t.Errorf("CONTROL: a panel log entry at a connected business (the label arm's parent): %v", err)
	}
	if err := opTry(t, ctx, tx, planRowSQL, w.tenant, w.employee, w.venue, nil, day, w.owner); err != nil {
		t.Errorf("the owner's panel slice at a connected business (the belts bind tappa_app alone): %v", err)
	}
	// An API child under a panel parent is the child's fit's refusal (00142): the writers differ.
	var panelParent uuid.UUID
	if err := tx.QueryRow(ctx, planParentSQL, w.tenant, w.venue, nil, w.owner).Scan(&panelParent); err != nil {
		t.Fatal(err)
	}
	opWantConstraint(t, shiftsWriteAPI(t, ctx, tx, w.tenant, func(app pgx.Tx) error {
		_, err := app.Exec(ctx, planChildSQL, w.tenant, panelParent, "removed", w.venue, nil, shift, nil)
		return err
	}), "shift_log_child_shares_its_parents_writer", "an API child under a panel parent")
}

// TestShiftsWrite00178_ATemplateSaveStillNamesTheActor (O4 (b)): after 00178 a template saved with no actor is refused
// (42501), in an API-marked transaction too; with its actor it passes. The belt's shift_templates arm is 00142's body
// (TestShiftsWrite00178_TheColumnsAndTheBelts proves the body is 00142's with the one plan arm).
func TestShiftsWrite00178_ATemplateSaveStillNamesTheActor(t *testing.T) {
	ctx, tx := opTx(t)
	w := planNewWorld(t, ctx, tx)
	monday := planWeek(t, 0).Monday().String()
	const template = `INSERT INTO shift_templates (tenant_id, location_id, name, source_monday, created_by) VALUES ($1, $2, $3, $4::date, $5)`
	opWant(t, planAppExec(t, ctx, tx, w.tenant, uuid.Nil, template, w.tenant, w.venue, "No actor", monday, w.owner),
		sqlstateInsufficientPrivi, "a template saved with no actor")
	opWant(t, shiftsWriteAPI(t, ctx, tx, w.tenant, func(app pgx.Tx) error {
		_, err := app.Exec(ctx, template, w.tenant, w.venue, "API", monday, w.owner)
		return err
	}), sqlstateInsufficientPrivi, "a template saved in an API-marked transaction with no actor")
	if err := planAppExec(t, ctx, tx, w.tenant, w.owner, template, w.tenant, w.venue, "Actor", monday, w.owner); err != nil {
		t.Errorf("CONTROL: a template saved with its actor: %v", err)
	}
}

// TestShiftsWrite00178_TheDown (choice 14; Kabul 14): each plan arm ALONE -- one 'api' slice with no 'api' log row, one
// 'api' parent entry with no 'api' slice -- refuses with 55000 naming the migration and "Nothing was changed.", and
// changes nothing; as tappa_app the Down refuses at its runner guard (42501). With panel rows alone it runs: source,
// the CHECKs, the grant and the closure belt are gone, created_by is NOT NULL again and the actor belt is 00142's body
// byte for byte; the Up again gives HEAD back.
func TestShiftsWrite00178_TheDown(t *testing.T) {
	ctx, tx := opTx(t)
	up, down := opMigrationSections(t, shiftsWriteFile)
	tables := downTables(down)
	slices.Sort(tables)
	lockForDowns(t, ctx, tx, slices.Compact(tables))
	aiExec(t, ctx, tx, shiftsWriteSetAsideSQL)
	head := shiftsWriteState(t, ctx, tx)
	// pg_get_expr prints the CASE default over several lines: the premise reads the state with its runs of space as one.
	flat := strings.Join(strings.Fields(head), " ")
	if !strings.Contains(flat, "planned_shifts.source text nn=true def= CASE WHEN") || !strings.Contains(flat, shiftsWriteClosure+" ") {
		t.Fatalf("PREMISE at HEAD:\n%s", head)
	}
	w := planNewWorld(t, ctx, tx)
	day := planWeek(t, 2).Monday().String()

	for _, c := range []struct {
		what, sql string
		args      func() []any
		other     string
	}{
		{"an api slice alone", `INSERT INTO planned_shifts (tenant_id, employee_id, location_id, work_date, start_time, end_time, created_by, source)
		                        VALUES ($1, $2, $3, $4::date, '09:00', '17:00', NULL, 'api')`,
			func() []any { return []any{w.tenant, w.employee, w.venue, day} }, "shift_log"},
		{"an api parent entry alone", `INSERT INTO shift_log (tenant_id, kind, location_id, created_by, source) VALUES ($1, 'replace_days', $2, NULL, 'api')`,
			func() []any { return []any{w.tenant, w.venue} }, "planned_shifts"},
	} {
		t.Run(c.what, func(t *testing.T) {
			aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
				aiExec(t, ctx, sp, c.sql, c.args()...)
				if n := opInt(t, ctx, sp, `SELECT count(*) FROM public.`+c.other+` WHERE source = 'api'`); n != 0 {
					t.Fatalf("PREMISE: %s holds %d 'api' rows, want none", c.other, n)
				}
				err := holdingNestedRun(t, ctx, sp, down)
				var pg *pgconn.PgError
				if !errors.As(err, &pg) || pg.Code != sqlstatePrerequisiteState || !strings.Contains(pg.Message, "migration 00178 Down") ||
					!strings.Contains(pg.Message, "Nothing was changed.") {
					t.Fatalf("the Down over %s answered %v, want 55000 naming 00178", c.what, err)
				}
				if got := shiftsWriteState(t, ctx, sp); got != head {
					t.Errorf("the refused Down changed the catalogue:\n%s\nwant HEAD's\n%s", got, head)
				}
			})
		})
	}
	t.Run("as tappa_app", func(t *testing.T) {
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
			err := opAs(t, ctx, sp, "tappa_app", func(app pgx.Tx) error {
				_, err := app.Conn().PgConn().Exec(ctx, down).ReadAll()
				return err
			})
			var pg *pgconn.PgError
			if !errors.As(err, &pg) || pg.Code != sqlstateInsufficientPrivi || !strings.Contains(pg.Message, "migration 00178 Down: the running role") {
				t.Fatalf("the Down as tappa_app answered %v, want 42501 naming 00178's runner guard", err)
			}
		})
	})
	t.Run("panel rows alone: the Down runs and the Up takes HEAD again", func(t *testing.T) {
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
			planOwnerWrite(t, ctx, sp, w, w.venue, nil, day)
			aiExec(t, ctx, sp, shiftsWriteFireDeferred)
			opRunSection(t, ctx, sp, down, "00178 Down")
			if n := opInt(t, ctx, sp, `SELECT count(*) FROM pg_attribute WHERE attrelid IN ('public.planned_shifts'::regclass, 'public.shift_log'::regclass)
			                              AND attname = 'source' AND NOT attisdropped`); n != 0 {
				t.Errorf("after the Down %d tables still carry source", n)
			}
			if n := opInt(t, ctx, sp, `SELECT count(*) FROM pg_attribute WHERE attrelid IN ('public.planned_shifts'::regclass, 'public.shift_log'::regclass)
			                              AND attname = 'created_by' AND attnotnull`); n != 2 {
				t.Errorf("after the Down created_by is NOT NULL on %d tables, want 2", n)
			}
			if got := fvStr(t, ctx, sp, `SELECT md5(prosrc) FROM pg_proc WHERE oid = 'public.shift_plan_names_the_actor()'::regprocedure`); got != shiftsWriteActor142Digest {
				t.Errorf("after the Down the actor belt's digest is %s, want 00142's %s", got, shiftsWriteActor142Digest)
			}
			if n := opInt(t, ctx, sp, `SELECT count(*) FROM pg_proc WHERE proname = $1`, shiftsWriteClosure); n != 0 {
				t.Errorf("after the Down the closure belt is still there")
			}
			if n := opInt(t, ctx, sp, `SELECT count(*) FROM pg_constraint WHERE conrelid IN ('public.planned_shifts'::regclass, 'public.shift_log'::regclass)
			                              AND conname IN ('planned_shifts_source_known', 'planned_shifts_panel_rows_name_a_writer',
			                                              'shift_log_source_known', 'shift_log_panel_rows_name_a_writer')`); n != 0 {
				t.Errorf("after the Down %d source CHECKs of the plan and the log are still there", n)
			}
			if extra := strongTableLocksOutside(t, ctx, sp, tables); len(extra) > 0 {
				t.Errorf("the Down took a strong lock on %v, outside the tables it names", extra)
			}
			opRunSection(t, ctx, sp, up, "00178 Up again")
			if got := shiftsWriteState(t, ctx, sp); got != head {
				t.Errorf("after the Up again the catalogue is\n%s\nwant HEAD's\n%s", got, head)
			}
		})
	})
}

// TestShiftsWrite00178_TheUpRefusesWhatItCannotStandBeside (Kabul 14): after the Down, each Up guard falls to a mutation
// of its own -- a role default of the source marker, the same in upper case, a database default of it, and an actor
// belt that is not 00142's -- with 55000 and its own sentence, and changes nothing; the CONTROL with none of them runs
// and gives HEAD back.
func TestShiftsWrite00178_TheUpRefusesWhatItCannotStandBeside(t *testing.T) {
	ctx, tx := opTx(t)
	up, down := opMigrationSections(t, shiftsWriteFile)
	tables := downTables(down)
	slices.Sort(tables)
	lockForDowns(t, ctx, tx, slices.Compact(tables))
	aiExec(t, ctx, tx, shiftsWriteSetAsideSQL)
	head := shiftsWriteState(t, ctx, tx)
	drifted := "CREATE OR REPLACE FUNCTION public.shift_plan_names_the_actor() RETURNS trigger LANGUAGE plpgsql SECURITY INVOKER " +
		"SET search_path = pg_catalog, pg_temp AS $f$" + shiftsWriteBody(t, shiftPlanFile, "shift_plan_names_the_actor") + "-- drift\n$f$"
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		opRunSection(t, ctx, sp, down, "00178 Down")
		atDown := shiftsWriteState(t, ctx, sp)
		for _, c := range []struct{ what, setup, sentence string }{
			{"a role default of the source", `ALTER ROLE tappa_app SET tappa.admin_actor_source = 'api'`, "names an actor marker"},
			{"a role default of the actor, upper case", `ALTER ROLE tappa_app SET "TAPPA.ADMIN_ACTOR" = 'x'`, "names an actor marker"},
			{"a database default of the source", `DO $d$ BEGIN EXECUTE format('ALTER DATABASE %I SET tappa.admin_actor_source = %L', current_database(), 'api'); END $d$`, "names an actor marker"},
			{"an actor belt that is not 00142's", drifted, "replaces shift_plan_names_the_actor whole"},
		} {
			t.Run(c.what, func(t *testing.T) {
				aiSavepoint(t, ctx, sp, func(sp2 pgx.Tx) {
					aiExec(t, ctx, sp2, c.setup)
					before := shiftsWriteState(t, ctx, sp2)
					err := holdingNestedRun(t, ctx, sp2, up)
					var pg *pgconn.PgError
					if !errors.As(err, &pg) || pg.Code != sqlstatePrerequisiteState || !strings.Contains(pg.Message, c.sentence) ||
						!strings.Contains(pg.Message, "Nothing was changed.") {
						t.Fatalf("the Up beside %s = %v, want 55000 with %q", c.what, err, c.sentence)
					}
					if got := shiftsWriteState(t, ctx, sp2); got != before {
						t.Errorf("the refused Up changed the catalogue:\n%s\nwant\n%s", got, before)
					}
				})
			})
		}
		if got := shiftsWriteState(t, ctx, sp); got != atDown {
			t.Fatalf("PREMISE: the mutations' savepoints left the catalogue changed")
		}
		t.Run("CONTROL: none of them", func(t *testing.T) {
			opRunSection(t, ctx, sp, up, "00178 Up again")
			if got := shiftsWriteState(t, ctx, sp); got != head {
				t.Errorf("after the Up again the catalogue is\n%s\nwant HEAD's\n%s", got, head)
			}
		})
	})
}

// TestShiftsWrite00178_ThePlanColumnsComeOverAPopulatedPlan (K-e; the coordinator's rule, 2026-12-25): 00174's
// populated pattern. With both tables locked before any read, one panel replace write plants the CONTROL plan (a
// parent, five slices with their 'created' children). PREMISE: the business holds the five slices and the whole table
// more than none. The Down and the Up run in the test's rolled-back transaction (§6: a standing Down/Up cycle spends a
// dropped column's attnum). After the Down the counts are the same and the CONTROL's to_jsonb is the same but for
// source; after the Up the counts and the CONTROL's to_jsonb are HEAD's byte for byte, and every row of both tables is
// 'panel'.
func TestShiftsWrite00178_ThePlanColumnsComeOverAPopulatedPlan(t *testing.T) {
	ctx, tx := opTx(t)
	lockForDowns(t, ctx, tx, []string{"planned_shifts", "shift_log"})
	aiExec(t, ctx, tx, shiftsWriteSetAsideSQL)
	w := planNewWorld(t, ctx, tx)
	monday := planWeek(t, 2).Monday()
	var parent uuid.UUID
	if err := tx.QueryRow(ctx, planParentSQL, w.tenant, w.venue, nil, w.owner).Scan(&parent); err != nil {
		t.Fatalf("PREMISE: the CONTROL's parent entry: %v", err)
	}
	for _, s := range planPopulatedSlices {
		var shift uuid.UUID
		if err := tx.QueryRow(ctx, `INSERT INTO planned_shifts (tenant_id, employee_id, location_id, department_id, work_date, start_time, end_time, created_by)
		                            VALUES ($1, $2, $3, NULL, $4::date, $5::time, $6::time, $7) RETURNING id`,
			w.tenant, w.employee, w.venue, monday.AddDays(s.day).String(), s.start, s.end, w.owner).Scan(&shift); err != nil {
			t.Fatalf("PREMISE: the CONTROL's slice %s %s-%s: %v", monday.AddDays(s.day), s.start, s.end, err)
		}
		aiExec(t, ctx, tx, planChildSQL, w.tenant, parent, "created", w.venue, nil, shift, w.owner)
	}
	aiExec(t, ctx, tx, shiftsWriteFireDeferred)

	counts := func() [3]int64 {
		t.Helper()
		return [3]int64{
			opInt(t, ctx, tx, `SELECT count(*) FROM public.planned_shifts WHERE tenant_id = $1`, w.tenant),
			opInt(t, ctx, tx, `SELECT count(*) FROM public.planned_shifts`),
			opInt(t, ctx, tx, `SELECT count(*) FROM public.shift_log`),
		}
	}
	control := func(drop string) string {
		t.Helper()
		return fvStr(t, ctx, tx, `SELECT jsonb_build_object(
			'plan', (SELECT jsonb_agg(to_jsonb(p) - $2 ORDER BY p.id) FROM public.planned_shifts AS p WHERE p.tenant_id = $1),
			'log',  (SELECT jsonb_agg(to_jsonb(l) - $2 ORDER BY l.id) FROM public.shift_log AS l WHERE l.tenant_id = $1))::text`, w.tenant, drop)
	}
	before := counts()
	if before[0] != int64(len(planPopulatedSlices)) || before[1] == 0 || before[2] == 0 {
		t.Fatalf("PREMISE: the plan holds %d rows of the CONTROL (want %d), %d slices and %d log rows in all (want more than none)",
			before[0], len(planPopulatedSlices), before[1], before[2])
	}
	if n := opInt(t, ctx, tx, `SELECT (SELECT count(*) FROM public.planned_shifts WHERE source <> 'panel') + (SELECT count(*) FROM public.shift_log WHERE source <> 'panel')`); n != 0 {
		t.Fatalf("PREMISE: %d rows are not 'panel' after the set-aside", n)
	}
	headControl, headBare := control("-"), control("source")
	if !strings.Contains(headControl, `"source": "panel"`) {
		t.Fatalf("PREMISE: the CONTROL at HEAD carries no source: %s", headControl)
	}

	up, down := opMigrationSections(t, shiftsWriteFile)
	opRunSection(t, ctx, tx, down, "00178 Down over the populated plan")
	if got := counts(); got != before {
		t.Errorf("after the Down the plan holds %v rows (the CONTROL's, the slices, the log), want %v", got, before)
	}
	if got := control("source"); got != headBare {
		t.Errorf("CONTROL: the Down changed the planted rows:\n %s\nwant\n %s", got, headBare)
	}
	opRunSection(t, ctx, tx, up, "00178 Up over the populated plan")
	if got := counts(); got != before {
		t.Errorf("after the Up the plan holds %v rows, want %v", got, before)
	}
	if got := control("-"); got != headControl {
		t.Errorf("CONTROL: the Up changed the planted rows:\n %s\nwant\n %s", got, headControl)
	}
	if n := opInt(t, ctx, tx, `SELECT (SELECT count(*) FROM public.planned_shifts WHERE source <> 'panel') + (SELECT count(*) FROM public.shift_log WHERE source <> 'panel')`); n != 0 {
		t.Errorf("after the Up %d old rows are not 'panel'", n)
	}
}

// TestShiftsWrite_TheAppMayLockTheTenantRowForShare (D6): the writers hold the business's RMS mark FOR SHARE, which
// PostgreSQL grants only to a role with UPDATE on a column of the table. The catalogue says tappa_app has one on
// tenants, and the statement runs in a tappa_app session and returns the business's row. If the grant ever narrows,
// this test falls by name. CONTROL: the same statement on planned_shifts, where tappa_app has no UPDATE, is 42501.
func TestShiftsWrite_TheAppMayLockTheTenantRowForShare(t *testing.T) {
	ctx, tx := opTx(t)
	w := planNewWorld(t, ctx, tx)
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM pg_attribute WHERE attrelid = 'public.tenants'::regclass AND attnum > 0 AND NOT attisdropped
	                             AND has_column_privilege('tappa_app', attrelid, attnum, 'UPDATE')`); n == 0 {
		t.Fatal("tappa_app holds UPDATE on no column of tenants; the writers' FOR SHARE read of the RMS mark needs one")
	}
	var connected bool
	if err := aiApp(t, ctx, tx, w.tenant, func(app pgx.Tx) error {
		return app.QueryRow(ctx, `SELECT rms_connected_at IS NOT NULL FROM tenants WHERE id = $1 FOR SHARE`, w.tenant).Scan(&connected)
	}); err != nil {
		t.Fatalf("tappa_app's FOR SHARE read of its business's mark: %v", err)
	}
	if connected {
		t.Error("a new business reads connected")
	}
	opWant(t, aiApp(t, ctx, tx, w.tenant, func(app pgx.Tx) error {
		_, err := app.Exec(ctx, `SELECT 1 FROM planned_shifts WHERE tenant_id = $1 FOR SHARE`, w.tenant)
		return err
	}), sqlstateInsufficientPrivi, "CONTROL: FOR SHARE on a table where tappa_app has no UPDATE")
}
