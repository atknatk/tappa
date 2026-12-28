package main

import (
	"go/ast"
	"go/token"
)

// firstHandOut is the position of the first use of reader in body that hands it out: any use that is not a selection on
// it (reader.UseParity, reader.UsesParity) or its own assignment from ledger.NewReader -- a call's argument, &reader, a
// struct literal's field, another variable's value. NoPos when there is none. It is the one copy of the rule the reader's
// wiring tests share: the queues' week-lock badge (M17-47q, weeklocks_test.go) and the feed corrections switch (M17-53,
// correctionsswitch_test.go) -- each wiring must come before this position.
func firstHandOut(body *ast.BlockStmt, reader string) token.Pos {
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
