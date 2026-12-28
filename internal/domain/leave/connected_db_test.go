package leave

// connected_db_test.go -- M17-44b's domain (choices 3-8; migration 00178) through the REAL shift plan and the real leave
// half, against real Postgres (CLAUDE.md §8): LeaveOnDays' answer over every state, the /v1 replace of days in a
// runner-shaped transaction (tappa_app, the 'api' mark set as the test's own statement -- a _test.go is redline R5d's
// exception), the panel's closure, and the mark read FOR SHARE racing the operator's switch. The tests live here, not in
// internal/domain/shifts: ReplaceDaysTx needs the leave half, and leave imports shifts.
//
// The operator's switch is op_set_rms_connected; here the owner connection writes the same column (00166's mark), the
// way internal/db's 00178 tests do -- the row lock the race measures is the UPDATE's, whoever runs it.

import (
	"context"
	"errors"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/domain/shiftplan"
	"github.com/atknatk/tappa/internal/domain/shifts"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
)

// connect sets (on) or clears the business's mark, committed.
func (w *leaveWorld) connect(on bool) {
	w.t.Helper()
	w.exec(`UPDATE tenants SET rms_connected_at = CASE WHEN $2::boolean THEN clock_timestamp() END WHERE id = $1`, w.tenant, on)
}

// apiTx runs fn in one tappa_app transaction of the business marked as the /v1 runner marks its own (source 'api').
func (w *leaveWorld) apiTx(ctx context.Context, fn func(ctx context.Context, tx pgx.Tx) error) error {
	return w.data.WithTenant(ctx, w.tenant, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT set_config('tappa.admin_actor_source', 'api', true)`); err != nil {
			return err
		}
		return fn(ctx, tx)
	})
}

// apiPress is one /v1 replace of days of the world's person at venue, admitted.
func (w *leaveWorld) apiPress(p *shifts.Service, venue uuid.UUID, days []workweek.Date, sl ...shiftplan.Shift) (shifts.Written, error) {
	var out shifts.Written
	err := w.apiTx(context.Background(), func(ctx context.Context, tx pgx.Tx) error {
		var err error
		out, err = p.ReplaceDaysTx(ctx, tx, w.tenant, shifts.ReplaceDays{
			EmployeeID: w.employee, Unit: shifts.Unit{LocationID: venue}, Dates: days, Slices: sl,
		}, nil)
		return err
	})
	return out, err
}

// apiRows is the business's plan rows the connected system wrote (source 'api', naming no writer) and every row that
// names none, as the owner reads them.
func (w *leaveWorld) apiRows() (api, writerless int) {
	w.t.Helper()
	if err := w.ownerTx(false, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM planned_shifts WHERE tenant_id = $1 AND source = 'api' AND created_by IS NULL)
		                              + (SELECT count(*) FROM shift_log WHERE tenant_id = $1 AND source = 'api' AND created_by IS NULL),
		                                (SELECT count(*) FROM planned_shifts WHERE tenant_id = $1 AND created_by IS NULL)
		                              + (SELECT count(*) FROM shift_log WHERE tenant_id = $1 AND created_by IS NULL)`, w.tenant).Scan(&api, &writerless)
	}); err != nil {
		w.t.Fatal(err)
	}
	return api, writerless
}

