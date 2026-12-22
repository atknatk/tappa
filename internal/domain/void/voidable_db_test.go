package void

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// TestVoidDB_TheQuestionIsTheWritesAnswer (M17-35 choice 11: no dead button): for every writer x record shape,
// Voidable's class is asked first, then the void itself is made -- the question passes exactly when the void writes,
// and a refused question's class is the void's own error. The question writes no void, trails no refusal and logs
// nothing. Out of view, the question is the void's 404; with the switch off, the void's ErrNotAvailable.
func TestVoidDB_TheQuestionIsTheWritesAnswer(t *testing.T) {
	w := newVDWorld(t)
	p := w.person(w.a, uuid.Nil)
	// Every record its own minute: no two of one person at one instant.
	n := 0
	next := func() time.Time { n++; return time.Now().Add(-2*time.Hour - time.Duration(n)*time.Minute) }
	approved := func(r uuid.UUID) uuid.UUID {
		w.tenantExec(`INSERT INTO transaction_reviews (tenant_id, transaction_id, reviewer_id, outcome) VALUES ($1, $2, $3, 'approved')`, w.tenant, r, w.head2)
		return r
	}
	// One linked employee row per login (a login links to one row): made once, reused.
	linked := map[uuid.UUID]uuid.UUID{}
	mine := func(writer uuid.UUID) uuid.UUID {
		if _, ok := linked[writer]; !ok {
			linked[writer] = w.person(w.a, writer)
		}
		return linked[writer]
	}
	writers := []struct {
		who string
		id  uuid.UUID
	}{{"the owner", w.own}, {"head office", w.head}, {"head2", w.head2}, {"the branch manager", w.branch}}
	shapes := []struct {
		what string
		make func(writer uuid.UUID) uuid.UUID
	}{
		{"an ok tap", func(uuid.UUID) uuid.UUID { return w.record(rec{at: next(), person: p, venue: w.a, verdict: "ok"}) }},
		{"a reject", func(uuid.UUID) uuid.UUID { return w.record(rec{at: next(), person: p, venue: w.a, verdict: "reject"}) }},
		{"a practice row", func(uuid.UUID) uuid.UUID {
			return w.record(rec{at: next(), person: p, venue: w.a, verdict: "ok", practice: true})
		}},
		{"a holding peer's row", func(uuid.UUID) uuid.UUID { return w.peerRecord(p) }},
		{"an already voided record", func(uuid.UUID) uuid.UUID {
			r := w.record(rec{at: next(), person: p, venue: w.a, verdict: "ok"})
			if _, err := w.svc.Void(w.ctx, w.actor(w.own), r, "first"); err != nil {
				t.Fatal(err)
			}
			return r
		}},
		{"a pending tap flag", func(uuid.UUID) uuid.UUID { return w.record(rec{at: next(), person: p, venue: w.a, verdict: "flag"}) }},
		{"a pending manual flag head2 wrote", func(uuid.UUID) uuid.UUID {
			return w.record(rec{at: next(), person: p, venue: w.a, verdict: "flag", by: w.head2})
		}},
		{"a pending manual flag the writer wrote", func(writer uuid.UUID) uuid.UUID {
			return w.record(rec{at: next(), person: p, venue: w.a, verdict: "flag", by: writer})
		}},
		{"an approved manual flag", func(uuid.UUID) uuid.UUID {
			return approved(w.record(rec{at: next(), person: p, venue: w.a, verdict: "flag", by: w.branch}))
		}},
		{"the writer's own linked record", func(writer uuid.UUID) uuid.UUID {
			return w.record(rec{at: next(), person: mine(writer), venue: w.a, verdict: "ok"})
		}},
	}
	passed, refused := 0, 0
	for _, wr := range writers {
		for _, s := range shapes {
			r := s.make(wr.id)
			before := len(w.trailOf(ActionRefused, r))
			logBefore := w.log.String()
			ask, err := w.svc.Voidable(w.ctx, w.actor(wr.id), []uuid.UUID{r})
			if err != nil {
				t.Errorf("%s, %s: the question: %v", wr.who, s.what, err)
				continue
			}
			if len(ask) != 1 || ask[0].ID != r || ask[0].VoidID != uuid.Nil {
				t.Errorf("%s, %s: the question's rows %+v", wr.who, s.what, ask)
				continue
			}
			voidsBefore := w.voids(r)
			if n := len(w.trailOf(ActionRefused, r)); n != before {
				t.Errorf("%s, %s: the question trailed %d refusal(s)", wr.who, s.what, n-before)
			}
			if strings.TrimPrefix(w.log.String(), logBefore) != "" {
				t.Errorf("%s, %s: the question logged %q", wr.who, s.what, strings.TrimPrefix(w.log.String(), logBefore))
			}
			_, verr := w.svc.Void(w.ctx, w.actor(wr.id), r, "the table")
			switch {
			case ask[0].Class == ClassVoided:
				passed++
				if verr != nil {
					t.Errorf("%s, %s: the question drew the button, the void refused it: %v", wr.who, s.what, verr)
				}
				if w.voids(r) != voidsBefore+1 {
					t.Errorf("%s, %s: the void wrote %d row(s)", wr.who, s.what, w.voids(r)-voidsBefore)
				}
			default:
				refused++
				// The class's sentinel (classError without the cause: a wrapped cause is a fresh value).
				if want := classError(Row{Class: ask[0].Class}); want == nil || !errors.Is(verr, want) {
					t.Errorf("%s, %s: the question says %s, the void %v (want %v)", wr.who, s.what, ask[0].Class, verr, want)
				}
			}
		}
	}
	if passed == 0 || refused == 0 {
		t.Fatalf("the table is one-sided: %d passed, %d refused", passed, refused)
	}

	// A batch question answers each record in the request's order, as VoidMany would.
	valid, own := w.record(rec{at: next(), person: p, venue: w.a, verdict: "ok"}), w.record(rec{person: mine(w.head), venue: w.a, verdict: "ok", at: next()})
	rows, err := w.svc.Voidable(w.ctx, w.actor(w.head), []uuid.UUID{valid, own})
	if err != nil || len(rows) != 2 || rows[0].Class != ClassVoided || rows[1].Class != ClassOwnRecord {
		t.Errorf("a batch question: %+v, %v; want voided, own record", rows, err)
	}

	// Out of view is the void's 404, alone or in a batch; the switch off is the void's ErrNotAvailable.
	pb := w.person(w.b, uuid.Nil)
	atB := w.record(rec{person: pb, venue: w.b, verdict: "ok"})
	atA := w.record(rec{at: next(), person: p, venue: w.a, verdict: "ok"})
	if _, err := w.svc.Voidable(w.ctx, w.actor(w.branch), []uuid.UUID{atA, atB}); !errors.Is(err, ErrUnknownRecord) {
		t.Errorf("a branch's question about another branch's record: %v, want ErrUnknownRecord", err)
	}
	if rows, err := w.svc.Voidable(w.ctx, w.actor(w.branch), []uuid.UUID{atA}); err != nil || rows[0].Class != ClassVoided {
		t.Errorf("CONTROL: the branch's own record: %+v, %v", rows, err)
	}
	w.on = false
	if _, err := w.svc.Voidable(w.ctx, w.actor(w.own), []uuid.UUID{atA}); !errors.Is(err, ErrNotAvailable) {
		t.Errorf("the question while off: %v, want ErrNotAvailable", err)
	}
	for _, id := range []uuid.UUID{valid, own, atA, atB} {
		if n := w.voids(id); n != 0 {
			t.Errorf("a question wrote %d void(s)", n)
		}
	}
}
