package handler

import (
	"net/http"
	"strings"
)

// THE APP'S VIEW COOKIE (M16-54; ADR 0051 §2.6, the coordinator's note of 2026-11-28 after
// the card's review). The native app opens the sign-up wizard and the legal pages in its
// in-app browser with ?client=app, and the pages then draw without a road to the site, the
// panel or a price (pages/appmode.go). The wizard carries that flag in its signed state, but
// its synchronizer cookie is set once, on the first step, with a thirty-minute Max-Age: a
// person who leaves the app's browser open longer comes back to a wizard with no cookie,
// whose "start again" page drew the whole site and whose Retry started a browser's wizard
// inside the app -- an App Store Guideline 3.1.1 road (the review measured it).
//
// So the first page the app opens also sets this: a SESSION cookie (no Max-Age, no Expires --
// it goes when the app's browser goes), Path=/ so every page the app opens sees it (the
// wizard, the legal documents, M16-55's /account-deletion), whose value is "1" and nothing
// else.
//
// 🔴 IT IS READ BY RENDER CODE AND BY NOTHING ELSE: Signup.appMode and Marketing.legal, both
// of which only choose how a page is drawn. No check reads it -- not the Origin rule, the
// synchronizer token, the signed state, a budget or the bot defence ([H54-c] holds the call
// sites to those two). A visitor who sets it by hand gets the app's chrome and nothing more.
// A request without it and without the flag is answered exactly as before M16-54 ([H54-b]).
const (
	appViewCookieName = "tappa_app_view"
	// appViewCookiePath is "/": the cookie must reach /signup, /legal/* and /account-deletion.
	appViewCookiePath = "/"
	// appViewCookieValue is the whole value: the cookie says one thing.
	appViewCookieValue = "1"
)

// appViewCookie writes the cookie. The field's polarity is the repo's (internal/session's
// M5-01 rule): the zero value is Secure.
type appViewCookie struct {
	insecure bool
}

// newAppViewCookie decides Secure from TAPPA_BASE_URL: insecure only for an explicitly
// plain-http base URL, which internal/config refuses on a prod or sandbox deployment -- so a
// hardened deployment always writes Secure, and so does an empty base (a test's).
func newAppViewCookie(baseURL string) appViewCookie {
	return appViewCookie{insecure: strings.HasPrefix(strings.ToLower(baseURL), "http://")}
}

func (c appViewCookie) secure() bool { return !c.insecure }

// set writes the session cookie (MaxAge 0: no Max-Age attribute, so it dies with the browser).
func (c appViewCookie) set(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     appViewCookieName,
		Value:    appViewCookieValue,
		Path:     appViewCookiePath,
		MaxAge:   0,
		HttpOnly: true,
		Secure:   c.secure(),
		SameSite: http.SameSiteLaxMode,
	})
}

// appViewed reports whether the request carries the app's view cookie. Render code only.
func appViewed(r *http.Request) bool {
	ck, err := r.Cookie(appViewCookieName)
	return err == nil && ck.Value == appViewCookieValue
}
