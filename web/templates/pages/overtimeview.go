package pages

import "strconv"

// OvertimeView is the Overtime page (M17-40): a payroll month of people, each week's signed balance and the month's
// result. Every figure is a string the handler printed from the overtime reader's minutes; the template computes
// nothing, and draws no footer, no summary and no credit line (Bekleyen: T20, T17).
type OvertimeView struct {
	PanelChrome
	// Month is the month's label ("June 2026"); Step is its stepper.
	Month string
	Step  OvertimeStep
	// NoView is a branch manager with no branch chosen: an empty page, and no reader was asked.
	NoView bool
	// Failed is a read that failed: the retry sentence, no table.
	Failed    bool
	RetryHref string
	// TooMany is the reader's refusal of a month past the read cap: rows, and no figure.
	TooMany bool
	// Pending is a branch's view: the rows are drawn and the figures are not (Bekleyen: T6, T9 -- the branch view's
	// minutes and credit wait on the user's answers, as on Work Hours' Fixed and Overtime columns).
	Pending bool
	// Person is the one person the page was opened for (?person=), "" for everybody in the view.
	Person string
	// Where is the view's name in the sentences: "all branches" for head office, the branch's name for a branch.
	Where string
	// Gaps is T18 (a)'s warning (choice 12): the view's rows whose card leaves their overtime off, with what is missing.
	// Built from the rows alone, so a branch's lists only its own people.
	Gaps []OvertimeGapView
	// Weeks are the weeks the month owns, as column heads.
	Weeks []OvertimeWeekHead
	Rows  []OvertimeRowView
}

// OvertimeGapView is one person of the data-quality warning: their card's address ("" when the card does not open
// for the view: the name is drawn unlinked) and the missing fields ("no pay type, no contract hours").
type OvertimeGapView struct {
	Name, Href, What string
}

// OvertimeStep is the month stepper: the month before and after, as page addresses.
type OvertimeStep struct {
	PrevHref, NextHref string
}

// OvertimeWeekHead is one week column's head: "1 Jun — 7 Jun".
type OvertimeWeekHead struct {
	Range string
}

// OvertimeRowView is one person's row.
type OvertimeRowView struct {
	ID   string
	Name string
	// CardHref links the name to the person card when the card opens for the view; "" draws the name unlinked.
	CardHref string
	// Who is "{code} · {home unit}", "—" for a missing part.
	Who string
	// Units is choice 10's line naming the units of a person who worked at more than one this month; "" draws the row
	// plain, anything else draws it amber.
	Units string
	// Ineligible is the merged cell's sentence for a person whose month carries no obligation ("Not eligible —
	// paid hourly"); "" for an eligible month.
	Ineligible string
	Cells      []OvertimeCellView
	Net        OvertimeFigure
	// NetIncomplete marks a net over a week with records no business day took.
	NetIncomplete bool
	// NoPunches is the no_punches exemption: no shortfall was charged.
	NoPunches bool
	// NetNotComputed is the month's sentence when a week of it was locked before Phase E (T8 (a)); "" otherwise.
	NetNotComputed string
}

// OvertimeCellView is one week of a row.
type OvertimeCellView struct {
	OvertimeFigure
	// Partial: employed for part of the week (it can add overtime, never a shortfall).
	Partial bool
	// Incomplete: some record of the week took no business day.
	Incomplete bool
	// Hint is the week's worked, due and leave-credit minutes, in words.
	Hint string
	// Href opens the person's home unit's week on Work Hours; "" when there is none to open.
	Href string
}

// OvertimeFigure is a printed figure and its tone.
type OvertimeFigure struct {
	Text string
	// Tone is "neg" (a shortfall: tomato, with its minus in the text), "none" (zero, a dash, a week that is not
	// over: muted) or "" (ink).
	Tone string
}

// overtimeGapsTitle is the warning's title for n people.
func overtimeGapsTitle(n int) string {
	if n == 1 {
		return "1 person's card is missing a field overtime needs"
	}
	return strconv.Itoa(n) + " people's cards are missing a field overtime needs"
}
