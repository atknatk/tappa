package db

// anonymise00188_test.go -- Q13's migration 00188 on real Postgres: on an anonymised row (00181's marker) the address
// and the integration reference only move toward the anonymised state. Refused (23514,
// employees_anonymised_identifiers_stay_cleared) for the owner and for tappa_app, through the statements the binary on
// main (95392f9e) sends -- its SetEmployeeEmail and SetEmployeeExternalRef, copied below as sqlc generated them there.
// Passing: clearing, a no-op, the reference's 'deleted-<id>' placeholder, S6's AnonymiseEmployee, S5's
// EraseEmployeeIdentifiers (on a row anonymised before, including one the old binary wrote onto before this file) and
// every write on a row that is not anonymised. The Down drops the trigger and its function; the Up takes them back.

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/store"
)

const (
	anonymisedIdentifiersFile = "00188_keep_an_anonymised_persons_address_and_ref_cleared.sql"
	anonymisedIdentifiersName = "employees_anonymised_identifiers_stay_cleared"

	// mainSetEmployeeEmail and mainSetEmployeeExternalRef are the two statements as the binary on main sends them
	// (git show 95392f9e:internal/store/employees.sql.go, setEmployeeEmail and setEmployeeExternalRef), verbatim. The
	// rollback runs that binary over this schema; these are the writes 00188 answers.
	mainSetEmployeeEmail = `-- name: SetEmployeeEmail :one
UPDATE employees
SET email = $1::citext
WHERE tenant_id = $2
  AND id = $3
RETURNING id, email
`
	mainSetEmployeeExternalRef = `-- name: SetEmployeeExternalRef :one
UPDATE employees
SET external_ref = $1::text
WHERE tenant_id = $2
  AND id = $3
RETURNING id, external_ref
`
)

// isTheIdentifierBelt reports 00188's refusal by its SQLSTATE and its constraint name.
func isTheIdentifierBelt(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == sqlstateCheckViolation && pg.ConstraintName == anonymisedIdentifiersName
}

// abState writes a row's state with the employees triggers set aside, as the owner: the fixture is the state a past
// write left (S6's marker, or the old binary's address and reference written onto it before 00188), not the write.
// home false clears the home venue (00037's CHECK then needs the reference).
func abState(t *testing.T, ctx context.Context, sp pgx.Tx, person any, email, ref *string, home bool, anonymised bool) {
	t.Helper()
	aiExec(t, ctx, sp, `SET LOCAL session_replication_role = replica`)
	aiExec(t, ctx, sp, `UPDATE employees
	                       SET status = 'deactivated', email = $2::citext, external_ref = $3::text,
	                           location_id = CASE WHEN $4::boolean THEN location_id END,
	                           anonymised_at = CASE WHEN $5::boolean THEN now() END
	                     WHERE id = $1`, person, email, ref, home, anonymised)
	aiExec(t, ctx, sp, `SET LOCAL session_replication_role = origin`)
}

func abStr(s string) *string { return &s }

// abRow reads a row's address and reference as text ("" for NULL).
func abRow(t *testing.T, ctx context.Context, q pgx.Tx, person any) (email, ref string) {
	t.Helper()
	if err := q.QueryRow(ctx, `SELECT coalesce(email::text, ''), coalesce(external_ref, '') FROM employees WHERE id = $1`, person).
		Scan(&email, &ref); err != nil {
		t.Fatalf("read the row: %v", err)
	}
	return email, ref
}

