package grid_test

import (
	"testing"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/leave"
	"github.com/atknatk/tappa/internal/domain/overtime"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/workhours/grid"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
)

// snapshotService is the world's grid reader with production's week source (grid.SnapshotWeeks, T7 (a)), the switch on
// for the world. The lock's freezer is the same service, so a lock writes the Phase E figures.
func (w *gridWorld) snapshotService(svc *grid.Service) *grid.Service {
	w.t.Helper()
	credits, err := leave.New(w.data, w.trail)
	if err != nil {
		w.t.Fatal(err)
	}
	svc.UseOvertime(func(id uuid.UUID) bool { return id == w.tenant }, credits, grid.SnapshotWeeks{})
	return svc
}

// frozenRow is one snapshot person's Phase E columns as the owner reads them; nil is NULL.
type frozenRow struct {
	home                  bool
	version               *int16
	worked, owed, planned *int64
	unbucketed            *int32
	credit                *int16
	applies               *bool
}

// frozenRows is the world's unit A's newest lock snapshot of the world's week, by person.
func (w *gridWorld) frozenRows() map[uuid.UUID]frozenRow {
	w.t.Helper()
	return w.frozenRowsAt(w.a)
}

// frozenRowsAt is frozenRows for the unit of venue loc.
func (w *gridWorld) frozenRowsAt(loc uuid.UUID) map[uuid.UUID]frozenRow {
	w.t.Helper()
	rows, err := w.owner.Query(w.ctx, `
		SELECT p.employee_id, p.home, p.figures_version, p.worked_minutes, p.owed_minutes, p.planned_minutes, p.unbucketed,
		       p.credit_days, p.overtime_applies
		FROM work_week_lock_people p
		WHERE p.tenant_id = $1
		  AND p.lock_id = (SELECT l.id FROM work_week_locks l
		                    WHERE l.tenant_id = $1 AND l.location_id = $2 AND l.department_id IS NULL AND l.week_start = $3::date
		                      AND l.action = 'lock'
		                    ORDER BY l.created_at DESC, l.id DESC LIMIT 1)`, w.tenant, loc, w.week.Monday().String())
	if err != nil {
		w.t.Fatal(err)
	}
	defer rows.Close()
	out := map[uuid.UUID]frozenRow{}
	for rows.Next() {
		var id uuid.UUID
		var r frozenRow
		if err := rows.Scan(&id, &r.home, &r.version, &r.worked, &r.owed, &r.planned, &r.unbucketed, &r.credit, &r.applies); err != nil {
			w.t.Fatal(err)
		}
		out[id] = r
	}
	if err := rows.Err(); err != nil {
		w.t.Fatal(err)
	}
	return out
}

// val is a nullable column as the test reads it: "—" for NULL.
func val[T int16 | int32 | int64 | bool](v *T) string {
	if v == nil {
		return "—"
	}
	switch x := any(*v).(type) {
	case bool:
		if x {
			return "true"
		}
		return "false"
	case int16:
		return num(ptr(int64(x)))
	case int32:
		return num(ptr(int64(x)))
	case int64:
		return num(&x)
	}
	return "?"
}

func ptr(v int64) *int64 { return &v }

