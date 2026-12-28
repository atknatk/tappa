package db

// opscolumns00189_test.go -- Q13 Parti 28's migration 00189 on real Postgres: ADR 0048's two human ops roles
// (tappa_readonly, tappa_readwrite; BYPASSRLS) read neither transaction_voids.reason (00147) nor
// business_deletion_requests.confirm_to (00185), and every other column of both tables stays readable to them.
//
// The access the migration closes is production's, so the test builds production's shape inside the owner's rolled-back
// transaction: deploy/db/scoped-access.sql runs once (the default ACL it leaves is how a migration's new table reaches
// both roles), then the two tables are put back the way 00147's and 00185's CREATE TABLE leave them under that default
// ACL -- table-level SELECT for both roles, plus the writes an earlier run of the file copied to tappa_readwrite. In
// development and CI both roles exist and hold nothing on either table, and there 00189 must change nothing.

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

const opsColumnsFile = "00189_keep_two_free_text_columns_from_the_ops_roles.sql"

// opsColumnsOther is every column of the two tables but the withheld one, as 00189 lists them.
var opsColumnsOther = map[string]string{
	"transaction_voids":          "id, tenant_id, transaction_id, voided_by, created_at",
	"business_deletion_requests": "id, tenant_id, requested_by, requested_at, approved_at, completed_at, cancelled_at, confirm_attempts",
}

// opsColumnsWithheld is the withheld column of each table.
var opsColumnsWithheld = map[string]string{
	"transaction_voids":          "reason",
	"business_deletion_requests": "confirm_to",
}

// opsColumnsACL is every ACL entry either role holds on the two tables, table- and column-level, one line each.
func opsColumnsACL(t *testing.T, ctx context.Context, q opQuerier) string {
	t.Helper()
	var s string
	if err := q.QueryRow(ctx, `
		SELECT coalesce(string_agg(line, E'\n' ORDER BY line COLLATE "C"), '') FROM (
		  SELECT r.rolname || ' ' || c.relname || ' ' || x.privilege_type AS line
		    FROM pg_class c CROSS JOIN LATERAL aclexplode(c.relacl) x JOIN pg_roles r ON r.oid = x.grantee
		   WHERE c.oid IN ('public.transaction_voids'::regclass, 'public.business_deletion_requests'::regclass)
		     AND r.rolname IN ('tappa_readonly', 'tappa_readwrite')
		  UNION ALL
		  SELECT r.rolname || ' ' || c.relname || '.' || a.attname || ' ' || x.privilege_type
		    FROM pg_attribute a JOIN pg_class c ON c.oid = a.attrelid
		   CROSS JOIN LATERAL aclexplode(a.attacl) x JOIN pg_roles r ON r.oid = x.grantee
		   WHERE c.oid IN ('public.transaction_voids'::regclass, 'public.business_deletion_requests'::regclass)
		     AND r.rolname IN ('tappa_readonly', 'tappa_readwrite')) s`).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

// opsColumnsRunUp runs 00189's Up and puts the transaction's lock_timeout back: the Up's SET LOCAL would otherwise
// hold for the rest of the test's transaction.
func opsColumnsRunUp(t *testing.T, ctx context.Context, tx pgx.Tx, up, what string) {
	t.Helper()
	var was string
	if err := tx.QueryRow(ctx, `SELECT current_setting('lock_timeout')`).Scan(&was); err != nil {
		t.Fatal(err)
	}
	opRunSection(t, ctx, tx, up, what)
	if _, err := tx.Exec(ctx, `SELECT set_config('lock_timeout', $1, true)`, was); err != nil {
		t.Fatal(err)
	}
}

// opsColumnsAs runs stmt as role in its own savepoint and returns its error.
func opsColumnsAs(t *testing.T, ctx context.Context, tx pgx.Tx, role, stmt string) error {
	t.Helper()
	sp, err := tx.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sp.Rollback(ctx) }()
	if _, err := sp.Exec(ctx, `SET LOCAL ROLE `+role); err != nil {
		t.Fatalf("SET LOCAL ROLE %s: %v", role, err)
	}
	_, err = sp.Exec(ctx, stmt)
	return err
}

