package dbenv

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// recorder is a TB that keeps what it was asked to do instead of doing it.
type recorder struct {
	helper        bool
	skipped       string
	skippedFormat string
	logged        string
	failed        string
}

func (r *recorder) Helper()                          { r.helper = true }
func (r *recorder) Skip(args ...any)                 { r.skipped = fmt.Sprint(args...) }
func (r *recorder) Skipf(format string, args ...any) { r.skippedFormat = fmt.Sprintf(format, args...) }
func (r *recorder) Log(args ...any)                  { r.logged = fmt.Sprint(args...) }
func (r *recorder) Fatalf(format string, args ...any) {
	r.failed = fmt.Sprintf(format, args...)
}

// TestDBEnv_FailsInCIAndSkipsElsewhere is the helper's CONTROL: with CI set, each call fails and
// carries the caller's message. With CI empty, Skip and Skipf skip with that message and Absent
// logs it, and none of them fails.
func TestDBEnv_FailsInCIAndSkipsElsewhere(t *testing.T) {
	const why = "DATABASE_URL not set; run `make test`"
	calls := []struct {
		name string
		call func(tb TB)
		kept func(r *recorder) string // what the call leaves outside CI
	}{
		{"Skip", func(tb TB) { Skip(tb, why) }, func(r *recorder) string { return r.skipped }},
		{"Skipf", func(tb TB) { Skipf(tb, "%s", why) }, func(r *recorder) string { return r.skippedFormat }},
		{"Absent", func(tb TB) { Absent(tb, why) }, func(r *recorder) string { return r.logged }},
	}
	for _, c := range calls {
		t.Run(c.name+"/CI", func(t *testing.T) {
			t.Setenv("CI", "true")
			r := &recorder{}
			c.call(r)
			if !strings.Contains(r.failed, why) || !strings.Contains(r.failed, "CI is set") {
				t.Fatalf("CI set: failed %q, want a failure naming CI and %q", r.failed, why)
			}
			if r.skipped != "" || r.skippedFormat != "" || r.logged != "" {
				t.Fatalf("CI set: skipped %q / %q or logged %q as well as failing", r.skipped, r.skippedFormat, r.logged)
			}
			if !r.helper {
				t.Fatal("Helper was not called: the failure would point at this package, not the test")
			}
		})
		t.Run(c.name+"/local", func(t *testing.T) {
			t.Setenv("CI", "")
			r := &recorder{}
			c.call(r)
			if r.failed != "" {
				t.Fatalf("CI empty: failed %q, want no failure", r.failed)
			}
			if got, all := c.kept(r), r.skipped+r.skippedFormat+r.logged; got != why || all != why {
				t.Fatalf("CI empty: kept %q (all: %q), want the caller's %q once", got, all, why)
			}
		})
	}
}

// goFile is one .go file of the repository, by its slash path from the root.
type goFile struct {
	rel string
	src []byte
}

