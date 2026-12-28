package dbenv

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// lockRecorder is a LockTB that keeps what it was asked to do instead of doing it.
type lockRecorder struct {
	logs   []string
	failed []string
}

func (r *lockRecorder) Helper() {}
func (r *lockRecorder) Logf(format string, args ...any) {
	r.logs = append(r.logs, fmt.Sprintf(format, args...))
}
func (r *lockRecorder) Fatalf(format string, args ...any) {
	r.failed = append(r.failed, fmt.Sprintf(format, args...))
}

// TestDBEnv_RetryLockWaitRetriesOnlyALockTimeout is RetryLockWait's CONTROL. The lock timeout is a real pgconn.PgError's
// text, carried as text the way the scope read carries it (fmt "%w (%v)" around its own sentinel): retried, then the
// call goes through. A unit-busy sentinel is not retried, even when its text carries the code too; nor is another error.
// A lock timeout that never clears fails with the last error once the deadline is spent. The helper runs on a fake
// clock here (no sleep, no scheduler in the counts).
func TestDBEnv_RetryLockWaitRetriesOnlyALockTimeout(t *testing.T) {
	scope := errors.New("adminauth: the membership's scope could not be read")
	timeout := fmt.Errorf("worklock: read the writer: %w", fmt.Errorf("%w (%v)", scope,
		fmt.Errorf("adminauth: read scope: %w", &pgconn.PgError{Severity: "ERROR", Message: "canceling statement due to lock timeout", Code: "55P03"})))
	if !strings.Contains(timeout.Error(), lockTimeoutText) {
		t.Fatalf("PREMISE: the synthetic lock timeout %q does not carry %q", timeout, lockTimeoutText)
	}
	var asPg *pgconn.PgError
	if errors.As(timeout, &asPg) {
		t.Fatal("PREMISE: the synthetic lock timeout keeps the PgError in the chain; the scope read's does not")
	}
	busy := errors.New("someone is locking this week")
	// foreverCeiling bounds the "never clears" answer: past it the call goes through. The real deadline stops at call 3,
	// far below; a mutant without the deadline then ends at call foreverCeiling+1 with no failure, and wantCalls names
	// it at once instead of the package timeout (10 min) catching an endless loop.
	const foreverCeiling = 100

	tests := []struct {
		name      string
		errs      []error // the call's answers in turn; nil once they run out
		forever   bool    // the call answers a numbered lock timeout every time, up to foreverCeiling calls
		wantCalls int
		wantLogs  int
		wantFail  string // "" = no failure
	}{
		{"a lock timeout is retried, then the call goes through", []error{timeout, timeout}, false, 3, 2, ""},
		{"no error is one call", nil, false, 1, 0, ""},
		{"the unit-busy sentinel is not retried", []error{busy}, false, 1, 0, "premise: someone is locking this week"},
		{"the unit-busy sentinel is not retried even with the code in its text",
			[]error{fmt.Errorf("%w %s", busy, lockTimeoutText)}, false, 1, 0, "premise: someone is locking this week (SQLSTATE 55P03)"},
		{"another error is not retried", []error{errors.New("worklock: read the unit: boom")}, false, 1, 0, "premise: worklock: read the unit: boom"},
		{"another SQLSTATE is not retried", []error{&pgconn.PgError{Severity: "ERROR", Message: "deadlock detected", Code: "40P01"}}, false, 1, 0, "premise: ERROR: deadlock detected (SQLSTATE 40P01)"},
		// The deadline arm on the fake clock (30 ms deadline, 10 ms pause): attempts at 0, 10 and 20 ms; at 20 ms the next
		// pause would reach the deadline, so the third answer is the last and the failure names it.
		{"a lock timeout that never clears fails with the last error", nil, true, 3, 2, "still a lock timeout after 3 attempt(s) in 30ms: attempt 3: "},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := &lockRecorder{}
			clock := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
			calls := 0
			retries := retryLockWait(r, "premise", busy, func() error {
				calls++
				if tc.forever {
					if calls > foreverCeiling {
						return nil
					}
					return fmt.Errorf("attempt %d: %w", calls, timeout)
				}
				if calls <= len(tc.errs) {
					return tc.errs[calls-1]
				}
				return nil
			}, 30*time.Millisecond, 10*time.Millisecond, func() time.Time { return clock }, func(d time.Duration) { clock = clock.Add(d) })
			if calls != tc.wantCalls {
				t.Errorf("%d calls, want %d", calls, tc.wantCalls)
			}
			if retries != calls-1 {
				t.Errorf("returned %d retries after %d calls, want %d", retries, calls, calls-1)
			}
			if len(r.logs) != tc.wantLogs {
				t.Errorf("%d retry logs %q, want %d", len(r.logs), r.logs, tc.wantLogs)
			}
			switch {
			case tc.wantFail == "" && len(r.failed) != 0:
				t.Errorf("failed with %q, want no failure", r.failed)
			case tc.wantFail != "" && (len(r.failed) != 1 || !strings.Contains(r.failed[0], tc.wantFail)):
				t.Errorf("failures %q, want one carrying %q", r.failed, tc.wantFail)
			}
		})
	}
}
