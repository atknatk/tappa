package handler

// overtime.go -- THE OVERTIME PAGE (M17-40; docs/plan/m17-ik.md M17-40, HR-REF §1.2.5, §4.4, §4.5.3): one payroll
// month of the view's people, each week's signed balance against the contract hours and the month's result, read
// only.
//
// THE PARITY SWITCH (choice 1). Overtime is read from the single path alone, so the page exists only for a business the
// parity release switch is on for: while it is off -- or while the page's readers are not wired -- every route here
// answers the router's own 404 and the tab is not drawn (pages.SwitchSections, OvertimeOnly). The reader's own
// ErrNotAvailable is the second belt.
//
// THE VIEW (choice 2) is M17-04's: the branch selector's view (viewOf). The rows are the month's people of that view
// (tenant.Staff.OvertimeRows: the view in the statement, the home unit on the month's last day). An empty view -- a
// branch manager with no branch chosen -- is an empty page and reads no person data: only the business's day (Today,
// for the month and the stepper), neither the rows nor the overtime reader. A ?person= is asked of the person card's
// scope (ActEmployeeRead through the card's view) BEFORE anything is read: a person outside it gets the card's one 404
// and never reaches a reader (Kabul 4), since the overtime reader scores whoever it is handed and carries no view.
//
// WHO IS SCORED, AND THE OPEN ANSWERS. Head office's view calls the reader; its two open fields agree under every
// option (T6, T9), and T5 is the recommended (b), provisional -- the reader's rule, wired with M17-39 (OvertimeDeps.WeekOver). A branch's view does NOT call the reader: its minutes
// (T6) and its credit (T9) wait on the user, as Work Hours draws a branch no Fixed or Overtime (M17-39), so a branch
// gets its rows with the figures marked as not available yet. Not drawn anywhere yet: the credit line (T17), the
// footer and summary (T20), a locked week's own state (T7, T8, T10 -- every week is the live read, grid.LiveWeeks) and
// the window note (T5, T6).
//
// EVERY FIGURE IS THE READER'S (Kabul 9): the handler prints minutes and orders rows; it adds, nets and balances
// nothing. The order is choice 9's: the month's net overtime descending -- a person's overtime first, then the smaller
// shortfall, then the larger; the reader gives one of the two at most -- then the name, then the id.

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/overtime"
	"github.com/atknatk/tappa/internal/domain/shiftplan"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workhours/grid"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/httpx"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/web/templates/pages"
)

// overtimeHref is the page's route.
var overtimeHref = mustSectionHref(pages.TabOvertime)

// panelOvertimeRows is the slice of tenant.Staff the page reads its rows through.
type panelOvertimeRows interface {
	OvertimeRows(ctx context.Context, tenantID uuid.UUID, m workweek.Month, view permission.View) ([]tenant.OvertimeRow, error)
}

// panelOvertimeFigures is the overtime reader (grid.Service.Overtime, M17-38).
type panelOvertimeFigures interface {
	Overtime(ctx context.Context, q grid.OvertimeQuery) ([]grid.OvertimePerson, error)
}

// panelOvertimeToday is the business's day and zone (shifts.Service.Today): the default month and T5's clock.
type panelOvertimeToday interface {
	Today(ctx context.Context, tenantID uuid.UUID) (workweek.Date, *time.Location, error)
}

// OvertimeDeps is what the Overtime page needs. Rows, Figures, Today, On and WeekOver are required for the page to exist.
type OvertimeDeps struct {
	Rows    panelOvertimeRows
	Figures panelOvertimeFigures
	Today   panelOvertimeToday
	// On is the parity release switch (FD-1): whether the business reads hours through parity.
	On func(tenantID uuid.UUID) bool
	// WeekOver is T5's rule, built from the business's day: whether a week is over. The page writes no week-over logic
	// of its own.
	// TODO(M17-39): M17-39 changes the reader's T5 seam to an explicit rule and an instant (announced as a
	// WeekOverSundayBusinessDay rule plus Now; names to be confirmed). Once it lands and this branch is rebased on it, the
	// call site passes that rule -- the recommended (b): the week is over when the person's Sunday business day ends,
	// at Monday's cutoff -- and this field goes. Until it is set the page is as unwired as without a reader: no tab,
	// and the route answers 404.
	WeekOver func(today workweek.Date) func(workweek.Week) bool
	// TooMany is the reader's refusal of a month past the read cap: the rows are drawn, no figure.
	TooMany error
}

