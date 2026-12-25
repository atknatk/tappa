package handler

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/domain/ledger"
	"github.com/atknatk/tappa/internal/domain/review"
	"github.com/atknatk/tappa/internal/domain/void"
)

// fakeVoid records every call the panel makes and answers err / rows / lines.
type fakeVoid struct {
	mu       sync.Mutex
	singles  []uuid.UUID
	reasons  []string
	batches  []void.Request
	err      error
	rows     []void.Row
	lines    map[uuid.UUID]void.Line
	linesErr error
	asked    [][]uuid.UUID
}

func (f *fakeVoid) Void(_ context.Context, _ void.Actor, id uuid.UUID, reason string) (void.Row, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.singles = append(f.singles, id)
	f.reasons = append(f.reasons, reason)
	if f.err != nil {
		return void.Row{}, f.err
	}
	return void.Row{ID: id, Class: void.ClassVoided, VoidID: uuid.New()}, nil
}

func (f *fakeVoid) VoidMany(_ context.Context, _ void.Actor, req void.Request) ([]void.Row, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.batches = append(f.batches, req)
	return f.rows, f.err
}

func (f *fakeVoid) Voids(_ context.Context, _ uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]void.Line, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, ids)
	return f.lines, f.linesErr
}

func (f *fakeVoid) n() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.singles) + len(f.batches)
}

func voidPanel(t *testing.T, f *fakeVoid, records *fakeLedger) *browser {
	t.Helper()
	if records == nil {
		records = newFakeLedger()
	}
	var more []AdminAuthOption
	if f != nil {
		more = append(more, PunchVoids(f))
	}
	return claimPanelWith(t, claimAdmins("owner", false), nil, records, more...)
}

var (
	voidTestRecord  = uuid.MustParse("6f3c1d2a-0000-4000-8000-00000000c029")
	voidTestRecord2 = uuid.MustParse("6f3c1d2a-0000-4000-8000-00000000d029")
)

func voidForm(reason string, ids ...uuid.UUID) url.Values {
	v := url.Values{"reason": {reason}}
	for _, id := range ids {
		v.Add("id", id.String())
	}
	return v
}

// TestVoidWrite_OneIdIsASingleVoidAndManyAreABatch: one id reaches Void with the reason as typed; two reach VoidMany
// in order and the answer counts the batch and words each refused row by its class.
func TestVoidWrite_OneIdIsASingleVoidAndManyAreABatch(t *testing.T) {
	f := &fakeVoid{}
	b := voidPanel(t, f, nil)
	res := b.do(http.MethodPost, voidsHref, voidForm("typed twice", voidTestRecord))
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "Voided.") {
		t.Fatalf("single: %d %s", res.Code, res.Body.String())
	}
	if len(f.singles) != 1 || f.singles[0] != voidTestRecord || f.reasons[0] != "typed twice" || len(f.batches) != 0 {
		t.Errorf("the single call: %v %v %v", f.singles, f.reasons, f.batches)
	}
	f.rows = []void.Row{{ID: voidTestRecord, Class: void.ClassVoided}, {ID: voidTestRecord2, Class: void.ClassOwnRecord}}
	res = b.do(http.MethodPost, voidsHref, voidForm("batch", voidTestRecord, voidTestRecord2))
	body := res.Body.String()
	if res.Code != http.StatusOK || !strings.Contains(body, "Voided 1 of 2.") || !strings.Contains(body, html.EscapeString(voidSentenceOwn)) ||
		!strings.Contains(body, `data-void-class="failed: own record"`) || !strings.Contains(body, voidTestRecord2.String()) {
		t.Errorf("batch: %d %s", res.Code, body)
	}
	if len(f.batches) != 1 || len(f.batches[0].IDs) != 2 || f.batches[0].IDs[0] != voidTestRecord || f.batches[0].IDs[1] != voidTestRecord2 ||
		f.batches[0].Reason != "batch" {
		t.Errorf("the batch call: %+v", f.batches)
	}
}

// voidEchoMark leads the reasons the boundary refuses for their bytes; no refusal may carry it back.
const voidEchoMark = "M17-29-ECHO"

