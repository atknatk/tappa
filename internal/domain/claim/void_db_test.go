package claim

import (
	"errors"
	"testing"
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
