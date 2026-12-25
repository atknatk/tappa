package db

// shifts00177_test.go -- 00177 (M17-44, Kabul 14): the shift plan's period index on planned_shifts goes back with its
// Down and comes again with its Up, and its build gives up behind an open plan write instead of queueing the panel's
// replace-days behind its SHARE lock. Its plan pin is internal/handler/api's (TestShiftsAPI_TheRangeIsAnIndexCondition).

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const planDayIndexFile = "00177_index_the_plan_by_day.sql"

// TestShifts00177_ThePeriodIndexGoesBack: the index is (tenant_id, work_date, start_time, id) on planned_shifts;
// 00177's Down removes it and its Up builds it again (00056's test's shape -- the Down takes planned_shifts' ACCESS
// EXCLUSIVE lock, so it is walked here alone, never in opAtVersion's walks). Behind other tests' plan writes the Down's
// own lock_timeout can fire: it is retried, each attempt in a savepoint of its own.
func TestShifts00177_ThePeriodIndexGoesBack(t *testing.T) {
	ctx, tx := opTx(t)
	def := `SELECT coalesce((SELECT indexdef FROM pg_indexes WHERE schemaname = 'public' AND indexname = 'planned_shifts_tenant_date_idx'), '')`
	var got string
	if err := tx.QueryRow(ctx, def).Scan(&got); err != nil || !strings.Contains(got, "ON public.planned_shifts USING btree (tenant_id, work_date, start_time, id)") {
		t.Fatalf("the period index is %q (%v)", got, err)
	}
	up, down := opMigrationSections(t, planDayIndexFile)
	run := func(section, what string) {
		for attempt := 1; ; attempt++ {
			sp, err := tx.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = sp.Conn().PgConn().Exec(ctx, section).ReadAll(); err == nil {
				if err := sp.Commit(ctx); err != nil { // RELEASE: the section's effect stays in the test's transaction
					t.Fatal(err)
				}
				return
			}
			if rerr := sp.Rollback(ctx); rerr != nil {
				t.Fatal(rerr)
			}
			if code, _ := opCode(err); code != "55P03" || attempt == 30 {
				t.Fatalf("%s: %v", what, err)
			}
			time.Sleep(200 * time.Millisecond)
		}
	}
	run(down, "00177 Down")
	if err := tx.QueryRow(ctx, def).Scan(&got); err != nil || got != "" {
		t.Fatalf("after the Down the index is %q (%v)", got, err)
	}
	run(up, "00177 Up again")
	if err := tx.QueryRow(ctx, def).Scan(&got); err != nil || !strings.Contains(got, "(tenant_id, work_date, start_time, id)") {
		t.Fatalf("after the Up the index is %q (%v)", got, err)
	}
}

// TestShifts00177_GivesUpAfterASecondBehindAnOpenWrite (00054's rule, deploy/README.md): 00177's first statement is SET
// LOCAL lock_timeout = '1s', so behind an open plan write the index build gives up with 55P03 after about a second
// instead of queueing every later replace-day behind its SHARE lock. Measured with 00177's own Up (the index renamed, so
// the existing one does not answer first) while another owner connection holds planned_shifts' ROW EXCLUSIVE lock -- the
// lock a replace-day's INSERT takes -- open. The owner holds it, not tappa_app: LOCK TABLE asks for a table-level
// privilege, and tappa_app's INSERT on planned_shifts is column-level (00142), so its LOCK would be a 42501.
//
// MUTANT (by reading, 00056's measured twin): the SET LOCAL removed -> the build waits for the holder (released after
// 4 s), red.
func TestShifts00177_GivesUpAfterASecondBehindAnOpenWrite(t *testing.T) {
	holderConn, err := pgx.Connect(context.Background(), opOwnerDSN(t))
	if err != nil {
		t.Fatalf("connect the holder as the owner: %v", err)
	}
	t.Cleanup(func() {
		if err := holderConn.Close(context.Background()); err != nil {
			t.Errorf("close the holder: %v", err)
		}
	})
	ctx, tx := opTx(t)
	up, _ := opMigrationSections(t, planDayIndexFile)
	first, build := strings.Index(up, "SET LOCAL lock_timeout = '1s';"), strings.Index(up, "CREATE INDEX planned_shifts_tenant_date_idx")
	if first < 0 || build < 0 || first > build {
		t.Fatal("PREMISE: 00177's Up does not open with SET LOCAL lock_timeout = '1s', or has no CREATE INDEX")
	}
	stmt := strings.Replace(up, "planned_shifts_tenant_date_idx", "planned_shifts_tenant_date_probe", 1)

	held, release := make(chan struct{}), make(chan struct{})
	holder := make(chan error, 1)
	go func() {
		holder <- func() error {
			bg := context.Background()
			htx, err := holderConn.Begin(bg)
			if err != nil {
				return err
			}
			defer func() { _ = htx.Rollback(bg) }() // the lock is held only until here, and nothing was written
			if _, err := htx.Exec(bg, `LOCK TABLE public.planned_shifts IN ROW EXCLUSIVE MODE`); err != nil {
				return err
			}
			close(held)
			<-release
			return errors.New("rolled back on purpose")
		}()
	}()
	select {
	case <-held:
	case err := <-holder:
		t.Fatalf("PREMISE: the holder could not take planned_shifts' ROW EXCLUSIVE lock: %v", err)
	}
	timer := time.AfterFunc(4*time.Second, func() { close(release) })
	defer func() {
		if timer.Stop() {
			close(release)
		}
		if err := <-holder; err == nil || err.Error() != "rolled back on purpose" {
			t.Errorf("the holder: %v", err)
		}
	}()
	sp, err := tx.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_, err = sp.Exec(ctx, stmt)
	took := time.Since(start)
	if rerr := sp.Rollback(ctx); rerr != nil {
		t.Errorf("roll the probe back: %v", rerr)
	}
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != "55P03" || took > 3*time.Second {
		t.Fatalf("00177's index build behind an open plan write: %v after %v, want 55P03 within about a second", err, took)
	}
}
