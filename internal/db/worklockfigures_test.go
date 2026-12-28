package db

// worklockfigures_test.go -- M17-38's 00163 and M17-39's 00164 on real Postgres: the lock snapshot's Phase E columns on
// work_week_lock_people. Every named CHECK refuses its own shape (and the shapes the freezer writes pass), tappa_app
// reaches the new columns by SELECT and INSERT only, and each Down refuses for good once a row it would lose exists --
// 42501 for a role that sees no row under FORCE RLS, 55000 over a Phase E row -- and otherwise gives the schema back.

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	weekLockFiguresFile = "00163_freeze_the_overtime_figures.sql"
	weekLockPlannedFile = "00164_freeze_the_planned_minutes.sql"
	// weekLockFiguresMigration and weekLockPlannedMigration are their numbers: each Down refuses over a Phase E row,
	// which the grid's lock tests commit (the identity walk sets them aside, aiLaterMigrations).
	weekLockFiguresMigration = 163
	weekLockPlannedMigration = 164
	// wlFiguresInsertSQL writes one snapshot person with every Phase E column named.
	wlFiguresInsertSQL = `INSERT INTO work_week_lock_people (tenant_id, lock_id, employee_id, total_minutes, rows_seen, home,
	                          figures_version, worked_minutes, unbucketed, credit_days, owed_minutes, overtime_applies, planned_minutes)
	                      VALUES ($1, $2, $3, 0, 0, $4, $5, $6, $7, $8, $9, $10, $11)`
)

// wlFiguresColumns are 00163's and 00164's columns.
var wlFiguresColumns = []string{"figures_version", "worked_minutes", "unbucketed", "credit_days", "owed_minutes", "overtime_applies", "planned_minutes"}

// wlShape is one snapshot person's Phase E columns; nil is NULL.
type wlShape struct {
	home                                                     bool
	version, worked, unbucketed, credit, owed, applies, plan any
}

// insert writes s for KM's eOther under lock (as the owner) and returns the database's answer.
func (s wlShape) insert(t *testing.T, ctx context.Context, tx pgx.Tx, w wlWorld, lock any) error {
	t.Helper()
	return opTry(t, ctx, tx, wlFiguresInsertSQL, w.km, lock, w.eOther, s.home, s.version, s.worked, s.unbucketed, s.credit,
		s.owed, s.applies, s.plan)
}

