package workweek

import "time"

// WeekOverRule is when a week is over (M17-38 T5): the overtime reader's Finished, named by every caller at its call
// site. The zero value is no rule; the reader refuses it.
type WeekOverRule int

const (
	// WeekOverUnset is no rule (the reader's ErrInvalid).
	WeekOverUnset WeekOverRule = iota
	// WeekOverCalendarSunday: the week is over once its Sunday's calendar day has ended in the business's zone --
	// from Monday 00:00 there. T5's answer (a), not chosen: no caller passes it.
	WeekOverCalendarSunday
	// WeekOverSundayBusinessDay: the week is over once the person's business day named by its Sunday has ended -- at
	// the start of the next one, the following Monday's cutoff (05:00 by default) on that Monday, in the business's
	// zone. Per person, because the cutoff is. T5 (b), the user's decision of 2026-12-24: every caller passes it.
	WeekOverSundayBusinessDay
)

// OverAt reports whether the week is over at now under rule, in the business's zone loc, with the person's cutoffs
// cutoffOf (read only by WeekOverSundayBusinessDay). ok is false for an unknown rule, a nil zone, a zero now, or a
// cutoff the answer needs that does not resolve -- the caller then knows no answer, and must not guess one.
//
// THE BUSINESS DAY'S END IS BusinessDayAt's: the Sunday business day ends at the earlier of Monday's and Tuesday's
// starts (the midnight-gap case BusinessDayAt describes), so "the week is over" and "now's business day is after
// the Sunday" never disagree (pinned by a sweep test).
func (w Week) OverAt(rule WeekOverRule, now time.Time, loc *time.Location, cutoffOf CutoffOf) (over, ok bool) {
	if loc == nil || now.IsZero() {
		return false, false
	}
	monday := w.Sunday().AddDays(1)
	switch rule {
	case WeekOverCalendarSunday:
		return !now.Before(StartOfDay(monday, loc)), true
	case WeekOverSundayBusinessDay:
		if cutoffOf == nil {
			return false, false
		}
		end, ok := dayStart(monday, loc, cutoffOf)
		if !ok {
			return false, false
		}
		after, ok := dayStart(monday.AddDays(1), loc, cutoffOf)
		if !ok {
			return false, false
		}
		if after.Before(end) {
			end = after
		}
		return !now.Before(end), true
	}
	return false, false
}
