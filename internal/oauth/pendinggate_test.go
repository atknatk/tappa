package oauth

// pendinggate_test.go -- the pending gate's behaviour and wiring with the list empty (O1, USER 2026-12-26: the five
// words it held were approved). The three checks take the list as an argument (pendingIn), so a synthetic list holding an
// open scope drives each one without writing the package's pendingUserApproval (a parallel reader cannot race); a source
// pin then holds that the product's three entries pass the real list and nothing else calls the checks.

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"log/slog"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// syntheticPending is a pending list holding an open scope: what the gate must do with any word once it is listed.
var syntheticPending = []string{ScopeTimesheetsRead}

// TestOAuthScope_ASyntheticPendingWordIsRefusedAtEveryCheck: with timesheets:read listed as pending, authorize refuses a
// request naming it -- alone or beside an open scope -- as invalid_scope at the registered URI, while a request without
// it is VerdictOK; recheck refuses a request carrying it (the redirect half still stands); approve answers
// ErrPendingScope and asks the store for no transaction. CONTROL: the same three with an empty list pass (authorize and
// recheck) and reach the store (approve).
func TestOAuthScope_ASyntheticPendingWordIsRefusedAtEveryCheck(t *testing.T) {
	c, base := authorizeFixture()
	lookup := func(context.Context, uuid.UUID) (Client, error) { return c, nil }
	ask := func(t *testing.T, scope string, pending []string) Authorization {
		t.Helper()
		q := url.Values{}
		for k, v := range base {
			q[k] = append([]string(nil), v...)
		}
		q.Set("scope", scope)
		a, err := authorize(context.Background(), q.Encode(), lookup, pending)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	cases := []struct {
		name, scope string
		pending     []string
		want        Verdict
		errWord     string
	}{
		{"the listed word alone", "timesheets:read", syntheticPending, VerdictRedirectError, ErrorInvalidScope},
		{"the listed word beside an open one", "employees:read timesheets:read", syntheticPending, VerdictRedirectError, ErrorInvalidScope},
		{"a word the list does not hold", "employees:read", syntheticPending, VerdictOK, ""},
		{"CONTROL: the listed word with an empty list", "timesheets:read", nil, VerdictOK, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := ask(t, tc.scope, tc.pending)
			if a.Verdict != tc.want || a.Error != tc.errWord || (a.Verdict == VerdictRedirectError && a.RedirectURI != c.RedirectURIs[0]) {
				t.Fatalf("verdict %v error %q to %q; want %v %q", a.Verdict, a.Error, a.RedirectURI, tc.want, tc.errWord)
			}
		})
	}

	r := Request{ClientID: c.ID, RedirectURI: c.RedirectURIs[0], Scopes: Canonical([]string{ScopeEmployeesRead, ScopeTimesheetsRead})}
	if redirectOK, scopesOK := recheck(c, r, syntheticPending); !redirectOK || scopesOK {
		t.Errorf("recheck with the word listed: redirect %t scopes %t; want true, false", redirectOK, scopesOK)
	}
	if redirectOK, scopesOK := recheck(c, r, nil); !redirectOK || !scopesOK {
		t.Errorf("CONTROL: recheck with an empty list: redirect %t scopes %t; want true, true", redirectOK, scopesOK)
	}

	st := &approveStore{}
	srv, err := NewServer(testKey, st, approveTrail{}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	_, ch := pkcePair(strings.Repeat("v", 43))
	req := Request{ClientID: c.ID, RedirectURI: c.RedirectURIs[0], ResponseType: ResponseTypeCode, Method: MethodS256,
		Challenge: ch, State: "s"}
	for _, scopes := range [][]string{{ScopeTimesheetsRead}, Canonical([]string{ScopeEmployeesRead, ScopeTimesheetsRead})} {
		req.Scopes = scopes
		if _, err := srv.approve(context.Background(), uuid.New(), uuid.New(), req, syntheticPending); !errors.Is(err, ErrPendingScope) || st.calls != 0 {
			t.Fatalf("approve %v with the word listed: %v after %d transaction(s); want ErrPendingScope and none", scopes, err, st.calls)
		}
	}
	if _, err := srv.approve(context.Background(), uuid.New(), uuid.New(), req, nil); !errors.Is(err, errApproveReached) || st.calls != 1 {
		t.Fatalf("CONTROL: approve with an empty list: %v after %d transaction(s); want the store reached once", err, st.calls)
	}

	// The single-word form PendingUserApproval answers from (pendingIn([]string{s}, list); the body is pinned below): the
	// listed word is pending, a word the list does not hold is not, and with an empty list none is.
	for _, tc := range []struct {
		word    string
		pending []string
		want    bool
	}{
		{ScopeTimesheetsRead, syntheticPending, true},
		{ScopeEmployeesRead, syntheticPending, false},
		{"", syntheticPending, false},
		{ScopeTimesheetsRead, nil, false},
	} {
		if got := pendingIn([]string{tc.word}, tc.pending); got != tc.want {
			t.Errorf("pendingIn([%q], %v) = %t, want %t", tc.word, tc.pending, got, tc.want)
		}
	}
}

// gateCheck is one of the gate's three checks: its name, whether it is a method, and the exported entry that must call it
// with the real list.
type gateCheck struct {
	name, entry string
	method      bool
}

var gateChecks = []gateCheck{{"authorize", "Authorize", false}, {"recheck", "Recheck", false}, {"approve", "Approve", true}}

// callName is a call's function name: f for f(...), m for x.m(...).
func callName(c *ast.CallExpr) (string, bool) {
	switch f := c.Fun.(type) {
	case *ast.Ident:
		return f.Name, false
	case *ast.SelectorExpr:
		return f.Sel.Name, true
	}
	return "", false
}

// lastArgIs reports whether c's last argument is the bare identifier name.
func lastArgIs(c *ast.CallExpr, name string) bool {
	if len(c.Args) == 0 {
		return false
	}
	id, ok := c.Args[len(c.Args)-1].(*ast.Ident)
	return ok && id.Name == name
}

// gateFindings reads the package's product sources (file name -> text) and names every way the gate's wiring is off:
// pendingIn called outside the three checks and PendingUserApproval, or by one of the checks with a list other than its
// own parameter `pending`, or not exactly once per check; PendingUserApproval's body other than
// `return pendingIn([]string{s}, pendingUserApproval)` with s its parameter; a check called from anywhere but its exported entry; an entry that does not call its check
// with pendingUserApproval as the last argument.
func gateFindings(files map[string]string) []string {
	var out []string
	fset := token.NewFileSet()
	pendingCalls := map[string]int{}
	entryOK := map[string]bool{}
	predicateOK := false
	for _, name := range slices.Sorted(maps.Keys(files)) {
		f, err := parser.ParseFile(fset, name, files[name], 0)
		if err != nil {
			out = append(out, fmt.Sprintf("%s does not parse: %v", name, err))
			continue
		}
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			fn := fd.Name.Name
			isMethod := fd.Recv != nil
			if fn == "PendingUserApproval" && !isMethod {
				if answersFromTheRealList(fd) {
					predicateOK = true
				} else {
					out = append(out, fmt.Sprintf("%s: PendingUserApproval does not answer pendingIn([]string{s}, pendingUserApproval)", name))
				}
				continue
			}
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				c, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				called, viaSel := callName(c)
				if called == "pendingIn" && !viaSel {
					inCheck := slices.ContainsFunc(gateChecks, func(g gateCheck) bool { return g.name == fn && g.method == isMethod })
					switch {
					case !inCheck:
						out = append(out, fmt.Sprintf("%s: %s calls pendingIn outside the gate's three checks", name, fn))
					case !lastArgIs(c, "pending"):
						out = append(out, fmt.Sprintf("%s: %s calls pendingIn with a list other than its parameter", name, fn))
					default:
						pendingCalls[fn]++
					}
				}
				for _, g := range gateChecks {
					if called != g.name || viaSel != g.method {
						continue
					}
					if fn != g.entry || isMethod != g.method {
						out = append(out, fmt.Sprintf("%s: %s calls %s, which only %s may call", name, fn, g.name, g.entry))
					} else if lastArgIs(c, "pendingUserApproval") {
						entryOK[g.entry] = true
					} else {
						out = append(out, fmt.Sprintf("%s: %s calls %s without pendingUserApproval as the list", name, fn, g.name))
					}
				}
				return true
			})
		}
	}
	if !predicateOK {
		out = append(out, "PendingUserApproval is not pendingIn([]string{s}, pendingUserApproval)")
	}
	for _, g := range gateChecks {
		if pendingCalls[g.name] != 1 {
			out = append(out, fmt.Sprintf("%s calls pendingIn(…, pending) %d time(s), want once", g.name, pendingCalls[g.name]))
		}
		if !entryOK[g.entry] {
			out = append(out, fmt.Sprintf("%s does not call %s with pendingUserApproval", g.entry, g.name))
		}
	}
	return out
}

