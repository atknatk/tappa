package db

// worklock00176_test.go -- M17-47's migration 00176 on real Postgres: the closed OAuth scope set gains weeks:write at
// its six SQL places (00175's way: the four CHECKs and the subset test of op_register_oauth_client and
// op_set_oauth_client_scopes, both 00175's bodies with the one array edited, checked by digest before they are
// replaced); work_week_locks gains source ('panel' | 'api', the /v1 runner's marker's DEFAULT; actor_id NULL exactly for
// 'api'); and work_week_locks_belt is 00161's body with the connected system's arm beside the panel's (Kabul 4, 6, 13).
// The Down refuses while an OAuth row carries weeks:write or a lock came from the connected system, and gives 00175's
// CHECKs and bodies and 00161's belt back byte for byte; the Up takes HEAD's again.

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/atknatk/tappa/internal/store"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	weekLockAPIFile = "00176_lock_a_week_from_the_rms.sql"
	// weekLockAPIMigration is 00176's number: its Down refuses while an OAuth row carries weeks:write or a lock event
	// came from the connected system, and the /v1 week lock tests commit both.
	weekLockAPIMigration = 176
	// weeksWriteScope is the literal of the one scope 00176 adds.
	weeksWriteScope = `'{weeks:write}'::text[]`
	// leaveReadSet is the closed set's literal as 00175's CHECKs name it (ten words; 00176 appends weeks:write).
	leaveReadSet = "'{timesheets:read,employees:read,employees:write,locations:write,punches:read,employment:read,employment:write,manual-records:read,shifts:read,leave:read}'"
	// weekLockAPIBelt is the belt's signature.
	weekLockAPIBelt = "public.work_week_locks_belt()"
)

// weekLockAPISetAsideSQL lifts 00176's Down refusal inside a walk's transaction: every OAuth row carrying weeks:write,
// and every lock event from the connected system with its snapshot rows. The tables are one-way for every role, so the
// triggers are set aside for the statements; the rollback brings the rows back.
const weekLockAPISetAsideSQL = `SET LOCAL session_replication_role = replica;
DELETE FROM public.oauth_tokens WHERE scopes && ` + weeksWriteScope + `;
DELETE FROM public.oauth_codes WHERE scopes && ` + weeksWriteScope + `;
DELETE FROM public.oauth_grants WHERE scopes && ` + weeksWriteScope + `;
DELETE FROM public.oauth_clients WHERE allowed_scopes && ` + weeksWriteScope + `;
DELETE FROM public.work_week_lock_days WHERE lock_id IN (SELECT id FROM public.work_week_locks WHERE source = 'api');
DELETE FROM public.work_week_lock_people WHERE lock_id IN (SELECT id FROM public.work_week_locks WHERE source = 'api');
DELETE FROM public.work_week_locks WHERE source = 'api';
SET LOCAL session_replication_role = origin;`

// weeksWriteEdits is 00176's one edit to each of the two op_* bodies: weeks:write appended to the subset test's array.
var weeksWriteEdits = [][2]string{{"'manual-records:read', 'shifts:read', 'leave:read'])",
	"'manual-records:read', 'shifts:read', 'leave:read',\n                                          'weeks:write'])"}}

// weekLockAPIConstraints are the belt's constraint names: 00161's three and 00176's four.
var weekLockAPIConstraints = []string{"work_week_lock_names_its_actor", "work_week_lock_needs_head_office", "work_week_lock_unit_pair",
	"work_week_lock_api_names_no_actor", "work_week_lock_api_needs_the_connection", "work_week_lock_unlocks_its_own_source",
	"work_week_lock_follows_the_connection"}

