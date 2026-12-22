package handler

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/leave"
	"github.com/atknatk/tappa/internal/domain/parity"
	"github.com/atknatk/tappa/internal/domain/shifts"
	"github.com/atknatk/tappa/internal/domain/void"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
)

// personDayWorld is the card's rig with the day modal wired (the person mode's two halves: the card's gate and the
// modal's reader).
type personDayWorld struct {
	*cardWorld
	day   *fakeWorkDay
	void  *fakeVoidable
	leave *fakeWorkDayLeave
	// manual is M17-30's dialog fake; only newPersonDayWorldWriting wires it.
	manual *fakeWorkDayManual
}

func newPersonDayWorld(t *testing.T, role string, scope permission.Scope, d workhours.Day) *personDayWorld {
	t.Helper()
	w := &personDayWorld{day: &fakeWorkDay{day: d}, void: &fakeVoidable{answer: everyVoidable}, leave: &fakeWorkDayLeave{}}
	deps := WorkHoursDeps{Grid: &fakeWorkHoursGrid{grid: whWeek()}, Units: newGrid(), TooMany: errPersonTooMany,
		On: func(uuid.UUID) bool { return true }, Person: &fakeWorkHoursPerson{days: whPersonDays()},
		Day: w.day, Leave: w.leave, Voidable: w.void, UnknownPerson: errWDUnknown}
	w.cardWorld = newCardWorldWith(t, role, scope, nil, WorkHours(deps), PunchVoids(&fakeVoid{}))
	return w
}

var (
	pdDay      = workweek.Date{Year: 2026, Month: time.November, Day: 3}
	pdPunchIn  = uuid.MustParse("00000000-0000-4000-8000-0000000007a1")
	pdPunchOut = uuid.MustParse("00000000-0000-4000-8000-0000000007a2")
)

// pdBranchDay is the person mode's read for A's branch: Hana's 09:00 → 12:00 at Home, Bravo out of the view as a
// sentence (2h 0m), the card's 300 minutes, the home unit's week locked (the modal's flag -- which never closes a bin:
// the bin is the void's own answer on the record).
func pdBranchDay() workhours.Day {
	at := func(hh int) time.Time { return time.Date(2026, 11, 3, hh, 0, 0, 0, time.UTC) }
	return workhours.Day{Date: pdDay, Mode: workhours.DayPerson, Zone: time.UTC, Row: workhours.Row{Name: "Hana Home"}, Worked: 300, Locked: true,
		Rows: []workhours.DayRow{{
			In:  &workhours.DayPunch{ID: pdPunchIn, At: at(9), Direction: parity.In, VenueID: branchHome, VenueName: "Home", Channel: "qr", Class: parity.Counted},
			Out: &workhours.DayPunch{ID: pdPunchOut, At: at(12), Direction: parity.Out, VenueID: branchHome, VenueName: "Home", Channel: "qr", Class: parity.Counted},
		}},
		Hidden: []workhours.DayVenue{{Name: "Bravo", Minutes: 120}}}
}

