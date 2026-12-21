package db

// shiftplanlock_test.go -- migration 00143 (M17-12 round 2, ADR 0052 "M17-12 uygulama notu" madde 12): the plan
// lock measured again at commit (two DEFERRABLE INITIALLY DEFERRED constraint triggers binding 00142's
// shift_plan_week_is_open), the keys' referencing side indexed, and the reach read back at migration time.
// Everything runs in opTx's transaction, rolled back, unless a test says otherwise.

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const shiftPlanLockFile = "00143_hold_the_plan_lock_at_commit.sql"

// shiftPlanLockDownTables are what 00143's Down locks, in one statement (sorted): the four tables alone.
var shiftPlanLockDownTables = []string{"planned_shifts", "shift_log", "shift_template_slots", "shift_templates"}

// shiftPlanLockSection is the n-th (from 0) StatementBegin/StatementEnd block of section.
func shiftPlanLockSection(t *testing.T, section string, n int) string {
	t.Helper()
	parts := strings.Split(section, "-- +goose StatementBegin")
	if len(parts) <= n+1 {
		t.Fatalf("PREMISE: the section has %d statement block(s), not %d", len(parts)-1, n+1)
	}
	block, _, ok := strings.Cut(parts[n+1], "-- +goose StatementEnd")
	if !ok {
		t.Fatalf("PREMISE: statement block %d has no end", n)
	}
	return block
}

