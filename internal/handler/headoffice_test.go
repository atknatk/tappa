package handler

// headoffice_test.go -- M17-50 at the panel's boundary: the channel class the review queue and its badge are
// read with comes from the permission matrix (ADR 0052 Ç1 "Kanal ayrımı"); each new refusal of the review, the
// claim queue and the manual entry screen redirects to its own word and says its own sentence (§4.6: two
// refusals that render one paragraph are one refusal with two names); the manual review step draws the verdict
// the domain will write and refuses a writer the domain refuses before a confirmation is minted.

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/domain/claim"
	"github.com/atknatk/tappa/internal/domain/ledger"
	"github.com/atknatk/tappa/internal/domain/manual"
	"github.com/atknatk/tappa/internal/domain/review"
	"github.com/atknatk/tappa/internal/permission"
)

func reviewBrowserAs(t *testing.T, role string, mode permission.Mode, records *fakeLedger, reviewer panelReviewer) *browser {
	t.Helper()
	admins := &fakeAdmins{verify: func() (adminauth.Resolved, error) {
		return adminauth.Resolved{SessionID: panelTestSession, TenantID: panelTestTenant, AdminUserID: panelTestAdmin,
			Role: role, FullName: "KF Admin", Scope: permission.Scope{Mode: mode}}, nil
	}}
	b := newBrowser(t, newAdminRouterWithReviewer(t, admins, &fakeTrail{}, records, reviewer))
	b.cookies[adminauth.CookieName] = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	return b
}

// TestReviewQueue_TheChannelClassIsTheMatrixs: an owner and a head-office manager read both classes; a branch
// manager reads the tap class only, the queue and the badge alike; a decision carries MayDecideManual from the
// same matrix. An actor the matrix knows neither way gets the "could not be read" page, never an empty queue and
// never both classes.
func TestReviewQueue_TheChannelClassIsTheMatrixs(t *testing.T) {
	for _, c := range []struct {
		role   string
		mode   permission.Mode
		class  ledger.ChannelClass
		manual bool
	}{
		{"owner", permission.ModeAll, ledger.ChannelsBoth, true},
		{"manager", permission.ModeAll, ledger.ChannelsBoth, true},
		{"manager", permission.ModeLocations, ledger.ChannelsTap, false},
	} {
		t.Run(c.role+"/"+string(c.mode), func(t *testing.T) {
			records, reviewer := queueWith(1), &fakeReviewer{}
			b := reviewBrowserAs(t, c.role, c.mode, records, reviewer)
			if res := b.do(http.MethodGet, reviewHref, nil); res.Code != http.StatusOK {
				t.Fatalf("GET answered %d", res.Code)
			}
			if len(records.queueClasses) == 0 || slices.ContainsFunc(records.queueClasses, func(k ledger.ChannelClass) bool { return k != c.class }) {
				t.Errorf("the queue was read with %v, want only %q", records.queueClasses, c.class)
			}
			if len(records.pendingClasses) == 0 || slices.ContainsFunc(records.pendingClasses, func(k ledger.ChannelClass) bool { return k != c.class }) {
				t.Errorf("the badge was read with %v, want only %q", records.pendingClasses, c.class)
			}
			b.do(http.MethodPost, reviewHref, url.Values{"id": {uuid.NewString()}, "outcome": {"approved"}})
			if got := reviewer.recorded(); len(got) != 1 || got[0].MayDecideManual != c.manual {
				t.Errorf("the decision: %+v, want MayDecideManual %v", got, c.manual)
			}
		})
	}
	t.Run("an actor the matrix does not know", func(t *testing.T) {
		records := queueWith(1)
		b := reviewBrowserAs(t, "owner", permission.ModeLocations, records, &fakeReviewer{})
		res := b.do(http.MethodGet, reviewHref, nil)
		if res.Code != http.StatusServiceUnavailable || len(records.queueClasses) != 0 {
			t.Errorf("answered %d with queue reads %v, want 503 and no read", res.Code, records.queueClasses)
		}
	})
}