// TestVoidWrite_TheBoundaryIsAnsweredBeforeTheDomain: a malformed press is 400 and never reaches the domain, and its
// answer never echoes the typed reason.
func TestVoidWrite_TheBoundaryIsAnsweredBeforeTheDomain(t *testing.T) {
	many := func(n int) []uuid.UUID {
		out := make([]uuid.UUID, n)
		for i := range out {
			out[i] = uuid.New()
		}
		return out
	}
	for _, c := range []struct {
		name string
		form url.Values
	}{
		{"no id", url.Values{"reason": {"x"}}},
		{"a bad id", url.Values{"reason": {"x"}, "id": {"nope"}}},
		{"an upper-case id", url.Values{"reason": {"x"}, "id": {strings.ToUpper(voidTestRecord.String())}}},
		{"a repeated id", voidForm("x", voidTestRecord, voidTestRecord)},
		{"101 ids", voidForm("x", many(101)...)},
		{"no reason", url.Values{"id": {voidTestRecord.String()}}},
		{"a blank reason", voidForm("   ", voidTestRecord)},
		{"501 characters", voidForm(voidEchoMark+strings.Repeat("é", 501-len(voidEchoMark)), voidTestRecord)},
		{"a NUL", voidForm(voidEchoMark+"\x00b", voidTestRecord)},
		{"invalid UTF-8", voidForm(voidEchoMark+"\xffb", voidTestRecord)},
		{"two reasons", url.Values{"id": {voidTestRecord.String()}, "reason": {"a", "b"}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := &fakeVoid{}
			res := voidPanel(t, f, nil).do(http.MethodPost, voidsHref, c.form)
			if res.Code != http.StatusBadRequest || f.n() != 0 || !strings.Contains(res.Body.String(), html.EscapeString(voidSentenceUnreadable)) {
				t.Errorf("answered %d with %d call(s): %s", res.Code, f.n(), res.Body.String())
			}
			// M17-29 Kabul 3: the refusal never echoes what was typed.
			if strings.Contains(res.Body.String(), voidEchoMark) {
				t.Errorf("the refusal echoes the typed reason: %s", res.Body.String())
			}
		})
	}
	f := &fakeVoid{}
	if res := voidPanel(t, f, nil).do(http.MethodPost, voidsHref, voidForm(strings.Repeat("é", 500), voidTestRecord)); res.Code != http.StatusOK || f.n() != 1 {
		t.Errorf("CONTROL: 500 characters answered %d with %d call(s)", res.Code, f.n())
	}
	// AN UNTRIMMED REASON IS TRIMMED, NOT REFUSED (M17-29 review, option (a)): the domain gets the trimmed text.
	f = &fakeVoid{}
	if res := voidPanel(t, f, nil).do(http.MethodPost, voidsHref, voidForm(" typed twice \n", voidTestRecord)); res.Code != http.StatusOK ||
		len(f.reasons) != 1 || f.reasons[0] != "typed twice" {
		t.Errorf("an untrimmed reason answered %d and reached the domain as %q", res.Code, f.reasons)
	}
}

// TestVoidWrite_EveryRefusalHasItsStatusAndSentence: the card's statuses -- the switch off and an unknown or out-of-view
// record are the same 404's family, the classes 409 or 403, the scope unread 503 -- each with its sentence.
func TestVoidWrite_EveryRefusalHasItsStatusAndSentence(t *testing.T) {
	for _, c := range []struct {
		name     string
		err      error
		status   int
		sentence string
	}{
		{"switch off", void.ErrNotAvailable, http.StatusNotFound, voidSentenceOff},
		{"unknown or out of view", void.ErrUnknownRecord, http.StatusNotFound, voidSentenceUnknown},
		{"already voided", void.ErrAlreadyVoided, http.StatusConflict, voidSentenceAlready},
		{"not voidable", void.ErrNotVoidable, http.StatusConflict, voidSentenceNotVoidable},
		{"own record", void.ErrOwnRecord, http.StatusForbidden, voidSentenceOwn},
		{"needs a decision", fmt.Errorf("%w: %w", void.ErrNeedsDecision, review.ErrNotReviewable), http.StatusForbidden, voidSentenceDecision},
		{"four eyes", fmt.Errorf("%w: %w", void.ErrNeedsDecision, review.ErrFourEyes), http.StatusForbidden, voidSentenceFourEyes},
		{"head office", fmt.Errorf("%w: %w", void.ErrNeedsDecision, review.ErrManualNeedsHeadOffice), http.StatusForbidden, voidSentenceHeadOffice},
		{"not a writer", void.ErrNotAWriter, http.StatusForbidden, voidSentenceNotAWriter},
		{"changed", void.ErrChanged, http.StatusConflict, voidSentenceChanged},
		{"scope unreadable", adminauth.ScopeUnavailable(errors.New("timeout")), http.StatusServiceUnavailable, voidSentenceUnavailable},
		{"a belt refusal", void.ErrRefused, http.StatusServiceUnavailable, voidSentenceUnavailable},
		// A lock wait that ran out (55P03) outside the INSERT -- the decision keys, the trail -- never reaches the belt,
		// which answers one inside it with ErrRefused. Nothing was written (the transaction is aborted), so it is the
		// belt's "not right now", not "could not be saved" (M17-46 Kabul 6).
		{"a lock wait that ran out", fmt.Errorf("void: lock the record's decision: %w", &pgconn.PgError{Code: "55P03"}), http.StatusServiceUnavailable, voidSentenceUnavailable},
		// CONTROL: the 503 is 55P03's alone; any other database error outside the INSERT is still a 500.
		{"another database error", fmt.Errorf("void: lock the record's decision: %w", &pgconn.PgError{Code: "XX000"}), http.StatusInternalServerError, voidSentenceFailed},
		{"anything else", errors.New("boom"), http.StatusInternalServerError, voidSentenceFailed},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := &fakeVoid{err: c.err}
			res := voidPanel(t, f, nil).do(http.MethodPost, voidsHref, voidForm("why", voidTestRecord))
			if res.Code != c.status || !strings.Contains(res.Body.String(), html.EscapeString(c.sentence)) || f.n() != 1 {
				t.Errorf("answered %d with %d call(s), want %d with %q: %s", res.Code, f.n(), c.status, c.sentence, res.Body.String())
			}
		})
	}
	for _, class := range []void.Class{void.ClassAlreadyVoided, void.ClassNotVoidable, void.ClassOwnRecord, void.ClassNeedsDecision} {
		if voidClassSentences[class] == "" {
			t.Errorf("the class %s has no sentence", class)
		}
	}
}

