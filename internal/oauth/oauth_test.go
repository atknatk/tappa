package oauth

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/db"
)

// testKey is a fixed, fake TAPPA_OAUTH_HMAC_KEY for the pure tests.
var testKey = bytes.Repeat([]byte("o"), 32)

func mustHasher(t *testing.T) *Hasher {
	t.Helper()
	h, err := NewHasher(testKey)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// TestOAuthValue_MintShapeAndKind: every kind mints tt_<kind>_<env>_ + 43 canonical base64url
// characters, is recognised as its own kind and as no other, and a value of the other build's
// environment word, a truncated or non-canonical body, or an unknown kind is refused -- no database.
func TestOAuthValue_MintShapeAndKind(t *testing.T) {
	other := map[string]string{"live": "test", "test": "live"}[Env]
	for _, k := range kinds {
		v, err := Mint(k)
		if err != nil {
			t.Fatal(err)
		}
		raw := v.reveal()
		if !strings.HasPrefix(raw, "tt_"+string(k)+"_"+Env+"_") || len(raw) != len(Prefix(k))+43 {
			t.Fatalf("%s minted a value of the wrong shape (length %d)", k, len(raw))
		}
		got, ok := v.KindOf()
		if !ok || got != k {
			t.Fatalf("%s is read back as %q, %v", k, got, ok)
		}
		for _, j := range kinds {
			if j != k && v.Is(j) {
				t.Fatalf("a %s value has the shape of a %s", k, j)
			}
		}
		body := raw[len(Prefix(k)):]
		for _, bad := range []string{
			"tt_" + string(k) + "_" + other + "_" + body, // the other build's word
			raw[:len(raw)-1],                    // short
			raw + "A",                           // long
			Prefix(k) + strings.Repeat("*", 43), // not base64url
			Prefix(k) + body[:42] + "B",         // a non-canonical last character (when it differs)
		} {
			if bad == raw {
				continue
			}
			if ParseValue(bad).Is(k) {
				t.Errorf("%s accepted a refused shape", k)
			}
		}
	}
	if _, err := Mint(Kind("zz")); err == nil {
		t.Fatal("an unknown kind minted")
	}
}

// TestOAuthValue_PrintsNothingOfItself: a Value and a Digest print a placeholder through fmt, slog
// and encoding/json -- the value never reaches a log line or a JSON body by accident (ADR 0047 §7.2).
func TestOAuthValue_PrintsNothingOfItself(t *testing.T) {
	v, err := Mint(KindRefresh)
	if err != nil {
		t.Fatal(err)
	}
	d, err := mustHasher(t).Hash(KindRefresh, v)
	if err != nil {
		t.Fatal(err)
	}
	secret, hash := v.reveal(), d.reveal()
	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, nil))
	log.Info("x", "v", v, "d", d, "s", struct{ V Value }{v})
	j, _ := json.Marshal(map[string]any{"v": v, "d": d})
	out := fmt.Sprintf("%v %+v %#v %s %q %x", v, v, v, d, d, struct{ D Digest }{d}) + buf.String() + string(j)
	for _, leak := range []string{secret, hash, secret[len(Prefix(KindRefresh)):]} {
		if strings.Contains(out, leak) {
			t.Fatal("a rendering path printed the value or its hash")
		}
	}
	if !strings.Contains(out, redacted) || !strings.Contains(out, redactedDigest) {
		t.Fatal("the placeholders are missing")
	}
}

// TestOAuthHasher_LabelsSeparateTheKinds: one string hashes differently per kind (the domain labels),
// the hash is the 64-hex shape every column CHECKs, and a short key is refused.
func TestOAuthHasher_LabelsSeparateTheKinds(t *testing.T) {
	h := mustHasher(t)
	v := ParseValue("tt_at_live_" + strings.Repeat("A", 43))
	seen := map[string]Kind{}
	for _, k := range kinds {
		d, err := h.Hash(k, v)
		if err != nil {
			t.Fatal(err)
		}
		if len(d.reveal()) != 64 || strings.Trim(d.reveal(), "0123456789abcdef") != "" {
			t.Fatalf("%s's hash is not 64 lower-case hex", k)
		}
		if prev, dup := seen[d.reveal()]; dup {
			t.Fatalf("%s and %s hash alike", prev, k)
		}
		seen[d.reveal()] = k
	}
	if _, err := NewHasher(make([]byte, 16)); err == nil {
		t.Fatal("a 16-byte key was accepted")
	}
}

// TestOAuthValue_SecretHint is oauth_clients.secret_hint's shape: the prefix and four characters.
func TestOAuthValue_SecretHint(t *testing.T) {
	v, _ := Mint(KindSecret)
	if h := v.SecretHint(); h != v.reveal()[:len(Prefix(KindSecret))+4] {
		t.Fatalf("the hint is %d characters", len(h))
	}
	a, _ := Mint(KindAccess)
	if a.SecretHint() != "" {
		t.Fatal("an access token has a secret hint")
	}
}

// pkcePair is a verifier and its S256 challenge.
func pkcePair(verifier string) (string, string) {
	sum := sha256.Sum256([]byte(verifier))
	return verifier, base64.RawURLEncoding.EncodeToString(sum[:])
}

// TestOAuthPKCE_S256 is RFC 7636's S256 with the RFC's own Appendix B vector, a mismatch, and the
// verifier's shape rule (43..128 of the unreserved set).
func TestOAuthPKCE_S256(t *testing.T) {
	// RFC 7636 Appendix B.
	if !VerifyS256("dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk", "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM") {
		t.Fatal("RFC 7636 Appendix B's vector does not verify")
	}
	v, c := pkcePair(strings.Repeat("a", 43))
	tests := []struct {
		name                string
		verifier, challenge string
		want                bool
	}{
		{"match", v, c, true},
		{"another verifier", strings.Repeat("b", 43), c, false},
		{"a verifier of 42", strings.Repeat("a", 42), c, false},
		{"a verifier of 129", strings.Repeat("a", 129), c, false},
		{"a verifier with a space", strings.Repeat("a", 42) + " ", c, false},
		{"the challenge as the verifier (plain)", c, c, false},
		{"a malformed challenge", v, c[:42], false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := VerifyS256(tc.verifier, tc.challenge); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

// TestOAuthScope_IsAClosedSet: a set (order and repeats do not matter), canonical, never empty,
// webhooks:manage and every word outside the five refused, no implied inclusion.
func TestOAuthScope_IsAClosedSet(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want []string
		err  error
	}{
		{"one", "timesheets:read", []string{"timesheets:read"}, nil},
		{"order and repeats", "employees:write timesheets:read employees:write", []string{"employees:write", "timesheets:read"}, nil},
		{"extra spaces", "  punches:read  ", []string{"punches:read"}, nil},
		{"empty", "", nil, ErrEmptyScope},
		{"only spaces", "   ", nil, ErrEmptyScope},
		{"webhooks:manage", "webhooks:manage", nil, ErrUnknownScope},
		{"unknown beside known", "timesheets:read admin", nil, ErrUnknownScope},
		{"a tab is not a separator", "timesheets:read\temployees:read", nil, ErrUnknownScope},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseScope(tc.raw)
			if err != tc.err || strings.Join(got, " ") != strings.Join(tc.want, " ") {
				t.Fatalf("got %v, %v; want %v, %v", got, err, tc.want, tc.err)
			}
		})
	}
	if SubsetOf([]string{"employees:read"}, []string{"employees:write"}) {
		t.Fatal("employees:write implies employees:read")
	}
	for _, s := range KnownScopes {
		if ScopeLabel(s) == "" {
			t.Errorf("%s has no consent sentence", s)
		}
	}
}

