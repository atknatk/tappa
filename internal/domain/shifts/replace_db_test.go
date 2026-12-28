package shifts

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/domain/shiftplan"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/store"
	"github.com/atknatk/tappa/test/dbenv"
)

// TestReplaceDaysDB_SH is the card's D vectors SH-12...SH-16 against the database (row names are the case ids). A is
// the person's home venue, B another venue; the vectors' Monday and Tuesday are a Monday and Tuesday two weeks ahead
// (fixture_db_test.go: the database's lock reads its own clock).
//   - SH-12: A holds 17:00-23:00; B writes 10:00-17:00 on the same day -> ErrClash (the boundary is inside, SH-08),
//     naming A's venue, the date and A's times (Q85 (a)); nothing is written and A's row stays live.
//   - SH-13: the same start; B writes 10:00-16:00 -> accepted; the person has two live rows that day.
//   - SH-14: one write of 10:00-15:00 and 14:00-18:00 -> ErrSelfOverlap; nothing is written.
//   - SH-15: A holds 08:00-16:00; A writes 09:00-17:00 -> one live row, 09:00-17:00; the old one removed (its
//     'removed' child under the new entry).
//   - SH-16 (a): home unit A; B holds an 11:00-19:00 cover shift on Tuesday. A's 10:00-14:00 meets SH-12's rule (it
//     clashes: 409); A's 07:00-10:00 is written; A empties its cell -- in every case B's row stays live. (b) does
//     not apply: a unit is required (M17-12's 23502 case).
func TestReplaceDaysDB_SH(t *testing.T) {
	tests := []struct {
		name string
		run  func(t *testing.T, w *planWorld)
	}{
		{"SH-12 a clash with another unit's row is refused", func(t *testing.T, w *planWorld) {
			wk := w.planWeek(2)
			mon := []workweek.Date{wk.Monday()}
			held := w.mustWrite(w.unitA(), mon, slice(t, "17:00", "23:00"))
			rows, entries := w.counts()
			_, err := w.write(w.ownerActor(), w.unitB(), mon, slice(t, "10:00", "17:00"))
			var clash *ClashError
			if !errors.As(err, &clash) || !errors.Is(err, ErrClash) {
				t.Fatalf("B's 10:00-17:00: %v, want ErrClash", err)
			}
			if clash.Venue != "Venue A" || clash.Department != "" || clash.Date != wk.Monday() ||
				clash.Shift.Start.String() != "17:00" || clash.Shift.End.String() != "23:00" {
				t.Errorf("the clash names %+v, want Venue A's 17:00-23:00 on %s", clash, wk.Monday())
			}
			w.unchanged(rows, entries, "the refused write")
			if got := w.live(w.unitA(), wk); len(got) != 1 || got[0].ID != held.Created[0] {
				t.Errorf("A's live rows after the refusal: %+v, want its one row", got)
			}
			if got := w.live(w.unitB(), wk); len(got) != 0 {
				t.Errorf("B has %d live rows after the refusal", len(got))
			}
		}},
		{"SH-13 a gap of an hour is no clash", func(t *testing.T, w *planWorld) {
			wk := w.planWeek(2)
			mon := []workweek.Date{wk.Monday()}
			w.mustWrite(w.unitA(), mon, slice(t, "17:00", "23:00"))
			if _, err := w.write(w.ownerActor(), w.unitB(), mon, slice(t, "10:00", "16:00")); err != nil {
				t.Fatalf("B's 10:00-16:00: %v, want it written", err)
			}
			a, b := w.live(w.unitA(), wk), w.live(w.unitB(), wk)
			if len(a) != 1 || len(b) != 1 || b[0].Start.String() != "10:00" || b[0].End.String() != "16:00" {
				t.Errorf("the person's day: A %+v, B %+v; want one row at each", a, b)
			}
		}},
		{"SH-14 a write's own slices clash", func(t *testing.T, w *planWorld) {
			wk := w.planWeek(2)
			_, err := w.write(w.ownerActor(), w.unitA(), []workweek.Date{wk.Monday()}, slice(t, "10:00", "15:00"), slice(t, "14:00", "18:00"))
			wantErr(t, err, ErrSelfOverlap, "10:00-15:00 with 14:00-18:00")
			w.unchanged(0, 0, "the refused write")
		}},
		{"SH-15 a unit's write replaces its own row", func(t *testing.T, w *planWorld) {
			wk := w.planWeek(2)
			mon := []workweek.Date{wk.Monday()}
			old := w.mustWrite(w.unitA(), mon, slice(t, "08:00", "16:00"))
			got, err := w.write(w.ownerActor(), w.unitA(), mon, slice(t, "09:00", "17:00"))
			if err != nil {
				t.Fatalf("A's 09:00-17:00 over its 08:00-16:00: %v", err)
			}
			if len(got.Removed) != 1 || got.Removed[0] != old.Created[0] || len(got.Created) != 1 {
				t.Errorf("the write removed %v and created %v, want the old row removed and one created", got.Removed, got.Created)
			}
			rows := w.live(w.unitA(), wk)
			if len(rows) != 1 || rows[0].ID != got.Created[0] || rows[0].Start.String() != "09:00" || rows[0].End.String() != "17:00" {
				t.Errorf("A's live rows: %+v, want the one 09:00-17:00", rows)
			}
			if c, r := w.children(got.Entry); c != 1 || r != 1 {
				t.Errorf("the entry's children: %d created, %d removed; want 1 and 1", c, r)
			}
		}},
		{"SH-16 (a) the home unit's write keeps the cover shift", func(t *testing.T, w *planWorld) {
			wk := w.planWeek(2)
			tue := []workweek.Date{wk.Monday().AddDays(1)}
			cover := w.mustWrite(w.unitB(), tue, slice(t, "11:00", "19:00"))
			coverLive := func(what string) {
				t.Helper()
				if got := w.live(w.unitB(), wk); len(got) != 1 || got[0].ID != cover.Created[0] {
					t.Errorf("%s: B's live rows %+v, want the cover shift", what, got)
				}
			}
			_, err := w.write(w.ownerActor(), w.unitA(), tue, slice(t, "10:00", "14:00"))
			wantErr(t, err, ErrClash, "A's 10:00-14:00 beside B's 11:00-19:00 (SH-12's rule)")
			coverLive("after A's refused 10:00-14:00")
			if _, err := w.write(w.ownerActor(), w.unitA(), tue, slice(t, "07:00", "10:00")); err != nil {
				t.Fatalf("A's 07:00-10:00: %v", err)
			}
			coverLive("after A's 07:00-10:00")
			emptied, err := w.write(w.ownerActor(), w.unitA(), tue)
			if err != nil {
				t.Fatalf("A empties its cell: %v", err)
			}
			if len(emptied.Removed) != 1 || len(emptied.Created) != 0 {
				t.Errorf("emptying removed %v and created %v, want A's one row and nothing", emptied.Removed, emptied.Created)
			}
			if got := w.live(w.unitA(), wk); len(got) != 0 {
				t.Errorf("A's cell after emptying: %+v", got)
			}
			coverLive("after A emptied its cell")
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tc.run(t, newPlanWorld(t))
		})
	}
}

