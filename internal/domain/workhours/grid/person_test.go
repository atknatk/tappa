package grid

import (
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
)

// TestPersonFold_TheCardsDays (M17-36 choices 9, 11): two weeks of one person homed at A, the first locked with them in
// the snapshot, the second locked without them. Head office: a locked day is the snapshot's unit + elsewhere (the
// partner's minutes in it), a day only the snapshot holds is listed, the open-to-them week is live and AfterLock.
// A's branch: no partner punch is read, a locked day is the lock's unit minutes plus the live elsewhere (no partner
// minute), and a pair at B (out of the view) keeps its minutes and B's name but no times.
func TestPersonFold_TheCardsDays(t *testing.T) {
	zone := time.UTC
	id, a, b, peer := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	w1, w2 := workweek.WeekOf(exportDay(2)), workweek.WeekOf(exportDay(9))
	at := func(day, hh int) time.Time { return time.Date(2026, 11, day, hh, 0, 0, 0, zone) }
	word := func(s string) *string { return &s }
	var rows []store.ListCountablePunchesRow
	pair := func(day, from, to int, venue *uuid.UUID, site *uuid.UUID) {
		for i, hh := range []int{from, to} {
			dir := "in"
			if i == 1 {
				dir = "out"
			}
			rows = append(rows, store.ListCountablePunchesRow{ID: uuid.New(), EmployeeID: &id, OccurredAt: at(day, hh), Type: word(dir),
				Verdict: "ok", LocationID: venue, SiteLocationID: site})
		}
	}
	pair(3, 9, 13, &a, nil)     // 240 at home
	pair(3, 14, 15, &b, nil)    // 60 at B
	pair(3, 16, 17, &a, nil)    // 60 at home after the lock
	pair(3, 18, 19, nil, &peer) // 60 at a partner venue
	pair(11, 9, 17, &a, nil)    // 480 in a week locked without them
	pair(11, 18, 19, &b, nil)   // 60 at B
	day := func(d int) pgtype.Date {
		return pgtype.Date{Time: time.Date(2026, 11, d, 0, 0, 0, 0, time.UTC), Valid: true}
	}
	snap1 := gridSnapshot{locked: true, people: map[uuid.UUID]store.ListWeekLockPeopleRow{id: {EmployeeID: id, Home: true}},
		days: map[uuid.UUID]map[workweek.Date]store.ListWeekLockDaysRow{id: {
			exportDay(3): {EmployeeID: id, WorkDate: day(3), UnitMinutes: 240, ElsewhereMinutes: 120},
			exportDay(5): {EmployeeID: id, WorkDate: day(5), UnitMinutes: 100},
		}}}
	snap2 := gridSnapshot{locked: true, people: map[uuid.UUID]store.ListWeekLockPeopleRow{}}
	home := tenant.Unit{LocationID: a}
	read := personRead{zone: zone, rows: rows,
		cut:    map[uuid.UUID]workweek.CutoffOf{id: func(workweek.Date) (time.Duration, bool) { return 5 * time.Hour, true }},
		homes:  map[workweek.Date]tenant.Unit{w1.Monday(): home, w2.Monday(): home},
		snaps:  map[workweek.Date]gridSnapshot{w1.Monday(): snap1, w2.Monday(): snap2},
		venues: map[uuid.UUID]string{a: "Alpha", b: "Bravo"}, sites: map[uuid.UUID]string{peer: "Peer"}}
	rng := workweek.Range{From: exportDay(2), Through: exportDay(15)}

	type want struct {
		date             workweek.Date
		minutes          int64
		locked, after    bool
		areas            string
		pairs, masked    int
		snapshotOnlyDays bool
	}
	check := func(t *testing.T, got workhours.PersonDays, wants []want, total int64) {
		t.Helper()
		if len(got.Days) != len(wants) {
			t.Fatalf("days %+v, want %d", got.Days, len(wants))
		}
		for i, w := range wants {
			d := got.Days[i]
			masked := 0
			for _, p := range d.Pairs {
				if p.Masked {
					masked++
					if !p.In.IsZero() || !p.Out.IsZero() {
						t.Errorf("%s: a masked pair keeps its times %+v", d.Date, p)
					}
				}
			}
			areas := ""
			for j, n := range d.Areas {
				if j > 0 {
					areas += ","
				}
				areas += n
			}
			if d.Date != w.date || d.Minutes != w.minutes || d.Locked != w.locked || d.AfterLock != w.after || areas != w.areas ||
				len(d.Pairs) != w.pairs || masked != w.masked || (w.snapshotOnlyDays != d.Start.IsZero()) {
				t.Errorf("day %d: %s %d locked %v after %v areas %q pairs %d masked %d start %v; want %+v",
					i, d.Date, d.Minutes, d.Locked, d.AfterLock, areas, len(d.Pairs), masked, d.Start, w)
			}
		}
		if got.Total != total {
			t.Errorf("total %d, want %d", got.Total, total)
		}
	}

	t.Run("head office", func(t *testing.T) {
		got, err := personFold(workhours.PersonQuery{EmployeeID: id, Range: rng, View: permission.ViewAll()}, read)
		if err != nil {
			t.Fatal(err)
		}
		check(t, got, []want{
			{date: exportDay(3), minutes: 360, locked: true, areas: "Alpha,Bravo,Peer", pairs: 4},
			{date: exportDay(5), minutes: 100, locked: true, snapshotOnlyDays: true},
			{date: exportDay(11), minutes: 540, after: true, areas: "Alpha,Bravo", pairs: 2},
		}, 1000)
	})
	t.Run("the A branch", func(t *testing.T) {
		got, err := personFold(workhours.PersonQuery{EmployeeID: id, Range: rng, View: permission.ViewOf(a)}, read)
		if err != nil {
			t.Fatal(err)
		}
		check(t, got, []want{
			{date: exportDay(3), minutes: 300, locked: true, areas: "Alpha,Bravo", pairs: 3, masked: 1},
			{date: exportDay(5), minutes: 100, locked: true, snapshotOnlyDays: true},
			{date: exportDay(11), minutes: 540, after: true, areas: "Alpha,Bravo", pairs: 2, masked: 1},
		}, 940)
	})
	t.Run("the range cuts the snapshot's day", func(t *testing.T) {
		got, err := personFold(workhours.PersonQuery{EmployeeID: id, Range: workweek.Range{From: exportDay(2), Through: exportDay(4)}, View: permission.ViewAll()}, read)
		if err != nil {
			t.Fatal(err)
		}
		check(t, got, []want{{date: exportDay(3), minutes: 360, locked: true, areas: "Alpha,Bravo,Peer", pairs: 4}}, 360)
	})
}

