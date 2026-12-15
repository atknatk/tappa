package pages

import (
	"strconv"
	"strings"
)

// The MANAGER INVITATION screens' view models (M14-15, ADR 0031 §5.11).
//
// 🔴 NO VIEW HERE HAS A FIELD AN INVITATION LINK OR ITS TOKEN COULD TRAVEL IN on the OWNER's side:
// the link goes to the invitee's own mailbox and is never shown on the panel (M7-07's second
// criterion). On the invitee's page the token travels in an HttpOnly cookie, never in a view.
//
// 🔴 NOTHING ON THE OWNER'S SCREENS SAYS WHETHER AN ADDRESS HAS A TAPTIME SIGN-IN (R18): a row's state
// is open, accepted, cancelled or expired -- the same four for every address -- and no field could carry
// the difference.

// ManagersView is the owner's "Managers" page: the invitations of this business and the form to send
// one.
type ManagersView struct {
	PanelChrome
	// CanSend is false when this deployment mails no invitations (TAPPA_INVITE_DELIVERY is not email):
	// the page says so and draws no form -- a fact about the server, never about an address.
	CanSend bool
	// ListFailed: the invitations could not be read on this response.
	ListFailed bool
	Invites    []ManagerInviteRow
	InviteHref string
	CancelHref string
	// NameMaxLength is the name box's ceiling (adminauth.MaxInviteNameRunes).
	NameMaxLength int
	// Done and Problem are the outcome of the last press (a word in the redirect, a sentence here).
	Done, Problem string

	// The membership section (M14-16): drawn only while its surface is open (MembersShown).
	MembersShown  bool
	MembersFailed bool
	Members       []ManagerMemberRow
	// OnlyOwner: the reader is the business's only active owner -- the page says how a hand-over goes.
	OnlyOwner                      bool
	DisableHref, EnableHref        string
	MakeOwnerHref, MakeManagerHref string
	// APIKeysHref is the API Keys section, linked from KeysNote.
	APIKeysHref string
	// ScopeHref is the owner's mode-and-scope press (M17-04); empty: no press is drawn.
	ScopeHref string

	// DraftName and DraftEmail prefill the invitation form from an employee's card (M17-51, "Invite as manager"):
	// read by the server from the row the link names, never carried in the URL.
	DraftName, DraftEmail string

	// The link column (M17-51, ADR 0037 §4): drawn only when the links were read (LinksShown). NotLinked counts the
	// memberships with no linked row that is not deactivated; NotLinkedView lists only those.
	LinksShown, LinksFailed bool
	NotLinked               int
	NotLinkedView           bool
	NotLinkedHref           string
	LinkHref, UnlinkHref    string
}

// DecidedSentence is ADR 0037 §4's line: how many times the sign-in decided this person's records.
func (c ManagerLinkConfirm) DecidedSentence() string {
	switch c.SelfDecisions {
	case 0:
		return "If this link is right, this person has never decided their own records."
	case 1:
		return "If this link is right, this person has decided their own records once."
	}
	return "If this link is right, this person has decided their own records " + strconv.Itoa(c.SelfDecisions) + " times."
}

// BackToAllHref is the Managers page without the not-linked view.
func (v ManagersView) BackToAllHref() string {
	if i := strings.IndexByte(v.NotLinkedHref, '?'); i >= 0 {
		return v.NotLinkedHref[:i]
	}
	return v.NotLinkedHref
}

// ManagerLinkedRow is an employee row linked to a membership.
type ManagerLinkedRow struct {
	ID, Name string
}

// ManagerLinkView is the owner's link screen (M17-51): the rows to pick for one login, or -- Confirm set -- the
// confirmation of one pair.
type ManagerLinkView struct {
	PanelChrome
	Member     ManagerLinkMember
	Candidates []ManagerLinkCandidate
	Confirm    *ManagerLinkConfirm
	// PickHref is the GET the pick list submits to; LinkHref the link POST; UnlinkHref the unlink POST (offered when
	// the row is linked to another sign-in: a link press never moves a link); BackHref the Managers page.
	PickHref, LinkHref, UnlinkHref, BackHref string
}

// ManagerLinkMember is the login side of a link.
type ManagerLinkMember struct {
	ID, Name, Email, Role string
}

