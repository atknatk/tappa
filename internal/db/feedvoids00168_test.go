package db

// feedvoids00168_test.go -- migration 00168 (M17-46; ADR 0054 K-6 (a') and 11b (a2); the user's answers of 2026-12-24,
// through the coordinator): a void reaches the punch feed as the record's next version, behind the business's switch
// (tenants.feed_corrections_from, NULL = off). The void as tappa_app with its actor marked (00147's belt), the event
// punch_feed writes from transaction_voids' trigger, the switch's window, the records that have no event, the second
// void, tenant isolation unfiltered, the writer's reach, the announcement's dismissal key, and the Down. Everything runs
// in opTx's transaction, rolled back; nothing here commits a void's event or opens a switch.

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	fvFile = "00168_carry_a_void_into_the_feed.sql"
	// fvMigration is 00168's number: its Down refuses while a void's event or a dismissal of its key exists.
	fvMigration = 168
	// fvKey is the announcement key 00168 adds to admin_preferences_key_known.
	fvKey = "announce.feed-corrections"
	// fvBodyMD5 is md5(prosrc) of 00168's punch_feed; fvBody00112MD5 is 00112's, which the Down gives back.
	fvBodyMD5      = "2f3380f8b952af471d68b442fa7bb8da"
	fvBody00112MD5 = "1bda5aeed5b21a4bc7f83358cc980c9c"
	// fvReadColumns are the punch_events columns tappa_feedwriter reads (attnum order): the first event's key and the
	// snapshot the void arm copies -- never seq, status, recorded_at or created_at.
	fvReadColumns = "tenant_id,punch_id,punch_tenant_id,roles,version,punch_time,channel,direction,employee_id,employee_ref," +
		"employee_code,employee_company,location_id,location_ref,location_name,location_company,tag_uid,direction_source"
)

// fvDownTables are what 00168's Down locks, in one statement (sorted).
var fvDownTables = []string{"admin_preferences", "punch_events", "tenants", "transaction_voids"}

// fvSetAsideSQL lifts 00168's Down refusal inside a walk's transaction: every void's event (with the deliveries that
// name it) and every dismissal of the key. The feed tables are append-only for every role, so the triggers are set
// aside for the statements; the rollback brings the rows back.
const fvSetAsideSQL = `SET LOCAL session_replication_role = replica;
DELETE FROM public.webhook_deliveries AS d USING public.punch_events AS e
 WHERE d.tenant_id = e.tenant_id AND d.punch_event_seq = e.seq AND (e.version <> 1 OR e.status <> 'valid');
DELETE FROM public.punch_events WHERE version <> 1 OR status <> 'valid';
DELETE FROM public.admin_preferences WHERE key = 'announce.feed-corrections';
SET LOCAL session_replication_role = origin;`

// fvSwitch sets tenant's switch to the SQL expression from ("NULL" closes it), as the owner -- the write the operator's
// op_set_feed_corrections makes (00166). Opening it marks the business RMS-connected first when it is not, as
// 00166's CHECK tenants_feed_corrections_need_rms demands; closing it leaves the mark.
func fvSwitch(t *testing.T, ctx context.Context, q opQuerier, tenant uuid.UUID, from string) {
	t.Helper()
	if _, err := q.Exec(ctx, `UPDATE tenants SET rms_connected_at = CASE WHEN `+from+` IS NULL THEN rms_connected_at ELSE coalesce(rms_connected_at, now()) END,
	                                  feed_corrections_from = `+from+` WHERE id = $1`, tenant); err != nil {
		t.Fatalf("set the feed's correction switch to %s: %v", from, err)
	}
}

// fvVoid voids record as tappa_app in KM's context with actor marked as the writer (00147's belt), and KEEPS it: the
// savepoint is released into tx, so the event the trigger wrote can be read after it. The marker is cleared again.
func fvVoid(t *testing.T, ctx context.Context, tx pgx.Tx, w mlWorld, record, actor uuid.UUID) error {
	t.Helper()
	return holdingAppIn(t, ctx, tx, w.km, func(sp pgx.Tx) error {
		if _, err := sp.Exec(ctx, `SELECT set_config('tappa.admin_actor', $1, true)`, actor.String()); err != nil {
			return err
		}
		if _, err := sp.Exec(ctx, voidSQL, w.km, record, "the feed carries this void", actor); err != nil {
			return err
		}
		_, err := sp.Exec(ctx, `SELECT set_config('tappa.admin_actor', '', true)`)
		return err
	})
}

