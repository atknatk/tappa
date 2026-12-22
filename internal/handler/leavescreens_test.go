package handler

import (
	"bytes"
	"context"
	"errors"
	"html"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/a-h/templ"
	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/leave"
	"github.com/atknatk/tappa/internal/domain/leaverules"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/web/templates/components"
)

// fakeLeaveScreens records the leave screens' calls and answers what it holds.
type fakeLeaveScreens struct {
	mu      sync.Mutex
	card    leave.AnnualCard
	pending leave.Pending
	err     error
	adds    []leave.EntitlementCmd
	deletes [][2]uuid.UUID
	reads   int
	// rejected is RejectedLeave's answer; rejectedAsked its ranges.
	rejected      []leave.Rejected
	rejectedAsked []workweek.Range
	rejectedErr   error
}

func (f *fakeLeaveScreens) AnnualCard(_ context.Context, _ leave.Actor, _ uuid.UUID, _ time.Time) (leave.AnnualCard, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads++
	return f.card, f.err
}

func (f *fakeLeaveScreens) RejectedLeave(_ context.Context, _ leave.Actor, _ uuid.UUID, r workweek.Range) ([]leave.Rejected, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rejectedAsked = append(f.rejectedAsked, r)
	if f.rejectedErr != nil {
		return f.rejected, f.rejectedErr
	}
	return f.rejected, f.err
}

func (f *fakeLeaveScreens) AddEntitlement(_ context.Context, _ leave.Actor, cmd leave.EntitlementCmd) (uuid.UUID, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.adds = append(f.adds, cmd)
	return uuid.New(), f.err
}

func (f *fakeLeaveScreens) DeleteEntitlement(_ context.Context, _ leave.Actor, employee, id uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deletes = append(f.deletes, [2]uuid.UUID{employee, id})
	return f.err
}

func (f *fakeLeaveScreens) PendingLeave(_ context.Context, _ leave.Actor) (leave.Pending, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads++
	return f.pending, f.err
}

func (f *fakeLeaveScreens) writes() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.adds) + len(f.deletes)
}