// TestReviewDecision_TheNewRefusalsAreSaidInTheirOwnWords: ErrSelfReview, ErrFourEyes and ErrManualNeedsHeadOffice
// each redirect to their own word and their page says their own sentence, distinct from each other; ErrNotAReviewer
// is the existing "gone" (the record questions collapse).
func TestReviewDecision_TheNewRefusalsAreSaidInTheirOwnWords(t *testing.T) {
	cases := []struct {
		err  error
		word string
		line string
	}{
		{review.ErrSelfReview, "own", "Your panel login is linked to this person, so you cannot decide their record."},
		{review.ErrFourEyes, "own-entry", "You entered this record yourself, so somebody else decides it."},
		{review.ErrManualNeedsHeadOffice, "head-office", "Only the owner or a manager of the whole business decides a manually entered record."},
		{review.ErrNotAReviewer, "gone", ""},
	}
	for _, tc := range cases {
		t.Run(tc.word, func(t *testing.T) {
			b := panelBrowserWithReviewer(t, queueWith(1), &fakeReviewer{err: tc.err})
			res := b.do(http.MethodPost, reviewHref, url.Values{"id": {uuid.NewString()}, "outcome": {"approved"}})
			loc := res.Header().Get("Location")
			if res.Code != http.StatusSeeOther || !strings.Contains(loc, "problem="+tc.word) {
				t.Fatalf("answered %d %q, want 303 to problem=%s", res.Code, loc, tc.word)
			}
			page := htmlOf(t, b.do(http.MethodGet, loc, nil))
			if tc.line != "" && !strings.Contains(page, htmlText(tc.line)) {
				t.Errorf("the page does not say %q", tc.line)
			}
			if strings.Contains(page, "Recorded as") {
				t.Error("the page says the decision was recorded")
			}
		})
	}
	for _, a := range cases {
		for _, b := range cases {
			if a.word != b.word && a.line != "" && b.line != "" && strings.Contains(a.line, b.line) {
				t.Errorf("%s and %s say one sentence", a.word, b.word)
			}
		}
	}
}

// TestClaimQueue_WhoDecidesIsSaidInItsOwnWords: ErrSelfDecision and ErrApprovalNeedsHeadOffice redirect to "own"
// and "head-office" with their own sentences; ErrRefused stays "refused". Nothing is written in any of them (the
// fake records a write only on success).
func TestClaimQueue_WhoDecidesIsSaidInItsOwnWords(t *testing.T) {
	for _, tc := range []struct {
		err  error
		word string
		line string
	}{
		{claim.ErrSelfDecision, "own", "Your panel login is linked to this person, so you cannot decide their claim."},
		{claim.ErrApprovalNeedsHeadOffice, "head-office", "Only the owner or a manager of the whole business approves a claim. Nothing was recorded; you can reject it or leave it for head office."},
		{claim.ErrRefused, "refused", ""},
	} {
		t.Run(tc.word, func(t *testing.T) {
			c := outClaim(claimDay(0, 9, 5), claimDay(0, 17, 0), nil)
			f := newFakeClaimQueue(time.UTC, c)
			f.err = tc.err
			b := claimPanel(t, claimAdmins("manager", false), f)
			res := b.do(http.MethodPost, claimsHref, decisionForm(c.in.ClaimID, "approved"))
			loc := res.Header().Get("Location")
			if res.Code != http.StatusSeeOther || !strings.Contains(loc, "problem="+tc.word) {
				t.Fatalf("answered %d %q, want 303 to problem=%s", res.Code, loc, tc.word)
			}
			if tc.line != "" {
				if page := htmlOf(t, b.do(http.MethodGet, loc, nil)); !strings.Contains(page, htmlText(tc.line)) {
					t.Errorf("the page does not say %q", tc.line)
				}
			}
			if n := len(f.writes()); n != 0 {
				t.Errorf("%d write(s) for a refusal", n)
			}
		})
	}
}

