package tenant

// card_test.go -- M17-06's pure halves: the panel's name rule against /v1's, the birthday window's days, and the
// directory's counts spelled with the list's own predicates.

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestPanelName_IsNormalisedAndTheAPIsIsNot (HR-REF §1.2.1 (3); M17-06's handover): the panel's add and rename
// title-case every word and every part after a hyphen; /v1's name rule (apiPersonName) stores the name as sent -- its
// contract until Faz F. The difference is pinned here, so neither drifts into the other unnoticed.
func TestPanelName_IsNormalisedAndTheAPIsIsNot(t *testing.T) {
	for _, c := range []struct{ in, panel string }{
		{"  anna   maria  borg ", "Anna Maria Borg"},
		{"JEAN-PIERRE GRECH", "Jean-Pierre Grech"},
		{"ċikku żammit ħaġa", "Ċikku Żammit Ħaġa"},
		{"mcdonald", "Mcdonald"}, // the named cost: one name field, no surname rule
		{"محمد الأمين", "محمد الأمين"},
		{"Chef 🌯 Borg", "Chef 🌯 Borg"},
	} {
		got, err := panelPersonName(c.in)
		if err != nil || got != c.panel {
			t.Errorf("panel %q: %q %v, want %q", c.in, got, err, c.panel)
		}
		api, err := apiPersonName(c.in)
		if err != nil {
			t.Fatalf("api %q: %v", c.in, err)
		}
		if want, _ := personName(CleanName(c.in)); api != want {
			t.Errorf("api %q: %q, want it as sent (%q)", c.in, api, want)
		}
	}
	if api, _ := apiPersonName("JEAN-PIERRE GRECH"); api != "JEAN-PIERRE GRECH" {
		t.Errorf("/v1's name was normalised: %q", api)
	}
}

// TestBirthdayMonthDays: the window is the coming seven days from today, across the year's end, and a 29 February
// birthday is counted on 28 February of a year without one -- never twice, never skipped.
func TestBirthdayMonthDays(t *testing.T) {
	d := func(s string) time.Time { v, _ := time.Parse(time.DateOnly, s); return v }
	for _, c := range []struct {
		today string
		want  []string
	}{
		{"2026-12-28", []string{"12-28", "12-29", "12-30", "12-31", "01-01", "01-02", "01-03"}},
		{"2027-02-25", []string{"02-25", "02-26", "02-27", "02-28", "02-29", "03-01", "03-02", "03-03"}},
		{"2028-02-25", []string{"02-25", "02-26", "02-27", "02-28", "02-29", "03-01", "03-02"}},
	} {
		if got := birthdayMonthDays(d(c.today), birthdayDays); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", c.today, got, c.want)
		}
	}
}

// directoryPredicates is one statement's filter text, from the status predicate to the pay type's, comments
// dropped and whitespace collapsed.
func directoryPredicates(t *testing.T, file, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "db", "queries", file))
	if err != nil {
		t.Fatal(err)
	}
	body, ok := sqlcStatements(string(b))[name]
	if !ok {
		t.Fatalf("%s is not in %s", name, file)
	}
	start := strings.Index(body, "AND (sqlc.narg('status')")
	end := strings.Index(body, "e.default_pay_type))")
	if start < 0 || end < start {
		t.Fatalf("%s: the filter block is not where the list has it", name)
	}
	return strings.Join(strings.Fields(body[start:end+len("e.default_pay_type))")]), " ")
}

// TestDirectoryCounts_ShareTheListsPredicates (M17-06: "sayaçlar süzülmüş kümeden"): the directory's two counts
// carry the list's filter text byte for byte -- status, venue, department, search, employment, registration, pay type
// -- and the list's view predicate; a count that drifted from the list would count a set nobody sees.
func TestDirectoryCounts_ShareTheListsPredicates(t *testing.T) {
	list := directoryPredicates(t, "employees.sql", "ListPanelEmployees")
	for _, name := range []string{"CountDirectory", "CountUpcomingBirthdays"} {
		if got := directoryPredicates(t, "employeecard.sql", name); got != list {
			t.Errorf("%s's filters differ from the list's:\n  %s\n  %s", name, got, list)
		}
	}
	for _, must := range []string{"sqlc.narg('status')", "sqlc.narg('employment_type')", "sqlc.narg('pay_type')", "e.employee_code ILIKE"} {
		if !strings.Contains(list, must) {
			t.Errorf("ANTI-VACUITY: the list's filter block lacks %s", must)
		}
	}
	view := regexp.MustCompile(`\(sqlc\.arg\('scope_all'\)::boolean OR e\.location_id = ANY\(sqlc\.arg\('scope_locations'\)::uuid\[\]\)\)`)
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "db", "queries", "employeecard.sql"))
	if err != nil {
		t.Fatal(err)
	}
	stmts := sqlcStatements(string(b))
	for _, name := range []string{"CountDirectory", "CountUpcomingBirthdays", "GetEmployeeCardInView"} {
		if !view.MatchString(stmts[name]) {
			t.Errorf("%s does not read the request's view", name)
		}
	}
}
