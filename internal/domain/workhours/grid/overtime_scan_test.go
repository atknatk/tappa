package grid_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Kabul 5 (M17-38, one path): the engine has one caller, the reader; the reader's minutes are the single path's; and
// a week's input is built in one place, so its Worked field has one source. The scans resolve IMPORT PATHS, not
// package names: an aliased import (`ot "…/overtime"`) is the same package, and a dot import is a use in every
// function of its file.

const (
	overtimePkg = "github.com/atknatk/tappa/internal/domain/overtime"
	parityPkg   = "github.com/atknatk/tappa/internal/domain/parity"
)

// engineCallers is THE CLOSED LIST of product code that calls the overtime engine (choice 1): each use of
// overtime.Week, overtime.Month or overtime.Net (the month's netting, exported for its table tests), as "file ->
// function", with its count. The Work Hours columns and the Overtime page
// call the reader, never the engine.
var engineCallers = map[string]int{
	"internal/domain/workhours/grid/overtime.go -> Service.overtime": 1,
}

// computeCallers is the closed list of product code that calls parity.Compute: the single path's one computation
// (ledger.ParityDays, M17-32 choice 2). The reader calls ParityDays, so every overtime minute comes through it.
var computeCallers = map[string]int{
	"internal/domain/ledger/paritypath.go -> ParityDays": 1,
}

// inputBuilders is the closed list of product code that builds an overtime.Input: the reader's live week (from the
// ParityDays sums) and its empty week for a week no source returned. T7's snapshot producer adds its line here.
var inputBuilders = map[string]int{
	"internal/domain/workhours/grid/overtime.go -> Service.overtime": 2,
}

// localNames is how f refers to the package at importPath: its local names, and whether it is dot-imported.
func localNames(f *ast.File, importPath string) (names []string, dot bool) {
	for _, imp := range f.Imports {
		if strings.Trim(imp.Path.Value, `"`) != importPath {
			continue
		}
		switch {
		case imp.Name == nil:
			names = append(names, path.Base(importPath))
		case imp.Name.Name == ".":
			dot = true
		case imp.Name.Name != "_":
			names = append(names, imp.Name.Name)
		}
	}
	return names, dot
}

// funcName is "Recv.Func" or "Func" for a declaration, "<package scope>" for anything else.
func funcName(decl ast.Decl) string {
	fd, ok := decl.(*ast.FuncDecl)
	if !ok {
		return "<package scope>"
	}
	if fd.Recv != nil && len(fd.Recv.List) == 1 {
		t := fd.Recv.List[0].Type
		if st, ok := t.(*ast.StarExpr); ok {
			t = st.X
		}
		if id, ok := t.(*ast.Ident); ok {
			return id.Name + "." + fd.Name.Name
		}
	}
	return fd.Name.Name
}

// uses is every reference to importPath's names in f, by enclosing function. literals counts composite literals of
// the names (overtime.Input{…}) instead of every selector. A dot import is reported as one use per function that
// mentions a bare name of the set.
func uses(f *ast.File, importPath string, literals bool, names ...string) []string {
	locals, dot := localNames(f, importPath)
	var out []string
	for _, decl := range f.Decls {
		where := funcName(decl)
		ast.Inspect(decl, func(n ast.Node) bool {
			var e ast.Expr
			if literals {
				cl, ok := n.(*ast.CompositeLit)
				if !ok {
					return true
				}
				e = cl.Type
			} else if expr, ok := n.(ast.Expr); ok {
				e = expr
			}
			switch x := e.(type) {
			case *ast.SelectorExpr:
				if id, ok := x.X.(*ast.Ident); ok && slices.Contains(locals, id.Name) && slices.Contains(names, x.Sel.Name) {
					out = append(out, where)
					return false
				}
			case *ast.Ident:
				if dot && slices.Contains(names, x.Name) {
					out = append(out, where+" (dot import)")
				}
			}
			return true
		})
	}
	return out
}

