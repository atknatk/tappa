package brand

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// The HR labels' named exception (M17-16; CLAUDE.md §9, Q86). The tests below read tailwind.config.js's hrLabel
// block with a strict parser of their own, compare it with the Go copy in both directions, and compute every pair's
// contrast twice -- with the package's contrastRatio and with this package's test reference (accent_test.go's
// contrastReference, which does not call accent.go).

// hrLabelBlockOpenRE is the line that opens the hrLabel block.
var hrLabelBlockOpenRE = regexp.MustCompile(`^hrLabel\s*:\s*\{$`)

// hrLabelParseConfig reads the hrLabel block into name -> 0xRRGGBB, as strictly as paletteParseConfig reads colors:
// a line in another shape is an error.
func hrLabelParseConfig(text string) (map[string]uint32, error) {
	lines := strings.Split(text, "\n")
	start := -1
	for i, line := range lines {
		if hrLabelBlockOpenRE.MatchString(strings.TrimSpace(line)) {
			if start >= 0 {
				return nil, fmt.Errorf("two hrLabel blocks (lines %d and %d)", start+1, i+1)
			}
			start = i
		}
	}
	if start < 0 {
		return nil, errors.New("no hrLabel block")
	}
	out := map[string]uint32{}
	for i := start + 1; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		switch {
		case line == "}" || line == "},":
			if len(out) == 0 {
				return nil, errors.New("the hrLabel block has no entries")
			}
			return out, nil
		case line == "" || strings.HasPrefix(line, "//"):
			continue
		}
		m := paletteEntryRE.FindStringSubmatch(line)
		if m == nil {
			return nil, fmt.Errorf("line %d of the hrLabel block is not a colour entry: %q", i+1, line)
		}
		if _, dup := out[m[1]]; dup {
			return nil, fmt.Errorf("label colour %q defined twice", m[1])
		}
		v, err := strconv.ParseUint(m[2], 16, 32)
		if err != nil {
			return nil, fmt.Errorf("label colour %q: %w", m[1], err)
		}
		out[m[1]] = uint32(v)
	}
	return nil, errors.New("the hrLabel block is not closed")
}

// hrLabelDiff lists the disagreements between the Go copy and a parsed block. Empty means equal.
func hrLabelDiff(config map[string]uint32) []string {
	want := map[string]uint32{"visitor": HRVisitorHex}
	for _, p := range HRLabelPairs() {
		want[p.Name+"-bg"], want[p.Name+"-fg"] = p.Ground, p.Text
	}
	var out []string
	for name, v := range want {
		got, ok := config[name]
		switch {
		case !ok:
			out = append(out, fmt.Sprintf("%s: in the Go copy, not in tailwind.config.js", name))
		case got != v:
			out = append(out, fmt.Sprintf("%s: Go copy %06X, tailwind.config.js %06X", name, v, got))
		}
	}
	for name := range config {
		if _, ok := want[name]; !ok {
			out = append(out, fmt.Sprintf("%s: in tailwind.config.js, not in the Go copy", name))
		}
	}
	sort.Strings(out)
	return out
}

// TestHRLabels_TheGoCopyEqualsTailwindConfig pins the copy to the block, both directions: the six pairs of Q86 and
// the visitor tag, thirteen entries.
func TestHRLabels_TheGoCopyEqualsTailwindConfig(t *testing.T) {
	t.Parallel()
	config, err := hrLabelParseConfig(paletteReadConfig(t))
	if err != nil {
		t.Fatalf("parsing tailwind.config.js: %v", err)
	}
	if len(config) != 13 {
		t.Errorf("the hrLabel block has %d entries, want 13 (six pairs and the visitor tag)", len(config))
	}
	for _, d := range hrLabelDiff(config) {
		t.Errorf("hrLabel copy drifted: %s", d)
	}
	// The user's decision (Q86), written out once more so that a change to BOTH sides is still a change a test sees.
	q86 := map[string][2]uint32{
		"weekly-off": {0xF1F5F9, 0x1E293B}, "annual": {0xD1FAE5, 0x065F46}, "unpaid": {0xFFE4E6, 0x9F1239},
		"day-off": {0xE0F2FE, 0x075985}, "sick": {0xFFEDD5, 0x9A3412}, "maternity": {0xFCE7F3, 0x9D174D},
	}
	pairs := HRLabelPairs()
	if len(pairs) != len(q86) {
		t.Fatalf("the Go copy has %d pairs, Q86 six", len(pairs))
	}
	for _, p := range pairs {
		if w, ok := q86[p.Name]; !ok || w != [2]uint32{p.Ground, p.Text} {
			t.Errorf("%s: %06X/%06X is not Q86's pair", p.Name, p.Ground, p.Text)
		}
	}
	if HRVisitorHex != 0xB45309 {
		t.Errorf("the visitor tag is %06X, Q86 says B45309", HRVisitorHex)
	}
}

