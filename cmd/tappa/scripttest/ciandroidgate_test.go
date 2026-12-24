package scripttest

// ciandroidgate_test.go -- scripts/ci-android-gate.sh, ci.yml's change gate for the Android JVM tests (CI
// efficiency P2, 2026-12-21). Each case builds a throwaway git repository holding the REAL two Gradle files
// (so the pin lists are read as the script reads them in CI), an "origin/integ" ref at the base commit and a
// feature branch with the case's changes, then reads the script's verdict.

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// gateRepo is a repository at its base commit: the two Gradle files, the script, a few ordinary files and the
// seed files a case renames.
func gateRepo(t *testing.T, seed ...string) string {
	t.Helper()
	dir := t.TempDir()
	for _, rel := range []string{
		"mobile/android/app/build.gradle.kts",
		"android/app/build.gradle.kts",
		"scripts/ci-android-gate.sh",
	} {
		b, err := os.ReadFile(filepath.Join(repoRoot, rel))
		if err != nil {
			t.Fatal(err)
		}
		gateWrite(t, dir, rel, string(b))
	}
	gateWrite(t, dir, "docs/plan/x.md", "base\n")
	gateWrite(t, dir, "internal/domain/leave/leave.go", "package leave\n")
	for _, rel := range seed {
		gateWrite(t, dir, rel, "seeded at the base commit\nso that git reads a move of it as a rename\n")
	}
	gateGit(t, dir, "init", "-q", "-b", "integ")
	gateGit(t, dir, "add", "-A")
	gateGit(t, dir, "commit", "-q", "-m", "base")
	gateGit(t, dir, "update-ref", "refs/remotes/origin/integ", "HEAD")
	gateGit(t, dir, "checkout", "-q", "-b", "feature")
	return dir
}

func gateWrite(t *testing.T, dir, rel, body string) {
	t.Helper()
	p := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func gateGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.invalid",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.invalid", "GIT_CONFIG_GLOBAL=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// gateRun runs the script in dir and returns its run= value and its whole output.
func gateRun(t *testing.T, dir string, env map[string]string) (string, string) {
	t.Helper()
	cmd := exec.Command("bash", "scripts/ci-android-gate.sh")
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "GATE_INTEGRATION=integ", "GATE_REF=feature", "GATE_EVENT=push"}
	for k, v := range env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("the gate exited with %v:\n%s", err, out)
	}
	for _, l := range strings.Split(string(out), "\n") {
		if v, ok := strings.CutPrefix(l, "run="); ok {
			return v, string(out)
		}
	}
	t.Fatalf("the gate printed no run= line:\n%s", out)
	return "", ""
}

// TestCIAndroidGate_RunsWhenWhatTheTestsReadChanged: the branch's whole change since its merge base decides.
// An Android or iOS source, a fixture, the workflow, the script, or a server file a Gradle file pins (one from
// each list) runs the tests; a docs or an unpinned Go change skips them. CONTROL: the same docs change on the
// integration branch and on main runs them.
func TestCIAndroidGate_RunsWhenWhatTheTestsReadChanged(t *testing.T) {
	for _, c := range []struct {
		name    string
		changes []string
		env     map[string]string
		want    string
	}{
		{"a docs change", []string{"docs/plan/x.md"}, nil, "false"},
		{"an unpinned Go file", []string{"internal/domain/leave/leave.go"}, nil, "false"},
		{"the staff app's source", []string{"mobile/android/app/src/main/kotlin/X.kt"}, nil, "true"},
		{"the relay's source", []string{"android/app/src/main/kotlin/X.kt"}, nil, "true"},
		{"the iOS copy the staff app reads", []string{"mobile/ios/Taptime/TapCopy.swift"}, nil, "true"},
		// git quotes a non-ASCII path by default ("mobile/ios/Taptime/Caf\303\251Copy.swift", the quote first),
		// which no prefix matches; the script lists it as itself.
		{"an iOS file whose name is not ASCII", []string{"mobile/ios/Taptime/Caf\u00e9Copy.swift"}, nil, "true"},
		{"the vectors", []string{"test/fixtures/appdevice_vectors.json"}, nil, "true"},
		{"a server file the staff app pins", []string{"internal/handler/tap.go"}, nil, "true"},
		{"a template the staff app pins", []string{"web/templates/pages/result.templ"}, nil, "true"},
		{"a server file the relay pins", []string{"internal/handler/plaqueencode.go"}, nil, "true"},
		{"the workflow", []string{".github/workflows/ci.yml"}, nil, "true"},
		{"the gate itself", []string{"scripts/ci-android-gate.sh"}, nil, "true"},
		{"CONTROL: a docs change on the integration branch", []string{"docs/plan/x.md"}, map[string]string{"GATE_REF": "integ"}, "true"},
		{"CONTROL: a docs change on main", []string{"docs/plan/x.md"}, map[string]string{"GATE_REF": "main"}, "true"},
		{"an event the gate does not know", []string{"docs/plan/x.md"}, map[string]string{"GATE_EVENT": "workflow_dispatch"}, "true"},
		{"a pull request without a base", []string{"docs/plan/x.md"}, map[string]string{"GATE_EVENT": "pull_request"}, "true"},
	} {
		dir := gateRepo(t)
		for _, f := range c.changes {
			body := "changed by " + c.name + "\n"
			if f == "scripts/ci-android-gate.sh" {
				// The script must still run: the change is a comment line at its end.
				b, err := os.ReadFile(filepath.Join(dir, f))
				if err != nil {
					t.Fatal(err)
				}
				body = string(b) + "# " + body
			}
			gateWrite(t, dir, f, body)
		}
		gateGit(t, dir, "add", "-A")
		gateGit(t, dir, "commit", "-q", "--allow-empty", "-m", c.name)
		if got, out := gateRun(t, dir, c.env); got != c.want {
			t.Errorf("%s: run=%s, want %s\n%s", c.name, got, c.want, out)
		}
	}
}