// TestReplaceDaysDB_TheLock is the plan lock enforced (Europe/Malta, the service's clock injected):
//   - SL-04's shape end to end: one second before the lock instant of a week two weeks ahead, its Wednesday is
//     written (the literal SL-04 instant is the Go gate's, TestLockedWeek_SL: the database's clock has passed it);
//   - SL-05 literally: at 2026-06-14T22:00:00Z and at 2026-06-17T12:00:00Z the dates 06-15, 06-17 and 06-21 are
//     ErrWeekLocked (403) naming the week of 2026-06-15 -- nothing written;
//   - SL-03 literally (winter): at 2026-01-11T23:00:00Z the week of 2026-01-12 is locked;
//   - THE DATABASE BELT: a write the Go gate lets through (the service's clock in 2020, the week of 2020-06-15) is
//     refused by 00142's INSERT-time trigger as tappa_app, and the answer is the same ErrWeekLocked -- nothing written;
//   - THE GO GATE ALONE (M17-14 round 2): a week two weeks ahead, which the database's clock still accepts, with the
//     service's clock at that week's lock instant (Monday 00:00 in Malta, the previous day's 22:00 or 23:00 UTC) and
//     one minute after it -- Monday, Wednesday and Sunday are ErrWeekLocked naming the week, nothing written. Only
//     the Go gate can refuse this, so it is red without the gate, with time.Now() for s.now() or with UTC for the
//     business's zone (at the Malta instant the UTC Monday has not begun).
func TestReplaceDaysDB_TheLock(t *testing.T) {
	at := func(t *testing.T, s string) func() time.Time {
		i := mustInstant(t, s)
		return func() time.Time { return i }
	}
	t.Run("SL-04 one second before", func(t *testing.T) {
		w := newPlanWorld(t)
		wk := w.planWeek(2)
		instant := wk.LockInstant(w.zone).Add(-time.Second)
		w.svc.now = func() time.Time { return instant }
		if _, err := w.write(w.ownerActor(), w.unitA(), []workweek.Date{wk.Monday().AddDays(2)}, slice(t, "09:00", "17:00")); err != nil {
			t.Fatalf("a Wednesday one second before its Monday: %v, want it written", err)
		}
		if got := w.live(w.unitA(), wk); len(got) != 1 {
			t.Errorf("%d live rows, want 1", len(got))
		}
	})
	for _, now := range []string{"2026-06-14T22:00:00Z", "2026-06-17T12:00:00Z"} {
		t.Run("SL-05 at "+now, func(t *testing.T) {
			w := newPlanWorld(t)
			w.svc.now = at(t, now)
			_, err := w.write(w.ownerActor(), w.unitA(),
				[]workweek.Date{mustDate(t, "2026-06-15"), mustDate(t, "2026-06-17"), mustDate(t, "2026-06-21")}, slice(t, "09:00", "17:00"))
			var locked *WeekLockedError
			if !errors.As(err, &locked) || !errors.Is(err, ErrWeekLocked) || locked.Week.String() != "2026-06-15" {
				t.Fatalf("the week of 2026-06-15: %v, want ErrWeekLocked naming it", err)
			}
			w.unchanged(0, 0, "the locked write")
		})
	}
	t.Run("SL-03 winter", func(t *testing.T) {
		w := newPlanWorld(t)
		w.svc.now = at(t, "2026-01-11T23:00:00Z")
		_, err := w.write(w.ownerActor(), w.unitA(), []workweek.Date{mustDate(t, "2026-01-12")}, slice(t, "09:00", "17:00"))
		wantErr(t, err, ErrWeekLocked, "the week of 2026-01-12 at its Monday's first instant")
		w.unchanged(0, 0, "the locked write")
	})
	for _, after := range []time.Duration{0, time.Minute} {
		t.Run(fmt.Sprintf("the Go gate alone, %s after the lock instant", after), func(t *testing.T) {
			w := newPlanWorld(t)
			wk := w.planWeek(2)
			instant := wk.LockInstant(w.zone).Add(after)
			w.svc.now = func() time.Time { return instant }
			_, err := w.write(w.ownerActor(), w.unitA(), []workweek.Date{wk.Monday(), wk.Monday().AddDays(2), wk.Sunday()}, slice(t, "09:00", "17:00"))
			var locked *WeekLockedError
			if !errors.As(err, &locked) || locked.Week != wk {
				t.Fatalf("the week of %s at %s: %v, want ErrWeekLocked naming it", wk, instant.UTC().Format(time.RFC3339), err)
			}
			w.unchanged(0, 0, "the locked write")
		})
	}
	t.Run("the database belt refuses what the Go gate let through", func(t *testing.T) {
		w := newPlanWorld(t)
		w.svc.now = at(t, "2020-06-01T00:00:00Z")
		_, err := w.write(w.ownerActor(), w.unitA(), []workweek.Date{mustDate(t, "2020-06-17")}, slice(t, "09:00", "17:00"))
		var locked *WeekLockedError
		if !errors.As(err, &locked) || locked.Week.String() != "2020-06-15" {
			t.Fatalf("the trigger's refusal: %v, want ErrWeekLocked naming the week of 2020-06-15", err)
		}
		w.unchanged(0, 0, "the refused write")
	})
}