// renderComponent renders c to a string.
func renderComponent(t *testing.T, c templ.Component) string {
	t.Helper()
	var buf bytes.Buffer
	if err := c.Render(context.Background(), &buf); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

// ------------------------------------------------------------------ the quick-leave component --

// quickDayTypes is leave.DayTypes as editor.go's dayTypesOf draws it for head office over f: the gate's six choices
// (every reason is head office's to see) and the three badges.
func quickDayTypes(f leaverules.Facts) leave.DayTypes {
	limit := leaverules.Limit{Full: 15, Half: 36}
	d := leave.DayTypes{Markable: true, Active: f.Active, SickLimit: limit, WeeklyOffCap: f.WeeklyOffCap,
		Annual:    leaverules.AnnualBadge(f.Staffing, f.Annual, 3),
		Sick:      leaverules.SickBadge(f.Staffing, f.Sick, limit),
		Maternity: leaverules.MaternityBadge(f.Staffing, f.Maternity),
	}
	for _, c := range leaverules.Gate(f) {
		d.Types = append(d.Types, leave.DayType{Code: c.Code, Open: c.Enabled, Reason: c.Reason})
	}
	return d
}

// quickFullTime is leaverules' gate test's full-time person: the preset cap, annual 4/14, nothing else used.
func quickFullTime() leaverules.Facts {
	return leaverules.Facts{
		Context: leaverules.Actual, Staffing: leaverules.FullTime, WeeklyOffCap: 2,
		Annual:    leaverules.AnnualUsage{Allowance: 14, Used: 4},
		Sick:      leaverules.Usage{Code: leaverules.Sick, NextTier: leaverules.Full},
		Maternity: leaverules.Usage{Code: leaverules.Maternity, NextTier: leaverules.Full},
	}
}

var quickDay = workweek.Date{Year: 2027, Month: 3, Day: 1}

// quickButtons reads the rendered component's six buttons: code -> pressable.
func quickButtons(t *testing.T, out string) map[string]bool {
	t.Helper()
	got := map[string]bool{}
	for _, part := range strings.Split(out, "<button")[1:] {
		head := part[:strings.Index(part, ">")]
		i := strings.Index(head, `data-leave-code="`)
		if i < 0 {
			continue
		}
		code := head[i+len(`data-leave-code="`):]
		code = code[:strings.Index(code, `"`)]
		got[code] = !strings.Contains(head, " disabled")
	}
	if len(got) != 6 {
		t.Fatalf("the component drew %d day-type button(s), want 6:\n%s", len(got), out)
	}
	return got
}

// TestLeaveQuick_TheGateTableIsDrawn is LG-01…06 on the component (M17-25): the buttons' states, the reasons line and
// the badges are M17-21's values (leaverules.Gate and the badges), drawn by the template.
func TestLeaveQuick_TheGateTableIsDrawn(t *testing.T) {
	open := func(codes ...string) map[string]bool {
		m := map[string]bool{"weekly_off": false, "day_off": false, "annual": false, "unpaid": false, "sick": false, "maternity": false}
		for _, c := range codes {
			m[c] = true
		}
		return m
	}
	tests := []struct {
		name    string
		edit    func(f *leaverules.Facts)
		open    map[string]bool
		reasons string
		has     []string
		hasNot  []string
	}{
		{"LG-01 full time with annual left", func(*leaverules.Facts) {},
			open("weekly_off", "annual", "sick", "maternity"), "Unpaid opens once annual leave is used up",
			[]string{">4/14<", html.EscapeString(shiftAnnualHint)}, []string{"shift-count--amber", "shift-count--red", "Only Day Off"}},
		{"LG-02 annual used up and the weekly-off cap reached", func(f *leaverules.Facts) {
			f.Annual = leaverules.AnnualUsage{Allowance: 14, Used: 14}
			f.WeeklyOffs = 2
		}, open("unpaid", "sick", "maternity"), "Weekly offs full this week · Annual leave used up",
			[]string{">14/14<", "shift-count--red"}, nil},
		{"LG-03 not full time: only Day Off", func(f *leaverules.Facts) { f.Staffing = leaverules.NotFullTime },
			open("day_off"), "Only Day Off for staff who aren't full time", nil, []string{"shift-count"}},
		{"LG-04 sick in the half-pay tier is still allowed", func(f *leaverules.Facts) {
			f.Sick = leaverules.Usage{Code: leaverules.Sick, FullUsed: 15, HalfUsed: 3, NextTier: leaverules.Half}
		}, open("weekly_off", "annual", "sick", "maternity"), "Unpaid opens once annual leave is used up",
			[]string{html.EscapeString(shiftEditHalfPay)}, nil},
		{"LG-05 (a) sick limit reached", func(f *leaverules.Facts) {
			f.Sick = leaverules.Usage{Code: leaverules.Sick, FullUsed: 15, HalfUsed: 36, NextTier: leaverules.None, Blocked: true}
		}, open("weekly_off", "annual", "unpaid", "maternity"), "Sick leave limit reached", []string{">51/51<", "shift-count--red"}, nil},
		{"LG-05 (b) maternity blocked", func(f *leaverules.Facts) {
			f.Maternity = leaverules.Usage{Code: leaverules.Maternity, FullUsed: 98, NextTier: leaverules.None, Blocked: true}
		}, open("weekly_off", "annual", "unpaid", "sick"), "Maternity leave used", nil, nil},
		{"LG-06 sick badge and the half-pay notice", func(f *leaverules.Facts) {
			f.Sick = leaverules.Usage{Code: leaverules.Sick, FullUsed: 15, HalfUsed: 3, NextTier: leaverules.Half}
		}, open("weekly_off", "annual", "sick", "maternity"), "Unpaid opens once annual leave is used up",
			[]string{">18/51<", "shift-count--amber", "15 full-pay and 3 half-pay sick days used", html.EscapeString(shiftEditHalfPay)}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := quickFullTime()
			tt.edit(&f)
			out := renderComponent(t, components.LeaveQuick(leaveQuickView(leave.QuickLeave{DayTypes: quickDayTypes(f)}, leaveTestPerson, quickDay)))
			got := quickButtons(t, out)
			for code, want := range tt.open {
				if got[code] != want {
					t.Errorf("%s pressable = %v, want %v", code, got[code], want)
				}
			}
			if !strings.Contains(out, ">"+html.EscapeString(tt.reasons)+"</p>") {
				t.Errorf("the reasons line is not %q:\n%s", tt.reasons, out)
			}
			// The full-time "no Day Off" is permanent: it is never repeated on the line (HR-REF §3.3.1).
			if strings.Contains(out, "Day Off for full") {
				t.Error("the full-time Day Off reason is repeated")
			}
			for _, s := range tt.has {
				if !strings.Contains(out, s) {
					t.Errorf("the component lacks %q", s)
				}
			}
			for _, s := range tt.hasNot {
				if strings.Contains(out, s) {
					t.Errorf("the component draws %q", s)
				}
			}
			for _, s := range []string{`name="employee" value="` + leaveTestPerson.String() + `"`, `name="from" value="2027-03-01"`,
				`hx-post="` + leaveMarkHref} {
				if !strings.Contains(out, s) {
					t.Errorf("a press is not the one-day Mark POST: no %q", s)
				}
			}
		})
	}
}

