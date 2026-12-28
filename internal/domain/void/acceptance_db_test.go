package void

// acceptance_db_test.go -- three of M17-29's acceptance criteria on real Postgres that void_db_test.go did not pin: the
// successful void's audit_log row is a closed key set, another business's real record id is answered exactly as an id
// no record has, and a reader who cannot see a voided record's punch is drawn no docket of it.

import (
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/ledger"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
)

// lastWednesdayNoon is 12:00 on last week's Wednesday in the business's own zone, and that date: no record of these
// tests lands near a midnight, a cutoff or a week's edge, whatever the hour or the weekday the test runs at.
func (w *vdWorld) lastWednesdayNoon() (time.Time, workweek.Date) {
	w.t.Helper()
	var name string
	if err := w.owner.QueryRow(w.ctx, `SELECT timezone FROM tenants WHERE id = $1`, w.tenant).Scan(&name); err != nil {
		w.t.Fatal(err)
	}
	zone, err := time.LoadLocation(name)
	if err != nil {
		w.t.Fatalf("the business's zone %q: %v", name, err)
	}
	wed := workweek.WeekOf(workweek.DateIn(time.Now(), zone)).Monday().AddDays(-5)
	return time.Date(wed.Year, wed.Month, wed.Day, 12, 0, 0, 0, zone), wed
}

// TestVoidDB_TheTrailRowIsTheClosedKeySet (M17-29 Kabul: "Log ve audit_log detail'i yalnız iptal ve kayıt
// kimliklerini taşır"): every successful void's audit_log row -- one void by an owner, one by head office, each row of
// a head-office batch, and a linked owner's own record -- has exactly the closed key set in its detail: void_id (the
// id of the transaction_voids row written) and, for the linked owner alone, self_decided = true. Its actor is the
// writer and its target the record. Nothing in the row (detail or target) carries the reason, the person's name or a
// login's address, and no refusal row is written.
func TestVoidDB_TheTrailRowIsTheClosedKeySet(t *testing.T) {
	w := newVDWorld(t)
	at, _ := w.lastWednesdayNoon()
	const marker = "VOID-KEYSET-MARKER-c41e"
	for i, c := range []struct {
		name   string
		writer uuid.UUID
		link   uuid.UUID // the person's linked login; uuid.Nil: none
		batch  bool
		keys   []string // sorted
	}{
		{"one void by an owner", w.own, uuid.Nil, false, []string{"void_id"}},
		{"one void by head office", w.head, uuid.Nil, false, []string{"void_id"}},
		{"a head-office batch", w.head, uuid.Nil, true, []string{"void_id"}},
		{"the linked owner's own record", w.own, w.own, false, []string{"self_decided", "void_id"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := w.person(w.a, c.link)
			first := at.Add(time.Duration(10*i) * time.Minute)
			records := []uuid.UUID{w.record(rec{person: p, venue: w.a, verdict: "ok", at: first})}
			if c.batch {
				records = append(records, w.record(rec{person: p, venue: w.a, verdict: "ok", at: first.Add(time.Minute)}))
			}
			reason := "typed into the wrong row " + marker
			var got []Row
			if c.batch {
				rows, err := w.svc.VoidMany(w.ctx, w.actor(c.writer), Request{IDs: records, Reason: reason})
				if err != nil {
					t.Fatalf("the batch: %v", err)
				}
				got = rows
			} else {
				row, err := w.svc.Void(w.ctx, w.actor(c.writer), records[0], reason)
				if err != nil {
					t.Fatalf("the void: %v", err)
				}
				got = []Row{row}
			}
			if len(got) != len(records) {
				t.Fatalf("rows %+v for %d records", got, len(records))
			}
			for j, r := range records {
				if got[j].Class != ClassVoided || got[j].ID != r {
					t.Fatalf("row %d: %+v, want %s voided", j, got[j], r)
				}
				var written uuid.UUID
				if err := w.owner.QueryRow(w.ctx, `SELECT id FROM transaction_voids WHERE tenant_id = $1 AND transaction_id = $2`,
					w.tenant, r).Scan(&written); err != nil {
					t.Fatalf("PREMISE: the void's row: %v", err)
				}
				trail := w.trail(r)
				if len(trail) != 1 {
					t.Fatalf("record %d: %d trail rows, want 1: %v", j, len(trail), trail)
				}
				d := trail[0]
				keys := make([]string, 0, len(d))
				for k := range d {
					keys = append(keys, k)
				}
				slices.Sort(keys)
				if !slices.Equal(keys, c.keys) {
					t.Errorf("record %d: the detail's keys %v, want exactly %v", j, keys, c.keys)
				}
				if d["void_id"] != written.String() || d["void_id"] != got[j].VoidID.String() {
					t.Errorf("record %d: void_id %v, want the written void %s (the domain said %s)", j, d["void_id"], written, got[j].VoidID)
				}
				if v, ok := d["self_decided"]; ok && v != true {
					t.Errorf("record %d: self_decided %v, want true when present", j, v)
				}
				var actor, target, raw string
				if err := w.owner.QueryRow(w.ctx, `SELECT coalesce(actor_id::text, ''), target, detail::text FROM audit_log
				                                    WHERE tenant_id = $1 AND action = $2 AND target = $3`,
					w.tenant, Action, r.String()).Scan(&actor, &target, &raw); err != nil {
					t.Fatal(err)
				}
				if actor != c.writer.String() || target != r.String() {
					t.Errorf("record %d: actor %q target %q, want the writer %s and the record", j, actor, target, c.writer)
				}
				for _, never := range []string{marker, "typed into", "M17-29 Person", "M17-29 Admin", "@example.test"} {
					if strings.Contains(raw, never) || strings.Contains(target, never) {
						t.Errorf("record %d: the trail row carries %q: %s", j, never, raw)
					}
				}
				if n := len(w.trailOf(ActionRefused, r)); n != 0 {
					t.Errorf("record %d: a successful void left %d refusal rows", j, n)
				}
			}
		})
	}
}

