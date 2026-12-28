package handler

import (
	"bytes"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/overtime"
	"github.com/atknatk/tappa/internal/domain/workhours/grid"
)

// overtimeRowIn is one row's markup in body.
func overtimeRowIn(t *testing.T, body string, id uuid.UUID) string {
	t.Helper()
	m := regexp.MustCompile(`(?s)<tr id="overtime-row-` + id.String() + `"[^>]*>.*?</tr>`).FindString(body)
	if m == "" {
		t.Fatalf("no row for %s", id)
	}
	return m
}

// TestOvertime_TheWeekCellsShapes (choice 5): a week outside the employment window is a muted "—" with no hint and no
// link; a settled week of no balance is a muted "0h 0m" with its hint; a positive balance is plain with its plus.
func TestOvertime_TheWeekCellsShapes(t *testing.T) {
	w := newOvertimeWorld(t, headOffice(), otRows(), otFigures())
	ada := overtimeRowIn(t, otGET(t, w, otJune, http.StatusOK), otAda)
	for name, re := range map[string]string{
		"the unemployed week's muted dash": `<td class="shift-num">\s*<span class="text-ink/70">—</span>\s*</td>`,
		"the muted zero":                   `<span class="text-ink/70" title="40h 0m worked, 40h 0m due, 0h 0m leave credit">0h 0m</span>`,
		"the plain plus":                   `<span class="text-ink" title="[^"]*">\+2h 5m</span>`,
	} {
		if !regexp.MustCompile(re).MatchString(ada) {
			t.Errorf("Ada's row lacks %s (%s)", name, re)
		}
	}
}

// TestOvertime_EveryIneligibleSentence (choice 6, T3 (a) with T11 (a)): each of the five reasons draws its own merged
// sentence and a muted "—" month; a reason the page does not know draws the bare "Not eligible".
func TestOvertime_EveryIneligibleSentence(t *testing.T) {
	reasons := map[uuid.UUID]overtime.Reason{otAda: overtime.NoPayType, otBen: overtime.Hourly, otCleo: overtime.Daily,
		otDan: overtime.NotFullTime, otEve: overtime.NoFixedHours}
	want := map[uuid.UUID]string{otAda: "Not eligible — no pay type", otBen: "Not eligible — paid hourly",
		otCleo: "Not eligible — paid daily", otDan: "Not eligible — not full time", otEve: "Not eligible — no contract hours"}
	figures := &fakeOvertimeFigures{}
	for _, id := range []uuid.UUID{otAda, otBen, otCleo, otDan, otEve} {
		figures.people = append(figures.people, grid.OvertimePerson{EmployeeID: id, Month: overtime.MonthResult{Month: otMonth, Reason: reasons[id]}})
	}
	body := otGET(t, newOvertimeWorld(t, headOffice(), otRows(), figures), otJune, http.StatusOK)
	for id, sentence := range want {
		row := overtimeRowIn(t, body, id)
		if !strings.Contains(row, sentence) || !strings.Contains(row, `<td class="shift-num font-semibold text-ink/70">—</td>`) {
			t.Errorf("row %s lacks %q and the muted month: %s", id, sentence, row)
		}
	}
	figures = &fakeOvertimeFigures{people: []grid.OvertimePerson{{EmployeeID: otAda, Month: overtime.MonthResult{Month: otMonth,
		Reason: overtime.Reason("a_reason_the_page_does_not_know")}}}}
	body = otGET(t, newOvertimeWorld(t, headOffice(), otRows(), figures), otJune, http.StatusOK)
	if row := overtimeRowIn(t, body, otAda); !regexp.MustCompile(`—</span>\s*Not eligible\s*</td>`).MatchString(row) {
		t.Errorf("an unknown reason is not the bare sentence: %s", row)
	}
}

// TestOvertime_TheMonthNet (choice 7): a month of overtime is the plain signed net, a month short is the tomato minus,
// and a month with both totals at 0 is a muted "—".
func TestOvertime_TheMonthNet(t *testing.T) {
	body := otGET(t, newOvertimeWorld(t, headOffice(), otRows(), otFigures()), otJune, http.StatusOK)
	net := `<td class="shift-num font-semibold">\s*`
	for id, re := range map[uuid.UUID]string{
		otAda: net + `<span class="text-ink">\+2h 5m</span>`,
		otBen: net + `<span class="text-tomato">-1h 30m</span>`,
		otDan: net + `<span class="text-ink/70">—</span>`,
	} {
		if !regexp.MustCompile(re).MatchString(overtimeRowIn(t, body, id)) {
			t.Errorf("row %s's month is not %s", id, re)
		}
	}
}

