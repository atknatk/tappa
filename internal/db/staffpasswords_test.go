package db

// staffpasswords_test.go -- migrations 00118-00120 (M16-51, ADR 0051 §2.2, §2.3): an employee's app
// password, the e-mailed link, the two resolvers and db/queries/staffpasswords.sql, against real Postgres.
// Every fixture is written inside opTx's transaction and rolled back. Nothing here prints an address, a
// digest or a token hash: values are compared, never shown (§7).

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/store"
	"github.com/atknatk/tappa/test/fixtures"
)

const op00118File = "00118_add_staff_passwords.sql"

// staffPasswordsMigration is 00118's number.
const staffPasswordsMigration = 118

// staffPasswordsSetAsideSQL takes out of a walk's way, inside its rolled-back transaction, everything
// 00118's Down refuses over: the two tables' rows, a password sign-in's invitations and a revoked app
// sign-in. Neither table carries a trigger that guards a delete.
const staffPasswordsSetAsideSQL = `DELETE FROM public.employee_password_links;
DELETE FROM public.employee_passwords;
UPDATE public.employee_invites SET origin = 'employer' WHERE origin <> 'employer';
UPDATE public.employees SET app_signin_revoked_at = NULL WHERE app_signin_revoked_at IS NOT NULL;`

// spDownTables are the five tables 00118's Down LOCKs in one statement before it reads anything.
var spDownTables = []string{"employee_invites", "employee_password_links", "employee_passwords", "employees", "tenants"}

// spWorld is one business for these tests: its switch as given, a venue.
type spWorld struct{ tenant, venue uuid.UUID }

// newSPWorld commits nothing: a business created age ago (an interval), its switch on or off.
func newSPWorld(t *testing.T, ctx context.Context, tx pgx.Tx, id uuid.UUID, age string, on bool) spWorld {
	t.Helper()
	w := spWorld{tenant: id, venue: uuid.New()}
	spExec(t, ctx, tx, `INSERT INTO tenants (id, name, vat_number, business_type, structure, created_at, staff_password_signin)
	                    VALUES ($1, 'm16-51', $2, 'restaurant', 'multi', now() - $3::interval, $4)`, w.tenant, "VAT-M1651-"+w.tenant.String(), age, on)
	spExec(t, ctx, tx, `INSERT INTO locations (id, tenant_id, name) VALUES ($1, $2, 'm16-51 venue')`, w.venue, w.tenant)
	return w
}

// person adds an employee of this address and status, created age ago.
func (w spWorld) person(t *testing.T, ctx context.Context, tx pgx.Tx, email, status, age string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	spExec(t, ctx, tx, `INSERT INTO employees (id, tenant_id, location_id, full_name, email, status, created_at)
	                    VALUES ($1, $2, $3, 'Maria Borg', $4, $5, now() - $6::interval)`, id, w.tenant, w.venue, email, status, age)
	return id
}

// invite gives a person an invitation of an origin that dies after life (negative: already dead).
func (w spWorld) invite(t *testing.T, ctx context.Context, tx pgx.Tx, employee uuid.UUID, origin, life string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	spExec(t, ctx, tx, `INSERT INTO employee_invites (id, tenant_id, employee_id, code_hash, expires_at, origin)
	                    VALUES ($1, $2, $3, $4, now() + $5::interval, $6)`, id, w.tenant, employee, opRandHex(t), life, origin)
	return id
}

// admin adds an active panel account of this address.
func (w spWorld) admin(t *testing.T, ctx context.Context, tx pgx.Tx, email string) {
	t.Helper()
	spExec(t, ctx, tx, `INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role, status)
	                    VALUES ($1, $2, 'M16-51 Manager', $3, $4, 'manager', 'active')`, uuid.New(), w.tenant, email, fixtures.UnusablePasswordHash)
}

func spExec(t *testing.T, ctx context.Context, tx pgx.Tx, sql string, args ...any) {
	t.Helper()
	if _, err := tx.Exec(ctx, sql, args...); err != nil {
		t.Fatalf("%s: %v", strings.Fields(sql)[0]+" "+strings.Fields(sql)[2], err)
	}
}

// spEmail is a fresh address.
func spEmail() string { return "m1651-" + uuid.NewString() + "@example.test" }

// spAs runs fn as tappa_app in tenant's context (uuid.Nil: no context), inside a savepoint.
func spAs(t *testing.T, ctx context.Context, tx pgx.Tx, tenant uuid.UUID, fn func(sp pgx.Tx) error) error {
	t.Helper()
	return appDeviceWorld{}.asApp(t, ctx, tx, tenant, fn)
}

// spTargets calls the link request's resolver as tappa_app, without a tenant context.
func spTargets(t *testing.T, ctx context.Context, tx pgx.Tx, email string, tenants []uuid.UUID, all bool) []uuid.UUID {
	t.Helper()
	var out []uuid.UUID
	if err := spAs(t, ctx, tx, uuid.Nil, func(sp pgx.Tx) error {
		rows, err := sp.Query(ctx, `SELECT tenant_id, employee_id FROM resolve_staff_password_targets($1::citext, $2::uuid[], $3)`, email, tenants, all)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var tenant, employee uuid.UUID
			if err := rows.Scan(&tenant, &employee); err != nil {
				return err
			}
			out = append(out, employee)
		}
		return rows.Err()
	}); err != nil {
		t.Fatalf("resolve_staff_password_targets: %v", err)
	}
	return out
}

// spCandidates calls the sign-in's resolver as tappa_app; it returns the people (digests not kept).
func spCandidates(t *testing.T, ctx context.Context, tx pgx.Tx, email string, tenants []uuid.UUID) []uuid.UUID {
	t.Helper()
	var out []uuid.UUID
	if err := spAs(t, ctx, tx, uuid.Nil, func(sp pgx.Tx) error {
		rows, err := sp.Query(ctx, `SELECT employee_id, digest FROM resolve_staff_signin_candidates($1::citext, $2::uuid[], false)`, email, tenants)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var employee uuid.UUID
			var digest string
			if err := rows.Scan(&employee, &digest); err != nil {
				return err
			}
			if digest == "" {
				return errors.New("a candidate without a digest")
			}
			out = append(out, employee)
		}
		return rows.Err()
	}); err != nil {
		t.Fatalf("resolve_staff_signin_candidates: %v", err)
	}
	return out
}

// spQ runs fn with the product's queries as tappa_app in tenant's context.
func spQ(t *testing.T, ctx context.Context, tx pgx.Tx, tenant uuid.UUID, fn func(q *store.Queries) error) error {
	t.Helper()
	return spAs(t, ctx, tx, tenant, func(sp pgx.Tx) error { return fn(store.New(sp)) })
}

// spLink mints a link through the product's query and returns its id and token hash.
func spLink(t *testing.T, ctx context.Context, tx pgx.Tx, tenant, employee uuid.UUID) (uuid.UUID, string, error) {
	t.Helper()
	hash := opRandHex(t)
	var id uuid.UUID
	err := spQ(t, ctx, tx, tenant, func(q *store.Queries) error {
		row, e := q.CreateStaffPasswordLink(ctx, store.CreateStaffPasswordLinkParams{TokenHash: hash, TtlSeconds: 3600, TenantID: tenant, EmployeeID: employee})
		id = row.ID
		return e
	})
	return id, hash, err
}

