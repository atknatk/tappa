package handler

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workweek"
)

var datedRoutes = []string{businessDayHistoryHref, businessDayExceptionHref, businessDayExceptionWithdrawHref}

// TestBusinessDayDated_ASuspendedBusinessIsRefusedAtEveryPress (M17-28): the three dated presses are in mountWriting's
// main group, so a suspended business's press answers 403 before any handler runs (the tripwire panel would panic).
func TestBusinessDayDated_ASuspendedBusinessIsRefusedAtEveryPress(t *testing.T) {
	for _, route := range datedRoutes {
		code := db.SuspensionNonPayment
		h := tripwirePanel(t, suspendedIdentityAs("owner", uuid.New(), uuid.New(), uuid.New(), &code), &fakeTrail{}, discardLogger())
		req := httptest.NewRequest(http.MethodPost, boundPath(h, suspensionCookieValue, route), strings.NewReader(url.Values{
			"id": {uuid.NewString()}, "from": {"2026-06-08"}, "day": {"2026-06-08"}, "cutoff": {"23:00"}}.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", testBaseURL)
		req.RemoteAddr = "203.0.113.9:1234"
		req.AddCookie(&http.Cookie{Name: adminauth.CookieName, Value: suspensionCookieValue})
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s for a suspended business answered %d, want 403", route, rec.Code)
		}
	}
}

// TestBusinessDayDated_ThePressesCarryTheSessionAndTheDay: each press reaches the domain once with the session's tenant
// and actor (never a posted one), the person, the parsed day and the value; withdraw carries no value.
func TestBusinessDayDated_ThePressesCarryTheSessionAndTheDay(t *testing.T) {
	person := uuid.New()
	days := &fakeBusinessDays{}
	b := dayBrowser(t, adminRoleOwner, days, &fakeStaff{}, &fakeTrail{})
	june8 := workweek.Date{Year: 2026, Month: 6, Day: 8}

	rec := b.do(http.MethodPost, businessDayHistoryHref, url.Values{"id": {person.String()}, "from": {"2026-06-08"}, "cutoff": {"06:30"},
		"tenant_id": {uuid.NewString()}, "actor": {uuid.NewString()}})
	if !strings.Contains(rec.Header().Get("Location"), "day=saved") {
		t.Errorf("history answered %d %q, want day=saved", rec.Code, rec.Header().Get("Location"))
	}
	rec = b.do(http.MethodPost, businessDayExceptionHref, url.Values{"id": {person.String()}, "day": {"2026-06-08"}, "cutoff": {"12:00"}})
	if !strings.Contains(rec.Header().Get("Location"), "day=saved") {
		t.Errorf("exception answered %q, want day=saved", rec.Header().Get("Location"))
	}
	b.do(http.MethodPost, businessDayExceptionWithdrawHref, url.Values{"id": {person.String()}, "day": {"2026-06-08"}, "cutoff": {"12:00"}})

	if len(days.histories) != 1 || len(days.exceptions) != 2 {
		t.Fatalf("histories %d, exceptions %d; want 1 and 2", len(days.histories), len(days.exceptions))
	}
	h := days.histories[0]
	if h.TenantID != panelTestTenant || h.ActorID != panelTestAdmin || h.EmployeeID != person || h.From != june8 ||
		h.Value == nil || *h.Value != *cutoffAt(6, 30) {
		t.Errorf("history command = %+v", h)
	}
	if e := days.exceptions[0]; e.TenantID != panelTestTenant || e.ActorID != panelTestAdmin || e.Day != june8 || e.Value == nil || *e.Value != *cutoffAt(12, 0) {
		t.Errorf("exception command = %+v", e)
	}
	if w := days.exceptions[1]; w.Day != june8 || w.Value != nil {
		t.Errorf("withdraw command = %+v, want the day and no value", w)
	}
}

// TestBusinessDayDated_EveryRefusalIsAWord: a bad day, a bad time, an exception with no time, a history from the future
// and a value already in force each answer a closed word on the person's block; the domain's refusals keep their
// existing problems.
func TestBusinessDayDated_EveryRefusalIsAWord(t *testing.T) {
	person := uuid.New().String()
	tests := []struct {
		name   string
		route  string
		form   url.Values
		err    error
		want   string
		domain bool
	}{
		{"no day", businessDayHistoryHref, url.Values{"id": {person}, "cutoff": {"06:00"}}, nil, "day=bad-day", false},
		{"not a day", businessDayExceptionHref, url.Values{"id": {person}, "day": {"2026-13-01"}, "cutoff": {"06:00"}}, nil, "day=bad-day", false},
		{"not a time", businessDayHistoryHref, url.Values{"id": {person}, "from": {"2026-06-08"}, "cutoff": {"25:00"}}, nil, "day=bad-time", false},
		{"an exception needs a time", businessDayExceptionHref, url.Values{"id": {person}, "day": {"2026-06-08"}, "cutoff": {""}}, nil, "day=bad-time", false},
		{"the future", businessDayHistoryHref, url.Values{"id": {person}, "from": {"2099-06-08"}, "cutoff": {"06:00"}}, tenant.ErrCutoffFromFuture, "day=future", true},
		{"already in force", businessDayExceptionHref, url.Values{"id": {person}, "day": {"2026-06-08"}, "cutoff": {"06:00"}}, tenant.ErrSameDayCutoff, "day=same", true},
		{"nothing to withdraw", businessDayExceptionWithdrawHref, url.Values{"id": {person}, "day": {"2026-06-08"}}, tenant.ErrSameDayCutoff, "day=same", true},
		{"no person", businessDayHistoryHref, url.Values{"from": {"2026-06-08"}, "cutoff": {"06:00"}}, nil, "problem=unreadable", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			days := &fakeBusinessDays{datedErr: tc.err}
			rec := dayBrowser(t, adminRoleOwner, days, &fakeStaff{}, &fakeTrail{}).do(http.MethodPost, tc.route, tc.form)
			if loc := rec.Header().Get("Location"); !strings.Contains(loc, tc.want) {
				t.Errorf("answered %d %q, want %s", rec.Code, loc, tc.want)
			}
			if reached := len(days.histories)+len(days.exceptions) > 0; reached != tc.domain {
				t.Errorf("reached the domain = %v, want %v", reached, tc.domain)
			}
		})
	}
	for _, w := range []string{"bad-day", "future"} {
		if businessDayOutcome(httptest.NewRequest(http.MethodGet, "/?"+businessDayParam+"="+w, nil)) == nil {
			t.Errorf("the word %q has no sentence", w)
		}
	}
}
