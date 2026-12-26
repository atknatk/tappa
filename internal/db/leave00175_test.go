package db

// leave00175_test.go -- M17-45's migration 00175 on real Postgres: the closed OAuth scope set gains leave:read, at its
// end, in all six SQL places (the four CHECKs and the subset test of op_register_oauth_client and
// op_set_oauth_client_scopes); both functions are 00173's bodies with the one array edited, checked by digest before
// they are replaced, and the four CHECKs are checked against 00173's texts; the approved leave's period index
// (leave_records_tenant_start_idx) comes with it; the Down refuses while a row carries leave:read (55000), refuses
// tappa_app at its runner guard (42501), and otherwise drops the index and gives 00173's CHECKs and bodies back byte for
// byte; the Up takes HEAD's again. The live bodies are 00175's: the newest migration's claim, taken over from 00173's
// test (the chain's rule; M17-47's 00176 takes it next).

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/store"
)

const (
	leaveReadFile = "00175_add_the_leave_read_scope.sql"
	// leaveReadMigration is 00175's number: its Down refuses while an OAuth row carries leave:read, and the /v1 leave
	// tests commit such rows.
	leaveReadMigration = 175
	// leaveReadScope is the literal of the one scope 00175 adds.
	leaveReadScope = `'{leave:read}'::text[]`
	// leaveReadIndex is the approved leave's period index 00175 builds on leave_records.
	leaveReadIndex = "leave_records_tenant_start_idx"
	// shiftsReadSet is the closed set's literal as 00173's CHECKs name it (nine words; 00175 appends leave:read).
	shiftsReadSet = `'{timesheets:read,employees:read,employees:write,locations:write,punches:read,employment:read,employment:write,manual-records:read,shifts:read}'::text[]`
)

// leaveReadSetAsideSQL lifts 00175's Down refusal inside a walk's transaction: every OAuth row carrying leave:read.
// The tables are one-way for every role, so the triggers are set aside for the statements; the rollback brings the
// rows back.
const leaveReadSetAsideSQL = `SET LOCAL session_replication_role = replica;
DELETE FROM public.oauth_tokens WHERE scopes && ` + leaveReadScope + `;
DELETE FROM public.oauth_codes WHERE scopes && ` + leaveReadScope + `;
DELETE FROM public.oauth_grants WHERE scopes && ` + leaveReadScope + `;
DELETE FROM public.oauth_clients WHERE allowed_scopes && ` + leaveReadScope + `;
SET LOCAL session_replication_role = origin;`

// leaveReadEdits is 00175's one edit to each of the two bodies: leave:read appended to the subset test's array.
var leaveReadEdits = [][2]string{{"'manual-records:read', 'shifts:read'])", "'manual-records:read', 'shifts:read', 'leave:read'])"}}

// leaveReadIndexDef is the index's definition as pg_indexes prints it; the empty text when it is absent.
const leaveReadIndexDef = `SELECT coalesce((SELECT indexdef FROM pg_indexes WHERE schemaname = 'public' AND indexname = '` + leaveReadIndex + `'), '')`

// TestLeaveRead00175_TheBodiesAre00173sWithTheOneEdit: 00175's op_register_oauth_client and op_set_oauth_client_scopes
// are 00173's Up bodies with exactly the one edit; the Up's precondition names 00173's digests; the Down gives each body
// back verbatim; and the live bodies are the newest migration's -- since 00176 (M17-47) rewrote them, 00176's, which
// TestWeekLockAPI00176_TheBodiesAre00175sWithTheOneEdit claims.
func TestLeaveRead00175_TheBodiesAre00173sWithTheOneEdit(t *testing.T) {
	ctx, tx := opTx(t)
	up, down := opMigrationSections(t, leaveReadFile)
	up173, _ := opMigrationSections(t, shiftsReadFile)
	for _, f := range shiftsReadFunctions {
		fn := f[0]
		ours, base := empBody(t, up, fn), empBody(t, up173, fn)
		if undone, missing := opUndo(ours, leaveReadEdits); len(missing) > 0 || undone != base {
			t.Errorf("00175's %s is not 00173's body with its one edit (edits not held exactly once: %v)", fn, missing)
		}
		// The digest the precondition compares is PostgreSQL's md5 of prosrc, so it is read from PostgreSQL.
		var sum string
		if err := tx.QueryRow(ctx, `SELECT md5($1::text)`, base).Scan(&sum); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(up, "IS DISTINCT FROM '"+sum+"'") {
			t.Errorf("00175's precondition does not name the digest of 00173's %s (%s)", fn, sum)
		}
		if empBody(t, down, fn) != base {
			t.Errorf("00175's Down does not give %s back verbatim", fn)
		}
		live, _ := shiftsReadLive(t, ctx, tx, f[1])
		if live != opNewestUpBody(t, fn) {
			t.Errorf("the live %s is not its newest migration's body", fn)
		}
	}
}

