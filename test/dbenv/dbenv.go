// Package dbenv is how a DB test skips when one of its two database variables is empty: the
// application role's DSN or the migration role's. (This file does not spell the second one's
// name: redline R5 refuses it in every non-test file outside internal/config.)
//
// A bare `go test` on a developer's machine has no database, and there a DB test skips: that is
// a skip, not a failure. In CI the same skip is a hole. The check job sets both variables
// (.github/workflows/ci.yml), so an empty one means a step lost them, and every DB test in that
// step would go green by not running. `make test` refuses to start without them
// (require-db-env), but a CI step that runs `go test` itself is not behind that gate.
//
// Skip and Skipf fail the test where CI is set (GitHub Actions sets CI=true on every runner) and
// skip it everywhere else, with the caller's own words either way. Absent is the same for a test
// that runs its other arms without the database and only logs the arm it leaves out. All three
// are called only after the caller has seen the variable empty:
// TestDBEnv_EveryEnvSkipGoesThroughHere holds every test file to that.
//
// RetryLockWait (lockwait.go) is the other DB-test helper here: a precondition call retried while it meets a
// parallel test's lock_timeout. AppName is the one spelling of a test's name as a connection's application_name.
//
// Only test files import this package (TestDBEnv_NoProductCodeImportsIt). It imports neither
// testing nor any package of this module, so any test package can import it without a cycle.
package dbenv

import (
	"fmt"
	"os"
	"strings"
)

// TB is the part of testing.TB that Skip, Skipf and Absent use. It is declared here, not taken from
// testing, so that this package's own CONTROL can watch the calls.
type TB interface {
	Helper()
	Skip(args ...any)
	Skipf(format string, args ...any)
	Log(args ...any)
	Fatalf(format string, args ...any)
}

// inCI is the one question the package asks.
func inCI() bool { return os.Getenv("CI") != "" }

// refusal is the failure CI gets in place of the skip; why is the caller's own message.
func refusal(tb TB, why string) {
	tb.Fatalf("dbenv: CI is set and this DB test found its database variable empty, so it would have skipped silently: %s", why)
}

// Skip is tb.Skip(args...) outside CI and a failure in CI.
func Skip(tb TB, args ...any) {
	tb.Helper()
	if inCI() {
		refusal(tb, strings.TrimSuffix(fmt.Sprintln(args...), "\n"))
		return
	}
	tb.Skip(args...)
}

// Skipf is tb.Skipf(format, args...) outside CI and a failure in CI.
func Skipf(tb TB, format string, args ...any) {
	tb.Helper()
	if inCI() {
		refusal(tb, fmt.Sprintf(format, args...))
		return
	}
	tb.Skipf(format, args...)
}

// Absent is tb.Log(why) outside CI and a failure in CI. It is for a test whose arms without the
// database still run: the caller logs the arm it leaves out, then returns or goes on, and outside
// CI the test passes on what did run. In CI that pass would hide the arm, so the test fails.
func Absent(tb TB, why string) {
	tb.Helper()
	if inCI() {
		refusal(tb, why)
		return
	}
	tb.Log(why)
}

// AppName is a test's name as an application_name startup parameter: printable ASCII (any other
// byte becomes '?') and at most 63 bytes, PostgreSQL's NAMEDATALEN-1, so the server keeps it as
// sent. internal/db's owner connections and internal/handler's lock recorder both spell it so; the
// recorder reads it back from pg_stat_activity to tell test infrastructure from a product suspect
// (docs/backlog.md T329), so the two must agree byte for byte.
func AppName(testName string) string {
	b := []byte(testName)
	for i, c := range b {
		if c < 0x20 || c > 0x7e {
			b[i] = '?'
		}
	}
	if len(b) > 63 {
		b = b[:63]
	}
	return string(b)
}
