package email

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// letter is one e-mail's words in the order both parts show them. The HTML
// component and the text writer read the SAME strings, so the two parts cannot
// drift apart. Names are already through nameShown when they get here.
type letter struct {
	subject string   // the Subject header, and the HTML <title>
	heading string   // the first line of the body
	before  []string // paragraphs above the action
	action  string   // the button's label; the text part prints it above the link
	after   []string // paragraphs below the action
	closing string   // the last, quieter line
}

// footer closes every message, in both parts. It names the brand and no address:
// a domain written here would be a second linkifiable run in the body.
const footer = "Taptime — punchless time & attendance"

// Neutral words for a withheld name. They read as a sentence on their own, so a
// withheld name leaves no gap.
const (
	greetingWithoutName = "Hello,"
	inviterWithoutName  = "Your employer"
)

// invitationLetter is the invitation. ADR 0022 §8 asks it to say that the link
// is opened in the phone's MAIN browser: the plaque opens the DEFAULT browser,
// and a phone activated in another one (an e-mail app's built-in view included)
// is not recognised at the plaque (state.md, the end-to-end pilot paragraph —
// whether iOS mail apps' built-in views share cookies with Safari is EM-8's
// measurement, so the copy tells the reader what to do rather than why). The
// words name the default by what it does ("the one that opens when you tap a
// link") rather than by a brand or by "own": on an iPhone whose default is not
// Safari, "the phone's own browser" can be read as Safari.
//
// 🔴 NAMES ONLY FOR A VERIFIED BUSINESS (user decision 2026-10-09, ADR 0022 counted
// limit 22, the EM-7B note). nameShown keeps an address-shaped name out of the body,
// but it shows plain attacker prose and digits ("Your account is suspended Call
// 21234567 now!") — measured, TestNames_KnownLimitIsALookalikeDotAndPlainProse. So
// unless VIES confirmed the business's VAT number, NEITHER name is shown, whatever it
// is: the neutral words say "Your employer has invited you to Taptime". When it did,
// nameShown still decides each name on top. VIES proves the number EXISTS, not that
// whoever signed up OWNS it — the bar is higher, the risk is not closed.
func invitationLetter(employeeName, tenantName string, verified bool, life string) letter {
	greeting := greetingWithoutName
	inviter := inviterWithoutName
	if verified {
		if n, ok := nameShown(employeeName); ok {
			greeting = "Hello " + n + ","
		}
		if n, ok := nameShown(tenantName); ok {
			inviter = n
		}
	}
	return letter{
		subject: subjectInvitation,
		heading: "You're invited to Taptime",
		before: []string{
			greeting,
			inviter + " has invited you to Taptime, so you can clock in and out by touching " +
				"your phone to the plaque at work. There is no app to install.",
		},
		action: "Activate your phone",
		after: []string{
			"Open the link on the phone you will clock in with, in your phone's main browser — " +
				"the one that opens when you tap a link. " +
				"If your email app opens it inside itself, choose \"Open in browser\" first: Taptime " +
				"remembers your phone in the browser you activate it in.",
			"The link is yours alone and works once. It stays valid for " + life +
				" — after that, ask your manager for a new one.",
		},
		closing: "If this email was not meant for you, you can ignore it.",
	}
}

// verificationLetter is the identity's e-mail verification (M14-18). It names nobody, and it says the
// one thing that decides whether the press works: the link must be opened in a browser where the
// reader is signed in to Taptime (identity_verify_email wants that browser's session -- R2), and
// nothing is confirmed until they press the button on the page it opens.
func verificationLetter(life string) letter {
	return letter{
		subject: subjectEmailVerification,
		heading: "Confirm your email address",
		before: []string{
			greetingWithoutName,
			"Someone signed in to Taptime asked to confirm that this email address belongs to them. " +
				"If it was you, open the link below in the browser where you are signed in to Taptime, " +
				"then press the button on the page it opens.",
		},
		action: "Confirm my email address",
		after: []string{
			"The link works once and stays valid for " + life + ". Opening it confirms nothing " +
				"until you press the button.",
		},
		closing: "If you did not ask for this, you can ignore this email — nothing changes unless the link is used.",
	}
}