// TestVoidWrite_WithoutTheServiceNothingIsWritten: the option absent, the route answers 503.
func TestVoidWrite_WithoutTheServiceNothingIsWritten(t *testing.T) {
	res := voidPanel(t, nil, nil).do(http.MethodPost, voidsHref, voidForm("why", voidTestRecord))
	if res.Code != http.StatusServiceUnavailable || !strings.Contains(res.Body.String(), html.EscapeString(voidSentenceUnavailable)) {
		t.Errorf("answered %d: %s", res.Code, res.Body.String())
	}
}

// TestVoidWrite_TheReasonIsNeverLogged (CLAUDE.md §7, M17-29): neither a written void nor any refusal puts the reason
// in a log line; a refusal's line carries its closed class.
func TestVoidWrite_TheReasonIsNeverLogged(t *testing.T) {
	const marker = "VOID-REASON-MARKER-91c2"
	for _, err := range []error{nil, void.ErrOwnRecord, errors.New("boom")} {
		var buf bytes.Buffer
		h, e := NewAdminAuth(claimAdmins("owner", false), &fakeTrail{}, newFakeLedger(), newFakeLedger(), &fakeReviewer{}, &fakeStaff{},
			&fakeInviter{}, &fakeVenues{}, &fakePlaques{}, &fakeRecorder{}, newFakeRules(), newFakeScribe(), newFakeBooks(), newFakeAccount(),
			newFakeBrands(), newFakeBrandWriter(), nil, &fakeNotices{}, adminTestConfig(), slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})),
			PunchVoids(&fakeVoid{err: err}))
		if e != nil {
			t.Fatalf("NewAdminAuth: %v", e)
		}
		r := chi.NewRouter()
		h.Mount(r)
		registerPanel(r, h)
		b := newBrowser(t, r)
		b.cookies[adminauth.CookieName] = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
		b.do(http.MethodPost, voidsHref, voidForm("typed twice "+marker, voidTestRecord))
		out := buf.String()
		if !strings.Contains(out, "void") {
			t.Fatalf("PREMISE (%v): no void log line: %s", err, out)
		}
		if strings.Contains(out, marker) {
			t.Errorf("(%v) the reason reached the log: %s", err, out)
		}
		if errors.Is(err, void.ErrOwnRecord) && !strings.Contains(out, "class=own_record") {
			t.Errorf("the refusal's line has no class: %s", out)
		}
	}
}

