package db

// worklock_test.go -- M17-31's migrations 00161 and 00162 on real Postgres: the week lock's three tables are born with the
// five (tenant_id, ENABLE + FORCE RLS, the policy, the tenant index, the narrow GRANTs) and are append-only for every
// role; the snapshot is sealed to its lock's own transaction; the belts refuse a manual record, a review, a void and a
// leave record in a locked unit-week -- by name, with the week and the unit in the DETAIL -- and let a tap through (00162
// is WHEN channel = 'manual'); a declared writer's undeclared unit-week is its own refusal; an unlock opens the week; a
// unit row after the first is not backdated; the Down refuses over a lock and gives the schema back.

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	weekLockFile     = "00161_lock_a_units_week.sql"
	weekLockManualUp = "00162_hold_a_manual_record_to_its_week.sql"
	// weekLockMigration is 00161's number: its Down refuses while a lock event exists, and the worklock domain's tests
	// commit them.
	weekLockMigration = 161
	weekLockEventSQL  = `INSERT INTO work_week_locks (tenant_id, location_id, department_id, week_start, action, actor_id)
	                     VALUES ($1, $2, NULL, $3::date, $4, $5) RETURNING id`
)

// weekLockSetAsideSQL lifts 00161's Down refusal inside a walk's transaction: every lock event and its snapshot. The
// tables are append-only for every role (tappa_forbid_mutation), so the triggers are set aside for the statements; the
// rollback brings the rows back.
const weekLockSetAsideSQL = `SET LOCAL session_replication_role = replica;
DELETE FROM public.work_week_lock_days;
DELETE FROM public.work_week_lock_people;
DELETE FROM public.work_week_locks;
SET LOCAL session_replication_role = origin;`

// weekLockTables are the three tables 00161 creates.
var weekLockTables = []string{"work_week_locks", "work_week_lock_days", "work_week_lock_people"}

// wlWorld is mlWorld with eOther's dated home unit at KM's venue (from eight weeks back) and the moment the probes write
// at: a minute ago, its local Monday the week the tests lock.
type wlWorld struct {
	mlWorld
	at     time.Time
	monday string
}

func wlNewWorld(t *testing.T, ctx context.Context, tx pgx.Tx) wlWorld {
	t.Helper()
	w := wlWorld{mlWorld: mlNewWorld(t, ctx, tx), at: time.Now().Add(-time.Minute).UTC().Truncate(time.Microsecond)}
	if err := tx.QueryRow(ctx, `SELECT date_trunc('week', ($1::timestamptz AT TIME ZONE t.timezone))::date::text FROM tenants t WHERE t.id = $2`,
		w.at, w.km).Scan(&w.monday); err != nil {
		t.Fatalf("PREMISE: the probe's Monday: %v", err)
	}
	aiExec(t, ctx, tx, `INSERT INTO employee_unit_assignments (tenant_id, employee_id, location_id, effective_from, source)
	                    VALUES ($1, $2, $3, $4::date - 56, 'backfill')`, w.km, w.eOther, w.kmVenue, w.monday)
	return w
}

// event writes a lock or unlock event of KM's venue unit in the probe's week, as the owner.
func (w wlWorld) event(t *testing.T, ctx context.Context, tx pgx.Tx, action string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := tx.QueryRow(ctx, weekLockEventSQL, w.km, w.kmVenue, w.monday, action, w.owner).Scan(&id); err != nil {
		t.Fatalf("PREMISE: the owner's %s event: %v", action, err)
	}
	return id
}

