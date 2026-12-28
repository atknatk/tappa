package db

// adminpreferences00165_test.go -- migration 00165 (T21 (a); kullanıcı kararı 2026-12-24 (duyuru onay), koordinatör iletti):
// the overtime announcement's dismissal is one more key in 00128's closed set. The key through the product's own write, the
// set exactly six, tenant isolation unfiltered for a dismissal, lock_timeout first, and the Down (which removes the dismissals
// and narrows the set) and the Up again. Everything runs in opTx's transaction, rolled back. The reader and the writer
// (internal/adminauth: Dismissed, Dismiss) are announcement_db_test.go there.

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/store"
)

const annFile = "00165_remember_a_dismissed_announcement.sql"

// annKey is the key 00165 adds; annValue is the one value the Go writer stores.
const (
	annKey   = "announce.overtime"
	annValue = `{"dismissed": true}`
)

// annDownTables are what 00165's Down names: admin_preferences alone.
var annDownTables = []string{"admin_preferences"}

// TestAdminPreferences00165_TheKeySetIsSix: the product's write stores a dismissal under the new key as tappa_app, and the
// constraint's set is exactly 00128's five and the new key -- a neighbour of the new key is still refused (23514 on
// admin_preferences_key_known).
func TestAdminPreferences00165_TheKeySetIsSix(t *testing.T) {
	ctx, tx := opTx(t)
	tenant := aiTenant(t, ctx, tx)
	member := aiAdmin(t, ctx, tx, tenant, aiEmail())
	if err := prefWrite(t, ctx, tx, tenant, member, annKey, annValue); err != nil {
		t.Fatalf("the dismissal through the product's write: %v", err)
	}
	if err := prefWrite(t, ctx, tx, tenant, member, annKey, annValue); err != nil {
		t.Fatalf("a second dismissal (the upsert): %v", err)
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM admin_preferences WHERE admin_user_id = $1 AND key = $2`, member, annKey); n != 1 {
		t.Errorf("%d dismissal rows after two presses, want 1", n)
	}
	for _, key := range prefKeys {
		if err := prefWrite(t, ctx, tx, tenant, member, key, `{"columns": {}}`); err != nil {
			t.Errorf("00128's key %q: %v", key, err)
		}
	}
	for _, key := range []string{"announce.overtime ", "Announce.overtime", "announce", "announce.payroll", "announce.*"} {
		prefWantConstraint(t, prefWrite(t, ctx, tx, tenant, member, key, annValue),
			sqlstateCheckViolation, "admin_preferences_key_known", "the key "+pgQuote(key))
	}
	var def string
	if err := tx.QueryRow(ctx, `SELECT pg_get_constraintdef(oid) FROM pg_constraint
	                             WHERE conrelid = 'public.admin_preferences'::regclass AND conname = 'admin_preferences_key_known'`).Scan(&def); err != nil {
		t.Fatal(err)
	}
	for _, key := range append(slices.Clone(prefKeys), annKey) {
		if !strings.Contains(def, "'"+key+"'") {
			t.Errorf("the constraint %s does not name %q", def, key)
		}
	}
	// 00168 (M17-46) adds a seventh, announce.feed-corrections (TestFeedVoids00168_TheKeySetIsSeven): HEAD's set is
	// 00165's six and that one.
	if n := strings.Count(def, "'::text"); n != 7 || !strings.Contains(def, "'"+fvKey+"'") {
		t.Errorf("the constraint names %d keys, want 00165's six and 00168's %s: %s", n, fvKey, def)
	}
}

// TestRLS_AdminPreferences00165_ADismissalIsItsBusinesss is the isolation test (CLAUDE.md §8) for a dismissal, UNFILTERED: A
// and B each dismiss; A's connection counts its own dismissal and none of B's (the positive control is A's own row), a
// connection with no tenant context counts none, and A's context cannot write a dismissal for B's member (42501, the WITH CHECK).
func TestRLS_AdminPreferences00165_ADismissalIsItsBusinesss(t *testing.T) {
	ctx, tx := opTx(t)
	a, b := aiTenant(t, ctx, tx), aiTenant(t, ctx, tx)
	ma, mb := aiAdmin(t, ctx, tx, a, aiEmail()), aiAdmin(t, ctx, tx, b, aiEmail())
	if err := prefWrite(t, ctx, tx, a, ma, annKey, annValue); err != nil {
		t.Fatalf("PREMISE: A's own dismissal: %v", err)
	}
	if err := prefWrite(t, ctx, tx, b, mb, annKey, annValue); err != nil {
		t.Fatalf("PREMISE: B's own dismissal: %v", err)
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM admin_preferences WHERE key = $1 AND tenant_id IN ($2, $3)`, annKey, a, b); n != 2 {
		t.Fatalf("PREMISE: the owner sees %d of the two dismissals", n)
	}
	var seen, bs int64
	if err := aiApp(t, ctx, tx, a, func(app pgx.Tx) error {
		if err := app.QueryRow(ctx, `SELECT count(*) FROM admin_preferences WHERE key = $1`, annKey).Scan(&seen); err != nil {
			return err
		}
		return app.QueryRow(ctx, `SELECT count(*) FROM admin_preferences WHERE admin_user_id = $1`, mb).Scan(&bs)
	}); err != nil {
		t.Fatal(err)
	}
	if seen != 1 {
		t.Errorf("A's connection sees %d dismissals with no tenant filter, want 1 (its own)", seen)
	}
	if bs != 0 {
		t.Errorf("A's connection sees %d rows of B's member, want 0", bs)
	}
	if err := aiApp(t, ctx, tx, a, func(app pgx.Tx) error {
		_, err := store.New(app).ReadAdminPreference(ctx, store.ReadAdminPreferenceParams{TenantID: b, AdminUserID: mb, Key: annKey})
		if !errors.Is(err, pgx.ErrNoRows) {
			t.Errorf("A's context reading B's dismissal through the product's read: %v, want no rows", err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := aiApp(t, ctx, tx, uuid.Nil, func(app pgx.Tx) error {
		return app.QueryRow(ctx, `SELECT count(*) FROM admin_preferences WHERE key = $1`, annKey).Scan(&seen)
	}); err != nil {
		t.Fatal(err)
	}
	if seen != 0 {
		t.Errorf("a connection with no tenant context sees %d dismissals, want 0", seen)
	}
	other := aiAdmin(t, ctx, tx, b, aiEmail())
	opWant(t, aiApp(t, ctx, tx, a, func(app pgx.Tx) error {
		_, err := app.Exec(ctx, `INSERT INTO admin_preferences (tenant_id, admin_user_id, key, value) VALUES ($1, $2, $3, $4)`, b, other, annKey, annValue)
		return err
	}), sqlstateInsufficientPrivi, "A's context writing a dismissal for B's member")
}

// TestAdminPreferences00165_OpensWithASecondsLockTimeout: replacing the CHECK takes ACCESS EXCLUSIVE on a table every
// head-office page reads; neither the Up nor the Down may queue the panel behind a long transaction.
func TestAdminPreferences00165_OpensWithASecondsLockTimeout(t *testing.T) {
	const want = "SET LOCAL lock_timeout = '1s';"
	up, down := opMigrationSections(t, annFile)
	for name, section := range map[string]string{"Up": up, "Down": down} {
		var first string
		for _, line := range strings.Split(section, "\n")[1:] {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "--") {
				continue
			}
			first = line
			break
		}
		if first != want {
			t.Errorf("%s's %s opens with %q, want %q", annFile, name, first, want)
		}
	}
}

// TestAdminPreferences00165_TheDownAndTheUp, in this test's transaction (rolled back), with the table the Down locks taken
// first: with a dismissal stored, the Down removes it, narrows the set back to 00128's five (the key is then 23514) and takes
// no strong lock outside admin_preferences; the Up builds the six again (the dismissal is writable), and a second Up is refused
// (55000 naming 00165).
func TestAdminPreferences00165_TheDownAndTheUp(t *testing.T) {
	ctx, tx := opTx(t)
	up, down := opMigrationSections(t, annFile)
	got := downTables(down)
	slices.Sort(got)
	got = slices.Compact(got)
	if !slices.Equal(got, annDownTables) {
		t.Fatalf("PREMISE: downTables found %v in 00165's Down, want %v", got, annDownTables)
	}
	lockForDowns(t, ctx, tx, annDownTables)

	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		tenant := aiTenant(t, ctx, sp)
		member := aiAdmin(t, ctx, sp, tenant, aiEmail())
		aiExec(t, ctx, sp, `INSERT INTO admin_preferences (tenant_id, admin_user_id, key, value) VALUES ($1, $2, $3, $4)`, tenant, member, annKey, annValue)
		aiExec(t, ctx, sp, `INSERT INTO admin_preferences (tenant_id, admin_user_id, key, value) VALUES ($1, $2, 'shifts.columns', '{"columns": {}}')`, tenant, member)
		opRunSection(t, ctx, sp, down, "00165 Down")
		if n := opInt(t, ctx, sp, `SELECT count(*) FROM admin_preferences WHERE key = $1`, annKey); n != 0 {
			t.Errorf("after 00165's Down %d dismissals remain, want 0", n)
		}
		if n := opInt(t, ctx, sp, `SELECT count(*) FROM admin_preferences WHERE admin_user_id = $1 AND key = 'shifts.columns'`, member); n != 1 {
			t.Errorf("00165's Down removed another key's row (%d left, want 1)", n)
		}
		if extra := strongTableLocksOutside(t, ctx, sp, annDownTables); len(extra) > 0 {
			t.Errorf("the Down took a strong lock on %v, outside the table it names", extra)
		}
		aiSavepoint(t, ctx, sp, func(inner pgx.Tx) {
			_, err := inner.Exec(ctx, `INSERT INTO admin_preferences (tenant_id, admin_user_id, key, value) VALUES ($1, $2, $3, $4)`, tenant, member, annKey, annValue)
			var pg *pgconn.PgError
			if !errors.As(err, &pg) || pg.Code != sqlstateCheckViolation || pg.ConstraintName != "admin_preferences_key_known" {
				t.Errorf("after the Down a dismissal answered %v, want 23514 on admin_preferences_key_known", err)
			}
		})

		opRunSection(t, ctx, sp, up, "00165 Up again")
		aiExec(t, ctx, sp, `INSERT INTO admin_preferences (tenant_id, admin_user_id, key, value) VALUES ($1, $2, $3, $4)`, tenant, member, annKey, annValue)
		err := holdingNestedRun(t, ctx, sp, up)
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != sqlstatePrerequisiteState || !strings.Contains(pg.Message, "migration 00165 (T21) adds the key announce.overtime") {
			t.Fatalf("a second Up answered %v, want 55000 naming 00165", err)
		}
	})
}

// TestAdminPreferences00165_TheUpRefusesWithoutTheConstraint: the Up's first guard -- on a table whose key CHECK is not there
// (a database not migrated in order), the Up is 55000 naming the missing constraint and changes nothing: no CHECK is added. In
// this test's transaction (rolled back), with the table taken first.
func TestAdminPreferences00165_TheUpRefusesWithoutTheConstraint(t *testing.T) {
	ctx, tx := opTx(t)
	up, _ := opMigrationSections(t, annFile)
	lockForDowns(t, ctx, tx, annDownTables)
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		aiExec(t, ctx, sp, `ALTER TABLE public.admin_preferences DROP CONSTRAINT admin_preferences_key_known`)
		err := holdingNestedRun(t, ctx, sp, up)
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != sqlstatePrerequisiteState ||
			!strings.Contains(pg.Message, "migration 00165 (T21) widens admin_preferences_key_known, and the constraint is not there") {
			t.Fatalf("the Up without the constraint answered %v, want 55000 naming the missing constraint", err)
		}
		if n := opInt(t, ctx, sp, `SELECT count(*) FROM pg_constraint WHERE conrelid = 'public.admin_preferences'::regclass
		                           AND conname = 'admin_preferences_key_known'`); n != 0 {
			t.Errorf("the refused Up left %d key CHECKs, want 0 (nothing changed)", n)
		}
	})
}