// TestWeekLockAPI00176_TheBodiesAre00175sWithTheOneEdit: 00176's op_register_oauth_client and op_set_oauth_client_scopes
// are 00175's Up bodies with exactly the one edit, and its belt holds 00161's three refusals and its own four; the Up's
// precondition names 00175's two digests and 00161's belt digest; the Down gives each of the three bodies back
// verbatim; and the live bodies are the newest migration's -- 00176's.
func TestWeekLockAPI00176_TheBodiesAre00175sWithTheOneEdit(t *testing.T) {
	ctx, tx := opTx(t)
	up, down := opMigrationSections(t, weekLockAPIFile)
	up175, _ := opMigrationSections(t, leaveReadFile)
	up161, _ := opMigrationSections(t, weekLockFile)
	digest := func(body string) string {
		t.Helper()
		// The digest the precondition compares is PostgreSQL's md5 of prosrc, so it is read from PostgreSQL.
		var sum string
		if err := tx.QueryRow(ctx, `SELECT md5($1::text)`, body).Scan(&sum); err != nil {
			t.Fatal(err)
		}
		return sum
	}
	for _, f := range shiftsReadFunctions {
		fn := f[0]
		ours, base := empBody(t, up, fn), empBody(t, up175, fn)
		if undone, missing := opUndo(ours, weeksWriteEdits); len(missing) > 0 || undone != base {
			t.Errorf("00176's %s is not 00175's body with its one edit (edits not held exactly once: %v)", fn, missing)
		}
		if sum := digest(base); !strings.Contains(up, "IS DISTINCT FROM '"+sum+"'") {
			t.Errorf("00176's precondition does not name the digest of 00175's %s (%s)", fn, sum)
		}
		if empBody(t, down, fn) != base {
			t.Errorf("00176's Down does not give %s back verbatim", fn)
		}
		// Since 00177 (M17-44b) rewrote them, the live bodies are 00177's (TestShiftsWrite00177_TheBodiesAre00176sWithTheOneEdit
		// claims them): the newest Up's.
		live, _ := shiftsReadLive(t, ctx, tx, f[1])
		if live != opNewestUpBody(t, fn) {
			t.Errorf("the live %s is not its newest migration's body", fn)
		}
	}
	const belt = "work_week_locks_belt"
	ours, base := empBody(t, up, belt), empBody(t, up161, belt)
	if sum := digest(base); !strings.Contains(up, "IS DISTINCT FROM '"+sum+"'") {
		t.Errorf("00176's precondition does not name the digest of 00161's belt (%s)", sum)
	}
	if empBody(t, down, belt) != base {
		t.Error("00176's Down does not give 00161's belt back verbatim")
	}
	for _, c := range weekLockAPIConstraints {
		if strings.Count(ours, "CONSTRAINT = '"+c+"'") < 1 {
			t.Errorf("00176's belt raises no %s", c)
		}
	}
	live, _ := shiftsReadLive(t, ctx, tx, weekLockAPIBelt)
	if live != opNewestUpBody(t, belt) || live != ours {
		t.Error("the live belt is not 00176's body (or 00176 is not its newest definition)")
	}
}

// TestWeekLockAPI00176_OpensWithASecondsLockTimeout (the hot table rule): the Up and the Down open with lock_timeout and
// take their five tables -- the four OAuth tables and work_week_locks -- in their next statement; the Down's one allowed
// step between them is its runner guard, and that guard reads the catalog, no table. Both sections name those five
// tables and no other.
func TestWeekLockAPI00176_OpensWithASecondsLockTimeout(t *testing.T) {
	const lock = "LOCK TABLE public.oauth_clients, public.oauth_grants, public.oauth_codes, public.oauth_tokens, public.work_week_locks\nIN ACCESS EXCLUSIVE MODE;"
	up, down := opMigrationSections(t, weekLockAPIFile)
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
			if block != nil || line == "DO $$" || strings.HasPrefix(line, "LOCK TABLE") {
				block = append(block, line)
				if line != "$$;" && !strings.HasSuffix(line, "MODE;") {
					continue
				}
				line, block = strings.Join(block, "\n"), nil
			}
			stmts = append(stmts, line)
			if len(stmts) == want {
				break
			}
		}
		ok := len(stmts) == want && stmts[0] == "SET LOCAL lock_timeout = '1s';" && stmts[want-1] == lock
		if ok && name == "Down" {
			guard := stmts[1]
			ok = strings.HasPrefix(guard, "DO $$") && strings.Contains(guard, "rolsuper OR rolbypassrls") &&
				strings.Contains(guard, "'insufficient_privilege'") && !strings.Contains(guard, "public.")
		}
		if !ok {
			t.Errorf("00176's %s opens with %q, want lock_timeout, (the Down's runner guard,) then the one LOCK TABLE", name, stmts)
		}
		// The Up's scratch twin of 00175's CHECKs (a TEMP table, CREATE and DROP) is named but never locked or kept.
		got := slices.DeleteFunc(downTables(section), func(n string) bool { return n == "m00176_expected_scope_checks" })
		slices.Sort(got)
		got = slices.Compact(got)
		if five := []string{"oauth_clients", "oauth_codes", "oauth_grants", "oauth_tokens", "work_week_locks"}; !slices.Equal(got, five) {
			t.Errorf("00176's %s names %v, want %v", name, got, five)
		}
	}
}

