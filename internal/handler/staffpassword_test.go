package handler

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/mail"
)

// staffpassword_test.go -- the staff app password's HTTP surface (M16-51) over a fake service and a fake
// relay: [H51-b] one answer in the band, [H51-e] the page's GET, [H51-h] the form's refusals, and the
// POST's three outcomes. No address, password or token is printed by these tests.

const staffTestBase = "https://taptime.example"

// fakeStaffService is adminauth.StaffPasswords' slice: links for the known address, recorded calls.
type fakeStaffService struct {
	mu        sync.Mutex
	known     string
	grant     adminauth.StaffLinkGrant
	requests  int
	sets      int
	withdrawn int
	setErr    error
	refusal   *adminauth.StaffLinkRefusal
	set       adminauth.StaffPasswordSet
}

func (f *fakeStaffService) RequestLinks(_ context.Context, email string, admit adminauth.StaffLinkAdmit) (adminauth.StaffLinkRequest, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests++
	if email != f.known {
		return adminauth.StaffLinkRequest{}, nil
	}
	settle, ok := admit()
	if !ok {
		return adminauth.StaffLinkRequest{Skipped: []adminauth.StaffLinkSkip{{Reason: adminauth.StaffLinkSkipProcess}}}, nil
	}
	settle(true)
	return adminauth.StaffLinkRequest{Grants: []adminauth.StaffLinkGrant{f.grant}}, nil
}

func (f *fakeStaffService) Withdraw(context.Context, adminauth.StaffLinkGrant) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.withdrawn++
	return nil
}

func (f *fakeStaffService) SetPassword(_ context.Context, _ adminauth.StaffPasswordToken, _ string) (adminauth.StaffPasswordSet, *adminauth.StaffLinkRefusal, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sets++
	return f.set, f.refusal, f.setErr
}

func (f *fakeStaffService) counts() (requests, sets, withdrawn int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.requests, f.sets, f.withdrawn
}

// fakeLinkRelay records the messages handed to it.
type fakeLinkRelay struct {
	mu   sync.Mutex
	sent []mail.Message
}

func (r *fakeLinkRelay) Send(_ context.Context, m mail.Message) (mail.Receipt, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sent = append(r.sent, m)
	return mail.Receipt{MessageID: "fake"}, nil
}

func (r *fakeLinkRelay) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.sent)
}

// fakePersonNotices records the notices submitted.
type fakePersonNotices struct {
	mu      sync.Mutex
	notices []PersonNotice
}

func (f *fakePersonNotices) Submit(_ context.Context, n PersonNotice) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.notices = append(f.notices, n)
}

// staffToken draws a well-shaped link value (64 base64url characters).
func staffToken(t *testing.T) string {
	t.Helper()
	b := make([]byte, 48)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

type staffHarness struct {
	s       *StaffPasswords
	svc     *fakeStaffService
	relay   *fakeLinkRelay
	notices *fakePersonNotices
	trail   *fakeAudit
	router  chi.Router
}

func newStaffHarness(t *testing.T) *staffHarness {
	t.Helper()
	svc := &fakeStaffService{known: "maria@example.test"}
	svc.grant = adminauth.StaffLinkGrant{
		LinkID: uuid.New(), TenantID: uuid.New(), EmployeeID: uuid.New(), Token: adminauth.ParseStaffPasswordToken(staffToken(t)),
		Recipient: "maria@example.test", ExpiresAt: time.Now().Add(time.Hour),
	}
	relay, notices, trail := &fakeLinkRelay{}, &fakePersonNotices{}, &fakeAudit{}
	cfg := &config.Config{Env: config.EnvDev, BaseURL: staffTestBase}
	s, err := NewStaffPasswords(svc, StaffLinkMailer{send: relay}, notices, trail, cfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := s.Drain(ctx); err != nil {
			t.Errorf("drain: %v", err)
		}
	})
	r := chi.NewRouter()
	s.Mount(r)
	r.Post(AppPasswordRequestPath, s.PasswordRequest)
	return &staffHarness{s: s, svc: svc, relay: relay, notices: notices, trail: trail, router: r}
}

func (h *staffHarness) request(t *testing.T, ip, body string) (*httptest.ResponseRecorder, time.Duration) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, AppPasswordRequestPath, strings.NewReader(body))
	req.RemoteAddr = ip + ":40000"
	rec := httptest.NewRecorder()
	began := time.Now()
	h.router.ServeHTTP(rec, req)
	return rec, time.Since(began)
}

