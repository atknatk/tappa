package db

// voiddirection_test.go -- M17-52 (Q109 (a), user decision 2026-12-22) at the store: a voided record is not in the
// direction chain of the tap moment's readers. GetLastOpenTransaction (the tap's and the prediction's open check-in),
// CountOnTheFloorByVenue (The Pass) and ListPunchClaimChain (the claim's chain) read the same scenes; each scene runs
// twice, with the void and without it, and the run without it is the answer these readers gave before M17-52.
//
// The scenes are the card's two named examples and one more: (1) a voided 08:40 check-in, asked at 09:00 -- nothing
// open; (1b) a 06:00 check-in under a voided 08:40 one -- the 06:00 entry is the open one; (2) 09:00 in, a voided 12:00
// out, asked at 17:00 -- the 09:00 entry is still open.
//
// EVERYTHING IS ROLLED BACK: the world is mlNewWorld's inside opTx, each scene a savepoint of its own (The Pass counts
// the whole business, so one scene's rows must not reach another's count); the rows and the void are written as the
// owner in KM's context (a void's belt (a) binds tappa_app's writer to its actor marker -- the owner names one plainly),
// the readers run as tappa_app.

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/store"
)

// vdirScene is one person's chain: rows at minutes after the scene's base, the row voided (-1: none), the instant
// asked and the open check-in the readers must answer with the void (-1: none) and without it.
type vdirScene struct {
	name                  string
	rows                  []vdirRow
	voided                int
	at                    int
	wantVoided, wantPlain int
}

type vdirRow struct {
	typ    string
	minute int
}

var vdirScenes = []vdirScene{
	{"(1) a voided 08:40 check-in, asked at 09:00", []vdirRow{{"in", 8*60 + 40}}, 0, 9 * 60, -1, 0},
	{"(1b) a 06:00 check-in under a voided 08:40 one", []vdirRow{{"in", 6 * 60}, {"in", 8*60 + 40}}, 1, 9 * 60, 0, 1},
	{"(2) 09:00 in, a voided 12:00 out, asked at 17:00", []vdirRow{{"in", 9 * 60}, {"out", 12 * 60}}, 1, 17 * 60, 0, -1},
}