// repoGoFiles is every .go file under the repository root, without the directories whose name
// starts with a dot (.git, .claude, .tools) and without nested checkouts: a worktree put inside
// this one holds its own copy of every file.
func repoGoFiles(t *testing.T) []goFile {
	t.Helper()
	root := filepath.Join("..", "..")
	var out []goFile
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path == root {
				return nil
			}
			if strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			if _, err := os.Lstat(filepath.Join(path, ".git")); err == nil {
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
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		out = append(out, goFile{rel: filepath.ToSlash(rel), src: src})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// isDBEnvRead reports whether e is os.Getenv or os.LookupEnv of DATABASE_URL or
// DATABASE_MIGRATE_URL, spelled as a string literal (the only spelling the repository uses).
func isDBEnvRead(e ast.Expr) bool {
	call, ok := e.(*ast.CallExpr)
	if !ok || len(call.Args) != 1 {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	if x, ok := sel.X.(*ast.Ident); !ok || x.Name != "os" || (sel.Sel.Name != "Getenv" && sel.Sel.Name != "LookupEnv") {
		return false
	}
	lit, ok := call.Args[0].(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return false
	}
	name, err := strconv.Unquote(lit.Value)
	return err == nil && (name == "DATABASE_URL" || name == "DATABASE_MIGRATE_URL")
}

// envNames is every name fn binds to a DB environment read: `v := os.Getenv(...)`, each side of
// `a, b := os.Getenv(...), os.Getenv(...)`, both names of `v, ok := os.LookupEnv(...)`, and the
// same in a var declaration. It is by spelling, for the whole function; a closure's names count
// for the function that holds it.
func envNames(fn *ast.FuncDecl) map[string]bool {
	names := map[string]bool{}
	bind := func(lhs []ast.Expr, rhs []ast.Expr) {
		switch {
		case len(lhs) == len(rhs):
			for i := range lhs {
				if id, ok := lhs[i].(*ast.Ident); ok && id.Name != "_" && isDBEnvRead(rhs[i]) {
					names[id.Name] = true
				}
			}
		case len(rhs) == 1 && isDBEnvRead(rhs[0]):
			for _, l := range lhs {
				if id, ok := l.(*ast.Ident); ok && id.Name != "_" {
					names[id.Name] = true
				}
			}
		}
	}
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		switch s := n.(type) {
		case *ast.AssignStmt:
			bind(s.Lhs, s.Rhs)
		case *ast.ValueSpec:
			lhs := make([]ast.Expr, len(s.Names))
			for i, id := range s.Names {
				lhs[i] = id
			}
			bind(lhs, s.Values)
		}
		return true
	})
	return names
}

// readsDBEnv reports whether cond reads the DB environment, directly or through a name of names.
func readsDBEnv(cond ast.Expr, names map[string]bool) bool {
	found := false
	ast.Inspect(cond, func(n ast.Node) bool {
		switch e := n.(type) {
		case *ast.CallExpr:
			if isDBEnvRead(e) {
				found = true
			}
		case *ast.Ident:
			if names[e.Name] {
				found = true
			}
		}
		return !found
	})
	return found
}

// envSkips scans one test file. It returns the position of each Skip, Skipf or SkipNow call that
// does not go through this package and sits in the block of an `if` whose condition reads the
// DB environment. It also counts the calls that do go through this package (via).
func envSkips(rel string, src []byte) (bare []string, via int, err error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, rel, src, 0)
	if err != nil {
		return nil, 0, err
	}
	for _, d := range f.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		names := envNames(fn)
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			ifs, ok := n.(*ast.IfStmt)
			if !ok || !readsDBEnv(ifs.Cond, names) {
				return true
			}
			ast.Inspect(ifs.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				switch sel.Sel.Name {
				case "Skip", "Skipf", "SkipNow":
				default:
					return true
				}
				if x, ok := sel.X.(*ast.Ident); ok && x.Name == "dbenv" {
					via++
					return true
				}
				bare = append(bare, fset.Position(call.Pos()).String())
				return true
			})
			return true
		})
	}
	return bare, via, nil
}

// testsEmpty reports whether cond compares a DB environment read, or a name of names, with "".
// It is narrower than readsDBEnv: `if cfg, err = pgxpool.ParseConfig(os.Getenv(...)); err != nil`
// reads the variable but asks about the parse, and its `{ return }` is no silent pass.
func testsEmpty(cond ast.Expr, names map[string]bool) bool {
	isEmpty := func(e ast.Expr) bool {
		lit, ok := e.(*ast.BasicLit)
		return ok && lit.Kind == token.STRING && lit.Value == `""`
	}
	isEnv := func(e ast.Expr) bool {
		if id, ok := e.(*ast.Ident); ok {
			return names[id.Name]
		}
		return isDBEnvRead(e)
	}
	found := false
	ast.Inspect(cond, func(n ast.Node) bool {
		if b, ok := n.(*ast.BinaryExpr); ok && (b.Op == token.EQL || b.Op == token.NEQ) &&
			((isEmpty(b.X) && isEnv(b.Y)) || (isEmpty(b.Y) && isEnv(b.X))) {
			found = true
		}
		return !found
	})
	return found
}

