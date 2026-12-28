package parity

import (
	"slices"
	"time"
)

// WarningKind is a review warning's kind. The order of the constants is the output order of two warnings on
// the same instant (HR-REF §4.3.4: parity_mismatch before employee_direction).
type WarningKind uint8

const (
	// ParityMismatch is a recorded In or Out that is not the role the parity gives the punch.
	ParityMismatch WarningKind = iota + 1
	// EmployeeDirection is a punch whose direction the employee chose (direction_source = 'employee'),
	// raised whether the role agrees or the direction is missing (RW-06).
	EmployeeDirection
)

// String is the kind's wire word (PAGES §B.11's PunchReviewWarning.kind).
func (k WarningKind) String() string {
	switch k {
	case ParityMismatch:
		return "parity_mismatch"
	case EmployeeDirection:
		return "employee_direction"
	}
	return ""
}

// Warning is one review warning of a day (PAGES §B.11's PunchReviewWarning): the punch's id, instant, the role
// the parity gave it, its recorded direction and its source. It carries no name.
type Warning struct {
	Kind      WarningKind
	PunchID   [16]byte
	At        time.Time
	Role      Direction
	Direction Direction
	Source    Source
}

// warnings are one business day's review warnings, over its KEPT punches in the engine's order (HR-REF
// §4.3.4: the counted, post-filter punches with the pairing's order).
//
// THE ROLE IS THE KEPT PUNCH'S INDEX in the day: even → In, odd → Out. The expansion takes no index, so a
// cross-area switch does not shift a later role (RW-09), and a punch the expansion repeats is reported once
// (RW-08).
//
// THE WARNINGS NEVER CHANGE THE HOURS (ADR 0052 K1): they read the same kept punches pairUp reads and write
// nothing back.
//
// ORDER: the instant, then the kind (RW-07, RW-12); two punches on the same instant keep the engine's id order
// within a kind.
func warnings(kept []Punch) []Warning {
	var out []Warning
	for i, p := range kept {
		role := In
		if i%2 == 1 {
			role = Out
		}
		w := Warning{PunchID: p.ID, At: p.At, Role: role, Direction: p.Direction, Source: p.Source}
		// A RECOGNISED DIRECTION ONLY (B1): In or Out. NoDirection and any value outside the two -- a Direction
		// built by hand, not through ParseDirection -- raise no parity_mismatch, as RW-05's unknown word does not.
		if (p.Direction == In || p.Direction == Out) && p.Direction != role {
			w.Kind = ParityMismatch
			out = append(out, w)
		}
		if p.Source == Employee {
			w.Kind = EmployeeDirection
			out = append(out, w)
		}
	}
	slices.SortStableFunc(out, func(a, b Warning) int {
		if c := a.At.Compare(b.At); c != 0 {
			return c
		}
		return int(a.Kind) - int(b.Kind)
	})
	return out
}
