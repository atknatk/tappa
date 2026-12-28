package operator_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/handler/operator"
)

// noDeletions is a DeletionRequestStore with no request (M16-55): the list reads empty -- so the console's
// badge reads "(0)" and no screen that does not test it sees a fault -- and every write is refused.
type noDeletions struct{}

func (noDeletions) DeletionRequests(context.Context, string) ([]db.DeletionRequestRow, error) {
	return nil, nil
}
func (noDeletions) ApproveBusinessDeletion(context.Context, string, uuid.UUID, uuid.UUID) error {
	return db.ErrOperatorRefused
}
func (noDeletions) CancelBusinessDeletion(context.Context, string, uuid.UUID, uuid.UUID) error {
	return db.ErrOperatorRefused
}
func (noDeletions) RenotifyBusinessDeletion(context.Context, string, uuid.UUID, uuid.UUID) error {
	return db.ErrOperatorRefused
}

// fakeDeletions is the rig's deletion store: rows to read, and every write recorded with its pair.
type fakeDeletions struct {
	mu    sync.Mutex
	rows  []db.DeletionRequestRow
	reads int
	calls []string // "approve <tenant> <request>", ...
}

func (f *fakeDeletions) DeletionRequests(context.Context, string) ([]db.DeletionRequestRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads++
	return append([]db.DeletionRequestRow(nil), f.rows...), nil
}

func (f *fakeDeletions) record(what string, tenant, request uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, what+" "+tenant.String()+" "+request.String())
	return nil
}

func (f *fakeDeletions) ApproveBusinessDeletion(_ context.Context, _ string, tenant, request uuid.UUID) error {
	return f.record("approve", tenant, request)
}
func (f *fakeDeletions) CancelBusinessDeletion(_ context.Context, _ string, tenant, request uuid.UUID) error {
	return f.record("cancel", tenant, request)
}
func (f *fakeDeletions) RenotifyBusinessDeletion(_ context.Context, _ string, tenant, request uuid.UUID) error {
	return f.record("renotify", tenant, request)
}

// fakeErasure records the id pairs the surface hands the application side.
type fakeErasure struct {
	mu     sync.Mutex
	erased []string
	sent   []string
}

func (f *fakeErasure) Erase(tenant, request uuid.UUID) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.erased = append(f.erased, tenant.String()+" "+request.String())
}
func (f *fakeErasure) Confirm(tenant, request uuid.UUID) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, tenant.String()+" "+request.String())
}

// deletionRows are one request of each state, tenants and ids distinct.
func deletionRows(now time.Time) (pending, approved, confirming, done db.DeletionRequestRow) {
	day := func(n int32) *int32 { return &n }
	at := func(d time.Duration) *time.Time { x := now.Add(d); return &x }
	mk := func(i int) (uuid.UUID, uuid.UUID) {
		return uuid.MustParse("72000000-0000-4000-8000-00000000000" + strconv.Itoa(i)),
			uuid.MustParse("72000000-0000-4000-8000-0000000000a" + strconv.Itoa(i))
	}
	id, tenant := mk(1)
	pending = db.DeletionRequestRow{ID: id, TenantID: tenant, TenantName: "Pending Ltd", RequestedAt: now.Add(-48 * time.Hour), ConfirmPending: true, DaysLeft: day(28)}
	id, tenant = mk(2)
	approved = db.DeletionRequestRow{ID: id, TenantID: tenant, TenantName: "Approved Ltd", RequestedAt: now.Add(-10 * 24 * time.Hour),
		ApprovedAt: at(-24 * time.Hour), ConfirmPending: true, DaysLeft: day(20)}
	id, tenant = mk(3)
	confirming = db.DeletionRequestRow{ID: id, TenantID: tenant, TenantName: "Confirming Ltd", RequestedAt: now.Add(-20 * 24 * time.Hour),
		ApprovedAt: at(-48 * time.Hour), CompletedAt: at(-time.Hour), ConfirmPending: true, ConfirmAttempts: 2}
	id, tenant = mk(4)
	done = db.DeletionRequestRow{ID: id, TenantID: tenant, TenantName: "Done Ltd", RequestedAt: now.Add(-25 * 24 * time.Hour),
		ApprovedAt: at(-72 * time.Hour), CompletedAt: at(-2 * time.Hour), ConfirmAttempts: 1}
	return
}

