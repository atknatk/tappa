package handler

import (
	"bytes"
	"context"
	"errors"
	"html"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/pdf/pdftest"
	"github.com/atknatk/tappa/internal/permission"
)

// fakeWorkHoursPerson is panelWorkHoursPerson: it answers days and records what it was asked.
type fakeWorkHoursPerson struct {
	mu   sync.Mutex
	days workhours.PersonDays
	err  error
	qs   []workhours.PersonQuery
}

func (f *fakeWorkHoursPerson) Person(_ context.Context, q workhours.PersonQuery) (workhours.PersonDays, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.qs = append(f.qs, q)
	d := f.days
	d.Range = q.Range
	return d, f.err
}

func (f *fakeWorkHoursPerson) asked() []workhours.PersonQuery {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]workhours.PersonQuery(nil), f.qs...)
}

var errPersonTooMany = errors.New("too many")

// whPersonDays is a range of three days: an open day with a review mark and a pending punch, a locked day with a pair
// out of the view, a day after the lock with an open pair; one punch no day took.
func whPersonDays() workhours.PersonDays {
	at := func(day, hh, mm int) time.Time { return time.Date(2026, 11, day, hh, mm, 0, 0, time.UTC) }
	return workhours.PersonDays{Zone: time.UTC, Total: 240 + 600 + 0, Unbucketed: 1, Days: []workhours.PersonDay{
		{Date: whExportDay(2), Start: at(2, 5, 0), Minutes: 240, Areas: []string{"Alpha"}, Review: 2, Pending: 1,
			Pairs: []workhours.PersonPair{{In: at(2, 9, 0), Out: at(2, 13, 0), Minutes: 240}}},
		{Date: whExportDay(3), Start: at(3, 5, 0), Minutes: 600, Areas: []string{"Alpha", "Bravo"}, Locked: true,
			Pairs: []workhours.PersonPair{{In: at(3, 8, 0), Out: at(3, 16, 0), Minutes: 480}, {Masked: true, Minutes: 120}}},
		{Date: whExportDay(9), Start: at(9, 5, 0), Areas: []string{"Alpha"}, AfterLock: true,
			Pairs: []workhours.PersonPair{{In: at(9, 22, 30), Open: true}}},
	}}
}

// personCardWorld is the card's rig with the Work hours deps: the switch as on says, the reader as p; more are further
// options (M17-55's connection mark).
func personCardWorld(t *testing.T, role string, scope permission.Scope, p *fakeWorkHoursPerson, on bool, more ...AdminAuthOption) *cardWorld {
	t.Helper()
	deps := WorkHoursDeps{Grid: &fakeWorkHoursGrid{grid: whWeek()}, Units: newGrid(), TooMany: errPersonTooMany,
		On: func(uuid.UUID) bool { return on }}
	if p != nil {
		deps.Person = p
	}
	return newCardWorldWith(t, role, scope, nil, append([]AdminAuthOption{WorkHours(deps)}, more...)...)
}

func personFile(base string, id uuid.UUID, from, to string) string {
	return base + "?id=" + id.String() + "&from=" + from + "&to=" + to
}

