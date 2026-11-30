package invite

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestConsume_EveryCompletionRetiresTheSiblings is [H52-n] (ADR 0051 §2.4.5, [A2-S19], [B-Y1]): every
// exported way to complete an activation passes through the one step that retires the person's other
// invitations. Read from this package's source with go/ast:
//
//   - consume is the ONLY function that runs the consuming statement (ConsumeInviteAndActivate);
//   - consume calls CancelPendingInvitesForEmployee AFTER it, in the same function body;
//   - every exported *Manager method that reaches the consuming statement does so through consume
//     (directly or through an unexported helper that calls it) -- computed, so a new completion path
//     joins the check by itself.
//
// MUTANT (measured): delete the CancelPendingInvitesForEmployee call from consume -- red; call
// ConsumeInviteAndActivate from a new exported method -- red.
func TestConsume_EveryCompletionRetiresTheSiblings(t *testing.T) {
	fset := token.NewFileSet()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	bodies := map[string]*ast.BlockStmt{} // function name -> body (methods by name; this package has no clashes that matter)
	exported := map[string]bool{}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(fset, name, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			bodies[fn.Name.Name] = fn.Body
			if fn.Recv != nil && fn.Name.IsExported() && recvIsManager(fn.Recv) {
				exported[fn.Name.Name] = true
			}
		}
	}
	calls := func(body *ast.BlockStmt) []string {
		var out []string
		ast.Inspect(body, func(n ast.Node) bool {
			if c, ok := n.(*ast.CallExpr); ok {
				switch fn := c.Fun.(type) {
				case *ast.SelectorExpr:
					out = append(out, fn.Sel.Name)
				case *ast.Ident:
					out = append(out, fn.Name)
				}
			}
			return true
		})
		return out
	}
	var consumers []string
	for name, body := range bodies {
		for _, c := range calls(body) {
			if c == "ConsumeInviteAndActivate" {
				consumers = append(consumers, name)
			}
		}
	}
	if len(consumers) != 1 || consumers[0] != "consume" {
		t.Fatalf("the consuming statement is run by %v; want consume alone", consumers)
	}
	seq := calls(bodies["consume"])
	at := func(name string) int {
		for i, c := range seq {
			if c == name {
				return i
			}
		}
		return -1
	}
	if c, r := at("ConsumeInviteAndActivate"), at("CancelPendingInvitesForEmployee"); r < 0 || r < c {
		t.Fatalf("consume does not retire the siblings after the consuming statement (consume at %d, retire at %d)", c, r)
	}
	// reaches reports whether name's body reaches consume through this package's functions.
	var reaches func(name string, seen map[string]bool) bool
	reaches = func(name string, seen map[string]bool) bool {
		if name == "consume" {
			return true
		}
		if seen[name] || bodies[name] == nil {
			return false
		}
		seen[name] = true
		for _, c := range calls(bodies[name]) {
			if reaches(c, seen) {
				return true
			}
		}
		return false
	}
	var completions []string
	for name := range exported {
		if reaches(name, map[string]bool{}) {
			completions = append(completions, name)
		}
	}
	// The four completion paths known today; a new one joins (and passes through consume) by itself.
	for _, want := range []string{"Activate", "ActivateApproved", "ActivateDevice", "ActivateDeviceApproved"} {
		found := false
		for _, c := range completions {
			found = found || c == want
		}
		if !found {
			t.Errorf("%s no longer reaches consume", want)
		}
	}
	t.Logf("completion paths through consume: %v", completions)
}

func recvIsManager(r *ast.FieldList) bool {
	if r == nil || len(r.List) != 1 {
		return false
	}
	star, ok := r.List[0].Type.(*ast.StarExpr)
	if !ok {
		return false
	}
	id, ok := star.X.(*ast.Ident)
	return ok && id.Name == "Manager"
}
