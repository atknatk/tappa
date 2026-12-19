package handler

// employeecard_db_test.go -- M17-06 round 2 (B5) end to end: the panel harness with the card's service wired to the
// real tenant.Staff over the real pool. The owner linked to their own row edits a protected field and the trail row
// says self_decided; a linked head-office manager's press on their own card is the 403, and nothing is written.

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestEmployeeCardDB_TheOwnCardEndToEnd(t *testing.T) {
	p := newPanelHarnessWith(t, panelHarnessOptions{adminIdentity: true, tenantName: "Card E2E Ltd", inviteSender: &fakeMailSender{}, card: true})
	p.signInTo(t, p.tenantID)
	venue, _, row := seedPanelPerson(t, p, p.tenantID, "Cara Card", "active")
	w := &linkWorld{p: p, venue: venue, row: row}
	if res, _ := w.link(t, p.adminID, row); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("the owner links their own login: %d", res.StatusCode)
	}
	trail := func() []string {
		t.Helper()
		var out []string
		if err := p.data.WithTenant(context.Background(), p.tenantID, func(ctx context.Context, tx pgx.Tx) error {
			rows, err := tx.Query(ctx, `SELECT coalesce(detail::text, '') FROM audit_log
			                            WHERE tenant_id = $1 AND action = 'employee.employment_updated' AND target = $2 ORDER BY at, id`,
				p.tenantID, row.String())
			if err != nil {
				return err
			}
			out, err = pgx.CollectRows(rows, pgx.RowTo[string])
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return out
	}

	// The card itself, as the owner sees it: the page draws, and its edit page carries the drawn values.
	if res, body := p.get(t, cardHref(row)); res.StatusCode != http.StatusOK || !strings.Contains(body, "Cara Card") {
		t.Fatalf("the card: %d", res.StatusCode)
	}
	res, body := p.get(t, cardEditHref(row))
	if res.StatusCode != http.StatusOK || !strings.Contains(body, `name="was_hire_date"`) {
		t.Fatalf("the edit page: %d", res.StatusCode)
	}

	// The owner, on their own linked row: the protected change is written and stamped self_decided.
	res, _ = p.post(t, employeeCardEmploymentHref, url.Values{"id": {row.String()},
		"was_hire_date": {""}, "hire_date": {"2026-02-02"}})
	if res.StatusCode != http.StatusSeeOther || !strings.Contains(res.Header.Get("Location"), "done=saved") {
		t.Fatalf("the owner's own hire date: %d -> %q", res.StatusCode, res.Header.Get("Location"))
	}
	rows := trail()
	if len(rows) != 1 || !strings.Contains(rows[0], `"self_decided": true`) || !strings.Contains(rows[0], `"hire_date"`) {
		t.Fatalf("the owner's trail row: %v, want hire_date and self_decided", rows)
	}

	// The same login demoted to a head-office manager, still linked: its press on its own card is refused, nothing written.
	w.asLinkedManager(t, row)
	res, body = w.p.post(t, employeeCardEmploymentHref, url.Values{"id": {row.String()},
		"was_fixed_hours": {"0"}, "fixed_hours": {"12"}})
	if res.StatusCode != http.StatusForbidden || !strings.Contains(body, "This part of your own card is the owner") {
		t.Fatalf("the linked manager's own hours: %d", res.StatusCode)
	}
	if n := len(trail()); n != 1 {
		t.Errorf("the refused press wrote %d trail row(s)", n-1)
	}
	// CONTROL: a field the belt does not protect passes for them.
	res, _ = w.p.post(t, employeeCardNameHref, url.Values{"id": {row.String()}, "full_name": {"Cara Card-Borg"}})
	if res.StatusCode != http.StatusSeeOther {
		t.Errorf("CONTROL: the linked manager renames their own card: %d", res.StatusCode)
	}
	if _, body := w.p.get(t, cardHref(row)); !strings.Contains(body, "Cara Card-Borg") {
		t.Error("CONTROL: the rename did not land")
	}
}