// TestStaffPasswordsCatalog measures, in the live catalogue, the RLS five on both tables, tappa_app's
// reach column by column (no digest readable; UPDATE by column; DELETE under RLS; no TRUNCATE), that no
// role but tappa_app reaches the links and only tappa_resolver's four columns reach the passwords, and the
// two resolvers: tappa_resolver's, SECURITY DEFINER, EXECUTE to tappa_app alone.
func TestStaffPasswordsCatalog(t *testing.T) {
	ctx, tx := opTx(t)
	for _, table := range []string{"employee_passwords", "employee_password_links"} {
		var enabled, forced, notNull bool
		if err := tx.QueryRow(ctx, `SELECT c.relrowsecurity, c.relforcerowsecurity, a.attnotnull
		                              FROM pg_class c JOIN pg_attribute a ON a.attrelid = c.oid AND a.attname = 'tenant_id'
		                             WHERE c.oid = ('public.' || $1)::regclass`, table).Scan(&enabled, &forced, &notNull); err != nil {
			t.Fatal(err)
		}
		if !enabled || !forced || !notNull {
			t.Errorf("%s: ENABLE %v FORCE %v tenant_id NOT NULL %v; want all three", table, enabled, forced, notNull)
		}
		if n := opInt(t, ctx, tx, `SELECT count(*) FROM pg_policy WHERE polrelid = ('public.' || $1)::regclass`, table); n != 1 {
			t.Errorf("%s holds %d policies, want 1", table, n)
		}
		if n := opInt(t, ctx, tx, `SELECT count(*) FROM pg_index i JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = i.indkey[0]
		                            WHERE i.indrelid = ('public.' || $1)::regclass AND a.attname = 'tenant_id'`, table); n < 1 {
			t.Errorf("%s: no index leads with tenant_id", table)
		}
		var truncate bool
		if err := tx.QueryRow(ctx, `SELECT has_table_privilege('tappa_app', 'public.' || $1, 'TRUNCATE')`, table).Scan(&truncate); err != nil || truncate {
			t.Errorf("tappa_app may TRUNCATE %s (%v)", table, err)
		}
	}
	for _, c := range []struct{ table, priv, want string }{
		{"employee_passwords", "SELECT", "tenant_id,employee_id,set_email,set_at"},
		{"employee_passwords", "INSERT", "tenant_id,employee_id,digest,set_email"},
		{"employee_passwords", "UPDATE", "digest,set_email,set_at"},
		{"employee_password_links", "SELECT", "id,tenant_id,employee_id,token_hash,link_email,created_at,expires_at,used_at,revoked_at"},
		{"employee_password_links", "INSERT", "tenant_id,employee_id,token_hash,link_email,expires_at"},
		{"employee_password_links", "UPDATE", "used_at,revoked_at"},
	} {
		if got := opColumns(t, ctx, tx, "tappa_app", c.table, c.priv); got != c.want {
			t.Errorf("tappa_app %s on %s: %q, want %q", c.priv, c.table, got, c.want)
		}
	}
	if got := opColumns(t, ctx, tx, "tappa_resolver", "employee_passwords", "SELECT"); got != "tenant_id,employee_id,digest,set_email" {
		t.Errorf("tappa_resolver SELECT on employee_passwords: %q", got)
	}
	var reach []string
	rows, err := tx.Query(ctx, `
		SELECT r.rolname || ' ' || c.relname FROM pg_roles r CROSS JOIN pg_class c
		 WHERE c.oid IN ('public.employee_passwords'::regclass, 'public.employee_password_links'::regclass)
		   AND r.rolname NOT IN ('tappa_app', 'tappa_resolver') AND NOT r.rolsuper AND r.rolname !~ '^pg_'
		   AND (has_any_column_privilege(r.oid, c.oid, 'SELECT') OR has_any_column_privilege(r.oid, c.oid, 'INSERT')
		     OR has_any_column_privilege(r.oid, c.oid, 'UPDATE') OR has_table_privilege(r.oid, c.oid, 'DELETE'))
		UNION ALL
		SELECT 'tappa_resolver employee_password_links' WHERE has_any_column_privilege('tappa_resolver', 'public.employee_password_links', 'SELECT')`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		reach = append(reach, s)
	}
	rows.Close()
	if len(reach) > 0 {
		t.Errorf("roles reach the staff password tables that must not: %v", reach)
	}
	for _, fn := range []string{"resolve_staff_password_targets(citext,uuid[],boolean)", "resolve_staff_signin_candidates(citext,uuid[],boolean)"} {
		if n := opInt(t, ctx, tx, `SELECT count(*) FROM pg_proc p WHERE p.oid = ('public.' || $1)::regprocedure AND p.prosecdef
		                             AND pg_get_userbyid(p.proowner) = 'tappa_resolver'
		                             AND has_function_privilege('tappa_app', p.oid, 'EXECUTE')
		                             AND NOT has_function_privilege('public', p.oid, 'EXECUTE')
		                             AND p.proconfig @> ARRAY['search_path=pg_catalog, pg_temp']`, fn); n != 1 {
			t.Errorf("%s is not tappa_resolver's pinned SECURITY DEFINER with EXECUTE to tappa_app alone", fn)
		}
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM pg_indexes WHERE schemaname = 'public' AND indexname = 'employees_email_idx'`); n != 1 {
		t.Error("00120's employees_email_idx is not there")
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM pg_constraint WHERE conname = 'employee_invites_origin_known' AND convalidated`); n != 1 {
		t.Error("employee_invites_origin_known is not there, validated (00119)")
	}
}

