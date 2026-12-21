package db

// leavedecisions_test.go -- M17-26's scan of the user's two leave decisions of 2026-12-21 (docs/plan/m17-ik.md M17-26:
// "Q92 (a) ve Q93 (a) her kartta uygulanmış: plan metninde ve testlerde (b) kolu kalmıyor"). The plan, the ADRs and
// every Go file (tests included) name only the (a) arm; the rejected arm survives only in the question record itself
// (docs/plan/open-questions.md and the plan's open-questions table, whose rows state the question, not a choice).
// ANTI-VACUITY: the (a) arm is pinned by the tests the cards wrote, by name.

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// rejectedLeaveArm is the (b) arm of either decision named as a choice: the question's number followed by "(b)", by a
// bare "b" (a test name's suffix -- after an underscore or straight after "Test", neither a word boundary), by a colon
// and "(b)", or by a Turkish genitive and "(b)"; in any case. The CONTROLS below spell each shape.
var rejectedLeaveArm = regexp.MustCompile(`(?i)(?:\b|_|test)Q9[23](?:\s*:?\s*\(b\)|b\b|'(?:n[iı]n|ün|un|in|ın)\s*\(b\))`)

// leaveDecisionTests are the (a) arm's tests, each the card that wrote it.
var leaveDecisionTests = map[string]string{
	"TestPunchedDays_Q92a":       "M17-21: a punched day enters no counter",
	"TestRestDayInSickness_Q93a": "M17-21: every marked sick day counts",
	"TestMarkDB_Q92a":            "M17-22: the write's counter against Postgres",
	"TestMarkDB_Q93a":            "M17-22: an unplanned Sunday's sick mark counts",
}

// leaveDecisionSources is the scanned text (repo-relative path -> text): docs/plan and docs/adr markdown but the
// question record, and every Go file under cmd, internal and test.
func leaveDecisionSources(t *testing.T) map[string]string {
	t.Helper()
	root := filepath.Join("..", "..")
	out := map[string]string{}
	add := func(dir string, keep func(rel string) bool) {
		start := filepath.Join(root, dir)
		if err := filepath.WalkDir(start, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				// A nested checkout (a worktree under .claude, say) is another tree's text, not this one's.
				if _, e := os.Lstat(filepath.Join(path, ".git")); e == nil && path != start {
					return filepath.SkipDir
				}
				return nil
			}
			rel, _ := filepath.Rel(root, path)
			rel = filepath.ToSlash(rel)
			if !keep(rel) {
				return nil
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			out[rel] = string(b)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	markdown := func(rel string) bool {
		return strings.HasSuffix(rel, ".md") && rel != "docs/plan/open-questions.md"
	}
	add("docs/plan", markdown)
	add("docs/adr", markdown)
	for _, dir := range []string{"cmd", "internal", "test"} {
		add(dir, func(rel string) bool { return strings.HasSuffix(rel, ".go") })
	}
	return out
}

// rejectedArmFindings is every line naming the rejected arm, as "path:line".
func rejectedArmFindings(files map[string]string) []string {
	var out []string
	for rel, src := range files {
		for i, line := range strings.Split(src, "\n") {
			if rejectedLeaveArm.MatchString(line) {
				out = append(out, rel+":"+strconv.Itoa(i+1)+": "+strings.TrimSpace(line))
			}
		}
	}
	slices.Sort(out)
	return out
}

func TestLeaveDecisions_OnlyTheAArmRemains(t *testing.T) {
	files := leaveDecisionSources(t)
	for _, must := range []string{"docs/plan/m17-ik.md", "docs/adr/0052-ik-modulu.md", "internal/domain/leaverules/tiers_test.go"} {
		if _, ok := files[must]; !ok {
			t.Fatalf("ANTI-VACUITY: the scan does not read %s", must)
		}
	}
	for _, f := range rejectedArmFindings(files) {
		t.Errorf("%s: the user chose (a) for both on 2026-12-21 -- the (b) arm stays only in the question record", f)
	}
	var tests strings.Builder
	for rel, src := range files {
		if strings.HasSuffix(rel, "_test.go") {
			tests.WriteString(src)
		}
	}
	for name, why := range leaveDecisionTests {
		if !regexp.MustCompile(`\bfunc ` + regexp.QuoteMeta(name) + `\(`).MatchString(tests.String()) {
			t.Errorf("ANTI-VACUITY: %s (%s) is gone: the (a) arm is no longer pinned there", name, why)
		}
	}

	// CONTROLS, built from pieces so this file is neither its own finding nor a citation of a test that does not exist
	// (TestEveryNamedTestExists reads every "Test..." word).
	arm := func(q, rest string) string { return "Q9" + q + rest }
	for _, c := range []struct {
		line string
		bad  bool
	}{
		{"- " + arm("2", " (b)") + " seçildi: izin kredisi de sayılır.", true},
		{"func " + "Test" + "Sick_" + arm("3", "b") + "(t *testing.T) {}", true},
		{"func " + "Test" + arm("2", "b") + "(t *testing.T) {}", true},
		{"- " + arm("3", ": (b)") + " uygulanır.", true},
		{"- " + strings.ToLower(arm("2", " (B)")) + " chosen.", true},
		{"> " + arm("3", "'ün (b)") + " kolu uygulanır.", true},
		{"- " + arm("2", " (a)") + " ve " + arm("3", " (a)") + " uygulandı; (b) kolu kalmıyor.", false},
		{"| 33 | " + arm("2", "") + " | ... (b) ikisi de sayılır | cevaplandı: (a) |", false},
		{"func " + "Test" + "PunchedDays_" + arm("2", "a") + "(t *testing.T) {}", false},
	} {
		if got := len(rejectedArmFindings(map[string]string{"control.md": c.line})) > 0; got != c.bad {
			t.Errorf("CONTROL %q: caught %v, want %v", c.line, got, c.bad)
		}
	}
}
