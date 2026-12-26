package handler

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// inlineStyle is an inline style in templ source: a style attribute in any of the shapes templ
// accepts -- `style="…"`, `style='…'`, `style={ expr }`, the conditional `style?={ cond }` -- or a
// <style> element. The value has to open with a quote or a brace, so prose that NAMES the
// attribute ("the reference's six inline style= attributes" in landing.templ) is not a hit.
var inlineStyle = regexp.MustCompile(`(?i)\bstyle\s*\??=\s*["'{]|<style[\s>/]`)

// cssComponent is a templ `css name(…) { … }` declaration. It carries no style attribute and no
// <style> in the source, yet a class={ name() } that uses it makes templ render a
// <style type="text/css"> block into the page (templ.ComponentCSSClass, through
// templ.RenderCSSItems) -- which style-src 'self' drops like any other inline style.
var cssComponent = regexp.MustCompile(`^\s*css\s+\w+\s*\(`)

// styleKey is a "style" key in a Go map literal -- templ.Attributes{"style": …} -- which, spread
// into an element with { attrs... }, is a style attribute no markup scan sees. A .templ file holds
// Go functions too (pages/transactions.templ's chipCurrent returns templ.Attributes), so it is read
// there as well as in the .go files.
var styleKey = regexp.MustCompile("[\"`]style[\"`]\\s*:")

// inlineStyleExempt are the ONLY .templ files allowed inline styles, by path under web/templates,
// each with its reason. A new file is scanned until it is listed here with one.
var inlineStyleExempt = map[string]string{
	// The HTML part of every e-mail (email.go). It is never served by this product's HTTP server,
	// so no Content-Security-Policy applies to it, and it can load no stylesheet: email.go's own
	// rule is "nothing remote" (no <link>, no <style>, no url(), measured by
	// TestRender_LoadsNothingAndUsesOnlyTheseElements, which also lists `style` among its only
	// attributes). An inline style is the only styling a mail client keeps, and email_test.go
	// reads each text node's colour and ground FROM those inline styles to measure contrast.
	"email/message.templ": "e-mail body: no CSP, no stylesheet to load; inline style is its only styling",
}

// cspDecl is a policy declared by name: `const fooCSP = …` or `var fooCSP = …` at the top level, or
// a line of a grouped const or var block, with or without a `string` type. A var is a policy too --
// and one that can change after the net has read it.
var cspDecl = regexp.MustCompile(`(?m)^(?:const\s+|var\s+|\t)(\w+CSP)(?:\s+string)?\s*=[^=]`)

// cspLiteralSet is a Content-Security-Policy header write whose policy is string literals in the
// call itself (`w.Header().Set("Content-Security-Policy", "…")`, Set or Add, any case of the header
// name), one literal or several joined by + (concatenation, across lines too: cspLiteralSets joins
// them). A policy passed as an identifier or a call is not read here, and neither is a
// concatenation that mixes a literal with one (`"a" + x`): a *CSP name is held by cspDecl, and the
// rest (a parameter, brandlogo.go's logoPolicy, a mixed concatenation) is outside this net.
var cspLiteralSet = regexp.MustCompile(`(?i)\.(?:Set|Add)\(\s*"content-security-policy"\s*,\s*(` + cspLiteral + `(?:\s*\+\s*` +
	cspLiteral + `)*)\s*\)`)

// cspLiteral is one Go string literal, interpreted or raw.
const cspLiteral = `(?:"(?:[^"\\\n]|\\.)*"|` + "`[^`]*`" + `)`

var cspLiteralPart = regexp.MustCompile(cspLiteral)

// cspDirSources is the non-test Go files of one package directory (not its subdirectories), by path.
func cspDirSources(t *testing.T, dir ...string) map[string]string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(append(append([]string{"..", ".."}, dir...), "*.go")...))
	if err != nil {
		t.Fatal(err)
	}
	srcs := map[string]string{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		srcs[f] = string(raw)
	}
	return srcs
}