// TestWeekLockAPI00176_TheScopeSetIsOneSet (Kabul 13): an app registers with weeks:write, an app's set widens to it, a
// grant carries it; the live subset tests of both functions name exactly the CHECKs' set (oauthScopeSet) -- weeks:write
// last until 00177 (M17-44b) appended shifts:write.
func TestWeekLockAPI00176_TheScopeSetIsOneSet(t *testing.T) {
	ctx, tx := opTx(t)
	w := newOAuthWorld(t, ctx, tx)
	hash, _ := opNewSession(t, ctx, tx, w.operator.id, true)
	if err := opExecAs(t, ctx, tx, "tappa_operator", registerOAuthClientSQL, hash, "App weeks:write", []string{oauthGoodRedirect},
		[]string{"timesheets:read", "weeks:write"}, randHash(t), "tt_cs_live_AbCd"); err != nil {
		t.Errorf("register an app with weeks:write: %v", err)
	}
	if err := opExecAs(t, ctx, tx, "tappa_operator", setOAuthClientScopesSQL, hash, w.client, []string{"timesheets:read", "weeks:write"}); err != nil {
		t.Errorf("widen an app to weeks:write: %v", err)
	}
	if got := empScopes(t, ctx, tx, w.client); !slices.Equal(got, []string{"timesheets:read", "weeks:write"}) {
		t.Errorf("the widened app holds %v, want [timesheets:read weeks:write]", got)
	}
	w.grant(t, ctx, tx, []string{"weeks:write"})
	if !slices.Contains(oauthScopeSet, "weeks:write") {
		t.Fatalf("PREMISE: oauthScopeSet does not hold weeks:write: %v", oauthScopeSet)
	}
	for _, f := range shiftsReadFunctions {
		src, _ := shiftsReadLive(t, ctx, tx, f[1])
		if words := shiftsReadSubset(t, src, f[0]); !slices.Equal(words, oauthScopeSet) {
			t.Errorf("the live %s's set is %v, want the CHECKs' %v", f[0], words, oauthScopeSet)
		}
	}
}

// weekLockAPIColumns reads work_week_locks' source and actor_id as the catalog holds them: type, NOT NULL, DEFAULT and
// grants; the two CHECKs 00176 adds, VALID or not; "" for what is absent.
func weekLockAPIColumns(t *testing.T, ctx context.Context, q pgx.Tx) string {
	t.Helper()
	return fvStr(t, ctx, q, `
		SELECT coalesce(string_agg(a.attname || ' ' || format_type(a.atttypid, a.atttypmod) || ' notnull=' || a.attnotnull::text || ' ' ||
		                           coalesce(pg_get_expr(d.adbin, d.adrelid), '-') || ' ' ||
		                           coalesce((SELECT string_agg(x::text, ',' ORDER BY x::text) FROM unnest(a.attacl) AS x), '-'),
		                           E'\n' ORDER BY a.attname), '') || E'\n' ||
		       coalesce((SELECT string_agg(c.conname || ' ' || pg_get_constraintdef(c.oid) || ' valid=' || c.convalidated::text,
		                                   E'\n' ORDER BY c.conname)
		                   FROM pg_constraint AS c
		                  WHERE c.conrelid = 'public.work_week_locks'::regclass
		                    AND c.conname IN ('work_week_locks_source_known', 'work_week_locks_panel_names_an_actor')), '')
		  FROM pg_attribute AS a LEFT JOIN pg_attrdef AS d ON d.adrelid = a.attrelid AND d.adnum = a.attnum
		 WHERE a.attrelid = 'public.work_week_locks'::regclass AND NOT a.attisdropped AND a.attname IN ('source', 'actor_id')`)
}