// TestWorkDayPerson_TheCardsGate (M17-36 choice 9, the person mode's gate): the card route's view, no unit -- a person
// out of the branch's view and one who does not exist are the card's one 404, byte for byte, and the modal's reader is
// never asked; a person of the view is read in the person mode, in the card's view, with no unit.
func TestWorkDayPerson_TheCardsGate(t *testing.T) {
	w := newPersonDayWorld(t, "manager", cardBranchScope, pdBranchDay())
	other := w.b.do(http.MethodGet, workDayPersonURL(cardPersonOther, pdDay), nil)
	missing := w.b.do(http.MethodGet, workDayPersonURL(uuid.MustParse("00000000-0000-4000-8000-0000000006ff"), pdDay), nil)
	broken := w.b.do(http.MethodGet, workDayHref+"?mode=person&day="+pdDay.String()+"&employee=nobody", nil)
	if other.Code != http.StatusNotFound || !strings.Contains(other.Body.String(), problemCardUnknown.Title) ||
		other.Body.String() != missing.Body.String() || missing.Code != http.StatusNotFound || broken.Body.String() != missing.Body.String() {
		t.Errorf("out of view %d, missing %d, not an id %d: want the card's one 404 for the three", other.Code, missing.Code, broken.Code)
	}
	if n := len(w.day.asked); n != 0 {
		t.Fatalf("the reader was asked %d time(s) before the gate answered", n)
	}
	own := w.b.do(http.MethodGet, workDayPersonURL(cardPersonHome, pdDay), nil)
	if own.Code != http.StatusOK {
		t.Fatalf("the person of the view: %d\n%s", own.Code, own.Body.String())
	}
	q := w.day.asked[0]
	if q.Mode != workhours.DayPerson || q.EmployeeID != cardPersonHome || q.Day != pdDay || q.Unit.LocationID != uuid.Nil ||
		q.View.All() || !q.View.Shows(branchHome) {
		t.Errorf("the reader was asked %+v, want the person mode in the branch's view and no unit", q)
	}
}

// TestWorkDayPerson_TheBranchsSentenceAndRows (choice 9, Q99 (b)): the branch reads its own venue's rows and B in a
// sentence with its minutes -- no row of B's, no time of B's -- the card's figure as Worked, "your venues" in the head,
// and no add link (the card has no Add transaction).
func TestWorkDayPerson_TheBranchsSentenceAndRows(t *testing.T) {
	w := newPersonDayWorld(t, "manager", cardBranchScope, pdBranchDay())
	body := w.b.do(http.MethodGet, workDayPersonURL(cardPersonHome, pdDay), nil).Body.String()
	for _, want := range []string{"These punches are on Bravo&#39;s Work Hours (2h 0m).", "09:00", "12:00", "5h 0m", "your venues", "Hana Home"} {
		if !strings.Contains(body, want) {
			t.Errorf("the modal lacks %q", want)
		}
	}
	if strings.Contains(body, manualEntryHref) {
		t.Error("the person mode draws an add link")
	}
}

// TestWorkDayPerson_EachRowKeepsItsOwnRules (choice 9): a listed record's bin is the void's own answer on that record
// -- its own scope and its own unit-week's lock (Voidable runs the write's gate) --, so one record of the day draws a
// bin and the other, whose week is locked, does not; the modal asks the void about the listed records alone.
func TestWorkDayPerson_EachRowKeepsItsOwnRules(t *testing.T) {
	w := newPersonDayWorld(t, "owner", cardAllScope, pdBranchDay())
	w.void.answer = func(ids []uuid.UUID) ([]void.Row, error) {
		rows := make([]void.Row, len(ids))
		for i, id := range ids {
			rows[i] = void.Row{ID: id, Class: void.ClassVoided}
			if id == pdPunchOut {
				rows[i].Class = void.ClassWeekLocked
			}
		}
		return rows, nil
	}
	body := w.b.do(http.MethodGet, workDayPersonURL(cardPersonHome, pdDay), nil).Body.String()
	if len(w.void.asked) != 1 || len(w.void.asked[0]) != 2 {
		t.Fatalf("the void was asked %v, want the day's two listed records once", w.void.asked)
	}
	if !strings.Contains(body, `value="`+pdPunchIn.String()+`"`) || strings.Contains(body, `value="`+pdPunchOut.String()+`"`) {
		t.Errorf("the bins: want one where the void answers voidable and none where it answers week locked")
	}
	if !strings.Contains(body, workDayLockedHeadOffice) {
		t.Error("the modal does not say the home unit's week is locked")
	}
	// A record the person mode does not list is the card's 404, before the void is asked (the disclosure order).
	asked := len(w.void.asked)
	stray := url.Values{"employee": {cardPersonHome.String()}, "day": {pdDay.String()}, "mode": {"person"},
		"id": {uuid.New().String()}, "reason": {"wrong"}}
	if rec := w.b.do(http.MethodPost, workDayVoidHref, stray); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), problemCardUnknown.Title) {
		t.Errorf("a void of an unlisted record: %d, want the card's 404", rec.Code)
	}
	if len(w.void.asked) != asked {
		t.Errorf("the void was asked %d more time(s) about an unlisted record, want none", len(w.void.asked)-asked)
	}
	// A void press in the person mode passes the same gate: the card's, no unit.
	form := url.Values{"employee": {cardPersonOther.String()}, "day": {pdDay.String()}, "mode": {"person"}, "id": {pdPunchIn.String()}, "reason": {"wrong"}}
	branch := newPersonDayWorld(t, "manager", cardBranchScope, pdBranchDay())
	if rec := branch.b.do(http.MethodPost, workDayVoidHref, form); rec.Code != http.StatusNotFound {
		t.Errorf("a void of an out-of-view person's record: %d, want the card's 404", rec.Code)
	}
}

