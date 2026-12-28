package claim

import (
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/void"
)

// TestDecideDB_AVoidedAnchorTakesOnlyReject (M17-29 choice 5): the record a claim answers was voided -- its void
// written straight as the owner (00147's belt reads the writer's membership; the owner's session is not asked for the
// actor) -- so an approval is refused with ErrAnchorVoided and writes nothing, and the rejection is written.
// CONTROL: before the void the same claim's approval would be read as approvable (Inspect's state is pending).
func TestDecideDB_AVoidedAnchorTakesOnlyReject(t *testing.T) {
	w := newWorld(t)
	in := w.tapAt("in", w.at(0, 9, 0), w.home)
	c := w.mustSubmit(in, KindOut, w.at(0, 17, 0))
	if got, err := w.svc.Inspect(w.ctx, w.tenant, c.ID, nil); err != nil || got.State != StatePending {
		t.Fatalf("PREMISE: the claim before the void: %+v, %v (want pending)", got, err)
	}
	w.exec(`INSERT INTO transaction_voids (tenant_id, transaction_id, reason, voided_by) VALUES ($1, $2, 'a test void', $3)`,
		w.tenant, in, w.admin)
	if _, err := w.decide(c.ID, Approved, nil, false); !errors.Is(err, ErrAnchorVoided) {
		t.Fatalf("approving a voided anchor's claim: %v, want ErrAnchorVoided", err)
	}
	if m, d := w.manualRows(), w.decisions(); m != 0 || d != 0 {
		t.Errorf("the refused approval wrote %d records and %d decisions", m, d)
	}
	if _, err := w.decide(c.ID, Rejected, nil, false); err != nil {
		t.Fatalf("rejecting a voided anchor's claim: %v, want it written", err)
	}
	if d := w.decisions(); d != 1 {
		t.Errorf("%d decisions after the rejection, want 1", d)
	}
}

// TestDecideDB_AnApprovalTakesItsAnchorsDecisionKey (M17-29 choices 4 and 5; third eye): an approval takes the
// anchor's 'punch-decision:' key before the person's lock -- the key a void of the anchor takes -- so with the key held
// elsewhere the approval does not return within 500 ms, and returns, written, once it is released. CONTROL: a rejection
// answers no record and takes no key -- it returns while another anchor's key is held.
func TestDecideDB_AnApprovalTakesItsAnchorsDecisionKey(t *testing.T) {
	w := newWorld(t)
	a := w.tapAt("in", w.at(0, 9, 0), w.home)
	b := w.tapAt("in", w.at(1, 9, 0), w.home)
	ca := w.mustSubmit(a, KindOut, w.at(0, 17, 0))
	cb := w.mustSubmit(b, KindOut, w.at(1, 17, 0))

	hold := func(anchor [16]byte) func() {
		t.Helper()
		tx, err := w.owner.Begin(w.ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(w.ctx, `SELECT pg_advisory_xact_lock(hashtextextended('punch-decision:' || $1::uuid::text || ':' || $2::uuid::text, 0))`,
			w.tenant, anchor); err != nil {
			t.Fatal(err)
		}
		return func() {
			if err := tx.Commit(w.ctx); err != nil {
				t.Fatal(err)
			}
		}
	}

	release := hold(a)
	done := make(chan error, 1)
	go func() {
		_, err := w.decide(ca.ID, Approved, nil, false)
		done <- err
	}()
	select {
	case err := <-done:
		release()
		t.Fatalf("the approval returned (%v) while its anchor's key was held", err)
	case <-time.After(500 * time.Millisecond):
	}
	release()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("the approval after the key's release: %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the approval did not return after the key's release")
	}

	release = hold(b)
	done = make(chan error, 1)
	go func() {
		_, err := w.decide(cb.ID, Rejected, nil, false)
		done <- err
	}()
	select {
	case err := <-done:
		release()
		if err != nil {
			t.Fatalf("CONTROL: the rejection: %v", err)
		}
	case <-time.After(10 * time.Second):
		release()
		t.Fatal("CONTROL: the rejection waited on the anchor's key")
	}
	if m, d := w.manualRows(), w.decisions(); m != 1 || d != 2 {
		t.Errorf("%d records and %d decisions, want the approval's one record and two decisions", m, d)
	}
}

