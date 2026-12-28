package workhours

// day.go -- M17-35's day modal, as the reader returns it (docs/plan/m17-ik.md M17-35; PAGES §B.8). The reader is
// internal/domain/workhours/grid's (day.go there); these are its types, beside the grid's.
//
// THE GATE IS THE GRID'S (choice 2): the caller has allowed the unit (in scope, ActWorkHours on its venue); the person
// must be one of the unit's week row set (Rows, M17-31) -- a person who is not, out of scope or not there at all is one
// answer (ErrUnknownPerson in the reader), before any other read is made.
//
// THE HOURS ARE THE SINGLE PATH'S. Day.Row is the person's grid row read by the grid's own code on the same read
// (snapshot, the branch view's live elsewhere box -- Q99 (b) -- and the Q70 bit included); the modal's "Worked" is that
// row's figure and nothing here recomputes it. The punch list is a PICTURE (parity.Display: the recorded direction
// pairs it) and carries no minutes (ADR 0052 K1).

import (
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/parity"
	"github.com/atknatk/tappa/internal/domain/workweek"
)

// DayMode is what the modal was opened from.
type DayMode uint8

const (
	// DayUnit is a day cell: the unit's punches (UnitOf), the review panel.
	DayUnit DayMode = iota + 1
	// DayElsewhere is a cell's elsewhere box: the home person's punches at other venues, no review panel.
	DayElsewhere
	// DayPerson is the person card's View (M17-36 choice 9, M17-35's old Kabul 15): no unit -- the card route's view
	// is the gate --, the person's punches at every venue, the card's day figure; a venue out of a branch reader's view
	// is a sentence (Q99 (b)). DayQuery.Unit is not read.
	DayPerson
)

// DayQuery is one day modal read: the grid's query (its Week is the day's) and the person, the day and the mode.
type DayQuery struct {
	GridQuery
	EmployeeID uuid.UUID
	Day        workweek.Date
	Mode       DayMode
}

// Approval is a listed punch's approval tag (PAGES §B.8.7): a manual record always carries one, a device record only
// when it is a flag.
type Approval uint8

const (
	// NoApproval is an ok device record: no tag.
	NoApproval Approval = iota
	// Pending is a flag awaiting its decision (listed, never counted).
	Pending
	// Approved is an approved flag, or an ok manual record.
	Approved
	// Rejected is a refused flag: listed, faint, never counted (FD-10).
	Rejected
)

// DayPunch is one side of a display row.
type DayPunch struct {
	ID uuid.UUID
	At time.Time
	// Direction is the recorded direction (transactions.type) -- the column the side stands in.
	Direction parity.Direction
	// VenueID is the punch's venue (its own, or the site's on a holding row); VenueName its name, "" unknown.
	VenueID   uuid.UUID
	VenueName string
	// Partner: a holding peer's venue (K-39 -- no evidence is drawn; no void).
	Partner bool
	// Manual is channel 'manual'; Channel the record's channel word.
	Manual  bool
	Channel string
	Class   parity.Class
	// Approval is the tag the side draws.
	Approval Approval
	// Warnings are the punch's review warnings (unit mode only; the engine's, never recomputed).
	Warnings []parity.Warning
}

// DayRow is one display row: a check-in, a check-out, both, or a punch without a direction on its own.
type DayRow struct {
	In, Out, Undirected *DayPunch
}

// DayVenue is an elsewhere venue a branch reader does not see (Q99 (b)): no list, the sentence with its name and the
// person's minutes there.
type DayVenue struct {
	Name    string
	Minutes int64
}

// DayShift is one live planned slice of the person on the day, at any unit (choice 8).
type DayShift struct {
	// Start and End are the slice's wall clocks (minutes from midnight; End 1440 for a 00:00 end) on Date.
	Start, End int
	Unit       string
	// From and Until are the slice's instants in the business's zone (an overnight slice ends the next day).
	From, Until time.Time
}

// DaySuggestion is a suggested check-in (choice 12; SuggestCheckIns over the day's display rows and slices).
type DaySuggestion struct {
	// Row is the display row's index.
	Row int
	// At is the suggested instant: the work day's start + the suggestion's minutes.
	At time.Time
	// VenueID is where the check-in would be written: the check-out's venue, else the modal's scope venue.
	VenueID uuid.UUID
}

// Day is the modal's read.
type Day struct {
	Date workweek.Date
	Mode DayMode
	Zone *time.Location
	// Start and End are the work day's window [H(D), H(D+1)) from M17-28's resolver (the single path's cutoffs);
	// Window false: a cutoff of the two did not resolve (no window is guessed). Cutoff is H(D) as a wall clock.
	Start, End time.Time
	Window     bool
	Cutoff     time.Duration
	// Row is the person's grid row (the one-row read): the footer's "Worked" and the refreshed grid row.
	Row Row
	// Overtime is whether that read read the row's Fixed and Overtime (the grid's own state): the refreshed row draws
	// the two cells when the page does, so the row keeps its columns.
	Overtime OvertimeState
	// Planned is whether that read read the row's Planned and Difference (Grid.Planned).
	Planned bool
	// Position is the person's position, "" none.
	Position string
	// Locked is the lock the modal obeys: the person's HOME unit's that week, the page's when they have no home unit.
	Locked bool
	// PageLock is the unit-week's own lock.
	PageLock Lock
	// Rows are the display rows (parity.Display over the listed punches, the engine's order).
	Rows []DayRow
	// Warnings are the day's review warnings (unit mode: the unit's run); LeaveOnPunchedDay is Q70's bit, in view only.
	Warnings          []parity.Warning
	LeaveOnPunchedDay bool
	// Worked is the footer's figure: the row's day cell (unit mode) or its elsewhere day (elsewhere mode).
	Worked int64
	// ElsewhereVenues are the elsewhere mode's other venues of the day, by name; ScopedTo names the one venue the list
	// is scoped to ("" when several -- the list is unscoped).
	ElsewhereVenues []string
	ScopedTo        string
	// Hidden is the elsewhere venues a branch reader is told about in a sentence instead of a list (Q99 (b)).
	Hidden []DayVenue
	// Shifts are the person's live planned slices on the day, every unit.
	Shifts []DayShift
	// Suggestions are the suggested check-ins; the caller draws one only for a reader with the add right on its venue
	// and an unlocked day.
	Suggestions []DaySuggestion
	// TooMany: the read passed the row cap -- no list and no figure.
	TooMany bool
}
