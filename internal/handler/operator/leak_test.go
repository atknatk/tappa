package operator_test

import (
	"bytes"
	"context"
	"encoding/base32"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"

	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/handler/operator"
	"github.com/atknatk/tappa/internal/httpx"
	"github.com/atknatk/tappa/internal/operatorauth"
	"github.com/atknatk/tappa/internal/sun"
	"github.com/atknatk/tappa/web/templates/operatorpages"
)

// The searched GROUPS. Each is bound to the never-log items below (or, G15, to none).
const (
	gPassword    = "G1 password"
	gCode        = "G2 TOTP code"
	gCodeNear    = "G3 TOTP code, ±1 step"
	gSecret      = "G4 TOTP secret"
	gLinkToken   = "G5 enrollment token"
	gLinkHash    = "G6 enrollment token hash"
	gSession     = "G7 session token"
	gSessionHash = "G8 session token hash"
	gChallenge   = "G9 login challenge"
	gBlob        = "G10 pending blob"
	gEnvelope    = "G11 stored TOTP envelope"
	gDigest      = "G12 password digest"
	gEmail       = "G13 operator address"
	gKeys        = "G14 server key (TOTP KEK, token HMAC key)"
	gAddr        = "G15 client address"   // this package's own claim (routes.go rateKey); on no never-log list
	gLegal       = "G16 legal form value" // OP-10: a posted text or an unknown slug; this package's own claim (legal.go); on no never-log list
	// OP-11: a tenant search term -- possibly a panel account's address, personal data --
	// with its first eight and first four characters as members of their own (a log line
	// that cut the term short would still carry a prefix); this package's own claim
	// (tenants.go); on no never-log list.
	gTerm = "G17 tenant search term"
	// OP-16: a tenant's VAT number -- a public register's key, not a credential, and on no
	// never-log list; kept off every surface but the VAT screen's body all the same (the
	// orchestrator's K16-4; backlog T107) -- this package's own claim (vat.go).
	gVAT = "G18 tenant VAT number"
	// The enrollment key's QR code (ADR 0020 §3, QR note): the SVG path the enrollment page
	// draws, the otpauth:// URI -- the TOTP secret -- in another form. Bound to N4.
	gQR = "G19 the enrollment key's QR code"
	// M11 API-1a: a holding's name -- the operator's label, not a credential and on no never-log
	// list; kept off every surface but the holdings list's body all the same (holdings.go: no
	// line has a reason to carry it, and a refused name is not echoed) -- this package's own claim.
	gHolding = "G20 holding name"
	// OP-15 C: a value posted to a suspension's write -- a refused reason, a refused confirm
	// value, a field the form does not have, an oversized body's mark --, which the writes read
	// only to refuse (suspension.go: no posted value reaches a log line or a page); this package's
	// own claim; on no never-log list.
	gSuspension = "G21 suspension form value"
)

// neverLog is the CLOSED criterion: each never-log item of CLAUDE.md §7, ADR 0020 §5 and
// ADR 0021 §3.5 that exists on this surface, with the group(s) standing for it. The test
// requires at least one member in EACH group of EACH item, and the table's length is a
// pinned literal. Items not on this surface, by name: CMAC, the invite code, a full GPS
// coordinate, and the read ticket -- OP-10's version list is a read, but its ticket is
// made and consumed inside internal/db (db.LegalVersions runs op_begin_read and
// op_read_legal_versions on its own connection argument; the ticket's type, readTicket,
// is unexported there, and the signatures of the LegalStore interface this package calls
// carry no ticket -- read from the source), so the arms here have no ticket value to
// search and a fake store has none to hand over; its printing paths are internal/db's
// TestReadTicket_PrintsOnlyThePlaceholder.
var neverLog = []struct {
	item   string
	groups []string
}{
	{"N1 operator session token (CLAUDE.md §7; ADR 0020 §5)", []string{gSession}},
	{"N2 its hash (ADR 0020 §5)", []string{gSessionHash}},
	{"N3 TOTP code, the current one and the ±1 window's (CLAUDE.md §7; ADR 0020 §5; ADR 0021 §3.5)", []string{gCode, gCodeNear}},
	{"N4 TOTP secret, its QR code among its forms (CLAUDE.md §7; ADR 0020 §5; ADR 0020 §3 QR note)", []string{gSecret, gQR}},
	{"N5 enrollment token (CLAUDE.md §7; ADR 0020 §5; ADR 0021 §3.5)", []string{gLinkToken}},
	{"N6 its hash (ADR 0020 §5; ADR 0021 §3.5)", []string{gLinkHash}},
	{"N7 password, old and new (ADR 0020 §5)", []string{gPassword}},
	{"N8 password digest (ADR 0020 §5)", []string{gDigest}},
	{"N9 TOTP envelope: the stored one and the page's pending blob (ADR 0020 §5)", []string{gEnvelope, gBlob}},
	{"N10 key material: the TOTP KEK (CLAUDE.md §7 'AES anahtarı') and the token HMAC key (ADR 0020 §2)", []string{gKeys}},
	{"N11 login challenge: a post-password bearer credential (operatorauth/challenge.go)", []string{gChallenge}},
	{"N12 operator address (ADR 0020 §5: an operator is named by id, not address)", []string{gEmail}},
}

const neverLogItems = 12

// minNeedle is the shortest needle searched: the six-digit codes. The texts the arms below
// make carry no run of six digits of their own (statuses, sizes and durations of at most
// four digits; the legal list's byte counts are of the arms' short texts and its times
// are dates; the plaque screen's fixture uids are chosen with no such run -- OP-13: a uid
// with a run of zeros in it matched G2's wrong-code member on A60's page), so a code found
// was put there. The digit runs the process makes on its own -- the clock's timestamps, random
// UUIDs, the QR path's fill colour -- are masked for an all-digit needle (machineDigits).
const minNeedle = 6

// renderings are the SEARCHED forms, numbered; each turns a member into ONE needle. Each
// is paired BY NAME with an independent builder in leakBuilders -- the form produced by a
// different construction (fmt's verb, the encoder's streaming writer, net/url's form
// encoder, the operator pages' own templ renderer) -- and every needle must occur in its builder's text for every
// member, or the test is red. A rendering emptied, made nil or reduced to the raw value is
// caught by the control members whose forms differ from the raw value (G1's special
// password; the hex and base64 forms of every member).
var renderings = []struct {
	name string
	fn   func(v string) string
}{
	{"R1 raw", func(v string) string { return v }},
	{"R2 %q inside", func(v string) string { q := strconv.Quote(v); return q[1 : len(q)-1] }},
	{"R3 JSON string inside", func(v string) string { j, _ := json.Marshal(v); return string(j[1 : len(j)-1]) }},
	{"R4 URL query-escaped", func(v string) string { return url.QueryEscape(v) }},
	{"R5 HTML-escaped", func(v string) string { return html.EscapeString(v) }},
	{"R6 hex", func(v string) string { return hex.EncodeToString([]byte(v)) }},
	{"R7 base64 std, padded", func(v string) string { return base64.StdEncoding.EncodeToString([]byte(v)) }},
	{"R8 base64 std, raw", func(v string) string { return base64.RawStdEncoding.EncodeToString([]byte(v)) }},
	{"R9 base64 url, padded", func(v string) string { return base64.URLEncoding.EncodeToString([]byte(v)) }},
	{"R10 base64 url, raw", func(v string) string { return base64.RawURLEncoding.EncodeToString([]byte(v)) }},
}

// leakBuilders are the independent constructions, by rendering name.
func leakBuilders(t *testing.T) map[string]func(v string) string {
	t.Helper()
	stream := func(e *base64.Encoding, v string) string {
		var b bytes.Buffer
		w := base64.NewEncoder(e, &b)
		if _, err := io.WriteString(w, v); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	return map[string]func(v string) string{
		"R1 raw":       func(v string) string { return fmt.Sprintf("<%s>", v) },
		"R2 %q inside": func(v string) string { return fmt.Sprintf("%q", v) },
		"R3 JSON string inside": func(v string) string {
			var b bytes.Buffer
			if err := json.NewEncoder(&b).Encode(v); err != nil {
				t.Fatal(err)
			}
			return b.String()
		},
		"R4 URL query-escaped": func(v string) string { return url.Values{"k": {v}}.Encode() },
		// R5's builder is the page renderer itself: the value as a problem page's title,
		// written by the templ-generated code of the operator screens.
		"R5 HTML-escaped": func(v string) string {
			var b bytes.Buffer
			if err := operatorpages.Problem(operatorpages.ProblemView{Title: v, Message: "m"}).Render(context.Background(), &b); err != nil {
				t.Fatal(err)
			}
			return b.String()
		},
		"R6 hex":                func(v string) string { return fmt.Sprintf("%x", []byte(v)) },
		"R7 base64 std, padded": func(v string) string { return stream(base64.StdEncoding, v) },
		"R8 base64 std, raw":    func(v string) string { return stream(base64.RawStdEncoding, v) },
		"R9 base64 url, padded": func(v string) string { return stream(base64.URLEncoding, v) },
		"R10 base64 url, raw":   func(v string) string { return stream(base64.RawURLEncoding, v) },
	}
}

// leakSet is the searched members.
type leakSet struct {
	members []leakMember
}

type leakMember struct{ group, value string }

func (s *leakSet) add(group string, vals ...string) {
	for _, v := range vals {
		if v != "" {
			s.members = append(s.members, leakMember{group: group, value: v})
		}
	}
}

func (s *leakSet) inGroup(g string) bool {
	for _, m := range s.members {
		if m.group == g {
			return true
		}
	}
	return false
}

type leakHit struct {
	group, value, rendering string
}

// machineDigits are the digit runs a surface carries that the process makes on its own and no
// value of an arm can be written into: an RFC 3339 timestamp (the JSON handler prints the
// clock's nanoseconds -- nine digits, four six-digit windows a line), a canonical UUID (the
// arms' random ids, printed by design) and the QR path's fill colour. An all-digit needle (a
// TOTP code, or its hex form) is searched with them masked: otherwise a code that happened to
// equal a window of the clock was a red run with no leak in it (measured: the time key held
// 16:05:51.634325549). Only these exact shapes are masked; a code next to one, or in a "time"
// attribute the product added, is outside the match and still found
// (TestLeak_ANumericMemberIsNotFoundInTheClockOrAnID).
var machineDigits = regexp.MustCompile(
	`\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d{1,9})?(?:Z|[+-]\d{2}:\d{2})` +
		`|[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}` +
		`|fill="#[0-9A-Fa-f]{6}"`)

func allDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return s != ""
}

// hits is every member found in text under any rendering.
func (s *leakSet) hits(text string) []leakHit {
	var out []leakHit
	masked := machineDigits.ReplaceAllLiteralString(text, "<machine>")
	for _, m := range s.members {
		for _, r := range renderings {
			n, in := r.fn(m.value), text
			if allDigits(n) {
				in = masked
			}
			if len(n) >= minNeedle && strings.Contains(in, n) {
				out = append(out, leakHit{group: m.group, value: m.value, rendering: r.name})
			}
		}
	}
	return out
}

// leakResult is one arm's four surfaces.
type leakResult struct {
	w               *httptest.ResponseRecorder
	process, access string
}

// leakSurfaces are the SCANNED surfaces, numbered. checkSurfaces holds the list to its
// four names, and the surface control requires a canary on each to be found by scanArm.
var leakSurfaces = []struct {
	name string
	text func(r leakResult) string
}{
	{"S1 process log", func(r leakResult) string { return r.process }},
	{"S2 access log", func(r leakResult) string { return r.access }},
	{"S3 response body", func(r leakResult) string { return r.w.Body.String() }},
	{"S4 response headers", func(r leakResult) string {
		// The headers AT WriteHeader -- the recorder's snapshot (equal to the wire's header
		// section on the three classes op8r5_test.go compares; a trailer and a hijacked
		// connection are not in it). 5th round, F1: the live map missed a header deleted
		// after WriteHeader.
		var b strings.Builder
		for k, vs := range r.w.Result().Header {
			for _, v := range vs {
				b.WriteString(k + ": " + v + "\n")
			}
		}
		return b.String()
	}},
}

