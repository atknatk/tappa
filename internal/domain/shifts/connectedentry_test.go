package shifts

// connectedentry_test.go -- M17-44b's two /v1 entries (connected.go): ReplaceDaysByRefTx, reached through WritePlanTx, is
// the route's, and writes choice 11's audit row; ReplaceDaysTx is the ids' entry the plan's leave-half tests drive, and
// writes none. A product caller of ReplaceDaysTx would write the connected system's plan with no trail, so only a test
// may name it. (The leave half's tests live in internal/domain/leave -- leave imports shifts -- so the method stays
// exported, and this pin is what keeps it a test's.)

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestReplaceDaysTx_OnlyATestNamesIt reads every Go file of the module that mentions the name and lists each selector
// ReplaceDaysTx (a call or a method value): none may stand in a product file. CONTROL: the leave half's tests name it,
// so a walk that found nothing would be a broken walk, not a clean module.
func TestReplaceDaysTx_OnlyATestNamesIt(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("the module root is not %s: %v", root, err)
	}
	var product, tests []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			// A nested checkout of this module (a worktree) is another tree's code, not this one's.
			if _, e := os.Lstat(filepath.Join(path, ".git")); e == nil && path != root {
				return filepath.SkipDir
			}
			if path != root && slices.Contains([]string{".git", ".claude", ".tools", "android", "mobile", "testdata"}, d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if !bytes.Contains(src, []byte("ReplaceDaysTx")) {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, src, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == "ReplaceDaysTx" {
				if strings.HasSuffix(rel, "_test.go") {
					tests = append(tests, filepath.ToSlash(rel))
				} else {
					product = append(product, filepath.ToSlash(rel))
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(product) > 0 {
		t.Errorf("product files name ReplaceDaysTx, the /v1 entry that writes no audit row: %v -- the route's entry is WritePlanTx", product)
	}
	if !slices.Contains(tests, "internal/domain/leave/connected_db_test.go") {
		t.Fatalf("anti-vacuity: the walk found ReplaceDaysTx in %v, not in the leave half's tests", tests)
	}
}