// TestLeaveOnDays_EveryLeaveClassStateHoldsTheDayAndRestNever (M17-44b choice 7, N3): every leave code -- annual,
// unpaid, sick, maternity -- holds its day planned (at the person's unit and at another), pending and approved, a
// ranged Work Hours record holds each of its days; rejected and cancelled hold nothing, and the two rest codes never
// hold a day. The dates come back in date order whatever order they were asked in. CONTROL: a day with no record is
// not held, and no dates is ErrInvalid.
func TestLeaveOnDays_EveryLeaveClassStateHoldsTheDayAndRestNever(t *testing.T) {
	w := newLeaveWorld(t)
	var want []workweek.Date
	for i, code := range []string{"annual", "unpaid", "sick", "maternity"} {
		d := func(k int) workweek.Date { return w.day(5*i + k) }
		venue := w.venueA
		if i%2 == 1 {
			venue = w.venueB // another unit's label holds the day too
		}
		w.plannedAt(w.employee, code, d(0), w.owner, venue)
		w.record(rec{person: w.employee, code: code, from: d(1), to: d(1), born: "pending"})
		w.record(rec{person: w.employee, code: code, from: d(2), to: d(2), born: "approved"})
		w.step(w.record(rec{person: w.employee, code: code, from: d(3), to: d(3), born: "pending"}), "rejected", w.owner)
		w.step(w.record(rec{person: w.employee, code: code, from: d(4), to: d(4), born: "approved"}), "cancelled", w.owner)
		want = append(want, d(0), d(1), d(2))
	}
	w.planned(w.employee, "weekly_off", w.day(20), w.owner)
	w.record(rec{person: w.employee, code: "day_off", from: w.day(21), to: w.day(21), born: "approved"})
	w.record(rec{person: w.employee, code: "sick", from: w.day(22), to: w.day(24), born: "approved"})
	want = append(want, w.day(22), w.day(23), w.day(24))

	var asked []workweek.Date
	for n := 25; n >= 0; n-- { // backwards: the answer is in date order anyway
		asked = append(asked, w.day(n))
	}
	var got []workweek.Date
	if err := w.data.WithTenant(context.Background(), w.tenant, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		got, err = w.svc.LeaveOnDays(ctx, tx, w.tenant, w.employee, asked)
		return err
	}); err != nil {
		t.Fatalf("LeaveOnDays: %v", err)
	}
	if !slices.EqualFunc(got, want, func(a, b workweek.Date) bool { return a.Compare(b) == 0 }) {
		t.Errorf("the held days are %v, want %v", got, want)
	}
	if err := w.data.WithTenant(context.Background(), w.tenant, func(ctx context.Context, tx pgx.Tx) error {
		_, err := w.svc.LeaveOnDays(ctx, tx, w.tenant, w.employee, nil)
		return err
	}); !errors.Is(err, ErrInvalid) {
		t.Errorf("no dates: %v, want ErrInvalid", err)
	}
}