// overtimeDeps is the panel's copy, with the nil interfaces normalised.
type overtimeDeps struct {
	rows     panelOvertimeRows
	figures  panelOvertimeFigures
	today    panelOvertimeToday
	on       func(uuid.UUID) bool
	weekOver func(workweek.Date) func(workweek.Week) bool
	tooMany  error
}

// Overtime gives the panel the Overtime page (M17-40). Without it -- or without one of its readers or its switch -- the
// tab is not drawn and the route answers 404.
func Overtime(d OvertimeDeps) AdminAuthOption {
	return func(a *AdminAuth) {
		o := overtimeDeps{on: d.On, weekOver: d.WeekOver, tooMany: d.TooMany}
		if !isNil(d.Rows) {
			o.rows = d.Rows
		}
		if !isNil(d.Figures) {
			o.figures = d.Figures
		}
		if !isNil(d.Today) {
			o.today = d.Today
		}
		a.overtime = o
	}
}

// overtimeOn reports whether the page exists for the business: its readers are wired and the switch is on.
func (a *AdminAuth) overtimeOn(tenantID uuid.UUID) bool {
	d := a.overtime
	return d.rows != nil && d.figures != nil && d.today != nil && d.weekOver != nil && d.on != nil && d.on(tenantID)
}

var problemOvertimeMonth = pages.ProblemView{
	Title:   "That month could not be read",
	Message: "The month must be in the form YYYY-MM between 2000 and 2099. Nothing was changed.",
	Hint:    "Use the month arrows on the Overtime page.",
}

// overtimeMonth parses ?month= (YYYY-MM, 2000-01 ... 2099-12; CLAUDE.md §7: out of range is 400 before any read).
func overtimeMonth(raw string) (workweek.Month, bool) {
	if len(raw) != 7 || raw[4] != '-' {
		return workweek.Month{}, false
	}
	d, err := workweek.ParseDate(raw + "-01")
	if err != nil || d.Year < 2000 || d.Year > 2099 {
		return workweek.Month{}, false
	}
	return workweek.MonthOf(d), true
}

// overtimeURL is the page's address for a month (and the person it was opened for, if any).
func overtimeURL(m workweek.Month, person string) string {
	q := url.Values{}
	q.Set("month", m.String())
	if person != "" {
		q.Set("person", person)
	}
	return overtimeHref + "?" + q.Encode()
}

