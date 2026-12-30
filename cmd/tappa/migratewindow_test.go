package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// VARIANT A ON THE DEPLOY PATH (ADR 0021, note of 2026-12-30; deploy/README.md, "Migration penceresi").
// Production's tappa_owner is NOSUPERUSER; ops gave it, once, ADMIN-only membership in the five definer
// roles. Each deploy: 30-migrate-job.yaml's init container migrate-window opens a window, definer-guard
// checks it covers what is pending, goose runs, and deploy.yml's next step closes it through
// 31-migrate-window-close-job.yaml, `if: always()`. The database half (open, guard, goose, close against a
// real server in production's role layout) is `make migrate-prod-roles-variants`' J case; these pin the
// manifests, the workflow and the entrypoint's handling of the DSN.

const (
	migrateStepName     = "Migrate (its own step, its own role, before any new binary serves)"
	closeWindowStepName = "Close the migration window (always, once the migration Job was created)"
	closeWindowJobFile  = "31-migrate-window-close-job.yaml"
	windowConfigMap     = "tappa-migrate-window"
)

// shallowNames returns the `- name:` values at the shallowest list depth of block.
func shallowNames(block []string) []string {
	depth := -1
	for _, l := range block {
		if strings.HasPrefix(strings.TrimSpace(l), "- ") {
			if d := indentOf(l); depth == -1 || d < depth {
				depth = d
			}
		}
	}
	var out []string
	for _, l := range block {
		if tl := strings.TrimSpace(l); strings.HasPrefix(tl, "- name: ") && indentOf(l) == depth {
			out = append(out, unquote(strings.TrimPrefix(tl, "- name: ")))
		}
	}
	return out
}

// TestPackaging_TheMigrationJobOpensAndGuardsTheWindow: 30-migrate-job.yaml's init containers are
// wait-for-postgres, migrate-window (`open`) and definer-guard (`guard`), in that order and before goose;
// both new ones run scripts/migrate-window-job.sh from the tappa-migrate-window ConfigMap with `sh`, take
// the owner DSN from goose's own secretKeyRef (no new secret) and mount the ConfigMap read-only; goose does
// not mount it; one attempt (backoffLimit 0: a retry would stop on the first pod's window).
func TestPackaging_TheMigrationJobOpensAndGuardsTheWindow(t *testing.T) {
	src := readK8s(t, "30-migrate-job.yaml")
	clean := stripYAMLComments(src)
	code := codeLinesOf(src)
	inits := blockUnder(clean, "initContainers:")
	if got, want := shallowNames(inits), []string{"wait-for-postgres", "migrate-window", "definer-guard"}; !slices.Equal(got, want) {
		t.Fatalf("30-migrate-job.yaml's initContainers are %v, want %v", got, want)
	}
	for name, mode := range map[string]string{"migrate-window": "open", "definer-guard": "guard"} {
		c := listItemNamed(inits, name)
		want := `command: ["/bin/sh", "/window/migrate-window-job.sh", "` + mode + `"]`
		if countTrimmed(c, want) != 1 {
			t.Errorf("init container %s does not run %q", name, want)
		}
		if countTrimmed(c, "- { name: window, mountPath: /window, readOnly: true }") != 1 {
			t.Errorf("init container %s does not mount the window ConfigMap read-only at /window", name)
		}
		if countTrimmed(c, "- name: TAPPA_MIGRATE_DSN") != 1 {
			t.Errorf("init container %s takes no TAPPA_MIGRATE_DSN", name)
		}
	}
	if n := countTrimmed(code, "- name: TAPPA_MIGRATE_DSN"); n != 2 {
		t.Errorf("30-migrate-job.yaml carries TAPPA_MIGRATE_DSN %d time(s), want twice (the two window containers)", n)
	}
	gName, gKey := secretRefOf(t, "30-migrate-job.yaml", "GOOSE_DBSTRING")
	if wName, wKey := secretRefOf(t, "30-migrate-job.yaml", "TAPPA_MIGRATE_DSN"); wName != gName || wKey != gKey {
		t.Errorf("the window containers read %s/%s, goose %s/%s: the window is opened by the migration role itself, no new secret",
			wName, wKey, gName, gKey)
	}
	goose := listItemNamed(blockUnder(clean, "containers:"), "goose")
	if len(goose) == 0 {
		t.Fatal("CONTROL FAILED: no goose container")
	}
	for _, l := range goose {
		if strings.Contains(l, "/window") {
			t.Errorf("goose mounts the window ConfigMap (%q); only the init containers run its scripts", strings.TrimSpace(l))
		}
	}
	for _, want := range []string{"backoffLimit: 0", "name: " + windowConfigMap, "- name: window"} {
		if n := countTrimmed(code, want); n != 1 {
			t.Errorf("30-migrate-job.yaml carries %q %d time(s), want once", want, n)
		}
	}
}

