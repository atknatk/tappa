package handler

// managerlink_db_test.go -- M17-51 (ADR 0037 §4, §6, §10 T148-4) end to end: the panel harness (its rule writer is
// the fakeScribe double, which permits unless a test hands it one that refuses), the real tenant.Staff and the real
// Memberships over the real pool, flag on. The owner's link screen and its gate, a manager's 403 and
// its trail row, the three presses a linked manager used to shed their link with, linking and unlinking while the
// business is suspended, "Invite as manager" and the panel home's band.

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/domain/tenant"
)

// linkWorld is a flag-on panel with its owner signed in, a manager membership, and an employee row with an address.
type linkWorld struct {
	p        *panelHarness
	venue    uuid.UUID
	manager  uuid.UUID
	row      uuid.UUID
	rowEmail string
}

func newLinkWorld(t *testing.T, label string) *linkWorld {
	t.Helper()
	p := membersHarness(t, label)
	venue, _, row := seedPanelPerson(t, p, p.tenantID, "Mia Row", "active")
	w := &linkWorld{p: p, venue: venue, row: row, rowEmail: "mia-row-" + uuid.NewString()[:8] + "@staff.example"}
	w.exec(t, `UPDATE employees SET email = $2 WHERE id = $1`, row, w.rowEmail)
	w.manager = p.addMember(t, p.tenantID, "manager", "Mia Manager")
	return w
}

func (w *linkWorld) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if err := w.p.data.WithTenant(context.Background(), w.p.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		_, e := tx.Exec(ctx, sql, args...)
		return e
	}); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func (w *linkWorld) linkOf(t *testing.T, row uuid.UUID) *uuid.UUID {
	t.Helper()
	var out *uuid.UUID
	if err := w.p.data.WithTenant(context.Background(), w.p.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT admin_user_id FROM employees WHERE tenant_id = $1 AND id = $2`, w.p.tenantID, row).Scan(&out)
	}); err != nil {
		t.Fatalf("read the link: %v", err)
	}
	return out
}

func (w *linkWorld) link(t *testing.T, member, row uuid.UUID) (*http.Response, string) {
	t.Helper()
	return w.p.post(t, managersLinkHref, url.Values{"member_id": {member.String()}, "employee_id": {row.String()}, "confirm": {"yes"}})
}

func (w *linkWorld) unlink(t *testing.T, row uuid.UUID) (*http.Response, string) {
	t.Helper()
	return w.p.post(t, managersUnlinkHref, url.Values{"employee_id": {row.String()}})
}

// asLinkedManager links the harness's own login to row as the owner, gives the business a second owner, demotes the
// harness's login to an 'all' manager and signs it in again: from here the harness is a linked head-office manager.
func (w *linkWorld) asLinkedManager(t *testing.T, row uuid.UUID) {
	t.Helper()
	if res, _ := w.link(t, w.p.adminID, row); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("the owner links their own login: %d", res.StatusCode)
	}
	w.p.addMember(t, w.p.tenantID, "owner", "Second Owner")
	w.exec(t, `UPDATE admin_users SET role = 'manager' WHERE id = $1`, w.p.adminID)
	w.p = w.p.anotherBrowser(t)
	w.p.signInTo(t, w.p.tenantID)
}

// TestManagerLinkDB_TheOwnerLinksFromTheConfirmationAndUnlinks (ADR 0037 §4): the Managers page lists the manager as
// "Not linked" (and in the not-linked view); the link screen lists the employee and its confirmation shows both
// sides' names and addresses and the self-decision count; a press without the tick writes nothing; with it the row
// is linked, the actor row and the database's row are written, the page says "Linked to", the not-linked view drops
// the manager; Unlink clears it.
func TestManagerLinkDB_TheOwnerLinksFromTheConfirmationAndUnlinks(t *testing.T) {
	w := newLinkWorld(t, "M17-51 Link")
	p := w.p
	_, page := p.get(t, managersHref)
	pick := managersLinkHref + "?member=" + w.manager.String()
	if !strings.Contains(page, "Not linked") || !strings.Contains(page, pick) {
		t.Fatalf("the Managers page does not offer the manager's link")
	}
	if _, view := p.get(t, managersHref+"?view=not-linked"); !strings.Contains(view, "Mia Manager") {
		t.Error("the not-linked view does not list the manager")
	}
	_, pickPage := p.get(t, pick)
	if !strings.Contains(pickPage, "Mia Row") || !strings.Contains(pickPage, w.row.String()) {
		t.Fatal("the link screen does not list the employee")
	}
	res, confirm := p.get(t, pick+"&employee="+w.row.String())
	var memberEmail string
	if err := p.data.WithTenant(context.Background(), p.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT email FROM admin_users WHERE id = $1`, w.manager).Scan(&memberEmail)
	}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Mia Manager", memberEmail, "Mia Row", w.rowEmail, "has never decided their own records", "Yes, this employee is this person"} {
		if res.StatusCode != http.StatusOK || !strings.Contains(confirm, want) {
			t.Errorf("the confirmation (%d) does not show %q", res.StatusCode, want)
		}
	}

	if res, _ := p.post(t, managersLinkHref, url.Values{"member_id": {w.manager.String()}, "employee_id": {w.row.String()}}); res.StatusCode != http.StatusSeeOther ||
		!strings.HasPrefix(res.Header.Get("Location"), managersLinkHref) {
		t.Errorf("a press without the tick: %d %q, want the confirmation again", res.StatusCode, res.Header.Get("Location"))
	}
	if got := w.linkOf(t, w.row); got != nil {
		t.Fatalf("a press without the tick linked the row to %s", *got)
	}

	res, _ = w.link(t, w.manager, w.row)
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != managersHref+"?done=linked" {
		t.Fatalf("link: %d %q", res.StatusCode, res.Header.Get("Location"))
	}
	if got := w.linkOf(t, w.row); got == nil || *got != w.manager {
		t.Fatalf("after the link the row is linked to %v", got)
	}
	if n := len(tenantRows(t, ownerPoolForTest(t), p.tenantID, tenant.ActionManagerLinkSet)); n != 1 {
		t.Errorf("%d %s rows, want 1", n, tenant.ActionManagerLinkSet)
	}
	if rows := tenantRows(t, ownerPoolForTest(t), p.tenantID, "employee.manager_link_changed"); len(rows) != 1 {
		t.Errorf("%d employee.manager_link_changed rows, want 1", len(rows))
	}
	_, page = p.get(t, managersHref+"?done=linked")
	if !strings.Contains(page, "Linked to <span class=\"font-bold text-ink\">Mia Row</span>") || !strings.Contains(page, "cannot decide their own records") {
		t.Error("after the link the Managers page does not say so")
	}
	if _, view := p.get(t, managersHref+"?view=not-linked"); strings.Contains(view, "Mia Manager") {
		t.Error("the not-linked view still lists the linked manager")
	}

	res, _ = w.unlink(t, w.row)
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != managersHref+"?done=unlinked" {
		t.Fatalf("unlink: %d %q", res.StatusCode, res.Header.Get("Location"))
	}
	if got := w.linkOf(t, w.row); got != nil {
		t.Fatalf("after the unlink the row is linked to %s", *got)
	}
}