// answersFromTheRealList reports whether fd's body is exactly `return pendingIn([]string{p}, pendingUserApproval)`, p its
// one parameter.
func answersFromTheRealList(fd *ast.FuncDecl) bool {
	ps := fd.Type.Params.List
	if len(ps) != 1 || len(ps[0].Names) != 1 || len(fd.Body.List) != 1 {
		return false
	}
	ret, ok := fd.Body.List[0].(*ast.ReturnStmt)
	if !ok || len(ret.Results) != 1 {
		return false
	}
	c, ok := ret.Results[0].(*ast.CallExpr)
	if !ok || len(c.Args) != 2 || !lastArgIs(c, "pendingUserApproval") {
		return false
	}
	if name, viaSel := callName(c); name != "pendingIn" || viaSel {
		return false
	}
	lit, ok := c.Args[0].(*ast.CompositeLit)
	if !ok || len(lit.Elts) != 1 {
		return false
	}
	arr, ok := lit.Type.(*ast.ArrayType)
	if !ok || arr.Len != nil {
		return false
	}
	if elt, ok := arr.Elt.(*ast.Ident); !ok || elt.Name != "string" {
		return false
	}
	w, ok := lit.Elts[0].(*ast.Ident)
	return ok && w.Name == ps[0].Names[0].Name
}