// TestHRLabels_TheComparisonSeesDrift is the negative control: one hex changed in the file text is one diff entry.
func TestHRLabels_TheComparisonSeesDrift(t *testing.T) {
	t.Parallel()
	text := paletteReadConfig(t)
	mutated := strings.Replace(text, "'annual-fg': '#065F46'", "'annual-fg': '#065F47'", 1)
	if mutated == text {
		t.Fatal("the annual text colour is not in tailwind.config.js as written; the variant is the file")
	}
	config, err := hrLabelParseConfig(mutated)
	if err != nil {
		t.Fatalf("parsing the variant: %v", err)
	}
	if d := hrLabelDiff(config); len(d) != 1 || !strings.HasPrefix(d[0], "annual-fg:") {
		t.Errorf("diff = %q, want exactly one entry naming annual-fg", d)
	}
	if _, err := hrLabelParseConfig(strings.Replace(text, "visitor: '#B45309',", "visitor: #B45309,", 1)); err == nil {
		t.Error("an entry in another shape parsed; the parser is not strict")
	}
}

// TestHRLabels_EveryPairReachesAA is the user's condition (Q86): every badge's text on its ground is at least 4.5:1
// (12 px badge text is not "large text"), computed by both implementations. A failing pair is a stop-and-report,
// never a quiet change of colour.
func TestHRLabels_EveryPairReachesAA(t *testing.T) {
	t.Parallel()
	ref := contrastReferenceFromRepo(t)
	for _, p := range HRLabelPairs() {
		got := HRLabelContrast(p)
		want := contrastOf(ref.luminance(p.Ground), ref.luminance(p.Text))
		t.Logf("%-10s #%06X on #%06X: %.4f:1", p.Name, p.Text, p.Ground, got)
		if diff := got - want; diff > 1e-9 || diff < -1e-9 {
			t.Errorf("%s: the package says %.6f, the reference %.6f", p.Name, got, want)
		}
		if got < 4.5 {
			t.Errorf("%s: #%06X on #%06X is %.4f:1, below AA's 4.5:1 -- stop and ask the user (Q86)", p.Name, p.Text, p.Ground, got)
		}
	}
}

// TestHRLabels_TheVisitorTagReachesAAOnItsGrounds measures the visitor tag on the two grounds it is drawn on -- paper
// and the zebra row -- and on porcelain, where it FAILS (4.36:1): the negative control, and the reason the grid is
// paper and its zebra is porcelain at 50% (input.css's .shift-grid and .shift-zebra, pinned below).
func TestHRLabels_TheVisitorTagReachesAAOnItsGrounds(t *testing.T) {
	t.Parallel()
	ref := contrastReferenceFromRepo(t)
	paper, zebra := HRVisitorContrasts()
	t.Logf("visitor #%06X: paper %.4f:1, zebra (#%s) %.4f:1", HRVisitorHex, paper, hrZebra().Hex(), zebra)
	if paper < 4.5 || zebra < 4.5 {
		t.Errorf("the visitor tag is %.4f:1 on paper and %.4f:1 on the zebra row; AA asks 4.5:1", paper, zebra)
	}
	// The zebra's other rounding (the half-way channel up) is the lighter ground, so the higher contrast.
	up := Color{R: 0xF6, G: 0xF7, B: 0xEF}
	if z := hrZebra(); z != (Color{R: 0xF6, G: 0xF6, B: 0xEF}) {
		t.Errorf("the zebra composite is #%s, want F6F6EF", z.Hex())
	}
	if c := contrastRatio(paletteColor(HRVisitorHex), up); c < zebra {
		t.Errorf("rounding up gives %.4f:1, below the rounded-down %.4f:1", c, zebra)
	}
	onPorcelain := contrastOf(ref.luminance(HRVisitorHex), ref.porcelain)
	if onPorcelain >= 4.5 {
		t.Errorf("the visitor tag on porcelain is %.4f:1; this control expects it below 4.5 (4.36)", onPorcelain)
	}
	css, err := os.ReadFile(filepath.Join(paletteRepoRoot, "web", "static", "css", "input.css"))
	if err != nil {
		t.Fatalf("reading input.css: %v", err)
	}
	for _, rule := range []*regexp.Regexp{
		regexp.MustCompile(`\.shift-grid \{ @apply [^}]*\bbg-paper\b`),
		regexp.MustCompile(`\.shift-scroll \{ @apply [^}]*\bbg-paper\b`),
		regexp.MustCompile(`\.shift-zebra \{ @apply bg-porcelain/50; \}`),
	} {
		if !rule.Match(css) {
			t.Errorf("input.css has no rule matching %s: the visitor tag's grounds are not the measured ones", rule)
		}
	}
}