// TestAnonymise00188_TheBeltRefusesAnAddressAndAReference: on an anonymised row a new address and a new reference are
// refused by name -- through main's two statements as tappa_app, and as the owner by hand. Also refused: a different
// address over one the old binary left (the case alone counts: byte equality, not citext's), another reference over the
// placeholder, another row's placeholder, and the same writes through MERGE and INSERT ... ON CONFLICT DO UPDATE. CONTROL: the same statements on a row that is not anonymised pass.
func TestAnonymise00188_TheBeltRefusesAnAddressAndAReference(t *testing.T) {
	ctx, tx := opTx(t)
	tenant, person, _ := sfStandalone(t, ctx, tx)
	newEmail := "belt-" + person.String() + "@iso.example"

	refused := []struct {
		name       string
		email, ref *string
		home       bool
		sql        string
		args       []any
		asTappaApp bool
	}{
		{"main's SetEmployeeEmail as tappa_app", nil, nil, true, mainSetEmployeeEmail, []any{newEmail, tenant, person}, true},
		{"main's SetEmployeeExternalRef as tappa_app", nil, nil, true, mainSetEmployeeExternalRef, []any{"HR-188", tenant, person}, true},
		{"an address by hand as the owner", nil, nil, true, `UPDATE employees SET email = $2 WHERE id = $1`, []any{person, newEmail}, false},
		{"a reference by hand as the owner", nil, nil, true, `UPDATE employees SET external_ref = 'HR-188' WHERE id = $1`, []any{person}, false},
		{"both in one statement as the owner", nil, nil, true, `UPDATE employees SET email = $2, external_ref = 'HR-188' WHERE id = $1`, []any{person, newEmail}, false},
		{"another address over the old binary's", abStr("Left-" + person.String() + "@iso.example"), nil, true,
			mainSetEmployeeEmail, []any{newEmail, tenant, person}, true},
		{"the old binary's address in another case", abStr("Left-" + person.String() + "@iso.example"), nil, true,
			mainSetEmployeeEmail, []any{"left-" + person.String() + "@iso.example", tenant, person}, true},
		{"a reference over the placeholder (no home venue)", nil, abStr("deleted-" + person.String()), false,
			mainSetEmployeeExternalRef, []any{"HR-188", tenant, person}, true},
		{"another row's placeholder", nil, nil, true,
			mainSetEmployeeExternalRef, []any{"deleted-" + uuid.NewString(), tenant, person}, true},
		// The other two ways an UPDATE reaches the row: MERGE's and ON CONFLICT's UPDATE fire the same row trigger.
		{"a MERGE's update as the owner", nil, nil, true,
			`MERGE INTO employees e USING (SELECT $1::uuid AS id) s ON e.id = s.id WHEN MATCHED THEN UPDATE SET email = $2`,
			[]any{person, newEmail}, false},
		{"an ON CONFLICT update as the owner", nil, nil, true,
			`INSERT INTO employees (id, tenant_id, location_id, full_name, status)
			 SELECT id, tenant_id, location_id, full_name, status FROM employees WHERE id = $1
			 ON CONFLICT (id) DO UPDATE SET external_ref = 'HR-188'`, []any{person}, false},
	}
	for _, c := range refused {
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
			abState(t, ctx, sp, person, c.email, c.ref, c.home, true)
			var err error
			if c.asTappaApp {
				err = mlExec(t, ctx, sp, tenant, mlMark{}, c.sql, c.args...)
			} else {
				err = opTry(t, ctx, sp, c.sql, c.args...)
			}
			if !isTheIdentifierBelt(err) {
				t.Errorf("%s answered %v, want 23514 on %s", c.name, err, anonymisedIdentifiersName)
			}
		})
	}

	// CONTROL: the same two statements on an archived row that is NOT anonymised.
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		abState(t, ctx, sp, person, nil, nil, true, false)
		if err := mlExec(t, ctx, sp, tenant, mlMark{}, mainSetEmployeeEmail, newEmail, tenant, person); err != nil {
			t.Errorf("CONTROL: main's SetEmployeeEmail on a row that is not anonymised was refused: %v", err)
		}
		if err := mlExec(t, ctx, sp, tenant, mlMark{}, mainSetEmployeeExternalRef, "HR-188", tenant, person); err != nil {
			t.Errorf("CONTROL: main's SetEmployeeExternalRef on a row that is not anonymised was refused: %v", err)
		}
	})
}

