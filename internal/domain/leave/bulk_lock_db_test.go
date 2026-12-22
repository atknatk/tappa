package leave

// bulk_lock_db_test.go -- M17-15 round 2 (M17-23's hand-over, item 11): the bulk write's lock order and its company
// against real Postgres, with the real leave half. A copy takes every person's 'shift-plan:' key, then every person's
// 'leave:' key, each in person uuid byte order; a replace of days is the one-person case; a leave decision takes only
// 'leave:' keys in the same order. No two of them can wait on each other in a cycle.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/domain/shifts"
	"github.com/atknatk/tappa/internal/domain/workweek"
)

// twoPeople adds a second full-time person homed at A beside the employee, both with Monday's 09:00-17:00 in the
// source week (week 0), and returns them in uuid byte order.
func (w *leaveWorld) twoPeople(p *shifts.Service) (small, large uuid.UUID) {
	w.t.Helper()
	other := uuid.New()
	w.person(other, &w.venueA, "active", "full_time", nil)
	w.unit(other, w.venueA, w.base.AddDays(-7*60))
	for _, id := range []uuid.UUID{w.employee, other} {
		w.mustPress(p, w.owner, id, w.venueA, "", one(w.day(0)), nineToFive)
	}
	small, large = w.employee, other
	if bytes.Compare(large[:], small[:]) < 0 {
		small, large = large, small
	}
	return small, large
}

func (w *leaveWorld) copyCmd(mode shifts.Mode) shifts.CopyWeek {
	return shifts.CopyWeek{Unit: shifts.Unit{LocationID: w.venueA}, Source: w.week(0), Target: w.week(1), Mode: mode}
}

// lockKey is the advisory key text of a namespace and a person (00142's and 00144's person locks).
func (w *leaveWorld) lockKey(namespace string, person uuid.UUID) string {
	return namespace + w.tenant.String() + ":" + person.String()
}

// noDeadlock fails on 40P01: the one answer a lock-order cycle gives.
func noDeadlock(t *testing.T, what string, err error) {
	t.Helper()
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "40P01" {
		t.Fatalf("%s: a deadlock (40P01): %v", what, err)
	}
	if err != nil {
		t.Fatalf("%s: %v", what, err)
	}
}

// ciSummary appends one line to the CI job's summary when the runner offers one (GITHUB_STEP_SUMMARY): a passing
// package prints nothing in CI, so the size measurement would otherwise be lost (M17-19; shifts has the twin).
func ciSummary(t *testing.T, line string) {
	t.Helper()
	path := os.Getenv("GITHUB_STEP_SUMMARY")
	if path == "" {
		return
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Logf("the CI summary: %v", err)
		return
	}
	defer func() {
		if err := f.Close(); err != nil {
			t.Logf("close the CI summary: %v", err)
		}
	}()
	if _, err := fmt.Fprintln(f, line); err != nil {
		t.Logf("write the CI summary: %v", err)
	}
}

// pgAdvisoryKey is pg_locks' advisory key of one bigint lock (objsubid 1: classid the high half, objid the low).
const pgAdvisoryKey = `((l.classid::bigint << 32) | l.objid::bigint)`