// TestManagerLinkDB_NotLinkedIsComputedOverTheActiveRow (ADR 0037 §10 T148-4): a login linked only to a deactivated
// row is "Not linked" on the Managers page and in its not-linked view.
func TestManagerLinkDB_NotLinkedIsComputedOverTheActiveRow(t *testing.T) {
	w := newLinkWorld(t, "M17-51 Active")
	if res, _ := w.link(t, w.manager, w.row); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("link: %d", res.StatusCode)
	}
	// M17-07: a linked row's archive needs an actor (00137), so the owner archives it the product's way.
	if loc := ufArchive(t, w.p, w.row, ""); !strings.Contains(loc, "done=deactivated") {
		t.Fatalf("the owner's archive of the linked row landed on %q", loc)
	}
	if _, view := w.p.get(t, managersHref+"?view=not-linked"); !strings.Contains(view, "Mia Manager") {
		t.Error("a login linked only to a deactivated row is not in the not-linked view")
	}
}

// TestManagerLinkDB_AManagerIs403AndLeavesATrail: a manager (head office) gets 403 on the link screen and on both
// presses; each refusal leaves one employee.manager_link_refused row naming the act and the role, nothing else; the
// row is not linked.
//
// MUTATION (measured, M17-51, overlay): mayLink's && turned into || -> the manager's GET answers 200, red.
func TestManagerLinkDB_AManagerIs403AndLeavesATrail(t *testing.T) {
	w := newLinkWorld(t, "M17-51 Refused")
	w.p.addMember(t, w.p.tenantID, "owner", "Second Owner")
	w.exec(t, `UPDATE admin_users SET role = 'manager' WHERE id = $1`, w.p.adminID)
	w.p = w.p.anotherBrowser(t)
	w.p.signInTo(t, w.p.tenantID)

	if res, _ := w.p.get(t, managersLinkHref+"?member="+w.manager.String()); res.StatusCode != http.StatusForbidden {
		t.Errorf("GET the link screen as a manager: %d, want 403", res.StatusCode)
	}
	if res, _ := w.link(t, w.manager, w.row); res.StatusCode != http.StatusForbidden {
		t.Errorf("POST link as a manager: %d, want 403", res.StatusCode)
	}
	if res, _ := w.unlink(t, w.row); res.StatusCode != http.StatusForbidden {
		t.Errorf("POST unlink as a manager: %d, want 403", res.StatusCode)
	}
	if got := w.linkOf(t, w.row); got != nil {
		t.Fatalf("the manager's press linked the row to %s", *got)
	}
	rows := tenantRows(t, ownerPoolForTest(t), w.p.tenantID, ActionManagerLinkRefused)
	if len(rows) != 3 {
		t.Fatalf("%d %s rows, want 3", len(rows), ActionManagerLinkRefused)
	}
	for i, act := range []string{"read", "link", "unlink"} {
		if rows[i].actor != w.p.adminID.String() || !strings.Contains(rows[i].detail, `"act": "`+act+`"`) || !strings.Contains(rows[i].detail, `"role": "manager"`) {
			t.Errorf("refusal row %d: actor %s detail %s, want this manager, act %s", i, rows[i].actor, rows[i].detail, act)
		}
	}
}

