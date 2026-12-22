package grid

import (
	"slices"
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

// The PAGES §D.5 world: a person homed at branch A, viewed on A's grid; branches B and C elsewhere. 2026-11-09 is a
// Monday; the cutoff is 05:00 every day.
var (
	ewZone   = mustZone("Europe/Malta")
	ewA      = uuid.MustParse("0a000000-0000-4000-8000-00000000000a")
	ewB      = uuid.MustParse("0b000000-0000-4000-8000-00000000000b")
	ewC      = uuid.MustParse("0c000000-0000-4000-8000-00000000000c")
	ewPerson = uuid.MustParse("0e000000-0000-4000-8000-0000000000e1")
	ewUnit   = tenant.Unit{LocationID: ewA}
	ewMonday = workweek.DateIn(time.Date(2026, 11, 9, 12, 0, 0, 0, time.UTC), time.UTC)
	ewWeek   = workweek.WeekOf(ewMonday)
	ewNames  = map[uuid.UUID]string{ewA: "Branch A", ewB: "Branch B", ewC: "Branch C"}
)

func mustZone(name string) *time.Location {
	z, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return z
}

// ewPunch is a counted punch of ewPerson on the Monday at hh:mm local, at venue, recorded in or out.
func ewPunch(person, venue uuid.UUID, hh, mm int, dir string) store.ListCountablePunchesRow {
	p, v, d, src := person, venue, dir, "auto"
	return store.ListCountablePunchesRow{ID: uuid.New(), EmployeeID: &p, LocationID: &v, Type: &d, DirectionSource: &src,
		Verdict: "ok", OccurredAt: time.Date(2026, 11, 9, hh, mm, 0, 0, ewZone)}
}

// ewWorld is the person (home or a visitor homed at home) and the read.
func ewWorld(isHome bool, home uuid.UUID, rows ...store.ListCountablePunchesRow) (workhours.GridQuery, workhours.WeekRead, countableRead) {
	cut := func(workweek.Date) (time.Duration, bool) { return 5 * time.Hour, true }
	w := workhours.WeekRead{
		People: []workhours.Person{{EmployeeID: ewPerson, Home: isHome}},
		Homes:  map[uuid.UUID]tenant.UnitAssignment{ewPerson: {EmployeeID: ewPerson, Unit: tenant.Unit{LocationID: home}}},
		Zone:   ewZone,
	}
	return workhours.GridQuery{Unit: ewUnit, Week: ewWeek}, w, countableRead{rows: rows, cutoff: map[uuid.UUID]workweek.CutoffOf{ewPerson: cut}}
}

func TestElsewhere_EW01to05(t *testing.T) {
	tests := []struct {
		name    string
		rows    []store.ListCountablePunchesRow
		want    []workhours.ElsewhereDay
		scoped  int64 // the unit's minutes of the Monday
		payroll int64 // the full run's minutes: scoped + elsewhere (EW-04)
	}{
		{"EW-01 only at another branch", []store.ListCountablePunchesRow{
			ewPunch(ewPerson, ewB, 9, 0, "in"), ewPunch(ewPerson, ewB, 16, 30, "out")},
			[]workhours.ElsewhereDay{{Date: ewMonday, Minutes: 450, Venues: []string{"Branch B"}}}, 0, 450},
		{"EW-02 a split day: only the other branch's part", []store.ListCountablePunchesRow{
			ewPunch(ewPerson, ewA, 9, 0, "in"), ewPunch(ewPerson, ewA, 13, 0, "out"),
			ewPunch(ewPerson, ewB, 14, 0, "in"), ewPunch(ewPerson, ewB, 17, 0, "out")},
			[]workhours.ElsewhereDay{{Date: ewMonday, Minutes: 180, Venues: []string{"Branch B"}}}, 240, 420},
		{"EW-03 (a) nothing elsewhere: the day is omitted", []store.ListCountablePunchesRow{
			ewPunch(ewPerson, ewA, 9, 0, "in"), ewPunch(ewPerson, ewA, 17, 0, "out")}, nil, 480, 480},
		{"EW-04 a pair that starts here and ends elsewhere counts whole elsewhere", []store.ListCountablePunchesRow{
			ewPunch(ewPerson, ewA, 8, 0, "in"), ewPunch(ewPerson, ewB, 17, 0, "out")},
			[]workhours.ElsewhereDay{{Date: ewMonday, Minutes: 540, Venues: []string{"Branch B"}}}, 0, 540},
		{"EW-05 the venue list is distinct and sorted", []store.ListCountablePunchesRow{
			ewPunch(ewPerson, ewC, 8, 0, "in"), ewPunch(ewPerson, ewC, 10, 0, "out"),
			ewPunch(ewPerson, ewB, 11, 0, "in"), ewPunch(ewPerson, ewB, 13, 0, "out"),
			ewPunch(ewPerson, ewC, 14, 0, "in"), ewPunch(ewPerson, ewC, 15, 0, "out")},
			[]workhours.ElsewhereDay{{Date: ewMonday, Minutes: 300, Venues: []string{"Branch B", "Branch C"}}}, 0, 300},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gq, w, read := ewWorld(true, ewA, tc.rows...)
			figs, err := compute(gq, w, read, nil)
			if err != nil {
				t.Fatal(err)
			}
			f := figs[ewPerson]
			got := elsewhereDays(f, ewWeek, ewUnit, ewNames, nil)
			if !slices.EqualFunc(got, tc.want, func(a, b workhours.ElsewhereDay) bool {
				return a.Date == b.Date && a.Minutes == b.Minutes && slices.Equal(a.Venues, b.Venues)
			}) {
				t.Errorf("elsewhere %+v, want %+v", got, tc.want)
			}
			if s := minutesByDay(f.scoped, ewWeek)[0]; s != tc.scoped {
				t.Errorf("the unit's minutes %d, want %d", s, tc.scoped)
			}
			var e int64
			for _, d := range got {
				e += d.Minutes
			}
			if full := minutesByDay(f.full, ewWeek)[0]; full != tc.payroll || tc.scoped+e != tc.payroll {
				t.Errorf("scoped %d + elsewhere %d against the full run's %d, want %d", tc.scoped, e, full, tc.payroll)
			}
		})
	}
}

