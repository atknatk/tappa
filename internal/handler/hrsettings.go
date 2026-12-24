package handler

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/leave"
	"github.com/atknatk/tappa/internal/domain/leaverules"
	"github.com/atknatk/tappa/internal/domain/shifts"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/httpx"
	"github.com/atknatk/tappa/web/templates/pages"
)

// HEAD OFFICE'S HR SETTINGS (M17-24; docs/plan/m17-ik.md M17-24, ADR 0052 Ç7): the public holidays of a year, the six
// leave types' numbers and the HR parameters -- internal/domain/leave's settings.go and holidays.go.
//
// ACCESS (choice 1): every route here is class 1 (head-office) in the scope inventory, the page included -- a branch
// manager meets the gate's one 403 before any of this runs, and the domain asks ActLeaveSettings again inside each
// transaction. The five presses are in mountWriting's MAIN group: the Origin check, and the suspension's refusal (ADR
// 0025 §3's exception list is not widened).
//
// THE ANSWERS: a press that writes (or changes nothing) comes back to the page with a 303 and the outcome's word; a
// refused press re-renders the page with its status -- 400 for a value outside its bounds (a year outside 2000-2100
// included), 404 for a holiday that is no longer live, 409 for a day that already has one -- and nothing written.
//
// LOGS: a refusal is logged by its status and closed class word; never a holiday's name, a value or PgError.Detail.

const (
	hrSettingsHref      = "/admin/hr"
	hrSettingsSaveHref  = "/admin/hr/settings"
	hrTypesHref         = "/admin/hr/types"
	hrHolidayAddHref    = "/admin/hr/holidays"
	hrHolidayEditHref   = "/admin/hr/holidays/edit"
	hrHolidayRemoveHref = "/admin/hr/holidays/remove"
	hrHolidaySeedHref   = "/admin/hr/holidays/seed"
)

// hrPendingHref is where a type's pending count leads: the review page's pending leave block, whose fixed anchor is
// M17-25's (components/leavepending.templ, id="leave-pending"; drawn to head office while leave waits).
var hrPendingHref = reviewHref + "#leave-pending"

// maxHRWriteBody bounds a press: a few short fields.
const maxHRWriteBody = 8 << 10

// panelHR is the slice of internal/domain/leave the HR settings screen reads and writes through.
type panelHR interface {
	HRPage(ctx context.Context, actor leave.Actor, year int) (leave.HRPage, error)
	SaveSettings(ctx context.Context, actor leave.Actor, next leaverules.Settings) ([]string, error)
	SaveLeaveType(ctx context.Context, actor leave.Actor, next leaverules.TypeConfig) (leave.TypeSaved, error)
	AddHoliday(ctx context.Context, actor leave.Actor, cmd leave.HolidayCmd) (uuid.UUID, error)
	ChangeHoliday(ctx context.Context, actor leave.Actor, cmd leave.HolidayEdit) ([]string, error)
	RemoveHoliday(ctx context.Context, actor leave.Actor, id uuid.UUID) error
	SeedHolidays(ctx context.Context, actor leave.Actor, year int) (int, error)
}

// HRSettings gives the panel head office's HR settings screen (M17-24). Without it the tab is not drawn
// (PanelChrome.HR), the page says it is not available and the presses answer 503 and write nothing.
func HRSettings(s panelHR) AdminAuthOption {
	return func(a *AdminAuth) {
		if !isNil(s) {
			a.hr = s
		}
	}
}

