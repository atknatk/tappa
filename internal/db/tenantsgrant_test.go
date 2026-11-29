package db

// tenantsgrant_test.go -- the proofs for migration 00024 (M10 Faz 0 OP-3,
// architecture finding A-4): tappa_app's UPDATE on `tenants` narrowed to the three
// columns the product writes (name, business_type, timezone), and its table-wide
// DELETE revoked.
//
// A file of its own, for the reason encodedat_test.go gives: every migration since
// 00013 keeps its proofs in one. The fixture helpers (execAs, wantSQLSTATE and the
// SQLSTATE constants) are tagsinventory_test.go's and are reused unchanged.
//
// EVERYTHING HERE RUNS AGAINST REAL POSTGRES AS tappa_app: a GRANT is one of the
// things a fake database cannot have (CLAUDE.md §8).
//
// Fixtures are not cleaned up -- and after this migration they CANNOT be by this
// role, which is the point of the second half.

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// newBareTenant commits ONE tenant row and nothing else, as tappa_app in its own
// context.
//
// 🔴 NO CHILD ROWS, AND THAT IS WHAT KEEPS THE DELETE ASSERTION BELOW HONEST. All
// sixteen foreign keys that reference `tenants` are ON DELETE RESTRICT, so a tenant
// with even one venue refuses a DELETE with 23503 whatever the privileges say. A
// fixture with a location would therefore make "the DELETE failed" true with or
// without 00024, and the test would prove nothing. Measured before the migration:
// on exactly this shape of row, tappa_app's DELETE answered DELETE 1.
func newBareTenant(t *testing.T, d *DB) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if err := d.WithTenant(context.Background(), id, func(ctx context.Context, tx pgx.Tx) error {
		_, e := tx.Exec(ctx,
			`INSERT INTO tenants (id, name, vat_number, business_type, structure)
			 VALUES ($1, 'tenants-00024', $2, 'bar', 'single')`,
			id, "VAT-00024-"+id.String())
		return e
	}); err != nil {
		t.Fatalf("newBareTenant: %v", err)
	}
	return id
}