// onlyLogs reports whether block is nothing but bare t.Log / t.Logf calls and result-less returns:
// an arm that, with the variable empty, lets the test pass on its other arms without a word.
func onlyLogs(block *ast.BlockStmt) bool {
	if block == nil || len(block.List) == 0 {
		return false
	}
	for _, st := range block.List {
		switch s := st.(type) {
		case *ast.ReturnStmt:
			if len(s.Results) != 0 {
				return false
			}
		case *ast.ExprStmt:
			call, ok := s.X.(*ast.CallExpr)
			if !ok {
				return false
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || (sel.Sel.Name != "Log" && sel.Sel.Name != "Logf") {
				return false
			}
			if x, ok := sel.X.(*ast.Ident); ok && x.Name == "dbenv" {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// silentArms scans one test file for an `if` that compares a DB variable with "" and whose block,
// or whose else block, only logs and returns (onlyLogs). It also counts the dbenv.Absent calls in
// such arms (absent).
func silentArms(rel string, src []byte) (silent []string, absent int, err error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, rel, src, 0)
	if err != nil {
		return nil, 0, err
	}
	for _, d := range f.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		names := envNames(fn)
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			ifs, ok := n.(*ast.IfStmt)
			if !ok || !testsEmpty(ifs.Cond, names) {
				return true
			}
			arms := []*ast.BlockStmt{ifs.Body}
			if e, ok := ifs.Else.(*ast.BlockStmt); ok {
				arms = append(arms, e)
			}
			for _, arm := range arms {
				if onlyLogs(arm) {
					silent = append(silent, fset.Position(arm.Pos()).String())
				}
				for _, st := range arm.List {
					if es, ok := st.(*ast.ExprStmt); ok {
						if call, ok := es.X.(*ast.CallExpr); ok {
							if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Absent" {
								if x, ok := sel.X.(*ast.Ident); ok && x.Name == "dbenv" {
									absent++
								}
							}
						}
					}
				}
			}
			return true
		})
	}
	return silent, absent, nil
}

// TestDBEnv_EveryEnvSkipGoesThroughHere: no test file skips on an empty DB variable except
// through Skip or Skipf here, and none passes on an empty one with only a log line. A skip written
// as t.Skip inside `if dsn == "" { ... }` (dsn bound to the variable in the same function) or
// `if os.Getenv("DATABASE_URL") == "" { ... }` would skip in CI without a word. So would
// `{ t.Log(...); return }` in that block, or `else { t.Log(...) }` after `if dsn != "" { ... }`:
// those go through dbenv.Absent. Measured when written: 184 skips and 4 such arms through this
// package, none outside it.
//
// What the scan does not see (none of it exists when written): a variable read at package level
// (`var dsn = os.Getenv(...)` outside a function), a helper function that returns the variable
// and is tested by its caller, a name bound in one function and tested in another, and a
// variable named through a constant rather than a string literal.
func TestDBEnv_EveryEnvSkipGoesThroughHere(t *testing.T) {
	files := repoGoFiles(t)
	tests, via, absent := 0, 0, 0
	for _, f := range files {
		if !strings.HasSuffix(f.rel, "_test.go") {
			continue
		}
		tests++
		bare, n, err := envSkips(f.rel, f.src)
		if err != nil {
			t.Fatalf("parse %s: %v", f.rel, err)
		}
		via += n
		for _, at := range bare {
			t.Errorf("%s skips on an empty DB variable with a bare Skip: call dbenv.Skip(t, ...) so that CI fails instead of skipping", at)
		}
		silent, a, err := silentArms(f.rel, f.src)
		if err != nil {
			t.Fatalf("parse %s: %v", f.rel, err)
		}
		absent += a
		for _, at := range silent {
			t.Errorf("%s passes on an empty DB variable with only a log line: call dbenv.Absent(t, ...) so that CI fails instead of passing", at)
		}
	}
	if tests < 1000 {
		t.Fatalf("anti-vacuity: %d test files scanned (1204 when written)", tests)
	}
	if via < 150 {
		t.Fatalf("anti-vacuity: %d skips go through dbenv (184 when written); the scan has stopped seeing them", via)
	}
	if absent < 4 {
		t.Fatalf("anti-vacuity: %d log-only arms go through dbenv.Absent (4 when written); the scan has stopped seeing them", absent)
	}
}