// The screen's sentences for a press's outcome. The source's meaning in our own words.
const (
	hrSentenceNotHere       = "HR settings are not available in this panel."
	hrSentenceUnreadable    = "The form could not be read. Nothing was saved; try again."
	hrSentenceYear          = "Choose a year from 2000 to 2100."
	hrSentenceSettings      = "Check the numbers: the divisor is 1 to 7, weekly offs 0 to 7, and the day counts 0 to 366."
	hrSentenceTypes         = "Check the numbers: paid days are 0 to 366."
	hrSentenceHoliday       = "Check the holiday: a date from 2000 to 2100, a name of 1 to 100 characters, and a kind."
	hrSentenceHolidayDate   = "A holiday keeps its date. To move one, remove it and add it again."
	hrSentenceHolidayTaken  = "That day already has a holiday. Edit it, or remove it first."
	hrSentenceNoHoliday     = "That holiday is no longer on the list."
	hrSentenceHolidayUnread = "That holiday could not be read. Nothing was removed; reload the page and try again."
	hrSentenceUnchanged     = "Nothing changed."
	hrSentenceSettingsDone  = "HR settings saved."
	hrSentenceAdded         = "Holiday added."
	hrSentenceChanged       = "Holiday saved."
	hrSentenceRemoved       = "Holiday removed."
)

// hrDoneWords are the outcome words a press's redirect carries; anything else is no notice.
var hrDoneWords = []string{"settings", "type", "added", "changed", "removed", "seeded", "unchanged"}

// hrKindLabels word the four holiday kinds, in the screen's order (leave.HolidayKinds).
var hrKindLabels = map[leaverules.HolidayKind]string{
	leaverules.HolidayPublic:    "Public",
	leaverules.HolidayNational:  "National",
	leaverules.HolidayReligious: "Religious",
	leaverules.HolidayInLieu:    "In lieu",
}

// hrTypeLabel is a leave type's name on the screen: the Shifts page's words.
func hrTypeLabel(code leaverules.Code) string {
	if w, ok := shiftLabelWords[shifts.LabelKind(code)]; ok {
		return w
	}
	return string(code)
}

// hrUnavailable answers a request when the panel has no HR service: the page says so (200, no form); a press is 503.
func (a *AdminAuth) hrUnavailable(w http.ResponseWriter, r *http.Request) bool {
	if a.hr != nil {
		return false
	}
	if r.Method == http.MethodGet {
		v := pages.HRSettingsView{PanelChrome: a.chrome(r, pages.TabHR), Problem: hrSentenceNotHere, Stored: true}
		hrTitle(&v.PanelChrome)
		a.renderPanel(w, r, http.StatusOK, v.PanelChrome, pages.AdminHRSettingsUnavailable(v))
		return true
	}
	a.renderProblem(w, r, http.StatusServiceUnavailable, problemPanelWriteFailed)
	return true
}

func hrTitle(c *pages.PanelChrome) {
	c.Title = "HR settings"
	c.Kicker = "Head office"
}

// hrSection is the page: ?year= picks the holidays' year (the business's current year without it).
func (a *AdminAuth) hrSection(w http.ResponseWriter, r *http.Request) {
	if a.hrUnavailable(w, r) {
		return
	}
	q := r.URL.Query()
	year, status, problem := 0, http.StatusOK, ""
	if raw := q.Get("year"); raw != "" {
		y, err := leave.ParseHolidayYear(raw)
		if err != nil {
			status, problem = http.StatusBadRequest, hrSentenceYear
		} else {
			year = y
		}
	}
	var done url.Values
	if problem == "" {
		done = q
	}
	a.hrRender(w, r, status, year, done, problem)
}

