package tenant

// card_test.go -- M17-06's pure halves: the panel's name rule against /v1's, the birthday window's days, and the
// directory's counts spelled with the list's own predicates.

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestPanelName_IsNormalisedAndTheAPIsIsNot (HR-REF §1.2.1 (3); M17-06's handover): the panel's add and rename
// title-case every word and every part after a hyphen; /v1's name rule (apiPersonName) stores the name as sent -- its
// contract until Faz F. The difference is pinned here, so neither drifts into the other unnoticed.
func TestPanelName_IsNormalisedAndTheAPIsIsNot(t *testing.T) {
	for _, c := range []struct{ in, panel string }{
		{"  anna   maria  borg ", "Anna Maria Borg"},
		{"JEAN-PIERRE GRECH", "Jean-Pierre Grech"},
		{"ċikku żammit ħaġa", "Ċikku Żammit Ħaġa"},
		{"mcdonald", "Mcdonald"}, // the named cost: one name field, no surname rule
		{"محمد الأمين", "محمد الأمين"},
		{"Chef 🌯 Borg", "Chef 🌯 Borg"},
	} {
		got, err := panelPersonName(c.in)
		if err != nil || got != c.panel {
			t.Errorf("panel %q: %q %v, want %q", c.in, got, err, c.panel)
		}
		api, err := apiPersonName(c.in)
		if err != nil {
			t.Fatalf("api %q: %v", c.in, err)
		}
		if want, _ := personName(CleanName(c.in)); api != want {
			t.Errorf("api %q: %q, want it as sent (%q)", c.in, api, want)
		}
	}
	if api, _ := apiPersonName("JEAN-PIERRE GRECH"); api != "JEAN-PIERRE GRECH" {
		t.Errorf("/v1's name was normalised: %q", api)
	}
}

// TestBirthdayMonthDays: the window is the coming seven days from today, across the year's end, and a 29 February
// birthday is counted on 28 February of a year without one -- never twice, never skipped.
func TestBirthdayMonthDays(t *testing.T) {
	d := func(s string) time.Time { v, _ := time.Parse(time.DateOnly, s); return v }
	for _, c := range []struct {
		today string
		want  []string
	}{
		{"2026-12-28", []string{"12-28", "12-29", "12-30", "12-31", "01-01", "01-02", "01-03"}},
		{"2027-02-25", []string{"02-25", "02-26", "02-27", "02-28", "02-29", "03-01", "03-02", "03-03"}},
		{"2028-02-25", []string{"02-25", "02-26", "02-27", "02-28", "02-29", "03-01", "03-02"}},
	} {
		if got := birthdayMonthDays(d(c.today), birthdayDays); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", c.today, got, c.want)
		}
	}
}

// directoryPredicates is one statement's filter text, from the status predicate to the pay type's, comments
// dropped and whitespace collapsed.
func directoryPredicates(t *testing.T, file, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "db", "queries", file))
	if err != nil {
		t.Fatal(err)
	}
	body, ok := sqlcStatements(string(b))[name]
	if !ok {
		t.Fatalf("%s is not in %s", name, file)
	}
	start := strings.Index(body, "AND (sqlc.narg('status')")
	end := strings.Index(body, "LIMIT 1))")
	if start < 0 || end < start {
		t.Fatalf("%s: the filter block is not where the list has it", name)
	}
	return strings.Join(strings.Fields(body[start:end+len("LIMIT 1))")]), " ")
}

