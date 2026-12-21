package pages

// shiftbulkview.go -- the Shifts page's bulk tools and their answer page (M17-15; docs/plan/m17-ik.md M17-15, PAGES
// §A.3, §A.7.3-§A.7.5, §A.14/1, /2, /10, /11): Copy to next, Save template, Apply template (and a template's
// deletion), and the page a press answers with -- the counts, the conflicts with their overwrite and skip choices, or
// the one sentence of a refusal. Every word is the handler's; the template decides only the markup. Nothing here runs a
// script (the panel's policy allows none on the Shifts page): the menus are <details>, the choices are forms.

import "github.com/atknatk/tappa/web/templates/components"

// ShiftsTools are the bulk tools of a selected unit's week, drawn only for a member who may plan it (ActShiftPlan).
type ShiftsTools struct {
	Show bool
	// Unit is the page's ?unit= value (the back link); Location and Department ("" for a venue unit) the unit's pair.
	Unit, Location, Department string
	// Week and NextWeek are the shown week's and the next week's Mondays (ISO); WeekRange and NextRange their ranges.
	Week, NextWeek       string
	WeekRange, NextRange string
	CopyHref, SaveHref   string
	ApplyHref            string
	DeleteHref           string
	// Locked: the shown week's plan has locked (Apply is closed, Save is free -- HR-REF §2.5); NextLocked the next
	// week's (Copy to next is closed).
	Locked, NextLocked bool
	// Branch: the help text says "your branch" rather than "the selected unit" (PAGES §A.7.3).
	Branch    bool
	Templates []ShiftsTemplateOption
	// TemplatesFailed: the list could not be read; the menu says so and offers nothing to apply.
	TemplatesFailed bool
}

// ShiftsTemplateOption is one live template of the unit (PAGES §A.14/10: its week and its worked and label slots).
type ShiftsTemplateOption struct {
	ID, Name string
	// Slots is "5 shifts · 2 day labels"; Source "from 15 Jun — 21 Jun".
	Slots, Source string
}

// ShiftsBulkView is the answer to a bulk press.
type ShiftsBulkView struct {
	PanelChrome
	Tone    components.Tone
	Heading string
	Lines   []string
	// Conflicts are check mode's days, each with the people whose day there already holds the unit's plan.
	Conflicts []ShiftsBulkConflict
	// Choices are the two ways on from a conflict: overwrite and skip, each the same press with its mode.
	Choices  []ShiftsBulkChoice
	BackHref string
}

// ShiftsBulkConflict is one conflicting day.
type ShiftsBulkConflict struct {
	Day, People string
}

// ShiftsBulkChoice is one form that sends the press again.
type ShiftsBulkChoice struct {
	Action, Label string
	// Danger draws the destructive button (overwrite).
	Danger bool
	Fields []ShiftsHidden
}

// ShiftsHidden is one hidden field of a choice.
type ShiftsHidden struct {
	Name, Value string
}
