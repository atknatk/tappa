package handler

// rmsowned_test.go -- M17-54's panel (docs/plan/m17-ik.md M17-54, acceptance 1-5): on a business connected to its
// RMS, a row with an external ref draws the connected system's fields read only with the one sentence, and a press
// that writes one anyway (a hand-built POST: the UI is not the wall) is refused before the domain is called. The
// goldens of rmsowned_golden_test.go hold the other two cases byte for byte: a row with no ref on a connected
// business, and a row with a ref on a business that is not connected.

import (
	"context"
	"errors"
	"html"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/web/templates/components"
)

// fakeRMSMark is the business's connection mark as the panel reads it: panelConnection, M17-55's one reader
// (connected.go), wired by the Connection option.
type fakeRMSMark struct {
	mu        sync.Mutex
	connected bool
	err       error
	reads     int
}

func (f *fakeRMSMark) Connected(context.Context, uuid.UUID) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads++
	return f.connected, f.err
}

func (f *fakeRMSMark) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reads
}

// rmsReadsPerPage is how many times one request of each golden page reads the mark when its row has a ref: the
// People card (the move form), the card's edit page and the venue form once each, the Locations list never. A row
// with no ref reads it on no page (rmsOwned asks the ref first).
var rmsReadsPerPage = map[string]int{"people-card": 1, "card-edit": 1, "locations": 0, "venue-form": 1}

// rmsSentence is the USER-approved sentence (2026-12-26, text page) as a page carries it.
var rmsSentence = html.EscapeString(components.RMSOwnedSentence)

// TestRMSOwned_TheGoldensHoldWhereTheMarkOrTheRefIsMissing (acceptance 4): with the mark wired, a row with no ref on
// a connected business, a row with a ref on a business that is not connected, and a mark that cannot be read answer
// the goldens recorded before the card. Each request reads the mark at most once, and only for a row with a ref
// (rmsReadsPerPage; lens B2 after the single-reader merge). CONTROL: a row with a ref on a connected business does not
// answer its golden -- its edit page and its venue form carry the sentence.
func TestRMSOwned_TheGoldensHoldWhereTheMarkOrTheRefIsMissing(t *testing.T) {
	for _, c := range []struct {
		name string
		refs bool
		mark *fakeRMSMark
	}{
		{"connected, no ref", false, &fakeRMSMark{connected: true}},
		{"not connected, a ref", true, &fakeRMSMark{}},
		{"the mark unreadable, a ref", true, &fakeRMSMark{err: errors.New("boom")}},
	} {
		b := rmsGoldenWorld{refs: c.refs, more: []AdminAuthOption{Connection(c.mark)}}.panel(t)
		for _, p := range rmsGoldenPages() {
			before := c.mark.count()
			rmsGoldenCompare(t, c.name+" "+p.name, rmsGoldenFile(p.name, c.refs), rmsGoldenGet(t, b, p.name, p.href))
			want := 0
			if c.refs {
				want = rmsReadsPerPage[p.name]
			}
			if got := c.mark.count() - before; got != want {
				t.Errorf("%s %s: one request read the mark %d times, want %d", c.name, p.name, got, want)
			}
		}
	}

	b := rmsGoldenWorld{refs: true, more: []AdminAuthOption{Connection(&fakeRMSMark{connected: true})}}.panel(t)
	for _, name := range []string{"card-edit", "venue-form"} {
		for _, p := range rmsGoldenPages() {
			if p.name != name {
				continue
			}
			page := string(rmsGoldenGet(t, b, p.name, p.href))
			if !strings.Contains(page, rmsSentence) {
				t.Errorf("CONTROL: the connected %s of a row with a ref does not carry the sentence", name)
			}
		}
	}
	page := string(rmsGoldenGet(t, b, "venue-form", locationsHref+"?venue="+goldenVenueA.String()))
	if !strings.Contains(page, `name="name"`) || !strings.Contains(page, "readonly") {
		t.Error("the venue form of a venue with a ref does not draw its name read only")
	}
}

// TestRMSOwned_TheMoveFormOffersNoOtherVenueWithARef (acceptance 3): connected, a person with a ref -- the move form
// on the People page keeps the person's own venue and every venue with no ref, and drops another venue with a ref
// (Beta, given one here). CONTROL: not connected, the same page offers Beta.
func TestRMSOwned_TheMoveFormOffersNoOtherVenueWithARef(t *testing.T) {
	href := employeesHref + "?manage=" + goldenPersonA.String()
	beta := `value="` + goldenVenueB.String() + `"`
	on := string(rmsGoldenGet(t, rmsGoldenWorld{refs: true, betaRef: true,
		more: []AdminAuthOption{Connection(&fakeRMSMark{connected: true})}}.panel(t), "people-card", href))
	off := string(rmsGoldenGet(t, rmsGoldenWorld{refs: true, betaRef: true,
		more: []AdminAuthOption{Connection(&fakeRMSMark{})}}.panel(t), "people-card", href))
	if strings.Count(on, beta) >= strings.Count(off, beta) {
		t.Errorf("Beta is offered %d times connected and %d times not, want fewer connected", strings.Count(on, beta), strings.Count(off, beta))
	}
	if !strings.Contains(on, `value="`+goldenVenueA.String()+`"`) {
		t.Error("the person's own venue is not offered")
	}
}

// rmsPressWorld is a connected business, a person with a ref at Alpha (a ref) and Beta with a ref, the two venues
// readable by id.
func rmsPressWorld(t *testing.T, connected bool) (*browser, *rmsGoldenFakes) {
	t.Helper()
	var got rmsGoldenFakes
	b := rmsGoldenWorld{refs: true, betaRef: true, more: []AdminAuthOption{Connection(&fakeRMSMark{connected: connected})},
		tweak: func(f rmsGoldenFakes) {
			got = f
			f.venues.beyondVenues = map[uuid.UUID]tenant.Venue{}
			for _, v := range f.venues.screen.Venues {
				f.venues.beyondVenues[v.ID] = v
			}
		}}.panel(t)
	return b, &got
}

