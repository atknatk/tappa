package db

// leaveview_test.go -- M17-26's view-definition scan (docs/plan/m17-ik.md M17-26, "Görünüm tanımı"; M17-20's "bir kaydın
// görünümü", M17-22's view.go): every product Go file that reads leave records -- a db/queries statement over
// leave_records, or the gates' readFacts -- stands in internal/domain/leave and asks view.go's one definition (inView,
// the lookup by id, or labels.go's viewShows, which walks view.go's home resolver), unless it is the gates' counted read
// itself. A record's Mondays are walked only where the definition lives. The LIMIT half of the card's sentence is
// TestLeave00144_EveryLeaveReadIsLiveAndUnlimited's (no reader limits rows before Go's view).

import (
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const leaveDomainDir = "internal/domain/leave/"

var (
	// leaveViewEntry is a call of view.go's definition: inView (an actor), lookup (one id), viewShows (a request's View).
	leaveViewEntry = regexp.MustCompile(`\bs\.(?:inView|lookup|viewShows)\(`)
	// leaveViewHome is the definition's own step: a Monday's home venue (view.go's homeUnit, the Service's home field).
	leaveViewHome = regexp.MustCompile(`\bs\.home\(|\bhomeUnit\(`)
	// leaveFactsCall is a call of read.go's readFacts (its definition is "func (s *Service) readFacts(", no dot before).
	leaveFactsCall = regexp.MustCompile(`\.readFacts\(`)
)

// leaveViewHomes are the files that walk a record's Mondays themselves, each with why.
var leaveViewHomes = map[string]string{
	"internal/domain/leave/view.go":   "the definition: homeUnit and inView",
	"internal/domain/leave/labels.go": "viewShows: inView asked of a request's View, through view.go's home resolver",
}

// leaveCountedReads are the files that read leave records without asking the view, each with why. Their records are
// counted for a write's own rules and never returned; every caller of readFacts is held to the view by the scan.
var leaveCountedReads = map[string]string{
	"internal/domain/leave/read.go": "readFacts: the gates' counted facts (every unit, every record); never shown",
	// M17-24: the HR settings page's pending count per type. Head office alone asks it (ActLeaveSettings), and head
	// office's view of a record looks at no unit, so the business-wide count is exactly what its view holds; a number,
	// never a record.
	"internal/domain/leave/settings.go": "CountPendingLeaveByType: head office's pending count per type (ActLeaveSettings)",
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

// leaveViewFindings is every file that reads leave records outside the leave domain, every one inside it that asks no
// view and is not a counted read, every walk of a record's Mondays off leaveViewHomes, and every stale entry.
func leaveViewFindings(files map[string]string, reads []string) []string {
	var calls []*regexp.Regexp
	for _, name := range reads {
		calls = append(calls, regexp.MustCompile(`\.`+regexp.QuoteMeta(name)+`\(`))
	}
	var out []string
	reading, homes := map[string]bool{}, map[string]bool{}
	for _, rel := range slices.Sorted(maps.Keys(files)) {
		src := files[rel]
		if leaveViewHome.MatchString(src) {
			homes[rel] = true
			if _, ok := leaveViewHomes[rel]; !ok {
				out = append(out, rel+" walks a record's Mondays itself: the view has one definition (view.go)")
			}
		}
		reads := leaveFactsCall.MatchString(src)
		for _, c := range calls {
			reads = reads || c.MatchString(src)
		}
		if !reads {
			continue
		}
		reading[rel] = true
		switch _, counted := leaveCountedReads[rel]; {
		case !strings.HasPrefix(rel, leaveDomainDir):
			out = append(out, rel+" reads leave records outside internal/domain/leave: the view is the leave domain's")
		case !counted && !leaveViewEntry.MatchString(src):
			out = append(out, rel+" reads leave records and asks no view: call view.go's inView, lookup or viewShows")
		}
	}
	for rel := range leaveViewHomes {
		if !homes[rel] {
			out = append(out, "leaveViewHomes holds "+rel+", which walks no Monday (stale)")
		}
	}
	for rel := range leaveCountedReads {
		if !reading[rel] {
			out = append(out, "leaveCountedReads holds "+rel+", which reads no leave record (stale)")
		}
	}
	slices.Sort(out)
	return out
}

// TestLeaveView_EveryReaderAsksTheOneDefinition: the real tree has no finding (ANTI-VACUITY: the reads exist and the
// files that make them are read); each injected shape below is one -- a reader in the leave domain that calls a
// statement and no view (the card's positive control), a handler calling a leave statement, a domain file calling
// readFacts and no view, a second walk of the Mondays, and stale entries.
func TestLeaveView_EveryReaderAsksTheOneDefinition(t *testing.T) {
	files, reads := leaveRepoGo(t), leaveRecordReads(t)
	for _, must := range []string{"ListLivePersonLeave", "ListLivePeopleLeave", "GetLeaveRecord"} {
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

	for _, m := range []struct{ what, file, src string }{
		{"a leave reader that calls a statement and no view", leaveDomainDir + "sneak.go",
			"package leave\nfunc (s *Service) sneak(q *store.Queries) { q.ListLivePeopleLeave(ctx, p) }\n"},
		{"a handler calling a leave statement", "internal/handler/sneak.go",
			"package handler\nfunc sneak(q interface{ ListLivePersonLeave() }) { q.ListLivePersonLeave() }\n"},
		{"a domain file calling readFacts and no view", leaveDomainDir + "sneak.go",
			"package leave\nfunc (s *Service) sneak() { f, _ := s.readFacts(ctx, q, a, b, d, n); _ = f }\n"},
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
	t.Run("a stale counted read", func(t *testing.T) {
		leaveCountedReads[leaveDomainDir+"birth.go"] = "a stale entry"
		defer delete(leaveCountedReads, leaveDomainDir+"birth.go")
		if got := leaveViewFindings(files, reads); len(got) != 1 || !strings.Contains(got[0], "stale") {
			t.Errorf("a stale counted read: %q, want the one stale finding", got)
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

// leaveAuditWrite is an audit row written from Go: the Event literal every writer builds.
var leaveAuditWrite = regexp.MustCompile(`\baudit\.Event\{`)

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
		case listed && (n != 1 || !writer.MatchString(files[rel])):
			out = append(out, rel+": its one audit writer takes its closed detail type and builds one Event")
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
