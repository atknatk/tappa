package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/invite"
	"github.com/atknatk/tappa/internal/store"
)

// appsignin_test.go -- POST /app/v1/signin over fakes (M16-52, ADR 0051 §2.4.1): the wire contract
// (200 / 401 / 429 / 503 / 400), the budgets ([H52-h]: forty at once from one source reach at most ten
// comparisons), the full gate ([H52-i]), the person's hourly invitations ([H52-l]) and the failure's
// trail. No address, password or code is printed by these tests.

// fakeSigninService answers Signin with res (or err), counting the calls that reached it.
type fakeSigninService struct {
	res   adminauth.StaffSignin
	err   error
	calls atomic.Int32
	hold  time.Duration
}

func (f *fakeSigninService) Signin(context.Context, string, string) (adminauth.StaffSignin, error) {
	f.calls.Add(1)
	if f.hold > 0 {
		time.Sleep(f.hold)
	}
	return f.res, f.err
}

func (f *fakeSigninService) IssueGate(adminauth.StaffSigninMatch) func(context.Context, *store.Queries) error {
	return func(context.Context, *store.Queries) error { return nil }
}

// fakeSigninIssuer delivers a well-shaped code through the channel it is given, unless err is set.
type fakeSigninIssuer struct {
	mu     sync.Mutex
	err    error
	params []invite.IssueParams
}

func (f *fakeSigninIssuer) IssueAndDeliver(ctx context.Context, p invite.IssueParams, ch invite.Channel) (invite.Invite, error) {
	f.mu.Lock()
	f.params = append(f.params, p)
	err := f.err
	f.mu.Unlock()
	if err != nil {
		return invite.Invite{}, err
	}
	inv := invite.Invite{ID: uuid.New(), TenantID: p.TenantID, EmployeeID: p.EmployeeID, ExpiresAt: time.Now().Add(p.TTL)}
	return inv, ch.DeliverInvite(ctx, invite.Delivery{Invite: inv, ActivationURL: staffTestBase + "/activate?code=" + strings.Repeat("A", 43)})
}

func (f *fakeSigninIssuer) ActivationContext(_ context.Context, tenantID, employeeID uuid.UUID) (invite.Context, error) {
	return invite.Context{TenantID: tenantID, EmployeeID: employeeID, TenantName: "Kebab Factory Ltd"}, nil
}

type signinHarness struct {
	h      *staffHarness
	svc    *fakeSigninService
	issuer *fakeSigninIssuer
	logs   *bytes.Buffer
	router chi.Router
}

func newSigninHarness(t *testing.T) *signinHarness {
	t.Helper()
	h := newStaffHarness(t)
	logs := &bytes.Buffer{}
	h.s.log = slog.New(slog.NewJSONHandler(logs, nil))
	svc, issuer := &fakeSigninService{}, &fakeSigninIssuer{}
	if err := h.s.ServeSignin(svc, issuer); err != nil {
		t.Fatal(err)
	}
	// The floor is pinned by TestAppSignin_EveryRefusalPaysTheFloor; here it costs no wall time.
	h.s.sleep = func(time.Duration) {}
	r := chi.NewRouter()
	r.Post(AppSigninPath, h.s.Signin)
	return &signinHarness{h: h, svc: svc, issuer: issuer, logs: logs, router: r}
}

