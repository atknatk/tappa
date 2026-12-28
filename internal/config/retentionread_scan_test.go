package config_test

// retentionread_scan_test.go -- Q13 S6, from S1's security review: Retention.Days answers (0, false) when the key is
// off, and internal/domain/retention's count takes 0 as a valid period (it refuses only negatives). A reader that
// drops the bool (`d, _ := cfg.Retention.Days()`) would turn "off" into "a period of 0 days" -- everything already
// due. Product code gates on Set() and, if it needs the period, reads Days() with its bool. This scan refuses any
// two-value .Days() call whose second result is the blank identifier, anywhere in product code (`_test.go` aside).
// It reads the syntax, not the types: a one-value Days() (workweek.Range, a week) never has a second result, so it
// is never caught.
//
// OUT OF ITS REACH (lens B9): the method-value form -- `f := r.Days` and then `d, _ := f()` -- is not a .Days() call,
// so this scan does not see it; nor does it see a call through an interface or a reflect lookup. It catches the
// direct form only; the guard is that product code gates on Set().

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// droppedDaysBools names each `.Days()` call in file whose second result is `_`, as "line N".
func droppedDaysBools(fset *token.FileSet, file *ast.File) []string {
	var out []string
	isDays := func(e ast.Expr) bool {
		call, ok := e.(*ast.CallExpr)
		if !ok || len(call.Args) != 0 {
			return false
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		return ok && sel.Sel.Name == "Days"
	}
	blank := func(e ast.Expr) bool {
		id, ok := e.(*ast.Ident)
		return ok && id.Name == "_"
	}
	ast.Inspect(file, func(n ast.Node) bool {
		switch s := n.(type) {
		case *ast.AssignStmt:
			if len(s.Lhs) == 2 && len(s.Rhs) == 1 && isDays(s.Rhs[0]) && blank(s.Lhs[1]) {
				out = append(out, "line "+strconv.Itoa(fset.Position(s.Pos()).Line))
			}
		case *ast.ValueSpec:
			if len(s.Names) == 2 && len(s.Values) == 1 && isDays(s.Values[0]) && s.Names[1].Name == "_" {
				out = append(out, "line "+strconv.Itoa(fset.Position(s.Pos()).Line))
			}
		}
		return true
	})
	return out
}

// TestRetentionDays_TheScanCatchesADroppedBool: CONTROL -- the planted shapes are caught, the read with its bool and
// a one-value Days() are not.
func TestRetentionDays_TheScanCatchesADroppedBool(t *testing.T) {
	const src = `package p
func f() {
	d, _ := cfg.Retention.Days()
	_, _ = r.Days()
	var e, _ = r.Days()
	n, ok := cfg.Retention.Days()
	m := week.Days()
	_, _, _, _, _, _ = d, e, n, ok, m, 0
}
`
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "planted.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(droppedDaysBools(fset, file), ",")
	if got != "line 3,line 4,line 5" {
		t.Errorf("the scan found %q in the planted file, want lines 3, 4 and 5 and nothing else", got)
	}
}

// TestRetentionDays_NoProductCodeDropsTheBool walks the module's Go files, `_test.go` aside.
func TestRetentionDays_NoProductCodeDropsTheBool(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("PREMISE: the module root %s: %v", root, err)
	}
	fset := token.NewFileSet()
	parsed, sawRetention := 0, false
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			// A nested checkout (a worktree under .claude, say) is another tree's code, not this module's (T87).
			if path != root {
				if _, err := os.Lstat(filepath.Join(path, ".git")); err == nil {
					return filepath.SkipDir
				}
			}
			switch d.Name() {
			case ".git", ".tools", "node_modules", "vendor", "android", "mobile", "testdata":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		parsed++
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if rel == filepath.Join("internal", "config", "retention.go") {
			sawRetention = true
		}
		for _, at := range droppedDaysBools(fset, file) {
			t.Errorf("%s %s: a .Days() read drops its bool -- gate on Retention.Set(), or read the period with its bool", rel, at)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if parsed < 100 || !sawRetention {
		t.Fatalf("PREMISE: the walk parsed %d product files (retention.go among them: %v)", parsed, sawRetention)
	}
}
