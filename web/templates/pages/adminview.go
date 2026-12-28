package pages

import (
	"context"
	"io"
	"strconv"
	"strings"
	"unicode"

	"github.com/a-h/templ"

	"github.com/atknatk/tappa/web/templates/components"
)

// itoa is strconv.Itoa under a shorter name, used by the badge helpers below. It
// is here rather than inline so the two helpers read as sentences.
func itoa(n int) string { return strconv.Itoa(n) }

// The PANEL screens' view models (M6-01 phase B).
//
// SAME RULE AS THE REST OF THIS PACKAGE, and here it does more work than usual:
// a template cannot accidentally render a password, a digest or a session token,
// because no view below has a field one could travel in. The login form takes an
// email and a password from the visitor and gives NEITHER back — not even the
// email, which is why a failed sign-in clears the box.
//
// ⚠️ THE EMAIL IS DELIBERATELY NOT ECHOED, and it is worth saying why, since
// re-filling the field is the friendlier thing to do. Two reasons, in order of
// weight: a reflected value is a value that has to be escaped correctly forever,
// on the one form in the product that an unauthenticated stranger can post to; and
// an operator who mistyped their address should retype it rather than be shown a
// form that looks right and is not. The cost is one extra field to type after a
// failed attempt, on a screen people see once a day.

// AdminLoginView is the panel sign-in form.
//
// TWO FIELDS, AND THE ABSENCE OF A THIRD IS THE SPEC. There is no Error string,
// no Reason and no ErrorKind: migration 00011's PHASE B OBLIGATION 1 requires an
// unknown email, a wrong password and a disabled account to be indistinguishable,
// and a view model with a message field is how they stop being. Failed is a BOOL —
// it can say THAT something failed and has no way to say WHAT.
type AdminLoginView struct {
	// CSRFToken is the synchronizer token echoed by the form. It is rendered ON
	// PURPOSE and is not a section 4.7 secret: it exists precisely so that a page
	// an attacker cannot read is the only page that can produce a valid submission.
	CSRFToken string
	// Failed re-renders the form after a refused sign-in, with one fixed sentence
	// that names no cause.
	Failed bool

	// ResetHref points at the recovery form (M7-04 phase B). It is passed in rather
	// than written into the template so the route and the link are the same string
	// at compile time — the reason internal/handler's adminLoginPath became a
	// constant, applied in the other direction.
	//
	// ⚠️ ITS ABSENCE HIDES THE LINK, and that is a THIRD state rather than a bug:
	// a deployment that does not mount the recovery routes must not put a dead
	// button on the one screen an operator reaches when they are already stuck.
	ResetHref string

	// Recovered says the visitor has just set a new password and needs to sign in
	// again (internal/handler's adminResetDoneQuery).
	//
	// 🔴 IT IS NOT A CLAIM ABOUT THE VISITOR AND CANNOT BE ONE. Anybody can put that
	// query on this URL; all it does is put one sentence on the page. The reason it
	// exists is that the alternative — landing on a bare form after a completed
	// recovery — leaves somebody unsure whether it worked, on the screen where
	// guessing wrong spends an attempt budget.
	Recovered bool

	// SignupHref is where the "not using Taptime yet?" line points, or "" while
	// self-service sign-up is not mounted.
	//
	// IT IS A STRING FOR EXACTLY THE REASON LandingView.SignupHref IS ONE, and the
	// two are the same decision made twice: a bool would say "the wizard exists" and
	// still leave this template holding a hard-coded path, which is the shape that
	// ships a link pointing at a route somebody renamed. Empty hides the line rather
	// than rendering a dead one — the third state ResetHref already documents.
	SignupHref string

	// FreeMonths is the founding offer's free period, printed in the sign-up link as
	// SignupOffer words it -- the signup month and the ones after it (K6, 2026-10-22).
	//
	// 🔴 IT IS PASSED IN RATHER THAN WRITTEN AS "3" IN THE MARKUP. The product
	// ENFORCES this number — migration 00016's tappa_first_chargeable_month adds
	// `interval '3 months'` for plan='founding' — and internal/handler feeds both this
	// screen and the landing page from the SAME constant (foundingFreeMonths), so a
	// change to the offer cannot leave one surface advertising the old one.
	// LandingView.FreeMonths carries the identical argument.
	FreeMonths int
}

// AdminLoginPath is where the panel's sign-in page is mounted, for a screen that has
// no view field to carry the path — the sign-up wizard's header (M12-06). It is the
// twin of internal/handler's adminLoginPath, which stays a literal so the cookie-net
// route scan can read it; TestSignupSurface_EverySignInLinkGoesToTheSignInPage fails
// if the two ever differ.
const AdminLoginPath = "/admin/login"

// AdminLoginHeadline is the sign-in screen's brand-half heading (design "The Pass",
// M12-43): the product's own descriptor, the same words as the panel's "punchless"
// lockup, and a claim about nothing that could stop being true.
const AdminLoginHeadline = "Punchless time & attendance."

