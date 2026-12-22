package ledger

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/domain/tap"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
)

// presenceParityGap counts how the presence readers and the parity disagree about who is open now (M17-32 choice
// 9): the chain's "inside" set and the people the parity holds open. It counts and fixes nothing; a measurable gap
// is a separate question (M17-37's shadow measurement carries production's number).
func presenceParityGap(inside, parityOpen []uuid.UUID) (insideOnly, parityOnly int) {
	in := map[uuid.UUID]bool{}
	for _, id := range inside {
		in[id] = true
	}
	open := map[uuid.UUID]bool{}
	for _, id := range parityOpen {
		open[id] = true
	}
	for id := range in {
		if !open[id] {
			insideOnly++
		}
	}
	for id := range open {
		if !in[id] {
			parityOnly++
		}
	}
	return insideOnly, parityOnly
}

// PresenceGap is one business's presenceParityGap at an instant (M17-32 B6), with the sizes of the two sets so a
// reader can tell a small gap from a small business.
type PresenceGap struct {
	Inside, ParityOpen     int
	InsideOnly, ParityOnly int
	// Truncated: the parity read hit ReportEventCap, so ParityOpen is a floor.
	Truncated bool
}

// presenceGapAt measures the gap for tenantID at now, over the whole business (no view). The two sets, each on its
// own reader's terms and the same horizon (tap.StaleOpenIn, the floor's):
//   - inside: the people GetLastOpenTransaction -- the presence readers' predicate, the floor's per person (its
//     statement says so) -- finds with an open check-in at now no older than the horizon;
//   - parity open: the people whose parity day holds an open punch recorded `in` (the Odd shapes list's
//     "checkout missing", Q74), at or after the horizon.
//
// The candidates for "inside" are the people the parity read sees in the window: a check-in inside the horizon is a
// countable record of the window, so nobody inside is missed. It reads and writes nothing else; nothing calls it on
// a request. Its one caller is MeasurePresenceGap.
func presenceGapAt(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, zone *time.Location, now time.Time) (PresenceGap, error) {
	if zone == nil {
		zone = time.UTC
	}
	since := now.Add(-tap.StaleOpenIn)
	rng := workweek.Range{From: workweek.DateIn(since, zone), Through: workweek.DateIn(now, zone)}
	body, opens, truncated, err := parityWindow(ctx, tx, tenantID, rng, zone, permission.ViewAll(), now)
	if err != nil {
		return PresenceGap{}, err
	}
	candidates := map[uuid.UUID]bool{}
	for _, p := range body.People {
		candidates[p.EmployeeID] = true
	}
	var parityOpen []uuid.UUID
	for _, o := range opens {
		candidates[o.EmployeeID] = true
		if !o.InMissing && !o.At.Before(since) && !o.At.After(now) {
			parityOpen = append(parityOpen, o.EmployeeID)
		}
	}
	q := store.New(tx)
	var inside []uuid.UUID
	for id := range candidates {
		person := id
		row, err := q.GetLastOpenTransaction(ctx, store.GetLastOpenTransactionParams{TenantID: tenantID, EmployeeID: &person, At: now})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			continue
		case err != nil:
			return PresenceGap{}, fmt.Errorf("presence gap: the last open check-in: %w", err)
		}
		if !row.OccurredAt.Before(since) {
			inside = append(inside, person)
		}
	}
	gap := PresenceGap{Truncated: truncated}
	gap.InsideOnly, gap.ParityOnly = presenceParityGap(inside, parityOpen)
	gap.Inside, gap.ParityOpen = len(inside), len(uniqueIDs(parityOpen))
	return gap, nil
}

func uniqueIDs(ids []uuid.UUID) map[uuid.UUID]bool {
	out := make(map[uuid.UUID]bool, len(ids))
	for _, id := range ids {
		out[id] = true
	}
	return out
}

// MaxPresenceGapHours bounds MeasurePresenceGap's window: eight weeks of hourly instants, the shadow measurement's
// window (M17-02's sixth measurement, M17-37).
const MaxPresenceGapHours = 8 * 7 * 24

// PresenceGapTally is presenceGapAt at hourly instants (M17-32 B6, M17-37): how many instants were measured, the
// counts summed over them, and the instant with the largest gap (InsideOnly + ParityOnly; the earliest on a tie).
type PresenceGapTally struct {
	Instants   int
	Sum, Worst PresenceGap
}

// MeasurePresenceGap runs presenceGapAt in tx at `hours` hourly instants, the last one at end: the measurement
// TestPresenceGap_MeasuredOnTheFixture logs and cmd/presencegap prints. It reads only; the caller's transaction
// carries the tenant context, and the command makes it READ ONLY. An instant whose only-count exceeds its own set
// is an error, not a number: the two counts are then not the two sets' difference.
//
// IT IS NEVER CALLED ON A REQUEST (ADR 0052, M17-32's note): TestPresenceGap_CalledOnlyByTheMeasurement scans the
// product sources for any other caller.
func MeasurePresenceGap(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, zone *time.Location, end time.Time, hours int) (PresenceGapTally, error) {
	if hours < 1 || hours > MaxPresenceGapHours {
		return PresenceGapTally{}, fmt.Errorf("presence gap: %d hourly instants; want 1..%d", hours, MaxPresenceGapHours)
	}
	var t PresenceGapTally
	for h := hours - 1; h >= 0; h-- {
		now := end.Add(-time.Duration(h) * time.Hour)
		gap, err := presenceGapAt(ctx, tx, tenantID, zone, now)
		if err != nil {
			return PresenceGapTally{}, err
		}
		if gap.InsideOnly > gap.Inside || gap.ParityOnly > gap.ParityOpen {
			return PresenceGapTally{}, fmt.Errorf("presence gap: instant %d of %d: %+v; an only-count is larger than its set", hours-h, hours, gap)
		}
		t.Instants++
		t.Sum.Inside, t.Sum.ParityOpen = t.Sum.Inside+gap.Inside, t.Sum.ParityOpen+gap.ParityOpen
		t.Sum.InsideOnly, t.Sum.ParityOnly = t.Sum.InsideOnly+gap.InsideOnly, t.Sum.ParityOnly+gap.ParityOnly
		t.Sum.Truncated = t.Sum.Truncated || gap.Truncated
		if gap.InsideOnly+gap.ParityOnly > t.Worst.InsideOnly+t.Worst.ParityOnly {
			t.Worst = gap
		}
	}
	return t, nil
}

// String is the tally as the test logs it and the command prints it: counts only -- no business, person, id or
// time (M17-02's method: only numbers leave the production boundary).
func (t PresenceGapTally) String() string {
	return fmt.Sprintf("%d hourly instants: %s; worst instant: %s", t.Instants, t.Sum, t.Worst)
}

// String is one gap's counts.
func (g PresenceGap) String() string {
	return fmt.Sprintf("inside %d, parity open %d, inside only %d, parity only %d, truncated %v",
		g.Inside, g.ParityOpen, g.InsideOnly, g.ParityOnly, g.Truncated)
}