// TestDBEnv_TheScanSeesEverySilentArm is the CONTROL of the log-only arms. Each form is found when
// written with t.Log and passes when it calls dbenv.Absent. Other arms are not the scan's
// business: one that asks about something other than an empty variable, one that returns a value,
// and one that does more than log.
func TestDBEnv_TheScanSeesEverySilentArm(t *testing.T) {
	forms := []struct {
		name   string
		body   string // a function body; LOG stands for the arm's log call
		silent bool   // whether the arm is reported when LOG is a bare log call
		counts bool   // whether a dbenv.Absent call in the arm is counted
	}{
		{"log and return", `a, b := os.Getenv("DATABASE_URL"), os.Getenv("DATABASE_MIGRATE_URL"); if a == "" || b == "" { LOG; return }`, true, true},
		{"direct, log and return", `if os.Getenv("DATABASE_MIGRATE_URL") == "" { LOG; return }`, true, true},
		{"bound, log and return", `dsn := os.Getenv("DATABASE_URL"); if dsn == "" { LOG; return }`, true, true},
		{"else arm", `if owner := os.Getenv("DATABASE_MIGRATE_URL"); owner != "" { use(owner) } else { LOG }`, true, true},
		{"empty first", `dsn := os.Getenv("DATABASE_URL"); if "" == dsn { LOG; return }`, true, true},
		{"not about emptiness", `if _, err := parse(os.Getenv("DATABASE_MIGRATE_URL")); err != nil { LOG; return }`, false, false},
		{"other variable", `v := os.Getenv("TAPPA_ENV"); if v == "" { LOG; return }`, false, false},
		{"does more", `dsn := os.Getenv("DATABASE_URL"); if dsn == "" { LOG; dsn = "x" }; use(dsn)`, false, true},
	}
	logs := []struct {
		call   string
		silent bool
	}{
		{`t.Log("no database")`, true},
		{`t.Logf("no %s", "database")`, true},
		{`dbenv.Absent(t, "no database")`, false},
	}
	for _, f := range forms {
		for _, l := range logs {
			src := "package x\n\nfunc TestX(t *testing.T) {\n\t" + strings.ReplaceAll(f.body, "LOG", l.call) + "\n}\n"
			silent, absent, err := silentArms("x_test.go", []byte(src))
			if err != nil {
				t.Fatalf("%s / %s: %v\n%s", f.name, l.call, err, src)
			}
			wantSilent, wantAbsent := 0, 0
			if f.silent && l.silent {
				wantSilent = 1
			}
			if f.counts && !l.silent {
				wantAbsent = 1
			}
			if len(silent) != wantSilent || absent != wantAbsent {
				t.Errorf("%s / %s: %d silent, %d through Absent; want %d, %d\n%s", f.name, l.call, len(silent), absent, wantSilent, wantAbsent, src)
			}
		}
	}
	// A bare return with the variable empty is as silent as a logged one.
	bareReturn := "package x\n\nfunc TestX(t *testing.T) {\n\tif os.Getenv(\"DATABASE_URL\") == \"\" {\n\t\treturn\n\t}\n}\n"
	if silent, _, err := silentArms("x_test.go", []byte(bareReturn)); err != nil || len(silent) != 1 {
		t.Errorf("a bare return: %v silent (%v), want 1", silent, err)
	}
}