// signinRows waits for the trail's worker (the failure rows are written off the answer) and returns
// the staff.signin.failed rows written so far once want of them arrived or the deadline passed.
func (s *signinHarness) signinRows(t *testing.T, want int) []staffPasswordDetail {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var rows []staffPasswordDetail
		s.h.trail.mu.Lock()
		for _, e := range s.h.trail.events {
			if e.Action == ActionStaffSigninFailed {
				d, _ := e.Detail.(staffPasswordDetail)
				rows = append(rows, d)
			}
		}
		s.h.trail.mu.Unlock()
		if len(rows) >= want || time.Now().After(deadline) {
			return rows
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (s *signinHarness) post(ip, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, AppSigninPath, strings.NewReader(body))
	req.RemoteAddr = ip + ":40000"
	rec := httptest.NewRecorder()
	s.router.ServeHTTP(rec, req)
	return rec
}

const signinBody = `{"email":"maria@example.test","password":"copper kettle on the shelf"}`

// TestAppSignin_TheWireContract pins the five answers: 200 with one workplace per opened business (a
// 43-character code and the employer's name; the invitation a day's, origin 'password', with a gate);
// 401 signin_failed and the trail's rows; 503 busy with Retry-After 60; 400 bad_request; 429 for the
// person's spent hourly invitations ([H52-l]).
func TestAppSignin_TheWireContract(t *testing.T) {
	s := newSigninHarness(t)
	ten, emp := uuid.New(), uuid.New()
	s.svc.res = adminauth.StaffSignin{Matches: []adminauth.StaffSigninMatch{{TenantID: ten, EmployeeID: emp, SetAt: time.Now()}}}
	w := s.post("198.51.100.20", signinBody)
	if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("a matching sign-in = %d %v %s", w.Code, w.Header(), w.Body.String())
	}
	var out appSigninResponse
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || len(out.Workplaces) != 1 {
		t.Fatalf("the body %s (%v)", w.Body.String(), err)
	}
	if len(out.Workplaces[0].Code) != 43 || out.Workplaces[0].BusinessName != "Kebab Factory Ltd" {
		t.Errorf("the workplace = %+v", out.Workplaces[0])
	}
	var shape map[string][]map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &shape)
	if len(shape) != 1 || len(shape["workplaces"][0]) != 2 {
		t.Errorf("the body's shape is %s, want {\"workplaces\":[{\"code\",\"businessName\"}]}", w.Body.String())
	}
	p := s.issuer.params[0]
	if p.Origin != invite.OriginPassword || p.TTL != invite.PasswordInviteTTL || p.Gate == nil || p.TenantID != ten || p.EmployeeID != emp {
		t.Errorf("the issue's parameters: origin %q, ttl %v, gate %v", p.Origin, p.TTL, p.Gate != nil)
	}
	if s.h.trail.has(invite.ActionCodeIssuedBySignin) == false {
		t.Error("the issued invitation left no trail row")
	}

	s.svc.res = adminauth.StaffSignin{Misses: []adminauth.StaffSigninMiss{{TenantID: ten, EmployeeID: emp}}}
	w = s.post("198.51.100.21", signinBody)
	if w.Code != http.StatusUnauthorized || strings.TrimSpace(w.Body.String()) != `{"error":"signin_failed"}` {
		t.Fatalf("a failed sign-in = %d %s", w.Code, w.Body.String())
	}
	if len(s.signinRows(t, 1)) != 1 || !strings.Contains(s.logs.String(), `"msg":"`+ActionStaffSigninFailed+`"`) {
		t.Error("a failure wrote no staff.signin.failed row or log line")
	}
	s.svc.res = adminauth.StaffSignin{}
	if w := s.post("198.51.100.22", signinBody); w.Code != http.StatusUnauthorized || strings.TrimSpace(w.Body.String()) != `{"error":"signin_failed"}` {
		t.Fatalf("an unknown address = %d %s, want the same 401", w.Code, w.Body.String())
	}

	s.svc.err = adminauth.ErrBusy
	w = s.post("198.51.100.23", signinBody)
	if w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") != "60" || strings.TrimSpace(w.Body.String()) != `{"error":"busy"}` {
		t.Fatalf("[H52-i] a full gate = %d %q %s", w.Code, w.Header().Get("Retry-After"), w.Body.String())
	}
	s.svc.err = nil

	if w := s.post("198.51.100.24", `{"email":"a@b","password":"x","extra":1}`); w.Code != http.StatusBadRequest {
		t.Fatalf("an unknown field = %d, want 400", w.Code)
	}

	s.svc.res = adminauth.StaffSignin{Matches: []adminauth.StaffSigninMatch{{TenantID: ten, EmployeeID: emp}}}
	s.issuer.err = adminauth.ErrPasswordInviteLimit
	w = s.post("198.51.100.25", signinBody)
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" {
		t.Fatalf("[H52-l] the person's spent invitations = %d %q", w.Code, w.Header().Get("Retry-After"))
	}
	for _, never := range []string{"maria@example.test", "copper kettle", strings.Repeat("A", 43)} {
		if strings.Contains(s.logs.String(), never) {
			t.Error("a log line carries the address, the password or the code")
		}
	}
}

// TestAppSignin_H52h_FortyAtOnceReachAtMostTen is [H52-h]: the source's failure budget is RESERVED before
// the comparison (TryCharge's lesson), so forty simultaneous wrong passwords from one address reach the
// comparisons at most ten times and the rest are 429 with Retry-After; a success gives its unit back.
func TestAppSignin_H52h_FortyAtOnceReachAtMostTen(t *testing.T) {
	s := newSigninHarness(t)
	s.svc.hold = 50 * time.Millisecond
	var wg sync.WaitGroup
	codes := make([]int, 40)
	for i := range codes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes[i] = s.post("198.51.100.30", signinBody).Code
		}()
	}
	wg.Wait()
	reached, limited := int(s.svc.calls.Load()), 0
	for _, c := range codes {
		if c == http.StatusTooManyRequests {
			limited++
		}
	}
	if reached > staffSigninFailLimit || reached+limited != len(codes) {
		t.Fatalf("[H52-h] %d request(s) reached the comparison and %d were refused, want at most %d and the rest 429",
			reached, limited, staffSigninFailLimit)
	}
	// A success gives the unit back: another source signs in successfully eleven times running.
	s.svc.hold = 0
	s.svc.res = adminauth.StaffSignin{Matches: []adminauth.StaffSigninMatch{{TenantID: uuid.New(), EmployeeID: uuid.New()}}}
	for i := range staffSigninFailLimit + 1 {
		if w := s.post("198.51.100.31", signinBody); w.Code != http.StatusOK {
			t.Fatalf("success %d = %d: a success spent the failure budget", i+1, w.Code)
		}
	}
}

