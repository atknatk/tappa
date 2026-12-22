package grid

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/parity"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
)

// TestFrozen_ABranchViewNeverReadsTheSnapshotsElsewhereMinutes is security requirement (a) of M17-35 on the one helper
// the grid and the day modal share: the snapshot holds 999 elsewhere minutes, a branch view must keep its live 180 and
// head office takes the 999. A mutant that hands fromSnapshot true for every view (or that skips the view) fails here.
func TestFrozen_ABranchViewNeverReadsTheSnapshotsElsewhereMinutes(t *testing.T) {
	snap := gridSnapshot{locked: true,
		people: map[uuid.UUID]store.ListWeekLockPeopleRow{ewPerson: {EmployeeID: ewPerson}},
		days:   map[uuid.UUID]map[workweek.Date]store.ListWeekLockDaysRow{ewPerson: {ewMonday: {UnitMinutes: 60, ElsewhereMinutes: 999}}}}
	live := func() workhours.Row {
		return workhours.Row{EmployeeID: ewPerson, Elsewhere: []workhours.ElsewhereDay{{Date: ewMonday, Minutes: 180, Venues: []string{"Branch B"}}}}
	}
	tests := []struct {
		name      string
		view      permission.View
		snap      gridSnapshot
		unit      int64
		elsewhere int64
	}{
		{"a branch view in a locked week", permission.ViewOf(ewA), snap, 60, 180},
		{"a branch view of two branches in a locked week", permission.ViewOf(ewA, ewB), snap, 60, 180},
		{"head office in a locked week", permission.ViewAll(), snap, 60, 999},
		{"an open week, head office", permission.ViewAll(), gridSnapshot{}, 0, 180},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			row := live()
			frozen(&row, tt.snap, ewWeek, tt.view)
			if row.Cells[0].Minutes != tt.unit {
				t.Errorf("the unit's minutes %d, want %d", row.Cells[0].Minutes, tt.unit)
			}
			if len(row.Elsewhere) != 1 || row.Elsewhere[0].Minutes != tt.elsewhere {
				t.Errorf("the elsewhere box %+v, want %d minutes", row.Elsewhere, tt.elsewhere)
			}
		})
	}
}

// dayWorld is a weekRead over ewWorld's person, for dayPunches.
func dayWorld(view permission.View, sites map[uuid.UUID]string, rows ...store.ListCountablePunchesRow) (workhours.DayQuery, weekRead) {
	gq, w, read := ewWorld(true, ewA, rows...)
	gq.View = view
	return workhours.DayQuery{GridQuery: gq, EmployeeID: ewPerson, Day: ewMonday}, weekRead{week: w, read: read, venueName: ewNames, sites: sites}
}

// TestDayPunches_Q99bTheBranchListsNoPartnerAndNoUnseenVenue: in elsewhere mode a branch reader of A gets no partner
// punch at all and, for its own business's venue B it does not see, the sentence's name and minutes -- never B's rows.
// Head office has two other venues that day, so its list is unscoped: the whole day, the unit's punches too.
func TestDayPunches_Q99bTheBranchListsNoPartnerAndNoUnseenVenue(t *testing.T) {
	partner := uuid.MustParse("0d000000-0000-4000-8000-0000000000d1")
	peer := func(hh int, dir string) store.ListCountablePunchesRow {
		r := ewPunch(ewPerson, partner, hh, 0, dir)
		r.LocationID, r.SiteLocationID = nil, &partner
		return r
	}
	rows := []store.ListCountablePunchesRow{
		ewPunch(ewPerson, ewA, 7, 0, "in"), ewPunch(ewPerson, ewA, 8, 0, "out"),
		ewPunch(ewPerson, ewB, 9, 0, "in"), ewPunch(ewPerson, ewB, 12, 0, "out"),
		peer(13, "in"), peer(15, "out"),
	}
	sites := map[uuid.UUID]string{partner: "Partner Kitchen"}
	s := &Service{}

	q, wr := dayWorld(permission.ViewOf(ewA), nil, rows...)
	q.Mode = workhours.DayElsewhere
	got, hidden, err := s.dayPunches(q, wr, true, ewUnit, true, wr.read.cutoff[ewPerson])
	if err != nil {
		t.Fatal(err)
	}
	if len(got.punches) != 0 {
		t.Errorf("the branch listed %d punches of other venues, want none (B is not in its view, the partner never is)", len(got.punches))
	}
	if len(hidden) != 1 || hidden[0].Name != "Branch B" || hidden[0].Minutes != 180 {
		t.Errorf("the branch's sentences %+v, want Branch B with 180 minutes", hidden)
	}
	for _, v := range got.venues {
		if v == "Partner Kitchen" {
			t.Error("the branch's band names the partner venue")
		}
	}

	q, wr = dayWorld(permission.ViewAll(), sites, rows...)
	q.Mode = workhours.DayElsewhere
	got, hidden, err = s.dayPunches(q, wr, true, ewUnit, true, wr.read.cutoff[ewPerson])
	if err != nil {
		t.Fatal(err)
	}
	if len(got.punches) != 6 || len(hidden) != 0 || got.scopedTo != "" || got.scopeVenue != uuid.Nil || len(got.venues) != 2 {
		t.Errorf("head office's list %d punches, %d sentences, scoped to %q, venues %v; want the day's 6, none, unscoped, two",
			len(got.punches), len(hidden), got.scopedTo, got.venues)
	}
	partners := 0
	for _, p := range got.punches {
		if p.Partner {
			partners++
			if p.VenueName != "Partner Kitchen" {
				t.Errorf("a partner punch is named %q, want the holding site's name", p.VenueName)
			}
		}
	}
	if partners != 2 {
		t.Errorf("head office's list holds %d partner punches, want 2", partners)
	}
}

