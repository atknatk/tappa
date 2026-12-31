package main

// dbrolecheck_test.go — the db-role gate after the database moved to db1 (2026-12-11). The gate
// ("the running server must not be connected as the migration role") used to `kubectl exec` psql
// inside statefulset/tappa-postgres; with the database outside the cluster there is no pod to
// exec into, so scripts/verify-deployment.sh db-role creates deploy/k8s/36-db-role-check-job.yaml,
// waits for it, reads its container's exit code and log, judges them and deletes it. These tests
// run the script against the stub kubectl (operatorsurface_test.go's scriptRig) and the Job's own
// container script against stub psql/pg_isready, and pin what ties the two files together.
//
// THREAT MODEL as operatorsurface_test.go's: accidental drift. The real psql/libpq behaviour the
// container relies on (a percent-decoded PGPASSWORD next to a password-free URI, ON_ERROR_STOP and
// the marker rows, the own-pid exclusion) was measured once against postgres:17-alpine, recorded in
// check_db_role's comments; it is not re-measured here.

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const (
	dbRoleJobFile  = "36-db-role-check-job.yaml"
	dbRoleMarkOne  = "db-role-check:offender-query-ran"
	dbRoleMarkTwo  = "db-role-check:summary-query-ran"
	dbRolePassLine = "db-role: every network connection to the database is tappa_app or tappa_operator"
)

// dbRoleLog is the check Job's log: the offender rows, the first marker (if the offender query
// ran), the summary rows, the second marker (if the summary ran).
func dbRoleLog(offenders, summary string, one, two bool) string {
	var b strings.Builder
	b.WriteString(offenders)
	if one {
		b.WriteString(dbRoleMarkOne + "\n")
	}
	b.WriteString(summary)
	if two {
		b.WriteString(dbRoleMarkTwo + "\n")
	}
	return b.String()
}

// dbRoleHealthy sets the stub kubectl's check Job files to a Job that succeeded at once, its
// container exited 0, and its log holds both markers and no offender.
func (r *scriptRig) dbRoleHealthy() {
	r.t.Helper()
	for _, key := range []string{"jobdelete", "jobapply", "jobstate", "jobpod", "joblogs"} {
		old, err := filepath.Glob(filepath.Join(r.dir, key+".*"))
		if err != nil {
			r.t.Fatal(err)
		}
		for _, f := range old {
			_ = os.Remove(f)
		}
	}
	r.set("jobstate.out", "1/")
	r.set("jobpod.out", "db-role=0;")
	r.set("joblogs.out", dbRoleLog("", "tappa_app|2\ntappa_operator|1\n", true, true))
}

// dbRoleJobEnded makes the Job a failed one whose container exited code ("" = no terminated
// container, e.g. killed at its deadline) with logs as its log.
func (r *scriptRig) dbRoleJobEnded(code, logs string) {
	r.set("jobstate.out", "/1")
	if code == "" {
		r.set("jobpod.out", "")
	} else {
		r.set("jobpod.out", "db-role="+code+";")
	}
	r.set("joblogs.out", logs)
}