// AdminLoginProof is the paragraph under that heading, one claim per entry.
//
// 🔴 EVERY LINE NAMES A CAPABILITY THIS PRODUCT ACTUALLY MOUNTS, and the rule is
// landingview.go's rather than this file's usual one: a sign-in screen is mostly
// chrome, but the half a stranger reads before they type is made of CLAIMS, and a
// claim the product does not keep is a lie that ships. The answer to "which code
// provides this?" is written beside each line.
//
// ⚠️ SHAPES THAT WERE DELIBERATELY NOT WRITTEN, from the drawings this screen has
// been built from (2026-09-14 and the 2026-10-20 redesign):
//
//   - A DELIVERY PROMISE. "Plaques are on us" describes a supply chain that does
//     not exist yet: no plaque has been encoded (M8-05 phase B3 is blocked on
//     hardware).
//   - A DURATION NOBODY MEASURED. "Minutes away" is the numeric claim
//     TestLanding_MakesNoUnmeasuredNumericClaim exists to refuse on the public
//     surface, and this screen is no more entitled to it.
//   - A PROCESS CLAIM. "Runs beside your current system while you compare" is a
//     statement about how a rollout goes, not about anything this repository
//     builds.
//   - A PRACTICE TAP (M12-04). ADR 0026 replaced it with the activation tap, which
//     writes no transactions row at all, and no new record is ever practice=true.
//
// ⚠️ "EVERY TAP WE RECORD", NOT THE DRAWING'S "EVERY TAP". Two taps write nothing:
// one from a browser with no session (§5 row 3, the activation page) and the
// activation tap itself (ADR 0026). Every other tap — rejected ones included — is a
// transactions row, and the panel shows each as a docket.
var AdminLoginProof = []string{
	// The plaque is passive and mounted at the entrance; staff tap their own phone
	// and the URL opens in the browser it already has (CLAUDE.md preamble).
	"A plaque on the wall, the phone in their pocket.",
	// internal/domain/tap + internal/policy decide every recorded tap (judged); the
	// verdict is the docket's stamp (stamped); transactions takes no UPDATE or
	// DELETE (CLAUDE.md §4.3 — kept).
	"Every tap we record lands here as a docket — judged, stamped, kept.",
}

// AdminBusiness is one row of the "which business?" picker.
//
// IT CARRIES A TENANT ID AND THAT IS SAFE HERE, which is worth stating because
// ADR 0002 madde 7 spends a page on why a tenant must never be an INPUT. It is not
// one: the id posted back is checked for membership of the server-signed,
// password-verified set before it authorises anything (internal/handler's
// selectVerified). What is rendered is an opaque database id the operator has
// already authenticated against — not a claim the server will believe.
type AdminBusiness struct {
	TenantID   string
	TenantName string
	// Role is 'owner' or 'manager' — this operator's role IN THIS BUSINESS. Shown
	// because the same person can be an owner of one and a manager of another, and
	// that is exactly the situation the picker exists for.
	Role string
}

// AdminChooseView is the picker: which of the businesses this password verified
// against should this session belong to.
//
// 🔴 EVERY ROW HERE HAS ALREADY VERIFIED — and it is worth being exact about HOW,
// because an earlier version of this comment was not.
//
// It said the handler builds Businesses from adminauth.Authentication.Verified().
// That is true of the FIRST step only. On the picker's own request the identities
// come back from adminChoices.parse — the signed cookie — and internal/adminauth's
// Verified type carries an explicit warning against restating this as "nothing else
// can build one", because an audit refuted exactly that wording. Round 2 corrected
// the sentence in manager.go and did not sweep the file that RENDERS the picker.
//
// THE GUARANTEE, in the two legs it actually stands on (PHASE B OBLIGATION 5):
//  1. only a PASSWORD COMPARISON can create an identity, and Verified() ANDs
//     "matched" with "active" in one place;
//  2. the picker's set is reconstructed from a payload THIS DEPLOYMENT signed
//     (HMAC-SHA256), and POST /admin/login/choose re-proves membership of it
//     (internal/handler's selectVerified) before anything is issued.
//
// A view model can enforce neither; this comment only points at where they live.
type AdminChooseView struct {
	CSRFToken  string
	Businesses []AdminBusiness
	// PanelSwitch is true while the panel's switch exists (TAPPA_ADMIN_IDENTITY on, ADR 0031
	// §8's /admin/switch row): the paragraph then says how to move between businesses without
	// signing out instead of "sign out and switch".
	PanelSwitch bool
}

// adminRoleOwner is the role a PanelSection's OwnerOnly flag is compared against.
//
// ⚠️ IT IS A SECOND SPELLING OF A WORD internal/handler ALSO SPELLS, AND THAT IS
// STATED RATHER THAN SMUGGLED. The authority is the SCHEMA — migration 00006's
// CHECK (role IN ('owner','manager')) — and this package cannot import internal/handler
// (the dependency runs the other way), so the choice was a constant here or a bool
// computed by every handler and passed in. The constant is narrower: a section's
// visibility rule lives beside the section table it applies to, and this value is
// compared against PanelChrome.Role, which internal/adminauth filled from the
// admin_users row during session resolution — never from a form.
const adminRoleOwner = "owner"

// PanelTab identifies one section of the dashboard.
//
// IT IS A NAMED TYPE RATHER THAN A string so a handler cannot pass a section that
// does not exist by mistyping it — the compiler will take an untyped constant, but
// every call site in the product reads from PanelSections below and therefore
// cannot invent one at all.
type PanelTab string