// TestDayPunches_TheModeScopesTheList: unit mode lists the unit's punches; elsewhere mode with one other venue is scoped
// to it.
func TestDayPunches_TheModeScopesTheList(t *testing.T) {
	rows := []store.ListCountablePunchesRow{
		ewPunch(ewPerson, ewA, 7, 0, "in"), ewPunch(ewPerson, ewA, 8, 0, "out"),
		ewPunch(ewPerson, ewB, 9, 0, "in"), ewPunch(ewPerson, ewB, 12, 0, "out"),
	}
	s := &Service{}
	q, wr := dayWorld(permission.ViewAll(), nil, rows...)
	q.Mode = workhours.DayUnit
	got, _, err := s.dayPunches(q, wr, true, ewUnit, true, wr.read.cutoff[ewPerson])
	if err != nil {
		t.Fatal(err)
	}
	if len(got.punches) != 2 || got.punches[0].VenueID != ewA || got.scopeVenue != ewA {
		t.Errorf("unit mode listed %+v, want A's two punches", got.punches)
	}
	q.Mode = workhours.DayElsewhere
	got, _, err = s.dayPunches(q, wr, true, ewUnit, true, wr.read.cutoff[ewPerson])
	if err != nil {
		t.Fatal(err)
	}
	if len(got.punches) != 2 || got.scopedTo != "Branch B" || got.scopeVenue != ewB {
		t.Errorf("elsewhere mode listed %d punches scoped to %q, want B's two", len(got.punches), got.scopedTo)
	}
	// Kabul 1's second half: a visitor (homed at B) is listed by the unit's punches alone.
	vq, vw := dayWorld(permission.ViewOf(ewA), nil, rows...)
	vw.week.Homes[ewPerson] = tenant.UnitAssignment{EmployeeID: ewPerson, Unit: tenant.Unit{LocationID: ewB}}
	vq.Mode = workhours.DayUnit
	got, hidden, err := s.dayPunches(vq, vw, false, tenant.Unit{LocationID: ewB}, true, vw.read.cutoff[ewPerson])
	if err != nil || len(got.punches) != 2 || got.punches[0].VenueID != ewA || len(hidden) != 0 {
		t.Errorf("a visitor's unit list %+v, %+v (%v); want A's two punches and no sentence", got.punches, hidden, err)
	}
	// A visitor's row has no elsewhere box, so it has no elsewhere list.
	got, _, err = s.dayPunches(q, wr, false, ewUnit, true, wr.read.cutoff[ewPerson])
	if err != nil || len(got.punches) != 0 {
		t.Errorf("a visitor's elsewhere list %+v (%v), want none", got.punches, err)
	}
}