// TestRLS_StaffPasswords_TenantIsolation is [H51-a]: B's context sees none of A's password or link rows
// with FILTERLESS reads (a WHERE tenant_id would make the 0 the filter's, not RLS's -- CLAUDE.md §6),
// updates and deletes none of them, and cannot insert one stamped with A's tenant: WITH CHECK refuses it, 42501. No
// context sees nothing. CONTROL: with RLS off B's bare read sees A's rows.
func TestRLS_StaffPasswords_TenantIsolation(t *testing.T) {
	ctx, tx := opTx(t)
	a := newSPWorld(t, ctx, tx, uuid.New(), "1 day", true)
	b := newSPWorld(t, ctx, tx, uuid.New(), "1 day", true)
	email := spEmail()
	personA := a.person(t, ctx, tx, email, "active", "1 day")
	personB := b.person(t, ctx, tx, spEmail(), "active", "1 day")
	linkA, _, err := spLink(t, ctx, tx, a.tenant, personA)
	if err != nil {
		t.Fatalf("A's link: %v", err)
	}
	if err := spQ(t, ctx, tx, a.tenant, func(q *store.Queries) error {
		_, e := q.InsertEmployeePassword(ctx, store.InsertEmployeePasswordParams{Digest: fixtures.UnusablePasswordHash, TenantID: a.tenant, EmployeeID: personA, LinkID: linkA})
		return e
	}); err != nil {
		t.Fatalf("A's password: %v", err)
	}
	count := func(tenant uuid.UUID, sql string) int64 {
		t.Helper()
		var n int64
		if err := spAs(t, ctx, tx, tenant, func(sp pgx.Tx) error { return sp.QueryRow(ctx, sql).Scan(&n) }); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		return n
	}
	for _, table := range []string{"employee_passwords", "employee_password_links"} {
		sql := `SELECT count(*) FROM ` + table
		if n := count(b.tenant, sql); n != 0 {
			t.Fatalf("B's context reads %d of A's %s rows, want 0", n, table)
		}
		if n := count(a.tenant, sql); n != 1 {
			t.Fatalf("POSITIVE CONTROL: A's context reads %d of its %s rows, want 1", n, table)
		}
		if n := count(uuid.Nil, sql); n != 0 {
			t.Fatalf("no context reads %d %s rows, want 0", n, table)
		}
	}
	for _, sql := range []string{
		`WITH u AS (UPDATE employee_passwords SET set_at = now() RETURNING 1) SELECT count(*) FROM u`,
		`WITH u AS (UPDATE employee_password_links SET revoked_at = now() RETURNING 1) SELECT count(*) FROM u`,
		`WITH d AS (DELETE FROM employee_passwords RETURNING 1) SELECT count(*) FROM d`,
		`WITH d AS (DELETE FROM employee_password_links RETURNING 1) SELECT count(*) FROM d`,
	} {
		if n := count(b.tenant, sql); n != 0 {
			t.Fatalf("B's context: %q touched %d of A's rows, want 0", sql, n)
		}
	}
	opWant(t, spAs(t, ctx, tx, b.tenant, func(sp pgx.Tx) error {
		_, err := sp.Exec(ctx, `INSERT INTO employee_password_links (tenant_id, employee_id, token_hash, link_email, expires_at)
		                        VALUES ($1, $2, $3, 'x@example.test', now() + interval '10 minutes')`, a.tenant, personA, opRandHex(t))
		return err
	}), sqlstateInsufficientPrivi, "B inserting a link stamped with A's tenant")
	opWant(t, spAs(t, ctx, tx, b.tenant, func(sp pgx.Tx) error {
		_, err := sp.Exec(ctx, `INSERT INTO employee_passwords (tenant_id, employee_id, digest, set_email) VALUES ($1, $2, $3, 'x@example.test')`,
			a.tenant, personA, fixtures.UnusablePasswordHash)
		return err
	}), sqlstateInsufficientPrivi, "B inserting a password stamped with A's tenant")
	linkB, _, err := spLink(t, ctx, tx, b.tenant, personB)
	if err != nil {
		t.Fatalf("B's link: %v", err)
	}
	if err := spQ(t, ctx, tx, b.tenant, func(q *store.Queries) error {
		n, e := q.InsertEmployeePassword(ctx, store.InsertEmployeePasswordParams{Digest: fixtures.UnusablePasswordHash, TenantID: b.tenant, EmployeeID: personB, LinkID: linkB})
		if e == nil && n != 1 {
			e = errors.New("no row")
		}
		return e
	}); err != nil {
		t.Fatalf("POSITIVE CONTROL: B's own password: %v", err)
	}
	// B naming A's link (a guessed id) writes nothing: the link is read under B's RLS context.
	if err := spQ(t, ctx, tx, b.tenant, func(q *store.Queries) error {
		n, e := q.UpdateEmployeePassword(ctx, store.UpdateEmployeePasswordParams{Digest: fixtures.UnusablePasswordHash, TenantID: b.tenant, EmployeeID: personB, LinkID: linkA})
		if e == nil && n != 0 {
			e = errors.New("B's password rebound through A's link")
		}
		return e
	}); err != nil {
		t.Fatal(err)
	}

	sp, err := tx.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{`ALTER TABLE employee_password_links NO FORCE ROW LEVEL SECURITY`, `ALTER TABLE employee_password_links DISABLE ROW LEVEL SECURITY`} {
		if _, err := sp.Exec(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	var n int64
	if err := spAs(t, ctx, sp, b.tenant, func(as pgx.Tx) error {
		return as.QueryRow(ctx, `SELECT count(*) FROM employee_password_links`).Scan(&n)
	}); err != nil {
		t.Fatal(err)
	}
	if n < 1 {
		t.Fatalf("CONTROL: with RLS off B's bare read sees %d links, want A's -- the probe is not reaching the rows", n)
	}
	if err := sp.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
}

// TestStaffPasswordTargets_H51c_AnAddressThatMatchesNobody is [H51-c]: an address no employee of a listed
// business carries resolves to nothing -- and citext's equality decides, so a case variant of a real one
// still matches (the resolver names public's operator; text's would not).
func TestStaffPasswordTargets_H51c_AnAddressThatMatchesNobody(t *testing.T) {
	ctx, tx := opTx(t)
	w := newSPWorld(t, ctx, tx, uuid.New(), "1 day", true)
	email := spEmail()
	person := w.person(t, ctx, tx, email, "active", "1 day")
	tenants := []uuid.UUID{w.tenant}
	if got := spTargets(t, ctx, tx, spEmail(), tenants, false); len(got) != 0 {
		t.Fatalf("an unknown address resolves to %d people", len(got))
	}
	if got := spTargets(t, ctx, tx, strings.ToUpper(email), tenants, false); !slices.Equal(got, []uuid.UUID{person}) {
		t.Fatalf("POSITIVE CONTROL: the address in capitals resolves to %v, want the person (citext)", got)
	}
	if got := spTargets(t, ctx, tx, email, nil, false); len(got) != 0 {
		t.Fatalf("an empty list resolves to %d people, want none", len(got))
	}
	if got := spTargets(t, ctx, tx, email, nil, true); !slices.Contains(got, person) {
		t.Fatalf("`*` does not resolve the person: %v", got)
	}
}

// TestStaffPasswordTargets_H51f_NothingForAPersonWhoMayNotHaveOne is [H51-f]: a deactivated person, a
// suspended business, a business whose switch is off, a business outside the list, an address that is an
// active panel administrator's in that business, and a person whose app sign-in is revoked -- the resolver
// names none of them (so nothing is sent), and the in-business re-read (GetStaffPasswordTarget) agrees.
func TestStaffPasswordTargets_H51f_NothingForAPersonWhoMayNotHaveOne(t *testing.T) {
	ctx, tx := opTx(t)
	for _, c := range []struct {
		name  string
		setup func(w spWorld, email string, person uuid.UUID) []uuid.UUID
	}{
		{"deactivated", func(w spWorld, _ string, p uuid.UUID) []uuid.UUID {
			spExec(t, ctx, tx, `UPDATE employees SET status = 'deactivated', deactivated_at = now() WHERE id = $1`, p)
			return []uuid.UUID{w.tenant}
		}},
		{"suspended", func(w spWorld, _ string, _ uuid.UUID) []uuid.UUID {
			spExec(t, ctx, tx, `UPDATE tenants SET suspended_at = now(), suspension_reason = 'non_payment' WHERE id = $1`, w.tenant)
			return []uuid.UUID{w.tenant}
		}},
		{"switch off", func(w spWorld, _ string, _ uuid.UUID) []uuid.UUID {
			spExec(t, ctx, tx, `UPDATE tenants SET staff_password_signin = false WHERE id = $1`, w.tenant)
			return []uuid.UUID{w.tenant}
		}},
		{"not in the list", func(_ spWorld, _ string, _ uuid.UUID) []uuid.UUID { return []uuid.UUID{uuid.New()} }},
		{"an administrator's address", func(w spWorld, email string, _ uuid.UUID) []uuid.UUID {
			w.admin(t, ctx, tx, strings.ToUpper(email))
			return []uuid.UUID{w.tenant}
		}},
		{"app sign-in revoked", func(w spWorld, _ string, p uuid.UUID) []uuid.UUID {
			spExec(t, ctx, tx, `UPDATE employees SET app_signin_revoked_at = now() WHERE id = $1`, p)
			return []uuid.UUID{w.tenant}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			sp, err := tx.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := sp.Rollback(ctx); err != nil {
					t.Fatal(err)
				}
			}()
			w := newSPWorld(t, ctx, sp, uuid.New(), "1 day", true)
			email := spEmail()
			person := w.person(t, ctx, sp, email, "active", "1 day")
			if got := spTargets(t, ctx, sp, email, []uuid.UUID{w.tenant}, false); len(got) != 1 {
				t.Fatalf("PREMISE: before the change the person resolves (%d)", len(got))
			}
			tenants := c.setup(w, email, person)
			if got := spTargets(t, ctx, sp, email, tenants, false); len(got) != 0 {
				t.Fatalf("%s: the resolver names %d people, want none", c.name, len(got))
			}
			if c.name == "not in the list" {
				return
			}
			err = spQ(t, ctx, sp, w.tenant, func(q *store.Queries) error {
				_, e := q.GetStaffPasswordTarget(ctx, store.GetStaffPasswordTargetParams{TenantID: w.tenant, EmployeeID: person, Email: email})
				return e
			})
			if !errors.Is(err, pgx.ErrNoRows) {
				t.Fatalf("%s: the in-business re-read answered %v, want no row", c.name, err)
			}
		})
	}
}

// TestStaffPasswordTargets_H51g_AnInvitedPersonWithTheEmployersLiveInvitation is [H51-g], Q59 (b): an
// invited person resolves only while they hold a live invitation of the EMPLOYER -- not with none, an
// expired, a spent or a cancelled one, nor with a password sign-in's own invitation.
func TestStaffPasswordTargets_H51g_AnInvitedPersonWithTheEmployersLiveInvitation(t *testing.T) {
	ctx, tx := opTx(t)
	for _, c := range []struct {
		name  string
		setup func(w spWorld, p uuid.UUID)
		want  bool
	}{
		{"no invitation", func(spWorld, uuid.UUID) {}, false},
		{"a live employer invitation", func(w spWorld, p uuid.UUID) { w.invite(t, ctx, tx, p, "employer", "7 days") }, true},
		{"an expired one", func(w spWorld, p uuid.UUID) { w.invite(t, ctx, tx, p, "employer", "-1 minute") }, false},
		{"a spent one", func(w spWorld, p uuid.UUID) {
			id := w.invite(t, ctx, tx, p, "employer", "7 days")
			spExec(t, ctx, tx, `UPDATE employee_invites SET used_at = now() WHERE id = $1`, id)
		}, false},
		{"a cancelled one", func(w spWorld, p uuid.UUID) {
			id := w.invite(t, ctx, tx, p, "employer", "7 days")
			spExec(t, ctx, tx, `UPDATE employee_invites SET cancelled_at = now() WHERE id = $1`, id)
		}, false},
		{"a password sign-in's invitation", func(w spWorld, p uuid.UUID) { w.invite(t, ctx, tx, p, "password", "1 day") }, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			sp, err := tx.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := sp.Rollback(ctx); err != nil {
					t.Fatal(err)
				}
			}()
			w := newSPWorld(t, ctx, sp, uuid.New(), "1 day", true)
			email := spEmail()
			person := w.person(t, ctx, sp, email, "invited", "1 day")
			c.setup(w, person)
			got := spTargets(t, ctx, sp, email, []uuid.UUID{w.tenant}, false)
			if (len(got) == 1) != c.want {
				t.Fatalf("%s: %d people resolve, want resolved=%v", c.name, len(got), c.want)
			}
		})
	}
}

