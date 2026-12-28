package claim

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/domain/ledger"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/store"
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
//
// K4 is the chain's (choice 3): the repeat filter drops the 09:03 check-out from Monday's pairs, not from the claim's
// set, so it is T1 -- the first record after A -- and the card is offered on its screen. Tuesday's check-in is
// neither T1 nor an `out` of T1's day, so its screen asks nothing on either path. The clock is Wednesday noon: Open
// lists only OpenLookback, and newWorld's Monday lies weeks back -- without it every Open here would see nothing on
// either path, the switch-off one included.
func TestParityClaimDB_TheFourEntriesFollowTheParityDay(t *testing.T) {
	w := newWorld(t)
	w.svc.now = func() time.Time { return w.at(2, 12, 0) }
	set := w.parityOn()
	a := w.tapAt("in", w.at(0, 9, 0), w.home)
	t1 := w.tapAt("out", w.at(0, 9, 3), w.home)
	tue := w.tapAt("in", w.at(1, 9, 0), w.home)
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
	if card, err := w.svc.Offer(w.ctx, w.tenant, w.who, tue); err != nil || card != nil {
		t.Errorf("switch on: Offer(Tuesday's check-in) = %+v, %v; want none (K4: not a showing of Monday's claim)", card, err)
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
	if m, d := w.manualRows(), w.decisions(); m != 0 || d != 0 {
		t.Errorf("%d manual records and %d decisions, want none", m, d)
	}
	if _, err := w.decide(c.ID, Rejected, nil, false); err != nil {
		t.Fatalf("reject: %v", err)
	}
}

// TestParityClaimDB_APathChangeToParityIsResolvedAndWritesNothing (choice 6, chain -> parity): a claim sent on the
// chain -- Monday 09:00 in and 13:00 in, the chain's first check-in misses its checkout -- and decided after the
// tenant joined the switch list is judged by parity, which sees Monday even (two punches): the approval is
// ErrResolved and writes no record and no decision; Reject still decides.
func TestParityClaimDB_APathChangeToParityIsResolvedAndWritesNothing(t *testing.T) {
	w := newWorld(t)
	set := w.parityOn()
	set(false)
	a := w.tapAt("in", w.at(0, 9, 0), w.home)
	w.tapAt("in", w.at(0, 13, 0), w.home)
	c := w.mustSubmit(a, KindOut, w.at(0, 11, 0))
	set(true)
	if _, err := w.decide(c.ID, Approved, nil, true); !errors.Is(err, ErrResolved) {
		t.Fatalf("approve after the switch went on: %v, want ErrResolved", err)
	}
	if m, d := w.manualRows(), w.decisions(); m != 0 || d != 0 {
		t.Errorf("%d manual records and %d decisions, want none", m, d)
	}
	if _, err := w.decide(c.ID, Rejected, nil, false); err != nil {
		t.Fatalf("reject: %v", err)
	}
	if d := w.decisions(); d != 1 {
		t.Errorf("%d decisions after the rejection, want 1", d)
	}
}

// TestParityClaimDB_ACheckInStillOpenTodayTakesNoClaim (choice 4, Kabul: "açık gün bugünün iş günüyse kart yok"):
// Monday 09:00's lone check-in read at Monday 15:00 -- the window [09:05, 15:00] holds 14:00 -- is ErrStillOpen at
// Submit, writes no claim, and is not on Open's list. CONTROL: the same claim read at Tuesday 06:00, after Monday's
// business day, is listed and written: only the still-open rule stopped it.
func TestParityClaimDB_ACheckInStillOpenTodayTakesNoClaim(t *testing.T) {
	w := newWorld(t)
	w.parityOn()
	a := w.tapAt("in", w.at(0, 9, 0), w.home)
	w.svc.now = func() time.Time { return w.at(0, 15, 0) }
	if _, err := w.submit(a, KindOut, w.at(0, 14, 0)); !errors.Is(err, ErrStillOpen) {
		t.Errorf("Submit at Monday 15:00: %v, want ErrStillOpen", err)
	}
	if n := w.claims(); n != 0 {
		t.Fatalf("the refusal wrote %d claims", n)
	}
	if cards, err := w.svc.Open(w.ctx, w.tenant, w.who); err != nil || len(cards) != 0 {
		t.Errorf("Open at Monday 15:00 = %+v, %v; want none", cards, err)
	}
	w.svc.now = func() time.Time { return w.at(1, 6, 0) }
	if cards, err := w.svc.Open(w.ctx, w.tenant, w.who); err != nil || len(cards) != 1 || cards[0].AnchorID != a {
		t.Fatalf("CONTROL: Open at Tuesday 06:00 = %+v, %v; want Monday's check-in", cards, err)
	}
	w.mustSubmit(a, KindOut, w.at(0, 14, 0))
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

// TestParityClaimDB_TheClaimsDayIsTheReportsDay (M17-37 gate 8): the claim's parity day is the report's, day by day.
// The person's cutoff is the business's 05:00 until Wednesday and their own 10:00 from Thursday; the clock is Friday
// noon, so the cutoff resolved at now is 10:00. Monday 08:00's check-in is Monday's under the dated cutoff -- the
// report's (ledger.ParityCutoffs) -- and Sunday's under 10:00 applied to every day. The four entries must read Monday:
// Offer at Tuesday's check-in (K4's T1) and Open give a window ending at Tuesday 05:00, the report's end of that day; a
// 12:00 check-out submits and its approval writes the record. Tuesday is closed, so Open lists Monday alone.
//
// The cutoff change is a 'backfill' history row written by the owner: the resolver does not read the source, and the
// panel's writer (with its actor mark and week-lock belt) is M17-28's to test, not this.
func TestParityClaimDB_TheClaimsDayIsTheReportsDay(t *testing.T) {
	w := newWorld(t)
	w.svc.now = func() time.Time { return w.at(4, 12, 0) }
	w.parityOn()
	w.exec(`INSERT INTO employee_day_cutoff_history (tenant_id, employee_id, effective_from, day_cutoff, source)
	        VALUES ($1, $2, $3::date, '10:00'::time, 'backfill')`, w.tenant, w.who, w.at(3, 0, 0).Format(time.DateOnly))
	a := w.tapAt("in", w.at(0, 8, 0), w.home)
	t1 := w.tapAt("in", w.at(1, 12, 0), w.home)
	w.tapAt("out", w.at(1, 17, 0), w.home)

	var report workweek.BusinessDay
	err := w.data.WithTenant(w.ctx, w.tenant, func(ctx context.Context, tx pgx.Tx) error {
		days, err := ledger.ParityCutoffs(ctx, store.New(tx), w.tenant, []uuid.UUID{w.who},
			workweek.Range{From: workweek.DateIn(w.at(0, 0, 0), time.UTC), Through: workweek.DateIn(w.at(4, 0, 0), time.UTC)})
		if err != nil {
			return err
		}
		var ok bool
		if report, ok = workweek.BusinessDayAt(w.at(0, 8, 0), time.UTC, days[w.who]); !ok {
			t.Fatal("the report has no business day for Monday 08:00")
		}
		if now, ok := workweek.BusinessDayAt(w.at(4, 12, 0), time.UTC, days[w.who]); !ok || !now.Start.Equal(w.at(4, 10, 0)) {
			t.Fatalf("PREMISE: Friday's day starts at %v, want 10:00 (the cutoff resolved at now)", now.Start)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !report.Start.Equal(w.at(0, 5, 0)) || !report.End.Equal(w.at(1, 5, 0)) {
		t.Fatalf("PREMISE: the report's day of Monday 08:00 is %v .. %v, want Monday 05:00 .. Tuesday 05:00", report.Start, report.End)
	}

	card, err := w.svc.Offer(w.ctx, w.tenant, w.who, t1)
	if err != nil || card == nil || card.AnchorID != a || card.Kind != KindOut {
		t.Fatalf("Offer(T1) = %+v, %v; want Monday's checkout claim", card, err)
	}
	if got := card.Window.To.At; !got.Equal(report.End) {
		t.Errorf("Offer: the claim's day ends at %v, the report's at %v", got, report.End)
	}
	cards, err := w.svc.Open(w.ctx, w.tenant, w.who)
	if err != nil || len(cards) != 1 || cards[0].AnchorID != a || cards[0].Kind != KindOut {
		t.Fatalf("Open = %+v, %v; want Monday's checkout claim", cards, err)
	}
	if got := cards[0].Window.To.At; !got.Equal(report.End) {
		t.Errorf("Open: the claim's day ends at %v, the report's at %v", got, report.End)
	}
	c := w.mustSubmit(a, KindOut, w.at(0, 12, 0))
	if _, err := w.decide(c.ID, Approved, nil, true); err != nil {
		t.Fatalf("approve: %v", err)
	}
	if m, d := w.manualRows(), w.decisions(); m != 1 || d != 1 {
		t.Errorf("%d manual records and %d decisions, want 1 and 1", m, d)
	}
}
