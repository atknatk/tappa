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

// contractArithmetic is workweek.Contract's obligation arithmetic: the overtime engine's to call, never the Work Hours
// grid's, handler's or template's (M17-39 choice 1, Kabul 3).
var contractArithmetic = []string{"WeeklyThreshold", "LeaveMinutes", "LeaveDayMinutes"}

// methodCalls is every call of a method or function named in names in the product Go under dir (recursively, tests
// skipped; generated templ code is Go and is read), as "file -> function".
func methodCalls(t *testing.T, root, dir string, names []string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(filepath.Join(root, dir), func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(p) != ".go" || strings.HasSuffix(p, "_test.go") {
			return err
		}
		f, err := parser.ParseFile(token.NewFileSet(), p, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		for _, decl := range f.Decls {
			where := funcName(decl)
			ast.Inspect(decl, func(n ast.Node) bool {
				if call, ok := n.(*ast.CallExpr); ok {
					if sel, ok := call.Fun.(*ast.SelectorExpr); ok && slices.Contains(names, sel.Sel.Name) {
						out = append(out, filepath.ToSlash(rel)+" -> "+where+" ("+sel.Sel.Name+")")
					}
				}
				return true
			})
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// creditBuilders is the closed list of product code that composes a week's input from the engine's helpers (the pay
// period, the eligibility gate, the credit days): the overtime reader alone.
var creditBuilders = map[string]int{
	"internal/domain/workhours/grid/overtime.go -> Service.overtime": 3,
}

// TestFixed_ComesFromTheReaderAlone (Kabul 3): the Work Hours grid, its handlers and the templates call none of the
// contract's obligation arithmetic, and the engine's input helpers are called by the overtime reader alone -- so Fixed
// has one writer. POSITIVE CONTROLS: the engine's own package is found calling the arithmetic, and the reader's three
// helper calls are found.
func TestFixed_ComesFromTheReaderAlone(t *testing.T) {
	root := filepath.Join("..", "..", "..", "..")
	if got := methodCalls(t, root, "internal/domain/overtime", contractArithmetic); len(got) == 0 {
		t.Fatal("POSITIVE CONTROL FAILED: the walk does not find the engine's own contract arithmetic")
	}
	for _, dir := range []string{"internal/domain/workhours", "internal/handler", "web"} {
		for _, c := range methodCalls(t, root, dir, contractArithmetic) {
			t.Errorf("%s calls the contract's obligation arithmetic; Fixed is the overtime reader's", c)
		}
	}
	found := productUses(t, root, overtimePkg, false, "PayTypeOn", "Eligibility", "CreditDays")
	if found["internal/domain/workhours/grid/overtime.go -> Service.overtime"] == 0 {
		t.Fatalf("POSITIVE CONTROL FAILED: the reader's helper calls are not found (%v)", found)
	}
	closedList(t, "the engine's input helpers (PayTypeOn, Eligibility, CreditDays)", found, creditBuilders)
}
