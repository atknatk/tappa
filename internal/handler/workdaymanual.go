package handler

// workdaymanual.go -- THE DAY MODAL'S WRITES OF RECORDS AND DECISIONS (M17-30; docs/plan/m17-ik.md M17-30, PAGES §B.8.7,
// §B.8.8, §B.9, §B.14/5, §B.14/6): the manual dialog, the suggested check-in's Accept and a pending record's Approve and
// Reject. The rules are not here: the verdict is internal/domain/manual's (M17-50), the week lock the domains' (M17-31),
// the decision's gate internal/domain/review's. This file asks them and draws their answers.
//
// THE DISCLOSURE ORDER is the modal's (workhoursday.go): the route's class (scope.go), the unit, the person in the unit's
// week row set -- the same 404 for out of scope, in no row and not there -- and only then the write's own questions. A
// posted venue outside the scope's venues is that same 404, before the domain is asked; a venue the domain refuses
// (another business's, an archived one: manual.ErrVenue) answers the same bytes.
//
// THE BUTTONS ARE THE WRITES' OWN ANSWERS (choices 4 and 7). The dialog's button words come from manual.Recorder.Preview,
// the function Record writes the verdict with; Approve and Reject are drawn where review.Reviewer.Decidable -- Record's
// own path stopped before the INSERT -- passes, ONE call per modal. In a locked week (the person's home unit's lock on
// that Monday, Day.Locked, in elsewhere mode too) none of them is drawn and a press is refused before the domain.
//
// AFTER A WRITE the modal is drawn again from a fresh read, the person's grid row out of band, and the response carries
// HX-Trigger: workhours:changed (choice 10). A refusal carries no trigger and one red line from a closed sentence set:
// an internal error is never echoed.
//
// 🔴 LOGS (CLAUDE.md §7): never the reject note (transaction_reviews.note; the domain keeps it out of audit_log's detail
// too), never a posted time or venue beyond ids the server resolved. A refusal is logged by its status and class word.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/manual"
	"github.com/atknatk/tappa/internal/domain/review"
	"github.com/atknatk/tappa/internal/domain/shifts"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/httpx"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/web/templates/components"
	"github.com/atknatk/tappa/web/templates/pages"
)

// The two new writes and the dialog's read.
var (
	// workDayManualHref is the dialog (GET) and its write (POST) -- the suggestion's Accept posts here too.
	workDayManualHref = workDayHref + "/manual"
	// workDayDecideHref is a pending record's Approve and Reject.
	workDayDecideHref = workDayHref + "/decide"
)

// workDayChanged is the HTMX event the manual dialog's and the decision's successful writes answer with (choice 10);
// the void and the business-day start writes redraw the row and footer without it.
const workDayChanged = "workhours:changed"

// panelWorkDayManual is the slice of internal/domain/manual the dialog needs.
type panelWorkDayManual interface {
	ActiveVenues(ctx context.Context, tenantID uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]bool, error)
	Bounds(at time.Time) error
	Preview(ctx context.Context, e manual.Entry) (manual.Verdict, error)
	Record(ctx context.Context, e manual.Entry) (manual.Recorded, error)
	WorkDayInstant(ctx context.Context, tenantID, employeeID uuid.UUID, day workweek.Date, clock string) (time.Time, error)
}

// panelWorkDayReviews is the slice of internal/domain/review the modal's Approve and Reject need.
type panelWorkDayReviews interface {
	Decidable(ctx context.Context, tenantID, reviewerID uuid.UUID, mayDecideManual bool, ids []uuid.UUID) (map[uuid.UUID]error, error)
	Record(ctx context.Context, d review.Decision) error
}

// The dialog's closed sentences (choice 10: ours, never a server message).
const (
	workDayManualInfo       = "A manual entry counts once someone with approval rights approves it."
	workDayManualUnreadable = "The record could not be read. Choose the type, the time and the venue again."
	workDayManualNotInDay   = "That time doesn't fall in this work day."
	workDayManualNoClock    = "That time doesn't exist on this day: the clocks changed. Choose another time."
	workDayManualUnresolved = "This work day's start could not be read, so nothing was saved."
	workDayManualTooOld     = "That's more than 90 days ago."
	workDayManualFuture     = "That time hasn't happened yet."
	workDayManualSame       = "This record is already saved."
	workDayManualTaken      = "You already entered another record at this minute. Nothing was saved."
	workDayManualWriter     = "Your login can't enter records for this business any more. Nothing was saved."
	workDayManualChanged    = "Who may approve this record changed while saving. Nothing was saved; try again."
	workDayManualFailed     = "The record could not be saved. Nothing was written; try again."
	workDayManualNoVenues   = "The venues could not be read, so no record can be entered now. Try again."
	workDayManualStale      = "That suggestion is no longer the day's. Nothing was saved."
	workDayManualCannot     = "A manual record can't be entered here: your login is not one of this business's."
	workDayManualSaved      = "Saved."
	workDayManualSavedHeld  = "Saved for review."
)

