package pages

// shiftsview.go -- the Shifts page's view (M17-16; docs/plan/m17-ik.md M17-16, PAGES §A.2-§A.6, HR-REF §2.9,
// §2.11). Every figure is the server's: the handler hands this file words and numbers already printed
// (shiftplan.FormatScreen), and the template decides nothing but the markup.
//
// TWO VIEWS, ONE PAGE (the card's choice): the source's back-office and branch-app views are read from the
// membership's mode. A branch manager (mode 'locations') reads the weekly column as "Sum" and gets no Fixed, no
// Overtime and no column menu (PAGES §A.10, §A.11); the owner and head office read "Planned Hours" and the two
// columns the menu turns on and off. The layout's width rules are M17-17's.

import "strings"

// ShiftsView is the Shifts section.
type ShiftsView struct {
	PanelChrome
	// Available is false when the panel has no grid reader: the page says the plan is not available.
	Available bool
	// Failed: the grid could not be read ("Failed to load shift schedule" and Retry, PAGES §A.6).
	Failed    bool
	RetryHref string
	Picker    ShiftsPicker
	// Selected is false while no unit is chosen: the "Select a unit" state and an open picker (M17-10).
	Selected bool
	UnitName string
	Week     ShiftsWeekNav
	// Locked: the week's plan has locked -- the band, the lock mark beside the range, and no cell is a button.
	Locked bool
	// CanPlan: the matrix lets the member plan this unit (ActShiftPlan); without it no cell is a button.
	CanPlan bool
	// BranchView: the weekly column is "Sum", and there is no Fixed, no Overtime and no column menu.
	BranchView bool
	// ShowFixed and ShowOvertime are the column menu's state (head office only).
	ShowFixed, ShowOvertime bool
	// FixedTip and OvertimeTip are the two headers' hints (M17-39 choice 8, T12 (a)), drawn as the headers' descriptions
	// and as the legend under the grid, as Work Hours' hints are: this page's Fixed is the plan's budget, not Work Hours'
	// obligation, so each column says what it is. The figures are M17-16's.
	FixedTip, OvertimeTip string
	Columns               ShiftsColumns
	Days                  [7]ShiftsDayHead
	Rows                  []ShiftsRow
	Footer                ShiftsFooter
	LogHref               string
	// Export is the "Export PDF" menu's two addresses (M17-18): drawn once a unit is selected.
	Export ShiftsExport
	// Tools are the bulk tools (M17-15): drawn only for a member who may plan the unit.
	Tools ShiftsTools
	// Editing is the page's editing half (M17-17, shifteditview.go).
	Editing ShiftsEditing
}

// ShiftsExport is the selected week's two PDF variants (M17-18, PAGES §A.9).
type ShiftsExport struct {
	// Totals is the manager's file (Total Hours and Daily Total); Share the staff's (the schedule alone).
	Totals, Share string
}

// ShiftsPicker is the unit picker: venues as groups, each venue's own unit first, then its departments.
type ShiftsPicker struct {
	Action string
	// Week is the Monday being looked at (ISO), so the press returns to the same week; "" for this week.
	Week string
	// Open draws the picker open: no unit is selected.
	Open   bool
	Groups []ShiftsUnitGroup
}

// ShiftsUnitGroup is one venue's units.
type ShiftsUnitGroup struct {
	// Location is the venue's id: the group's key (two venues may share a name).
	Location string
	Venue    string
	Options  []ShiftsUnitOption
}

// ShiftsUnitOption is one unit.
type ShiftsUnitOption struct {
	ID, Label string
	Selected  bool
}

// ShiftsWeekNav is the week's navigation (PAGES §A.2): Last / This / Next Week, the two arrows, the range and a date
// box that the server turns into its Monday.
type ShiftsWeekNav struct {
	// Range is "15 Jun — 21 Jun" (en-GB).
	Range                        string
	LastHref, ThisHref, NextHref string
	PrevHref, ForwardHref        string
	Action, Unit, Monday         string
	IsLast, IsThis, IsNext       bool
}

// ShiftsColumns is the column menu (head office): a disclosure holding one form of two checkboxes.
type ShiftsColumns struct {
	// Unit and Week are where the press returns: the same unit's same week.
	Action, Unit, Week string
}

