package adminauth

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
)

// actorShapeFindings reads Go sources (path -> text) and reports what would let an unverified admin
// become the actor (M17-05, 1st audit round): an `Actor{...}` composite literal anywhere but Manager.Verify
// (internal/adminauth), markActorSQL named anywhere but Actor.Mark (and its declaration), and any type but
// adminauth's Actor with a method Mark(context.Context, pgx.Tx) error -- the shape tenant.CardActor's Mark
// has, so a stand-in for the verified actor would carry it.
func actorShapeFindings(files map[string]string) []string {
	var out []string
	for path, src := range files {
		f, err := parser.ParseFile(token.NewFileSet(), path, src, parser.SkipObjectResolution)
		if err != nil {
			out = append(out, path+": does not parse: "+err.Error())
			continue
		}
		inAdminauth := strings.HasPrefix(path, "internal/adminauth/")
		for _, d := range f.Decls {
			where := "<top>"
			if fd, ok := d.(*ast.FuncDecl); ok {
				where = fd.Name.Name
				if fd.Recv != nil && len(fd.Recv.List) == 1 {
					t := fd.Recv.List[0].Type
					if st, ok := t.(*ast.StarExpr); ok {
						t = st.X
					}
					if id, ok := t.(*ast.Ident); ok {
						where = id.Name + "." + where
						if fd.Name.Name == "Mark" && markShape(fd.Type) && !(inAdminauth && id.Name == "Actor") {
							out = append(out, path+": "+where+" has Actor.Mark's shape -- only adminauth's verified Actor may")
						}
					}
				}
			}
			nodes := []ast.Node{d}
			if gd, ok := d.(*ast.GenDecl); ok && gd.Tok == token.CONST {
				// Only the spec that DECLARES markActorSQL is not a use (2nd audit round: skipping every const
				// declaration let `const forged = markActorSQL` through).
				nodes = nil
				for _, sp := range gd.Specs {
					if vs, ok := sp.(*ast.ValueSpec); ok && inAdminauth &&
						slices.ContainsFunc(vs.Names, func(n *ast.Ident) bool { return n.Name == "markActorSQL" }) {
						continue
					}
					nodes = append(nodes, sp)
				}
			}
			outsideVerify := inAdminauth && where != "Manager.Verify"
			for _, node := range nodes {
				ast.Inspect(node, func(n ast.Node) bool {
					switch v := n.(type) {
					case *ast.CompositeLit:
						if id, ok := v.Type.(*ast.Ident); ok && id.Name == "Actor" && outsideVerify {
							out = append(out, path+": "+where+" builds an Actor -- only Manager.Verify may")
						}
					case *ast.CallExpr:
						// A conversion from a struct of the same fields builds one without a literal.
						if id, ok := v.Fun.(*ast.Ident); ok && id.Name == "Actor" && outsideVerify {
							out = append(out, path+": "+where+" converts to an Actor -- only Manager.Verify may build one")
						}
					case *ast.AssignStmt:
						// 2nd audit round: `var x Actor; x.tenantID = t; x.adminUserID = a` builds one field by field.
						for _, l := range v.Lhs {
							if actorField(l) && outsideVerify {
								out = append(out, path+": "+where+" writes an Actor field -- only Manager.Verify may")
							}
						}
					case *ast.UnaryExpr:
						if v.Op == token.AND && actorField(v.X) && outsideVerify {
							out = append(out, path+": "+where+" takes an Actor field's address -- only Manager.Verify may write one")
						}
					case *ast.Ident:
						if inAdminauth && v.Name == "markActorSQL" && where != "Actor.Mark" {
							out = append(out, path+": "+where+" names markActorSQL -- only Actor.Mark may")
						}
					}
					return true
				})
			}
		}
	}
	sort.Strings(out)
	return out
}

// actorField is a selection of one of Actor's two fields (tenantID, adminUserID); no other adminauth type
// has a field of either name (the scan's premise, checked by the clean tree's zero findings).
func actorField(e ast.Expr) bool {
	for {
		p, ok := e.(*ast.ParenExpr)
		if !ok {
			break
		}
		e = p.X
	}
	s, ok := e.(*ast.SelectorExpr)
	return ok && (s.Sel.Name == "tenantID" || s.Sel.Name == "adminUserID")
}

