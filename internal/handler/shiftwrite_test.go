package handler

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/domain/leave"
	"github.com/atknatk/tappa/internal/domain/leaverules"
	"github.com/atknatk/tappa/internal/domain/shiftplan"
	"github.com/atknatk/tappa/internal/domain/shifts"
	"github.com/atknatk/tappa/internal/domain/workweek"
)

// fakeShifts records every ReplaceDays the panel makes and answers err.
type fakeShifts struct {
	mu    sync.Mutex
	calls []shifts.ReplaceDays
	err   error
}

func (f *fakeShifts) ReplaceDays(_ context.Context, _ shifts.Actor, cmd shifts.ReplaceDays) (shifts.Written, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, cmd)
	if f.err != nil {
		return shifts.Written{}, f.err
	}
	return shifts.Written{Entry: uuid.New()}, nil
}

func (f *fakeShifts) n() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func shiftPanel(t *testing.T, role string, suspended bool, f *fakeShifts) *browser {
	t.Helper()
	var more []AdminAuthOption
	if f != nil {
		more = append(more, ShiftPlan(f))
	}
	return claimPanelWith(t, claimAdmins(role, suspended), nil, newFakeLedger(), more...)
}

var (
	shiftTestPerson = uuid.MustParse("6f3c1d2a-0000-4000-8000-00000000e014")
	shiftTestVenue  = uuid.MustParse("6f3c1d2a-0000-4000-8000-00000000a014")
	shiftTestDept   = uuid.MustParse("6f3c1d2a-0000-4000-8000-00000000d014")
)

// shiftForm is a well-formed press: two dates, two slices, a department unit.
func shiftForm() url.Values {
	return url.Values{
		"employee": {shiftTestPerson.String()}, "location": {shiftTestVenue.String()}, "department": {shiftTestDept.String()},
		"date": {"2026-06-15", "2026-06-17"}, "start": {"08:00", "18:00"}, "end": {"12:00", "02:00"},
	}
}

// TestShiftWrite_ThePressReachesTheDomainParsed: a well-formed press is one ReplaceDays with the press's person, unit,
// dates and slices, answered 200 with the fragment's "Saved.".
func TestShiftWrite_ThePressReachesTheDomainParsed(t *testing.T) {
	f := &fakeShifts{}
	res := shiftPanel(t, "manager", false, f).do(http.MethodPost, shiftDaysHref, shiftForm())
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "Saved.") || f.n() != 1 {
		t.Fatalf("the press answered %d with %d call(s): %s", res.Code, f.n(), res.Body.String())
	}
	c := f.calls[0]
	if c.EmployeeID != shiftTestPerson || c.LocationID != shiftTestVenue || c.DepartmentID == nil || *c.DepartmentID != shiftTestDept {
		t.Errorf("the command names %s at (%s, %v)", c.EmployeeID, c.LocationID, c.DepartmentID)
	}
	if len(c.Dates) != 2 || c.Dates[1] != (workweek.Date{Year: 2026, Month: 6, Day: 17}) ||
		len(c.Slices) != 2 || c.Slices[1] != (shiftplan.Shift{Start: 18 * 60, End: 2 * 60}) {
		t.Errorf("the command carries %v and %v", c.Dates, c.Slices)
	}
}