// TestBulkDB_TheCopyTakesEveryShiftPlanKeyBeforeAnyLeaveKey (deterministic): another transaction holds the LARGER
// uuid's 'shift-plan:' key. The copy waits on it -- and while it waits, pg_locks shows it holding the smaller uuid's
// 'shift-plan:' key and NO 'leave:' key of either person. Released, the copy finishes and writes both people.
func TestBulkDB_TheCopyTakesEveryShiftPlanKeyBeforeAnyLeaveKey(t *testing.T) {
	w := newLeaveWorld(t)
	p := w.bulkPlan()
	small, large := w.twoPeople(p)
	ctx := context.Background()

	hold, err := w.ownerDB.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := hold.Rollback(ctx); err != nil && !errors.Is(err, pgx.ErrTxClosed) {
			t.Logf("roll back the holder: %v", err)
		}
	}()
	if _, err := hold.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, w.lockKey("shift-plan:", large)); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := p.CopyWeek(ctx, w.as(w.owner), w.copyCmd(shifts.ModeOverwrite))
		done <- err
	}()

	var pid int32
	for deadline := time.Now().Add(20 * time.Second); ; {
		err := hold.QueryRow(ctx, `SELECT l.pid FROM pg_locks l WHERE l.locktype = 'advisory' AND NOT l.granted AND l.objsubid = 1
		                             AND `+pgAdvisoryKey+` = hashtextextended($1, 0)`, w.lockKey("shift-plan:", large)).Scan(&pid)
		if err == nil {
			break
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			t.Fatal(err)
		}
		select {
		case err := <-done:
			t.Fatalf("the copy finished without waiting on the larger person's key: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("the copy never waited on the larger person's 'shift-plan:' key")
		}
		time.Sleep(20 * time.Millisecond)
	}
	var smallPlan, anyLeave int
	if err := hold.QueryRow(ctx, `SELECT count(*) FILTER (WHERE k = hashtextextended($2, 0)),
	                                     count(*) FILTER (WHERE k IN (hashtextextended($3, 0), hashtextextended($4, 0)))
	                              FROM (SELECT `+pgAdvisoryKey+` AS k FROM pg_locks l
	                                    WHERE l.locktype = 'advisory' AND l.granted AND l.objsubid = 1 AND l.pid = $1) AS held`,
		pid, w.lockKey("shift-plan:", small), w.lockKey("leave:", small), w.lockKey("leave:", large)).Scan(&smallPlan, &anyLeave); err != nil {
		t.Fatal(err)
	}
	if smallPlan != 1 || anyLeave != 0 {
		t.Errorf("the waiting copy holds the smaller 'shift-plan:' key %d time(s) and %d 'leave:' key(s), want 1 and 0", smallPlan, anyLeave)
	}
	if err := hold.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		noDeadlock(t, "the copy after the release", err)
	case <-time.After(30 * time.Second):
		t.Fatal("the copy did not finish after the release")
	}
	rows, err := p.UnitWeek(ctx, w.tenant, shifts.Unit{LocationID: w.venueA}, w.week(1))
	if err != nil || len(rows) != 2 {
		t.Errorf("the target week after the copy: %+v, %v; want both people's Monday", rows, err)
	}
}

// TestBulkDB_ACopyAndAReplaceOfDaysTogether: a copy (overwrite) and a replace of the larger person's target Monday
// run at once, eight rounds. Both finish, never 40P01, and each person's target Monday holds ONE writer's content --
// the copy's 09:00-17:00 or the replace's 14:00-18:00, never both, never neither.
func TestBulkDB_ACopyAndAReplaceOfDaysTogether(t *testing.T) {
	w := newLeaveWorld(t)
	p := w.bulkPlan()
	small, large := w.twoPeople(p)
	ctx := context.Background()
	for round := range 8 {
		var wg sync.WaitGroup
		start := make(chan struct{})
		var copyErr, replaceErr error
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			_, copyErr = p.CopyWeek(ctx, w.as(w.owner), w.copyCmd(shifts.ModeOverwrite))
		}()
		go func() {
			defer wg.Done()
			<-start
			_, replaceErr = w.press(p, w.head, large, w.venueA, "", one(w.day(7)), twoToSix)
		}()
		close(start)
		wg.Wait()
		noDeadlock(t, fmt.Sprintf("round %d: the copy", round), copyErr)
		noDeadlock(t, fmt.Sprintf("round %d: the replace", round), replaceErr)

		rows, err := p.UnitWeek(ctx, w.tenant, shifts.Unit{LocationID: w.venueA}, w.week(1))
		if err != nil {
			t.Fatal(err)
		}
		got := map[uuid.UUID][]string{}
		for _, r := range rows {
			got[r.EmployeeID] = append(got[r.EmployeeID], r.Start.String()+"-"+r.End.String())
		}
		if s := got[small]; len(s) != 1 || s[0] != "09:00-17:00" {
			t.Errorf("round %d: the smaller person's Monday %v, want the copy's slice", round, s)
		}
		if l := got[large]; len(l) != 1 || (l[0] != "09:00-17:00" && l[0] != "14:00-18:00") {
			t.Errorf("round %d: the larger person's Monday %v, want one writer's slice", round, l)
		}
	}
}