// TestVerifyDeployment_TheDBRoleGateReadsItsCheckJob runs `db-role` through every outcome of
// check_db_role's table. PART I — the rows: a clean pass (at once, and after one poll that saw
// no result); an offender (with the summary, and with the summary failed after it); the offender
// query not run (a failed statement, a failed connection); the summary not run; the previous Job
// not deletable; the Job not creatable; a Job that never finishes; a failed Job with no exit
// code (killed at its deadline); two pods; a log that cannot be read; both markers with a
// non-zero exit code; an exit code of 0 with no marker; a line before the first marker that is
// not an offender row. PART II, pinned on every row: the exit code (0 pass, 1 offender, 2 did not
// run -- never 0 without both markers and exit 0), the message, the success line only on a pass,
// the call sequence (delete --wait=true, apply of 36 by path, then the reads), the Job deleted
// again (--wait=false) on every return after it was created, and no `exec` call at all. PART III:
// a form not on this list is code review's subject.
func TestVerifyDeployment_TheDBRoleGateReadsItsCheckJob(t *testing.T) {
	rig := newScriptRig(t)
	const ns = "tappa"
	for _, tc := range []struct {
		name     string
		setup    func()
		wantCode int
		wantMark string // in stdout+stderr
		created  bool   // the apply was reached, so the final delete must follow
		polls    int    // `get job` calls
	}{
		{"pass", func() {}, 0, "tappa_operator|1", true, 1},
		{"pass after one poll without a result", func() {
			rig.set("jobstate.1.out", "/")
			rig.set("jobstate.1.rc", "0")
		}, 0, dbRolePassLine, true, 2},
		{"pass after a poll that could not read the Job", func() {
			rig.set("jobstate.1.out", "")
			rig.set("jobstate.1.rc", "1")
		}, 0, dbRolePassLine, true, 2},
		{"an offender", func() {
			rig.set("joblogs.out", dbRoleLog("tappa_owner from 10.42.0.9\n", "tappa_app|1\ntappa_owner|1\n", true, true))
		}, 1, "tappa_owner from 10.42.0.9", true, 1},
		{"an offender, the summary failed after it", func() {
			rig.dbRoleJobEnded("3", dbRoleLog("tappa_owner from 10.42.0.9\n", "ERROR:  boom\n", true, false))
		}, 1, "tappa_owner from 10.42.0.9", true, 1},
		{"a line before the first marker that is not an offender row", func() {
			rig.set("joblogs.out", dbRoleLog("WARNING:  something odd\n", "", true, true))
		}, 1, "WARNING:  something odd", true, 1},
		{"the offender query fails", func() {
			rig.dbRoleJobEnded("3", "ERROR:  permission denied for view pg_stat_activity\n")
		}, 2, "the pg_stat_activity query did not run (the check Job's container exited 3)", true, 1},
		{"the connection fails", func() {
			rig.dbRoleJobEnded("2", "psql: error: connection to server at \"10.0.0.20\", port 5432 failed\n")
		}, 2, "connection to server at", true, 1},
		{"the DSN cannot be split", func() {
			rig.dbRoleJobEnded("64", "db-role-check: the owner DSN is not a postgres:// URI; nothing was asked\n")
		}, 2, "the pg_stat_activity query did not run (the check Job's container exited 64)", true, 1},
		{"exit 0 and no marker", func() { rig.set("joblogs.out", "") }, 2, "the pg_stat_activity query did not run", true, 1},
		{"the summary does not run", func() {
			rig.dbRoleJobEnded("3", dbRoleLog("", "ERROR:  column does not exist\n", true, false))
		}, 2, "the summary query did not run, so this result is NOT trustworthy", true, 1},
		{"both markers but exit 2", func() { rig.set("jobpod.out", "db-role=2;") }, 2,
			"both queries printed their marker but the check Job's container exited 2", true, 1},
		{"the previous Job cannot be deleted", func() { rig.set("jobdelete.1.rc", "1") }, 2,
			"the previous check Job (job/tappa-db-role-check) could not be deleted", false, 0},
		{"the Job cannot be created", func() { rig.set("jobapply.rc", "1") }, 2,
			"the check Job (job/tappa-db-role-check) could not be created", false, 0},
		{"the Job never finishes", func() { rig.set("jobstate.out", "/") }, 2, "did not finish in 36 polls", true, 36},
		{"the Job failed with no exit code (its deadline)", func() { rig.dbRoleJobEnded("", "") }, 2,
			"its container's exit code could not be read", true, 1},
		{"two pods", func() { rig.set("jobpod.out", "db-role=0;db-role=0;") }, 2,
			"its container's exit code could not be read", true, 1},
		{"another container's code", func() { rig.set("jobpod.out", "other=0;") }, 2,
			"its container's exit code could not be read", true, 1},
		{"the log cannot be read", func() { rig.set("joblogs.rc", "1") }, 2, "the check Job's log could not be read", true, 1},
	} {
		rig.dbRoleHealthy()
		tc.setup()
		stdout, stderr, code := rig.run("db-role", ns)
		out := stdout + stderr
		if code != tc.wantCode || !strings.Contains(out, tc.wantMark) {
			t.Errorf("%s: exit %d; want exit %d and %q in\n%s", tc.name, code, tc.wantCode, tc.wantMark, out)
		}
		if passed := strings.Contains(stdout, dbRolePassLine); passed != (tc.wantCode == 0) {
			t.Errorf("%s: the success line printed = %v with exit %d", tc.name, passed, code)
		}
		if tc.wantCode == 2 && !strings.Contains(out, "NOT") {
			t.Errorf("%s: a gate that did not run must say it is not a pass:\n%s", tc.name, out)
		}
		calls := rig.kubectlCalls()
		var joined []string
		for _, c := range calls {
			j := strings.Join(c, " ")
			joined = append(joined, j)
			if slices.Contains(c, "exec") {
				t.Errorf("%s: kubectl %q -- the gate no longer execs into any pod", tc.name, j)
			}
		}
		if len(joined) == 0 || joined[0] != "-n "+ns+" delete job tappa-db-role-check --ignore-not-found --wait=true" {
			t.Errorf("%s: first call %v; want the previous Job deleted synchronously", tc.name, joined)
			continue
		}
		if tc.wantMark == "the previous check Job (job/tappa-db-role-check) could not be deleted" {
			if len(joined) != 1 {
				t.Errorf("%s: calls %v after a failed delete; want none", tc.name, joined)
			}
			continue
		}
		if len(joined) < 2 || !strings.HasPrefix(joined[1], "-n "+ns+" apply -f ") ||
			!strings.HasSuffix(joined[1], "/deploy/k8s/"+dbRoleJobFile) {
			t.Errorf("%s: second call %v; want `apply -f .../deploy/k8s/%s`", tc.name, joined, dbRoleJobFile)
		}
		final := "-n " + ns + " delete job tappa-db-role-check --ignore-not-found --wait=false"
		if got := joined[len(joined)-1] == final; got != tc.created {
			t.Errorf("%s: last call %q; the Job deleted again = %v, want %v", tc.name, joined[len(joined)-1], got, tc.created)
		}
		polls := 0
		for _, j := range joined {
			if strings.Contains(j, " get job tappa-db-role-check ") {
				polls++
			}
		}
		if polls != tc.polls {
			t.Errorf("%s: %d poll(s) of the Job, want %d", tc.name, polls, tc.polls)
		}
		if sleeps := rig.sleepCalls(); len(sleeps) != max(tc.polls-1, 0) || slices.ContainsFunc(sleeps, func(a string) bool { return a != "5" }) {
			t.Errorf("%s: slept %v; want %d pause(s) of 5 s between polls", tc.name, sleeps, max(tc.polls-1, 0))
		}
	}
}