// TestCIAndroidGate_TheBranchNotThePushDecides: a mobile change pushed first and a docs change pushed after it
// (the first push's run cancelled by the second, ci.yml's concurrency) still runs the tests -- the gate reads the
// branch since its merge base, not the push's `before`. A pull request compares with its base sha the same way.
func TestCIAndroidGate_TheBranchNotThePushDecides(t *testing.T) {
	dir := gateRepo(t)
	gateWrite(t, dir, "mobile/android/app/src/main/kotlin/X.kt", "first push\n")
	gateGit(t, dir, "add", "-A")
	gateGit(t, dir, "commit", "-q", "-m", "mobile")
	gateWrite(t, dir, "docs/plan/x.md", "second push\n")
	gateGit(t, dir, "add", "-A")
	gateGit(t, dir, "commit", "-q", "-m", "docs")
	if got, out := gateRun(t, dir, nil); got != "true" {
		t.Errorf("a docs push over an untested mobile push: run=%s, want true\n%s", got, out)
	}
	base := gateGit(t, dir, "rev-parse", "refs/remotes/origin/integ")
	if got, out := gateRun(t, dir, map[string]string{"GATE_EVENT": "pull_request", "GATE_PR_BASE": base}); got != "true" {
		t.Errorf("the same branch as a pull request: run=%s, want true\n%s", got, out)
	}
}

// TestCIAndroidGate_FailsOpen: no integration or main ref to take a merge base from (a fork, a renamed branch),
// a rebased branch whose base was rewritten, and Gradle files whose pin lists no longer read -- each is run=true.
func TestCIAndroidGate_FailsOpen(t *testing.T) {
	t.Run("no ref to take a merge base from", func(t *testing.T) {
		dir := gateRepo(t)
		gateWrite(t, dir, "docs/plan/x.md", "docs\n")
		gateGit(t, dir, "commit", "-q", "-am", "docs")
		gateGit(t, dir, "update-ref", "-d", "refs/remotes/origin/integ")
		if got, out := gateRun(t, dir, nil); got != "true" {
			t.Errorf("run=%s, want true\n%s", got, out)
		}
	})
	t.Run("an unrelated history", func(t *testing.T) {
		dir := gateRepo(t)
		gateGit(t, dir, "checkout", "-q", "--orphan", "rewritten")
		gateWrite(t, dir, "docs/plan/x.md", "docs\n")
		gateGit(t, dir, "add", "-A")
		gateGit(t, dir, "commit", "-q", "-m", "rewritten")
		if got, out := gateRun(t, dir, nil); got != "true" {
			t.Errorf("run=%s, want true\n%s", got, out)
		}
	})
	t.Run("pin lists that read short", func(t *testing.T) {
		dir := gateRepo(t)
		gateWrite(t, dir, "mobile/android/app/build.gradle.kts", "// moved\n")
		gateGit(t, dir, "add", "-A")
		gateGit(t, dir, "commit", "-q", "-m", "moved")
		gateGit(t, dir, "update-ref", "refs/remotes/origin/integ", "HEAD")
		gateWrite(t, dir, "docs/plan/x.md", "docs\n")
		gateGit(t, dir, "commit", "-q", "-am", "docs")
		if got, out := gateRun(t, dir, nil); got != "true" || !strings.Contains(out, "read short") {
			t.Errorf("run=%s, want true for the short list\n%s", got, out)
		}
	})
}

