package grid

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
)

// TestPersonDayFold_EveryVenueAndTheBranchsSentence (M17-36 choice 9, the person mode): one person homed at A, on
// Tuesday 09-12 at A, 13-15 at B (the 13:00 clock-in the employee's direction) and a partner venue's 18-19.
//   - head office lists every punch of the day at every venue (A, B and the partner's), no sentence, and the warning;
//   - A's branch lists A's alone, says B in a sentence with its 2h 0m, reads no partner punch (not listed, not in a
//     sentence, not in the figure) and no warning of a record it does not list;
//   - "Worked" is the card row's figure (personFold's day) in both.
func TestPersonDayFold_EveryVenueAndTheBranchsSentence(t *testing.T) {
	zone := time.UTC
	id, a, b, peer := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	at := func(hh int) time.Time { return time.Date(2026, 11, 3, hh, 0, 0, 0, zone) }
	word := func(s string) *string { return &s }
	var rows []store.ListCountablePunchesRow
	punch := func(hh int, dir string, venue, site *uuid.UUID, source *string) {
		rows = append(rows, store.ListCountablePunchesRow{ID: uuid.New(), EmployeeID: &id, OccurredAt: at(hh), Type: word(dir),
			Verdict: "ok", LocationID: venue, SiteLocationID: site, DirectionSource: source, Channel: "qr"})
	}
	punch(9, "in", &a, nil, nil)
	punch(12, "out", &a, nil, nil)
	punch(13, "in", &b, nil, word("employee"))
	punch(15, "out", &b, nil, nil)
	punch(18, "in", nil, &peer, nil)
	punch(19, "out", nil, &peer, nil)
	read := personRead{zone: zone, rows: rows,
		cut:    map[uuid.UUID]workweek.CutoffOf{id: func(workweek.Date) (time.Duration, bool) { return 5 * time.Hour, true }},
		homes:  map[workweek.Date]tenant.Unit{workweek.WeekOf(exportDay(3)).Monday(): {LocationID: a}},
		snaps:  map[workweek.Date]gridSnapshot{},
		venues: map[uuid.UUID]string{a: "Alpha", b: "Bravo"}, sites: map[uuid.UUID]string{peer: "Peer"}}
	fold := func(t *testing.T, view permission.View) workhours.Day {
		t.Helper()
		q := workhours.DayQuery{GridQuery: workhours.GridQuery{View: view}, EmployeeID: id, Day: exportDay(3), Mode: workhours.DayPerson}
		var d workhours.Day
		if err := personDayFold(q, read, &d); err != nil {
			t.Fatal(err)
		}
		return d
	}
	venues := func(d workhours.Day) map[string]int {
		out := map[string]int{}
		for _, r := range d.Rows {
			for _, p := range []*workhours.DayPunch{r.In, r.Out, r.Undirected} {
				if p != nil {
					out[p.VenueName]++
				}
			}
		}
		return out
	}

	head := fold(t, permission.ViewAll())
	if got := venues(head); got["Alpha"] != 2 || got["Bravo"] != 2 || got["Peer"] != 2 || len(head.Hidden) != 0 {
		t.Errorf("head office lists %v, hides %v; want every venue's two punches and no sentence", got, head.Hidden)
	}
	if len(head.Warnings) != 1 || head.Worked != 360 || !head.Window {
		t.Errorf("head office: warnings %d, worked %d, window %v; want B's one, 360, the day's window", len(head.Warnings), head.Worked, head.Window)
	}

	branch := fold(t, permission.ViewOf(a))
	if got := venues(branch); got["Alpha"] != 2 || len(got) != 1 {
		t.Errorf("A's branch lists %v, want A's two punches alone", got)
	}
	if len(branch.Hidden) != 1 || branch.Hidden[0] != (workhours.DayVenue{Name: "Bravo", Minutes: 120}) {
		t.Errorf("A's branch's sentences %+v, want Bravo's 120 minutes alone (no partner venue)", branch.Hidden)
	}
	if len(branch.Warnings) != 0 || branch.Worked != 300 {
		t.Errorf("A's branch: warnings %v, worked %d; want none (B is not listed) and the card's 300 (no partner minute)", branch.Warnings, branch.Worked)
	}
}

