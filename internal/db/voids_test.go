package db

// voids_test.go -- M17-29's migration 00147 on real Postgres: transaction_voids is born with the five (tenant_id,
// ENABLE + FORCE RLS, the policy, the tenant index, the narrow GRANTs), is append-only for every role, and its BEFORE
// INSERT belt refuses -- by name -- a void whose writer is not the transaction's actor, of a record not in the
// business, of a holding row, of what nothing voids, of a linked manager's own record, and by an inactive writer;
// one void per record; the reason's CHECKs; the review's belt refuses a decision of a voided record; the Down refuses
// over a row, gives 00134's review body back and the Up comes back.

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	voidFile = "00147_void_a_record.sql"
	// voidMigration is 00147's number: its Down refuses while a void exists, and the void domain's tests commit them.
	voidMigration = 147
	voidSQL       = `INSERT INTO transaction_voids (tenant_id, transaction_id, reason, voided_by) VALUES ($1, $2, $3, $4)`
)

// voidSetAsideSQL lifts 00147's Down refusal inside a walk's transaction: every void. The table is append-only for
// every role (tappa_forbid_mutation), so the triggers are set aside for the statement; the rollback brings the rows
// back.
const voidSetAsideSQL = `SET LOCAL session_replication_role = replica;
DELETE FROM public.transaction_voids;
SET LOCAL session_replication_role = origin;`

// voidDownTables are what 00147's Down locks, in one statement (sorted).
var voidDownTables = []string{"admin_users", "tenants", "transaction_voids", "transactions"}

