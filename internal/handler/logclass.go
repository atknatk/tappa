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
// deadline, the read cap, a Postgres SQLSTATE, or the error's type, never its message.
func logErrClass(err error) string {
	var pg *pgconn.PgError
	switch {
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "deadline"
	case errors.Is(err, grid.ErrTooMany):
		return "too_many"
	case errors.As(err, &pg):
		return "sqlstate_" + pg.Code
	}
	return fmt.Sprintf("%T", err)
}
