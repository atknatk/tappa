package db

// anonymise00181_test.go -- Q13 step S6's migration 00181 on real Postgres: an anonymised row stays deactivated (the
// CHECK, for tappa_app with and without the marker and for the owner), the marker refuses nothing a later deletion
// needs (a DELETE of the row is not refused by 00181), and the Down refuses over a marked row (55000) and as tappa_app
// (42501), otherwise drops the column, its CHECK and the mark's trigger, and the Up takes them again; once set, the
// mark is never cleared or changed (employees_keep_the_anonymised_mark). The step's own path is
// internal/domain/tenant's anonymise_db_test.go.

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	anonymisedFile = "00181_mark_an_anonymised_person.sql"
	// anonymisedMigration is 00181's number: its Down refuses while a person carries the marker, and the anonymisation's
	// domain tests commit marked rows.
	anonymisedMigration = 181
)

// anonymisedSetAsideSQL lifts 00181's Down refusal inside a walk's transaction: every marker back to NULL (the CHECK
// holds on NULL). The employees triggers are set aside for the one statement, as returnedMarkSetAsideSQL does; the
// rollback brings the markers back.
const anonymisedSetAsideSQL = `SET LOCAL session_replication_role = replica;
UPDATE public.employees SET anonymised_at = NULL WHERE anonymised_at IS NOT NULL;
SET LOCAL session_replication_role = origin;`

// anMark writes the marker on person as the owner, with the employees triggers set aside (the fixture is the state the
// step leaves, not the step).
func anMark(t *testing.T, ctx context.Context, sp pgx.Tx, person any) {
	t.Helper()
	aiExec(t, ctx, sp, `SET LOCAL session_replication_role = replica`)
	aiExec(t, ctx, sp, `UPDATE employees SET status = 'deactivated', anonymised_at = now() WHERE id = $1`, person)
	aiExec(t, ctx, sp, `SET LOCAL session_replication_role = origin`)
}

// TestAnonymise00181_AnAnonymisedRowStaysArchived: on a marked row, a status write out of 'deactivated' is refused by
// name (23514, employees_anonymised_stays_archived) for tappa_app and for the owner; writing the marker on a live row is
// refused the same way. CONTROL: the same status write on an unmarked archived row is not refused by this CHECK, and a
// marked row may still be deleted by the owner (00181 freezes nothing a later deletion needs).
func TestAnonymise00181_AnAnonymisedRowStaysArchived(t *testing.T) {
	ctx, tx := opTx(t)
	tenant, person, _ := sfStandalone(t, ctx, tx)
	_, other, _ := sfStandalone(t, ctx, tx)
	isTheCheck := func(err error) bool {
		var pg *pgconn.PgError
		return errors.As(err, &pg) && pg.Code == "23514" && pg.ConstraintName == "employees_anonymised_stays_archived"
	}
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		anMark(t, ctx, sp, person)
		owner := opTry(t, ctx, sp, `UPDATE employees SET status = 'invited', termination_date = NULL, returned_at = COALESCE(returned_at, now()) WHERE id = $1`, person)
		if !isTheCheck(owner) {
			t.Errorf("the owner bringing a marked row back answered %v, want 23514 on employees_anonymised_stays_archived", owner)
		}
	})
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		anMark(t, ctx, sp, person)
		err := mlApp(t, ctx, sp, tenant, mlMark{}, func(app pgx.Tx) error {
			_, err := app.Exec(ctx, `UPDATE employees SET status = 'invited', termination_date = NULL, returned_at = COALESCE(returned_at, now()) WHERE id = $1`, person)
			return err
		})
		if !isTheCheck(err) {
			t.Errorf("tappa_app bringing a marked row back answered %v, want 23514 on employees_anonymised_stays_archived", err)
		}
	})
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		err := opTry(t, ctx, sp, `UPDATE employees SET anonymised_at = now() WHERE id = $1 AND status <> 'deactivated'`, person)
		if !isTheCheck(err) {
			t.Errorf("marking a live row answered %v, want 23514 on employees_anonymised_stays_archived", err)
		}
	})
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		aiExec(t, ctx, sp, `SET LOCAL session_replication_role = replica`)
		aiExec(t, ctx, sp, `UPDATE employees SET status = 'deactivated' WHERE id = $1`, other)
		aiExec(t, ctx, sp, `SET LOCAL session_replication_role = origin`)
		// The statement is UnarchiveEmployee's own (00139's returned mark included), so the control is refused by nothing.
		if err := opTry(t, ctx, sp, `UPDATE employees SET status = 'invited', termination_date = NULL, returned_at = COALESCE(returned_at, now()) WHERE id = $1`, other); err != nil {
			t.Errorf("CONTROL: an unmarked archived row's return was refused: %v", err)
		}
	})
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		anMark(t, ctx, sp, person)
		if err := opTry(t, ctx, sp, `DELETE FROM employees WHERE id = $1`, person); isTheCheck(err) {
			t.Errorf("CONTROL: deleting a marked row met 00181's CHECK: %v", err)
		}
	})
}

