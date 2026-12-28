// Package retention counts what a retention period WOULD reach (M16-63, Q13's preparation). It counts and does nothing
// else: no statement it can reach deletes, anonymises or writes, and no constant in it names a period.
//
// WHY A COUNT AND NOT THE JOB. Q13's legal round has not answered: how long each class of data is kept after a person
// leaves is not decided (docs/plan/open-questions.md Q13), so an erasure written today would be this repository
// inventing a legal claim. What can be built before the answer is the measurement: for a day count the caller chooses,
// how many people and rows a period of that length would reach in one business. The figures go to the log (counts
// only, never a person, a name or a personal value -- CLAUDE.md §7, ADR 0052 K6) and to nobody else.
//
// THE NO-WRITE SHAPE, and what proves it (the card's words, measured by this package's tests):
//   - every read runs in readOnlyTenant: db.WithTenant, whose first statement after the tenant context makes the
//     transaction read-only (store MarkRetentionReadOnly); a write after it is refused with 25006 (the DB test hands
//     readOnlyTenant a write);
//   - the package calls two store methods, both SELECTs of db/queries/retention.sql, and no Query, QueryRow or Exec of
//     its own; its string literals carry no write verb; its imports are a closed list (the source scan, each rule with a
//     planted control).
//
// THE SWITCH is per business and off by default: Switch.Tenants is the list, an empty list is none, and Run counts that
// list alone -- it never enumerates businesses. The switch's source (a config key), a schedule and the wiring in
// cmd/tappa are not in this card (Q13's card B).
//
// UNDATED ARCHIVES are counted apart, never dated: termination_date came in 00124 with no backfill and 00137 stamps it
// only on later transitions, so everyone archived before 00137 has none. How they are handled is the erasure card's
// decision (M16-61; Q13's card A for a person).
package retention

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/store"
)

// Database is the one thing the package needs from the data layer: a transaction in one business's context.
type Database interface {
	WithTenant(ctx context.Context, tenantID uuid.UUID, fn db.TxFunc) error
}

// Switch names the businesses whose counts run. An empty list is none: the default is off.
type Switch interface {
	Tenants() []uuid.UUID
}

// Counts are one business's five figures (the M16-63 card's definition; db/queries/retention.sql).
type Counts struct {
	// LeftPeople are the deactivated people whose termination_date is before the cutoff.
	LeftPeople int64
	// UndatedArchived are the deactivated people with no termination_date (archived before 00137). They are not in
	// LeftPeople and the figures below do not reach them.
	UndatedArchived int64
	// PersonalRows are the left people's personal-details rows that hold at least one value.
	PersonalRows int64
	// LeaveRecords are the left people's leave records; LeaveSteps are those records' steps.
	LeaveRecords int64
	LeaveSteps   int64
}

// maxAfterDays is the longest period counted: a hundred years, deploy/README.md's dry-run block's ceiling. Past it a
// count says nothing a hundred years does not, and a large enough count would move the cutoff out of the date range
// (22008). It is the retention switch's ceiling (TAPPA_RETENTION_DAYS, Q13 S1), taken from internal/config so the
// switch and the count are one figure; config owns it because internal/db imports config and this package imports db.
// A ceiling, not a period: no constant here names a period (package doc).
const maxAfterDays = config.RetentionDaysMax

var (
	// ErrNegativeDays: a period is never negative.
	ErrNegativeDays = errors.New("retention: the day count is negative")
	// ErrTooManyDays: the day count is past maxAfterDays.
	ErrTooManyDays = errors.New("retention: the day count is above 36500")
	// ErrNoClock: the clock is the caller's argument and a zero time is no clock.
	ErrNoClock = errors.New("retention: no clock")
	// ErrNoBusiness: the business's row is not visible in its own context (or the id is the nil id).
	ErrNoBusiness = errors.New("retention: no such business")
	// ErrCountFailed: Run's error for a business whose count failed for any other reason. The cause is not wrapped:
	// a database error's text is not Run's to hand on (CLAUDE.md §7); its class is in Run's log line.
	ErrCountFailed = errors.New("retention: a business could not be counted")
)

// Counter counts one business at a time; Run counts the switch's list.
type Counter struct {
	data Database
	sw   Switch
	log  *slog.Logger
}