// TestManagerLinkDB_TheThreePressesAreClosedForALinkedManager (ADR 0037 §6): a linked head-office manager cannot
// deactivate their own linked row (problem=own-linked-row, the row stays, one refusal row), cannot add a row with a
// panel login's address (the sentence on the form, no row, one refusal row), and their own hand-typed hours are
// written 'flag' (M17-50). CONTROL: the same manager adds with another address.
func TestManagerLinkDB_TheThreePressesAreClosedForALinkedManager(t *testing.T) {
	w := newLinkWorld(t, "M17-51 Three")
	w.asLinkedManager(t, w.row)
	p := w.p

	_, page := p.get(t, employeesHref+"?manage="+w.row.String()+"&confirm=deactivate")
	res, _ := p.post(t, employeeDeactivateHref, url.Values{"id": {w.row.String()}, confirmField: {confirmTokenIn(t, page)}})
	if loc := res.Header.Get("Location"); res.StatusCode != http.StatusSeeOther || !strings.Contains(loc, "problem=own-linked-row") {
		t.Errorf("the linked manager deactivates their own row: %d %q", res.StatusCode, loc)
	}
	if got := employeeStatusOf(t, p, p.tenantID, w.row); got != "active" {
		t.Errorf("the row is %q after the refused deactivation", got)
	}
	if n := len(tenantRows(t, ownerPoolForTest(t), p.tenantID, tenant.ActionOwnRowDeactivationRefused)); n != 1 {
		t.Errorf("%d %s rows, want 1", n, tenant.ActionOwnRowDeactivationRefused)
	}

	res, body := p.post(t, employeeAddHref, url.Values{"full_name": {"Fresh Me"}, "location_id": {w.venue.String()}, "email": {p.email}})
	if res.StatusCode != http.StatusOK || !strings.Contains(body, "belongs to somebody who signs in to this panel") {
		t.Errorf("the linked manager adds a row with their login's address: %d", res.StatusCode)
	}
	var n int
	if err := p.data.WithTenant(context.Background(), p.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT count(*) FROM employees WHERE tenant_id = $1 AND full_name = 'Fresh Me'`, p.tenantID).Scan(&n)
	}); err != nil || n != 0 {
		t.Errorf("%d rows named Fresh Me (%v), want 0", n, err)
	}
	if n := len(tenantRows(t, ownerPoolForTest(t), p.tenantID, tenant.ActionAdministratorAddressRefused)); n != 1 {
		t.Errorf("%d %s rows, want 1", n, tenant.ActionAdministratorAddressRefused)
	}
	if res, _ := p.post(t, employeeAddHref, url.Values{"full_name": {"Someone Else"}, "location_id": {w.venue.String()}, "email": {"else-" + uuid.NewString()[:8] + "@staff.example"}}); res.StatusCode != http.StatusSeeOther {
		t.Errorf("CONTROL: the manager adds with another address: %d", res.StatusCode)
	}

	malta, err := time.LoadLocation("Europe/Malta")
	if err != nil {
		t.Fatal(err)
	}
	form := url.Values{"id": {w.row.String()}, "direction": {"in"}, "date": {time.Now().In(malta).AddDate(0, 0, -1).Format("2006-01-02")}, "time": {"09:00"}}
	res, page = p.post(t, manualEntryHref, form)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("the manual record's review step: %d", res.StatusCode)
	}
	form.Set(confirmField, confirmTokenIn(t, page))
	if res, _ := p.post(t, manualRecordHref, form); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("the manual record: %d", res.StatusCode)
	}
	var verdict string
	if err := p.data.WithTenant(context.Background(), p.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT verdict FROM transactions WHERE tenant_id = $1 AND employee_id = $2 AND channel = 'manual'`, p.tenantID, w.row).Scan(&verdict)
	}); err != nil || verdict != "flag" {
		t.Errorf("the linked manager's own hand-typed record is %q (%v), want flag", verdict, err)
	}
}