// TestCardWorkHours_TheSection (choices 9, 10): the card draws the person's work days after the annual leave -- each
// row's number, day, start, review and pending marks, pairs (the pairs out of the view as one "Times not shown · {minutes}"), hours, the
// lock's mark and "after the lock", venues and the progress of an 8 h day; the footer's total and the unplaced
// sentence; the two files of the drawn range. With no dates the reader is asked the last 30 days to the business's
// today in the card's view; asked dates pass; a bad range draws the default and says so.
func TestCardWorkHours_TheSection(t *testing.T) {
	p := &fakeWorkHoursPerson{days: whPersonDays()}
	w := personCardWorld(t, "owner", cardAllScope, p, true)
	// The business's today is read inside the request: bracket it, so a request that straddles the zone's midnight
	// (the card's zone is UTC here) is not answered against the next day's date.
	before := workweek.DateIn(time.Now(), time.UTC)
	body := w.b.do(http.MethodGet, cardHref(cardPersonHome), nil).Body.String()
	after := workweek.DateIn(time.Now(), time.UTC)
	for _, want := range []string{`id="card-work-hours"`, "Mon 02 Nov", "Start 05:00", "2 to review", "1 pending", "09:00 – 13:00",
		"4h 0m", "Times not shown · 2h 0m", "10h 0m", "(locked)", "after the lock", "22:30 – no clock-out", "Alpha, Bravo", "w-[50%]",
		"14h 0m", "1 record couldn&#39;t be placed in a work day — the totals are incomplete.",
		"/admin/employees/card/work-hours.xlsx?id=" + cardPersonHome.String(), "/admin/employees/card/work-hours.pdf?id="} {
		if !strings.Contains(body, want) {
			t.Errorf("the card does not draw %q", want)
		}
	}
	// The review mark is a count, not a refusal: ink, never tomato (the brand's reject and destroy colour).
	if !strings.Contains(body, `font-medium text-ink">2 to review<`) || strings.Contains(body, `text-tomato">2 to review<`) {
		t.Error("the review mark is not drawn in ink")
	}
	if strings.Index(body, `id="card-work-hours"`) < strings.Index(body, `id="card-units"`) {
		t.Error("the Work hours section is not after the card's own panels")
	}
	q := p.asked()
	if len(q) != 1 || q[0].EmployeeID != cardPersonHome || !q[0].View.All() ||
		(q[0].Range.Through != before && q[0].Range.Through != after) || q[0].Range.Days() != workhours.PersonDefaultDays {
		t.Fatalf("the reader was asked %+v, want the last 30 days to %s (or %s) in head office's view", q, before, after)
	}
	w.b.do(http.MethodGet, cardHref(cardPersonHome)+"&from=2026-11-02&to=2026-11-15", nil)
	if q := p.asked(); q[1].Range != (workweek.Range{From: whExportDay(2), Through: whExportDay(15)}) {
		t.Errorf("asked dates reach the reader as %+v", q[1].Range)
	}
	bad := w.b.do(http.MethodGet, cardHref(cardPersonHome)+"&from=2026-11-02&to=2027-02-01", nil)
	if bad.Code != http.StatusOK || !strings.Contains(bad.Body.String(), "so the last 30 days are shown") ||
		p.asked()[2].Range.Days() != workhours.PersonDefaultDays {
		t.Errorf("a 92-day range: %d, the default not drawn or not said", bad.Code)
	}
	if strings.Contains(body, "Day Off") {
		t.Error("the card's table writes the source's Day Off")
	}
}

// TestCardWorkHours_TheDefaultRangeIsTheBusinesssToday (M17-36 Kabul 9: "son 30 gün varsayılanı işletme diliminde"):
// with no dates the card asks the reader, and links the spreadsheet and the PDF to, the last 30 days to the business's
// today in the card's zone. Two zones 25 hours apart (UTC+14, UTC-11): at every instant at least one of them is on
// another date than UTC (the PREMISE), so a range computed in UTC -- or in the server's zone -- fails a row whatever
// the hour the test runs at. The range's end is the zone's date of the instant before or after the request.
func TestCardWorkHours_TheDefaultRangeIsTheBusinesssToday(t *testing.T) {
	zones := []*time.Location{time.FixedZone("UTC+14", 14*3600), time.FixedZone("UTC-11", -11*3600)}
	probe := time.Now()
	if workweek.DateIn(probe, zones[0]) == workweek.DateIn(probe, time.UTC) && workweek.DateIn(probe, zones[1]) == workweek.DateIn(probe, time.UTC) {
		t.Fatalf("PREMISE: both zones are on UTC's date at %v", probe)
	}
	for _, zone := range zones {
		t.Run(zone.String(), func(t *testing.T) {
			p := &fakeWorkHoursPerson{days: whPersonDays()}
			w := personCardWorld(t, "owner", cardAllScope, p, true)
			c := w.card.cards[cardPersonHome]
			c.Zone = zone
			w.card.cards[cardPersonHome] = c
			before := time.Now()
			res := w.b.do(http.MethodGet, cardHref(cardPersonHome), nil)
			after := time.Now()
			q := p.asked()
			if res.Code != http.StatusOK || len(q) != 1 {
				t.Fatalf("the card answered %d and asked %+v", res.Code, q)
			}
			rng := q[0].Range
			if rng.Through != workweek.DateIn(before, zone) && rng.Through != workweek.DateIn(after, zone) {
				t.Errorf("the range ends %s, want the business's today in %s (%s or %s)", rng.Through, zone,
					workweek.DateIn(before, zone), workweek.DateIn(after, zone))
			}
			if rng.Days() != workhours.PersonDefaultDays {
				t.Errorf("the range is %d days, want %d", rng.Days(), workhours.PersonDefaultDays)
			}
			body := html.UnescapeString(res.Body.String())
			for _, base := range []string{"/admin/employees/card/work-hours.xlsx", "/admin/employees/card/work-hours.pdf"} {
				if want := personFile(base, cardPersonHome, rng.From.String(), rng.Through.String()); !strings.Contains(body, want) {
					t.Errorf("the card does not link %s", want)
				}
			}
		})
	}
}

