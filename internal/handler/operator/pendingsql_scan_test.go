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
// into the real tree's text, the real tree alone being the CONTROL. A place is one function or method, or one top-level
// const, var, type or import spec, keyed by its name ("const registerOAuthClientSQL", "type OAuthClientStore"): a new
// constant in a listed const block or a top-level func variable is its own place, never the listed one's. A top-level
// spec is never gated -- a writer that applies the gate is a function. SQL names match without regard to case, as
// PostgreSQL reads an unquoted name (redline R5c's -i).
//
// KNOWN LIMITS -- what the scan does not see, by name:
//   - A name built from pieces at run time escapes it (the precedent's stated limit).
//   - The SQL-level indirect path: a new op_* function written in a migration that calls either function, called from
//     Go by its own name, is invisible -- db/migrations is not scanned.
//   - Data flow. "Before" is source order inside one function, not control flow, and the scan does not follow values:
//     the gate's result need not be what reaches the write (appScopes over other words, then the posted words written);
//     a rejection need not stop it (appScopes's error ignored); and a gate call inside an earlier, unrelated closure in
//     the same function counts as the gate.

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

// pendingSQLFunctions are the two op_* functions that write an app's allowed scopes, lower case (matched against
// lower-cased text).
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
// and every caller of it must then apply the gate. Every key must be a declaration of the real tree that names one of
// them (the staleness check).
var pendingSQLPlumbing = map[string]string{
	"internal/db/operator.go:const registerOAuthClientSQL":       "the statement's text",
	"internal/db/operator.go:RegisterOAuthClient":                "the wrapper: runs registerOAuthClientSQL with the scopes it is given",
	"internal/db/operatorpool.go:OperatorDB.RegisterOAuthClient": "the pool's delegate to the wrapper",
	"internal/handler/operator/apps.go:type OAuthClientStore":    "the consumer interface: its RegisterOAuthClient method",
}

// pendingSQLGates are the calls that apply the gate: appScopes (which refuses a pending word, pinned below) or the
// pending check itself.
var pendingSQLGates = []string{"appScopes", "PendingUserApproval"}

// pendingUnit is one place the scan judges. body is the function's, where a gate may stand; nil for a top-level spec.
type pendingUnit struct {
	where string
	node  ast.Node
	body  *ast.BlockStmt
}

// pendingUnits splits a declaration into its places: Recv.Name for a method, Name for a function, and one place per
// spec of a const, var, type or import declaration ("const a,b" for a spec naming two).
func pendingUnits(d ast.Decl) []pendingUnit {
	switch v := d.(type) {
	case *ast.FuncDecl:
		where := v.Name.Name
		if v.Recv != nil && len(v.Recv.List) == 1 {
			t := v.Recv.List[0].Type
			if st, ok := t.(*ast.StarExpr); ok {
				t = st.X
			}
			if id, ok := t.(*ast.Ident); ok {
				where = id.Name + "." + where
			}
		}
		return []pendingUnit{{where, v, v.Body}}
	case *ast.GenDecl:
		var out []pendingUnit
		for _, s := range v.Specs {
			switch sp := s.(type) {
			case *ast.ValueSpec:
				names := make([]string, 0, len(sp.Names))
				for _, n := range sp.Names {
					names = append(names, n.Name)
				}
				out = append(out, pendingUnit{v.Tok.String() + " " + strings.Join(names, ","), sp, nil})
			case *ast.TypeSpec:
				out = append(out, pendingUnit{"type " + sp.Name.Name, sp, nil})
			case *ast.ImportSpec:
				out = append(out, pendingUnit{"import " + sp.Path.Value, sp, nil})
			}
		}
		return out
	}
	return nil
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

// pendingScan is one read of the Go files: the findings, the gated namings (the anti-vacuity: the registration is
// one), every place declared ("file:where"), and the namings each plumbing place carries (the staleness check).
type pendingScan struct {
	findings []string
	gated    int
	declared map[string]bool
	plumbed  map[string]int
}

// pendingSQLGoFindings: every Go place that names one of the two functions in a string (any case), or one of
// pendingSQLNames as an identifier or a selection (a call or a method value), that is neither plumbing nor gated -- a
// gate call earlier in the same function.
func pendingSQLGoFindings(files map[string]string) pendingScan {
	scan := pendingScan{declared: map[string]bool{}, plumbed: map[string]int{}}
	for file, src := range files {
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, file, src, parser.SkipObjectResolution)
		if err != nil {
			scan.findings = append(scan.findings, file+": does not parse: "+err.Error())
			continue
		}
		for _, d := range f.Decls {
			for _, u := range pendingUnits(d) {
				place := file + ":" + u.where
				scan.declared[place] = true
				_, plumbing := pendingSQLPlumbing[place]
				gate := pendingFirstGate(u.body)
				ast.Inspect(u.node, func(x ast.Node) bool {
					hit := ""
					switch v := x.(type) {
					case *ast.Ident:
						if slices.Contains(pendingSQLNames, v.Name) {
							hit = v.Name
						}
					case *ast.BasicLit:
						if v.Kind == token.STRING {
							for _, fn := range pendingSQLFunctions {
								if strings.Contains(strings.ToLower(v.Value), fn) {
									hit = fn + " (in a string)"
								}
							}
						}
					}
					if hit == "" {
						return true
					}
					if plumbing {
						scan.plumbed[place]++
						return true
					}
					if gate != token.NoPos && gate < x.Pos() {
						scan.gated++
						return true
					}
					scan.findings = append(scan.findings, place+" names "+hit+" without applying the pending-scope gate "+
						"first (appScopes or oauth.PendingUserApproval earlier in the same function); the SQL accepts every "+
						"pending scope, so this path could put one into an app's allowed set")
					return true
				})
			}
		}
	}
	sort.Strings(scan.findings)
	scan.findings = slices.Compact(scan.findings)
	return scan
}