// TestDayPunches_TheApprovalTag: a pending flag, a refused flag, an approved flag and an ok manual record carry their
// tags; an ok tap carries none.
func TestDayPunches_TheApprovalTag(t *testing.T) {
	mk := func(hh int, verdict, outcome, channel string) store.ListCountablePunchesRow {
		r := ewPunch(ewPerson, ewA, hh, 0, "in")
		r.Verdict, r.Channel = verdict, channel
		if outcome != "" {
			r.ReviewOutcome = &outcome
		}
		return r
	}
	rows := []store.ListCountablePunchesRow{
		mk(7, "ok", "", "nfc"), mk(8, "flag", "", "qr"), mk(9, "flag", "rejected", "qr"), mk(10, "flag", "approved", "qr"),
		mk(11, "ok", "", "manual"),
	}
	q, wr := dayWorld(permission.ViewAll(), nil, rows...)
	q.Mode = workhours.DayUnit
	got, _, err := (&Service{}).dayPunches(q, wr, true, ewUnit, true, wr.read.cutoff[ewPerson])
	if err != nil {
		t.Fatal(err)
	}
	want := []workhours.Approval{workhours.NoApproval, workhours.Pending, workhours.Rejected, workhours.Approved, workhours.Approved}
	if len(got.punches) != len(want) {
		t.Fatalf("listed %d punches, want %d", len(got.punches), len(want))
	}
	for i, p := range got.punches {
		if p.Approval != want[i] {
			t.Errorf("punch %d (%s) tag %d, want %d", i, p.At.In(ewZone).Format("15:04"), p.Approval, want[i])
		}
	}
	if !got.punches[4].Manual {
		t.Error("the manual record is not marked manual")
	}
}

// TestWindow_IsTheResolversTwoCutoffs: H(D) and H(D+1) differ (05:00, then 03:00): the window ends at D+1's 03:00, not
// at D's cutoff a day later. An unresolved cutoff is no window.
func TestWindow_IsTheResolversTwoCutoffs(t *testing.T) {
	next := ewMonday.AddDays(1)
	cut := func(d workweek.Date) (time.Duration, bool) {
		if d == next {
			return 3 * time.Hour, true
		}
		return 5 * time.Hour, true
	}
	start, end, h, ok := window(ewMonday, ewZone, cut)
	if !ok || h != 5*time.Hour {
		t.Fatalf("window not resolved (%v, %v)", ok, h)
	}
	if want := time.Date(2026, 11, 9, 5, 0, 0, 0, ewZone); !start.Equal(want) {
		t.Errorf("start %v, want %v", start, want)
	}
	if want := time.Date(2026, 11, 10, 3, 0, 0, 0, ewZone); !end.Equal(want) {
		t.Errorf("end %v, want %v (H(D+1))", end, want)
	}
	if _, _, _, ok := window(ewMonday, ewZone, func(workweek.Date) (time.Duration, bool) { return 0, false }); ok {
		t.Error("an unresolved cutoff gave a window")
	}
	if _, _, _, ok := window(ewMonday, ewZone, nil); ok {
		t.Error("no cutoff reader gave a window")
	}
}

