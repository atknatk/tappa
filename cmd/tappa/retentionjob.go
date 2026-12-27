package main

// retentionjob.go -- Q13 S7's automatic job (U6 (b), option A; coordinator 2026-12-27). Once a day, for each business
// an operator named in TAPPA_RETENTION_AUTO_TENANTS, the archived people past TAPPA_RETENTION_DAYS who are not linked
// to a panel sign-in are anonymised in batches (tenant.Staff.RetentionJobBatch: one transaction and one summary row of
// counts per batch, no actor). It starts only when BOTH keys are set (config.RetentionJob); either one empty and
// nothing starts. Every replica runs it: the batch's SKIP LOCKED and its predicate keep two replicas from taking one
// person twice. The log carries a business's position in the list and counts, never an id or a name.

import (
	"context"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/domain/tenant"
)

// retentionJobPeriod is how often the job runs: once a day, and once at start-up.
const retentionJobPeriod = 24 * time.Hour

// retentionJobMaxBatches bounds one run for one business: at most this many batches of tenant.RetentionBatch people.
// The rest wait for the next day's run.
const retentionJobMaxBatches = 50

// retentionJobber is the domain's batch, as the job uses it.
type retentionJobber interface {
	RetentionJobBatch(ctx context.Context, tenantID uuid.UUID, afterDays int, placeholder string) (tenant.RetentionJobDone, error)
}

// startRetentionJob starts the daily job when config.RetentionJob says both keys are set, and reports whether it did.
func startRetentionJob(ctx context.Context, cfg *config.Config, s retentionJobber, placeholder string, log *slog.Logger) bool {
	days, tenants, on := config.RetentionJob(cfg.Retention, cfg.RetentionAuto)
	if !on {
		return false
	}
	go runRetentionJobEvery(ctx, s, tenants, days, placeholder, retentionJobPeriod, log)
	return true
}

// runRetentionJobEvery runs the job now and then every period, for the life of ctx.
func runRetentionJobEvery(ctx context.Context, s retentionJobber, tenants []uuid.UUID, days int, placeholder string,
	period time.Duration, log *slog.Logger) {
	runRetentionJob(ctx, s, tenants, days, placeholder, log)
	t := time.NewTicker(period)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			runRetentionJob(ctx, s, tenants, days, placeholder, log)
		}
	}
}

// runRetentionJob is one run: each business in turn, batch after batch until a batch comes back short of a full one
// (nothing more it may take now) or the run's bound for that business is reached. A failed batch ends that business's
// run and the next business goes on.
func runRetentionJob(ctx context.Context, s retentionJobber, tenants []uuid.UUID, days int, placeholder string, log *slog.Logger) {
	for i, id := range tenants {
		entry := i + 1
		for batch := 1; batch <= retentionJobMaxBatches; batch++ {
			if ctx.Err() != nil {
				return
			}
			done, err := s.RetentionJobBatch(ctx, id, days, placeholder)
			if err != nil {
				if ctx.Err() == nil {
					log.ErrorContext(ctx, "retention job: a batch failed", "entry", entry, "batch", batch, "err", err)
				}
				break
			}
			if done.Anonymised > 0 {
				log.InfoContext(ctx, "retention job: batch anonymised", "entry", entry, "batch", batch,
					"anonymised", done.Anonymised, "remaining", done.Remaining, "linked_left_out", done.LinkedLeftOut,
					"undated_left_out", done.Undated)
			}
			if done.Anonymised < tenant.RetentionBatch {
				break
			}
		}
	}
}
