package handler

// dashboard_test.go -- the nets for M6-02, the panel shell.
//
// WHAT THIS FILE IS TRYING NOT TO BE. M6-01 phase B shipped five protections and
// an audit measured that DELETING ANY OF THE FIVE left the suite green: every
// test that mentioned a constant was written in terms of that constant, so the
// expectation moved with the value. Two shapes cause that and both are avoided
// here on purpose:
//
//	A TAUTOLOGY  compares an expectation against the very thing it is checking
//	             (`if got != TheConstant`). It accepts every value.
//	A FIXED LIST is a change detector, not a net. It goes red when something is
//	             ADDED, and the natural repair -- write the newcomer into the list
//	             -- is exactly the wrong move. internal/policy's
//	             unnamedAlertPreemptions is the working alternative and the model
//	             followed below: check the PROPERTY over the shipped data
//	             structure, and make the escape hatch a list that has to SHRINK.
//
// So every test below ranges over pages.PanelSections -- the table the product
// itself renders and routes from -- and asserts a property of each row. Adding a
// sixth section does not turn any of them red; shipping a sixth section that is
// not routed, not in the navigation, does not say which task fills it, or shows
// another section's text, turns four of them red.
//
// Each one carries an ANTI-VACUITY check first: a net that would pass over an
// empty input proves nothing, and three of these read a slice that could be
// empty and two read files that could be missing.

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/a-h/templ"
	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/domain/claim"
	"github.com/atknatk/tappa/internal/domain/leave"
	"github.com/atknatk/tappa/internal/domain/leaverules"
	"github.com/atknatk/tappa/internal/domain/shifts"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/web"
	"github.com/atknatk/tappa/web/templates/pages"
)

// panelBrowser returns a browser holding a session that resolves to a live admin,
// which is what every section test needs before it can see a section at all.
func panelBrowser(t *testing.T) *browser {
	t.Helper()
	return panelBrowserWith(t, newFakeLedger())
}

// sectionBodies renders every panel section once, keyed by href. Several tests
// need every one of them and none should pay for a second render.
func sectionBodies(t *testing.T) map[string]string {
	t.Helper()
	// GRP-1: as a GROUP MEMBER, so the bar draws every section's tab -- the Group tab is drawn for
	// a member alone (TestGroup_ANonMemberSeesNoTabAndTheEmptyState is the other side).
	return sectionBodiesAs(t, true)
}

// sectionBodiesAs is sectionBodies for a business that is a live holding member or is in no
// group (GRP-1): the navigation tests run over both, because the Group tab is drawn for the first
// alone and the second's chrome is the one before GRP-1.
func sectionBodiesAs(t *testing.T, member bool) map[string]string {
	t.Helper()
	assertSectionTableIsUsable(t)
	records := newFakeLedger()
	if member {
		fakeMember(records)
	}
	// M12-28: The Spike with a FULL page -- records waiting and a next page -- so every net
	// over these bodies reads the queue links, the pager, the decision form and "Show more",
	// not only the empty state the default fake renders.
	records.queue = fullSpikeQueue().queue
	b := panelBrowserWith(t, records)
	out := make(map[string]string, len(pages.PanelSections))
	for _, s := range pages.PanelSections {
		rec := b.do(http.MethodGet, s.Href, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: %d, want 200", s.Href, rec.Code)
		}
		out[s.Href] = htmlOf(t, rec)
	}
	return out
}

// assertSectionTableIsUsable is the anti-vacuity gate every test below opens
// with. An empty or degenerate PanelSections would make each of them pass while
// proving nothing at all -- and it is not a hypothetical shape, it is the shape
// the table has for the ten minutes before somebody fills it in.
func assertSectionTableIsUsable(t *testing.T) {
	t.Helper()
	if len(pages.PanelSections) < 2 {
		t.Fatalf("PanelSections holds %d section(s); every test in this file would pass "+
			"vacuously over fewer than two", len(pages.PanelSections))
	}
	seen := map[string]bool{}
	for _, s := range pages.PanelSections {
		switch {
		case s.Label == "", s.Href == "", s.Task == "", s.Blurb == "":
			t.Fatalf("section %q has an empty field; the tests below compare against those "+
				"strings and an empty one matches everything", s.Tab)
		case seen[s.Href]:
			t.Fatalf("two sections share the href %q, so one of them can never be current", s.Href)
		}
		seen[s.Href] = true
	}
}

// TestPanelSections_EveryOneIsRoutedAndBehindTheGate is the property that makes
// the section table and the router one fact: every row is reachable when signed
// in, and NONE of them is reachable when not.
//
// The second half is the one that matters. handler.Mount registers these routes
// by ranging over the same slice INSIDE the protected group, so a section added
// tomorrow inherits Protect() -- but "inherits" is a claim about a code shape, and
// the shape it depends on (the r.Group closure) is one indentation level away from
// being wrong. This asserts the outcome instead.
func TestPanelSections_EveryOneIsRoutedAndBehindTheGate(t *testing.T) {
	assertSectionTableIsUsable(t)

	signedIn := panelBrowser(t)
	// A browser with NO panel cookie and a manager who resolves to nothing.
	admins := &fakeAdmins{verify: func() (adminauth.Resolved, error) {
		return adminauth.Resolved{}, adminauth.ErrNoSession
	}}
	anonymous := newBrowser(t, newAdminRouter(t, admins, &fakeTrail{}))

	for _, s := range pages.PanelSections {
		if rec := signedIn.do(http.MethodGet, s.Href, nil); rec.Code != http.StatusOK {
			t.Errorf("signed in, GET %s (%s): %d, want 200 -- the section is in the "+
				"navigation and its link 404s", s.Href, s.Label, rec.Code)
		}
		rec := anonymous.do(http.MethodGet, s.Href, nil)
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/login" {
			t.Errorf("anonymous, GET %s (%s): %d %q, want 303 /admin/login -- a panel "+
				"section outside the gate is the whole product's data behind no password",
				s.Href, s.Label, rec.Code, rec.Header().Get("Location"))
		}
	}
}

// TestPanelSections_EachRequestMarksExactlyItsOwnTabCurrent pins two things a
// tab bar can get wrong in opposite directions: showing no current tab (the
// operator cannot tell where they are) and showing more than one.
//
// It also asserts the navigation offers EVERY section, as a set both ways. That
// is what stops a section from being routed but unreachable by clicking, which is
// the same defect as a dead link and much harder to notice.
//
// GRP-1: both ways over membership. A live holding member is offered every section,
// Group included; a business in no group is offered every section but Group, and on
// the Group route itself (a stale bookmark answers with the empty state) no tab is
// current, because the section it is looking at is not drawn.
func TestPanelSections_EachRequestMarksExactlyItsOwnTabCurrent(t *testing.T) {
	for _, member := range []bool{true, false} {
		assertSideNavForMembership(t, member)
	}
}

func assertSideNavForMembership(t *testing.T, member bool) {
	t.Helper()
	bodies := sectionBodiesAs(t, member)

	want := map[string]bool{}
	shiftsOnly := 0
	for _, s := range pages.PanelSections {
		// M17-16: the Shifts tab is drawn only while the panel has the plan's reader, and this harness wires none
		// (shifts_test.go draws it with one). Its route still answers, and its page has no current tab.
		// M17-24: the HR settings tab likewise, drawn only with the HR service (hrsettings_test.go draws it).
		if s.ShiftsOnly || s.HROnly {
			shiftsOnly++
			continue
		}
		if s.GroupOnly && !member {
			continue
		}
		want[s.Href] = true
	}
	if member && len(want) != len(pages.PanelSections)-shiftsOnly || !member && len(want) >= len(pages.PanelSections)-shiftsOnly {
		t.Fatalf("anti-vacuity: member=%v expects %d of %d sections; GroupOnly must hide exactly what is not drawn",
			member, len(want), len(pages.PanelSections))
	}

	for _, s := range pages.PanelSections {
		links := tabLinksOf(bodies[s.Href])
		got := map[string]bool{}
		var current []string
		for _, l := range links {
			got[l.href] = true
			if l.current {
				current = append(current, l.href)
			}
		}
		switch {
		case !want[s.Href]:
			if len(current) != 0 {
				t.Errorf("member=%v GET %s marks %v current, but its own tab is not drawn",
					member, s.Href, current)
			}
		case len(current) != 1:
			t.Errorf("member=%v GET %s renders %d current tab(s) %v, want exactly 1",
				member, s.Href, len(current), current)
		case current[0] != s.Href:
			t.Errorf("member=%v GET %s marks %s as the current tab", member, s.Href, current[0])
		}
		for href := range want {
			if !got[href] {
				t.Errorf("member=%v GET %s does not offer a link to %s -- the section is routed "+
					"but cannot be reached by clicking", member, s.Href, href)
			}
		}
		for href := range got {
			if !want[href] {
				t.Errorf("member=%v GET %s offers a tab to %s, which is not a section it is shown",
					member, s.Href, href)
			}
		}
	}
}

// TestPanelSections_ThePhoneNavMarksExactlyOneCurrentAndOffersEverySection is the
// same pair of properties for the phone's navigation (design "The Pass", 2026-10-20):
// a bottom bar of four sections and a "More" <details> sheet with the rest. Over every
// section's page: the phone nav carries exactly one aria-current, on that section's
// own link (in the bar or in the sheet); More is drawn current exactly when the
// section is in the sheet; bar and sheet together link every section once and nothing
// else; the bar's order is Pass, Spike, Roll, People; and the sheet is a native
// disclosure (<details>/<summary>), so it opens with no script on a page whose policy
// has no script-src; and when the current section is in the (closed) sheet, the summary
// names it in visually hidden text.
//
// GRP-1, both ways over membership: a live holding member's sheet lists Group (it has no
// bar slot); a business in no group is offered every other section and no Group link
// anywhere in the phone nav, and on the Group route itself (a stale bookmark) nothing in
// the phone nav is current.
func TestPanelSections_ThePhoneNavMarksExactlyOneCurrentAndOffersEverySection(t *testing.T) {
	for _, member := range []bool{true, false} {
		assertPhoneNavForMembership(t, member)
	}
}

func assertPhoneNavForMembership(t *testing.T, member bool) {
	t.Helper()
	bodies := sectionBodiesAs(t, member)
	navRE := regexp.MustCompile(`(?s)<nav class="bar" aria-label="Panel sections, phone">(.*?)</nav>`)
	linkRE := regexp.MustCompile(`<a href="([^"]*)" class="(bar-link|sheet-link)[^"]*"([^>]*)>`)
	wantBar := []string{transactionsHref, reviewHref, "/admin/reports", "/admin/employees"}
	offered := map[string]bool{}
	for _, sec := range pages.PanelSections {
		if (sec.GroupOnly && !member) || sec.ShiftsOnly || sec.HROnly { // no plan reader (M17-16), no HR service (M17-24) here
			continue
		}
		offered[sec.Href] = true
	}
	if member != offered[groupHref] || len(offered) < 2 {
		t.Fatalf("anti-vacuity: member=%v offers %d sections, Group=%v", member, len(offered), offered[groupHref])
	}
	for _, s := range pages.PanelSections {
		body := bodies[s.Href]
		navs := navRE.FindAllStringSubmatch(body, -1)
		if len(navs) != 1 {
			t.Fatalf("member=%v GET %s renders %d phone navs, want 1", member, s.Href, len(navs))
		}
		nav := navs[0][1]
		wantCurrent := 1
		if !offered[s.Href] {
			wantCurrent = 0 // its own link is not drawn, so nothing in the nav is the page
		}
		if n := strings.Count(nav, "aria-current"); n != wantCurrent {
			t.Errorf("member=%v GET %s: the phone nav carries %d aria-current, want exactly %d", member, s.Href, n, wantCurrent)
		}
		var bar []string
		seen := map[string]int{}
		inSheet := false
		for _, m := range linkRE.FindAllStringSubmatch(nav, -1) {
			seen[m[1]]++
			if m[2] == "bar-link" {
				bar = append(bar, m[1])
			}
			current := strings.Contains(m[3], `aria-current="page"`)
			if current != (m[1] == s.Href) {
				t.Errorf("GET %s: the phone link to %s is current=%v", s.Href, m[1], current)
			}
			if m[1] == s.Href && m[2] == "sheet-link" {
				inSheet = true
			}
		}
		if !slices.Equal(bar, wantBar) {
			t.Errorf("GET %s: the bottom bar links %v, want %v", s.Href, bar, wantBar)
		}
		for _, sec := range pages.PanelSections {
			want := 0
			if offered[sec.Href] {
				want = 1
			}
			if seen[sec.Href] != want {
				t.Errorf("member=%v GET %s: the phone nav links %s %d times, want %d", member, s.Href, sec.Href, seen[sec.Href], want)
			}
		}
		if len(seen) != len(offered) {
			t.Errorf("member=%v GET %s: the phone nav links %d distinct targets for %d sections", member, s.Href, len(seen), len(offered))
		}
		if member {
			// Group has no bar slot: it is a sheet link, never a bar link.
			if !strings.Contains(nav, `<a href="`+groupHref+`" class="sheet-link`) {
				t.Errorf("member=%v GET %s: the More sheet does not list Group", member, s.Href)
			}
		} else if strings.Contains(nav, groupHref) {
			t.Errorf("member=%v GET %s: the phone nav of a business in no group names %s", member, s.Href, groupHref)
		}
		if !strings.Contains(nav, `<details class="bar-more">`) || strings.Count(nav, "<summary") != 1 {
			t.Errorf("GET %s: More is not one native <details>/<summary> disclosure", s.Href)
		}
		moreCurrent := strings.Contains(nav, `<summary class="bar-link bar-link--current">`)
		if moreCurrent != inSheet {
			t.Errorf("GET %s: More drawn current=%v while the section is in the sheet=%v", s.Href, moreCurrent, inSheet)
		}
		// A CLOSED <details> hides the sheet's links, aria-current with them, so the
		// summary must name the current section itself -- and only then.
		spoken := `<span class="sr-only">, current: ` + htmlText(s.Label) + `</span></summary>`
		if got := strings.Contains(nav, spoken); got != inSheet {
			t.Errorf("GET %s: the summary names the current section to a screen reader = %v, want %v", s.Href, got, inSheet)
		}
		if !inSheet && strings.Contains(nav, ", current: ") {
			t.Errorf("GET %s: the summary claims a current section the sheet does not hold", s.Href)
		}
	}
}

// TestPanelSections_TheGroupTabSitsAfterAccountInTheSidebarsSecondGroup pins where
// GRP-1's tab is drawn in the 2026-10-20 shell, for both roles and both memberships:
// in the sidebar's second (unnumbered) group, in the section table's order -- Billing,
// Account, Group, Developers, each as the role may see it -- with its rail label and
// its rail icon; and for a business in no group that group is exactly what it was
// before GRP-1. The first group, the numbered operational run, never holds it.
func TestPanelSections_TheGroupTabSitsAfterAccountInTheSidebarsSecondGroup(t *testing.T) {
	footRE := regexp.MustCompile(`(?s)<div class="side-group side-group--foot">(.*?)</div>`)
	mainRE := regexp.MustCompile(`(?s)<div class="side-group">(.*?)</div>`)
	hrefRE := regexp.MustCompile(`<a href="([^"]*)" class="tab-link`)
	groupLinkRE := regexp.MustCompile(`(?s)<a href="` + regexp.QuoteMeta(groupHref) + `" class="tab-link[^"]*"[^>]*>(.*?)</a>`)
	cases := []struct {
		role   string
		member bool
		want   []string
	}{
		{"owner", true, []string{billingHref, accountHref, groupHref, apiKeysHref}},
		{"owner", false, []string{billingHref, accountHref, apiKeysHref}},
		{"manager", true, []string{accountHref, groupHref}},
		{"manager", false, []string{accountHref}},
	}
	for _, c := range cases {
		records := newFakeLedger()
		if c.member {
			fakeMember(records)
		}
		body := htmlOf(t, groupBrowser(t, c.role, records).do(http.MethodGet, reportsHref, nil))
		foot := footRE.FindStringSubmatch(body)
		main := mainRE.FindStringSubmatch(body)
		if foot == nil || main == nil {
			t.Fatalf("%s member=%v: the sidebar has no two groups", c.role, c.member)
		}
		var got []string
		for _, m := range hrefRE.FindAllStringSubmatch(foot[1], -1) {
			got = append(got, m[1])
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s member=%v: the sidebar's second group links %v, want %v", c.role, c.member, got, c.want)
		}
		if strings.Contains(main[1], groupHref) {
			t.Errorf("%s member=%v: the numbered run holds the Group tab", c.role, c.member)
		}
		link := groupLinkRE.FindStringSubmatch(body)
		if (link != nil) != c.member {
			t.Errorf("%s member=%v: the sidebar draws the Group link = %v", c.role, c.member, link != nil)
			continue
		}
		if link == nil {
			continue
		}
		for _, want := range []string{
			`<span class="tab-no" aria-hidden="true">··</span>`,
			`<span class="tab-label">Group</span>`,
			`<span class="tab-short">Group</span>`,
			`<rect x="3" y="3" width="11" height="11" rx="1.5"></rect>`,
		} {
			if !strings.Contains(link[1], want) {
				t.Errorf("%s: the Group tab lacks %q", c.role, want)
			}
		}
		if !strings.Contains(link[1], `aria-hidden="true" focusable="false"`) {
			t.Errorf("%s: the Group tab's icon is not hidden from assistive technology", c.role)
		}
	}
}