// TestStaffPasswordTargets_H51l_TheOldestBusinessIsNeverPushedOut is [H51-l], K = 3: an attacker opens
// four new businesses holding the victim's address on ACTIVE rows; the victim's one real business is
// older and has them INVITED with the employer's live invitation (Q59 (b)). The window of three holds
// the real business -- first. The same with three OLDER businesses where the address is an active panel
// administrator's: excluded before the LIMIT, they take no place. The tenant ids are chosen so the two
// broken orders named by the card -- ORDER BY tenant_id, and active rows first -- each push the real
// business out (the real one has the largest id; the attackers' rows are active), so either mutant is red.
func TestStaffPasswordTargets_H51l_TheOldestBusinessIsNeverPushedOut(t *testing.T) {
	ctx, tx := opTx(t)
	id := func(n byte) uuid.UUID {
		var u uuid.UUID
		u[0] = n
		u[15] = 1
		u[6], u[8] = 0x40, 0x80
		return u
	}
	email := spEmail()
	real := newSPWorld(t, ctx, tx, id(0xff), "400 days", true)
	victim := real.person(t, ctx, tx, email, "invited", "300 days")
	real.invite(t, ctx, tx, victim, "employer", "7 days")
	tenants := []uuid.UUID{real.tenant}
	for i := byte(1); i <= 4; i++ {
		w := newSPWorld(t, ctx, tx, id(i), "1 hour", true)
		w.person(t, ctx, tx, email, "active", "1 hour")
		tenants = append(tenants, w.tenant)
	}
	got := spTargets(t, ctx, tx, email, tenants, false)
	if len(got) != 3 || got[0] != victim {
		t.Fatalf("four new attacker businesses and one real one: the window is %d people with the victim at %d; want 3, the victim first",
			len(got), slices.Index(got, victim))
	}
	for i := byte(5); i <= 7; i++ {
		w := newSPWorld(t, ctx, tx, id(i), "900 days", true)
		w.person(t, ctx, tx, email, "active", "800 days")
		w.admin(t, ctx, tx, email)
		tenants = append(tenants, w.tenant)
	}
	got = spTargets(t, ctx, tx, email, tenants, false)
	if len(got) != 3 || got[0] != victim {
		t.Fatalf("with three older administrator-address businesses too: victim at %d of %d; want first of 3", slices.Index(got, victim), len(got))
	}
	if got := spTargets(t, ctx, tx, email, nil, true); len(got) != 3 || got[0] != victim {
		t.Fatalf("with `*`: victim at %d of %d; want first of 3", slices.Index(got, victim), len(got))
	}
}

