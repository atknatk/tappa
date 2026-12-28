package db

// scopefilter_test.go -- M17-04's text scan (docs/plan/m17-ik.md M17-04 "boş dizi tuzağı taraması"; ADR 0052 Ç1). A
// branch manager's view is two parameters, scope_all and scope_locations, and every statement that takes them takes
// them in ONE of three shapes:
//
//	PLACE  (sqlc.arg('scope_all')::boolean OR x.location_id = ANY(sqlc.arg('scope_locations')::uuid[]))
//	VENUE  (sqlc.arg('scope_all')::boolean OR l.id = ANY(sqlc.arg('scope_locations')::uuid[]))   -- locations l only
//	PUNCH  (sqlc.arg('scope_all')::boolean OR (x.location_id = ANY(sqlc.arg('scope_locations')::uuid[]) AND EXISTS
//	        (SELECT 1 FROM public.employees se WHERE se.tenant_id = @tenant_id AND se.id = x.employee_id
//	         AND se.location_id = ANY(sqlc.arg('scope_locations')::uuid[]))))
//
// THE TRAP IS THE EMPTY ARRAY. `= ANY('{}')` is false -- an empty scope reads nothing, which is the point. Every
// "helpful" rewrite turns it into everything: `cardinality(@locs) = 0 OR ...`, `array_length(...) IS NULL OR ...`,
// `NOT (x <> ALL(...))` on a NULL, `coalesce(@locs, ...)`, a `'{}'` default. So the scan removes the two canonical
// shapes from each statement and requires that NO mention of either parameter is left -- any other use is red --
// (one named exception: CountPendingPunchClaims chooses its plan on the explicit bit, scopeBitReads) -- and the list
// of scoped statements is pinned, so a filter cannot quietly leave a statement either. The Go half: the
// two fields sqlc generates are filled from a permission.View's own two methods, never a literal.

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
)

// scopedStatements are the statements that filter by the view (M17-04): the panel's reads of people, punches, the
// review and claim queues and their counts, The Roll and its CSV, Odd shapes, venues, departments, plaques, phone
// approvals, the Shifts page's units and the shift log. Adding a statement here is the decision that it is a scoped read; removing one needs the card.
var scopedStatements = []string{
	"CountAnomalySignals", "CountDirectory", "CountMaskedOpenCheckIns", "CountOnTheFloorByVenue", "CountPanelEmployeesByStatus",
	"CountPanelTransactionsByVerdict", "CountPendingFlagged", "CountPendingPunchClaims", "CountPracticeTaps",
	"CountReviewsSince", "CountUpcomingBirthdays", "GetEmployeeCardInView", "GetRosterCursorAnchor", "GetTransactionReviewInView", "ListAnomalyPeople", "ListAnomalyPlaqueJumps", "ListAnomalyPlaques", "ListAnomalyPlaquesInView", "ListAnomalyPolicySids",
	"ListAnomalyVenues", "ListCheckoutsWithoutCheckIn", "ListEmployeeCardActivity", "ListEmployeeUnitHistory", "ListFlaggedForReview", "ListLastTapsForEmployees", "ListOpenActivationRequests",
	"ListOpenCheckIns", "ListPanelDepartments", "ListPanelEmployees", "ListPanelLocations", "ListPanelTransactions",
	"ListPendingPunchClaims", "ListPunchClaimChain", "ListRecentDeletionRequests", "ListRecentTapsForEmployee", "ListTagViewCounters", "ListTagsForTenant",
	"ListTapsTakenTogether", "ListWorkedShiftEvents", "TenantHasAnyTransaction",
	// M17-16: the Shifts page's picker (the scope's units) and the shift log (its entries, children and writers).
	"ListShiftUnitsInView", "ListShiftLogEntries", "ListShiftLogChildren", "ListShiftLogWriters",
	// M17-32: the parity path's countable set, ListWorkedShiftEvents' predicate inside the statement.
	"ListCountablePunches",
	// M17-40: the Overtime page's candidates, the PLACE predicate over their unit rows in force by the month's last day.
	"ListOvertimeRowPeople",
	// M17-47q: the queues' "Week locked" badge, the queues' own PUNCH predicate inside the statement.
	"ListLockedRecordsOfPage",
}