// workDayNoteClipped is the review page's own cut sentence (pages/review.templ, pages/claimqueue.templ), with the
// limit maxReviewNote's -- never a second hand-written number (N5). TestWorkDayManual_TheCutIsTheReviewPagesSentence
// holds the pages to it.
var workDayNoteClipped = fmt.Sprintf("Your note was longer than %d characters, so only the first %d were saved.", maxReviewNote, maxReviewNote)

// The decision's closed sentences.
const (
	workDayDecideUnreadable = "The decision could not be read. Nothing was changed."
	workDayDecideYours      = "You already decided this record."
	workDayDecideTaken      = "Someone else decided this record first."
	workDayDecideOwn        = "This is your own record: someone else decides it."
	workDayDecideFourEyes   = "You entered this record: someone else decides it."
	workDayDecideHeadOffice = "A manual record is decided by head office."
	workDayDecideVoided     = "This record was voided."
	workDayDecideGone       = "This record is not waiting for a decision any more."
	workDayDecideFailed     = "The decision could not be saved. Nothing was changed; try again."
	workDayApproved         = "Approved."
	workDayRejected         = "Rejected."
)

// workDayManualOn reports whether the dialog exists: the modal does and the manual record is wired.
func (a *AdminAuth) workDayManualOn(tenantID uuid.UUID) bool {
	return a.workDayOn(tenantID) && a.workHours.manual != nil
}

// workDayDecideOn reports whether Approve and Reject exist: the modal does and the decision is wired.
func (a *AdminAuth) workDayDecideOn(tenantID uuid.UUID) bool {
	return a.workDayOn(tenantID) && a.workHours.reviews != nil
}

// workDayTooOld reports whether the whole work day is older than the manual record's bound (manual.MaxBackdate,
// the Recorder's own clock): its last minute is refused as too old, so no Add is drawn (the card's trap).
func (a *AdminAuth) workDayTooOld(d workhours.Day) bool {
	if a.workHours.manual == nil || !d.Window {
		return false
	}
	return errors.Is(a.workHours.manual.Bounds(d.End.Add(-time.Minute)), manual.ErrTooOld)
}

// workDayVenues are the venues the dialog offers: the scope's units' venues (the gate's read, ListShiftUnitsInView's
// order), each once, where the matrix lets the writer add a manual record AND the venue is active -- the list rightly
// carries an inactive venue for Shifts' history, but the manual record files at an active venue only, so an inactive
// one would be an option that always refuses (choice 3). A unit list is the view's, so a branch manager is offered
// their own venues only. A failed read of the active venues is logged and answered by the caller with its closed
// sentence (no Add drawn); the error is never echoed.
func (a *AdminAuth) workDayVenues(ctx context.Context, ask workDayAsk) ([]shifts.GridUnit, error) {
	var candidates []shifts.GridUnit
	var ids []uuid.UUID
	seen := map[uuid.UUID]bool{}
	for _, u := range ask.units {
		if seen[u.LocationID] {
			continue
		}
		seen[u.LocationID] = true
		if permission.Decide(ask.actor, permission.ActManualPunchAdd, permission.Target{Locations: []uuid.UUID{u.LocationID}}).Allow {
			candidates = append(candidates, u)
			ids = append(ids, u.LocationID)
		}
	}
	if len(candidates) == 0 || a.workHours.manual == nil {
		return nil, nil
	}
	active, err := a.workHours.manual.ActiveVenues(ctx, ask.q.TenantID, ids)
	if err != nil {
		a.log.Error("panel: could not read the manual dialog's active venues", "err", err)
		return nil, err
	}
	var out []shifts.GridUnit
	for _, u := range candidates {
		if active[u.LocationID] {
			out = append(out, u)
		}
	}
	return out, nil
}

