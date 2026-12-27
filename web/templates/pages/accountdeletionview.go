package pages

// THE "DELETE A BUSINESS ACCOUNT" PAGE (M16-55, ADR 0051 §2.9.2-§2.9.3, §2.9.11; Q57 (a)): /account-deletion,
// the one URL the stores ask for. Two sections: how an EMPLOYEE deletes their account (always drawn) and the
// OWNER's form (drawn only while TAPPA_BUSINESS_DELETION is on) -- step 1 the panel's e-mail and password,
// step 2 which business and its name typed out, then done.
//
// 🔴 NO PASSWORD, NO ADDRESS AND NO STEP VALUE IS EVER IN THE BODY beyond the synchronizer token: the
// boxes are never refilled, and the proof travels in the handler's signed HttpOnly cookie.
//
// ⚠️ EVERY SENTENCE OF THIS PAGE IS DRAFT WORDING, pending the user's approval -- and the owner section's,
// pending the lawyer's with Q13 (the card's text gate): it is drawn only behind the flag.

// AccountDeletionPath is the page's route (internal/handler's accountDeletionPath, held equal by a test).
const AccountDeletionPath = "/account-deletion"

// AccountDeletionState is which owner screen is drawn.
type AccountDeletionState int

const (
	// AccountDeletionCredentials is step 1: the panel's e-mail and password.
	AccountDeletionCredentials AccountDeletionState = iota
	// AccountDeletionBusiness is step 2: which business, and its name typed out.
	AccountDeletionBusiness
	// AccountDeletionDone says the request was sent and what happens next.
	AccountDeletionDone
	// AccountDeletionProblem is a refusal: Title, Message and Hint say which.
	AccountDeletionProblem
)

// AccountDeletionChoice is one business the proven owner may ask to delete.
type AccountDeletionChoice struct {
	TenantID string
	Name     string
}

// AccountDeletionView is the page's one view.
type AccountDeletionView struct {
	// App draws the page for the native app's in-app browser (?client=app or the app's view cookie).
	App bool
	// Owner draws the owner section (TAPPA_BUSINESS_DELETION on); false draws the employee section alone.
	Owner bool
	State AccountDeletionState
	// CSRFToken is the owner form's synchronizer token.
	CSRFToken string
	// Businesses are step 2's choices.
	Businesses []AccountDeletionChoice
	// Error is a refused submission's one message ("" for none).
	Error string
	// Title, Message and Hint are a problem screen's words.
	Title, Message, Hint string
	// Repeat draws the done screen for a request that was already open: nothing was written and nobody was
	// signed out, so the screen says only that a request is open (M16-55 review F4).
	Repeat bool
}

// accountDeletionTitle is the page's <title>.
func accountDeletionTitle(v AccountDeletionView) string {
	if v.Owner && v.State == AccountDeletionDone {
		return "Request sent — Taptime"
	}
	return "Delete your account — Taptime"
}