// ShiftsDayHead is one day's column heading: "Mon 15 Jun".
type ShiftsDayHead struct {
	Label string
	ISO   string
}

// ShiftsRow is one person.
type ShiftsRow struct {
	ID, Initials, Name string
	// Sub is the position, else the code.
	Sub string
	// Visitor is the home unit's tag ("· Venue · Department"), "" for the home staff.
	Visitor string
	// CardHref links the person's card; "" when the card is outside the view (a limited visitor).
	CardHref string
	Zebra    bool
	Cells    [7]ShiftsCell
	Planned  string
	// Fixed and Overtime are "—" for a person with no contract.
	Fixed, Overtime string
}

// ShiftsCell is one day of one person. Exactly one of Chips, Label and NotPlanned is drawn, in that priority (M17-23
// choice 5: the unit's slices › the person's label › "Not planned"; ADR 0052 "M17-23 uygulama notu").
type ShiftsCell struct {
	// Label is the person's label kind ("weekly_off" ...) and LabelText its word. The cell draws it only when the unit
	// has no slice of the day (M17-23 choice 5: the unit's slices › the person's label › "Not planned").
	Label, LabelText string
	// Chips are the day's slices, "HH:MM - HH:MM", by start; Total the day's total ("8h 0m").
	Chips []string
	Total string
	// Press: the cell is a keyboard-reachable button (an open week and the plan act); Name its accessible name,
	// "Edit Maria Borg, Mon 15 Jun".
	Press bool
	Name  string
	ISO   string
	// EditorHref is the editor fragment's GET (M17-17); "" when no editor opens (the button is then inert).
	EditorHref string
}

// NotPlanned reports the third priority: no label and no slice (PAGES §A.14/6: never "Day Off").
func (c ShiftsCell) NotPlanned() bool { return c.Label == "" && len(c.Chips) == 0 }

// ShiftsFooter is the footer (PAGES §A.4, §A.14/7): the counts, the average, the totals of the open columns and the
// per-day totals.
type ShiftsFooter struct {
	Summary, Average string
	Planned          string
	Fixed, Overtime  string
	Days             [7]string
}

// ShiftsLogView is the shift log (HR-REF §2.2, §2.11): the plan's entries in the view, newest first, at most the last
// hundred, with the date range, the writer and the kind as filters.
type ShiftsLogView struct {
	PanelChrome
	Available bool
	// Ignored names the filters that could not be read and were left out ("Type", "From and To"), joined -- the log
	// is filtered by the others. Empty: every filter given was read.
	Ignored []string
	// Failed: the log could not be read.
	Failed    bool
	RetryHref string
	Action    string
	// From and To are the range as entered (ISO dates; both inclusive).
	From, To string
	Writers  []ShiftsLogOption
	Kinds    []ShiftsLogOption
	Entries  []ShiftsLogEntry
	// Shown is how many entries are drawn, as a word of digits.
	Shown    string
	BackHref string
}

// ShiftsLogOption is one choice of a filter.
type ShiftsLogOption struct {
	Value, Label string
	Selected     bool
}

// ShiftsLogEntry is one parent entry: when, what, where, who, and what it did.
type ShiftsLogEntry struct {
	At, Kind, Unit, Writer, Summary string
	Children                        []ShiftsLogChild
	// Labels are the entry's day label lines (M17-23 choice 7).
	Labels []ShiftsLogLabel
}

// ShiftsLogLabel is one day label an entry marked or removed: "Marked Weekly Off" -- or, for a record out of the
// reader's view, "Day label changed" -- with the person and the day.
type ShiftsLogLabel struct {
	Words, Employee, Day string
}

// ShiftsLogChild is one row an entry added or removed.
type ShiftsLogChild struct {
	Kind, Employee, Day, Times string
}

// shiftsIgnoredSentence names only the filters the log left out: the others were applied.
func shiftsIgnoredSentence(ignored []string) string {
	if len(ignored) == 1 {
		return "The " + ignored[0] + " filter could not be read, so the log below leaves it out."
	}
	names := strings.Join(ignored[:len(ignored)-1], ", ") + " and " + ignored[len(ignored)-1]
	return "The " + names + " filters could not be read, so the log below leaves them out."
}
