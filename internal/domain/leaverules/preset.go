package leaverules

import (
	"errors"
	"slices"
	"time"

	"github.com/atknatk/tappa/internal/domain/workweek"
)

// TypeConfig is a leave type's row of a business (M17-20's leave_types). FullPayDays and HalfPayDays are the
// limit of sick and maternity and zero for the others.
type TypeConfig struct {
	Code             Code
	Active           bool
	RequiresApproval bool
	FullPayDays      int
	HalfPayDays      int
}

// Limit is the row's tier limit.
func (t TypeConfig) Limit() Limit { return Limit{Full: t.FullPayDays, Half: t.HalfPayDays} }

// Types is a business's type rows.
type Types []TypeConfig

// Config is c's row. A business without rows yet reads the preset: a missing row is a value, not a permission
// (M17-20 choice 9). A code outside the closed set answers a zero row -- not active.
func (t Types) Config(c Code) TypeConfig {
	for _, row := range t {
		if row.Code == c {
			return row
		}
	}
	for _, row := range presetTypes {
		if row.Code == c {
			return row
		}
	}
	return TypeConfig{Code: c}
}

// Settings is a business's HR parameters (M17-20's hr_settings). They live in their own tenant table, not in
// internal/policy (Ç7).
type Settings struct {
	// LeaveDivisor is a leave day's share of the weekly contract (workweek.Contract.LeaveDayMinutes).
	LeaveDivisor int
	// WeeklyOffCap is the most weekly offs in one ISO week, across all units.
	WeeklyOffCap int
	// AnnualDefaultDays is the full-time allowance without an entitlement row.
	AnnualDefaultDays int
	// BadgeAmberDays is the annual badge's amber threshold.
	BadgeAmberDays int
	// HolidayCredit lowers the weekly obligation by the paid public holidays (Q69 (a), Q89 (a)).
	HolidayCredit bool
}

// The Malta preset is a Go constant, not a table: a global preset table would be a fourth tenant-less table,
// which CLAUDE.md §6 forbids (M17-20 choice 9). M17-22's materialiser (internal/domain/leave, settings.go) copies
// it into the business's own rows on the first write -- an unlimited type's day counts as NULL, 00144's shape --
// and after that a change here no longer reaches them. Changing a value is a product decision
// (TestPreset_EveryValueIsPinned).
var presetTypes = [...]TypeConfig{
	// All six on, none needs approval -- the reference's defaults. A branch manager's crediting leave is born
	// pending all the same (Q90 (b), M17-22); that is the writer's rule, not the type's.
	{Code: WeeklyOff, Active: true},
	{Code: DayOff, Active: true},
	{Code: Annual, Active: true},
	{Code: Unpaid, Active: true},
	{Code: Sick, Active: true, FullPayDays: 15, HalfPayDays: 36},
	{Code: Maternity, Active: true, FullPayDays: 98, HalfPayDays: 0},
}

// PresetTypes is the preset's six rows, in Codes' order -- the materialiser's write order. The slice is the
// caller's own.
func PresetTypes() Types {
	out := presetTypes
	return out[:]
}

// PresetSettings is the preset's HR parameters.
func PresetSettings() Settings {
	return Settings{
		LeaveDivisor:      workweek.DefaultLeaveDivisor,
		WeeklyOffCap:      2,
		AnnualDefaultDays: 14,
		BadgeAmberDays:    3,
		HolidayCredit:     true,
	}
}

// HolidayKind is a public holiday's kind (M17-20's public_holidays.kind). It is for display only; no rule
// reads it.
type HolidayKind string

const (
	HolidayNational  HolidayKind = "national"
	HolidayReligious HolidayKind = "religious"
	HolidayPublic    HolidayKind = "public"
	HolidayInLieu    HolidayKind = "in_lieu"
)

// Holiday is one public holiday of the preset.
type Holiday struct {
	Date workweek.Date
	Name string
	Kind HolidayKind
	Paid bool
}

// The years MaltaHolidays answers for: the bounds of M17-24's "seed the year".
const (
	FirstHolidayYear = 2000
	LastHolidayYear  = 2100
)

// ErrHolidayYear is a year outside FirstHolidayYear-LastHolidayYear.
var ErrHolidayYear = errors.New("leaverules: holiday year outside 2000-2100")

// fixedHolidays are Malta's thirteen holidays on a fixed date; Good Friday is the fourteenth.
var fixedHolidays = [...]struct {
	month time.Month
	day   int
	name  string
	kind  HolidayKind
}{
	{time.January, 1, "New Year's Day", HolidayPublic},
	{time.February, 10, "St Paul's Shipwreck", HolidayReligious},
	{time.March, 19, "St Joseph's Day", HolidayReligious},
	{time.March, 31, "Freedom Day", HolidayNational},
	{time.May, 1, "Workers' Day", HolidayPublic},
	{time.June, 7, "Sette Giugno", HolidayNational},
	{time.June, 29, "St Peter and St Paul", HolidayReligious},
	{time.August, 15, "Assumption Day", HolidayReligious},
	{time.September, 8, "Victory Day", HolidayNational},
	{time.September, 21, "Independence Day", HolidayNational},
	{time.December, 8, "Immaculate Conception", HolidayReligious},
	{time.December, 13, "Republic Day", HolidayNational},
	{time.December, 25, "Christmas Day", HolidayReligious},
}

// MaltaHolidays is the preset's public holidays of year, in date order: fourteen, every one paid. Good Friday
// moves with Easter (GoodFriday); the rest have a fixed date.
func MaltaHolidays(year int) ([]Holiday, error) {
	if year < FirstHolidayYear || year > LastHolidayYear {
		return nil, ErrHolidayYear
	}
	out := make([]Holiday, 0, len(fixedHolidays)+1)
	for _, h := range fixedHolidays {
		out = append(out, Holiday{
			Date: workweek.Date{Year: year, Month: h.month, Day: h.day},
			Name: h.name,
			Kind: h.kind,
			Paid: true,
		})
	}
	out = append(out, Holiday{Date: GoodFriday(year), Name: "Good Friday", Kind: HolidayReligious, Paid: true})
	slices.SortFunc(out, func(a, b Holiday) int { return a.Date.Compare(b.Date) })
	return out, nil
}

// GoodFriday is the Friday before Easter Sunday in the Gregorian calendar: Easter by the Meeus/Jones/Butcher
// algorithm, in integers only (2026-04-03, 2027-03-26).
func GoodFriday(year int) workweek.Date {
	a := year % 19
	b, c := year/100, year%100
	d, e := b/4, b%4
	f := (b + 8) / 25
	g := (b - f + 1) / 3
	h := (19*a + b - d - g + 15) % 30
	i, k := c/4, c%4
	l := (32 + 2*e + 2*i - h - k) % 7
	m := (a + 11*h + 22*l) / 451
	month := (h + l - 7*m + 114) / 31
	day := (h+l-7*m+114)%31 + 1
	return workweek.Date{Year: year, Month: time.Month(month), Day: day}.AddDays(-2)
}
