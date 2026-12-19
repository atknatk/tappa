package handler

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/domain/ledger"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/web/templates/components"
)

// M17-07 -- the unarchive's confirmation gate, where the HTTP layer and the value itself are driven without a
// database. The database twin is TestPanelUnarchiveDB_TheGateIsEnforcedOnTheServer.

// TestAdminConfirm_TheUnarchiveValueIsBoundAndExpires: the unarchive's value is bound to its ACTION (a
// deactivation's value for the same person in the same session does not unarchive, and the reverse), to the
// session, to the person, and to the server clock's window in both directions.
func TestAdminConfirm_TheUnarchiveValueIsBoundAndExpires(t *testing.T) {
	c, err := newAdminConfirm(adminTestConfig())
	if err != nil {
		t.Fatal(err)
	}
	employee, session := uuid.New(), uuid.New()
	token, err := c.mint(confirmActionUnarchive, employee.String(), session)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.parse(token, confirmActionUnarchive, employee.String(), session); err != nil {
		t.Fatalf("POSITIVE CONTROL: a fresh unarchive value was refused: %v", err)
	}
	if err := c.parse(token, confirmActionDeactivate, employee.String(), session); err == nil {
		t.Error("an unarchive value deactivated")
	}
	deactivate, err := c.mint(confirmActionDeactivate, employee.String(), session)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.parse(deactivate, confirmActionUnarchive, employee.String(), session); err == nil {
		t.Error("a deactivation value unarchived")
	}
	if err := c.parse(token, confirmActionUnarchive, employee.String(), uuid.New()); !errors.Is(err, errConfirmInvalid) {
		t.Errorf("another session's value: %v, want errConfirmInvalid", err)
	}
	if err := c.parse(token, confirmActionUnarchive, uuid.NewString(), session); !errors.Is(err, errConfirmOtherPerson) {
		t.Errorf("another person's value: %v, want errConfirmOtherPerson", err)
	}
	aged := c
	aged.now = func() time.Time { return time.Now().Add(adminConfirmTTL + time.Second) }
	if err := aged.parse(token, confirmActionUnarchive, employee.String(), session); !errors.Is(err, errConfirmInvalid) {
		t.Errorf("a value past the TTL: %v, want errConfirmInvalid", err)
	}
	backwards := c
	backwards.now = func() time.Time { return time.Now().Add(-adminConfirmFutureSkew - time.Minute) }
	if err := backwards.parse(token, confirmActionUnarchive, employee.String(), session); !errors.Is(err, errConfirmInvalid) {
		t.Errorf("a value beyond the future skew: %v, want errConfirmInvalid", err)
	}
	// The signature: the same payload signed under another key is refused.
	foreign, err := adminConfirm{key: config.NewKey([]byte("not-the-servers-key")), ttl: adminConfirmTTL}.
		mint(confirmActionUnarchive, employee.String(), session)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.parse(foreign, confirmActionUnarchive, employee.String(), session); !errors.Is(err, errConfirmInvalid) {
		t.Errorf("a value signed under another key: %v, want errConfirmInvalid", err)
	}
}