// vdRecord writes a tap (qr) record of employee at KM's venue as the owner, in KM's context (the feed's trigger wants
// it), and returns its id. A reject or an ignored row carries no direction (00014).
func vdRecord(t *testing.T, ctx context.Context, tx pgx.Tx, w mlWorld, employee uuid.UUID, verdict string, practice bool) uuid.UUID {
	t.Helper()
	var typ any = "in"
	if verdict == "reject" || verdict == "ignored" {
		typ = nil
	}
	aiExec(t, ctx, tx, `SELECT set_config('app.tenant_id', $1, true)`, w.km.String())
	defer aiExec(t, ctx, tx, `SELECT set_config('app.tenant_id', '', true)`)
	var id uuid.UUID
	if err := tx.QueryRow(ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type, practice)
	                            VALUES ($1, $2, $3, now() - interval '3 hours', $4, 'qr', $5, $6) RETURNING id`,
		w.km, employee, w.kmVenue, verdict, typ, practice).Scan(&id); err != nil {
		t.Fatalf("a %s record: %v", verdict, err)
	}
	return id
}

// vdVoid is one void as tappa_app in KM's context, actor marked (rolled back).
func vdVoid(t *testing.T, ctx context.Context, tx pgx.Tx, w mlWorld, actor, record, writer uuid.UUID, reason string) error {
	t.Helper()
	m := mlMark{}
	if actor != uuid.Nil {
		m = mlActor(actor)
	}
	return mlExec(t, ctx, tx, w.km, m, voidSQL, w.km, record, reason, writer)
}

// TestVoids00147_TheFiveAndTheReach: the table's columns, keys and CHECKs by name, ENABLE and FORCE, the policy on the
// NULLIF expression (USING and WITH CHECK), an index led by tenant_id, and tappa_app's reach -- SELECT and INSERT on
// the named columns only, no UPDATE, DELETE or TRUNCATE; the belt is an invoker trigger function no role but its owner
// executes.
func TestVoids00147_TheFiveAndTheReach(t *testing.T) {
	ctx, tx := opTx(t)
	var cols []string
	rows, err := tx.Query(ctx, `SELECT attname FROM pg_attribute WHERE attrelid = 'public.transaction_voids'::regclass AND attnum > 0 AND NOT attisdropped ORDER BY attnum`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			t.Fatal(err)
		}
		cols = append(cols, c)
	}
	rows.Close()
	if want := []string{"id", "tenant_id", "transaction_id", "reason", "voided_by", "created_at"}; !slices.Equal(cols, want) {
		t.Errorf("columns %v, want %v", cols, want)
	}
	for _, c := range []string{"transaction_voids_pkey", "transaction_voids_one_per_record", "transaction_voids_record_fk",
		"transaction_voids_voided_by_fk", "transaction_voids_reason_length", "transaction_voids_reason_trimmed"} {
		if opInt(t, ctx, tx, `SELECT count(*) FROM pg_constraint WHERE conrelid = 'public.transaction_voids'::regclass AND conname = $1`, c) != 1 {
			t.Errorf("no constraint %s", c)
		}
	}
	if opInt(t, ctx, tx, `SELECT count(*) FROM pg_class WHERE oid = 'public.transaction_voids'::regclass AND relrowsecurity AND relforcerowsecurity`) != 1 {
		t.Error("transaction_voids is not ENABLE and FORCE ROW LEVEL SECURITY")
	}
	var qual, check string
	if err := tx.QueryRow(ctx, `SELECT coalesce(qual, ''), coalesce(with_check, '') FROM pg_policies WHERE tablename = 'transaction_voids' AND policyname = 'transaction_voids_tenant_isolation'`).
		Scan(&qual, &check); err != nil {
		t.Fatalf("the policy: %v", err)
	}
	for _, s := range []string{qual, check} {
		if !strings.Contains(s, "NULLIF(current_setting('app.tenant_id'") || !strings.Contains(s, "tenant_id =") {
			t.Errorf("the policy's expression %q is not the NULLIF form on tenant_id", s)
		}
	}
	if opInt(t, ctx, tx, `SELECT count(*) FROM pg_index i JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = i.indkey[0]
	                       WHERE i.indrelid = 'public.transaction_voids'::regclass AND a.attname = 'tenant_id'`) == 0 {
		t.Error("no index of transaction_voids is led by tenant_id")
	}
	for _, c := range []struct {
		priv string
		want bool
	}{{"SELECT", true}, {"INSERT", true}, {"UPDATE", false}, {"DELETE", false}, {"TRUNCATE", false}} {
		var table bool
		if err := tx.QueryRow(ctx, `SELECT has_table_privilege('tappa_app', 'public.transaction_voids', $1)`, c.priv).Scan(&table); err != nil {
			t.Fatal(err)
		}
		if c.priv == "SELECT" || c.priv == "INSERT" {
			// Column grants only: the table-level privilege is absent, the column's is there.
			if table {
				t.Errorf("tappa_app holds table-level %s; want column grants only", c.priv)
			}
			continue
		}
		if table != c.want {
			t.Errorf("tappa_app's %s on transaction_voids: %v, want %v", c.priv, table, c.want)
		}
	}
	for _, c := range []struct {
		col, priv string
		want      bool
	}{
		{"reason", "INSERT", true}, {"voided_by", "INSERT", true}, {"id", "INSERT", false}, {"created_at", "INSERT", false},
		{"created_at", "SELECT", true}, {"reason", "SELECT", true}, {"reason", "UPDATE", false},
	} {
		var got bool
		if err := tx.QueryRow(ctx, `SELECT has_column_privilege('tappa_app', 'public.transaction_voids', $1, $2)`, c.col, c.priv).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != c.want {
			t.Errorf("tappa_app's %s on transaction_voids.%s: %v, want %v", c.priv, c.col, got, c.want)
		}
	}
	var definer bool
	var acl string
	if err := tx.QueryRow(ctx, `SELECT prosecdef, coalesce(proacl::text, '') FROM pg_proc WHERE oid = 'public.transaction_voids_belt()'::regprocedure`).Scan(&definer, &acl); err != nil {
		t.Fatal(err)
	}
	// The acl is the owner's own grant alone (`{tappa_owner=X/tappa_owner}`): no PUBLIC entry (an empty grantee,
	// `=X/` at an entry's start), no other role. An empty acl is the default, which is PUBLIC's EXECUTE.
	entries := strings.Split(strings.Trim(acl, "{}"), ",")
	if definer || len(entries) != 1 || !strings.HasPrefix(entries[0], "tappa_owner=X/") {
		t.Errorf("the belt: definer %v, acl %q; want an invoker only its owner executes", definer, acl)
	}
}

// TestRLS_Voids_TenantIsolation: a void in KM and one in C; KM's unfiltered read counts its own one, a read with no
// tenant context counts none. From KM's context a void naming C's record is refused (the belt, an invoker, cannot see
// the record under KM's RLS: void_record_unknown) and writes nothing.
func TestRLS_Voids_TenantIsolation(t *testing.T) {
	ctx, tx := opTx(t)
	w := mlNewWorld(t, ctx, tx)
	kmRecord := vdRecord(t, ctx, tx, w, w.eOther, "ok", false)
	aiExec(t, ctx, tx, voidSQL, w.km, kmRecord, "km's void", w.owner)
	aiExec(t, ctx, tx, `SELECT set_config('app.tenant_id', $1, true)`, w.c.String())
	// C's record is a flag: it writes no punch event (punch_feed's arm is `verdict = 'ok'`), so this one fixture
	// transaction stays in KM's counter set -- one counter set per transaction (ADR 0028 §5, TF001). A flag is voidable
	// (00147's belt), and isolation is all this record is for.
	var cRecord uuid.UUID
	if err := tx.QueryRow(ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type)
	                            VALUES ($1, $2, $3, now() - interval '3 hours', 'flag', 'qr', 'in') RETURNING id`, w.c, w.cEmployee, w.cVenue).Scan(&cRecord); err != nil {
		t.Fatal(err)
	}
	aiExec(t, ctx, tx, `SELECT set_config('app.tenant_id', '', true)`)
	aiExec(t, ctx, tx, voidSQL, w.c, cRecord, "c's void", w.cOwner)
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM transaction_voids WHERE tenant_id = ANY ($1)`, []uuid.UUID{w.km, w.c}); n != 2 {
		t.Fatalf("PREMISE: the owner sees %d voids of the two businesses, want 2", n)
	}
	for _, c := range []struct {
		tenant uuid.UUID
		want   int64
		what   string
	}{{w.km, 1, "KM's unfiltered read"}, {uuid.Nil, 0, "a read with no tenant context"}} {
		var seen int64
		if err := aiApp(t, ctx, tx, c.tenant, func(app pgx.Tx) error {
			return app.QueryRow(ctx, `SELECT count(*) FROM transaction_voids`).Scan(&seen)
		}); err != nil {
			t.Fatal(err)
		}
		if seen != c.want {
			t.Errorf("%s counts %d voids, want %d", c.what, seen, c.want)
		}
	}
	err := mlExec(t, ctx, tx, w.km, mlActor(w.cOwner), voidSQL, w.c, cRecord, "from km", w.cOwner)
	mlRefused(t, err, sqlstateCheckViolation, "void_record_unknown", "a void names a record of its own business", "a void naming C from KM's context")
}

// TestVoids00147_AppendOnlyForEveryRole: tappa_app holds no UPDATE or DELETE (42501); the owner is refused by
// tappa_forbid_mutation (23001), TRUNCATE too.
func TestVoids00147_AppendOnlyForEveryRole(t *testing.T) {
	ctx, tx := opTx(t)
	w := mlNewWorld(t, ctx, tx)
	r := vdRecord(t, ctx, tx, w, w.eOther, "ok", false)
	aiExec(t, ctx, tx, voidSQL, w.km, r, "as written", w.owner)
	const update = `UPDATE transaction_voids SET reason = 'changed' WHERE tenant_id = $1`
	opWant(t, mlExec(t, ctx, tx, w.km, mlActor(w.owner), update, w.km), sqlstateInsufficientPrivi, "tappa_app's UPDATE")
	opWant(t, mlExec(t, ctx, tx, w.km, mlActor(w.owner), `DELETE FROM transaction_voids WHERE tenant_id = $1`, w.km), sqlstateInsufficientPrivi, "tappa_app's DELETE")
	opWant(t, opTry(t, ctx, tx, update, w.km), sqlstateRestrictViolation, "the owner's UPDATE")
	opWant(t, opTry(t, ctx, tx, `DELETE FROM transaction_voids WHERE tenant_id = $1`, w.km), sqlstateRestrictViolation, "the owner's DELETE")
	opWant(t, opTry(t, ctx, tx, `TRUNCATE transaction_voids`), sqlstateRestrictViolation, "the owner's TRUNCATE")
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM transaction_voids WHERE tenant_id = $1 AND reason = 'as written'`, w.km); n != 1 {
		t.Errorf("%d voids as written after the refused changes, want 1", n)
	}
}