// pendingWords is the pending list as pinned (canonical order). It held 00167's three words, shifts:read and 00175's
// leave:read from 2026-12-25 until the USER approved their five sentences (2026-12-26, O1): it is empty since.
var pendingWords = []string{}

// approvedO1 is the five words whose consent sentences the USER approved on 2026-12-26 (O1), each with the sentence as
// approved -- leave:read's replaced the placeholder that never rendered.
var approvedO1 = map[string]string{
	"employment:read":     "See your employees' branch, contract hours, employment details and pay type",
	"employment:write":    "Change your employees' branch, contract hours, employment details and pay type",
	"leave:read":          "See when your employees are on approved leave, and whether it is rest, unpaid or paid. The reason is never shown.",
	"manual-records:read": "Read the time records your managers entered by hand",
	"shifts:read":         "See your employees' planned shifts",
}

// TestOAuthScope_PendingUserApprovalIsAGate (karar (koordinatör yetkisiyle, 2026-12-25)): the "USER onayı bekleyen
// kapsamlar" list is exactly pendingWords; every word of it is in the closed set (the list gates a known word, never
// admits an unknown one); Authorize refuses a request naming any one of them -- alone or beside an open scope -- as
// invalid_scope at the registered URI, from a client whose allowed set holds it (the SQL lists accept it); Recheck
// refuses a pending request carrying any one. CONTROL: an open scope from the same client is VerdictOK and rechecks.
// O1 (USER 2026-12-26): each of the five approved words carries its approved sentence, is not pending, and is VerdictOK
// and rechecks, alone and beside an open scope.
func TestOAuthScope_PendingUserApprovalIsAGate(t *testing.T) {
	if !slices.Equal(pendingUserApproval, pendingWords) {
		t.Fatalf("the pending list is %v; it was exactly %v when pinned (2026-12-25). A word leaves it only in the "+
			"change that records the USER's approval of its consent sentence", pendingUserApproval, pendingWords)
	}
	for _, w := range pendingUserApproval {
		if !slices.Contains(KnownScopes, w) || !Known(w) || !PendingUserApproval(w) {
			t.Errorf("%s is pending but not a word of the closed set (KnownScopes)", w)
		}
	}
	for _, w := range KnownScopes {
		if PendingUserApproval(w) != slices.Contains(pendingUserApproval, w) {
			t.Errorf("PendingUserApproval(%s) disagrees with the list", w)
		}
	}
	if PendingUserApproval("webhooks:manage") || PendingUserApproval("") {
		t.Error("a word outside the closed set reads as pending")
	}
	approved := slices.Sorted(maps.Keys(approvedO1))
	for _, w := range approved {
		if got := ScopeLabel(w); got != approvedO1[w] {
			t.Errorf("%s's consent sentence is %q, want the approved %q", w, got, approvedO1[w])
		}
		if PendingUserApproval(w) {
			t.Errorf("%s is approved (O1) but still pending", w)
		}
	}

	c, base := authorizeFixture()
	c.AllowedScopes = Canonical(append(append(c.AllowedScopes, pendingWords...), approved...))
	lookup := func(context.Context, uuid.UUID) (Client, error) { return c, nil }
	// The checks are driven through their seam (authorize, recheck; pendingIn), the real list for the real words --
	// TestOAuthScope_TheGateReadsTheRealList pins that the exported entries pass exactly it -- and, ANTI-VACUITY, a fixed
	// list holding employees:read, so the refusal loops never run zero cases while the real list is empty (O1).
	refusals := pendingRefusals()
	type authorizeCase struct {
		name, scope string
		list        []string
		want        Verdict
		errWord     string
	}
	cases := []authorizeCase{{"CONTROL: an open scope", "timesheets:read", pendingUserApproval, VerdictOK, ""}}
	for _, g := range refusals {
		cases = append(cases,
			authorizeCase{g.name + " alone", g.word, g.list, VerdictRedirectError, ErrorInvalidScope},
			authorizeCase{g.name + " beside an open one", "timesheets:read " + g.word, g.list, VerdictRedirectError, ErrorInvalidScope})
	}
	for _, w := range approved {
		cases = append(cases,
			authorizeCase{w + " alone, approved", w, pendingUserApproval, VerdictOK, ""},
			authorizeCase{w + " beside an open one, approved", "timesheets:read " + w, pendingUserApproval, VerdictOK, ""})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			q := url.Values{}
			for k, v := range base {
				q[k] = append([]string(nil), v...)
			}
			q.Set("scope", tc.scope)
			a, err := authorize(context.Background(), q.Encode(), lookup, tc.list)
			if err != nil {
				t.Fatal(err)
			}
			if a.Verdict != tc.want || a.Error != tc.errWord || (a.Verdict == VerdictRedirectError && a.RedirectURI != c.RedirectURIs[0]) {
				t.Fatalf("verdict %v error %q to %q; want %v %q", a.Verdict, a.Error, a.RedirectURI, tc.want, tc.errWord)
			}
		})
	}
	open := Request{ClientID: c.ID, RedirectURI: c.RedirectURIs[0], Scopes: []string{ScopeTimesheetsRead}}
	if _, ok := Recheck(c, open); !ok {
		t.Fatal("CONTROL: an open scope does not recheck")
	}
	for _, g := range refusals {
		pending := open
		pending.Scopes = Canonical([]string{g.word, ScopeTimesheetsRead})
		if _, ok := recheck(c, pending, g.list); ok {
			t.Fatalf("a pending request carrying %s rechecks", g.name)
		}
	}
	for _, w := range approved {
		r := open
		r.Scopes = Canonical([]string{w, ScopeTimesheetsRead})
		if _, ok := Recheck(c, r); !ok {
			t.Errorf("a request carrying the approved %s does not recheck", w)
		}
	}
}

