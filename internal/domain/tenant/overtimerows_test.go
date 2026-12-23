package tenant

import (
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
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
// head office's view alone, with no home unit.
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