// TestShiftWrite_TheBoundaryIsAnsweredBeforeTheDomain (step 0): a malformed press is 400 and never reaches the
// domain; a slice whose start is its end is 400 with PAGES §A.7.1's sentence.
func TestShiftWrite_TheBoundaryIsAnsweredBeforeTheDomain(t *testing.T) {
	for _, c := range []struct {
		name     string
		edit     func(url.Values)
		sentence string
	}{
		{"no person", func(v url.Values) { v.Del("employee") }, shiftSentenceUnreadable},
		{"no date", func(v url.Values) { v.Del("date") }, shiftSentenceUnreadable},
		{"eight dates", func(v url.Values) {
			v["date"] = []string{"2026-06-15", "2026-06-16", "2026-06-17", "2026-06-18", "2026-06-19", "2026-06-20", "2026-06-21", "2026-06-15"}
		}, shiftSentenceUnreadable},
		{"two weeks", func(v url.Values) { v["date"] = []string{"2026-06-21", "2026-06-22"} }, shiftSentenceUnreadable},
		{"a start without an end", func(v url.Values) { v["end"] = []string{"12:00"} }, shiftSentenceUnreadable},
		{"a time that is not HH:MM", func(v url.Values) { v["start"] = []string{"8", "18:00"} }, shiftSentenceUnreadable},
		{"start = end", func(v url.Values) { v["start"], v["end"] = []string{"09:00"}, []string{"09:00"} }, shiftSentenceSameEnds},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := &fakeShifts{}
			form := shiftForm()
			c.edit(form)
			res := shiftPanel(t, "owner", false, f).do(http.MethodPost, shiftDaysHref, form)
			if res.Code != http.StatusBadRequest || !strings.Contains(res.Body.String(), c.sentence) || f.n() != 0 {
				t.Errorf("answered %d with %d call(s): %s", res.Code, f.n(), res.Body.String())
			}
		})
	}
	if shiftSentenceSameEnds != "Each shift must have different start and end times." {
		t.Errorf("the zero-length sentence drifted from PAGES §A.7.1: %q", shiftSentenceSameEnds)
	}
}

// TestShiftWrite_EveryRefusalHasItsStatusAndSentence: the card's statuses and sentences -- the lock 403 naming its
// week (HR-REF §2.5), a clash with another unit 409 naming the unit, the time and the date (Q85 (a)), the write's own
// overlap 409, the unknown (or out-of-scope) unit and the unknown person 404, the mismatched pair 400, a scope that
// cannot be read 503 (writeFailed's rule), anything else 500.
func TestShiftWrite_EveryRefusalHasItsStatusAndSentence(t *testing.T) {
	week := workweek.WeekOf(workweek.Date{Year: 2026, Month: 6, Day: 17})
	for _, c := range []struct {
		name     string
		err      error
		status   int
		sentence string
	}{
		{"the lock", &shifts.WeekLockedError{Week: week}, http.StatusForbidden, "The schedule for the week of 2026-06-15 is locked."},
		{"the lock, wrapped", fmt.Errorf("x: %w", &shifts.WeekLockedError{Week: week}), http.StatusForbidden, "The schedule for the week of 2026-06-15 is locked."},
		{"another unit's row", &shifts.ClashError{Date: workweek.Date{Year: 2026, Month: 6, Day: 1}, Venue: "Sliema", Department: "Kitchen",
			Shift: shiftplan.Shift{Start: 17 * 60, End: 23 * 60}}, http.StatusConflict,
			"This employee already has a shift at Sliema · Kitchen from 17:00 to 23:00 on 2026-06-01."},
		{"another venue's row", &shifts.ClashError{Date: workweek.Date{Year: 2026, Month: 6, Day: 1}, Venue: "Sliema",
			Shift: shiftplan.Shift{Start: 17 * 60, End: 23 * 60}}, http.StatusConflict,
			"This employee already has a shift at Sliema from 17:00 to 23:00 on 2026-06-01."},
		{"the write's own overlap", shifts.ErrSelfOverlap, http.StatusConflict, "Shift rows overlap each other."},
		{"outside the employment", &shifts.EmploymentError{Date: workweek.Date{Year: 2026, Month: 6, Day: 21}}, http.StatusConflict, "2026-06-21 is outside this person"},
		{"the unknown unit", shifts.ErrUnknownUnit, http.StatusNotFound, shiftSentenceUnknownUnit},
		{"the unknown person", shifts.ErrUnknownPerson, http.StatusNotFound, shiftSentenceNoPerson},
		{"the mismatched pair", shifts.ErrUnitMismatch, http.StatusBadRequest, shiftSentenceMismatch},
		{"the scope unreadable", adminauth.ScopeUnavailable(errors.New("timeout")), http.StatusServiceUnavailable, shiftSentenceUnavailable},
		{"anything else", errors.New("boom"), http.StatusInternalServerError, shiftSentenceFailed},
		// The label arm's (M17-23).
		{"another unit's label, in view", &leave.LabelClashError{Date: workweek.Date{Year: 2026, Month: 6, Day: 15}, Venue: "Sliema",
			Department: "Kitchen", Code: leaverules.Sick}, http.StatusConflict, "2026-06-15 already has Sick Leave at Sliema · Kitchen."},
		{"another unit's label, out of view", &leave.LabelClashError{Date: workweek.Date{Year: 2026, Month: 6, Day: 15}, Venue: "Sliema"},
			http.StatusConflict, "2026-06-15 is already marked at Sliema."},
		{"real leave on the day", leave.ErrRealLeaveOnDay, http.StatusConflict, shiftSentenceRealLeave},
		{"the commit-time overlap belt", fmt.Errorf("x: %w", leave.ErrOverlap), http.StatusConflict, shiftSentenceRealLeave},
		{"a cover person's label", leave.ErrLabelOutOfView, http.StatusForbidden, shiftSentenceLabelOutOfView},
		{"the annual counter", &leave.AnnualPlanError{Year: 2026, Allowance: 24, Used: 24}, http.StatusBadRequest,
			"Annual leave can be planned for at most 24 days in 2026, and 24 are already planned or used."},
		{"a typed gate", &leave.GateError{Reason: leaverules.ReasonWeeklyOffCap}, http.StatusBadRequest, leaveGateSentences[leaverules.ReasonWeeklyOffCap]},
		{"a withheld gate", leave.ErrGateWithheld, http.StatusBadRequest, leaveSentenceWithheld},
		{"no label service", shifts.ErrNoLabels, http.StatusServiceUnavailable, shiftSentenceNoLabels},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := &fakeShifts{err: c.err}
			res := shiftPanel(t, "manager", false, f).do(http.MethodPost, shiftDaysHref, shiftForm())
			if res.Code != c.status || !strings.Contains(res.Body.String(), html.EscapeString(c.sentence)) || f.n() != 1 {
				t.Errorf("answered %d with %d call(s), want %d with %q: %s", res.Code, f.n(), c.status, c.sentence, res.Body.String())
			}
			if strings.Contains(res.Body.String(), "Saved.") {
				t.Error("a refusal says Saved.")
			}
		})
	}
}