// TestSuggestions_AreMeasuredFromTheWorkDaysStart: a check-out at 17:05 with no check-in and a 09:00-17:00 slice give a
// suggestion at 09:00 at the check-out's venue; a night slice that crosses midnight is measured on the same line, and so
// is one across the autumn DST switch; a check-out with no venue falls back to the scope venue only when it is the
// business's own. A pair with its check-in is no orphan.
func TestSuggestions_AreMeasuredFromTheWorkDaysStart(t *testing.T) {
	start := time.Date(2026, 11, 9, 5, 0, 0, 0, ewZone)
	slice := func(from, until time.Time) workhours.DayShift { return workhours.DayShift{From: from, Until: until} }
	out := func(at time.Time, venue uuid.UUID, partner bool) workhours.DayRow {
		return workhours.DayRow{Out: &workhours.DayPunch{At: at, VenueID: venue, Partner: partner, Direction: parity.Out}}
	}
	day := workhours.Day{Start: start, End: start.AddDate(0, 0, 1), Window: true,
		Rows:   []workhours.DayRow{out(time.Date(2026, 11, 9, 17, 5, 0, 0, ewZone), ewB, false)},
		Shifts: []workhours.DayShift{slice(time.Date(2026, 11, 9, 9, 0, 0, 0, ewZone), time.Date(2026, 11, 9, 17, 0, 0, 0, ewZone))}}
	got := suggestions(day, ewA, ewNames)
	if len(got) != 1 || got[0].Row != 0 || got[0].VenueID != ewB || !got[0].At.Equal(time.Date(2026, 11, 9, 9, 0, 0, 0, ewZone)) {
		t.Errorf("suggestions %+v, want 09:00 at B for row 0", got)
	}

	night := workhours.Day{Start: start, End: start.AddDate(0, 0, 1), Window: true,
		Rows:   []workhours.DayRow{out(time.Date(2026, 11, 10, 2, 30, 0, 0, ewZone), ewA, false)},
		Shifts: []workhours.DayShift{slice(time.Date(2026, 11, 9, 18, 0, 0, 0, ewZone), time.Date(2026, 11, 10, 2, 0, 0, 0, ewZone))}}
	if got := suggestions(night, ewA, ewNames); len(got) != 1 || !got[0].At.Equal(time.Date(2026, 11, 9, 18, 0, 0, 0, ewZone)) {
		t.Errorf("night suggestions %+v, want 18:00", got)
	}

	// N4: the autumn switch (Malta, 25 Oct 2026, 03:00 CEST -> 02:00 CET). H(D) is 05:00 CEST on the 24th; the slice is
	// 22:00 -> 04:00 by the wall (planned instants through wallAt), the check-out 03:30 CET -- 1410 elapsed minutes
	// after H(D), the wall clock's 22h30 being an hour short. The suggestion is the slice's start, 22:00 CEST.
	dst := workweek.DateIn(time.Date(2026, 10, 24, 12, 0, 0, 0, ewZone), ewZone)
	dstNight := workhours.Day{Start: time.Date(2026, 10, 24, 5, 0, 0, 0, ewZone), End: time.Date(2026, 10, 25, 5, 0, 0, 0, ewZone), Window: true,
		Rows:   []workhours.DayRow{out(time.Date(2026, 10, 25, 3, 30, 0, 0, ewZone), ewA, false)},
		Shifts: []workhours.DayShift{slice(wallAt(dst, 22*60, ewZone), wallAt(dst.AddDays(1), 4*60, ewZone))}}
	if m := workhours.MinutesFrom(dstNight.Start, dstNight.Rows[0].Out.At); m != 1410 {
		t.Fatalf("PREMISE: the check-out is %d minutes after H(D), want 1410 (elapsed, across the switch)", m)
	}
	if got := suggestions(dstNight, ewA, ewNames); len(got) != 1 || !got[0].At.Equal(time.Date(2026, 10, 24, 22, 0, 0, 0, ewZone)) {
		t.Errorf("DST night suggestions %+v, want 22:00 CEST on the 24th", got)
	}

	// N-a: the slice side is measured the way the check-out is. Two slices start at 22:00 CEST; one ends 04:00 CET
	// (1440 minutes after H(D)), the other 03:30 CET (1410); the check-out is 03:45 CET (1425). On instants the 03:30
	// slice had ended by the check-out and wins (SuggestCheckIns' step 2). Measured by the wall clock, the two ends
	// read 60 minutes early (1380, 1350): both ended, the nearer end -- the 04:00 slice -- would win (step 3). The
	// suggestion's time is 22:00 either way, so the pick is read as the shift index.
	twoEnds := workhours.Day{Start: dstNight.Start, End: dstNight.End, Window: true,
		Rows: []workhours.DayRow{out(time.Date(2026, 10, 25, 3, 45, 0, 0, ewZone), ewA, false)},
		Shifts: []workhours.DayShift{
			slice(wallAt(dst, 22*60, ewZone), wallAt(dst.AddDays(1), 4*60, ewZone)),
			slice(wallAt(dst, 22*60, ewZone), wallAt(dst.AddDays(1), 3*60+30, ewZone)),
		}}
	orphans, shifts := suggestionInputs(twoEnds, ewA, ewNames)
	if picked := workhours.SuggestCheckIns(orphans, shifts, workhours.MinutesFrom(twoEnds.Start, twoEnds.End)); len(picked) != 1 || picked[0].Shift != 1 {
		t.Errorf("DST night with two ends: picked %+v from %+v, want the 03:30 slice (index 1)", picked, shifts)
	}

	noVenue := day
	noVenue.Rows = []workhours.DayRow{out(time.Date(2026, 11, 9, 17, 5, 0, 0, ewZone), uuid.Nil, false)}
	if got := suggestions(noVenue, ewA, ewNames); len(got) != 1 || got[0].VenueID != ewA {
		t.Errorf("a check-out with no venue: %+v, want the own scope venue A", got)
	}
	both := day
	both.Rows = []workhours.DayRow{{In: &workhours.DayPunch{At: start}, Out: day.Rows[0].Out}}
	if got := suggestions(both, ewA, ewNames); len(got) != 0 {
		t.Errorf("a pair with its check-in suggested %+v", got)
	}
}

