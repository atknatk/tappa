package handler

// leavescreens.go -- THE LEAVE SCREENS (M17-25; docs/plan/m17-ik.md M17-25, HR-REF §3.2.5, §3.3.1, §3.3.5, §3.3.6):
// the person card's annual leave section and its two allowance writes, the review page's pending leave block, and the
// quick-leave component's view model (placed by M17-35's day modal; until then it has no screen).
//
// WHERE EACH IS MOUNTED, and its class in the scope inventory: the card section rides the card's own scoped read (a
// person of the view, M17-06); the allowance writes are head office's (scopeHeadOffice, mountWriting's main group:
// stopped by a suspension); the block is drawn on the review page for head office alone, and its decision posts to
// M17-22's head-office decide route.
//
// WHAT A READER IS SHOWN (M17-20's visibility table): the card lists the person's ANNUAL records in the reader's view
// only and counts the whole year (the editor's one counter, a named cost); sick and maternity are never drawn on the
// card. The quick component's buttons and badges are leave.DayTypes (every closed reason through leave.RefusalFor, the
// sick and maternity badges head office's alone).
//
// LOGS (M17-20's rule, CLAUDE.md §7): ids and closed class words only -- never a type, a sentence, a day count or a
// rejection's reason.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/domain/leave"
	"github.com/atknatk/tappa/internal/domain/leaverules"
	"github.com/atknatk/tappa/internal/domain/shifts"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/httpx"
	"github.com/atknatk/tappa/web/templates/components"
	"github.com/atknatk/tappa/web/templates/pages"
)

// The card's two allowance writes.
var (
	employeeCardAnnualHref       = employeeCardHref + "/annual"
	employeeCardAnnualDeleteHref = employeeCardAnnualHref + "/delete"
)

// panelLeaveScreens is the slice of internal/domain/leave the leave screens read and write through.
type panelLeaveScreens interface {
	AnnualCard(ctx context.Context, actor leave.Actor, employeeID uuid.UUID, now time.Time) (leave.AnnualCard, error)
	AddEntitlement(ctx context.Context, actor leave.Actor, cmd leave.EntitlementCmd) (uuid.UUID, error)
	DeleteEntitlement(ctx context.Context, actor leave.Actor, employeeID, id uuid.UUID) error
	PendingLeave(ctx context.Context, actor leave.Actor) (leave.Pending, error)
	// RejectedLeave is the rejected records' reasons (M17-36 choice 13, Q95 (a)): leave/view.go's one definition, the
	// day modal's reader (M17-35 choice 7).
	RejectedLeave(ctx context.Context, actor leave.Actor, employeeID uuid.UUID, r workweek.Range) ([]leave.Rejected, error)
}

// LeaveScreens gives the panel the leave screens (M17-25). Without it the card draws no annual section, the review page
// no pending block, and the two allowance writes answer 503 and write nothing.
func LeaveScreens(s panelLeaveScreens) AdminAuthOption {
	return func(a *AdminAuth) {
		if !isNil(s) {
			a.leaveScreens = s
		}
	}
}

// Q77 (a)'s three sentences (the card's text, by employment type). The source's "prorated" is not used for a person
// who is not full time (HR-REF §3.4/13).
const (
	leaveRuleFullTime    = "The allowance applies to the whole year — it is not prorated for joiners or leavers."
	leaveRuleNotFullTime = "Annual leave applies to full-time staff only — this person's allowance is 0."
	leaveRuleUnset       = "Set the employment type to see the annual allowance."
)

// leaveStateWords are the card's status chips' words.
var leaveStateWords = map[string]string{
	leave.StatePlanned:   "Planned",
	leave.StatePending:   "Pending",
	leave.StateApproved:  "Approved",
	leave.StateRejected:  "Rejected",
	leave.StateCancelled: "Cancelled",
}

// leaveOriginWords are a record's origin as the screens say it.
var leaveOriginWords = map[string]string{"work_hours": "Work Hours", "shift_plan": "Confirmed from the plan",
	"employee": leaveRequestedByEmployee}

// leaveRequestedByEmployee is an employee's own request (M17-56) as the panel names its origin; the pending block says
// it in the writer's place, since the request names no writer. UNPUBLISHED: a placeholder until the USER confirms the
// text (M17-56 S1, coordinator 2026-12-25).
const leaveRequestedByEmployee = "Requested by the employee"