// TestShiftPlan00143_TheWeekIsMeasuredAgainAtCommit (D2): the commit-time triggers run 00142's measurement once
// more when the transaction commits. The clock (clock_timestamp()) is not the test's to move, so the case "written
// while the week was open, committed after its Monday began" is built the other way round: the row of a locked
// week is written where the INSERT-time belt does not bind (the owner), and the deferred check is fired as tappa_app
// -- with SET CONSTRAINTS ... IMMEDIATE in a savepoint, and by a REAL commit on a connection of its own, the
// fixture with it. Each is TS001 on shift_plan_week_is_open; the controls: the same fire as the owner passes (choice
// 6), and tappa_app's row of an open week passes. The same for a removal of a locked week's row.
func TestShiftPlan00143_TheWeekIsMeasuredAgainAtCommit(t *testing.T) {
	ctx, tx := opTx(t)
	w := planNewWorld(t, ctx, tx)
	locked, open := planWeek(t, 0).Monday().String(), planWeek(t, 2).Monday().String()
	want := func(err error, what string) {
		t.Helper()
		unitWantConstraint(t, err, sqlstateWeekLocked, "shift_plan_week_is_open", what)
	}
	// A SET CONSTRAINTS made in a savepoint that is RELEASED outlives the rollback of the savepoint around it
	// (measured in CI: the control's IMMEDIATE left the removal's trigger firing at once, as the owner), so every
	// savepoint below puts the two back to DEFERRED before it ends.
	const deferBoth = `SET CONSTRAINTS planned_shifts_week_is_still_open, shift_log_week_is_still_open DEFERRED`
	fireAsApp := func(name string) error {
		return planApp(t, ctx, tx, w.tenant, w.owner, func(app pgx.Tx) error {
			_, err := app.Exec(ctx, `SET CONSTRAINTS `+name+` IMMEDIATE`)
			return err
		})
	}

	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		planOwnerWrite(t, ctx, sp, w, w.venue, nil, locked)
		want(fireAsApp("planned_shifts_week_is_still_open"), "a locked week's row, checked as tappa_app at commit")
		if err := opTry(t, ctx, sp, `SET CONSTRAINTS planned_shifts_week_is_still_open IMMEDIATE`); err != nil {
			t.Errorf("the control (the same row, checked as the owner): %v", err)
		}
		aiExec(t, ctx, sp, deferBoth)
	})
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		if err := planApp(t, ctx, sp, w.tenant, w.owner, func(app pgx.Tx) error {
			if _, _, err := planWrite(ctx, app, w.tenant, w.employee, w.venue, nil, open, w.owner); err != nil {
				return err
			}
			if _, err := app.Exec(ctx, `SET CONSTRAINTS planned_shifts_week_is_still_open, shift_log_week_is_still_open IMMEDIATE`); err != nil {
				return err
			}
			_, err := app.Exec(ctx, deferBoth)
			return err
		}); err != nil {
			t.Errorf("the control (tappa_app's row of an open week, checked at commit): %v", err)
		}
		aiExec(t, ctx, sp, deferBoth)
	})
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		_, shift := planOwnerWrite(t, ctx, sp, w, w.venue, nil, locked)
		var parent uuid.UUID
		if err := sp.QueryRow(ctx, planParentSQL, w.tenant, w.venue, nil, w.owner).Scan(&parent); err != nil {
			t.Fatal(err)
		}
		aiExec(t, ctx, sp, planChildSQL, w.tenant, parent, "removed", w.venue, nil, shift, w.owner)
		// PREMISE: the event is still pending -- TRUNCATE refuses a table with one (55006) before its own guard.
		opWant(t, opTry(t, ctx, sp, `TRUNCATE shift_log`), "55006", "PREMISE: the removal's commit-time check is pending")
		want(fireAsApp("shift_log_week_is_still_open"), "a removal of a locked week's row, checked as tappa_app at commit")
		if err := opTry(t, ctx, sp, `SET CONSTRAINTS shift_log_week_is_still_open IMMEDIATE`); err != nil {
			t.Errorf("the control (the same removal, checked as the owner): %v", err)
		}
		aiExec(t, ctx, sp, deferBoth)
	})

	conn, err := pgx.Connect(ctx, opOwnerDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := conn.Close(context.Background()); err != nil {
			t.Logf("close: %v", err)
		}
	}()
	committing, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rw := planNewWorld(t, ctx, committing)
	if _, _, err := planWrite(ctx, committing, rw.tenant, rw.employee, rw.venue, nil, locked, rw.owner); err != nil {
		t.Fatalf("PREMISE: the owner's write of a locked week: %v", err)
	}
	aiExec(t, ctx, committing, `SET LOCAL SESSION AUTHORIZATION tappa_app`)
	aiExec(t, ctx, committing, `SELECT set_config('app.tenant_id', $1, true)`, rw.tenant.String())
	want(committing.Commit(ctx), "a real commit, as tappa_app, of a locked week's row")
	var left int64
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM tenants WHERE id = $1`, rw.tenant).Scan(&left); err != nil || left != 0 {
		t.Errorf("the refused commit left its fixture behind (%d tenant rows, %v)", left, err)
	}
}

// TestShiftPlan00143_EveryKeyIsIndexed (D1, D6): shift_templates has an unconditional index led by tenant_id, and
// every foreign key of the four tables has a whole (not partial) index whose leading columns are the key's -- but
// the two 00143 names: shift_log's shift key and its template key.
func TestShiftPlan00143_EveryKeyIsIndexed(t *testing.T) {
	ctx, tx := opTx(t)
	if opInt(t, ctx, tx, `SELECT count(*) FROM pg_index i
	                        JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = i.indkey[0]
	                       WHERE i.indrelid = 'public.shift_templates'::regclass AND a.attname = 'tenant_id' AND i.indpred IS NULL`) == 0 {
		t.Error("shift_templates has no unconditional index led by tenant_id")
	}
	rows, err := tx.Query(ctx, `
		SELECT c.conname FROM pg_constraint c
		 WHERE c.contype = 'f'
		   AND c.conrelid IN ('public.planned_shifts'::regclass, 'public.shift_log'::regclass,
		                      'public.shift_templates'::regclass, 'public.shift_template_slots'::regclass)
		   AND NOT EXISTS (
		       SELECT 1 FROM pg_index i
		        WHERE i.indrelid = c.conrelid AND i.indpred IS NULL
		          AND i.indnkeyatts >= cardinality(c.conkey)
		          AND (SELECT array_agg(u.k ORDER BY u.k) FROM unnest(i.indkey::int2[]) WITH ORDINALITY AS u(k, ord)
		                WHERE u.ord <= cardinality(c.conkey))
		              = (SELECT array_agg(k ORDER BY k) FROM unnest(c.conkey) AS k))
		 ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"shift_log_shift_fk", "shift_log_template_fk"}; !slices.Equal(got, want) {
		t.Errorf("the keys with no index on the referencing side are %v, want %v", got, want)
	}
	// The positive control: 00142 alone left the department keys bare (the query sees an index, not a name).
	var n int64
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM pg_indexes WHERE schemaname = 'public'
	                              AND indexname IN ('planned_shifts_tenant_department_idx', 'shift_log_tenant_department_idx',
	                                                'shift_templates_tenant_department_idx', 'shift_templates_tenant_location_idx')`).Scan(&n); err != nil || n != 4 {
		t.Errorf("00143's department and template indexes: %d of 4 (%v)", n, err)
	}
}

// TestShiftPlan00143_TheReachIsReadBack (D3): the Up's self-check refuses (55000, its own sentence) each widening --
// a DELETE (granted, or held through a role tappa_app is a member of), a TRUNCATE, a TRIGGER, a column UPDATE other
// than shift_templates.deleted_by, an INSERT of every listed id, created_at and deletion column, a privilege of
// tappa_resolver, tappa_identitydefiner, tappa_holdingdefiner, tappa_feedwriter or PUBLIC, a table that is no longer
// ENABLE or FORCE ROW LEVEL SECURITY or has lost its policy -- and passes on the schema as migrated (the CONTROL). Every widening is rolled back with its savepoint (the role
// too: CREATE ROLE is transactional).
func TestShiftPlan00143_TheReachIsReadBack(t *testing.T) {
	ctx, tx := opTx(t)
	up, _ := opMigrationSections(t, shiftPlanLockFile)
	check := shiftPlanLockSection(t, up, 1)
	if !strings.Contains(check, "has_any_column_privilege") {
		t.Fatalf("PREMISE: the Up's second block is not the self-check")
	}
	lockForDowns(t, ctx, tx, shiftPlanLockDownTables)
	if err := holdingNestedRun(t, ctx, tx, check); err != nil {
		t.Fatalf("the CONTROL (the schema as migrated): %v", err)
	}
	for _, c := range []struct{ what, setup, sentence string }{
		{"a DELETE of the plan", `GRANT DELETE ON planned_shifts TO tappa_app`, "tappa_app reaches the shift plan beyond"},
		{"an UPDATE of a template's name", `GRANT UPDATE (name) ON shift_templates TO tappa_app`, "tappa_app reaches the shift plan beyond"},
		{"an UPDATE of a log entry", `GRANT UPDATE (kind) ON shift_log TO tappa_app`, "tappa_app reaches the shift plan beyond"},
		{"an INSERT of deleted_at", `GRANT INSERT (deleted_at) ON shift_templates TO tappa_app`, "tappa_app reaches the shift plan beyond"},
		{"a REFERENCES on the slots", `GRANT REFERENCES (id) ON shift_template_slots TO tappa_app`, "tappa_app reaches the shift plan beyond"},
		{"the resolver's SELECT", `GRANT SELECT (id) ON shift_log TO tappa_resolver`, "tappa_feedwriter holds a privilege"},
		{"PUBLIC's SELECT", `GRANT SELECT (id) ON shift_templates TO PUBLIC`, "tappa_feedwriter holds a privilege"},
		{"no FORCE on the slots", `ALTER TABLE shift_template_slots NO FORCE ROW LEVEL SECURITY`, "is not ENABLE and FORCE ROW LEVEL SECURITY"},
		// M17-14 (M17-12's second security round, hand-over (b)): further arms of the three IFs, one widening each.
		{"a TRUNCATE of the plan", `GRANT TRUNCATE ON planned_shifts TO tappa_app`, "tappa_app reaches the shift plan beyond"},
		{"a TRIGGER on the log", `GRANT TRIGGER ON shift_log TO tappa_app`, "tappa_app reaches the shift plan beyond"},
		{"an INSERT of a row's id", `GRANT INSERT (id) ON planned_shifts TO tappa_app`, "tappa_app reaches the shift plan beyond"},
		{"an INSERT of a log entry's created_at", `GRANT INSERT (created_at) ON shift_log TO tappa_app`, "tappa_app reaches the shift plan beyond"},
		{"an UPDATE of a plan row's times", `GRANT UPDATE (start_time) ON planned_shifts TO tappa_app`, "tappa_app reaches the shift plan beyond"},
		{"an UPDATE of a slot", `GRANT UPDATE (off_code) ON shift_template_slots TO tappa_app`, "tappa_app reaches the shift plan beyond"},
		{"a DELETE through a role membership", `CREATE ROLE zz_m17_14_plan_reach NOLOGIN NOSUPERUSER NOBYPASSRLS;
		    GRANT DELETE ON shift_templates TO zz_m17_14_plan_reach;
		    GRANT zz_m17_14_plan_reach TO tappa_app`, "tappa_app reaches the shift plan beyond"},
		{"the feed writer's SELECT", `GRANT SELECT (id) ON planned_shifts TO tappa_feedwriter`, "tappa_feedwriter holds a privilege"},
		{"the plan's policy dropped", `DROP POLICY planned_shifts_tenant_isolation ON planned_shifts`, "is not ENABLE and FORCE ROW LEVEL SECURITY"},
		{"no RLS on the log", `ALTER TABLE shift_log DISABLE ROW LEVEL SECURITY`, "is not ENABLE and FORCE ROW LEVEL SECURITY"},
		// M17-14 round 2 (the third eye's DÜŞÜK finding): the arms still uncovered. PUBLIC's DELETE, TRUNCATE and
		// TRIGGER reach tappa_app too (every role holds PUBLIC's grants), so the earlier tappa_app arm answers first --
		// the refusal is the point; the PUBLIC arm of the third IF stands behind it.
		{"PUBLIC's DELETE", `GRANT DELETE ON planned_shifts TO PUBLIC`, "tappa_app reaches the shift plan beyond"},
		{"PUBLIC's TRUNCATE", `GRANT TRUNCATE ON shift_log TO PUBLIC`, "tappa_app reaches the shift plan beyond"},
		{"PUBLIC's TRIGGER", `GRANT TRIGGER ON shift_template_slots TO PUBLIC`, "tappa_app reaches the shift plan beyond"},
		{"the identity definer's SELECT", `GRANT SELECT (id) ON planned_shifts TO tappa_identitydefiner`, "tappa_feedwriter holds a privilege"},
		{"the holding definer's DELETE", `GRANT DELETE ON shift_log TO tappa_holdingdefiner`, "tappa_feedwriter holds a privilege"},
		{"an INSERT of a log entry's id", `GRANT INSERT (id) ON shift_log TO tappa_app`, "tappa_app reaches the shift plan beyond"},
		{"an INSERT of a template's id", `GRANT INSERT (id) ON shift_templates TO tappa_app`, "tappa_app reaches the shift plan beyond"},
		{"an INSERT of a template's created_at", `GRANT INSERT (created_at) ON shift_templates TO tappa_app`, "tappa_app reaches the shift plan beyond"},
		{"an INSERT of a template's deleted_by", `GRANT INSERT (deleted_by) ON shift_templates TO tappa_app`, "tappa_app reaches the shift plan beyond"},
		{"an INSERT of a slot's id", `GRANT INSERT (id) ON shift_template_slots TO tappa_app`, "tappa_app reaches the shift plan beyond"},
	} {
		t.Run(c.what, func(t *testing.T) {
			aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
				aiExec(t, ctx, sp, c.setup)
				err := holdingNestedRun(t, ctx, sp, check)
				var pg *pgconn.PgError
				if !errors.As(err, &pg) || pg.Code != sqlstatePrerequisiteState || !strings.Contains(pg.Message, c.sentence) {
					t.Errorf("the self-check beside %s = %v, want 55000 with %q", c.what, err, c.sentence)
				}
			})
		})
	}
}

// TestShiftPlan00143_OpensWithASecondsLockTimeout: both sections open with lock_timeout.
func TestShiftPlan00143_OpensWithASecondsLockTimeout(t *testing.T) {
	const want = "SET LOCAL lock_timeout = '1s';"
	up, down := opMigrationSections(t, shiftPlanLockFile)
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
			t.Errorf("%s's %s opens with %q, want %q", shiftPlanLockFile, name, first, want)
		}
	}
}

// TestShiftPlan00143_TheDownAndTheUp: the Down names the four tables alone (the PREMISE, read from its text) and
// takes the two commit-time triggers and the eight indexes away while 00142's INSERT-time belt stays; the Up at HEAD
// refuses (55000, "already there"), the Up after the Down builds them again (the CONTROL), and the Up without 00142's
// tables refuses (55000, "Migrate in order").
//
// WHAT THE LOCK MEASUREMENT SAYS (M17-14, M17-12's second security round, hand-over (c)): lockForDowns holds ACCESS
// EXCLUSIVE on 00142's NINE Down tables (shiftPlanDownTables -- the four and admin_users, departments, employees,
// locations, tenants) from the start, because the case without 00142's tables walks 00142's Down too. A lock 00143's
// sections take on any of the nine is in a mode this backend already holds or a weaker one, so pg_locks cannot tell
// it from lockForDowns' own; strongTableLocksOutside therefore excludes the nine, and what it measures is "no strong
// lock outside the nine" -- NOT "outside the four". That the Down touches the four alone is the text's (downTables,
// the PREMISE); that the Up does is 00143's statements, read in review: every one names a table of the four.
func TestShiftPlan00143_TheDownAndTheUp(t *testing.T) {
	ctx, tx := opTx(t)
	up, down := opMigrationSections(t, shiftPlanLockFile)
	got := downTables(down)
	slices.Sort(got)
	got = slices.Compact(got)
	if !slices.Equal(got, shiftPlanLockDownTables) {
		t.Fatalf("PREMISE: downTables found %v in 00143's Down, want %v", got, shiftPlanLockDownTables)
	}
	// 00144 (M17-20): the walk below runs its Down before 00142's, so its tables are locked from the start too.
	lockForDowns(t, ctx, tx, leaveWith(shiftPlanDownTables))
	refused := func(err error, sentence, what string) {
		t.Helper()
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != sqlstatePrerequisiteState || !strings.Contains(pg.Message, sentence) {
			t.Errorf("%s = %v, want 55000 with %q", what, err, sentence)
		}
	}
	refused(holdingNestedRun(t, ctx, tx, up), "are already there", "the Up at HEAD")

	const triggers = `SELECT count(*) FROM pg_trigger WHERE tgname IN ('planned_shifts_week_is_still_open', 'shift_log_week_is_still_open')`
	const indexes = `SELECT count(*) FROM pg_indexes WHERE schemaname = 'public' AND indexname IN (
	    'shift_templates_tenant_location_idx', 'planned_shifts_tenant_department_idx', 'planned_shifts_tenant_writer_idx',
	    'shift_log_tenant_department_idx', 'shift_templates_tenant_department_idx', 'shift_templates_tenant_writer_idx',
	    'shift_templates_tenant_deleter_idx', 'shift_template_slots_tenant_employee_idx')`
	if opInt(t, ctx, tx, triggers) != 2 || opInt(t, ctx, tx, indexes) != 8 {
		t.Fatalf("PREMISE: 00143's two triggers and eight indexes are not all there at HEAD")
	}
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		opRunSection(t, ctx, sp, down, "00143 Down")
		if n := opInt(t, ctx, sp, triggers); n != 0 {
			t.Errorf("after 00143's Down %d of its triggers are still there", n)
		}
		if n := opInt(t, ctx, sp, indexes); n != 0 {
			t.Errorf("after 00143's Down %d of its indexes are still there", n)
		}
		if n := opInt(t, ctx, sp, `SELECT count(*) FROM pg_trigger WHERE tgname IN ('planned_shifts_week_is_open', 'shift_log_week_is_open')`); n != 2 {
			t.Errorf("after 00143's Down %d of 00142's INSERT-time lock triggers, want 2", n)
		}
		if extra := strongTableLocksOutside(t, ctx, sp, leaveWith(shiftPlanDownTables)); len(extra) > 0 {
			t.Errorf("the Down took a strong lock on %v, outside 00142's nine Down tables (held since lockForDowns)", extra)
		}
		aiSavepoint(t, ctx, sp, func(sp2 pgx.Tx) {
			aiExec(t, ctx, sp2, shiftPlanSetAsideSQL)
			leaveDownFirst(t, ctx, sp2)
			_, down42 := opMigrationSections(t, shiftPlanFile)
			opRunSection(t, ctx, sp2, down42, "00142 Down")
			refused(holdingNestedRun(t, ctx, sp2, up), "Migrate in order", "the Up without 00142's tables")
		})
		opRunSection(t, ctx, sp, up, "00143 Up again")
		if opInt(t, ctx, sp, triggers) != 2 || opInt(t, ctx, sp, indexes) != 8 {
			t.Error("after the Up again 00143's triggers and indexes are not all there")
		}
		if extra := strongTableLocksOutside(t, ctx, sp, leaveWith(shiftPlanDownTables)); len(extra) > 0 {
			t.Errorf("the Down and the Up took a strong lock on %v, outside 00142's nine Down tables (held since lockForDowns)", extra)
		}
	})
}