// TestTenants00024_TheAppMayUpdateThreeColumnsAndDeleteNothing is the mechanical
// gate on 00024, read from the catalogue AND exercised as statements.
//
// THE CATALOGUE HALF compares each privilege's column set as a WHOLE rather than
// probing one column at a time -- the shape TestTags00022_TheAppMayStampTheMarkerAndStillNotTheFourProtectedColumns
// uses, for its reason: a mis-written REVOKE/GRANT pair can widen a list silently,
// and only a whole-list comparison sees a column that should not be there.
//
// The INSERT list is pinned too, although 00024 does not touch it, because it is
// the one list this migration could have broken by accident and the sign-up wizard
// depends on every column of it (CreateTenant, M7-02).
//
// THE STATEMENT HALF is the measurement from the migration's header, re-run on
// every `make test`: before 00024 each refused statement below answered UPDATE 1 /
// DELETE 1 as tappa_app in its own tenant. The positive control is what keeps the
// refusals from being a blanket revoke that also broke the account screen (M7-05).
func TestTenants00024_TheAppMayUpdateThreeColumnsAndDeleteNothing(t *testing.T) {
	app := appDB(t)
	assertAppRole(t, app)
	ctx := context.Background()

	columns := func(priv string) string {
		t.Helper()
		var got string
		if err := app.pool.QueryRow(ctx,
			`SELECT coalesce(string_agg(a.attname, ',' ORDER BY a.attnum), '')
			   FROM pg_attribute a
			  WHERE a.attrelid = 'tenants'::regclass AND a.attnum > 0 AND NOT a.attisdropped
			    AND has_column_privilege('tappa_app', 'tenants', a.attname, $1)`, priv,
		).Scan(&got); err != nil {
			t.Fatalf("read tappa_app's %s column privileges on tenants: %v", priv, err)
		}
		return got
	}
	// 00064 (M15-02) adds the fourth: day_cutoff, the business level of the business-day cutoff,
	// which the owner sets on the Account screen (SetTenantDayCutoff) -- named, not table-wide.
	// 00116 (M16-45) adds the fifth: staff_shift_visible, the owner's "these are my staff's real
	// shifts" switch on the Account screen (SetTenantStaffShiftVisible) -- named, not table-wide.
	// 00117 (M16-30) adds the sixth: staff_hours_weeks, the owner's My hours window
	// (SetTenantStaffHoursWeeks) -- named, not table-wide.
	// 00118 (M16-51) adds the seventh: staff_password_signin, the owner's app sign-in switch
	// (SetTenantStaffPasswordSignin; signup.Provision switches a new business on) -- named, not table-wide.
	if got, want := columns("UPDATE"), "name,business_type,timezone,day_cutoff,staff_shift_visible,staff_hours_weeks,staff_password_signin"; got != want {
		t.Fatalf("tappa_app may UPDATE tenants (%s)\nwant                       (%s)\n"+
			"00024 closed the list to the three columns UpdateTenantAccount writes (00064 added day_cutoff). "+
			"vat_number is globally UNIQUE (writing it refuses another business its "+
			"registration) and structure decides nothing after sign-up", got, want)
	}
	if got, want := columns("INSERT"),
		"id,name,vat_number,business_type,structure,timezone,vat_verified,vat_checked_at"; got != want {
		t.Fatalf("tappa_app may INSERT tenants (%s)\nwant                       (%s)\n"+
			"00016 + 00017's list; 00024 must not have touched it -- the sign-up wizard "+
			"writes every one of these columns", got, want)
	}

	table := func(priv string) bool {
		t.Helper()
		var may bool
		if err := app.pool.QueryRow(ctx,
			`SELECT has_table_privilege('tappa_app', 'tenants', $1)`, priv).Scan(&may); err != nil {
			t.Fatalf("read table-wide %s on tenants: %v", priv, err)
		}
		return may
	}
	// A table-wide UPDATE would override the column list above, so the list can read
	// correctly while the protection is off.
	for priv, want := range map[string]bool{"SELECT": true, "UPDATE": false, "DELETE": false, "TRUNCATE": false} {
		if got := table(priv); got != want {
			t.Errorf("has_table_privilege(tappa_app, tenants, %s) = %v, want %v", priv, got, want)
		}
	}

	// --- the statements ---------------------------------------------------------
	id := newBareTenant(t, app)

	_, err := execAs(t, app, id, `UPDATE tenants SET vat_number = $2 WHERE id = $1`,
		id, "VAT-TAKEN-"+id.String())
	wantSQLSTATE(t, err, sqlstateInsufficientPrivi, "tappa_app rewriting its own vat_number")

	_, err = execAs(t, app, id, `UPDATE tenants SET structure = 'multi' WHERE id = $1`, id)
	wantSQLSTATE(t, err, sqlstateInsufficientPrivi, "tappa_app rewriting its own structure")

	_, err = execAs(t, app, id, `DELETE FROM tenants WHERE id = $1`, id)
	wantSQLSTATE(t, err, sqlstateInsufficientPrivi, "tappa_app deleting its own childless tenant row")

	// THE CLOSED LIST, DERIVED (since 00063, M10 OP-15): EVERY column of tenants outside the
	// three is refused as a statement -- read from the catalogue, not listed, so a column a later
	// migration adds is covered the day it exists. 00063's suspension columns are the reason: a
	// customer that could write suspended_at or suspension_reason could lift its own suspension
	// (ADR 0025 §1). `SET col = col` names nothing but the column: the refusal is the privilege
	// check, before any row is read.
	var closed []string
	if err := app.pool.QueryRow(ctx,
		`SELECT coalesce(array_agg(a.attname::text ORDER BY a.attnum), '{}')
		   FROM pg_attribute a
		  WHERE a.attrelid = 'tenants'::regclass AND a.attnum > 0 AND NOT a.attisdropped
		    AND a.attname NOT IN ('name', 'business_type', 'timezone', 'day_cutoff', 'staff_shift_visible', 'staff_hours_weeks',
		                          'staff_password_signin')`).Scan(&closed); err != nil {
		t.Fatalf("derive the closed columns of tenants: %v", err)
	}
	for _, must := range []string{"id", "vat_number", "structure", "suspended_at", "suspension_reason"} {
		found := false
		for _, c := range closed {
			found = found || c == must
		}
		if !found {
			t.Fatalf("CONTROL: the derived closed list %v lacks %s", closed, must)
		}
	}
	for _, col := range closed {
		q := pgx.Identifier{col}.Sanitize()
		_, err = execAs(t, app, id, `UPDATE tenants SET `+q+` = `+q+` WHERE id = $1`, id)
		wantSQLSTATE(t, err, sqlstateInsufficientPrivi, "tappa_app writing its own tenants."+col)
	}

	// POSITIVE CONTROL, same row: the three columns the account screen saves. Without
	// it the refusals above could be a role with no UPDATE at all.
	n, err := execAs(t, app, id,
		`UPDATE tenants SET name = 'tenants-00024 renamed', business_type = 'cafe',
		                    timezone = 'Europe/Rome' WHERE id = $1`, id)
	if err != nil || n != 1 {
		t.Fatalf("the account screen's own three columns: rows=%d err=%v, want 1/nil -- "+
			"00024 narrowed too far and M7-05 can no longer save", n, err)
	}

	// AND NOTHING THE REFUSED STATEMENTS TOUCHED MOVED. The row is still there, and
	// its VAT number and structure are the ones it was born with.
	var vat, structure string
	if err := app.WithTenant(ctx, id, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT vat_number, structure FROM tenants WHERE id = $1`, id).
			Scan(&vat, &structure)
	}); err != nil {
		t.Fatalf("reading the row back after the refused DELETE: %v", err)
	}
	if !strings.HasPrefix(vat, "VAT-00024-") || structure != "single" {
		t.Fatalf("after the refused writes: vat_number=%q structure=%q, want the values the "+
			"row was born with", vat, structure)
	}
}
