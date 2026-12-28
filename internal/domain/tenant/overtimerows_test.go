package tenant

import (
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
)

func otDate(t *testing.T, s string) workweek.Date {
	t.Helper()
	d, err := workweek.ParseDate(s)
	if err != nil {
		t.Fatalf("ParseDate(%q): %v", s, err)
	}
	return d
}

func otMonth(t *testing.T, s string) workweek.Month {
	t.Helper()
	return workweek.MonthOf(otDate(t, s+"-15"))
}

// TestOvertimeRowSet_TheMonthsWeeksDecideTheRows (M17-40 choice 3, Kabul 2): a row is a person employed in a week the
// month owns and in payroll over those weeks' span -- the calendar month is not read. Each case asks June and July 2026
// (June owns 06-01 ... 06-28; 06-29's week is July's; July's last week is 07-27 ... 08-02).
func TestOvertimeRowSet_TheMonthsWeeksDecideTheRows(t *testing.T) {
	venue := uuid.MustParse("00000000-0000-4000-8000-0000000000a1")
	tests := []struct {
		name               string
		hire, termination  string
		active             bool
		wantJune, wantJuly bool
	}{
		{"leaves on 06-30: a June row and a July row (06-29's week is July's)", "2026-01-05", "2026-06-30", false, true, true},
		{"leaves on 06-30 and is not archived yet: the same two rows", "2026-01-05", "2026-06-30", true, true, true},
		{"hired on 08-01: a July row (07-27 ... 08-02 is July's)", "2026-08-01", "", true, false, true},
		{"employed on 06-30 alone: a July row, not a June row (the named deviation)", "2026-06-30", "2026-06-30", false, false, true},
		{"archived with no termination date: never a row", "2026-01-05", "", false, false, false},
		{"leaves mid-June: a June row, not a July row", "2026-01-05", "2026-06-17", false, true, false},
		{"hired and left before June: no row", "2026-01-05", "2026-05-20", false, false, false},
		{"no dates recorded and active: a row of every month", "", "", true, true, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			id := uuid.MustParse("00000000-0000-4000-8000-000000000001")
			var e workweek.Employment
			if tc.hire != "" {
				e.Hire = otDate(t, tc.hire)
			}
			if tc.termination != "" {
				e.Termination = otDate(t, tc.termination)
			}
			cands := []overtimeCandidate{{id: id, name: "Ayse", active: tc.active, employment: e}}
			units := map[uuid.UUID]UnitAssignment{id: {EmployeeID: id, Unit: Unit{LocationID: venue}}}
			for _, m := range []struct {
				month string
				want  bool
			}{{"2026-06", tc.wantJune}, {"2026-07", tc.wantJuly}} {
				got := overtimeRowSet(cands, units, nil, otMonth(t, m.month), permission.ViewAll())
				if (len(got) == 1) != m.want {
					t.Errorf("%s: %d row(s), want a row: %v", m.month, len(got), m.want)
				}
			}
		})
	}
}