// leaveDates is a record's day, or its range.
func leaveDates(from, through workweek.Date) string {
	if from == through {
		return dayHead(from)
	}
	return dayHead(from) + " – " + dayHead(through)
}

// longDate is a day with its year ("2 Jan 2026").
func longDate(d workweek.Date) string {
	return time.Date(d.Year, d.Month, d.Day, 0, 0, 0, 0, time.UTC).Format("2 Jan 2006")
}

// cardAnnual reads and words the card's annual section; nil when the service is not wired. A read that fails draws
// the section's "could not read" notice: the rest of the card stands.
func (a *AdminAuth) cardAnnual(r *http.Request, c tenant.Card) *components.LeaveCardView {
	if a.leaveScreens == nil {
		return nil
	}
	id := httpx.AdminOf(r)
	got, err := a.leaveScreens.AnnualCard(r.Context(), id.Admin.Actor(), c.ID, time.Now())
	if errors.Is(err, leave.ErrUnknownPerson) {
		// The card is the reader's and the person's leave is not (ActLeaveRead over the profile venue): no section.
		return nil
	}
	if err != nil {
		a.log.Error("panel: could not read the card's annual leave", "err", err, "employee_id", c.ID)
		return &components.LeaveCardView{Unread: true}
	}
	zone := c.Zone
	if zone == nil {
		zone = time.UTC
	}
	linked, mayProtected := ownCardOf(id, c)
	v := annualCardView(got, linked && !mayProtected, time.Now().In(zone))
	a.cardRejectedReasons(r, c, got, v)
	return v
}

// cardRejectedReasons puts Q95 (a)'s reason on the year's rejected records (M17-36 choice 13): RejectedLeave answers
// it only to the record's writer while the record is in their view, and to head office -- the reason is the reader's
// to see exactly when the day modal shows it. A read that fails draws no reason and the history stands. 🔴 The reason
// is never logged: the domain's error carries none.
func (a *AdminAuth) cardRejectedReasons(r *http.Request, c tenant.Card, got leave.AnnualCard, v *components.LeaveCardView) {
	if !slices.ContainsFunc(got.Records, func(rec leave.AnnualRecord) bool { return rec.State == leave.StateRejected }) {
		return
	}
	year := workweek.Range{From: workweek.Date{Year: got.Year, Month: time.January, Day: 1},
		Through: workweek.Date{Year: got.Year, Month: time.December, Day: 31}}
	rejected, err := a.leaveScreens.RejectedLeave(r.Context(), httpx.AdminOf(r).Admin.Actor(), c.ID, year)
	if err != nil {
		a.log.Warn("panel: could not read the card's rejected leave", "err", err)
		return
	}
	reasons := map[uuid.UUID]string{}
	for _, rj := range rejected {
		if rj.ReasonShown {
			reasons[rj.ID] = rj.Reason
		}
	}
	for i, rec := range got.Records {
		if i < len(v.Records) && rec.State == leave.StateRejected {
			v.Records[i].Reason = reasons[rec.ID]
		}
	}
}

