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
// suggestion at 09:00 at the check-out's venue; a night slice that crosses midnight is measured on the same line; a
// partner venue's check-out takes the modal's scope venue, and with none it is no suggestion.
func TestSuggestions_AreMeasuredFromTheWorkDaysStart(t *testing.T) {
	start := time.Date(2026, 11, 9, 5, 0, 0, 0, ewZone)
	slice := func(from, until time.Time) workhours.DayShift { return workhours.DayShift{From: from, Until: until} }
	out := func(at time.Time, venue uuid.UUID, partner bool) workhours.DayRow {
		return workhours.DayRow{Out: &workhours.DayPunch{At: at, VenueID: venue, Partner: partner, Direction: parity.Out}}
	}
	day := workhours.Day{Start: start, Window: true,
		Rows:   []workhours.DayRow{out(time.Date(2026, 11, 9, 17, 5, 0, 0, ewZone), ewB, false)},
		Shifts: []workhours.DayShift{slice(time.Date(2026, 11, 9, 9, 0, 0, 0, ewZone), time.Date(2026, 11, 9, 17, 0, 0, 0, ewZone))}}
	got := suggestions(day, ewA)
	if len(got) != 1 || got[0].Row != 0 || got[0].VenueID != ewB || !got[0].At.Equal(time.Date(2026, 11, 9, 9, 0, 0, 0, ewZone)) {
		t.Errorf("suggestions %+v, want 09:00 at B for row 0", got)
	}

	night := workhours.Day{Start: start, Window: true,
		Rows:   []workhours.DayRow{out(time.Date(2026, 11, 10, 2, 30, 0, 0, ewZone), ewA, false)},
		Shifts: []workhours.DayShift{slice(time.Date(2026, 11, 9, 18, 0, 0, 0, ewZone), time.Date(2026, 11, 10, 2, 0, 0, 0, ewZone))}}
	if got := suggestions(night, ewA); len(got) != 1 || !got[0].At.Equal(time.Date(2026, 11, 9, 18, 0, 0, 0, ewZone)) {
		t.Errorf("night suggestions %+v, want 18:00", got)
	}

	peer := day
	peer.Rows = []workhours.DayRow{out(time.Date(2026, 11, 9, 17, 5, 0, 0, ewZone), ewC, true)}
	if got := suggestions(peer, ewA); len(got) != 1 || got[0].VenueID != ewA {
		t.Errorf("a partner check-out's suggestion %+v, want the scope venue A", got)
	}
	if got := suggestions(peer, uuid.Nil); len(got) != 0 {
		t.Errorf("a partner check-out with no scope venue suggested %+v", got)
	}
	both := day
	both.Rows = []workhours.DayRow{{In: &workhours.DayPunch{At: start}, Out: day.Rows[0].Out}}
	if got := suggestions(both, ewA); len(got) != 0 {
		t.Errorf("a pair with its check-in suggested %+v", got)
	}
}