const (
	TabTransactions PanelTab = "transactions"
	TabReview       PanelTab = "review"
	TabEmployees    PanelTab = "employees"
	TabLocations    PanelTab = "locations"
	TabReports      PanelTab = "reports"
	TabAnomalies    PanelTab = "anomalies"
	TabPolicies     PanelTab = "policies"
	TabBilling      PanelTab = "billing"
	// TabAccount is the business's own facts (M7-05): its name, its VAT number and
	// what the register said about it, its kind, its timezone, and the sentence its
	// staff read after a good tap. It is NOT the money — that is TabBilling.
	TabAccount PanelTab = "account"
	// TabAPIKeys is the integration API's keys (M11 API-3, ADR 0028 §3): the owner issues a key
	// for the business's HR/ERP system, sees it once, lists and revokes them.
	TabAPIKeys PanelTab = "api-keys"
	// TabGroup is the holding this business is a live member of (GRP-1, ADR 0027's GRP-1 note): the
	// group, its members and the partner staff's recent records, read only. Drawn only for a member.
	TabGroup PanelTab = "group"
	// TabShifts is one unit's weekly plan (M17-16, ADR 0052): the grid, its week and its log. Drawn only while the
	// panel has the plan's reader (ShiftsOnly).
	TabShifts PanelTab = "shifts"
	// TabWorkHours is one unit's ISO week of worked hours (M17-34, ADR 0052/0053): the grid the server computes, read
	// only, and head office's week lock. It is NOT a row of PanelSections: it exists only for a business the parity
	// release switch is on for (FD-1), so it lives in SwitchSections (below) and its route answers 404 while the
	// switch is off.
	TabWorkHours PanelTab = "work-hours"
	// TabOvertime is a payroll month's weekly overtime balances and net per person (M17-40, ADR 0052): the overtime
	// reader's figures, drawn and never computed. A switch section like Work Hours (SwitchSections, OvertimeOnly).
	TabOvertime PanelTab = "overtime"
	// TabHR is head office's HR settings (M17-24, ADR 0052 Ç7): the public holidays, the six leave types' numbers and
	// the HR parameters. Drawn only for head office while the panel has the HR settings service (HROnly).
	TabHR PanelTab = "hr"
	// (M7-06's legal-texts section -- Tappa's own documents, drawn for an env
	// allow-list of customer admins -- was removed in M10 OP-10 phase B: publishing
	// moved to the platform operator's own surface, /operator/legal, ADR 0020 §7. The
	// nine sections left here are about the signed-in customer's business.)
)

// PanelSection is one row of the panel's navigation AND one route.
//
// 🔴 THE ROUTE AND THE TAB ARE THE SAME FACT, which is why Href lives here rather
// than in the router. internal/handler mounts by RANGING over PanelSections, so a
// section added to this slice is a section that is navigable, and a section
// removed from it is a route that stops existing. The failure this shape makes
// unavailable is a tab whose link 404s — the shape M6-03..M6-09 would otherwise
// each have a chance to produce.
type PanelSection struct {
	Tab   PanelTab
	Label string
	Href  string
	// Task is the roadmap task that fills this section. It is rendered, on
	// purpose: until the section has content, the honest thing for it to say is
	// which piece of work is missing rather than a blank panel that looks broken.
	Task string
	// Blurb is what will be here, in the brand's voice. It is NOT a promise the
	// system already keeps — the empty state says "not built yet" beside it.
	Blurb string
	// OwnerOnly hides this section's TAB from a manager (M6-12).
	//
	// 🔴 IT CHANGES WHAT IS DRAWN AND NOT WHAT IS ROUTED, WHICH IS THE WHOLE OF THE
	// DESIGN. internal/handler mounts by RANGING over the full PanelSections, so every
	// row still gets a route and "a tab whose link 404s" stays structurally
	// unavailable — the property this table exists for. What this flag removes is the
	// LINK, and the server refuses the route on its own (billingactions.go's
	// mayManageBilling). Both halves are required and neither substitutes for the
	// other, which is the argument locationactions.go's mayRemove already makes for
	// the panel's other role gate.
	//
	// ⚠️ THE ALTERNATIVE WAS WEIGHED: leave the tab and let the section explain
	// itself. It was rejected because a tab a manager can see and cannot open is
	// "clickable but forbidden" — it teaches somebody a control exists, costs them a
	// page load to find out it does not apply to them, and does it on every visit. The
	// refusal page still exists for anybody who arrives by a shared link or a stale
	// bookmark, and §4.6 makes it say why rather than 404.
	OwnerOnly bool

	// Short is the label on the tablet's 88px icon rail, where Label does not fit
	// (design "The Pass", 2026-10-20). Label stays the section's name everywhere else.
	Short string
	// Icon names the 24x24 line drawing the rail, the phone's bar and the More sheet
	// draw beside the label (components.NavIcon). Decoration: aria-hidden, never the
	// only thing that says which section a link opens.
	Icon string
	// Footer puts the section in the navigation's second group, under the rule and
	// unnumbered: the rows read when something about the business changes rather
	// than during a shift (the argument the Billing, Account and API keys rows below
	// already make for their position).
	Footer bool
	// BarSlot is the section's place on the phone's bottom bar, 1 to 4; 0 sends it
	// to the More sheet. The bar's order is the design's (Pass, Spike, Roll, People)
	// rather than the table's, because a thumb reaches the four most-used sections.
	BarSlot int

	// GroupOnly hides this section's TAB from a business that is not a live member of a holding
	// (GRP-1) -- the OwnerOnly shape: it changes what is drawn, not what is routed. The route stays
	// (every row of this table is mounted), and for a business in no group it answers with the
	// panel's empty state ("not in a group"), which is also what a stale bookmark reaches after a
	// business has left. The chrome reads the membership once per panel request (PanelChrome.InGroup) --
	// on the Group section itself not at all: the section's own read answers it (chromeInGroup).
	GroupOnly bool

	// HeadOfficeOnly hides this section's TAB from a branch manager (M17-04, ADR 0052 Ç1): its route is class 1 --
	// the owner's and head office's -- and a branch manager is answered 403 before the handler runs, so a tab would
	// be "clickable but forbidden" (the OwnerOnly shape: what is drawn, not what is routed).
	HeadOfficeOnly bool

	// ShiftsOnly hides this section's TAB while the panel has no shift plan reader (M17-16) -- GroupOnly's shape:
	// what is drawn, not what is routed. The route stays and answers "not available" without the reader. A chrome
	// with the bit unset (PanelChrome.Shifts false) is byte for byte the chrome before M17-16, so every golden that
	// holds a panel page rendered without the plan stays as it was -- the shell golden (panelbrand_golden_test.go)
	// has no Shifts entry; the tab's own bytes are held by TestPanelChrome_TheShiftsTabIsTheOnlyDifference.
	ShiftsOnly bool

	// HROnly hides this section's TAB while the panel has no HR settings service (M17-24) -- ShiftsOnly's shape: what is
	// drawn, not what is routed. A chrome with the bit unset (PanelChrome.HR false) is byte for byte the chrome before
	// M17-24, so every golden stays as it was; the tab's own bytes are held by
	// TestPanelChrome_TheHRTabIsTheOnlyDifference.
	HROnly bool

	// WorkHoursOnly hides this section's TAB unless the panel has the Work Hours reader AND the parity release switch
	// is on for the business (M17-34, FD-1) -- ShiftsOnly's shape. A chrome with the bit unset (PanelChrome.WorkHours
	// false) is byte for byte the chrome before M17-34.
	WorkHoursOnly bool

	// OvertimeOnly hides this section's TAB unless the panel has the Overtime page's readers AND the parity release
	// switch is on for the business (M17-40) -- WorkHoursOnly's shape, with its own bit so that no tab is drawn for a
	// panel whose overtime reader is not wired. A chrome with the bit unset (PanelChrome.Overtime false) is byte for
	// byte the chrome before M17-40.
	OvertimeOnly bool
}

