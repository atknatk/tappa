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
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
)

// fakeLeave records every call the panel makes and answers err.
type fakeLeave struct {
	mu      sync.Mutex
	marks   []leave.MarkCmd
	ids     []uuid.UUID
	decides []leave.DecideCmd
	err     error
	decided leave.Decided
	// pendingMark: Mark answers a record born pending (a branch's crediting leave, Q90 (b)).
	pendingMark bool
}

func (f *fakeLeave) Mark(_ context.Context, _ leave.Actor, cmd leave.MarkCmd) (leave.Marked, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.marks = append(f.marks, cmd)
	if f.err != nil {
		return leave.Marked{}, f.err
	}
	if f.pendingMark {
		return leave.Marked{RecordID: uuid.New(), Status: leaverules.Pending}, nil
	}
	return leave.Marked{RecordID: uuid.New(), Status: leaverules.Approved}, nil
}

func (f *fakeLeave) Confirm(_ context.Context, _ leave.Actor, id uuid.UUID) (leaverules.Status, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ids = append(f.ids, id)
	return leaverules.Pending, f.err
}

func (f *fakeLeave) Cancel(_ context.Context, _ leave.Actor, id uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ids = append(f.ids, id)
	return f.err
}

func (f *fakeLeave) Decide(_ context.Context, _ leave.Actor, cmd leave.DecideCmd) (leave.Decided, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.decides = append(f.decides, cmd)
	return f.decided, f.err
}

func (f *fakeLeave) n() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.marks) + len(f.ids) + len(f.decides)
}

// leaveAdmins is claimAdmins with a scope: a branch manager when scope is 'locations'.
func leaveAdmins(role string, scope permission.Scope, suspended bool) *fakeAdmins {
	admins := claimAdmins(role, suspended)
	inner := admins.verify
	admins.verify = func() (adminauth.Resolved, error) {
		r, err := inner()
		r.Scope = scope
		return r, err
	}
	return admins
}

var (
	leaveHeadScope   = permission.Scope{Mode: permission.ModeAll}
	leaveBranchScope = permission.Scope{Mode: permission.ModeLocations, Locations: []uuid.UUID{uuid.MustParse("6f3c1d2a-0000-4000-8000-00000000a022")}}
	leaveTestPerson  = uuid.MustParse("6f3c1d2a-0000-4000-8000-00000000e022")
	leaveTestRecord  = uuid.MustParse("6f3c1d2a-0000-4000-8000-00000000f022")
)

func leavePanel(t *testing.T, role string, scope permission.Scope, suspended bool, f *fakeLeave) *browser {
	t.Helper()
	var more []AdminAuthOption
	if f != nil {
		more = append(more, LeaveWrites(f))
	}
	return claimPanelWith(t, leaveAdmins(role, scope, suspended), nil, newFakeLedger(), more...)
}

func leaveMarkForm() url.Values {
	return url.Values{"employee": {leaveTestPerson.String()}, "code": {"sick"}, "from": {"2027-03-01"}}
}

func leaveRecordForm() url.Values { return url.Values{"record": {leaveTestRecord.String()}} }

func leaveDecideForm() url.Values {
	return url.Values{"record": {leaveTestRecord.String()}, "decision": {"approve"}}
}

// TestLeaveWrite_ThePressesReachTheDomainParsed: each well-formed press is one call with the press's values.
func TestLeaveWrite_ThePressesReachTheDomainParsed(t *testing.T) {
	f := &fakeLeave{}
	b := leavePanel(t, "owner", leaveHeadScope, false, f)
	if res := b.do(http.MethodPost, leaveMarkHref, leaveMarkForm()); res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "Saved.") {
		t.Fatalf("mark: %d %s", res.Code, res.Body.String())
	}
	if c := f.marks[0]; c.EmployeeID != leaveTestPerson || c.Code != leaverules.Sick || c.From != (workweek.Date{Year: 2027, Month: 3, Day: 1}) || c.Through != c.From {
		t.Errorf("the mark command: %+v", c)
	}
	if res := b.do(http.MethodPost, leaveConfirmHref, leaveRecordForm()); res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "head office") {
		t.Errorf("confirm (pending): %d %s", res.Code, res.Body.String())
	}
	if res := b.do(http.MethodPost, leaveCancelHref, leaveRecordForm()); res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "Removed.") {
		t.Errorf("cancel: %d %s", res.Code, res.Body.String())
	}
	f.decided = leave.Decided{Failed: []leave.Failed{{ID: leaveTestRecord, Reason: leave.FailWrittenByYou}}}
	res := b.do(http.MethodPost, leaveDecideHref, leaveDecideForm())
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "Decided 0 of 1.") || !strings.Contains(res.Body.String(), html.EscapeString(leaveSentenceWrittenBy)) {
		t.Errorf("decide: %d %s", res.Code, res.Body.String())
	}
	if len(f.ids) != 2 || f.ids[0] != leaveTestRecord || len(f.decides) != 1 || !f.decides[0].Approve {
		t.Errorf("the calls: %v %v", f.ids, f.decides)
	}
}

