package operator_test

// pendingsql_scan_test.go -- the pending-scope gate's SQL pin (the Faz F security audit's LOW). The gate that keeps a
// scope waiting for the USER's approval out of an app's allowed set lives in Go alone: appScopes refuses a word
// oauth.PendingUserApproval names (apps.go). The two op_* functions that write that set accept every word of the closed
// set, the pending ones included (00175's op_register_oauth_client and op_set_oauth_client_scopes; 00167 and 00173
// before it). So every Go path to either function must pass the gate first. Today op_set_oauth_client_scopes has no
// product caller at all (db/queries/operator.sql says so), and op_register_oauth_client has one: the operator console's
// registration, after appScopes.
//
// The shape is internal/domain/tenant/personaldetails_scan_test.go's (M17-05): a closed list of places, a findings
// function over a map of files, the real tree (no finding, and the anti-vacuity counts), and a mutation set injected
// into the real tree's text, the real tree alone being the CONTROL. It reads the repository's text: a name built from
// pieces at run time escapes it (that precedent's stated limit), and "before" is source order inside one function, not
// control flow.

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
)

// pendingSQLFunctions are the two op_* functions that write an app's allowed scopes.
var pendingSQLFunctions = []string{"op_register_oauth_client", "op_set_oauth_client_scopes"}

// pendingSQLNames are the Go names that reach them: the SQL constants and the wrappers' names. A sqlc wrapper would be
// named by its db/queries statement; no statement names either function today, and one that does is a finding
// (pendingSQLStatementFindings), so its generated names join this list in the change that adds it.
var pendingSQLNames = []string{
	"registerOAuthClientSQL", "RegisterOAuthClient",
	"setOAuthClientScopesSQL", "SetOAuthClientScopes",
}

// pendingSQLPlumbing are the places that may name a function or a name above without the gate: the SQL constant, the
// wrapper and its delegate, and the consumer interface's method -- each passes the scopes it is given, and its callers
// are what the scan judges. The list is closed: a new wrapper of either function is a finding until it is written here,
// and every caller of it must then apply the gate.
var pendingSQLPlumbing = map[string]string{
	"internal/db/operator.go:<top>":                              "registerOAuthClientSQL, the statement's text",
	"internal/db/operator.go:RegisterOAuthClient":                "the wrapper: runs registerOAuthClientSQL with the scopes it is given",
	"internal/db/operatorpool.go:OperatorDB.RegisterOAuthClient": "the pool's delegate to the wrapper",
	"internal/handler/operator/apps.go:<top>":                    "OAuthClientStore's RegisterOAuthClient method (the consumer interface)",
}

// pendingSQLGates are the calls that apply the gate: appScopes (which refuses a pending word, pinned below) or the
// pending check itself.
var pendingSQLGates = []string{"appScopes", "PendingUserApproval"}

// pendingPlace names a declaration: Recv.Name for a method, Name for a function, <top> for anything else.
func pendingPlace(d ast.Decl) (string, *ast.BlockStmt) {
	fd, ok := d.(*ast.FuncDecl)
	if !ok {
		return "<top>", nil
	}
	where := fd.Name.Name
	if fd.Recv != nil && len(fd.Recv.List) == 1 {
		t := fd.Recv.List[0].Type
		if st, ok := t.(*ast.StarExpr); ok {
			t = st.X
		}
		if id, ok := t.(*ast.Ident); ok {
			where = id.Name + "." + where
		}
	}
	return where, fd.Body
}

// pendingFirstGate is the position of the first gate call in body; NoPos when there is none.
func pendingFirstGate(body *ast.BlockStmt) token.Pos {
	first := token.NoPos
	if body == nil {
		return first
	}
	ast.Inspect(body, func(n ast.Node) bool {
		c, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		name := ""
		switch f := c.Fun.(type) {
		case *ast.Ident:
			name = f.Name
		case *ast.SelectorExpr:
			name = f.Sel.Name
		}
		if slices.Contains(pendingSQLGates, name) && (first == token.NoPos || c.Pos() < first) {
			first = c.Pos()
		}
		return true
	})
	return first
}

