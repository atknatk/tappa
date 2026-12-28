package ledger

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// presenceGapUse is a use of the measurement, or of the function it wraps, on a code line: a call, and also a
// function value (`f := ledger.MeasurePresenceGap`), which a pattern ending in `(` would miss.
var presenceGapUse = regexp.MustCompile(`\b(MeasurePresenceGap|presenceGapAt)\b`)

// usesPresenceGap reports whether src names the measurement outside comments. Everything after `//` is cut (prose
// mentions the name freely); a general comment is not cut, which can only over-report. Named limit: a `//` inside a
// string literal earlier on the same line also cuts it, so a use after a URL literal on one line would be missed.
func usesPresenceGap(src []byte) bool {
	for _, line := range strings.Split(string(src), "\n") {
		if i := strings.Index(line, "//"); i >= 0 {
			line = line[:i]
		}
		if presenceGapUse.MatchString(line) {
			return true
		}
	}
	return false
}

// TestPresenceGap_CalledOnlyByTheMeasurement holds MeasurePresenceGap's promise that no request calls it (ADR 0052,
// M17-32's note): in the product sources (every .go file outside _test.go, nested checkouts skipped) the measurement
// is used only by its own file and by cmd/presencegap, the command that prints production's number (M17-37). A handler that wanted the gap
// on a page would be a new decision, not a new caller.
func TestPresenceGap_CalledOnlyByTheMeasurement(t *testing.T) {
	// CONTROL: a call and a function value are uses; a comment's mention is not.
	if !usesPresenceGap([]byte("t, err := ledger.MeasurePresenceGap(ctx, tx")) ||
		!usesPresenceGap([]byte("measure := ledger.MeasurePresenceGap")) ||
		usesPresenceGap([]byte("x := 1 // the MeasurePresenceGap tally")) {
		t.Fatal("CONTROL FAILED: usesPresenceGap does not separate a use from a comment's mention")
	}
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("%s is not the module root: %v", root, err)
	}
	allowed := map[string]bool{
		filepath.Join("internal", "domain", "ledger", "presencegap.go"): true,
		filepath.Join("cmd", "presencegap", "main.go"):                  true,
	}
	var found, refused []string
	scanned := 0
	err = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", ".tools", "node_modules", "mobile", "android", "bin":
				return filepath.SkipDir
			}
			// A nested checkout (a worktree under the repository) is another tree, not this one (T218 (a)).
			if _, statErr := os.Lstat(filepath.Join(path, ".git")); statErr == nil && path != root {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		scanned++
		if !usesPresenceGap(b) {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		found = append(found, rel)
		if !allowed[rel] {
			refused = append(refused, rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(found)
	// POSITIVE CONTROL: the walk reached the product, and both allowed files were seen calling.
	if scanned < 100 || len(found) != len(allowed) {
		t.Fatalf("scanned %d product files, found the measurement used in %v; want both of %v", scanned, found, allowed)
	}
	if len(refused) > 0 {
		t.Errorf("the presence-gap measurement is used outside its file and cmd/presencegap: %v", refused)
	}
}