// linkBusinessesLetter is the link by e-mail (M14-22; ADR 0031 §5.7's note of 2026-10-29): the person
// pressed "Add it" on the panel's banner, and the link adds every business that uses this address to the
// sign-in -- in the browser where they are signed in, after one press (R19: opening it changes nothing).
// It names no business: nothing does before this mailbox proof (the user's decision).
func linkBusinessesLetter(life string) letter {
	return letter{
		subject: subjectLinkBusinesses,
		heading: "Add your businesses to your sign-in",
		before: []string{
			greetingWithoutName,
			"Someone signed in to Taptime asked to add the other businesses that use this email address " +
				"to their sign-in. If it was you, open the link below in the browser where you are signed in " +
				"to Taptime, then press the button on the page it opens.",
		},
		action: "Add my businesses",
		after: []string{
			"The link works once and stays valid for " + life + ". Opening it adds nothing until you " +
				"press the button.",
			"When you do, those businesses' own passwords stop working, and any device signed in to them " +
				"(a shop tablet, for example) is signed out.",
			"Afterwards you move between your businesses with Switch business, without signing out, and " +
				"you sign in to all of them with your Taptime password.",
		},
		closing: "If you did not ask for this, you can ignore this email — nothing changes unless the link is used.",
	}
}

// businessesAddedLetter is the one notice after the link by e-mail (M14-22): how many businesses were
// added to the sign-in. It names none (BusinessesAddedView says why). Its one action is the sign-in page,
// which changes nothing by being opened.
func businessesAddedLetter(n int) letter {
	what := "1 business was"
	if n != 1 {
		what = strconv.Itoa(n) + " businesses were"
	}
	return letter{
		subject: subjectBusinessesAdded,
		heading: "Businesses were added to your sign-in",
		before: []string{
			what + " just added to the Taptime sign-in that uses this email address. Their own passwords " +
				"no longer work: you sign in to them with your Taptime password, and every device that was " +
				"signed in to them was signed out.",
		},
		action: "Go to the sign-in page",
		after: []string{
			"If you added them, there is nothing more to do.",
			"If you did not, someone else may be signed in to your Taptime account. Open the sign-in page " +
				"and use its forgotten-password link to set a new password straight away.",
		},
		closing: "This email is only a notice. Its one link opens the sign-in page and changes nothing.",
	}
}

// adminInvitationLetter is the manager invitation (M14-15). The business is named only for a VIES-
// verified business through nameShown (invitationLetter's rule); no person is named. It says what the
// link does on both sides of R18 -- a person with a Taptime sign-in signs in and accepts, a new one
// chooses a password -- without knowing which the reader is, and it promises nothing the page does not
// do: accepting gives no session (the reader signs in afterwards).
func adminInvitationLetter(tenantName string, verified bool, life string) letter {
	business := "A business"
	if verified {
		if n, ok := nameShown(tenantName); ok {
			business = n
		}
	}
	return letter{
		subject: subjectAdminInvitation,
		heading: "You're invited to manage a business",
		before: []string{
			greetingWithoutName,
			business + " has invited you to Taptime as a manager, so you can review time records, " +
				"approve flagged check-ins and run reports in its panel.",
		},
		action: "Accept the invitation",
		after: []string{
			"If you already sign in to Taptime with this email address, sign in first and then open the " +
				"link to accept. If you are new to Taptime, open the link and choose a password.",
			"The link is yours alone and works once. It stays valid for " + life +
				" — after that, ask whoever invited you for a new one.",
		},
		closing: "If you did not expect this, you can ignore this email — nothing happens unless the link is used.",
	}
}

