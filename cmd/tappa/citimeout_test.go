package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// What ci.yml's two Go jobs spend around go's own limits (each job's own comment states its sum). Since CI
// efficiency P4 (2026-12-22) `check` runs `make check` alone and `gates` runs `make check-sandbox`,
// `make restore-check` and `make audit`, side by side.
const (
	// check: everything in the job but the slowest package's own run (setup, fmt/gen/lint, the queue
	// on the runner's 4 CPUs before that package's binary starts, the cache save).
	ciAroundTheSlowestPackage = 8*time.Minute + 15*time.Second
	// gates: the steps before the sandbox step (1:01-1:15 measured on the single job, runs 50925793356 ..
	// 50959822697, rounded up for a colder cache), the sandbox step's ordinary run (2:23-3:44 there, behind
	// `make check`'s warm cache; the old job's ~8:00 is kept), and restore-check + audit after it
	// (0:10-0:15 + 1:23-2:06).
	ciGatesBeforeSandbox  = 2 * time.Minute
	ciSandboxStepOrdinary = 8 * time.Minute
	ciGatesAfterSandbox   = 3 * time.Minute
)

// The jobs that run Go and carry one job-level limit each; every other job carries none.
var ciGoJobs = []string{"check", "gates"}

var (
	makeTestTimeoutRE    = regexp.MustCompile(`(?m)^test: require-db-env\n\tgo test -race -count=1 -timeout=(\d+)m \./\.\.\.$`)
	makeCoverTimeoutRE   = regexp.MustCompile(`(?m)^cover: require-db-env\n\tgo test -race -coverprofile=coverage\.out -timeout=(\d+)m \./\.\.\.$`)
	makeSandboxTimeoutRE = regexp.MustCompile(`(?m)^check-sandbox: require-db-env\n(?:\t.*\n)*?\tgo test -race -count=1 -timeout=(\d+)m -tags sandbox `)
	// A JOB's limit sits at four spaces; a step's own (eight, `make restore-check`'s, T215) bounds that
	// step and is not the job's.
	ciJobTimeoutRE     = regexp.MustCompile(`(?m)^    timeout-minutes: (\d+)\s*$`)
	ciStepTimeoutRE    = regexp.MustCompile(`(?m)^        timeout-minutes: (\d+)\s*$`)
	ciJobNameRE        = regexp.MustCompile(`^  ([A-Za-z0-9_-]+):\s*$`)
	yamlCommentBreakRE = regexp.MustCompile(`\n\s*# `)
)

// ciJobBlocks splits ci.yml's `jobs:` into each job's text, its head line included, in file order.
func ciJobBlocks(ciYML string) (names []string, blocks map[string]string) {
	blocks = map[string]string{}
	lines := strings.Split(ciYML, "\n")
	in, cur := false, ""
	var buf []string
	flush := func() {
		if cur != "" {
			blocks[cur] = strings.Join(buf, "\n")
		}
	}
	for _, l := range lines {
		if l == "jobs:" {
			in = true
			continue
		}
		if !in {
			continue
		}
		if l != "" && l[0] != ' ' && l[0] != '#' {
			break
		}
		if m := ciJobNameRE.FindStringSubmatch(l); m != nil {
			flush()
			cur, buf = m[1], nil
			names = append(names, cur)
		}
		if cur != "" {
			buf = append(buf, l)
		}
	}
	flush()
	return names, blocks
}

// ciTimeouts are the values, in minutes.
type ciTimeouts struct{ test, cover, sandbox, check, gates, restore int }