// TestOvertimeRowSet_TheHomeUnitAndTheView (choices 2 and 4, Kabul 2's last line, Kabul 3, Kabul 4's first two lines):
// the home unit is the row in force on the month's last calendar day -- M17-08's named cost: a move effective 06-29
// carries all of June -- and a row is the view's when that unit's venue is in it. A person with no unit row is a row of
// head office's view alone, with no home unit. M17-43 lifts M17-40 choice 4's named cost (Kabul 12): a /v1 placement now
// writes the person's first unit row (source 'api', 00167), and the resolver reads it as it reads any row -- the
// "mover" and "stayer" rows below carry no source, because no reader of the unit history looks at it.
func TestOvertimeRowSet_TheHomeUnitAndTheView(t *testing.T) {
	a := uuid.MustParse("00000000-0000-4000-8000-0000000000a1")
	b := uuid.MustParse("00000000-0000-4000-8000-0000000000b1")
	mover := uuid.MustParse("00000000-0000-4000-8000-000000000001")
	stayer := uuid.MustParse("00000000-0000-4000-8000-000000000002")
	unitless := uuid.MustParse("00000000-0000-4000-8000-000000000003")
	june := otMonth(t, "2026-06")
	created := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	history := []UnitAssignment{
		{ID: uuid.New(), EmployeeID: mover, Unit: Unit{LocationID: a}, EffectiveFrom: otDate(t, "2026-01-05"), CreatedAt: created},
		// The move's Monday is 06-29: July's first week, and June's last calendar day is in it.
		{ID: uuid.New(), EmployeeID: mover, Unit: Unit{LocationID: b}, EffectiveFrom: otDate(t, "2026-06-29"), CreatedAt: created},
		{ID: uuid.New(), EmployeeID: stayer, Unit: Unit{LocationID: a}, EffectiveFrom: otDate(t, "2026-01-05"), CreatedAt: created},
	}
	units := ResolveUnits(history, june.Last())
	names := map[uuid.UUID]string{Unit{LocationID: a}.Key(): "St Julians", Unit{LocationID: b}.Key(): "Sliema"}
	cands := []overtimeCandidate{
		{id: mover, name: "Mover", active: true},
		{id: stayer, name: "Stayer", active: true},
		{id: unitless, name: "Unitless", active: true},
	}
	rows := func(view permission.View) map[uuid.UUID]OvertimeRow {
		out := map[uuid.UUID]OvertimeRow{}
		for _, r := range overtimeRowSet(cands, units, names, june, view) {
			out[r.EmployeeID] = r
		}
		return out
	}

	all := rows(permission.ViewAll())
	if len(all) != 3 {
		t.Fatalf("head office: %d rows, want 3: %v", len(all), all)
	}
	if r := all[mover]; !r.HasHome || r.Home.LocationID != b || r.HomeName != "Sliema" {
		t.Errorf("the mover's June home is %+v, want Sliema (the row in force on 06-30)", r)
	}
	if r := all[unitless]; r.HasHome || r.HomeName != "" {
		t.Errorf("the unit-less person has a home unit in head office's view: %+v", r)
	}

	branchA := rows(permission.ViewOf(a))
	if _, ok := branchA[stayer]; !ok || len(branchA) != 1 {
		t.Errorf("St Julians' view: %v, want the stayer alone (the mover's June is Sliema's, the unit-less person is no branch's)", branchA)
	}
	branchB := rows(permission.ViewOf(b))
	if _, ok := branchB[mover]; !ok || len(branchB) != 1 {
		t.Errorf("Sliema's view: %v, want the mover alone", branchB)
	}
	if got := overtimeRowSet(cands, units, names, june, permission.View{}); got != nil {
		t.Errorf("an empty view drew %d row(s), want none", len(got))
	}
}

// TestOvertimeRowSet_ByNameThenID: the set's order is the name, then the id's bytes, whatever order the statement gave.
func TestOvertimeRowSet_ByNameThenID(t *testing.T) {
	venue := uuid.MustParse("00000000-0000-4000-8000-0000000000a1")
	ids := []uuid.UUID{
		uuid.MustParse("00000000-0000-4000-8000-000000000003"),
		uuid.MustParse("00000000-0000-4000-8000-000000000001"),
		uuid.MustParse("00000000-0000-4000-8000-000000000002"),
	}
	cands := []overtimeCandidate{{id: ids[0], name: "Borg", active: true}, {id: ids[1], name: "Zammit", active: true}, {id: ids[2], name: "Borg", active: true}}
	units := map[uuid.UUID]UnitAssignment{}
	for _, id := range ids {
		units[id] = UnitAssignment{EmployeeID: id, Unit: Unit{LocationID: venue}}
	}
	var got []uuid.UUID
	for _, r := range overtimeRowSet(cands, units, nil, otMonth(t, "2026-06"), permission.ViewAll()) {
		got = append(got, r.EmployeeID)
	}
	if want := []uuid.UUID{ids[2], ids[0], ids[1]}; !slices.Equal(got, want) {
		t.Errorf("order %v, want %v (Borg ...02, Borg ...03, Zammit)", got, want)
	}
}