// PanelSections is the panel's sections, in the order CLAUDE.md §9 and
// docs/handoff.md name them.
//
// TRANSACTIONS IS /admin RATHER THAN /admin/transactions, and that is a decision
// rather than an accident: /admin is where sign-in lands (completeLogin), so
// giving the default section its own second URL would mean either a redirect on
// every sign-in or two URLs rendering the same page. The tab's link points at
// /admin and there is exactly one URL per section.
//
// 🔴 M6-04 ADDED A SIXTH, AND IT IS A SECTION RATHER THAN A CONTROL ON THE FIRST
// ONE. The transactions list is a READ of a day; the review queue is a WORKLIST
// that spans every day and shrinks as it is worked. Putting approve buttons on the
// day view would have meant one screen that is read-only for most of its rows and
// writable for some of them, with the §4.3 boundary invisible in the markup. Two
// URLs keep it visible: /admin has no form that posts, /admin/review has nothing
// else.
var PanelSections = []PanelSection{
	{
		Tab: TabTransactions, Label: "The Pass", Href: "/admin", Task: "M6-03",
		Short: "Pass", Icon: components.IconPass, BarSlot: 1,
		Blurb: "Every tap of the day as a docket card — who, where, in or out, the trust score, and the stamp that says how it was judged.",
	},
	{
		Tab: TabReview, Label: "The Spike", Href: "/admin/review", Task: "M6-04",
		Short: "Spike", Icon: components.IconSpike, BarSlot: 2,
		Blurb: "The taps the engine could not judge on evidence alone, waiting for somebody who was there to say yes or no.",
	},
	{
		Tab: TabEmployees, Label: "People", Href: "/admin/employees", Task: "M6-05",
		Short: "People", Icon: components.IconPeople, BarSlot: 4,
		Blurb: "The people who tap: who is active, who has been invited, and who has stopped working here.",
	},
	{
		Tab: TabLocations, Label: "Venues & plaques", Href: "/admin/locations", Task: "M6-06",
		Short: "Venues", Icon: components.IconVenues,
		Blurb: "Your venues and the plaque on each wall — which tag is mounted where, and which one needs replacing.",
	},
	{
		Tab: TabReports, Label: "The Roll", Href: "/admin/reports", Task: "M6-07",
		Short: "Roll", Icon: components.IconRoll, BarSlot: 3,
		Blurb: "Hours worked per person per week, and the CSV your accountant asks for.",
	},
	{
		// 🔴 IT SITS AFTER REPORTS AND BEFORE POLICIES, WHICH IS WHERE ITS READER IS.
		// This section is a second reading of the same week the reports section totals
		// — a manager who has just noticed a short total is one click from "why" — and
		// it is emphatically NOT a rule screen: it changes nothing and decides nothing.
		Tab: TabAnomalies, Label: "Odd shapes", Href: "/admin/anomalies", Task: "M6-11",
		Short: "Odd", Icon: components.IconOdd,
		Blurb: "The week's odd shapes — GPS-only taps, plaque counter gaps, people who always tap together, and check-ins nobody closed.",
	},
	{
		Tab: TabPolicies, Label: "Rules", Href: "/admin/policies", Task: "M6-09",
		Short: "Rules", Icon: components.IconRules,
		Blurb:          "The rules this business is allowed to change — shown beside the ones no business can.",
		HeadOfficeOnly: true,
	},
	{
		// 🔴 THE LAST ROW OF THE OPERATIONAL RUN (M17-16), AND THAT IS AN ARGUMENT: the plan is read during a shift,
		// so it belongs to the run above -- and at the run's end it renumbers no row before it, so a chrome that draws
		// it differs from one that does not by this row alone. It sits after Rules, which a branch manager is not
		// drawn; the planning row is theirs too (ActShiftRead within the scope). In the More sheet on a phone.
		Tab: TabShifts, Label: "Shifts", Href: "/admin/shifts", Task: "M17-16",
		Short: "Shifts", Icon: components.IconShifts,
		Blurb:      "A unit's week of planned shifts: who works which day, from when to when, and the hours it adds up to.",
		ShiftsOnly: true,
	},
	{
		// 🔴 IT COMES AFTER THE OPERATIONAL RUN, AND THE ORDER IS AN ARGUMENT RATHER THAN
		// AN APPEND. Every one of the seven rows above is about the BUSINESS's own
		// operations — its taps, its queue, its people, its places, its hours, its odd
		// shapes, its rules. This one is the first row about the arrangement BETWEEN the
		// business and Tappa, and it is read once a month rather than once a shift.
		// Dropping it between two operational sections would break a run a manager
		// navigates by habit; putting it after that run keeps it intact and puts the
		// once-a-month screen where a once-a-month screen belongs.
		//
		// ⚠️ THIS COMMENT SAID "IT IS LAST" UNTIL M7-05, AND IT HAD ALREADY BEEN FALSE
		// SINCE M7-06 ADDED THE LEGAL ROW BELOW IT. Two rows now follow it and each
		// argues its own position; a claim about being last is a claim about the rows
		// after this one, which is not a fact this entry can own.
		//
		// ⚠️ IT IS NOT PLACED HERE BECAUSE IT IS "THE OWNER'S TAB". Its READ is every
		// admin's — a manager may look at what the month costs — and only the one
		// irreversible control on it is owner-only (billingactions.go's mayCloseBilling).
		// Ordering by who may WRITE would have put Policies here too, and Policies is
		// sixth.
		Tab: TabBilling, Label: "Billing", Href: "/admin/billing", Task: "M6-12",
		Short: "Billing", Icon: components.IconBilling, Footer: true,
		Blurb:     "What each month costs: how many people were on the books, at what price, and the figure you can freeze once the month has ended.",
		OwnerOnly: true,
	},
	{
		// 🔴 IT IS AFTER BILLING AND ITS TAB IS DRAWN FOR EVERYBODY, WHICH IS THE
		// DIFFERENCE BETWEEN THE TWO ROWS. Billing is the money and M6-12 phase B closed
		// even READING it to owners; this row is the business's own identity — its name,
		// its VAT number and what the register said about it, its kind, its zone — none
		// of which is a commercial term. A manager who needs to know which zone their
		// panel measures a day in should be able to look, and the SAVE is refused on its
		// own (accountactions.go's mayEditAccount) rather than by hiding the tab.
		//
		// ⚠️ IT IS NOT AN OPERATIONAL ROW, WHICH IS WHY IT IS NOT IN THE RUN ABOVE. A
		// manager opens it when something about the business changed, not during a
		// shift; putting it between Reports and Anomalies would break a run navigated by
		// habit for a screen read twice a year.
		Tab: TabAccount, Label: "Account", Href: "/admin/account", Task: "M7-05",
		Short: "Account", Icon: components.IconAccount, Footer: true,
		Blurb: "This business as Taptime has it on file: its name, its VAT number and what the register said about it, its timezone, and the send-off your staff read after a good tap.",
	},
	{
		// 🔴 HEAD OFFICE'S SETTINGS ROW (M17-24): the public holidays, the six leave types' numbers and the HR parameters.
		// It is a footer row beside Account -- read when something about the business changes, not during a shift -- and
		// a footer row is unnumbered, so drawing it renumbers nothing. It is class 1 (head-office): a branch manager is
		// not drawn it (HeadOfficeOnly) and the route answers them 403. Drawn only while the panel has the service.
		Tab: TabHR, Label: "HR settings", Href: "/admin/hr", Task: "M17-24",
		Short: "HR", Icon: components.IconHR, Footer: true,
		Blurb:          "Public holidays, the leave types' numbers and the HR parameters every leave rule reads.",
		HeadOfficeOnly: true,
		HROnly:         true,
	},
	{
		// 🔴 DRAWN ONLY FOR A LIVE HOLDING MEMBER (GRP-1, the user's decision of 2026-10-19), and for
		// both roles: it is a read, and a manager already sees the partner staff's records in Reports.
		// It sits after Account because it is the same kind of row -- a fact about the business, read
		// when something changes, not during a shift. For a business in no group the tab is not drawn
		// and the chrome is byte for byte what it was before GRP-1.
		Tab: TabGroup, Label: "Group", Href: "/admin/group", Task: "GRP-1",
		Short: "Group", Icon: components.IconGroup, Footer: true,
		Blurb:     "The group of businesses yours belongs to: its members, and partner staff at your venues.",
		GroupOnly: true,
	},
	{
		// 🔴 OWNER-ONLY, READ INCLUDED -- Billing's shape (M11 API-3, ADR 0028 §3). A key is a
		// credential that writes this business's staff and venues and reads its punches; who
		// holds which key, and the power to issue one, is the owner's. The tab is not drawn for
		// a manager and the server refuses the route on its own (apikeys.go, 403). It is last:
		// like Account it is read when something about the business changes, not during a shift.
		Tab: TabAPIKeys, Label: "Developers", Href: "/admin/api-keys", Task: "API-3",
		Short: "Developers", Icon: components.IconDevelopers, Footer: true,
		Blurb:     "The keys your HR or payroll system uses to talk to Taptime: issue one, see it once, revoke it.",
		OwnerOnly: true,
	},
}