// TestVoidDB_AnotherBusinesssRecordIsAnUnknownId (M17-29 Kabul, "Toplu": "başka tenant'ın id'si partide → bütün parti
// 404, hiçbir satır yazılmaz, cevap ... 'yok'la aynı sınıftadır"): a real, voidable record of another business, named by
// an owner and by head office (who see every record of their own business, so nothing but the business boundary can
// refuse it) and by a branch, alone and in a batch beside a valid record, is refused exactly as an id no record has --
// ErrUnknownRecord with the same text, the batch dropped whole with no rows. Neither business gets a void or a trail
// row. CONTROL: the other business voids its own record, and the valid record is voided once the foreign id is gone.
// The answer's time is not measured here.
func TestVoidDB_AnotherBusinesssRecordIsAnUnknownId(t *testing.T) {
	w := newVDWorld(t)
	other := newVDWorld(t)
	at, _ := w.lastWednesdayNoon()
	valid := w.record(rec{person: w.person(w.a, uuid.Nil), venue: w.a, verdict: "ok", at: at})
	theirs := other.record(rec{person: other.person(other.a, uuid.Nil), venue: other.a, verdict: "ok", at: at})
	for _, c := range []struct {
		name   string
		writer uuid.UUID
	}{{"an owner", w.own}, {"head office", w.head}, {"a branch manager of the valid record's venue", w.branch}} {
		t.Run(c.name, func(t *testing.T) {
			actor := w.actor(c.writer)
			_, errTheirs := w.svc.Void(w.ctx, actor, theirs, "not ours")
			_, errNone := w.svc.Void(w.ctx, actor, uuid.New(), "not ours")
			if !errors.Is(errNone, ErrUnknownRecord) {
				t.Fatalf("PREMISE: an id no record has: %v, want ErrUnknownRecord", errNone)
			}
			if !errors.Is(errTheirs, ErrUnknownRecord) || errTheirs.Error() != errNone.Error() {
				t.Errorf("another business's record: %v; want what an id no record has gets (%v)", errTheirs, errNone)
			}
			rowsTheirs, errTheirs := w.svc.VoidMany(w.ctx, actor, Request{IDs: []uuid.UUID{valid, theirs}, Reason: "batch"})
			rowsNone, errNone := w.svc.VoidMany(w.ctx, actor, Request{IDs: []uuid.UUID{valid, uuid.New()}, Reason: "batch"})
			if !errors.Is(errNone, ErrUnknownRecord) || len(rowsNone) != 0 {
				t.Fatalf("PREMISE: a batch with an id no record has: %+v, %v; want ErrUnknownRecord and no rows", rowsNone, errNone)
			}
			if !errors.Is(errTheirs, ErrUnknownRecord) || errTheirs.Error() != errNone.Error() || len(rowsTheirs) != 0 {
				t.Errorf("a batch with another business's record: %+v, %v; want what a batch with an id no record has gets (%v)",
					rowsTheirs, errTheirs, errNone)
			}
		})
	}
	if n := w.voids(valid); n != 0 {
		t.Errorf("a dropped batch voided the valid record (%d rows)", n)
	}
	if n := other.voids(theirs); n != 0 {
		t.Errorf("the other business's record carries %d void(s)", n)
	}
	for name, x := range map[string]*vdWorld{"this business": w, "the other business": other} {
		if n := x.count(`SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND action IN ($2, $3)`, x.tenant, Action, ActionRefused); n != 0 {
			t.Errorf("%s's trail holds %d void rows", name, n)
		}
	}
	if _, err := other.svc.Void(other.ctx, other.actor(other.own), theirs, "CONTROL"); err != nil {
		t.Errorf("CONTROL: the other business voids its own record: %v", err)
	}
	if rows, err := w.svc.VoidMany(w.ctx, w.actor(w.own), Request{IDs: []uuid.UUID{valid}, Reason: "CONTROL"}); err != nil ||
		len(rows) != 1 || rows[0].Class != ClassVoided {
		t.Errorf("CONTROL: the batch without the foreign id: %+v, %v", rows, err)
	}
}