// TestLeaveRead00175_OpensWithASecondsLockTimeout (the hot table rule): the Up and the Down open with lock_timeout and
// take their tables in their next statement -- the Up the four OAuth tables, the Down those four and leave_records (its
// DROP INDEX is ACCESS EXCLUSIVE). The Down's one allowed step between them is its runner guard, and that guard reads
// the catalog, no table. Both sections name those five tables and no other; the Up's index build is its last statement.
func TestLeaveRead00175_OpensWithASecondsLockTimeout(t *testing.T) {
	const four = "public.oauth_clients, public.oauth_grants, public.oauth_codes, public.oauth_tokens"
	locks := map[string]string{
		"Up":   "LOCK TABLE " + four + " IN ACCESS EXCLUSIVE MODE;",
		"Down": "LOCK TABLE " + four + ", public.leave_records IN ACCESS EXCLUSIVE MODE;",
	}
	up, down := opMigrationSections(t, leaveReadFile)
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
		ok := len(stmts) == want && stmts[0] == "SET LOCAL lock_timeout = '1s';" && stmts[want-1] == locks[name]
		if ok && name == "Down" {
			guard := stmts[1]
			ok = strings.HasPrefix(guard, "DO $$") && strings.Contains(guard, "rolsuper OR rolbypassrls") &&
				strings.Contains(guard, "'insufficient_privilege'") && !strings.Contains(guard, "public.")
		}
		if !ok {
			t.Errorf("00175's %s opens with %q, want lock_timeout, (the Down's runner guard,) then the one LOCK TABLE", name, stmts)
		}
		// The Up's scratch twin of 00173's CHECKs (a TEMP table, CREATE and DROP) is named but never locked or kept.
		got := slices.DeleteFunc(downTables(section), func(n string) bool { return n == "m00175_expected_scope_checks" })
		slices.Sort(got)
		got = slices.Compact(got)
		if five := []string{"leave_records", "oauth_clients", "oauth_codes", "oauth_grants", "oauth_tokens"}; !slices.Equal(got, five) {
			t.Errorf("00175's %s names %v, want %v", name, got, five)
		}
	}
	const build = "CREATE INDEX " + leaveReadIndex + " ON public.leave_records (tenant_id, start_date, id);"
	if strings.Count(up, build) != 1 || !strings.HasSuffix(strings.TrimSpace(up), build) {
		t.Errorf("00175's Up does not end with its one index build %q", build)
	}
}