// resetLetter is the password reset. It names nobody (ResetView says why) and
// repeats what the reset page itself promises: nothing changes until the link is
// used, and using it signs every device out.
//
// "ASKING AGAIN" SAYS WHAT THE FLOW DOES SINCE M10 EM-7C: a request for an account
// that holds a live link sends nothing (internal/adminauth's IssueForEmail — one live
// link per account), so this e-mail must not promise that asking again replaces it.
// The recovery page says the same (web/templates/pages/adminreset.templ);
// TestReset_AskingAgainSaysWhatTheFlowDoes pins this sentence and internal/handler's
// TestAdminReset_TheSentPageSaysWhatAskingAgainDoes the page's.
//
// everyBusiness (M14-14) is the per-identity link: one password for every business the person signs
// in to with this address, so the opening sentence says that instead -- still naming no business.
func resetLetter(life string, everyBusiness bool) letter {
	opening := "Someone asked to reset the password of a Taptime administrator account that uses " +
		"this email address. If it was you, use the link below."
	if everyBusiness {
		opening = resetEveryBusiness
	}
	return letter{
		subject: subjectReset,
		heading: "Reset your password",
		before:  []string{opening},
		action:  "Set a new password",
		after: []string{
			"The link works once and stays valid for " + life + ". " + resetAskAgain,
			"Nothing has changed yet: your current password keeps working until you use the " +
				"link. Setting a new one signs you out of Taptime on every device.",
		},
		closing: "If you did not ask for this, you can ignore this email — your password stays as it is.",
	}
}

// resetAskAgain is the reset e-mail's sentence about asking again (M10 EM-7C). True
// in both of the cases the recovery page's sentence once got wrong: a link that timed
// out on its way and was withdrawn no longer works, so asking again sends a new one;
// a link that arrived late still works only as long as the e-mail itself states.
const resetAskAgain = "Asking again sends no new link while this one still works."

// resetEveryBusiness opens the per-identity reset e-mail (M14-14): the one link sets the password of the
// sign-in -- every business LINKED to it, which is what identity_consume_reset writes. Not "every
// business you manage": an account of the same address that is not linked keeps its own password and
// sessions and gets its own, per-account e-mail (M14-14's third-eye audit).
const resetEveryBusiness = "Someone asked to reset the password of your Taptime sign-in that uses this email " +
	"address. The new password will work for every business this sign-in is linked to. If it was you, use " +
	"the link below."

// changedEveryBusiness opens the per-identity notice (M14-14, EM-9): one notice for the sign-in, true for
// exactly the businesses identity_consume_reset wrote and signed out.
const changedEveryBusiness = "The password of your Taptime sign-in that uses this email address was just " +
	"changed for every business this sign-in is linked to, and every device signed in to those businesses " +
	"was signed out."

// passwordChangedLetter is the "your password was changed" notice (M10 EM-9). It
// takes NO argument, so its words are the same for every account: it names nobody
// (PasswordChangedView says why) and it carries no instant, no device and no
// address. Its one action is the sign-in page, which changes nothing by being opened.
//
// THE SENTENCES ARE TRUE ON BOTH PATHS THAT SEND IT. A completed recovery signs the
// account out everywhere and a change from the Account section signs out every
// session but the one that made it, so "any other device ... was signed out" holds
// for both. The advice names the sign-in page's forgotten-password link by what it
// does rather than by its label, so a relabelled link does not make the e-mail wrong.
//
// everyBusiness (M14-14) is the person's notice after a per-identity reset: the same e-mail but for its
// opening, which says the change holds for every business -- the person gets ONE notice, not one per
// business.
func passwordChangedLetter(everyBusiness bool) letter {
	opening := "The password of a Taptime administrator account that uses this email address was just " +
		"changed, and any other device signed in to that account was signed out."
	if everyBusiness {
		opening = changedEveryBusiness
	}
	return letter{
		subject: subjectPasswordChanged,
		heading: "Your password was changed",
		before:  []string{opening},
		action:  "Go to the sign-in page",
		after: []string{
			"If you made this change, there is nothing more to do.",
			"If you did not, someone else may have your password. Open the sign-in page and use its " +
				"forgotten-password link to set a new one straight away.",
		},
		closing: "This email is only a notice. Its one link opens the sign-in page and changes nothing.",
	}
}