// workDayAddHref is the modal's "+ Add manual": M17-30's dialog where it can be written and a venue is offered, in
// the unit and elsewhere modes; none in the person mode -- the card has no Add transaction (M17-36 choice 12). The
// card's gate reads no unit list, so the person mode offers no venue either; the mode is said here as well, so the
// rule does not rest on that read alone.
func workDayAddHref(ask workDayAsk, writable bool, venues []shifts.GridUnit) string {
	if !writable || len(venues) == 0 || ask.q.Mode == workhours.DayPerson {
		return ""
	}
	return workDayManualURL(ask)
}

// workDayManualURL is the dialog's address for the modal's query.
func workDayManualURL(ask workDayAsk) string {
	return strings.Replace(workDayURL(ask.unit.ID(), ask.q.EmployeeID, ask.q.Day, workDayModeWord(ask.q.Mode), ask.zebra, ask.shape),
		workDayHref+"?", workDayManualHref+"?", 1)
}

// workDayDefaultVenue is the dialog's preselected venue (choice 3): the grid's unit's venue in unit mode; in elsewhere
// mode the one other venue the day's own punches are at, else none (the writer chooses).
func workDayDefaultVenue(ask workDayAsk, d workhours.Day) uuid.UUID {
	if ask.q.Mode == workhours.DayUnit {
		return ask.unit.LocationID
	}
	var only uuid.UUID
	for _, r := range d.Rows {
		for _, p := range []*workhours.DayPunch{r.In, r.Out, r.Undirected} {
			if p == nil || p.Partner || p.VenueID == uuid.Nil {
				continue
			}
			if only != uuid.Nil && only != p.VenueID {
				return uuid.Nil
			}
			only = p.VenueID
		}
	}
	return only
}

// workDayManualForm is the dialog's posted fields after the boundary.
type workDayManualForm struct {
	dir     manual.Direction
	clock   string
	venue   uuid.UUID
	hold    bool
	accept  bool
	rawDir  string
	rawTime string
}

// readWorkDayManual reads the dialog's fields; ok is false when one cannot be read (the venue is checked by the caller).
func readWorkDayManual(r *http.Request) (workDayManualForm, bool) {
	f := workDayManualForm{rawDir: r.PostForm.Get("type"), rawTime: strings.TrimSpace(r.PostForm.Get("time")),
		hold: r.PostForm.Get("hold") == "1", accept: r.PostForm.Get("from") == "suggestion"}
	for _, k := range []string{"type", "time", "location", "hold", "from"} {
		if len(r.PostForm[k]) > 1 {
			return f, false
		}
	}
	dir, ok := manual.ParseDirection(f.rawDir)
	if !ok {
		return f, false
	}
	f.dir = dir
	if _, err := time.Parse("15:04", f.rawTime); err != nil || len(f.rawTime) != len("15:04") {
		return f, false
	}
	f.clock = f.rawTime
	venue, err := uuid.Parse(strings.TrimSpace(r.PostForm.Get("location")))
	if err != nil || venue == uuid.Nil {
		return f, false
	}
	f.venue = venue
	return f, true
}