// fvStr reads one text as the owner.
func fvStr(t *testing.T, ctx context.Context, q opQuerier, sql string, args ...any) string {
	t.Helper()
	var s string
	if err := q.QueryRow(ctx, sql, args...).Scan(&s); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return s
}

// fvBool reads one boolean as the owner.
func fvBool(t *testing.T, ctx context.Context, q opQuerier, sql string, args ...any) bool {
	t.Helper()
	var b bool
	if err := q.QueryRow(ctx, sql, args...).Scan(&b); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return b
}

// fvEvent is one punch_events row of a punch: its seq, version and status, everything else as one JSON text (the
// snapshot), and whether recorded_at is this transaction's now().
type fvEvent struct {
	seq      int64
	version  int32
	status   string
	snapshot string
	nowRec   bool
}

func fvEventsOf(t *testing.T, ctx context.Context, q opQuerier, punch uuid.UUID) []fvEvent {
	t.Helper()
	rows, err := q.Query(ctx, `
		SELECT seq, version, status, (to_jsonb(e) - 'seq' - 'version' - 'status' - 'recorded_at' - 'created_at')::text, recorded_at = now()
		  FROM punch_events AS e WHERE punch_id = $1 ORDER BY version, tenant_id`, punch)
	if err != nil {
		t.Fatal(err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (fvEvent, error) {
		var e fvEvent
		err := r.Scan(&e.seq, &e.version, &e.status, &e.snapshot, &e.nowRec)
		return e, err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// fvWorld is mlWorld with KM's API open (code KM, an active endpoint) and one ok tap of eOther, which wrote its v1
// event; the switch is still off.
func fvWorld(t *testing.T, ctx context.Context, tx pgx.Tx) (mlWorld, uuid.UUID) {
	t.Helper()
	w := mlNewWorld(t, ctx, tx)
	feedOpen(t, ctx, tx, w.km, "KM", true)
	r := vdRecord(t, ctx, tx, w, w.eOther, "ok", false)
	if ev := fvEventsOf(t, ctx, tx, r); len(ev) != 1 || ev[0].version != 1 || ev[0].status != "valid" {
		t.Fatalf("PREMISE: the ok tap's events are %+v, want one version 1 'valid'", ev)
	}
	return w, r
}

// TestFeedVoids00168_AVoidIsTheRecordsNextVersion (card choice 2, acceptance 2): with the switch open, the void of an
// ok tap writes the same punch_id's version 2, status 'voided', at the feed's next seq; every other column is the
// first event's (the snapshot, K-32) and recorded_at is the void's; the active endpoint gets one delivery of it. The
// first event is untouched.
func TestFeedVoids00168_AVoidIsTheRecordsNextVersion(t *testing.T) {
	ctx, tx := opTx(t)
	w, r := fvWorld(t, ctx, tx)
	first := fvEventsOf(t, ctx, tx, r)[0]
	fvSwitch(t, ctx, tx, w.km, "now()")
	mlPasses(t, fvVoid(t, ctx, tx, w, r, w.head), "the void")
	ev := fvEventsOf(t, ctx, tx, r)
	if len(ev) != 2 {
		t.Fatalf("after the void the record has %d events, want 2: %+v", len(ev), ev)
	}
	if ev[0] != first {
		t.Errorf("the first event changed: %+v, was %+v", ev[0], first)
	}
	v := ev[1]
	if v.version != 2 || v.status != "voided" {
		t.Errorf("the void's event is version %d %q, want 2 'voided'", v.version, v.status)
	}
	if v.seq != first.seq+1 || feedCounter(t, ctx, tx, w.km) != v.seq {
		t.Errorf("the void's event is seq %d (counter %d), want %d, the feed's next", v.seq, feedCounter(t, ctx, tx, w.km), first.seq+1)
	}
	if v.snapshot != first.snapshot {
		t.Errorf("the void's event does not copy the first event:\n %s\nwant\n %s", v.snapshot, first.snapshot)
	}
	if !v.nowRec {
		t.Error("the void's event is not recorded at the void's instant")
	}
	if n := feedDeliveries(t, ctx, tx, w.km, v.seq); n != 1 {
		t.Errorf("the void's event has %d deliveries, want 1 (the active endpoint)", n)
	}
	if n := opInt(t, ctx, tx, `SELECT count(*) FROM punch_events WHERE tenant_id = $1 AND punch_id <> $2 AND punch_tenant_id = $1`, w.km, r); n != 0 {
		t.Errorf("the void wrote %d events of other punches", n)
	}
}

// TestFeedVoids00168_TheSwitch (card choice 3, acceptance 1 and 5): each case in its own savepoint --
//   - off (NULL, every business's start): the void writes no event, takes no seq and queues no delivery;
//   - opened after the void's instant: nothing (a void written before the switch never flows);
//   - opened at the void's instant: the event (the instant is inclusive);
//   - closed after a void flowed: the next void writes nothing and the event that flowed stays;
//   - another business's switch open: this business's void writes nothing (the switch is per business).
func TestFeedVoids00168_TheSwitch(t *testing.T) {
	ctx, tx := opTx(t)
	w, r := fvWorld(t, ctx, tx)
	seq := feedCounter(t, ctx, tx, w.km)
	quiet := func(sp pgx.Tx, what string, id uuid.UUID) {
		t.Helper()
		if ev := fvEventsOf(t, ctx, sp, id); len(ev) != 1 {
			t.Errorf("%s: the record has %d events, want 1 (no correction)", what, len(ev))
		}
		if got := feedCounter(t, ctx, sp, w.km); got != seq {
			t.Errorf("%s: the counter moved %d -> %d", what, seq, got)
		}
		if n := opInt(t, ctx, sp, `SELECT count(*) FROM webhook_deliveries WHERE tenant_id = $1 AND punch_event_seq > $2`, w.km, seq); n != 0 {
			t.Errorf("%s: %d deliveries queued", what, n)
		}
	}
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		mlPasses(t, fvVoid(t, ctx, sp, w, r, w.head), "the void with the switch off")
		quiet(sp, "off", r)
	})
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		fvSwitch(t, ctx, sp, w.km, "now() + interval '1 second'")
		mlPasses(t, fvVoid(t, ctx, sp, w, r, w.head), "the void before the switch's instant")
		quiet(sp, "opened after the void", r)
	})
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		fvSwitch(t, ctx, sp, w.km, "now()")
		mlPasses(t, fvVoid(t, ctx, sp, w, r, w.head), "the void at the switch's instant")
		if ev := fvEventsOf(t, ctx, sp, r); len(ev) != 2 || ev[1].status != "voided" {
			t.Errorf("opened at the void's instant: the record's events are %+v, want the void's", ev)
		}
	})
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		fvSwitch(t, ctx, sp, w.km, "now()")
		mlPasses(t, fvVoid(t, ctx, sp, w, r, w.head), "the void while open")
		fvSwitch(t, ctx, sp, w.km, "NULL")
		later := vdRecord(t, ctx, sp, w, w.eOther, "ok", false)
		seq = feedCounter(t, ctx, sp, w.km)
		mlPasses(t, fvVoid(t, ctx, sp, w, later, w.head), "the void after closing")
		quiet(sp, "closed", later)
		if ev := fvEventsOf(t, ctx, sp, r); len(ev) != 2 || ev[1].status != "voided" {
			t.Errorf("closing the switch took the event that flowed: %+v", ev)
		}
	})
	seq = feedCounter(t, ctx, tx, w.km)
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		fvSwitch(t, ctx, sp, w.c, "now()")
		mlPasses(t, fvVoid(t, ctx, sp, w, r, w.head), "the void with another business's switch open")
		quiet(sp, "another business open", r)
	})
}

