package void

// feedvoid_db_test.go -- M17-46 (migration 00168; card acceptance 6) on real Postgres: a void whose feed event cannot be
// written is no void. The event is written by punch_feed from transaction_voids' trigger, inside the void's INSERT, so
// a lock wait there is the INSERT's own 55P03 and the whole void is rolled back.

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// TestVoidDB_AFeedLockWaitRollsTheVoidBack: with the business's feed open for corrections and its counter row held by
// another session, the void's event waits until punch_feed's lock_timeout (2 s) fires inside the INSERT: the void is
// ErrRefused (the panel's 503, voidSentenceUnavailable) naming 55P03, and nothing of it is kept -- no void row, no
// trail row. CONTROL: with the switch closed again the same held counter does not stop a void (no event is written).
// The switch is closed before the test ends, so no open switch is left committed.
func TestVoidDB_AFeedLockWaitRollsTheVoidBack(t *testing.T) {
	w := newVDWorld(t)
	p := w.person(w.a, uuid.Nil)
	r := w.record(rec{person: p, venue: w.a, verdict: "ok"})
	other := w.record(rec{person: p, venue: w.a, verdict: "ok", at: time.Now().Add(-5 * time.Hour)})
	if n := w.count(`SELECT count(*) FROM punch_events WHERE tenant_id = $1 AND punch_id = $2`, w.tenant, r); n != 1 {
		t.Fatalf("PREMISE: the ok record has %d feed events, want 1", n)
	}
	holder, err := pgx.Connect(w.ctx, os.Getenv("DATABASE_MIGRATE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = holder.Close(w.ctx) })
	// 00166's CHECK: the switch needs the RMS mark.
	w.exec(`UPDATE tenants SET rms_connected_at = coalesce(rms_connected_at, now()), feed_corrections_from = now() WHERE id = $1`, w.tenant)
	defer w.exec(`UPDATE tenants SET feed_corrections_from = NULL, rms_connected_at = NULL WHERE id = $1`, w.tenant)

	hold, err := holder.Begin(w.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hold.Rollback(w.ctx) }()
	if _, err := hold.Exec(w.ctx, `SELECT set_config('app.tenant_id', $1, true)`, w.tenant.String()); err != nil {
		t.Fatal(err)
	}
	var seq int64
	if err := hold.QueryRow(w.ctx, `SELECT last_seq FROM feed_counters WHERE tenant_id = $1 FOR UPDATE`, w.tenant).Scan(&seq); err != nil {
		t.Fatalf("PREMISE: hold the business's feed counter: %v", err)
	}

	start := time.Now()
	_, err = w.svc.Void(w.ctx, w.actor(w.own), r, "held by the feed")
	if !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "55P03") {
		t.Fatalf("the void behind the held counter answered %v, want ErrRefused naming 55P03", err)
	}
	if took := time.Since(start); took < time.Second {
		t.Errorf("the void was refused after %v -- not by the counter's lock wait", took)
	}
	if n := w.voids(r); n != 0 {
		t.Errorf("the refused void left %d void rows, want 0", n)
	}
	if rows := w.trail(r); len(rows) != 0 {
		t.Errorf("the refused void left %d trail rows, want 0", len(rows))
	}
	if n := w.count(`SELECT count(*) FROM punch_events WHERE tenant_id = $1 AND punch_id = $2`, w.tenant, r); n != 1 {
		t.Errorf("the refused void left the record with %d feed events, want 1", n)
	}

	w.exec(`UPDATE tenants SET feed_corrections_from = NULL WHERE id = $1`, w.tenant)
	if _, err := w.svc.Void(w.ctx, w.actor(w.own), other, "CONTROL"); err != nil {
		t.Fatalf("CONTROL: with the switch closed the void behind the held counter: %v", err)
	}
	if n := w.count(`SELECT count(*) FROM punch_events WHERE tenant_id = $1 AND punch_id = $2`, w.tenant, other); n != 1 {
		t.Errorf("CONTROL: the closed switch's void wrote an event (%d, want the record's 1)", n)
	}
}