// TestVoids00147_TheBeltRefusesEachByName: every arm of transaction_voids_belt with its own probe (each probe breaks
// that arm alone) and its control. The holding arm is asked on tappa_app's path and on the owner's.
func TestVoids00147_TheBeltRefusesEachByName(t *testing.T) {
	ctx, tx := opTx(t)
	w := mlNewWorld(t, ctx, tx)
	ok := vdRecord(t, ctx, tx, w, w.eOther, "ok", false)

	// (a) the writer is the transaction's verified actor -- unmarked, or marked as another login.
	mlRefused(t, vdVoid(t, ctx, tx, w, uuid.Nil, ok, w.head, "x"), sqlstateCheckViolation, "void_names_its_writer", "verified actor", "an unmarked void")
	mlRefused(t, vdVoid(t, ctx, tx, w, w.head2, ok, w.head, "x"), sqlstateCheckViolation, "void_names_its_writer", "verified actor", "a void naming another login")
	// (b) a record of the business.
	mlRefused(t, vdVoid(t, ctx, tx, w, w.head, uuid.New(), w.head, "x"), sqlstateCheckViolation, "void_record_unknown", "of its own business", "a void of an id no record has")
	mlRefused(t, opTry(t, ctx, tx, voidSQL, w.km, uuid.New(), "x", w.head), sqlstateCheckViolation, "void_record_unknown", "of its own business", "the owner's void of an id no record has")
	// (c) a holding row: tappa_app's path, and the owner's (the belt binds every role but the actor arm).
	err := mlApp(t, ctx, tx, w.km, mlActor(w.head), func(app pgx.Tx) error {
		site, err := w.manual(ctx, app, mlManual{employee: w.eOther, by: w.head, verdict: "ok", site: true})
		if err != nil {
			return err
		}
		_, err = app.Exec(ctx, voidSQL, w.km, site, "x", w.head)
		return err
	})
	mlRefused(t, err, sqlstateCheckViolation, "void_not_on_a_holding_record", "a holding record is not voidable", "a void of a holding row")
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		aiExec(t, ctx, sp, `SELECT set_config('app.tenant_id', $1, true)`, w.km.String())
		site, err := w.manual(ctx, sp, mlManual{employee: w.eOther, by: w.head, verdict: "ok", site: true})
		if err != nil {
			t.Fatalf("PREMISE: the owner's holding row: %v", err)
		}
		mlRefused(t, opTry(t, ctx, sp, voidSQL, w.km, site, "x", w.owner), sqlstateCheckViolation, "void_not_on_a_holding_record",
			"a holding record is not voidable", "the owner's void of a holding row")
	})
	// (d) what nothing voids.
	for _, c := range []struct {
		what     string
		verdict  string
		practice bool
	}{{"a reject", "reject", false}, {"an ignored tap", "ignored", false}, {"a practice row", "ok", true}} {
		r := vdRecord(t, ctx, tx, w, w.eOther, c.verdict, c.practice)
		mlRefused(t, vdVoid(t, ctx, tx, w, w.head, r, w.head, "x"), sqlstateCheckViolation, "void_record_not_voidable", "not voidable", "a void of "+c.what)
	}
	// (e) a linked non-owner's own record; the linked owner's own passes.
	for _, c := range []struct {
		who            string
		admin, employe uuid.UUID
	}{{"the head-office manager", w.head, w.eHead}, {"the branch manager", w.branch, w.eBranch}} {
		r := vdRecord(t, ctx, tx, w, c.employe, "ok", false)
		mlRefused(t, vdVoid(t, ctx, tx, w, c.admin, r, c.admin, "x"), sqlstateCheckViolation, "void_not_own_record", "own record", c.who+"'s own record")
		mlPasses(t, vdVoid(t, ctx, tx, w, w.head2, r, w.head2, "x"), "CONTROL: another manager voids "+c.who+"'s record")
	}
	ownersOwn := vdRecord(t, ctx, tx, w, w.eOwner, "ok", false)
	mlPasses(t, vdVoid(t, ctx, tx, w, w.owner, ownersOwn, w.owner, "x"), "the linked owner's own record")
	// (f) an active membership of the business: a disabled login, another business's owner.
	mlRefused(t, vdVoid(t, ctx, tx, w, w.disabled, ok, w.disabled, "x"), sqlstateCheckViolation, "void_needs_active_writer", "active manager login",
		"a disabled login's void")
	mlRefused(t, vdVoid(t, ctx, tx, w, w.cOwner, ok, w.cOwner, "x"), sqlstateCheckViolation, "void_needs_active_writer", "active manager login",
		"another business's owner's void")
	// CONTROL: head office voids an unlinked person's record.
	mlPasses(t, vdVoid(t, ctx, tx, w, w.head, ok, w.head, "x"), "CONTROL: head office voids an unlinked person's ok record")
}

