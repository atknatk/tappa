package db

// connectedsystem00179_test.go -- M17-54's database belt (00179; docs/plan/m17-ik.md M17-54, S3): on a business
// connected to its RMS, tappa_app's write of a field /v1 writes, on a row with a ref, is refused (42501, "connected
// system") unless the /v1 runner's source names it; every open field, every row with no ref, every business with no
// mark and every other role pass. The Go gates in front of it are internal/domain/tenant's (rmsowned_db_test.go).

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const (
	csFile = "00179_belt_the_connected_systems_fields.sql"

	csEmployment = "this employee's employment fields come from the business's connected system"
	csPlacement  = "this employee's placement at a venue with a ref comes from the business's connected system"
	csPay        = "this employee's pay type comes from the business's connected system"
	csVenueName  = "this venue's name comes from the business's connected system"
)

// csWorld is mlNewWorld's business with a person and a venue that have refs (eOther, refVenue), a venue that has none
// (plainVenue) and a person with no ref (eHead2, unlinked like eOther).
type csWorld struct {
	mlWorld
	refVenue, plainVenue uuid.UUID
}

func csNewWorld(t *testing.T, ctx context.Context, tx pgx.Tx) csWorld {
	t.Helper()
	w := csWorld{mlWorld: mlNewWorld(t, ctx, tx)}
	if err := tx.QueryRow(ctx, `INSERT INTO locations (tenant_id, name, external_ref) VALUES ($1, 'M17-54 Ref', 'm1754-venue') RETURNING id`,
		w.km).Scan(&w.refVenue); err != nil {
		t.Fatalf("the venue with a ref: %v", err)
	}
	if err := tx.QueryRow(ctx, `INSERT INTO locations (tenant_id, name) VALUES ($1, 'M17-54 Plain') RETURNING id`, w.km).Scan(&w.plainVenue); err != nil {
		t.Fatalf("the venue with no ref: %v", err)
	}
	aiExec(t, ctx, tx, `UPDATE employees SET external_ref = 'm1754-person' WHERE id = $1`, w.eOther)
	return w
}

// connect sets or clears the business's mark, as the owner role (op_set_rms_connected's column).
func (w csWorld) connect(t *testing.T, ctx context.Context, tx pgx.Tx, on bool) {
	t.Helper()
	aiExec(t, ctx, tx, `UPDATE tenants SET rms_connected_at = CASE WHEN $2::boolean THEN clock_timestamp() END WHERE id = $1`, w.km, on)
}

// TestConnectedSystem00179_ThePanelsWriteOfTheFieldsIsRefused: connected, a row with a ref, a panel actor (an owner --
// the closed fields are closed to everyone): each closed field's real change is 42501 with its own sentence; the open
// fields, an unchanged value, a venue with no ref and the ref's own removal pass. CONTROL: the same writes on a person
// and a venue with no ref pass, and the /v1 runner's source passes.
func TestConnectedSystem00179_ThePanelsWriteOfTheFieldsIsRefused(t *testing.T) {
	ctx, tx := opTx(t)
	w := csNewWorld(t, ctx, tx)
	w.connect(t, ctx, tx, true)
	owner := mlActor(w.ownerU)
	pay := `INSERT INTO employee_pay_periods (tenant_id, employee_id, pay_type, start_date) VALUES ($1, $2, 'hourly', '2026-01-05')`

	for _, c := range []struct {
		name, sql, msg string
		args           []any
	}{
		{"the hire date", `UPDATE employees SET hire_date = '2026-01-05' WHERE id = $1`, csEmployment, nil},
		{"the employment type", `UPDATE employees SET employment_type = 'full_time' WHERE id = $1`, csEmployment, nil},
		{"the registration", `UPDATE employees SET registration_status = 'registered' WHERE id = $1`, csEmployment, nil},
		{"the weekly hours", `UPDATE employees SET fixed_hours = 40 WHERE id = $1`, csEmployment, nil},
		{"the standard day", `UPDATE employees SET standard_hours_per_day = 7.5 WHERE id = $1`, csEmployment, nil},
		{"the ref's removal and a field in one statement", `UPDATE employees SET external_ref = NULL, hire_date = '2026-01-05' WHERE id = $1`, csEmployment, nil},
		{"a move to a venue with a ref", `UPDATE employees SET location_id = $2, department_id = NULL WHERE id = $1`, csPlacement, []any{w.refVenue}},
	} {
		mlRefused(t, mlExec(t, ctx, tx, w.km, owner, c.sql, append([]any{w.eOther}, c.args...)...), mlCodePriv, "", c.msg, c.name)
		// CONTROL: the person with no ref.
		mlPasses(t, mlExec(t, ctx, tx, w.km, owner, c.sql, append([]any{w.eHead2}, c.args...)...), c.name+", a person with no ref")
		// CONTROL: the /v1 runner.
		mlPasses(t, mlExec(t, ctx, tx, w.km, mlMark{source: "api"}, c.sql, append([]any{w.eOther}, c.args...)...), c.name+", the /v1 runner")
	}
	mlRefused(t, mlExec(t, ctx, tx, w.km, owner, pay, w.km, w.eOther), mlCodePriv, "", csPay, "a pay period")
	mlPasses(t, mlExec(t, ctx, tx, w.km, owner, pay, w.km, w.eHead2), "a pay period, a person with no ref")
	mlPasses(t, mlExec(t, ctx, tx, w.km, mlMark{source: "api"}, pay, w.km, w.eOther), "a pay period, the /v1 runner")

	rename := `UPDATE locations SET name = 'M17-54 Renamed' WHERE id = $1`
	mlRefused(t, mlExec(t, ctx, tx, w.km, owner, rename, w.refVenue), mlCodePriv, "", csVenueName, "a venue's name")
	// The venue save names no actor: no marker is refused too (fail-closed).
	mlRefused(t, mlExec(t, ctx, tx, w.km, mlMark{}, rename, w.refVenue), mlCodePriv, "", csVenueName, "a venue's name, no marker")
	mlPasses(t, mlExec(t, ctx, tx, w.km, owner, rename, w.plainVenue), "a venue's name, a venue with no ref")
	mlPasses(t, mlExec(t, ctx, tx, w.km, mlMark{source: "api"}, rename, w.refVenue), "a venue's name, the /v1 runner")

	for _, c := range []struct{ name, sql string }{
		{"the default pay type", `UPDATE employees SET default_pay_type = 'daily' WHERE id = $1`},
		{"an unchanged hire date", `UPDATE employees SET hire_date = hire_date, fixed_hours = fixed_hours WHERE id = $1`},
		{"the ref's removal alone (U8-c)", `UPDATE employees SET external_ref = NULL WHERE id = $1`},
	} {
		mlPasses(t, mlExec(t, ctx, tx, w.km, owner, c.sql, w.eOther), c.name)
	}
	mlPasses(t, mlExec(t, ctx, tx, w.km, owner, `UPDATE employees SET location_id = $2, department_id = NULL WHERE id = $1`, w.eOther, w.plainVenue),
		"a move to a venue with no ref")
	mlPasses(t, mlExec(t, ctx, tx, w.km, owner, `UPDATE locations SET wifi_ssid = 'm1754' WHERE id = $1`, w.refVenue), "a venue's Wi-Fi")
	mlPasses(t, mlExec(t, ctx, tx, w.km, owner, `UPDATE locations SET name = name WHERE id = $1`, w.refVenue), "an unchanged venue name")
}

