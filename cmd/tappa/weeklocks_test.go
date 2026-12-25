package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRun_WiresTheQueuesWeekLockBadge (M17-47q): the ledger takes its "Week locked" badge reader by injection
// (ledger.UseWeekLocks), and an unwired reader draws no badge without a word -- the lock's gate still refuses the press,
// so nothing would go red. This holds the wiring: across cmd/tappa's shipped sources ledger.NewReader is called exactly
// once, from run(), into one variable; that variable -- the one reader the served router's panel and API are handed --
// gets UseWeekLocks(worklock.Badges{}) exactly once, before run() hands it to anything (as an argument, &reader, a struct
// literal's field or another variable's value). A reader built anywhere else, a
// dropped or nil wiring, or a wiring after the reader was handed out is red.
func TestRun_WiresTheQueuesWeekLockBadge(t *testing.T) {
	dir := filepath.Join(repoRoot, "cmd", "tappa")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var readers, wiredIn []string
	var reader string
	var runBody *ast.BlockStmt
	var wirings []*ast.CallExpr
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), filepath.Join(dir, e.Name()), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			if fd.Recv == nil && fd.Name.Name == "run" {
				runBody = fd.Body
			}
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.AssignStmt:
					if len(x.Rhs) == 1 && len(x.Lhs) > 0 {
						if c, ok := x.Rhs[0].(*ast.CallExpr); ok && qualName(c.Fun) == "ledger.NewReader" {
							if id, ok := x.Lhs[0].(*ast.Ident); ok && fd.Name.Name == "run" {
								reader = id.Name
							}
						}
					}
				case *ast.CallExpr:
					if qualName(x.Fun) == "ledger.NewReader" {
						readers = append(readers, fd.Name.Name)
					}
					if s, ok := x.Fun.(*ast.SelectorExpr); ok && s.Sel.Name == "UseWeekLocks" {
						wirings, wiredIn = append(wirings, x), append(wiredIn, fd.Name.Name)
					}
				}
				return true
			})
		}
	}
	if runBody == nil {
		t.Fatal("cmd/tappa declares no run(); this test reads it by name")
	}
	if len(readers) != 1 || readers[0] != "run" || reader == "" {
		t.Fatalf("ledger.NewReader is called from %v, into %q; want exactly once, from run(), into one variable -- "+
			"a second reader is one this test does not see wired", readers, reader)
	}
	if len(wirings) != 1 || wiredIn[0] != "run" {
		t.Fatalf("UseWeekLocks is called from %v in cmd/tappa; want exactly once, from run(), on its reader", wiredIn)
	}
	w := wirings[0]
	if recv, _ := w.Fun.(*ast.SelectorExpr).X.(*ast.Ident); recv == nil || recv.Name != reader {
		t.Fatalf("UseWeekLocks is called on %s, not on run()'s reader %q", qualName(w.Fun.(*ast.SelectorExpr).X), reader)
	}
	if len(w.Args) != 1 {
		t.Fatalf("UseWeekLocks takes %d argument(s), want worklock.Badges{}", len(w.Args))
	}
	if lit, ok := w.Args[0].(*ast.CompositeLit); !ok || qualName(lit.Type) != "worklock.Badges" {
		t.Errorf("run() wires the badge with %T, want worklock.Badges{} (nil draws no badge)", w.Args[0])
	}
	// The reader is handed out at its first use that is not a selection on it (records.UseParity, records.UsesParity) or
	// its own assignment: a call's argument, &reader, a struct literal's field, another variable's value. The wiring must
	// come before that.
	skip := map[*ast.Ident]bool{}
	ast.Inspect(runBody, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.SelectorExpr:
			if id, ok := x.X.(*ast.Ident); ok && id.Name == reader {
				skip[id] = true
			}
		case *ast.AssignStmt:
			if len(x.Rhs) == 1 {
				if c, ok := x.Rhs[0].(*ast.CallExpr); ok && qualName(c.Fun) == "ledger.NewReader" {
					for _, l := range x.Lhs {
						if id, ok := l.(*ast.Ident); ok {
							skip[id] = true
						}
					}
				}
			}
		}
		return true
	})
	first := token.NoPos
	ast.Inspect(runBody, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && id.Name == reader && !skip[id] && (first == token.NoPos || id.Pos() < first) {
			first = id.Pos()
		}
		return true
	})
	if first == token.NoPos {
		t.Fatalf("PREMISE: run() never hands its reader %q to anything", reader)
	}
	if w.Pos() > first {
		t.Error("run() wires the badge after it handed its reader out -- the reader is served unwired until then")
	}
}
