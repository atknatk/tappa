package email

// The tests of ADR 0022 §8 and its Claim H (email.go's PART I and PART II name
// each one).
//
// 🔴 NO TEST HERE PRINTS A LINK, A CODE, A TOKEN OR A RENDERED BODY. The link is
// §4.7 material and every rendered part contains it, so a failure message names
// the case, a count or a colour — never the string it inspected. The codes are
// drawn fresh from crypto/rand on every run; none is written in this file.

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"html"
	"math"
	"mime"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/domain/signup"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/mail"
)

const testBase = "https://app.taptime.test"

// host253 and host254 are host names of four labels, none longer than 63 bytes,
// one byte inside and one byte past validHostName's 253-byte bound (their lengths
// are asserted in TestRender_RefusesALinkOutsideTheExpectedAddress).
var (
	host253 = strings.Repeat("a", 63) + "." + strings.Repeat("b", 63) + "." + strings.Repeat("c", 63) + "." + strings.Repeat("d", 61)
	host254 = strings.Repeat("a", 63) + "." + strings.Repeat("b", 63) + "." + strings.Repeat("c", 63) + "." + strings.Repeat("d", 62)
)

// randomValue is a fresh code-shaped value: 32 random bytes as unpadded
// base64url, the shape both producers mint.
func randomValue(t *testing.T) string {
	t.Helper()
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		t.Fatalf("crypto/rand: %v", err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// rendered is one message with the link it was rendered for.
type rendered struct {
	kind string
	link string
	msg  mail.Message
}

// renderEach renders EVERY message this package has, in a fixed order: the
// invitation (with the two names), the reset and the password-changed notice (M10
// EM-9; it takes no name, so the names reach it nowhere — the tests that iterate
// over this slice measure that too). A test that walks the slice therefore covers a
// message the day it is added here, which is the point of one helper for all of them.
//
// THE INVITATION IS RENDERED FOR A VERIFIED BUSINESS (M10 EM-7B): that is the only
// case in which nameShown is reached at all, so it is the case every name test here
// measures — the gate still holds on top of the verification. The unverified case
// is TestInvitation_NamesNobodyUnlessTheBusinessIsVerified's.
func renderEach(t *testing.T, employeeName, tenantName string) []rendered {
	t.Helper()
	ctx := context.Background()
	inv := testBase + activatePath + "?" + activateParam + "=" + randomValue(t)
	mi, err := RenderInvitation(ctx, inv, InvitationView{
		BaseURL: testBase, EmployeeName: employeeName, TenantName: tenantName, TenantVerified: true, ValidFor: 7 * 24 * time.Hour,
	})
	if err != nil {
		t.Fatalf("invitation for employee %q, tenant %q: %v", employeeName, tenantName, err)
	}
	rst := testBase + resetPath + "?" + resetParam + "=" + randomValue(t)
	mr, err := RenderPasswordReset(ctx, rst, ResetView{BaseURL: testBase, ValidFor: time.Hour})
	if err != nil {
		t.Fatalf("reset: %v", err)
	}
	sin := testBase + signInPath
	mp, err := RenderPasswordChanged(ctx, sin, PasswordChangedView{BaseURL: testBase})
	if err != nil {
		t.Fatalf("password-changed notice: %v", err)
	}
	// M14-14: the per-identity reset and the person's notice -- every property the other three are held
	// to holds for them too.
	rsp := testBase + resetPath + "?" + resetParam + "=" + randomValue(t)
	mrp, err := RenderPasswordReset(ctx, rsp, ResetView{BaseURL: testBase, ValidFor: time.Hour, EveryBusiness: true})
	if err != nil {
		t.Fatalf("per-identity reset: %v", err)
	}
	mpp, err := RenderPasswordChanged(ctx, sin, PasswordChangedView{BaseURL: testBase, EveryBusiness: true})
	if err != nil {
		t.Fatalf("per-person notice: %v", err)
	}
	// M14-17: the registration's two letters.
	sgv := testBase + signupConfirmPath + "?" + signupConfirmParam + "=" + randomValue(t)
	msv, err := RenderSignupVerification(ctx, sgv, SignupView{BaseURL: testBase, ValidFor: 24 * time.Hour})
	if err != nil {
		t.Fatalf("registration verification: %v", err)
	}
	sgk := testBase + signupConfirmPath + "?" + signupConfirmParam + "=" + randomValue(t)
	msk, err := RenderSignupKnownAddress(ctx, sgk, SignupView{BaseURL: testBase, ValidFor: 24 * time.Hour})
	if err != nil {
		t.Fatalf("registration with a known address: %v", err)
	}
	// M14-15: the manager invitation (the business named, VIES-verified).
	adm := testBase + adminInvitePath + "?" + adminInviteParam + "=" + randomValue(t)
	ma, err := RenderAdminInvitation(ctx, adm, AdminInvitationView{BaseURL: testBase, TenantName: tenantName, TenantVerified: true, ValidFor: 72 * time.Hour})
	if err != nil {
		t.Fatalf("manager invitation for tenant %q: %v", tenantName, err)
	}
	// M14-18: the identity's e-mail verification, held to every property the others are.
	ver := testBase + verifyPath + "?" + verifyParam + "=" + randomValue(t)
	mv, err := RenderEmailVerification(ctx, ver, EmailVerificationView{BaseURL: testBase, ValidFor: 24 * time.Hour})
	if err != nil {
		t.Fatalf("e-mail verification: %v", err)
	}
	// M14-22: the link by e-mail and the notice after it, held to every property the others are.
	lnk := testBase + linkPath + "?" + linkParam + "=" + randomValue(t)
	ml, err := RenderLinkBusinesses(ctx, lnk, LinkBusinessesView{BaseURL: testBase, ValidFor: 24 * time.Hour})
	if err != nil {
		t.Fatalf("link by e-mail: %v", err)
	}
	mn, err := RenderBusinessesAdded(ctx, sin, BusinessesAddedView{BaseURL: testBase, Count: 2})
	if err != nil {
		t.Fatalf("businesses-added notice: %v", err)
	}
	// T173: the sign-in address change's letters -- the link, the linkless note, and the old address's
	// notice in both shapes -- held to every property the others are.
	chg := testBase + changeEmailPath + "?" + changeEmailParam + "=" + randomValue(t)
	mc, err := RenderEmailChange(ctx, chg, EmailChangeView{BaseURL: testBase, ValidFor: 24 * time.Hour})
	if err != nil {
		t.Fatalf("address change: %v", err)
	}
	mct, err := RenderEmailChangeTaken(ctx, sin, PasswordChangedView{BaseURL: testBase})
	if err != nil {
		t.Fatalf("address change, address taken: %v", err)
	}
	und := testBase + undoEmailPath + "?" + undoEmailParam + "=" + randomValue(t)
	mu, err := RenderEmailChanged(ctx, und, EmailChangedView{BaseURL: testBase, Undo: true, ChangedAt: emailChangedAt, ValidFor: 7 * 24 * time.Hour})
	if err != nil {
		t.Fatalf("address changed, undo: %v", err)
	}
	mun, err := RenderEmailChanged(ctx, sin, EmailChangedView{BaseURL: testBase, ChangedAt: emailChangedAt})
	if err != nil {
		t.Fatalf("address changed, no undo: %v", err)
	}
	// M16-37: the owners' notice of an employee's deletion request (the employee named, through nameShown).
	mdr, err := RenderDeletionRequested(ctx, sin, DeletionRequestedView{BaseURL: testBase, EmployeeName: employeeName, RequestedAt: emailChangedAt})
	if err != nil {
		t.Fatalf("deletion request notice for employee %q: %v", employeeName, err)
	}
	// M16-51: the staff app password's link and its notice (the business verified, so the names reach
	// nameShown), held to every property the others are.
	spl := testBase + staffPasswordPath + "?" + staffPasswordParam + "=" + randomValue(t)
	msl, err := RenderStaffPasswordLink(ctx, spl, StaffPasswordLinkView{BaseURL: testBase, EmployeeName: employeeName,
		BusinessName: tenantName, BusinessVerified: true, ValidFor: time.Hour})
	if err != nil {
		t.Fatalf("staff password link for employee %q, tenant %q: %v", employeeName, tenantName, err)
	}
	sps := testBase + staffPasswordPath
	mss, err := RenderStaffPasswordSet(ctx, sps, StaffPasswordSetView{BaseURL: testBase, EmployeeName: employeeName,
		BusinessName: tenantName, BusinessVerified: true})
	if err != nil {
		t.Fatalf("staff password notice for employee %q, tenant %q: %v", employeeName, tenantName, err)
	}
	// M16-55: the business deletion request's receipt (to the requester; its link is the page) and the other
	// owners' notice (the sign-in), the business VIES-verified so its name reaches nameShown.
	adl := testBase + accountDeletionPath
	mbr, err := RenderBusinessDeletionRequested(ctx, adl, BusinessDeletionView{BaseURL: testBase, BusinessName: tenantName,
		BusinessVerified: true, RequestedAt: emailChangedAt})
	if err != nil {
		t.Fatalf("business deletion receipt for tenant %q: %v", tenantName, err)
	}
	mbo, err := RenderBusinessDeletionOwners(ctx, sin, BusinessDeletionView{BaseURL: testBase, BusinessName: tenantName,
		BusinessVerified: true, RequestedAt: emailChangedAt})
	if err != nil {
		t.Fatalf("business deletion owners' notice for tenant %q: %v", tenantName, err)
	}
	return []rendered{{"invitation", inv, mi}, {"reset", rst, mr}, {"password changed", sin, mp},
		{"reset, every business", rsp, mrp}, {"password changed, every business", sin, mpp},
		{"registration verification", sgv, msv}, {"registration, known address", sgk, msk}, {"manager invitation", adm, ma},
		{"e-mail verification", ver, mv}, {"link by e-mail", lnk, ml}, {"businesses added", sin, mn},
		{"address change", chg, mc}, {"address change, taken", sin, mct},
		{"address changed, undo", und, mu}, {"address changed, no undo", sin, mun},
		{"deletion requested", sin, mdr}, {"staff password link", spl, msl}, {"staff password set", sps, mss},
		{"business deletion receipt", adl, mbr}, {"business deletion owners", sin, mbo}}
}

// hostileNames are names an open signup lets an attacker choose. Each must be
// withheld. The comment on each says which rule refuses it.
var hostileNames = []string{
	"https://evil.example/login",   // ':' and '/'
	"evil.example",                 // a dot between two labels
	"Pay at www.evil.example now",  // dotted run inside prose
	"evil .example",                // a dot followed by a letter
	"evil.-example",                // a dot followed by '-'
	"192.0.2.1",                    // IP literal (and no letter)
	"Kebab 192.0.2.1",              // IP literal inside a name
	"help@evil.example",            // '@'
	"javascript:alert(1)",          // ':'
	"<script>alert(1)</script>",    // '<', '>', '/'
	"<img src=x onerror=alert(1)>", // '<', '=', '>'
	`Bar "The Spot"`,               // '"'
	"Kebab \u202eelpmaxe.live",     // bidi override (and a dot)
	"evil\u200bexample",            // zero-width space (a format character)
	"Line\r\nBcc: x@evil.example",  // CR, LF
	"Line\u2028Two",                // U+2028
	"Line\u2029Two",                // U+2029
	"Line\u0085Two",                // NEL
	"Tab\tName",                    // TAB
	"\u00a0Spaced\u00a0",           // NBSP is not U+0020
	"evil\u3002example",            // IDEOGRAPHIC FULL STOP
	"evil\uff0eexample",            // FULLWIDTH FULL STOP
	"evil\uff61example",            // HALFWIDTH IDEOGRAPHIC FULL STOP
	"evil\ufe52example",            // SMALL FULL STOP
	"evil\u2024example",            // ONE DOT LEADER
	// Look-alike dots that are punctuation (not a label separator for the detector
	// or for IDNA) — withheld only because punctuation is not on the list.
	"evil" + string(rune(0x00B7)) + "example", // MIDDLE DOT
	"evil" + string(rune(0x30FB)) + "example", // KATAKANA MIDDLE DOT
	"evil" + string(rune(0x2027)) + "example", // HYPHENATION POINT
	"...",                                    // no letter
	"- 21 (!)",                               // no letter, and nothing else wrong
	strings.Repeat("a", maxShownNameRunes+1), // longer than any stored name
	"Kebab\u00adFactory",                     // soft hyphen (a format character)
	"Ka\xffbab",                              // invalid UTF-8
}

// nfkcDots are the code points other than "." whose NFKC form holds "." or
// U+3002 — measured over Unicode 16.0 with Python's unicodedata (M10 EM-4 card).
// Python's IDNA 2003 codec turns "evil<c>example" into "evil.example" for five of
// them; nameShown must withhold every one between two labels.
var nfkcDots = []rune{
	0x2024, 0x2025, 0x2026,
	0x2488, 0x2489, 0x248A, 0x248B, 0x248C, 0x248D, 0x248E, 0x248F, 0x2490, 0x2491,
	0x2492, 0x2493, 0x2494, 0x2495, 0x2496, 0x2497, 0x2498, 0x2499, 0x249A, 0x249B,
	0x3002, 0x33C2, 0x33C7, 0x33D8, 0xFE12, 0xFE19, 0xFE30, 0xFE52, 0xFF0E, 0xFF61,
	0x1F100,
}

// dotClass is "." and the five characters Python's IDNA 2003 codec folds into a
// label separator (measured: it turns "evil"+c+"example" into "evil.example" for
// each).
const dotClass = `[.\x{3002}\x{FF0E}\x{FF61}\x{FE52}\x{2024}]`

// linkifiers is OUR detector of text a mail client might turn into a link. It is
// deliberately broad — any scheme, any "//", any "@", and any run of two labels
// joined by a dot-like character — because what clients actually link is not
// measured (ADR 0022 counted limit 22). Its own control:
// TestLinkifiable_CatchesWhatItExistsToCatch.
var linkifiers = []*regexp.Regexp{
	regexp.MustCompile(`(?i)(?:[a-z][a-z0-9+.-]*:)?//`),
	regexp.MustCompile(`(?i)\b(?:mailto|tel|sms|callto|data|javascript|vbscript|file|ftp|ftps|news|irc|xmpp|geo|maps|whatsapp|skype):`),
	regexp.MustCompile(`[\p{L}\p{N}_-]+(?:` + dotClass + `[\p{L}\p{N}_-]+)+`),
	regexp.MustCompile(`@`),
}

func linkifiableRuns(s string) int {
	n := 0
	for _, re := range linkifiers {
		n += len(re.FindAllStringIndex(s, -1))
	}
	return n
}

// absoluteURL counts absolute and protocol-relative URL starts.
var absoluteURL = regexp.MustCompile(`(?i)(?:\b[a-z][a-z0-9+.-]*:)?//`)

// --- a small walker over the HTML this package renders ---------------------------

type element struct {
	name  string
	attrs map[string]string
}

var (
	tagRE         = regexp.MustCompile(`<(/?)([a-zA-Z][a-zA-Z0-9]*)([^>]*)>`)
	declarationRE = regexp.MustCompile(`<![^>]*>`)
	attrRE        = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9-]*)="([^"]*)"`)
)