// pendingSQLGoFindings: every Go place that names one of the two functions in a string, or one of pendingSQLNames as an
// identifier or a selection (a call or a method value), that is neither plumbing nor gated -- a gate call earlier in
// the same function. The second answer counts the gated namings (the anti-vacuity: the registration is one).
func pendingSQLGoFindings(files map[string]string) (findings []string, gated int) {
	for file, src := range files {
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, file, src, parser.SkipObjectResolution)
		if err != nil {
			findings = append(findings, file+": does not parse: "+err.Error())
			continue
		}
		for _, d := range f.Decls {
			where, body := pendingPlace(d)
			_, plumbing := pendingSQLPlumbing[file+":"+where]
			gate := pendingFirstGate(body)
			ast.Inspect(d, func(x ast.Node) bool {
				hit := ""
				switch v := x.(type) {
				case *ast.Ident:
					if slices.Contains(pendingSQLNames, v.Name) {
						hit = v.Name
					}
				case *ast.BasicLit:
					if v.Kind == token.STRING {
						for _, fn := range pendingSQLFunctions {
							if strings.Contains(v.Value, fn) {
								hit = fn + " (in a string)"
							}
						}
					}
				}
				if hit == "" || plumbing {
					return true
				}
				if gate != token.NoPos && gate < x.Pos() {
					gated++
					return true
				}
				findings = append(findings, file+": "+where+" names "+hit+" without applying the pending-scope gate first "+
					"(appScopes or oauth.PendingUserApproval earlier in the same function); the SQL accepts every pending "+
					"scope, so this path could put one into an app's allowed set")
				return true
			})
		}
	}
	sort.Strings(findings)
	return slices.Compact(findings), gated
}

// pendingSQLStatementFindings: every db/queries statement (comment lines dropped) that names either function. sqlc
// would generate a wrapper the Go list does not know; none is allowed today.
func pendingSQLStatementFindings(files map[string]string) []string {
	var out []string
	name := regexp.MustCompile(`(?m)^-- name: (\w+)`)
	for file, src := range files {
		idx := name.FindAllStringSubmatchIndex(src, -1)
		for i, m := range idx {
			end := len(src)
			if i+1 < len(idx) {
				end = idx[i+1][0]
			}
			for _, line := range strings.Split(src[m[1]:end], "\n") {
				if strings.HasPrefix(strings.TrimSpace(line), "--") {
					continue
				}
				for _, fn := range pendingSQLFunctions {
					if strings.Contains(line, fn) {
						out = append(out, file+": "+src[m[2]:m[3]]+" calls "+fn+": sqlc would generate a wrapper no gate "+
							"stands before; add its generated names to pendingSQLNames and gate every caller")
					}
				}
			}
		}
	}
	sort.Strings(out)
	return slices.Compact(out)
}

