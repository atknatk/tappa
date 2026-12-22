package handler

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/a-h/templ"
	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/manual"
	"github.com/atknatk/tappa/internal/domain/review"
	"github.com/atknatk/tappa/internal/domain/shiftplan"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/web/templates/pages"
)

// fakeWorkDayManual is the manual record's slice: Preview answers verdict, Record answers recorded (its verdict the
// preview's unless set), and every entry is kept.
type fakeWorkDayManual struct {
	mu        sync.Mutex
	verdict   manual.Verdict
	previewEr error
	// heldVerdict and heldErr answer a Preview with HoldForReview (nil: the verdict as flag).
	heldVerdict *manual.Verdict
	heldErr     error
	recordEr    error
	instantEr   error
	tooOld      bool
	inactive    map[uuid.UUID]bool
	venuesEr    error
	previews    []manual.Entry
	entries     []manual.Entry
	instants    []string
}

func newFakeWorkDayManual() *fakeWorkDayManual {
	return &fakeWorkDayManual{verdict: manual.Verdict{Value: "ok"}}
}

func (f *fakeWorkDayManual) ActiveVenues(_ context.Context, _ uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.venuesEr != nil {
		return nil, f.venuesEr
	}
	out := map[uuid.UUID]bool{}
	for _, id := range ids {
		if !f.inactive[id] {
			out[id] = true
		}
	}
	return out, nil
}

func (f *fakeWorkDayManual) Bounds(time.Time) error {
	if f.tooOld {
		return manual.ErrTooOld
	}
	return nil
}

func (f *fakeWorkDayManual) Preview(_ context.Context, e manual.Entry) (manual.Verdict, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.previews = append(f.previews, e)
	if f.previewEr != nil {
		return manual.Verdict{}, f.previewEr
	}
	v := f.verdict
	if e.HoldForReview {
		if f.heldErr != nil {
			return manual.Verdict{}, f.heldErr
		}
		v.Value = "flag"
		if f.heldVerdict != nil {
			v = *f.heldVerdict
		}
	}
	return v, nil
}

func (f *fakeWorkDayManual) Record(_ context.Context, e manual.Entry) (manual.Recorded, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.entries = append(f.entries, e)
	if f.recordEr != nil {
		return manual.Recorded{}, f.recordEr
	}
	v := f.verdict.Value
	if e.HoldForReview {
		v = "flag"
	}
	return manual.Recorded{ID: uuid.New(), Verdict: v}, nil
}

func (f *fakeWorkDayManual) WorkDayInstant(_ context.Context, _, _ uuid.UUID, day workweek.Date, clock string) (time.Time, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.instants = append(f.instants, clock)
	if f.instantEr != nil {
		return time.Time{}, f.instantEr
	}
	c, err := time.Parse("15:04", clock)
	if err != nil {
		return time.Time{}, err
	}
	return time.Date(day.Year, day.Month, day.Day, c.Hour(), c.Minute(), 0, 0, wdZone), nil
}

func (f *fakeWorkDayManual) recorded() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.entries)
}

func (f *fakeWorkDayManual) previewed() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.previews)
}

// fakeWorkDayReviews is the decision's slice: Decidable answers refusals by id (absent: decidable), Record answers err.
type fakeWorkDayReviews struct {
	mu        sync.Mutex
	refusals  map[uuid.UUID]error
	askErr    error
	recordErr error
	asked     [][]uuid.UUID
	decisions []review.Decision
}

func (f *fakeWorkDayReviews) Decidable(_ context.Context, _, _ uuid.UUID, _ bool, ids []uuid.UUID) (map[uuid.UUID]error, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, ids)
	if f.askErr != nil {
		return nil, f.askErr
	}
	out := map[uuid.UUID]error{}
	for _, id := range ids {
		out[id] = f.refusals[id]
	}
	return out, nil
}

func (f *fakeWorkDayReviews) Record(_ context.Context, d review.Decision) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.decisions = append(f.decisions, d)
	return f.recordErr
}

func (f *fakeWorkDayReviews) decided() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.decisions)
}

// wdManualURL is the dialog's address for the modal's query.
func wdManualURL(unit, employee uuid.UUID, mode string) string {
	return workDayManualHref + "?" + wdQuery(unit, employee, mode).Encode()
}

// wdManualForm is a dialog's post: the modal's fields and the record's.
func wdManualForm(dir, clock string, venue uuid.UUID) url.Values {
	f := wdQuery(gridVenue, whPersonA, "unit")
	f.Set("type", dir)
	f.Set("time", clock)
	f.Set("location", venue.String())
	return f
}

// wdDecideForm is a decision's post on the modal's record id.
func wdDecideForm(id uuid.UUID, outcome, note string) url.Values {
	f := wdQuery(gridVenue, whPersonA, "unit")
	f.Set("id", id.String())
	f.Set("outcome", outcome)
	if note != "" {
		f.Set("note", note)
	}
	return f
}

// TestWorkDayManual_TheRoutesAreInTheInventory (choice 1, 5): the dialog's read and both writes are scoped, and both
// writes are mountWriting's (TestPanelWrites_EveryInventoriedWriteIsInTheSuspensionWalk walks them).
func TestWorkDayManual_TheRoutesAreInTheInventory(t *testing.T) {
	for key, want := range map[string]scopeClass{
		routeKey(http.MethodGet, workDayManualHref):  scopeScoped,
		routeKey(http.MethodPost, workDayManualHref): scopeScoped,
		routeKey(http.MethodPost, workDayDecideHref): scopeScoped,
	} {
		if got := panelRouteScopes[key]; got != want {
			t.Errorf("%s is %s, want %s", key, got, want)
		}
	}
}

