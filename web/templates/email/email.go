// Package email renders Taptime's transactional e-mails (M10 EM-4; normative
// source ADR 0022 §8): the invitation, the password reset and — since M10 EM-9 —
// the "your password was changed" notice. Each renderer returns a mail.Message
// with Subject, Text and HTML filled; To and Ref stay empty and are the caller's:
// internal/handler's emailResetChannel for the reset (EM-5) and the notice (EM-9),
// its invitation sink for the invitation (M10 EM-7B, inviteemail.go).
//
// ONE STRUCTURE, THREE MESSAGES. Every e-mail is a letter (letter.go): a heading,
// paragraphs, one action and a closing line, rendered by ONE templ component
// (message.templ) and by ONE plain-text writer (text.go). So the properties below
// hold for every message by construction of the shared code, and the HTML and the
// text part cannot say different things — they print the same strings. The notice
// is a third letter value plus its own link check (checkSignInLink); it added no
// markup.
//
// THE NOTICE CARRIES NO CREDENTIAL, BY ITS SIGNATURE. Its one link is the sign-in
// page — exactly BaseURL + "/admin/login", no query, no fragment — so there is no
// value slot a code or a token could travel in, and its view has no name field:
// the words are the same bytes for every account (ADR 0022 §8; EM-7B's decision —
// names only for a VIES-verified business — was taken for the invitation, and this
// notice still shows none).
//
// WHY THE LINK IS A PARAMETER AND NOT A FIELD. The link carries the activation
// code or the reset token (§4.7 material). Taking it as an argument, rather than
// inside a view struct, means this package adds no new carrier that could be
// printed: the link lives in the caller's variable and then in the returned
// mail.Message, whose own printing paths are redacted (internal/mail). Every
// VALIDATION error below (ErrBaseURL, ErrLink, ErrLifetime) is a sentinel that
// quotes no value; the one other error, from render, wraps templ's rendering
// error, which comes from the writer (a strings.Builder) and carries no text of
// the message.
//
// THE CLAIM, IN THREE PARTS AND ONLY THREE (agent-brief, M10 OP-6/OP-7). Threat
// model: these pins hold against ACCIDENTAL drift in this package — its renderers,
// its letters, its link and name checks and its one templ component; code written on
// purpose to get past a pin is the subject of code review.
//
// PART I — TODAY'S CODE, MEASURED (email_test.go):
//   - each part carries exactly ONE absolute URL and it is the link: in the HTML
//     the only scheme-or-"//" occurrence is the one href, whose value is the link;
//     in the text part the link stands once on its own line. All three renderers
//     (renderEach in the tests), a plain and a hostile name set —
//     TestRender_EachPartCarriesExactlyOneAbsoluteURL;
//   - the link is the expected address: BaseURL (trailing slashes trimmed, as
//     internal/invite and the reset handler trim it) + the path + "?<param>=" +
//     1..128 of [A-Za-z0-9_-]. The table refuses, with ErrLink or ErrBaseURL and
//     an empty Message: another host, path or parameter, a second parameter
//     ("&next=x"), a fragment, a quote, a space, an escape, an empty or long
//     value; a base that is relative, of another scheme, with user info, a query,
//     a fragment, an escape, a "//" path, a quote, a space, an apostrophe or an
//     ampersand in its path, no host name (":443", "-"), a label that starts or
//     ends with '-', an empty label, a 64-byte label, a 254-byte host (63- and
//     253-byte controls pass), an empty or out-of-range port, an IPv6 literal, or
//     plain http on a host that is not loopback — a public name or address, a
//     private 10/8 or 192.168/16 address, a name that merely starts with "127."
//     or "127.0.0.1.", or ends in "localhost" without the dot
//     (http://localhost:8080, 127.0.0.1 and *.localhost pass); the host rule is
//     syntax only, so "999.999.999.999" and "1.2.3" pass (known-limit rows) —
//     TestRender_RefusesALinkOutsideTheExpectedAddress; the reset link
//     internal/adminauth mints is accepted — TestRender_AcceptsTheResetLinkAdminauthMints;
//   - the notice's link is exactly BaseURL (trailing slashes trimmed) + "/admin/login"
//     under the same base rule: a query (a token, a code, an empty "?"), a
//     fragment, another path (the reset or activation page, a trailing slash, an
//     upper-case path, a longer path), another host or a relative link is refused
//     with ErrLink, a base the rule refuses with ErrBaseURL, each with an empty
//     Message — TestRender_RefusesASignInLinkOutsideTheSignInPage; and the notice
//     is the SAME bytes in both parts on every render (its words carry nothing
//     about an account), its text holds no '?', '=', reset or activation path,
//     and its one URL is the sign-in page —
//     TestPasswordChanged_IsTheSameWordsForEveryAccountAndCarriesNoCredential;
//   - nothing remote: the HTML holds no <img, <link, <script, <style, @font-face,
//     @import, url( and no src/srcset/background attribute, its elements are
//     exactly html, head, meta, title, body, div, p, h1 and a, and its attributes
//     only lang, charset, name, content, style and href —
//     TestRender_LoadsNothingAndUsesOnlyTheseElements;
//   - the invitation names the business and the person ONLY for a business VIES
//     verified (InvitationView.TenantVerified; its zero value names nobody): call-back
//     prose with a phone number and an ordinary pair are both shown verified and
//     absent unverified, the neutral words standing in, and a verified address-shaped
//     name is still withheld — TestInvitation_NamesNobodyUnlessTheBusinessIsVerified
//     (M10 EM-7B; every name bullet below is measured on a verified render);
//   - names: a tenant or employee name is shown only when every rune is a
//     letter, a mark, a digit, a space or one of & ' ’ - – — , ( ) !, it has a
//     letter, and each "." ends it or is followed by ' ', ',' or ')' (nameShown).
//     Counted over all printable ASCII: between two letters exactly the 62
//     letters and digits and & ' - , ( ) ! are shown —
//     TestNames_EveryASCIICharacterBetweenTwoLetters; after a "." exactly ' ',
//     ')' and ',' (0x20..0x7E) — TestNames_TheDotRule, with its table. Over the
//     LISTED hostile
//     set — URLs, bare and dotted domains, each of the 34 code points whose NFKC
//     form holds a dot, three punctuation look-alike dots (U+00B7, U+30FB,
//     U+2027), an address with "@", an IP literal, "javascript:", markup, a bidi
//     override, a zero-width space, CR, LF, U+2028/U+2029, NEL, TAB, a name with
//     no letter — the name is withheld, the neutral words stand in, and the
//     visible HTML text holds no linkifiable run while the text part holds none
//     outside the link — TestNames_AnAddressShapedNameIsWithheld (the detector's
//     own control: TestLinkifiable_CatchesWhatItExistsToCatch); a name with a
//     line break never adds a line to the text part —
//     TestNames_ALineBreakNeverReachesTheTextPart; ordinary names — Maltese
//     ċ ġ ħ ż, "Ltd.", "&", apostrophes, and every tenant and employee name in
//     test/fixtures/seed.sql (read one per row, the row count checked by a second
//     anchor: 2 and 36 today) — are shown, verbatim in the text part and escaped
//     in the HTML — TestNames_AnOrdinaryNameIsShownVerbatim;
//   - escaping: whatever text reaches the template is HTML-escaped (<script>,
//     quotes, &), measured with the gate bypassed — TestTemplate_EscapesWhateverReachesIt;
//   - the subject: a constant, printable ASCII, no "=?", unchanged by
//     mime.QEncoding (S9) while a Maltese string is encoded to "=?utf-8?q?", and
//     the whole Message passes internal/mail's composer (Send answers timeout,
//     not invalid_message, before any connection) —
//     TestSubject_IsFixedASCIIAndPassesTheMailComposer;
//   - colour: every text node of the HTML sits on an explicit palette ground in
//     an explicit palette colour and every pair clears WCAG AA 4.5:1; every
//     "#"-run of hex digits is six digits and a palette token; every colour-
//     bearing declaration (color, *color*, background*, border*, outline*,
//     text-decoration*, column-rule*, -webkit-text-stroke*, text-emphasis*,
//     shadows, fill, stroke) holds only palette hexes, lengths and line-style
//     keywords; no opacity, filter, backdrop-filter or blend mode is declared —
//     TestContrast_EveryTextOnItsGroundClearsAA (its controls:
//     TestContrast_MathIsNotVacuous, TestContrast_ColourReaderCatchesWhatItExistsToCatch);
//   - the lifetime phrase never overstates the duration it is given —
//     TestLifetime_NeverOverstates; the two parts say the same sentences —
//     TestRender_TheTwoPartsSayTheSameWords; the invitation says to open the link
//     in the phone's main browser, "the one that opens when you tap a link", and
//     never "own browser" — TestInvitation_SaysToUseThePhonesMainBrowser; the
//     user-facing brand only — TestRender_SaysTaptimeNotTheCodeName; Space Grotesk
//     named first (a local font, no @font-face) on the wordmark, the heading and
//     the button — TestRender_DisplayFaceOnWordmarkHeadingAndButton.
//
// PART II — NAMED PINS, AND EXACTLY WHAT EACH CATCHES (each mutation was run;
// the M10 EM-4 card lists them, and the EM-9 card the notice's):
//   - TestRender_EachPartCarriesExactlyOneAbsoluteURL: a second link (in the
//     footer, or the link as the button's visible text), a remote image or style,
//     the link dropped from the text part or sharing a line with its label, a
//     greeting that bypasses nameShown;
//   - TestRender_RefusesALinkOutsideTheExpectedAddress: checkLink accepting any
//     link, its byte rule or length bound dropped, '%' or '&' and '=' admitted;
//     validBase admitting another scheme, no host name, any byte, a "//" path,
//     any port, plain http anywhere, or dropping its equality with its own parse;
//     loopbackHost widened to a "127." prefix, to a "localhost" suffix without
//     the dot, or to private addresses; validHostName's 63- or 253-byte bound
//     dropped, or a leading '-' admitted;
//   - TestRender_RefusesASignInLinkOutsideTheSignInPage: checkSignInLink accepting
//     any link, a prefix match in place of equality (a query or a token after the
//     path), a case-insensitive match, its validBase call dropped, the sign-in
//     path changed; TestPasswordChanged_IsTheSameWordsForEveryAccountAndCarriesNoCredential:
//     a per-render value in the words, a '?' or a reset path in the text, the
//     "changes nothing" sentence dropped (a second URL in the notice's words is
//     TestRender_EachPartCarriesExactlyOneAbsoluteURL's, a non-ASCII notice subject
//     TestSubject_IsFixedASCIIAndPassesTheMailComposer's);
//   - TestRender_LoadsNothingAndUsesOnlyTheseElements: any new element (an
//     image, a font link, a script, a style block), the listed strings, any new
//     attribute (bgcolor=, …), the UTF-8 declaration removed;
//   - TestNames_AnAddressShapedNameIsWithheld: nameShown admitting everything,
//     the dot rule dropped, ':', '/', '@', U+3002 or U+00B7 admitted, a name with
//     no letter admitted; TestNames_EveryASCIICharacterBetweenTwoLetters: any
//     one ASCII character added to the list (';', '?', '=', '%', '_', '<', '*'
//     measured); TestNames_TheDotRule: any other ASCII character admitted after a
//     '.', or ',' and ')' refused after it;
//   - TestNames_ALineBreakNeverReachesTheTextPart: a control character or any
//     Unicode space admitted;
//   - TestNames_AnOrdinaryNameIsShownVerbatim: the gate tightened so that a
//     "." inside a name ("Co. Ltd.") is withheld (the cost side), and — through
//     seedNames — a seed row the reader skips;
//   - TestTemplate_EscapesWhateverReachesIt: a templ.Raw in the component;
//   - TestSubject_IsFixedASCIIAndPassesTheMailComposer: a name in the subject, a
//     non-ASCII subject;
//   - TestContrast_EveryTextOnItsGroundClearsAA: a label colour below 4.5:1 on
//     its ground, an off-palette six-digit hex, a named colour ("red") in a
//     border or in the button's own text-decoration, an 8-digit hex, a filter,
//     the page grounds removed so text would sit on the client's own;
//   - TestLifetime_NeverOverstates: rounding up, exactly one hour read as
//     minutes, a lifetime under a minute accepted;
//   - TestRender_TheTwoPartsSayTheSameWords: a sentence dropped from one part;
//     TestInvitation_SaysToUseThePhonesMainBrowser: the main-browser sentence
//     dropped or turned back into "own browser";
//     TestNames_TheGateTakesEveryStoredLength: the bound below a stored length;
//     TestRender_DisplayFaceOnWordmarkHeadingAndButton: the button's stack
//     without Space Grotesk first;
//   - the measured limits: TestNames_KnownLimitIsALookalikeDotAndPlainProse
//     (every dot look-alike that is a letter, a mark or a digit — U+A4F8, U+0323,
//     U+0660, U+06F0 measured — digits, full-width digits and call-back prose are
//     shown) and TestNames_KnownLimitIsAnUnusualNameWithheld (the cost: "J.B.
//     Bar", "Fish/Chips" and the like are withheld) each turn red when their
//     limit stops being true, so the text stating it is updated.
//
// PART III — Any form not listed above is the subject of code review — no
// completeness claim.
//
// KNOWN LIMITS: what e-mail clients autolink is NOT measured — the detector is
// ours and deliberately broad (ADR 0022 counted limit 22); every character that
// looks like a dot but is a letter, a mark or a digit (not a label separator for
// the detector) is shown, so such a name reads like an address to a person; a
// phone number (data detectors are not measured), full-width digits and plain
// attacker prose are shown BY nameShown — which is why the invitation reaches
// nameShown only for a VIES-verified business (the user's decision of 2026-10-09,
// EM-7B; VIES proves the number exists, not who owns it, so this raises the bar and
// does not close the risk); a real but unusual name with a character outside
// the allowlist is withheld; the lifetime phrase is the caller's duration
// floored, not the time left when the e-mail is read; how a client's dark mode
// repaints the inline colours is not measured; an element's own colour may be
// dropped where an ancestor sets the same one, since the contrast test reads the
// nearest explicit colour (mutation M27 of the card, green — that is the claim,
// not a gap in it).
package email

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/atknatk/tappa/internal/mail"
)