// record writes a record of eOther at the probe's moment, as the owner (a tap channel: 00162 does not bind it).
func (w wlWorld) record(t *testing.T, ctx context.Context, tx pgx.Tx, verdict string) uuid.UUID {
	t.Helper()
	aiExec(t, ctx, tx, `SELECT set_config('app.tenant_id', $1, true)`, w.km.String())
	defer aiExec(t, ctx, tx, `SELECT set_config('app.tenant_id', '', true)`)
	var id uuid.UUID
	if err := tx.QueryRow(ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type)
	                            VALUES ($1, $2, $3, $4, $5, 'qr', 'in') RETURNING id`, w.km, w.eOther, w.kmVenue, w.at, verdict).Scan(&id); err != nil {
		t.Fatalf("a %s record: %v", verdict, err)
	}
	return id
}

// wlLocked fails unless err is 00161's refusal in state, naming the probe's week and KM's venue unit.
func wlLocked(t *testing.T, err error, w wlWorld, state, what string) {
	t.Helper()
	var pg *pgconn.PgError
	if !errors.As(err, &pg) {
		t.Errorf("%s: %v, want 55000 week_locked (state=%s)", what, err, state)
		return
	}
	if pg.Code != "55000" || pg.ConstraintName != "week_locked" || pg.Message != "week is locked" {
		t.Errorf("%s: %s %q (constraint %q), want 55000 \"week is locked\" (week_locked)", what, pg.Code, pg.Message, pg.ConstraintName)
	}
	want := "state=" + state
	if state != "undeclared" {
		want += " week_start=" + w.monday + " location_id=" + w.kmVenue.String() + " department_id=-"
	}
	if !strings.HasPrefix(pg.Detail, want) {
		t.Errorf("%s: DETAIL %q, want it to start %q", what, pg.Detail, want)
	}
	if strings.Contains(pg.Detail, w.eOther.String()) {
		t.Errorf("%s: the DETAIL names the person: %q", what, pg.Detail)
	}
}

// TestWeekLock00161_TheFiveAndTheReach: each table is ENABLE and FORCE ROW LEVEL SECURITY with the NULLIF policy and an
// index led by tenant_id; tappa_app holds SELECT and INSERT by column only -- never id, created_at or tx_id -- and no
// UPDATE, DELETE or TRUNCATE; no 00161 function is a definer; the trigger functions are executed by their owner only.
func TestWeekLock00161_TheFiveAndTheReach(t *testing.T) {
	ctx, tx := opTx(t)
	for _, table := range weekLockTables {
		if opInt(t, ctx, tx, `SELECT count(*) FROM pg_class WHERE oid = ('public.' || $1)::regclass AND relrowsecurity AND relforcerowsecurity`, table) != 1 {
			t.Errorf("%s is not ENABLE and FORCE ROW LEVEL SECURITY", table)
		}
		var qual, check string
		if err := tx.QueryRow(ctx, `SELECT coalesce(qual, ''), coalesce(with_check, '') FROM pg_policies WHERE tablename = $1 AND policyname = $1 || '_tenant_isolation'`, table).
			Scan(&qual, &check); err != nil {
			t.Fatalf("%s's policy: %v", table, err)
		}
		for _, s := range []string{qual, check} {
			if !strings.Contains(s, "NULLIF(current_setting('app.tenant_id'") || !strings.Contains(s, "tenant_id =") {
				t.Errorf("%s's policy expression %q is not the NULLIF form on tenant_id", table, s)
			}
		}
		if opInt(t, ctx, tx, `SELECT count(*) FROM pg_index i JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = i.indkey[0]
		                       WHERE i.indrelid = ('public.' || $1)::regclass AND a.attname = 'tenant_id'`, table) == 0 {
			t.Errorf("no index of %s is led by tenant_id", table)
		}
		for _, priv := range []string{"SELECT", "INSERT", "UPDATE", "DELETE", "TRUNCATE"} {
			var has bool
			if err := tx.QueryRow(ctx, `SELECT has_table_privilege('tappa_app', 'public.' || $1, $2)`, table, priv).Scan(&has); err != nil {
				t.Fatal(err)
			}
			if has {
				t.Errorf("tappa_app holds table-level %s on %s; want column grants only (SELECT, INSERT)", priv, table)
			}
		}
		for _, col := range []string{"id", "created_at", "tx_id"} {
			var has bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_attribute WHERE attrelid = ('public.' || $1)::regclass AND attname = $2)
			                              AND has_column_privilege('tappa_app', 'public.' || $1, $2, 'INSERT')`, table, col).Scan(&has); err != nil {
				t.Fatal(err)
			}
			if has {
				t.Errorf("tappa_app may INSERT %s.%s; the database writes it", table, col)
			}
		}
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM pg_proc WHERE proname LIKE 'tappa\_hr\_%' AND prosecdef`); n != 0 {
		t.Errorf("%d tappa_hr_* function(s) are SECURITY DEFINER; the week lock reads as its caller", n)
	}
	for _, f := range []string{"tappa_hr_punch_week_is_open()", "tappa_hr_leave_week_is_open()", "tappa_hr_unit_assignment_week_is_open()",
		"tappa_hr_day_cutoff_weeks_are_open()", "work_week_locks_belt()", "work_week_lock_snapshot_sealed()"} {
		var app bool
		if err := tx.QueryRow(ctx, `SELECT has_function_privilege('tappa_app', ('public.' || $1)::regprocedure, 'EXECUTE')`, f).Scan(&app); err != nil {
			t.Fatal(err)
		}
		if app {
			t.Errorf("tappa_app executes the trigger function %s; only its owner does", f)
		}
	}
	// 00162: the tap never meets the unit key -- the belt on transactions is WHEN channel = 'manual'.
	var def string
	if err := tx.QueryRow(ctx, `SELECT pg_get_triggerdef(oid) FROM pg_trigger WHERE tgrelid = 'public.transactions'::regclass AND tgname = 'transactions_hr_week_is_open'`).Scan(&def); err != nil {
		t.Fatalf("00162's trigger: %v", err)
	}
	if !strings.Contains(def, "BEFORE INSERT") || !strings.Contains(def, "WHEN ((new.channel = 'manual'::text))") {
		t.Errorf("00162's trigger is %q, want BEFORE INSERT ... WHEN ((new.channel = 'manual'::text))", def)
	}
}

// TestWeekLock00161_AppendOnlyForEveryRole: tappa_app holds no UPDATE or DELETE (42501); the owner is refused by
// tappa_forbid_mutation (23001), TRUNCATE too.
func TestWeekLock00161_AppendOnlyForEveryRole(t *testing.T) {
	ctx, tx := opTx(t)
	w := wlNewWorld(t, ctx, tx)
	lock := w.event(t, ctx, tx, "lock")
	// A row in each snapshot table: a row-level BEFORE UPDATE/DELETE trigger fires per row, so an empty table would
	// "accept" the owner's change (0 rows) and say nothing of the trigger.
	mlPasses(t, opTry(t, ctx, tx, `INSERT INTO work_week_lock_days (tenant_id, lock_id, employee_id, work_date, unit_minutes, elsewhere_minutes)
	                               VALUES ($1, $2, $3, $4::date, 480, 0)`, w.km, lock, w.eOther, w.monday), "PREMISE: a snapshot day")
	mlPasses(t, opTry(t, ctx, tx, `INSERT INTO work_week_lock_people (tenant_id, lock_id, employee_id, total_minutes, rows_seen, home)
	                               VALUES ($1, $2, $3, 480, 2, true)`, w.km, lock, w.eOther), "PREMISE: a snapshot person")
	for _, table := range weekLockTables {
		update := `UPDATE ` + table + ` SET tenant_id = tenant_id WHERE tenant_id = $1`
		opWant(t, mlExec(t, ctx, tx, w.km, mlActor(w.owner), update, w.km), sqlstateInsufficientPrivi, "tappa_app's UPDATE of "+table)
		opWant(t, mlExec(t, ctx, tx, w.km, mlActor(w.owner), `DELETE FROM `+table+` WHERE tenant_id = $1`, w.km), sqlstateInsufficientPrivi, "tappa_app's DELETE of "+table)
		opWant(t, opTry(t, ctx, tx, update, w.km), sqlstateRestrictViolation, "the owner's UPDATE of "+table)
		opWant(t, opTry(t, ctx, tx, `DELETE FROM `+table+` WHERE tenant_id = $1`, w.km), sqlstateRestrictViolation, "the owner's DELETE of "+table)
		opWant(t, opTry(t, ctx, tx, `TRUNCATE `+table+` CASCADE`), sqlstateRestrictViolation, "the owner's TRUNCATE of "+table)
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM work_week_locks WHERE tenant_id = $1`, w.km); n != 1 {
		t.Errorf("%d lock events after the refused changes, want 1", n)
	}
}