// TestCardWorkHours_TheViewAndTheSwitch (choice 11, FD-1): a branch manager's card asks the reader in the branch's view
// (the domain masks the pairs); the switch off, or no reader, draws no section and asks nothing; no standard day draws
// no progress; a failed read and the read cap say so, and offer no file.
func TestCardWorkHours_TheViewAndTheSwitch(t *testing.T) {
	p := &fakeWorkHoursPerson{days: whPersonDays()}
	branch := personCardWorld(t, "manager", cardBranchScope, p, true)
	branch.b.do(http.MethodGet, cardHref(cardPersonHome), nil)
	if q := p.asked(); len(q) != 1 || q[0].View.All() || !q[0].View.Shows(branchHome) || q[0].View.Shows(branchOther) {
		t.Errorf("the branch's card asked %+v, want the branch's view", q)
	}
	for name, w := range map[string]*cardWorld{
		"switch off": personCardWorld(t, "owner", cardAllScope, p, false),
		"no reader":  personCardWorld(t, "owner", cardAllScope, nil, true),
	} {
		before := len(p.asked())
		if body := w.b.do(http.MethodGet, cardHref(cardPersonHome), nil).Body.String(); strings.Contains(body, "card-work-hours") || len(p.asked()) != before {
			t.Errorf("%s: the card draws the section or reads the days", name)
		}
	}
	plain := personCardWorld(t, "owner", cardAllScope, &fakeWorkHoursPerson{days: whPersonDays()}, true)
	c := plain.card.cards[cardPersonHome]
	c.Employment.StandardHoursPerDay = "0"
	plain.card.cards[cardPersonHome] = c
	if body := plain.b.do(http.MethodGet, cardHref(cardPersonHome), nil).Body.String(); strings.Contains(body, "of the standard day") {
		t.Error("a person with no standard day is drawn a progress")
	}
	for name, err := range map[string]error{"failed": errors.New("boom"), "too many": errPersonTooMany} {
		w := personCardWorld(t, "owner", cardAllScope, &fakeWorkHoursPerson{err: err}, true)
		body := w.b.do(http.MethodGet, cardHref(cardPersonHome), nil).Body.String()
		if !strings.Contains(body, "card-work-hours") || strings.Contains(body, "work-hours.xlsx") || strings.Contains(body, "<tbody") {
			t.Errorf("%s: the section is not drawn alone, or offers a file", name)
		}
	}
}