// TestWeekLockAPI00176_TheDown (Kabul 13): over an app, a grant, a code or a token carrying weeks:write -- each arm
// alone -- and over a lock event from the connected system, it refuses (55000) and changes nothing; as tappa_app it
// refuses at its runner guard (42501); run, the four CHECKs are 00175's texts, VALID, both op_* functions 00175's bodies
// and the belt 00161's, owners and grants as they were, source and its CHECKs are gone and actor_id is NOT NULL again
// over a panel lock event; the Up's precondition refuses a drifted body, a drifted CHECK and a standing marker default
// (55000) and changes nothing; the Up again gives HEAD's back, the panel event's source 'panel'.
func TestWeekLockAPI00176_TheDown(t *testing.T) {
	ctx, tx := opTx(t)
	up, down := opMigrationSections(t, weekLockAPIFile)
	up175, _ := opMigrationSections(t, leaveReadFile)
	up161, _ := opMigrationSections(t, weekLockFile)
	// 00177 (M17-44b) rewrites the same six places on top of 00176's, so its Down runs before 00176's and its Up after.
	up177, down177 := opMigrationSections(t, shiftsWriteScopeFile)
	tables := slices.Concat(downTables(down), downTables(down177))
	slices.Sort(tables)
	tables = slices.Compact(tables)
	lockForDowns(t, ctx, tx, tables)
	aiExec(t, ctx, tx, weekLockAPISetAsideSQL)
	aiExec(t, ctx, tx, shiftsWriteScopeSetAsideSQL)

	checks := func(q pgx.Tx) map[string]string {
		t.Helper()
		out := map[string]string{}
		for _, c := range shiftsReadScopeChecks {
			def, valid := opConstraint(t, ctx, q, c[0], c[1])
			if !valid {
				t.Errorf("%s is not validated", c[1])
			}
			out[c[1]] = def
		}
		return out
	}
	bodies := func(q pgx.Tx) map[string][2]string {
		t.Helper()
		out := map[string][2]string{}
		for _, f := range append(slices.Clone(shiftsReadFunctions), [2]string{"work_week_locks_belt", weekLockAPIBelt}) {
			src, contract := shiftsReadLive(t, ctx, q, f[1])
			out[f[0]] = [2]string{src, contract}
		}
		return out
	}
	headChecks, headBodies, headColumns := checks(tx), bodies(tx), weekLockAPIColumns(t, ctx, tx)
	for name, def := range headChecks {
		if !strings.Contains(def, ",leave:read,weeks:write,shifts:write}'::text[]") {
			t.Fatalf("PREMISE: at HEAD %s is %s", name, def)
		}
	}
	// pg_get_expr prints the CASE default over several lines (CI run 51899431660): the premise reads the dump with its
	// whitespace folded.
	if flat := strings.Join(strings.Fields(headColumns), " "); !strings.Contains(flat, "source text notnull=true CASE WHEN (current_setting('tappa.admin_actor_source'::text, true) = 'api'::text) THEN 'api'::text ELSE 'panel'::text END") ||
		!strings.Contains(flat, "actor_id uuid notnull=false") || !strings.Contains(flat, "work_week_locks_panel_names_an_actor CHECK") {
		t.Fatalf("PREMISE: at HEAD work_week_locks is\n%s", headColumns)
	}

	wl := wlNewWorld(t, ctx, tx)
	panelLock := wl.event(t, ctx, tx, "lock")
	w := newOAuthWorld(t, ctx, tx)
	hash, _ := opNewSession(t, ctx, tx, w.operator.id, true)
	for _, c := range []struct {
		what  string
		want  string
		plant func(sp pgx.Tx)
	}{
		{"an app allowed weeks:write", "carries weeks:write", func(sp pgx.Tx) {
			if err := opExecAs(t, ctx, sp, "tappa_operator", setOAuthClientScopesSQL, hash, w.client, []string{"weeks:write"}); err != nil {
				t.Fatalf("widen the app: %v", err)
			}
			carriedByOneTable(t, ctx, sp, "weeks:write", "oauth_clients", "an app")
		}},
		// The grant's arm alone too: its access token carries an approved scope, never weeks:write.
		{"a grant with weeks:write", "carries weeks:write", func(sp pgx.Tx) {
			w.grantScoped(t, ctx, sp, []string{"weeks:write"}, []string{"timesheets:read"})
			carriedByOneTable(t, ctx, sp, "weeks:write", "oauth_grants", "a grant")
		}},
		// The code's and the token's arms alone: neither row's grant nor app carries the scope.
		{"a code with weeks:write", "carries weeks:write", func(sp pgx.Tx) {
			if _, err := sp.Exec(ctx, `INSERT INTO oauth_codes (tenant_id, code_hash, client_id, created_by, redirect_uri, scopes, code_challenge)
			                           VALUES ($1, $2, $3, $4, $5, '{weeks:write}', $6)`,
				w.tenant, randHash(t), w.client, w.owner, oauthGoodRedirect, strings.Repeat("c", 43)); err != nil {
				t.Fatalf("write a code: %v", err)
			}
			carriedByOneTable(t, ctx, sp, "weeks:write", "oauth_codes", "a code")
		}},
		{"a token with weeks:write", "carries weeks:write", func(sp pgx.Tx) {
			grant, _, _ := w.grant(t, ctx, sp, []string{"timesheets:read"})
			if err := oauthAs(t, ctx, sp, w.tenant, func(q *store.Queries, _ pgx.Tx) error {
				_, err := q.InsertOAuthToken(ctx, store.InsertOAuthTokenParams{TenantID: w.tenant, GrantID: grant, Kind: "access",
					TokenHash: randHash(t), Scopes: []string{"weeks:write"}})
				return err
			}); err != nil {
				t.Fatalf("write a token: %v", err)
			}
			carriedByOneTable(t, ctx, sp, "weeks:write", "oauth_tokens", "a token")
		}},
		// The owner writes it as the connected system's event would stand (00161's belt binds tappa_app alone).
		{"a lock event from the connected system", "holds an event from the connected system", func(sp pgx.Tx) {
			aiExec(t, ctx, sp, `INSERT INTO work_week_locks (tenant_id, location_id, department_id, week_start, action, actor_id, source)
			                    VALUES ($1, $2, NULL, $3::date, 'unlock', NULL, 'api')`, wl.km, wl.kmVenue, wl.monday)
		}},
	} {
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
			c.plant(sp)
			err := opTry(t, ctx, sp, down)
			var pg *pgconn.PgError
			if !errors.As(err, &pg) || pg.Code != sqlstatePrerequisiteState || !strings.Contains(pg.Message, "migration 00176 Down: ") ||
				!strings.Contains(pg.Message, c.want) || !strings.Contains(pg.Message, "Nothing was changed.") {
				t.Fatalf("the Down over %s answered %v, want 55000 naming 00176's refusal", c.what, err)
			}
			if !maps.Equal(checks(sp), headChecks) || !maps.Equal(bodies(sp), headBodies) || weekLockAPIColumns(t, ctx, sp) != headColumns {
				t.Errorf("the refused Down over %s changed a CHECK, a body or the column", c.what)
			}
		})
	}
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		err := opAs(t, ctx, sp, "tappa_app", func(app pgx.Tx) error {
			_, err := app.Conn().PgConn().Exec(ctx, down).ReadAll()
			return err
		})
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != sqlstateInsufficientPrivi || !strings.Contains(pg.Message, "migration 00176 Down: the running role") {
			t.Fatalf("the Down as tappa_app answered %v, want 42501 naming 00176's runner guard", err)
		}
	})

	opRunSection(t, ctx, tx, down177, "00177's Down")
	opRunSection(t, ctx, tx, down, "00176's Down")
	if extra := strongTableLocksOutside(t, ctx, tx, tables); len(extra) > 0 {
		t.Errorf("the Down took a strong lock on %v, outside the tables it names", extra)
	}
	for name, def := range checks(tx) {
		if !strings.Contains(up175, leaveReadSet) || !strings.Contains(def, leaveReadSet) || strings.Contains(def, "weeks:write") {
			t.Errorf("after the Down %s is %s, want 00175's set", name, def)
		}
	}
	for name, b := range bodies(tx) {
		base := ""
		if name == "work_week_locks_belt" {
			base = empBody(t, up161, name)
		} else {
			base = empBody(t, up175, name)
		}
		if b[0] != base {
			t.Errorf("after the Down %s is not its previous body", name)
		}
		if b[1] != headBodies[name][1] {
			t.Errorf("after the Down %s's owner and grants are %s, want HEAD's %s", name, b[1], headBodies[name][1])
		}
	}
	if got := weekLockAPIColumns(t, ctx, tx); !strings.HasPrefix(got, "actor_id uuid notnull=true - ") || strings.Contains(got, "\nsource ") ||
		strings.Contains(got, "work_week_locks_source_known") || strings.Contains(got, "work_week_locks_panel_names_an_actor") {
		t.Errorf("after the Down work_week_locks is\n%s\nwant actor_id NOT NULL, no source and no CHECK of 00176", got)
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM work_week_locks WHERE id = $1`, panelLock); n != 1 {
		t.Errorf("after the Down the panel lock event is there %d time(s), want once", n)
	}

	// The Up's precondition: a replaced body that changed after 00175 (the op_*) or after 00161 (the belt), a scope
	// CHECK that changed after 00175, and a role or database default naming a marker are each 55000 before anything is
	// written -- the CHECKs, the bodies and the columns are still the Down's after each refusal.
	at175, bodies175, columns175 := checks(tx), bodies(tx), weekLockAPIColumns(t, ctx, tx)
	unchanged := func(sp pgx.Tx, what string) {
		t.Helper()
		if !maps.Equal(checks(sp), at175) || weekLockAPIColumns(t, ctx, sp) != columns175 {
			t.Errorf("the refused Up over %s changed a CHECK or the column", what)
		}
	}
	for _, f := range []string{"op_register_oauth_client", "op_set_oauth_client_scopes", "work_week_locks_belt"} {
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
			drift := strings.Replace(empCreate(t, down, f), "\nBEGIN\n", "\nBEGIN\n    -- a later migration's edit\n", 1)
			if !strings.Contains(drift, "a later migration's edit") {
				t.Fatalf("PREMISE: the drift of %s changes nothing", f)
			}
			aiExec(t, ctx, sp, drift)
			err := opTry(t, ctx, sp, up)
			var pg *pgconn.PgError
			if !errors.As(err, &pg) || pg.Code != sqlstatePrerequisiteState || !strings.Contains(pg.Message, "migration 00176 (M17-47)") ||
				!strings.Contains(pg.Message, "rebase this file onto it") || !strings.Contains(pg.Message, "Nothing was changed.") {
				t.Errorf("the Up over a drifted %s answered %v, want 55000 naming 00176's precondition", f, err)
			}
			unchanged(sp, "a drifted "+f)
		})
	}
	for _, c := range [][3]string{
		{"oauth_clients", "oauth_clients_allowed_scopes_shape", "allowed_scopes"},
		{"oauth_grants", "oauth_grants_scopes_shape", "scopes"},
		{"oauth_codes", "oauth_codes_scopes_shape", "scopes"},
		{"oauth_tokens", "oauth_tokens_scopes_shape", "scopes"},
	} {
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
			aiExec(t, ctx, sp, `ALTER TABLE public.`+c[0]+` DROP CONSTRAINT `+c[1]+`,
			    ADD CONSTRAINT `+c[1]+` CHECK (`+c[2]+` IS NULL OR cardinality(`+c[2]+`) > 0)`)
			drifted := checks(sp)
			if maps.Equal(drifted, at175) {
				t.Fatalf("PREMISE: the drift of %s changes nothing", c[1])
			}
			err := opTry(t, ctx, sp, up)
			var pg *pgconn.PgError
			if !errors.As(err, &pg) || pg.Code != sqlstatePrerequisiteState || !strings.Contains(pg.Message, "migration 00176 (M17-47)") ||
				!strings.Contains(pg.Message, "four scope CHECKs") || !strings.Contains(pg.Message, "rebase this file onto it") {
				t.Errorf("the Up over a drifted %s answered %v, want 55000 naming 00176's CHECK precondition", c[1], err)
			}
			if !maps.Equal(checks(sp), drifted) || weekLockAPIColumns(t, ctx, sp) != columns175 {
				t.Errorf("the refused Up over a drifted %s changed a CHECK or the column", c[1])
			}
		})
	}
	for _, c := range []struct{ what, setup string }{
		{"a role default of the source", `ALTER ROLE tappa_app SET tappa.admin_actor_source = 'api'`},
		{"a database default of the actor", `DO $d$ BEGIN EXECUTE format('ALTER DATABASE %I SET tappa.admin_actor = %L', current_database(), '00000000-0000-0000-0000-000000000001'); END $d$`},
		{"a role default of the source, upper case", `ALTER ROLE tappa_app SET "TAPPA.ADMIN_ACTOR_SOURCE" = 'api'`},
	} {
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
			aiExec(t, ctx, sp, c.setup)
			err := opTry(t, ctx, sp, up)
			var pg *pgconn.PgError
			if !errors.As(err, &pg) || pg.Code != sqlstatePrerequisiteState ||
				!strings.Contains(pg.Message, "migration 00176 (M17-47): a role or database default") {
				t.Errorf("the Up beside %s answered %v, want its 55000", c.what, err)
			}
			unchanged(sp, c.what)
			if !maps.Equal(bodies(sp), bodies175) {
				t.Errorf("the refused Up beside %s changed a body", c.what)
			}
		})
	}

	opRunSection(t, ctx, tx, up, "00176's Up again")
	opRunSection(t, ctx, tx, up177, "00177's Up again")
	if got := checks(tx); !maps.Equal(got, headChecks) {
		t.Errorf("after the Up the scope CHECKs are %v, want HEAD's %v", got, headChecks)
	}
	if got := bodies(tx); !maps.Equal(got, headBodies) {
		t.Error("after the Up a function's body, owner or grants are not HEAD's")
	}
	if got := weekLockAPIColumns(t, ctx, tx); got != headColumns {
		t.Errorf("after the Up work_week_locks is\n%s\nwant HEAD's\n%s", got, headColumns)
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM work_week_locks WHERE id = $1 AND source = 'panel' AND actor_id = $2`, panelLock, wl.owner); n != 1 {
		t.Errorf("after the Up the panel lock event is there %d time(s) as the panel's, want once", n)
	}
}

