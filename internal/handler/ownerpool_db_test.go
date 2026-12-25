package handler

import (
	"context"
	"os"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/atknatk/tappa/test/dbenv"
	"github.com/atknatk/tappa/test/fixtures"
)

// ownerPoolForTest opens a pool that connects as tappa_owner via the
// migration-role URL, for the ONE thing an application-role pool must not be able
// to do: simulate a database-side corruption of a row the application may not
// write.
//
// WHY IT EXISTS AT ALL -- migration 00013 / backlog T9. Before 00013, tappa_app
// held table-wide UPDATE on `tags`, so a test could rewrite aes_key_ref through
// the ordinary harness pool. That was never a test property; it was the privilege
// T9 measured as "overwrite a plaque's wrapped key -> every tap answers 500,
// silently". 00013 revokes it. A test that needs a CORRUPT row therefore has to
// ask the role that owns the schema, exactly as internal/db/rls_test.go's ownerDB
// does for the append-only trigger cases.
//
// Using the migration role is legitimate here and only here: redline R5 forbids it
// in PRODUCTION code (it bypasses RLS entirely -- tappa_owner is a superuser) and
// excludes _test.go, so the env key is a plain literal.
//
// It asserts the role at RUNTIME rather than trusting the URL: a .env that pointed
// this at tappa_app would turn a proof into a tautology (the statement would fail
// for the RIGHT reason and the test would report the WRONG one).
//
// 🔴 IT DOES NOT INTRODUCE A SILENT SKIP, AND THAT TOOK A DELIBERATE CHOICE. The
// caller (TestQRDB_ABrokenKeyRefBlocksNFCButNotQR) used to run off the harness pool
// and always executed; routing it through the owner role could have made it skip
// halfway through on any machine that sets DATABASE_URL but not
// DATABASE_MIGRATE_URL. A test that used to run and now quietly does not is a
// finding this project has already made twice. So the two situations are separated:
//
//	NO database configured at all ....... SKIP, like every other DB test here.
//	DATABASE_URL set, migrate URL not ... FATAL. That is a half-configured
//	  environment, not an environment without Postgres, and the thing it would
//	  silence is a section 4.7 assertion -- that tappa_app may NOT rewrite a
//	  plaque's wrapped key.
func ownerPoolForTest(t *testing.T) *pgxpool.Pool {
	t.Helper()
	raw := os.Getenv("DATABASE_MIGRATE_URL")
	if raw == "" {
		if os.Getenv("DATABASE_URL") == "" {
			dbenv.Skip(t, "no database configured; skipping the owner-role fixture (real Postgres required -- CLAUDE.md section 8, Q04)")
		}
		t.Fatal("DATABASE_URL is set but DATABASE_MIGRATE_URL is not. This fixture needs the " +
			"migration role to simulate a corrupt row, because migration 00013 revoked that " +
			"privilege from tappa_app (backlog T9). Skipping here would silently drop a " +
			"section 4.7 assertion on a machine that HAS a database, so it fails instead.")
	}
	// 🔴 THE POOL IS CAPPED, AND THE UNCAPPED VERSION WAS MEASURED TAKING THE SUITE
	// DOWN (M7-04 phase B). pgxpool's default max_conns is max(4, NumCPU) — SIXTEEN on
	// this machine — and Postgres is configured with max_connections=100, so two
	// concurrent users of this fixture plus the package pools of the other test
	// binaries `go test ./...` runs in parallel is enough to exhaust it. Observed, in a
	// `make check` run that had been green twice before this fixture acquired a second
	// caller:
	//
	//	internal/db     FATAL: remaining connection slots are reserved for roles
	//	                with the SUPERUSER attribute (SQLSTATE 53300)
	//	internal/domain/tenant  FATAL: sorry, too many clients already (53300)
	//
	// Neither failure was in the package that opened the connections, which is what
	// makes this worth a comment rather than a quiet edit: the symptom appears
	// somewhere else and reads as a flake. withSmallPool is the same cap every other
	// pool in this package already takes.
	pool, err := pgxpool.New(context.Background(), withSmallPool(raw))
	if err != nil {
		t.Fatalf("owner pool: %v", err)
	}
	t.Cleanup(pool.Close)

	var user string
	var super bool
	if err := pool.QueryRow(context.Background(),
		`SELECT current_user, rolsuper FROM pg_roles WHERE rolname = current_user`,
	).Scan(&user, &super); err != nil {
		t.Fatalf("owner pool: read role: %v", err)
	}
	if user != "tappa_owner" || !super {
		t.Fatalf("owner pool current_user=%q rolsuper=%v, want tappa_owner/true "+
			"(this fixture exists precisely because tappa_app may NOT write the column it writes)", user, super)
	}
	return pool
}

// fixtureOwnerPools caches fixtureOwner's pool per test: the harnesses date a business day value for every
// employee they create, and a pool per call would multiply ownerPoolForTest's connections within one test.
var fixtureOwnerPools = struct {
	sync.Mutex
	m map[*testing.T]*pgxpool.Pool
}{m: map[*testing.T]*pgxpool.Pool{}}

// fixtureOwner is the owner connection test/fixtures dates a value on (fixtures.Owner; a fixture opens none --
// internal/db's connect wire): ownerPoolForTest's pool, one per test, closed when the test ends.
func fixtureOwner(t *testing.T) fixtures.Owner {
	t.Helper()
	fixtureOwnerPools.Lock()
	defer fixtureOwnerPools.Unlock()
	if pool, ok := fixtureOwnerPools.m[t]; ok {
		return pool
	}
	pool := ownerPoolForTest(t)
	fixtureOwnerPools.m[t] = pool
	t.Cleanup(func() {
		fixtureOwnerPools.Lock()
		delete(fixtureOwnerPools.m, t)
		fixtureOwnerPools.Unlock()
	})
	return pool
}

// ownerTenantTx runs fn in one owner transaction under tenantID's context, on one connection of
// its own that is closed after -- how a fixture writes a transactions row with its own created_at.
// Since 00088 (T163) tappa_app cannot name created_at (or id): the column is the database's, and
// the debounce's server leg and M15's W read it. The context is set because the punch feed's
// trigger wants the row's tenant as the transaction's.
func ownerTenantTx(t *testing.T, tenantID uuid.UUID, fn func(ctx context.Context, tx pgx.Tx) error) error {
	t.Helper()
	raw := os.Getenv("DATABASE_MIGRATE_URL")
	if raw == "" {
		dbenv.Skip(t, "DATABASE_MIGRATE_URL not set; a record with its own created_at is written by the owner (00088)")
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, raw)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(ctx) }()
	tx, err := conn.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true)`, tenantID.String()); err != nil {
		return err
	}
	if err := fn(ctx, tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