// vdirWrite writes the scene's rows (and, when void, the void) as the owner in KM's context and returns their ids.
func vdirWrite(t *testing.T, ctx context.Context, tx pgx.Tx, w mlWorld, person uuid.UUID, base time.Time, sc vdirScene, void bool) []uuid.UUID {
	t.Helper()
	aiExec(t, ctx, tx, `SELECT set_config('app.tenant_id', $1, true)`, w.km.String())
	defer aiExec(t, ctx, tx, `SELECT set_config('app.tenant_id', '', true)`)
	ids := make([]uuid.UUID, len(sc.rows))
	for i, r := range sc.rows {
		if err := tx.QueryRow(ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type)
		                            VALUES ($1, $2, $3, $4, 'ok', 'qr', $5) RETURNING id`,
			w.km, person, w.kmVenue, base.Add(time.Duration(r.minute)*time.Minute), r.typ).Scan(&ids[i]); err != nil {
			t.Fatalf("row %d: %v", i, err)
		}
	}
	if void && sc.voided >= 0 {
		aiExec(t, ctx, tx, voidSQL, w.km, ids[sc.voided], "M17-52 scene", w.head)
	}
	return ids
}

// TestVoidedRecord_GetLastOpenTransactionSkipsIt is the tap's read and the prediction's (checkin.gather,
// tenant.TapPage): a voided `in` is no open entry, a voided `out` closes nothing; without the void, today's answer.
func TestVoidedRecord_GetLastOpenTransactionSkipsIt(t *testing.T) {
	ctx, tx := opTx(t)
	w := mlNewWorld(t, ctx, tx)
	base := time.Now().UTC().Add(-48 * time.Hour).Truncate(time.Hour)
	for _, sc := range vdirScenes {
		for _, void := range []bool{true, false} {
			person := mlEmployee(t, ctx, tx, w.km, w.kmVenue)
			ids := vdirWrite(t, ctx, tx, w, person, base, sc, void)
			want := sc.wantPlain
			if void {
				want = sc.wantVoided
			}
			var got store.Transaction
			err := mlApp(t, ctx, tx, w.km, mlMark{}, func(app pgx.Tx) error {
				var e error
				got, e = store.New(app).GetLastOpenTransaction(ctx, store.GetLastOpenTransactionParams{
					TenantID: w.km, EmployeeID: &person, At: base.Add(time.Duration(sc.at) * time.Minute)})
				return e
			})
			switch {
			case want < 0 && !errors.Is(err, pgx.ErrNoRows):
				t.Errorf("%s (void %v): %v / %v, want no open check-in", sc.name, void, got.ID, err)
			case want >= 0 && err != nil:
				t.Errorf("%s (void %v): %v, want row %d", sc.name, void, err, want)
			case want >= 0 && got.ID != ids[want]:
				t.Errorf("%s (void %v): %v, want row %d (%v)", sc.name, void, got.ID, want, ids[want])
			}
		}
	}
}

// TestVoidedRecord_TheFloorDoesNotCountIt is The Pass's read: a person is on the floor exactly when the chain without
// the voided record leaves a check-in open.
func TestVoidedRecord_TheFloorDoesNotCountIt(t *testing.T) {
	ctx, tx := opTx(t)
	w := mlNewWorld(t, ctx, tx)
	base := time.Now().UTC().Add(-48 * time.Hour).Truncate(time.Hour)
	for _, sc := range vdirScenes {
		for _, void := range []bool{true, false} {
			aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
				person := mlEmployee(t, ctx, sp, w.km, w.kmVenue)
				vdirWrite(t, ctx, sp, w, person, base, sc, void)
				want := int64(0)
				if (void && sc.wantVoided >= 0) || (!void && sc.wantPlain >= 0) {
					want = 1
				}
				var people int64
				if err := mlApp(t, ctx, sp, w.km, mlMark{}, func(app pgx.Tx) error {
					rows, e := store.New(app).CountOnTheFloorByVenue(ctx, store.CountOnTheFloorByVenueParams{
						TenantID: w.km, Since: base, ScopeAll: true})
					for _, r := range rows {
						people += r.People
					}
					return e
				}); err != nil {
					t.Fatalf("%s (void %v): %v", sc.name, void, err)
				}
				if people != want {
					t.Errorf("%s (void %v): %d on the floor, want %d", sc.name, void, people, want)
				}
			})
		}
	}
}

// TestVoidedRecord_TheClaimChainDoesNotCarryIt is the claim's chain (internal/domain/claim): a voided record is in
// neither half -- not in the range, and not the record before it (the before_range row is the one under the void).
func TestVoidedRecord_TheClaimChainDoesNotCarryIt(t *testing.T) {
	ctx, tx := opTx(t)
	w := mlNewWorld(t, ctx, tx)
	base := time.Now().UTC().Add(-48 * time.Hour).Truncate(time.Hour)
	chain := func(person uuid.UUID, from, to int) []store.ListPunchClaimChainRow {
		t.Helper()
		var out []store.ListPunchClaimChainRow
		if err := mlApp(t, ctx, tx, w.km, mlMark{}, func(app pgx.Tx) error {
			var e error
			out, e = store.New(app).ListPunchClaimChain(ctx, store.ListPunchClaimChainParams{
				TenantID: w.km, EmployeeID: person, ScopeAll: true, RowLimit: 50,
				FromAt: base.Add(time.Duration(from) * time.Minute), ToAt: base.Add(time.Duration(to) * time.Minute)})
			return e
		}); err != nil {
			t.Fatalf("ListPunchClaimChain: %v", err)
		}
		return out
	}
	ids := func(rows []store.ListPunchClaimChainRow, before bool) []uuid.UUID {
		var out []uuid.UUID
		for _, r := range rows {
			if r.BeforeRange == before {
				out = append(out, r.ID)
			}
		}
		return out
	}
	for _, sc := range vdirScenes {
		for _, void := range []bool{true, false} {
			person := mlEmployee(t, ctx, tx, w.km, w.kmVenue)
			rows := vdirWrite(t, ctx, tx, w, person, base, sc, void)
			var want []uuid.UUID
			for i, id := range rows {
				if !(void && i == sc.voided) {
					want = append(want, id)
				}
			}
			if got := ids(chain(person, 0, 24*60), false); !slices.Equal(got, want) {
				t.Errorf("%s (void %v): the range %v, want %v", sc.name, void, got, want)
			}
			// The record before a range that starts just after the last row: the last row unless it is voided.
			last := len(rows) - 1
			wantBefore := rows[last]
			if void && sc.voided == last {
				wantBefore = uuid.Nil
				if last > 0 {
					wantBefore = rows[last-1]
				}
			}
			got := ids(chain(person, sc.rows[last].minute+1, 24*60), true)
			if (wantBefore == uuid.Nil && len(got) != 0) || (wantBefore != uuid.Nil && !slices.Equal(got, []uuid.UUID{wantBefore})) {
				t.Errorf("%s (void %v): the record before the range %v, want %v", sc.name, void, got, wantBefore)
			}
		}
	}
}