// TestPanelSections_RenderTheirOwnContentAndNoOthers is the property that the
// shell actually SWITCHES, which the current-tab test above cannot see: a
// navigation that highlights correctly while rendering the same body five times
// would pass every other test in this file.
//
// So each section must carry its own content AND NOT carry any other section's.
// The second half is the load-bearing one, and it is stated as a property over the
// table rather than as five expected strings.
//
// ⚠️ IT WAS CALLED ...ShowTheirOwnEmptyStateAndNameTheTaskThatFillsIt UNTIL
// 2026-08-11, and the rename is part of retiring the empty-state half (see below).
// A test whose NAME describes a property it no longer asserts is the drift this
// repository keeps paying for -- somebody greps for the guarantee, finds the name,
// and stops looking.
func TestPanelSections_RenderTheirOwnContentAndNoOthers(t *testing.T) {
	bodies := sectionBodies(t)

	// The task id is rendered, so it has to look like one. A section whose Task
	// drifted to "TODO" or "" would otherwise satisfy the containment checks below
	// trivially (every body contains "").
	// M11's tasks are named API-N (docs/plan/m11-entegrasyon-api.md §5).
	// GRP-1 is the panel's Group section's (docs/backlog.md). M17-16 (Shifts) is the first two-digit milestone's.
	taskRE := regexp.MustCompile(`^(M[0-9]{1,2}-[0-9]{2}|API-[0-9]+|GRP-[0-9]+)$`)
	tasks := map[string]string{}
	for _, s := range pages.PanelSections {
		if !taskRE.MatchString(s.Task) {
			t.Errorf("section %q names its task as %q, which is not a roadmap task id",
				s.Label, s.Task)
		}
		if other, dup := tasks[s.Task]; dup {
			t.Errorf("sections %q and %q both claim to be filled by %s", other, s.Label, s.Task)
		}
		tasks[s.Task] = s.Label
	}

	// 🔴 M6-03 BUILT ONE OF THE FIVE, AND THIS TEST WAS WIDENED RATHER THAN EXEMPTED.
	// It used to demand that EVERY section name its task and render its blurb, which
	// is a claim about a panel where nothing is built yet. Adding "…except /admin"
	// would have turned a property into a fixed list with a hole in it. What is
	// asserted now is the property the old one was a special case of:
	//
	//	1. a section is UNBUILT iff it renders the "… is not built yet" heading;
	//	2. an UNBUILT section names its task AND renders its own blurb;
	//	3. a BUILT section renders NEITHER — a section still advertising the task
	//	   that fills it while showing real content is a half-state, and it is the
	//	   shape a careless M6-05 would ship;
	//	4. no section, built or not, renders ANOTHER section's blurb or heading.
	//
	// (4) is the load-bearing one and it is unchanged: it is what catches a shell
	// that highlights the right tab while rendering the same body five times.
	//
	// 🔴 M6-09 PHASE A BUILT THE LAST ONE, AND THE EMPTY-STATE HALF IS NOW RETIRED
	// RATHER THAN LEFT PASSING OVER NOTHING (2026-08-11). The anti-vacuity fatal
	// below said exactly what to do -- "if the panel is genuinely finished, delete
	// that half and say so; do not leave it passing over an empty set" -- and it
	// fired on the first run after the policies section got a body. What is deleted
	// is (2), the assertion about an UNBUILT section, because there is no longer a
	// section that takes that branch. What is KEPT is everything that still has a
	// subject: (1) and (3) become one rule -- NO section may render the not-built
	// heading, its task id or its placeholder blurb -- and (4) is untouched.
	//
	// The `unbuilt` counter is gone with it. A counter whose only remaining job is
	// to be zero is a fact the loop already asserts row by row, and keeping it would
	// leave a reader looking for the branch that increments it.
	built := 0
	for _, s := range pages.PanelSections {
		body := bodies[s.Href]
		isUnbuilt := strings.Contains(body, htmlText(s.Label+" is not built yet"))
		namesTask := strings.Contains(body, s.Task)
		hasBlurb := strings.Contains(body, htmlText(s.Blurb))

		if isUnbuilt {
			t.Errorf("GET %s renders the not-built-yet heading. Every panel section has a "+
				"body as of M6-09 phase A; a section that regressed to its placeholder is a "+
				"section whose handler stopped being wired.", s.Href)
			continue
		}
		built++
		if namesTask {
			t.Errorf("GET %s renders real content AND still advertises %s as the task "+
				"that will fill it. One of the two is wrong: either the section is "+
				"built and should stop naming a task, or it is not and should show "+
				"its empty state.", s.Href, s.Task)
		}
		if hasBlurb {
			t.Errorf("GET %s renders real content AND its not-built-yet blurb", s.Href)
		}

		for _, other := range pages.PanelSections {
			if other.Href == s.Href {
				continue
			}
			if strings.Contains(body, htmlText(other.Blurb)) {
				t.Errorf("GET %s renders the %q section's text -- the shell is not "+
					"switching sections, only the navigation is", s.Href, other.Label)
			}
			if strings.Contains(body, htmlText(other.Label+" is not built yet")) {
				t.Errorf("GET %s renders the %q section's empty state", s.Href, other.Label)
			}
		}
	}

	// ANTI-VACUITY. Only one arm is left to guard, because only one shape is left:
	// every section is built. A run that found none would mean the section table or
	// the router stopped agreeing, and every containment check above would have run
	// over nothing.
	if built != len(pages.PanelSections) {
		t.Fatalf("%d of %d sections render real content; every one of them has a body as of "+
			"M6-09 phase A, so a shortfall means a handler is no longer wired",
			built, len(pages.PanelSections))
	}
	t.Logf("panel sections rendering real content: %d of %d", built, len(pages.PanelSections))
}

// TestPanelScreens_EveryPressTargetCarriesATouchTargetClass -- CLAUDE.md section 9
// and skill tappa-brand ask for a touch target of at least 44px on every control.
//
// THIS TEST DOES NOT MEASURE PIXELS, and the split is deliberate. It asserts that
// every anchor and every button on a panel screen carries one of the classes in
// panelTouchTargets; the class's actual height is asserted against the COMPILED
// stylesheet by the test below. Two halves, because neither half can be done where
// the other one is: markup does not know its own height, and a stylesheet does not
// know which elements exist.
//
// ⚠️ INHERITED LIMIT (M5-07, tour_test.go): this reads MARKUP. An element made
// pressable purely by stylesheet -- a large ::after over a card -- is invisible to
// it, and there is no test in this product that measures a rendered pixel.
// panelNonSectionScreens renders the panel pages that pages.PanelSections cannot
// reach: those behind a POST, a sub-route or a query, and the signed-out recovery and
// business-picker pages.
//
// THEY ARE RENDERED THROUGH THE REAL ROUTER with a real session, not by calling the
// templates, so what is measured is what a manager's browser receives.
func panelNonSectionScreens(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}

	// The policy CONFIRMATION step: a POST that renders rather than redirecting. It names
	// a STORED rule, so the page carries what an owner really presses -- the history's
	// version links as well as the button and Cancel (M12-38); a random id renders no
	// history and would leave those links outside this corpus.
	scribe := newFakeScribe()
	changeRules := newFakeRules()
	b := policyBrowserWith(t, changeRules, scribe)
	rec := b.do(http.MethodPost, policyChangeHref,
		url.Values{"op": {opDisable}, "policy": {changeRules.screen.Baseline[0].PolicyID.String()}})
	if rec.Code != http.StatusOK {
		t.Fatalf("the policy confirmation step answered %d, want 200; this corpus entry "+
			"would otherwise be empty and prove nothing", rec.Code)
	}
	out["POST "+policyChangeHref] = htmlOf(t, rec)

	// One stored version, read in full.
	rules := newFakeRules()
	rules.version = tenant.VersionBody{
		PolicyID: uuid.New(), PolicyName: "A rule", Layer: "tenant", Enabled: true,
		VersionNo: 1, Author: tenant.AuthorSystem, Bytes: 120, Current: true,
	}
	vb := policyBrowser(t, rules)
	rec = vb.do(http.MethodGet, policyVersionHref+"?policy="+rules.version.PolicyID.String()+"&no=1", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("the policy version page answered %d, want 200", rec.Code)
	}
	out["GET "+policyVersionHref] = htmlOf(t, rec)

	// MANUAL ENTRY'S TWO STEPS (M12-33): the form is a sub-route with a parameter and the
	// confirmation a POST that renders, so neither is a section href. The confirmation
	// carries the permanent write's button.
	mb := panelBrowserWithRecorder(t, &fakeRecorder{})
	rec = mb.do(http.MethodGet, manualFormHref(), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("the manual entry form answered %d, want 200", rec.Code)
	}
	out["GET "+manualEntryHref] = htmlOf(t, rec)
	rec = mb.do(http.MethodPost, manualEntryHref, url.Values{
		"id": {entryID.String()}, "direction": {"out"}, "date": {"2026-08-05"}, "time": {"17:00"},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("the manual entry confirmation answered %d, want 200", rec.Code)
	}
	out["POST "+manualEntryHref] = htmlOf(t, rec)

	// The Spike with records waiting and a next page, a record in the middle in focus (M12-28):
	// the queue links, both pager links, the two decision buttons and "Show more". The section
	// corpus above renders the review section with the default fake's empty queue.
	full := fullSpikeQueue()
	spike := panelBrowserWith(t, full)
	rec = spike.do(http.MethodGet, reviewHref+"?focus="+full.queue.Records[1].ID.String(), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("the full Spike answered %d, want 200", rec.Code)
	}
	out["GET "+reviewHref+" (a full page)"] = htmlOf(t, rec)

	// THE PLAQUE CARD (M12-34): ?plaque= is a query on the Venues section, and the section
	// corpus renders that section with no card open, so the card's controls were outside
	// this net -- which is how its old quiet buttons outlived the redesign. Three states draw
	// every control it has: the mount form, the replacement form with the way down, and the
	// un-mount step.
	venues := twoVenues()
	wall := venues.firstVenueID()
	onWall := tenant.Plaque{UID: uidOnWall, Status: tenant.PlaqueActive, LocationID: &wall, Canonical: true, EncodedAt: &fixtureStamp}
	spare := tenant.Plaque{UID: uidSpare2, Status: tenant.PlaqueUnassigned, Canonical: true, EncodedAt: &fixtureStamp}
	pb := plaqueBrowser(t, venues, &fakePlaques{screen: tenant.PlaqueScreen{Zone: time.UTC, Plaques: []tenant.Plaque{onWall, spare}}})
	for _, q := range []string{"?plaque=" + uidSpare2, "?plaque=" + uidOnWall, "?plaque=" + uidOnWall + "&confirm=unmount"} {
		rec = pb.do(http.MethodGet, locationsHref+q, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("the plaque card %s answered %d, want 200", q, rec.Code)
		}
		out["GET "+locationsHref+q] = htmlOf(t, rec)
	}

	// THE TIME CLAIMS QUEUE (M15-18; M15-19 DÜŞÜK-5): /admin/review/claims is a sub-route of the
	// review section, so none of its states was in this corpus. Three states draw every control: the
	// focus (Approve, the Edit's <details>, Reject, the queue links), the confirmation step (a POST
	// that renders: its own Approve and Reject), and the Edit open on a claim a later record narrowed.
	inBand := outClaim(claimDay(0, 9, 5), claimDay(0, 17, 0), nil)
	outBand := inClaim(claimDay(0, 9, 0), claimDay(0, 5, 0))
	narrowed := outClaim(claimDay(1, 9, 5), claimDay(1, 17, 0), nil)
	narrowWin := claim.Window{From: claim.Bound{At: claimDay(1, 9, 5)}, To: claim.Bound{At: claimDay(1, 16, 0)}}
	narrowed.in.State, narrowed.in.Window = claim.StateOutsideWindow, &narrowWin
	cq := claimPanel(t, claimAdmins("owner", false), newFakeClaimQueue(time.UTC, inBand, outBand, narrowed))
	for name, req := range map[string]func() *httptest.ResponseRecorder{
		"GET " + claimsHref + " (the focus)": func() *httptest.ResponseRecorder {
			return cq.do(http.MethodGet, claimsHref+"?focus="+inBand.in.ClaimID.String(), nil)
		},
		"POST " + claimsHref + " (the confirmation step)": func() *httptest.ResponseRecorder {
			return cq.do(http.MethodPost, claimsHref, decisionForm(outBand.in.ClaimID, "approved"))
		},
		"GET " + claimsHref + " (the Edit open)": func() *httptest.ResponseRecorder {
			return cq.do(http.MethodGet, claimsHref+"?focus="+narrowed.in.ClaimID.String(), nil)
		},
	} {
		rec = req()
		if rec.Code != http.StatusOK {
			t.Fatalf("%s answered %d, want 200", name, rec.Code)
		}
		out[name] = htmlOf(t, rec)
	}
	if !strings.Contains(out["POST "+claimsHref+" (the confirmation step)"], "Confirm this interval") ||
		!strings.Contains(out["GET "+claimsHref+" (the Edit open)"], `<details class="panel-card" open`) {
		t.Fatal("the claim queue's step or open Edit is not what this corpus entry thinks it is")
	}

	// The screens and states M12-49 found outside this corpus (panelcorpus_test.go).
	for where, body := range panelScreensOutsideTheSections(t) {
		out[where] = body
	}

	// THE SHIFTS PAGE (M17-16) WITH ITS READER: the section corpus renders it without one (the "not available" page), so
	// the grid's cell buttons, the picker, the week chips, the column menu and the log's disclosures are drawn here --
	// an open week, the unit-less picker and the log with an entry.
	grid := newGrid()
	grid.entries = []shifts.LogEntry{{ID: uuid.New(), Kind: shifts.LogReplaceDays, Unit: "Valletta", Writer: "Anna Vella",
		At: time.Date(2026, 6, 16, 9, 30, 0, 0, time.UTC), Created: 1}}
	sb := shiftsBrowser(t, "owner", ownerScope(), grid, &fakePrefs{}, &fakeColumns{})
	for where, path := range map[string]string{
		"GET " + shiftsHref + " (a unit's open week)": gridURL(gridVenue, ""),
		"GET " + shiftsHref + " (no unit selected)":   shiftsHref,
		"GET " + shiftsLogHref:                        shiftsLogHref,
	} {
		rec := sb.do(http.MethodGet, path, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s answered %d, want 200", where, rec.Code)
		}
		out[where] = htmlOf(t, rec)
	}

	// M17-17: the Shifts page's editing half -- the page with its two dialogs, a cell's editor fragment and the cover
	// search's results (shiftedit_test.go's fakes).
	eb := shiftsBrowser(t, "owner", ownerScope(), newGrid(), nil, nil, ShiftEditor(newShiftEditor()), ShiftLeave(newShiftLeave()))
	for where, path := range map[string]string{
		"GET " + shiftsHref + " (the editing half)": gridURL(gridVenue, ""),
		"GET " + shiftsEditorHref:                   editorURL(gridVenue, editorMonday.AddDays(1)),
		"GET " + shiftsCoverHref:                    coverURL(gridVenue, "joe"),
	} {
		rec := eb.do(http.MethodGet, path, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s answered %d, want 200", where, rec.Code)
		}
		out[where] = htmlOf(t, rec)
	}

	// M17-24: the HR settings screen -- the section corpus skips it (no HR service there), so it is read here, with a
	// holiday listed (its edit and remove forms) and the general settings (hrsettings_test.go's fake).
	hrFake := newFakeHR()
	hrFake.page.Holidays = []leave.Holiday{{ID: hrTestHoliday, Date: workweek.Date{Year: 2026, Month: 4, Day: 3}, Name: "Good Friday",
		Kind: leaverules.HolidayReligious, Paid: true}}
	if rec := hrPanel(t, "owner", leaveHeadScope, false, hrFake).do(http.MethodGet, hrSettingsHref, nil); rec.Code != http.StatusOK {
		t.Fatalf("GET %s answered %d, want 200", hrSettingsHref, rec.Code)
	} else {
		out["GET "+hrSettingsHref] = htmlOf(t, rec)
	}

	// ANTI-VACUITY: every page must actually carry press targets, or adding it to the
	// corpus changes nothing.
	for where, body := range out {
		if len(pressTargetsOf(body)) == 0 {
			t.Fatalf("%s renders no press target at all; it cannot be what this test thinks "+
				"it is", where)
		}
	}
	return out
}

func TestPanelScreens_EveryPressTargetCarriesATouchTargetClass(t *testing.T) {
	assertSectionTableIsUsable(t)
	b := panelBrowser(t)

	screens := map[string]string{}
	for _, s := range pages.PanelSections {
		screens["GET "+s.Href] = htmlOf(t, b.do(http.MethodGet, s.Href, nil))
	}
	// The two unauthenticated panel screens are the same brand surface and use the
	// same button component, so they are held to the same rule.
	anon := newBrowser(t, newAdminRouter(t, &fakeAdmins{}, &fakeTrail{}))
	screens["GET /admin/login"] = htmlOf(t, anon.do(http.MethodGet, "/admin/login", nil))
	// 🔴 AND THE PANEL SCREENS THAT ARE NOT SECTIONS. This corpus is built from
	// pages.PanelSections' hrefs, so a page reached by a POST or by a sub-route is not
	// in it — measured: stripping the touch-target class from ALL THREE controls on the
	// policy confirmation and policy version pages left the whole package green, while a
	// counted limit in policies_test.go claimed the shell's press-target net held them.
	// The confirmation screen is the last step before an act with no route back, so it
	// is the last page that should be outside a 44px check.
	for where, body := range panelNonSectionScreens(t) {
		screens[where] = body
	}

	total := 0
	for where, body := range screens {
		targets := pressTargetsOf(body)
		total += len(targets)
		for _, tgt := range targets {
			if !hasTouchTargetClass(tgt.classes) {
				t.Errorf("%s: <%s class=%q> is a press target carrying none of %v.\n"+
					"Either give it one of those classes, or add its class to "+
					"panelTouchTargets WITH its measured min-height -- the stylesheet "+
					"test below will then demand that height exists.",
					where, tgt.tag, tgt.classes, panelTouchTargets)
			}
		}
	}
	if total == 0 {
		t.Fatal("found no anchors and no buttons on any panel screen at all -- this test " +
			"is reading the wrong thing and would pass over an empty string")
	}
}