// TestLeaveQuick_ReasonsKeepTheGatesPriority: several closed reasons are said in leaverules' order, joined by " · ".
func TestLeaveQuick_ReasonsKeepTheGatesPriority(t *testing.T) {
	d := leave.DayTypes{Markable: true, Types: []leave.DayType{
		{Code: leaverules.WeeklyOff, Reason: leaverules.ReasonMaternityLimit},
		{Code: leaverules.DayOff, Reason: leaverules.ReasonNoDayOffForFullTime},
		{Code: leaverules.Annual, Reason: leaverules.ReasonAnnualUsedUp},
		{Code: leaverules.Unpaid, Reason: leaverules.ReasonPunched},
		{Code: leaverules.Sick, Reason: leaverules.ReasonWeekLocked},
		{Code: leaverules.Maternity, Reason: leaverules.ReasonAnnualUsedUp},
	}}
	v := leaveQuickView(leave.QuickLeave{DayTypes: d}, leaveTestPerson, quickDay)
	if want := "Week locked · The day has punches · Annual leave used up · Maternity leave used"; v.Reasons != want {
		t.Errorf("reasons = %q, want %q", v.Reasons, want)
	}
	// CONTROL: every closed reason but NoDayOffForFullTime has its word (the list is the gate's, whole).
	for r := leaverules.ReasonWeekLocked; r <= leaverules.ReasonMaternityLimit; r++ {
		found := false
		for _, q := range leaveQuickReasons {
			found = found || q.reason == r
		}
		if found == (r == leaverules.ReasonNoDayOffForFullTime) {
			t.Errorf("reason %s: on the list = %v", r, found)
		}
	}
}

// TestLeaveQuick_AnActiveRecordDrawsRemove: a day with a live record draws its badge and "Remove" (the record's id),
// with ⏳ while it waits for head office -- and no day-type buttons.
func TestLeaveQuick_AnActiveRecordDrawsRemove(t *testing.T) {
	for _, status := range []leaverules.Status{leaverules.Pending, leaverules.Approved} {
		f := quickFullTime()
		f.Active = leaverules.Annual
		q := leave.QuickLeave{DayTypes: quickDayTypes(f), ActiveID: leaveTestRecord, ActiveStatus: status}
		out := renderComponent(t, components.LeaveQuick(leaveQuickView(q, leaveTestPerson, quickDay)))
		for _, s := range []string{`data-leave-active="annual"`, "shift-badge--annual", "Annual Leave", "data-leave-remove",
			`name="record" value="` + leaveTestRecord.String() + `"`, `hx-post="` + leaveCancelHref} {
			if !strings.Contains(out, s) {
				t.Errorf("%v: the active record lacks %q", status, s)
			}
		}
		if strings.Contains(out, "data-leave-code") {
			t.Errorf("%v: a day with a live record draws the day-type buttons", status)
		}
		if got := strings.Contains(out, "⏳"); got != (status == leaverules.Pending) {
			t.Errorf("%v: ⏳ drawn = %v", status, got)
		}
	}
}

// TestLeaveQuick_AnotherBranchsDayIsNotMarkable: a day outside the reader's ActLeaveMark view draws six closed
// buttons, no badge and no reason of the rules -- one sentence instead.
func TestLeaveQuick_AnotherBranchsDayIsNotMarkable(t *testing.T) {
	d := quickDayTypes(quickFullTime())
	d.Markable = false
	d.Annual, d.Sick, d.Maternity = leaverules.Badge{}, leaverules.Badge{}, leaverules.Badge{}
	out := renderComponent(t, components.LeaveQuick(leaveQuickView(leave.QuickLeave{DayTypes: d}, leaveTestPerson, quickDay)))
	for code, pressable := range quickButtons(t, out) {
		if pressable {
			t.Errorf("%s is pressable on another branch's day", code)
		}
	}
	if !strings.Contains(out, html.EscapeString(shiftSentenceLabelOutOfView)) || strings.Contains(out, "data-leave-reasons") ||
		strings.Contains(out, "shift-count") {
		t.Errorf("another branch's day: %s", out)
	}
}

// TestLeaveSentForApproval_IsTheOneSentence: a branch's crediting mark and a confirmation into pending both answer
// components.LeaveSentForApproval -- the sentence the quick component's press shows (Q90 (b)).
func TestLeaveSentForApproval_IsTheOneSentence(t *testing.T) {
	want := html.EscapeString(components.LeaveSentForApproval)
	if components.LeaveSentForApproval != "Sent to head office for approval." {
		t.Errorf("the sentence is %q", components.LeaveSentForApproval)
	}
	f := &fakeLeave{pendingMark: true}
	b := leavePanel(t, "manager", leaveBranchScope, false, f)
	if res := b.do(http.MethodPost, leaveMarkHref, leaveMarkForm()); res.Code != http.StatusOK || !strings.Contains(res.Body.String(), want) {
		t.Errorf("a branch's crediting mark: %d %s", res.Code, res.Body.String())
	}
	if res := b.do(http.MethodPost, leaveConfirmHref, leaveRecordForm()); res.Code != http.StatusOK || !strings.Contains(res.Body.String(), want) {
		t.Errorf("a confirmation into pending: %d %s", res.Code, res.Body.String())
	}
	// CONTROL: an approved mark says "Saved." alone.
	if res := leavePanel(t, "owner", leaveHeadScope, false, &fakeLeave{}).do(http.MethodPost, leaveMarkHref, leaveMarkForm()); strings.Contains(res.Body.String(), want) {
		t.Errorf("CONTROL: an approved mark says it was sent for approval: %s", res.Body.String())
	}
}

