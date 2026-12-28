package pages

// retention.go -- Q13 step S7: the owner's "anonymise people past retention". EVERY NEW ENGLISH SENTENCE OF THE STEP IS
// IN THIS FILE (the coordinator's S7 brief, item 5): the People page's link, the confirmation page, its counts, its
// refusals and its result. S6's approved words are reused where they fit (anonymise.go: the placeholder name, the
// connected-system sentence, the owner-only refusal, "Nothing was changed"). The markup is retention.templ's;
// internal/handler reads the words from here and writes no sentence of its own for this step.
//
// APPROVED (USER, 2026-12-27): every string below, as written (docs/plan/q13-approved-texts.md, "S7").

import (
	"strconv"

	"github.com/a-h/templ"
)

// The step's fixed words.
const (
	RetentionLink         = "Anonymise people past retention"
	RetentionKicker       = "People"
	RetentionTitle        = "Anonymise people past retention"
	RetentionSubmit       = "Anonymise these people"
	RetentionBack         = "Back to People"
	RetentionConfirmLabel = "Type the number of people to confirm"
	RetentionDoneHeading  = "People anonymised"
	RetentionNobodyTitle  = "Nobody to anonymise"
	RetentionBusyTitle    = "Already in progress"
)

// RetentionExplanation is the confirmation page's text after the count, in order: what goes, what stays, that it is
// final. It speaks of the group, where anonymise.go's speaks of one person.
var RetentionExplanation = []string{
	"For each of them this removes the name, email, staff code, role, integration reference and every personal detail " +
		"on the card. Their phone sign-ins, open invitations and approval requests end, and their cards stop being " +
		"linked to a panel sign-in.",
	"Their time records and leave records stay, as the record of the hours worked and the leave taken. They will " +
		"show as \"" + AnonymisedName + "\".",
	"This cannot be undone. They cannot be brought back from the archive afterwards.",
}

// RetentionGroupNote is the group cost over the set (AnonymiseGroupNote's sentence for several people); the connected
// cost is AnonymiseConnectedNote as it stands.
const RetentionGroupNote = "A business in your group keeps the names on the records of shifts some of these people worked at its sites."

// The refusals, each a sentence that says what to do.
const (
	RetentionCountMismatch = "That is not the number shown. Type it exactly as it is shown above. Nothing was changed."
	RetentionBusy          = "These people are being anonymised by another request. Wait a minute, then open this page again. Nothing was changed."
)

// retentionPeople is "1 archived person" / "N archived people".
func retentionPeople(n int64, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.FormatInt(n, 10) + " " + many
}

// RetentionCount is the page's first sentence: how many people the period has reached.
func RetentionCount(n int64, days int) string {
	return retentionPeople(n, "archived person", "archived people") + " left more than " + strconv.Itoa(days) +
		" days ago, by the last working day on their card."
}

// RetentionNobody is the page's sentence when the period has reached nobody.
func RetentionNobody(days int) string {
	return "No archived person's last working day is more than " + strconv.Itoa(days) + " days ago."
}

// RetentionUndated is the sentence for the archived people with no last working day: they are left out.
func RetentionUndated(n int64) string {
	if n == 1 {
		return "1 archived person has no last working day on their card and is not included. Anonymise them from their card."
	}
	return strconv.FormatInt(n, 10) + " archived people have no last working day on their card and are not included. " +
		"Anonymise them one by one from their card."
}

// RetentionBatchNote says one press does at most batch people.
func RetentionBatchNote(batch int) string {
	return "One press anonymises up to " + strconv.Itoa(batch) + " people. Press again for the rest."
}

// RetentionDone is the result's sentence; RetentionRemaining the one after it when people are left.
func RetentionDone(n int) string {
	if n == 1 {
		return "1 person was anonymised."
	}
	return strconv.Itoa(n) + " people were anonymised."
}

func RetentionRemaining(n int64) string {
	return retentionPeople(n, "more person is", "more people are") + " past retention. Type the new number below to continue."
}

// RetentionView is the confirmation page, and the result page after a press (Done set).
type RetentionView struct {
	PanelChrome
	// Days is the configured period; Eligible and Undated are RetentionReach's counts.
	Days     int
	Eligible int64
	Undated  int64
	// Batch is the most one press does.
	Batch int
	// Action is the POST's href (the binding is added at render); BackHref is People.
	Action   string
	BackHref string
	// Mismatch is set when the last press typed another number.
	Mismatch bool
	// GroupNote and ConnectedNote draw the two conditional costs.
	GroupNote     bool
	ConnectedNote bool
	// Done is set on the result page: how many the press anonymised.
	Done    bool
	DoneNum int
}

// retentionPeopleActions is the People page's heading actions with the owner's link to the step: the add control
// (when there is one) and the link under it. nil href: the actions exactly as before.
func retentionPeopleActions(add templ.Component, href string) templ.Component {
	if href == "" {
		return add
	}
	return retentionActions(add, href)
}