// TestDecideDB_AnApprovalAndAVoidOfItsAnchorAreSerial ("onay ile iptal aynı çapada yarışınca biri yazılır", M17-31's
// D tests; M17-29 choice 4): a claim's approval and a void of its anchor are serial under the anchor's 'punch-decision:'
// key, and an approval never writes on a voided anchor. The void is always written -- an approved claim's anchor stays
// voidable on ActPunchVoid alone (choice 12, as TestVoidDB_AVoidAndADecisionOfOneRecordAreSerial measures for a flag).
//
// THE SERIAL WITNESS is the writing transaction's id (xmin): both paths assign it at their first write, which comes
// after the key (void: Mark, the key, the INSERT; approval: Hold, the key, the person's lock, the writes). created_at
// cannot be it: both columns default to now(), the transaction's START, so a void that began first and waited would
// carry the earlier time.
//
//  1. A held void (the key taken and the void row written, not committed): the approval waits for it, then is
//     ErrAnchorVoided and writes nothing. Without the key the approval would not wait; without the void read it would
//     write -- each mutation is red here, deterministically.
//  2. Forced order, approval then void: both are written, the decision's xmin before the void's.
//  3. Forced order, void then approval: ErrAnchorVoided, nothing written.
//  4. N rounds started together (CI runs -race): each is one of the two branches, and in a written approval's round
//     its xmin precedes the void's.
func TestDecideDB_AnApprovalAndAVoidOfItsAnchorAreSerial(t *testing.T) {
	w := newWorld(t)
	voids, err := void.New(w.data, w.trail, func(id uuid.UUID) bool { return id == w.tenant }, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	day := 0
	scene := func() (uuid.UUID, Submitted) {
		in := w.tapAt("in", w.at(day, 9, 0), w.home)
		c := w.mustSubmit(in, KindOut, w.at(day, 17, 0))
		day++
		return in, c
	}
	xmin := func(sql string, args ...any) int64 {
		t.Helper()
		var x int64
		if err := w.owner.QueryRow(w.ctx, sql, args...).Scan(&x); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		return x
	}
	// order checks a written approval's round: the decision's transaction wrote before the void's.
	order := func(what string, claim, anchor uuid.UUID) {
		t.Helper()
		dx := xmin(`SELECT xmin::text::bigint FROM punch_claim_decisions WHERE tenant_id = $1 AND claim_id = $2`, w.tenant, claim)
		vx := xmin(`SELECT xmin::text::bigint FROM transaction_voids WHERE tenant_id = $1 AND transaction_id = $2`, w.tenant, anchor)
		if dx >= vx {
			t.Errorf("%s: the approval wrote (xid %d) after the void had begun writing (xid %d): not serial under the key", what, dx, vx)
		}
	}
	// branch reads what a round left: "approved" (1 record, 1 decision), "refused" (ErrAnchorVoided, nothing), or fails.
	branch := func(what string, decideErr error, manualBefore, decisionsBefore int) string {
		t.Helper()
		manual, decisions := w.manualRows()-manualBefore, w.decisions()-decisionsBefore
		switch {
		case decideErr == nil:
			if manual != 1 || decisions != 1 {
				t.Errorf("%s: the written approval left %d records and %d decisions, want 1 and 1", what, manual, decisions)
			}
			return "approved"
		case errors.Is(decideErr, ErrAnchorVoided):
			if manual != 0 || decisions != 0 {
				t.Errorf("%s: the refused approval wrote %d records and %d decisions", what, manual, decisions)
			}
			return "refused"
		default:
			t.Errorf("%s: the approval: %v, want it written or ErrAnchorVoided", what, decideErr)
			return ""
		}
	}
	voidOf := func(what string, anchor uuid.UUID, err error) {
		t.Helper()
		if err != nil {
			t.Errorf("%s: the void: %v, want it written (an approved claim's anchor is voidable too)", what, err)
		}
		if n := w.count(`SELECT count(*) FROM transaction_voids WHERE tenant_id = $1 AND transaction_id = $2`, w.tenant, anchor); n != 1 {
			t.Errorf("%s: %d voids of the anchor, want 1", what, n)
		}
	}

	// (1) The held void.
	in, c := scene()
	manualBefore, decisionsBefore := w.manualRows(), w.decisions()
	hold, err := w.owner.Begin(w.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hold.Rollback(w.ctx) }()
	if _, err := hold.Exec(w.ctx, `SELECT pg_advisory_xact_lock(hashtextextended('punch-decision:' || $1::uuid::text || ':' || $2::uuid::text, 0))`, w.tenant, in); err != nil {
		t.Fatal(err)
	}
	if _, err := hold.Exec(w.ctx, `INSERT INTO transaction_voids (tenant_id, transaction_id, reason, voided_by) VALUES ($1, $2, 'held', $3)`, w.tenant, in, w.admin); err != nil {
		t.Fatalf("PREMISE: the held void's row: %v", err)
	}
	decided := make(chan error, 1)
	go func() {
		_, err := w.decide(c.ID, Approved, nil, false)
		decided <- err
	}()
	select {
	case err := <-decided:
		t.Fatalf("(1) the approval did not wait for the held void's key: %v", err)
	case <-time.After(500 * time.Millisecond):
	}
	if err := hold.Commit(w.ctx); err != nil {
		t.Fatal(err)
	}
	if got := branch("(1) after the held void", <-decided, manualBefore, decisionsBefore); got != "refused" {
		t.Errorf("(1) the approval after the held void is %q, want refused", got)
	}

	// (2) Approval, then void.
	in, c = scene()
	manualBefore, decisionsBefore = w.manualRows(), w.decisions()
	_, decideErr := w.decide(c.ID, Approved, nil, false)
	if got := branch("(2) approval first", decideErr, manualBefore, decisionsBefore); got != "approved" {
		t.Fatalf("(2) the approval before any void is %q, want approved", got)
	}
	_, voidErr := voids.Void(w.ctx, wlActor{w.tenant, w.admin}, in, "after the approval")
	voidOf("(2) approval first", in, voidErr)
	order("(2) approval first", c.ID, in)

	// (3) Void, then approval.
	in, c = scene()
	_, voidErr = voids.Void(w.ctx, wlActor{w.tenant, w.admin}, in, "before the approval")
	voidOf("(3) void first", in, voidErr)
	manualBefore, decisionsBefore = w.manualRows(), w.decisions()
	_, decideErr = w.decide(c.ID, Approved, nil, false)
	if got := branch("(3) void first", decideErr, manualBefore, decisionsBefore); got != "refused" {
		t.Errorf("(3) the approval after the void is %q, want refused", got)
	}

	// (4) Started together.
	const rounds = 6
	seen := map[string]int{}
	for i := 0; i < rounds; i++ {
		in, c := scene()
		manualBefore, decisionsBefore := w.manualRows(), w.decisions()
		var wg sync.WaitGroup
		var voidErr, decideErr error
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, voidErr = voids.Void(w.ctx, wlActor{w.tenant, w.admin}, in, "race")
		}()
		go func() {
			defer wg.Done()
			_, decideErr = w.decide(c.ID, Approved, nil, false)
		}()
		wg.Wait()
		what := fmt.Sprintf("(4) round %d", i)
		voidOf(what, in, voidErr)
		b := branch(what, decideErr, manualBefore, decisionsBefore)
		if b == "approved" {
			order(what, c.ID, in)
		}
		seen[b]++
	}
	if seen["approved"] == rounds || seen["refused"] == rounds {
		t.Logf("NOTE: all %d racing rounds fell in one branch (%v); (2) and (3) force both, (1) the wait", rounds, seen)
	} else {
		t.Logf("%d racing rounds: %v", rounds, seen)
	}
}

