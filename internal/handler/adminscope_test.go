package handler

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/domain/tenant"
)

// adminscope_test.go -- M17-03 (ADR 0052 Ç1): a membership's scope that cannot be read ends a panel
// request with a 503 -- never the sign-in page, never the request served as if the person could see
// everything -- and a venue a manager's scope names is refused with its own sentence.

// scopeUnavailableErr is what adminauth.Manager.Verify answers when the scope read fails.
func scopeUnavailableErr() error {
	return fmt.Errorf("adminauth: verify: %w", fmt.Errorf("%w (connection reset by peer)", adminauth.ErrScopeUnavailable))
}

// TestPanel_AScopeThatCannotBeReadIsA503NeverEverything: with Verify answering ErrScopeUnavailable, the
// panel's home, a write route and the sign-in page each answer 503 with the read-failure page -- no
// handler ran, no redirect to sign in, the cookie kept. CONTROL: an ordinary database failure of the
// session read keeps today's answer (303 to the sign-in page). MUTATION (measured): requireLogin without
// its scope check -> the home answers 303, red.
func TestPanel_AScopeThatCannotBeReadIsA503NeverEverything(t *testing.T) {
	admins := &fakeAdmins{verify: func() (adminauth.Resolved, error) { return adminauth.Resolved{}, scopeUnavailableErr() }}
	b := newBrowser(t, newAdminRouter(t, admins, &fakeTrail{}))
	b.cookies[adminauth.CookieName] = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	for _, c := range []struct {
		name, method, path string
		form               url.Values
	}{
		{"the panel's home", http.MethodGet, "/admin", nil},
		{"a write route", http.MethodPost, "/admin/logout", url.Values{}},
		{"the sign-in page", http.MethodGet, "/admin/login", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			rec := b.do(c.method, c.path, c.form)
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("%s %s: %d -> %q, want 503", c.method, c.path, rec.Code, rec.Header().Get("Location"))
			}
			if body := rec.Body.String(); !strings.Contains(body, problemPanelUnavailable.Title) {
				t.Errorf("the 503 is not the read-failure page:\n%s", body)
			}
			if _, ok := b.cookies[adminauth.CookieName]; !ok {
				t.Error("a scope that could not be read cleared the panel cookie (an outage is not a sign-out)")
			}
		})
	}
	if admins.revokeCalls != 0 {
		t.Errorf("the sign-out ran %d times behind an unreadable scope", admins.revokeCalls)
	}

	plain := &fakeAdmins{verify: func() (adminauth.Resolved, error) {
		return adminauth.Resolved{}, fmt.Errorf("adminauth: verify: %w", fmt.Errorf("connection reset by peer"))
	}}
	b2 := newBrowser(t, newAdminRouter(t, plain, &fakeTrail{}))
	b2.cookies[adminauth.CookieName] = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	if rec := b2.do(http.MethodGet, "/admin", nil); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != adminLoginPath {
		t.Errorf("CONTROL: a session read that failed: %d -> %q, want today's 303 -> %s", rec.Code, rec.Header().Get("Location"), adminLoginPath)
	}
}

// TestVenueRemoval_AVenueInAManagersScopeIsItsOwnSentence: the domain refusing a removal because a
// manager's location scope names the venue (00122's ON DELETE RESTRICT key) answers a sentence of its
// own -- who can clear the way -- not a 500 and not the race's "something was added".
func TestVenueRemoval_AVenueInAManagersScopeIsItsOwnSentence(t *testing.T) {
	f := twoVenues()
	id := f.firstVenueID()
	f.refs = map[uuid.UUID]tenant.References{id: {}}
	f.deleteErr = tenant.ErrVenueInManagerScope
	b := venueBrowser(t, f)
	armed := htmlOf(t, b.do(http.MethodGet, locationsHref+"?venue="+id.String()+"&confirm=remove", nil))
	token := confirmTokenFrom(t, armed)
	rec := b.do(http.MethodPost, venueDeleteHref, url.Values{"id": {id.String()}, confirmField: {token}})
	if rec.Code == http.StatusInternalServerError {
		t.Fatal("a venue in a manager's scope answered 500")
	}
	loc := rec.Header().Get("Location")
	if !strings.Contains(loc, "problem=venue-in-scope") {
		t.Fatalf("redirected to %q, want the venue-in-scope word", loc)
	}
	body := htmlOf(t, b.do(http.MethodGet, loc, nil))
	if !strings.Contains(body, "location scope still names this venue") || !strings.Contains(body, "It is in a manager&#39;s scope") {
		t.Errorf("the page does not say a manager's scope holds the venue:\n%s", body)
	}
	if strings.Contains(body, "no longer empty") {
		t.Error("the page tells the race's story for a scope refusal")
	}
}
