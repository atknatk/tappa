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
// option (T6, T9), and T5 is the reader's rule (workweek.WeekOverRule), passed as the recommended (b), provisional, with
// the request's instant -- the page writes no week-over logic: every week cell is the reader's. A branch's view does
// NOT call the reader: its minutes (T6) and its credit (T9) wait on the user, as Work Hours draws a branch no Fixed or
// Overtime (M17-39), so a branch gets its rows with the figures marked as not available yet.
//
// A LOCKED WEEK (T7 (a), T10 (a)) is the reader's: scored from its lock's snapshot (grid.SnapshotWeeks), its hint says
// "as locked" and names the frozen credit days (the snapshot keeps no credit minutes), and a frozen "not eligible" with
// no live reason is its own sentence.
//
// A WEEK LOCKED BEFORE PHASE E (T8 (a)) is "Not computed when the week was locked" -- never the live read (ADR 0053
// §2.2) -- and its month has no net: a muted "—" and the sentence that says to lock the week again.
//
// NOT DRAWN YET. Waiting on the user: the credit line (T17), the footer and summary (T20) and the window note (T5, T6).
//
// THE AMBER ROW (choice 10). A person whose worked records in the month sit at more than one venue -- each venue is one
// unit by workhours.UnitOf's rule: the home venue the home unit, any other venue the venue's own -- is drawn amber with
// the units named, the home unit by its panel name and any other by its venue's. A branch's view reads no partner
// punch and names only its own venues: an own venue outside the view is "another branch", once however many there
// are; head office's names a partner venue by the holding's read or "Elsewhere" (tenant.OvertimeRows).
//
// THE SENTENCES AND THE WARNING (choices 8 and 12). The intro names the view ("all branches", or the branch's venue)
// and says the month is netted, beside Work Hours' weekly, per-unit Overtime column. T18 (a)'s warning lists the rows
// whose card leaves their overtime off (no pay type, no employment type, or monthly pay with 0 contract hours); it is
// built from the rows alone, so a branch's counts and links only its own people. A name -- the row's and the
// warning's -- links the card only when the card opens for the view (tenant.CardOpensIn, the card's own scope over
// the profile venue): a person who moved branch is the branch's row by the dated unit and an unlinked name.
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

// OvertimeDeps is what the Overtime page needs. Rows, Figures, Today and On are required for the page to exist.
type OvertimeDeps struct {
	Rows    panelOvertimeRows
	Figures panelOvertimeFigures
	Today   panelOvertimeToday
	// On is the parity release switch (FD-1): whether the business reads hours through parity.
	On func(tenantID uuid.UUID) bool
	// Now is the clock the reader's T5 instant is read from (WorkHoursDeps.Now's form); nil is time.Now.
	Now func() time.Time
	// TooMany is the reader's refusal of a month past the read cap: the rows are drawn, no figure.
	TooMany error
}

// overtimeDeps is the panel's copy, with the nil interfaces normalised.
type overtimeDeps struct {
	rows    panelOvertimeRows
	figures panelOvertimeFigures
	today   panelOvertimeToday
	on      func(uuid.UUID) bool
	now     func() time.Time
	tooMany error
}

