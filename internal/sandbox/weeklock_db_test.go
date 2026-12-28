package sandbox

// weeklock_db_test.go -- M17-47 (ADR 0054 D6) in the sandbox: the simulation's tap service is the tap page's, so the tap
// engine's week lock step runs there too, on the same switch (the configuration's parity switch). A business on the
// switch, connected, whose person's home week is locked: the simulated ok tap is flag, with the lock's sentence.
// CONTROL: the same week open is ok, and a business off the switch with the same locked week is ok.
//
// The sandbox document says it (M17-47 choice 16, Kabul 14): sandboxWeekLockSentence is in the POST /v1/sandbox/taps
// description, and this test -- whose two arms are the sentence's two sides (on the switch: flag; off it, where the
// venue lock answers locking_not_available: ok) -- is the claim's proof.

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/domain/tap"
)

// sandboxWeekLockSentence is the sandbox document's week lock sentence, word for word.
const sandboxWeekLockSentence = "Week lock: on a business that is connected and can lock weeks (`PUT /v1/locations/{ref}/weeks/{monday}` " +
	"does not answer `locking_not_available`), a tap the rules would make `ok` in a locked week of the employee's home unit is " +
	"recorded as `flag` and waits for a manager."

func TestSandbox_ALockedWeekFlagsTheSimulatedTap(t *testing.T) {
	var doc struct {
		Paths map[string]map[string]struct {
			Description string `json:"description"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(OpenAPI(), &doc); err != nil {
		t.Fatalf("the sandbox document: %v", err)
	}
	if !strings.Contains(doc.Paths["/v1/sandbox/taps"]["post"].Description, sandboxWeekLockSentence) {
		t.Error("the sandbox document's POST /v1/sandbox/taps does not say the week lock's sentence")
	}
	on, off := uuid.New(), uuid.New()
	sw, err := config.ParseParityTenants(on.String())
	if err != nil {
		t.Fatal(err)
	}
	r := newRigOn(t, 0, func(c *config.Config) { c.Parity = sw })
	for _, tc := range []struct {
		name   string
		id     uuid.UUID
		code   string
		locked string
	}{
		{"on the switch", on, "WLON", "flag"},
		{"off the switch", off, "WLOFF", "ok"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, key := r.businessAs(tc.id, true, tc.code)
			ref := tc.code + "-VLT"
			venue := r.venue(key, ref)
			r.evidence(venue)
			first, second := r.employee(tc.id, "E-1", "active"), r.employee(tc.id, "E-2", "active")
			for _, e := range []uuid.UUID{first, second} {
				r.exec(`INSERT INTO employee_unit_assignments (tenant_id, employee_id, location_id, effective_from, source)
				        VALUES ($1, $2, $3, '2000-01-03', 'backfill')`, tc.id, e, venue)
			}
			r.exec(`UPDATE tenants SET rms_connected_at = clock_timestamp() WHERE id = $1`, tc.id)

			if open := decodeTap(t, r.tap(key, "E-1", ref, "nfc")); open.Verdict != "ok" {
				t.Fatalf("CONTROL: the open week: %s, want ok", open.Verdict)
			}
			// A panel lock on the venue's own unit for the business's current week (the owner's row: the belt is
			// tappa_app's), named by the business's owner.
			r.exec(`INSERT INTO work_week_locks (tenant_id, location_id, week_start, action, actor_id)
			        SELECT t.id, $2, date_trunc('week', now() AT TIME ZONE t.timezone)::date, 'lock',
			               (SELECT a.id FROM admin_users AS a WHERE a.tenant_id = t.id AND a.role = 'owner' LIMIT 1)
			          FROM tenants AS t WHERE t.id = $1`, tc.id, venue)
			got := decodeTap(t, r.tap(key, "E-2", ref, "nfc"))
			if got.Verdict != tc.locked {
				t.Fatalf("the locked week: %s, want %s", got.Verdict, tc.locked)
			}
			var note *string
			if err := r.owner.QueryRow(r.ctx, `SELECT note FROM transactions WHERE id = $1`,
				uuid.MustParse(strings.TrimPrefix(got.PunchID, "pch_"))).Scan(&note); err != nil {
				t.Fatal(err)
			}
			if has := note != nil && strings.Contains(*note, tap.WeekLockedNote); has != (tc.locked == "flag") {
				t.Errorf("the record's note %v: the lock's sentence is there %v, want %v", note, has, tc.locked == "flag")
			}
		})
	}
}
