package workweek

import (
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	// The zones the tests name (Europe/Malta, and four zones whose clocks change at midnight) must load on a
	// host without a zoneinfo directory too. A test import: the package itself links no zone database.
	_ "time/tzdata"
)

// day is a test row's date; a malformed literal is a broken test, not a case.
func day(s string) Date {
	d, err := ParseDate(s)
	if err != nil {
		panic("test date " + s + ": " + err.Error())
	}
	return d
}

// instant is a test row's RFC 3339 instant.
func instant(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic("test instant " + s + ": " + err.Error())
	}
	return t
}

func zone(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatalf("load %s: %v", name, err)
	}
	return loc
}

// TestWorkweek_LinksOnlyTheStandardLibrary measures the package's purity with the toolchain's own listing
// (M17-09's acceptance: no database, no HTTP -- `go list -deps`): every package in its closure is the
// standard library's, and none of them is database/sql, net, net/http or os/exec. The panel's ledger, where
// Date used to live, fails the same check (it links pgx) -- which is why Date moved here.
//
// POSITIVE CONTROL: internal/db's closure holds pgx, so the check can see a driver.
func TestWorkweek_LinksOnlyTheStandardLibrary(t *testing.T) {
	const module = "github.com/atknatk/tappa/internal/"
	list := func(pkg string) [][2]string {
		t.Helper()
		cmd := exec.Command("go", "list", "-deps", "-f", "{{.ImportPath}}|{{.Standard}}", pkg)
		cmd.Env = append(os.Environ(), "GOFLAGS=")
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("go list -deps %s: %v", pkg, err)
		}
		var deps [][2]string
		for _, line := range strings.Fields(string(out)) {
			path, std, ok := strings.Cut(line, "|")
			if !ok {
				t.Fatalf("go list printed %q", line)
			}
			deps = append(deps, [2]string{path, std})
		}
		return deps
	}
	findings := func(self string, deps [][2]string) []string {
		var bad []string
		for _, d := range deps {
			switch {
			case d[0] == self:
			case d[1] != "true":
				bad = append(bad, d[0]+" (not the standard library)")
			case slices.Contains([]string{"database/sql", "database/sql/driver", "net", "net/http", "os/exec"}, d[0]):
				bad = append(bad, d[0]+" (a database or network package)")
			}
		}
		return bad
	}

	control := findings(module+"db", list(module+"db"))
	if !slices.ContainsFunc(control, func(s string) bool { return strings.Contains(s, "jackc/pgx") }) {
		t.Fatalf("POSITIVE CONTROL FAILED: internal/db's closure shows no pgx (%d findings); the check is blind", len(control))
	}
	self := module + "domain/workweek"
	deps := list(self)
	if len(deps) < 5 {
		t.Fatalf("the closure of %s has %d packages; the listing has gone blind", self, len(deps))
	}
	if bad := findings(self, deps); len(bad) > 0 {
		t.Errorf("%s must link the standard library only; it links %v", self, bad)
	}
}

// TestDate_AgreesWithTheGregorianCalendar checks the day-number arithmetic against the time package as an
// ORACLE (noon UTC, in this test only) for every day from 1600 to 2400: the weekday, the next day, and the
// round trip. The arithmetic itself never builds a time.Time.
func TestDate_AgreesWithTheGregorianCalendar(t *testing.T) {
	if n := (Date{Year: 1970, Month: time.January, Day: 1}).number(); n != 0 {
		t.Fatalf("1970-01-01 is day %d, want 0", n)
	}
	oracle := time.Date(1600, time.January, 1, 12, 0, 0, 0, time.UTC)
	end := time.Date(2400, time.December, 31, 12, 0, 0, 0, time.UTC)
	d := Date{Year: 1600, Month: time.January, Day: 1}
	days := 0
	for ; !oracle.After(end); oracle = oracle.AddDate(0, 0, 1) {
		y, m, dd := oracle.Date()
		want := Date{Year: y, Month: m, Day: dd}
		if d != want {
			t.Fatalf("after %d days the arithmetic says %s, the calendar %s", days, d, want)
		}
		if !d.Valid() {
			t.Fatalf("%s is not Valid", d)
		}
		if d.Weekday() != oracle.Weekday() {
			t.Fatalf("%s is a %s, the arithmetic says %s", d, oracle.Weekday(), d.Weekday())
		}
		if back := fromNumber(d.number()); back != d {
			t.Fatalf("%s -> %d -> %s", d, d.number(), back)
		}
		d = d.AddDays(1)
		days++
	}
	if days != 292560 {
		t.Fatalf("walked %d days, want 292560 (801 Gregorian years)", days)
	}
}