// TestLeaveRead00175_TheScopeSetIsOneSet (Kabul 8): an app registers with leave:read, an app's set widens to it, a
// grant carries it; the live subset tests of both functions name exactly the CHECKs' set (oauthScopeSet) -- leave:read
// last until 00176 (M17-47) appended weeks:write.
func TestLeaveRead00175_TheScopeSetIsOneSet(t *testing.T) {
	ctx, tx := opTx(t)
	w := newOAuthWorld(t, ctx, tx)
	hash, _ := opNewSession(t, ctx, tx, w.operator.id, true)
	if err := opExecAs(t, ctx, tx, "tappa_operator", registerOAuthClientSQL, hash, "App leave:read", []string{oauthGoodRedirect},
		[]string{"timesheets:read", "leave:read"}, randHash(t), "tt_cs_live_AbCd"); err != nil {
		t.Errorf("register an app with leave:read: %v", err)
	}
	if err := opExecAs(t, ctx, tx, "tappa_operator", setOAuthClientScopesSQL, hash, w.client, []string{"timesheets:read", "leave:read"}); err != nil {
		t.Errorf("widen an app to leave:read: %v", err)
	}
	if got := empScopes(t, ctx, tx, w.client); !slices.Equal(got, []string{"leave:read", "timesheets:read"}) {
		t.Errorf("the widened app holds %v, want [leave:read timesheets:read]", got)
	}
	w.grant(t, ctx, tx, []string{"leave:read"})
	if !slices.Contains(oauthScopeSet, "leave:read") {
		t.Fatalf("PREMISE: oauthScopeSet does not hold leave:read: %v", oauthScopeSet)
	}
	for _, f := range shiftsReadFunctions {
		src, _ := shiftsReadLive(t, ctx, tx, f[1])
		if words := shiftsReadSubset(t, src, f[0]); !slices.Equal(words, oauthScopeSet) {
			t.Errorf("the live %s's set is %v, want the CHECKs' %v", f[0], words, oauthScopeSet)
		}
	}
}

