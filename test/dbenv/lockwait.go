package dbenv

import (
	"errors"
	"strings"
	"time"
)

// LockTB is the part of testing.TB that RetryLockWait uses. Like TB it is declared here, not taken from testing, so
// that this package's own CONTROL can watch the calls.
type LockTB interface {
	Helper()
	Logf(format string, args ...any)
	Fatalf(format string, args ...any)
}

// lockTimeoutText is what a lock_timeout leaves in an error's text. RetryLockWait matches TEXT, not
// errors.As(*pgconn.PgError): the scope read keeps its cause as text on purpose (internal/adminauth/scope.go,
// scopeUnavailable: a wrapped pgx.ErrNoRows would let a caller read a 503 as "signed out"), so the code is not in
// the chain, only in the words.
const lockTimeoutText = "(SQLSTATE 55P03)"

const (
	lockWaitDeadline = 60 * time.Second
	lockWaitPause    = 250 * time.Millisecond
)

// RetryLockWait runs a test's PRECONDITION call and retries it while it fails on a lock_timeout, for at most 60 s.
//
// Why: the DB tests share one database across packages, and internal/db's Down tests hold ACCESS EXCLUSIVE on
// tables a precondition reads (lockForDowns, until their transaction ends). A week lock bounds every statement after
// its unit key at 5 s (worklock's BoundLockTimeout), so its scope read of admin_users can run out behind such a test
// and the precondition fails with nothing wrong in the code under test (CI 51872618808). A failed attempt is rolled
// back, so a retry writes nothing twice.
//
// Only a lock_timeout's text is retried; any other error fails the test at once ("what: err"), as the bare call
// did. never is an error that must not be retried even if its text carried the code (a week lock's ErrUnitBusy:
// that is the test's own key, and it stays red). Never wrap a call whose refusal is what the test checks.
//
// It returns how many times the call was retried (0: the first attempt went through). A test that asserts the wrapped
// call's own success path logs a non-zero count, so a lock timeout of the code under test is seen, not only absorbed.
func RetryLockWait(tb LockTB, what string, never error, call func() error) (retries int) {
	tb.Helper()
	return retryLockWait(tb, what, never, call, lockWaitDeadline, lockWaitPause, time.Now, time.Sleep)
}

// retryLockWait is RetryLockWait with its deadline, pause and clock as arguments: the CONTROL runs it on a fake clock,
// so its deadline arm counts attempts exactly and no scheduler delay can change them.
func retryLockWait(tb LockTB, what string, never error, call func() error, deadline, pause time.Duration, now func() time.Time, sleep func(time.Duration)) (retries int) {
	tb.Helper()
	end := now().Add(deadline)
	for attempt := 1; ; attempt++ {
		err := call()
		if err == nil {
			return attempt - 1
		}
		if (never != nil && errors.Is(err, never)) || !strings.Contains(err.Error(), lockTimeoutText) {
			tb.Fatalf("%s: %v", what, err)
			return attempt - 1
		}
		if !now().Add(pause).Before(end) {
			tb.Fatalf("%s: still a lock timeout after %d attempt(s) in %v: %v", what, attempt, deadline, err)
			return attempt - 1
		}
		tb.Logf("%s: attempt %d met a lock timeout (a parallel test's lock, most likely); retrying: %v", what, attempt, err)
		sleep(pause)
	}
}