// ManagerLinkCandidate is one employee row on the pick list.
type ManagerLinkCandidate struct {
	ID, Name, Email string
	// SameAddress: the row's address is the login's (a suggestion only). LinkedHere: already linked to this login.
	// LinkedElse: linked to another login (picking it moves the link).
	SameAddress, LinkedHere, LinkedElse bool
}

// ManagerLinkConfirm is the confirmation screen's reading (ADR 0037 §4).
type ManagerLinkConfirm struct {
	RowID, RowName, RowEmail string
	// SelfDecisions is how many records and claims of the row the login decided.
	SelfDecisions int
	// AlsoLinked are other rows that are not deactivated and are linked to the same login (the warning).
	AlsoLinked []string
	// ReplacesName is the login the row is linked to now, when it is another one: the screen offers the unlink only.
	ReplacesName string
	// AlreadyThis: the row is already linked to this login.
	AlreadyThis bool
}

// ManagerMemberRow is one membership of the business. The Can* fields draw the presses the service
// would accept for this reader; the service still decides.
type ManagerMemberRow struct {
	ID    string
	Name  string
	Email string
	// Role and Status are the words printed on the row: Owner/Manager, Active/Disabled -- or, for an
	// active owner row that can get no session (Refused), "Can't sign in".
	Role, Status string
	// Refused: an active owner row that can get no session (M14-16b, adminauth.Member.RefusedOwner): the
	// page says it does not count as an owner. Never set for a manager or a disabled row -- the panel
	// cannot tell those.
	Refused bool
	// Self: this row is the reader's own membership.
	Self                                                             bool
	CanDisable, CanEnable, CanMakeOwner, CanMakeManager, CanStepDown bool
	// KeysNote: the row is an owner a press here would disable or demote -- the page says that the API
	// keys this person created keep working (backlog T174).
	KeysNote bool
	// Linked are the employee rows linked to this membership that are not deactivated (M17-51).
	Linked []ManagerLinkedRow
	// Scope is a manager's branches (M17-04); the zero value (an owner's row) draws nothing.
	Scope ManagerScopeRow
}

// ManagerScopeRow is what a manager sees and the owner's press that changes it (M17-04, ADR 0052 Ç1).
type ManagerScopeRow struct {
	// Shown: a manager's row whose scope was read.
	Shown bool
	// Failed: the scope could not be read -- the row says so and offers no press.
	Failed bool
	// All: head office -- every branch.
	All bool
	// None: a branch manager with no branch: sees no branch, and the page marks it.
	None bool
	// Names are the branches a branch manager sees, in the venue list's order.
	Names []string
	// Options are the press's checkboxes: every venue, the scope's ticked. Empty: no press is drawn.
	Options []ManagerScopeOption
}

// ManagerScopeOption is one venue of the scope press.
type ManagerScopeOption struct {
	ID      string
	Name    string
	Checked bool
}

// ManagerInviteRow is one invitation on the list.
type ManagerInviteRow struct {
	ID    string
	Email string
	Name  string
	// State is the word printed on the row: Open, Accepted, Cancelled, Expired.
	State string
	// Open draws the cancel button.
	Open   bool
	SentOn string
	EndsOn string
}

// InviteAcceptView is the page an invitation link opens.
type InviteAcceptView struct {
	// CSRFToken is the synchronizer value the two forms echo (not a §4.7 secret).
	CSRFToken string
	// Dead: the link cannot be used (unknown, spent, cancelled, expired) -- one screen for all.
	Dead bool
	// SignInHref is the sign-in page. (Both forms post to "/admin/invite", written in the template the
	// way the recovery forms write theirs -- internal/handler's adminInvitePath; a handler test holds
	// the two together.)
	SignInHref string
	// MinPasswordChars is the panel's password floor (internal/domain/signup's).
	MinPasswordChars int
	// Error is a sentence for the form that was just refused; ErrorFor says which ("session" or
	// "new").
	Error, ErrorFor string
}

// InviteAcceptedView is the answer to an accepted invitation. It names no business and no person.
type InviteAcceptedView struct {
	SignInHref string
	// WithSession: the person accepted with a session they hold in another business; they can switch.
	WithSession bool
	SwitchHref  string
}