// TestShiftWrite_ASuspendedBusinessIsRefused (ADR 0025 §3): the POST is on mountWriting's main group -- 403 for
// both roles, and the domain is never asked.
func TestShiftWrite_ASuspendedBusinessIsRefused(t *testing.T) {
	for _, role := range []string{"owner", "manager"} {
		f := &fakeShifts{}
		res := shiftPanel(t, role, true, f).do(http.MethodPost, shiftDaysHref, shiftForm())
		if res.Code != http.StatusForbidden || f.n() != 0 {
			t.Errorf("%s: a suspended business's press answered %d after %d call(s), want 403 and none", role, res.Code, f.n())
		}
	}
}

// TestShiftWrite_WithoutTheServiceNothingIsWritten: no ShiftPlan option -- 503, the fragment's sentence.
func TestShiftWrite_WithoutTheServiceNothingIsWritten(t *testing.T) {
	res := shiftPanel(t, "owner", false, nil).do(http.MethodPost, shiftDaysHref, shiftForm())
	if res.Code != http.StatusServiceUnavailable || !strings.Contains(res.Body.String(), shiftSentenceUnavailable) {
		t.Errorf("answered %d: %s", res.Code, res.Body.String())
	}
}

// TestShiftWrite_TheRouteIsScoped: the inventory classifies the POST as scoped (M17-04's class 2) -- a branch manager
// reaches the handler, and the domain checks the unit inside the write.
func TestShiftWrite_TheRouteIsScoped(t *testing.T) {
	if got := panelRouteScopes[routeKey(http.MethodPost, shiftDaysHref)]; got != scopeScoped {
		t.Errorf("POST %s is %s, want scoped", shiftDaysHref, got)
	}
}