// TestStaffPasswordLinks_H51d_ALiveLinkStopsANewOne is [H51-d]: while a person holds a live link,
// HasLiveStaffPasswordLink says so (the request then sends nothing) and a second live link cannot exist
// (23505 on the one-live index); the link goes to the address the business stores, in its spelling.
func TestStaffPasswordLinks_H51d_ALiveLinkStopsANewOne(t *testing.T) {
	ctx, tx := opTx(t)
	w := newSPWorld(t, ctx, tx, uuid.New(), "1 day", true)
	email := spEmail()
	person := w.person(t, ctx, tx, email, "active", "1 day")
	live := func() bool {
		t.Helper()
		var v bool
		if err := spQ(t, ctx, tx, w.tenant, func(q *store.Queries) error {
			var e error
			v, e = q.HasLiveStaffPasswordLink(ctx, store.HasLiveStaffPasswordLinkParams{TenantID: w.tenant, EmployeeID: person})
			return e
		}); err != nil {
			t.Fatal(err)
		}
		return v
	}
	if live() {
		t.Fatal("PREMISE: a live link before any was minted")
	}
	if _, _, err := spLink(t, ctx, tx, w.tenant, person); err != nil {
		t.Fatalf("the first link: %v", err)
	}
	if !live() {
		t.Fatal("HasLiveStaffPasswordLink does not see the live link")
	}
	_, _, err := spLink(t, ctx, tx, w.tenant, person)
	opWant(t, err, sqlstateUniqueViolation, "a second live link of one person")
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM employee_password_links WHERE employee_id = $1 AND link_email::text = $2`, person, email); n != 1 {
		t.Fatalf("%d links to the stored address, want 1", n)
	}
}

// TestStaffPasswordLinks_H51p_AnExpiredLiveLinkDoesNotBlock is [H51-p]: a link that expired without being
// spent or revoked still holds the one-live index; RevokeExpiredStaffPasswordLinks -- the mint's first
// step -- revokes it, and the new link is minted. A live link is not touched by that step.
func TestStaffPasswordLinks_H51p_AnExpiredLiveLinkDoesNotBlock(t *testing.T) {
	ctx, tx := opTx(t)
	w := newSPWorld(t, ctx, tx, uuid.New(), "1 day", true)
	email := spEmail()
	person := w.person(t, ctx, tx, email, "active", "1 day")
	spExec(t, ctx, tx, `INSERT INTO employee_password_links (tenant_id, employee_id, token_hash, link_email, created_at, expires_at)
	                    VALUES ($1, $2, $3, $4, now() - interval '2 hours', now() - interval '1 hour')`, w.tenant, person, opRandHex(t), email)
	_, _, err := spLink(t, ctx, tx, w.tenant, person)
	opWant(t, err, sqlstateUniqueViolation, "PREMISE: the expired live link holds the index")
	var revoked int64
	if err := spQ(t, ctx, tx, w.tenant, func(q *store.Queries) error {
		var e error
		revoked, e = q.RevokeExpiredStaffPasswordLinks(ctx, store.RevokeExpiredStaffPasswordLinksParams{TenantID: w.tenant, EmployeeID: person})
		return e
	}); err != nil || revoked != 1 {
		t.Fatalf("the expired link: %d revoked (%v), want 1", revoked, err)
	}
	if _, _, err := spLink(t, ctx, tx, w.tenant, person); err != nil {
		t.Fatalf("the new link after the expired one was revoked: %v", err)
	}
	if err := spQ(t, ctx, tx, w.tenant, func(q *store.Queries) error {
		var e error
		revoked, e = q.RevokeExpiredStaffPasswordLinks(ctx, store.RevokeExpiredStaffPasswordLinksParams{TenantID: w.tenant, EmployeeID: person})
		return e
	}); err != nil || revoked != 0 {
		t.Fatalf("the live link: %d revoked (%v), want 0", revoked, err)
	}
}

// TestStaffPasswordSet_H51m_OnlyAPasswordSignInsInvitationsAreCancelled is [H51-m]: setting a password
// cancels the person's pending invitations a password sign-in issued (origin 'password') and leaves the
// employer's invitations alone; and the link is spent once.
func TestStaffPasswordSet_H51m_OnlyAPasswordSignInsInvitationsAreCancelled(t *testing.T) {
	ctx, tx := opTx(t)
	w := newSPWorld(t, ctx, tx, uuid.New(), "1 day", true)
	email := spEmail()
	person := w.person(t, ctx, tx, email, "active", "1 day")
	byPassword := w.invite(t, ctx, tx, person, "password", "1 day")
	byEmployer := w.invite(t, ctx, tx, person, "employer", "7 days")
	link, hash, err := spLink(t, ctx, tx, w.tenant, person)
	if err != nil {
		t.Fatal(err)
	}
	var cancelled []uuid.UUID
	if err := spQ(t, ctx, tx, w.tenant, func(q *store.Queries) error {
		row, e := q.GetStaffPasswordLinkForUse(ctx, store.GetStaffPasswordLinkForUseParams{TenantID: w.tenant, TokenHash: hash})
		if e != nil {
			return e
		}
		if row.ID != link || !row.Live || !row.AddressHolds || !row.PersonAllowed {
			return errors.New("the link does not read as usable")
		}
		if _, e = q.UseStaffPasswordLink(ctx, store.UseStaffPasswordLinkParams{TenantID: w.tenant, ID: link}); e != nil {
			return e
		}
		if n, e := q.InsertEmployeePassword(ctx, store.InsertEmployeePasswordParams{Digest: fixtures.UnusablePasswordHash, TenantID: w.tenant, EmployeeID: person, LinkID: link}); e != nil || n != 1 {
			return errors.Join(e, errors.New("the password row"))
		}
		cancelled, e = q.CancelPendingPasswordInvitesForEmployee(ctx, store.CancelPendingPasswordInvitesForEmployeeParams{TenantID: w.tenant, EmployeeID: person})
		return e
	}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cancelled, []uuid.UUID{byPassword}) {
		t.Fatalf("cancelled %v, want only the password sign-in's invitation", cancelled)
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM employee_invites WHERE id = $1 AND cancelled_at IS NULL`, byEmployer); n != 1 {
		t.Fatal("the employer's invitation was touched")
	}
	err = spQ(t, ctx, tx, w.tenant, func(q *store.Queries) error {
		_, e := q.UseStaffPasswordLink(ctx, store.UseStaffPasswordLinkParams{TenantID: w.tenant, ID: link})
		return e
	})
	if !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("a spent link spent again: %v, want no row", err)
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM employee_passwords WHERE employee_id = $1 AND set_email::text = $2`, person, email); n != 1 {
		t.Fatal("the password row does not carry the address it was set for")
	}
}

// TestStaffPasswordAddress_H51n_ChangingTheAddressKillsThePasswordAndTheLink is [H51-n]: once a person's
// address changes -- by the panel's and the API's one statement (SetEmployeeEmail) or by any other hand
// (an owner's UPDATE stands for an import) -- the sign-in's resolver finds no candidate for the old
// address or the new one (the password belongs to the address it was set for: the 401 of M16-52), and a
// link minted to the old address reads as not holding (it cannot be spent).
func TestStaffPasswordAddress_H51n_ChangingTheAddressKillsThePasswordAndTheLink(t *testing.T) {
	ctx, tx := opTx(t)
	for _, path := range []string{"SetEmployeeEmail", "another hand"} {
		t.Run(path, func(t *testing.T) {
			sp, err := tx.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := sp.Rollback(ctx); err != nil {
					t.Fatal(err)
				}
			}()
			w := newSPWorld(t, ctx, sp, uuid.New(), "1 day", true)
			old, fresh := spEmail(), spEmail()
			person := w.person(t, ctx, sp, old, "active", "1 day")
			link, hash, err := spLink(t, ctx, sp, w.tenant, person)
			if err != nil {
				t.Fatal(err)
			}
			if err := spQ(t, ctx, sp, w.tenant, func(q *store.Queries) error {
				_, e := q.InsertEmployeePassword(ctx, store.InsertEmployeePasswordParams{Digest: fixtures.UnusablePasswordHash, TenantID: w.tenant, EmployeeID: person, LinkID: link})
				return e
			}); err != nil {
				t.Fatal(err)
			}
			tenants := []uuid.UUID{w.tenant}
			if got := spCandidates(t, ctx, sp, old, tenants); !slices.Equal(got, []uuid.UUID{person}) {
				t.Fatalf("PREMISE: before the change the person is a candidate: %v", got)
			}
			switch path {
			case "SetEmployeeEmail":
				if err := spQ(t, ctx, sp, w.tenant, func(q *store.Queries) error {
					_, e := q.SetEmployeeEmail(ctx, store.SetEmployeeEmailParams{Email: &fresh, TenantID: w.tenant, ID: person})
					return e
				}); err != nil {
					t.Fatal(err)
				}
			default:
				spExec(t, ctx, sp, `UPDATE employees SET email = $2 WHERE id = $1`, person, fresh)
			}
			if got := spCandidates(t, ctx, sp, old, tenants); len(got) != 0 {
				t.Fatalf("the old address is still a candidate: %v", got)
			}
			if got := spCandidates(t, ctx, sp, fresh, tenants); len(got) != 0 {
				t.Fatalf("the new address is a candidate with the old address's password: %v", got)
			}
			var holds bool
			if err := spQ(t, ctx, sp, w.tenant, func(q *store.Queries) error {
				row, e := q.GetStaffPasswordLinkForUse(ctx, store.GetStaffPasswordLinkForUseParams{TenantID: w.tenant, TokenHash: hash})
				holds = row.AddressHolds
				return e
			}); err != nil {
				t.Fatal(err)
			}
			if holds {
				t.Fatal("a link minted to the old address still holds")
			}
		})
	}
}

// TestStaffPasswordAddress_TheRaceBindsThePasswordToTheLinksAddress pins the security lens's [B2-H2]: the
// address changes AFTER GetStaffPasswordLinkForUse read the link as holding and BEFORE the password is
// written (READ COMMITTED lets another transaction's change land between the two statements; here it is
// the same transaction's UPDATE, which every later statement sees just the same). The password row is
// bound to the address the LINK went to -- for the first password (Insert) and over an old one (Update)
// -- so the sign-in's resolver finds the person under neither the new address nor the old: a dead password,
// never one that signs in with an address the link never reached.
func TestStaffPasswordAddress_TheRaceBindsThePasswordToTheLinksAddress(t *testing.T) {
	ctx, tx := opTx(t)
	for _, path := range []string{"first password", "over an old one"} {
		t.Run(path, func(t *testing.T) {
			sp, err := tx.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := sp.Rollback(ctx); err != nil {
					t.Fatal(err)
				}
			}()
			w := newSPWorld(t, ctx, sp, uuid.New(), "1 day", true)
			old, fresh := spEmail(), spEmail()
			person := w.person(t, ctx, sp, old, "active", "1 day")
			if path == "over an old one" {
				first, _, err := spLink(t, ctx, sp, w.tenant, person)
				if err != nil {
					t.Fatal(err)
				}
				if err := spQ(t, ctx, sp, w.tenant, func(q *store.Queries) error {
					if _, e := q.UseStaffPasswordLink(ctx, store.UseStaffPasswordLinkParams{TenantID: w.tenant, ID: first}); e != nil {
						return e
					}
					n, e := q.InsertEmployeePassword(ctx, store.InsertEmployeePasswordParams{Digest: fixtures.UnusablePasswordHash, TenantID: w.tenant, EmployeeID: person, LinkID: first})
					if e == nil && n != 1 {
						e = errors.New("PREMISE: the old password was not written")
					}
					return e
				}); err != nil {
					t.Fatal(err)
				}
			}
			link, hash, err := spLink(t, ctx, sp, w.tenant, person)
			if err != nil {
				t.Fatal(err)
			}
			var written int64
			if err := spQ(t, ctx, sp, w.tenant, func(q *store.Queries) error {
				row, e := q.GetStaffPasswordLinkForUse(ctx, store.GetStaffPasswordLinkForUseParams{TenantID: w.tenant, TokenHash: hash})
				if e != nil {
					return e
				}
				if !row.Live || !row.AddressHolds || !row.PersonAllowed {
					return errors.New("PREMISE: the link does not read as usable")
				}
				if _, e = q.UseStaffPasswordLink(ctx, store.UseStaffPasswordLinkParams{TenantID: w.tenant, ID: link}); e != nil {
					return e
				}
				// The race: the address changes between the check and the write (SetEmployeeEmail is the
				// panel's and the API's one statement).
				if _, e = q.SetEmployeeEmail(ctx, store.SetEmployeeEmailParams{Email: &fresh, TenantID: w.tenant, ID: person}); e != nil {
					return e
				}
				// SetPassword's own two statements, in its order.
				if written, e = q.UpdateEmployeePassword(ctx, store.UpdateEmployeePasswordParams{Digest: fixtures.UnusablePasswordHash, TenantID: w.tenant, EmployeeID: person, LinkID: link}); e != nil {
					return e
				}
				if written == 0 {
					written, e = q.InsertEmployeePassword(ctx, store.InsertEmployeePasswordParams{Digest: fixtures.UnusablePasswordHash, TenantID: w.tenant, EmployeeID: person, LinkID: link})
				}
				return e
			}); err != nil {
				t.Fatal(err)
			}
			if written != 1 {
				t.Fatalf("the password: %d rows written, want 1", written)
			}
			if n := opInt(t, ctx, sp, `SELECT count(*) FROM employee_passwords WHERE employee_id = $1 AND set_email::text = $2`, person, old); n != 1 {
				t.Fatal("the password is not bound to the address the link went to")
			}
			if n := opInt(t, ctx, sp, `SELECT count(*) FROM employee_passwords WHERE employee_id = $1 AND set_email::text = $2`, person, fresh); n != 0 {
				t.Fatal("the password is bound to the address that arrived after the link")
			}
			tenants := []uuid.UUID{w.tenant}
			if got := spCandidates(t, ctx, sp, fresh, tenants); len(got) != 0 {
				t.Fatalf("the password signs in with the new address: %v", got)
			}
			if got := spCandidates(t, ctx, sp, old, tenants); len(got) != 0 {
				t.Fatalf("the password signs in with the old address after it changed: %v", got)
			}
		})
	}
}

// TestStaffPasswordLinks_AWithdrawnLinkGivesItsBudgetBack pins the security lens's LOW finding: a link that
// could not be handed to its sender is withdrawn by DELETING it, so it no longer counts against the
// person's or the business's link budget and a new link can be minted at once; a spent link is never
// withdrawn.
func TestStaffPasswordLinks_AWithdrawnLinkGivesItsBudgetBack(t *testing.T) {
	ctx, tx := opTx(t)
	w := newSPWorld(t, ctx, tx, uuid.New(), "1 day", true)
	person := w.person(t, ctx, tx, spEmail(), "active", "1 day")
	link, _, err := spLink(t, ctx, tx, w.tenant, person)
	if err != nil {
		t.Fatal(err)
	}
	budgets := func() (forPerson, forTenant int32) {
		t.Helper()
		if err := spQ(t, ctx, tx, w.tenant, func(q *store.Queries) error {
			p, e := q.CountStaffPasswordLinksForEmployee(ctx, store.CountStaffPasswordLinksForEmployeeParams{TenantID: w.tenant, EmployeeID: person})
			if e != nil {
				return e
			}
			b, e := q.CountStaffPasswordLinksForTenant(ctx, w.tenant)
			forPerson, forTenant = p.LastHour, b.LastHour
			return e
		}); err != nil {
			t.Fatal(err)
		}
		return forPerson, forTenant
	}
	if p, b := budgets(); p != 1 || b != 1 {
		t.Fatalf("PREMISE: the minted link counts %d/%d, want 1/1", p, b)
	}
	var withdrawn int64
	if err := spQ(t, ctx, tx, w.tenant, func(q *store.Queries) error {
		var e error
		withdrawn, e = q.WithdrawStaffPasswordLink(ctx, store.WithdrawStaffPasswordLinkParams{TenantID: w.tenant, ID: link})
		return e
	}); err != nil || withdrawn != 1 {
		t.Fatalf("withdraw: %d (%v), want 1", withdrawn, err)
	}
	if p, b := budgets(); p != 0 || b != 0 {
		t.Fatalf("the withdrawn link still counts %d/%d against the budgets, want 0/0", p, b)
	}
	spent, _, err := spLink(t, ctx, tx, w.tenant, person)
	if err != nil {
		t.Fatalf("a new link right after the withdrawn one: %v", err)
	}
	if err := spQ(t, ctx, tx, w.tenant, func(q *store.Queries) error {
		if _, e := q.UseStaffPasswordLink(ctx, store.UseStaffPasswordLinkParams{TenantID: w.tenant, ID: spent}); e != nil {
			return e
		}
		withdrawn, err = q.WithdrawStaffPasswordLink(ctx, store.WithdrawStaffPasswordLinkParams{TenantID: w.tenant, ID: spent})
		return err
	}); err != nil || withdrawn != 0 {
		t.Fatalf("withdrawing a spent link: %d (%v), want 0", withdrawn, err)
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM employee_password_links WHERE id = $1`, spent); n != 1 {
		t.Fatal("the spent link is gone")
	}
}

