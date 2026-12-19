package handler

// daycutoffowncard_test.go -- M17-06 round 2 (B3): a linked manager's own business day is 00132's belt's to refuse
// (ADR 0037, M17-49); the domain names the refusal tenant.ErrOwnCardField and the business-day block answers it with
// its own sentence -- a 303 to the block, never a 500.

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/domain/tenant"
)

func TestBusinessDay_ALinkedManagersOwnCutoffIsRefusedWithASentence(t *testing.T) {
	person := uuid.New()
	belt := &pgconn.PgError{Code: "42501", Message: "a manager cannot change the protected fields of their own employee row"}
	days := &fakeBusinessDays{
		review: tenant.CutoffReview{SubjectID: person, Zone: "Europe/Malta", Business: 5 * time.Hour, Version: "inherit@0"},
		setErr: fmt.Errorf("tenant: set the person cutoff: %w", fmt.Errorf("%w: %w", tenant.ErrOwnCardField, belt)),
	}
	b := dayBrowser(t, adminRoleOwner, days, &fakeStaff{}, &fakeTrail{})
	rec := b.do(http.MethodPost, businessDayHref, url.Values{"level": {"person"}, "id": {person.String()}, "cutoff": {"06:00"}})
	if rec.Code != http.StatusOK {
		t.Fatalf("the review answered %d", rec.Code)
	}
	rec = b.do(http.MethodPost, businessDayApplyHref, formOf(t, htmlOf(t, rec), businessDayApplyHref))
	if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "day=own-card") {
		t.Fatalf("the belt's refusal answered %d -> %q, want a 303 with day=own-card", rec.Code, rec.Header().Get("Location"))
	}
	if _, sets, _ := days.counts(); sets != 1 {
		t.Fatalf("PREMISE: Set was called %d time(s)", sets)
	}
	// The block's sentence for the word.
	r := httptest.NewRequest(http.MethodGet, "/admin/employees?day=own-card", nil)
	out := businessDayOutcome(r)
	if out == nil || !strings.Contains(out.Text, "linked to this person") || !strings.Contains(out.Text, "Nothing was changed") {
		t.Fatalf("the own-card outcome: %+v", out)
	}
	// CONTROL: an unnamed failure is still the write-failed page.
	days.setErr = fmt.Errorf("boom")
	rec = b.do(http.MethodPost, businessDayHref, url.Values{"level": {"person"}, "id": {person.String()}, "cutoff": {"06:00"}})
	rec = b.do(http.MethodPost, businessDayApplyHref, formOf(t, htmlOf(t, rec), businessDayApplyHref))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("CONTROL: an unnamed failure answered %d", rec.Code)
	}
}