// SwitchSections are the sections that exist only for a business a release switch is on for: their route answers 404
// while it is off, so they are NOT rows of PanelSections. Every test that ranges over PanelSections asks each row for
// a 200 page with the chrome -- a row that is a 404 for most businesses would break that property rather than keep it.
// The navigation draws each one right after the row it names (After), and internal/handler mounts each one by hand
// (mountSections). SectionHref, SectionLabel and PanelChrome.Section read both tables.
var SwitchSections = []PanelSection{
	{
		// 🔴 RIGHT AFTER SHIFTS (M17-34 choice 2): the grid is read during a shift, like the plan, so it closes the
		// operational run; every row after Shifts is a footer row, so drawing it renumbers nothing.
		Tab: TabWorkHours, Label: "Work Hours", Href: "/admin/work-hours", Task: "M17-34",
		Short: "Hours", Icon: components.IconWorkHours,
		Blurb:         "A unit's week of worked hours as the server counts them: who worked which day, and the week's total.",
		WorkHoursOnly: true,
	},
	{
		// Drawn after Work Hours (M17-40 choice 1): both follow Shifts, in this table's order.
		Tab: TabOvertime, Label: "Overtime", Href: "/admin/overtime", Task: "M17-40",
		Short: "Overtime", Icon: components.IconOvertime,
		Blurb:        "A payroll month per person: each week's balance against the contract hours, and what the month comes to.",
		OvertimeOnly: true,
	},
}