// TestVoids00147_OneVoidPerRecordAndTheReasonsChecks: a second void of a record is 23505 on its key, whoever writes it;
// the reason is 1..500 characters (counted as characters) and carries no outer whitespace.
func TestVoids00147_OneVoidPerRecordAndTheReasonsChecks(t *testing.T) {
	ctx, tx := opTx(t)
	w := mlNewWorld(t, ctx, tx)
	r := vdRecord(t, ctx, tx, w, w.eOther, "ok", false)
	aiExec(t, ctx, tx, voidSQL, w.km, r, "first", w.owner)
	mlRefused(t, vdVoid(t, ctx, tx, w, w.head, r, w.head, "second"), sqlstateUniqueViolation, "transaction_voids_one_per_record", "duplicate key",
		"a second void")
	fresh := vdRecord(t, ctx, tx, w, w.eOther, "ok", false)
	for _, c := range []struct {
		what, reason, constraint string
	}{
		{"an empty reason", "", "transaction_voids_reason_length"},
		{"501 characters", strings.Repeat("a", 501), "transaction_voids_reason_length"},
		{"a leading space", " typed twice", "transaction_voids_reason_trimmed"},
		{"a trailing newline", "typed twice\n", "transaction_voids_reason_trimmed"},
		{"a trailing tab", "typed twice\t", "transaction_voids_reason_trimmed"},
	} {
		// A table CHECK, not the belt: Postgres writes the message and its detail ("Failing row contains (...)", the
		// row's ids among the values), so the refusal is asserted by its code and constraint name; mlRefused's "no id"
		// rule is for the belt's own sentences.
		var pg *pgconn.PgError
		if err := opTry(t, ctx, tx, voidSQL, w.km, fresh, c.reason, w.owner); !errors.As(err, &pg) || pg.Code != sqlstateCheckViolation || pg.ConstraintName != c.constraint {
			t.Errorf("%s: %v; want %s on %s", c.what, err, sqlstateCheckViolation, c.constraint)
		}
	}
	for _, reason := range []string{"a", strings.Repeat("é", 500), "two  inner\nlines"} {
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
			mlPasses(t, opTry(t, ctx, sp, voidSQL, w.km, fresh, reason, w.owner), "CONTROL: a reason of "+string([]rune(reason)[:1])+"...")
		})
	}
}

