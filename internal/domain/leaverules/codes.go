// Package leaverules is the HR module's leave rules in one pure place (M17-21, ADR 0052): the six leave codes
// and their classes, the sick and maternity tiers, the annual allowance and its single counter, the gate that
// enables the day-type buttons, the badges' values and tones, and the Malta preset.
//
// The write paths (M17-22, M17-23) and the screens (M17-17, M17-24, M17-25) call this package; none of them
// keeps a copy of a rule. The reference wrote the same rule twice, once in the browser and once on the server,
// and the two copies clipped at different places (HR-REF §3.2.3, §3.4/3); here the server is the one writer.
//
// PURE: the standard library and workweek only (TestLeaverules_LinksOnlyTheStandardLibraryAndWorkweek), no
// float (TestLeaverules_HasNoFloat), no clock and no time zone. A day is a workweek.Date; which records are
// live, which punches count and which entitlement rows are soft-deleted is the reader's question (M17-22).
package leaverules

import (
	"errors"
	"slices"

	"github.com/atknatk/tappa/internal/domain/workweek"
)

// Code is a leave type's code: the closed set of six that M17-20's CHECKs name. Every rule keys off the code.
type Code string

// The six codes, in the day dialog's order (HR-REF §3.3.1). M17-20's materialiser writes the type rows in this
// order too, so two first writes of one business wait on each other instead of deadlocking.
const (
	WeeklyOff Code = "weekly_off"
	DayOff    Code = "day_off"
	Annual    Code = "annual"
	Unpaid    Code = "unpaid"
	Sick      Code = "sick"
	Maternity Code = "maternity"
)

var codes = [...]Code{WeeklyOff, DayOff, Annual, Unpaid, Sick, Maternity}

// Codes is the closed set, in the day dialog's order. The slice is the caller's own.
func Codes() []Code {
	out := codes
	return out[:]
}

// Valid reports whether c is one of the six.
func (c Code) Valid() bool { return slices.Contains(codes[:], c) }

// Class is what a leave day is, for the budget and the credit.
type Class uint8

const (
	// Rest is a rest label (weekly off, day off): planned but not worked. It is neither paid leave nor an
	// under-worked day, and it never lowers the week's contract (HR-REF §3.4/6).
	Rest Class = iota + 1
	// UnpaidLeave is unpaid leave, known by its CODE and not by "not paid": the rest labels are not paid either,
	// and reading them as unpaid leave is the reference's bug (HR-REF §3.4/6).
	UnpaidLeave
	// PaidLeave is annual, sick or maternity leave. What a sick or maternity day pays is its tier (Tiers).
	PaidLeave
)

// ClassOf is c's class; ok is false for a code outside the closed set. Shiftplan's label mapping lives in
// M17-23's reader (shiftplan does not import this package) and a test there holds it to this function.
func ClassOf(c Code) (class Class, ok bool) {
	switch c {
	case WeeklyOff, DayOff:
		return Rest, true
	case Unpaid:
		return UnpaidLeave, true
	case Annual, Sick, Maternity:
		return PaidLeave, true
	}
	return 0, false
}

// ErrUnknownCode is HoldsTheDay's answer for a code outside the closed set: never read as "no leave".
var ErrUnknownCode = errors.New("leaverules: a code outside the closed set")

// HoldsTheDay is whether a record of code c holds its days against a slice the connected system writes (M17-44b
// choice 7, N2): the leave class -- unpaid and paid leave (unpaid, annual, sick, maternity) -- holds the day in every
// live state; the rest class (weekly off, day off) never does, and a slice is written beside it. A code outside the
// closed set is an error (00144's CHECK closes the set, so the error is unreachable through the schema). It reads
// ClassOf alone.
func HoldsTheDay(c Code) (bool, error) {
	class, ok := ClassOf(c)
	if !ok {
		return false, ErrUnknownCode
	}
	return class == UnpaidLeave || class == PaidLeave, nil
}

// Period is how a code's limit is counted. It is a property of the code, never a stored column: applying
// sick's calendar year to maternity is a bug the code makes impossible (M17-20's pitfall).
type Period uint8

const (
	// NoLimit: the code has no tiered limit. Annual leave has its own counter (AnnualFor), not a tier.
	NoLimit Period = iota + 1
	// CalendarYear: the limit resets every 1 January, even in the middle of an illness (sick).
	CalendarYear
	// Episode: the first marked day opens a period of calendar days; a new one opens a year later (maternity).
	Episode
)