// voidAnchor voids a record straight as the owner (TestDecideDB_AVoidedAnchorTakesOnlyReject's way).
func (w *world) voidAnchor(id uuid.UUID) {
	w.t.Helper()
	w.exec(`INSERT INTO transaction_voids (tenant_id, transaction_id, reason, voided_by) VALUES ($1, $2, 'a test void', $3)`,
		w.tenant, id, w.admin)
}

// TestOpenDB_AVoidedCheckInOpensNoCard (M17-52, Q109 (a); third eye): the claim's chain does not carry a voided record,
// so a check-in left open for 18 h is listed (CONTROL) and, once voided, is listed no more -- the app's "Missing times"
// asks the person about a record that no longer counts.
func TestOpenDB_AVoidedCheckInOpensNoCard(t *testing.T) {
	w := newWorld(t)
	in := w.tapAt("in", w.at(1, 9, 0), w.home)
	w.svc.now = func() time.Time { return w.at(2, 3, 1) }
	cards, err := w.svc.Open(w.ctx, w.tenant, w.who)
	if err != nil || len(cards) != 1 || cards[0].AnchorID != in {
		t.Fatalf("PREMISE: before the void %+v, %v; want the check-in as one card", cards, err)
	}
	w.voidAnchor(in)
	if cards, err := w.svc.Open(w.ctx, w.tenant, w.who); err != nil || len(cards) != 0 {
		t.Errorf("after the void %+v, %v; want no card", cards, err)
	}
}

