package handler

// connectedgolden_test.go -- M17-55 (U9, U9-b; docs/plan/m17-ik.md "## M17-55", Kabul 3): a business NOT connected to
// a system of record answers the card's surfaces byte for byte as before the card -- the Work Hours page (a unit's
// week, and no unit chosen), the Overtime page, the employee card with its Work hours section, the unit's spreadsheet
// and the person's spreadsheet and PDF. The goldens are recorded BEFORE the card's code, so CI's green on them is the
// proof that they are today's bytes; the code's commit must leave them as they are.
//
// THE GOLDENS ARE CI'S (cardgolden_test.go's rule): a missing golden fails the test and prints the answer, gzipped and
// base64-encoded, on one line ("GOLDEN <file> <data>"); the file is made from that line and committed. Every request
// runs on the rig's fixed clocks (gridToday, otNow) and asks fixed dates; the HTML is masked as scopeGoldenMask masks
// (today's date). The files carry no clock: the spreadsheet's zip time is fixed (internal/xlsx) and the PDF is the
// same bytes for the same drawing (TestPDF_TheSameDrawingIsTheSameBytes).

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/tenant"
)

// connectedSurface is one answer the card must leave unchanged for a business that is not connected.
type connectedSurface struct {
	name string
	// html masks today's date before comparing; a file is compared as it is.
	html bool
	// digest holds the answer by its SHA-256 (a golden "<name>.sha256"): a PDF's golden line is too long for CI's
	// log to carry (measured: run 51899278253's log ends inside it), and its digest is the same proof of its bytes.
	digest bool
	get    func(t *testing.T, more ...AdminAuthOption) *httptest.ResponseRecorder
}

func connectedGoldenSurfaces() []connectedSurface {
	dept := gridDept
	unit := uuid.UUID(tenant.Unit{LocationID: gridVenue, DepartmentID: &dept}.Key())
	person := func(path string) func(t *testing.T, more ...AdminAuthOption) *httptest.ResponseRecorder {
		return func(t *testing.T, more ...AdminAuthOption) *httptest.ResponseRecorder {
			w := personCardWorld(t, "owner", cardAllScope, &fakeWorkHoursPerson{days: whPersonDays()}, true, more...)
			return w.b.do(http.MethodGet, path, nil)
		}
	}
	return []connectedSurface{
		{"workhours-unit.html", true, false, func(t *testing.T, more ...AdminAuthOption) *httptest.ResponseRecorder {
			b := whBrowser(t, "owner", ownerScope(), &fakeWorkHoursGrid{grid: whWeek()}, &fakeWeekLock{}, true, more...)
			return b.do(http.MethodGet, whURL(gridVenue), nil)
		}},
		{"workhours-nounit.html", true, false, func(t *testing.T, more ...AdminAuthOption) *httptest.ResponseRecorder {
			b := whBrowser(t, "owner", ownerScope(), &fakeWorkHoursGrid{grid: whWeek()}, &fakeWeekLock{}, true, more...)
			return b.do(http.MethodGet, workHoursHref, nil)
		}},
		{"overtime.html", true, false, func(t *testing.T, more ...AdminAuthOption) *httptest.ResponseRecorder {
			o := headOffice()
			o.more = more
			w := newOvertimeWorld(t, o, otRows(), otFigures())
			return w.b.do(http.MethodGet, overtimeHref+"?month=2026-06", nil)
		}},
		{"card.html", true, false, person(cardHref(cardPersonHome) + "&from=2026-11-02&to=2026-11-15")},
		{"workhours-unit.xlsx", false, false, func(t *testing.T, more ...AdminAuthOption) *httptest.ResponseRecorder {
			b := whExportBrowser(t, "owner", ownerScope(), &fakeWorkHoursExport{export: whExportFixture()}, true, more...)
			return b.do(http.MethodGet, whExportURL(unit, "2026-11-02", "2026-11-03"), nil)
		}},
		{"person.xlsx", false, false, person(personFile(employeeCardWorkHoursXLSXHref, cardPersonHome, "2026-11-02", "2026-11-15"))},
		{"person.pdf", false, true, person(personFile(employeeCardWorkHoursPDFHref, cardPersonHome, "2026-11-02", "2026-11-15"))},
	}
}

// TestConnectedGolden_AnUnconnectedBusinessAnswersAsBeforeTheCard: each surface of a business that is not connected is
// byte for byte its golden in testdata/m1755 -- with the mark's reader unwired, and wired and answering "not
// connected" (M17-55's code). CONTROL: the same request asked twice answers the same bytes -- an answer that moves
// between two requests (a clock, a random id) could not be anyone's golden, and the test says so instead of recording
// it.
func TestConnectedGolden_AnUnconnectedBusinessAnswersAsBeforeTheCard(t *testing.T) {
	for _, s := range connectedGoldenSurfaces() {
		connectedGoldenCheck(t, s, s.name)
		connectedGoldenCheck(t, s, s.name+" (wired, not connected)", Connection(&fakeConnection{}))
	}
}

// connectedGoldenCheck asks s twice with more and compares the answer with s's golden.
func connectedGoldenCheck(t *testing.T, s connectedSurface, name string, more ...AdminAuthOption) {
	t.Helper()
	first, second := s.get(t, more...), s.get(t, more...)
	if first.Code != http.StatusOK || second.Code != http.StatusOK {
		t.Errorf("%s: %d and %d, want 200", name, first.Code, second.Code)
		return
	}
	got, again := first.Body.Bytes(), second.Body.Bytes()
	if s.html {
		got, again = scopeGoldenMask(got), scopeGoldenMask(again)
	}
	file := s.name
	if s.digest {
		got, again, file = connectedDigest(got), connectedDigest(again), s.name+".sha256"
	}
	if !bytes.Equal(got, again) {
		t.Errorf("CONTROL: %s: two requests answer different bytes, so it cannot be held as a golden", name)
		return
	}
	connectedGoldenCompare(t, filepath.Join("testdata", "m1755", file), got)
}

// connectedDigest is b's SHA-256 in hex, one line.
func connectedDigest(b []byte) []byte {
	sum := sha256.Sum256(b)
	return []byte(hex.EncodeToString(sum[:]) + "\n")
}

// connectedGoldenCompare compares got with the golden at path, or prints the golden line when the file is missing.
func connectedGoldenCompare(t *testing.T, path string, got []byte) {
	t.Helper()
	want, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		var z bytes.Buffer
		gz := gzip.NewWriter(&z)
		if _, err := gz.Write(got); err != nil {
			t.Fatal(err)
		}
		if err := gz.Close(); err != nil {
			t.Fatal(err)
		}
		t.Errorf("GOLDEN %s %s", path, base64.StdEncoding.EncodeToString(z.Bytes()))
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s: the answer is not its golden (%d bytes, golden %d)", path, len(got), len(want))
	}
}
