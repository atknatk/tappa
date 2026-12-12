package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/atknatk/tappa/internal/httpx"
	"github.com/atknatk/tappa/internal/invite"
	"github.com/atknatk/tappa/internal/liveqr"
)

// THE APP ASSOCIATION FILES (M16-08, ADR 0045). A phone with the native app installed opens a
// plaque's URL in the app instead of the browser only if the plaque's host vouches for the app:
// iOS reads /.well-known/apple-app-site-association (Universal Links), Android reads
// /.well-known/assetlinks.json (App Links). These two routes publish them. Nothing else changes
// for a plaque: without the app, or without these files, the URL opens the browser exactly as
// before -- the plaque is never re-encoded (ADR 0045).
//
// WHAT IS LINKED IS appLinkPaths AND NOTHING ELSE: the plaque tap path, TapPath; the live QR's,
// liveqr.LiveQRTapPath (/q -- M16-20, M16-08's Phase D item: a phone with the app installed that
// scans a venue screen opens the app); and the invitation link's page, ActivationPath (/activate --
// user decision 2026-12-11, after App Review twice never got the review notes' invitation link into
// the app). With the app installed an invitation link opens the app's activation wizard; without
// it, the browser wizard exactly as before. That reverses Q40's second half (2026-11-14), which had
// kept /activate in the browser so that browser activation did not change because an app happened
// to be installed; Q40 (a) -- one "who" credential per person, app and browser activation revoking
// each other -- is unchanged.
//
// EACH ENTRY IS ONE EXACT PATH, no wildcard: a component's "/" pattern without "*" matches that path
// alone, so nothing under /activate/ is linked -- the waiting screen's poll, the completion screen,
// the logo and the manager-approval pages with their collect and status routes stay the browser
// wizard's.
//
// /activate IS LINKED ONLY WITH ITS CODE: its component carries "?": {"code": "?*"} -- the query item
// invite.ActivationCodeParam with a value of at least one character -- because the browser wizard's
// own pages live on the same path: the bare /activate it lands on, ?cookiecheck= (cookieCheckURL),
// ?step=1..3 (the wizard's steps and Back links, and the manager-approval page's Back link and
// redirects), ?from=tap and ?from=signedout (landWithoutLink's screens). Without the "?" key every
// one of those URLs would be the app's as well, and wherever a platform hands a linked URL to the
// app a browser wizard's own page could leave the browser it belongs to. A missing or empty code
// matches nothing ("?*" is one or more characters). /t and /q carry no "?" key, so any query
// matches: the plaque's SUN data, the live QR's token.
//
// The syntax is the two platforms' own and the same on both: Apple, applinks.Details.Components (a
// "?" dictionary whose keys are query item names and values patterns; "?*" matches "at least one
// character"); Android, Dynamic App Links' dynamic_app_link_components ("?": a dictionary of query
// keys to patterns, "a match must be found for every dictionary entry"; "?*" matches one or more
// characters).
//
// ⚠️ ANDROID'S LIST IS ALSO THE MANIFEST (M16-08's card note 4): the Dynamic App Links extension
// below can narrow the manifest's intent filter, never widen it, and Android 14 and earlier read the
// manifest alone. mobile/android's filters name /t, /q since the app handles a live QR (M16-22), and
// /activate since the app routes an invitation link into its wizard (the same build) -- the M16-08
// order rule ("a platform's list grows only once its app handles the path") applied to the manifest
// side: each filter came with the app's handling of its path, not before it.
//
// EACH FILE IS SERVED ONLY WHILE ITS PLATFORM IS CONFIGURED (internal/config: Config.AppAppleTeamID,
// Config.AppAndroidSignerSHA256, each optional on its own). Unconfigured, the route is not mounted and
// the path answers the router's plain 404 (".well-known" is one of plainNotFoundRoots), and the
// server starts as before.
//
// ONLY ON THE CANONICAL HOST, TAPPA_BASE_URL's -- the host a plaque's URL names (PlaqueTapBase).
// Any other host reaching these routes gets http.NotFound: the operator host and the API host never
// get this far (their gates in internal/httpx answer every path outside their own surface with 404),
// and the redirect hosts (www.taptime.mt, tappa.everva.com.tr) answer a 301 before any route runs.
// A redirect is no association -- Apple: "You must host the file using https:// with a valid
// certificate and with no redirects"; Android: "must be accessible without any redirects" -- so
// Universal Links and App Links work for taptime.mt alone, which is the only host a plaque carries.
//
// The answer is the same bytes for every request: built once, at construction, from configuration.
// It reads no cookie, sets none, resolves no identity, touches no database and logs nothing.
type AppLinks struct {
	host  string
	apple []byte // nil when no Team ID is configured
	links []byte // nil when no Android certificate is configured
}

