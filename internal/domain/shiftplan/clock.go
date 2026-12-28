// Package shiftplan is the shift plan's arithmetic (M17-13; ADR 0052; docs/plan/m17-ik.md): one pure place for
// a slice's length, the overlap of two slices, a person's planned days, the Shifts grid's counts and footer,
// the split of a weekly contract across the units that planned the person, and the two ways an amount of
// minutes is printed -- so that the grid, the PDF and the write path never work a slice out two ways (HR-REF
// §2.4, §2.7, §2.12/8).
//
// IT IS PURE, AND THE TEST MEASURES IT (TestShiftplan_LinksOnlyTheStandardLibraryAndWorkweek): the standard
// library and internal/domain/workweek only, so no database, no HTTP and no tenant package. A unit is the
// [16]byte key the caller hands in (tenant.Unit.Key(); a uuid.UUID is assignable to it as it is). The
// database write path is M17-14's own package, as internal/domain/tap (pure) stands beside
// internal/domain/checkin (database).
//
// THREE RULES HOLD IN EVERY FILE:
//   - Minutes are integers and contract hours are workweek.CentiHours: there is no float anywhere
//     (CLAUDE.md §6; TestShiftplan_HasNoFloat reads the source).
//   - A slice belongs to the day it starts on (its work_date), whatever the hour it ends: a 22:00-02:00 slice
//     is all of its 240 minutes on its start date, in its start date's week.
//   - Which rows count is the caller's: the live rows of the plan and the leave labels of the days are read
//     elsewhere and handed in.
package shiftplan

import (
	"errors"
	"fmt"

	"github.com/atknatk/tappa/internal/domain/workweek"
)

// minutesPerDay is the length of a wall-clock day. A slice's end before its start runs past midnight by
// exactly this much: the plan stores wall times, not instants, so a DST night is still 1440 here (HR-REF
// §2.4 Duration -- the roster is gross wall time).
const minutesPerDay = 1440

// Clock is a time of day in minutes after midnight, 0 (00:00) to 1439 (23:59): the image of planned_shifts'
// start_time and end_time, which are whole minutes below 24:00 (00142's checks).
type Clock int

// ErrNotAClock is ParseClock's and ClockAt's one refusal.
//
// IT DOES NOT ECHO THE INPUT: the parser stands at the boundary and does not know what it was handed
// (CLAUDE.md §7).
var ErrNotAClock = errors.New("shiftplan: not a time of day in the form HH:MM")

// ParseClock reads HH:MM -- exactly two digits, a colon and two digits, the hour 00 to 23 and the minute 00
// to 59 -- and refuses anything else with a zero Clock: an empty string, "12", "9:00", "24:00", "12:60", a
// sign, a space.
//
// THE SOURCE'S "MALFORMED -> 0" (SH-01) IS ITS GUARD AGAINST NaN; Tappa refuses a malformed time at the boundary
// instead (CLAUDE.md §7), so a broken input never becomes a 00:00 that would plan a real slice.
func ParseClock(s string) (Clock, error) {
	if len(s) != 5 || s[2] != ':' {
		return 0, ErrNotAClock
	}
	h, okH := twoDigits(s[0:2])
	m, okM := twoDigits(s[3:5])
	if !okH || !okM || h > 23 || m > 59 {
		return 0, ErrNotAClock
	}
	return Clock(h*60 + m), nil
}

// ClockAt is the Clock minute minutes after midnight, for a value read from the database (a time's
// microseconds over 60e6, once the caller has checked the seconds are zero). Anything outside 0 to 1439 is
// refused with a zero Clock.
func ClockAt(minute int) (Clock, error) {
	c := Clock(minute)
	if !c.Valid() {
		return 0, ErrNotAClock
	}
	return c, nil
}

// Valid reports whether c is a time of day, 00:00 to 23:59.
func (c Clock) Valid() bool { return c >= 0 && c < minutesPerDay }

// String renders HH:MM, and "" for a value that is not a time of day.
func (c Clock) String() string {
	if !c.Valid() {
		return ""
	}
	return fmt.Sprintf("%02d:%02d", int(c)/60, int(c)%60)
}

func twoDigits(s string) (int, bool) {
	if s[0] < '0' || s[0] > '9' || s[1] < '0' || s[1] > '9' {
		return 0, false
	}
	return int(s[0]-'0')*10 + int(s[1]-'0'), true
}

// Shift is one worked slice of a day: a start and an end, wall times. An end before the start runs past
// midnight; an end of 00:00 is midnight at the end of the day.
type Shift struct {
	Start, End Clock
}