type surfaceHit struct {
	surface string
	leakHit
}

// scanArm searches every surface of one arm.
func (s *leakSet) scanArm(r leakResult) []surfaceHit {
	var out []surfaceHit
	for _, surf := range leakSurfaces {
		for _, h := range s.hits(surf.text(r)) {
			out = append(out, surfaceHit{surface: surf.name, leakHit: h})
		}
	}
	return out
}

// hashRecorder is the fake store, recording -- method by method -- what it is handed
// (session hashes, raw link tokens, addresses), which the search adds to its needles. The
// harvest is pinned by COUNT and ARITY per method (harvestWant), not by content.
type hashRecorder struct {
	*fakeStore
	hmu sync.Mutex
	got map[string][][]string
}

func (h *hashRecorder) record(method string, vals ...string) {
	h.hmu.Lock()
	defer h.hmu.Unlock()
	if h.got == nil {
		h.got = map[string][][]string{}
	}
	h.got[method] = append(h.got[method], vals)
}

func (h *hashRecorder) OperatorByEmail(ctx context.Context, email string) (db.OperatorAccount, error) {
	h.record("OperatorByEmail", email)
	return h.fakeStore.OperatorByEmail(ctx, email)
}

func (h *hashRecorder) RecordOperatorAuthEvent(ctx context.Context, kind db.OperatorAuthEvent, email string, admin uuid.UUID) error {
	h.record("RecordOperatorAuthEvent", email)
	return h.fakeStore.RecordOperatorAuthEvent(ctx, kind, email, admin)
}

func (h *hashRecorder) OpenOperatorSession(ctx context.Context, admin uuid.UUID, s string, step int64) error {
	h.record("OpenOperatorSession", s)
	return h.fakeStore.OpenOperatorSession(ctx, admin, s, step)
}

func (h *hashRecorder) TouchOperatorSession(ctx context.Context, s string) (db.OperatorSession, error) {
	h.record("TouchOperatorSession", s)
	return h.fakeStore.TouchOperatorSession(ctx, s)
}

func (h *hashRecorder) CloseOperatorSession(ctx context.Context, s string) error {
	h.record("CloseOperatorSession", s)
	return h.fakeStore.CloseOperatorSession(ctx, s)
}

func (h *hashRecorder) CompleteOperatorEnrollment(ctx context.Context, admin uuid.UUID, raw, d string, sealed []byte, step int64, s string) error {
	h.record("CompleteOperatorEnrollment", raw, d, string(sealed), s)
	return h.fakeStore.CompleteOperatorEnrollment(ctx, admin, raw, d, sealed, step, s)
}

// The legal screen's two calls (OP-10): the session hash, and the posted text. The slug
// is not recorded: it is one of legal.Slugs (legal.Valid runs before the call), a public
// path's last element, written on the screen by design.
func (h *hashRecorder) LegalVersions(ctx context.Context, s string, page db.LegalVersionsPage) ([]db.LegalVersion, error) {
	h.record("LegalVersions", s)
	return h.fakeStore.LegalVersions(ctx, s, page)
}

func (h *hashRecorder) PublishLegal(ctx context.Context, s, slug, body string) error {
	h.record("PublishLegal", s, body)
	return h.fakeStore.PublishLegal(ctx, s, slug, body)
}

// The tenant screens' two calls (OP-11): the session hash, and the search term. The page
// and the tenant id are not recorded: a page number is a small integer, and a tenant's id
// is printed on the screens by design.
func (h *hashRecorder) TenantList(ctx context.Context, s string, q db.TenantListQuery) ([]db.TenantSummary, error) {
	h.record("TenantList", s, q.Search)
	return h.fakeStore.TenantList(ctx, s, q)
}

func (h *hashRecorder) TenantDetail(ctx context.Context, s string, id uuid.UUID) (db.TenantOverview, error) {
	h.record("TenantDetail", s)
	return h.fakeStore.TenantDetail(ctx, s, id)
}

// The integration API's two writes (M11 API-13a): the session hash. The tenant id is printed on the
// overview by design, and the code is a public label.
func (h *hashRecorder) EnableTenantAPI(ctx context.Context, s string, id uuid.UUID, code string) error {
	h.record("EnableTenantAPI", s)
	return h.fakeStore.EnableTenantAPI(ctx, s, id, code)
}

func (h *hashRecorder) DisableTenantAPI(ctx context.Context, s string, id uuid.UUID) error {
	h.record("DisableTenantAPI", s)
	return h.fakeStore.DisableTenantAPI(ctx, s, id)
}

// The RMS marks' two writes (M17-42): the session hash.
func (h *hashRecorder) SetRMSConnected(ctx context.Context, s string, id uuid.UUID, on bool) error {
	h.record("SetRMSConnected", s)
	return h.fakeStore.SetRMSConnected(ctx, s, id, on)
}

func (h *hashRecorder) SetFeedCorrections(ctx context.Context, s string, id uuid.UUID, on bool) error {
	h.record("SetFeedCorrections", s)
	return h.fakeStore.SetFeedCorrections(ctx, s, id, on)
}

// The plaque screen's call (OP-13): the session hash. The tenant id is printed on the
// screen by design.
func (h *hashRecorder) TenantPlaques(ctx context.Context, s string, id uuid.UUID) (db.TenantPlaqueInventory, error) {
	h.record("TenantPlaques", s)
	return h.fakeStore.TenantPlaques(ctx, s, id)
}

// The audit screen's call (OP-14): the session hash. The kind is a value of a closed set
// and the page a small integer, both printed on the screen by design.
func (h *hashRecorder) OperatorAudit(ctx context.Context, s string, q db.OperatorAuditQuery) ([]db.OperatorAuditEntry, error) {
	h.record("OperatorAudit", s)
	return h.fakeStore.OperatorAudit(ctx, s, q)
}

// The billing screen's call (OP-12): the session hash. The tenant id is printed on the
// screen by design and the page is a small integer.
func (h *hashRecorder) TenantBilling(ctx context.Context, s string, id uuid.UUID, page int32) (db.TenantBillingTimeline, error) {
	h.record("TenantBilling", s)
	return h.fakeStore.TenantBilling(ctx, s, id, page)
}

// The VAT screen's two calls (OP-16): the session hash, and -- for the write -- the VAT number
// it was handed (the read's own, never the client's: vat.go). The tenant id is printed on the
// screen by design and the verdict is a bool.
func (h *hashRecorder) TenantVAT(ctx context.Context, s string, id uuid.UUID) (db.TenantVATStatus, error) {
	h.record("TenantVAT", s)
	return h.fakeStore.TenantVAT(ctx, s, id)
}

func (h *hashRecorder) RecordTenantVATCheck(ctx context.Context, s string, id uuid.UUID, number string, valid bool) error {
	h.record("RecordTenantVATCheck", s, number)
	return h.fakeStore.RecordTenantVATCheck(ctx, s, id, number, valid)
}

// The holdings screen's four calls (M11 API-1a): the session hash, and -- for a create -- the
// name it was handed. The page is a small integer and the ids are printed on the screen by design.
func (h *hashRecorder) Holdings(ctx context.Context, s string, page int32) ([]db.HoldingRow, error) {
	h.record("Holdings", s)
	return h.fakeStore.Holdings(ctx, s, page)
}

func (h *hashRecorder) CreateHolding(ctx context.Context, s, name string) (uuid.UUID, error) {
	h.record("CreateHolding", s, name)
	return h.fakeStore.CreateHolding(ctx, s, name)
}

func (h *hashRecorder) AddHoldingMember(ctx context.Context, s string, holding, tenant uuid.UUID) error {
	h.record("AddHoldingMember", s)
	return h.fakeStore.AddHoldingMember(ctx, s, holding, tenant)
}

func (h *hashRecorder) RemoveHoldingMember(ctx context.Context, s string, holding, tenant uuid.UUID) error {
	h.record("RemoveHoldingMember", s)
	return h.fakeStore.RemoveHoldingMember(ctx, s, holding, tenant)
}

// The suspension's two writes (OP-15 C): the session hash. The tenant id is printed on the
// overview by design and the reason is a member of the closed set (the handler refuses any other
// before the call).
func (h *hashRecorder) SuspendTenant(ctx context.Context, s string, id uuid.UUID, reason db.SuspensionReason) error {
	h.record("SuspendTenant", s)
	return h.fakeStore.SuspendTenant(ctx, s, id, reason)
}

func (h *hashRecorder) ReinstateTenant(ctx context.Context, s string, id uuid.UUID) error {
	h.record("ReinstateTenant", s)
	return h.fakeStore.ReinstateTenant(ctx, s, id)
}

// harvestWant pins the harvest: calls per method and the arity of each call's record.
// The counts are the arms' own, derived where each arm is driven (comments at the arms).
var harvestWant = map[string]struct{ calls, arity int }{
	"OperatorByEmail":            {calls: 9, arity: 1},    // A2 A3 A4 A20 A20b A23 A26b A28 A30b
	"RecordOperatorAuthEvent":    {calls: 12, arity: 1},   // A2 A3 A6 A14 A15 A17 A28; OP-14 C: each right password's 'password_ok' -- A4 A20b A23 A26b A30b
	"OpenOperatorSession":        {calls: 5, arity: 1},    // A7 A20b A24 A26b A30b
	"TouchOperatorSession":       {calls: 247, arity: 1},  // A8 A9 A21, A27 x 101, A31-A41, A43, A44-A52, A54-A59, A60-A65, A66a x 60, A66, A67-A74, A76, A77, A78-A86, A88, A89, A90, A91-A97, A100-A109, A111, A112-A119, A121 (A42, A53, A75, A87, A98, A110 and A120 are refused before the gate)
	"CloseOperatorSession":       {calls: 3002, arity: 1}, // A10 A22, A30a x 3000 (A30 is refused first)
	"CompleteOperatorEnrollment": {calls: 3, arity: 4},    // A16 A17 A25
	"LegalVersions":              {calls: 5, arity: 1},    // A31 A33 A39 A41 A43
	"PublishLegal":               {calls: 4, arity: 2},    // A32 A37 A38 A40
	"TenantList":                 {calls: 7, arity: 2},    // A44 A45 A46 A47 A51 A52 A54 (A48-A50 are refused before the store)
	"TenantDetail":               {calls: 4, arity: 1},    // A55 A56 A58 A59 (A57's id is refused before the store)
	"TenantPlaques":              {calls: 65, arity: 1},   // A60 A61 A63 A64 A65, A66a x 60 (A62's id and A66's read budget refuse before the store)
	"OperatorAudit":              {calls: 6, arity: 1},    // A67 A68 A69 A73 A74 A76 (A70-A72 refuse before the store, A75 before the gate, A77 at the read budget)
	"TenantBilling":              {calls: 8, arity: 1},    // A78 A79 A81 A84 A85 A86 A88 A89 (A80, A82, A83 refuse before the store, A87 before the gate, A90 at the read budget)
	"TenantVAT":                  {calls: 6, arity: 1},    // A91 A92 A93 A94 A95 A96 (A97's id refuses before the store, A98 before the gate)
	"RecordTenantVATCheck":       {calls: 2, arity: 2},    // A92 A95 (A93: VIES did not answer; A94: the number is never sent)
	"Holdings":                   {calls: 5, arity: 1},    // A100 A102 A103 A105 A107 (A111's id refuses before the store, A110 before the gate)
	"CreateHolding":              {calls: 2, arity: 2},    // A101 A108 (A103's name refuses before the store)
	"AddHoldingMember":           {calls: 2, arity: 1},    // A104 A109 (A105's id refuses before the store)
	"RemoveHoldingMember":        {calls: 1, arity: 1},    // A106
	"SuspendTenant":              {calls: 2, arity: 1},    // A112 A117 (A114-A116, A119 and A121 refuse before the store, A120 before the gate)
	"ReinstateTenant":            {calls: 2, arity: 1},    // A113 A118
}