// The fixed subjects (ADR 0022 §4, §8): printable ASCII, no "=?", no name. mime's
// Q encoder returns them unchanged, so they travel as written.
const (
	subjectInvitation      = "Your Taptime invitation"
	subjectReset           = "Reset your Taptime password"
	subjectPasswordChanged = "Your Taptime password was changed"
	// subjectEmailVerification is the identity's e-mail verification (M14-18, ADR 0031 §5.14).
	subjectEmailVerification = "Confirm your email address for Taptime"
	// M14-17 (ADR 0031 §5.14): the registration's two letters -- the new address's verification and
	// the existing address's "a registration was started with your address".
	subjectSignupVerify = "Confirm your Taptime registration"
	subjectSignupKnown  = "A Taptime registration used your address"
	// subjectAdminInvitation is the manager invitation's (M14-15, ADR 0031 §5.14).
	subjectAdminInvitation = "You're invited to manage a business on Taptime"
	// M14-22 (ADR 0031 §5.7's note of 2026-10-29): the link that adds the person's other businesses to
	// their sign-in, and the one notice after it.
	subjectLinkBusinesses  = "Add your businesses to your Taptime sign-in"
	subjectBusinessesAdded = "Businesses were added to your Taptime sign-in"
	// T173 (ADR 0044 §5.1, K-E5, K-E10 (vi)): the sign-in address change's three letters -- the link to
	// the new address, the linkless note to a new address that already has a sign-in, and the notice to
	// the old address (with its undo link, or -- only when no undo link was written -- without).
	subjectEmailChange      = "Confirm your new Taptime sign-in email"
	subjectEmailChangeTaken = "Someone tried to use this address on Taptime"
	subjectEmailChanged     = "Your Taptime sign-in email was changed"
	// subjectDeletionRequested is the owners' notice of an employee's "Delete my account" (M16-37,
	// Q46 (b)).
	subjectDeletionRequested = "An employee asked to delete their Taptime account"
	// subjectStaffPasswordLink / subjectStaffPasswordSet are the staff app password's link and its
	// "password set" notice (M16-51, ADR 0051 §2.3).
	subjectStaffPasswordLink = "Set your Taptime app password"
	subjectStaffPasswordSet  = "Your Taptime app password was set"
	// M16-52 (ADR 0051 §2.4.7; ADR 0022's 2026-11-25 note): the person's "a new phone was set up" and the
	// owners' hourly summary of phones set up by app sign-in. ⚠️ DRAFT WORDING, pending the user's approval.
	subjectStaffPhoneSetUp     = "A phone was set up with your Taptime app password"
	subjectPasswordSetupDigest = "Phones were set up by app sign-in on Taptime"
)