// TestWorkDayManual_TheWritesStopWhileSuspended: a suspended business's Save, Accept, Approve and Reject are refused
// before any domain call.
func TestWorkDayManual_TheWritesStopWhileSuspended(t *testing.T) {
	w := newWDWorld(t, "owner", ownerScope(), true, wdDay())
	for _, post := range []struct {
		href string
		form url.Values
	}{
		{workDayManualHref, wdManualForm("in", "09:00", gridVenue)},
		{workDayDecideHref, wdDecideForm(wdPunchOut, "approved", "")},
		{workDayDecideHref, wdDecideForm(wdPunchOut, "rejected", "a note")},
	} {
		if res := w.hx(http.MethodPost, post.href, post.form, nil); res.Code != http.StatusForbidden {
			t.Errorf("POST %s while suspended: %d, want 403", post.href, res.Code)
		}
	}
	if w.manual.recorded()+w.reviews.decided() != 0 || len(w.day.asked) != 0 {
		t.Error("a suspended press reached the domain")
	}
}

// TestWorkDayManual_FD1OffIsA404AndNoWrite (acceptance: FD-1): with the parity switch off the modal's three new routes
// answer 404 and nothing is asked or written.
func TestWorkDayManual_FD1OffIsA404AndNoWrite(t *testing.T) {
	w := newWDWorld(t, "owner", ownerScope(), false, wdDay())
	w.off = true
	for _, res := range []int{
		w.hx(http.MethodGet, wdManualURL(gridVenue, whPersonA, "unit"), nil, nil).Code,
		w.hx(http.MethodPost, workDayManualHref, wdManualForm("in", "09:00", gridVenue), nil).Code,
		w.hx(http.MethodPost, workDayDecideHref, wdDecideForm(wdPunchOut, "approved", ""), nil).Code,
	} {
		if res != http.StatusNotFound {
			t.Errorf("a route with FD-1 off: %d, want 404", res)
		}
	}
	if w.manual.recorded()+w.reviews.decided()+len(w.manual.previews)+len(w.reviews.asked) != 0 || len(w.day.asked) != 0 {
		t.Error("FD-1 off reached the domain")
	}
}

// TestWorkDayManual_TheDialogReplacesTheModalAndComesBack (choice 1, PAGES §B.9 -- the swap): "+ Add manual" swaps the
// dialog into the modal's own place (closest [data-work-day], outerHTML) -- not a second dialog on top --, the dialog
// is itself the modal's root (data-work-day) with the modal's title id, and its Back and Cancel swap the modal back the
// same way. The focus hooks are there both ways: the dialog's first control, and "+ Add manual" on the way back.
func TestWorkDayManual_TheDialogReplacesTheModalAndComesBack(t *testing.T) {
	w := newWDWorld(t, "owner", ownerScope(), false, wdDay())
	modal := w.hx(http.MethodGet, wdURL(gridVenue, whPersonA, "unit"), nil, nil).Body.String()
	add := `hx-get="` + htmlAttr(wdManualURL(gridVenue, whPersonA, "unit")) + `" hx-target="closest [data-work-day]" hx-swap="outerHTML" data-work-day-add`
	if !strings.Contains(modal, add) {
		t.Errorf("+ Add manual is not the dialog's swap: want %q", add)
	}
	res := w.hx(http.MethodGet, wdManualURL(gridVenue, whPersonA, "unit"), nil, nil)
	body := res.Body.String()
	if res.Code != http.StatusOK {
		t.Fatalf("the dialog: %d", res.Code)
	}
	back := `hx-get="` + htmlAttr(wdURL(gridVenue, whPersonA, "unit")) + `" hx-target="closest [data-work-day]" hx-swap="outerHTML"`
	for _, want := range []string{
		`data-work-day data-work-day-manual`, `id="work-day-title"`, "Add a manual record", back, `data-work-day-back`,
		`data-work-day-focus`, `<dialog`,
	} {
		if want == `<dialog` {
			if strings.Contains(body, want) {
				t.Error("the dialog drew a second <dialog>: it must replace the modal's content, not stack on it")
			}
			continue
		}
		if !strings.Contains(body, want) {
			t.Errorf("the dialog lacks %q", want)
		}
	}
	if n := strings.Count(body, back); n < 2 {
		t.Errorf("the way back is drawn %d time(s), want the header's Back and the footer's Cancel", n)
	}
}

// alertSays reports whether body holds a role="alert" element whose text starts with sentence (as templ escapes it).
func alertSays(body, sentence string) bool {
	return regexp.MustCompile(`role="alert"[^>]*>` + regexp.QuoteMeta(htmlText(sentence))).MatchString(body)
}

// htmlAttr is s as templ writes it in an attribute.
func htmlAttr(s string) string { return strings.ReplaceAll(s, "&", "&amp;") }