// TestStaffPasswords00118_H51j_DownRefusesWhileItHoldsSomething is [H51-j]: with a password row, a link
// row, a password sign-in's invitation or a revoked app sign-in, the Down refuses (55000, naming 00118)
// and changes nothing; with none (set aside inside the transaction) it takes the tables, the functions,
// the three columns and the grants away -- tappa_resolver's 00009 / 00011 / 00051 columns stay -- taking no
// strong lock outside the five tables it names; and [H51-i]: on that database the invitation resolver,
// the API key resolver and the OAuth token resolver still return their rows. The Up builds it again.
func TestStaffPasswords00118_H51j_DownRefusesWhileItHoldsSomething(t *testing.T) {
	ctx, tx := opTx(t)
	up, down := opMigrationSections(t, op00118File)
	tables := downTables(down)
	slices.Sort(tables)
	if tables = slices.Compact(tables); !slices.Equal(tables, spDownTables) {
		t.Fatalf("PREMISE: downTables reads %v in 00118's Down, want %v", tables, spDownTables)
	}
	lockForDowns(t, ctx, tx, spDownTables)
	opRunSection(t, ctx, tx, staffPasswordsSetAsideSQL, "set the committed rows aside")
	objects := `SELECT (SELECT count(*) FROM pg_class WHERE relname IN ('employee_passwords', 'employee_password_links') AND relnamespace = 'public'::regnamespace)
	                 + (SELECT count(*) FROM pg_proc WHERE proname IN ('resolve_staff_password_targets', 'resolve_staff_signin_candidates'))
	                 + (SELECT count(*) FROM pg_attribute WHERE NOT attisdropped AND ((attrelid = 'public.employees'::regclass AND attname = 'app_signin_revoked_at')
	                      OR (attrelid = 'public.employee_invites'::regclass AND attname = 'origin')
	                      OR (attrelid = 'public.tenants'::regclass AND attname = 'staff_password_signin')))`
	if n := opInt(t, ctx, tx, objects); n != 7 {
		t.Fatalf("%d of 00118's seven objects at HEAD", n)
	}
	w := newSPWorld(t, ctx, tx, uuid.New(), "1 day", true)
	email := spEmail()
	person := w.person(t, ctx, tx, email, "active", "1 day")
	for _, c := range []struct{ what, sql string }{
		{"a password", `INSERT INTO employee_passwords (tenant_id, employee_id, digest, set_email) VALUES ($1, $2, '` + fixtures.UnusablePasswordHash + `', 'x@example.test')`},
		{"a link", `INSERT INTO employee_password_links (tenant_id, employee_id, token_hash, link_email, expires_at) VALUES ($1, $2, '` + opRandHex(t) + `', 'x@example.test', now() + interval '1 hour')`},
		{"a password sign-in's invitation", `INSERT INTO employee_invites (tenant_id, employee_id, code_hash, expires_at, origin) VALUES ($1, $2, '` + opRandHex(t) + `', now() + interval '1 day', 'password')`},
		{"a revoked app sign-in", `UPDATE employees SET app_signin_revoked_at = now() WHERE tenant_id = $1 AND id = $2`},
	} {
		t.Run(c.what, func(t *testing.T) {
			sp, err := tx.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := sp.Rollback(ctx); err != nil {
					t.Fatal(err)
				}
			}()
			spExec(t, ctx, sp, c.sql, w.tenant, person)
			err = holdingTryDown(t, ctx, sp, down)
			opWant(t, err, sqlstatePrerequisiteState, "00118's Down over "+c.what)
			if _, msg := opCode(err); !strings.Contains(msg, "migration 00118 Down") {
				t.Fatalf("the refusal does not name 00118's Down: %q", msg)
			}
			if n := opInt(t, ctx, sp, objects); n != 7 {
				t.Fatalf("the refused Down changed something: %d objects", n)
			}
		})
	}

	// [H51-i]'s fixtures: an invitation, an API key and an OAuth token, each with a known hash.
	world := newOAuthWorld(t, ctx, tx)
	inviteHash, keyHash, tokenHash := opRandHex(t), opRandHex(t), opRandHex(t)
	spExec(t, ctx, tx, `INSERT INTO employee_invites (tenant_id, employee_id, code_hash, expires_at) VALUES ($1, $2, $3, now() + interval '1 day')`,
		w.tenant, person, inviteHash)
	world.addKey(t, ctx, tx, "M16-51 key", keyHash)
	if err := oauthAs(t, ctx, tx, world.tenant, func(q *store.Queries, _ pgx.Tx) error {
		g, err := q.InsertOAuthGrant(ctx, store.InsertOAuthGrantParams{TenantID: world.tenant, ClientID: world.client, Scopes: []string{"timesheets:read"}, CreatedBy: world.owner})
		if err != nil {
			return err
		}
		_, err = q.InsertOAuthToken(ctx, store.InsertOAuthTokenParams{TenantID: world.tenant, GrantID: g.ID, Kind: "access", TokenHash: tokenHash, Scopes: []string{"timesheets:read"}})
		return err
	}); err != nil {
		t.Fatalf("an OAuth token: %v", err)
	}

	opRunSection(t, ctx, tx, down, "00118 Down")
	if n := opInt(t, ctx, tx, objects); n != 0 {
		t.Fatalf("%d of 00118's objects survive the Down", n)
	}
	if extra := strongTableLocksOutside(t, ctx, tx, spDownTables); len(extra) > 0 {
		t.Errorf("00118's Down took a strong lock on %v, outside the five it names", extra)
	}
	for _, c := range []struct{ table, want string }{
		{"tenants", "id,api_enabled_at,api_code"},
		{"employee_invites", "id,tenant_id,employee_id,code_hash,expires_at,used_at,cancelled_at"},
		{"employees", ""},
	} {
		if got := opColumns(t, ctx, tx, "tappa_resolver", c.table, "SELECT"); got != c.want {
			t.Errorf("after the Down tappa_resolver SELECT on %s: %q, want %q", c.table, got, c.want)
		}
	}
	for _, c := range []struct{ what, sql, arg string }{
		{"resolve_invite_by_code_hash", `SELECT count(*) FROM resolve_invite_by_code_hash($1)`, inviteHash},
		{"resolve_api_key_by_hash", `SELECT count(*) FROM resolve_api_key_by_hash($1)`, keyHash},
		{"resolve_oauth_token_by_hash", `SELECT count(*) FROM resolve_oauth_token_by_hash($1)`, tokenHash},
	} {
		var n int64
		if err := spAs(t, ctx, tx, uuid.Nil, func(sp pgx.Tx) error { return sp.QueryRow(ctx, c.sql, c.arg).Scan(&n) }); err != nil || n != 1 {
			t.Errorf("[H51-i] after 00118's Down %s returns %d row(s) (%v), want 1", c.what, n, err)
		}
	}

	opRunSection(t, ctx, tx, up, "00118 Up again")
	if n := opInt(t, ctx, tx, objects); n != 7 {
		t.Fatalf("%d of 00118's objects after the Up, want 7", n)
	}
	if extra := strongTableLocksOutside(t, ctx, tx, spDownTables); len(extra) > 0 {
		t.Errorf("00118's Up took a strong lock on %v, outside the five", extra)
	}
	if got := opColumns(t, ctx, tx, "tappa_resolver", "tenants", "SELECT"); got != "id,created_at,api_enabled_at,api_code,suspended_at,staff_password_signin" {
		t.Errorf("after the Up tappa_resolver SELECT on tenants: %q", got)
	}
}