// TestVoids00147_AVoidedRecordTakesNoReview: the review's belt refuses a decision of a voided record by name, for the
// owner's INSERT and tappa_app's; CONTROL: the same reviewer decides an unvoided flagged record.
func TestVoids00147_AVoidedRecordTakesNoReview(t *testing.T) {
	ctx, tx := opTx(t)
	w := mlNewWorld(t, ctx, tx)
	voided, other := mlFlagged(t, ctx, tx, w, w.eOther), mlFlagged(t, ctx, tx, w, w.eOther)
	aiExec(t, ctx, tx, voidSQL, w.km, voided, "voided", w.owner)
	mlRefused(t, opTry(t, ctx, tx, mlReviewSQL, w.km, voided, w.head, "approved"), sqlstateCheckViolation, "review_of_voided_record",
		"the record was voided", "the owner's review of a voided record")
	mlRefused(t, mlExec(t, ctx, tx, w.km, mlActor(w.head), mlReviewSQL, w.km, voided, w.head, "rejected"), sqlstateCheckViolation,
		"review_of_voided_record", "the record was voided", "tappa_app's review of a voided record")
	mlPasses(t, mlExec(t, ctx, tx, w.km, mlActor(w.head), mlReviewSQL, w.km, other, w.head, "approved"), "CONTROL: the review of an unvoided record")
}

