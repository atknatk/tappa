// Package workweek is the calendar and contract arithmetic of the HR module (M17-09; ADR 0052;
// docs/plan/m17-ik.md): one pure place for the week, the month, the plan lock, the employment window, a
// leave request's days, the effective-dated resolver, the contract's minutes and the business day an instant
// falls in (BusinessDayAt, M17-28), so that two screens never work a date out two ways (HR-REF §0.3/1, §2.12/5).
//
// ITS UNIT IS THE WORKING WEEK, Monday to Sunday (HR-REF §2.8): a month is a set of weeks, the plan lock is a
// week's, a contract is weekly, and leave days are laid onto a week's or a month's window.
//
// IT IS PURE, AND THE TEST MEASURES IT (TestWorkweek_LinksOnlyTheStandardLibrary): the standard library only,
// so no database, no HTTP, no clock of its own -- "now" and the tenant's zone are arguments.
//
// THREE RULES HOLD IN EVERY FILE:
//   - A calendar day is a Date, a value with no clock and no zone. An instant becomes a Date only through
//     DateIn, in a zone the caller names, and a Date becomes an instant only through StartOfDay. Nothing
//     here builds a midnight time.Time to stand for a day: in the tenant's zone a DST day is 23 or 25 hours.
//   - Hours and minutes are integers. Contract hours are CentiHours (numeric(6,2)'s exact image); there is
//     no float anywhere, because a float's minutes depend on the value: 8.20 x 60 is 491.99999999999994 in
//     float64 (measured), the dust OT-06 warns about.
//   - Which records count is the caller's. LeaveDays opens the days it is given; Resolve picks among the
//     records it is given. Approval, leave types, scope and the lock's enforcement live elsewhere.
package workweek

import (
	"cmp"
	"errors"
	"fmt"
	"time"
)

// Date is a calendar day with no clock and no zone -- the thing a manager types into a date field.
//
// IT IS NOT A time.Time ON PURPOSE. A time.Time is an instant, and "the 5th of August" is not one: it becomes
// an instant only once a zone is known, and the zone is the tenant's (HR-REF §0.3/2, §2.12/14: a date
// carried as a timestamp shifts by a day around midnight). Every piece of arithmetic below works on the
// day's number -- days since 1970-01-01 in the proleptic Gregorian calendar -- never on an instant.
//
// IT WAS internal/domain/ledger's Date UNTIL M17-09, and ledger.Date is now an alias of this type, so
// every existing caller compiles unchanged. It moved because the panel's read side links the database
// driver and this package must not (M17-09's acceptance: measured with go list -deps).
//
// The arithmetic normalises like time.Date (the 32nd of January is the 1st of February) and returns
// normalised dates; Valid says whether the fields already name a real day.
type Date struct {
	Year  int
	Month time.Month
	Day   int
}

// Zero reports whether d is the zero Date -- no day at all. What an absent day means is the caller's: the
// panel's ledger reads it as the tenant's today, an Employment as a date that was not recorded.
func (d Date) Zero() bool { return d.Year == 0 && d.Month == 0 && d.Day == 0 }

// String renders the ISO form the date input and the query string use, and "" for the zero Date. It prints
// the fields as they are; it does not normalise.
func (d Date) String() string {
	if d.Zero() {
		return ""
	}
	return fmt.Sprintf("%04d-%02d-%02d", d.Year, int(d.Month), d.Day)
}

// Valid reports whether d names a real day in the years 1 to 9999 (the range a YYYY field can write).
func (d Date) Valid() bool {
	return d.Year >= 1 && d.Year <= 9999 && d.Month >= time.January && d.Month <= time.December &&
		d.Day >= 1 && d.Day <= daysIn(d.Year, d.Month)
}

// Weekday is d's day of the week.
func (d Date) Weekday() time.Weekday {
	// Day 0, 1970-01-01, was a Thursday (time.Weekday 4).
	return time.Weekday(floorMod(d.number()+4, 7))
}

// AddDays is the day n days after d (before it when n is negative). It counts calendar days: a day is one
// step whatever its length in hours.
func (d Date) AddDays(n int) Date { return fromNumber(d.number() + int64(n)) }

// Compare returns -1, 0 or +1 as d is before, the same day as, or after o.
func (d Date) Compare(o Date) int { return cmp.Compare(d.number(), o.number()) }

// Before reports whether d is an earlier day than o.
func (d Date) Before(o Date) bool { return d.Compare(o) < 0 }

// After reports whether d is a later day than o.
func (d Date) After(o Date) bool { return d.Compare(o) > 0 }

// ErrNotADate is ParseDate's one refusal.
//
// IT DOES NOT ECHO THE INPUT, ON PURPOSE: a date can be personal data (a birth date is one -- ADR 0052 K6,
// CLAUDE.md §7: never in an error message), and this parser does not know which date it is reading.
var ErrNotADate = errors.New("workweek: not a calendar date in the form YYYY-MM-DD")

// ParseDate reads the ISO form YYYY-MM-DD and refuses anything that is not a real day: an empty string, a
// 31st of April, a year 0000, a sign, a space. Unlike the panel's ledger.ParseDate, empty is an error here --
// "no date" is the caller's to decide, before it asks for one.
func ParseDate(s string) (Date, error) {
	if len(s) != 10 || s[4] != '-' || s[7] != '-' {
		return Date{}, ErrNotADate
	}
	y, okY := digits(s[0:4])
	m, okM := digits(s[5:7])
	day, okD := digits(s[8:10])
	d := Date{Year: y, Month: time.Month(m), Day: day}
	if !okY || !okM || !okD || !d.Valid() {
		return Date{}, ErrNotADate
	}
	return d, nil
}