// TestManagerLinkDB_WhileSuspendedLinkingPassesAndUnlinkingIsStopped (ADR 0037 §4, ADR 0025 §3 and its K-26 / M14
// notes): linking narrows a manager's own decisions -- a defence -- so it passes while the business is suspended;
// unlinking widens them, so the suspension stops it and leaves its tenant.write_refused row, the link intact.
func TestManagerLinkDB_WhileSuspendedLinkingPassesAndUnlinkingIsStopped(t *testing.T) {
	w := newLinkWorld(t, "M17-51 Suspended")
	suspendAsOwner(t, ownerPoolForTest(t), w.p.tenantID, db.SuspensionNonPayment)
	res, _ := w.link(t, w.manager, w.row)
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != managersHref+"?done=linked" {
		t.Fatalf("linking while suspended: %d %q", res.StatusCode, res.Header.Get("Location"))
	}
	if got := w.linkOf(t, w.row); got == nil || *got != w.manager {
		t.Fatalf("linking while suspended left the row linked to %v", got)
	}
	before := len(w.p.refusalRows(t))
	res, _ = w.unlink(t, w.row)
	if res.StatusCode == http.StatusSeeOther && res.Header.Get("Location") == managersHref+"?done=unlinked" {
		t.Fatal("unlinking while suspended went through")
	}
	if got := w.linkOf(t, w.row); got == nil || *got != w.manager {
		t.Errorf("after the refused unlink the row is linked to %v", got)
	}
	if n := len(w.p.refusalRows(t)) - before; n != 1 {
		t.Errorf("%d write_refused rows for the unlink, want 1", n)
	}

	// Round 1 of the M17-51 audit: the open link route does not move a link. A relink onto another login while
	// suspended is refused and the link stays (replacing a link is an unlink, which the suspension stops).
	other := w.p.addMember(t, w.p.tenantID, "manager", "Other Manager")
	res, _ = w.link(t, other, w.row)
	if loc := res.Header.Get("Location"); res.StatusCode != http.StatusSeeOther || loc != managersHref+"?problem=link-linked" {
		t.Errorf("a relink while suspended: %d %q, want the link-linked problem", res.StatusCode, loc)
	}
	if got := w.linkOf(t, w.row); got == nil || *got != w.manager {
		t.Errorf("after the refused relink the row is linked to %v, want the manager still", got)
	}
	// Round 2: the nil member parses as a uuid and used to unlink through this open route.
	res, _ = w.link(t, uuid.Nil, w.row)
	if loc := res.Header.Get("Location"); res.StatusCode != http.StatusSeeOther || loc != managersHref+"?problem=unreadable" {
		t.Errorf("the nil member while suspended: %d %q, want problem=unreadable", res.StatusCode, loc)
	}
	if got := w.linkOf(t, w.row); got == nil || *got != w.manager {
		t.Errorf("after the nil member the row is linked to %v, want the manager still", got)
	}
}