// TestLeaveRead00175_TheDown (Kabul 8): over an app, a grant, a code or a token carrying leave:read -- each arm alone --
// it refuses (55000) and changes nothing, the index included; as tappa_app it refuses at its runner guard (42501); run,
// the index is gone, the four CHECKs are 00173's texts, VALID, and both functions 00173's bodies, owner and grants as
// they were; the Up's precondition refuses a body or a CHECK that drifted after 00173 (55000 naming the rebase) and
// changes nothing; the Up again gives HEAD's CHECKs, bodies and index back. The refusals are read at HEAD; 00176
// (M17-47) rewrites the same six places on top of 00175's, so its Down runs before 00175's and its Up after.
func TestLeaveRead00175_TheDown(t *testing.T) {
	ctx, tx := opTx(t)
	up, down := opMigrationSections(t, leaveReadFile)
	up173, _ := opMigrationSections(t, shiftsReadFile)
	up176, down176 := opMigrationSections(t, weekLockAPIFile)
	up177, down177 := opMigrationSections(t, shiftsWriteScopeFile)
	tables := slices.Concat(downTables(down), downTables(down176), downTables(down177))
	slices.Sort(tables)
	tables = slices.Compact(tables)
	lockForDowns(t, ctx, tx, tables)
	aiExec(t, ctx, tx, leaveReadSetAsideSQL)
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
		for _, f := range shiftsReadFunctions {
			src, contract := shiftsReadLive(t, ctx, q, f[1])
			out[f[0]] = [2]string{src, contract}
		}
		return out
	}
	index := func(q pgx.Tx) string {
		t.Helper()
		var def string
		if err := q.QueryRow(ctx, leaveReadIndexDef).Scan(&def); err != nil {
			t.Fatalf("read the period index: %v", err)
		}
		return def
	}
	headChecks, headBodies, headIndex := checks(tx), bodies(tx), index(tx)
	for name, def := range headChecks {
		if !strings.Contains(def, ",shifts:read,leave:read,weeks:write,shifts:write}'::text[]") {
			t.Fatalf("PREMISE: at HEAD %s is %s", name, def)
		}
	}
	if !strings.Contains(headIndex, "ON public.leave_records USING btree (tenant_id, start_date, id)") {
		t.Fatalf("PREMISE: at HEAD the period index is %q", headIndex)
	}

	w := newOAuthWorld(t, ctx, tx)
	hash, _ := opNewSession(t, ctx, tx, w.operator.id, true)
	for _, c := range []struct {
		what  string
		table string
		plant func(sp pgx.Tx)
	}{
		{"an app allowed leave:read", "oauth_clients", func(sp pgx.Tx) {
			if err := opExecAs(t, ctx, sp, "tappa_operator", setOAuthClientScopesSQL, hash, w.client, []string{"leave:read"}); err != nil {
				t.Fatalf("widen the app: %v", err)
			}
		}},
		// The grant's arm alone too: its access token carries an approved scope, never leave:read.
		{"a grant with leave:read", "oauth_grants", func(sp pgx.Tx) {
			w.grantScoped(t, ctx, sp, []string{"leave:read"}, []string{"timesheets:read"})
		}},
		// The code's and the token's arms alone: neither row's grant nor app carries the scope.
		{"a code with leave:read", "oauth_codes", func(sp pgx.Tx) {
			if _, err := sp.Exec(ctx, `INSERT INTO oauth_codes (tenant_id, code_hash, client_id, created_by, redirect_uri, scopes, code_challenge)
			                           VALUES ($1, $2, $3, $4, $5, '{leave:read}', $6)`,
				w.tenant, randHash(t), w.client, w.owner, oauthGoodRedirect, strings.Repeat("c", 43)); err != nil {
				t.Fatalf("write a code: %v", err)
			}
		}},
		{"a token with leave:read", "oauth_tokens", func(sp pgx.Tx) {
			grant, _, _ := w.grant(t, ctx, sp, []string{"timesheets:read"})
			if err := oauthAs(t, ctx, sp, w.tenant, func(q *store.Queries, _ pgx.Tx) error {
				_, err := q.InsertOAuthToken(ctx, store.InsertOAuthTokenParams{TenantID: w.tenant, GrantID: grant, Kind: "access",
					TokenHash: randHash(t), Scopes: []string{"leave:read"}})
				return err
			}); err != nil {
				t.Fatalf("write a token: %v", err)
			}
		}},
	} {
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
			c.plant(sp)
			carriedByOneTable(t, ctx, sp, "leave:read", c.table, c.what)
			err := opTry(t, ctx, sp, down)
			var pg *pgconn.PgError
			if !errors.As(err, &pg) || pg.Code != sqlstatePrerequisiteState ||
				!strings.Contains(pg.Message, "migration 00175 Down: an app, a grant, a code or a token carries leave:read") ||
				!strings.Contains(pg.Message, "Nothing was changed.") {
				t.Fatalf("the Down over %s answered %v, want 55000 naming 00175's refusal", c.what, err)
			}
			if !maps.Equal(checks(sp), headChecks) || !maps.Equal(bodies(sp), headBodies) || index(sp) != headIndex {
				t.Errorf("the refused Down over %s changed a CHECK, a body or the index", c.what)
			}
		})
	}
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		err := opAs(t, ctx, sp, "tappa_app", func(app pgx.Tx) error {
			_, err := app.Conn().PgConn().Exec(ctx, down).ReadAll()
			return err
		})
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != sqlstateInsufficientPrivi || !strings.Contains(pg.Message, "migration 00175 Down: the running role") {
			t.Fatalf("the Down as tappa_app answered %v, want 42501 naming 00175's runner guard", err)
		}
	})

	// THE NO-REFUSAL ARM (the coordinator's addition, 2026-12-25): a row carrying shifts:read -- 00173's scope, which
	// this Down keeps -- is no refusal; the Down runs over it and the row is still there, valid under 00173's CHECKs.
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		grant, _, _ := w.grant(t, ctx, sp, []string{"shifts:read"})
		if err := opTry(t, ctx, sp, down); err != nil {
			t.Fatalf("the Down over a shifts:read grant alone answered %v, want it to run", err)
		}
		if n := opInt(t, ctx, sp, `SELECT count(*) FROM public.oauth_grants WHERE id = $1 AND scopes = '{shifts:read}'`, grant); n != 1 {
			t.Errorf("after the Down the shifts:read grant is there %d time(s), want once", n)
		}
		if index(sp) != "" {
			t.Error("the Down over a shifts:read grant left the period index")
		}
	})

	opRunSection(t, ctx, tx, down177, "00177's Down")
	opRunSection(t, ctx, tx, down176, "00176's Down")
	opRunSection(t, ctx, tx, down, "00175's Down")
	if extra := strongTableLocksOutside(t, ctx, tx, tables); len(extra) > 0 {
		t.Errorf("the Down took a strong lock on %v, outside the tables it names", extra)
	}
	if !strings.Contains(up173, shiftsReadSet) {
		t.Fatal("PREMISE: 00173 names the nine-word set")
	}
	for name, def := range checks(tx) {
		if !strings.Contains(def, shiftsReadSet) || strings.Contains(def, "leave:read") {
			t.Errorf("after the Down %s is %s, want 00173's set", name, def)
		}
	}
	for name, b := range bodies(tx) {
		if b[0] != empBody(t, up173, name) {
			t.Errorf("after the Down %s is not 00173's body", name)
		}
		if b[1] != headBodies[name][1] {
			t.Errorf("after the Down %s's owner and grants are %s, want HEAD's %s", name, b[1], headBodies[name][1])
		}
	}
	if got := index(tx); got != "" {
		t.Errorf("after the Down the period index is %q, want none", got)
	}

	// The Up's precondition (00173's way): a replaced body that changed after 00173 is 55000 naming the rebase, before
	// anything is written -- the CHECKs are still 00173's and no index is built after each refusal.
	at173 := checks(tx)
	for _, f := range shiftsReadFunctions {
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
			drift := strings.Replace(empCreate(t, up173, f[0]), "\nBEGIN\n", "\nBEGIN\n    -- a later migration's edit\n", 1)
			if !strings.Contains(drift, "a later migration's edit") {
				t.Fatalf("PREMISE: the drift of %s changes nothing", f[0])
			}
			aiExec(t, ctx, sp, drift)
			err := opTry(t, ctx, sp, up)
			var pg *pgconn.PgError
			if !errors.As(err, &pg) || pg.Code != sqlstatePrerequisiteState || !strings.Contains(pg.Message, "migration 00175 (M17-45)") ||
				!strings.Contains(pg.Message, "rebase this file onto it") || !strings.Contains(pg.Message, "Nothing was changed.") {
				t.Errorf("the Up over a drifted %s answered %v, want 55000 naming 00175's precondition", f[0], err)
			}
			if !maps.Equal(checks(sp), at173) || index(sp) != "" {
				t.Errorf("the refused Up over a drifted %s changed a CHECK or built the index", f[0])
			}
		})
	}

	// The CHECKs' half of the precondition (the chain's rule): a scope CHECK that changed after 00173 is the same 55000,
	// and the drifted CHECK is left as it was.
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
			if maps.Equal(drifted, at173) {
				t.Fatalf("PREMISE: the drift of %s changes nothing", c[1])
			}
			err := opTry(t, ctx, sp, up)
			var pg *pgconn.PgError
			if !errors.As(err, &pg) || pg.Code != sqlstatePrerequisiteState || !strings.Contains(pg.Message, "migration 00175 (M17-45)") ||
				!strings.Contains(pg.Message, "four scope CHECKs") || !strings.Contains(pg.Message, "rebase this file onto it") {
				t.Errorf("the Up over a drifted %s answered %v, want 55000 naming 00175's CHECK precondition", c[1], err)
			}
			if !maps.Equal(checks(sp), drifted) {
				t.Errorf("the refused Up over a drifted %s changed a CHECK", c[1])
			}
		})
	}

	opRunSection(t, ctx, tx, up, "00175's Up again")
	opRunSection(t, ctx, tx, up176, "00176's Up again")
	opRunSection(t, ctx, tx, up177, "00177's Up again")
	if got := checks(tx); !maps.Equal(got, headChecks) {
		t.Errorf("after the Up the scope CHECKs are %v, want HEAD's %v", got, headChecks)
	}
	if got := bodies(tx); !maps.Equal(got, headBodies) {
		t.Error("after the Up a function's body, owner or grants are not HEAD's")
	}
	if got := index(tx); got != headIndex {
		t.Errorf("after the Up the period index is %q, want HEAD's %q", got, headIndex)
	}
}