// TestBulkDB_ACopyAndALeaveDecisionTogether: a copy (both people's keys) and a decision over both people's pending
// records, named in REVERSED person uuid order, run at once, eight rounds. Both finish, never 40P01; the copy wrote its
// week and the decision approved both records -- no half state.
func TestBulkDB_ACopyAndALeaveDecisionTogether(t *testing.T) {
	w := newLeaveWorld(t)
	p := w.bulkPlan()
	small, large := w.twoPeople(p)
	ctx := context.Background()
	for round := range 8 {
		day := w.day(21 + round)
		recLarge := w.record(rec{person: large, code: "sick", from: day, to: day, born: "pending"})
		recSmall := w.record(rec{person: small, code: "sick", from: day, to: day, born: "pending"})
		var wg sync.WaitGroup
		start := make(chan struct{})
		var copyErr, decideErr error
		var decided Decided
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			_, copyErr = p.CopyWeek(ctx, w.as(w.owner), w.copyCmd(shifts.ModeOverwrite))
		}()
		go func() {
			defer wg.Done()
			<-start
			decided, decideErr = w.svc.Decide(ctx, w.as(w.head), DecideCmd{IDs: []uuid.UUID{recLarge, recSmall}, Approve: true})
		}()
		close(start)
		wg.Wait()
		noDeadlock(t, fmt.Sprintf("round %d: the copy", round), copyErr)
		noDeadlock(t, fmt.Sprintf("round %d: the decision", round), decideErr)
		if len(decided.Succeeded) != 2 || len(decided.Failed) != 0 {
			t.Errorf("round %d: the decision %+v, want both approved", round, decided)
		}
		for _, id := range []uuid.UUID{recLarge, recSmall} {
			if s := w.state(id); s != stateApproved {
				t.Errorf("round %d: a decided record is %q, want approved", round, s)
			}
		}
		if rows, err := p.UnitWeek(ctx, w.tenant, shifts.Unit{LocationID: w.venueA}, w.week(1)); err != nil || len(rows) != 2 {
			t.Errorf("round %d: the target week %+v, %v; want both people's Monday", round, rows, err)
		}
	}
}

// TestBulkDB_TheWeeklyCapSeesTheTransactionsEarlierGroups (the third eye's example): the target week holds two planned
// Weekly Offs (Tuesday, Wednesday -- the cap of two). The source week has Tuesday's slices and Weekly Off on Wednesday
// and Saturday. Overwrite writes Tuesday's slices FIRST (ending Tuesday's label), so the Weekly Off group after it fits
// the cap -- Wednesday's label stays, Saturday's is new -- only if the cap counts what this transaction has ended.
func TestBulkDB_TheWeeklyCapSeesTheTransactionsEarlierGroups(t *testing.T) {
	w := newLeaveWorld(t)
	p := w.bulkPlan()
	w.mustPress(p, w.owner, w.employee, w.venueA, "", one(w.day(1)), nineToFive)
	w.mustPress(p, w.owner, w.employee, w.venueA, "weekly_off", []workweek.Date{w.day(2), w.day(5)})
	w.mustPress(p, w.owner, w.employee, w.venueA, "weekly_off", []workweek.Date{w.day(8), w.day(9)})

	got, err := p.CopyWeek(context.Background(), w.as(w.owner), w.copyCmd(shifts.ModeOverwrite))
	if err != nil {
		t.Fatalf("the copy: %v (a cap that does not see the ended Tuesday counts three Weekly Offs)", err)
	}
	if got.Updated != 2 || got.Created != 1 {
		t.Errorf("the copy %+v, want Tuesday and Wednesday updated, Saturday created", got)
	}
	l := w.labelsFrom(w.employee, w.day(7))
	if len(l) != 2 || l[9].code != "weekly_off" || l[12].code != "weekly_off" {
		t.Errorf("the target's labels %+v, want Weekly Off on Wednesday and Saturday alone", l)
	}
}