// TestOvertimeGapsOf_TheCardFieldsOnTheMonthsLastDay (choice 12, T18 (a)): a gap is a pay period missing on the day, an
// employment type not set, or monthly pay on the day with 0 contract hours; hourly or daily pay on 0 hours is no gap,
// and a period that ended before the day -- or starts after it -- is no pay type then.
func TestOvertimeGapsOf_TheCardFieldsOnTheMonthsLastDay(t *testing.T) {
	day := otDate(t, "2026-06-30")
	pg := func(s string) pgtype.Date {
		if s == "" {
			return pgtype.Date{}
		}
		return pgtype.Date{Time: time.Date(otDate(t, s).Year, time.Month(otDate(t, s).Month), otDate(t, s).Day, 0, 0, 0, 0, time.UTC), Valid: true}
	}
	full := "full_time"
	person := func(kind *string, hours string) store.ListOvertimePeopleRow {
		return store.ListOvertimePeopleRow{ID: uuid.New(), EmploymentType: kind, FixedHours: hours, StandardHoursPerDay: "8.00"}
	}
	period := func(pay, from, through string) store.ListOvertimePayPeriodsRow {
		return store.ListOvertimePayPeriodsRow{ID: uuid.New(), PayType: pay, StartDate: pg(from), EndDate: pg(through), CreatedAt: time.Unix(0, 0)}
	}
	tests := []struct {
		name    string
		p       store.ListOvertimePeopleRow
		periods []store.ListOvertimePayPeriodsRow
		want    OvertimeGaps
	}{
		{"complete", person(&full, "40.00"), []store.ListOvertimePayPeriodsRow{period("monthly", "2026-01-01", "")}, OvertimeGaps{}},
		{"monthly on 0 hours", person(&full, "0.00"), []store.ListOvertimePayPeriodsRow{period("monthly", "2026-01-01", "")}, OvertimeGaps{NoContractHours: true}},
		{"hourly on 0 hours", person(&full, "0.00"), []store.ListOvertimePayPeriodsRow{period("hourly", "2026-01-01", "")}, OvertimeGaps{}},
		{"daily on 0 hours", person(&full, "0"), []store.ListOvertimePayPeriodsRow{period("daily", "2026-01-01", "")}, OvertimeGaps{}},
		{"no employment type", person(nil, "40.00"), []store.ListOvertimePayPeriodsRow{period("monthly", "2026-01-01", "")}, OvertimeGaps{NoEmploymentType: true}},
		{"no pay period", person(&full, "40.00"), nil, OvertimeGaps{NoPayType: true}},
		{"the period ended before the day", person(&full, "0.00"), []store.ListOvertimePayPeriodsRow{period("monthly", "2026-01-01", "2026-06-29")}, OvertimeGaps{NoPayType: true}},
		{"the period starts after the day", person(&full, "40.00"), []store.ListOvertimePayPeriodsRow{period("monthly", "2026-07-01", "")}, OvertimeGaps{NoPayType: true}},
		{"hourly then monthly on the day", person(&full, "0.00"), []store.ListOvertimePayPeriodsRow{
			period("hourly", "2026-01-01", "2026-06-14"), period("monthly", "2026-06-15", "")}, OvertimeGaps{NoContractHours: true}},
		{"everything missing", person(nil, "0.00"), nil, OvertimeGaps{NoPayType: true, NoEmploymentType: true}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := overtimeGapsOf(tc.p, tc.periods, day)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("gaps %+v, want %+v", got, tc.want)
			}
			if got.Any() != (tc.want != OvertimeGaps{}) {
				t.Errorf("Any() is %v for %+v", got.Any(), got)
			}
		})
	}
	if _, err := overtimeGapsOf(person(&full, "forty"), []store.ListOvertimePayPeriodsRow{period("monthly", "2026-01-01", "")}, day); err == nil {
		t.Error("unreadable contract hours on monthly pay are not an error")
	}
}