// workDayManualView draws the dialog for the modal's ask and read, the offered venues (workDayVenues) and the form's
// values (nil: the defaults).
func (a *AdminAuth) workDayManualView(ctx context.Context, id httpx.AdminIdentity, ask workDayAsk, d workhours.Day, venues []shifts.GridUnit, f *workDayManualForm) components.WorkDayManualView {
	q := ask.q
	v := components.WorkDayManualView{
		Back:   workDayURL(ask.unit.ID(), q.EmployeeID, q.Day, workDayModeWord(q.Mode), ask.zebra, ask.shape),
		Action: workDayManualHref,
		Fields: components.WorkDayFields{Employee: q.EmployeeID.String(), Day: q.Day.String(), Unit: ask.unit.ID().String(),
			Mode: workDayModeWord(q.Mode), Zebra: flagValue(ask.zebra), Columns: ask.shape.columnsValue(),
			Planned: ask.shape.plannedValue()},
		Name: d.Row.Name, Sub: dayHead(q.Day) + " · work day",
		Dir: string(manual.In), Time: "09:00",
	}
	if ask.zebra {
		v.Fields.Zebra = "1"
	}
	chosen := workDayDefaultVenue(ask, d)
	if f != nil {
		if f.rawDir == string(manual.Out) {
			v.Dir = string(manual.Out)
		}
		if f.rawTime != "" {
			v.Time = f.rawTime
		}
		if f.venue != uuid.Nil {
			chosen = f.venue
		}
		v.Hold = f.hold
	}
	for _, u := range venues {
		v.Venues = append(v.Venues, components.WorkDayVenue{Value: u.LocationID.String(), Label: u.Venue, Selected: u.LocationID == chosen})
	}
	if len(venues) == 1 {
		v.Fixed = venues[0].Venue
	}
	if d.Window {
		v.Start = clockOf(d.Cutoff)
		next := q.Day.AddDays(1)
		t := time.Date(next.Year, next.Month, next.Day, 0, 0, 0, 0, time.UTC)
		v.NextDay = "→ " + dayMonth(next)
		v.NextDayFull = "Saved on " + t.Format("Monday, 2 Jan 2006") + ", the next calendar day"
		// Two "HH:MM" wall clocks compare as text in the order they compare as times.
		v.NextShown = v.Time < v.Start
	}
	if !d.Window {
		v.Problem, v.Closed = workDayManualUnresolved, true
		return v
	}
	if a.workDayTooOld(d) {
		v.Problem, v.Closed = workDayManualTooOld, true
		return v
	}
	if d.Locked {
		v.Problem, v.Closed = a.workDayLockedSentence(ask), true
		return v
	}
	asked := manual.Entry{TenantID: q.TenantID, EmployeeID: q.EmployeeID,
		EnteredBy: id.Admin.AdminUserID, Direction: manual.In, At: d.Start, LocationID: chosen, AtVenue: true, WorkDay: q.Day}
	verdict, err := a.workHours.manual.Preview(ctx, asked)
	switch {
	case err == nil && verdict.Approved():
		v.Approver, v.SaveNow = true, workDaySaveWords(verdict)
		// The box's words are Preview's too (N7): the same record held for review.
		asked.HoldForReview = true
		if held, herr := a.workHours.manual.Preview(ctx, asked); herr == nil {
			v.SaveHeld = workDaySaveWords(held)
		} else {
			// No box then: the approver's Save still says the verdict it writes.
			status, class, _ := manualDialogRefusal(herr, "")
			a.workDayLogRefusal("panel manual dialog: the held preview failed", status, class, herr)
		}
	case err == nil:
		v.SaveNow, v.Info = workDaySaveWords(verdict), workDayManualInfo
	default:
		status, class, sentence := manualDialogRefusal(err, "")
		a.workDayLogRefusal("panel manual dialog refused", status, class, err)
		v.Problem, v.Closed = sentence, true
		if errors.Is(err, manual.ErrWriterUnresolved) {
			v.Problem = workDayManualCannot
		}
	}
	return v
}

// workDayLockedSentence is choice 6's refusal of a press in a locked week, by who can unlock it.
func (a *AdminAuth) workDayLockedSentence(ask workDayAsk) string {
	if permission.HeadOffice(ask.actor) {
		return "This week is locked. " + weekHintHeadOffice
	}
	return "This week is locked. " + weekHintBranch
}

// workDayLogRefusal logs a refusal by its status and class word; a server error carries its error (the domain's,
// which never holds a note or a posted value).
func (a *AdminAuth) workDayLogRefusal(msg string, status int, class string, err error) {
	if status >= http.StatusInternalServerError {
		a.log.Error(msg, "class", class, "status", status, "err", err)
		return
	}
	a.log.Info(msg, "class", class, "status", status)
}