// TestPackaging_TheWindowCloseJobRunsTheClose: 31-migrate-window-close-job.yaml is one Job,
// tappa-migrate-window-close, one container `close` running the entrypoint's `close` with the migration
// Job's owner DSN, one attempt, no ServiceAccount token, the migration Job's placement and ConfigMap.
func TestPackaging_TheWindowCloseJobRunsTheClose(t *testing.T) {
	src := readK8s(t, closeWindowJobFile)
	clean := stripYAMLComments(src)
	code := codeLinesOf(src)
	if got := shallowNames(blockUnder(clean, "containers:")); !slices.Equal(got, []string{"close"}) {
		t.Fatalf("%s's containers are %v, want [close]", closeWindowJobFile, got)
	}
	if blockUnder(clean, "initContainers:") != nil {
		t.Errorf("%s has initContainers; the close is one container", closeWindowJobFile)
	}
	for _, want := range []string{
		"name: tappa-migrate-window-close",
		`command: ["/bin/sh", "/window/migrate-window-job.sh", "close"]`,
		"backoffLimit: 0",
		"restartPolicy: Never",
		"automountServiceAccountToken: false",
		"name: " + windowConfigMap,
		"- { name: window, mountPath: /window, readOnly: true }",
	} {
		if n := countTrimmed(code, want); n != 1 {
			t.Errorf("%s carries %q %d time(s), want once", closeWindowJobFile, want, n)
		}
	}
	gName, gKey := secretRefOf(t, "30-migrate-job.yaml", "GOOSE_DBSTRING")
	if cName, cKey := secretRefOf(t, closeWindowJobFile, "TAPPA_MIGRATE_DSN"); cName != gName || cKey != gKey {
		t.Errorf("the close Job reads %s/%s, the migration Job %s/%s: the window is closed by the role that opened it",
			cName, cKey, gName, gKey)
	}
	placement := []string{"nodeSelector:", "tier: prod", "tolerations:", "- key: tier", "operator: Equal", "value: prod", "effect: NoSchedule"}
	var got []string
	for _, l := range code {
		if tl := strings.TrimSpace(l); slices.Contains(placement, tl) {
			got = append(got, tl)
		}
	}
	if !slices.Equal(got, placement) {
		t.Errorf("%s's placement lines are %v, want %v (the migration Job's)", closeWindowJobFile, got, placement)
	}
}

