package db

// leaveview_test.go -- M17-26's view-definition scan (docs/plan/m17-ik.md M17-26, "Görünüm tanımı"; M17-20's "bir kaydın
// görünümü", M17-22's view.go): every product FUNCTION that reads leave records -- a db/queries statement over
// leave_records, read.go's readFacts, or leave.go's getRecord -- stands in internal/domain/leave and itself asks view.go's
// one definition (inView, the lookup by id, or labels.go's viewShows, which walks view.go's home resolver), unless it is
// on leaveUnviewedReaders with a reason. The scan is function-level (go/ast): a view-less reader in a file that asks the
// view elsewhere is red. Outside the leave domain any read is red, unless its file is on leaveOutsideCounters (a count,
// never a record). A record's Mondays are walked only where the
// definition lives. The LIMIT half of the card's sentence is TestLeave00144_EveryLeaveReadIsLiveAndUnlimited's.

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const leaveDomainDir = "internal/domain/leave/"

var (
	// leaveViewHome is the definition's own step: a Monday's home venue (view.go's homeUnit, the Service's home field).
	leaveViewHome = regexp.MustCompile(`\bs\.home\(|\bhomeUnit\(`)
	// leaveViewAsks are view.go's definition, called on the Service: inView (an actor), lookup (one id), viewShows (a
	// request's View).
	leaveViewAsks = []string{"inView", "lookup", "viewShows"}
	// leaveReadHelpers are the leave domain's own read primitives beside the sqlc statements: the gates' facts and the
	// one record by id.
	leaveReadHelpers = []string{"readFacts", "getRecord"}
)

// leaveViewHomes are the files that walk a record's Mondays themselves, each with why.
var leaveViewHomes = map[string]string{
	"internal/domain/leave/view.go":   "the definition: homeUnit and inView",
	"internal/domain/leave/labels.go": "viewShows: inView asked of a request's View, through view.go's home resolver",
}

// leaveUnviewedReaders are the functions ("file:Func") that read leave records without asking the view themselves,
// each with why: a counted read (a number or a rule's input, never a record shown), a primitive whose every caller is
// scanned, or a reader its caller gates.
var leaveUnviewedReaders = map[string]string{
	"internal/domain/leave/read.go:readFacts": "counted: the gates' facts (every unit, every record); never shown",
	"internal/domain/leave/settings.go:pendingByType": "counted: head office's pending count per type (ActLeaveSettings, " +
		"settings.go mayEditSettings); head office's view looks at no unit, so the business-wide count is its view's",
	"internal/domain/leave/leave.go:getRecord":  "primitive: the one record by id; every caller is scanned (lookup asks the view)",
	"internal/domain/leave/decide.go:decideOne": "caller-gated: Decide looks every id up through lookup before any decision",
	"internal/domain/leave/plan.go:UnitLabels": "caller-gated, two callers in internal/domain/shifts/bulk.go: the source's " +
		"labels pass only the people FullView holds; heldDays passes every person and reads only the untyped Planned bit " +
		"(a held day, no type -- M17-15's named cost, card correction 17 (a))",
	"internal/domain/leave/plan.go:endedBySlices": "caller-gated: the slice arm returns before the view step (plan.go, " +
		"in.Label empty); its gate is the plan write's ActShiftPlan on the unit, and the unit owns its label (00144's " +
		"leave_plan_entry_names_the_unit, M17-23 cost (e)) -- the plan arm's own unit",
	"internal/domain/leave/leave.go:recordWeeks": "counted (M17-31 choice 8): a record's unit-weeks, the week lock's Go " +
		"gate on its step -- a rule's input, never shown",
	"internal/domain/leave/weekopen.go:WeekOpen": "counted (M17-31 choice 13): the pre-lock list's two numbers for head " +
		"office (ActWeekLock), whose view looks at no unit; no record, type or reason leaves it",
	"internal/domain/leave/card.go:AnnualCard": "card-gated (M17-25): ActLeaveRead over the person's profile venue " +
		"(card.go), the card's own rule, not view.go's dated unit; annual records only",
	"internal/domain/leave/api.go:ApprovedForAPI": "the business's own read (M17-45 choices 1, 3): /v1's reader is the " +
		"business itself (an API key or a grant) behind the RMS gate, so there is no panel view to ask; the class leaves, " +
		"never the type",
	"internal/domain/leave/plan.go:LeaveOnDays": "the business's own question (M17-44b choice 7): /v1's plan write asks " +
		"which dates hold leave of the leave class for the business itself (the API identity is the whole business, " +
		"behind the connection gate), so there is no panel view; only a date leaves it (422 leave_on_day), never the type " +
		"or the record",
	"internal/domain/leave/request.go:Request": "the person's own (M17-56, U5): the reader is the session's person and " +
		"the records are their own -- the overlap and the gates read their own facts, so there is no panel view to ask " +
		"(the person's own sentence tells them nothing of another's)",
	"internal/domain/leave/request.go:OwnRequests": "the person's own (M17-56, U5-a): the session's person's own " +
		"requests (origin 'employee'), their outcome only -- never a reason, a writer or a decider",
}

