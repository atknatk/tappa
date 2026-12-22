package leave

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/db"

	"github.com/atknatk/tappa/internal/domain/workweek"
)

// TestRejectedLeaveDB_TheLineAndItsReason (M17-35 choice 7, Q95 (a)) over real rows: a record branch A wrote and the
// owner rejected; a plan's label head office wrote and branch A submitted; a record head office wrote; and a record on
// a week the person spent at venue B. Branch A sees the three of its view (each rejected record in its view, live or
// not) and the reason of the two it wrote, never the one at B; head office sees all four with every reason; branch B
// sees only B's.
func TestRejectedLeaveDB_TheLineAndItsReason(t *testing.T) {
	w := newLeaveWorld(t)
	ctx := context.Background()
	w.unit(w.employee, w.venueB, w.day(7))
	byA := w.record(rec{person: w.employee, code: "annual", from: w.day(0), to: w.day(0), born: "pending", by: w.branchA})
	w.step(byA, "rejected", w.owner)
	label := w.planned(w.employee, "weekly_off", w.day(1), w.head)
	w.step(label, "submitted", w.branchA)
	w.step(label, "rejected", w.owner)
	byHead := w.record(rec{person: w.employee, code: "annual", from: w.day(2), to: w.day(2), born: "pending", by: w.head})
	w.step(byHead, "rejected", w.owner)
	atB := w.record(rec{person: w.employee, code: "weekly_off", from: w.day(8), to: w.day(8), born: "pending", by: w.branchB})
	w.step(atB, "rejected", w.owner)
	live := w.record(rec{person: w.employee, code: "weekly_off", from: w.day(3), to: w.day(3), born: "approved"})

	span := workweek.Range{From: w.day(0), Through: w.day(8)}
	type line struct {
		id     uuid.UUID
		reason bool
	}
	for _, c := range []struct {
		name   string
		reader uuid.UUID
		want   []line
	}{
		{"branch A", w.branchA, []line{{byA, true}, {label, true}, {byHead, false}}},
		{"head office", w.head, []line{{byA, true}, {label, true}, {byHead, true}, {atB, true}}},
		{"the owner", w.owner, []line{{byA, true}, {label, true}, {byHead, true}, {atB, true}}},
		{"branch B", w.branchB, []line{{atB, true}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := w.svc.RejectedLeave(ctx, w.as(c.reader), w.employee, span)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != len(c.want) {
				t.Fatalf("%d lines %+v, want %d", len(got), got, len(c.want))
			}
			for i, g := range got {
				if g.ID == live {
					t.Errorf("a live record is a rejected line")
				}
				if g.ID != c.want[i].id || g.ReasonShown != c.want[i].reason {
					t.Errorf("line %d: %s shown=%v, want %s shown=%v", i, g.ID, g.ReasonShown, c.want[i].id, c.want[i].reason)
				}
				if g.ReasonShown != (g.Reason == "fixture") {
					t.Errorf("line %d: reason %q with shown=%v", i, g.Reason, g.ReasonShown)
				}
			}
		})
	}

	// Kabul 7: "ve kayıt hâlâ onun görünümünde". Branch A's manager is re-scoped to venue B alone (the owner's writers):
	// the record they wrote at A leaves their view, and its reason with it; B's record is in view, its reason is not
	// theirs.
	t.Run("the writer re-scoped away from the record", func(t *testing.T) {
		if err := w.ownerTx(true, func(ctx context.Context, tx pgx.Tx) error {
			if _, err := db.DeleteAdminScopeRows(ctx, tx, w.tenant, w.owner, w.branchA); err != nil {
				return err
			}
			_, err := db.InsertAdminScopeRow(ctx, tx, w.tenant, w.owner, w.branchA, w.venueB)
			return err
		}); err != nil {
			t.Fatalf("PREMISE: re-scope branch A's manager to B: %v", err)
		}
		got, err := w.svc.RejectedLeave(ctx, w.as(w.branchA), w.employee, span)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || got[0].ID != atB || got[0].ReasonShown || got[0].Reason != "" {
			t.Errorf("after the re-scope: %+v; want B's line alone, its reason withheld (byA gone with its reason)", got)
		}
	})
}