// switchSectionAfter is the PanelSections row each switch section is drawn after.
var switchSectionAfter = map[PanelTab]PanelTab{TabWorkHours: TabShifts, TabOvertime: TabShifts}

// navSections is PanelSections with each switch section after the row it follows: the navigation's order.
func navSections() []PanelSection {
	out := make([]PanelSection, 0, len(PanelSections)+len(SwitchSections))
	for _, s := range PanelSections {
		out = append(out, s)
		for _, w := range SwitchSections {
			if switchSectionAfter[w.Tab] == s.Tab {
				out = append(out, w)
			}
		}
	}
	return out
}

// SectionOf is a tab's section, from PanelSections or SwitchSections.
func SectionOf(tab PanelTab) (PanelSection, bool) {
	for _, s := range PanelSections {
		if s.Tab == tab {
			return s, true
		}
	}
	for _, s := range SwitchSections {
		if s.Tab == tab {
			return s, true
		}
	}
	return PanelSection{}, false
}

// PanelChrome is everything the panel draws AROUND a section: who is signed in,
// and which section they are looking at.
//
// 🔴 IT WAS EXTRACTED IN M6-03 AND THE REASON IS THE FAILURE CLASS THIS REPO KEEPS
// PAYING FOR. Until M6-03 there was one panel page, so the wordmark, the "signed
// in as" block, the sign-out form and the navigation (then a tab bar) lived inside it. M6-03 gives ONE
// of the sections real content, and the obvious move — a second page template
// with the same chrome pasted above it — would have made the navigation, the
// sign-out button and the brand lockup a SECOND REPRESENTATION, i.e. two places
// for them to drift, with the drift invisible (a page missing sign-out looks
// exactly like a page that has it). One shell renders both; only the body differs.
//
// Tab is a PanelTab, so the template can only be pointed at a section that exists.
type PanelChrome struct {
	FullName string
	Role     string
	Tab      PanelTab

	// Pending is the approval queue's size, shown as a badge on the review tab so
	// a manager sees the backlog from whichever section they are in (M6-04).
	//
	// 🔴 THE THREE-WAY SHAPE IS §4.6 AND NOT PEDANTRY. "Nothing is waiting" and "we
	// could not count" are different facts, and a plain int makes them the same
	// number. Known is false when the count query failed, and the badge then says
	// so instead of saying zero — the class M5-11 closed: the product may not state
	// something it has not measured.
	Pending PendingBadge

	// Brand is the business's brand in the chrome (M10 WL-8; ADR 0023 §2, K4): its
	// name, its logo and the 4 px stripe in its accent. The zero value is "not
	// branded" and the chrome is then what it was before WL-8 — the wordmark, no
	// stylesheet after app.css, no <img>, no business name (panelbrandview.go).
	Brand PanelBrand

	// Business is the business this session is in and, while the identity flag is on, the
	// link to switch to another (M14-12; panelbusinessview.go). The zero value draws nothing.
	Business PanelBusiness

	// InGroup draws the Group tab (GRP-1): true only when the database answered that the business is a
	// live member of a holding. The zero value -- no holding, or a read that failed -- draws the
	// chrome exactly as it was before GRP-1.
	InGroup bool

	// BranchManager hides the HeadOfficeOnly tabs (M17-04): true for a manager whose mode is 'locations'. The zero
	// value -- the owner, head office, a page with no signed-in member -- draws every tab as before.
	BranchManager bool

	// Shifts draws the Shifts tab (M17-16): true when the panel has the plan's reader. The zero value draws the chrome
	// exactly as it was before M17-16.
	Shifts bool

	// HR draws the HR settings tab (M17-24): true when the panel has the HR settings service. The zero value draws the
	// chrome exactly as it was before M17-24; a branch manager is not drawn the tab either way (HeadOfficeOnly).
	HR bool

	// WorkHours draws the Work Hours tab (M17-34): true when the panel has the grid's reader and the parity release
	// switch is on for the business (FD-1). The zero value draws the chrome exactly as it was before M17-34.
	WorkHours bool

	// Overtime draws the Overtime tab (M17-40): true when the panel has the Overtime page's readers and the parity
	// release switch is on for the business. The zero value draws the chrome exactly as it was before M17-40.
	Overtime bool

	// THE SECTION'S OWN HEADING (M12-01). Every board of the redesign opens its page the same
	// way -- a mono eyebrow line, a big title, sometimes a trail back to the parent page and a
	// control to the right ("New person", "Freeze September 2026", "Review this change") -- and
	// the shell printed only the section's label. These slots let a section say that without
	// writing a heading of its own; the fourth, the actions, is PanelActions below.
	//
	// 🔴 THE SHELL STILL PRINTS EXACTLY ONE <h1>, and that is why the title is a slot rather than
	// something a section draws in its body: a page that writes its own <h1> under the shell's
	// has two (the trap the card names). Heading() picks the one.
	//
	// ALL ZERO IS THE CHROME AS IT WAS: the h1 holding the section's label straight in the
	// content well, no wrapper, no eyebrow, no trail (TestPanelHead_EmptySlotsAreTheShellAsItWas).
	// The tenant accent reaches none of them -- its slots do not grow (ADR 0023 §2).

	// Kicker is the mono eyebrow line above the title (a date, a clock, "Owner only · …").
	Kicker string
	// Title replaces the section's label in the h1 ("New person" on People's form).
	Title string
	// Crumbs is the trail from a parent page to this one, in reading order. The LAST crumb is
	// this page: it is printed as text marked as the current page and its Href is never used. A
	// crumb before it with no Href is printed as text too -- a link to nowhere looks like a
	// working control (SectionHref's rule).
	Crumbs []Crumb

	// Suspension is the strip a suspended business sees on every section (ADR 0025
	// §3, "Panel kabuğu"). The zero value draws nothing, and the chrome is then
	// byte-for-byte what it was before OP-15.
	Suspension PanelSuspension

	// BusinessDayCheck is the owner's notice on every section while the business day check
	// finds a shift the business day cuts (M15-08 step 3a). The zero value draws nothing; a
	// manager's chrome never carries it.
	BusinessDayCheck PanelBusinessDayCheck

	// Branch is a branch manager's selector of the branch the panel reads (M17-04; M17-10's panel.branch): drawn
	// only for a manager of more than one branch. The zero value draws nothing, so the owner's and head office's
	// chrome is byte-for-byte what it was before M17-04.
	Branch PanelBranch

	// AddBusiness is the banner a linked sign-in sees on every section while another business uses
	// its e-mail address and is on no sign-in (M14-22, linkbusinesses.templ). The zero value draws
	// nothing, and the chrome is then byte-for-byte what it was before M14-22.
	AddBusiness PanelAddBusiness

	// OvertimeAnnouncement is the overtime release's one-time announcement (T21 (a), announcement.templ): every section of the
	// owner's and head office's panel while the business's Work Hours switch is on and until this membership dismisses it. The
	// zero value draws nothing, and the chrome is then byte-for-byte what it was before T21.
	OvertimeAnnouncement PanelAnnouncement
}

