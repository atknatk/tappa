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
// A lock timeout that never clears fails with the last error once the deadline is spent.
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

	tests := []struct {
		name      string
		errs      []error // the call's answers in turn; nil once they run out
		never     error
		deadline  time.Duration
		wantCalls int
		wantLogs  int
		wantFail  string // "" = no failure
	}{
		{"a lock timeout is retried, then the call goes through", []error{timeout, timeout}, busy, time.Minute, 3, 2, ""},
		{"no error is one call", nil, busy, time.Minute, 1, 0, ""},
		{"the unit-busy sentinel is not retried", []error{busy}, busy, time.Minute, 1, 0, "premise: someone is locking this week"},
		{"the unit-busy sentinel is not retried even with the code in its text",
			[]error{fmt.Errorf("%w %s", busy, lockTimeoutText)}, busy, time.Minute, 1, 0, "premise: someone is locking this week (SQLSTATE 55P03)"},
		{"another error is not retried", []error{errors.New("worklock: read the unit: boom")}, busy, time.Minute, 1, 0, "premise: worklock: read the unit: boom"},
		{"another SQLSTATE is not retried", []error{&pgconn.PgError{Severity: "ERROR", Message: "deadlock detected", Code: "40P01"}}, busy, time.Minute, 1, 0, "premise: ERROR: deadlock detected (SQLSTATE 40P01)"},
		{"a lock timeout that never clears fails with the last error", []error{timeout, timeout, timeout, timeout, timeout, timeout, timeout, timeout, timeout, timeout},
			busy, 30 * time.Millisecond, -1, -1, "still a lock timeout after"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := &lockRecorder{}
			calls := 0
			retryLockWait(r, "premise", tc.never, func() error {
				calls++
				if calls <= len(tc.errs) {
					return tc.errs[calls-1]
				}
				return nil
			}, tc.deadline, 10*time.Millisecond)
			if tc.wantCalls >= 0 && calls != tc.wantCalls {
				t.Errorf("%d calls, want %d", calls, tc.wantCalls)
			}
			if tc.wantLogs >= 0 && len(r.logs) != tc.wantLogs {
				t.Errorf("%d retry logs %q, want %d", len(r.logs), r.logs, tc.wantLogs)
			}
			switch {
			case tc.wantFail == "" && len(r.failed) != 0:
				t.Errorf("failed with %q, want no failure", r.failed)
			case tc.wantFail != "" && (len(r.failed) != 1 || !strings.Contains(r.failed[0], tc.wantFail)):
				t.Errorf("failures %q, want one carrying %q", r.failed, tc.wantFail)
			}
			if tc.wantCalls < 0 {
				// The deadline arm: it retried at least once, stopped before the answers ran out, and named the last error.
				if calls < 2 || calls >= len(tc.errs) || len(r.logs) != calls-1 || len(r.failed) != 1 || !strings.Contains(r.failed[0], lockTimeoutText) {
					t.Errorf("deadline arm: %d calls, %d logs, failures %q", calls, len(r.logs), r.failed)
				}
			}
		})
	}
}
