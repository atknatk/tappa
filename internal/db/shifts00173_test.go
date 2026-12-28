package db

// shifts00173_test.go -- M17-44's migration 00173 on real Postgres: the closed OAuth scope set gains shifts:read, at its
// end, in all six SQL places (the four CHECKs and the subset test of op_register_oauth_client and
// op_set_oauth_client_scopes); both functions are 00167's bodies with the one array edited, checked by digest before
// they are replaced; the Down refuses while a row carries shifts:read (55000), refuses tappa_app at its runner guard
// (42501), and otherwise gives 00167's CHECKs and bodies back byte for byte; the Up takes HEAD's again. Since 00175
// (M17-45) appended leave:read on top of 00173's bodies and CHECKs, HEAD is 00175's: the Down's walk runs 00175's Down
// first and its Up last, and the newest-body claim is 00175's test's (TestLeaveRead00175_TheBodiesAre00173sWithTheOneEdit).

import (
	"context"
	"errors"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/store"
)

const (
	shiftsReadFile = "00173_add_the_shifts_read_scope.sql"
	// shiftsReadMigration is 00173's number: its Down refuses while an OAuth row carries shifts:read, and the /v1
	// shifts tests commit such rows.
	shiftsReadMigration = 173
	// shiftsReadScope is the literal of the one scope 00173 adds.
	shiftsReadScope = `'{shifts:read}'::text[]`
)

// shiftsReadSetAsideSQL lifts 00173's Down refusal inside a walk's transaction: every OAuth row carrying shifts:read.
// The tables are one-way for every role, so the triggers are set aside for the statements; the rollback brings the
// rows back.
const shiftsReadSetAsideSQL = `SET LOCAL session_replication_role = replica;
DELETE FROM public.oauth_tokens WHERE scopes && ` + shiftsReadScope + `;
DELETE FROM public.oauth_codes WHERE scopes && ` + shiftsReadScope + `;
DELETE FROM public.oauth_grants WHERE scopes && ` + shiftsReadScope + `;
DELETE FROM public.oauth_clients WHERE allowed_scopes && ` + shiftsReadScope + `;
SET LOCAL session_replication_role = origin;`

// shiftsReadEdits is 00173's one edit to each of the two bodies: shifts:read appended to the subset test's array.
var shiftsReadEdits = [][2]string{{"'manual-records:read'])", "'manual-records:read', 'shifts:read'])"}}

// shiftsReadFunctions are the two functions 00173 replaces, by name and signature.
var shiftsReadFunctions = [][2]string{
	{"op_register_oauth_client", "public.op_register_oauth_client(text, text, text[], text[], text, text)"},
	{"op_set_oauth_client_scopes", "public.op_set_oauth_client_scopes(text, uuid, text[])"},
}

// shiftsReadScopeChecks are the four CHECKs that name the closed set, by table.
var shiftsReadScopeChecks = [][2]string{{"oauth_clients", "oauth_clients_allowed_scopes_shape"}, {"oauth_grants", "oauth_grants_scopes_shape"},
	{"oauth_codes", "oauth_codes_scopes_shape"}, {"oauth_tokens", "oauth_tokens_scopes_shape"}}

// shiftsReadSubset reads the words of the subset test (p_scopes <@ ARRAY[...]) in a function's body.
func shiftsReadSubset(t *testing.T, src, fn string) []string {
	t.Helper()
	m := regexp.MustCompile(`(?s)p_scopes <@ ARRAY\[(.*?)\]`).FindStringSubmatch(src)
	if m == nil {
		t.Fatalf("%s carries no subset test", fn)
	}
	var words []string
	for _, q := range regexp.MustCompile(`'([^']*)'`).FindAllStringSubmatch(m[1], -1) {
		words = append(words, q[1])
	}
	return words
}