// TestManagerLinkDB_TheLinkRouteNeverUnlinks (round 2 of the M17-51 audit): with the business in good standing, a link
// press naming the nil member -- or a blank one -- answers problem=unreadable, leaves the link and writes no
// manager_link_cleared row. CONTROL: the unlink route clears it.
//
// MUTATION (measured, M17-51 round 2, overlay): the handler's nil-member refusal removed -> red (the domain's Link
// still refuses it, so the answer is problem=link-unknown and the link stays); that AND the domain's refusal turned
// into an unlink (the round-1 shape) -> red here and in the suspended test, the row unlinked.
func TestManagerLinkDB_TheLinkRouteNeverUnlinks(t *testing.T) {
	w := newLinkWorld(t, "M17-51 NilMember")
	if res, _ := w.link(t, w.manager, w.row); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("link: %d", res.StatusCode)
	}
	for _, member := range []string{uuid.Nil.String(), "", "00000000000000000000000000000000"} {
		res, _ := w.p.post(t, managersLinkHref, url.Values{"member_id": {member}, "employee_id": {w.row.String()}, "confirm": {"yes"}})
		if loc := res.Header.Get("Location"); res.StatusCode != http.StatusSeeOther || loc != managersHref+"?problem=unreadable" {
			t.Errorf("member %q: %d %q, want problem=unreadable", member, res.StatusCode, loc)
		}
		if got := w.linkOf(t, w.row); got == nil || *got != w.manager {
			t.Fatalf("member %q: the row is linked to %v, want the manager still", member, got)
		}
	}
	if n := len(tenantRows(t, ownerPoolForTest(t), w.p.tenantID, tenant.ActionManagerLinkCleared)); n != 0 {
		t.Errorf("%d manager_link_cleared rows, want 0", n)
	}
	if res, _ := w.unlink(t, w.row); res.Header.Get("Location") != managersHref+"?done=unlinked" || w.linkOf(t, w.row) != nil {
		t.Errorf("CONTROL: the unlink route: %d %q", res.StatusCode, res.Header.Get("Location"))
	}
}

// TestManagerLinkDB_ADisabledLoginCannotBeTheTarget (round 1 of the M17-51 audit: a disabled decoy was accepted): a
// disabled membership is no link target -- the press answers link-unknown and the row stays unlinked; the pick list
// and the confirmation of that login answer the same. CONTROL: the same login once active links.
//
// MUTATION (measured, M17-51 round 1, overlay): activeMember's status check removed -> red.
func TestManagerLinkDB_ADisabledLoginCannotBeTheTarget(t *testing.T) {
	w := newLinkWorld(t, "M17-51 Disabled")
	w.exec(t, `UPDATE admin_users SET status = 'disabled' WHERE id = $1`, w.manager)
	res, _ := w.link(t, w.manager, w.row)
	if loc := res.Header.Get("Location"); res.StatusCode != http.StatusSeeOther || loc != managersHref+"?problem=link-unknown" {
		t.Errorf("a disabled login as the target: %d %q", res.StatusCode, loc)
	}
	if got := w.linkOf(t, w.row); got != nil {
		t.Fatalf("a disabled login was linked: %s", *got)
	}
	for _, href := range []string{managersLinkHref + "?member=" + w.manager.String(), managersLinkHref + "?member=" + w.manager.String() + "&employee=" + w.row.String()} {
		if res, _ := w.p.get(t, href); res.StatusCode != http.StatusSeeOther || !strings.Contains(res.Header.Get("Location"), "problem=link-unknown") {
			t.Errorf("GET %s for a disabled login: %d %q", href, res.StatusCode, res.Header.Get("Location"))
		}
	}
	w.exec(t, `UPDATE admin_users SET status = 'active' WHERE id = $1`, w.manager)
	if res, _ := w.link(t, w.manager, w.row); res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != managersHref+"?done=linked" {
		t.Errorf("CONTROL: the login once active: %d %q", res.StatusCode, res.Header.Get("Location"))
	}
}