// TestWorkDayManual_TheDialogsDefaults (choices 2, 3, 4): In by default, 09:00, the scope's venues with the unit's
// preselected, a read-only venue when there is one, the next-day hint in a polite live region, a 16 px time input.
func TestWorkDayManual_TheDialogsDefaults(t *testing.T) {
	w := newWDWorld(t, "owner", ownerScope(), false, wdDay())
	body := w.hx(http.MethodGet, wdManualURL(gridVenue, whPersonA, "unit"), nil, nil).Body.String()
	for _, want := range []string{
		`name="type" value="in" class="sr-only accent-tappa-green" checked data-work-day-focus`, `value="09:00"`, `class="shift-time"`, `aria-live="polite"`,
		`data-work-day-start="05:00"`, "→ 18 Jun", `<option value="` + gridVenue.String() + `" selected`, ">Sliema<",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the dialog lacks %q", want)
		}
	}
	if !strings.Contains(body, `class="wh-manual-next" hidden`) {
		t.Error("the next-day hint is shown for 09:00 in a 05:00 day")
	}
	branch := newWDWorld(t, "manager", branchScope(gridVenue), false, wdDay())
	branch.manual.verdict = manual.Verdict{Value: "flag"}
	body = branch.hx(http.MethodGet, wdManualURL(gridVenue, whPersonA, "unit"), nil, nil).Body.String()
	if !strings.Contains(body, `<div class="wh-manual-fixed" role="group" aria-labelledby="work-day-manual-venue-label">`) ||
		strings.Contains(body, "<select") || strings.Contains(body, ">Sliema<") {
		t.Error("a branch manager's one venue is not read-only, or another venue was offered")
	}
}

// TestWorkDayManual_TheButtonIsThePreviewsVerdict (choice 4): the Save button's words and the info box are Preview's
// answer for this writer; the review checkbox is drawn for an approver alone. Record writes the same verdict.
func TestWorkDayManual_TheButtonIsThePreviewsVerdict(t *testing.T) {
	for _, tt := range []struct {
		name    string
		verdict string
		save    string
		box     bool
	}{
		{"an approver", "ok", `<span class="wh-manual-save-now">Save</span> <span class="wh-manual-save-held">Save for review</span>`, true},
		{"not an approver", "flag", ">Save for review</button>", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := newWDWorld(t, "owner", ownerScope(), false, wdDay())
			w.manual.verdict = manual.Verdict{Value: tt.verdict}
			body := w.hx(http.MethodGet, wdManualURL(gridVenue, whPersonA, "unit"), nil, nil).Body.String()
			if !strings.Contains(body, tt.save) {
				t.Errorf("the button lacks %q", tt.save)
			}
			if got := strings.Contains(body, `name="hold"`); got != tt.box {
				t.Errorf("the review box drawn %v, want %v", got, tt.box)
			}
			// Both words are Preview's (N7): an approver's dialog asks it twice, the second time held for review.
			if n := len(w.manual.previews); (tt.box && (n != 2 || w.manual.previews[0].HoldForReview || !w.manual.previews[1].HoldForReview)) || (!tt.box && n != 1) {
				t.Errorf("Preview asked %d time(s) %+v", n, w.manual.previews)
			}
			if got := strings.Contains(body, workDayManualInfo); got == tt.box {
				t.Errorf("the info box drawn %v for verdict %q", got, tt.verdict)
			}
			res := w.hx(http.MethodPost, workDayManualHref, wdManualForm("in", "09:00", gridVenue), nil)
			want := workDayManualSaved
			if tt.verdict != "ok" {
				want = workDayManualSavedHeld
			}
			if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), want) {
				t.Errorf("the write: %d, want the sentence %q", res.Code, want)
			}
		})
	}
}

// TestWorkDayManual_TheWriteIsTheDomainsAndAnswersTheEvent (choices 1, 10): a Save reads the time into the work day
// (WorkDayInstant), files the record at the chosen venue (AtVenue, the session's writer), answers HX-Trigger
// workhours:changed with the modal again and the grid row out of band; the review box holds it.
func TestWorkDayManual_TheWriteIsTheDomainsAndAnswersTheEvent(t *testing.T) {
	w := newWDWorld(t, "owner", ownerScope(), false, wdDay())
	form := wdManualForm("out", "02:30", gridOther)
	form.Set("hold", "1")
	res := w.hx(http.MethodPost, workDayManualHref, form, nil)
	if res.Code != http.StatusOK || res.Header().Get("HX-Trigger") != workDayChanged {
		t.Fatalf("the write: %d, trigger %q", res.Code, res.Header().Get("HX-Trigger"))
	}
	body := res.Body.String()
	if !strings.Contains(body, workDayManualSavedHeld) || !strings.Contains(body, `id="work-hours-row-`) || !strings.Contains(body, `data-work-day-add`) {
		t.Error("the answer is not the modal with its sentence and the grid row")
	}
	if len(w.manual.entries) != 1 || len(w.manual.instants) != 1 || w.manual.instants[0] != "02:30" {
		t.Fatalf("entries %d, instants %v", len(w.manual.entries), w.manual.instants)
	}
	e := w.manual.entries[0]
	if e.Direction != manual.Out || e.LocationID != gridOther || !e.AtVenue || e.WorkDay != wdWednesday || !e.HoldForReview ||
		e.EmployeeID != whPersonA || e.EnteredBy == uuid.Nil {
		t.Errorf("the entry %+v", e)
	}
}

