package parity

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestParity_HasNoFloat reads the package's own source (CLAUDE.md §6: no float for hours), in the form of
// TestShiftplan_HasNoFloat: no float32 or float64 named anywhere, no floating-point literal, no import of math
// or math/big, no strconv function with Float in its name -- the last two are how a float enters without
// being named (strconv.ParseFloat's result, math.Round) -- no Duration.Hours/Minutes/Seconds (float64 results)
// and no time.Now/Since/Until (the engine reads no clock). The closure cannot ban math: fmt and strconv link it.
// Minutes are int64 and a span is a time.Duration.
//
// POSITIVE CONTROL: the same reader finds all four in a snippet that has them.
func TestParity_HasNoFloat(t *testing.T) {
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
				// B2: a Duration's float accessors and the clock. Hours/Minutes/Seconds return float64 without the
				// word appearing; time.Now/Since/Until would make the engine read a clock (it is pure: "now" is
				// never its input).
				switch x.Sel.Name {
				case "Hours", "Minutes", "Seconds":
					found = append(found, "."+x.Sel.Name+"()")
				}
				if pkg, ok := x.X.(*ast.Ident); ok && pkg.Name == "time" {
					switch x.Sel.Name {
					case "Now", "Since", "Until":
						found = append(found, "time."+x.Sel.Name)
					}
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
	"time"
)

var x float64 = 1.5
var y, _ = strconv.ParseFloat("1", 64)
var z = strconv.FormatFloat
var w = math.MaxInt64
var h = time.Hour.Hours()
var m = time.Minute.Minutes()
var s = time.Second.Seconds()
var n = time.Now()
var since = time.Since(n)
var until = time.Until(n)
`
	probe, err := parser.ParseFile(fset, "probe.go", snippet, 0)
	if err != nil {
		t.Fatal(err)
	}
	got := floats(probe)
	slices.Sort(got)
	if want := []string{".Hours()", ".Minutes()", ".Seconds()", "1.5", "float64", "import math", "strconv.FormatFloat", "strconv.ParseFloat", "time.Now", "time.Since", "time.Until"}; !slices.Equal(got, want) {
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
	if read < 7 {
		t.Fatalf("read %d source files; the scan has gone blind", read)
	}
}
