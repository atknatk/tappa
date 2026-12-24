package void

// void_db_test.go -- M17-29 on real Postgres: the void's order and refusals (the card's acceptance criteria) through
// the domain -- one void per record, the reason never in a log or the trail, the own record (a linked manager refused,
// a linked owner stamped self_decided), the classes nothing can void, out of view answered as none (the whole batch),
// a mixed batch, a pending flag's void asking the decision's own gate, the queue and the review losing a voided
// record, the switch, and a void racing a decision.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/domain/review"
	"github.com/atknatk/tappa/internal/store"
	"github.com/atknatk/tappa/test/dbenv"
	"github.com/atknatk/tappa/test/fixtures"
)

// testActor is a verified actor of its own business: it marks the transaction the way adminauth.Actor does (a _test.go
// may set the marker -- redline R5d).
type testActor struct{ tenant, admin uuid.UUID }

func (a testActor) TenantID() uuid.UUID    { return a.tenant }
func (a testActor) AdminUserID() uuid.UUID { return a.admin }
func (a testActor) Mark(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `SELECT set_config('tappa.admin_actor', $1, true)`, a.admin.String())
	return err
}

// syncBuffer is a log sink two goroutines may write.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// vdWorld is one business: venues A and B; an owner, a second owner, two head-office managers and a branch manager of
// A; the switch on for it.
type vdWorld struct {
	t                   *testing.T
	ctx                 context.Context
	data                *db.DB
	owner               *pgx.Conn
	svc                 *Service
	rv                  *review.Reviewer
	log                 *syncBuffer
	tenant, a, b        uuid.UUID
	own, own2           uuid.UUID
	head, head2, branch uuid.UUID
	on                  bool
}

