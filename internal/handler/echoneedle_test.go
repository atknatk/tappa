package handler

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// echoNeedleMinRunes is the length from which an alphabet-only needle is negligible by chance: a page carries a
// 43-character base64url CSRF token (cookies.go) and, on the tap and claim screens, a signed context token, so
// a needle of n such characters turns up in them about 43/64^n of the time -- at 16, never in practice.
const echoNeedleMinRunes = 16

// inTokenAlphabet reports whether r is a character a random token on a page can be made of: base64 (+ / =),
// base64url (- _), hex and decimal digits, and the '.' that joins a signed token's payload to its MAC (the claim
// and tap ctx, claimcontext.go) all fall inside these ranges.
func inTokenAlphabet(r rune) bool {
	return (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || strings.ContainsRune("+/=-_.", r)
}

// echoNeedle fails the test when needle -- a value a "never echoed back" check looks for in a page -- could be
// found in the page's random tokens by chance: shorter than echoNeedleMinRunes and made only of inTokenAlphabet's characters.
// Such a check goes red now and then with nothing echoed (TestAdminResetSubmit_AMistypedConfirmationCostsNoDigest
// did with "Zq7"). A short needle stays usable when it carries a character outside the alphabet ('~', '!', a
// space): no token can hold it, and a page that did echo it is still caught. The empty needle is the caller's
// to skip.
func echoNeedle(t *testing.T, needle string) {
	t.Helper()
	if echoNeedleByChance(needle) {
		t.Fatalf("test bug: the echo needle %q is %d characters of a token's alphabet; a random CSRF or context "+
			"token can hold it by chance. Give it a character outside the alphabet, or %d characters",
			needle, utf8.RuneCountInString(needle), echoNeedleMinRunes)
	}
}

// echoNeedleByChance is echoNeedle's question: could a random token on the page hold needle?
func echoNeedleByChance(needle string) bool {
	if needle == "" || utf8.RuneCountInString(needle) >= echoNeedleMinRunes {
		return false
	}
	for _, r := range needle {
		if !inTokenAlphabet(r) {
			return false
		}
	}
	return true
}

// TestEchoNeedle_RefusesWhatATokenCanHold pins the guard both ways: the flake's value is refused, a distinctive
// short value and a long one pass.
func TestEchoNeedle_RefusesWhatATokenCanHold(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		needle string
		ok     bool
	}{
		{"Zq7", false},
		{"zzqqxx", false},
		{"482913", false},
		{"q.Z", false},
		{"~!Zq7!~", true},
		{"a good one", true},
		{"a-good-enough-password", true},
		{"", true},
	} {
		if got := !echoNeedleByChance(c.needle); got != c.ok {
			t.Errorf("echoNeedle(%q) passes = %v, want %v", c.needle, got, c.ok)
		}
	}
}
