package handler

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/test/fixtures"
)

// markingActor marks a transaction the way adminauth.Actor does (tappa.admin_actor, transaction-local), for a test
// that calls the domain directly rather than through a signed-in panel request.
type markingActor struct{ tenant, admin uuid.UUID }

func (a markingActor) TenantID() uuid.UUID    { return a.tenant }
func (a markingActor) AdminUserID() uuid.UUID { return a.admin }
func (a markingActor) Mark(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `SELECT set_config('tappa.admin_actor', $1, true)`, a.admin.String())
	return err
}

// --- M17-07: the archive and the way back, over real HTTP and real Postgres ------------------------------------

// unarchiveDB* tests below (and the tap E2E after them) are the card's acceptance criteria: the confirmation gate
// enforced on the server, #3b, the address collision as a sentence, the last working day, the old phone and links
// dead after an unarchive, and an approved request that was never collected dying with its invitation.

// ufExec runs one statement as tappa_app in the panel business's context.
func ufExec(t *testing.T, p *panelHarness, sql string, args ...any) {
	t.Helper()
	if err := p.data.WithTenant(context.Background(), p.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, sql, args...)
		return err
	}); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

// ufRow reads the person's status and termination date ("" for NULL).
func ufRow(t *testing.T, p *panelHarness, employee uuid.UUID) (status, termination string) {
	t.Helper()
	if err := p.data.WithTenant(context.Background(), p.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT status, coalesce(termination_date::text, '') FROM employees WHERE tenant_id = $1 AND id = $2`,
			p.tenantID, employee).Scan(&status, &termination)
	}); err != nil {
		t.Fatal(err)
	}
	return status, termination
}

// ufWarning opens the person's card on the named confirmation step and returns the minted value and the page.
func ufWarning(t *testing.T, p *panelHarness, employee uuid.UUID, step string) (string, string) {
	t.Helper()
	_, page := p.get(t, employeesHref+"?manage="+employee.String()+"&confirm="+step)
	return confirmTokenIn(t, page), page
}

// ufArchive walks the panel's archive -- the warning, then the POST with the last working day ("" = the form's
// default left empty) -- and returns where it landed.
func ufArchive(t *testing.T, p *panelHarness, employee uuid.UUID, day string) string {
	t.Helper()
	token, _ := ufWarning(t, p, employee, "deactivate")
	res, _ := p.post(t, employeeDeactivateHref, url.Values{"id": {employee.String()}, confirmField: {token}, "termination_date": {day}})
	return res.Header.Get("Location")
}

func ufFlat(s string) string { return strings.Join(strings.Fields(s), " ") }

// ufClearOfMidnight is how far from Malta's midnight a test that compares the archive's last working day with its own
// today starts (fixtures.StayClearOf): a harness, a sign-in and a few presses, far below the bound.
const ufClearOfMidnight = 2 * time.Minute

// ufStayClearOfMidnight keeps the test inside one Malta day: the panel stamps and refuses by its own today.
func ufStayClearOfMidnight(t *testing.T) {
	t.Helper()
	malta, err := time.LoadLocation("Europe/Malta")
	if err != nil {
		t.Fatal(err)
	}
	if waited := fixtures.StayClearOf(fixtures.Midnight, ufClearOfMidnight, malta); waited > 0 {
		t.Logf("waited %v past Malta's midnight", waited)
	}
}

// TestPanelUnarchiveDB_TheGateIsEnforcedOnTheServer: an archived person's card offers "Bring them back"; a POST
// without the warning's value, or with a forged one, writes nothing; the confirmed POST brings them back as
// 'invited' with the date cleared, their phone signed out and one trail row naming the signed-in admin; the same
// value spent again (the cookie re-printed, what a script does) finds nobody archived -- not-archived, no second
// row (the gate's second defence, confirminventory_test.go).
func TestPanelUnarchiveDB_TheGateIsEnforcedOnTheServer(t *testing.T) {
	ufStayClearOfMidnight(t)
	p := newPanelHarness(t)
	_, _, employee := seedPanelPerson(t, p, p.tenantID, "Maria Borg", "active")
	seedLiveSessions(t, p, p.tenantID, employee, 1)
	p.signIn(t)
	if loc := ufArchive(t, p, employee, ""); !strings.Contains(loc, "done=deactivated") {
		t.Fatalf("the archive landed on %q", loc)
	}
	malta, err := time.LoadLocation("Europe/Malta")
	if err != nil {
		t.Fatal(err)
	}
	if status, termination := ufRow(t, p, employee); status != "deactivated" || termination != time.Now().In(malta).Format("2006-01-02") {
		t.Fatalf("after the archive: %q, last working day %q; want deactivated, today in the business's zone", status, termination)
	}

	_, card := p.get(t, employeesHref+"?manage="+employee.String())
	if !strings.Contains(card, ">Bring them back</a>") || !strings.Contains(card, "confirm=unarchive") {
		t.Fatalf("the archived person's card offers no way back:\n%s", card)
	}

	for _, c := range []struct {
		what  string
		value string
	}{{"no value", ""}, {"a forged value", "not-the-token"}} {
		if c.value != "" {
			p.setCookie(t, adminConfirmCookieName, c.value)
		}
		res, _ := p.post(t, employeeUnarchiveHref, url.Values{"id": {employee.String()}, confirmField: {c.value}})
		if loc := res.Header.Get("Location"); !strings.Contains(loc, "problem=unarchive-confirm-required") {
			t.Errorf("%s: landed on %q, want problem=unarchive-confirm-required", c.what, loc)
		}
		if status, _ := ufRow(t, p, employee); status != "deactivated" {
			t.Fatalf("%s brought the person back (%q)", c.what, status)
		}
	}

	token, warning := ufWarning(t, p, employee, "unarchive")
	for _, want := range []string{"Bringing Maria Borg back signs their phones out and cancels every activation link",
		"they need a new activation link", "Yes, bring them back"} {
		if !strings.Contains(ufFlat(warning), want) {
			t.Errorf("the warning does not say %q", want)
		}
	}
	form := url.Values{"id": {employee.String()}, confirmField: {token}}
	res, _ := p.post(t, employeeUnarchiveHref, form)
	if loc := res.Header.Get("Location"); !strings.Contains(loc, "done=unarchived") {
		t.Fatalf("the confirmed unarchive landed on %q", loc)
	}
	if status, termination := ufRow(t, p, employee); status != "invited" || termination != "" {
		t.Errorf("after the unarchive: %q, last working day %q; want invited, cleared", status, termination)
	}
	if live := panelLiveSessions(t, p, p.tenantID, employee); live != 0 {
		t.Errorf("%d live session(s) after the unarchive, want 0", live)
	}
	if rows := employeeAuditRows(t, p, tenant.ActionEmployeeUnarchived, employee); rows != 1 {
		t.Fatalf("%d employee.unarchived rows, want 1", rows)
	}
	_, after := p.get(t, res.Header.Get("Location"))
	if !strings.Contains(ufFlat(after), "Maria Borg is back on the roster.") {
		t.Errorf("the page after the unarchive does not say so")
	}

	p.setCookie(t, adminConfirmCookieName, token)
	res, _ = p.post(t, employeeUnarchiveHref, form)
	if loc := res.Header.Get("Location"); !strings.Contains(loc, "problem=not-archived") {
		t.Errorf("the replayed unarchive landed on %q, want problem=not-archived", loc)
	}
	if rows := employeeAuditRows(t, p, tenant.ActionEmployeeUnarchived, employee); rows != 1 {
		t.Errorf("trail rows went 1 -> %d on a replay", rows)
	}
}

// TestPanelUnarchiveDB_AnIntegrationsRowIsNeitherOfferedNorBroughtBack (#3b): an archived row with an external ref
// is drawn a sentence instead of the button and its warning mints nothing; a value minted BEFORE the ref was set
// (the integration bound the row meanwhile) is refused by the domain with its own sentence, and nothing is written.
func TestPanelUnarchiveDB_AnIntegrationsRowIsNeitherOfferedNorBroughtBack(t *testing.T) {
	p := newPanelHarness(t)
	_, _, employee := seedPanelPerson(t, p, p.tenantID, "Ref Person", "active")
	p.signIn(t)
	if loc := ufArchive(t, p, employee, ""); !strings.Contains(loc, "done=deactivated") {
		t.Fatalf("the archive landed on %q", loc)
	}
	token, _ := ufWarning(t, p, employee, "unarchive")
	if token == "" {
		t.Fatal("PREMISE: the unbound row's warning minted nothing")
	}
	ufExec(t, p, `UPDATE employees SET external_ref = $3 WHERE tenant_id = $1 AND id = $2`, p.tenantID, employee, "M1707-"+employee.String()[:8])

	_, card := p.get(t, employeesHref+"?manage="+employee.String())
	if strings.Contains(card, ">Bring them back</a>") || !strings.Contains(ufFlat(card), "Your connected system manages this person.") {
		t.Errorf("an integration's row: the button drawn or the sentence missing")
	}
	// The card's warning step mints nothing for it -- so this page carries no value.
	_, page := p.get(t, employeesHref+"?manage="+employee.String()+"&confirm=unarchive")
	if strings.Contains(page, "Yes, bring them back") {
		t.Errorf("an integration's row was drawn the confirmation")
	}

	p.setCookie(t, adminConfirmCookieName, token)
	res, _ := p.post(t, employeeUnarchiveHref, url.Values{"id": {employee.String()}, confirmField: {token}})
	if loc := res.Header.Get("Location"); !strings.Contains(loc, "problem=unarchive-external-ref") {
		t.Fatalf("the POST on an integration's row landed on %q", loc)
	}
	_, refused := p.get(t, res.Header.Get("Location"))
	if !strings.Contains(ufFlat(refused), "Your connected system manages this person, so they come back through it") {
		t.Errorf("the refusal's page does not carry its sentence")
	}
	if status, _ := ufRow(t, p, employee); status != "deactivated" {
		t.Errorf("the refused unarchive left %q", status)
	}
	if rows := employeeAuditRows(t, p, tenant.ActionEmployeeUnarchived, employee); rows != 0 {
		t.Errorf("%d trail rows after a refusal", rows)
	}
}

// TestPanelUnarchiveDB_AnAddressTakenSinceIsASentence: another live row took the archived person's address meanwhile;
// the confirmed unarchive answers a sentence (a 303 to problem=unarchive-email-taken, never a 500), and nothing is
// written: still archived, the phone still signed in, no trail row.
func TestPanelUnarchiveDB_AnAddressTakenSinceIsASentence(t *testing.T) {
	p := newPanelHarness(t)
	venue, _, employee := seedPanelPerson(t, p, p.tenantID, "Address Person", "active")
	address := "m1707-" + employee.String()[:8] + "@example.test"
	ufExec(t, p, `UPDATE employees SET email = $3 WHERE tenant_id = $1 AND id = $2`, p.tenantID, employee, address)
	seedLiveSessions(t, p, p.tenantID, employee, 1)
	p.signIn(t)
	if loc := ufArchive(t, p, employee, ""); !strings.Contains(loc, "done=deactivated") {
		t.Fatalf("the archive landed on %q", loc)
	}
	ufExec(t, p, `INSERT INTO employees (tenant_id, location_id, full_name, email) VALUES ($1, $2, 'Address Holder', $3)`, p.tenantID, venue, address)
	token, _ := ufWarning(t, p, employee, "unarchive")
	res, _ := p.post(t, employeeUnarchiveHref, url.Values{"id": {employee.String()}, confirmField: {token}})
	if res.StatusCode != http.StatusSeeOther || !strings.Contains(res.Header.Get("Location"), "problem=unarchive-email-taken") {
		t.Fatalf("the collision answered %d %q", res.StatusCode, res.Header.Get("Location"))
	}
	_, page := p.get(t, res.Header.Get("Location"))
	if !strings.Contains(ufFlat(page), "Somebody else in this business uses their email address now.") {
		t.Errorf("the collision's page does not carry its sentence")
	}
	if status, _ := ufRow(t, p, employee); status != "deactivated" {
		t.Errorf("the refused unarchive left %q", status)
	}
	if live := panelLiveSessions(t, p, p.tenantID, employee); live != 1 {
		t.Errorf("%d live session(s) after a refused unarchive, want the 1 untouched", live)
	}
	if rows := employeeAuditRows(t, p, tenant.ActionEmployeeUnarchived, employee); rows != 0 {
		t.Errorf("%d trail rows after a refusal", rows)
	}
}

// TestPanelArchiveDB_TheLastWorkingDay: the warning carries the date field (today, and no later); a day after
// today, and text that is no date, are refused with their sentences and nothing written; a past day is written.
func TestPanelArchiveDB_TheLastWorkingDay(t *testing.T) {
	ufStayClearOfMidnight(t)
	p := newPanelHarness(t)
	_, _, employee := seedPanelPerson(t, p, p.tenantID, "Day Person", "active")
	p.signIn(t)
	_, warning := ufWarning(t, p, employee, "deactivate")
	malta, err := time.LoadLocation("Europe/Malta")
	if err != nil {
		t.Fatal(err)
	}
	today := time.Now().In(malta).Format("2006-01-02")
	if !strings.Contains(warning, `name="termination_date" value="`+today+`" max="`+today+`"`) {
		t.Errorf("the warning's date field is not today (%s) with today as its ceiling", today)
	}
	for _, c := range []struct{ day, word string }{
		{time.Now().In(malta).AddDate(0, 0, 2).Format("2006-01-02"), "termination-in-future"},
		{"15/12/2026", "bad-termination-date"},
	} {
		if loc := ufArchive(t, p, employee, c.day); !strings.Contains(loc, "problem="+c.word) {
			t.Errorf("%q landed on %q, want problem=%s", c.day, loc, c.word)
		}
		if status, _ := ufRow(t, p, employee); status != "active" {
			t.Fatalf("a refused day archived the person (%q)", status)
		}
	}
	if loc := ufArchive(t, p, employee, "2026-03-02"); !strings.Contains(loc, "done=deactivated") {
		t.Fatalf("a past day landed on %q", loc)
	}
	if _, termination := ufRow(t, p, employee); termination != "2026-03-02" {
		t.Errorf("the past day wrote %q", termination)
	}
}

// TestUnarchiveE2E_TheOldPhoneAndTheOldLinksAreDeadAndANewLinkActivates is the card's first criterion, end to end
// over real HTTP: a person activates on phone A; a second link is issued and consented in browser B (an old
// activation binding); they are archived -- phone A's tap is still REFUSED AND RECORDED (§5 row 4, ADR 0010 §1) --
// and brought back. Then phone A's next tap goes to the activation page and writes NO transactions row; the second
// link's code opens nothing and browser B's binding does not activate; a NEW link does, and the person is active.
func TestUnarchiveE2E_TheOldPhoneAndTheOldLinksAreDeadAndANewLinkActivates(t *testing.T) {
	h := newHarness(t, "invited")
	phoneA := h.client(t)
	h.consent(t, phoneA, h.issue(t))
	if _, page := h.tapWith(t, phoneA, h.nextTap(t)); !strings.Contains(page, "Activation complete") {
		t.Fatalf("PREMISE: phone A did not activate:\n%s", page)
	}
	h.assertEmployeeStatus(t, "active")
	oldCode := h.issue(t)
	browserB := h.client(t)
	h.consent(t, browserB, oldCode)

	staff, err := tenant.NewStaff(h.data, h.trail, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	owner := tapOwner(t, h.tapHarness)
	actor := markingActor{h.tenantID, owner}
	if _, err := staff.Deactivate(context.Background(), tenant.DeactivateCommand{TenantID: h.tenantID, EmployeeID: h.employeeID,
		ActorID: owner, Actor: actor}); err != nil {
		t.Fatalf("Deactivate: %v", err)
	}
	archivedTap := h.countFor(t, h.employeeID)
	_, tapPage := h.tapWith(t, phoneA, h.nextTap(t))
	ctx := regexp.MustCompile(`name="ctx" value="([^"]+)"`).FindStringSubmatch(tapPage)
	if len(ctx) != 2 {
		t.Fatalf("the archived person's phone was not shown the tap page:\n%s", tapPage)
	}
	checkin, err := phoneA.PostForm(h.server.URL+"/api/checkin", url.Values{"ctx": {ctx[1]}})
	if err != nil {
		t.Fatal(err)
	}
	body(t, checkin)
	if h.countFor(t, h.employeeID) != archivedTap+1 {
		t.Fatal("the archived person's tap was not recorded (§5 row 4)")
	}
	if v := h.lastRecord(t, h.employeeID).Verdict; v != "reject" {
		t.Fatalf("the archived person's tap was %q, want reject", v)
	}

	if _, err := staff.Unarchive(context.Background(), tenant.UnarchiveCommand{TenantID: h.tenantID, EmployeeID: h.employeeID,
		ActorID: owner, Actor: actor}); err != nil {
		t.Fatalf("Unarchive: %v", err)
	}
	h.assertEmployeeStatus(t, "invited")

	before := h.countFor(t, h.employeeID)
	res, _ := h.tapWith(t, phoneA, h.nextTap(t))
	if res.StatusCode != http.StatusSeeOther || !strings.HasPrefix(res.Header.Get("Location"), "/activate") {
		t.Errorf("phone A's tap after the unarchive answered %d %q, want a redirect to activation", res.StatusCode, res.Header.Get("Location"))
	}
	if got := h.countFor(t, h.employeeID); got != before {
		t.Errorf("phone A's tap after the unarchive wrote %d transactions row(s), want none", got-before)
	}
	// The old code opens nothing: a fresh browser cannot reach the consent step with it.
	fresh := h.client(t)
	if _, err := fresh.Get(h.server.URL + "/activate?code=" + url.QueryEscape(oldCode)); err != nil {
		t.Fatal(err)
	}
	if page := h.getBody(t, fresh, "/activate?step=1"); strings.Contains(page, `name="consent"`) {
		t.Errorf("the old code still opens the consent step")
	}
	// Browser B's old binding does not activate.
	if _, page := h.tapWith(t, browserB, h.nextTap(t)); strings.Contains(page, "Activation complete") {
		t.Errorf("the old activation binding activated the person")
	}
	h.assertEmployeeStatus(t, "invited")

	// A NEW link activates -- and its consent step is drawn, the control for the old code's absent form above.
	phoneC := h.client(t)
	newCode := h.issue(t)
	if _, err := phoneC.Get(h.server.URL + "/activate?code=" + url.QueryEscape(newCode)); err != nil {
		t.Fatal(err)
	}
	if page := h.getBody(t, phoneC, "/activate?step=1"); !strings.Contains(page, `name="consent"`) {
		t.Fatalf("PREMISE: a live link's consent step carries no consent field:\n%s", page)
	}
	h.consent(t, phoneC, newCode)
	if _, page := h.tapWith(t, phoneC, h.nextTap(t)); !strings.Contains(page, "Activation complete") {
		t.Fatalf("a new link did not activate:\n%s", page)
	}
	h.assertEmployeeStatus(t, "active")
}

