package grid_test

import (
	"context"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/domain/leave"
	"github.com/atknatk/tappa/internal/domain/shifts"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/workhours/grid"
	"github.com/atknatk/tappa/internal/domain/worklock"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/test/dbenv"
)

type gridActor struct{ tenant, admin uuid.UUID }

func (a gridActor) TenantID() uuid.UUID    { return a.tenant }
func (a gridActor) AdminUserID() uuid.UUID { return a.admin }
func (a gridActor) Mark(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `SELECT set_config('tappa.admin_actor', $1, true)`, a.admin.String())
	return err
}

type gridWorld struct {
	t            *testing.T
	ctx          context.Context
	owner        *pgx.Conn
	tenant, a, b uuid.UUID
	head         uuid.UUID
	zone         *time.Location
	week         workweek.Week
	data         *db.DB
	trail        *audit.Recorder
}

// gridLockWait runs a test's week lock or unlock through dbenv.RetryLockWait (T336): a parallel package's Down test
// can hold admin_users past the lock's 5 s bound. Many of these tests assert the lock's own snapshot (the grid's
// Freezer), so a retry is said out loud, not only absorbed. Never for a call whose refusal is what the test checks.
func gridLockWait(t *testing.T, what string, call func() error) {
	t.Helper()
	if n := dbenv.RetryLockWait(t, what, worklock.ErrUnitBusy, call); n > 0 {
		t.Logf("NOTE: %s was retried %d time(s) past a lock timeout", what, n)
	}
}

