// Package overtime is the pure arithmetic of the overtime engine (M17-38, ADR 0052): a week's balance against
// the weekly contract less leave credit, a month's net over the weeks it owns (the Thursday rule), who has an
// obligation and why not, and which calendar days credit a leave day.
//
// It imports the standard library and workweek only (TestOvertime_LinksOnlyTheStandardLibraryAndWorkweek),
// names no float (TestOvertime_HasNoFloat): minutes are integers and a contract is workweek.CentiHours. The
// time zone and "now" are never read here: whether a week is over is an input (Input.Finished), decided by the
// caller (card choice 9, an open question -- T5).
//
// THE ONLY CALLER IN PRODUCT CODE IS THE WORK HOURS READER (card choice 1): the Work Hours columns and the
// Overtime page call that reader, never Week or Month themselves, so the two screens cannot disagree
// (HR-REF §4.7/10).
//
// NO PERSONAL DATA: the output carries counts and minutes, never a leave type, a reason or a name (card choice
// 13; ADR 0053 §2.2's health-data rule).
package overtime

// PayType is a pay period's type, the values employees' pay periods store (M17-05).
type PayType string

// The pay types. Only a monthly period carries an obligation.
const (
	PayMonthly PayType = "monthly"
	PayHourly  PayType = "hourly"
	PayDaily   PayType = "daily"
)

// EmploymentType is the card's employment type (employees.employment_type); the empty value is "not set".
type EmploymentType string

// The employment types. Only full time carries an obligation (T2 (a): probation is its own type and does not).
const (
	FullTime  EmploymentType = "full_time"
	PartTime  EmploymentType = "part_time"
	Probation EmploymentType = "probation"
)

// Reason says why a week carries no obligation -- a closed set (T3 (a)). The zero value is "eligible".
type Reason string

// The reasons, in the order Eligibility tests them.
const (
	// NoPayType: no pay period is in force on the week's Monday (T11 (a)).
	NoPayType Reason = "no_pay_type"
	// Hourly and Daily: the period in force is paid by the hour or the day.
	Hourly Reason = "hourly"
	Daily  Reason = "daily"
	// NotFullTime: part time, probation or not set (T2 (a), T3 (a) -- a named deviation from the reference,
	// which leaves part time without a reason).
	NotFullTime Reason = "not_full_time"
	// NoFixedHours: no weekly contract (fixed_hours 0 or not set). Overtime would be silent otherwise
	// (HR-REF §4.7/15); the reason is named instead.
	NoFixedHours Reason = "no_fixed_hours"
	// IneligibleWhenLocked: a locked week whose frozen eligibility bit is off while the live read has no reason of its
	// own (T10 (a)): the snapshot keeps the bit, never the reason (ADR 0053 §3.2), so the week says only that it was not
	// eligible at the lock.
	IneligibleWhenLocked Reason = "ineligible_when_locked"
)

// Exemption is a month-level exception to the deficit. The zero value is "none".
type Exemption string

// NoPunches: an eligible person with no punch at all in the month's read window is not charged a deficit
// (MN-11 (a)).
const NoPunches Exemption = "no_punches"

// State is where a week stands. The zero value is Settled.
type State int

const (
	// Settled: the week is over and the person was employed in it; it counts in the month's net.
	Settled State = iota
	// NotOver: the week is not finished; its figures are shown but stay out of the net (HR-REF §4.7/12).
	NotOver
	// NotEmployed: no day of the week is inside the employment window; it is not scored at all.
	NotEmployed
	// NotComputed: the week was locked before Phase E (its snapshot has no figures, figures_version NULL; T8 (a)). It is
	// not scored -- the live read is not its figure (ADR 0053 §2.2) -- and the month it is in has no net until the week
	// is locked again.
	NotComputed
)