// TestOperatorDeletions_RenotifyChoosesTheEffectFromTheRead [H55-o]: "Run the erasure" always calls
// op_renotify_business_deletion with the pair the ticketed read returned; the effect is the read's state's --
// the erasure for an approved open request, the send-only notice for a completed request whose confirmation
// is pending, nothing for any other (a pending or a done one). An id the read does not return is a 404 and
// nothing is called. An approval hands the erasure the pair; a cancellation hands nothing.
func TestOperatorDeletions_RenotifyChoosesTheEffectFromTheRead(t *testing.T) {
	g := newRig(t)
	pending, approved, confirming, done := deletionRows(time.Now())
	g.deletions.rows = []db.DeletionRequestRow{pending, approved, confirming, done}
	live := g.signIn(g.active())
	post := func(id uuid.UUID, what string) *httptest.ResponseRecorder {
		form := url.Values{}
		if what == "approve" || what == "cancel" {
			form.Set("confirm", "yes")
		}
		return g.post("/operator/deletions/"+id.String()+"/"+what, form, live)
	}
	pair := func(r db.DeletionRequestRow) string { return r.TenantID.String() + " " + r.ID.String() }
	for _, c := range []struct {
		row         db.DeletionRequestRow
		erase, send bool
		done        string
	}{
		{approved, true, false, "renotified"}, {confirming, false, true, "renotified"},
		{pending, false, false, "nothing"}, {done, false, false, "nothing"},
	} {
		g.erasure.erased, g.erasure.sent = nil, nil
		w := post(c.row.ID, "renotify")
		if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/operator/deletions?done="+c.done {
			t.Errorf("%s: %d %q", c.row.TenantName, w.Code, w.Header().Get("Location"))
		}
		if (len(g.erasure.erased) == 1 && g.erasure.erased[0] == pair(c.row)) != c.erase || (len(g.erasure.sent) == 1) != c.send ||
			len(g.erasure.erased)+len(g.erasure.sent) > 1 {
			t.Errorf("%s: erased %v sent %v, want erase=%v send=%v", c.row.TenantName, g.erasure.erased, g.erasure.sent, c.erase, c.send)
		}
		if last := g.deletions.calls[len(g.deletions.calls)-1]; last != "renotify "+pair(c.row) {
			t.Errorf("%s: the store's last call is %q, want the read's pair renotified", c.row.TenantName, last)
		}
	}
	calls := len(g.deletions.calls)
	if w := post(uuid.New(), "renotify"); w.Code != http.StatusNotFound || len(g.deletions.calls) != calls {
		t.Errorf("an id the read does not return: %d and %d call(s), want 404 and none", w.Code, len(g.deletions.calls)-calls)
	}
	calls = len(g.deletions.calls)
	if w := g.post("/operator/deletions/"+pending.ID.String()+"/approve", url.Values{}, live); w.Code != http.StatusBadRequest ||
		len(g.deletions.calls) != calls || len(g.erasure.erased) != 0 {
		t.Errorf("an approval without the box: %d, %d store call(s), erased %v; want 400 and nothing", w.Code, len(g.deletions.calls)-calls, g.erasure.erased)
	}
	g.erasure.erased = nil
	if w := post(pending.ID, "approve"); w.Code != http.StatusSeeOther || len(g.erasure.erased) != 1 || g.erasure.erased[0] != pair(pending) {
		t.Errorf("an approval: %d, erased %v, want 303 and the pair handed on", w.Code, g.erasure.erased)
	}
	calls = len(g.deletions.calls)
	if w := g.post("/operator/deletions/"+approved.ID.String()+"/cancel", url.Values{}, live); w.Code != http.StatusBadRequest ||
		len(g.deletions.calls) != calls || !strings.Contains(w.Body.String(), "Cancelling a deletion request can lift") {
		t.Errorf("a cancellation without the box: %d, %d store call(s); want 400, the cancellation's page and nothing", w.Code,
			len(g.deletions.calls)-calls)
	}
	// An oversized form is the operator surface's "That form was too large", not a database refusal (final review).
	calls = len(g.deletions.calls)
	if w := g.post("/operator/deletions/"+pending.ID.String()+"/approve", url.Values{"confirm": {"yes"}, "x": {strings.Repeat("a", 32<<10)}},
		live); w.Code != http.StatusRequestEntityTooLarge || len(g.deletions.calls) != calls ||
		!strings.Contains(w.Body.String(), "That form was too large") {
		t.Errorf("an oversized form: %d, %d store call(s); want 413, the too-large page and nothing", w.Code, len(g.deletions.calls)-calls)
	}
	g.erasure.erased = nil
	if w := post(approved.ID, "cancel"); w.Code != http.StatusSeeOther || len(g.erasure.erased) != 0 {
		t.Errorf("a cancellation: %d, erased %v, want 303 and nothing handed on", w.Code, g.erasure.erased)
	}
	// The list names each row's state and offers the actions it allows.
	body := g.get("/operator/deletions", live).Body.String()
	for _, want := range []string{"Waiting for approval — 28 days left", "Approved, not completed — 20 days left",
		"Completed, confirmation not sent (2 of 5 tries)", "Run the erasure", "Approve and suspend",
		"Cancel this deletion request"} {
		if !strings.Contains(body, want) {
			t.Errorf("the list does not say %q", want)
		}
	}
	if strings.Contains(body, "/operator/deletions/"+done.ID.String()+"/") {
		t.Error("a done request offers an action")
	}
}

