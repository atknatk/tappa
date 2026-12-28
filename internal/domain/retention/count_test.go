package retention

// count_test.go -- the counter's arguments and Run's log, without a database: a refused argument never opens a
// transaction, an empty switch counts nothing, and a failed business is logged by its id and a closed class alone.

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/db"
)

// refusingDB counts its transactions and fails each with err (nil: "must not be reached").
type refusingDB struct {
	calls int
	err   error
}

func (d *refusingDB) WithTenant(context.Context, uuid.UUID, db.TxFunc) error {
	d.calls++
	if d.err == nil {
		return errors.New("refusingDB: a transaction was opened")
	}
	return d.err
}

type listSwitch []uuid.UUID

func (s listSwitch) Tenants() []uuid.UUID { return s }

func TestCount_ARefusedArgumentOpensNoTransaction(t *testing.T) {
	now := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		name   string
		tenant uuid.UUID
		now    time.Time
		days   int
		want   error
	}{
		{"a negative day count", uuid.New(), now, -1, ErrNegativeDays},
		{"a day count past the ceiling", uuid.New(), now, maxAfterDays + 1, ErrTooManyDays},
		{"a day count past the query's parameter", uuid.New(), now, 1 << 31, ErrTooManyDays},
		{"no clock", uuid.New(), time.Time{}, 30, ErrNoClock},
		{"the nil business", uuid.Nil, now, 30, ErrNoBusiness},
	} {
		t.Run(c.name, func(t *testing.T) {
			data := &refusingDB{}
			counter, err := NewCounter(data, listSwitch(nil), slog.New(slog.DiscardHandler))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := counter.Count(context.Background(), c.tenant, c.now, c.days); !errors.Is(err, c.want) {
				t.Errorf("Count: %v, want %v", err, c.want)
			}
			if data.calls != 0 {
				t.Errorf("%d transactions opened, want none", data.calls)
			}
		})
	}
	// CONTROL: a valid argument does reach the database.
	data := &refusingDB{}
	counter, err := NewCounter(data, listSwitch(nil), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	for i, days := range []int{0, maxAfterDays} {
		if _, err := counter.Count(context.Background(), uuid.New(), now, days); err == nil || data.calls != i+1 {
			t.Errorf("CONTROL: Count with day count %d: %v after %d transactions, want the database's refusal", days, err, data.calls)
		}
	}
}

func TestCount_NewCounterNeedsEveryDependency(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	for _, c := range []struct {
		name string
		data Database
		sw   Switch
		log  *slog.Logger
	}{
		{"no database", nil, listSwitch(nil), log},
		{"no switch", &refusingDB{}, nil, log},
		{"no logger", &refusingDB{}, listSwitch(nil), nil},
	} {
		if _, err := NewCounter(c.data, c.sw, c.log); err == nil {
			t.Errorf("%s: NewCounter took it", c.name)
		}
	}
}

// TestCount_RunCountsTheSwitchAlone: an empty switch opens no transaction and logs nothing (the default is off); a
// business that fails is logged by its id and the closed class, the others still run, and the error names it.
func TestCount_RunCountsTheSwitchAlone(t *testing.T) {
	now := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, nil))

	data := &refusingDB{}
	counter, err := NewCounter(data, listSwitch{}, log)
	if err != nil {
		t.Fatal(err)
	}
	if err := counter.Run(context.Background(), now, 30); err != nil || data.calls != 0 || buf.Len() != 0 {
		t.Errorf("an empty switch: %v, %d transactions, log %q; want nothing", err, data.calls, buf.String())
	}

	a, b := uuid.New(), uuid.New()
	sentinel := errors.New("connection refused by a host named in this sentence")
	data = &refusingDB{err: sentinel}
	counter, err = NewCounter(data, listSwitch{a, b}, log)
	if err != nil {
		t.Fatal(err)
	}
	err = counter.Run(context.Background(), now, 30)
	if !errors.Is(err, ErrCountFailed) || errors.Is(err, sentinel) || data.calls != 2 {
		t.Errorf("Run: %v after %d transactions, want ErrCountFailed (the database's error not wrapped) after both businesses", err, data.calls)
	}
	if err != nil && (strings.Contains(err.Error(), "host named") || !strings.Contains(err.Error(), a.String())) {
		t.Errorf("Run's error carries the database's text or misses the business: %v", err)
	}
	out := buf.String()
	for _, id := range []uuid.UUID{a, b} {
		if !strings.Contains(out, id.String()) {
			t.Errorf("the log does not name the business %s: %s", id, out)
		}
	}
	if strings.Count(out, `"error_class":"database"`) != 2 {
		t.Errorf("the log does not carry the closed class twice: %s", out)
	}
	if strings.Contains(out, "host named") {
		t.Errorf("the log carries the error's text, not its class: %s", out)
	}
}