// TestElsewhere_EW03b_NeverNegative: a unit's day above the full run's (the source's case (b) -- the widening done on one side only)
// is never a negative or a zero box.
func TestElsewhere_EW03b_NeverNegative(t *testing.T) {
	f := figures{
		scoped: parity.Result{Days: []parity.Day{{Date: ewMonday, TotalMinutes: 300}}},
		full:   parity.Result{Days: []parity.Day{{Date: ewMonday, TotalMinutes: 200, Areas: [][16]byte{ewB}}}},
	}
	if got := elsewhereDays(f, ewWeek, ewUnit, ewNames, nil); len(got) != 0 {
		t.Fatalf("elsewhere %+v, want the day omitted", got)
	}
}

// TestElsewhere_APeerVenueTheReadDidNotNameIsElsewhere: a venue neither the business's nor the holding read's is
// "Elsewhere", its minutes still drawn.
func TestElsewhere_APeerVenueTheReadDidNotNameIsElsewhere(t *testing.T) {
	peer := uuid.MustParse("0d000000-0000-4000-8000-00000000000d")
	gq, w, read := ewWorld(true, ewA, ewPunch(ewPerson, peer, 9, 0, "in"), ewPunch(ewPerson, peer, 12, 0, "out"))
	figs, err := compute(gq, w, read, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := elsewhereDays(figs[ewPerson], ewWeek, ewUnit, ewNames, nil)
	if len(got) != 1 || got[0].Minutes != 180 || !slices.Equal(got[0].Venues, []string{elsewhereName}) {
		t.Fatalf("elsewhere %+v, want 180 minutes at %q", got, elsewhereName)
	}
}

// TestCompute_Y2aTheLeaveBitIsAHomeRowsInViewAlone: Q70's flag needs the caller's bit (a record in view); without it
// the punched day carries no flag (Y2a), and a visitor's row never carries one (choice 11).
func TestCompute_Y2aTheLeaveBitIsAHomeRowsInViewAlone(t *testing.T) {
	rows := []store.ListCountablePunchesRow{ewPunch(ewPerson, ewA, 9, 0, "in"), ewPunch(ewPerson, ewA, 17, 0, "out")}
	onMonday := func(_ uuid.UUID, d workweek.Date) bool { return d == ewMonday }
	flag := func(isHome bool, leave func(uuid.UUID, workweek.Date) bool) bool {
		home := ewA
		if !isHome {
			home = ewB
		}
		gq, w, read := ewWorld(isHome, home, rows...)
		figs, err := compute(gq, w, read, leave)
		if err != nil {
			t.Fatal(err)
		}
		days := figs[ewPerson].scoped.Days
		return len(days) == 1 && days[0].LeaveOnPunchedDay
	}
	if !flag(true, onMonday) {
		t.Error("a home row with a record in view: no Q70 flag")
	}
	if flag(true, nil) {
		t.Error("Y2a: a home row with the record out of view carries the flag")
	}
	if flag(false, onMonday) {
		t.Error("a visitor's row carries the Q70 flag")
	}
}

// TestCompute_AVisitorsUnitRunIsTheirPunchesHere: a visitor (homed at B) is in A's grid with their A punches only, and
// has no full run (no elsewhere box).
func TestCompute_AVisitorsUnitRunIsTheirPunchesHere(t *testing.T) {
	gq, w, read := ewWorld(false, ewB,
		ewPunch(ewPerson, ewA, 9, 0, "in"), ewPunch(ewPerson, ewA, 12, 0, "out"),
		ewPunch(ewPerson, ewB, 13, 0, "in"), ewPunch(ewPerson, ewB, 17, 0, "out"))
	figs, err := compute(gq, w, read, nil)
	if err != nil {
		t.Fatal(err)
	}
	f := figs[ewPerson]
	if got := minutesByDay(f.scoped, ewWeek)[0]; got != 180 {
		t.Errorf("the visitor's minutes here %d, want 180", got)
	}
	if len(f.full.Days) != 0 {
		t.Errorf("a visitor has a full run: %+v", f.full.Days)
	}
}

// TestSortRows_TotalThenNameThenID: Kabul 10 -- Total descending, the name, the id; the same order whatever the input's.
func TestSortRows_TotalThenNameThenID(t *testing.T) {
	id := func(b byte) uuid.UUID { var u uuid.UUID; u[15] = b; return u }
	want := []workhours.Row{
		{EmployeeID: id(9), Name: "Zed", Total: 600},
		{EmployeeID: id(3), Name: "Ann", Total: 300},
		{EmployeeID: id(1), Name: "Bob", Total: 300},
		{EmployeeID: id(2), Name: "Bob", Total: 300},
		{EmployeeID: id(5), Name: "Amy", Total: 0},
	}
	for _, perm := range [][]int{{4, 3, 2, 1, 0}, {2, 0, 4, 1, 3}, {3, 2, 1, 0, 4}} {
		rows := make([]workhours.Row, 0, len(want))
		for _, i := range perm {
			rows = append(rows, want[i])
		}
		sortRows(rows)
		for i := range want {
			if rows[i].EmployeeID != want[i].EmployeeID {
				t.Fatalf("from %v: position %d is %s, want %s", perm, i, rows[i].EmployeeID, want[i].EmployeeID)
			}
		}
	}
}

// TestElsewhere_Q99bABranchViewCarriesNoPartnerVenue: Q99 (b) -- the business's own venues only; a branch view
// (!View.All) reads no partner punch (M17-04; GRP-1, 2026-12-09), head office keeps it. Side by side on one read: a
// home person works 3 h at another own branch and 2 h at a partner venue. Head office's box is 300 minutes at both,
// named; the branch's is the own branch's 180 alone. The unit's run is the same in both.
func TestElsewhere_Q99bABranchViewCarriesNoPartnerVenue(t *testing.T) {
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
	box := func(v func(*workhours.GridQuery)) ([]workhours.ElsewhereDay, int64) {
		gq, w, read := ewWorld(true, ewA, rows...)
		v(&gq)
		figs, err := compute(gq, w, read, nil)
		if err != nil {
			t.Fatal(err)
		}
		return elsewhereDays(figs[ewPerson], ewWeek, ewUnit, ewNames, sites), minutesByDay(figs[ewPerson].scoped, ewWeek)[0]
	}
	head, headUnit := box(func(gq *workhours.GridQuery) { gq.View = permission.ViewAll() })
	branch, branchUnit := box(func(gq *workhours.GridQuery) { gq.View = permission.ViewOf(ewA) })
	if len(head) != 1 || head[0].Minutes != 300 || !slices.Equal(head[0].Venues, []string{"Branch B", "Partner Kitchen"}) {
		t.Errorf("head office's box %+v, want 300 minutes at Branch B and the partner venue", head)
	}
	if len(branch) != 1 || branch[0].Minutes != 180 || !slices.Equal(branch[0].Venues, []string{"Branch B"}) {
		t.Errorf("the branch's box %+v, want 180 minutes at Branch B alone", branch)
	}
	if headUnit != 60 || branchUnit != 60 {
		t.Errorf("the unit's minutes %d (head office) and %d (branch), want 60 both", headUnit, branchUnit)
	}
	// The read's half: siteNames reads no holding venue in a branch view (it returns before the transaction is used).
	gq, _, read := ewWorld(true, ewA, rows...)
	gq.View = permission.ViewOf(ewA)
	if got, err := siteNames(t.Context(), nil, gq, read); err != nil || got != nil {
		t.Errorf("a branch view read partner names %v (%v)", got, err)
	}
}

// TestFromSnapshot_Q99bALockedWeekKeepsTheBranchsLiveBox: the snapshot's elsewhere minutes are head office's (partner
// venues included); a branch view keeps its live box and takes the unit's frozen minutes, head office takes both.
func TestFromSnapshot_Q99bALockedWeekKeepsTheBranchsLiveBox(t *testing.T) {
	snap := gridSnapshot{locked: true,
		people: map[uuid.UUID]store.ListWeekLockPeopleRow{ewPerson: {EmployeeID: ewPerson}},
		days:   map[uuid.UUID]map[workweek.Date]store.ListWeekLockDaysRow{ewPerson: {ewMonday: {UnitMinutes: 60, ElsewhereMinutes: 300}}}}
	live := func() workhours.Row {
		return workhours.Row{EmployeeID: ewPerson, Elsewhere: []workhours.ElsewhereDay{{Date: ewMonday, Minutes: 180, Venues: []string{"Branch B"}}}}
	}
	head, branch := live(), live()
	fromSnapshot(&head, snap, ewWeek, true)
	fromSnapshot(&branch, snap, ewWeek, false)
	if head.Cells[0].Minutes != 60 || len(head.Elsewhere) != 1 || head.Elsewhere[0].Minutes != 300 {
		t.Errorf("head office's locked row %+v, want the frozen 60 and 300", head)
	}
	if branch.Cells[0].Minutes != 60 || len(branch.Elsewhere) != 1 || branch.Elsewhere[0].Minutes != 180 {
		t.Errorf("the branch's locked row %+v, want the frozen 60 and its live 180", branch)
	}
}