// TestOperatorDeletions_TheErasureNoticeIsNilSafe [H55-o]: New takes a nil notice, and the default it puts in
// its place does nothing and does not panic.
func TestOperatorDeletions_TheErasureNoticeIsNilSafe(t *testing.T) {
	e := operator.ErasureOrNoneForTest(nil)
	if e == nil {
		t.Fatal("erasureOrNone(nil) is nil")
	}
	e.Erase(uuid.New(), uuid.New())
	e.Confirm(uuid.New(), uuid.New())
	// A built notice is kept as given.
	f := &fakeErasure{}
	if got := operator.ErasureOrNoneForTest(f); got != operator.ErasureNotice(f) {
		t.Fatal("erasureOrNone replaced a built notice")
	}
}

// TestOperatorDeletions_TheConsoleBadgeCountsTheOpenRequests: the console's badge counts the requests
// waiting for approval and the approved, not completed ones, and the oldest open one's age in days.
func TestOperatorDeletions_TheConsoleBadgeCountsTheOpenRequests(t *testing.T) {
	g := newRig(t)
	pending, approved, confirming, done := deletionRows(time.Now())
	g.deletions.rows = []db.DeletionRequestRow{pending, approved, confirming, done}
	live := g.signIn(g.active())
	body := g.get("/operator", live).Body.String()
	if !strings.Contains(body, "Deletion requests (2 — oldest 10 days)") {
		t.Errorf("the console's badge is not \"Deletion requests (2 — oldest 10 days)\": %s", body)
	}
}

// TestOperatorHeaders_TheDeletionClassesCarryThePolicy drives classes C272..C282 (op8r5's table).
func TestOperatorHeaders_TheDeletionClassesCarryThePolicy(t *testing.T) {
	g := newRig(t)
	pending, approved, _, _ := deletionRows(time.Now())
	g.deletions.rows = []db.DeletionRequestRow{pending, approved}
	ad := &addrs{}
	last := &driveLog{}
	send := func(r req) *httptest.ResponseRecorder {
		if r.remote == "" {
			r.remote = ad.next() + ":1"
		}
		r.host = opHost
		*last = driveLog{r.method, r.path}
		return g.do(hostileDrive(r))
	}
	live := g.signIn(g.active())
	post := func(path string, form url.Values) func() *httptest.ResponseRecorder {
		return func() *httptest.ResponseRecorder {
			return send(req{method: http.MethodPost, path: path, form: form, origin: opOrigin, cookies: []*http.Cookie{live}})
		}
	}
	confirm := url.Values{"confirm": {"yes"}}
	wrong := func(method, path string) func() *httptest.ResponseRecorder {
		return func() *httptest.ResponseRecorder {
			return send(req{method: method, path: path, origin: opOrigin, form: url.Values{}, cookies: []*http.Cookie{live}})
		}
	}
	p, a := "/operator/deletions/"+pending.ID.String(), "/operator/deletions/"+approved.ID.String()
	classes := []headerClass{
		{"C272 the list", 200, func() *httptest.ResponseRecorder {
			return send(req{method: http.MethodGet, path: "/operator/deletions", cookies: []*http.Cookie{live},
				header: map[string]string{"Sec-Fetch-Site": "same-origin"}})
		}},
		{"C273 approve", 303, post(p+"/approve", confirm)},
		{"C274 cancel", 303, post(p+"/cancel", confirm)},
		{"C275 renotify", 303, post(a+"/renotify", url.Values{})},
		{"C276 POST on the list", 405, wrong(http.MethodPost, "/operator/deletions")},
		{"C277 GET on approve", 405, wrong(http.MethodGet, p+"/approve")},
		{"C278 GET on cancel", 405, wrong(http.MethodGet, p+"/cancel")},
		{"C279 GET on renotify", 405, wrong(http.MethodGet, p+"/renotify")},
		{"C280 approve, an unknown id", 404, post("/operator/deletions/"+uuid.NewString()+"/approve", confirm)},
		{"C281 approve, the box not ticked", 400, post(p+"/approve", url.Values{})},
		{"C282 cancel, the box not ticked", 400, post(p+"/cancel", url.Values{})},
	}
	if scripted := runHeaderClasses(t, classes, last); len(scripted) != 0 {
		t.Errorf("classes %v loaded a script, want none", scripted)
	}
	for i, c := range classes {
		if !strings.HasPrefix(c.name, "C"+strconv.Itoa(272+i)+" ") {
			t.Fatalf("PREMISE: class %d is named %q", 272+i, c.name)
		}
	}
}