// commitAsApp is a Database whose transaction runs on an OWNER connection -- 00142's INSERT-time belts do not bind it
// (choice 6) -- and commits as tappa_app (SET LOCAL SESSION AUTHORIZATION): a deferred trigger runs as the role
// current at commit, so 00143's commit-time lock check is the one that decides. The case "written while the week was
// open, committed after its Monday began" is built this way round because the database's clock is not the test's
// (00143's own test does the same).
type commitAsApp struct {
	t   *testing.T
	dsn string
}

func (c commitAsApp) WithTenant(ctx context.Context, tenantID uuid.UUID, fn db.TxFunc) error {
	conn, err := pgx.Connect(ctx, c.dsn)
	if err != nil {
		return err
	}
	defer func() {
		if err := conn.Close(context.Background()); err != nil {
			c.t.Logf("close: %v", err)
		}
	}()
	tx, err := conn.Begin(ctx)
	if err != nil {
		return err
	}
	rollback := func() {
		if err := tx.Rollback(context.Background()); err != nil && !errors.Is(err, pgx.ErrTxClosed) {
			c.t.Logf("rollback: %v", err)
		}
	}
	setTenant := func() error {
		_, err := tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true)`, tenantID.String())
		return err
	}
	if err := setTenant(); err != nil {
		rollback()
		return err
	}
	if err := fn(ctx, tx); err != nil {
		rollback()
		return err
	}
	if _, err := tx.Exec(ctx, `SET LOCAL SESSION AUTHORIZATION tappa_app`); err != nil {
		rollback()
		return err
	}
	if err := setTenant(); err != nil {
		rollback()
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("db: commit tx: %w", err)
	}
	return nil
}

// TestReplaceDaysDB_TheCommitTimeRefusalIsErrWeekLocked (M17-12 hand-over D4's second half; ADR 0052 "M17-12
// uygulama notu" 12 (D2)): 00143's refusal arrives as Commit's error, and the writer turns it into the same
// ErrWeekLocked -- the week named, nothing kept. The control: the same path for a week two weeks ahead commits.
func TestReplaceDaysDB_TheCommitTimeRefusalIsErrWeekLocked(t *testing.T) {
	dsn := os.Getenv("DATABASE_MIGRATE_URL")
	if dsn == "" {
		dbenv.Skip(t, "DATABASE_MIGRATE_URL not set; the commit-time belt is fired from an owner session (real Postgres required)")
	}
	w := newPlanWorld(t)
	svc := &Service{data: commitAsApp{t: t, dsn: dsn}, now: func() time.Time { return mustInstant(t, "2020-06-01T00:00:00Z") }}
	_, err := svc.ReplaceDays(context.Background(), w.ownerActor(), ReplaceDays{EmployeeID: w.employee, Unit: w.unitA(),
		Dates: []workweek.Date{mustDate(t, "2020-06-17")}, Slices: []shiftplan.Shift{slice(t, "09:00", "17:00")}})
	var locked *WeekLockedError
	if !errors.As(err, &locked) || locked.Week.String() != "2020-06-15" {
		t.Fatalf("the commit as tappa_app of a locked week's row: %v, want ErrWeekLocked naming the week of 2020-06-15", err)
	}
	w.unchanged(0, 0, "the commit refused")

	svc.now = time.Now
	wk := w.planWeek(2)
	if _, err := svc.ReplaceDays(context.Background(), w.ownerActor(), ReplaceDays{EmployeeID: w.employee, Unit: w.unitA(),
		Dates: []workweek.Date{wk.Monday()}, Slices: []shiftplan.Shift{slice(t, "09:00", "17:00")}}); err != nil {
		t.Fatalf("the CONTROL (an open week by the same path): %v", err)
	}
	if got := w.live(w.unitA(), wk); len(got) != 1 {
		t.Errorf("the control left %d live rows, want 1", len(got))
	}
}

// TestReplaceDaysDB_EveryDateIsCheckedFirst (HR-REF §2.12/4): a write of the seven days of a week whose SEVENTH day
// alone is refused writes no day -- (1) the seventh clashes with another unit's row; (2) the seventh is after the
// person's termination date. (The lock is a week's, and the seven dates are one week: "only the seventh locked" is
// not a shape this command can take.)
func TestReplaceDaysDB_EveryDateIsCheckedFirst(t *testing.T) {
	t.Run("the seventh clashes", func(t *testing.T) {
		w := newPlanWorld(t)
		wk := w.planWeek(2)
		days := wk.Days()
		w.mustWrite(w.unitB(), []workweek.Date{days[6]}, slice(t, "12:00", "13:00"))
		rows, entries := w.counts()
		_, err := w.write(w.ownerActor(), w.unitA(), days[:], slice(t, "10:00", "17:00"))
		wantErr(t, err, ErrClash, "seven days, the seventh beside B's row")
		w.unchanged(rows, entries, "the refused seven days")
		if got := w.live(w.unitA(), wk); len(got) != 0 {
			t.Errorf("A has %d live rows, want none", len(got))
		}
	})
	t.Run("the seventh is after the termination", func(t *testing.T) {
		w := newPlanWorld(t)
		wk := w.planWeek(2)
		days := wk.Days()
		leaver := uuid.New()
		w.person(leaver, w.venueA, "active", "", days[5].String())
		_, err := w.writeFor(leaver, w.ownerActor(), w.unitA(), days[:], slice(t, "10:00", "17:00"))
		var outside *EmploymentError
		if !errors.As(err, &outside) || outside.Date != days[6] {
			t.Fatalf("seven days, the seventh after the termination: %v, want ErrOutsideEmployment naming %s", err, days[6])
		}
		w.unchanged(0, 0, "the refused seven days")
	})
}

// TestReplaceDaysDB_TheScope (M17-04, ADR 0052 Ç1): the scope is read inside the write.
//   - a branch manager of A writes A's cell (the control) -- for a person of B too (a cover shift: the person may be
//     anybody of the business, HR-REF §2.1);
//   - B's cell and a venue that does not exist are the SAME refusal (ErrUnknownUnit, one sentence), nothing written;
//   - a branch manager with an empty scope writes nowhere, not even A;
//   - head office and the owner write A and B;
//   - an actor whose scope cannot be read is adminauth.ErrScopeUnavailable (the panel's 503);
//   - a mismatched pair (B's department named with venue A): to the branch manager of A it is the unknown unit (B is
//     outside its scope -- it learns nothing of B's department); to head office it is ErrUnitMismatch -- and it
//     writes no row (M17-12's hand-over D4).
func TestReplaceDaysDB_TheScope(t *testing.T) {
	w := newPlanWorld(t)
	wk := w.planWeek(2)
	mon := []workweek.Date{wk.Monday()}
	branch, empty, head := uuid.New(), uuid.New(), uuid.New()
	w.admin(branch, "manager", "locations", w.venueA)
	w.admin(empty, "manager", "locations")
	w.admin(head, "manager", "all")
	as := func(id uuid.UUID) testActor { return testActor{tenant: w.tenant, admin: id} }
	ofB := uuid.New()
	w.person(ofB, w.venueB, "active", "", "")

	if _, err := w.write(as(branch), w.unitA(), mon, slice(t, "08:00", "10:00")); err != nil {
		t.Fatalf("the CONTROL (the branch manager of A at A): %v", err)
	}
	if _, err := w.writeFor(ofB, as(branch), w.unitA(), mon, slice(t, "08:00", "10:00")); err != nil {
		t.Fatalf("the CONTROL (a cover shift: B's person at A): %v", err)
	}
	rows, entries := w.counts()
	_, outOfScope := w.write(as(branch), w.unitB(), mon, slice(t, "12:00", "14:00"))
	_, nowhere := w.write(as(branch), Unit{LocationID: uuid.New()}, mon, slice(t, "12:00", "14:00"))
	wantErr(t, outOfScope, ErrUnknownUnit, "the branch manager of A at B")
	wantErr(t, nowhere, ErrUnknownUnit, "a venue that does not exist")
	if outOfScope == nil || nowhere == nil || outOfScope.Error() != nowhere.Error() {
		t.Errorf("the two refusals differ: %q and %q", outOfScope, nowhere)
	}
	_, err := w.write(as(empty), w.unitA(), mon, slice(t, "12:00", "14:00"))
	wantErr(t, err, ErrUnknownUnit, "an empty scope at A")
	w.unchanged(rows, entries, "the refused writes")

	// Each on a day of its own: the person's rows of one day at two units would clash with each other.
	for i, c := range []struct {
		who string
		id  uuid.UUID
		u   Unit
	}{{"head office at A", head, w.unitA()}, {"head office at B", head, w.unitB()}, {"the owner at A", w.owner, w.unitA()}, {"the owner at B", w.owner, w.unitB()}} {
		if _, err := w.write(as(c.id), c.u, []workweek.Date{wk.Monday().AddDays(3 + i)}, slice(t, "12:00", "14:00")); err != nil {
			t.Errorf("%s: %v", c.who, err)
		}
	}

	_, err = w.write(as(uuid.New()), w.unitA(), mon, slice(t, "12:00", "14:00"))
	wantErr(t, err, adminauth.ErrScopeUnavailable, "an actor whose scope cannot be read")

	rows, entries = w.counts()
	mismatch := Unit{LocationID: w.venueA, DepartmentID: &w.depB}
	_, err = w.write(as(branch), mismatch, mon, slice(t, "15:00", "16:00"))
	wantErr(t, err, ErrUnknownUnit, "the branch manager of A naming B's department under A")
	_, err = w.write(as(head), mismatch, mon, slice(t, "15:00", "16:00"))
	wantErr(t, err, ErrUnitMismatch, "head office naming B's department under A")
	w.unchanged(rows, entries, "the mismatched pair")
	if _, err := w.write(as(head), Unit{LocationID: w.venueA, DepartmentID: &w.depA}, mon, slice(t, "15:00", "16:00")); err != nil {
		t.Errorf("the CONTROL (A's own department under A): %v", err)
	}
}

// TestInsertPlannedShift_TheStatementHoldsThePair: the belt under the writer's pair check -- InsertPlannedShift with
// a department of another venue writes NO ROW (pgx.ErrNoRows), as tappa_app; the control (the department under its
// own venue) writes one. One transaction, rolled back.
func TestInsertPlannedShift_TheStatementHoldsThePair(t *testing.T) {
	w := newPlanWorld(t)
	day := pgDay(w.planWeek(2).Monday())
	errRollback := errors.New("rollback: this probe keeps nothing")
	err := w.data.WithTenant(context.Background(), w.tenant, func(ctx context.Context, tx pgx.Tx) error {
		if err := w.ownerActor().Mark(ctx, tx); err != nil {
			return err
		}
		q := store.New(tx)
		p := store.InsertPlannedShiftParams{TenantID: w.tenant, EmployeeID: w.employee, LocationID: w.venueA, DepartmentID: &w.depB,
			WorkDate: day, StartTime: pgClock(9 * 60), EndTime: pgClock(17 * 60), CreatedBy: w.owner}
		if _, err := q.InsertPlannedShift(ctx, p); !errors.Is(err, pgx.ErrNoRows) {
			t.Errorf("B's department under venue A: %v, want no row", err)
		}
		p.DepartmentID = &w.depA
		if _, err := q.InsertPlannedShift(ctx, p); err != nil {
			t.Errorf("the CONTROL (A's department under A): %v", err)
		}
		return errRollback
	})
	if !errors.Is(err, errRollback) {
		t.Fatalf("the probe: %v", err)
	}
}

// TestReplaceDaysDB_ThePerson: an archived person and a day outside the employment window are refused, nothing
// written; a person of another business is the unknown person (RLS and the statement's tenant predicate). Control: a
// day on the hire date is written.
func TestReplaceDaysDB_ThePerson(t *testing.T) {
	w := newPlanWorld(t)
	wk := w.planWeek(2)
	mon := []workweek.Date{wk.Monday()}
	archived, hired := uuid.New(), uuid.New()
	w.person(archived, w.venueA, "deactivated", "", "")
	w.person(hired, w.venueA, "active", wk.Monday().AddDays(1).String(), "")
	other := newPlanWorld(t)

	_, err := w.writeFor(archived, w.ownerActor(), w.unitA(), mon, slice(t, "09:00", "17:00"))
	wantErr(t, err, ErrUnknownPerson, "an archived person")
	_, err = w.writeFor(other.employee, w.ownerActor(), w.unitA(), mon, slice(t, "09:00", "17:00"))
	wantErr(t, err, ErrUnknownPerson, "another business's person")
	_, err = w.writeFor(hired, w.ownerActor(), w.unitA(), mon, slice(t, "09:00", "17:00"))
	var outside *EmploymentError
	if !errors.As(err, &outside) || !errors.Is(err, ErrOutsideEmployment) || outside.Date != wk.Monday() {
		t.Errorf("the day before the hire date: %v, want ErrOutsideEmployment naming %s", err, wk.Monday())
	}
	w.unchanged(0, 0, "the refused writes")
	if _, err := w.writeFor(hired, w.ownerActor(), w.unitA(), []workweek.Date{wk.Monday().AddDays(1)}, slice(t, "09:00", "17:00")); err != nil {
		t.Errorf("the CONTROL (the hire date itself): %v", err)
	}
}

// TestReplaceDaysDB_TheLog: a successful write leaves one parent entry (replace_days, the unit's, the actor's) and a
// child for every row it removed or wrote -- two dates, two slices over one old row a date: 2 removed, 4 created; a
// refused write leaves no entry at all.
func TestReplaceDaysDB_TheLog(t *testing.T) {
	w := newPlanWorld(t)
	wk := w.planWeek(2)
	days := []workweek.Date{wk.Monday(), wk.Monday().AddDays(1)}
	w.mustWrite(w.unitA(), days, slice(t, "08:00", "16:00"))
	got := w.mustWrite(w.unitA(), days, slice(t, "06:00", "10:00"), slice(t, "18:00", "22:00"))
	if c, r := w.children(got.Entry); c != 4 || r != 2 || len(got.Created) != 4 || len(got.Removed) != 2 {
		t.Errorf("the entry's children: %d created, %d removed (returned %d, %d); want 4 and 2", c, r, len(got.Created), len(got.Removed))
	}
	var kind string
	var loc uuid.UUID
	var dep *uuid.UUID
	var by uuid.UUID
	if err := w.data.WithTenant(context.Background(), w.tenant, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT kind, location_id, department_id, created_by FROM shift_log WHERE tenant_id = $1 AND id = $2`,
			w.tenant, got.Entry).Scan(&kind, &loc, &dep, &by)
	}); err != nil {
		t.Fatal(err)
	}
	if kind != "replace_days" || loc != w.venueA || dep != nil || by != w.owner {
		t.Errorf("the parent entry: %s at (%s, %v) by %s", kind, loc, dep, by)
	}
	rows, entries := w.counts()
	_, err := w.write(w.ownerActor(), w.unitA(), days, slice(t, "10:00", "12:00"), slice(t, "11:00", "13:00"))
	wantErr(t, err, ErrSelfOverlap, "the refused write")
	w.unchanged(rows, entries, "a refused write")
}

