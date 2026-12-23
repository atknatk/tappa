package handler

// daycutoffweeklock_test.go -- M17-31 B2's gap: the business-day writers' week-lock refusals (a locked unit-week in the
// change's reach, a locker holding the unit key, a unit that moved under the write) answered a 500 with an error line.
// They are answers: weekLockAnswer's status, the lock's own sentence word for word (it names the week, and the unit when
// the session's unit list names it -- M17-31 Kabul 7f), no error line.

import (
	"bytes"
	"fmt"
	"html"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
)

// lockedOn is the domain's refusal of a write whose reach holds the locked week of monday, wrapped as the writers wrap it.
func lockedOn(monday workweek.Date) error {
	return fmt.Errorf("tenant: set the person's history: %w", &tenant.WeekLockedError{At: tenant.UnitWeek{Week: workweek.WeekOf(monday)}})
}

func TestBusinessDay_TheWeekLocksRefusalsAreAnswersNotFailures(t *testing.T) {
	nov2 := workweek.Date{Year: 2026, Month: 11, Day: 2}
	locked := lockedOn(nov2)
	for _, c := range []struct {
		unit, want string
	}{
		{"Valletta · Kitchen", "Week of 2 Nov at Valletta · Kitchen is locked."},
		{"", "Week of 2 Nov is locked."},
	} {
		if s := weekLockedSentence(locked, c.unit); s != c.want {
			t.Fatalf("PREMISE: the lock's sentence for unit %q is %q, want %q", c.unit, s, c.want)
		}
	}
	refusals := []struct {
		name   string
		err    error
		status int
		class  string
		hint   string
	}{
		{"a locked week", locked, http.StatusConflict, "week_locked", weekHintHeadOffice},
		{"a unit that moved under the write", fmt.Errorf("tenant: x: %w", tenant.ErrUnitChanged), http.StatusConflict, "unit_changed", ""},
		{"a locker holding the key", fmt.Errorf("tenant: x: %w", tenant.ErrUnitBusy), http.StatusServiceUnavailable, "unit_busy", ""},
	}
	person := uuid.New()
	presses := []struct {
		name string
		do   func(b *browser, days *fakeBusinessDays, err error) (int, string)
	}{
		{"history", func(b *browser, days *fakeBusinessDays, err error) (int, string) {
			days.datedErr = err
			rec := b.do(http.MethodPost, businessDayHistoryHref, url.Values{"id": {person.String()}, "from": {"2026-11-04"}, "cutoff": {"06:00"}})
			return rec.Code, rec.Body.String()
		}},
		{"exception", func(b *browser, days *fakeBusinessDays, err error) (int, string) {
			days.datedErr = err
			rec := b.do(http.MethodPost, businessDayExceptionHref, url.Values{"id": {person.String()}, "day": {"2026-11-04"}, "cutoff": {"06:00"}})
			return rec.Code, rec.Body.String()
		}},
		{"withdraw", func(b *browser, days *fakeBusinessDays, err error) (int, string) {
			days.datedErr = err
			rec := b.do(http.MethodPost, businessDayExceptionWithdrawHref, url.Values{"id": {person.String()}, "day": {"2026-11-04"}})
			return rec.Code, rec.Body.String()
		}},
		{"the tier's confirmed press", func(b *browser, days *fakeBusinessDays, err error) (int, string) {
			days.setErr = err
			rec := b.do(http.MethodPost, businessDayHref, url.Values{"level": {"person"}, "id": {person.String()}, "cutoff": {"06:00"}})
			if rec.Code != http.StatusOK {
				t.Fatalf("PREMISE: the review answered %d", rec.Code)
			}
			rec = b.do(http.MethodPost, businessDayApplyHref, formOf(t, htmlOf(t, rec), businessDayApplyHref))
			return rec.Code, rec.Body.String()
		}},
	}
	for _, p := range presses {
		for _, rf := range refusals {
			t.Run(p.name+"/"+rf.name, func(t *testing.T) {
				var logged bytes.Buffer
				days := &fakeBusinessDays{review: tenant.CutoffReview{SubjectID: person, Zone: "Europe/Malta", Business: 5 * time.Hour, Version: "inherit@0"}}
				b := dayBrowserLogging(t, adminRoleOwner, days, &fakeStaff{}, &fakeTrail{},
					slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug})))
				status, body := p.do(b, days, rf.err)
				if status != rf.status {
					t.Errorf("answered %d, want %d", status, rf.status)
				}
				want, _, sentence, _ := weekLockAnswer(rf.err, "")
				if want != rf.status {
					t.Fatalf("PREMISE: weekLockAnswer says %d", want)
				}
				if !strings.Contains(body, html.EscapeString(sentence)) {
					t.Errorf("the page does not carry the lock's sentence %q", sentence)
				}
				if rf.class == "week_locked" && !strings.Contains(body, html.EscapeString(weekLockedSentence(rf.err, ""))) {
					t.Errorf("the page does not carry weekLockedSentence")
				}
				if rf.hint != "" && !strings.Contains(body, html.EscapeString(rf.hint)) {
					t.Errorf("the owner's page does not say %q", rf.hint)
				}
				out := logged.String()
				if strings.Contains(out, "level=ERROR") {
					t.Errorf("a refusal logged an error:\n%s", out)
				}
				if !strings.Contains(out, "class="+rf.class) {
					t.Errorf("the refusal's line does not carry class=%s:\n%s", rf.class, out)
				}
			})
		}
	}

	// CONTROL: an unnamed failure is still the write-failed page and its error line.
	var logged bytes.Buffer
	days := &fakeBusinessDays{datedErr: fmt.Errorf("boom")}
	b := dayBrowserLogging(t, adminRoleOwner, days, &fakeStaff{}, &fakeTrail{}, slog.New(slog.NewTextHandler(&logged, nil)))
	rec := b.do(http.MethodPost, businessDayHistoryHref, url.Values{"id": {person.String()}, "from": {"2026-11-04"}, "cutoff": {"06:00"}})
	if rec.Code != http.StatusInternalServerError || !strings.Contains(logged.String(), "level=ERROR") {
		t.Errorf("CONTROL: an unnamed failure answered %d and logged %q", rec.Code, logged.String())
	}
}

