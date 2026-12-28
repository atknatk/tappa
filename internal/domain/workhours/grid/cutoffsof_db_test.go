package grid_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/domain/ledger"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/workhours/grid"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/store"
)

// TestGridDB_CutoffsOfFallsBackToTheSetRead (m17-batch-bdrows): cutoffsOf takes the week read's cutoffs only when that
// read holds every asked person and covers ParityCutoffs' own window (the range two days before, four after); in every
// other case it reads ParityCutoffs and its answer is that read's, day for day. The week read is planted with a
// SENTINEL cutoff (77 minutes every day), so a planted answer cannot pass for the real one: p has a dated value of
// 03:00 and an exception of 22:00 on the week's Wednesday, o has the business's 05:00.
//   - CONTROL: a read that holds both people and covers the window answers the sentinel (the held branch).
//   - The window starts a day late, or ends a day early: ParityCutoffs.
//   - o is missing from the read: ParityCutoffs, for both (p is not the sentinel either).
//   - No read at all (Cutoffs nil): ParityCutoffs.
func TestGridDB_CutoffsOfFallsBackToTheSetRead(t *testing.T) {
	w, _, _ := newGridWorld(t)
	p, o := w.person(w.a), w.person(w.a)
	rng := w.week.Range()
	wednesday := rng.From.AddDays(2)
	// Both rows in one owner transaction in the business's context (RLS is forced on the owner too).
	if err := pgx.BeginFunc(w.ctx, w.owner, func(tx pgx.Tx) error {
		if _, err := tx.Exec(w.ctx, `SELECT set_config('app.tenant_id', $1, true)`, w.tenant.String()); err != nil {
			return err
		}
		if _, err := tx.Exec(w.ctx, `INSERT INTO employee_day_cutoff_history (tenant_id, employee_id, effective_from, day_cutoff, source)
		                             VALUES ($1, $2, $3::date, '03:00'::time, 'backfill')`, w.tenant, p, rng.From.AddDays(-20).String()); err != nil {
			return err
		}
		_, err := tx.Exec(w.ctx, `INSERT INTO employee_day_cutoff_exceptions (tenant_id, employee_id, day, day_cutoff, created_by)
		                          VALUES ($1, $2, $3::date, '22:00'::time, $4)`, w.tenant, p, wednesday.String(), w.head)
		return err
	}); err != nil {
		t.Fatalf("p's dated rows: %v", err)
	}

	sentinel := workweek.CutoffOf(func(workweek.Date) (time.Duration, bool) { return 77 * time.Minute, true })
	wide := workweek.Range{From: rng.From.AddDays(-30), Through: rng.Through.AddDays(30)}
	ids := []uuid.UUID{p, o}
	err := w.data.WithTenant(w.ctx, w.tenant, func(ctx context.Context, tx pgx.Tx) error {
		q := store.New(tx)
		plain, err := ledger.ParityCutoffs(ctx, q, w.tenant, ids, rng)
		if err != nil {
			return err
		}
		if v, ok := plain[p](wednesday); !ok || v != 22*time.Hour {
			t.Fatalf("PREMISE: p's Wednesday reads %v (ok %v); want the exception's 22:00", v, ok)
		}
		if v, ok := plain[o](wednesday); !ok || v != 5*time.Hour {
			t.Fatalf("PREMISE: o's Wednesday reads %v (ok %v); want the business's 05:00", v, ok)
		}
		ask := func(name string, read workhours.WeekRead) map[uuid.UUID]workweek.CutoffOf {
			t.Helper()
			got, err := grid.CutoffsOfForTest(ctx, q, w.tenant, read, ids, rng)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			return got
		}
		samePlain := func(name string, got map[uuid.UUID]workweek.CutoffOf) {
			t.Helper()
			for _, id := range ids {
				if got[id] == nil {
					t.Errorf("%s: %s has no cutoff", name, id)
					continue
				}
				for d := rng.From.AddDays(-2); !d.After(rng.Through.AddDays(4)); d = d.AddDays(1) {
					gv, gok := got[id](d)
					pv, pok := plain[id](d)
					if gv != pv || gok != pok {
						t.Errorf("%s: %s on %s reads %v (%v); ParityCutoffs %v (%v)", name, id, d, gv, gok, pv, pok)
					}
				}
			}
		}

		held := ask("held", workhours.WeekRead{Cutoffs: map[uuid.UUID]workweek.CutoffOf{p: sentinel, o: sentinel}, CutoffWindow: wide})
		for _, id := range ids {
			if v, ok := held[id](wednesday); !ok || v != 77*time.Minute {
				t.Errorf("CONTROL: the held read's %s reads %v (%v); want the planted 77 minutes", id, v, ok)
			}
		}
		both := map[uuid.UUID]workweek.CutoffOf{p: sentinel, o: sentinel}
		samePlain("a day late", ask("a day late", workhours.WeekRead{Cutoffs: both,
			CutoffWindow: workweek.Range{From: rng.From.AddDays(-1), Through: wide.Through}}))
		samePlain("a day early", ask("a day early", workhours.WeekRead{Cutoffs: both,
			CutoffWindow: workweek.Range{From: wide.From, Through: rng.Through.AddDays(3)}}))
		samePlain("o missing", ask("o missing", workhours.WeekRead{Cutoffs: map[uuid.UUID]workweek.CutoffOf{p: sentinel},
			CutoffWindow: wide}))
		samePlain("no read", ask("no read", workhours.WeekRead{CutoffWindow: wide}))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