// TestPanelScreens_TouchTargetClassesReserve44px is the second half: the classes
// the markup test accepts must actually reserve 44px.
//
// ⚠️ IT NEEDS A COMPILED web/static/css/app.css, which is gitignored. CI builds it
// before `make check` (.github/workflows/ci.yml, "Build the stylesheet (make css)",
// added 2026-08-15), so this test runs there; a local run without a prior
// `make css` SKIPs it, and a SKIP IS NOT A PASS. (Until M10 WL-5 this comment said it
// skips in CI.)
func TestPanelScreens_TouchTargetClassesReserve44px(t *testing.T) {
	raw, err := fs.ReadFile(web.Static(), "css/app.css")
	if err != nil {
		t.Skipf("no compiled stylesheet to read (%v) — run `make css`. THIS IS NOT A PASS.", err)
	}
	css := string(raw)

	// One flat rule: selectors, then declarations with no nested braces. Same shape
	// TestCompiledCSS_StampWordIsInk reads, and it matches rules inside @media too.
	ruleRE := regexp.MustCompile(`([^{}]*)\{([^{}]*)\}`)
	minHeightRE := regexp.MustCompile(`(?:^|;)min-height:([^;]*)`)

	for class, wantPx := range panelTouchTargets {
		found := false
		for _, rule := range ruleRE.FindAllStringSubmatch(css, -1) {
			if !regexp.MustCompile(`\.` + regexp.QuoteMeta(class) + `\b`).MatchString(rule[1]) {
				continue
			}
			m := minHeightRE.FindStringSubmatch(rule[2])
			if m == nil {
				continue
			}
			px, ok := remOrPxToPixels(strings.TrimSpace(m[1]))
			if !ok {
				t.Errorf(".%s declares min-height:%s, which this test cannot read in "+
					"pixels; use rem or px", class, m[1])
				continue
			}
			found = true
			if px < 44 {
				t.Errorf(".%s reserves %.1fpx, want at least 44px. A control smaller than "+
					"that is missed by a thumb, which on this product means a manager "+
					"tapping twice and a page they did not want.", class, px)
			}
			if px < float64(wantPx) {
				t.Errorf(".%s reserves %.1fpx but panelTouchTargets records %dpx -- the "+
					"table and the stylesheet disagree", class, px, wantPx)
			}
		}
		if !found {
			t.Errorf("no rule in the compiled stylesheet gives .%s a min-height. Either the "+
				"class is not a touch target and does not belong in panelTouchTargets, or "+
				"it lost its height and the markup test is now accepting a class that "+
				"reserves nothing.", class)
		}
	}
}

// TestPanelScreens_PendingTouchTargetClassesReserve44pxInTheSource holds the classes
// of panelPendingTouchTargets to the same floor as the compiled check above, by
// reading input.css: every rule whose selector names the class (comments dropped,
// rules inside @media included) and declares a min-height -- as an @apply utility,
// variants included, or as a plain declaration -- must reserve at least 44 px and
// at least the height the map records, and at least one such rule must exist. It
// also asserts that the class is in only one of the two maps and that no template
// uses it yet: the first screen that does moves it to panelTouchTargets.
//
// The control reads three live entries of panelTouchTargets the same way and wants
// the heights that map records, so a reader that finds nothing cannot pass.
func TestPanelScreens_PendingTouchTargetClassesReserve44pxInTheSource(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "web", "static", "css", "input.css"))
	if err != nil {
		t.Fatalf("reading input.css: %v", err)
	}
	src := cssCommentRE.ReplaceAllString(string(raw), " ")

	for _, class := range []string{"btn", "tap-button", "bar-link"} {
		heights, err := sourceMinHeights(src, class)
		if err != nil || len(heights) != 1 || heights[0] != float64(panelTouchTargets[class]) {
			t.Fatalf("CONTROL: input.css gives .%s the min-heights %v (%v), want exactly [%d] "+
				"as panelTouchTargets records; the reader is not reading the stylesheet",
				class, heights, err, panelTouchTargets[class])
		}
	}

	used := map[string][]string{}
	for path, text := range brandSources(t) {
		if !strings.HasSuffix(path, ".templ") {
			continue
		}
		for _, list := range classListsIn(text) {
			for _, c := range strings.Fields(list) {
				if _, pending := panelPendingTouchTargets[c]; pending && !slices.Contains(used[c], path) {
					used[c] = append(used[c], path)
				}
			}
		}
	}

	for class, wantPx := range panelPendingTouchTargets {
		if _, live := panelTouchTargets[class]; live {
			t.Errorf(".%s is in both panelTouchTargets and panelPendingTouchTargets; a class "+
				"is pending until a screen draws it and live after, never both", class)
		}
		if where := used[class]; len(where) > 0 {
			sort.Strings(where)
			t.Errorf(".%s is used by %s, so it is no longer pending: move it from "+
				"panelPendingTouchTargets to panelTouchTargets, where the markup scan and "+
				"the compiled-stylesheet check hold it", class, strings.Join(where, ", "))
		}
		heights, err := sourceMinHeights(src, class)
		if err != nil {
			t.Errorf(".%s: %v", class, err)
			continue
		}
		if len(heights) == 0 {
			t.Errorf("no rule in input.css gives .%s a min-height; a pending press target "+
				"that reserves nothing would enter panelTouchTargets already broken", class)
		}
		for _, px := range heights {
			if px < 44 {
				t.Errorf(".%s reserves %.1fpx in input.css, want at least 44px", class, px)
			}
			if px < float64(wantPx) {
				t.Errorf(".%s reserves %.1fpx in input.css but panelPendingTouchTargets "+
					"records %dpx", class, px, wantPx)
			}
		}
	}
}

// sourceMinHeights reads, from comment-free input.css, the min-height of every flat
// rule whose selector names .class (the class itself, not a longer name it begins):
// each min-h-* utility of an @apply, whatever its variants, and each plain min-height
// declaration. A min-height it cannot express in pixels is an error, not a skip.
func sourceMinHeights(src, class string) ([]float64, error) {
	ruleRE := regexp.MustCompile(`([^{}]*)\{([^{}]*)\}`)
	selRE := regexp.MustCompile(`\.` + regexp.QuoteMeta(class) + `(?:[^\w-]|$)`)
	plainRE := regexp.MustCompile(`(?:^|[;\s])min-height\s*:\s*([^;]+)`)
	utilRE := regexp.MustCompile(`^min-h-(?:(\d+(?:\.\d+)?)|\[([^\]]+)\])$`)
	var out []float64
	for _, rule := range ruleRE.FindAllStringSubmatch(src, -1) {
		if !selRE.MatchString(rule[1]) {
			continue
		}
		for _, m := range applyOnly.FindAllStringSubmatch(rule[2], -1) {
			for _, tok := range strings.Fields(m[1]) {
				if i := strings.LastIndex(tok, ":"); i >= 0 {
					tok = tok[i+1:]
				}
				if !strings.HasPrefix(tok, "min-h-") {
					continue
				}
				u := utilRE.FindStringSubmatch(tok)
				if u == nil {
					return nil, fmt.Errorf("%s is a min-height this test cannot read in pixels", tok)
				}
				if u[1] != "" {
					n, err := strconv.ParseFloat(u[1], 64)
					if err != nil {
						return nil, fmt.Errorf("%s: %w", tok, err)
					}
					out = append(out, n*4) // the spacing scale: 1 = 0.25rem = 4px
					continue
				}
				px, ok := remOrPxToPixels(u[2])
				if !ok {
					return nil, fmt.Errorf("%s is a min-height this test cannot read in pixels", tok)
				}
				out = append(out, px)
			}
		}
		for _, m := range plainRE.FindAllStringSubmatch(rule[2], -1) {
			px, ok := remOrPxToPixels(strings.TrimSpace(m[1]))
			if !ok {
				return nil, fmt.Errorf("min-height:%s is not in rem or px", m[1])
			}
			out = append(out, px)
		}
	}
	return out, nil
}

// TestPanelScreens_ScriptsAndPolicyAgreeAndReachNoThirdParty.
//
// 🔴 THE NAME AND THIS COMMENT WERE BOTH STALE AND AN AUDIT CAUGHT THEM. Until
// M6-03 this was TestPanelScreens_LoadNoScriptAndReachNoThirdParty and the header
// said "THE PANEL HAS NO SCRIPT TODAY. HTMX ... is NOT vendored ... it goes red on
// the first <script> tag." All three sentences became false in the commit that
// rewrote the BODY, and the header was not swept -- which is the same defect class
// this file exists to argue against, committed inside the fix for it.
//
// WHAT IS TRUE NOW. The transactions section loads exactly one script: HTMX,
// vendored into web/static/vendor/ with its version, source and sha256 recorded
// beside it (web/static/vendor/README.md), served from our own origin.
//
// 🔴 THE DIRECTORY IS LOAD-BEARING AND THIS SENTENCE USED TO NAME THE WRONG ONE.
// Vendored code lives OUTSIDE web/static/js/ for one reason: tailwind.config.js
// scans web/static/js/**/*.js as raw text and mined three dead rules out of htmx's
// own strings. Somebody reading "vendored into web/static/js/" and filing the next
// library there would reopen that defect. See TestTailwind_ScansNoMinifiedSource.
// Every other
// section loads none. This test holds three properties over that:
//
//  1. every asset reference is same-origin, and every <script> has a src under
//     /static -- so there is no CDN and no INLINE script;
//  2. a page names script-src IF AND ONLY IF it loads one, and connect-src comes
//     with it (htmx uses XHR, and connect-src falls back to default-src 'none');
//  3. EXACTLY ONE panel URL sends the widened policy.
//
// (3) is the one that makes "the widening belongs to M6-03" enforceable. Without
// it the test measured only the per-page correspondence, and a mutation that gave
// ALL FIVE sections the script and the scripted policy left the whole package
// GREEN -- measured, not supposed. The cardinality is what turns "widened for one
// screen" from a convention into a claim.
func TestPanelScreens_ScriptsAndPolicyAgreeAndReachNoThirdParty(t *testing.T) {
	bodies := sectionBodies(t)
	b := panelBrowser(t)

	seen, scripted := 0, map[string]bool{}
	for href, body := range bodies {
		if strings.Contains(strings.ToLower(body), "<script") {
			scripted[href] = true
		}
		for _, m := range refRE.FindAllStringSubmatch(body, -1) {
			seen++
			ref := m[2]
			if strings.HasPrefix(ref, "//") || strings.Contains(ref, "://") {
				t.Errorf("GET %s reaches %s. Every asset is served from our own origin "+
					"(skill tappa-brand: absolute URL count 0) -- a CDN request would "+
					"send this page's URL to a third party.", href, ref)
			}
		}
	}
	if seen == 0 {
		t.Fatal("found no href/src attribute on any panel section -- every page links its " +
			"own stylesheet, so this scan is reading the wrong thing")
	}

	// 🔴 EVERY SCRIPT IS SERVED FROM OUR OWN ORIGIN, WHICH IS THE HALF THAT SURVIVES
	// UNCHANGED. The absolute-URL scan above already covers src attributes, so a CDN
	// <script src="https://unpkg.com/…"> fails there. This adds the positive form:
	// a script tag must carry a src under /static, so an INLINE script -- the thing
	// that would force 'unsafe-inline' into the policy -- has nowhere to hide.
	scriptTagRE := regexp.MustCompile(`(?is)<script\b([^>]*)>`)
	var widened []string
	for href := range scripted {
		for _, m := range scriptTagRE.FindAllStringSubmatch(bodies[href], -1) {
			src := ""
			if c := attrValueRE("src").FindStringSubmatch(m[1]); len(c) == 2 {
				src = c[1]
			}
			if !strings.HasPrefix(src, "/static/") {
				t.Errorf("GET %s carries <script%s>, whose src is %q. Every script in this "+
					"product is a file under /static served from our own origin; a tag "+
					"with no src is an INLINE script and would need 'unsafe-inline'.",
					href, m[1], src)
			}
		}
	}

	// 🔴 THE POLICY MUST MATCH THE PAGE, PER PAGE. This test used to say "no panel
	// page loads a script" and was designed to turn red on the first <script> tag so
	// that widening the policy could not be inherited silently. M6-03 is that edit:
	// the transactions section paginates with vendored HTMX (web/static/vendor/README.md
	// records the version, source and sha256), so the flat claim is gone and what
	// replaces it is the correspondence the flat claim was a special case of --
	// script-src appears IF AND ONLY IF the page has a script, and connect-src comes
	// with it because htmx uses XMLHttpRequest and connect-src falls back to
	// default-src 'none'.
	//
	// THE WIDENING IS TWO DIRECTIVES ON ONE URL, counted below.
	if len(scripted) == 0 {
		t.Fatal("no panel section loads a script at all. M6-03 vendored HTMX for the " +
			"transactions section, so either it regressed or this scan is reading the " +
			"wrong bodies -- and every check below it would pass vacuously.")
	}
	for _, s := range pages.PanelSections {
		rec := b.do(http.MethodGet, s.Href, nil)
		csp := rec.Header().Get("Content-Security-Policy")
		if csp == "" {
			t.Fatalf("GET %s answers with no Content-Security-Policy", s.Href)
		}
		if !strings.Contains(csp, "default-src 'none'") {
			t.Errorf("GET %s: CSP %q no longer starts from default-src 'none'", s.Href, csp)
		}
		for _, never := range []string{"unsafe-inline", "unsafe-eval"} {
			if strings.Contains(csp, never) {
				t.Errorf("GET %s: CSP %q allows %s. HTMX needs neither -- hx-* are "+
					"attributes its own code reads, not code the browser evaluates.",
					s.Href, csp, never)
			}
		}
		wantScript := scripted[s.Href]
		gotScript := strings.Contains(csp, "script-src")
		if wantScript != gotScript {
			t.Errorf("GET %s loads a script: %v, but its CSP names script-src: %v.\n"+
				"CSP: %q\nA page that permits what it does not load widens the policy "+
				"for nothing; a page that loads what it does not permit is broken in "+
				"the browser and green here.", s.Href, wantScript, gotScript, csp)
		}
		if gotScript != strings.Contains(csp, "connect-src") {
			t.Errorf("GET %s names exactly one of script-src / connect-src: %q. htmx "+
				"needs both -- the second because XHR falls back to default-src 'none'.",
				s.Href, csp)
		}
		if gotScript {
			widened = append(widened, s.Href)
		}
	}

	// 🔴 THE CARDINALITY, WHICH IS THE HALF THE CORRESPONDENCE CANNOT SEE.
	//
	// Every check above is PER PAGE, so a change that gives EVERY section a
	// script AND the scripted policy satisfies every one of them -- measured: a
	// mutation doing exactly that left the whole package green. The per-page rule
	// says "do not widen for a page that loads nothing"; it cannot say "only one
	// page loads anything", and that second sentence is what adminlogin.go and
	// layout.PanelWithScript both claim in prose.
	//
	// ONE is the number because the panel has one job that needs a script: paging
	// the transactions list. A second screen wanting one is not forbidden -- it is
	// required to be a DELIBERATE edit here, with a reason, which is the whole
	// bargain M6-02 struck when it deferred vendoring HTMX.
	//
	// M17-17 IS THAT DELIBERATE SECOND, AND IT IS CONDITIONAL: the Shifts page loads htmx and its own script only in an
	// open week whose unit the member may plan and only when the editor is wired -- this corpus wires no grid, so its
	// Shifts section is the unscripted "not available" page and the count here stays one.
	// TestShiftsPage_ScriptsAndPolicyAgree (shiftedit_test.go) holds the Shifts page's own correspondence in each state.
	if len(widened) != 1 {
		sort.Strings(widened)
		t.Errorf("%d panel URLs send the widened Content-Security-Policy (%s); want "+
			"exactly 1.\n"+
			"The panel widens its policy for ONE screen -- the transactions section, "+
			"which paginates with HTMX. Adding a second is allowed and must be "+
			"argued for HERE, in this test and in adminlogin.go's comment, rather "+
			"than inherited: 'script-src is already in the policy' is how a panel "+
			"ends up permitting scripts on the screens that load none.",
			len(widened), strings.Join(widened, ", "))
	}
	if len(widened) == 1 && widened[0] != transactionsHref {
		t.Errorf("the widened policy is sent by %s, not by the transactions section "+
			"(%s) -- the script belongs to the section that pages", widened[0], transactionsHref)
	}
}

// --- the brand nets -------------------------------------------------------
//
// These two read SOURCE FILES rather than rendered output, and the reason is the
// trap skill tappa-brand documents at length: the Tailwind standalone CLI scans
// .templ files AS RAW TEXT, comments and attribute values included. A colour named
// only in a sentence still compiles a rule into app.css. So a scan that looked
// only at class="…" attributes would miss the exact way this product has actually
// grown rules nothing renders.
//
// ⚠️ NO COUNT IS QUOTED HERE ON PURPOSE. M6-01 measured "seven rules, 334 bytes";
// a later audit counting by a different rule (it does not credit utilities absorbed
// into an @apply) measured five and 280. Both are defensible and neither is this
// test's business — what matters is the MECHANISM, which both methods agree on and
// which is what the scanners below are shaped around. A number two honest methods
// disagree about is exactly the kind this file has learned not to restate.

// offPaletteColour matches a Tailwind colour utility whose colour is NOT one of
// the nine brand tokens (tailwind.config.js: ink, porcelain, paper, tappa-green,
// green-lite, saffron, saffron-lite, tomato, line).
//
// IT IS A NEGATIVE PATTERN ON PURPOSE. The positive form -- "every colour utility
// must name a brand token" -- needs a list of every non-colour suffix that may
// follow bg-/text-/border- (text-sm, border-2, border-dashed, bg-repeat-x …), and
// that list is a fixed list: it grows, and growing it is how somebody eventually
// waves a real colour through. This form needs no such list. It names the DEFAULT
// TAILWIND PALETTE, which is fixed by the framework and is the only place an
// off-brand colour can come from short of an arbitrary value, which the next
// pattern catches.
//
// green-lite and saffron-lite survive it because the default palette's greens are
// numeric (green-500); ours are not.
var offPaletteColour = regexp.MustCompile(
	`\b(?:bg|text|border|ring|ring-offset|outline|decoration|divide|shadow|fill|stroke|accent|caret|placeholder|from|via|to)-` +
		`(?:(?:slate|gray|grey|zinc|neutral|stone|red|orange|amber|yellow|lime|green|emerald|teal|cyan|sky|blue|indigo|violet|purple|fuchsia|pink|rose)-\d{2,3}|white|black)\b`)

// arbitraryColour matches Tailwind's arbitrary-value escape hatch carrying a
// colour: bg-[#fff], text-[rgb(0,0,0)]. The palette rule is "use an existing
// token's opacity, do not invent a hex" and this is the syntax for inventing one.
var arbitraryColour = regexp.MustCompile(
	`\b(?:bg|text|border|ring|outline|decoration|divide|shadow|fill|stroke|accent|caret|placeholder|from|via|to)-\[(?:#|rgb|hsl|color|oklch|lab)`)

