package db

// shiftswrite00177_test.go -- M17-44b's migration 00177 on real Postgres: the closed OAuth scope set gains
// shifts:write, at its end, in all six SQL places (the four CHECKs and the subset test of op_register_oauth_client and
// op_set_oauth_client_scopes); both functions are 00176's bodies with the one array edited, checked by digest before
// they are replaced, and the four CHECKs are checked against 00176's texts; the Down refuses while a row carries
// shifts:write (55000), refuses tappa_app at its runner guard (42501), and otherwise gives 00176's CHECKs and bodies
// back byte for byte; the Up takes HEAD's again. The live bodies are 00177's: the newest migration's claim, taken over
// from 00176's test (the chain's rule). USER 2026-12-26: yes (S2: the scope's name and sentence).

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
	shiftsWriteScopeFile = "00177_add_the_shifts_write_scope.sql"
	// shiftsWriteScopeMigration is 00177's number: its Down refuses while an OAuth row carries shifts:write, and the
	// /v1 plan write's tests commit such rows.
	shiftsWriteScopeMigration = 177
	// shiftsWriteScope is the literal of the one scope 00177 adds.
	shiftsWriteScope = `'{shifts:write}'::text[]`
	// weeksWriteSet is the closed set's literal as 00176's CHECKs name it (eleven words; 00177 appends shifts:write).
	weeksWriteSet = "'{timesheets:read,employees:read,employees:write,locations:write,punches:read,employment:read,employment:write,manual-records:read,shifts:read,leave:read,weeks:write}'"
)

// shiftsWriteScopeSetAsideSQL lifts 00177's Down refusal inside a walk's transaction: every OAuth row carrying
// shifts:write. The tables are one-way for every role, so the triggers are set aside for the statements; the rollback
// brings the rows back.
const shiftsWriteScopeSetAsideSQL = `SET LOCAL session_replication_role = replica;
DELETE FROM public.oauth_tokens WHERE scopes && ` + shiftsWriteScope + `;
DELETE FROM public.oauth_codes WHERE scopes && ` + shiftsWriteScope + `;
DELETE FROM public.oauth_grants WHERE scopes && ` + shiftsWriteScope + `;
DELETE FROM public.oauth_clients WHERE allowed_scopes && ` + shiftsWriteScope + `;
SET LOCAL session_replication_role = origin;`

// shiftsWriteScopeEdits is 00177's one edit to each of the two bodies: shifts:write appended to the subset test's array.
var shiftsWriteScopeEdits = [][2]string{{"'weeks:write'])", "'weeks:write', 'shifts:write'])"}}

// TestShiftsWrite00177_TheBodiesAre00176sWithTheOneEdit: 00177's op_register_oauth_client and
// op_set_oauth_client_scopes are 00176's Up bodies with exactly the one edit; the Up's precondition names 00176's
// digests; the Down gives each body back verbatim; and the live bodies are the newest migration's -- 00177's.
func TestShiftsWrite00177_TheBodiesAre00176sWithTheOneEdit(t *testing.T) {
	ctx, tx := opTx(t)
	up, down := opMigrationSections(t, shiftsWriteScopeFile)
	up176, _ := opMigrationSections(t, weekLockAPIFile)
	for _, f := range shiftsReadFunctions {
		fn := f[0]
		ours, base := empBody(t, up, fn), empBody(t, up176, fn)
		if undone, missing := opUndo(ours, shiftsWriteScopeEdits); len(missing) > 0 || undone != base {
			t.Errorf("00177's %s is not 00176's body with its one edit (edits not held exactly once: %v)", fn, missing)
		}
		// The digest the precondition compares is PostgreSQL's md5 of prosrc, so it is read from PostgreSQL.
		var sum string
		if err := tx.QueryRow(ctx, `SELECT md5($1::text)`, base).Scan(&sum); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(up, "IS DISTINCT FROM '"+sum+"'") {
			t.Errorf("00177's precondition does not name the digest of 00176's %s (%s)", fn, sum)
		}
		if empBody(t, down, fn) != base {
			t.Errorf("00177's Down does not give %s back verbatim", fn)
		}
		live, _ := shiftsReadLive(t, ctx, tx, f[1])
		if live != opNewestUpBody(t, fn) || live != ours {
			t.Errorf("the live %s is not 00177's body (or 00177 is not its newest definition)", fn)
		}
	}
}