// manualDialogRefusal maps a manual write's refusal to its (status, class, sentence). The venue's and the person's
// refusals are not here: they are the modal's 404 (the caller's).
func manualDialogRefusal(err error, unit string) (int, string, string) {
	switch {
	case errors.Is(err, manual.ErrNotInWorkDay):
		return http.StatusUnprocessableEntity, "not_in_work_day", workDayManualNotInDay
	case errors.Is(err, manual.ErrNoSuchWallClock):
		return http.StatusBadRequest, "no_such_wall_clock", workDayManualNoClock
	case errors.Is(err, manual.ErrWorkDayUnresolved):
		return http.StatusConflict, "work_day_unresolved", workDayManualUnresolved
	case errors.Is(err, manual.ErrTooOld):
		return http.StatusUnprocessableEntity, "too_old", workDayManualTooOld
	case errors.Is(err, manual.ErrFuture):
		return http.StatusUnprocessableEntity, "future", workDayManualFuture
	case errors.Is(err, manual.ErrDirection):
		return http.StatusBadRequest, "direction", workDayManualUnreadable
	case errors.Is(err, manual.ErrAlreadyRecorded):
		var dup *manual.AlreadyRecordedError
		if errors.As(err, &dup) && dup.Existing.Same() {
			return http.StatusOK, "already_saved", workDayManualSame
		}
		return http.StatusConflict, "minute_taken", workDayManualTaken
	case errors.Is(err, manual.ErrWriterUnresolved):
		return http.StatusForbidden, "writer", workDayManualWriter
	case errors.Is(err, manual.ErrNotApprover), errors.Is(err, manual.ErrOwnRecord),
		errors.Is(err, manual.ErrOwnRecordAtPartnerVenue), errors.Is(err, manual.ErrBranchAtPartnerVenue),
		errors.Is(err, manual.ErrNoHoldAtPartnerVenue):
		return http.StatusConflict, "changed", workDayManualChanged
	}
	if status, class, sentence, ok := weekLockAnswer(err, unit); ok {
		return status, class, sentence
	}
	return http.StatusInternalServerError, "failed", workDayManualFailed
}

// workDayManualDialog is the dialog's read (GET): the modal's gate and read, then the dialog in the modal's place.
func (a *AdminAuth) workDayManualDialog(w http.ResponseWriter, r *http.Request) {
	id := httpx.AdminOf(r)
	if !a.workDayManualOn(id.TenantID()) {
		http.NotFound(w, r)
		return
	}
	ask, ok := a.workDayGate(w, r, r.URL.Query())
	if !ok {
		return
	}
	if ask.q.Mode == workhours.DayPerson {
		// The card's day adds nothing (M17-36 choice 12): the mode refuses before any read, so the answer does not
		// depend on what the person's unit list holds, and every person-mode dialog read is the card's one 404.
		a.log.Info("panel manual dialog refused", "class", "person", "status", http.StatusNotFound)
		a.renderProblem(w, r, http.StatusNotFound, workDayUnknown(ask))
		return
	}
	d, ok := a.workDayRead(w, r, ask.bare())
	if !ok {
		return
	}
	ask.settle(d)
	venues, err := a.workDayVenues(r.Context(), ask)
	if err != nil {
		v := a.workDayManualView(r.Context(), id, ask, d, nil, nil)
		v.Problem, v.Closed = workDayManualNoVenues, true
		a.workDayManualAnswer(w, r, http.StatusServiceUnavailable, v)
		return
	}
	if len(venues) == 0 {
		// No active venue of the scope takes this writer's manual record: the dialog does not exist for them.
		a.renderProblem(w, r, http.StatusNotFound, workDayUnknown(ask))
		return
	}
	a.workDayManualAnswer(w, r, http.StatusOK, a.workDayManualView(r.Context(), id, ask, d, venues, nil))
}

// workDayManualAnswer draws the dialog: the script's request gets the body, a request without it the page.
func (a *AdminAuth) workDayManualAnswer(w http.ResponseWriter, r *http.Request, status int, v components.WorkDayManualView) {
	if r.Header.Get("HX-Request") != "true" {
		page := pages.WorkDayManualPageView{PanelChrome: a.chrome(r, pages.TabWorkHours), Dialog: v}
		workHoursTitle(&page.PanelChrome)
		a.renderPanel(w, r, status, page.PanelChrome, pages.AdminWorkDayManual(page))
		return
	}
	a.render(w, r, status, components.WorkDayManual(v))
}