// gradientUtility matches the utilities that BUILD a gradient. It does not match a
// bare from-/via-/to-, which would fire on the "end-to-end" in a comment and which
// paints nothing on its own anyway.
var gradientUtility = regexp.MustCompile(`\bbg-(?:gradient-to-[a-z]+|linear|radial|conic)\b`)

// brandSources are the files Tailwind compiles from and the stylesheet it starts
// from. tailwind.config.js is excluded on purpose: it is where the nine hexes are
// DEFINED, so scanning it would flag the palette for being the palette.
func brandSources(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	root := filepath.Join("..", "..")
	err := filepath.Walk(filepath.Join(root, "web", "templates"), func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() || !strings.HasSuffix(p, ".templ") {
			return nil
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		out[p] = string(raw)
		return nil
	})
	if err != nil {
		t.Fatalf("walking the templates: %v", err)
	}
	css := filepath.Join(root, "web", "static", "css", "input.css")
	raw, err := os.ReadFile(css)
	if err != nil {
		t.Fatalf("reading %s: %v", css, err)
	}
	out[css] = string(raw)
	return out
}

// TestBrand_NoOffPaletteColourInAnySource -- skill tappa-brand, translated because
// CLAUDE.md section 7 keeps identifiers, logs and comments in English: "Do not go
// outside the palette. If you need a colour, use an existing token's opacity
// (bg-tappa-green/10); do not invent a new hex."
func TestBrand_NoOffPaletteColourInAnySource(t *testing.T) {
	sources := brandSources(t)
	if len(sources) < 5 {
		t.Fatalf("found %d source file(s) to scan; the product has more than that and "+
			"this test would pass over the wrong directory", len(sources))
	}
	for path, text := range sources {
		for _, hit := range offPaletteColours(text) {
			t.Errorf("%s: %s is not a Tappa colour. The palette is the nine tokens in "+
				"tailwind.config.js; use an existing token or its opacity.", path, hit)
		}
	}
}

// 🔴 THE HR LABELS' NAMED EXCEPTION (M17-16; CLAUDE.md §9, the user's answer to Q86). Six badge pairs and the
// visitor tag's text are colours outside the palette. They are defined in tailwind.config.js's hrLabel block (no
// utility exists for them: TestBrand_NoOffPaletteColourInAnySource still refuses every default-palette utility,
// slate-100 included) and READ in exactly these places: input.css's rules whose selector is a badge modifier or the
// visitor tag, and the templates hrLabelTemplates names. Anywhere else is a leak of the exception.
//
// M17-17 added pages/shiftedit.templ deliberately: the cell editor's six day-type buttons draw the same six badges
// (their modifiers through shiftsBadgeClass), so the label a button sets looks like the label the cell shows.
//
// M17-25 added the quick-leave component and the review page's pending leave block: both draw a leave type's badge
// (its modifier through leaveBadgeClass). The person card's annual section (components/leavecard.templ, and the card
// page) is NOT here: it draws annual leave alone, with the palette's status chips -- a badge there is a leak.
//
// M17-34 added pages/workhours.templ deliberately (2026-12-22): the Work Hours grid draws the same six leave badges
// (their modifiers through shiftsBadgeClass), the visitor tag, and K4's marks of the grid with Q97's tones -- the
// review ring (wh-ring), the pending corner badge (wh-corner--pending), the odd-count corner badge's frame
// (wh-corner--odd) and the elsewhere box (wh-elsewhere). The normal corner badge is the palette's.
var hrLabelTemplates = map[string]bool{
	"pages/shifts.templ": true, "pages/shiftedit.templ": true,
	"components/leavequick.templ": true, "components/leavepending.templ": true,
	"pages/workhours.templ": true,
	// M17-35 added components/workday.templ deliberately (2026-12-22): the day modal reuses two of the grid's marks as
	// they are -- the elsewhere box (wh-elsewhere) as its band and the review ring (wh-ring) round its review panel. It
	// reads no new value from the HR block (the stylesheet's read count is unchanged).
	"components/workday.templ": true,
}

var (
	hrLabelClass    = regexp.MustCompile(`\b(?:shift-(?:badge--[a-z][a-z-]*|visitor)|wh-(?:ring|corner--pending|corner--odd|elsewhere))\b`)
	hrLabelRuleLine = regexp.MustCompile(`^\.(?:shift-(?:badge--[a-z][a-z-]*|visitor)|wh-(?:ring|corner--pending|corner--odd|elsewhere)) \{`)
)

// hrLabelLeaks is where one source uses the exception outside its slots.
func hrLabelLeaks(path, text string) []string {
	var out []string
	slash := filepath.ToSlash(path)
	if strings.HasSuffix(slash, ".css") {
		for i, line := range strings.Split(text, "\n") {
			if strings.Contains(line, "hrLabel") && !hrLabelRuleLine.MatchString(strings.TrimSpace(line)) {
				out = append(out, fmt.Sprintf("line %d reads hrLabel outside a badge or visitor rule: %q", i+1, strings.TrimSpace(line)))
			}
		}
		return out
	}
	for tmpl := range hrLabelTemplates {
		if strings.HasSuffix(slash, "/"+tmpl) {
			return nil
		}
	}
	for _, hit := range hrLabelClass.FindAllString(text, -1) {
		out = append(out, hit+" outside the HR templates")
	}
	return out
}

// TestBrand_TheHRLabelExceptionStaysInItsSlots holds the exception to its slots (above), with its negative control.
func TestBrand_TheHRLabelExceptionStaysInItsSlots(t *testing.T) {
	sources := brandSources(t)
	used := 0
	for path, text := range sources {
		for _, leak := range hrLabelLeaks(path, text) {
			t.Errorf("%s: %s. The HR labels' colours are CLAUDE.md §9's named exception: the six badges and the "+
				"visitor tag on the Shifts page, nothing else.", path, leak)
		}
		used += strings.Count(text, "theme('hrLabel.")
	}
	// Six pairs (ground and text) and the visitor tag: thirteen reads. Fewer means a badge lost its colour, more
	// that something else started reading the block.
	// 2026-12-22 (M17-34, ADR 0052 K4, Q97): twenty -- the Work Hours grid adds the review ring (one read), the pending
	// corner badge (its fill, its edge and its white numeral, three), the odd-count badge's frame (one) and the
	// elsewhere box (its dashed border and its text, two).
	if used != 20 {
		t.Errorf("input.css reads the hrLabel block %d times, want 20 (six pairs, the visitor tag and the four Work Hours marks)", used)
	}
	// The negative control: one leak of each kind is seen.
	if len(hrLabelLeaks("web/static/css/input.css", ".btn--primary { color: theme('hrLabel.annual-fg'); }")) != 1 {
		t.Error("a button rule reading hrLabel was not seen as a leak")
	}
	if len(hrLabelLeaks("web/templates/pages/employees.templ", `<span class="shift-badge--sick">`)) != 1 {
		t.Error("a badge class on the People page was not seen as a leak")
	}
	if len(hrLabelLeaks("web/templates/pages/shifts.templ", `<span class="shift-badge--sick">`)) != 0 {
		t.Error("the Shifts page's own badge was seen as a leak")
	}
	// M17-25's positive control: the card's annual section is not an HR template -- a badge there is red.
	for _, card := range []string{"web/templates/components/leavecard.templ", "web/templates/pages/employeecard.templ"} {
		if len(hrLabelLeaks(card, `<span class="shift-badge--annual">`)) != 1 {
			t.Errorf("a badge class in %s was not seen as a leak", card)
		}
	}
	// M17-34's controls: a Work Hours mark outside the HR templates is a leak; on the Work Hours page it is not.
	for _, mark := range []string{"wh-ring", "wh-corner--pending", "wh-corner--odd", "wh-elsewhere"} {
		if len(hrLabelLeaks("web/templates/pages/reports.templ", `<span class="`+mark+`">`)) != 1 {
			t.Errorf("%s on the Roll was not seen as a leak", mark)
		}
		if len(hrLabelLeaks("web/templates/pages/workhours.templ", `<span class="`+mark+`">`)) != 0 {
			t.Errorf("%s on the Work Hours page was seen as a leak", mark)
		}
	}
	if len(hrLabelLeaks("web/static/css/input.css", ".wh-corner--normal { color: theme('hrLabel.pending-fill'); }")) != 1 {
		t.Error("the palette corner tone reading hrLabel was not seen as a leak")
	}
	if len(hrLabelLeaks("web/templates/components/leavequick.templ", `<span class="shift-badge--annual">`)) != 0 {
		t.Error("the quick-leave component's own badge was seen as a leak")
	}
}

// TestBrand_EveryNativeCheckboxAndRadioCarriesTheAccent.
//
// 🔴 A NATIVE CONTROL WITH NO accent-* PAINTS ITSELF THE USER AGENT'S BLUE, which is
// the one colour outside the palette that no source scan can see: it is not written
// anywhere, it is the DEFAULT. TestBrand_NoOffPaletteColourInAnySource looks for hex
// values in the source and is structurally unable to find it.
//
// 🔴 IT WAS ADDED BECAUSE A MUTATION PASSED. M6-08 gave its own radios the accent, and
// removing the class again left the whole suite green -- there was no net at all. The
// same sweep then found TWO SHIPPED CONTROLS with the same gap (venue-overnight and
// dept-overnight, M6-06), which is why this scans EVERY template rather than one
// screen: a per-screen assertion would have found neither.
//
// IT READS THE SOURCE rather than a rendered page, so a control on a screen no test
// drives is still covered.
func TestBrand_EveryNativeCheckboxAndRadioCarriesTheAccent(t *testing.T) {
	sources := brandSources(t)
	controls := 0
	for path, text := range sources {
		if !strings.HasSuffix(path, ".templ") {
			continue
		}
		for _, tag := range strings.Split(text, "<input")[1:] {
			open := tag
			if i := strings.Index(tag, ">"); i >= 0 {
				open = tag[:i]
			}
			if !strings.Contains(open, `type="checkbox"`) && !strings.Contains(open, `type="radio"`) {
				continue
			}
			controls++
			if !strings.Contains(open, "accent-") {
				t.Errorf("%s: a native control carries no accent-* class, so the browser "+
					"paints it its own blue -- the one off-palette colour a source scan "+
					"cannot see:\n    <input%s>", path, strings.TrimRight(open, " \n\t"))
			}
		}
	}
	// ANTI-VACUITY: a scan that recognised no control would report a clean product.
	// The templates carry several -- the take-over box, the shift flags and M6-08's
	// direction radios -- so a low count means this is reading the wrong thing.
	if controls < 5 {
		t.Fatalf("found %d native checkbox/radio input(s) across the templates; there are "+
			"more, so this scan is not reading them", controls)
	}
	t.Logf("native checkbox/radio inputs scanned: %d", controls)
}

// TestBrand_NoGradientOutsideTheDocketPerforation -- the brand forbids gradients,
// with exactly one exception, and the exception is not a gradient utility: the
// perforation is a backgroundImage TOKEN (bg-perf-top / bg-perf-bottom) declared
// in tailwind.config.js, which is why it does not need an allowlist entry here.
func TestBrand_NoGradientOutsideTheDocketPerforation(t *testing.T) {
	sources := brandSources(t)
	perforations := 0
	for path, text := range sources {
		perforations += strings.Count(text, "bg-perf-")
		if hit := gradientUtility.FindString(text); hit != "" {
			t.Errorf("%s: %s builds a gradient. skill tappa-brand: gradient yok. The one "+
				"gradient in the product is the docket perforation, and it is a "+
				"backgroundImage token rather than a utility.", path, hit)
		}
	}
	if perforations == 0 {
		t.Fatal("no bg-perf-* anywhere in the sources -- the docket's perforation is the " +
			"motif this product is recognised by, and this scan cannot be reading the " +
			"files that carry it")
	}
}

// TestBrandScanners_RejectTheThingsTheyExistToReject is the negative control for
// the three patterns above, and it is the reason they are not decoration.
//
// Without it, a regexp that matched NOTHING -- a stray escape, a lost alternation
// -- would leave both brand tests green forever over a product drifting off
// palette, and the failure would look exactly like success.
func TestBrandScanners_RejectTheThingsTheyExistToReject(t *testing.T) {
	offPalette := []string{
		`<p class="text-white">`,
		`<p class="bg-blue-500">`,
		`<p class="border-gray-200">`,
		`<p class="text-black">`,
		`// never write bg-red-600 here`, // a COMMENT still compiles a rule
	}
	for _, s := range offPalette {
		if got := offPaletteColours(s); len(got) == 0 {
			t.Errorf("offPaletteColour accepted %q, so it would accept the product "+
				"drifting off palette", s)
		}
	}
	arbitrary := []string{`class="bg-[#ff0000]"`, `class="text-[rgb(1,2,3)]"`}
	for _, s := range arbitrary {
		if got := offPaletteColours(s); len(got) == 0 {
			t.Errorf("arbitraryColour accepted %q", s)
		}
	}
	keep := []string{
		`class="bg-tappa-green/10 text-ink border-line"`,
		`class="bg-green-lite text-ink/70 border-saffron-lite"`,
		`class="text-sm border-2 border-dashed bg-repeat-x text-[10px]"`,
		`the tour goes end-to-end`,
	}
	for _, s := range keep {
		if got := offPaletteColours(s); len(got) != 0 {
			t.Errorf("offPaletteColour flagged %q as off-brand (%v); it is not, and a "+
				"scanner that cries wolf gets deleted", s, got)
		}
	}
	for _, s := range []string{`class="bg-gradient-to-r"`, `class="bg-linear-45"`} {
		if !gradientUtility.MatchString(s) {
			t.Errorf("gradientUtility accepted %q", s)
		}
	}
	for _, s := range []string{`class="bg-perf-top"`, `an end-to-end run`, `from-scratch`} {
		if gradientUtility.MatchString(s) {
			t.Errorf("gradientUtility flagged %q, which builds no gradient", s)
		}
	}
}

// --- helpers --------------------------------------------------------------

// panelTouchTargets is the ALLOWLIST half of the touch-target rule: the classes a
// press target on a panel screen may carry, each with the height it reserves.
//
// IT IS A LIST THAT HAS TO SHRINK TO WIDEN THE RULE, the shape internal/policy's
// namedAlertPreemptors uses. Adding an entry is not free: the compiled-stylesheet
// test demands that the class really declares at least that height, so a class
// added here without a height turns THAT test red instead.
var panelTouchTargets = map[string]int{
	// M17-16: a Shifts grid cell in an open week -- a <button> the keyboard reaches.
	"shift-press": 44, // .shift-press -> min-h-11 = 2.75rem
	// M17-17: the editor's dialogs -- the close button, the six day types, a row's Remove, a search result (all
	// <button>s), the time fields (<input>s) and the day chips (a <label> around a visually hidden checkbox).
	"shift-close":      44, // .shift-close      -> min-h-11/min-w-11
	"shift-type":       44, // .shift-type       -> min-h-11
	"shift-row-remove": 44, // .shift-row-remove -> min-h-11
	"shift-pick":       44, // .shift-pick       -> min-h-11
	"shift-time":       44, // .shift-time       -> min-h-11
	"shift-daypick":    44, // .shift-daypick    -> min-h-11
	// M17-35: the Work Hours cell that opens the day modal (a <button>), the elsewhere box's button beside it, and the
	// day modal's bin (a <summary> that opens the void's confirmation).
	"wh-cell":            44, // .wh-cell             -> min-h-11
	"wh-elsewhere-press": 44, // .wh-elsewhere-press  -> min-h-11
	"wh-day-bin":         44, // .wh-day-bin          -> min-h-11
	// M17-30: the day modal's Reject (a <summary>), the manual dialog's two type presses and its review box (a <label>
	// round a radio or a checkbox).
	"wh-day-reject":  44, // .wh-day-reject   -> min-h-11
	"wh-manual-dir":  44, // .wh-manual-dir   -> min-h-11
	"wh-manual-hold": 44, // .wh-manual-hold  -> min-h-11
	"btn":            44, // .btn      -> min-h-11 = 2.75rem
	"tab-link":       44, // .tab-link -> min-h-11 = 2.75rem
	"tap-button":     64, // .tap-button -> min-h-16, the employee-facing target
	// 🔴 .filter-input WAS MISSING AND input.css CLAIMED IT WAS COVERED. M6-03 added
	// six form controls (a date box and five selects) and wrote "the floor is
	// asserted against the COMPILED stylesheet by
	// TestPanelScreens_TouchTargetClassesReserve44px" into the stylesheet -- while
	// this map, which is the only thing that test iterates, never learned the class.
	// Measured: deleting min-h-11 from .filter-input and rebuilding removed the
	// declaration from app.css and left the whole package green.
	//
	// ⚠️ IT IS ALSO THE FIRST ENTRY THAT IS NOT AN <a> OR A <button>, so the MARKUP
	// half of the pair does not reach it -- pressTargetsOf reads the anchor/button
	// family only. The stylesheet half below does, which is what this entry buys:
	// the class cannot lose its height silently. The markup gap is recorded rather
	// than papered over (see TestPanelScreens_FormControlsCarryATouchTargetClass).
	"filter-input": 44, // .filter-input -> min-h-11 = 2.75rem
	// The raw utility, used inline by links (the sign-in page's lockup, "Forgot
	// password?" and the sign-up offer among them) rather than through a semantic class. It is a real compiled rule (min-height:2.75rem), so
	// the stylesheet half below holds it to the same floor. On a press target it counts only
	// beside a display class (M12-49, hasTouchTargetClass): on an inline <a> it reserves nothing.
	"min-h-11": 44,
	// Its 48 px sibling, on the ledger's filter disclosure (<summary class="flex min-h-12 …">,
	// components/filterbar.templ): the first <summary> outside the phone bar, read since
	// pressTargetRE learned <summary> (M12-49). Like min-h-11 it counts on a press target
	// only beside a display class (hasTouchTargetClass).
	"min-h-12": 48,
	// The sign-in field's password reveal button (2026-09-14). It is a real <button>,
	// so BOTH halves of the pair reach it: the markup half accepts it because the
	// class is in this map, and the stylesheet half then demands the height exists.
	// It is the first entry whose element ships [hidden] — that changes nothing here,
	// because a control revealed one keystroke later is pressed by the same thumb.
	"pw-toggle": 44, // .pw-toggle -> min-h-11/min-w-11 = 2.75rem square
	// The phone's navigation (design "The Pass", 2026-10-20): the bottom bar's four
	// links and its More summary are 60px tall, the More sheet's rows 48px. Both are
	// real <a> elements, so both halves of the pair reach them.
	"bar-link":   60, // .bar-link   -> min-h-[60px]
	"sheet-link": 48, // .sheet-link -> min-h-12 = 3rem
	// The shell's "Switch business" link (M14-12, pages.panelBusiness): a real <a> at every
	// width -- a row link on the phone, a rail tile, a sidebar link -- so both halves reach it.
	"side-switch": 44, // .side-switch -> min-h-11 = 2.75rem
	// A section's breadcrumb link (M12-01, pages.panelHead): every crumb before the current
	// page is a real <a>, so both halves of the pair reach it.
	"panel-crumb": 44, // .panel-crumb -> min-h-11 = 2.75rem
	// The Venues list's cards (M12-34): each is a link that opens the venue beside the
	// list, so both halves of the pair reach it.
	"venue-card": 44, // .venue-card -> min-h-11 = 2.75rem
	// The Rules screen (M12-37) draws the rule switch, a submit <button>, so both halves
	// of the pair reach it.
	"rule-switch": 44, // .rule-switch -> min-h-11 = 2.75rem
	// The redesign's form field (M12-08), drawn by several screens (sign-in, sign-up,
	// billing, rules, The Spike's note, the venue and department forms). It is an <input>,
	// not an <a> or a <button>, so the form-control scan and the stylesheet half of the
	// pair hold it.
	"field-input": 44, // .field-input -> min-h-11 = 2.75rem
	// People (M12-30) draws the status chips (links) and each person's row (one link,
	// 64 px on a phone, 60 px from md); The Pass (M12-26) draws the verdict chips and the
	// "On the spike" card, one link to the queue.
	"chip-link":        44, // .chip-link        -> min-h-11 (a filter chip, a link)
	"roster-row":       60, // .roster-row       -> min-h-16, md:min-h-[60px]
	"stat-card--spike": 44, // .stat-card--spike -> min-h-11
	// The Spike (M12-28), moved here from panelPendingTouchTargets by the screen that first
	// draws them: the queue's focus links, the two decision buttons, and the phone pager's
	// previous / next links (a disabled end is a span, not a press target).
	"queue-item":   44, // .queue-item   -> min-h-11 (md:min-h-14 on the tablet's scroller)
	"btn--approve": 64, // .btn--approve -> min-h-16 (56 px in the phone's pinned bar)
	"btn--reject":  64, // .btn--reject  -> min-h-16 (56 px in the phone's pinned bar)
	"spike-step":   44, // .spike-step   -> min-h-11, a 44 px square
	// Manual entry's direction cards (M12-33): a <label> around a visually hidden radio, so the
	// card is what a thumb presses. The form-control nets accept a control inside a label that
	// carries one of these classes (pressedThroughLabel).
	"manual-dircard": 60, // .manual-dircard -> min-h-[60px] (md:min-h-16)
	// A link in running text (M12-49): it stays inline, so the sentence keeps its line box,
	// and its ::after draws the 44 px box a thumb hits. It is a semantic class, so it counts
	// with no display class beside it -- the one inline press target the rule accepts, because
	// the height is not the link's own (TestPanelTemplates_ALinkInRunningTextKeepsTheLineBox).
	"hit-link": 44, // .hit-link::after -> min-h-11, centred on the line
}