// Where each link must point, relative to the configured BaseURL. They are the
// routes the producers build today: internal/invite's activationURL writes
// "/activate?" + url.Values{"code": …}, and the reset handler hands
// internal/adminauth's Link the base "/admin/reset/new", which appends "?t=".
const (
	activatePath  = "/activate"
	activateParam = "code"
	resetPath     = "/admin/reset/new"
	resetParam    = "t"
	// signInPath is the panel's sign-in page, the notice's one link (EM-9). It is
	// internal/handler's adminLoginPath written a second time, deliberately: this
	// package cannot import that one, and the second copy is HELD rather than
	// trusted — the handler builds the link from its own constant and this one
	// checks it, so the two disagreeing refuses every render, and the e-mail
	// channel's constructor renders once at boot (NewEmailResetChannel).
	signInPath = "/admin/login"
	// verifyPath / verifyParam are the e-mail verification's link (M14-18): internal/adminauth's
	// VerifyPath and VerifyParam written a second time for signInPath's reason -- the producer builds
	// the link from its constants, this package checks it (TestRender_AcceptsTheVerificationLinkAdminauthMints).
	verifyPath  = "/admin/verify-email"
	verifyParam = "t"
	// linkPath / linkParam are the link by e-mail's link (M14-22): internal/adminauth's LinkPath and
	// LinkParam written a second time for signInPath's reason
	// (TestRender_AcceptsTheLinkBusinessesLinkAdminauthMints).
	linkPath  = "/admin/link-businesses"
	linkParam = "t"
	// signupConfirmPath is the registration link's page (M14-17): internal/handler's
	// signupConfirmPath, held here like signInPath (the handler's constructor renders once at boot).
	signupConfirmPath  = "/admin/signup/confirm"
	signupConfirmParam = "t"
	// adminInvitePath is the manager invitation's page (M14-15): internal/adminauth's InvitePath and
	// InviteParam written a second time for signInPath's reason -- the producer builds the link from its
	// own constants, this package checks it (TestRender_AcceptsTheAdminInvitationLinkAdminauthMints).
	adminInvitePath  = "/admin/invite"
	adminInviteParam = "t"
	// changeEmailPath / undoEmailPath are the address change's two links (T173): internal/adminauth's
	// ChangeEmailPath and UndoEmailPath written a second time for signInPath's reason
	// (TestRender_AcceptsTheEmailChangeLinksAdminauthMints).
	changeEmailPath  = "/admin/change-email"
	changeEmailParam = "t"
	undoEmailPath    = "/admin/undo-email-change"
	undoEmailParam   = "t"
	// staffPasswordPath / staffPasswordParam are the staff app password's page (M16-51): internal/adminauth's
	// StaffPasswordPath and StaffPasswordParam written a second time for signInPath's reason -- the producer
	// builds the link from its constants, this package checks it (the handler renders both letters once at
	// boot). The notice links to the bare page, with no query.
	staffPasswordPath  = "/staff/password"
	staffPasswordParam = "t"
)