// pendingStalePlumbing: every key of plumbing that is no declaration of the scanned tree, or one that names nothing
// the scan looks for -- an exemption that no longer exempts what it says.
func pendingStalePlumbing(scan pendingScan, plumbing map[string]string) []string {
	var out []string
	for place := range plumbing {
		switch {
		case !scan.declared[place]:
			out = append(out, "STALE: the plumbing place "+place+" is no declaration of the tree the scan read")
		case scan.plumbed[place] == 0:
			out = append(out, "STALE: the plumbing place "+place+" names neither function nor any of pendingSQLNames")
		}
	}
	sort.Strings(out)
	return out
}

// pendingSQLStatementFindings: every db/queries statement (comment lines dropped) that names either function, in any
// case. sqlc would generate a wrapper the Go list does not know; none is allowed today.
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
					if strings.Contains(strings.ToLower(line), fn) {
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
		for _, u := range pendingUnits(d) {
			if u.where != "appScopes" || u.body == nil {
				continue
			}
			found := false
			ast.Inspect(u.body, func(n ast.Node) bool {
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
// the gate first; no db/queries statement calls either; appScopes calls oauth.PendingUserApproval; every plumbing key is
// a real declaration that names one. ANTI-VACUITY: the registration is found, gated. Today op_set_oauth_client_scopes
// has no product caller: the moment an ungated one appears this test names it.
func TestPendingScopes_EverySQLWriterOfAnAppsScopesIsGated(t *testing.T) {
	goFiles, sqlFiles := pendingRepoGo(t), pendingRepoSQL(t)
	scan := pendingSQLGoFindings(goFiles)
	for _, f := range scan.findings {
		t.Error(f)
	}
	for _, f := range pendingSQLStatementFindings(sqlFiles) {
		t.Error(f)
	}
	for _, f := range pendingStalePlumbing(scan, pendingSQLPlumbing) {
		t.Error(f)
	}
	if !pendingGateIsThePendingCheck(goFiles) {
		t.Error("appScopes (internal/handler/operator/apps.go) no longer calls oauth.PendingUserApproval: the gate this scan " +
			"accepts would refuse no pending scope")
	}
	if scan.gated < 1 {
		t.Errorf("ANTI-VACUITY: %d gated namings; the operator console's registration (Surface.registerApp) is one", scan.gated)
	}
	if !strings.Contains(goFiles["internal/db/operator.go"], "op_register_oauth_client(") {
		t.Error("ANTI-VACUITY: internal/db/operator.go no longer carries op_register_oauth_client's call: the scan reads something else")
	}
	callers := 0
	for _, src := range goFiles {
		low := strings.ToLower(src)
		callers += strings.Count(low, "op_set_oauth_client_scopes(") + strings.Count(src, "SetOAuthClientScopes(")
	}
	t.Logf("op_set_oauth_client_scopes: %d call text(s) in the product's Go (0 when this test was written, 2026-12-25)", callers)
}

// TestPendingScopes_TheScanCatchesAnUngatedCaller is the mutation set, injected into the real tree's text: each
// ungated shape is a finding naming its place; the gated caller is none; the real tree alone is none (the CONTROL).
func TestPendingScopes_TheScanCatchesAnUngatedCaller(t *testing.T) {
	goFiles, sqlFiles := pendingRepoGo(t), pendingRepoSQL(t)
	if s := pendingSQLGoFindings(goFiles); len(s.findings)+len(pendingSQLStatementFindings(sqlFiles)) != 0 {
		t.Fatalf("CONTROL: the real tree has findings: %v", s.findings)
	}
	with := func(edits map[string]string) map[string]string {
		out := map[string]string{}
		for k, v := range goFiles {
			out[k] = v
		}
		for k, v := range edits {
			out[k] = v
		}
		return out
	}
	const (
		editFile = "internal/handler/operator/appscopesedit.go"
		opFile   = "internal/db/operator.go"
		appsFile = "internal/handler/operator/apps.go"
		anchor   = "\tregisterOAuthClientSQL     = `"
	)
	opSrc, appsSrc := goFiles[opFile], goFiles[appsFile]
	if !strings.Contains(opSrc, anchor) {
		t.Fatalf("PREMISE: %s's const block carries %q", opFile, anchor)
	}
	// R1's escape: a new-named constant in the listed const block, a wrapper that runs it, and a handler calling the
	// wrapper without the gate. The constant is its own place, so it is the finding.
	newConst := strings.Replace(opSrc, anchor,
		"\tscopesSQL = `SELECT public.op_set_oauth_client_scopes($1, $2, $3)`\n"+anchor, 1) +
		"\nfunc SetScopes(ctx context.Context, c OperatorConn, scopes []string) error {\n" +
		"\t_, err := c.Exec(ctx, scopesSQL, scopes)\n\treturn err\n}\n"
	for _, m := range []struct {
		what  string
		edits map[string]string
		want  string // a finding's place; "" for none naming a mutated file
	}{
		{"a scopes screen calling the wrapper with the posted words", map[string]string{editFile: "package operator\n" +
			"func (s *Surface) editAppScopes(vs []string) { _ = db.SetOAuthClientScopes(nil, nil, \"\", [16]byte{}, vs) }\n"},
			editFile + ":Surface.editAppScopes"},
		{"the same screen through a method value", map[string]string{editFile: "package operator\n" +
			"func (s *Surface) editAppScopes(vs []string) { f := s.appStore.SetOAuthClientScopes; _ = f }\n"},
			editFile + ":Surface.editAppScopes"},
		{"a raw statement in a handler", map[string]string{editFile: "package operator\n" +
			"const q = `SELECT public.op_set_oauth_client_scopes($1, $2, $3)`\n"},
			editFile + ":const q"},
		{"a raw statement in upper case", map[string]string{editFile: "package operator\n" +
			"const q = `SELECT PUBLIC.OP_SET_OAUTH_CLIENT_SCOPES($1, $2, $3)`\n"},
			editFile + ":const q"},
		{"a new wrapper in internal/db, not on the plumbing list", map[string]string{"internal/db/oauthscopes.go": "package db\n" +
			"const setOAuthClientScopesSQL = `SELECT public.op_set_oauth_client_scopes($1, $2, $3)`\n"},
			"internal/db/oauthscopes.go:const setOAuthClientScopesSQL"},
		{"a generated sqlc wrapper's text", map[string]string{"internal/store/oauthscopes.sql.go": "package store\n" +
			"const setOAuthClientScopes = `-- name: SetOAuthClientScopes :exec\nSELECT public.op_set_oauth_client_scopes($1, $2, $3)`\n"},
			"internal/store/oauthscopes.sql.go:const setOAuthClientScopes"},
		{"the gate after the write", map[string]string{editFile: "package operator\n" +
			"func (s *Surface) editAppScopes(vs []string) { _ = db.SetOAuthClientScopes(nil, nil, \"\", [16]byte{}, vs); _, _ = appScopes(vs) }\n"},
			editFile + ":Surface.editAppScopes"},
		{"a second registration path without the gate", map[string]string{editFile: "package operator\n" +
			"func (s *Surface) quickRegister(vs []string) { _, _ = s.appStore.RegisterOAuthClient(nil, \"\", \"\", nil, vs, \"\", \"\") }\n"},
			editFile + ":Surface.quickRegister"},
		{"a new-named constant in the listed const block, its user ungated", map[string]string{opFile: newConst, editFile: "package operator\n" +
			"func (s *Surface) editAppScopes(vs []string) { _ = db.SetScopes(nil, nil, vs) }\n"},
			opFile + ":const scopesSQL"},
		{"a top-level func variable in apps.go", map[string]string{appsFile: appsSrc + "\nvar quickSet = func(vs []string) {\n" +
			"\t_ = db.SetOAuthClientScopes(nil, nil, \"\", [16]byte{}, vs)\n}\n"},
			appsFile + ":var quickSet"},
		{"a top-level func variable in internal/db/operator.go", map[string]string{opFile: opSrc + "\nvar setScopes = func(ctx context.Context, c OperatorConn, vs []string) error {\n" +
			"\t_, err := c.Exec(ctx, `SELECT public.op_set_oauth_client_scopes($1, $2, $3)`, vs)\n\treturn err\n}\n"},
			opFile + ":var setScopes"},
		// The positive arm: a caller that applies the gate first passes.
		{"a scopes screen that applies appScopes first", map[string]string{editFile: "package operator\n" +
			"func (s *Surface) editAppScopes(vs []string) { scopes, _ := appScopes(vs); _ = db.SetOAuthClientScopes(nil, nil, \"\", [16]byte{}, scopes) }\n"},
			""},
	} {
		t.Run(m.what, func(t *testing.T) {
			findings := pendingSQLGoFindings(with(m.edits)).findings
			all := strings.Join(findings, "\n")
			if m.want == "" {
				for file := range m.edits {
					if strings.Contains(all, file+":") {
						t.Errorf("a finding names %s; findings: %v", file, findings)
					}
				}
				return
			}
			if !strings.Contains(all, m.want+" names ") {
				t.Errorf("no finding at %s; findings: %v", m.want, findings)
			}
		})
	}
	t.Run("a db/queries statement calling op_set_oauth_client_scopes", func(t *testing.T) {
		for _, call := range []string{"public.op_set_oauth_client_scopes", "PUBLIC.OP_SET_OAUTH_CLIENT_SCOPES"} {
			files := map[string]string{}
			for k, v := range sqlFiles {
				files[k] = v
			}
			files["db/queries/operator.sql"] += "\n-- name: SetOAuthClientScopes :exec\nSELECT " + call + "(@session, @client_id, @scopes);\n"
			if f := pendingSQLStatementFindings(files); len(f) != 1 || !strings.Contains(f[0], "SetOAuthClientScopes") {
				t.Errorf("%s: findings %v, want the one statement", call, f)
			}
		}
	})
	t.Run("a stale plumbing key", func(t *testing.T) {
		plumbing := map[string]string{}
		for k, v := range pendingSQLPlumbing {
			plumbing[k] = v
		}
		plumbing[opFile+":const noSuchSQL"] = "no such declaration"
		plumbing[opFile+":const rotateOAuthClientSecretSQL"] = "declared, but names neither function"
		stale := pendingStalePlumbing(pendingSQLGoFindings(goFiles), plumbing)
		if len(stale) != 2 || !strings.Contains(stale[0], "noSuchSQL") || !strings.Contains(stale[1], "rotateOAuthClientSecretSQL") {
			t.Errorf("stale %v, want the two added keys", stale)
		}
	})
	t.Run("appScopes without the pending check", func(t *testing.T) {
		src := goFiles[appsFile]
		if !strings.Contains(src, "oauth.PendingUserApproval(v)") {
			t.Fatal("PREMISE: apps.go's appScopes calls oauth.PendingUserApproval(v)")
		}
		cut := strings.Replace(src, "if oauth.PendingUserApproval(v) {", "if false {", 1)
		if pendingGateIsThePendingCheck(with(map[string]string{appsFile: cut})) {
			t.Error("appScopes without oauth.PendingUserApproval is still read as the pending check")
		}
	})
}
