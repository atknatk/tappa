package tenant

// personaldetails_scan_test.go -- the personal details' POSITIVE ALLOW-LIST (M17-05, ADR 0052 K6; the
// card's "Pozitif izin listesi testi"). Every sqlc statement that names employee_personal_details and
// every Go place that names those statements (or the table) is on a closed list; anything else is red.
// The list leaves out, by name, the tap path, /v1 and the feed, the ledger's readers and the CSV / XLSX /
// PDF writers -- a mention there is a finding like any other, and the mutation cases below inject exactly
// those two shapes.
//
// It reads the repository's text: a name built from pieces at run time escapes it (the redline's own
// stated limit); what it catches is every place the table or its statements are named plainly -- the way
// the code names them.

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
)

const personalTable = "employee_personal_details"

// personalStatements are the sqlc statements that may name the table, each with why.
var personalStatements = map[string]string{
	"GetEmployeePersonalDetails":    "the card's read (Staff.PersonalDetails, Staff.writePersonal's before-image)",
	"InsertEmployeePersonalDetails": "the card's first write of a person (Staff.writePersonal)",
	"UpdateEmployeePersonalDetails": "the card's later writes (Staff.writePersonal)",
	"CountUpcomingBirthdays":        "the directory's birthday counter (M17-06): a count, never a value",
	// M16-63 (Q13's preparation): how many left people's rows hold a value -- the count alone.
	"CountRetentionReach": "the retention dry run: a count, never a value",
	// Q13 S6: the owner's anonymisation of one archived person -- every field NULL, the flag to its default; it hands
	// back which fields held something (booleans), never a value.
	"AnonymiseEmployeePersonalDetails": "the person's anonymisation (Staff.Anonymise) and the business erasure's (BusinessEraser): clears the row, returns no value",
	// Q13-S5: the business erasure's readback -- how many of the business's rows still hold a value, a count alone.
	"ReadErasureLeftovers": "the business erasure's readback (BusinessEraser): counts, never a value",
}

// personalPlace is one Go place on the list: a function of a file (Recv.Name for a method, Name for a
// function). A place with no file is RESERVED: a path the card names that is not written yet -- when it
// is, its file and function are written here, and nothing else may take its place.
type personalPlace struct {
	file, function, why string
}

var personalPlaces = []personalPlace{
	{"internal/domain/tenant/employeepersonal.go", "Staff.PersonalDetails", "the card's read"},
	{"internal/domain/tenant/employeepersonal.go", "Staff.SetPersonalDetails", "the card's write"},
	// M17-06 round 3: the edit page's save writes only what it changed; both writers share one transaction.
	{"internal/domain/tenant/employeepersonal.go", "Staff.UpdatePersonalDetails", "the edit page's write"},
	{"internal/domain/tenant/employeepersonal.go", "Staff.writePersonal", "the two writers' one transaction"},
	{"internal/domain/tenant/employeepersonal.go", "personalOf", "the read's row -> PersonalDetails"},
	{"internal/domain/tenant/employeepersonal.go", "personalParams", "the write's PersonalDetails -> parameters"},
	// The add form's personal fields (M17-06: a branch manager's add carries gender, birthday and mobile), inside
	// Staff.Add's transaction.
	{"internal/domain/tenant/employeepersonal.go", "insertNewPersonal", "the add's first personal row"},
	// The person card's handler calls Staff.PersonalDetails / Staff.UpdatePersonalDetails (M17-06): it is
	// the one caller outside this package the list takes -- one file, by function.
	{"internal/handler/employeecardpersonal.go", "<top>", "the card's consumer interface (panelPersonal)"},
	{"internal/handler/employeecardpersonal.go", "AdminAuth.cardPersonalLines", "the card's personal panel"},
	{"internal/handler/employeecardpersonal.go", "AdminAuth.cardPersonalForm", "the edit page's personal form"},
	{"internal/handler/employeecardpersonal.go", "AdminAuth.employeeCardPersonal", "the personal form's save"},
	// The deletion paths (the card: "Pozitif izin listesi silme yollarını da adlandırır").
	// Q13-S5 filled the business erasure's reserved place (M16-61): every row of a deleted business cleared in the
	// eraser's last transaction, and its readback.
	{"internal/domain/tenant/businesserase.go", "eraseEmployees", "the business erasure's personal rows (Q13-S5)"},
	{"internal/domain/tenant/businesserase.go", "BusinessEraser.eraseTheRest", "the business erasure's readback (Q13-S5)"},
	{"internal/domain/tenant/businesserase.go", "leftoverArms", "the readback's arm names (Q13-S5)"},
	// Q13 S6 filled the anonymisation's reserved place: one person's row cleared inside Staff.Anonymise's transaction.
	// Q13 S7 moved the one person's write into Staff.anonymisePerson, shared by the card's step and the retention action.
	{"internal/domain/tenant/anonymise.go", "Staff.anonymisePerson", "the person's anonymisation (Q13 S6, S7)"},
	{"internal/domain/tenant/anonymise.go", "personalFieldsChanged", "the anonymisation's changed field names"},
	// The directory's birthday counter (M17-06): counts upcoming birthdays, never a value.
	{"internal/domain/tenant/employeepersonal.go", "Staff.upcomingBirthdayCount", "the directory's birthday count"},
	// M16-63: the retention dry run's one caller of CountRetentionReach (readOnlyTenant names neither the table nor the
	// statement). A count, never a value; it is not the anonymisation above (Q13 S6).
	{"internal/domain/retention/count.go", "Counter.Count", "the retention dry run's count"},
}

