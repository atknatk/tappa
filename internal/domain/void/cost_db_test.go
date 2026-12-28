package void

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/parity"
	"github.com/atknatk/tappa/internal/domain/workweek"
)

// costDay is the cost test's calendar day; its times are UTC and the engine is given UTC.
var costDay = workweek.Date{Year: 2026, Month: time.June, Day: 10}

func costAt(hh, mm int) time.Time { return time.Date(2026, time.June, 10, hh, mm, 0, 0, time.UTC) }

// costMinutes is the card's own reading (the M17-29 cost criterion): the person's rows as the fixture wrote them and
// voids.sql's void set (the service's reader, ListTransactionVoids), the voided rows dropped, the rest given to
// M17-27's pure engine as Counted punches. It returns the day's total and whether an open pair is left.
func (w *vdWorld) costMinutes(person uuid.UUID) (int64, bool) {
	w.t.Helper()
	rows, err := w.owner.Query(w.ctx, `SELECT id, occurred_at, location_id, coalesce(type, ''), coalesce(direction_source, '')
	                                     FROM transactions WHERE tenant_id = $1 AND employee_id = $2 ORDER BY occurred_at, id`, w.tenant, person)
	if err != nil {
		w.t.Fatal(err)
	}
	type row struct {
		id       uuid.UUID
		at       time.Time
		loc      uuid.UUID
		typ, src string
	}
	var all []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.at, &r.loc, &r.typ, &r.src); err != nil {
			w.t.Fatal(err)
		}
		all = append(all, r)
	}
	rows.Close()
	ids := make([]uuid.UUID, len(all))
	for i, r := range all {
		ids[i] = r.id
	}
	voided, err := w.svc.Voids(w.ctx, w.tenant, ids)
	if err != nil {
		w.t.Fatal(err)
	}
	var punches []parity.Punch
	for _, r := range all {
		if _, gone := voided[r.id]; gone {
			continue
		}
		punches = append(punches, parity.Punch{ID: r.id, At: r.at, Area: r.loc, Direction: parity.ParseDirection(r.typ),
			Source: parity.ParseSource(r.src), Class: parity.Counted})
	}
	res, err := parity.Compute(parity.Input{
		Punches: punches,
		Range:   workweek.Range{From: costDay, Through: costDay},
		Zone:    time.UTC,
		Cutoff:  func(workweek.Date) (time.Duration, bool) { return 5 * time.Hour, true },
	})
	if err != nil {
		w.t.Fatal(err)
	}
	if len(res.Days) != 1 || res.Unbucketed != 0 {
		w.t.Fatalf("PREMISE: the engine answered %d days, %d unbucketed", len(res.Days), res.Unbucketed)
	}
	open := false
	for _, p := range res.Days[0].Pairs {
		open = open || p.Open
	}
	return res.Days[0].TotalMinutes, open
}

// TestVoidDB_AVoidRaisesTheHours (ADR 0052 Ç3, the card's named cost): voiding the lunch break's two punches turns
// 08:00 / 12:00 / 12:30 / 17:00 from 510 into 540 minutes; voiding the 12:00 of 08:00 / 12:00 / 13:00 turns 4 hours
// and an open pair into 5 hours, none open. The void is the product's (Service.Void), the reading is voids.sql's.
func TestVoidDB_AVoidRaisesTheHours(t *testing.T) {
	w := newVDWorld(t)
	row := func(person uuid.UUID, dir string, at time.Time) uuid.UUID {
		t.Helper()
		var id uuid.UUID
		tx, err := w.owner.Begin(w.ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(context.Background()) }()
		if _, err := tx.Exec(w.ctx, `SELECT set_config('app.tenant_id', $1, true)`, w.tenant.String()); err != nil {
			t.Fatal(err)
		}
		if err := tx.QueryRow(w.ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type)
		                              VALUES ($1, $2, $3, $4, 'ok', 'qr', $5) RETURNING id`, w.tenant, person, w.a, at, dir).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(w.ctx); err != nil {
			t.Fatal(err)
		}
		return id
	}

	lunch := w.person(w.a, uuid.Nil)
	row(lunch, "in", costAt(8, 0))
	out := row(lunch, "out", costAt(12, 0))
	back := row(lunch, "in", costAt(12, 30))
	row(lunch, "out", costAt(17, 0))
	if got, open := w.costMinutes(lunch); got != 510 || open {
		t.Fatalf("PREMISE: before the void %d minutes (open %v), want 510", got, open)
	}
	if _, err := w.svc.VoidMany(w.ctx, w.actor(w.own), Request{IDs: []uuid.UUID{out, back}, Reason: "no lunch break was taken"}); err != nil {
		t.Fatal(err)
	}
	if got, open := w.costMinutes(lunch); got != 540 || open {
		t.Errorf("after voiding the break %d minutes (open %v), want 540", got, open)
	}

	short := w.person(w.a, uuid.Nil)
	row(short, "in", costAt(8, 0))
	noon := row(short, "out", costAt(12, 0))
	row(short, "in", costAt(13, 0))
	if got, open := w.costMinutes(short); got != 240 || !open {
		t.Fatalf("PREMISE: before the void %d minutes (open %v), want 240 and an open pair", got, open)
	}
	if _, err := w.svc.Void(w.ctx, w.actor(w.own), noon, "tapped by mistake"); err != nil {
		t.Fatal(err)
	}
	if got, open := w.costMinutes(short); got != 300 || open {
		t.Errorf("after voiding 12:00 %d minutes (open %v), want 300 and none open", got, open)
	}
}
