package ledger

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/store"
)

// M17-53's DB tests (docs/plan/m17-ik.md M17-53 acceptance 2-6). They stand on the holding world (hWorld: KF and KM,
// peers in H, each with a venue, a plaque, three employees and an owner) and write rows as the owner, in the row's
// tenant's context, the way the four manual writers leave them: InsertManualTransaction (the profile venue) and
// InsertManualTransactionAtVenue (a chosen own venue) leave the same columns, InsertManualTransactionAtAnchor the anchor's
// venue under a claim's decision, InsertManualSiteTransaction a peer's venue with location_id NULL (hWorld.row). M17-46's
// switch is a test double (mrSwitch) where a test chooses the opening instant; the shipped switch, tenant.FeedCorrections
// over 00166's feed_corrections_from, is TestManualRecordsDB_TheOperatorsSwitch's.

// mrSwitch is a CorrectionsSwitch with a fixed answer.
type mrSwitch struct {
	from time.Time
	open bool
}

func (s mrSwitch) OpenedFrom(context.Context, pgx.Tx, uuid.UUID) (time.Time, bool, error) {
	return s.from, s.open, nil
}

// mrDay is the fixture day (a Wednesday in a past, unlocked week; Malta).
const mrDay = "2026-09-09"

// mrClock is the database's clock -- what created_at is measured against.
func (w *hWorld) mrClock() time.Time {
	w.t.Helper()
	var at time.Time
	if err := w.owner.QueryRow(w.ctx, `SELECT clock_timestamp()`).Scan(&at); err != nil {
		w.t.Fatal(err)
	}
	return at
}

