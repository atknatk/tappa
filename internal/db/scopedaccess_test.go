package db

// scopedaccess_test.go -- ADR 0048. tappa_readonly and tappa_readwrite are a person's way past RLS
// in production; their privileges come from deploy/db/scoped-access.sql, which the operator runs
// by hand after the SCOPED ACCESS ROLES block of scripts/db-init/01-roles.sql. Nothing in a deploy
// runs that file, so nothing would notice a migration that makes it wrong -- a new append-only
// table it would open, a SECURITY DEFINER function it would hand over, a statement that no longer
// parses. This test runs both pieces exactly as the runbook cuts them, TWICE, inside the owner's
// rolled-back transaction, against this schema at its newest migration, and reads the result.

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

// scopedAccessSQL is what the runbook pipes into psql: the 01-roles.sql block, then the file.
func scopedAccessSQL(t *testing.T) string {
	t.Helper()
	roles, err := os.ReadFile(filepath.Join("..", "..", "scripts", "db-init", "01-roles.sql"))
	if err != nil {
		t.Fatal(err)
	}
	const begin, end = "-- >>> SCOPED ACCESS ROLES (ADR 0048) >>>", "-- <<< SCOPED ACCESS ROLES (ADR 0048) <<<"
	s := string(roles)
	i, j := strings.Index(s, begin), strings.Index(s, end)
	if i < 0 || j < i {
		t.Fatalf("01-roles.sql does not carry the SCOPED ACCESS ROLES markers in order (begin=%d end=%d)", i, j)
	}
	grants, err := os.ReadFile(filepath.Join("..", "..", "deploy", "db", "scoped-access.sql"))
	if err != nil {
		t.Fatal(err)
	}
	return s[i:j+len(end)] + "\n" + string(grants)
}

// scopedAccessCode is the file's text without its `--` comments (a `--` inside a '...' literal stays),
// so a count over it sees what runs, not what the header says about it.
func scopedAccessCode(sql string) string {
	var b strings.Builder
	inLiteral := false
	for i := 0; i < len(sql); i++ {
		if !inLiteral && sql[i] == '-' && i+1 < len(sql) && sql[i+1] == '-' {
			for i < len(sql) && sql[i] != '\n' {
				i++
			}
			if i < len(sql) {
				b.WriteByte('\n')
			}
			continue
		}
		if sql[i] == '\'' {
			inLiteral = !inLiteral
		}
		b.WriteByte(sql[i])
	}
	return b.String()
}

// scopedAccessNameCount counts a table name in code as a whole word, so a bare `leave_records` and a
// schema-qualified `public.leave_records` both count.
func scopedAccessNameCount(code, name string) int {
	return len(regexp.MustCompile(`\b`+regexp.QuoteMeta(name)+`\b`).FindAllStringIndex(code, -1))
}

// scopedAccessWithheldColumn is the file's after-copy withholding as a predicate over c (pg_class),
// a (pg_attribute) and v.p (the verb): the personal tables' every column, and Q84's scope writes
// (deploy/db/scoped-access.sql, "THE M17 PERSONAL TABLES", "THE SCOPE BOUNDARY").
const scopedAccessWithheldColumn = `(c.relname IN ('employee_personal_details', 'leave_records', 'leave_steps', 'employee_passwords',
	                    'employee_password_links', 'admin_user_scopes')
	     OR (c.relname = 'admin_users' AND v.p = 'UPDATE' AND a.attname IN ('scope_gen', 'scope_mode', 'role'))
	     OR (c.relname = 'admin_users' AND v.p = 'INSERT' AND a.attname = 'role')
	     OR (c.relname = 'employees' AND v.p = 'UPDATE' AND a.attname = 'admin_user_id')
	     OR (c.relname = 'transaction_voids' AND a.attname = 'reason')
	     OR (c.relname = 'business_deletion_requests' AND (a.attname = 'confirm_to' OR (v.p = 'UPDATE' AND a.attname = 'completed_at'))))`