// TestSuggestions_NeverAtAPartnerVenue (B2, SC-04, K-39): a partner venue's check-out gets no suggested check-in --
// not at its own venue and not at the modal's scope venue; elsewhere mode scoped to a single partner venue has no
// scope venue, so the fallback cannot land there; and a check-out with no venue never falls back to a venue that is
// not the business's own. Each of the three gave a suggestion before the fix.
func TestSuggestions_NeverAtAPartnerVenue(t *testing.T) {
	partner := uuid.MustParse("0d000000-0000-4000-8000-0000000000d1")
	start := time.Date(2026, 11, 9, 5, 0, 0, 0, ewZone)
	shift := []workhours.DayShift{{From: time.Date(2026, 11, 9, 9, 0, 0, 0, ewZone), Until: time.Date(2026, 11, 9, 17, 0, 0, 0, ewZone)}}
	at := time.Date(2026, 11, 9, 17, 5, 0, 0, ewZone)

	peerOut := workhours.Day{Start: start, End: start.AddDate(0, 0, 1), Window: true, Shifts: shift,
		Rows: []workhours.DayRow{{Out: &workhours.DayPunch{At: at, VenueID: partner, Partner: true, Direction: parity.Out}}}}
	if got := suggestions(peerOut, ewA, ewNames); len(got) != 0 {
		t.Errorf("a partner check-out with the own scope venue A suggested %+v, want none", got)
	}

	peer := func(hh int, dir string) store.ListCountablePunchesRow {
		r := ewPunch(ewPerson, partner, hh, 0, dir)
		r.LocationID, r.SiteLocationID = nil, &partner
		return r
	}
	q, wr := dayWorld(permission.ViewAll(), map[uuid.UUID]string{partner: "Partner Kitchen"},
		ewPunch(ewPerson, ewA, 7, 0, "in"), ewPunch(ewPerson, ewA, 8, 0, "out"), peer(17, "out"))
	q.Mode = workhours.DayElsewhere
	listed, _, err := (&Service{}).dayPunches(q, wr, true, ewUnit, true, wr.read.cutoff[ewPerson])
	if err != nil {
		t.Fatal(err)
	}
	if listed.scopedTo != "Partner Kitchen" || listed.scopeVenue != uuid.Nil {
		t.Errorf("elsewhere scoped to the partner: scoped to %q, scope venue %v; want the partner's name and no scope venue", listed.scopedTo, listed.scopeVenue)
	}
	d := workhours.Day{Start: start, End: start.AddDate(0, 0, 1), Window: true, Shifts: shift, Rows: []workhours.DayRow{{Out: &listed.punches[0]}}}
	if got := suggestions(d, listed.scopeVenue, wr.venueName); len(got) != 0 {
		t.Errorf("the partner-scoped elsewhere list suggested %+v, want none", got)
	}

	noVenue := workhours.Day{Start: start, End: start.AddDate(0, 0, 1), Window: true, Shifts: shift,
		Rows: []workhours.DayRow{{Out: &workhours.DayPunch{At: at, Direction: parity.Out}}}}
	if got := suggestions(noVenue, partner, ewNames); len(got) != 0 {
		t.Errorf("a check-out with no venue fell back to the partner venue: %+v", got)
	}
}

