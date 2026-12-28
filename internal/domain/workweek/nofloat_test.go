package workweek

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

// mathIntegerConstants are the math names that are integers, not floats: leave.go opens its walk at math.MinInt64.
var mathIntegerConstants = map[string]bool{
	"MinInt": true, "MaxInt": true, "MinInt8": true, "MaxInt8": true, "MinInt16": true, "MaxInt16": true,
	"MinInt32": true, "MaxInt32": true, "MinInt64": true, "MaxInt64": true,
	"MaxUint": true, "MaxUint8": true, "MaxUint16": true, "MaxUint32": true, "MaxUint64": true,
}

// TestWorkweek_HasNoFloat reads the package's own source (CLAUDE.md §6: no hour or money arithmetic in float; date.go's
// 8.20 x 60 measurement): no float type, no float literal, no strconv float call, no math/big, and from math only its
// integer constants. The positive control proves the reader sees each of them before the package is read.
func TestWorkweek_HasNoFloat(t *testing.T) {
	t.Parallel()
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
				if path := strings.Trim(x.Path.Value, `"`); path == "math/big" {
					found = append(found, "import "+path)
				}
			case *ast.SelectorExpr:
				if pkg, ok := x.X.(*ast.Ident); ok {
					switch {
					case pkg.Name == "strconv" && strings.Contains(x.Sel.Name, "Float"):
						found = append(found, "strconv."+x.Sel.Name)
					case pkg.Name == "math" && !mathIntegerConstants[x.Sel.Name]:
						found = append(found, "math."+x.Sel.Name)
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
	"math/big"
	"strconv"
)

var x float64 = 1.5
var y, _ = strconv.ParseFloat("1", 64)
var z = math.Floor
var w = math.MinInt64
var v = big.NewInt
`
	probe, err := parser.ParseFile(fset, "probe.go", snippet, 0)
	if err != nil {
		t.Fatal(err)
	}
	got := floats(probe)
	slices.Sort(got)
	if want := []string{"1.5", "float64", "import math/big", "math.Floor", "strconv.ParseFloat"}; !slices.Equal(got, want) {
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
	if read < 8 {
		t.Fatalf("read %d source files; the scan has gone blind", read)
	}
}