var (
	scopePlace = regexp.MustCompile(`\(sqlc\.arg\('scope_all'\)::boolean OR ([a-z]+)\.location_id = ANY\(sqlc\.arg\('scope_locations'\)::uuid\[\]\)\)`)
	scopeVenue = regexp.MustCompile(`\(sqlc\.arg\('scope_all'\)::boolean OR l\.id = ANY\(sqlc\.arg\('scope_locations'\)::uuid\[\]\)\)`)
	scopePunch = regexp.MustCompile(`\(sqlc\.arg\('scope_all'\)::boolean OR \(([a-z]+)\.location_id = ANY\(sqlc\.arg\('scope_locations'\)::uuid\[\]\) AND EXISTS \(SELECT 1 FROM public\.employees se WHERE se\.tenant_id = @tenant_id AND se\.id = ([a-z]+)\.employee_id AND se\.location_id = ANY\(sqlc\.arg\('scope_locations'\)::uuid\[\]\)\)\)\)`)
	sqlComment = regexp.MustCompile(`--[^\n]*`)
	spaces     = regexp.MustCompile(`\s+`)
	stmtName   = regexp.MustCompile(`(?m)^-- name: (\w+)`)
	// scopeFieldGo is a generated params field filled in product code; the value must be a view's own method.
	scopeFieldGo = regexp.MustCompile(`\bScope(All|Locations):\s*([^,\n}]+)`)
)

// scopeBitReads are the statements that read scope_all alone, with the exact text: a plan chosen on the explicit
// bit (head office's view takes the count's fast path), never on the list.
var scopeBitReads = map[string]string{
	"CountPendingPunchClaims": "CASE WHEN sqlc.arg('scope_all')::boolean THEN",
}

// scopedSQL reads db/queries and answers, per statement that names either parameter, its text with comments removed
// and whitespace collapsed.
func scopedSQL(t *testing.T) map[string]string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join("..", "..", "db", "queries", "*.sql"))
	if err != nil || len(files) == 0 {
		t.Fatalf("PREMISE: no query files (%v)", err)
	}
	out := map[string]string{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		src := string(b)
		idx := stmtName.FindAllStringSubmatchIndex(src, -1)
		for i, m := range idx {
			end := len(src)
			if i+1 < len(idx) {
				end = idx[i+1][0]
			}
			name := src[m[2]:m[3]]
			body := spaces.ReplaceAllString(sqlComment.ReplaceAllString(src[m[1]:end], ""), " ")
			if strings.Contains(body, "scope_all") || strings.Contains(body, "scope_locations") {
				out[name] = body
			}
		}
	}
	return out
}

// scopeLeftover is what remains of a statement's mentions of the view once its canonical predicates are removed: ""
// when every mention is canonical.
func scopeLeftover(name, body string) string {
	if bit, ok := scopeBitReads[name]; ok {
		body = strings.Replace(body, bit, "<bit>", 1)
	}
	if strings.Contains(body, "FROM locations l ") || strings.Contains(body, "FROM public.locations l ") {
		body = scopeVenue.ReplaceAllString(body, "<venue>")
	}
	body = scopePunch.ReplaceAllStringFunc(body, func(m string) string {
		sub := scopePunch.FindStringSubmatch(m)
		if sub[1] != sub[2] {
			return m // the punch's venue and the person must be the same row's
		}
		return "<punch>"
	})
	body = scopePlace.ReplaceAllString(body, "<place>")
	var left []string
	for _, word := range []string{"scope_all", "scope_locations", "cardinality(", "array_length(", "<> ALL", "<> all", "'{}'"} {
		if strings.Contains(body, word) {
			left = append(left, word)
		}
	}
	return strings.Join(left, ", ")
}

// TestScopeFilter_EveryScopedQueryUsesTheOnePredicate: the statements that name the view are exactly
// scopedStatements, and in each of them every mention is one of the two canonical shapes -- no other use of either
// parameter, and no empty-array rewrite, survives. The Go half follows.
func TestScopeFilter_EveryScopedQueryUsesTheOnePredicate(t *testing.T) {
	stmts := scopedSQL(t)
	var names []string
	for n, body := range stmts {
		names = append(names, n)
		if left := scopeLeftover(n, body); left != "" {
			t.Errorf("%s: outside the two canonical predicates it still says %s -- the empty array must read nothing", n, left)
		}
	}
	sort.Strings(names)
	want := slices.Sorted(slices.Values(scopedStatements))
	if !slices.Equal(names, want) {
		t.Errorf("the statements that filter by the view are %v, want %v", names, want)
	}
}

