package parity

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/atknatk/tappa/internal/domain/workweek"
)

// Input is one person's read.
type Input struct {
	// Punches are the person's punches of the requested days widened by ±24 h (HR-REF §4.3.2 step 1), in any
	// order: Counted, Pending and Listed only (the package comment's contract). The engine buckets them all
	// and drops the buckets outside Range.
	Punches []Punch
	// Range is the calendar days the caller means, both ends inclusive. It is a Date, not an instant: a bound
	// built by reading `…T23:59:59Z` in the local zone counts a day twice (HR-REF §4.7/5).
	Range workweek.Range
	// Zone is the tenant's zone. Required.
	Zone *time.Location
	// Cutoff is each calendar day's resolved cutoff (M17-28's resolver; the engine does not know it). Required.
	// Both ends of a business day's window come from it; no end is filled from a default (HR-REF §4.7/2).
	//
	// IT MUST ANSWER BEYOND THE RANGE. workweek.BusinessDayAt asks the days d − 1 through d + 3 of a punch on
	// calendar day d (d + 3 in the midnight-gap case), so a day in Range needs Range.From − 1 through
	// Range.Through + 3, and the ±24 h read's edge punches need Range.From − 2 through Range.Through + 4. A
	// cutoff that answers ok == false there is not a default: the last days' punches come back in Unbucketed
	// (a test pins it), and the reader says the total is incomplete.
	Cutoff workweek.CutoffOf
	// LeaveInView is the Q70 bit, per business day: "a live leave record of this person on this day is in the
	// reader's view" (M17-20's view of a record; the reader's, from internal/domain/leave's view.go). nil is
	// "no day has it". A record outside the view must not give the bit at all (Y2a): the engine then leaves no
	// trace of it.
	LeaveInView func(workweek.Date) bool
}

// Day is one business day's cell (PAGES §B.11's WorkDayCell and its warnings).
type Day struct {
	// Date is the business day.
	Date workweek.Date
	// Start and End are the business day's window [Start, End), UTC: Date's cutoff on Date and Date+1's on
	// Date+1 -- not 24 h when the cutoff changes (HR-REF §4.3.1). The day modal's "Day starts at" reads the
	// same answer (M17-35).
	Start, End time.Time
	// Pairs are the parity pairs of the day's kept Counted punches, each cross-area pair preceded by its
	// expansion.
	Pairs []Pair
	// TotalMinutes is the sum of the parity pairs' minutes.
	TotalMinutes int64
	// Raw is every punch the day holds, before the filter: Counted, Pending and Listed (transactionCount).
	Raw int
	// Pending is the day's Pending punches (pendingCount).
	Pending int
	// Warnings are the day's review warnings; they never change TotalMinutes.
	Warnings []Warning
	// Awaiting is parity(Counted ∪ Pending) − parity(Counted) for the day, never below 0 (FD-12). The two
	// sets are filtered and paired SEPARATELY: a pending punch can change which punch the filter keeps.
	Awaiting int64
	// LeaveOnPunchedDay is Q70's review flag: the caller's bit is set for the day and the day holds at least
	// one Counted punch (before the filter -- the person did punch). A Pending punch alone does not raise it
	// (Q92 (a)'s Punched set is the Counted set, M17-21 choice 2). There is no leave credit and no leave type
	// in the output (Q92 (a): the day counts worked hours only; the credit is M17-38's).
	LeaveOnPunchedDay bool
	// Areas are the distinct set areas of the day's pairs, in byte order (the elsewhere box's input, M17-34).
	Areas [][16]byte
}

// Result is one person's days.
type Result struct {
	// Days are the business days in Range that hold at least one punch, in date order. A day with only
	// Pending or Listed punches is an empty bucket: 0 minutes, its counts set (HR-REF §4.3.2 step 6 -- the
	// approver's only signal). A day with no punch is not here.
	Days []Day
	// Unbucketed is the punches whose cutoff did not resolve and that could fall in Range: they are in no
	// day, and the reader says the total is incomplete (M17-32 choice 7). A punch is counted here when its
	// calendar day or a neighbour of it is in Range (the business day of an instant is one of those three,
	// workweek.BusinessDayAt), so an unresolved edge of the ±24 h read alone does not mark the range.
	Unbucketed int
	// HasPunchInRange reports whether any punch's business day is in Range (HR-REF §4.3.2 step 7: no ghost
	// row for a visitor).
	//
	// A READER'S ROW SET IS `HasPunchInRange || Unbucketed > 0` (B3): a person whose only punches did not bucket
	// has no day here but still has a row, and the row says the total is incomplete -- reading HasPunchInRange
	// alone would drop them silently (§4.6). M17-31, M17-32 and M17-34 read it so.
	HasPunchInRange bool
}

// ErrBadInput is a misuse of Compute: no zone, no cutoff, an empty range (zero or inverted), or a punch without
// a class.
var ErrBadInput = errors.New("parity: bad input")

// bucket is one business day while it is being built.
type bucket struct {
	day     workweek.BusinessDay
	raw     int
	pending int
	counted int
	kept    []Punch // the day's kept Counted punches
	keptAll []Punch // the day's kept punches of Counted ∪ Pending
}