// TestWorkDayManual_EveryRefusalIsAClosedSentence (choice 10): each refusal is one red role=alert line from the closed
// set, with its status and no trigger; an internal error is never echoed.
func TestWorkDayManual_EveryRefusalIsAClosedSentence(t *testing.T) {
	internal := errors.New("pq: deadlock detected SECRET-DETAIL")
	for _, tt := range []struct {
		name     string
		instant  error
		record   error
		status   int
		sentence string
	}{
		{"not in the work day", manual.ErrNotInWorkDay, nil, http.StatusUnprocessableEntity, workDayManualNotInDay},
		{"no such wall clock", manual.ErrNoSuchWallClock, nil, http.StatusBadRequest, workDayManualNoClock},
		{"too old", nil, manual.ErrTooOld, http.StatusUnprocessableEntity, workDayManualTooOld},
		{"the week locked", nil, tenant.ErrWeekLocked, http.StatusConflict, "This week is locked. " + weekHintHeadOffice},
		{"another record this minute", nil, manual.ErrAlreadyRecorded, http.StatusConflict, workDayManualTaken},
		{"the approver changed", nil, manual.ErrNotApprover, http.StatusConflict, workDayManualChanged},
		{"internal", nil, internal, http.StatusInternalServerError, workDayManualFailed},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := newWDWorld(t, "owner", ownerScope(), false, wdDay())
			w.manual.instantEr, w.manual.recordEr = tt.instant, tt.record
			res := w.hx(http.MethodPost, workDayManualHref, wdManualForm("in", "09:00", gridVenue), nil)
			body := res.Body.String()
			if res.Code != tt.status || res.Header().Get("HX-Trigger") != "" {
				t.Errorf("status %d trigger %q, want %d and none", res.Code, res.Header().Get("HX-Trigger"), tt.status)
			}
			if !alertSays(body, tt.sentence) || strings.Count(body, `role="alert"`) != 1 {
				t.Errorf("the refusal is not one alert line %q", tt.sentence)
			}
			if strings.Contains(body, "SECRET-DETAIL") || strings.Contains(body, "deadlock") {
				t.Error("an internal error was echoed")
			}
			if !strings.Contains(body, `data-work-day-manual`) {
				t.Error("a refusal left the dialog")
			}
		})
	}
}

// TestWorkDayManual_AVenueOutsideTheScopeIsTheModals404 (choice 3): a posted venue the scope does not offer, another
// business's and one the domain refuses (inactive, archived: manual.ErrVenue) answer the modal's one 404 bytes, and no
// venue outside the scope reaches the domain.
func TestWorkDayManual_AVenueOutsideTheScopeIsTheModals404(t *testing.T) {
	w := newWDWorld(t, "manager", branchScope(gridVenue), false, wdDay())
	unknown := w.hx(http.MethodGet, wdURL(gridOther, whPersonA, "unit"), nil, nil)
	outside := w.hx(http.MethodPost, workDayManualHref, wdManualForm("in", "09:00", gridOther), nil)
	foreign := w.hx(http.MethodPost, workDayManualHref, wdManualForm("in", "09:00", uuid.New()), nil)
	// An Accept is the dialog's write (choice 8): a suggestion's venue outside the scope is the same 404 (N4).
	acceptForm := wdManualForm("in", "09:00", gridOther)
	acceptForm.Set("from", "suggestion")
	accept := w.hx(http.MethodPost, workDayManualHref, acceptForm, nil)
	if w.manual.recorded() != 0 {
		t.Error("a venue outside the scope reached the domain")
	}
	w.manual.recordEr = manual.ErrVenue
	inactive := w.hx(http.MethodPost, workDayManualHref, wdManualForm("in", "09:00", gridVenue), nil)
	if unknown.Code != http.StatusNotFound {
		t.Fatalf("PREMISE: the modal of a unit outside the scope is %d", unknown.Code)
	}
	// Each case's own answer (N3): status, bytes and no event.
	for name, res := range map[string]*httptest.ResponseRecorder{"outside": outside, "foreign": foreign, "accept": accept, "inactive": inactive} {
		if res.Code != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", name, res.Code)
		}
		if res.Body.String() != unknown.Body.String() {
			t.Errorf("%s: a body different from the modal's 404", name)
		}
		if res.Header().Get("HX-Trigger") != "" {
			t.Errorf("%s: a trigger on a refusal", name)
		}
	}
}