// TestAnonymise00188_ClearingAndANoOpPass: on an anonymised row, clearing the address and the reference, writing back
// what is there (byte for byte), and setting the reference of a row with no home venue to its own 'deleted-<id>' all
// pass, as tappa_app through main's statements and as the owner. The rows the old binary wrote onto before 00188 are
// the fixture's: the belt does not hold them where they are, it lets them go toward the anonymised state.
func TestAnonymise00188_ClearingAndANoOpPass(t *testing.T) {
	ctx, tx := opTx(t)
	tenant, person, _ := sfStandalone(t, ctx, tx)
	left := "Left-" + person.String() + "@iso.example"
	placeholder := "deleted-" + person.String()

	passes := []struct {
		name       string
		email, ref *string
		home       bool
		sql        string
		args       []any
		asTappaApp bool
	}{
		{"clearing an empty address", nil, nil, true, mainSetEmployeeEmail, []any{nil, tenant, person}, true},
		{"clearing an empty reference", nil, nil, true, mainSetEmployeeExternalRef, []any{nil, tenant, person}, true},
		{"clearing the old binary's address", abStr(left), nil, true, mainSetEmployeeEmail, []any{nil, tenant, person}, true},
		{"clearing the old binary's reference", nil, abStr("HR-OLD"), true, mainSetEmployeeExternalRef, []any{nil, tenant, person}, true},
		{"the old binary's address, written back", abStr(left), nil, true, mainSetEmployeeEmail, []any{left, tenant, person}, true},
		{"the old binary's reference, written back", nil, abStr("HR-OLD"), true, mainSetEmployeeExternalRef, []any{"HR-OLD", tenant, person}, true},
		{"the placeholder, written back", nil, abStr(placeholder), false, mainSetEmployeeExternalRef, []any{placeholder, tenant, person}, true},
		{"the placeholder over the old binary's reference", nil, abStr("HR-OLD"), false,
			mainSetEmployeeExternalRef, []any{placeholder, tenant, person}, true},
		{"a no-op of both as the owner", abStr(left), abStr("HR-OLD"), true,
			`UPDATE employees SET email = email, external_ref = external_ref WHERE id = $1`, []any{person}, false},
		{"clearing both as the owner", abStr(left), abStr("HR-OLD"), true,
			`UPDATE employees SET email = NULL, external_ref = NULL WHERE id = $1`, []any{person}, false},
	}
	for _, c := range passes {
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
			abState(t, ctx, sp, person, c.email, c.ref, c.home, true)
			var err error
			if c.asTappaApp {
				err = mlExec(t, ctx, sp, tenant, mlMark{}, c.sql, c.args...)
			} else {
				err = opTry(t, ctx, sp, c.sql, c.args...)
			}
			if err != nil {
				t.Errorf("%s was refused: %v", c.name, err)
			}
		})
	}
}

// TestAnonymise00188_TheProductsWritesPass: S6's AnonymiseEmployee on an archived person with an address and a
// reference (with and without a home venue), S5's EraseEmployeeIdentifiers on a row anonymised before -- clean, and
// carrying what the old binary wrote before 00188 -- and on an archived row that is not, and the new binary's
// SetEmployeeEmail and SetEmployeeExternalRef on a live row: each passes as tappa_app and leaves the row as its
// statement says. After S6, main's address write onto the same row is refused (the belt holds from the next statement).
func TestAnonymise00188_TheProductsWritesPass(t *testing.T) {
	ctx, tx := opTx(t)
	tenant, person, _ := sfStandalone(t, ctx, tx)
	address := "belt-" + person.String() + "@iso.example"
	placeholder := "deleted-" + person.String()

	for _, home := range []bool{true, false} {
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
			abState(t, ctx, sp, person, abStr(address), abStr("HR-S6"), home, false)
			err := mlApp(t, ctx, sp, tenant, mlMark{}, func(app pgx.Tx) error {
				if _, err := store.New(app).AnonymiseEmployee(ctx, store.AnonymiseEmployeeParams{
					Placeholder: "Anonymised person", TenantID: tenant, ID: person,
				}); err != nil {
					return err
				}
				email, ref := abRow(t, ctx, app, person)
				wantRef := ""
				if !home {
					wantRef = placeholder
				}
				if email != "" || ref != wantRef {
					t.Errorf("home %v: after S6 the address %q and the reference %q, want none and %q", home, email, ref, wantRef)
				}
				// In a savepoint of its own: the refusal must not abort the step's transaction.
				sub, err := app.Begin(ctx)
				if err != nil {
					return err
				}
				if _, err := sub.Exec(ctx, mainSetEmployeeEmail, address, tenant, person); !isTheIdentifierBelt(err) {
					t.Errorf("home %v: main's address write after S6 in the same transaction answered %v, want the belt", home, err)
				}
				return sub.Rollback(ctx)
			})
			if err != nil {
				t.Errorf("home %v: S6's AnonymiseEmployee was refused: %v", home, err)
			}
		})
	}

	erase := []struct {
		name       string
		email, ref *string
		home       bool
		anonymised bool
		wantRef    string
	}{
		{"a clean anonymised row with a home venue", nil, nil, true, true, ""},
		{"a clean anonymised row with no home venue", nil, abStr(placeholder), false, true, placeholder},
		{"an anonymised row the old binary wrote onto, with a home venue", abStr(address), abStr("HR-OLD"), true, true, ""},
		{"an anonymised row the old binary wrote onto, with no home venue", abStr(address), abStr("HR-OLD"), false, true, placeholder},
		{"an archived row that is not anonymised", abStr(address), abStr("HR-S5"), true, false, ""},
	}
	for _, c := range erase {
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
			abState(t, ctx, sp, person, c.email, c.ref, c.home, c.anonymised)
			err := mlApp(t, ctx, sp, tenant, mlMark{}, func(app pgx.Tx) error {
				n, err := store.New(app).EraseEmployeeIdentifiers(ctx, store.EraseEmployeeIdentifiersParams{
					Placeholder: "Deleted person", TenantID: tenant, ID: person,
				})
				if err != nil {
					return err
				}
				if n != 1 {
					t.Errorf("%s: S5's statement changed %d rows, want 1", c.name, n)
				}
				if email, ref := abRow(t, ctx, app, person); email != "" || ref != c.wantRef {
					t.Errorf("%s: after S5 the address %q and the reference %q, want none and %q", c.name, email, ref, c.wantRef)
				}
				return nil
			})
			if err != nil {
				t.Errorf("%s: S5's EraseEmployeeIdentifiers was refused: %v", c.name, err)
			}
		})
	}

	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		err := mlApp(t, ctx, sp, tenant, mlMark{}, func(app pgx.Tx) error {
			q := store.New(app)
			if _, err := q.SetEmployeeEmail(ctx, store.SetEmployeeEmailParams{Email: abStr(address), TenantID: tenant, ID: person}); err != nil {
				return err
			}
			ref := "HR-LIVE"
			_, err := q.SetEmployeeExternalRef(ctx, store.SetEmployeeExternalRefParams{ExternalRef: &ref, TenantID: tenant, ID: person})
			return err
		})
		if err != nil {
			t.Errorf("CONTROL: the new binary's address and reference writes on a live row were refused: %v", err)
		}
	})
}