// ------------------------------------------------------------------ the card's annual section --

var (
	cardAllowanceOld = uuid.MustParse("6f3c1d2a-0000-4000-8000-00000000a125")
	cardAllowanceNew = uuid.MustParse("6f3c1d2a-0000-4000-8000-00000000b125")
)

func cardAnnualFixture() leave.AnnualCard {
	return leave.AnnualCard{
		Year: 2027, Staffing: leaverules.FullTime, EmployeeID: leaveTestPerson, DefaultDays: 24,
		Counter: leaverules.Badge{Shown: true, Used: 20, Of: 22, Tone: leaverules.Amber},
		Records: []leave.AnnualRecord{
			{ID: uuid.New(), From: workweek.Date{Year: 2027, Month: 2, Day: 1}, Through: workweek.Date{Year: 2027, Month: 2, Day: 3}, State: leave.StateApproved, Origin: "work_hours", Punched: 1},
			{ID: uuid.New(), From: workweek.Date{Year: 2027, Month: 3, Day: 1}, Through: workweek.Date{Year: 2027, Month: 3, Day: 1}, State: leave.StatePending, Origin: "shift_plan"},
			{ID: uuid.New(), From: workweek.Date{Year: 2027, Month: 4, Day: 5}, Through: workweek.Date{Year: 2027, Month: 4, Day: 5}, State: leave.StateRejected, Origin: "work_hours"},
		},
	}
}

// TestLeaveCard_TheBranchSeesTheCounterAndTheListReadOnly: the counter (used / allowance, remaining, the hint), the
// records with their palette status chips and the Punched mark (Q92 (a)), Q77's sentence -- and no allowance control.
func TestLeaveCard_TheBranchSeesTheCounterAndTheListReadOnly(t *testing.T) {
	out := renderComponent(t, components.LeaveCard(*annualCardView(cardAnnualFixture(), false, time.Now())))
	for _, s := range []string{">20 / 22<", "Planned or used this year", "2 days remaining", "leave-counter--amber",
		html.EscapeString(leaveRuleFullTime), "leave-chip--approved", "leave-chip--pending", "leave-chip--rejected",
		">Approved<", ">Pending<", ">Rejected<", "Work Hours", "Confirmed from the plan", "Punched · 1 day", "data-leave-punched"} {
		if !strings.Contains(out, s) {
			t.Errorf("the section lacks %q", s)
		}
	}
	for _, s := range []string{"data-leave-allowance", "<form", "shift-badge", "Sick", "Maternity"} {
		if strings.Contains(out, s) {
			t.Errorf("the branch's section draws %q", s)
		}
	}
}

// TestLeaveCard_Q77SaysTheRuleForTheEmploymentType: Q77 (a)'s three sentences; the counter is drawn for full time only.
func TestLeaveCard_Q77SaysTheRuleForTheEmploymentType(t *testing.T) {
	for _, tt := range []struct {
		staffing leaverules.Staffing
		want     string
	}{
		{leaverules.FullTime, leaveRuleFullTime},
		{leaverules.NotFullTime, leaveRuleNotFullTime},
		{leaverules.StaffingUnset, leaveRuleUnset},
	} {
		c := cardAnnualFixture()
		c.Staffing = tt.staffing
		if tt.staffing != leaverules.FullTime {
			c.Counter = leaverules.Badge{}
		}
		out := renderComponent(t, components.LeaveCard(*annualCardView(c, false, time.Now())))
		if !strings.Contains(out, html.EscapeString(tt.want)) {
			t.Errorf("%v: no %q", tt.staffing, tt.want)
		}
		if got := strings.Contains(out, "leave-counter"); got != (tt.staffing == leaverules.FullTime) {
			t.Errorf("%v: counter drawn = %v", tt.staffing, got)
		}
	}
}