// panelPendingTouchTargets are the press-target classes the panel redesign defines
// in input.css BEFORE any screen draws them (M12-08), each with the height it
// reserves.
//
// THEY CANNOT BE IN panelTouchTargets YET, and that is measured, not supposed:
// Tailwind compiles a layer class only when it finds the name in a scanned source,
// so none of these is in app.css, and TestPanelScreens_TouchTargetClassesReserve44px
// would report each one as "no rule gives it a min-height". So this list is held by
// TestPanelScreens_PendingTouchTargetClassesReserve44pxInTheSource, which reads the
// heights out of input.css itself. A class leaves this map for panelTouchTargets in
// the commit of the first screen that writes it -- that test turns red while a
// template uses a class still listed here, and the markup scan above turns red while
// a press target carries one that is not in panelTouchTargets.
//
// EMPTY BY DESIGN (M12-48): every class M12-08 listed here has been moved by the screen
// that first draws it. The map and its test stay as the way in for the next press target
// defined ahead of its screen -- cheaper to keep than to rebuild, and with nothing listed
// the test still runs its control on three live classes. Do not read an empty map as a
// forgotten one.
var panelPendingTouchTargets = map[string]int{}

// hasTouchTargetClass is the rule for a PRESS TARGET (<a>, <button>, <summary>): one of
// panelTouchTargets, and -- for a raw height utility -- a display class beside it.
//
// 🔴 A RAW min-h-11 ON AN INLINE <a> RESERVES NOTHING: min-height does not apply to an
// inline box, so the link stays one line of text tall however the class reads. Measured
// (M12-49): dropping inline-flex from "Forgot password?" left every net green while the
// link shrank to its text. A semantic class (.btn, .chip-link ...) sets its own display in
// input.css; a raw utility counts only with flex, inline-flex, block, inline-block, grid or
// inline-grid on the same element, under any variant (`hidden md:inline-flex` is a target
// exactly where it is shown).
func hasTouchTargetClass(classes string) bool {
	return touchTargetClass(classes, true)
}

// hasControlTouchTargetClass is the rule for a FORM CONTROL (<input>, <select>, <textarea>):
// the same list, but a raw height utility needs no display class, because a form control is
// an inline-block replaced element and min-height applies to it as it stands.
func hasControlTouchTargetClass(classes string) bool {
	return touchTargetClass(classes, false)
}

func touchTargetClass(classes string, needDisplay bool) bool {
	fields := strings.Fields(classes)
	for _, c := range fields {
		if _, ok := panelTouchTargets[c]; !ok {
			continue
		}
		if !needDisplay || !rawHeightUtilities[c] {
			return true
		}
		for _, d := range fields {
			if i := strings.LastIndex(d, ":"); i >= 0 {
				d = d[i+1:]
			}
			if displayUtilities[d] {
				return true
			}
		}
	}
	return false
}

// rawHeightUtilities are the entries of panelTouchTargets that are Tailwind utilities rather
// than semantic classes, so they carry no display of their own.
var rawHeightUtilities = map[string]bool{"min-h-11": true, "min-h-12": true}

// displayUtilities are the display classes under which a min-height takes effect.
var displayUtilities = map[string]bool{
	"flex": true, "inline-flex": true, "block": true, "inline-block": true, "grid": true, "inline-grid": true,
}

// labelOpenRE is a <label>'s opening tag.
var labelOpenRE = regexp.MustCompile(`(?is)<label\b([^>]*)>`)

// pressedThroughLabel reports whether the form control whose tag starts at body[at] sits
// inside a <label> that is itself a touch target AND is that label's own control. Such a
// control (a visually hidden radio under a card, a 20 px checkbox in a 44 px row) is pressed
// through the label, which toggles it: the label is what must reserve the height.
//
// 🔴 A LABEL TOGGLES ONE CONTROL, NOT EVERY CONTROL INSIDE IT (M12-49 audit): its for= names
// it, or -- with no for= -- it is the first labelable control in it. Measured: a second,
// unlabelled `<input class="w-8">` added inside the venue form's overnight label (whose for=
// names the checkbox) passed both nets, though pressing the label never reaches it.
func pressedThroughLabel(body string, at int) bool {
	before := body[:at]
	locs := labelOpenRE.FindAllStringSubmatchIndex(before, -1)
	if len(locs) == 0 {
		return false
	}
	last := locs[len(locs)-1]
	if strings.Contains(strings.ToLower(before[last[1]:]), "</label>") {
		return false
	}
	labelAttrs := before[last[2]:last[3]]
	c := attrValueRE("class").FindStringSubmatch(labelAttrs)
	if len(c) != 2 || !hasTouchTargetClass(c[1]) {
		return false
	}
	if f := labelForRE.FindStringSubmatch(labelAttrs); len(f) == 2 {
		ctl := labelableOpenRE.FindStringSubmatch(body[at:])
		if ctl == nil {
			return false
		}
		id := labelIDRE.FindStringSubmatch(ctl[2])
		return len(id) == 2 && id[1] == f[1]
	}
	return !labelableOpenRE.MatchString(before[last[1]:])
}

// labelableOpenRE is the opening tag of a control a <label> can label; labelForRE and
// labelIDRE read the for= and id= that pair them (not data-for, aria-describedby ...).
var (
	labelableOpenRE = regexp.MustCompile(`(?is)<(input|select|textarea)\b([^>]*)>`)
	labelForRE      = regexp.MustCompile(`(?i)(?:^|\s)for\s*=\s*"([^"]*)"`)
	labelIDRE       = regexp.MustCompile(`(?i)(?:^|\s)id\s*=\s*"([^"]*)"`)
)

type pressTarget struct {
	tag     string
	classes string
}

// pressTargetRE matches the opening tag of anything a person can press. It reads
// the whole `<a`/`<button`/`<summary` family rather than a list of the ones in use today.
// <summary> joined in M12-49: the phone bar's More and the ledger's filter disclosure are
// pressed like a link, and More losing .bar-link was caught only by the byte goldens.
var pressTargetRE = regexp.MustCompile(`(?is)<(a|button|summary)\b([^>]*)>`)

func pressTargetsOf(body string) []pressTarget {
	var out []pressTarget
	for _, m := range pressTargetRE.FindAllStringSubmatch(body, -1) {
		classes := ""
		if c := attrValueRE("class").FindStringSubmatch(m[2]); len(c) == 2 {
			classes = c[1]
		}
		out = append(out, pressTarget{tag: strings.ToLower(m[1]), classes: classes})
	}
	return out
}

type tabLink struct {
	href    string
	current bool
}

// tabLinksOf reads the tab bar's links. It asks TWO independent questions about
// "current" -- the class and aria-current -- and requires both, because the brand
// rule is that status is never carried by colour alone: a tab bar that highlighted
// in green without saying so is invisible to a screen reader and would otherwise
// pass.
func tabLinksOf(body string) []tabLink {
	var out []tabLink
	for _, m := range pressTargetRE.FindAllStringSubmatch(body, -1) {
		if strings.ToLower(m[1]) != "a" {
			continue
		}
		attrs := m[2]
		classes := ""
		if c := attrValueRE("class").FindStringSubmatch(attrs); len(c) == 2 {
			classes = c[1]
		}
		fields := strings.Fields(classes)
		isTab, isCurrent := false, false
		for _, f := range fields {
			switch f {
			case "tab-link":
				isTab = true
			case "tab-link--current":
				isCurrent = true
			}
		}
		if !isTab {
			continue
		}
		href := ""
		if h := attrValueRE("href").FindStringSubmatch(attrs); len(h) == 2 {
			href = h[1]
		}
		aria := attrValueRE("aria-current").FindStringSubmatch(attrs) != nil
		out = append(out, tabLink{href: href, current: isCurrent && aria})
	}
	return out
}

// offPaletteColours returns every off-brand colour token in text, both flavours.
func offPaletteColours(text string) []string {
	out := offPaletteColour.FindAllString(text, -1)
	return append(out, arbitraryColour.FindAllString(text, -1)...)
}

// remOrPxToPixels reads a CSS length in rem or px. 1rem is 16px, which is the
// browser default this product does not override.
func remOrPxToPixels(v string) (float64, bool) {
	switch {
	case strings.HasSuffix(v, "rem"):
		n, err := strconv.ParseFloat(strings.TrimSuffix(v, "rem"), 64)
		return n * 16, err == nil
	case strings.HasSuffix(v, "px"):
		n, err := strconv.ParseFloat(strings.TrimSuffix(v, "px"), 64)
		return n, err == nil
	}
	return 0, false
}

// htmlText is what a Go string looks like after templ has escaped it into the
// page. Comparing against the raw string would silently stop matching the day a
// blurb acquires an apostrophe.
var htmlEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&#34;", "'", "&#39;")

func htmlText(s string) string { return htmlEscaper.Replace(s) }

// The identities panelBrowser's session resolves to. Package-level so every test
// in this file drives ONE admin -- the per-session budget is keyed on the session
// id, and a fresh uuid per test would quietly hand each one its own 300.
var (
	panelTestAdmin   = uuid.MustParse("9f1c0a2e-0000-4000-8000-000000000001")
	panelTestTenant  = uuid.MustParse("9f1c0a2e-0000-4000-8000-000000000002")
	panelTestSession = uuid.MustParse("9f1c0a2e-0000-4000-8000-000000000003")
	// panelTestLocation is the venue the employees section's fakes place people at
	// (M6-05 phase B). It is fixed for the same reason the three above are: a fresh
	// uuid per test would make "the form pre-selects where they already work"
	// unassertable.
	panelTestLocation = uuid.MustParse("9f1c0a2e-0000-4000-8000-000000000004")
	// panelTestEmployee is the person fakeStaff.Add answers with (M6-13). Fixed for
	// the same reason: the redirect after a successful add carries this id as
	// ?manage=, and asserting that the new person's action card is the one that opens
	// needs a value the test can name.
	panelTestEmployee = uuid.MustParse("9f1c0a2e-0000-4000-8000-000000000005")
)

// --- the contrast net -----------------------------------------------------
//
// 🔴 THIS IS THE FIRST TEST IN THE PRODUCT THAT COMPUTES A CONTRAST RATIO, and it
// exists because M6-02 measured that the numbers were only ever in PROSE.
// result_test.go carries "1.52:1", "2.62:1", "5.70:1" in comments and failure
// messages, and input.css carries a paragraph of them — but nothing recomputed any
// of it, so .docket-label sat at 3.13:1 against AA's 4.5:1 from the M0 scaffold
// until 2026-08-04 and no test noticed. A number in a comment is a claim; this
// file's whole discipline is that a claim nobody re-derives is a claim that rots.
//
// 🔴 IT READS SOURCES, NOT THE COMPILED STYLESHEET. The two TestCompiledCSS_* tests
// in result_test.go and TestPanelScreens_TouchTargetClassesReserve44px read
// web/static/css/app.css, which is gitignored: CI builds it before `make check`
// (.github/workflows/ci.yml, "Build the stylesheet (make css)"), and a local run
// without a prior `make css` SKIPs them -- a skip is not a pass. input.css and
// tailwind.config.js are both committed, so this test needs no build step. (Until
// M10 WL-5 this paragraph said those three always skip in CI and that this was the
// only accessibility net CI executes; the CI step added on 2026-08-15 made both
// sentences false.)

// docketLabelGrounds are the light surfaces a .docket-label can be rendered on.
//
// ⚠️ IT DELIBERATELY CARRIES NO CALL-SITE COUNTS, and that is a correction. The
// first version of this map said "10 of the 12 call sites (… tour …)" and "the 2
// sign-in form labels" — and BOTH numbers were wrong within the same round that
// wrote them: this task itself added a third porcelain call site (the panel
// header), and "tour" is not a file at all, the tour lives inside activate.templ,
// so it was double-counting activate. A hand-written count in a comment is exactly
// the thing this file exists to argue against.
//
// WHAT IS DERIVED, EXACTLY, because the sentence that used to sit here promised
// more than the code delivered — it said "the derived count lives in
// TestBrand_DocketLabelClearsAAOnEveryGroundItSitsOn, which reports it on failure"
// and that test counted nothing at all. It does now: docketLabelCallSites scans the
// templates, the AA test refuses to run when the count is zero, and the count is
// printed in the failure message.
//
// ⚠️ WHAT IS STILL NOT DERIVED: which GROUND each call site sits on. That needs the
// enclosing element, and nothing here parses HTML (the templates are read as text).
// So the map below is a list of surfaces a label MAY sit on, checked against the
// tone; it is not evidence that each surface has a call site or that each call site
// is on a listed surface.
//
// IT IS AN ALLOWLIST THAT MUST SHRINK, the namedAlertPreemptors shape: a ground
// listed here is one the label's tone HAS to clear AA on, so removing an entry is
// the only way to make the rule weaker and that is an edit somebody has to defend.
// Adding one is free and safe — it can only make the test stricter.
var docketLabelGrounds = map[string]string{
	"paper":     "the ground of .docket and components.Card",
	"porcelain": "the page ground itself, behind both shells — form labels and the panel's phone top bar sit directly on it",
	// Neither Notice tone carries a docket-label today. They are listed anyway
	// because they are light SURFACES a label could legitimately land on, and
	// including them costs nothing: the tone clears AA on all four.
	"green-lite": "components.Notice(ToneOK) — listed so a label could be added there without a surprise",
	// M6-04 gave saffron-lite two more callers: .tally--queued (a docket footnote)
	// and .tab-count (the navigation's pending badge; solid saffron since the
	// 2026-10-20 shell, so it no longer sits on this ground). It is still a light SURFACE a
	// docket-label could land on, so it stays here rather than moving.
	"saffron-lite": "components.Notice(ToneWarn) and .tally--queued — light surfaces a label could land on",
}

