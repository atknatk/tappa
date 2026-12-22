package pages

import "github.com/atknatk/tappa/web/templates/components"

// EmployeeCardView is the person card (M17-06, HR-REF §1.3.2): the header, the personal and employment panels, the
// pay type periods, the unit history and the recent activity. Every value is read by the request that renders it.
//
// 🔴 NO AMOUNT AND NO REVEAL (ADR 0052 Ç6): the pay panel carries the pay TYPE of each period, never a rate or a
// salary, and nothing on the page is drawn hidden behind a button.
type EmployeeCardView struct {
	PanelChrome
	Initials string
	Name     string
	Archived bool
	// Subtitle is `code · company · position`, the parts that are set (the code is display only -- Q75).
	Subtitle string
	BackHref string
	// Done is the last write's word (a closed vocabulary): "saved" or "unchanged".
	Done string
	// EditHref and Archive are head office's; "" and the zero view for a branch manager.
	EditHref string
	Archive  CardArchiveView
	// Personal is nil with PersonalUnread when the personal read failed: the panel says so (§4.6).
	Personal       []CardLine
	PersonalUnread bool
	Employment     []CardLine
	Pay            []CardPayRow
	DefaultPay     string // the default for a new period's record, not a pay type in force
	// BusinessDayHref is the People card's business day block, for whoever may change it ("" draws no link).
	BusinessDayHref string
	Units           []CardUnitRow
	Activity        []CardActivityRow
	// Annual is the annual leave section (M17-25); nil draws nothing -- the card it was.
	Annual *components.LeaveCardView
}

// CardArchiveView is THE ONE SEAM where the card's archive controls are drawn (M17-06 -> M17-07): today a link to
// the existing deactivation, through its warning screen. Href "" draws nothing.
type CardArchiveView struct {
	Href  string
	Label string
}

// CardLine is one label/value line of a card panel.
type CardLine struct {
	Label string
	Value string
	Mono  bool
}

// CardPayRow is one pay type period: the type and the days, never an amount.
type CardPayRow struct {
	Type    string
	From    string
	To      string
	Current bool
}

// CardUnitRow is one row of the unit history, newest first.
type CardUnitRow struct {
	Unit string
	From string
}

// CardActivityRow is one row of the recent activity.
type CardActivityRow struct {
	When string
	Text string
}

// EmployeeCardEditView is the card's edit page (M17-06, HR-REF §1.3.3): head office only (class 1). Each panel is
// its own form; a refusal comes back as Problem and Field (closed vocabularies -- never a value).
type EmployeeCardEditView struct {
	PanelChrome
	ID         string
	BackHref   string
	Problem    string
	Field      string
	NameAction string
	FullName   string
	Employment CardEmploymentForm
	Pay        CardPayForm
	Unit       CardUnitForm
	// Personal is nil with PersonalUnread when the personal read failed: no form over values that were not read.
	Personal       *CardPersonalForm
	PersonalUnread bool
}

// CardEmploymentForm is the employment form. ReadOnly: the session is linked to this person and is not an owner
// (ADR 0037): the protected fields are drawn disabled and the server refuses a change to them.
type CardEmploymentForm struct {
	Action         string
	ReadOnly       bool
	Positions      []components.OptionView
	Companies      []components.OptionView
	Types          []components.OptionView
	PositionID     string
	CompanyID      string
	EmploymentType string
	Registration   string
	HireDate       string
	FixedHours     string
	DayHours       string
	DefaultPay     string
}

// CardPayForm sets the pay type from a day; ReadOnly as CardEmploymentForm's.
type CardPayForm struct {
	Action   string
	ReadOnly bool
	Type     string
}

// CardUnitForm moves the person to another unit, from next Monday (the existing move).
type CardUnitForm struct {
	Action       string
	LocationID   string
	DepartmentID string
	Locations    []components.OptionView
	Departments  []components.OptionView
}

// CardPersonalForm is the personal form (ADR 0052 K6): its values are on this head-office page only.
type CardPersonalForm struct {
	Action           string
	Nickname         string
	Gender           string
	BirthDate        string
	Nationality      string
	GreetingLanguage string
	GreetingsEnabled bool
	PhonePrimary     string
	PhoneSecondary   string
	IDCardNumber     string
	PassportNumber   string
	Address          string
}

// EmployeeListsView is the business's lists (M17-06, HR-REF §1.3.4): positions, company labels, and the three
// employment types' words. Head office only.
type EmployeeListsView struct {
	PanelChrome
	Action    string
	Done      string
	Problem   string
	Positions []ListRow
	Companies []ListRow
	Types     []ListRow
}

// ListRow is one entry of a list.
type ListRow struct {
	ID     string
	Code   string
	Label  string
	Active bool
}

// cardDoneHeading and cardProblemSentence are the edit outcomes' words.
func cardDoneHeading(done string) string {
	if done == "unchanged" {
		return "Nothing to change"
	}
	return "Saved"
}

func cardProblemSentence(problem string) string {
	switch problem {
	case "probation":
		return "A person on probation has no registration status. Choose another employment type, or leave the registration empty."
	case "dictionary":
		return "That entry is not on this business's list any more. Choose another one."
	case "overlap":
		return "Two pay periods cannot share a day. Choose a start day after the current period's."
	case "name":
		return "A person needs a name we can store, and it has to be shorter than that."
	case "unreadable":
		return "We could not read that submission, so nothing was changed."
	}
	return "That value cannot be stored. Nothing was changed."
}

// cardFieldWord names a refused field for the sentence, never its value.
func cardFieldWord(field string) string {
	words := map[string]string{
		"full_name": "Name", "hire_date": "Hire date", "fixed_hours": "Weekly hours",
		"standard_hours_per_day": "Standard hours per day", "employment_type": "Employment type",
		"registration_status": "Registration status", "default_pay_type": "Default pay type for new periods",
		"position_id": "Position", "company_label_id": "Registered company", "pay_type": "Pay type",
		"start_date": "Start day", "nickname": "Nickname", "gender": "Gender", "birth_date": "Birthday",
		"nationality": "Nationality", "id_card_number": "ID card number", "passport_number": "Passport number",
		"address": "Address", "phone_primary": "Mobile", "phone_secondary": "Phone",
		"greeting_language": "Greeting language",
	}
	return words[field]
}

func listProblemSentence(problem string) string {
	switch problem {
	case "taken":
		return "The business already has that entry."
	case "in-use":
		return "A person's card names that entry, so it cannot be deleted. Make it inactive instead."
	case "unknown":
		return "That entry is not on this business's list any more."
	case "unreadable":
		return "We could not read that submission, so nothing was changed."
	}
	return "That value cannot be stored. Nothing was changed."
}