func newGridWorld(t *testing.T) (*gridWorld, *grid.Service, *worklock.Service) {
	t.Helper()
	appDSN, ownerDSN := os.Getenv("DATABASE_URL"), os.Getenv("DATABASE_MIGRATE_URL")
	if appDSN == "" || ownerDSN == "" {
		dbenv.Skip(t, "DATABASE_URL and DATABASE_MIGRATE_URL are both required (real Postgres)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	t.Cleanup(cancel)
	data, err := db.New(ctx, &config.Config{DatabaseURL: config.NewDSN(appDSN)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(data.Close)
	trail, err := audit.New(data)
	if err != nil {
		t.Fatal(err)
	}
	owner, err := pgx.Connect(ctx, ownerDSN)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = owner.Close(context.Background()) })
	w := &gridWorld{t: t, ctx: ctx, owner: owner, tenant: uuid.New(), data: data, trail: trail}
	if w.zone, err = time.LoadLocation("Europe/Malta"); err != nil {
		t.Fatal(err)
	}
	// Last week: every day of it is over, whatever the hour the test runs.
	w.week = workweek.WeekOf(workweek.WeekAt(time.Now(), w.zone).Monday().AddDays(-7))
	w.exec(`INSERT INTO tenants (id, name, vat_number, business_type, structure, timezone) VALUES ($1, 'm17-34 grid', $2, 'restaurant', 'multi', 'Europe/Malta')`,
		w.tenant, "VAT-M1734-"+w.tenant.String())
	w.a, w.b = w.venue("m17-34 A"), w.venue("m17-34 B")
	w.head = uuid.New()
	w.exec(`INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role, status, scope_mode) VALUES ($1, $2, 'M17-34 Head', $3, $4, 'manager', 'active', 'all')`,
		w.head, w.tenant, "wh-"+w.head.String()[:12]+"@example.test", "$2a$12$"+strings.Repeat("h", 53))
	svc, err := grid.New(data, nil, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	locks, err := worklock.New(data, trail, func(id uuid.UUID) bool { return id == w.tenant }, svc, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	return w, svc, locks
}

func (w *gridWorld) exec(sql string, args ...any) {
	w.t.Helper()
	if _, err := w.owner.Exec(w.ctx, sql, args...); err != nil {
		w.t.Fatalf("%s: %v", sql, err)
	}
}

// markedExec runs one statement in an owner transaction whose verified actor (tappa.admin_actor) is actor, committed.
func (w *gridWorld) markedExec(actor uuid.UUID, sql string, args ...any) {
	w.t.Helper()
	tx, err := w.owner.Begin(w.ctx)
	if err != nil {
		w.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(w.ctx) }()
	if _, err := tx.Exec(w.ctx, `SELECT set_config('tappa.admin_actor', $1, true)`, actor.String()); err != nil {
		w.t.Fatal(err)
	}
	if _, err := tx.Exec(w.ctx, sql, args...); err != nil {
		w.t.Fatalf("%s: %v", sql, err)
	}
	if err := tx.Commit(w.ctx); err != nil {
		w.t.Fatal(err)
	}
}

func (w *gridWorld) venue(name string) uuid.UUID {
	w.t.Helper()
	var id uuid.UUID
	if err := w.owner.QueryRow(w.ctx, `INSERT INTO locations (tenant_id, name) VALUES ($1, $2) RETURNING id`, w.tenant, name).Scan(&id); err != nil {
		w.t.Fatal(err)
	}
	return id
}

// person adds a person homed at venue from eight weeks before the world's week.
func (w *gridWorld) person(venue uuid.UUID) uuid.UUID {
	w.t.Helper()
	id := uuid.New()
	w.exec(`INSERT INTO employees (id, tenant_id, location_id, full_name, status, invited_at) VALUES ($1, $2, $3, 'M17-34 Person', 'active', now())`,
		id, w.tenant, venue)
	w.exec(`INSERT INTO employee_unit_assignments (tenant_id, employee_id, location_id, effective_from, source) VALUES ($1, $2, $3, $4::date, 'backfill')`,
		w.tenant, id, venue, w.week.Monday().AddDays(-56).String())
	return id
}

// tap writes an ok qr row of the person at venue on the week's day i at hh:00 local.
func (w *gridWorld) tap(person, venue uuid.UUID, i, hh int, dir string) {
	w.t.Helper()
	d := w.week.Monday().AddDays(i)
	at := time.Date(d.Year, time.Month(d.Month), d.Day, hh, 0, 0, 0, w.zone)
	tx, err := w.owner.Begin(w.ctx)
	if err != nil {
		w.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(w.ctx) }()
	if _, err := tx.Exec(w.ctx, `SELECT set_config('app.tenant_id', $1, true)`, w.tenant.String()); err != nil {
		w.t.Fatal(err)
	}
	if _, err := tx.Exec(w.ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type)
	                             VALUES ($1, $2, $3, $4, 'ok', 'qr', $5)`, w.tenant, person, venue, at, dir); err != nil {
		w.t.Fatalf("a tap: %v", err)
	}
	if err := tx.Commit(w.ctx); err != nil {
		w.t.Fatal(err)
	}
}

func rowOf(t *testing.T, g workhours.Grid, id uuid.UUID) workhours.Row {
	t.Helper()
	for _, r := range g.Rows {
		if r.EmployeeID == id {
			return r
		}
	}
	t.Fatalf("no row of %s in %d rows", id, len(g.Rows))
	return workhours.Row{}
}

// TestGridDB_TheLiveWeekThenTheLockedFigures: A's grid of last week draws a home person's Wednesday (240 at A) and their
// elsewhere box (180 at B, never in a total); locked through the grid's own Freezer, a later pair of the same person
// and a visitor's pair leave the figures at the lock's moment -- the footer stays 240, the visitor is drawn live and
// marked, and the band counts the four late rows.
func TestGridDB_TheLiveWeekThenTheLockedFigures(t *testing.T) {
	w, svc, locks := newGridWorld(t)
	p := w.person(w.a)
	visitor := w.person(w.b)
	w.tap(p, w.a, 2, 9, "in")
	w.tap(p, w.a, 2, 13, "out")
	w.tap(p, w.b, 2, 14, "in")
	w.tap(p, w.b, 2, 17, "out")
	unit := tenant.Unit{LocationID: w.a}
	q := workhours.GridQuery{TenantID: w.tenant, Unit: unit, Week: w.week, View: permission.ViewAll(), CardView: permission.ViewAll()}

	g, err := svc.Grid(w.ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	r := rowOf(t, g, p)
	if r.Cells[2].Minutes != 240 || r.Total != 240 || g.Total != 240 || r.Visitor || r.Cells[2].Raw != 2 {
		t.Errorf("live: Wednesday %d, total %d, footer %d, visitor %v, raw %d; want 240, 240, 240, home, 2",
			r.Cells[2].Minutes, r.Total, g.Total, r.Visitor, r.Cells[2].Raw)
	}
	if len(r.Elsewhere) != 1 || r.Elsewhere[0].Minutes != 180 || r.ElsewhereTotal != 180 ||
		len(r.Elsewhere[0].Venues) != 1 || r.Elsewhere[0].Venues[0] != "m17-34 B" {
		t.Errorf("live elsewhere %+v (%d), want 180 at m17-34 B", r.Elsewhere, r.ElsewhereTotal)
	}
	if g.Lock.Locked {
		t.Fatal("PREMISE: the week is not locked yet")
	}

	gridLockWait(t, "PREMISE: head office locks the week through the grid's Freezer", func() error {
		_, err := locks.Lock(w.ctx, gridActor{w.tenant, w.head}, unit, w.week)
		return err
	})
	w.tap(p, w.a, 3, 9, "in")
	w.tap(p, w.a, 3, 10, "out")
	w.tap(visitor, w.a, 3, 11, "in")
	w.tap(visitor, w.a, 3, 12, "out")

	g, err = svc.Grid(w.ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if !g.Lock.Locked || g.Lock.ActorName != "M17-34 Head" || g.Lock.Late != 4 {
		t.Errorf("the lock %+v, want locked by M17-34 Head with 4 late rows", g.Lock)
	}
	r = rowOf(t, g, p)
	if r.Cells[2].Minutes != 240 || r.Cells[3].Minutes != 0 || r.Total != 240 || r.NotInSnapshot {
		t.Errorf("locked: Wednesday %d, Thursday %d, total %d, not in snapshot %v; want the lock's 240, 0, 240",
			r.Cells[2].Minutes, r.Cells[3].Minutes, r.Total, r.NotInSnapshot)
	}
	if r.Cells[3].Raw != 2 {
		t.Errorf("locked: Thursday's live badge %d, want 2 (badges stay live)", r.Cells[3].Raw)
	}
	if len(r.Elsewhere) != 1 || r.Elsewhere[0].Minutes != 180 {
		t.Errorf("locked elsewhere %+v, want the lock's 180", r.Elsewhere)
	}
	v := rowOf(t, g, visitor)
	if !v.Visitor || !v.NotInSnapshot || v.Total != 60 || len(v.Elsewhere) != 0 {
		t.Errorf("the late visitor %+v, want a live 60, marked, no elsewhere box", v)
	}
	if g.Total != 240 || g.DayTotals[3] != 0 {
		t.Errorf("the footer %d (Thursday %d), want the lock's 240 (0)", g.Total, g.DayTotals[3])
	}
}

// TestGridDB_TheGridAndTheSnapshotTakeOnePersonSet (M17-31 Kabul, "Satır kümesi": "aynı fonksiyon grid'e ve görüntüye
// aynı kümeyi veriyor (bir DB testi ikisini aynı fikstürde karşılaştırır)"): in one fixture -- a home person with a pair,
// a home person with no punch, a visitor with a pair at A, a visitor whose only row at A is voided, and B's person with
// nothing at A -- A's live grid of last week and the snapshot its lock writes hold the same people, each home or
// visitor alike. PREMISE: the set is not trivial (three people, both kinds).
func TestGridDB_TheGridAndTheSnapshotTakeOnePersonSet(t *testing.T) {
	w, svc, locks := newGridWorld(t)
	worked, idle := w.person(w.a), w.person(w.a)
	visitor, voided := w.person(w.b), w.person(w.b)
	w.person(w.b) // nothing at A: in neither
	w.tap(worked, w.a, 1, 9, "in")
	w.tap(worked, w.a, 1, 15, "out")
	w.tap(visitor, w.a, 2, 10, "in")
	w.tap(visitor, w.a, 2, 12, "out")
	d := w.week.Monday().AddDays(3)
	var gone uuid.UUID
	if err := pgx.BeginFunc(w.ctx, w.owner, func(tx pgx.Tx) error {
		if _, err := tx.Exec(w.ctx, `SELECT set_config('app.tenant_id', $1, true)`, w.tenant.String()); err != nil {
			return err
		}
		return tx.QueryRow(w.ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type)
		                           VALUES ($1, $2, $3, $4, 'ok', 'qr', 'in') RETURNING id`,
			w.tenant, voided, w.a, time.Date(d.Year, time.Month(d.Month), d.Day, 9, 0, 0, 0, w.zone)).Scan(&gone)
	}); err != nil {
		t.Fatalf("PREMISE: the visitor's row to void: %v", err)
	}
	w.exec(`INSERT INTO transaction_voids (tenant_id, transaction_id, reason, voided_by) VALUES ($1, $2, 'M17-31 set', $3)`, w.tenant, gone, w.head)
	unit := tenant.Unit{LocationID: w.a}

	g, err := svc.Grid(w.ctx, workhours.GridQuery{TenantID: w.tenant, Unit: unit, Week: w.week, View: permission.ViewAll(), CardView: permission.ViewAll()})
	if err != nil {
		t.Fatal(err)
	}
	live := map[uuid.UUID]bool{} // employee -> home
	for _, r := range g.Rows {
		live[r.EmployeeID] = !r.Visitor
	}
	want := map[uuid.UUID]bool{worked: true, idle: true, visitor: false}
	if len(live) != len(want) {
		t.Errorf("PREMISE: the live grid holds %v, want %v (two home people and the visitor)", live, want)
	}
	for id, home := range want {
		if h, ok := live[id]; !ok || h != home {
			t.Errorf("PREMISE: the live grid's %s: present %v, home %v; want home %v", id, ok, h, home)
		}
	}

	var st worklock.State
	gridLockWait(t, "PREMISE: head office locks the week through the grid's Freezer", func() error {
		var err error
		st, err = locks.Lock(w.ctx, gridActor{w.tenant, w.head}, unit, w.week)
		return err
	})
	rows, err := w.owner.Query(w.ctx, `SELECT employee_id, home FROM work_week_lock_people WHERE tenant_id = $1 AND lock_id = $2`, w.tenant, st.LockID)
	if err != nil {
		t.Fatal(err)
	}
	snap := map[uuid.UUID]bool{}
	for rows.Next() {
		var id uuid.UUID
		var home bool
		if err := rows.Scan(&id, &home); err != nil {
			t.Fatal(err)
		}
		snap[id] = home
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(snap) != len(live) {
		t.Errorf("the snapshot holds %v and the live grid %v: two sets", snap, live)
	}
	for id, home := range live {
		if h, ok := snap[id]; !ok || h != home {
			t.Errorf("%s: the grid's home %v, the snapshot's present %v home %v", id, home, ok, h)
		}
	}
}

// TestGridDB_AUnitOutOfViewIsNoRead: the reader refuses a unit its query's view does not show (belt and braces).
func TestGridDB_AUnitOutOfViewIsNoRead(t *testing.T) {
	w, svc, _ := newGridWorld(t)
	q := workhours.GridQuery{TenantID: w.tenant, Unit: tenant.Unit{LocationID: w.a}, Week: w.week,
		View: permission.ViewOf(w.b)}
	if _, err := svc.Grid(w.ctx, q); err != grid.ErrInvalid {
		t.Fatalf("a unit out of view: %v, want ErrInvalid", err)
	}
}

// labelled is the grid reader with leave's labels (production's wiring, cmd/tappa).
func (w *gridWorld) labelled() *grid.Service {
	w.t.Helper()
	labels, err := leave.New(w.data, w.trail)
	if err != nil {
		w.t.Fatal(err)
	}
	svc, err := grid.New(w.data, labels, slog.New(slog.DiscardHandler))
	if err != nil {
		w.t.Fatal(err)
	}
	return svc
}

// sameFigures compares two grids' rows on everything but the card's columns (Limited, CardInView) -- the branch's and
// head office's read differ only there and in the day modal's lists (Kabul 4's gate rule, Q99 (b)).
func sameFigures(t *testing.T, a, b workhours.Grid) {
	t.Helper()
	if len(a.Rows) != len(b.Rows) || a.Total != b.Total || a.DayTotals != b.DayTotals {
		t.Fatalf("rows %d vs %d, footer %d vs %d", len(a.Rows), len(b.Rows), a.Total, b.Total)
	}
	for i := range a.Rows {
		x, y := a.Rows[i], b.Rows[i]
		if x.EmployeeID != y.EmployeeID || x.Visitor != y.Visitor || x.Total != y.Total || x.ElsewhereTotal != y.ElsewhereTotal ||
			x.Cells != y.Cells || len(x.Elsewhere) != len(y.Elsewhere) {
			t.Errorf("row %d: %+v\nvs %+v", i, x, y)
			continue
		}
		for j := range x.Elsewhere {
			if x.Elsewhere[j].Minutes != y.Elsewhere[j].Minutes || strings.Join(x.Elsewhere[j].Venues, ",") != strings.Join(y.Elsewhere[j].Venues, ",") {
				t.Errorf("row %d elsewhere %+v vs %+v", i, x.Elsewhere[j], y.Elsewhere[j])
			}
		}
	}
}

// TestGridDB_TheBranchReadsHeadOfficesFigures: Kabul 4's gate rule -- on one fixture A's grid in A's branch view is head
// office's: the same rows, minutes, visitors and elsewhere box (minutes and venue name, Q99 (b)); a visitor whose
// profile is outside the branch's scope is drawn there too.
func TestGridDB_TheBranchReadsHeadOfficesFigures(t *testing.T) {
	w, _, _ := newGridWorld(t)
	svc := w.labelled()
	p, visitor := w.person(w.a), w.person(w.b)
	w.tap(p, w.a, 1, 9, "in")
	w.tap(p, w.a, 1, 12, "out")
	w.tap(p, w.b, 1, 13, "in")
	w.tap(p, w.b, 1, 15, "out")
	w.tap(visitor, w.a, 4, 10, "in")
	w.tap(visitor, w.a, 4, 14, "out")
	unit := tenant.Unit{LocationID: w.a}
	head, err := svc.Grid(w.ctx, workhours.GridQuery{TenantID: w.tenant, Unit: unit, Week: w.week, View: permission.ViewAll(), CardView: permission.ViewAll()})
	if err != nil {
		t.Fatal(err)
	}
	branch, err := svc.Grid(w.ctx, workhours.GridQuery{TenantID: w.tenant, Unit: unit, Week: w.week, View: permission.ViewOf(w.a), CardView: permission.ViewOf(w.a)})
	if err != nil {
		t.Fatal(err)
	}
	if v := rowOf(t, branch, visitor); !v.Visitor || v.Total != 240 {
		t.Errorf("the out-of-scope visitor in the branch's grid: %+v, want a 240-minute visitor row", v)
	}
	if r := rowOf(t, branch, p); r.ElsewhereTotal != 120 {
		t.Errorf("the branch's elsewhere box %d, want 120 (minutes and name, Q99 (b))", r.ElsewhereTotal)
	}
	sameFigures(t, head, branch)
}

// askedLabels records the people the grid hands the leave reader, then answers with leave's own labels.
type askedLabels struct {
	inner shifts.Labels
	asked []uuid.UUID
}

func (a *askedLabels) DayLabels(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, view permission.View, people []uuid.UUID,
	days workweek.Range) ([]shifts.DayLabel, error) {
	a.asked = append(a.asked, people...)
	return a.inner.DayLabels(ctx, tx, tenantID, view, people, days)
}

// TestGridDB_AVisitorsIDNeverReachesTheLeaveReader (M17-34 S5, the twin of the Shifts page's
// TestGridDB_ALimitedVisitorCarriesNoLabelAndNoContract): the grid hands the leave reader its home people alone -- a
// visitor whose profile is outside the branch's scope is drawn with their minutes, and their id is asked in neither the
// branch's read nor head office's. CONTROL: the home person's id is asked in both.
func TestGridDB_AVisitorsIDNeverReachesTheLeaveReader(t *testing.T) {
	w, _, _ := newGridWorld(t)
	inner, err := leave.New(w.data, w.trail)
	if err != nil {
		t.Fatal(err)
	}
	labels := &askedLabels{inner: inner}
	svc, err := grid.New(w.data, labels, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	p, visitor := w.person(w.a), w.person(w.b)
	w.tap(p, w.a, 1, 9, "in")
	w.tap(p, w.a, 1, 12, "out")
	w.tap(visitor, w.a, 4, 10, "in")
	w.tap(visitor, w.a, 4, 14, "out")
	unit := tenant.Unit{LocationID: w.a}
	for _, c := range []struct {
		name string
		view permission.View
	}{
		{"the branch", permission.ViewOf(w.a)},
		{"head office", permission.ViewAll()},
	} {
		labels.asked = nil
		g, err := svc.Grid(w.ctx, workhours.GridQuery{TenantID: w.tenant, Unit: unit, Week: w.week, View: c.view, CardView: c.view})
		if err != nil {
			t.Fatal(err)
		}
		if v := rowOf(t, g, visitor); !v.Visitor || v.Total != 240 {
			t.Errorf("%s: the visitor's row %+v, want a 240-minute visitor row", c.name, v)
		}
		home := false
		for _, id := range labels.asked {
			if id == visitor {
				t.Errorf("%s: the visitor's id reached the leave reader", c.name)
			}
			if id == p {
				home = true
			}
		}
		if !home {
			t.Errorf("CONTROL: %s: the home person's id was not asked (%v)", c.name, labels.asked)
		}
	}
}

// TestGridDB_Y2aARecordOutOfViewLeavesNoTrace: two people moved to A on the grid's Monday, each with an approved leave
// record through Wednesday and a punch at A that Wednesday. p's record starts on the Sunday before (B's week): head
// office's grid draws its label and the review ring (Q70), the A branch's draws neither -- the record is not in its
// view, so the cell is the bare figure (Y2a). q's record starts on the Monday (A's week alone): the positive control,
// in the branch's view.
func TestGridDB_Y2aARecordOutOfViewLeavesNoTrace(t *testing.T) {
	w, _, _ := newGridWorld(t)
	svc := w.labelled()
	moved := func(from workweek.Date) uuid.UUID {
		id := w.person(w.b)
		// A panel move names its writer, and the belt wants that writer to be the transaction's marked actor.
		w.markedExec(w.head, `INSERT INTO employee_unit_assignments (tenant_id, employee_id, location_id, effective_from, created_by) VALUES ($1, $2, $3, $4::date, $5)`,
			w.tenant, id, w.a, w.week.Monday().String(), w.head)
		w.exec(`INSERT INTO leave_records (tenant_id, employee_id, type_code, start_date, end_date, born_status, origin, created_by)
		        VALUES ($1, $2, 'annual', $3::date, $4::date, 'approved', 'work_hours', $5)`,
			w.tenant, id, from.String(), w.week.Monday().AddDays(2).String(), w.head)
		w.tap(id, w.a, 2, 9, "in")
		w.tap(id, w.a, 2, 13, "out")
		return id
	}
	p, q := moved(w.week.Monday().AddDays(-1)), moved(w.week.Monday())
	unit := tenant.Unit{LocationID: w.a}
	read := func(view permission.View, id uuid.UUID) workhours.Cell {
		g, err := svc.Grid(w.ctx, workhours.GridQuery{TenantID: w.tenant, Unit: unit, Week: w.week, View: view, CardView: view})
		if err != nil {
			t.Fatal(err)
		}
		if g.LabelsFailed {
			t.Fatal("PREMISE: the leave read answers")
		}
		return rowOf(t, g, id).Cells[2]
	}
	if c := read(permission.ViewAll(), p); c.Minutes != 240 || c.Leave == "" || c.Review != 1 {
		t.Errorf("head office's Wednesday %+v, want 240 minutes, the label and one to review", c)
	}
	if c := read(permission.ViewOf(w.a), p); c.Minutes != 240 || c.Leave != "" || c.Review != 0 {
		t.Errorf("Y2a: the branch's Wednesday %+v, want 240 minutes, no label, nothing to review", c)
	}
	if c := read(permission.ViewOf(w.a), q); c.Minutes != 240 || c.Leave == "" || c.Review != 1 {
		t.Errorf("the control: the branch's Wednesday %+v with the record in view, want the label and one to review", c)
	}
}