// TestPersonFold_AnOutOfViewVenueIsOneLine (security LOW on 61924f59, Q99 (b): name and minutes only): a branch's
// day at a venue out of its view with three pairs -- one open, one record flagged, one direction the employee chose --
// is drawn exactly as a one-pair day there of the same minutes: one "Times not shown" line, no Open, no "to review",
// no "pending". Head office reads the same day whole (the control).
func TestPersonFold_AnOutOfViewVenueIsOneLine(t *testing.T) {
	zone := time.UTC
	id, a, b := uuid.New(), uuid.New(), uuid.New()
	at := func(day, hh int) time.Time { return time.Date(2026, 11, day, hh, 0, 0, 0, zone) }
	word := func(s string) *string { return &s }
	var rows []store.ListCountablePunchesRow
	punch := func(day, hh int, dir, verdict string, source *string) {
		rows = append(rows, store.ListCountablePunchesRow{ID: uuid.New(), EmployeeID: &id, OccurredAt: at(day, hh), Type: word(dir),
			Verdict: verdict, DirectionSource: source, LocationID: &b})
	}
	// Tuesday: 13-14 and 15-16 at B, an open clock-in at 18, a flagged record at 17, the 15:00 clock-in the employee's.
	punch(3, 13, "in", "ok", nil)
	punch(3, 14, "out", "ok", nil)
	punch(3, 15, "in", "ok", word("employee"))
	punch(3, 16, "out", "ok", nil)
	punch(3, 17, "out", "flag", nil)
	punch(3, 18, "in", "ok", nil)
	// Thursday: one pair at B of the same 120 minutes.
	punch(5, 13, "in", "ok", nil)
	punch(5, 15, "out", "ok", nil)
	read := personRead{zone: zone, rows: rows,
		cut:    map[uuid.UUID]workweek.CutoffOf{id: func(workweek.Date) (time.Duration, bool) { return 5 * time.Hour, true }},
		homes:  map[workweek.Date]tenant.Unit{workweek.WeekOf(exportDay(3)).Monday(): {LocationID: a}},
		snaps:  map[workweek.Date]gridSnapshot{},
		venues: map[uuid.UUID]string{a: "Alpha", b: "Bravo"}}
	rng := workweek.Range{From: exportDay(2), Through: exportDay(8)}

	branch, err := personFold(workhours.PersonQuery{EmployeeID: id, Range: rng, View: permission.ViewOf(a)}, read)
	if err != nil {
		t.Fatal(err)
	}
	if len(branch.Days) != 2 {
		t.Fatalf("branch days %+v, want 2", branch.Days)
	}
	busy, plain := branch.Days[0], branch.Days[1]
	busy.Date, busy.Start, plain.Date, plain.Start = workweek.Date{}, time.Time{}, workweek.Date{}, time.Time{}
	if !reflect.DeepEqual(busy, plain) {
		t.Errorf("the three-pair day reads\n%+v\nthe one-pair day\n%+v", busy, plain)
	}
	want := []workhours.PersonPair{{Masked: true, Minutes: 120}}
	if !reflect.DeepEqual(plain.Pairs, want) || plain.Review != 0 || plain.Pending != 0 || plain.Minutes != 120 {
		t.Errorf("the branch's day is %+v, want one masked 120-minute line and no counts", plain)
	}

	head, err := personFold(workhours.PersonQuery{EmployeeID: id, Range: rng, View: permission.ViewAll()}, read)
	if err != nil {
		t.Fatal(err)
	}
	if d := head.Days[0]; len(d.Pairs) != 3 || d.Review == 0 || d.Pending != 1 || d.Minutes != 120 || !d.Pairs[2].Open {
		t.Errorf("head office's day is %+v, want three pairs (the last open), a review, one pending, 120 minutes", d)
	}
	// Kabul 10: the branch's days at B alone have no View; head office's have.
	if plain.Viewable || busy.Viewable || !head.Days[0].Viewable || !head.Days[1].Viewable {
		t.Errorf("View: branch %v/%v, head office %v/%v; want none for the branch, both for head office",
			busy.Viewable, plain.Viewable, head.Days[0].Viewable, head.Days[1].Viewable)
	}
}