// cspDeclaredIn is every *CSP name cspDecl finds in srcs, sorted.
func cspDeclaredIn(srcs map[string]string) []string {
	var names []string
	for _, src := range srcs {
		for _, m := range cspDecl.FindAllStringSubmatch(src, -1) {
			names = append(names, m[1])
		}
	}
	sort.Strings(names)
	return names
}

// cspLiteralSets is every literal policy cspLiteralSet finds in srcs, by "file:line".
func cspLiteralSets(srcs map[string]string) map[string]string {
	out := map[string]string{}
	for file, src := range srcs {
		for _, m := range cspLiteralSet.FindAllStringSubmatchIndex(src, -1) {
			var csp strings.Builder
			for _, lit := range cspLiteralPart.FindAllString(src[m[2]:m[3]], -1) {
				part, err := strconv.Unquote(lit)
				if err != nil {
					part = lit
				}
				csp.WriteString(part)
			}
			out[file+":"+strconv.Itoa(1+strings.Count(src[:m[0]], "\n"))] = csp.String()
		}
	}
	return out
}

// cspDropsInlineStyle: under csp the browser drops every inline style. No style directive
// (style-src, style-src-elem, style-src-attr) carries a source that admits one -- 'unsafe-inline'
// (anywhere), a hash ('sha256-…', 'sha384-…', 'sha512-…'), a nonce ('nonce-…') or 'unsafe-hashes' --
// and either style-src is there and begins with 'self', or no style directive is there at all and
// default-src is 'none': style-src falls back to default-src, so no style of any kind loads. A hash or
// a nonce in another directive (script-src) admits no style. Names and keywords are read in any case,
// as a browser reads them, and a repeated directive is ignored after its first, as a browser does.
// One strictness is deliberate: 'unsafe-inline' is refused anywhere in the policy, even in an ignored
// duplicate or in script-src, where a browser would admit no inline style by it.
func cspDropsInlineStyle(csp string) bool {
	csp = strings.ToLower(csp)
	if strings.Contains(csp, "unsafe-inline") {
		return false
	}
	dirs := map[string][]string{}
	for _, d := range strings.Split(csp, ";") {
		f := strings.Fields(d)
		if len(f) == 0 {
			continue
		}
		if _, seen := dirs[f[0]]; !seen {
			dirs[f[0]] = f[1:]
		}
	}
	styled := false
	for _, name := range []string{"style-src", "style-src-elem", "style-src-attr"} {
		srcs, ok := dirs[name]
		if !ok {
			continue
		}
		styled = true
		for _, src := range srcs {
			if src == "'unsafe-hashes'" || cspInlineSource.MatchString(src) {
				return false
			}
		}
	}
	if srcs, ok := dirs["style-src"]; ok {
		return len(srcs) > 0 && srcs[0] == "'self'"
	}
	if styled {
		return false
	}
	return strings.Join(dirs["default-src"], " ") == "'none'"
}

// cspInlineSource is a source that admits an inline style by its content or its markup: a hash or a nonce.
var cspInlineSource = regexp.MustCompile(`^'(?:sha(?:256|384|512)|nonce)-`)