// TestPackaging_TheDeployShipsTheWindowAndAlwaysClosesIt: "Apply configuration" builds the
// tappa-migrate-window ConfigMap from the three scripts and the table it derives from db/migrations on the
// runner, and comes before the Migrate step; the Migrate step (id migrate) records `created=yes` on the line
// right BEFORE it applies the Job and treats one failed pod as the Job's failure (`bad >= 1`, backoffLimit 0);
// the step right after it (id closewindow) closes the window -- `if: always() && steps.migrate.outputs.created
// == 'yes'`, deletes a still-running migration Job and waits for its pods to settle before it applies
// 31-migrate-window-close-job.yaml once, records `closed=yes`, carries no continue-on-error; the rollout comes
// after it with no `if:` of its own; and the LAST step is the alarm -- red whenever `created` is set and
// `closed` is not.
func TestPackaging_TheDeployShipsTheWindowAndAlwaysClosesIt(t *testing.T) {
	steps := deploySteps(t)
	ac := stepIndex(t, steps, "Apply configuration")
	apply := runBlockOf(t, steps[ac])
	for _, want := range []string{
		`sh scripts/migrate-definer-guard.sh table db/migrations > "$window_table"`,
		"kubectl -n tappa create configmap " + windowConfigMap + ` \`,
		`--from-file=migrate-window.sh=scripts/migrate-window.sh \`,
		`--from-file=migrate-definer-guard.sh=scripts/migrate-definer-guard.sh \`,
		`--from-file=migrate-window-job.sh=scripts/migrate-window-job.sh \`,
		`--from-file=definers.table="$window_table" \`,
	} {
		if n := countTrimmed(strings.Split(apply, "\n"), want); n != 1 {
			t.Errorf("\"Apply configuration\" carries %q %d time(s), want once", want, n)
		}
	}

	m := stepIndex(t, steps, migrateStepName)
	if ac >= m {
		t.Errorf("\"Apply configuration\" is step %d, the Migrate step %d: the window's ConfigMap must exist before the Job that mounts it", ac, m)
	}
	if steps[m].id != "migrate" {
		t.Errorf("the Migrate step's id is %q, want migrate (the close step reads its output)", steps[m].id)
	}
	body := strings.Split(runBlockOf(t, steps[m]), "\n")
	applied := slices.IndexFunc(body, func(l string) bool {
		return strings.Contains(l, "deploy/k8s/30-migrate-job.yaml | kubectl apply -f -")
	})
	created := slices.Index(body, `echo "created=yes" >> "${GITHUB_OUTPUT:-/dev/null}"`)
	if applied < 0 || created < 0 || created != applied-1 {
		t.Errorf("the Migrate step applies the Job at line %d and records created=yes at %d; want it on the line before", applied, created)
	}
	if n := countTrimmed(body, `if [ "${bad:-0}" -ge 1 ] 2>/dev/null; then`); n != 1 {
		t.Errorf("the Migrate step carries the one-failed-pod threshold %d time(s), want once (backoffLimit 0: a retry would stop on the window)", n)
	}
	for _, l := range body {
		if strings.Contains(l, `"${bad:-0}" -ge`) && !strings.Contains(l, "-ge 1 ") {
			t.Errorf("the Migrate step waits for more than one failed pod: %q", strings.TrimSpace(l))
		}
	}

	c := stepIndex(t, steps, closeWindowStepName)
	if c != m+1 {
		t.Errorf("%q is step %d, want %d (right after the Migrate step)", closeWindowStepName, c, m+1)
	}
	if steps[c].id != "closewindow" {
		t.Errorf("the close step's id is %q, want closewindow (the alarm reads its output)", steps[c].id)
	}
	tc := trimmedCode(steps[c])
	if countTrimmed(tc, `if: always() && steps.migrate.outputs.created == 'yes'`) != 1 {
		t.Errorf("%q does not carry `if: always() && steps.migrate.outputs.created == 'yes'`: %v", closeWindowStepName, tc)
	}
	for _, l := range tc {
		if strings.HasPrefix(l, "continue-on-error:") {
			t.Errorf("%q carries %q", closeWindowStepName, l)
		}
	}
	cb := strings.Split(runBlockOf(t, steps[c]), "\n")
	at := func(want string) int {
		return slices.IndexFunc(cb, func(l string) bool { return strings.TrimSpace(l) == want })
	}
	del := at("kubectl -n tappa delete job tappa-migrate --ignore-not-found --cascade=foreground --wait=false || return 1")
	settle := at("migrate_pods_settled || return 1")
	apply31 := at("kubectl apply -f deploy/k8s/" + closeWindowJobFile + " || return 1")
	if del < 0 || settle < 0 || apply31 < 0 || !(del < settle && settle < apply31) {
		t.Errorf("%q: the still-running Job's delete at %d, the pods' settling at %d, the close Job's apply at %d; want all three, in that order",
			closeWindowStepName, del, settle, apply31)
	}
	if n := countTrimmed(cb, `echo "closed=yes" >> "${GITHUB_OUTPUT:-/dev/null}"`); n != 1 {
		t.Errorf("%q records closed=yes %d time(s), want once", closeWindowStepName, n)
	}
	r := stepIndex(t, steps, "Roll out the server")
	if r <= c {
		t.Errorf("\"Roll out the server\" is step %d, the close %d; want the rollout after the close", r, c)
	}
	for _, l := range trimmedCode(steps[r]) {
		if strings.HasPrefix(l, "if:") {
			t.Errorf("\"Roll out the server\" carries %q: the close step records instead of failing, so the rollout needs no condition of its own", l)
		}
	}

	last := steps[len(steps)-1]
	if !strings.HasPrefix(last.name, "Alarm") {
		t.Fatalf("the last step of deploy.yml is %q, want the migration window's alarm", last.name)
	}
	lc := trimmedCode(last)
	if countTrimmed(lc, `if: always() && steps.migrate.outputs.created == 'yes' && steps.closewindow.outputs.closed != 'yes'`) != 1 ||
		countTrimmed(lc, "exit 1") != 1 {
		t.Errorf("the alarm step does not end red whenever the window is not known to be closed: %v", lc)
	}
}

// stubCloseKubectl answers the close step's kubectl calls from files in $STUB_DIR and records each call. The
// scenario: job (the migration Job exists), job.status (its conditions, e.g. "Complete=True "), job.fail (that
// read fails), pods (the pods' phases) or pods.fail (the list fails), pods.sticky (a delete leaves the pods), and
// close.ok / close.bad for the close Job. A delete of the migration Job removes it and, unless sticky, its pods.
const stubCloseKubectl = `#!/bin/sh
printf '%s\n' "$*" >> "$STUB_DIR/calls"
rd() { cat "$STUB_DIR/$1" 2>/dev/null || true; }
case "$*" in
  *"get job tappa-migrate --ignore-not-found -o name"*) [ -e "$STUB_DIR/job" ] && echo job.batch/tappa-migrate ;;
  *"get job tappa-migrate -o jsonpath={range .status.conditions[*]}{.type}={.status}{\" \"}{end}"*)
    [ -e "$STUB_DIR/job.fail" ] && { echo "forbidden" >&2; exit 1; }; rd job.status ;;
  *"delete job tappa-migrate --ignore-not-found --cascade=foreground"*)
    rm -f "$STUB_DIR/job"; [ -e "$STUB_DIR/pods.sticky" ] || rm -f "$STUB_DIR/pods" ;;
  *"get pod -l job-name=tappa-migrate"*) [ -e "$STUB_DIR/pods.fail" ] && { echo "forbidden" >&2; exit 1; }; rd pods ;;
  *"get job tappa-migrate-window-close --ignore-not-found -o name"*) ;;
  *"get job tappa-migrate-window-close -o jsonpath={.status.succeeded}"*) rd close.ok ;;
  *"get job tappa-migrate-window-close -o jsonpath={.status.failed}"*) rd close.bad ;;
  *delete*|*apply*|*logs*) ;;
  *) echo "stub kubectl: unexpected call: $*" >&2; exit 97 ;;
