package handler

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/domain/ledger"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/web/templates/components"
)

// appsignin_db_test.go -- M16-52 end to end against real Postgres (ADR 0051 §2.4): the password sign-in
// over HTTP, the activation it leads to, the deletion request that revokes it, and T59 (a)'s trail of a
// signed-out phone. No address, password or code is printed by these tests.

const signinDBPassword = "copper kettle on the shelf"

// signinWorld is the app harness with the staff password surface mounted: one business on the list with
// its switch on, and the person-notice and owner-notice fakes behind the password set-up visibility.
type signinWorld struct {
	*appHarness
	svc     *adminauth.StaffPasswords
	persons *fakePersonNotices
	owners  *fakeOwnerNotices
	setups  *PasswordSetups
}

func newSigninWorld(t *testing.T) *signinWorld {
	t.Helper()
	h := newAppHarness(t)
	cfg := *h.cfg
	cfg.StaffPasswordTenants = config.NewStaffPasswordTenants(false, h.tenantID)
	svc, err := adminauth.NewStaffPasswords(h.data, &cfg)
	if err != nil {
		t.Fatal(err)
	}
	persons, owners := &fakePersonNotices{}, &fakeOwnerNotices{}
	flow, err := NewStaffPasswords(svc, StaffLinkMailer{}, persons, h.trail, &cfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = flow.Drain(ctx)
	})
	if err := flow.ServeSignin(svc, h.invites); err != nil {
		t.Fatal(err)
	}
	if err := h.app.ServeStaffPasswords(flow); err != nil {
		t.Fatal(err)
	}
	setups, err := NewPasswordSetups(persons, owners, h.trail, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	setups.after = func(time.Duration, func()) interface{ Stop() bool } { return &manualTimer{f: func() {}} }
	if err := h.app.activation.ReportPasswordSetups(setups); err != nil {
		t.Fatal(err)
	}
	r := chi.NewRouter()
	h.tapHarness.tap.Mount(r)
	h.app.activation.Mount(r)
	h.app.Mount(r)
	h.router = r
	h.exec(t, `UPDATE tenants SET staff_password_signin = true WHERE id = $1`, h.tenantID)
	return &signinWorld{appHarness: h, svc: svc, persons: persons, owners: owners, setups: setups}
}

func (h *appHarness) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if err := h.data.WithTenant(context.Background(), h.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		_, e := tx.Exec(ctx, sql, args...)
		return e
	}); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

// staffWithPassword adds an active person with an address and an app password for it (a cheap digest:
// the comparison is real bcrypt, only faster).
func (w *signinWorld) staffWithPassword(t *testing.T) (uuid.UUID, string) {
	t.Helper()
	emp, _ := w.invitedEmployee(t, "invited")
	email := "m1652-" + uuid.NewString() + "@staff.example"
	digest, err := bcrypt.GenerateFromPassword([]byte(signinDBPassword), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	w.exec(t, `UPDATE employees SET email = $3 WHERE tenant_id = $1 AND id = $2`, w.tenantID, emp, email)
	w.exec(t, `INSERT INTO employee_passwords (tenant_id, employee_id, digest, set_email) VALUES ($1, $2, $3, $4)`, w.tenantID, emp, string(digest), email)
	t.Cleanup(func() {
		// 00118's Down walk sets these aside, but a person's credential is not left behind.
		w.exec(t, `DELETE FROM employee_passwords WHERE tenant_id = $1 AND employee_id = $2`, w.tenantID, emp)
	})
	return emp, email
}

// signin posts the sign-in and returns the answer and the workplaces.
func (w *signinWorld) signin(t *testing.T, email, password string) (int, []appSigninWorkplace, string) {
	t.Helper()
	rec := w.unsigned(t, AppSigninPath, jsonBody(t, appSigninRequest{Email: email, Password: password}))
	var out appSigninResponse
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
	}
	return rec.Code, out.Workplaces, strings.TrimSpace(rec.Body.String())
}