// hrRender reads the screen for year and draws it with a notice: done is a redirect's query, whose outcome sentence is
// built from the page just read (nil: no outcome), problem a refusal's sentence.
func (a *AdminAuth) hrRender(w http.ResponseWriter, r *http.Request, status, year int, done url.Values, problem string) {
	page, err := a.hr.HRPage(r.Context(), httpx.AdminOf(r).Admin.Actor(), year)
	if errors.Is(err, leave.ErrSettingsHeadOffice) {
		a.renderProblem(w, r, http.StatusForbidden, problemHeadOfficeOnly)
		return
	}
	if err != nil {
		a.log.Error("panel: could not read the HR settings", "err", err)
		a.writeFailed(w, r, err)
		return
	}
	v := hrView(page)
	// M17-38 choice 12: on the parity switch a paid holiday is overtime credit, so the holidays section says what the
	// general settings say. The question is the Work Hours page's own (workHoursOn): no new switch use.
	v.HolidaysFeedFigures = a.workHoursOn(httpx.AdminOf(r).TenantID())
	v.PanelChrome = a.chrome(r, pages.TabHR)
	hrTitle(&v.PanelChrome)
	if done != nil {
		v.Done = hrDoneSentence(done, year, page)
	}
	v.Problem = problem
	a.renderPanel(w, r, status, v.PanelChrome, pages.AdminHRSettings(v))
}

// hrView is the domain's page as the template draws it.
func hrView(p leave.HRPage) pages.HRSettingsView {
	v := pages.HRSettingsView{
		Year: p.Year, YearHref: hrYearHref(p.Year), Stored: p.Stored,
		PendingHref:    hrPendingHref,
		SettingsAction: hrSettingsSaveHref, TypesAction: hrTypesHref, AddAction: hrHolidayAddHref,
		EditAction: hrHolidayEditHref, RemoveAction: hrHolidayRemoveHref, SeedAction: hrHolidaySeedHref,
		Settings: pages.HRSettingsForm{
			Divisor: strconv.Itoa(p.Config.Settings.LeaveDivisor), WeeklyOffCap: strconv.Itoa(p.Config.Settings.WeeklyOffCap),
			AnnualDefault: strconv.Itoa(p.Config.Settings.AnnualDefaultDays), BadgeAmber: strconv.Itoa(p.Config.Settings.BadgeAmberDays),
			HolidayCredit: p.Config.Settings.HolidayCredit,
		},
	}
	if p.Year > leaverules.FirstHolidayYear {
		v.PrevYear, v.PrevHref = strconv.Itoa(p.Year-1), hrYearHref(p.Year-1)
	}
	if p.Year < leaverules.LastHolidayYear {
		v.NextYear, v.NextHref = strconv.Itoa(p.Year+1), hrYearHref(p.Year+1)
	}
	for _, code := range leaverules.Codes() {
		t := p.Config.Types.Config(code)
		row := pages.HRTypeRow{Code: string(code), Label: hrTypeLabel(code), Active: t.Active, RequiresApproval: t.RequiresApproval,
			Limited: leave.Limited(code), Pending: p.Pending[code]}
		if row.Limited {
			row.FullPayDays, row.HalfPayDays = strconv.Itoa(t.FullPayDays), strconv.Itoa(t.HalfPayDays)
		}
		v.Types = append(v.Types, row)
	}
	for _, k := range leave.HolidayKinds() {
		v.Kinds = append(v.Kinds, pages.HROption{Value: string(k), Label: hrKindLabels[k]})
	}
	for _, h := range p.Holidays {
		v.Holidays = append(v.Holidays, pages.HRHolidayRow{ID: h.ID.String(), Date: h.Date.String(), DateLabel: hrDateLabel(h.Date),
			Name: h.Name, Kind: string(h.Kind), Paid: h.Paid})
	}
	return v
}

// hrDateLabel is a holiday's day as the list reads it ("Fri 3 Apr 2026"): a calendar day, no zone involved.
func hrDateLabel(d workweek.Date) string {
	return time.Date(d.Year, d.Month, d.Day, 12, 0, 0, 0, time.UTC).Format("Mon 2 Jan 2006")
}

func hrYearHref(year int) string { return hrSettingsHref + "?year=" + strconv.Itoa(year) }