// workDayManualWrite is the dialog's Save and the suggestion's Accept: the modal's gate and read, the form, the venue in
// the scope (else the modal's 404), the lock, the instant built and read back into the work day, then the manual
// record's one write at the chosen venue.
func (a *AdminAuth) workDayManualWrite(w http.ResponseWriter, r *http.Request) {
	id := httpx.AdminOf(r)
	if !a.workDayManualOn(id.TenantID()) {
		http.NotFound(w, r)
		return
	}
	if !a.workDayForm(w, r) {
		return
	}
	ask, ok := a.workDayGate(w, r, r.PostForm)
	if !ok {
		return
	}
	if ask.q.Mode == workhours.DayPerson {
		// The card's day adds nothing (M17-36 choice 12): the mode refuses before any read, so the answer does not
		// depend on what the person's unit list holds, and every person-mode post -- readable or not, Save or Accept -- is the card's one 404.
		a.log.Info("panel manual dialog refused", "class", "person", "status", http.StatusNotFound)
		a.renderProblem(w, r, http.StatusNotFound, workDayUnknown(ask))
		return
	}
	d, ok := a.workDayRead(w, r, ask.bare())
	if !ok {
		return
	}
	ask.settle(d)
	f, readable := readWorkDayManual(r)
	venues, verr := a.workDayVenues(r.Context(), ask)
	// A refusal is the dialog again with its line -- or, for the suggestion's Accept, the modal with it.
	refuse := func(status int, sentence string) {
		if f.accept {
			a.workDayAnswer(w, r, status, ask, d, nil, sentence, false)
			return
		}
		v := a.workDayManualView(r.Context(), id, ask, d, venues, &f)
		v.Problem = sentence
		a.workDayManualAnswer(w, r, status, v)
	}
	if verr != nil {
		refuse(http.StatusServiceUnavailable, workDayManualNoVenues)
		return
	}
	if readable && !workDayOffers(venues, f.venue) {
		// A venue outside the scope's venues is a venue this door does not know: the modal's one 404, the same bytes as
		// a venue the domain refuses below.
		a.log.Info("panel manual dialog refused", "class", "venue", "status", http.StatusNotFound)
		a.renderProblem(w, r, http.StatusNotFound, workDayUnknown(ask))
		return
	}
	if !readable {
		a.log.Info("panel manual dialog refused", "class", "invalid", "status", http.StatusBadRequest)
		refuse(http.StatusBadRequest, workDayManualUnreadable)
		return
	}
	if d.Locked {
		// The home unit's week is locked (choice 6): the controls were not drawn and the press is refused here.
		a.log.Info("panel manual dialog refused", "class", "week_locked", "status", http.StatusConflict)
		refuse(http.StatusConflict, a.workDayLockedSentence(ask))
		return
	}
	at, err := a.workHours.manual.WorkDayInstant(r.Context(), id.TenantID(), ask.q.EmployeeID, ask.q.Day, f.clock)
	if err == nil && f.accept && !workDaySuggested(d, f, at) {
		// THE ACCEPT IS THE SERVER'S SUGGESTION, NOT THE FORM'S (B1): the re-read day must hold a suggestion at this
		// venue whose own instant is the rebuilt one. A forged clock, a suggestion gone or one whose clock the rebuild
		// moves to another calendar day writes nothing and trails nothing.
		a.log.Info("panel manual dialog refused", "class", "suggestion_gone", "status", http.StatusConflict)
		refuse(http.StatusConflict, workDayManualStale)
		return
	}
	var rec manual.Recorded
	if err == nil {
		rec, err = a.workHours.manual.Record(r.Context(), manual.Entry{
			TenantID: id.TenantID(), EmployeeID: ask.q.EmployeeID,
			// The author is the session's (§4.5): there is no field for it.
			EnteredBy: id.Admin.AdminUserID, Direction: f.dir, At: at,
			LocationID: f.venue, AtVenue: true, WorkDay: ask.q.Day,
			HoldForReview: f.hold && !f.accept,
		})
	}
	switch {
	case err == nil:
	case errors.Is(err, manual.ErrVenue), errors.Is(err, manual.ErrUnknownEmployee):
		a.log.Info("panel manual dialog refused", "class", "venue", "status", http.StatusNotFound)
		a.renderProblem(w, r, http.StatusNotFound, workDayUnknown(ask))
		return
	default:
		status, class, sentence := manualDialogRefusal(err, "")
		if class == "week_locked" {
			sentence = a.workDayLockedSentence(ask)
		}
		a.workDayLogRefusal("panel manual dialog refused", status, class, err)
		if status == http.StatusOK {
			// The same record is already there: nothing changed, so no event.
			a.workDayAnswer(w, r, http.StatusOK, ask, d, &components.DayCutoffOutcome{Tone: components.ToneOK, Heading: "Done", Text: sentence}, "", false)
			return
		}
		refuse(status, sentence)
		return
	}
	a.log.Info("panel: entered a manual record", "record_id", rec.ID, "verdict", rec.Verdict)
	if after, ok := a.workDayReread(r, ask); ok {
		d = after
	}
	text := workDayManualSaved
	if rec.Verdict != "ok" {
		text = workDayManualSavedHeld
	}
	w.Header().Set("HX-Trigger", workDayChanged)
	a.workDayAnswer(w, r, http.StatusOK, ask, d, &components.DayCutoffOutcome{Tone: components.ToneOK, Heading: "Done", Text: text}, "", true)
}