// TestFeedVoids00168_NoEventNoCorrection (card choice 2, acceptance 3): with the switch open, the void of a record that
// has no event writes none -- a flag never approved, a manual record (11b (a2): manual records do not enter the feed);
// CONTROL: an approved flag's event takes its correction like a tap's.
func TestFeedVoids00168_NoEventNoCorrection(t *testing.T) {
	ctx, tx := opTx(t)
	w, _ := fvWorld(t, ctx, tx)
	fvSwitch(t, ctx, tx, w.km, "now()")
	seq := feedCounter(t, ctx, tx, w.km)
	for _, c := range []struct {
		what string
		id   uuid.UUID
	}{
		{"a flag never approved", mlFlagged(t, ctx, tx, w, w.eOther)},
		{"a manual record", mlManualFlagged(t, ctx, tx, w, w.eOther, w.owner)},
	} {
		mlPasses(t, fvVoid(t, ctx, tx, w, c.id, w.head), "the void of "+c.what)
		if ev := fvEventsOf(t, ctx, tx, c.id); len(ev) != 0 {
			t.Errorf("the void of %s wrote %+v, want no event", c.what, ev)
		}
	}
	if got := feedCounter(t, ctx, tx, w.km); got != seq {
		t.Errorf("voids of records without events moved the counter %d -> %d", seq, got)
	}
	approved := mlFlagged(t, ctx, tx, w, w.eOther)
	mlPasses(t, feedReview(t, ctx, tx, w.km, w.head, approved, "approved"), "PREMISE: the flag's approval")
	mlPasses(t, fvVoid(t, ctx, tx, w, approved, w.owner), "CONTROL: the void of an approved flag")
	if ev := fvEventsOf(t, ctx, tx, approved); len(ev) != 2 || ev[1].version != 2 || ev[1].status != "voided" || ev[1].snapshot != ev[0].snapshot {
		t.Errorf("CONTROL: the approved flag's events are %+v, want its approval's event and the void's copy of it", ev)
	}
}