// TestWeekLockAPI00176_TheBeltsTwoArms (Kabul 4; choices 5, 6, 7): as tappa_app, an event inside the /v1 runner's
// source marker is 'api' and names no actor; outside it 'panel' and its verified actor. The connected system's arm:
// refused for a business that is not connected (work_week_lock_api_needs_the_connection), with a panel actor in the
// transaction or on the row (work_week_lock_api_names_no_actor), for an unlock of a panel lock
// (work_week_lock_unlocks_its_own_source), and for a department of another venue (00161's unit pair). The panel's arm
// of a connected business: no lock (work_week_lock_follows_the_connection) and no unlock of the connected system's lock
// (work_week_lock_unlocks_its_own_source). CONTROLs: an unconnected business's panel lock; a connected business's api
// lock and api unlock of it; a connected business's panel unlock of a panel lock made before the connection; the
// escape route -- once the connection is taken away the panel unlocks the connected system's lock. Every probe is
// rolled back.
func TestWeekLockAPI00176_TheBeltsTwoArms(t *testing.T) {
	ctx, tx := opTx(t)
	w := wlNewWorld(t, ctx, tx)
	connect := func(q pgx.Tx, on bool) {
		t.Helper()
		aiExec(t, ctx, q, `UPDATE tenants SET rms_connected_at = CASE WHEN $2 THEN clock_timestamp() END WHERE id = $1`, w.km, on)
	}
	owner := w.owner
	insert := func(app pgx.Tx, action string, actor *uuid.UUID) error {
		_, err := app.Exec(ctx, `INSERT INTO work_week_locks (tenant_id, location_id, department_id, week_start, action, actor_id)
		                         VALUES ($1, $2, NULL, $3::date, $4, $5)`, w.km, w.kmVenue, w.monday, action, actor)
		return err
	}
	// mark sets the transaction's two markers as the panel (actor) or the /v1 runner (source) does.
	mark := func(app pgx.Tx, actor *uuid.UUID, api bool) {
		t.Helper()
		a, s := "", ""
		if actor != nil {
			a = actor.String()
		}
		if api {
			s = "api"
		}
		if _, err := app.Exec(ctx, `SELECT set_config('tappa.admin_actor', $1, true), set_config('tappa.admin_actor_source', $2, true)`, a, s); err != nil {
			t.Fatalf("mark the transaction: %v", err)
		}
	}
	newest := func(app pgx.Tx) (action, source string, actor *uuid.UUID) {
		t.Helper()
		if err := app.QueryRow(ctx, `SELECT action, source, actor_id FROM work_week_locks
		                              WHERE tenant_id = $1 AND location_id = $2 AND department_id IS NULL AND week_start = $3::date
		                              ORDER BY created_at DESC, id DESC LIMIT 1`, w.km, w.kmVenue, w.monday).Scan(&action, &source, &actor); err != nil {
			t.Fatalf("read the newest event: %v", err)
		}
		return action, source, actor
	}
	refused := func(err error, constraint, what string) {
		t.Helper()
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.ConstraintName != constraint {
			t.Errorf("%s: %v, want the belt's %s", what, err, constraint)
		}
	}
	// probe runs fn as tappa_app in KM's context in a savepoint of tx that is always rolled back; before runs first, as
	// the owner, in the same savepoint.
	probe := func(before func(sp pgx.Tx), fn func(app pgx.Tx) error) error {
		t.Helper()
		var err error
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
			if before != nil {
				before(sp)
			}
			err = aiApp(t, ctx, sp, w.km, fn)
		})
		return err
	}
	ownerAPILock := func(sp pgx.Tx) {
		aiExec(t, ctx, sp, `INSERT INTO work_week_locks (tenant_id, location_id, department_id, week_start, action, actor_id, source)
		                    VALUES ($1, $2, NULL, $3::date, 'lock', NULL, 'api')`, w.km, w.kmVenue, w.monday)
	}

	// The business is not connected.
	refused(probe(nil, func(app pgx.Tx) error {
		mark(app, nil, true)
		return insert(app, "lock", nil)
	}), "work_week_lock_api_needs_the_connection", "an unconnected business's api lock")
	mlPasses(t, probe(nil, func(app pgx.Tx) error {
		mark(app, &owner, false)
		if err := insert(app, "lock", &owner); err != nil {
			return err
		}
		if action, source, actor := newest(app); action != "lock" || source != "panel" || actor == nil || *actor != owner {
			t.Errorf("CONTROL: the panel lock reads %s %s %v, want a 'panel' lock naming the owner", action, source, actor)
		}
		return nil
	}), "CONTROL: an unconnected business's panel lock")
	mlPasses(t, probe(ownerAPILock, func(app pgx.Tx) error {
		mark(app, &owner, false)
		return insert(app, "unlock", &owner)
	}), "CONTROL (the escape route): an unconnected business's panel unlock of the connected system's lock")

	// The business is connected.
	on := func(sp pgx.Tx) { connect(sp, true) }
	mlPasses(t, probe(on, func(app pgx.Tx) error {
		mark(app, nil, true)
		if err := insert(app, "lock", nil); err != nil {
			return err
		}
		if action, source, actor := newest(app); action != "lock" || source != "api" || actor != nil {
			t.Errorf("CONTROL: the api lock reads %s %s %v, want an 'api' lock naming no actor", action, source, actor)
		}
		if err := insert(app, "unlock", nil); err != nil {
			return err
		}
		if action, source, _ := newest(app); action != "unlock" || source != "api" {
			t.Errorf("CONTROL: the api unlock reads %s %s, want an 'api' unlock", action, source)
		}
		return nil
	}), "CONTROL: a connected business's api lock and api unlock")
	refused(probe(on, func(app pgx.Tx) error {
		mark(app, &owner, true)
		return insert(app, "lock", nil)
	}), "work_week_lock_api_names_no_actor", "an api lock in a transaction naming a panel actor")
	refused(probe(on, func(app pgx.Tx) error {
		mark(app, nil, true)
		return insert(app, "lock", &owner)
	}), "work_week_lock_api_names_no_actor", "an api lock naming an actor on its row")
	refused(probe(func(sp pgx.Tx) {
		w.event(t, ctx, sp, "lock")
		connect(sp, true)
	}, func(app pgx.Tx) error {
		mark(app, nil, true)
		return insert(app, "unlock", nil)
	}), "work_week_lock_unlocks_its_own_source", "a connected system's unlock of a panel lock")
	other, dept := uuid.New(), uuid.New()
	refused(probe(func(sp pgx.Tx) {
		connect(sp, true)
		aiExec(t, ctx, sp, `INSERT INTO locations (id, tenant_id, name) VALUES ($1, $2, 'KM Store')`, other, w.km)
		aiExec(t, ctx, sp, `INSERT INTO departments (id, tenant_id, location_id, name) VALUES ($1, $2, $3, 'M17-47 Store floor')`, dept, w.km, other)
	}, func(app pgx.Tx) error {
		mark(app, nil, true)
		_, err := app.Exec(ctx, `INSERT INTO work_week_locks (tenant_id, location_id, department_id, week_start, action, actor_id)
		                         VALUES ($1, $2, $3, $4::date, 'lock', NULL)`, w.km, w.kmVenue, dept, w.monday)
		return err
	}), "work_week_lock_unit_pair", "an api lock of a department of another venue")
	refused(probe(on, func(app pgx.Tx) error {
		mark(app, &owner, false)
		return insert(app, "lock", &owner)
	}), "work_week_lock_follows_the_connection", "a connected business's panel lock")
	refused(probe(func(sp pgx.Tx) {
		ownerAPILock(sp)
		connect(sp, true)
	}, func(app pgx.Tx) error {
		mark(app, &owner, false)
		return insert(app, "unlock", &owner)
	}), "work_week_lock_unlocks_its_own_source", "a connected business's panel unlock of the connected system's lock")
	mlPasses(t, probe(func(sp pgx.Tx) {
		w.event(t, ctx, sp, "lock")
		connect(sp, true)
	}, func(app pgx.Tx) error {
		mark(app, &owner, false)
		return insert(app, "unlock", &owner)
	}), "CONTROL: a connected business's panel unlock of a panel lock made before the connection")
	// 00161's panel rules hold in the panel's arm of a connected business too: an unlock naming no verified actor.
	refused(probe(func(sp pgx.Tx) {
		w.event(t, ctx, sp, "lock")
		connect(sp, true)
	}, func(app pgx.Tx) error {
		mark(app, nil, false)
		return insert(app, "unlock", &owner)
	}), "work_week_lock_names_its_actor", "a connected business's panel unlock naming no verified actor")
}

