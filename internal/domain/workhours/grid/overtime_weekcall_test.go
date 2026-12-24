package grid_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"
)

const ledgerPkg = "github.com/atknatk/tappa/internal/domain/ledger"

// weekRangeCalls counts, per function of f, the ledger.ParityDays calls whose range argument (the third) is w.Range()
// for the value w of a `range` over the month's weeks -- a `.Weeks()` call, or a variable assigned one in the same
// function. Every other ParityDays call is counted in other.
func weekRangeCalls(f *ast.File) (perWeek, other map[string]int) {
	perWeek, other = map[string]int{}, map[string]int{}
	names, dot := localNames(f, ledgerPkg)
	isParityDays := func(fun ast.Expr) bool {
		switch x := fun.(type) {
		case *ast.SelectorExpr:
			id, ok := x.X.(*ast.Ident)
			if !ok || x.Sel.Name != "ParityDays" {
				return false
			}
			for _, n := range names {
				if id.Name == n {
					return true
				}
			}
		case *ast.Ident:
			return dot && x.Name == "ParityDays"
		}
		return false
	}
	isWeeksCall := func(e ast.Expr) bool {
		c, ok := e.(*ast.CallExpr)
		if !ok {
			return false
		}
		s, ok := c.Fun.(*ast.SelectorExpr)
		return ok && s.Sel.Name == "Weeks" && len(c.Args) == 0
	}
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		name := funcName(fn)
		weeksVars := map[string]bool{}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			if a, ok := n.(*ast.AssignStmt); ok && len(a.Lhs) == len(a.Rhs) {
				for i, l := range a.Lhs {
					if id, ok := l.(*ast.Ident); ok && isWeeksCall(a.Rhs[i]) {
						weeksVars[id.Name] = true
					}
				}
			}
			return true
		})
		counted := map[*ast.CallExpr]bool{}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			r, ok := n.(*ast.RangeStmt)
			if !ok {
				return true
			}
			v, ok := r.Value.(*ast.Ident)
			if !ok {
				return true
			}
			over := isWeeksCall(r.X)
			if id, ok := r.X.(*ast.Ident); ok && weeksVars[id.Name] {
				over = true
			}
			if !over {
				return true
			}
			ast.Inspect(r.Body, func(n ast.Node) bool {
				c, ok := n.(*ast.CallExpr)
				if !ok || !isParityDays(c.Fun) || len(c.Args) < 3 {
					return true
				}
				arg, ok := c.Args[2].(*ast.CallExpr)
				if !ok || len(arg.Args) != 0 {
					return true
				}
				if s, ok := arg.Fun.(*ast.SelectorExpr); ok && s.Sel.Name == "Range" {
					if id, ok := s.X.(*ast.Ident); ok && id.Name == v.Name {
						counted[c] = true
					}
				}
				return true
			})
			return true
		})
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			if c, ok := n.(*ast.CallExpr); ok && isParityDays(c.Fun) {
				if counted[c] {
					perWeek[name]++
				} else {
					other[name]++
				}
			}
			return true
		})
	}
	return perWeek, other
}

// TestOvertime_TheReaderAsksParityDaysOncePerWeek (the third eye's pin on M17-38 choice 6): the reader's worked minutes
// and each week's Unbucketed come from ONE ledger.ParityDays call per week of the month, over that week's Range -- the
// call TestOvertimeWeeks_AnUnbucketedPunchMarksOnlyTheWeeksItCouldFallIn measures. One month-wide call would mark every
// week incomplete for one unbucketed punch, and that test, which builds its own loop, would stay green; this scan reads
// the reader's source. Its one other call (the read window: the no-punches signal) is the window's, named here so a
// second is a decision (the partner bit's was removed with OvertimePerson.PartnerPunches, the lens's review of
// 2026-12-24).
//
// POSITIVE CONTROLS (sources in the test): a month-wide call, a loop over the weeks with the window's range, and a loop
// over something other than the weeks each count no per-week call; the reader's own shape counts one.
func TestOvertime_TheReaderAsksParityDaysOncePerWeek(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "overtime.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	perWeek, other := weekRangeCalls(f)
	if perWeek["Service.overtime"] != 1 || len(perWeek) != 1 {
		t.Errorf("per-week ParityDays calls %v; want exactly one, in Service.overtime, over each week's Range", perWeek)
	}
	if other["Service.overtime"] != 1 || len(other) != 1 {
		t.Errorf("other ParityDays calls %v; want the read window's one (no punches) in Service.overtime", other)
	}

	for _, c := range []struct {
		name, src string
		want      int
	}{
		{"one month-wide call", `package x
import "github.com/atknatk/tappa/internal/domain/ledger"
func (s *S) overtime() { _, _ = ledger.ParityDays(p, c, oq.Month.ReadWindow(), z, l) }`, 0},
		{"a loop over the weeks with the window's range", `package x
import "github.com/atknatk/tappa/internal/domain/ledger"
func (s *S) overtime() { weeks := oq.Month.Weeks(); for _, w := range weeks { _ = w; _, _ = ledger.ParityDays(p, c, window, z, l) } }`, 0},
		{"a loop over the people", `package x
import "github.com/atknatk/tappa/internal/domain/ledger"
func (s *S) overtime() { for _, w := range people { _, _ = ledger.ParityDays(p, c, w.Range(), z, l) } }`, 0},
		{"CONTROL: the reader's shape, aliased", `package x
import lg "github.com/atknatk/tappa/internal/domain/ledger"
func (s *S) overtime() { weeks := oq.Month.Weeks(); for k, w := range weeks { _ = k; _, _ = lg.ParityDays(p, c, w.Range(), z, l) } }`, 1},
		{"CONTROL: over the Weeks call itself", `package x
import "github.com/atknatk/tappa/internal/domain/ledger"
func (s *S) overtime() { for _, w := range m.Weeks() { _, _ = ledger.ParityDays(p, c, w.Range(), z, l) } }`, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, err := parser.ParseFile(token.NewFileSet(), "x.go", c.src, 0)
			if err != nil {
				t.Fatal(err)
			}
			got, _ := weekRangeCalls(f)
			if got["S.overtime"] != c.want {
				t.Errorf("per-week calls %v; want %d", got, c.want)
			}
		})
	}
}