// TestLeaveCard_HeadOfficeSeesTheHistoryAndTheForm: the allowance with "Current" on one row, its "Effective from",
// the add form (days, the date defaulting to today) and a Remove per row; the business default when there is no row;
// a linked manager on their own card and an archived person get no control (ADR 0037; Kart düzeltmesi).
func TestLeaveCard_HeadOfficeSeesTheHistoryAndTheForm(t *testing.T) {
	c := cardAnnualFixture()
	c.HeadOffice = true
	c.Allowances = []leave.AllowanceRow{
		{ID: cardAllowanceNew, Days: 22, From: workweek.Date{Year: 2027, Month: 1, Day: 1}, Current: true},
		{ID: cardAllowanceOld, Days: 20, From: workweek.Date{Year: 2025, Month: 6, Day: 1}},
	}
	now := time.Date(2027, 3, 9, 10, 0, 0, 0, time.UTC)
	out := renderComponent(t, components.LeaveCard(*annualCardView(c, false, now)))
	for _, s := range []string{"22 days / year", "Effective from 1 Jan 2027", ">Current<", "from 1 Jun 2025",
		`action="` + employeeCardAnnualHref, `action="` + employeeCardAnnualDeleteHref, `name="days"`, `min="0"`,
		`name="from" type="date" required value="2027-03-09"`, `name="entitlement" value="` + cardAllowanceOld.String() + `"`} {
		if !strings.Contains(out, s) {
			t.Errorf("head office's section lacks %q", s)
		}
	}
	if n := strings.Count(out, ">Current<"); n != 1 {
		t.Errorf("Current is drawn %d times, want once", n)
	}
	for _, own := range []bool{true, false} {
		c := c
		c.Archived = !own
		out := renderComponent(t, components.LeaveCard(*annualCardView(c, own, now)))
		if strings.Contains(out, "<form") || !strings.Contains(out, "data-leave-allowance") {
			t.Errorf("own=%v archived=%v: the history without a control is not drawn", own, c.Archived)
		}
	}
	c.Allowances = nil
	out = renderComponent(t, components.LeaveCard(*annualCardView(c, false, now)))
	if !strings.Contains(out, "24 days / year") || !strings.Contains(out, "the business") || !strings.Contains(out, "default of 24 days") {
		t.Errorf("no row of their own: the business default is not named:\n%s", out)
	}
}

// TestLeaveCard_AnUnreadSectionSaysSo and a person whose leave the reader may not read draws no section.
func TestLeaveCard_AnUnreadSectionSaysSo(t *testing.T) {
	out := renderComponent(t, components.LeaveCard(components.LeaveCardView{Unread: true}))
	if !strings.Contains(out, "We could not read this part") {
		t.Errorf("an unread section: %s", out)
	}
}

// ------------------------------------------------------------------ the allowance writes --

func allowancePanel(t *testing.T, role string, scope permission.Scope, suspended bool, f *fakeLeaveScreens) *browser {
	t.Helper()
	var more []AdminAuthOption
	if f != nil {
		more = append(more, LeaveScreens(f))
	}
	return claimPanelWith(t, leaveAdmins(role, scope, suspended), nil, newFakeLedger(), more...)
}

func allowanceAddForm() url.Values {
	return url.Values{"id": {leaveTestPerson.String()}, "days": {"22"}, "from": {"2027-01-01"}}
}

func allowanceDeleteForm() url.Values {
	return url.Values{"id": {leaveTestPerson.String()}, "entitlement": {cardAllowanceOld.String()}}
}

// TestAllowanceWrite_ThePressesReachTheDomain: add and delete reach the domain parsed and answer the card.
func TestAllowanceWrite_ThePressesReachTheDomain(t *testing.T) {
	f := &fakeLeaveScreens{}
	b := allowancePanel(t, "owner", leaveHeadScope, false, f)
	res := b.do(http.MethodPost, employeeCardAnnualHref, allowanceAddForm())
	if res.Code != http.StatusSeeOther || res.Header().Get("Location") != cardHref(leaveTestPerson)+"&done=saved#card-annual" {
		t.Errorf("add: %d %q", res.Code, res.Header().Get("Location"))
	}
	if len(f.adds) != 1 || f.adds[0] != (leave.EntitlementCmd{EmployeeID: leaveTestPerson, Days: 22, From: workweek.Date{Year: 2027, Month: 1, Day: 1}}) {
		t.Errorf("the add command: %+v", f.adds)
	}
	if res := b.do(http.MethodPost, employeeCardAnnualDeleteHref, allowanceDeleteForm()); res.Code != http.StatusSeeOther {
		t.Errorf("delete: %d", res.Code)
	}
	if len(f.deletes) != 1 || f.deletes[0] != [2]uuid.UUID{leaveTestPerson, cardAllowanceOld} {
		t.Errorf("the delete: %v", f.deletes)
	}
}

// TestAllowanceWrite_TheBoundaryIsAnsweredBeforeTheDomain: a negative or fractional day count, a missing or bad date,
// a forged id -- 400, and the domain is never asked.
func TestAllowanceWrite_TheBoundaryIsAnsweredBeforeTheDomain(t *testing.T) {
	for name, edit := range map[string]func(url.Values){
		"negative days":  func(v url.Values) { v.Set("days", "-1") },
		"fraction":       func(v url.Values) { v.Set("days", "1.5") },
		"over 366":       func(v url.Values) { v.Set("days", "367") },
		"no days":        func(v url.Values) { v.Del("days") },
		"no date":        func(v url.Values) { v.Del("from") },
		"a bad date":     func(v url.Values) { v.Set("from", "2027-02-30") },
		"a forged id":    func(v url.Values) { v.Set("id", "not-a-uuid") },
		"a too long day": func(v url.Values) { v.Set("days", "0022") },
	} {
		f := &fakeLeaveScreens{}
		form := allowanceAddForm()
		edit(form)
		res := allowancePanel(t, "owner", leaveHeadScope, false, f).do(http.MethodPost, employeeCardAnnualHref, form)
		if res.Code != http.StatusBadRequest || f.writes() != 0 {
			t.Errorf("%s: %d after %d call(s), want 400 and none", name, res.Code, f.writes())
		}
	}
}