// TestCardWorkHours_TheViewColumn (choice 9, 11): a day the view lists a record of draws View, the day modal in its
// person mode on that day; a branch's day at venues out of its view alone and a snapshot-only day draw none; without
// the day modal no View is drawn.
func TestCardWorkHours_TheViewColumn(t *testing.T) {
	days := whPersonDays()
	days.Days[0].Viewable = true
	days.Days[1].Viewable = true
	w := personCardWorld(t, "owner", cardAllScope, &fakeWorkHoursPerson{days: days}, true)
	plain := w.b.do(http.MethodGet, cardHref(cardPersonHome), nil).Body.String()
	if strings.Contains(plain, "data-card-work-day-view") {
		t.Error("a View is drawn without the day modal")
	}
	pd := newPersonDayWorld(t, "owner", cardAllScope, pdBranchDay())
	pd.cardWorld = personCardWorldWithDay(t, &fakeWorkHoursPerson{days: days}, pd)
	body := pd.b.do(http.MethodGet, cardHref(cardPersonHome), nil).Body.String()
	if n := strings.Count(body, "data-card-work-day-view"); n != 2 {
		t.Errorf("View links %d, want the two viewable days'", n)
	}
	want := strings.ReplaceAll(workDayPersonURL(cardPersonHome, days.Days[0].Date), "&", "&amp;")
	if !strings.Contains(body, `href="`+want+`"`) {
		t.Errorf("the first day's View is not the person mode on it (%s)", want)
	}
}

// personCardWorldWithDay is the card's rig with the given person reader and pd's day modal fakes.
func personCardWorldWithDay(t *testing.T, p *fakeWorkHoursPerson, pd *personDayWorld) *cardWorld {
	t.Helper()
	deps := WorkHoursDeps{Grid: &fakeWorkHoursGrid{grid: whWeek()}, Units: newGrid(), TooMany: errPersonTooMany,
		On: func(uuid.UUID) bool { return true }, Person: p, Day: pd.day, Leave: pd.leave, Voidable: pd.void, UnknownPerson: errWDUnknown}
	return newCardWorldWith(t, "owner", cardAllScope, nil, WorkHours(deps))
}

