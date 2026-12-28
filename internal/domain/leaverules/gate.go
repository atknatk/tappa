package leaverules

import "github.com/atknatk/tappa/internal/domain/workweek"

// Reason is why the gate closes a code: a key, not a sentence. The screens and the write paths word it in
// their own English (M17-17, M17-22, M17-25); the reference's wording is not copied.
type Reason uint8

// The reasons, in their priority order (HR-REF §3.3.1, §3.3.2): the first that applies wins.
const (
	NoReason Reason = iota
	// ReasonWeekLocked: the payroll week is locked (Work Hours only; M17-31 sets it, until then never).
	ReasonWeekLocked
	// ReasonPunched: the day has a punch (Work Hours only; there is no punch on a Shifts day yet).
	ReasonPunched
	// ReasonTypeOff: the business turned the type off.
	ReasonTypeOff
	// ReasonNoEmploymentType: the person's employment type is not set; every code is closed.
	ReasonNoEmploymentType
	// ReasonOnlyDayOff: not full time; Day Off is the one code open.
	ReasonOnlyDayOff
	// ReasonNoDayOffForFullTime: full time; Day Off is never open.
	ReasonNoDayOffForFullTime
	// ReasonWeeklyOffCap: the ISO week already holds the cap's weekly offs.
	ReasonWeeklyOffCap
	// ReasonAnnualUsedUp: the annual allowance is used up.
	ReasonAnnualUsedUp
	// ReasonUnpaidLocked: unpaid leave opens only once annual leave is used up or a limited type is blocked.
	ReasonUnpaidLocked
	// ReasonSickLimit: the sick limit blocks the day.
	ReasonSickLimit
	// ReasonMaternityLimit: the maternity limit blocks the day.
	ReasonMaternityLimit
)

var reasonKeys = [...]string{
	NoReason:                  "",
	ReasonWeekLocked:          "week_locked",
	ReasonPunched:             "punched",
	ReasonTypeOff:             "type_off",
	ReasonNoEmploymentType:    "no_employment_type",
	ReasonOnlyDayOff:          "only_day_off",
	ReasonNoDayOffForFullTime: "no_day_off_for_full_time",
	ReasonWeeklyOffCap:        "weekly_off_cap",
	ReasonAnnualUsedUp:        "annual_used_up",
	ReasonUnpaidLocked:        "unpaid_locked",
	ReasonSickLimit:           "sick_limit",
	ReasonMaternityLimit:      "maternity_limit",
}

// String is the reason's stable key ("" for NoReason).
func (r Reason) String() string {
	if int(r) < len(reasonKeys) {
		return reasonKeys[r]
	}
	return "unknown"
}

// Choice is the gate's answer for one code.
type Choice struct {
	Code    Code
	Enabled bool
	Reason  Reason
}

// Facts is what the gate reads about one person, one day and one side. FactsFor builds it from the records;
// the gate's table tests (LG-01…06) give it directly.
type Facts struct {
	Context  Context
	Staffing Staffing
	// Types is the business's type rows; a missing row is the preset's (Types.Config).
	Types Types
	// WeekLocked and DayPunched matter on the Actual side only (priorities 1 and 2). DayPunched is M17-22's
	// 409 set (a pending flag counts there), not Marked's countable set.
	WeekLocked, DayPunched bool
	// Active is the code of the day's live record, if any: it is never shown closed, so it can be removed.
	Active Code
	// WeeklyOffs is the person's weekly offs on the OTHER days of the day's ISO week, across all units.
	WeeklyOffs   int
	WeeklyOffCap int
	Annual       AnnualUsage
	Sick         Usage
	Maternity    Usage
}

// UnpaidOpen reports whether unpaid leave is open: once the annual allowance is used up, or once the sick or
// the maternity limit blocks the day (HR-REF §2.6) -- each condition on its own.
func (f Facts) UnpaidOpen() bool {
	return f.Annual.UsedUp() || f.Sick.Blocked || f.Maternity.Blocked
}

// Gate is the day-type gate (HR-REF §2.6's table, §3.3.2, §3.3.4): for each of the six codes, in Codes' order,
// whether it is open and, if not, the one reason that wins. Both sides call the same rule; what differs is the
// counters' filter (Marked's side) and priorities 1-2, which only the Actual side has.
//
//  1. the week is locked; 2. the day has a punch; 3. the type is off; 4. the employment type; 5. the limit.
//
// THE EMPLOYMENT GATE: full time may take Weekly Off, Annual, Unpaid, Sick and Maternity, never Day Off. Not
// full time (part time, probation) may take Day Off only -- Sick and Maternity are closed too, as in the
// reference's table. An unset type closes all six with its own reason.
//
// The day's active label is never closed, whatever else holds -- the gate asks about a new mark, and removing
// is a write the write path checks (the lock among them).
func Gate(f Facts) []Choice {
	out := make([]Choice, 0, len(codes))
	for _, c := range codes {
		r := f.reason(c)
		out = append(out, Choice{Code: c, Enabled: r == NoReason, Reason: r})
	}
	return out
}