// TestConnectedSystem00179_TheMarkTheMarkersAndTheRole: the same refused write passes on a business with no mark (and
// is refused again once it is marked); a panel actor beside the /v1 source is refused (the source passes only alone);
// an unknown source is refused; the owner role is the maintenance path and is not refused.
func TestConnectedSystem00179_TheMarkTheMarkersAndTheRole(t *testing.T) {
	ctx, tx := opTx(t)
	w := csNewWorld(t, ctx, tx)
	hire := `UPDATE employees SET hire_date = '2026-01-05' WHERE id = $1`
	owner := mlActor(w.ownerU)

	mlPasses(t, mlExec(t, ctx, tx, w.km, owner, hire, w.eOther), "no mark")
	mlPasses(t, mlExec(t, ctx, tx, w.km, owner, `UPDATE locations SET name = 'M17-54 Renamed' WHERE id = $1`, w.refVenue), "no mark, a venue's name")
	w.connect(t, ctx, tx, true)
	mlRefused(t, mlExec(t, ctx, tx, w.km, owner, hire, w.eOther), mlCodePriv, "", csEmployment, "marked")
	mlRefused(t, mlExec(t, ctx, tx, w.km, mlMark{actor: w.ownerU.String(), source: "api"}, hire, w.eOther), mlCodePriv, "", csEmployment,
		"a panel actor beside the /v1 source")
	mlRefused(t, mlExec(t, ctx, tx, w.km, mlMark{source: "panel"}, hire, w.eOther), mlCodePriv, "", csEmployment, "an unknown source")
	mlPasses(t, mlExec(t, ctx, tx, w.km, mlMark{source: "migration"}, hire, w.eOther), "a migration")
	aiExec(t, ctx, tx, hire, w.eOther) // the owner role: the maintenance path
	w.connect(t, ctx, tx, false)
	mlPasses(t, mlExec(t, ctx, tx, w.km, owner, `UPDATE employees SET hire_date = '2026-02-02' WHERE id = $1`, w.eOther), "the mark cleared")
}

// TestConnectedSystem00179_TheUpRefusesASecondRunAndTheDownTakesTheBeltsAway: at HEAD the Up refuses a second run
// (55000, its own sentence); after the Down the refused write passes and the three functions are gone; the Up again
// brings the refusal back.
func TestConnectedSystem00179_TheUpRefusesASecondRunAndTheDownTakesTheBeltsAway(t *testing.T) {
	ctx, tx := opTx(t)
	lockForDowns(t, ctx, tx, []string{"employee_pay_periods", "employees", "locations"})
	w := csNewWorld(t, ctx, tx)
	w.connect(t, ctx, tx, true)
	up, down := opMigrationSections(t, csFile)
	if code, msg := opCode(holdingNestedRun(t, ctx, tx, up)); code != sqlstatePrerequisiteState ||
		!strings.Contains(msg, "migration 00179 (M17-54) creates the connected system's belts") {
		t.Errorf("the Up a second time: %s %q, want 55000 and its own sentence", code, msg)
	}
	hire := `UPDATE employees SET hire_date = '2026-01-05' WHERE id = $1`
	owner := mlActor(w.ownerU)
	opRunSection(t, ctx, tx, down, "00179's Down")
	var left int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM pg_proc WHERE proname LIKE '%follow_the_connected_system'`).Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left != 0 {
		t.Errorf("after the Down %d belt functions are left, want 0", left)
	}
	mlPasses(t, mlExec(t, ctx, tx, w.km, owner, hire, w.eOther), "after the Down")
	opRunSection(t, ctx, tx, up, "00179's Up")
	mlRefused(t, mlExec(t, ctx, tx, w.km, owner, hire, w.eOther), mlCodePriv, "", csEmployment, "after the Up again")
}