// pendingRefusal is one word the refusal loops refuse, with the list that holds it.
type pendingRefusal struct {
	name, word string
	list       []string
}

// pendingRefusals is every word of the real list (with the real list) and, always, the fixed case: employees:read in a list
// of its own -- so the loops that refuse a pending word run at least one case however empty the real list is.
func pendingRefusals() []pendingRefusal {
	out := []pendingRefusal{{"a fixed list's employees:read", ScopeEmployeesRead, []string{ScopeEmployeesRead}}}
	for _, w := range pendingWords {
		out = append(out, pendingRefusal{w, w, pendingUserApproval})
	}
	return out
}

// approvedSentences names the known words whose consent sentence the USER approved: the five on main when the guard was
// written (2026-12-25), the five of O1 (USER 2026-12-26), weeks:write (M17-47 U12: USER 2026-12-26: yes -- it was
// never pending) and shifts:write (M17-44b S2: USER-approved 2026-12-26 (text page) -- it was never pending either). 🔴 A word moves in
// here only in the change that records the USER's approval of its sentence, written by the coordinator -- the same change
// that takes it off pendingUserApproval.
var approvedSentences = []string{"employees:read", "employees:write", "employment:read", "employment:write", "leave:read",
	"locations:write", "manual-records:read", "punches:read", "shifts:read", "timesheets:read", "weeks:write", "shifts:write"}

// unapprovedOutsideTheList is every known word whose sentence is not approved and that pending does not hold. It takes the
// list as an argument so the CONTROL below never writes the package's pendingUserApproval (a parallel reader cannot race).
func unapprovedOutsideTheList(pending []string) []string {
	return unapprovedOutside(approvedSentences, pending)
}

// unapprovedOutside is unapprovedOutsideTheList over an approved list of the caller's (the CONTROL's fixed case).
func unapprovedOutside(approved, pending []string) []string {
	var out []string
	for _, w := range KnownScopes {
		if !slices.Contains(approved, w) && !slices.Contains(pending, w) {
			out = append(out, w)
		}
	}
	return out
}

// TestOAuthScope_EveryUnapprovedSentenceIsPending (karar (koordinatör yetkisiyle, 2026-12-25)): every known word is
// either approved (approvedSentences) or pending (pendingUserApproval), never neither and never both, so a new word fails
// here until it is listed as pending or its sentence is approved; every approved word is known. CONTROL: the guard run
// over a copy of the list with any one word dropped names exactly that word (the package's list is only read).
func TestOAuthScope_EveryUnapprovedSentenceIsPending(t *testing.T) {
	for _, w := range approvedSentences {
		if !Known(w) {
			t.Errorf("%s is approved but not a word of the closed set", w)
		}
		if PendingUserApproval(w) {
			t.Errorf("%s is both approved and pending", w)
		}
	}
	for _, w := range KnownScopes {
		if PendingUserApproval(w) != slices.Contains(pendingUserApproval, w) {
			t.Errorf("PendingUserApproval(%s) disagrees with the list the guard reads", w)
		}
	}
	if missing := unapprovedOutsideTheList(pendingUserApproval); len(missing) != 0 {
		t.Fatalf("%v: a consent sentence neither approved nor pending -- add the word to pendingUserApproval until the "+
			"USER approves its sentence", missing)
	}
	for _, w := range pendingUserApproval {
		dropped := slices.DeleteFunc(slices.Clone(pendingUserApproval), func(x string) bool { return x == w })
		if got := unapprovedOutsideTheList(dropped); !slices.Equal(got, []string{w}) {
			t.Errorf("CONTROL: with %s dropped from the list the guard names %v; want [%s]", w, got, w)
		}
	}
	// ANTI-VACUITY (the loop above runs none while the list is empty, O1): an approved word taken out of the approved
	// list, and pending nowhere, is named.
	unlisted := slices.DeleteFunc(slices.Clone(approvedSentences), func(x string) bool { return x == ScopeLeaveRead })
	if got := unapprovedOutside(unlisted, pendingUserApproval); !slices.Equal(got, []string{ScopeLeaveRead}) {
		t.Errorf("CONTROL: with leave:read neither approved nor pending the guard names %v; want [leave:read]", got)
	}
}

// errApproveReached is approveStore's answer: the approval reached its transaction.
var errApproveReached = errors.New("approve reached the store")

// approveStore is a Store that counts the transactions asked of it and opens none.
type approveStore struct{ calls int }

func (s *approveStore) WithTenant(context.Context, uuid.UUID, db.TxFunc) error {
	s.calls++
	return errApproveReached
}
func (*approveStore) GetOAuthClient(context.Context, uuid.UUID, *string) (db.ResolvedOAuthClient, error) {
	return db.ResolvedOAuthClient{}, errApproveReached
}
func (*approveStore) GetOAuthCodeByHash(context.Context, string) (db.ResolvedOAuthCode, error) {
	return db.ResolvedOAuthCode{}, errApproveReached
}
func (*approveStore) GetOAuthTokenByHash(context.Context, string) (db.ResolvedOAuthToken, error) {
	return db.ResolvedOAuthToken{}, errApproveReached
}

type approveTrail struct{}

func (approveTrail) RecordTx(context.Context, pgx.Tx, audit.Event) (uuid.UUID, error) {
	return uuid.Nil, nil
}