// TestLeaveWrite_OneDayReachesTheDomain (M17-22 round 2): a through equal to from is the one day, and reaches it.
func TestLeaveWrite_OneDayReachesTheDomain(t *testing.T) {
	f := &fakeLeave{}
	form := url.Values{"employee": {leaveTestPerson.String()}, "code": {"sick"}, "from": {"2027-03-01"}, "through": {"2027-03-01"}}
	if res := leavePanel(t, "owner", leaveHeadScope, false, f).do(http.MethodPost, leaveMarkHref, form); res.Code != http.StatusOK || f.n() != 1 {
		t.Errorf("answered %d with %d call(s)", res.Code, f.n())
	}
}

// TestLeaveWrite_TheBoundaryIsAnsweredBeforeTheDomain: a malformed press is 400 and never reaches the domain.
func TestLeaveWrite_TheBoundaryIsAnsweredBeforeTheDomain(t *testing.T) {
	ids := func(n int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = uuid.NewString()
		}
		return out
	}
	for _, c := range []struct {
		name string
		href string
		form url.Values
	}{
		{"mark: an unknown code", leaveMarkHref, url.Values{"employee": {leaveTestPerson.String()}, "code": {"holiday"}, "from": {"2027-03-01"}}},
		{"mark: 367 days", leaveMarkHref, url.Values{"employee": {leaveTestPerson.String()}, "code": {"sick"}, "from": {"2027-01-01"}, "through": {"2028-01-02"}}},
		// The panel sends one day (M17-22 round 2): a range the domain would take is refused at the door.
		{"mark: two days", leaveMarkHref, url.Values{"employee": {leaveTestPerson.String()}, "code": {"sick"}, "from": {"2027-03-01"}, "through": {"2027-03-02"}}},
		{"mark: a repeated from", leaveMarkHref, url.Values{"employee": {leaveTestPerson.String()}, "code": {"sick"}, "from": {"2027-03-01", "2027-03-02"}}},
		{"mark: a repeated through", leaveMarkHref, url.Values{"employee": {leaveTestPerson.String()}, "code": {"sick"}, "from": {"2027-03-01"}, "through": {"2027-03-01", "2027-03-02"}}},
		{"confirm: no id", leaveConfirmHref, url.Values{}},
		{"cancel: a bad id", leaveCancelHref, url.Values{"record": {"nope"}}},
		{"decide: a repeated id", leaveDecideHref, url.Values{"record": {leaveTestRecord.String(), leaveTestRecord.String()}, "decision": {"approve"}}},
		{"decide: 101 ids", leaveDecideHref, url.Values{"record": ids(101), "decision": {"approve"}}},
		{"decide: a rejection without a reason", leaveDecideHref, url.Values{"record": {leaveTestRecord.String()}, "decision": {"reject"}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := &fakeLeave{}
			res := leavePanel(t, "owner", leaveHeadScope, false, f).do(http.MethodPost, c.href, c.form)
			if res.Code != http.StatusBadRequest || f.n() != 0 || !strings.Contains(res.Body.String(), html.EscapeString(leaveSentenceUnreadable)) {
				t.Errorf("answered %d with %d call(s): %s", res.Code, f.n(), res.Body.String())
			}
		})
	}
}