// TestRLS_WeekLock_TenantIsolation (M17-31 Kabul: "filtresiz RLS testi"): KM and C each hold a lock event and its
// snapshot (one day, one person). For each of the three tables, a tappa_app read with NO tenant predicate (CLAUDE.md §6:
// with one, a 0 would be the WHERE's) counts its own business's one row in KM's context and in C's, and none with no
// tenant context. PREMISE: the owner sees both businesses' rows of every table.
func TestRLS_WeekLock_TenantIsolation(t *testing.T) {
	ctx, tx := opTx(t)
	w := wlNewWorld(t, ctx, tx)
	const day = `INSERT INTO work_week_lock_days (tenant_id, lock_id, employee_id, work_date, unit_minutes, elsewhere_minutes)
	             VALUES ($1, $2, $3, $4::date, 480, 0)`
	const person = `INSERT INTO work_week_lock_people (tenant_id, lock_id, employee_id, total_minutes, rows_seen, home)
	                VALUES ($1, $2, $3, 480, 2, true)`
	kmLock := w.event(t, ctx, tx, "lock")
	var cLock uuid.UUID
	if err := tx.QueryRow(ctx, weekLockEventSQL, w.c, w.cVenue, w.monday, "lock", w.cOwner).Scan(&cLock); err != nil {
		t.Fatalf("PREMISE: C's lock event: %v", err)
	}
	// The snapshot's employee_id carries no foreign key; C's person need not exist.
	for _, b := range []struct{ tenant, lock, person uuid.UUID }{{w.km, kmLock, w.eOther}, {w.c, cLock, uuid.New()}} {
		aiExec(t, ctx, tx, day, b.tenant, b.lock, b.person, w.monday)
		aiExec(t, ctx, tx, person, b.tenant, b.lock, b.person)
	}
	for _, table := range weekLockTables {
		if n := opInt(t, ctx, tx, `SELECT count(*) FROM `+table+` WHERE tenant_id = ANY ($1)`, []uuid.UUID{w.km, w.c}); n != 2 {
			t.Fatalf("PREMISE: the owner sees %d rows of %s of the two businesses, want 2", n, table)
		}
		for _, c := range []struct {
			tenant uuid.UUID
			want   int64
			what   string
		}{{w.km, 1, "KM's unfiltered read"}, {w.c, 1, "C's unfiltered read"}, {uuid.Nil, 0, "a read with no tenant context"}} {
			var seen int64
			var own bool
			if err := aiApp(t, ctx, tx, c.tenant, func(app pgx.Tx) error {
				// bool_and over the rows read: every row seen is the context's own business's (no predicate filters them).
				return app.QueryRow(ctx, `SELECT count(*), coalesce(bool_and(tenant_id = $1), true) FROM `+table, c.tenant).Scan(&seen, &own)
			}); err != nil {
				t.Fatal(err)
			}
			if seen != c.want || !own {
				t.Errorf("%s: %s counts %d rows (all its own: %v), want %d of its own", table, c.what, seen, own, c.want)
			}
		}
	}
}

