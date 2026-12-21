package leaverules

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/atknatk/tappa/internal/domain/workweek"
)

// day is a test row's date; a malformed literal is a broken test, not a case.
func day(s string) workweek.Date {
	d, err := workweek.ParseDate(s)
	if err != nil {
		panic("test date " + s + ": " + err.Error())
	}
	return d
}

// run is n consecutive days from from.
func run(from string, n int) []workweek.Date {
	start := day(from)
	out := make([]workweek.Date, 0, n)
	for i := range n {
		out = append(out, start.AddDays(i))
	}
	return out
}

// rec is a one-code record of a test row.
func rec(code Code, status Status, from, through string) Record {
	return Record{Code: code, From: day(from), Through: day(through), Status: status}
}

// dates reads a test row's list of dates.
func dates(ss ...string) []workweek.Date {
	out := make([]workweek.Date, 0, len(ss))
	for _, s := range ss {
		out = append(out, day(s))
	}
	return out
}

var (
	sickLimit      = PresetTypes().Config(Sick).Limit()
	maternityLimit = PresetTypes().Config(Maternity).Limit()
)

// TestLeaverules_LinksOnlyTheStandardLibraryAndWorkweek measures the package's purity with the toolchain's own
// listing, in the form of TestShiftplan_LinksOnlyTheStandardLibraryAndWorkweek (M17-21 choice 1: no database,
// no HTTP, no tenant, shiftplan or store package -- `go list -deps`): every package in its closure is the
// standard library's or internal/domain/workweek, and none of them is database/sql, net, net/http or os/exec.
//
// POSITIVE CONTROLS: internal/db's closure holds pgx, so the check can see a driver; net/http's and
// database/sql's own closures are flagged by name, so the forbidden list is read; and this package's closure
// holds workweek, so the listing sees the module's own packages.
func TestLeaverules_LinksOnlyTheStandardLibraryAndWorkweek(t *testing.T) {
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
	allowed := module + "domain/workweek"
	findings := func(self string, deps [][2]string) []string {
		var bad []string
		for _, d := range deps {
			switch {
			case d[0] == self, d[0] == allowed:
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
	for _, pkg := range []string{"net/http", "database/sql"} {
		if bad := findings("", list(pkg)); !slices.Contains(bad, pkg+" (a database or network package)") {
			t.Fatalf("POSITIVE CONTROL FAILED: %s's own closure is not flagged as %s (%v); the forbidden list is blind", pkg, pkg, bad)
		}
	}
	self := module + "domain/leaverules"
	deps := list(self)
	if !slices.ContainsFunc(deps, func(d [2]string) bool { return d[0] == allowed }) {
		t.Fatalf("POSITIVE CONTROL FAILED: the closure of %s does not show %s; the listing has gone blind", self, allowed)
	}
	if len(deps) < 5 {
		t.Fatalf("the closure of %s has %d packages; the listing has gone blind", self, len(deps))
	}
	if bad := findings(self, deps); len(bad) > 0 {
		t.Errorf("%s must link the standard library and workweek only; it links %v", self, bad)
	}
}

// TestLeaverules_HasNoFloat reads the package's own source (CLAUDE.md §6: no float for days and hours): no
// float32 or float64 named anywhere, no floating-point literal, no import of math or math/big, and no strconv
// function with Float in its name -- the last two are how a float enters without being named. Easter is
// integer arithmetic; days are counted, not divided.
//
// POSITIVE CONTROL: the same reader finds all of them in a snippet that has them.
func TestLeaverules_HasNoFloat(t *testing.T) {
	floats := func(f *ast.File) []string {
		var found []string
		ast.Inspect(f, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.Ident:
				if x.Name == "float32" || x.Name == "float64" {
					found = append(found, x.Name)
				}
			case *ast.BasicLit:
				if x.Kind == token.FLOAT {
					found = append(found, x.Value)
				}
			case *ast.ImportSpec:
				if path := strings.Trim(x.Path.Value, `"`); path == "math" || path == "math/big" {
					found = append(found, "import "+path)
				}
			case *ast.SelectorExpr:
				if pkg, ok := x.X.(*ast.Ident); ok && pkg.Name == "strconv" && strings.Contains(x.Sel.Name, "Float") {
					found = append(found, "strconv."+x.Sel.Name)
				}
			}
			return true
		})
		return found
	}

	fset := token.NewFileSet()
	const snippet = `package p

import (
	"math"
	"strconv"
)

var x float64 = 1.5
var y, _ = strconv.ParseFloat("1", 64)
var z = strconv.FormatFloat
var w = math.MaxInt64
`
	probe, err := parser.ParseFile(fset, "probe.go", snippet, 0)
	if err != nil {
		t.Fatal(err)
	}
	got := floats(probe)
	slices.Sort(got)
	if want := []string{"1.5", "float64", "import math", "strconv.FormatFloat", "strconv.ParseFloat"}; !slices.Equal(got, want) {
		t.Fatalf("POSITIVE CONTROL FAILED: the reader found %v in the snippet; want %v", got, want)
	}

	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	read := 0
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || filepath.Ext(name) != ".go" || strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		read++
		if got := floats(f); len(got) > 0 {
			t.Errorf("%s uses a float: %v", name, got)
		}
	}
	if read < 6 {
		t.Fatalf("read %d source files; the scan has gone blind", read)
	}
}