// TestStaffPasswords00118_H51o_TheBypassReadersHoldNothing is [H51-o]: where ADR 0048's two BYPASSRLS
// roles exist with scoped-access.sql's default privileges (the test makes both inside its transaction),
// the two tables -- created by the Up -- end up with NO privilege of either role: the Up's DO block takes
// them back. CONTROL: a table created the same way by the same role in the same transaction IS readable
// by tappa_readonly, so the default privileges were live.
func TestStaffPasswords00118_H51o_TheBypassReadersHoldNothing(t *testing.T) {
	ctx, tx := opTx(t)
	up, down := opMigrationSections(t, op00118File)
	lockForDowns(t, ctx, tx, spDownTables)
	for _, role := range []string{"tappa_readonly", "tappa_readwrite"} {
		if opInt(t, ctx, tx, `SELECT count(*) FROM pg_roles WHERE rolname = $1`, role) == 0 {
			spExec(t, ctx, tx, `CREATE ROLE `+role+` NOLOGIN BYPASSRLS`)
		}
	}
	spExec(t, ctx, tx, `ALTER DEFAULT PRIVILEGES FOR ROLE tappa_owner IN SCHEMA public GRANT SELECT ON TABLES TO tappa_readonly, tappa_readwrite`)
	spExec(t, ctx, tx, `ALTER DEFAULT PRIVILEGES FOR ROLE tappa_owner IN SCHEMA public GRANT INSERT, UPDATE, DELETE ON TABLES TO tappa_readwrite`)
	opRunSection(t, ctx, tx, staffPasswordsSetAsideSQL, "set the committed rows aside")
	opRunSection(t, ctx, tx, down, "00118 Down")
	opRunSection(t, ctx, tx, up, "00118 Up under the readers' default privileges")
	spExec(t, ctx, tx, `CREATE TABLE public.zz_m1651_control (id int)`)
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM (SELECT 1 WHERE has_table_privilege('tappa_readonly', 'public.zz_m1651_control', 'SELECT')) s`); n != 1 {
		t.Fatal("CONTROL: the default privileges did not reach a new table; the probe proves nothing")
	}
	for _, role := range []string{"tappa_readonly", "tappa_readwrite"} {
		for _, table := range []string{"employee_passwords", "employee_password_links"} {
			if n := opInt(t, ctx, tx, `SELECT count(*) FROM (VALUES ('SELECT'), ('INSERT'), ('UPDATE'), ('DELETE'), ('TRUNCATE'), ('REFERENCES'), ('TRIGGER')) v(p)
			                            WHERE has_table_privilege($1, 'public.' || $2, v.p) OR (v.p IN ('SELECT', 'INSERT', 'UPDATE', 'REFERENCES')
			                              AND has_any_column_privilege($1, ('public.' || $2)::regclass, v.p))`, role, table); n != 0 {
				t.Errorf("%s holds %d privilege(s) on %s after 00118's Up", role, n, table)
			}
		}
	}
}
