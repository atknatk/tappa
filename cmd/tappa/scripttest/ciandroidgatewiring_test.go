package scripttest

// ciandroidgatewiring_test.go -- ci.yml's side of the Android change gate (CI efficiency P2, 2026-12-21). The
// script's verdict is tested in ciandroidgate_test.go; this pins what makes the verdict matter: the one gate step
// right after the full-history checkout, the inputs it is handed and every later step of the job behind it -- and,
// beside it, the Go cache's save step, in the check job alone (P4: gates restores only): every branch's push run
// saves (a feature branch cannot read the integration branch's cache, so a branch that did not save would never
// be warm), except a cancelled run and an exact hit.

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// ciIntegrationBranch is the integration branch: the gate never skips on it.
const ciIntegrationBranch = "claude/ecstatic-goodall-u9wq6y"

var (
	ciJobHeadRE  = regexp.MustCompile(`^  [A-Za-z0-9_-]+:\s*$`)
	ciStepHeadRE = regexp.MustCompile(`^      - `)
)

// ciJobSteps returns the steps of job name in ci.yml, each as its lines; nil when the job is not found.
func ciJobSteps(ciYML, name string) [][]string {
	lines := strings.Split(ciYML, "\n")
	start := -1
	for i, l := range lines {
		if l == "  "+name+":" {
			start = i + 1
			break
		}
	}
	if start < 0 {
		return nil
	}
	var steps [][]string
	inSteps := false
	for _, l := range lines[start:] {
		if ciJobHeadRE.MatchString(l) || (l != "" && l[0] != ' ' && l[0] != '#') {
			break
		}
		if l == "    steps:" {
			inSteps = true
			continue
		}
		if !inSteps {
			continue
		}
		if ciStepHeadRE.MatchString(l) {
			steps = append(steps, nil)
		}
		if len(steps) > 0 {
			steps[len(steps)-1] = append(steps[len(steps)-1], l)
		}
	}
	return steps
}

// ciStepValues returns the trimmed values of a step's `key:` lines at the given indent.
func ciStepValues(step []string, indent int, key string) []string {
	prefix := strings.Repeat(" ", indent) + key + ":"
	var vs []string
	for i, l := range step {
		if i == 0 {
			// The step's first line carries "- " in place of two of the indent's spaces.
			l = strings.Replace(l, "- ", "  ", 1)
		}
		if v, ok := strings.CutPrefix(l, prefix); ok {
			vs = append(vs, strings.TrimSpace(v))
		}
	}
	return vs
}

// androidGateWiringFaults names every way ci.yml's wiring of the gate differs from the one pinned here.
func androidGateWiringFaults(ciYML string) []string {
	var faults []string
	steps := ciJobSteps(ciYML, "android")
	if len(steps) < 3 {
		return []string{"the android job's steps are not found in their expected shape"}
	}
	checkout := strings.Join(steps[0], "\n")
	if ciStepValues(steps[0], 8, "uses") == nil || !strings.HasPrefix(ciStepValues(steps[0], 8, "uses")[0], "actions/checkout@") ||
		!strings.Contains(checkout, "\n          fetch-depth: 0") {
		faults = append(faults, "the android job's first step is not a full-history checkout (fetch-depth: 0)")
	}
	gates := 0
	for i, st := range steps {
		if strings.Contains(strings.Join(st, "\n"), "ci-android-gate.sh") {
			gates++
			if i != 1 {
				faults = append(faults, "the gate is not the step right after the checkout")
			}
		}
	}
	if gates != 1 {
		faults = append(faults, "the android job runs the gate in "+strconv.Itoa(gates)+" steps, want one")
	}
	gate := steps[1]
	want := map[string][]string{
		"id":  {"gate"},
		"run": {"bash scripts/ci-android-gate.sh"},
		"if":  nil,
	}
	for k, v := range want {
		if got := ciStepValues(gate, 8, k); strings.Join(got, "|") != strings.Join(v, "|") {
			faults = append(faults, "the gate step's "+k+": is "+strings.Join(got, "|")+", want "+strings.Join(v, "|"))
		}
	}
	for k, v := range map[string]string{
		"GATE_INTEGRATION": ciIntegrationBranch,
		"GATE_REF":         "${{ github.ref_name }}",
		"GATE_EVENT":       "${{ github.event_name }}",
		"GATE_PR_BASE":     "${{ github.event.pull_request.base.sha }}",
	} {
		if got := ciStepValues(gate, 10, k); len(got) != 1 || got[0] != v {
			faults = append(faults, "the gate's "+k+" is "+strings.Join(got, "|")+", want "+v)
		}
	}
	for _, st := range steps[2:] {
		ifs := ciStepValues(st, 8, "if")
		// An `||` would let the step run with the gate's run=false, and so would the condition negated (`!(`,
		// `!steps.gate`; spaces are dropped before looking).
		bare := strings.ReplaceAll(strings.Join(ifs, ""), " ", "")
		if len(ifs) != 1 || !strings.Contains(ifs[0], "steps.gate.outputs.run == 'true'") || strings.Contains(ifs[0], "||") ||
			strings.Contains(bare, "!(") || strings.Contains(bare, "!steps.gate") {
			faults = append(faults, "step "+strings.TrimSpace(st[0])+" is not behind the gate (its if: is "+strings.Join(ifs, "|")+")")
		}
	}

	var save []string
	for _, st := range ciJobSteps(ciYML, "check") {
		if us := ciStepValues(st, 8, "uses"); len(us) == 1 && strings.HasPrefix(us[0], "actions/cache/save@") {
			if save != nil {
				faults = append(faults, "the check job saves the Go cache in more than one step")
			}
			save = st
		}
	}
	// Only `check` saves (CI efficiency P4): `gates` restores the same key, and two jobs saving it would race for
	// one entry (the second only warns) or, under another key, hold two ~1.2 GB entries per tree in the 10 GB quota.
	for _, job := range []string{"gates", "android"} {
		for _, st := range ciJobSteps(ciYML, job) {
			if us := ciStepValues(st, 8, "uses"); len(us) == 1 && strings.HasPrefix(us[0], "actions/cache/save@") {
				faults = append(faults, "the "+job+" job saves the Go cache: only the check job saves")
			}
		}
	}
	const saveIf = "${{ !cancelled() && steps.gocache-restore.outputs.cache-hit != 'true' && github.event_name == 'push' }}"
	if ifs := ciStepValues(save, 8, "if"); len(ifs) != 1 || ifs[0] != saveIf {
		faults = append(faults, "the Go cache's save step's if: is "+strings.Join(ifs, "|")+", want "+saveIf+
			" (every branch's push run, red ones included; not a cancelled run, not an exact hit)")
	}
	return faults
}