// leaveOutsideCounters are the files outside the leave domain that read leave records only to count them, each with
// why: no record, type, date or reason leaves them, so there is no view to ask.
var leaveOutsideCounters = map[string]string{
	"internal/domain/retention/count.go": "counted (M16-63, Q13's dry run): CountRetentionReach's two numbers -- the " +
		"left people's leave records and steps, every record live or not -- go to the log as figures; no record is shown",
}

// leaveRecordReads are the sqlc statements that read leave_records (FROM or JOIN), as Go method names.
func leaveRecordReads(t *testing.T) []string {
	t.Helper()
	var out []string
	for name, stmt := range leaveQueryStatements(t) {
		if leaveReference.MatchString(planLineComment.ReplaceAllString(stmt, "")) {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

// leaveFuncReads is, per function of one leave-domain file, whether it reads leave records and whether it asks the view.
func leaveFuncReads(rel, src string, reads []string) (map[string][2]bool, error) {
	f, err := parser.ParseFile(token.NewFileSet(), rel, src, 0)
	if err != nil {
		return nil, err
	}
	out := map[string][2]bool{}
	for _, d := range f.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok || fd.Body == nil {
			continue
		}
		var reading, asking bool
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			switch fun := call.Fun.(type) {
			case *ast.SelectorExpr:
				reading = reading || slices.Contains(reads, fun.Sel.Name) || slices.Contains(leaveReadHelpers, fun.Sel.Name)
				if x, ok := fun.X.(*ast.Ident); ok && x.Name == "s" && slices.Contains(leaveViewAsks, fun.Sel.Name) {
					asking = true
				}
			case *ast.Ident:
				reading = reading || slices.Contains(leaveReadHelpers, fun.Name)
			}
			return true
		})
		out[fd.Name.Name] = [2]bool{reading, asking}
	}
	return out, nil
}

// leaveViewFindings is every file that reads leave records outside the leave domain, every function inside it that
// reads and asks no view off leaveUnviewedReaders, every walk of a record's Mondays off leaveViewHomes, and every stale
// entry.
func leaveViewFindings(files map[string]string, reads []string) []string {
	var calls []*regexp.Regexp
	for _, name := range append(slices.Clone(reads), leaveReadHelpers...) {
		calls = append(calls, regexp.MustCompile(`\.`+regexp.QuoteMeta(name)+`\(`))
	}
	var out []string
	unviewed, homes, counters := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, rel := range slices.Sorted(maps.Keys(files)) {
		src := files[rel]
		if leaveViewHome.MatchString(src) {
			homes[rel] = true
			if _, ok := leaveViewHomes[rel]; !ok {
				out = append(out, rel+" walks a record's Mondays itself: the view has one definition (view.go)")
			}
		}
		if !strings.HasPrefix(rel, leaveDomainDir) {
			for _, c := range calls {
				if c.MatchString(src) {
					counters[rel] = true
					if _, ok := leaveOutsideCounters[rel]; !ok {
						out = append(out, rel+" reads leave records outside internal/domain/leave: the view is the leave domain's")
					}
					break
				}
			}
			continue
		}
		funcs, err := leaveFuncReads(rel, src, reads)
		if err != nil {
			out = append(out, rel+" does not parse: "+err.Error())
			continue
		}
		for _, name := range slices.Sorted(maps.Keys(funcs)) {
			if rw := funcs[name]; rw[0] && !rw[1] {
				key := rel + ":" + name
				unviewed[key] = true
				if _, ok := leaveUnviewedReaders[key]; !ok {
					out = append(out, key+" reads leave records and asks no view: call view.go's inView, lookup or viewShows")
				}
			}
		}
	}
	for rel := range leaveViewHomes {
		if !homes[rel] {
			out = append(out, "leaveViewHomes holds "+rel+", which walks no Monday (stale)")
		}
	}
	for rel := range leaveOutsideCounters {
		if strings.HasPrefix(rel, leaveDomainDir) || !counters[rel] {
			out = append(out, "leaveOutsideCounters holds "+rel+", which is no counted read outside the leave domain (stale)")
		}
	}
	for key := range leaveUnviewedReaders {
		if !unviewed[key] {
			out = append(out, "leaveUnviewedReaders holds "+key+", which is no view-less reader (stale)")
		}
	}
	slices.Sort(out)
	return out
}