// workDaySaveWords is the Save button's words for a verdict Preview answered: "Save" for a record born ok, "Save for
// review" for one that waits.
func workDaySaveWords(v manual.Verdict) string {
	if v.Approved() {
		return "Save"
	}
	return "Save for review"
}

// workDayAcceptable reports whether the suggestion's shown clock, rebuilt as the dialog's write rebuilds it
// (WorkDayInstant), is the suggestion's own instant. A failed rebuild draws no Accept.
//
// COST (N8): one WorkDayInstant transaction (the zone and the person's dated day starts) per suggestion drawn, on every
// modal GET. Accepted: a day has a suggestion only for a check-out with no check-in -- rarely more than one -- and the
// question must be asked of the write's own path, not of the reader's window, for the guard to mean anything.
func (a *AdminAuth) workDayAcceptable(ctx context.Context, ask workDayAsk, s workhours.DaySuggestion, clock string) bool {
	at, err := a.workHours.manual.WorkDayInstant(ctx, ask.q.TenantID, ask.q.EmployeeID, ask.q.Day, clock)
	return err == nil && at.Equal(s.At)
}

// workDaySuggested reports whether the posted Accept is one of the re-read day's suggestions: a check-in at its venue
// whose instant is the rebuilt one (at).
func workDaySuggested(d workhours.Day, f workDayManualForm, at time.Time) bool {
	if f.dir != manual.In {
		return false
	}
	for _, s := range d.Suggestions {
		if s.VenueID == f.venue && s.At.Equal(at) {
			return true
		}
	}
	return false
}

// workDayOffers reports whether venue is one of the dialog's venues.
func workDayOffers(venues []shifts.GridUnit, venue uuid.UUID) bool {
	for _, u := range venues {
		if u.LocationID == venue {
			return true
		}
	}
	return false
}

// workDayPending is the day's pending records the modal may decide, own venue's and a partner venue's alike: the
// decision's gate answers for each (a partner record's decision is the employer's).
func workDayPending(d workhours.Day) []uuid.UUID {
	var out []uuid.UUID
	for _, r := range d.Rows {
		for _, p := range []*workhours.DayPunch{r.In, r.Out, r.Undirected} {
			if p != nil && p.Approval == workhours.Pending {
				out = append(out, p.ID)
			}
		}
	}
	return out
}

// workDayDecidable asks the decision's gate ONCE for the day's pending records (choice 7); a failure is logged and
// draws no button. A locked week asks nothing: no decision is drawn (choice 6).
func (a *AdminAuth) workDayDecidable(ctx context.Context, id httpx.AdminIdentity, d workhours.Day) map[string]bool {
	out := map[string]bool{}
	ids := workDayPending(d)
	if !a.workDayDecideOn(id.TenantID()) || d.Locked || len(ids) == 0 {
		return out
	}
	answers, err := a.workHours.reviews.Decidable(ctx, id.TenantID(), id.Admin.AdminUserID, mayDecideManual(id.Admin), ids)
	if err != nil {
		a.log.Warn("panel: could not ask which records may be decided", "err", err)
		return out
	}
	for rid, refusal := range answers {
		if refusal == nil {
			out[rid.String()] = true
		}
	}
	return out
}

// workDayDecideAnswer maps a decision's refusal to its (status, class, sentence).
func workDayDecideAnswer(err error, unit string) (int, string, string) {
	var decided *review.DecidedError
	switch {
	case errors.As(err, &decided) && decided.ByYou:
		return http.StatusConflict, "yours", workDayDecideYours
	case errors.Is(err, review.ErrAlreadyDecided):
		return http.StatusConflict, "taken", workDayDecideTaken
	case errors.Is(err, review.ErrSelfReview):
		return http.StatusForbidden, "own", workDayDecideOwn
	case errors.Is(err, review.ErrFourEyes):
		return http.StatusForbidden, "own_entry", workDayDecideFourEyes
	case errors.Is(err, review.ErrManualNeedsHeadOffice):
		return http.StatusForbidden, "head_office", workDayDecideHeadOffice
	case errors.Is(err, review.ErrVoided):
		return http.StatusConflict, "voided", workDayDecideVoided
	case errors.Is(err, review.ErrNotReviewable), errors.Is(err, review.ErrNotAReviewer):
		return http.StatusConflict, "gone", workDayDecideGone
	}
	if status, class, sentence, ok := weekLockAnswer(err, unit); ok {
		return status, class, sentence
	}
	return http.StatusInternalServerError, "failed", workDayDecideFailed
}

