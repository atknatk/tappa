package leaverules

import (
	"time"

	"github.com/atknatk/tappa/internal/domain/workweek"
)

// Staffing is the gate's reading of a person's employment type (M17-05): full time, something else, or not set.
type Staffing uint8

const (
	// StaffingUnset: the employment type is empty. Since M17-05 it may be; no leave can be marked until it is set.
	StaffingUnset Staffing = iota
	// FullTime: employment_type = full_time.
	FullTime
	// NotFullTime: part time or probation.
	NotFullTime
)

// StaffingOf reads the employment_type column: "full_time" is FullTime, empty is StaffingUnset, any other
// value of M17-05's closed set (part_time, probation) is NotFullTime. The reference read an unset type as "not
// full time" (HR-REF §2.6); here unset is its own state, so a first visit does not offer Day Off by mistake.
func StaffingOf(employmentType string) Staffing {
	switch employmentType {
	case "":
		return StaffingUnset
	case "full_time":
		return FullTime
	}
	return NotFullTime
}

// Entitlement is one row of a person's dated annual allowance (M17-20's annual_leave_entitlements). The reader
// leaves out soft-deleted rows: a deleted row never takes part in the resolution.
type Entitlement struct {
	Days      int
	From      workweek.Date
	CreatedAt time.Time
	ID        [16]byte
}

// Allowance is a person's annual allowance in days for year (HR-REF §3.2.1, §1.2.9; Q77 (a)):
//   - not full time (part time, probation, unset): 0 -- the reference's "pro-rated" wording is not used, the
//     allowance is simply 0 (§3.4/13);
//   - full time: the dated entitlement in force on 31 December of the year, by workweek.Resolve (the latest
//     start; on the same start the newest row), else the business's default.
//
// NO PRORATION (Q77 (a)): resolving at the year's end gives a July joiner the whole year's allowance, and a row
// that starts mid-year applies to the whole year. There is deliberately no hire date in the signature.
func Allowance(s Staffing, year int, rows []Entitlement, defaultDays int) int {
	if s != FullTime {
		return 0
	}
	row, ok := workweek.Resolve(rows, workweek.Date{Year: year, Month: time.December, Day: 31},
		func(e Entitlement) workweek.Effective {
			return workweek.Effective{From: e.From, CreatedAt: e.CreatedAt, ID: e.ID}
		})
	if !ok {
		return max(0, defaultDays)
	}
	return max(0, row.Days)
}

// AnnualUsage is THE annual counter: one number for Shifts and Work Hours alike. The reference kept two
// counters (planning: roster marks; actual: submitted and approved requests -- HR-REF §2.6, §3.3.6) that
// disagreed; in Tappa's single model a roster label is a leave record already (Ç4), so there is one counter
// and both badges show it ("planned or used").
type AnnualUsage struct {
	Allowance int
	// Used is the number of DISTINCT live annual days of the year: planned, pending and approved.
	Used    int
	counted map[workweek.Date]bool
}

// Remaining is what is left, never below zero (the reference's response shape).
func (a AnnualUsage) Remaining() int { return max(0, a.Allowance-a.Used) }

// UsedUp reports that nothing is left: the annual button closes and unpaid leave opens (HR-REF §2.6).
func (a AnnualUsage) UsedUp() bool { return a.Used >= a.Allowance }

// Fits is the write check used + new <= allowance (HR-REF §3.4/10): new counts the adding days that are not
// already counted, each once, so a day marked again is not added again and a multi-day add cannot overshoot.
//
// ONE YEAR AT A TIME: the counter and its allowance are one year's (AnnualFor's year), and the adding days
// are taken to be that year's. A caller whose days cross 31 December (Shifts' 28 Dec - 3 Jan week) splits
// them by year and asks each year's counter for its own days -- the reference measures the cap per year
// (HR-REF §2.6). Fits does not look at the days' year.
func (a AnnualUsage) Fits(adding []workweek.Date) bool {
	seen := make(map[workweek.Date]bool, len(adding))
	fresh := 0
	for _, d := range adding {
		if !a.counted[d] && !seen[d] {
			seen[d] = true
			fresh++
		}
	}
	return a.Used+fresh <= a.Allowance
}

// AnnualFor is the person's annual counter for year.
//
//   - Every live annual record counts whatever its status (planned, pending, approved), on either side.
//   - A RECORD BELONGS TO ITS START YEAR (HR-REF §3.2.1): a record that crosses 31 December counts all its days
//     in the year it starts. The cost is named: a 31 December - 2 January record takes three days of the first
//     year. The panel writes one-day records, so only the API and tests make one. (Sick tiers count each day
//     in its own year instead.)
//   - A day counts once however many records cover it (HR-REF §3.4/10).
//   - PUNCHED days are not counted (Q92 (a), user decision 2026-12-21; see Marked).
func AnnualFor(year int, s Staffing, rows []Entitlement, defaultDays int, records []Record, punched []workweek.Date) AnnualUsage {
	ds := without(days(records, func(r Record) bool {
		return r.Code == Annual && r.Status.live() && r.From.Year == year
	}), punched)
	a := AnnualUsage{
		Allowance: Allowance(s, year, rows, defaultDays),
		Used:      len(ds),
		counted:   make(map[workweek.Date]bool, len(ds)),
	}
	for _, d := range ds {
		a.counted[d] = true
	}
	return a
}
