package pages

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/a-h/templ"
)

// The golden of the mutual link (M17-56, U5 YES -- the user's decision of 2026-12-26: "a separate page next to My
// hours"). Written before the templates carried it: each page ends with one plain link to the other, in My hours'
// own link style (its week links), the href and the word the handler's.
const (
	myHoursLeaveLinkGolden = `<p><a href="/me/leave" class="font-display font-bold underline">Ask for time off</a></p>`
	myLeaveHoursLinkGolden = `<p><a href="/me/hours" class="font-display font-bold underline">My hours</a></p>`
)

func renderLinkPage(t *testing.T, c templ.Component) string {
	t.Helper()
	var b bytes.Buffer
	if err := c.Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// TestMyHours_LinksToTheLeavePageOnce: the page carries the golden link exactly once, after the week's links; with no
// href it carries none (CONTROL: the link is the view's, not the template's).
func TestMyHours_LinksToTheLeavePageOnce(t *testing.T) {
	page := renderLinkPage(t, MyHours(MyHoursView{Week: "Week of 1 Mar 2027", Total: "0h 00m", LeaveHref: "/me/leave", LeaveText: "Ask for time off"}))
	if n := strings.Count(page, myHoursLeaveLinkGolden); n != 1 {
		t.Errorf("My hours carries the leave link %d times, want once:\n%s", n, page)
	}
	if i, j := strings.Index(page, "</nav>"), strings.Index(page, myHoursLeaveLinkGolden); i < 0 || j < i {
		t.Errorf("the leave link is not after the week's links (%d, %d)", i, j)
	}
	if bare := renderLinkPage(t, MyHours(MyHoursView{Week: "Week of 1 Mar 2027", Total: "0h 00m"})); strings.Contains(bare, "/me/leave") {
		t.Error("CONTROL: My hours with no href still links to the leave page")
	}
	if strings.Contains(renderLinkPage(t, MyHoursSignedOut()), "/me/leave") {
		t.Error("the signed-out My hours links to the leave page")
	}
}

// TestMyLeave_LinksToMyHoursOnce: the leave page carries the golden link back exactly once, after its list; the
// signed-out page carries none.
func TestMyLeave_LinksToMyHoursOnce(t *testing.T) {
	page := renderLinkPage(t, MyLeave(MyLeaveView{Title: "t", Heading: "h", HoursHref: "/me/hours", HoursText: "My hours"}))
	if n := strings.Count(page, myLeaveHoursLinkGolden); n != 1 {
		t.Errorf("the leave page carries the My hours link %d times, want once:\n%s", n, page)
	}
	if i, j := strings.LastIndex(page, "</section>"), strings.Index(page, myLeaveHoursLinkGolden); i < 0 || j < i {
		t.Errorf("the My hours link is not after the list (%d, %d)", i, j)
	}
	if bare := renderLinkPage(t, MyLeave(MyLeaveView{Title: "t", Heading: "h"})); strings.Contains(bare, "/me/hours") {
		t.Error("CONTROL: the leave page with no href still links to My hours")
	}
	if strings.Contains(renderLinkPage(t, MyLeaveSignedOut(MyLeaveSignedOutView{Title: "t", Heading: "h", Message: "m"})), "/me/hours") {
		t.Error("the signed-out leave page links to My hours")
	}
}