// TestFeedVoids00168_AHoldingPunchHasNoCorrection (acceptance 3; the security audit of 2026-12-24): with KM's switch
// open, the void of KM's employee's ok tap on KF's plaque is 00147's belt refusal (void_not_on_a_holding_record); with
// the belt set aside in a savepoint the void is written and still no event is -- KM's event of a holding punch is
// '{employer}' alone and KF's is KF's, so the void arm's roles predicate finds neither. CONTROL: KM's own ok tap's void
// writes its version 2.
func TestFeedVoids00168_AHoldingPunchHasNoCorrection(t *testing.T) {
	ctx, tx := opTx(t)
	w := feedWorldTx(t, ctx, tx, "")
	feedOpen(t, ctx, tx, w.km, "KM", true)
	actor := holdingNewAdmin(t, ctx, tx, w.km)
	fvSwitch(t, ctx, tx, w.km, "now()")
	void := func(q pgx.Tx, id uuid.UUID) error {
		return holdingAppIn(t, ctx, q, w.km, func(sp pgx.Tx) error {
			if _, err := sp.Exec(ctx, `SELECT set_config('tappa.admin_actor', $1, true)`, actor.String()); err != nil {
				return err
			}
			_, err := sp.Exec(ctx, voidSQL, w.km, id, "a holding void", actor)
			return err
		})
	}
	held := feedMust(t, ctx, tx, w.kmAtKF("nfc", "ok"))
	if ev := fvEventsOf(t, ctx, tx, held); len(ev) != 2 {
		t.Fatalf("PREMISE: the holding punch has %d events, want 2 (KM's and KF's)", len(ev))
	}
	mlRefused(t, void(tx, held), sqlstateCheckViolation, "void_not_on_a_holding_record", "a holding record is not voidable", "the void of a holding punch")
	holdingLockedSavepoint(t, tx, func(sp pgx.Tx) {
		if _, err := sp.Exec(ctx, `ALTER TABLE transaction_voids DISABLE TRIGGER transaction_voids_belt`); err != nil {
			t.Fatal(err)
		}
		mlPasses(t, void(sp, held), "PREMISE: the void with the belt set aside")
		ev := fvEventsOf(t, ctx, sp, held)
		if len(ev) != 2 {
			t.Errorf("with the belt set aside the holding punch's void wrote an event: %+v", ev)
		}
		for _, e := range ev {
			if e.version != 1 {
				t.Errorf("the holding punch has a version %d event: %+v", e.version, e)
			}
		}
	})
	own := feedMust(t, ctx, tx, w.own(w.km, w.kmEmployee, w.kmVenue, w.kmTag, "nfc", "ok"))
	mlPasses(t, void(tx, own), "CONTROL: the void of KM's own tap")
	if ev := fvEventsOf(t, ctx, tx, own); len(ev) != 2 || ev[1].version != 2 || ev[1].status != "voided" {
		t.Errorf("CONTROL: KM's own tap's events are %+v, want its version 1 and the void's version 2", ev)
	}
}