// hrDoneSentence is the outcome a redirect's words name, or "" (a word outside the closed set draws nothing). The
// redirect carries words, never a pending count: a type's "still wait" count is the page's own read (p.Pending), so a
// crafted link cannot draw a number the business does not have (M17-24 security round).
func hrDoneSentence(q url.Values, year int, p leave.HRPage) string {
	n := hrCount(q.Get("n"))
	switch oneOfWords(q.Get("done"), hrDoneWords...) {
	case "settings":
		return hrSentenceSettingsDone
	case "type":
		code := leaverules.Code(q.Get("type"))
		if !code.Valid() {
			return ""
		}
		s := hrTypeLabel(code) + " saved."
		if q.Get("kept") != "yes" {
			return s
		}
		switch waiting := p.Pending[code]; {
		case waiting == 1:
			s += " 1 request still waits for a decision."
		case waiting > 1:
			s += " " + strconv.Itoa(waiting) + " requests still wait for a decision."
		}
		return s
	case "added":
		return hrSentenceAdded
	case "changed":
		return hrSentenceChanged
	case "removed":
		return hrSentenceRemoved
	case "seeded":
		if year == 0 {
			return ""
		}
		// The seed's count cannot be read back, so it rides the redirect, and the page checks it against what it just
		// read: live is how many of the year's Malta dates are on the live list (a holiday added by hand on another day
		// widens nothing). "All ... already in the list" only when every Malta date is live; "Added k" only when k of
		// them are; any other redirect is none of ours and draws no seed sentence (M17-24 security rounds).
		// The Malta list is counted by DISTINCT dates (M17-38 choice 14): in 2051 and 2056 Good Friday falls on Freedom
		// Day, the seed's ON CONFLICT skips the second entry, and the live list holds one holiday per date.
		malta, err := leaverules.MaltaHolidays(year)
		if err != nil {
			return ""
		}
		listed := make(map[workweek.Date]bool, len(p.Holidays))
		for _, h := range p.Holidays {
			listed[h.Date] = true
		}
		dates := make(map[workweek.Date]bool, len(malta))
		for _, h := range malta {
			dates[h.Date] = true
		}
		live := 0
		for d := range dates {
			if listed[d] {
				live++
			}
		}
		y := strconv.Itoa(year)
		switch {
		case n == 0 && live == len(dates):
			return "All Malta holidays for " + y + " are already in the list."
		case n == 1 && live >= 1:
			return "Added 1 holiday for " + y + "."
		case n > 1 && n <= live:
			return "Added " + strconv.Itoa(n) + " holidays for " + y + "."
		}
		return ""
	case "unchanged":
		return hrSentenceUnchanged
	}
	return ""
}

// hrCount reads the redirect's small count: digits only, at most five; anything else is 0.
func hrCount(s string) int {
	if s == "" || len(s) > 5 {
		return 0
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0
		}
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0
	}
	return n
}

// hrForm reads a press's form. false: the answer is written.
func (a *AdminAuth) hrForm(w http.ResponseWriter, r *http.Request) bool {
	if a.hrUnavailable(w, r) {
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxHRWriteBody)
	if err := r.ParseForm(); err != nil {
		a.log.Warn("panel HR settings write refused: the form could not be read")
		a.hrRender(w, r, http.StatusBadRequest, 0, nil, hrSentenceUnreadable)
		return false
	}
	return true
}

// hrFlag reads a checkbox: "yes" is on, absent is off; any other value, or a repeated one, is not a form of ours.
func hrFlag(r *http.Request, name string) (bool, bool) {
	vals, ok := r.PostForm[name]
	if !ok {
		return false, true
	}
	if len(vals) != 1 || vals[0] != "yes" {
		return false, false
	}
	return true, true
}

// hrFormYear is the page's year a press comes back to: the form's, or the current year's (0) when it carries none or
// a bad one -- the year only places the answer, it is never written.
func hrFormYear(r *http.Request) int {
	y, err := leave.ParseHolidayYear(r.PostForm.Get("year"))
	if err != nil {
		return 0
	}
	return y
}