// TestVoidDB_AnOutOfViewReaderGetsNoDocketOfAVoid (M17-29 Kabul, "Fişin geçmiş satırı": "punch'ı göremeyen okuyucuya
// fiş zaten çizilmez"): the panel reads a docket's void line only for the records of the ledger page it draws
// (voidLines asks Voids for the page's ids -- TestVoidWrite_TheDocketsVoidLineIsEscaped,
// TestVoidWrite_AVoidOffThePageIsNotDrawn), so the page's view is the gate. A voided record at B is in head office's
// day with its line; a branch manager of A reads the same day without it, so no line of B's void reaches the branch;
// the empty view reads nothing. CONTROL: the branch's day holds A's voided record and its line.
func TestVoidDB_AnOutOfViewReaderGetsNoDocketOfAVoid(t *testing.T) {
	w := newVDWorld(t)
	at, day := w.lastWednesdayNoon()
	atA := w.record(rec{person: w.person(w.a, uuid.Nil), venue: w.a, verdict: "ok", at: at})
	atB := w.record(rec{person: w.person(w.b, uuid.Nil), venue: w.b, verdict: "ok", at: at.Add(time.Minute)})
	const marker = "VOID-DOCKET-MARKER-9b2d"
	for _, r := range []uuid.UUID{atA, atB} {
		if _, err := w.svc.Void(w.ctx, w.actor(w.own), r, "a typo "+marker); err != nil {
			t.Fatalf("the void of %s: %v", r, err)
		}
	}
	reader, err := ledger.NewReader(w.data, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		view permission.View
		want []uuid.UUID
	}{
		{"head office", permission.ViewAll(), []uuid.UUID{atA, atB}},
		{"a branch manager of A", permission.ViewOf(w.a), []uuid.UUID{atA}},
		{"no branch", permission.View{}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			page, err := reader.Day(w.ctx, w.tenant, ledger.Filter{Date: day, View: c.view})
			if err != nil {
				t.Fatalf("Day: %v", err)
			}
			ids := make([]uuid.UUID, 0, len(page.Records))
			for _, r := range page.Records {
				ids = append(ids, r.ID)
			}
			if len(ids) != len(c.want) {
				t.Errorf("the day's records %v, want %v", ids, c.want)
			}
			for _, id := range c.want {
				if !slices.Contains(ids, id) {
					t.Errorf("the day's records %v lack %s", ids, id)
				}
			}
			lines, err := w.svc.Voids(w.ctx, w.tenant, ids)
			if err != nil {
				t.Fatalf("Voids: %v", err)
			}
			if len(lines) != len(c.want) {
				t.Errorf("%d void lines for the page, want %d", len(lines), len(c.want))
			}
			for _, id := range c.want {
				if l, ok := lines[id]; !ok || !strings.Contains(l.Reason, marker) {
					t.Errorf("the line of %s: %+v (%v), want its void's", id, l, ok)
				}
			}
			if !c.view.All() {
				if slices.Contains(ids, atB) {
					t.Error("the reader's day holds B's voided record")
				}
				if _, ok := lines[atB]; ok {
					t.Error("the reader's day carries B's void line")
				}
			}
		})
	}
}