// TestCardAnnual_ARejectedRecordsReason (M17-36 choice 13, Q95 (a)): the annual history's rejected record carries
// its reason exactly when RejectedLeave shows it to the reader; a reason it does not show is never drawn, and a year
// with no rejected record does not ask.
func TestCardAnnual_ARejectedRecordsReason(t *testing.T) {
	c := cardAnnualFixture()
	c.EmployeeID = cardPersonHome
	var shownID, hiddenID uuid.UUID
	for i, r := range c.Records {
		if r.State == leave.StateRejected {
			shownID = r.ID
			hidden := r
			hidden.ID = uuid.New()
			hiddenID = hidden.ID
			c.Records = append(c.Records[:i+1], append([]leave.AnnualRecord{hidden}, c.Records[i+1:]...)...)
			break
		}
	}
	f := &fakeLeaveScreens{card: c, rejected: []leave.Rejected{
		{ID: shownID, Reason: "The week is short-staffed.", ReasonShown: true},
		{ID: hiddenID, Reason: "", ReasonShown: false},
	}}
	w := newCardWorldWith(t, "owner", cardAllScope, nil, LeaveScreens(f))
	body := w.b.do(http.MethodGet, cardHref(cardPersonHome), nil).Body.String()
	if strings.Count(body, "data-leave-reason") != 1 || !strings.Contains(body, "The week is short-staffed.") {
		t.Errorf("the history's reasons: want the one shown reason alone")
	}
	if len(f.rejectedAsked) != 1 || f.rejectedAsked[0].From != (workweek.Date{Year: c.Year, Month: time.January, Day: 1}) {
		t.Errorf("RejectedLeave was asked %v, want the counter's year once", f.rejectedAsked)
	}
	none := cardAnnualFixture()
	none.EmployeeID = cardPersonHome
	none.Records = none.Records[:1]
	g := &fakeLeaveScreens{card: none}
	newCardWorldWith(t, "owner", cardAllScope, nil, LeaveScreens(g)).b.do(http.MethodGet, cardHref(cardPersonHome), nil)
	if len(g.rejectedAsked) != 0 {
		t.Error("a year with no rejected record asked RejectedLeave")
	}
}

// TestCardAnnual_TheLogCarriesNoReason (M17-36 Kabul 14; M17-35 Kabul 7's scan on the card's path): the card page
// logs no rejection reason -- not on a read that draws it (the page carries it: the positive control), not on a read
// that fails (the warning is logged: the control that the log was written at all).
func TestCardAnnual_TheLogCarriesNoReason(t *testing.T) {
	const reason = "M1736-REASON-never-logged"
	section := func() *fakeLeaveScreens {
		c := cardAnnualFixture()
		c.EmployeeID = cardPersonHome
		var id uuid.UUID
		for _, r := range c.Records {
			if r.State == leave.StateRejected {
				id = r.ID
			}
		}
		return &fakeLeaveScreens{card: c, rejected: []leave.Rejected{{ID: id, Reason: reason, ReasonShown: true}}}
	}
	t.Run("a read that draws it", func(t *testing.T) {
		w := newCardWorldWith(t, "owner", cardAllScope, nil, LeaveScreens(section()))
		body := w.b.do(http.MethodGet, cardHref(cardPersonHome), nil).Body.String()
		if !strings.Contains(body, reason) {
			t.Fatal("CONTROL: the page does not carry the reason")
		}
		if strings.Contains(w.log.String(), reason) {
			t.Errorf("the log carries the rejection reason:\n%s", w.log.String())
		}
	})
	t.Run("a read that fails", func(t *testing.T) {
		f := section()
		f.rejectedErr = errors.New("leave: read the rejected records: boom")
		w := newCardWorldWith(t, "owner", cardAllScope, nil, LeaveScreens(f))
		body := w.b.do(http.MethodGet, cardHref(cardPersonHome), nil).Body.String()
		if !strings.Contains(w.log.String(), "could not read the card's rejected leave") {
			t.Fatalf("CONTROL: the failure was not logged:\n%s", w.log.String())
		}
		if strings.Contains(w.log.String(), reason) || strings.Contains(body, reason) {
			t.Error("a failed read logs or draws the reason")
		}
	})
}

// TestWorkDayPerson_TheHeadSaysWhatIsListed (security lens LOW, 86fafedd): the person mode claims every venue only in a
// view of the whole business. A branch's modal lists its own venues' punches and names the others in sentences, so its
// head says "your venues" and its review panel "Only the punches at your venues are listed." -- never "every venue".
func TestWorkDayPerson_TheHeadSaysWhatIsListed(t *testing.T) {
	d := pdBranchDay()
	d.LeaveOnPunchedDay = true // the review panel is drawn
	for _, c := range []struct {
		role       string
		scope      permission.Scope
		want, lack []string
	}{
		{"manager", cardBranchScope, []string{"· your venues", "Only the punches at your venues are listed."},
			[]string{"every venue", "Every venue", "Only this unit"}},
		{"owner", cardAllScope, []string{"· every venue", "punches of the day are listed."},
			[]string{"your venues", "Only this unit"}},
	} {
		body := newPersonDayWorld(t, c.role, c.scope, d).b.do(http.MethodGet, workDayPersonURL(cardPersonHome, pdDay), nil).Body.String()
		for _, s := range c.want {
			if !strings.Contains(body, s) {
				t.Errorf("%s: the modal lacks %q", c.role, s)
			}
		}
		for _, s := range c.lack {
			if strings.Contains(body, s) {
				t.Errorf("%s: the modal says %q", c.role, s)
			}
		}
	}
}