// TestOAuthScope_TheGateReadsTheRealList (MEDIUM-1 of O1's lens): the product's Authorize, Recheck and Approve each pass
// pendingUserApproval to their check, each check consults pendingIn once with that list, PendingUserApproval is
// exactly pendingIn([]string{s}, pendingUserApproval) (O1's lens LOW), and nothing else calls either -- so the behaviour
// test above, which feeds pendingIn and the checks a synthetic list, is the behaviour of the real entries and of the
// operator's check. CONTROL: each of six cuts of the real sources (an entry passing nil, a check consulting another
// list, a check that no longer consults it, a second caller of a check, PendingUserApproval answering false or
// consulting another list) is named.
func TestOAuthScope_TheGateReadsTheRealList(t *testing.T) {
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
	if _, ok := files["request.go"]; !ok {
		t.Fatal("PREMISE: request.go is not among the package's sources")
	}
	if got := gateFindings(files); len(got) != 0 {
		t.Fatalf("the pending gate's wiring:\n%s", strings.Join(got, "\n"))
	}
	cuts := []struct{ name, file, from, to string }{
		{"Authorize passes nil", "request.go", "authorize(ctx, rawQuery, lookup, pendingUserApproval)", "authorize(ctx, rawQuery, lookup, nil)"},
		{"recheck consults another list", "request.go", "!pendingIn(r.Scopes, pending)", "!pendingIn(r.Scopes, nil)"},
		{"approve no longer consults the list", "server.go", "if pendingIn(r.Scopes, pending) {", "if false {"},
		{"a second caller of recheck", "request.go", "func Recheck(", "func recheckAgain(c Client, r Request) (bool, bool) { return recheck(c, r, nil) }\n\nfunc Recheck("},
		{"PendingUserApproval answers false", "params.go", "{ return pendingIn([]string{s}, pendingUserApproval) }", "{ return false }"},
		{"PendingUserApproval consults another list", "params.go", "pendingIn([]string{s}, pendingUserApproval)", "pendingIn([]string{s}, nil)"},
	}
	for _, cut := range cuts {
		t.Run(cut.name, func(t *testing.T) {
			if !strings.Contains(files[cut.file], cut.from) {
				t.Fatalf("PREMISE: %s carries %q", cut.file, cut.from)
			}
			mutated := maps.Clone(files)
			mutated[cut.file] = strings.Replace(files[cut.file], cut.from, cut.to, 1)
			if len(gateFindings(mutated)) == 0 {
				t.Error("CONTROL: the cut is not named")
			}
		})
	}
}