// shiftsReadLive reads a function's live body, its owner and its ACL by signature (resolved when the read runs: a
// parse-time regprocedure literal would be cached by pgx).
func shiftsReadLive(t *testing.T, ctx context.Context, q opQuerier, signature string) (src, contract string) {
	t.Helper()
	if err := q.QueryRow(ctx, `SELECT p.prosrc, pg_get_userbyid(p.proowner) || ' ' || coalesce(p.proacl::text, '-')
	                             FROM pg_proc AS p WHERE p.oid = to_regprocedure($1)`, signature).Scan(&src, &contract); err != nil {
		t.Fatalf("read %s: %v", signature, err)
	}
	return src, contract
}

// TestShiftsRead00173_TheBodiesAre00167sWithTheOneEdit: 00173's op_register_oauth_client and op_set_oauth_client_scopes
// are 00167's Up bodies with exactly the one edit; the Up's precondition names 00167's digests; the Down gives each
// body back verbatim; and the live bodies are the newest migration's -- since 00175 (M17-45) rewrote them, 00175's,
// which TestLeaveRead00175_TheBodiesAre00173sWithTheOneEdit holds to 00173's plus its one edit (the chain's rule).
func TestShiftsRead00173_TheBodiesAre00167sWithTheOneEdit(t *testing.T) {
	ctx, tx := opTx(t)
	up, down := opMigrationSections(t, shiftsReadFile)
	up167, _ := opMigrationSections(t, employmentFile)
	for _, f := range shiftsReadFunctions {
		fn := f[0]
		ours, base := empBody(t, up, fn), empBody(t, up167, fn)
		if undone, missing := opUndo(ours, shiftsReadEdits); len(missing) > 0 || undone != base {
			t.Errorf("00173's %s is not 00167's body with its one edit (edits not held exactly once: %v)", fn, missing)
		}
		// The digest the precondition compares is PostgreSQL's md5 of prosrc, so it is read from PostgreSQL.
		var sum string
		if err := tx.QueryRow(ctx, `SELECT md5($1::text)`, base).Scan(&sum); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(up, "IS DISTINCT FROM '"+sum+"'") {
			t.Errorf("00173's precondition does not name the digest of 00167's %s (%s)", fn, sum)
		}
		if empBody(t, down, fn) != base {
			t.Errorf("00173's Down does not give %s back verbatim", fn)
		}
		if live, _ := shiftsReadLive(t, ctx, tx, f[1]); live != opNewestUpBody(t, fn) {
			t.Errorf("the live %s is not its newest migration's body", fn)
		}
	}
}

// TestShiftsRead00173_OpensWithASecondsLockTimeout (the hot table rule): the Up and the Down open with lock_timeout and
// take the four OAuth tables in their next statement. The Down's one allowed step between them is its runner guard,
// and that guard reads the catalog, no table. Both sections name those four tables and no other.
func TestShiftsRead00173_OpensWithASecondsLockTimeout(t *testing.T) {
	const lock = "LOCK TABLE public.oauth_clients, public.oauth_grants, public.oauth_codes, public.oauth_tokens IN ACCESS EXCLUSIVE MODE;"
	up, down := opMigrationSections(t, shiftsReadFile)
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
			t.Errorf("00173's %s opens with %q, want lock_timeout, (the Down's runner guard,) then the one LOCK TABLE", name, stmts)
		}
		// The Up's scratch twin of 00167's CHECKs (a TEMP table, CREATE and DROP) is named but never locked or kept.
		got := slices.DeleteFunc(downTables(section), func(n string) bool { return n == "m00173_expected_scope_checks" })
		slices.Sort(got)
		got = slices.Compact(got)
		if four := []string{"oauth_clients", "oauth_codes", "oauth_grants", "oauth_tokens"}; !slices.Equal(got, four) {
			t.Errorf("00173's %s names %v, want %v", name, got, four)
		}
	}
}

