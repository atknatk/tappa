package pages

// THE STAFF APP PASSWORD PAGE (M16-51, ADR 0051 §2.3.5): what the e-mailed link opens. It draws in the
// native app's shell (M16-54, PublicChromeOpts.App): an employee has no road to the site, the panel or a
// price from here, whichever browser opened the link.
//
// 🔴 NO VALUE OF A PASSWORD AND NO TOKEN IS EVER IN THE BODY: the boxes are never refilled, and the token
// travels in an HttpOnly cookie the handler set (the view has no field it could be put in).

// StaffPasswordState is which of the page's screens is drawn.
type StaffPasswordState int

const (
	// StaffPasswordForm asks for the password twice.
	StaffPasswordForm StaffPasswordState = iota
	// StaffPasswordDone says the password is set and what to do next.
	StaffPasswordDone
	// StaffPasswordProblem is a refusal: Title, Message and Hint say which.
	StaffPasswordProblem
)

// StaffPasswordView is the page's one view.
type StaffPasswordView struct {
	State StaffPasswordState
	// CSRFToken is the form's synchronizer token (the form only).
	CSRFToken string
	// MinChars is the floor the help line states.
	MinChars int
	// Error is the form's one message after a refused submission ("" for none).
	Error string
	// Title, Message and Hint are a problem screen's words.
	Title, Message, Hint string
}
