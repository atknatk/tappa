package void

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/db"
)

// noDatabase fails the test if the service reaches it: the checks below are the domain's, before any read.
type noDatabase struct{ t *testing.T }

func (d noDatabase) WithTenant(context.Context, uuid.UUID, db.TxFunc) error {
	d.t.Error("the database was reached")
	return errors.New("no database")
}

type noTrail struct{}

func (noTrail) RecordTx(context.Context, pgx.Tx, audit.Event) (uuid.UUID, error) {
	return uuid.Nil, nil
}

type pureActor struct{ tenant, admin uuid.UUID }

func (a pureActor) TenantID() uuid.UUID              { return a.tenant }
func (a pureActor) AdminUserID() uuid.UUID           { return a.admin }
func (pureActor) Mark(context.Context, pgx.Tx) error { return nil }

// TestVoid_TheDomainStillRefusesAnUntrimmedReason (M17-29 review, option (a)): Parse trims at the boundary, and the
// domain's checkReason stays the guard -- Void with "x " is ErrInvalid and reaches no database. Parse of the same is
// the trimmed "x".
func TestVoid_TheDomainStillRefusesAnUntrimmedReason(t *testing.T) {
	svc, err := New(noDatabase{t}, noTrail{}, func(uuid.UUID) bool { return true }, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []string{"x ", " x", "x\n"} {
		if _, err := svc.Void(context.Background(), pureActor{uuid.New(), uuid.New()}, uuid.New(), r); !errors.Is(err, ErrInvalid) {
			t.Errorf("Void(%q) = %v, want ErrInvalid", r, err)
		}
	}
	id := uuid.New()
	req, err := Parse([]string{id.String()}, " x \n")
	if err != nil || req.Reason != "x" {
		t.Errorf("Parse trims: %+v, %v", req, err)
	}
	if _, err := Parse([]string{id.String()}, "   "); !errors.Is(err, ErrInvalid) {
		t.Errorf("Parse of a blank reason = %v, want ErrInvalid", err)
	}
}

// TestBelt_EveryNamedRefusalHasItsError (M17-29 third eye): 00147's constraint names and the one-per-record key map to
// the domain's errors and say they are named; an unknown name is ErrRefused, unnamed, carrying the SQLSTATE and the
// name only; a non-database error passes through, unnamed.
func TestBelt_EveryNamedRefusalHasItsError(t *testing.T) {
	for _, c := range []struct {
		code, constraint string
		want             error
		named            bool
	}{
		{"23505", "transaction_voids_one_per_record", ErrAlreadyVoided, true},
		{"23503", "transaction_voids_transaction_fk", ErrUnknownRecord, true},
		{"23514", "void_record_unknown", ErrUnknownRecord, true},
		{"23514", "void_not_on_a_holding_record", ErrNotVoidable, true},
		{"23514", "void_record_not_voidable", ErrNotVoidable, true},
		{"23514", "void_not_own_record", ErrOwnRecord, true},
		{"23514", "void_needs_active_writer", ErrNotAWriter, true},
		{"23514", "void_names_its_writer", ErrRefused, false},
		{"23505", "some_other_key", ErrRefused, false},
	} {
		got, named := belt(&pgconn.PgError{Code: c.code, ConstraintName: c.constraint, Message: "the row's detail"})
		if !errors.Is(got, c.want) || named != c.named {
			t.Errorf("%s %s: %v named=%v; want %v named=%v", c.code, c.constraint, got, named, c.want, c.named)
		}
		if !c.named && strings.Contains(got.Error(), "the row's detail") {
			t.Errorf("%s %s: the unnamed refusal carries the message: %v", c.code, c.constraint, got)
		}
	}
	plain := errors.New("conn reset")
	if got, named := belt(plain); !errors.Is(got, plain) || named {
		t.Errorf("a non-database error: %v named=%v; want it passed through, unnamed", got, named)
	}
}
