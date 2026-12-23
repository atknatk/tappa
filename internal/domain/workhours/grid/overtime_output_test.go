package grid_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/atknatk/tappa/internal/domain/overtime"
	"github.com/atknatk/tappa/internal/domain/workhours/grid"
)

// TestOvertime_TheOutputCarriesNoText (M17-38 Kabul 11, choice 13): the reader's answer carries numbers, dates, ids,
// flags and two closed sets -- the eligibility reason and the exemption -- and no other string anywhere in its shape:
// no name, no leave type, no free-text reason can leave the reader. POSITIVE CONTROL: the walk finds the two closed
// sets, and a type with a name field is refused.
func TestOvertime_TheOutputCarriesNoText(t *testing.T) {
	allowed := map[reflect.Type]bool{reflect.TypeFor[overtime.Reason](): true, reflect.TypeFor[overtime.Exemption](): true}
	strs := func(root reflect.Type) []string {
		var out []string
		seen := map[reflect.Type]bool{}
		var walk func(path string, ty reflect.Type)
		walk = func(path string, ty reflect.Type) {
			if seen[ty] {
				return
			}
			seen[ty] = true
			switch ty.Kind() {
			case reflect.String:
				out = append(out, path+" "+ty.String())
			case reflect.Struct:
				for i := range ty.NumField() {
					f := ty.Field(i)
					walk(path+"."+f.Name, f.Type)
				}
			case reflect.Slice, reflect.Array, reflect.Pointer:
				walk(path+"[]", ty.Elem())
			case reflect.Map:
				walk(path+"{key}", ty.Key())
				walk(path+"{}", ty.Elem())
			case reflect.Interface, reflect.Func, reflect.Chan:
				out = append(out, path+" "+ty.String()+" (opaque)")
			}
		}
		walk(root.Name(), root)
		return out
	}

	found := strs(reflect.TypeFor[grid.OvertimePerson]())
	closed := 0
	for _, s := range found {
		name := s[strings.LastIndex(s, " ")+1:]
		switch name {
		case reflect.TypeFor[overtime.Reason]().String(), reflect.TypeFor[overtime.Exemption]().String():
			closed++
		default:
			t.Errorf("the overtime output carries %s: only %v may be text", s, allowed)
		}
	}
	if closed != 2 {
		t.Fatalf("POSITIVE CONTROL FAILED: the walk finds %d closed sets in the output (%v); want the reason and the exemption", closed, found)
	}
	type named struct {
		Month    overtime.MonthResult
		FullName string
	}
	if got := strs(reflect.TypeFor[named]()); !strings.Contains(strings.Join(got, "|"), "named.FullName string") {
		t.Fatalf("POSITIVE CONTROL FAILED: a name field is not found (%v)", got)
	}
}

// TestOvertime_TheReaderLogsNothing (Kabul 11): the reader's file imports no logger and reaches no Service.log -- a
// failure is returned, never written down with a person's figures. POSITIVE CONTROL: a snippet that logs is read as
// logging.
func TestOvertime_TheReaderLogsNothing(t *testing.T) {
	logs := func(f *ast.File) []string {
		var out []string
		for _, imp := range f.Imports {
			if p, _ := strconv.Unquote(imp.Path.Value); p == "log" || p == "log/slog" {
				out = append(out, "imports "+p)
			}
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == "log" {
				out = append(out, "reaches .log")
			}
			return true
		})
		return out
	}
	f, err := parser.ParseFile(token.NewFileSet(), "overtime.go", nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	if got := logs(f); len(got) > 0 {
		t.Errorf("the overtime reader logs: %v", got)
	}
	probe, err := parser.ParseFile(token.NewFileSet(), "probe.go", `package p

import "log/slog"

func (s *S) f() { s.log.Error("x"); slog.Info("y") }
`, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	if got := logs(probe); len(got) != 2 {
		t.Fatalf("POSITIVE CONTROL FAILED: the logging snippet reads as %v", got)
	}
}