// TestBulkDB_TheSourcesPeopleAreTheSourceMondaysHomes (the dated membership): a person with only a label in the
// source week is on it through their home unit ON THE SOURCE'S MONDAY. "Leaver" is homed at A in the source week and
// at B from the target's Monday: their label at A is copied. "Joiner" is homed at B in the source week and at A from
// the target's Monday: their label at A (laid down while a visitor) is not -- they were not on A's source week. A
// membership read on the target's Monday turns both the other way.
func TestBulkDB_TheSourcesPeopleAreTheSourceMondaysHomes(t *testing.T) {
	w := newLeaveWorld(t)
	p := w.bulkPlan()
	leaver, joiner := uuid.New(), uuid.New()
	w.person(leaver, &w.venueA, "active", "full_time", nil)
	w.unit(leaver, w.venueA, w.base.AddDays(-7*60))
	w.unit(leaver, w.venueB, w.day(7))
	w.person(joiner, &w.venueB, "active", "full_time", nil)
	w.unit(joiner, w.venueB, w.base.AddDays(-7*60))
	w.unit(joiner, w.venueA, w.day(7))
	w.mustPress(p, w.owner, leaver, w.venueA, "weekly_off", one(w.day(2)))
	w.mustPress(p, w.owner, joiner, w.venueA, "weekly_off", one(w.day(3)))

	got, err := p.CopyWeek(context.Background(), w.as(w.owner), w.copyCmd(shifts.ModeCheck))
	if err != nil {
		t.Fatalf("the copy: %v", err)
	}
	if got.Created != 1 {
		t.Errorf("the copy %+v, want the leaver's one label", got)
	}
	if l := w.labelsFrom(leaver, w.day(7)); len(l) != 1 || l[9].code != "weekly_off" {
		t.Errorf("the leaver's target labels %+v, want Wednesday's Weekly Off (homed at A on the source's Monday)", l)
	}
	if l := w.labelsFrom(joiner, w.day(7)); len(l) != 0 {
		t.Errorf("the joiner's target labels %+v, want none (homed at B on the source's Monday)", l)
	}
}

// TestBulkDB_ThreeHundredPeopleWithTheLeaveHalf (the card's size, with the label half wired: FullView, UnitLabels,
// LockPerson, PlanDays): one copy of a 300-person unit's week -- four days of 09:00-17:00 and a Weekly Off each -- is one
// transaction holding 600 advisory keys (2N: 'shift-plan:' and 'leave:' per person; the card names the bound against
// max_locks_per_transaction). It must finish inside the bound under -race on the CI runner.
func TestBulkDB_ThreeHundredPeopleWithTheLeaveHalf(t *testing.T) {
	if testing.Short() {
		t.Skip("the size measurement is not a short test")
	}
	w := newLeaveWorld(t)
	p := w.bulkPlan()
	people := make([]uuid.UUID, 300)
	for i := range people {
		people[i] = uuid.New()
		w.person(people[i], &w.venueA, "active", "full_time", nil)
		w.unit(people[i], w.venueA, w.base.AddDays(-7*60))
	}
	for _, id := range people {
		w.mustPress(p, w.owner, id, w.venueA, "", []workweek.Date{w.day(0), w.day(1), w.day(2), w.day(3)}, nineToFive)
		w.mustPress(p, w.owner, id, w.venueA, "weekly_off", one(w.day(5)))
	}
	start := time.Now()
	got, err := p.CopyWeek(context.Background(), w.as(w.owner), w.copyCmd(shifts.ModeCheck))
	took := time.Since(start)
	if err != nil {
		t.Fatalf("the copy: %v", err)
	}
	t.Logf("M17-15 size: one copy of 300 people x 5 days with the leave half took %s", took)
	ciSummary(t, fmt.Sprintf("M17-15 size (leave half wired): one copy of 300 people x 5 days, 600 advisory keys, took %s", took.Round(time.Millisecond)))
	// 301: the world's own employee has no row and no label in the source week, so 300 people x 5 days.
	if got.Created != 1500 || got.LabelsWithheld {
		t.Errorf("the copy %+v, want 1500 days created, nothing withheld", got)
	}
	if bound := 120 * time.Second; took > bound {
		t.Errorf("one copy of 300 people with the leave half took %s, over %s", took, bound)
	}
}
