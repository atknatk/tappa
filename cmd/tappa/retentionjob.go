package main

// retentionjob.go -- Q13 S7's automatic job (U6 (b), option A; coordinator 2026-12-27). Once a day, for each business
// an operator named in TAPPA_RETENTION_AUTO_TENANTS, the archived people past TAPPA_RETENTION_DAYS who are not linked
// to a panel sign-in are anonymised in batches (tenant.Staff.RetentionJobBusiness: one transaction and one summary row
// of counts per batch, no actor). It starts only when BOTH keys are set (config.RetentionJob); either one empty and
// nothing starts. A suspended business is skipped and caught up on the first run after its suspension is lifted. Every
// replica runs it: the batch's SKIP LOCKED and its predicate keep two replicas from taking one person twice. The log
// carries a business's position in the list, a closed failure class and counts -- never an id, a name or an error's
// text (a database error's detail can quote a row's values).

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/domain/tenant"
)

// retentionJobPeriod is how often the job runs: once a day, and once at start-up.
const retentionJobPeriod = 24 * time.Hour

// retentionJobber is the domain's run for one business, as the job uses it.
type retentionJobber interface {
	RetentionJobBusiness(ctx context.Context, tenantID uuid.UUID, afterDays int, placeholder string, entry,
		maxBatches int) (tenant.RetentionJobRun, error)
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

// runRetentionJob is one run: each business in turn, at most tenant.RetentionJobMaxBatches batches each. A failure ends
// that business's run and the next business goes on. 🔴 A FAILING ROW FAILS AGAIN TOMORROW: no person is skipped or
// reordered past it (the batch takes the same id order every run), so the same business logs the same class every day
// until the operator looks -- the log line is the signal, not a retry. The run ends with one line of counts.
func runRetentionJob(ctx context.Context, s retentionJobber, tenants []uuid.UUID, days int, placeholder string, log *slog.Logger) {
	var anonymised, suspended, failed int
	for i, id := range tenants {
		if ctx.Err() != nil {
			return
		}
		entry := i + 1
		run, err := s.RetentionJobBusiness(ctx, id, days, placeholder, entry, tenant.RetentionJobMaxBatches)
		anonymised += run.Anonymised
		switch {
		case err != nil:
			if ctx.Err() != nil {
				return
			}
			failed++
			log.ErrorContext(ctx, "retention job: a batch failed; the business's run ends here and the next goes on",
				"entry", entry, "class", retentionFailureClass(err), "batches_done", run.Batches,
				"anonymised", run.Anonymised)
		case run.Suspended:
			suspended++
			// A suspension during the run stops it after the batches already committed: their people are logged.
			log.InfoContext(ctx, "retention job: business suspended, skipped", "entry", entry,
				"batches_done", run.Batches, "anonymised", run.Anonymised)
		case run.Anonymised > 0:
			log.InfoContext(ctx, "retention job: business done", "entry", entry, "batches", run.Batches,
				"anonymised", run.Anonymised, "remaining", run.Remaining, "linked_left_out", run.LinkedLeftOut,
				"undated_left_out", run.Undated)
		}
	}
	log.InfoContext(ctx, "retention job: run done", "businesses", len(tenants), "anonymised", anonymised,
		"suspended_skipped", suspended, "failed", failed)
}

// retentionFailureClass is a failure's closed class: the domain's own refusals by name, a database error by its
// SQLSTATE (a code, never its message or detail), everything else "other".
func retentionFailureClass(err error) string {
	var pg *pgconn.PgError
	switch {
	case errors.Is(err, tenant.ErrRetentionZone):
		return "zone"
	case errors.Is(err, tenant.ErrRetentionPeriod):
		return "period"
	case errors.Is(err, tenant.ErrAnonymisePlaceholder):
		return "placeholder"
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return "cancelled"
	case errors.As(err, &pg):
		return "sqlstate_" + pg.Code
	}
	return "other"
}
