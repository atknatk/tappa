package pages

// The Shifts page's editing half (M17-17; PAGES §A.7, §A.7.1, §A.7.2, §A.10): the cell editor (a fragment the cell's
// button fetches), the Add Employee dialog, and the messages the page script shows before a press. Every sentence is
// the server's: the script carries none of its own (it reads them from data attributes), so its words and the
// server's cannot drift apart.

// ShiftsEditing is the page's editing half: On only when the editor is wired, a unit is selected and the member may
// plan it (ActShiftPlan). In a locked week the Add Employee button is drawn closed with its reason and no script loads.
type ShiftsEditing struct {
	On bool
	// CoverOn: the member may also search for a cover (ActCoverSearch on the unit's venue).
	CoverOn bool
	// Action is the replace-of-days POST; CoverSearchHref the search's GET for this unit's week.
	Action          string
	CoverSearchHref string
	// Location and Department are the unit's pair as the press sends it ("" department: a venue unit).
	Location, Department string
	Days                 [7]ShiftDayPick
	Messages             ShiftEditMessages
}

// Scripted reports whether the page loads its scripts: an open week with an editor. A locked week has no editor (its
// cells are not buttons, M17-16), so it loads nothing and keeps the panel's unwidened policy.
func (v ShiftsView) Scripted() bool { return v.Editing.On && v.Selected && !v.Locked && !v.Failed }

// ShiftEditMessages are the sentences the page script shows itself (PAGES §A.7.1, §A.7.2: the client's checks), the
// toast after a save and the fallback when no answer came.
type ShiftEditMessages struct {
	NoDay, WeeklyOffCap, SameEnds, NoEmployee, NoRows, Failed, Saved string
}

// ShiftDayPick is one "Apply to these days" chip.
type ShiftDayPick struct {
	Label, ISO string
	Checked    bool
}

// ShiftTimeRow is one start → end row of the editor ("HH:MM").
type ShiftTimeRow struct{ Start, End string }

// ShiftDayTypeView is one of the six day-type buttons.
type ShiftDayTypeView struct {
	// Code is the label's code; Word its word; BadgeKind the code again for the badge's modifier.
	Code, Word string
	Open       bool
	// Reason is a closed button's sentence (a tooltip and its screen-reader description); ReasonID the description's id.
	Reason, ReasonID string
	Pressed          bool
	// Count is the counter badge ("3/14", "→ 12/09", "Used"; "" none), CountTone "", "amber" or "red", CountHint its
	// tooltip.
	Count, CountTone, CountHint string
}

// ShiftOtherLine is one line of "Also scheduled at other branches this week" (Q85 (a)): the day, the unit and what the
// person has there -- times, a label's word, or "Day marked" for a label outside the reader's view.
type ShiftOtherLine struct {
	Day, Unit, What string
}

// ShiftEditorView is the cell editor fragment.
type ShiftEditorView struct {
	// Problem draws only a short problem sheet (a person the grid does not draw, a locked week, a unit outside the scope).
	Problem, ProblemTitle string
	Title                 string
	Action                string
	Employee              string
	Location, Department  string
	Types                 []ShiftDayTypeView
	// TypesNote is a sentence drawn under the day types when none of them is the reader's to press (another branch's
	// person, or labels not available).
	TypesNote string
	// Current is the unit's own label of the day ("" none) and CurrentWord its word.
	Current, CurrentWord string
	Rows                 []ShiftTimeRow
	Days                 [7]ShiftDayPick
	Others               []ShiftOtherLine
	// HalfPay is the amber half-pay warning (head office only).
	HalfPay string
	// WeeklyOffs are the week's weekly-off days the reader may see (ISO, space-separated) and WeeklyOffCap the cap:
	// the script's own check before a press.
	WeeklyOffs   string
	WeeklyOffCap int
	Messages     ShiftEditMessages
}

// ShiftCoverPerson is one search result: the three limited fields and the id.
type ShiftCoverPerson struct {
	ID, Name, Code, Department string
}

// Sub is the selected card's second line: "{code} · {department}", either half dropped when it is empty.
func (p ShiftCoverPerson) Sub() string {
	switch {
	case p.Code != "" && p.Department != "":
		return p.Code + " · " + p.Department
	case p.Code != "":
		return p.Code
	}
	return p.Department
}

// ShiftCoverResultsView is the search's fragment: a hint, a problem, no match, or at most twenty people.
type ShiftCoverResultsView struct {
	Hint, Problem string
	Query         string
	People        []ShiftCoverPerson
}
