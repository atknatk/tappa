package shifts

// phaseb_test.go -- M17-19 (Faz B kapanışı), "Tap yolu değişmedi": the shift plan stays out of the tap path. Two
// source checks, each with its control: the tap path's Go names no plan table, imports no plan package and calls no
// store method whose statement names a plan table; and the person's tap lock is the key it was before the plan, beside
// the plan's own namespaced key ('shift-plan:') and leave's ('leave:').

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// tapPathGo are the tap path's product files: the decision engine, the check-in that gathers, decides and writes, and
// the panel's tap handlers (browser, app, live QR) -- relative to the repository root.
var tapPathGo = []string{"internal/domain/tap/", "internal/domain/checkin/", "internal/sun/",
	"internal/handler/tap.go", "internal/handler/tapcontext.go", "internal/handler/checkin.go", "internal/handler/apptap.go",
	"internal/handler/livetap.go"}

var (
	planTable  = regexp.MustCompile(`(?i)\b(planned_shifts|shift_log|shift_templates|shift_template_slots)\b`)
	planImport = regexp.MustCompile(`"github\.com/atknatk/tappa/internal/domain/(shifts|shiftplan)"`)
	sqlName    = regexp.MustCompile(`(?m)^--\s*name:\s*([A-Za-z0-9_]+)`)
	sqlComment = regexp.MustCompile(`--[^\n]*`)
)

const repoRoot = "../../.."

// planStatements are the db/queries statements whose SQL names a plan table, by name.
func planStatements(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(repoRoot, "db", "queries", "*.sql"))
	if err != nil || len(files) == 0 {
		t.Fatalf("PREMISE: the queries: %v", err)
	}
	var out []string
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		src := string(b)
		heads := sqlName.FindAllStringSubmatchIndex(src, -1)
		for i, h := range heads {
			end := len(src)
			if i+1 < len(heads) {
				end = heads[i+1][0]
			}
			if planTable.MatchString(sqlComment.ReplaceAllString(src[h[1]:end], "")) {
				out = append(out, src[h[2]:h[3]])
			}
		}
	}
	return out
}

// tapPathSources are the tap path's product Go files (no test), path -> text.
func tapPathSources(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, p := range tapPathGo {
		full := filepath.Join(repoRoot, p)
		var paths []string
		if strings.HasSuffix(p, "/") {
			got, err := filepath.Glob(filepath.Join(full, "*.go"))
			if err != nil {
				t.Fatal(err)
			}
			paths = got
		} else {
			paths = []string{full}
		}
		for _, path := range paths {
			if strings.HasSuffix(path, "_test.go") {
				continue
			}
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("the tap path's %s: %v", p, err)
			}
			out[filepath.ToSlash(path)] = string(b)
		}
	}
	return out
}

// TestPhaseB_TheTapPathKnowsNoPlan: no tap path file names a plan table, imports the plan's packages or calls a store
// method whose statement names a plan table. CONTROL: the statement list holds the plan's own writers and readers, and
// the tap path's files are read (checkin.go calls the tap lock).
func TestPhaseB_TheTapPathKnowsNoPlan(t *testing.T) {
	stmts := planStatements(t)
	for _, want := range []string{"InsertPlannedShift", "InsertShiftLogChild", "ListLiveUnitShiftsInWeek", "InsertShiftTemplateSlot"} {
		if !slices.Contains(stmts, want) {
			t.Errorf("CONTROL: the plan's statements %v lack %s", stmts, want)
		}
	}
	// The plan's and leave's person locks read employees alone, so the table scan does not list them; a tap that took
	// either would wait on a plan or a leave write.
	stmts = append(stmts, "LockPlanPerson", "LockLeavePerson")
	srcs := tapPathSources(t)
	checkin, ok := srcs[filepath.ToSlash(filepath.Join(repoRoot, "internal/domain/checkin/checkin.go"))]
	if !ok || !strings.Contains(checkin, ".LockEmployeeForTap(") {
		t.Fatal("CONTROL: the check-in's source was not read, or it no longer takes the tap lock")
	}
	for path, src := range srcs {
		if m := planTable.FindString(src); m != "" {
			t.Errorf("%s names the plan table %s", path, m)
		}
		if m := planImport.FindString(src); m != "" {
			t.Errorf("%s imports %s", path, m)
		}
		for _, s := range stmts {
			if strings.Contains(src, "."+s+"(") {
				t.Errorf("%s calls %s, whose statement names a plan table", path, s)
			}
		}
	}
}

// statementOf is one named statement of a query file, its comments dropped and its whitespace folded.
func statementOf(t *testing.T, file, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(repoRoot, "db", "queries", file))
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	heads := sqlName.FindAllStringSubmatchIndex(src, -1)
	for i, h := range heads {
		if src[h[2]:h[3]] != name {
			continue
		}
		end := len(src)
		if i+1 < len(heads) {
			end = heads[i+1][0]
		}
		return strings.Join(strings.Fields(sqlComment.ReplaceAllString(src[h[1]:end], "")), " ")
	}
	t.Fatalf("%s has no %s", file, name)
	return ""
}

// TestPhaseB_ThePersonsTapLockIsUnchanged: the tap's person lock (ADR 0006, layer 4) is the statement it was before
// Faz B, word for word; the plan's person lock and leave's are keys of their own namespaces, so neither can be the
// tap's key for any person (TestReplaceDaysDB_ATapDoesNotWaitForThePlan measures the same with two connections).
func TestPhaseB_ThePersonsTapLockIsUnchanged(t *testing.T) {
	const tapKey = ":exec SELECT pg_advisory_xact_lock(hashtextextended((sqlc.arg(tenant_id)::uuid)::text || ':' || (sqlc.arg(employee_id)::uuid)::text, 0));"
	if got := statementOf(t, "transactions.sql", "LockEmployeeForTap"); got != tapKey {
		t.Errorf("the tap's person lock changed:\n got %s\nwant %s", got, tapKey)
	}
	for _, c := range []struct{ file, name, key string }{
		{"shifts.sql", "LockPlanPerson", "hashtextextended('shift-plan:' || e.tenant_id::text || ':' || e.id::text, 0)"},
		{"leave.sql", "LockLeavePerson", "hashtextextended('leave:' || e.tenant_id::text || ':' || e.id::text, 0)"},
	} {
		if got := statementOf(t, c.file, c.name); !strings.Contains(got, c.key) {
			t.Errorf("%s's key is not %s: %s", c.name, c.key, got)
		}
	}
}
