package grid

import (
	"context"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/overtime"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
)

// Credits is the overtime reader's credit source (M17-38 choice 1), on the consumer side (CLAUDE.md §7). Its one
// producer is internal/domain/leave's Service.Credits, wired in cmd/tappa: grid does not import leave, and leave
// imports workhours and worklock, so the reader can live in neither of those. It reads through q, the caller's
// transaction, so the week lock's freezer can count the same credit in the lock's transaction (choice 10).
//
// THE VIEW IS THE CALLER'S: every venue (T9 (a)) or the viewer's (T9 (b)) -- an open question; the producer applies
// whichever it is given.
type Credits interface {
	Credits(ctx context.Context, q *store.Queries, tenantID uuid.UUID, view permission.View, people []uuid.UUID, days workweek.Range) (overtime.Book, error)
}
