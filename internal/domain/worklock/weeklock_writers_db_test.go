package worklock_test

// weeklock_writers_db_test.go -- M17-31's writer refusals the third eye found untested, on real Postgres through the
// domain (the wlWorld of worklock_db_test.go): a hire into a locked hire week is written and the lock's snapshot does
// not move (choice 12, FD-6); and the order pin "the scope (or the person) before the week step" (choice 9) for a void
// and a move -- an out-of-scope void in a locked week is the same 404 as a record that does not exist, a move of no such
// person into a locked week is "no such employee", never ErrWeekLocked.
//
// Every fixture moment sits at noon on the Wednesday of LAST week in the business's zone: no business-day cutoff and no
// Monday boundary can move it out of the week the test locks.

import (
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/void"
	"github.com/atknatk/tappa/internal/domain/worklock"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/test/dbenv"
)

// lastWeekNoon is noon on the Wednesday of the week before w.week, in the business's zone.
func (w *wlWorld) lastWeekNoon() (workweek.Week, time.Time) {
	wk := w.week.Prev()
	return wk, workweek.StartOfDay(wk.Monday().AddDays(2), w.zone).Add(12 * time.Hour)
}

// lockAs locks (unit, week) as head office and fails the test when it does not.
func (w *wlWorld) lockAs(unit tenant.Unit, week workweek.Week) worklock.State {
	w.t.Helper()
	var st worklock.State
	dbenv.RetryLockWait(w.t, fmt.Sprintf("PREMISE: head office locks %s at %s", week, unit.UnitText()), worklock.ErrUnitBusy, func() error {
		var err error
		st, err = w.svc.Lock(w.ctx, testActor{w.tenant, w.head}, unit, week)
		return err
	})
	return st
}

// venueWithPerson adds a second venue and a person homed there (profile and a dated unit row from eight weeks back).
func (w *wlWorld) venueWithPerson() (venue, person uuid.UUID) {
	w.t.Helper()
	if err := w.owner.QueryRow(w.ctx, `INSERT INTO locations (tenant_id, name) VALUES ($1, 'm17-31 other venue') RETURNING id`, w.tenant).Scan(&venue); err != nil {
		w.t.Fatal(err)
	}
	person = uuid.New()
	w.exec(`INSERT INTO employees (id, tenant_id, location_id, full_name, status, invited_at) VALUES ($1, $2, $3, 'M17-31 Other', 'active', now())`,
		person, w.tenant, venue)
	w.exec(`INSERT INTO employee_unit_assignments (tenant_id, employee_id, location_id, effective_from, source) VALUES ($1, $2, $3, $4::date, 'backfill')`,
		w.tenant, person, venue, w.week.Monday().AddDays(-56).String())
	return venue, person
}