var voidElements = map[string]bool{"meta": true, "br": true, "img": true, "link": true, "input": true, "hr": true}

// walkHTML calls text for every non-blank text node with its open elements, and
// returns how many times each element was opened. templ escapes '<' and '>' in
// text and attribute values, so a '>' only ever ends a tag here.
func walkHTML(t *testing.T, doc string, text func(stack []element, s string)) map[string]int {
	t.Helper()
	opened := map[string]int{}
	var stack []element
	// The doctype is a declaration, not an element or text.
	doc = declarationRE.ReplaceAllString(doc, "")
	pos := 0
	emit := func(s string) {
		if strings.TrimSpace(s) != "" && text != nil {
			text(stack, html.UnescapeString(s))
		}
	}
	for _, m := range tagRE.FindAllStringSubmatchIndex(doc, -1) {
		emit(doc[pos:m[0]])
		pos = m[1]
		closing := doc[m[2]:m[3]] == "/"
		name := strings.ToLower(doc[m[4]:m[5]])
		rest := doc[m[6]:m[7]]
		if closing {
			for i := len(stack) - 1; i >= 0; i-- {
				if stack[i].name == name {
					stack = stack[:i]
					break
				}
			}
			continue
		}
		opened[name]++
		attrs := map[string]string{}
		for _, a := range attrRE.FindAllStringSubmatch(rest, -1) {
			attrs[strings.ToLower(a[1])] = html.UnescapeString(a[2])
		}
		if voidElements[name] || strings.HasSuffix(strings.TrimSpace(rest), "/") {
			continue
		}
		stack = append(stack, element{name, attrs})
	}
	emit(doc[pos:])
	return opened
}

// visibleText is the HTML's text nodes, unescaped, outside <head>.
func visibleText(t *testing.T, doc string) string {
	t.Helper()
	var b strings.Builder
	walkHTML(t, doc, func(stack []element, s string) {
		for _, e := range stack {
			if e.name == "head" {
				return
			}
		}
		b.WriteString(s)
		b.WriteString("\n")
	})
	return b.String()
}

func styleOf(e element) map[string]string {
	out := map[string]string{}
	for _, decl := range strings.Split(e.attrs["style"], ";") {
		k, v, ok := strings.Cut(decl, ":")
		if ok {
			out[strings.ToLower(strings.TrimSpace(k))] = strings.TrimSpace(v)
		}
	}
	return out
}

// hrefs returns every href value in the document.
func hrefs(t *testing.T, doc string) []string {
	t.Helper()
	var out []string
	for _, m := range tagRE.FindAllStringSubmatch(doc, -1) {
		for _, a := range attrRE.FindAllStringSubmatch(m[3], -1) {
			if strings.EqualFold(a[1], "href") {
				out = append(out, html.UnescapeString(a[2]))
			}
		}
	}
	return out
}

// --- the URL ------------------------------------------------------------------------

// TestRender_EachPartCarriesExactlyOneAbsoluteURL — ADR 0022 §8: exactly one
// literal absolute URL, the action link. DECISION: the parts are counted
// SEPARATELY, and each must carry the link exactly once — the HTML in its one
// href (the visible text holds no URL; the text part is where the link can be
// copied), the text part on its own line.
func TestRender_EachPartCarriesExactlyOneAbsoluteURL(t *testing.T) {
	names := append([]string{"Maria Borg", "Ħal Għaxaq Kebabs Ltd."}, hostileNames...)
	for _, name := range names {
		for _, r := range renderEach(t, name, name) {
			if !strings.HasPrefix(r.link, testBase+"/") {
				t.Fatalf("%s: the test built a link outside its own base", r.kind)
			}
			if n := len(absoluteURL.FindAllString(r.msg.HTML, -1)); n != 1 {
				t.Errorf("%s, name %q: the HTML carries %d absolute URL(s), want exactly 1", r.kind, name, n)
			}
			if n := len(absoluteURL.FindAllString(r.msg.Text, -1)); n != 1 {
				t.Errorf("%s, name %q: the text part carries %d absolute URL(s), want exactly 1", r.kind, name, n)
			}
			hs := hrefs(t, r.msg.HTML)
			if len(hs) != 1 || hs[0] != r.link {
				t.Errorf("%s, name %q: %d href(s); want exactly one, equal to the link", r.kind, name, len(hs))
			}
			if n := strings.Count(r.msg.HTML, r.link); n != 1 {
				t.Errorf("%s, name %q: the link occurs %d time(s) in the HTML, want 1 (the href)", r.kind, name, n)
			}
			if n := strings.Count(r.msg.Text, r.link); n != 1 {
				t.Errorf("%s, name %q: the link occurs %d time(s) in the text part, want 1", r.kind, name, n)
			}
			if !strings.Contains(r.msg.Text, "\n"+r.link+"\n") {
				t.Errorf("%s: the link does not stand alone on its own line in the text part", r.kind)
			}
		}
	}
}