// TestDirectoryCounts_ShareTheListsPredicates (M17-06: "sayaçlar süzülmüş kümeden"): the directory's two counts
// carry the list's filter text byte for byte -- status, venue, department, search, employment, registration, pay type
// -- and the list's view predicate; a count that drifted from the list would count a set nobody sees.
func TestDirectoryCounts_ShareTheListsPredicates(t *testing.T) {
	list := directoryPredicates(t, "employees.sql", "ListPanelEmployees")
	for _, name := range []string{"CountDirectory", "CountUpcomingBirthdays"} {
		if got := directoryPredicates(t, "employeecard.sql", name); got != list {
			t.Errorf("%s's filters differ from the list's:\n  %s\n  %s", name, got, list)
		}
	}
	for _, must := range []string{"sqlc.narg('status')", "sqlc.narg('employment_type')", "sqlc.narg('pay_type')", "e.employee_code ILIKE"} {
		if !strings.Contains(list, must) {
			t.Errorf("ANTI-VACUITY: the list's filter block lacks %s", must)
		}
	}
	if strings.Contains(list, "default_pay_type") {
		t.Error("B1: the pay type filter reads default_pay_type -- the default for a NEW period's record, never a pay type in force")
	}
	view := regexp.MustCompile(`\(sqlc\.arg\('scope_all'\)::boolean OR e\.location_id = ANY\(sqlc\.arg\('scope_locations'\)::uuid\[\]\)\)`)
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "db", "queries", "employeecard.sql"))
	if err != nil {
		t.Fatal(err)
	}
	stmts := sqlcStatements(string(b))
	for _, name := range []string{"CountDirectory", "CountUpcomingBirthdays", "GetEmployeeCardInView"} {
		if !view.MatchString(stmts[name]) {
			t.Errorf("%s does not read the request's view", name)
		}
	}
}

// orderProtectedReaders are the card's reads that carry no view, and the only places each is called, with why that is
// safe (M17-06 rounds 2 and 3: the card's reads carry the view in the statement, or are named here as ORDER-PROTECTED
// -- read only after an in-view read answered the person). A reader whose places include card.go:Staff.Card is read
// there after the in-view read; the others (the personal details and the address, M17 Phase A audit) are read by the
// card page's handler after Staff.Card answered -- orderProtectedHandlerReads below pins that half.
var orderProtectedReaders = map[string]map[string]string{
	// The card's personal panel and the edit page's form (ADR 0052 K6). The read stays in employeepersonal.go, on the
	// personal details' closed list (personaldetails_scan_test.go), rather than in Staff.Card's transaction: moving it
	// there would widen that list to card.go and carry ID and passport numbers to every Card caller.
	"GetEmployeePersonalDetails": {
		"internal/domain/tenant/employeepersonal.go:Staff.PersonalDetails": "the card page's reads " +
			"(orderProtectedHandlerReads: bound to the tenant.Card the in-view Staff.Card answered) and the personal " +
			"save's base (a head office write, class 1, which sees every person)",
		"internal/domain/tenant/employeepersonal.go:Staff.writePersonal": "the personal writers' one transaction, under " +
			"the row's lock; a head office write (class 1)",
	},
	// The address on file (M10 EM-6): the card's personal panel and the People action card.
	"GetEmployeeEmail": {
		"internal/domain/tenant/staffemail.go:Staff.Email": "the card's personal panel (bound to the in-view Card, " +
			"orderProtectedHandlerReads) and the People action card (after its in-view Staff.Person read, same list)",
	},
	// M17-05's statement.
	"ListEmployeePayPeriods": {
		"internal/domain/tenant/card.go:Staff.Card": "after GetEmployeeCardInView answered the person in the view, in " +
			"the same transaction (the order is checked below)",
		"internal/domain/tenant/payperiods.go:Staff.PayPeriods": "M17-05's read; no panel handler calls it (checked " +
			"below) -- the card reads the periods through Staff.Card",
		"internal/domain/tenant/payperiods.go:Staff.SetPayType": "M17-05's writer, under its row lock; a head office " +
			"write (class 1), which sees every person",
		// M17-43: /v1 has no view -- a key or a token is its business's, and sees every person of it (ADR 0028).
		"internal/domain/tenant/employmentapi.go:Staff.putPayType": "/v1's employment PUT, under the person's row " +
			"lock and the pay periods' lock; the key's business, which sees every person",
		"internal/domain/tenant/employmentapi.go:apiEmploymentTx": "/v1's employment read and the PUT's answer, for " +
			"the person the ref resolved in the same transaction; the key's business, which sees every person",
	},
	// The person's business day (the cutoff the tap uses and its source).
	"personCutoffTx": {
		"internal/domain/tenant/card.go:Staff.Card": "after GetEmployeeCardInView answered the person in the view, in " +
			"the same transaction (the order is checked below); the card page draws its line from Card.BusinessDay",
		"internal/domain/tenant/daycutoff.go:DayCutoffs.Person": "the People action card's business-day block " +
			"(handler personBusinessDay), which M17-04's card calls only after its in-view Staff.Person read; the " +
			"employee card page does not call it (checked below)",
	},
}