// tapOf writes a qr tap of person at venue at `at`, as the owner in the business's context.
func (w *wlWorld) tapOf(person, venue uuid.UUID, at time.Time) uuid.UUID {
	w.t.Helper()
	var id uuid.UUID
	if err := w.ownerTx(func(tx pgx.Tx) error {
		return tx.QueryRow(w.ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type)
		                           VALUES ($1, $2, $3, $4, 'ok', 'qr', 'in') RETURNING id`, w.tenant, person, venue, at).Scan(&id)
	}); err != nil {
		w.t.Fatalf("a tap: %v", err)
	}
	return id
}

// snapshotOf is the lock's frozen rows, people and days, as sorted text (numbers and ids only).
func (w *wlWorld) snapshotOf(lockID uuid.UUID) []string {
	w.t.Helper()
	var out []string
	for _, q := range []string{
		`SELECT 'p ' || employee_id::text || ' ' || total_minutes || ' ' || rows_seen || ' ' || home FROM work_week_lock_people WHERE tenant_id = $1 AND lock_id = $2`,
		`SELECT 'd ' || employee_id::text || ' ' || work_date || ' ' || unit_minutes || ' ' || elsewhere_minutes FROM work_week_lock_days WHERE tenant_id = $1 AND lock_id = $2`,
	} {
		rows, err := w.owner.Query(w.ctx, q, w.tenant, lockID)
		if err != nil {
			w.t.Fatalf("read the snapshot: %v", err)
		}
		for rows.Next() {
			var s string
			if err := rows.Scan(&s); err != nil {
				rows.Close()
				w.t.Fatal(err)
			}
			out = append(out, s)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			w.t.Fatal(err)
		}
	}
	slices.Sort(out)
	return out
}

// TestWeekLockDB_AHireIntoALockedHireWeekIsWrittenAndTheSnapshotStays (choice 12, FD-6; the card's "Staff.Add işe giriş
// haftası kilitliyken yazılır ve görüntü değişmez"): last week is locked with the home person in its snapshot; a hire
// dated last Wednesday is written -- the employee row and the first unit row from last Monday (00161's belt passes a
// person's first row) -- and the snapshot's rows, the lock's events and its state are as they were. The add is wired
// as production wires Staff (HoldWeeks(worklock.Holder{})): Add takes no unit key whatever the wiring.
func TestWeekLockDB_AHireIntoALockedHireWeekIsWrittenAndTheSnapshotStays(t *testing.T) {
	w := newWLWorld(t)
	week, noon := w.lastWeekNoon()
	w.tapOf(w.person, w.venue, noon)
	st := w.lockAs(w.unit, week)
	before := w.snapshotOf(st.LockID)
	if len(before) == 0 {
		t.Fatal("PREMISE: the lock's snapshot holds the home person")
	}
	events := w.count(`SELECT count(*) FROM work_week_locks WHERE tenant_id = $1`, w.tenant)

	staff, err := tenant.NewStaff(w.data, w.trail, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	staff.HoldWeeks(worklock.Holder{})
	wed := week.Monday().AddDays(2)
	hire := time.Date(wed.Year, wed.Month, wed.Day, 0, 0, 0, 0, time.UTC)
	p, err := staff.Add(w.ctx, tenant.AddCommand{
		TenantID: w.tenant, ActorID: w.own, Actor: testActor{w.tenant, w.own},
		FullName: "M17-31 Hire", LocationID: w.venue, HireDate: &hire,
	})
	if err != nil {
		t.Fatalf("a hire into the locked hire week: %v, want it written", err)
	}
	if n := w.count(`SELECT count(*) FROM employees WHERE tenant_id = $1 AND id = $2`, w.tenant, p.ID); n != 1 {
		t.Errorf("%d employee rows of the hire, want 1", n)
	}
	if n := w.count(`SELECT count(*) FROM employee_unit_assignments WHERE tenant_id = $1 AND employee_id = $2 AND location_id = $3 AND effective_from = $4::date`,
		w.tenant, p.ID, w.venue, week.Monday().String()); n != 1 {
		t.Errorf("%d first unit rows of the hire from the locked week's Monday, want 1", n)
	}
	if after := w.snapshotOf(st.LockID); !slices.Equal(after, before) {
		t.Errorf("the snapshot after the hire %v, want it unchanged %v", after, before)
	}
	if n := w.count(`SELECT count(*) FROM work_week_lock_people WHERE tenant_id = $1 AND employee_id = $2`, w.tenant, p.ID); n != 0 {
		t.Errorf("the hire is in %d snapshot rows, want none (the snapshot does not hold them)", n)
	}
	if n := w.count(`SELECT count(*) FROM work_week_locks WHERE tenant_id = $1`, w.tenant); n != events {
		t.Errorf("%d lock events after the hire, want %d", n, events)
	}
	if now, err := w.svc.StateOf(w.ctx, w.tenant, w.unit, week); err != nil || !now.Locked || now.LockID != st.LockID {
		t.Errorf("the week's state after the hire: %+v (%v), want the same lock", now, err)
	}
}

// TestWeekLockDB_AVoidOutOfScopeInALockedWeekIsUnknown (choice 9: the scope before the week step): a record at another
// venue, in a week locked at that venue's unit, voided by a branch manager of the world's venue -- singly and in a batch
// -- is ErrUnknownRecord (a record that does not exist answers the same), never ErrWeekLocked, and no void is written.
// CONTROL: head office's void of the same record is ErrWeekLocked (the record's week is locked for a writer who sees it).
func TestWeekLockDB_AVoidOutOfScopeInALockedWeekIsUnknown(t *testing.T) {
	w := newWLWorld(t)
	voids, err := void.New(w.data, w.trail, func(id uuid.UUID) bool { return id == w.tenant }, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	other, there := w.venueWithPerson()
	week, noon := w.lastWeekNoon()
	record := w.tapOf(there, other, noon)
	w.lockAs(tenant.Unit{LocationID: other}, week)
	voided := func() int {
		return w.count(`SELECT count(*) FROM transaction_voids WHERE tenant_id = $1`, w.tenant)
	}

	branch := testActor{w.tenant, w.br}
	_, hidden := voids.Void(w.ctx, branch, record, "typed twice")
	if !errors.Is(hidden, void.ErrUnknownRecord) || errors.Is(hidden, tenant.ErrWeekLocked) {
		t.Errorf("an out-of-scope void in the locked week: %v, want ErrUnknownRecord", hidden)
	}
	_, unknown := voids.Void(w.ctx, branch, uuid.New(), "typed twice")
	if !errors.Is(unknown, void.ErrUnknownRecord) {
		t.Errorf("a void of no record: %v, want ErrUnknownRecord", unknown)
	}
	if hidden != nil && unknown != nil && hidden.Error() != unknown.Error() {
		t.Errorf("the out-of-scope answer differs from the unknown one: %q, %q", hidden, unknown)
	}
	if _, err := voids.VoidMany(w.ctx, branch, void.Request{IDs: []uuid.UUID{record}, Reason: "typed twice"}); !errors.Is(err, void.ErrUnknownRecord) || errors.Is(err, tenant.ErrWeekLocked) {
		t.Errorf("an out-of-scope batch in the locked week: %v, want ErrUnknownRecord", err)
	}
	if n := voided(); n != 0 {
		t.Errorf("%d voids after the refusals, want 0", n)
	}
	if _, err := voids.Void(w.ctx, testActor{w.tenant, w.head}, record, "typed twice"); !errors.Is(err, tenant.ErrWeekLocked) {
		t.Errorf("CONTROL: head office's void of the same record: %v, want ErrWeekLocked", err)
	}
	if n := voided(); n != 0 {
		t.Errorf("%d voids after the control's refusal, want 0", n)
	}
}

// TestWeekLockDB_AMoveOfNoSuchPersonIsUnknownBeforeTheWeek (choice 9: the person before the week step): with the
// destination venue's unit locked in the week a move would count from, a move of a person who does not exist is
// ErrUnknownEmployee, never ErrWeekLocked, and writes nothing. CONTROL: the world's person's move to the same
// destination is ErrWeekLocked.
//
// Both this week and next are locked at the destination: the move's week is the next Monday after the BUSINESS's today
// (tenant.Staff's own reader), which can be this week's Monday in the small hours of a Monday before the day's cutoff.
//
// NOT A SCOPE PIN: Staff.Move asks no scope in the domain -- the panel's move route is head office's alone
// (scopeHeadOffice, internal/handler/scope.go), so a branch manager never reaches it; the 404 the move has before its
// week step is "no such employee".
func TestWeekLockDB_AMoveOfNoSuchPersonIsUnknownBeforeTheWeek(t *testing.T) {
	w := newWLWorld(t)
	var other uuid.UUID
	if err := w.owner.QueryRow(w.ctx, `INSERT INTO locations (tenant_id, name) VALUES ($1, 'm17-31 destination') RETURNING id`, w.tenant).Scan(&other); err != nil {
		t.Fatal(err)
	}
	dest := tenant.Unit{LocationID: other}
	this := workweek.WeekAt(time.Now(), w.zone)
	w.lockAs(dest, this)
	w.lockAs(dest, this.Next())
	staff, err := tenant.NewStaff(w.data, w.trail, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	staff.HoldWeeks(worklock.Holder{})
	units := func() int {
		return w.count(`SELECT count(*) FROM employee_unit_assignments WHERE tenant_id = $1`, w.tenant)
	}
	before := units()
	move := func(person uuid.UUID) error {
		_, err := staff.Move(w.ctx, tenant.MoveCommand{TenantID: w.tenant, EmployeeID: person, ActorID: w.own,
			Actor: testActor{w.tenant, w.own}, LocationID: other})
		return err
	}
	if err := move(uuid.New()); !errors.Is(err, tenant.ErrUnknownEmployee) || errors.Is(err, tenant.ErrWeekLocked) {
		t.Errorf("a move of no such person into the locked week: %v, want ErrUnknownEmployee", err)
	}
	if err := move(w.person); !errors.Is(err, tenant.ErrWeekLocked) {
		t.Errorf("CONTROL: the person's move into the locked week: %v, want ErrWeekLocked", err)
	}
	if n := w.count(`SELECT count(*) FROM employees WHERE id = $1 AND location_id = $2`, w.person, w.venue); n != 1 {
		t.Error("the refused move changed the person's venue")
	}
	if n := units(); n != before {
		t.Errorf("%d unit rows after the refusals, want %d", n, before)
	}
}