// TestPersonFold_TheViewColumnFollowsThePairRule (Kabul 10; third eye N8 on fd82132c): a branch's View opens a day the
// person mode lists a record of. A day whose one in-view record ends a pair from a venue out of the view lists nothing
// (the pair is hidden whole), so it has no View; a day with an in-view pair has one.
func TestPersonFold_TheViewColumnFollowsThePairRule(t *testing.T) {
	zone := time.UTC
	id, a, b := uuid.New(), uuid.New(), uuid.New()
	at := func(day, hh int) time.Time { return time.Date(2026, 11, day, hh, 0, 0, 0, zone) }
	word := func(s string) *string { return &s }
	// Both directions of a cross-venue pair (third eye B1, 86fafedd): an out-of-view clock-in paired with an in-view
	// one, and an in-view clock-in paired with an out-of-view clock-out. Either way the branch reads one masked line of
	// the pair's minutes, no time and no View.
	for _, c := range []struct {
		name    string
		tuesday func(punch func(day, hh int, dir string, venue uuid.UUID))
		minutes int64
	}{
		{"out of view, then in view", func(punch func(int, int, string, uuid.UUID)) { punch(3, 8, "in", b); punch(3, 10, "in", a) }, 120},
		{"in view, then out of view", func(punch func(int, int, string, uuid.UUID)) { punch(3, 9, "in", a); punch(3, 11, "out", b) }, 120},
	} {
		var rows []store.ListCountablePunchesRow
		punch := func(day, hh int, dir string, venue uuid.UUID) {
			rows = append(rows, store.ListCountablePunchesRow{ID: uuid.New(), EmployeeID: &id, OccurredAt: at(day, hh), Type: word(dir),
				Verdict: "ok", LocationID: &venue})
		}
		c.tuesday(punch)
		punch(5, 9, "in", a) // Thursday: a pair at A
		punch(5, 12, "out", a)
		read := personRead{zone: zone, rows: rows,
			cut:    map[uuid.UUID]workweek.CutoffOf{id: func(workweek.Date) (time.Duration, bool) { return 5 * time.Hour, true }},
			homes:  map[workweek.Date]tenant.Unit{workweek.WeekOf(exportDay(3)).Monday(): {LocationID: a}},
			snaps:  map[workweek.Date]gridSnapshot{},
			venues: map[uuid.UUID]string{a: "Alpha", b: "Bravo"}}
		got, err := personFold(workhours.PersonQuery{EmployeeID: id, Range: workweek.Range{From: exportDay(2), Through: exportDay(8)}, View: permission.ViewOf(a)}, read)
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Days) != 2 || got.Days[0].Viewable || !got.Days[1].Viewable {
			t.Errorf("%s: days %+v, want Tuesday without a View and Thursday with one", c.name, got.Days)
			continue
		}
		var timed int
		var masked int64
		for _, pr := range got.Days[0].Pairs {
			if pr.Masked {
				masked += pr.Minutes
				if !pr.In.IsZero() || !pr.Out.IsZero() || pr.Open {
					t.Errorf("%s: the masked line carries a time or an Open: %+v", c.name, pr)
				}
				continue
			}
			timed++
		}
		if timed != 0 || masked != c.minutes {
			t.Errorf("%s: Tuesday has %d timed pair(s) and %d masked minutes, want none and %d", c.name, timed, masked, c.minutes)
		}
	}
}