// TestShiftWrite_TheLabelReachesTheDomain (M17-23): a press with a label and no slice is one ReplaceDays carrying the
// label; the label field's words are the domain's to judge (a label with a slice is ErrInvalid there -- shifts'
// TestReplaceDays_ALabelAndSlicesTogetherAreInvalid).
func TestShiftWrite_TheLabelReachesTheDomain(t *testing.T) {
	f := &fakeShifts{}
	form := shiftForm()
	form.Del("start")
	form.Del("end")
	form.Set("label", "weekly_off")
	res := shiftPanel(t, "manager", false, f).do(http.MethodPost, shiftDaysHref, form)
	if res.Code != http.StatusOK || f.n() != 1 {
		t.Fatalf("the label press answered %d with %d call(s): %s", res.Code, f.n(), res.Body.String())
	}
	if c := f.calls[0]; c.Label != shifts.LabelWeeklyOff || len(c.Slices) != 0 || len(c.Dates) != 2 {
		t.Errorf("the command carries label %q, %d slice(s), %d date(s)", c.Label, len(c.Slices), len(c.Dates))
	}
	form.Set("start", "09:00")
	form.Set("end", "17:00")
	if res := shiftPanel(t, "manager", false, &fakeShifts{}).do(http.MethodPost, shiftDaysHref, form); res.Code != http.StatusBadRequest {
		t.Errorf("a label with a slice answered %d, want 400", res.Code)
	}
}

// TestShiftWrite_TheRealLeaveSentenceIsNeutral (M17-23 round 2): the 409 for a day that holds a record no longer
// only planned covers a Work Hours record AND a label submitted (pending) or confirmed since, so it names neither
// Work Hours nor a state. The sentence is pinned, not read from the constant twice.
func TestShiftWrite_TheRealLeaveSentenceIsNeutral(t *testing.T) {
	if shiftSentenceRealLeave != "This day already has leave that is approved or waiting for approval." {
		t.Errorf("the real-leave sentence: %q", shiftSentenceRealLeave)
	}
	if strings.Contains(shiftSentenceRealLeave, "Work Hours") {
		t.Errorf("the real-leave sentence names Work Hours: %q", shiftSentenceRealLeave)
	}
}

// TestShiftWrite_TheLogCarriesNoLabelSentence (M17-20's log rule; M17-23): the label arm's refusals name a type (an
// in-view clash) or a count (the annual counter); the log line carries the status alone -- no type word, no number
// of the sentence, no reason key.
func TestShiftWrite_TheLogCarriesNoLabelSentence(t *testing.T) {
	for _, c := range []struct {
		err    error
		shown  string
		hidden []string
	}{
		{&leave.LabelClashError{Date: workweek.Date{Year: 2026, Month: 6, Day: 15}, Venue: "Sliema", Code: leaverules.Maternity},
			"Maternity Leave", []string{"maternity", "sliema", "2026-06-15"}},
		{&leave.AnnualPlanError{Year: 2026, Allowance: 9173, Used: 9284}, "at most 9173 days", []string{"annual", "9173", "9284"}},
		{&leave.GateError{Reason: leaverules.ReasonSickLimit}, "sick leave limit", []string{"sick", "limit"}},
	} {
		var buf bytes.Buffer
		h, err := NewAdminAuth(claimAdmins("owner", false), &fakeTrail{}, newFakeLedger(), newFakeLedger(), &fakeReviewer{}, &fakeStaff{},
			&fakeInviter{}, &fakeVenues{}, &fakePlaques{}, &fakeRecorder{}, newFakeRules(), newFakeScribe(), newFakeBooks(), newFakeAccount(),
			newFakeBrands(), newFakeBrandWriter(), nil, &fakeNotices{}, adminTestConfig(), slog.New(slog.NewTextHandler(&buf, nil)),
			ShiftPlan(&fakeShifts{err: c.err}))
		if err != nil {
			t.Fatalf("NewAdminAuth: %v", err)
		}
		r := chi.NewRouter()
		h.Mount(r)
		registerPanel(r, h)
		b := newBrowser(t, r)
		b.cookies[adminauth.CookieName] = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
		res := b.do(http.MethodPost, shiftDaysHref, shiftForm())
		if !strings.Contains(res.Body.String(), c.shown) {
			t.Fatalf("PREMISE: answered %d without %q: %s", res.Code, c.shown, res.Body.String())
		}
		out := strings.ToLower(buf.String())
		if !strings.Contains(out, "panel shift write refused") {
			t.Fatalf("PREMISE: no refusal line: %s", out)
		}
		for _, h := range c.hidden {
			if strings.Contains(out, h) {
				t.Errorf("the log carries %q: %s", h, out)
			}
		}
	}
}
