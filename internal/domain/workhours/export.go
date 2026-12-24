// export.go -- M17-36's unit export: a range of a unit's days as the signed sheet carries them (docs/plan/m17-ik.md
// M17-36 choices 3, 5, 7). The figures are the grid's (M17-34's reader, one unit-week at a time over the range's weeks,
// in one transaction -- internal/domain/workhours/grid's Export): the unit's SCOPED minutes, a locked week's from its
// snapshot, a person the snapshot does not hold live and apart. No second reader, no second arithmetic.
package workhours

import (
	"errors"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
)

// MaxExportDays is the longest range an export reads (PAGES §B.7; choice 7).
const MaxExportDays = 62

// ErrExportRange is a range that is not a start on or before its end, at most MaxExportDays days, of valid dates.
var ErrExportRange = errors.New("workhours: an export range runs from a date to the same or a later one, at most 62 days")

// ExportQuery is one unit export.
type ExportQuery struct {
	TenantID uuid.UUID
	Unit     tenant.Unit
	Range    workweek.Range
	// View is the request's view (the grid's: a visitor homed out of view is name and code alone).
	View permission.View
	// Overtime asks for Fixed Hours and Overtime (M17-39 T15 (a)), the grid's own ask. The caller hands it for the
	// page's Week mode alone -- a Custom range never carries the columns, a full Monday-to-Sunday one included: a free
	// range is not weekly, and the contract and the overtime are. The reader honours it only when Range is one week
	// (OneWeek), the second belt.
	Overtime *OvertimeAsk
}

// OneWeek reports whether r is exactly one Monday-to-Sunday week: the only range a Week-mode ask is read for (T15 (a)).
func OneWeek(r workweek.Range) bool { return r.From.Valid() && r == workweek.WeekOf(r.From).Range() }

// CheckRange is ErrExportRange's test: both dates valid, From on or before Through, at most MaxExportDays days.
func CheckRange(r workweek.Range) error {
	if !r.From.Valid() || !r.Through.Valid() || r.Through.Before(r.From) || r.Days() > MaxExportDays {
		return ErrExportRange
	}
	return nil
}

// ExportDay is one person's day in the unit.
type ExportDay struct {
	// Minutes is the unit's minutes of the day (the snapshot's in a locked week).
	Minutes int64
	// Punched: the day holds a punch in the unit -- a day of 0 minutes is "0h 0m", a day without one "—".
	Punched bool
}

// ExportRow is one person over the range.
type ExportRow struct {
	EmployeeID uuid.UUID
	Name, Code string
	// Days holds only the range's days the row has a figure on.
	Days  map[workweek.Date]ExportDay
	Total int64
	// Fixed and Overtime are the week's, as the grid's row draws them (Row.Fixed, Row.Overtime: nil is "—"), when the
	// export read them (Export.Overtime).
	Fixed, Overtime *int64
	// NotComputed is the row's Row.NotComputed: the week was locked before Phase E, and both cells say so (T8 (a)).
	NotComputed bool
}

// ExportWeek is a week the range touches, as its lock stood at the read.
type ExportWeek struct {
	Week   workweek.Week
	Locked bool
	// Late is the lock's late counter (FD-4).
	Late int
}

// Export is a unit's range.
type Export struct {
	Unit  tenant.Unit
	Range workweek.Range
	// Rows is the table, alphabetical (name, then code, then the id's bytes): the snapshot's figures in a locked week.
	Rows []ExportRow
	// After is the people a locked week's snapshot does not hold, with their live figures of those weeks alone --
	// "After the lock", in no total.
	After []ExportRow
	// Weeks are the range's weeks in order.
	Weeks []ExportWeek
	// Pending: an open week's day in the range holds a pending record (the figure leaves it out).
	Pending bool
	// Unbucketed is the punches no business day took in the range's weeks (the grid's count, week by week: a punch of
	// an edge week outside the range is in it -- it has no day to be placed by, so the sentence stays on the safe side).
	Unbucketed int
	// Overtime is whether the one week's grid read Fixed Hours and Overtime (T15 (a)); the zero for any other range.
	// FixedTotal and OvertimeTotal are then that grid's footer sums (a person after the lock in neither).
	Overtime                  OvertimeState
	FixedTotal, OvertimeTotal *int64
}