// TestReplaceDaysDB_TwoUnitsAtOnce (-race): N writes of the same person, the same day, from N units, each clashing
// with every other -- exactly one is written; the rest are ErrClash. Without the person's shift-plan lock every one
// of them could read the day empty and pass (a read-then-write).
func TestReplaceDaysDB_TwoUnitsAtOnce(t *testing.T) {
	const n = 8
	w := newPlanWorld(t)
	units := make([]Unit, n)
	for i := range units {
		dep := uuid.New()
		w.exec(`INSERT INTO departments (id, tenant_id, location_id, name) VALUES ($1, $2, $3, $4)`, dep, w.tenant, w.venueA, fmt.Sprintf("Unit %d", i))
		units[i] = Unit{LocationID: w.venueA, DepartmentID: &dep}
	}
	day := []workweek.Date{w.planWeek(2).Monday()}
	tenToFive := slice(t, "10:00", "17:00") // built here: a goroutine must not call t.Fatal
	start := make(chan struct{})
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range units {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, errs[i] = w.write(w.ownerActor(), units[i], day, tenToFive)
		}()
	}
	close(start)
	wg.Wait()
	var ok, clash int
	for i, err := range errs {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, ErrClash):
			clash++
		default:
			t.Errorf("write %d: %v", i, err)
		}
	}
	if ok != 1 || clash != n-1 {
		t.Errorf("%d written and %d clashes, want exactly 1 and %d", ok, clash, n-1)
	}
	if rows, _ := w.counts(); rows != 1 {
		t.Errorf("%d plan rows, want 1", rows)
	}
}