// TestVoids00147_TheDown: over a void it refuses (55000) and drops nothing; as tappa_app it refuses at its runner
// guard (42501); run, the table and the belt are gone, tappa_check_transaction_review is 00134's body character for
// character, no strong lock is taken outside its named tables; the Up comes back, and a second Up refuses (55000).
func TestVoids00147_TheDown(t *testing.T) {
	ctx, tx := opTx(t)
	up, down := opMigrationSections(t, voidFile)
	got := downTables(down)
	slices.Sort(got)
	got = slices.Compact(got)
	if !slices.Equal(got, voidDownTables) {
		t.Fatalf("PREMISE: downTables found %v in 00147's Down, want %v", got, voidDownTables)
	}
	lockForDowns(t, ctx, tx, voidDownTables)
	aiExec(t, ctx, tx, voidSetAsideSQL)
	w := mlNewWorld(t, ctx, tx)
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		r := vdRecord(t, ctx, sp, w, w.eOther, "ok", false)
		aiExec(t, ctx, sp, voidSQL, w.km, r, "kept", w.owner)
		err := holdingNestedRun(t, ctx, sp, down)
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != sqlstatePrerequisiteState || !strings.Contains(pg.Message, "migration 00147 Down") {
			t.Errorf("the Down over a void answered %v, want 55000 naming 00147", err)
		}
		if opInt(t, ctx, sp, `SELECT count(*) FROM pg_class WHERE oid = to_regclass('public.transaction_voids')`) != 1 {
			t.Error("the refused Down dropped the table")
		}
	})
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		err := opAs(t, ctx, sp, "tappa_app", func(app pgx.Tx) error {
			_, err := app.Conn().PgConn().Exec(ctx, down).ReadAll()
			return err
		})
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != sqlstateInsufficientPrivi || !strings.Contains(pg.Message, "migration 00147 Down: the running role") {
			t.Fatalf("the Down as tappa_app answered %v, want 42501 naming 00147's runner guard", err)
		}
	})
	review := func(q pgx.Tx) string {
		var src string
		if err := q.QueryRow(ctx, `SELECT prosrc FROM pg_proc WHERE oid = 'public.tappa_check_transaction_review()'::regprocedure`).Scan(&src); err != nil {
			t.Fatal(err)
		}
		return src
	}
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		opRunSection(t, ctx, sp, down, "00147 Down")
		if opInt(t, ctx, sp, `SELECT count(*) FROM pg_class WHERE oid = to_regclass('public.transaction_voids')`) != 0 {
			t.Fatal("after 00147's Down the table is still there")
		}
		if opInt(t, ctx, sp, `SELECT count(*) FROM pg_proc WHERE proname = 'transaction_voids_belt'`) != 0 {
			t.Fatal("after 00147's Down the belt is still there")
		}
		body := mlFunction(t, "00134_four_eyes_and_head_office_claim_approval.sql", "tappa_check_transaction_review")
		if src := review(sp); !strings.Contains(body, src) || strings.Contains(src, "review_of_voided_record") {
			t.Errorf("after 00147's Down the review's body is not 00134's (%d characters)", len(src))
		}
		if extra := strongTableLocksOutside(t, ctx, sp, voidDownTables); len(extra) > 0 {
			t.Errorf("the Down took a strong lock on %v, outside the tables it names", extra)
		}
		opRunSection(t, ctx, sp, up, "00147 Up again")
		if opInt(t, ctx, sp, `SELECT count(*) FROM pg_class WHERE oid = to_regclass('public.transaction_voids')`) != 1 {
			t.Error("after the Up again the table is not there")
		}
		if !strings.Contains(review(sp), "review_of_voided_record") {
			t.Error("after the Up again the review's belt has no voided arm")
		}
	})
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		err := holdingNestedRun(t, ctx, sp, up)
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != sqlstatePrerequisiteState || !strings.Contains(pg.Message, "already there") {
			t.Errorf("a second Up answered %v, want 55000 naming the table already there", err)
		}
	})
}
