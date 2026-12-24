package grid_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"
)

// Kabul 3 (M17-39 choice 3, one path for the plan): the Work Hours grid and its handlers never lay a plan out --
// shiftplan.PlannedDays and shiftplan.Summarize have no caller there -- and their Planned comes from
// shifts.PlannedMinutes alone, which the Shifts grid reads too.

const (
	shiftplanPkg = "github.com/atknatk/tappa/internal/domain/shiftplan"
	shiftsPkg    = "github.com/atknatk/tappa/internal/domain/shifts"
)

// plannedCallers is THE CLOSED LIST of product code outside package shifts that calls shifts.PlannedMinutes.
var plannedCallers = map[string]int{
	"internal/domain/workhours/grid/weekplanned.go -> weekPlanned": 1,
	// M17-39 choice 6: the lock's freezer writes the same planned minutes into the snapshot (planned_minutes).
	"internal/domain/workhours/grid/figures.go -> Service.lockFigures": 1,
}

// workHoursSide is whether a file is the Work Hours grid's or one of its handlers'.
func workHoursSide(key string) bool {
	return strings.HasPrefix(key, "internal/domain/workhours/") ||
		strings.HasPrefix(key, "internal/handler/workhours") || strings.HasPrefix(key, "internal/handler/workday")
}

// TestPlanned_OnlyShiftsLaysThePlanOut (Kabul 3).
//
// POSITIVE CONTROLS: the walk sees the layout in PlannedMinutes itself (shifts/planned.go), and shifts.Service.Grid's
// own call of PlannedMinutes is found by name in its file (an unqualified call, which an import scan cannot see).
func TestPlanned_OnlyShiftsLaysThePlanOut(t *testing.T) {
	root := filepath.Join("..", "..", "..", "..")
	layout := productUses(t, root, shiftplanPkg, false, "PlannedDays", "Summarize")
	if layout["internal/domain/shifts/planned.go -> PlannedMinutes"] == 0 {
		t.Fatalf("POSITIVE CONTROL FAILED: the walk does not see PlannedMinutes' own layout (%v)", layout)
	}
	for k, n := range layout {
		if workHoursSide(k) {
			t.Errorf("%s lays a plan out (%d use(s) of shiftplan.PlannedDays/Summarize); Planned is shifts.PlannedMinutes'", k, n)
		}
	}
	closedList(t, "shifts.PlannedMinutes outside package shifts", productUses(t, root, shiftsPkg, false, "PlannedMinutes"), plannedCallers)

	f, err := parser.ParseFile(token.NewFileSet(), filepath.Join(root, "internal", "domain", "shifts", "grid.go"), nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, decl := range f.Decls {
		if funcName(decl) != "Service.Grid" {
			continue
		}
		ast.Inspect(decl, func(n ast.Node) bool {
			if c, ok := n.(*ast.CallExpr); ok {
				if id, ok := c.Fun.(*ast.Ident); ok && id.Name == "PlannedMinutes" {
					found++
				}
			}
			return true
		})
	}
	if found != 1 {
		t.Errorf("POSITIVE CONTROL FAILED: shifts.Service.Grid calls PlannedMinutes %d time(s); want once", found)
	}
}