// TestStaffPasswordRequest_H51b_OneAnswerInTheBand is [H51-b]: an address that has a link to send and one
// that has none get the same status, headers and (empty) body, each no earlier than the band's floor; the
// known one's link goes to the relay off the request, the unknown one sends nothing. The source bucket's
// sixth request in ten minutes is 429 rate_limited with Retry-After -- before the address is read.
func TestStaffPasswordRequest_H51b_OneAnswerInTheBand(t *testing.T) {
	h := newStaffHarness(t)
	known, tookKnown := h.request(t, "198.51.100.10", `{"email":"maria@example.test"}`)
	unknown, tookUnknown := h.request(t, "198.51.100.11", `{"email":"nobody@example.test"}`)
	for name, c := range map[string]struct {
		rec  *httptest.ResponseRecorder
		took time.Duration
	}{"known": {known, tookKnown}, "unknown": {unknown, tookUnknown}} {
		if c.rec.Code != http.StatusAccepted || c.rec.Body.Len() != 0 {
			t.Errorf("%s address: %d %q, want 202 and no body", name, c.rec.Code, c.rec.Body.String())
		}
		if c.took < staffRequestFloor {
			t.Errorf("%s address answered in %v, under the band's floor %v", name, c.took, staffRequestFloor)
		}
		if c.took > staffRequestFloor+time.Second {
			t.Errorf("%s address answered in %v: the send is on the request", name, c.took)
		}
	}
	if known.Header().Get("Cache-Control") != unknown.Header().Get("Cache-Control") ||
		known.Header().Get("Content-Type") != unknown.Header().Get("Content-Type") || len(known.Header()) != len(unknown.Header()) {
		t.Errorf("the two answers' headers differ: %v vs %v", known.Header(), unknown.Header())
	}
	deadline := time.Now().Add(5 * time.Second)
	for h.relay.count() < 1 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n := h.relay.count(); n != 1 {
		t.Fatalf("%d e-mail(s) sent for one known and one unknown address, want 1", n)
	}
	m := h.relay.sent[0]
	if m.To != "maria@example.test" || m.Ref != h.svc.grant.LinkID.String() || !strings.Contains(m.Text, staffTestBase+adminauth.StaffPasswordPath+"?t=") {
		t.Errorf("the link e-mail is not addressed and linked as minted")
	}
	// The source bucket: four more from one address are 202, the next is 429.
	for i := 0; i < staffRequestShortLimit-1; i++ {
		if rec, _ := h.request(t, "198.51.100.12", `{"email":"nobody@example.test"}`); rec.Code != http.StatusAccepted {
			t.Fatalf("request %d from one address: %d", i+1, rec.Code)
		}
	}
	if rec, _ := h.request(t, "198.51.100.12", `{"email":"nobody@example.test"}`); rec.Code != http.StatusAccepted {
		t.Fatalf("the fifth request from one address: %d", rec.Code)
	}
	limited, took := h.request(t, "198.51.100.12", `{"email":"maria@example.test"}`)
	if limited.Code != http.StatusTooManyRequests || !strings.Contains(limited.Body.String(), `"rate_limited"`) || limited.Header().Get("Retry-After") == "" {
		t.Fatalf("the sixth request: %d %q Retry-After %q, want 429 rate_limited with Retry-After", limited.Code, limited.Body.String(), limited.Header().Get("Retry-After"))
	}
	if took >= staffRequestFloor {
		t.Errorf("the 429 waited %v: the bucket answers before the band", took)
	}
	if bad, _ := h.request(t, "198.51.100.13", `{"email":`); bad.Code != http.StatusBadRequest {
		t.Errorf("an unreadable body: %d, want 400", bad.Code)
	}
}

// pageRequest runs one request against the page with the cookie jar's value, if any.
func (h *staffHarness) page(t *testing.T, method, target, cookie string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req := httptest.NewRequest(method, target, body)
	req.RemoteAddr = "203.0.113.5:40000"
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", staffTestBase)
	}
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: staffPasswordCookieName, Value: cookie})
	}
	rec := httptest.NewRecorder()
	h.router.ServeHTTP(rec, req)
	return rec
}