// maxLinkValue bounds the code or token in a link. Both producers write 43
// characters of unpadded base64url (32 random bytes); the bound leaves room for a
// longer value and refuses an absurd one.
const maxLinkValue = 128

var (
	// ErrBaseURL: the configured base is not an absolute http(s) origin with an
	// optional plain path.
	ErrBaseURL = errors.New("email: the base URL is not an absolute http or https origin with a plain path")
	// ErrLink: the link is not the expected address under the base.
	ErrLink = errors.New("email: the link is not the expected address under the base URL")
	// ErrLifetime: the link's lifetime is under a minute.
	ErrLifetime = errors.New("email: the link's lifetime is under a minute")
	// ErrCount: the notice of added businesses was asked for with no business added (M14-22).
	ErrCount = errors.New("email: the notice counts no business")
)

// InvitationView is what the invitation says besides its link. It carries no
// secret.
type InvitationView struct {
	// BaseURL is the deployment's configured origin (cfg.BaseURL). The link must
	// be BaseURL + "/activate?code=" + the code.
	BaseURL string
	// EmployeeName and TenantName appear in the body only, only when TenantVerified
	// is true, and then only when nameShown accepts them; otherwise neutral words
	// stand in.
	EmployeeName string
	TenantName   string
	// TenantVerified is true only for a business whose VAT number VIES confirmed
	// (tenants.vat_verified IS TRUE). FALSE — THE ZERO VALUE — WITHHOLDS BOTH NAMES,
	// whatever they are (user decision 2026-10-09, ADR 0022 counted limit 22): an
	// unverified business's name, and the person name its manager typed, are text an
	// open signup chose, and this e-mail is DKIM-signed for Taptime's domain. A caller
	// that forgets the field sends the neutral e-mail, never a named one.
	TenantVerified bool
	// ValidFor is the link's lifetime: the invitation's expires_at − created_at.
	ValidFor time.Duration
}

// ResetView is what the reset e-mail says besides its link.
//
// IT NAMES NOBODY, ON PURPOSE. The reset delivery carries no name today
// (ResetDelivery: recipient, link, expiry), and a business name here would put
// signup-chosen text into an e-mail that anyone can trigger for any address
// (ADR 0022 counted limit 22). The cost — one address that belongs to several
// administrator accounts gets one e-mail per account that look alike — was EM-5's
// to weigh, and EM-5 kept the e-mail nameless (internal/handler's
// emailResetChannel); a name added later goes through nameShown.
type ResetView struct {
	// BaseURL is cfg.BaseURL; the link must be BaseURL + "/admin/reset/new?t=" +
	// the token.
	BaseURL string
	// ValidFor is the link's lifetime (adminauth.ResetTTL today).
	ValidFor time.Duration
	// EveryBusiness: a per-identity link (M14-14, ADR 0031 §5.14's "kimlik başına sıfırlama") -- one
	// link resets the sign-in's password for every business LINKED to it (an unlinked account of the
	// same address is not touched). The e-mail says that in one sentence and still names no business. False (the zero value) is the per-row e-mail,
	// unchanged byte for byte.
	EveryBusiness bool
}

// PasswordChangedView is what the "your password was changed" notice needs besides
// its link (M10 EM-9).
//
// IT HAS NO NAME FIELD, AND NO FIELD FOR A CODE, A TOKEN OR AN INSTANT, ON PURPOSE.
// The invitation names a business and a person only when VIES verified the business
// (EM-7B, ADR 0022 counted limit 22); the notice shows no name at all; it says WHEN only
// through the message's own Date header, so it needs no time zone; and a value slot
// is where a credential could one day be put, so there is none.
type PasswordChangedView struct {
	// BaseURL is cfg.BaseURL; the link must be exactly BaseURL + "/admin/login".
	BaseURL string
	// EveryBusiness: the change was a per-identity reset (M14-14) -- the person's ONE notice for every
	// business (EM-9, ADR 0031 §5.14). It is a fact about the change, not a name: the notice still
	// names nobody. False (the zero value) is the per-account notice, unchanged byte for byte.
	EveryBusiness bool
}

