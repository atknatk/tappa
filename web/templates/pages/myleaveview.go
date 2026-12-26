package pages

// MyLeaveView is the browser's own leave request page (M17-56, U5): the person asks for time off for themselves, and
// sees their own requests and what became of them. Every sentence on it is the handler's (internal/handler/myleave's
// texts.go, one named constant each): the template carries structure alone. No business's brand -- no logo, no accent
// (CLAUDE.md §9's numbered slots do not grow) -- no script, and nothing about a decision but its outcome (U5-a: a
// refusal is "Not approved", never why).
type MyLeaveView struct {
	// Title is the browser tab's title; Heading the page's one h1.
	Title, Heading string
	// Sent is the confirmation after a request was written ("" otherwise); Problem the one sentence why the last
	// request was not ("" otherwise).
	Sent, Problem string
	// Token is the form's signed value (bound to this phone's session). The form posts to /me/leave, written in the
	// template (internal/handler's form binding inventory names it; myleave's test pins it to myleave.Path).
	Token string
	// TypeLabel, FromLabel and ThroughLabel name the three fields; Types are the kinds the person may ask for.
	TypeLabel, FromLabel, ThroughLabel string
	Types                              []MyLeaveOption
	// From and Through are the fields' values when the form is shown again after a problem.
	From, Through string
	// Submit is the button's word; Help the sentence under it.
	Submit, Help string
	// ListHeading heads the person's own requests; Empty is said when there are none.
	ListHeading, Empty string
	Requests           []MyLeaveRequest
	// HoursHref and HoursText are the link back to My hours (U5 YES, the mutual link); "" draws no link.
	HoursHref, HoursText string
}

// MyLeaveOption is one kind of time off in the form's list.
type MyLeaveOption struct {
	Value, Label string
	Selected     bool
}

// MyLeaveRequest is one of the person's own requests: its kind, its days and its state, in words.
type MyLeaveRequest struct {
	Kind, Dates, State string
}

// MyLeaveSignedOutView is the page for a browser with no live session: one sentence, nothing read.
type MyLeaveSignedOutView struct {
	Title, Heading, Message string
}
