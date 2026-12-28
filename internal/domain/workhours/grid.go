// grid.go -- M17-34's reader: one unit's ISO week of worked hours, as the Work Hours grid draws it (docs/plan/m17-ik.md
// M17-34; PAGES §B.11's fields, Faz D's subset -- no planned, contract, Fixed or Overtime figure).
//
// THE GATE AND THE PUNCH SET (choice 4, one rule M17-35 and M17-36 read too): the caller has allowed the unit
// (ActWorkHours on the unit's venue, the request's view); the rows are Rows' (M17-31), and a punch's unit is UnitOf's.
// The report's scope predicate (the punch's venue AND the person's profile venue in scope) is NOT here: it would drop a
// visitor whose profile is elsewhere and a home person's elsewhere minutes (Q99 (b)). The named widening: a branch sees
// a visitor's punches in this unit whatever their profile's branch (M17-16's precedent), and a home person's elsewhere
// minutes and venue names -- never those punches' rows.
//
// THE ARITHMETIC IS THE SINGLE PATH'S (ledger.ParityDays over M17-27's engine), never a second pairing, run twice per
// person on ONE read:
//
//	scoped  the person's punches that fall to the unit -- the unit's own parity (EW-04: a cross-branch pair is an
//	        open 0-minute pair in every scoped view, never the full set's pairs filtered by unit);
//	full    every punch of the person's widened read (home rows only) -- elsewhere(d) = full(d) − scoped(d), > 0 only.
//
// Both are widened by ±24 h on the FULL set (EW-03 (b): widening the scoped set alone gives a negative difference).
// A punch's class is the parity path's (ledger.CountableClass) and the computation its one function (ledger.ParityDays,
// M17-32 B1); the cutoff is the single path's (ledger.ParityCutoffs over M17-28's dated resolver -- the one Hours,
// Timesheet, the CSV and /v1 read, and the one Rows buckets the week by). The reader is
// internal/domain/workhours/grid: this package is below ledger (ledger's tests reach worklock, which reads Rows).
//
// LOCKED WEEK (ADR 0053 §2.2's one rule, choice 14): the minute figures are the snapshot's, read in the SAME
// transaction as the live flags (a lock between two reads would draw an opened week's figures); badges, rings, leave and
// the lock flag stay live. A person the snapshot does not hold is drawn live, marked NotInSnapshot, and is in no footer.
package workhours

import (
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
)

// GridQuery is one grid read.
type GridQuery struct {
	TenantID uuid.UUID
	Unit     tenant.Unit
	Week     workweek.Week
	// View is the request's view: the leave reader's view (Y2a: a record out of view gives no bit and no badge) and
	// the visitor's limited fields (M17-16's rule).
	View permission.View
	// CardView is the view the person card's own route reads: a row links the card only when it opens.
	CardView permission.View
	// Overtime asks for the Fixed and Overtime columns (M17-39). nil: the caller draws neither and the grid reads
	// nothing more -- the day modal, the freezer and the file read the grid without them.
	Overtime *OvertimeAsk
	// Planned asks for Planned Hours and Difference (M17-39 choice 3). false: the grid reads no plan.
	Planned bool
}

// OvertimeAsk is a grid caller's request for the Fixed and Overtime columns: the open answers only the caller holds.
type OvertimeAsk struct {
	// WeekOver and Now are when a week is over and the instant asked at (M17-38 T5; both required, the overtime
	// reader's ErrInvalid otherwise). They move only T13 (a)'s "week not over" hint: Fixed is the week's obligation
	// whether the week is over or not.
	WeekOver workweek.WeekOverRule
	Now      time.Time
}

// Cell is one business day of one row.
type Cell struct {
	Date workweek.Date
	// Minutes is the unit's parity total of the day (the scoped run; the snapshot's in a locked week).
	Minutes int64
	// Raw and Pending are the day's raw and pending punch counts in the unit (FD-10's raw set; the corner badge).
	Raw, Pending int
	// Review is the day's review warnings (the engine's two kinds) plus Q70's flag: the ring's "{n} to review".
	Review int
	// Leave is the person's leave label of the day in view, as the label's code ("" none) -- drawn when Minutes is 0;
	// LeavePending its ⏳. A code, not shifts.LabelKind: this package sits under worklock, and shifts' own tests reach
	// worklock (a locked week's plan writes), so an import of shifts here is a cycle in shifts' test build. The grid's
	// reader (the grid subpackage) converts.
	Leave        string
	LeavePending bool
	// Punched reports that the day holds a punch in the unit (Raw > 0): a day of only pending punches draws "0h 0m".
	Punched bool
}

// ElsewhereDay is one day of a home row's elsewhere box.
type ElsewhereDay struct {
	Date    workweek.Date
	Minutes int64
	// Venues are the elsewhere venues' names, distinct and sorted; a peer venue the holding read cut off is
	// "Elsewhere" (ErrHoldingSiteLocationsTruncated), its minutes still drawn.
	Venues []string
}

