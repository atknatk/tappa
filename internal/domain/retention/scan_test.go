package retention

// scan_test.go -- the M16-63 card's source scan [H63-a]: the package's product Go and db/queries/retention.sql hold no
// write path, by five rules and the read-only structure, each red on a control planted into the real tree's text.
//
// WHAT IT PROVES AND WHAT IT DOES NOT. It says "the package's source carries no write statement and every read goes
// through readOnlyTenant"; it does not prove the run (a name built at run time escapes a text scan). The run's half is
// the DB test's 25006: readOnlyTenant's transaction refuses a write.

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// scanImports are the package's allowed imports (a5): no other domain package, no HTTP. internal/config is there for
// one name, the ceiling (scanPackageNames).
var scanImports = []string{
	"context", "errors", "fmt", "log/slog", "time",
	"github.com/google/uuid", "github.com/jackc/pgx/v5",
	"github.com/atknatk/tappa/internal/config",
	"github.com/atknatk/tappa/internal/db", "github.com/atknatk/tappa/internal/store",
}

// scanStore are the store methods the package may call (a3) -- retention.sql's names, one for one.
var scanStore = []string{"MarkRetentionReadOnly", "CountRetentionReach"}

// scanPackageNames are the names the package may take from db, pgx and config (a3): the transaction's type and the
// no-row error -- no pool, no other transaction runner, no batch -- and config's day ceiling alone (Q13 S1): no period,
// no switch, no Load.
var scanPackageNames = map[string][]string{"db": {"TxFunc"}, "pgx": {"Tx", "ErrNoRows"}, "config": {"RetentionDaysMax"}}

// scanRawCalls are the pgx methods that take SQL text or a raw write (a4).
var scanRawCalls = []string{"Query", "QueryRow", "Exec", "SendBatch", "CopyFrom", "Prepare"}

var (
	scanWriteVerb  = regexp.MustCompile(`(?i)\b(?:insert|update|delete|truncate|merge)\b`)
	scanNameHeader = regexp.MustCompile(`(?m)^-- name: (\w+)`)
	scanBlockNote  = regexp.MustCompile(`(?s)/\*.*?\*/`)
)

