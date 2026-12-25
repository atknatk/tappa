package handler

// queuelock_test.go -- M17-47q on the three screens the week lock used to answer with a 500: the flagged queue, the
// claim queue and the manual record form. Each refusal of the lock (tenant.ErrWeekLocked, ErrUnitChanged, ErrUnitBusy)
// gets the screen's own shape and the lock's own words (weeklock.go), never a 500; and a record whose own week is
// locked is drawn "Week locked" without its decision form. Every case has its CONTROL: the same press with no refusal
// is the screen's success, and the same page's open-week record keeps its buttons.

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/manual"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workweek"
)

// queueLockCases are the lock's three refusals, the ?problem= word each becomes and the sentence the page after the
// redirect says (a word carries no week: "This week is locked.").
func queueLockCases(t *testing.T) []struct {
	name, word, says string
	err              error
} {
	t.Helper()
	monday, err := workweek.ParseDate("2026-11-02")
	if err != nil {
		t.Fatal(err)
	}
	return []struct {
		name, word, says string
		err              error
	}{
		{"a locked week", "week-locked", "This week is locked.", tenant.Locked(tenant.UnitWeek{Week: workweek.WeekOf(monday)})},
		{"the unit changed", "unit-changed", weekSentenceChanged, tenant.ErrUnitChanged},
		{"someone is locking", "unit-busy", weekSentenceBusy, tenant.ErrUnitBusy},
	}
}

// TestQueueLock_TheFlaggedQueueSaysTheLocksWords (Kabul 1, 4): a decision the lock refuses is a 303 to the queue with
// the lock's word, and the queue says the lock's sentence -- head office's next step for an owner -- and not "gone".
// CONTROL: the same press with no refusal is the confirmation.
func TestQueueLock_TheFlaggedQueueSaysTheLocksWords(t *testing.T) {
	for _, c := range queueLockCases(t) {
		t.Run(c.name, func(t *testing.T) {
			b := panelBrowserWithReviewer(t, queueWith(1), &fakeReviewer{err: c.err})
			res := b.do(http.MethodPost, reviewHref, url.Values{"id": {uuid.NewString()}, "outcome": {"approved"}})
			loc := res.Header().Get("Location")
			if res.Code != http.StatusSeeOther || !strings.Contains(loc, "problem="+c.word) {
				t.Fatalf("answered %d %q, want 303 to problem=%s (it used to be a 500)", res.Code, loc, c.word)
			}
			page := htmlOf(t, b.do(http.MethodGet, loc, nil))
			if !strings.Contains(page, htmlText(c.says)) || !strings.Contains(page, "Not saved") {
				t.Errorf("the queue does not say %q", c.says)
			}
			if c.word == "week-locked" && !strings.Contains(page, weekHintHeadOffice) {
				t.Errorf("an owner is not told %q", weekHintHeadOffice)
			}
			if strings.Contains(page, "not waiting for a decision any more") {
				t.Error("the lock's refusal is drawn as a record that left the queue")
			}
		})
	}
	b := panelBrowserWithReviewer(t, queueWith(1), &fakeReviewer{})
	res := b.do(http.MethodPost, reviewHref, url.Values{"id": {uuid.NewString()}, "outcome": {"approved"}})
	if loc := res.Header().Get("Location"); res.Code != http.StatusSeeOther || !strings.Contains(loc, "done=approved") {
		t.Errorf("CONTROL: an unrefused decision answered %d %q", res.Code, loc)
	}
}