// TestFeedVoids00168_ASecondVoidStopsAtTheVoidsKey (card choice 5, acceptance 6): a second void of the record is
// transaction_voids_one_per_record's 23505 before any event -- punch_events_once is never reached, the record keeps its
// two events and the counter does not move.
func TestFeedVoids00168_ASecondVoidStopsAtTheVoidsKey(t *testing.T) {
	ctx, tx := opTx(t)
	w, r := fvWorld(t, ctx, tx)
	fvSwitch(t, ctx, tx, w.km, "now()")
	mlPasses(t, fvVoid(t, ctx, tx, w, r, w.head), "the first void")
	seq := feedCounter(t, ctx, tx, w.km)
	mlRefused(t, fvVoid(t, ctx, tx, w, r, w.owner), sqlstateUniqueViolation, "transaction_voids_one_per_record", "duplicate key", "a second void")
	if ev := fvEventsOf(t, ctx, tx, r); len(ev) != 2 {
		t.Errorf("after the refused second void the record has %d events, want 2", len(ev))
	}
	if got := feedCounter(t, ctx, tx, w.km); got != seq {
		t.Errorf("the refused second void moved the counter %d -> %d", seq, got)
	}
}

// TestRLS_FeedVoids00168_AVoidsEventIsItsBusinesss is the isolation test (CLAUDE.md §8) for a void's event,
// UNFILTERED: KM's void writes its event in KM; C's connection counts none of the punch's events, a connection with no
// tenant context counts none, and KM's own connection counts both (the positive control).
func TestRLS_FeedVoids00168_AVoidsEventIsItsBusinesss(t *testing.T) {
	ctx, tx := opTx(t)
	w, r := fvWorld(t, ctx, tx)
	fvSwitch(t, ctx, tx, w.km, "now()")
	mlPasses(t, fvVoid(t, ctx, tx, w, r, w.head), "the void")
	count := func(tenant uuid.UUID) int64 {
		t.Helper()
		var n int64
		if err := aiApp(t, ctx, tx, tenant, func(app pgx.Tx) error {
			return app.QueryRow(ctx, `SELECT count(*) FROM punch_events WHERE punch_id = $1`, r).Scan(&n)
		}); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := count(w.km); n != 2 {
		t.Fatalf("CONTROL: KM's connection counts %d of its punch's events, want 2", n)
	}
	if n := count(w.c); n != 0 {
		t.Errorf("C's connection counts %d of KM's events, want 0", n)
	}
	if n := count(uuid.Nil); n != 0 {
		t.Errorf("a connection with no tenant context counts %d events, want 0", n)
	}
}

// TestFeedVoids00168_TheWriterAndItsReach (card choice 4 (i)): the trigger is transaction_voids' AFTER INSERT row
// trigger and runs punch_feed (00168's body); tappa_feedwriter inserts version and status and reads exactly the
// columns the void arm keys on and copies, and the switch; tappa_app reads the switch and can neither insert nor update
// it (its writer is the operator's).
func TestFeedVoids00168_TheWriterAndItsReach(t *testing.T) {
	ctx, tx := opTx(t)
	var trig string
	if err := tx.QueryRow(ctx, `SELECT tgfoid::regprocedure::text || ' type=' || tgtype || ' enabled=' || tgenabled::text
	                              FROM pg_trigger WHERE tgrelid = 'public.transaction_voids'::regclass AND tgname = 'transaction_voids_punch_feed'`).Scan(&trig); err != nil {
		t.Fatalf("the void trigger: %v", err)
	}
	// tgtype 5 = ROW (1) | INSERT (4); AFTER is the absence of BEFORE (2).
	if trig != "punch_feed() type=5 enabled=O" {
		t.Errorf("the void trigger is %q, want punch_feed() after each inserted row, enabled", trig)
	}
	if sum := fvStr(t, ctx, tx, `SELECT md5(prosrc) FROM pg_proc WHERE oid = 'public.punch_feed()'::regprocedure`); sum != fvBodyMD5 {
		t.Errorf("punch_feed's body is %s, want 00168's %s", sum, fvBodyMD5)
	}
	for _, c := range []struct{ role, table, priv, want string }{
		{"tappa_feedwriter", "punch_events", "SELECT", fvReadColumns},
		{"tappa_feedwriter", "punch_events", "INSERT", feedwriterEventInsertColumns},
		{"tappa_feedwriter", "punch_events", "UPDATE", ""},
		{"tappa_feedwriter", "tenants", "SELECT", "id,api_enabled_at,api_code,feed_corrections_from"},
	} {
		if got := opColumns(t, ctx, tx, c.role, c.table, c.priv); got != c.want {
			t.Errorf("%s %s on %s:\n %s\nwant\n %s", c.role, c.priv, c.table, got, c.want)
		}
	}
	for _, c := range []struct {
		priv string
		want bool
	}{{"SELECT", true}, {"INSERT", false}, {"UPDATE", false}} {
		if got := fvBool(t, ctx, tx, `SELECT has_column_privilege('tappa_app', 'public.tenants', 'feed_corrections_from', $1)`, c.priv); got != c.want {
			t.Errorf("tappa_app %s on tenants.feed_corrections_from: %v, want %v", c.priv, got, c.want)
		}
	}
}

// TestFeedVoids00168_TheKeySetIsSeven: the announcement's dismissal goes through the product's write under the new
// key, and the constraint's set is exactly 00165's six and the new key -- a neighbour is still refused.
func TestFeedVoids00168_TheKeySetIsSeven(t *testing.T) {
	ctx, tx := opTx(t)
	tenant := aiTenant(t, ctx, tx)
	member := aiAdmin(t, ctx, tx, tenant, aiEmail())
	if err := prefWrite(t, ctx, tx, tenant, member, fvKey, annValue); err != nil {
		t.Fatalf("the dismissal through the product's write: %v", err)
	}
	for _, key := range []string{"announce.feed-correction", "announce.feed-corrections ", "announce.feed_corrections"} {
		prefWantConstraint(t, prefWrite(t, ctx, tx, tenant, member, key, annValue),
			sqlstateCheckViolation, "admin_preferences_key_known", "the key "+pgQuote(key))
	}
	def := fvStr(t, ctx, tx, `SELECT pg_get_constraintdef(oid) FROM pg_constraint
	                           WHERE conrelid = 'public.admin_preferences'::regclass AND conname = 'admin_preferences_key_known'`)
	for _, key := range append(slices.Clone(prefKeys), annKey, fvKey) {
		if !strings.Contains(def, "'"+key+"'") {
			t.Errorf("the constraint %s does not name %q", def, key)
		}
	}
	if n := strings.Count(def, "'::text"); n != 7 {
		t.Errorf("the constraint names %d keys, want 7: %s", n, def)
	}
}

// TestFeedVoids00168_OpensWithASecondsLockTimeout: the Up and the Down take ACCESS EXCLUSIVE on tenants and the feed;
// neither may queue a tap behind a long transaction.
func TestFeedVoids00168_OpensWithASecondsLockTimeout(t *testing.T) {
	const want = "SET LOCAL lock_timeout = '1s';"
	up, down := opMigrationSections(t, fvFile)
	for name, section := range map[string]string{"Up": up, "Down": down} {
		var first string
		for _, line := range strings.Split(section, "\n")[1:] {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "--") {
				continue
			}
			first = line
			break
		}
		if first != want {
			t.Errorf("%s's %s opens with %q, want %q", fvFile, name, first, want)
		}
	}
}

