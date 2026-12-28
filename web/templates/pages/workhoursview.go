package pages

// workhoursview.go -- the Work Hours page's view (M17-34; docs/plan/m17-ik.md M17-34, PAGES §B.2-§B.6, §B.10-§B.12).
// Every figure is the server's: the handler hands this file words and numbers already printed
// (shiftplan.FormatScreen), the rows in the reader's order and the footer already summed, and the template decides nothing
// but the markup (choice 16: no script adds a number).
//
// FAZ D'S SUBSET: the grid carries the days and Total. M17-39 adds Fixed Hours, Overtime, Planned Hours and Difference
// (WorkHoursColumns): each drawn when the grid read it and head office's column menu does not hide it. M17-35's day
// modal makes a cell a button when the panel has the day reader (WorkHoursCell.DayHref).

import "github.com/atknatk/tappa/web/templates/components"

// WorkHoursView is the Work Hours section.
type WorkHoursView struct {
	PanelChrome
	Picker ShiftsPicker
	// Selected is false while no unit is chosen: the picker open and no grid (M17-10's hand-over note).
	Selected bool
	UnitName string
	Week     ShiftsWeekNav
	// Failed: the grid could not be read ("Try again").
	Failed    bool
	RetryHref string
	// TooMany: the read passed the row cap -- no figure is drawn, the page says why (200).
	TooMany bool
	// LabelsFailed: the leave read failed -- the figures stand and the page says the leave badges are missing.
	LabelsFailed bool
	// Unbucketed is the week's line about records no business day took ("" none).
	Unbucketed string
	Lock       WorkHoursLock
	// Mode is the page's Week / Custom switch (M17-36 choice 7).
	Mode   WorkHoursMode
	Days   [7]ShiftsDayHead
	Rows   []WorkHoursRow
	Footer WorkHoursFooter
	// Columns is M17-39's four columns and the menu.
	Columns WorkHoursColumns
	// DayModal: the cells open the day modal (M17-35) -- the page loads its script and draws the dialog.
	DayModal bool
	// Connected: the business is connected to its system of record (M17-55, U9) -- the page says its figures are for
	// information, under the toolbar, whatever the board below draws.
	Connected bool
}

// WorkHoursShown is which of M17-39's four columns a table draws -- the header, every row and the footer alike, so
// the table stays rectangular.
type WorkHoursShown struct {
	Fixed, Overtime, Planned, Difference bool
}

// WorkHoursColumns is M17-39's four columns (choices 1, 2, 3, 5, 7): each drawn only when the grid read it and the
// menu does not hide it.
type WorkHoursColumns struct {
	Shown WorkHoursShown
	// FixedTip and OvertimeTip are the two headers' hints, drawn as the headers' descriptions and as the legend under
	// the grid (a hover title alone reaches no touch screen).
	FixedTip, OvertimeTip string
	// Unread is the status line of a month whose read passed its cap: neither Fixed Hours nor Overtime is drawn ("" none).
	Unread string
	// Menu is head office's column menu (choice 5); nil draws none (a branch's view has a fixed set, T16 (a)).
	Menu *WorkHoursMenu
}

// WorkHoursMenu is the column menu: the member's own preference, one checkbox a column. The press returns to the same
// unit's same week.
type WorkHoursMenu struct {
	Action, Unit, Week string
	Checked            WorkHoursShown
}

// WorkHoursSigned is a signed duration as printed ("+5h 0m", "-13h 0m", "0h 0m", "—"): the sign is always text, and
// Negative draws it in tomato as well (the colour never says it alone).
type WorkHoursSigned struct {
	Text     string
	Negative bool
}

// WorkHoursLock is the week lock as the page draws it: head office's toolbar button, and the page-level band.
type WorkHoursLock struct {
	Locked bool
	// Band draws the band (role="status"): a locked week for everybody; an open week for a branch manager, who has no
	// button (FD-15).
	Band     bool
	Sentence string
	// Late is the band's late-record sentence ("" in an open week).
	Late string
	// Press draws head office's Lock / Locked button (ActWeekLock). An open week's press opens the confirmation (a
	// GET form), a locked week's unlocks it (one step, PAGES §B.6).
	Press        bool
	ConfirmHref  string
	UnlockAction string
	Unit, Week   string
}