// workDayDecide is Approve and Reject: the modal's gate and read, the record among the day's pending records (else the
// modal's 404, before the outcome or the note is read), the lock, then the decision's one write. The note is bounded
// with the review queue's own limit and its truncation is said (reviewNote); it is never logged.
func (a *AdminAuth) workDayDecide(w http.ResponseWriter, r *http.Request) {
	id := httpx.AdminOf(r)
	if !a.workDayDecideOn(id.TenantID()) {
		http.NotFound(w, r)
		return
	}
	if !a.workDayForm(w, r) {
		return
	}
	ask, ok := a.workDayGate(w, r, r.PostForm)
	if !ok {
		return
	}
	d, ok := a.workDayRead(w, r, ask.bare())
	if !ok {
		return
	}
	ask.settle(d)
	if len(r.PostForm["id"]) != 1 || len(r.PostForm["outcome"]) != 1 || len(r.PostForm["note"]) > 1 {
		a.workDayAnswer(w, r, http.StatusBadRequest, ask, d, nil, workDayDecideUnreadable, false)
		return
	}
	txn, err := uuid.Parse(strings.TrimSpace(r.PostForm.Get("id")))
	if err != nil {
		a.workDayAnswer(w, r, http.StatusBadRequest, ask, d, nil, workDayDecideUnreadable, false)
		return
	}
	if !slices.Contains(workDayPending(d), txn) {
		// A record the modal does not list as pending is a record this door does not know: the modal's 404.
		a.renderProblem(w, r, http.StatusNotFound, workDayUnknown(ask))
		return
	}
	outcome, ok := review.Parse(r.PostForm.Get("outcome"))
	if !ok {
		// Never defaulted: a mistyped outcome must not become an approval.
		a.log.Info("panel day decision refused", "class", "invalid", "status", http.StatusBadRequest)
		a.workDayAnswer(w, r, http.StatusBadRequest, ask, d, nil, workDayDecideUnreadable, false)
		return
	}
	if d.Locked {
		a.log.Info("panel day decision refused", "class", "week_locked", "status", http.StatusConflict)
		a.workDayAnswer(w, r, http.StatusConflict, ask, d, nil, a.workDayLockedSentence(ask), false)
		return
	}
	// 🔴 THE NOTE IS NEVER LOGGED, here or below: only whether it was cut.
	note, clipped := reviewNote(r.PostForm.Get("note"))
	err = a.workHours.reviews.Record(r.Context(), review.Decision{
		TenantID: id.TenantID(), TransactionID: txn, ReviewerID: id.Admin.AdminUserID,
		Outcome: outcome, Note: note, MayDecideManual: mayDecideManual(id.Admin),
	})
	if err != nil {
		status, class, sentence := workDayDecideAnswer(err, "")
		if class == "week_locked" {
			sentence = a.workDayLockedSentence(ask)
		}
		a.workDayLogRefusal("panel day decision refused", status, class, err)
		if after, ok := a.workDayReread(r, ask); ok {
			d = after
		}
		a.workDayAnswer(w, r, status, ask, d, nil, sentence, true)
		return
	}
	a.log.Info("panel: decided a record", "transaction_id", txn, "outcome", string(outcome), "clipped", clipped)
	if after, ok := a.workDayReread(r, ask); ok {
		d = after
	}
	text := workDayApproved
	if outcome == review.Rejected {
		text = workDayRejected
	}
	if clipped {
		text += " " + workDayNoteClipped
	}
	w.Header().Set("HX-Trigger", workDayChanged)
	a.workDayAnswer(w, r, http.StatusOK, ask, d, &components.DayCutoffOutcome{Tone: components.ToneOK, Heading: "Done", Text: text}, "", true)
}