// TestWeekLock00161_TheBeltRefusesALockedWeek is E1's database half: in a locked unit-week a manual record (undeclared
// and declared), a review, a void and a leave record are refused by name with the week and the unit in the DETAIL; a
// tap is written (00162 binds manual only); a declared writer whose declaration misses the unit-week is refused as
// undeclared; after an unlock the same manual record passes. CONTROL: before the lock the manual record passes.
func TestWeekLock00161_TheBeltRefusesALockedWeek(t *testing.T) {
	ctx, tx := opTx(t)
	w := wlNewWorld(t, ctx, tx)
	manual := func(decl string) error {
		return mlApp(t, ctx, tx, w.km, mlActor(w.head), func(app pgx.Tx) error {
			if decl != "" {
				if _, err := app.Exec(ctx, `SELECT set_config('tappa.hr_unit_weeks', $1, true)`, decl); err != nil {
					return err
				}
			}
			_, err := w.manual(ctx, app, mlManual{employee: w.eOther, by: w.head, verdict: "ok", at: w.at})
			return err
		})
	}
	unit := w.kmVenue.String() + ":-:" + w.monday
	mlPasses(t, manual(""), "CONTROL: an undeclared manual record before the lock")
	mlPasses(t, manual("#"+unit), "CONTROL: a declared manual record before the lock")

	flagged := w.record(t, ctx, tx, "flag")
	plain := w.record(t, ctx, tx, "ok")
	w.event(t, ctx, tx, "lock")

	wlLocked(t, manual(""), w, "locked", "an undeclared manual record in the locked week")
	wlLocked(t, manual("#"+unit), w, "locked", "a declared manual record in the locked week")
	wlLocked(t, manual("#"+w.kmVenue.String()+":-:2001-01-01"), w, "undeclared", "a declaration that misses the record's unit-week")
	// "Kemer bağımsız kanıt ... ev birimi değilse reddedilir" (m17-ik.md:7761): the record's week declared for another
	// venue of the business -- not the person's home unit -- is no declaration of it.
	var second uuid.UUID
	if err := tx.QueryRow(ctx, `INSERT INTO locations (tenant_id, name) VALUES ($1, 'M17-31 second venue') RETURNING id`, w.km).Scan(&second); err != nil {
		t.Fatalf("PREMISE: KM's second venue: %v", err)
	}
	wlLocked(t, manual("#"+second.String()+":-:"+w.monday), w, "undeclared", "a declaration of KM's other venue for the record's week")
	wlLocked(t, manual("#"), w, "undeclared", "an empty declaration")
	wlLocked(t, opTry(t, ctx, tx, mlReviewSQL, w.km, flagged, w.head, "approved"), w, "locked", "the owner's review in the locked week")
	wlLocked(t, opTry(t, ctx, tx, voidSQL, w.km, plain, "typed twice", w.owner), w, "locked", "the owner's void in the locked week")
	wlLocked(t, opTry(t, ctx, tx, leaveRecordSQL, w.km, w.eOther, "day_off", w.monday, w.monday, "pending", "work_hours", nil, nil, nil, w.owner),
		w, "locked", "the owner's leave record in the locked week")
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		w.record(t, ctx, sp, "ok") // a tap in the locked week: written, late (FD-4)
	})

	w.event(t, ctx, tx, "unlock")
	mlPasses(t, manual(""), "an undeclared manual record after the unlock")
	// The review passes the belt and reaches punch_feed's approval event, which needs the business's context (the
	// refusals above stopped at the belt, before it).
	aiExec(t, ctx, tx, `SELECT set_config('app.tenant_id', $1, true)`, w.km.String())
	mlPasses(t, opTry(t, ctx, tx, mlReviewSQL, w.km, flagged, w.head, "approved"), "the owner's review after the unlock")
}

