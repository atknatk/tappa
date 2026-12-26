package pages

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// TestMyLeaveTemplate_NoClassNameInAComment is skill tappa-brand's Tailwind trap for the leave request page (M17-56),
// My hours' test on myleave.templ: every class the markup uses, and the seven words the skill measured compiling dead
// rules from prose, are absent from its comment lines.
func TestMyLeaveTemplate_NoClassNameInAComment(t *testing.T) {
	b, err := os.ReadFile("myleave.templ")
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	classes := map[string]bool{}
	for _, m := range regexp.MustCompile(`class="([^"]*)"`).FindAllStringSubmatch(src, -1) {
		for _, c := range strings.Fields(m[1]) {
			classes[c] = true
		}
	}
	if len(classes) < 5 {
		t.Fatalf("CONTROL FAILED: %d class names read from the markup", len(classes))
	}
	for _, w := range []string{"filter", "visible", "relative", "min-h-16", "static", "fixed", "hidden"} {
		classes[w] = true
	}
	word := regexp.MustCompile(`[A-Za-z0-9:/_\-]+`)
	for i, line := range strings.Split(src, "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "//") {
			continue
		}
		for _, w := range word.FindAllString(trimmed, -1) {
			if classes[w] {
				t.Errorf("myleave.templ:%d: the comment names the class %q", i+1, w)
			}
		}
	}
}

// TestMyLeaveTemplate_NoScriptNoLocationAndNoSentence (§4.2, §9): the page loads no script of its own and makes no
// location call, and every sentence on it comes from the view (internal/handler/myleave/texts.go) -- the markup
// between its tags carries only template expressions. The CONTROL: the same scan finds a literal in a twin.
func TestMyLeaveTemplate_NoScriptNoLocationAndNoSentence(t *testing.T) {
	b, err := os.ReadFile("myleave.templ")
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	for _, bad := range []string{"<script", "geolocation", "getCurrentPosition", "navigator."} {
		if strings.Contains(src, bad) {
			t.Errorf("myleave.templ carries %q", bad)
		}
	}
	literal := func(s string) []string {
		var out []string
		for _, m := range regexp.MustCompile(`>([^<>{}]*[A-Za-z][^<>{}]*)<`).FindAllStringSubmatch(s, -1) {
			if strings.TrimSpace(m[1]) != "" {
				out = append(out, strings.TrimSpace(m[1]))
			}
		}
		return out
	}
	if got := literal(src); len(got) != 0 {
		t.Errorf("myleave.templ carries sentences of its own: %q", got)
	}
	if len(literal(`<p class="x">Send request</p>`)) != 1 {
		t.Error("CONTROL: the scan misses a literal sentence")
	}
}

// TestTapScreens_DoNotLinkToTheLeavePage (M17-56's mutant "a link from the tap screen"; CLAUDE.md §9): the tap, result
// and claim screens name no /me/leave -- the page is reached by its address alone (the card's named cost).
func TestTapScreens_DoNotLinkToTheLeavePage(t *testing.T) {
	for _, f := range []string{"tap.templ", "result.templ", "claim.templ"} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if len(b) < 100 {
			t.Fatalf("CONTROL: %s read %d bytes", f, len(b))
		}
		if strings.Contains(string(b), "/me/leave") {
			t.Errorf("%s links to the leave request page", f)
		}
	}
}