// TestWeekLock00163_TheChecksRefuseEachShape (M17-38 choice 10, M17-39 choice 6): the shapes the freezer writes pass --
// a Phase D row (every column NULL), version 1 and version 2 home rows with the bit on and off, version 1 and 2 visitor
// rows -- and each named CHECK refuses its own shape by name. visitor_has_no_fixed is the one CHECK another covers
// (visitor_has_no_week also refuses a visitor's owed minutes), so it is measured with that one set aside in a savepoint.
func TestWeekLock00163_TheChecksRefuseEachShape(t *testing.T) {
	ctx, tx := opTx(t)
	// The set-aside CHECK below is an ALTER TABLE (ACCESS EXCLUSIVE): the lock writers queue behind this test, not
	// the other way round.
	lockForDowns(t, ctx, tx, weekLockTables)
	w := wlNewWorld(t, ctx, tx)
	lock := w.event(t, ctx, tx, "lock")
	passes := []struct {
		name  string
		shape wlShape
	}{
		{"a Phase D home row", wlShape{home: true}},
		{"a Phase D visitor row", wlShape{}},
		{"version 1, home, eligible", wlShape{home: true, version: 1, worked: 2400, unbucketed: 0, credit: 1, owed: 2000, applies: true}},
		{"version 1, home, not eligible", wlShape{home: true, version: 1, worked: 2400, unbucketed: 2, credit: 0, applies: false}},
		{"version 1, visitor", wlShape{version: 1, applies: true}},
		{"version 2, home, eligible", wlShape{home: true, version: 2, worked: 0, unbucketed: 0, credit: 7, owed: 0, applies: true, plan: 0}},
		{"version 2, visitor", wlShape{version: 2, applies: false, plan: 480}},
	}
	for _, c := range passes {
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) { mlPasses(t, c.shape.insert(t, ctx, sp, w, lock), c.name) })
	}
	home1 := func(edit func(*wlShape)) wlShape {
		s := wlShape{home: true, version: 1, worked: 2400, unbucketed: 0, credit: 1, owed: 2000, applies: true}
		edit(&s)
		return s
	}
	refusals := []struct {
		name, constraint string
		shape            wlShape
	}{
		{"an unknown version", "work_week_lock_people_version_known", home1(func(s *wlShape) { s.version = 3 })},
		{"a Phase D row with a figure", "work_week_lock_people_pre_phase_e", wlShape{home: true, worked: 10}},
		{"a Phase D row with the bit", "work_week_lock_people_pre_phase_e", wlShape{applies: true}},
		{"a home row without its credit days", "work_week_lock_people_home_frozen", home1(func(s *wlShape) { s.credit = nil })},
		{"a home row without its worked minutes", "work_week_lock_people_home_frozen", home1(func(s *wlShape) { s.worked = nil })},
		{"a home row without the bit", "work_week_lock_people_home_frozen", home1(func(s *wlShape) { s.applies, s.owed = nil, nil })},
		{"an eligible home row without its owed minutes", "work_week_lock_people_owed_iff_applies", home1(func(s *wlShape) { s.owed = nil })},
		{"an ineligible home row with owed minutes", "work_week_lock_people_owed_iff_applies", home1(func(s *wlShape) { s.applies = false })},
		{"a visitor row with worked minutes", "work_week_lock_people_visitor_has_no_week", wlShape{version: 1, applies: true, worked: 60}},
		{"a visitor row with credit days", "work_week_lock_people_visitor_has_no_week", wlShape{version: 1, applies: true, credit: 1}},
		{"a versioned visitor row without the bit", "work_week_lock_people_visitor_has_no_week", wlShape{version: 1}},
		{"eight credit days", "work_week_lock_people_ranges", home1(func(s *wlShape) { s.credit = 8 })},
		{"negative worked minutes", "work_week_lock_people_ranges", home1(func(s *wlShape) { s.worked = -1 })},
		{"a negative unbucketed count", "work_week_lock_people_ranges", home1(func(s *wlShape) { s.unbucketed = -1 })},
		{"negative owed minutes", "work_week_lock_people_ranges", home1(func(s *wlShape) { s.owed = -1 })},
		{"version 2 without planned minutes", "work_week_lock_people_planned_from_v2", home1(func(s *wlShape) { s.version = 2 })},
		{"version 1 with planned minutes", "work_week_lock_people_planned_from_v2", home1(func(s *wlShape) { s.plan = 0 })},
		{"a Phase D row with planned minutes", "work_week_lock_people_planned_from_v2", wlShape{home: true, plan: 60}},
		{"negative planned minutes", "work_week_lock_people_planned_range", home1(func(s *wlShape) { s.version, s.plan = 2, -1 })},
	}
	for _, c := range refusals {
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) { opWantConstraint(t, c.shape.insert(t, ctx, sp, w, lock), c.constraint, c.name) })
	}
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		aiExec(t, ctx, sp, `ALTER TABLE work_week_lock_people DROP CONSTRAINT work_week_lock_people_visitor_has_no_week`)
		opWantConstraint(t, wlShape{version: 2, applies: true, owed: 60, plan: 0}.insert(t, ctx, sp, w, lock),
			"work_week_lock_people_visitor_has_no_fixed", "a visitor row with owed minutes")
	})
}