// nonSurfaceGrounds are the palette colours used as a background that a
// .docket-label never sits on, each with the reason. Same rule: it must shrink.
//
// This is the half that makes the ground list DERIVED rather than curated. The
// test below reads every bg-<palette-token> actually used in the product and
// demands that each one appears in one map or the other — so introducing a new
// surface colour forces a decision (is a label allowed here?) instead of silently
// creating a ground nobody checked.
var nonSurfaceGrounds = map[string]string{
	// M10 WL-5: .tap-button no longer names this token -- its fill is the tenant
	// accent's slot, tappa-green by default through --brand-accent (input.css) -- so
	// the reason no longer names it. The sign-in brand panel's logo dot was missing
	// from the reason before WL-5 and is added with it.
	"tappa-green": "the primary button (its label is text-paper) and the round logo dot on the sign-in screen's ink brand panel; today (M10 WL-5) no docket-label is placed on either, which no test pins",
	// ⚠️ ink IS NO LONGER "inside .stamp only", and the reason is corrected here
	// rather than left saying something that stopped being true — the same
	// correction tomato and line already carry below. The 2026-09-14 sign-in
	// redesign made bg-ink a real, full-height SURFACE (pages/admin.templ's brand
	// panel). The CLASSIFICATION is unchanged and still correct: no docket-label
	// sits on it.
	//
	// saffron's reason briefly said "and the sign-in screen's founding-offer badge"
	// — that badge was removed the same day at the user's request, so the sentence
	// is back to the one ground saffron actually has.
	// M10 OP-8 adds a third: the operator chrome's band (.op-bar, web/templates/operatorpages),
	// which carries the lockup and the sign-out control in paper and saffron -- no
	// docket-label sits on it either (the tenant banner under it is saffron-lite).
	"ink":     "stamp--training's 10% tint, the sign-in screen's brand panel and the operator band; no docket-label sits on any of them",
	"saffron": "stamp--flagged's 10% tint and .tab-count, the navigation's pending badge (solid, ink text 6.2:1, since the 2026-10-20 shell); no docket-label sits on either",
	// ⚠️ NO LONGER "inside .stamp only": M6-04 added .tally--rejected, which uses
	// bg-tomato/10 in a docket footnote. The CLASSIFICATION is unchanged and still
	// correct (no docket-label sits on either), but the reason had to be re-measured
	// rather than left saying something that stopped being true.
	"tomato": "stamp--rejected's and .tally--rejected's 10% tints; no docket-label sits on either",
	// ⚠️ THE SAME CORRECTION, ONE ENTRY LATER, AND IT WAS ALREADY DUE WHEN M6-04 MADE
	// THE ONE ABOVE. "inside .stamp only" was false at that point: .tally--manual
	// (bg-line/10) had been rendering in a docket footnote since M6-03
	// (components/docket.templ, "Entered by a manager"). The sweep fixed the tomato
	// twin and left this one, which is the shape this repository keeps paying for --
	// a fix that corrects its own instance and not its own class. M6-05 adds a third
	// caller, .tally--deactivated. The CLASSIFICATION was never wrong: no
	// docket-label sits on any of them, so this ground stays off the contrast
	// surface. Only the reason was stale.
	"line": "stamp--ignored's, .tally--manual's and .tally--deactivated's 10% tints; no docket-label sits on any of them",
}

// aaSmallText is WCAG 2.1 AA for text below 18pt (or 14pt bold). .docket-label is
// 10px, so this is the threshold that applies to it — 3:1 is the LARGE-text figure
// and does not.
const aaSmallText = 4.5

// TestBrand_DocketLabelClearsAAOnEveryGroundItSitsOn recomputes, from the two
// committed sources, the arithmetic input.css claims in a comment.
func TestBrand_DocketLabelClearsAAOnEveryGroundItSitsOn(t *testing.T) {
	palette := brandPalette(t)
	token, alpha := docketLabelTone(t)

	fg, ok := palette[token]
	if !ok {
		t.Fatalf(".docket-label is coloured with %q, which is not a palette token", token)
	}
	if len(docketLabelGrounds) == 0 {
		t.Fatal("no grounds to check; this test would pass over anything")
	}
	// Anti-vacuity of the other kind: a tone can be perfect on every ground and
	// still guard nothing, if the class has stopped being used. Derived, never
	// hand-written — the comment on docketLabelGrounds explains what that cost.
	sites := docketLabelCallSites(t)
	if sites.Total == 0 {
		t.Fatal("nothing in the templates carries the docket-label class, so this test " +
			"is guarding a class the product no longer renders. Either the class was " +
			"renamed — in which case this test must follow it — or the motif is gone.")
	}
	for ground, why := range docketLabelGrounds {
		bg, ok := palette[ground]
		if !ok {
			t.Errorf("ground %q is not a palette token (%s)", ground, why)
			continue
		}
		got := contrastRatio(composite(fg, alpha, bg), bg)
		if got < aaSmallText {
			t.Errorf(".docket-label is text-%s/%d on %s => %.2f:1, want at least %.2f:1.\n"+
				"That ground is: %s\n"+
				"Derived call sites carrying the class: %d (%s)\n"+
				"This is the defect the class shipped with from M0 until 2026-08-04 "+
				"(/50 measured 3.13:1 on porcelain). /60 does NOT fix it (4.18:1); /70 does.",
				token, int(alpha*100), ground, got, aaSmallText, why,
				sites.Total, strings.Join(sites.ByFile, ", "))
		}
	}
}

// TestBrand_EveryInkToneClearsAA is the WIDENED net, and the reason it exists is
// that the narrow one was not enough — measured, in this task, twice.
//
// Round 2 fixed .docket-label and guarded exactly that one class. An audit then
// found SIX more sub-AA tones already shipped, one of which (the "punchless"
// wordmark at text-ink/40, 2.38:1) renders on EVERY screen in the product — and
// this task had just increased its render count by adding four panel screens. A
// net that protects one class while six of its siblings are unguarded is a net
// that will watch the same defect come back somewhere else.
//
// 🔴 IT CHECKS EVERY TRANSLUCENT INK TONE AGAINST THE DARKEST LIGHT GROUND IN USE,
// rather than pairing each occurrence with the surface it actually sits on. Pairing
// would need to resolve which element ENCLOSES each label, and nothing here parses
// HTML — the templates are read as text (result_test.go made the same choice and
// says so). The conservative substitute is exact enough to be worth having, and
// the arithmetic says why: on Tailwind's standard opacity scale ink/60 fails on
// every light ground in the palette (4.11-4.36) and ink/70 passes on every one.
//
// ⚠️ "EVERY LIGHT GROUND" IS MORE THAN THE FOUR OPAQUE TOKENS, AND THIS COMMENT USED TO
// SAY IT WAS NOT. It printed ink/70's range as 5.58-6.05 with green-lite as the
// darkest ground. The product also paints translucent TINTS that carry text — the
// roll's worked cells and the switched-on rule switch sit on bg-tappa-green/15 over
// porcelain, a ground darker than green-lite, where ink/70 is 5.09:1, not 5.58.
// darkestGroundUnderInk therefore composites every text-bearing tint in use over
// every opaque light ground in use and takes the darkest result. That pairing is
// conservative in the same way as above (a tint over green-lite is a combination
// nothing draws today): the bound it computes is tappa-green/15 over green-lite,
// where ink/70 is 4.98:1. Still AA, with 10% margin rather than 24%.
//
// AND opacity-* FADES TEXT THE SAME WAY A TONE DOES, which this test used to ignore:
// opacity-70 on .field-help (already text-ink/70) paints ink at 49% and stayed green
// here. inkTonesUnderOpacity folds every opacity-N into the tone of the list it sits
// in (its own text-ink tone x N%) and adds the result to the tones checked below; a
// list that fades text it does not colour itself must be named in opacityInheritors.
//
// ⚠️ THE PRICE OF THAT SHORTCUT, MEASURED RATHER THAN HAND-WAVED: the ground choice
// changes the AA verdict at exactly three opacities — /61, /62 and /63, where paper
// clears 4.5:1 and green-lite does not. NONE of them is on Tailwind's standard
// scale, so no ordinary edit can land in the gap. A mutation confirms the cost is
// real and bounded: swapping the derivation to pick the LIGHTEST ground instead of
// the darkest leaves this test green, i.e. it is an EQUIVALENT MUTANT today. That
// is written down as a known hole rather than left for an audit to find.
//
// WHAT IT DOES NOT COVER, so nobody reads more into a green run than is there:
// opaque tokens on coloured grounds. text-paper on bg-tappa-green is the only one
// in the product (7.73:1, measured by hand this round) and no test recomputes it,
// because "which ground is this text on" is the question above that text-reading
// cannot answer. The ink tones are where all seven real defects were.
func TestBrand_EveryInkToneClearsAA(t *testing.T) {
	palette := brandPalette(t)
	ground, groundName := darkestGroundUnderInk(t, palette)
	ink := palette["ink"]

	tones, occurrences := inkTonesInUse(t)
	// 🔴 THE GATE COUNTS OCCURRENCES, NOT DISTINCT TONES, and the difference is a
	// false alarm this test used to produce. It gated on "fewer than 2 distinct
	// tones" while the message said "there are dozens" — dozens of OCCURRENCES, of
	// which there are two distinct values. Normalising every ink/85 to ink/70 is a
	// legitimate simplification (both clear AA) and it left ONE distinct tone, so a
	// correct edit was told the scan was "reading the wrong files". The magnitude
	// that actually detects a broken scan is how much it found, not how varied it
	// was: one tone painted everywhere is a fine product, zero is a broken reader.
	if occurrences < 5 {
		t.Fatalf("found %d ink-tone occurrence(s) across %d distinct tone(s); this product "+
			"paints translucent ink on nearly every screen, so a number this low means "+
			"the scan is reading the wrong files and would pass over anything.\n"+
			"(A LOW COUNT OF DISTINCT TONES IS NOT A PROBLEM — one tone used everywhere "+
			"is a simplification, not a fault. Only a low count of OCCURRENCES is.)",
			occurrences, len(tones))
	}
	for tone, where := range inkTonesUnderOpacity(t) {
		tones[tone] = append(tones[tone], where...)
	}
	worst70 := contrastRatio(composite(ink, 0.70, ground), ground)
	t.Logf("darkest ground under ink: %s; ink/70 there is %.2f:1; %d distinct tone(s)", groundName, worst70, len(tones))
	for tone, where := range tones {
		got := contrastRatio(composite(ink, float64(tone)/100, ground), ground)
		if got < aaSmallText {
			sort.Strings(where)
			t.Errorf("text-ink/%d on %s => %.2f:1, want at least %.2f:1.\n"+
				"Used at: %s\n"+
				"The smallest standard step that clears AA on every light ground in this "+
				"palette is /70 (%.2f:1 on this ground). /60 does NOT — it was "+
				"measured and rejected on 2026-08-04, when six tones like this one were "+
				"already shipped and one of them rendered on every screen. A tone that "+
				"comes from opacity-* is the list's own ink tone times the opacity.",
				tone, groundName, got, aaSmallText, strings.Join(where, ", "), worst70)
		}
	}
}

// TestBrand_ProseNamesTheGroundTheMeasurementDERIVES closes the class this whole
// task kept producing, rather than the individual case.
//
// 🔴 THE DEFECT IT EXISTS FOR WAS SHIPPED BY THE ROUND THAT FIXED THE TONES. That
// round derived the binding ground correctly in code (green-lite) and wrote the
// WRONG one into input.css (porcelain) — in the same uncommitted change, two files
// apart, with the CSS comment's own printed table contradicting its own sentence
// two lines below it. Every tone VALUE was pinned by a test; WHICH GROUND IS
// BINDING was pinned by nothing, so the wrong claim was free to sit in the file a
// human actually reads before choosing the next tone.
//
// A comment cannot be made correct by review alone — this task reviewed it three
// times and it survived. So the sentence is given a machine-readable form and this
// test compares it against the derivation. The prose and the arithmetic can no
// longer disagree silently: they disagree in red.
func TestBrand_ProseNamesTheGroundTheMeasurementDERIVES(t *testing.T) {
	palette := brandPalette(t)
	_, derived := darkestLightGroundInUse(t, palette)

	raw, err := os.ReadFile(filepath.Join("..", "..", "web", "static", "css", "input.css"))
	if err != nil {
		t.Fatalf("reading input.css: %v", err)
	}
	// 🔴 FindAll, NOT Find, AND THE COUNT IS CHECKED. With FindStringSubmatch this
	// test read only the FIRST marker, so a second, CONTRADICTING "BINDING GROUND:"
	// line could be added below it and the suite stayed green — measured. A file
	// carrying two different answers in the place a human reads is exactly the
	// silent disagreement this test exists to make impossible, so "exactly one" is
	// part of the claim rather than an implementation detail.
	all := bindingGroundRE.FindAllStringSubmatch(string(raw), -1)
	if len(all) > 1 {
		var named []string
		for _, m := range all {
			named = append(named, m[1])
		}
		t.Fatalf("input.css names the binding ground %d times (%s). Exactly one line may "+
			"name it: two of them can disagree, and a reader has no way to know which "+
			"one the arithmetic actually used.", len(all), strings.Join(named, ", "))
	}
	m := bindingGroundRE.FindStringSubmatch(string(raw))
	if m == nil {
		t.Fatalf("input.css names no binding ground.\n"+
			"It must carry a line reading %q so the sentence a human reads can be "+
			"checked against the ground this test derives (%s). Removing the line is "+
			"not a way to make this pass — it is how the claim went unchecked before.",
			"BINDING GROUND: <token>", derived)
	}
	if got := m[1]; got != derived {
		t.Errorf("input.css says the binding ground is %q; the palette says it is %q.\n"+
			"The derivation wins — it compares relative luminance across the light "+
			"grounds actually in use, and a DARKER ground gives dark text LESS "+
			"contrast. Fix the comment, and fix any margin figure computed from the "+
			"wrong ground with it.", got, derived)
	}
}

// TestBrand_EveryBackgroundInUseIsClassified is what keeps the ground list honest.
// It derives the backgrounds from the product and requires each to be classified.
func TestBrand_EveryBackgroundInUseIsClassified(t *testing.T) {
	palette := brandPalette(t)
	inUse := backgroundTokensInUse(t, palette)
	if len(inUse) < 3 {
		t.Fatalf("found %d background token(s) in the whole product; it has more than "+
			"that and this scan is reading the wrong files", len(inUse))
	}
	for token := range inUse {
		_, surface := docketLabelGrounds[token]
		_, other := nonSurfaceGrounds[token]
		switch {
		case surface && other:
			t.Errorf("bg-%s is classified BOTH as a docket-label ground and as a "+
				"non-surface; it cannot be both", token)
		case !surface && !other:
			t.Errorf("bg-%s is used as a background somewhere in the product and is in "+
				"neither docketLabelGrounds nor nonSurfaceGrounds.\n"+
				"Decide which it is. If a .docket-label can sit on it, add it to "+
				"docketLabelGrounds and the AA test above will hold the tone to it; if "+
				"it cannot, say why in nonSurfaceGrounds.", token)
		}
	}
}

// TestBrandContrast_MathIsNotVacuous is the negative control for the arithmetic
// itself. Without it, a contrastRatio that always returned 21 would leave the test
// above green over an unreadable product.
func TestBrandContrast_MathIsNotVacuous(t *testing.T) {
	white, black := [3]float64{255, 255, 255}, [3]float64{0, 0, 0}
	if got := contrastRatio(black, white); got < 20.9 || got > 21.1 {
		t.Errorf("black on white = %.2f:1, want 21:1 — the formula is wrong", got)
	}
	if got := contrastRatio(white, white); got < 0.99 || got > 1.01 {
		t.Errorf("white on white = %.2f:1, want 1:1", got)
	}

	palette := brandPalette(t)
	ink, paper, porcelain := palette["ink"], palette["paper"], palette["porcelain"]

	// The HISTORICAL failure, recomputed. If this ever clears AA, the formula has
	// drifted and the test above is no longer measuring anything.
	for _, tc := range []struct {
		name  string
		alpha float64
		bg    [3]float64
		want  float64
	}{
		{"the shipped-until-2026-08-04 /50 on paper", 0.50, paper, 3.23},
		{"the shipped-until-2026-08-04 /50 on porcelain", 0.50, porcelain, 3.13},
		{"the rejected /60 on porcelain", 0.60, porcelain, 4.18},
		{"the chosen /70 on porcelain", 0.70, porcelain, 5.70},
	} {
		got := contrastRatio(composite(ink, tc.alpha, tc.bg), tc.bg)
		if got < tc.want-0.02 || got > tc.want+0.02 {
			t.Errorf("%s: recomputed %.2f:1, but this task measured %.2f:1", tc.name, got, tc.want)
		}
		belowAA := got < aaSmallText
		wantBelow := tc.want < aaSmallText
		if belowAA != wantBelow {
			t.Errorf("%s: below AA = %v, want %v", tc.name, belowAA, wantBelow)
		}
	}

	// And the parser: it must read the tone out of the real file, not default to
	// something that happens to pass.
	token, alpha := docketLabelTone(t)
	if token != "ink" {
		t.Errorf(".docket-label tone token = %q, want ink", token)
	}
	if alpha <= 0 || alpha > 1 {
		t.Errorf(".docket-label alpha = %v, which is not an opacity", alpha)
	}
}

// --- contrast helpers -----------------------------------------------------

// inkTonesInUse returns every translucent ink tone the product paints, mapped to
// the files it appears in, AND the total number of occurrences.
//
// TWO MAGNITUDES, RETURNED SEPARATELY, because they answer different questions and
// conflating them produced a false alarm: the map's length is how VARIED the tones
// are (a design fact, and one is fine), the count is how MUCH was found (the only
// one that can reveal a broken scan). The caller gates on the second.
//
// Class attributes and Go-built class lists in the templates, @apply lists in
// input.css, comments excluded on both sides — a tone merely NAMED in prose is not
// a tone the product paints.
func inkTonesInUse(t *testing.T) (map[int][]string, int) {
	t.Helper()
	out := map[int][]string{}
	total := 0
	add := func(where, s string) {
		for _, m := range inkToneRE.FindAllStringSubmatch(s, -1) {
			pct, err := strconv.Atoi(m[1])
			if err != nil || pct <= 0 || pct > 100 {
				t.Errorf("%s: unreadable ink opacity %q", where, m[1])
				continue
			}
			total++
			if !slices.Contains(out[pct], where) {
				out[pct] = append(out[pct], where)
			}
		}
	}
	for path, text := range brandSources(t) {
		where := filepath.Base(path)
		if strings.HasSuffix(path, ".css") {
			code := cssCommentRE.ReplaceAllString(text, " ")
			for _, m := range applyOnly.FindAllStringSubmatch(code, -1) {
				add(where, m[1])
			}
			continue
		}
		for _, list := range classListsIn(text) {
			add(where, list)
		}
	}
	return out, total
}

// classUse is a count and its breakdown, together.
//
// 🔴 IT IS A STRUCT BECAUSE A BARE SLICE CAUSED THE FIFTH COUNTING ERROR IN THIS
// TASK. docketLabelCallSites used to return one entry PER FILE, and the caller
// printed len() under the label "Derived call sites" — so a product with 12 call
// sites across 5 files reported "5", with a breakdown on the SAME LINE that added
// up to 12. The label named one magnitude and the number measured another, which is
// the same defect as the two-denominator headroom that blocked the round before.
// Total and breakdown now travel together and cannot drift apart.
type classUse struct {
	// Total is the number of OCCURRENCES — the magnitude every caller labels.
	Total int
	// ByFile is "file xN", sorted, for the human reading a failure.
	ByFile []string
}