// TestGridDB_ALockedWeekReadsItsSnapshot (M17-38 choices 10, 11; M17-39 choice 6; T7 (a), T10 (a); the checklist's row
// 16): A's week on 40 h monthly full-time contracts (a leave day 400 minutes), in head office's view, the week over --
//   - over: 45 h at A and a 9 h Saturday at B (the full run: 54 h), a 40 h plan at A: Fixed 2400, Overtime +300 (the
//     unit's 45 h), Planned 2400, Difference +300; the Overtime page's week +840 (the full run's 54 h);
//   - changed: 36 h and an approved sick Friday: Fixed 2000, Overtime +160;
//   - visitor (home B): 9 h here against an 8 h slice: Fixed "—", Overtime +540, Planned 480;
//   - hourly: "—" both (GC-03).
//
// THE SNAPSHOT IS THE LIVE READ AT THE LOCK: each person's row holds version 2 and exactly the figures the grid and the
// Overtime page drew a moment before (worked = the page's full run, owed = the grid's Fixed, the credit days, the bit,
// planned = the grid's Planned; a visitor's week figures NULL). Then, after the lock: over's contract drops to 30 h and
// a Saturday is planned, changed becomes part time, over works three more hours at A on the Sunday (a late home punch,
// M17-38 Kabul 8) and a late visitor works at A. The locked grid and the locked Overtime page move by none of it (the
// late visitor is live and marked, NotInSnapshot); the CONTROL unlocks the week and the live figures move (Fixed 1800,
// over's Total 2880 with the Sunday, changed "—", Planned 2880). Leave is not changed after the lock: the lock refuses
// a leave write into its week (00161's belt). over's worked minutes (3240, the full run with B's Saturday) are not its
// unit Total (2700), so the snapshot's worked_minutes is the full run, not the unit's.
func TestGridDB_ALockedWeekReadsItsSnapshot(t *testing.T) {
	w, svc, locks := newGridWorld(t)
	svc = w.snapshotService(svc)
	over, changed, visitor, hourly := w.person(w.a), w.person(w.a), w.person(w.b), w.person(w.a)
	for _, p := range []uuid.UUID{over, changed, visitor} {
		w.staff(p, "monthly")
	}
	w.staff(hourly, "hourly")
	w.workDays(over, 0, 1, 2, 3, 4)
	w.tap(over, w.b, 5, 9, "in")
	w.tap(over, w.b, 5, 18, "out")
	w.workDays(changed, 0, 1, 2, 3)
	w.sickDay(changed, 4)
	w.workDays(visitor, 1)
	w.workDays(hourly, 0)
	for i := range 5 {
		w.planAt(over, w.a, i, "09:00", "17:00")
	}
	w.planAt(visitor, w.a, 1, "10:00", "18:00")

	unit := tenant.Unit{LocationID: w.a}
	q := workhours.GridQuery{TenantID: w.tenant, Unit: unit, Week: w.week, View: permission.ViewAll(), CardView: permission.ViewAll(),
		Overtime: &workhours.OvertimeAsk{WeekOver: workweek.WeekOverSundayBusinessDay, Now: w.over()}, Planned: true}
	type want struct {
		id                  uuid.UUID
		fixed, ot, plan, df string
	}
	atTheLock := []want{
		{over, "2400", "300", "2400", "300"},
		{changed, "2000", "160", "—", "—"},
		{visitor, "—", "540", "480", "60"},
		{hourly, "—", "—", "—", "—"},
	}
	check := func(name string, g workhours.Grid, wants []want) {
		t.Helper()
		if g.Overtime != workhours.OvertimeRead || !g.Planned {
			t.Fatalf("%s: overtime state %v, planned read %v; want both read", name, g.Overtime, g.Planned)
		}
		for _, c := range wants {
			r := rowOf(t, g, c.id)
			if num(r.Fixed) != c.fixed || num(r.Overtime) != c.ot || num(r.Planned) != c.plan || num(r.Difference) != c.df {
				t.Errorf("%s: %v draws Fixed %s, Overtime %s, Planned %s, Difference %s; want %s, %s, %s, %s", name, c.id,
					num(r.Fixed), num(r.Overtime), num(r.Planned), num(r.Difference), c.fixed, c.ot, c.plan, c.df)
			}
		}
	}
	live, err := svc.Grid(w.ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	check("the live week", live, atTheLock)
	page := w.score(svc, w.query(over, changed, visitor, hourly))
	if r := w.weekOf(page[over].Month); r.Worked != 3240 || r.Balance != 840 || r.Locked {
		t.Fatalf("PREMISE: over's live page week: worked %d, balance %d, locked %v; want 3240 (the full run), +840, false", r.Worked, r.Balance, r.Locked)
	}

	gridLockWait(t, "PREMISE: head office locks the week", func() error {
		_, err := locks.Lock(w.ctx, gridActor{w.tenant, w.head}, unit, w.week)
		return err
	})
	frozen := w.frozenRows()
	if len(frozen) != 4 {
		t.Fatalf("the snapshot holds %d people; want the four drawn", len(frozen))
	}
	for _, c := range atTheLock {
		f, r, row := frozen[c.id], w.weekOf(page[c.id].Month), rowOf(t, live, c.id)
		home := !row.Visitor
		wantWorked, wantUnbucketed, wantCredit := "—", "—", "—"
		if home {
			wantWorked, wantUnbucketed, wantCredit = num(&r.Worked), num(ptr(int64(r.Unbucketed))), num(ptr(int64(r.CreditDays)))
		}
		wantOwed := "—"
		if home && r.Reason == "" {
			wantOwed = num(&r.Owed)
		}
		wantPlanned := "0"
		if row.Planned != nil {
			wantPlanned = num(row.Planned)
		}
		if f.home != home || val(f.version) != "2" || val(f.worked) != wantWorked || val(f.unbucketed) != wantUnbucketed ||
			val(f.credit) != wantCredit || val(f.owed) != wantOwed || val(f.applies) != val(ptr2(r.Reason == "")) ||
			val(f.planned) != wantPlanned {
			t.Errorf("%v's snapshot: home %v version %s worked %s unbucketed %s credit %s owed %s applies %s planned %s; "+
				"want the live read's: %v 2 %s %s %s %s %s %s", c.id, f.home, val(f.version), val(f.worked), val(f.unbucketed),
				val(f.credit), val(f.owed), val(f.applies), val(f.planned), home, wantWorked, wantUnbucketed, wantCredit,
				wantOwed, val(ptr2(r.Reason == "")), wantPlanned)
		}
		if home && r.Reason == "" && num(row.Fixed) != wantOwed {
			t.Errorf("%v: the grid's Fixed %s is not the frozen owed %s", c.id, num(row.Fixed), wantOwed)
		}
	}

	w.markedExec(w.head, `UPDATE employees SET fixed_hours = 30 WHERE tenant_id = $1 AND id = $2`, w.tenant, over)
	w.markedExec(w.head, `UPDATE employees SET employment_type = 'part_time' WHERE tenant_id = $1 AND id = $2`, w.tenant, changed)
	w.planAt(over, w.a, 5, "09:00", "17:00")
	w.tap(over, w.a, 6, 9, "in")
	w.tap(over, w.a, 6, 12, "out")
	late := w.person(w.b)
	w.staff(late, "monthly")
	w.workDays(late, 2)

	locked, err := svc.Grid(w.ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	check("the locked week after the changes", locked, atTheLock)
	if r := rowOf(t, locked, late); !r.NotInSnapshot || num(r.Overtime) != "540" || r.Fixed != nil || r.Planned != nil {
		t.Errorf("the late visitor: not in the snapshot %v, Overtime %s, Fixed %s, Planned %s; want true, the live +540, —, —",
			r.NotInSnapshot, num(r.Overtime), num(r.Fixed), num(r.Planned))
	}
	page = w.score(svc, w.query(over, changed))
	if r := w.weekOf(page[over].Month); !r.Locked || r.Owed != 2400 || r.Worked != 3240 || r.Balance != 840 || r.Credit != 0 {
		t.Errorf("over's locked page week: locked %v owed %d worked %d balance %d credit %d; want true 2400 3240 +840 0",
			r.Locked, r.Owed, r.Worked, r.Balance, r.Credit)
	}
	if r := w.weekOf(page[changed].Month); !r.Locked || r.Reason != "" || r.Owed != 2000 || r.CreditDays != 1 || r.Balance != 160 {
		t.Errorf("changed's locked page week: locked %v reason %q owed %d credit days %d balance %d; want true, eligible "+
			"(the frozen bit), 2000, 1, +160", r.Locked, r.Reason, r.Owed, r.CreditDays, r.Balance)
	}

	gridLockWait(t, "CONTROL: head office unlocks the week", func() error {
		_, err := locks.Unlock(w.ctx, gridActor{w.tenant, w.head}, unit, w.week)
		return err
	})
	open, err := svc.Grid(w.ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	check("CONTROL: the unlocked week", open, []want{
		{over, "1800", "1080", "2880", "0"},
		{changed, "—", "—", "—", "—"},
	})
	page = w.score(svc, w.query(over))
	if r := w.weekOf(page[over].Month); r.Locked || r.Owed != 1800 {
		t.Errorf("CONTROL: over's unlocked page week: locked %v owed %d; want false, the live 1800", r.Locked, r.Owed)
	}
}

func ptr2(b bool) *bool { return &b }

// TestGridDB_APhaseDLockIsNotComputed (T8 (a)): a week locked while the business had no overtime reader holds Phase D
// rows (figures_version NULL). Read once the reader is there:
//   - the locked grid reads its columns, and the snapshot person's four cells are "not computed" (Row.NotComputed,
//     Row.PlanNotComputed) with no value and nothing in the footers -- never the live figures (ADR 0053 §2.2);
//   - a person added after the lock is live, as their minutes are (NotInSnapshot);
//   - the Overtime page's week is NotComputed and the month has no net, though the live week owes 2400 and is short;
//   - on B, while it is not locked, the same person is a visitor whose home week is the Phase D lock: their row is not
//     computed (the reader's PreLock), and B's Fixed and Overtime footer is "—", not a sum short of them, while B's own
//     home person keeps their live figures;
//   - B is then locked with the reader on: B's home person's row is version 2, and the visitor's is Phase D's -- their
//     home week's standing at the Phase D lock is unknown, so B freezes no bit for them (an empty reason is not
//     "eligible") and their B cells stay not computed (their B plan is not frozen either: Figures holds it).
//
// CONTROL: unlocked, the same person's week is the live read (owed 2400) on both pages.
func TestGridDB_APhaseDLockIsNotComputed(t *testing.T) {
	w, svc, locks := newGridWorld(t)
	p := w.person(w.a)
	w.staff(p, "monthly")
	w.workDays(p, 0, 1, 2, 3, 4)
	w.planAt(p, w.a, 0, "09:00", "17:00")
	w.tap(p, w.b, 5, 9, "in")
	w.tap(p, w.b, 5, 12, "out")
	bHome := w.person(w.b)
	w.staff(bHome, "monthly")
	w.tap(bHome, w.b, 0, 9, "in")
	w.tap(bHome, w.b, 0, 18, "out")
	unit := tenant.Unit{LocationID: w.a}
	gridLockWait(t, "PREMISE: head office locks the week", func() error {
		_, err := locks.Lock(w.ctx, gridActor{w.tenant, w.head}, unit, w.week)
		return err
	})
	if f := w.frozenRows()[p]; f.version != nil || f.applies != nil || f.planned != nil {
		t.Fatalf("PREMISE: the lock without an overtime reader wrote version %s, applies %s, planned %s; want a Phase D row",
			val(f.version), val(f.applies), val(f.planned))
	}
	// A visitor (home at B, not locked yet): a unit assignment into A's locked week is a write the lock refuses.
	late := w.person(w.b)
	w.staff(late, "monthly")
	w.workDays(late, 2)
	svc = w.snapshotService(svc)
	q := workhours.GridQuery{TenantID: w.tenant, Unit: unit, Week: w.week, View: permission.ViewAll(),
		CardView: permission.ViewAll(), Overtime: &workhours.OvertimeAsk{WeekOver: workweek.WeekOverSundayBusinessDay, Now: w.over()},
		Planned: true}
	g, err := svc.Grid(w.ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if r := rowOf(t, g, p); g.Overtime != workhours.OvertimeRead || !g.Planned || !r.NotComputed || !r.PlanNotComputed ||
		r.Fixed != nil || r.Overtime != nil || r.Planned != nil || r.Difference != nil {
		t.Errorf("the Phase D lock: state %v, planned read %v, not computed %v/%v, Fixed %s, Overtime %s, Planned %s, "+
			"Difference %s; want read, not computed, no value", g.Overtime, g.Planned, r.NotComputed, r.PlanNotComputed,
			num(r.Fixed), num(r.Overtime), num(r.Planned), num(r.Difference))
	}
	if r := rowOf(t, g, late); !r.NotInSnapshot || r.NotComputed || r.PlanNotComputed || r.Overtime == nil {
		t.Errorf("the visitor added after the lock: not in the snapshot %v, not computed %v/%v, Overtime %s; want live",
			r.NotInSnapshot, r.NotComputed, r.PlanNotComputed, num(r.Overtime))
	}
	if g.FixedTotal != nil || g.OvertimeTotal != nil || g.PlannedTotal != nil || g.DifferenceTotal != nil {
		t.Errorf("the Phase D lock's footer: %s %s %s %s; want — in every column (the late person is in no footer)",
			num(g.FixedTotal), num(g.OvertimeTotal), num(g.PlannedTotal), num(g.DifferenceTotal))
	}
	bq := q
	bq.Unit = tenant.Unit{LocationID: w.b}
	checkB := func(name string) {
		t.Helper()
		bg := mustGrid(t, svc, w, bq)
		if r := rowOf(t, bg, p); !r.Visitor || !r.NotComputed || r.Overtime != nil {
			t.Errorf("%s: the visitor whose home week is the Phase D lock: visitor %v, not computed %v, Overtime %s; want "+
				"true, true, —", name, r.Visitor, r.NotComputed, num(r.Overtime))
		}
		if r := rowOf(t, bg, bHome); r.NotComputed || r.Fixed == nil || r.Overtime == nil {
			t.Errorf("%s: B's home person: not computed %v, Fixed %s, Overtime %s; want figures", name, r.NotComputed, num(r.Fixed), num(r.Overtime))
		}
		// A visitor has no Fixed, so the not computed visitor shortens the Overtime footer alone (the lens's LOW): Fixed
		// is the home rows' sum.
		var homeFixed int64
		for _, r := range bg.Rows {
			if !r.Visitor && !r.NotInSnapshot && r.Fixed != nil {
				homeFixed += *r.Fixed
			}
		}
		if bg.FixedTotal == nil || *bg.FixedTotal != homeFixed || homeFixed == 0 || bg.OvertimeTotal != nil {
			t.Errorf("%s: B's footer over a not computed visitor: Fixed %s, Overtime %s; want %d (the home rows) and —", name,
				num(bg.FixedTotal), num(bg.OvertimeTotal), homeFixed)
		}
	}
	// Unlocked B: the visitor is not computed through the reader alone (their home week's PreLock).
	checkB("B, not locked")
	gridLockWait(t, "PREMISE: head office locks B's week with the reader on", func() error {
		_, err := locks.Lock(w.ctx, gridActor{w.tenant, w.head}, tenant.Unit{LocationID: w.b}, w.week)
		return err
	})
	if f := w.frozenRowsAt(w.b); f[bHome].version == nil || !f[bHome].home || f[p].version != nil || f[p].applies != nil {
		t.Errorf("B's snapshot: home person version %s, visitor version %s applies %s; want 2 and a Phase D visitor row",
			val(f[bHome].version), val(f[p].version), val(f[p].applies))
	}
	// Locked B: the visitor's B row is Phase D's, so the grid's own snapshot says the same; bHome's figures are frozen.
	checkB("B, locked")
	m := w.score(svc, w.query(p))[p].Month
	if r := w.weekOf(m); r.State != overtime.NotComputed || r.Owed != 0 || r.Worked != 0 {
		t.Errorf("the Phase D lock on the page: state %v owed %d worked %d; want NotComputed and no figure", r.State, r.Owed, r.Worked)
	}
	if !m.NotComputed || !m.Eligible || m.Overtime != 0 || m.Deficit != 0 {
		t.Errorf("the Phase D lock's month: not computed %v eligible %v net %d/%d; want no net", m.NotComputed, m.Eligible,
			m.Overtime, m.Deficit)
	}

	gridLockWait(t, "CONTROL: head office unlocks the week", func() error {
		_, err := locks.Unlock(w.ctx, gridActor{w.tenant, w.head}, unit, w.week)
		return err
	})
	if r := rowOf(t, mustGrid(t, svc, w, q), p); r.NotComputed || r.PlanNotComputed || num(r.Fixed) != "2400" {
		t.Errorf("CONTROL: the unlocked grid: not computed %v/%v, Fixed %s; want the live 2400", r.NotComputed, r.PlanNotComputed, num(r.Fixed))
	}
	m = w.score(svc, w.query(p))[p].Month
	if r := w.weekOf(m); r.State == overtime.NotComputed || r.Owed != 2400 || m.NotComputed {
		t.Errorf("CONTROL: the unlocked page week: state %v owed %d, month not computed %v; want the live 2400", r.State, r.Owed, m.NotComputed)
	}
}

// mustGrid is svc's grid for q.
func mustGrid(t *testing.T, svc *grid.Service, w *gridWorld, q workhours.GridQuery) workhours.Grid {
	t.Helper()
	g, err := svc.Grid(w.ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	return g
}