// personalNeverHere are the areas the card names as OUTSIDE the list: no place on it may be there. The
// /v1 reads and writes that live in this package (the API's employee, venue and business, the punch feed)
// are named by file: the package itself is no boundary.
var personalNeverHere = []string{
	"internal/domain/checkin/", "internal/domain/tap/", "internal/handler/api/", "internal/punchwire/",
	"internal/webhook/", "internal/domain/ledger/", "internal/sandbox/",
	"internal/domain/tenant/apiread.go", "internal/domain/tenant/staffapi.go", "internal/domain/tenant/punchfeed.go",
	"internal/domain/tenant/venueapi.go", "internal/domain/tenant/apibusiness.go",
}

// personalExportFile is a CSV / XLSX / PDF writer by its file name.
var personalExportFile = regexp.MustCompile(`(?i)(csv|xlsx|pdf)`)

// personalDomainMethods are the domain's three entry points: only a listed place may call them -- inside this
// package too (its /v1 reads are here).
var personalDomainMethods = []string{"PersonalDetails", "SetPersonalDetails", "UpdatePersonalDetails"}

// sqlcStatements splits a db/queries file into its named statements, comment lines dropped.
func sqlcStatements(src string) map[string]string {
	out := map[string]string{}
	re := regexp.MustCompile(`(?m)^-- name: (\w+)`)
	idx := re.FindAllStringSubmatchIndex(src, -1)
	for i, m := range idx {
		end := len(src)
		if i+1 < len(idx) {
			end = idx[i+1][0]
		}
		var body []string
		for _, line := range strings.Split(src[m[1]:end], "\n") {
			if !strings.HasPrefix(strings.TrimSpace(line), "--") {
				body = append(body, line)
			}
		}
		out[src[m[2]:m[3]]] = strings.Join(body, "\n")
	}
	return out
}

// personalSQLFindings: every statement naming the table that the list does not hold, and every listed
// statement that no longer exists or no longer names it.
func personalSQLFindings(files map[string]string) []string {
	var out []string
	seen := map[string]bool{}
	table := regexp.MustCompile(`(?i)\b` + personalTable + `\b`)
	for file, src := range files {
		for name, body := range sqlcStatements(src) {
			if !table.MatchString(body) {
				continue
			}
			seen[name] = true
			if _, ok := personalStatements[name]; !ok {
				out = append(out, file+": "+name+" names "+personalTable+" and is not on the list")
			}
		}
	}
	for name := range personalStatements {
		if !seen[name] {
			out = append(out, "the list's "+name+" is in no db/queries file naming "+personalTable+" (stale entry)")
		}
	}
	sort.Strings(out)
	return out
}