// hrDone sends the press back to the page with its outcome.
func (a *AdminAuth) hrDone(w http.ResponseWriter, year int, word string, extra url.Values) {
	q := url.Values{}
	for k, v := range extra {
		q[k] = v
	}
	if year != 0 {
		q.Set("year", strconv.Itoa(year))
	}
	q.Set("done", word)
	a.redirect(w, hrSettingsHref+"?"+q.Encode())
}

// hrFailed answers a refused press: the page again with its status and sentence, or the panel's problem page. It logs
// the status and a closed class word only.
func (a *AdminAuth) hrFailed(w http.ResponseWriter, r *http.Request, act string, year int, invalid string, err error) {
	var status int
	var class, sentence string
	switch {
	case errors.Is(err, leave.ErrInvalid):
		status, class, sentence = http.StatusBadRequest, "invalid", invalid
	case errors.Is(err, leave.ErrHolidayTaken):
		status, class, sentence = http.StatusConflict, "holiday_taken", hrSentenceHolidayTaken
	case errors.Is(err, leave.ErrUnknownHoliday):
		status, class, sentence = http.StatusNotFound, "unknown_holiday", hrSentenceNoHoliday
	case errors.Is(err, leave.ErrSettingsHeadOffice):
		a.log.Info("panel HR settings write refused", "act", act, "status", http.StatusForbidden, "class", "head_office")
		a.renderProblem(w, r, http.StatusForbidden, problemHeadOfficeOnly)
		return
	default:
		a.log.Error("panel: could not save the HR settings", "act", act, "err", err)
		a.writeFailed(w, r, err)
		return
	}
	a.log.Info("panel HR settings write refused", "act", act, "status", status, "class", class)
	a.hrRender(w, r, status, year, nil, sentence)
}

// hrSettingsSave is the parameters' press.
func (a *AdminAuth) hrSettingsSave(w http.ResponseWriter, r *http.Request) {
	if !a.hrForm(w, r) {
		return
	}
	year := hrFormYear(r)
	credit, ok := hrFlag(r, "holiday_credit")
	next, err := leave.ParseSettings(r.PostForm.Get("divisor"), r.PostForm.Get("weekly_off_cap"), r.PostForm.Get("annual_default"),
		r.PostForm.Get("badge_amber"), credit)
	if err == nil && !ok {
		err = leave.ErrInvalid
	}
	if err == nil {
		_, err = a.hr.SaveSettings(r.Context(), httpx.AdminOf(r).Admin.Actor(), next)
	}
	switch {
	case err == nil:
		a.hrDone(w, year, "settings", nil)
	case errors.Is(err, leave.ErrUnchanged):
		a.hrDone(w, year, "unchanged", nil)
	default:
		a.hrFailed(w, r, "settings", year, hrSentenceSettings, err)
	}
}

// hrTypeSave is one leave type's press.
func (a *AdminAuth) hrTypeSave(w http.ResponseWriter, r *http.Request) {
	if !a.hrForm(w, r) {
		return
	}
	year := hrFormYear(r)
	active, okA := hrFlag(r, "active")
	approval, okB := hrFlag(r, "approval")
	next, err := leave.ParseTypeChange(r.PostForm.Get("code"), active, approval, r.PostForm.Get("full"), r.PostForm.Get("half"))
	if err == nil && (!okA || !okB) {
		err = leave.ErrInvalid
	}
	var saved leave.TypeSaved
	if err == nil {
		saved, err = a.hr.SaveLeaveType(r.Context(), httpx.AdminOf(r).Admin.Actor(), next)
	}
	switch {
	case err == nil:
		extra := url.Values{"type": {string(next.Code)}}
		if saved.PendingKept > 0 {
			// A word, not the count: the page counts its own pending records (hrDoneSentence).
			extra.Set("kept", "yes")
		}
		a.hrDone(w, year, "type", extra)
	case errors.Is(err, leave.ErrUnchanged):
		a.hrDone(w, year, "unchanged", nil)
	default:
		a.hrFailed(w, r, "type", year, hrSentenceTypes, err)
	}
}