// parseCITimeouts reads the values and names any it cannot find.
func parseCITimeouts(makefile, ciYML string) (v ciTimeouts, bad []string) {
	minutes := func(re *regexp.Regexp, text, what string) int {
		m := re.FindStringSubmatch(text)
		if m == nil {
			bad = append(bad, what+" is not found in its expected shape")
			return 0
		}
		n, err := strconv.Atoi(m[1])
		if err != nil {
			bad = append(bad, what+": "+err.Error())
		}
		return n
	}
	v.test = minutes(makeTestTimeoutRE, makefile, "`make test`'s -timeout")
	v.cover = minutes(makeCoverTimeoutRE, makefile, "`make cover`'s -timeout")
	v.sandbox = minutes(makeSandboxTimeoutRE, makefile, "`make check-sandbox`'s -timeout")
	names, blocks := ciJobBlocks(ciYML)
	for _, job := range ciGoJobs {
		if !slices.Contains(names, job) {
			bad = append(bad, "ci.yml has no "+job+" job")
		}
	}
	for _, job := range names {
		n := len(ciJobTimeoutRE.FindAllString(blocks[job], -1))
		want := 0
		if slices.Contains(ciGoJobs, job) {
			want = 1
		}
		if n != want {
			bad = append(bad, fmt.Sprintf("the %s job carries %d timeout-minutes lines, want %d", job, n, want))
		}
	}
	v.check = minutes(ciJobTimeoutRE, blocks["check"], "the check job's timeout-minutes")
	v.gates = minutes(ciJobTimeoutRE, blocks["gates"], "the gates job's timeout-minutes")
	v.restore = minutes(ciStepTimeoutRE, blocks["gates"], "the gates job's `make restore-check` step limit")
	return v, bad
}

// stepTimeoutViolations names every timeout-minutes that is not a job's (four spaces) and not a
// step key (eight spaces) of the `make restore-check` step, the one step with its own limit (T215). Without it, counting the
// job's line alone let a limit on any other step pass -- `make check` capped at 5 minutes stayed
// green (in review) -- and a step cut short there never prints go's dump either.
func stepTimeoutViolations(ciYML string) []string {
	lines := strings.Split(ciYML, "\n")
	var bad []string
	for i, l := range lines {
		trimmed := strings.TrimLeft(l, " ")
		indent := len(l) - len(trimmed)
		if !strings.HasPrefix(trimmed, "timeout-minutes:") || indent == 4 {
			continue
		}
		start := i
		for start >= 0 && !strings.HasPrefix(lines[start], "      - ") {
			start--
		}
		end := i + 1
		for end < len(lines) && !strings.HasPrefix(lines[end], "      - ") {
			end++
		}
		if indent != 8 || start < 0 || !slices.Contains(lines[start:end], "        run: make restore-check") {
			bad = append(bad, fmt.Sprintf("ci.yml line %d carries a timeout-minutes at %d spaces outside the `make restore-check` step", i+1, indent))
		}
	}
	return bad
}

// mmss writes d as the comments do: minutes:seconds.
func mmss(d time.Duration) string {
	return fmt.Sprintf("%d:%02d", int(d/time.Minute), int(d%time.Minute/time.Second))
}

// ciSums are the two sentences ci.yml sizes its Go jobs from.
func ciSums(v ciTimeouts) (check, gates string) {
	test, sandbox := time.Duration(v.test)*time.Minute, time.Duration(v.sandbox)*time.Minute
	check = fmt.Sprintf("%s + %s = %s at worst for `make check`, under %d.",
		mmss(ciAroundTheSlowestPackage), mmss(test), mmss(ciAroundTheSlowestPackage+test), v.check)
	gates = fmt.Sprintf("%s + ~%s + %s + ~%s = ~%s at worst for `make check-sandbox`, under %d.",
		mmss(ciGatesBeforeSandbox), mmss(ciSandboxStepOrdinary), mmss(sandbox), mmss(ciGatesAfterSandbox),
		mmss(ciGatesBeforeSandbox+ciSandboxStepOrdinary+sandbox+ciGatesAfterSandbox), v.gates)
	return check, gates
}

