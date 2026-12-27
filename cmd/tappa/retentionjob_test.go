package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/domain/tenant"
)

// fakeJobber answers each business's batches from a script, in order; past the script it answers an empty batch.
type fakeJobber struct {
	mu     sync.Mutex
	script map[uuid.UUID][]fakeBatch
	calls  []uuid.UUID
	days   []int
}

type fakeBatch struct {
	done tenant.RetentionJobDone
	err  error
}

func (f *fakeJobber) RetentionJobBatch(_ context.Context, id uuid.UUID, days int, _ string) (tenant.RetentionJobDone, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, id)
	f.days = append(f.days, days)
	s := f.script[id]
	if len(s) == 0 {
		return tenant.RetentionJobDone{}, nil
	}
	f.script[id] = s[1:]
	return s[0].done, s[0].err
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
			f := &fakeJobber{script: map[uuid.UUID][]fakeBatch{}}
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

// TestRunRetentionJob_BatchesUntilShortAndLogsNoId: a business is batched until a batch comes back short of a full
// one; a failed batch ends that business's run and the next business goes on; the log names a business by its position
// in the list and counts, never by its id.
func TestRunRetentionJob_BatchesUntilShortAndLogsNoId(t *testing.T) {
	a, b, c := uuid.New(), uuid.New(), uuid.New()
	full := tenant.RetentionJobDone{Anonymised: tenant.RetentionBatch, Remaining: 130, LinkedLeftOut: 1}
	f := &fakeJobber{script: map[uuid.UUID][]fakeBatch{
		a: {{done: full}, {done: full}, {done: tenant.RetentionJobDone{Anonymised: 30, Remaining: 1, LinkedLeftOut: 1}}},
		b: {{err: errors.New("tenant: retention job: boom")}, {done: full}},
		c: {{done: tenant.RetentionJobDone{Remaining: 2, LinkedLeftOut: 2}}},
	}}
	var buf bytes.Buffer
	runRetentionJob(context.Background(), f, []uuid.UUID{a, b, c}, 30, "Anonymised person", slog.New(slog.NewJSONHandler(&buf, nil)))
	count := map[uuid.UUID]int{}
	for _, id := range f.calls {
		count[id]++
	}
	if count[a] != 3 || count[b] != 1 || count[c] != 1 {
		t.Errorf("batches per business: a %d (want 3), b %d (want 1, then stop on the error), c %d (want 1)", count[a], count[b], count[c])
	}
	for _, d := range f.days {
		if d != 30 {
			t.Errorf("a batch was asked for a period of %d days, want 30", d)
		}
	}
	out := buf.String()
	for _, id := range []uuid.UUID{a, b, c} {
		if strings.Contains(out, id.String()) {
			t.Errorf("the log names a business id: %s", out)
		}
	}
	if !strings.Contains(out, `"entry":2`) || !strings.Contains(out, "a batch failed") {
		t.Errorf("the failed batch is not logged by its position: %s", out)
	}
	// Three anonymising batches for a, none logged for c (it took nobody).
	if n := strings.Count(out, "batch anonymised"); n != 3 {
		t.Errorf("%d batch lines, want 3: %s", n, out)
	}
}

// TestRunRetentionJob_BoundsOneBusinessesRun: a business whose batches always come back full stops at the run's bound.
func TestRunRetentionJob_BoundsOneBusinessesRun(t *testing.T) {
	a := uuid.New()
	full := tenant.RetentionJobDone{Anonymised: tenant.RetentionBatch}
	script := make([]fakeBatch, retentionJobMaxBatches+5)
	for i := range script {
		script[i] = fakeBatch{done: full}
	}
	f := &fakeJobber{script: map[uuid.UUID][]fakeBatch{a: script}}
	var buf bytes.Buffer
	runRetentionJob(context.Background(), f, []uuid.UUID{a}, 30, "Anonymised person", slog.New(slog.NewJSONHandler(&buf, nil)))
	if len(f.calls) != retentionJobMaxBatches {
		t.Errorf("%d batches, want the bound %d", len(f.calls), retentionJobMaxBatches)
	}
}
