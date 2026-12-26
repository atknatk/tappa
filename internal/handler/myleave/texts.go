package myleave

// texts.go -- EVERY SENTENCE THE PAGE SAYS, one named constant each (M17-56, the coordinator's text update of
// 2026-12-26). 🔴 UNPUBLISHED: every text here is a placeholder until the USER confirms it; only head office decides the
// wording. Five are given (textHeading, textSubmit, textSent, textWaiting, textNotApproved); the rest are PROPOSED. The
// "Ask your manager" help sentences stay. If a sentence ever names the connected system, its only name is "connected
// system". The template carries no sentence of its own: changing a word is changing this file.
const (
	// textTitle is the browser tab's title. PROPOSED.
	textTitle = "Time off — Taptime"
	// textHeading is the page's heading. GIVEN.
	textHeading = "Ask for time off"
	// textSignedOut is the page for a browser with no live session. PROPOSED (My hours' sentence).
	textSignedOut = "Open this on the phone you clock in with."

	// The form. PROPOSED but textSubmit, which is GIVEN.
	textTypeLabel    = "Kind of time off"
	textFromLabel    = "First day"
	textThroughLabel = "Last day (leave empty for one day)"
	textSubmit       = "Send request"
	textHelp         = "Sick leave isn't asked for here. Ask your manager."

	// textSent confirms a request that was written. GIVEN.
	textSent = "Request sent."

	// textMyHours is the link back to My hours (U5 YES, the mutual link). PROPOSED -- My hours' own heading.
	textMyHours = "My hours"

	// The kinds a person may ask for (U5-b). PROPOSED.
	textAnnual = "Annual leave"
	textUnpaid = "Unpaid leave"
	textDayOff = "Day off"

	// The list of the person's own requests. PROPOSED but textWaiting and textNotApproved, which are GIVEN.
	textListHeading = "Your requests"
	textEmpty       = "You haven't asked for time off yet."
	textWaiting     = "Waiting for approval"
	textApproved    = "Approved"
	textNotApproved = "Not approved"
	textCancelled   = "Cancelled"

	// Why a request was not sent: the person's own facts only. PROPOSED.
	textBadForm = "Choose a kind of time off and a first day. The last day can't be before the first."
	// textBeyondHorizon is the request horizon's sentence (leave.RequestHorizonMonths). GIVEN by the coordinator
	// (2026-12-26), unpublished like the rest.
	textBeyondHorizon = "Pick dates within the next 18 months."
	textExpired       = "This page was open too long. Check the days and send it again."
	textTypeOff       = "This kind of time off can't be asked for here. Ask your manager."
	textOutside       = "One of these days is outside your employment. Ask your manager."
	textWeekLocked    = "One of these weeks is already closed. Ask your manager."
	textPunched       = "You clocked in on one of these days. Ask your manager."
	textOverlap       = "You already have time off on one of these days."
	textGate          = "This can't be asked for on these days. Ask your manager."
	textSuspended     = "Requests can't be sent right now. Ask your manager."
	textTryAgain      = "Something changed while sending. Send it again."
	textProblemTitle  = "That didn't work"
	textProblemBody   = "Your request wasn't sent."
	textProblemHint   = "Open this page again in a moment."
	textTooManyTitle  = "Too many tries"
	textTooManyBody   = "Wait a minute, then open this page again."
	textForeignTitle  = "That didn't work"
	textForeignBody   = "Your request wasn't sent."
	textForeignHint   = "Open this page on your phone and send it from there."
)