// TestLeaveWrite_EveryRefusalHasItsStatusAndSentence: the card's statuses and sentences.
func TestLeaveWrite_EveryRefusalHasItsStatusAndSentence(t *testing.T) {
	for _, c := range []struct {
		name     string
		err      error
		status   int
		sentence string
	}{
		{"type off", leave.ErrTypeOff, http.StatusBadRequest, leaveSentenceTypeOff},
		{"unknown person", leave.ErrUnknownPerson, http.StatusNotFound, leaveSentenceNoPerson},
		{"archived", leave.ErrArchived, http.StatusConflict, leaveSentenceArchived},
		{"outside employment", &leave.EmploymentError{Date: workweek.Date{Year: 2027, Month: 3, Day: 2}}, http.StatusConflict, "2027-03-02 is outside this person's employment."},
		{"out of view", leave.ErrDaysOutOfView, http.StatusForbidden, leaveSentenceOutOfView},
		{"own row", leave.ErrOwnRow, http.StatusForbidden, leaveSentenceOwnRow},
		{"punches", leave.ErrPunchesOnDay, http.StatusConflict, leaveSentencePunches},
		{"overlap named", &leave.OverlapError{Code: leaverules.Sick}, http.StatusConflict, "This day already has Sick Leave: confirm or remove it first."},
		{"overlap, wrapped", fmt.Errorf("x: %w", &leave.OverlapError{Code: leaverules.WeeklyOff}), http.StatusConflict, "This day already has Weekly Off: confirm or remove it first."},
		{"overlap typeless", leave.ErrOverlap, http.StatusConflict, leaveSentenceOverlap},
		{"gate", &leave.GateError{Reason: leaverules.ReasonSickLimit}, http.StatusBadRequest, "These days go past the sick leave limit."},
		{"gate withheld", fmt.Errorf("x: %w", leave.ErrGateWithheld), http.StatusBadRequest, leaveSentenceWithheld},
		{"unknown record", leave.ErrUnknownRecord, http.StatusNotFound, leaveSentenceNoRecord},
		{"not planned", leave.ErrNotPlanned, http.StatusConflict, leaveSentenceNotPlanned},
		{"not live", leave.ErrNotLive, http.StatusConflict, leaveSentenceNotLive},
		{"head office only", leave.ErrHeadOfficeOnly, http.StatusForbidden, leaveSentenceHeadOffice},
		{"written by you", leave.ErrWrittenByYou, http.StatusForbidden, leaveSentenceWrittenBy},
		{"scope unreadable", adminauth.ScopeUnavailable(errors.New("timeout")), http.StatusServiceUnavailable, leaveSentenceUnavailable},
		{"anything else", errors.New("boom"), http.StatusInternalServerError, leaveSentenceFailed},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := &fakeLeave{err: c.err}
			res := leavePanel(t, "owner", leaveHeadScope, false, f).do(http.MethodPost, leaveMarkHref, leaveMarkForm())
			if res.Code != c.status || !strings.Contains(res.Body.String(), html.EscapeString(c.sentence)) || f.n() != 1 {
				t.Errorf("answered %d with %d call(s), want %d with %q: %s", res.Code, f.n(), c.status, c.sentence, res.Body.String())
			}
		})
	}
	for r := leaverules.ReasonWeekLocked; r <= leaverules.ReasonMaternityLimit; r++ {
		if leaveGateSentences[r] == "" {
			t.Errorf("the gate's reason %s has no sentence", r)
		}
	}
}