// TestAnonymise00181_TheMarkStays (security delta LOW-1): on a marked row, clearing the mark and moving it to another
// instant are refused by name (23514, employees_anonymised_mark_stays) for the owner and for tappa_app. CONTROL: the
// first write of the mark on an archived row, and a write that leaves it as it is, are not refused.
func TestAnonymise00181_TheMarkStays(t *testing.T) {
	ctx, tx := opTx(t)
	tenant, person, _ := sfStandalone(t, ctx, tx)
	isTheGuard := func(err error) bool {
		var pg *pgconn.PgError
		return errors.As(err, &pg) && pg.Code == "23514" && pg.ConstraintName == "employees_anonymised_mark_stays"
	}
	for _, change := range []string{
		`UPDATE employees SET anonymised_at = NULL WHERE id = $1`,
		`UPDATE employees SET anonymised_at = anonymised_at + interval '1 second' WHERE id = $1`,
	} {
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
			anMark(t, ctx, sp, person)
			if err := opTry(t, ctx, sp, change, person); !isTheGuard(err) {
				t.Errorf("the owner's %q answered %v, want 23514 on employees_anonymised_mark_stays", change, err)
			}
		})
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
			anMark(t, ctx, sp, person)
			err := mlApp(t, ctx, sp, tenant, mlMark{}, func(app pgx.Tx) error {
				_, err := app.Exec(ctx, change, person)
				return err
			})
			if !isTheGuard(err) {
				t.Errorf("tappa_app's %q answered %v, want 23514 on employees_anonymised_mark_stays", change, err)
			}
		})
	}
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		aiExec(t, ctx, sp, `SET LOCAL session_replication_role = replica`)
		aiExec(t, ctx, sp, `UPDATE employees SET status = 'deactivated' WHERE id = $1`, person)
		aiExec(t, ctx, sp, `SET LOCAL session_replication_role = origin`)
		if err := opTry(t, ctx, sp, `UPDATE employees SET anonymised_at = now() WHERE id = $1 AND anonymised_at IS NULL`, person); err != nil {
			t.Errorf("CONTROL: the first write of the mark was refused: %v", err)
		}
		if err := opTry(t, ctx, sp, `UPDATE employees SET anonymised_at = anonymised_at WHERE id = $1`, person); err != nil {
			t.Errorf("CONTROL: a write that leaves the mark as it is was refused: %v", err)
		}
	})
}

// TestAnonymise00181_TheDown: over a marked row it refuses (55000) and changes nothing; as tappa_app it refuses at its
// runner guard (42501); run, the column and the CHECK are gone; the Up takes them back.
func TestAnonymise00181_TheDown(t *testing.T) {
	ctx, tx := opTx(t)
	up, down := opMigrationSections(t, anonymisedFile)
	lockForDowns(t, ctx, tx, downTables(down))
	aiExec(t, ctx, tx, anonymisedSetAsideSQL)
	shape := func() (column, check bool) {
		t.Helper()
		column = opInt(t, ctx, tx, `SELECT count(*) FROM pg_attribute WHERE attrelid = 'public.employees'::regclass
		                            AND attname = 'anonymised_at' AND NOT attisdropped`) == 1
		// The mark's trigger and its function travel with the CHECK: "check" is all three.
		check = opInt(t, ctx, tx, `SELECT count(*) FROM pg_constraint WHERE conrelid = 'public.employees'::regclass
		                           AND conname = 'employees_anonymised_stays_archived'`) == 1 &&
			opInt(t, ctx, tx, `SELECT count(*) FROM pg_trigger WHERE tgrelid = 'public.employees'::regclass
			                   AND tgname = 'employees_anonymised_mark_stays'`) == 1 &&
			opInt(t, ctx, tx, `SELECT count(*) FROM pg_proc WHERE proname = 'employees_keep_the_anonymised_mark'`) == 1
		return column, check
	}
	if column, check := shape(); !column || !check {
		t.Fatalf("PREMISE: at HEAD the column %v, the CHECK %v", column, check)
	}
	_, person, _ := sfStandalone(t, ctx, tx)
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		anMark(t, ctx, sp, person)
		var pg *pgconn.PgError
		if err := opTry(t, ctx, sp, down); !errors.As(err, &pg) || pg.Code != "55000" || !strings.Contains(pg.Message, "migration 00181 Down") {
			t.Errorf("the Down over a marked row answered %v, want 55000 naming 00181's Down", err)
		}
	})
	if column, _ := shape(); !column {
		t.Fatal("the refused Down dropped the column")
	}
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		err := opAs(t, ctx, sp, "tappa_app", func(app pgx.Tx) error {
			_, err := app.Conn().PgConn().Exec(ctx, down).ReadAll()
			return err
		})
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != sqlstateInsufficientPrivi || !strings.Contains(pg.Message, "migration 00181 Down: the running role") {
			t.Fatalf("the Down as tappa_app answered %v, want 42501 naming 00181's runner guard", err)
		}
	})
	opRunSection(t, ctx, tx, down, "00181's Down")
	if column, check := shape(); column || check {
		t.Errorf("after the Down the column %v, the CHECK %v; want both gone", column, check)
	}
	opRunSection(t, ctx, tx, up, "00181's Up again")
	if column, check := shape(); !column || !check {
		t.Errorf("after the Up again the column %v, the CHECK %v", column, check)
	}
}