// annualCardView words the domain's section. ownLocked: the reader is a linked manager on their own card (ADR 0037):
// no allowance control is drawn.
func annualCardView(c leave.AnnualCard, ownLocked bool, now time.Time) *components.LeaveCardView {
	v := &components.LeaveCardView{Year: strconv.Itoa(c.Year)}
	switch c.Staffing {
	case leaverules.FullTime:
		v.Rule = leaveRuleFullTime
	case leaverules.NotFullTime:
		v.Rule = leaveRuleNotFullTime
	default:
		v.Rule = leaveRuleUnset
	}
	if c.Counter.Shown {
		v.Counter = true
		v.Used, v.Of = strconv.Itoa(c.Counter.Used), strconv.Itoa(c.Counter.Of)
		v.Remaining = plural(c.Remaining(), "day remaining", "days remaining")
		switch c.Counter.Tone {
		case leaverules.Amber:
			v.Tone = "amber"
		case leaverules.Red:
			v.Tone = "red"
		}
	}
	for _, rec := range c.Records {
		row := components.LeaveCardRecord{
			Dates: leaveDates(rec.From, rec.Through), State: rec.State, StateWord: leaveStateWords[rec.State],
			Origin: leaveOriginWords[rec.Origin],
		}
		switch {
		case rec.Punched == 0:
		case rec.From == rec.Through:
			row.Punched = "Punched"
		default:
			row.Punched = "Punched · " + plural(rec.Punched, "day", "days")
		}
		v.Records = append(v.Records, row)
	}
	if !c.HeadOffice {
		return v
	}
	al := &components.LeaveCardAllowance{EmployeeID: c.EmployeeID.String()}
	for _, row := range c.Allowances {
		al.Rows = append(al.Rows, components.LeaveCardAllowanceRow{
			ID: row.ID.String(), Days: strconv.Itoa(row.Days), From: longDate(row.From), Current: row.Current,
		})
		if row.Current {
			al.Current = plural(row.Days, "day / year", "days / year")
			al.From = "Effective from " + longDate(row.From)
		}
	}
	if al.Current == "" {
		al.Current = plural(c.DefaultDays, "day / year", "days / year")
		al.Default = fmt.Sprintf("No allowance of their own for %d — the business's default of %s a year applies.", c.Year,
			plural(c.DefaultDays, "day", "days"))
	}
	switch {
	case ownLocked:
		al.Locked = "Your sign-in is linked to this person, so an owner changes their allowance."
	case c.Archived:
		al.Locked = "This person is archived, so their allowance is not changed here."
	default:
		al.Action, al.DeleteAction = employeeCardAnnualHref, employeeCardAnnualDeleteHref
		al.Today = workweek.DateIn(now, now.Location()).String()
	}
	v.Allowance = al
	return v
}

// The allowance writes' answers.
var (
	problemAllowanceUnreadable = pages.ProblemView{
		Title:   "The allowance could not be read",
		Message: "Days per year is a whole number from 0 to 366, and the day it starts from is needed. Nothing was saved.",
		Hint:    "Go back to the card and try again.",
	}
	problemAllowanceHeadOffice = pages.ProblemView{
		Title:   "The annual allowance is head office's",
		Message: "Only an owner or a manager of the whole business changes an allowance. Nothing was saved.",
		Hint:    "Ask head office to make the change.",
	}
	problemAllowanceOwn = pages.ProblemView{
		Title:   "This allowance is the owner's to change",
		Message: "Your sign-in is linked to this person, so you cannot change their annual allowance. Nothing was saved.",
		Hint:    "Ask an owner of the business to make the change.",
	}
	problemAllowanceArchived = pages.ProblemView{
		Title:   "This person is archived",
		Message: "An archived person's allowance is not changed. Nothing was saved.",
		Hint:    "Bring them back first if the allowance has to change.",
	}
	problemAllowanceGone = pages.ProblemView{
		Title:   "That allowance row is not there any more",
		Message: "It was removed already, or it is not this person's. Nothing was changed.",
		Hint:    "Go back to the card to see the allowance as it is now.",
	}
)

// allowanceAnswer is an allowance write's refusal as (status, class, page). class is the closed word the log carries.
func allowanceAnswer(err error) (int, string, pages.ProblemView) {
	switch {
	case errors.Is(err, leave.ErrInvalid):
		return http.StatusBadRequest, "invalid", problemAllowanceUnreadable
	case errors.Is(err, leave.ErrSettingsHeadOffice):
		return http.StatusForbidden, "head_office_only", problemAllowanceHeadOffice
	case errors.Is(err, leave.ErrOwnRow):
		return http.StatusForbidden, "own_row", problemAllowanceOwn
	case errors.Is(err, leave.ErrArchived):
		return http.StatusConflict, "archived", problemAllowanceArchived
	case errors.Is(err, leave.ErrUnknownPerson):
		return http.StatusNotFound, "unknown_person", problemCardUnknown
	case errors.Is(err, leave.ErrUnknownEntitlement):
		return http.StatusNotFound, "unknown_entitlement", problemAllowanceGone
	case errors.Is(err, adminauth.ErrScopeUnavailable):
		return http.StatusServiceUnavailable, "scope_unavailable", problemPanelUnavailable
	}
	return http.StatusInternalServerError, "failed", problemPanelUnavailable
}

// allowanceFailed answers a refusal and logs its status and class.
func (a *AdminAuth) allowanceFailed(w http.ResponseWriter, r *http.Request, act string, err error) {
	status, class, page := allowanceAnswer(err)
	if status >= http.StatusInternalServerError {
		a.log.Error("panel: could not write an annual allowance", "act", act, "class", class, "status", status, "err", err)
	} else {
		a.log.Info("panel annual allowance write refused", "act", act, "class", class, "status", status)
	}
	a.renderProblem(w, r, status, page)
}