// TestShiftsRead00173_TheScopeSetIsOneSet (Kabul 9): an app registers with shifts:read, an app's set widens to it, a
// grant carries it; the live subset tests of both functions name exactly the CHECKs' set (oauthScopeSet), shifts:read
// ninth (00175 appended leave:read after it).
func TestShiftsRead00173_TheScopeSetIsOneSet(t *testing.T) {
	ctx, tx := opTx(t)
	w := newOAuthWorld(t, ctx, tx)
	hash, _ := opNewSession(t, ctx, tx, w.operator.id, true)
	if err := opExecAs(t, ctx, tx, "tappa_operator", registerOAuthClientSQL, hash, "App shifts:read", []string{oauthGoodRedirect},
		[]string{"timesheets:read", "shifts:read"}, randHash(t), "tt_cs_live_AbCd"); err != nil {
		t.Errorf("register an app with shifts:read: %v", err)
	}
	if err := opExecAs(t, ctx, tx, "tappa_operator", setOAuthClientScopesSQL, hash, w.client, []string{"timesheets:read", "shifts:read"}); err != nil {
		t.Errorf("widen an app to shifts:read: %v", err)
	}
	if got := empScopes(t, ctx, tx, w.client); !slices.Equal(got, []string{"shifts:read", "timesheets:read"}) {
		t.Errorf("the widened app holds %v, want [shifts:read timesheets:read]", got)
	}
	w.grant(t, ctx, tx, []string{"shifts:read"})
	if slices.Index(oauthScopeSet, "shifts:read") != 8 {
		t.Fatalf("PREMISE: shifts:read is not oauthScopeSet's ninth word: %v", oauthScopeSet)
	}
	for _, f := range shiftsReadFunctions {
		src, _ := shiftsReadLive(t, ctx, tx, f[1])
		if words := shiftsReadSubset(t, src, f[0]); !slices.Equal(words, oauthScopeSet) {
			t.Errorf("the live %s's set is %v, want the CHECKs' %v", f[0], words, oauthScopeSet)
		}
	}
}