// TestCardReads_TheOrderProtectedReadsFollowTheViewRead: each of orderProtectedReaders' reads is called only from its
// named places; in Staff.Card each comes after the in-view read; no handler calls Staff.PayPeriods; and the employee
// card page does not read the business day through DayCutoffs.Person (it is Card.BusinessDay).
func TestCardReads_TheOrderProtectedReadsFollowTheViewRead(t *testing.T) {
	files := personalRepoGo(t)
	seen := map[string]bool{}
	for file, src := range files {
		f, err := parser.ParseFile(token.NewFileSet(), file, src, parser.SkipObjectResolution)
		if err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok {
				continue
			}
			where := fd.Name.Name
			if fd.Recv != nil && len(fd.Recv.List) == 1 {
				rt := fd.Recv.List[0].Type
				if st, ok := rt.(*ast.StarExpr); ok {
					rt = st.X
				}
				if id, ok := rt.(*ast.Ident); ok {
					where = id.Name + "." + where
				}
			}
			inView := token.NoPos
			first := map[string]token.Pos{}
			ast.Inspect(fd, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				var name string
				switch fn := call.Fun.(type) {
				case *ast.SelectorExpr:
					name = fn.Sel.Name
				case *ast.Ident:
					name = fn.Name
				default:
					return true
				}
				if name == "GetEmployeeCardInView" && inView == token.NoPos {
					inView = call.Pos()
				}
				if readers, ok := orderProtectedReaders[name]; ok {
					if _, ok := first[name]; !ok {
						first[name] = call.Pos()
					}
					place := file + ":" + where
					seen[name+" "+place] = true
					if _, ok := readers[place]; !ok {
						t.Errorf("%s calls %s and is not a named, order-protected reader", place, name)
					}
				}
				if strings.HasPrefix(file, "internal/handler/") {
					if name == "PayPeriods" {
						t.Errorf("%s:%s calls Staff.PayPeriods -- a read without the view; the card reads them through Staff.Card", file, where)
					}
					if name == "Person" && strings.HasSuffix(file, "/employeecard.go") {
						if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
							if inner, ok := sel.X.(*ast.SelectorExpr); ok && inner.Sel.Name == "businessDays" {
								t.Errorf("%s:%s reads the business day through DayCutoffs.Person -- the card's is Card.BusinessDay", file, where)
							}
						}
					}
				}
				return true
			})
			if where == "Staff.Card" && strings.HasSuffix(file, "/card.go") {
				for name, readers := range orderProtectedReaders {
					if _, inCard := readers["internal/domain/tenant/card.go:Staff.Card"]; !inCard {
						continue
					}
					if p, ok := first[name]; inView == token.NoPos || !ok || p < inView {
						t.Errorf("Staff.Card reads %s before (or without) the in-view read", name)
					}
				}
			}
		}
	}
	for name, readers := range orderProtectedReaders {
		for place := range readers {
			if !seen[name+" "+place] {
				t.Errorf("ANTI-VACUITY: %s is named but no longer calls %s -- drop it from the list", place, name)
			}
		}
	}
}