// TestAllowanceWrite_EveryRefusalHasItsStatus: the domain's refusals, each its status and page.
func TestAllowanceWrite_EveryRefusalHasItsStatus(t *testing.T) {
	for _, c := range []struct {
		err    error
		status int
		says   string
	}{
		{leave.ErrSettingsHeadOffice, http.StatusForbidden, "head office"},
		{leave.ErrOwnRow, http.StatusForbidden, "linked to this person"},
		{leave.ErrArchived, http.StatusConflict, "archived"},
		{leave.ErrUnknownPerson, http.StatusNotFound, ""},
		{leave.ErrUnknownEntitlement, http.StatusNotFound, "not there any more"},
		{errors.New("boom"), http.StatusInternalServerError, ""},
	} {
		f := &fakeLeaveScreens{err: c.err}
		res := allowancePanel(t, "owner", leaveHeadScope, false, f).do(http.MethodPost, employeeCardAnnualDeleteHref, allowanceDeleteForm())
		if res.Code != c.status || !strings.Contains(res.Body.String(), c.says) {
			t.Errorf("%v: %d, want %d saying %q", c.err, res.Code, c.status, c.says)
		}
	}
}

// TestAllowanceWrite_TheRoutesAreHeadOfficesAndStopWhenSuspended: both writes are head-office (a branch manager meets
// the gate's page, the domain never asked) and on mountWriting's main group (a suspension refuses them).
func TestAllowanceWrite_TheRoutesAreHeadOfficesAndStopWhenSuspended(t *testing.T) {
	for _, href := range []string{employeeCardAnnualHref, employeeCardAnnualDeleteHref} {
		if got := panelRouteScopes[routeKey(http.MethodPost, href)]; got != scopeHeadOffice {
			t.Errorf("POST %s is %s, want head-office", href, got)
		}
	}
	f := &fakeLeaveScreens{}
	if res := allowancePanel(t, "manager", leaveBranchScope, false, f).do(http.MethodPost, employeeCardAnnualHref, allowanceAddForm()); res.Code != http.StatusForbidden || f.writes() != 0 {
		t.Errorf("a branch manager's add: %d after %d call(s), want 403 and none", res.Code, f.writes())
	}
	for _, role := range []string{"owner", "manager"} {
		f := &fakeLeaveScreens{}
		if res := allowancePanel(t, role, leaveHeadScope, true, f).do(http.MethodPost, employeeCardAnnualHref, allowanceAddForm()); res.Code != http.StatusForbidden || f.writes() != 0 {
			t.Errorf("%s: a suspended business's add answered %d after %d call(s)", role, res.Code, f.writes())
		}
	}
	if res := allowancePanel(t, "owner", leaveHeadScope, false, nil).do(http.MethodPost, employeeCardAnnualHref, allowanceAddForm()); res.Code != http.StatusServiceUnavailable {
		t.Errorf("without the service: %d, want 503", res.Code)
	}
}

// ------------------------------------------------------------------ the pending block --

var (
	pendingRecA = uuid.MustParse("6f3c1d2a-0000-4000-8000-00000000c125")
	pendingRecB = uuid.MustParse("6f3c1d2a-0000-4000-8000-00000000d125")
	pendingGone = uuid.MustParse("6f3c1d2a-0000-4000-8000-00000000e125")
)

func pendingFixture() leave.Pending {
	at := time.Date(2027, 3, 1, 8, 0, 0, 0, time.UTC)
	return leave.Pending{Total: 2, Records: []leave.PendingRecord{
		{ID: pendingRecA, EmployeeID: goldenPersonA, Person: "Ana Abela", Code: leaverules.Annual,
			From: workweek.Date{Year: 2027, Month: 3, Day: 8}, Through: workweek.Date{Year: 2027, Month: 3, Day: 10},
			Origin: "work_hours", Writer: "Bea Branch", Since: at},
		{ID: pendingRecB, EmployeeID: goldenPersonB, Person: "Ben Borg", Code: leaverules.Unpaid,
			From: workweek.Date{Year: 2027, Month: 3, Day: 12}, Through: workweek.Date{Year: 2027, Month: 3, Day: 12},
			Origin: "shift_plan", Writer: "Bea Branch", Since: at.Add(time.Hour)},
	}}
}