// TestOfferDB_AVoidedCheckInOffersNoCard: the result screen's card on the tap that left yesterday's check-in open
// (CONTROL) is not offered once that check-in is voided.
func TestOfferDB_AVoidedCheckInOffersNoCard(t *testing.T) {
	w := newWorld(t)
	a := w.tapAt("in", w.at(0, 9, 12), w.home)
	t1 := w.tapAt("in", w.at(1, 9, 0), w.home)
	if card, err := w.svc.Offer(w.ctx, w.tenant, w.who, t1); err != nil || card == nil || card.AnchorID != a {
		t.Fatalf("PREMISE: before the void %+v, %v; want a card on Monday's check-in", card, err)
	}
	w.voidAnchor(a)
	if card, err := w.svc.Offer(w.ctx, w.tenant, w.who, t1); err != nil || card != nil {
		t.Errorf("after the void %+v, %v; want no card", card, err)
	}
}

// TestInspectDB_APendingClaimOnAVoidedAnchorNoLongerApplies pins the queue focus's change (M17-52; third eye NOT-2):
// a claim sent before its anchor was voided reads StateResolved ("no longer applies") -- the chain no longer carries
// the anchor -- while its approval is still refused by name (TestDecideDB_AVoidedAnchorTakesOnlyReject).
func TestInspectDB_APendingClaimOnAVoidedAnchorNoLongerApplies(t *testing.T) {
	w := newWorld(t)
	in := w.tapAt("in", w.at(0, 9, 0), w.home)
	c := w.mustSubmit(in, KindOut, w.at(0, 17, 0))
	if got, err := w.svc.Inspect(w.ctx, w.tenant, c.ID, nil); err != nil || got.State != StatePending {
		t.Fatalf("PREMISE: before the void %+v, %v; want pending", got, err)
	}
	w.voidAnchor(in)
	if got, err := w.svc.Inspect(w.ctx, w.tenant, c.ID, nil); err != nil || got.State != StateResolved {
		t.Errorf("after the void %+v, %v; want resolved", got, err)
	}
	if _, err := w.decide(c.ID, Approved, nil, false); !errors.Is(err, ErrAnchorVoided) {
		t.Errorf("approving: %v, want ErrAnchorVoided", err)
	}
}