// TestCardWorkHours_TheFiles (choice 12): the spreadsheet and the PDF of the asked range, named by the person's ASCII
// slug and the dates, never cached; the sheet's cells carry the card's words (the masked pair too) and no formula.
// The card's gate first: another branch's person and a person who is not there are the card's one 404 and the reader is
// not asked; the switch off is the router's 404; a bad range 400; past the cap 422, no file. Both routes are scoped.
func TestCardWorkHours_TheFiles(t *testing.T) {
	p := &fakeWorkHoursPerson{days: whPersonDays()}
	w := personCardWorld(t, "manager", cardBranchScope, p, true)
	x := w.b.do(http.MethodGet, personFile(employeeCardWorkHoursXLSXHref, cardPersonHome, "2026-11-02", "2026-11-15"), nil)
	if x.Code != http.StatusOK || x.Header().Get("Content-Type") != "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet" ||
		x.Header().Get("Content-Disposition") != `attachment; filename="work-hours_hana-home_2026-11-02_2026-11-15.xlsx"; filename*=UTF-8''work-hours_hana-home_2026-11-02_2026-11-15.xlsx` ||
		x.Header().Get("Cache-Control") != "no-store" || x.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("the spreadsheet: %d %v", x.Code, x.Header())
	}
	sheet := whSheetXML(t, x.Body.Bytes())
	for _, want := range []string{"Hana Home · Work hours (2026/11/02 - 2026/11/15)", "Times not shown · 2h 0m", "08:00 – 16:00, Times not shown · 2h 0m",
		"Locked", "After the lock", "14h 0m", "1 record couldn"} {
		if !strings.Contains(sheet, want) {
			t.Errorf("the sheet does not carry %q", want)
		}
	}
	if strings.Contains(sheet, "<f>") {
		t.Error("the sheet carries a formula")
	}
	pdfRec := w.b.do(http.MethodGet, personFile(employeeCardWorkHoursPDFHref, cardPersonHome, "2026-11-02", "2026-11-15"), nil)
	if pdfRec.Code != http.StatusOK || pdfRec.Header().Get("Content-Type") != "application/pdf" || !bytes.HasPrefix(pdfRec.Body.Bytes(), []byte("%PDF-")) ||
		!strings.Contains(pdfRec.Header().Get("Content-Disposition"), "work-hours_hana-home_2026-11-02_2026-11-15.pdf") {
		t.Fatalf("the PDF: %d %v", pdfRec.Code, pdfRec.Header())
	}
	before := len(p.asked())
	for _, id := range []uuid.UUID{cardPersonOther, uuid.MustParse("00000000-0000-4000-8000-0000000006ff")} {
		for _, base := range []string{employeeCardWorkHoursXLSXHref, employeeCardWorkHoursPDFHref} {
			rec := w.b.do(http.MethodGet, personFile(base, id, "2026-11-02", "2026-11-15"), nil)
			if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), problemCardUnknown.Title) {
				t.Errorf("%s for %s: %d, want the card's 404", base, id, rec.Code)
			}
		}
	}
	if len(p.asked()) != before {
		t.Error("a person out of the view reached the reader")
	}
	for _, bad := range [][2]string{{"2026-11-15", "2026-11-02"}, {"2026-11-02", "2027-01-05"}, {"x", "2026-11-02"}} {
		if rec := w.b.do(http.MethodGet, personFile(employeeCardWorkHoursXLSXHref, cardPersonHome, bad[0], bad[1]), nil); rec.Code != http.StatusBadRequest {
			t.Errorf("range %v: %d, want 400", bad, rec.Code)
		}
	}
	capped := personCardWorld(t, "owner", cardAllScope, &fakeWorkHoursPerson{err: errPersonTooMany}, true)
	if rec := capped.b.do(http.MethodGet, personFile(employeeCardWorkHoursPDFHref, cardPersonHome, "2026-11-02", "2026-11-15"), nil); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("past the cap: %d, want 422", rec.Code)
	}
	plain := httptest.NewRecorder()
	http.NotFound(plain, httptest.NewRequest(http.MethodGet, "/", nil))
	off := personCardWorld(t, "owner", cardAllScope, p, false)
	if rec := off.b.do(http.MethodGet, personFile(employeeCardWorkHoursXLSXHref, cardPersonHome, "2026-11-02", "2026-11-15"), nil); rec.Code != http.StatusNotFound ||
		rec.Body.String() != plain.Body.String() {
		t.Errorf("the switch off: %d, want the router's own 404", rec.Code)
	}
	for _, href := range []string{employeeCardWorkHoursXLSXHref, employeeCardWorkHoursPDFHref} {
		if got := panelRouteScopes[routeKey(http.MethodGet, href)]; got != scopeScoped {
			t.Errorf("%s is %s, want %s", href, got, scopeScoped)
		}
	}
}

// TestPersonSheet_TheLayout: the title, a blank row, the header, one row per day in the card's words (the pairs joined,
// the lock's word), the Total row, the unplaced note; the header frozen.
func TestPersonSheet_TheLayout(t *testing.T) {
	d := whPersonDays()
	d.Range = workweek.Range{From: whExportDay(2), Through: whExportDay(15)}
	s := personSheet("Hana Home", d)
	if s.Name != "Hana Home" || s.FreezeRows != 3 {
		t.Errorf("name %q, freeze %d", s.Name, s.FreezeRows)
	}
	want := []string{
		"Hana Home · Work hours (2026/11/02 - 2026/11/15)",
		"",
		"#|Work day|Start|Clock in – out|Hours|Venues|Lock",
		"1|Mon 02 Nov|Start 05:00|09:00 – 13:00|4h 0m|Alpha|",
		"2|Tue 03 Nov|Start 05:00|08:00 – 16:00, Times not shown · 2h 0m|10h 0m|Alpha, Bravo|Locked",
		"3|Mon 09 Nov|Start 05:00|22:30 – no clock-out|0h 0m|Alpha|After the lock",
		"Total||||14h 0m||",
		"",
		"1 record couldn't be placed in a work day — the totals are incomplete.",
	}
	if len(s.Rows) != len(want) {
		t.Fatalf("%d rows, want %d", len(s.Rows), len(want))
	}
	for i, w := range want {
		var parts []string
		for _, c := range s.Rows[i] {
			parts = append(parts, c.Text)
		}
		if got := strings.Join(parts, "|"); got != w {
			t.Errorf("row %d = %q, want %q", i, got, w)
		}
	}
}