// TestRender_RefusesALinkOutsideTheExpectedAddress — the "only at the expected
// root" half: the link must be BaseURL + path + "?<param>=" + a base64url value.
func TestRender_RefusesALinkOutsideTheExpectedAddress(t *testing.T) {
	ctx := context.Background()
	v := randomValue(t)
	if len(host253) != 253 || len(host254) != 254 {
		t.Fatalf("the length fixtures are %d and %d bytes, want 253 and 254", len(host253), len(host254))
	}
	inv := func(base, link string) error {
		_, err := RenderInvitation(ctx, link, InvitationView{BaseURL: base, EmployeeName: "Maria", TenantName: "Kebab Factory", ValidFor: 7 * 24 * time.Hour})
		return err
	}
	rst := func(base, link string) error {
		_, err := RenderPasswordReset(ctx, link, ResetView{BaseURL: base, ValidFor: time.Hour})
		return err
	}
	tests := []struct {
		name string
		call func(base, link string) error
		base string
		link string
		want error // nil: accepted
	}{
		// controls: accepted shapes
		{"invitation", inv, testBase, testBase + "/activate?code=" + v, nil},
		{"reset", rst, testBase, testBase + "/admin/reset/new?t=" + v, nil},
		{"base with a trailing slash", inv, testBase + "/", testBase + "/activate?code=" + v, nil},
		{"base with a path", inv, testBase + "/app", testBase + "/app/activate?code=" + v, nil},
		{"plain http dev base with a port", inv, "http://localhost:8080", "http://localhost:8080/activate?code=" + v, nil},
		{"plain http on 127.0.0.1", inv, "http://127.0.0.1:8080", "http://127.0.0.1:8080/activate?code=" + v, nil},
		{"plain http under .localhost", inv, "http://app.localhost", "http://app.localhost/activate?code=" + v, nil},
		{"https with a port", rst, testBase + ":8443", testBase + ":8443/admin/reset/new?t=" + v, nil},
		// the link
		{"another host", inv, testBase, "https://evil.example/activate?code=" + v, ErrLink},
		{"a look-alike host", inv, testBase, testBase + ".evil.example/activate?code=" + v, ErrLink},
		{"another path", inv, testBase, testBase + "/admin/reset/new?code=" + v, ErrLink},
		{"the invitation's path on the reset", rst, testBase, testBase + "/activate?t=" + v, ErrLink},
		{"another parameter", inv, testBase, testBase + "/activate?t=" + v, ErrLink},
		// Only '&' and '=' are outside base64url here, so this row is refused for the
		// second parameter itself and nothing else.
		{"a second parameter", inv, testBase, testBase + "/activate?code=" + v + "&next=x", ErrLink},
		{"a fragment", inv, testBase, testBase + "/activate?code=" + v + "#x", ErrLink},
		{"a quote", inv, testBase, testBase + "/activate?code=" + v + `"`, ErrLink},
		{"markup", inv, testBase, testBase + "/activate?code=" + v + "<b>", ErrLink},
		{"a space", inv, testBase, testBase + "/activate?code=" + v + " x", ErrLink},
		{"a percent escape", inv, testBase, testBase + "/activate?code=" + v + "%2F", ErrLink},
		{"a second URL in the value", inv, testBase, testBase + "/activate?code=https://evil.example", ErrLink},
		{"an empty value", inv, testBase, testBase + "/activate?code=", ErrLink},
		{"a value past the bound", inv, testBase, testBase + "/activate?code=" + strings.Repeat("a", maxLinkValue+1), ErrLink},
		{"a relative link", inv, testBase, "/activate?code=" + v, ErrLink},
		{"upper-case scheme in the link only", inv, testBase, "HTTPS://app.taptime.test/activate?code=" + v, ErrLink},
		// the base
		{"an empty base", inv, "", "/activate?code=" + v, ErrBaseURL},
		{"a relative base", inv, "app.taptime.test", "app.taptime.test/activate?code=" + v, ErrBaseURL},
		{"another scheme", inv, "ftp://app.taptime.test", "ftp://app.taptime.test/activate?code=" + v, ErrBaseURL},
		{"javascript", inv, "javascript:alert(1)", "javascript:alert(1)/activate?code=" + v, ErrBaseURL},
		{"user info", inv, "https://user@app.taptime.test", "https://user@app.taptime.test/activate?code=" + v, ErrBaseURL},
		{"a query in the base", inv, testBase + "?x=1", testBase + "?x=1/activate?code=" + v, ErrBaseURL},
		{"an empty query in the base", inv, testBase + "/a?", testBase + "/a?/activate?code=" + v, ErrBaseURL},
		{"a fragment in the base", inv, testBase + "#x", testBase + "#x/activate?code=" + v, ErrBaseURL},
		{"a double slash in the path", inv, testBase + "//x", testBase + "//x/activate?code=" + v, ErrBaseURL},
		{"an escaped path", inv, testBase + "/a%2Fb", testBase + "/a%2Fb/activate?code=" + v, ErrBaseURL},
		{"upper-case scheme", inv, "HTTPS://app.taptime.test", "HTTPS://app.taptime.test/activate?code=" + v, ErrBaseURL},
		{"a quote in the base", inv, testBase + `"`, testBase + `"/activate?code=` + v, ErrBaseURL},
		// url.Parse accepts these in a path and the parse equals the input, so only
		// the byte set refuses them: a space would cut the copied link in two.
		{"a space in the base path", inv, testBase + "/a b", testBase + "/a b/activate?code=" + v, ErrBaseURL},
		{"an apostrophe in the base path", inv, testBase + "/a'b", testBase + "/a'b/activate?code=" + v, ErrBaseURL},
		{"an ampersand in the base path", inv, testBase + "/a&b", testBase + "/a&b/activate?code=" + v, ErrBaseURL},
		{"a scheme with no host", inv, "https:///x", "https:///x/activate?code=" + v, ErrBaseURL},
		// The host is a name, not merely a non-empty Host field (security review).
		{"a port and no host name", inv, "https://:443", "https://:443/activate?code=" + v, ErrBaseURL},
		{"a lone hyphen as the host", inv, "https://-", "https://-/activate?code=" + v, ErrBaseURL},
		{"a label ending in a hyphen", inv, "https://app-.taptime.test", "https://app-.taptime.test/activate?code=" + v, ErrBaseURL},
		{"an empty label", inv, "https://app..taptime.test", "https://app..taptime.test/activate?code=" + v, ErrBaseURL},
		{"an underscore in the host", inv, "https://app_x.taptime.test", "https://app_x.taptime.test/activate?code=" + v, ErrBaseURL},
		{"an empty port", inv, testBase + ":", testBase + ":/activate?code=" + v, ErrBaseURL},
		{"port zero", inv, testBase + ":0", testBase + ":0/activate?code=" + v, ErrBaseURL},
		{"a port past 65535", inv, testBase + ":65536", testBase + ":65536/activate?code=" + v, ErrBaseURL},
		// Plain http only on loopback (security review decision): elsewhere the code
		// would cross the network in clear text.
		{"plain http on a public name", inv, "http://taptime.mt", "http://taptime.mt/activate?code=" + v, ErrBaseURL},
		{"plain http on a public address", rst, "http://192.0.2.1", "http://192.0.2.1/admin/reset/new?t=" + v, ErrBaseURL},
		{"plain http on a name that only starts with localhost", inv, "http://localhost.evil.example", "http://localhost.evil.example/activate?code=" + v, ErrBaseURL},
		// "Loopback" is exactly localhost, a name UNDER ".localhost", or an IPv4
		// address in 127.0.0.0/8 — not a name that merely starts with "127.", not
		// one that ends in "localhost" without the dot, and not a private address.
		{"plain http on a name that starts with a loopback address", inv, "http://127.0.0.1.evil.example", "http://127.0.0.1.evil.example/activate?code=" + v, ErrBaseURL},
		{"plain http on a name that starts with 127.", inv, "http://127.evil.example", "http://127.evil.example/activate?code=" + v, ErrBaseURL},
		{"plain http on a name ending in localhost without the dot", inv, "http://evillocalhost", "http://evillocalhost/activate?code=" + v, ErrBaseURL},
		{"plain http on a private 10/8 address", inv, "http://10.0.0.1", "http://10.0.0.1/activate?code=" + v, ErrBaseURL},
		{"plain http on a private 192.168/16 address with a port", rst, "http://192.168.1.10:8080", "http://192.168.1.10:8080/admin/reset/new?t=" + v, ErrBaseURL},
		// The label rules, each at its own bound (controls with the bound itself
		// above the refusals would let an off-by-one through; see the two accepted
		// rows below).
		{"a label starting with a hyphen", inv, "https://-app.taptime.test", "https://-app.taptime.test/activate?code=" + v, ErrBaseURL},
		{"a 64-byte label", inv, "https://" + strings.Repeat("a", 64) + ".taptime.test", "https://" + strings.Repeat("a", 64) + ".taptime.test/activate?code=" + v, ErrBaseURL},
		{"a 254-byte host of 63-byte labels", inv, "https://" + host254, "https://" + host254 + "/activate?code=" + v, ErrBaseURL},
		{"a 63-byte label (control)", inv, "https://" + strings.Repeat("a", 63) + ".taptime.test", "https://" + strings.Repeat("a", 63) + ".taptime.test/activate?code=" + v, nil},
		{"a 253-byte host (control)", inv, "https://" + host253, "https://" + host253 + "/activate?code=" + v, nil},
		// KNOWN LIMIT, measured: the host rule is a SYNTAX rule; an IPv4-shaped name
		// is not checked as an address. Turns red if that changes, so the text is
		// updated with it.
		{"known limit: an out-of-range IPv4-shaped host", inv, "https://999.999.999.999", "https://999.999.999.999/activate?code=" + v, nil},
		{"known limit: a three-part IPv4-shaped host", inv, "https://1.2.3", "https://1.2.3/activate?code=" + v, nil},
		{"an IPv6 literal (brackets are outside the byte set)", inv, "http://[::1]:8080", "http://[::1]:8080/activate?code=" + v, ErrBaseURL},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.call(tc.base, tc.link)
			switch {
			case tc.want == nil && err != nil:
				t.Fatalf("refused a valid link: %v", err)
			case tc.want != nil && !errors.Is(err, tc.want):
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
	// A refusal returns an empty Message, never a partly filled one.
	m, err := RenderInvitation(ctx, "https://evil.example/activate?code="+v, InvitationView{BaseURL: testBase, ValidFor: time.Hour})
	if err == nil || m != (mail.Message{}) {
		t.Fatal("a refused link did not return an error and an empty Message")
	}
}

// TestRender_AcceptsTheResetLinkAdminauthMints drives the producer the reset
// e-mail will receive its link from: the base the reset handler builds
// (BaseURL trimmed + "/admin/reset/new") through adminauth's own Link.
func TestRender_AcceptsTheResetLinkAdminauthMints(t *testing.T) {
	for _, base := range []string{testBase, testBase + "/"} {
		link := adminauth.IssuedReset{Token: adminauth.ParseResetToken(randomValue(t))}.
			Link(strings.TrimRight(base, "/") + "/admin/reset/new")
		if _, err := RenderPasswordReset(context.Background(), link, ResetView{BaseURL: base, ValidFor: adminauth.ResetTTL}); err != nil {
			t.Errorf("base with trailing slash %v: the link adminauth mints was refused: %v",
				strings.HasSuffix(base, "/"), err)
		}
	}
}

// TestRender_AcceptsTheVerificationLinkAdminauthMints holds this package's verifyPath / verifyParam to
// internal/adminauth's (M14-18): the link the account page mails is the one this renderer accepts, and
// a link to any other path is refused.
func TestRender_AcceptsTheVerificationLinkAdminauthMints(t *testing.T) {
	if adminauth.VerifyPath != verifyPath || adminauth.VerifyParam != verifyParam {
		t.Fatalf("adminauth mints %s?%s=, this package checks %s?%s=", adminauth.VerifyPath, adminauth.VerifyParam, verifyPath, verifyParam)
	}
	link := testBase + adminauth.VerifyPath + "?" + adminauth.VerifyParam + "=" + randomValue(t)
	if _, err := RenderEmailVerification(context.Background(), link, EmailVerificationView{BaseURL: testBase, ValidFor: 24 * time.Hour}); err != nil {
		t.Errorf("the link adminauth mints was refused: %v", err)
	}
	if _, err := RenderEmailVerification(context.Background(), testBase+resetPath+"?t="+randomValue(t), EmailVerificationView{BaseURL: testBase, ValidFor: time.Hour}); err == nil {
		t.Error("CONTROL: a reset link passed as a verification link")
	}
}

// TestRender_AcceptsTheLinkBusinessesLinkAdminauthMints holds this package's linkPath / linkParam to
// internal/adminauth's LinkPath / LinkParam (M14-22): the link adminauth mints renders, and another
// page's link -- the verification's -- is refused.
func TestRender_AcceptsTheLinkBusinessesLinkAdminauthMints(t *testing.T) {
	if adminauth.LinkPath != linkPath || adminauth.LinkParam != linkParam {
		t.Fatalf("adminauth mints %s?%s=, this package checks %s?%s=", adminauth.LinkPath, adminauth.LinkParam, linkPath, linkParam)
	}
	link := testBase + adminauth.LinkPath + "?" + adminauth.LinkParam + "=" + randomValue(t)
	m, err := RenderLinkBusinesses(context.Background(), link, LinkBusinessesView{BaseURL: testBase, ValidFor: 24 * time.Hour})
	if err != nil {
		t.Fatalf("the link adminauth mints was refused: %v", err)
	}
	if !strings.Contains(m.Text, link) || m.Subject != subjectLinkBusinesses {
		t.Error("the letter does not carry its link or its subject")
	}
	// The third eye's DÜŞÜK (2026-10-29): what the press does to the other businesses' sign-ins, said
	// before it is pressed.
	if !strings.Contains(m.Text, "own passwords stop working, and any device signed in to them") {
		t.Error("the letter does not say the old passwords stop working and their devices are signed out")
	}
	if _, err := RenderLinkBusinesses(context.Background(), testBase+verifyPath+"?t="+randomValue(t), LinkBusinessesView{BaseURL: testBase, ValidFor: time.Hour}); err == nil {
		t.Error("CONTROL: a verification link passed as a link link")
	}
}

// emailChangedAt is the address change's instant in renderEach, and emailChangedWhen the words the notice
// prints for it (UTC -- the identity has no business's zone).
var emailChangedAt = time.Date(2026, 11, 13, 14, 3, 0, 0, time.FixedZone("Malta", 3600))

const emailChangedWhen = "13 November 2026 at 13:03 UTC"

// TestRender_AcceptsTheEmailChangeLinksAdminauthMints holds this package's two copies of the address
// change's paths to internal/adminauth's (T173): the links adminauth mints render, each refuses the
// other's link, and the notice's two shapes take only their own link (the undo link, or the sign-in
// page when no undo link was written).
func TestRender_AcceptsTheEmailChangeLinksAdminauthMints(t *testing.T) {
	ctx := context.Background()
	if adminauth.ChangeEmailPath != changeEmailPath || adminauth.ChangeEmailParam != changeEmailParam ||
		adminauth.UndoEmailPath != undoEmailPath || adminauth.UndoEmailParam != undoEmailParam {
		t.Fatalf("adminauth mints %s / %s, this package checks %s / %s", adminauth.ChangeEmailPath, adminauth.UndoEmailPath, changeEmailPath, undoEmailPath)
	}
	chg := testBase + adminauth.ChangeEmailPath + "?" + adminauth.ChangeEmailParam + "=" + randomValue(t)
	und := testBase + adminauth.UndoEmailPath + "?" + adminauth.UndoEmailParam + "=" + randomValue(t)
	sin := testBase + signInPath
	if _, err := RenderEmailChange(ctx, chg, EmailChangeView{BaseURL: testBase, ValidFor: 24 * time.Hour}); err != nil {
		t.Errorf("the change link adminauth mints was refused: %v", err)
	}
	if _, err := RenderEmailChange(ctx, und, EmailChangeView{BaseURL: testBase, ValidFor: 24 * time.Hour}); err == nil {
		t.Error("CONTROL: an undo link passed as a change link")
	}
	m, err := RenderEmailChanged(ctx, und, EmailChangedView{BaseURL: testBase, Undo: true, ChangedAt: emailChangedAt, ValidFor: 7 * 24 * time.Hour})
	if err != nil {
		t.Fatalf("the undo link adminauth mints was refused: %v", err)
	}
	if !strings.Contains(m.Text, "within 7 days") || !strings.Contains(m.Text, emailChangedWhen) {
		t.Error("the notice with an undo link does not state its date and its seven days")
	}
	if _, err := RenderEmailChanged(ctx, chg, EmailChangedView{BaseURL: testBase, Undo: true, ChangedAt: emailChangedAt, ValidFor: time.Hour}); err == nil {
		t.Error("CONTROL: a change link passed as an undo link")
	}
	if _, err := RenderEmailChanged(ctx, und, EmailChangedView{BaseURL: testBase, ChangedAt: emailChangedAt}); err == nil {
		t.Error("the notice without an undo link took an undo link")
	}
	m, err = RenderEmailChanged(ctx, sin, EmailChangedView{BaseURL: testBase, ChangedAt: emailChangedAt})
	if err != nil {
		t.Fatalf("the notice without an undo link refused the sign-in page: %v", err)
	}
	if strings.Contains(m.Text, "within") || !strings.Contains(m.Text, "can no longer undo it") {
		t.Error("the notice without an undo link speaks of a time to undo, or does not say it cannot")
	}
	if _, err := RenderEmailChangeTaken(ctx, chg, PasswordChangedView{BaseURL: testBase}); err == nil {
		t.Error("the linkless note took a change link")
	}
}

// TestBusinessesAdded_CountsAndNamesNothing (M14-22): the notice after the link counts the businesses
// added -- singular and plural -- names none, carries the sign-in page as its one link, and refuses a
// count below one (no notice is sent for nothing).
func TestBusinessesAdded_CountsAndNamesNothing(t *testing.T) {
	ctx := context.Background()
	sin := testBase + signInPath
	for n, want := range map[int]string{1: "1 business was just added", 3: "3 businesses were just added"} {
		m, err := RenderBusinessesAdded(ctx, sin, BusinessesAddedView{BaseURL: testBase, Count: n})
		if err != nil {
			t.Fatalf("%d: %v", n, err)
		}
		if !strings.Contains(m.Text, want) || !strings.Contains(m.HTML, want) || m.Subject != subjectBusinessesAdded {
			t.Errorf("%d: the notice does not say %q", n, want)
		}
		if strings.Count(m.Text, "://") != 1 || strings.Contains(m.Text, "?") {
			t.Errorf("%d: the notice carries more than the sign-in page", n)
		}
	}
	if _, err := RenderBusinessesAdded(ctx, sin, BusinessesAddedView{BaseURL: testBase, Count: 0}); err != ErrCount {
		t.Errorf("a notice for nothing: %v, want ErrCount", err)
	}
	if _, err := RenderBusinessesAdded(ctx, sin+"?t=x", BusinessesAddedView{BaseURL: testBase, Count: 1}); err == nil {
		t.Error("CONTROL: a link with a query passed as the sign-in page")
	}
}

// TestRender_RefusesASignInLinkOutsideTheSignInPage — the notice's own link check
// (M10 EM-9; EM-4's hand-off: "its own link check — the sign-in page's address, no
// query and no token; checkLink's ?<param>= shape does not fit, a separate check on
// validBase is needed"). The link must be EXACTLY the base + "/admin/login".
func TestRender_RefusesASignInLinkOutsideTheSignInPage(t *testing.T) {
	ctx := context.Background()
	v := randomValue(t)
	notice := func(base, link string) error {
		_, err := RenderPasswordChanged(ctx, link, PasswordChangedView{BaseURL: base})
		return err
	}
	tests := []struct {
		name string
		base string
		link string
		want error // nil: accepted
	}{
		// controls: accepted shapes, the same bases the other two messages accept
		{"the sign-in page", testBase, testBase + "/admin/login", nil},
		{"a base with a trailing slash", testBase + "/", testBase + "/admin/login", nil},
		{"a base with a path", testBase + "/app", testBase + "/app/admin/login", nil},
		{"https with a port", testBase + ":8443", testBase + ":8443/admin/login", nil},
		{"the plain http dev base", "http://localhost:8080", "http://localhost:8080/admin/login", nil},
		// a credential or a query where none may be
		{"a reset token as a query", testBase, testBase + "/admin/login?t=" + v, ErrLink},
		{"an activation code as a query", testBase, testBase + "/admin/login?code=" + v, ErrLink},
		{"any query", testBase, testBase + "/admin/login?next=/admin", ErrLink},
		{"an empty query", testBase, testBase + "/admin/login?", ErrLink},
		{"a fragment", testBase, testBase + "/admin/login#x", ErrLink},
		{"a path parameter", testBase, testBase + "/admin/login;t=" + v, ErrLink},
		// another page
		{"the reset page with a token", testBase, testBase + "/admin/reset/new?t=" + v, ErrLink},
		{"the activation page with a code", testBase, testBase + "/activate?code=" + v, ErrLink},
		{"the recovery form", testBase, testBase + "/admin/reset", ErrLink},
		{"a trailing slash on the path", testBase, testBase + "/admin/login/", ErrLink},
		{"a longer path", testBase, testBase + "/admin/login/choose", ErrLink},
		{"an upper-case path", testBase, testBase + "/ADMIN/LOGIN", ErrLink},
		{"the base alone", testBase, testBase, ErrLink},
		{"the base's path dropped", testBase + "/app", testBase + "/admin/login", ErrLink},
		// another place
		{"another host", testBase, "https://evil.example/admin/login", ErrLink},
		{"a look-alike host", testBase, testBase + ".evil.example/admin/login", ErrLink},
		{"user info before the host", testBase, "https://user@app.taptime.test/admin/login", ErrLink},
		{"plain http under an https base", testBase, "http://app.taptime.test/admin/login", ErrLink},
		{"a relative link", testBase, "/admin/login", ErrLink},
		{"an upper-case scheme in the link only", testBase, "HTTPS://app.taptime.test/admin/login", ErrLink},
		{"an empty link", testBase, "", ErrLink},
		// the base is held to validBase, as for the other two messages
		{"an empty base", "", "/admin/login", ErrBaseURL},
		{"plain http on a public name", "http://taptime.mt", "http://taptime.mt/admin/login", ErrBaseURL},
		{"a query in the base", testBase + "?x=1", testBase + "?x=1/admin/login", ErrBaseURL},
		{"a fragment in the base", testBase + "#x", testBase + "#x/admin/login", ErrBaseURL},
		{"user info in the base", "https://user@app.taptime.test", "https://user@app.taptime.test/admin/login", ErrBaseURL},
		{"a CR LF in the base", testBase + "\r\nBcc: x", testBase + "\r\nBcc: x/admin/login", ErrBaseURL},
		{"another scheme", "javascript:alert(1)", "javascript:alert(1)/admin/login", ErrBaseURL},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := notice(tc.base, tc.link)
			switch {
			case tc.want == nil && err != nil:
				t.Fatalf("refused the sign-in page: %v", err)
			case tc.want != nil && !errors.Is(err, tc.want):
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
	// A refusal returns an empty Message, never a partly filled one.
	m, err := RenderPasswordChanged(ctx, testBase+"/admin/login?t="+v, PasswordChangedView{BaseURL: testBase})
	if err == nil || m != (mail.Message{}) {
		t.Fatal("a refused link did not return an error and an empty Message")
	}
}

// TestPasswordChanged_IsTheSameWordsForEveryAccountAndCarriesNoCredential — the
// notice is LINKLESS in the sense M10 EM-9 asks for: no code, no token, no reset or
// activation link, and no name. Its renderer takes no name and no value, so the
// claim is measured as an OUTPUT property rather than argued from the signature:
// two renders are the same bytes in both parts (nothing per account or per call
// reaches the words), neither part carries a '?', a '=', a reset or an activation
// path, and the one absolute URL in each part is exactly the sign-in page.
func TestPasswordChanged_IsTheSameWordsForEveryAccountAndCarriesNoCredential(t *testing.T) {
	ctx := context.Background()
	link := testBase + signInPath
	a, err := RenderPasswordChanged(ctx, link, PasswordChangedView{BaseURL: testBase})
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	b, err := RenderPasswordChanged(ctx, link, PasswordChangedView{BaseURL: testBase + "/"})
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if a.Subject != b.Subject || a.Text != b.Text || a.HTML != b.HTML {
		t.Error("two renders of the notice differ; something per call reached the words")
	}
	if a.To != "" || a.Ref != "" {
		t.Error("the renderer filled To or Ref; both are the caller's")
	}
	if a.Subject != "Your Taptime password was changed" {
		t.Errorf("the subject is %q, want the fixed one", a.Subject)
	}
	for part, s := range map[string]string{"text": a.Text, "visible HTML": visibleText(t, a.HTML), "HTML": a.HTML} {
		for _, forbidden := range []string{resetPath, activatePath, "?t=", "code=", "?" + resetParam, "/admin/reset"} {
			if strings.Contains(s, forbidden) {
				t.Errorf("the %s part carries %q", part, forbidden)
			}
		}
		if part != "HTML" && (strings.ContainsAny(s, "?=")) {
			t.Errorf("the %s part carries a '?' or a '=': there is no value to carry", part)
		}
	}
	if got := absoluteURL.FindAllString(a.Text, -1); len(got) != 1 {
		t.Errorf("the text part carries %d absolute URL(s), want exactly the sign-in page", len(got))
	}
	if hs := hrefs(t, a.HTML); len(hs) != 1 || hs[0] != link {
		t.Errorf("the HTML's href(s) are %d, want exactly one: the sign-in page", len(hs))
	}
	// The words that make it a notice and not an action: it says what happened and
	// that its link changes nothing.
	for _, want := range []string{"was just changed", "changes nothing", "forgotten-password link"} {
		if !strings.Contains(a.Text, want) || !strings.Contains(visibleText(t, a.HTML), want) {
			t.Errorf("a part does not say %q", want)
		}
	}
}

// --- nothing remote -----------------------------------------------------------------

// TestRender_LoadsNothingAndUsesOnlyTheseElements — §8: no image, no remote font,
// no external URL, no tracking pixel. The element set is the whole vocabulary:
// anything new (an <img>, a <link>, a <style>, a <script>) turns it red.
func TestRender_LoadsNothingAndUsesOnlyTheseElements(t *testing.T) {
	want := []string{"a", "body", "div", "h1", "head", "html", "meta", "p", "title"}
	forbidden := []string{"<img", "<link", "<script", "<style", "<iframe", "<object", "<embed",
		"<svg", "<video", "<audio", "<form", "<base", "@font-face", "@import", "url(",
		" src=", " srcset=", " background=", " poster=", " action="}
	for _, r := range renderEach(t, "<script>alert(1)</script>", "<img src=x>") {
		low := strings.ToLower(r.msg.HTML)
		for _, f := range forbidden {
			if n := strings.Count(low, f); n != 0 {
				t.Errorf("%s: the HTML carries %q %d time(s)", r.kind, f, n)
			}
		}
		opened := walkHTML(t, r.msg.HTML, nil)
		var got []string
		for name := range opened {
			got = append(got, name)
		}
		sort.Strings(got)
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("%s: elements %v, want exactly %v", r.kind, got, want)
		}
		if opened["a"] != 1 {
			t.Errorf("%s: %d anchors, want 1", r.kind, opened["a"])
		}
		if !strings.Contains(r.msg.HTML, `<meta charset="utf-8">`) {
			t.Errorf("%s: the HTML does not declare UTF-8", r.kind)
		}
		// The attribute vocabulary is closed too: a colour, an image or a URL in an
		// attribute this list does not name (bgcolor=, background=, src=, …) fails.
		allowed := map[string]bool{"lang": true, "charset": true, "name": true, "content": true, "style": true, "href": true}
		for _, a := range attributeNames(r.msg.HTML) {
			if !allowed[a] {
				t.Errorf("%s: the HTML carries the attribute %q", r.kind, a)
			}
		}
	}
}

// attributeNames lists every attribute name written in the document's tags,
// valued or not.
func attributeNames(doc string) []string {
	var out []string
	quoted := regexp.MustCompile(`="[^"]*"`)
	for _, m := range tagRE.FindAllStringSubmatch(doc, -1) {
		for _, f := range strings.Fields(quoted.ReplaceAllString(m[3], "")) {
			if f = strings.ToLower(strings.TrimSuffix(f, "/")); f != "" {
				out = append(out, f)
			}
		}
	}
	return out
}

// --- names ----------------------------------------------------------------------------

// TestNames_AnAddressShapedNameIsWithheld — ADR 0022 §8's DKIM decision (counted
// limit 22, handed to EM-4): a name that could become a link is not shown, the
// neutral words stand in, and the body holds no linkifiable run except the link
// in the text part.
func TestNames_AnAddressShapedNameIsWithheld(t *testing.T) {
	names := append([]string{}, hostileNames...)
	for _, r := range nfkcDots {
		// nameShown's argument (letter.go): none of these is a character it admits,
		// under the Unicode tables of the Go that runs this test.
		if unicode.IsLetter(r) || unicode.IsMark(r) || unicode.IsDigit(r) {
			t.Errorf("%U folds to a dot under NFKC and is a letter, mark or digit here", r)
		}
		names = append(names, "evil"+string(r)+"example")
	}
	for _, name := range names {
		if _, ok := nameShown(name); ok {
			t.Errorf("nameShown accepted %q", name)
		}
		for _, r := range renderEach(t, name, name) {
			if strings.Contains(r.msg.Text, name) || strings.Contains(r.msg.HTML, name) ||
				strings.Contains(r.msg.HTML, html.EscapeString(name)) {
				t.Errorf("%s: the name %q reached the body", r.kind, name)
			}
			if n := linkifiableRuns(visibleText(t, r.msg.HTML)); n != 0 {
				t.Errorf("%s, name %q: the visible HTML text holds %d linkifiable run(s), want 0", r.kind, name, n)
			}
			if n := linkifiableRuns(strings.Replace(r.msg.Text, r.link, "", 1)); n != 0 {
				t.Errorf("%s, name %q: the text part holds %d linkifiable run(s) besides the link", r.kind, name, n)
			}
			if r.kind == "invitation" {
				for _, part := range []string{r.msg.Text, visibleText(t, r.msg.HTML)} {
					if !strings.Contains(part, greetingWithoutName) || !strings.Contains(part, inviterWithoutName+" has invited you") {
						t.Errorf("name %q: the neutral words did not stand in", name)
					}
				}
			}
		}
	}
}

// TestLinkifiable_CatchesWhatItExistsToCatch is the detector's negative control:
// each hostile shape, written raw into a sentence, IS counted. Without it a broken
// detector would leave the test above green over an e-mail full of links.
func TestLinkifiable_CatchesWhatItExistsToCatch(t *testing.T) {
	shapes := []string{"https://evil.example/login", "evil.example", "www.evil.example",
		"192.0.2.1", "help@evil.example", "javascript:alert(1)", "//evil.example",
		"mailto:x", "tel:21234567"}
	for _, r := range []rune{0x3002, 0xFF0E, 0xFF61, 0xFE52, 0x2024} {
		shapes = append(shapes, "evil"+string(r)+"example")
	}
	for _, s := range shapes {
		if linkifiableRuns("Hello "+s+", welcome.") == 0 {
			t.Errorf("the detector missed %q", s)
		}
	}
	for _, s := range []string{"Kebab Factory Ltd. has invited you", "Hello Ġużeppi,", "evil. example", "Ta' Marija & Sons (Sliema)"} {
		if n := linkifiableRuns(s); n != 0 {
			t.Errorf("the detector counts %d run(s) in the harmless %q", n, s)
		}
	}
}

// seedNames reads every tenant name and employee full name out of the seed.
//
// 🔴 IT IS HELD TO THE SEED'S OWN ROW COUNT, NOT TO A THRESHOLD. The first version
// required whitespace after every comma and silently skipped the three employee
// rows written without it (an audit measured 33 read of 36, and a "J.B." name put
// on one of the skipped rows left the test green). So each INSERT block is also
// counted by a SECOND, independent anchor — a row starts with "('<uuid>'" — and
// the names read must be exactly that many.
func seedNames(t *testing.T) (tenants, employees []string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "test", "fixtures", "seed.sql"))
	if err != nil {
		t.Fatalf("reading the seed: %v", err)
	}
	blocks := func(table string) []string {
		out := regexp.MustCompile(`(?s)INSERT INTO `+table+`\b.*?ON CONFLICT`).FindAllString(string(raw), -1)
		if len(out) == 0 {
			t.Fatalf("the seed has no INSERT INTO %s block", table)
		}
		return out
	}
	rowStart := regexp.MustCompile(`(?m)^\s*\('[0-9a-f-]{36}'`)
	unq := func(s string) string { return strings.ReplaceAll(s, "''", "'") }
	read := func(table string, name *regexp.Regexp) []string {
		var names []string
		rows := 0
		for _, b := range blocks(table) {
			rows += len(rowStart.FindAllString(b, -1))
			for _, m := range name.FindAllStringSubmatch(b, -1) {
				names = append(names, unq(m[1]))
			}
		}
		if rows == 0 || len(names) != rows {
			t.Fatalf("seed %s: read %d name(s) from %d row(s); the reader skips rows", table, len(names), rows)
		}
		return names
	}
	tenants = read("tenants", regexp.MustCompile(`\('[0-9a-f-]{36}',\s*'((?:[^']|'')*)',\s*'MT\d+'`))
	employees = read("employees", regexp.MustCompile(`(?m)^\s*'((?:[^']|'')+)',\s*'(?:[^']|'')+',\s*(?:'[^']*'(?:::citext)?|NULL),\s*'(?:active|invited|deactivated)'\)`))
	return tenants, employees
}

// TestNames_AnOrdinaryNameIsShownVerbatim — the cost side of the gate, measured:
// real names pass, Maltese letters arrive intact (UTF-8, ċ ġ ħ ż), the text part
// carries them as typed and the HTML carries them escaped.
func TestNames_AnOrdinaryNameIsShownVerbatim(t *testing.T) {
	// seedNames fails unless it read exactly one name per seed row.
	tenants, employees := seedNames(t)
	ordinary := []string{
		"Ħal Għaxaq Kebabs", "Ġużeppi Ċaruana", "Żejtun Bakery", "Ta' Marija & Sons",
		"O’Brien", "Kebab Factory – Sliema", "Kebab Factory Ltd.", "Kebab Manufacturing Co. Ltd.",
		"Yo! Sushi (Valletta)", "Bar 21", "Smith, Jones", "José Müller", "Nguyễn Văn An",
	}
	var withheld []string
	for _, n := range append(append(append([]string{}, tenants...), employees...), ordinary...) {
		if _, ok := nameShown(n); !ok {
			withheld = append(withheld, n)
		}
	}
	if len(withheld) != 0 {
		t.Errorf("ordinary names withheld: %q", withheld)
	}
	t.Logf("names shown: %d seed tenant, %d seed employee, %d listed", len(tenants), len(employees), len(ordinary))

	// The two characters a shown name may carry that HTML escapes: ' and &.
	employee, business := "Ġużeppi O'Neill", "Ħal Għaxaq Kebabs & Sons"
	r := renderEach(t, employee, business)[0]
	if !utf8.ValidString(r.msg.Text) || !utf8.ValidString(r.msg.HTML) {
		t.Fatal("a part is not valid UTF-8")
	}
	for _, want := range []string{"Hello " + employee + ",", business + " has invited you"} {
		if !strings.Contains(r.msg.Text, want) {
			t.Errorf("the text part does not carry %q verbatim", want)
		}
		if !strings.Contains(r.msg.HTML, html.EscapeString(want)) {
			t.Errorf("the HTML does not carry %q, escaped", want)
		}
	}
	if strings.Contains(r.msg.HTML, business) || strings.Contains(r.msg.HTML, employee) {
		t.Error("the HTML carries a raw ' or & of a name; it must be escaped")
	}
	// The four Maltese letters, both cases, as UTF-8 bytes in both parts.
	r2 := renderEach(t, "Ċensu Ġorġ Ħabib Żammit", "ċ ġ ħ ż Kebabs")[0]
	for _, letter := range []string{"ċ", "ġ", "ħ", "ż", "Ċ", "Ġ", "Ħ", "Ż"} {
		if strings.Count(r2.msg.Text, letter) == 0 || strings.Count(r2.msg.HTML, letter) == 0 {
			t.Errorf("a part lost %q", letter)
		}
	}
}

// TestNames_ALineBreakNeverReachesTheTextPart — the text part has no escaping, so
// a name with a line break would forge lines in it. Each such name is withheld,
// and the text part has the same number of lines as with no name at all.
func TestNames_ALineBreakNeverReachesTheTextPart(t *testing.T) {
	baseline := strings.Count(renderEach(t, "", "")[0].msg.Text, "\n")
	for _, name := range []string{"A\nB", "A\rB", "A\r\nB", "A\u2028B", "A\u2029B", "A\u0085B", "A\vB", "A\fB", "A\x00B", "A\u202eB"} {
		if _, ok := nameShown(name); ok {
			t.Errorf("nameShown accepted %q", name)
		}
		r := renderEach(t, name, name)[0]
		if got := strings.Count(r.msg.Text, "\n"); got != baseline {
			t.Errorf("name %q: the text part has %d line break(s), want %d", name, got, baseline)
		}
		for _, c := range []string{"\r", "\u2028", "\u2029", "\u0085", "\v", "\f", "\x00", "\u202e"} {
			if strings.Contains(r.msg.Text, c) || strings.Contains(r.msg.HTML, c) {
				t.Errorf("name %q: a part carries %q", name, c)
			}
		}
	}
}

// TestNames_KnownLimitIsALookalikeDotAndPlainProse measures what the gate does
// NOT stop, so the limit is a number and not a hope: EVERY character that looks
// like a dot but is a letter, a mark or a digit — not a label separator for the
// detector — is an ordinary name character, so "evil<it>example" is shown and
// reads like an address to a person. Measured with U+A4F8 (LISU LETTER TONE MYA
// TI, Lm), U+0323 (COMBINING DOT BELOW, Mn), U+0660 (ARABIC-INDIC DIGIT ZERO, Nd)
// and U+06F0 (EXTENDED ARABIC-INDIC DIGIT ZERO, Nd). Digits — a phone number for
// a client's data detector (not measured), full-width digits included — and plain
// call-back prose are ordinary name characters too. All are shown. If the gate
// starts withholding one, this goes red and the limit's text is updated.
func TestNames_KnownLimitIsALookalikeDotAndPlainProse(t *testing.T) {
	lookalike := func(r rune) string { return "evil" + string(r) + "example" }
	fullWidth := "Call " + string([]rune{0xFF12, 0xFF11, 0xFF12, 0xFF13, 0xFF14, 0xFF15, 0xFF16, 0xFF17}) + " now"
	for _, name := range []string{lookalike(0x0323), lookalike(0x0660), lookalike(0x06F0), fullWidth,
		"Your account is suspended Call 21234567 now!", "evil\ua4f8example", "Call 21234567 to confirm", "Your account is locked reply now"} {
		if _, ok := nameShown(name); !ok {
			t.Errorf("%q is withheld: the counted limit no longer holds, update its text", name)
		}
		r := renderEach(t, name, name)[0]
		if !strings.Contains(r.msg.Text, name) {
			t.Errorf("%q is not in the text part", name)
		}
		if n := linkifiableRuns(visibleText(t, r.msg.HTML)); n != 0 {
			t.Errorf("%q: the detector counts %d run(s) in the visible HTML", name, n)
		}
	}
}

// TestNames_TheDotRule — a '.' may end the name or be followed by ' ', ',' or ')'
// (none of the three can continue a label); followed by anything else it
// withholds the name. A shown row is also rendered, and the detector must count
// nothing in its visible text.
func TestNames_TheDotRule(t *testing.T) {
	tests := []struct {
		name  string
		in    string
		shown bool
	}{
		{"ends the name", "Kebab Factory Ltd.", true},
		{"followed by a space", "Kebab Co. Ltd", true},
		{"followed by a comma", "Kebab Co., Ltd.", true},
		{"followed by a closing parenthesis", "Kebab Factory (Malta Ltd.)", true},
		{"a comma between two labels", "evil.,example", true},
		{"a closing parenthesis between two labels", "evil.)example", true},
		{"followed by a letter", "evil.example", false},
		{"followed by an upper-case letter", "evil.Example", false},
		{"followed by a Maltese letter", "evil.ċom", false},
		{"followed by a digit", "Bar 1.5", false},
		{"followed by a hyphen", "evil.-example", false},
		{"followed by an opening parenthesis", "evil.(example", false},
		{"followed by an apostrophe", "evil.'example", false},
		{"followed by an ampersand", "evil.&example", false},
		{"followed by another dot", "evil..example", false},
		{"followed by an exclamation mark", "evil.!example", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, ok := nameShown(tc.in); ok != tc.shown {
				t.Fatalf("nameShown(%q) shown = %v, want %v", tc.in, ok, tc.shown)
			}
			if !tc.shown {
				return
			}
			r := renderEach(t, tc.in, tc.in)[0]
			if !strings.Contains(r.msg.Text, tc.in) {
				t.Errorf("%q is not in the text part", tc.in)
			}
			if n := linkifiableRuns(visibleText(t, r.msg.HTML)); n != 0 {
				t.Errorf("%q: the detector counts %d run(s) in the visible HTML", tc.in, n)
			}
		})
	}
	// THE WHOLE PRINTABLE ASCII RANGE AFTER A DOT (0x20..0x7E): "a.<c>b" is shown
	// for exactly ' ', ',' and ')', and withheld for every other character — so
	// widening the rule by any one ASCII character turns this red (the table above
	// names a dozen; this counts all ninety-five).
	shown := ""
	for c := byte(0x20); c <= 0x7E; c++ {
		if _, ok := nameShown("a." + string(rune(c)) + "b"); ok {
			shown += string(rune(c))
		}
	}
	// Byte order: ' ' (0x20), ')' (0x29), ',' (0x2C).
	if shown != " )," {
		t.Errorf("after a '.', these ASCII characters keep the name: %q, want exactly \" ),\"", shown)
	}
}