// TestShiftsWrite00177_OpensWithASecondsLockTimeout (the lock rule, K-e): the Up and the Down open with lock_timeout and
// take the four OAuth tables in their next statement; the Down's one allowed step between them is its runner guard, and
// that guard reads the catalog, no table. Both sections name those four tables and no other -- no plan table: no scope
// walk locks the plan (00174's lesson).
func TestShiftsWrite00177_OpensWithASecondsLockTimeout(t *testing.T) {
	const lock = "LOCK TABLE public.oauth_clients, public.oauth_grants, public.oauth_codes, public.oauth_tokens IN ACCESS EXCLUSIVE MODE;"
	up, down := opMigrationSections(t, shiftsWriteScopeFile)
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
		ok := len(stmts) == want && stmts[0] == "SET LOCAL lock_timeout = '1s';" && stmts[want-1] == lock
		if ok && name == "Down" {
			guard := stmts[1]
			ok = strings.HasPrefix(guard, "DO $$") && strings.Contains(guard, "rolsuper OR rolbypassrls") &&
				strings.Contains(guard, "'insufficient_privilege'") && !strings.Contains(guard, "public.")
		}
		if !ok {
			t.Errorf("00177's %s opens with %q, want lock_timeout, (the Down's runner guard,) then the one LOCK TABLE", name, stmts)
		}
		// The Up's scratch twin of 00176's CHECKs (a TEMP table, CREATE and DROP) is named but never locked or kept.
		got := slices.DeleteFunc(downTables(section), func(n string) bool { return n == "m00177_expected_scope_checks" })
		slices.Sort(got)
		got = slices.Compact(got)
		if four := []string{"oauth_clients", "oauth_codes", "oauth_grants", "oauth_tokens"}; !slices.Equal(got, four) {
			t.Errorf("00177's %s names %v, want %v", name, got, four)
		}
	}
}

// TestShiftsWrite00177_TheScopeSetIsOneSet (Kabul 13): an app registers with shifts:write, an app's set widens to it, a
// grant carries it; the live subset tests of both functions name exactly the CHECKs' set (oauthScopeSet), shifts:write
// last.
func TestShiftsWrite00177_TheScopeSetIsOneSet(t *testing.T) {
	ctx, tx := opTx(t)
	w := newOAuthWorld(t, ctx, tx)
	hash, _ := opNewSession(t, ctx, tx, w.operator.id, true)
	if err := opExecAs(t, ctx, tx, "tappa_operator", registerOAuthClientSQL, hash, "App shifts:write", []string{oauthGoodRedirect},
		[]string{"shifts:read", "shifts:write"}, randHash(t), "tt_cs_live_AbCd"); err != nil {
		t.Errorf("register an app with shifts:write: %v", err)
	}
	if err := opExecAs(t, ctx, tx, "tappa_operator", setOAuthClientScopesSQL, hash, w.client, []string{"timesheets:read", "shifts:write"}); err != nil {
		t.Errorf("widen an app to shifts:write: %v", err)
	}
	if got := empScopes(t, ctx, tx, w.client); !slices.Equal(got, []string{"shifts:write", "timesheets:read"}) {
		t.Errorf("the widened app holds %v, want [shifts:write timesheets:read]", got)
	}
	w.grant(t, ctx, tx, []string{"shifts:write"})
	if oauthScopeSet[len(oauthScopeSet)-1] != "shifts:write" {
		t.Fatalf("PREMISE: oauthScopeSet does not end with shifts:write: %v", oauthScopeSet)
	}
	for _, f := range shiftsReadFunctions {
		src, _ := shiftsReadLive(t, ctx, tx, f[1])
		if words := shiftsReadSubset(t, src, f[0]); !slices.Equal(words, oauthScopeSet) {
			t.Errorf("the live %s's set is %v, want the CHECKs' %v", f[0], words, oauthScopeSet)
		}
	}
}