// Compute is the engine: one person's business days in in.Range (ADR 0052 K1; HR-REF §4.3.2-§4.3.4).
//
// THE STEPS, IN THE SOURCE'S ORDER:
//  1. every punch is bucketed by workweek.BusinessDayAt; one whose cutoff does not resolve goes to
//     Unbucketed, never to a guessed day or to its calendar day;
//  2. the raw and pending counts are taken per business day, before any filter;
//  3. the Counted punches -- and, apart, Counted ∪ Pending for Awaiting -- go through the 5-minute filter
//     over the whole read, before grouping;
//  4. the kept punches are grouped by business day and paired by parity, with the cross-area expansion;
//  5. the buckets outside Range are dropped.
//
// It returns ErrBadInput (wrapped) when Zone or Cutoff is nil, Range holds no day or a punch has no class.
func Compute(in Input) (Result, error) {
	if in.Zone == nil || in.Cutoff == nil {
		return Result{}, fmt.Errorf("%w: zone and cutoff are required", ErrBadInput)
	}
	// B4: a zero or inverted range is a caller's mistake, not "no day" -- an empty answer would read as a quiet
	// week (§4.6).
	if in.Range.Days() == 0 {
		return Result{}, fmt.Errorf("%w: the range holds no day", ErrBadInput)
	}
	for _, p := range in.Punches {
		if !p.Class.valid() {
			return Result{}, fmt.Errorf("%w: a punch has no class", ErrBadInput)
		}
	}
	sorted := slices.Clone(in.Punches)
	slices.SortStableFunc(sorted, before)

	var res Result
	buckets := map[workweek.Date]*bucket{}
	dayOf := make([]workweek.Date, len(sorted))
	bucketed := make([]bool, len(sorted))
	for i, p := range sorted {
		bd, ok := bucketOf(p.At, in.Zone, in.Cutoff)
		if !ok {
			if mayFallIn(in.Range, workweek.DateIn(p.At, in.Zone)) {
				res.Unbucketed++
			}
			continue
		}
		if !in.Range.Contains(bd.Day) {
			continue
		}
		dayOf[i], bucketed[i] = bd.Day, true
		b := buckets[bd.Day]
		if b == nil {
			b = &bucket{day: bd}
			buckets[bd.Day] = b
		}
		b.raw++
		switch p.Class {
		case Pending:
			b.pending++
		case Counted:
			b.counted++
		}
	}

	// The filter runs over the whole read (step 3 before step 4), so it sees the punches outside Range and
	// the unbucketed ones too; only the punches it keeps are then grouped.
	group := func(classes func(Class) bool, into func(*bucket, Punch)) {
		var stream []Punch
		var index []int
		for i, p := range sorted {
			if classes(p.Class) {
				stream = append(stream, p)
				index = append(index, i)
			}
		}
		keep := keeps(stream)
		for j, p := range stream {
			if i := index[j]; keep[j] && bucketed[i] {
				into(buckets[dayOf[i]], p)
			}
		}
	}
	group(func(c Class) bool { return c == Counted }, func(b *bucket, p Punch) { b.kept = append(b.kept, p) })
	group(func(c Class) bool { return c == Counted || c == Pending }, func(b *bucket, p Punch) { b.keptAll = append(b.keptAll, p) })

	for _, b := range buckets {
		pairs, total := pairUp(b.kept)
		_, all := pairUp(b.keptAll)
		d := Day{
			Date:         b.day.Day,
			Start:        b.day.Start,
			End:          b.day.End,
			Pairs:        pairs,
			TotalMinutes: total,
			Raw:          b.raw,
			Pending:      b.pending,
			Warnings:     warnings(b.kept),
			Awaiting:     max(0, all-total),
			Areas:        areasOf(pairs),
		}
		d.LeaveOnPunchedDay = b.counted > 0 && in.LeaveInView != nil && in.LeaveInView(d.Date)
		res.Days = append(res.Days, d)
	}
	slices.SortFunc(res.Days, func(a, b Day) int { return a.Date.Compare(b.Date) })
	res.HasPunchInRange = len(res.Days) > 0
	return res, nil
}

// mayFallIn reports whether an instant on calendar day d could have its business day in r: the business day
// is d − 1, d or d + 1 (workweek.BusinessDayAt asks no other day for it).
func mayFallIn(r workweek.Range, d workweek.Date) bool {
	return r.Contains(d.AddDays(-1)) || r.Contains(d) || r.Contains(d.AddDays(1))
}

// areasOf is the distinct set areas of pairs' ends, in byte order.
func areasOf(pairs []Pair) [][16]byte {
	var areas [][16]byte
	add := func(a [16]byte) {
		if a != noArea && !slices.Contains(areas, a) {
			areas = append(areas, a)
		}
	}
	for _, p := range pairs {
		add(p.In.Area)
		if !p.Open {
			add(p.Out.Area)
		}
	}
	slices.SortFunc(areas, func(a, b [16]byte) int { return bytes.Compare(a[:], b[:]) })
	return areas
}