// TestReplaceDaysTx_TheConnectedSystemWritesTheSlices (choices 3, 7, 8): at a business that is not connected the write
// is ErrNotConnected and the route's admission is not asked; once connected the slices are written naming no writer
// (00178's source 'api'), a rest label on the day stays beside them, a second write replaces the cell, and the plan log
// shows the entry as the connected system's. The refusals write nothing: a day held by leave (*LeaveOnDayError naming
// the first date), a label in the command, the admission's refusal, an unknown venue, another unit's slice.
func TestReplaceDaysTx_TheConnectedSystemWritesTheSlices(t *testing.T) {
	w := newLeaveWorld(t)
	p := w.plan()
	ctx := context.Background()
	w.mustPress(p, w.owner, w.employee, w.venueA, "weekly_off", one(w.day(1)))
	baseRows, baseEntries := w.planCounts()
	nothingWritten := func(what string) {
		t.Helper()
		if rows, entries := w.planCounts(); rows != baseRows || entries != baseEntries {
			t.Errorf("%s: the plan holds %d rows and %d entries, want %d and %d", what, rows, entries, baseRows, baseEntries)
		}
	}

	admitted := false
	err := w.apiTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		_, err := p.ReplaceDaysTx(ctx, tx, w.tenant, shifts.ReplaceDays{EmployeeID: w.employee, Unit: shifts.Unit{LocationID: w.venueA},
			Dates: one(w.day(0)), Slices: []shiftplan.Shift{nineToFive}}, func(context.Context) error { admitted = true; return nil })
		return err
	})
	if !errors.Is(err, shifts.ErrNotConnected) || admitted {
		t.Errorf("not connected: %v (admission asked: %v), want ErrNotConnected and no admission", err, admitted)
	}
	nothingWritten("not connected")

	w.connect(true)
	first, err := w.apiPress(p, w.venueA, []workweek.Date{w.day(0), w.day(1)}, nineToFive)
	if err != nil || len(first.Created) != 2 || len(first.Removed) != 0 {
		t.Fatalf("the connected system's write: %+v, %v; want two rows created", first, err)
	}
	if api, writerless := w.apiRows(); api != 5 || writerless != 5 {
		t.Errorf("the write left %d 'api' rows and %d writerless ones, want 5 and 5 (one entry, two slices, two 'created' children)", api, writerless)
	}
	if !slices.ContainsFunc(w.labels(w.employee), func(l liveLabel) bool { return l.code == "weekly_off" && l.day.Compare(w.day(1)) == 0 }) {
		t.Error("the rest label under the slice was ended; a /v1 write ends no label")
	}
	second, err := w.apiPress(p, w.venueA, one(w.day(0)), twoToSix)
	if err != nil || len(second.Created) != 1 || len(second.Removed) != 1 || second.Removed[0] != first.Created[0] {
		t.Errorf("the second write: %+v, %v; want the day's row replaced", second, err)
	}
	entries, _, err := p.Log(ctx, w.tenant, shifts.LogFilter{View: permission.ViewAll(), From: time.Now().Add(-time.Hour), Until: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatalf("read the log: %v", err)
	}
	var fromSystem, fromMember int
	for _, e := range entries {
		if !e.FromConnectedSystem {
			fromMember++
			continue
		}
		if e.Writer != "" {
			t.Errorf("an entry of the connected system names the writer %q", e.Writer)
		}
		fromSystem++
	}
	if fromSystem != 2 || fromMember != 1 {
		t.Errorf("the log holds %d entries of the connected system and %d of a member, want 2 and 1", fromSystem, fromMember)
	}

	baseRows, baseEntries = w.planCounts()
	w.record(rec{person: w.employee, code: "annual", from: w.day(3), to: w.day(3), born: "approved"})
	_, err = w.apiPress(p, w.venueA, []workweek.Date{w.day(2), w.day(3)}, nineToFive)
	var onLeave *shifts.LeaveOnDayError
	if !errors.As(err, &onLeave) || !errors.Is(err, shifts.ErrLeaveOnDay) || onLeave.Date.Compare(w.day(3)) != 0 {
		t.Errorf("a day held by annual leave: %v, want *LeaveOnDayError on %s", err, w.day(3))
	}
	nothingWritten("a day held by leave")

	err = w.apiTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		_, err := p.ReplaceDaysTx(ctx, tx, w.tenant, shifts.ReplaceDays{EmployeeID: w.employee, Unit: shifts.Unit{LocationID: w.venueA},
			Dates: one(w.day(2)), Label: "weekly_off"}, nil)
		return err
	})
	if !errors.Is(err, shifts.ErrInvalid) {
		t.Errorf("a label in the command: %v, want ErrInvalid", err)
	}
	refused := errors.New("the business is suspended")
	err = w.apiTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		_, err := p.ReplaceDaysTx(ctx, tx, w.tenant, shifts.ReplaceDays{EmployeeID: w.employee, Unit: shifts.Unit{LocationID: w.venueA},
			Dates: one(w.day(2)), Slices: []shiftplan.Shift{nineToFive}}, func(context.Context) error { return refused })
		return err
	})
	if !errors.Is(err, refused) {
		t.Errorf("the admission's refusal: %v, want it as it is", err)
	}
	if _, err := w.apiPress(p, uuid.New(), one(w.day(2)), nineToFive); !errors.Is(err, shifts.ErrUnknownUnit) {
		t.Errorf("an unknown venue: %v, want ErrUnknownUnit", err)
	}
	nothingWritten("the label, the admission and the unknown venue")

	if _, err := w.apiPress(p, w.venueB, one(w.day(4)), nineToOne); err != nil {
		t.Fatalf("PREMISE: a slice at venue B: %v", err)
	}
	baseRows, baseEntries = w.planCounts()
	var clash *shifts.ClashError
	if _, err := w.apiPress(p, w.venueA, one(w.day(4)), nineToFive); !errors.As(err, &clash) || clash.Date.Compare(w.day(4)) != 0 {
		t.Errorf("another unit's slice: %v, want *ClashError on %s", err, w.day(4))
	}
	nothingWritten("another unit's slice")
}

// TestReplaceDaysTx_WithoutTheLeaveHalfIsUnavailable (choice 7, LOW 2): a service with no leave half refuses a /v1
// write with ErrNoLeaveHalf and writes nothing -- the half's absence would skip the leave refusal. CONTROL: the same
// write through a service with the half passes.
func TestReplaceDaysTx_WithoutTheLeaveHalfIsUnavailable(t *testing.T) {
	w := newLeaveWorld(t)
	w.connect(true)
	bare, err := shifts.New(w.data)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.apiPress(bare, w.venueA, one(w.day(0)), nineToFive); !errors.Is(err, shifts.ErrNoLeaveHalf) {
		t.Errorf("no leave half: %v, want ErrNoLeaveHalf", err)
	}
	if rows, entries := w.planCounts(); rows != 0 || entries != 0 {
		t.Errorf("no leave half wrote %d rows and %d entries", rows, entries)
	}
	if _, err := w.apiPress(w.plan(), w.venueA, one(w.day(0)), nineToFive); err != nil {
		t.Errorf("CONTROL: the same write with the half: %v", err)
	}
}