// TestNames_EveryASCIICharacterBetweenTwoLetters pins the allowlist's ASCII
// count: each printable character 0x21..0x7E between two letters. A letter or a
// digit is shown, and of the rest exactly & ' - , ( ) ! — written out HERE, not
// read from nameMarks, so a character added to the list turns this red. '.' is
// withheld in this position (a letter follows it; TestNames_TheDotRule covers the
// rest of its rule).
func TestNames_EveryASCIICharacterBetweenTwoLetters(t *testing.T) {
	const marks = "&'-,()!"
	shown := 0
	for c := byte(0x21); c <= 0x7E; c++ {
		alnum := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
		want := alnum || strings.IndexByte(marks, c) >= 0
		if _, ok := nameShown("a" + string(rune(c)) + "b"); ok != want {
			t.Errorf("%q between two letters: shown = %v, want %v", string(rune(c)), ok, want)
		}
		if want {
			shown++
		}
	}
	// 26 + 26 letters, 10 digits, 7 marks.
	if shown != 69 {
		t.Fatalf("expected %d shown characters, the sweep's own arithmetic says 69", shown)
	}
}

// TestNames_KnownLimitIsAnUnusualNameWithheld measures the gate's COST: real but
// unusual names that carry a character outside the allowlist are withheld (the
// e-mail says "Hello," or "Your employer" instead). None is in the seed. If the
// gate learns to show one safely, this goes red and the limit's text is updated.
func TestNames_KnownLimitIsAnUnusualNameWithheld(t *testing.T) {
	for _, name := range []string{"J.B. Bar", "Fish/Chips", "Wine+Dine", "Bar #1", `The "Spot"`, "Ristorante: Da Mario"} {
		if _, ok := nameShown(name); ok {
			t.Errorf("%q is shown: the counted limit no longer holds, update its text", name)
		}
	}
}

