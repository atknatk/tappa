package review

import (
	"bytes"
	"errors"
	"log/slog"
	"testing"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/domain/tenant"
)

// decidableSentinels are the refusals Decidable answers, by which a Record's error is compared.
var decidableSentinels = []error{ErrNotReviewable, ErrSelfReview, ErrFourEyes, ErrManualNeedsHeadOffice, ErrNotAReviewer,
	ErrVoided, ErrAlreadyDecided, tenant.ErrWeekLocked}

func sentinelOf(err error) error {
	for _, s := range decidableSentinels {
		if errors.Is(err, s) {
			return s
		}
	}
	return nil
}

// TestReviewDB_TheQuestionIsTheDecisionsAnswer (M17-30 choice 7: no dead button): for every reviewer x record shape,
// Decidable is asked first, then the decision is recorded -- the question passes exactly when Record writes, and a
// refused question's refusal is Record's own. The question writes no review row and no refusal trail row.
func TestReviewDB_TheQuestionIsTheDecisionsAnswer(t *testing.T) {
	w := newRVWorld(t)
	own := w.admin("owner", "all", "active")
	head := w.admin("manager", "all", "active")
	branch := w.admin("manager", "locations", "active")
	p := w.person(uuid.Nil)
	mine := map[uuid.UUID]uuid.UUID{}
	linked := func(admin uuid.UUID) uuid.UUID {
		if _, ok := mine[admin]; !ok {
			mine[admin] = w.person(admin)
		}
		return mine[admin]
	}
	reviewers := []struct {
		who    string
		id     uuid.UUID
		manual bool
	}{{"the owner", own, true}, {"head office", head, true}, {"the branch manager", branch, false}}
	shapes := []struct {
		what string
		make func(reviewer uuid.UUID) uuid.UUID
	}{
		{"a tap flag", func(uuid.UUID) uuid.UUID { return w.record(p, uuid.Nil) }},
		{"a manual flag head office wrote", func(uuid.UUID) uuid.UUID { return w.record(p, head) }},
		{"a manual flag the branch wrote", func(uuid.UUID) uuid.UUID { return w.record(p, branch) }},
		{"a manual flag the reviewer wrote", func(r uuid.UUID) uuid.UUID { return w.record(p, r) }},
		{"the reviewer's own linked record", func(r uuid.UUID) uuid.UUID { return w.record(linked(r), uuid.Nil) }},
		{"an already decided flag", func(uuid.UUID) uuid.UUID {
			r := w.record(p, uuid.Nil)
			if err := w.decide(r, own, Approved, true); err != nil {
				t.Fatal(err)
			}
			return r
		}},
		{"a voided flag", func(uuid.UUID) uuid.UUID {
			r := w.record(p, uuid.Nil)
			w.exec(`INSERT INTO transaction_voids (tenant_id, transaction_id, reason, voided_by) VALUES ($1, $2, 'fixture', $3)`, w.tenant, r, own)
			return r
		}},
		{"an id no record has", func(uuid.UUID) uuid.UUID { return uuid.New() }},
	}
	// THE QUESTION LOGS NOTHING (M17-30's review, LOW-2): it is asked on every modal GET; a refusal is the write's to
	// log, never the question's. Its own Reviewer logs into buf.
	var buf bytes.Buffer
	trail, err := audit.New(w.data)
	if err != nil {
		t.Fatal(err)
	}
	asker, err := NewReviewer(w.data, trail, slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	if err != nil {
		t.Fatal(err)
	}
	passed, refused := 0, 0
	for _, rv := range reviewers {
		for _, s := range shapes {
			r := s.make(rv.id)
			before, refusedBefore := w.decisions(r), len(w.trail(ActionRefused, r))
			got, err := asker.Decidable(w.ctx, w.tenant, rv.id, rv.manual, []uuid.UUID{r})
			if buf.Len() != 0 {
				t.Errorf("%s, %s: the question logged %q", rv.who, s.what, buf.String())
				buf.Reset()
			}
			if err != nil {
				t.Errorf("%s, %s: the question: %v", rv.who, s.what, err)
				continue
			}
			ask, ok := got[r]
			if !ok {
				t.Errorf("%s, %s: no answer for the id", rv.who, s.what)
				continue
			}
			if w.decisions(r) != before || len(w.trail(ActionRefused, r)) != refusedBefore {
				t.Errorf("%s, %s: the question wrote a decision or a refusal row", rv.who, s.what)
			}
			rerr := w.decide(r, rv.id, Rejected, rv.manual)
			switch {
			case ask == nil:
				passed++
				if rerr != nil {
					t.Errorf("%s, %s: the question drew the button, the decision refused: %v", rv.who, s.what, rerr)
				}
			default:
				refused++
				if want := sentinelOf(ask); want == nil || !errors.Is(rerr, want) {
					t.Errorf("%s, %s: the question says %v, the decision %v", rv.who, s.what, ask, rerr)
				}
			}
		}
	}
	if passed == 0 || refused == 0 {
		t.Fatalf("the table is one-sided: %d passed, %d refused", passed, refused)
	}
}