func TestDate_ArithmeticNormalisesAndCompares(t *testing.T) {
	tests := []struct {
		name string
		in   Date
		add  int
		want string
	}{
		{"a day past the month's end carries", Date{Year: 2026, Month: time.January, Day: 32}, 0, "2026-02-01"},
		{"month 13 is next January", Date{Year: 2026, Month: 13, Day: 1}, 0, "2027-01-01"},
		{"month 0 is last December", Date{Year: 2026, Month: 0, Day: 1}, 0, "2025-12-01"},
		{"month -13 is November two years back", Date{Year: 2026, Month: -13, Day: 1}, 0, "2024-11-01"},
		{"day 0 is the last day of the month before, leap year", Date{Year: 2024, Month: time.March, Day: 0}, 0, "2024-02-29"},
		{"day 0 is the last day of the month before", Date{Year: 2026, Month: time.March, Day: 0}, 0, "2026-02-28"},
		{"backwards across a year", day("2026-01-01"), -1, "2025-12-31"},
		{"forwards across a leap day", day("2028-02-28"), 2, "2028-03-01"},
		{"a 400-year leap year", day("2000-02-28"), 1, "2000-02-29"},
		{"a 100-year common year", day("2100-02-28"), 1, "2100-03-01"},
		{"before the common era stays arithmetic", Date{Year: -1, Month: time.December, Day: 31}, 1, "0000-01-01"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.in.AddDays(tc.add).String(); got != tc.want {
				t.Errorf("%v + %d days = %s, want %s", tc.in, tc.add, got, tc.want)
			}
		})
	}

	a, b := day("2026-06-14"), day("2026-06-15")
	if !a.Before(b) || a.After(b) || !b.After(a) || b.Before(a) || a.Compare(b) != -1 || b.Compare(a) != 1 {
		t.Error("2026-06-14 is not before 2026-06-15")
	}
	if a.Compare(a) != 0 || a.Before(a) || a.After(a) {
		t.Error("a day is not the same day as itself")
	}
	if (Date{Year: 2026, Month: time.May, Day: 32}).Compare(day("2026-06-01")) != 0 {
		t.Error("the 32nd of May and the 1st of June are not the same day")
	}
	if (Date{}).String() != "" || !(Date{}).Zero() || day("2026-06-15").Zero() || (Date{}).Valid() {
		t.Error("the zero Date is not 'no day'")
	}
}

func TestParseDate(t *testing.T) {
	for _, s := range []string{"2026-06-15", "2024-02-29", "0001-01-01", "9999-12-31"} {
		d, err := ParseDate(s)
		if err != nil || d.String() != s {
			t.Errorf("ParseDate(%q) = %v, %v", s, d, err)
		}
	}
	for _, s := range []string{
		"", "2026-6-15", "2026-06-5", "2026-02-30", "2025-02-29", "2026-04-31", "0000-01-01", "2026-13-01",
		"2026-00-10", "2026-01-00", "+026-01-01", "-026-01-01", "2026/01/01", " 2026-01-01", "2026-01-01 ",
		"2026-01-1a", "2026-0x-01", "20260101", "2026-01-01T00:00:00Z",
	} {
		d, err := ParseDate(s)
		if !errors.Is(err, ErrNotADate) || d != (Date{}) {
			t.Errorf("ParseDate(%q) = %v, %v; want ErrNotADate", s, d, err)
			continue
		}
		// A refusal never echoes the input: a date can be a birth date (CLAUDE.md §7).
		if s != "" && strings.Contains(err.Error(), s) {
			t.Errorf("ParseDate(%q)'s error carries the input: %q", s, err)
		}
	}
}

func TestRange(t *testing.T) {
	july := Range{From: day("2026-07-01"), Through: day("2026-07-31")}
	if july.Days() != 31 || !july.Contains(day("2026-07-01")) || !july.Contains(day("2026-07-31")) ||
		july.Contains(day("2026-06-30")) || july.Contains(day("2026-08-01")) {
		t.Errorf("July 2026 as a Range: %d days, ends wrong", july.Days())
	}
	one := Range{From: day("2026-07-01"), Through: day("2026-07-01")}
	reversed := Range{From: day("2026-07-02"), Through: day("2026-07-01")}
	if one.Days() != 1 || reversed.Days() != 0 || reversed.Contains(day("2026-07-01")) || reversed.Contains(day("2026-07-02")) {
		t.Errorf("one-day range %d days, reversed range %d days", one.Days(), reversed.Days())
	}
	open := Range{From: day("2026-07-01")}
	if (Range{}).Days() != 0 || (Range{}).Contains(Date{}) || open.Days() != 0 || open.Contains(day("2026-07-01")) {
		t.Error("a range with a zero end holds a day")
	}
}