// scanSources are the package's non-test Go files (by base name) and retention.sql's text.
func scanSources(t *testing.T) (map[string]string, string) {
	t.Helper()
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
	sql, err := os.ReadFile(filepath.Join("..", "..", "..", "db", "queries", "retention.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("PREMISE: the package has no product Go file")
	}
	return files, string(sql)
}

// scanSQLFindings: a1 (every statement starts with SELECT and carries no write verb) and a3's SQL half (the
// statement names are scanStore exactly). Comment lines and block comments are not the statement.
func scanSQLFindings(sql string) []string {
	var out []string
	heads := scanNameHeader.FindAllStringSubmatchIndex(sql, -1)
	if len(heads) == 0 {
		return []string{"a1: retention.sql holds no named statement (the scan reads something else)"}
	}
	var names []string
	for i, h := range heads {
		end := len(sql)
		if i+1 < len(heads) {
			end = heads[i+1][0]
		}
		name := sql[h[2]:h[3]]
		names = append(names, name)
		var body []string
		for _, line := range strings.Split(sql[h[1]:end], "\n") {
			if !strings.HasPrefix(strings.TrimSpace(line), "--") {
				body = append(body, line)
			}
		}
		// The header line's tail (":one", ":exec") is not the statement.
		text := scanBlockNote.ReplaceAllString(strings.Join(body[1:], "\n"), " ")
		if !strings.HasPrefix(strings.ToUpper(strings.TrimSpace(text)), "SELECT") {
			out = append(out, "a1: "+name+" does not start with SELECT")
		}
		if m := scanWriteVerb.FindString(text); m != "" {
			out = append(out, "a1: "+name+" carries the write verb "+m)
		}
	}
	slices.Sort(names)
	want := slices.Clone(scanStore)
	slices.Sort(want)
	if !slices.Equal(names, want) {
		out = append(out, "a3: retention.sql's statements are "+strings.Join(names, ", ")+", not the allow-list "+strings.Join(want, ", "))
	}
	return out
}

// isStoreNew reports whether n is a call of store.New.
func isStoreNew(n ast.Node) bool {
	c, ok := n.(*ast.CallExpr)
	if !ok {
		return false
	}
	s, ok := c.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	id, ok := s.X.(*ast.Ident)
	return ok && id.Name == "store" && s.Sel.Name == "New"
}

// inFunc is the name of the function declaration enclosing the stack's top ("" at file level).
func inFunc(stack []ast.Node) string {
	for _, n := range stack {
		if fd, ok := n.(*ast.FuncDecl); ok {
			return fd.Name.Name
		}
	}
	return ""
}

// inReadOnlyArg reports whether the stack's top is inside a function literal handed to readOnlyTenant.
func inReadOnlyArg(stack []ast.Node) bool {
	for i := 0; i+1 < len(stack); i++ {
		c, ok := stack[i].(*ast.CallExpr)
		if !ok {
			continue
		}
		if id, ok := c.Fun.(*ast.Ident); !ok || id.Name != "readOnlyTenant" {
			continue
		}
		if lit, ok := stack[i+1].(*ast.FuncLit); ok && slices.ContainsFunc(c.Args, func(a ast.Expr) bool { return a == lit }) {
			return true
		}
	}
	return false
}

// callsStore reports whether n contains a store.New(...).method call.
func callsStore(n ast.Node, method string) bool {
	found := false
	ast.Inspect(n, func(x ast.Node) bool {
		if c, ok := x.(*ast.CallExpr); ok {
			if s, ok := c.Fun.(*ast.SelectorExpr); ok && isStoreNew(s.X) && s.Sel.Name == method {
				found = true
			}
		}
		return !found
	})
	return found
}

// scanGoFindings: a2 (no write verb in a string literal), a3's Go half (store.New is called only to call an allowed
// method on it at once; store's other names are the allowed statements' params and rows), a4 (no raw SQL call), a5
// (imports), and r (the read-only structure: one WithTenant call, in readOnlyTenant, whose function's first statement
// is MarkRetentionReadOnly; MarkRetentionReadOnly only there; CountRetentionReach only in a function handed to
// readOnlyTenant).
func scanGoFindings(files map[string]string) []string {
	var out []string
	storeNames := []string{"New"}
	for _, s := range scanStore {
		storeNames = append(storeNames, s, s+"Params", s+"Row")
	}
	withTenant := 0
	for _, name := range slices.Sorted(maps.Keys(files)) {
		f, err := parser.ParseFile(token.NewFileSet(), name, files[name], parser.SkipObjectResolution)
		if err != nil {
			out = append(out, name+": does not parse: "+err.Error())
			continue
		}
		for _, imp := range f.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			if !slices.Contains(scanImports, path) {
				out = append(out, "a5: "+name+" imports "+path)
			}
			// A renamed, dot or blank import would hide store, db or pgx from the rules below, which read them by name.
			if imp.Name != nil {
				out = append(out, "a5: "+name+" imports "+path+" as "+imp.Name.Name)
			}
		}
		direct := map[ast.Node]bool{}
		var calls []ast.Node
		var stack []ast.Node
		ast.Inspect(f, func(n ast.Node) bool {
			if n == nil {
				stack = stack[:len(stack)-1]
				return true
			}
			stack = append(stack, n)
			switch v := n.(type) {
			case *ast.BasicLit:
				if v.Kind == token.STRING {
					s, err := strconv.Unquote(v.Value)
					if err != nil {
						s = v.Value
					}
					if m := scanWriteVerb.FindString(s); m != "" {
						out = append(out, "a2: "+name+" has a string literal with the write verb "+m)
					}
				}
			case *ast.SelectorExpr:
				if id, ok := v.X.(*ast.Ident); ok && id.Name == "store" && !slices.Contains(storeNames, v.Sel.Name) {
					out = append(out, "a3: "+name+" names store."+v.Sel.Name)
				}
				if id, ok := v.X.(*ast.Ident); ok {
					if allowed, listed := scanPackageNames[id.Name]; listed && !slices.Contains(allowed, v.Sel.Name) {
						out = append(out, "a3: "+name+" names "+id.Name+"."+v.Sel.Name)
					}
				}
			case *ast.CallExpr:
				if isStoreNew(v) {
					calls = append(calls, v)
				}
				s, ok := v.Fun.(*ast.SelectorExpr)
				if !ok {
					break
				}
				where := inFunc(stack)
				if isStoreNew(s.X) {
					direct[s.X] = true
					if !slices.Contains(scanStore, s.Sel.Name) {
						out = append(out, "a3: "+name+" calls store's "+s.Sel.Name)
					}
					if s.Sel.Name == "MarkRetentionReadOnly" && where != "readOnlyTenant" {
						out = append(out, "r: "+name+" calls MarkRetentionReadOnly in "+where+", not in readOnlyTenant")
					}
					if s.Sel.Name == "CountRetentionReach" && !inReadOnlyArg(stack) {
						out = append(out, "r: "+name+" calls CountRetentionReach outside a function handed to readOnlyTenant")
					}
				}
				if slices.Contains(scanRawCalls, s.Sel.Name) {
					out = append(out, "a4: "+name+" calls ."+s.Sel.Name+"(")
				}
				if strings.HasPrefix(s.Sel.Name, "WithTenant") {
					withTenant++
					if s.Sel.Name != "WithTenant" || where != "readOnlyTenant" {
						out = append(out, "r: "+name+" calls ."+s.Sel.Name+" in "+where+", not in readOnlyTenant")
					} else if len(v.Args) == 0 {
						out = append(out, "r: readOnlyTenant's WithTenant takes no function")
					} else if lit, ok := v.Args[len(v.Args)-1].(*ast.FuncLit); !ok || len(lit.Body.List) == 0 ||
						!callsStore(lit.Body.List[0], "MarkRetentionReadOnly") {
						out = append(out, "r: readOnlyTenant's first statement is not MarkRetentionReadOnly")
					}
				}
			}
			return true
		})
		for _, c := range calls {
			if !direct[c] {
				out = append(out, "a3: "+name+" keeps a store.New querier instead of calling an allowed method on it at once")
			}
		}
	}
	if withTenant != 1 {
		out = append(out, "r: the package calls WithTenant "+strconv.Itoa(withTenant)+" times, want once (readOnlyTenant)")
	}
	slices.Sort(out)
	return out
}