// NewCounter wires the counter. Every dependency is required.
func NewCounter(data Database, sw Switch, log *slog.Logger) (*Counter, error) {
	if data == nil || sw == nil || log == nil {
		return nil, errors.New("retention: NewCounter needs a database, a switch and a logger")
	}
	return &Counter{data: data, sw: sw, log: log}, nil
}

// Count is one business's five figures for a period of afterDays days, its cutoff the date of now in the business's
// zone minus afterDays. now and afterDays are the caller's: nothing here decides a period.
func (c *Counter) Count(ctx context.Context, tenant uuid.UUID, now time.Time, afterDays int) (Counts, error) {
	switch {
	case afterDays < 0:
		return Counts{}, ErrNegativeDays
	case afterDays > maxAfterDays:
		return Counts{}, ErrTooManyDays
	case now.IsZero():
		return Counts{}, ErrNoClock
	case tenant == uuid.Nil:
		return Counts{}, ErrNoBusiness
	}
	var out Counts
	err := readOnlyTenant(ctx, c.data, tenant, func(ctx context.Context, tx pgx.Tx) error {
		row, err := store.New(tx).CountRetentionReach(ctx, store.CountRetentionReachParams{
			TenantID:  tenant,
			Now:       now,
			AfterDays: int32(afterDays),
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNoBusiness
		}
		if err != nil {
			return fmt.Errorf("retention: count: %w", err)
		}
		out = Counts{
			LeftPeople:      row.LeftPeople,
			UndatedArchived: row.UndatedArchived,
			PersonalRows:    row.PersonalRows,
			LeaveRecords:    row.LeaveRecords,
			LeaveSteps:      row.LeaveSteps,
		}
		return nil
	})
	if err != nil {
		return Counts{}, err
	}
	return out, nil
}

// Run counts every business on the switch and logs one line each: the business's id, the day count and the five
// figures -- never a person's id, a name or a personal value. A business whose count fails is logged by its id and
// the error's class alone, and the others still run; the errors come back joined, each naming the business and
// wrapping a package error or a context error -- never a database error's text (runError).
func (c *Counter) Run(ctx context.Context, now time.Time, afterDays int) error {
	var errs []error
	for _, tenant := range c.sw.Tenants() {
		n, err := c.Count(ctx, tenant, now, afterDays)
		if err != nil {
			c.log.Warn("retention dry run: a business could not be counted", "tenant_id", tenant,
				"after_days", afterDays, "error_class", errorClass(err))
			errs = append(errs, runError(tenant, err))
			continue
		}
		c.log.Info("retention dry run counted a business", "tenant_id", tenant, "after_days", afterDays,
			"left_people", n.LeftPeople, "undated_archived", n.UndatedArchived, "personal_rows", n.PersonalRows,
			"leave_records", n.LeaveRecords, "leave_steps", n.LeaveSteps)
	}
	return errors.Join(errs...)
}

// runError is Run's error for one business: its id and the cause when the cause is the package's own or the context's,
// ErrCountFailed otherwise.
func runError(tenant uuid.UUID, err error) error {
	for _, known := range []error{ErrNegativeDays, ErrTooManyDays, ErrNoClock, ErrNoBusiness, context.Canceled, context.DeadlineExceeded} {
		if errors.Is(err, known) {
			return fmt.Errorf("retention: business %s: %w", tenant, known)
		}
	}
	return fmt.Errorf("retention: business %s: %w", tenant, ErrCountFailed)
}

// errorClass is a closed word for the log: the package's own errors by name, everything else "database".
func errorClass(err error) string {
	switch {
	case errors.Is(err, ErrNegativeDays), errors.Is(err, ErrTooManyDays):
		return "day_count"
	case errors.Is(err, ErrNoClock):
		return "clock"
	case errors.Is(err, ErrNoBusiness):
		return "no_business"
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return "cancelled"
	default:
		return "database"
	}
}

// readOnlyTenant is the package's one transaction: db.WithTenant, its first statement after the tenant context turning
// the transaction read-only, then fn. Every read of the package goes through here (the source scan holds that: this is the one
// WithTenant call), so every read runs where a write is refused with 25006.
func readOnlyTenant(ctx context.Context, data Database, tenant uuid.UUID, fn db.TxFunc) error {
	return data.WithTenant(ctx, tenant, func(ctx context.Context, tx pgx.Tx) error {
		if err := store.New(tx).MarkRetentionReadOnly(ctx); err != nil {
			return fmt.Errorf("retention: read-only: %w", err)
		}
		return fn(ctx, tx)
	})
}