esac
exit 0
`

// TestPackaging_TheCloseStepNeverClosesUnderARunningPod RUNS the close step's body under bash with stub
// kubectl, sleep and date (date advances 10 s a call, so the 120 s and 180 s bounds end at once). The step
// exits 0 in every case -- the alarm step fails the run --, and records closed=yes only when the close Job
// succeeded with no migration pod left unfinished. The migration Job is deleted, before the close Job is
// applied, whenever it exists unfinished -- also when its pod does not exist yet (a run cancelled seconds after
// the apply) or its status cannot be read -- or a pod is unfinished or unreadable; a finished Job is kept (its
// logs). A pod list that stays unreadable, or a pod that stays Running, means no close Job at all.
func TestPackaging_TheCloseStepNeverClosesUnderARunningPod(t *testing.T) {
	steps := deploySteps(t)
	body := runBlockOf(t, steps[stepIndex(t, steps, closeWindowStepName)])
	stubs := t.TempDir()
	for name, content := range map[string]string{
		"kubectl": stubCloseKubectl,
		"sleep":   "#!/bin/sh\nexit 0\n",
		"date":    "#!/bin/sh\nn=$(cat \"$STUB_DIR/clock\" 2>/dev/null || echo 1000)\nn=$((n + 10))\necho $n > \"$STUB_DIR/clock\"\necho $n\n",
	} {
		if err := os.WriteFile(filepath.Join(stubs, name), []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name                           string
		files                          map[string]string
		wantClosed, wantDel, wantApply bool
	}{
		{"finished and settled: kept, closed", map[string]string{"job": "", "job.status": "Complete=True ", "pods": "Succeeded ", "close.ok": "1"}, true, false, true},
		{"failed and settled: kept, closed", map[string]string{"job": "", "job.status": "FailureTarget=True Failed=True ", "pods": "Failed ", "close.ok": "1"}, true, false, true},
		{"no migration Job at all: closed", map[string]string{"close.ok": "1"}, true, false, true},
		{"the Job still running: deleted first", map[string]string{"job": "", "job.status": "SuccessCriteriaMet=False ", "pods": "Running ", "close.ok": "1"}, true, true, true},
		{"cancelled right after the apply, no pod yet: deleted first", map[string]string{"job": "", "job.status": "SuccessCriteriaMet=False ", "close.ok": "1"}, true, true, true},
		{"the Job's status unreadable: deleted first", map[string]string{"job": "", "job.fail": "", "close.ok": "1"}, true, true, true},
		{"a pod running under a Job read as succeeded: deleted first", map[string]string{"job": "", "job.status": "Complete=True ", "pods": "Running ", "close.ok": "1"}, true, true, true},
		{"the pod list cannot be read: deleted, no close", map[string]string{"job": "", "job.status": "Complete=True ", "pods.fail": "", "close.ok": "1"}, false, true, false},
		{"a pod stays running: no close", map[string]string{"job": "", "job.status": "SuccessCriteriaMet=False ", "pods": "Running ", "pods.sticky": "", "close.ok": "1"}, false, true, false},
		{"the close Job fails", map[string]string{"close.bad": "1"}, false, false, true},
	} {
		sd := t.TempDir()
		for f, v := range tc.files {
			if err := os.WriteFile(filepath.Join(sd, f), []byte(v), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		out := filepath.Join(sd, "github_output")
		// --norc and a scratch HOME/KUBECONFIG: a startup file that puts a real kubectl ahead of the stub
		// (bash reads ~/.bashrc even non-interactively when it believes a remote shell started it) must not
		// let this test reach a cluster.
		cmd := exec.CommandContext(t.Context(), "bash", "--norc", "--noprofile", "-c", body)
		cmd.Dir = repoRoot
		cmd.Env = []string{"PATH=" + stubs + string(os.PathListSeparator) + "/usr/bin:/bin", "STUB_DIR=" + sd, "GITHUB_OUTPUT=" + out, "LC_ALL=C",
			"HOME=" + sd, "KUBECONFIG=" + filepath.Join(sd, "no-kubeconfig")}
		got, err := cmd.CombinedOutput()
		if err != nil {
			t.Errorf("%s: the step exited %v; it must record, not fail:\n%s", tc.name, err, got)
			continue
		}
		b, _ := os.ReadFile(out)
		calls, _ := os.ReadFile(filepath.Join(sd, "calls"))
		closed := strings.Contains(string(b), "closed=yes")
		del := strings.Contains(string(calls), "delete job tappa-migrate --ignore-not-found --cascade=foreground")
		ap := strings.Contains(string(calls), "apply -f deploy/k8s/"+closeWindowJobFile)
		if closed != tc.wantClosed || del != tc.wantDel || ap != tc.wantApply {
			t.Errorf("%s: closed=%v delete=%v apply=%v, want %v %v %v\ncalls:\n%s\noutput:\n%s", tc.name, closed, del, ap,
				tc.wantClosed, tc.wantDel, tc.wantApply, calls, got)
		}
		if tc.wantDel && tc.wantApply {
			c := string(calls)
			if strings.Index(c, "delete job tappa-migrate --ignore-not-found --cascade=foreground") > strings.Index(c, "apply -f deploy/k8s/"+closeWindowJobFile) {
				t.Errorf("%s: the close Job was applied before the still-running migration Job was deleted:\n%s", tc.name, c)
			}
		}
		if !tc.wantClosed && !strings.Contains(string(got), "::error::the migration window is NOT known to be closed") {
			t.Errorf("%s: no error annotation:\n%s", tc.name, got)
		}
	}
}

// TestMigrateWindowJob_ThePasswordIsNeverAnArgument runs scripts/migrate-window-job.sh's three modes
// under sh, beside copies of its two scripts and a two-line table, with stub psql, pg_isready and sleep.
// PART I -- a DSN with percent-encoded specials: every mode exits 0 and prints its line; no argv of psql
// or pg_isready carries the password in either spelling; every psql gets the decoded password in
// PGPASSWORD and no TAPPA_MIGRATE_DSN; the window opened is the table's (a GRANT for each role above the
// stubbed goose version). PART II -- the refusals: not a URI, no password, a password parameter: exit 64,
// psql never runs. PART III: a form not on this list is code review's subject (36-db-role-check-job.yaml's
// test carries the full DSN table for the same split).
func TestMigrateWindowJob_ThePasswordIsNeverAnArgument(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"migrate-window-job.sh", "migrate-window.sh", "migrate-definer-guard.sh"} {
		if err := os.WriteFile(filepath.Join(dir, f), []byte(readScript(t, f)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	table := "140 member tappa_opdefiner create tappa_opdefiner\n168 member tappa_feedwriter create\n"
	if err := os.WriteFile(filepath.Join(dir, "definers.table"), []byte(table), 0o644); err != nil {
		t.Fatal(err)
	}
	stubs := t.TempDir()
	write := func(name, content string) {
		if err := os.WriteFile(filepath.Join(stubs, name), []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write("psql", `#!/bin/sh