// allowanceForm opens an allowance press: the service present, the body bounded and parsed. false: answered.
func (a *AdminAuth) allowanceForm(w http.ResponseWriter, r *http.Request) bool {
	if a.leaveScreens == nil {
		a.renderProblem(w, r, http.StatusServiceUnavailable, readFailedProblem(r))
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxLeaveWriteBody)
	if err := r.ParseForm(); err != nil {
		a.allowanceFailed(w, r, "form", leave.ErrInvalid)
		return false
	}
	return true
}

// employeeCardAnnualAdd adds an allowance row: id (the person), days, from.
func (a *AdminAuth) employeeCardAnnualAdd(w http.ResponseWriter, r *http.Request) {
	if !a.allowanceForm(w, r) {
		return
	}
	cmd, err := leave.ParseEntitlement(r.PostForm.Get("id"), r.PostForm.Get("days"), r.PostForm.Get("from"))
	if err != nil {
		a.allowanceFailed(w, r, "add", err)
		return
	}
	got, err := a.leaveScreens.AddEntitlement(r.Context(), httpx.AdminOf(r).Admin.Actor(), cmd)
	if err != nil {
		a.allowanceFailed(w, r, "add", err)
		return
	}
	a.log.Info("panel: added an annual allowance", "entitlement_id", got, "employee_id", cmd.EmployeeID)
	a.redirect(w, cardHref(cmd.EmployeeID)+"&done=saved#card-annual")
}

// employeeCardAnnualDelete removes an allowance row: id (the person), entitlement.
func (a *AdminAuth) employeeCardAnnualDelete(w http.ResponseWriter, r *http.Request) {
	if !a.allowanceForm(w, r) {
		return
	}
	employee, err := leave.ParseID(r.PostForm.Get("id"))
	if err != nil {
		a.allowanceFailed(w, r, "delete", err)
		return
	}
	row, err := leave.ParseID(r.PostForm.Get("entitlement"))
	if err != nil {
		a.allowanceFailed(w, r, "delete", err)
		return
	}
	if err := a.leaveScreens.DeleteEntitlement(r.Context(), httpx.AdminOf(r).Admin.Actor(), employee, row); err != nil {
		a.allowanceFailed(w, r, "delete", err)
		return
	}
	a.log.Info("panel: removed an annual allowance", "entitlement_id", row, "employee_id", employee)
	a.redirect(w, cardHref(employee)+"&done=saved#card-annual")
}

// pendingResult is a decision's outcome as the block draws it: the summary or the one problem, and the failed ids'
// sentences.
type pendingResult struct {
	done    string
	problem string
	failed  map[uuid.UUID]string
	order   []uuid.UUID
}

// leavePendingBlock reads and words the review page's pending block for head office; nil when the service is not
// wired, the reader is not head office, or nothing waits and no decision is being answered (the page is then the page
// it was: the golden).
func (a *AdminAuth) leavePendingBlock(r *http.Request, res *pendingResult, zone *time.Location) *components.LeavePendingView {
	if a.leaveScreens == nil || !a.headOffice(r) {
		return nil
	}
	got, err := a.leaveScreens.PendingLeave(r.Context(), httpx.AdminOf(r).Admin.Actor())
	if err != nil {
		a.log.Error("panel: could not read the pending leave", "err", err)
		return &components.LeavePendingView{Unread: true}
	}
	if got.Total == 0 && res == nil {
		return nil
	}
	return pendingView(got, res, zone)
}

// pendingView words the block.
func pendingView(p leave.Pending, res *pendingResult, zone *time.Location) *components.LeavePendingView {
	v := &components.LeavePendingView{Action: leaveDecideHref}
	listed := map[uuid.UUID]bool{}
	for _, rec := range p.Records {
		listed[rec.ID] = true
		row := components.LeavePendingRow{
			ID: rec.ID.String(), Person: rec.Person, Dates: leaveDates(rec.From, rec.Through), Kind: string(rec.Code),
			Word: shiftLabelWords[shifts.LabelKind(rec.Code)], Writer: rec.Writer, Origin: leaveOriginWords[rec.Origin],
			Since: rec.Since.In(zone).Format("2 Jan 15:04"),
		}
		if res != nil {
			row.Failure = res.failed[rec.ID]
		}
		v.Rows = append(v.Rows, row)
	}
	if p.Total > len(p.Records) {
		v.More = fmt.Sprintf("Showing the first %d of %d. Decide these and the rest follow.", len(p.Records), p.Total)
	}
	if res != nil {
		v.Done, v.Problem = res.done, res.problem
		for _, id := range res.order {
			if !listed[id] {
				v.Unlisted = append(v.Unlisted, res.failed[id])
			}
		}
	}
	return v
}