// TestPanelPlan_AConnectedBusinessTakesItsSlicesFromItsSystem (choice 5; USER 2026-12-26, S3): once the business is
// connected, the panel's slice arm -- with slices and empty --, a copy and a template's application are ErrPlanFromRMS
// and write nothing; the label arm stays open. CONTROL: the same slice press passes before the connection and again
// after it is cleared.
func TestPanelPlan_AConnectedBusinessTakesItsSlicesFromItsSystem(t *testing.T) {
	w := newLeaveWorld(t)
	p := w.bulkPlan()
	ctx := context.Background()
	w.mustPress(p, w.owner, w.employee, w.venueA, "", one(w.day(0)), nineToFive)

	w.connect(true)
	rows, entries := w.planCounts()
	if _, err := w.press(p, w.owner, w.employee, w.venueA, "", one(w.day(1)), nineToFive); !errors.Is(err, shifts.ErrPlanFromRMS) {
		t.Errorf("a slice press: %v, want ErrPlanFromRMS", err)
	}
	if _, err := w.press(p, w.owner, w.employee, w.venueA, "", one(w.day(0))); !errors.Is(err, shifts.ErrPlanFromRMS) {
		t.Errorf("an empty slice press: %v, want ErrPlanFromRMS", err)
	}
	unitA := shifts.Unit{LocationID: w.venueA}
	if _, err := p.CopyWeek(ctx, w.as(w.owner), shifts.CopyWeek{Unit: unitA, Source: w.week(0), Target: w.week(1)}); !errors.Is(err, shifts.ErrPlanFromRMS) {
		t.Errorf("a copy: %v, want ErrPlanFromRMS", err)
	}
	if _, err := p.ApplyTemplate(ctx, w.as(w.owner), shifts.ApplyTemplate{TemplateID: uuid.New(), Target: w.week(1)}); !errors.Is(err, shifts.ErrPlanFromRMS) {
		t.Errorf("a template's application: %v, want ErrPlanFromRMS", err)
	}
	if r, e := w.planCounts(); r != rows || e != entries {
		t.Errorf("the refused writes left %d rows and %d entries, want %d and %d", r, e, rows, entries)
	}
	if _, err := w.press(p, w.owner, w.employee, w.venueA, "weekly_off", one(w.day(2))); err != nil {
		t.Errorf("the label arm at a connected business: %v, want it open", err)
	}

	w.connect(false)
	if _, err := w.press(p, w.owner, w.employee, w.venueA, "", one(w.day(1)), nineToFive); err != nil {
		t.Errorf("CONTROL: a slice press once the mark is cleared: %v", err)
	}
}

// connRace is the race's fixture: a second owner connection that writes the mark in a transaction of its own, and the
// lock waits read off pg_locks (the interleave is the held row, not a sleep).
type connRace struct {
	w    *leaveWorld
	conn *pgx.Conn
}

func newConnRace(w *leaveWorld) *connRace {
	w.t.Helper()
	c, err := pgx.Connect(context.Background(), os.Getenv("DATABASE_MIGRATE_URL"))
	if err != nil {
		w.t.Fatalf("connect the switch: %v", err)
	}
	w.t.Cleanup(func() {
		if err := c.Close(context.Background()); err != nil {
			w.t.Logf("close the switch: %v", err)
		}
	})
	return &connRace{w: w, conn: c}
}