// TestWeekLockProblem_TheMessageIsTheSentenceAndTheHintTheRoles: the page's message is weekLockAnswer's sentence word
// for word (for a locked week, weekLockedSentence, which names the week); the next step is unlocking for head office
// and asking head office for a branch manager; an error that is not the lock's is no answer here.
func TestWeekLockProblem_TheMessageIsTheSentenceAndTheHintTheRoles(t *testing.T) {
	locked := lockedOn(workweek.Date{Year: 2026, Month: 11, Day: 2})
	branch := adminauth.Resolved{Role: "manager", Scope: permission.Scope{Mode: permission.ModeLocations, Locations: []uuid.UUID{uuid.New()}}}
	for _, tc := range []struct {
		who   string
		admin adminauth.Resolved
		hint  string
	}{
		{"the owner", adminauth.Resolved{Role: "owner", Scope: permission.Scope{Mode: permission.ModeAll}}, weekHintHeadOffice},
		{"a head-office manager", adminauth.Resolved{Role: "manager", Scope: permission.Scope{Mode: permission.ModeAll}}, weekHintHeadOffice},
		{"a branch manager", branch, weekHintBranch},
	} {
		status, v, class, ok := weekLockProblem(tc.admin, locked, "Valletta")
		if !ok || status != http.StatusConflict || class != "week_locked" {
			t.Fatalf("%s: %d %q %v", tc.who, status, class, ok)
		}
		if v.Message != weekLockedSentence(locked, "Valletta") || !strings.Contains(v.Message, " at Valletta ") {
			t.Errorf("%s: the message %q is not weekLockedSentence %q", tc.who, v.Message, weekLockedSentence(locked, "Valletta"))
		}
		if !strings.HasSuffix(v.Hint, tc.hint) {
			t.Errorf("%s: the hint %q, want it to end %q", tc.who, v.Hint, tc.hint)
		}
	}
	for _, err := range []error{tenant.ErrUnitBusy, tenant.ErrUnitChanged} {
		_, v, _, ok := weekLockProblem(branch, err, "")
		_, _, sentence, _ := weekLockAnswer(err, "")
		if !ok || v.Message != sentence {
			t.Errorf("%v: message %q, want %q", err, v.Message, sentence)
		}
	}
	if _, _, _, ok := weekLockProblem(branch, fmt.Errorf("boom"), ""); ok {
		t.Error("an unnamed failure is answered as the lock's")
	}
}
