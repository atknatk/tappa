package checkin

// weekfacts.go -- the read behind the tap engine's one step after the verdict (M17-47, ADR 0054 D6; tap.WeekLock): in
// the decision's transaction, under the person lock, in the employer's context (a holding tap's record is the
// employer's), in a SAVEPOINT.
//
// WHY A SAVEPOINT (K1, §4.6): a statement's error aborts its transaction (25P02), and the record's INSERT after it
// would fail -- the tap would be lost for a read that only ever moves ok to flag. In the savepoint a failed read rolls
// back alone, the engine's verdict stands and the record is written. The log carries the error's class only.
//
// WHAT IT DOES NOT DO: it takes no row lock and no unit key and calls no function that raises. Its plain reads can wait
// only on an ACCESS EXCLUSIVE lock on a table they read (a migration's): that wait is bounded at 5s (BoundLockTimeout,
// the previous bound put back after the read), and its 55P03 is a failed read like any other -- the savepoint rolls
// back (the bound with it), the engine's verdict stands. A lock committed after this read is the late counter's
// (M17-31), not this tap's.
//
// THE SWITCH (ADR 0052 K1's guard, internal/domain/ledger's TestParityKey_OnlyTheClosedListAsks): the tap path asks
// the parity switch here only, for this step, never for its direction; cmd/tappa hands it the week lock's own switch
// (UseWeekLockSwitch), and the sandbox's tap service the same switch from its configuration.

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/domain/tap"
	"github.com/atknatk/tappa/internal/store"
)

// weekFactsReader reads the tap's candidate weeks. Production is storeWeekFacts; a test substitutes a statement that
// fails in Postgres (a Go error alone would not abort the transaction, and the savepoint's need would go unseen).
type weekFactsReader func(ctx context.Context, q pgx.Tx, arg store.ReadPersonWeekLockedForTapParams) ([]store.ReadPersonWeekLockedForTapRow, error)

// weekSavepointOpener opens the read's savepoint in the decision's transaction. Production is beginSavepoint; a test
// substitutes one that hands back the decision's transaction itself, so the savepoint's absence is measured on the real
// path (TestCheckinDB_AFailedWeekReadKeepsTheVerdictAndTheRecord's CONTROL).
type weekSavepointOpener func(ctx context.Context, tx pgx.Tx) (pgx.Tx, error)

func beginSavepoint(ctx context.Context, tx pgx.Tx) (pgx.Tx, error) { return tx.Begin(ctx) }

func storeWeekFacts(ctx context.Context, q pgx.Tx, arg store.ReadPersonWeekLockedForTapParams) ([]store.ReadPersonWeekLockedForTapRow, error) {
	return store.New(q).ReadPersonWeekLockedForTap(ctx, arg)
}

// weekFacts is the step's facts for one tap. The parity switch off reads nothing (the step is off and, there, no week
// can be locked from the connected system). A failure anywhere answers the zero value: no step.
func (s *Service) weekFacts(ctx context.Context, tx pgx.Tx, tenantID, employeeID uuid.UUID, at time.Time) tap.WeekLock {
	if s.parity == nil || !s.parity(tenantID) {
		return tap.WeekLock{}
	}
	sp, err := s.weekSavepoint(ctx, tx)
	if err != nil {
		s.weekFactsFailed(ctx, tenantID, err)
		return tap.WeekLock{}
	}
	w, err := readWeekFacts(ctx, sp, s.weekRead, tenantID, employeeID, at)
	if err != nil {
		if rbErr := sp.Rollback(ctx); rbErr != nil {
			err = errors.Join(err, rbErr)
		}
		s.weekFactsFailed(ctx, tenantID, err)
		return tap.WeekLock{}
	}
	if err := sp.Commit(ctx); err != nil {
		s.weekFactsFailed(ctx, tenantID, err)
		return tap.WeekLock{}
	}
	return w
}

// readWeekFacts is the savepoint's work, under a bounded lock wait: the employer's connection (00166's mark), then --
// only when connected -- the candidate weeks; then the previous bound back.
func readWeekFacts(ctx context.Context, q pgx.Tx, read weekFactsReader, tenantID, employeeID uuid.UUID, at time.Time) (tap.WeekLock, error) {
	qs := store.New(q)
	bound, err := qs.BoundLockTimeout(ctx)
	if err != nil {
		return tap.WeekLock{}, fmt.Errorf("checkin: bound the week read's lock wait: %w", err)
	}
	connected, err := qs.GetTenantRMSConnected(ctx, tenantID)
	if err != nil {
		return tap.WeekLock{}, fmt.Errorf("checkin: read the connection: %w", err)
	}
	w := tap.WeekLock{Connected: connected, Parity: true}
	if connected {
		rows, err := read(ctx, q, store.ReadPersonWeekLockedForTapParams{TenantID: tenantID, At: at, EmployeeID: employeeID})
		if err != nil {
			return tap.WeekLock{}, fmt.Errorf("checkin: read the tap's weeks: %w", err)
		}
		for _, r := range rows {
			w.Weeks = append(w.Weeks, tap.LockWeek{Homed: r.Homed, Locked: r.Locked})
		}
	}
	if err := qs.RestoreLockTimeout(ctx, bound.Previous); err != nil {
		return tap.WeekLock{}, fmt.Errorf("checkin: put the lock wait's bound back: %w", err)
	}
	return w, nil
}

// weekFactsFailed logs the class of a failed read: the SQLSTATE and the constraint, never the message.
func (s *Service) weekFactsFailed(ctx context.Context, tenantID uuid.UUID, err error) {
	s.log.WarnContext(ctx, "checkin: the week lock read failed; the engine's verdict stands",
		append([]any{LogTenantID, tenantID}, pgErrorAttrs(err)...)...)
}