// TestShiftsWrite00177_TheDown (Kabul 14): over an app, a grant, a code or a token carrying shifts:write -- each arm
// alone -- it refuses (55000) and changes nothing; as tappa_app it refuses at its runner guard (42501); a row carrying
// weeks:write (00176's scope, which this Down keeps) is no refusal; run, the four CHECKs are 00176's texts, VALID, and
// both functions 00176's bodies, owner and grants as they were; the Up's precondition refuses a body or a CHECK that
// drifted after 00176 (55000 naming the rebase) and changes nothing; the Up again gives HEAD's CHECKs and bodies back.
func TestShiftsWrite00177_TheDown(t *testing.T) {
	ctx, tx := opTx(t)
	up, down := opMigrationSections(t, shiftsWriteScopeFile)
	up176, _ := opMigrationSections(t, weekLockAPIFile)
	tables := downTables(down)
	slices.Sort(tables)
	tables = slices.Compact(tables)
	lockForDowns(t, ctx, tx, tables)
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
	headChecks, headBodies := checks(tx), bodies(tx)
	for name, def := range headChecks {
		if !strings.Contains(def, ",leave:read,weeks:write,shifts:write}'::text[]") {
			t.Fatalf("PREMISE: at HEAD %s is %s", name, def)
		}
	}

	w := newOAuthWorld(t, ctx, tx)
	hash, _ := opNewSession(t, ctx, tx, w.operator.id, true)
	for _, c := range []struct {
		what  string
		table string
		plant func(sp pgx.Tx)
	}{
		{"an app allowed shifts:write", "oauth_clients", func(sp pgx.Tx) {
			if err := opExecAs(t, ctx, sp, "tappa_operator", setOAuthClientScopesSQL, hash, w.client, []string{"shifts:write"}); err != nil {
				t.Fatalf("widen the app: %v", err)
			}
		}},
		// The grant's arm alone too: its access token carries another scope, never shifts:write.
		{"a grant with shifts:write", "oauth_grants", func(sp pgx.Tx) {
			w.grantScoped(t, ctx, sp, []string{"shifts:write"}, []string{"timesheets:read"})
		}},
		// The code's and the token's arms alone: neither row's grant nor app carries the scope.
		{"a code with shifts:write", "oauth_codes", func(sp pgx.Tx) {
			if _, err := sp.Exec(ctx, `INSERT INTO oauth_codes (tenant_id, code_hash, client_id, created_by, redirect_uri, scopes, code_challenge)
			                           VALUES ($1, $2, $3, $4, $5, '{shifts:write}', $6)`,
				w.tenant, randHash(t), w.client, w.owner, oauthGoodRedirect, strings.Repeat("c", 43)); err != nil {
				t.Fatalf("write a code: %v", err)
			}
		}},
		{"a token with shifts:write", "oauth_tokens", func(sp pgx.Tx) {
			grant, _, _ := w.grant(t, ctx, sp, []string{"timesheets:read"})
			if err := oauthAs(t, ctx, sp, w.tenant, func(q *store.Queries, _ pgx.Tx) error {
				_, err := q.InsertOAuthToken(ctx, store.InsertOAuthTokenParams{TenantID: w.tenant, GrantID: grant, Kind: "access",
					TokenHash: randHash(t), Scopes: []string{"shifts:write"}})
				return err
			}); err != nil {
				t.Fatalf("write a token: %v", err)
			}
		}},
	} {
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
			c.plant(sp)
			carriedByOneTable(t, ctx, sp, "shifts:write", c.table, c.what)
			err := opTry(t, ctx, sp, down)
			var pg *pgconn.PgError
			if !errors.As(err, &pg) || pg.Code != sqlstatePrerequisiteState ||
				!strings.Contains(pg.Message, "migration 00177 Down: an app, a grant, a code or a token carries shifts:write") ||
				!strings.Contains(pg.Message, "Nothing was changed.") {
				t.Fatalf("the Down over %s answered %v, want 55000 naming 00177's refusal", c.what, err)
			}
			if !maps.Equal(checks(sp), headChecks) || !maps.Equal(bodies(sp), headBodies) {
				t.Errorf("the refused Down over %s changed a CHECK or a body", c.what)
			}
		})
	}
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		err := opAs(t, ctx, sp, "tappa_app", func(app pgx.Tx) error {
			_, err := app.Conn().PgConn().Exec(ctx, down).ReadAll()
			return err
		})
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != sqlstateInsufficientPrivi || !strings.Contains(pg.Message, "migration 00177 Down: the running role") {
			t.Fatalf("the Down as tappa_app answered %v, want 42501 naming 00177's runner guard", err)
		}
	})

	// THE NO-REFUSAL ARM: a row carrying weeks:write -- 00176's scope, which this Down keeps -- is no refusal; the Down
	// runs over it and the row is still there, valid under 00176's CHECKs.
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		grant, _, _ := w.grant(t, ctx, sp, []string{"weeks:write"})
		if err := opTry(t, ctx, sp, down); err != nil {
			t.Fatalf("the Down over a weeks:write grant alone answered %v, want it to run", err)
		}
		if n := opInt(t, ctx, sp, `SELECT count(*) FROM public.oauth_grants WHERE id = $1 AND scopes = '{weeks:write}'`, grant); n != 1 {
			t.Errorf("after the Down the weeks:write grant is there %d time(s), want once", n)
		}
	})

	opRunSection(t, ctx, tx, down, "00177's Down")
	if extra := strongTableLocksOutside(t, ctx, tx, tables); len(extra) > 0 {
		t.Errorf("the Down took a strong lock on %v, outside the tables it names", extra)
	}
	if !strings.Contains(up176, weeksWriteSet) {
		t.Fatal("PREMISE: 00176 names the eleven-word set")
	}
	for name, def := range checks(tx) {
		if !strings.Contains(def, weeksWriteSet) || strings.Contains(def, "shifts:write") {
			t.Errorf("after the Down %s is %s, want 00176's set", name, def)
		}
	}
	for name, b := range bodies(tx) {
		if b[0] != empBody(t, up176, name) {
			t.Errorf("after the Down %s is not 00176's body", name)
		}
		if b[1] != headBodies[name][1] {
			t.Errorf("after the Down %s's owner and grants are %s, want HEAD's %s", name, b[1], headBodies[name][1])
		}
	}

	// The Up's precondition (00176's way): a replaced body that changed after 00176 is 55000 naming the rebase, before
	// anything is written -- the CHECKs are still 00176's after each refusal.
	at176 := checks(tx)
	for _, f := range shiftsReadFunctions {
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
			drift := strings.Replace(empCreate(t, up176, f[0]), "\nBEGIN\n", "\nBEGIN\n    -- a later migration's edit\n", 1)
			if !strings.Contains(drift, "a later migration's edit") {
				t.Fatalf("PREMISE: the drift of %s changes nothing", f[0])
			}
			aiExec(t, ctx, sp, drift)
			err := opTry(t, ctx, sp, up)
			var pg *pgconn.PgError
			if !errors.As(err, &pg) || pg.Code != sqlstatePrerequisiteState || !strings.Contains(pg.Message, "migration 00177 (M17-44b)") ||
				!strings.Contains(pg.Message, "rebase this file onto it") || !strings.Contains(pg.Message, "Nothing was changed.") {
				t.Errorf("the Up over a drifted %s answered %v, want 55000 naming 00177's precondition", f[0], err)
			}
			if !maps.Equal(checks(sp), at176) {
				t.Errorf("the refused Up over a drifted %s changed a CHECK", f[0])
			}
		})
	}

	// The CHECKs' half of the precondition (the chain's rule): a scope CHECK that changed after 00176 is the same 55000,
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
			if maps.Equal(drifted, at176) {
				t.Fatalf("PREMISE: the drift of %s changes nothing", c[1])
			}
			err := opTry(t, ctx, sp, up)
			var pg *pgconn.PgError
			if !errors.As(err, &pg) || pg.Code != sqlstatePrerequisiteState || !strings.Contains(pg.Message, "migration 00177 (M17-44b)") ||
				!strings.Contains(pg.Message, "four scope CHECKs") || !strings.Contains(pg.Message, "rebase this file onto it") {
				t.Errorf("the Up over a drifted %s answered %v, want 55000 naming 00177's CHECK precondition", c[1], err)
			}
			if !maps.Equal(checks(sp), drifted) {
				t.Errorf("the refused Up over a drifted %s changed a CHECK", c[1])
			}
		})
	}

	opRunSection(t, ctx, tx, up, "00177's Up again")
	if got := checks(tx); !maps.Equal(got, headChecks) {
		t.Errorf("after the Up the scope CHECKs are %v, want HEAD's %v", got, headChecks)
	}
	if got := bodies(tx); !maps.Equal(got, headBodies) {
		t.Error("after the Up a function's body, owner or grants are not HEAD's")
	}
}