// TestOAuthApprove_RefusesAPendingScopeBeforeAnyWrite (karar (koordinatör yetkisiyle, 2026-12-25)): Approve's belt --
// an approval naming any word of pendingWords (pending the USER's approval of its consent sentence), alone or beside an
// open scope, is ErrPendingScope and asks the store for no transaction, so no code is written. CONTROL: the same approval
// of an open scope reaches the store, and so does each of O1's five approved words (USER 2026-12-26).
func TestOAuthApprove_RefusesAPendingScopeBeforeAnyWrite(t *testing.T) {
	st := &approveStore{}
	srv, err := NewServer(testKey, st, approveTrail{}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	_, ch := pkcePair(strings.Repeat("v", 43))
	req := Request{ClientID: uuid.New(), RedirectURI: "https://a.example/cb", ResponseType: ResponseTypeCode, Method: MethodS256,
		Challenge: ch, State: "s"}
	// Through the seam (approve; pendingIn), with the real list for the real words and the fixed case always
	// (pendingRefusals: ANTI-VACUITY while the real list is empty).
	for _, g := range pendingRefusals() {
		for _, scopes := range [][]string{{g.word}, Canonical([]string{g.word, ScopeTimesheetsRead})} {
			req.Scopes = scopes
			if _, err := srv.approve(context.Background(), uuid.New(), uuid.New(), req, g.list); !errors.Is(err, ErrPendingScope) || st.calls != 0 {
				t.Fatalf("%v (%s): %v after %d transaction(s); want ErrPendingScope and none", scopes, g.name, err, st.calls)
			}
		}
	}
	req.Scopes = []string{ScopeTimesheetsRead}
	if _, err := srv.Approve(context.Background(), uuid.New(), uuid.New(), req); errors.Is(err, ErrPendingScope) ||
		!errors.Is(err, errApproveReached) || st.calls != 1 {
		t.Fatalf("CONTROL: an open scope's approval: %v after %d transaction(s); want the store reached once", err, st.calls)
	}
	for _, w := range slices.Sorted(maps.Keys(approvedO1)) {
		before := st.calls
		req.Scopes = []string{w}
		if _, err := srv.Approve(context.Background(), uuid.New(), uuid.New(), req); errors.Is(err, ErrPendingScope) ||
			!errors.Is(err, errApproveReached) || st.calls != before+1 {
			t.Errorf("the approved %s's approval: %v after %d transaction(s); want the store reached", w, err, st.calls-before)
		}
	}
}

// TestOAuthState_V7 is the state rule: up to 1024 VSCHAR bytes.
func TestOAuthState_V7(t *testing.T) {
	tests := []struct {
		name  string
		state string
		want  bool
	}{
		{"absent", "", true},
		{"1024", strings.Repeat("x", 1024), true},
		{"1025", strings.Repeat("x", 1025), false},
		{"space and tilde", " ~", true},
		{"a control byte", "a\x1fb", false},
		{"DEL", "a\x7f", false},
		{"non-ASCII", "ç", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if ValidState(tc.state) != tc.want {
				t.Fatalf("want %v", tc.want)
			}
		})
	}
}

// TestOAuthClientID_OneSpelling: app_ + a canonical lower-case uuid and nothing else.
func TestOAuthClientID_OneSpelling(t *testing.T) {
	id := uuid.New()
	if got, ok := ParseClientID(ClientIDOf(id)); !ok || got != id {
		t.Fatal("the canonical client_id does not parse")
	}
	for _, bad := range []string{
		id.String(), "app_" + strings.ToUpper(id.String()), "APP_" + id.String(), "app_" + id.String() + " ",
		"app_{" + id.String() + "}", "app_" + strings.ReplaceAll(id.String(), "-", ""), "",
	} {
		if _, ok := ParseClientID(bad); ok {
			t.Errorf("%q parsed", bad)
		}
	}
}

// TestOAuthBasic_ParsesOneShape: Basic base64(client_id:secret), the scheme in any case, the values
// form-decoded; anything else is not a credential.
func TestOAuthBasic_ParsesOneShape(t *testing.T) {
	id := uuid.New()
	secret, _ := Mint(KindSecret)
	enc := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	good := ClientIDOf(id) + ":" + secret.reveal()
	tests := []struct {
		name   string
		header string
		ok     bool
	}{
		{"canonical", "Basic " + enc(good), true},
		{"lower-case scheme", "basic " + enc(good), true},
		{"form-encoded values", "Basic " + enc(url.QueryEscape(ClientIDOf(id))+":"+url.QueryEscape(secret.reveal())), true},
		{"bearer", "Bearer " + enc(good), false},
		{"no colon", "Basic " + enc(ClientIDOf(id)), false},
		{"empty secret", "Basic " + enc(ClientIDOf(id)+":"), false},
		{"not base64", "Basic !!!", false},
		{"a bare uuid as the id", "Basic " + enc(id.String()+":"+secret.reveal()), false},
		{"empty", "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, v, ok := ParseBasic(tc.header)
			if ok != tc.ok {
				t.Fatalf("ok %v, want %v", ok, tc.ok)
			}
			if ok && (got != id || v.reveal() != secret.reveal()) {
				t.Fatal("the parsed credential is not the one sent")
			}
		})
	}
}

// TestOAuthRedirect_RegistrationRule is the Go half of §10.2's rule, never looser than the SQL half
// (registryPattern), and the loopback form refused in the production build (the sandbox build's twin
// is redirect_sandbox_test.go).
func TestOAuthRedirect_RegistrationRule(t *testing.T) {
	tests := []struct {
		name string
		uri  string
		want error
	}{
		{"the Malta Calculator callback", "https://maltacalculator.com/api/integrations/taptime/callback", nil},
		{"port 443", "https://maltacalculator.com:443/cb", nil},
		{"root path", "https://a.example/", nil},
		{"http", "http://example.com/cb", ErrRedirectShape},
		{"an IP literal", "https://203.0.113.7/cb", ErrRedirectShape},
		{"an IPv6 literal", "https://[2001:db8::1]/cb", ErrRedirectShape},
		{"port 8443", "https://example.com:8443/cb", ErrRedirectShape},
		{"a query", "https://example.com/cb?x=1", ErrRedirectShape},
		{"an empty query", "https://example.com/cb?", ErrRedirectShape},
		{"a fragment", "https://example.com/cb#f", ErrRedirectShape},
		{"userinfo", "https://user@example.com/cb", ErrRedirectShape},
		{"upper-case host", "https://Example.com/cb", ErrRedirectShape},
		{"no path", "https://example.com", ErrRedirectShape},
		{"a numeric last label", "https://example.123/cb", ErrRedirectShape},
		{"a single label", "https://localhost/cb", ErrRedirectShape},
		{"too long", "https://example.com/" + strings.Repeat("a", 500), ErrRedirectTooLong},
	}
	if !LoopbackRedirects {
		tests = append(tests,
			struct {
				name string
				uri  string
				want error
			}{"loopback in production", "http://localhost:3000/api/integrations/taptime/callback", ErrRedirectLoopback},
			struct {
				name string
				uri  string
				want error
			}{"127.0.0.1 in production", "http://127.0.0.1:3000/cb", ErrRedirectLoopback})
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := RegistrationURIError(tc.uri); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
			if tc.want == nil && !registryRule.MatchString(tc.uri) {
				t.Fatal("the Go rule accepted what the SQL rule refuses")
			}
		})
	}
	ok := "https://a.example/cb"
	if RegistrationURIsError(nil) != ErrRedirectCount || RegistrationURIsError([]string{ok, ok}) != ErrRedirectDuplicate ||
		RegistrationURIsError([]string{"https://a.example/1", "https://a.example/2", "https://a.example/3", "https://a.example/4",
			"https://a.example/5", "https://a.example/6"}) != ErrRedirectCount || RegistrationURIsError([]string{ok}) != nil {
		t.Fatal("the list rule")
	}
}