// TestWorkDay_TheAddIsTheDialogOutsideThePersonMode (the M17-30 ↔ M17-36 merge, coordinator's resolution): the unit and
// elsewhere modes draw "+ Add manual" as M17-30's dialog (never the old manual entry page); the person mode draws no
// Add at all (M17-36 choice 12: the card has no Add transaction), with the dialog wired and the day open. Through the
// route the person mode has two walls (the card's gate reads no unit list, so no venue is offered; and the mode), so
// workDayAddHref is also asked directly with a venue: the mode alone refuses it.
func TestWorkDay_TheAddIsTheDialogOutsideThePersonMode(t *testing.T) {
	venues := []shifts.GridUnit{{Unit: shifts.Unit{LocationID: gridVenue}, Venue: "Valletta"}}
	for _, c := range []struct {
		mode workhours.DayMode
		add  bool
	}{{workhours.DayUnit, true}, {workhours.DayElsewhere, true}, {workhours.DayPerson, false}} {
		ask := workDayAsk{q: workhours.DayQuery{EmployeeID: whPersonA, Day: pdDay, Mode: c.mode}}
		if got := workDayAddHref(ask, true, venues); (got != "") != c.add || (c.add && !strings.HasPrefix(got, workDayManualHref+"?")) {
			t.Errorf("mode %d: workDayAddHref = %q, want an Add %v (the dialog's address)", c.mode, got, c.add)
		}
	}
	for _, mode := range []string{"unit", "elsewhere"} {
		w := newWDWorld(t, "owner", ownerScope(), false, wdDay())
		body := w.hx(http.MethodGet, wdURL(gridVenue, whPersonA, mode), nil, nil).Body.String()
		if !strings.Contains(body, `hx-get="`+htmlAttr(wdManualURL(gridVenue, whPersonA, mode))+`"`) || !strings.Contains(body, "data-work-day-add") {
			t.Errorf("%s mode: no dialog Add", mode)
		}
		if strings.Contains(body, manualEntryHref) {
			t.Errorf("%s mode: the old manual entry page is linked", mode)
		}
	}
	d := wdDay()
	d.Mode, d.Locked = workhours.DayPerson, false
	if !d.Window {
		t.Fatal("PREMISE: the day has no window, so nothing would be writable")
	}
	pd := newPersonDayWorldWriting(t, "owner", cardAllScope, d)
	res := pd.b.do(http.MethodGet, workDayPersonURL(cardPersonHome, pdDay), nil)
	if res.Code != http.StatusOK {
		t.Fatalf("the person mode: %d", res.Code)
	}
	if body := res.Body.String(); strings.Contains(body, "data-work-day-add") || strings.Contains(body, workDayManualHref) ||
		strings.Contains(body, manualEntryHref) {
		t.Error("the person mode draws an Add")
	}
}

// newPersonDayWorldWriting is the person mode's rig with M17-30's dialog and decision wired.
func newPersonDayWorldWriting(t *testing.T, role string, scope permission.Scope, d workhours.Day) *personDayWorld {
	t.Helper()
	pd := &personDayWorld{day: &fakeWorkDay{day: d}, void: &fakeVoidable{answer: everyVoidable}, leave: &fakeWorkDayLeave{},
		manual: newFakeWorkDayManual()}
	deps := WorkHoursDeps{Grid: &fakeWorkHoursGrid{grid: whWeek()}, Units: newGrid(), TooMany: errPersonTooMany,
		On: func(uuid.UUID) bool { return true }, Person: &fakeWorkHoursPerson{days: whPersonDays()},
		Day: pd.day, Leave: pd.leave, Voidable: pd.void, UnknownPerson: errWDUnknown,
		Manual: pd.manual, Reviews: &fakeWorkDayReviews{}}
	pd.cardWorld = newCardWorldWith(t, role, scope, nil, WorkHours(deps), PunchVoids(&fakeVoid{}))
	return pd
}