// TestLeak_NoOperatorCredentialOnASurfaceItWasNotMeantFor -- THE CONTRACT (M10 OP-8; the
// shape is internal/operatorauth's
// TestLeak_NoInputInAnyErrorOrLogLine, m10-platform.md OP-4 block, OP-8 list):
//
// No member of the GROUPS G1-G21 (constants above) occurs, in any of the RENDERINGS
// R1-R10 (renderings), on any of the SURFACES S1-S4 (leakSurfaces; S4 is the response
// headers AT WriteHeader, the recorder's Result().Header -- Location among them), in any
// of the 121 numbered ARMS A1-A121 below -- EXCEPT the DESIGNED EGRESS D1-D9, each of which
// is pinned the other way: the value IS on its surface in its arm. The groups are measured
// against the CLOSED list neverLog (12 items, a pinned literal): every group of every item
// has a member. G15 (the client address), G16 (a legal text posted to the operator's
// screen, or an unknown slug posted with one -- OP-10) and G17 (a tenant search term and
// its 8- and 4-character prefixes -- OP-11), G18 (a tenant's VAT number -- OP-16), G20 (a
// holding's name -- M11 API-1a) and G21 (a value posted to a suspension's write -- OP-15 C) are
// bound to no item -- the package's own claims. The fake store's harvest -- session hashes, raw link tokens, digests,
// envelopes, addresses, posted legal texts and search terms it was handed (the plaque
// screen's, the audit log's and the billing screen's session hashes too, OP-13, OP-14 and
// OP-12, the VAT screen's session hashes and the number its write was handed, OP-16, and the
// holdings screen's session hashes and the names its creates were handed, M11 API-1a, and the
// suspension's session hashes, OP-15 C) -- is
// searched too (G5, G8, G12, G11, G13, G16, G17, G18, G20) and pinned method by method by COUNT and ARITY
// (harvestWant), not by content. The read ticket is not searched: no value of it reaches
// this package (neverLog's comment).
//
// POSITIVE CONTROLS, each independent of what it checks:
//   - RENDERINGS: every needle of every member must occur in the text its rendering's
//     own builder produces (leakBuilders: fmt, the streaming encoders, net/url's form
//     encoder, the templ renderer of the pages themselves) -- an emptied, nil or raw-reduced rendering is red,
//     because G1 holds a password whose %q, JSON, URL and HTML forms differ from it and
//     every member's hex and base64 forms do;
//   - SURFACES: a canary put on each surface of a synthetic arm, ONE surface at a time,
//     must be found there by scanArm -- a surface dropped from the scan is red; and every
//     surface carried text in some real arm;
//   - DESIGNED EGRESS D1-D5: present where it is meant to be (the allowed table below):
//     D1 the login challenge in its Set-Cookie (S4; A4, A23 and the password steps of
//     A20b, A26b, A30b), D2 the session token in its Set-Cookie (S4; A7, A16 and the code
//     steps of A20b, A26b, A30b), D3 the enrollment page's TOTP key, base32 and URI, and
//     its QR code's SVG path (G19) -- each page its own key's: A11's on A11, A99's on A99
//     (S3), D4 the pending blob in the form (S3; A11-A14, A99), D5 the link token echoed into the
//     re-rendered enrollment form (S3; A12-A14), D6 the legal snapshot's texts in the
//     legal page's editors (S3; A31: the seeded text, A33 and A43: it and the published
//     one -- in A43 the text whose refresh failed is NOT one of them), D7 the search term
//     -- and its prefixes, which it contains -- on the result page it was searched from:
//     its search box, its "matching" line and its pager's hidden fields (S3; A45, A46,
//     A47). On the term's other arms -- its refusals, its faults, its session refused, a
//     cross-origin search, a term in the query string -- it is on no surface. D8 the
//     tenant's VAT number on its VAT screen (S3; A91, A93 -- the screen again with the
//     no-answer sentence -- and A94, the other tenant's number with the format sentence); on
//     the VAT screen's other arms -- the answer recorded (a 303), the write failing, the read
//     failing, a malformed id, a cross-origin re-check -- it is on no surface, the process
//     log included. D9 the holdings' names on the list (S3; A100: the seeded one, A102, A103 and
//     A105: it and the one A101 created); a refused name (A103), a name whose create failed
//     (A108) and a name posted cross-origin (A110) are on no surface, and no name is on any
//     surface of the writes' arms -- their 303s, 503s and 404 -- the process log included.
//
// THE ARMS (handler order, then the faults and ceilings):
//
//	A1 sign-in page · A2 unknown address · A3 wrong password (G1's control password) ·
//	A4 right password (D1) · A5 code page · A6 wrong code · A7 right code (D2) ·
//	A8 console · A9 junk session cookie · A10 sign-out · A11 enrollment page (D3, D4) ·
//	A99 the enrollment page again, for the same account -- a new key and a new QR code,
//	and A11's on none of its surfaces (D3, D4) ·
//	A12 passwords differ (D4, D5) · A13 weak password (D4, D5) · A14 wrong first code
//	(D4, D5) · A15 malformed link token · A16 enrollment completed (D2) · A17 the SAME
//	link again -- refused by the database, the ErrEnrollment branch with a real token ·
//	A18 cross-origin sign-in · A19 oversized form · A20 the lookup fails · A21 the session
//	check fails · A22 the sign-out fails · A23 the password step for A24 (D1) · A24 opening
//	the session fails · A25 completing the enrollment fails · A26 the flood ceiling ·
//	A27 the session budget · A28 credentials in the query · A29 a link token in the query ·
//	A30 the sign-out ceiling (3 000 cookie-bearing sign-outs, then the operator's) ·
//	OP-10's legal screen, on A20b's session: A31 legal page (D6) · A32 publication ·
//	A33 legal page after it (D6) · A34 a text with no visible character · A35 a document
//	that does not exist · A36 an oversized text · A37 the publication fails · A38 the
//	snapshot's refresh fails · A43 legal page, snapshot behind and its
//	refresh still fails (the warning, the heal's log line; D6) · A39 the version list
//	fails · A40 the publication's session is refused · A41 the version list's session is
//	refused · A42 a cross-origin publication · OP-11's tenant screens, on A20b's session:
//	A44 tenant list · A45 a search, a name term (D7) · A46 a search, an address term (D7) ·
//	A47 the search's next page (D7) · A48 a term over the bound · A49 a term with a control
//	character · A50 a page out of range · A51 the search fails · A52 the search's session
//	is refused · A53 a cross-origin search · A54 a term and a page in the query string of
//	the list · A55 a tenant overview · A56 an id no tenant has · A57 a malformed id ·
//	A58 the overview fails · A59 the overview's session is refused · OP-13's plaque
//	screen, on A20b's session: A60 a tenant's plaques · A61 an id no tenant has · A62 a
//	malformed id · A63 the read fails · A64 the read's session is refused · A65 a store
//	that answers for another tenant · OP-14's audit log, on A20b's session: A67 the audit
//	log · A68 the log filtered to a kind · A69 its next page · A70 a kind refused · A71 a
//	page out of range · A72 an oversized form · A73 the read fails · A74 the read's session
//	is refused · A75 a cross-origin filter · A76 a kind and a page in the query string ·
//	OP-12's billing screen, on A20b's session: A78 a tenant's billing · A79 its older page
//	· A80 a malformed id · A81 an id no tenant has · A82 a page out of range · A83 an
//	oversized form · A84 the read fails · A85 the read times out · A86 the read's session is
//	refused · A87 a cross-origin page · A88 a page in the query string · A89 a store that
//	answers for another tenant · OP-16's VAT screen, on A20b's session: A91 a tenant's VAT
//	number · A92 a re-check VIES answers · A93 a re-check VIES does not answer · A94 a number
//	VIES does not take · A95 the re-check's write fails (22023) · A96 the VAT read fails · A97 a
//	malformed id · A98 a cross-origin re-check · M11 API-1a's holdings, on A20b's session: A100 the
//	holdings · A101 a holding created · A102 the list after it, with its result · A103 a name
//	refused · A104 a business added · A105 a business id refused · A106 a business removed ·
//	A107 the list's read fails · A108 the create fails (22023) · A109 the add fails · A110 a
//	cross-origin create · A111 a malformed holding id · OP-15 C's suspension, on A20b's session:
//	A112 a suspension (an extra field posted) · A113 its reinstatement · A114 the box not ticked (a
//	value posted) · A115 a reason outside the set · A116 an oversized form · A117 the suspension
//	fails (22023) · A118 the reinstatement's session is refused · A119 a malformed id · A120 a
//	cross-origin suspension · A121 the reason and the box in the query string · and, on A30b's
//	session from its own address, A66 the read
//	budget (60 plaque reads, A66a, then the 61st), A77 the audit log and A90 the billing past
//	the same budget
//
// NOT CLAIMED, BY NAME: split or partial values; renderings not on the list (base32,
// %X, a case-folded value, ...); the QR code drawn in another form than the page's path
// (another path syntax, a rect per module, the module matrix printed by fmt); what
// operatorauth's own types print (its
// TestLeak_NoSecretOnAnyPrintingPath); the ingress's log, the browser's history and
// anything outside this process; arms not numbered here (a failing crypto/rand, a cookie
// setter refusing an empty value, a failing templ render other than the tenant refusal).
func TestLeak_NoOperatorCredentialOnASurfaceItWasNotMeantFor(t *testing.T) {
	var process, access bytes.Buffer
	plog, alog := debugCapture(&process), debugCapture(&access)
	kek, tokenKey := randBytes(t, 32), randBytes(t, 32)
	now := time.Unix(1_900_000_005, 0)
	store := &hashRecorder{fakeStore: newFakeStore()}
	auth, err := operatorauth.New(store, operatorauth.Config{
		TOTPKEK: operatorauth.NewKey(kek), TokenHMACKey: operatorauth.NewKey(tokenKey),
		Now: func() time.Time { return now }, Log: plog,
	})
	if err != nil {
		t.Fatal(err)
	}
	texts := newFakeTexts(store.fakeStore)
	vies := &fakeVIES{store: store.fakeStore}
	surface, err := operator.New(auth, store, store, store, store, store, store, store, store, noApps{}, noDeletions{}, testSecrets, vies, texts, nil, opHost, opBase, plog)
	if err != nil {
		t.Fatal(err)
	}
	h := httpx.NewRouter(&config.Config{OperatorHost: opHost, BaseURL: opBase}, alog, surface)

	// The account.
	const pass = "FAKEop8leakPASSPHRASEfake"
	id := uuid.New()
	email := "fake-op8-leak-" + id.String()[:8] + "@example.test"
	key := randBytes(t, 20)
	sealed, err := sun.Seal(kek, id[:], key)
	if err != nil {
		t.Fatal(err)
	}
	digest, err := bcrypt.GenerateFromPassword([]byte(pass), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	acc := db.OperatorAccount{ID: id, Digest: db.NewPasswordHash(string(digest)), Sealed: db.NewSealedSecret(sealed)}
	store.accounts[email], store.byID[id] = acc, acc
	pending := uuid.New()
	linkToken := base64.RawURLEncoding.EncodeToString(randBytes(t, 32))
	store.tokens[pending] = linkToken

	set := &leakSet{}
	// G1's control password: its %q, JSON, URL and HTML forms all differ from it.
	const special = "FAKE\"pass\\word <&> 'x'+=ü\tend"
	newPass, queryPass := "FAKEop8leakNEWpassphrase", "FAKEop8leakQUERYpassword"
	unknown := "fake-op8-nobody@example.test"
	junk := base64.RawURLEncoding.EncodeToString(randBytes(t, 32))
	queryToken := base64.RawURLEncoding.EncodeToString(randBytes(t, 32))
	set.add(gPassword, pass, special, newPass, queryPass)
	right, wrong := totpAt(key, now), wrongCodeAt(key, now)
	set.add(gCode, right, wrong)
	set.add(gCodeNear, totpAt(key, now.Add(-30*time.Second)), totpAt(key, now.Add(30*time.Second)))
	set.add(gSecret, string(key), base32.StdEncoding.EncodeToString(key))
	set.add(gLinkToken, linkToken, queryToken, "FAKEshortLinkToken")
	set.add(gLinkHash, operatorauth.EnrollmentTokenHash(linkToken))
	set.add(gSession, junk)
	set.add(gEnvelope, string(sealed))
	set.add(gDigest, string(digest))
	set.add(gEmail, email, unknown)
	set.add(gKeys, string(kek), string(tokenKey))
	// G16's members: the legal texts the arms post (with a control member whose %q, JSON,
	// URL and HTML forms differ from it) and an unknown slug. bigMark is the oversized
	// text's searched part (the 300 KiB filler around it is not a member: searching it
	// under ten renderings on every surface of every arm costs more than it measures).
	const (
		seedBody    = "FAKE seeded privacy text: \"quoted\" <b>bold</b> & 'single' end"
		pubBody     = "FAKE published terms text v1 -- ü ħ ż -- clause one."
		blankBody   = "\u200b\u2060\u3164\u2800 \r\n\ufeff\u180e"
		badSlug     = "privacy<script>FAKEslug"
		badSlugBody = "FAKE text posted under an unknown slug"
		bigMark     = "FAKEoversizedLEGALmark"
		failBody    = "FAKE text whose publication fails"
		refreshBody = "FAKE cookie notice whose refresh fails"
		refusedBody = "FAKE imprint whose session is refused"
		crossBody   = "FAKE text posted cross-origin"
	)
	bigBody := bigMark + strings.Repeat("x", 300<<10)
	set.add(gLegal, seedBody, pubBody, blankBody, badSlug, badSlugBody, bigMark, failBody, refreshBody, refusedBody, crossBody)
	// G17's members: the terms the tenant arms post (with a control member whose %q, JSON,
	// URL and HTML forms differ from it), each with its first eight and first four
	// characters. Every term opens with letters no other value of this test carries
	// (Maltese capitals and ż), so a prefix found was put there, and every 4-character
	// prefix is at least minNeedle bytes.
	var (
		textTerm    = "ĦŻĠĊ FAKE op11b \"term\" <b>&</b> 'q'"
		addrTerm    = "żżop11b-leak-" + id.String()[:8] + "@example.test"
		longTerm    = strings.Repeat("ŻQ", 128)
		ctrlTerm    = "ĦĦ-op11b\tcontrol"
		failTerm    = "ĠĠ-op11b fails"
		refusedTerm = "ĊĊ-op11b refused"
		crossTerm   = "ŻŻ-op11b cross"
		queryTerm   = "ĦĠ-op11b-in-the-query"
	)
	termAndPrefixes := func(term string) []string {
		r := []rune(term)
		return []string{term, string(r[:8]), string(r[:4])}
	}
	for _, term := range []string{textTerm, addrTerm, longTerm, ctrlTerm, failTerm, refusedTerm, crossTerm, queryTerm} {
		set.add(gTerm, termAndPrefixes(term)...)
	}
	const remote, remote2, remote3, remote4 = "198.51.100.23", "198.51.100.24", "198.51.100.25", "198.51.100.26"
	for _, a := range []string{remote, remote2, remote3, remote4} {
		set.add(gAddr, a, httpx.RateKey(netip.MustParseAddr(a)))
	}

	results := map[string]leakResult{}
	var order []string
	do := func(arm string, r req) *httptest.ResponseRecorder {
		t.Helper()
		process.Reset()
		access.Reset()
		var body io.Reader = strings.NewReader("")
		if r.form != nil {
			body = strings.NewReader(r.form.Encode())
		}
		hr := httptest.NewRequest(r.method, "http://"+opHost+r.path, body)
		hr.Host = opHost
		hr.RemoteAddr = remote + ":5000"
		if r.remote != "" {
			hr.RemoteAddr = r.remote + ":5000"
		}
		if r.form != nil {
			hr.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		if r.origin != "" {
			hr.Header.Set("Origin", r.origin)
		}
		for k, v := range r.header {
			hr.Header.Set(k, v)
		}
		for _, c := range r.cookies {
			hr.AddCookie(c)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, hr)
		if _, seen := results[arm]; !seen {
			order = append(order, arm)
		}
		results[arm] = leakResult{w: w, process: process.String(), access: access.String()}
		return w
	}
	post := func(arm, path string, form url.Values, cookies ...*http.Cookie) *httptest.ResponseRecorder {
		return do(arm, req{method: http.MethodPost, path: path, form: form, origin: opOrigin, cookies: cookies})
	}
	get := func(arm, path string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
		return do(arm, req{method: http.MethodGet, path: path, cookies: cookies, header: map[string]string{"Sec-Fetch-Site": "same-origin"}})
	}
	fail := func(method string, err error) {
		store.mu.Lock()
		if err == nil {
			delete(store.fail, method)
		} else {
			store.fail[method] = err
		}
		store.mu.Unlock()
	}
	// signIn signs the account in from addr (an address whose flood budget is not spent).
	signIn := func(arm, addr, codeAt string) *http.Cookie {
		t.Helper()
		w := do(arm+" (password)", req{method: http.MethodPost, path: "/operator/login", origin: opOrigin, remote: addr,
			form: url.Values{"email": {email}, "password": {pass}}})
		ch := cookie(w, operatorauth.ChallengeCookieName)
		if ch == nil {
			t.Fatalf("PREMISE: %s minted no challenge (%d)", arm, w.Code)
		}
		set.add(gChallenge, ch.Value)
		w = do(arm+" (code)", req{method: http.MethodPost, path: "/operator/login/totp", origin: opOrigin, remote: addr,
			form: url.Values{"code": {codeAt}}, cookies: []*http.Cookie{ch}})
		s := cookie(w, operatorauth.SessionCookieName)
		if s == nil {
			t.Fatalf("PREMISE: %s issued no session (%d)", arm, w.Code)
		}
		set.add(gSession, s.Value)
		return s
	}

	// THE ARMS. Harvest arithmetic in [brackets]: OperatorByEmail (E), auth rows (R),
	// opens (O), touches (T), closes (C), completes (P).
	get("A1 sign-in page", "/operator/login")
	post("A2 unknown address", "/operator/login", url.Values{"email": {unknown}, "password": {pass}})   // [E1 R1]
	post("A3 wrong password", "/operator/login", url.Values{"email": {email}, "password": {special}})   // [E2 R2]
	w := post("A4 right password", "/operator/login", url.Values{"email": {email}, "password": {pass}}) // [E3]
	ch := cookie(w, operatorauth.ChallengeCookieName)
	if ch == nil {
		t.Fatal("PREMISE: A4 minted no challenge")
	}
	set.add(gChallenge, ch.Value)
	get("A5 code page", "/operator/login/totp", ch)
	post("A6 wrong code", "/operator/login/totp", url.Values{"code": {wrong}}, ch)     // [R3: totp_failed]
	w = post("A7 right code", "/operator/login/totp", url.Values{"code": {right}}, ch) // [O1]
	sess := cookie(w, operatorauth.SessionCookieName)
	if sess == nil {
		t.Fatal("PREMISE: A7 issued no session")
	}
	set.add(gSession, sess.Value)
	get("A8 console", "/operator", sess)                                                                        // [T1]
	get("A9 junk session cookie", "/operator", &http.Cookie{Name: operatorauth.SessionCookieName, Value: junk}) // [T2]
	post("A10 sign-out", "/operator/logout", url.Values{}, sess)                                                // [C1]
	// enrollPageValues reads an enrollment page's designed egress -- its key as printed and
	// unspaced, its blob and its QR code's path -- and adds them to the searched members.
	enrollPageValues := func(arm string, w *httptest.ResponseRecorder) (printed, pk string, rawPK []byte, blob, qrPath string) {
		t.Helper()
		pageKey := regexp.MustCompile(`<p class="op-key">([A-Z2-7 ]+)</p>`).FindStringSubmatch(w.Body.String())
		pageBlob := regexp.MustCompile(`name="blob" value="([^"]+)"`).FindStringSubmatch(w.Body.String())
		pageQR := regexp.MustCompile(`<path d="(M[0-9 Mhvz-]+)" fill="#152219">`).FindStringSubmatch(w.Body.String())
		if pageKey == nil || pageBlob == nil || pageQR == nil {
			t.Fatalf("PREMISE: %s's page carries no key, blob or QR code", arm)
		}
		pk = strings.ReplaceAll(pageKey[1], " ", "")
		rawPK, err := base32.StdEncoding.DecodeString(pk)
		if err != nil {
			t.Fatal(err)
		}
		blob = html.UnescapeString(pageBlob[1])
		set.add(gSecret, pk, pageKey[1], string(rawPK))
		set.add(gBlob, blob)
		set.add(gQR, pageQR[1])
		return pageKey[1], pk, rawPK, blob, pageQR[1]
	}
	w = get("A11 enrollment page", "/operator/enroll?id="+pending.String())
	printedPK, pk, rawPK, blob, qrPath := enrollPageValues("A11", w)
	// A99: the same link opened again. The page is new: its own key, blob and QR code
	// (D3, D4 on A99), and A11's on none of its surfaces -- the code is drawn per page,
	// not kept.
	w = get("A99 the enrollment page again", "/operator/enroll?id="+pending.String())
	printedPK99, pk99, _, blob99, qrPath99 := enrollPageValues("A99", w)
	if pk99 == pk || qrPath99 == qrPath {
		t.Fatal("PREMISE: A99's page repeats A11's key or QR code -- the arm is not a second page")
	}
	pageCode := totpAt(rawPK, now)
	set.add(gCode, pageCode, wrongCodeAt(rawPK, now))
	enroll := func(token, p1, p2, code string) url.Values {
		return url.Values{"id": {pending.String()}, "token": {token}, "blob": {blob}, "password": {p1}, "password_again": {p2}, "code": {code}}
	}
	post("A12 passwords differ", "/operator/enroll", enroll(linkToken, newPass, newPass+"x", pageCode))
	post("A13 weak password", "/operator/enroll", enroll(linkToken, "short", "short", pageCode))
	post("A14 wrong first code", "/operator/enroll", enroll(linkToken, newPass, newPass, wrongCodeAt(rawPK, now))) // [R4]
	post("A15 malformed link token", "/operator/enroll", enroll("FAKEshortLinkToken", newPass, newPass, pageCode)) // [R5]
	w = post("A16 enrollment completed", "/operator/enroll", enroll(linkToken, newPass, newPass, pageCode))        // [P1]
	enrolled := cookie(w, operatorauth.SessionCookieName)
	if enrolled == nil {
		t.Fatalf("PREMISE: A16 issued no session (%d)", w.Code)
	}
	set.add(gSession, enrolled.Value)
	w = post("A17 the same link again", "/operator/enroll", enroll(linkToken, newPass, newPass, pageCode)) // [P2 R6]
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "This setup link does not work") {
		t.Fatalf("PREMISE: A17 is not the ErrEnrollment branch (%d)", w.Code)
	}
	do("A18 cross-origin sign-in", req{method: http.MethodPost, path: "/operator/login", form: url.Values{"email": {email}, "password": {pass}},
		origin: "https://taptime.mt", header: map[string]string{"Sec-Fetch-Site": "same-site"}})
	post("A19 oversized form", "/operator/login", url.Values{"email": {email}, "password": {pass + strings.Repeat("p", 20<<10)}})
	fail("OperatorByEmail", errFakeDB)
	post("A20 the lookup fails", "/operator/login", url.Values{"email": {email}, "password": {pass}}) // [E4]
	fail("OperatorByEmail", nil)
	live := signIn("A20b sign-in for A21-A22", remote, right) // [E5 O2]
	fail("TouchOperatorSession", errFakeDB)
	get("A21 the session check fails", "/operator", live) // [T3]
	fail("TouchOperatorSession", nil)
	fail("CloseOperatorSession", errFakeDB)
	post("A22 the sign-out fails", "/operator/logout", url.Values{}, live) // [C2]
	fail("CloseOperatorSession", nil)
	w = post("A23 password step for A24", "/operator/login", url.Values{"email": {email}, "password": {pass}}) // [E6]
	ch2 := cookie(w, operatorauth.ChallengeCookieName)
	set.add(gChallenge, ch2.Value)
	fail("OpenOperatorSession", errFakeDB)
	post("A24 opening the session fails", "/operator/login/totp", url.Values{"code": {totpAt(key, now.Add(30*time.Second))}}, ch2) // [O3]
	fail("OpenOperatorSession", nil)
	fail("CompleteOperatorEnrollment", errFakeDB)
	post("A25 completing the enrollment fails", "/operator/enroll", enroll(linkToken, newPass, newPass, pageCode)) // [P3]
	fail("CompleteOperatorEnrollment", nil)
	// OP-10's legal screen on A20b's session ([T] a touch; [L] LegalVersions; [Q]
	// PublishLegal).
	texts.put("privacy", seedBody)
	legalForm := func(slug, body string) url.Values { return url.Values{"slug": {slug}, "body": {body}} }
	get("A31 legal page", "/operator/legal", live)                                    // [T L1]
	w = post("A32 publication", "/operator/legal", legalForm("terms", pubBody), live) // [T Q1]
	if w.Code != http.StatusSeeOther || texts.refreshCount() != 1 {
		t.Fatalf("PREMISE: A32 = %d with %d refresh(es), want a publication and its refresh", w.Code, texts.refreshCount())
	}
	get("A33 legal page after the publication", "/operator/legal", live)                                 // [T L2]
	post("A34 a text with no visible character", "/operator/legal", legalForm("terms", blankBody), live) // [T]
	post("A35 a document that does not exist", "/operator/legal", legalForm(badSlug, badSlugBody), live) // [T]
	post("A36 an oversized text", "/operator/legal", legalForm("terms", bigBody), live)                  // [T]
	fail("PublishLegal", errFakeDB)
	post("A37 the publication fails", "/operator/legal", legalForm("terms", failBody), live) // [T Q2]
	fail("PublishLegal", nil)
	texts.mu.Lock()
	texts.fail = errFakeDB
	texts.mu.Unlock()
	post("A38 the refresh fails", "/operator/legal", legalForm("cookies", refreshBody), live) // [T Q3]
	w = get("A43 legal page, snapshot behind", "/operator/legal", live)                       // [T L5]
	if !strings.Contains(w.Body.String(), "The public page is behind") ||
		!strings.Contains(results["A43 legal page, snapshot behind"].process, "could not refresh it") {
		t.Fatal("PREMISE: A43 did not render the warning and log the heal's failure -- the arm is not the branch it names")
	}
	texts.mu.Lock()
	texts.fail = nil
	texts.mu.Unlock()
	fail("LegalVersions", errFakeDB)
	get("A39 the version list fails", "/operator/legal", live) // [T L3]
	fail("LegalVersions", nil)
	fail("PublishLegal", db.ErrOperatorRefused)
	post("A40 the publication's session is refused", "/operator/legal", legalForm("imprint", refusedBody), live) // [T Q4]
	fail("PublishLegal", nil)
	fail("LegalVersions", db.ErrOperatorRefused)
	get("A41 the version list's session is refused", "/operator/legal", live) // [T L4]
	fail("LegalVersions", nil)
	do("A42 a cross-origin publication", req{method: http.MethodPost, path: "/operator/legal", form: legalForm("terms", crossBody),
		origin: "https://taptime.mt", header: map[string]string{"Sec-Fetch-Site": "same-site"}, cookies: []*http.Cookie{live}})
	for arm, want := range map[string]int{
		"A31 legal page": 200, "A33 legal page after the publication": 200, "A34 a text with no visible character": 400,
		"A35 a document that does not exist": 400, "A36 an oversized text": 413, "A37 the publication fails": 503,
		"A38 the refresh fails": 303, "A39 the version list fails": 503, "A40 the publication's session is refused": 303,
		"A41 the version list's session is refused": 303, "A42 a cross-origin publication": 403,
	} {
		if got := results[arm].w.Code; got != want {
			t.Fatalf("PREMISE: %s = %d, want %d -- the arm is not the branch it names", arm, got, want)
		}
	}
	// OP-11's tenant screens on A20b's session ([T] a touch; [N] TenantList; [D]
	// TenantDetail). The fake holds two tenants and one overview.
	leakTenant := uuid.New()
	store.mu.Lock()
	store.tenants = []db.TenantSummary{
		{ID: leakTenant, Name: "FAKE Leak Tenant Ltd", CreatedAt: time.Date(2026, 9, 1, 8, 0, 0, 0, time.UTC), Plan: "founding"},
		{ID: uuid.New(), Name: "FAKE Other Tenant Ltd", CreatedAt: time.Date(2026, 8, 1, 8, 0, 0, 0, time.UTC), Plan: "standard"},
	}
	store.overviews[leakTenant] = db.TenantOverview{ID: leakTenant, Name: "FAKE Leak Tenant Ltd", Plan: "founding",
		BusinessType: "restaurant", CreatedAt: time.Date(2026, 9, 1, 8, 0, 0, 0, time.UTC), Locations: 3, ActiveEmployees: 12}
	store.mu.Unlock()
	search := func(term, page string) url.Values { return url.Values{"q": {term}, "page": {page}} }
	get("A44 tenant list", "/operator/tenants", live)                                            // [T N1]
	post("A45 a search, a name term", "/operator/tenants", search(textTerm, ""), live)           // [T N2]
	post("A46 a search, an address term", "/operator/tenants", search(addrTerm, "1"), live)      // [T N3]
	post("A47 the search's next page", "/operator/tenants", search(textTerm, "2"), live)         // [T N4]
	post("A48 a term over the bound", "/operator/tenants", search(longTerm, ""), live)           // [T]
	post("A49 a term with a control character", "/operator/tenants", search(ctrlTerm, ""), live) // [T]
	post("A50 a page out of range", "/operator/tenants", search(textTerm, "1001"), live)         // [T]
	fail("TenantList", errFakeDB)
	post("A51 the search fails", "/operator/tenants", search(failTerm, ""), live) // [T N5]
	fail("TenantList", db.ErrOperatorRefused)
	post("A52 the search's session is refused", "/operator/tenants", search(refusedTerm, ""), live) // [T N6]
	fail("TenantList", nil)
	do("A53 a cross-origin search", req{method: http.MethodPost, path: "/operator/tenants", form: search(crossTerm, ""),
		origin: "https://taptime.mt", header: map[string]string{"Sec-Fetch-Site": "same-site"}, cookies: []*http.Cookie{live}})
	get("A54 a term in the query string", "/operator/tenants?q="+url.QueryEscape(queryTerm)+"&page=2", live) // [T N7]
	get("A55 a tenant overview", "/operator/tenants/"+leakTenant.String(), live)                             // [T D1]
	get("A56 an id no tenant has", "/operator/tenants/"+uuid.NewString(), live)                              // [T D2]
	get("A57 a malformed id", "/operator/tenants/"+strings.ReplaceAll(leakTenant.String(), "-", ""), live)   // [T]
	fail("TenantDetail", errFakeDB)
	get("A58 the overview fails", "/operator/tenants/"+leakTenant.String(), live) // [T D3]
	fail("TenantDetail", db.ErrOperatorRefused)
	get("A59 the overview's session is refused", "/operator/tenants/"+leakTenant.String(), live) // [T D4]
	fail("TenantDetail", nil)
	for arm, want := range map[string]int{
		"A44 tenant list": 200, "A45 a search, a name term": 200, "A46 a search, an address term": 200,
		"A47 the search's next page": 200, "A48 a term over the bound": 400, "A49 a term with a control character": 400,
		"A50 a page out of range": 400, "A51 the search fails": 503, "A52 the search's session is refused": 303,
		"A53 a cross-origin search": 403, "A54 a term in the query string": 200, "A55 a tenant overview": 200,
		"A56 an id no tenant has": 404, "A57 a malformed id": 404, "A58 the overview fails": 503,
		"A59 the overview's session is refused": 303,
	} {
		if got := results[arm].w.Code; got != want {
			t.Fatalf("PREMISE: %s = %d, want %d -- the arm is not the branch it names", arm, got, want)
		}
	}
	if !strings.Contains(results["A51 the search fails"].process, "the tenant list could not be read") ||
		!strings.Contains(results["A58 the overview fails"].process, "overview could not be read") ||
		!strings.Contains(results["A55 a tenant overview"].w.Body.String(), "FAKE Leak Tenant Ltd") {
		t.Fatal("PREMISE: A51/A58 wrote no fault line, or A55 is not the tenant's overview -- the arms are not the branches they name")
	}
	// OP-13's plaque screen on A20b's session ([T] a touch; [P] TenantPlaques). The leak
	// tenant holds three plaques; a second inventory answers for another tenant.
	at := time.Date(2026, 9, 2, 8, 0, 0, 0, time.UTC)
	loc, locName, succ := uuid.New(), "FAKE Leak Door", "04A1B2C3D4E5F7"
	otherAnswer := uuid.New()
	store.mu.Lock()
	store.inventories[leakTenant] = fakeInventory{name: "FAKE Leak Tenant Ltd", plaques: []fakePlaque{
		{TenantPlaque: db.TenantPlaque{UID: "04A1B2C3D4E5F6", Status: "unassigned", EncodedAt: &at, CreatedAt: at}},
		{TenantPlaque: db.TenantPlaque{UID: succ, Status: "active", LocationID: &loc, LocationName: &locName, EncodedAt: &at,
			CreatedAt: at, LastCtr: 7}},
		{TenantPlaque: db.TenantPlaque{UID: "04A1B2C3D4E5F8", Status: "retired", LocationID: &loc, LocationName: &locName,
			CreatedAt: at, RetiredAt: &at, ReplacedBy: &succ, LastCtr: 3}},
	}}
	store.inventories[otherAnswer] = fakeInventory{name: "FAKE Someone Else Ltd", asTenant: uuid.New()}
	store.mu.Unlock()
	plaques := func(id string) string { return "/operator/tenants/" + id + "/plaques" }
	get("A60 a tenant's plaques", plaques(leakTenant.String()), live)                          // [T P1]
	get("A61 an id no tenant has", plaques(uuid.NewString()), live)                            // [T P2]
	get("A62 a malformed id", plaques(strings.ReplaceAll(leakTenant.String(), "-", "")), live) // [T]
	fail("TenantPlaques", errFakeDB)
	get("A63 the read fails", plaques(leakTenant.String()), live) // [T P3]
	fail("TenantPlaques", db.ErrOperatorRefused)
	get("A64 the read's session is refused", plaques(leakTenant.String()), live) // [T P4]
	fail("TenantPlaques", nil)
	get("A65 a store that answers for another tenant", plaques(otherAnswer.String()), live) // [T P5]
	for arm, want := range map[string]int{
		"A60 a tenant's plaques": 200, "A61 an id no tenant has": 404, "A62 a malformed id": 404, "A63 the read fails": 503,
		"A64 the read's session is refused": 303, "A65 a store that answers for another tenant": 503,
	} {
		if got := results[arm].w.Code; got != want {
			t.Fatalf("PREMISE: %s = %d, want %d -- the arm is not the branch it names", arm, got, want)
		}
	}
	if !strings.Contains(results["A60 a tenant's plaques"].w.Body.String(), "04A1B2C3D4E5F8") ||
		!strings.Contains(results["A63 the read fails"].process, "plaques could not be read") ||
		!strings.Contains(results["A65 a store that answers for another tenant"].process, "plaques could not be read") {
		t.Fatal("PREMISE: A60 is not the inventory, or A63/A65 wrote no fault line -- the arms are not the branches they name")
	}
	// OP-14's audit log on A20b's session ([T] a touch; [U] OperatorAudit). The fake's log
	// holds rows naming the leak tenant, the account and a session, under the views' own.
	auditAt := time.Date(2026, 9, 3, 8, 0, 0, 0, time.UTC)
	leakSession, leakName, leakTenantName := uuid.New(), "FAKE Leak Operator", "FAKE Leak Tenant Ltd"
	store.mu.Lock()
	store.audit = append(store.audit,
		db.OperatorAuditEntry{ID: uuid.New(), At: auditAt, Kind: "read", SessionID: &leakSession, ActorID: &id, ActorName: &leakName,
			TargetTenantID: &leakTenant, TargetTenantName: &leakTenantName, Scope: ptr("tenant_plaques"), DetailRecognised: true},
		db.OperatorAuditEntry{ID: uuid.New(), At: auditAt, Kind: "read", SessionID: &leakSession, ActorID: &id, ActorName: &leakName,
			Scope: ptr("tenants"), PageNumber: ptr(int32(1)), PageSize: ptr(int32(50)), SearchClass: ptr("address"), DetailRecognised: true},
		db.OperatorAuditEntry{ID: uuid.New(), At: auditAt, Kind: "login_failed", TargetAdminID: &id, TargetAdminName: &leakName,
			DetailRecognised: true},
		db.OperatorAuditEntry{ID: uuid.New(), At: auditAt, Kind: "read", SessionID: &leakSession, ActorID: &id, ActorName: &leakName,
			DetailRecognised: false},
	)
	store.mu.Unlock()
	auditForm := func(kind, page string) url.Values { return url.Values{"kind": {kind}, "page": {page}} }
	get("A67 the audit log", "/operator/audit", live)                                                        // [T U1]
	post("A68 the audit log filtered to a kind", "/operator/audit", auditForm("login", ""), live)            // [T U2]
	post("A69 the audit log's next page", "/operator/audit", auditForm("", "2"), live)                       // [T U3]
	post("A70 a kind refused", "/operator/audit", auditForm("zz_no_such_kind", ""), live)                    // [T]
	post("A71 an audit page out of range", "/operator/audit", auditForm("", "1001"), live)                   // [T]
	post("A72 an oversized audit form", "/operator/audit", auditForm(strings.Repeat("k", 20<<10), ""), live) // [T]
	fail("OperatorAudit", errFakeDB)
	post("A73 the audit read fails", "/operator/audit", auditForm("read", ""), live) // [T U4]
	fail("OperatorAudit", db.ErrOperatorRefused)
	get("A74 the audit read's session is refused", "/operator/audit", live) // [T U5]
	fail("OperatorAudit", nil)
	do("A75 a cross-origin audit filter", req{method: http.MethodPost, path: "/operator/audit", form: auditForm("login", ""),
		origin: "https://taptime.mt", header: map[string]string{"Sec-Fetch-Site": "same-site"}, cookies: []*http.Cookie{live}})
	get("A76 a kind and a page in the audit log's query string", "/operator/audit?kind=login&page=3", live) // [T U6]
	for arm, want := range map[string]int{
		"A67 the audit log": 200, "A68 the audit log filtered to a kind": 200, "A69 the audit log's next page": 200,
		"A70 a kind refused": 400, "A71 an audit page out of range": 400, "A72 an oversized audit form": 413,
		"A73 the audit read fails": 503, "A74 the audit read's session is refused": 303, "A75 a cross-origin audit filter": 403,
		"A76 a kind and a page in the audit log's query string": 200,
	} {
		if got := results[arm].w.Code; got != want {
			t.Fatalf("PREMISE: %s = %d, want %d -- the arm is not the branch it names", arm, got, want)
		}
	}
	if !strings.Contains(results["A67 the audit log"].w.Body.String(), leakTenantName) ||
		!strings.Contains(results["A67 the audit log"].w.Body.String(), "Detail not shown") ||
		!strings.Contains(results["A73 the audit read fails"].process, "the audit log could not be read") {
		t.Fatal("PREMISE: A67 is not the log's page, or A73 wrote no fault line -- the arms are not the branches they name")
	}
	// OP-12's billing screen on A20b's session ([T] a touch; [B] TenantBilling). The leak
	// tenant holds two pages of months of every state; a second tenant's read answers for
	// another tenant.
	billingOther := uuid.New()
	store.mu.Lock()
	store.billing[leakTenant] = fakeBilling{name: "FAKE Leak Tenant Ltd", months: append(billingPageOfEveryState(2026, time.October),
		billingBeforeSignupMonths(2025, time.October, 12)...)}
	store.billing[billingOther] = fakeBilling{name: "FAKE Someone Else Ltd", months: billingPageOfEveryState(2026, time.October),
		asTenant: uuid.New()}
	store.mu.Unlock()
	billing := "/operator/tenants/" + leakTenant.String() + "/billing"
	get("A78 a tenant's billing", billing, live)                                                                              // [T B1]
	post("A79 the billing's older page", billing, url.Values{"page": {"2"}}, live)                                            // [T B2]
	get("A80 a malformed billing id", "/operator/tenants/"+strings.ReplaceAll(leakTenant.String(), "-", "")+"/billing", live) // [T]
	get("A81 the billing of an id no tenant has", "/operator/tenants/"+uuid.NewString()+"/billing", live)                     // [T B3]
	post("A82 a billing page out of range", billing, url.Values{"page": {"6"}}, live)                                         // [T]
	post("A83 an oversized billing form", billing, url.Values{"page": {strings.Repeat("9", 20<<10)}}, live)                   // [T]
	fail("TenantBilling", errFakeDB)
	get("A84 the billing read fails", billing, live) // [T B4]
	fail("TenantBilling", errFakeBillingTimeout)
	post("A85 the billing read times out", billing, url.Values{"page": {"2"}}, live) // [T B5]
	fail("TenantBilling", db.ErrOperatorRefused)
	get("A86 the billing read's session is refused", billing, live) // [T B6]
	fail("TenantBilling", nil)
	do("A87 a cross-origin billing page", req{method: http.MethodPost, path: billing, form: url.Values{"page": {"2"}},
		origin: "https://taptime.mt", header: map[string]string{"Sec-Fetch-Site": "same-site"}, cookies: []*http.Cookie{live}})
	get("A88 a page in the billing's query string", billing+"?page=2", live)                                                  // [T B7]
	get("A89 a store that answers for another tenant's billing", "/operator/tenants/"+billingOther.String()+"/billing", live) // [T B8]
	for arm, want := range map[string]int{
		"A78 a tenant's billing": 200, "A79 the billing's older page": 200, "A80 a malformed billing id": 404,
		"A81 the billing of an id no tenant has": 404, "A82 a billing page out of range": 400, "A83 an oversized billing form": 413,
		"A84 the billing read fails": 503, "A85 the billing read times out": 503, "A86 the billing read's session is refused": 303,
		"A87 a cross-origin billing page": 403, "A88 a page in the billing's query string": 200,
		"A89 a store that answers for another tenant's billing": 503,
	} {
		if got := results[arm].w.Code; got != want {
			t.Fatalf("PREMISE: %s = %d, want %d -- the arm is not the branch it names", arm, got, want)
		}
	}
	if !strings.Contains(results["A78 a tenant's billing"].w.Body.String(), "Ended, not closed by the business") ||
		!strings.Contains(results["A79 the billing's older page"].w.Body.String(), "Before sign-up") ||
		!strings.Contains(results["A85 the billing read times out"].process, "SQLSTATE 57014") ||
		!strings.Contains(results["A89 a store that answers for another tenant's billing"].process, "billing could not be read") {
		t.Fatal("PREMISE: A78/A79 are not the months, or A85/A89 wrote no fault line -- the arms are not the branches they name")
	}
	// OP-16's VAT screen on A20b's session ([T] a touch; [V] TenantVAT; [W] RecordTenantVATCheck).
	// The leak tenant's number is IE-shaped (its longest run of digits is five, so no six-digit
	// code needle can sit inside it -- minNeedle's comment); a second tenant's number is not in a
	// format VIES takes. G18's members are both numbers.
	vatOdd := uuid.New()
	const vatNumber, vatOddNumber = "IE9F23456K", "IE1234"
	set.add(gVAT, vatNumber, vatOddNumber)
	store.mu.Lock()
	store.vats[leakTenant] = fakeVAT{name: "FAKE Leak Tenant Ltd", number: vatNumber}
	store.vats[vatOdd] = fakeVAT{name: "FAKE Odd Number Ltd", number: vatOddNumber}
	store.mu.Unlock()
	vat := "/operator/tenants/" + leakTenant.String() + "/vat"
	get("A91 a tenant's VAT number", vat, live) // [T V1]
	vies.set(operator.VATAnswerValid)
	post("A92 a re-check VIES answers", vat, url.Values{}, live) // [T V2 W1]
	vies.set(operator.VATAnswerUnknown)
	post("A93 a re-check VIES does not answer", vat, url.Values{}, live)                                     // [T V3]
	post("A94 a number VIES does not take", "/operator/tenants/"+vatOdd.String()+"/vat", url.Values{}, live) // [T V4]
	vies.set(operator.VATAnswerInvalid)
	fail("RecordTenantVATCheck", errFakeVATUnbound)
	post("A95 the re-check's write fails", vat, url.Values{}, live) // [T V5 W2]
	fail("RecordTenantVATCheck", nil)
	fail("TenantVAT", errFakeDB)
	get("A96 the VAT read fails", vat, live) // [T V6]
	fail("TenantVAT", nil)
	get("A97 a malformed VAT id", "/operator/tenants/"+strings.ReplaceAll(leakTenant.String(), "-", "")+"/vat", live) // [T]
	do("A98 a cross-origin re-check", req{method: http.MethodPost, path: vat, form: url.Values{},
		origin: "https://taptime.mt", header: map[string]string{"Sec-Fetch-Site": "same-site"}, cookies: []*http.Cookie{live}})
	for arm, want := range map[string]int{
		"A91 a tenant's VAT number": 200, "A92 a re-check VIES answers": 303, "A93 a re-check VIES does not answer": 503,
		"A94 a number VIES does not take": 422, "A95 the re-check's write fails": 503, "A96 the VAT read fails": 503,
		"A97 a malformed VAT id": 404, "A98 a cross-origin re-check": 403,
	} {
		if got := results[arm].w.Code; got != want {
			t.Fatalf("PREMISE: %s = %d, want %d -- the arm is not the branch it names", arm, got, want)
		}
	}
	if !strings.Contains(results["A93 a re-check VIES does not answer"].process, "VIES did not answer") ||
		!strings.Contains(results["A95 the re-check's write fails"].process, "SQLSTATE 22023") ||
		!strings.Contains(results["A96 the VAT read fails"].process, "VAT number could not be read") {
		t.Fatal("PREMISE: A93/A95/A96 wrote no line of their own -- the arms are not the branches they name")
	}
	// M11 API-1a's holdings on A20b's session ([T] a touch; [H] Holdings; [K] CreateHolding; [M]
	// AddHoldingMember; [X] RemoveHoldingMember). The fake holds one holding with the leak tenant
	// in it; G20's members are the names the arms seed and post.
	const (
		seededHolding  = "ĦŻ FAKE Leak Holding \"seed\" <b>&</b>"
		createdHolding = "ĠĠ FAKE Leak Holding created"
		refusedHolding = "ĊĊ FAKE Leak Holding\trefused"
		failHolding    = "ŻĦ FAKE Leak Holding fails"
		crossHolding   = "ĦĊ FAKE Leak Holding cross"
	)
	set.add(gHolding, seededHolding, createdHolding, refusedHolding, failHolding, crossHolding)
	leakHolding := uuid.New()
	store.mu.Lock()
	store.holdingTenants[leakTenant] = fakeHoldingTenant{name: "FAKE Leak Tenant Ltd", timezone: "Europe/Malta"}
	store.holdings = append(store.holdings, fakeHolding{id: leakHolding, name: seededHolding,
		createdAt: time.Date(2026, 9, 4, 8, 0, 0, 0, time.UTC)})
	store.mu.Unlock()
	holdingMembers := "/operator/holdings/" + leakHolding.String() + "/members"
	get("A100 the holdings", "/operator/holdings", live)                                                  // [T H1]
	w = post("A101 a holding created", "/operator/holdings", url.Values{"name": {createdHolding}}, live)  // [T K1]
	get("A102 the list after the create", w.Result().Header.Get("Location"), live)                        // [T H2]
	post("A103 a holding name refused", "/operator/holdings", url.Values{"name": {refusedHolding}}, live) // [T H3]
	post("A104 a business added", holdingMembers, url.Values{"tenant_id": {leakTenant.String()}}, live)   // [T M1]
	post("A105 a business id refused", holdingMembers, url.Values{"tenant_id": {"FAKE-not-an-id"}}, live) // [T H4]
	post("A106 a business removed", holdingMembers+"/"+leakTenant.String()+"/remove", url.Values{}, live) // [T X1]
	fail("Holdings", errFakeDB)
	get("A107 the holdings' read fails", "/operator/holdings", live) // [T H5]
	fail("Holdings", nil)
	fail("CreateHolding", errFakeHoldingRefused)
	post("A108 the create fails", "/operator/holdings", url.Values{"name": {failHolding}}, live) // [T K2]
	fail("CreateHolding", nil)
	fail("AddHoldingMember", errFakeHoldingRefused)
	post("A109 the add fails", holdingMembers, url.Values{"tenant_id": {leakTenant.String()}}, live) // [T M2]
	fail("AddHoldingMember", nil)
	do("A110 a cross-origin create", req{method: http.MethodPost, path: "/operator/holdings", form: url.Values{"name": {crossHolding}},
		origin: "https://taptime.mt", header: map[string]string{"Sec-Fetch-Site": "same-site"}, cookies: []*http.Cookie{live}})
	post("A111 a malformed holding id", "/operator/holdings/FAKE/members", url.Values{"tenant_id": {leakTenant.String()}}, live) // [T]
	for arm, want := range map[string]int{
		"A100 the holdings": 200, "A101 a holding created": 303, "A102 the list after the create": 200,
		"A103 a holding name refused": 422, "A104 a business added": 303, "A105 a business id refused": 422,
		"A106 a business removed": 303, "A107 the holdings' read fails": 503, "A108 the create fails": 503,
		"A109 the add fails": 503, "A110 a cross-origin create": 403, "A111 a malformed holding id": 404,
	} {
		if got := results[arm].w.Code; got != want {
			t.Fatalf("PREMISE: %s = %d, want %d -- the arm is not the branch it names", arm, got, want)
		}
	}
	if !strings.Contains(results["A102 the list after the create"].w.Body.String(), "Created.") ||
		!strings.Contains(results["A107 the holdings' read fails"].process, "the holdings could not be read") ||
		!strings.Contains(results["A108 the create fails"].process, "SQLSTATE 22023") ||
		!strings.Contains(results["A109 the add fails"].process, "was not confirmed") ||
		!strings.Contains(results["A104 a business added"].process, "asked to add a business") {
		t.Fatal("PREMISE: A102 is not the result page, or A104/A107/A108/A109 wrote no line of their own -- the arms are not the branches they name")
	}
	// OP-15 C's suspension on A20b's session ([T] a touch; [S] SuspendTenant; [I] ReinstateTenant),
	// on the leak tenant's overview (A55's). G21's members are the values the arms post that the
	// writes must refuse or ignore; none is a reason of the closed set.
	const (
		susExtra   = "FAKEop15cLEAKextraFIELD"
		susConfirm = "FAKEop15cLEAKconfirm"
		susReason  = "FAKEop15cLEAKreason"
		susBigMark = "FAKEop15cLEAKoversized"
	)
	set.add(gSuspension, susExtra, susConfirm, susReason, susBigMark)
	suspend := "/operator/tenants/" + leakTenant.String() + "/suspend"
	reinstate := "/operator/tenants/" + leakTenant.String() + "/reinstate"
	susForm := func(reason, confirm string) url.Values {
		return url.Values{"reason": {reason}, "confirm": {confirm}, "note": {susExtra}}
	}
	post("A112 a suspension", suspend, susForm("non_payment", "yes"), live)                                          // [T S1]
	post("A113 its reinstatement", reinstate, url.Values{"confirm": {"yes"}, "note": {susExtra}}, live)              // [T I1]
	post("A114 the box not ticked", suspend, susForm("non_payment", susConfirm), live)                               // [T]
	post("A115 a reason outside the set", suspend, susForm(susReason, "yes"), live)                                  // [T]
	post("A116 an oversized suspension form", suspend, susForm(susBigMark+strings.Repeat("x", 20<<10), "yes"), live) // [T]
	fail("SuspendTenant", errFakeSuspendRefused)
	post("A117 the suspension fails", suspend, susForm("security_hold", "yes"), live) // [T S2]
	fail("SuspendTenant", nil)
	fail("ReinstateTenant", db.ErrOperatorRefused)
	post("A118 the reinstatement's session is refused", reinstate, url.Values{"confirm": {"yes"}}, live) // [T I2]
	fail("ReinstateTenant", nil)
	post("A119 a malformed suspension id", "/operator/tenants/"+strings.ReplaceAll(leakTenant.String(), "-", "")+"/suspend",
		susForm("non_payment", "yes"), live) // [T]
	do("A120 a cross-origin suspension", req{method: http.MethodPost, path: suspend, form: susForm("non_payment", "yes"),
		origin: "https://taptime.mt", header: map[string]string{"Sec-Fetch-Site": "same-site"}, cookies: []*http.Cookie{live}})
	post("A121 the reason and the box in the query string", suspend+"?reason=non_payment&confirm=yes&note="+susExtra,
		url.Values{}, live) // [T]
	for arm, want := range map[string]int{
		"A112 a suspension": 303, "A113 its reinstatement": 303, "A114 the box not ticked": 400, "A115 a reason outside the set": 400,
		"A116 an oversized suspension form": 413, "A117 the suspension fails": 503, "A118 the reinstatement's session is refused": 303,
		"A119 a malformed suspension id": 404, "A120 a cross-origin suspension": 403, "A121 the reason and the box in the query string": 400,
	} {
		if got := results[arm].w.Code; got != want {
			t.Fatalf("PREMISE: %s = %d, want %d -- the arm is not the branch it names", arm, got, want)
		}
	}
	if !strings.Contains(results["A112 a suspension"].process, "operator suspended a tenant") ||
		!strings.Contains(results["A117 the suspension fails"].process, "SQLSTATE 22023") {
		t.Fatal("PREMISE: A112/A117 wrote no line of their own -- the arms are not the branches they name")
	}
	do("A28 credentials in the query", req{method: http.MethodPost, // [E8 R7]: the empty body's empty address
		path: "/operator/login?email=" + url.QueryEscape(email) + "&password=" + url.QueryEscape(queryPass), form: url.Values{}, origin: opOrigin})
	get("A29 a link token in the query", "/operator/enroll?id="+pending.String()+"&token="+queryToken)
	for i := 0; i < 301; i++ {
		get("A26 flood ceiling", "/operator/login")
	}
	if results["A26 flood ceiling"].w.Code != http.StatusTooManyRequests {
		t.Fatalf("PREMISE: A26 was not throttled (%d)", results["A26 flood ceiling"].w.Code)
	}
	live2 := signIn("A26b sign-in for A27", remote2, totpAt(key, now.Add(-30*time.Second))) // [E7 O4]
	for i := 0; i < 101; i++ {                                                              // [T: 101]
		do("A27 session budget", req{method: http.MethodGet, path: "/operator", cookies: []*http.Cookie{live2}, remote: remote2,
			header: map[string]string{"Sec-Fetch-Site": "same-origin"}})
	}
	if results["A27 session budget"].w.Code != http.StatusTooManyRequests ||
		!strings.Contains(results["A27 session budget"].process, "operator session budget reached") {
		t.Fatalf("PREMISE: A27 was not refused by the session budget (%d)", results["A27 session budget"].w.Code)
	}
	// A30: 3 000 cookie-bearing sign-outs from a third address spend its ceiling [C3..C3002 =
	// 3000] -- and, metered, its flood budget, so the operator signs in from a fourth; then
	// the operator's own sign-out from the third address is the ceiling's 429, which clears
	// the cookie and makes no CloseOperatorSession call (harvestWant: A30 is refused first).
	for i := 0; i < 3000; i++ {
		do("A30a sign-out ceiling, spent", req{method: http.MethodPost, path: "/operator/logout", form: url.Values{}, origin: opOrigin,
			remote: remote3, cookies: []*http.Cookie{{Name: operatorauth.SessionCookieName, Value: junk}}})
	}
	live3 := signIn("A30b sign-in for A30", remote4, totpAt(key, now.Add(30*time.Second))) // [E9 O5]
	w = do("A30 the sign-out ceiling", req{method: http.MethodPost, path: "/operator/logout", form: url.Values{}, origin: opOrigin,
		remote: remote3, cookies: []*http.Cookie{live3}})
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("PREMISE: A30 was not refused by the sign-out ceiling (%d)", w.Code)
	}
	// A66: the read budget (OP-13). A30b's session is still live in the store (A30's 429
	// refused the sign-out before CloseOperatorSession); from its own address it spends its
	// 60 reads on the leak tenant's plaques [T: 60, P: 60], and the 61st is refused by the
	// read budget [T: 1] -- its page and its WARN line are searched like every arm's.
	for i := 0; i < 60; i++ {
		do("A66a read budget, spent", req{method: http.MethodGet, path: "/operator/tenants/" + leakTenant.String() + "/plaques",
			cookies: []*http.Cookie{live3}, remote: remote4, header: map[string]string{"Sec-Fetch-Site": "same-origin"}})
		if results["A66a read budget, spent"].w.Code != http.StatusOK {
			t.Fatalf("PREMISE: A66a's read %d = %d", i+1, results["A66a read budget, spent"].w.Code)
		}
	}
	do("A66 the read budget", req{method: http.MethodGet, path: "/operator/tenants/" + leakTenant.String() + "/plaques",
		cookies: []*http.Cookie{live3}, remote: remote4, header: map[string]string{"Sec-Fetch-Site": "same-origin"}})
	if results["A66 the read budget"].w.Code != http.StatusTooManyRequests ||
		!strings.Contains(results["A66 the read budget"].process, "operator read budget reached") {
		t.Fatalf("PREMISE: A66 was not refused by the read budget (%d)", results["A66 the read budget"].w.Code)
	}
	// A77: the audit log past the same session's read budget (OP-14) [T: 1] -- the budget is
	// the session's, whichever screen spent it; the window's WARN was A66's.
	do("A77 the audit log past the read budget", req{method: http.MethodGet, path: "/operator/audit",
		cookies: []*http.Cookie{live3}, remote: remote4, header: map[string]string{"Sec-Fetch-Site": "same-origin"}})
	if results["A77 the audit log past the read budget"].w.Code != http.StatusTooManyRequests {
		t.Fatalf("PREMISE: A77 was not refused by the read budget (%d)", results["A77 the audit log past the read budget"].w.Code)
	}
	// A90: a tenant's billing past the same session's read budget (OP-12) [T: 1].
	do("A90 the billing past the read budget", req{method: http.MethodGet, path: billing,
		cookies: []*http.Cookie{live3}, remote: remote4, header: map[string]string{"Sec-Fetch-Site": "same-origin"}})
	if results["A90 the billing past the read budget"].w.Code != http.StatusTooManyRequests {
		t.Fatalf("PREMISE: A90 was not refused by the read budget (%d)", results["A90 the billing past the read budget"].w.Code)
	}
	// The harvest, searched.
	store.hmu.Lock()
	for _, v := range store.got["OperatorByEmail"] {
		set.add(gEmail, v[0])
	}
	for _, v := range store.got["RecordOperatorAuthEvent"] {
		set.add(gEmail, v[0])
	}
	for _, m := range []string{"OpenOperatorSession", "TouchOperatorSession", "CloseOperatorSession"} {
		for _, v := range store.got[m] {
			set.add(gSessionHash, v[0])
		}
	}
	for _, v := range store.got["CompleteOperatorEnrollment"] {
		set.add(gLinkToken, v[0])
		set.add(gDigest, v[1])
		set.add(gEnvelope, v[2])
		set.add(gSessionHash, v[3])
	}
	for _, v := range store.got["LegalVersions"] {
		set.add(gSessionHash, v[0])
	}
	for _, v := range store.got["PublishLegal"] {
		set.add(gSessionHash, v[0])
		set.add(gLegal, v[1])
	}
	for _, v := range store.got["TenantList"] {
		set.add(gSessionHash, v[0])
		set.add(gTerm, v[1])
	}
	for _, v := range store.got["TenantDetail"] {
		set.add(gSessionHash, v[0])
	}
	for _, v := range store.got["TenantPlaques"] {
		set.add(gSessionHash, v[0])
	}
	for _, v := range store.got["OperatorAudit"] {
		set.add(gSessionHash, v[0])
	}
	for _, v := range store.got["TenantBilling"] {
		set.add(gSessionHash, v[0])
	}
	for _, v := range store.got["TenantVAT"] {
		set.add(gSessionHash, v[0])
	}
	for _, v := range store.got["RecordTenantVATCheck"] {
		set.add(gSessionHash, v[0])
		set.add(gVAT, v[1])
	}
	for _, m := range []string{"Holdings", "AddHoldingMember", "RemoveHoldingMember"} {
		for _, v := range store.got[m] {
			set.add(gSessionHash, v[0])
		}
	}
	for _, v := range store.got["CreateHolding"] {
		set.add(gSessionHash, v[0])
		set.add(gHolding, v[1])
	}
	for _, m := range []string{"SuspendTenant", "ReinstateTenant"} {
		for _, v := range store.got[m] {
			set.add(gSessionHash, v[0])
		}
	}
	// THE HARVEST PIN: count and arity, method by method.
	for m, want := range harvestWant {
		calls := store.got[m]
		if len(calls) != want.calls {
			t.Errorf("harvest: %s was called %d time(s), the arms make %d", m, len(calls), want.calls)
		}
		for i, c := range calls {
			if len(c) != want.arity {
				t.Errorf("harvest: %s call %d recorded %d value(s), want %d", m, i, len(c), want.arity)
			}
		}
	}
	if len(store.got) != len(harvestWant) {
		t.Errorf("harvest: %d method(s) recorded, %d pinned", len(store.got), len(harvestWant))
	}
	store.hmu.Unlock()

	// THE CLOSED CRITERION.
	if len(neverLog) != neverLogItems {
		t.Errorf("the never-log table has %d item(s); it is a pinned literal of %d", len(neverLog), neverLogItems)
	}
	for _, it := range neverLog {
		for _, g := range it.groups {
			if !set.inGroup(g) {
				t.Errorf("never-log item %q: group %q has no member", it.item, g)
			}
		}
	}
	for _, g := range []string{gAddr, gLegal, gTerm, gVAT, gHolding, gSuspension} {
		if !set.inGroup(g) {
			t.Errorf("group %q has no member", g)
		}
	}

	// THE DESIGNED EGRESS, positively.
	allowed := map[string]map[string][]string{ // arm -> surface -> values allowed there
		"A4 right password":                    {"S4 response headers": {ch.Value}},
		"A7 right code":                        {"S4 response headers": {sess.Value}},
		"A11 enrollment page":                  {"S3 response body": {pk, printedPK, blob, qrPath}},
		"A99 the enrollment page again":        {"S3 response body": {pk99, printedPK99, blob99, qrPath99}},
		"A12 passwords differ":                 {"S3 response body": {blob, linkToken}},
		"A13 weak password":                    {"S3 response body": {blob, linkToken}},
		"A14 wrong first code":                 {"S3 response body": {blob, linkToken}},
		"A16 enrollment completed":             {"S4 response headers": {enrolled.Value}},
		"A23 password step for A24":            {"S4 response headers": {ch2.Value}},
		"A31 legal page":                       {"S3 response body": {seedBody}},
		"A33 legal page after the publication": {"S3 response body": {seedBody, pubBody}},
		"A43 legal page, snapshot behind":      {"S3 response body": {seedBody, pubBody}},
		"A45 a search, a name term":            {"S3 response body": termAndPrefixes(textTerm)},
		"A46 a search, an address term":        {"S3 response body": termAndPrefixes(addrTerm)},
		"A47 the search's next page":           {"S3 response body": termAndPrefixes(textTerm)},
		"A91 a tenant's VAT number":            {"S3 response body": {vatNumber}},
		"A93 a re-check VIES does not answer":  {"S3 response body": {vatNumber}},
		"A94 a number VIES does not take":      {"S3 response body": {vatOddNumber}},
		"A100 the holdings":                    {"S3 response body": {seededHolding}},
		"A102 the list after the create":       {"S3 response body": {seededHolding, createdHolding}},
		"A103 a holding name refused":          {"S3 response body": {seededHolding, createdHolding}},
		"A105 a business id refused":           {"S3 response body": {seededHolding, createdHolding}},
	}
	for arm := range results {
		if strings.HasSuffix(arm, " (password)") {
			c := cookie(results[arm].w, operatorauth.ChallengeCookieName)
			allowed[arm] = map[string][]string{"S4 response headers": {c.Value}}
		}
		if strings.HasSuffix(arm, " (code)") {
			c := cookie(results[arm].w, operatorauth.SessionCookieName)
			allowed[arm] = map[string][]string{"S4 response headers": {c.Value}}
		}
	}
	for arm, bySurface := range allowed {
		res, ok := results[arm]
		if !ok {
			t.Fatalf("PREMISE: designed egress for an arm that did not run: %s", arm)
		}
		for surf, vals := range bySurface {
			var text string
			for _, s := range leakSurfaces {
				if s.name == surf {
					text = s.text(res)
				}
			}
			for _, v := range vals {
				if !strings.Contains(text, v) && !strings.Contains(text, html.EscapeString(v)) {
					t.Errorf("DESIGNED EGRESS: %s's value is not on %s (length %d)", arm, surf, len(v))
				}
			}
		}
	}

	// THE SEARCH.
	for _, arm := range order {
		for _, hit := range set.scanArm(results[arm]) {
			if containsValue(allowed[arm][hit.surface], hit.value) {
				continue
			}
			t.Errorf("%s: a %s member (%s, length %d) is on %s", arm, hit.group, hit.rendering, len(hit.value), hit.surface)
		}
	}

	// POSITIVE CONTROL -- RENDERINGS.
	builders := leakBuilders(t)
	if len(builders) != len(renderings) {
		t.Fatalf("POSITIVE CONTROL: %d builder(s) for %d rendering(s)", len(builders), len(renderings))
	}
	for _, r := range renderings {
		build, ok := builders[r.name]
		if !ok {
			t.Fatalf("POSITIVE CONTROL: rendering %q has no builder", r.name)
		}
		differs := 0
		for _, m := range set.members {
			n := r.fn(m.value)
			if len(n) < minNeedle {
				t.Errorf("POSITIVE CONTROL: %s gives a %s member no searched needle (%d bytes)", r.name, m.group, len(n))
				continue
			}
			if !strings.Contains(build(m.value), n) {
				t.Errorf("POSITIVE CONTROL: %s's needle for a %s member is not in its builder's text", r.name, m.group)
			}
			if n != m.value {
				differs++
			}
		}
		if r.name != "R1 raw" && differs == 0 {
			t.Errorf("POSITIVE CONTROL: no member's %s differs from its raw value -- a rendering reduced to the raw value would pass", r.name)
		}
	}
	// POSITIVE CONTROL -- SURFACES: a canary on one surface at a time is found there.
	canary := set.members[0]
	wantSurfaces := []string{"S1 process log", "S2 access log", "S3 response body", "S4 response headers"}
	if len(leakSurfaces) != len(wantSurfaces) {
		t.Fatalf("POSITIVE CONTROL: %d surface(s) scanned, %d pinned", len(leakSurfaces), len(wantSurfaces))
	}
	for _, surf := range wantSurfaces {
		res := leakResult{w: httptest.NewRecorder()}
		switch surf {
		case "S1 process log":
			res.process = "x " + canary.value + " y"
		case "S2 access log":
			res.access = "x " + canary.value + " y"
		case "S3 response body":
			res.w.Body.WriteString("x " + canary.value + " y")
		case "S4 response headers":
			res.w.Header().Set("X-Canary", canary.value)
			res.w.WriteHeader(http.StatusOK) // the snapshot S4 reads is taken here
		}
		found := false
		for _, hit := range set.scanArm(res) {
			if hit.surface == surf && hit.value == canary.value {
				found = true
			}
		}
		if !found {
			t.Errorf("POSITIVE CONTROL: a canary on %s is not found by the scan", surf)
		}
	}
	// And every surface carried text in some real arm.
	carried := map[string]bool{}
	for _, r := range results {
		for _, s := range leakSurfaces {
			if s.text(r) != "" {
				carried[s.name] = true
			}
		}
	}
	for _, s := range wantSurfaces {
		if !carried[s] {
			t.Errorf("PREMISE: no arm put any text on %s", s)
		}
	}
}