// overtimeSection draws the page.
func (a *AdminAuth) overtimeSection(w http.ResponseWriter, r *http.Request) {
	id := httpx.AdminOf(r)
	if !a.overtimeOn(id.TenantID()) {
		http.NotFound(w, r)
		return
	}
	q := r.URL.Query()
	var month workweek.Month
	asked := q.Get("month") != ""
	if asked {
		m, ok := overtimeMonth(q.Get("month"))
		if !ok {
			a.renderProblem(w, r, http.StatusBadRequest, problemOvertimeMonth)
			return
		}
		month = m
	}
	view, ok := a.viewOrUnavailable(w, r)
	if !ok {
		return
	}
	// The matrix's act (choice 1, ActWorkHours): head office, or a branch manager inside its branch. viewOf hands a
	// branch its own selected branch alone, so a refusal here is an empty view: no person data is read.
	if !view.Empty() && !permission.Decide(reviewActor(id.Admin), permission.ActWorkHours, permission.Target{Locations: view.Locations()}).Allow {
		view = permission.View{}
	}
	// A person from the request is asked of the card's scope before any read (Kabul 4): one 404 for another branch's,
	// another business's and nobody's.
	var person uuid.UUID
	if raw := q.Get("person"); raw != "" {
		p, err := uuid.Parse(raw)
		if err != nil || a.card == nil || view.Empty() {
			a.renderProblem(w, r, http.StatusNotFound, problemCardUnknown)
			return
		}
		if _, err := a.card.Card(r.Context(), id.TenantID(), p, view); err != nil {
			if !errors.Is(err, tenant.ErrUnknownEmployee) {
				a.log.Error("panel: could not ask the overtime person's card", "err", err)
				a.renderProblem(w, r, http.StatusServiceUnavailable, problemPanelUnavailable)
				return
			}
			a.log.Info("panel: an overtime person nobody can see here was asked for", "actor_id", id.Admin.AdminUserID)
			a.renderProblem(w, r, http.StatusNotFound, problemCardUnknown)
			return
		}
		person = p
	}

	v := pages.OvertimeView{PanelChrome: a.chrome(r, pages.TabOvertime)}
	v.Title, v.Kicker = "Overtime", "The hours"
	today, _, err := a.overtime.today.Today(r.Context(), id.TenantID())
	if err != nil {
		a.log.Error("panel: could not read the business's day for overtime", "err", err)
		v.Failed, v.RetryHref = true, r.URL.RequestURI()
		a.renderScripted(w, r, http.StatusServiceUnavailable, v.PanelChrome, pages.AdminOvertime(v))
		return
	}
	if !asked {
		month = workweek.MonthOf(today)
	}
	keep := ""
	if person != uuid.Nil {
		keep, v.Person = person.String(), person.String()
	}
	v.Month = monthLabel(month)
	v.Step = pages.OvertimeStep{PrevHref: overtimeURL(month.Prev(), keep), NextHref: overtimeURL(month.Next(), keep)}
	for _, wk := range month.Weeks() {
		v.Weeks = append(v.Weeks, pages.OvertimeWeekHead{Range: dayMonth(wk.Monday()) + " — " + dayMonth(wk.Sunday())})
	}
	if view.Empty() {
		v.NoView = true
		a.renderScripted(w, r, http.StatusOK, v.PanelChrome, pages.AdminOvertime(v))
		return
	}
	rows, err := a.overtime.rows.OvertimeRows(r.Context(), id.TenantID(), month, view)
	if err != nil {
		a.log.Error("panel: could not read the overtime rows", "err", err)
		v.Failed, v.RetryHref = true, r.URL.RequestURI()
		a.renderScripted(w, r, http.StatusServiceUnavailable, v.PanelChrome, pages.AdminOvertime(v))
		return
	}
	if person != uuid.Nil {
		rows = slices.DeleteFunc(rows, func(row tenant.OvertimeRow) bool { return row.EmployeeID != person })
	}

	figures := map[uuid.UUID]overtime.MonthResult{}
	// Head office alone is scored (the file comment): a branch's minutes and credit wait on T6 and T9.
	if !view.All() {
		v.Pending = true
	} else if len(rows) > 0 {
		ids := make([]uuid.UUID, len(rows))
		for i, row := range rows {
			ids[i] = row.EmployeeID
		}
		got, err := a.overtime.figures.Overtime(r.Context(), grid.OvertimeQuery{
			TenantID: id.TenantID(), Month: month, People: ids,
			// Bekleyen: T5 — provisional (recommended b): the week is over when the person's Sunday business day ends,
			// at Monday's cutoff. TODO(M17-39): the reader's own (b) rule once M17-39 lands (OvertimeDeps.WeekOver).
			Finished: a.overtime.weekOver(today),
			// Bekleyen: T6 — all options agree here (head office counts a partner venue's punches under (a), (b) and (c)).
			Partners: grid.PartnersCounted,
			// Bekleyen: T9 — all options agree here (head office's view is the whole business under (a) and (b)).
			CreditView: permission.ViewAll(),
		})
		switch {
		case err == nil:
			for _, p := range got {
				figures[p.EmployeeID] = p.Month
			}
		case a.overtime.tooMany != nil && errors.Is(err, a.overtime.tooMany):
			a.log.Warn("panel: the overtime month is past the read cap", "err", err)
			v.TooMany = true
		default:
			a.log.Error("panel: could not read the overtime figures", "err", err)
			v.Failed, v.RetryHref = true, r.URL.RequestURI()
			a.renderScripted(w, r, http.StatusServiceUnavailable, v.PanelChrome, pages.AdminOvertime(v))
			return
		}
	}
	scored := !v.Pending && !v.TooMany
	if scored {
		sortOvertimeRows(rows, figures)
	}
	for _, row := range rows {
		v.Rows = append(v.Rows, overtimeRowOf(row, figures[row.EmployeeID], scored, view))
	}
	a.renderScripted(w, r, http.StatusOK, v.PanelChrome, pages.AdminOvertime(v))
}

// monthLabel is "June 2026".
func monthLabel(m workweek.Month) string {
	f := m.First()
	return f.Month.String() + " " + strconv.Itoa(f.Year)
}