// TestWorkDayPerson_TheWritesAnswerTheCardsOne404 (security lens LOW, f00e4e78; third eye B1, aa196de0 and dcabadfc):
// past the card's gate, M17-30's dialog and decision answer a person-mode refusal with the card's 404 -- byte for byte
// the answer an unknown or out-of-view person gets -- never the unit's page and never the dialog. The card's day adds
// nothing (M17-36 choice 12), so the mode itself refuses the dialog's GET and every POST before any read: a readable
// Save naming a real venue, an unreadable one, one with no venue and the suggestion's Accept; no Preview is asked and no
// record is written. A decision on a record the modal does not list as pending is the same 404.
func TestWorkDayPerson_TheWritesAnswerTheCardsOne404(t *testing.T) {
	d := wdDay()
	d.Mode, d.Locked = workhours.DayPerson, false
	w := newPersonDayWorldWriting(t, "owner", cardAllScope, d)
	unknown := w.b.do(http.MethodGet, workDayPersonURL(uuid.MustParse("00000000-0000-4000-8000-0000000006ff"), pdDay), nil)
	if unknown.Code != http.StatusNotFound || !strings.Contains(unknown.Body.String(), problemCardUnknown.Title) {
		t.Fatalf("PREMISE: an unknown person is %d, want the card's 404", unknown.Code)
	}
	person := func(kv ...string) url.Values {
		v := url.Values{"employee": {cardPersonHome.String()}, "day": {pdDay.String()}, "mode": {"person"}}
		for i := 0; i+1 < len(kv); i += 2 {
			v.Set(kv[i], kv[i+1])
		}
		return v
	}
	venue := gridVenue.String()
	reads := func() int { w.day.mu.Lock(); defer w.day.mu.Unlock(); return len(w.day.asked) }
	before := reads()
	answers := map[string]*httptest.ResponseRecorder{
		"the dialog": w.b.do(http.MethodGet, workDayManualHref+"?"+person().Encode(), nil),
		"a readable post": w.b.do(http.MethodPost, workDayManualHref,
			person("type", "in", "time", "10:00", "location", venue)),
		"an unreadable post": w.b.do(http.MethodPost, workDayManualHref,
			person("type", "x", "time", "10:00", "location", venue)),
		"a post with no venue": w.b.do(http.MethodPost, workDayManualHref, person("type", "in", "time", "10:00")),
		"the suggestion's accept": w.b.do(http.MethodPost, workDayManualHref,
			person("type", "in", "time", "10:00", "location", venue, "from", "suggestion")),
	}
	// The mode refuses before any read: the answer cannot lean on what the day or the unit list holds.
	if n := reads() - before; n != 0 {
		t.Errorf("the person mode's dialog read the day %d times before refusing, want none", n)
	}
	answers["an unlisted record's decision"] = w.b.do(http.MethodPost, workDayDecideHref,
		person("id", "00000000-0000-4000-8000-0000000009aa", "outcome", "approved"))
	for name, res := range answers {
		if res.Code != http.StatusNotFound || res.Body.String() != unknown.Body.String() {
			t.Errorf("%s: %d, want the card's 404 byte for byte (%q)", name, res.Code, problemCardUnknown.Title)
		}
	}
	if n := w.manual.previewed(); n != 0 {
		t.Errorf("the person mode asked Preview %d times, want none", n)
	}
	if n := w.manual.recorded(); n != 0 {
		t.Errorf("the person mode's posts wrote %d manual records, want none", n)
	}
}