// orderProtectedHandlerReads are the panel's calls of the two view-less domain reads -- a.card.PersonalDetails and
// a.staff.Email -- by the handler function that makes them, and how each is bound to an in-view read (M17 Phase A
// audit). "card": the function takes a tenant.Card (only Staff.Card, which reads GetEmployeeCardInView, answers one to
// the panel) and reads that card's ID. "after Person": the read comes after the function's a.staff.Person call, which
// the function then holds to the request's view. "class 1": a head office write, which sees every person.
var orderProtectedHandlerReads = map[string]map[string]string{
	"PersonalDetails": {
		"internal/handler/employeecardpersonal.go:AdminAuth.cardPersonalLines":    "card",
		"internal/handler/employeecardpersonal.go:AdminAuth.cardPersonalForm":     "card",
		"internal/handler/employeecardpersonal.go:AdminAuth.employeeCardPersonal": "class 1",
	},
	"Email": {
		"internal/handler/employeecardpersonal.go:AdminAuth.cardPersonalLines": "card",
		"internal/handler/employees.go:AdminAuth.rosterActions":                "after Person",
	},
}

// TestCardReads_TheHandlersViewlessReadsAreBoundToAnInViewRead: every handler call of a.card.PersonalDetails or
// a.staff.Email is in a named place, and a "card" place reads the ID of its tenant.Card parameter, an "after Person"
// place reads after its a.staff.Person call. MUTATION (not run locally -- CI): cardPersonalLines reading an employee id
// other than c.ID -> red; a new handler calling a.staff.Email -> red.
func TestCardReads_TheHandlersViewlessReadsAreBoundToAnInViewRead(t *testing.T) {
	seen := map[string]bool{}
	for file, src := range personalRepoGo(t) {
		if !strings.HasPrefix(file, "internal/handler/") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), file, src, parser.SkipObjectResolution)
		if err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok {
				continue
			}
			where := fd.Name.Name
			if fd.Recv != nil && len(fd.Recv.List) == 1 {
				rt := fd.Recv.List[0].Type
				if st, ok := rt.(*ast.StarExpr); ok {
					rt = st.X
				}
				if id, ok := rt.(*ast.Ident); ok {
					where = id.Name + "." + where
				}
			}
			place := file + ":" + where
			// The tenant.Card parameter's name, if any.
			cardParam := ""
			for _, fld := range fd.Type.Params.List {
				if sel, ok := fld.Type.(*ast.SelectorExpr); ok && sel.Sel.Name == "Card" {
					if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "tenant" && len(fld.Names) == 1 {
						cardParam = fld.Names[0].Name
					}
				}
			}
			person := token.NoPos
			ast.Inspect(fd, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				field, ok := sel.X.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				name := sel.Sel.Name
				if field.Sel.Name == "staff" && name == "Person" && person == token.NoPos {
					person = call.Pos()
				}
				if !(field.Sel.Name == "card" && name == "PersonalDetails") && !(field.Sel.Name == "staff" && name == "Email") {
					return true
				}
				seen[name+" "+place] = true
				how, ok := orderProtectedHandlerReads[name][place]
				if !ok {
					t.Errorf("%s calls a.%s.%s -- a read without the view -- and is not a named place", place, field.Sel.Name, name)
					return true
				}
				switch how {
				case "card":
					arg := ""
					if len(call.Args) == 3 {
						if a, ok := call.Args[2].(*ast.SelectorExpr); ok && a.Sel.Name == "ID" {
							if x, ok := a.X.(*ast.Ident); ok {
								arg = x.Name
							}
						}
					}
					if cardParam == "" || arg != cardParam {
						t.Errorf("%s reads %s of an employee other than its tenant.Card's ID", place, name)
					}
				case "after Person":
					if person == token.NoPos || call.Pos() < person {
						t.Errorf("%s reads %s before (or without) its a.staff.Person read", place, name)
					}
				}
				return true
			})
		}
	}
	for name, places := range orderProtectedHandlerReads {
		for place := range places {
			if !seen[name+" "+place] {
				t.Errorf("ANTI-VACUITY: %s is named but no longer calls %s -- drop it from the list", place, name)
			}
		}
	}
}