// opsColumnsWithholds asserts what 00189 leaves, asked as the roles themselves: the withheld column of each table is
// refused with 42501, every other column reads, and no verb on the withheld column is left.
func opsColumnsWithholds(t *testing.T, ctx context.Context, tx pgx.Tx, when string) {
	t.Helper()
	for _, role := range []string{"tappa_readonly", "tappa_readwrite"} {
		for table, col := range opsColumnsWithheld {
			opWant(t, opsColumnsAs(t, ctx, tx, role, `SELECT `+col+` FROM public.`+table), sqlstateInsufficientPrivi,
				when+": "+role+" reading "+table+"."+col)
			if err := opsColumnsAs(t, ctx, tx, role, `SELECT `+opsColumnsOther[table]+` FROM public.`+table); err != nil {
				t.Errorf("%s: %s reading %s without %s: %v", when, role, table, col, err)
			}
		}
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM (VALUES ('tappa_readonly'), ('tappa_readwrite')) r(n)
	        CROSS JOIN (VALUES ('public.transaction_voids', 'reason'), ('public.business_deletion_requests', 'confirm_to')) f(tab, col)
	        CROSS JOIN (VALUES ('SELECT'), ('INSERT'), ('UPDATE'), ('REFERENCES')) v(p)
	        WHERE has_column_privilege(r.n, f.tab::regclass, f.col, v.p)`); n != 0 {
		t.Errorf("%s: %d privileges of the two roles reach transaction_voids.reason or business_deletion_requests.confirm_to", when, n)
	}
}

// opsColumnsProductionShape puts the two tables the way production holds them without 00189: what 00147's and 00185's
// CREATE TABLE got from the default ACL (table-level SELECT for both roles), and what a run of scoped-access.sql before
// its free-text part copied to tappa_readwrite from tappa_app.
func opsColumnsProductionShape(t *testing.T, ctx context.Context, tx pgx.Tx) {
	t.Helper()
	aiExec(t, ctx, tx, `REVOKE ALL ON public.transaction_voids, public.business_deletion_requests FROM tappa_readonly, tappa_readwrite`)
	aiExec(t, ctx, tx, `GRANT SELECT ON public.transaction_voids, public.business_deletion_requests TO tappa_readonly, tappa_readwrite`)
	aiExec(t, ctx, tx, `GRANT INSERT (tenant_id, transaction_id, reason, voided_by) ON public.transaction_voids TO tappa_readwrite`)
	aiExec(t, ctx, tx, `GRANT INSERT (id, tenant_id, requested_by, requested_at, confirm_to),
	        UPDATE (completed_at, confirm_to, confirm_attempts) ON public.business_deletion_requests TO tappa_readwrite`)
}

// TestOpsColumns00189_NeitherOpsRoleReadsTheTwoFreeTextColumns: (a) at HEAD -- 00189 applied by CI's own migrate --
// both roles exist and hold nothing on either table, and the Up run again changes nothing (development's shape); (b) the
// mechanism: under the default ACL scoped-access.sql leaves, a table created as tappa_owner is born with table-level
// SELECT for both roles, so its every column -- a free-text one too -- is readable; (c) with the two tables in that shape
// (and tappa_readwrite's copied INSERT/UPDATE on them), both roles read reason and confirm_to -- the finding; (d) after
// the Up neither does (42501), every other column of both tables still reads, and tappa_readwrite keeps its copied writes
// on other columns; (e) the Up is idempotent; (f) scoped-access.sql's next run, with its withheld check live (an earlier
// run's mark is there), passes and converges to its first run's privileges; (g) the Down gives neither column back and the
// Up after it changes nothing; (h) the Up's self-check refuses (55000) a reach the blocks do not take back -- a role
// membership that reads confirm_to, a table-level INSERT on transaction_voids, a role that reads one column but not
// the others -- and the Up without its first DO block refuses the same way; (i) a cluster without the roles runs the Up
// unchanged.
func TestOpsColumns00189_NeitherOpsRoleReadsTheTwoFreeTextColumns(t *testing.T) {
	ctx, tx := opTx(t)
	asCanCreateRoles(t, ctx, tx)
	up, down := opMigrationSections(t, opsColumnsFile)

	// (a) development's shape.
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM pg_roles WHERE rolname IN ('tappa_readonly', 'tappa_readwrite')`); n != 2 {
		t.Fatalf("(a) PREMISE: %d of the two ops roles exist (scripts/db-init/01-roles.sql creates both)", n)
	}
	if got := opsColumnsACL(t, ctx, tx); got != "" {
		t.Fatalf("(a) at HEAD the ops roles hold privileges on the two tables -- a migration granted a BYPASSRLS role something:\n%s", got)
	}
	opsColumnsRunUp(t, ctx, tx, up, "(a) 00189 Up beside roles that hold nothing")
	if got := opsColumnsACL(t, ctx, tx); got != "" {
		t.Fatalf("(a) the Up granted roles that held nothing:\n%s", got)
	}

	// (b) the mechanism, in a savepoint: the default ACL's own line, then a table created as the owner.
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		aiExec(t, ctx, sp, `ALTER DEFAULT PRIVILEGES FOR ROLE tappa_owner IN SCHEMA public GRANT SELECT ON TABLES TO tappa_readonly, tappa_readwrite`)
		aiExec(t, ctx, sp, `CREATE TABLE public.zz_ops_columns_probe (id int, note text)`)
		if n := opInt(t, ctx, sp, `SELECT count(*) FROM (VALUES ('tappa_readonly'), ('tappa_readwrite')) r(n)
		        WHERE EXISTS (SELECT 1 FROM pg_class c CROSS JOIN LATERAL aclexplode(c.relacl) x
		                       WHERE c.oid = 'public.zz_ops_columns_probe'::regclass AND x.grantee = r.n::regrole AND x.privilege_type = 'SELECT')
		          AND has_column_privilege(r.n, 'public.zz_ops_columns_probe', 'note', 'SELECT')`); n != 2 {
			t.Errorf("(b) a table born under the default ACL: %d of the two roles hold table-level SELECT and read its free-text column", n)
		}
	})

	// The file's first run (no earlier mark: its withheld check is skipped), then the two tables as production holds
	// them without 00189 (opsColumnsProductionShape).
	sql := scopedAccessSQL(t)
	opRunSection(t, ctx, tx, sql, "scoped-access.sql (first run)")
	first := scopedAccessSnapshot(t, ctx, tx)
	opsColumnsProductionShape(t, ctx, tx)

	// (c) the finding.
	for _, role := range []string{"tappa_readonly", "tappa_readwrite"} {
		for table, col := range opsColumnsWithheld {
			if err := opsColumnsAs(t, ctx, tx, role, `SELECT `+col+` FROM public.`+table); err != nil {
				t.Fatalf("(c) PREMISE: %s cannot read %s.%s before 00189, so the Up is not tested against the access: %v", role, table, col, err)
			}
		}
	}

	// (d) the Up.
	opsColumnsRunUp(t, ctx, tx, up, "00189 Up beside the production shape")
	opsColumnsWithholds(t, ctx, tx, "(d)")
	if n := opInt(t, ctx, tx, `SELECT (has_column_privilege('tappa_readwrite', 'public.transaction_voids', 'voided_by', 'INSERT')
	        AND has_column_privilege('tappa_readwrite', 'public.business_deletion_requests', 'confirm_attempts', 'UPDATE'))::int`); n != 1 {
		t.Errorf("(d) the Up took a copied write on another column from tappa_readwrite; those are the file's to copy")
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM pg_attribute WHERE attrelid = 'public.transaction_voids'::regclass
	        AND attname = 'reason' AND has_column_privilege('tappa_app', attrelid, attnum, 'SELECT')`); n != 1 {
		t.Errorf("(d) PREMISE: tappa_app must still read transaction_voids.reason (00147)")
	}

	// (e) idempotent.
	once := opsColumnsACL(t, ctx, tx)
	opsColumnsRunUp(t, ctx, tx, up, "00189 Up (second run)")
	if again := opsColumnsACL(t, ctx, tx); again != once {
		t.Errorf("(e) a second Up changed the privileges.\nfirst:\n%s\nsecond:\n%s", once, again)
	}

	// (h) the mutation and the self-check, each in a savepoint that first puts the production shape back (after (d), so
	// that a RED run without the narrowing fails on the read itself).
	blocks := strings.Split(up, "-- +goose StatementBegin")
	if len(blocks) != 3 {
		t.Fatalf("(h) PREMISE: 00189's Up has %d statement blocks, want 2", len(blocks)-1)
	}
	firstBlock, _, ok := strings.Cut(blocks[1], "-- +goose StatementEnd")
	if !ok || !strings.Contains(firstBlock, "GRANT SELECT (id, tenant_id, transaction_id, voided_by, created_at)") {
		t.Fatalf("(h) PREMISE: the Up's first block is not the narrowing")
	}
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		opsColumnsProductionShape(t, ctx, sp)
		cut := strings.Replace(up, firstBlock, "\nSELECT 1;\n", 1)
		opWant(t, holdingNestedRun(t, ctx, sp, cut), sqlstatePrerequisiteState, "(h) the Up without its narrowing block")
	})
	// half names the self-check's half that must refuse, by its message: the reach (first) or "a role that reads one
	// column reads all the others" (second; a column-level SELECT the first block leaves alone, since it acts only on a
	// table-level one).
	for _, c := range []struct{ what, setup, half string }{
		{"a role membership that reads confirm_to",
			`CREATE ROLE zz_ops_columns_reader NOLOGIN;
			 GRANT SELECT (confirm_to) ON public.business_deletion_requests TO zz_ops_columns_reader;
			 GRANT zz_ops_columns_reader TO tappa_readwrite`, "reaches transaction_voids.reason"},
		{"a table-level INSERT on transaction_voids", `GRANT INSERT ON public.transaction_voids TO tappa_readwrite`,
			"reaches transaction_voids.reason"},
		{"a role that reads only id of transaction_voids",
			`REVOKE SELECT ON public.transaction_voids FROM tappa_readonly;
			 GRANT SELECT (id) ON public.transaction_voids TO tappa_readonly`, "but not every column besides the withheld one"},
	} {
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
			opsColumnsProductionShape(t, ctx, sp)
			aiExec(t, ctx, sp, c.setup)
			err := holdingNestedRun(t, ctx, sp, up)
			opWant(t, err, sqlstatePrerequisiteState, "(h) the Up beside "+c.what)
			if _, msg := opCode(err); !strings.Contains(msg, c.half) {
				t.Errorf("(h) the Up beside %s was refused by the other half of the self-check: %q, want %q", c.what, msg, c.half)
			}
		})
	}

	// (f) the file's next run: its withheld check is live (the first run's default-privilege mark; it leaves the two tables'
	// table-level SELECT out on purpose); it must pass and leave exactly what its first run left.
	opRunSection(t, ctx, tx, sql, "scoped-access.sql (after 00189)")
	if again := scopedAccessSnapshot(t, ctx, tx); again != first {
		t.Errorf("(f) the file after 00189 did not converge to its first run.\nfirst:\n%s\nafter 00189:\n%s", first, again)
	}
	opsColumnsWithholds(t, ctx, tx, "(f)")

	// (g) the Down gives nothing back; the Up after it changes nothing.
	before := opsColumnsACL(t, ctx, tx)
	opRunSection(t, ctx, tx, down, "00189 Down")
	if got := opsColumnsACL(t, ctx, tx); got != before {
		t.Errorf("(g) the Down changed the privileges.\nbefore:\n%s\nafter:\n%s", before, got)
	}
	opsColumnsWithholds(t, ctx, tx, "(g) after the Down")
	opsColumnsRunUp(t, ctx, tx, up, "00189 Up after its Down")
	if got := opsColumnsACL(t, ctx, tx); got != before {
		t.Errorf("(g) the Up after the Down changed the privileges.\nbefore:\n%s\nafter:\n%s", before, got)
	}

	// (i) a cluster without the roles.
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		aiExec(t, ctx, sp, `ALTER ROLE tappa_readonly RENAME TO zz_ops_columns_was_readonly`)
		aiExec(t, ctx, sp, `ALTER ROLE tappa_readwrite RENAME TO zz_ops_columns_was_readwrite`)
		if err := holdingNestedRun(t, ctx, sp, up); err != nil {
			t.Errorf("(i) the Up on a cluster without the ops roles: %v", err)
		}
	})
}