// fvSurface is what 00168 changes, read from the catalog.
func fvSurface(t *testing.T, ctx context.Context, q opQuerier) string {
	t.Helper()
	var b strings.Builder
	b.WriteString("column=" + fvStr(t, ctx, q, `SELECT coalesce((SELECT format_type(atttypid, atttypmod) FROM pg_attribute
	                                                 WHERE attrelid = 'public.tenants'::regclass AND attname = 'feed_corrections_from' AND NOT attisdropped), '-')`) + "\n")
	b.WriteString("checks=" + fvStr(t, ctx, q, `SELECT string_agg(conname || ' valid=' || convalidated || ' ' || pg_get_constraintdef(oid), '; ' ORDER BY conname)
	                                              FROM pg_constraint WHERE conrelid = 'public.punch_events'::regclass AND contype = 'c'
	                                               AND pg_get_constraintdef(oid) LIKE '%version%'`) + "\n")
	b.WriteString("keys=" + fvStr(t, ctx, q, `SELECT pg_get_constraintdef(oid) FROM pg_constraint
	                                            WHERE conrelid = 'public.admin_preferences'::regclass AND conname = 'admin_preferences_key_known'`) + "\n")
	b.WriteString("trigger=" + fvStr(t, ctx, q, `SELECT count(*)::text FROM pg_trigger
	                                               WHERE tgrelid = 'public.transaction_voids'::regclass AND tgname = 'transaction_voids_punch_feed'`) + "\n")
	b.WriteString("body=" + fvStr(t, ctx, q, `SELECT md5(prosrc) FROM pg_proc WHERE oid = 'public.punch_feed()'::regprocedure`) + "\n")
	for _, c := range []struct{ table, priv string }{{"punch_events", "SELECT"}, {"punch_events", "INSERT"}, {"tenants", "SELECT"}} {
		b.WriteString("tappa_feedwriter " + c.priv + " " + c.table + "=" + opColumns(t, ctx, q, "tappa_feedwriter", c.table, c.priv) + "\n")
	}
	return b.String()
}

