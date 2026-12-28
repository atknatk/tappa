package operator_test

import (
	"html"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"
)

// TEMPORARY review scaffolding (op-deletion-no-address, 2026-12-28): removed again by the next commit.

// renderDirEnv names the directory TestOperatorScreens_RenderForReview writes into; unset, the test skips.
const renderDirEnv = "TAPPA_OPERATOR_RENDER_DIR"

// reviewNames swaps the fixtures' demo and partner names for fabricated ones before a render leaves the test,
// and reviewLeft is what must not remain once it has (case-insensitive).
var (
	reviewNames = strings.NewReplacer(
		"Kebab Factory Ltd", "Example Bistro Ltd", "Kebab Manufacturing Ltd", "Example Bakery Ltd",
		"Kebab Group", "Example Group", "Kebab", "Example", "kebab", "example",
		"Rusty Bar", "Example Diner", "Malta Calculator", "Example App",
		"maltacalculator.com", "app.example", "Hamrun", "Example Town",
	)
	reviewLeft = []string{"kebab", "rusty", "malta calc", "maltacalculator", "hamrun", "mailto:"}
)

// TestOperatorScreens_RenderForReview writes every operator screen, so a reviewer can open each one from the
// directory with no server, beside the built stylesheet and the fonts it names:
//   - deletions.html: /operator/deletions as the handler answers it, drawn with every case of addressCases;
//   - one file per render of screens() (each exported screen constructor in its variants), with the fixtures'
//     names swapped for fabricated ones;
//   - index.html, a list of links to them.
//
// It runs only when renderDirEnv is set (CI's review step, after `make css`).
func TestOperatorScreens_RenderForReview(t *testing.T) {
	dir := os.Getenv(renderDirEnv)
	if dir == "" {
		t.Skip(renderDirEnv + " not set: nothing to render")
	}
	root := filepath.Join("..", "..", "..")
	css, err := os.ReadFile(filepath.Join(root, "web", "static", "css", "app.css"))
	if err != nil {
		t.Fatalf("the built stylesheet (make css): %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "fonts"), 0o755); err != nil {
		t.Fatal(err)
	}
	fonts, err := filepath.Glob(filepath.Join(root, "web", "static", "fonts", "*.woff2"))
	if err != nil || len(fonts) == 0 {
		t.Fatalf("the fonts: %v (%d found)", err, len(fonts))
	}
	for _, f := range fonts {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "fonts", filepath.Base(f)), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	css = []byte(strings.ReplaceAll(string(css), "/static/fonts/", "fonts/"))
	if err := os.WriteFile(filepath.Join(dir, "app.css"), css, 0o644); err != nil {
		t.Fatal(err)
	}

	link := regexp.MustCompile(`href="/static/css/app\.css[^"]*"`)
	written := map[string]string{} // file -> what it shows
	write := func(file, what, page string) {
		t.Helper()
		page = reviewNames.Replace(page)
		low := strings.ToLower(page)
		for _, s := range reviewLeft {
			if strings.Contains(low, s) {
				t.Fatalf("%s: a fixture name is left (%q)", what, s)
			}
		}
		if !link.MatchString(page) {
			t.Errorf("%s: the page does not link /static/css/app.css", what)
		}
		page = link.ReplaceAllString(page, `href="app.css"`)
		if err := os.WriteFile(filepath.Join(dir, file), []byte(page), 0o644); err != nil {
			t.Fatal(err)
		}
		written[file] = what
	}

	g := newRig(t)
	live := g.signIn(g.active())
	g.deletions.mu.Lock()
	for _, c := range addressCases(time.Now()) {
		g.deletions.rows = append(g.deletions.rows, c.row)
	}
	g.deletions.mu.Unlock()
	w := g.get("/operator/deletions", live)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /operator/deletions: %d", w.Code)
	}
	write("deletions.html", "deletion requests (the handler, every address case)", w.Body.String())

	slug := regexp.MustCompile(`[^a-z0-9]+`)
	for k, page := range screens(t) {
		write("screen-"+strings.Trim(slug.ReplaceAllString(strings.ToLower(k), "-"), "-")+".html", k, page)
	}

	files := make([]string, 0, len(written))
	for f := range written {
		files = append(files, f)
	}
	sort.Strings(files)
	var b strings.Builder
	b.WriteString("<!DOCTYPE html><html lang=\"en\"><head><meta charset=\"utf-8\"><title>Operator screens</title></head><body><ul>\n")
	for _, f := range files {
		b.WriteString(`<li><a href="` + f + `">` + html.EscapeString(written[f]) + "</a> (" + f + ")</li>\n")
	}
	b.WriteString("</ul></body></html>\n")
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Logf("wrote %d screens to %s", len(files), dir)
}
