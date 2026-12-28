package handler

// approvehere_landing_db_test.go -- a MEASUREMENT for the App Store review note (build 4, 2026-12-28).
// The app's waiting screen has "Are you the manager? Approve it on this phone", which opens the panel's
// People page (`<base>/admin/employees`, ActivationModel.peopleURL) in Safari. A manager who is not
// signed in there signs in first. The question the review note's fallback sentence depends on: after
// that sign-in, is the manager back on /admin/employees -- the page with "Phones waiting for approval"
// -- or somewhere else?
//
// A simulator UI test cannot drive Safari inside the app's flow, so this is the HTTP-level twin: the
// real panel handler over real Postgres, a browser with no session (a cookie jar of its own) that
// GETs the link the app opens, follows it to the sign-in form, POSTs the harness's own invented
// owner (local test values only) and records every redirect target. The same walk runs on both
// sign-in paths: the legacy row and the identity (TAPPA_ADMIN_IDENTITY).

import (
	"net/http"
	"strings"
	"testing"
)

// peopleLink is the path of the link the waiting screen opens (mobile/ios ActivationModel.peopleURL,
// mobile/android's twin): the People page.
const peopleLink = "/admin/employees"

// walkApproveHere is the signed-out manager's walk; it returns the sign-in's redirect target.
func walkApproveHere(t *testing.T, p *panelHarness, login func() (*http.Response, string)) string {
	t.Helper()
	res, _ := p.get(t, peopleLink)
	if res.StatusCode != http.StatusSeeOther {
		t.Fatalf("GET %s signed out answered %d, want 303 to the sign-in form", peopleLink, res.StatusCode)
	}
	first := res.Header.Get("Location")
	if first != adminLoginPath {
		t.Fatalf("GET %s signed out goes to %q, want %q", peopleLink, first, adminLoginPath)
	}
	res, _ = login()
	if res.StatusCode != http.StatusSeeOther {
		t.Fatalf("sign-in answered %d, want 303", res.StatusCode)
	}
	landing := res.Header.Get("Location")
	res, page := p.get(t, landing)
	t.Logf("MEASURED: GET %s (signed out) -> 303 %s; sign-in -> 303 %s; GET %s -> %d %q; the page names %q: %v",
		peopleLink, first, landing, landing, res.StatusCode, res.Header.Get("Location"),
		"Phones waiting for approval", strings.Contains(page, "Phones waiting for approval"))
	return landing
}

// TestApproveHereLink_SignInLandsOnThePanelHomeNotPeople pins what was measured: the sign-in does not
// carry the People page through -- the form at /admin/login takes no return path, and a successful
// sign-in lands on /admin. A manager who signed in from the app's link must open People by hand, and the
// review note has to say so. If this test starts failing because the landing became /admin/employees, the
// note's fallback sentence can go.
func TestApproveHereLink_SignInLandsOnThePanelHomeNotPeople(t *testing.T) {
	t.Run("legacy sign-in", func(t *testing.T) {
		p := newPanelHarnessWith(t, panelHarnessOptions{})
		b := p.anotherBrowser(t)
		got := walkApproveHere(t, b, func() (*http.Response, string) {
			return (&idPanel{panelHarness: b}).login(t, p.email, p.password)
		})
		if got != "/admin" {
			t.Fatalf("the sign-in landed on %q, want /admin (the landing the review note describes)", got)
		}
	})
	t.Run("identity sign-in", func(t *testing.T) {
		p := newIDPanel(t, panelHarnessOptions{})
		p.link(t, p.adminID, p.identity(t, p.email, ownerDigest))
		b := &idPanel{panelHarness: p.anotherBrowser(t), owner: p.owner}
		got := walkApproveHere(t, b.panelHarness, func() (*http.Response, string) {
			return b.login(t, p.email, p.password)
		})
		if got != "/admin" {
			t.Fatalf("the sign-in landed on %q, want /admin (the landing the review note describes)", got)
		}
	})
}
