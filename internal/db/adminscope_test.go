package db

// adminscope_test.go -- migration 00122 (M17-03, ADR 0052 Ç1): a panel manager scoped to locations.
// The mode column and its trigger, the scope table, the three writes of adminscope.go and their owners'
// predicate, and the one reader (db/queries/adminscopes.sql), against real Postgres. Everything runs in
// opTx's transaction, rolled back; the product's statements run as tappa_app in the tenant's context.

import (
	"context"
	"errors"
	"go/ast"
	"go/constant"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
	"github.com/atknatk/tappa/test/dbenv"
)

const asFile = "00122_scope_managers_to_locations.sql"

// adminScopeMigration is 00122's number.
const adminScopeMigration = 122

// adminScopeSetAsideSQL lifts 00122's Down refusal inside a walk's transaction -- every scope row and
// every 'locations' membership (a revival another package's test committed makes one) -- so the Down
// can run; the rollback brings them back. The 'locations' -> 'all' write is a widening 00126's arm refuses
// unmarked, so it goes the card's maintenance path for tests (M17-05): the triggers set aside for these
// two statements only (session_replication_role, transaction-local) and put back at once. In the walks
// 00126's Down has run before this already. The last statement is 00136's Down (M17-04) with its belt already lifted
// by the two before it: a walk that takes 00122 down from HEAD passes 00136 first, as goose would, so the column's
// DEFAULT is 00122's own 'all' when the column goes and when it comes back.
const adminScopeSetAsideSQL = `SET LOCAL session_replication_role = replica;
DELETE FROM public.admin_user_scopes;
UPDATE public.admin_users SET scope_mode = 'all' WHERE scope_mode = 'locations';
SET LOCAL session_replication_role = origin;
ALTER TABLE public.admin_users ALTER COLUMN scope_mode SET DEFAULT 'all';`