// TestLeaveView_EveryReaderAsksTheOneDefinition: the real tree has no finding (ANTI-VACUITY: the reads exist and the
// files that make them are read); each injected shape below is one -- a reader in the leave domain that calls a
// statement and no view (the card's positive control), the same reader planted in a file that asks the view elsewhere
// (the scan is per function), a handler calling a leave statement, a function calling readFacts or getRecord and no
// view, a second walk of the Mondays, and stale entries.
func TestLeaveView_EveryReaderAsksTheOneDefinition(t *testing.T) {
	files, reads := leaveRepoGo(t), leaveRecordReads(t)
	// M17-35 widens the list on purpose: ListPersonRejectedLeave is a reader, and RejectedLeave asks the view.
	for _, must := range []string{"ListLivePersonLeave", "ListLivePeopleLeave", "GetLeaveRecord", "ListPersonRejectedLeave"} {
		if !slices.Contains(reads, must) {
			t.Fatalf("ANTI-VACUITY: %s is not among the statements reading leave_records (%v)", must, reads)
		}
	}
	for _, must := range []string{"internal/domain/leave/view.go", "internal/domain/leave/read.go", "internal/domain/leave/leave.go"} {
		if _, ok := files[must]; !ok {
			t.Fatalf("ANTI-VACUITY: the scan does not read %s", must)
		}
	}
	for _, f := range leaveViewFindings(files, reads) {
		t.Error(f)
	}

	const reader = "\nfunc (s *Service) sneak(q *store.Queries) { q.ListLivePeopleLeave(ctx, p) }\n"
	for _, m := range []struct{ what, file, src string }{
		{"a leave reader that calls a statement and no view", leaveDomainDir + "sneak.go", "package leave\n" + reader},
		{"a view-less reader in a file that asks the view", leaveDomainDir + "view.go", reader},
		{"a handler calling a leave statement", "internal/handler/sneak.go",
			"package handler\nfunc sneak(q interface{ ListLivePersonLeave() }) { q.ListLivePersonLeave() }\n"},
		// The counters' list is by file (M16-63): another file of the counting package is red like any outside reader.
		{"a second file of the counting package", "internal/domain/retention/sneak.go",
			"package retention\nfunc sneak(q interface{ ListLivePersonLeave() }) { q.ListLivePersonLeave() }\n"},
		{"a domain function calling readFacts and no view", leaveDomainDir + "sneak.go",
			"package leave\nfunc (s *Service) sneak() { f, _ := s.readFacts(ctx, q, a, b, d, n); _ = f }\n"},
		{"a domain function calling getRecord and no view", leaveDomainDir + "decide.go",
			"\nfunc (s *Service) sneak() { r, _ := getRecord(ctx, q, a, b); _ = r }\n"},
		{"a second walk of the Mondays", leaveDomainDir + "sneak.go",
			"package leave\nfunc (s *Service) sneak(rows []U, m D) bool { return s.home(rows, m) != uuid.Nil }\n"},
	} {
		t.Run(m.what, func(t *testing.T) {
			mutated := maps.Clone(files)
			mutated[m.file] += m.src
			if got := leaveViewFindings(mutated, reads); len(got) != 1 || !strings.HasPrefix(got[0], m.file) {
				t.Errorf("%s: findings %q, want the one finding naming %s", m.what, got, m.file)
			}
		})
	}
	t.Run("a stale unviewed reader", func(t *testing.T) {
		leaveUnviewedReaders[leaveDomainDir+"birth.go:born"] = "a stale entry"
		defer delete(leaveUnviewedReaders, leaveDomainDir+"birth.go:born")
		if got := leaveViewFindings(files, reads); len(got) != 1 || !strings.Contains(got[0], "stale") {
			t.Errorf("a stale unviewed reader: %q, want the one stale finding", got)
		}
	})
	t.Run("a stale home", func(t *testing.T) {
		leaveViewHomes[leaveDomainDir+"birth.go"] = "a stale entry"
		defer delete(leaveViewHomes, leaveDomainDir+"birth.go")
		if got := leaveViewFindings(files, reads); len(got) != 1 || !strings.Contains(got[0], "stale") {
			t.Errorf("a stale home: %q, want the one stale finding", got)
		}
	})
}

var (
	// leaveAuditWrite is an audit row written from Go: the Event literal every writer builds.
	leaveAuditWrite = regexp.MustCompile(`\baudit\.Event\{`)
	// leaveAuditDetail is the Event's detail as the writer's own closed parameter d, and nothing built around it.
	leaveAuditDetail = regexp.MustCompile(`\bDetail:\s*d\s*[,}\n]`)
)