// TestWorkDayManual_ALockedWeekDrawsNoWriteAndRefusesIt (choice 6): in a locked week (Day.Locked, the home unit's) the
// modal draws no Add, no Approve or Reject and no Accept; the dialog is closed with the lock's sentence; a posted Save,
// Accept or decision is refused with it before the domain.
func TestWorkDayManual_ALockedWeekDrawsNoWriteAndRefusesIt(t *testing.T) {
	d := wdDay()
	d.Locked = true
	d.Suggestions = []workhours.DaySuggestion{{Row: 1, At: time.Date(2026, 6, 17, 11, 0, 0, 0, wdZone), VenueID: gridVenue}}
	for _, tt := range []struct {
		role     string
		sentence string
	}{{"owner", "This week is locked. " + weekHintHeadOffice}, {"manager", "This week is locked. " + weekHintBranch}} {
		scope := ownerScope()
		if tt.role == "manager" {
			scope = branchScope(gridVenue)
		}
		w := newWDWorld(t, tt.role, scope, false, d)
		body := w.hx(http.MethodGet, wdURL(gridVenue, whPersonA, "unit"), nil, nil).Body.String()
		for _, refused := range []string{"data-work-day-add", "data-work-day-approve", "data-work-day-reject", "data-work-day-accept"} {
			if strings.Contains(body, refused) {
				t.Errorf("%s: a locked week drew %q", tt.role, refused)
			}
		}
		if len(w.reviews.asked) != 0 {
			t.Errorf("%s: a locked week asked the decision's gate", tt.role)
		}
		dialog := w.hx(http.MethodGet, wdManualURL(gridVenue, whPersonA, "unit"), nil, nil).Body.String()
		if !strings.Contains(dialog, htmlText(tt.sentence)) || strings.Contains(dialog, "data-work-day-manual-form") {
			t.Errorf("%s: the dialog of a locked week is not closed with %q", tt.role, tt.sentence)
		}
		accept := wdManualForm("in", "11:00", gridVenue)
		accept.Set("from", "suggestion")
		for _, post := range []struct {
			href string
			form url.Values
		}{
			{workDayManualHref, wdManualForm("in", "09:00", gridVenue)},
			{workDayManualHref, accept},
			{workDayDecideHref, wdDecideForm(wdPunchOut, "approved", "")},
			{workDayDecideHref, wdDecideForm(wdPunchOut, "rejected", "")},
		} {
			res := w.hx(http.MethodPost, post.href, post.form, nil)
			if res.Code != http.StatusConflict || !strings.Contains(res.Body.String(), htmlText(tt.sentence)) || res.Header().Get("HX-Trigger") != "" {
				t.Errorf("%s: a locked %s: %d", tt.role, post.href, res.Code)
			}
		}
		if w.manual.recorded()+w.reviews.decided() != 0 {
			t.Errorf("%s: a locked week reached the write", tt.role)
		}
	}
}

// TestWorkDayManual_NoAddOlderThanTheBound (choice 6's trap): a work day older than the manual record's 90 days draws no
// Add and no Accept, and the dialog is closed with its sentence.
func TestWorkDayManual_NoAddOlderThanTheBound(t *testing.T) {
	d := wdDay()
	d.Suggestions = []workhours.DaySuggestion{{Row: 1, At: time.Date(2026, 6, 17, 11, 0, 0, 0, wdZone), VenueID: gridVenue}}
	w := newWDWorld(t, "owner", ownerScope(), false, d)
	w.manual.tooOld = true
	body := w.hx(http.MethodGet, wdURL(gridVenue, whPersonA, "unit"), nil, nil).Body.String()
	if strings.Contains(body, "data-work-day-add") || strings.Contains(body, "data-work-day-accept") {
		t.Error("a day older than 90 days drew Add or Accept")
	}
	dialog := w.hx(http.MethodGet, wdManualURL(gridVenue, whPersonA, "unit"), nil, nil).Body.String()
	if !strings.Contains(dialog, htmlText(workDayManualTooOld)) || strings.Contains(dialog, "data-work-day-manual-form") {
		t.Error("the dialog of a day older than 90 days is open")
	}
}

// TestWorkDayManual_DecisionsAreTheGatesOwnAnswer (choice 7): Approve and Reject are drawn exactly on the pending records
// Decidable passes, with ONE Decidable call per modal; a refusal draws neither; a failed question draws none and the
// modal is not an error.
func TestWorkDayManual_DecisionsAreTheGatesOwnAnswer(t *testing.T) {
	for _, tt := range []struct {
		name      string
		refusal   error
		askErr    error
		drawn     bool
		questions int
	}{
		{"decidable", nil, nil, true, 1},
		{"four eyes (your own manual record)", review.ErrFourEyes, nil, false, 1},
		{"self review", review.ErrSelfReview, nil, false, 1},
		{"head office's manual record", review.ErrManualNeedsHeadOffice, nil, false, 1},
		{"the record's own week locked", tenant.ErrWeekLocked, nil, false, 1},
		{"the question failed", nil, errors.New("boom"), false, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := newWDWorld(t, "owner", ownerScope(), false, wdDay())
			w.reviews.refusals = map[uuid.UUID]error{wdPunchOut: tt.refusal}
			w.reviews.askErr = tt.askErr
			res := w.hx(http.MethodGet, wdURL(gridVenue, whPersonA, "unit"), nil, nil)
			body := res.Body.String()
			if res.Code != http.StatusOK {
				t.Fatalf("the modal: %d", res.Code)
			}
			for _, mark := range []string{"data-work-day-approve", "data-work-day-reject"} {
				if got := strings.Contains(body, mark); got != tt.drawn {
					t.Errorf("%s drawn %v, want %v", mark, got, tt.drawn)
				}
			}
			if len(w.reviews.asked) != tt.questions || len(w.reviews.asked[0]) != 1 || w.reviews.asked[0][0] != wdPunchOut {
				t.Errorf("Decidable asked %v, want once for the one pending record", w.reviews.asked)
			}
		})
	}
}

