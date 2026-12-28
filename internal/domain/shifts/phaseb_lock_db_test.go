package shifts

// phaseb_lock_db_test.go -- M17-19 (Faz B kapanışı), "Plan kilidi uçtan uca": no write path reaches a locked week, and
// the two refusals are measured APART. The Go gate is measured with the service's clock at the target's lock instant
// (the database's belts read their own clock, which says the week is open). The database belt is measured alone with
// the service's clock in 2020 (the Go gate says open) and a 2020 target (00142's INSERT belt says locked). The replace
// of days has both in TestReplaceDaysDB_TheLock; the copy's Go gate is TestCopyWeekDB_TheLocks. The label arm's are in
// internal/domain/leave (the Go gate, TestPlanDB_TheOrder) and internal/db/leave_test.go (00144's belt on a
// shift_plan record), its TS001 mapping in command_test.go.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/atknatk/tappa/internal/domain/workweek"
)

// ciSummary appends one line to the CI job's summary when the runner offers one (GITHUB_STEP_SUMMARY). A passing
// package prints nothing in CI (`go test ./...` without -v shows only its "ok" line), so a measured figure would
// otherwise be lost: M17-19 reads the copy's size measurement there (M17-15 item 12).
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

// inTwentyTwenty is a service clock the Go gate reads as long before the week of 2020-06-15.
func inTwentyTwenty(t *testing.T) func() time.Time {
	i := mustInstant(t, "2020-06-01T00:00:00Z")
	return func() time.Time { return i }
}

// wantBelt is the database belt's refusal: ErrWeekLocked naming the week of 2020-06-15.
func wantBelt(t *testing.T, err error, what string) {
	t.Helper()
	var locked *WeekLockedError
	if !errors.As(err, &locked) || !errors.Is(err, ErrWeekLocked) || locked.Week.String() != "2020-06-15" {
		t.Fatalf("%s: %v, want ErrWeekLocked naming the week of 2020-06-15 (the database belt)", what, err)
	}
}

func TestPhaseBDB_TheCopyMeetsTheDatabaseBeltAlone(t *testing.T) {
	w := newPlanWorld(t)
	src := w.planWeek(2)
	w.mustWrite(w.unitA(), []workweek.Date{src.Monday()}, slice(t, "09:00", "17:00"))
	rows, entries := w.counts()

	w.svc.now = inTwentyTwenty(t)
	_, err := w.copyWeek(w.ownerActor(), w.unitA(), src, workweek.WeekOf(mustDate(t, "2020-06-17")), ModeCheck)
	wantBelt(t, err, "a copy into a week the Go gate thinks open")
	w.unchanged(rows, entries, "the belt's refused copy")

	// CONTROL: the same copy into an open week with the real clock is written.
	w.svc.now = time.Now
	if _, err := w.copyWeek(w.ownerActor(), w.unitA(), src, w.planWeek(3), ModeCheck); err != nil {
		t.Errorf("CONTROL: the copy into an open week: %v", err)
	}
}

func TestPhaseBDB_TheTemplateMeetsBothRefusals(t *testing.T) {
	w := newPlanWorld(t)
	w.withTrail()
	src := w.planWeek(2)
	w.mustWrite(w.unitA(), []workweek.Date{src.Monday(), src.Monday().AddDays(2)}, slice(t, "09:00", "17:00"))
	saved, err := w.svc.SaveTemplate(context.Background(), w.ownerActor(), SaveTemplate{Unit: w.unitA(), Source: src, Name: "Lock"})
	if err != nil {
		t.Fatalf("PREMISE: the save: %v", err)
	}
	rows, entries := w.counts()
	apply := func(target workweek.Week) error {
		_, err := w.svc.ApplyTemplate(context.Background(), w.ownerActor(), ApplyTemplate{TemplateID: saved.ID, Target: target})
		return err
	}

	t.Run("the Go gate", func(t *testing.T) {
		target := w.planWeek(3)
		w.svc.now = func() time.Time { return target.LockInstant(w.zone) }
		err := apply(target)
		var locked *WeekLockedError
		if !errors.As(err, &locked) || locked.Week.Monday() != target.Monday() {
			t.Fatalf("an application at the target's lock instant: %v, want ErrWeekLocked naming %s", err, target.Monday())
		}
		w.unchanged(rows, entries, "the Go gate's refused application")
	})
	t.Run("the database belt alone", func(t *testing.T) {
		w.svc.now = inTwentyTwenty(t)
		wantBelt(t, apply(workweek.WeekOf(mustDate(t, "2020-06-17"))), "an application to a week the Go gate thinks open")
		w.unchanged(rows, entries, "the belt's refused application")
	})
	// CONTROL: the same template onto an open week with the real clock is written.
	w.svc.now = time.Now
	if err := apply(w.planWeek(3)); err != nil {
		t.Errorf("CONTROL: the application to an open week: %v", err)
	}
}