// TestCardOpensIn_IsTheCardStatementsPredicate: head office opens every card, a person with no profile venue included;
// a branch opens a card only when the profile venue is one of its venues; an empty view opens none.
func TestCardOpensIn_IsTheCardStatementsPredicate(t *testing.T) {
	a, b := uuid.New(), uuid.New()
	tests := []struct {
		name    string
		view    permission.View
		profile *uuid.UUID
		want    bool
	}{
		{"head office, a venue", permission.ViewAll(), &a, true},
		{"head office, no venue", permission.ViewAll(), nil, true},
		{"the branch of the venue", permission.ViewOf(a), &a, true},
		{"another branch", permission.ViewOf(b), &a, false},
		{"a branch, no venue", permission.ViewOf(a), nil, false},
		{"an empty view", permission.View{}, &a, false},
	}
	for _, tc := range tests {
		if got := CardOpensIn(tc.view, tc.profile); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestOvertimeVenueOf_NamesOwnAndPartnerVenues (choice 10): an own venue by the unit list's name -- in a branch's view
// only when the view shows it, otherwise "another branch" with no id --; a partner venue by the holding's read,
// "Elsewhere" when that read has no row for it (or was cut short: sites nil); a row with neither id is no venue.
func TestOvertimeVenueOf_NamesOwnAndPartnerVenues(t *testing.T) {
	own, other, site, unknown := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	names := map[uuid.UUID]string{own: "St Julians", other: "Sliema"}
	sites := map[uuid.UUID]db.HoldingSiteLocation{site: {LocationID: site, Name: "Partner Bay"}}
	tests := []struct {
		name  string
		row   store.ListOvertimeRowVenuesRow
		sites map[uuid.UUID]db.HoldingSiteLocation
		view  permission.View
		want  OvertimeVenue
		ok    bool
	}{
		{"own", store.ListOvertimeRowVenuesRow{LocationID: &own}, sites, permission.ViewAll(), OvertimeVenue{LocationID: own, Name: "St Julians"}, true},
		{"own, in the branch's view", store.ListOvertimeRowVenuesRow{LocationID: &own}, nil, permission.ViewOf(own), OvertimeVenue{LocationID: own, Name: "St Julians"}, true},
		{"own, outside the branch's view", store.ListOvertimeRowVenuesRow{LocationID: &other}, nil, permission.ViewOf(own), OvertimeVenue{Name: "another branch", Outside: true, Generic: true}, true},
		{"partner, named", store.ListOvertimeRowVenuesRow{SiteLocationID: &site}, sites, permission.ViewAll(), OvertimeVenue{LocationID: site, Name: "Partner Bay", Partner: true}, true},
		{"partner, not in the read", store.ListOvertimeRowVenuesRow{SiteLocationID: &unknown}, sites, permission.ViewAll(), OvertimeVenue{LocationID: unknown, Name: "Elsewhere", Partner: true, Generic: true}, true},
		{"partner, read cut short", store.ListOvertimeRowVenuesRow{SiteLocationID: &site}, nil, permission.ViewAll(), OvertimeVenue{LocationID: site, Name: "Elsewhere", Partner: true, Generic: true}, true},
		{"neither", store.ListOvertimeRowVenuesRow{}, sites, permission.ViewAll(), OvertimeVenue{}, false},
	}
	for _, tc := range tests {
		got, ok := overtimeVenueOf(tc.row, names, tc.sites, tc.view)
		if got != tc.want || ok != tc.ok {
			t.Errorf("%s: %+v %v, want %+v %v", tc.name, got, ok, tc.want, tc.ok)
		}
	}
}

// TestOvertimeWorkedWith_FoldsTheVenuesOutsideTheView (choice 10, coordinator's decision 2026-12-24): every venue
// outside a branch's view is one entry, so two read as one; own and partner venues are each their own.
func TestOvertimeWorkedWith_FoldsTheVenuesOutsideTheView(t *testing.T) {
	outside := OvertimeVenue{Name: overtimeAnotherBranch, Outside: true, Generic: true}
	own := OvertimeVenue{LocationID: uuid.New(), Name: "St Julians"}
	var one, two []OvertimeVenue
	for _, v := range []OvertimeVenue{own, outside} {
		one = overtimeWorkedWith(one, v)
	}
	for _, v := range []OvertimeVenue{outside, own, outside} {
		two = overtimeWorkedWith(two, v)
	}
	if len(one) != 2 || len(two) != 2 {
		t.Errorf("one venue outside the view gives %v, two give %v; want two entries each", one, two)
	}
	a, b := own, own
	a.LocationID, b.LocationID = uuid.New(), uuid.New()
	if got := overtimeWorkedWith(overtimeWorkedWith(nil, a), b); len(got) != 2 {
		t.Errorf("two own venues of one name fold: %v", got)
	}
}