// docketLabelCallSites returns how many places apply the class, and where.
//
// It reads class attributes AND the class lists Go builds inside a .templ file
// (components.noticeClass is the live example). Reading only class="…" was a real
// blind spot — backgroundTokensInUse already scanned both and these did not, and
// nothing said so. A mention in PROSE is still not a call site: only literals whose
// every token looks like a class are considered.
func docketLabelCallSites(t *testing.T) classUse {
	t.Helper()
	var use classUse
	for path, text := range brandSources(t) {
		if strings.HasSuffix(path, ".css") {
			continue // where the class is DEFINED, not where it is used
		}
		n := 0
		for _, list := range classListsIn(text) {
			if slices.Contains(strings.Fields(list), "docket-label") {
				n++
			}
		}
		if n > 0 {
			use.Total += n
			use.ByFile = append(use.ByFile, fmt.Sprintf("%s x%d", filepath.Base(path), n))
		}
	}
	sort.Strings(use.ByFile)
	return use
}

// classListsIn yields every string in text that is used as a class list: the value
// of a class="…" attribute, plus Go string literals whose tokens all look like
// classes (noticeClass returns three of those).
//
// The literal arm is deliberately narrow. A sentence in a comment is not a class
// list, and admitting one would inflate every count built on this — which is
// exactly the failure this helper was introduced to stop repeating.
func classListsIn(text string) []string {
	var out []string
	for _, m := range classAttrOnly.FindAllStringSubmatch(text, -1) {
		out = append(out, m[1])
	}
	// 🔴 THE ATTRIBUTES ARE REMOVED BEFORE THE LITERAL SCAN, and skipping this step
	// DOUBLED every count — measured, by the mutation written to check this very
	// function. `class="docket-label"` in a .templ file is also a quoted string in
	// the raw text, so both arms matched the same markup and 12 call sites reported
	// as 24. The literal arm exists only for lists Go BUILDS; anything already read
	// as an attribute must not be seen twice.
	rest := classAttrOnly.ReplaceAllString(text, "")
	for _, m := range goStringLiteralRE.FindAllStringSubmatch(rest, -1) {
		fields := strings.Fields(m[1])
		if len(fields) == 0 {
			continue
		}
		classy := true
		for _, f := range fields {
			if !classTokenRE.MatchString(f) {
				classy = false
				break
			}
		}
		if classy {
			out = append(out, m[1])
		}
	}
	return out
}

// darkestLightGroundInUse picks the surface that gives dark text the LEAST
// contrast, from the light grounds that are actually used.
//
// IT IS DERIVED RATHER THAN NAMED, and the derivation caught something a hand-
// written constant would not have: the binding ground is NOT porcelain, which is
// what two rounds of this task assumed because it is the page ground. It is
// green-lite (relative luminance 0.8229 against porcelain's 0.8627) — the ToneOK
// notice. Nothing in the product had ever compared them.
func darkestLightGroundInUse(t *testing.T, palette map[string][3]float64) ([3]float64, string) {
	t.Helper()
	inUse := backgroundTokensInUse(t, palette)
	worst, worstName, found := [3]float64{}, "", false
	for name := range docketLabelGrounds {
		if !inUse[name] {
			continue
		}
		c, ok := palette[name]
		if !ok {
			continue
		}
		if !found || relativeLuminance(c) < relativeLuminance(worst) {
			worst, worstName, found = c, name, true
		}
	}
	if !found {
		t.Fatal("no light ground from docketLabelGrounds is actually used as a background; " +
			"every ratio computed from this would be meaningless")
	}
	return worst, worstName
}

// nonTextTints are the translucent backgrounds in use that carry no text, each with
// the reason. darkestGroundUnderInk skips them; every other tint is a ground a tone
// must clear AA on. The rule is the nonSurfaceGrounds one: the map must shrink, and an
// entry the product no longer paints is an error, so a reason cannot outlive its tint.
var nonTextTints = map[string]string{
	"ink/40":         "the scrim behind the open More menu (.bar-more) and the plaque-wait phone's notch; neither holds text",
	"ink/50":         "the plate's two rivets (.plate) and the sign-in drawing's phone notch (admin.templ); empty shapes",
	"ink/60":         "the dim behind the wizard's open terms sheet (.terms-sheet); every word is on the paper card",
	"ink/70":         "the phone notch in the transactions and sign-in drawings; empty, aria-hidden",
	"tappa-green/50": "the network-only part of the evidence bar and its legend swatch (anomalies.templ mixTone); empty, the word is beside it",
}

// tintRE is a translucent background: bg-<token>/<n>.
var tintRE = regexp.MustCompile(`\bbg-([a-z][a-z-]*)/(\d{1,3})\b`)

// darkestGroundUnderInk is darkestLightGroundInUse widened to the tints: every
// text-bearing bg-<token>/<n> in use, composited over every opaque light ground in
// use, and the opaque grounds themselves. It returns the one with the lowest
// luminance, which is the ground that gives a dark tone the least contrast.
func darkestGroundUnderInk(t *testing.T, palette map[string][3]float64) ([3]float64, string) {
	t.Helper()
	worst, worstName := darkestLightGroundInUse(t, palette)
	inUse := backgroundTokensInUse(t, palette)
	var bases []string
	for name := range docketLabelGrounds {
		if _, ok := palette[name]; ok && inUse[name] {
			bases = append(bases, name)
		}
	}
	sort.Strings(bases)
	tints := map[string]bool{}
	for path, text := range brandSources(t) {
		var lists []string
		if strings.HasSuffix(path, ".css") {
			for _, m := range applyOnly.FindAllStringSubmatch(cssCommentRE.ReplaceAllString(text, " "), -1) {
				lists = append(lists, m[1])
			}
		} else {
			lists = classListsIn(text)
		}
		for _, list := range lists {
			for _, m := range tintRE.FindAllStringSubmatch(list, -1) {
				if _, ok := palette[m[1]]; ok {
					tints[m[1]+"/"+m[2]] = true
				}
			}
		}
	}
	for tint := range nonTextTints {
		if !tints[tint] {
			t.Errorf("nonTextTints names bg-%s, which nothing paints any more; remove the entry", tint)
		}
	}
	if len(tints) <= len(nonTextTints) {
		t.Fatalf("found %d tint(s) in use, no more than the %d listed as carrying no text; "+
			"the product paints text on a dozen tints, so this scan is reading nothing",
			len(tints), len(nonTextTints))
	}
	for tint := range tints {
		if _, skip := nonTextTints[tint]; skip {
			continue
		}
		token, n, _ := strings.Cut(tint, "/")
		pct, err := strconv.Atoi(n)
		if err != nil || pct <= 0 || pct > 100 {
			t.Errorf("unreadable tint bg-%s", tint)
			continue
		}
		for _, base := range bases {
			c := composite(palette[token], float64(pct)/100, palette[base])
			if relativeLuminance(c) < relativeLuminance(worst) {
				worst, worstName = c, "bg-"+tint+" over "+base
			}
		}
	}
	return worst, worstName
}

// opacityInheritors are the class lists that fade text with opacity-* but give it no
// ink colour of their own, so the tone they fade is the parent's and this text scan
// cannot see it. Each names the parent and the ratio measured. An unlisted one is an
// error; an entry that no longer matches anything is an error too.
var opacityInheritors = map[string]string{
	".chip-count": "inside .chip-link only: off, the text is solid text-ink (ink at 80% = 8.54:1 on paper, " +
		"7.90:1 on porcelain); on, it is text-paper on bg-ink (paper at 80% on ink = 10.72:1)",
}

var (
	// opacityRE is opacity-<anything>, bare or behind variants; bg-opacity-* and
	// text-opacity-* are excluded by requiring a space, a colon or the start before it.
	opacityRE = regexp.MustCompile(`(?:^|[\s:])opacity-(\S+)`)
	// cssRuleRE is an innermost CSS rule: its selector and its body.
	cssRuleRE = regexp.MustCompile(`([^{}]+)\{([^{}]*)\}`)
)

// inkTonesUnderOpacity is the ink tone every opacity-N in the product actually paints:
// the list's own text-ink tone (its lowest, if it has several; solid text-ink is 100)
// times N%, rounded down. opacity-0 hides the text and is skipped. It reads the same
// class lists as inkTonesInUse, with CSS read rule by rule so a list that has no ink of
// its own can be named by its selector in opacityInheritors.
func inkTonesUnderOpacity(t *testing.T) map[int][]string {
	t.Helper()
	out := map[int][]string{}
	seen := map[string]bool{}
	visit := func(key, list string) {
		ops := opacityRE.FindAllStringSubmatch(list, -1)
		if len(ops) == 0 {
			return
		}
		own := 0
		for _, f := range strings.Fields(list) {
			if i := strings.LastIndex(f, ":"); i >= 0 {
				f = f[i+1:]
			}
			tone := 0
			switch {
			case f == "text-ink":
				tone = 100
			case strings.HasPrefix(f, "text-ink/"):
				v, err := strconv.Atoi(strings.TrimPrefix(f, "text-ink/"))
				if err != nil || v <= 0 || v > 100 {
					t.Errorf("%s: unreadable ink tone %q", key, f)
					continue
				}
				tone = v
			default:
				continue
			}
			if own == 0 || tone < own {
				own = tone
			}
		}
		for _, op := range ops {
			n, err := strconv.Atoi(op[1])
			if err != nil || n < 0 || n > 100 {
				t.Errorf("%s: opacity-%s is not a standard step this test can fold into a tone", key, op[1])
				continue
			}
			if n == 0 {
				continue
			}
			if own == 0 {
				if _, ok := opacityInheritors[key]; !ok {
					t.Errorf("%s fades text with opacity-%d but paints no ink tone of its own, so the "+
						"tone it fades is the parent's and this scan cannot see it. Give it its own "+
						"text-ink tone, or name it in opacityInheritors with the parent and the "+
						"ratio measured.", key, n)
				}
				seen[key] = true
				continue
			}
			eff := own * n / 100
			out[eff] = append(out[eff], fmt.Sprintf("%s (text-ink/%d x opacity-%d)", key, own, n))
		}
	}
	for path, text := range brandSources(t) {
		if strings.HasSuffix(path, ".css") {
			code := cssCommentRE.ReplaceAllString(text, " ")
			for _, rule := range cssRuleRE.FindAllStringSubmatch(code, -1) {
				selector := strings.Join(strings.Fields(rule[1]), " ")
				for _, m := range applyOnly.FindAllStringSubmatch(rule[2], -1) {
					visit(selector, m[1])
				}
			}
			continue
		}
		for _, list := range classListsIn(text) {
			visit(filepath.Base(path)+": "+list, list)
		}
	}
	for key := range opacityInheritors {
		if !seen[key] {
			t.Errorf("opacityInheritors names %q, which fades no text any more; remove the entry", key)
		}
	}
	return out
}

// contrastRatio is WCAG 2.1's formula, on sRGB channels in 0..255.
func contrastRatio(fg, bg [3]float64) float64 {
	a, b := relativeLuminance(fg), relativeLuminance(bg)
	hi, lo := a, b
	if b > a {
		hi, lo = b, a
	}
	return (hi + 0.05) / (lo + 0.05)
}

func relativeLuminance(c [3]float64) float64 {
	lin := func(v float64) float64 {
		v /= 255
		if v <= 0.04045 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(c[0]) + 0.7152*lin(c[1]) + 0.0722*lin(c[2])
}

// composite flattens a translucent foreground onto an opaque ground, which is what
// a browser paints for text-<token>/<n>. Contrast must be computed on the RESULT:
// comparing the raw token against the ground would report the ratio of a colour
// nobody can see.
func composite(fg [3]float64, alpha float64, bg [3]float64) [3]float64 {
	var out [3]float64
	for i := range out {
		out[i] = alpha*fg[i] + (1-alpha)*bg[i]
	}
	return out
}

// --- source parsing -------------------------------------------------------

var (
	cssCommentRE = regexp.MustCompile(`(?s)/\*.*?\*/`)
	paletteRE    = regexp.MustCompile(`'?([a-z][a-z-]*)'?\s*:\s*'(#[0-9A-Fa-f]{6})'`)
	docketRuleRE = regexp.MustCompile(`(?s)\.docket-label\s*\{(.*?)\}`)
	inkToneRE    = regexp.MustCompile(`\btext-ink/(\d{1,3})\b`)
	// The pinned sentence in input.css. Deliberately a fixed marker rather than
	// prose matching: a sentence this test had to parse loosely would be a sentence
	// it could misread, and the point is that it cannot.
	bindingGroundRE = regexp.MustCompile(`BINDING GROUND:\s*([a-z][a-z-]*)`)
	// A double-quoted Go string literal on one line, and a token that could be a
	// Tailwind class. Together they are how a class list built in Go is recognised
	// without admitting prose.
	goStringLiteralRE = regexp.MustCompile(`"([^"\n]*)"`)
	classTokenRE      = regexp.MustCompile(`^[a-z0-9][a-z0-9:/\[\]._-]*$`)
	toneRE            = regexp.MustCompile(`\btext-([a-z][a-z-]*)/(\d{1,3})\b`)
	bgTokenRE         = regexp.MustCompile(`\bbg-([a-z][a-z-]*)(?:/\d{1,3})?\b`)
	classAttrOnly     = regexp.MustCompile(`class="([^"]*)"`)
	applyOnly         = regexp.MustCompile(`@apply([^;]*);`)
)

// brandPalette reads the nine tokens from tailwind.config.js, which is the single
// place the hexes are defined. Hard-coding them here would be a second
// representation of the palette — the failure class CLAUDE.md names, and the one
// that would let this test keep passing after somebody changed a brand colour.
func brandPalette(t *testing.T) map[string][3]float64 {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "tailwind.config.js"))
	if err != nil {
		t.Fatalf("reading tailwind.config.js: %v", err)
	}
	// 🔴 ONLY THE colors BLOCK (M17-16): the file also holds the HR labels' named exception (hrLabel, CLAUDE.md §9),
	// and those values are NOT the palette -- read as tokens here, they would widen every "is it on the palette"
	// check that ranges over this map (wizard_test.go's terms sheet, for one).
	text := string(raw)
	open := strings.Index(text, "colors: {")
	if open < 0 {
		t.Fatal("tailwind.config.js has no colors block")
	}
	text = text[open:]
	if end := strings.Index(text, "}"); end >= 0 {
		text = text[:end]
	}
	out := map[string][3]float64{}
	for _, m := range paletteRE.FindAllStringSubmatch(text, -1) {
		var c [3]float64
		for i := 0; i < 3; i++ {
			v, err := strconv.ParseUint(m[2][1+2*i:3+2*i], 16, 8)
			if err != nil {
				t.Fatalf("parsing %s: %v", m[2], err)
			}
			c[i] = float64(v)
		}
		out[m[1]] = c
	}
	if len(out) != 9 {
		t.Fatalf("read %d colour(s) from tailwind.config.js; the palette has nine, so "+
			"this parse is broken and every ratio below would be computed from nothing",
			len(out))
	}
	return out
}

// docketLabelTone reads the class's colour token and opacity out of input.css.
//
// COMMENTS ARE STRIPPED FIRST — DEFENSIVELY, AND IT IS NOT CURRENTLY LOAD-BEARING.
// An earlier version of this comment claimed it was, and a mutation measured that
// claim to be false: removing the strip left every test green, because the rule
// regexp looks for `.docket-label {` and today's comment block — which does contain
// the literal strings "text-ink/70" and "ink/50" — never spells that. So it is an
// EQUIVALENT MUTANT today and is written down as one rather than described as a
// protection the file does not currently need.
//
// It is kept because the prose above .docket-label is exactly the kind that grows,
// and one future sentence quoting the selector would make the parser read the tone
// out of the paragraph DESCRIBING the tone. Cheap insurance, honestly labelled.
func docketLabelTone(t *testing.T) (string, float64) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "web", "static", "css", "input.css"))
	if err != nil {
		t.Fatalf("reading input.css: %v", err)
	}
	code := cssCommentRE.ReplaceAllString(string(raw), " ")
	rule := docketRuleRE.FindStringSubmatch(code)
	if rule == nil {
		t.Fatal("no .docket-label rule in input.css — the class this test exists for is gone")
	}
	m := toneRE.FindStringSubmatch(rule[1])
	if m == nil {
		t.Fatalf(".docket-label declares no text-<token>/<opacity>: %q\n"+
			"If the tone became a solid token, this test needs to learn that shape "+
			"rather than be deleted.", strings.TrimSpace(rule[1]))
	}
	pct, err := strconv.Atoi(m[2])
	if err != nil || pct <= 0 || pct > 100 {
		t.Fatalf("unreadable opacity %q", m[2])
	}
	return m[1], float64(pct) / 100
}

// backgroundTokensInUse returns every palette colour used as a background, read
// from class attributes in the templates and @apply lists in input.css. Comments
// are excluded on both sides, so a colour merely NAMED in prose is not mistaken
// for a surface that exists.
func backgroundTokensInUse(t *testing.T, palette map[string][3]float64) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	collect := func(s string) {
		for _, m := range bgTokenRE.FindAllStringSubmatch(s, -1) {
			if _, ok := palette[m[1]]; ok {
				out[m[1]] = true
			}
		}
	}
	for path, text := range brandSources(t) {
		if strings.HasSuffix(path, ".css") {
			code := cssCommentRE.ReplaceAllString(text, " ")
			for _, m := range applyOnly.FindAllStringSubmatch(code, -1) {
				collect(m[1])
			}
			continue
		}
		for _, m := range classAttrOnly.FindAllStringSubmatch(text, -1) {
			collect(m[1])
		}
		// Class lists assembled in Go inside a .templ file (components.noticeClass).
		for _, lit := range regexp.MustCompile(`"([^"\n]*)"`).FindAllStringSubmatch(text, -1) {
			if strings.Contains(lit[1], "bg-") {
				collect(lit[1])
			}
		}
	}
	return out
}

// --- the build-input net (M6-03) ------------------------------------------