// personalGoFindings: every Go place (file + function) naming a listed statement's generated names, or
// the table, or selecting the domain's two entry points (a call or a method value), that the list does not
// hold.
func personalGoFindings(files map[string]string) []string {
	var names []string
	for name := range personalStatements {
		names = append(names, name, name+"Params", name+"Row")
	}
	allowed := map[string]bool{}
	for _, p := range personalPlaces {
		if p.file != "" {
			allowed[p.file+":"+p.function] = true
		}
	}
	var out []string
	for file, src := range files {
		f, err := parser.ParseFile(token.NewFileSet(), file, src, parser.SkipObjectResolution)
		if err != nil {
			out = append(out, file+": does not parse: "+err.Error())
			continue
		}
		report := func(where string, n ast.Node) {
			ast.Inspect(n, func(x ast.Node) bool {
				hit := ""
				switch v := x.(type) {
				case *ast.Ident:
					if slices.Contains(names, v.Name) {
						hit = v.Name
					}
				case *ast.BasicLit:
					if v.Kind == token.STRING && strings.Contains(strings.ToLower(v.Value), personalTable) {
						hit = "the table's name"
					}
				case *ast.SelectorExpr:
					// Any selection, not only a call (2nd audit round): a method value (`f := s.PersonalDetails`)
					// calls the entry point without a CallExpr naming it. Outside this package it also names the
					// tenant.PersonalDetails type -- stricter, and the card's handler is the one listed caller.
					if slices.Contains(personalDomainMethods, v.Sel.Name) {
						hit = "." + v.Sel.Name
					}
				}
				if hit != "" && !allowed[file+":"+where] {
					out = append(out, file+": "+where+" names "+hit+" and is not on the list")
				}
				return true
			})
		}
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
					}
				}
			}
			report(where, d)
		}
	}
	sort.Strings(out)
	return slices.Compact(out)
}

// personalRepoGo reads every non-test, non-generated Go file of the product.
func personalRepoGo(t *testing.T) map[string]string {
	t.Helper()
	root := filepath.Join("..", "..", "..")
	out := map[string]string{}
	for _, dir := range []string{"cmd", "internal", "test"} {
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

func personalRepoSQL(t *testing.T) map[string]string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join("..", "..", "..", "db", "queries", "*.sql"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("read db/queries: %v (%d files)", err, len(paths))
	}
	out := map[string]string{}
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		out["db/queries/"+filepath.Base(p)] = string(b)
	}
	return out
}

// TestPersonalDetails_EveryNamingIsOnTheClosedList is the allow-list over the repository: no finding in
// db/queries and none in the product's Go; every listed place is outside the areas the card leaves out
// (the tap path, /v1, the feed, the ledger, the CSV / XLSX / PDF writers); the reserved deletion paths
// stand on the list by name. ANTI-VACUITY: the scan reads the three statements and finds them named in
// the listed places.
func TestPersonalDetails_EveryNamingIsOnTheClosedList(t *testing.T) {
	sqlFiles, goFiles := personalRepoSQL(t), personalRepoGo(t)
	for _, f := range personalSQLFindings(sqlFiles) {
		t.Error(f)
	}
	for _, f := range personalGoFindings(goFiles) {
		t.Error(f)
	}
	for _, p := range personalPlaces {
		for _, never := range personalNeverHere {
			if p.file != "" && strings.HasPrefix(p.file, never) {
				t.Errorf("the list holds %s:%s, in %s -- an area the card leaves out", p.file, p.function, never)
			}
		}
		if p.file != "" && personalExportFile.MatchString(filepath.Base(p.file)) {
			t.Errorf("the list holds %s:%s, a CSV / XLSX / PDF writer", p.file, p.function)
		}
	}
	reserved := 0
	for _, p := range personalPlaces {
		if p.file == "" {
			reserved++
		}
	}
	// M17-06 filled two of the card's four reserved places (the card's handler, the birthday counter); Q13 S6 filled the
	// anonymisation's, Q13-S5 the business erasure's (M16-61): none is reserved any more.
	if reserved != 0 {
		t.Errorf("%d reserved places on the list, want none (Q13-S5 filled the last, M16-61's)", reserved)
	}
	// Each statement is named in a listed place's file (M16-63: the retention count is named in its own package, not in
	// employeepersonal.go).
	for name := range personalStatements {
		found := false
		for _, p := range personalPlaces {
			if p.file != "" && strings.Contains(goFiles[p.file], name) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("ANTI-VACUITY: no listed place's file names %s -- the scan is reading something else", name)
		}
	}
}

