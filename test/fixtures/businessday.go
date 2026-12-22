package fixtures

// businessday.go -- the DATED business day for the DB suite (M17-28; migration 00160; ADR 0052 K2).
//
// SINCE M17-28 THE TAP READS NO CUTOFF COLUMN. The person's business day is resolved from the dated rows --
// employee_day_cutoff_history, employee_day_cutoff_exceptions, day_cutoff_tier_history -- and the branch and the
// department are the person's UNIT on the day (employee_unit_assignments), not the profile. The 00064 columns are a
// mirror the panel's writers keep equal to today's value. A fixture that writes a column with raw SQL therefore moves
// nothing on the tap path; it must date the value too. These helpers do, AS THE OWNER, in their own committed
// transaction on the Owner the calling test passes in -- a connection or a pool the TEST opened on the migration
// role's URL. A fixture opens no connection: internal/db's two constructors are the module's only openers
// (TestProductCode_ExecModeWireAndConnectWire type-checks this package too). What they write:
//
//   - the rows are 'backfill' rows (no writer): 00160's and 00127's actor belts bind the tappa_app session alone, and
//     the actor marker is internal/adminauth's to write (redline R5d) -- a fixture does not mark one;
//   - they start far in the past (FixtureDayFrom, and its Monday for a unit), so a test on a fixed week is covered;
//     a second call for the same subject is a newer row on the same start, and the resolver's tie-break (the newest
//     created_at) makes it win -- "the value is now X for every day", what a column write used to mean;
//   - the subject must already be COMMITTED: the owner's transaction is another connection, and a row the caller's
//     open transaction inserted is not there for its foreign key.
//
// Like GiveFarDayCutoff they refuse a seeded employee: the seed's people are every harness's.

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// FixtureDayFrom is the first day a fixture's dated row counts from: before every fixed week a test runs on.
const FixtureDayFrom = "2000-01-01"

// fixtureUnitMonday is FixtureDayFrom's Monday (00127: a unit row starts on a Monday).
const fixtureUnitMonday = "2000-01-03"

// Owner is the owner-side handle a fixture dates a value on: a *pgx.Conn or a *pgxpool.Pool the TEST opened on the
// migration role's URL (tappa_owner). Fixtures open no connection of their own -- opening one is internal/db's
// connect wire, whose two constructors are the only openers the module has (internal/db's
// TestProductCode_ExecModeWireAndConnectWire); a _test.go file may open one and pass it here.
type Owner interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

// errNoOwner: the test passed no owner, so nothing can date a fixture's value.
var errNoOwner = errors.New("fixtures: no owner connection given; the test opens one as the migration role and passes it in to date a business day value")

// asOwner runs fn as the owner in tenantID's context, in its own committed transaction on owner.
func asOwner(ctx context.Context, owner Owner, tenantID uuid.UUID, fn func(tx pgx.Tx) error) error {
	if owner == nil {
		return errNoOwner
	}
	return pgx.BeginFunc(ctx, owner, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true)`, tenantID.String()); err != nil {
			return err
		}
		return fn(tx)
	})
}

func clockArg(cutoff *time.Duration) any {
	if cutoff == nil {
		return nil
	}
	return fmt.Sprintf("%02d:%02d", int(cutoff.Hours()), int(cutoff.Minutes())%60)
}

// DateTierCutoff dates a tier's value from FixtureDayFrom: level "tenant" (subject ignored; cutoff required),
// "location" or "department" (subject the venue or the department; nil cutoff = inherit). It also writes the
// tier's column, the mirror, so a screen that reads the column agrees.
func DateTierCutoff(ctx context.Context, owner Owner, tenantID uuid.UUID, level string, subject uuid.UUID, cutoff *time.Duration) error {
	return asOwner(ctx, owner, tenantID, func(tx pgx.Tx) error {
		var loc, dep any
		var mirror string
		var args []any
		switch level {
		case "tenant":
			if cutoff == nil {
				return errors.New("fixtures: the business level has a value")
			}
			mirror, args = `UPDATE tenants SET day_cutoff = $2::time WHERE id = $1`, []any{tenantID, clockArg(cutoff)}
		case "location":
			loc = subject
			mirror, args = `UPDATE locations SET day_cutoff = $3::time WHERE tenant_id = $1 AND id = $2`, []any{tenantID, subject, clockArg(cutoff)}
		case "department":
			dep = subject
			mirror, args = `UPDATE departments SET day_cutoff = $3::time WHERE tenant_id = $1 AND id = $2`, []any{tenantID, subject, clockArg(cutoff)}
		default:
			return fmt.Errorf("fixtures: no business day tier %q", level)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO day_cutoff_tier_history (tenant_id, level, location_id, department_id, effective_from, day_cutoff, source)
		                           VALUES ($1, $2, $3, $4, $5::date, $6::time, 'backfill')`,
			tenantID, level, loc, dep, FixtureDayFrom, clockArg(cutoff)); err != nil {
			return fmt.Errorf("fixtures: date the %s cutoff: %w", level, err)
		}
		tag, err := tx.Exec(ctx, mirror, args...)
		if err != nil {
			return fmt.Errorf("fixtures: mirror the %s cutoff: %w", level, err)
		}
		if tag.RowsAffected() != 1 {
			return fmt.Errorf("fixtures: the %s cutoff's mirror changed %d rows, want 1", level, tag.RowsAffected())
		}
		return nil
	})
}