// The two well-known paths. Their spelling is the platforms' (no extension on Apple's file).
const (
	AppleAppSiteAssociationPath = "/.well-known/apple-app-site-association"
	AssetLinksPath              = "/.well-known/assetlinks.json"
)

// AppBundleID is the native app's identity in both stores: the iOS bundle ID and the Android
// package name (Q35, user decision 2026-11-14; publisher Everva Bilisim). It is a decision, not
// configuration -- a store identity cannot be changed after the first upload -- so it is a constant.
const AppBundleID = "mt.taptime.app"

// appLinkPaths are the URL paths the app may open (the package doc). Both files are built from
// this one list, so the two platforms cannot link different paths or different query requirements.
var appLinkPaths = []appLinkPath{
	{path: TapPath},
	{path: liveqr.LiveQRTapPath},
	{path: ActivationPath, needQuery: invite.ActivationCodeParam},
}

// appLinkPath is one linked path and, when the path is the app's only with one query item, that
// item's name. needQuery "" writes no "?" key (any query matches).
type appLinkPath struct {
	path      string
	needQuery string
}

// presentValue is the pattern for "this query item is there and not empty": "?" is any single
// character and "*" zero or more, so "?*" is one or more (both platforms define it so).
const presentValue = "?*"

// query is the component's "?" dictionary: nil -- the key omitted -- when no item is required.
func (l appLinkPath) query() map[string]string {
	if l.needQuery == "" {
		return nil
	}
	return map[string]string{l.needQuery: presentValue}
}

// appLinksCacheControl lets a cache keep the file for five minutes. It is short because the body
// changes with a deploy (a new certificate, a path M16-20 adds) and a stale association is
// invisible: a phone that read an old file just opens the browser. Apple fetches through its own
// CDN and devices re-check about once a week whatever this says, so a longer value buys nothing.
const appLinksCacheControl = "public, max-age=300"

// NewAppLinks builds the two answers. baseURL is TAPPA_BASE_URL (internal/config has validated its
// shape); teamID and certs are internal/config's validated values, empty when unset.
func NewAppLinks(baseURL, teamID string, certs []string) (*AppLinks, error) {
	u, err := url.Parse(baseURL)
	if err != nil || u.Hostname() == "" {
		return nil, errors.New("handler: app links: the base URL has no host")
	}
	a := &AppLinks{host: u.Hostname()}
	if teamID != "" {
		if a.apple, err = appleAppSiteAssociation(teamID); err != nil {
			return nil, err
		}
	}
	if len(certs) > 0 {
		if a.links, err = assetLinks(certs); err != nil {
			return nil, err
		}
	}
	return a, nil
}

// Mount registers each configured file for GET and HEAD (BrandTheme.Mount's reason for HEAD: the
// answer has no identity, budget or query behind it, so admitting HEAD has no blast radius).
//
// A nil *AppLinks mounts nothing. httpx.NewRouter skips a nil Mounter, but a nil *AppLinks handed to
// it is a non-nil interface (cmd/tappa's appRouter takes the concrete type), so the nil check is here.
func (a *AppLinks) Mount(r chi.Router) {
	if a == nil {
		return
	}
	if a.apple != nil {
		h := a.serve(a.apple)
		r.Get(AppleAppSiteAssociationPath, h)
		r.Head(AppleAppSiteAssociationPath, h)
	}
	if a.links != nil {
		h := a.serve(a.links)
		r.Get(AssetLinksPath, h)
		r.Head(AssetLinksPath, h)
	}
}