func (f Facts) reason(c Code) Reason {
	if c == f.Active {
		return NoReason
	}
	if f.Context == Actual {
		if f.WeekLocked {
			return ReasonWeekLocked
		}
		if f.DayPunched {
			return ReasonPunched
		}
	}
	if !f.Types.Config(c).Active {
		return ReasonTypeOff
	}
	switch f.Staffing {
	case FullTime:
		if c == DayOff {
			return ReasonNoDayOffForFullTime
		}
	case NotFullTime:
		if c != DayOff {
			return ReasonOnlyDayOff
		}
		return NoReason
	default:
		return ReasonNoEmploymentType
	}
	switch c {
	case WeeklyOff:
		if f.WeeklyOffs >= f.WeeklyOffCap {
			return ReasonWeeklyOffCap
		}
	case Annual:
		if f.Annual.UsedUp() {
			return ReasonAnnualUsedUp
		}
	case Unpaid:
		if !f.UnpaidOpen() {
			return ReasonUnpaidLocked
		}
	case Sick:
		if f.Sick.Blocked {
			return ReasonSickLimit
		}
	case Maternity:
		if f.Maternity.Blocked {
			return ReasonMaternityLimit
		}
	}
	return NoReason
}

// Input is everything FactsFor reads about a person and a day.
type Input struct {
	Context  Context
	Day      workweek.Date
	Staffing Staffing
	// Records is the person's live records across all units: the day's year for the annual counter and sick,
	// and the whole history for maternity's episodes (M17-22's read.go).
	Records []Record
	// Punched is M17-27's countable punch days over the same periods (Q92 (a); Marked).
	Punched      []workweek.Date
	Entitlements []Entitlement
	Types        Types
	Settings     Settings
	WeekLocked   bool
	DayPunched   bool
}

// FactsFor derives the gate's facts from the records: the single annual counter for the day's year, the sick
// and maternity usage on the side's filter, the weekly offs of the day's ISO week across all units (HR-REF
// §2.6: the cap does not care which unit marked them) and the day's active label.
func FactsFor(in Input) Facts {
	f := Facts{
		Context:      in.Context,
		Staffing:     in.Staffing,
		Types:        in.Types,
		WeekLocked:   in.WeekLocked,
		DayPunched:   in.DayPunched,
		Active:       ActiveOn(in.Records, in.Day),
		WeeklyOffCap: in.Settings.WeeklyOffCap,
		Annual:       AnnualFor(in.Day.Year, in.Staffing, in.Entitlements, in.Settings.AnnualDefaultDays, in.Records, in.Punched),
		Sick:         UsageOn(Sick, in.Types.Config(Sick).Limit(), Marked(Sick, in.Context, in.Records, in.Punched), in.Day),
		Maternity:    UsageOn(Maternity, in.Types.Config(Maternity).Limit(), Marked(Maternity, in.Context, in.Records, in.Punched), in.Day),
	}
	week := workweek.WeekOf(in.Day)
	for _, d := range days(in.Records, func(r Record) bool { return r.Code == WeeklyOff && in.Context.counts(r.Status) }) {
		if week.Contains(d) && d.Compare(in.Day) != 0 {
			f.WeeklyOffs++
		}
	}
	return f
}

// WeeklyOffsFit is the multi-day form of the weekly-off cap (Shifts' "apply to these days", M17-23): in every
// ISO week the adding days touch, the person's other weekly offs (all units, the side's filter) plus the
// adding days of that week stay within the cap. A day already a weekly off and added again counts once.
func WeeklyOffsFit(side Context, records []Record, adding []workweek.Date, weeklyOffCap int) bool {
	add := make(map[workweek.Date]bool, len(adding))
	perWeek := make(map[workweek.Week]int)
	for _, d := range adding {
		if !add[d] {
			add[d] = true
			perWeek[workweek.WeekOf(d)]++
		}
	}
	for _, d := range days(records, func(r Record) bool { return r.Code == WeeklyOff && side.counts(r.Status) }) {
		if add[d] {
			continue
		}
		if _, touched := perWeek[workweek.WeekOf(d)]; touched {
			perWeek[workweek.WeekOf(d)]++
		}
	}
	for _, n := range perWeek {
		if n > weeklyOffCap {
			return false
		}
	}
	return true
}