// begin opens the switch's transaction and writes the mark (on: set, else cleared); it may wait on a held row. It
// returns the transaction and its 32-bit xid (pg_locks' transactionid).
func (r *connRace) begin(ctx context.Context, on bool) (pgx.Tx, string, error) {
	tx, err := r.conn.Begin(ctx)
	if err != nil {
		return nil, "", err
	}
	if _, err := tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true)`, r.w.tenant.String()); err != nil {
		return tx, "", err
	}
	var xid string
	if err := tx.QueryRow(ctx, `SELECT (pg_current_xact_id()::text::bigint % 4294967296)::text`).Scan(&xid); err != nil {
		return tx, "", err
	}
	_, err = tx.Exec(ctx, `UPDATE tenants SET rms_connected_at = CASE WHEN $2::boolean THEN clock_timestamp() END WHERE id = $1`, r.w.tenant, on)
	return tx, xid, err
}

// waitUntil polls the owner connection until q (one count) is positive; false after 5 s.
func (r *connRace) waitUntil(q string, args ...any) bool {
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var n int
		if err := r.w.ownerDB.QueryRow(context.Background(), q, args...).Scan(&n); err != nil {
			r.w.t.Fatalf("read pg_locks: %v", err)
		}
		if n > 0 {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return false
}

// switchWaits: the switch's connection waits on a lock.
func (r *connRace) switchWaits() bool {
	return r.waitUntil(`SELECT count(*) FROM pg_locks WHERE NOT granted AND pid = $1`, r.conn.PgConn().PID())
}

// writeWaitsOn: some connection waits on the switch's transaction (the tenants row it updated).
func (r *connRace) writeWaitsOn(xid string) bool {
	return r.waitUntil(`SELECT count(*) FROM pg_locks WHERE NOT granted AND locktype = 'transactionid' AND transactionid::text = $1`, xid)
}

// TestConnectionRace_TheMarkAWriteDecidedOnIsTheMarkAtItsCommit (choice 6, K-b (i)): both writers hold the mark FOR
// SHARE until they commit, in both orders. A panel slice write that read "not connected" is committed before the
// connect lands (the connect waits for it); a connect held first makes the panel's write wait and then refuse it. A /v1
// write that read "connected" is committed before the disconnect lands; a disconnect held first makes the /v1 write wait
// and then answer ErrNotConnected, writing nothing. CONTROL: the label arm reads no mark, so it does not wait behind a
// held connect.
func TestConnectionRace_TheMarkAWriteDecidedOnIsTheMarkAtItsCommit(t *testing.T) {
	ctx := context.Background()
	limit := func() (context.Context, context.CancelFunc) { return context.WithTimeout(ctx, 15*time.Second) }

	t.Run("a panel slice write first, then the connect", func(t *testing.T) {
		w := newLeaveWorld(t)
		r := newConnRace(w)
		p := w.plan()
		// The panel write is held after its FOR SHARE by the person's shift-plan lock, taken first by another writer.
		held := make(chan uint32)
		release := make(chan struct{})
		holdDone := make(chan error, 1)
		go func() {
			c, cancel := limit()
			defer cancel()
			holdDone <- w.data.WithTenant(c, w.tenant, func(c context.Context, tx pgx.Tx) error {
				if _, err := store.New(tx).LockPlanPerson(c, store.LockPlanPersonParams{TenantID: w.tenant, EmployeeID: w.employee}); err != nil {
					close(held)
					return err
				}
				held <- tx.Conn().PgConn().PID()
				<-release
				return nil
			})
		}()
		holder, ok := <-held
		if !ok {
			t.Fatalf("PREMISE: take the person's lock: %v", <-holdDone)
		}
		writeDone := make(chan error, 1)
		go func() {
			_, err := w.press(p, w.owner, w.employee, w.venueA, "", one(w.day(0)), nineToFive)
			writeDone <- err
		}()
		if !r.waitUntil(`SELECT count(*) FROM pg_locks wt JOIN pg_locks h ON h.pid = $1 AND h.granted AND h.locktype = 'advisory'
		                 WHERE wt.locktype = 'advisory' AND NOT wt.granted AND wt.classid = h.classid AND wt.objid = h.objid AND wt.objsubid = h.objsubid`, holder) {
			t.Fatal("PREMISE: the panel write did not come to wait on the person's lock")
		}
		switchDone := make(chan error, 1)
		go func() {
			c, cancel := limit()
			defer cancel()
			tx, _, err := r.begin(c, true)
			if err == nil {
				err = tx.Commit(c)
			}
			switchDone <- err
		}()
		if !r.switchWaits() {
			t.Error("the connect did not wait for the panel write that had read the mark")
		}
		close(release)
		if err := <-holdDone; err != nil {
			t.Fatalf("the holder: %v", err)
		}
		if err := <-writeDone; err != nil {
			t.Errorf("the panel write that read 'not connected': %v, want committed", err)
		}
		if err := <-switchDone; err != nil {
			t.Fatalf("the connect: %v", err)
		}
		if _, err := w.press(p, w.owner, w.employee, w.venueA, "", one(w.day(1)), nineToFive); !errors.Is(err, shifts.ErrPlanFromRMS) {
			t.Errorf("a panel slice write after the connect: %v, want ErrPlanFromRMS", err)
		}
	})

	t.Run("the connect first, then a panel slice write", func(t *testing.T) {
		w := newLeaveWorld(t)
		r := newConnRace(w)
		p := w.plan()
		c, cancel := limit()
		defer cancel()
		tx, xid, err := r.begin(c, true)
		if err != nil {
			t.Fatalf("hold the connect: %v", err)
		}
		writeDone := make(chan error, 1)
		go func() {
			_, err := w.press(p, w.owner, w.employee, w.venueA, "", one(w.day(0)), nineToFive)
			writeDone <- err
		}()
		if !r.writeWaitsOn(xid) {
			t.Error("the panel slice write did not wait for the held connect")
		}
		if err := tx.Commit(c); err != nil {
			t.Fatal(err)
		}
		if err := <-writeDone; !errors.Is(err, shifts.ErrPlanFromRMS) {
			t.Errorf("the panel write behind the connect: %v, want ErrPlanFromRMS", err)
		}
		if rows, entries := w.planCounts(); rows != 0 || entries != 0 {
			t.Errorf("the refused write left %d rows and %d entries", rows, entries)
		}
	})

	t.Run("a /v1 write first, then the disconnect", func(t *testing.T) {
		w := newLeaveWorld(t)
		w.connect(true)
		r := newConnRace(w)
		p := w.plan()
		c, cancel := limit()
		defer cancel()
		switchDone := make(chan error, 1)
		var waited bool
		err := w.apiTx(c, func(txc context.Context, tx pgx.Tx) error {
			if _, err := p.ReplaceDaysTx(txc, tx, w.tenant, shifts.ReplaceDays{EmployeeID: w.employee, Unit: shifts.Unit{LocationID: w.venueA},
				Dates: one(w.day(0)), Slices: []shiftplan.Shift{nineToFive}}, nil); err != nil {
				return err
			}
			go func() { // the test's own context: the switch outlives the write's transaction
				stx, _, err := r.begin(c, false)
				if err == nil {
					err = stx.Commit(c)
				}
				switchDone <- err
			}()
			waited = r.switchWaits()
			return nil
		})
		if err != nil {
			t.Fatalf("the /v1 write that read 'connected': %v, want committed", err)
		}
		if !waited {
			t.Error("the disconnect did not wait for the /v1 write that had read the mark")
		}
		if err := <-switchDone; err != nil {
			t.Fatalf("the disconnect: %v", err)
		}
		if api, _ := w.apiRows(); api != 3 {
			t.Errorf("the /v1 write left %d 'api' rows, want 3 (an entry, a slice, its child)", api)
		}
		if _, err := w.apiPress(p, w.venueA, one(w.day(1)), nineToFive); !errors.Is(err, shifts.ErrNotConnected) {
			t.Errorf("a /v1 write after the disconnect: %v, want ErrNotConnected", err)
		}
	})

	t.Run("the disconnect first, then a /v1 write", func(t *testing.T) {
		w := newLeaveWorld(t)
		w.connect(true)
		r := newConnRace(w)
		p := w.plan()
		c, cancel := limit()
		defer cancel()
		tx, xid, err := r.begin(c, false)
		if err != nil {
			t.Fatalf("hold the disconnect: %v", err)
		}
		writeDone := make(chan error, 1)
		go func() {
			_, err := w.apiPress(p, w.venueA, one(w.day(0)), nineToFive)
			writeDone <- err
		}()
		if !r.writeWaitsOn(xid) {
			t.Error("the /v1 write did not wait for the held disconnect")
		}
		if err := tx.Commit(c); err != nil {
			t.Fatal(err)
		}
		if err := <-writeDone; !errors.Is(err, shifts.ErrNotConnected) {
			t.Errorf("the /v1 write behind the disconnect: %v, want ErrNotConnected", err)
		}
		if rows, entries := w.planCounts(); rows != 0 || entries != 0 {
			t.Errorf("the refused write left %d rows and %d entries", rows, entries)
		}
	})

	t.Run("CONTROL: the label arm does not wait for a held connect", func(t *testing.T) {
		w := newLeaveWorld(t)
		r := newConnRace(w)
		p := w.plan()
		c, cancel := limit()
		defer cancel()
		tx, _, err := r.begin(c, true)
		if err != nil {
			t.Fatalf("hold the connect: %v", err)
		}
		defer func() {
			if err := tx.Rollback(c); err != nil && !errors.Is(err, pgx.ErrTxClosed) {
				t.Logf("roll the connect back: %v", err)
			}
		}()
		done := make(chan error, 1)
		go func() {
			_, err := w.press(p, w.owner, w.employee, w.venueA, "weekly_off", one(w.day(0)))
			done <- err
		}()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("the label press beside a held connect: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Error("the label press waited behind the held connect; the label arm reads no mark")
			if err := tx.Rollback(c); err != nil {
				t.Logf("roll the connect back: %v", err)
			}
			<-done
		}
	})
}