// TestReplaceDaysDB_ATapDoesNotWaitForThePlan: while a plan write holds the person's shift-plan lock (inside its
// transaction, every check done), a tap's lock of the same person (LockEmployeeForTap, the tap path's own key) is
// taken and committed within a bound -- the two namespaces are apart (the card: a plan write never holds a tap).
func TestReplaceDaysDB_ATapDoesNotWaitForThePlan(t *testing.T) {
	w := newPlanWorld(t)
	var tapErr error
	tapped := false
	w.svc.beforeWrite = func(context.Context) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		tapErr = w.data.WithTenant(ctx, w.tenant, func(ctx context.Context, tx pgx.Tx) error {
			return store.New(tx).LockEmployeeForTap(ctx, store.LockEmployeeForTapParams{TenantID: w.tenant, EmployeeID: w.employee})
		})
		tapped = true
	}
	if _, err := w.write(w.ownerActor(), w.unitA(), []workweek.Date{w.planWeek(2).Monday()}, slice(t, "09:00", "17:00")); err != nil {
		t.Fatalf("the plan write: %v", err)
	}
	if !tapped || tapErr != nil {
		t.Errorf("the tap's lock while the plan write held its own: reached=%v, %v; want taken and committed", tapped, tapErr)
	}
}

// TestReplaceDaysDB_ACoverPersonIsNotRead (M17-14 round 2, the security read's YÜKSEK finding; ADR 0052 Ç1): a branch
// manager of A plans at A for people homed at B (a cover shift). Whether the person is archived, outside their
// employment window or does not exist, the answer is the SAME -- ErrUnknownPerson, the same text, no date -- so a
// refused write cannot be used to read another branch's person. The refusals that need no knowledge of the person come
// first: a locked week (the Go gate) and the write's own overlapping slices answer before the person is looked at --
// for a person who does not exist too. CONTROL: a person the actor may read (homed at A) is told the date; the same
// out-of-window person is told the date by head office.
func TestReplaceDaysDB_ACoverPersonIsNotRead(t *testing.T) {
	w := newPlanWorld(t)
	wk := w.planWeek(2)
	mon := []workweek.Date{wk.Monday()}
	branch, head := uuid.New(), uuid.New()
	w.admin(branch, "manager", "locations", w.venueA)
	w.admin(head, "manager", "all")
	asBranch := testActor{tenant: w.tenant, admin: branch}
	archived, notYet, mine := uuid.New(), uuid.New(), uuid.New()
	w.person(archived, w.venueB, "deactivated", "", "")
	w.person(notYet, w.venueB, "active", wk.Monday().AddDays(1).String(), "")
	w.person(mine, w.venueA, "active", wk.Monday().AddDays(1).String(), "")

	var answers []string
	for name, who := range map[string]uuid.UUID{"archived": archived, "not yet hired": notYet, "nobody": uuid.New()} {
		_, err := w.writeFor(who, asBranch, w.unitA(), mon, slice(t, "09:00", "17:00"))
		var outside *EmploymentError
		if !errors.Is(err, ErrUnknownPerson) || errors.As(err, &outside) {
			t.Errorf("another branch's %s person: %v, want the one dateless ErrUnknownPerson", name, err)
			continue
		}
		answers = append(answers, err.Error())
	}
	for _, a := range answers {
		if a != answers[0] {
			t.Errorf("the answers differ: %q", answers)
			break
		}
	}
	w.unchanged(0, 0, "the refused cover writes")

	// The refusals that know nothing of the person come first.
	nowLocked := wk.LockInstant(w.zone)
	w.svc.now = func() time.Time { return nowLocked }
	for _, who := range []uuid.UUID{archived, uuid.New()} {
		_, err := w.writeFor(who, asBranch, w.unitA(), mon, slice(t, "09:00", "17:00"))
		wantErr(t, err, ErrWeekLocked, "a locked week before the person")
	}
	w.svc.now = time.Now
	for _, who := range []uuid.UUID{notYet, uuid.New()} {
		_, err := w.writeFor(who, asBranch, w.unitA(), mon, slice(t, "09:00", "12:00"), slice(t, "11:00", "14:00"))
		wantErr(t, err, ErrSelfOverlap, "overlapping slices before the person")
	}
	w.unchanged(0, 0, "the refused writes")

	// CONTROL: the person's own branch, and head office, are told the date.
	for name, c := range map[string]struct {
		actor testActor
		who   uuid.UUID
	}{"the branch's own person": {asBranch, mine}, "head office": {testActor{tenant: w.tenant, admin: head}, notYet}} {
		_, err := w.writeFor(c.who, c.actor, w.unitA(), mon, slice(t, "09:00", "17:00"))
		var outside *EmploymentError
		if !errors.As(err, &outside) || outside.Date != wk.Monday() {
			t.Errorf("%s: %v, want ErrOutsideEmployment naming %s", name, err, wk.Monday())
		}
	}
}