// Row is one person of the unit's week.
type Row struct {
	EmployeeID uuid.UUID
	Name, Code string
	// Position is "" when the person has none -- or when Limited.
	Position string
	// Visitor: the person's home unit that Monday is not this unit; HomeUnit names it ("" none).
	Visitor  bool
	HomeUnit string
	// Limited: a visitor whose home venue the view does not show -- name, code and home unit alone, no leave.
	Limited bool
	// CardInView: the person card opens for CardView (tenant.CardOpensIn over the profile venue: head office's view
	// opens a card with no profile venue too).
	CardInView bool
	// HomeLocked is the person's HOME unit's lock that week (PAGES §B.6): a visitor is not read-only because this unit
	// is locked.
	HomeLocked bool
	// NotInSnapshot: the week is locked and the snapshot does not hold the person -- drawn live, in no footer.
	NotInSnapshot bool
	Cells         [7]Cell
	// Total is the unit's minutes of the week (the snapshot's in a locked week).
	Total int64
	// Elsewhere is a home row's elsewhere days (minutes > 0 only) and their sum; never in a total.
	Elsewhere      []ElsewhereDay
	ElsewhereTotal int64
	// Unbucketed is the person's punches no business day took: their total is incomplete.
	Unbucketed int
	// Fixed and Overtime are the row's columns (M17-39 choices 1, 2), from M17-38's reader alone: Fixed is the
	// week's obligation (owed), Overtime the row's Total less Fixed on a home row and the whole Total on a visitor's,
	// signed and never netted (T13 (a)). nil is drawn "—": a visitor's Fixed, a person the engine scores no obligation
	// (GC-03: the eligibility gate), a week the person was not employed in, and a limited visitor (T14 (a) --
	// the reader is not asked for them). A grid that read neither column (Grid.Overtime) leaves every row nil.
	Fixed, Overtime *int64
	// WeekNotOver and MidWeek are T13 (a)'s hints on the Overtime cell: the engine's state of the person's week (not
	// over; employed for part of it).
	WeekNotOver, MidWeek bool
	// Planned and Difference are the row's plan columns (M17-39 choice 3): the person's planned minutes in this unit
	// (the Shifts grid's Planned Hours, from shifts.PlannedMinutes) and Total less them, signed. nil is drawn "—": no
	// plan (none, or 0), or a grid that read no plan (Grid.Planned). The plan is read only in head office's view, where
	// no visitor is limited.
	Planned, Difference *int64
	// NotComputed and PlanNotComputed: the person's week was locked before the columns were kept (T8 (a)) -- this unit's
	// snapshot row, or for a visitor their home unit's, has no figures_version (00163) for Fixed and Overtime; no planned
	// minutes (version 2, 00164) for Planned and Difference. The cells say "Not computed when the week was locked";
	// their values stay nil and never the live read (ADR 0053 §2.2), and a footer over such a row is "—" (a sum short of
	// it would not say so).
	NotComputed, PlanNotComputed bool
}

// OvertimeState is whether a grid read its Fixed and Overtime columns (M17-39).
type OvertimeState int

const (
	// OvertimeNotRead draws neither column: the caller did not ask (GridQuery.Overtime), the business has no
	// overtime reader (the reader's ErrNotAvailable -- a page without the columns, not a failed page). Every view and
	// every week is read (T6 (a), T9 (a), T7 (a)); a Phase D lock's rows say NotComputed (T8 (a)).
	OvertimeNotRead OvertimeState = iota
	// OvertimeRead draws both columns from the rows' Fixed and Overtime.
	OvertimeRead
	// OvertimeTooMany: the month's read passed the countable cap. Neither column is drawn and the page says why; the
	// grid's own minutes stand (they are the week's read, under its own cap).
	OvertimeTooMany
)

// Lock is the unit-week's lock as the grid draws it.
type Lock struct {
	Locked bool
	// At and ActorName are the newest lock event's; ActorName "" when the actor's name does not read, and
	// tenant.ConnectedSystemLabel for a lock the connected system made (M17-47 choice 7).
	At        time.Time
	ActorName string
	// Source is the lock event's source ("panel" | "api", 00176); "" when the week is not locked.
	Source string
	// Connected: the business is connected to its RMS (00166), read in the grid's transaction -- the page's presses
	// follow it (M17-47 choices 5, 6).
	Connected bool
	// Late is the late counter (FD-4): the band's count.
	Late int
}

// Grid is one unit's week.
type Grid struct {
	Unit tenant.Unit
	Week workweek.Week
	Rows []Row
	// DayTotals and Total are the footer: the rows' sums in the handler's model, never the script's (choice 16) -- a
	// NotInSnapshot row is in neither.
	DayTotals [7]int64
	Total     int64
	// Overtime is whether the two columns were read (M17-39): only OvertimeRead draws them.
	Overtime OvertimeState
	// HolidayCredit is the business's holiday credit switch as the columns' credit read found it (choice 7: the Fixed
	// Hours hint names the rule the figure follows); false unless Overtime is OvertimeRead.
	HolidayCredit bool
	// FixedTotal and OvertimeTotal are the footer of the two columns (M17-39 choice 4): the sums of the drawn
	// values, sign kept; nil when no row has one ("—").
	FixedTotal, OvertimeTotal *int64
	// Planned is whether the plan columns were read (asked, head office's view, a live week). PlannedTotal and
	// DifferenceTotal are their footer, as FixedTotal's.
	Planned                       bool
	PlannedTotal, DifferenceTotal *int64
	Lock                          Lock
	// Unbucketed is the week's punches no business day took (the page's one status line).
	Unbucketed int
	// TooMany: the read passed the row cap -- no figure is drawn, the page says why (choice 14's bound).
	TooMany bool
	// LabelsFailed: the leave read failed -- the figures stand, the page says the badges are missing.
	LabelsFailed bool
}