// TestScopeFilter_TheTrapsAreCaught: the scan's own controls -- each rewrite of the empty array the header names, put
// into a canonical statement, is left over; the canonical shapes alone leave nothing.
func TestScopeFilter_TheTrapsAreCaught(t *testing.T) {
	const place = `(sqlc.arg('scope_all')::boolean OR t.location_id = ANY(sqlc.arg('scope_locations')::uuid[]))`
	const punch = `(sqlc.arg('scope_all')::boolean OR (t.location_id = ANY(sqlc.arg('scope_locations')::uuid[]) AND EXISTS (SELECT 1 FROM public.employees se WHERE se.tenant_id = @tenant_id AND se.id = t.employee_id AND se.location_id = ANY(sqlc.arg('scope_locations')::uuid[]))))`
	for _, ok := range []string{"WHERE " + place, "WHERE " + punch, "WHERE " + place + " AND " + punch} {
		if left := scopeLeftover("", ok); left != "" {
			t.Errorf("a canonical statement is left with %s", left)
		}
	}
	// The Go half's controls.
	if n, bad := scopeFieldsBad("p{ScopeAll: view.All(), ScopeLocations: f.View.Locations(),\n}"); n != 2 || len(bad) != 0 {
		t.Errorf("the Go scan refuses a view's own methods: %d %v", n, bad)
	}
	for _, src := range []string{"p{ScopeAll: true, ScopeLocations: view.Locations()}", "p{ScopeAll: view.All(), ScopeLocations: []uuid.UUID{}}",
		"p{ScopeAll: view.All() || x, ScopeLocations: nil}", "p{ScopeAll: !view.All()}"} {
		if _, bad := scopeFieldsBad(src); len(bad) == 0 {
			t.Errorf("the Go scan passes %s", src)
		}
	}
	for _, bad := range []string{
		"WHERE (cardinality(sqlc.arg('scope_locations')::uuid[]) = 0 OR " + place[1:],
		"WHERE (array_length(sqlc.arg('scope_locations')::uuid[], 1) IS NULL OR " + place[1:],
		"WHERE " + place + " OR NOT (t.location_id <> ALL(sqlc.arg('scope_locations')::uuid[]))",
		"WHERE t.location_id = ANY(coalesce(sqlc.arg('scope_locations')::uuid[], '{}'))",
		"WHERE (sqlc.arg('scope_all')::boolean OR true)",
		strings.Replace("WHERE "+punch, "se.id = t.employee_id", "se.id = u.employee_id", 1),
		"WHERE " + place + " AND sqlc.arg('scope_locations')::uuid[] = '{}'",
		"FROM employees e WHERE (sqlc.arg('scope_all')::boolean OR e.id = ANY(sqlc.arg('scope_locations')::uuid[]))",
		"SELECT CASE WHEN sqlc.arg('scope_all')::boolean THEN 1 END FROM transactions t",
	} {
		if scopeLeftover("", bad) == "" {
			t.Errorf("the scan passes a rewrite: %s", bad)
		}
	}
}

// scopeFieldsBad answers how many Scope fields src fills and the fillings that are not a view's own method: the
// value of ScopeAll must be `<ident>.All()` and of ScopeLocations `<ident>.Locations()` (a selector chain allowed).
func scopeFieldsBad(src string) (int, []string) {
	good := map[string]*regexp.Regexp{
		"All":       regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.]*\.All\(\)$`),
		"Locations": regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.]*\.Locations\(\)$`),
	}
	var bad []string
	all := scopeFieldGo.FindAllStringSubmatch(src, -1)
	for _, m := range all {
		if v := strings.TrimSpace(m[2]); !good[m[1]].MatchString(v) {
			bad = append(bad, "Scope"+m[1]+": "+v)
		}
	}
	return len(all), bad
}

// TestScopeFilter_TheGoFieldsAreAViewsOwnMethods: in product code (internal/store and tests aside) every ScopeAll is
// filled with a view's All() and every ScopeLocations with its Locations() -- never `true`, never a literal slice.
func TestScopeFilter_TheGoFieldsAreAViewsOwnMethods(t *testing.T) {
	root := filepath.Join("..", "..")
	seen := 0
	err := filepath.WalkDir(filepath.Join(root, "internal"), func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "store" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		n, bad := scopeFieldsBad(string(b))
		seen += n
		for _, v := range bad {
			t.Errorf("%s: %s, want a permission.View's own method", path, v)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if seen < 2*len(scopedStatements) {
		t.Errorf("PREMISE: %d scope fields found in product code, want at least %d", seen, 2*len(scopedStatements))
	}
}
