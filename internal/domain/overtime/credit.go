package overtime

import "github.com/atknatk/tappa/internal/domain/workweek"

// LeaveDay is one calendar day of an APPROVED leave record. Pending and planned records never reach this
// step (Ç4; HR-REF §3.4/9) -- the caller reads approved records only. Rest is the day class's verdict
// (leaverules.ClassOf: weekly off and day off); a rest day never credits.
//
// No tier and no type: unpaid leave and every tier of paid leave credit a WHOLE day (OT-07, OT-09), so the
// arithmetic needs neither, and leaving them out keeps the output free of health data (card choice 13).
type LeaveDay struct {
	Day  workweek.Date
	Rest bool
}

// Credits is what a week's credit days are counted from. Every date is a calendar date.
type Credits struct {
	// Leave is the approved leave records' days; a day may appear more than once.
	Leave []LeaveDay
	// Punched is the days whose leave was punched (the parity run's Day.LeaveOnPunchedDay): such a day's
	// leave credits nothing (Q92 (a)). It does not touch a holiday (T4 (a)).
	Punched []workweek.Date
	// HolidayCredit is the business's holiday credit setting (hr_settings.holiday_credit, Q69 (a)).
	HolidayCredit bool
	// Holidays is the business's live paid holidays (paid, not deleted). A holiday on a rest-labelled day or a
	// weekend credits too (Q89 (a): every paid holiday).
	Holidays []workweek.Date
}

// CreditDays counts w's credit days: the days of w inside the employment window (Q89's "while employed",
// applied to leave as well) that are a paid holiday (when the setting is on) or a non-rest leave day not
// punched. A day counts once however many records, or a holiday and a leave record, cover it. The answer is
// 0 to 7. Dates are compared in their normal form (AddDays(0)), so an out-of-range literal is its real day.
//
// A PUNCHED HOLIDAY STILL CREDITS (T4 (a), Q89 (a)): the obligation drops by a day and the hours worked that
// day go to overtime. Only leave loses its credit on a punched day (Q92 (a)).
func CreditDays(w workweek.Week, e workweek.Employment, c Credits) int {
	punched := make(map[workweek.Date]bool, len(c.Punched))
	for _, d := range c.Punched {
		punched[d.AddDays(0)] = true
	}
	credited := make(map[workweek.Date]bool, 7)
	if c.HolidayCredit {
		for _, d := range c.Holidays {
			credited[d.AddDays(0)] = true
		}
	}
	for _, l := range c.Leave {
		if d := l.Day.AddDays(0); !l.Rest && !punched[d] {
			credited[d] = true
		}
	}
	n := 0
	for _, d := range w.Days() {
		if credited[d] && employedOn(e, d) {
			n++
		}
	}
	return n
}

// employedOn is whether d is inside the window: on or after the hire date and on or before the termination
// date, each open when not recorded. A reversed window holds no day (workweek.Employment's rule).
func employedOn(e workweek.Employment, d workweek.Date) bool {
	if !e.Hire.Zero() && !e.Termination.Zero() && e.Termination.Before(e.Hire) {
		return false
	}
	return (e.Hire.Zero() || !d.Before(e.Hire)) && (e.Termination.Zero() || !d.After(e.Termination))
}