// Overtime gives the panel the Overtime page (M17-40). Without it -- or without one of its readers or its switch -- the
// tab is not drawn and the route answers 404.
func Overtime(d OvertimeDeps) AdminAuthOption {
	return func(a *AdminAuth) {
		o := overtimeDeps{on: d.On, now: d.Now, tooMany: d.TooMany}
		if o.now == nil {
			o.now = time.Now
		}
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
	return d.rows != nil && d.figures != nil && d.today != nil && d.on != nil && d.on(tenantID)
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
				a.log.Error("panel: could not ask the overtime person's card", "class", logErrClass(err))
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
		a.log.Error("panel: could not read the business's day for overtime", "class", logErrClass(err))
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
	v.Month = overtimeMonthLabel(month)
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
		a.log.Error("panel: could not read the overtime rows", "class", logErrClass(err))
		v.Failed, v.RetryHref = true, r.URL.RequestURI()
		a.renderScripted(w, r, http.StatusServiceUnavailable, v.PanelChrome, pages.AdminOvertime(v))
		return
	}
	if person != uuid.Nil {
		rows = slices.DeleteFunc(rows, func(row tenant.OvertimeRow) bool { return row.EmployeeID != person })
	}
	v.Where = a.overtimeWhere(r, id.TenantID(), view)
	// T18 (a): the warning is the rows' own gaps -- the row read asked the card fields for these ids alone.
	v.Gaps = overtimeGapViews(rows)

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
			WeekOver: workweek.WeekOverSundayBusinessDay, // Bekleyen: T5 — provisional (recommended b)
			Now:      a.overtime.now(),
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
			a.log.Warn("panel: the overtime month is past the read cap", "class", logErrClass(err))
			v.TooMany = true
		default:
			a.log.Error("panel: could not read the overtime figures", "class", logErrClass(err))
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

// overtimeWhere names the view in the page's sentences (choice 8's "{branch}"): head office's is the whole business; a
// branch's is its venue, read through the view (the venue read filters by it). A failed read is logged and the
// sentence falls back to "your branch" -- the name is a label, and the rows are still the view's.
func (a *AdminAuth) overtimeWhere(r *http.Request, tenantID uuid.UUID, view permission.View) string {
	if view.All() {
		return "all branches"
	}
	screen, err := a.venues.Screen(r.Context(), tenantID, view)
	if err != nil {
		a.log.Error("panel: could not read the branch's name for overtime", "class", logErrClass(err))
		return "your branch"
	}
	if len(screen.Venues) != 1 {
		return "your branch"
	}
	return screen.Venues[0].Name
}

// overtimeGapViews is T18 (a)'s list: each row whose card leaves its overtime off, in the rows' order.
func overtimeGapViews(rows []tenant.OvertimeRow) []pages.OvertimeGapView {
	var out []pages.OvertimeGapView
	for _, row := range rows {
		if !row.Gaps.Any() {
			continue
		}
		var what []string
		if row.Gaps.NoPayType {
			what = append(what, "no pay type")
		}
		if row.Gaps.NoEmploymentType {
			what = append(what, "no employment type")
		}
		if row.Gaps.NoContractHours {
			what = append(what, "no contract hours")
		}
		g := pages.OvertimeGapView{Name: row.Name, What: strings.Join(what, ", ")}
		if row.CardInView {
			g.Href = cardHref(row.EmployeeID)
		}
		out = append(out, g)
	}
	return out
}

// overtimeMonthLabel is "June 2026".
func overtimeMonthLabel(m workweek.Month) string {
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
	// T10 (a): the lock froze the bit, not the reason.
	overtime.IneligibleWhenLocked: "Not eligible — when the week was locked",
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
	out := pages.OvertimeRowView{ID: row.EmployeeID.String(), Name: row.Name, Who: code + " · " + home, Units: overtimeUnitsOf(row)}
	if row.CardInView {
		out.CardHref = cardHref(row.EmployeeID)
	}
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
	if m.NotComputed {
		// No net, so no "no shortfall charged" either.
		out.Net, out.NetNotComputed, out.NoPunches = pages.OvertimeFigure{Text: overtimeNone, Tone: "none"}, overtimeNetNotComputed, false
	}
	return out
}

// overtimeWeekNotComputed and overtimeNetNotComputed are T8 (a)'s cell and month: a week whose lock snapshot predates
// Phase E keeps no figure, and the month is not netted short of it.
const (
	overtimeWeekNotComputed = "Not computed when the week was locked"
	overtimeNetNotComputed  = "Not computed: a week was locked before overtime was kept. Unlock the week and lock it again."
)

// overtimeUnitsOf is choice 10's line: the units of the person's worked venues when there is more than one, "" otherwise.
// The venues are tenant.OvertimeRows' order (name, then id); the home venue is named as the home unit, and a generic
// name (tenant.OvertimeVenue.Generic: "another branch", or "Elsewhere" for a partner venue left unnamed) is written
// once. When that one generic name is all that is left -- head office's person at two partner venues the holding's
// read left unnamed --, the line says so in a sentence of its own. (A branch's venues outside the view are already one
// entry, tenant.OvertimeRows: a person who worked only outside the branch is one venue and a plain row.)
func overtimeUnitsOf(row tenant.OvertimeRow) string {
	if len(row.Worked) < 2 {
		return ""
	}
	names := make([]string, 0, len(row.Worked))
	var generic []tenant.OvertimeVenue
	var seen []uuid.UUID
	for _, v := range row.Worked {
		name := v.Name
		if !v.Partner && row.HasHome && row.HomeName != "" && v.LocationID == row.Home.LocationID {
			name = row.HomeName
		}
		if v.Generic {
			if slices.ContainsFunc(generic, func(g tenant.OvertimeVenue) bool { return g.Name == v.Name }) {
				continue
			}
			generic = append(generic, v)
		} else {
			// A venue is written once, first seen first. Names are not unique in a business (no constraint on
			// locations' names), so two venues of one name are two entries -- each was worked at.
			if slices.Contains(seen, v.LocationID) {
				continue
			}
			seen = append(seen, v.LocationID)
		}
		names = append(names, name)
	}
	if len(names) == 1 {
		// One name left: unnamed partner venues are still several venues; venues outside a branch's view are one
		// (written once here too, should the read ever hand two), and so is one venue handed twice: a plain row.
		if len(generic) == 1 && generic[0].Partner {
			return "Worked at more than one unit, all of them at partner venues"
		}
		return ""
	}
	return "Worked at more than one unit: " + strings.Join(names, ", ")
}

// overtimeCellOf prints one week (choice 5; first match wins): outside the employment window or ineligible "—", a week
// that is not over says so, else the signed balance with its partial and incomplete marks and its hint.
func overtimeCellOf(wk overtime.WeekResult, home tenant.Unit, open bool) pages.OvertimeCellView {
	switch {
	case wk.State == overtime.NotEmployed || wk.Reason != "":
		return pages.OvertimeCellView{OvertimeFigure: pages.OvertimeFigure{Text: overtimeNone, Tone: "none"}}
	case wk.State == overtime.NotComputed:
		// The link stays: the week is relocked on Work Hours.
		c := pages.OvertimeCellView{OvertimeFigure: pages.OvertimeFigure{Text: overtimeWeekNotComputed, Tone: "none"}}
		if open {
			c.Href = workHoursURL(home.Key(), wk.Week)
		}
		return c
	case wk.State == overtime.NotOver:
		return pages.OvertimeCellView{OvertimeFigure: pages.OvertimeFigure{Text: "week not over", Tone: "none"}}
	}
	c := pages.OvertimeCellView{
		OvertimeFigure: signedFigure(wk.Balance), Partial: wk.Partial, Incomplete: wk.Incomplete,
		Hint: shiftplan.FormatScreen(wk.Worked) + " worked, " + shiftplan.FormatScreen(wk.Owed) + " due, " +
			shiftplan.FormatScreen(wk.Credit) + " leave credit",
	}
	if wk.Locked {
		// The snapshot keeps the credit days, not their minutes (T7 (a)): the frozen due is already net of them.
		c.Hint = shiftplan.FormatScreen(wk.Worked) + " worked, " + shiftplan.FormatScreen(wk.Owed) + " due, " +
			plural(wk.CreditDays, "leave credit day", "leave credit days") + ", as locked"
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