func newVDWorld(t *testing.T) *vdWorld {
	t.Helper()
	appDSN, ownerDSN := os.Getenv("DATABASE_URL"), os.Getenv("DATABASE_MIGRATE_URL")
	if appDSN == "" || ownerDSN == "" {
		dbenv.Skip(t, "DATABASE_URL and DATABASE_MIGRATE_URL are both required (real Postgres)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	t.Cleanup(cancel)
	data, err := db.New(ctx, &config.Config{DatabaseURL: config.NewDSN(appDSN)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(data.Close)
	trail, err := audit.New(data)
	if err != nil {
		t.Fatal(err)
	}
	owner, err := pgx.Connect(ctx, ownerDSN)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = owner.Close(context.Background()) })
	w := &vdWorld{t: t, ctx: ctx, data: data, owner: owner, log: &syncBuffer{}, tenant: uuid.New(), on: true}
	log := slog.New(slog.NewTextHandler(w.log, &slog.HandlerOptions{Level: slog.LevelDebug}))
	if w.svc, err = New(data, trail, func(id uuid.UUID) bool { return w.on && id == w.tenant }, log); err != nil {
		t.Fatal(err)
	}
	if w.rv, err = review.NewReviewer(data, trail, log); err != nil {
		t.Fatal(err)
	}
	w.exec(`INSERT INTO tenants (id, name, vat_number, business_type, structure) VALUES ($1, 'm17-29 voids', $2, 'restaurant', 'multi')`,
		w.tenant, "VAT-M1729-"+w.tenant.String())
	for _, v := range []*uuid.UUID{&w.a, &w.b} {
		if err := owner.QueryRow(ctx, `INSERT INTO locations (tenant_id, name) VALUES ($1, 'm17-29 venue') RETURNING id`, w.tenant).Scan(v); err != nil {
			t.Fatal(err)
		}
	}
	w.own, w.own2 = w.admin("owner", "all"), w.admin("owner", "all")
	w.head, w.head2 = w.admin("manager", "all"), w.admin("manager", "all")
	w.branch = w.admin("manager", "locations")
	return w
}

func (w *vdWorld) exec(sql string, args ...any) {
	w.t.Helper()
	if _, err := w.owner.Exec(w.ctx, sql, args...); err != nil {
		w.t.Fatalf("%s: %v", sql, err)
	}
}

// tenantExec runs sql as the owner in the business's context and commits: a write whose triggers read the context
// (punch_feed's approval arm refuses a row of another tenant than app.tenant_id, 55000).
func (w *vdWorld) tenantExec(sql string, args ...any) {
	w.t.Helper()
	tx, err := w.owner.Begin(w.ctx)
	if err != nil {
		w.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(w.ctx) }()
	if _, err := tx.Exec(w.ctx, `SELECT set_config('app.tenant_id', $1, true)`, w.tenant.String()); err != nil {
		w.t.Fatal(err)
	}
	if _, err := tx.Exec(w.ctx, sql, args...); err != nil {
		w.t.Fatalf("%s: %v", sql, err)
	}
	if err := tx.Commit(w.ctx); err != nil {
		w.t.Fatal(err)
	}
}

func (w *vdWorld) count(sql string, args ...any) int {
	w.t.Helper()
	var n int
	if err := w.owner.QueryRow(w.ctx, sql, args...).Scan(&n); err != nil {
		w.t.Fatalf("%s: %v", sql, err)
	}
	return n
}

// admin adds a login; a 'locations' manager is a branch manager of A.
func (w *vdWorld) admin(role, mode string) uuid.UUID {
	w.t.Helper()
	id := uuid.New()
	w.exec(`INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role, status, scope_mode) VALUES ($1, $2, 'M17-29 Admin', $3, $4, $5, 'active', $6)`,
		id, w.tenant, "vd-"+id.String()[:12]+"@example.test", "$2a$12$"+strings.Repeat("h", 53), role, mode)
	if mode == "locations" {
		tx, err := w.owner.Begin(w.ctx)
		if err != nil {
			w.t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(w.ctx) }()
		if _, err := tx.Exec(w.ctx, `SELECT set_config('tappa.admin_actor', $1, true)`, w.own.String()); err != nil {
			w.t.Fatal(err)
		}
		if err := fixtures.GiveScope(w.ctx, tx, w.tenant, id, w.own, w.a); err != nil {
			w.t.Fatal(err)
		}
		if err := tx.Commit(w.ctx); err != nil {
			w.t.Fatal(err)
		}
	}
	return id
}

// person adds a person homed at venue, linked to linkTo (uuid.Nil: nobody) -- born linked as the owner (00135).
func (w *vdWorld) person(venue, linkTo uuid.UUID) uuid.UUID {
	w.t.Helper()
	id := uuid.New()
	var link *uuid.UUID
	if linkTo != uuid.Nil {
		link = &linkTo
	}
	tx, err := w.owner.Begin(w.ctx)
	if err != nil {
		w.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(w.ctx) }()
	if _, err := tx.Exec(w.ctx, `SELECT set_config('app.tenant_id', $1, true), set_config('tappa.admin_actor', $2, true)`,
		w.tenant.String(), w.own.String()); err != nil {
		w.t.Fatal(err)
	}
	if _, err := tx.Exec(w.ctx, `INSERT INTO employees (id, tenant_id, location_id, full_name, status, invited_at, admin_user_id) VALUES ($1, $2, $3, 'M17-29 Person', 'active', now(), $4)`,
		id, w.tenant, venue, link); err != nil {
		w.t.Fatalf("a person: %v", err)
	}
	if err := tx.Commit(w.ctx); err != nil {
		w.t.Fatal(err)
	}
	return id
}

// rec is one record's shape.
type rec struct {
	person, venue uuid.UUID
	verdict       string // ok | flag | reject | ignored
	by            uuid.UUID
	practice      bool
	at            time.Time
}

// record writes r as the owner, in the business's context (the feed's trigger wants it), and returns its id: a tap
// (qr) when by is uuid.Nil, else a manual record entered by by.
func (w *vdWorld) record(r rec) uuid.UUID {
	w.t.Helper()
	at := r.at
	if at.IsZero() {
		at = time.Now().Add(-2 * time.Hour)
	}
	var typ any = "in"
	if r.verdict == "reject" || r.verdict == "ignored" {
		typ = nil
	}
	tx, err := w.owner.Begin(w.ctx)
	if err != nil {
		w.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(w.ctx) }()
	if _, err := tx.Exec(w.ctx, `SELECT set_config('app.tenant_id', $1, true)`, w.tenant.String()); err != nil {
		w.t.Fatal(err)
	}
	var id uuid.UUID
	if r.by == uuid.Nil {
		err = tx.QueryRow(w.ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type, practice)
		                          VALUES ($1, $2, $3, $4, $5, 'qr', $6, $7) RETURNING id`, w.tenant, r.person, r.venue, at, r.verdict, typ, r.practice).Scan(&id)
	} else {
		err = tx.QueryRow(w.ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type, entered_by, trust)
		                          VALUES ($1, $2, $3, $4, $5, 'manual', 'in', $6, 20) RETURNING id`, w.tenant, r.person, r.venue, at, r.verdict, r.by).Scan(&id)
	}
	if err != nil {
		w.t.Fatalf("a record %+v: %v", r, err)
	}
	if err := tx.Commit(w.ctx); err != nil {
		w.t.Fatal(err)
	}
	return id
}

// peerRecord writes a holding peer's row of person (site_tenant_id set, location_id NULL) with the triggers set aside
// (replica: the holding membership and its feed are not this test's subject -- the void's refusal of the row is).
func (w *vdWorld) peerRecord(person uuid.UUID) uuid.UUID {
	w.t.Helper()
	peer := uuid.New()
	w.exec(`INSERT INTO tenants (id, name, vat_number, business_type, structure) VALUES ($1, 'm17-29 peer', $2, 'restaurant', 'single')`,
		peer, "VAT-M1729P-"+peer.String())
	var venue uuid.UUID
	if err := w.owner.QueryRow(w.ctx, `INSERT INTO locations (tenant_id, name) VALUES ($1, 'm17-29 peer venue') RETURNING id`, peer).Scan(&venue); err != nil {
		w.t.Fatal(err)
	}
	tx, err := w.owner.Begin(w.ctx)
	if err != nil {
		w.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(w.ctx) }()
	var id uuid.UUID
	if _, err := tx.Exec(w.ctx, `SET LOCAL session_replication_role = replica`); err != nil {
		w.t.Fatal(err)
	}
	// The manual arm of transactions_site_by_channel (00043): a site venue and no site plaque, so the fixture makes no
	// tags row; the writer is the business's owner (00133's rule, its trigger set aside with the others).
	if err := tx.QueryRow(w.ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, site_tenant_id, site_location_id, occurred_at, verdict, channel, type, entered_by)
	                              VALUES ($1, $2, NULL, $3, $4, now() - interval '2 hours', 'ok', 'manual', 'in', $5) RETURNING id`,
		w.tenant, person, peer, venue, w.own).Scan(&id); err != nil {
		w.t.Fatalf("a peer's row: %v", err)
	}
	if err := tx.Commit(w.ctx); err != nil {
		w.t.Fatal(err)
	}
	return id
}

func (w *vdWorld) actor(admin uuid.UUID) testActor { return testActor{tenant: w.tenant, admin: admin} }

func (w *vdWorld) voids(record uuid.UUID) int {
	return w.count(`SELECT count(*) FROM transaction_voids WHERE tenant_id = $1 AND transaction_id = $2`, w.tenant, record)
}

func (w *vdWorld) trail(record uuid.UUID) []map[string]any {
	w.t.Helper()
	return w.trailOf(Action, record)
}

// trailOf is the record's audit rows of one action, oldest first.
func (w *vdWorld) trailOf(action string, record uuid.UUID) []map[string]any {
	w.t.Helper()
	rows, err := w.owner.Query(w.ctx, `SELECT detail FROM audit_log WHERE tenant_id = $1 AND action = $2 AND target = $3 ORDER BY at`,
		w.tenant, action, record.String())
	if err != nil {
		w.t.Fatal(err)
	}
	defer rows.Close()
	var out []map[string]any
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			w.t.Fatal(err)
		}
		m := map[string]any{}
		if err := json.Unmarshal(raw, &m); err != nil {
			w.t.Fatal(err)
		}
		out = append(out, m)
	}
	return out
}

// TestVoidDB_OneVoidPerRecordAndTheReasonStaysInTheRow: the owner voids an ok record -- one row, one trail row naming
// the void's id and no reason, one log line with no reason; a second void is ErrAlreadyVoided and the count stays 1.
// The reason carries a marker string the log and the trail are searched for.
func TestVoidDB_OneVoidPerRecordAndTheReasonStaysInTheRow(t *testing.T) {
	w := newVDWorld(t)
	p := w.person(w.a, uuid.Nil)
	r := w.record(rec{person: p, venue: w.a, verdict: "ok"})
	const marker = "VOID-REASON-MARKER-7f3a"
	got, err := w.svc.Void(w.ctx, w.actor(w.own), r, "typed twice "+marker)
	if err != nil || got.Class != ClassVoided || got.VoidID == uuid.Nil {
		t.Fatalf("the void: %+v, %v", got, err)
	}
	if _, err := w.svc.Void(w.ctx, w.actor(w.head), r, "again"); !errors.Is(err, ErrAlreadyVoided) {
		t.Errorf("a second void: %v, want ErrAlreadyVoided", err)
	}
	if n := w.voids(r); n != 1 {
		t.Errorf("%d voids of the record, want 1", n)
	}
	var reason string
	if err := w.owner.QueryRow(w.ctx, `SELECT reason FROM transaction_voids WHERE transaction_id = $1`, r).Scan(&reason); err != nil || !strings.Contains(reason, marker) {
		t.Errorf("the row's reason %q (%v)", reason, err)
	}
	rows := w.trail(r)
	if len(rows) != 1 || rows[0]["void_id"] != got.VoidID.String() {
		t.Fatalf("the trail rows: %v", rows)
	}
	if _, ok := rows[0]["self_decided"]; ok {
		t.Errorf("an unlinked void is stamped self_decided: %v", rows[0])
	}
	var raw string
	if err := w.owner.QueryRow(w.ctx, `SELECT detail::text FROM audit_log WHERE tenant_id = $1 AND action = $2`, w.tenant, Action).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(raw, marker) || strings.Contains(raw, "typed twice") {
		t.Errorf("the reason reached the trail: %s", raw)
	}
	logs := w.log.String()
	if !strings.Contains(logs, "record voided") {
		t.Fatalf("PREMISE: the log line is not there: %s", logs)
	}
	if strings.Contains(logs, marker) {
		t.Errorf("the reason reached the log: %s", logs)
	}
}

// TestVoidDB_ALinkedManagerVoidsNoRecordOfTheirOwn (ADR 0037 §4; TestReviewDB_ALinkedManagerDecidesNoRecordOfTheirOwn's
// void counterpart): a branch manager and a head-office manager linked to the record's person are refused
// (ErrOwnRecord), nothing written; a linked owner voids their own and the trail row carries self_decided.
func TestVoidDB_ALinkedManagerVoidsNoRecordOfTheirOwn(t *testing.T) {
	w := newVDWorld(t)
	for _, c := range []struct {
		who   string
		admin uuid.UUID
	}{{"the branch manager", w.branch}, {"the head-office manager", w.head}} {
		p := w.person(w.a, c.admin)
		r := w.record(rec{person: p, venue: w.a, verdict: "ok"})
		if _, err := w.svc.Void(w.ctx, w.actor(c.admin), r, "mine"); !errors.Is(err, ErrOwnRecord) {
			t.Errorf("%s's own record: %v, want ErrOwnRecord", c.who, err)
		}
		if n := w.voids(r); n != 0 {
			t.Errorf("%s's refused void wrote %d rows", c.who, n)
		}
		// ADR 0037 §10 criterion 5 (M17-29 third eye): the refusal leaves one trail row per attempt -- outside the
		// rolled-back attempt -- with the closed word, never the typed reason.
		if _, err := w.svc.Void(w.ctx, w.actor(c.admin), r, "mine again"); !errors.Is(err, ErrOwnRecord) {
			t.Errorf("%s's second attempt: %v", c.who, err)
		}
		refused := w.trailOf(ActionRefused, r)
		if len(refused) != 2 {
			t.Errorf("%s's two refused attempts left %d trail rows, want 2", c.who, len(refused))
		}
		for _, d := range refused {
			if d["record_id"] != r.String() || d["reason"] != "own_record" || d["path"] != "void" || d["layer"] != "domain" || len(d) != 4 {
				t.Errorf("%s's refusal row %v; want record_id, reason own_record, path void, layer domain and nothing else", c.who, d)
			}
		}
		if _, err := w.svc.Void(w.ctx, w.actor(w.own2), r, "CONTROL"); err != nil {
			t.Errorf("CONTROL: an owner voids %s's record: %v", c.who, err)
		}
		if n := len(w.trailOf(ActionRefused, r)); n != 2 {
			t.Errorf("CONTROL: the owner's void added a refusal row (%d)", n)
		}
	}
	p := w.person(w.a, w.own)
	r := w.record(rec{person: p, venue: w.a, verdict: "ok"})
	if _, err := w.svc.Void(w.ctx, w.actor(w.own), r, "mine, as owner"); err != nil {
		t.Fatalf("the linked owner's own record: %v", err)
	}
	if rows := w.trail(r); len(rows) != 1 || rows[0]["self_decided"] != true {
		t.Errorf("the linked owner's trail row: %v, want self_decided", rows)
	}
	if n := len(w.trailOf(ActionRefused, r)); n != 0 {
		t.Errorf("CONTROL: the linked owner's void left %d refusal rows", n)
	}
}

// TestVoidDB_WhatNothingVoids: a reject, an ignored, a practice and a holding peer's row are ErrNotVoidable for head
// office, nothing written.
func TestVoidDB_WhatNothingVoids(t *testing.T) {
	w := newVDWorld(t)
	p := w.person(w.a, uuid.Nil)
	for _, c := range []struct {
		what string
		id   uuid.UUID
	}{
		{"a reject", w.record(rec{person: p, venue: w.a, verdict: "reject"})},
		{"an ignored tap", w.record(rec{person: p, venue: w.a, verdict: "ignored"})},
		{"a practice row", w.record(rec{person: p, venue: w.a, verdict: "ok", practice: true})},
		{"a holding peer's row", w.peerRecord(p)},
	} {
		if _, err := w.svc.Void(w.ctx, w.actor(w.own), c.id, "no"); !errors.Is(err, ErrNotVoidable) {
			t.Errorf("%s: %v, want ErrNotVoidable", c.what, err)
		}
		if n := w.voids(c.id); n != 0 {
			t.Errorf("%s: %d rows written", c.what, n)
		}
	}
}

// TestVoidDB_OutOfViewIsNone: a branch manager of A voiding a record at B -- and a holding peer's row, which no branch
// holds -- is answered exactly as an id no record has (ErrUnknownRecord); one such id in a batch drops the whole batch
// and the batch's valid record is not voided. CONTROL: the branch voids its own branch's record.
func TestVoidDB_OutOfViewIsNone(t *testing.T) {
	w := newVDWorld(t)
	pa, pb := w.person(w.a, uuid.Nil), w.person(w.b, uuid.Nil)
	atA := w.record(rec{person: pa, venue: w.a, verdict: "ok"})
	atB := w.record(rec{person: pb, venue: w.b, verdict: "ok"})
	peer := w.peerRecord(pa)
	branch := w.actor(w.branch)
	for _, c := range []struct {
		what string
		id   uuid.UUID
	}{{"another branch's record", atB}, {"a holding peer's row", peer}, {"an id no record has", uuid.New()}} {
		if _, err := w.svc.Void(w.ctx, branch, c.id, "out"); !errors.Is(err, ErrUnknownRecord) {
			t.Errorf("%s: %v, want ErrUnknownRecord", c.what, err)
		}
		if _, err := w.svc.VoidMany(w.ctx, branch, Request{IDs: []uuid.UUID{atA, c.id}, Reason: "batch"}); !errors.Is(err, ErrUnknownRecord) {
			t.Errorf("a batch with %s: %v, want the whole batch ErrUnknownRecord", c.what, err)
		}
	}
	if n := w.voids(atA); n != 0 {
		t.Fatalf("a dropped batch voided the valid record (%d rows)", n)
	}
	if _, err := w.svc.Void(w.ctx, branch, atA, "CONTROL"); err != nil {
		t.Errorf("CONTROL: the branch's own record: %v", err)
	}
}

// TestVoidDB_AMixedBatchVoidsOnlyWhatPasses: valid, already voided, a holding row and the writer's own record in one
// head-office batch -- each its class, in the request's order, and only the valid one written.
func TestVoidDB_AMixedBatchVoidsOnlyWhatPasses(t *testing.T) {
	w := newVDWorld(t)
	p := w.person(w.a, uuid.Nil)
	mine := w.person(w.a, w.head)
	valid := w.record(rec{person: p, venue: w.a, verdict: "ok"})
	done := w.record(rec{person: p, venue: w.a, verdict: "ok", at: time.Now().Add(-3 * time.Hour)})
	if _, err := w.svc.Void(w.ctx, w.actor(w.own), done, "first"); err != nil {
		t.Fatal(err)
	}
	peer := w.peerRecord(p)
	own := w.record(rec{person: mine, venue: w.a, verdict: "ok"})
	rows, err := w.svc.VoidMany(w.ctx, w.actor(w.head), Request{IDs: []uuid.UUID{valid, done, peer, own}, Reason: "batch"})
	if err != nil {
		t.Fatal(err)
	}
	want := []Class{ClassVoided, ClassAlreadyVoided, ClassNotVoidable, ClassOwnRecord}
	if len(rows) != len(want) {
		t.Fatalf("rows %+v", rows)
	}
	for i, r := range rows {
		if r.Class != want[i] {
			t.Errorf("row %d: %s, want %s", i, r.Class, want[i])
		}
	}
	if a, b, c, d := w.voids(valid), w.voids(done), w.voids(peer), w.voids(own); a != 1 || b != 1 || c != 0 || d != 0 {
		t.Errorf("voids: valid %d, done %d, peer %d, own %d; want 1 1 0 0", a, b, c, d)
	}
}

// TestVoidDB_APendingFlagsVoidIsItsDecision (choice 12): for every writer x record class x verdict the void's gate
// answers what the decision's gate answers -- a pending flag is voided exactly when review.Check lets its decision
// through (asked in a rolled-back transaction before the void), and a decided or 'ok' record is voided on ActPunchVoid
// alone. The table names the cases the card names: a branch manager does not void another's pending manual record
// (ErrNeedsDecision, nothing written), head office does; a branch voids a pending tap flag; an approved record needs
// no decision authority.
func TestVoidDB_APendingFlagsVoidIsItsDecision(t *testing.T) {
	w := newVDWorld(t)
	p := w.person(w.a, uuid.Nil)
	type shape struct {
		what string
		make func() uuid.UUID
		// pending: the record is a flag nobody decided.
		pending bool
	}
	decided := func(outcome string) func(uuid.UUID) uuid.UUID {
		return func(r uuid.UUID) uuid.UUID {
			w.tenantExec(`INSERT INTO transaction_reviews (tenant_id, transaction_id, reviewer_id, outcome) VALUES ($1, $2, $3, $4)`, w.tenant, r, w.head2, outcome)
			return r
		}
	}
	approved, rejected := decided("approved"), decided("rejected")
	shapes := []shape{
		{"a pending tap flag", func() uuid.UUID { return w.record(rec{person: p, venue: w.a, verdict: "flag"}) }, true},
		{"a pending manual flag head2 wrote", func() uuid.UUID { return w.record(rec{person: p, venue: w.a, verdict: "flag", by: w.head2}) }, true},
		{"a pending manual flag the owner wrote", func() uuid.UUID { return w.record(rec{person: p, venue: w.a, verdict: "flag", by: w.own}) }, true},
		{"an approved manual flag", func() uuid.UUID {
			return approved(w.record(rec{person: p, venue: w.a, verdict: "flag", by: w.branch}))
		}, false},
		{"an ok tap", func() uuid.UUID { return w.record(rec{person: p, venue: w.a, verdict: "ok"}) }, false},
		// M17-29 Kabul 8: the other decided and 'ok' classes -- each voided on ActPunchVoid alone.
		{"an approved tap flag", func() uuid.UUID { return approved(w.record(rec{person: p, venue: w.a, verdict: "flag"})) }, false},
		{"a rejected tap flag", func() uuid.UUID { return rejected(w.record(rec{person: p, venue: w.a, verdict: "flag"})) }, false},
		{"a rejected manual flag", func() uuid.UUID {
			return rejected(w.record(rec{person: p, venue: w.a, verdict: "flag", by: w.branch}))
		}, false},
		{"an ok manual record head office wrote", func() uuid.UUID { return w.record(rec{person: p, venue: w.a, verdict: "ok", by: w.head}) }, false},
	}
	writers := []struct {
		who string
		id  uuid.UUID
	}{{"the owner", w.own}, {"head office", w.head}, {"head2, the writer of a pending manual flag", w.head2}, {"the branch manager", w.branch}}
	seenRefusal, seenPass, seenFourEyes := false, false, false
	for _, wr := range writers {
		for _, s := range shapes {
			r := s.make()
			wantPass := true
			if s.pending {
				err := w.data.WithTenant(w.ctx, w.tenant, func(ctx context.Context, tx pgx.Tx) error {
					mayManual := wr.id != w.branch
					if err := review.Check(ctx, tx, w.tenant, r, wr.id, mayManual); err != nil {
						return err
					}
					return errRollback
				})
				wantPass = errors.Is(err, errRollback)
			}
			_, err := w.svc.Void(w.ctx, w.actor(wr.id), r, "the table")
			switch {
			case wantPass && err != nil:
				t.Errorf("%s, %s: %v, want it voided (the decision's gate lets it through)", wr.who, s.what, err)
			case !wantPass && !errors.Is(err, ErrNeedsDecision):
				t.Errorf("%s, %s: %v, want ErrNeedsDecision (the decision's gate refuses it)", wr.who, s.what, err)
			}
			// THE FOUR EYES' REFUSAL IS TRAILED (ADR 0037 §10 criterion 5): one own_entry row; any other refusal none.
			refused := w.trailOf(ActionRefused, r)
			if errors.Is(err, review.ErrFourEyes) {
				seenFourEyes = true
				if len(refused) != 1 || refused[0]["reason"] != "own_entry" {
					t.Errorf("%s, %s: the four eyes' refusal left %v, want one own_entry row", wr.who, s.what, refused)
				}
			} else if len(refused) != 0 {
				t.Errorf("%s, %s: %v left refusal rows %v", wr.who, s.what, err, refused)
			}
			if wantPass {
				seenPass = true
			} else {
				seenRefusal = true
				if n := w.voids(r); n != 0 {
					t.Errorf("%s, %s: the refused void wrote %d rows", wr.who, s.what, n)
				}
			}
			if wr.id == w.branch && s.what == "a pending manual flag head2 wrote" && wantPass {
				t.Errorf("PREMISE: the branch manager's decision of another's pending manual record was let through")
			}
		}
	}
	if !seenRefusal || !seenPass || !seenFourEyes {
		t.Errorf("anti-vacuity: refusals %v, passes %v, four eyes %v", seenRefusal, seenPass, seenFourEyes)
	}
}

var errRollback = errors.New("roll back")

// TestVoidDB_AVoidedFlagLeavesTheQueueAndTakesNoDecision (choices 5, 6): voiding a pending flag takes one off the
// badge's count and the record out of the queue list; a review of it is then ErrVoided and writes nothing.
func TestVoidDB_AVoidedFlagLeavesTheQueueAndTakesNoDecision(t *testing.T) {
	w := newVDWorld(t)
	p := w.person(w.a, uuid.Nil)
	r := w.record(rec{person: p, venue: w.a, verdict: "flag"})
	queue := func() (int32, bool) {
		var n int32
		var listed bool
		err := w.data.WithTenant(w.ctx, w.tenant, func(ctx context.Context, tx pgx.Tx) error {
			q := store.New(tx)
			var err error
			if n, err = q.CountPendingFlagged(ctx, store.CountPendingFlaggedParams{TenantID: w.tenant, ChannelClass: "both", ScopeAll: true, Cap: 100}); err != nil {
				return err
			}
			rows, err := q.ListFlaggedForReview(ctx, store.ListFlaggedForReviewParams{TenantID: w.tenant, ChannelClass: "both", ScopeAll: true, PageSize: 100})
			for _, row := range rows {
				listed = listed || row.ID == r
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return n, listed
	}
	before, listed := queue()
	if !listed {
		t.Fatalf("PREMISE: the pending flag is not in the queue (count %d)", before)
	}
	if _, err := w.svc.Void(w.ctx, w.actor(w.head), r, "voided"); err != nil {
		t.Fatal(err)
	}
	after, listed := queue()
	if after != before-1 || listed {
		t.Errorf("after the void: count %d (was %d), listed %v; want one fewer and not listed", after, before, listed)
	}
	err := w.rv.Record(w.ctx, review.Decision{TenantID: w.tenant, TransactionID: r, ReviewerID: w.head2, Outcome: review.Approved, MayDecideManual: true})
	if !errors.Is(err, review.ErrVoided) {
		t.Errorf("a review of the voided record: %v, want review.ErrVoided", err)
	}
	if n := w.count(`SELECT count(*) FROM transaction_reviews WHERE transaction_id = $1`, r); n != 0 {
		t.Errorf("%d reviews of the voided record", n)
	}
}

// TestVoidDB_TheSwitchOffVoidsNothing (FD-1): with the switch off the void is ErrNotAvailable and nothing is written --
// but a void that exists stays visible (M17-29 security review, MED; ADR 0053 §2.6): the docket's reader answers the
// line of the record voided while the switch was on, and none for the record the switch-off attempt left alone.
func TestVoidDB_TheSwitchOffVoidsNothing(t *testing.T) {
	w := newVDWorld(t)
	p := w.person(w.a, uuid.Nil)
	r1, r2 := w.record(rec{person: p, venue: w.a, verdict: "ok"}), w.record(rec{person: p, venue: w.a, verdict: "ok", at: time.Now().Add(-3 * time.Hour)})
	if _, err := w.svc.Void(w.ctx, w.actor(w.own), r1, "while on"); err != nil {
		t.Fatal(err)
	}
	if lines, err := w.svc.Voids(w.ctx, w.tenant, []uuid.UUID{r1, r2}); err != nil || len(lines) != 1 || lines[r1].Reason != "while on" {
		t.Fatalf("CONTROL: the lines while on: %v, %v", lines, err)
	}
	w.on = false
	if _, err := w.svc.Void(w.ctx, w.actor(w.own), r2, "while off"); !errors.Is(err, ErrNotAvailable) {
		t.Errorf("the void while off: %v, want ErrNotAvailable", err)
	}
	if n := w.voids(r2); n != 0 {
		t.Errorf("%d rows written while off", n)
	}
	if lines, err := w.svc.Voids(w.ctx, w.tenant, []uuid.UUID{r1, r2}); err != nil || len(lines) != 1 || lines[r1].Reason != "while on" {
		t.Errorf("the lines while off: %v, %v; want r1's void alone, still shown", lines, err)
	}
}

// TestVoidDB_AVoidAndADecisionOfOneRecordAreSerial (choice 4; the card's concurrency criterion): a void held inside
// its transaction (its decision key held) keeps a review of the same record waiting; once the void commits the review
// is ErrVoided and writes nothing -- the write skew (each judged on the other's absence) cannot happen. Then N rounds
// of a void and an approval of one pending flag started together: every round writes, and a review refused there is
// refused as voided (never a failure). An approval that commits first leaves an approved record, whose void is
// legitimate (choice 12: ActPunchVoid alone), so such a round writes both -- serially.
func TestVoidDB_AVoidAndADecisionOfOneRecordAreSerial(t *testing.T) {
	w := newVDWorld(t)
	p := w.person(w.a, uuid.Nil)
	r := w.record(rec{person: p, venue: w.a, verdict: "flag"})
	held, release := make(chan struct{}), make(chan struct{})
	w.svc.beforeInsert = func(context.Context) {
		close(held)
		<-release
	}
	voided := make(chan error, 1)
	go func() {
		_, err := w.svc.Void(w.ctx, w.actor(w.own), r, "first")
		voided <- err
	}()
	<-held
	w.svc.beforeInsert = nil
	reviewed := make(chan error, 1)
	go func() {
		reviewed <- w.rv.Record(w.ctx, review.Decision{TenantID: w.tenant, TransactionID: r, ReviewerID: w.head, Outcome: review.Approved, MayDecideManual: true})
	}()
	select {
	case err := <-reviewed:
		t.Fatalf("the review did not wait for the void's key: %v", err)
	case <-time.After(500 * time.Millisecond):
	}
	close(release)
	if err := <-voided; err != nil {
		t.Fatalf("the held void: %v", err)
	}
	if err := <-reviewed; !errors.Is(err, review.ErrVoided) {
		t.Errorf("the review after the void: %v, want review.ErrVoided", err)
	}

	const rounds = 12
	for i := 0; i < rounds; i++ {
		id := w.record(rec{person: p, venue: w.a, verdict: "flag", at: time.Now().Add(-time.Duration(3+i) * time.Hour)})
		var wg sync.WaitGroup
		var voidErr, reviewErr error
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, voidErr = w.svc.Void(w.ctx, w.actor(w.own), id, "race")
		}()
		go func() {
			defer wg.Done()
			reviewErr = w.rv.Record(w.ctx, review.Decision{TenantID: w.tenant, TransactionID: id, ReviewerID: w.head, Outcome: review.Approved, MayDecideManual: true})
		}()
		wg.Wait()
		if voidErr != nil {
			t.Errorf("round %d: the void: %v (an owner voids an approved record too)", i, voidErr)
		}
		if reviewErr != nil && !errors.Is(reviewErr, review.ErrVoided) {
			t.Errorf("round %d: the review: %v, want written or review.ErrVoided", i, reviewErr)
		}
		nr := w.count(`SELECT count(*) FROM transaction_reviews WHERE transaction_id = $1`, id)
		if w.voids(id) != 1 || (reviewErr == nil) != (nr == 1) {
			t.Errorf("round %d: %d voids, %d reviews (review error %v)", i, w.voids(id), nr, reviewErr)
		}
	}
}

// TestVoidDB_EveryPathTakesTheRecordsKey (choice 4): with the record's 'punch-decision:' key held by another
// transaction, a void and a review of the record both wait; released, both go on. CONTROL: a void of another record
// does not wait.
func TestVoidDB_EveryPathTakesTheRecordsKey(t *testing.T) {
	w := newVDWorld(t)
	p := w.person(w.a, uuid.Nil)
	r1 := w.record(rec{person: p, venue: w.a, verdict: "flag"})
	r2 := w.record(rec{person: p, venue: w.a, verdict: "ok", at: time.Now().Add(-5 * time.Hour)})
	other := w.record(rec{person: p, venue: w.a, verdict: "ok", at: time.Now().Add(-6 * time.Hour)})
	hold, err := w.owner.Begin(w.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hold.Rollback(w.ctx) }()
	for _, id := range []uuid.UUID{r1, r2} {
		if _, err := hold.Exec(w.ctx, `SELECT pg_advisory_xact_lock(hashtextextended('punch-decision:' || $1::uuid::text || ':' || $2::uuid::text, 0))`, w.tenant, id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := w.svc.Void(w.ctx, w.actor(w.own), other, "CONTROL"); err != nil {
		t.Fatalf("CONTROL: another record's void: %v", err)
	}
	reviewed, voided := make(chan error, 1), make(chan error, 1)
	go func() {
		reviewed <- w.rv.Record(w.ctx, review.Decision{TenantID: w.tenant, TransactionID: r1, ReviewerID: w.head, Outcome: review.Rejected, MayDecideManual: true})
	}()
	go func() {
		_, err := w.svc.Void(w.ctx, w.actor(w.own), r2, "waits")
		voided <- err
	}()
	select {
	case err := <-reviewed:
		t.Fatalf("the review did not wait for the record's key: %v", err)
	case err := <-voided:
		t.Fatalf("the void did not wait for the record's key: %v", err)
	case <-time.After(500 * time.Millisecond):
	}
	if err := hold.Rollback(w.ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-reviewed; err != nil {
		t.Errorf("the review after the key: %v", err)
	}
	if err := <-voided; err != nil {
		t.Errorf("the void after the key: %v", err)
	}
}
