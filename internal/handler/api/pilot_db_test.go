package api

// pilot_db_test.go -- M17-48's pilot (S3, row 19): one end-to-end scenario on demo-shaped data through the shipped
// /v1 chain and real Postgres, walking Phase F's surfaces as they stand: a business the operator marks connected to its
// RMS, in the card's order, and a business never marked that must answer the same bytes before and after the walk.
//
// The marks are written by the owner connection, as every test of this package writes them (00166's two op_* are
// internal/db's to prove); the pending scopes' grants are seeded (seedPendingGrant), because no product path grants a
// scope whose consent sentence waits for the USER. No Down is run, so no lockForDowns; no operator-tables lock is taken.

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/oauth"
)

// TestPilot_AConnectedBusinessWalksPhaseFAndAnUnconnectedOneKeepsItsBytes (M17-48 S3). KF is the connected business,
// CC the one never marked (another holding's member, so no holding path joins them).
//
//  1. Mark: before it KF's employment route is the unknown route's 404; marked, a PUT writes the unit row from the hire
//     week's Monday and GET reads the PUT's bytes.
//  2. Shifts: KF's page is the plan of record before the mark and not after it, the same rows; a seeded shifts:read
//     token reads the same rows as the key.
//  3. Leave: KF's approved day is listed by the key and by a seeded leave:read token, the same bytes, as its class --
//     no type and no approval instant on the wire.
//  4. Feed corrections: with the switch open a void is the punch's version 2 in /v1/punches, for the key and for a
//     punches:read token alike.
//  5. Manual records: a record entered after the switch opened is listed, for the key and a seeded token.
//  6. Locked week: a move into a unit whose transfer week Taptime locked is 409 week_locked and writes nothing; the same
//     move to an unlocked unit is 200 (CONTROL).
//  7. Off, feed first then the mark: manual records are 404 again, a void moves no byte of /v1/punches, employment and
//     leave are closed again and the plan is of record again.
//  8. CC: its punches, plan, employment, leave and manual-records answers are byte for byte what they were before KF's
//     walk -- its own approved day and its own void on a never-opened switch included -- and its marks are still unset.
//
// Leave rows are append-only and stay (as leave_db_test.go's fixture leaves them); every flag the test sets is cleared.
func TestPilot_AConnectedBusinessWalksPhaseFAndAnUnconnectedOneKeepsItsBytes(t *testing.T) {
	w := newPunchWorld(t, wiredEmployment(t))
	kf, cc := w.kf, w.c
	t.Cleanup(func() {
		// 00166's Down refuses over a mark: none is left behind, whatever arm failed.
		if _, err := w.r.owner.Exec(context.Background(), `UPDATE tenants SET feed_corrections_from = NULL, rms_connected_at = NULL WHERE id = $1`, kf.id); err != nil {
			t.Errorf("clear KF's marks: %v", err)
		}
	})
	const week = "from=2026-11-02&to=2026-11-08"
	const leaveMarch = "/v1/leave?from=2027-03-01&to=2027-03-31"
	kfSlice := w.planSlice(kf, kf.emp, kf.venue, nil, "2026-11-03", "09:00", "17:00")
	w.planSlice(cc, cc.emp, cc.venue, nil, "2026-11-03", "09:00", "17:00")
	ccPunch := w.write(own(cc, "nfc", "in"))
	w.approvedLeave(cc, "2027-03-02")

	// CC's answers before anything moves. Each is the status and the bytes.
	ccAnswers := func() map[string]string {
		t.Helper()
		out := map[string]string{}
		for name, path := range map[string]string{
			"punches employer": "/v1/punches?scope=employer&limit=1000",
			"punches location": "/v1/punches?scope=location&limit=1000",
			"shifts":           "/v1/shifts?" + week,
			"employment":       employmentPathOf(cc.code + "-EMP"),
			"leave":            leaveMarch,
		} {
			rec := w.r.do(http.MethodGet, path, cc.raw, "")
			out[name] = fmt.Sprintf("%d %s", rec.Code, rec.Body.String())
		}
		rec := w.manualRecordsGet(cc.raw)
		out["manual-records"] = fmt.Sprintf("%d %s", rec.Code, rec.Body.String())
		return out
	}
	ccBefore := ccAnswers()
	for name, prefix := range map[string]string{"punches employer": "200 ", "punches location": "200 ", "shifts": "200 ",
		"employment": "404 ", "leave": "404 ", "manual-records": "404 "} {
		if !strings.HasPrefix(ccBefore[name], prefix) {
			t.Fatalf("PREMISE: CC's %s answers %s, want status %s", name, ccBefore[name], prefix)
		}
	}
	if !strings.Contains(ccBefore["shifts"], `"authoritative":true`) || !strings.Contains(ccBefore["punches employer"], pch(ccPunch)) {
		t.Fatalf("PREMISE: CC's plan is of record and its punch is listed: %s / %s", ccBefore["shifts"], ccBefore["punches employer"])
	}

	// 1. The mark, then the employment sub-resource.
	empRef := kf.code + "-EMP"
	unknown := problemOf(t, w.r.do(http.MethodGet, "/v1/employees/"+empRef+"/nowhere", kf.raw, ""))
	if unknown.Code == "" {
		t.Fatal("PREMISE: an unknown route answers a problem with a code")
	}
	gated := func(when string) {
		t.Helper()
		rec := w.r.do(http.MethodGet, employmentPathOf(empRef), kf.raw, "")
		if p := problemOf(t, rec); rec.Code != http.StatusNotFound || p.Code != unknown.Code {
			t.Errorf("%s: KF's employment GET %d %s, want the unknown route's 404 %s", when, rec.Code, rec.Body.String(), unknown.Code)
		}
	}
	gated("before the mark")
	unconnected := w.shifts(kf.raw, week)
	if !unconnected.Authoritative || !slices.Equal(unconnected.ids(), []string{"shf_" + kfSlice.String()}) {
		t.Fatalf("KF's unconnected plan: authoritative %v, rows %v", unconnected.Authoritative, unconnected.ids())
	}

	w.exec(`UPDATE tenants SET rms_connected_at = clock_timestamp() WHERE id = $1`, kf.id)
	put := w.r.do(http.MethodPut, employmentPathOf(empRef), kf.raw, jsonBody(map[string]any{
		"locationRef": kf.code + "-LOC", "employmentType": "full_time", "registrationStatus": "registered",
		"contractHours": "40", "standardHoursPerDay": "8", "hireDate": "2026-01-05",
	}))
	if put.Code != http.StatusOK {
		t.Fatalf("the marked PUT: %d %s", put.Code, put.Body.String())
	}
	if job := jobOf(t, put); textOf(job.LocationRef) != kf.code+"-LOC" || textOf(job.UnitFrom) != "2026-01-05" || textOf(job.EmploymentType) != "full_time" {
		t.Errorf("the marked PUT answered %s", put.Body.String())
	}
	if n := w.r.ownerCount(`SELECT count(*) FROM employee_unit_assignments WHERE tenant_id = $1 AND employee_id = $2 AND location_id = $3
	                        AND effective_from = '2026-01-05' AND source = 'api' AND created_by IS NULL`, kf.id, kf.emp, kf.venue); n != 1 {
		t.Errorf("%d 'api' unit rows from the hire week's Monday, want 1", n)
	}
	if g := w.r.do(http.MethodGet, employmentPathOf(empRef), kf.raw, ""); g.Code != http.StatusOK || g.Body.String() != put.Body.String() {
		t.Errorf("the marked GET: %d %s, want the PUT's bytes %s", g.Code, g.Body.String(), put.Body.String())
	}

	// 2. The plan, by the key and by a seeded shifts:read token.
	connected := w.shifts(kf.raw, week)
	if connected.Authoritative || !slices.Equal(connected.ids(), unconnected.ids()) || !slices.Equal(connected.matchKeys(), unconnected.matchKeys()) {
		t.Errorf("KF's connected plan: authoritative %v, rows %v, want not of record and the rows %v", connected.Authoritative, connected.ids(), unconnected.ids())
	}
	plan := w.r.seedPendingGrant(kf.id, kf.admin, w.r.app([]string{oauth.ScopeShiftsRead}), oauth.ScopeShiftsRead) // its sentence waits for the USER
	if byToken := w.shifts(plan.raw, week); byToken.Authoritative || !slices.Equal(byToken.matchKeys(), connected.matchKeys()) {
		t.Errorf("the shifts:read token reads authoritative %v, rows %v, want the key's %v", byToken.Authoritative, byToken.matchKeys(), connected.matchKeys())
	}

	// 3. The approved leave, by the key and by a seeded leave:read token.
	leaveDay := w.approvedLeave(kf, "2027-03-02")
	byKey := w.r.do(http.MethodGet, leaveMarch, kf.raw, "")
	if byKey.Code != http.StatusOK {
		t.Fatalf("KF's leave: %d %s", byKey.Code, byKey.Body.String())
	}
	if p := leavePageOf(t, byKey); len(p.Data) != 1 || p.Data[0].ID != leaveIDPrefix+leaveDay.String() || p.Data[0].Class != "paid" ||
		p.Data[0].Status != "approved" || p.Data[0].From != "2027-03-02" || p.Data[0].Through != "2027-03-02" || p.Data[0].CancelledAt != nil {
		t.Errorf("KF's leave: %+v, want its one approved paid day", p.Data)
	}
	for _, word := range []string{`"type`, `"annual"`, `"approvedAt"`} {
		if strings.Contains(byKey.Body.String(), word) {
			t.Errorf("KF's leave names %s: %s; the wire carries the class alone", word, byKey.Body.String())
		}
	}
	leaveToken := w.r.seedPendingGrant(kf.id, kf.admin, w.r.app([]string{oauth.ScopeLeaveRead}), oauth.ScopeLeaveRead) // its sentence waits for the USER
	if rec := w.r.do(http.MethodGet, leaveMarch, leaveToken.raw, ""); rec.Code != http.StatusOK || rec.Body.String() != byKey.Body.String() {
		t.Errorf("the leave:read token: %d %s, want the key's bytes %s", rec.Code, rec.Body.String(), byKey.Body.String())
	}

	// 4. The feed's corrections: a void is the punch's version 2.
	w.exec(`UPDATE tenants SET feed_corrections_from = clock_timestamp() WHERE id = $1`, kf.id)
	voided := w.write(own(kf, "qr", "out"))
	w.void(kf, voided)
	feedToken := w.r.connect(kf.id, kf.admin, w.r.app([]string{oauth.ScopePunchesRead}), oauth.ScopePunchesRead)
	byFeedToken := kf
	byFeedToken.raw = feedToken.raw
	versionsOf := func(b punchBiz, scope string) []string {
		var out []string
		for _, p := range w.all(b, scope, 1000) {
			if p.ID == pch(voided) {
				out = append(out, fmt.Sprintf("v%d %s", p.Version, p.Status))
			}
		}
		return out
	}
	for _, reader := range []struct {
		name string
		b    punchBiz
	}{{"key", kf}, {"punches:read token", byFeedToken}} {
		for _, scope := range []string{"employer", "location"} {
			if got, want := versionsOf(reader.b, scope), []string{"v1 valid", "v2 voided"}; !slices.Equal(got, want) {
				t.Errorf("the %s, scope=%s: the voided punch reads %v, want %v", reader.name, scope, got, want)
			}
		}
	}

	// 5. The manual records the open switch lets through.
	manual := w.write(punchRow{employer: kf, verdict: "ok", channel: "manual", kind: "in", ago: 30 * time.Second})
	records := []string{oauth.ScopeManualRecordsRead}
	recordsToken := w.r.seedPendingGrant(kf.id, kf.admin, w.r.app(records), records...) // its sentence waits for the USER
	for name, raw := range map[string]string{"key": kf.raw, "manual-records:read token": recordsToken.raw} {
		if got, want := manualRecordIDs(w.manualRecordsListed(raw)), sortedPunchIDs(manual); !slices.Equal(got, want) {
			t.Errorf("the %s lists %v, want the record entered after the opening %v", name, got, want)
		}
	}

	// HOOK (M17-47, when its card closes with code): RMS's own week lock through /v1 and a touch of the locked week go
	// here. Until then the lock below is Taptime's (00161) as the employment PUT meets it. The panel's week-lock badge
	// is internal/handler's (its queue tests); this package's rig is the /v1 surface alone.

	// 6. A move into a unit whose transfer week is locked.
	malta, err := time.LoadLocation("Europe/Malta")
	if err != nil {
		t.Fatal(err)
	}
	venueOf := func(ref, name string) uuid.UUID {
		t.Helper()
		if rec := w.r.putLoc(kf.raw, ref, `{"name":"`+name+`","active":true,"timezone":"Europe/Malta"}`); rec.Code != http.StatusCreated {
			t.Fatalf("the venue %s: %d %s", ref, rec.Code, rec.Body.String())
		}
		var id uuid.UUID
		if err := w.r.owner.QueryRow(w.ctx, `SELECT id FROM locations WHERE tenant_id = $1 AND external_ref = $2`, kf.id, ref).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	lockedRef, openRef := newRef("PILOTLK"), newRef("PILOTOP")
	locked := venueOf(lockedRef, "Pilot Locked")
	venueOf(openRef, "Pilot Open")
	// This week, the transfer week and the one after: a run across Sunday's midnight in Malta still meets a lock.
	this := workweek.WeekOf(workweek.DateIn(time.Now(), malta))
	for _, wk := range []workweek.Week{this, this.Next(), this.Next().Next()} {
		w.exec(`INSERT INTO work_week_locks (tenant_id, location_id, department_id, week_start, action, actor_id)
		        VALUES ($1, $2, NULL, $3::date, 'lock', $4)`, kf.id, locked, wk.Monday().String(), kf.admin)
	}
	unitRows := `SELECT count(*) FROM employee_unit_assignments WHERE tenant_id = $1 AND employee_id = $2`
	trailRows := `SELECT count(*) FROM audit_log WHERE tenant_id = $1`
	rows, trail := w.r.ownerCount(unitRows, kf.id, kf.emp), w.r.ownerCount(trailRows, kf.id)
	refused := w.r.do(http.MethodPut, employmentPathOf(empRef), kf.raw, jsonBody(map[string]any{"locationRef": lockedRef}))
	if p := problemOf(t, refused); refused.Code != http.StatusConflict || p.Code != CodeWeekLocked {
		t.Errorf("a move into the locked week: %d %s, want 409 %s", refused.Code, refused.Body.String(), CodeWeekLocked)
	}
	if r, a := w.r.ownerCount(unitRows, kf.id, kf.emp), w.r.ownerCount(trailRows, kf.id); r != rows || a != trail {
		t.Errorf("the refused move: unit rows %d -> %d, trail %d -> %d; want none", rows, r, trail, a)
	}
	moved := w.r.do(http.MethodPut, employmentPathOf(empRef), kf.raw, jsonBody(map[string]any{"locationRef": openRef}))
	if moved.Code != http.StatusOK || textOf(jobOf(t, moved).LocationRef) != openRef {
		t.Errorf("CONTROL: the same move to an unlocked unit: %d %s, want 200 at %s", moved.Code, moved.Body.String(), openRef)
	}

	// 7. The switches off: the feed first, then the mark.
	w.closeManualRecords(kf)
	if rec := w.manualRecordsGet(kf.raw); rec.Code != http.StatusNotFound || problemOf(t, rec).Message != problemManualRecordsClosed.Message {
		t.Errorf("manual records with the feed closed: %d %s, want the closed switch's 404", rec.Code, rec.Body.String())
	}
	late := w.write(own(kf, "nfc", "in"))
	pages := func() map[string]string {
		out := map[string]string{}
		for _, scope := range []string{"employer", "location"} {
			rec := w.get(kf.raw, "scope="+scope+"&limit=1000")
			if rec.Code != http.StatusOK {
				t.Fatalf("scope=%s: %d %s", scope, rec.Code, rec.Body.String())
			}
			out[scope] = rec.Body.String()
		}
		return out
	}
	closed := pages()
	w.void(kf, late)
	for scope, now := range pages() {
		if now != closed[scope] {
			t.Errorf("scope=%s: a void with the feed closed changed the answer:\n %s\nwant\n %s", scope, now, closed[scope])
		}
	}
	w.exec(`UPDATE tenants SET rms_connected_at = NULL WHERE id = $1`, kf.id)
	gated("after the mark is cleared")
	if rec := w.r.do(http.MethodGet, leaveMarch, kf.raw, ""); rec.Code != http.StatusNotFound || problemOf(t, rec).Message != problemLeaveClosed.Message {
		t.Errorf("KF's leave with the mark cleared: %d %s, want the closed gate's 404", rec.Code, rec.Body.String())
	}
	if again := w.shifts(kf.raw, week); !again.Authoritative || !slices.Equal(again.ids(), unconnected.ids()) {
		t.Errorf("KF's plan with the mark cleared: authoritative %v, rows %v, want of record and %v", again.Authoritative, again.ids(), unconnected.ids())
	}

	// 8. CC, after KF's walk and its own void on a never-opened switch.
	w.void(cc, ccPunch)
	for name, now := range ccAnswers() {
		if now != ccBefore[name] {
			t.Errorf("CC's %s moved:\n %s\nwant\n %s", name, now, ccBefore[name])
		}
	}
	if n := w.r.ownerCount(`SELECT count(*) FROM tenants WHERE id = $1 AND rms_connected_at IS NULL AND feed_corrections_from IS NULL`, cc.id); n != 1 {
		t.Error("CC's marks were set")
	}
}