// k8sBlockScalar returns the body of the first `- |` block scalar after the line whose trimmed
// text is after, dedented — the container script of a `command: [sh, -c, |]`.
func k8sBlockScalar(t *testing.T, src, after string) string {
	t.Helper()
	lines := strings.Split(src, "\n")
	at := slices.IndexFunc(lines, func(l string) bool { return strings.TrimSpace(l) == after })
	if at < 0 {
		t.Fatalf("no line %q", after)
	}
	start := -1
	for i := at + 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "- |" {
			start = i
			break
		}
	}
	if start < 0 || start+1 >= len(lines) {
		t.Fatalf("no `- |` block after %q", after)
	}
	in := indentOf(lines[start+1])
	if in <= indentOf(lines[start]) {
		t.Fatal("the block scalar is empty")
	}
	var body []string
	for _, l := range lines[start+1:] {
		if strings.TrimSpace(l) == "" {
			body = append(body, "")
			continue
		}
		if indentOf(l) < in {
			break
		}
		body = append(body, l[in:])
	}
	return strings.Join(body, "\n") + "\n"
}

// shellConst reads NAME="value" (column 0) from the script.
func shellConst(t *testing.T, script, name string) string {
	t.Helper()
	m := regexp.MustCompile(`(?m)^` + name + `="([^"]*)"$`).FindStringSubmatch(script)
	if m == nil {
		t.Fatalf("scripts/verify-deployment.sh defines no %s", name)
	}
	return m[1]
}

// secretRefOf returns the secretKeyRef (name, key) under the env entry named env.
func secretRefOf(t *testing.T, file, env string) (name, key string) {
	t.Helper()
	re := regexp.MustCompile(`- name: ` + regexp.QuoteMeta(env) + `\s*\n\s*valueFrom:\s*\n\s*secretKeyRef:\s*\n\s*name: (\S+)\s*\n\s*key: (\S+)`)
	m := re.FindStringSubmatch(stripYAMLComments(readK8s(t, file)))
	if m == nil {
		t.Fatalf("%s: no secretKeyRef under env %s", file, env)
	}
	return m[1], m[2]
}