// signupVerifyLetter is the registration verification for an address with no Taptime sign-in (M14-17,
// ADR 0031 §5.10): nothing exists until the link is used, and using it asks again for the password the
// form chose -- so a click by somebody who did not choose it creates nothing (R2). It names nobody
// (SignupView says why).
func signupVerifyLetter(life string) letter {
	return letter{
		subject: subjectSignupVerify,
		heading: "Confirm your registration",
		before: []string{
			"Someone started registering a business with Taptime using this email address. If it was " +
				"you, use the link below to finish: you will be asked for the password you chose.",
		},
		action: "Finish registering",
		after: []string{
			"The link works once and stays valid for " + life + ". Nothing has been created yet, and " +
				"nothing will be until the link is used.",
			"Once it is done, you sign in with this email address and the password you chose.",
		},
		closing: "If you did not start a registration, you can ignore this email — nothing will be created.",
	}
}

// signupKnownLetter is the registration letter for an address that already has a Taptime sign-in (M14-17,
// ADR 0031 §5.14's "var olan adresle kayıt"): the new business is added to that sign-in only by its
// owner, proven with their own password -- signed in in the browser that opens the link (R18) or, when
// the sign-in has no active business left and cannot sign in, by typing that password on the link's page
// (M14-17b, the user's decision of 2026-10-27). ONE letter for both (R18: the letter is chosen by "the
// address has a sign-in" alone, never by its businesses), so it names both ways. It names nobody, and it
// says nothing about the person's other businesses.
func signupKnownLetter(life string) letter {
	return letter{
		subject: subjectSignupKnown,
		heading: "A registration used your address",
		before: []string{
			"Someone started registering a new business with Taptime using this email address, which " +
				"already has a Taptime sign-in. If it was you, open the link below to add the new business " +
				"to your sign-in: it asks for your usual Taptime password, either by signing in first in the " +
				"same browser or by typing it on the page the link opens.",
		},
		action: "Add the business",
		after: []string{
			"The link works once and stays valid for " + life + ". Nothing has been created yet, and " +
				"nothing about your sign-in changes until the link is used.",
			"Signing in does not add the business by itself: only the link, confirmed with your password, does.",
		},
		closing: "If you did not start this, you can ignore this email — your sign-in stays as it is.",
	}
}

// emailChangeLetter is the address change's link (T173, ADR 0044 §5.1 step 2): the person asked, from
// their account page, to sign in with this address from now on. Opening the link changes nothing (R19);
// the press on the page it opens does, in the browser where they are signed in (R2).
func emailChangeLetter(life string) letter {
	return letter{
		subject: subjectEmailChange,
		heading: "Confirm your new sign-in email",
		before: []string{
			greetingWithoutName,
			"Someone signed in to Taptime asked to sign in with this email address from now on. If it was " +
				"you, open the link below in the browser where you are signed in to Taptime, then press the " +
				"button on the page it opens.",
		},
		action: "Use this email address",
		after: []string{
			"The link works once and stays valid for " + life + ". Opening it changes nothing until you " +
				"press the button.",
		},
		closing: "If you did not ask for this, you can ignore this email — nothing changes unless the link is used.",
	}
}

// emailChangeTakenLetter is the note a new address that already has a Taptime sign-in receives in place
// of the link (K-E5 (a), ADR 0044 §5.4): the requester's answer is the same either way, and the address's
// owner is told that nothing changed. Its one link is the sign-in page.
func emailChangeTakenLetter() letter {
	return letter{
		subject: subjectEmailChangeTaken,
		heading: "Nothing was changed",
		before: []string{
			"Someone asked to use this address for a Taptime sign-in. It already has one, so nothing changed.",
		},
		action: "Go to the sign-in page",
		after: []string{
			"If it was you, keep signing in with this address as you do now.",
			"If it was not you, there is nothing to do: your sign-in stays as it is.",
		},
		closing: "This email is only a notice. Its one link opens the sign-in page and changes nothing.",
	}
}