// TestWorkDayManual_TheDecisionIsTheReviewersWrite (choice 5): Approve and Reject post one decision of the listed
// pending record with the session's reviewer; a record the modal does not list as pending is its 404 before the domain;
// a mistyped outcome is never an approval; a long note is cut to the queue's limit with its sentence; success answers
// the event, a refusal its closed sentence and no event.
func TestWorkDayManual_TheDecisionIsTheReviewersWrite(t *testing.T) {
	w := newWDWorld(t, "owner", ownerScope(), false, wdDay())
	// A record the modal does not offer a decision on is the modal's own 404, byte for byte (N6): the unit gate's
	// answer for a unit that is not there.
	modal404 := w.hx(http.MethodGet, wdURL(uuid.New(), whPersonA, "unit"), nil, nil)
	if modal404.Code != http.StatusNotFound {
		t.Fatalf("PREMISE: the modal of a unit that is not there is %d", modal404.Code)
	}
	for name, rec := range map[string]uuid.UUID{"a counted record": wdPunchIn, "a record not on the day": uuid.New()} {
		res := w.hx(http.MethodPost, workDayDecideHref, wdDecideForm(rec, "approved", ""), nil)
		if res.Code != http.StatusNotFound || res.Body.String() != modal404.Body.String() || res.Header().Get("HX-Trigger") != "" {
			t.Errorf("%s's decision: %d, a body other than the modal's 404 or a trigger", name, res.Code)
		}
	}
	if res := w.hx(http.MethodPost, workDayDecideHref, wdDecideForm(wdPunchOut, "approve", ""), nil); res.Code != http.StatusBadRequest {
		t.Errorf("a mistyped outcome: %d, want 400", res.Code)
	}
	if w.reviews.decided() != 0 {
		t.Fatal("a refused decision reached the domain")
	}
	res := w.hx(http.MethodPost, workDayDecideHref, wdDecideForm(wdPunchOut, "rejected", strings.Repeat("n", 600)), nil)
	if res.Code != http.StatusOK || res.Header().Get("HX-Trigger") != workDayChanged {
		t.Fatalf("the reject: %d, trigger %q", res.Code, res.Header().Get("HX-Trigger"))
	}
	if !strings.Contains(res.Body.String(), workDayRejected) || !strings.Contains(res.Body.String(), workDayNoteClipped) {
		t.Error("the reject's answer lacks its sentence or the note's cut")
	}
	d := w.reviews.decisions[0]
	if d.TransactionID != wdPunchOut || d.Outcome != review.Rejected || len([]rune(d.Note)) != maxReviewNote || d.ReviewerID == uuid.Nil {
		t.Errorf("the decision %+v", d)
	}
	w.reviews.recordErr = &review.DecidedError{ByYou: false, Outcome: review.Approved}
	res = w.hx(http.MethodPost, workDayDecideHref, wdDecideForm(wdPunchOut, "approved", ""), nil)
	if res.Code != http.StatusConflict || res.Header().Get("HX-Trigger") != "" || !alertSays(res.Body.String(), workDayDecideTaken) {
		t.Errorf("a decided record: %d, trigger %q", res.Code, res.Header().Get("HX-Trigger"))
	}
}

// TestWorkDayManual_TheRejectNoteIsNeverLogged (choice 5, CLAUDE.md §7 proposal): the note of a decision -- written,
// refused, failed -- never reaches the log.
func TestWorkDayManual_TheRejectNoteIsNeverLogged(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	const note = "NOTE-M1730-a private reason"
	w := newWDWorldLogged(t, "owner", ownerScope(), false, wdDay(), log)
	for _, err := range []error{nil, review.ErrFourEyes, errors.New("store failed")} {
		w.reviews.recordErr = err
		w.hx(http.MethodPost, workDayDecideHref, wdDecideForm(wdPunchOut, "rejected", note), nil)
	}
	if w.reviews.decided() != 3 {
		t.Fatalf("%d decisions, want 3", w.reviews.decided())
	}
	if strings.Contains(buf.String(), "NOTE-M1730") {
		t.Error("the reject note reached the log")
	}
	if !strings.Contains(buf.String(), "panel: decided a record") {
		t.Error("the capture saw no log at all")
	}
}

