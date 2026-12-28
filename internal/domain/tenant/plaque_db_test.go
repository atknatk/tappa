package tenant

// plaque_db_test.go -- M6-06 phase B's plaque path against REAL Postgres.
//
// 🔴 A FAKE CANNOT TEST ANY OF THIS, and the properties below are exactly the ones
// a mock would agree with unconditionally:
//
//   - the RETIRE and the BIND share ONE TRANSACTION. Split across two, a failure in
//     between leaves an entrance whose old plaque is retired and whose new one is
//     still in a box -- every tap there rejected, nothing on any screen saying why.
//     Measured by making the SECOND half fail and reading the FIRST half back.
//   - the audit rows share that same transaction. `tags` has no updated_at, so a
//     trail that can be lost while the change survives means the plaque every tap
//     at that door is authenticated by changed with no record of who did it.
//   - the OLD ROW IS NOT DELETED and cannot be: 00004 revokes DELETE from
//     tappa_app. That is the card's own criterion and it is a GRANT, not a habit.
//   - section 4.5. A foreign uid writes nothing, and it is REFUSED rather than
//     erroring, because the explicit tenant predicate and the RLS policy both bite.
//   - section 4.7. No query on this path RETURNS aes_key_ref, and no type on it can
//     hold one. ⚠️ TWO NETS, AND NEITHER IS "THE WALL" -- this header called the
//     reflection test that until 2026-08-24, while the scan at the bottom of this
//     file calls itself "the OTHER half". The reflection test pins the TYPES on this
//     path; the SQL scan pins the permitted statement TEXT and is measurably
//     incomplete (see its own header); and the load-bearing third is
//     cmd/tappa/storekeyshape_test.go, which pins the generated return SHAPES.
//
// FIXTURES ARE NOT CLEANED UP, for the reason venue_db_test.go states: audit_log is
// append-only (00005) and `tags` cannot be deleted at all by this role. Fresh random
// ids keep runs from colliding, and `make db-reset` clears the development database.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"reflect"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
	"github.com/atknatk/tappa/test/dbenv"
	"github.com/atknatk/tappa/test/fixtures"
)

// plaqueFixture is one tenant with two venues, plus a SECOND tenant to attack it
// from.
type plaqueFixture struct {
	data    *db.DB
	plaques *Plaques
	trail   *audit.Recorder

	tenantID   uuid.UUID
	locationID uuid.UUID
	otherWall  uuid.UUID
	employeeID uuid.UUID
	actorID    uuid.UUID

	foreignTenant uuid.UUID
	foreignVenue  uuid.UUID
}

func newPlaqueFixture(t *testing.T) *plaqueFixture {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dbenv.Skip(t, "DATABASE_URL not set; skipping plaque tests (real Postgres required)")
	}
	data, err := db.New(context.Background(), &config.Config{DatabaseURL: config.NewDSN(dsn)})
	if err != nil {
		t.Fatalf("db.New: %v", err)
	}
	t.Cleanup(data.Close)

	trail, err := audit.New(data)
	if err != nil {
		t.Fatalf("audit.New: %v", err)
	}
	plaques, err := NewPlaques(data, trail, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("NewPlaques: %v", err)
	}
	f := &plaqueFixture{
		data: data, plaques: plaques, trail: trail,
		tenantID: uuid.New(), locationID: uuid.New(), otherWall: uuid.New(),
		employeeID: uuid.New(), actorID: uuid.New(),
		foreignTenant: uuid.New(), foreignVenue: uuid.New(),
	}
	f.seedTenant(t, f.tenantID, f.locationID, f.otherWall)
	f.seedTenant(t, f.foreignTenant, f.foreignVenue, uuid.New())
	return f
}

func (f *plaqueFixture) seedTenant(t *testing.T, tenantID, wall, second uuid.UUID) {
	t.Helper()
	err := f.data.WithTenant(context.Background(), tenantID, func(ctx context.Context, tx pgx.Tx) error {
		if _, e := tx.Exec(ctx,
			`INSERT INTO tenants (id, name, vat_number, business_type, structure)
			 VALUES ($1, 'Kebab Factory Ltd', $2, 'restaurant', 'multi')`,
			// THE FULL UUID, NOT ITS FIRST EIGHT HEX DIGITS. vat_number is UNIQUE and a
			// 32-bit slice of it collided about once every 89 suite runs against this
			// development database (measured in the data-layer round); the whole uuid is
			// 122 random bits.
			tenantID, "VAT-"+tenantID.String()); e != nil {
			return e
		}
		for _, id := range []uuid.UUID{wall, second} {
			if _, e := tx.Exec(ctx,
				`INSERT INTO locations (id, tenant_id, name, static_ips)
				 VALUES ($1, $2, 'St Julians', '{192.168.1.0/24}')`, id, tenantID); e != nil {
				return e
			}
		}
		if tenantID != f.tenantID {
			return nil
		}
		_, e := tx.Exec(ctx,
			`INSERT INTO employees (id, tenant_id, location_id, full_name, status, invited_at)
			 VALUES ($1, $2, $3, 'Maria Borg', 'active', now())`,
			f.employeeID, tenantID, wall)
		return e
	})
	if err != nil {
		t.Fatalf("seed tenant: %v", err)
	}
}

// load inserts a plaque the way TAPPA'S LOADER would -- a two-byte placeholder in
// aes_key_ref, this tenant, and the caller's status and wall.
//
// 🔴 NO QUERY **THIS PACKAGE** REACHES DOES THIS, which is the inventory model as a
// fixture: creating a plaque means holding its key, so it is not the panel's to do.
// This stands in for the M8-05 loader.
//
// ⚠️ IT USED TO SAY "db/queries/tags.sql ships no INSERT over `tags`" AND THAT
// EXPIRED ON 2026-08-24 (M8-05 FAZ B2c-2a): the file now carries InsertUnassigned,
// the encode endpoint's loader, which connects as tappa_app. The fixture's reason
// for existing is unchanged — this package still has no such query — but the reason
// is about THIS PACKAGE, not about that file.
//
// wall == uuid.Nil produces STOCK: location_id NULL. The status and the wall travel
// together because 00013's CHECKs bind them, so a fixture cannot build the state the
// schema forbids.
//
// 🔴 IT FINISHES THE ENCODE, BECAUSE THE LOADER IT STANDS IN FOR DOES (M10 F0-6).
// ADR 0017 §5.1 writes the row at step 3 and stamps encoded_at at step 9, and a
// plaque the panel can mount is one that reached step 9. The stamp is written by
// store.MarkTagEncoded — the encode flow's OWN statement — rather than by a
// hand-written UPDATE, so the fixture takes the path the product takes and 00022's
// "never settable at INSERT" trigger is honoured rather than dodged. A plaque whose
// round died between the two steps is loadUnrecorded, and only the tests about that
// state use it.
func (f *plaqueFixture) load(t *testing.T, tenantID uuid.UUID, status string, wall uuid.UUID) string {
	t.Helper()
	return f.loadUID(t, tenantID, newPlaqueUID(t), status, wall)
}

func (f *plaqueFixture) loadUID(t *testing.T, tenantID uuid.UUID, uid, status string, wall uuid.UUID) string {
	t.Helper()
	return f.loadStamped(t, tenantID, uid, status, wall, true)
}

// loadUnrecorded is incident A-1's row: loaded at step 3, never stamped at step 9.
// With status active it is Rusty Bar's plaque — on a wall from before the gate.
func (f *plaqueFixture) loadUnrecorded(t *testing.T, tenantID uuid.UUID, status string, wall uuid.UUID) string {
	t.Helper()
	return f.loadStamped(t, tenantID, newPlaqueUID(t), status, wall, false)
}

