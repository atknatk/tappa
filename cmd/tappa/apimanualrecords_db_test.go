package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/domain/manual"
)

// TestAPIWiring_APanelManualRecordReachesTheShippedSurface is M17-53's end-to-end test (acceptance 2's handler-phase
// line): a record written by the panel's manual entry -- the manual.Recorder run() hands the dashboard, called as the
// panel's record endpoint (manualEntryRecord) calls it on the profile-branch form: the author from the session, no venue
// chosen, so the statement files it at the person's home venue (InsertManualTransaction) -- is listed by GET
// /v1/manual-records through the shipped surface (openAPISurface over the real pool, with the switch run() wires).
// Before the operator turns the business's corrections on the same read is the closed switch's 404, not an empty page.
func TestAPIWiring_APanelManualRecordReachesTheShippedSurface(t *testing.T) {
	a := newShippedAPI(t, "M17-53 wiring", "MNLREC")
	ctx := context.Background()
	var admin, venue, emp uuid.UUID
	if err := a.owner.QueryRow(ctx, `SELECT id FROM admin_users WHERE tenant_id = $1`, a.biz).Scan(&admin); err != nil {
		t.Fatal(err)
	}
	if err := a.owner.QueryRow(ctx, `INSERT INTO locations (tenant_id, name, external_ref) VALUES ($1, 'Manual Venue', 'MR-LOC') RETURNING id`,
		a.biz).Scan(&venue); err != nil {
		t.Fatal(err)
	}
	if err := a.owner.QueryRow(ctx, `INSERT INTO employees (tenant_id, external_ref, full_name, status, invited_at, location_id)
	                                 VALUES ($1, 'MR-EMP', 'Manual Staff', 'active', now(), $2) RETURNING id`, a.biz, venue).Scan(&emp); err != nil {
		t.Fatal(err)
	}
	malta, err := time.LoadLocation("Europe/Malta")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-2 * time.Hour).Truncate(time.Minute).UTC()
	day := at.In(malta).Format("2006-01-02")
	read := func() (int, []byte) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "http://"+shippedAPIHost+"/v1/manual-records?from="+day+"&to="+day, nil)
		req.Header.Set("Authorization", "Bearer "+a.raw)
		w := httptest.NewRecorder()
		a.h.ServeHTTP(w, req)
		return w.Code, w.Body.Bytes()
	}
	if code, body := read(); code != http.StatusNotFound || !json.Valid(body) {
		t.Fatalf("before the corrections are on: %d %s; want the closed switch's 404", code, body)
	}

	if _, err := a.owner.Exec(ctx, `UPDATE tenants SET rms_connected_at = clock_timestamp(), feed_corrections_from = clock_timestamp() WHERE id = $1`,
		a.biz); err != nil {
		t.Fatal(err)
	}
	trail, err := audit.New(a.data)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := manual.NewRecorder(a.data, trail, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	rec, err := entries.Record(ctx, manual.Entry{TenantID: a.biz, EmployeeID: emp, EnteredBy: admin, Direction: manual.In, At: at,
		Note: "entered by hand"})
	if err != nil {
		t.Fatalf("the panel's manual entry: %v", err)
	}

	code, body := read()
	if code != http.StatusOK {
		t.Fatalf("after the corrections are on: %d %s", code, body)
	}
	var page struct {
		Data []struct {
			ID       string `json:"id"`
			Employee struct {
				ID          string  `json:"id"`
				ExternalRef *string `json:"externalRef"`
			} `json:"employee"`
			Location struct {
				ID          *string `json:"id"`
				ExternalRef *string `json:"externalRef"`
			} `json:"location"`
			Direction string    `json:"direction"`
			PunchTime time.Time `json:"punchTime"`
			Status    string    `json:"status"`
			FromClaim bool      `json:"fromClaim"`
		} `json:"data"`
		HasMore bool `json:"hasMore"`
	}
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Data) != 1 || page.HasMore {
		t.Fatalf("the page: %s; want the one record", body)
	}
	got := page.Data[0]
	if got.ID != "pch_"+rec.ID.String() || got.Employee.ID != "emp_"+emp.String() || got.Employee.ExternalRef == nil ||
		*got.Employee.ExternalRef != "MR-EMP" || got.Location.ID == nil || *got.Location.ID != "loc_"+venue.String() ||
		got.Location.ExternalRef == nil || *got.Location.ExternalRef != "MR-LOC" || got.Direction != "in" ||
		!got.PunchTime.Equal(at) || got.Status != "counted" || got.FromClaim {
		t.Fatalf("the listed record: %s; want the panel's record %s at the home venue, counted", body, rec.ID)
	}
	if strings.Contains(string(body), "entered by hand") || strings.Contains(string(body), admin.String()) {
		t.Fatalf("the note or the author reached the wire: %s", body)
	}
}