// mrInsert runs one INSERT ... RETURNING id as the owner in tenant's context.
func (w *hWorld) mrInsert(tenant uuid.UUID, sql string, args ...any) uuid.UUID {
	w.t.Helper()
	tx, err := w.owner.Begin(w.ctx)
	if err != nil {
		w.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := tx.Exec(w.ctx, `SELECT set_config('app.tenant_id', $1, true)`, tenant.String()); err != nil {
		w.t.Fatal(err)
	}
	var id uuid.UUID
	if err := tx.QueryRow(w.ctx, sql, args...).Scan(&id); err != nil {
		w.t.Fatalf("%s: %v", sql, err)
	}
	if err := tx.Commit(w.ctx); err != nil {
		w.t.Fatal(err)
	}
	return id
}

// mrManual is a manual record at the employer's own venue, written by its owner.
func (w *hWorld) mrManual(tenant, employee uuid.UUID, at time.Time, kind, verdict string) uuid.UUID {
	return w.mrInsert(tenant, `
		INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type, queued, entered_by, practice)
		VALUES ($1, $2, $3, $4, $5, 'manual', $6, $5 = 'flag', $7, false) RETURNING id`,
		tenant, employee, w.venue[tenant], at, verdict, kind, w.admin[tenant])
}

// mrReviewer is a second owner of tenant: a manual flag's review is four-eyed (00134), so its writer cannot decide it.
func (w *hWorld) mrReviewer(tenant uuid.UUID) uuid.UUID { return w.newAdmin(tenant) }

func (w *hWorld) mrReview(tenant, record, reviewer uuid.UUID, outcome string) {
	w.mrInsert(tenant, `INSERT INTO transaction_reviews (tenant_id, transaction_id, reviewer_id, outcome) VALUES ($1, $2, $3, $4) RETURNING id`,
		tenant, record, reviewer, outcome)
}

func (w *hWorld) mrVoid(tenant, record uuid.UUID) {
	w.mrInsert(tenant, `INSERT INTO transaction_voids (tenant_id, transaction_id, reason, voided_by) VALUES ($1, $2, 'fixture void', $3) RETURNING id`,
		tenant, record, w.admin[tenant])
}

// mrClaimed writes an open check-in (a flagged tap with a business day), the employee's claim for its check-out and the
// claim's approval -- the manual record InsertManualTransactionAtAnchor leaves, at the anchor's venue, entered by the
// decider at the approved moment. It returns the approving record.
func (w *hWorld) mrClaimed(tenant, employee uuid.UUID, in, out time.Time) uuid.UUID {
	w.t.Helper()
	anchor := w.mrInsert(tenant, `
		INSERT INTO transactions (tenant_id, employee_id, location_id, tag_uid, ctr, sun_valid, occurred_at, verdict, channel, type, queued,
		                          business_day_start, practice)
		VALUES ($1, $2, $3, $4, 1001, true, $5, 'flag', 'nfc', 'in', true, $6, false) RETURNING id`,
		tenant, employee, w.venue[tenant], w.plaque[tenant], in, in.Add(-4*time.Hour))
	claim := w.mrInsert(tenant, `
		INSERT INTO punch_claims (tenant_id, employee_id, anchor_transaction_id, kind, claimed_at) VALUES ($1, $2, $3, 'out', $4) RETURNING id`,
		tenant, employee, anchor, out)
	record := w.mrManual(tenant, employee, out, "out", "ok")
	w.mrInsert(tenant, `
		INSERT INTO punch_claim_decisions (tenant_id, claim_id, outcome, decided_by, approved_at, transaction_id)
		VALUES ($1, $2, 'approved', $3, $4, $5) RETURNING id`,
		tenant, claim, w.admin[tenant], out, record)
	return record
}

// mrRead reads one page of KF's day with the switch open from the given instant.
func (w *hWorld) mrRead(tenant uuid.UUID, from, to string, sw CorrectionsSwitch, ownOnly bool, limit int, after *ManualRecordsCursor) (ManualRecordsPage, error) {
	w.t.Helper()
	w.r.UseCorrectionsSwitch(sw)
	return w.r.ManualRecords(w.ctx, tenant, ManualRecordsQuery{
		From: mrDate(w.t, from), To: mrDate(w.t, to), After: after, Limit: limit, OwnOnly: ownOnly, Bound: 10 * time.Second})
}

func mrDate(t *testing.T, s string) Date {
	t.Helper()
	at, err := time.Parse("2006-01-02", s)
	if err != nil {
		t.Fatal(err)
	}
	return Date{Year: at.Year(), Month: at.Month(), Day: at.Day()}
}

func mrByID(p ManualRecordsPage) map[uuid.UUID]ManualRecord {
	m := make(map[uuid.UUID]ManualRecord, len(p.Records))
	for _, r := range p.Records {
		m[r.ID] = r
	}
	return m
}

// TestManualRecordsDB_EveryWriterAndEveryStatus is M17-53 acceptance 2: a record of each writer's shape is listed, the
// four statuses are told apart (counted two ways), voided stands over a decision, and fromClaim is true on the claim's
// approval alone. A peer venue's record is named by holding_site_locations with no company (acceptance 4).
func TestManualRecordsDB_EveryWriterAndEveryStatus(t *testing.T) {
	w := newHWorld(t)
	opened := w.mrClock()
	e := w.staff[w.kf]
	reviewer := w.mrReviewer(w.kf)

	ok := w.mrManual(w.kf, e[0], hLocal(t, mrDay, "09:00:00"), "in", "ok")
	awaiting := w.mrManual(w.kf, e[0], hLocal(t, mrDay, "17:00:00"), "out", "flag")
	approved := w.mrManual(w.kf, e[1], hLocal(t, mrDay, "09:05:00"), "in", "flag")
	w.mrReview(w.kf, approved, reviewer, "approved")
	rejected := w.mrManual(w.kf, e[1], hLocal(t, mrDay, "17:05:00"), "out", "flag")
	w.mrReview(w.kf, rejected, reviewer, "rejected")
	voided := w.mrManual(w.kf, e[2], hLocal(t, mrDay, "09:10:00"), "in", "flag")
	w.mrReview(w.kf, voided, reviewer, "approved")
	w.mrVoid(w.kf, voided)
	claimed := w.mrClaimed(w.kf, e[2], hLocal(t, mrDay, "10:00:00"), hLocal(t, mrDay, "18:00:00"))
	atPeer := w.row(hRow{employer: w.kf, site: w.km, employee: e[0], at: hLocal(t, mrDay, "20:00:00"), verdict: "ok", kind: "in", channel: "manual"})

	page, err := w.mrRead(w.kf, mrDay, mrDay, mrSwitch{from: opened, open: true}, false, 100, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := mrByID(page)
	want := map[uuid.UUID]ManualRecordStatus{ok: ManualCounted, awaiting: ManualAwaiting, approved: ManualCounted,
		rejected: ManualRejected, voided: ManualVoided, claimed: ManualCounted, atPeer: ManualCounted}
	if len(got) != len(want) {
		t.Fatalf("listed %d records; want %d (%v)", len(got), len(want), page.Records)
	}
	for id, status := range want {
		rec, listed := got[id]
		if !listed {
			t.Fatalf("record %v is not listed", id)
		}
		if rec.Status != status {
			t.Errorf("record %v status %q; want %q", id, rec.Status, status)
		}
		if rec.FromClaim != (id == claimed) {
			t.Errorf("record %v fromClaim %v", id, rec.FromClaim)
		}
	}
	peer := got[atPeer].Location
	if !peer.AtPeer || peer.ID == nil || *peer.ID != w.venue[w.km] || peer.Name == nil || *peer.Name != w.venueName[w.km] {
		t.Fatalf("the peer venue's record names %+v; want KM's venue %q", peer, w.venueName[w.km])
	}
	own := got[ok].Location
	if own.AtPeer || own.ID == nil || *own.ID != w.venue[w.kf] || own.Name == nil || *own.Name != w.venueName[w.kf] {
		t.Fatalf("the own record names %+v; want KF's venue", own)
	}
	if page.HasMore || page.Next != nil {
		t.Fatalf("one page held everything, yet hasMore %v next %v", page.HasMore, page.Next)
	}
}

// TestManualRecordsDB_OnlyThisBusinesssManualRecords is M17-53 acceptance 3: a tap row is not listed and another
// business's manual record is not listed; and RLS keeps the statement from seeing another business even when its own
// tenant predicate names it (§8: the statement is run in A's context with B's id). CONTROL: the same statement in B's
// context sees B's record.
func TestManualRecordsDB_OnlyThisBusinesssManualRecords(t *testing.T) {
	w := newHWorld(t)
	opened := w.mrClock()
	mine := w.mrManual(w.kf, w.staff[w.kf][0], hLocal(t, mrDay, "09:00:00"), "in", "ok")
	w.mrInsert(w.kf, `
		INSERT INTO transactions (tenant_id, employee_id, location_id, tag_uid, ctr, sun_valid, occurred_at, verdict, channel, type, queued, practice)
		VALUES ($1, $2, $3, $4, 1002, true, $5, 'flag', 'nfc', 'in', true, false) RETURNING id`,
		w.kf, w.staff[w.kf][1], w.venue[w.kf], w.plaque[w.kf], hLocal(t, mrDay, "09:30:00"))
	theirs := w.mrManual(w.km, w.staff[w.km][0], hLocal(t, mrDay, "09:00:00"), "in", "ok")
	// A practice row is in no count (ADR 0008); no manual writer produces one, but the read keeps one out (NOT practice).
	w.mrInsert(w.kf, `
		INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type, queued, entered_by, practice)
		VALUES ($1, $2, $3, $4, 'ok', 'manual', 'in', false, $5, true) RETURNING id`,
		w.kf, w.staff[w.kf][2], w.venue[w.kf], hLocal(t, mrDay, "10:00:00"), w.admin[w.kf])

	page, err := w.mrRead(w.kf, mrDay, mrDay, mrSwitch{from: opened, open: true}, false, 100, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := mrByID(page); len(got) != 1 || got[mine].ID != mine {
		t.Fatalf("KF's read lists %v; want its one manual record", page.Records)
	}

	period, err := RangeOf(mrDate(t, mrDay), mrDate(t, mrDay), mustMalta(t))
	if err != nil {
		t.Fatal(err)
	}
	params := store.ListManualRecordsPageParams{TenantID: w.km, FromTime: period.From, ToTime: period.To,
		AfterTime: period.From, AfterID: uuid.Nil, OpenedFrom: opened, PageSize: 100}
	count := func(in uuid.UUID) int {
		var n int
		if err := w.data.WithTenant(w.ctx, in, func(ctx context.Context, tx pgx.Tx) error {
			rows, err := store.New(tx).ListManualRecordsPage(ctx, params)
			n = len(rows)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := count(w.kf); n != 0 {
		t.Fatalf("in KF's context the statement saw %d of KM's records; RLS must hide them", n)
	}
	if n := count(w.km); n != 1 {
		t.Fatalf("CONTROL: in KM's context the statement saw %d records; want KM's one (%v)", n, theirs)
	}
}

// TestManualRecordsDB_OwnOnlyAndAnEndedMembership is M17-53 acceptance 4: an OAuth token's read (OwnOnly) does not list
// a record at a peer's venue; an API key's does, and once the membership has ended the record keeps its venue's id with
// no name or reference.
func TestManualRecordsDB_OwnOnlyAndAnEndedMembership(t *testing.T) {
	w := newHWorld(t)
	opened := w.mrClock()
	own := w.mrManual(w.kf, w.staff[w.kf][0], hLocal(t, mrDay, "09:00:00"), "in", "ok")
	atPeer := w.row(hRow{employer: w.kf, site: w.km, employee: w.staff[w.kf][1], at: hLocal(t, mrDay, "10:00:00"), verdict: "ok", kind: "in", channel: "manual"})
	sw := mrSwitch{from: opened, open: true}

	token, err := w.mrRead(w.kf, mrDay, mrDay, sw, true, 100, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := mrByID(token); len(got) != 1 || got[own].ID != own {
		t.Fatalf("the OAuth read lists %v; want the own record alone", token.Records)
	}

	w.exec(`UPDATE holding_members SET left_at = clock_timestamp() WHERE member_tenant_id = $1 AND left_at IS NULL`, w.km)
	key, err := w.mrRead(w.kf, mrDay, mrDay, sw, false, 100, nil)
	if err != nil {
		t.Fatal(err)
	}
	rec, listed := mrByID(key)[atPeer]
	if !listed {
		t.Fatalf("the API key's read lost the peer venue's record after the membership ended: %v", key.Records)
	}
	if l := rec.Location; !l.AtPeer || l.ID == nil || *l.ID != w.venue[w.km] || l.Name != nil || l.ExternalRef != nil {
		t.Fatalf("after the membership the record's location is %+v; want KM's venue id and no name", l)
	}
}

// TestManualRecordsDB_TheSwitch is M17-53 acceptance 5: a closed switch is ErrManualRecordsClosed, never an empty page;
// an open one lists only records written at or after its opening.
func TestManualRecordsDB_TheSwitch(t *testing.T) {
	w := newHWorld(t)
	before := w.mrManual(w.kf, w.staff[w.kf][0], hLocal(t, mrDay, "09:00:00"), "in", "ok")
	opened := w.mrClock()
	after := w.mrManual(w.kf, w.staff[w.kf][0], hLocal(t, mrDay, "08:00:00"), "in", "ok")

	if _, err := w.mrRead(w.kf, mrDay, mrDay, mrSwitch{open: false}, false, 100, nil); !errors.Is(err, ErrManualRecordsClosed) {
		t.Fatalf("closed switch: err = %v; want ErrManualRecordsClosed", err)
	}
	page, err := w.mrRead(w.kf, mrDay, mrDay, mrSwitch{from: opened, open: true}, false, 100, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := mrByID(page)
	if _, listed := got[before]; listed {
		t.Fatalf("a record written before the opening is listed (%v)", before)
	}
	if _, listed := got[after]; !listed || len(got) != 1 {
		t.Fatalf("the read lists %v; want the record written after the opening alone", page.Records)
	}
}

// TestManualRecordsDB_TheCalendarDayAndTheWalk is M17-53 acceptance 6's two named costs: a 02:00 manual check-out after
// the period's last day is in the next period's read, not this one's; and a record written behind the cursor during a
// walk is not in that walk, and is in the next read of the period.
func TestManualRecordsDB_TheCalendarDayAndTheWalk(t *testing.T) {
	w := newHWorld(t)
	opened := w.mrClock()
	sw := mrSwitch{from: opened, open: true}
	e := w.staff[w.kf][0]
	in := w.mrManual(w.kf, e, hLocal(t, mrDay, "18:00:00"), "in", "ok")
	out := w.mrManual(w.kf, e, hLocal(t, "2026-09-10", "02:00:00"), "out", "ok")

	this, err := w.mrRead(w.kf, mrDay, mrDay, sw, false, 100, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := mrByID(this); len(got) != 1 || got[in].ID != in {
		t.Fatalf("the day's read lists %v; want the 18:00 check-in alone", this.Records)
	}
	next, err := w.mrRead(w.kf, "2026-09-10", "2026-09-10", sw, false, 100, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, listed := mrByID(next)[out]; !listed {
		t.Fatalf("the next day's read lacks the 02:00 check-out: %v", next.Records)
	}

	late := w.mrManual(w.kf, w.staff[w.kf][1], hLocal(t, mrDay, "12:00:00"), "in", "ok")
	first, err := w.mrRead(w.kf, mrDay, mrDay, sw, false, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !first.HasMore || first.Next == nil || len(first.Records) != 1 || first.Records[0].ID != late {
		t.Fatalf("page one is %v (hasMore %v); want the 12:00 record and more to come", first.Records, first.HasMore)
	}
	behind := w.mrManual(w.kf, w.staff[w.kf][2], hLocal(t, mrDay, "11:00:00"), "in", "ok")
	second, err := w.mrRead(w.kf, mrDay, mrDay, sw, false, 100, first.Next)
	if err != nil {
		t.Fatal(err)
	}
	if got := mrByID(second); len(got) != 1 || got[in].ID != in || second.HasMore {
		t.Fatalf("page two is %v (hasMore %v); want exactly the 18:00 check-in, and the record written behind the cursor not in it",
			second.Records, second.HasMore)
	}
	again, err := w.mrRead(w.kf, mrDay, mrDay, sw, false, 100, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, listed := mrByID(again)[behind]; !listed {
		t.Fatalf("the period's next read lacks the record written behind the cursor")
	}
}

// TestManualRecordsDB_TiesAndTheFirstInstant is the cursor's own case (M17-53 choice 6; the security review's
// MEDIUM): records that share an instant -- a manager entering several people at 09:00:00 -- and a record at the
// period's first instant (local midnight) are each on exactly one page of a walk, whatever the page size. A cursor on
// occurred_at alone would drop the rest of a tie at a page edge and say there is no more.
func TestManualRecordsDB_TiesAndTheFirstInstant(t *testing.T) {
	w := newHWorld(t)
	opened := w.mrClock()
	sw := mrSwitch{from: opened, open: true}
	e := w.staff[w.kf]
	want := map[uuid.UUID]bool{
		w.mrManual(w.kf, e[0], hLocal(t, mrDay, "00:00:00"), "in", "ok"):  true,
		w.mrManual(w.kf, e[0], hLocal(t, mrDay, "09:00:00"), "out", "ok"): true,
		w.mrManual(w.kf, e[1], hLocal(t, mrDay, "09:00:00"), "in", "ok"):  true,
		w.mrManual(w.kf, e[2], hLocal(t, mrDay, "09:00:00"), "in", "ok"):  true,
	}
	for _, limit := range []int{1, 2, 3} {
		seen := map[uuid.UUID]int{}
		var after *ManualRecordsCursor
		for pages := 0; ; pages++ {
			if pages > len(want) {
				t.Fatalf("limit %d: the walk did not end", limit)
			}
			page, err := w.mrRead(w.kf, mrDay, mrDay, sw, false, limit, after)
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range page.Records {
				seen[r.ID]++
			}
			if !page.HasMore {
				break
			}
			after = page.Next
		}
		if len(seen) != len(want) {
			t.Fatalf("limit %d: the walk saw %d records; want %d", limit, len(seen), len(want))
		}
		for id, n := range seen {
			if !want[id] || n != 1 {
				t.Fatalf("limit %d: record %v seen %d times (wanted: %v)", limit, id, n, want[id])
			}
		}
	}
}

func mustMalta(t *testing.T) *time.Location {
	t.Helper()
	zone, err := time.LoadLocation("Europe/Malta")
	if err != nil {
		t.Fatal(err)
	}
	return zone
}

// TestManualRecordsDB_TheOperatorsSwitch is acceptance 5 through the shipped switch (tenant.FeedCorrections, 00166's
// feed_corrections_from as the operator's op_set_feed_corrections leaves it): an unmarked business is closed -- the read
// and the switch-only read both say so --, an opened one lists the records written from its opening on, and one business's
// context asking for another's switch is an error (no row: RLS), never "closed" and never "open".
func TestManualRecordsDB_TheOperatorsSwitch(t *testing.T) {
	w := newHWorld(t)
	before := w.mrManual(w.kf, w.staff[w.kf][0], hLocal(t, mrDay, "09:00:00"), "in", "ok")
	w.r.UseCorrectionsSwitch(tenant.FeedCorrections{})
	read := func() (ManualRecordsPage, error) {
		return w.r.ManualRecords(w.ctx, w.kf, ManualRecordsQuery{From: mrDate(t, mrDay), To: mrDate(t, mrDay), Limit: 100, Bound: 10 * time.Second})
	}
	if _, err := read(); !errors.Is(err, ErrManualRecordsClosed) {
		t.Fatalf("an unmarked business: err = %v; want ErrManualRecordsClosed", err)
	}
	if open, err := w.r.ManualRecordsOpen(w.ctx, w.kf, 10*time.Second); err != nil || open {
		t.Fatalf("an unmarked business's switch-only read: %v %v; want closed", open, err)
	}

	// The mark is undone when the test ends, in one statement and the switch first (CHECK
	// tenants_feed_corrections_need_rms), as the handler tests do. The world's KF is this test's own business, so
	// nothing later reads the mark; the cleanup keeps the database as the test found it.
	t.Cleanup(func() {
		if _, err := w.owner.Exec(context.Background(), `UPDATE tenants SET feed_corrections_from = NULL, rms_connected_at = NULL WHERE id = $1`, w.kf); err != nil {
			t.Errorf("clear KF's mark: %v", err)
		}
	})
	// The operator's mark, as op_set_rms_connected and op_set_feed_corrections leave it; RETURNING makes a write RLS
	// would have hidden fail here instead of reading as "closed" below.
	w.mrInsert(w.kf, `UPDATE tenants SET rms_connected_at = clock_timestamp(), feed_corrections_from = clock_timestamp()
		WHERE id = $1 RETURNING id`, w.kf)
	after := w.mrManual(w.kf, w.staff[w.kf][0], hLocal(t, mrDay, "17:00:00"), "out", "ok")
	page, err := read()
	if err != nil {
		t.Fatal(err)
	}
	got := mrByID(page)
	if _, listed := got[before]; listed || len(got) != 1 {
		t.Fatalf("the opened business lists %v; want the record written after the opening alone", page.Records)
	}
	if _, listed := got[after]; !listed {
		t.Fatalf("the record written after the opening is not listed: %v", page.Records)
	}
	if open, err := w.r.ManualRecordsOpen(w.ctx, w.kf, 10*time.Second); err != nil || !open {
		t.Fatalf("the opened business's switch-only read: %v %v; want open", open, err)
	}

	// RLS: KM's context with KF's id is no row -- an error. CONTROL: KF's own context answers its opening.
	err = w.data.WithTenant(w.ctx, w.km, func(ctx context.Context, tx pgx.Tx) error {
		_, _, err := tenant.FeedCorrections{}.OpenedFrom(ctx, tx, w.kf)
		return err
	})
	if !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("KM's context reading KF's switch: err = %v; want no row (RLS)", err)
	}
	err = w.data.WithTenant(w.ctx, w.kf, func(ctx context.Context, tx pgx.Tx) error {
		_, open, err := tenant.FeedCorrections{}.OpenedFrom(ctx, tx, w.kf)
		if err == nil && !open {
			err = errors.New("closed")
		}
		return err
	})
	if err != nil {
		t.Fatalf("CONTROL: KF's own switch: %v", err)
	}
}

// TestManualRecordsDB_ATruncatedPartnerVenuesAnswerFailsTheRead (batch 7's third eye, LOW): a page holding a partner
// venue's record names it through holding_site_locations; when that answer is truncated (more venues than one read
// takes -- db.ErrHoldingSiteLocationsTruncated, 20 000 venues no fixture reaches, so the reader's seam stands it in) the
// read is that error, never a page that skips the record or names it by id alone. CONTROL: the same page through the
// shipped holding read lists both records, the partner's named.
func TestManualRecordsDB_ATruncatedPartnerVenuesAnswerFailsTheRead(t *testing.T) {
	w := newHWorld(t)
	opened := w.mrClock()
	e := w.staff[w.kf]
	own := w.mrManual(w.kf, e[0], hLocal(t, mrDay, "09:00:00"), "in", "ok")
	atPeer := w.row(hRow{employer: w.kf, site: w.km, employee: e[0], at: hLocal(t, mrDay, "20:00:00"), verdict: "ok", kind: "in", channel: "manual"})
	sw := mrSwitch{from: opened, open: true}

	page, err := w.mrRead(w.kf, mrDay, mrDay, sw, false, 100, nil)
	if err != nil {
		t.Fatalf("CONTROL: %v", err)
	}
	got := mrByID(page)
	if _, listed := got[own]; !listed || len(got) != 2 {
		t.Fatalf("CONTROL: listed %v; want the own and the partner venue's record", page.Records)
	}
	if peer := got[atPeer].Location; !peer.AtPeer || peer.Name == nil {
		t.Fatalf("CONTROL: the partner venue's record names %+v; want KM's venue by name", peer)
	}

	calls := 0
	w.r.siteLocations = func(context.Context, pgx.Tx) (map[uuid.UUID]db.HoldingSiteLocation, error) {
		calls++
		return nil, db.ErrHoldingSiteLocationsTruncated
	}
	t.Cleanup(func() { w.r.siteLocations = nil })
	page, err = w.mrRead(w.kf, mrDay, mrDay, sw, false, 100, nil)
	if !errors.Is(err, db.ErrHoldingSiteLocationsTruncated) {
		t.Fatalf("a truncated partner venues answer: err = %v, page %v; want ErrHoldingSiteLocationsTruncated", err, page.Records)
	}
	if calls != 1 {
		t.Fatalf("the partner venues were read %d time(s); want 1", calls)
	}
	if len(page.Records) != 0 || page.HasMore || page.Next != nil {
		t.Fatalf("a failed read answered a page: %+v", page)
	}
}