// TestReplaceDaysDB_AMismatchedRowStillClashes (M17-14 round 2): a live row whose pair disagrees -- venue A with B's
// department, which an owner session can write (00142's named cost (b)) -- is another unit's row to a write at B's
// department: it is kept, and an overlapping slice clashes with it (409 naming it), although its department is the
// target's (Unit.Key()). Without otherKey the write would book the person twice. CONTROL: a slice beside it is written
// and the mismatched row stays live.
func TestReplaceDaysDB_AMismatchedRowStillClashes(t *testing.T) {
	w := newPlanWorld(t)
	wk := w.planWeek(2)
	mon := wk.Monday()
	entry, row := uuid.New(), uuid.New()
	if err := w.ownerTx(false, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO shift_log (id, tenant_id, kind, location_id, department_id, created_by) VALUES ($1, $2, 'replace_days', $3, $4, $5)`,
			entry, w.tenant, w.venueA, w.depB, w.owner); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO planned_shifts (id, tenant_id, employee_id, location_id, department_id, work_date, start_time, end_time, created_by)
		                           VALUES ($1, $2, $3, $4, $5, $6, '12:00', '18:00', $7)`,
			row, w.tenant, w.employee, w.venueA, w.depB, pgDay(mon), w.owner); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO shift_log (tenant_id, parent_id, kind, location_id, department_id, shift_id, created_by) VALUES ($1, $2, 'created', $3, $4, $5, $6)`,
			w.tenant, entry, w.venueA, w.depB, row, w.owner)
		return err
	}); err != nil {
		t.Fatalf("PREMISE: the owner's mismatched row: %v", err)
	}
	target := Unit{LocationID: w.venueB, DepartmentID: &w.depB}
	rows, entries := w.counts()
	_, err := w.write(w.ownerActor(), target, []workweek.Date{mon}, slice(t, "10:00", "14:00"))
	var clash *ClashError
	if !errors.As(err, &clash) || clash.Venue != "Venue A" || clash.Department != "Kitchen B" || clash.Shift.Start.String() != "12:00" {
		t.Fatalf("a write at B's department over the mismatched row: %v, want ErrClash naming Venue A · Kitchen B 12:00", err)
	}
	w.unchanged(rows, entries, "the refused write")
	if _, err := w.write(w.ownerActor(), target, []workweek.Date{mon}, slice(t, "06:00", "10:00")); err != nil {
		t.Fatalf("CONTROL (a slice beside it): %v", err)
	}
	live := w.live(Unit{LocationID: w.venueA, DepartmentID: &w.depB}, wk)
	if len(live) != 1 || live[0].ID != row {
		t.Errorf("the mismatched row after the writes: %+v, want it live", live)
	}
}