// lwOwnerExec runs one statement as the database's owner in the business's context (the feed's triggers read it).
func (w *linkWorld) lwOwnerExec(t *testing.T, sql string, args ...any) error {
	t.Helper()
	ctx := context.Background()
	tx, err := ownerPoolForTest(t).Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true)`, w.p.tenantID.String()); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, sql, args...); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// lwFlag writes a flagged qr record of person, as the database's owner; it returns its id.
func (w *linkWorld) lwFlag(t *testing.T, person uuid.UUID) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := ownerPoolForTest(t).QueryRow(context.Background(), `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type)
	        VALUES ($1, $2, $3, now() - interval '3 hours', 'flag', 'qr', 'in') RETURNING id`, w.p.tenantID, person, w.venue).Scan(&id); err != nil {
		t.Fatalf("a flagged record: %v", err)
	}
	return id
}

// lwClaim writes an ok check-in of person with a business day (an anchor) and a claim of its missing out, as the
// database's owner in the business's context (the feed's trigger reads it); it returns the claim.
func (w *linkWorld) lwClaim(t *testing.T, person uuid.UUID) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	tx, err := ownerPoolForTest(t).Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	in := time.Now().UTC().Truncate(time.Second).Add(-5 * time.Hour)
	var anchor, claim uuid.UUID
	if _, err := tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true)`, w.p.tenantID.String()); err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRow(ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type, business_day_start)
	        VALUES ($1, $2, $3, $4, 'ok', 'qr', 'in', $5) RETURNING id`, w.p.tenantID, person, w.venue, in, in.Add(-3*time.Hour)).Scan(&anchor); err != nil {
		t.Fatalf("a claim's anchor: %v", err)
	}
	if err := tx.QueryRow(ctx, `INSERT INTO punch_claims (tenant_id, employee_id, anchor_transaction_id, kind, claimed_at)
	        VALUES ($1, $2, $3, 'out', $4) RETURNING id`, w.p.tenantID, person, anchor, in.Add(4*time.Hour)).Scan(&claim); err != nil {
		t.Fatalf("a claim: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	return claim
}

// TestManagerLinkDB_TheConfirmationCountsTheSelfDecisions (ADR 0037 §4): the sign-in reviewed one flagged record of the
// row and rejected one claim of it before any link; the confirmation says "2 times", and the owner's link row carries
// self_decisions = 2. CONTROL: another row of no decision says "never".
//
// MUTATION (measured, M17-51 round 1, overlay): PreviewLink's count forced to 0 -> red; Link's count forced to 0 ->
// red (the trail's half).
func TestManagerLinkDB_TheConfirmationCountsTheSelfDecisions(t *testing.T) {
	w := newLinkWorld(t, "M17-51 Count")
	owner := ownerPoolForTest(t)
	rec := w.lwFlag(t, w.row)
	if err := w.lwOwnerExec(t, `INSERT INTO transaction_reviews (tenant_id, transaction_id, reviewer_id, outcome) VALUES ($1, $2, $3, 'approved')`,
		w.p.tenantID, rec, w.manager); err != nil {
		t.Fatalf("PREMISE: the manager reviews the record: %v", err)
	}
	claim := w.lwClaim(t, w.row)
	if err := w.lwOwnerExec(t, `INSERT INTO punch_claim_decisions (tenant_id, claim_id, outcome, decided_by) VALUES ($1, $2, 'rejected', $3)`,
		w.p.tenantID, claim, w.manager); err != nil {
		t.Fatalf("PREMISE: the manager decides the claim: %v", err)
	}
	_, page := w.p.get(t, managersLinkHref+"?member="+w.manager.String()+"&employee="+w.row.String())
	if !strings.Contains(page, "has decided their own records 2 times") {
		t.Errorf("the confirmation does not say 2 times")
	}
	_, other, otherRow := seedPanelPerson(t, w.p, w.p.tenantID, "Nobody Decided", "active")
	_ = other
	if _, page := w.p.get(t, managersLinkHref+"?member="+w.manager.String()+"&employee="+otherRow.String()); !strings.Contains(page, "has never decided their own records") {
		t.Errorf("CONTROL: a row of no decision does not say never")
	}
	if res, _ := w.link(t, w.manager, w.row); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("link: %d", res.StatusCode)
	}
	rows := tenantRows(t, owner, w.p.tenantID, tenant.ActionManagerLinkSet)
	if len(rows) != 1 || !strings.Contains(rows[0].detail, `"self_decisions": 2`) {
		t.Errorf("the owner's link row: %+v, want self_decisions 2", rows)
	}
}

// TestManagerLinkDB_TheConfirmationsWarnings (ADR 0037 §4): a sign-in already linked to another ACTIVE row is warned
// about by name ("This sign-in is already linked"); a row already linked to another sign-in offers no link, only the
// unlink of that sign-in (round 1: a link press never moves a link). CONTROL: a row and a sign-in with no link carry
// neither warning and offer the link.
//
// MUTATION (measured, M17-51 round 1, overlay): AlsoLinked never filled -> red; the replace branch drawing the link
// form -> red.
func TestManagerLinkDB_TheConfirmationsWarnings(t *testing.T) {
	w := newLinkWorld(t, "M17-51 Warnings")
	_, _, second := seedPanelPerson(t, w.p, w.p.tenantID, "Second Row", "active")
	confirm := func(member, row uuid.UUID) string {
		t.Helper()
		_, page := w.p.get(t, managersLinkHref+"?member="+member.String()+"&employee="+row.String())
		return page
	}
	page := confirm(w.manager, w.row)
	if strings.Contains(page, "This sign-in is already linked") || strings.Contains(page, "linked to someone else") || !strings.Contains(page, "Yes, this employee is this person") {
		t.Fatal("CONTROL: the plain confirmation carries a warning or no link")
	}
	if res, _ := w.link(t, w.manager, w.row); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("link: %d", res.StatusCode)
	}
	page = confirm(w.manager, second)
	if !strings.Contains(page, "This sign-in is already linked") || !strings.Contains(page, "Mia Row") {
		t.Error("the confirmation does not warn that the sign-in is already linked to Mia Row")
	}
	other := w.p.addMember(t, w.p.tenantID, "manager", "Other Manager")
	page = confirm(other, w.row)
	if !strings.Contains(page, "Mia Manager is linked to this employee. Unlink them first") || !strings.Contains(page, `action="`+managersUnlinkHref) {
		t.Error("the confirmation of a row linked to another sign-in does not offer the unlink")
	}
	if strings.Contains(page, "Yes, this employee is this person") {
		t.Error("the confirmation of a row linked to another sign-in offers the link")
	}
}

