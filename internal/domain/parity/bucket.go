package parity

import (
	"time"

	"github.com/atknatk/tappa/internal/domain/workweek"
)

// bucketOf is the business day of the instant at: workweek.BusinessDayAt, THE rule (M17-28 choice 6; HR-REF
// §4.3.1: the punch's own calendar day's cutoff). It is the engine's only call into the rule, so the engine
// cannot grow a second copy of it (ADR 0052 K2: the tap's direction and this bucket look at the same day).
func bucketOf(at time.Time, zone *time.Location, cutoff workweek.CutoffOf) (workweek.BusinessDay, bool) {
	return workweek.BusinessDayAt(at, zone, cutoff)
}