// TestSigninDB_H52d_PasswordThenTouchThenDevice is [H52-d] (and [H52-b] over HTTP): a wrong password is
// 401 signin_failed with a staff.signin.failed row; the right one answers ONE workplace -- a 43-character
// code and the employer -- after which the person holds ONE origin='password' invitation for a day and
// NO session and NO device; the code's lookup names no venue and no network ([H52-p]); bind, then the
// first genuine NFC read completes it -- one device, no transactions row -- and the person hears of it
// ([H52-g]) while the owners' hour opens.
func TestSigninDB_H52d_PasswordThenTouchThenDevice(t *testing.T) {
	w := newSigninWorld(t)
	emp, email := w.staffWithPassword(t)
	before := w.transactionCount(t)

	if code, _, body := w.signin(t, email, "a different kettle entirely"); code != http.StatusUnauthorized || body != `{"error":"signin_failed"}` {
		t.Fatalf("a wrong password = %d %s", code, body)
	}
	// The row is written off the answer: wait for the trail's worker.
	for deadline := time.Now().Add(5 * time.Second); w.auditCount(t, ActionStaffSigninFailed) < 1; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("a wrong password wrote no staff.signin.failed row")
		}
	}
	status, places, body := w.signin(t, email, signinDBPassword)
	if status != http.StatusOK || len(places) != 1 || len(places[0].Code) != 43 || places[0].BusinessName != "Kebab Factory Ltd" {
		t.Fatalf("the right password = %d %s", status, body)
	}
	if n := w.countWhere(t, `SELECT count(*) FROM employee_invites WHERE tenant_id = $1 AND employee_id = $2 AND origin = 'password'
	                          AND used_at IS NULL AND cancelled_at IS NULL AND expires_at BETWEEN now() + interval '23 hours' AND now() + interval '25 hours'`, emp); n != 1 {
		t.Fatalf("[H52-b] %d live password invitation(s) of a day, want 1", n)
	}
	if w.liveDevices(t, emp) != 0 || w.liveSessions(t, emp) != 0 {
		t.Fatal("[H52-b] the sign-in created a session or a device")
	}
	look := w.unsigned(t, AppActivateLookupPath, jsonBody(t, appLookupRequest{Code: places[0].Code}))
	if look.Code != http.StatusOK || strings.Contains(look.Body.String(), "locationName") || strings.Contains(look.Body.String(), "wifiSsid") ||
		!strings.Contains(look.Body.String(), "Rita Vella") {
		t.Fatalf("[H52-p] the lookup = %d %s", look.Code, look.Body.String())
	}
	p := newAppPhone(t)
	b := w.bind(t, p, places[0].Code)
	done := w.serve(w.completeRequest(t, p, p, b, places[0].Code, w.nextSUN(t)))
	if done.Code != http.StatusOK {
		t.Fatalf("complete = %d %s", done.Code, done.Body.String())
	}
	if w.liveDevices(t, emp) != 1 || w.employeeStatus(t, emp) != "active" {
		t.Fatal("the activation did not create the device")
	}
	if after := w.transactionCount(t); after != before {
		t.Fatalf("transactions went %d -> %d: the activating touch is not attendance", before, after)
	}
	found := false
	for _, n := range w.persons.notices {
		found = found || (n.Kind == personNoticePhoneSetUp && n.EmployeeID == emp)
	}
	if !found {
		t.Error("[H52-g] the person was not told a phone was set up")
	}
	if len(w.setups.pending) != 1 {
		t.Error("[H52-g] the owners' hour did not open")
	}
}

// TestSigninDB_H52e_APrintedQRCannotFinishIt is [H52-e]: a password sign-in's code completed with a
// SUN-less (printed QR) read is refused the way every activation is -- nothing consumed, no device.
func TestSigninDB_H52e_APrintedQRCannotFinishIt(t *testing.T) {
	w := newSigninWorld(t)
	emp, email := w.staffWithPassword(t)
	_, places, body := w.signin(t, email, signinDBPassword)
	if len(places) != 1 {
		t.Fatalf("the sign-in = %s", body)
	}
	p := newAppPhone(t)
	b := w.bind(t, p, places[0].Code)
	qr := w.serve(w.completeRequest(t, p, p, b, places[0].Code, "tag="+w.tagUID))
	if qr.Code != http.StatusBadRequest || strings.TrimSpace(qr.Body.String()) != `{"error":"activation_needs_touch"}` {
		t.Fatalf("[H52-e] a printed QR = %d %s, want 400 activation_needs_touch", qr.Code, qr.Body.String())
	}
	if w.liveDevices(t, emp) != 0 || w.countWhere(t, `SELECT count(*) FROM employee_invites WHERE tenant_id = $1 AND employee_id = $2 AND used_at IS NOT NULL`, emp) != 0 {
		t.Fatal("a printed QR consumed the invitation or created a device")
	}
	// The trail names the refusal the card names: no_sun.
	if n := w.countWhere(t, `SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND target = $2::uuid::text
	                          AND action = '`+ActionActivationFailed+`' AND detail->>'reason' = 'no_sun'`, emp); n != 1 {
		t.Fatalf("[H52-e] %d activation.failed row(s) with reason no_sun, want 1", n)
	}
}