// PeriodOf is c's limit period; zero for a code outside the closed set.
func PeriodOf(c Code) Period {
	switch c {
	case Sick:
		return CalendarYear
	case Maternity:
		return Episode
	case WeeklyOff, DayOff, Annual, Unpaid:
		return NoLimit
	}
	return 0
}

// Status is a live record's current status, derived by the reader from the record's birth and its steps
// (M17-20 choice 1). Rejected and cancelled records are not live and never reach this package.
type Status uint8

const (
	// Planned is a roster label (born in Shifts, M17-23): a draft of the same record, crediting nothing.
	Planned Status = iota + 1
	// Pending is waiting for head office (Q90 (b)).
	Pending
	// Approved is in effect.
	Approved
)

// Context is the side a counter or the gate looks from.
type Context uint8

const (
	// Planning is Shifts: planned, pending and approved records count (LL-14's includePlanned).
	Planning Context = iota + 1
	// Actual is Work Hours: pending and approved records count -- the reference's "submitted + approved"
	// (HR-REF §3.2.1). A planned label is not on the actual side.
	Actual
)

// counts reports whether the side counts a record of status s.
func (c Context) counts(s Status) bool {
	switch s {
	case Pending, Approved:
		return c == Planning || c == Actual
	case Planned:
		return c == Planning
	}
	return false
}

func (s Status) live() bool { return s == Planned || s == Pending || s == Approved }

// Record is one live leave record of a person, as the reader gives it: both ends inclusive. A shift-plan
// record is one day (M17-20 choice 3); a Work Hours record may be a range.
type Record struct {
	Code          Code
	From, Through workweek.Date
	Status        Status
	// Unit is the unit the record was written for (zero for a Work Hours record). No rule reads it: the
	// weekly-off cap and every counter count the person across all units (HR-REF §2.6).
	Unit [16]byte
}

// days opens the records keep accepts onto their calendar days: every day of every record (the day-set model,
// HR-REF §3.4/10 -- Sundays and holidays are not skipped), each day once, in date order.
func days(records []Record, keep func(Record) bool) []workweek.Date {
	var spans []workweek.Range
	var window workweek.Range
	for _, r := range records {
		if !keep(r) {
			continue
		}
		span := workweek.Range{From: r.From, Through: r.Through}
		if span.Days() == 0 {
			continue
		}
		if len(spans) == 0 || span.From.Before(window.From) {
			window.From = span.From
		}
		if len(spans) == 0 || span.Through.After(window.Through) {
			window.Through = span.Through
		}
		spans = append(spans, span)
	}
	if len(spans) == 0 {
		return nil
	}
	return workweek.LeaveDays(window, spans)
}

// without drops the punched days from ds.
func without(ds, punched []workweek.Date) []workweek.Date {
	if len(punched) == 0 || len(ds) == 0 {
		return ds
	}
	skip := make(map[workweek.Date]bool, len(punched))
	for _, p := range punched {
		skip[p] = true
	}
	out := make([]workweek.Date, 0, len(ds))
	for _, d := range ds {
		if !skip[d] {
			out = append(out, d)
		}
	}
	return out
}

// Marked is a person's marked days of one code, seen from one side: every calendar day of every live record of
// that code the side counts, each day once, in date order -- LESS THE PUNCHED DAYS.
//
// PUNCHED (Q92 (a), user decision 2026-12-21): a leave day on which the person has a countable punch enters no
// counter. It consumes no allowance and no tier, and it does not push a later day into the next tier; only the
// worked time counts that day, and the record stays live with a warning until a manager fixes one or the other.
// punched is M17-27's countable set (ok, approved flag, approved manual -- a pending flag is not in it) over the
// WHOLE counted period (the year; maternity: the episodes), and both sides pass the same set, so the single
// annual counter reads the same in Shifts and in Work Hours.
//
// No plan is read (Q93 (a), user decision 2026-12-21): every marked sick day counts toward the tier, a rest
// day inside an illness included. A manager who does not want a rest day counted does not mark it.
func Marked(code Code, side Context, records []Record, punched []workweek.Date) []workweek.Date {
	return without(days(records, func(r Record) bool {
		return r.Code == code && side.counts(r.Status)
	}), punched)
}

// ActiveOn is the code of the person's live record that covers day, of any status and from either origin;
// empty when the day has none. A person has one live record on a day (M17-22 keeps it so).
func ActiveOn(records []Record, day workweek.Date) Code {
	for _, r := range records {
		if r.Status.live() && (workweek.Range{From: r.From, Through: r.Through}).Contains(day) {
			return r.Code
		}
	}
	return ""
}