// TestNames_TheGateTakesEveryStoredLength: a name as long as the longest the
// product stores is shown; one rune more is not. If signup or staff raises its
// cap, this goes red, and the gate follows.
func TestNames_TheGateTakesEveryStoredLength(t *testing.T) {
	for what, stored := range map[string]int{
		"signup.MaxCompanyNameRunes":  signup.MaxCompanyNameRunes,
		"tenant.MaxEmployeeNameRunes": tenant.MaxEmployeeNameRunes,
	} {
		if stored > maxShownNameRunes {
			t.Errorf("%s is %d, past the gate's %d: a stored name would be withheld for its length", what, stored, maxShownNameRunes)
		}
	}
	if _, ok := nameShown(strings.Repeat("ħ", maxShownNameRunes)); !ok {
		t.Error("a name at the bound is withheld")
	}
	if _, ok := nameShown(strings.Repeat("ħ", maxShownNameRunes+1)); ok {
		t.Error("a name past the bound is shown")
	}
}

// --- escaping --------------------------------------------------------------------------

// TestTemplate_EscapesWhateverReachesIt measures the SECOND layer alone: the gate
// is bypassed and hostile text is put straight into the letter. templ must escape
// it in every slot (title, heading, paragraphs, action, closing).
func TestTemplate_EscapesWhateverReachesIt(t *testing.T) {
	const hostile = `<script>alert(1)</script> "q" 'a' & <img src=x>`
	l := letter{
		subject: hostile, heading: hostile, before: []string{hostile},
		action: hostile, after: []string{hostile}, closing: hostile,
	}
	link := testBase + activatePath + "?" + activateParam + "=" + randomValue(t)
	var b strings.Builder
	if err := messageHTML(l, link).Render(context.Background(), &b); err != nil {
		t.Fatalf("render: %v", err)
	}
	out := b.String()
	for _, raw := range []string{"<script", "<img", `"q"`, "'a'", "</script>"} {
		if strings.Contains(out, raw) {
			t.Errorf("the HTML carries the unescaped %q", raw)
		}
	}
	if n := strings.Count(out, html.EscapeString(hostile)); n != 6 {
		t.Errorf("the escaped text appears %d time(s), want 6 (one per slot)", n)
	}
}

// --- the subject ------------------------------------------------------------------------