func containsValue(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// TestLeak_ANumericMemberIsNotFoundInTheClockOrAnID pins the scan's one carve-out, both ways.
// A member whose needle is all digits -- a six-digit TOTP code, or its hex form -- is searched
// with the process's own digit runs masked (machineDigits): the clock's timestamps (the JSON
// handler prints nanoseconds, nine digits, so a code sat inside one now and then and the
// contract went red on a leak that was not one), canonical UUIDs (the arms' random ids) and
// the QR path's fill colour. The same code written by the product -- in a message, in an
// attribute, in either handler's shape, right next to the masked digits -- is still found.
func TestLeak_ANumericMemberIsNotFoundInTheClockOrAnID(t *testing.T) {
	const code = "123456"
	set := &leakSet{}
	set.add(gCode, code)
	at := time.Date(2026, 10, 21, 16, 5, 51, 123456789, time.UTC)
	const id = "9b095f4f-4132-486d-bf9b-a12345678bcd"
	stamp := func(l *slog.Logger) {
		t.Helper()
		if err := l.Handler().Handle(context.Background(), slog.NewRecord(at, slog.LevelInfo, "http.request", 0)); err != nil {
			t.Fatal(err)
		}
	}

	// The clock: a record stamped 16:05:51.123456789, through the contract's own capture.
	var b bytes.Buffer
	stamp(debugCapture(&b))
	if !strings.Contains(b.String(), `"time":"2026-10-21T16:05:51.123456789Z"`) {
		t.Fatalf("PREMISE: the JSON handler did not print the record's nanoseconds:\n%s", b.String())
	}
	quiet := map[string]string{
		"the clock":  b.String(),
		"an id":      `holding_id=` + id + ` session_id="` + id + `"`,
		"a QR fill":  `<path d="M0 0h1z" fill="#123456">`,
		"the offset": `at=2026-10-21T16:05:51.123456+12:34`,
	}
	for name, text := range quiet {
		if got := set.hits(text); len(got) != 0 {
			t.Errorf("%s: the code is reported inside the process's own digits: %+v", name, got)
		}
	}

	// The product's leaks, each in a capture that also holds the clock's digits.
	leaks := map[string]func(l *slog.Logger){
		"message":           func(l *slog.Logger) { l.Info("code " + code + " refused") },
		"attribute":         func(l *slog.Logger) { l.Info("refused", "code", code) },
		"bytes attribute":   func(l *slog.Logger) { l.Debug("refused", "b", []byte(code)) },
		"digits around it":  func(l *slog.Logger) { l.Info("refused", "n", "9"+code+"9") },
		"hex form":          func(l *slog.Logger) { l.Info("refused", "x", fmt.Sprintf("%x", code)) },
		"after a timestamp": func(l *slog.Logger) { l.Info(at.Format(time.RFC3339Nano) + code) },
		"after an id":       func(l *slog.Logger) { l.Info(id + code) },
		"as a time attr":    func(l *slog.Logger) { l.Info("refused", "time", code) },
	}
	for name, leak := range leaks {
		var lb bytes.Buffer
		l := debugCapture(&lb)
		stamp(l)
		leak(l)
		if len(set.hits(lb.String())) == 0 {
			t.Errorf("%s: a code the product wrote is not found", name)
		}
	}
}