// hrHolidayAdd is the add press. The page comes back to the new holiday's year.
func (a *AdminAuth) hrHolidayAdd(w http.ResponseWriter, r *http.Request) {
	if !a.hrForm(w, r) {
		return
	}
	year := hrFormYear(r)
	paid, ok := hrFlag(r, "paid")
	cmd, err := leave.ParseHoliday(r.PostForm.Get("date"), r.PostForm.Get("name"), r.PostForm.Get("kind"), paid)
	if err == nil && !ok {
		err = leave.ErrInvalid
	}
	if err == nil {
		_, err = a.hr.AddHoliday(r.Context(), httpx.AdminOf(r).Admin.Actor(), cmd)
	}
	if err != nil {
		a.hrFailed(w, r, "holiday_add", year, hrSentenceHoliday, err)
		return
	}
	a.hrDone(w, cmd.Date.Year, "added", nil)
}

// hrHolidayEdit is a holiday's edit press: name, kind and paid. A press that carries a date is refused -- the date
// never moves (M17-20 choice 10).
func (a *AdminAuth) hrHolidayEdit(w http.ResponseWriter, r *http.Request) {
	if !a.hrForm(w, r) {
		return
	}
	year := hrFormYear(r)
	if _, moving := r.PostForm["date"]; moving {
		a.log.Info("panel HR settings write refused", "act", "holiday_edit", "status", http.StatusBadRequest, "class", "date")
		a.hrRender(w, r, http.StatusBadRequest, year, nil, hrSentenceHolidayDate)
		return
	}
	paid, ok := hrFlag(r, "paid")
	cmd, err := leave.ParseHolidayEdit(r.PostForm.Get("holiday"), r.PostForm.Get("name"), r.PostForm.Get("kind"), paid)
	if err == nil && !ok {
		err = leave.ErrInvalid
	}
	if err == nil {
		_, err = a.hr.ChangeHoliday(r.Context(), httpx.AdminOf(r).Admin.Actor(), cmd)
	}
	switch {
	case err == nil:
		a.hrDone(w, year, "changed", nil)
	case errors.Is(err, leave.ErrUnchanged):
		a.hrDone(w, year, "unchanged", nil)
	default:
		a.hrFailed(w, r, "holiday_edit", year, hrSentenceHoliday, err)
	}
}

// hrHolidayRemove is a holiday's remove press.
func (a *AdminAuth) hrHolidayRemove(w http.ResponseWriter, r *http.Request) {
	if !a.hrForm(w, r) {
		return
	}
	year := hrFormYear(r)
	id, err := leave.ParseID(r.PostForm.Get("holiday"))
	if err == nil {
		err = a.hr.RemoveHoliday(r.Context(), httpx.AdminOf(r).Admin.Actor(), id)
	}
	if err != nil {
		a.hrFailed(w, r, "holiday_remove", year, hrSentenceHolidayUnread, err)
		return
	}
	a.hrDone(w, year, "removed", nil)
}

// hrHolidaySeed is "Seed Malta holidays for YYYY": the year is the form's, 2000-2100 (outside it, 400).
func (a *AdminAuth) hrHolidaySeed(w http.ResponseWriter, r *http.Request) {
	if !a.hrForm(w, r) {
		return
	}
	year, err := leave.ParseHolidayYear(strings.TrimSpace(r.PostForm.Get("year")))
	var added int
	if err == nil {
		added, err = a.hr.SeedHolidays(r.Context(), httpx.AdminOf(r).Admin.Actor(), year)
	}
	if err != nil {
		a.hrFailed(w, r, "holiday_seed", 0, hrSentenceYear, err)
		return
	}
	a.hrDone(w, year, "seeded", url.Values{"n": {strconv.Itoa(added)}})
}