// SignupView is what the registration letters say besides their link (M14-17, ADR 0031 §5.10, §5.14).
//
// IT NAMES NOBODY AND NO BUSINESS, ON PURPOSE: anyone can start a registration with any address, so
// the business name and the person's name are text a stranger chose -- ADR 0022 counted limit 22's
// reason, and the reset e-mail's. And there is no field that says which of the two letters this is:
// the caller picks the renderer.
type SignupView struct {
	// BaseURL is cfg.BaseURL; the link must be BaseURL + "/admin/signup/confirm?t=" + the token.
	BaseURL string
	// ValidFor is the link's lifetime: the time it has left when the e-mail is sent.
	ValidFor time.Duration
}

// RenderSignupVerification renders the new address's letter: open the link and re-enter the password
// chosen in the form. The returned Message has Subject, Text and HTML; the caller sets To and Ref.
func RenderSignupVerification(ctx context.Context, link string, v SignupView) (mail.Message, error) {
	return renderSignup(ctx, link, v, signupVerifyLetter)
}

// RenderSignupKnownAddress renders the existing address's letter: someone started a registration with
// this address; if it was you, sign in and open the link in the same browser.
func RenderSignupKnownAddress(ctx context.Context, link string, v SignupView) (mail.Message, error) {
	return renderSignup(ctx, link, v, signupKnownLetter)
}

func renderSignup(ctx context.Context, link string, v SignupView, letterOf func(life string) letter) (mail.Message, error) {
	if err := checkLink(v.BaseURL, signupConfirmPath, signupConfirmParam, link); err != nil {
		return mail.Message{}, err
	}
	life, err := lifetime(v.ValidFor)
	if err != nil {
		return mail.Message{}, err
	}
	return render(ctx, letterOf(life), link)
}

// RenderPasswordChanged renders the notice for the sign-in page's address. The
// returned Message has Subject, Text and HTML; the caller sets To and Ref.
func RenderPasswordChanged(ctx context.Context, link string, v PasswordChangedView) (mail.Message, error) {
	if err := checkSignInLink(v.BaseURL, link); err != nil {
		return mail.Message{}, err
	}
	return render(ctx, passwordChangedLetter(v.EveryBusiness), link)
}

// checkSignInLink holds the notice's link to ONE string: the base (trailing slashes
// trimmed, as checkLink trims it) + signInPath, compared EXACTLY. checkLink's shape
// does not fit — it requires "?<param>=<value>", and this link must have no query at
// all — so the base goes through the same validBase and the rest is equality: a
// query, a fragment, a token, a second path segment or another spelling of the path
// is a different string and is refused.
func checkSignInLink(baseURL, link string) error {
	base := strings.TrimRight(baseURL, "/")
	if !validBase(base) {
		return ErrBaseURL
	}
	if link != base+signInPath {
		return ErrLink
	}
	return nil
}

// EmailVerificationView is what the e-mail verification says besides its link (M14-18, ADR 0031
// §5.14: "e-posta doğrulaması (var olan kimlik)").
//
// IT NAMES NOBODY AND NO BUSINESS: it is sent to the identity's own registered address, and the act
// it confirms is the address's, not a business's. It carries no value slot but the lifetime.
type EmailVerificationView struct {
	// BaseURL is cfg.BaseURL; the link must be BaseURL + "/admin/verify-email?t=" + the token.
	BaseURL string
	// ValidFor is the link's lifetime (24 hours, 00072).
	ValidFor time.Duration
}

// RenderEmailVerification renders the verification e-mail for its link. The returned Message has
// Subject, Text and HTML; the caller sets To and Ref.
func RenderEmailVerification(ctx context.Context, link string, v EmailVerificationView) (mail.Message, error) {
	if err := checkLink(v.BaseURL, verifyPath, verifyParam, link); err != nil {
		return mail.Message{}, err
	}
	life, err := lifetime(v.ValidFor)
	if err != nil {
		return mail.Message{}, err
	}
	return render(ctx, verificationLetter(life), link)
}

// LinkBusinessesView is what the link by e-mail says besides its link (M14-22; ADR 0031 §5.7's note
// of 2026-10-29).
//
// IT NAMES NOBODY AND NO BUSINESS: it is sent to the identity's own registered address, and before the
// link is used nothing names the other businesses (the user's decision). Its one value slot is the
// lifetime.
type LinkBusinessesView struct {
	// BaseURL is cfg.BaseURL; the link must be BaseURL + "/admin/link-businesses?t=" + the token.
	BaseURL string
	// ValidFor is the link's lifetime (24 hours, 00084).
	ValidFor time.Duration
}

// RenderLinkBusinesses renders the link by e-mail for its link. The returned Message has Subject, Text
// and HTML; the caller sets To and Ref.
func RenderLinkBusinesses(ctx context.Context, link string, v LinkBusinessesView) (mail.Message, error) {
	if err := checkLink(v.BaseURL, linkPath, linkParam, link); err != nil {
		return mail.Message{}, err
	}
	life, err := lifetime(v.ValidFor)
	if err != nil {
		return mail.Message{}, err
	}
	return render(ctx, linkBusinessesLetter(life), link)
}

// BusinessesAddedView is what the notice after the link says besides its link (M14-22): the count of
// businesses the link added -- the mailbox owner's own fact (the link's sender and reader are one
// person) -- and NO name: a notice that names nothing is the same shape for every person, and nothing
// a business typed reaches a letter Taptime signs.
type BusinessesAddedView struct {
	// BaseURL is cfg.BaseURL; the link must be exactly BaseURL + "/admin/login".
	BaseURL string
	// Count is how many businesses were added: at least 1 (a click that added none sends no notice).
	Count int
}

// RenderBusinessesAdded renders the notice for the sign-in page's address. The returned Message has
// Subject, Text and HTML; the caller sets To and Ref.
func RenderBusinessesAdded(ctx context.Context, link string, v BusinessesAddedView) (mail.Message, error) {
	if err := checkSignInLink(v.BaseURL, link); err != nil {
		return mail.Message{}, err
	}
	if v.Count < 1 {
		return mail.Message{}, ErrCount
	}
	return render(ctx, businessesAddedLetter(v.Count), link)
}