// TestPersonPDF_EmptyAndLongRanges: the PDF of a range with no work day, and of 62 days of two pairs each (more than
// a page), draws; the long one numbers its pages.
func TestPersonPDF_EmptyAndLongRanges(t *testing.T) {
	faces, err := loadScheduleFaces()
	if err != nil {
		t.Fatal(err)
	}
	empty := workhours.PersonDays{Range: workweek.Range{From: whExportDay(2), Through: whExportDay(15)}, Zone: time.UTC}
	if doc, err := personPDF(faces, "Hana Home", empty); err != nil || !bytes.HasPrefix(doc, []byte("%PDF-")) {
		t.Fatalf("an empty range: %v", err)
	}
	long := workhours.PersonDays{Range: workweek.Range{From: whExportDay(1), Through: whExportDay(1).AddDays(61)}, Zone: time.UTC, Unbucketed: 2}
	for i := range 62 {
		d := whExportDay(1).AddDays(i)
		at := func(hh int) time.Time { return time.Date(d.Year, d.Month, d.Day, hh, 0, 0, 0, time.UTC) }
		long.Days = append(long.Days, workhours.PersonDay{Date: d, Start: at(5), Minutes: 480, Areas: []string{"Alpha", "Bravo"},
			Pairs: []workhours.PersonPair{{In: at(8), Out: at(12), Minutes: 240}, {In: at(13), Out: at(17), Minutes: 240}}})
		long.Total += 480
	}
	doc, err := personPDF(faces, "Hana Home", long)
	if err != nil || !bytes.HasPrefix(doc, []byte("%PDF-")) {
		t.Fatalf("62 days: %v", err)
	}
	if n := bytes.Count(doc, []byte("/Type /Page /Parent")); n < 2 {
		t.Errorf("62 days of two pairs drew %d page(s), want more than one", n)
	}
}

// TestPersonPDF_AMalteseNameExtractsAsItself (M17-36 Kabul 12): the person's own name in the title -- Maltese letters
// included -- extracts from the PDF as itself, no character lost or boxed.
func TestPersonPDF_AMalteseNameExtractsAsItself(t *testing.T) {
	faces, err := loadScheduleFaces()
	if err != nil {
		t.Fatal(err)
	}
	const name = "Ġużeppi Ħabib Żammit"
	d := whPersonDays()
	d.Range = workweek.Range{From: whExportDay(2), Through: whExportDay(15)}
	doc, err := personPDF(faces, name, d)
	if err != nil {
		t.Fatal(err)
	}
	f, err := pdftest.Parse(doc)
	if err != nil {
		t.Fatalf("the PDF is not well formed: %v", err)
	}
	runs, err := f.Runs()
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	texts := pdftest.Texts(runs)
	if len(texts) == 0 || texts[0] != personTitle(name, d.Range) || !strings.HasPrefix(texts[0], name+" · ") {
		t.Errorf("the title extracts as %q, want %q", texts, personTitle(name, d.Range))
	}
	if strings.ContainsRune(joined(runs), '�') {
		t.Errorf("a character does not extract: %q", joined(runs))
	}
}

// TestCardWorkHours_NoZoneIsTheFiveHundred: a read that comes without the business's zone draws neither the card nor a
// file in some other zone -- the day modal's rule (times are the business's zone only, never UTC): all three are 500.
func TestCardWorkHours_NoZoneIsTheFiveHundred(t *testing.T) {
	days := whPersonDays()
	days.Zone = nil
	w := personCardWorld(t, "owner", ownerScope(), &fakeWorkHoursPerson{days: days}, true)
	for _, url := range []string{cardHref(cardPersonHome),
		personFile(employeeCardWorkHoursXLSXHref, cardPersonHome, "2026-11-02", "2026-11-15"),
		personFile(employeeCardWorkHoursPDFHref, cardPersonHome, "2026-11-02", "2026-11-15")} {
		rec := w.b.do(http.MethodGet, url, nil)
		if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "09:00") {
			t.Errorf("%s without the zone: %d, want 500 and no time", url, rec.Code)
		}
	}
}