// TestNFCLessDB_AnApprovedUncollectedRequestDiesWithTheUnarchive (#3a, the card's pin): a manager approved a phone's
// request and the phone never collected it; the person was archived and brought back. Withdrawing open requests
// does not close an APPROVED one -- its invitation's cancel does: collecting consumes the invitation in the same
// transaction, and a cancelled one cannot be consumed. So the collection fails: no activation, no session.
func TestNFCLessDB_AnApprovedUncollectedRequestDiesWithTheUnarchive(t *testing.T) {
	h := newNFCLessHarness(t)
	c, _ := h.consented(t)
	h.ask(t, c)
	reqID, _ := h.request(t)
	admin := h.manager(t, h.tenantID, "m1707-"+uuid.NewString()+"@iso.example")
	if _, err := h.staff.DecideApproval(context.Background(), tenant.DecideApprovalCommand{
		TenantID: h.tenantID, RequestID: reqID, ActorID: admin, Approve: true,
	}); err != nil {
		t.Fatalf("approve: %v", err)
	}
	if got := h.approvalState(t, c); got != "approved" {
		t.Fatalf("PREMISE: the request is %q, want approved", got)
	}
	// The form token is taken while the request still waits to be collected, so the POST below is the one a phone
	// (or a script) holding the page sends after the unarchive -- the server's refusal, not the page's.
	csrf := formToken(t, h.getBody(t, c, ActivationApprovalPath))
	actor := markingActor{h.tenantID, admin}
	if _, err := h.staff.Deactivate(context.Background(), tenant.DeactivateCommand{TenantID: h.tenantID, EmployeeID: h.employeeID,
		ActorID: admin, Actor: actor}); err != nil {
		t.Fatalf("Deactivate: %v", err)
	}
	out, err := h.staff.Unarchive(context.Background(), tenant.UnarchiveCommand{TenantID: h.tenantID, EmployeeID: h.employeeID,
		ActorID: admin, Actor: actor})
	if err != nil {
		t.Fatalf("Unarchive: %v", err)
	}
	if out.Invites != 1 || out.ActivationRequests != 0 {
		t.Errorf("Unarchive answered %+v, want the invitation cancelled and no OPEN request (the approved one is not open)", out)
	}
	h.assertCount(t, `SELECT count(*) FROM activation_requests WHERE tenant_id = $1 AND employee_id = $2 AND decision = 'approved' AND collected_at IS NULL`,
		1, "PREMISE: the approved request itself is untouched")

	if page := h.getBody(t, c, ActivationApprovalPath); strings.Contains(page, `action="`+ActivationApprovalCollectPath+`"`) {
		t.Errorf("the approval page still offers the collection after the unarchive")
	}
	resp, err := c.PostForm(h.server.URL+ActivationApprovalCollectPath, url.Values{"csrf": {csrf}})
	if err != nil {
		t.Fatal(err)
	}
	if page := body(t, resp); strings.Contains(page, "Activation complete") {
		t.Fatal("the approved request was collected after the unarchive")
	}
	h.assertEmployeeStatus(t, "invited")
	h.assertLiveSessionCount(t, 0)
	h.assertCount(t, `SELECT count(*) FROM activation_requests WHERE tenant_id = $1 AND employee_id = $2 AND collected_at IS NOT NULL`, 0, "collected requests")
}