// EmailChangeView is what the address change's link says besides its link (T173, ADR 0044 §5.1).
//
// IT NAMES NOBODY AND NO BUSINESS: the recipient is the address being proven, which may be anybody's
// until the link is used. Its one value slot is the lifetime.
type EmailChangeView struct {
	// BaseURL is cfg.BaseURL; the link must be BaseURL + "/admin/change-email?t=" + the token.
	BaseURL string
	// ValidFor is the link's lifetime (24 hours, 00101).
	ValidFor time.Duration
}

// RenderEmailChange renders the change letter for its link. The returned Message has Subject, Text and
// HTML; the caller sets To and Ref.
func RenderEmailChange(ctx context.Context, link string, v EmailChangeView) (mail.Message, error) {
	if err := checkLink(v.BaseURL, changeEmailPath, changeEmailParam, link); err != nil {
		return mail.Message{}, err
	}
	life, err := lifetime(v.ValidFor)
	if err != nil {
		return mail.Message{}, err
	}
	return render(ctx, emailChangeLetter(life), link)
}

// RenderEmailChangeTaken renders the note a new address that already has a Taptime sign-in receives
// instead of a link (K-E5 (a)). Its one link is the sign-in page (the password notice's rule): it carries
// no credential. The returned Message has Subject, Text and HTML; the caller sets To and Ref.
func RenderEmailChangeTaken(ctx context.Context, link string, v PasswordChangedView) (mail.Message, error) {
	if err := checkSignInLink(v.BaseURL, link); err != nil {
		return mail.Message{}, err
	}
	return render(ctx, emailChangeTakenLetter(), link)
}

// EmailChangedView is what the old address's notice says besides its link (T173, ADR 0044 §5.1 step 3,
// K-E8 (a)): WHEN the change happened and, with an undo link, how long the link works. It never names the
// new address -- the old mailbox may be somebody else's now.
type EmailChangedView struct {
	// BaseURL is cfg.BaseURL. With an undo link the link must be BaseURL + "/admin/undo-email-change?t="
	// + the token; without one (Undo false), exactly BaseURL + "/admin/login".
	BaseURL string
	// Undo: the letter carries the undo link (identity_change_email wrote one).
	Undo bool
	// ChangedAt is when the change committed; printed in UTC (the identity has no business's zone).
	ChangedAt time.Time
	// ValidFor is the undo link's time left (7 days, 00101) -- read only when Undo.
	ValidFor time.Duration
}

// RenderEmailChanged renders the old address's notice. The returned Message has Subject, Text and HTML;
// the caller sets To and Ref.
func RenderEmailChanged(ctx context.Context, link string, v EmailChangedView) (mail.Message, error) {
	when := v.ChangedAt.UTC().Format("2 January 2006 at 15:04") + " UTC"
	if !v.Undo {
		if err := checkSignInLink(v.BaseURL, link); err != nil {
			return mail.Message{}, err
		}
		return render(ctx, emailChangedLetter(when, ""), link)
	}
	if err := checkLink(v.BaseURL, undoEmailPath, undoEmailParam, link); err != nil {
		return mail.Message{}, err
	}
	life, err := lifetime(v.ValidFor)
	if err != nil {
		return mail.Message{}, err
	}
	return render(ctx, emailChangedLetter(when, life), link)
}

// DeletionRequestedView is what the owners' notice of an employee's deletion request says besides its
// link (M16-37, Q46 (b)): who asked and on which day.
//
// THE NAME GOES THROUGH nameShown AND NOTHING ELSE -- NO VIES GATE, unlike the invitation. The
// invitation reaches any address a manager typed, so a name there is text a stranger may read; this
// notice reaches only the OWNERS of the business whose own staff typed the name, who see the same name
// on the People page. A withheld name reads "An employee". It carries no address of anybody: the
// employee's is not a field, and the recipient's is the caller's mail.Message.To.
type DeletionRequestedView struct {
	// BaseURL is cfg.BaseURL; the link must be exactly BaseURL + "/admin/login".
	BaseURL string
	// EmployeeName is the person's name as the business stores it.
	EmployeeName string
	// RequestedAt is when the request was recorded; Zone is the business's zone (nil reads UTC). Only
	// the day is printed.
	RequestedAt time.Time
	Zone        *time.Location
	// Deactivated says the person was deactivated when they asked: their credentials are not revoked
	// (T59), so the letter does not say their phones are signed out.
	Deactivated bool
}

// RenderDeletionRequested renders the owners' notice for the sign-in page's address. The returned
// Message has Subject, Text and HTML; the caller sets To and Ref.
func RenderDeletionRequested(ctx context.Context, link string, v DeletionRequestedView) (mail.Message, error) {
	if err := checkSignInLink(v.BaseURL, link); err != nil {
		return mail.Message{}, err
	}
	zone := v.Zone
	if zone == nil {
		zone = time.UTC
	}
	return render(ctx, deletionRequestedLetter(v.EmployeeName, v.RequestedAt.In(zone).Format("2 January 2006"), v.Deactivated), link)
}

// StaffPasswordLinkView is what the staff app password's link says besides its link (M16-51, ADR 0051
// §2.3).
//
// NAMES ONLY FOR A VERIFIED BUSINESS (ADR 0051 §2.3.6, [B2-O-d]): anyone can ask for this e-mail for any
// address, so the business's name and the person's are text an open signup chose -- shown only when VIES
// verified the business, and then only through nameShown (the invitation's rule). It carries no address.
type StaffPasswordLinkView struct {
	// BaseURL is cfg.BaseURL; the link must be BaseURL + "/staff/password?t=" + the token.
	BaseURL      string
	EmployeeName string
	BusinessName string
	// BusinessVerified is tenants.vat_verified IS TRUE. False -- the zero value -- withholds both names.
	BusinessVerified bool
	// ValidFor is the link's lifetime (an hour).
	ValidFor time.Duration
}

// RenderStaffPasswordLink renders the link e-mail. The returned Message has Subject, Text and HTML; the
// caller sets To and Ref.
func RenderStaffPasswordLink(ctx context.Context, link string, v StaffPasswordLinkView) (mail.Message, error) {
	if err := checkLink(v.BaseURL, staffPasswordPath, staffPasswordParam, link); err != nil {
		return mail.Message{}, err
	}
	life, err := lifetime(v.ValidFor)
	if err != nil {
		return mail.Message{}, err
	}
	return render(ctx, staffPasswordLinkLetter(v.EmployeeName, v.BusinessName, v.BusinessVerified, life), link)
}