// TestWeekLockAPI00176_TheSourceIsTheMarkers (choice 7 (y)): tappa_app holds SELECT on source and no INSERT -- an INSERT
// naming it is 42501 -- so its DEFAULT is the only writer: 'api' inside the /v1 runner's marker, 'panel' for every other
// value (a maintenance 'migration' marker included). The two CHECKs hold for every role, the owner included: a 'panel'
// event names an actor, an 'api' one names none, and no third source exists.
func TestWeekLockAPI00176_TheSourceIsTheMarkers(t *testing.T) {
	ctx, tx := opTx(t)
	w := wlNewWorld(t, ctx, tx)
	var sel, ins bool
	if err := tx.QueryRow(ctx, `SELECT has_column_privilege('tappa_app', 'public.work_week_locks', 'source', 'SELECT'),
	                                   has_column_privilege('tappa_app', 'public.work_week_locks', 'source', 'INSERT')`).Scan(&sel, &ins); err != nil {
		t.Fatal(err)
	}
	if !sel || ins {
		t.Errorf("tappa_app's privileges on source: SELECT %v, INSERT %v; want SELECT and no INSERT", sel, ins)
	}
	opWant(t, mlExec(t, ctx, tx, w.km, mlActor(w.owner),
		`INSERT INTO work_week_locks (tenant_id, location_id, department_id, week_start, action, actor_id, source)
		 VALUES ($1, $2, NULL, $3::date, 'lock', $4, 'panel')`, w.km, w.kmVenue, w.monday, w.owner), sqlstateInsufficientPrivi,
		"tappa_app naming source")

	for _, c := range []struct {
		marker string
		actor  *uuid.UUID
		want   string
	}{{"api", nil, "api"}, {"migration", &w.owner, "panel"}, {"", &w.owner, "panel"}, {"API", &w.owner, "panel"}} {
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
			aiExec(t, ctx, sp, `SELECT set_config('tappa.admin_actor_source', $1, true)`, c.marker)
			var got string
			if err := sp.QueryRow(ctx, `INSERT INTO work_week_locks (tenant_id, location_id, department_id, week_start, action, actor_id)
			                            VALUES ($1, $2, NULL, $3::date, 'lock', $4) RETURNING source`, w.km, w.kmVenue, w.monday, c.actor).Scan(&got); err != nil {
				t.Fatalf("an event under the marker %q: %v", c.marker, err)
			}
			if got != c.want {
				t.Errorf("an event under the marker %q is %q, want %q", c.marker, got, c.want)
			}
		})
	}
	for _, c := range []struct {
		what, source string
		actor        *uuid.UUID
		constraint   string
	}{
		{"a panel event naming no actor", "panel", nil, "work_week_locks_panel_names_an_actor"},
		{"an api event naming an actor", "api", &w.owner, "work_week_locks_panel_names_an_actor"},
		// No actor, so the pair CHECK holds and the refusal is the source CHECK alone.
		{"a third source", "operator", nil, "work_week_locks_source_known"},
	} {
		code, name := m11Constraint(opTry(t, ctx, tx, `INSERT INTO work_week_locks (tenant_id, location_id, department_id, week_start, action, actor_id, source)
		                                                VALUES ($1, $2, NULL, $3::date, 'lock', $4, $5)`, w.km, w.kmVenue, w.monday, c.actor, c.source))
		if code != sqlstateCheckViolation || name != c.constraint {
			t.Errorf("the owner's %s: %s %s, want %s %s", c.what, code, name, sqlstateCheckViolation, c.constraint)
		}
	}
}