// serve answers body on the canonical host and http.NotFound -- the router's own 404 -- on any
// other. Status 200 directly, never a redirect.
func (a *AppLinks) serve(body []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !httpx.OnHost(r, a.host) {
			http.NotFound(w, r)
			return
		}
		h := w.Header()
		h.Set("Content-Type", "application/json")
		h.Set("Cache-Control", appLinksCacheControl)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Length", strconv.Itoa(len(body)))
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodHead {
			return
		}
		// A failed write is the client gone; there is nobody left to answer.
		_, _ = w.Write(body)
	}
}

// The apple-app-site-association shape (Apple, "Supporting associated domains": applinks.details,
// each with appIDs and components; a component's "/" key is a path pattern and its "?" key a
// dictionary of query item names to value patterns; a component with no "?" key matches any query
// -- the plaque URL's query is the SUN data).
type appleAssociation struct {
	AppLinks appleAppLinks `json:"applinks"`
}

type appleAppLinks struct {
	Details []appleDetail `json:"details"`
}

type appleDetail struct {
	AppIDs     []string         `json:"appIDs"`
	Components []appleComponent `json:"components"`
}

type appleComponent struct {
	Path  string            `json:"/"`
	Query map[string]string `json:"?,omitempty"`
}

func appleAppSiteAssociation(teamID string) ([]byte, error) {
	var components []appleComponent
	for _, l := range appLinkPaths {
		components = append(components, appleComponent{Path: l.path, Query: l.query()})
	}
	body, err := json.Marshal(appleAssociation{AppLinks: appleAppLinks{Details: []appleDetail{{
		AppIDs:     []string{teamID + "." + AppBundleID},
		Components: components,
	}}}})
	if err != nil {
		return nil, fmt.Errorf("handler: app links: apple-app-site-association: %w", err)
	}
	return body, nil
}

// The Digital Asset Links statement list (Android, "Configure the assetlinks.json file").
//
// relation_extensions carries the same path list as Dynamic App Links: Android 15+ (with Google
// services) merges it with the app manifest's intent filters and opens the app only for a matching
// path ("If no matches are found in the list of declared components, the URL won't open the app").
// Android 14 and earlier ignore the extension, so the manifest's own intent filter (M16-11) must
// name the same paths; the extension can narrow the manifest's scope, never widen it. The
// /activate component's "?" requirement is such a narrowing, and so it reaches Android 15+ alone:
// the manifest's /activate filter names the path and no query.
type assetStatement struct {
	Relation           []string                   `json:"relation"`
	Target             assetTarget                `json:"target"`
	RelationExtensions map[string]assetExtensions `json:"relation_extensions"`
}

type assetTarget struct {
	Namespace   string   `json:"namespace"`
	PackageName string   `json:"package_name"`
	CertSHA256  []string `json:"sha256_cert_fingerprints"`
}

type assetExtensions struct {
	Components []assetComponent `json:"dynamic_app_link_components"`
}

type assetComponent struct {
	Path  string            `json:"/"`
	Query map[string]string `json:"?,omitempty"`
}

const handleAllURLs = "delegate_permission/common.handle_all_urls"

func assetLinks(certs []string) ([]byte, error) {
	var components []assetComponent
	for _, l := range appLinkPaths {
		components = append(components, assetComponent{Path: l.path, Query: l.query()})
	}
	body, err := json.Marshal([]assetStatement{{
		Relation: []string{handleAllURLs},
		Target: assetTarget{
			Namespace:   "android_app",
			PackageName: AppBundleID,
			CertSHA256:  append([]string(nil), certs...),
		},
		RelationExtensions: map[string]assetExtensions{handleAllURLs: {Components: components}},
	}})
	if err != nil {
		return nil, fmt.Errorf("handler: app links: assetlinks.json: %w", err)
	}
	return body, nil
}