// TestSubject_IsFixedASCIIAndPassesTheMailComposer — §4/§8 and the EM-4 criterion
// as corrected by EM-1 (correction 4): the subjects are constants, printable
// ASCII without "=?", so internal/mail's Q encoder leaves them as written, while a
// Maltese string WOULD be encoded to "=?utf-8?q?". And each whole Message passes
// internal/mail's own composer: Send, with a context already cancelled, answers
// timeout — the class that comes AFTER composing — and never invalid_message,
// and the listener it points at accepts no connection.
func TestSubject_IsFixedASCIIAndPassesTheMailComposer(t *testing.T) {
	a, b := renderEach(t, "Maria", "Kebab Factory"), renderEach(t, "Ġużeppi", "Ħal Għaxaq")
	for i := range a {
		s := a[i].msg.Subject
		if s != b[i].msg.Subject {
			t.Errorf("%s: the subject changes with the names", a[i].kind)
		}
		for _, n := range []string{"Maria", "Kebab", "Ġużeppi", "Ħal"} {
			if strings.Contains(s, n) || strings.Contains(b[i].msg.Subject, n) {
				t.Errorf("%s: the subject carries a name", a[i].kind)
			}
		}
		for j := 0; j < len(s); j++ {
			if s[j] < 0x20 || s[j] > 0x7e {
				t.Errorf("%s: the subject has the byte %#x", a[i].kind, s[j])
			}
		}
		if s == "" || strings.Contains(s, "=?") {
			t.Errorf("%s: the subject is empty or holds \"=?\"", a[i].kind)
		}
		if got := mime.QEncoding.Encode("utf-8", s); got != s {
			t.Errorf("%s: mime.QEncoding changed the subject to %q", a[i].kind, got)
		}
	}
	if got := mime.QEncoding.Encode("utf-8", "Ħal Għaxaq ċ ġ ħ ż"); !strings.HasPrefix(got, "=?utf-8?q?") {
		t.Errorf("CONTROL: a Maltese subject would encode to %q, want an =?utf-8?q? word", got)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	sender, err := mail.New(mail.Config{
		Host: "127.0.0.1", Port: ln.Addr().(*net.TCPAddr).Port,
		Username: mail.NewCredential("probe-user"), Password: mail.NewCredential(rand.Text()),
		From: "Taptime <no-reply@taptime.test>",
	})
	if err != nil {
		t.Fatalf("mail.New: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	class := func(m mail.Message) mail.Class {
		m.To = "maria@example.test"
		_, err := sender.Send(ctx, m)
		var se *mail.SendError
		if !errors.As(err, &se) {
			t.Fatalf("Send returned a %T, want *mail.SendError", err)
		}
		return se.Class
	}
	for _, r := range append(a, b...) {
		if got := class(r.msg); got != mail.ClassTimeout {
			t.Errorf("%s: Send answered %s, want timeout (composed, then stopped by the cancelled context)", r.kind, got)
		}
	}
	// CONTROL: the same path DOES refuse a subject the composer refuses.
	bad := a[0].msg
	bad.Subject = "=?utf-8?q?x?="
	if got := class(bad); got != mail.ClassInvalidMessage {
		t.Errorf("CONTROL: an encoded-word subject answered %s, want invalid_message", got)
	}
	if err := ln.(*net.TCPListener).SetDeadline(time.Now().Add(100 * time.Millisecond)); err != nil {
		t.Fatalf("deadline: %v", err)
	}
	if c, err := ln.Accept(); err == nil {
		c.Close()
		t.Error("a connection reached the listener; the probe must not dial")
	}
}

// --- contrast -----------------------------------------------------------------------------

// palette reads the nine tokens from tailwind.config.js, the palette's source.
func palette(t *testing.T) map[string]string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "tailwind.config.js"))
	if err != nil {
		t.Fatalf("reading tailwind.config.js: %v", err)
	}
	// ONLY THE colors BLOCK (M17-16): the file also holds the HR labels' named exception (hrLabel, CLAUDE.md §9), whose
	// values are not the palette and never reach an email.
	text := string(raw)
	open := strings.Index(text, "colors: {")
	if open < 0 {
		t.Fatal("tailwind.config.js has no colors block")
	}
	text = text[open:]
	if end := strings.Index(text, "}"); end >= 0 {
		text = text[:end]
	}
	out := map[string]string{}
	for _, m := range regexp.MustCompile(`(?m)^\s*'?([a-z][a-z-]*)'?\s*:\s*'#([0-9A-Fa-f]{6})',?$`).FindAllStringSubmatch(text, -1) {
		out["#"+strings.ToUpper(m[2])] = m[1]
	}
	if len(out) != 9 {
		t.Fatalf("read %d palette token(s) from tailwind.config.js, want 9", len(out))
	}
	return out
}

func channel(v uint64) float64 {
	c := float64(v) / 255
	if c <= 0.04045 {
		return c / 12.92
	}
	return math.Pow((c+0.055)/1.055, 2.4)
}

func luminance(hex string) float64 {
	n, err := strconv.ParseUint(strings.TrimPrefix(hex, "#"), 16, 32)
	if err != nil || len(hex) != 7 {
		return math.NaN()
	}
	return 0.2126*channel(n>>16&0xFF) + 0.7152*channel(n>>8&0xFF) + 0.0722*channel(n&0xFF)
}

func contrast(a, b string) float64 {
	la, lb := luminance(a), luminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

const aaNormalText = 4.5

// styleAttributes returns every style attribute value in the document, unescaped.
func styleAttributes(doc string) []string {
	var out []string
	for _, m := range tagRE.FindAllStringSubmatch(doc, -1) {
		for _, a := range attrRE.FindAllStringSubmatch(m[3], -1) {
			if strings.EqualFold(a[1], "style") {
				out = append(out, html.UnescapeString(a[2]))
			}
		}
	}
	return out
}

// colourProperty: the CSS properties whose value can carry a colour, by name.
//
// 🔴 THE SHORTHANDS COUNT. An audit put "text-decoration:underline red" on the
// button — the template's OWN text-decoration declaration — and the reader, which
// then looked only at *color*, background*, border* and outline*, passed it.
// text-decoration, column-rule, -webkit-text-stroke and text-emphasis are
// shorthands that take a colour, so each prefix is read.
func colourProperty(prop string) bool {
	return strings.Contains(prop, "color") || strings.HasPrefix(prop, "background") ||
		strings.HasPrefix(prop, "border") || strings.HasPrefix(prop, "outline") ||
		strings.HasPrefix(prop, "text-decoration") || strings.HasPrefix(prop, "column-rule") ||
		strings.HasPrefix(prop, "-webkit-text-stroke") || strings.HasPrefix(prop, "text-emphasis") ||
		prop == "box-shadow" || prop == "text-shadow" || prop == "fill" || prop == "stroke"
}

// blendingProperty: properties that repaint every colour under them — a palette
// hex drawn through opacity, a filter or a blend is no longer that hex, and the
// contrast arithmetic above would be measuring colours nobody sees.
func blendingProperty(prop string) bool {
	switch prop {
	case "opacity", "filter", "-webkit-filter", "backdrop-filter", "-webkit-backdrop-filter",
		"mix-blend-mode", "background-blend-mode":
		return true
	}
	return false
}

var (
	// hexRun is a '#' and the WHOLE run of hex digits after it, so a 3-, 4- or
	// 8-digit form is read at its true length.
	hexRun       = regexp.MustCompile(`#([0-9A-Fa-f]+)`)
	cssLength    = regexp.MustCompile(`^-?(?:\d+|\d*\.\d+)(?:px|em|rem|pt|%)?$`)
	cssLineStyle = map[string]bool{"none": true, "solid": true, "dashed": true, "dotted": true, "double": true}
)

// colourValueProblem returns the first token of a colour-bearing value that is
// not a palette hex, a length or a line-style keyword, or "" when there is none.
func colourValueProblem(val string, pal map[string]string) string {
	if strings.ContainsAny(val, "()") {
		return val
	}
	for _, tok := range strings.FieldsFunc(val, func(r rune) bool { return r == ' ' || r == ',' || r == '\t' }) {
		switch {
		case strings.HasPrefix(tok, "#"):
			if _, ok := pal[strings.ToUpper(tok)]; !ok || len(tok) != 7 {
				return tok
			}
		case cssLength.MatchString(tok), cssLineStyle[strings.ToLower(tok)]:
		default:
			return tok
		}
	}
	return ""
}

// TestContrast_EveryTextOnItsGroundClearsAA — skill tappa-brand: "Kontrast AA —
// hesapla". Every text node's colour and ground are read from the inline styles of
// the node's own element or its nearest ancestor that sets one; a node with
// either missing is a failure (it would take the client's default), and so is a
// colour outside the palette. The pairs and their ratios are logged.
func TestContrast_EveryTextOnItsGroundClearsAA(t *testing.T) {
	pal := palette(t)
	pairs := map[[2]string]float64{}
	for _, r := range renderEach(t, "Maria Borg", "Kebab Factory Ltd.") {
		nodes := 0
		walkHTML(t, r.msg.HTML, func(stack []element, s string) {
			for _, e := range stack {
				if e.name == "head" {
					return
				}
			}
			nodes++
			var fg, bg string
			for i := len(stack) - 1; i >= 0 && (fg == "" || bg == ""); i-- {
				st := styleOf(stack[i])
				if fg == "" {
					fg = st["color"]
				}
				if bg == "" {
					bg = st["background-color"]
				}
			}
			if len(stack) == 0 || fg == "" || bg == "" {
				t.Errorf("%s: a text node has no explicit colour or ground (open elements: %d)", r.kind, len(stack))
				return
			}
			fg, bg = strings.ToUpper(fg), strings.ToUpper(bg)
			if _, ok := pal[fg]; !ok {
				t.Errorf("%s: text colour %s is not a palette token", r.kind, fg)
			}
			if _, ok := pal[bg]; !ok {
				t.Errorf("%s: ground %s is not a palette token", r.kind, bg)
			}
			ratio := contrast(fg, bg)
			pairs[[2]string{pal[fg], pal[bg]}] = ratio
			if !(ratio >= aaNormalText) {
				t.Errorf("%s: %s on %s is %.2f:1, below AA %.1f:1", r.kind, pal[fg], pal[bg], ratio, aaNormalText)
			}
		})
		if nodes < 8 {
			t.Fatalf("%s: walked %d text node(s); the message has more, the walker is blind", r.kind, nodes)
		}
		// Every colour is a palette hex, measured two ways. 🔴 The first version
		// scanned for 6- or 3-digit hexes and an audit measured it blind to
		// "border:1px solid red" and to the 8-digit "#C9D2C880" (\b does not hold
		// inside a longer run). Now:
		//   (1) every "#"-run of hex digits in the unescaped document is exactly
		//       six digits and a palette token (so 3-, 4- and 8-digit forms fail);
		//   (2) every declaration whose property can carry a colour has a value
		//       made only of palette hexes, lengths and line-style keywords —
		//       a named colour (red, transparent, currentColor …), a function
		//       (rgb(, hsl(, var( …) or any other word fails (colourValueProblem).
		// A colour outside a style attribute (bgcolor= and the like) is closed by
		// the attribute allowlist in TestRender_LoadsNothingAndUsesOnlyTheseElements.
		for _, m := range hexRun.FindAllStringSubmatch(html.UnescapeString(r.msg.HTML), -1) {
			if _, ok := pal["#"+strings.ToUpper(m[1])]; len(m[1]) != 6 || !ok {
				t.Errorf("%s: #%s is not a six-digit palette token", r.kind, m[1])
			}
		}
		decls := 0
		for _, style := range styleAttributes(r.msg.HTML) {
			for _, decl := range strings.Split(style, ";") {
				prop, val, ok := strings.Cut(decl, ":")
				prop = strings.ToLower(strings.TrimSpace(prop))
				if ok && blendingProperty(prop) {
					t.Errorf("%s: %s:%s repaints the colours under it; only plain palette hexes are allowed", r.kind, prop, val)
				}
				if !ok || !colourProperty(prop) {
					continue
				}
				decls++
				if bad := colourValueProblem(val, pal); bad != "" {
					t.Errorf("%s: %s:%s carries %q, which is not a palette hex", r.kind, prop, val, bad)
				}
			}
		}
		if decls < 10 {
			t.Fatalf("%s: read %d colour declaration(s); the message has more, the reader is blind", r.kind, decls)
		}
	}
	if len(pairs) < 3 {
		t.Fatalf("found %d colour pair(s); the message has more", len(pairs))
	}
	keys := make([][2]string, 0, len(pairs))
	for k := range pairs {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i][0]+keys[i][1] < keys[j][0]+keys[j][1] })
	for _, k := range keys {
		t.Logf("%s on %s: %.2f:1", k[0], k[1], pairs[k])
	}
}

// TestContrast_ColourReaderCatchesWhatItExistsToCatch is the colour reader's
// negative control: each off-palette way of writing a colour is refused, and the
// palette's own forms pass.
func TestContrast_ColourReaderCatchesWhatItExistsToCatch(t *testing.T) {
	pal := palette(t)
	for _, v := range []string{"red", "transparent", "currentColor", "inherit", "white",
		"rgb(21,34,25)", "rgba(21,34,25,.5)", "hsl(0,0%,0%)", "var(--x)", "#C9D2C880", "#CCC",
		"#C9D2C8F", "#CCCCCC", "1px solid red", "1px solid #C9D2C880", "#152219 !important"} {
		if colourValueProblem(v, pal) == "" {
			t.Errorf("the reader passed %q", v)
		}
	}
	for _, v := range []string{"#152219", "#1f5c41", "1px solid #C9D2C8", "0", "2px dashed #EDF0EA"} {
		if bad := colourValueProblem(v, pal); bad != "" {
			t.Errorf("the reader refused the palette form %q at %q", v, bad)
		}
	}
	for _, p := range []string{"color", "background", "background-color", "border", "border-top-color",
		"outline", "box-shadow", "text-decoration", "text-decoration-color", "column-rule",
		"-webkit-text-stroke", "text-emphasis", "caret-color", "accent-color"} {
		if !colourProperty(p) {
			t.Errorf("%s is not read as a colour property", p)
		}
	}
	// The template's own button declaration, as the audit wrote it, is refused.
	if colourValueProblem("underline red", pal) == "" {
		t.Error("the reader passed text-decoration's \"underline red\"")
	}
	for _, p := range []string{"opacity", "filter", "-webkit-filter", "backdrop-filter", "mix-blend-mode", "background-blend-mode"} {
		if !blendingProperty(p) {
			t.Errorf("%s is not refused as a blending property", p)
		}
	}
	// The document-wide hex scan sees past a six-digit prefix.
	if got := hexRun.FindStringSubmatch("border:1px solid #C9D2C880"); len(got) < 2 || len(got[1]) != 8 {
		t.Errorf("the hex scan read %v, want the whole eight digits", got)
	}
}