// PanelAnnouncement is a one-time announcement's dismiss form: the press's address and the page it returns to. The words are
// the template's own -- the user approved them as written (2026-12-24) -- so no string of the announcement passes through here.
type PanelAnnouncement struct {
	// Action is the dismiss POST's path; "" draws nothing.
	Action string
	// Back is the page the press returns to (the handler checks it again against the route inventory).
	Back string
}

// Shown reports whether the announcement is drawn.
func (a PanelAnnouncement) Shown() bool { return a.Action != "" }

// Crumb is one step of a section's breadcrumb trail.
type Crumb struct {
	Label string
	Href  string
}

// Heading is the text of the one <h1>: the Title when a section set one, else the section's
// label. ok is false when there is neither -- an undeclared tab with no title, which renders
// no heading at all, exactly as before the slots (Section()'s rule).
func (c PanelChrome) Heading() (string, bool) {
	if c.Title != "" {
		return c.Title, true
	}
	if s, ok := c.Section(); ok {
		return s.Label, true
	}
	return "", false
}

// hasHead says whether any slot that needs the heading's wrapper is set. The Title alone does
// not: it only changes the h1's words, so a section that sets nothing else gets the bare h1.
func (c PanelChrome) hasHead(actions templ.Component) bool {
	return c.Kicker != "" || len(c.Crumbs) > 0 || actions != nil
}

// panelActionsKey carries a section's heading actions from PanelActions to the shell.
type panelActionsKey struct{}

// PanelActions draws actions -- a section's own markup: a button, a link, a week stepper -- at
// the right of the title of the panel shell rendered inside it, wrapping under the title when
// the row is narrow (M12-01). A section writes
//
//	@PanelActions(peopleActions(v)) {
//		@PanelShell(v.PanelChrome) { …the body… }
//	}
//
// and a nil actions renders the shell exactly as without the wrapper.
//
// 🔴 WHY THE ACTIONS ARE NOT A FIELD OF PanelChrome, which is where the card put them and where
// the other three slots are. PanelChrome is embedded in every section's view, and the §4.7 walls
// walk those views by TYPE (TestAnomaliesView_CarriesNothingACoordinateCouldHideIn,
// TestPlaqueViewModels_CannotCarryAKey): every leaf must be a string, a count or a flag,
// because any other shape -- an interface above all -- is where a key or a coordinate arrives
// under a harmless name. A templ.Component field broke both (measured), and loosening those
// walls is not this card's to do. Markup belongs to the template anyway: the view stays data,
// the template that renders the section supplies its controls.
//
// ⚠️ THE ROUTE IS THE CONTEXT, NAMED AT THE CALL. Both shells keep their signatures (the
// scriptless one still has no string slot; the shell-page checks still find @PanelShell), and
// the only reader is the shell's heading (panelActionsOf).
func PanelActions(actions templ.Component) templ.Component {
	return templ.ComponentFunc(func(ctx context.Context, w io.Writer) error {
		children := templ.GetChildren(ctx)
		ctx = templ.ClearChildren(ctx)
		if actions != nil {
			ctx = context.WithValue(ctx, panelActionsKey{}, actions)
		}
		return children.Render(ctx, w)
	})
}

// panelActionsOf is the actions PanelActions placed around this shell, or nil.
func panelActionsOf(ctx context.Context) templ.Component {
	a, _ := ctx.Value(panelActionsKey{}).(templ.Component)
	return a
}

// PanelSuspension is what the strip says. Every field is already text for a person,
// written by internal/handler/suspension.go (which owns the wording, beside the 403
// page that shares it): Since is a date in the business's own timezone and Sentence
// comes from a closed map. The reason's CODE never reaches this type, so no template
// can print it.
type PanelSuspension struct {
	Heading    string
	Since      string
	Sentence   string
	StillWorks string
}

// Shown reports whether there is a strip to draw. The handler always fills a sentence
// for a suspended business (the neutral one when nothing more specific applies), so an
// empty sentence means "not suspended".
func (s PanelSuspension) Shown() bool { return s.Sentence != "" }