// asHeadOfficeForTest makes the named memberships head office ('all') through the owner connection, for a fixture
// written by tappa_app (which cannot name the mode on INSERT, and since 00136 bears a manager 'locations'): the
// tests' maintenance path (adminScopeSetAsideSQL's), triggers set aside for the one statement.
func asHeadOfficeForTest(t *testing.T, ids ...uuid.UUID) {
	t.Helper()
	ownerDSN := os.Getenv("DATABASE_MIGRATE_URL")
	if ownerDSN == "" {
		dbenv.Skip(t, "DATABASE_MIGRATE_URL not set: a head-office manager of a tappa_app fixture needs the owner connection")
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, ownerDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	for _, s := range []string{`SET LOCAL session_replication_role = replica`,
		`UPDATE public.admin_users SET scope_mode = 'all' WHERE id = ANY ($1) AND role = 'manager'`} {
		var args []any
		if strings.Contains(s, "$1") {
			args = []any{ids}
		}
		if _, err := tx.Exec(ctx, s, args...); err != nil {
			t.Fatalf("make the fixture's managers head office: %v", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
}

// aNewManagerMigration is 00136's number (M17-04): its Down refuses while a membership is 'locations', and since
// 00136 every manager another package's test writes without a mode is one.
const aNewManagerMigration = 136

// asUpReachRefusal opens the message of 00122's last Up assertion (the reach of tappa_app, PUBLIC and the
// product's other roles); the Up's two precondition blocks say something else.
const asUpReachRefusal = "migration 00122 (M17-03): tappa_app must not write a scope row's generation"

// asDownTables are the four tables 00122's Down LOCKs in one statement before it reads anything.
var asDownTables = []string{"admin_user_scopes", "admin_users", "locations", "tenants"}

// asArmsFile is 00126 (M17-05): the two scope-widening arms. Its trigger's WHEN names admin_users.scope_mode
// and its other arm sits on admin_user_scopes, so 00122's Down cannot drop them under it: a test that walks
// 00122 back takes 00126 away first (asWithoutTheArms), as goose would on the way down.
const asArmsFile = "00126_bind_scope_widening_to_the_actor.sql"

// asWithoutTheArms runs 00126's Down in the test's transaction (rolled back with it).
func asWithoutTheArms(t *testing.T, ctx context.Context, tx pgx.Tx) {
	t.Helper()
	_, down := opMigrationSections(t, asArmsFile)
	opRunSection(t, ctx, tx, down, "00126 Down")
}

// asMark names actor as the transaction's actor in tx, with tx's tenant context: what the panel's write
// does first (adminauth.Actor.Mark, M17-05) -- the _test.go exception of redline R5d.
func asMark(t *testing.T, ctx context.Context, tx pgx.Tx, tenant, actor uuid.UUID) {
	t.Helper()
	aiExec(t, ctx, tx, `SELECT set_config('app.tenant_id', $1, true), set_config('tappa.admin_actor', $2, true)`,
		tenant.String(), actor.String())
}

// asUnmark clears both again (a superuser's tenant context must not leak into the test's next statements).
func asUnmark(t *testing.T, ctx context.Context, tx pgx.Tx) {
	t.Helper()
	aiExec(t, ctx, tx, `SELECT set_config('app.tenant_id', '', true), set_config('tappa.admin_actor', '', true)`)
}

// ---------------------------------------------------------------- fixtures --

// asWorld is one business: a real owner who can sign in, a manager, two venues.
type asWorld struct {
	tenant, owner, manager, locA, locB uuid.UUID
}

func asNewWorld(t *testing.T, ctx context.Context, tx pgx.Tx) asWorld {
	t.Helper()
	w := asWorld{tenant: aiTenant(t, ctx, tx)}
	w.owner = aiAdmin(t, ctx, tx, w.tenant, aiEmail())
	w.manager = asManager(t, ctx, tx, w.tenant)
	w.locA, w.locB = asLocation(t, ctx, tx, w.tenant), asLocation(t, ctx, tx, w.tenant)
	return w
}

// asManager inserts a head-office manager membership as the owner: 'all' named, as every manager was born before
// 00136 (M17-04) -- these tests start from head office and narrow it.
func asManager(t *testing.T, ctx context.Context, q pgx.Tx, tenant uuid.UUID) uuid.UUID {
	t.Helper()
	id := uuid.New()
	aiExec(t, ctx, q, `INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role, scope_mode)
	                   VALUES ($1, $2, 'M17-03 Manager', $3, $4, 'manager', 'all')`, id, tenant, aiEmail(), opFakeDigest("a"))
	return id
}

// asManagerBefore00122 inserts a manager membership on a schema with no scope_mode (00122 walked back).
func asManagerBefore00122(t *testing.T, ctx context.Context, q pgx.Tx, tenant uuid.UUID) uuid.UUID {
	t.Helper()
	id := uuid.New()
	aiExec(t, ctx, q, `INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role)
	                   VALUES ($1, $2, 'M17-03 Manager', $3, $4, 'manager')`, id, tenant, aiEmail(), opFakeDigest("a"))
	return id
}

// asLocation inserts a venue as the owner.
func asLocation(t *testing.T, ctx context.Context, q pgx.Tx, tenant uuid.UUID) uuid.UUID {
	t.Helper()
	id := uuid.New()
	aiExec(t, ctx, q, `INSERT INTO locations (id, tenant_id, name) VALUES ($1, $2, $3)`, id, tenant, "M17-03 Venue "+id.String()[:8])
	return id
}

// asMode reads a membership's mode and generation as the owner.
func asMode(t *testing.T, ctx context.Context, q pgx.Tx, admin uuid.UUID) (string, int64) {
	t.Helper()
	var mode string
	var gen int64
	if err := q.QueryRow(ctx, `SELECT scope_mode, scope_gen FROM admin_users WHERE id = $1`, admin).Scan(&mode, &gen); err != nil {
		t.Fatalf("read the mode: %v", err)
	}
	return mode, gen
}

// asRead is the product's one reader, as tappa_app in tenant's context.
func asRead(t *testing.T, ctx context.Context, tx pgx.Tx, tenant, admin uuid.UUID) store.ReadAdminScopeRow {
	t.Helper()
	var row store.ReadAdminScopeRow
	if err := aiApp(t, ctx, tx, tenant, func(app pgx.Tx) error {
		var e error
		row, e = store.New(app).ReadAdminScope(ctx, store.ReadAdminScopeParams{TenantID: tenant, AdminUserID: admin})
		return e
	}); err != nil {
		t.Fatalf("tappa_app: ReadAdminScope: %v", err)
	}
	return row
}

// asSetMode, asInsert and asDelete run the product's three writes as tappa_app in tenant's context, with
// the actor named as the transaction's actor first -- as adminauth.Scopes.Set does (M17-05).
func asSetMode(t *testing.T, ctx context.Context, tx pgx.Tx, tenant, actor, target uuid.UUID, mode string) error {
	t.Helper()
	return asAppAs(t, ctx, tx, tenant, actor, func(app pgx.Tx) error {
		_, err := SetAdminScopeMode(ctx, app, tenant, actor, target, mode)
		return err
	})
}

func asInsert(t *testing.T, ctx context.Context, tx pgx.Tx, tenant, actor, target, location uuid.UUID) error {
	t.Helper()
	return asAppAs(t, ctx, tx, tenant, actor, func(app pgx.Tx) error {
		_, err := InsertAdminScopeRow(ctx, app, tenant, actor, target, location)
		return err
	})
}

func asDelete(t *testing.T, ctx context.Context, tx pgx.Tx, tenant, actor, target uuid.UUID) (int64, error) {
	t.Helper()
	var n int64
	err := asAppAs(t, ctx, tx, tenant, actor, func(app pgx.Tx) error {
		var e error
		n, e = DeleteAdminScopeRows(ctx, app, tenant, actor, target)
		return e
	})
	return n, err
}

// asAppAs is aiApp with actor named as the transaction's actor for fn, and cleared after.
func asAppAs(t *testing.T, ctx context.Context, tx pgx.Tx, tenant, actor uuid.UUID, fn func(app pgx.Tx) error) error {
	t.Helper()
	return aiApp(t, ctx, tx, tenant, func(app pgx.Tx) error {
		if _, err := app.Exec(ctx, `SELECT set_config('tappa.admin_actor', $1, true)`, actor.String()); err != nil {
			return err
		}
		if err := fn(app); err != nil {
			return err
		}
		_, err := app.Exec(ctx, `SELECT set_config('tappa.admin_actor', '', true)`)
		return err
	})
}

// asMust fails the test on a write's error.
func asMust(t *testing.T, err error, what string) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v", what, err)
	}
}

// asBranch makes w.manager a branch manager scoped to locs through the product's writes, mode first.
func (w asWorld) asBranch(t *testing.T, ctx context.Context, tx pgx.Tx, locs ...uuid.UUID) {
	t.Helper()
	asMust(t, asSetMode(t, ctx, tx, w.tenant, w.owner, w.manager, ScopeModeLocations), "set the mode")
	for _, l := range locs {
		asMust(t, asInsert(t, ctx, tx, w.tenant, w.owner, w.manager, l), "add a location")
	}
}

// ------------------------------------------------------------- the schema --

// TestAdminScope00122_TheSchemaAndTheReach: admin_user_scopes is born with CLAUDE.md §6's five (tenant_id
// NOT NULL, ENABLE + FORCE, a USING + WITH CHECK policy on the NULLIF expression, an index led by
// tenant_id, tappa_app's grant) and the location key is ON DELETE RESTRICT; tappa_app reads every column,
// inserts four (never id, scope_gen or created_at -- has_column_privilege), deletes, never updates or
// truncates; on admin_users it reads the two new columns, updates the mode alone and inserts neither, and
// still reads no unlinked_at (R16). No other role -- the identity definer and the resolver included --
// reaches the table or the two new columns (ADR 0031's matrices do not widen).
func TestAdminScope00122_TheSchemaAndTheReach(t *testing.T) {
	ctx, tx := opTx(t)
	var enabled, forced bool
	if err := tx.QueryRow(ctx, `SELECT relrowsecurity, relforcerowsecurity FROM pg_class WHERE oid = 'public.admin_user_scopes'::regclass`).Scan(&enabled, &forced); err != nil {
		t.Fatal(err)
	}
	if !enabled || !forced {
		t.Errorf("admin_user_scopes: ENABLE=%v FORCE=%v, want both", enabled, forced)
	}
	var using, check string
	if err := tx.QueryRow(ctx, `SELECT pg_get_expr(polqual, polrelid), pg_get_expr(polwithcheck, polrelid) FROM pg_policy
	                             WHERE polrelid = 'public.admin_user_scopes'::regclass`).Scan(&using, &check); err != nil {
		t.Fatalf("the one policy: %v", err)
	}
	for _, e := range []string{using, check} {
		if !strings.Contains(e, "NULLIF(current_setting('app.tenant_id'::text, true), ''::text)") || !strings.HasPrefix(e, "(tenant_id = ") {
			t.Errorf("the policy reads %q, want tenant_id against the NULLIF context (ADR 0002)", e)
		}
	}
	if opInt(t, ctx, tx, `SELECT count(*) FROM pg_attribute WHERE attrelid = 'public.admin_user_scopes'::regclass AND attname = 'tenant_id' AND attnotnull`) != 1 {
		t.Error("tenant_id is not NOT NULL")
	}
	if opInt(t, ctx, tx, `SELECT count(*) FROM pg_index i JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = i.indkey[0]
	                       WHERE i.indrelid = 'public.admin_user_scopes'::regclass AND a.attname = 'tenant_id'`) < 1 {
		t.Error("no index leads with tenant_id")
	}
	var delType string
	if err := tx.QueryRow(ctx, `SELECT confdeltype::text FROM pg_constraint WHERE conname = 'admin_user_scopes_location_fk'`).Scan(&delType); err != nil || delType != "r" {
		t.Errorf("the location key's ON DELETE is %q (%v), want RESTRICT ('r')", delType, err)
	}

	for _, c := range []struct{ role, table, priv, want string }{
		{"tappa_app", "admin_user_scopes", "SELECT", "id,tenant_id,admin_user_id,location_id,scope_gen,created_by,created_at"},
		{"tappa_app", "admin_user_scopes", "INSERT", "tenant_id,admin_user_id,location_id,created_by"},
		{"tappa_app", "admin_user_scopes", "UPDATE", ""},
		{"tappa_app", "admin_users", "SELECT", aiAppSelect + ",scope_mode,scope_gen"},
		{"tappa_app", "admin_users", "INSERT", "id,tenant_id,full_name,email,password_hash,role,status"},
		{"tappa_app", "admin_users", "UPDATE", "full_name,password_hash,role,status,last_login_at,scope_mode"},
	} {
		if got := opColumns(t, ctx, tx, c.role, c.table, c.priv); got != c.want {
			t.Errorf("%s %s on %s = %q, want %q", c.role, c.priv, c.table, got, c.want)
		}
	}
	for _, c := range []struct {
		sql  string
		want int64
	}{
		{`SELECT has_table_privilege('tappa_app', 'public.admin_user_scopes', 'DELETE')::int`, 1},
		{`SELECT has_table_privilege('tappa_app', 'public.admin_user_scopes', 'TRUNCATE')::int`, 0},
		{`SELECT has_column_privilege('tappa_app', 'public.admin_user_scopes', 'created_at', 'INSERT')::int`, 0},
		{`SELECT has_column_privilege('tappa_app', 'public.admin_user_scopes', 'scope_gen', 'INSERT')::int`, 0},
		{`SELECT has_column_privilege('tappa_app', 'public.admin_users', 'unlinked_at', 'SELECT')::int`, 0},
		{`SELECT has_function_privilege('tappa_app', 'public.admin_users_scope_mode_follows_role()', 'EXECUTE')::int`, 0},
		{`SELECT has_function_privilege('tappa_app', 'public.admin_user_scopes_take_the_generation()', 'EXECUTE')::int`, 0},
	} {
		if got := opInt(t, ctx, tx, c.sql); got != c.want {
			t.Errorf("%s = %d, want %d", c.sql, got, c.want)
		}
	}
	for _, role := range []string{"public", "tappa_identitydefiner", "tappa_resolver", "tappa_opdefiner", "tappa_operator", "tappa_holdingdefiner", "tappa_feedwriter"} {
		if n := opInt(t, ctx, tx, `SELECT (has_any_column_privilege($1, 'public.admin_user_scopes', 'SELECT')
		                                  OR has_any_column_privilege($1, 'public.admin_user_scopes', 'INSERT')
		                                  OR has_any_column_privilege($1, 'public.admin_user_scopes', 'UPDATE')
		                                  OR has_table_privilege($1, 'public.admin_user_scopes', 'DELETE')
		                                  OR has_column_privilege($1, 'public.admin_users', 'scope_mode', 'SELECT')
		                                  OR has_column_privilege($1, 'public.admin_users', 'scope_mode', 'UPDATE')
		                                  OR has_column_privilege($1, 'public.admin_users', 'scope_gen', 'SELECT')
		                                  OR has_column_privilege($1, 'public.admin_users', 'scope_gen', 'UPDATE'))::int`, role); n != 0 {
			t.Errorf("%s reaches the scope table or a new admin_users column", role)
		}
	}
}

// TestRLS_AdminUserScopes_TenantIsolation is the isolation test (CLAUDE.md §8), unfiltered: A's
// connection sees A's scope row and not B's; a delete of B's row from A's context changes nothing; an
// insert naming B's tenant is refused -- by the generation trigger (B's manager is invisible under RLS)
// and, with that trigger off, by the policy's WITH CHECK itself.
func TestRLS_AdminUserScopes_TenantIsolation(t *testing.T) {
	ctx, tx := opTx(t)
	a, b := asNewWorld(t, ctx, tx), asNewWorld(t, ctx, tx)
	a.asBranch(t, ctx, tx, a.locA)
	if err := asSetMode(t, ctx, tx, b.tenant, b.owner, b.manager, ScopeModeLocations); err != nil {
		t.Fatal(err)
	}
	asMust(t, asInsert(t, ctx, tx, b.tenant, b.owner, b.manager, b.locA), "B's row")

	var seen int64
	if err := aiApp(t, ctx, tx, a.tenant, func(app pgx.Tx) error {
		return app.QueryRow(ctx, `SELECT count(*) FROM admin_user_scopes`).Scan(&seen)
	}); err != nil {
		t.Fatal(err)
	}
	if seen != 1 {
		t.Errorf("A's connection sees %d scope rows with no filter, want 1 (its own -- the positive control)", seen)
	}
	if err := aiApp(t, ctx, tx, uuid.Nil, func(app pgx.Tx) error {
		return app.QueryRow(ctx, `SELECT count(*) FROM admin_user_scopes`).Scan(&seen)
	}); err != nil {
		t.Fatal(err)
	}
	if seen != 0 {
		t.Errorf("a connection with no tenant context sees %d scope rows, want 0", seen)
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM admin_user_scopes WHERE tenant_id = ANY ($1)`, []uuid.UUID{a.tenant, b.tenant}); n != 2 {
		t.Fatalf("PREMISE: the owner sees %d rows, want 2", n)
	}
	if err := aiApp(t, ctx, tx, a.tenant, func(app pgx.Tx) error {
		n, err := aiRows(ctx, app, `DELETE FROM admin_user_scopes WHERE admin_user_id = $1`, b.manager)
		if err == nil && n != 0 {
			t.Errorf("A's context deleted %d of B's rows", n)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	insertB := `INSERT INTO admin_user_scopes (tenant_id, admin_user_id, location_id, created_by) VALUES ($1, $2, $3, $4)`
	opWant(t, aiApp(t, ctx, tx, a.tenant, func(app pgx.Tx) error {
		_, err := app.Exec(ctx, insertB, b.tenant, b.manager, b.locB, b.owner)
		return err
	}), sqlstateForeignKeyViolation, "A's context inserting B's row (the trigger)")
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		aiExec(t, ctx, sp, `ALTER TABLE admin_user_scopes DISABLE TRIGGER admin_user_scopes_take_the_generation`)
		opWant(t, aiApp(t, ctx, sp, a.tenant, func(app pgx.Tx) error {
			_, err := app.Exec(ctx, insertB, b.tenant, b.manager, b.locB, b.owner)
			return err
		}), sqlstateInsufficientPrivi, "A's context inserting B's row (the policy's WITH CHECK)")
		// POSITIVE CONTROL: A's own row passes the policy and stops only at the NOT NULL generation the
		// trigger alone fills (PostgreSQL checks WITH CHECK before NOT NULL) -- so the 42501 above is the
		// policy's, and a scope row cannot be born without the trigger.
		opWant(t, aiApp(t, ctx, sp, a.tenant, func(app pgx.Tx) error {
			_, err := app.Exec(ctx, insertB, a.tenant, a.manager, a.locB, a.owner)
			return err
		}), sqlstateNotNullViolation, "A inserting its own row with the trigger aside")
	})
}

// TestAdminScope00122_EveryRowBeforeTheMigrationIsAll: rows born before 00122 -- an owner, a manager, a
// refused manager -- read 'all' and generation 0 after it (the Down, the rows, the Up, in the test's
// transaction): today's behaviour, head office.
func TestAdminScope00122_EveryRowBeforeTheMigrationIsAll(t *testing.T) {
	ctx, tx := opTx(t)
	up, down := opMigrationSections(t, asFile)
	lockForDowns(t, ctx, tx, asDownTables)
	asWithoutTheArms(t, ctx, tx)
	aiExec(t, ctx, tx, adminScopeSetAsideSQL)
	opRunSection(t, ctx, tx, down, "00122 Down")
	tenant := aiTenant(t, ctx, tx)
	owner := aiAdmin(t, ctx, tx, tenant, aiEmail())
	manager, refused := asManagerBefore00122(t, ctx, tx, tenant), asManagerBefore00122(t, ctx, tx, tenant)
	aiExec(t, ctx, tx, `UPDATE admin_users SET unlinked_at = now() WHERE id = $1`, refused)
	opRunSection(t, ctx, tx, up, "00122 Up")
	for _, id := range []uuid.UUID{owner, manager, refused} {
		if mode, gen := asMode(t, ctx, tx, id); mode != ScopeModeAll || gen != 0 {
			t.Errorf("a row born before 00122 reads %s / generation %d, want all / 0", mode, gen)
		}
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM admin_users WHERE scope_mode <> 'all'`); n != 0 {
		t.Errorf("%d memberships are not 'all' right after the migration", n)
	}
}

// ------------------------------------------------------------- the trigger --

// TestAdminScope_AnOwnerIsNeverScoped: a new owner row naming 'locations' is born 'all' (the trigger's
// INSERT arm -- the shape M17-04's DEFAULT will make the norm), and its INSERT removes no scope row of
// the business; an owner's mode written 'locations' stays 'all'; a promoted branch manager is 'all';
// a demoted owner keeps 'all' and its generation. With the trigger off, the CHECK refuses an owner in
// 'locations' (23514, admin_users_owner_scope_is_all) on UPDATE and INSERT alike.
func TestAdminScope_AnOwnerIsNeverScoped(t *testing.T) {
	ctx, tx := opTx(t)
	w := asNewWorld(t, ctx, tx)
	w.asBranch(t, ctx, tx, w.locA)
	before := opInt(t, ctx, tx, `SELECT count(*) FROM admin_user_scopes WHERE tenant_id = $1`, w.tenant)

	born := uuid.New()
	aiExec(t, ctx, tx, `INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role, scope_mode)
	                    VALUES ($1, $2, 'M17-03 Owner', $3, $4, 'owner', 'locations')`, born, w.tenant, aiEmail(), opFakeDigest("a"))
	if mode, _ := asMode(t, ctx, tx, born); mode != ScopeModeAll {
		t.Errorf("an owner born naming 'locations' reads %s, want all", mode)
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM admin_user_scopes WHERE tenant_id = $1`, w.tenant); n != before || n != 1 {
		t.Errorf("an owner's INSERT changed the business's scope rows: %d -> %d", before, n)
	}
	aiExec(t, ctx, tx, `UPDATE admin_users SET scope_mode = 'locations' WHERE id = $1`, w.owner)
	if mode, _ := asMode(t, ctx, tx, w.owner); mode != ScopeModeAll {
		t.Errorf("an owner written 'locations' reads %s, want all", mode)
	}

	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		// A promotion: 00126's arm wants an owner other than the row as the actor (M17-05) -- the owner.
		asMark(t, ctx, sp, w.tenant, w.owner)
		aiExec(t, ctx, sp, `UPDATE admin_users SET role = 'owner' WHERE id = $1`, w.manager)
		asUnmark(t, ctx, sp)
		if mode, _ := asMode(t, ctx, sp, w.manager); mode != ScopeModeAll {
			t.Errorf("a promoted branch manager reads %s, want all", mode)
		}
	})
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		_, genBefore := asMode(t, ctx, sp, born)
		aiExec(t, ctx, sp, `UPDATE admin_users SET role = 'manager' WHERE id = $1`, born)
		if mode, gen := asMode(t, ctx, sp, born); mode != ScopeModeAll || gen != genBefore {
			t.Errorf("a demoted owner reads %s / %d, want all / %d (Make manager does not change the mode)", mode, gen, genBefore)
		}
	})

	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		aiExec(t, ctx, sp, `ALTER TABLE admin_users DISABLE TRIGGER admin_users_scope_mode_follows_role`)
		opWantConstraint(t, opTry(t, ctx, sp, `UPDATE admin_users SET scope_mode = 'locations' WHERE id = $1`, w.owner),
			"admin_users_owner_scope_is_all", "an owner's mode written 'locations' with the trigger off")
		opWantConstraint(t, opTry(t, ctx, sp, `INSERT INTO admin_users (tenant_id, full_name, email, password_hash, role, scope_mode)
		                                         VALUES ($1, 'x', $2, $3, 'owner', 'locations')`, w.tenant, aiEmail(), opFakeDigest("a")),
			"admin_users_owner_scope_is_all", "an owner born 'locations' with the trigger off")
		opWantConstraint(t, opTry(t, ctx, sp, `UPDATE admin_users SET scope_mode = 'everything' WHERE id = $1`, w.manager),
			"admin_users_scope_mode_known", "a mode outside the pair")
	})
}

// asInviteWorld is the invitation's world (identity_accept_invite, 00085): a person with a live
// session in business F, and in business H an invitation of the person's address as a manager and the
// address's REFUSED manager row (unlinked_at stamped, no identity).
type asInviteWorld struct {
	h, ownerH, refused, locH uuid.UUID
	session, invite          string
}

func asNewInviteWorld(t *testing.T, ctx context.Context, sp pgx.Tx) asInviteWorld {
	t.Helper()
	f := aiTenant(t, ctx, sp)
	w := asInviteWorld{h: aiTenant(t, ctx, sp)}
	email := aiEmail()
	ident := aiIdentity(t, ctx, sp, email)
	pf := aiAdmin(t, ctx, sp, f, email)
	aiExec(t, ctx, sp, `UPDATE admin_users SET identity_id = $2, linked_via = 'backfill', linked_at = now(),
	                           password_hash = (SELECT password_hash FROM admin_identities WHERE id = $2) WHERE id = $1`, pf, ident)
	w.session = idSession(t, ctx, sp, f, pf, nil)
	w.ownerH = aiAdmin(t, ctx, sp, w.h, aiEmail())
	w.refused = aiAdmin(t, ctx, sp, w.h, email)
	aiExec(t, ctx, sp, `UPDATE admin_users SET role = 'manager' WHERE id = $1`, w.refused)
	w.locH = asLocation(t, ctx, sp, w.h)
	w.invite = opRandHex(t)
	aiExec(t, ctx, sp, `INSERT INTO admin_invites (tenant_id, email, full_name, role, token_hash, invited_by, expires_at)
	                    VALUES ($1, $2, 'M17-03 Invitee', 'manager', $3, $4, now() + interval '1 day')`, w.h, email, w.invite, w.ownerH)
	return w
}

// TestAdminScope_AnInvitationTakesARefusedManagerBackWithAnEmptyScope: identity_accept_invite revives
// the address's refused manager row in place, and the row comes back 'locations' with a NEW generation
// and an empty scope -- whether it was head office when refused (every row before 00122) or a branch
// manager with a scope (its old row is still in the table and is not counted). MUTATIONS (measured):
// the trigger without its revival arm -> the head-office case stays 'all', the branch case reads its old
// location; the reader without its generation predicate -> the branch case reads its old location.
func TestAdminScope_AnInvitationTakesARefusedManagerBackWithAnEmptyScope(t *testing.T) {
	ctx, tx := opTx(t)
	for _, c := range []struct {
		name   string
		branch bool
	}{
		{"refused as head office (the shape of every row before 00122)", false},
		{"refused as a branch manager with a scope", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
				w := asNewInviteWorld(t, ctx, sp)
				if c.branch {
					aiExec(t, ctx, sp, `UPDATE admin_users SET scope_mode = 'locations' WHERE id = $1`, w.refused)
					// A scope row: 00126's arm wants its writer as the actor, an owner (M17-05).
					asMark(t, ctx, sp, w.h, w.ownerH)
					aiExec(t, ctx, sp, `INSERT INTO admin_user_scopes (tenant_id, admin_user_id, location_id, created_by) VALUES ($1, $2, $3, $4)`,
						w.h, w.refused, w.locH, w.ownerH)
					asUnmark(t, ctx, sp)
					if got := asRead(t, ctx, sp, w.h, w.refused); !slices.Equal(got.Locations, []uuid.UUID{w.locH}) {
						t.Fatalf("PREMISE: the branch manager's scope reads %v", got.Locations)
					}
				}
				aiExec(t, ctx, sp, `UPDATE admin_users SET unlinked_at = now() WHERE id = $1`, w.refused)
				_, genBefore := asMode(t, ctx, sp, w.refused)
				rows, err := ipApp(t, ctx, sp, `SELECT * FROM identity_accept_invite($1, $2)`, w.invite, w.session)
				if err != nil || len(rows) != 1 {
					t.Fatalf("identity_accept_invite = %v, %v; want the refused row taken back", rows, err)
				}
				if opInt(t, ctx, sp, `SELECT count(*) FROM admin_users WHERE id = $1 AND unlinked_at IS NULL AND identity_id IS NOT NULL`, w.refused) != 1 {
					t.Fatal("PREMISE: the invitation did not take the refused row back")
				}
				mode, gen := asMode(t, ctx, sp, w.refused)
				if mode != ScopeModeLocations || gen != genBefore+1 {
					t.Errorf("the revived manager reads %s / generation %d, want locations / %d", mode, gen, genBefore+1)
				}
				got := asRead(t, ctx, sp, w.h, w.refused)
				if got.ScopeMode != ScopeModeLocations || len(got.Locations) != 0 {
					t.Errorf("the revived manager's scope reads %s %v, want locations and nothing", got.ScopeMode, got.Locations)
				}
				if c.branch && opInt(t, ctx, sp, `SELECT count(*) FROM admin_user_scopes WHERE admin_user_id = $1`, w.refused) != 1 {
					t.Error("PREMISE: the old scope row is gone; the test no longer shows that it is not counted")
				}
			})
		})
	}
}

// TestAdminScope_UnlinkAndRelinkBringAManagerBackWithAnEmptyScope: identity_unlink_backfilled RESOLVES a
// membership (unlinked_at = now()) and leaves its mode and generation as they were; identity_relink_refused
// then revives it in place, and it comes back 'locations' with a new generation and an empty scope --
// a branch manager (its old row not counted) and a linked HEAD-OFFICE manager alike (the card's named
// cost: the revival does not look at the earlier mode; an owner makes it 'all' again).
func TestAdminScope_UnlinkAndRelinkBringAManagerBackWithAnEmptyScope(t *testing.T) {
	ctx, tx := opTx(t)
	for _, c := range []struct {
		name   string
		branch bool
	}{
		{"a branch manager with a scope", true},
		{"a head-office manager", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
				w := ipNewUnlinkWorld(t, ctx, sp)
				x, row := w.member(t, ctx, sp, "password", "2 days")
				aiExec(t, ctx, sp, `UPDATE admin_users SET role = 'manager' WHERE id = $1`, row)
				ownerX := aiAdmin(t, ctx, sp, x, aiEmail())
				loc := asLocation(t, ctx, sp, x)
				if c.branch {
					asMust(t, asSetMode(t, ctx, sp, x, ownerX, row, ScopeModeLocations), "set the mode")
					asMust(t, asInsert(t, ctx, sp, x, ownerX, row, loc), "add the venue")
				}
				modeBefore, genBefore := asMode(t, ctx, sp, row)
				ipOpenWindow(t, ctx, sp, w.v.id, "reset")
				if n := ipUnlink(t, ctx, sp, w.sH, x); n != 1 {
					t.Fatalf("PREMISE: unlink = %d rows", n)
				}
				if mode, gen := asMode(t, ctx, sp, row); mode != modeBefore || gen != genBefore {
					t.Errorf("the unlink moved the mode %s/%d -> %s/%d; it resolves, it does not revive", modeBefore, genBefore, mode, gen)
				}
				if n := ipRows(t, ctx, sp, `SELECT * FROM identity_relink_refused($1, $2)`, w.sH, x); n != 1 {
					t.Fatalf("PREMISE: relink = %d rows", n)
				}
				if mode, gen := asMode(t, ctx, sp, row); mode != ScopeModeLocations || gen != genBefore+1 {
					t.Errorf("the relinked manager reads %s / %d, want locations / %d", mode, gen, genBefore+1)
				}
				if got := asRead(t, ctx, sp, x, row); got.ScopeMode != ScopeModeLocations || len(got.Locations) != 0 {
					t.Errorf("the relinked manager's scope reads %s %v, want locations and nothing", got.ScopeMode, got.Locations)
				}
			})
		})
	}
}

// TestAdminScope_AnOwnersUnlinkLeavesItUnlinkedNotDisabled: under the new CHECK an owner's unlink
// (identity_unlink_backfilled) leaves the row unlinked -- unlinked_at stamped, status unchanged, 'all' --
// and never reaches 00102's check_violation branch (which would have disabled it).
func TestAdminScope_AnOwnersUnlinkLeavesItUnlinkedNotDisabled(t *testing.T) {
	ctx, tx := opTx(t)
	w := ipNewUnlinkWorld(t, ctx, tx)
	x, row := w.member(t, ctx, tx, "backfill", "2 days")
	ipOpenWindow(t, ctx, tx, w.v.id, "first_verify")
	if opInt(t, ctx, tx, `SELECT count(*) FROM admin_users WHERE id = $1 AND role = 'owner' AND status = 'active'`, row) != 1 {
		t.Fatal("PREMISE: the row is not an active owner")
	}
	if n := ipUnlink(t, ctx, tx, w.sH, x); n != 1 {
		t.Fatalf("the owner's unlink = %d rows, want 1", n)
	}
	if opInt(t, ctx, tx, `SELECT count(*) FROM admin_users WHERE id = $1 AND unlinked_at IS NOT NULL AND identity_id IS NULL
	                       AND status = 'active' AND scope_mode = 'all'`, row) != 1 {
		t.Error("the owner's unlink did not leave the row unlinked, active and 'all' (00102's disable branch?)")
	}
}

// TestAdminScope_AllToLocationsStartsANewGeneration: 'all' -> 'locations' moves the generation, so a
// manager re-branched after a head-office period does not get its earlier scope back; the same venue can
// be given again (the key counts the generation). ORDER, in one transaction: a row written while the
// manager is 'all' is a past generation once the mode moves -- not counted -- and the product's insert
// refuses it outright; mode first, then the row, counts. MUTATIONS (measured): the trigger without its
// 'all' -> 'locations' arm, or the reader without its generation predicate -> the old venue comes back.
func TestAdminScope_AllToLocationsStartsANewGeneration(t *testing.T) {
	ctx, tx := opTx(t)
	w := asNewWorld(t, ctx, tx)
	w.asBranch(t, ctx, tx, w.locA)
	if got := asRead(t, ctx, tx, w.tenant, w.manager); !slices.Equal(got.Locations, []uuid.UUID{w.locA}) {
		t.Fatalf("PREMISE: the branch manager's scope reads %v", got.Locations)
	}
	_, gen1 := asMode(t, ctx, tx, w.manager)
	asMust(t, asSetMode(t, ctx, tx, w.tenant, w.owner, w.manager, ScopeModeAll), "head office")
	if got := asRead(t, ctx, tx, w.tenant, w.manager); got.ScopeMode != ScopeModeAll || len(got.Locations) != 0 {
		t.Errorf("head office reads %s %v, want all and no list", got.ScopeMode, got.Locations)
	}
	if _, gen := asMode(t, ctx, tx, w.manager); gen != gen1 {
		t.Errorf("'locations' -> 'all' moved the generation %d -> %d", gen1, gen)
	}
	asMust(t, asSetMode(t, ctx, tx, w.tenant, w.owner, w.manager, ScopeModeLocations), "a branch again")
	if _, gen := asMode(t, ctx, tx, w.manager); gen != gen1+1 {
		t.Errorf("'all' -> 'locations' left the generation at %d, want %d", gen, gen1+1)
	}
	if got := asRead(t, ctx, tx, w.tenant, w.manager); got.ScopeMode != ScopeModeLocations || len(got.Locations) != 0 {
		t.Errorf("the re-branched manager reads %s %v, want locations and nothing (its earlier venue must not come back)", got.ScopeMode, got.Locations)
	}
	asMust(t, asInsert(t, ctx, tx, w.tenant, w.owner, w.manager, w.locA), "the same venue again")
	if got := asRead(t, ctx, tx, w.tenant, w.manager); !slices.Equal(got.Locations, []uuid.UUID{w.locA}) {
		t.Errorf("the venue given again reads %v, want it", got.Locations)
	}

	t.Run("the wrong order: a row before the mode", func(t *testing.T) {
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
			m := asManager(t, ctx, sp, w.tenant)
			if err := asInsert(t, ctx, sp, w.tenant, w.owner, m, w.locA); !errors.Is(err, pgx.ErrNoRows) {
				t.Errorf("the product's insert while the manager is 'all' = %v, want no row", err)
			}
			if err := asAppAs(t, ctx, sp, w.tenant, w.owner, func(app pgx.Tx) error {
				_, err := app.Exec(ctx, `INSERT INTO admin_user_scopes (tenant_id, admin_user_id, location_id, created_by) VALUES ($1, $2, $3, $4)`,
					w.tenant, m, w.locB, w.owner)
				return err
			}); err != nil {
				t.Fatalf("a raw insert while 'all': %v", err)
			}
			asMust(t, asSetMode(t, ctx, sp, w.tenant, w.owner, m, ScopeModeLocations), "the mode after the row")
			if got := asRead(t, ctx, sp, w.tenant, m); len(got.Locations) != 0 {
				t.Errorf("a row written before the mode reads %v, want it not counted", got.Locations)
			}
		})
	})
	t.Run("the right order: the mode, then the row", func(t *testing.T) {
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
			m := asManager(t, ctx, sp, w.tenant)
			asMust(t, asSetMode(t, ctx, sp, w.tenant, w.owner, m, ScopeModeLocations), "the mode first")
			asMust(t, asInsert(t, ctx, sp, w.tenant, w.owner, m, w.locB), "then the row")
			if got := asRead(t, ctx, sp, w.tenant, m); !slices.Equal(got.Locations, []uuid.UUID{w.locB}) {
				t.Errorf("mode first, row after reads %v, want the row", got.Locations)
			}
		})
	})
}

// TestAdminScope_DeletingTheLastRowGrantsNothing: a branch manager whose last scope row is removed
// stays 'locations' and reads an EMPTY scope -- and the matrix refuses it every scoped act at the venue
// it lost. Removing a row narrows; it never widens.
func TestAdminScope_DeletingTheLastRowGrantsNothing(t *testing.T) {
	ctx, tx := opTx(t)
	w := asNewWorld(t, ctx, tx)
	w.asBranch(t, ctx, tx, w.locA)
	n, err := asDelete(t, ctx, tx, w.tenant, w.owner, w.manager)
	if err != nil || n != 1 {
		t.Fatalf("remove the last row = %d, %v; want 1", n, err)
	}
	got := asRead(t, ctx, tx, w.tenant, w.manager)
	if got.ScopeMode != ScopeModeLocations || len(got.Locations) != 0 {
		t.Fatalf("after the last row the scope reads %s %v, want locations and nothing", got.ScopeMode, got.Locations)
	}
	actor := permission.Actor{Role: permission.RoleManager, Scope: permission.Scope{Mode: permission.Mode(got.ScopeMode), Locations: got.Locations}}
	for _, act := range []permission.Act{permission.ActEmployeeRead, permission.ActShiftRead, permission.ActWorkHours, permission.ActManualPunchAdd} {
		if d := permission.Decide(actor, act, permission.Target{Locations: []uuid.UUID{w.locA}}); d.Allow {
			t.Errorf("a branch manager with no scope row may %s at the venue it lost", act)
		}
	}
}

// TestAdminScope_AVenueInAScopeIsNotDeleted: a venue a scope names cannot be deleted -- 23503 on
// admin_user_scopes_location_fk -- and the manager stays as it was. (internal/domain/tenant answers it
// with ErrVenueInManagerScope; internal/handler with a sentence.)
func TestAdminScope_AVenueInAScopeIsNotDeleted(t *testing.T) {
	ctx, tx := opTx(t)
	w := asNewWorld(t, ctx, tx)
	w.asBranch(t, ctx, tx, w.locA)
	err := aiApp(t, ctx, tx, w.tenant, func(app pgx.Tx) error {
		_, err := app.Exec(ctx, `DELETE FROM locations WHERE id = $1`, w.locA)
		return err
	})
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != sqlstateForeignKeyViolation || pg.ConstraintName != "admin_user_scopes_location_fk" {
		t.Fatalf("deleting a venue in a scope = %v, want 23503 on admin_user_scopes_location_fk", err)
	}
	if got := asRead(t, ctx, tx, w.tenant, w.manager); !slices.Equal(got.Locations, []uuid.UUID{w.locA}) {
		t.Errorf("after the refused delete the scope reads %v", got.Locations)
	}
	if err := aiApp(t, ctx, tx, w.tenant, func(app pgx.Tx) error {
		_, err := app.Exec(ctx, `DELETE FROM locations WHERE id = $1`, w.locB)
		return err
	}); err != nil {
		t.Errorf("CONTROL: deleting a venue no scope names: %v", err)
	}
}

// ------------------------------------------------------- the owners' predicate --

// TestAdminScope_TheWritesTakeTheirAuthorityFromTheResolver: each of the three writes, as tappa_app,
// changes nothing (no row) for an actor that is a manager, a disabled owner, an owner the person REFUSED
// (role owner, status active, unlinked_at stamped -- tappa_app sees an active owner), the target itself,
// or a target that is an owner; the business's real owner on its manager is the positive control.
// MUTATION (measured): the predicate reading `role = 'owner' AND status = 'active'` instead of
// resolve_admin_owners_by_tenant -> the refused owner's writes go through, red.
func TestAdminScope_TheWritesTakeTheirAuthorityFromTheResolver(t *testing.T) {
	ctx, tx := opTx(t)
	w := asNewWorld(t, ctx, tx)
	disabled, refusedOwner, other := aiAdmin(t, ctx, tx, w.tenant, aiEmail()), aiAdmin(t, ctx, tx, w.tenant, aiEmail()), aiAdmin(t, ctx, tx, w.tenant, aiEmail())
	aiExec(t, ctx, tx, `UPDATE admin_users SET status = 'disabled' WHERE id = $1`, disabled)
	aiExec(t, ctx, tx, `UPDATE admin_users SET unlinked_at = now() WHERE id = $1`, refusedOwner)
	peer := asManager(t, ctx, tx, w.tenant)

	type write struct {
		name string
		prep func(sp pgx.Tx) // the target's state the write needs
		do   func(sp pgx.Tx, actor, target uuid.UUID) error
	}
	writes := []write{
		{"the mode", func(pgx.Tx) {}, func(sp pgx.Tx, actor, target uuid.UUID) error {
			return asSetMode(t, ctx, sp, w.tenant, actor, target, ScopeModeLocations)
		}},
		{"a scope row", func(sp pgx.Tx) {
			aiExec(t, ctx, sp, `UPDATE admin_users SET scope_mode = 'locations' WHERE id = ANY ($1)`, []uuid.UUID{w.manager, w.owner, other})
		}, func(sp pgx.Tx, actor, target uuid.UUID) error {
			return asInsert(t, ctx, sp, w.tenant, actor, target, w.locA)
		}},
		{"the rows' removal", func(pgx.Tx) {}, func(sp pgx.Tx, actor, target uuid.UUID) error {
			_, err := asDelete(t, ctx, sp, w.tenant, actor, target)
			return err
		}},
	}
	for _, wr := range writes {
		for _, c := range []struct {
			name          string
			actor, target uuid.UUID
			allowed       bool
		}{
			{"a manager as the actor", peer, w.manager, false},
			{"a disabled owner as the actor", disabled, w.manager, false},
			{"a refused owner as the actor", refusedOwner, w.manager, false},
			{"the actor itself as the target", w.owner, w.owner, false},
			{"another owner as the target", w.owner, other, false},
			{"control: the owner on its manager", w.owner, w.manager, true},
		} {
			t.Run(wr.name+"/"+c.name, func(t *testing.T) {
				aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
					wr.prep(sp)
					before := opInt(t, ctx, sp, `SELECT count(*) FROM admin_user_scopes WHERE tenant_id = $1`, w.tenant)
					modeBefore, _ := asMode(t, ctx, sp, c.target)
					err := wr.do(sp, c.actor, c.target)
					if c.allowed {
						if err != nil {
							t.Fatalf("the owner's write on its manager = %v, want it done", err)
						}
						return
					}
					if !errors.Is(err, pgx.ErrNoRows) {
						t.Fatalf("%s = %v, want no row", c.name, err)
					}
					if n := opInt(t, ctx, sp, `SELECT count(*) FROM admin_user_scopes WHERE tenant_id = $1`, w.tenant); n != before {
						t.Errorf("a refused write changed the scope rows %d -> %d", before, n)
					}
					if mode, _ := asMode(t, ctx, sp, c.target); mode != modeBefore {
						t.Errorf("a refused write changed the target's mode %s -> %s", modeBefore, mode)
					}
				})
			})
		}
	}
	// A venue of another business is not this business's (the composite key and the JOIN).
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		elsewhere := asLocation(t, ctx, sp, aiTenant(t, ctx, sp))
		asMust(t, asSetMode(t, ctx, sp, w.tenant, w.owner, w.manager, ScopeModeLocations), "set the mode")
		if err := asInsert(t, ctx, sp, w.tenant, w.owner, w.manager, elsewhere); !errors.Is(err, pgx.ErrNoRows) {
			t.Errorf("another business's venue in the scope = %v, want no row", err)
		}
	})
}

// TestAdminScope_TheTriggerFunctionsAreTheOwnersAlone: tappa_app can neither call 00122's two trigger
// functions nor bind them to a temporary table of its own (42501, the privilege -- T138's shape); with
// EXECUTE granted in a savepoint the same bind passes (CONTROL). They still fire for it -- a trigger's
// EXECUTE is checked when it is created, not when it fires: every write above runs as tappa_app, and
// the identity tests run them as tappa_identitydefiner.
func TestAdminScope_TheTriggerFunctionsAreTheOwnersAlone(t *testing.T) {
	ctx, tx := opTx(t)
	for _, fn := range []string{"public.admin_users_scope_mode_follows_role()", "public.admin_user_scopes_take_the_generation()"} {
		bind := `CREATE TEMP TABLE zz_m1703 (x int);
		         CREATE TRIGGER zz_m1703 BEFORE INSERT ON pg_temp.zz_m1703 FOR EACH ROW EXECUTE FUNCTION ` + fn
		opWant(t, opExecAs(t, ctx, tx, "tappa_app", `SELECT `+fn), sqlstateInsufficientPrivi, "tappa_app calls "+fn)
		opWant(t, opExecAs(t, ctx, tx, "tappa_app", bind), sqlstateInsufficientPrivi, "tappa_app binds "+fn+" to its temporary table")
		holdingSavepoint(t, tx, false, func(sp pgx.Tx) {
			if _, err := sp.Exec(ctx, `GRANT EXECUTE ON FUNCTION `+fn+` TO tappa_app`); err != nil {
				t.Fatal(err)
			}
			if err := opExecAs(t, ctx, sp, "tappa_app", bind); err != nil {
				t.Errorf("CONTROL: with EXECUTE granted, tappa_app's bind of %s: %v", fn, err)
			}
		})
	}
}

// --------------------------------------------------------- the closed list --

// asScopeWriters are the Go statements that write admin_user_scopes or admin_users.scope_mode -- the
// closed list: internal/db/adminscope.go's four constants (asWriterFile; the fourth, M17-04's, removes a venue's
// earlier-generation rows when an owner removes the venue). asScopeReaders is the one sqlc reader.
var (
	asScopeWriters = []string{"setAdminScopeModeSQL", "insertAdminScopeRowSQL", "deleteAdminScopeRowsSQL", "deleteStaleAdminScopeRowsAtSQL"}
	asScopeReaders = []string{"ReadAdminScope"}
)

// asWriterFile is the one file whose strings can be a listed writer. A const named like a writer in any
// other file -- another package may declare the same name -- is a stray statement, not the writer
// (M17-03 second audit: keyed by bare name, such a const overwrote or hid the real one).
const asWriterFile = "internal/db/adminscope.go"

// asGoStringDirs are the top-level directories asGoStrings walks: the ones that hold the binaries'
// packages. Measured 2026-12-10 with `go list -deps ./cmd/...`, plain and -tags sandbox (cmd/tappa,
// cmd/opadmin, cmd/rotatekek): every package of this module it names is under cmd/, internal/, web/
// (web, web/templates/...) or docs/ (docs/api, the embedded integration guide). Not walked: test/
// (test/fixtures and its seedkeys tool -- test helpers no binary under cmd/ imports), the dot-directories
// (nested checkouts live there), and db/, deploy/, scripts/, android/, mobile/, which hold no Go.
var asGoStringDirs = []string{"internal", "cmd", "web", "docs"}

// asScopeTableRE and asScopeModeWriteRE are the net: a statement naming the scope table, and one writing
// the mode (an UPDATE of admin_users setting it, or an INSERT into admin_users naming it).
//
// asScopeModeWordRE is the wider net (M17-03 audit): ANY string naming the bare word scope_mode. The write
// pattern needs the whole statement in one string, so a Sprintf over a column name or a builder would walk
// past it; the bare word does not. Outside the listed writers and the one reader no string names it
// (struct tags such as scope_mode_from are another word).
var (
	asScopeTableRE     = regexp.MustCompile(`(?i)\badmin_user_scopes\b`)
	asScopeModeWriteRE = regexp.MustCompile(`(?is)\bUPDATE\s+(public\.)?admin_users\b.*\bSET\b.*\bscope_mode\s*=|\bINSERT\s+INTO\s+(public\.)?admin_users\b[^;]*\bscope_mode\b`)
	asScopeModeWordRE  = regexp.MustCompile(`(?i)\bscope_mode\b`)
	asUnlinkedRE       = regexp.MustCompile(`(?i)\bunlinked_at\b`)
)

// asSqlcStatements splits db/queries text into named statements, comments dropped. sqlc refuses two
// statements of one name, so the name is a unique key.
func asSqlcStatements(src string) map[string]string {
	nameRE := regexp.MustCompile(`(?m)^-- name: (\w+)`)
	out := map[string]string{}
	idx := nameRE.FindAllStringSubmatchIndex(src, -1)
	for i, m := range idx {
		end := len(src)
		if i+1 < len(idx) {
			end = idx[i+1][0]
		}
		out[src[m[2]:m[3]]] = opStatementsOnly(src[m[1]:end])
	}
	return out
}

// asGoString is one production Go string: a string literal, or a constant concatenation of string
// literals folded whole ("UPDATE admin_users " + "SET scope_mode = $1", and "scope_" + "mode" split
// mid-word). Each is its own entry -- collected in a slice, never a map: under a file:line or a bare-name
// key a later literal overwrote an earlier one (an Exec's statement and the string argument after it on
// the same line; the parts of a one-line split; two packages' consts of one name -- M17-03 second audit).
type asGoString struct {
	at    string // file:line:col; a folded concatenation's is its last + operator, where no literal starts
	file  string // slash path from the walked root
	name  string // the const or var it initialises; "" when it initialises nothing
	value string
}

// listed reports whether s is one of the closed list's writers: a const of a listed name, in asWriterFile.
func (s asGoString) listed() bool {
	return s.file == asWriterFile && slices.Contains(asScopeWriters, s.name)
}

func (s asGoString) label() string {
	if s.name == "" {
		return s.at
	}
	return s.at + " (" + s.name + ")"
}

// asFold folds a constant concatenation of string literals and of string constants declared in the same
// file (consts; parentheses allowed) and returns the literals it is made of; ok is false for anything else
// -- a variable, a call, a non-string literal. A constant's own literal is listed where it is declared, so
// an identifier adds no part.
//
// STILL NOT FOLDED, OR FOLDED WRONG (the word net's limits, named -- each can MISS, like any non-constant
// operand): a constant declared in another file or package; a concatenation whose LEFT operand is not
// constant -- `x + "scope_" + "mode"` parses as `(x + "scope_") + "mode"`, so its constant tail is never
// one expression; Sprintf, strings.Join, a builder, +=, a []byte. And an identifier is resolved by NAME,
// with no scopes: the first constant of that name asFileConsts meets wins, so a local const or var that
// shadows a same-named file const (`const h = "x"` at file level, `const h = "scope_"` in a function), or
// two function-local consts of one name, fold with the wrong value -- and once such a whole folds, a
// constant sub-concatenation inside it (`("scope_" + "mode") + h`) is not visited on its own, only the
// whole and its single literals are. A statement assembled those ways out of a column name split
// mid-word walks past the scan; the bare word in one literal does not.
func asFold(e ast.Expr, consts map[string]constant.Value) (v constant.Value, parts []*ast.BasicLit, ok bool) {
	switch x := e.(type) {
	case *ast.BasicLit:
		if x.Kind != token.STRING {
			return nil, nil, false
		}
		v := constant.MakeFromLiteral(x.Value, token.STRING, 0)
		return v, []*ast.BasicLit{x}, v.Kind() == constant.String
	case *ast.Ident:
		v, ok := consts[x.Name]
		return v, nil, ok
	case *ast.ParenExpr:
		return asFold(x.X, consts)
	case *ast.BinaryExpr:
		if x.Op != token.ADD {
			return nil, nil, false
		}
		l, lp, lok := asFold(x.X, consts)
		r, rp, rok := asFold(x.Y, consts)
		if !lok || !rok {
			return nil, nil, false
		}
		return constant.BinaryOp(l, token.ADD, r), append(lp, rp...), true
	}
	return nil, nil, false
}

// asFileConsts is the file's string constants (every const declaration, at any level, whose value folds),
// resolved to a fixed point so a constant built of later-declared ones is found too.
func asFileConsts(f *ast.File) map[string]constant.Value {
	consts := map[string]constant.Value{}
	for changed := true; changed; {
		changed = false
		ast.Inspect(f, func(n ast.Node) bool {
			gd, ok := n.(*ast.GenDecl)
			if !ok || gd.Tok != token.CONST {
				return true
			}
			for _, spec := range gd.Specs {
				vs := spec.(*ast.ValueSpec)
				for i, name := range vs.Names {
					if i >= len(vs.Values) {
						continue
					}
					if _, done := consts[name.Name]; done {
						continue
					}
					if v, _, ok := asFold(vs.Values[i], consts); ok {
						consts[name.Name] = v
						changed = true
					}
				}
			}
			return true
		})
	}
	return consts
}

// asGoStringsIn lists the strings of one Go source file (rel: its slash path from the walked root). A
// constant concatenation (asFold) is listed whole, and each of its literals again on its own -- unless the
// whole is a listed writer, which is checked whole. A concatenation with a non-constant operand is not
// folded; its constant sub-concatenations and literals are.
func asGoStringsIn(rel string, src []byte) ([]asGoString, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, rel, src, 0)
	if err != nil {
		return nil, err
	}
	consts := asFileConsts(f)
	named := map[ast.Expr]string{}
	ast.Inspect(f, func(n ast.Node) bool {
		if vs, ok := n.(*ast.ValueSpec); ok {
			for i, v := range vs.Values {
				if i < len(vs.Names) {
					named[ast.Unparen(v)] = vs.Names[i].Name
				}
			}
		}
		return true
	})
	var out []asGoString
	add := func(pos token.Pos, name, value string) asGoString {
		p := fset.Position(pos)
		s := asGoString{at: rel + ":" + strconv.Itoa(p.Line) + ":" + strconv.Itoa(p.Column), file: rel, name: name, value: value}
		out = append(out, s)
		return s
	}
	ast.Inspect(f, func(n ast.Node) bool {
		switch e := n.(type) {
		case *ast.BinaryExpr:
			v, parts, ok := asFold(e, consts)
			if !ok {
				return true
			}
			if whole := add(e.OpPos, named[e], constant.StringVal(v)); whole.listed() {
				return false
			}
			for _, lit := range parts {
				add(lit.Pos(), "", constant.StringVal(constant.MakeFromLiteral(lit.Value, token.STRING, 0)))
			}
			return false
		case *ast.BasicLit:
			if e.Kind == token.STRING {
				add(e.Pos(), named[e], constant.StringVal(constant.MakeFromLiteral(e.Value, token.STRING, 0)))
			}
		}
		return true
	})
	return out, nil
}

// asGoStrings collects the strings of every non-test .go file under root's asGoStringDirs, internal/store
// aside (generated; it carries the reader under its sqlc name). A directory root does not hold is skipped
// (the controls' temporary trees); files counts each walked directory's files, so the test can see that
// the real tree has every one.
func asGoStrings(t *testing.T, root string) (out []asGoString, files map[string]int) {
	t.Helper()
	files = map[string]int{}
	for _, dir := range asGoStringDirs {
		if _, err := os.Stat(filepath.Join(root, dir)); errors.Is(err, os.ErrNotExist) {
			continue
		}
		err := filepath.Walk(filepath.Join(root, dir), func(path string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			rel, rerr := filepath.Rel(root, path)
			if rerr != nil {
				return rerr
			}
			rel = filepath.ToSlash(rel)
			if info.IsDir() {
				if rel == "internal/store" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			src, rerr := os.ReadFile(path)
			if rerr != nil {
				return rerr
			}
			got, perr := asGoStringsIn(rel, src)
			if perr != nil {
				return perr
			}
			files[dir]++
			out = append(out, got...)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return out, files
}

// asScopeFindings is the closed list's check over the sqlc statements and the production Go strings.
func asScopeFindings(sqlc map[string]string, goStrings []asGoString) []string {
	var out []string
	for name, stmt := range sqlc {
		touches := asScopeTableRE.MatchString(stmt) || asScopeModeWriteRE.MatchString(stmt)
		switch {
		case touches && !slices.Contains(asScopeReaders, name):
			out = append(out, "db/queries "+name+": names the scope table or writes scope_mode and is not the one reader")
		case asScopeModeWordRE.MatchString(stmt) && !slices.Contains(asScopeReaders, name):
			out = append(out, "db/queries "+name+": names scope_mode and is not the one reader")
		case slices.Contains(asScopeReaders, name) && !strings.Contains(stmt, "s.scope_gen = u.scope_gen"):
			out = append(out, "db/queries "+name+": the reader does not count the current generation alone")
		}
		if touches && asUnlinkedRE.MatchString(stmt) {
			out = append(out, "db/queries "+name+": names unlinked_at")
		}
	}
	for _, name := range asScopeReaders {
		if _, ok := sqlc[name]; !ok {
			out = append(out, "db/queries "+name+": the reader is gone")
		}
	}
	present := map[string]bool{}
	for _, s := range goStrings {
		if s.listed() {
			present[s.name] = true
		}
		touches := asScopeTableRE.MatchString(s.value) || asScopeModeWriteRE.MatchString(s.value)
		if !touches && !asScopeModeWordRE.MatchString(s.value) {
			continue
		}
		if !s.listed() {
			out = append(out, "Go "+s.label()+": names the scope table or scope_mode and is not on the closed list")
			continue
		}
		if !touches {
			out = append(out, "Go "+s.label()+": a listed writer that names scope_mode but writes neither the table nor the mode")
			continue
		}
		for _, must := range []string{"resolve_admin_owners_by_tenant($1) AS o WHERE o.admin_user_id = $2", "u.id <> $2", "u.role = 'manager'", "u.tenant_id = $1"} {
			if !strings.Contains(s.value, must) {
				out = append(out, "Go "+s.label()+": does not carry "+must)
			}
		}
		if asUnlinkedRE.MatchString(s.value) {
			out = append(out, "Go "+s.label()+": names unlinked_at")
		}
	}
	for _, name := range asScopeWriters {
		if !present[name] {
			out = append(out, "Go "+asWriterFile+" "+name+": the writer is gone")
		}
	}
	sort.Strings(out)
	return out
}

// TestAdminScope_EveryStatementNamingTheScopeIsListed: every sqlc statement and every production Go
// string naming admin_user_scopes, writing admin_users.scope_mode or naming the bare word scope_mode is on
// the closed list -- the one reader (counting the current generation alone) and the three writers of
// internal/db/adminscope.go (each carrying the owners' predicate) -- and none names unlinked_at.
//
// CONTROLS: an unlisted reader, an unlisted mode write, an unlisted sqlc read of scope_mode and a listed
// writer naming unlinked_at are caught; and each of these Go shapes, parsed from a source file in a
// temporary tree laid out like the repository, is caught beside the real tree's strings (the second
// audit's measured gaps, each with the scope table as well as the column): a whole statement followed by
// another string argument on its line; a one-line split with the name in an early part; a const named
// like a listed writer, carrying its full text, in another package; a string under web/ (and docs/); the
// name split mid-word, in literals and through a string constant of the same file (one declared after its
// use, too). asFold's comment names what is still not folded.
//
// MUTATIONS (measured): the slice made a map keyed by file:line again -> the whole-statement-then-
// argument and one-line-split controls are missed, red; asFold not folding -> the mid-word controls are
// missed, red; asFold's identifier case removed -> the two through-a-constant controls are missed, red;
// listed() without the file check -> the other package's writer-named consts pass, red; "web" dropped
// from asGoStringDirs -> the web/ controls are missed, red.
func TestAdminScope_EveryStatementNamingTheScopeIsListed(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "..", "db", "queries", "*.sql"))
	if err != nil || len(files) == 0 {
		t.Fatalf("read db/queries: %v", err)
	}
	var src strings.Builder
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		src.Write(b)
		src.WriteString("\n")
	}
	sqlc := asSqlcStatements(src.String())
	goStrings, walked := asGoStrings(t, filepath.Join("..", ".."))
	for _, dir := range asGoStringDirs {
		if walked[dir] == 0 {
			t.Fatalf("PREMISE: no production Go file read under %s/ -- the scan is reading the wrong tree", dir)
		}
	}
	at := map[string]bool{}
	for _, s := range goStrings {
		if at[s.at] {
			t.Fatalf("PREMISE: two strings at %s -- one would hide the other", s.at)
		}
		at[s.at] = true
	}
	for _, f := range asScopeFindings(sqlc, goStrings) {
		t.Error(f)
	}

	// CONTROLS over the sqlc statements and the listed writers.
	withSneaky := asSqlcStatements(src.String() + "\n-- name: SneakyScopeRead :many\nSELECT location_id FROM admin_user_scopes WHERE tenant_id = @tenant_id;\n")
	if f := asScopeFindings(withSneaky, goStrings); len(f) != 1 || !strings.Contains(f[0], "SneakyScopeRead") {
		t.Errorf("CONTROL: an unlisted reader is not caught: %v", f)
	}
	withMode := asSqlcStatements(src.String() + "\n-- name: SneakyMode :exec\nUPDATE admin_users SET scope_mode = 'all' WHERE id = @id;\n")
	if f := asScopeFindings(withMode, goStrings); len(f) != 1 || !strings.Contains(f[0], "SneakyMode") {
		t.Errorf("CONTROL: an unlisted mode write is not caught: %v", f)
	}
	withRead := asSqlcStatements(src.String() + "\n-- name: SneakyModeRead :one\nSELECT scope_mode FROM admin_users WHERE id = @id;\n")
	if f := asScopeFindings(withRead, goStrings); len(f) != 1 || !strings.Contains(f[0], "SneakyModeRead") {
		t.Errorf("CONTROL: an unlisted sqlc read of scope_mode is not caught: %v", f)
	}
	writer := map[string]string{}
	leaky := slices.Clone(goStrings)
	for i, s := range leaky {
		if s.listed() {
			writer[s.name] = s.value
			if s.name == "insertAdminScopeRowSQL" {
				leaky[i].value += "\n  AND u.unlinked_at IS NULL"
			}
		}
	}
	if f := asScopeFindings(sqlc, leaky); len(f) != 1 || !strings.Contains(f[0], "unlinked_at") {
		t.Errorf("CONTROL: a listed writer naming unlinked_at is not caught: %v", f)
	}
	if len(writer) != len(asScopeWriters) {
		t.Fatalf("PREMISE: the listed writers found are %v, want %v", slices.Sorted(maps.Keys(writer)), asScopeWriters)
	}

	// CONTROLS over Go source: each file alone in a temporary tree, read by the same walk.
	for _, c := range []struct{ what, file, src string }{
		{"a mode write followed by another string argument on its line", "internal/handler/zz.go",
			"package handler\nfunc f() { tx.Exec(ctx, \"UPDATE admin_users SET scope_mode = $1 WHERE id = $2\", \"all\", 1) }\n"},
		{"a scope-table statement followed by another string argument on its line", "internal/handler/zz.go",
			"package handler\nfunc f() { tx.Exec(ctx, \"DELETE FROM admin_user_scopes WHERE admin_user_id = $1\", \"x\") }\n"},
		{"a one-line const split with the column in an early part", "internal/handler/zz.go",
			"package handler\nconst q = \"UPDATE admin_users \" + \"SET scope_mode = $1 \" + \"WHERE id = $2\"\n"},
		{"a one-line short declaration split with the column first", "internal/handler/zz.go",
			"package handler\nfunc f() { q := \"UPDATE admin_users SET scope_mode = $1 \" + \"WHERE id = $2\"; _ = q }\n"},
		{"a one-line const split with the table first", "internal/handler/zz.go",
			"package handler\nconst q = \"DELETE FROM admin_user_scopes \" + \"WHERE admin_user_id = $1\"\n"},
		{"the mode writer's name and full text in another package", "internal/handler/zz.go",
			"package handler\nconst setAdminScopeModeSQL = " + strconv.Quote(writer["setAdminScopeModeSQL"]) + "\n"},
		{"the scope-row writer's name and full text in another package", "internal/domain/tenant/zz.go",
			"package tenant\nconst insertAdminScopeRowSQL = " + strconv.Quote(writer["insertAdminScopeRowSQL"]) + "\n"},
		{"a mode write under web/", "web/templates/components/zz.go",
			"package components\nconst q = \"UPDATE admin_users SET scope_mode = 'all' WHERE id = $1\"\n"},
		{"a scope-table statement under web/", "web/templates/components/zz.go",
			"package components\nconst q = \"DELETE FROM admin_user_scopes WHERE admin_user_id = $1\"\n"},
		{"a mode write under docs/", "docs/api/zz.go",
			"package apidocs\nconst q = \"UPDATE admin_users SET scope_mode = 'all' WHERE id = $1\"\n"},
		{"the column name split mid-word", "internal/handler/zz.go",
			"package handler\nvar col = \"scope_\" + \"mode\"\n"},
		{"the table name split mid-word", "internal/handler/zz.go",
			"package handler\nvar tbl = \"DELETE FROM admin_user_\" + \"scopes WHERE id = $1\"\n"},
		{"the column name split mid-word through a file constant", "internal/handler/zz.go",
			"package handler\nconst half = \"scope_\"\nfunc f() { tx.Exec(ctx, \"UPDATE admin_users SET \" + half + \"mode = $1 WHERE id = $2\") }\n"},
		{"the table name split mid-word through a file constant", "internal/handler/zz.go",
			"package handler\nconst (\n\tq    = \"DELETE FROM \" + half + \"scopes WHERE id = $1\"\n\thalf = \"admin_user_\"\n)\n"},
	} {
		root := t.TempDir()
		path := filepath.Join(root, filepath.FromSlash(c.file))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(c.src), 0o644); err != nil {
			t.Fatal(err)
		}
		ctl, _ := asGoStrings(t, root)
		f := asScopeFindings(sqlc, append(slices.Clone(goStrings), ctl...))
		caught := len(f) > 0
		for _, line := range f {
			caught = caught && strings.Contains(line, c.file+":")
		}
		if !caught {
			t.Errorf("CONTROL: %s is not caught: %v", c.what, f)
		}
	}
}

// --------------------------------------------------------------- the Down --

// TestAdminScope00122_DownRefusesAScopeAndOtherwiseWalksBackAndUp: with a 'locations' membership, or with
// a scope row, the Down is 55000 naming 00122 and changes nothing; with neither it takes the table, the two
// trigger functions, the CHECKs and the two columns away (and tappa_app's grants on them with the columns),
// taking no strong lock outside the four tables it names; the Up gives the same catalogue back.
func TestAdminScope00122_DownRefusesAScopeAndOtherwiseWalksBackAndUp(t *testing.T) {
	ctx, tx := opTx(t)
	up, down := opMigrationSections(t, asFile)
	if got := downTables(down); !slices.Equal(asIDsStrings(got), asDownTables) {
		t.Fatalf("PREMISE: downTables found %v in 00122's Down, want %v", got, asDownTables)
	}
	lockForDowns(t, ctx, tx, asDownTables)
	asWithoutTheArms(t, ctx, tx)
	aiExec(t, ctx, tx, adminScopeSetAsideSQL)
	catalogue := func(q pgx.Tx) string {
		var s string
		if err := q.QueryRow(ctx, `SELECT coalesce(string_agg(x, E'\n' ORDER BY x), '') FROM (
		    SELECT 'col ' || a.attname || ' ' || format_type(a.atttypid, a.atttypmod) || ' ' || coalesce(pg_get_expr(d.adbin, d.adrelid), '') AS x
		      FROM pg_attribute a LEFT JOIN pg_attrdef d ON d.adrelid = a.attrelid AND d.adnum = a.attnum
		     WHERE a.attrelid = 'public.admin_users'::regclass AND a.attnum > 0 AND NOT a.attisdropped
		    UNION ALL SELECT 'con ' || conname || ' ' || pg_get_constraintdef(oid) FROM pg_constraint WHERE conrelid = 'public.admin_users'::regclass
		    UNION ALL SELECT 'trg ' || tgname FROM pg_trigger WHERE tgrelid = 'public.admin_users'::regclass AND NOT tgisinternal
		    UNION ALL SELECT 'fn ' || p.oid::regprocedure::text FROM pg_proc p WHERE p.proname LIKE 'admin_user%scope%'
		    UNION ALL SELECT 'rel ' || c.relname FROM pg_class c WHERE c.relname LIKE 'admin_user_scopes%'
		    UNION ALL SELECT 'priv ' || r || ' ' || a.attname || ' '
		           || (CASE WHEN has_column_privilege(r, a.attrelid, a.attnum, 'SELECT') THEN 'S' ELSE '' END)
		           || (CASE WHEN has_column_privilege(r, a.attrelid, a.attnum, 'INSERT') THEN 'I' ELSE '' END)
		           || (CASE WHEN has_column_privilege(r, a.attrelid, a.attnum, 'UPDATE') THEN 'U' ELSE '' END)
		      FROM pg_attribute a CROSS JOIN (VALUES ('tappa_app'), ('tappa_identitydefiner'), ('tappa_resolver')) AS v(r)
		     WHERE a.attrelid = 'public.admin_users'::regclass AND a.attnum > 0 AND NOT a.attisdropped) s`).Scan(&s); err != nil {
			t.Fatalf("read the catalogue: %v", err)
		}
		return s
	}
	head := catalogue(tx)

	for _, c := range []struct{ what, setup string }{
		{"a 'locations' membership", `UPDATE admin_users SET scope_mode = 'locations' WHERE id = $1`},
		{"a scope row", `INSERT INTO admin_user_scopes (tenant_id, admin_user_id, location_id, created_by)
		                 SELECT tenant_id, $1, (SELECT id FROM locations WHERE tenant_id = u.tenant_id LIMIT 1),
		                        (SELECT id FROM admin_users WHERE tenant_id = u.tenant_id AND role = 'owner' LIMIT 1)
		                   FROM admin_users u WHERE u.id = $1`},
	} {
		t.Run(c.what, func(t *testing.T) {
			aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
				w := asNewWorld(t, ctx, sp)
				if strings.HasPrefix(c.what, "a scope row") {
					aiExec(t, ctx, sp, `UPDATE admin_users SET scope_mode = 'locations' WHERE id = $1`, w.manager)
					aiExec(t, ctx, sp, c.setup, w.manager)
					aiExec(t, ctx, sp, `UPDATE admin_users SET scope_mode = 'all' WHERE id = $1`, w.manager)
				} else {
					aiExec(t, ctx, sp, c.setup, w.manager)
				}
				err := holdingNestedRun(t, ctx, sp, down)
				var pg *pgconn.PgError
				if !errors.As(err, &pg) || pg.Code != sqlstatePrerequisiteState || !strings.Contains(pg.Message, "migration 00122 Down") {
					t.Fatalf("the Down with %s answered %v, want 55000 naming 00122", c.what, err)
				}
				if after := catalogue(sp); after != head {
					t.Error("the refused Down changed the catalogue")
				}
			})
		})
	}

	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		opRunSection(t, ctx, sp, down, "00122 Down")
		at121 := catalogue(sp)
		for _, gone := range []string{"scope_mode", "scope_gen", "admin_users_owner_scope_is_all", "admin_users_scope_mode_known",
			"admin_users_scope_mode_follows_role", "admin_user_scopes"} {
			if strings.Contains(at121, gone) {
				t.Errorf("after 00122's Down the catalogue still holds %q", gone)
			}
		}
		if extra := strongTableLocksOutside(t, ctx, sp, asDownTables); len(extra) > 0 {
			t.Errorf("the Down took a strong lock on %v, outside the tables it names", extra)
		}
		opRunSection(t, ctx, sp, up, "00122 Up again")
		if again := catalogue(sp); again != head {
			t.Errorf("after the Up again:\n%s\nwant HEAD's\n%s", again, head)
		}
	})
}

// asCanCreateRoles reports whether the test's owner connection may create roles (in dev and CI the
// owner is the bootstrap superuser). Where it may not, the role tests prove nothing: red in CI, where every
// database is built the same way, a skip elsewhere (m11schema_test.go's arwd witness decides the same way).
//
// 🔴 IT READS ON ANOTHER CONNECTION, NEVER ON tx (CI 51125262922 attempt 1: 40001 in
// TestEmployeeCard00123_TheOpsRolesReachNoPersonalRow, on employeeCardColumnsSetAsideSQL's UPDATE of
// employees). Its callers call it right after opTx and BEFORE lockForDowns; a SELECT on tx there fixed the
// REPEATABLE READ snapshot before the locks were granted, so an employees row another package committed
// during the wait was a concurrent update to the walk's set-aside UPDATE (T255, T278 -- lockForDowns and
// opAtVersionLocking say why). Asked of tx's backend by pid, the role is the one tx logged in as, and tx
// keeps no snapshot (TestAsCanCreateRoles_LeavesTheTransactionWithoutASnapshot).
func asCanCreateRoles(t *testing.T, ctx context.Context, tx pgx.Tx) {
	t.Helper()
	watcher, err := pgx.Connect(ctx, opOwnerDSN(t))
	if err != nil {
		t.Fatalf("connect the role reader: %v", err)
	}
	defer func() {
		if err := watcher.Close(context.Background()); err != nil {
			t.Logf("close the role reader: %v", err)
		}
	}()
	var can bool
	if err := watcher.QueryRow(ctx, `SELECT r.rolsuper OR r.rolcreaterole FROM pg_catalog.pg_stat_activity a
	                                  JOIN pg_catalog.pg_roles r ON r.oid = a.usesysid WHERE a.pid = $1`,
		tx.Conn().PgConn().PID()).Scan(&can); err != nil {
		t.Fatalf("read whether tx's role may create roles: %v", err)
	}
	if !can {
		report := t.Skipf
		if os.Getenv("CI") != "" {
			report = t.Fatalf
		}
		report("the owner connection cannot create roles, so this test proves nothing here -- THIS IS NOT A PASS")
	}
}

// TestAsCanCreateRoles_LeavesTheTransactionWithoutASnapshot: the role check its callers run before
// lockForDowns fixes no REPEATABLE READ snapshot on the test's transaction (asCanCreateRoles says why).
// CONTROL: a SELECT on the transaction does fix one -- so the watcher would see it.
func TestAsCanCreateRoles_LeavesTheTransactionWithoutASnapshot(t *testing.T) {
	ctx, tx := opTx(t)
	asCanCreateRoles(t, ctx, tx)
	if txHasSnapshot(t, ctx, tx) {
		t.Fatal("asCanCreateRoles fixed tx's snapshot: a lockForDowns after it would meet rows committed during its wait as 40001")
	}
	if _, err := tx.Exec(ctx, `SELECT 1`); err != nil {
		t.Fatal(err)
	}
	if !txHasSnapshot(t, ctx, tx) {
		t.Fatal("CONTROL: a SELECT on tx did not fix its snapshot -- the read above measures nothing")
	}
}

// asDownBlock is the Down's DO block -- the guard and the no-widening check -- as the file holds it.
func asDownBlock(t *testing.T, down string) string {
	t.Helper()
	i := strings.Index(down, "-- +goose StatementBegin")
	j := strings.Index(down, "-- +goose StatementEnd")
	if i < 0 || j < i {
		t.Fatalf("PREMISE: 00122's Down has no DO block")
	}
	return down[i+len("-- +goose StatementBegin") : j]
}

// TestAdminScope00122_TheUpRunsBesideTheOpsRoles: production's two BYPASSRLS human ops roles (ADR 0048:
// tappa_readonly, tappa_readwrite -- table-level SELECT on admin_users and a default ACL that hands them
// SELECT on every new table, ADR 0051 §1 item 15) are created in the test's transaction, at 00121; the Up
// of 00122 then runs (its assertion names the product's roles and PUBLIC, not "every role but tappa_app"),
// and the two roles read the new table and the new columns, as intended -- neither carries personal
// data. MUTATION (measured): the assertion's "every role but tappa_app and the runner" form restored ->
// the Up refuses (55000), red.
func TestAdminScope00122_TheUpRunsBesideTheOpsRoles(t *testing.T) {
	ctx, tx := opTx(t)
	asCanCreateRoles(t, ctx, tx)
	up, down := opMigrationSections(t, asFile)
	lockForDowns(t, ctx, tx, asDownTables)
	asWithoutTheArms(t, ctx, tx)
	aiExec(t, ctx, tx, adminScopeSetAsideSQL)
	opRunSection(t, ctx, tx, down, "00122 Down")
	for _, r := range []string{"tappa_readonly", "tappa_readwrite"} {
		if opInt(t, ctx, tx, `SELECT count(*) FROM pg_roles WHERE rolname = $1`, r) == 0 {
			aiExec(t, ctx, tx, `CREATE ROLE `+r+` NOLOGIN BYPASSRLS`)
		}
	}
	aiExec(t, ctx, tx, `GRANT SELECT ON public.admin_users TO tappa_readonly, tappa_readwrite`)
	aiExec(t, ctx, tx, `ALTER DEFAULT PRIVILEGES FOR ROLE tappa_owner IN SCHEMA public GRANT SELECT ON TABLES TO tappa_readonly, tappa_readwrite`)
	opRunSection(t, ctx, tx, up, "00122 Up beside the ops roles")
	for _, r := range []string{"tappa_readonly", "tappa_readwrite"} {
		if opInt(t, ctx, tx, `SELECT (has_table_privilege($1, 'public.admin_user_scopes', 'SELECT')
		                              AND has_column_privilege($1, 'public.admin_users', 'scope_mode', 'SELECT')
		                              AND has_column_privilege($1, 'public.admin_users', 'scope_gen', 'SELECT'))::int`, r) != 1 {
			t.Errorf("PREMISE: %s does not read the new table and columns, so the Up was not tested beside it", r)
		}
	}
}

// TestAdminScope00122_TheUpRefusesAProductRoleOrPublicThatReachesTheScope: the narrowed half of the Up's
// last assertion -- PUBLIC and the product's four other roles, not "every role but tappa_app" -- refuses,
// with 55000 and the assertion's own sentence (asUpReachRefusal: never the Up's two precondition blocks),
// each way they could reach the scope the moment the table is born: a default ACL handing tappa_resolver
// SELECT on every new table; tappa_app's grants reaching tappa_holdingdefiner through a membership; the
// verbs the half once missed -- TRUNCATE, REFERENCES and TRIGGER on the table (default ACLs), INSERT on the
// two new columns (a table-level INSERT on admin_users reaches every column, new ones too); a default ACL
// handing PUBLIC SELECT on every new table (PUBLIC's table clause) and a table-level SELECT on admin_users
// to PUBLIC (PUBLIC's column clause, the two new columns included). A grant to PUBLIC is every role's, so
// the named-role half would see the PUBLIC cases too, and so would tappa_app's own clauses for a verb they
// check (INSERT on the new columns, measured): in the PUBLIC cases the four roles are renamed away first
// (the operatoraudit_test.go precedent) and the verb is SELECT, which no tappa_app clause checks -- so only
// the PUBLIC clause in question can answer. CONTROL: the same Up with none of these passes. In production
// this assertion is the only guard of these roles' reach at deploy time (CI's m11schema_test.go matrix and
// privcatalog_test.go do not run there). MUTATIONS (measured): the named-role EXISTS blinded
// (`WHERE false AND ...`) -> the tappa_resolver and the membership cases pass, red; PUBLIC's table SELECT
// clause blinded -> the PUBLIC table case passes, red; PUBLIC's column clause blinded -> the PUBLIC column
// case passes, red.
func TestAdminScope00122_TheUpRefusesAProductRoleOrPublicThatReachesTheScope(t *testing.T) {
	ctx, tx := opTx(t)
	asCanCreateRoles(t, ctx, tx)
	up, down := opMigrationSections(t, asFile)
	lockForDowns(t, ctx, tx, asDownTables)
	asWithoutTheArms(t, ctx, tx)
	aiExec(t, ctx, tx, adminScopeSetAsideSQL)
	opRunSection(t, ctx, tx, down, "00122 Down")
	acl := func(verb, to string) string {
		return `ALTER DEFAULT PRIVILEGES FOR ROLE tappa_owner IN SCHEMA public GRANT ` + verb + ` ON TABLES TO ` + to
	}
	var renamed []string
	for _, r := range []string{"tappa_resolver", "tappa_identitydefiner", "tappa_holdingdefiner", "tappa_feedwriter"} {
		renamed = append(renamed, `ALTER ROLE `+r+` RENAME TO zz_m1703_was_`+strings.TrimPrefix(r, "tappa_"))
	}
	for _, c := range []struct {
		what  string
		setup []string
		// premise: what the setup must hand on a new table of tappa_owner's ("" for a direct grant).
		premiseRole, premiseVerb string
	}{
		{"CONTROL: nothing reaches the scope", nil, "", ""},
		{"a default ACL handing tappa_resolver SELECT on every new table", []string{acl("SELECT", "tappa_resolver")}, "tappa_resolver", "SELECT"},
		{"tappa_app's grants reaching tappa_holdingdefiner through a membership", []string{`GRANT tappa_app TO tappa_holdingdefiner`}, "", ""},
		{"a default ACL handing tappa_feedwriter TRUNCATE on every new table", []string{acl("TRUNCATE", "tappa_feedwriter")}, "tappa_feedwriter", "TRUNCATE"},
		{"a default ACL handing tappa_identitydefiner REFERENCES on every new table", []string{acl("REFERENCES", "tappa_identitydefiner")}, "tappa_identitydefiner", "REFERENCES"},
		{"a default ACL handing tappa_holdingdefiner TRIGGER on every new table", []string{acl("TRIGGER", "tappa_holdingdefiner")}, "tappa_holdingdefiner", "TRIGGER"},
		{"a table-level INSERT on admin_users to tappa_feedwriter (the new columns' INSERT)", []string{`GRANT INSERT ON public.admin_users TO tappa_feedwriter`}, "", ""},
		{"a default ACL handing PUBLIC SELECT on every new table, the four named roles absent", append(slices.Clone(renamed), acl("SELECT", "PUBLIC")), "public", "SELECT"},
		{"a table-level SELECT on admin_users to PUBLIC (the column clause), the four named roles absent", append(slices.Clone(renamed), `GRANT SELECT ON public.admin_users TO PUBLIC`), "", ""},
	} {
		t.Run(c.what, func(t *testing.T) {
			aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
				for _, s := range c.setup {
					aiExec(t, ctx, sp, s)
				}
				if c.premiseRole != "" {
					aiSavepoint(t, ctx, sp, func(pp pgx.Tx) {
						aiExec(t, ctx, pp, `SET LOCAL ROLE tappa_owner`)
						aiExec(t, ctx, pp, `CREATE TABLE public.zz_m1703_premise (a int)`)
						if opInt(t, ctx, pp, `SELECT has_table_privilege($1, 'public.zz_m1703_premise', $2)::int`, c.premiseRole, c.premiseVerb) != 1 {
							t.Fatalf("PREMISE: the setup does not hand %s %s on a new table of tappa_owner's", c.premiseRole, c.premiseVerb)
						}
					})
				}
				err := holdingNestedRun(t, ctx, sp, up)
				if strings.HasPrefix(c.what, "CONTROL") {
					if err != nil {
						t.Fatalf("the Up with nothing reaching the scope = %v, want it to pass", err)
					}
					return
				}
				var pg *pgconn.PgError
				if !errors.As(err, &pg) || pg.Code != sqlstatePrerequisiteState || !strings.HasPrefix(pg.Message, asUpReachRefusal) {
					t.Fatalf("the Up with %s = %v, want 55000 from 00122's reach assertion", c.what, err)
				}
			})
		})
	}
}

// TestAdminScope00122_TheDownRefusesARunnerThatCannotSeeEveryRow: with a scope row and a 'locations'
// membership in the database, a NOBYPASSRLS runner with SELECT on both tables sees neither (FORCE RLS, no
// tenant context -- the premise is measured); the Down's block, run as that role, refuses with 42501
// before it judges "no row". CONTROL: run as the owner (superuser) the same block sees the rows and refuses
// with 55000 naming 00122. MUTATION (measured): the guard removed from the file -> the blinded block passes
// silently, red.
func TestAdminScope00122_TheDownRefusesARunnerThatCannotSeeEveryRow(t *testing.T) {
	ctx, tx := opTx(t)
	asCanCreateRoles(t, ctx, tx)
	_, down := opMigrationSections(t, asFile)
	block := asDownBlock(t, down)
	w := asNewWorld(t, ctx, tx)
	w.asBranch(t, ctx, tx, w.locA)
	const blind = "zz_m1703_blind_runner"
	aiExec(t, ctx, tx, `CREATE ROLE `+blind+` NOLOGIN NOBYPASSRLS`)
	aiExec(t, ctx, tx, `GRANT SELECT ON public.admin_user_scopes TO `+blind)
	aiExec(t, ctx, tx, `GRANT SELECT (scope_mode) ON public.admin_users TO `+blind)
	if err := opAs(t, ctx, tx, blind, func(sp pgx.Tx) error {
		if n := opInt(t, ctx, sp, `SELECT count(*) FROM public.admin_user_scopes`) + opInt(t, ctx, sp, `SELECT count(*) FROM public.admin_users WHERE scope_mode = 'locations'`); n != 0 {
			t.Fatalf("PREMISE: the NOBYPASSRLS runner sees %d rows; it must be blind for this test to bite", n)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	err := opAs(t, ctx, tx, blind, func(sp pgx.Tx) error {
		_, err := sp.Exec(ctx, block)
		return err
	})
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != sqlstateInsufficientPrivi || !strings.Contains(pg.Message, "neither superuser nor BYPASSRLS") {
		t.Fatalf("the Down's block run blind = %v, want 42501 from its guard (it would have dropped a populated scope)", err)
	}
	err = opTry(t, ctx, tx, block)
	if !errors.As(err, &pg) || pg.Code != sqlstatePrerequisiteState || !strings.Contains(pg.Message, "migration 00122 Down") {
		t.Fatalf("CONTROL: the block run by the owner = %v, want 55000 naming 00122", err)
	}
}

// asIDsStrings sorts a table list for comparison.
func asIDsStrings(in []string) []string {
	out := slices.Clone(in)
	sort.Strings(out)
	return slices.Compact(out)
}

// aNewManagerFile is 00136 (M17-04): a manager born without a mode is a scopeless branch manager.
const aNewManagerFile = "00136_a_new_manager_is_born_a_branch_manager.sql"

// TestNewManager00136_TheDefaultAndItsDownBelt: after the Up a manager row written without a mode is 'locations'
// (and no scope row is born with it); the Down is a belt -- while ANY membership is 'locations' it refuses with 55000
// and changes nothing (the DEFAULT stays 'locations'); with none, it moves the DEFAULT back to 'all' and the Up moves
// it forward again. Rows are never rewritten by either section. "ANY" is measured on the rows that do not sign in too
// (M17-04 audit D4): a 'locations' membership that is disabled, or one that is unlinked (refused), alone still makes
// the Down refuse -- either can come back.
func TestNewManager00136_TheDefaultAndItsDownBelt(t *testing.T) {
	ctx, tx := opTx(t)
	up, down := opMigrationSections(t, aNewManagerFile)
	lockForDowns(t, ctx, tx, asDownTables)
	def := func() string {
		var d string
		if err := tx.QueryRow(ctx, `SELECT column_default FROM information_schema.columns
		                             WHERE table_schema = 'public' AND table_name = 'admin_users' AND column_name = 'scope_mode'`).Scan(&d); err != nil {
			t.Fatal(err)
		}
		return d
	}
	if d := def(); !strings.Contains(d, "'locations'") {
		t.Fatalf("PREMISE: after the Up the DEFAULT is %s, want 'locations'", d)
	}
	tenant := aiTenant(t, ctx, tx)
	aiAdmin(t, ctx, tx, tenant, aiEmail())
	born := uuid.New()
	aiExec(t, ctx, tx, `INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role)
	                    VALUES ($1, $2, 'M17-04 Born', $3, $4, 'manager')`, born, tenant, aiEmail(), opFakeDigest("a"))
	if mode, _ := asMode(t, ctx, tx, born); mode != ScopeModeLocations {
		t.Errorf("a manager born without a mode reads %s, want locations", mode)
	}
	var rows int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM admin_user_scopes WHERE admin_user_id = $1`, born).Scan(&rows); err != nil || rows != 0 {
		t.Errorf("a born manager has %d scope rows (%v), want none", rows, err)
	}

	if _, err := tx.Exec(ctx, `SAVEPOINT belt`); err != nil {
		t.Fatal(err)
	}
	_, err := tx.Conn().PgConn().Exec(ctx, down).ReadAll()
	opWant(t, err, "55000", "00136 Down while a membership is 'locations'")
	if _, err := tx.Exec(ctx, `ROLLBACK TO SAVEPOINT belt`); err != nil {
		t.Fatal(err)
	}
	if d := def(); !strings.Contains(d, "'locations'") {
		t.Errorf("the refused Down changed the DEFAULT to %s", d)
	}

	// No 'locations' membership left (the tests' maintenance path, triggers aside): the Down runs, the Up undoes it.
	aiExec(t, ctx, tx, `SET LOCAL session_replication_role = replica`)
	aiExec(t, ctx, tx, `DELETE FROM public.admin_user_scopes`)
	aiExec(t, ctx, tx, `UPDATE public.admin_users SET scope_mode = 'all' WHERE scope_mode = 'locations'`)
	aiExec(t, ctx, tx, `SET LOCAL session_replication_role = origin`)

	// D4: the only 'locations' membership left is one that cannot sign in -- disabled, then unlinked. Each alone holds
	// the belt.
	for _, c := range []struct{ what, set string }{
		{"a disabled membership", `status = 'disabled'`},
		{"an unlinked membership", `unlinked_at = now()`},
	} {
		if _, err := tx.Exec(ctx, `SAVEPOINT held`); err != nil {
			t.Fatal(err)
		}
		aiExec(t, ctx, tx, `SET LOCAL session_replication_role = replica`)
		aiExec(t, ctx, tx, `UPDATE public.admin_users SET scope_mode = 'locations', `+c.set+` WHERE id = $1`, born)
		aiExec(t, ctx, tx, `SET LOCAL session_replication_role = origin`)
		if _, err := tx.Exec(ctx, `SAVEPOINT belt2`); err != nil {
			t.Fatal(err)
		}
		_, err := tx.Conn().PgConn().Exec(ctx, down).ReadAll()
		opWant(t, err, "55000", "00136 Down while "+c.what+" is 'locations'")
		if _, err := tx.Exec(ctx, `ROLLBACK TO SAVEPOINT held`); err != nil {
			t.Fatal(err)
		}
	}

	opRunSection(t, ctx, tx, down, "00136 Down")
	if d := def(); !strings.Contains(d, "'all'") {
		t.Errorf("after the Down the DEFAULT is %s, want 'all'", d)
	}
	if mode, _ := asMode(t, ctx, tx, born); mode != ScopeModeAll {
		t.Errorf("PREMISE: the born manager reads %s after the set-aside", mode)
	}
	opRunSection(t, ctx, tx, up, "00136 Up")
	if d := def(); !strings.Contains(d, "'locations'") {
		t.Errorf("after the Up again the DEFAULT is %s, want 'locations'", d)
	}
}