// TestShiftsRead00173_TheDown (Kabul 9): over an app, a grant, a code or a token carrying shifts:read -- each arm alone --
// it refuses (55000) and changes nothing; as tappa_app it refuses at its runner guard (42501); run, the four CHECKs are 00167's texts, VALID, and both
// functions 00167's bodies, owner and grants as they were; the Up's precondition refuses a body that drifted after
// 00167 (55000 naming the rebase) and changes nothing; the Up again gives 00173's CHECKs and bodies back. 00175 (M17-45)
// rewrites the four CHECKs and both functions on top of 00173's, so the run goes in goose's order: 00175's Down before
// 00173's, 00173's Up and then 00175's after -- and HEAD is compared only once 00175's Up has run. The refusals are read
// at HEAD: 00173's refusal block reads only shifts:read and stops before anything is changed. 00176 (M17-47) rewrites the
// same six places on top of 00175's, so its Down runs first and its Up last.
func TestShiftsRead00173_TheDown(t *testing.T) {
	ctx, tx := opTx(t)
	up, down := opMigrationSections(t, shiftsReadFile)
	up167, _ := opMigrationSections(t, employmentFile)
	up175, down175 := opMigrationSections(t, leaveReadFile)
	up176, down176 := opMigrationSections(t, weekLockAPIFile)
	up177, down177 := opMigrationSections(t, shiftsWriteScopeFile)
	tables := slices.Concat(downTables(down), downTables(down175), downTables(down176), downTables(down177))
	slices.Sort(tables)
	tables = slices.Compact(tables)
	lockForDowns(t, ctx, tx, tables)
	aiExec(t, ctx, tx, shiftsReadSetAsideSQL)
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
	headChecks, headBodies := checks(tx), bodies(tx)
	for name, def := range headChecks {
		if !strings.Contains(def, ",manual-records:read,shifts:read") {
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
		{"an app allowed shifts:read", "oauth_clients", func(sp pgx.Tx) {
			if err := opExecAs(t, ctx, sp, "tappa_operator", setOAuthClientScopesSQL, hash, w.client, []string{"shifts:read"}); err != nil {
				t.Fatalf("widen the app: %v", err)
			}
		}},
		// The grant's arm alone too: its access token carries an approved scope, never shifts:read.
		{"a grant with shifts:read", "oauth_grants", func(sp pgx.Tx) {
			w.grantScoped(t, ctx, sp, []string{"shifts:read"}, []string{"timesheets:read"})
		}},
		// The code's and the token's arms alone: neither row's grant nor app carries the scope.
		{"a code with shifts:read", "oauth_codes", func(sp pgx.Tx) {
			if _, err := sp.Exec(ctx, `INSERT INTO oauth_codes (tenant_id, code_hash, client_id, created_by, redirect_uri, scopes, code_challenge)
			                           VALUES ($1, $2, $3, $4, $5, '{shifts:read}', $6)`,
				w.tenant, randHash(t), w.client, w.owner, oauthGoodRedirect, strings.Repeat("c", 43)); err != nil {
				t.Fatalf("write a code: %v", err)
			}
		}},
		{"a token with shifts:read", "oauth_tokens", func(sp pgx.Tx) {
			grant, _, _ := w.grant(t, ctx, sp, []string{"timesheets:read"})
			if err := oauthAs(t, ctx, sp, w.tenant, func(q *store.Queries, _ pgx.Tx) error {
				_, err := q.InsertOAuthToken(ctx, store.InsertOAuthTokenParams{TenantID: w.tenant, GrantID: grant, Kind: "access",
					TokenHash: randHash(t), Scopes: []string{"shifts:read"}})
				return err
			}); err != nil {
				t.Fatalf("write a token: %v", err)
			}
		}},
	} {
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
			c.plant(sp)
			carriedByOneTable(t, ctx, sp, "shifts:read", c.table, c.what)
			err := opTry(t, ctx, sp, down)
			var pg *pgconn.PgError
			if !errors.As(err, &pg) || pg.Code != sqlstatePrerequisiteState ||
				!strings.Contains(pg.Message, "migration 00173 Down: an app, a grant, a code or a token carries shifts:read") ||
				!strings.Contains(pg.Message, "Nothing was changed.") {
				t.Fatalf("the Down over %s answered %v, want 55000 naming 00173's refusal", c.what, err)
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
		if !errors.As(err, &pg) || pg.Code != sqlstateInsufficientPrivi || !strings.Contains(pg.Message, "migration 00173 Down: the running role") {
			t.Fatalf("the Down as tappa_app answered %v, want 42501 naming 00173's runner guard", err)
		}
	})

	opRunSection(t, ctx, tx, down177, "00177's Down")
	opRunSection(t, ctx, tx, down176, "00176's Down")
	opRunSection(t, ctx, tx, down175, "00175's Down")
	opRunSection(t, ctx, tx, down, "00173's Down")
	if extra := strongTableLocksOutside(t, ctx, tx, tables); len(extra) > 0 {
		t.Errorf("the Down took a strong lock on %v, outside the tables it names", extra)
	}
	if !strings.Contains(up167, employmentSet) {
		t.Fatal("PREMISE: 00167 names the eight-word set")
	}
	for name, def := range checks(tx) {
		if !strings.Contains(def, employmentSet) || strings.Contains(def, "shifts:read") {
			t.Errorf("after the Down %s is %s, want 00167's set", name, def)
		}
	}
	for name, b := range bodies(tx) {
		if b[0] != empBody(t, up167, name) {
			t.Errorf("after the Down %s is not 00167's body", name)
		}
		if b[1] != headBodies[name][1] {
			t.Errorf("after the Down %s's owner and grants are %s, want HEAD's %s", name, b[1], headBodies[name][1])
		}
	}

	// The Up's precondition (00167's way): a replaced body that changed after 00167 is 55000 naming the rebase, before
	// anything is written -- the CHECKs are still 00167's after each refusal.
	at167 := checks(tx)
	for _, f := range shiftsReadFunctions {
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
			drift := strings.Replace(strings.Replace(empCreate(t, up167, f[0]), "CREATE FUNCTION", "CREATE OR REPLACE FUNCTION", 1),
				"\nBEGIN\n", "\nBEGIN\n    -- a later migration's edit\n", 1)
			if !strings.Contains(drift, "a later migration's edit") {
				t.Fatalf("PREMISE: the drift of %s changes nothing", f[0])
			}
			aiExec(t, ctx, sp, drift)
			err := opTry(t, ctx, sp, up)
			var pg *pgconn.PgError
			if !errors.As(err, &pg) || pg.Code != sqlstatePrerequisiteState || !strings.Contains(pg.Message, "migration 00173 (M17-44)") ||
				!strings.Contains(pg.Message, "rebase this file onto it") || !strings.Contains(pg.Message, "Nothing was changed.") {
				t.Errorf("the Up over a drifted %s answered %v, want 55000 naming 00173's precondition", f[0], err)
			}
			if !maps.Equal(checks(sp), at167) {
				t.Errorf("the refused Up over a drifted %s changed a CHECK", f[0])
			}
		})
	}

	// The CHECKs' half of the precondition (the coordinator's decision, 2026-12-25; the chain's rule): a scope CHECK
	// that changed after 00167 is the same 55000, and the drifted CHECK is left as it was.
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
			if maps.Equal(drifted, at167) {
				t.Fatalf("PREMISE: the drift of %s changes nothing", c[1])
			}
			err := opTry(t, ctx, sp, up)
			var pg *pgconn.PgError
			if !errors.As(err, &pg) || pg.Code != sqlstatePrerequisiteState || !strings.Contains(pg.Message, "migration 00173 (M17-44)") ||
				!strings.Contains(pg.Message, "four scope CHECKs") || !strings.Contains(pg.Message, "rebase this file onto it") {
				t.Errorf("the Up over a drifted %s answered %v, want 55000 naming 00173's CHECK precondition", c[1], err)
			}
			if !maps.Equal(checks(sp), drifted) {
				t.Errorf("the refused Up over a drifted %s changed a CHECK", c[1])
			}
		})
	}

	opRunSection(t, ctx, tx, up, "00173's Up again")
	for name, def := range checks(tx) {
		if !strings.Contains(def, shiftsReadSet) || strings.Contains(def, "leave:read") {
			t.Errorf("after 00173's Up %s is %s, want 00173's set", name, def)
		}
	}
	for name, b := range bodies(tx) {
		if b[0] != empBody(t, up, name) {
			t.Errorf("after 00173's Up %s is not 00173's body", name)
		}
	}
	opRunSection(t, ctx, tx, up175, "00175's Up again")
	opRunSection(t, ctx, tx, up176, "00176's Up again")
	opRunSection(t, ctx, tx, up177, "00177's Up again")
	if got := checks(tx); !maps.Equal(got, headChecks) {
		t.Errorf("after the Ups the scope CHECKs are %v, want HEAD's %v", got, headChecks)
	}
	if got := bodies(tx); !maps.Equal(got, headBodies) {
		t.Error("after the Ups a function's body, owner or grants are not HEAD's")
	}
}