// PendingBadge is what the navigation knows about the approval queue.
type PendingBadge struct {
	// Known is true only after the database has answered.
	Known bool
	// N is the count, exact when Capped is false and a FLOOR when it is true.
	N int
	// Capped means the count stopped at its cap, so the badge reads "N+".
	// internal/domain/ledger.PendingCap says why an exact count is not taken.
	Capped bool
	// Claims is the undecided punch claims (M15-18 review round), read with the badge. The navigation
	// badge does not add them; The Spike's queue link, its empty state and The Pass's card print them.
	Claims PendingClaims
}

// PendingClaims is the undecided punch claims as far as counted: Queried false says nothing was
// asked, Failed says the count could not be read (never 0), N is a floor when Capped.
type PendingClaims struct {
	Queried bool
	Failed  bool
	N       int
	Capped  bool
}

// Count is the number as printed: "12", "100+", "?" for a failed count, "" when nothing was asked.
func (c PendingClaims) Count() string {
	switch {
	case c.Failed:
		return "?"
	case !c.Queried:
		return ""
	case c.Capped:
		return itoa(c.N) + "+"
	default:
		return itoa(c.N)
	}
}

// Waiting is the sentence "N time claims are waiting" ("1 time claim is waiting"), "" for none and
// for a count not measured.
func (c PendingClaims) Waiting() string {
	switch {
	case !c.Queried || c.Failed || c.N <= 0:
		return ""
	case c.N == 1 && !c.Capped:
		return "1 time claim is waiting"
	default:
		return c.Count() + " time claims are waiting"
	}
}

// Label is what the badge prints: "" when nothing is waiting, "?" when the count
// could not be taken, "12" or "100+" otherwise.
//
// THE EMPTY STRING IS "NOTHING WAITING", WHICH IS A MEASURED CLAIM, and it is only
// reachable through Known. An unknown count renders "?" rather than disappearing,
// because a badge that vanishes on a failed read tells the manager the queue is
// clear.
func (p PendingBadge) Label() string {
	switch {
	case !p.Known:
		return "?"
	case p.N <= 0:
		return ""
	case p.Capped:
		return itoa(p.N) + "+"
	default:
		return itoa(p.N)
	}
}

// Describe is the badge's accessible text — the sentence a screen reader gets
// instead of a bare number, since the number alone says nothing about what it
// counts.
func (p PendingBadge) Describe() string {
	switch {
	case !p.Known:
		return "the number waiting for review could not be read"
	case p.N <= 0:
		return ""
	case p.Capped:
		return "more than " + itoa(p.N) + " records waiting for review"
	case p.N == 1:
		return "1 record waiting for review"
	default:
		return itoa(p.N) + " records waiting for review"
	}
}

// Section returns the section this view is showing.
//
// IT RETURNS ok=false FOR AN UNKNOWN TAB RATHER THAN A ZERO SECTION. A zero
// PanelSection would render a nameless tab with an empty href — a link to the
// current page, which looks like a working control and is not. The template
// renders nothing at all instead, and the handler cannot reach that branch because
// it only ever passes a tab it read from PanelSections.
func (c PanelChrome) Section() (PanelSection, bool) { return SectionOf(c.Tab) }

// SectionHref is one section's URL, READ FROM THE SECTION TABLE.
//
// IT EXISTS SO A TEMPLATE CAN SEND A READER TO ANOTHER SECTION WITHOUT TYPING ITS
// PATH. A literal "/admin/locations" in a .templ file is a second representation of
// something PanelSections already owns, and the copy does not move when the section
// does — it becomes a link to nothing, which looks like a working control.
//
// AN UNKNOWN TAB YIELDS "", NOT A GUESS, and callers are expected to render no link
// at all in that case (M7-01's rule: a dead href is worse than a missing button).
func SectionHref(tab PanelTab) string {
	s, _ := SectionOf(tab)
	return s.Href
}

// SectionLabel is one section's tab label, read from the same table SectionHref
// reads. A sentence that names another section must name it the way the navigation
// does, or the reader is sent looking for a tab that is not there.
func SectionLabel(tab PanelTab) string {
	s, _ := SectionOf(tab)
	return s.Label
}

// CurrentHref is the href SideNav and BarNav compare against. An unknown tab yields "",
// which marks no tab current rather than marking the first one — see Section().
func (c PanelChrome) CurrentHref() string {
	s, ok := c.Section()
	if !ok {
		return ""
	}
	return s.Href
}

// AdminDashboardView is a section that has NO CONTENT YET: the chrome, and an
// empty state naming the task that fills it.
//
// 🔴 IT STILL CARRIES NO SECTION DATA, and after M6-03 that is a sharper statement
// than it was. Four of the SIX sections are still empty and this is the view they
// render; Transactions has its own view model (TransactionsView) with its own
// fields. So "a view model with a data field is how a skeleton quietly becomes a
// half-built dashboard" is enforced by there being no data field HERE — a section
// cannot half-fill itself, it has to be given a view of its own, which is an edit
// somebody makes on purpose.
type AdminDashboardView struct {
	PanelChrome
}

// initialOf is the first letter of a business's name, upper-cased, for the tablet rail's
// mark when the business is branded but has no logo; "" when the name has no letter.
func initialOf(name string) string {
	for _, r := range strings.TrimSpace(name) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return string(unicode.ToUpper(r))
		}
	}
	return ""
}

// PanelBranch is the header's branch selector (M17-04). Options are the manager's branches, in scope only;
// Chosen is false when no branch is selected and every scoped list of the page is empty.
type PanelBranch struct {
	Action  string
	Back    string
	Chosen  bool
	Options []PanelBranchOption
}

// PanelBranchOption is one branch of the selector.
type PanelBranchOption struct {
	ID       string
	Name     string
	Selected bool
}

// Shown reports whether the selector is drawn: a choice exists only between two branches or more.
func (b PanelBranch) Shown() bool { return b.Action != "" && len(b.Options) > 1 }