// TestAnonymise00188_TheDown: at HEAD the trigger and its function are there; the Down removes both and main's address
// write onto an anonymised row then passes (the belt is all that refused it); the Up takes them back and refuses again.
func TestAnonymise00188_TheDown(t *testing.T) {
	ctx, tx := opTx(t)
	up, down := opMigrationSections(t, anonymisedIdentifiersFile)
	lockForDowns(t, ctx, tx, downTables(down))
	there := func() bool {
		t.Helper()
		trig := opInt(t, ctx, tx, `SELECT count(*) FROM pg_trigger WHERE tgrelid = 'public.employees'::regclass
		                            AND tgname = $1 AND NOT tgisinternal`, anonymisedIdentifiersName)
		fn := opInt(t, ctx, tx, `SELECT count(*) FROM pg_proc WHERE proname = 'employees_keep_the_anonymised_identifiers_cleared'`)
		if trig != fn {
			t.Fatalf("the trigger (%d) and its function (%d) are apart", trig, fn)
		}
		return trig == 1
	}
	tenant, person, _ := sfStandalone(t, ctx, tx)
	write := func() error {
		t.Helper()
		var err error
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
			abState(t, ctx, sp, person, nil, nil, true, true)
			err = mlExec(t, ctx, sp, tenant, mlMark{}, mainSetEmployeeEmail, "down-"+person.String()+"@iso.example", tenant, person)
		})
		return err
	}
	if !there() {
		t.Fatal("PREMISE: at HEAD 00188's trigger is not there")
	}
	if err := write(); !isTheIdentifierBelt(err) {
		t.Fatalf("PREMISE: at HEAD main's address write onto an anonymised row answered %v, want the belt", err)
	}
	opRunSection(t, ctx, tx, down, "00188's Down")
	if there() {
		t.Fatal("after the Down the trigger is still there")
	}
	if err := write(); err != nil {
		t.Errorf("after the Down main's address write was refused by something else: %v", err)
	}
	opRunSection(t, ctx, tx, up, "00188's Up again")
	if !there() {
		t.Fatal("after the Up again the trigger is not there")
	}
	if err := write(); !isTheIdentifierBelt(err) {
		t.Errorf("after the Up again main's address write answered %v, want the belt", err)
	}
}
