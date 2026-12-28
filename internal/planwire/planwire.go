// Package planwire is the /v1 plan write's wire (M17-44b): what PUT /v1/employees/{ref}/shifts hands the shift plan's
// writer, and the closed refusals and failure classes it gets back.
//
// WHY A PACKAGE OF ITS OWN. The /v1 surface is a closed area of the day labels (Q94; internal/db's leaveNeverHere): it
// may not import internal/domain/shifts, the entry point to the label kinds, the label words and the grid. So the
// handler reaches the plan's writer through a consumer-side interface (CLAUDE.md §7) whose types live here, and the
// shifts domain translates its own errors into this package's closed forms. Nothing here names a label or leave; the
// package is a closed area itself.
//
// Pure: the standard library, uuid, workweek and shiftplan (TestPlanwire_LinksOnlyItsFourDependencies).
package planwire

import (
	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/shiftplan"
	"github.com/atknatk/tappa/internal/domain/workweek"
)

// The command's bounds (the panel's replace-day, M17-14): one to seven dates of one week, at most eight slices.
const (
	MaxDates  = 7
	MaxSlices = 8
)

// Write is one plan write: one person (by reference) at one unit (the venue by reference, the department by id, nil
// for the venue's own unit) on dates of one week; on every date the person's slices at that unit become Slices.
type Write struct {
	EmployeeRef, LocationRef string
	DepartmentID             *uuid.UUID
	Dates                    []workweek.Date
	Slices                   []shiftplan.Shift
	Act                      Act
}

// Act is who wrote through /v1 (K-23): the key's or the grant's id, the attribution's via ("api") and, for an OAuth
// grant, its client id ("" for an API key).
type Act struct {
	CredentialID  uuid.UUID
	Via, ClientID string
}

// Kind is a refusal's closed class.
type Kind int

const (
	// NotConnected: the business has no connected system (the gate's 404).
	NotConnected Kind = iota + 1
	// UnknownUnit: the venue or the department is not the business's.
	UnknownUnit
	// UnitMismatch: the department is not the venue's.
	UnitMismatch
	// WeekBegun: the week has begun, so its plan is locked.
	WeekBegun
	// SlicesOverlap: the slices sent overlap each other.
	SlicesOverlap
	// StartIsEnd: a slice starts at its end.
	StartIsEnd
	// UnknownPerson: no such person, or archived.
	UnknownPerson
	// OutsideEmployment: Date is outside the person's employment.
	OutsideEmployment
	// LeaveOnDay: the person has leave on Date.
	LeaveOnDay
	// ClashesElsewhere: a slice overlaps the person's slice at another unit on Date.
	ClashesElsewhere
)

var kindNames = map[Kind]string{
	NotConnected: "not_connected", UnknownUnit: "unknown_unit", UnitMismatch: "unit_mismatch", WeekBegun: "week_begun",
	SlicesOverlap: "slices_overlap", StartIsEnd: "start_is_end", UnknownPerson: "unknown_person",
	OutsideEmployment: "outside_employment", LeaveOnDay: "leave_on_day", ClashesElsewhere: "clashes_elsewhere",
}

// String is the kind's closed word ("unknown" outside the set).
func (k Kind) String() string {
	if n, ok := kindNames[k]; ok {
		return n
	}
	return "unknown"
}

// Refusal is the write refused; nothing was written. Date is set for OutsideEmployment, LeaveOnDay and
// ClashesElsewhere; the other unit -- its venue's reference (nil when it has none) and its department (nil for a
// venue's own unit) -- only for ClashesElsewhere. Never a name: the names are the panel's sentence.
type Refusal struct {
	Kind         Kind
	Date         workweek.Date
	VenueRef     *string
	DepartmentID *uuid.UUID
}

func (r *Refusal) Error() string { return "planwire: refused (" + r.Kind.String() + ")" }

// The failure classes: a write that could not complete on Taptime's side, each a closed word for the log.
const (
	ClassNoLeaveHalf = "no_leave_half"
	ClassNoTrail     = "no_trail"
	ClassConnection  = "connection"
	ClassInvalid     = "invalid_command"
)

// Failure is a write that could not complete, by its closed class; Err is the cause (never logged by the surface:
// only Class is).
type Failure struct {
	Class string
	Err   error
}

func (f *Failure) Error() string { return "planwire: " + f.Class + ": " + f.Err.Error() }

func (f *Failure) Unwrap() error { return f.Err }
