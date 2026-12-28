package shiftplan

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

// The test's units. branchA's key sorts AFTER branchB's in uuid byte order, on purpose: a row that puts
// branchA first because it is the home unit cannot pass by byte order alone.
var (
	branchA = [16]byte{0: 0xc0, 15: 0x01}
	branchB = [16]byte{0: 0x10, 15: 0x02}
	branchC = [16]byte{0: 0x80, 15: 0x03}
)

// day is a test row's date; a malformed literal is a broken test, not a case.
func day(s string) workweek.Date {
	d, err := workweek.ParseDate(s)
	if err != nil {
		panic("test date " + s + ": " + err.Error())
	}
	return d
}

// slice reads a test row's "HH:MM-HH:MM".
func slice(s string) Shift {
	a, b, ok := strings.Cut(s, "-")
	start, errA := ParseClock(a)
	end, errB := ParseClock(b)
	if !ok || errA != nil || errB != nil {
		panic("test slice " + s)
	}
	return Shift{Start: start, End: end}
}

// planned is one planned slice of a test row.
func planned(date, times string, unit [16]byte) Planned {
	return Planned{Day: day(date), Shift: slice(times), Unit: unit}
}

// TestShiftplan_LinksOnlyTheStandardLibraryAndWorkweek measures the package's purity with the toolchain's own
// listing, in the form of TestWorkweek_LinksOnlyTheStandardLibrary (M17-13's acceptance: no database, no HTTP,
// no tenant package -- `go list -deps`): every package in its closure is the standard library's or
// internal/domain/workweek, and none of them is database/sql, net, net/http or os/exec.
//
// POSITIVE CONTROLS: internal/db's closure holds pgx, so the check can see a driver; net/http's and
// database/sql's own closures are flagged by name, so the forbidden list is read; and this package's closure
// holds workweek, so the listing sees the module's own packages.
func TestShiftplan_LinksOnlyTheStandardLibraryAndWorkweek(t *testing.T) {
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
	self := module + "domain/shiftplan"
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

// TestShiftplan_HasNoFloat reads the package's own source (CLAUDE.md §6: no float for hours): no float32 or
// float64 named anywhere, no floating-point literal, no import of math or math/big, and no strconv function
// with Float in its name -- the last two are how a float enters without being named (strconv.ParseFloat's
// result, math.Round). The closure cannot ban math: fmt and strconv link it. Minutes are integers, a contract
// is CentiHours.
//
// POSITIVE CONTROL: the same reader finds all four in a snippet that has them.
func TestShiftplan_HasNoFloat(t *testing.T) {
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
	if read < 4 {
		t.Fatalf("read %d source files; the scan has gone blind", read)
	}
}