func digits(s string) (int, bool) {
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
		n = n*10 + int(s[i]-'0')
	}
	return n, true
}

// DateIn is the calendar day the instant t falls on in loc: the tenant's zone for an instant, time.UTC for a
// pgtype.Date (the driver carries a DATE as midnight UTC).
//
// THE ZONE IS AN ARGUMENT BECAUSE IT IS THE WHOLE ANSWER: 2026-06-14T22:30Z is Monday the 15th in Malta and
// Sunday the 14th in UTC (PW-06; HR-REF §1.5/8). loc must not be nil.
func DateIn(t time.Time, loc *time.Location) Date {
	y, m, d := t.In(loc).Date()
	return Date{Year: y, Month: m, Day: d}
}

// StartOfDay is the first instant of the day d in loc. loc must not be nil.
//
// IT IS NOT ALWAYS WHAT time.Date ANSWERS FOR 00:00. In a zone whose clocks change AT midnight the day can
// begin at 01:00 (the midnight was skipped) or at the first of two midnights, and time.Date then answers an
// hour off (measured: America/Sao_Paulo 2018-11-04 and America/Havana 2026-03-08 come back as 23:00 of the
// day before; Asia/Amman 2021-10-29 as its second midnight). So the answer is checked, and when it is not
// the first instant whose local date is d, the two days around it are bisected for that instant -- the
// local date never runs backwards, and zone transitions fall on whole seconds. Malta's clocks change at
// 02:00 and 03:00, so there it is always local 00:00.
func StartOfDay(d Date, loc *time.Location) time.Time {
	t := time.Date(d.Year, d.Month, d.Day, 0, 0, 0, 0, loc)
	n := d.number()
	if DateIn(t, loc).number() == n && DateIn(t.Add(-time.Nanosecond), loc).number() < n {
		return t
	}
	lo, hi := t.Add(-48*time.Hour).Unix(), t.Add(48*time.Hour).Unix()
	for hi-lo > 1 {
		mid := lo + (hi-lo)/2
		if DateIn(time.Unix(mid, 0), loc).number() >= n {
			hi = mid
		} else {
			lo = mid
		}
	}
	return time.Unix(hi, 0).In(loc)
}

// Range is a run of calendar days, BOTH ENDS INCLUSIVE (the document's "06-29 -> 08-02"). A range whose
// Through is before its From holds no day, and neither does one with a zero end (the zero Range included).
// An Effective's zero Through means open-ended instead: give such a record a real end before turning it
// into a Range, or LeaveDays and Days see nothing.
type Range struct {
	From, Through Date
}

// Days is how many calendar days r holds.
func (r Range) Days() int {
	if r.empty() {
		return 0
	}
	return int(r.Through.number() - r.From.number() + 1)
}

// Contains reports whether d is one of r's days.
func (r Range) Contains(d Date) bool {
	return !r.empty() && !d.Before(r.From) && !d.After(r.Through)
}

func (r Range) empty() bool {
	return r.From.Zero() || r.Through.Zero() || r.Through.Before(r.From)
}

// number is d's day number: days since 1970-01-01, proleptic Gregorian (H. Hinnant's days_from_civil).
// A month or day outside its range carries over, as in time.Date.
func (d Date) number() int64 {
	y, m := int64(d.Year), int64(d.Month)-1
	y += floorDiv(m, 12)
	m = floorMod(m, 12) + 1 // 1..12
	if m <= 2 {
		y--
	}
	era := floorDiv(y, 400)
	yoe := y - era*400                             // [0, 399]
	doy := (153*((m+9)%12)+2)/5 + int64(d.Day) - 1 // from the 1st of March; linear in Day
	doe := yoe*365 + yoe/4 - yoe/100 + doy
	return era*146097 + doe - 719468
}

// fromNumber is number's inverse (civil_from_days).
func fromNumber(z int64) Date {
	z += 719468
	era := floorDiv(z, 146097)
	doe := z - era*146097                                  // [0, 146096]
	yoe := (doe - doe/1460 + doe/36524 - doe/146096) / 365 // [0, 399]
	doy := doe - (365*yoe + yoe/4 - yoe/100)               // [0, 365]
	mp := (5*doy + 2) / 153                                // March = 0
	day := doy - (153*mp+2)/5 + 1
	m := mp + 3
	y := yoe + era*400
	if m > 12 {
		m -= 12
		y++
	}
	return Date{Year: int(y), Month: time.Month(m), Day: int(day)}
}

func daysIn(y int, m time.Month) int {
	switch m {
	case time.February:
		if y%4 == 0 && (y%100 != 0 || y%400 == 0) {
			return 29
		}
		return 28
	case time.April, time.June, time.September, time.November:
		return 30
	}
	return 31
}

func floorDiv(a, b int64) int64 {
	q := a / b
	if a%b != 0 && (a < 0) != (b < 0) {
		q--
	}
	return q
}

func floorMod(a, b int64) int64 { return a - floorDiv(a, b)*b }