// TestManualEntryReview_DrawsTheDomainsVerdictAndRefusesTheWriterFirst: the review step asks Preview for the
// writer and the person and draws its verdict (FLAGGED for a pending record, APPROVED for an approver's); each
// writer refusal re-renders the form with its own sentence, mints no confirmation and writes nothing; an
// unexpected error is "unavailable".
func TestManualEntryReview_DrawsTheDomainsVerdictAndRefusesTheWriterFirst(t *testing.T) {
	post := func(b *browser) *httptest.ResponseRecorder {
		return b.do(http.MethodPost, manualEntryHref, url.Values{"id": {entryID.String()}, "direction": {"out"}, "date": {"2026-08-05"}, "time": {"17:00"}})
	}
	for verdict, stamp := range map[string]string{"flag": "FLAGGED", "ok": "APPROVED"} {
		rec := &fakeRecorder{previewVerdict: verdict}
		b := panelBrowserWithRecorder(t, rec)
		res := post(b)
		if res.Code != http.StatusOK {
			t.Fatalf("the review step: %d", res.Code)
		}
		if body := htmlOf(t, res); !strings.Contains(body, stamp) {
			t.Errorf("a %q preview does not draw %s", verdict, stamp)
		}
		if len(rec.previewed) != 1 || rec.previewed[0].EmployeeID != entryID || rec.previewed[0].EnteredBy != panelTestAdmin {
			t.Errorf("Preview was asked %+v, want the person and the signed-in writer", rec.previewed)
		}
	}
	for _, tc := range []struct {
		err  error
		word string
		line string
	}{
		{manual.ErrOwnRecordAtPartnerVenue, "own-partner", "so you cannot enter their record at a partner venue"},
		{manual.ErrBranchAtPartnerVenue, "branch-partner", "A branch manager does not enter records at a partner venue."},
		{manual.ErrNoHoldAtPartnerVenue, "hold-partner", "A record at a partner venue cannot be sent for review."},
		{manual.ErrWriterUnresolved, "writer", "Your panel login is no longer an active manager of this business"},
		{manual.ErrNotApprover, "changed", "Your access to this record changed while it was being saved"},
		{errors.New("connection refused"), "unavailable", ""},
	} {
		t.Run(tc.word, func(t *testing.T) {
			rec := &fakeRecorder{previewErr: tc.err}
			b := panelBrowserWithRecorder(t, rec)
			res := post(b)
			if res.Code != http.StatusOK {
				t.Fatalf("status %d, want the form again", res.Code)
			}
			body := htmlOf(t, res)
			if tc.line != "" && !strings.Contains(body, htmlText(tc.line)) {
				t.Errorf("the form does not say %q", tc.line)
			}
			if _, ok := b.cookies[adminConfirmCookieName]; ok {
				t.Error("a refused writer was minted a confirmation")
			}
			if n := len(rec.entries()); n != 0 {
				t.Errorf("%d record(s) written", n)
			}
		})
	}
}

// TestClaimQueue_ABranchManagerIsDrawnRejectAndNotApprove (the card: "Onay eylemi ona çizilmez"): a branch
// manager ('locations') is drawn Reject alone -- no Approve, no Edit, no "Approving makes" -- and reads that
// approval is head office's; CONTROLS: an owner and a head-office manager are drawn Approve and Reject. The
// employee's screens are not involved (the panel's focus alone).
func TestClaimQueue_ABranchManagerIsDrawnRejectAndNotApprove(t *testing.T) {
	for _, c := range []struct {
		role    string
		mode    permission.Mode
		approve bool
	}{
		{"owner", permission.ModeAll, true},
		{"manager", permission.ModeAll, true},
		{"manager", permission.ModeLocations, false},
	} {
		t.Run(c.role+"/"+string(c.mode), func(t *testing.T) {
			scope := permission.Scope{Mode: c.mode}
			if c.mode == permission.ModeLocations {
				scope.Locations = []uuid.UUID{panelTestLocation} // the claim's branch, selected (M17-04: the queue is the view's)
			}
			admins := &fakeAdmins{verify: func() (adminauth.Resolved, error) {
				return adminauth.Resolved{SessionID: panelTestSession, TenantID: panelTestTenant, AdminUserID: panelTestAdmin,
					Role: c.role, FullName: "KF Admin", Scope: scope}, nil
			}}
			cl := outClaim(claimDay(0, 9, 5), claimDay(0, 17, 0), nil)
			b := claimPanelWith(t, admins, newFakeClaimQueue(time.UTC, cl), newFakeLedger(),
				PanelPreferences(&fakePrefs{choice: adminauth.UnitChoice{Selected: true, Unit: adminauth.PanelUnit{LocationID: panelTestLocation}}}))
			page := htmlOf(t, b.do(http.MethodGet, claimsHref, nil))
			main := page[strings.Index(page, "<main"):strings.Index(page, "</main>")]
			for what, has := range map[string]bool{
				`value="approved"`: strings.Contains(main, `value="approved"`),
				`name="at"`:        strings.Contains(main, `name="at"`),
				"Approving makes":  strings.Contains(main, "Approving makes"),
			} {
				if has != c.approve {
					t.Errorf("%s drawn: %v, want %v", what, has, c.approve)
				}
			}
			if !strings.Contains(main, `value="rejected"`) {
				t.Error("Reject is not drawn")
			}
			if says := strings.Contains(main, htmlText(claimHeadOfficeLine)); says == c.approve {
				t.Errorf("the head-office line drawn: %v, want %v", says, !c.approve)
			}
		})
	}
}
