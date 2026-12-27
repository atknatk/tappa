package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/domain/tenant"
)

// fakeJobber answers each business's run from a table; a business not in it took nobody.
type fakeJobber struct {
	mu    sync.Mutex
	runs  map[uuid.UUID]fakeRun
	calls []uuid.UUID
	seen  []string
}

type fakeRun struct {
	run tenant.RetentionJobRun
	err error
}

func (f *fakeJobber) RetentionJobBusiness(_ context.Context, id uuid.UUID, days int, _ string, entry, maxBatches int) (tenant.RetentionJobRun, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, id)
	f.seen = append(f.seen, fmt.Sprintf("days=%d entry=%d max=%d", days, entry, maxBatches))
	r := f.runs[id]
	return r.run, r.err
}

func retentionCfg(t *testing.T, days, list string) *config.Config {
	t.Helper()
	r, err := config.ParseRetentionDays(days)
	if err != nil {
		t.Fatal(err)
	}
	a, err := config.ParseRetentionAutoTenants(list)
	if err != nil {
		t.Fatal(err)
	}
	return &config.Config{Retention: r, RetentionAuto: a}
}

// TestStartRetentionJob_OffWhenEitherKeyIsEmpty (Q13 S7, U6 (b)): with either key empty nothing starts and the domain
// is never called; with both set the job starts.
func TestStartRetentionJob_OffWhenEitherKeyIsEmpty(t *testing.T) {
	id := uuid.NewString()
	for _, tc := range []struct {
		name, days, list string
		on               bool
	}{
		{"neither", "", "", false},
		{"the period alone", "30", "", false},
		{"the list alone", "", id, false},
		{"both", "30", id, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeJobber{}
			ctx, cancel := context.WithCancel(context.Background())
			// Cancelled before the start: the "on" row's goroutine returns before it calls anything.
			cancel()
			if got := startRetentionJob(ctx, retentionCfg(t, tc.days, tc.list), f, "Anonymised person", slog.Default()); got != tc.on {
				t.Fatalf("startRetentionJob = %v, want %v", got, tc.on)
			}
			if !tc.on {
				f.mu.Lock()
				defer f.mu.Unlock()
				if len(f.calls) != 0 {
					t.Fatalf("the job was off and the domain was called %d time(s)", len(f.calls))
				}
			}
		})
	}
}

// TestRunRetentionJob_AFailureGoesOnAndTheLogNamesNoIdAndNoErrorText: every business is run once, in list order, with
// its position and the run's batch bound; a failing business (a database error whose detail quotes a value) is logged
// by its position and its SQLSTATE class only, and the next business goes on; a suspended one is logged as skipped; the
// run's last line holds counts only.
func TestRunRetentionJob_AFailureGoesOnAndTheLogNamesNoIdAndNoErrorText(t *testing.T) {
	a, b, c, d := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	poison := fmt.Errorf("tenant: retention job: %w", &pgconn.PgError{Code: "23514", Message: "check failed",
		Detail: "Failing row contains (poison-value@iso.example)."})
	f := &fakeJobber{runs: map[uuid.UUID]fakeRun{
		a: {run: tenant.RetentionJobRun{Batches: 3, Anonymised: 230, Remaining: 1, LinkedLeftOut: 1}},
		b: {run: tenant.RetentionJobRun{Batches: 2, Anonymised: 150}, err: poison},
		// Suspended during its run, after one batch already committed.
		c: {run: tenant.RetentionJobRun{Suspended: true, Batches: 1, Anonymised: 100}},
	}}
	var buf bytes.Buffer
	runRetentionJob(context.Background(), f, []uuid.UUID{a, b, c, d}, 30, "Anonymised person", slog.New(slog.NewJSONHandler(&buf, nil)))
	if len(f.calls) != 4 || f.calls[0] != a || f.calls[1] != b || f.calls[2] != c || f.calls[3] != d {
		t.Fatalf("the run called %v, want each business once in list order", f.calls)
	}
	for i, s := range f.seen {
		if want := fmt.Sprintf("days=30 entry=%d max=%d", i+1, tenant.RetentionJobMaxBatches); s != want {
			t.Errorf("call %d was %q, want %q", i+1, s, want)
		}
	}
	out := buf.String()
	for _, id := range []uuid.UUID{a, b, c, d} {
		if strings.Contains(out, id.String()) {
			t.Errorf("the log names a business id: %s", out)
		}
	}
	for _, leak := range []string{"poison-value", "Failing row", "check failed"} {
		if strings.Contains(out, leak) {
			t.Errorf("the log carries the error's text (%q): %s", leak, out)
		}
	}
	for _, want := range []string{`"entry":2`, `"class":"sqlstate_23514"`, "business suspended, skipped", `"entry":3`,
		`"batches_done":1,"anonymised":100`, `"businesses":4`, `"anonymised":480`, `"suspended_skipped":1`, `"failed":1`} {
		if !strings.Contains(out, want) {
			t.Errorf("the log does not carry %s: %s", want, out)
		}
	}
}

// TestRetentionJob_TheRunBoundIsFiftyBatches pins the bound the coordinator's design named (2026-12-27): at most 50
// batches of 100 people per business per run.
func TestRetentionJob_TheRunBoundIsFiftyBatches(t *testing.T) {
	if tenant.RetentionJobMaxBatches != 50 || tenant.RetentionBatch != 100 {
		t.Fatalf("the run bound is %d batches of %d; want 50 of 100", tenant.RetentionJobMaxBatches, tenant.RetentionBatch)
	}
}

// TestRetentionFailureClass: the closed classes.
func TestRetentionFailureClass(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{fmt.Errorf("x: %w", tenant.ErrRetentionZone), "zone"},
		{tenant.ErrRetentionPeriod, "period"},
		{tenant.ErrAnonymisePlaceholder, "placeholder"},
		{context.Canceled, "cancelled"},
		{fmt.Errorf("x: %w", &pgconn.PgError{Code: "40P01"}), "sqlstate_40P01"},
		{errors.New("anything else"), "other"},
	} {
		if got := retentionFailureClass(tc.err); got != tc.want {
			t.Errorf("%v: %q, want %q", tc.err, got, tc.want)
		}
	}
}
