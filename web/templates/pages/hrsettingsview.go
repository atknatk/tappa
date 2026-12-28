package pages

// hrsettingsview.go -- head office's HR settings screen (M17-24; docs/plan/m17-ik.md M17-24): the public holidays of a
// year, the six leave types' numbers and the HR parameters. The handler (internal/handler/hrsettings.go) fills it; every
// sentence a press answers with is the handler's, the page's own sentences are below.

// The page's own sentences (the card's choices 4 and 5; Q89 (a)'s credit rule, the user's decision of 2026-12-21).
const (
	HRSentenceUndated = "Changes apply to every week that isn't locked, including past weeks."
	HRSentenceRetier  = "Changing these numbers re-tiers every day already marked, back to the start of the period."
	HRSentenceCredit  = "Count public holidays against the weekly contract: each paid holiday in the week, while the person is employed, reduces the hours owed by one leave day — once, even if the day is also leave."
	HRSentencePreset  = "These are the Malta preset's values. Nothing is stored until you save a change."
	HRSentenceTypeOff = "Turning a type off keeps the leave already recorded; it only stops new marking."
	HRSentenceApprove = "Turning approval off doesn't approve the requests already waiting: they stay pending until someone decides them."
	HRSentenceDate    = "A holiday keeps its date. To move one, remove it and add it again."
)

// HRSettingsView is the screen.
type HRSettingsView struct {
	PanelChrome
	// Year is the holidays' year; PrevYear and NextYear are the neighbours' links, "" at the 2000-2100 edges.
	Year     int
	YearHref string
	PrevYear string
	PrevHref string
	NextYear string
	NextHref string
	// Stored is false while the business keeps no rows of its own: the screen shows the preset (HRSentencePreset).
	Stored bool
	// HolidaysFeedFigures: the holidays feed a figure -- the business is on the parity switch, so a paid holiday is overtime
	// credit (M17-38 choice 12) and a holiday change moves every unlocked week, past ones included. The holidays section
	// then carries HRSentenceUndated too; off the switch a holiday feeds no number and it does not.
	HolidaysFeedFigures bool
	// PendingHref is where a type's pending count leads: the review page's pending leave block (M17-25's anchor).
	PendingHref string
	// Done is a press's outcome sentence (the ok notice); Problem is a refused press's sentence (the warn notice).
	Done    string
	Problem string

	Settings HRSettingsForm
	Types    []HRTypeRow
	Holidays []HRHolidayRow
	Kinds    []HROption

	SettingsAction string
	TypesAction    string
	AddAction      string
	EditAction     string
	RemoveAction   string
	SeedAction     string
}

// HRSettingsForm is the parameters' form, as the inputs show them.
type HRSettingsForm struct {
	Divisor       string
	WeeklyOffCap  string
	AnnualDefault string
	BadgeAmber    string
	HolidayCredit bool
}

// HRTypeRow is one leave type's form.
type HRTypeRow struct {
	Code             string
	Label            string
	Active           bool
	RequiresApproval bool
	// Limited draws the two paid-day counts (sick and maternity).
	Limited     bool
	FullPayDays string
	HalfPayDays string
	// Pending is how many of the type's records wait for a decision; 0 draws nothing.
	Pending int
}

// HRHolidayRow is one live holiday: its date as text (it never moves) and its editable fields.
type HRHolidayRow struct {
	ID        string
	Date      string // ISO, for the row's id attributes
	DateLabel string // "Fri 3 Apr 2026"
	Name      string
	Kind      string
	Paid      bool
}

// HROption is one choice of a select.
type HROption struct {
	Value string
	Label string
}

// hrPendingLine is the type's pending count as the screen says it.
func hrPendingLine(n int) string {
	if n == 1 {
		return "1 request waiting for a decision"
	}
	return itoa(n) + " requests waiting for a decision"
}
