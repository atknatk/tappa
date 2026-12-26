package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// constantTimeInventory is every PRODUCTION file that compares a secret in
// constant time, and how many such comparisons it performs.
//
// 🔴 WHY A NUMBER PER FILE AND NOT JUST "IT IMPORTS crypto/subtle" (backlog T53).
// M2-08 measured the failure this exists for: replacing
// subtle.ConstantTimeCompare with bytes.Equal in internal/sun/verify_mac.go left
// the ENTIRE SUITE GREEN, and scripts/redline-check.sh reports that class as a WARN
// — which `make audit` does not fail on. That one file was then pinned by
// internal/sun/verify_mac_test.go reading its own source. The rest had nothing
// holding them, and they are the ones an ATTACKER FEEDS: CSRF tokens,
// signed-cookie verifications, a password-reset token, an employee action
// confirmation, a tenant match.
//
// ⚠️ THE BACKLOG SAID "eighteen production sites in ten files" AND THAT NUMBER WAS
// A GREP'S, NOT A COMPILER'S. Re-measured here through go/ast: 14 CALLS in 9 files.
// ⚠️ THAT PAIR IS HISTORICAL (M2-08) AND READS LIKE A CURRENT MEASUREMENT, WHICH IS
// WHY IT IS DATED NOW: the map below has since grown to 18 comparisons in 11 files
// as internal/sun's EV2 and ChangeKey gates were added. The test itself reports the
// live figures on every run.
// The four missing ones are COMMENTS that name the function (one in
// internal/config/config.go, two in internal/sun/verify_mac.go, one in
// internal/session/manager.go), and the tenth "file" is internal/session/manager.go,
// which does not import crypto/subtle at all — its comment says, deliberately, that
// this package does NO Go-side comparison of a hash or token because the database
// does the matching. It is therefore absent from the inventory below rather than
// listed with a zero: a zero would assert "nothing here", which is exactly the
// state a deletion produces.
//
// The ones in internal/config are a lighter class and are deliberately still here:
// they compare TWO SECRETS with each other (session key against invite key, KEK
// against previous KEK, an operator key against every other key — M10 OP-7), so
// there is no attacker input to drive a timing channel —
// but a rule that exempts "the ones we think are safe" is a rule that has to be
// re-argued every time somebody edits it.
//
// 🔴 IT RATCHETS BOTH WAYS, for the reason cmd/tappa's dangling-citation budget
// gives: with "at least", the number is a high-water mark and a deleted comparison
// buys itself an exemption. Adding a comparison also fails until this map is
// edited, which is the visible-in-review step that is the whole point.
//
// ⚠️ COUNTED LIMIT, THE SAME ONE verify_mac_test.go WRITES DOWN: a source-reading
// test reads TEXT, not semantics. Moving a comparison into a helper in another file
// moves it out of this map's sight — the count in the file that lost it goes down
// and this test goes red, but the count in the file that gained it would have to be
// added by hand, and nothing here proves the helper is still constant time. What it
// does hold is the mutation that actually happens: somebody "simplifies" a
// comparison in place.
var constantTimeInventory = map[string]int{
	// Three SECRET-TO-SECRET comparisons: the session key against the invite key,
	// the KEK against the previous KEK, and (M10 OP-7) each operator key against
	// every other key -- one call site walked over the pairs. No attacker input
	// reaches any of them.
	"internal/config/config.go": 3,
	// Issue #37 (ADR 0047 §5.2 step 5): the PKCE S256 digest against the code's stored challenge.
	"internal/oauth/params.go": 1,
	// The password-reset token: presented by whoever holds the link.
	"internal/handler/adminreset.go": 1,
	// The panel CSRF token.
	"internal/handler/cookies.go": 1,
	// The deactivation confirmation: a CSRF token and a signed cookie.
	"internal/handler/deactivateconfirm.go": 2,
	// The employee-action confirmation token.
	"internal/handler/employeeactions.go": 1,
	// The rule-change confirmation precheck (M12-38): the confirmation cookie against
	// the posted token, before any rulebook read. Attacker-fed (the form field).
	"internal/handler/policyactions.go": 1,
	// The login state: CSRF, the signed cookie, and the tenant match.
	"internal/handler/logincontext.go": 3,
	// The panel session's password proof (M14-07, ADR 0031 §5.2): Issue checks the
	// Verified's Proof -- a MAC of the digest the password verified against, carried
	// through the picker's cookie -- against the MAC of the row's CURRENT digest.
	// Attacker-fed in shape (the cookie travels through the browser; its own signature
	// is checked first), so it decides an authentication outcome.
	"internal/adminauth/proof.go": 1,
	// The panel form's tenant binding (M14-10a, ADR 0031 §5.5): the `tb` query value a
	// POST carries against the binding of the session's tenant under its raw token. It
	// is ATTACKER-FED (the query string) and it is a synchronizer token, so it decides
	// whether a write reaches the handler at all.
	"internal/adminauth/formbind.go": 1,
	// The switch's synchronizer token (M14-10, ADR 0031 §5.4): the posted csrf field against
	// HMAC(key from the raw session token, "tappa/admin-switch/v1|" + session_id). ATTACKER-FED
	// (the form body), and it decides whether a request may move the session to another business.
	"internal/adminauth/switchtoken.go": 1,
	// The signup state: CSRF and the signed cookie.
	"internal/handler/signupstate.go": 2,
	// The tap context's signed cookie (parseHeld), and -- M16-23 -- liveShaped's check of the same
	// signature before it lets a context choose the words of a refusal (attacker-fed: the form field).
	"internal/handler/tapcontext.go": 2,
	// The claim card's signed context (M15-17): the posted MAC against the one this
	// session's key computes. Attacker-fed (the form field).
	"internal/handler/claimcontext.go": 1,
	// The leave request page's form token (M17-56): the posted MAC against the one this session's
	// derived key computes. Attacker-fed (the form field).
	"internal/handler/myleave/myleave.go": 1,
	// The punch claim decision's confirmation subject (M15-18 review round): the subject the panel's
	// step was signed for against the one Decide computes under the lock. Not a secret -- the MAC was
	// checked in the panel -- but caller-carried, so compared the redline's way.
	"internal/domain/claim/decide.go": 1,
	// The chip's SDM MAC (CLAUDE.md §4.7). Also pinned, more strictly, by
	// internal/sun/verify_mac_test.go, which asserts the SPELLING inside verifyMAC.
	"internal/sun/verify_mac.go": 1,
	// EV2 secure messaging, the PERSONALISATION side (M8-05 FAZ B2a, ADR 0017).
	// Two comparisons, and they are different classes:
	//   EV2AuthPart2       — the chip's echoed RndA against the one we sent. This
	//                        IS the authentication of AuthenticateEV2First: without
	//                        it nothing has proven the chip holds the key, so a
	//                        bytes.Equal here leaks how much of a forged echo was
	//                        right to whoever is holding the plaque.
	//   EV2UnwrapResponseFull — the chip's truncated response MAC. Attacker-facing
	//                        by construction: the relay carries these bytes
	//                        (ADR 0017 §2.2 says to assume the phone is hostile).
	"internal/sun/ev2.go": 2,
	// ChangeKey's two VALUE gates, both secret-to-secret and both of the lighter
	// class the internal/config entries above describe: the new plaque key against
	// the all-zero factory transport value (datasheet §8.2.4.2), and the new key
	// against the old one (a write that would change nothing). No attacker input
	// reaches either — the new key is our own crypto/rand output — but "the ones we
	// think are safe" is not a category that survives an edit, which is the same
	// argument the config entries make.
	"internal/sun/changekey.go": 2,
	// The platform operator's sign-in (M10 OP-6, ADR 0020 §3). Both are ATTACKER-FED:
	//   totp.go      — the six typed digits against each candidate of the ±1-step
	//                  window. One call site, walked for all three steps with no early
	//                  exit (operatorauth's TestVerifyCode_TheWindowIsWalkedWholeInConstantTime
	//                  reads that loop's shape; this map holds the count).
	//   challenge.go — the login challenge's MAC, a cookie value the client presents.
	"internal/operatorauth/totp.go":      1,
	"internal/operatorauth/challenge.go": 1,
}