// TestQueueLock_TheClaimQueueSaysTheLocksWords (Kabul 1, 4): the claim queue's shape -- a 303 with the word and the
// focus -- and the lock's sentence. CONTROL: the same rejection with no refusal is the confirmation.
func TestQueueLock_TheClaimQueueSaysTheLocksWords(t *testing.T) {
	for _, c := range queueLockCases(t) {
		t.Run(c.name, func(t *testing.T) {
			cl := outClaim(claimDay(0, 9, 5), claimDay(0, 17, 0), nil)
			f := newFakeClaimQueue(time.UTC, cl)
			f.err = c.err
			b := claimPanel(t, claimAdmins("owner", false), f)
			res := b.do(http.MethodPost, claimsHref, decisionForm(cl.in.ClaimID, "rejected"))
			loc := res.Header().Get("Location")
			if res.Code != http.StatusSeeOther || !strings.Contains(loc, "problem="+c.word) {
				t.Fatalf("answered %d %q, want 303 to problem=%s (it used to be a 500)", res.Code, loc, c.word)
			}
			if page := htmlOf(t, b.do(http.MethodGet, loc, nil)); !strings.Contains(page, htmlText(c.says)) {
				t.Errorf("the claim queue does not say %q", c.says)
			}
		})
	}
	cl := outClaim(claimDay(0, 9, 5), claimDay(0, 17, 0), nil)
	b := claimPanel(t, claimAdmins("owner", false), newFakeClaimQueue(time.UTC, cl))
	res := b.do(http.MethodPost, claimsHref, decisionForm(cl.in.ClaimID, "rejected"))
	if loc := res.Header().Get("Location"); res.Code != http.StatusSeeOther || !strings.Contains(loc, "done=rejected") {
		t.Errorf("CONTROL: an unrefused rejection answered %d %q", res.Code, loc)
	}
}

// TestQueueLock_TheManualFormSaysTheLocksWords (Kabul 1, 4): the form is drawn again (200) with the lock's sentence --
// with the error in hand, the week it names ("Week of 2 Nov is locked.") -- where it used to be a 500. CONTROL: the same
// confirmed write with no refusal is the 303 to the record.
func TestQueueLock_TheManualFormSaysTheLocksWords(t *testing.T) {
	form := func(b *browser) url.Values {
		f := url.Values{"id": {entryID.String()}, "direction": {"in"}, "date": {"2026-08-05"}, "time": {"09:00"}}
		f.Set(confirmField, confirmTokenIn(t, htmlOf(t, b.do(http.MethodPost, manualEntryHref, f))))
		return f
	}
	for _, c := range queueLockCases(t) {
		t.Run(c.name, func(t *testing.T) {
			rec := &fakeRecorder{subject: manual.Subject{LocationName: "KF St Julians"}, recordErr: c.err}
			b := panelBrowserWithRecorder(t, rec)
			res := b.do(http.MethodPost, manualRecordHref, form(b))
			if res.Code != http.StatusOK {
				t.Fatalf("answered %d, want the form again (200; it used to be a 500)", res.Code)
			}
			says := c.says
			if c.word == "week-locked" {
				says = "Week of 2 Nov is locked."
			}
			if page := htmlOf(t, res); !strings.Contains(page, htmlText(says)) || !strings.Contains(page, "Not saved") {
				t.Errorf("the form does not say %q", says)
			}
		})
	}
	b := panelBrowserWithRecorder(t, &fakeRecorder{subject: manual.Subject{LocationName: "KF St Julians"}})
	if res := b.do(http.MethodPost, manualRecordHref, form(b)); res.Code != http.StatusSeeOther {
		t.Errorf("CONTROL: an unrefused write answered %d, want 303", res.Code)
	}
}