// TestManagerLinkDB_TheInvitationGateRefusesTheLinkToo (LOW 5 of round 1): mayLink is mayInvite AND the matrix; an
// owner the invitation gate refuses (a refusing rule writer) gets 403 and a refusal row on the screen and both presses.
//
// MUTATION (measured, M17-51 round 1, overlay): mayLink reduced to the matrix -> red.
func TestManagerLinkDB_TheInvitationGateRefusesTheLinkToo(t *testing.T) {
	p := newPanelHarnessWith(t, panelHarnessOptions{adminIdentity: true, tenantName: "M17-51 Gate Ltd", inviteSender: &fakeMailSender{},
		scribe: &fakeScribe{may: false}})
	p.signInTo(t, p.tenantID)
	_, _, row := seedPanelPerson(t, p, p.tenantID, "Gate Row", "active")
	manager := p.addMember(t, p.tenantID, "manager", "Gate Manager")
	w := &linkWorld{p: p, row: row, manager: manager}
	if res, _ := p.get(t, managersLinkHref+"?member="+manager.String()); res.StatusCode != http.StatusForbidden {
		t.Errorf("GET as a refused owner: %d, want 403", res.StatusCode)
	}
	if res, _ := w.link(t, manager, row); res.StatusCode != http.StatusForbidden {
		t.Errorf("POST link as a refused owner: %d, want 403", res.StatusCode)
	}
	if got := w.linkOf(t, row); got != nil {
		t.Fatalf("a refused owner linked the row to %s", *got)
	}
	if n := len(tenantRows(t, ownerPoolForTest(t), p.tenantID, ActionManagerLinkRefused)); n != 2 {
		t.Errorf("%d refusal rows, want 2", n)
	}
	if _, card := p.get(t, employeesHref+"?manage="+row.String()); strings.Contains(card, "Invite as manager") {
		t.Error("a refused owner's card offers Invite as manager")
	}
}