func (f *plaqueFixture) loadStamped(t *testing.T, tenantID uuid.UUID, uid, status string, wall uuid.UUID, stamped bool) string {
	t.Helper()
	// Born in stock, then stamped / mounted / counted the product's way (fixtures.LoadPlaque;
	// 00100, T76). Incident A-1's row -- active and never stamped -- no statement reaches since
	// 00100, so the owner writes it as a row born before it (fixtures.LoadLegacyUnstampedActive).
	plaque := fixtures.Plaque{UID: uid, TenantID: tenantID, Wall: wall, Status: status, LastCtr: 41, Unstamped: !stamped}
	if status == PlaqueActive && !stamped {
		dsn := os.Getenv("DATABASE_MIGRATE_URL")
		if dsn == "" {
			dbenv.Skip(t, "DATABASE_MIGRATE_URL not set; incident A-1's row is written by the owner")
		}
		ctx := context.Background()
		owner, err := pgx.Connect(ctx, dsn)
		if err != nil {
			t.Fatalf("connect as the owner: %v", err)
		}
		defer func() { _ = owner.Close(ctx) }()
		tx, err := owner.Begin(ctx)
		if err != nil {
			t.Fatalf("load plaque (A-1): begin: %v", err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		if err := fixtures.LoadLegacyUnstampedActive(ctx, tx, plaque); err != nil {
			t.Fatalf("load plaque (A-1): %v", err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatalf("load plaque (A-1): commit: %v", err)
		}
		return uid
	}
	err := f.data.WithTenant(context.Background(), tenantID, func(ctx context.Context, tx pgx.Tx) error {
		return fixtures.LoadPlaque(ctx, tx, plaque)
	})
	if err != nil {
		t.Fatalf("load plaque (%s, stamped=%v): %v", status, stamped, err)
	}
	return uid
}

// encodedAt reads the stamp straight out of the table, bypassing the domain.
func (f *plaqueFixture) encodedAt(t *testing.T, uid string) *time.Time {
	t.Helper()
	var at *time.Time
	if err := f.data.WithTenant(context.Background(), f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT encoded_at FROM tags WHERE tenant_id = $1 AND uid = $2`,
			f.tenantID, uid).Scan(&at)
	}); err != nil {
		t.Fatalf("read encoded_at: %v", err)
	}
	return at
}

// auditRowsIn is auditRows for ANY tenant, so an isolation test can assert that a
// refusal left nothing in the other business's trail either.
func (f *plaqueFixture) auditRowsIn(t *testing.T, tenantID uuid.UUID, action, target string) int {
	t.Helper()
	var n int
	if err := f.data.WithTenant(context.Background(), tenantID, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx,
			`SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND action = $2 AND target = $3`,
			tenantID, action, target).Scan(&n)
	}); err != nil {
		t.Fatalf("count audit rows: %v", err)
	}
	return n
}

func newPlaqueUID(t *testing.T) string {
	t.Helper()
	b := make([]byte, 7)
	if _, err := rand.Read(b); err != nil {
		t.Fatalf("rand: %v", err)
	}
	// UPPER CASE, which is the only spelling migration 00013 accepts for a NEW row.
	return strings.ToUpper(hex.EncodeToString(b))
}

// row reads a plaque straight out of the table, bypassing the domain, so an
// assertion about what was STORED is not an assertion about what was returned.
func (f *plaqueFixture) row(t *testing.T, uid string) (status string, wall *uuid.UUID, retiredAt *time.Time, replacedBy *string) {
	t.Helper()
	err := f.data.WithTenant(context.Background(), f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx,
			`SELECT status, location_id, retired_at, replaced_by FROM tags
			 WHERE tenant_id = $1 AND uid = $2`, f.tenantID, uid).
			Scan(&status, &wall, &retiredAt, &replacedBy)
	})
	if err != nil {
		t.Fatalf("read plaque row: %v", err)
	}
	return status, wall, retiredAt, replacedBy
}

func (f *plaqueFixture) auditRows(t *testing.T, action, target string) int {
	t.Helper()
	var n int
	err := f.data.WithTenant(context.Background(), f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx,
			`SELECT count(*) FROM audit_log
			 WHERE tenant_id = $1 AND action = $2 AND target = $3`,
			f.tenantID, action, target).Scan(&n)
	})
	if err != nil {
		t.Fatalf("count audit rows: %v", err)
	}
	return n
}

func (f *plaqueFixture) auditDetail(t *testing.T, action, target string) string {
	t.Helper()
	var detail string
	err := f.data.WithTenant(context.Background(), f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx,
			`SELECT detail::text FROM audit_log
			 WHERE tenant_id = $1 AND action = $2 AND target = $3
			 ORDER BY at DESC LIMIT 1`, f.tenantID, action, target).Scan(&detail)
	})
	if err != nil {
		t.Fatalf("read audit detail: %v", err)
	}
	return detail
}

// seedTap writes one transaction for a plaque so "last seen" has something to find.
func (f *plaqueFixture) seedTap(t *testing.T, uid string, ago time.Duration) {
	t.Helper()
	// As the owner: the row is aged, and since 00088 tappa_app cannot name created_at.
	err := ownerTenantTx(t, f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		// THE COLUMN SET IS checkin_db_test.go's seedAgedRecord, not one invented here:
		// `transactions` carries transactions_ok_has_direction and
		// transactions_policy_decision_consistent, so a hand-built row is refused unless
		// the verdict, the direction and the policy columns agree.
		_, e := tx.Exec(ctx,
			`INSERT INTO transactions (tenant_id, employee_id, location_id, tag_uid, type,
			                           occurred_at, created_at, verdict, channel, sun_valid, trust)
			 VALUES ($1, $2, $3, $4, 'in', now() - $5::interval, now() - $5::interval,
			         'ok', 'nfc', true, 100)`,
			f.tenantID, f.employeeID, f.locationID, uid, ago.String())
		return e
	})
	if err != nil {
		t.Fatalf("seed tap: %v", err)
	}
}

// --- the list ------------------------------------------------------------------

// TestPlaquesDB_ScreenCarriesTheFiveColumnsAndNeverInventsALastSeen is the card's
// first criterion -- uid, status, bound location, last_ctr, last seen -- plus the
// one thing that criterion is easy to get wrong.
//
// 🔴 "NEVER TAPPED" IS THE ABSENCE OF A STAMP, NOT A ZERO ONE. A zero time.Time is
// orderable, formattable and wrong; it is the twin of reading a NULL location as
// uuid.Nil, which is the defect this milestone inherited. ListTagLastSeen returns no
// row at all for an untapped plaque, and this asserts the nil survives the merge.
func TestPlaquesDB_ScreenCarriesTheFiveColumnsAndNeverInventsALastSeen(t *testing.T) {
	f := newPlaqueFixture(t)
	mounted := f.load(t, f.tenantID, PlaqueActive, f.locationID)
	stock := f.load(t, f.tenantID, PlaqueUnassigned, uuid.Nil)
	f.seedTap(t, mounted, 2*time.Hour)

	screen, err := f.plaques.Screen(context.Background(), f.tenantID, permission.ViewAll())
	if err != nil {
		t.Fatalf("Screen: %v", err)
	}
	byUID := map[string]Plaque{}
	for _, p := range screen.Plaques {
		byUID[p.UID] = p
	}
	got, ok := byUID[mounted]
	if !ok {
		t.Fatalf("the mounted plaque is missing from the screen")
	}
	if got.Status != PlaqueActive {
		t.Errorf("status = %q, want active", got.Status)
	}
	if got.LocationID == nil || *got.LocationID != f.locationID {
		t.Errorf("location = %v, want %s", got.LocationID, f.locationID)
	}
	if got.LastCtr != 41 {
		t.Errorf("last_ctr = %d, want 41", got.LastCtr)
	}
	if got.LastSeen == nil {
		t.Errorf("last_seen = nil for a plaque that HAS been tapped")
	}

	box, ok := byUID[stock]
	if !ok {
		t.Fatalf("the stock plaque is missing from the screen")
	}
	if box.LocationID != nil {
		t.Errorf("a plaque in stock has location = %v, want nil (that is what stock IS)", box.LocationID)
	}
	if box.LastSeen != nil {
		t.Errorf("last_seen = %v for a plaque that has NEVER been tapped; the absence "+
			"must stay an absence", box.LastSeen)
	}
	if !box.InStock() {
		t.Errorf("InStock() = false for status %q", box.Status)
	}
	if screen.Zone == nil {
		t.Errorf("Zone = nil; every stamp on the screen is rendered in it")
	}
}

// TestPlaquesDB_TheReplacementChainReadsBOTHWays. The schema stores it forwards
// (replaced_by); the backward step is derived in Go from the same list. Both ends
// are the card's "tag history is visible" criterion.
func TestPlaquesDB_TheReplacementChainReadsBOTHWays(t *testing.T) {
	f := newPlaqueFixture(t)
	old := f.load(t, f.tenantID, PlaqueActive, f.locationID)
	fresh := f.load(t, f.tenantID, PlaqueUnassigned, uuid.Nil)

	if _, err := f.plaques.Replace(context.Background(), ReplaceCommand{
		TenantID: f.tenantID, ActorID: f.actorID,
		RetiringUID: old, SuccessorUID: CanonicalUID(fresh), VenueName: "St Julians",
	}); err != nil {
		t.Fatalf("Replace: %v", err)
	}

	screen, err := f.plaques.Screen(context.Background(), f.tenantID, permission.ViewAll())
	if err != nil {
		t.Fatalf("Screen: %v", err)
	}
	byUID := map[string]Plaque{}
	for _, p := range screen.Plaques {
		byUID[p.UID] = p
	}
	if got := byUID[old].ReplacedBy; got != fresh {
		t.Errorf("old.ReplacedBy = %q, want %s", got, fresh)
	}
	if got := byUID[fresh].Replaces; got != old {
		t.Errorf("new.Replaces = %q, want %s -- the backward half of the chain is "+
			"derived in Go and this is the only thing that proves it", got, old)
	}
}

// TestPlaquesDB_HistoryAnswersWHOTookThePlaqueOffTheWall is the audit half of the
// card's "tag history is visible (audit)" criterion.
//
// 🔴 IT IS THE HALF THE `tags` ROW CANNOT ANSWER. The row carries created_at,
// retired_at and the replaced_by chain, so the docket can already say what happened
// and when; it has no actor column, so "who did this?" — the question a manager
// arrives with when a door has stopped working — is answerable only from the trail.
func TestPlaquesDB_HistoryAnswersWHOTookThePlaqueOffTheWall(t *testing.T) {
	f := newPlaqueFixture(t)
	f.namedAdmin(t, f.actorID, "Rita Camilleri")
	old := f.load(t, f.tenantID, PlaqueActive, f.locationID)
	fresh := f.load(t, f.tenantID, PlaqueUnassigned, uuid.Nil)

	if _, err := f.plaques.Replace(context.Background(), ReplaceCommand{
		TenantID: f.tenantID, ActorID: f.actorID,
		RetiringUID: old, SuccessorUID: CanonicalUID(fresh), VenueName: "St Julians",
	}); err != nil {
		t.Fatalf("Replace: %v", err)
	}

	retired, err := f.plaques.History(context.Background(), f.tenantID, old)
	if err != nil {
		t.Fatalf("History: %v", err)
	}
	if len(retired) != 1 {
		t.Fatalf("the retired plaque has %d trail entries, want 1", len(retired))
	}
	if retired[0].Action != ActionPlaqueRetired {
		t.Errorf("action = %q, want %q", retired[0].Action, ActionPlaqueRetired)
	}
	if retired[0].ActorName != "Rita Camilleri" {
		t.Errorf("actor = %q, want the admin's name JOINED from admin_users — a name "+
			"stored in the trail would be the name at write time and would drift",
			retired[0].ActorName)
	}
	if retired[0].At.IsZero() {
		t.Errorf("the entry carries no time")
	}

	mounted, err := f.plaques.History(context.Background(), f.tenantID, fresh)
	if err != nil {
		t.Fatalf("History: %v", err)
	}
	if len(mounted) != 1 || mounted[0].Action != ActionPlaqueMounted {
		t.Fatalf("the successor's trail = %v, want one plaque.mounted entry", mounted)
	}

	// 🔴 §4.5: ANOTHER BUSINESS'S PLAQUE HAS NO HISTORY HERE. The uid is a global
	// primary key printed on a wall, so this is the one identifier an attacker can
	// simply read.
	theirs := f.load(t, f.foreignTenant, PlaqueActive, f.foreignVenue)
	if got, err := f.plaques.History(context.Background(), f.tenantID, theirs); err != nil || len(got) != 0 {
		t.Fatalf("History for another business's plaque = (%v, %v), want empty", got, err)
	}
}

// namedAdmin registers the actor in admin_users so the trail's LEFT JOIN has a name
// to find. Without it the join is exercised only on its NULL side, which is the
// arm that passes for the wrong reason.
func (f *plaqueFixture) namedAdmin(t *testing.T, id uuid.UUID, name string) {
	t.Helper()
	if err := f.data.WithTenant(context.Background(), f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		_, e := tx.Exec(ctx,
			`INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role, status)
			 VALUES ($1, $2, $3, $4, $5, 'owner', 'active')`,
			id, f.tenantID, name, "plaque-"+id.String()+"@m6.example", fixtures.UnusablePasswordHash)
		return e
	}); err != nil {
		t.Fatalf("register the admin: %v", err)
	}
}

// TestPlaquesDB_TheTwoAuditPayloadsCarryEXACTLYTheseKeys is C4: the allow-list net
// phase A puts on location.delete_refused, applied to the two payloads this file
// writes.
//
// 🔴 A FORBIDDEN-STRING SCAN WAS BEATEN IN ONE EDIT ON THE OTHER PAYLOAD — a session
// id dropped into a free-text field passed a seven-word denylist, because a uuid
// contains none of those words. So the check is the KEY SET, exactly: a new field
// fails here until somebody adds it with a reason, which is the moment to ask what
// it carries. §4.7.
func TestPlaquesDB_TheTwoAuditPayloadsCarryEXACTLYTheseKeys(t *testing.T) {
	tests := []struct {
		name string
		val  any
		want []string
	}{
		{"plaque.mounted", mountedDetail{}, []string{"from_status", "location_id", "name", "replaces"}},
		{"plaque.retired", retiredDetail{}, []string{"last_ctr", "location_id", "name"}},
		{"plaque.unmounted", unmountedDetail{}, []string{"from_status", "location_id", "name"}},
		// M10 F0-6. No location_id, deliberately — refusedMountDetail says why.
		{"plaque.mount_refused", refusedMountDetail{}, []string{"act", "name", "outcome", "reason", "replaces"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(tc.val)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			var got map[string]any
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			keys := make([]string, 0, len(got))
			for k := range got {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			if strings.Join(keys, ",") != strings.Join(tc.want, ",") {
				t.Fatalf("%s detail keys = %v, want exactly %v", tc.name, keys, tc.want)
			}
			// 🔴 AND NO omitempty ON ANY OF THEM — the lesson deletedDetail records. The
			// zero value above is marshalled precisely so an ABSENT key shows up as a
			// missing one: a key that disappears when empty makes "there was none"
			// indistinguishable from "that version did not record it" (§4.6).
		})
	}
}

// --- mounting -------------------------------------------------------------------

// TestPlaquesDB_MountBindsStockAndWritesTheTrailInOneTransaction.
func TestPlaquesDB_MountBindsStockAndWritesTheTrailInOneTransaction(t *testing.T) {
	f := newPlaqueFixture(t)
	uid := f.load(t, f.tenantID, PlaqueUnassigned, uuid.Nil)

	got, err := f.plaques.Mount(context.Background(), MountCommand{
		TenantID: f.tenantID, ActorID: f.actorID, UID: uid,
		LocationID: f.locationID, VenueName: "St Julians",
	})
	if err != nil {
		t.Fatalf("Mount: %v", err)
	}
	if !got.OnAWall() {
		t.Fatalf("returned status = %q, want active", got.Status)
	}
	status, wall, _, _ := f.row(t, uid)
	if status != PlaqueActive || wall == nil || *wall != f.locationID {
		t.Fatalf("stored row = (%s, %v), want (active, %s)", status, wall, f.locationID)
	}
	if n := f.auditRows(t, ActionPlaqueMounted, uid); n != 1 {
		t.Fatalf("plaque.mounted rows = %d, want 1", n)
	}
	if d := f.auditDetail(t, ActionPlaqueMounted, uid); !strings.Contains(d, "St Julians") {
		t.Fatalf("trail detail = %s, want the venue name in `name` (the acknowledgement "+
			"reads it from THERE, never from the URL)", d)
	}
}

// TestPlaquesDB_MountingSomethingAlreadyOnAWallIsRefusedNotOverwritten. The
// precondition lives in the statement's own WHERE, so this is the race two managers
// produce -- and the answer must be a sentence, not a silent re-bind.
func TestPlaquesDB_MountingSomethingAlreadyOnAWallIsRefusedNotOverwritten(t *testing.T) {
	f := newPlaqueFixture(t)
	uid := f.load(t, f.tenantID, PlaqueActive, f.locationID)

	_, err := f.plaques.Mount(context.Background(), MountCommand{
		TenantID: f.tenantID, ActorID: f.actorID, UID: uid, LocationID: f.otherWall,
	})
	if !errors.Is(err, ErrPlaqueNotInStock) {
		t.Fatalf("Mount on an active plaque = %v, want ErrPlaqueNotInStock", err)
	}
	_, wall, _, _ := f.row(t, uid)
	if wall == nil || *wall != f.locationID {
		t.Fatalf("the wall moved to %v; a refused mount must change nothing", wall)
	}
	if n := f.auditRows(t, ActionPlaqueMounted, uid); n != 0 {
		t.Fatalf("plaque.mounted rows = %d after a refusal, want 0", n)
	}
}

// TestPlaquesDB_MountingOntoAnotherBusinessesVenueIsRefused is section 4.5 at the
// key rather than at the predicate: the composite FK (location_id, tenant_id) ->
// locations (id, tenant_id) is what makes a cross-tenant bind structurally
// impossible, and the domain turns the 23503 into a sentence rather than a 500.
func TestPlaquesDB_MountingOntoAnotherBusinessesVenueIsRefused(t *testing.T) {
	f := newPlaqueFixture(t)
	uid := f.load(t, f.tenantID, PlaqueUnassigned, uuid.Nil)

	_, err := f.plaques.Mount(context.Background(), MountCommand{
		TenantID: f.tenantID, ActorID: f.actorID, UID: uid, LocationID: f.foreignVenue,
	})
	if !errors.Is(err, ErrUnknownVenue) {
		t.Fatalf("Mount onto another business's venue = %v, want ErrUnknownVenue", err)
	}
	status, wall, _, _ := f.row(t, uid)
	if status != PlaqueUnassigned || wall != nil {
		t.Fatalf("row = (%s, %v) after a refused cross-tenant mount, want (unassigned, nil)",
			status, wall)
	}
}

// --- the encode gate (M10 F0-6, incident A-1) ------------------------------------
//
// 🔴 WHAT HAPPENED, 2026-09-24, live pilot: a re-encode of an already-personalised
// chip died at WriteData with 91AE, the step-3 row stayed without its step-9 stamp,
// the panel mounted it at Rusty Bar, and the door took 12 taps with 0 valid. These
// tests hold the gate that makes that unrepeatable, against real Postgres, and read
// every outcome back out of the TABLE rather than trusting what the domain returned.

// TestPlaquesDB_APlaqueWithNoRecordedEncodeCannotBeMounted is the gate itself.
func TestPlaquesDB_APlaqueWithNoRecordedEncodeCannotBeMounted(t *testing.T) {
	f := newPlaqueFixture(t)
	f.namedAdmin(t, f.actorID, "Rita Camilleri")
	uid := f.loadUnrecorded(t, f.tenantID, PlaqueUnassigned, uuid.Nil)

	// The domain reads it as what it is before anybody presses anything.
	read, err := f.plaques.Plaque(context.Background(), f.tenantID, uid)
	if err != nil {
		t.Fatalf("Plaque: %v", err)
	}
	if read.Encoded() || read.EncodedAt != nil {
		t.Fatalf("an unstamped row reads Encoded()=%v EncodedAt=%v; the stamp is the only "+
			"thing that may say so", read.Encoded(), read.EncodedAt)
	}

	_, err = f.plaques.Mount(context.Background(), MountCommand{
		TenantID: f.tenantID, ActorID: f.actorID, UID: uid,
		LocationID: f.locationID, VenueName: "KF Rusty Bar",
	})
	if !errors.Is(err, ErrPlaqueNotEncoded) {
		t.Fatalf("Mount of an unstamped plaque = %v, want ErrPlaqueNotEncoded", err)
	}
	// 🔴 0 UPDATE, read from the table: still in the box, still without a wall.
	status, wall, _, _ := f.row(t, uid)
	if status != PlaqueUnassigned || wall != nil {
		t.Fatalf("stored row = (%s, %v) after a refused mount, want (unassigned, nil)", status, wall)
	}
	if n := f.auditRows(t, ActionPlaqueMounted, uid); n != 0 {
		t.Fatalf("plaque.mounted rows = %d after a refusal, want 0", n)
	}
	// 🔴 AND THE ATTEMPT IS IN THE TENANT'S OWN TRAIL — its own transaction, since the
	// act's rolled back — with the actor from the command and the facts the server
	// established.
	if n := f.auditRows(t, ActionPlaqueMountRefused, uid); n != 1 {
		t.Fatalf("plaque.mount_refused rows = %d, want 1", n)
	}
	var d refusedMountDetail
	if err := json.Unmarshal([]byte(f.auditDetail(t, ActionPlaqueMountRefused, uid)), &d); err != nil {
		t.Fatalf("detail: %v", err)
	}
	if d.Outcome != "refused" || d.Reason != refusedMountReason || d.Act != "mount" ||
		d.Name != "KF Rusty Bar" || d.Replaces != "" {
		t.Fatalf("refusal detail = %+v", d)
	}
	history, err := f.plaques.History(context.Background(), f.tenantID, uid)
	if err != nil {
		t.Fatalf("History: %v", err)
	}
	if len(history) != 1 || history[0].Action != ActionPlaqueMountRefused ||
		history[0].ActorName != "Rita Camilleri" {
		t.Fatalf("the plaque's trail = %+v, want one refusal by Rita Camilleri", history)
	}

	// THE POSITIVE CONTROL, ON THE SAME ROW: once the encode flow's own step-9
	// statement stamps it, the very same Mount goes through. Without this the refusal
	// above could be about the fixture rather than about the stamp.
	if err := f.data.WithTenant(context.Background(), f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		_, e := store.New(tx).MarkTagEncoded(ctx, store.MarkTagEncodedParams{Uid: uid, TenantID: f.tenantID})
		return e
	}); err != nil {
		t.Fatalf("MarkTagEncoded: %v", err)
	}
	got, err := f.plaques.Mount(context.Background(), MountCommand{
		TenantID: f.tenantID, ActorID: f.actorID, UID: uid,
		LocationID: f.locationID, VenueName: "KF Rusty Bar",
	})
	if err != nil {
		t.Fatalf("Mount after the stamp: %v", err)
	}
	if !got.OnAWall() || !got.Encoded() {
		t.Fatalf("mounted plaque = (%s, encoded=%v), want active and encoded", got.Status, got.Encoded())
	}
	if status, wall, _, _ := f.row(t, uid); status != PlaqueActive || wall == nil || *wall != f.locationID {
		t.Fatalf("stored row = (%s, %v), want (active, %s)", status, wall, f.locationID)
	}
}

// TestPlaquesDB_ReplacingWithAnUnrecordedSpareRollsTheWholeThingBack is the replace
// half: the retire runs first and SUCCEEDS, then the bind refuses — and the one
// transaction takes the retirement back with it.
func TestPlaquesDB_ReplacingWithAnUnrecordedSpareRollsTheWholeThingBack(t *testing.T) {
	f := newPlaqueFixture(t)
	old := f.load(t, f.tenantID, PlaqueActive, f.locationID)
	halfDone := f.loadUnrecorded(t, f.tenantID, PlaqueUnassigned, uuid.Nil)

	_, err := f.plaques.Replace(context.Background(), ReplaceCommand{
		TenantID: f.tenantID, ActorID: f.actorID,
		RetiringUID: old, SuccessorUID: CanonicalUID(halfDone), VenueName: "St Julians",
	})
	if !errors.Is(err, ErrPlaqueNotEncoded) {
		t.Fatalf("Replace with an unstamped successor = %v, want ErrPlaqueNotEncoded", err)
	}
	status, wall, retiredAt, replacedBy := f.row(t, old)
	if status != PlaqueActive || retiredAt != nil || replacedBy != nil {
		t.Fatalf("old plaque = (%s, retired_at=%v, replaced_by=%v); the retirement did NOT "+
			"roll back, so the door lost its working plaque to one that cannot work",
			status, retiredAt, replacedBy)
	}
	if wall == nil || *wall != f.locationID {
		t.Fatalf("old plaque's wall = %v, want %s unchanged", wall, f.locationID)
	}
	if status, wall, _, _ := f.row(t, halfDone); status != PlaqueUnassigned || wall != nil {
		t.Fatalf("successor = (%s, %v), want (unassigned, nil)", status, wall)
	}
	if n := f.auditRows(t, ActionPlaqueRetired, old); n != 0 {
		t.Fatalf("plaque.retired rows = %d after a refused replacement, want 0", n)
	}
	if n := f.auditRows(t, ActionPlaqueMounted, halfDone); n != 0 {
		t.Fatalf("plaque.mounted rows = %d after a refused replacement, want 0", n)
	}
	if n := f.auditRows(t, ActionPlaqueMountRefused, halfDone); n != 1 {
		t.Fatalf("plaque.mount_refused rows = %d, want 1", n)
	}
	var d refusedMountDetail
	if err := json.Unmarshal([]byte(f.auditDetail(t, ActionPlaqueMountRefused, halfDone)), &d); err != nil {
		t.Fatalf("detail: %v", err)
	}
	if d.Act != "replace" || d.Replaces != old || d.Name != "St Julians" {
		t.Fatalf("refusal detail = %+v, want act=replace replaces=%s name=St Julians", d, old)
	}
}

// TestPlaquesDB_RustyBarsPlaqueCanStillBeReplaced is the repair the user will run:
// the plaque ON the wall is the unstamped one, the spare is stamped. The retire has
// no stamp predicate — gating it would lock the broken plaque onto its door.
func TestPlaquesDB_RustyBarsPlaqueCanStillBeReplaced(t *testing.T) {
	f := newPlaqueFixture(t)
	broken := f.loadUnrecorded(t, f.tenantID, PlaqueActive, f.locationID)
	spare := f.load(t, f.tenantID, PlaqueUnassigned, uuid.Nil)

	// It reads as what it is: on a wall, not encoded.
	read, err := f.plaques.Plaque(context.Background(), f.tenantID, broken)
	if err != nil {
		t.Fatalf("Plaque: %v", err)
	}
	if !read.OnAWall() || read.Encoded() {
		t.Fatalf("Rusty Bar's plaque reads (%s, encoded=%v), want (active, false)", read.Status, read.Encoded())
	}

	done, err := f.plaques.Replace(context.Background(), ReplaceCommand{
		TenantID: f.tenantID, ActorID: f.actorID,
		RetiringUID: broken, SuccessorUID: CanonicalUID(spare), VenueName: "KF Rusty Bar",
	})
	if err != nil {
		t.Fatalf("Replace of the unstamped plaque on the wall: %v", err)
	}
	if done.Retired.Encoded() || !done.Mounted.Encoded() {
		t.Fatalf("returned plaques carry encoded=(%v, %v), want (false, true) — the stamp "+
			"must travel back with the row", done.Retired.Encoded(), done.Mounted.Encoded())
	}
	if status, _, _, replacedBy := f.row(t, broken); status != PlaqueRetired || replacedBy == nil || *replacedBy != spare {
		t.Fatalf("broken plaque = (%s, %v), want (retired, %s)", status, replacedBy, spare)
	}
	if status, wall, _, _ := f.row(t, spare); status != PlaqueActive || wall == nil || *wall != f.locationID {
		t.Fatalf("spare = (%s, %v), want (active, %s)", status, wall, f.locationID)
	}
	if at := f.encodedAt(t, broken); at != nil {
		t.Fatalf("retiring the broken plaque stamped it (%v); nothing but step 9 may", at)
	}
	if n := f.auditRows(t, ActionPlaqueMountRefused, spare); n != 0 {
		t.Fatalf("a successful replacement wrote %d refusal rows", n)
	}
}

// TestPlaquesDB_TheEncodeGateLeaksNothingAcrossTenants is §4.5 on the new refusal.
// The uid is public (printed on the wall), so "not encoded" must never become an
// answer about ANOTHER business's plaque — it stays "no such plaque", in both acts,
// and neither trail gains a row.
func TestPlaquesDB_TheEncodeGateLeaksNothingAcrossTenants(t *testing.T) {
	f := newPlaqueFixture(t)
	theirs := f.loadUnrecorded(t, f.foreignTenant, PlaqueUnassigned, uuid.Nil)
	mine := f.load(t, f.tenantID, PlaqueActive, f.locationID)

	if _, err := f.plaques.Mount(context.Background(), MountCommand{
		TenantID: f.tenantID, ActorID: f.actorID, UID: theirs, LocationID: f.locationID,
	}); !errors.Is(err, ErrUnknownPlaque) {
		t.Fatalf("mounting another business's unstamped plaque = %v, want ErrUnknownPlaque", err)
	}
	if _, err := f.plaques.Replace(context.Background(), ReplaceCommand{
		TenantID: f.tenantID, ActorID: f.actorID,
		RetiringUID: mine, SuccessorUID: CanonicalUID(theirs),
	}); !errors.Is(err, ErrUnknownPlaque) {
		t.Fatalf("replacing with another business's unstamped plaque = %v, want ErrUnknownPlaque", err)
	}
	for _, tenantID := range []uuid.UUID{f.tenantID, f.foreignTenant} {
		if n := f.auditRowsIn(t, tenantID, ActionPlaqueMountRefused, theirs); n != 0 {
			t.Fatalf("tenant %s gained %d refusal rows about a plaque this business cannot see",
				tenantID, n)
		}
	}
	if status, _, _, _ := f.row(t, mine); status != PlaqueActive {
		t.Fatalf("my plaque = %s after a refused cross-tenant replacement, want active", status)
	}
}

// TestPlaquesDB_ARefusalTheTrailCannotRecordIsStillARefusal: recording the refusal
// is a RECORDING path, not an authorising one. A trail outage must neither turn the
// answer into a 500 nor let the mount through.
func TestPlaquesDB_ARefusalTheTrailCannotRecordIsStillARefusal(t *testing.T) {
	f := newPlaqueFixture(t)
	uid := f.loadUnrecorded(t, f.tenantID, PlaqueUnassigned, uuid.Nil)

	broken, err := NewPlaques(f.data, brokenTrail{err: errors.New("trail down")}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("NewPlaques: %v", err)
	}
	if _, err := broken.Mount(context.Background(), MountCommand{
		TenantID: f.tenantID, ActorID: f.actorID, UID: uid, LocationID: f.locationID,
	}); !errors.Is(err, ErrPlaqueNotEncoded) {
		t.Fatalf("Mount with a broken trail = %v, want ErrPlaqueNotEncoded unchanged", err)
	}
	if status, wall, _, _ := f.row(t, uid); status != PlaqueUnassigned || wall != nil {
		t.Fatalf("row = (%s, %v), want (unassigned, nil)", status, wall)
	}
}

// hangUpAfterFirstTx is a Database that behaves exactly like the real one and then,
// the moment its FIRST transaction returns, cancels the request context — a client
// closing its connection right after the refusal came back, which is the shape a
// script posting a bypassed form and hanging up produces. Every later WithTenant
// call on the same request runs with that context already cancelled.
//
// 🔴 IT ALSO WITNESSES THE SECOND CALL — the refusal's record — AT ITS ENTRY, because
// two properties can only be seen there (third-eye review, 2026-09-25):
//
//   - ORDER. That the request was ALREADY cancelled when the record began. Asserting
//     only that it was cancelled "at some point" let a wrapper cancelling AFTER the
//     record pass, with the product's detach removed (review mutation M5, green).
//   - BUDGET. That the record runs under a deadline of at most RefusalRecordGrace.
//     Without it, swapping WithTimeout for a bare WithCancel left the write unbounded
//     and RefusalRecordGrace dead, and every test stayed green (review mutation M2).
type hangUpAfterFirstTx struct {
	inner Database
	// parent is the REQUEST context — the one hangUp cancels — as opposed to the
	// context the record is handed, which is whatever the product derived from it.
	parent context.Context
	hangUp context.CancelFunc
	calls  int

	// What the second call saw on entry.
	requestGoneAtRecord bool          // parent.Err() != nil
	recordHasDeadline   bool          // the record's ctx carries a deadline
	recordBudget        time.Duration // time.Until(that deadline), read on entry
	recordCtxErr        error         // the record's own ctx is live
}

func (h *hangUpAfterFirstTx) WithTenant(ctx context.Context, tenantID uuid.UUID, fn db.TxFunc) error {
	h.calls++
	if h.calls == 2 {
		h.requestGoneAtRecord = h.parent.Err() != nil
		var dl time.Time
		dl, h.recordHasDeadline = ctx.Deadline()
		h.recordBudget = time.Until(dl)
		h.recordCtxErr = ctx.Err()
	}
	err := h.inner.WithTenant(ctx, tenantID, fn)
	if h.calls == 1 {
		h.hangUp()
	}
	return err
}

// TestPlaquesDB_ARefusalIsRecordedEvenIfTheCallerHangsUp is the security audit's
// follow-up (2026-09-25): the plaque.mount_refused row must not depend on the client
// staying connected.
//
// 🔴 THE CANCELLATION LANDS BETWEEN THE REFUSAL AND ITS RECORD, which is the only
// window that matters: cancelled earlier, the mount itself never runs and there is no
// refusal to record; cancelled later, the row is already written. The wrapper puts it
// exactly there, for both acts that record a refusal. With the write on the request
// context — the first version — the row was never written (mutation-measured).
func TestPlaquesDB_ARefusalIsRecordedEvenIfTheCallerHangsUp(t *testing.T) {
	for _, act := range []string{"mount", "replace"} {
		t.Run(act, func(t *testing.T) {
			f := newPlaqueFixture(t)
			uid := f.loadUnrecorded(t, f.tenantID, PlaqueUnassigned, uuid.Nil)
			old := ""
			if act == "replace" {
				old = f.load(t, f.tenantID, PlaqueActive, f.locationID)
			}

			ctx, hangUp := context.WithCancel(context.Background())
			defer hangUp()
			data := &hangUpAfterFirstTx{inner: f.data, parent: ctx, hangUp: hangUp}
			plaques, err := NewPlaques(data, f.trail, slog.New(slog.DiscardHandler))
			if err != nil {
				t.Fatalf("NewPlaques: %v", err)
			}

			if act == "mount" {
				_, err = plaques.Mount(ctx, MountCommand{
					TenantID: f.tenantID, ActorID: f.actorID, UID: uid, LocationID: f.locationID,
				})
			} else {
				_, err = plaques.Replace(ctx, ReplaceCommand{
					TenantID: f.tenantID, ActorID: f.actorID,
					RetiringUID: old, SuccessorUID: CanonicalUID(uid),
				})
			}
			if !errors.Is(err, ErrPlaqueNotEncoded) {
				t.Fatalf("%s = %v, want ErrPlaqueNotEncoded", act, err)
			}
			// CONTROL, ON THE ORDER IT NAMES: the record was attempted (a second
			// transaction ran) AND the request was already gone when it began. The first
			// version checked only that the request was cancelled by the end, which a
			// cancellation after the record also satisfies.
			if data.calls < 2 {
				t.Fatalf("%d transaction(s) ran; the refusal's record was never attempted", data.calls)
			}
			if !data.requestGoneAtRecord {
				t.Fatal("the request was still live when the record began; the test never put " +
					"the cancellation BETWEEN the refusal and its record")
			}
			// THE BUDGET: the record ran on a live context of its own, bounded by
			// RefusalRecordGrace — detached from the request's cancellation, not from a limit.
			if data.recordCtxErr != nil {
				t.Fatalf("the record's context was already done on entry (%v); it inherited the "+
					"request's cancellation", data.recordCtxErr)
			}
			if !data.recordHasDeadline || data.recordBudget <= 0 || data.recordBudget > RefusalRecordGrace {
				t.Fatalf("the record ran with deadline=%v, %v left; want a deadline with 0 < left <= "+
					"RefusalRecordGrace (%v) — an unbounded detached write can outlive the HTTP drain",
					data.recordHasDeadline, data.recordBudget, RefusalRecordGrace)
			}
			if n := f.auditRows(t, ActionPlaqueMountRefused, uid); n != 1 {
				t.Fatalf("plaque.mount_refused rows = %d after the caller hung up, want 1 — "+
					"the refusal happened, and whether it is recorded must not depend on the "+
					"client staying connected", n)
			}
			if status, wall, _, _ := f.row(t, uid); status != PlaqueUnassigned || wall != nil {
				t.Fatalf("row = (%s, %v), want (unassigned, nil) — the refusal wrote nothing", status, wall)
			}
			if act == "replace" {
				if status, _, _, replacedBy := f.row(t, old); status != PlaqueActive || replacedBy != nil {
					t.Fatalf("old plaque = (%s, %v), want active and unreplaced", status, replacedBy)
				}
			}
		})
	}
}

// TestPlaquesDB_AnotherBusinessesPlaqueIsInvisibleAndUnwritable. The uid is a GLOBAL
// primary key and is printed on a wall, so it is the one identifier an attacker can
// simply read. Both the explicit tenant predicate and RLS refuse it.
func TestPlaquesDB_AnotherBusinessesPlaqueIsInvisibleAndUnwritable(t *testing.T) {
	f := newPlaqueFixture(t)
	theirs := f.load(t, f.foreignTenant, PlaqueUnassigned, uuid.Nil)

	if _, err := f.plaques.Plaque(context.Background(), f.tenantID, theirs); !errors.Is(err, ErrUnknownPlaque) {
		t.Fatalf("reading another business's plaque = %v, want ErrUnknownPlaque", err)
	}
	if _, err := f.plaques.Mount(context.Background(), MountCommand{
		TenantID: f.tenantID, ActorID: f.actorID, UID: theirs, LocationID: f.locationID,
	}); !errors.Is(err, ErrUnknownPlaque) {
		t.Fatalf("mounting another business's plaque = %v, want ErrUnknownPlaque", err)
	}
	screen, err := f.plaques.Screen(context.Background(), f.tenantID, permission.ViewAll())
	if err != nil {
		t.Fatalf("Screen: %v", err)
	}
	for _, p := range screen.Plaques {
		if p.UID == theirs {
			t.Fatalf("another business's plaque appears in this business's list")
		}
	}
}

// TestPlaquesDB_UnmountPutsTheWrongDoorRightAndSPENDSNoSpare is D1: the act that
// makes "a mount needs no confirmation" a TRUE sentence.
//
// 🔴 IT EXISTS BECAUSE AN AUDIT MEASURED THE OPPOSITE OF TWO SHIPPED COMMENTS. A
// plaque mounted at the wrong entrance could not be moved, could not go back to
// stock, and with no spare in the box its card offered no action at all — while
// every tap at that door was judged against the WRONG venue's IP and coordinate,
// reaching §5 row 7 and the approval queue. The schema always permitted the reverse;
// there was no statement for it.
func TestPlaquesDB_UnmountPutsTheWrongDoorRightAndSPENDSNoSpare(t *testing.T) {
	f := newPlaqueFixture(t)
	f.namedAdmin(t, f.actorID, "Rita Camilleri")
	uid := f.load(t, f.tenantID, PlaqueUnassigned, uuid.Nil)

	// The mistake: mounted at the wrong door.
	if _, err := f.plaques.Mount(context.Background(), MountCommand{
		TenantID: f.tenantID, ActorID: f.actorID, UID: uid,
		LocationID: f.otherWall, VenueName: "The wrong door",
	}); err != nil {
		t.Fatalf("Mount: %v", err)
	}

	// The undo.
	back, err := f.plaques.Unmount(context.Background(), UnmountCommand{
		TenantID: f.tenantID, ActorID: f.actorID, UID: uid, VenueName: "The wrong door",
	})
	if err != nil {
		t.Fatalf("Unmount: %v", err)
	}
	if !back.InStock() {
		t.Fatalf("returned status = %q, want unassigned", back.Status)
	}
	status, wall, retiredAt, replacedBy := f.row(t, uid)
	if status != PlaqueUnassigned || wall != nil {
		t.Fatalf("stored row = (%s, %v), want (unassigned, nil)", status, wall)
	}
	// 🔴 IT IS NOT A RETIREMENT. "When did this plaque leave the wall for good" must
	// still have exactly one answer, and no spare was spent to fix a mistake.
	if retiredAt != nil || replacedBy != nil {
		t.Fatalf("un-mount stamped retired_at=%v replaced_by=%v; it is not a retirement",
			retiredAt, replacedBy)
	}

	// And it can go up on the RIGHT door, which is the whole point.
	if _, err := f.plaques.Mount(context.Background(), MountCommand{
		TenantID: f.tenantID, ActorID: f.actorID, UID: uid,
		LocationID: f.locationID, VenueName: "St Julians",
	}); err != nil {
		t.Fatalf("re-mounting on the right door: %v", err)
	}
	if status, wall, _, _ := f.row(t, uid); status != PlaqueActive || wall == nil || *wall != f.locationID {
		t.Fatalf("row = (%s, %v), want (active, %s)", status, wall, f.locationID)
	}

	// THE TRAIL CARRIES ALL THREE ACTS, newest first, and ListPlaqueHistory picked the
	// new one up with no change because its filter is the PREFIX `plaque.%`.
	trail, err := f.plaques.History(context.Background(), f.tenantID, uid)
	if err != nil {
		t.Fatalf("History: %v", err)
	}
	if len(trail) != 3 {
		t.Fatalf("trail has %d entries, want 3 (mounted, unmounted, mounted)", len(trail))
	}
	if trail[1].Action != ActionPlaqueUnmounted {
		t.Fatalf("the middle entry is %q, want %q", trail[1].Action, ActionPlaqueUnmounted)
	}
	if trail[1].ActorName != "Rita Camilleri" {
		t.Errorf("the un-mount names %q as the actor", trail[1].ActorName)
	}
	if d := f.auditDetail(t, ActionPlaqueUnmounted, uid); !strings.Contains(d, "The wrong door") {
		t.Errorf("the un-mount trail row = %s, want the wall it CAME OFF — the row's own "+
			"location_id is NULL from that moment, so this is the only surviving pointer", d)
	}
}

// TestPlaquesDB_TenConcurrentUnmountsProduceExactlyONEWinner is the race the
// statements' own WHERE clauses exist for, RUN rather than described.
//
// 🔴 IT EXISTS BECAUSE A COMMENT NAMED A RACE AND THE TEST BELOW IT WAS SEQUENTIAL.
// The property holds — a security audit measured it — but nothing in the suite would
// notice if somebody replaced `status = 'active'` in the statement with a SELECT
// first and an UPDATE after, which is the read-then-write hole §4.4 forbids by name
// wearing a different column. This repository's own rule: a defence whose removal no
// test notices is not a defence.
//
// TEN GOROUTINES, ONE PLAQUE, `-race`. Exactly one must succeed; the other nine must
// get the typed refusal, not an error and not a second success.
//
// COST, measured on this machine: about 0.2 s for the pair of tests below, against a
// `make test` that already runs ~190 s. The count is 10 rather than the 50 the
// counter race uses because what is being serialised here is a single-row UPDATE on
// its primary key, and the shape shows at 10 — the ctr test needs a wider fan-out
// because it is proving a monotonic sequence, not a single winner.
func TestPlaquesDB_TenConcurrentUnmountsProduceExactlyONEWinner(t *testing.T) {
	f := newPlaqueFixture(t)
	uid := f.load(t, f.tenantID, PlaqueActive, f.locationID)

	const n = 10
	var wg sync.WaitGroup
	var won, refused, failed int32
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := f.plaques.Unmount(context.Background(), UnmountCommand{
				TenantID: f.tenantID, ActorID: f.actorID, UID: uid,
			})
			switch {
			case err == nil:
				atomic.AddInt32(&won, 1)
			case errors.Is(err, ErrPlaqueNoWall):
				atomic.AddInt32(&refused, 1)
			default:
				atomic.AddInt32(&failed, 1)
				t.Errorf("unexpected error: %v", err)
			}
		}()
	}
	close(start)
	wg.Wait()

	if won != 1 {
		t.Fatalf("%d of %d un-mounts succeeded, want exactly 1 — the precondition lives "+
			"in the statement's own WHERE precisely so this cannot be 2", won, n)
	}
	if refused != n-1 {
		t.Fatalf("refusals = %d, want %d (won=%d, failed=%d); a loser must get the typed "+
			"refusal, never an error", refused, n-1, won, failed)
	}
	if status, wall, retiredAt, _ := f.row(t, uid); status != PlaqueUnassigned ||
		wall != nil || retiredAt != nil {
		t.Fatalf("row = (%s, wall=%v, retired_at=%v), want (unassigned, nil, nil)",
			status, wall, retiredAt)
	}
	// AND ONE TRAIL ROW, NOT TEN. The audit row shares the write's transaction, so a
	// second winner would show up here even if the row somehow looked right.
	if n := f.auditRows(t, ActionPlaqueUnmounted, uid); n != 1 {
		t.Fatalf("plaque.unmounted rows = %d, want exactly 1", n)
	}
}

// TestPlaquesDB_TenConcurrentMountsProduceExactlyONEWinner is the race test that
// pins THE STATEMENT'S OWN PRECONDITION, and it is a separate one for a reason worth
// measuring rather than assuming.
//
// 🔴 THE UN-MOUNT RACE ABOVE CANNOT PIN IT — measured. Unmount READS the row before
// it writes (it needs the wall for the trail row, which the write destroys), so under
// READ COMMITTED a goroutine that starts after the winner commits is refused at that
// read and never reaches the UPDATE. A mutation that turned the statement's
// pgx.ErrNoRows into a fabricated success therefore stayed GREEN at n=10 and at n=30:
// the pre-read had already closed the window. That does not make the statement's
// WHERE decorative — inside the window (two transactions that both read before either
// commits) it is the ONLY guard — it means the un-mount race proves the OUTCOME and
// not the MECHANISM.
//
// MOUNT HAS NO PRE-READ. AssignTagToLocation is the whole act, so every goroutine
// reaches the UPDATE and the statement's `status = 'unassigned'` is the only thing
// that can decide. The same mutation here is RED, deterministically.
func TestPlaquesDB_TenConcurrentMountsProduceExactlyONEWinner(t *testing.T) {
	f := newPlaqueFixture(t)
	uid := f.load(t, f.tenantID, PlaqueUnassigned, uuid.Nil)

	const n = 10
	var wg sync.WaitGroup
	var won, refused int32
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			// HALF AIM AT EACH WALL, so a second winner would also be a plaque in two
			// places — a state the row cannot hold and the count below would catch.
			wall := f.locationID
			if i%2 == 1 {
				wall = f.otherWall
			}
			<-start
			_, err := f.plaques.Mount(context.Background(), MountCommand{
				TenantID: f.tenantID, ActorID: f.actorID, UID: uid, LocationID: wall,
			})
			switch {
			case err == nil:
				atomic.AddInt32(&won, 1)
			case errors.Is(err, ErrPlaqueNotInStock):
				atomic.AddInt32(&refused, 1)
			default:
				t.Errorf("unexpected error: %v", err)
			}
		}(i)
	}
	close(start)
	wg.Wait()

	if won != 1 {
		t.Fatalf("%d of %d mounts succeeded, want exactly 1 — `status = 'unassigned'` "+
			"lives in the statement's own WHERE precisely so two managers binding the "+
			"same plaque to two different entrances cannot both win", won, n)
	}
	if refused != n-1 {
		t.Fatalf("refusals = %d, want %d", refused, n-1)
	}
	if n := f.auditRows(t, ActionPlaqueMounted, uid); n != 1 {
		t.Fatalf("plaque.mounted rows = %d, want exactly 1 — the trail shares the "+
			"write's transaction, so a second winner shows up here too", n)
	}
}

// TestPlaquesDB_TenConcurrentReplacementsSpendExactlyONESpare is the same shape over
// the two-statement act, where a second winner would cost a physical plaque.
func TestPlaquesDB_TenConcurrentReplacementsSpendExactlyONESpare(t *testing.T) {
	f := newPlaqueFixture(t)
	old := f.load(t, f.tenantID, PlaqueActive, f.locationID)
	spareA := f.load(t, f.tenantID, PlaqueUnassigned, uuid.Nil)
	spareB := f.load(t, f.tenantID, PlaqueUnassigned, uuid.Nil)

	const n = 10
	var wg sync.WaitGroup
	var won, refused int32
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			successor := spareA
			if i%2 == 1 {
				successor = spareB
			}
			<-start
			_, err := f.plaques.Replace(context.Background(), ReplaceCommand{
				TenantID: f.tenantID, ActorID: f.actorID,
				RetiringUID: old, SuccessorUID: CanonicalUID(successor),
			})
			switch {
			case err == nil:
				atomic.AddInt32(&won, 1)
			case errors.Is(err, ErrPlaqueNotOnAWall), errors.Is(err, ErrPlaqueNotInStock):
				atomic.AddInt32(&refused, 1)
			default:
				t.Errorf("unexpected error: %v", err)
			}
		}(i)
	}
	close(start)
	wg.Wait()

	if won != 1 {
		t.Fatalf("%d of %d replacements succeeded, want exactly 1 — two winners would "+
			"retire one plaque twice and spend two spares on one door", won, n)
	}
	if refused != n-1 {
		t.Fatalf("refusals = %d, want %d", refused, n-1)
	}
	// EXACTLY ONE SPARE IS SPENT. The other must still be in the box: a replacement
	// that half-succeeded would take a plaque out of stock and put it nowhere.
	inStock := 0
	for _, uid := range []string{spareA, spareB} {
		if status, wall, _, _ := f.row(t, uid); status == PlaqueUnassigned && wall == nil {
			inStock++
		}
	}
	if inStock != 1 {
		t.Fatalf("%d of the two spares are still in stock, want exactly 1", inStock)
	}
	if n := f.auditRows(t, ActionPlaqueRetired, old); n != 1 {
		t.Fatalf("plaque.retired rows = %d, want exactly 1", n)
	}
}

// TestPlaquesDB_UnmountingSomethingNotOnAWallIsRefused, in both shapes.
func TestPlaquesDB_UnmountingSomethingNotOnAWallIsRefused(t *testing.T) {
	f := newPlaqueFixture(t)
	box := f.load(t, f.tenantID, PlaqueUnassigned, uuid.Nil)
	retired := f.load(t, f.tenantID, PlaqueRetired, f.locationID)

	for _, tc := range []struct{ name, uid string }{
		{"already in stock", box},
		{"retired", retired},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := f.plaques.Unmount(context.Background(), UnmountCommand{
				TenantID: f.tenantID, ActorID: f.actorID, UID: tc.uid,
			})
			if !errors.Is(err, ErrPlaqueNoWall) {
				t.Fatalf("Unmount = %v, want ErrPlaqueNoWall", err)
			}
			if n := f.auditRows(t, ActionPlaqueUnmounted, tc.uid); n != 0 {
				t.Fatalf("plaque.unmounted rows = %d after a refusal, want 0", n)
			}
		})
	}
	// §4.5: another business's plaque is not un-mountable either.
	theirs := f.load(t, f.foreignTenant, PlaqueActive, f.foreignVenue)
	if _, err := f.plaques.Unmount(context.Background(), UnmountCommand{
		TenantID: f.tenantID, ActorID: f.actorID, UID: theirs,
	}); !errors.Is(err, ErrUnknownPlaque) {
		t.Fatalf("un-mounting another business's plaque = %v, want ErrUnknownPlaque", err)
	}
}

// TestPlaquesDB_AnUnmountThatCannotWriteItsTrailRollsBack — the change must not
// outlive its record. `tags` has no updated_at, so a lost trail row means the plaque
// every tap at that door depends on moved with no record of who moved it.
func TestPlaquesDB_AnUnmountThatCannotWriteItsTrailRollsBack(t *testing.T) {
	f := newPlaqueFixture(t)
	uid := f.load(t, f.tenantID, PlaqueActive, f.locationID)

	broken, err := NewPlaques(f.data, brokenTrail{err: errors.New("trail down")}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("NewPlaques: %v", err)
	}
	if _, err := broken.Unmount(context.Background(), UnmountCommand{
		TenantID: f.tenantID, ActorID: f.actorID, UID: uid,
	}); err == nil {
		t.Fatal("Unmount with a broken trail returned nil")
	}
	if status, wall, _, _ := f.row(t, uid); status != PlaqueActive || wall == nil {
		t.Fatalf("row = (%s, %v) after a failed trail write, want it still on its wall",
			status, wall)
	}
}

// --- replacing -------------------------------------------------------------------

// TestPlaquesDB_ReplaceRetiresTheOldOneKeepsItAndBindsTheNewOne is the card's
// second criterion in one test: the new uid is registered on the wall, the old one
// is retired with retired_at and replaced_by, and the OLD ROW IS STILL THERE.
func TestPlaquesDB_ReplaceRetiresTheOldOneKeepsItAndBindsTheNewOne(t *testing.T) {
	f := newPlaqueFixture(t)
	old := f.load(t, f.tenantID, PlaqueActive, f.locationID)
	fresh := f.load(t, f.tenantID, PlaqueUnassigned, uuid.Nil)

	done, err := f.plaques.Replace(context.Background(), ReplaceCommand{
		TenantID: f.tenantID, ActorID: f.actorID,
		RetiringUID: old, SuccessorUID: CanonicalUID(fresh), VenueName: "St Julians",
	})
	if err != nil {
		t.Fatalf("Replace: %v", err)
	}
	if done.Retired.UID != old || done.Mounted.UID != fresh {
		t.Fatalf("Replacement = (%s -> %s), want (%s -> %s)",
			done.Retired.UID, done.Mounted.UID, old, fresh)
	}

	status, wall, retiredAt, replacedBy := f.row(t, old)
	if status != PlaqueRetired {
		t.Errorf("old status = %q, want retired", status)
	}
	if retiredAt == nil {
		t.Errorf("retired_at is NULL; the card asks for the stamp")
	}
	if replacedBy == nil || *replacedBy != fresh {
		t.Errorf("replaced_by = %v, want %s", replacedBy, fresh)
	}
	// 🔴 THE RETIRED PLAQUE KEEPS ITS WALL, and 00013's
	// tags_retired_keeps_its_location is what makes that structural: "which door did
	// this plaque serve" is exactly the question a replacement history exists to
	// answer.
	if wall == nil || *wall != f.locationID {
		t.Errorf("retired plaque's wall = %v, want %s kept", wall, f.locationID)
	}

	newStatus, newWall, _, _ := f.row(t, fresh)
	if newStatus != PlaqueActive || newWall == nil || *newWall != f.locationID {
		t.Fatalf("successor = (%s, %v), want (active, %s) -- the SAME wall, read from "+
			"the plaque coming off rather than from the caller", newStatus, newWall, f.locationID)
	}
	if n := f.auditRows(t, ActionPlaqueRetired, old); n != 1 {
		t.Errorf("plaque.retired rows = %d, want 1", n)
	}
	if n := f.auditRows(t, ActionPlaqueMounted, fresh); n != 1 {
		t.Errorf("plaque.mounted rows = %d, want 1", n)
	}
	if d := f.auditDetail(t, ActionPlaqueMounted, fresh); !strings.Contains(d, old) {
		t.Errorf("the successor's trail row = %s, want it to name the plaque it replaced", d)
	}
}

// TestPlaquesDB_ReplaceREVALIDATESTheSuccessorItsTypeOnlyCLAIMSIsCanonical is N3.
//
// 🔴 THE LINE IT PINS WAS A DEFENCE NO TEST NOTICED. An audit deleted
// `PlaqueUID(string(c.SuccessorUID))` from Replace; it compiled and BOTH
// internal/domain/tenant and internal/handler stayed green — while the comment on
// that very line called it "THE REAL MECHANISM RATHER THAN THE TYPE … what refuses a
// bad value at RUN time". This repository's own rule: a defence whose removal no test
// notices is not a defence.
//
// 🔴 THE TYPE IS A CLAIM ABOUT PROVENANCE, NOT A PROOF OF CONTENT.
// CanonicalUID("b27188a6d32e49") is constructible by anything in this package — an
// audit built exactly that at the handler boundary and it compiled — so the run-time
// check is what stands between a lower-case successor and `replaced_by`.
//
// ⚠️ AND WITHOUT IT THE SQL WOULD STILL REFUSE THE WRITE, which is why the assertion
// is on the SENTENCE and not merely on the row count. RetireTagForReplacement carries
// `@replaced_by::text ~ '^[0-9A-F]{14}$'` on the UNCAST parameter, so the statement
// matches nothing — and the caller then gets an INTERNAL error about a retire that
// "matched no row" instead of "that is not a plaque id". Two layers, one of which
// tells the manager something true.
func TestPlaquesDB_ReplaceREVALIDATESTheSuccessorItsTypeOnlyCLAIMSIsCanonical(t *testing.T) {
	f := newPlaqueFixture(t)
	old := f.load(t, f.tenantID, PlaqueActive, f.locationID)

	_, err := f.plaques.Replace(context.Background(), ReplaceCommand{
		TenantID: f.tenantID, ActorID: f.actorID, RetiringUID: old,
		// A LOOKUP-legal, WRITE-illegal value, cast into the canonical type exactly as a
		// mistaken caller would.
		SuccessorUID: CanonicalUID("b27188a6d32e49"),
	})
	if !errors.Is(err, ErrPlaqueUID) {
		t.Fatalf("Replace with a lower-case successor = %v, want ErrPlaqueUID", err)
	}
	if status, _, _, replacedBy := f.row(t, old); status != PlaqueActive || replacedBy != nil {
		t.Fatalf("the plaque on the wall became (%s, replaced_by=%v); nothing may be "+
			"written when the successor is refused", status, replacedBy)
	}
	if n := f.auditRows(t, ActionPlaqueRetired, old); n != 0 {
		t.Fatalf("plaque.retired rows = %d after a refusal, want 0", n)
	}
	// THE POSITIVE CONTROL: the same call with a canonical successor goes through, so
	// the refusal above is about the VALUE and not about this fixture.
	fresh := f.load(t, f.tenantID, PlaqueUnassigned, uuid.Nil)
	if _, err := f.plaques.Replace(context.Background(), ReplaceCommand{
		TenantID: f.tenantID, ActorID: f.actorID, RetiringUID: old,
		SuccessorUID: CanonicalUID(fresh),
	}); err != nil {
		t.Fatalf("Replace with a canonical successor: %v", err)
	}
}

// TestPlaquesDB_ARetireThatCannotBindItsSuccessorWRITESNOTHING is the whole reason
// the two statements share a transaction.
//
// 🔴 THE FAILURE IS DRIVEN, NOT SIMULATED: the successor is already on a wall, so
// AssignTagToLocation's own `status = 'unassigned'` matches no row -- exactly what a
// second manager mounting that spare a moment earlier produces. If the halves ran
// separately, the door would now be served by a RETIRED plaque and every tap there
// would reject.
func TestPlaquesDB_ARetireThatCannotBindItsSuccessorWRITESNOTHING(t *testing.T) {
	f := newPlaqueFixture(t)
	old := f.load(t, f.tenantID, PlaqueActive, f.locationID)
	notSpare := f.load(t, f.tenantID, PlaqueActive, f.otherWall)

	_, err := f.plaques.Replace(context.Background(), ReplaceCommand{
		TenantID: f.tenantID, ActorID: f.actorID,
		RetiringUID: old, SuccessorUID: CanonicalUID(notSpare),
	})
	if !errors.Is(err, ErrPlaqueNotInStock) {
		t.Fatalf("Replace with a successor that is not stock = %v, want ErrPlaqueNotInStock", err)
	}
	status, wall, retiredAt, replacedBy := f.row(t, old)
	if status != PlaqueActive || retiredAt != nil || replacedBy != nil {
		t.Fatalf("the plaque on the wall became (%s, retired_at=%v, replaced_by=%v): the "+
			"retirement did NOT roll back, so a failed replacement left an entrance "+
			"nobody can tap at", status, retiredAt, replacedBy)
	}
	if wall == nil || *wall != f.locationID {
		t.Fatalf("wall = %v, want unchanged", wall)
	}
	if n := f.auditRows(t, ActionPlaqueRetired, old); n != 0 {
		t.Fatalf("plaque.retired rows = %d after a failed replacement, want 0 -- the "+
			"trail must share the write's fate", n)
	}
}

// TestPlaquesDB_ATrailFailureRollsTheWholeReplacementBack. The other direction of
// the same guarantee: the CHANGE must not survive without its record.
func TestPlaquesDB_ATrailFailureRollsTheWholeReplacementBack(t *testing.T) {
	f := newPlaqueFixture(t)
	old := f.load(t, f.tenantID, PlaqueActive, f.locationID)
	fresh := f.load(t, f.tenantID, PlaqueUnassigned, uuid.Nil)

	broken, err := NewPlaques(f.data, brokenTrail{err: errors.New("trail down")}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("NewPlaques: %v", err)
	}
	if _, err := broken.Replace(context.Background(), ReplaceCommand{
		TenantID: f.tenantID, ActorID: f.actorID,
		RetiringUID: old, SuccessorUID: CanonicalUID(fresh),
	}); err == nil {
		t.Fatal("Replace with a broken trail returned nil; the write must fail with it")
	}
	if status, _, _, _ := f.row(t, old); status != PlaqueActive {
		t.Fatalf("old plaque = %q after a failed trail write, want active -- `tags` has "+
			"no updated_at, so a change that outlives its trail leaves NO record anywhere", status)
	}
	if status, wall, _, _ := f.row(t, fresh); status != PlaqueUnassigned || wall != nil {
		t.Fatalf("successor = (%s, %v), want (unassigned, nil)", status, wall)
	}
}

// TestPlaquesDB_ReplacingSomethingThatIsNotOnAWallIsRefused, and a plaque cannot
// replace itself.
func TestPlaquesDB_ReplacingSomethingThatIsNotOnAWallIsRefused(t *testing.T) {
	f := newPlaqueFixture(t)
	box := f.load(t, f.tenantID, PlaqueUnassigned, uuid.Nil)
	spare := f.load(t, f.tenantID, PlaqueUnassigned, uuid.Nil)

	_, err := f.plaques.Replace(context.Background(), ReplaceCommand{
		TenantID: f.tenantID, ActorID: f.actorID, RetiringUID: box, SuccessorUID: CanonicalUID(spare),
	})
	if !errors.Is(err, ErrPlaqueNotOnAWall) {
		t.Fatalf("replacing a plaque that is in stock = %v, want ErrPlaqueNotOnAWall", err)
	}

	onWall := f.load(t, f.tenantID, PlaqueActive, f.locationID)
	_, err = f.plaques.Replace(context.Background(), ReplaceCommand{
		TenantID: f.tenantID, ActorID: f.actorID, RetiringUID: onWall, SuccessorUID: CanonicalUID(onWall),
	})
	if !errors.Is(err, ErrSamePlaque) {
		t.Fatalf("a plaque replacing itself = %v, want ErrSamePlaque", err)
	}
	if status, _, _, _ := f.row(t, onWall); status != PlaqueActive {
		t.Fatalf("status = %q after a self-replacement was refused, want active", status)
	}
}

// TestPlaquesDB_TheRowIsNeverDeletedByThisRole is the card's "the old row is not
// deleted" criterion asserted as a GRANT rather than as a habit: nothing in this
// package deletes, and the role could not if it tried.
func TestPlaquesDB_TheRowIsNeverDeletedByThisRole(t *testing.T) {
	f := newPlaqueFixture(t)
	uid := f.load(t, f.tenantID, PlaqueRetired, f.locationID)

	err := f.data.WithTenant(context.Background(), f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		_, e := tx.Exec(ctx, `DELETE FROM tags WHERE tenant_id = $1 AND uid = $2`, f.tenantID, uid)
		return e
	})
	if err == nil {
		t.Fatal("tappa_app deleted a plaque row; historical transactions resolve through " +
			"tag_uid and must keep resolving (§4.3, §4.6)")
	}
	if !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("DELETE failed with %v, want a privilege refusal", err)
	}
	if status, _, _, _ := f.row(t, uid); status != PlaqueRetired {
		t.Fatalf("row is gone or changed after the refused DELETE (status=%q)", status)
	}
}

// TestPlaques_ACheckViolationIsASENTENCEnotACRASH pins the 23514 mapping, and it
// is a UNIT test on the classifier because the state it protects against can no
// longer be CREATED.
//
// 🔴 THE MEASUREMENT THAT DECIDED THE SHAPE OF THIS TEST, 2026-08-09. Migration
// 00013 shipped tags_uid_canonical_hex as NOT VALID, so 18 010 pre-existing
// lower-case rows survive and are FROZEN -- a CHECK is evaluated on every UPDATE,
// so any write to them answers 23514. But a CHECK binds EVERY role, so a new one
// cannot be inserted even as tappa_owner (measured: `INSERT ... 'abc...'` ->
// "new row for relation \"tags\" violates check constraint
// \"tags_uid_canonical_hex\" (SQLSTATE 23514)"). The frozen rows that exist belong
// to tenants a fresh fixture cannot see, and RLS is what stops this test reaching
// them -- correctly.
//
// So the state is REAL, UNREACHABLE FROM A FIXTURE, and the honest thing to pin is
// the MAPPING: without it a manager on a development database meets a 500 on a row
// their own list showed them. ListTagsForTenant returns those rows like any other.
func TestPlaques_ACheckViolationIsASENTENCEnotACRASH(t *testing.T) {
	violation := &pgconn.PgError{Code: "23514", ConstraintName: "tags_uid_canonical_hex"}

	// classifyMount and classifyRetire reach the store ONLY on the pgx.ErrNoRows
	// arm, so a nil Queries is safe here and keeps this a unit test.
	if err := classifyMount(context.Background(), nil, uuid.New(), "AABBCCDDEEFF01", violation); !errors.Is(err, ErrPlaqueFrozen) {
		t.Errorf("classifyMount(23514) = %v, want ErrPlaqueFrozen", err)
	}
	if err := classifyRetire(context.Background(), nil, uuid.New(), "AABBCCDDEEFF01", violation); !errors.Is(err, ErrPlaqueFrozen) {
		t.Errorf("classifyRetire(23514) = %v, want ErrPlaqueFrozen", err)
	}
	// ANTI-VACUITY: a classifier that answered ErrPlaqueFrozen for EVERYTHING would
	// pass the two assertions above and would be useless. A foreign-key violation is
	// a different sentence and must stay one.
	fk := &pgconn.PgError{Code: "23503", ConstraintName: "tags_location_fk"}
	if err := classifyMount(context.Background(), nil, uuid.New(), "AABBCCDDEEFF01", fk); !errors.Is(err, ErrUnknownVenue) {
		t.Errorf("classifyMount(23503) = %v, want ErrUnknownVenue", err)
	}
}

// TestPlaques_TheTwoBoundariesAnswerTwoDIFFERENTQuestions.
//
// 🔴 THERE ARE TWO FUNCTIONS AND COLLAPSING THEM REOPENED PHASE A's DEFECT. The
// first version had one, which upper-cased — and it was measured making the section
// answer "that plaque id is not one of this business's" about a row the same page
// had just listed, because `tags.uid` is char(14), case-SENSITIVE, and the table
// still holds 18 010 lower-case rows that predate 00013.
//
//	PlaqueUID   may this be WRITTEN?   canonical only. db/queries/tags.sql's own
//	            predicate on @replaced_by is `~ '^[0-9A-F]{14}$'` on the UNCAST
//	            parameter, and 00013 demands the same of every new row.
//	PlaqueRef   may this be LOOKED UP?  either case, PRESERVED, because the row a
//	            manager just saw is the row the link must open.
//
// 🔴 BOTH STILL BOUND THE SHAPE, and that is the part neither may drop: measured in
// db/queries/tags.sql, `'AABBCCDDEEFF01ZZZZZZ'::char(14)` becomes 'AABBCCDDEEFF01'
// with NO error — so an unbounded value does not fail, it becomes a DIFFERENT,
// possibly real plaque, and the self-FK then accepts it.
func TestPlaques_TheTwoBoundariesAnswerTwoDIFFERENTQuestions(t *testing.T) {
	tests := []struct {
		name, in string
		// wantUID is what PlaqueUID answers ("" = refused); wantRef is PlaqueRef's.
		wantUID, wantRef string
	}{
		{name: "canonical", in: "AABBCCDDEEFF01",
			wantUID: "AABBCCDDEEFF01", wantRef: "AABBCCDDEEFF01"},
		{
			// 🔴 THE ROW THE PANEL COULD NOT OPEN. A lower-case uid may never be
			// WRITTEN — and must be LOOKABLE-UP, exactly as stored.
			name: "lower case: refused for writing, preserved for looking up",
			in:   "b27188a6d32e49", wantUID: "", wantRef: "b27188a6d32e49",
		},
		{name: "mixed case", in: "EF6A9A125C36Ab", wantUID: "", wantRef: "EF6A9A125C36Ab"},
		{name: "surrounding space", in: "  AABBCCDDEEFF01\n",
			wantUID: "AABBCCDDEEFF01", wantRef: "AABBCCDDEEFF01"},
		{name: "over-long: the truncation case", in: "AABBCCDDEEFF01ZZZZZZ"},
		{name: "over-long but all hex", in: "AABBCCDDEEFF0199"},
		{name: "too short", in: "AABBCCDDEEFF0"},
		{name: "not hex", in: "AABBCCDDEEFFZZ"},
		{name: "empty", in: ""},
		{name: "a uuid, not a plaque id", in: uuid.New().String()},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := PlaqueUID(tc.in)
			switch {
			case tc.wantUID == "":
				if !errors.Is(err, ErrPlaqueUID) {
					t.Errorf("PlaqueUID(%q) = (%q, %v), want ErrPlaqueUID", tc.in, got, err)
				}
			case err != nil || string(got) != tc.wantUID:
				t.Errorf("PlaqueUID(%q) = (%q, %v), want %q", tc.in, got, err, tc.wantUID)
			}

			ref, err := PlaqueRef(tc.in)
			switch {
			case tc.wantRef == "":
				if !errors.Is(err, ErrPlaqueUID) {
					t.Errorf("PlaqueRef(%q) = (%q, %v), want ErrPlaqueUID", tc.in, ref, err)
				}
			case err != nil || ref != tc.wantRef:
				t.Errorf("PlaqueRef(%q) = (%q, %v), want %q EXACTLY as typed", tc.in, ref, err, tc.wantRef)
			}
		})
	}
	// ANTI-VACUITY: the two really do differ somewhere, or this whole table is one
	// function tested twice.
	if _, err := PlaqueUID("b27188a6d32e49"); err == nil {
		t.Fatal("PlaqueUID accepted a lower-case uid; the two boundaries have collapsed")
	}
	if ref, err := PlaqueRef("b27188a6d32e49"); err != nil || ref != "b27188a6d32e49" {
		t.Fatalf("PlaqueRef folded or refused a lower-case uid (%q, %v); the row a "+
			"manager sees would be unopenable", ref, err)
	}
}

// --- section 4.7: the type wall --------------------------------------------------

// TestPlaquesDB_NoTypeOnThisPathCanCarryAKey requires that none of the types this
// package hands to the panel COULD hold a plaque's key.
//
// 🔴 IT IS TWO ALLOW-LISTS, NOT A DENYLIST, AND THE PREVIOUS VERSION WAS THE LATTER
// AND WAS BEATEN IN THREE SHAPES. That version failed on a `[]byte` and on a field
// whose NAME matched a forbidden word; an audit added, and it passed:
//
//	Material [44]byte        the envelope's EXACT length — an ARRAY, not a slice
//	Ref string               a neutral name, holding whatever a caller puts in it
//	Extras map[string][]byte the byte slice one indirection away, behind a map
//
// This repository's own lesson, already written down for audit_log.detail: a
// forbidden-string scan protects against what you thought of, an allow-list protects
// against what you did not. So:
//
//	THE FIELD NAMES are enumerated per type. A new field fails until somebody adds
//	it here, which is the moment to ask what it carries.
//	THE FIELD TYPES are enumerated by KIND, so a shape nobody named — an array, a
//	map, an interface, a channel — fails on the shape alone.
//
// ⚠️ WHAT IS STILL NOT COVERED, counted rather than implied:
//   - the RENDER types (web/templates/components, web/templates/pages). A domain
//     package cannot import the render layer, so its twin lives in internal/handler:
//     TestPlaqueViewModels_CannotCarryAKey.
//   - internal/sun, which legitimately reads the key through resolve_tag_by_uid to
//     verify a CMAC. It is on the far side of this wall by design.
//   - a caller reaching store.Queries directly. Nothing in the panel does, and the
//     SQL half below is what makes that safe rather than merely true today.
//   - a key ENCODED INTO A PERMITTED FIELD — hex in a string, base64 in a name.
//     No type system refuses that. What refuses it is that no query on this path
//     SELECTS the column at all (the test below), so there is nothing to encode.
func TestPlaquesDB_NoTypeOnThisPathCanCarryAKey(t *testing.T) {
	fields := map[string][]string{
		// EncodedAt (M10 F0-6) is a *time.Time — the stamp, never key material.
		"tenant.Plaque": {"UID", "Status", "LocationID", "LastCtr", "RetiredAt",
			"ReplacedBy", "Replaces", "LastSeen", "CreatedAt", "Canonical", "EncodedAt"},
		"tenant.PlaqueScreen": {"Plaques", "Capped", "Zone"},
		"tenant.Replacement":  {"Retired", "Mounted"},
		"tenant.PlaqueEvent":  {"Action", "At", "ActorName", "BySystem"},
		// 🔴 THE COMMAND TYPES ARE ROOTS TOO (N4). An audit added `Aud4Key []byte` and
		// `Aud4Blob [44]byte` to UnmountCommand and the wall stayed green: the test was
		// called "NoTypeOnThisPath" while its roots were only the READ types. A command
		// travels the same path in the other direction — handler to domain — so a field
		// on one is exactly as reachable.
		"tenant.MountCommand":   {"TenantID", "ActorID", "UID", "LocationID", "VenueName"},
		"tenant.UnmountCommand": {"TenantID", "ActorID", "UID", "VenueName"},
		"tenant.ReplaceCommand": {"TenantID", "ActorID", "RetiringUID", "SuccessorUID", "VenueName"},
	}
	seen := map[string]bool{}
	for _, root := range []struct {
		name string
		ty   reflect.Type
	}{
		{"tenant.Plaque", reflect.TypeOf(Plaque{})},
		{"tenant.PlaqueScreen", reflect.TypeOf(PlaqueScreen{})},
		{"tenant.Replacement", reflect.TypeOf(Replacement{})},
		{"tenant.PlaqueEvent", reflect.TypeOf(PlaqueEvent{})},
		{"tenant.MountCommand", reflect.TypeOf(MountCommand{})},
		{"tenant.UnmountCommand", reflect.TypeOf(UnmountCommand{})},
		{"tenant.ReplaceCommand", reflect.TypeOf(ReplaceCommand{})},
	} {
		walkKeylessType(t, root.name, root.ty, fields, seen)
	}
	// ANTI-VACUITY: every named type must really have been visited, or the field
	// lists above are describing nothing.
	for name := range fields {
		if !seen[name] {
			t.Errorf("%s is described here but the walk never reached it", name)
		}
	}
}

// walkKeylessType is the shared walker. It is duplicated in internal/handler over
// the render types, and the duplication is NAMED rather than hidden: sharing it
// would mean a domain package importing the render layer or a third package for
// forty lines.
//
// permitted names come from `fields`; a type with no entry is walked for SHAPE only,
// which is what lets the render copy walk a whole section view without enumerating
// somebody else's model.
func walkKeylessType(t *testing.T, path string, ty reflect.Type, fields map[string][]string, seen map[string]bool) {
	t.Helper()
	for ty.Kind() == reflect.Ptr {
		ty = ty.Elem()
	}
	// THE TWO TYPES THAT ARE PERMITTED BY IDENTITY, and uuid.UUID is the reason the
	// array rule below cannot be "no arrays at all": it IS a [16]byte. Permitting it
	// by identity rather than by shape is what keeps [44]byte — the envelope's exact
	// length — refused.
	if ty == reflect.TypeOf(uuid.UUID{}) || ty == reflect.TypeOf(time.Time{}) ||
		ty == reflect.TypeOf(time.Location{}) {
		return
	}
	switch ty.Kind() {
	case reflect.Bool, reflect.String,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return
	case reflect.Slice:
		if ty.Elem().Kind() == reflect.Uint8 {
			t.Errorf("%s is a []byte: a plaque's KEK-wrapped key is a []byte (§4.7)", path)
			return
		}
		walkKeylessType(t, path+"[]", ty.Elem(), fields, seen)
		return
	case reflect.Struct:
		// fall through
	default:
		// 🔴 EVERYTHING ELSE IS REFUSED BY SHAPE: an ARRAY (however long), a MAP, an
		// INTERFACE, a channel, a function, a uintptr. Each of those was, or could
		// carry, one of the three shapes that beat the denylist.
		t.Errorf("%s is a %s; only named scalars, structs and non-byte slices are "+
			"permitted on this path, because every other shape can carry bytes (§4.7)",
			path, ty.Kind())
		return
	}

	if want, ok := fields[path]; ok {
		seen[path] = true
		got := make([]string, 0, ty.NumField())
		for i := 0; i < ty.NumField(); i++ {
			got = append(got, ty.Field(i).Name)
		}
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("%s has fields %v, want exactly %v — a field here is a deliberate "+
				"decision, so an addition must be argued for rather than inherited (§4.7)",
				path, got, want)
		}
	}
	for i := 0; i < ty.NumField(); i++ {
		f := ty.Field(i)
		walkKeylessType(t, path+"."+f.Name, f.Type, fields, seen)
	}
}

// TestPlaquesDB_NoShippedTagQuerySelectsTheKey is the OTHER half of the wall, and
// it reads db/queries/tags.sql rather than trusting the types: a query that READ
// aes_key_ref would put a wrapped key into template data, log lines and HTTP
// responses for a value no pixel renders.
//
// 🔴 THE RESOLVER IS THE ONE PATH THAT LEGITIMATELY READS IT, and it is NOT in this
// file -- it is a SECURITY DEFINER function in migration 00004, reached only by
// internal/sun. That separation is why this assertion can be absolute here.
//
// 🔴 THE RULE IS NOW DIRECTIONAL, AND THE OLD ONE WAS NOT. Until FAZ B2c-2a this
// test refused the STRING `aes_key_ref` on any non-comment line of the file, and
// that was a fine approximation while every statement in the file was a read. ADR
// 0017 §3.1 ended that: the encode flow is an HTTP endpoint, internal/db/pool.go
// refuses an owner/superuser/BYPASSRLS DSN in production, so the loader that writes
// a plaque row connects as tappa_app and its INSERT names the column. The old rule
// would have failed that statement -- correctly by its own letter, wrongly by its
// own PURPOSE, which the doc comment states as "a query that selected it".
//
// 🔴 THE RULE IS ABSOLUTE, WITH THE ONE THING IT WAS MISSING: A WAY TO SAY YES.
// See keyRefAllowedLines -- a list of the EXACT statement text permitted to contain
// the column, bound to the loader's NAME. Anything else, of any shape, is refused.
//
// 🔴 AND THIS SCAN IS **NOT** THE WALL. IT IS ONE HALF, AND THE SMALLER HALF, AND
// THREE ROUNDS OF SAYING OTHERWISE IS THE REASON THAT IS WRITTEN IN CAPITALS.
// Successive audits produced FOURTEEN spellings that return this column, and each
// design was falsified by the next reader:
//
//	round 2  )RETURNING with no space · )SELECT with no space · ON CONFLICT DO UPDATE
//	round 3  RETURNING * · t.* · tags.* · a trailing comment containing "returning"
//	round 4  AES_KEY_REF · Aes_Key_Ref · aes_key_reF (PostgreSQL folds unquoted
//	         identifiers) · bare `tags` · to_jsonb(tags) · row_to_json(tags) ·
//	         U&"\0061es_key_ref"
//
// The round-4 seven are the ones that matter, because they broke the ARGUMENT this
// design was built on. That argument said "the absolute rule caught all seven, so
// the search is over"; measured, round 1's absolute rule used the same case-SENSITIVE
// Contains and would have missed three of these, and it had no notion of a
// whole-row function at all. THE ABSOLUTE RULE WAS NEVER COMPLETE EITHER.
//
// 🔴 SO THE GATE MOVED TO THE GENERATED ARTIFACT, and that is where the load now
// sits: cmd/tappa/storekeyshape_test.go. SQL text is an infinite space; the
// generated Go is finite, ours, and countable with go/ast. Measured, all seven
// round-4 spellings pasted into the SHIPPED loader: this scan reports GREEN on seven,
// that one RED on all seven.
//
// ⚠️ AND THE VERB HERE WAS TOO BIG UNTIL A FIFTH AUDIT: this line said that file
// "pins the FIELD SETS of EVERY tags query's return type". It pins ten NAMED row
// types out of tags.sql.go -- which is a ratchet, not a survey -- and a SECOND,
// separate gate in the same file walks all 107 query methods across all nineteen
// generated files for []byte results. It was the second one that caught the
// single-column whole-row class; the pin could not, because such a query gets no row
// type at all.
//
// 🔴 AND AS OF 2026-08-24 THIS FILE IS THE THIRD LINE OF DEFENCE, NOT THE FIRST.
// Migration 00022 revoked SELECT on tags.aes_key_ref from tappa_app entirely, because
// a security audit produced a leak that CHANGES NO SHAPE AT ALL -- one substitution in
// GetTagForTenant's select list, `g.status -> to_jsonb(g)::text AS status`, which
// emits a byte-identical row type and carries the whole row out through a field that
// was already a string. Measured: this scan GREEN, the signature inventory GREEN,
// redline-check exit 0 -- and the same mutation under the new privilege fails at
// runtime with `permission denied for table tags (SQLSTATE 42501)`.
//
// THIS FILE IS KEPT ANYWAY, and the reason is not sentiment: it reads a DIFFERENT
// artifact, it costs nothing, and it fires on the one spelling a developer is most
// likely to actually type. Three partial nets over one property beat two. What it may
// no longer claim is completeness -- and it does not.
func TestPlaquesDB_NoShippedTagQuerySelectsTheKey(t *testing.T) {
	raw, err := os.ReadFile("../../../db/queries/tags.sql")
	if err != nil {
		t.Fatalf("read db/queries/tags.sql: %v", err)
	}
	sql := string(raw)
	// ANTI-VACUITY: the file must be the one this package uses.
	for _, name := range []string{"ListTagsForTenant", "GetTagForTenant",
		"AssignTagToLocation", "RetireTagForReplacement", "ListTagLastSeen",
		"InsertUnassigned", "MarkTagEncoded"} {
		if !strings.Contains(sql, name) {
			t.Fatalf("db/queries/tags.sql does not declare %s; this test is reading the wrong file", name)
		}
	}

	findings, read := keyRefFindings(sql)
	for _, f := range findings {
		t.Error(f)
	}
	// ANTI-VACUITY: without this the whole test passes on a tree where the split
	// stopped matching -- the failure mode every scanner in this repo has hit at
	// least once.
	// 🔴 EXACT, NOT A FLOOR (audit, 2026-08-24). This read `read < 8` while its own
	// message said ten were declared -- so TWO named queries could vanish from the file
	// without the vacuity half noticing, which is the one thing it is for.
	// ELEVEN since 2026-10-18 (M11 API-11 fix 1): LockSandboxPlaque reads no tags row at
	// all -- it takes an advisory lock over the caller's own tenants row -- so it sits in
	// neither wall's blind spot.
	// TWELVE since 2026-12-15 (M17-04 audit round 7): ListTagViewCounters reads transactions only -- a branch view's
	// largest verified counter per plaque -- and selects no tags column at all.
	if read != 12 {
		t.Fatalf("%d named quer(ies) were read out of db/queries/tags.sql; TWELVE were declared "+
			"when this was last pinned (2026-12-15). A query was added or removed: update this "+
			"number in the same edit, and check that the new one belongs to neither wall's "+
			"blind spot", read)
	}
	t.Logf("%d named queries read from db/queries/tags.sql", read)
}

// keyRefAllowedLines is the ENTIRE permission this wall grants: the exact
// statement lines of db/queries/tags.sql that may contain a wrapped-key column
// (`aes_key_ref` or, since ADR 0018 / migration 00023, `app_key_ref`), matched as
// whole strings after whitespace collapsing. The loader names both in one INSERT,
// so both permitted lines carry both columns.
//
// 🔴 IT IS AN ALLOW-LIST OF **TEXT**, NOT OF SHAPES, AND THAT IS THE THIRD AND
// FINAL DESIGN OF THIS SCAN. The history is the argument and it is short:
//
//	round 1  ABSOLUTE ("any non-comment line containing the column FAILS").
//	         Replaced because ADR 0017 §5.1 step 3 makes an INSERT that NAMES the
//	         column mandatory, so the absolute rule refused a required statement.
//	round 2  DIRECTIONAL (INSERT in / RETURNING out / SELECT / ON CONFLICT).
//	         An audit measured THREE escapes; they were closed by matching
//	         keywords on token boundaries instead of spaces.
//	round 3  A SECOND AUDIT MEASURED FOUR MORE, and that is the datum that ends
//	         the approach rather than patching it:
//
//	           RETURNING *                      -> 0 findings
//	           RETURNING t.*                    -> 0 findings
//	           RETURNING tags.*, uid            -> 0 findings
//	           RETURNING uid, aes_key_ref;
//	             -- nothing else is returning   -> 0 findings
//
//	         Two causes, neither exotic: a STAR does not contain the column NAME,
//	         so no substring test over the clause can see it; and the word
//	         "returning" inside a trailing comment moved the clause index past the
//	         real clause.
//
// 🔴 WHAT `RETURNING *` WOULD ACTUALLY COST, MEASURED BY RUNNING `make gen` RATHER
// THAN BY READING (the previous audit could not run it, and the answer is worse
// than it assumed): sqlc expands the star to all TEN columns and stops emitting a
// bespoke row type altogether -- InsertUnassigned's signature becomes
// `(Tag, error)` and the generated body scans `&i.AesKeyRef` directly. So the
// 44-byte envelope crosses the wire on EVERY plaque load and lands in a `[]byte`
// field of a shared model type. The probe was reverted and the revert verified
// with cmp on both files.
//
// ⚠️ AND THE TYPE WALL DOES NOT CATCH IT, which is why this one has to:
// TestPlaquesDB_NoTypeOnThisPathCanCarryAKey roots at this package's own
// `tenant.*` screen types and never reaches `store.*`.
//
// 🔴 SO: SHAPE RECOGNITION IS ABANDONED. Two consecutive audits found a shape the
// recogniser did not know, in the same direction, and a third would too -- the set
// of SQL spellings is not enumerable, and this file already says so in its own
// limit list ("this is not a parser ... the safe answer to 'I cannot tell' is no").
// The absolute rule caught all SEVEN escapes; what it lacked was a way to say yes
// to the one required statement. An allow-list of exact TEXT is that, and it fails
// CLOSED by construction: any other line containing the column -- whatever its
// shape, whatever tomorrow's SQL looks like -- is refused, because it is not this
// string. Adding a second loader is then a VISIBLE EDIT to this list rather than a
// silent pass.
//
// ⚠️ THE COST, NAMED: this list is brittle on purpose. Re-indenting or rewording
// the permitted statement turns the suite RED with a message that says exactly
// what to do. That is the trade -- a false alarm a developer can fix in one line,
// against a class of silent escape that has now cost two audits.
var keyRefAllowedLines = map[string]string{
	"INSERT INTO tags (uid, tenant_id, location_id, aes_key_ref, app_key_ref, status)": "InsertUnassigned's " +
		"column list (ADR 0017 §5.1 step 3 / ADR 0018 -- the loader MUST name BOTH wrapped " +
		"keys, aes_key_ref (key 1) and app_key_ref (key 0), to write them)",
	"VALUES (@uid, @tenant_id, NULL, @aes_key_ref, @app_key_ref, 'unassigned')": "InsertUnassigned's VALUES " +
		"list -- both wrapped keys travel IN, as bound parameters",
}

// keyRefFindings is THE scan. Both the check above and its negative control call
// it, which is deliberate: a control that re-implements the thing it controls stops
// controlling it the moment the two drift (this repository has paid for that twice
// -- see cmd/tappa/insertscope_test.go's own note).
//
// It returns one message per offending LINE and the number of NAMED QUERIES it
// managed to read, which is what the anti-vacuity floor counts.
//
// ⚠️ COUNTED LIMITS, EACH WITH ITS OWN DIRECTION:
//   - OVER-report. The comment stripper is LINE-LEVEL: a line whose TRIMMED form
//     starts with `--` is dropped, a trailing comment on a code line is not. A
//     comment naming the column at the end of a statement line is therefore
//     REPORTED. Strictly more reporting than PostgreSQL would do, and -- unlike the
//     round-2 design -- no statement can hide behind it, because the trailing
//     comment is now part of the line that must match the allow-list exactly.
//   - OVER-report. A permitted line that is re-indented or reworded is reported.
//     See the cost note above; this is the trade, not an accident.
//   - UNDER-report, and it is the only one left: SQL written somewhere other than
//     db/queries/tags.sql is invisible here. cmd/tappa/insertscope_test.go walks
//     all of db/queries for a different property, and CLAUDE.md §6 forbids raw SQL
//     in handlers; neither is this scan.
//   - STATEMENTS ARE SPLIT ON sqlc's `-- name:` MARKERS, so a file that stopped
//     using them would be read as one statement. The anti-vacuity floor notices.
func keyRefFindings(sql string) (findings []string, read int) {
	// BOTH wrapped-key columns, because ADR 0018 (migration 00023) added a SECOND
	// per-plaque envelope, app_key_ref (NTAG 424 DNA key 0), of exactly aes_key_ref's
	// §4.7 sensitivity. A wall that guarded only key 1 would let key 0 out through the
	// spelling nobody listed -- the same class every earlier round of this scan paid
	// for. The two loader lines carry BOTH and are the only permission (keyRefAllowedLines).
	cols := []string{"aes_key_ref", "app_key_ref"}
	name := ""
	for _, line := range strings.Split(sql, "\n") {
		trimmed := strings.TrimSpace(line)
		// 🔴 BOTH MARKER FORMS, BECAUSE sqlc ACCEPTS BOTH AND THIS SCAN COUNTED ONE
		// (audit, 2026-08-24). Measured: a query declared `/* name: X :one */` is
		// generated normally by `make sqlc`, and this loop did not see it -- so two
		// queries could hide without the statement floor below noticing. The column
		// rule still fired on their lines, so it was never a leak on its own; it was
		// a blind spot in the ANTI-VACUITY half, which is the half that notices when
		// a scan has stopped reading.
		marker := ""
		if rest, ok := strings.CutPrefix(trimmed, "-- name:"); ok {
			marker = rest
		} else if rest, ok := strings.CutPrefix(trimmed, "/* name:"); ok {
			marker = strings.TrimSuffix(strings.TrimSpace(rest), "*/")
		}
		if marker != "" {
			name = strings.Fields(marker + " ")[0]
			read++
			continue
		}
		if strings.HasPrefix(trimmed, "--") {
			continue // a comment may NAME the column; that is how the rule is explained
		}
		// 🔴 THE STAR RULE, AND IT IS THE HALF THE COLUMN RULE STRUCTURALLY CANNOT
		// COVER. `RETURNING *` does not contain the string "aes_key_ref", so no
		// amount of matching on the COLUMN NAME can see it -- measured: with the
		// absolute column rule in place, adding `RETURNING *` to the shipped loader
		// still reported ZERO (mutation M25). And measured by running `make gen`
		// rather than by reading, the cost is concrete: sqlc expands the star to all
		// ten columns, stops emitting a bespoke row type, returns `Tag`, and scans
		// `&i.AesKeyRef` -- so the 44-byte envelope crosses the wire on every plaque
		// load. (Probe reverted; revert verified with cmp on both files.)
		//
		// So a star is refused BY ITS OWN CHARACTER, with one carve-out matched as
		// TEXT rather than as a shape: `count(*)`, which returns a number. Measured
		// on this file, the aggregate lines in CountTenantPlaques are the ONLY stars
		// it contains (their number is deliberately not given: M10 F0-6 added a
		// fourth, ready_to_mount, and a count here would have gone stale with it). A future statement that genuinely needs another
		// one adds its exact line to keyRefAllowedLines, like everything else here.
		// 🔴 THE WHOLE-ROW RULE, ADDED 2026-08-24 AFTER A FOURTH AUDIT MEASURED THE
		// CLASS. `to_jsonb(tags)` and `row_to_json(tags)` project EVERY column --
		// aes_key_ref included -- with NO wildcard and NO column name, so neither the
		// star rule nor the column rule can see them. Measured end to end: as a
		// single-column projection they get no Row type at all, which is how they
		// walked past every gate this repository had.
		//
		// 🔴 THE CLAIM THIS BLOCK MADE WAS TOO BIG AND A FIFTH AUDIT MEASURED IT DOWN.
		// It said the rule catches "the MECHANISM rather than the function names", and
		// that the family was covered. It is not: the rule matches the bare TOKEN
		// `tags`, so every one of these walked through it --
		//
		//	to_jsonb(g)                (an ALIAS -- and this file's own reads already
		//	                            write `FROM tags g`, so it is the NATURAL form)
		//	to_jsonb ( tags )          (inner whitespace -- round two's `)RETURNING`
		//	                            lesson, inside the rule written to answer it)
		//	to_jsonb(public.tags)      (schema qualification)
		//	to_jsonb(\n tags \n)        (split across lines)
		//
		// WHAT IT ACTUALLY CATCHES, stated at that size: a whole-row projection that
		// names the table by its bare token on one line. It is kept because it is free
		// and it fires on the spelling somebody would type first -- NOT because it
		// covers the family. What carries this class now is the INVENTORY in
		// cmd/tappa/storekeyshape_test.go, where every one of those spellings changes a
		// method signature.
		//
		// MEASURED COST TODAY: zero. No non-comment line in any of the seventeen
		// db/queries files matches it.
		lower := strings.ToLower(strings.Join(strings.Fields(trimmed), " "))
		for _, delim := range []string{"(tags)", "(tags ", "(tags,", "(tags."} {
			if strings.Contains(lower, delim) {
				collapsed := strings.Join(strings.Fields(trimmed), " ")
				findings = append(findings, "db/queries/tags.sql: "+name+" passes the TABLE `tags` "+
					"as a VALUE. to_jsonb(tags), row_to_json(tags) and (tags).col each project "+
					"EVERY column including aes_key_ref, with no wildcard and no column name for "+
					"any other rule to see -- and as a single-column projection sqlc gives it no "+
					"Row type either. Name the columns. Line: "+collapsed)
				break
			}
		}
		starred := strings.ReplaceAll(strings.ToLower(strings.Join(strings.Fields(trimmed), " ")), "count(*)", "")
		if strings.Contains(starred, "*") {
			collapsed := strings.Join(strings.Fields(trimmed), " ")
			if _, ok := keyRefAllowedLines[collapsed]; !ok {
				where := "db/queries/tags.sql"
				if name != "" {
					where += ": " + name
				}
				findings = append(findings, where+" has a line with a WILDCARD. A star does not "+
					"contain the column name, so the rule below cannot see it, and sqlc expands "+
					"it to every column -- including aes_key_ref, which then crosses the wire as "+
					"a []byte on a shared model type (§4.7, measured with make gen). Name the "+
					"columns. Line: "+collapsed)
				continue
			}
		}
		// 🔴 LOWER-CASED, BECAUSE POSTGRESQL FOLDS UNQUOTED IDENTIFIERS AND THIS TEST
		// DID NOT (audit, 2026-08-24). `RETURNING AES_KEY_REF` is the same column to
		// the server and was a different string to this scan -- measured, three
		// spellings escaped (AES_KEY_REF, Aes_Key_Ref, aes_key_reF). Worse, the star
		// rule three lines above ALREADY lower-cased, so the inconsistency lived
		// inside one function.
		col := ""
		low := strings.ToLower(trimmed)
		for _, c := range cols {
			if strings.Contains(low, c) {
				col = c
				break
			}
		}
		if col == "" {
			continue
		}
		// Whitespace is collapsed so indentation is not part of the identity, and
		// nothing else is normalised: the match is on the statement TEXT.
		collapsed := strings.Join(strings.Fields(trimmed), " ")
		if _, ok := keyRefAllowedLines[collapsed]; ok {
			if name == "InsertUnassigned" {
				continue
			}
			findings = append(findings, "db/queries/tags.sql: "+name+" reuses a line permitted "+
				"only inside InsertUnassigned. The allow-list is bound to the LOADER, not to "+
				"the text alone: "+collapsed)
			continue
		}
		where := "db/queries/tags.sql"
		if name != "" {
			where += ": " + name
		}
		findings = append(findings, where+" has a line containing "+col+" that is not the "+
			"loader's permitted text, so the wrapped key may be travelling OUT of the database "+
			"-- into template data, log lines and HTTP responses for a value no pixel renders "+
			"(§4.7). The one path that may read it is resolve_tag_by_uid (migration 00004), "+
			"reached by TWO packages (internal/sun and internal/domain/checkin). If this line "+
			"is a NEW legitimate loader, add its "+
			"exact text to keyRefAllowedLines and say why. Line: "+collapsed)
	}
	return findings, read
}

// TestPlaquesDB_KeyRefScanFlagsTheShapesItClaims is the negative control: a scanner
// with no proof that it fires is a scanner that may have stopped reading. Every case
// drives keyRefFindings, the exact function the check above drives.
func TestPlaquesDB_KeyRefScanFlagsTheShapesItClaims(t *testing.T) {
	t.Parallel()

	// MUST REPORT.
	for name, sql := range map[string]string{
		"a SELECT list carrying the key": `
			-- name: GetTagForTenant :one
			SELECT g.uid, g.aes_key_ref FROM tags g WHERE g.tenant_id = @tenant_id;`,
		// 🔴 THE SECOND WRAPPED KEY (ADR 0018, migration 00023). app_key_ref does not
		// contain the string "aes_key_ref", so before the scan covered both columns this
		// SELECT reported nothing -- the exact blind spot every earlier round left.
		"a SELECT list carrying the app master key": `
			-- name: GetTagForTenant :one
			SELECT g.uid, g.app_key_ref FROM tags g WHERE g.tenant_id = @tenant_id;`,
		"an UPDATE returning the key": `
			-- name: AssignTagToLocation :one
			UPDATE tags SET status = 'active' WHERE uid = @uid
			RETURNING uid, aes_key_ref;`,
		"an INSERT returning the key": `
			-- name: InsertUnassigned :one
			INSERT INTO tags (uid, tenant_id, aes_key_ref) VALUES (@uid, @tenant_id, @aes_key_ref)
			RETURNING uid, aes_key_ref;`,
		"an INSERT nobody put on the writers list": `
			-- name: LoadPlaqueSomeOtherWay :one
			INSERT INTO tags (uid, tenant_id, aes_key_ref) VALUES (@uid, @tenant_id, @aes_key_ref)
			RETURNING uid;`,
		"an INSERT ... SELECT, which reads and writes at once": `
			-- name: InsertUnassigned :one
			INSERT INTO tags (uid, tenant_id, aes_key_ref)
			SELECT g.uid, g.tenant_id, g.aes_key_ref FROM tags g;`,
		"a WHERE that filters on the key": `
			-- name: ListTagsForTenant :many
			SELECT g.uid FROM tags g WHERE g.aes_key_ref = @ref;`,

		// 🔴 THE THREE SHAPES THE FIRST VERSION OF THIS SCAN LET THROUGH, ADDED BY
		// THE AUDIT THAT MEASURED THEM (2026-08-24). All three reported ZERO
		// findings, all three would have been caught by the ABSOLUTE rule this
		// directional one replaced, and PostgreSQL accepts two of them verbatim
		// (measured, BEGIN … ROLLBACK, both INSERT 0 1). The first is the exact
		// shape this test's own doc calls "the value coming BACK OUT, which is
		// exactly what this wall exists to stop".
		"an INSERT whose RETURNING has no space before it": `
			-- name: InsertUnassigned :one
			INSERT INTO tags (uid, tenant_id, aes_key_ref) VALUES (@uid, @tenant_id, @aes_key_ref)RETURNING uid,aes_key_ref;`,
		"an INSERT ... SELECT with no space before SELECT": `
			-- name: InsertUnassigned :one
			INSERT INTO tags (uid, tenant_id, aes_key_ref)SELECT g.uid, g.tenant_id, g.aes_key_ref FROM tags g;`,
		"an allow-listed INSERT that REWRITES the key in ON CONFLICT": `
			-- name: InsertUnassigned :one
			INSERT INTO tags (uid, tenant_id, aes_key_ref) VALUES (@uid, @tenant_id, @aes_key_ref)
			ON CONFLICT (uid) DO UPDATE SET aes_key_ref = EXCLUDED.aes_key_ref
			RETURNING uid;`,

		// 🔴 THE FOUR SHAPES THE **DIRECTIONAL** SCAN LET THROUGH, ADDED BY THE
		// SECURITY AUDIT THAT MEASURED THEM (2026-08-24, round 2). All four reported
		// ZERO, all four were caught by the ABSOLUTE rule two rounds ago, and the
		// first is the one that matters: adding `RETURNING *` to the shipped loader
		// sends the 44-byte envelope back to the process on EVERY plaque load.
		//
		// Two independent causes, and neither is exotic:
		//   * a STAR does not contain the column NAME, so a substring test over the
		//     RETURNING clause cannot see it;
		//   * the word "returning" in a TRAILING COMMENT moved the clause index past
		//     the real clause.
		"an INSERT with RETURNING *": `
			-- name: InsertUnassigned :one
			INSERT INTO tags (uid, tenant_id, aes_key_ref) VALUES (@uid, @tenant_id, @aes_key_ref)
			RETURNING *;`,
		"an INSERT with RETURNING t.*": `
			-- name: InsertUnassigned :one
			INSERT INTO tags AS t (uid, tenant_id, aes_key_ref) VALUES (@uid, @tenant_id, @aes_key_ref)
			RETURNING t.*;`,
		"an INSERT with RETURNING tags.*, uid": `
			-- name: InsertUnassigned :one
			INSERT INTO tags (uid, tenant_id, aes_key_ref) VALUES (@uid, @tenant_id, @aes_key_ref)
			RETURNING tags.*, uid;`,
		"an INSERT whose RETURNING is hidden behind a trailing comment": `
			-- name: InsertUnassigned :one
			INSERT INTO tags (uid, tenant_id, aes_key_ref) VALUES (@uid, @tenant_id, @aes_key_ref)
			RETURNING uid, aes_key_ref; -- nothing else is returning here`,

		// 🔴 THE ALLOW-LIST IS BOUND TO THE LOADER'S NAME, NOT TO THE TEXT ALONE.
		// Copying the permitted lines under a different query name is the obvious
		// way to launder a second loader past a text allow-list, so it is refused
		// and the refusal says why. (Both permitted lines appear verbatim; only the
		// name differs.)
		"the permitted text copied under a DIFFERENT query name": `
			-- name: LoadPlaqueSomeOtherWay :one
			INSERT INTO tags (uid, tenant_id, location_id, aes_key_ref, app_key_ref, status)
			VALUES (@uid, @tenant_id, NULL, @aes_key_ref, @app_key_ref, 'unassigned')
			RETURNING uid, created_at;`,

		// 🔴 THE STAR CASES. None of these contains the string "aes_key_ref", so
		// they are the half no column-name rule can reach — and the first is the
		// blocker that survived the absolute rule (mutation M25) until the star rule
		// was added. A SELECT star is included because the danger is the wildcard,
		// not the verb.
		"the shipped loader with RETURNING *": `
			-- name: InsertUnassigned :one
			INSERT INTO tags (uid, tenant_id, location_id, aes_key_ref, app_key_ref, status)
			VALUES (@uid, @tenant_id, NULL, @aes_key_ref, @app_key_ref, 'unassigned')
			RETURNING *;`,
		"a read with SELECT *": `
			-- name: GetTagForTenant :one
			SELECT * FROM tags WHERE uid = @uid AND tenant_id = @tenant_id;`,
		"a qualified star": `
			-- name: ListTagsForTenant :many
			SELECT g.* FROM tags g WHERE g.tenant_id = @tenant_id;`,

		// 🔴 THE WHOLE-ROW FAMILY (fourth audit). None of these contains the column
		// name and none contains a wildcard; the first two escaped EVERY gate this
		// repository had, because a single-column projection gets no Row type.
		"a to_jsonb whole-row projection": `
			-- name: DumpTagForSupport :one
			SELECT to_jsonb(tags) FROM tags WHERE uid = @uid AND tenant_id = @tenant_id;`,
		"a row_to_json whole-row projection": `
			-- name: DumpTagRowJSON :one
			SELECT row_to_json(tags) FROM tags WHERE uid = @uid AND tenant_id = @tenant_id;`,
		"a whole-row projection cast to text": `
			-- name: DumpTagText :one
			SELECT (to_jsonb(tags))::text FROM tags WHERE uid = @uid AND tenant_id = @tenant_id;`,
		"a whole-row field reference": `
			-- name: DumpTagField :one
			SELECT (tags).aes_key_ref FROM tags WHERE uid = @uid;`,

		// 🔴 THE ROUND-4 CASE-FOLDING SHAPES. PostgreSQL folds unquoted identifiers
		// to lower case, so all three name the same column; this scan compared
		// case-SENSITIVELY and let all three through, while the star rule three lines
		// away already folded. The inconsistency lived inside one function.
		"an upper-case column name": `
			-- name: InsertUnassigned :one
			INSERT INTO tags (uid, tenant_id, location_id, aes_key_ref, app_key_ref, status)
			VALUES (@uid, @tenant_id, NULL, @aes_key_ref, @app_key_ref, 'unassigned')
			RETURNING uid, created_at, AES_KEY_REF;`,
		"a mixed-case column name": `
			-- name: InsertUnassigned :one
			INSERT INTO tags (uid, tenant_id, location_id, aes_key_ref, app_key_ref, status)
			VALUES (@uid, @tenant_id, NULL, @aes_key_ref, @app_key_ref, 'unassigned')
			RETURNING uid, created_at, Aes_Key_Ref;`,
		"a single upper-case letter in the column name": `
			-- name: InsertUnassigned :one
			INSERT INTO tags (uid, tenant_id, location_id, aes_key_ref, app_key_ref, status)
			VALUES (@uid, @tenant_id, NULL, @aes_key_ref, @app_key_ref, 'unassigned')
			RETURNING uid, created_at, aes_key_reF;`,
	} {
		if got, _ := keyRefFindings(sql); len(got) == 0 {
			t.Errorf("%s: the scan reported nothing.\nSQL: %s", name, sql)
		}
	}

	// MUST STAY QUIET -- a noisy check is one the next author waters down.
	for name, sql := range map[string]string{
		"the shipped loader": `
			-- name: InsertUnassigned :one
			INSERT INTO tags (uid, tenant_id, location_id, aes_key_ref, app_key_ref, status)
			VALUES (@uid, @tenant_id, NULL, @aes_key_ref, @app_key_ref, 'unassigned')
			RETURNING uid, created_at;`,
		"a read that does not touch the column": `
			-- name: GetTagForTenant :one
			SELECT g.uid, g.status FROM tags g WHERE g.tenant_id = @tenant_id AND g.uid = @uid;`,
		"a comment line naming the column": `
			-- name: MarkTagEncoded :one
			-- aes_key_ref is deliberately absent here -- see the file header.
			UPDATE tags SET encoded_at = now() WHERE uid = @uid RETURNING uid, encoded_at;`,
	} {
		if got, _ := keyRefFindings(sql); len(got) != 0 {
			t.Errorf("%s: the scan reported %d finding(s) on a CORRECT statement.\nSQL: %s\n%v",
				name, len(got), sql, got)
		}
	}

	// 🔴 AND THE ALLOW-LIST ITSELF IS RATCHETED, because a text allow-list's ONE
	// escape hatch is somebody adding a line to it. The design's answer was "that is
	// a visible edit in the diff" — measured (mutation M26), a visible edit is not a
	// RED TEST, and this repository's own rule is that a claim worth making is worth
	// mechanising. Growing the list now costs a second, deliberate edit here.
	//
	// ⚠️ WHAT THIS CANNOT DO, stated rather than implied: it cannot tell a
	// legitimate second loader from a smuggled one. That is a human review question
	// and always was. What it removes is the SILENT version.
	if len(keyRefAllowedLines) != 2 {
		t.Errorf("keyRefAllowedLines holds %d entr(ies), and TWO were the whole permission when "+
			"this ratchet was set (2026-08-24): InsertUnassigned's column list and its VALUES "+
			"list. A third entry means a new statement may carry the wrapped key — say which, "+
			"and why, and raise this number in the same edit", len(keyRefAllowedLines))
	}
	for line := range keyRefAllowedLines {
		if strings.Contains(strings.ToLower(line), "returning") {
			t.Errorf("keyRefAllowedLines permits a RETURNING clause (%q). The permission exists "+
				"for the value travelling IN; a RETURNING is the value coming BACK OUT, which "+
				"is the whole subject of this wall", line)
		}
		if strings.Contains(line, "*") {
			t.Errorf("keyRefAllowedLines permits a wildcard (%q), which sqlc expands to every "+
				"column including aes_key_ref", line)
		}
	}

	// AND THE QUERY COUNT IS ASSERTED, because "no findings" is also what a scan that
	// stopped after the first marker reports.
	if _, read := keyRefFindings(`
		-- name: A :one
		SELECT 1;
		-- name: B :one
		SELECT 2;
		-- name: C :one
		SELECT 3;`); read != 3 {
		t.Errorf("three named queries were counted as %d; the scan is not reading past the first", read)
	}
}
