package workweek

import (
	"errors"
	"strings"
)

// CentiHours is a number of hours in hundredths: the exact image of numeric(6,2) (employees.fixed_hours) and
// numeric(4,2) (employees.standard_hours_per_day) in Go. 40.10 h is 4010.
//
// 🔴 NOT A FLOAT, AND THAT IS THE RULE (CLAUDE.md §6; docs/plan/m17-ik.md, the inherited constraints). OT-06
// warns that a float threshold carries dust; measured, 40.10 x 60 happens to be exact in float64 but 8.20 x 60
// is 491.99999999999994 -- whether a value is safe depends on the value. In hundredths every product is
// exact: 4010 x 60 / 100 is 2406.
type CentiHours int64

// ErrNotHours is ParseCentiHours's one refusal.
var ErrNotHours = errors.New("workweek: not a number of hours with at most two decimals")

// ParseCentiHours reads a non-negative decimal with at most two decimals -- what numeric(6,2)::text prints
// ("40.10", "48.00"), and "48" or "7.5" as well -- without a float. A sign, an exponent, a third decimal, a
// bare "." on either side, a space or more than nine whole digits is refused.
func ParseCentiHours(s string) (CentiHours, error) {
	whole, frac, dot := strings.Cut(s, ".")
	if whole == "" || len(whole) > 9 || (dot && (frac == "" || len(frac) > 2)) {
		return 0, ErrNotHours
	}
	w, okW := digits(whole)
	f, okF := digits(frac)
	if !okW || !okF {
		return 0, ErrNotHours
	}
	if len(frac) == 1 {
		f *= 10
	}
	return CentiHours(int64(w)*100 + int64(f)), nil
}

// Minutes converts to whole minutes, rounding half up -- the inherited rule (c x 60 + 50) / 100. OT-06:
// 40.10 h is 2406 minutes. A negative value rounds symmetrically (half away from zero); a contract never has
// one.
func (c CentiHours) Minutes() int64 {
	v := int64(c) * 60
	if v < 0 {
		return -((-v + 50) / 100)
	}
	return (v + 50) / 100
}

// DefaultLeaveDivisor is the working week's days a leave day divides the weekly contract by: six (HR-REF
// §0.1, §1.2.4, §3.2.6). It is the default of a business setting (ADR 0052 Ç7; Faz C), never a constant a
// caller should hard-code -- pass the business's divisor.
const DefaultLeaveDivisor = 6

// DefaultStandardDay is the one fixed fallback when a person has neither contract hours nor a standard day:
// 8 h, everywhere (LR-03).
const DefaultStandardDay CentiHours = 800

// Contract is what the calendar arithmetic reads from a person's contract.
type Contract struct {
	// Weekly is the weekly contract (employees.fixed_hours); zero or less is no contract (the reference's
	// no_fixed_hours).
	Weekly CentiHours
	// StandardDay is the person's standard day (employees.standard_hours_per_day), a fallback only; zero or
	// less is not set.
	StandardDay CentiHours
}

// WeeklyThreshold is the week's obligation in minutes: the weekly contract rounded to the minute (HR-REF
// §4.4.2's threshold; OT-06: 40.10 h -> 2406). Zero without a contract.
func (c Contract) WeeklyThreshold() int64 {
	if c.Weekly <= 0 {
		return 0
	}
	return c.Weekly.Minutes()
}

// LeaveDayMinutes is what one leave day is worth in minutes (HR-REF §1.2.4, §3.2.6; PAGES §D.10):
//   - with a weekly contract, Weekly / divisor rounded to the minute, half up: (c x 60 + 50 x divisor) /
//     (100 x divisor) -- the inherited rule's (c x 60 + 300) / 600 at the default six. A 42 h contract gives
//     7 h even when the standard day says 8 (LR-01);
//   - without one, the standard day (LR-02);
//   - without either, DefaultStandardDay (LR-03).
//
// A divisor below 1 is the default, DefaultLeaveDivisor (a business setting that was never written).
func (c Contract) LeaveDayMinutes(divisor int) int64 {
	if divisor < 1 {
		divisor = DefaultLeaveDivisor
	}
	switch {
	case c.Weekly > 0:
		den := int64(divisor) * 100
		return (int64(c.Weekly)*60 + den/2) / den
	case c.StandardDay > 0:
		return c.StandardDay.Minutes()
	default:
		return DefaultStandardDay.Minutes()
	}
}

// LeaveMinutes is days leave days in minutes: the day's value is rounded FIRST and then multiplied (PAGES
// §D.10, HR-REF §3.2.6) -- so a 40.05 h contract's three days are 3 x 401, not round(3 x 400.5). Zero or fewer
// days are 0.
func (c Contract) LeaveMinutes(days, divisor int) int64 {
	if days <= 0 {
		return 0
	}
	return int64(days) * c.LeaveDayMinutes(divisor)
}