// TestEmployeeUnarchive_TheGateOverHTTP: every POST that does not carry this session's unarchive value for this
// person reaches no domain service and lands on its sentence; the honest flow reaches it once, with the tenant and
// the actor taken from the session.
func TestEmployeeUnarchive_TheGateOverHTTP(t *testing.T) {
	person := uuid.New()
	home := panelTestLocation
	archived := func() *fakeStaff {
		return &fakeStaff{person: &tenant.Person{ID: person, Name: "Maria Borg", Status: "deactivated", LocationID: &home, LocationName: "Alpha"}}
	}
	c, err := newAdminConfirm(adminTestConfig())
	if err != nil {
		t.Fatal(err)
	}
	mint := func(t *testing.T, action string, employee, session uuid.UUID) string {
		t.Helper()
		v, err := c.mint(action, employee.String(), session)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for _, tc := range []struct {
		name  string
		value func(t *testing.T) string
		want  string
	}{
		{"no value", func(*testing.T) string { return "" }, "problem=unarchive-confirm-required"},
		{"a forged value", func(*testing.T) string { return "forged.value" }, "problem=unarchive-confirm-required"},
		{"the deactivation's value", func(t *testing.T) string { return mint(t, confirmActionDeactivate, person, panelTestSession) },
			"problem=unarchive-confirm-required"},
		{"another session's value", func(t *testing.T) string { return mint(t, confirmActionUnarchive, person, uuid.New()) },
			"problem=unarchive-confirm-required"},
		{"another person's value", func(t *testing.T) string { return mint(t, confirmActionUnarchive, uuid.New(), panelTestSession) },
			"problem=confirm-stale"},
		{"POSITIVE CONTROL: this session's value for this person", func(t *testing.T) string {
			return mint(t, confirmActionUnarchive, person, panelTestSession)
		}, "done=unarchived"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			staff := archived()
			b := panelBrowserWithActions(t, staff, &fakeInviter{})
			v := tc.value(t)
			form := url.Values{"id": {person.String()}}
			if v != "" {
				b.cookies[adminConfirmCookieName] = v
				form.Set(confirmField, v)
			}
			rec := b.do(http.MethodPost, employeeUnarchiveHref, form)
			if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), tc.want) {
				t.Fatalf("answered %d %q, want %s", rec.Code, rec.Header().Get("Location"), tc.want)
			}
			wantCalls := 0
			if strings.HasPrefix(tc.want, "done=") {
				wantCalls = 1
			}
			if len(staff.unarchives) != wantCalls {
				t.Fatalf("reached the domain %d time(s), want %d", len(staff.unarchives), wantCalls)
			}
			if wantCalls == 1 {
				got := staff.unarchives[0]
				if got.TenantID != panelTestTenant || got.ActorID != panelTestAdmin || got.EmployeeID != person || got.Actor == nil {
					t.Errorf("the command is %+v; the tenant and the actor come from the session", got)
				}
			}
		})
	}
	// The domain's refusals become their words, and none of them is a 500.
	for err, word := range map[error]string{
		tenant.ErrNotArchived:               "not-archived",
		tenant.ErrUnarchiveExternalRef:      "unarchive-external-ref",
		tenant.ErrUnarchiveEmailTaken:       "unarchive-email-taken",
		tenant.ErrUnarchiveExternalRefTaken: "unarchive-external-ref-taken",
		tenant.ErrOwnLinkedRow:              "own-linked-row",
	} {
		staff := archived()
		staff.unarchiveErr = err
		b := panelBrowserWithActions(t, staff, &fakeInviter{})
		v := mint(t, confirmActionUnarchive, person, panelTestSession)
		b.cookies[adminConfirmCookieName] = v
		rec := b.do(http.MethodPost, employeeUnarchiveHref, url.Values{"id": {person.String()}, confirmField: {v}})
		if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "problem="+word) {
			t.Errorf("%v answered %d %q, want problem=%s", err, rec.Code, rec.Header().Get("Location"), word)
		}
		if page := htmlOf(t, b.do(http.MethodGet, rec.Header().Get("Location"), nil)); !strings.Contains(page, "Nothing was changed") &&
			!strings.Contains(page, "nobody to bring back") {
			t.Errorf("%s: the page carries no sentence for it", word)
		}
	}
}

// TestFillPersonSummary_AReturnedPersonIsNotActiveSinceTheirFirstPeriod (M17-07, 00138): a person brought back from
// the archive keeps the first period's stamps, so an active row that carries a deactivated_at is a returned one and
// its activated_at is not when this period began -- the card prints no "Active since" rather than a wrong date. The
// control: an active row without a deactivated_at keeps its line.
func TestFillPersonSummary_AReturnedPersonIsNotActiveSinceTheirFirstPeriod(t *testing.T) {
	first, left := time.Date(2026, 1, 10, 9, 0, 0, 0, time.UTC), time.Date(2026, 3, 20, 17, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		name        string
		deactivated *time.Time
		want        string
	}{
		{"CONTROL: never archived", nil, "Active since"},
		{"brought back and activated again", &left, ""},
	} {
		var v components.RosterActionsView
		fillPersonSummary(&v, tenant.PersonSummary{State: tenant.Measured, Status: ledger.StatusActive, Activated: &first,
			Deactivated: c.deactivated}, time.UTC, time.Now())
		if (c.want == "" && v.SinceLine != "") || (c.want != "" && !strings.HasPrefix(v.SinceLine, c.want)) {
			t.Errorf("%s: the since line is %q, want %q", c.name, v.SinceLine, c.want)
		}
	}
}