// TestOAuthRedirect_ProductionV2RefusesLoopback: in the production build V2's gate refuses every URI
// that is not https:// -- even one byte-identical to a registered row (a loopback row written with
// the operator's DSN sends no code anywhere -- §10.4).
func TestOAuthRedirect_ProductionV2RefusesLoopback(t *testing.T) {
	if LoopbackRedirects {
		t.Skip("the sandbox build accepts loopback (redirect_sandbox_test.go)")
	}
	loop := "http://localhost:3000/api/integrations/taptime/callback"
	if AuthorizeURIAllowed(loop) || AuthorizeURIAllowed("http://127.0.0.1:3000/cb") {
		t.Fatal("the production V2 gate let a loopback URI through")
	}
	c := Client{ID: uuid.New(), RedirectURIs: []string{loop}, AllowedScopes: []string{ScopeTimesheetsRead}}
	_, ch := pkcePair(strings.Repeat("v", 43))
	q := url.Values{"client_id": {ClientIDOf(c.ID)}, "redirect_uri": {loop}, "response_type": {"code"},
		"code_challenge_method": {"S256"}, "code_challenge": {ch}, "scope": {ScopeTimesheetsRead}}
	a, err := Authorize(context.Background(), q.Encode(), func(context.Context, uuid.UUID) (Client, error) { return c, nil })
	if err != nil || a.Verdict != VerdictFatal {
		t.Fatalf("a registered loopback URI in production: verdict %v, %v; want fatal (no redirect)", a.Verdict, err)
	}
}

// authorizeFixture is a client and a valid request's query.
func authorizeFixture() (Client, url.Values) {
	c := Client{ID: uuid.New(), Name: "Malta Calculator", RedirectURIs: []string{"https://maltacalculator.com/api/integrations/taptime/callback"},
		AllowedScopes: []string{ScopeEmployeesRead, ScopeEmployeesWrite, ScopeTimesheetsRead}}
	_, ch := pkcePair(strings.Repeat("v", 43))
	return c, url.Values{"client_id": {ClientIDOf(c.ID)}, "redirect_uri": {c.RedirectURIs[0]}, "response_type": {"code"},
		"code_challenge_method": {"S256"}, "code_challenge": {ch}, "scope": {"timesheets:read employees:read"}, "state": {"s-1"}}
}

// TestOAuthAuthorize_V1toV7 is §4.1's table: V1-V2 failures never redirect (an unknown or disabled
// client, a redirect URI that differs by a byte -- a trailing slash, case, www., a query, a port);
// V3-V7 failures redirect with the right error and the state reflected -- except V7's, whose state
// is not reflected; a repeated client_id/redirect_uri is fatal, any other repeated parameter
// invalid_request.
func TestOAuthAuthorize_V1toV7(t *testing.T) {
	c, base := authorizeFixture()
	disabled := Client{ID: uuid.New(), RedirectURIs: c.RedirectURIs, AllowedScopes: c.AllowedScopes, Disabled: true}
	lookup := func(_ context.Context, id uuid.UUID) (Client, error) {
		switch id {
		case c.ID:
			return c, nil
		case disabled.ID:
			return disabled, nil
		}
		return Client{}, ErrNoClient
	}
	with := func(edit func(url.Values)) string {
		q := url.Values{}
		for k, v := range base {
			q[k] = append([]string(nil), v...)
		}
		edit(q)
		return q.Encode()
	}
	set := func(k, v string) func(url.Values) { return func(q url.Values) { q.Set(k, v) } }
	del := func(k string) func(url.Values) { return func(q url.Values) { q.Del(k) } }
	add := func(k, v string) func(url.Values) { return func(q url.Values) { q.Add(k, v) } }
	reg := c.RedirectURIs[0]
	tests := []struct {
		name    string
		query   string
		verdict Verdict
		errWord string
		state   string
	}{
		{"valid", with(func(url.Values) {}), VerdictOK, "", "s-1"},
		{"valid without a state", with(del("state")), VerdictOK, "", ""},
		{"V1 missing", with(del("client_id")), VerdictFatal, "", ""},
		{"V1 unknown", with(set("client_id", ClientIDOf(uuid.New()))), VerdictFatal, "", ""},
		{"V1 disabled", with(set("client_id", ClientIDOf(disabled.ID))), VerdictFatal, "", ""},
		{"V1 a bare uuid", with(set("client_id", c.ID.String())), VerdictFatal, "", ""},
		{"V1 repeated", with(add("client_id", ClientIDOf(c.ID))), VerdictFatal, "", ""},
		{"V2 missing", with(del("redirect_uri")), VerdictFatal, "", ""},
		{"V2 trailing slash", with(set("redirect_uri", reg+"/")), VerdictFatal, "", ""},
		{"V2 case", with(set("redirect_uri", strings.Replace(reg, "maltacalculator", "MaltaCalculator", 1))), VerdictFatal, "", ""},
		{"V2 www.", with(set("redirect_uri", strings.Replace(reg, "https://", "https://www.", 1))), VerdictFatal, "", ""},
		{"V2 a query added", with(set("redirect_uri", reg+"?x=1")), VerdictFatal, "", ""},
		{"V2 a port added", with(set("redirect_uri", strings.Replace(reg, ".com/", ".com:443/", 1))), VerdictFatal, "", ""},
		{"V2 repeated", with(add("redirect_uri", reg)), VerdictFatal, "", ""},
		{"V3 token", with(set("response_type", "token")), VerdictRedirectError, ErrorUnsupportedResponseType, "s-1"},
		{"V3 missing", with(del("response_type")), VerdictRedirectError, ErrorInvalidRequest, "s-1"},
		{"V3 empty", with(set("response_type", "")), VerdictRedirectError, ErrorInvalidRequest, "s-1"},
		{"V4 plain", with(set("code_challenge_method", "plain")), VerdictRedirectError, ErrorInvalidRequest, "s-1"},
		{"V4 missing (plain by default)", with(del("code_challenge_method")), VerdictRedirectError, ErrorInvalidRequest, "s-1"},
		{"V5 short", with(set("code_challenge", "abc")), VerdictRedirectError, ErrorInvalidRequest, "s-1"},
		{"V5 missing", with(del("code_challenge")), VerdictRedirectError, ErrorInvalidRequest, "s-1"},
		{"V6 missing", with(del("scope")), VerdictRedirectError, ErrorInvalidScope, "s-1"},
		{"V6 empty", with(set("scope", " ")), VerdictRedirectError, ErrorInvalidScope, "s-1"},
		{"V6 webhooks:manage", with(set("scope", "webhooks:manage")), VerdictRedirectError, ErrorInvalidScope, "s-1"},
		{"V6 beyond the client's set", with(set("scope", "punches:read")), VerdictRedirectError, ErrorInvalidScope, "s-1"},
		{"V7 too long -- not reflected", with(set("state", strings.Repeat("x", 1025))), VerdictRedirectError, ErrorInvalidRequest, ""},
		{"V7 a control byte -- not reflected", with(set("state", "a\nb")), VerdictRedirectError, ErrorInvalidRequest, ""},
		{"V7 1024 bytes passes", with(set("state", strings.Repeat("x", 1024))), VerdictOK, "", strings.Repeat("x", 1024)},
		{"a repeated scope parameter", with(add("scope", "timesheets:read")), VerdictRedirectError, ErrorInvalidRequest, "s-1"},
		{"a repeated state -- not reflected", with(add("state", "s-2")), VerdictRedirectError, ErrorInvalidRequest, ""},
		{"a malformed query", "client_id=%zz", VerdictFatal, "", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			a, err := Authorize(context.Background(), tc.query, lookup)
			if err != nil {
				t.Fatal(err)
			}
			if a.Verdict != tc.verdict || a.Error != tc.errWord || a.State != tc.state {
				t.Fatalf("verdict %v error %q state %q; want %v %q %q", a.Verdict, a.Error, a.State, tc.verdict, tc.errWord, tc.state)
			}
			if a.Verdict != VerdictFatal && a.RedirectURI != reg {
				t.Fatal("the redirect target is not the registered URI")
			}
			if a.Verdict == VerdictOK && (a.Request.ClientID != c.ID || strings.Join(a.Request.Scopes, " ") != "employees:read timesheets:read" && tc.name == "valid") {
				t.Fatal("the request is not the one asked for")
			}
		})
	}
}