// TestFeedVoids00168_TheDown (card choice 6, acceptance 7), in this test's transaction (rolled back), with the tables
// the Down locks taken first and the committed corrections set aside: over a void's event, and over a dismissal of the
// key, it refuses (55000) and the catalogue is HEAD's; as tappa_app it refuses at its runner guard (42501); run, the
// trigger and the reach are gone and the switch's column (00166's) stays, punch_events_v1 is back VALID by 00048's text, punch_feed is 00112's body
// and the key set is 00165's six, and no strong lock is taken outside its tables; a void then writes no event; the Up
// takes HEAD again, and a second Up refuses (55000).
func TestFeedVoids00168_TheDown(t *testing.T) {
	ctx, tx := opTx(t)
	up, down := opMigrationSections(t, fvFile)
	got := downTables(down)
	slices.Sort(got)
	got = slices.Compact(got)
	if !slices.Equal(got, fvDownTables) {
		t.Fatalf("PREMISE: downTables found %v in 00168's Down, want %v", got, fvDownTables)
	}
	lockForDowns(t, ctx, tx, fvDownTables)
	opRunSection(t, ctx, tx, fvSetAsideSQL, "set the committed corrections aside")
	head := fvSurface(t, ctx, tx)
	w, r := fvWorld(t, ctx, tx)
	refused := func(seed func(sp pgx.Tx), what, msg string) {
		t.Helper()
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
			seed(sp)
			err := holdingNestedRun(t, ctx, sp, down)
			var pg *pgconn.PgError
			if !errors.As(err, &pg) || pg.Code != sqlstatePrerequisiteState || !strings.Contains(pg.Message, msg) {
				t.Errorf("the Down over %s answered %v, want 55000 %q", what, err, msg)
			}
			if after := fvSurface(t, ctx, sp); after != head {
				t.Errorf("the Down over %s changed the catalogue:\n %s\nwant HEAD's\n %s", what, after, head)
			}
		})
	}
	refused(func(sp pgx.Tx) {
		fvSwitch(t, ctx, sp, w.km, "now()")
		mlPasses(t, fvVoid(t, ctx, sp, w, r, w.head), "PREMISE: the void")
	}, "a void's event", "migration 00168 Down: punch_events holds a void's event")
	refused(func(sp pgx.Tx) {
		mlPasses(t, prefWrite(t, ctx, sp, w.km, w.owner, fvKey, annValue), "PREMISE: the dismissal")
	}, "a dismissal", "migration 00168 Down: admin_preferences holds a dismissal of announce.feed-corrections")
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		err := opAs(t, ctx, sp, "tappa_app", func(app pgx.Tx) error {
			_, err := app.Conn().PgConn().Exec(ctx, down).ReadAll()
			return err
		})
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != sqlstateInsufficientPrivi || !strings.Contains(pg.Message, "migration 00168 Down: the running role") {
			t.Fatalf("the Down as tappa_app answered %v, want 42501 naming 00168's runner guard", err)
		}
	})
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		opRunSection(t, ctx, sp, down, "00168 Down")
		at167 := map[string]string{}
		for _, line := range strings.Split(strings.TrimSpace(fvSurface(t, ctx, sp)), "\n") {
			k, v, _ := strings.Cut(line, "=")
			at167[k] = v
		}
		for k, want := range map[string]string{
			"column":                               "timestamp with time zone", // 00166's: this Down leaves it
			"trigger":                              "0",
			"body":                                 fvBody00112MD5,
			"tappa_feedwriter SELECT punch_events": "",
			"tappa_feedwriter INSERT punch_events": holdingEventInsertColumns,
			"tappa_feedwriter SELECT tenants":      "id,api_enabled_at,api_code",
		} {
			if at167[k] != want {
				t.Errorf("after 00168's Down %s is %q, want 00167's %q", k, at167[k], want)
			}
		}
		if c := at167["checks"]; !strings.HasPrefix(c, "punch_events_v1 valid=true ") || strings.Contains(c, "voided") || strings.Contains(c, ";") {
			t.Errorf("after 00168's Down the version CHECK is %q, want punch_events_v1 alone, VALID, without 'voided'", c)
		}
		if k := at167["keys"]; strings.Contains(k, fvKey) || strings.Count(k, "'::text") != 6 || !strings.Contains(k, "'"+annKey+"'") {
			t.Errorf("after 00168's Down the key set is %q, want 00165's six", k)
		}
		if extra := strongTableLocksOutside(t, ctx, sp, fvDownTables); len(extra) > 0 {
			t.Errorf("the Down took a strong lock on %v, outside the tables it names", extra)
		}
		mlPasses(t, fvVoid(t, ctx, sp, w, r, w.head), "a void with 00168 down")
		if ev := fvEventsOf(t, ctx, sp, r); len(ev) != 1 {
			t.Errorf("with 00168 down a void wrote an event: %+v", ev)
		}
		opRunSection(t, ctx, sp, up, "00168 Up again")
		if again := fvSurface(t, ctx, sp); again != head {
			t.Errorf("after the Up again:\n %s\nwant HEAD's\n %s", again, head)
		}
	})
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		err := holdingNestedRun(t, ctx, sp, up)
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != sqlstatePrerequisiteState || !strings.Contains(pg.Message, "migration 00168 (M17-46)") {
			t.Errorf("a second Up answered %v, want 55000 naming 00168", err)
		}
	})
}