// WorkHoursRow is one person.
type WorkHoursRow struct {
	ID, Initials, Name string
	// Sub is the position, else the code.
	Sub string
	// Visitor is the home unit's tag ("Visitor · Sliema"), "" for the home staff.
	Visitor string
	// CardHref links the person's card; "" when the card is outside the view.
	CardHref string
	Zebra    bool
	// NotInSnapshot: the week is locked and the lock's figures do not hold the person -- drawn live, in no footer.
	NotInSnapshot bool
	Cells         [7]WorkHoursCell
	Total         string
	// Elsewhere is a home row's minutes at other units this week ("" none): never in a total.
	Elsewhere string
	// Incomplete is the screen-reader words of the row's "Incomplete" mark beside Total ("2 records couldn't be placed
	// in a work day"): the person has records no business day took, so the total leaves them out. "" draws no mark.
	Incomplete string
	// Shown is the table's columns (the page's WorkHoursColumns.Shown; the day modal's refreshed row carries the same
	// set, so the row keeps the table's columns).
	Shown WorkHoursShown
	// Fixed is the week's obligation ("40h 0m"; "—" none). Overtime is signed, and OvertimeHint is T13 (a)'s note under
	// it ("week not over", "started or left mid-week"; "" none).
	Fixed        string
	Overtime     WorkHoursSigned
	OvertimeHint string
	// Planned is the unit's planned week ("—" no plan); Difference is Total less it, signed ("—" no plan).
	Planned    string
	Difference WorkHoursSigned
}

// WorkHoursCell is one business day of one row. Exactly one of Worked, Leave and None is drawn, in that order (card
// choice 6).
type WorkHoursCell struct {
	// Worked is the duration chip ("8h 0m"; "0h 0m" for a day of only pending records).
	Worked string
	// Leave is the leave label kind ("annual" ...) and LeaveText its word; LeavePending adds the ⏳.
	Leave, LeaveText string
	LeavePending     bool
	// Corner is the corner badge's visible text ("" none); CornerTone is "pending", "odd" or "normal"; CornerSR its
	// screen-reader words when the visible text is a bare number.
	Corner, CornerTone, CornerSR string
	// Review is the ring's screen-reader words ("2 to review"; "" no ring).
	Review string
	// Elsewhere is the day's box on a home row: the venues' names (or "Elsewhere") and the minutes.
	ElsewhereVenues, ElsewhereMinutes string
	// DayHref opens the day modal on the unit's punches, ElsewhereHref on the elsewhere box's ("" not a button).
	DayHref, ElsewhereHref string
	// Label is the button's accessible name's day ("Mon 15 Jun").
	Label string
}

// None reports the third priority: no worked chip and no leave badge.
func (c WorkHoursCell) None() bool { return c.Worked == "" && c.Leave == "" }

// WorkHoursFooter is the day totals and the week's total: the rows' sums, NotInSnapshot rows left out.
type WorkHoursFooter struct {
	Days  [7]string
	Total string
	// Incomplete draws the "Incomplete" mark beside the week's total: some records of the week went into no business
	// day, so the total leaves them out (the page's status line says how many).
	Incomplete bool
	// Summary is "3 people".
	Summary string
	// Shown is the table's columns; each sum is the drawn values', sign kept, "—" when no row has one.
	Shown      WorkHoursShown
	Fixed      string
	Overtime   WorkHoursSigned
	Planned    string
	Difference WorkHoursSigned
}

// WorkDayPageView is the day modal drawn as a page (a request without the script, M17-35).
type WorkDayPageView struct {
	PanelChrome
	Day components.WorkDayView
}

// WorkDayManualPageView is the day modal's manual dialog as a page, for a request without the script (M17-30).
type WorkDayManualPageView struct {
	PanelChrome
	Dialog components.WorkDayManualView
}

// WorkHoursLockView is head office's confirmation before a week is locked: the week, the unit and the pre-lock list
// (internal/domain/worklock's Open -- its one definition; this page draws it).
type WorkHoursLockView struct {
	PanelChrome
	UnitName, Range string
	// Items are the list's counts in the card's order; Nothing is "Nothing is open." Failed: the list could not be read
	// (the press still works -- locking with open items is allowed, and so is locking without the list).
	Items   []WorkHoursOpenItem
	Nothing bool
	Failed  bool
	Action  string
	Unit    string
	Week    string
	Back    string
}

// WorkHoursOpenItem is one line of the pre-lock list.
type WorkHoursOpenItem struct {
	Label string
	Count string
}

// WorkHoursMode is the Week / Custom switch and the export's two forms (M17-36 choice 7). In Custom the page draws no
// grid, no week navigation and no lock: a free range is exported, never drawn.
type WorkHoursMode struct {
	Custom bool
	// WeekHref and CustomHref are the switch's two links for the unit.
	WeekHref, CustomHref string
	// ExportHref is Week's export of the drawn week.
	ExportHref string
	// Action, Unit, From and To are Custom's form: the export's route, the unit, and the dates shown (this week by
	// default).
	Action, Unit, From, To string
}