for a in "$@"; do printf '%s\n' "$a"; done >> "$STUB_DIR/psql.argv"
printf '%s\n' "${PGPASSWORD-<unset>}" >> "$STUB_DIR/psql.pgpassword"
printf '%s\n' "${TAPPA_MIGRATE_DSN-<unset>}" >> "$STUB_DIR/psql.dsn"
case "$*" in
  *rolsuper*) echo "f|tappa_owner|t" ;;
  *goose_db_version*) echo 139 ;;
  *pg_has_role*) echo t ;;
  *"has_schema_privilege('tappa"*) echo t ;;
esac
exit 0
`)
	write("pg_isready", `#!/bin/sh
for a in "$@"; do printf '%s\n' "$a"; done >> "$STUB_DIR/pg_isready.argv"
exit 0
`)
	write("sleep", "#!/bin/sh\nexit 0\n")
	run := func(mode, dsn string) (string, int, string) {
		sd := t.TempDir()
		cmd := exec.CommandContext(t.Context(), "sh", filepath.Join(dir, "migrate-window-job.sh"), mode)
		cmd.Env = append(os.Environ(), "PATH="+stubs+string(os.PathListSeparator)+os.Getenv("PATH"), "STUB_DIR="+sd,
			"TAPPA_MIGRATE_DSN="+dsn)
		var out bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &out
		code := 0
		var ee *exec.ExitError
		if err := cmd.Run(); errors.As(err, &ee) {
			code = ee.ExitCode()
		} else if err != nil {
			t.Fatal(err)
		}
		return out.String(), code, sd
	}
	read := func(path string) string {
		b, err := os.ReadFile(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		return string(b)
	}

	const encoded, decoded = "s3cr%40t%3A%2Fx%25", "s3cr@t:/x%"
	dsn := "postgres://tappa_owner:" + encoded + "@db.example:5432/tappa?sslmode=require"
	for mode, mark := range map[string]string{"open": "migrate-window: open", "guard": "covers pending migration(s) 140 168",
		"close": "migrate-window: closed"} {
		out, code, sd := run(mode, dsn)
		if code != 0 || !strings.Contains(out, mark) {
			t.Errorf("%s: exit %d, want 0 and %q:\n%s", mode, code, mark, out)
		}
		argv := read(filepath.Join(sd, "psql.argv")) + read(filepath.Join(sd, "pg_isready.argv"))
		if argv == "" {
			t.Fatalf("CONTROL FAILED: %s ran neither psql nor pg_isready", mode)
		}
		for _, secret := range []string{encoded, decoded, "s3cr"} {
			if strings.Contains(argv, secret) || strings.Contains(out, secret) {
				t.Errorf("%s: the password (%q) reached an argument or the output", mode, secret)
			}
		}
		if !strings.Contains(argv, "postgres://tappa_owner@db.example:5432/tappa?sslmode=require") {
			t.Errorf("%s: psql was not given the URI without its password:\n%s", mode, argv)
		}
		for _, p := range strings.Split(strings.TrimSuffix(read(filepath.Join(sd, "psql.pgpassword")), "\n"), "\n") {
			if p != decoded {
				t.Errorf("%s: a psql ran with PGPASSWORD %q, want the decoded password", mode, p)
			}
		}
		for _, d := range strings.Split(strings.TrimSuffix(read(filepath.Join(sd, "psql.dsn")), "\n"), "\n") {
			if d != "<unset>" {
				t.Errorf("%s: a psql inherited TAPPA_MIGRATE_DSN", mode)
			}
		}
		if mode == "open" {
			for _, want := range []string{"GRANT tappa_opdefiner TO tappa_owner WITH INHERIT TRUE, SET TRUE GRANTED BY tappa_owner;",
				"GRANT tappa_feedwriter TO tappa_owner WITH INHERIT TRUE, SET TRUE GRANTED BY tappa_owner;",
				"GRANT CREATE ON SCHEMA public TO tappa_opdefiner;"} {
				if !strings.Contains(argv, want) {
					t.Errorf("open did not run %q:\n%s", want, argv)
				}
			}
			if strings.Contains(argv, "GRANT CREATE ON SCHEMA public TO tappa_feedwriter") {
				t.Errorf("open gave CREATE on public to tappa_feedwriter, which the table does not ask for")
			}
		}
	}
	for _, bad := range []string{"host=db.example user=tappa_owner", "postgres://tappa_owner@db.example/tappa",
		"postgres://tappa_owner:x@db.example/tappa?password=x"} {
		out, code, sd := run("open", bad)
		if code != 64 || read(filepath.Join(sd, "psql.argv")) != "" {
			t.Errorf("DSN %q: exit %d (want 64) and psql ran=%v:\n%s", bad, code, read(filepath.Join(sd, "psql.argv")) != "", out)
		}
	}
}
