package api

// weeks_db_test.go -- PUT /v1/locations/{ref}/weeks/{monday} (M17-47) through the shipped surface and the shipped week
// lock, on real Postgres: the gate's 404 for an unconnected business; the lock of every unit of the venue, written as
// the connected system's (source api, no panel actor, the credential on the trail); the Idempotency-Key's replay and
// its refusal of another body; the unlock's stop at a lock made in Taptime; the Monday's and the range's 422. Each with
// its CONTROL.

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/store"
	"github.com/atknatk/tappa/test/fixtures"
)

func weekPathOn(ref string, week workweek.Week) string {
	return "/v1/locations/" + ref + "/weeks/" + week.Monday().String()
}

// weekAnswer decodes the answer, refusing any key the contract does not name.
func weekAnswer(t *testing.T, code int, body string) weekBody {
	t.Helper()
	var b weekBody
	dec := json.NewDecoder(strings.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&b); err != nil {
		t.Fatalf("status %d: the answer %q is not a week: %v", code, body, err)
	}
	return b
}

func TestWeeksDB_TheConnectedSystemLocksAndUnlocksAVenueWeek(t *testing.T) {
	w := newPunchWorld(t, unmetered, wiredEmployment(t))
	r, b := w.r, w.c
	ctx := context.Background()
	zone, err := time.LoadLocation("Europe/Malta")
	if err != nil {
		t.Fatal(err)
	}
	current := workweek.WeekAt(time.Now(), zone)
	last := workweek.WeekOf(current.Monday().AddDays(-7))
	ref := b.code + "-LOC"
	// The business was created three weeks ago (the range's first week), and has one department at the venue.
	w.exec(`UPDATE tenants SET created_at = now() - interval '21 days' WHERE id = $1`, b.id)
	var dept uuid.UUID
	if err := r.owner.QueryRow(ctx, `INSERT INTO departments (tenant_id, location_id, name) VALUES ($1, $2, 'M17-47 Kitchen') RETURNING id`,
		b.id, b.venue).Scan(&dept); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := r.owner.Exec(context.Background(), `UPDATE tenants SET rms_connected_at = NULL WHERE id = $1`, b.id); err != nil {
			t.Errorf("cleanup the RMS mark: %v", err)
		}
	})
	locked := `{"locked":true}`

	// Kabul 1: an unconnected business is the unknown route's 404 and writes nothing.
	if got := r.do(http.MethodPut, weekPathOn(ref, last), b.raw, locked); got.Code != http.StatusNotFound || problemOf(t, got).Code != CodeNotFound {
		t.Fatalf("an unconnected business: %d %s, want 404 not_found", got.Code, got.Body.String())
	}
	w.exec(`UPDATE tenants SET rms_connected_at = clock_timestamp() WHERE id = $1`, b.id)

	// Kabul 7: the Monday and the range, before anything is read for the week.
	for _, c := range []struct{ name, path, reason string }{
		{"not a Monday", "/v1/locations/" + ref + "/weeks/" + current.Monday().AddDays(1).String(), reasonNotAMonday},
		{"the week after the current one", weekPathOn(ref, current.Next()), reasonWeekOutOfRange},
		{"a week before the business's first", weekPathOn(ref, workweek.WeekOf(current.Monday().AddDays(-35))), reasonWeekOutOfRange},
	} {
		got := r.do(http.MethodPut, c.path, b.raw, locked)
		if p := problemOf(t, got); got.Code != http.StatusUnprocessableEntity || p.Code != CodeValidationFailed || p.Details["reason"] != c.reason {
			t.Errorf("%s: %d %s, want 422 %s", c.name, got.Code, got.Body.String(), c.reason)
		}
	}

	// Kabul 2, 6, 8: the lock covers both units, as the connected system's.
	idem := []string{"Idempotency-Key", "m17-47-" + uuid.NewString()}
	first := r.do(http.MethodPut, weekPathOn(ref, last), b.raw, locked, idem...)
	if first.Code != http.StatusOK {
		t.Fatalf("CONTROL: the connected business's lock: %d %s", first.Code, first.Body.String())
	}
	ans := weekAnswer(t, first.Code, first.Body.String())
	if ans.State != "locked" || len(ans.Units) != 2 || ans.Units[0].Department != nil || ans.Units[1].Department == nil ||
		ans.Units[1].Department.ID != departmentIDPrefix+dept.String() {
		t.Fatalf("the lock's answer %s, want both units, the venue's own first", first.Body.String())
	}
	for _, u := range ans.Units {
		if !u.Locked || u.Source == nil || *u.Source != "api" {
			t.Errorf("a unit of the answer %+v, want locked by the connected system", u)
		}
	}
	var events, actorless int
	if err := r.owner.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE actor_id IS NULL AND source = 'api') FROM work_week_locks
	                                  WHERE tenant_id = $1 AND week_start = $2::date AND action = 'lock'`, b.id, last.Monday().String()).Scan(&events, &actorless); err != nil {
		t.Fatal(err)
	}
	if events != 2 || actorless != 2 {
		t.Errorf("%d lock events, %d of them the connected system's with no actor; want 2 and 2", events, actorless)
	}
	var trail int
	if err := r.owner.QueryRow(ctx, `SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND action = 'week.locked' AND actor_id = $2
	                                  AND detail->>'source' = 'api' AND detail->>'via' = 'api' AND detail->>'credential' = $2::text`,
		b.id, b.keyID).Scan(&trail); err != nil {
		t.Fatal(err)
	}
	if trail != 2 {
		t.Errorf("%d week.locked rows naming the key, want 2", trail)
	}

	// Kabul 3: the same key answers the same; the same key with another body is 422; a second lock writes nothing.
	again := r.do(http.MethodPut, weekPathOn(ref, last), b.raw, locked, idem...)
	if again.Code != http.StatusOK || again.Header().Get("Idempotent-Replayed") != "true" || again.Body.String() != first.Body.String() {
		t.Errorf("the replay: %d %q %s, want the first answer replayed", again.Code, again.Header().Get("Idempotent-Replayed"), again.Body.String())
	}
	if got := r.do(http.MethodPut, weekPathOn(ref, last), b.raw, `{"locked":false}`, idem...); got.Code != http.StatusUnprocessableEntity ||
		problemOf(t, got).Code != CodeIdempotencyKeyReused {
		t.Errorf("the key with another body: %d %s, want 422 idempotency_key_reused", got.Code, got.Body.String())
	}
	if got := r.do(http.MethodPut, weekPathOn(ref, last), b.raw, locked); got.Code != http.StatusOK {
		t.Errorf("a second lock: %d %s", got.Code, got.Body.String())
	}
	if err := r.owner.QueryRow(ctx, `SELECT count(*) FROM work_week_locks WHERE tenant_id = $1 AND week_start = $2::date`, b.id,
		last.Monday().String()).Scan(&events); err != nil || events != 2 {
		t.Errorf("%d events after the idempotent lock (%v), want 2", events, err)
	}

	// Kabul 4: a lock made in Taptime (the owner writes the panel's event: the belt is tappa_app's) stops the unlock.
	// CONTROL: the current week, with no panel lock, unlocks.
	if _, err := r.owner.Exec(ctx, `INSERT INTO work_week_locks (tenant_id, location_id, week_start, action, actor_id) VALUES ($1, $2, $3::date, 'lock', $4)`,
		b.id, b.venue, current.Monday().String(), b.admin); err != nil {
		t.Fatal(err)
	}
	if got := r.do(http.MethodPut, weekPathOn(ref, current), b.raw, locked); got.Code != http.StatusOK {
		t.Fatalf("the current week's lock beside a panel lock: %d %s", got.Code, got.Body.String())
	} else if a := weekAnswer(t, got.Code, got.Body.String()); a.State != "locked" || a.Units[0].Source == nil || *a.Units[0].Source != "panel" {
		t.Errorf("the panel lock's unit %s, want it left as it is (source panel)", got.Body.String())
	}
	got := r.do(http.MethodPut, weekPathOn(ref, current), b.raw, `{"locked":false}`)
	if p := problemOf(t, got); got.Code != http.StatusConflict || p.Code != CodeWeekLocked || p.Details["reason"] != reasonLockedInTaptime {
		t.Errorf("the unlock over a panel lock: %d %s, want 409 week_locked locked_in_taptime", got.Code, got.Body.String())
	}
	open := r.do(http.MethodPut, weekPathOn(ref, last), b.raw, `{"locked":false}`)
	if open.Code != http.StatusOK || weekAnswer(t, open.Code, open.Body.String()).State != "unlocked" {
		t.Errorf("CONTROL: the unlock with no panel lock: %d %s", open.Code, open.Body.String())
	}

	// T174 (a key is the business's, not its creator's -- user decision 2026-11-01, ADR 0028's note): a second owner
	// creates a key and that membership is disabled; the key still locks a week (200). The business keeps its first,
	// active owner. CONTROL: the same key locked another week while its creator was active.
	second := uuid.New()
	w.exec(`INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role, status) VALUES ($1, $2, 'M17-47 Second Owner', $3, $4, 'owner', 'active')`,
		second, b.id, "m1747-"+second.String()+"@m17.example", fixtures.UnusablePasswordHash)
	theirs, _ := r.key(b.id, second)
	if got := r.do(http.MethodPut, weekPathOn(ref, workweek.WeekOf(current.Monday().AddDays(-14))), theirs, locked); got.Code != http.StatusOK {
		t.Fatalf("CONTROL: the key of an active creator: %d %s, want 200", got.Code, got.Body.String())
	}
	if err := r.d.WithTenant(ctx, b.id, func(ctx context.Context, tx pgx.Tx) error {
		_, err := store.New(tx).SetAdminMemberStatus(ctx, store.SetAdminMemberStatusParams{Status: "disabled", TenantID: b.id, ID: second})
		return err
	}); err != nil {
		t.Fatalf("disable the key's creator: %v", err)
	}
	got = r.do(http.MethodPut, weekPathOn(ref, workweek.WeekOf(current.Monday().AddDays(-21))), theirs, locked)
	if got.Code != http.StatusOK || weekAnswer(t, got.Code, got.Body.String()).State != "locked" {
		t.Errorf("the key of a disabled creator: %d %s, want 200 locked (T174)", got.Code, got.Body.String())
	}
}