// sortOvertimeRows is choice 9's order over the reader's totals: overtime descending, then the shortfall ascending
// (a month has one of the two at most, so this is the signed net descending without computing it), then the name,
// then the id's bytes. A person the reader gave no month sorts as a zero.
func sortOvertimeRows(rows []tenant.OvertimeRow, figures map[uuid.UUID]overtime.MonthResult) {
	slices.SortStableFunc(rows, func(x, y tenant.OvertimeRow) int {
		fx, fy := figures[x.EmployeeID].Totals, figures[y.EmployeeID].Totals
		switch {
		case fx.Overtime != fy.Overtime:
			if fx.Overtime > fy.Overtime {
				return -1
			}
			return 1
		case fx.Deficit != fy.Deficit:
			if fx.Deficit < fy.Deficit {
				return -1
			}
			return 1
		}
		if c := strings.Compare(x.Name, y.Name); c != 0 {
			return c
		}
		return bytes.Compare(x.EmployeeID[:], y.EmployeeID[:])
	})
}

// overtimeIneligible is choice 6's sentence per reason (T3 (a), T11 (a)).
var overtimeIneligible = map[overtime.Reason]string{
	overtime.NoPayType:    "Not eligible — no pay type",
	overtime.Hourly:       "Not eligible — paid hourly",
	overtime.Daily:        "Not eligible — paid daily",
	overtime.NotFullTime:  "Not eligible — not full time",
	overtime.NoFixedHours: "Not eligible — no contract hours",
}

// overtimeNone is the dash of a figureless cell.
const overtimeNone = "—"

// overtimeRowOf prints one row. scored is false for a branch's view and a month past the read cap: the person cell
// alone.
func overtimeRowOf(row tenant.OvertimeRow, m overtime.MonthResult, scored bool, view permission.View) pages.OvertimeRowView {
	code := row.Code
	if code == "" {
		code = overtimeNone
	}
	home := row.HomeName
	if !row.HasHome || home == "" {
		home = overtimeNone
	}
	out := pages.OvertimeRowView{ID: row.EmployeeID.String(), Name: row.Name, Who: code + " · " + home}
	if !scored {
		return out
	}
	if !m.Eligible {
		out.Ineligible = overtimeIneligible[m.Reason]
		if out.Ineligible == "" {
			out.Ineligible = "Not eligible"
		}
		return out
	}
	open := row.HasHome && view.Shows(row.Home.LocationID)
	for _, wk := range m.Weeks {
		out.Cells = append(out.Cells, overtimeCellOf(wk, row.Home, open))
	}
	switch {
	case m.Overtime > 0:
		out.Net = signedFigure(m.Overtime)
	case m.Deficit > 0:
		out.Net = signedFigure(-m.Deficit)
	default:
		out.Net = pages.OvertimeFigure{Text: overtimeNone, Tone: "none"}
	}
	out.NetIncomplete = m.Incomplete
	out.NoPunches = m.Exempt == overtime.NoPunches
	return out
}

// overtimeCellOf prints one week (choice 5; first match wins): outside the employment window or ineligible "—", a week
// that is not over says so, else the signed balance with its partial and incomplete marks and its hint.
func overtimeCellOf(wk overtime.WeekResult, home tenant.Unit, open bool) pages.OvertimeCellView {
	switch {
	case wk.State == overtime.NotEmployed || wk.Reason != "":
		return pages.OvertimeCellView{OvertimeFigure: pages.OvertimeFigure{Text: overtimeNone, Tone: "none"}}
	case wk.State == overtime.NotOver:
		return pages.OvertimeCellView{OvertimeFigure: pages.OvertimeFigure{Text: "week not over", Tone: "none"}}
	}
	c := pages.OvertimeCellView{
		OvertimeFigure: signedFigure(wk.Balance), Partial: wk.Partial, Incomplete: wk.Incomplete,
		Hint: shiftplan.FormatScreen(wk.Worked) + " worked, " + shiftplan.FormatScreen(wk.Owed) + " due, " +
			shiftplan.FormatScreen(wk.Credit) + " leave credit",
	}
	if open {
		c.Href = workHoursURL(home.Key(), wk.Week)
	}
	return c
}

// signedFigure prints signed minutes: "+2h 5m", "-1h 30m" (tomato, the minus in the text), "0h 0m" (muted).
func signedFigure(minutes int64) pages.OvertimeFigure {
	switch {
	case minutes > 0:
		return pages.OvertimeFigure{Text: "+" + shiftplan.FormatScreen(minutes)}
	case minutes < 0:
		return pages.OvertimeFigure{Text: shiftplan.FormatScreen(minutes), Tone: "neg"}
	}
	return pages.OvertimeFigure{Text: shiftplan.FormatScreen(0), Tone: "none"}
}
