package workhours

import (
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
)

// THE PERSON CARD'S WORK DAYS (M17-36 choices 9-12; HR-REF §1.3.2/7). One person's business days over a range, every
// punch of theirs (no unit: the `person` mode), the same single path as the grid (ledger.ParityDays). A day in a week
// their HOME unit locked reads its minutes from that lock's snapshot (ADR 0053 §2.2); the pairs and times stay live,
// as the day modal's list does.
//
// THE VIEW (Q99 (b), choice 11): the card opens only for a person of the view (the card's own read gates first). A
// branch reader sees a day at a venue out of the view with its minutes and the venue's name, never the pair's times;
// it reads no partner venue's punch (M17-04, GRP-1 -- the grid's rule), so a partner's minutes are in no figure of a
// branch's card.
//
// TODO(M17-35, M17-36 hand-off): the table's *View* column (the day modal in its `person` mode) and the annual history's
// rejection reason (Q95 (a), choice 13 -- through leave/view.go's one definition, which M17-35 owns) land when M17-35
// does; until then the card draws neither, and the person exports carry neither.

// MaxPersonDays is the card's longest range: the unit export's (MaxExportDays), one bound for the panel's free ranges.
const MaxPersonDays = MaxExportDays

// PersonDefaultDays is the card's default range: the last 30 days, the business's today included (choice 9).
const PersonDefaultDays = 30

// PersonQuery is one person's range in a view.
type PersonQuery struct {
	TenantID, EmployeeID uuid.UUID
	Range                workweek.Range
	View                 permission.View
}

// PersonPair is one parity pair of a day as the card lists it (an expansion pair is not listed: it is 0 minutes and
// takes no punch).
type PersonPair struct {
	In, Out time.Time
	// Open is the day's odd last punch: no second time, 0 minutes.
	Open    bool
	Minutes int64
	// Masked: the day's pairs with an end at a venue out of the view, folded into this one line, last: their minutes,
	// no times, never Open (Q99 (b): name and minutes only -- not how many pairs, nor whether one is open).
	Masked bool
}

// PersonDay is one business day of the person.
type PersonDay struct {
	Date workweek.Date
	// Start is the business day's first instant (the card's "Start HH:MM"); zero on a day only the snapshot holds.
	Start time.Time
	Pairs []PersonPair
	// Minutes is the day's figure: the snapshot's in a locked week the snapshot holds the person in, else live.
	Minutes int64
	// Areas are the day's venues' names, distinct and sorted ("Elsewhere": a partner venue the holding read did not name).
	Areas []string
	// Review is the day's review warnings (the engine's); Pending its pending punches -- neither is in Minutes. A branch
	// counts only the records at venues of its view.
	Review, Pending int
	// Locked: the day's week is locked at the person's home unit and the snapshot holds them -- Minutes is the lock's.
	Locked bool
	// AfterLock: the week is locked and the snapshot does not hold the person -- drawn live, marked.
	AfterLock bool
}

// PersonDays is the person's range.
type PersonDays struct {
	Range workweek.Range
	Zone  *time.Location
	Days  []PersonDay
	// Total is the days' minutes.
	Total int64
	// Unbucketed is the punches no business day took (M17-32 choice 7): the total is incomplete.
	Unbucketed int
}