// DatePersonCutoff dates a person's own value from FixtureDayFrom (nil = back to the cascade) and writes the
// person's column, the mirror.
func DatePersonCutoff(ctx context.Context, owner Owner, tenantID, employeeID uuid.UUID, cutoff *time.Duration) error {
	if err := refuseSeedEmployee(employeeID); err != nil {
		return err
	}
	return asOwner(ctx, owner, tenantID, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO employee_day_cutoff_history (tenant_id, employee_id, effective_from, day_cutoff, source)
		                           VALUES ($1, $2, $3::date, $4::time, 'backfill')`, tenantID, employeeID, FixtureDayFrom, clockArg(cutoff)); err != nil {
			return fmt.Errorf("fixtures: date the person's cutoff: %w", err)
		}
		tag, err := tx.Exec(ctx, `UPDATE employees SET day_cutoff = $3::time WHERE tenant_id = $1 AND id = $2`,
			tenantID, employeeID, clockArg(cutoff))
		if err != nil {
			return fmt.Errorf("fixtures: mirror the person's cutoff: %w", err)
		}
		if tag.RowsAffected() != 1 {
			return fmt.Errorf("fixtures: the person's cutoff mirror changed %d rows, want 1", tag.RowsAffected())
		}
		return nil
	})
}

// DateUnit gives a person their starting unit from FixtureDayFrom's Monday -- the row 00127's backfill writes for
// an employee that existed when it ran (one per person: 00127's unique index). A fixture that inserts an employee
// with raw SQL has no unit, so the tap reads no branch or department for them.
func DateUnit(ctx context.Context, owner Owner, tenantID, employeeID, locationID uuid.UUID, departmentID *uuid.UUID) error {
	if err := refuseSeedEmployee(employeeID); err != nil {
		return err
	}
	return asOwner(ctx, owner, tenantID, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO employee_unit_assignments (tenant_id, employee_id, location_id, department_id, effective_from, source)
		                           VALUES ($1, $2, $3, $4, $5::date, 'backfill')`,
			tenantID, employeeID, locationID, departmentID, fixtureUnitMonday); err != nil {
			return fmt.Errorf("fixtures: date the person's unit: %w", err)
		}
		return nil
	})
}

// DateProfileUnit is DateUnit with the person's profile pair (employees.location_id, department_id) as it stands:
// the unit 00127's backfill would write. A person with no profile venue gets none (K-14) and nil is returned.
func DateProfileUnit(ctx context.Context, owner Owner, tenantID, employeeID uuid.UUID) error {
	if err := refuseSeedEmployee(employeeID); err != nil {
		return err
	}
	return asOwner(ctx, owner, tenantID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO employee_unit_assignments (tenant_id, employee_id, location_id, department_id, effective_from, source)
		                        SELECT e.tenant_id, e.id, e.location_id, e.department_id, $3::date, 'backfill'
		                        FROM employees AS e
		                        WHERE e.tenant_id = $1 AND e.id = $2 AND e.location_id IS NOT NULL`,
			tenantID, employeeID, fixtureUnitMonday)
		if err != nil {
			return fmt.Errorf("fixtures: date the person's profile unit: %w", err)
		}
		return nil
	})
}
