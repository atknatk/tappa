package handler

import (
	"testing"

	"github.com/atknatk/tappa/internal/handler/myleave"
)

// TestMyHours_TheLeaveLinkIsTheLeavePages (M17-56, U5 YES, the mutual link): My hours links to the leave page's own
// path, and the leave page links back to My hours' -- a page moved on either side turns this red. The link's words are
// the leave page's own heading: one sentence, so a reworded heading turns this red too.
func TestMyHours_TheLeaveLinkIsTheLeavePages(t *testing.T) {
	if myHoursLeavePath != myleave.Path {
		t.Errorf("My hours links to %q; the leave page is %q", myHoursLeavePath, myleave.Path)
	}
	if myleave.HoursPath != MyHoursPath {
		t.Errorf("the leave page links back to %q; My hours is %q", myleave.HoursPath, MyHoursPath)
	}
	if myHoursLeaveText != myleave.Heading {
		t.Errorf("My hours links with %q; the leave page's heading is %q", myHoursLeaveText, myleave.Heading)
	}
}