// TestContrast_MathIsNotVacuous is the arithmetic's control: known ratios come
// out, and the brand's measured failures still fail.
func TestContrast_MathIsNotVacuous(t *testing.T) {
	for _, tc := range []struct {
		fg, bg string
		want   float64
	}{
		{"#000000", "#FFFFFF", 21},
		{"#FFFFFF", "#FFFFFF", 1},
		{"#152219", "#FFFDF4", 16.17}, // ink on paper (the skill's table)
		{"#1F5C41", "#FFFDF4", 7.73},  // tappa-green on paper (the skill's table)
		{"#D98E2B", "#FFFDF4", 2.62},  // saffron on paper: the skill's measured failure
		{"#C9D2C8", "#FFFDF4", 1.52},  // line on paper: likewise
	} {
		if got := contrast(tc.fg, tc.bg); math.Abs(got-tc.want) > 0.02 {
			t.Errorf("%s on %s = %.2f:1, want %.2f:1", tc.fg, tc.bg, got, tc.want)
		}
	}
}

// --- the words ------------------------------------------------------------------------------

// TestLifetime_NeverOverstates: the phrase floors, so it never promises more time
// than it was given, and a lifetime under a minute is refused.
func TestLifetime_NeverOverstates(t *testing.T) {
	for _, tc := range []struct {
		d    time.Duration
		want string
	}{
		{7 * 24 * time.Hour, "7 days"},
		{7*24*time.Hour - time.Second, "6 days"},
		{30 * 24 * time.Hour, "30 days"},
		{48 * time.Hour, "2 days"},
		{48*time.Hour - time.Nanosecond, "1 day"},
		{24 * time.Hour, "1 day"},
		{24*time.Hour - time.Second, "23 hours"},
		{2 * time.Hour, "2 hours"},
		{time.Hour, "1 hour"},
		{time.Hour - time.Second, "59 minutes"},
		{2 * time.Minute, "2 minutes"},
		{time.Minute, "1 minute"},
	} {
		got, err := lifetime(tc.d)
		if err != nil || got != tc.want {
			t.Errorf("lifetime(%v) = %q, %v; want %q", tc.d, got, err, tc.want)
		}
	}
	for _, d := range []time.Duration{time.Minute - time.Nanosecond, 0, -time.Hour} {
		if _, err := lifetime(d); !errors.Is(err, ErrLifetime) {
			t.Errorf("lifetime(%v) = %v, want ErrLifetime", d, err)
		}
	}
	ctx := context.Background()
	v := randomValue(t)
	if _, err := RenderInvitation(ctx, testBase+"/activate?code="+v, InvitationView{BaseURL: testBase, ValidFor: 0}); !errors.Is(err, ErrLifetime) {
		t.Errorf("a zero lifetime rendered an invitation: %v", err)
	}
	if _, err := RenderPasswordReset(ctx, testBase+"/admin/reset/new?t="+v, ResetView{BaseURL: testBase, ValidFor: -time.Hour}); !errors.Is(err, ErrLifetime) {
		t.Errorf("a negative lifetime rendered a reset: %v", err)
	}
	r := renderEach(t, "Maria", "Kebab Factory")
	for i, want := range []string{"stays valid for 7 days", "stays valid for 1 hour"} {
		if !strings.Contains(r[i].msg.Text, want) || !strings.Contains(visibleText(t, r[i].msg.HTML), want) {
			t.Errorf("%s: a part does not say %q", r[i].kind, want)
		}
	}
}

// TestRender_TheTwoPartsSayTheSameWords: every sentence of the letter is in the
// text part verbatim and in the HTML escaped — one source, two renderings.
func TestRender_TheTwoPartsSayTheSameWords(t *testing.T) {
	letters := map[string]letter{
		"invitation":                       invitationLetter("Maria Borg", "Kebab Factory Ltd.", true, "7 days"),
		"reset":                            resetLetter("1 hour", false),
		"reset, every business":            resetLetter("1 hour", true),
		"password changed":                 passwordChangedLetter(false),
		"password changed, every business": passwordChangedLetter(true),
		"registration verification":        signupVerifyLetter("1 day"),
		"registration, known address":      signupKnownLetter("1 day"),
		"manager invitation":               adminInvitationLetter("Kebab Factory Ltd.", true, "3 days"),
		"e-mail verification":              verificationLetter("1 day"),
		"link by e-mail":                   linkBusinessesLetter("1 day"),
		"businesses added":                 businessesAddedLetter(2),
		"address change":                   emailChangeLetter("1 day"),
		"address change, taken":            emailChangeTakenLetter(),
		"address changed, undo":            emailChangedLetter(emailChangedWhen, "7 days"),
		"address changed, no undo":         emailChangedLetter(emailChangedWhen, ""),
		"deletion requested":               deletionRequestedLetter("Maria Borg", emailChangedAt.UTC().Format("2 January 2006"), false),
		"staff password link":              staffPasswordLinkLetter("Maria Borg", "Kebab Factory Ltd.", true, "1 hour"),
		"staff password set":               staffPasswordSetLetter("Maria Borg", "Kebab Factory Ltd.", true),
		"business deletion receipt":        businessDeletionRequestedLetter("Kebab Factory Ltd.", true, emailChangedAt.UTC().Format("2 January 2006")),
		"business deletion owners":         businessDeletionOwnersLetter("Kebab Factory Ltd.", true, emailChangedAt.UTC().Format("2 January 2006")),
	}
	r := renderEach(t, "Maria Borg", "Kebab Factory Ltd.")
	if len(r) != len(letters) {
		t.Fatalf("renderEach renders %d message(s) and this test knows %d letter(s); a message is missing from one of them", len(r), len(letters))
	}
	for i, kind := range []string{"invitation", "reset", "password changed", "reset, every business", "password changed, every business",
		"registration verification", "registration, known address", "manager invitation", "e-mail verification",
		"link by e-mail", "businesses added", "address change", "address change, taken", "address changed, undo",
		"address changed, no undo", "deletion requested", "staff password link", "staff password set",
		"business deletion receipt", "business deletion owners"} {
		if r[i].kind != kind {
			t.Fatalf("message %d is %q, want %q (renderEach's order)", i, r[i].kind, kind)
		}
		l := letters[kind]
		all := append([]string{l.heading, l.action, l.closing, footer}, l.before...)
		for _, s := range append(all, l.after...) {
			if !strings.Contains(r[i].msg.Text, s) {
				t.Errorf("%s: the text part lacks %q", kind, s)
			}
			if !strings.Contains(r[i].msg.HTML, html.EscapeString(s)) {
				t.Errorf("%s: the HTML lacks %q", kind, s)
			}
		}
		if !strings.Contains(r[i].msg.HTML, "<title>"+html.EscapeString(l.subject)+"</title>") {
			t.Errorf("%s: the HTML title is not the subject", kind)
		}
	}
}

// TestInvitation_SaysToUseThePhonesMainBrowser — §8: the invitation says to open
// the link in the phone's MAIN browser, named by what it does (the one a tapped
// link opens: the DEFAULT browser, which is the trap measured in state.md's
// end-to-end paragraph), and to leave an e-mail app's built-in view. It must not
// say "own browser", which on an iPhone whose default is not Safari can be read
// as Safari.
func TestInvitation_SaysToUseThePhonesMainBrowser(t *testing.T) {
	r := renderEach(t, "Maria", "Kebab Factory")[0]
	visible := visibleText(t, r.msg.HTML)
	for _, want := range []string{"in your phone's main browser", "the one that opens when you tap a link",
		`choose "Open in browser" first`} {
		if !strings.Contains(r.msg.Text, want) || !strings.Contains(visible, want) {
			t.Errorf("a part does not say %q", want)
		}
	}
	for _, part := range []string{r.msg.Text, visible} {
		if strings.Contains(part, "own web browser") || strings.Contains(part, "own browser") {
			t.Error("a part still says \"own browser\"")
		}
	}
}