// TestCIAndroidGate_ARenameCountsBothItsPaths: a pinned server file renamed out of the pin list and a staff app
// file moved out of mobile/ run the tests. With git's rename detection a rename lists only its NEW path (an
// unpinned file outside every tree the tests read), so both read as nothing changed; the script lists both sides.
// CONTROL: git itself reads each case as a rename, so the case is the shape that slipped through.
func TestCIAndroidGate_ARenameCountsBothItsPaths(t *testing.T) {
	for _, c := range []struct{ name, from, to string }{
		{"a pinned server file renamed out of the pin list", "internal/handler/tap.go", "internal/handler/tapold.go"},
		{"a staff app file moved out of mobile/", "mobile/android/app/src/main/kotlin/Y.kt", "attic/Y.kt"},
	} {
		dir := gateRepo(t, c.from)
		// git mv does not create the destination's directory.
		if err := os.MkdirAll(filepath.Join(dir, filepath.Dir(c.to)), 0o755); err != nil {
			t.Fatal(err)
		}
		gateGit(t, dir, "mv", c.from, c.to)
		gateGit(t, dir, "commit", "-q", "-m", c.name)
		if st := gateGit(t, dir, "diff", "-M", "--name-status", "refs/remotes/origin/integ", "HEAD"); !strings.HasPrefix(st, "R") {
			t.Fatalf("%s: CONTROL: git does not read the move as a rename:\n%s", c.name, st)
		}
		if got, out := gateRun(t, dir, nil); got != "true" {
			t.Errorf("%s: run=%s, want true\n%s", c.name, got, out)
		}
	}
}

var (
	gateAppPinRE   = regexp.MustCompile(`"(taptime\.[^"\s]+)"\s+to\s+"([^"]+)"`)
	gateRelayPinRE = regexp.MustCompile(`rootProject\.file\(\s*"\.\./([^"]+)"\s*\)`)
)