// TestSigninDB_H52o_DeleteMyAccountStopsThePasswordUntilTheEmployerInvitesAgain is [H52-o]: after the
// person's "Delete my account" the sign-in is 401, a link request mints nothing, and a password code
// minted BEFORE the request cannot be completed; once a new EMPLOYER invitation is completed at the
// plaque, the link request works again and a newly set password signs in again.
func TestSigninDB_H52o_DeleteMyAccountStopsThePasswordUntilTheEmployerInvitesAgain(t *testing.T) {
	w := newSigninWorld(t)
	emp, email := w.staffWithPassword(t)
	_, places, body := w.signin(t, email, signinDBPassword)
	if len(places) != 1 {
		t.Fatalf("the sign-in = %s", body)
	}
	early := places[0].Code
	staff, err := tenant.NewStaff(w.data, w.trail, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	res, err := staff.RequestDeletion(context.Background(), tenant.DeletionRequest{TenantID: w.tenantID, EmployeeID: emp, AppDeviceID: uuid.New()})
	if err != nil || !res.PasswordRemoved || res.PasswordInvites != 1 {
		t.Fatalf("the deletion request = %+v (%v); want the password removed and the code cancelled", res, err)
	}
	if code, _, body := w.signin(t, email, signinDBPassword); code != http.StatusUnauthorized {
		t.Fatalf("[H52-o] the sign-in after the request = %d %s, want 401", code, body)
	}
	if got, err := w.svc.RequestLinks(context.Background(), email, nil); err != nil || len(got.Grants)+len(got.Skipped) != 0 {
		t.Fatalf("[H52-o] a link request after the request: %+v (%v), want nothing", got, err)
	}
	p := newAppPhone(t)
	if look := w.unsigned(t, AppActivateLookupPath, jsonBody(t, appLookupRequest{Code: early})); look.Code != http.StatusBadRequest {
		t.Fatalf("[H52-o] the early code's lookup = %d %s, want invalid_invite", look.Code, look.Body.String())
	}
	// The employer invites again; the person completes it at the plaque.
	employer := w.inviteCodeFor(t, emp)
	b := w.bind(t, p, employer)
	if done := w.serve(w.completeRequest(t, p, p, b, employer, w.nextSUN(t))); done.Code != http.StatusOK {
		t.Fatalf("the employer's activation = %d %s", done.Code, done.Body.String())
	}
	if n := w.countWhere(t, `SELECT count(*) FROM employees WHERE tenant_id = $1 AND id = $2 AND app_signin_revoked_at IS NULL`, emp); n != 1 {
		t.Fatal("[H52-o] the employer's activation did not lift the revocation")
	}
	if got, err := w.svc.RequestLinks(context.Background(), email, nil); err != nil || len(got.Grants) != 1 {
		t.Fatalf("[H52-o] a link request after the employer's activation: %+v (%v), want a link", got, err)
	}
	digest, _ := bcrypt.GenerateFromPassword([]byte(signinDBPassword), bcrypt.MinCost)
	w.exec(t, `INSERT INTO employee_passwords (tenant_id, employee_id, digest, set_email) VALUES ($1, $2, $3, $4)`, w.tenantID, emp, string(digest), email)
	if code, places, body := w.signin(t, email, signinDBPassword); code != http.StatusOK || len(places) != 1 {
		t.Fatalf("[H52-o] a new password after the employer's activation = %d %s", code, body)
	}
}

// TestTapDB_H52m_ASignedOutPhonesTapIsTrailedOnlyWhereTheSigninIsOpen is [H52-m] (T59 (a)): a signed-out
// phone's NFC tap writes ONE tap.signed_out_phone row (detail: the channel alone) only in a business on
// the list whose switch is on -- not without the list, not with the switch off, not for a printed QR (no
// SUN to pre-check), and once per person per window.
func TestTapDB_H52m_ASignedOutPhonesTapIsTrailedOnlyWhereTheSigninIsOpen(t *testing.T) {
	h := newTapHarness(t)
	emp := h.newEmployee(t, "active")
	cookie := h.cookieForEmployee(t, emp)
	staff, err := tenant.NewStaff(h.data, h.trail, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := staff.SignOutPhones(context.Background(), tenant.SignOutCommand{TenantID: h.tenantID, EmployeeID: emp, ActorID: uuid.New()}); err != nil {
		t.Fatal(err)
	}
	accounts, err := tenant.NewAccounts(h.data, h.trail, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	tap := func() {
		t.Helper()
		if w := h.get(t, nfcPage(t, h.tagUID, h.lastCtr(t, h.tagUID)), cookie); w.Code != http.StatusSeeOther {
			t.Fatalf("a signed-out phone's tap = %d, want 303", w.Code)
		}
	}
	rows := func() int { return h.auditCount(t, ActionSignedOutPhone) }

	tap() // no trail configured: the WARN alone (KF/KM's shape)
	if err := h.tap.ServeSignedOutPhones(config.NewStaffPasswordTenants(false, uuid.New()), accounts, h.trail); err != nil {
		t.Fatal(err)
	}
	tap() // another business on the list
	if err := h.tap.ServeSignedOutPhones(config.NewStaffPasswordTenants(false, h.tenantID), accounts, h.trail); err != nil {
		t.Fatal(err)
	}
	tap() // listed, switch off
	if n := rows(); n != 0 {
		t.Fatalf("[H52-m] %d row(s) before the business was listed with its switch on", n)
	}
	if err := h.data.WithTenant(context.Background(), h.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		_, e := tx.Exec(ctx, `UPDATE tenants SET staff_password_signin = true WHERE id = $1`, h.tenantID)
		return e
	}); err != nil {
		t.Fatal(err)
	}
	if w := h.get(t, qrURLFor(h.tagUID), cookie); w.Code != http.StatusSeeOther {
		t.Fatalf("a printed QR = %d", w.Code)
	}
	if n := rows(); n != 0 {
		t.Fatal("[H52-m] a printed QR (no SUN to pre-check) wrote a row")
	}
	tap()
	tap()
	if n := rows(); n != 1 {
		t.Fatalf("[H52-m] %d row(s) for two taps in the window, want 1", n)
	}
	var detail string
	if err := h.data.WithTenant(context.Background(), h.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT detail::text FROM audit_log WHERE tenant_id = $1 AND action = $2 AND target = $3`,
			h.tenantID, ActionSignedOutPhone, emp.String()).Scan(&detail)
	}); err != nil {
		t.Fatal(err)
	}
	if detail != `{"channel": "nfc"}` {
		t.Errorf("the row's detail is %s, want the channel alone", detail)
	}
}

// TestSigninDB_H52f_APeersPlaqueCannotFinishIt is [H52-f]: in a holding, a password sign-in's code is
// completed only at the employer's OWN plaque (ADR 0026, K-35) -- a peer's genuine NFC read is refused
// as a foreign plaque, nothing is consumed and the peer's counter does not move; the employer's own
// plaque then completes it (CONTROL).
func TestSigninDB_H52f_APeersPlaqueCannotFinishIt(t *testing.T) {
	w := newSigninWorld(t)
	owner := holdingOwner(t)
	kek, err := hex.DecodeString(tapFakeKEK)
	if err != nil {
		t.Fatal(err)
	}
	kf, kfVenue := uuid.New(), uuid.New()
	kfUID := w.newTag(t, kek, kf, kfVenue, 100)
	holdingOf(t, owner, w.tenantID, kf)

	emp, email := w.staffWithPassword(t)
	_, places, body := w.signin(t, email, signinDBPassword)
	if len(places) != 1 {
		t.Fatalf("the sign-in = %s", body)
	}
	p := newAppPhone(t)
	b := w.bind(t, p, places[0].Code)
	peer := w.serve(w.completeRequest(t, p, p, b, places[0].Code, sunQueryOf(t, signedTapURL(t, tapFakeTagKey, kfUID, 101))))
	if peer.Code != http.StatusBadRequest || strings.TrimSpace(peer.Body.String()) != `{"error":"activation_tap_failed"}` {
		t.Fatalf("[H52-f] a peer's plaque = %d %s, want 400 activation_tap_failed", peer.Code, peer.Body.String())
	}
	if w.liveDevices(t, emp) != 0 || w.lastCtr(t, kfUID) != 100 {
		t.Fatal("[H52-f] a peer's plaque created a device or moved the peer's counter")
	}
	if done := w.serve(w.completeRequest(t, p, p, b, places[0].Code, w.nextSUN(t))); done.Code != http.StatusOK {
		t.Fatalf("CONTROL: the employer's plaque = %d %s", done.Code, done.Body.String())
	}
}

// TestSigninDB_ThePanelNamesAPhoneSetUpByAppSignin pins the panel's two durable signals ([A5-N8]): after
// a password sign-in's code is completed, the People card's summary carries the set-up's instant ("Set
// up by app sign-in on <date>") and Odd shapes lists the person under "Phones set up by app sign-in";
// after a later EMPLOYER activation the card's line goes (the latest set-up is the employer's) while the
// 30-day list keeps the earlier one. The card's sentence and the list's heading render.
func TestSigninDB_ThePanelNamesAPhoneSetUpByAppSignin(t *testing.T) {
	w := newSigninWorld(t)
	emp, email := w.staffWithPassword(t)
	staff, err := tenant.NewStaff(w.data, w.trail, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if s, err := staff.Summary(context.Background(), w.tenantID, emp); err != nil || s.AppSigninSetUp != nil {
		t.Fatalf("CONTROL: before any set-up the card says %v (%v)", s.AppSigninSetUp, err)
	}
	_, places, body := w.signin(t, email, signinDBPassword)
	if len(places) != 1 {
		t.Fatalf("the sign-in = %s", body)
	}
	p := newAppPhone(t)
	b := w.bind(t, p, places[0].Code)
	if done := w.serve(w.completeRequest(t, p, p, b, places[0].Code, w.nextSUN(t))); done.Code != http.StatusOK {
		t.Fatalf("complete = %d %s", done.Code, done.Body.String())
	}
	s, err := staff.Summary(context.Background(), w.tenantID, emp)
	if err != nil || s.AppSigninSetUp == nil {
		t.Fatalf("the card's summary after a password set-up: %v (%v)", s.AppSigninSetUp, err)
	}
	var v components.RosterActionsView
	fillPersonSummary(&v, s, time.UTC, time.Now())
	if !strings.HasPrefix(v.PasswordSetupLine, "Set up by app sign-in on ") {
		t.Errorf("the card's line is %q", v.PasswordSetupLine)
	}
	reader, err := ledger.NewReader(w.data, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	screen, err := reader.Anomalies(context.Background(), w.tenantID, ledger.ReportFilter{})
	if err != nil {
		t.Fatal(err)
	}
	listed := false
	for _, su := range screen.AppSigninSetups {
		listed = listed || su.EmployeeID == emp
	}
	if !listed {
		t.Fatal("Odd shapes does not list the phone set up by app sign-in")
	}

	employer := w.inviteCodeFor(t, emp)
	q := newAppPhone(t)
	eb := w.bind(t, q, employer)
	if done := w.serve(w.completeRequest(t, q, q, eb, employer, w.nextSUN(t))); done.Code != http.StatusOK {
		t.Fatalf("the employer's activation = %d %s", done.Code, done.Body.String())
	}
	if s, err := staff.Summary(context.Background(), w.tenantID, emp); err != nil || s.AppSigninSetUp != nil {
		t.Errorf("after the employer's activation the card still says %v (%v)", s.AppSigninSetUp, err)
	}
}