// maxHandWrittenLine is the longest line a source file this product WROTE may
// have. Measured rather than guessed: the longest line in tap.js is 83 characters
// and the longest in any .templ is under 200, while htmx.min.js is a SINGLE line of
// 51 238. 400 sits ~2x above everything real and ~128x below the thing it excludes,
// so no ordinary edit can approach it and no minified bundle can hide under it.
const maxHandWrittenLine = 400

// TestTailwind_ScansNoMinifiedSource guards the build input rather than the output.
//
// 🔴 THE DEFECT IT EXISTS FOR SHIPPED IN THIS TASK. Tailwind reads every content
// file as RAW TEXT, so vendoring htmx.min.js into a scanned directory grew app.css
// by three rules nothing renders (.ease-in, .resize, .transition) mined out of the
// library's own strings. The first repair was a '!*.min.js' exclusion, and an audit
// defeated it twice -- a subdirectory, and a vendored file not named .min.
//
// THIS ASSERTS THE PROPERTY INSTEAD OF THE PATH: whatever the content globs match,
// none of it may look machine-generated. That is what makes the repair survive
// somebody filing the next library somewhere new, which a pattern listing filenames
// cannot do.
//
// ⚠️ IT DOES NOT PROVE app.css IS FREE OF DEAD RULES. It reads the content globs,
// not the compiled stylesheet. What this closes is the CAUSE that was actually
// measured; the general dead-rule question is recorded as a limit in
// docs/plan/m6-dashboard.md. (Until M10 WL-5 this paragraph said `make check` never
// builds app.css; CI has built it since 2026-08-15.)
func TestTailwind_ScansNoMinifiedSource(t *testing.T) {
	root := filepath.Join("..", "..")
	globs := tailwindContentGlobs(t)
	if len(globs) < 2 {
		t.Fatalf("read %d content glob(s) from tailwind.config.js; it declares more "+
			"than that and this test would scan almost nothing", len(globs))
	}

	scanned := 0
	for _, g := range globs {
		for _, f := range expandGlob(t, root, g) {
			scanned++
			raw, err := os.ReadFile(f)
			if err != nil {
				t.Fatalf("reading %s: %v", f, err)
			}
			longest := 0
			for _, line := range strings.Split(string(raw), "\n") {
				if len(line) > longest {
					longest = len(line)
				}
			}
			if longest > maxHandWrittenLine {
				t.Errorf("%s is matched by the Tailwind content glob %q and has a line of "+
					"%d characters, which is machine-generated rather than written.\n"+
					"Tailwind scans content as raw text, so every identifier in it becomes "+
					"a candidate utility and compiles rules nothing renders. Vendored code "+
					"belongs in web/static/vendor/, which these globs do not name; it is "+
					"still embedded and served from there.", f, g, longest)
			}
		}
	}
	if scanned < 5 {
		t.Fatalf("the content globs matched %d file(s); this product has more sources "+
			"than that and the scan is reading the wrong tree", scanned)
	}

	// POSITIVE CONTROL: the vendor directory really does hold something that WOULD
	// fail the rule above. Without this the test could pass because vendoring had
	// quietly stopped happening, and the separation it guards would be untested.
	vendor := filepath.Join(root, "web", "static", "vendor")
	entries, err := os.ReadDir(vendor)
	if err != nil {
		t.Fatalf("web/static/vendor is missing (%v) -- the separation this test guards "+
			"only means something while vendored code exists", err)
	}
	minified := 0
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".js") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(vendor, e.Name()))
		if err != nil {
			t.Fatalf("reading %s: %v", e.Name(), err)
		}
		for _, line := range strings.Split(string(raw), "\n") {
			if len(line) > maxHandWrittenLine {
				minified++
				break
			}
		}
	}
	if minified == 0 {
		t.Error("no minified file in web/static/vendor -- either nothing is vendored " +
			"any more, in which case this test guards nothing, or a vendored library " +
			"moved back under a scanned directory")
	}
}

// tailwindContentGlobs reads the content array out of tailwind.config.js.
func tailwindContentGlobs(t *testing.T) []string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "tailwind.config.js"))
	if err != nil {
		t.Fatalf("reading tailwind.config.js: %v", err)
	}
	m := regexp.MustCompile(`(?s)content:\s*\[(.*?)\]`).FindStringSubmatch(string(raw))
	if m == nil {
		t.Fatal("tailwind.config.js declares no content array -- this test cannot know " +
			"what Tailwind reads and would scan nothing")
	}
	var out []string
	for _, q := range regexp.MustCompile(`'([^']+)'`).FindAllStringSubmatch(m[1], -1) {
		if strings.HasPrefix(q[1], "!") {
			continue // a negation excludes rather than adds
		}
		out = append(out, q[1])
	}
	return out
}

// expandGlob resolves one Tailwind content pattern, including '**'.
func expandGlob(t *testing.T, root, pattern string) []string {
	t.Helper()
	p := strings.TrimPrefix(pattern, "./")
	var out []string
	if i := strings.Index(p, "**/"); i >= 0 {
		base := filepath.Join(root, p[:i])
		suffix := p[i+len("**/"):]
		err := filepath.Walk(base, func(path string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() {
				return nil
			}
			if ok, _ := filepath.Match(suffix, filepath.Base(path)); ok {
				out = append(out, path)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walking %s: %v", base, err)
		}
		return out
	}
	matches, err := filepath.Glob(filepath.Join(root, p))
	if err != nil {
		t.Fatalf("bad pattern %q: %v", pattern, err)
	}
	return matches
}

// --- the panel shells: the guarantee, and whether it is real ----------------
//
// 🔴 THIS PAIR EXISTS BECAUSE THE GUARANTEE WAS PROSE FOR ONE ROUND. M6-04 shipped
// with layout.Panel documented as the scriptless shell — "giving this shell a script
// slot would make widening that policy a one-word edit somewhere else" — while
// NOTHING RENDERED IT: every section reached layout.PanelWithScript through one
// PanelShell that took a script string, so the one-word edit that comment warns
// about was available on all six. An audit performed it: it compiled, it rendered,
// and the only objection came from a test.
//
// The user decided (2026-08-06) to make the shape real rather than delete the dead
// shell, on one measured difference: with the test neutralised, the one-word edit
// left the whole package GREEN; under the split it does not compile at all.
//
// WHAT THESE TWO ASSERT, AND WHAT THEY DO NOT. They pin that the scriptless shell
// HAS NO SLOT (so the string edit is a compile error) and that no layout shell is
// dead prose again. They do NOT claim widening is impossible: naming
// pages.PanelShellWithScript from another section still compiles, and what refuses
// THAT is TestPanelScreens_ScriptsAndPolicyAgreeAndReachNoThirdParty above —
// measured, not assumed, by making exactly that edit.

// TestPanelShells_TheScriptlessShellHasNoScriptSlot is the structural half.
//
// IT READS THE SHIPPED FUNCTION TYPES rather than a list of names, so it cannot be
// satisfied by a comment and cannot go stale: adding a script parameter back to
// PanelShell turns it red at the type level, which is the same place the compiler
// refuses the edit this is protecting.
func TestPanelShells_TheScriptlessShellHasNoScriptSlot(t *testing.T) {
	scriptless := reflect.TypeOf(pages.PanelShell)
	scripted := reflect.TypeOf(pages.PanelShellWithScript)

	// ANTI-VACUITY: both must really be functions returning a component, or every
	// arity comparison below is a comparison of nothing.
	component := reflect.TypeOf((*templ.Component)(nil)).Elem()
	for name, fn := range map[string]reflect.Type{
		"PanelShell": scriptless, "PanelShellWithScript": scripted,
	} {
		if fn.Kind() != reflect.Func {
			t.Fatalf("pages.%s is not a function (%s); this test is measuring nothing", name, fn.Kind())
		}
		if fn.NumOut() != 1 || !fn.Out(0).Implements(component) {
			t.Fatalf("pages.%s does not return a templ.Component", name)
		}
	}

	// 🔴 THE SCRIPTLESS SHELL TAKES NO STRING. Not "takes one argument" — the
	// property is that there is nowhere to put a path, so a caller cannot widen the
	// policy by editing a literal. A second PanelChrome-shaped parameter would be
	// odd but harmless; a string is the hazard.
	for i := 0; i < scriptless.NumIn(); i++ {
		if scriptless.In(i).Kind() == reflect.String {
			t.Errorf("pages.PanelShell takes a string in position %d (%s). The scriptless "+
				"shell must have no slot a script path could be written into — that is "+
				"the only thing making the widening edit a COMPILE ERROR rather than a "+
				"test failure. If this parameter is not a script, give it a named type.",
				i, scriptless.In(i))
		}
	}

	// AND THE SLOT EXISTS ON THE OTHER ONE, exactly once — so the split is a split
	// and not a deletion. Without this half, removing the script parameter from both
	// shells would satisfy the check above while breaking the section that needs it.
	strs := 0
	for i := 0; i < scripted.NumIn(); i++ {
		if scripted.In(i).Kind() == reflect.String {
			strs++
		}
	}
	if strs != 1 {
		t.Errorf("pages.PanelShellWithScript takes %d string parameter(s), want exactly 1 "+
			"(the script path). The pair only means something if one shell has the slot "+
			"and the other does not.", strs)
	}
	if scripted.NumIn() != scriptless.NumIn()+1 {
		t.Errorf("the two shells take %d and %d parameters; the scripted one should be "+
			"the scriptless one PLUS the script, or they have drifted into two "+
			"different components", scripted.NumIn(), scriptless.NumIn())
	}
}

// templShellDecl matches a top-level exported templ component in a .templ file.
var templShellDecl = regexp.MustCompile(`(?m)^templ ([A-Z]\w*)\(`)

// TestLayoutShells_EveryOneIsActuallyRendered is the dead-prose half, and it is the
// net for the defect class that produced this whole round.
//
// 🔴 ITS FIRST TWO VERSIONS WERE BOTH BEATEN, AND THE SECOND ONE CALLED ITS OWN GAP
// "NARROWER THAN THE HOLE IT CLOSED". That version scanned .templ text with
// whole-line // comments stripped and recorded two known gaps -- a trailing comment
// on a markup line, and a shell name in a string literal -- describing them as
// narrower than what it caught. An audit then killed layout.Panel's caller and left
// `<!-- historical note: this used to be @layout.Panel( -->` behind: make templ, go
// build and 16/16 packages green, with the component dead and a user decision
// silently reverted. An HTML comment is not a narrower shape than a Go comment. It is
// the SAME shape, and the second most natural way to comment a .templ.
//
// The retraction is the reason this reads generated Go through go/ast instead: all
// three of those shapes were re-tried against the new version and all three are now
// caught (results recorded in the M6-04 card).
//
// ⚠️ IT COUNTS Wordmark AS A SHELL, which is over-reach: Wordmark is a lockup, not a
// document skeleton. Harmless (it has a caller) and left in rather than
// special-cased, because the exemption list would be the fixed list this test exists
// to avoid -- but it means "shell" here reads as "exported component in layout".
//
// 🔴 IT IS DERIVED IN BOTH DIRECTIONS. The shells come from layout's own source, and
// the callers from every .templ in the product — so a shell added tomorrow is
// checked because it exists, and a shell that loses its last caller goes red on the
// next run. A fixed list of shell names would be a change detector: it catches a
// rename and is helpless against an addition, which is exactly how layout.Panel sat
// uncalled while three comments described sections rendering it.
func TestLayoutShells_EveryOneIsActuallyRendered(t *testing.T) {
	root := filepath.Join("..", "..", "web", "templates")

	raw, err := os.ReadFile(filepath.Join(root, "layout", "base.templ"))
	if err != nil {
		t.Fatalf("reading layout/base.templ: %v", err)
	}
	var shells []string
	for _, m := range templShellDecl.FindAllStringSubmatch(string(raw), -1) {
		shells = append(shells, m[1])
	}
	if len(shells) < 3 {
		t.Fatalf("derived %d exported shell(s) from layout/base.templ (%v); the layout "+
			"package has more than that, so this scan is reading the wrong file",
			len(shells), shells)
	}

	// 🔴 THE CALLERS ARE READ FROM THE GENERATED GO, WITH go/ast, AND THE TEXT SCAN
	// THIS REPLACES WAS BEATEN BY ONE LINE. It concatenated .templ sources with
	// whole-line // comments stripped, and an audit killed layout.Panel's real caller
	// while leaving `<!-- historical note: this used to be @layout.Panel( -->` behind:
	// make templ, go build and all sixteen packages stayed green with the component
	// dead and the user's 2026-08-06 decision quietly reverted. An HTML comment is not
	// a narrower version of the hole the strip closed -- it is the same hole, and the
	// second most natural way to write a comment in a .templ.
	//
	// WHY THE GENERATED GO IS IMMUNE -- and the first version of this sentence got the
	// REASON wrong even though the conclusion held. It said "templ does NOT carry
	// either comment form into the generated Go". Measured: a Go-style // comment is
	// indeed dropped, but `<!-- ... -->` IS carried through, as
	// templruntime.WriteString(..., "<!-- ... -->") -- which also means an HTML
	// comment in a .templ is SENT TO THE BROWSER. What makes both harmless here is
	// the parse, not the omission: a string literal is a *ast.BasicLit and never a
	// *ast.SelectorExpr, so neither comment form -- nor a shell name written inside
	// any other string -- can look like a call.
	shellSet := map[string]bool{}
	for _, sh := range shells {
		shellSet[sh] = true
	}
	called := map[string]bool{}
	fset := token.NewFileSet()
	generated := 0
	err = filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() || !strings.HasSuffix(p, "_templ.go") ||
			filepath.Base(filepath.Dir(p)) == "layout" {
			return nil
		}
		f, e := parser.ParseFile(fset, p, nil, 0)
		if e != nil {
			return fmt.Errorf("parsing %s: %w", p, e)
		}
		generated++
		ast.Inspect(f, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			pkg, ok := sel.X.(*ast.Ident)
			if !ok || pkg.Name != "layout" {
				return true
			}
			if shellSet[sel.Sel.Name] {
				called[sel.Sel.Name] = true
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatalf("walking %s: %v", root, err)
	}
	if generated == 0 {
		t.Fatal("parsed no *_templ.go outside layout/; the caller scan would find nothing " +
			"and every shell would look dead")
	}

	// 🔴 THE GENERATED FILES MUST CORRESPOND TO THE CURRENT DECLARATIONS, or a stale
	// tree could empty this net silently. Every component a .templ declares must exist
	// as a func in its sibling _templ.go.
	//
	// ⚠️ WHAT THIS FRESHNESS CHECK DOES AND DOES NOT COVER. It catches a MISSING or
	// removed component -- a generated file from before a DECLARATION changed. It does
	// NOT prove the BODIES are current: a .templ whose body changed while its
	// declarations did not will pass.
	//
	// ✅ WHAT COVERS THE BODIES IS `make check`, AND SINCE 2026-08-07 THAT IS TRUE.
	// It was not when this test was written, and the sentence here said it was --
	// which is the failure mode this whole task keeps producing: naming a catcher
	// that does not exist stops the next reader looking.
	//
	// WHAT WAS MEASURED THEN: `check: fmt lint test`, and `fmt` is `gofmt -w` plus
	// `templ fmt` -- FORMATTERS. Neither `gen`, nor `templ generate`, nor `sqlc`
	// appeared anywhere in it. Editing admin.templ so PanelShell no longer called
	// @layout.Panel, skipping `make gen` and running `make fmt` left the generated
	// file UNCHANGED and this test, TestPanelShells_* and TestPanelScreens_* all
	// answered ok -- a stale _templ.go beside a changed .templ passed `make check`
	// and CI, and the product would have rendered the old markup.
	//
	// WHAT IS MEASURED NOW, with `check: fmt gen lint test` (user decision, the cost
	// and the ordering are argued in the Makefile): the SAME edit, `make gen` again
	// deliberately not run by hand ->
	//
	//	$ grep -c '@layout.Panel(' web/templates/pages/admin.templ   -> 0
	//	$ grep -c 'layout\.Panel(' web/templates/pages/admin_templ.go -> 1  (stale)
	//	$ make check
	//	  --- FAIL: TestLayoutShells_EveryOneIsActuallyRendered
	//	      layout.Panel is exported and documented but NOTHING outside the layout
	//	      package renders it
	//	  exit 2
	//	$ grep -c 'layout\.Panel(' web/templates/pages/admin_templ.go -> 0  (regenerated)
	//
	// ⚠️ IT IS `make check` THAT CATCHES IT, NOT THIS TEST ALONE. This test reads
	// generated Go; what makes that generated Go current is the `gen` step ahead of
	// it. Running `go test` on a stale tree by hand still passes, and that is the
	// honest boundary of the claim.
	assertGeneratedMatchesDeclarations(t, root)

	for _, shell := range shells {
		if !called[shell] {
			t.Errorf("layout.%s is exported and documented but NOTHING outside the layout "+
				"package renders it.\n"+
				"That is the shape M6-04 shipped: layout.Panel carried the panel's whole "+
				"script-policy argument while every section reached PanelWithScript "+
				"instead, so the guarantee its comment described did not exist. Either "+
				"give it a caller or delete it -- a shell nobody renders is a comment.",
				shell)
		}
	}
}

// assertGeneratedMatchesDeclarations checks that each .templ's components exist as
// functions in its generated sibling. See the limit stated at its call site.
func assertGeneratedMatchesDeclarations(t *testing.T, root string) {
	t.Helper()
	checked := 0
	err := filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() || !strings.HasSuffix(p, ".templ") {
			return nil
		}
		gen := strings.TrimSuffix(p, ".templ") + "_templ.go"
		raw, e := os.ReadFile(p)
		if e != nil {
			return e
		}
		decls := templShellDecl.FindAllStringSubmatch(string(raw), -1)
		if len(decls) == 0 {
			return nil
		}
		g, e := os.ReadFile(gen)
		if e != nil {
			t.Errorf("%s declares %d component(s) and has no generated sibling: %v",
				p, len(decls), e)
			return nil
		}
		checked++
		for _, d := range decls {
			if !strings.Contains(string(g), "func "+d[1]+"(") {
				t.Errorf("%s declares templ %s but %s has no func for it -- the generated "+
					"file is stale, and a stale one empties the caller scan above",
					p, d[1], filepath.Base(gen))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walking %s: %v", root, err)
	}
	if checked == 0 {
		t.Fatal("checked no .templ/_templ.go pair; the freshness gate is reading nothing")
	}
}