// TestOvertime_TheControlsAndStates (choice 9): the stepper swaps the board by HTMX and pushes the address; the table
// carries the scroll hint; a month with nobody draws the "Nobody to show" state naming the view and the month.
func TestOvertime_TheControlsAndStates(t *testing.T) {
	body := otGET(t, newOvertimeWorld(t, headOffice(), otRows(), otFigures()), otJune, http.StatusOK)
	for _, want := range []string{`id="overtime-board"`, `hx-get="/admin/overtime?month=2026-05"`, `hx-get="/admin/overtime?month=2026-07"`,
		`hx-target="#overtime-board"`, `hx-select="#overtime-board"`, `hx-swap="outerHTML"`, `hx-push-url="true"`,
		`hx-select-oob="#overtime-month:innerHTML,#overtime-prev,#overtime-next"`,
		`<p class="shift-swipe" aria-hidden="true">Scroll sideways for the other weeks</p>`} {
		if !strings.Contains(body, want) {
			t.Errorf("the page lacks %s", want)
		}
	}
	if strings.Contains(body, "Nobody to show") {
		t.Error("a month with rows draws the empty state")
	}
	empty := otGET(t, newOvertimeWorld(t, headOffice(), &fakeOvertimeRows{}, &fakeOvertimeFigures{}), otJune, http.StatusOK)
	for _, want := range []string{"Nobody to show", "Nobody at all branches was employed in a week of June 2026."} {
		if !strings.Contains(empty, want) {
			t.Errorf("the empty month lacks %q", want)
		}
	}
	if strings.Contains(empty, "shift-swipe") {
		t.Error("the empty month draws the table's scroll hint")
	}
}

// TestOvertime_AnOutOfViewSelectionIsM17_04s (Kabul 4): a branch manager whose stored branch is outside the scope gets
// M17-04's answer -- the empty view's "Choose a branch" -- and no reader is asked.
func TestOvertime_AnOutOfViewSelectionIsM17_04s(t *testing.T) {
	o := otOptions{role: "manager", scope: branchScope(branchHome, branchOther), on: true, branch: uuid.New()}
	w := newOvertimeWorld(t, o, otRows(), otFigures())
	body := otGET(t, w, otJune, http.StatusOK)
	if !strings.Contains(body, "Choose a branch") || strings.Contains(body, "Ada Abela") {
		t.Error("a selection outside the scope is not the empty view")
	}
	if w.rows.calls() != 0 || w.figures.calls() != 0 {
		t.Errorf("a selection outside the scope asked the readers: rows %d, figures %d", w.rows.calls(), w.figures.calls())
	}
}

// TestOvertime_TheLogCarriesNoPersonNoMinutes (Kabul 11): every log line the page writes -- a person nobody can see
// here, the rows, the figures and the branch name failing, the read cap -- carries no person's name, no minute value
// and no leave type, and a page that draws them logs nothing of them either. The failing readers' errors WRAP a name,
// minutes and a leave type, as a domain error could: the line carries the error's class, never its text.
func TestOvertime_TheLogCarriesNoPersonNoMinutes(t *testing.T) {
	hidden := []string{"ada abela", "abela", "borg", "cassar", "debono", "ellul", "2h 5m", "1h 30m", "40h 0m", "annual", "leave credit"}
	branch := otOptions{role: "manager", scope: branchScope(branchHome, branchOther), on: true, branch: branchHome}
	for name, c := range map[string]struct {
		o       otOptions
		rows    func() *fakeOvertimeRows
		figures func() *fakeOvertimeFigures
		path    string
		status  int
	}{
		"a drawn month": {headOffice(), otRows, otFigures, otJune, http.StatusOK},
		"a person nobody can see here": {branch, otRows, otFigures, otJune + "&person=" + cardPersonOther.String(),
			http.StatusNotFound},
		"the rows failing": {headOffice(), func() *fakeOvertimeRows { r := otRows(); r.err = errOvertimeNamed; return r },
			otFigures, otJune, http.StatusServiceUnavailable},
		"the figures failing": {headOffice(), otRows, func() *fakeOvertimeFigures {
			f := otFigures()
			f.err = errOvertimeNamed
			return f
		}, otJune, http.StatusServiceUnavailable},
		"the read cap": {headOffice(), otRows, func() *fakeOvertimeFigures {
			f := otFigures()
			f.err = grid.ErrTooMany
			return f
		}, otJune, http.StatusOK},
		"the branch name failing": {func() otOptions { o := branch; o.venueErr = errOvertimeNamed; return o }(), otRows, otFigures,
			otJune, http.StatusOK},
	} {
		var buf bytes.Buffer
		c.o.log = &buf
		otGET(t, newOvertimeWorld(t, c.o, c.rows(), c.figures()), c.path, c.status)
		out := strings.ToLower(buf.String())
		if name != "a drawn month" && !strings.Contains(out, "overtime") {
			t.Errorf("%s: PREMISE: no overtime line was logged: %s", name, out)
		}
		if strings.HasSuffix(name, "failing") && !strings.Contains(out, "class=") {
			t.Errorf("%s: the line names no class: %s", name, out)
		}
		for _, h := range hidden {
			if strings.Contains(out, h) {
				t.Errorf("%s: the log carries %q: %s", name, h, out)
			}
		}
	}
}

// errOvertimeNamed is a reader failure whose text carries what a domain error could: a person's name, minutes, a leave type.
var errOvertimeNamed = fmt.Errorf("read Ada Abela's annual leave, 2h 5m: %w", errors.New("down"))