// TestAppSignin_TheFailureTrailIsBoundedPerPerson: ten failure rows per person in ten minutes, then ONE
// row saying the rest are not written, then nothing -- and the sign-in itself is never locked by it.
func TestAppSignin_TheFailureTrailIsBoundedPerPerson(t *testing.T) {
	s := newSigninHarness(t)
	miss := adminauth.StaffSigninMiss{TenantID: uuid.New(), EmployeeID: uuid.New()}
	s.svc.res = adminauth.StaffSignin{Misses: []adminauth.StaffSigninMiss{miss}}
	for i := range staffSigninAccountLimit + 3 {
		// A fresh source each time: the person's trail budget, not the address's.
		if w := s.post("198.51.100."+strconv.Itoa(40+i), signinBody); w.Code != http.StatusUnauthorized {
			t.Fatalf("failure %d = %d", i+1, w.Code)
		}
	}
	s.signinRows(t, staffSigninAccountLimit+1)
	time.Sleep(100 * time.Millisecond) // a row past the bound would have arrived by now
	rows := s.signinRows(t, 0)
	limited := 0
	for _, d := range rows {
		if d.Outcome == "rate_limited" {
			limited++
		}
	}
	if len(rows) != staffSigninAccountLimit+1 || limited != 1 {
		t.Fatalf("%d failure row(s), %d of them rate_limited; want %d and 1", len(rows), limited, staffSigninAccountLimit+1)
	}
}

// TestAppSignin_EveryRefusalPaysTheFloor pins the M16-52 review's timing finding by STRUCTURE, not by the
// wall clock: every answer but the 200 waits until staffSigninFloor after the request reached the work
// gate -- a wrong password for a known address (candidates, a failure row queued), an unknown address
// (nothing), a full gate and a person's spent hour alike -- while the 200 does not wait; and the failure
// rows are queued, so the answer never waits for them.
func TestAppSignin_EveryRefusalPaysTheFloor(t *testing.T) {
	s := newSigninHarness(t)
	var mu sync.Mutex
	var waits []time.Duration
	s.h.s.sleep = func(d time.Duration) { mu.Lock(); waits = append(waits, d); mu.Unlock() }
	last := func() (time.Duration, int) {
		mu.Lock()
		defer mu.Unlock()
		n := len(waits)
		if n == 0 {
			return 0, 0
		}
		return waits[n-1], n
	}
	ten, emp := uuid.New(), uuid.New()
	for i, tc := range []struct {
		name string
		res  adminauth.StaffSignin
		err  error
		lim  error
	}{
		{name: "a known address, wrong password", res: adminauth.StaffSignin{Misses: []adminauth.StaffSigninMiss{{TenantID: ten, EmployeeID: emp}}}},
		{name: "an unknown address"},
		{name: "a full gate", err: adminauth.ErrBusy},
		{name: "a spent hour", res: adminauth.StaffSignin{Matches: []adminauth.StaffSigninMatch{{TenantID: ten, EmployeeID: emp}}}, lim: adminauth.ErrPasswordInviteLimit},
	} {
		s.svc.res, s.svc.err, s.issuer.err = tc.res, tc.err, tc.lim
		if w := s.post("198.51.100."+strconv.Itoa(60+i), signinBody); w.Code == http.StatusOK {
			t.Fatalf("%s answered 200", tc.name)
		}
		d, n := last()
		if n != i+1 || d <= staffSigninFloor-time.Second || d > staffSigninFloor {
			t.Errorf("%s: waited %v (%d waits so far), want just under the %v floor", tc.name, d, n, staffSigninFloor)
		}
	}
	s.svc.res, s.svc.err, s.issuer.err = adminauth.StaffSignin{Matches: []adminauth.StaffSigninMatch{{TenantID: ten, EmployeeID: emp}}}, nil, nil
	if w := s.post("198.51.100.70", signinBody); w.Code != http.StatusOK {
		t.Fatalf("CONTROL: a matching sign-in = %d", w.Code)
	}
	if _, n := last(); n != 4 {
		t.Errorf("the 200 waited too (%d waits)", n)
	}
}