// Valid reports whether both ends are times of day. It does not refuse Start == End: that is the write
// path's refusal ("Each shift must have different start and end times", M17-14; 00142's CHECK), and such a
// slice is 0 minutes here (SH-06).
func (s Shift) Valid() bool { return s.Start.Valid() && s.End.Valid() }

// Minutes is the slice's length (HR-REF §2.4 Duration, §2.12/8): end - start, plus 1440 when that is
// negative. So 22:00-06:00 is 480 and 16:00-00:00 is 480 (00:00 reads as 1440, SH-04); 18:00-23:59 is 359, not
// rounded to midnight (SH-05); start = end is 0 (SH-06). NO BREAK IS DEDUCTED: the plan is gross time.
func (s Shift) Minutes() int64 {
	d := int64(s.End) - int64(s.Start)
	if d < 0 {
		d += minutesPerDay
	}
	return d
}

// Span is the slice on its own day's minute line, [from, through] with both ends inside: from is Start, and
// through is Start + Minutes, so a slice past midnight runs beyond 1440 (20:00-02:00 is [1200, 1560], SH-11).
func (s Shift) Span() (from, through int64) {
	from = int64(s.Start)
	return from, from + s.Minutes()
}

// Overlaps reports whether two slices OF THE SAME work_date clash: a.from <= b.through and b.from <= a.through.
//
// THE BOUNDARY IS INSIDE (SH-08): 10:00-17:00 and 17:00-23:00 clash, because one person cannot finish in one
// place and start in another in the same minute -- although they share no minute (OverlapMinutes is 0, SH-07).
//
// ONLY THE SAME DATE: neither slice is moved to another day. 20:00-02:00 is [1200, 1560] and 03:00-05:00 stays
// [180, 300] (SH-11). The card's choice: HR-REF §2.12/7's proposal to compare a night slice with the next
// day's early slices is NOT applied, because SH-11 fixes the value; the named cost is that Monday 22:00-02:00
// and Tuesday 01:00-05:00 are not a clash.
func Overlaps(a, b Shift) bool {
	af, at := a.Span()
	bf, bt := b.Span()
	return af <= bt && bf <= at
}

// OverlapMinutes is how many minutes two slices of the same work_date share: max(0, min(throughs) -
// max(froms)). Two slices that only touch share 0 minutes, yet they clash (Overlaps; SH-07 against SH-08).
func OverlapMinutes(a, b Shift) int64 {
	af, at := a.Span()
	bf, bt := b.Span()
	return max(0, min(at, bt)-max(af, bf))
}

// Planned is one worked slice of a person's plan: its work_date, its times and its unit.
type Planned struct {
	// Day is the work_date: the day the slice starts on and is counted on.
	Day workweek.Date
	Shift
	// Unit is the slice's own unit key (tenant.Unit.Key(): the department when there is one, else the venue).
	// It is never zero for a planned row (00142: the venue is NOT NULL), and PlannedDays refuses a zero key
	// instead of letting it fall to anybody's home unit (PD-03).
	Unit [16]byte
}

func (p Planned) sameDay(o Planned) bool { return p.Day.Compare(o.Day) == 0 }

// FirstOverlap is the write path's first question (M17-14 step 5; SH-14): do the slices of one write clash
// with each other? It answers the first pair i < j, in the order given, that falls on the same work_date and
// Overlaps; ok is false when no two do. The units are not read -- slices of one write clash whoever owns them.
func FirstOverlap(segments []Planned) (i, j int, ok bool) {
	for i = range segments {
		for j = i + 1; j < len(segments); j++ {
			if segments[i].sameDay(segments[j]) && Overlaps(segments[i].Shift, segments[j].Shift) {
				return i, j, true
			}
		}
	}
	return 0, 0, false
}

// Clash is the write path's second question (M17-14 step 6; SH-12, SH-13): does the new slice clash with one
// of the person's existing rows AT ANOTHER UNIT? It answers the index of the first such row in existing; ok is
// false when there is none. A row of the slice's own unit is never a clash -- the write replaces its own
// unit's rows (SH-15) -- and a row of another date is never compared (SH-11).
func Clash(slice Planned, existing []Planned) (j int, ok bool) {
	for k, e := range existing {
		if e.Unit != slice.Unit && e.sameDay(slice) && Overlaps(e.Shift, slice.Shift) {
			return k, true
		}
	}
	return 0, false
}
