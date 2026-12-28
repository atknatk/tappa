package pages

// anonymise.go -- Q13 step S6: the owner's "anonymise this person" on the person card. EVERY NEW ENGLISH SENTENCE OF THE
// STEP IS IN THIS FILE (the coordinator's S6 brief, item 6): the placeholder name the row takes, the card's marker, the
// card's button, the confirmation page, its two conditional costs and its refusals. The markup is anonymise.templ's;
// internal/handler reads the words from here and writes no sentence of its own for this step.

import "github.com/a-h/templ"

// The step's words. AnonymisedName is the name an anonymised row carries on every screen; it holds the marker's word
// itself, so a list that draws only the name still says what happened.
const (
	AnonymisedName        = "Anonymised person"
	AnonymisedMarker      = "Anonymised"
	AnonymiseButton       = "Anonymise"
	AnonymiseKicker       = "Person card"
	AnonymiseTitle        = "Anonymise this person"
	AnonymiseSubmit       = "Anonymise this person"
	AnonymiseBack         = "Back to the card"
	AnonymiseConfirmLabel = "Type their name to confirm"
	AnonymiseDoneHeading  = "Person anonymised"
	// AnonymiseNothingChanged is the mismatch notice's heading (the panel's own words for a refused write).
	AnonymiseNothingChanged = "Nothing was changed"
)

// AnonymiseExplanation is the confirmation page's text, in order: what goes, what stays, that it is final.
var AnonymiseExplanation = []string{
	"This removes the person's name, email, staff code, role, integration reference and every personal detail on the card " +
		"(nickname, gender, date of birth, nationality, ID card and passport numbers, address, phone numbers and greeting " +
		"settings). Their phone sign-ins, open invitations and approval requests end, and the card stops being linked to " +
		"a panel sign-in.",
	"Their time records and leave records stay, as the record of the hours worked and the leave taken. They will " +
		"show as \"" + AnonymisedName + "\".",
	"This cannot be undone. The person cannot be brought back from the archive afterwards; if they return, add them " +
		"again as a new person.",
}

// The two conditional costs, each drawn after the explanation only when it is true of this person (the handler reads
// tenant.AnonymiseCosts; neither is drawn when neither holds). The name and the identifiers do not live only on the
// employee row:
//   - AnonymiseGroupNote, when a record of the person is a holding tap at a partner's site: the partner business keeps
//     its own projection of those shifts (site_punches, 00046), with the name on them, after the membership ends too;
//   - AnonymiseConnectedNote, when the person's feed events carry their reference or staff code (punch_events, 00048 --
//     written on every ok tap, connected or not) or the business ever had a connected system (an API key or an OAuth
//     grant ever made, a webhook endpoint ever set, the RMS mark): what /v1, a webhook or the RMS received, or can
//     still page out, stays there.
const (
	AnonymiseGroupNote     = "A business in your group keeps the name on the records of shifts this person worked at its sites."
	AnonymiseConnectedNote = "Their time records keep their staff code and integration reference for connected systems, and a " +
		"connected system can still read them there, now or later. Anything already sent to one stays there."
)

// The refusals, each a sentence that says what to do.
const (
	AnonymiseNameMismatch = "That is not the name on the card. Type it exactly as it is shown above. Nothing was changed."
	AnonymiseActiveTitle  = "Archive them first"
	AnonymiseActive       = "Only an archived person can be anonymised. Archive them from their card, then come back. Nothing was changed."
	AnonymiseAlreadyTitle = "Already anonymised"
	AnonymiseAlready      = "This person has already been anonymised. Nothing was changed."
	AnonymiseOwnerTitle   = "Only an owner can do this"
	AnonymiseOwnerOnly    = "Anonymising a person is an owner's decision. Ask an owner of the business. Nothing was changed."
	AnonymiseOwnRowTitle  = "Not your own card"
	AnonymiseOwnRow       = "This card is linked to your own sign-in. Ask an owner of the business. Nothing was changed."
	UnarchiveAnonTitle    = "This person was anonymised"
	UnarchiveAnonymised   = "An anonymised person cannot be brought back from the archive. If they return, add them again as a new person. Nothing was changed."
)

// AnonymiseView is the confirmation page.
type AnonymiseView struct {
	PanelChrome
	// ID is the person's id; Name is the card's name -- what the owner types.
	ID   string
	Name string
	// Action is the POST's href (the binding is added at render); BackHref is the card.
	Action   string
	BackHref string
	// Mismatch is set when the last press typed another name.
	Mismatch bool
	// GroupNote and ConnectedNote draw the two conditional costs (AnonymiseGroupNote, AnonymiseConnectedNote).
	GroupNote     bool
	ConnectedNote bool
}

// cardAnonymiseActions is the card's heading actions for the step: the marker on an anonymised person, else the
// owner's button on an archived one, else nil -- PanelActions then draws the shell exactly as before.
func cardAnonymiseActions(v EmployeeCardView) templ.Component {
	switch {
	case v.AnonymisedMarker:
		return anonymisedMarker()
	case v.AnonymiseHref != "":
		return anonymiseButton(v.AnonymiseHref)
	}
	return nil
}