// TestStaffPasswordPage_H51e_TheGETSpendsNothing is [H51-e]: GET with the token answers 303 to the bare
// address -- the Location carries no token -- puts the token in an HttpOnly cookie on the page's path,
// and calls the service not at all; every answer carries Referrer-Policy: no-referrer; the form the
// cookie opens carries no token in its body; the bare page without a cookie says how to get a link.
func TestStaffPasswordPage_H51e_TheGETSpendsNothing(t *testing.T) {
	h := newStaffHarness(t)
	tok := staffToken(t)
	first := h.page(t, http.MethodGet, adminauth.StaffPasswordPath+"?t="+tok, "", nil)
	if first.Code != http.StatusSeeOther || first.Header().Get("Location") != adminauth.StaffPasswordPath {
		t.Fatalf("GET with the token: %d Location %q, want 303 to the bare page", first.Code, first.Header().Get("Location"))
	}
	if strings.Contains(first.Header().Get("Location"), tok) {
		t.Fatal("the Location carries the token")
	}
	var cookie *http.Cookie
	for _, c := range first.Result().Cookies() {
		if c.Name == staffPasswordCookieName {
			cookie = c
		}
	}
	if cookie == nil || !cookie.HttpOnly || cookie.Path != adminauth.StaffPasswordPath || !strings.HasSuffix(cookie.Value, "."+tok) {
		t.Fatalf("the link cookie is not HttpOnly on %s carrying the token: %+v", adminauth.StaffPasswordPath, cookie)
	}
	form := h.page(t, http.MethodGet, adminauth.StaffPasswordPath, cookie.Value, nil)
	bare := h.page(t, http.MethodGet, adminauth.StaffPasswordPath, "", nil)
	for name, rec := range map[string]*httptest.ResponseRecorder{"redirect": first, "form": form, "bare": bare} {
		if rec.Header().Get("Referrer-Policy") != "no-referrer" {
			t.Errorf("%s: Referrer-Policy %q, want no-referrer", name, rec.Header().Get("Referrer-Policy"))
		}
		if strings.Contains(rec.Body.String(), tok) {
			t.Errorf("%s: the body carries the token", name)
		}
	}
	if form.Code != http.StatusOK || !strings.Contains(form.Body.String(), `name="password_confirm"`) {
		t.Errorf("the form: %d", form.Code)
	}
	if bare.Code != http.StatusOK || !strings.Contains(bare.Body.String(), "Open the link from your email") {
		t.Errorf("the bare page: %d", bare.Code)
	}
	if strings.Contains(bare.Body.String(), "/pricing") || strings.Contains(bare.Body.String(), "/admin/login") {
		t.Error("the page draws a road to the site or the panel: it must draw the app's shell")
	}
	if requests, sets, _ := h.svc.counts(); requests != 0 || sets != 0 {
		t.Fatalf("the GETs reached the service: %d requests, %d sets", requests, sets)
	}
	for _, junk := range []string{"a.b", strings.Repeat("x", 201), "a;b"} {
		if rec := h.page(t, http.MethodGet, adminauth.StaffPasswordPath+"?t="+url.QueryEscape(junk), "", nil); rec.Code != http.StatusBadRequest || len(rec.Result().Cookies()) != 0 {
			t.Errorf("GET with a value no cookie may carry: %d, %d cookie(s)", rec.Code, len(rec.Result().Cookies()))
		}
	}
}

// TestStaffPasswordPage_H51h_TheFormRefusesBeforeAnything is [H51-h] on the page: a short password, a
// 73-byte one and a listed one are refused with 422, both boxes empty, and the service is not called.
func TestStaffPasswordPage_H51h_TheFormRefusesBeforeAnything(t *testing.T) {
	h := newStaffHarness(t)
	cookie := "csrf-value." + staffToken(t)
	for name, pw := range map[string]string{
		"short": "Kq7!xZp", "73 bytes": strings.Repeat("ab", 36) + "c", "listed": "password123",
		"not the same": "",
	} {
		confirm := pw
		if name == "not the same" {
			pw, confirm = "copper kettle shelf", "copper kettle shelves"
		}
		rec := h.page(t, http.MethodPost, adminauth.StaffPasswordPath, cookie, url.Values{"csrf": {"csrf-value"}, "password": {pw}, "password_confirm": {confirm}})
		if rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s: %d, want 422", name, rec.Code)
		}
		if strings.Contains(rec.Body.String(), `value="`+pw) && pw != "" {
			t.Errorf("%s: the refused password is in the body", name)
		}
	}
	if _, sets, _ := h.svc.counts(); sets != 0 {
		t.Fatalf("a refused form reached the service %d time(s)", sets)
	}
}

