package grid

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/store"
)

// miNoReads is a store.DBTX that fails every statement and counts them.
type miNoReads struct{ calls int }

var errMiRead = errors.New("monthinputs test: a statement was sent")

func (f *miNoReads) Exec(context.Context, string, ...interface{}) (pgconn.CommandTag, error) {
	f.calls++
	return pgconn.CommandTag{}, errMiRead
}

func (f *miNoReads) Query(context.Context, string, ...interface{}) (pgx.Rows, error) {
	f.calls++
	return nil, errMiRead
}

func (f *miNoReads) QueryRow(context.Context, string, ...interface{}) pgx.Row {
	f.calls++
	return miErrRow{}
}

type miErrRow struct{}

func (miErrRow) Scan(...any) error { return errMiRead }

// TestMonthInputsOf_TheShareIsOnlyForItsOwnSet (the lens, m17-batch-bdrows): the grid's month share -- its rows, its
// cutoffs and above all its tooMany mark, a count of ITS people's rows -- is taken only by a fold of exactly the same
// people, in any order. A subset (a branch view's fold less a limited visitor) or another set reads its own month:
// it never inherits tooMany, and the statement is sent.
func TestMonthInputsOf_TheShareIsOnlyForItsOwnSet(t *testing.T) {
	a, b := uuid.New(), uuid.New()
	window := workweek.Month{Year: 2026, Month: 6}.ReadWindow()
	ask := func(inputs monthInputs, ids []uuid.UUID) (int, error) {
		t.Helper()
		f := &miNoReads{}
		_, _, err := (&Service{}).monthInputsOf(context.Background(), store.New(f), monthPre{zone: time.UTC, inputs: &inputs},
			OvertimeQuery{TenantID: uuid.New()}, ids, window, time.UTC)
		return f.calls, err
	}
	capped := monthInputs{ids: sortedIDs([]uuid.UUID{a, b}), tooMany: true}

	if calls, err := ask(capped, []uuid.UUID{b, a}); !errors.Is(err, ErrTooMany) || calls != 0 {
		t.Errorf("the same set (another order): %v after %d statements; want ErrTooMany from the mark and none", err, calls)
	}
	for name, ids := range map[string][]uuid.UUID{"a subset": {a}, "another set": {a, uuid.New()}} {
		calls, err := ask(capped, ids)
		if errors.Is(err, ErrTooMany) {
			t.Errorf("%s inherited the mark's ErrTooMany", name)
		}
		if !errors.Is(err, errMiRead) || calls == 0 {
			t.Errorf("%s: %v after %d statements; want its own read sent", name, err, calls)
		}
	}
	shared := monthInputs{ids: sortedIDs([]uuid.UUID{a, b}), cutoff: map[uuid.UUID]workweek.CutoffOf{}}
	if calls, err := ask(shared, []uuid.UUID{a, b}); err != nil || calls != 0 {
		t.Errorf("the same set's share: %v after %d statements; want the share and none", err, calls)
	}
	if calls, err := ask(shared, []uuid.UUID{b}); !errors.Is(err, errMiRead) || calls == 0 {
		t.Errorf("a subset of the share: %v after %d statements; want its own read sent", err, calls)
	}
}
