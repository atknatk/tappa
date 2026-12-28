package tenant

// rmsgate_test.go -- M17-54's gate wiring, as source (the re-lens's LOW; O1's gateFindings is the precedent): each of the
// four panel writers of the connected system's fields calls its gate exactly once -- writeEmployment, SetPayType and
// SaveVenue refuseRMSOwned, Move refuseRMSMove -- and nothing else calls either, but for refuseRMSMove's own delegation to
// refuseRMSOwned. The DB tests (rmsowned_db_test.go) show what a gate does; this pins that the writers still ask it.

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// rmsGateCaller is a function allowed to call a gate: its receiver type ("" for a plain function), its name and the
// gate it calls exactly once.
type rmsGateCaller struct {
	recv, name, gate string
}

var rmsGateCallers = []rmsGateCaller{
	{"Staff", "writeEmployment", "refuseRMSOwned"},
	{"Staff", "SetPayType", "refuseRMSOwned"},
	{"Venues", "SaveVenue", "refuseRMSOwned"},
	{"Staff", "Move", "refuseRMSMove"},
	// The move's gate asks the venue's ref through the same function (rmsowned.go).
	{"", "refuseRMSMove", "refuseRMSOwned"},
}

var rmsGates = []string{"refuseRMSOwned", "refuseRMSMove"}

// rmsRecvName is a method's receiver type name ("" for a function).
func rmsRecvName(fd *ast.FuncDecl) string {
	if fd.Recv == nil || len(fd.Recv.List) == 0 {
		return ""
	}
	t := fd.Recv.List[0].Type
	if s, ok := t.(*ast.StarExpr); ok {
		t = s.X
	}
	if id, ok := t.(*ast.Ident); ok {
		return id.Name
	}
	return "?"
}

// rmsGateFindings reads the package's product sources (file name -> text) and names every way the wiring is off: a gate
// called by a function that is not its listed caller (closures inside a function count as the function), a listed caller
// that calls its gate other than exactly once, or a listed caller that is not there.
func rmsGateFindings(files map[string]string) []string {
	var out []string
	fset := token.NewFileSet()
	calls := map[rmsGateCaller]int{}
	seen := map[rmsGateCaller]bool{}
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
			recv, fn := rmsRecvName(fd), fd.Name.Name
			for _, c := range rmsGateCallers {
				if c.recv == recv && c.name == fn {
					seen[c] = true
				}
			}
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				id, ok := call.Fun.(*ast.Ident)
				if !ok || !slices.Contains(rmsGates, id.Name) {
					return true
				}
				me := rmsGateCaller{recv, fn, id.Name}
				if !slices.Contains(rmsGateCallers, me) {
					out = append(out, fmt.Sprintf("%s: %s.%s calls %s, which is not its listed caller", name, recv, fn, id.Name))
					return true
				}
				calls[me]++
				return true
			})
		}
	}
	for _, c := range rmsGateCallers {
		switch {
		case !seen[c]:
			out = append(out, fmt.Sprintf("%s.%s is not among the sources", c.recv, c.name))
		case calls[c] != 1:
			out = append(out, fmt.Sprintf("%s.%s calls %s %d time(s), want once", c.recv, c.name, c.gate, calls[c]))
		}
	}
	return out
}

// TestRMSGate_EachWriterAsksItsGateOnceAndNothingElseDoes: the package's product sources pass. CONTROL: each named cut --
// a writer's gate call taken out (one per writer), a second call in a writer, and a gate called from elsewhere -- is
// named; a PREMISE before each holds that the cut's text is in its file exactly once, so the cut applies.
func TestRMSGate_EachWriterAsksItsGateOnceAndNothingElseDoes(t *testing.T) {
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
	for _, want := range []string{"employeecard.go", "payperiods.go", "venue.go", "staff.go", "rmsowned.go"} {
		if _, ok := files[want]; !ok {
			t.Fatalf("PREMISE: %s is not among the package's sources", want)
		}
	}
	if got := rmsGateFindings(files); len(got) != 0 {
		t.Fatalf("the connected system's gate wiring:\n%s", strings.Join(got, "\n"))
	}
	cuts := []struct{ name, file, from, to string }{
		{"writeEmployment no longer asks", "employeecard.go", "refuseRMSOwned(ctx, q, tenantID, ref.ExternalRef)", "error(nil)"},
		{"SetPayType no longer asks", "payperiods.go", "refuseRMSOwned(ctx, q, tenantID, person.ExternalRef)", "error(nil)"},
		{"SaveVenue no longer asks", "venue.go", "refuseRMSOwned(ctx, q, c.TenantID, before.ExternalRef)", "error(nil)"},
		{"Move no longer asks", "staff.go", "refuseRMSMove(ctx, q, c)", "error(nil)"},
		{"refuseRMSMove no longer asks the venue's ref", "rmsowned.go", "return refuseRMSOwned(ctx, q, c.TenantID, target.ExternalRef)", "return nil"},
		{"Move asks twice", "staff.go", "refuseRMSMove(ctx, q, c)", "errors.Join(refuseRMSMove(ctx, q, c), refuseRMSMove(ctx, q, c))"},
		{"a second caller of refuseRMSOwned", "rmsowned.go", "func refuseRMSMove(",
			"func rmsSecondCaller() error { return refuseRMSOwned(nil, nil, uuid.Nil, nil) }\n\nfunc refuseRMSMove("},
		{"a second caller of refuseRMSMove", "rmsowned.go", "func refuseRMSMove(",
			"func rmsSecondMover() error { return refuseRMSMove(nil, nil, MoveCommand{}) }\n\nfunc refuseRMSMove("},
	}
	for _, cut := range cuts {
		t.Run(cut.name, func(t *testing.T) {
			if n := strings.Count(files[cut.file], cut.from); n != 1 {
				t.Fatalf("PREMISE: %s carries %q %d time(s), want once", cut.file, cut.from, n)
			}
			mutated := maps.Clone(files)
			mutated[cut.file] = strings.Replace(files[cut.file], cut.from, cut.to, 1)
			if mutated[cut.file] == files[cut.file] {
				t.Fatal("PREMISE: the cut changed nothing")
			}
			if len(rmsGateFindings(mutated)) == 0 {
				t.Error("CONTROL: the cut is not named")
			}
		})
	}
}