// TestStaffPasswordPage_SubmitOutcomes: a usable link sets the password -- the done page, the cookie
// cleared, one staff.password.set row and one "password set" notice; an unusable one answers the one
// page and writes the refusal's row; a busy gate answers 503 with Retry-After. A cross-origin POST and a
// wrong synchronizer token never reach the service.
func TestStaffPasswordPage_SubmitOutcomes(t *testing.T) {
	good := url.Values{"csrf": {"csrf-value"}, "password": {"copper kettle shelf"}, "password_confirm": {"copper kettle shelf"}}
	t.Run("set", func(t *testing.T) {
		h := newStaffHarness(t)
		h.svc.set = adminauth.StaffPasswordSet{TenantID: uuid.New(), EmployeeID: uuid.New(), LinkID: uuid.New(), CancelledInvites: 1}
		rec := h.page(t, http.MethodPost, adminauth.StaffPasswordPath, "csrf-value."+staffToken(t), good)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Your password is set") {
			t.Fatalf("a usable link: %d", rec.Code)
		}
		if !h.trail.has(ActionStaffPasswordSet) || len(h.notices.notices) != 1 || h.notices.notices[0].Kind != personNoticePasswordSet ||
			h.notices.notices[0].EmployeeID != h.svc.set.EmployeeID {
			t.Fatalf("rows %v, notices %v", h.trail.actions(), h.notices.notices)
		}
		cleared := false
		for _, c := range rec.Result().Cookies() {
			cleared = cleared || (c.Name == staffPasswordCookieName && c.MaxAge < 0)
		}
		if !cleared {
			t.Fatal("the link cookie was not cleared")
		}
	})
	t.Run("unusable", func(t *testing.T) {
		h := newStaffHarness(t)
		h.svc.setErr = adminauth.ErrStaffLinkUnusable
		h.svc.refusal = &adminauth.StaffLinkRefusal{TenantID: uuid.New(), EmployeeID: uuid.New(), LinkID: uuid.New(), Reason: adminauth.StaffLinkRefusedAddress}
		rec := h.page(t, http.MethodPost, adminauth.StaffPasswordPath, "csrf-value."+staffToken(t), good)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "That link no longer works") || !h.trail.has(ActionStaffPasswordRefused) {
			t.Fatalf("an unusable link: %d, rows %v", rec.Code, h.trail.actions())
		}
		if len(h.notices.notices) != 0 {
			t.Fatal("an unusable link sent a notice")
		}
	})
	t.Run("busy", func(t *testing.T) {
		h := newStaffHarness(t)
		h.svc.setErr = adminauth.ErrBusy
		rec := h.page(t, http.MethodPost, adminauth.StaffPasswordPath, "csrf-value."+staffToken(t), good)
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "60" {
			t.Fatalf("a busy gate: %d Retry-After %q", rec.Code, rec.Header().Get("Retry-After"))
		}
	})
	t.Run("cross-origin and wrong token", func(t *testing.T) {
		h := newStaffHarness(t)
		req := httptest.NewRequest(http.MethodPost, adminauth.StaffPasswordPath, bytes.NewBufferString(good.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", "https://evil.example")
		req.AddCookie(&http.Cookie{Name: staffPasswordCookieName, Value: "csrf-value." + staffToken(t)})
		rec := httptest.NewRecorder()
		h.router.ServeHTTP(rec, req)
		wrong := url.Values{"csrf": {"other"}, "password": good["password"], "password_confirm": good["password_confirm"]}
		rec2 := h.page(t, http.MethodPost, adminauth.StaffPasswordPath, "csrf-value."+staffToken(t), wrong)
		if rec.Code != http.StatusBadRequest || rec2.Code != http.StatusBadRequest {
			t.Fatalf("cross-origin %d, wrong token %d; want 400 and 400", rec.Code, rec2.Code)
		}
		if _, sets, _ := h.svc.counts(); sets != 0 {
			t.Fatal("a refused POST reached the service")
		}
	})
}

// TestStaffPasswordPage_ThePathIsTheLinksPath: the page's route and cookie path are the path adminauth
// builds every link on.
func TestStaffPasswordPage_ThePathIsTheLinksPath(t *testing.T) {
	if staffPasswordPagePath != adminauth.StaffPasswordPath {
		t.Fatalf("the page is mounted at %q and links are built on %q", staffPasswordPagePath, adminauth.StaffPasswordPath)
	}
}

// TestStaffPasswordRequest_AFullOutboxWithdrawsTheLink: a link the outbox will not take is withdrawn at
// once (so the person may ask again) and recorded undelivered; nothing is sent.
func TestStaffPasswordRequest_AFullOutboxWithdrawsTheLink(t *testing.T) {
	h := newStaffHarness(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := h.s.outbox.drain(ctx); err != nil {
		t.Fatal(err)
	}
	if rec, _ := h.request(t, "198.51.100.20", `{"email":"maria@example.test"}`); rec.Code != http.StatusAccepted {
		t.Fatalf("%d", rec.Code)
	}
	if _, _, withdrawn := h.svc.counts(); withdrawn != 1 || !h.trail.has(ActionStaffPasswordLinkUndelivered) || h.relay.count() != 0 {
		t.Fatalf("withdrawn %d, rows %v, sent %d", withdrawn, h.trail.actions(), h.relay.count())
	}
}