// productUses walks the product Go under root (tests, vendored, tooling and nested checkouts skipped) and counts
// uses(…) as "file -> function".
func productUses(t *testing.T, root, importPath string, literals bool, names ...string) map[string]int {
	t.Helper()
	out := map[string]int{}
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "vendor", ".tools", "mobile", "android":
				return filepath.SkipDir
			}
			// A nested checkout (a worktree under the repository) is another tree, not this one (T218 (a)).
			if _, statErr := os.Lstat(filepath.Join(p, ".git")); statErr == nil && p != root {
				return filepath.SkipDir
			}
			return nil
		}
		if filepath.Ext(p) != ".go" || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), p, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		for _, w := range uses(f, importPath, literals, names...) {
			out[filepath.ToSlash(rel)+" -> "+w]++
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// closedList compares found with a closed list: an unlisted use, a count that differs, a stale line.
func closedList(t *testing.T, what string, found, list map[string]int) {
	t.Helper()
	for k, n := range found {
		if list[k] != n {
			t.Errorf("%s: %s has %d; the closed list says %d", what, k, n, list[k])
		}
	}
	for k := range list {
		if found[k] == 0 {
			t.Errorf("%s: the closed list holds %s, which has none (stale)", what, k)
		}
	}
}

// TestOvertime_OnlyTheReaderCallsTheEngine (Kabul 5): the engine's callers, parity.Compute's callers and the builders
// of a week's input are their closed lists, over the whole module's product code.
//
// POSITIVE CONTROLS: each list's known line is found (the walk reads the module), and a planted tree whose files call
// the engine through an alias, a dot import and another file is read as exactly those uses, its test file skipped.
func TestOvertime_OnlyTheReaderCallsTheEngine(t *testing.T) {
	root := filepath.Join("..", "..", "..", "..")
	engine := productUses(t, root, overtimePkg, false, "Week", "Month", "Net")
	compute := productUses(t, root, parityPkg, false, "Compute")
	inputs := productUses(t, root, overtimePkg, true, "Input")
	for what, c := range map[string]struct {
		found map[string]int
		known string
	}{
		"the engine":     {engine, "internal/domain/workhours/grid/overtime.go -> Service.overtime"},
		"parity.Compute": {compute, "internal/domain/ledger/paritypath.go -> ParityDays"},
		"overtime.Input": {inputs, "internal/domain/workhours/grid/overtime.go -> Service.overtime"},
	} {
		if c.found[c.known] == 0 {
			t.Fatalf("POSITIVE CONTROL FAILED: the walk does not see %s in %s (%v)", what, c.known, c.found)
		}
	}
	closedList(t, "the overtime engine (overtime.Week, overtime.Month, overtime.Net)", engine, engineCallers)
	closedList(t, "parity.Compute", compute, computeCallers)
	closedList(t, "a week's input (overtime.Input{…})", inputs, inputBuilders)

	planted := t.TempDir()
	files := map[string]string{
		"internal/x/alias.go": `package x

import ot "github.com/atknatk/tappa/internal/domain/overtime"

func viaAlias() { _ = ot.Month(m, f, true); _ = ot.Net(nil); _ = ot.Input{Worked: 1} }
`,
		"internal/x/dot.go": `package x

import . "github.com/atknatk/tappa/internal/domain/overtime"

func viaDot() { _ = Week(in) }
`,
		"internal/y/compute.go": `package y

import (
	p "github.com/atknatk/tappa/internal/domain/parity"
	"github.com/atknatk/tappa/internal/domain/overtime"
)

func (s *S) minutes() { _, _ = p.Compute(x); _ = overtime.Week(in) }
`,
		"internal/y/compute_test.go": `package y

import "github.com/atknatk/tappa/internal/domain/overtime"

func inATest() { _ = overtime.Month(m, f, true) }
`,
		"internal/y/unrelated.go": `package y

import "time"

func notTheEngine() { _ = time.Month(1); _ = Week{} }
`,
	}
	for name, src := range files {
		p := filepath.Join(planted, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want := map[string]map[string]int{
		"engine": {
			"internal/x/alias.go -> viaAlias":          2,
			"internal/x/dot.go -> viaDot (dot import)": 1,
			"internal/y/compute.go -> S.minutes":       1,
		},
		"compute": {"internal/y/compute.go -> S.minutes": 1},
		"inputs":  {"internal/x/alias.go -> viaAlias": 1},
	}
	got := map[string]map[string]int{
		"engine":  productUses(t, planted, overtimePkg, false, "Week", "Month", "Net"),
		"compute": productUses(t, planted, parityPkg, false, "Compute"),
		"inputs":  productUses(t, planted, overtimePkg, true, "Input"),
	}
	for k := range want {
		if !mapsEqual(got[k], want[k]) {
			t.Errorf("POSITIVE CONTROL FAILED: the planted tree's %s uses read as %v; want %v", k, got[k], want[k])
		}
	}
}

func mapsEqual(a, b map[string]int) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}