// TestDBEnv_TheScanSeesEveryShape is the scan's CONTROL. Each shape the repository uses is found
// when written bare and passes when it goes through this package. A skip on anything other than
// the DB variables is not the scan's business.
func TestDBEnv_TheScanSeesEveryShape(t *testing.T) {
	shapes := []struct {
		name string
		cond string // a function body up to the `if`'s block
		bare bool   // whether the scan should report it
	}{
		{"bound", `dsn := os.Getenv("DATABASE_URL"); if dsn == ""`, true},
		{"pair", `a, b := os.Getenv("DATABASE_URL"), os.Getenv("DATABASE_MIGRATE_URL"); if a == "" || b == ""`, true},
		{"pair second only", `a, b := os.Getenv("TAPPA_X"), os.Getenv("DATABASE_MIGRATE_URL"); _ = a; if b == ""`, true},
		{"direct", `if os.Getenv("DATABASE_MIGRATE_URL") == ""`, true},
		{"init", `if v := os.Getenv("DATABASE_URL"); v == ""`, true},
		{"lookup", `v, ok := os.LookupEnv("DATABASE_URL"); _ = v; if !ok`, true},
		{"var", `var raw = os.Getenv("DATABASE_URL"); if raw == ""`, true},
		{"other variable", `v := os.Getenv("TAPPA_ENV"); if v == ""`, false},
		{"other condition", `v := os.Getenv("DATABASE_URL"); _ = v; if testing.Short()`, false},
	}
	calls := []struct {
		call string
		bare bool
	}{
		{`t.Skip("no database")`, true},
		{`t.Skipf("no %s", "database")`, true},
		{`t.SkipNow()`, true},
		{`dbenv.Skip(t, "no database")`, false},
		{`dbenv.Skipf(t, "no %s", "database")`, false},
	}
	for _, s := range shapes {
		for _, c := range calls {
			src := "package x\n\nfunc TestX(t *testing.T) {\n\t" + s.cond + " {\n\t\t" + c.call + "\n\t}\n}\n"
			bare, via, err := envSkips("x_test.go", []byte(src))
			if err != nil {
				t.Fatalf("%s / %s: %v\n%s", s.name, c.call, err, src)
			}
			wantBare, wantVia := 0, 0
			if s.bare && c.bare {
				wantBare = 1
			}
			if s.bare && !c.bare {
				wantVia = 1
			}
			if len(bare) != wantBare || via != wantVia {
				t.Errorf("%s / %s: %d bare, %d via dbenv; want %d, %d\n%s", s.name, c.call, len(bare), via, wantBare, wantVia, src)
			}
		}
	}
}

const importPath = "github.com/atknatk/tappa/test/dbenv"

// importsDBEnv reports whether a file imports this package.
func importsDBEnv(rel string, src []byte) (bool, error) {
	f, err := parser.ParseFile(token.NewFileSet(), rel, src, parser.ImportsOnly)
	if err != nil {
		return false, err
	}
	for _, im := range f.Imports {
		if p, _ := strconv.Unquote(im.Path.Value); p == importPath {
			return true, nil
		}
	}
	return false, nil
}

// TestDBEnv_NoProductCodeImportsIt: only test files import this package. A product file that
// did would make the binary's behaviour depend on the CI variable.
//
// CONTROL: the same check finds the import in a synthetic file, so it is not blind.
func TestDBEnv_NoProductCodeImportsIt(t *testing.T) {
	if got, err := importsDBEnv("x.go", []byte("package x\n\nimport \"github.com/atknatk/tappa/test/dbenv\"\n")); err != nil || !got {
		t.Fatalf("CONTROL FAILED: a file importing the package reads as %v (%v)", got, err)
	}
	product := 0
	for _, f := range repoGoFiles(t) {
		if strings.HasSuffix(f.rel, "_test.go") || strings.HasPrefix(f.rel, "test/dbenv/") {
			continue
		}
		product++
		got, err := importsDBEnv(f.rel, f.src)
		if err != nil {
			t.Fatalf("parse %s: %v", f.rel, err)
		}
		if got {
			t.Errorf("%s imports %s; only test files may", f.rel, importPath)
		}
	}
	if product < 500 {
		t.Fatalf("anti-vacuity: %d non-test files scanned (730 when written)", product)
	}
}

// TestDBEnv_AppNameIsPrintableASCIIAndFitsAName: every byte outside printable ASCII becomes '?', and the
// result is cut at 63 bytes (a multi-byte rune cut in half is already two '?').
func TestDBEnv_AppNameIsPrintableASCIIAndFitsAName(t *testing.T) {
	long := strings.Repeat("a", 70)
	for _, c := range []struct{ name, in, want string }{
		{"plain", "TestX/sub_case", "TestX/sub_case"},
		{"a control byte", "Test\tX", "Test?X"},
		{"non-ASCII", "Test/é", "Test/??"},
		{"too long", long, long[:63]},
		{"exactly 63", long[:63], long[:63]},
		{"empty", "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := AppName(c.in); got != c.want {
				t.Errorf("AppName(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}