// TestVoidWrite_TheDocketsVoidLineIsEscaped (choice 10): a voided record's docket carries "Voided by … · … — reason",
// the time in the business's zone and the reason as text (a script in it is escaped); a record without a void has no
// line; without the service the reader is not asked.
func TestVoidWrite_TheDocketsVoidLineIsEscaped(t *testing.T) {
	records := newFakeLedger()
	records.page.Zone = time.FixedZone("CET", 3600)
	plain := uuid.New()
	records.page.Records = []ledger.Record{
		{ID: voidTestRecord, OccurredAt: time.Date(2026, 8, 5, 8, 0, 0, 0, time.UTC), Direction: "in", Verdict: "ok", Channel: "nfc",
			LocationName: "KF St Julians", EmployeeName: "Maria Borg"},
		{ID: plain, OccurredAt: time.Date(2026, 8, 5, 9, 0, 0, 0, time.UTC), Direction: "out", Verdict: "ok", Channel: "nfc",
			LocationName: "KF St Julians", EmployeeName: "Maria Borg"},
	}
	f := &fakeVoid{lines: map[uuid.UUID]void.Line{voidTestRecord: {
		TransactionID: voidTestRecord, By: "Anna Owner", At: time.Date(2026, 8, 5, 10, 30, 0, 0, time.UTC), Reason: `<script>alert(1)</script> typo`,
	}}}
	body := htmlOf(t, voidPanel(t, f, records).do(http.MethodGet, ledgerDayHref, nil))
	if strings.Contains(body, "<script>alert(1)") {
		t.Fatal("the reason was rendered as markup")
	}
	if !strings.Contains(body, "&lt;script&gt;alert(1)&lt;/script&gt; typo") || !strings.Contains(body, "Anna Owner") ||
		!strings.Contains(body, "5 Aug 2026 11:30") {
		t.Errorf("the void line is not there as text in the business's zone: %s", body)
	}
	if n := strings.Count(body, `data-docket-void="true"`); n != 1 {
		t.Errorf("%d void lines, want 1 (the plain record has none)", n)
	}
	if len(f.asked) == 0 || len(f.asked[0]) != 2 {
		t.Errorf("the reader was asked %v, want the page's two ids", f.asked)
	}
	bare := htmlOf(t, voidPanel(t, nil, records).do(http.MethodGet, ledgerDayHref, nil))
	if strings.Contains(bare, `data-docket-void`) {
		t.Error("without the service a void line is drawn")
	}
}

// TestVoidWrite_AVoidOffThePageIsNotDrawn (M17-29 Kabul, "punch'ı göremeyen okuyucuya fiş zaten çizilmez"): the void
// reader answers a line for a record the view's page does not hold; the page draws no void line, no reason and no
// voider of it -- a line has only a docket of the page to stand on (the page is the view's:
// void's TestVoidDB_AnOutOfViewReaderGetsNoDocketOfAVoid). The reader is asked the page's ids alone.
func TestVoidWrite_AVoidOffThePageIsNotDrawn(t *testing.T) {
	records := newFakeLedger()
	shown := uuid.New()
	records.page.Records = []ledger.Record{{ID: shown, OccurredAt: time.Date(2026, 8, 5, 9, 0, 0, 0, time.UTC), Direction: "in",
		Verdict: "ok", Channel: "nfc", LocationName: "KF St Julians", EmployeeName: "Maria Borg"}}
	const marker = "OFF-PAGE-VOID-MARKER-5e1c"
	f := &fakeVoid{lines: map[uuid.UUID]void.Line{voidTestRecord: {
		TransactionID: voidTestRecord, By: "Offpage Voider", At: time.Date(2026, 8, 5, 10, 30, 0, 0, time.UTC), Reason: marker,
	}}}
	res := voidPanel(t, f, records).do(http.MethodGet, ledgerDayHref, nil)
	if res.Code != http.StatusOK {
		t.Fatalf("the day answered %d", res.Code)
	}
	body := htmlOf(t, res)
	if !strings.Contains(body, "Maria Borg") {
		t.Fatalf("PREMISE: the page's own record is not drawn: %s", body)
	}
	for _, never := range []string{`data-docket-void`, marker, "Offpage Voider"} {
		if strings.Contains(body, never) {
			t.Errorf("a void of a record off the page is drawn (%q)", never)
		}
	}
	if len(f.asked) != 1 || len(f.asked[0]) != 1 || f.asked[0][0] != shown {
		t.Errorf("the reader was asked %v, want the page's one id", f.asked)
	}
}

// TestVoidWrite_ADocketWhoseVoidsCannotBeReadIs500 (M17-29 third eye): a ledger day whose void read fails is the panel's
// 500, never the day drawn without its void lines (§4.6: a voided record shown as counted would be a claim). The next
// page's read says the same.
func TestVoidWrite_ADocketWhoseVoidsCannotBeReadIs500(t *testing.T) {
	records := newFakeLedger()
	records.page.Records = []ledger.Record{{ID: voidTestRecord, OccurredAt: time.Date(2026, 8, 5, 8, 0, 0, 0, time.UTC),
		Direction: "in", Verdict: "ok", Channel: "nfc", LocationName: "KF St Julians", EmployeeName: "Maria Borg"}}
	f := &fakeVoid{linesErr: errors.New("the void read failed")}
	if res := voidPanel(t, f, records).do(http.MethodGet, ledgerDayHref, nil); res.Code != http.StatusInternalServerError {
		t.Errorf("the day with an unreadable void answered %d, want 500", res.Code)
	}
	if res := voidPanel(t, &fakeVoid{}, records).do(http.MethodGet, ledgerDayHref, nil); res.Code != http.StatusOK {
		t.Errorf("CONTROL: the day with a readable void answered %d", res.Code)
	}
}