// TestLeaveWrite_TheLogCarriesNoSentence (M17-20's log rule): a refusal's log line has its status and its closed
// class, never the sentence (an overlap's names the type) nor a gate's reason key (a limit's names the type).
func TestLeaveWrite_TheLogCarriesNoSentence(t *testing.T) {
	for _, c := range []struct {
		err   error
		shown string
		class string
	}{
		{&leave.OverlapError{Code: leaverules.Maternity}, "Maternity Leave", "class=overlap"},
		{&leave.GateError{Reason: leaverules.ReasonMaternityLimit}, "maternity leave limit", "class=gate "},
	} {
		var buf bytes.Buffer
		h, err := NewAdminAuth(leaveAdmins("owner", leaveHeadScope, false), &fakeTrail{}, newFakeLedger(), newFakeLedger(), &fakeReviewer{}, &fakeStaff{},
			&fakeInviter{}, &fakeVenues{}, &fakePlaques{}, &fakeRecorder{}, newFakeRules(), newFakeScribe(), newFakeBooks(), newFakeAccount(),
			newFakeBrands(), newFakeBrandWriter(), nil, &fakeNotices{}, adminTestConfig(), slog.New(slog.NewTextHandler(&buf, nil)),
			LeaveWrites(&fakeLeave{err: c.err}))
		if err != nil {
			t.Fatalf("NewAdminAuth: %v", err)
		}
		r := chi.NewRouter()
		h.Mount(r)
		registerPanel(r, h)
		b := newBrowser(t, r)
		b.cookies[adminauth.CookieName] = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
		res := b.do(http.MethodPost, leaveMarkHref, leaveMarkForm())
		if !strings.Contains(res.Body.String(), c.shown) {
			t.Fatalf("PREMISE: answered %d without %q: %s", res.Code, c.shown, res.Body.String())
		}
		if out := buf.String(); strings.Contains(strings.ToLower(out), "maternity") || !strings.Contains(out, c.class) {
			t.Errorf("the log line: %s", out)
		}
	}
}

// TestLeaveWrite_ASuspendedBusinessIsRefused (ADR 0025 §3): the four POSTs are on mountWriting's main group.
func TestLeaveWrite_ASuspendedBusinessIsRefused(t *testing.T) {
	for _, role := range []string{"owner", "manager"} {
		for href, form := range map[string]url.Values{leaveMarkHref: leaveMarkForm(), leaveConfirmHref: leaveRecordForm(),
			leaveCancelHref: leaveRecordForm(), leaveDecideHref: leaveDecideForm()} {
			f := &fakeLeave{}
			res := leavePanel(t, role, leaveHeadScope, true, f).do(http.MethodPost, href, form)
			if res.Code != http.StatusForbidden || f.n() != 0 {
				t.Errorf("%s %s: a suspended business's press answered %d after %d call(s), want 403 and none", role, href, res.Code, f.n())
			}
		}
	}
}

// TestLeaveWrite_WithoutTheServiceNothingIsWritten: no LeaveWrites option -- 503.
func TestLeaveWrite_WithoutTheServiceNothingIsWritten(t *testing.T) {
	res := leavePanel(t, "owner", leaveHeadScope, false, nil).do(http.MethodPost, leaveMarkHref, leaveMarkForm())
	if res.Code != http.StatusServiceUnavailable || !strings.Contains(res.Body.String(), html.EscapeString(leaveSentenceUnavailable)) {
		t.Errorf("answered %d: %s", res.Code, res.Body.String())
	}
}

// TestLeaveWrite_TheRoutesAreClassified: mark, confirm and cancel are scoped; the decision is head office's, so a
// branch manager meets the gate's head-office page and the domain is never asked.
func TestLeaveWrite_TheRoutesAreClassified(t *testing.T) {
	for _, href := range []string{leaveMarkHref, leaveConfirmHref, leaveCancelHref} {
		if got := panelRouteScopes[routeKey(http.MethodPost, href)]; got != scopeScoped {
			t.Errorf("POST %s is %s, want scoped", href, got)
		}
	}
	if got := panelRouteScopes[routeKey(http.MethodPost, leaveDecideHref)]; got != scopeHeadOffice {
		t.Errorf("POST %s is %s, want head-office", leaveDecideHref, got)
	}
	f := &fakeLeave{}
	res := leavePanel(t, "manager", leaveBranchScope, false, f).do(http.MethodPost, leaveDecideHref, leaveDecideForm())
	if res.Code != http.StatusForbidden || f.n() != 0 {
		t.Errorf("a branch manager's decision answered %d after %d call(s), want 403 and none", res.Code, f.n())
	}
	// CONTROL: the same branch manager reaches the scoped mark.
	f = &fakeLeave{}
	if res := leavePanel(t, "manager", leaveBranchScope, false, f).do(http.MethodPost, leaveMarkHref, leaveMarkForm()); res.Code != http.StatusOK || f.n() != 1 {
		t.Errorf("CONTROL: a branch manager's mark answered %d after %d call(s)", res.Code, f.n())
	}
}