// TestWorkDayManual_AcceptIsTheDialogsWrite (choice 8): the suggestion's Accept posts the dialog's write -- a check-in
// at the suggestion's time and venue, never held -- and only where the venue is the scope's; the response is the modal.
func TestWorkDayManual_AcceptIsTheDialogsWrite(t *testing.T) {
	d := wdDay()
	d.Suggestions = []workhours.DaySuggestion{{Row: 1, At: time.Date(2026, 6, 17, 11, 0, 0, 0, wdZone), VenueID: gridVenue}}
	w := newWDWorld(t, "owner", ownerScope(), false, d)
	body := w.hx(http.MethodGet, wdURL(gridVenue, whPersonA, "unit"), nil, nil).Body.String()
	for _, want := range []string{"data-work-day-accept", `name="time" value="11:00"`, `name="location" value="` + gridVenue.String() + `"`,
		`name="from" value="suggestion"`, `name="type" value="in"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the Accept lacks %q", want)
		}
	}
	form := wdManualForm("in", "11:00", gridVenue)
	form.Set("from", "suggestion")
	form.Set("hold", "1")
	res := w.hx(http.MethodPost, workDayManualHref, form, nil)
	if res.Code != http.StatusOK || res.Header().Get("HX-Trigger") != workDayChanged || strings.Contains(res.Body.String(), "data-work-day-manual") {
		t.Errorf("the Accept: %d, trigger %q (the answer is the modal)", res.Code, res.Header().Get("HX-Trigger"))
	}
	if e := w.manual.entries[0]; e.HoldForReview || e.Direction != manual.In || e.LocationID != gridVenue {
		t.Errorf("the Accept's entry %+v", e)
	}

	// A forged Accept -- a clock that is not the suggestion's -- is refused before the write (B1).
	forged := wdManualForm("in", "12:00", gridVenue)
	forged.Set("from", "suggestion")
	res = w.hx(http.MethodPost, workDayManualHref, forged, nil)
	if res.Code != http.StatusConflict || res.Header().Get("HX-Trigger") != "" || !alertSays(res.Body.String(), workDayManualStale) || w.manual.recorded() != 1 {
		t.Errorf("a forged Accept: %d, trigger %q, %d record(s)", res.Code, res.Header().Get("HX-Trigger"), w.manual.recorded())
	}

	// A suggestion at a venue outside the scope is not offered an Accept.
	d.Suggestions[0].VenueID = gridOther
	branch := newWDWorld(t, "manager", branchScope(gridVenue), false, d)
	if body := branch.hx(http.MethodGet, wdURL(gridVenue, whPersonA, "unit"), nil, nil).Body.String(); strings.Contains(body, "data-work-day-accept") {
		t.Error("a suggestion outside the scope drew an Accept")
	}
}

// TestWorkDayManual_OneConfirmationAtATime (choice 5): the reject note and the void reason are both confirmations the
// script keeps one at a time (data-work-day-confirm), and the reject's note is bounded with the queue's limit.
func TestWorkDayManual_OneConfirmationAtATime(t *testing.T) {
	w := newWDWorld(t, "owner", ownerScope(), false, wdDay())
	body := w.hx(http.MethodGet, wdURL(gridVenue, whPersonA, "unit"), nil, nil).Body.String()
	if strings.Count(body, "data-work-day-confirm") < 3 {
		t.Errorf("the void reasons and the reject note are not all confirmations: %d", strings.Count(body, "data-work-day-confirm"))
	}
	if !strings.Contains(body, `name="note" class="field-input" maxlength="500"`) {
		t.Error("the reject note is not bounded with the queue's limit")
	}
}

// TestWorkDayManual_OnlyActiveVenuesAreOffered (choice 3, "aktif lokasyonlar"): an inactive venue of the scope is not
// in the dialog's list and a posted one is the modal's one 404 before the domain; with every venue inactive no Add is
// drawn and the dialog is the 404. A failed read of the active venues draws no Add or Accept, closes the dialog with its
// sentence and refuses a Save before the domain -- the error is never echoed.
func TestWorkDayManual_OnlyActiveVenuesAreOffered(t *testing.T) {
	w := newWDWorld(t, "owner", ownerScope(), false, wdDay())
	w.manual.inactive = map[uuid.UUID]bool{gridOther: true}
	body := w.hx(http.MethodGet, wdManualURL(gridVenue, whPersonA, "unit"), nil, nil).Body.String()
	if strings.Contains(body, `value="`+gridOther.String()+`"`) || !strings.Contains(body, `value="`+gridVenue.String()+`"`) {
		t.Error("the dialog offered the inactive venue, or dropped the active one")
	}
	res := w.hx(http.MethodPost, workDayManualHref, wdManualForm("in", "09:00", gridOther), nil)
	if res.Code != http.StatusNotFound || w.manual.recorded() != 0 {
		t.Errorf("a posted inactive venue: %d, %d record(s)", res.Code, w.manual.recorded())
	}

	w.manual.inactive = map[uuid.UUID]bool{gridVenue: true, gridOther: true}
	if body := w.hx(http.MethodGet, wdURL(gridVenue, whPersonA, "unit"), nil, nil).Body.String(); strings.Contains(body, "data-work-day-add") {
		t.Error("no active venue, yet + Add manual was drawn")
	}
	if res := w.hx(http.MethodGet, wdManualURL(gridVenue, whPersonA, "unit"), nil, nil); res.Code != http.StatusNotFound {
		t.Errorf("the dialog with no active venue: %d, want 404", res.Code)
	}

	d := wdDay()
	d.Suggestions = []workhours.DaySuggestion{{Row: 1, At: time.Date(2026, 6, 17, 11, 0, 0, 0, wdZone), VenueID: gridVenue}}
	failed := newWDWorld(t, "owner", ownerScope(), false, d)
	failed.manual.venuesEr = errors.New("pq: SECRET-DETAIL")
	modal := failed.hx(http.MethodGet, wdURL(gridVenue, whPersonA, "unit"), nil, nil)
	if modal.Code != http.StatusOK || strings.Contains(modal.Body.String(), "data-work-day-add") || strings.Contains(modal.Body.String(), "data-work-day-accept") {
		t.Errorf("a failed venue read: %d, Add or Accept drawn", modal.Code)
	}
	dialog := failed.hx(http.MethodGet, wdManualURL(gridVenue, whPersonA, "unit"), nil, nil)
	if dialog.Code != http.StatusServiceUnavailable || !alertSays(dialog.Body.String(), workDayManualNoVenues) ||
		strings.Contains(dialog.Body.String(), "data-work-day-manual-form") {
		t.Errorf("the dialog after a failed venue read: %d", dialog.Code)
	}
	save := failed.hx(http.MethodPost, workDayManualHref, wdManualForm("in", "09:00", gridVenue), nil)
	if save.Code != http.StatusServiceUnavailable || failed.manual.recorded() != 0 || save.Header().Get("HX-Trigger") != "" {
		t.Errorf("a Save after a failed venue read: %d, %d record(s)", save.Code, failed.manual.recorded())
	}
	for _, b := range []string{modal.Body.String(), dialog.Body.String(), save.Body.String()} {
		if strings.Contains(b, "SECRET-DETAIL") {
			t.Error("the read's error was echoed")
		}
	}
}

// TestWorkDayManual_EveryModalWriteRefreshesTheFooter (M17-30's review, N1): the void, the manual save and the
// decision each answer with the grid's footer out of band -- read again with the gate's own GridQuery, drawn by the
// page's footer path -- beside the person's row. A failed footer read draws none and the write's answer still stands;
// the first open draws neither.
func TestWorkDayManual_EveryModalWriteRefreshesTheFooter(t *testing.T) {
	foot := regexp.MustCompile(`(?s)<template><tfoot id="work-hours-foot" hx-swap-oob="true">(.*?)</tfoot></template>`)
	want := shiftplan.FormatScreen(whWeek().Total)
	void := wdQuery(gridVenue, whPersonA, "unit")
	void.Set("id", wdPunchIn.String())
	void.Set("reason", "a duplicate punch")
	writes := []struct {
		name string
		href string
		form url.Values
		// event: the M17-30 writes send workhours:changed; the void (M17-35) answers with its row and footer only.
		event string
	}{
		{"a void", workDayVoidHref, void, ""},
		{"a manual save", workDayManualHref, wdManualForm("out", "02:30", gridOther), workDayChanged},
		{"a decision", workDayDecideHref, wdDecideForm(wdPunchOut, "approved", ""), workDayChanged},
	}
	for _, c := range writes {
		t.Run(c.name, func(t *testing.T) {
			w := newWDWorld(t, "owner", ownerScope(), false, wdDay())
			res := w.hx(http.MethodPost, c.href, c.form, nil)
			if res.Code != http.StatusOK || res.Header().Get("HX-Trigger") != c.event {
				t.Fatalf("the write: %d, trigger %q", res.Code, res.Header().Get("HX-Trigger"))
			}
			m := foot.FindStringSubmatch(res.Body.String())
			if m == nil || !strings.Contains(m[1], "Day total") || !strings.Contains(m[1], want) {
				t.Errorf("the answer carries no refreshed footer (want the week's %s)", want)
			}
			if w.grid.asked() != 1 || !reflect.DeepEqual(w.grid.queries[0], w.day.asked[0].GridQuery) {
				t.Errorf("the footer read %d time(s), %+v, want once with the gate's GridQuery", w.grid.asked(), w.grid.queries)
			}

			w.grid.err = errors.New("the grid is down")
			res = w.hx(http.MethodPost, c.href, c.form, nil)
			if res.Code >= 400 || strings.Contains(res.Body.String(), `id="work-hours-foot"`) || !strings.Contains(res.Body.String(), `id="work-hours-row-`) {
				t.Errorf("a failed footer read: %d, a footer drawn or the row lost", res.Code)
			}
		})
	}
	w := newWDWorld(t, "owner", ownerScope(), false, wdDay())
	if body := w.hx(http.MethodGet, wdURL(gridVenue, whPersonA, "unit"), nil, nil).Body.String(); strings.Contains(body, `id="work-hours-foot"`) || w.grid.asked() != 0 {
		t.Error("the first open drew or read the footer")
	}
}

