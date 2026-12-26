package operator

// pendingseam_test.go -- the registration's and the form's pending check take the check as an argument
// (appScopesUnless, appScopeOptionsUnless; O1, USER 2026-12-26: no word is pending, so the handler's own cases run none).
// apps_test.go drives the two with a fixed check; this pin holds that the handler's appScopes and appScopeOptions pass
// oauth.PendingUserApproval and that nothing else calls the two.

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// pendingSeams is each seam and the one function that may call it.
var pendingSeams = map[string]string{"appScopesUnless": "appScopes", "appScopeOptionsUnless": "appScopeOptions"}

// passesTheRealCheck reports whether c's last argument is func(p string) bool { return oauth.PendingUserApproval(p) },
// with oauth the name the file gives internal/oauth's import.
func passesTheRealCheck(c *ast.CallExpr, oauthName string) bool {
	if len(c.Args) == 0 || oauthName == "" {
		return false
	}
	lit, ok := c.Args[len(c.Args)-1].(*ast.FuncLit)
	if !ok || len(lit.Type.Params.List) != 1 || len(lit.Type.Params.List[0].Names) != 1 || len(lit.Body.List) != 1 {
		return false
	}
	param := lit.Type.Params.List[0].Names[0].Name
	ret, ok := lit.Body.List[0].(*ast.ReturnStmt)
	if !ok || len(ret.Results) != 1 {
		return false
	}
	call, ok := ret.Results[0].(*ast.CallExpr)
	if !ok || len(call.Args) != 1 {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	x, ok := sel.X.(*ast.Ident)
	arg, ok2 := call.Args[0].(*ast.Ident)
	return ok && ok2 && x.Name == oauthName && sel.Sel.Name == "PendingUserApproval" && arg.Name == param
}

// oauthImportName is the name file f gives github.com/atknatk/tappa/internal/oauth ("" if it does not import it).
func oauthImportName(f *ast.File) string {
	for _, im := range f.Imports {
		if p, err := strconv.Unquote(im.Path.Value); err == nil && p == "github.com/atknatk/tappa/internal/oauth" {
			if im.Name != nil {
				return im.Name.Name
			}
			return "oauth"
		}
	}
	return ""
}

// pendingSeamFindings names every way the seams' wiring is off in the package's product sources (file name -> text):
// a seam called from anywhere but its one caller, or by it without oauth.PendingUserApproval, or not called by it.
func pendingSeamFindings(files map[string]string) []string {
	var out []string
	fset := token.NewFileSet()
	wired := map[string]bool{}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		f, err := parser.ParseFile(fset, name, files[name], parser.SkipObjectResolution)
		if err != nil {
			out = append(out, fmt.Sprintf("%s does not parse: %v", name, err))
			continue
		}
		oauthName := oauthImportName(f)
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				c, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				id, ok := c.Fun.(*ast.Ident)
				if !ok {
					return true
				}
				caller, isSeam := pendingSeams[id.Name]
				switch {
				case !isSeam:
				case fd.Name.Name != caller || fd.Recv != nil:
					out = append(out, fmt.Sprintf("%s: %s calls %s, which only %s may call", name, fd.Name.Name, id.Name, caller))
				case !passesTheRealCheck(c, oauthName):
					out = append(out, fmt.Sprintf("%s: %s calls %s without oauth.PendingUserApproval as the check", name, caller, id.Name))
				default:
					wired[id.Name] = true
				}
				return true
			})
		}
	}
	for _, seam := range slices.Sorted(maps.Keys(pendingSeams)) {
		if !wired[seam] {
			out = append(out, fmt.Sprintf("%s does not call %s with oauth.PendingUserApproval", pendingSeams[seam], seam))
		}
	}
	return out
}

// TestOperatorApps_TheFormAndTheRegistrationReadTheRealPendingCheck (MEDIUM of O1's lens and audit): appScopes and
// appScopeOptions each pass func(v string) bool { return oauth.PendingUserApproval(v) } to their seam, and nothing else
// calls the seams -- so apps_test.go's fixed-check cases are the behaviour of the handler's own registration and form.
// CONTROL: each of four cuts (either caller passing a check that answers false, a check on another word, a second
// caller) is named.
func TestOperatorApps_TheFormAndTheRegistrationReadTheRealPendingCheck(t *testing.T) {
	paths, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, p := range paths {
		if strings.HasSuffix(p, "_test.go") {
			continue
		}
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		files[p] = string(b)
	}
	if _, ok := files["apps.go"]; !ok {
		t.Fatal("PREMISE: apps.go is not among the package's sources")
	}
	if got := pendingSeamFindings(files); len(got) != 0 {
		t.Fatalf("the pending seams' wiring:\n%s", strings.Join(got, "\n"))
	}
	cuts := []struct{ name, from, to string }{
		{"appScopes passes a check that answers false", "appScopesUnless(vs, func(v string) bool { return oauth.PendingUserApproval(v) })",
			"appScopesUnless(vs, func(v string) bool { return false })"},
		{"appScopeOptions passes a check that answers false", "appScopeOptionsUnless(func(w string) bool { return oauth.PendingUserApproval(w) })",
			"appScopeOptionsUnless(func(w string) bool { return false })"},
		{"appScopes checks another word", "return oauth.PendingUserApproval(v) })", "return oauth.PendingUserApproval(\"x\") })"},
		{"a second caller of appScopesUnless", "func appScopes(", "func appScopesToo(vs []string) ([]string, int) {\n\treturn appScopesUnless(vs, func(string) bool { return false })\n}\n\nfunc appScopes("},
	}
	for _, cut := range cuts {
		t.Run(cut.name, func(t *testing.T) {
			if !strings.Contains(files["apps.go"], cut.from) {
				t.Fatalf("PREMISE: apps.go carries %q", cut.from)
			}
			mutated := maps.Clone(files)
			mutated["apps.go"] = strings.Replace(files["apps.go"], cut.from, cut.to, 1)
			if len(pendingSeamFindings(mutated)) == 0 {
				t.Error("CONTROL: the cut is not named")
			}
		})
	}
}