// markShape is (context.Context, pgx.Tx) error, by the written type names.
func markShape(ft *ast.FuncType) bool {
	sel := func(e ast.Expr, pkg, name string) bool {
		s, ok := e.(*ast.SelectorExpr)
		if !ok {
			return false
		}
		x, ok := s.X.(*ast.Ident)
		return ok && x.Name == pkg && s.Sel.Name == name
	}
	var params []ast.Expr
	for _, f := range ft.Params.List {
		n := len(f.Names)
		if n == 0 {
			n = 1
		}
		for i := 0; i < n; i++ {
			params = append(params, f.Type)
		}
	}
	if len(params) != 2 || !sel(params[0], "context", "Context") || !sel(params[1], "pgx", "Tx") {
		return false
	}
	if ft.Results == nil || len(ft.Results.List) != 1 {
		return false
	}
	id, ok := ft.Results.List[0].Type.(*ast.Ident)
	return ok && id.Name == "error"
}

// actorShapeRepo reads every non-test, non-generated Go file of the product (cmd, internal).
func actorShapeRepo(t *testing.T) map[string]string {
	t.Helper()
	root := filepath.Join("..", "..")
	out := map[string]string{}
	for _, dir := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(root, path)
			rel = filepath.ToSlash(rel)
			if d.IsDir() || !strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, "_test.go") ||
				strings.HasPrefix(rel, "internal/store/") || strings.HasSuffix(rel, "_templ.go") {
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

// TestActorShape_OnlyVerifyMakesOneAndOnlyMarkWritesIt (M17-05, 1st audit round): in the product, an Actor
// is built only in Manager.Verify, markActorSQL is named only in Actor.Mark, and no type but adminauth's
// Actor has Mark(context.Context, pgx.Tx) error -- so tenant.CardActor has one product implementation,
// the verified one (a name scan: tenant cannot import this package's tests, and this package does not
// import tenant). ANTI-VACUITY: the scan finds Verify's literal and Mark's use. MUTATIONS (in the test): a
// second literal, a second use of the statement, and a stand-in type with Mark's shape each give a finding;
// the 2nd audit round added a const taking the statement's value (alone and beside its declaration), an Actor
// built field by field, a field written through its address, and a conversion from a twin struct.
func TestActorShape_OnlyVerifyMakesOneAndOnlyMarkWritesIt(t *testing.T) {
	files := actorShapeRepo(t)
	for _, f := range actorShapeFindings(files) {
		t.Error(f)
	}
	if !strings.Contains(files["internal/adminauth/manager.go"], "actor:        Actor{") ||
		!strings.Contains(files["internal/adminauth/actor.go"], "markActorSQL, a.tenantID") {
		t.Fatal("ANTI-VACUITY: Verify's literal or Mark's use is not where the scan looks")
	}
	for _, m := range []struct{ what, path, src string }{
		{"a second Actor literal", "internal/adminauth/forge.go",
			"package adminauth\nfunc forge() Actor { return Actor{} }\n"},
		{"markActorSQL used elsewhere", "internal/adminauth/forge.go",
			"package adminauth\nfunc forge() string { return markActorSQL }\n"},
		{"a stand-in with Mark's shape", "internal/domain/tenant/fake.go",
			"package tenant\ntype stand struct{}\nfunc (stand) Mark(ctx context.Context, tx pgx.Tx) error { return nil }\n"},
		// The 2nd audit round:
		{"a const taking markActorSQL's value", "internal/adminauth/forge.go",
			"package adminauth\nconst forged = markActorSQL\n"},
		{"a const beside markActorSQL taking its value", "internal/adminauth/forge.go",
			"package adminauth\nconst (\n\tmarkActorSQL = `x`\n\tforged = markActorSQL\n)\n"},
		{"an Actor built field by field", "internal/adminauth/forge.go",
			"package adminauth\nfunc forge(t, a uuid.UUID) Actor { var x Actor; x.tenantID = t; x.adminUserID = a; return x }\n"},
		{"an Actor field written through its address", "internal/adminauth/forge.go",
			"package adminauth\nfunc forge(t uuid.UUID) (x Actor) { p := &x.tenantID; *p = t; return }\n"},
		{"an Actor converted from a struct of its fields", "internal/adminauth/forge.go",
			"package adminauth\ntype twin struct{ tenantID, adminUserID uuid.UUID }\nfunc forge(t, a uuid.UUID) Actor { return Actor(twin{t, a}) }\n"},
	} {
		t.Run(m.what, func(t *testing.T) {
			mut := map[string]string{}
			for k, v := range files {
				mut[k] = v
			}
			mut[m.path] = m.src
			if got := actorShapeFindings(mut); len(got) == 0 {
				t.Errorf("the mutant %s gave no finding", m.path)
			}
		})
	}
}
