package grid_test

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

// engineCallers is THE CLOSED LIST of product code that calls the overtime engine (M17-38 choice 1, acceptance 5):
// each use of overtime.Week or overtime.Month, as "file -> function", one line per use. The Work Hours columns and the
// Overtime page call the reader, never the engine.
var engineCallers = map[string]int{
	"internal/domain/workhours/grid/overtime.go -> Service.overtime": 1,
}

// uses is every selector pkg.Sel in f with Sel in names, by enclosing function ("Recv.Func" or "Func").
func uses(f *ast.File, pkg string, names ...string) []string {
	var out []string
	for _, decl := range f.Decls {
		where := "<package scope>"
		if fd, ok := decl.(*ast.FuncDecl); ok {
			where = fd.Name.Name
			if fd.Recv != nil && len(fd.Recv.List) == 1 {
				t := fd.Recv.List[0].Type
				if st, ok := t.(*ast.StarExpr); ok {
					t = st.X
				}
				if id, ok := t.(*ast.Ident); ok {
					where = id.Name + "." + where
				}
			}
		}
		ast.Inspect(decl, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok && slices.Contains(names, sel.Sel.Name) {
				if id, ok := sel.X.(*ast.Ident); ok && id.Name == pkg {
					out = append(out, where)
				}
			}
			return true
		})
	}
	return out
}

// productUses walks the product Go under root (tests, vendored, tooling and nested checkouts skipped) and counts the
// uses of pkg.<names> as "file -> function".
func productUses(t *testing.T, root, pkg string, names ...string) map[string]int {
	t.Helper()
	out := map[string]int{}
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "vendor", ".tools", "mobile", "android":
				return filepath.SkipDir
			}
			// A nested checkout (a worktree under the repository) is another tree, not this one (T218 (a)).
			if _, statErr := os.Lstat(filepath.Join(path, ".git")); statErr == nil && path != root {
				return filepath.SkipDir
			}
			return nil
		}
		if filepath.Ext(path) != ".go" || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		for _, w := range uses(f, pkg, names...) {
			out[filepath.ToSlash(rel)+" -> "+w]++
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TestOvertime_OnlyTheReaderCallsTheEngine (acceptance 5): in product code overtime.Week and overtime.Month are called
// from the reader alone, and the reader's minutes come from ledger.ParityDays, never parity.Compute.
//
// POSITIVE CONTROLS: the reader's own use is found (the walk reads the module), its ParityDays calls are found, and a
// snippet that calls the engine and parity.Compute is read as both.
func TestOvertime_OnlyTheReaderCallsTheEngine(t *testing.T) {
	root := filepath.Join("..", "..", "..", "..")
	found := productUses(t, root, "overtime", "Week", "Month")
	if found["internal/domain/workhours/grid/overtime.go -> Service.overtime"] == 0 {
		t.Fatalf("POSITIVE CONTROL FAILED: the walk does not see the reader's own engine call (%v)", found)
	}
	for k, n := range found {
		if engineCallers[k] != n {
			t.Errorf("%s calls the overtime engine %d times; the closed list says %d", k, n, engineCallers[k])
		}
	}
	for k := range engineCallers {
		if found[k] == 0 {
			t.Errorf("engineCallers holds %s, which no longer calls the engine (stale)", k)
		}
	}

	src, err := os.ReadFile("overtime.go")
	if err != nil {
		t.Fatal(err)
	}
	reader, err := parser.ParseFile(token.NewFileSet(), "overtime.go", src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	if len(uses(reader, "ledger", "ParityDays")) == 0 {
		t.Fatal("POSITIVE CONTROL FAILED: the reader shows no ledger.ParityDays call")
	}
	if got := uses(reader, "parity", "Compute"); len(got) > 0 {
		t.Errorf("the reader calls parity.Compute in %v; its minutes are the single path's (ledger.ParityDays)", got)
	}

	const snippet = `package p

func sneak() {
	_ = overtime.Month(m, f, true)
	_ = overtime.Week(in)
	_, _ = parity.Compute(x)
}
`
	probe, err := parser.ParseFile(token.NewFileSet(), "probe.go", snippet, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	if got := uses(probe, "overtime", "Week", "Month"); !slices.Equal(got, []string{"sneak", "sneak"}) {
		t.Fatalf("POSITIVE CONTROL FAILED: the snippet's engine calls read as %v", got)
	}
	if got := uses(probe, "parity", "Compute"); !slices.Equal(got, []string{"sneak"}) {
		t.Fatalf("POSITIVE CONTROL FAILED: the snippet's parity.Compute reads as %v", got)
	}
}