// leaveQuickReasons word the gate's reasons on the quick component's one line, in leaverules' priority order. A full-
// time person's permanent "no Day Off" is not repeated (HR-REF §3.3.1); a reason RefusalFor withholds never reaches
// here -- DayTypes draws its button open.
var leaveQuickReasons = []struct {
	reason leaverules.Reason
	word   string
}{
	{leaverules.ReasonWeekLocked, "Week locked"},
	{leaverules.ReasonPunched, "The day has punches"},
	{leaverules.ReasonTypeOff, "A type is turned off"},
	{leaverules.ReasonNoEmploymentType, "Set the employment type first"},
	{leaverules.ReasonOnlyDayOff, "Only Day Off for staff who aren't full time"},
	{leaverules.ReasonWeeklyOffCap, "Weekly offs full this week"},
	{leaverules.ReasonAnnualUsedUp, "Annual leave used up"},
	{leaverules.ReasonUnpaidLocked, "Unpaid opens once annual leave is used up"},
	{leaverules.ReasonSickLimit, "Sick leave limit reached"},
	{leaverules.ReasonMaternityLimit, "Maternity leave used"},
}

// leaveQuickView is the quick component's view model over the editor's one reader (leave.QuickLeave: DayTypes on the
// Actual side, and the active record's id): six buttons, their counters (shiftBadge: the domain decides who is shown
// which), the closed reasons on one line, the day's live record with "Remove", the half-pay warning.
func leaveQuickView(q leave.QuickLeave, employee uuid.UUID, day workweek.Date) components.LeaveQuickView {
	d := q.DayTypes
	v := components.LeaveQuickView{
		MarkAction: leaveMarkHref, CancelAction: leaveCancelHref,
		EmployeeID: employee.String(), Day: day.String(),
	}
	if d.Active != "" {
		v.Active = &components.LeaveQuickActive{
			RecordID: q.ActiveID.String(), Code: string(d.Active), Word: shiftLabelWords[shifts.LabelKind(d.Active)],
			Pending: q.ActiveStatus == leaverules.Pending, Planned: q.ActiveStatus == leaverules.Planned,
			// The lock's rule is the domain's (QuickLeave): a planned label's Remove stays open in a locked week.
			ConfirmOpen: q.ConfirmOpen(), RemoveOpen: q.RemoveOpen(),
		}
		return v
	}
	closed := map[leaverules.Reason]bool{}
	for _, t := range d.Types {
		b := components.LeaveQuickButton{Code: string(t.Code), Word: shiftLabelWords[shifts.LabelKind(t.Code)], Enabled: d.Markable && t.Open}
		b.Count, b.CountTone, b.CountHint = shiftBadge(t.Code, d)
		if !t.Open && t.Reason != leaverules.NoReason {
			closed[t.Reason] = true
		}
		v.Buttons = append(v.Buttons, b)
	}
	if !d.Markable {
		v.Note = shiftSentenceLabelOutOfView
		return v
	}
	var words []string
	for _, q := range leaveQuickReasons {
		if closed[q.reason] {
			words = append(words, q.word)
		}
	}
	v.Reasons = strings.Join(words, " · ")
	if d.Sick.Shown && d.Sick.HalfPay {
		v.HalfPay = shiftEditHalfPay
	}
	return v
}

// pendingInvalid words the pending block's press that could not be read: no row chosen, a rejection without its
// reason, or anything else (a reason over 1000 characters, a forged id). Nothing was decided in each.
func pendingInvalid(form url.Values) string {
	switch {
	case len(form["record"]) == 0:
		return "Choose at least one leave to decide. Nothing was decided."
	case strings.TrimSpace(form.Get("decision")) == "reject" && strings.TrimSpace(form.Get("reason")) == "":
		return "Say why the leave is rejected, then press Reject again. Nothing was decided."
	}
	return "We could not read that decision. Nothing was decided."
}