// TestOAuthAuthorize_ErrorRedirectCarriesIssAndOnlyAValidState: the error redirect is the registered
// URI with error, iss and -- only when given -- state; a code redirect is code, state, iss.
func TestOAuthAuthorize_ErrorRedirectCarriesIssAndOnlyAValidState(t *testing.T) {
	got, _ := url.Parse(ErrorRedirect("https://a.example/cb", ErrorAccessDenied, "st & x", "https://taptime.mt"))
	q := got.Query()
	if got.Path != "/cb" || q.Get("error") != ErrorAccessDenied || q.Get("state") != "st & x" || q.Get("iss") != "https://taptime.mt" {
		t.Fatalf("the error redirect is %v", got)
	}
	none, _ := url.Parse(ErrorRedirect("https://a.example/cb", ErrorInvalidRequest, "", "https://taptime.mt"))
	if _, ok := none.Query()["state"]; ok {
		t.Fatal("an absent state was reflected")
	}
	code, _ := Mint(KindCode)
	cr, _ := url.Parse(CodeRedirect("https://a.example/cb", code, "s", "https://taptime.mt"))
	if cr.Query().Get("code") != code.reveal() || cr.Query().Get("state") != "s" || cr.Query().Get("iss") != "https://taptime.mt" || len(cr.Query()) != 3 {
		t.Fatalf("the code redirect carries %v", cr.Query())
	}
}