// TestTemplates_CarryNoInlineStyle is the product-wide net for CSP `style-src 'self'`: every
// page this server renders -- the panel, the operator console, the tap, result and activation
// screens, the public site -- is sent under a policy whose style-src is 'self' with no
// 'unsafe-inline', so the browser DROPS an inline style attribute or <style> block. Such markup is
// a silent defect: the page renders without the rule, and no test that reads the body for words
// notices. (Measured before this net: `style="color:#c00"` on the billing month's <h2> left every
// test green.)
//
// THREE SHAPES REACH THE PAGE: a style attribute, a <style> element, and a templ css component --
// `css name() { … }` used as class={ name() } -- which has neither in its source and still renders
// a <style> block (measured: such a component in notice.templ left the first version of this net
// green). The component is read in the .templ source and as templ.ComponentCSSClass in every .go
// file, generated ones included.
//
// It reads the .templ SOURCES rather than rendered pages, on the TestMarketing_ReachesNoThirdParty
// precedent: a screen no corpus renders is still covered.
//
// THE PREMISE IS PINNED TOO: if a policy ever admitted inline style, this net would be guarding a
// rule that no longer exists, so every policy constant in this package is required to say
// "style-src 'self'" and none may say 'unsafe-inline'. The operator console's policy lives in
// internal/handler/operator and is read from its source.
//
// ANTI-VACUITY: it fails unless it scanned the files named in mustScan (panel, operator, tap and
// public pages), unless every exempt file exists and really holds an inline style (so the regex
// sees the shape real templ writes, and an exemption cannot outlive its reason), and unless the
// regex matches each shape templ accepts.
func TestTemplates_CarryNoInlineStyle(t *testing.T) {
	t.Parallel()

	for _, shape := range []string{
		`<h2 style="color:#c00">`, `<p style='margin:0'>`, `<div style={ s }>`,
		`<div style?={ cond }>`, `<div STYLE = "x">`, `<style>`, `<style media="x">`,
	} {
		if !inlineStyle.MatchString(shape) {
			t.Errorf("the scan does not see %q -- an inline style shape templ accepts", shape)
		}
	}
	for _, prose := range []string{"the six inline style= attributes", "styles", "line-style values"} {
		if inlineStyle.MatchString(prose) {
			t.Errorf("the scan reads prose %q as an inline style", prose)
		}
	}
	for _, shape := range []string{"css mutRed() {", "\tcss tone(c string) {", "css  wide ( ) {"} {
		if !cssComponent.MatchString(shape) {
			t.Errorf("the scan does not see %q -- a templ css component, which renders a <style> block", shape)
		}
	}
	for _, shape := range []string{`templ.Attributes{"aria-current": "true", "style": "color:#c00"}`, "{`style`: s}", `"style" : x`} {
		if !styleKey.MatchString(shape) {
			t.Errorf("the scan does not see %q -- a style key in an attribute map", shape)
		}
	}
	for _, prose := range []string{`"aria-current": "true"`, `class="line-style"`, `"styles": x`} {
		if styleKey.MatchString(prose) {
			t.Errorf("the scan reads %q as a style key", prose)
		}
	}
	for _, prose := range []string{"// the css class above", "\tclass={ css }", "panelcss red() {", "@css.Card()"} {
		if cssComponent.MatchString(prose) {
			t.Errorf("the scan reads %q as a templ css component", prose)
		}
	}

	constCSPs := map[string]string{
		"marketingCSP": marketingCSP, "landingCSP": landingCSP, "signupCSP": signupCSP,
		"adminCSP": adminCSP, "adminScriptedCSP": adminScriptedCSP, "adminLoginCSP": adminLoginCSP,
		"tapCSP": tapCSP, "activationCSP": activationCSP,
		// M16-20: the live QR screen's page.
		"liveScreenCSP": liveScreenCSP,
	}
	policies := map[string]string{
		// The policies the pages are really sent under, computed from the constants above.
		"tapCSPFor(false)": tapCSPFor(false), "tapCSPFor(true)": tapCSPFor(true),
		"activationCSPFor(false)": activationCSPFor(false), "activationCSPFor(true)": activationCSPFor(true),
		`landingCSPFor("", "")`: landingCSPFor("", ""), `landingCSPFor(video, poster)`: landingCSPFor("v.mp4", "p.jpg"),
	}
	for name, csp := range constCSPs {
		policies[name] = csp
	}
	for name, csp := range policies {
		if !strings.Contains(csp, "style-src 'self'") || !cspDropsInlineStyle(csp) {
			t.Errorf("%s = %q: the inline-style net assumes style-src 'self' without 'unsafe-inline'", name, csp)
		}
	}
	operatorSrc := repoFile(t, "internal", "handler", "operator", "render.go")
	if !strings.Contains(operatorSrc, `const operatorCSP = "default-src 'none'; style-src 'self';`) || strings.Contains(operatorSrc, `'unsafe-inline';`) {
		t.Error("internal/handler/operator/render.go: operatorCSP no longer reads style-src 'self' -- the inline-style net assumes it")
	}
	// THE LIST ABOVE IS HAND-KEPT, so it is checked against the sources: every *CSP constant or
	// variable declared in this package must be in constCSPs, and the operator package must declare
	// only operatorCSP -- a new policy cannot be added without this net reading it.
	declared := func(dir ...string) []string { return cspDeclaredIn(cspDirSources(t, dir...)) }
	var listed []string
	for name := range constCSPs {
		listed = append(listed, name)
	}
	sort.Strings(listed)
	if got := declared("internal", "handler"); strings.Join(got, ",") != strings.Join(listed, ",") {
		t.Errorf("internal/handler declares the policies %v, the inline-style net reads %v -- list every *CSP constant", got, listed)
	}
	if got := declared("internal", "handler", "operator"); strings.Join(got, ",") != "operatorCSP" {
		t.Errorf("internal/handler/operator declares the policies %v, the inline-style net reads only operatorCSP", got)
	}
	// A POLICY WRITTEN INTO THE CALL is no declaration the list above reads, so every header write
	// whose policy is a string literal is read from the product's Go and held to the same premise.
	// Today there are two, both on JSON answers (the /app/v1 headers and the live screen's JSON),
	// and both default-src 'none' with no style-src: inline style is dropped there too.
	literals := cspLiteralSets(nonTestGoSource(t, "internal", "cmd"))
	for at, csp := range literals {
		if !cspDropsInlineStyle(csp) {
			t.Errorf("%s sends the policy %q: the inline-style net assumes every policy drops inline style "+
				"(style-src 'self', or no style-src under default-src 'none', and no 'unsafe-inline')", at, csp)
		}
	}
	if len(literals) < 2 {
		t.Errorf("ANTI-VACUITY: %d literal Content-Security-Policy header write(s) found, want the two of "+
			"internal/handler/app.go and internal/handler/livescreen.go -- is the scan reading the call?", len(literals))
	}

	root := filepath.Join("..", "..", "web", "templates")
	scanned := map[string]bool{}
	exemptHits := map[string]int{}
	err := filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		rel, e := filepath.Rel(root, p)
		if e != nil {
			return e
		}
		rel = filepath.ToSlash(rel)
		raw, e := os.ReadFile(p)
		if e != nil {
			return e
		}
		src := string(raw)
		switch {
		case strings.HasSuffix(rel, ".templ"):
			if _, ok := inlineStyleExempt[rel]; ok {
				exemptHits[rel] = len(inlineStyle.FindAllString(src, -1))
				return nil
			}
			scanned[rel] = true
			for i, line := range strings.Split(src, "\n") {
				if hit := inlineStyle.FindString(line); hit != "" {
					t.Errorf("%s:%d carries an inline style (%q).\n"+
						"Every page is served under style-src 'self', so the browser drops it and the "+
						"page renders without the rule. Write the Tailwind utility literally in the "+
						".templ, or a class in input.css's @layer components.", rel, i+1, hit)
				}
				if hit := styleKey.FindString(line); hit != "" {
					t.Errorf("%s:%d puts a style key in an attribute map (%q): spread into an element it is "+
						"an inline style, and style-src 'self' drops it", rel, i+1, strings.TrimSpace(line))
				}
				if cssComponent.MatchString(line) {
					t.Errorf("%s:%d declares a templ css component (%q): a class={ … } that uses it renders "+
						"a <style> block into the page, which style-src 'self' drops. Use a Tailwind utility "+
						"or a class in input.css's @layer components.", rel, i+1, strings.TrimSpace(line))
				}
			}
		case strings.HasSuffix(rel, ".go") && !strings.HasSuffix(rel, "_test.go"):
			scanned[rel] = true
			// templ.ComponentCSSClass is what a css component compiles to, and what hand-written Go
			// could return to a class={ … } to the same effect: RenderCSSItems writes its <style>
			// block. Read in the GENERATED files too, so the compiled output is checked as well as
			// the source the .templ scan reads.
			if strings.Contains(src, "ComponentCSSClass") {
				t.Errorf("%s builds a templ.ComponentCSSClass: rendered through class={ … } it writes a "+
					"<style> block into the page, which style-src 'self' drops", rel)
			}
			if strings.HasSuffix(rel, "_templ.go") {
				// The compiled form of a .templ's Go functions: the same map literal, read again.
				if hit := styleKey.FindString(src); hit != "" {
					t.Errorf("%s puts a style key in an attribute map (%q): spread into an element it is "+
						"an inline style, and style-src 'self' drops it", rel, hit)
				}
				return nil
			}
			// A view type can hand an element its attributes (templ.Attributes spread with
			// `{ attrs... }`), which the .templ scan cannot see. The generated _templ.go files are
			// the .templ files above, compiled.
			if strings.Contains(src, `"style"`) {
				t.Errorf("%s names a \"style\" attribute: an attribute map spread into an element is "+
					"an inline style the .templ scan cannot see, and style-src 'self' drops it", rel)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walking the templates: %v", err)
	}

	for _, want := range []string{
		"pages/billing.templ", "pages/transactions.templ", "pages/manualentry.templ", "pages/review.templ",
		"components/docket.templ", "components/venue.templ", "operatorpages/chrome.templ",
		"pages/tap.templ", "pages/activate.templ", "pages/landing.templ", "pages/view.go",
		"pages/billing_templ.go", "components/notice_templ.go",
	} {
		if !scanned[want] {
			t.Errorf("the inline-style scan did not read %s", want)
		}
	}
	templs := 0
	for f := range scanned {
		if strings.HasSuffix(f, ".templ") {
			templs++
		}
	}
	if templs < 40 {
		t.Errorf("the inline-style scan read %d .templ files, want at least 40 -- is it walking the right tree?", templs)
	}
	var exempt []string
	for f := range inlineStyleExempt {
		exempt = append(exempt, f)
	}
	sort.Strings(exempt)
	for _, f := range exempt {
		if n, ok := exemptHits[f]; !ok || n == 0 {
			t.Errorf("%s is exempt from the inline-style scan but holds no inline style (found=%v, hits=%d): "+
				"drop the exemption", f, ok, n)
		}
	}
}

// TestInlineStyleNet_SeesAVarPolicyAndALiteralHeader is the mutation set of the policy half of
// TestTemplates_CarryNoInlineStyle (the panel redesign's deferred finding, M12-48): a policy declared
// as a var, and a policy written as a literal into the header call, are both read. Each mutant is
// injected into the real package's text; the real text alone is the CONTROL.
func TestInlineStyleNet_SeesAVarPolicyAndALiteralHeader(t *testing.T) {
	t.Parallel()

	handlerSrc := cspDirSources(t, "internal", "handler")
	product := nonTestGoSource(t, "internal", "cmd")
	with := func(base map[string]string, file, add string) map[string]string {
		out := map[string]string{}
		for k, v := range base {
			out[k] = v
		}
		out[file] += add
		return out
	}
	realNames := cspDeclaredIn(handlerSrc)
	realLiterals := cspLiteralSets(product)
	for at, csp := range realLiterals {
		if !cspDropsInlineStyle(csp) {
			t.Fatalf("CONTROL: the real %s already fails (%q)", at, csp)
		}
	}

	declMutants := []struct{ what, add, want string }{
		{"a top-level var", "\nvar embedCSP = \"default-src 'self'; style-src 'self' 'unsafe-inline'\"\n", "embedCSP"},
		{"a typed var", "\nvar typedCSP string = \"style-src 'self'\"\n", "typedCSP"},
		{"a typed const", "\nconst typedConstCSP string = \"style-src 'self'\"\n", "typedConstCSP"},
		{"a grouped var block", "\nvar (\n\tblockCSP = \"style-src 'self'\"\n)\n", "blockCSP"},
	}
	for _, m := range declMutants {
		got := cspDeclaredIn(with(handlerSrc, filepath.Join("..", "..", "internal", "handler", "app.go"), m.add))
		if !slices.Contains(got, m.want) || len(got) != len(realNames)+1 {
			t.Errorf("%s: declared %v, want the real %v and %s", m.what, got, realNames, m.want)
		}
	}

	setMutants := []struct{ what, add string }{
		{"a literal that admits inline style", "\nfunc mut(w http.ResponseWriter) {\n\tw.Header().Set(\"Content-Security-Policy\", \"default-src 'self'; style-src 'self' 'unsafe-inline'\")\n}\n"},
		{"a raw literal through Add, lower-case name", "\nfunc mut(h http.Header) {\n\th.Add(\"content-security-policy\", `default-src 'self'`)\n}\n"},
		{"default-src 'none' with its own style-src", "\nfunc mut(h http.Header) {\n\th.Set(\"Content-Security-Policy\", \"default-src 'none'; style-src *\")\n}\n"},
		// The panel-pins lens (LOW 1): 'self' first no longer ends the read -- a nonce beside it is seen.
		{"style-src 'self' with a nonce", "\nfunc mut(h http.Header) {\n\th.Set(\"Content-Security-Policy\", \"default-src 'none'; style-src 'self' 'nonce-r4nd0m'\")\n}\n"},
		// LOW 2: literals joined by +, across a line, are read as one policy.
		{"a concatenation of literals", "\nfunc mut(h http.Header) {\n\th.Set(\"Content-Security-Policy\", \"default-src 'self'; \" +\n\t\t`style-src 'self' 'unsafe-inline'`)\n}\n"},
	}
	for _, m := range setMutants {
		got := cspLiteralSets(with(product, "internal/handler/app.go", m.add))
		failing := 0
		for _, csp := range got {
			if !cspDropsInlineStyle(csp) {
				failing++
			}
		}
		if len(got) != len(realLiterals)+1 || failing != 1 {
			t.Errorf("%s: %d literal(s), %d failing the premise; want %d and 1", m.what, len(got), failing, len(realLiterals)+1)
		}
	}

	for _, csp := range []string{"default-src 'none'; frame-ancestors 'none'", "default-src 'none'; style-src 'self'", tapCSP, adminCSP,
		// A hash in script-src admits no style (the operator's enroll page sends one).
		"default-src 'none'; style-src 'self'; script-src 'self' 'sha256-AbC='",
		// The panel-pins lens (LOW 1): a name in capitals is read, so a reader without ToLower fails it.
		"DEFAULT-SRC 'NONE'",
		// The panel-pins lens (LOW 2): the first duplicate wins, so the nonce in the second is ignored.
		"default-src 'none'; style-src 'self'; style-src 'self' 'nonce-x'"} {
		if !cspDropsInlineStyle(csp) {
			t.Errorf("cspDropsInlineStyle(%q) = false, want true", csp)
		}
	}
	for _, csp := range []string{"", "default-src 'self'", "default-src 'none'; style-src *", "default-src 'none'; style-src-attr 'unsafe-hashes'",
		"default-src 'none'; style-src 'self' 'unsafe-inline'",
		// The panel-pins lens (LOW 1): each source a browser admits an inline style by, beside 'self'.
		"default-src 'none'; style-src 'self' 'sha256-AbC='", "default-src 'none'; style-src 'self' 'sha384-AbC='",
		"default-src 'none'; style-src 'self' 'sha512-AbC='", "default-src 'none'; style-src 'self' 'nonce-r4nd0m'",
		"default-src 'none'; style-src 'self'; style-src-attr 'unsafe-hashes' 'sha256-AbC='",
		"default-src 'none'; style-src 'self'; style-src-elem 'self' 'nonce-r4nd0m'",
		"DEFAULT-SRC 'none'; STYLE-SRC 'self' 'SHA256-AbC='",
		// The panel-pins lens (LOW 1): a keyword in capitals is read; without ToLower each passes.
		"default-src 'none'; style-src 'self' 'UNSAFE-INLINE'", "default-src 'none'; style-src 'self' 'NONCE-x'",
		// The panel-pins lens (LOW 2): the first duplicate wins, so the 'self' in the second does not save it.
		"default-src 'none'; style-src 'nonce-x'; style-src 'self'"} {
		if cspDropsInlineStyle(csp) {
			t.Errorf("cspDropsInlineStyle(%q) = true, want false", csp)
		}
	}
}