// leaveTrailWriters are the leave domain's audit writers -- the closed list (M17-26). Each file builds one Event, inside
// one writer whose detail is a closed type, and each type's field set is pinned by the test named here:
//   - record: a leave record's transitions -- trailDetail (TestTrailDetail_CarriesNoTypeAndNoReason);
//   - entitlementTrail: an allowance's add and delete (M17-25) -- entitlementDetail, ids alone
//     (TestEntitlementDetail_CarriesNoTypeAndNoReason);
//   - trailSettings: the HR settings screen (M17-24) -- settingsTrail, field names, a holiday's date, a seed's year and
//     count (TestSettingsTrail_CarriesNamesNotValues). Its hr.leave_type_changed row names the type it edits in the
//     Target: that is the business's catalog, not anybody's leave.
var leaveTrailWriters = map[string]*regexp.Regexp{
	"internal/domain/leave/leave.go":        regexp.MustCompile(`func \(s \*Service\) record\([^)]*\bd trailDetail\)`),
	"internal/domain/leave/entitlements.go": regexp.MustCompile(`func \(s \*Service\) entitlementTrail\([^)]*\bd entitlementDetail\)`),
	"internal/domain/leave/settings.go":     regexp.MustCompile(`func \(s \*Service\) trailSettings\([^)]*\bd settingsTrail\)`),
}

// leaveTrailFindings is every audit row the leave domain writes off the closed list, a listed writer whose detail is
// not its closed type, and a stale entry.
func leaveTrailFindings(files map[string]string) []string {
	var out []string
	for _, rel := range slices.Sorted(maps.Keys(files)) {
		if !strings.HasPrefix(rel, leaveDomainDir) {
			continue
		}
		n := len(leaveAuditWrite.FindAllString(files[rel], -1))
		writer, listed := leaveTrailWriters[rel]
		switch {
		case listed && (n != 1 || !writer.MatchString(files[rel]) || !leaveAuditDetail.MatchString(files[rel])):
			out = append(out, rel+": its one audit writer takes its closed detail type and builds one Event with Detail: d")
		case !listed && n > 0:
			out = append(out, rel+" builds an audit Event off the closed list of leave's trail writers")
		}
	}
	for rel := range leaveTrailWriters {
		if _, ok := files[rel]; !ok {
			out = append(out, "leaveTrailWriters holds "+rel+", which is not read (stale)")
		}
	}
	slices.Sort(out)
	return out
}

// TestLeaveTrail_EveryWriterHasAClosedDetail (M17-26: "audit_log detail'i tip ve gerekçe taşımıyor"; M17-20's log
// rule; M17-25's hand-off: the allowance rows too): the leave domain writes audit rows only through leaveTrailWriters,
// each with its closed detail type. A new Event elsewhere, or a writer taking an open detail, is red.
func TestLeaveTrail_EveryWriterHasAClosedDetail(t *testing.T) {
	files := leaveRepoGo(t)
	for _, f := range leaveTrailFindings(files) {
		t.Error(f)
	}
	for _, m := range []struct{ what, file, add, replace, with string }{
		{what: "an Event in an unlisted leave file", file: leaveDomainDir + "plan.go",
			add: "\nfunc sneak() any { return audit.Event{Detail: map[string]string{\"type\": \"sick\"}} }\n"},
		{what: "the record writer taking an open detail", file: leaveDomainDir + "leave.go", replace: "d trailDetail)", with: "d any)"},
		{what: "the allowance writer taking an open detail", file: leaveDomainDir + "entitlements.go",
			replace: "d entitlementDetail)", with: "d map[string]any)"},
		{what: "the record writer wrapping its detail", file: leaveDomainDir + "leave.go",
			replace: "Detail: d,", with: "Detail: map[string]any{\"record\": d, \"type\": code},"},
		{what: "a second Event in a listed file", file: leaveDomainDir + "settings.go",
			add: "\nfunc sneak() any { return audit.Event{Detail: \"sick\"} }\n"},
	} {
		t.Run(m.what, func(t *testing.T) {
			mutated := maps.Clone(files)
			if _, ok := mutated[m.file]; !ok {
				t.Fatalf("PREMISE: %s is not read", m.file)
			}
			mutated[m.file] += m.add
			if m.replace != "" {
				if !strings.Contains(mutated[m.file], m.replace) {
					t.Fatalf("PREMISE: %s has no %q", m.file, m.replace)
				}
				mutated[m.file] = strings.Replace(mutated[m.file], m.replace, m.with, 1)
			}
			if got := leaveTrailFindings(mutated); len(got) != 1 || !strings.HasPrefix(got[0], m.file) {
				t.Errorf("%s: findings %q, want the one naming %s", m.what, got, m.file)
			}
		})
	}
	t.Run("a stale writer", func(t *testing.T) {
		mutated := maps.Clone(files)
		delete(mutated, leaveDomainDir+"settings.go")
		if got := leaveTrailFindings(mutated); len(got) != 1 || !strings.Contains(got[0], "stale") {
			t.Errorf("a stale writer: %q, want the one stale finding", got)
		}
	})
}