// TestOAuthRequest_CookieSealsAndRefusesTampering: the pending request round-trips; a changed byte,
// another key, an expired or future cookie, a field outside its rule, and an extra field are refused;
// the digest (rd) is per cookie value.
func TestOAuthRequest_CookieSealsAndRefusesTampering(t *testing.T) {
	h := mustHasher(t)
	_, ch := pkcePair(strings.Repeat("v", 43))
	now := time.Unix(1_900_000_000, 0)
	r := Request{ClientID: uuid.New(), RedirectURI: "https://a.example/cb", ResponseType: "code", Method: "S256", Challenge: ch,
		Scopes: []string{"employees:read", "timesheets:read"}, State: "st", Created: now.Unix()}
	v, err := h.SealRequest(r)
	if err != nil {
		t.Fatal(err)
	}
	got, err := h.OpenRequest(v, now.Add(9*time.Minute))
	if err != nil || got.ClientID != r.ClientID || got.State != "st" {
		t.Fatalf("round trip: %v", err)
	}
	if _, err := h.OpenRequest(v, now.Add(11*time.Minute)); err != ErrRequestExpired {
		t.Fatalf("an 11-minute cookie: %v", err)
	}
	if _, err := h.OpenRequest(v, now.Add(-2*time.Minute)); err != ErrRequestExpired {
		t.Fatalf("a cookie from the future: %v", err)
	}
	other, _ := NewHasher(bytes.Repeat([]byte("p"), 32))
	if _, err := other.OpenRequest(v, now); err != ErrRequestInvalid {
		t.Fatalf("another key: %v", err)
	}
	body, sig, _ := strings.Cut(v, ".")
	raw, _ := base64.RawURLEncoding.DecodeString(body)
	forged := strings.Replace(string(raw), "https://a.example/cb", "https://b.example/cb", 1)
	if _, err := h.OpenRequest(base64.RawURLEncoding.EncodeToString([]byte(forged))+"."+sig, now); err != ErrRequestInvalid {
		t.Fatalf("a changed redirect: %v", err)
	}
	for name, edit := range map[string]func(*Request){
		"plain":             func(r *Request) { r.Method = "plain" },
		"token":             func(r *Request) { r.ResponseType = "token" },
		"a short challenge": func(r *Request) { r.Challenge = "x" },
		"a bad state":       func(r *Request) { r.State = "a\nb" },
	} {
		bad := r
		edit(&bad)
		sealed, err := h.SealRequest(bad)
		if err != nil {
			t.Fatalf("%s: PREMISE: the seal writes a field outside its rule as it stands: %v", name, err)
		}
		if _, err := h.OpenRequest(sealed, now); err != ErrRequestInvalid {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Scopes V6 would not have admitted are never written: the bit set holds a canonical set only.
	for name, scopes := range map[string][]string{
		"unsorted scopes":  {"timesheets:read", "employees:read"},
		"a repeated scope": {"employees:read", "employees:read"},
		"no scopes":        nil,
		"an unknown scope": {"webhooks:manage"},
	} {
		bad := r
		bad.Scopes = scopes
		if sealed, err := h.SealRequest(bad); err != ErrRequestInvalid || sealed != "" {
			t.Errorf("%s: sealed %q, %v; want nothing and ErrRequestInvalid", name, sealed, err)
		}
	}
	if !strings.Contains(string(raw), `"sb":`+fmt.Sprint(uint64(1)<<1|1)) || strings.Contains(string(raw), `"s":`) {
		t.Fatalf("the cookie does not carry the scopes as the bit set: %s", raw)
	}
	if h.RequestDigest(v) == h.RequestDigest(v+"x") || !h.SameRequest(v, h.RequestDigest(v)) || h.SameRequest(v, h.RequestDigest(v)[1:]) {
		t.Fatal("the digest")
	}
}

// signWire signs a raw JSON body under a label, as SealRequest's value is shaped -- the tests' way to
// write a body the encoder would not (a wrong type, the earlier shape).
func signWire(h *Hasher, label, body string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(body)) + "." + base64.RawURLEncoding.EncodeToString(h.mac(label, body))
}

// TestOAuthRequest_TheScopeBitsAreFrozen (ADR 0047's note of 2026-12-25): the cookie's bit order is its
// own append-only list. Every position given is frozen below by name; a new scope may only append
// (here and in scopeBits, in the same change). The list is the closed set and nothing more: no word
// outside it, none missing, none twice -- and it is not KnownScopes' sorted order.
func TestOAuthRequest_TheScopeBitsAreFrozen(t *testing.T) {
	// retired names the positions whose scope left the closed set: each keeps its place and must be
	// unknown (its bit is refused); every other position must be a known scope. None today.
	retired := map[int]bool{}
	frozen := []string{
		0:  "timesheets:read",
		1:  "employees:read",
		2:  "employees:write",
		3:  "locations:write",
		4:  "punches:read",
		5:  "employment:read",
		6:  "employment:write",
		7:  "manual-records:read",
		8:  "shifts:read",  // 00173 (M17-44)
		9:  "leave:read",   // 00175 (M17-45); the coordinator fixed 9 for leave:read and 10 for weeks:write (2026-12-25)
		10: "weeks:write",  // 00176 (M17-47)
		11: "shifts:write", // 00177 (M17-44b)
	}
	if len(scopeBits) < len(frozen) {
		t.Fatalf("scopeBits has %d positions, %d were given: a position was removed", len(scopeBits), len(frozen))
	}
	for i, name := range frozen {
		if scopeBits[i] != name {
			t.Errorf("bit %d is %q, frozen as %q: a position moved", i, scopeBits[i], name)
		}
	}
	if len(scopeBits) != len(frozen) {
		t.Errorf("scopeBits appended %v: freeze the new positions here in the same change", scopeBits[len(frozen):])
	}
	if len(scopeBits) > 64 {
		t.Fatalf("%d positions do not fit the cookie's 64-bit set", len(scopeBits))
	}
	seen := map[string]bool{}
	for i, s := range scopeBits {
		if seen[s] {
			t.Errorf("%q has two positions", s)
		}
		seen[s] = true
		switch {
		case retired[i] && Known(s):
			t.Errorf("bit %d (%q) is named retired but is still in the closed set", i, s)
		case !retired[i] && !Known(s):
			t.Errorf("%q has a position but is not in the closed set: name its position in retired, never remove it", s)
		}
	}
	for _, s := range KnownScopes {
		if !seen[s] {
			t.Errorf("%q is in the closed set but has no position", s)
		}
	}
	if strings.Join(scopeBits, " ") == strings.Join(KnownScopes, " ") {
		t.Error("CONTROL: scopeBits is KnownScopes' sorted order; the bit order must not follow the sort")
	}
}

// TestOAuthRequest_AnUnreadableScopeSetIsRefused (ADR 0047's note of 2026-12-25): a bit set with no bit,
// a bit past the list, an extra bit beside known ones, or a value that is not a plain unsigned integer
// is ErrRequestInvalid -- never a part of the set. Every known bit opens, alone and together; a bit for
// a scope the client is not registered for opens and Recheck refuses it (V6). A cookie of the earlier
// shape -- the words under "s" -- is refused under the earlier label and under this one.
func TestOAuthRequest_AnUnreadableScopeSetIsRefused(t *testing.T) {
	h := mustHasher(t)
	_, ch := pkcePair(strings.Repeat("v", 43))
	now := time.Unix(1_900_000_000, 0)
	id := uuid.New()
	w := requestWire{ClientID: id, RedirectURI: "https://a.example/cb", ResponseType: "code", Method: "S256", Challenge: ch,
		State: "st", Created: now.Unix()}
	n := uint(len(scopeBits))
	all := uint64(1)<<n - 1
	for i := uint(0); i < n; i++ {
		w.ScopeBits = 1 << i
		v, err := h.sealWire(w)
		if err != nil {
			t.Fatal(err)
		}
		got, err := h.OpenRequest(v, now)
		if err != nil || strings.Join(got.Scopes, " ") != scopeBits[i] {
			t.Fatalf("bit %d alone: %v, %v; want [%s]", i, got.Scopes, err, scopeBits[i])
		}
	}
	w.ScopeBits = all
	v, _ := h.sealWire(w)
	if got, err := h.OpenRequest(v, now); err != nil || strings.Join(got.Scopes, " ") != strings.Join(KnownScopes, " ") {
		t.Fatalf("every bit: %v, %v; want the closed set, sorted", got.Scopes, err)
	}
	for name, m := range map[string]uint64{
		"no bit":                    0,
		"the first bit past":        1 << n,
		"the last bit of the word":  1 << 63,
		"every bit":                 ^uint64(0),
		"known bits and one past":   all | 1<<n,
		"one known bit and the top": 1 | 1<<63,
	} {
		w.ScopeBits = m
		v, err := h.sealWire(w)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := h.OpenRequest(v, now); err != ErrRequestInvalid || got.Scopes != nil {
			t.Errorf("%s (%d): %v, %v; want no scopes and ErrRequestInvalid", name, m, got.Scopes, err)
		}
	}
	head := `{"c":"` + id.String() + `","r":"https://a.example/cb","t":"code","m":"S256","x":"` + ch + `",`
	tail := `,"st":"st","at":` + fmt.Sprint(now.Unix()) + `}`
	if _, err := h.OpenRequest(signWire(h, labelRequest, head+`"sb":3`+tail), now); err != nil {
		t.Fatalf("CONTROL: the hand-signed body does not open: %v", err)
	}
	for name, sb := range map[string]string{
		"negative":           `"sb":-1`,
		"a fraction":         `"sb":1.5`,
		"an exponent":        `"sb":1e1`,
		"a string":           `"sb":"3"`,
		"an array":           `"sb":[0,1]`,
		"past 64 bits":       `"sb":18446744073709551616`,
		"an unknown key":     `"sb":3,"sb0":3`,
		"the bits and words": `"sb":3,"s":["employees:read","timesheets:read"]`,
	} {
		if got, err := h.OpenRequest(signWire(h, labelRequest, head+sb+tail), now); err != ErrRequestInvalid || got.Scopes != nil {
			t.Errorf("%s: %v, %v; want ErrRequestInvalid", name, got.Scopes, err)
		}
	}
	if got, err := h.OpenRequest(signWire(h, labelRequest, head+tail[1:]), now); err != ErrRequestInvalid || got.Scopes != nil {
		t.Errorf("no \"sb\" at all (it reads as 0): %v, %v; want ErrRequestInvalid", got.Scopes, err)
	}
	old := head + `"s":["employees:read","timesheets:read"]` + tail
	for name, label := range map[string]string{"under request/v1": "tappa/oauth/request/v1|", "under this label": labelRequest} {
		if got, err := h.OpenRequest(signWire(h, label, old), now); err != ErrRequestInvalid || got.Scopes != nil {
			t.Errorf("the earlier shape %s: %v, %v; want ErrRequestInvalid (start again)", name, got.Scopes, err)
		}
	}
	if labelRequest == "tappa/oauth/request/v1|" {
		t.Fatal("the bit set is signed under the earlier label")
	}
	// A bit for a scope the client is not registered for: the cookie opens, the recheck refuses it.
	w.ScopeBits = 1<<0 | 1<<2 // timesheets:read, employees:write
	v, _ = h.sealWire(w)
	got, err := h.OpenRequest(v, now)
	if err != nil {
		t.Fatal(err)
	}
	c := Client{ID: id, RedirectURIs: []string{"https://a.example/cb"}, AllowedScopes: []string{ScopeTimesheetsRead}}
	if redirectOK, scopesOK := Recheck(c, got); !redirectOK || scopesOK {
		t.Fatalf("a bit outside the client's set: redirect %v, scopes %v; want true, false", redirectOK, scopesOK)
	}
	c.AllowedScopes = []string{ScopeTimesheetsRead, ScopeEmployeesWrite}
	if _, scopesOK := Recheck(c, got); !scopesOK {
		t.Fatal("CONTROL: the client registered for both is refused")
	}
}

// TestOAuthRequest_TheCookieHasASizeBound (the 2nd phase's review, L3; corrected in phase 3): the
// pending request is encoded without HTML escaping (a state of 1024 '<' costs 1024 bytes, not 6144)
// and a sealed value that would pass MaxRequestCookieBytes with its name is ErrRequestTooLarge. The
// worst case V2, V6 and V7 admit fits; one past V7's bound does not.
//
// THE WORST CASE IS EVERY SCOPE, not two (phase 3's correction of the comment and the case): the
// closed set's words (V6 admits them all for an app registered with all of them), a 512-byte
// redirect URI (V2's bound) and a 1024-byte state of '"' -- the character JSON doubles. Measured with
// the name and five scopes: 3796 bytes under a bound of 3800. 00167 (M17-43) widened the set to eight
// (79 sealed bytes more: 3875, pinned until the bit set), and the bound went to 3900 in the same change: the margin is the reason
// the bound exists -- any further widening of V2, V6 or V7 is refused by SealRequest
// (ErrRequestTooLarge, the consent's error page) rather than written as a cookie a browser may drop
// (RFC 6265 §6.1's 4096 per cookie is the ceiling 3900 keeps under, with room for the attributes).
//
// SINCE THE BIT SET (ADR 0047's note of 2026-12-25) the scopes are one integer: the worst case is
// computed from scopeBits' length -- every bit of the list set -- and from sixteen positions, which
// must fit too. The list's own case is computed, never pinned: since 00175 (M17-45) it has ten
// positions, a set of 1023 -- four digits, one more than eight or nine positions' 255 and 511 -- so it
// seals to 3687 bytes (the arithmetic: the raw base64 of one plaintext byte more, from the plaintext
// length the 3686 and 3688 imply); since 00176 (M17-47) eleven, a set of 2047 -- still four digits, so 3687 too; since
// 00177 (M17-44b) twelve, a set of 4095 -- four digits, 3687 again;
// eight positions seal to 3686 and sixteen (65535, five digits) to 3688.
// Those three encodings are pinned by position count, not by the list. The bound stays 3900.
func TestOAuthRequest_TheCookieHasASizeBound(t *testing.T) {
	h := mustHasher(t)
	_, ch := pkcePair(strings.Repeat("v", 43))
	long := "https://a.example/" + strings.Repeat("p", 512-len("https://a.example/"))
	r := Request{ClientID: uuid.New(), RedirectURI: long, ResponseType: "code", Method: "S256", Challenge: ch,
		Scopes: KnownScopes, Created: time.Now().Unix()}
	r.State = strings.Repeat("<", MaxStateBytes)
	v, err := h.SealRequest(r)
	if err != nil {
		t.Fatalf("a 1024-byte state of '<' (not HTML-escaped) is refused: %v", err)
	}
	if len(RequestCookieName)+1+len(v) > MaxRequestCookieBytes {
		t.Fatal("PREMISE: the sealed value is over the bound")
	}
	if got, err := h.OpenRequest(v, time.Now()); err != nil || got.State != r.State {
		t.Fatalf("the round trip of an unescaped state: %v", err)
	}
	r.State = strings.Repeat(`"`, MaxStateBytes)
	worst, err := h.SealRequest(r)
	if err != nil {
		t.Fatalf("the worst admitted case: %v", err)
	}
	sized := func(positions int) int {
		w := requestWire{ClientID: r.ClientID, RedirectURI: r.RedirectURI, ResponseType: r.ResponseType, Method: r.Method,
			Challenge: r.Challenge, ScopeBits: uint64(1)<<uint(positions) - 1, State: r.State, Created: r.Created}
		v, err := h.sealWire(w)
		if err != nil {
			t.Fatalf("the worst case with %d positions: %v", positions, err)
		}
		return len(RequestCookieName) + 1 + len(v)
	}
	if n := len(RequestCookieName) + 1 + len(worst); n != sized(len(scopeBits)) {
		t.Fatalf("the worst admitted case is %d bytes, the computed one %d", n, sized(len(scopeBits)))
	}
	t.Logf("the worst admitted case with scopeBits' %d positions: %d bytes (the bound %d); with sixteen: %d",
		len(scopeBits), sized(len(scopeBits)), MaxRequestCookieBytes, sized(max(16, len(scopeBits))))
	for _, positions := range []int{len(scopeBits), max(16, len(scopeBits))} {
		if n := sized(positions); n > MaxRequestCookieBytes {
			t.Fatalf("with %d scopes the worst case is %d bytes, past the bound %d", positions, n, MaxRequestCookieBytes)
		}
	}
	if n8, n10, n11, n12, n16 := sized(8), sized(10), sized(11), sized(12), sized(16); n8 != 3686 || n10 != 3687 || n11 != 3687 ||
		n12 != 3687 || n16 != 3688 {
		t.Fatalf("the worst case is %d bytes with eight positions, %d with ten, %d with eleven, %d with twelve and %d with "+
			"sixteen (the comment's 3686, 3687, 3687, 3687 and 3688)", n8, n10, n11, n12, n16)
	}
	r.State = strings.Repeat(`"`, MaxStateBytes+100)
	if _, err := h.SealRequest(r); err != ErrRequestTooLarge {
		t.Fatalf("past the bound: %v, want ErrRequestTooLarge", err)
	}
}