// TestPersonFold_AfterMidnightBeforeTheCutoffIsTheDayBefore (M17-36 Kabul 9: "iş günü (takvim günü değil) satırı"): the
// person's cutoff is 05:00 and the business's zone UTC+3. A pair that runs past midnight, a pair wholly between
// midnight and the cutoff and one that ends a minute before it are each Tuesday's row, which starts Tuesday 05:00; a
// pair from the cutoff itself is Wednesday's, and so is one at 06:00 local -- 03:00 UTC, which a fold in UTC would put
// on Tuesday. Every punch is placed (nothing unbucketed).
func TestPersonFold_AfterMidnightBeforeTheCutoffIsTheDayBefore(t *testing.T) {
	zone := time.FixedZone("UTC+3", 3*3600)
	id, a := uuid.New(), uuid.New()
	tue, wed := exportDay(10), exportDay(11)
	wall := func(d workweek.Date, hh, mm int) time.Time {
		return time.Date(d.Year, d.Month, d.Day, hh, mm, 0, 0, zone)
	}
	word := func(s string) *string { return &s }
	tests := []struct {
		name    string
		in, out time.Time
		day     workweek.Date
		minutes int64
	}{
		{"an evening that runs past midnight", wall(tue, 22, 0), wall(wed, 2, 0), tue, 240},
		{"a pair between midnight and the cutoff", wall(wed, 1, 0), wall(wed, 4, 30), tue, 210},
		{"a pair that ends a minute before the cutoff", wall(wed, 4, 0), wall(wed, 4, 59), tue, 59},
		{"a pair from the cutoff itself", wall(wed, 5, 0), wall(wed, 6, 0), wed, 60},
		{"06:00 local is 03:00 UTC", wall(wed, 6, 0), wall(wed, 7, 0), wed, 60},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			read := personRead{zone: zone,
				rows: []store.ListCountablePunchesRow{
					{ID: uuid.New(), EmployeeID: &id, OccurredAt: tc.in, Type: word("in"), Verdict: "ok", LocationID: &a},
					{ID: uuid.New(), EmployeeID: &id, OccurredAt: tc.out, Type: word("out"), Verdict: "ok", LocationID: &a},
				},
				cut:    map[uuid.UUID]workweek.CutoffOf{id: func(workweek.Date) (time.Duration, bool) { return 5 * time.Hour, true }},
				venues: map[uuid.UUID]string{a: "Alpha"}}
			got, err := personFold(workhours.PersonQuery{EmployeeID: id, Range: workweek.Range{From: exportDay(9), Through: exportDay(15)},
				View: permission.ViewAll()}, read)
			if err != nil {
				t.Fatal(err)
			}
			if len(got.Days) != 1 || got.Unbucketed != 0 {
				t.Fatalf("days %+v, unbucketed %d; want one row and every punch placed", got.Days, got.Unbucketed)
			}
			d := got.Days[0]
			if d.Date != tc.day || d.Minutes != tc.minutes || !d.Start.Equal(wall(tc.day, 5, 0)) || got.Total != tc.minutes {
				t.Errorf("the row %s, %d min, starts %v (total %d); want %s, %d min, starting %v",
					d.Date, d.Minutes, d.Start.In(zone), got.Total, tc.day, tc.minutes, wall(tc.day, 5, 0))
			}
			if len(d.Pairs) != 1 || !d.Pairs[0].In.Equal(tc.in) || !d.Pairs[0].Out.Equal(tc.out) || d.Pairs[0].Open {
				t.Errorf("the row's pairs %+v, want the one pair %v - %v", d.Pairs, tc.in, tc.out)
			}
		})
	}
}