// TestManagerLinkDB_InviteAsManagerAndTheBand (ADR 0037 §4, §10 T148-4; widened in round 1): the owner's employee card offers "Invite as
// manager" whose link carries the employee's id and no address, and the Managers page it opens fills the form with
// the row's name and address; a manager's card has no such link. The panel home's band counts a flagged record of a
// person linked to a manager login for the owner; round 1 adds: an undecided claim is counted, another owner's linked
// person is not, the reader's own linked person is not, a branch manager is drawn no band, a past day's page draws none,
// and a deactivated person's card offers no invitation.
//
// MUTATION (measured, M17-51 round 1, overlay): the claims half of CountAwaitingAnotherDecider forced to 0 -> red;
// "a.role <> 'owner'" removed -> red; "a.id <> reader" removed (both halves) -> red; selfReviewBand's mayDecideManual
// gate removed -> red; transactions.go's "if pass" -> "if true" -> red; managerInviteHref's deactivated check removed ->
// red.
func TestManagerLinkDB_InviteAsManagerAndTheBand(t *testing.T) {
	w := newLinkWorld(t, "M17-51 Invite")
	p := w.p
	_, card := p.get(t, employeesHref+"?manage="+w.row.String())
	href := managersHref + "?employee=" + w.row.String()
	if !strings.Contains(card, href) || !strings.Contains(card, "Invite as manager") {
		t.Fatal("the owner's card does not offer Invite as manager")
	}
	_, page := p.get(t, href)
	if !strings.Contains(page, `value="Mia Row"`) || !strings.Contains(page, `value="`+w.rowEmail+`"`) {
		t.Error("the Managers page does not fill the form from the row")
	}
	if _, home := p.get(t, "/admin"); strings.Contains(home, "you must decide") {
		t.Fatal("PREMISE: the band is drawn with nothing waiting")
	}
	if res, _ := w.link(t, w.manager, w.row); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("link: %d", res.StatusCode)
	}
	owner := ownerPoolForTest(t)
	if _, err := owner.Exec(context.Background(), `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type, entered_by, trust)
	                                              VALUES ($1, $2, $3, now() - interval '2 hours', 'flag', 'manual', 'in', $4, 20)`,
		p.tenantID, w.row, w.venue, p.adminID); err != nil {
		t.Fatal(err)
	}
	if _, home := p.get(t, "/admin"); !strings.Contains(home, "1 record you must decide") {
		t.Error("the owner's home does not draw the band for the linked manager's flagged record")
	}

	// The other halves (round 1): an undecided claim of the linked person is counted; a flag of a person linked to
	// another OWNER is not (an owner decides their own); a past day's page draws no band.
	w.lwClaim(t, w.row)
	if _, home := p.get(t, "/admin"); !strings.Contains(home, "2 records you must decide") {
		t.Error("the band does not count the linked manager's undecided claim")
	}
	second := w.p.addMember(t, w.p.tenantID, "owner", "Second Owner")
	_, _, secondsRow := seedPanelPerson(t, p, p.tenantID, "Seconds Row", "active")
	if res, _ := w.link(t, second, secondsRow); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("the second owner's row: %d", res.StatusCode)
	}
	w.lwFlag(t, secondsRow)
	if _, home := p.get(t, "/admin"); !strings.Contains(home, "2 records you must decide") {
		t.Error("the band counts a flag of a person linked to another owner")
	}
	past := time.Now().AddDate(0, 0, -2).Format("2006-01-02")
	if _, page := p.get(t, "/admin?date="+past); strings.Contains(page, "you must decide") {
		t.Error("a past day's page draws the band")
	}
	// LOW 6 of round 1: a deactivated person's card offers no "Invite as manager" (MUTATION, measured, overlay: the
	// deactivated check in managerInviteHref removed -> red).
	_, _, goneRow := seedPanelPerson(t, p, p.tenantID, "Gone Row", "active")
	w.exec(t, `UPDATE employees SET status = 'deactivated', deactivated_at = now() WHERE id = $1`, goneRow)
	if res, card := p.get(t, employeesHref+"?manage="+goneRow.String()); res.StatusCode != http.StatusOK || !strings.Contains(card, "Gone Row") {
		t.Fatalf("PREMISE: the deactivated person's card: %d", res.StatusCode)
	} else if strings.Contains(card, managersHref+"?employee="+goneRow.String()) {
		t.Error("a deactivated person's card offers Invite as manager")
	}
	// The reader's own linked person is not counted for the reader: the harness's login is linked to a flagged row,
	// then demoted to a head-office manager -- its band still says 2.
	_, _, ownRow := seedPanelPerson(t, p, p.tenantID, "Own Row", "active")
	if res, _ := w.link(t, p.adminID, ownRow); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("the harness's own row: %d", res.StatusCode)
	}
	w.lwFlag(t, ownRow)

	w.exec(t, `UPDATE admin_users SET role = 'manager' WHERE id = $1`, w.p.adminID)
	m := w.p.anotherBrowser(t)
	m.signInTo(t, m.tenantID)
	if _, home := m.get(t, "/admin"); !strings.Contains(home, "2 records you must decide") {
		t.Error("a head-office manager's band is not 2 (another manager's linked person's flag and claim, not their own)")
	}
	// A branch manager decides no manual record: no band.
	w.exec(t, `UPDATE admin_users SET scope_mode = 'locations' WHERE id = $1`, w.p.adminID)
	b := w.p.anotherBrowser(t)
	b.signInTo(t, b.tenantID)
	if _, home := b.get(t, "/admin"); strings.Contains(home, "you must decide") {
		t.Error("a branch manager is drawn the band")
	}
	if _, card := m.get(t, employeesHref+"?manage="+w.row.String()); strings.Contains(card, "Invite as manager") {
		i := strings.Index(card, "Invite as manager")
		t.Errorf("a manager's card offers Invite as manager: %s", card[max(0, i-400):i+40])
	}
}