// StaffPasswordSetView is what the "your app password was set" notice says besides its link (M16-51):
// the same names rule as the link's.
type StaffPasswordSetView struct {
	// BaseURL is cfg.BaseURL; the link must be exactly BaseURL + "/staff/password" -- the bare page, which
	// says how to set a new password and changes nothing.
	BaseURL          string
	EmployeeName     string
	BusinessName     string
	BusinessVerified bool
}

// RenderStaffPasswordSet renders the notice. The returned Message has Subject, Text and HTML; the caller
// sets To and Ref.
func RenderStaffPasswordSet(ctx context.Context, link string, v StaffPasswordSetView) (mail.Message, error) {
	base := strings.TrimRight(v.BaseURL, "/")
	if !validBase(base) {
		return mail.Message{}, ErrBaseURL
	}
	if link != base+staffPasswordPath {
		return mail.Message{}, ErrLink
	}
	return render(ctx, staffPasswordSetLetter(v.EmployeeName, v.BusinessName, v.BusinessVerified), link)
}

// AdminInvitationView is what the manager invitation says besides its link (M14-15, ADR 0031 §5.14).
//
// IT NAMES THE BUSINESS ONLY WHEN VIES VERIFIED IT, and then only through nameShown -- the employee
// invitation's rule (ADR 0022 counted limit 22): the name is text an open signup chose and this e-mail
// is DKIM-signed for Taptime's domain. It names NO person: not the inviting owner (a name a stranger
// typed in an unverified business would be the same risk) and not the invitee. And it is the SAME
// e-mail whether or not the address already has a Taptime sign-in (R18): the page the link opens
// offers both ways in.
type AdminInvitationView struct {
	// BaseURL is cfg.BaseURL; the link must be BaseURL + "/admin/invite?t=" + the token.
	BaseURL string
	// TenantName appears only when TenantVerified and nameShown accepts it; neutral words otherwise.
	TenantName     string
	TenantVerified bool
	// ValidFor is the invitation's lifetime: its expires_at − created_at.
	ValidFor time.Duration
}

// RenderAdminInvitation renders the manager invitation for its link. The returned Message has Subject,
// Text and HTML; the caller sets To and Ref.
func RenderAdminInvitation(ctx context.Context, link string, v AdminInvitationView) (mail.Message, error) {
	if err := checkLink(v.BaseURL, adminInvitePath, adminInviteParam, link); err != nil {
		return mail.Message{}, err
	}
	life, err := lifetime(v.ValidFor)
	if err != nil {
		return mail.Message{}, err
	}
	return render(ctx, adminInvitationLetter(v.TenantName, v.TenantVerified, life), link)
}

// RenderInvitation renders the invitation for the activation link. The returned
// Message has Subject, Text and HTML; the caller sets To and Ref.
func RenderInvitation(ctx context.Context, link string, v InvitationView) (mail.Message, error) {
	if err := checkLink(v.BaseURL, activatePath, activateParam, link); err != nil {
		return mail.Message{}, err
	}
	life, err := lifetime(v.ValidFor)
	if err != nil {
		return mail.Message{}, err
	}
	return render(ctx, invitationLetter(v.EmployeeName, v.TenantName, v.TenantVerified, life), link)
}

// RenderPasswordReset renders the reset e-mail for the reset link. The returned
// Message has Subject, Text and HTML; the caller sets To and Ref.
func RenderPasswordReset(ctx context.Context, link string, v ResetView) (mail.Message, error) {
	if err := checkLink(v.BaseURL, resetPath, resetParam, link); err != nil {
		return mail.Message{}, err
	}
	life, err := lifetime(v.ValidFor)
	if err != nil {
		return mail.Message{}, err
	}
	return render(ctx, resetLetter(life, v.EveryBusiness), link)
}

func render(ctx context.Context, l letter, link string) (mail.Message, error) {
	var html strings.Builder
	if err := messageHTML(l, link).Render(ctx, &html); err != nil {
		// templ's error comes from the writer (a strings.Builder does not fail)
		// and carries no text of the message.
		return mail.Message{}, fmt.Errorf("email: render: %w", err)
	}
	return mail.Message{Subject: l.subject, Text: messageText(l, link), HTML: html.String()}, nil
}

// checkLink holds the link to exactly one shape: base + path + "?" + param + "="
// + 1..maxLinkValue of [A-Za-z0-9_-]. That shape is why each part can carry ONE
// absolute URL at the expected address: the value cannot hold a second scheme, a
// "//", a quote, a space, a "&" or a "#".
func checkLink(baseURL, path, param, link string) error {
	base := strings.TrimRight(baseURL, "/")
	if !validBase(base) {
		return ErrBaseURL
	}
	prefix := base + path + "?" + param + "="
	if !strings.HasPrefix(link, prefix) {
		return ErrLink
	}
	v := link[len(prefix):]
	if v == "" || len(v) > maxLinkValue {
		return ErrLink
	}
	for i := 0; i < len(v); i++ {
		if !tokenByte(v[i]) {
			return ErrLink
		}
	}
	return nil
}

