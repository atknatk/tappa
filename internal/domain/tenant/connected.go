package tenant

// connected.go -- the business's connection to its system of record, as the panel sees it: the panel's one name for
// that system (M17-47 choice 7) and the panel's read of the operator's mark (M17-55). Both live here, beside the
// connection's other readers (EmploymentOpen), because the pages that draw them -- the Work Hours lock band and the
// Work Hours and Overtime pages (internal/handler, through internal/domain/workhours), the card's Work hours section and
// the shift plan's log (internal/domain/shifts) -- import this package and none is imported by it.

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/store"
)

// ConnectedSystemLabel is the panel's name for the connected system where a member's name would stand: an event the
// connected system wrote through /v1 names no panel member (00176: a week lock's actor_id is NULL for source 'api'), so
// the panel names the system instead. USER-approved 2026-12-26 (text page; M17-47 choice 7, skill tappa-brand).
const ConnectedSystemLabel = "Connected system"

// Connected reports whether the operator marked the business connected to its system of record (M17-42's mark,
// tenants.rms_connected_at, migration 00166) -- the panel's read of the mark (M17-55, U9): on a connected business the
// Work Hours and Overtime pages, the card's Work hours section and the work-hours files say that the figures there
// are for information. One plain read in its own transaction (GetTenantRMSConnected), as each of those pages' reads is
// its own; a business with no row is an error, never "not connected" -- the page answers its failure, the sentence is
// never drawn or dropped by a guess.
//
// M17-54 reads it too, through the same Connection option (internal/handler/rmsowned.go): to draw the connected
// system's fields read only (the card's employment fields and pay type, the move's venues, a venue's name) and to
// refuse their presses early. Its policy on a failure is its own: it draws the fields open and refuses nothing early,
// because the write's own transaction reads the mark again (rmsConnectedTx) and refuses there.
func (s *Staff) Connected(ctx context.Context, tenantID uuid.UUID) (bool, error) {
	if tenantID == uuid.Nil {
		return false, errors.New("tenant: tenant id is required")
	}
	var connected bool
	err := s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		connected, err = store.New(tx).GetTenantRMSConnected(ctx, tenantID)
		return err
	})
	if err != nil {
		return false, wrap("connected", err)
	}
	return connected, nil
}