// gatePins reads both Gradle files' pin lists on its own (not with the script's pattern), each checked against
// a plain count of the lines that carry a pin, and returns them as repository paths.
func gatePins(t *testing.T) []string {
	t.Helper()
	read := func(rel string) string {
		b, err := os.ReadFile(filepath.Join(repoRoot, rel))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	var pins []string
	app := read("mobile/android/app/build.gradle.kts")
	lines := 0
	for _, l := range strings.Split(app, "\n") {
		if strings.Contains(l, `"taptime.`) && strings.Contains(l, `" to "`) {
			lines++
		}
	}
	ms := gateAppPinRE.FindAllStringSubmatch(app, -1)
	if len(ms) == 0 || len(ms) != lines {
		t.Fatalf("the staff app's pins: %d parsed, %d lines carry one", len(ms), lines)
	}
	for _, m := range ms {
		path := m[2]
		if strings.HasPrefix(m[1], "taptime.ios.") {
			// The iOS names are relative to the iOS root, rootProject.file("../ios") from mobile/android.
			path = "mobile/ios/" + path
		}
		pins = append(pins, path)
	}
	relay := read("android/app/build.gradle.kts")
	rs := gateRelayPinRE.FindAllStringSubmatch(relay, -1)
	if n := strings.Count(relay, "rootProject.file("); len(rs) == 0 || len(rs) != n {
		t.Fatalf("the relay's pins: %d parsed, %d rootProject.file( calls", len(rs), n)
	}
	for _, m := range rs {
		pins = append(pins, m[1])
	}
	return pins
}

// TestCIAndroidGate_EveryPinRunsTheTests: each file either Gradle file pins, changed alone, runs the tests. The
// lists are parsed here independently of the script, so a pin whose shape the script's pattern misses (a digit,
// an underscore in the property) is a red case here instead of a silent skip in CI.
func TestCIAndroidGate_EveryPinRunsTheTests(t *testing.T) {
	for _, pin := range gatePins(t) {
		dir := gateRepo(t)
		gateWrite(t, dir, pin, "changed alone\n")
		gateGit(t, dir, "add", "-A")
		gateGit(t, dir, "commit", "-q", "-m", pin)
		if got, out := gateRun(t, dir, nil); got != "true" {
			t.Errorf("%s changed: run=%s, want true\n%s", pin, got, out)
		}
	}
}

// racingPipelineRE matches a pipeline stage (a lone `|`, not `||`) that can exit before it has read its input:
// grep with q, m or l in any of its flag clusters -- split flags such as `grep -E -q` included, and the long
// forms -- or head. Under pipefail the writer of such a pipeline can die of SIGPIPE, and the pipeline then reads
// as false although the reader matched.
var racingPipelineRE = regexp.MustCompile(`(^|[^|])\|\s*(grep\b[^|]*\s(-[A-Za-z]*[qml][A-Za-z0-9]*|--(quiet|silent|max-count|files-with-matches)\S*)(\s|;|$)|head\b)`)

// TestScripts_NoDecisionReadsARacingPipeline: the code (not the comments) of the pipefail scripts whose decisions
// were found to race has no pipeline into a reader that exits early. Each was one, 2026-12-24:
// ci-android-gate.sh's pin match (bash writes the printf builtin's output a line per write(2), grep -q exits at
// its match, the printf still writing gets SIGPIPE, pipefail made the `if` false -- a pinned template read as
// run=false, CI 51491852252); redline-check.sh's pg_settings / SET NAMES rule (a first grep past ~4 KiB of output
// killed the same way, a real hit read as clean -- a false green in make audit); seed.sh's "is the db up" (fails
// closed, the same shape for consistency). The race cannot be forced from here, so the shape is what is pinned.
// CONTROL: each script's old line, the split-flag form and the long form are found; `||`, a reader that reads
// everything, and the here-strings that replaced them are not.
func TestScripts_NoDecisionReadsARacingPipeline(t *testing.T) {
	for _, l := range []string{
		`  if printf '%s\n' "$pins" | grep -qxF -- "$f"; then`,
		`    grep -E $'^(top|body\t[a-z]+)\t' <<<"$scan" | grep -qE '(^|[^a-z0-9_$])(pg_settings|set (local |session )?names)([^a-z0-9_$]|$)'; then`,
		`if ! "${COMPOSE[@]}" ps --status running --services 2>/dev/null | grep -qx db; then`,
		`x | grep -E -q 'a'`, `x | grep -m1 a`, `x | grep --quiet a`, `x|grep -l a f`, `x | head -1`,
	} {
		if !racingPipelineRE.MatchString(l) {
			t.Errorf("CONTROL: the pattern does not find a racing pipeline:\n%s", l)
		}
	}
	for _, l := range []string{
		`    if [[ -n $waived ]] && { grep -qxF "$qual" <<<"$waived" || grep -qxF "$t" <<<"$waived"; }; then`,
		`app_n=$(printf '%s\n' "$app_pins" | grep -c .)`,
		`  grep -qxF -- "$f" <<<"$pins"`,
		`  android/* | mobile/* | test/fixtures/* | .github/workflows/ci.yml | scripts/ci-android-gate.sh)`,
		`    grep -qE '(^|[^a-z0-9_$])(pg_settings|set (local |session )?names)([^a-z0-9_$]|$)' <<<"$(grep -E $'^(top|body\t[a-z]+)\t' <<<"$scan")"; then`,
	} {
		if racingPipelineRE.MatchString(l) {
			t.Errorf("CONTROL: the pattern finds a line that does not race:\n%s", l)
		}
	}
	for _, c := range []struct {
		rel     string
		minCode int
	}{
		{"scripts/ci-android-gate.sh", 30},
		{"scripts/redline-check.sh", 1000},
		{"scripts/seed.sh", 10},
	} {
		b, err := os.ReadFile(filepath.Join(repoRoot, c.rel))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), "pipefail") {
			t.Errorf("%s no longer sets pipefail; the race this pins is pipefail's, so re-read this test", c.rel)
		}
		code := 0
		for i, l := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(strings.TrimSpace(l), "#") {
				continue
			}
			code++
			if racingPipelineRE.MatchString(l) {
				t.Errorf("%s:%d pipes into a reader that exits early, which under pipefail can read as false "+
					"although it matched:\n%s", c.rel, i+1, l)
			}
		}
		if code < c.minCode {
			t.Errorf("%s: only %d code lines read (want at least %d); the scan has gone blind", c.rel, code, c.minCode)
		}
	}
}

// TestCIAndroidGate_AMatchThatErrsRuns: a grep that cannot answer the pin match (status 2) is doubt, and the
// gate fails open on doubt -- run=true, not the "no match" that would skip the tests. CONTROL: the same change
// with the real grep runs because the file is pinned.
func TestCIAndroidGate_AMatchThatErrsRuns(t *testing.T) {
	realGrep, err := exec.LookPath("grep")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	// Only the pin match's flags fail; every other grep in the script is the real one.
	wrapper := "#!/bin/sh\nif [ \"$1\" = \"-qxF\" ]; then exit 2; fi\nexec " + realGrep + " \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "grep"), []byte(wrapper), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, path, reason string
	}{
		{"CONTROL: the real grep", os.Getenv("PATH"), "read by a JVM test"},
		{"a grep that errs", bin + string(os.PathListSeparator) + os.Getenv("PATH"), "could not match"},
	} {
		dir := gateRepo(t)
		gateWrite(t, dir, "web/templates/pages/result.templ", "changed\n")
		gateGit(t, dir, "add", "-A")
		gateGit(t, dir, "commit", "-q", "-m", c.name)
		if got, out := gateRun(t, dir, map[string]string{"PATH": c.path}); got != "true" || !strings.Contains(out, c.reason) {
			t.Errorf("%s: run=%s, want true with %q\n%s", c.name, got, c.reason, out)
		}
	}
}