// validBase accepts an absolute https URL — or http on a loopback host — with a
// host name, an optional port and an optional plain path, and nothing else.
//
//   - The byte set [A-Za-z0-9.:/_~-] leaves no room for user info ('@'), a query
//     ('?'), a fragment ('#'), an escape ('%'), a quote, a space or an IPv6
//     literal's brackets.
//   - The host passes a SYNTAX rule (validHostName: labels of [A-Za-z0-9-], 1..63
//     bytes, no edge hyphen, 1..253 bytes in all) and the port, when written, is
//     1..65535 — so ":443" or "-" alone is not a host. An IPv4-SHAPED host is not
//     checked as an address: "999.999.999.999" and "1.2.3" pass the syntax rule
//     (measured, known limit; https only — on http such a host is not loopback).
//   - PLAIN HTTP ONLY ON LOOPBACK (decision, security review of EM-4): on any other
//     host an http link would carry the code or the token in clear text across
//     the network; the development base (http://localhost:8080) stays usable.
//     Loopback is "localhost", a name under ".localhost" and an IPv4 address in
//     127.0.0.0/8 (netip's IsLoopback).
//   - No "//" inside the path: a second "//" would be a second absolute-URL start
//     in the e-mail.
//   - The base must equal its own parse, which refuses the forms url.Parse
//     normalises (an upper-case scheme).
func validBase(base string) bool {
	for i := 0; i < len(base); i++ {
		if !baseByte(base[i]) {
			return false
		}
	}
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") ||
		!validHostName(u.Hostname()) || strings.Contains(u.Path, "//") {
		return false
	}
	if strings.Contains(u.Host, ":") {
		if p, err := strconv.Atoi(u.Port()); err != nil || p < 1 || p > 65535 {
			return false
		}
	}
	if u.Scheme == "http" && !loopbackHost(u.Hostname()) {
		return false
	}
	return base == u.Scheme+"://"+u.Host+u.Path
}

// validHostName is a syntax rule: 1..253 bytes of dot-separated labels, each
// 1..63 of [A-Za-z0-9-] that neither starts nor ends with '-'. It does not tell a
// DNS name from an address: an IPv4 literal passes as numeric labels, and so does
// an IPv4-shaped string that is not an address ("999.999.999.999", "1.2.3").
func validHostName(h string) bool {
	if h == "" || len(h) > 253 {
		return false
	}
	for _, label := range strings.Split(h, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for i := 0; i < len(label); i++ {
			b := label[i]
			if !(b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '-') {
				return false
			}
		}
	}
	return true
}

// loopbackHost reports whether h names this machine: "localhost", a name under
// ".localhost" (RFC 6761 §6.3), or an IPv4 loopback address.
func loopbackHost(h string) bool {
	h = strings.ToLower(h)
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	a, err := netip.ParseAddr(h)
	return err == nil && a.Is4() && a.IsLoopback()
}

func baseByte(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' ||
		b == '.' || b == ':' || b == '/' || b == '_' || b == '~' || b == '-'
}

// tokenByte is unpadded base64url's alphabet, [A-Za-z0-9_-].
func tokenByte(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' ||
		b == '_' || b == '-'
}

// lifetime says how long the link lasts, as a LENGTH (the panel's expiryPhrase
// makes the same choice: no instant, so no time zone). It FLOORS to the largest
// whole unit, so it never promises more time than it was given: 7 days less a
// second reads "6 days". Under a minute is refused — no link the product mints is
// that short, and "0 minutes" would read as a link that is already dead.
// Lifetime is lifetime for the pages that state a link's life beside its letter (M14-17b's audit: the
// registration's "Check your inbox" and dead-link pages said "24 hours" while its letter, from the same
// lifetime, said "23 hours"): one rounding, so a page and its letter print the same length.
func Lifetime(d time.Duration) (string, error) { return lifetime(d) }

func lifetime(d time.Duration) (string, error) {
	const day = 24 * time.Hour
	switch {
	case d >= 2*day:
		return strconv.FormatInt(int64(d/day), 10) + " days", nil
	case d >= day:
		return "1 day", nil
	case d >= 2*time.Hour:
		return strconv.FormatInt(int64(d/time.Hour), 10) + " hours", nil
	case d >= time.Hour:
		return "1 hour", nil
	case d >= 2*time.Minute:
		return strconv.FormatInt(int64(d/time.Minute), 10) + " minutes", nil
	case d >= time.Minute:
		return "1 minute", nil
	}
	return "", ErrLifetime
}

// StaffPhoneSetUpView is what the person's "a new phone was set up" notice says besides its link (M16-52,
// ADR 0051 §2.4.7): the names rule of the password letters (StaffPasswordLinkView) -- the person's own
// address, but text an open signup chose. ⚠️ DRAFT WORDING, pending the user's approval.
type StaffPhoneSetUpView struct {
	// BaseURL is cfg.BaseURL; the link must be exactly BaseURL + "/staff/password" -- the bare page, which
	// says how to set a new password and changes nothing.
	BaseURL          string
	EmployeeName     string
	BusinessName     string
	BusinessVerified bool
}

// RenderStaffPhoneSetUp renders the person's notice. The returned Message has Subject, Text and HTML; the
// caller sets To and Ref.
func RenderStaffPhoneSetUp(ctx context.Context, link string, v StaffPhoneSetUpView) (mail.Message, error) {
	base := strings.TrimRight(v.BaseURL, "/")
	if !validBase(base) {
		return mail.Message{}, ErrBaseURL
	}
	if link != base+staffPasswordPath {
		return mail.Message{}, ErrLink
	}
	return render(ctx, staffPhoneSetUpLetter(v.EmployeeName, v.BusinessName, v.BusinessVerified), link)
}

// PasswordSetupDigestView is what the owners' hourly summary says besides its link (M16-52, ADR 0051
// §2.4.7: "owner'a saatlik özet"): the people whose phones were set up by app sign-in in the hour the
// summary covers, named as the business stores them -- through nameShown and nothing else, the deletion
// notice's rule (only the OWNERS read it, who see the same names on the People page). ⚠️ DRAFT WORDING,
// pending the user's approval.
type PasswordSetupDigestView struct {
	// BaseURL is cfg.BaseURL; the link must be exactly BaseURL + "/admin/login".
	BaseURL string
	// Names are the people, in the order their phones were set up; a withheld name reads "An employee".
	// It may stop short of Total (the collector lists the first 50).
	Names []string
	// Total is how many phones the hour saw; below len(Names) -- the zero value included -- it reads as
	// len(Names).
	Total int
}

// RenderPasswordSetupDigest renders the owners' summary for the sign-in page's address.
func RenderPasswordSetupDigest(ctx context.Context, link string, v PasswordSetupDigestView) (mail.Message, error) {
	if err := checkSignInLink(v.BaseURL, link); err != nil {
		return mail.Message{}, err
	}
	return render(ctx, passwordSetupDigestLetter(v.Names, v.Total), link)
}
