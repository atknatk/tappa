package handler

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/domain/workhours/grid"
)

// logErrClass is a failure's class for the log (M17-40 Kabul 11: "the error only by its class"): an error's text can
// carry what a reader read -- a person's name, a figure, a venue's name -- so the line names the cancellation, the
// deadline, the read cap, a Postgres SQLSTATE, a failed connection, or the innermost error's type, never a message.
// A Postgres error inside a connection failure (an authentication refusal) keeps its SQLSTATE: it says more.
func logErrClass(err error) string {
	var pg *pgconn.PgError
	var conn *pgconn.ConnectError
	switch {
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "deadline"
	case errors.Is(err, grid.ErrTooMany):
		return "too_many"
	case errors.As(err, &pg):
		return "sqlstate_" + pg.Code
	case errors.As(err, &conn):
		return "connect"
	}
	return fmt.Sprintf("%T", innermost(err))
}

// innermostDepth bounds the unwrap walk: a chain is a handful of wrappers deep, and a joined error's tree is walked
// by its first member only, so the walk is a line; the bound keeps a malformed chain from holding the log line.
const innermostDepth = 32

// innermost is the error at the bottom of err's chain -- the type a %T of the outermost wrapper (nearly always
// *fmt.wrapError) hides. A joined error is followed through its first member.
func innermost(err error) error {
	for range innermostDepth {
		var next error
		switch u := err.(type) {
		case interface{ Unwrap() error }:
			next = u.Unwrap()
		case interface{ Unwrap() []error }:
			if errs := u.Unwrap(); len(errs) > 0 {
				next = errs[0]
			}
		}
		if next == nil {
			return err
		}
		err = next
	}
	return err
}