// TestPersonDayFold_ACrossVenuePairIsHiddenWhole (security MEDIUM on fd82132c, Q99 (b)): B's 08:00 clock-in and A's
// 10:00 clock-in pair across the two venues (the second plays the check-out). A's branch -- B out of its view -- lists
// neither end (A's 10:00 too), says B's sentence with the pair's 120 minutes, and draws no warning of the pair: the
// listed pairs and the sentences add up to "Worked", so no hidden time can be subtracted out. Head office lists both.
func TestPersonDayFold_ACrossVenuePairIsHiddenWhole(t *testing.T) {
	zone := time.UTC
	id, a, b := uuid.New(), uuid.New(), uuid.New()
	at := func(hh int) time.Time { return time.Date(2026, 11, 3, hh, 0, 0, 0, zone) }
	word := func(s string) *string { return &s }
	// Both directions of the cross-venue pair (third eye B1, 86fafedd): B's clock-in paired with A's, and A's clock-in
	// paired with B's clock-out. The branch lists neither end and names Bravo with the pair's minutes either way.
	for _, c := range []struct {
		name  string
		first []store.ListCountablePunchesRow
		warns bool // the head office's engine flags the shape (two recorded check-ins)
	}{
		{"out of view, then in view", []store.ListCountablePunchesRow{
			{ID: uuid.New(), EmployeeID: &id, OccurredAt: at(8), Type: word("in"), Verdict: "ok", LocationID: &b, Channel: "qr"},
			{ID: uuid.New(), EmployeeID: &id, OccurredAt: at(10), Type: word("in"), Verdict: "ok", LocationID: &a, Channel: "qr"},
		}, true},
		{"in view, then out of view", []store.ListCountablePunchesRow{
			{ID: uuid.New(), EmployeeID: &id, OccurredAt: at(8), Type: word("in"), Verdict: "ok", LocationID: &a, Channel: "qr"},
			{ID: uuid.New(), EmployeeID: &id, OccurredAt: at(10), Type: word("out"), Verdict: "ok", LocationID: &b, Channel: "qr"},
		}, false},
	} {
		rows := append(append([]store.ListCountablePunchesRow{}, c.first...),
			store.ListCountablePunchesRow{ID: uuid.New(), EmployeeID: &id, OccurredAt: at(12), Type: word("in"), Verdict: "ok", LocationID: &a, Channel: "qr"},
			store.ListCountablePunchesRow{ID: uuid.New(), EmployeeID: &id, OccurredAt: at(13), Type: word("out"), Verdict: "ok", LocationID: &a, Channel: "qr"})
		read := personRead{zone: zone, rows: rows,
			cut:    map[uuid.UUID]workweek.CutoffOf{id: func(workweek.Date) (time.Duration, bool) { return 5 * time.Hour, true }},
			homes:  map[workweek.Date]tenant.Unit{workweek.WeekOf(exportDay(3)).Monday(): {LocationID: a}},
			snaps:  map[workweek.Date]gridSnapshot{},
			venues: map[uuid.UUID]string{a: "Alpha", b: "Bravo"}}
		fold := func(view permission.View) workhours.Day {
			q := workhours.DayQuery{GridQuery: workhours.GridQuery{View: view}, EmployeeID: id, Day: exportDay(3), Mode: workhours.DayPerson}
			var d workhours.Day
			if err := personDayFold(q, read, &d); err != nil {
				t.Fatal(err)
			}
			return d
		}
		times := func(d workhours.Day) []int {
			var out []int
			for _, r := range d.Rows {
				for _, p := range []*workhours.DayPunch{r.In, r.Out, r.Undirected} {
					if p != nil {
						out = append(out, p.At.Hour())
					}
				}
			}
			return out
		}
		branch := fold(permission.ViewOf(a))
		if got := times(branch); len(got) != 2 || got[0] != 12 || got[1] != 13 {
			t.Errorf("%s: A's branch lists the hours %v, want 12 and 13 alone (the cross-venue pair hidden whole)", c.name, got)
		}
		if len(branch.Hidden) != 1 || branch.Hidden[0] != (workhours.DayVenue{Name: "Bravo", Minutes: 120}) || len(branch.Warnings) != 0 {
			t.Errorf("%s: A's branch: sentences %+v, warnings %v; want Bravo's 120 minutes and no warning", c.name, branch.Hidden, branch.Warnings)
			continue
		}
		var listed int64 = 60 // 12:00 → 13:00
		if branch.Worked != listed+branch.Hidden[0].Minutes {
			t.Errorf("%s: Worked %d is not the listed pairs' %d plus the sentences': a hidden time could be subtracted out", c.name, branch.Worked, listed)
		}
		head := fold(permission.ViewAll())
		if got := times(head); len(got) != 4 || len(head.Hidden) != 0 || (len(head.Warnings) > 0) != c.warns {
			t.Errorf("%s: head office: hours %v, sentences %+v, warnings %d; want all four, none, warnings %v", c.name, got, head.Hidden, len(head.Warnings), c.warns)
		}
	}
}