// TestWeekLock00163_TheReach: tappa_app SELECTs and INSERTs every new column and UPDATEs none (the table stays
// append-only, 00161); the snapshot's other columns keep 00161's reach.
func TestWeekLock00163_TheReach(t *testing.T) {
	ctx, tx := opTx(t)
	for _, col := range append([]string{"total_minutes", "home"}, wlFiguresColumns...) {
		for _, c := range []struct {
			priv string
			want bool
		}{{"SELECT", true}, {"INSERT", true}, {"UPDATE", false}} {
			var has bool
			if err := tx.QueryRow(ctx, `SELECT has_column_privilege('tappa_app', 'public.work_week_lock_people', $1, $2)`, col, c.priv).Scan(&has); err != nil {
				t.Fatal(err)
			}
			if has != c.want {
				t.Errorf("tappa_app %s on work_week_lock_people.%s: %v, want %v", c.priv, col, has, c.want)
			}
		}
	}
}

// wlColumns is how many of the Phase E columns the table has.
func wlColumns(t *testing.T, ctx context.Context, tx pgx.Tx) int64 {
	t.Helper()
	return opInt(t, ctx, tx, `SELECT count(*) FROM pg_attribute WHERE attrelid = 'public.work_week_lock_people'::regclass
	                            AND attname = ANY ($1) AND NOT attisdropped`, wlFiguresColumns)
}

// wlDownAsApp runs down as tappa_app and fails unless it is the runner guard's 42501 naming file's number.
func wlDownAsApp(t *testing.T, ctx context.Context, tx pgx.Tx, down, number string) {
	t.Helper()
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		err := opAs(t, ctx, sp, "tappa_app", func(app pgx.Tx) error {
			_, err := app.Conn().PgConn().Exec(ctx, down).ReadAll()
			return err
		})
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != sqlstateInsufficientPrivi || !strings.Contains(pg.Message, "migration "+number+" Down: the running role") {
			t.Fatalf("the Down as tappa_app answered %v, want 42501 naming %s's runner guard", err, number)
		}
	})
}

// wlDownRefused runs down and fails unless it is the row guard's 55000 with want in its message.
func wlDownRefused(t *testing.T, ctx context.Context, tx pgx.Tx, down, want, what string) {
	t.Helper()
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		err := opTry(t, ctx, sp, down)
		opWant(t, err, "55000", what)
		if _, msg := opCode(err); !strings.Contains(msg, want) || !strings.Contains(msg, "Nothing was changed.") {
			t.Errorf("%s: %q, want it to say %q and that nothing was changed", what, msg, want)
		}
	})
}

// TestWeekLock00164_TheDown (M17-39 choice 6): as tappa_app the Down is refused (42501) and the column stays; over a
// version 2 row it is refused for good (55000) -- a version 1 row does not stop it (it fits the narrower set); with no
// version 2 row it drops planned_minutes and narrows _version_known back to (1); the Up gives both back. In the test's
// rolled-back transaction, under lockForDowns.
func TestWeekLock00164_TheDown(t *testing.T) {
	ctx, tx := opTx(t)
	up, down := opMigrationSections(t, weekLockPlannedFile)
	lockForDowns(t, ctx, tx, weekLockTables)
	aiExec(t, ctx, tx, weekLockSetAsideSQL)
	w := wlNewWorld(t, ctx, tx)
	lock := w.event(t, ctx, tx, "lock")
	wlDownAsApp(t, ctx, tx, down, "00164")
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		mlPasses(t, wlShape{version: 2, applies: true, plan: 60}.insert(t, ctx, sp, w, lock), "PREMISE: a version 2 row")
		wlDownRefused(t, ctx, sp, down, "holds version 2 Phase E figures; going down would lose them", "the Down over a version 2 row")
	})
	if n := wlColumns(t, ctx, tx); n != 7 {
		t.Fatalf("%d of the seven Phase E columns after the refused Downs, want 7", n)
	}
	mlPasses(t, wlShape{version: 1, applies: true}.insert(t, ctx, tx, w, lock), "PREMISE: a version 1 row")
	aiExec(t, ctx, tx, down)
	if n := wlColumns(t, ctx, tx); n != 6 {
		t.Errorf("%d Phase E columns after the Down, want 00163's six", n)
	}
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		opWantConstraint(t, opTry(t, ctx, sp, `INSERT INTO work_week_lock_people (tenant_id, lock_id, employee_id, total_minutes, rows_seen, home, figures_version, overtime_applies)
		                                       VALUES ($1, $2, $3, 0, 0, false, 2, true)`, w.km, lock, w.eHead),
			"work_week_lock_people_version_known", "version 2 after the Down")
	})
	aiExec(t, ctx, tx, up)
	if n := wlColumns(t, ctx, tx); n != 7 {
		t.Errorf("%d Phase E columns after the Up again, want 7", n)
	}
}