// TestFeedVoids00168_ANeverOpenedBusinessReadsAsBefore (acceptance 1, the guard the card asks for): a business whose
// switch was never opened reads its feed -- every punch_events row and every delivery the API serves and the webhook
// sends -- byte for byte the same after a void with 00168 as without it. Both sides are computed in this test's
// transaction from the same record and the same void (the without side after 00168's Down), so the comparison is of
// the rows the readers serialise, not of a stored file. CONTROL: the same void with the switch open reads differently.
func TestFeedVoids00168_ANeverOpenedBusinessReadsAsBefore(t *testing.T) {
	ctx, tx := opTx(t)
	_, down := opMigrationSections(t, fvFile)
	lockForDowns(t, ctx, tx, fvDownTables)
	opRunSection(t, ctx, tx, fvSetAsideSQL, "set the committed corrections aside")
	w, r := fvWorld(t, ctx, tx)
	read := func(q pgx.Tx) string {
		t.Helper()
		return fvStr(t, ctx, q, `SELECT coalesce((SELECT jsonb_agg(to_jsonb(e) ORDER BY e.seq) FROM punch_events AS e WHERE e.tenant_id = $1), '[]')::text
		                             || ' | ' ||
		                             coalesce((SELECT jsonb_agg(to_jsonb(d) - 'id' ORDER BY d.punch_event_seq) FROM webhook_deliveries AS d WHERE d.tenant_id = $1), '[]')::text`, w.km)
	}
	var with, without string
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		mlPasses(t, fvVoid(t, ctx, sp, w, r, w.head), "the void with 00168")
		with = read(sp)
	})
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		opRunSection(t, ctx, sp, down, "00168 Down")
		mlPasses(t, fvVoid(t, ctx, sp, w, r, w.head), "the void without 00168")
		without = read(sp)
	})
	if with != without {
		t.Errorf("a never-opened business's feed after a void:\n %s\nwithout 00168:\n %s", with, without)
	}
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		fvSwitch(t, ctx, sp, w.km, "now()")
		mlPasses(t, fvVoid(t, ctx, sp, w, r, w.head), "CONTROL: the void with the switch open")
		if read(sp) == without {
			t.Error("CONTROL: the opened business's feed reads as the never-opened one's -- the comparison sees nothing")
		}
	})
}