func TestCodes_TheClosedSetAndItsClasses(t *testing.T) {
	if got, want := Codes(), []Code{WeeklyOff, DayOff, Annual, Unpaid, Sick, Maternity}; !slices.Equal(got, want) {
		t.Fatalf("Codes() = %v; want %v (the day dialog's order, and the materialiser's write order)", got, want)
	}
	mine := Codes()
	mine[0] = "x"
	if Codes()[0] != WeeklyOff {
		t.Fatal("Codes() hands out the package's own array")
	}
	tests := []struct {
		code   Code
		class  Class
		period Period
	}{
		{WeeklyOff, Rest, NoLimit},
		{DayOff, Rest, NoLimit},
		{Annual, PaidLeave, NoLimit},
		{Unpaid, UnpaidLeave, NoLimit},
		{Sick, PaidLeave, CalendarYear},
		{Maternity, PaidLeave, Episode},
	}
	for _, tt := range tests {
		t.Run(string(tt.code), func(t *testing.T) {
			if !tt.code.Valid() {
				t.Errorf("%s is not Valid", tt.code)
			}
			if class, ok := ClassOf(tt.code); !ok || class != tt.class {
				t.Errorf("ClassOf(%s) = %v, %v; want %v, true", tt.code, class, ok, tt.class)
			}
			if got := PeriodOf(tt.code); got != tt.period {
				t.Errorf("PeriodOf(%s) = %v; want %v", tt.code, got, tt.period)
			}
		})
	}
	for _, c := range []Code{"", "other", "paternity", "Sick"} {
		if c.Valid() {
			t.Errorf("%q is Valid", c)
		}
		if _, ok := ClassOf(c); ok {
			t.Errorf("ClassOf(%q) is ok", c)
		}
		if PeriodOf(c) != 0 {
			t.Errorf("PeriodOf(%q) = %v; want 0", c, PeriodOf(c))
		}
	}
}

func TestMarked_TheSideAndThePunchedDays(t *testing.T) {
	records := []Record{
		rec(Sick, Planned, "2026-03-02", "2026-03-02"),
		rec(Sick, Pending, "2026-03-03", "2026-03-04"),
		rec(Sick, Approved, "2026-03-04", "2026-03-05"), // overlaps the pending record on 03-04: counted once
		rec(Annual, Approved, "2026-03-06", "2026-03-06"),
		{Code: Sick, From: day("2026-03-09"), Through: day("2026-03-09")}, // no status: never live
		rec(Sick, Approved, "2026-03-12", "2026-03-10"),                   // reversed: no day
	}
	if got, want := Marked(Sick, Planning, records, nil), dates("2026-03-02", "2026-03-03", "2026-03-04", "2026-03-05"); !slices.Equal(got, want) {
		t.Errorf("planning side = %v; want %v (planned, pending and approved)", got, want)
	}
	if got, want := Marked(Sick, Actual, records, nil), dates("2026-03-03", "2026-03-04", "2026-03-05"); !slices.Equal(got, want) {
		t.Errorf("actual side = %v; want %v (no planned label)", got, want)
	}
	if got, want := Marked(Sick, Actual, records, dates("2026-03-04", "2026-03-20")), dates("2026-03-03", "2026-03-05"); !slices.Equal(got, want) {
		t.Errorf("with a punch on 03-04 = %v; want %v (Q92 (a): the punched day enters no counter)", got, want)
	}
	if got := Marked(Maternity, Planning, records, nil); len(got) != 0 {
		t.Errorf("maternity = %v; want none", got)
	}
}

func TestActiveOn(t *testing.T) {
	records := []Record{
		rec(Annual, Planned, "2026-05-04", "2026-05-04"),
		rec(Sick, Approved, "2026-05-06", "2026-05-08"),
		{Code: Unpaid, From: day("2026-05-11"), Through: day("2026-05-11")}, // not live
	}
	for _, tt := range []struct {
		day  string
		want Code
	}{
		{"2026-05-04", Annual},
		{"2026-05-05", ""},
		{"2026-05-07", Sick},
		{"2026-05-11", ""},
	} {
		if got := ActiveOn(records, day(tt.day)); got != tt.want {
			t.Errorf("ActiveOn(%s) = %q; want %q", tt.day, got, tt.want)
		}
	}
}