// TestRMSOwned_APressOfTheConnectedSystemsFieldsIsRefused (acceptance 1, 2, 3, 5 -- the UI is not the wall): a
// hand-built POST of a hire date, a pay type, a move to Beta and a new venue name is refused with the sentence and
// hands the domain nothing; a press of the open fields (the default pay type, the venue's Wi-Fi under its own name)
// reaches the domain. CONTROL: on a business that is not connected the same four presses reach the domain.
func TestRMSOwned_APressOfTheConnectedSystemsFieldsIsRefused(t *testing.T) {
	person := goldenPersonA.String()
	presses := []struct {
		name, path string
		form       url.Values
	}{
		{"a hire date", employeeCardEmploymentHref, url.Values{"id": {person}, "hire_date": {"2024-01-01"}}},
		{"a pay type", employeeCardPayHref, url.Values{"id": {person}, "pay_type": {"daily"}, "start_date": {"2026-01-05"}}},
		{"a move to another venue with a ref", employeeMoveHref, url.Values{"id": {person}, "to_location": {goldenVenueB.String()}}},
		{"a new venue name", venueSaveHref, url.Values{"id": {goldenVenueA.String()}, "name": {"Alpha Renamed"}}},
	}
	written := func(f *rmsGoldenFakes) int {
		f.card.mu.Lock()
		n := len(f.card.employments) + len(f.card.payTypes)
		f.card.mu.Unlock()
		return n + len(f.staff.moves) + len(f.venues.venues)
	}

	b, f := rmsPressWorld(t, true)
	b.do(http.MethodGet, employeeCardEditHref+"?id="+person, nil)
	for _, p := range presses {
		res := b.do(http.MethodPost, p.path, p.form)
		body, loc := res.Body.String(), res.Header().Get("Location")
		if !strings.Contains(body, rmsSentence) && !strings.Contains(loc, "rms-owned-move") {
			t.Errorf("%s: %d to %q, want the connected system's refusal", p.name, res.Code, loc)
		}
		if n := written(f); n != 0 {
			t.Fatalf("%s: the domain was handed %d writes, want none", p.name, n)
		}
	}
	if res := b.do(http.MethodPost, employeeCardEmploymentHref, url.Values{"id": {person}, "default_pay_type": {tenant.PayDaily}}); res.Code != http.StatusSeeOther {
		t.Errorf("the default pay type (open): %d, want it saved", res.Code)
	}
	b.do(http.MethodPost, venueSaveHref, url.Values{"id": {goldenVenueA.String()}, "name": {"Alpha"}, "wifi_ssid": {"m1754"}})
	// The domain's cleaning (tenant.CleanName): a soft hyphen, a BOM and the surrounding space are not a new name.
	b.do(http.MethodPost, venueSaveHref, url.Values{"id": {goldenVenueA.String()}, "name": {" \uFEFFAl\u00ADpha "}, "wifi_ssid": {"m1754"}})
	if n := written(f); n != 3 {
		t.Errorf("the open presses handed the domain %d writes, want 3", n)
	}

	// CONTROL: not connected, every press reaches the domain.
	b, f = rmsPressWorld(t, false)
	b.do(http.MethodGet, employeeCardEditHref+"?id="+person, nil)
	for i, p := range presses {
		b.do(http.MethodPost, p.path, p.form)
		if n := written(f); n != i+1 {
			t.Errorf("CONTROL %s: %d writes handed on, want %d", p.name, n, i+1)
		}
	}
}

// TestRMSOwned_ALinkedManagerOnTheirOwnRowWithARefMeetsTheConnectedSystemFirst (choice 8's order): a manager linked
// to their own row, which has a ref on a connected business, presses a hire date and a pay type -- each is the connected
// system's refusal (409, the sentence), not the own-card one, and the domain is handed nothing. CONTROL: on a business
// that is not connected the same presses are the own-card refusal (403).
func TestRMSOwned_ALinkedManagerOnTheirOwnRowWithARefMeetsTheConnectedSystemFirst(t *testing.T) {
	own := cardPersonHome
	presses := []struct {
		path string
		form url.Values
	}{
		{employeeCardEmploymentHref, url.Values{"id": {own.String()}, "hire_date": {"2024-01-01"}}},
		{employeeCardPayHref, url.Values{"id": {own.String()}, "pay_type": {"daily"}, "start_date": {"2026-01-05"}}},
	}
	for _, connected := range []bool{true, false} {
		w := newCardWorldWith(t, "manager", cardAllScope, &own, Connection(&fakeRMSMark{connected: connected}))
		c := w.card.cards[own]
		c.ExternalRef = "emp-own"
		w.card.cards[own] = c
		for _, p := range presses {
			res := w.b.do(http.MethodPost, p.path, p.form)
			body := res.Body.String()
			switch {
			case connected && (res.Code != http.StatusConflict || !strings.Contains(body, rmsSentence) ||
				strings.Contains(body, html.EscapeString(problemOwnCard.Title))):
				t.Errorf("%s on their own connected row with a ref: %d, want the connected system's 409 and not the own-card refusal", p.path, res.Code)
			case !connected && (res.Code != http.StatusForbidden || strings.Contains(body, rmsSentence)):
				t.Errorf("CONTROL %s on their own row, not connected: %d, want the own-card 403", p.path, res.Code)
			}
		}
		if n := len(w.card.employments) + len(w.card.payTypes); n != 0 {
			t.Errorf("connected=%v: the domain was handed %d writes, want none", connected, n)
		}
	}
}