// TestConstantTimeComparisonsAreWhereTheyWere generalises internal/sun's
// source-reading invariant to every production file that compares a secret.
func TestConstantTimeComparisonsAreWhereTheyWere(t *testing.T) {
	t.Parallel()

	got := map[string]int{}
	var unguarded []string

	err := filepath.Walk(repoRoot, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			rel, rerr := filepath.Rel(repoRoot, path)
			if rerr == nil && skipGoDir(rel) {
				return filepath.SkipDir
			}
			return nil
		}
		// Generated code and tests are out of scope for the same reason
		// TestObservability_EveryLoggerCallSiteIsSpelledLog leaves them out: this is
		// a rule about the PRODUCTION comparison, and a test may legitimately write
		// bytes.Equal to demonstrate the difference.
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") ||
			strings.HasSuffix(path, "_templ.go") || strings.Contains(path, "/internal/store/") {
			return nil
		}
		fset := token.NewFileSet()
		f, perr := parser.ParseFile(fset, path, nil, 0)
		if perr != nil {
			return nil // the compiler owns syntax
		}
		rel, _ := filepath.Rel(repoRoot, path)
		rel = filepath.ToSlash(rel)

		// A comparison is GUARDED when its result is compared with the literal 1.
		// subtle.ConstantTimeCompare returns an int, so `if subtle.…(a, b) {` does
		// not compile — but `_ = subtle.…(a, b)`, or comparing against a variable
		// that happens to hold 0, does, and both would be a comparison that decides
		// nothing while looking like a guard.
		guarded := map[ast.Node]bool{}
		ast.Inspect(f, func(n ast.Node) bool {
			bin, ok := n.(*ast.BinaryExpr)
			if !ok || (bin.Op != token.EQL && bin.Op != token.NEQ) {
				return true
			}
			for _, pair := range [][2]ast.Expr{{bin.X, bin.Y}, {bin.Y, bin.X}} {
				if isConstantTimeCall(pair[0]) && isLiteralOne(pair[1]) {
					guarded[pair[0]] = true
				}
			}
			return true
		})

		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || !isConstantTimeCall(call) {
				return true
			}
			got[rel]++
			if !guarded[call] {
				unguarded = append(unguarded,
					fmt.Sprintf("%s:%d", rel, fset.Position(call.Pos()).Line))
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatalf("walking the repository: %v", err)
	}

	// CONTROL: the walk really reached production code. Without this the whole test
	// could pass on an empty result set if the traversal ever regressed.
	if len(got) < 5 {
		t.Fatalf("only %d files hold a constant-time comparison; the walk has gone blind", len(got))
	}

	for _, u := range unguarded {
		t.Errorf("%s: the result of subtle.ConstantTimeCompare is not compared with 1, so the "+
			"call decides nothing while looking like a guard", u)
	}

	for _, rel := range unionKeys(got, constantTimeInventory) {
		want, inInventory := constantTimeInventory[rel]
		have := got[rel]
		switch {
		case !inInventory:
			t.Errorf("%s performs %d constant-time comparison(s) and is not in "+
				"constantTimeInventory. Add it in this change, with a line saying WHAT it "+
				"compares — the inventory is what makes a deletion visible", rel, have)
		case have == 0:
			t.Errorf("%s is in constantTimeInventory expecting %d comparison(s) and now has "+
				"NONE. If a secret comparison was replaced by bytes.Equal or ==, that is the "+
				"timing leak this test exists for; if it moved, lower the number HERE in the "+
				"same change", rel, want)
		case have != want:
			t.Errorf("%s performs %d constant-time comparison(s), inventory says %d. Growing "+
				"is not free either: say what the new one compares", rel, have, want)
		}
	}
	for rel, want := range constantTimeInventory {
		if _, ok := got[rel]; !ok {
			t.Errorf("constantTimeInventory expects %d constant-time comparison(s) in %s, "+
				"which now has none at all (renamed, deleted, or the comparison went away)",
				want, rel)
		}
	}
	t.Logf("%d production files, %d constant-time comparisons, %d unguarded",
		len(got), totalCount(got), len(unguarded))
}

func isConstantTimeCall(e ast.Expr) bool {
	call, ok := e.(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "ConstantTimeCompare" {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	return ok && pkg.Name == "subtle"
}

func isLiteralOne(e ast.Expr) bool {
	lit, ok := e.(*ast.BasicLit)
	return ok && lit.Kind == token.INT && lit.Value == "1"
}

func unionKeys(a, b map[string]int) []string {
	seen := map[string]bool{}
	var out []string
	for _, m := range []map[string]int{a, b} {
		for k := range m {
			if !seen[k] {
				seen[k] = true
				out = append(out, k)
			}
		}
	}
	sort.Strings(out)
	return out
}

func totalCount(m map[string]int) int {
	n := 0
	for _, v := range m {
		n += v
	}
	return n
}
