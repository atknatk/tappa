package claim

import (
	"errors"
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
// D tests; M17-29 choice 4): N rounds of a claim's approval and a void of its anchor, started together. The void is
// always written -- an approved claim's anchor stays voidable on ActPunchVoid alone (choice 12, as
// TestVoidDB_AVoidAndADecisionOfOneRecordAreSerial measures for a flag) --, and the approval is either written whole
// (its manual record and its decision) or refused as ErrAnchorVoided with nothing written: it is never judged against
// a voided anchor, so the write skew cannot happen. CI runs it under -race.
func TestDecideDB_AnApprovalAndAVoidOfItsAnchorAreSerial(t *testing.T) {
	w := newWorld(t)
	voids, err := void.New(w.data, w.trail, func(id uuid.UUID) bool { return id == w.tenant }, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	const rounds = 6
	written, refused := 0, 0
	for d := 0; d < rounds; d++ {
		in := w.tapAt("in", w.at(d, 9, 0), w.home)
		c := w.mustSubmit(in, KindOut, w.at(d, 17, 0))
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
		if voidErr != nil {
			t.Errorf("round %d: the void: %v, want it written (an approved claim's anchor is voidable too)", d, voidErr)
		}
		if n := w.count(`SELECT count(*) FROM transaction_voids WHERE tenant_id = $1 AND transaction_id = $2`, w.tenant, in); n != 1 {
			t.Errorf("round %d: %d voids of the anchor, want 1", d, n)
		}
		manual, decisions := w.manualRows()-manualBefore, w.decisions()-decisionsBefore
		switch {
		case decideErr == nil:
			written++
			if manual != 1 || decisions != 1 {
				t.Errorf("round %d: the written approval left %d records and %d decisions, want 1 and 1", d, manual, decisions)
			}
		case errors.Is(decideErr, ErrAnchorVoided):
			refused++
			if manual != 0 || decisions != 0 {
				t.Errorf("round %d: the refused approval wrote %d records and %d decisions", d, manual, decisions)
			}
		default:
			t.Errorf("round %d: the approval: %v, want it written or ErrAnchorVoided", d, decideErr)
		}
	}
	t.Logf("%d rounds: %d approvals committed before the void, %d refused after it", rounds, written, refused)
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