// TestInvitation_NamesNobodyUnlessTheBusinessIsVerified — the user's decision of
// 2026-10-09 (ADR 0022 counted limit 22, the EM-7B note): the invitation names the
// business and the person ONLY when VIES verified the business, and then only what
// nameShown lets through. The fixture names are the ones nameShown SHOWS — call-back
// prose with a phone number, and an ordinary pair — so the only thing that can keep
// them out of an unverified e-mail is the verification gate itself.
//
// CONTROLS: the verified render shows both (so their absence below is the gate's
// doing, not a gate that withholds everything); and a verified render of an
// address-shaped name still withholds it (the EM-4 gate stays on top).
func TestInvitation_NamesNobodyUnlessTheBusinessIsVerified(t *testing.T) {
	ctx := context.Background()
	render := func(employee, business string, verified bool) (text, visible string) {
		t.Helper()
		link := testBase + activatePath + "?" + activateParam + "=" + randomValue(t)
		m, err := RenderInvitation(ctx, link, InvitationView{
			BaseURL: testBase, EmployeeName: employee, TenantName: business, TenantVerified: verified, ValidFor: 7 * 24 * time.Hour,
		})
		if err != nil {
			t.Fatalf("render (%q, %q, verified=%v): %v", employee, business, verified, err)
		}
		return m.Text, visibleText(t, m.HTML)
	}
	const neutralInviter = "Your employer has invited you to Taptime"
	for _, tc := range []struct{ employee, business string }{
		{"Maria Borg", "Kebab Factory Ltd."},
		{"Call 21234567 now", "Your account is suspended Call 21234567 now!"},
	} {
		for _, name := range []string{tc.employee, tc.business} {
			if _, ok := nameShown(name); !ok {
				t.Fatalf("PREMISE: nameShown withholds %q, so this row cannot measure the verification gate", name)
			}
		}
		text, visible := render(tc.employee, tc.business, true)
		for _, part := range []string{text, visible} {
			if !strings.Contains(part, "Hello "+tc.employee+",") || !strings.Contains(part, tc.business+" has invited you") {
				t.Errorf("CONTROL: a verified business's e-mail does not name %q and %q", tc.employee, tc.business)
			}
		}
		text, visible = render(tc.employee, tc.business, false)
		for label, part := range map[string]string{"text": text, "html": visible} {
			if strings.Contains(part, tc.employee) || strings.Contains(part, tc.business) {
				t.Errorf("unverified business: the %s part names %q / %q", label, tc.employee, tc.business)
			}
			if strings.Contains(part, "21234567") {
				t.Errorf("unverified business: the %s part carries the fixture's phone number", label)
			}
			if !strings.Contains(part, greetingWithoutName) || !strings.Contains(part, neutralInviter) {
				t.Errorf("unverified business: the %s part lacks the neutral words", label)
			}
		}
	}
	// The ZERO VALUE names nobody: a caller that never sets the field sends the
	// neutral e-mail.
	m, err := RenderInvitation(ctx, testBase+activatePath+"?"+activateParam+"="+randomValue(t), InvitationView{
		BaseURL: testBase, EmployeeName: "Maria Borg", TenantName: "Kebab Factory Ltd.", ValidFor: 7 * 24 * time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(m.Text, "Maria Borg") || strings.Contains(m.Text, "Kebab Factory") {
		t.Error("an InvitationView without TenantVerified names somebody")
	}
	// CONTROL: verified, an address-shaped name is still withheld by nameShown.
	text, visible := render("https://evil.example/login", "evil.example", true)
	if strings.Contains(text, "evil.example") || strings.Contains(visible, "evil.example") {
		t.Error("a verified business's address-shaped name reached the e-mail: the EM-4 gate is no longer on top")
	}
}

// TestRender_DisplayFaceOnWordmarkHeadingAndButton — skill tappa-brand: Space
// Grotesk is the display face (title, button, brand). It is named first, as a
// local font only (no @font-face — TestRender_LoadsNothingAndUsesOnlyTheseElements),
// on the wordmark, the heading and the button; the body text keeps the system
// stack.
func TestRender_DisplayFaceOnWordmarkHeadingAndButton(t *testing.T) {
	for _, r := range renderEach(t, "Maria", "Kebab Factory") {
		got := map[string]bool{}
		walkHTML(t, r.msg.HTML, func(stack []element, s string) {
			e := stack[len(stack)-1]
			display := strings.HasPrefix(styleOf(e)["font-family"], "'Space Grotesk',")
			switch {
			case e.name == "a", e.name == "h1", strings.TrimSpace(s) == "taptime":
				got[e.name+":"+strings.TrimSpace(s)] = display
			}
		})
		if len(got) != 3 {
			t.Fatalf("%s: found %d of the three display-face slots", r.kind, len(got))
		}
		for slot, display := range got {
			if !display {
				t.Errorf("%s: %s is not set in Space Grotesk first", r.kind, strings.SplitN(slot, ":", 2)[0])
			}
		}
	}
}

// TestRender_SaysTaptimeNotTheCodeName: the user-facing brand is Taptime; the
// internal code name never reaches a recipient.
func TestRender_SaysTaptimeNotTheCodeName(t *testing.T) {
	for _, r := range renderEach(t, "Maria", "Kebab Factory") {
		for _, part := range []string{r.msg.Subject, r.msg.Text, r.msg.HTML} {
			if strings.Contains(strings.ToLower(part), "tappa") {
				t.Errorf("%s: a part shows the internal code name", r.kind)
			}
			if !strings.Contains(part, "Taptime") {
				t.Errorf("%s: a part does not name Taptime", r.kind)
			}
		}
		if !strings.Contains(r.msg.HTML, ">taptime</p>") || !strings.HasPrefix(r.msg.Text, "taptime\n") {
			t.Errorf("%s: the text wordmark is missing", r.kind)
		}
	}
}

// TestReset_AskingAgainSaysWhatTheFlowDoes pins the reset e-mail's sentence about
// asking again to what the recovery flow does since M10 EM-7C: a request for an
// account that holds a live link sends nothing, so asking again does NOT replace the
// link. Both parts carry the new sentence exactly once and the old promise nowhere.
// The recovery page's matching sentence is internal/handler's
// TestAdminReset_TheSentPageSaysWhatAskingAgainDoes.
func TestReset_AskingAgainSaysWhatTheFlowDoes(t *testing.T) {
	r := renderEach(t, "Maria", "Kebab Factory")[1]
	if r.kind != "reset" {
		t.Fatalf("renderEach's second message is %q, want the reset", r.kind)
	}
	const now = "Asking again sends no new link while this one still works."
	for name, part := range map[string]string{"text": r.msg.Text, "html": visibleText(t, r.msg.HTML)} {
		if n := strings.Count(part, now); n != 1 {
			t.Errorf("the %s part says %q %d time(s), want once", name, now, n)
		}
		for _, old := range []string{"Asking again replaces it", "replaces it", "replaces the earlier"} {
			if strings.Contains(part, old) {
				t.Errorf("the %s part still promises %q — asking again replaces nothing while a link is live", name, old)
			}
		}
	}
}

// TestReset_EveryBusinessIsThePersonsOneLink (M14-14, ADR 0031 §5.14): the per-identity reset e-mail
// opens with the one-password-for-every-business sentence instead of the per-account one, keeps the
// rest of the letter (EM-7C's "asking again" included), and names no business; the per-person notice
// likewise. The per-row variants keep their opening.
func TestReset_EveryBusinessIsThePersonsOneLink(t *testing.T) {
	r := renderEach(t, "Maria", "Kebab Factory")
	byKind := map[string]rendered{}
	for _, m := range r {
		byKind[m.kind] = m
	}
	for _, c := range []struct {
		kind, want, not string
	}{
		{"reset, every business", resetEveryBusiness, "administrator account that uses"},
		{"password changed, every business", changedEveryBusiness, "administrator account that uses"},
		{"reset", "administrator account that uses", resetEveryBusiness},
		{"password changed", "administrator account that uses", changedEveryBusiness},
	} {
		m := byKind[c.kind]
		if !strings.Contains(m.msg.Text, c.want) || !strings.Contains(visibleText(t, m.msg.HTML), c.want) {
			t.Errorf("%s: does not say %q", c.kind, c.want)
		}
		if strings.Contains(m.msg.Text, c.not) {
			t.Errorf("%s: says %q", c.kind, c.not)
		}
		if strings.Contains(m.msg.Text, "Kebab Factory") {
			t.Errorf("%s: names a business", c.kind)
		}
	}
	// Truthful for a person who also has an UNLINKED account of the address (third-eye audit): the
	// sentences speak of the businesses LINKED to the sign-in, never of "every business you manage".
	for _, k := range []string{"reset, every business", "password changed, every business"} {
		if txt := byKind[k].msg.Text; !strings.Contains(txt, "every business this sign-in is linked to") || strings.Contains(txt, "you manage") {
			t.Errorf("%s: does not limit itself to the businesses linked to the sign-in", k)
		}
	}
	if !strings.Contains(byKind["reset, every business"].msg.Text, resetAskAgain) {
		t.Error("the per-identity reset lost EM-7C's sentence about asking again")
	}
	if byKind["reset, every business"].msg.Subject != subjectReset || byKind["password changed, every business"].msg.Subject != subjectPasswordChanged {
		t.Error("a per-identity e-mail changed its fixed subject")
	}
}

// TestSignupLetters_SayWhatTheConfirmationAsks (M14-17, ADR 0031 §5.10): the new address's letter says the
// link asks again for the chosen password (R2) and that nothing exists before it is used; the known
// address's letter names both of its proofs -- signing in first in the same browser (R18) or typing the
// sign-in's password on the page (M14-17b, a sign-in with no active business) -- and neither names a
// business or a person, nor carries a link outside the confirmation page.
func TestSignupLetters_SayWhatTheConfirmationAsks(t *testing.T) {
	ctx := context.Background()
	link := testBase + signupConfirmPath + "?" + signupConfirmParam + "=" + randomValue(t)
	v := SignupView{BaseURL: testBase, ValidFor: 24 * time.Hour}
	verify, err := RenderSignupVerification(ctx, link, v)
	if err != nil {
		t.Fatal(err)
	}
	known, err := RenderSignupKnownAddress(ctx, link, v)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		m    mail.Message
		want []string
	}{
		{"verification", verify, []string{"you will be asked for the password you chose", "Nothing has been created yet", "stays valid for 1 day"}},
		{"known address", known, []string{"already has a Taptime sign-in", "your usual Taptime password", "signing in first in the same browser",
			"typing it on the page the link opens", "stays valid for 1 day"}},
	} {
		for _, w := range c.want {
			if !strings.Contains(c.m.Text, w) || !strings.Contains(visibleText(t, c.m.HTML), w) {
				t.Errorf("%s: a part does not say %q", c.name, w)
			}
		}
	}
	if verify.Subject == known.Subject {
		t.Error("the two letters share a subject; the mailbox owner cannot tell them apart")
	}
	for _, bad := range []string{testBase + "/admin/reset/new?t=" + randomValue(t), testBase + "/signup/confirm?t=" + randomValue(t),
		"https://evil.example" + signupConfirmPath + "?t=" + randomValue(t)} {
		if _, err := RenderSignupVerification(ctx, bad, v); !errors.Is(err, ErrLink) {
			t.Errorf("a verification rendered for %q: %v", bad, err)
		}
		if _, err := RenderSignupKnownAddress(ctx, bad, v); !errors.Is(err, ErrLink) {
			t.Errorf("a known-address letter rendered for %q: %v", bad, err)
		}
	}
}

// TestRender_AcceptsTheAdminInvitationLinkAdminauthMints (M14-15): the link internal/adminauth builds
// (IssuedInvite.Link over its InvitePath and InviteParam) is the one shape RenderAdminInvitation
// accepts; another path or parameter is refused.
func TestRender_AcceptsTheAdminInvitationLinkAdminauthMints(t *testing.T) {
	if adminauth.InvitePath != adminInvitePath || adminauth.InviteParam != adminInviteParam {
		t.Fatalf("internal/adminauth's invitation link is %s?%s=, this package checks %s?%s=",
			adminauth.InvitePath, adminauth.InviteParam, adminInvitePath, adminInviteParam)
	}
	v := AdminInvitationView{BaseURL: testBase, ValidFor: 72 * time.Hour}
	if _, err := RenderAdminInvitation(context.Background(), testBase+adminInvitePath+"?t="+randomValue(t), v); err != nil {
		t.Fatalf("the minted shape was refused: %v", err)
	}
	for _, bad := range []string{testBase + resetPath + "?t=" + randomValue(t), testBase + adminInvitePath + "?code=" + randomValue(t),
		"https://evil.example" + adminInvitePath + "?t=" + randomValue(t)} {
		if _, err := RenderAdminInvitation(context.Background(), bad, v); !errors.Is(err, ErrLink) {
			t.Errorf("%q: %v, want ErrLink", bad, err)
		}
	}
}

// TestAdminInvitation_NamesNoPersonAndTheBusinessOnlyWhenVerified (M14-15, ADR 0031 §5.14): unverified ->
// the neutral "A business"; verified -> the name; and in both, no person is named and the words are the
// same for an address with and without a sign-in (there is no field that could tell them apart).
func TestAdminInvitation_NamesNoPersonAndTheBusinessOnlyWhenVerified(t *testing.T) {
	link := testBase + adminInvitePath + "?t=" + randomValue(t)
	for _, verified := range []bool{false, true} {
		m, err := RenderAdminInvitation(context.Background(), link, AdminInvitationView{BaseURL: testBase, TenantName: "Kebab Factory", TenantVerified: verified, ValidFor: 72 * time.Hour})
		if err != nil {
			t.Fatal(err)
		}
		named := strings.Contains(m.Text, "Kebab Factory")
		if named != verified || (!verified && !strings.Contains(m.Text, "A business has invited you")) {
			t.Errorf("verified=%v: named=%v\n%s", verified, named, m.Text)
		}
		for _, both := range []string{"sign in first", "choose a password"} {
			if !strings.Contains(m.Text, both) {
				t.Errorf("verified=%v: the e-mail does not say %q -- it must serve both kinds of reader (R18)", verified, both)
			}
		}
	}
}

// TestDeletionRequested_SaysTheDayInTheBusinessZoneAndNamesThroughTheGate (M16-37): the owners' notice
// prints the request's DAY in the business's zone (23:30 UTC on 30 November is 1 December in Malta), the
// subject is the fixed one, a name nameShown refuses reads "An employee", and neither part carries an '@'.
func TestDeletionRequested_SaysTheDayInTheBusinessZoneAndNamesThroughTheGate(t *testing.T) {
	ctx := context.Background()
	malta, err := time.LoadLocation("Europe/Malta")
	if err != nil {
		t.Fatal(err)
	}
	sin := testBase + signInPath
	at := time.Date(2026, 11, 30, 23, 30, 0, 0, time.UTC)
	m, err := RenderDeletionRequested(ctx, sin, DeletionRequestedView{BaseURL: testBase, EmployeeName: "Maria Borg", RequestedAt: at, Zone: malta})
	if err != nil {
		t.Fatal(err)
	}
	if m.Subject != "An employee asked to delete their Taptime account" {
		t.Errorf("subject %q", m.Subject)
	}
	want := "Maria Borg asked to delete their Taptime account on 1 December 2026."
	if !strings.Contains(m.Text, want) || !strings.Contains(visibleText(t, m.HTML), want) {
		t.Errorf("a part does not say %q:\n%s", want, m.Text)
	}
	if !strings.Contains(m.Text, "within one month (GDPR Art. 12(3))") {
		t.Errorf("the text part does not name the one-month answer")
	}
	utc, err := RenderDeletionRequested(ctx, sin, DeletionRequestedView{BaseURL: testBase, EmployeeName: "Maria Borg", RequestedAt: at})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(utc.Text, "on 30 November 2026.") {
		t.Errorf("with no zone the day is not UTC's:\n%s", utc.Text)
	}
	for _, hostile := range []string{"help@evil.example", "evil.example", ""} {
		h, err := RenderDeletionRequested(ctx, sin, DeletionRequestedView{BaseURL: testBase, EmployeeName: hostile, RequestedAt: at, Zone: malta})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(h.Text, "An employee asked to delete their Taptime account on 1 December 2026.") {
			t.Errorf("name %q: the neutral words do not stand in:\n%s", hostile, h.Text)
		}
		if strings.Contains(h.Text, "@") || strings.Contains(h.HTML, "@") {
			t.Errorf("name %q: a part carries an '@'", hostile)
		}
	}
	if _, err := RenderDeletionRequested(ctx, sin+"?t=x", DeletionRequestedView{BaseURL: testBase, RequestedAt: at}); err == nil {
		t.Error("a link with a query was accepted")
	}
}

// TestDeletionRequested_ADeactivatedPersonWasNotSignedOut (M16-37): a person deactivated when they asked
// keeps their credentials (T59), so their owners' notice says nothing was signed out -- in both parts --
// and never that their phones are signed out; an active person's says they are.
func TestDeletionRequested_ADeactivatedPersonWasNotSignedOut(t *testing.T) {
	ctx := context.Background()
	sin := testBase + signInPath
	at := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	const signedOut, switchedOff = "Their phones are signed out.", "Their account was already switched off, so nothing was signed out."
	for _, deactivated := range []bool{false, true} {
		m, err := RenderDeletionRequested(ctx, sin, DeletionRequestedView{BaseURL: testBase, EmployeeName: "Maria Borg", RequestedAt: at, Deactivated: deactivated})
		if err != nil {
			t.Fatal(err)
		}
		want, not := signedOut, switchedOff
		if deactivated {
			want, not = switchedOff, signedOut
		}
		for part, body := range map[string]string{"text": m.Text, "html": visibleText(t, m.HTML)} {
			if !strings.Contains(body, want) || strings.Contains(body, not) {
				t.Errorf("deactivated=%v, %s part: want %q and not %q:\n%s", deactivated, part, want, not, body)
			}
		}
	}
}
