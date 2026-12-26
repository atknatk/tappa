package pages

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// TestConnectedNote_OneTermAndOneConstant (M17-55, choice 4): the sentence uses one term, "connected system", and
// never names the vendor's word; its words live in ONE place in the product's source -- ConnectedFiguresNote, the
// unpublished placeholder -- so the USER's wording, when it comes, is one edit. CONTROL: the scan reads the product's
// templates and Go files, and finds the constant's own file.
func TestConnectedNote_OneTermAndOneConstant(t *testing.T) {
	if !strings.Contains(ConnectedFiguresNote, "connected system") || regexp.MustCompile(`(?i)\brms\b`).MatchString(ConnectedFiguresNote) {
		t.Fatalf("the sentence %q does not use the one term", ConnectedFiguresNote)
	}
	root := filepath.Join("..", "..", "..")
	var holders []string
	read := 0
	for _, dir := range []string{"internal", "web", "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			name := d.Name()
			if d.IsDir() {
				switch name {
				case ".git", ".tools", "node_modules":
					return fs.SkipDir
				}
				// A nested checkout (cmd/tappa's skipScanDir says why) is another tree's source.
				if _, statErr := os.Lstat(filepath.Join(path, ".git")); statErr == nil && path != filepath.Join(root, dir) {
					return fs.SkipDir
				}
				return nil
			}
			if strings.HasSuffix(name, "_test.go") || (!strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, ".templ")) {
				return nil
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			read++
			if strings.Contains(string(b), "keeps the official hours") {
				rel, _ := filepath.Rel(root, path)
				holders = append(holders, filepath.ToSlash(rel))
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if read < 100 {
		t.Fatalf("CONTROL: %d source files read", read)
	}
	if len(holders) != 1 || holders[0] != "web/templates/pages/connectednote.go" {
		t.Errorf("the sentence's words are in %v, want web/templates/pages/connectednote.go alone", holders)
	}
}

// TestConnectedNote_OnlyThePanelsThreeSurfacesDrawIt (M17-55; U9-c "no"): the sentence's component is called by the
// Work Hours page, the Overtime page and the card's Work hours section, and by no other template -- the staff
// member's My hours (M16-31, M16-32) does not carry it. CONTROL: the scan reads My hours' template.
func TestConnectedNote_OnlyThePanelsThreeSurfacesDrawIt(t *testing.T) {
	files, err := filepath.Glob("*.templ")
	if err != nil {
		t.Fatal(err)
	}
	var callers []string
	sawMyHours := false
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if f == "myhours.templ" {
			sawMyHours = true
		}
		if n := strings.Count(string(b), "@connectedNote()"); n > 0 {
			callers = append(callers, f+":"+strings.Repeat("x", n))
		}
	}
	if !sawMyHours {
		t.Fatal("CONTROL: myhours.templ was not read")
	}
	sort.Strings(callers)
	want := []string{"employeecard.templ:x", "overtime.templ:x", "workhours.templ:x"}
	if strings.Join(callers, " ") != strings.Join(want, " ") {
		t.Errorf("the sentence is called by %v, want once by each of %v", callers, want)
	}
}

// TestConnectedNoteTemplate_NoClassNameInAComment is skill tappa-brand's Tailwind trap for the sentence's template
// (TestMyHoursTemplate_NoClassNameInAComment's rule): Tailwind scans a .templ file as raw text, comments included, so
// no class the markup uses, and none of the seven words the skill measured, may stand in a comment line.
func TestConnectedNoteTemplate_NoClassNameInAComment(t *testing.T) {
	b, err := os.ReadFile("connectednote.templ")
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
	if len(classes) < 3 {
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
				t.Errorf("connectednote.templ:%d: the comment names the class %q", i+1, w)
			}
		}
	}
}