// overtimeEngine is the engine's arithmetic: the overtime reader's to call (M17-38), never the page's.
var overtimeEngine = []string{"Net", "Month", "Week", "CreditDays", "PayTypeOn", "Eligibility", "WeeklyThreshold", "LeaveMinutes", "LeaveDayMinutes",
	"PayrollOf"}

// overtimeEngineAllowed is the page's one engine call: T20 (a)'s two totals are overtime.PayrollOf's sum of the
// reader's months (the user's answer of 2026-12-24), called from overtimeTotalsOf alone. Any other call is the page
// computing.
var overtimeEngineAllowed = "overtimeTotalsOf (calls overtime.PayrollOf)"

// overtimeFigureFields are the reader's minute fields: the page prints and compares them, never adds, subtracts or
// scales them.
var overtimeFigureFields = []string{"Balance", "Worked", "Owed", "Credit", "Overtime", "Deficit", "Fixed"}

// overtimeArithmetic is every place in src where the engine is called by name or a figure field is an operand of
// arithmetic (+ - * / % and their assignments), as "function (what)". A partial sum (n += w.Balance) is found by the
// assignment; a figure formatted and then joined as text is not arithmetic.
func overtimeArithmetic(t *testing.T, name string, src any) []string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), name, src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	// isFigure: the operand itself is a figure field -- through parentheses, a sign, or a numeric conversion. A figure
	// passed to a call (a formatter whose string is then joined) is not an operand of the arithmetic.
	var isFigure func(e ast.Expr) bool
	isFigure = func(e ast.Expr) bool {
		switch e := e.(type) {
		case *ast.ParenExpr:
			return isFigure(e.X)
		case *ast.UnaryExpr:
			return isFigure(e.X)
		case *ast.SelectorExpr:
			return slices.Contains(overtimeFigureFields, e.Sel.Name)
		case *ast.CallExpr:
			id, ok := e.Fun.(*ast.Ident)
			return ok && len(e.Args) == 1 && slices.Contains([]string{"int", "int32", "int64", "float64", "uint64"}, id.Name) && isFigure(e.Args[0])
		}
		return false
	}
	arith := []token.Token{token.ADD, token.SUB, token.MUL, token.QUO, token.REM}
	var out []string
	for _, decl := range f.Decls {
		where := "?"
		if fn, ok := decl.(*ast.FuncDecl); ok {
			where = fn.Name.Name
		}
		ast.Inspect(decl, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.CallExpr:
				if sel, ok := n.Fun.(*ast.SelectorExpr); ok && slices.Contains(overtimeEngine, sel.Sel.Name) {
					if pkg, ok := sel.X.(*ast.Ident); ok && (pkg.Name == "overtime" || pkg.Name == "workweek") {
						out = append(out, where+" (calls "+pkg.Name+"."+sel.Sel.Name+")")
					}
				}
			case *ast.BinaryExpr:
				if slices.Contains(arith, n.Op) && (isFigure(n.X) || isFigure(n.Y)) {
					out = append(out, where+" ("+n.Op.String()+" on a figure)")
				}
			case *ast.AssignStmt:
				if (n.Tok == token.ADD_ASSIGN || n.Tok == token.SUB_ASSIGN || n.Tok == token.MUL_ASSIGN) &&
					(slices.ContainsFunc(n.Lhs, isFigure) || slices.ContainsFunc(n.Rhs, isFigure)) {
					out = append(out, where+" ("+n.Tok.String()+" on a figure)")
				}
			}
			return true
		})
	}
	return out
}

// TestOvertime_ThePageComputesNothing (Kabul 9, M17-38 Kabul 5's one path): the handler, the view and the generated
// template neither call the engine nor do arithmetic on a figure -- every balance and net is the reader's. The month
// net's minus (a unary sign for printing) is not arithmetic. POSITIVE CONTROLS: a probe that adds two balances and
// one that nets the weeks are found.
func TestOvertime_ThePageComputesNothing(t *testing.T) {
	probe := `package p
func sum(ws []overtime.WeekResult) (n int64) { for _, w := range ws { n += w.Balance }; return n }
func net(ws []overtime.WeekResult) overtime.Totals { return overtime.Net(ws) }
func gap(m overtime.Totals) int64 { return m.Overtime - m.Deficit }
`
	if got := overtimeArithmetic(t, "probe.go", probe); len(got) != 3 {
		t.Fatalf("POSITIVE CONTROL FAILED: the scan found %v in the probe; want its three", got)
	}
	for _, f := range []string{"overtime.go", filepath.Join("..", "..", "web", "templates", "pages", "overtimeview.go"),
		filepath.Join("..", "..", "web", "templates", "pages", "overtime_templ.go")} {
		allowed := 0
		for _, c := range overtimeArithmetic(t, f, nil) {
			if f == "overtime.go" && c == overtimeEngineAllowed {
				allowed++
				continue
			}
			t.Errorf("%s: %s -- the figures are the overtime reader's", f, c)
		}
		if f == "overtime.go" && allowed != 1 {
			t.Errorf("overtime.go: %q %d times; want exactly once (T20 (a))", overtimeEngineAllowed, allowed)
		}
	}
}
