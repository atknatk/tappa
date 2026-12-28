package grid_test

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/ledger"
	"github.com/atknatk/tappa/internal/domain/parity"
	"github.com/atknatk/tappa/internal/domain/workweek"
)

// TestOvertimeWeeks_AnUnbucketedPunchMarksOnlyTheWeeksItCouldFallIn pins what the overtime reader's per-week call
// relies on (grid/overtime.go: ledger.ParityDays over each week's Range, then the week's Unbucketed): an unresolved punch
// is counted only in a range holding its calendar day or a neighbour of it (parity's mayFallIn -- the business day is one
// of the three), so one bad cutoff does not mark every week of the month incomplete. Pure: the database cannot produce
// an unresolved cutoff for a fetched punch (every cutoff column is CHECKed below 24:00 and ParityCutoffs reads From-2 ..
// Through+4, the days BusinessDayAt asks), so the cutoffs here are a function with one day that does not answer.
//   - mid-week: the first week's Wednesday does not resolve; a Wednesday 10:00 punch is unbucketed in that week only.
//   - the edge: the second week's Monday does not resolve; a Sunday 10:00 punch of the first week asks it (the next
//     day's start) and is unbucketed in both weeks -- its business day could be either side -- and in no third week.
//
// CONTROL: with every day resolved the same punches bucket, and no week is marked.
func TestOvertimeWeeks_AnUnbucketedPunchMarksOnlyTheWeeksItCouldFallIn(t *testing.T) {
	zone, err := time.LoadLocation("Europe/Malta")
	if err != nil {
		t.Fatal(err)
	}
	first := workweek.WeekOf(workweek.Date{Year: 2026, Month: time.November, Day: 2})
	weeks := []workweek.Week{first, workweek.WeekOf(first.Monday().AddDays(7)), workweek.WeekOf(first.Monday().AddDays(14))}
	person := uuid.New()
	at := func(d workweek.Date, hh int) ledger.ParityPunch {
		return ledger.ParityPunch{ID: uuid.New(), EmployeeID: person, LocationID: uuid.New(), Direction: "in", Class: parity.Counted,
			At: time.Date(d.Year, d.Month, d.Day, hh, 0, 0, 0, zone)}
	}
	without := func(bad workweek.Date) workweek.CutoffOf {
		return func(d workweek.Date) (time.Duration, bool) {
			if d == bad {
				return 0, false
			}
			return 5 * time.Hour, true
		}
	}
	every := func(workweek.Date) (time.Duration, bool) { return 5 * time.Hour, true }

	for _, c := range []struct {
		name   string
		punch  ledger.ParityPunch
		cutoff workweek.CutoffOf
		want   []int
	}{
		{"mid-week", at(first.Monday().AddDays(2), 10), without(first.Monday().AddDays(2)), []int{1, 0, 0}},
		{"the edge", at(first.Sunday(), 10), without(weeks[1].Monday()), []int{1, 1, 0}},
		{"CONTROL: mid-week, every day resolved", at(first.Monday().AddDays(2), 10), every, []int{0, 0, 0}},
		{"CONTROL: the edge, every day resolved", at(first.Sunday(), 10), every, []int{0, 0, 0}},
	} {
		t.Run(c.name, func(t *testing.T) {
			for k, w := range weeks {
				res, err := ledger.ParityDays([]ledger.ParityPunch{c.punch}, map[uuid.UUID]workweek.CutoffOf{person: c.cutoff}, w.Range(), zone, nil)
				if err != nil {
					t.Fatal(err)
				}
				if got := res[person].Unbucketed; got != c.want[k] {
					t.Errorf("week %v: Unbucketed %d; want %d", w, got, c.want[k])
				}
			}
		})
	}
}