// emailChangedLetter is the old address's notice (ADR 0044 §5.1 step 3, K-E10 (vi)). With life set it
// carries the undo link ("within" the link's time left); with life "" -- only when the change wrote no
// undo link, which K-E9 (d) makes unreachable -- its one link is the sign-in page and it says so. It never
// names the new address (K-E8 (a)).
func emailChangedLetter(when, life string) letter {
	if life == "" {
		return letter{
			subject: subjectEmailChanged,
			heading: "Your sign-in email was changed",
			before: []string{
				"Your Taptime sign-in email was changed on " + when + ". If this wasn't you, this address " +
					"can no longer undo it; the earlier change's undo link still works.",
			},
			action: "Go to the sign-in page",
			after: []string{
				"This address no longer signs in to Taptime.",
				"If you made this change, there is nothing to do.",
			},
			closing: "This email is only a notice. Its one link opens the sign-in page and changes nothing.",
		}
	}
	return letter{
		subject: subjectEmailChanged,
		heading: "Your sign-in email was changed",
		before: []string{
			"Your Taptime sign-in email was changed on " + when + ". If this wasn't you, press the button " +
				"below within " + life + " to undo it.",
		},
		action: "Undo this change",
		after: []string{
			"Undoing it puts this address back, signs you out of Taptime everywhere and sends this address " +
				"a link to set a new password.",
			"If you made this change, there is nothing to do: this address no longer signs in to Taptime.",
		},
		closing: "The link works once. Opening it changes nothing until you press the button on the page it opens.",
	}
}

// employeeWithoutName stands in for an employee name nameShown withholds.
const employeeWithoutName = "An employee"

// deletionRequestedLetter is the owners' notice of an employee's "Delete my account" (M16-37, Q46 (b)).
// It says what happened and what did not (the records stay: §4.3, they are the employer's), and what the
// owner owes the person: an answer within a month (GDPR Art. 12(3)). It names the employee only through
// nameShown and carries no address. A person deactivated when they asked keeps their credentials (T59),
// so for them it says nothing was signed out instead.
func deletionRequestedLetter(employeeName, day string, deactivated bool) letter {
	who := employeeWithoutName
	if n, ok := nameShown(employeeName); ok {
		who = n
	}
	closed := "Their phones are signed out."
	if deactivated {
		closed = "Their account was already switched off, so nothing was signed out."
	}
	return letter{
		subject: subjectDeletionRequested,
		heading: "An employee asked to delete their account",
		before: []string{
			greetingWithoutName,
			who + " asked to delete their Taptime account on " + day + ". " + closed,
			"Their clock-in records are kept: they are legal records you control. Decide what to do with " +
				"their data and reply to them within one month (GDPR Art. 12(3)).",
		},
		action:  "Open Taptime",
		after:   []string{"You will find the request on their card in People."},
		closing: "You get this email because you own this business on Taptime.",
	}
}

// staffNames gives the staff letters' greeting and business: the names only for a VIES-verified business
// and only through nameShown (invitationLetter's rule), neutral words otherwise.
func staffNames(employeeName, businessName string, verified bool) (greeting, business string) {
	greeting, business = greetingWithoutName, inviterWithoutName
	if verified {
		if n, ok := nameShown(employeeName); ok {
			greeting = "Hello " + n + ","
		}
		if n, ok := nameShown(businessName); ok {
			business = n
		}
	}
	return greeting, business
}

// staffPasswordLinkLetter is the staff app password's link (M16-51, ADR 0051 §2.3): one letter for the
// first password and a forgotten one. It promises nothing the flow does not do: choosing a password sets
// up no phone -- the first touch at the workplace after signing in does: the plaque, a live QR screen or a
// manager's approval (ADR 0051 §2.4).
func staffPasswordLinkLetter(employeeName, businessName string, verified bool, life string) letter {
	greeting, business := staffNames(employeeName, businessName, verified)
	return letter{
		subject: subjectStaffPasswordLink,
		heading: "Set your app password",
		before: []string{
			greeting,
			business + " lets you sign in to the Taptime app with this email address. Use the link below to " +
				"choose your password.",
		},
		action: "Choose a password",
		after: []string{
			"The link works once and stays valid for " + life + ". Asking again sends no new link while " +
				"this one still works.",
			"After you sign in to the app, finish setting up your phone at work, the way the app shows you.",
		},
		closing: "If you did not ask for this, you can ignore this email — nothing changes unless the link is used.",
	}
}