// TestQueueLock_ALockedRecordIsDrawnWithoutItsDecision (Kabul 2, choice 3): the flagged queue's record whose own week is
// locked is in focus with "Week locked" and no form; CONTROL: the same page's other record, in focus, has its two
// outcomes and no badge. The claim queue likewise: a claim whose anchor's week is locked offers neither outcome.
func TestQueueLock_ALockedRecordIsDrawnWithoutItsDecision(t *testing.T) {
	records := queueWith(2)
	records.queue.Records[0].WeekLocked = true
	b := panelBrowserWithReviewer(t, records, &fakeReviewer{})
	locked := htmlOf(t, b.do(http.MethodGet, reviewHref+"?focus="+records.queue.Records[0].ID.String(), nil))
	if !strings.Contains(locked, "data-queue-week-locked") || !strings.Contains(locked, "Week locked") {
		t.Error("the locked record is not drawn \"Week locked\"")
	}
	if strings.Contains(locked, `name="outcome"`) {
		t.Error("the locked record is drawn with its decision buttons")
	}
	open := htmlOf(t, b.do(http.MethodGet, reviewHref+"?focus="+records.queue.Records[1].ID.String(), nil))
	if !strings.Contains(open, `value="approved"`) || !strings.Contains(open, `value="rejected"`) || strings.Contains(open, "data-queue-week-locked") {
		t.Error("CONTROL: the open week's record on the same page lost its buttons or carries the badge")
	}

	lockedClaim := outClaim(claimDay(0, 9, 5), claimDay(0, 17, 0), nil)
	lockedClaim.weekLocked = true
	openClaim := outClaim(claimDay(1, 9, 5), claimDay(1, 17, 0), nil)
	cb := claimPanel(t, claimAdmins("owner", false), newFakeClaimQueue(time.UTC, lockedClaim, openClaim))
	page := htmlOf(t, cb.do(http.MethodGet, claimsHref+"?focus="+lockedClaim.in.ClaimID.String(), nil))
	if !strings.Contains(page, "data-queue-week-locked") || strings.Contains(page, `name="outcome"`) {
		t.Error("the claim whose anchor's week is locked is not drawn \"Week locked\" without its outcomes")
	}
	page = htmlOf(t, cb.do(http.MethodGet, claimsHref+"?focus="+openClaim.in.ClaimID.String(), nil))
	if !strings.Contains(page, `value="approved"`) || !strings.Contains(page, `value="rejected"`) || strings.Contains(page, "data-queue-week-locked") {
		t.Error("CONTROL: the open week's claim lost its outcomes or carries the badge")
	}
}

// TestQueueLock_ALockedClaimNeverDrawsTheConfirmationStep: the confirmation step is a form too, so a claim whose anchor's
// week is locked is drawn "Week locked" even when the press that reached the page asked for the step -- no step, no
// token, nothing written. CONTROL: the same out-of-band press on an open week's claim draws the step.
func TestQueueLock_ALockedClaimNeverDrawsTheConfirmationStep(t *testing.T) {
	for _, tc := range []struct {
		name   string
		locked bool
	}{{"locked week", true}, {"CONTROL: open week", false}} {
		t.Run(tc.name, func(t *testing.T) {
			c := inClaim(claimDay(0, 9, 0), claimDay(0, 5, 0))
			c.weekLocked = tc.locked
			f := newFakeClaimQueue(time.UTC, c)
			b := claimPanel(t, claimAdmins("owner", false), f)
			res := b.do(http.MethodPost, claimsHref, decisionForm(c.in.ClaimID, "approved"))
			if res.Code != http.StatusOK {
				t.Fatalf("the out-of-band press answered %d, want 200", res.Code)
			}
			if n := len(f.writes()); n != 0 {
				t.Fatalf("the out-of-band press wrote %d decision(s), want none", n)
			}
			page := htmlOf(t, res)
			step := strings.Contains(page, "Confirm this interval") || strings.Contains(page, `name="confirm_token"`)
			badge := strings.Contains(page, "data-queue-week-locked")
			if tc.locked && (step || !badge || strings.Contains(page, `name="outcome"`)) {
				t.Errorf("the locked claim drew the step=%v, badge=%v; want no step, no outcome, and the badge", step, badge)
			}
			if !tc.locked && (!step || badge) {
				t.Errorf("CONTROL: the open week's claim drew the step=%v, badge=%v; want the step and no badge", step, badge)
			}
		})
	}
}