// TestWeekLock00161_AUnitlessPersonPassesBothArms (FD-7, m17-ik.md:7570: "Birimsiz kişi ... iki kolda da geçer"): in a
// locked week of the venue unit, a person with no unit row has no unit-week to hold, so their manual record is written
// undeclared and declared alike. CONTROL: the home person of the locked unit is refused on both arms.
func TestWeekLock00161_AUnitlessPersonPassesBothArms(t *testing.T) {
	ctx, tx := opTx(t)
	w := wlNewWorld(t, ctx, tx)
	unitless := mlEmployee(t, ctx, tx, w.km, w.kmVenue)
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM employee_unit_assignments WHERE tenant_id = $1 AND employee_id = $2`, w.km, unitless); n != 0 {
		t.Fatalf("PREMISE: the unit-less person has %d unit rows", n)
	}
	w.event(t, ctx, tx, "lock")
	unit := "#" + w.kmVenue.String() + ":-:" + w.monday
	for _, c := range []struct {
		name     string
		employee uuid.UUID
		decl     string
		refused  string
	}{
		{"unit-less, undeclared", unitless, "", ""},
		{"unit-less, declared", unitless, unit, ""},
		{"CONTROL: the home person, undeclared", w.eOther, "", "locked"},
		{"CONTROL: the home person, declared", w.eOther, unit, "locked"},
	} {
		err := mlApp(t, ctx, tx, w.km, mlActor(w.head), func(app pgx.Tx) error {
			if c.decl != "" {
				if _, err := app.Exec(ctx, `SELECT set_config('tappa.hr_unit_weeks', $1, true)`, c.decl); err != nil {
					return err
				}
			}
			_, err := w.manual(ctx, app, mlManual{employee: c.employee, by: w.head, verdict: "ok", at: w.at})
			return err
		})
		if c.refused == "" {
			mlPasses(t, err, c.name)
		} else {
			wlLocked(t, err, w, c.refused, c.name)
		}
	}
}

// TestWeekLock00161_TheSnapshotIsSealedToItsLock: a snapshot row joins a lock written in its own transaction; a lock
// event of another transaction (tx_id not this one's) or an unlock takes none.
func TestWeekLock00161_TheSnapshotIsSealedToItsLock(t *testing.T) {
	ctx, tx := opTx(t)
	w := wlNewWorld(t, ctx, tx)
	const day = `INSERT INTO work_week_lock_days (tenant_id, lock_id, employee_id, work_date, unit_minutes, elsewhere_minutes)
	             VALUES ($1, $2, $3, $4::date, 480, 0)`
	const person = `INSERT INTO work_week_lock_people (tenant_id, lock_id, employee_id, total_minutes, rows_seen, home)
	                VALUES ($1, $2, $3, 480, 2, true)`
	own := w.event(t, ctx, tx, "lock")
	mlPasses(t, opTry(t, ctx, tx, day, w.km, own, w.eOther, w.monday), "a snapshot day of the lock's own transaction")
	mlPasses(t, opTry(t, ctx, tx, person, w.km, own, w.eOther), "a snapshot person of the lock's own transaction")
	var other uuid.UUID
	if err := tx.QueryRow(ctx, `INSERT INTO work_week_locks (tenant_id, location_id, week_start, action, actor_id, tx_id)
	                            VALUES ($1, $2, $3::date - 7, 'lock', $4, '1'::xid8) RETURNING id`, w.km, w.kmVenue, w.monday, w.owner).Scan(&other); err != nil {
		t.Fatalf("PREMISE: a lock of another transaction: %v", err)
	}
	for _, c := range []struct{ what, sql string }{{"a snapshot day", day}, {"a snapshot person", person}} {
		args := []any{w.km, other, w.eOther}
		if c.sql == day {
			args = append(args, w.monday)
		}
		mlRefused(t, opTry(t, ctx, tx, c.sql, args...), sqlstateCheckViolation, "work_week_lock_snapshot_sealed",
			"a snapshot row joins a lock event written in its own transaction", c.what+" of another transaction's lock")
	}
	unlock := w.event(t, ctx, tx, "unlock")
	mlRefused(t, opTry(t, ctx, tx, person, w.km, unlock, w.eOther), sqlstateCheckViolation, "work_week_lock_snapshot_sealed",
		"a snapshot row joins a lock event written in its own transaction", "a snapshot person of an unlock")
}

// TestWeekLock00161_AUnitRowIsNotBackdated: tappa_app's panel unit row after the person's first starts this week's
// Monday or later (the move's next Monday passes); the first row passes whatever its date (Add's hire week).
func TestWeekLock00161_AUnitRowIsNotBackdated(t *testing.T) {
	ctx, tx := opTx(t)
	w := wlNewWorld(t, ctx, tx)
	row := func(employee uuid.UUID, from string) error {
		return mlExec(t, ctx, tx, w.km, mlActor(w.owner), unitPanelInsert, w.km, employee, w.kmVenue, nil, from, w.owner)
	}
	var back, next string
	if err := tx.QueryRow(ctx, `SELECT ($1::date - 14)::text, ($1::date + 7)::text`, w.monday).Scan(&back, &next); err != nil {
		t.Fatal(err)
	}
	mlRefused(t, row(w.eOther, back), sqlstateCheckViolation, "unit_assignment_not_backdated",
		"a unit row after the first starts this week or later", "a second unit row two Mondays back")
	mlPasses(t, row(w.eOther, next), "a second unit row from next Monday")
	mlPasses(t, row(w.eHead, "2020-01-06"), "a person's first unit row, years back")
}

// TestWeekLock00161_TheDown: over a lock event it refuses (55000) and drops nothing; as tappa_app it refuses at its
// runner guard (42501, M17-37's closing re-read: 00147's emsal); run, the tables, the helpers and the belts are gone;
// the Up comes back.
func TestWeekLock00161_TheDown(t *testing.T) {
	ctx, tx := opTx(t)
	_, manualDown := opMigrationSections(t, weekLockManualUp)
	up, down := opMigrationSections(t, weekLockFile)
	got := downTables(down)
	slices.Sort(got)
	got = slices.Compact(got)
	lockForDowns(t, ctx, tx, append(got, "transactions"))
	aiExec(t, ctx, tx, manualDown)
	aiExec(t, ctx, tx, weekLockSetAsideSQL)
	w := wlNewWorld(t, ctx, tx)
	w.event(t, ctx, tx, "lock")
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		opWant(t, opTry(t, ctx, sp, down), "55000", "the Down over a lock event")
	})
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM pg_class WHERE relname = ANY ($1)`, weekLockTables); n != 3 {
		t.Errorf("%d of the three tables after the refused Down, want 3", n)
	}
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		err := opAs(t, ctx, sp, "tappa_app", func(app pgx.Tx) error {
			_, err := app.Conn().PgConn().Exec(ctx, down).ReadAll()
			return err
		})
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != sqlstateInsufficientPrivi || !strings.Contains(pg.Message, "migration 00161 Down: the running role") {
			t.Fatalf("the Down as tappa_app answered %v, want 42501 naming 00161's runner guard", err)
		}
	})
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM pg_class WHERE relname = ANY ($1)`, weekLockTables); n != 3 {
		t.Errorf("%d of the three tables after tappa_app's refused Down, want 3", n)
	}
	aiExec(t, ctx, tx, weekLockSetAsideSQL)
	aiExec(t, ctx, tx, down)
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM pg_class WHERE relname = ANY ($1)`, weekLockTables); n != 0 {
		t.Errorf("%d of the three tables after the Down, want 0", n)
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM pg_proc WHERE proname LIKE 'tappa\_hr\_%' OR proname LIKE 'work\_week\_lock%'`); n != 0 {
		t.Errorf("%d of 00161's functions after the Down, want 0", n)
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM pg_trigger WHERE tgname LIKE '%hr\_week%'`); n != 0 {
		t.Errorf("%d of 00161's belts after the Down, want 0", n)
	}
	aiExec(t, ctx, tx, up)
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM pg_class WHERE relname = ANY ($1)`, weekLockTables); n != 3 {
		t.Errorf("%d of the three tables after the Up again, want 3", n)
	}
}

// TestWeekLock00162_TheDown (M17-37's closing re-read): 00162 adds one belt and holds no row, so its Down has no 55000
// case. As tappa_app it is refused (42501: the belt's table is not tappa_app's) and the belt stays; run, the belt is
// gone; the Up brings back the same trigger, character for character.
func TestWeekLock00162_TheDown(t *testing.T) {
	ctx, tx := opTx(t)
	up, down := opMigrationSections(t, weekLockManualUp)
	lockForDowns(t, ctx, tx, []string{"transactions"})
	const belt = `SELECT pg_get_triggerdef(oid) FROM pg_trigger
	               WHERE tgrelid = 'public.transactions'::regclass AND tgname = 'transactions_hr_week_is_open'`
	defs := func() []string {
		rows, err := tx.Query(ctx, belt)
		if err != nil {
			t.Fatal(err)
		}
		out, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	before := defs()
	if len(before) != 1 {
		t.Fatalf("PREMISE: %d of 00162's belts, want 1", len(before))
	}
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		err := opAs(t, ctx, sp, "tappa_app", func(app pgx.Tx) error {
			_, err := app.Conn().PgConn().Exec(ctx, down).ReadAll()
			return err
		})
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != sqlstateInsufficientPrivi {
			t.Fatalf("the Down as tappa_app answered %v, want 42501", err)
		}
	})
	if got := defs(); len(got) != 1 {
		t.Errorf("%d of 00162's belts after tappa_app's refused Down, want 1", len(got))
	}
	aiExec(t, ctx, tx, down)
	if got := defs(); len(got) != 0 {
		t.Errorf("%d of 00162's belts after the Down, want 0", len(got))
	}
	aiExec(t, ctx, tx, up)
	if got := defs(); len(got) != 1 || got[0] != before[0] {
		t.Errorf("after the Up again the belt is %q, want %q", got, before)
	}
}