// staffPasswordSetLetter is the "your app password was set" notice (M16-51): its job is the case where
// the person did NOT set it. Its one link is the bare password page, which says how to set a new one and
// changes nothing.
func staffPasswordSetLetter(employeeName, businessName string, verified bool) letter {
	greeting, business := staffNames(employeeName, businessName, verified)
	if business == inviterWithoutName {
		business = "your employer"
	}
	return letter{
		subject: subjectStaffPasswordSet,
		heading: "Your app password was set",
		before: []string{
			greeting,
			"The password you use to sign in to the Taptime app for " + business + " with this email address " +
				"was just set.",
		},
		action: "See how to change it",
		after: []string{
			"If you set it, there is nothing more to do.",
			"If you did not, someone else may be able to read your email. Ask for a new link from the Taptime " +
				"app's sign-in screen, choose a new password, and tell your manager.",
		},
		closing: "This email is only a notice. Its one link opens a page that changes nothing.",
	}
}

// staffPhoneSetUpLetter is the person's "a new phone was set up" notice (M16-52): a password sign-in's
// invitation was just spent -- a phone is now this person's for this business. ⚠️ DRAFT WORDING, pending
// the user's approval.
func staffPhoneSetUpLetter(employeeName, businessName string, verified bool) letter {
	greeting, business := staffNames(employeeName, businessName, verified)
	if business == inviterWithoutName {
		business = "your employer"
	}
	return letter{
		subject: subjectStaffPhoneSetUp,
		heading: "A phone was set up with your app password",
		before: []string{
			greeting,
			"A phone was just set up to clock in for " + business + " after signing in to the Taptime app " +
				"with this email address and your app password. Any other phone of yours was signed out.",
		},
		action: "See how to change your password",
		after: []string{
			"If it was you, there is nothing more to do.",
			"If it was not, choose a new password from the Taptime app's sign-in screen straight away and tell " +
				"your manager.",
		},
		closing: "This email is only a notice. Its one link opens a page that changes nothing.",
	}
}

// passwordSetupDigestLetter is the owners' hourly summary (M16-52): every phone set up by app sign-in in
// the hour, one line per person. ⚠️ DRAFT WORDING, pending the user's approval.
func passwordSetupDigestLetter(names []string, total int) letter {
	if total < len(names) {
		total = len(names)
	}
	lines := []string{greetingWithoutName}
	switch {
	case total == 1:
		lines = append(lines, "In the last hour, a phone was set up by an employee who signed in to the Taptime app "+
			"with their email address and app password:")
	case total > len(names):
		lines = append(lines, "In the last hour, "+strconv.Itoa(total)+" phones were set up by employees who "+
			"signed in to the Taptime app with their email address and app password. The first "+
			strconv.Itoa(len(names))+" are listed here:")
	default:
		lines = append(lines, "In the last hour, "+strconv.Itoa(total)+" phones were set up by employees who "+
			"signed in to the Taptime app with their email address and app password:")
	}
	for _, n := range names {
		who := employeeWithoutName
		if v, ok := nameShown(n); ok {
			who = v
		}
		lines = append(lines, "• "+who)
	}
	lines = append(lines, "Each person's other phones were signed out.")
	return letter{
		subject: subjectPasswordSetupDigest,
		heading: "Phones were set up by app sign-in",
		before:  lines,
		action:  "Open Taptime",
		after: []string{
			"If you did not expect one of these, open the person's card in People, sign out their phones and " +
				"talk to them.",
			"Odd shapes lists every phone set up by app sign-in in the last 30 days.",
		},
		closing: "You get this email because you own this business on Taptime.",
	}
}

// nameMarks is the punctuation a shown name may carry besides letters, marks,
// digits, spaces and a sentence-ending ".".
const nameMarks = "&'’-–—,()!"