// TestWeekLock00163_TheDown (M17-38 choice 10): 00164 goes down first, as goose would. As tappa_app 00163's Down is
// refused (42501); over any Phase E row -- a version 1 row here -- it is refused for good (55000, "holds Phase E figures;
// going down would lose them"); over a Phase D row alone it drops the six columns and their CHECKs; the Up gives them
// back. In the test's rolled-back transaction, under lockForDowns.
func TestWeekLock00163_TheDown(t *testing.T) {
	ctx, tx := opTx(t)
	up, down := opMigrationSections(t, weekLockFiguresFile)
	plannedUp, plannedDown := opMigrationSections(t, weekLockPlannedFile)
	lockForDowns(t, ctx, tx, weekLockTables)
	aiExec(t, ctx, tx, weekLockSetAsideSQL)
	aiExec(t, ctx, tx, plannedDown)
	w := wlNewWorld(t, ctx, tx)
	lock := w.event(t, ctx, tx, "lock")
	// Six columns named: 00164's Down above dropped planned_minutes, which wlFiguresInsertSQL names.
	mlPasses(t, opTry(t, ctx, tx, `INSERT INTO work_week_lock_people (tenant_id, lock_id, employee_id, total_minutes, rows_seen, home)
	                               VALUES ($1, $2, $3, 0, 0, true)`, w.km, lock, w.eOther), "PREMISE: a Phase D row")
	wlDownAsApp(t, ctx, tx, down, "00163")
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		mlPasses(t, opTry(t, ctx, sp, `INSERT INTO work_week_lock_people (tenant_id, lock_id, employee_id, total_minutes, rows_seen, home, figures_version, overtime_applies)
		                               VALUES ($1, $2, $3, 0, 0, false, 1, false)`, w.km, lock, w.eHead), "PREMISE: a version 1 visitor row")
		wlDownRefused(t, ctx, sp, down, "work_week_lock_people holds Phase E figures; going down would lose them", "the Down over a Phase E row")
	})
	if n := wlColumns(t, ctx, tx); n != 6 {
		t.Fatalf("%d of 00163's six columns after the refused Downs, want 6", n)
	}
	aiExec(t, ctx, tx, down)
	if n := wlColumns(t, ctx, tx); n != 0 {
		t.Errorf("%d Phase E columns after the Down, want 0", n)
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM pg_constraint WHERE conrelid = 'public.work_week_lock_people'::regclass
	                            AND conname = ANY ($1)`, []string{"work_week_lock_people_version_known", "work_week_lock_people_pre_phase_e",
		"work_week_lock_people_home_frozen", "work_week_lock_people_owed_iff_applies", "work_week_lock_people_visitor_has_no_week",
		"work_week_lock_people_ranges"}); n != 0 {
		t.Errorf("%d of 00163's CHECKs after the Down, want 0", n)
	}
	aiExec(t, ctx, tx, up)
	aiExec(t, ctx, tx, plannedUp)
	if n := wlColumns(t, ctx, tx); n != 7 {
		t.Errorf("%d Phase E columns after both Ups again, want 7", n)
	}
}