// TestPendingBlock_NothingPendingIsThePageItWas: with the service wired and nothing waiting, the review page is the
// M17-04 golden byte for byte; a branch manager is never shown the block (the service is not even asked).
func TestPendingBlock_NothingPendingIsThePageItWas(t *testing.T) {
	f := &fakeLeaveScreens{}
	res := scopeGoldenPanelWith(t, "owner", permission.Scope{Mode: permission.ModeAll}, LeaveScreens(f)).do(http.MethodGet, reviewHref, nil)
	want, err := os.ReadFile(filepath.Join("testdata", "m1704", "review-owner.html"))
	if err != nil {
		t.Fatal(err)
	}
	if got := scopeGoldenMask(res.Body.Bytes()); res.Code != http.StatusOK || !bytes.Equal(got, want) {
		t.Errorf("nothing pending: %d, %d bytes against the golden's %d", res.Code, len(got), len(want))
	}
	if f.reads != 1 {
		t.Errorf("CONTROL: the block was read %d time(s), want 1", f.reads)
	}
	f = &fakeLeaveScreens{pending: pendingFixture()}
	branch := permission.Scope{Mode: permission.ModeLocations, Locations: []uuid.UUID{goldenVenueA}}
	res = scopeGoldenPanelWith(t, "manager", branch, LeaveScreens(f)).do(http.MethodGet, reviewHref, nil)
	if strings.Contains(res.Body.String(), "data-leave-pending") || f.reads != 0 {
		t.Errorf("a branch manager: block drawn = %v, read %d time(s)", strings.Contains(res.Body.String(), "data-leave-pending"), f.reads)
	}
}

// TestPendingBlock_HeadOfficeSeesTheRows: each row's person, dates, type, origin and writer; a cut list says so.
func TestPendingBlock_HeadOfficeSeesTheRows(t *testing.T) {
	p := pendingFixture()
	p.Total = 130
	res := scopeGoldenPanelWith(t, "owner", permission.Scope{Mode: permission.ModeAll}, LeaveScreens(&fakeLeaveScreens{pending: p})).do(http.MethodGet, reviewHref, nil)
	out := res.Body.String()
	for _, s := range []string{"data-leave-pending", "Leave waiting for approval", "Ana Abela", "Ben Borg", "Annual Leave",
		"Unpaid Leave", "shift-badge--annual", "Mon 8 Mar – Wed 10 Mar", "Work Hours", "Confirmed from the plan",
		"by Bea Branch", `name="record" value="` + pendingRecA.String() + `"`, `name="view" value="pending"`,
		`name="decision" value="approve"`, `name="decision" value="reject"`, `maxlength="1000"`, "Showing the first 2 of 130."} {
		if !strings.Contains(out, html.EscapeString(s)) && !strings.Contains(out, s) {
			t.Errorf("the block lacks %q", s)
		}
	}
}

// TestPendingBlock_ADecisionAnswersTheBlock: a bulk approval drops the reason box and says "Decided N of M" with each
// failed row's sentence beside the row (written_by_you included) and a selected record no longer listed under the
// summary; a rejection without its reason is 400 and decides nothing.
func TestPendingBlock_ADecisionAnswersTheBlock(t *testing.T) {
	writes := &fakeLeave{decided: leave.Decided{Succeeded: []uuid.UUID{pendingRecB},
		Failed: []leave.Failed{{ID: pendingRecA, Reason: leave.FailWrittenByYou}, {ID: pendingGone, Reason: leave.FailWrittenByYou}}}}
	screens := &fakeLeaveScreens{pending: pendingFixture()}
	b := scopeGoldenPanelWith(t, "owner", permission.Scope{Mode: permission.ModeAll}, LeaveWrites(writes), LeaveScreens(screens))
	form := url.Values{"view": {"pending"}, "decision": {"approve"}, "reason": {"left over from a reject"},
		"record": {pendingRecA.String(), pendingRecB.String(), pendingGone.String()}}
	res := b.do(http.MethodPost, leaveDecideHref, form)
	out := res.Body.String()
	if res.Code != http.StatusOK || !strings.Contains(out, "Decided 1 of 3.") || !strings.Contains(out, "data-leave-pending") {
		t.Fatalf("the approval: %d %s", res.Code, out)
	}
	if len(writes.decides) != 1 || !writes.decides[0].Approve || writes.decides[0].Reason != "" || len(writes.decides[0].IDs) != 3 {
		t.Errorf("the decision: %+v", writes.decides)
	}
	if n := strings.Count(out, html.EscapeString(leaveSentenceWrittenBy)); n != 2 {
		t.Errorf("the written-by-you sentence is said %d time(s), want 2 (the row and the unlisted record)", n)
	}
	row := out[strings.Index(out, `data-leave-row="`+pendingRecA.String()):]
	if !strings.Contains(row[:strings.Index(row, "</li>")], "data-leave-row-failed") {
		t.Error("the failed row's sentence is not beside the row")
	}
	writes.decides = nil
	res = b.do(http.MethodPost, leaveDecideHref, url.Values{"view": {"pending"}, "decision": {"reject"}, "reason": {"  "},
		"record": {pendingRecA.String()}})
	if res.Code != http.StatusBadRequest || !strings.Contains(res.Body.String(), "Say why the leave is rejected") || len(writes.decides) != 0 {
		t.Errorf("a rejection without its reason: %d after %d decision(s)", res.Code, len(writes.decides))
	}
	res = b.do(http.MethodPost, leaveDecideHref, url.Values{"view": {"pending"}, "decision": {"approve"}})
	if res.Code != http.StatusBadRequest || !strings.Contains(res.Body.String(), "Choose at least one leave") {
		t.Errorf("no row chosen: %d", res.Code)
	}
	// CONTROL: the same press without view=pending is M17-22's fragment, the reason refused for an approval.
	res = b.do(http.MethodPost, leaveDecideHref, url.Values{"decision": {"approve"}, "reason": {"x"}, "record": {pendingRecA.String()}})
	if res.Code != http.StatusBadRequest || strings.Contains(res.Body.String(), "data-leave-pending") {
		t.Errorf("CONTROL: a fragment press with a reason: %d", res.Code)
	}
}