// maxShownNameRunes matches the longest name the product stores: signup's
// MaxCompanyNameRunes and staff's MaxEmployeeNameRunes are both 120
// (TestNames_TheGateTakesEveryStoredLength holds the two together).
const maxShownNameRunes = 120

// nameShown decides whether a tenant or employee name may appear in an e-mail.
//
// 🔴 THE PROBLEM IT ANSWERS (ADR 0022 §8, counted limit 22): signup is open and
// unverified, so a tenant name — and an employee name its manager types — is
// attacker-chosen text. Escaping stops it being MARKUP; it does not stop it being
// read, and mail clients commonly turn an address-shaped run of plain text into a
// link (common behaviour, not measured here). The e-mail is DKIM-signed for
// Taptime's domain, so such a name would be a clickable, authenticated phishing
// link that no template literal wrote.
//
// THE RULE IS AN ALLOWLIST, NOT A LIST OF BAD SHAPES. A name is shown only when
// every rune is a letter, a combining mark, a digit, a space (U+0020) or one of
// nameMarks, at least one is a letter, and a "." ends the name or is followed by
// ' ', ',' or ')' ("Ltd.", "Co., Ltd." and "(Malta Ltd.)" pass; "evil.example"
// does not). Each address shape the tests' detector counts needs a character
// outside that set — ":" for a scheme, "/" for a path or "//", "@" for an
// address, a dot BETWEEN two labels for a domain or an IP literal. The other
// dots are not on the list at all: every code point other than "." whose NFKC
// form holds "." or U+3002 (34 in Unicode 16.0, measured with Python's
// unicodedata; Python's IDNA 2003 codec turns "evil" + c + "example" into
// "evil.example" for c in U+3002, U+FF0E, U+FF61, U+FE52 and U+2024) is
// punctuation, a symbol or an "other number" — never a letter, a mark or a
// decimal digit (the test re-measures the 34 against the running Go's tables).
// Counting bad shapes instead is the approach this repository has watched fail
// one spelling at a time (CLAUDE.md §5's address-range history).
//
// WHAT IT DOES NOT STOP, measured (TestNames_KnownLimitIsALookalikeDotAndPlainProse):
// a character that LOOKS like a dot but is a letter, a mark or a digit — U+A4F8
// (Lm), U+0323 (Mn), U+0660 and U+06F0 (Nd) — is an ordinary name character, so
// "evil<it>example" is shown: it reads like an address to a person, and the
// detector does not join labels with it. Digits (a phone number, full-width
// digits included) and prose are shown too. Look-alike dots that are PUNCTUATION
// (U+00B7, U+30FB, U+2027) are withheld, because punctuation is not on the list.
//
// A NAME THAT FAILS IS WITHHELD, NOT CLEANED. Rewriting it would put a string in
// the e-mail that its owner never typed; dropping it leaves a correct e-mail with
// neutral words. Ordinary names pass (TestNames_AnOrdinaryNameIsShownVerbatim
// reads every name in the seed), and an unusual one costs only its own
// appearance. The same rule also keeps control characters, line breaks, U+2028
// and bidi overrides out of the text part, which has no escaping at all.
func nameShown(s string) (string, bool) {
	if s == "" || !utf8.ValidString(s) || utf8.RuneCountInString(s) > maxShownNameRunes {
		return "", false
	}
	letters := 0
	for i, r := range s {
		switch {
		case unicode.IsLetter(r):
			letters++
		case unicode.IsMark(r), unicode.IsDigit(r), r == ' ', strings.ContainsRune(nameMarks, r):
		case r == '.':
			// A dot may end the name or be followed by ' ', ',' or ')': none of the
			// three can continue a label, so "Co., Ltd." and "(Malta Ltd.)" pass and
			// "evil.example" does not.
			if next := i + 1; next < len(s) && s[next] != ' ' && s[next] != ',' && s[next] != ')' {
				return "", false
			}
		default:
			return "", false
		}
	}
	if letters == 0 {
		return "", false
	}
	return s, true
}