// ciTimeoutViolations reads the two files' text. It is a pure function so the shapes it refuses can be
// driven below: the shipped values satisfy every rule, so the shipped files alone cannot show one firing.
func ciTimeoutViolations(makefile, ciYML string) []string {
	v, bad := parseCITimeouts(makefile, ciYML)
	bad = append(bad, stepTimeoutViolations(ciYML)...)
	if len(bad) > 0 {
		return bad
	}

	// Go's goroutine dump naming the stuck test only reaches the log if go's alarm fires before the runner
	// cancels the job, and `make audit` (R7d) only runs if the gates job is not cancelled first. A hang is
	// one step at its limit, the job's other steps at their ordinary time.
	checkLimit, gatesLimit := time.Duration(v.check)*time.Minute, time.Duration(v.gates)*time.Minute
	if worst := time.Duration(v.test)*time.Minute + ciAroundTheSlowestPackage; worst >= checkLimit {
		bad = append(bad, fmt.Sprintf("a hang in `make test` is at %s and the check job is cancelled at %s: go's dump never prints", worst, checkLimit))
	}
	if worst := ciGatesBeforeSandbox + ciSandboxStepOrdinary + time.Duration(v.sandbox)*time.Minute + ciGatesAfterSandbox; worst >= gatesLimit {
		bad = append(bad, fmt.Sprintf("a hang in `make check-sandbox` is at %s and the gates job is cancelled at %s: go's dump never prints", worst, gatesLimit))
	}
	if worst := ciGatesBeforeSandbox + ciSandboxStepOrdinary + time.Duration(v.restore)*time.Minute + ciGatesAfterSandbox; worst >= gatesLimit {
		bad = append(bad, fmt.Sprintf("a hang in `make restore-check` is at %s and the gates job is cancelled at %s: `make audit` never runs", worst, gatesLimit))
	}
	if v.cover != v.test {
		bad = append(bad, fmt.Sprintf("`make cover` has -timeout=%dm and `make test` -timeout=%dm: the same suite with coverage on top", v.cover, v.test))
	}
	// The sums ci.yml sizes the jobs from are written out, so a value does not change without them.
	_, blocks := ciJobBlocks(ciYML)
	checkSum, gatesSum := ciSums(v)
	for _, s := range []struct{ job, sum string }{{"check", checkSum}, {"gates", gatesSum}} {
		if !strings.Contains(yamlCommentBreakRE.ReplaceAllString(blocks[s.job], " "), s.sum) {
			bad = append(bad, "the "+s.job+" job's comment no longer states the sum these values give: "+s.sum)
		}
	}
	return bad
}

// replaceInJob replaces old with new once inside job's block of ciYML; the file is returned as it was when
// the job or the text is not there (the caller's CONTROL catches that).
func replaceInJob(ciYML, job, old, new string) string {
	_, blocks := ciJobBlocks(ciYML)
	b, ok := blocks[job]
	if !ok || !strings.Contains(b, old) {
		return ciYML
	}
	return strings.Replace(ciYML, b, strings.Replace(b, old, new, 1), 1)
}