// TestPersonalDetails_TheAllowListCatchesTheShapesTheCardNames is the mutation set, injected into the
// real tree's text: a CSV writer calling the read, a ledger query naming the table, the tap path naming it
// in a string, a /v1 handler calling the domain's read, and an export-named file in this package -- each
// is a finding; the real tree alone is none (the CONTROL).
func TestPersonalDetails_TheAllowListCatchesTheShapesTheCardNames(t *testing.T) {
	sqlFiles, goFiles := personalRepoSQL(t), personalRepoGo(t)
	if n := len(personalSQLFindings(sqlFiles)) + len(personalGoFindings(goFiles)); n != 0 {
		t.Fatalf("CONTROL: the real tree has %d findings", n)
	}
	for _, m := range []struct {
		what, file, src string
		sql             bool
		inject          string // with src empty: a statement put first into the real file's APIEmployeeByID
	}{
		{"a CSV writer calling the read", "internal/handler/rostercsv.go",
			"package handler\nfunc exportRoster(q interface{ GetEmployeePersonalDetails() }) { q.GetEmployeePersonalDetails() }\n", false, ""},
		{"a ledger query naming the table", "db/queries/ledger.sql",
			"-- name: LedgerWithBirthdays :many\nSELECT d.birth_date FROM employee_personal_details d WHERE d.tenant_id = @tenant_id;\n", true, ""},
		{"the tap path naming it in a string", "internal/domain/checkin/sneak.go",
			"package checkin\nconst q = `SELECT nationality FROM employee_personal_details`\n", false, ""},
		{"a /v1 handler calling the domain's read", "internal/handler/api/sneak.go",
			"package api\nfunc show(s interface{ PersonalDetails() }) { s.PersonalDetails() }\n", false, ""},
		{"an export file in this package", "internal/domain/tenant/rosterxlsx.go",
			"package tenant\nfunc rows(q interface{ GetEmployeePersonalDetails() }) { q.GetEmployeePersonalDetails() }\n", false, ""},
		// The /v1 reads live in this package: the package is no boundary.
		{"a /v1 read in staffapi.go calling the domain's read", "internal/domain/tenant/staffapi.go", "", false,
			"_, _ = s.PersonalDetails(ctx, uuid.Nil, uuid.Nil)"},
		// The 2nd audit round: a method value calls the read with no CallExpr naming it.
		{"a /v1 read in staffapi.go taking the read as a method value", "internal/domain/tenant/staffapi.go", "", false,
			"read := s.PersonalDetails; _, _ = read(ctx, uuid.Nil, uuid.Nil)"},
		{"an export-shaped caller in this package calling the domain's read", "internal/domain/tenant/rostercsv.go",
			"package tenant\nfunc (s *Staff) rosterCSV() { s.PersonalDetails(nil, [16]byte{}, [16]byte{}) }\n", false, ""},
	} {
		t.Run(m.what, func(t *testing.T) {
			var findings []string
			if m.sql {
				files := map[string]string{}
				for k, v := range sqlFiles {
					files[k] = v
				}
				files[m.file] += "\n" + m.src
				findings = personalSQLFindings(files)
			} else {
				files := map[string]string{}
				for k, v := range goFiles {
					files[k] = v
				}
				if m.src == "" {
					// Into the real file: the first statement of the real APIEmployeeByID reaches the read.
					src := files[m.file]
					i := strings.Index(src, "func (s *Staff) APIEmployeeByID(")
					if i < 0 {
						t.Fatalf("PREMISE: %s has no APIEmployeeByID to inject into", m.file)
					}
					j := strings.Index(src[i:], "{\n")
					if j < 0 {
						t.Fatalf("PREMISE: %s's APIEmployeeByID has no body to inject into", m.file)
					}
					at := i + j + 2
					files[m.file] = src[:at] + "\t" + m.inject + "\n" + src[at:]
				} else {
					files[m.file] = m.src
				}
				findings = personalGoFindings(files)
			}
			if len(findings) == 0 {
				t.Fatalf("the mutant %s gave no finding", m.file)
			}
			if !strings.Contains(strings.Join(findings, "\n"), m.file) {
				t.Errorf("the findings do not name %s: %v", m.file, findings)
			}
		})
	}
}