// TestLeaveCard_ThroughTheCardPage (third eye Y2): the card page with LeaveScreens wired draws the section; a person
// whose leave the reader may not read (ErrUnknownPerson) gets the card without it; a linked manager on their own card
// sees the history and no allowance form (ADR 0037).
func TestLeaveCard_ThroughTheCardPage(t *testing.T) {
	section := func() *fakeLeaveScreens {
		c := cardAnnualFixture()
		c.EmployeeID = cardPersonHome
		c.HeadOffice = true
		c.Allowances = []leave.AllowanceRow{{ID: cardAllowanceNew, Days: 22, From: workweek.Date{Year: 2027, Month: 1, Day: 1}, Current: true}}
		return &fakeLeaveScreens{card: c}
	}
	t.Run("the section draws", func(t *testing.T) {
		f := section()
		w := newCardWorldWith(t, "owner", cardAllScope, nil, LeaveScreens(f))
		out := w.b.do(http.MethodGet, cardHref(cardPersonHome), nil).Body.String()
		for _, s := range []string{`id="card-annual"`, ">20 / 22<"} {
			if !strings.Contains(out, s) {
				t.Errorf("the card page lacks %q", s)
			}
		}
		// The action is the href itself, or the href and the form binding when the world binds one (components.Bound).
		for _, href := range []string{employeeCardAnnualHref, employeeCardAnnualDeleteHref} {
			if !strings.Contains(out, `action="`+href+`"`) && !strings.Contains(out, `action="`+href+`?`) {
				t.Errorf("the card page has no form posting to %s", href)
			}
		}
		if f.reads != 1 {
			t.Errorf("the section was read %d time(s), want 1", f.reads)
		}
	})
	t.Run("a person whose leave is not the reader's draws no section", func(t *testing.T) {
		f := section()
		f.err = leave.ErrUnknownPerson
		w := newCardWorldWith(t, "owner", cardAllScope, nil, LeaveScreens(f))
		res := w.b.do(http.MethodGet, cardHref(cardPersonHome), nil)
		if res.Code != http.StatusOK || strings.Contains(res.Body.String(), "card-annual") || !strings.Contains(res.Body.String(), "Hana Home") {
			t.Errorf("%d: the card without its section was not drawn", res.Code)
		}
		if strings.Contains(w.log.String(), "could not read the card's annual leave") {
			t.Errorf("an unreadable person's leave was logged as an error: %s", w.log.String())
		}
	})
	t.Run("a linked manager's own card has no allowance form", func(t *testing.T) {
		f := section()
		w := newCardWorldWith(t, "manager", cardAllScope, &cardPersonHome, LeaveScreens(f))
		out := w.b.do(http.MethodGet, cardHref(cardPersonHome), nil).Body.String()
		if !strings.Contains(out, `id="card-annual"`) || !strings.Contains(out, "data-leave-allowance") {
			t.Fatal("the section is not drawn on the linked manager's own card")
		}
		if strings.Contains(out, `action="`+employeeCardAnnualHref) || !strings.Contains(out, "linked to this person") {
			t.Error("the linked manager is drawn an allowance control on their own card")
		}
	})
}

// TestPendingBlock_ABulkRejectionCarriesItsReason (third eye Y3): a rejection from the block reaches the domain with
// its reason, trimmed, and the page says what was decided.
func TestPendingBlock_ABulkRejectionCarriesItsReason(t *testing.T) {
	writes := &fakeLeave{decided: leave.Decided{Succeeded: []uuid.UUID{pendingRecA, pendingRecB}}}
	b := scopeGoldenPanelWith(t, "owner", permission.Scope{Mode: permission.ModeAll}, LeaveWrites(writes),
		LeaveScreens(&fakeLeaveScreens{pending: pendingFixture()}))
	res := b.do(http.MethodPost, leaveDecideHref, url.Values{"view": {"pending"}, "decision": {"reject"},
		"reason": {"  The week is short-staffed  "}, "record": {pendingRecA.String(), pendingRecB.String()}})
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "Decided 2 of 2.") {
		t.Fatalf("the rejection: %d %s", res.Code, res.Body.String())
	}
	if len(writes.decides) != 1 || writes.decides[0].Approve || writes.decides[0].Reason != "The week is short-staffed" ||
		len(writes.decides[0].IDs) != 2 {
		t.Errorf("the decision: %+v", writes.decides)
	}
}