// TestCIAndroidGate_TheWorkflowWiresItIn: ci.yml as it stands has no fault, and each way the wiring can drift --
// a step before the gate, an input taken from the wrong field or a wrong branch, a later step out from behind the
// gate, round it with `||` or behind it negated, a save step that skips some branches, red or pull request runs, or saves on a
// cancelled run or an exact hit -- is named. The MUTATIONS are ci.yml's own
// text with one change each, so a fault the reader cannot see fails the mutation, not only the real file.
func TestCIAndroidGate_TheWorkflowWiresItIn(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(repoRoot, ".github/workflows/ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	ci := string(b)
	if f := androidGateWiringFaults(ci); len(f) != 0 {
		t.Fatalf("ci.yml's gate wiring:\n%s", strings.Join(f, "\n"))
	}
	for _, m := range []struct{ name, old, new string }{
		{"a step before the gate", "          fetch-depth: 0\n", "          fetch-depth: 0\n\n      - name: Early\n        run: echo early\n"},
		{"a shallow checkout", "          fetch-depth: 0\n", "          fetch-depth: 1\n"},
		{"GATE_REF from the pull request's head", "GATE_REF: ${{ github.ref_name }}", "GATE_REF: ${{ github.head_ref }}"},
		{"GATE_EVENT a literal", "GATE_EVENT: ${{ github.event_name }}", "GATE_EVENT: push"},
		{"GATE_INTEGRATION another branch", "GATE_INTEGRATION: " + ciIntegrationBranch, "GATE_INTEGRATION: main"},
		{"a later step out from behind the gate", "        if: ${{ !cancelled() && steps.gate.outputs.run == 'true' }}\n        working-directory: android\n", "        if: ${{ !cancelled() }}\n        working-directory: android\n"},
		{"a later step's gate negated", "        if: ${{ steps.gate.outputs.run == 'true' }}\n        working-directory: mobile/android\n", "        if: ${{ !(steps.gate.outputs.run == 'true') }}\n        working-directory: mobile/android\n"},
		{"a later step's gate negated beside another term", "        if: ${{ !cancelled() && steps.gate.outputs.run == 'true' }}\n        working-directory: android\n", "        if: ${{ !cancelled() && ! (steps.gate.outputs.run == 'true') }}\n        working-directory: android\n"},
		{"a later step round the gate", "        if: ${{ steps.gate.outputs.run == 'true' }}\n        working-directory: mobile/android\n", "        if: ${{ steps.gate.outputs.run == 'true' || always() }}\n        working-directory: mobile/android\n"},
		{"the gate behind a condition", "        id: gate\n", "        id: gate\n        if: ${{ github.event_name == 'push' }}\n"},
		{"a save limited to some branches", "github.event_name == 'push' }}", "github.event_name == 'push' && github.ref_name == 'main' }}"},
		{"a save only on green runs", "if: ${{ !cancelled() && steps.gocache-restore", "if: ${{ success() && steps.gocache-restore"},
		{"a save on a cancelled run", "if: ${{ !cancelled() && steps.gocache-restore", "if: ${{ always() && steps.gocache-restore"},
		{"a save over an exact hit", "!cancelled() && steps.gocache-restore.outputs.cache-hit != 'true' && ", "!cancelled() && "},
		{"a save from pull request runs", " && github.event_name == 'push' }}", " }}"},
		{"a save in the gates job", "      - name: The sandbox build (make check-sandbox)\n", "      - name: Save\n        uses: actions/cache/save@0057852bfaa89a56745cba8c7296529d2fc39830 # v4.3.0\n\n      - name: The sandbox build (make check-sandbox)\n"},
	} {
		if strings.Count(ci, m.old) != 1 {
			t.Errorf("MUTATION %s: its text is in ci.yml %d times, want once", m.name, strings.Count(ci, m.old))
			continue
		}
		if f := androidGateWiringFaults(strings.Replace(ci, m.old, m.new, 1)); len(f) == 0 {
			t.Errorf("MUTATION %s: no fault named", m.name)
		}
	}
}
