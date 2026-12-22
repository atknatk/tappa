package checkin

// voiddirection_db_test.go -- M17-52 (Q109 (a), user decision 2026-12-22) on the real tap path: a voided record is
// not in the person's direction chain. The card's two named examples go through Record twice -- with the void and
// without it -- in worlds of their own (newHoldingWorld, the business's 05:00 dated by the test, the fixed week of
// businessday_db_test.go):
//
//	(1) a voided 08:40 check-in, a tap at 09:00: "Clock in", the row is `in`; without the void it is `out`.
//	(2) 09:00 in, a voided 12:00 out, a tap at 17:00: "Clock out", the row is `out`; without the void it is `in`.
//
// Only the engine's INPUT changes (GetLastOpenTransaction's open entry): the verdict, the trust score and the rule
// that decided are the same in both runs, and the run without the void is the answer Record gave before M17-52.
//
// The voids COMMIT (as the claim, ledger and workhours domain tests' do): 00147's Down test sets every void aside in
// its own rolled-back walk.

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/domain/tap"
)

// voidRecord voids id as the owner in tenant's context, named to a fresh owner login of that business (00147's belt:
// an active manager login of the record's business; the owner session is not bound to an actor marker).
func (w *holdingWorld) voidRecord(tenant, id uuid.UUID) {
	w.t.Helper()
	writer := w.admin(tenant)
	if err := w.asOwner(tenant, func(ctx context.Context, tx pgx.Tx) error {
		_, e := tx.Exec(ctx, `INSERT INTO transaction_voids (tenant_id, transaction_id, reason, voided_by) VALUES ($1, $2, 'M17-52', $3)`,
			tenant, id, writer)
		return e
	}); err != nil {
		w.t.Fatalf("void %s: %v", id, err)
	}
}

// lastRow is the person's newest row before the tap (the row a scene voids).
func (w *holdingWorld) lastRow(tenant, employee uuid.UUID) uuid.UUID {
	w.t.Helper()
	var id uuid.UUID
	if err := w.owner.QueryRow(w.ctx, `SELECT id FROM transactions WHERE tenant_id = $1 AND employee_id = $2
	                                   ORDER BY occurred_at DESC, id DESC LIMIT 1`, tenant, employee).Scan(&id); err != nil {
		w.t.Fatalf("the newest row: %v", err)
	}
	return id
}

// TestRecordDB_AVoidedRecordIsNotInTheDirectionChain is the card's DB criterion with its two named examples.
func TestRecordDB_AVoidedRecordIsNotInTheDirectionChain(t *testing.T) {
	cases := []struct {
		name          string
		seed          func(w *holdingWorld, emp uuid.UUID)
		tap           [2]int // hh, mm on Tuesday
		voided, plain tap.Type
	}{
		{"(1) a voided 08:40 check-in, a tap at 09:00",
			func(w *holdingWorld, emp uuid.UUID) {
				w.seedIn(w.kf, emp, w.kfVenue, w.kfTag, maltaWall(t, tuesday, 8, 40))
			}, [2]int{9, 0}, tap.TypeIn, tap.TypeOut},
		{"(2) 09:00 in, a voided 12:00 out, a tap at 17:00",
			func(w *holdingWorld, emp uuid.UUID) {
				w.seedIn(w.kf, emp, w.kfVenue, w.kfTag, maltaWall(t, tuesday, 9, 0))
				w.seedOut(w.kf, emp, w.kfVenue, w.kfTag, maltaWall(t, tuesday, 12, 0), maltaWall(t, tuesday, 5, 0))
			}, [2]int{17, 0}, tap.TypeOut, tap.TypeIn},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got [2]Result
			for i, void := range []bool{true, false} {
				w := newHoldingWorld(t)
				w.tierCutoff(w.kf, "tenant", uuid.Nil, "05:00")
				emp := w.employeeOnTheHierarchy(w.kf, nil)
				tc.seed(w, emp)
				if void {
					w.voidRecord(w.kf, w.lastRow(w.kf, emp))
				}
				got[i] = recordAt(t, w.svc, w.ctx, maltaWall(t, tuesday, tc.tap[0], tc.tap[1]), w.nfc(w.kf, emp, w.kfTag, w.kf, 101, w.kfOnNet))
				if _, kind := w.rowSource(got[i].TransactionID); kind == nil || *kind != direction(got[i]) {
					t.Fatalf("void %v: the row's type %v, the decision's %s", void, kind, direction(got[i]))
				}
			}
			if direction(got[0]) != string(tc.voided) {
				t.Errorf("with the void: %s, want %s -- the voided record is still in the chain", direction(got[0]), tc.voided)
			}
			if direction(got[1]) != string(tc.plain) {
				t.Errorf("without the void: %s, want %s (today's answer)", direction(got[1]), tc.plain)
			}
			// The predicted direction the record was judged against is D: 'auto' both times (no request).
			for i, r := range got {
				if r.Decision.DirectionSource != tap.DirectionAuto {
					t.Errorf("run %d: direction_source %q, want auto", i, r.Decision.DirectionSource)
				}
			}
			a, b := got[0].Decision, got[1].Decision
			if a.Verdict != b.Verdict || a.Trust != b.Trust || a.MatchedSid != b.MatchedSid || a.Verdict != tap.VerdictOK {
				t.Errorf("the void changed more than the direction: %s/%d/%s against %s/%d/%s (want both ok, equal)",
					a.Verdict, a.Trust, a.MatchedSid, b.Verdict, b.Trust, b.MatchedSid)
			}
		})
	}
}
