package scripttest

// ciandroidgate_test.go -- scripts/ci-android-gate.sh, ci.yml's change gate for the Android JVM tests (CI
// efficiency P2, 2026-12-21). Each case builds a throwaway git repository holding the REAL two Gradle files
// (so the pin lists are read as the script reads them in CI), an "origin/integ" ref at the base commit and a
// feature branch with the case's changes, then reads the script's verdict.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// gateRepo is a repository at its base commit: the two Gradle files, the script and a few ordinary files.
func gateRepo(t *testing.T) string {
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
