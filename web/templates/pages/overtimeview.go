package pages

import "strconv"

// OvertimeView is the Overtime page (M17-40): a payroll month of people, each week's signed balance and the month's
// result, the window note, and the month's two totals. Every figure is a string the handler printed from the overtime
// reader's minutes; the template computes nothing.
type OvertimeView struct {
	PanelChrome
	// Connected: the business is connected to its system of record (M17-55, U9) -- the page says its figures are for
	// information, above the board, so a month's step neither repeats nor loses it.
	Connected bool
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
	// Person is the one person the page was opened for (?person=), "" for everybody in the view.
	Person string
	// Where is the view's name in the sentences: "all branches" for head office, the branch's name for a branch.
	Where string
	// Window is choice 8's window note (T5 (b), T6 (a)): the month's run of days, where the hours are counted, and
	// when a week is counted. "" draws none.
	Window string
	// Totals is T20 (a)'s summary and footer; nil draws neither (a month past the read cap, or no row).
	Totals *OvertimeTotalsView
	// Gaps is T18 (a)'s warning (choice 12): the view's rows whose card leaves their overtime off, with what is missing.
	// Built from the rows alone, so a branch's lists only its own people.
	Gaps []OvertimeGapView
	// Weeks are the weeks the month owns, as column heads.
	Weeks []OvertimeWeekHead
	Rows  []OvertimeRowView
}

// OvertimeTotalsView is T20 (a): the month's overtime and its deductions as two totals -- each the sum of the people's
// own month figure of that kind, never netted against each other (one person's overtime does not cancel another's
// shortfall) -- each with the number of people it adds. When a counted month is not computed (T8 (a)) both figures are
// "—" and the people lines are "" (not drawn).
type OvertimeTotalsView struct {
	Overtime, Deductions             OvertimeFigure
	OvertimePeople, DeductionsPeople string
	// Incomplete: a counted person's month has records no business day took.
	Incomplete bool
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
	// NoPunches is the no_punches exemption: no deduction.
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
	// Credit is T17 (a)'s line under the balance: the week's credit days as one count, of no kind ("2 credit days");
	// "" draws none.
	Credit string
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