// TestWorkDayManual_TheCutIsTheReviewPagesSentence (N5): the modal's cut sentence is the review page's and the claim
// queue's -- a page that says another limit, or a limit that is not maxReviewNote, fails here.
func TestWorkDayManual_TheCutIsTheReviewPagesSentence(t *testing.T) {
	if !strings.Contains(workDayNoteClipped, strconv.Itoa(maxReviewNote)+" characters") {
		t.Fatalf("the sentence %q does not say maxReviewNote", workDayNoteClipped)
	}
	for name, c := range map[string]templ.Component{
		"the review page": pages.AdminReview(pages.ReviewView{Done: "approved", Clipped: true}),
		"the claim queue": pages.AdminClaimQueue(pages.ClaimQueueView{Done: "approved", Clipped: true}),
	} {
		var b strings.Builder
		if err := c.Render(context.Background(), &b); err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(strings.Fields(b.String()), " "); !strings.Contains(got, workDayNoteClipped) {
			t.Errorf("%s does not say the modal's cut sentence %q", name, workDayNoteClipped)
		}
	}
}

// TestWorkDayManual_TheHeldWordsAreThePreviews (N7): the held button's words come from Preview asked with HoldForReview,
// not from the page -- a Preview that would still write ok when held says "Save" in both; a held Preview that fails
// draws no box, and the approver's Save stands.
func TestWorkDayManual_TheHeldWordsAreThePreviews(t *testing.T) {
	w := newWDWorld(t, "owner", ownerScope(), false, wdDay())
	w.manual.verdict = manual.Verdict{Value: "ok"}
	w.manual.heldVerdict = &manual.Verdict{Value: "ok"}
	body := w.hx(http.MethodGet, wdManualURL(gridVenue, whPersonA, "unit"), nil, nil).Body.String()
	if !strings.Contains(body, `<span class="wh-manual-save-held">Save</span>`) {
		t.Error("the held words are not Preview's held answer")
	}
	w.manual.heldVerdict, w.manual.heldErr = nil, errors.New("boom")
	body = w.hx(http.MethodGet, wdManualURL(gridVenue, whPersonA, "unit"), nil, nil).Body.String()
	if strings.Contains(body, `name="hold"`) || strings.Contains(body, "wh-manual-save-held") || !strings.Contains(body, ">Save</button>") {
		t.Error("a failed held Preview drew the box, or the Save lost its words")
	}
}