// pendingRepoGo reads every non-test Go file under cmd, internal and test -- internal/store's generated wrappers
// included, unlike the precedent: a sqlc wrapper names the function in its SQL string.
func pendingRepoGo(t *testing.T) map[string]string {
	t.Helper()
	root := filepath.Join("..", "..", "..")
	out := map[string]string{}
	for _, dir := range []string{"cmd", "internal", "test"} {
		base := filepath.Join(root, dir)
		err := filepath.WalkDir(base, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			// A nested checkout is another tree (cmd/tappa's TestScanScope_EveryTreeWalkIsWiredOrListed).
			if d.IsDir() && path != base {
				if _, e := os.Lstat(filepath.Join(path, ".git")); e == nil {
					return filepath.SkipDir
				}
			}
			rel, _ := filepath.Rel(root, path)
			rel = filepath.ToSlash(rel)
			if d.IsDir() || !strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, "_test.go") {
				return nil
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			out[rel] = string(b)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func pendingRepoSQL(t *testing.T) map[string]string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join("..", "..", "..", "db", "queries", "*.sql"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("read db/queries: %v (%d files)", err, len(paths))
	}
	out := map[string]string{}
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		out["db/queries/"+filepath.Base(p)] = string(b)
	}
	return out
}

// pendingGateIsThePendingCheck reports whether appScopes, in apps.go's text, calls oauth.PendingUserApproval: the gate
// the scan accepts must be the pending check, not only a function of that name.
func pendingGateIsThePendingCheck(files map[string]string) bool {
	const file = "internal/handler/operator/apps.go"
	f, err := parser.ParseFile(token.NewFileSet(), file, files[file], parser.SkipObjectResolution)
	if err != nil {
		return false
	}
	for _, d := range f.Decls {
		if where, body := pendingPlace(d); where == "appScopes" && body != nil {
			found := false
			ast.Inspect(body, func(n ast.Node) bool {
				if c, ok := n.(*ast.CallExpr); ok {
					if s, ok := c.Fun.(*ast.SelectorExpr); ok && s.Sel.Name == "PendingUserApproval" {
						if x, ok := s.X.(*ast.Ident); ok && x.Name == "oauth" {
							found = true
						}
					}
				}
				return true
			})
			return found
		}
	}
	return false
}

// TestPendingScopes_EverySQLWriterOfAnAppsScopesIsGated is the pin over the repository: no Go place names
// op_register_oauth_client or op_set_oauth_client_scopes (or their constants and wrappers) unless it is plumbing or applies
// the gate first; no db/queries statement calls either; appScopes calls oauth.PendingUserApproval. ANTI-VACUITY: the
// registration is found, gated, and the plumbing places all exist. Today op_set_oauth_client_scopes has no product
// caller: the moment an ungated one appears this test names it.
func TestPendingScopes_EverySQLWriterOfAnAppsScopesIsGated(t *testing.T) {
	goFiles, sqlFiles := pendingRepoGo(t), pendingRepoSQL(t)
	findings, gated := pendingSQLGoFindings(goFiles)
	for _, f := range findings {
		t.Error(f)
	}
	for _, f := range pendingSQLStatementFindings(sqlFiles) {
		t.Error(f)
	}
	if !pendingGateIsThePendingCheck(goFiles) {
		t.Error("appScopes (internal/handler/operator/apps.go) no longer calls oauth.PendingUserApproval: the gate this scan " +
			"accepts would refuse no pending scope")
	}
	if gated < 1 {
		t.Errorf("ANTI-VACUITY: %d gated namings; the operator console's registration (Surface.registerApp) is one", gated)
	}
	for place := range pendingSQLPlumbing {
		file := place[:strings.Index(place, ":")]
		if _, ok := goFiles[file]; !ok {
			t.Errorf("ANTI-VACUITY: the plumbing place %s is in no file the scan read (stale entry)", place)
		}
	}
	if !strings.Contains(goFiles["internal/db/operator.go"], "op_register_oauth_client(") {
		t.Error("ANTI-VACUITY: internal/db/operator.go no longer carries op_register_oauth_client's call: the scan reads something else")
	}
	callers := 0
	for _, src := range goFiles {
		for _, name := range []string{"op_set_oauth_client_scopes(", "SetOAuthClientScopes("} {
			callers += strings.Count(src, name)
		}
	}
	t.Logf("op_set_oauth_client_scopes: %d call text(s) in the product's Go (0 when this test was written, 2026-12-25)", callers)
}

// TestPendingScopes_TheScanCatchesAnUngatedCaller is the mutation set, injected into the real tree's text: each
// ungated shape is a finding naming its file; the gated caller is none; the real tree alone is none (the CONTROL).
func TestPendingScopes_TheScanCatchesAnUngatedCaller(t *testing.T) {
	goFiles, sqlFiles := pendingRepoGo(t), pendingRepoSQL(t)
	if f, _ := pendingSQLGoFindings(goFiles); len(f)+len(pendingSQLStatementFindings(sqlFiles)) != 0 {
		t.Fatalf("CONTROL: the real tree has findings: %v", f)
	}
	with := func(file, src string) map[string]string {
		out := map[string]string{}
		for k, v := range goFiles {
			out[k] = v
		}
		out[file] = src
		return out
	}
	const editFile = "internal/handler/operator/appscopesedit.go"
	for _, m := range []struct {
		what, file, src string
		caught          bool
	}{
		{"a scopes screen calling the wrapper with the posted words", editFile,
			"package operator\nfunc (s *Surface) editAppScopes(vs []string) { _ = db.SetOAuthClientScopes(nil, nil, \"\", [16]byte{}, vs) }\n", true},
		{"the same screen through a method value", editFile,
			"package operator\nfunc (s *Surface) editAppScopes(vs []string) { f := s.appStore.SetOAuthClientScopes; _ = f }\n", true},
		{"a raw statement in a handler", editFile,
			"package operator\nconst q = `SELECT public.op_set_oauth_client_scopes($1, $2, $3)`\n", true},
		{"a new wrapper in internal/db, not on the plumbing list", "internal/db/oauthscopes.go",
			"package db\nconst setOAuthClientScopesSQL = `SELECT public.op_set_oauth_client_scopes($1, $2, $3)`\n", true},
		{"a generated sqlc wrapper's text", "internal/store/oauthscopes.sql.go",
			"package store\nconst setOAuthClientScopes = `-- name: SetOAuthClientScopes :exec\nSELECT public.op_set_oauth_client_scopes($1, $2, $3)`\n", true},
		{"the gate after the write", editFile,
			"package operator\nfunc (s *Surface) editAppScopes(vs []string) { _ = db.SetOAuthClientScopes(nil, nil, \"\", [16]byte{}, vs); _, _ = appScopes(vs) }\n", true},
		{"a second registration path without the gate", editFile,
			"package operator\nfunc (s *Surface) quickRegister(vs []string) { _, _ = s.appStore.RegisterOAuthClient(nil, \"\", \"\", nil, vs, \"\", \"\") }\n", true},
		// The positive arm: a caller that applies the gate first passes.
		{"a scopes screen that applies appScopes first", editFile,
			"package operator\nfunc (s *Surface) editAppScopes(vs []string) { scopes, _ := appScopes(vs); _ = db.SetOAuthClientScopes(nil, nil, \"\", [16]byte{}, scopes) }\n", false},
	} {
		t.Run(m.what, func(t *testing.T) {
			findings, _ := pendingSQLGoFindings(with(m.file, m.src))
			hit := strings.Contains(strings.Join(findings, "\n"), m.file+":")
			if hit != m.caught {
				t.Errorf("caught %v, want %v; findings: %v", hit, m.caught, findings)
			}
		})
	}
	t.Run("a db/queries statement calling op_set_oauth_client_scopes", func(t *testing.T) {
		files := map[string]string{}
		for k, v := range sqlFiles {
			files[k] = v
		}
		files["db/queries/operator.sql"] += "\n-- name: SetOAuthClientScopes :exec\nSELECT public.op_set_oauth_client_scopes(@session, @client_id, @scopes);\n"
		if f := pendingSQLStatementFindings(files); len(f) != 1 || !strings.Contains(f[0], "SetOAuthClientScopes") {
			t.Errorf("findings %v, want the one statement", f)
		}
	})
	t.Run("appScopes without the pending check", func(t *testing.T) {
		const file = "internal/handler/operator/apps.go"
		src := goFiles[file]
		if !strings.Contains(src, "oauth.PendingUserApproval(v)") {
			t.Fatal("PREMISE: apps.go's appScopes calls oauth.PendingUserApproval(v)")
		}
		cut := strings.Replace(src, "if oauth.PendingUserApproval(v) {", "if false {", 1)
		if pendingGateIsThePendingCheck(with(file, cut)) {
			t.Error("appScopes without oauth.PendingUserApproval is still read as the pending check")
		}
	})
}
