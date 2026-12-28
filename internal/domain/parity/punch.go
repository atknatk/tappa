// Package parity is the worked-hours engine of the HR module (M17-27; ADR 0052 K1; docs/plan/m17-ik.md): a
// person's punches, read over the requested days widened by ±24 h, are bucketed into business days, the
// 5-minute repeat filter drops double taps from the COUNT, the kept punches of a day pair by sorted index
// parity -- (0,1), (2,3), ... -- and a pair whose two ends are at two different areas gets a 0-minute pair in
// front of it. Two review warnings, the raw and pending counts, an empty bucket for a day that has only
// pending or refused punches, the minutes awaiting approval and the leave-on-a-punched-day flag (Q70) come out
// with the day.
//
// IT IS PURE: the standard library and internal/domain/workweek only (a `go list -deps` test), no float (a
// source scan), no database, no HTTP, no clock and no "now". The zone and the per-day cutoff are arguments.
// The business-day rule is workweek.BusinessDayAt's (M17-28 choice 6), not a copy: the tap's direction and
// this engine's bucket look at the same day (ADR 0052 K2).
//
// IT DROPS NO RECORD (CLAUDE.md §4.6; ADR 0052 §5.1). The filter drops a punch from the arithmetic only; the
// punch stays in the day's raw count, which is the reader's list. A punch whose cutoff does not resolve is
// counted in Result.Unbucketed instead of being put in a guessed day.
//
// WHAT THE CALLER GIVES IT (the reader's contract, M17-32 -- the engine does not rebuild the set, FD-10):
// every punch of the person in the widened read that is Counted, Pending or Listed. A `reject`, an `ignored`,
// a practice row and a voided row are NOT given at all: they are not in the raw count either, and a voided
// punch is not on the day's list (ADR 0052 Ç3). A branch view filters the punches by area BEFORE the engine
// (HR-REF §4.3.2 step 1, §4.3.5): elsewhere is the difference of two runs, and the EW invariants (scoped +
// elsewhere = unscoped) rest on the area filter coming before the 5-minute filter (M17-34).
//
// THE DIRECTION DOES NOT PAIR (ADR 0052 K1; HR-REF §4.3.3, §4.7/1). Pairing by direction would give plausible
// hours and hide the day that needs a human. The recorded direction is read in three places only: the
// filter's out→in exception, the two warnings and Display, which is a picture and never a total.
package parity

import (
	"bytes"
	"time"
)

// Direction is the recorded direction of a punch: transactions.type, the employee's own choice included
// (Q60, user decision 2026-12-09).
type Direction uint8

const (
	// NoDirection is a punch without a recognised direction. Tappa's countable rows always carry one; the
	// engine still defines it (DD-04, RW-04, RW-05).
	NoDirection Direction = iota
	// In is a check-in.
	In
	// Out is a check-out.
	Out
)

// String is the direction's wire word, "" for NoDirection.
func (d Direction) String() string {
	switch d {
	case In:
		return "in"
	case Out:
		return "out"
	}
	return ""
}

// ParseDirection reads transactions.type. THE PARSE IS CLOSED: "in" and "out" are directions, every other
// value -- a NULL read as "", a case variant, "break" -- is NoDirection, so it raises no parity_mismatch and
// opens no out→in exception (HR-REF §4.3.4: only in/out are compared).
func ParseDirection(s string) Direction {
	switch s {
	case "in":
		return In
	case "out":
		return Out
	}
	return NoDirection
}

// Source is where the recorded direction came from: transactions.direction_source. A manual row and a row
// written before M15 carry NULL, which is NoSource.
type Source uint8

const (
	// NoSource is a NULL or unrecognised direction_source.
	NoSource Source = iota
	// Auto is the engine's own direction (ADR 0032 §B.3: the request equalled D, or there was none).
	Auto
	// Employee is a direction the employee chose against the engine's ("Not right? ..."; ADR 0032 §B.3).
	Employee
)

// String is the source's wire word, "" for NoSource.
func (s Source) String() string {
	switch s {
	case Auto:
		return "auto"
	case Employee:
		return "employee"
	}
	return ""
}

// ParseSource reads transactions.direction_source; the parse is closed like ParseDirection's.
func ParseSource(s string) Source {
	switch s {
	case "auto":
		return Auto
	case "employee":
		return Employee
	}
	return NoSource
}

// Class is what the reader decided a punch is to the hours (FD-10). The engine never rebuilds it.
//
// THE ZERO VALUE IS NOT A CLASS: a punch whose class was never set is a reader bug, and Compute refuses it
// rather than guess whether it counts.
type Class uint8

const (
	// Counted is a punch that adds minutes: an `ok` tap that is not voided, an approved `flag`, an `ok` or
	// approved manual row.
	Counted Class = iota + 1
	// Pending is a `flag` (tap or manual) still waiting for a decision: listed, in the raw and pending counts,
	// in Awaiting, never in the total.
	Pending
	// Listed is a refused `flag`: listed and in the raw count, never in the total.
	Listed
)

// valid reports whether c is one of the three classes.
func (c Class) valid() bool { return c >= Counted && c <= Listed }

// Punch is one punch as the engine reads it -- the engine's own type, not a store row (choice 2).
type Punch struct {
	// ID is the punch's id (transactions.id). Two punches at the same instant are ordered by it, in byte
	// order -- uuid order in Postgres, the order the ledger read already uses (transactions.sql: occurred_at
	// then id).
	ID [16]byte
	// At is the punch's instant (occurred_at, the instant today's report reads).
	At time.Time
	// Area is the area the punch was made at: coalesce(location_id, site_location_id) (ADR 0052 K1; a holding
	// peer's row has no location_id, K-30). The zero value is "no area": it never expands a pair. The engine
	// compares the id only and never sees a name (HR-REF §1.5/6).
	Area [16]byte
	// Direction is the recorded direction.
	Direction Direction
	// Source is direction_source.
	Source Source
	// Class is the reader's class.
	Class Class
}

// noArea is the zero area.
var noArea [16]byte

// before is the engine's one order: the instant, then the id's bytes. It is total for distinct ids, so the
// result does not depend on the input's order (WH-05, RW-11).
func before(a, b Punch) int {
	if c := a.At.Compare(b.At); c != 0 {
		return c
	}
	return bytes.Compare(a.ID[:], b.ID[:])
}