// TestCITimeouts_TheJobOutlastsEveryGoAlarm binds the Makefile's -timeout values to ci.yml's job limits,
// which used to rest on a comment (T102): `check`'s to `make test`, `gates`' to `make check-sandbox` and
// `make restore-check`'s step limit, and no limit on any other job. The table's edits are derived from the
// parsed values, so it pins the rules and not today's numbers: a change that keeps them, its written sums
// included, stays green.
func TestCITimeouts_TheJobOutlastsEveryGoAlarm(t *testing.T) {
	t.Parallel()
	read := func(rel ...string) string {
		raw, err := os.ReadFile(filepath.Join(append([]string{repoRoot}, rel...)...))
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	makefile, ciYML := read("Makefile"), read(".github", "workflows", "ci.yml")
	if bad := ciTimeoutViolations(makefile, ciYML); len(bad) > 0 {
		t.Fatalf("the shipped files: %v", bad)
	}

	v, bad := parseCITimeouts(makefile, ciYML)
	if len(bad) > 0 {
		t.Fatalf("the shipped files: %v", bad)
	}
	testAt := func(m int) string { return fmt.Sprintf("\tgo test -race -count=1 -timeout=%dm ./...", m) }
	coverAt := func(m int) string { return fmt.Sprintf("-coverprofile=coverage.out -timeout=%dm", m) }
	sandboxAt := func(m int) string { return fmt.Sprintf("-count=1 -timeout=%dm -tags sandbox", m) }
	jobAt := func(m int) string { return fmt.Sprintf("\n    timeout-minutes: %d\n", m) }
	stepAt := func(m int) string { return fmt.Sprintf("\n        timeout-minutes: %d\n", m) }
	checkSum, gatesSum := ciSums(v)
	checkSumTail := checkSum[strings.Index(checkSum, "at worst"):]
	gatesSumTail := gatesSum[strings.Index(gatesSum, "at worst"):]
	for _, tc := range []struct {
		name          string
		job           string // "" edits the whole file (the Makefile always)
		file          *string
		old, new, why string
	}{
		{"make test raised past the check job", "", &makefile, testAt(v.test), testAt(v.check), "`make test` is at"},
		{"make test raised, the sum left behind", "", &makefile, testAt(v.test), testAt(v.test + 1), "check job's comment no longer states the sum"},
		{"make test loses its -timeout", "", &makefile, testAt(v.test), "\tgo test -race -count=1 ./...", "`make test`'s -timeout is not found"},
		{"the check job lowered under the hang", "check", &ciYML, jobAt(v.check), jobAt(v.test + 8), "`make test` is at"},
		{"the check job changed, the sum left behind", "check", &ciYML, jobAt(v.check), jobAt(v.check + 5), "check job's comment no longer states the sum"},
		{"the check job's limit gone", "check", &ciYML, jobAt(v.check), "\n", "the check job carries 0 timeout-minutes lines"},
		{"a second limit in the check job", "check", &ciYML, jobAt(v.check), jobAt(v.check) + "    timeout-minutes: 5\n", "the check job carries 2 timeout-minutes lines"},
		{"the check sum rewritten", "check", &ciYML, checkSumTail, "about 40 minutes", "check job's comment no longer states the sum"},
		{"the gates job lowered under the sandbox hang", "gates", &ciYML, jobAt(v.gates), jobAt(v.sandbox + 12), "`make check-sandbox` is at"},
		{"the gates job changed, the sum left behind", "gates", &ciYML, jobAt(v.gates), jobAt(v.gates + 5), "gates job's comment no longer states the sum"},
		{"the gates job's limit gone", "gates", &ciYML, jobAt(v.gates), "\n", "the gates job carries 0 timeout-minutes lines"},
		{"a second limit in the gates job", "gates", &ciYML, jobAt(v.gates), jobAt(v.gates) + "    timeout-minutes: 5\n", "the gates job carries 2 timeout-minutes lines"},
		{"the gates sum rewritten", "gates", &ciYML, gatesSumTail, "about 30 minutes", "gates job's comment no longer states the sum"},
		{"restore-check's limit raised past the gates job", "gates", &ciYML, stepAt(v.restore), stepAt(v.gates), "`make restore-check` is at"},
		{"restore-check's limit gone", "gates", &ciYML, stepAt(v.restore), "\n", "`make restore-check` step limit is not found"},
		{"a limit on the android job", "android", &ciYML, "  android:\n", "  android:\n    timeout-minutes: 60\n", "the android job carries 1 timeout-minutes lines, want 0"},
		{"the gates job renamed", "gates", &ciYML, "  gates:\n", "  extra:\n", "ci.yml has no gates job"},
		{"a step limit on make check", "check", &ciYML, "        run: make check\n", "        timeout-minutes: 5\n        run: make check\n", "outside the `make restore-check` step"},
		{"the restore step's limit at six spaces", "gates", &ciYML, stepAt(v.restore), fmt.Sprintf("\n      timeout-minutes: %d\n", v.restore), "outside the `make restore-check` step"},
		{"check-sandbox raised past the gates job", "", &makefile, sandboxAt(v.sandbox), sandboxAt(v.gates), "`make check-sandbox` is at"},
		{"check-sandbox loses its -timeout", "", &makefile, sandboxAt(v.sandbox), "-count=1 -tags sandbox", "`make check-sandbox`'s -timeout is not found"},
		{"cover back on go's default", "", &makefile, coverAt(v.cover), "-coverprofile=coverage.out", "`make cover`'s -timeout is not found"},
		{"cover drifts from test", "", &makefile, coverAt(v.cover), coverAt(v.test - 1), "the same suite with coverage on top"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			edited := map[*string]string{&makefile: makefile, &ciYML: ciYML}
			if tc.job != "" {
				edited[tc.file] = replaceInJob(*tc.file, tc.job, tc.old, tc.new)
			} else {
				edited[tc.file] = strings.Replace(*tc.file, tc.old, tc.new, 1)
			}
			if edited[tc.file] == *tc.file {
				t.Fatalf("CONTROL FAILED: %q is not in the file", tc.old)
			}
			bad := strings.Join(ciTimeoutViolations(edited[&makefile], edited[&ciYML]), " | ")
			if !strings.Contains(bad, tc.why) {
				t.Fatalf("got %q, want a complaint containing %q", bad, tc.why)
			}
		})
	}
}