// scopeCarriers counts, per OAuth table, the rows whose scope column holds word -- the four reads a refusing Down makes
// (clients' allowed_scopes; grants', codes' and tokens' scopes). The test's role sees every row (the Down's runner guard
// asks the same), so a count is the table's, not one tenant's.
func scopeCarriers(t *testing.T, ctx context.Context, q pgx.Tx, word string) map[string]int64 {
	t.Helper()
	out := map[string]int64{}
	for table, column := range map[string]string{"oauth_clients": "allowed_scopes", "oauth_grants": "scopes", "oauth_codes": "scopes", "oauth_tokens": "scopes"} {
		out[table] = opInt(t, ctx, q, `SELECT count(*) FROM public.`+table+` WHERE `+column+` && $1::text[]`, []string{word})
	}
	return out
}

// carriedByOneTable fails t unless exactly the one table named carries word: a Down test's arm is alone, so deleting
// the Down's read of that table would turn the arm green.
func carriedByOneTable(t *testing.T, ctx context.Context, q pgx.Tx, word, table, what string) {
	t.Helper()
	got := scopeCarriers(t, ctx, q, word)
	for tb, n := range got {
		if (tb == table) != (n != 0) {
			t.Fatalf("PREMISE: %s is not alone: the rows carrying %s per table are %v, want only %s non-zero", what, word, got, table)
		}
	}
}