// scopedAccessSnapshot lists every privilege either role holds in public, one line each.
func scopedAccessSnapshot(t *testing.T, ctx context.Context, tx pgx.Tx) string {
	t.Helper()
	var s string
	if err := tx.QueryRow(ctx, `
		SELECT coalesce(string_agg(line, E'\n' ORDER BY line COLLATE "C"), '') FROM (
		  SELECT r.rolname || ' ' || c.relname || ' ' || x.privilege_type AS line
		    FROM pg_class c CROSS JOIN LATERAL aclexplode(c.relacl) x JOIN pg_roles r ON r.oid = x.grantee
		   WHERE c.relnamespace = 'public'::regnamespace AND r.rolname IN ('tappa_readonly', 'tappa_readwrite')
		  UNION ALL
		  SELECT r.rolname || ' ' || c.relname || '.' || a.attname || ' ' || x.privilege_type
		    FROM pg_attribute a JOIN pg_class c ON c.oid = a.attrelid
		   CROSS JOIN LATERAL aclexplode(a.attacl) x JOIN pg_roles r ON r.oid = x.grantee
		   WHERE c.relnamespace = 'public'::regnamespace AND r.rolname IN ('tappa_readonly', 'tappa_readwrite')
		  UNION ALL
		  SELECT 'default ' || d.defaclobjtype::text || ' ' || x.privilege_type || ' ' || pg_get_userbyid(x.grantee)
		    FROM pg_default_acl d CROSS JOIN LATERAL aclexplode(d.defaclacl) x
		   WHERE pg_get_userbyid(x.grantee) IN ('tappa_readonly', 'tappa_readwrite')) s`).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

// TestScopedAccess_TheOperatorFileConvergesAndWithholdsTheRedLines: after the block and the file
// run (twice -- the second run must change nothing), (a) the two roles bypass RLS and nothing
// else; (b) tappa_readonly writes nothing and its sessions start read-only; (c) on every table
// that carries a tappa_forbid_mutation row guard -- at least twelve -- tappa_readwrite holds no
// UPDATE and no DELETE (§4.3); (d) on tags neither role touches aes_key_ref or app_key_ref,
// tappa_readwrite cannot move last_ctr (which tappa_app CAN), insert or delete (§4.4, §4.7); (e) no
// TRUNCATE, no CREATE on public, no EXECUTE on any SECURITY DEFINER function; (f) every other table
// is readable by both, and tappa_readwrite's INSERT/UPDATE/DELETE equal tappa_app's own, column by
// column -- so the eight tables only a definer writes (security review, 2026-11-17) take no write;
// (g) a table created AFTER the file ran gets SELECT and nothing more for either role; (h) the
// file's own postcondition refuses to finish if tappa_app is ever granted a write on a definer-only
// table (the file then would copy it); (i) what BYPASSRLS would add beyond tappa_app is withheld:
// UPDATE of id/tenant_id anywhere, and DELETE where a RESTRICTIVE policy narrows it
// (oauth_codes, oauth_tokens, webhook_deliveries); (j) the M17 personal tables give either role
// nothing, and Q84's eight scope writes are not copied ((f) leaves both out of its equality); (k) the
// file refuses when one of them comes back by a path its REVOKEs do not reach, or when a table is
// withheld outside its list -- and skips that check without an earlier run's default-privilege mark;
// (l) the withheld list has one source in the file: outside comments each personal table's name,
// bare or schema-qualified, occurs once; (m) its three readers trust it only when this transaction
// wrote it (scoped_access.txid = txid_current()): an empty list, an empty or earlier txid, and a
// session-level value left by an earlier transaction are each refused; (n) the staff password tables
// (00182) refuse either role's SELECT with 42501, beside a readable control table; transaction_voids.reason
// (00147) and business_deletion_requests.confirm_to (00185) are refused while their rows' other columns read;
// neither role writes business_deletion_requests.completed_at, and tappa_app does.
//
// MUTANT (measured, 2026-11-17, second model): the table-level copy loop's `x.grantee =
// 'tappa_app'::regrole` removed (every grantee's verbs copied) -> the file's postcondition (1)
// aborts the run ("writes columns tappa_app cannot: tenants.plan ..."); `'last_ctr'` dropped from
// the UPDATE exclusion -> postcondition (4) aborts it; a default INSERT for tappa_readwrite added
// AND the default REVOKE line weakened -> red at (g); the column-level copy loop emptied -> red at
// (c) (audit_log, punch_claims, punch_claim_decisions, transactions: tappa_app's INSERT there is
// column-level) and at (f). Third round: the `id`/`tenant_id` exclusion removed -> postcondition (7)
// aborts the run ("can UPDATE a key or tenant column: departments.id, ..."); the restrictive-policy
// filter of the INSERT/DELETE loop removed -> postcondition (8) aborts it. M17 round (2026-12-22,
// throwaway databases at goose 144 and 117, psql): the personal-table REVOKE emptied -> postcondition
// (9) aborts the run; the Q84 column REVOKE emptied -> (10) aborts it; a table created as a migration
// would and then REVOKEd from both roles -> the withheld check aborts it before anything changes; (k)
// pins all three, the personal case only where 00123 has run, and the free-text columns' tables column by
// column (a column taken back from one role; the table taken back whole), each only where its table exists.
func TestScopedAccess_TheOperatorFileConvergesAndWithholdsTheRedLines(t *testing.T) {
	ctx, tx := opTx(t)
	sql := scopedAccessSQL(t)
	// (l) the withheld list is written once (set_config), stamped once with its txid, and read by its
	// three users; no copy of a name, bare or schema-qualified, outside comments.
	code := scopedAccessCode(sql)
	for _, want := range []struct {
		text string
		n    int
	}{
		{"set_config('scoped_access.withheld'", 1}, {"current_setting('scoped_access.withheld'", 3},
		{"set_config('scoped_access.txid'", 1}, {"current_setting('scoped_access.txid'", 3},
	} {
		if got := strings.Count(code, want.text); got != want.n {
			t.Errorf("(l) %q occurs %d times in the file, want %d: the withheld list must have one source", want.text, got, want.n)
		}
	}
	for _, name := range []string{"employee_personal_details", "leave_records", "leave_steps", "employee_passwords", "employee_password_links"} {
		if got := scopedAccessNameCount(code, name); got != 1 {
			t.Errorf("(l) %s occurs %d times outside comments, want 1: the withheld list must have one source", name, got)
		}
	}
	// (l) positive control: one line appended to the file, and what it adds to the count -- a bare
	// name is seen, a comment is not.
	base := scopedAccessNameCount(code, "leave_records")
	for _, c := range []struct {
		what, extra string
		adds        int
	}{
		{"a bare name in a statement", "\nREVOKE ALL ON leave_records FROM tappa_readonly;\n", 1},
		{"a schema-qualified name in a statement", "\nREVOKE ALL ON public.leave_records FROM tappa_readonly;\n", 1},
		{"a bare name in a literal after a '--' in that literal", "\nSELECT '--', 'leave_records';\n", 1},
		{"a bare name in a comment only", "\n-- leave_records\n", 0},
	} {
		if got := scopedAccessNameCount(scopedAccessCode(sql+c.extra), "leave_records") - base; got != c.adds {
			t.Errorf("(l) control, %s: the line adds %d to leave_records' count, want %d", c.what, got, c.adds)
		}
	}
	opRunSection(t, ctx, tx, sql, "the scoped-access block and file (first run)")
	first := scopedAccessSnapshot(t, ctx, tx)
	opRunSection(t, ctx, tx, sql, "the scoped-access block and file (second run)")
	if second := scopedAccessSnapshot(t, ctx, tx); second != first {
		t.Errorf("a second run changed the privileges; the file must converge.\nfirst:\n%s\nsecond:\n%s", first, second)
	}

	// (a)
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM pg_roles WHERE rolname IN ('tappa_readonly', 'tappa_readwrite')
	        AND rolbypassrls AND NOT rolsuper AND NOT rolcreaterole AND NOT rolcreatedb AND NOT rolreplication`); n != 2 {
		t.Errorf("(a) %d of the two roles have the shape BYPASSRLS and nothing else", n)
	}
	// (b)
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM pg_db_role_setting s JOIN pg_roles r ON r.oid = s.setrole
	        WHERE r.rolname = 'tappa_readonly' AND s.setdatabase = 0 AND 'default_transaction_read_only=on' = ANY (s.setconfig)`); n != 1 {
		t.Errorf("(b) tappa_readonly's sessions do not start read-only")
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM pg_class c CROSS JOIN (VALUES ('INSERT'), ('UPDATE')) v(p)
	        WHERE c.relnamespace = 'public'::regnamespace AND c.relkind = 'r'
	          AND has_any_column_privilege('tappa_readonly', c.oid, v.p)`); n != 0 {
		t.Errorf("(b) tappa_readonly can INSERT or UPDATE %d table/verb pairs", n)
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM pg_class c WHERE c.relnamespace = 'public'::regnamespace
	        AND c.relkind = 'r' AND has_table_privilege('tappa_readonly', c.oid, 'DELETE')`); n != 0 {
		t.Errorf("(b) tappa_readonly can DELETE from %d tables", n)
	}

	// (c) leave_records and leave_steps carry the guard too (00144, M17-20; employee_personal_details carries none) but
	// are (j)'s: either role holds nothing on them (no SELECT, no INSERT -- tappa_app's INSERT is not copied), so (c)'s
	// "SELECT, and INSERT where tappa_app does" would demand the opposite of the withholding. (j) measures the two;
	// (c) measures every other guarded table. Before 00144 the exclusion names no table.
	const guarded = `SELECT DISTINCT c.oid, c.relname FROM pg_class c
	        JOIN pg_trigger g ON g.tgrelid = c.oid AND NOT g.tgisinternal
	        JOIN pg_proc p ON p.oid = g.tgfoid
	       WHERE c.relnamespace = 'public'::regnamespace AND p.proname = 'tappa_forbid_mutation'
	         AND p.pronamespace = 'public'::regnamespace
	         AND c.relname NOT IN ('leave_records', 'leave_steps')`
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM (`+guarded+`) s`); n < 12 {
		t.Fatalf("(c) anti-vacuity: %d tables carry the append-only guard, want at least 12", n)
	}
	rows, err := tx.Query(ctx, `SELECT s.relname FROM (`+guarded+`) s
	        WHERE has_any_column_privilege('tappa_readwrite', s.oid, 'UPDATE')
	           OR has_table_privilege('tappa_readwrite', s.oid, 'DELETE')
	           OR has_any_column_privilege('tappa_readwrite', s.oid, 'INSERT') <> has_any_column_privilege('tappa_app', s.oid, 'INSERT')
	           OR NOT (has_table_privilege('tappa_readonly', s.oid, 'SELECT')
	                   -- THE FREE-TEXT COLUMNS (deploy/db/scoped-access.sql): an append-only table whose SELECT is a
	                   -- column list on purpose; (n) and postcondition (11) measure which columns.
	                   OR (s.relname = 'transaction_voids' AND has_any_column_privilege('tappa_readonly', s.oid, 'SELECT')))`)
	if err != nil {
		t.Fatal(err)
	}
	bad, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range bad {
		t.Errorf("(c) append-only table %s: tappa_readwrite must hold no UPDATE/DELETE and INSERT exactly where tappa_app does (and tappa_readonly SELECT)", r)
	}

	// (d)
	for _, q := range []struct{ what, sql string }{
		{"a key column is reachable", `SELECT count(*) FROM pg_attribute a CROSS JOIN (VALUES ('tappa_readonly'), ('tappa_readwrite')) r(n)
		    CROSS JOIN (VALUES ('SELECT'), ('INSERT'), ('UPDATE')) v(p)
		   WHERE a.attrelid = 'public.tags'::regclass AND a.attname IN ('aes_key_ref', 'app_key_ref')
		     AND has_column_privilege(r.n, 'public.tags'::regclass, a.attnum, v.p)`},
		{"tappa_readwrite can move last_ctr", `SELECT count(*) FROM pg_attribute a WHERE a.attrelid = 'public.tags'::regclass
		     AND a.attname = 'last_ctr' AND has_column_privilege('tappa_readwrite', 'public.tags'::regclass, a.attnum, 'UPDATE')`},
		{"a role can INSERT into or DELETE from tags", `SELECT count(*) FROM (VALUES ('tappa_readonly'), ('tappa_readwrite')) r(n)
		   WHERE has_any_column_privilege(r.n, 'public.tags'::regclass, 'INSERT') OR has_table_privilege(r.n, 'public.tags'::regclass, 'DELETE')`},
	} {
		if n := opInt(t, ctx, tx, q.sql); n != 0 {
			t.Errorf("(d) tags: %s (%d)", q.what, n)
		}
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM pg_attribute a WHERE a.attrelid = 'public.tags'::regclass
	        AND a.attname IN ('uid', 'status') AND has_column_privilege('tappa_readonly', 'public.tags'::regclass, a.attnum, 'SELECT')`); n != 2 {
		t.Errorf("(d) control: tappa_readonly cannot read tags.uid and tags.status")
	}

	// (e)
	for _, q := range []struct{ what, sql string }{
		{"TRUNCATE", `SELECT count(*) FROM pg_class c CROSS JOIN (VALUES ('tappa_readonly'), ('tappa_readwrite')) r(n)
		   WHERE c.relnamespace = 'public'::regnamespace AND c.relkind = 'r' AND has_table_privilege(r.n, c.oid, 'TRUNCATE')`},
		{"CREATE on schema public", `SELECT count(*) FROM (VALUES ('tappa_readonly'), ('tappa_readwrite')) r(n)
		   WHERE has_schema_privilege(r.n, 'public', 'CREATE')`},
		{"EXECUTE on a SECURITY DEFINER function", `SELECT count(*) FROM pg_proc p CROSS JOIN (VALUES ('tappa_readonly'), ('tappa_readwrite')) r(n)
		   WHERE p.pronamespace = 'public'::regnamespace AND p.prosecdef AND has_function_privilege(r.n, p.oid, 'EXECUTE')`},
	} {
		if n := opInt(t, ctx, tx, q.sql); n != 0 {
			t.Errorf("(e) %s: %d", q.what, n)
		}
	}

	// (f)
	rows, err = tx.Query(ctx, `SELECT c.relname || '.' || a.attname || ' ' || v.p
	        FROM pg_class c JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped
	       CROSS JOIN (VALUES ('INSERT'), ('UPDATE')) v(p)
	       WHERE c.relnamespace = 'public'::regnamespace AND c.relkind = 'r' AND c.relname NOT IN ('tags', 'goose_db_version')
	         AND has_column_privilege('tappa_readwrite', c.oid, a.attnum, v.p)
	             <> (has_column_privilege('tappa_app', c.oid, a.attnum, v.p)
	                 AND NOT (v.p = 'UPDATE' AND a.attname IN ('id', 'tenant_id'))
	                 AND NOT `+scopedAccessWithheldColumn+`
	                 AND NOT EXISTS (SELECT 1 FROM pg_policy pol WHERE pol.polrelid = c.oid AND NOT pol.polpermissive
	                                  AND pol.polcmd IN ('*', CASE v.p WHEN 'INSERT' THEN 'a' ELSE 'w' END)))
	      UNION ALL
	      SELECT c.relname || ' DELETE' FROM pg_class c
	       WHERE c.relnamespace = 'public'::regnamespace AND c.relkind = 'r' AND c.relname NOT IN ('tags', 'goose_db_version')
	         AND has_table_privilege('tappa_readwrite', c.oid, 'DELETE')
	             <> (has_table_privilege('tappa_app', c.oid, 'DELETE')
	                 AND c.relname NOT IN ('employee_personal_details', 'leave_records', 'leave_steps', 'employee_passwords',
	                                       'employee_password_links', 'admin_user_scopes')
	                 AND NOT EXISTS (SELECT 1 FROM pg_policy pol WHERE pol.polrelid = c.oid AND NOT pol.polpermissive
	                                  AND pol.polcmd IN ('*', 'd')))
	      UNION ALL
	      SELECT c.relname || ' SELECT' FROM pg_class c
	       WHERE c.relnamespace = 'public'::regnamespace AND c.relkind = 'r'
	         AND c.relname NOT IN ('tags', 'employee_personal_details', 'leave_records', 'leave_steps', 'employee_passwords',
	                               'employee_password_links', 'transaction_voids', 'business_deletion_requests')
	         AND NOT (has_table_privilege('tappa_readonly', c.oid, 'SELECT') AND has_table_privilege('tappa_readwrite', c.oid, 'SELECT'))`)
	if err != nil {
		t.Fatal(err)
	}
	if bad, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
		t.Fatal(err)
	}
	for _, r := range bad {
		t.Errorf("(f) %s: tappa_readwrite's write must equal tappa_app's and both roles must read", r)
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM pg_class WHERE relnamespace = 'public'::regnamespace AND relkind = 'r'
	        AND relname IN ('feed_counters', 'holding_members', 'holdings', 'platform_admins', 'platform_sessions',
	                        'oauth_clients', 'operator_read_tickets', 'admin_identities')`); n != 8 {
		t.Fatalf("(f) anti-vacuity: %d of the eight definer-only tables exist", n)
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM pg_class c CROSS JOIN (VALUES ('INSERT'), ('UPDATE')) v(p)
	        WHERE c.relnamespace = 'public'::regnamespace
	          AND c.relname IN ('feed_counters', 'holding_members', 'holdings', 'platform_admins', 'platform_sessions',
	                            'oauth_clients', 'operator_read_tickets', 'admin_identities', 'goose_db_version')
	          AND (has_any_column_privilege('tappa_readwrite', c.oid, v.p) OR has_table_privilege('tappa_readwrite', c.oid, 'DELETE'))`); n != 0 {
		t.Errorf("(f) tappa_readwrite can write a definer-only table or goose's ledger (%d)", n)
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM (VALUES ('locations', 'UPDATE'), ('locations', 'DELETE'), ('employees', 'INSERT')) v(r, p)
	        WHERE CASE WHEN v.p = 'DELETE' THEN has_table_privilege('tappa_readwrite', ('public.' || v.r)::regclass, 'DELETE')
	                   ELSE has_any_column_privilege('tappa_readwrite', ('public.' || v.r)::regclass, v.p) END`); n != 3 {
		t.Errorf("(f) control: tappa_readwrite lost a write tappa_app holds (locations UPDATE/DELETE, employees INSERT): %d of 3", n)
	}

	// (i) what BYPASSRLS would add on top of tappa_app's grants is withheld: UPDATE of id/tenant_id
	// (tappa_app's is bounded by RLS's WITH CHECK, this role's would move a row to another tenant),
	// and a verb a RESTRICTIVE policy narrows (BYPASSRLS skips it).
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM pg_class c JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum > 0
	        WHERE c.relnamespace = 'public'::regnamespace AND c.relkind = 'r' AND a.attname IN ('id', 'tenant_id')
	          AND has_column_privilege('tappa_app', c.oid, a.attnum, 'UPDATE')`); n < 10 {
		t.Fatalf("(i) anti-vacuity: tappa_app may UPDATE %d id/tenant_id columns, want at least 10", n)
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM pg_class c JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum > 0
	        WHERE c.relnamespace = 'public'::regnamespace AND c.relkind = 'r' AND a.attname IN ('id', 'tenant_id')
	          AND has_column_privilege('tappa_readwrite', c.oid, a.attnum, 'UPDATE')`); n != 0 {
		t.Errorf("(i) tappa_readwrite can UPDATE %d id/tenant_id columns", n)
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM pg_policy pol JOIN pg_class c ON c.oid = pol.polrelid
	        WHERE c.relnamespace = 'public'::regnamespace AND NOT pol.polpermissive AND pol.polcmd = 'd'
	          AND c.relname IN ('oauth_codes', 'oauth_tokens', 'webhook_deliveries')`); n != 3 {
		t.Fatalf("(i) anti-vacuity: %d of the three restrictive DELETE policies exist", n)
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM (VALUES ('oauth_codes'), ('oauth_tokens'), ('webhook_deliveries')) v(r)
	        WHERE has_table_privilege('tappa_readwrite', ('public.' || v.r)::regclass, 'DELETE')`); n != 0 {
		t.Errorf("(i) tappa_readwrite can DELETE from %d of the tables a RESTRICTIVE DELETE policy narrows", n)
	}

	// (j) the M17 withholdings (the file's header, "THE M17 PERSONAL TABLES" and "THE SCOPE BOUNDARY"):
	// the personal tables give either role nothing at all, and tappa_readwrite holds none of Q84's eight
	// scope writes. Tables and columns a schema does not have yet are skipped, as the file skips them;
	// admin_users.role is the anchor that exists at every version this file meets.
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM pg_attribute a WHERE a.attrelid = 'public.admin_users'::regclass AND a.attname = 'role'
	        AND has_column_privilege('tappa_app', a.attrelid, a.attnum, 'INSERT') AND has_column_privilege('tappa_app', a.attrelid, a.attnum, 'UPDATE')`); n != 1 {
		t.Fatalf("(j) anti-vacuity: tappa_app must INSERT and UPDATE admin_users.role (%d), or the withholding proves nothing", n)
	}
	// A schema that has 00144 (leave_types is its marker) must have all three personal tables: a rename
	// would otherwise make (j), the file's REVOKE and postcondition (9) skip them in silence. The ops
	// branch's own schema (goose 107) has none of them and passes with 3.
	if n := opInt(t, ctx, tx, `SELECT CASE WHEN to_regclass('public.leave_types') IS NULL THEN 3
	        ELSE (to_regclass('public.employee_personal_details') IS NOT NULL)::int + (to_regclass('public.leave_records') IS NOT NULL)::int
	             + (to_regclass('public.leave_steps') IS NOT NULL)::int END`); n != 3 {
		t.Fatalf("(j) anti-vacuity: leave_types exists but only %d of employee_personal_details, leave_records, leave_steps do", n)
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM (VALUES ('tappa_readonly'), ('tappa_readwrite')) r(n)
	        CROSS JOIN (VALUES ('public.employee_personal_details'), ('public.leave_records'), ('public.leave_steps'),
	                           ('public.employee_passwords'), ('public.employee_password_links')) t(name)
	        CROSS JOIN (VALUES ('SELECT'), ('INSERT'), ('UPDATE'), ('DELETE'), ('TRUNCATE'), ('REFERENCES'), ('TRIGGER'),
	                           ('MAINTAIN')) v(p)
	        WHERE to_regclass(t.name) IS NOT NULL
	          AND (has_table_privilege(r.n, to_regclass(t.name), v.p)
	               OR (v.p IN ('SELECT', 'INSERT', 'UPDATE', 'REFERENCES') AND has_any_column_privilege(r.n, to_regclass(t.name), v.p)))`); n != 0 {
		t.Errorf("(j) %d privileges of the two roles reach an M17 personal table", n)
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM pg_class c
	        JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped
	       CROSS JOIN (VALUES ('INSERT'), ('UPDATE')) v(p)
	       WHERE c.relnamespace = 'public'::regnamespace AND c.relkind = 'r' AND `+scopedAccessWithheldColumn+`
	         AND has_column_privilege('tappa_readwrite', c.oid, a.attnum, v.p)`); n != 0 {
		t.Errorf("(j) tappa_readwrite holds %d of Q84's scope writes", n)
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM pg_class c WHERE c.relnamespace = 'public'::regnamespace AND c.relname = 'admin_user_scopes'
	        AND has_table_privilege('tappa_readwrite', c.oid, 'DELETE')`); n != 0 {
		t.Errorf("(j) tappa_readwrite can DELETE from admin_user_scopes")
	}

	// (n) the staff password tables (00182, M16-51; Q13-S2): withheld like the M17 personal tables, never
	// GRANTed. Asked as the roles themselves: each role's SELECT on each table is refused with 42501, and
	// -- the control that the refusal is the table's, not the role switch's -- the same role's SELECT on a
	// table it may read succeeds.
	if n := opInt(t, ctx, tx, `SELECT (to_regclass('public.employee_passwords') IS NOT NULL)::int
	        + (to_regclass('public.employee_password_links') IS NOT NULL)::int`); n != 2 {
		t.Fatalf("(n) anti-vacuity: %d of the two staff password tables exist (00182)", n)
	}
	// An APPROVED deletion request, for the erasure job's write below (00185: completed_at only after an approval).
	bdOp := opNewActive(t, ctx, tx)
	bdHash, _ := opNewSession(t, ctx, tx, bdOp.id, true)
	bdBusiness := bdNewBusiness(t, ctx, tx, "", "")
	bdID := bdRequest(t, ctx, tx, bdBusiness)
	if err := opExecAs(t, ctx, tx, "tappa_operator", approveBusinessDeletionSQL, bdHash, bdBusiness.tenant, bdID); err != nil {
		t.Fatalf("(n) PREMISE: the approval: %v", err)
	}
	for _, role := range []string{"tappa_readonly", "tappa_readwrite"} {
		as := func(stmt string) error {
			sp, err := tx.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = sp.Rollback(ctx) }()
			if _, err := sp.Exec(ctx, `SET LOCAL ROLE `+role); err != nil {
				t.Fatalf("(n) SET LOCAL ROLE %s: %v", role, err)
			}
			_, err = sp.Exec(ctx, stmt)
			return err
		}
		if err := as(`SELECT count(*) FROM public.locations`); err != nil {
			t.Errorf("(n) control: %s's SELECT on locations, a table it may read: %v", role, err)
		}
		for _, table := range []string{"employee_passwords", "employee_password_links"} {
			opWant(t, as(`SELECT count(*) FROM public.`+table), sqlstateInsufficientPrivi, "(n) "+role+" reading "+table)
		}
		// THE FREE-TEXT COLUMNS (coordinator decision, 2026-12-26): transaction_voids.reason is withheld, the
		// void itself -- who voided which record, when -- is not.
		opWant(t, as(`SELECT reason FROM public.transaction_voids`), sqlstateInsufficientPrivi, "(n) "+role+" reading transaction_voids.reason")
		if err := as(`SELECT id, tenant_id, transaction_id, voided_by, created_at FROM public.transaction_voids`); err != nil {
			t.Errorf("(n) %s reading transaction_voids without its reason: %v", role, err)
		}
		// business_deletion_requests (coordinator decision, 2026-12-26): confirm_to, an e-mail address, is withheld;
		// the request's existence, state and dates are not; and no human role writes completed_at, the erasure
		// job's write.
		opWant(t, as(`SELECT confirm_to FROM public.business_deletion_requests`), sqlstateInsufficientPrivi,
			"(n) "+role+" reading business_deletion_requests.confirm_to")
		if err := as(`SELECT id, tenant_id, requested_by, requested_at, approved_at, completed_at, cancelled_at, confirm_attempts
		        FROM public.business_deletion_requests`); err != nil {
			t.Errorf("(n) %s reading business_deletion_requests without confirm_to: %v", role, err)
		}
		opWant(t, as(`UPDATE public.business_deletion_requests SET completed_at = clock_timestamp() WHERE id = '`+bdID.String()+`'`),
			sqlstateInsufficientPrivi, "(n) "+role+" writing business_deletion_requests.completed_at")
	}
	// The erasure job's role writes it: tappa_app, on the approved request.
	if err := bdAsApp(t, ctx, tx, bdBusiness.tenant, func(sp pgx.Tx) error {
		_, err := sp.Exec(ctx, `UPDATE business_deletion_requests SET completed_at = clock_timestamp() WHERE tenant_id = $1 AND id = $2`,
			bdBusiness.tenant, bdID)
		return err
	}); err != nil {
		t.Errorf("(n) tappa_app completing the approved request: %v", err)
	}
	if s := bdStateOf(t, ctx, tx, bdID); !s.completed {
		t.Errorf("(n) the approved request is not completed after tappa_app's write: %+v", s)
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM (VALUES ('tappa_readonly'), ('tappa_readwrite')) r(n)
	        CROSS JOIN (VALUES ('SELECT'), ('INSERT'), ('UPDATE'), ('REFERENCES')) v(p)
	        WHERE has_column_privilege(r.n, 'public.transaction_voids', 'reason', v.p)`); n != 0 {
		t.Errorf("(n) %d privileges of the two roles reach transaction_voids.reason", n)
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM pg_attribute WHERE attrelid = 'public.transaction_voids'::regclass
	        AND attname = 'reason' AND has_column_privilege('tappa_app', attrelid, attnum, 'SELECT')`); n != 1 {
		t.Errorf("(n) PREMISE: tappa_app must still read transaction_voids.reason (00147), got %d", n)
	}

	// (g)
	aiExec(t, ctx, tx, `CREATE TABLE public.zz_scoped_access_probe (x int)`)
	var ro, rw string
	if err := tx.QueryRow(ctx, `SELECT
	        concat_ws(',', CASE WHEN has_table_privilege('tappa_readonly', 'public.zz_scoped_access_probe', 'SELECT') THEN 'SELECT' END,
	                       CASE WHEN has_table_privilege('tappa_readonly', 'public.zz_scoped_access_probe', 'INSERT') THEN 'INSERT' END,
	                       CASE WHEN has_table_privilege('tappa_readonly', 'public.zz_scoped_access_probe', 'UPDATE') THEN 'UPDATE' END,
	                       CASE WHEN has_table_privilege('tappa_readonly', 'public.zz_scoped_access_probe', 'DELETE') THEN 'DELETE' END),
	        concat_ws(',', CASE WHEN has_table_privilege('tappa_readwrite', 'public.zz_scoped_access_probe', 'SELECT') THEN 'SELECT' END,
	                       CASE WHEN has_table_privilege('tappa_readwrite', 'public.zz_scoped_access_probe', 'INSERT') THEN 'INSERT' END,
	                       CASE WHEN has_table_privilege('tappa_readwrite', 'public.zz_scoped_access_probe', 'UPDATE') THEN 'UPDATE' END,
	                       CASE WHEN has_table_privilege('tappa_readwrite', 'public.zz_scoped_access_probe', 'DELETE') THEN 'DELETE' END)`).Scan(&ro, &rw); err != nil {
		t.Fatal(err)
	}
	if ro != "SELECT" || rw != "SELECT" {
		t.Errorf("(g) a table created after the file ran: tappa_readonly %q, tappa_readwrite %q (want SELECT for both)", ro, rw)
	}

	// (h) inside a savepoint, so the refusal rolls back only itself.
	sp, err := tx.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	aiExec(t, ctx, sp, `GRANT UPDATE ON public.feed_counters TO tappa_app`)
	_, err = sp.Conn().PgConn().Exec(ctx, sql).ReadAll()
	if err == nil || !strings.Contains(err.Error(), "definer-only table") {
		t.Errorf("(h) with tappa_app granted UPDATE on feed_counters, the file must refuse in its postcondition; got %v", err)
	}
	if err := sp.Rollback(ctx); err != nil {
		t.Fatal(err)
	}

	// (k) the M17 refusals, each in its own savepoint as (h): a withheld privilege handed back by a path
	// the file's REVOKEs do not reach must stop the run, and so must a table withheld outside its list.
	for _, c := range []struct {
		what  string
		gate  string // the case runs only where this relation exists ("" = always)
		setup []string
		want  string // "" = the run must SUCCEED
	}{
		{"tappa_app granted table-level INSERT on admin_users (part 1 copies it table-level, so role comes along)", "",
			[]string{`GRANT INSERT ON public.admin_users TO tappa_app`}, "widens a manager's scope"},
		{"a table created after the first run and then withheld from both roles", "",
			[]string{`CREATE TABLE public.zz_scoped_access_withheld (x int)`,
				`REVOKE ALL ON public.zz_scoped_access_withheld FROM tappa_readonly, tappa_readwrite`}, "withheld these from the ops roles"},
		// THE FREE-TEXT COLUMNS' tables (sec LOW-1 of 40f4f205): their table-level SELECT is skipped on purpose, so
		// the check reads every other column -- one column taken back from one role, or the whole table from both,
		// is refused instead of handed back by the file's column GRANT.
		{"a column besides transaction_voids.reason taken back from one role", "public.transaction_voids",
			[]string{`REVOKE SELECT (voided_by) ON public.transaction_voids FROM tappa_readonly`},
			"withheld these columns from the ops roles: transaction_voids.voided_by (tappa_readonly)"},
		{"business_deletion_requests taken back whole from both roles", "public.business_deletion_requests",
			[]string{`REVOKE ALL ON public.business_deletion_requests FROM tappa_readonly, tappa_readwrite`},
			"withheld these columns from the ops roles: business_deletion_requests.id (tappa_readonly)"},
		{"PUBLIC granted SELECT on a personal table (the file revokes from the two roles only)", "public.employee_personal_details",
			[]string{`GRANT SELECT ON public.employee_personal_details TO PUBLIC`}, "reaches an M17 personal table"},
		// The first-run boundary: the same withheld table, but without an earlier run's mark (tappa_owner's
		// default SELECT for tappa_readonly in public) the check is skipped and the run grants it -- the
		// case above, with the mark, is refused.
		{"a withheld table without an earlier run's default-privilege mark (the check is skipped)", "",
			[]string{`ALTER DEFAULT PRIVILEGES FOR ROLE tappa_owner IN SCHEMA public REVOKE SELECT ON TABLES FROM tappa_readonly`,
				`CREATE TABLE public.zz_scoped_access_withheld (x int)`,
				`REVOKE ALL ON public.zz_scoped_access_withheld FROM tappa_readonly, tappa_readwrite`}, ""},
	} {
		if c.gate != "" && opInt(t, ctx, tx, `SELECT (to_regclass($1) IS NOT NULL)::int`, c.gate) == 0 {
			continue
		}
		sp, err := tx.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, q := range c.setup {
			aiExec(t, ctx, sp, q)
		}
		_, err = sp.Conn().PgConn().Exec(ctx, sql).ReadAll()
		switch {
		case c.want == "" && err != nil:
			t.Errorf("(k) %s: the file must run; got %v", c.what, err)
		case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
			t.Errorf("(k) %s: the file must refuse with %q; got %v", c.what, c.want, err)
		}
		if err := sp.Rollback(ctx); err != nil {
			t.Fatal(err)
		}
	}

	// (m) the three readers of the withheld list, cut out of the file, each in its own savepoint: with
	// the list and txid as the file leaves them the reader runs (the control); with an empty list, an
	// empty txid, or an earlier transaction's txid it refuses exactly as with no list at all.
	const refusal = "is not set by this transaction"
	var readers []string
	for _, b := range regexp.MustCompile(`(?ms)^DO \$\$\n.*?^\$\$;$`).FindAllString(sql, -1) {
		if strings.Contains(b, "current_setting('scoped_access.withheld'") {
			readers = append(readers, b)
		}
	}
	if len(readers) != 3 {
		t.Fatalf("(m) anti-vacuity: %d DO blocks read scoped_access.withheld, want 3", len(readers))
	}
	for i, block := range readers {
		for _, c := range []struct {
			what, setup, want string // want "" = the reader must run
		}{
			{"the list and txid as the file sets them (control)",
				`SELECT set_config('scoped_access.txid', txid_current()::text, true)`, ""},
			{"an empty list", `SELECT set_config('scoped_access.withheld', '', true)`, refusal},
			{"an empty list and txid",
				`SELECT set_config('scoped_access.withheld', '', true), set_config('scoped_access.txid', '', true)`, refusal},
			{"the list with an empty txid", `SELECT set_config('scoped_access.txid', '', true)`, refusal},
			{"the list with an earlier transaction's txid",
				`SELECT set_config('scoped_access.txid', (txid_current() - 1)::text, true)`, refusal},
		} {
			sp, err := tx.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			aiExec(t, ctx, sp, c.setup)
			_, err = sp.Conn().PgConn().Exec(ctx, block).ReadAll()
			switch {
			case c.want == "" && err != nil:
				t.Errorf("(m) reader %d, %s: it must run; got %v", i+1, c.what, err)
			case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
				t.Errorf("(m) reader %d, %s: it must refuse with %q; got %v", i+1, c.what, c.want, err)
			}
			if err := sp.Rollback(ctx); err != nil {
				t.Fatal(err)
			}
		}
	}
	// (m) a value left in a SESSION by an earlier transaction (set_config(..., false), the stamp
	// included): a new transaction still reads the list, and every reader refuses it. Each reader's
	// refusal is its first statement, so this connection takes no lock the test's transaction holds.
	stale, err := pgx.Connect(ctx, opOwnerDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := stale.Close(context.Background()); err != nil {
			t.Logf("close the stale-session connection: %v", err)
		}
	}()
	if _, err := stale.Exec(ctx, `SELECT set_config('scoped_access.withheld', 'public.leave_records', false),
	        set_config('scoped_access.txid', txid_current()::text, false)`); err != nil {
		t.Fatal(err)
	}
	for i, block := range readers {
		_, err := stale.PgConn().Exec(ctx, "BEGIN;\n"+block+"\nCOMMIT;").ReadAll()
		if err == nil || !strings.Contains(err.Error(), refusal) {
			t.Errorf("(m) reader %d, a session-level value from an earlier transaction: it must refuse with %q; got %v", i+1, refusal, err)
		}
		if _, err := stale.Exec(ctx, `ROLLBACK`); err != nil {
			t.Fatal(err)
		}
		var list string
		if err := stale.QueryRow(ctx, `SELECT current_setting('scoped_access.withheld', true)`).Scan(&list); err != nil {
			t.Fatal(err)
		}
		if list != "public.leave_records" {
			t.Fatalf("(m) anti-vacuity: the session-level list is %q in a later transaction, want it still there", list)
		}
	}
}
