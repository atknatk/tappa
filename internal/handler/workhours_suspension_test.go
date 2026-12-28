package handler

import (
	"log/slog"
	"net/http"
	"net/url"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/domain/workhours"
)

// TestWorkHours_ASuspendedBusinessIsRefusedAtLockAndUnlock (ADR 0025): the lock and the unlock are panel writes in
// mountWriting's main group, behind ProtectWriting's suspension gate -- a suspended business's owner and head office
// manager are answered 403 at both presses and the week lock's writer is never called. The negative control: the same
// owner, not suspended, locks and unlocks.
func TestWorkHours_ASuspendedBusinessIsRefusedAtLockAndUnlock(t *testing.T) {
	press := func(role string, suspended bool) (*fakeWeekLock, int, int) {
		lock := &fakeWeekLock{}
		admins := &fakeAdmins{verify: func() (adminauth.Resolved, error) {
			r := adminauth.Resolved{SessionID: panelTestSession, TenantID: panelTestTenant, AdminUserID: panelTestAdmin,
				Role: role, FullName: "KF Admin", Scope: ownerScope()}
			if suspended {
				r.Suspended = &adminauth.Suspension{Since: suspendedSince, Reason: string(db.SuspensionNonPayment)}
			}
			return r, nil
		}}
		records := newFakeLedger()
		deps := WorkHoursDeps{Units: newGrid(), Grid: &fakeWorkHoursGrid{grid: whWeek()}, Lock: lock,
			On: func(id uuid.UUID) bool { return id == panelTestTenant }}
		h, err := NewAdminAuth(admins, &fakeTrail{}, records, records, &fakeReviewer{}, &fakeStaff{}, &fakeInviter{}, &fakeVenues{},
			&fakePlaques{}, &fakeRecorder{}, newFakeRules(), newFakeScribe(), newFakeBooks(), newFakeAccount(), newFakeBrands(),
			newFakeBrandWriter(), nil, &fakeNotices{}, adminTestConfig(), slog.New(slog.DiscardHandler), ShiftGrid(newGrid()), WorkHours(deps))
		if err != nil {
			t.Fatalf("NewAdminAuth: %v", err)
		}
		r := chi.NewRouter()
		h.Mount(r)
		registerPanel(r, h)
		b := newBrowser(t, r)
		b.cookies[adminauth.CookieName] = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
		form := url.Values{"unit": {gridVenue.String()}, "week": {"2026-06-15"}}
		lockCode := b.do(http.MethodPost, workHoursLockHref, form).Code
		unlockCode := b.do(http.MethodPost, workHoursUnlockHref, form).Code
		return lock, lockCode, unlockCode
	}
	for _, role := range []string{"owner", "manager"} {
		lock, l, u := press(role, true)
		if l != http.StatusForbidden || u != http.StatusForbidden || len(lock.locks) != 0 || len(lock.unlocks) != 0 {
			t.Errorf("%s of a suspended business: lock %d, unlock %d after %d lock(s) and %d unlock(s); want 403, 403, none",
				role, l, u, len(lock.locks), len(lock.unlocks))
		}
	}
	lock, l, u := press("owner", false)
	if l != http.StatusSeeOther || u != http.StatusSeeOther || len(lock.locks) != 1 || len(lock.unlocks) != 1 {
		t.Errorf("NEGATIVE CONTROL: an owner not suspended: lock %d, unlock %d after %d lock(s) and %d unlock(s); want 303, 303, 1, 1",
			l, u, len(lock.locks), len(lock.unlocks))
	}
}

// TestWorkHours_AnAllPendingDayDrawsItsEmptyBucketBeforeTheLeaveBadge pins the card's named choice (M17-34, "punch
// beats leave", Q70): a home day whose every record is pending AND that holds leave draws "0h 0m" -- a record exists
// and waits -- and not the leave badge. The control: the same day without records draws the badge.
func TestWorkHours_AnAllPendingDayDrawsItsEmptyBucketBeforeTheLeaveBadge(t *testing.T) {
	day := whCells()[2]
	pending := day
	pending.Punched, pending.Raw, pending.Pending, pending.Leave = true, 2, 2, "annual"
	got := workHoursCellOf(pending, workhours.Row{}, day.Date, true)
	if got.Worked != "0h 0m" || got.Leave != "" {
		t.Errorf("an all-pending leave day: worked %q, leave %q; want \"0h 0m\" and no badge", got.Worked, got.Leave)
	}
	onlyLeave := day
	onlyLeave.Leave = "annual"
	if got := workHoursCellOf(onlyLeave, workhours.Row{}, day.Date, true); got.Worked != "" || got.Leave != "annual" {
		t.Errorf("CONTROL: a leave day without records: worked %q, leave %q; want the annual badge", got.Worked, got.Leave)
	}
}
