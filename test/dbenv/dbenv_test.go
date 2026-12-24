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
	failed        string
}

func (r *recorder) Helper()                          { r.helper = true }
func (r *recorder) Skip(args ...any)                 { r.skipped = fmt.Sprint(args...) }
func (r *recorder) Skipf(format string, args ...any) { r.skippedFormat = fmt.Sprintf(format, args...) }
func (r *recorder) Fatalf(format string, args ...any) {
	r.failed = fmt.Sprintf(format, args...)
}

// TestDBEnv_FailsInCIAndSkipsElsewhere is the helper's CONTROL: with CI set, both calls fail and
// carry the caller's message. With CI empty, they skip with that message and fail nothing.
func TestDBEnv_FailsInCIAndSkipsElsewhere(t *testing.T) {
	const why = "DATABASE_URL not set; run `make test`"
	calls := []struct {
		name string
		call func(tb TB)
	}{
		{"Skip", func(tb TB) { Skip(tb, why) }},
		{"Skipf", func(tb TB) { Skipf(tb, "%s", why) }},
	}
	for _, c := range calls {
		t.Run(c.name+"/CI", func(t *testing.T) {
			t.Setenv("CI", "true")
			r := &recorder{}
			c.call(r)
			if !strings.Contains(r.failed, why) || !strings.Contains(r.failed, "CI is set") {
				t.Fatalf("CI set: failed %q, want a failure naming CI and %q", r.failed, why)
			}
			if r.skipped != "" || r.skippedFormat != "" {
				t.Fatalf("CI set: skipped %q / %q as well as failing", r.skipped, r.skippedFormat)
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
				t.Fatalf("CI empty: failed %q, want a skip", r.failed)
			}
			if got := r.skipped + r.skippedFormat; got != why {
				t.Fatalf("CI empty: skipped with %q, want the caller's %q", got, why)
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

// TestDBEnv_EveryEnvSkipGoesThroughHere: no test file skips on an empty DB variable except
// through Skip or Skipf here. A skip written as t.Skip inside `if dsn == "" { ... }` (dsn bound
// to the variable in the same function) or `if os.Getenv("DATABASE_URL") == "" { ... }` would
// skip in CI without a word. Measured when written: 184 calls through this package, none
// outside it.
func TestDBEnv_EveryEnvSkipGoesThroughHere(t *testing.T) {
	files := repoGoFiles(t)
	tests, via := 0, 0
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
	}
	if tests < 1000 {
		t.Fatalf("anti-vacuity: %d test files scanned (1204 when written)", tests)
	}
	if via < 150 {
		t.Fatalf("anti-vacuity: %d skips go through dbenv (184 when written); the scan has stopped seeing them", via)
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
