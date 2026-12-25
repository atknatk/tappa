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

// TestRun_WiresTheFeedCorrectionsSwitch (M17-53): the ledger takes M17-46's per-business corrections switch by injection
// (ledger.Reader.UseCorrectionsSwitch), and an unwired reader answers every GET /v1/manual-records with the closed
// switch's 404 -- a business the operator opened would read as never opened, and nothing else would go red. This holds
// the wiring, in the AST style of the queue's week-lock badge test (M17-47q): across cmd/tappa's shipped sources
// ledger.NewReader is called exactly once, from run(), into one variable; that variable gets
// UseCorrectionsSwitch(tenant.FeedCorrections{}) exactly once, from run(), before run() hands the reader to anything (as a
// call's argument, &reader, a struct literal's field or another variable's value). A reader built anywhere else, a
// dropped wiring, another argument (nil included) or a wiring after the reader was handed out is red.
func TestRun_WiresTheFeedCorrectionsSwitch(t *testing.T) {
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
					if s, ok := x.Fun.(*ast.SelectorExpr); ok && s.Sel.Name == "UseCorrectionsSwitch" {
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
		t.Fatalf("UseCorrectionsSwitch is called from %v in cmd/tappa; want exactly once, from run(), on its reader", wiredIn)
	}
	w := wirings[0]
	if recv, _ := w.Fun.(*ast.SelectorExpr).X.(*ast.Ident); recv == nil || recv.Name != reader {
		t.Fatalf("UseCorrectionsSwitch is called on %s, not on run()'s reader %q", qualName(w.Fun.(*ast.SelectorExpr).X), reader)
	}
	if len(w.Args) != 1 {
		t.Fatalf("UseCorrectionsSwitch takes %d argument(s), want tenant.FeedCorrections{}", len(w.Args))
	}
	if lit, ok := w.Args[0].(*ast.CompositeLit); !ok || qualName(lit.Type) != "tenant.FeedCorrections" || len(lit.Elts) != 0 {
		t.Errorf("run() wires the switch with %T, want exactly tenant.FeedCorrections{} (nil answers every read closed)", w.Args[0])
	}
	first := wcsFirstHandOut(runBody, reader)
	if first == token.NoPos {
		t.Fatalf("PREMISE: run() never hands its reader %q to anything", reader)
	}
	if w.Pos() > first {
		t.Error("run() wires the corrections switch after it handed its reader out -- the reader is served unwired until then")
	}
}

// wcsFirstHandOut is the position of the first use of reader in body that hands it out: any use that is not a selection
// on it (reader.UseParity, reader.UsesParity) or its own assignment from ledger.NewReader -- a call's argument, &reader,
// a struct literal's field, another variable's value. NoPos when there is none. (The queue's week-lock badge test, M17-47q,
// reads the same rule inline; this copy carries its own name so the two files merge side by side.)
func wcsFirstHandOut(body *ast.BlockStmt, reader string) token.Pos {
	skip := map[*ast.Ident]bool{}
	ast.Inspect(body, func(n ast.Node) bool {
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
	ast.Inspect(body, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && id.Name == reader && !skip[id] && (first == token.NoPos || id.Pos() < first) {
			first = id.Pos()
		}
		return true
	})
	return first
}
