package claim

import (
	"errors"
	"testing"

	"github.com/google/uuid"
)

// parityOn turns the claim's switch on for this world's tenant only; the returned func flips it.
func (w *world) parityOn() func(bool) {
	on := true
	tenant := w.tenant
	w.svc.UseParity(func(id uuid.UUID) bool { return on && id == tenant })
	return func(v bool) { on = v }
}

// TestParityClaimDB_TheFourEntriesFollowTheParityDay (M17-33, choice 1): one fixture where the chain and the parity
// disagree -- Monday 09:00 in and 09:03 out. The chain closes the pair; parity's repeat filter drops the 09:03
// check-out, so Monday is an odd day whose open punch is the check-in. With the switch off Offer, Open and Submit
// see nothing (the identity criterion); with it on each of the three asks the checkout claim, and the approval's
// 17:00 makes the day even -- Open has nothing more to ask.
func TestParityClaimDB_TheFourEntriesFollowTheParityDay(t *testing.T) {
	w := newWorld(t)
	set := w.parityOn()
	a := w.tapAt("in", w.at(0, 9, 0), w.home)
	w.tapAt("out", w.at(0, 9, 3), w.home)
	t1 := w.tapAt("in", w.at(1, 9, 0), w.home)
	w.tapAt("out", w.at(1, 17, 0), w.home) // Tuesday is even on both paths: it asks nothing of Open

	set(false)
	if card, err := w.svc.Offer(w.ctx, w.tenant, w.who, t1); err != nil || card != nil {
		t.Errorf("switch off: Offer(T1) = %+v, %v; want none (the chain closed Monday)", card, err)
	}
	if cards, err := w.svc.Open(w.ctx, w.tenant, w.who); err != nil || len(cards) != 0 {
		t.Errorf("switch off: Open = %+v, %v; want none", cards, err)
	}
	if _, err := w.submit(a, KindOut, w.at(0, 17, 0)); !errors.Is(err, ErrResolved) {
		t.Errorf("switch off: Submit = %v, want ErrResolved", err)
	}
	if n := w.claims(); n != 0 {
		t.Fatalf("switch off wrote %d claims", n)
	}

	set(true)
	card, err := w.svc.Offer(w.ctx, w.tenant, w.who, t1)
	if err != nil || card == nil || card.AnchorID != a || card.Kind != KindOut {
		t.Fatalf("switch on: Offer(T1) = %+v, %v; want Monday's checkout claim", card, err)
	}
	cards, err := w.svc.Open(w.ctx, w.tenant, w.who)
	if err != nil || len(cards) != 1 || cards[0].AnchorID != a {
		t.Fatalf("switch on: Open = %+v, %v; want Monday's check-in", cards, err)
	}
	c := w.mustSubmit(a, KindOut, w.at(0, 17, 0))
	if _, err := w.decide(c.ID, Approved, nil, true); err != nil {
		t.Fatalf("approve: %v", err)
	}
	if m, d := w.manualRows(), w.decisions(); m != 1 || d != 1 {
		t.Errorf("%d manual records and %d decisions, want 1 and 1", m, d)
	}
	if cards, err := w.svc.Open(w.ctx, w.tenant, w.who); err != nil || len(cards) != 0 {
		t.Errorf("after the approval: Open = %+v, %v; want none (Monday is even)", cards, err)
	}
}

// TestParityClaimDB_APathChangeIsResolvedAndWritesNothing: a claim sent under parity and decided after the tenant left
// the switch list is judged by the chain, which sees Monday closed -- the approval is ErrResolved and writes no
// record; Reject still decides.
func TestParityClaimDB_APathChangeIsResolvedAndWritesNothing(t *testing.T) {
	w := newWorld(t)
	set := w.parityOn()
	a := w.tapAt("in", w.at(0, 9, 0), w.home)
	w.tapAt("out", w.at(0, 9, 3), w.home)
	c := w.mustSubmit(a, KindOut, w.at(0, 17, 0))
	set(false)
	if _, err := w.decide(c.ID, Approved, nil, true); !errors.Is(err, ErrResolved) {
		t.Fatalf("approve after the switch went off: %v, want ErrResolved", err)
	}
	if m := w.manualRows(); m != 0 {
		t.Errorf("%d manual records, want none", m)
	}
	if _, err := w.decide(c.ID, Rejected, nil, false); err != nil {
		t.Fatalf("reject: %v", err)
	}
}

// TestParityClaimDB_TheWindowIsTheParityDays (choice 4): the checkout claim's window starts past the repeat filter and
// ends before the business day does; both ends refuse and write nothing, the inside writes.
func TestParityClaimDB_TheWindowIsTheParityDays(t *testing.T) {
	w := newWorld(t)
	w.parityOn()
	a := w.tapAt("in", w.at(0, 9, 0), w.home)
	for _, c := range []struct {
		name string
		d    int
		hh   int
		mm   int
	}{{"inside the repeat filter", 0, 9, 4}, {"at the next business day's start", 1, 5, 0}} {
		if _, err := w.submit(a, KindOut, w.at(c.d, c.hh, c.mm)); !errors.Is(err, ErrOutsideWindow) {
			t.Errorf("%s: %v, want ErrOutsideWindow", c.name, err)
		}
	}
	if n := w.claims(); n != 0 {
		t.Fatalf("the refusals wrote %d claims", n)
	}
	w.mustSubmit(a, KindOut, w.at(0, 9, 5))
}