// TestRetentionScan_ThePackageHoldsNoWritePath: the real tree has no finding; each rule is red on its planted
// control (a CONTROL that stays green fails the test).
func TestRetentionScan_ThePackageHoldsNoWritePath(t *testing.T) {
	files, sql := scanSources(t)
	if _, ok := files["count.go"]; !ok {
		t.Fatal("PREMISE: count.go is not read (the scan reads something else)")
	}
	for _, f := range append(scanSQLFindings(sql), scanGoFindings(files)...) {
		t.Error(f)
	}

	// plant is the real tree with one file's text changed (old must be there once) or a file added (old == "").
	plant := func(t *testing.T, file, old, new string) map[string]string {
		t.Helper()
		out := map[string]string{}
		for k, v := range files {
			out[k] = v
		}
		if old == "" {
			out[file] = new
			return out
		}
		if n := strings.Count(out[file], old); n != 1 {
			t.Fatalf("PREMISE: %s holds %q %d times, want once", file, old, n)
		}
		out[file] = strings.Replace(out[file], old, new, 1)
		return out
	}
	const storeImport = `"github.com/atknatk/tappa/internal/store"`
	goControls := []struct {
		name, rule, file, old, new string
	}{
		{"a write verb in a string", "a2", "plant.go", "", "package retention\n\nconst planted = \"UPDATE employees SET status = 'active'\"\n"},
		{"another store method", "a3", "count.go", "store.New(tx).MarkRetentionReadOnly(ctx)", "store.New(tx).RecordAuditEvent(ctx)"},
		{"a kept querier", "a3", "plant.go", "", "package retention\n\nfunc planted(tx any) { q := store.New(tx); _ = q }\n"},
		{"another store name", "a3", "plant.go", "", "package retention\n\nvar planted store.InsertAuditEventParams\n"},
		{"a raw Exec", "a4", "plant.go", "", "package retention\n\nfunc planted(tx any) { _, _ = tx.Exec(nil, \"SELECT 1\") }\n"},
		{"a raw QueryRow", "a4", "plant.go", "", "package retention\n\nfunc planted(tx any) { _ = tx.QueryRow(nil, \"SELECT 1\") }\n"},
		{"a domain import", "a5", "count.go", storeImport, storeImport + "\n\t\"github.com/atknatk/tappa/internal/domain/tenant\""},
		{"an HTTP import", "a5", "count.go", storeImport, storeImport + "\n\t\"net/http\""},
		{"store renamed", "a5", "count.go", storeImport, "st " + storeImport},
		{"store as a dot import", "a5", "count.go", storeImport, ". " + storeImport},
		{"db's pool", "a3", "plant.go", "", "package retention\n\nvar planted *db.DB\n"},
		{"db's other runner", "a3", "plant.go", "", "package retention\n\nvar planted = db.WithTenantIn\n"},
		{"pgx's own transaction runner", "a3", "plant.go", "", "package retention\n\nvar planted = pgx.BeginFunc\n"},
		{"the count in a plain WithTenant", "r", "count.go", "err := readOnlyTenant(ctx, c.data, tenant, func(", "err := c.data.WithTenant(ctx, tenant, func("},
		{"a second transaction", "r", "plant.go", "", "package retention\n\nfunc planted(d Database) { _ = d.WithTenantIn(nil, nil, nil) }\n"},
		{"the mark after the work", "r", "count.go",
			"if err := store.New(tx).MarkRetentionReadOnly(ctx); err != nil {\n\t\t\treturn fmt.Errorf(\"retention: read-only: %w\", err)\n\t\t}\n\t\treturn fn(ctx, tx)",
			"if err := fn(ctx, tx); err != nil {\n\t\t\treturn err\n\t\t}\n\t\treturn store.New(tx).MarkRetentionReadOnly(ctx)"},
	}
	for _, c := range goControls {
		t.Run("CONTROL "+c.name, func(t *testing.T) {
			got := scanGoFindings(plant(t, c.file, c.old, c.new))
			if !slices.ContainsFunc(got, func(f string) bool { return strings.HasPrefix(f, c.rule+": ") }) {
				t.Errorf("the plant leaves rule %s green: %q", c.rule, got)
			}
		})
	}
	sqlControls := []struct {
		name, rule, sql string
	}{
		{"a DELETE statement", "a1", sql + "\n-- name: DropRetention :exec\nDELETE FROM employees WHERE tenant_id = $1;\n"},
		{"a write inside a SELECT", "a1", strings.Replace(sql, "SELECT pg_catalog.set_config", "WITH gone AS (DELETE FROM audit_log RETURNING 1) SELECT pg_catalog.set_config", 1)},
		{"a write behind a block comment", "a1", strings.Replace(sql, "SELECT pg_catalog.set_config", "/* SELECT */ TRUNCATE audit_log; SELECT pg_catalog.set_config", 1)},
		{"a statement off the allow-list", "a3", sql + "\n-- name: ListRetentionPeople :many\nSELECT e.id FROM employees e WHERE e.tenant_id = $1;\n"},
	}
	for _, c := range sqlControls {
		t.Run("CONTROL "+c.name, func(t *testing.T) {
			if c.sql == sql {
				t.Fatal("PREMISE: the plant changed nothing")
			}
			got := scanSQLFindings(c.sql)
			if !slices.ContainsFunc(got, func(f string) bool { return strings.HasPrefix(f, c.rule+": ") }) {
				t.Errorf("the plant leaves rule %s green: %q", c.rule, got)
			}
		})
	}
}