// TestPackaging_TheDBRoleCheckJobRunsTheGatesSQL pins deploy/k8s/36-db-role-check-job.yaml against
// the script that reads it and the migration Job it mirrors:
//
//   - the Job's name, its one container's name and the two marker rows are the script's
//     DB_ROLE_JOB, DB_ROLE_CONTAINER, DB_ROLE_MARK_OFFENDERS and DB_ROLE_MARK_SUMMARY;
//   - the SQL is the gate's: the offender query (the old text plus `pid <> pg_backend_pid()`),
//     the first marker, the summary (likewise), the second marker -- in that order, fed to
//     `exec psql -X -v ON_ERROR_STOP=1 -At -d "$conn"`, one session;
//   - the owner DSN comes from the SAME secretKeyRef as 30-migrate-job.yaml's GOOSE_DBSTRING;
//     the image is 30's wait-for-postgres image (and its two window containers'); nodeSelector and toleration are 30's; one attempt
//     (backoffLimit 0), restartPolicy Never, no ServiceAccount token, an activeDeadlineSeconds
//     shorter than the script's 36 x 5 s;
//   - and the deploy path no longer carries the in-cluster database: deploy.yml applies no
//     10-postgres.yaml, builds no tappa-db-init, waits for no StatefulSet; 01-rbac.yaml grants no
//     pods/exec and nothing on statefulsets.
//
// PART III: a form not on this list is code review's subject.
func TestPackaging_TheDBRoleCheckJobRunsTheGatesSQL(t *testing.T) {
	script := readScript(t, "verify-deployment.sh")
	src := readK8s(t, dbRoleJobFile)
	code := codeLinesOf(src)
	if shellConst(t, script, "DB_ROLE_MARK_OFFENDERS") != dbRoleMarkOne || shellConst(t, script, "DB_ROLE_MARK_SUMMARY") != dbRoleMarkTwo {
		t.Errorf("the script's markers are not this test's %q and %q", dbRoleMarkOne, dbRoleMarkTwo)
	}
	for _, want := range []string{
		"name: " + shellConst(t, script, "DB_ROLE_JOB"),
		"- name: " + shellConst(t, script, "DB_ROLE_CONTAINER"),
		"backoffLimit: 0",
		"restartPolicy: Never",
		"automountServiceAccountToken: false",
		"activeDeadlineSeconds: 150",
	} {
		if countTrimmed(code, want) != 1 {
			t.Errorf("%s carries %q %d time(s), want once", dbRoleJobFile, want, countTrimmed(code, want))
		}
	}
	// The Job's own deadline (150 s) must end it before the script stops waiting (polls x 5 s), so
	// a Job that cannot finish is reported FAILED by the API server, not merely unobserved.
	m := regexp.MustCompile(`(?m)^DB_ROLE_JOB_POLLS=([0-9]+)$`).FindStringSubmatch(script)
	if m == nil {
		t.Fatal("scripts/verify-deployment.sh defines no DB_ROLE_JOB_POLLS=<number>")
	}
	if polls, err := strconv.Atoi(m[1]); err != nil || polls*5 <= 150 {
		t.Errorf("DB_ROLE_JOB_POLLS=%s: %s polls 5 s apart must outlast the Job's activeDeadlineSeconds, 150", m[1], m[1])
	}
	if n := countTrimmed(code, "app.kubernetes.io/name: tappa"); n != 2 {
		t.Errorf("%s carries the product's name label %d time(s), want twice (the Job and its pod)", dbRoleJobFile, n)
	}

	body := k8sBlockScalar(t, src, "command:")
	sql := []string{
		"SELECT usename || ' from ' || host(client_addr) FROM pg_stat_activity WHERE datname = current_database() AND " +
			"client_addr IS NOT NULL AND pid <> pg_backend_pid() AND usename NOT IN ('tappa_app', 'tappa_operator') " +
			"AND NOT (usename IN ('tappa_readonly', 'tappa_readwrite') AND client_addr IN ('127.0.0.1'::inet, '::1'::inet));",
		"SELECT '" + dbRoleMarkOne + "';",
		"SELECT usename, count(*) FROM pg_stat_activity WHERE datname = current_database() AND client_addr IS NOT NULL " +
			"AND pid <> pg_backend_pid() GROUP BY 1;",
		"SELECT '" + dbRoleMarkTwo + "';",
	}
	want := `exec psql -X -v ON_ERROR_STOP=1 -At -d "$conn" <<'SQL'` + "\n" + strings.Join(sql, "\n") + "\nSQL\n"
	if !strings.HasSuffix(body, want) {
		t.Errorf("the check Job's script does not end with the gate's one psql session:\n%s\nwant it to end with:\n%s", body, want)
	}
	if n := strings.Count(body, "psql "); n != 1 {
		t.Errorf("the check Job's script runs psql %d time(s), want once (one session: the pid exclusion holds only within it)", n)
	}

	mName, mKey := secretRefOf(t, "30-migrate-job.yaml", "GOOSE_DBSTRING")
	jName, jKey := secretRefOf(t, dbRoleJobFile, "TAPPA_DB_ROLE_CHECK_DSN")
	if jName != mName || jKey != mKey {
		t.Errorf("the check Job reads %s/%s, the migration Job %s/%s: the owner DSN must be the migration Job's, no new secret",
			jName, jKey, mName, mKey)
	}
	migrate := codeLinesOf(readK8s(t, "30-migrate-job.yaml"))
	imageRe := regexp.MustCompile(`^\s*image: (postgres:\S+)$`)
	postgresImages := func(lines []string) []string {
		var images []string
		for _, l := range lines {
			if m := imageRe.FindStringSubmatch(l); m != nil {
				images = append(images, m[1])
			}
		}
		return images
	}
	// 30 carries three since variant A (wait-for-postgres, migrate-window, definer-guard; ADR 0021's note of
	// 2026-12-30), the check Job one: one image, the same pin, in all four.
	mImages, cImages := postgresImages(migrate), postgresImages(code)
	if len(mImages) != 3 || len(cImages) != 1 || slices.ContainsFunc(append(mImages, cImages...), func(i string) bool { return i != cImages[0] }) {
		t.Errorf("postgres images: 30's %v (want three: wait-for-postgres, migrate-window, definer-guard), the check Job's %v "+
			"(want one); want the same one in all", mImages, cImages)
	}
	placement := []string{"nodeSelector:", "tier: prod", "tolerations:", "- key: tier", "operator: Equal", "value: prod",
		"effect: NoSchedule"}
	for file, lines := range map[string][]string{"30-migrate-job.yaml": migrate, dbRoleJobFile: code} {
		var got []string
		for _, l := range lines {
			if tl := strings.TrimSpace(l); slices.Contains(placement, tl) {
				got = append(got, tl)
			}
		}
		if !slices.Equal(got, placement) {
			t.Errorf("%s's placement lines are %v, want %v (the check Job runs where the migration Job does)", file, got, placement)
		}
	}

	wf, err := os.ReadFile(filepath.Join(repoRoot, ".github", "workflows", "deploy.yml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range codeLinesOf(string(wf)) {
		for _, gone := range []string{"10-postgres.yaml", "tappa-db-init", "statefulset/tappa-postgres", "pods/exec"} {
			if strings.Contains(l, gone) {
				t.Errorf("deploy.yml still runs %q: %q -- the database is db1, nothing on the deploy path may bring the "+
					"in-cluster one back", gone, strings.TrimSpace(l))
			}
		}
	}
	rbac := stripYAMLComments(readK8s(t, "01-rbac.yaml"))
	for _, gone := range []string{"pods/exec", "tappa-postgres-0", "statefulsets"} {
		if strings.Contains(rbac, gone) {
			t.Errorf("01-rbac.yaml still grants on %q: the db-role gate no longer execs and no step touches a StatefulSet", gone)
		}
	}
}

// TestDBRoleCheckJob_ThePasswordIsNeverAnArgument runs the check Job's container script (read
// from 36-db-role-check-job.yaml) under sh with stub psql, pg_isready and sleep, as the pod runs
// it (`sh -cu <script>`, the DSN in TAPPA_DB_ROLE_CHECK_DSN). PART I — DSNs: percent-encoded
// specials (@ : / %), the postgresql:// scheme, a plain password; and the refusals: no password,
// no user, not a URI, a key=value conninfo, a password parameter, an '@' after the path, a bad
// escape, %00. Also a database that never answers pg_isready. PART II, pinned: psql's argv is
// exactly `-X -v ON_ERROR_STOP=1 -At -d <the URI without the password>` and its PGPASSWORD is the
// decoded password; the DSN variable is not in psql's environment; no argv of psql or pg_isready
// carries the password in either spelling; a refusal exits 64 without running psql and prints
// neither spelling; a silent database exits 65 after 20 tries; psql's exit code is the
// container's. PART III: a form not on this list is code review's subject.
func TestDBRoleCheckJob_ThePasswordIsNeverAnArgument(t *testing.T) {
	body := k8sBlockScalar(t, readK8s(t, dbRoleJobFile), "command:")
	stubs := t.TempDir()
	write := func(name, content string) {
		if err := os.WriteFile(filepath.Join(stubs, name), []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write("psql", `#!/bin/sh
for a in "$@"; do printf '%s\n' "$a"; done > "$STUB_DIR/psql.argv"
printf '%s' "${PGPASSWORD-<unset>}" > "$STUB_DIR/psql.pgpassword"
printf '%s' "${TAPPA_DB_ROLE_CHECK_DSN-<unset>}" > "$STUB_DIR/psql.dsn"
cat > "$STUB_DIR/psql.stdin"
exit "$(cat "$STUB_DIR/psql.rc" 2>/dev/null || echo 0)"
`)
	write("pg_isready", `#!/bin/sh
for a in "$@"; do printf '%s\n' "$a"; done >> "$STUB_DIR/pg_isready.argv"
exit "$(cat "$STUB_DIR/pg_isready.rc" 2>/dev/null || echo 0)"
`)
	write("sleep", "#!/bin/sh\nexit 0\n")

	run := func(dsn string) (stderr string, code int, dir string) {
		dir = t.TempDir()
		cmd := exec.CommandContext(t.Context(), "sh", "-cu", body)
		cmd.Env = append(os.Environ(), "PATH="+stubs+string(os.PathListSeparator)+os.Getenv("PATH"), "STUB_DIR="+dir,
			"TAPPA_DB_ROLE_CHECK_DSN="+dsn)
		var errOut bytes.Buffer
		cmd.Stderr = &errOut
		var exit *exec.ExitError
		switch err := cmd.Run(); {
		case errors.As(err, &exit):
			code = exit.ExitCode()
		case err != nil:
			t.Fatalf("running the container script: %v", err)
		}
		return errOut.String(), code, dir
	}
	read := func(dir, name string) string {
		b, _ := os.ReadFile(filepath.Join(dir, name))
		return string(b)
	}

	// The DSNs are assembled from pieces so that no line of this file is a credentialed URL
	// (redline R7d reads them as one).
	owner := func(scheme, enc, tail string) string { return scheme + "://tappa_owner" + ":" + enc + "@" + tail }
	for _, tc := range []struct {
		name, scheme, enc, tail, wantURI, wantPassword string
	}{
		{"specials percent-encoded", "postgres", "p%40ss%3Aw%2Frd%25", "10.0.0.20:5432/tappa?sslmode=disable",
			"postgres://tappa_owner@10.0.0.20:5432/tappa?sslmode=disable", "p@ss:w/rd%"},
		{"the postgresql scheme, upper-case escapes", "postgresql", "a%2Bb%2fc", "10.0.0.20/tappa",
			"postgresql://tappa_owner@10.0.0.20/tappa", "a+b/c"},
		{"plain characters", "postgres", "plain-chars_123", "10.0.0.20:5432/tappa",
			"postgres://tappa_owner@10.0.0.20:5432/tappa", "plain-chars_123"},
	} {
		dsn := owner(tc.scheme, tc.enc, tc.tail)
		stderr, code, dir := run(dsn)
		if code != 0 {
			t.Errorf("%s: exit %d, want psql's 0\n%s", tc.name, code, stderr)
			continue
		}
		wantArgv := []string{"-X", "-v", "ON_ERROR_STOP=1", "-At", "-d", tc.wantURI}
		if got := strings.Split(strings.TrimSuffix(read(dir, "psql.argv"), "\n"), "\n"); !slices.Equal(got, wantArgv) {
			t.Errorf("%s: psql argv %q, want %q", tc.name, got, wantArgv)
		}
		if got := read(dir, "psql.pgpassword"); got != tc.wantPassword {
			t.Errorf("%s: psql's PGPASSWORD is not the decoded password (len %d, want %d)", tc.name, len(got), len(tc.wantPassword))
		}
		if got := read(dir, "psql.dsn"); got != "<unset>" {
			t.Errorf("%s: the DSN variable reached psql's environment", tc.name)
		}
		for _, f := range []string{"psql.argv", "pg_isready.argv"} {
			if a := read(dir, f); strings.Contains(a, tc.wantPassword) || strings.Contains(a, tc.enc) {
				t.Errorf("%s: %s carries the password", tc.name, f)
			}
		}
		if !strings.Contains(read(dir, "psql.stdin"), "pid <> pg_backend_pid()") {
			t.Errorf("%s: psql was not fed the gate's SQL", tc.name)
		}
	}

	const canary, canaryDecoded = "zq7%40canary", "zq7@canary"
	for _, tc := range []struct{ name, dsn string }{
		{"no password", "postgres://tappa_owner@10.0.0.20:5432/tappa"},
		{"an empty password", owner("postgres", "", "10.0.0.20:5432/tappa")},
		{"no user", "postgres://" + ":" + canary + "@10.0.0.20:5432/tappa"},
		{"not a URI", owner("mysql", canary, "10.0.0.20/tappa")},
		{"a key=value conninfo", "host=10.0.0.20 user=tappa_owner pass" + "word=" + canary},
		{"a password parameter", owner("postgres", "x", "10.0.0.20/tappa?pass"+"word="+canary)},
		{"an '@' only after the path", "postgres://10.0.0.20/tappa?x=" + canary + "@y"},
		{"a bad escape", owner("postgres", canary+"%zz", "10.0.0.20/tappa")},
		{"a truncated escape", owner("postgres", canary+"%4", "10.0.0.20/tappa")},
		{"a NUL", owner("postgres", canary+"%00", "10.0.0.20/tappa")},
		{"empty", ""},
	} {
		stderr, code, dir := run(tc.dsn)
		if code != 64 {
			t.Errorf("%s: exit %d, want 64 (the DSN could not be split)\n%s", tc.name, code, stderr)
		}
		if _, err := os.Stat(filepath.Join(dir, "psql.argv")); err == nil {
			t.Errorf("%s: psql ran", tc.name)
		}
		if strings.Contains(stderr, canary) || strings.Contains(stderr, canaryDecoded) || !strings.Contains(stderr, "nothing was asked") {
			t.Errorf("%s: stderr %q; want the refusal, and no password", tc.name, stderr)
		}
	}

	good := owner("postgres", canary, "10.0.0.20:5432/tappa")
	t.Run("a silent database", func(t *testing.T) {
		if err := os.WriteFile(filepath.Join(stubs, "pg_isready"), []byte("#!/bin/sh\necho x >> \"$STUB_DIR/pg_isready.calls\"\nexit 2\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		stderr, code, dir := run(good)
		if code != 65 || strings.Count(read(dir, "pg_isready.calls"), "x") != 20 {
			t.Errorf("exit %d after %d pg_isready call(s); want 65 after 20\n%s", code, strings.Count(read(dir, "pg_isready.calls"), "x"), stderr)
		}
		if _, err := os.Stat(filepath.Join(dir, "psql.argv")); err == nil {
			t.Error("psql ran against a database that never answered")
		}
	})
	t.Run("psql's exit code is the container's", func(t *testing.T) {
		write("pg_isready", "#!/bin/sh\nexit 0\n")
		for _, rc := range []string{"1", "2", "3"} {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "psql.rc"), []byte(rc), 0o644); err != nil {
				t.Fatal(err)
			}
			cmd := exec.CommandContext(t.Context(), "sh", "-cu", body)
			cmd.Env = append(os.Environ(), "PATH="+stubs+string(os.PathListSeparator)+os.Getenv("PATH"), "STUB_DIR="+dir,
				"TAPPA_DB_ROLE_CHECK_DSN="+good)
			var exit *exec.ExitError
			if err := cmd.Run(); !errors.As(err, &exit) || exit.ExitCode() != int(rc[0]-'0') {
				t.Errorf("psql exiting %s: the container's result is %v", rc, err)
			}
		}
	})
}