// TestDayPunches_TheListIsTheWindowsTwoCutoffs (N4, Kabul 2 on the list): H(D) is 05:00 and H(D+1) 03:00, so the
// Monday's list is the 06:00 check-in and the Tuesday 02:30 check-out; the Monday's 04:30 is Sunday's work day and the
// Tuesday's 03:30 Tuesday's -- a list bucketed by D's cutoff a day later would hold it.
func TestDayPunches_TheListIsTheWindowsTwoCutoffs(t *testing.T) {
	tuesday := func(r store.ListCountablePunchesRow, hh, mm int) store.ListCountablePunchesRow {
		r.OccurredAt = time.Date(2026, 11, 10, hh, mm, 0, 0, ewZone)
		return r
	}
	rows := []store.ListCountablePunchesRow{
		ewPunch(ewPerson, ewA, 4, 30, "out"), ewPunch(ewPerson, ewA, 6, 0, "in"),
		tuesday(ewPunch(ewPerson, ewA, 0, 0, "out"), 2, 30), tuesday(ewPunch(ewPerson, ewA, 0, 0, "in"), 3, 30),
	}
	q, wr := dayWorld(permission.ViewAll(), nil, rows...)
	next := ewMonday.AddDays(1)
	cut := func(d workweek.Date) (time.Duration, bool) {
		if d == next {
			return 3 * time.Hour, true
		}
		return 5 * time.Hour, true
	}
	wr.read.cutoff[ewPerson] = cut
	q.Mode = workhours.DayUnit
	got, _, err := (&Service{}).dayPunches(q, wr, true, ewUnit, true, cut)
	if err != nil {
		t.Fatal(err)
	}
	want := []time.Time{time.Date(2026, 11, 9, 6, 0, 0, 0, ewZone), time.Date(2026, 11, 10, 2, 30, 0, 0, ewZone)}
	if len(got.punches) != len(want) {
		t.Fatalf("listed %d punches, want %d", len(got.punches), len(want))
	}
	for i, p := range got.punches {
		if !p.At.Equal(want[i]) {
			t.Errorf("punch %d at %v, want %v", i, p.At, want[i])
		}
	}
	if _, end, _, ok := window(ewMonday, ewZone, cut); !ok || !end.Equal(time.Date(2026, 11, 10, 3, 0, 0, 0, ewZone)) {
		t.Errorf("PREMISE: the window ends at %v, want Tuesday 03:00", end)
	}
}

// TestSuggestions_StayInsideTheWorkDaysWindow (M17-30's review): the window the reader passes is [Start, End) measured
// from H(D). A 04:00-12:00 slice on a 05:00 day suggests nothing for an 11:00 check-out; when D+1 starts at 03:00
// (End moves an earlier wall clock) a 03:30 slice is D+1's and suggests nothing, while one at 02:30 is D's.
func TestSuggestions_StayInsideTheWorkDaysWindow(t *testing.T) {
	start := time.Date(2026, 11, 9, 5, 0, 0, 0, ewZone)
	slice := func(from, until time.Time) workhours.DayShift { return workhours.DayShift{From: from, Until: until} }
	out := func(at time.Time) []workhours.DayRow {
		return []workhours.DayRow{{Out: &workhours.DayPunch{At: at, VenueID: ewA, Direction: parity.Out}}}
	}
	early := workhours.Day{Start: start, End: start.AddDate(0, 0, 1), Window: true,
		Rows:   out(time.Date(2026, 11, 9, 11, 0, 0, 0, ewZone)),
		Shifts: []workhours.DayShift{slice(time.Date(2026, 11, 9, 4, 0, 0, 0, ewZone), time.Date(2026, 11, 9, 12, 0, 0, 0, ewZone))}}
	if got := suggestions(early, ewA, ewNames); len(got) != 0 {
		t.Errorf("a slice before the day start was suggested: %+v", got)
	}
	short := workhours.Day{Start: start, End: time.Date(2026, 11, 10, 3, 0, 0, 0, ewZone), Window: true,
		Rows:   out(time.Date(2026, 11, 10, 4, 30, 0, 0, ewZone)),
		Shifts: []workhours.DayShift{slice(time.Date(2026, 11, 10, 3, 30, 0, 0, ewZone), time.Date(2026, 11, 10, 4, 0, 0, 0, ewZone))}}
	if got := suggestions(short, ewA, ewNames); len(got) != 0 {
		t.Errorf("a slice after the window's end (D+1 starts at 03:00) was suggested: %+v", got)
	}
	short.Shifts = []workhours.DayShift{slice(time.Date(2026, 11, 10, 2, 30, 0, 0, ewZone), time.Date(2026, 11, 10, 4, 0, 0, 0, ewZone))}
	if got := suggestions(short, ewA, ewNames); len(got) != 1 || !got[0].At.Equal(time.Date(2026, 11, 10, 2, 30, 0, 0, ewZone)) {
		t.Errorf("a 02:30 slice inside the shortened window: %+v", got)
	}
}
