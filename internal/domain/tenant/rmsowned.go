package tenant

// rmsowned.go -- M17-54 (docs/plan/m17-ik.md M17-54, the user's U8 of 2026-12-26; ADR 0054 D1): on a business the
// operator marked connected to its RMS (00166's tenants.rms_connected_at), the panel no longer writes the fields /v1
// writes, on a row /v1 can reach -- a person or a venue with an external_ref. Field by field:
//
//	employment_type, registration_status, fixed_hours, standard_hours_per_day, hire_date   closed (writeEmployment)
//	the dated pay type                                                                    closed (SetPayType)
//	a move to ANOTHER venue that has a ref                                                closed (Move)
//	a venue's name                                                                        closed (SaveVenue)
//
// Everything else is written as before: the department at the same venue, a move to a venue with no ref (no /v1
// writer can name it), the position, the company, the default pay type, the venue's evidence and its removal, the
// plaques, the personal fields, the day cutoff, annual leave, the refs themselves, and -- the user's U8-a -- the
// name, the address and the archive. A row with no ref, and a business that is not connected, are untouched.
//
// THE READ IS IN THE WRITE'S OWN TRANSACTION (choice 5): the row's ref comes from the row the writer holds (or reads
// right after its own serialising lock), the mark from GetTenantRMSConnected's statement -- M17-43's read, no second
// query. THE RACE IS A NAMED COST (choice 6, S1 -- no FOR SHARE): a mark the operator commits after this read lets
// that one panel write through; the next is refused, and the RMS's next PUT writes the field again (`dc kararı` 10
// (i), "replaces"). 00179's belt reads the mark again at the row's own statement, so the window is the statement's.
//
// THE ESCAPE (U8-c, named cost): the owner removes a ref (the ref writers stay open, ChangeExternalRef) and the row is
// the panel's again; /v1 cannot reach it any more. The removal is owner-only and on the trail.

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/store"
)

// ErrRMSOwned (M17-54): the field is written by the business's connected system on this row (a connected business, a
// row with an external ref); the panel writes nothing. A fact of the row, not of the actor: it comes before the
// own-card refusal (choice 8), and an owner gets it too.
var ErrRMSOwned = errors.New("tenant: this field comes from the business's connected system")

// RMSConnected is the panel's read of the connection mark for drawing a page (M17-54 choice 5): its own transaction,
// GetTenantRMSConnected's statement. A failure is an error; the page then draws the fields open and the write's own
// read refuses -- nothing reads a failure as "not connected" for a write.
func (s *Staff) RMSConnected(ctx context.Context, tenantID uuid.UUID) (bool, error) {
	if tenantID == uuid.Nil {
		return false, errors.New("tenant: tenant id is required")
	}
	var on bool
	err := s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		on, err = rmsConnectedTx(ctx, store.New(tx), tenantID)
		return err
	})
	if err != nil {
		return false, fmt.Errorf("tenant: read the connection mark: %w", err)
	}
	return on, nil
}

// rmsConnectedTx reads the mark inside a write's transaction. No row (a business RLS hides) is an error, never "not
// connected".
func rmsConnectedTx(ctx context.Context, q *store.Queries, tenantID uuid.UUID) (bool, error) {
	on, err := q.GetTenantRMSConnected(ctx, tenantID)
	if err != nil {
		return false, fmt.Errorf("read the connection mark: %w", err)
	}
	return on, nil
}

// refuseRMSOwned is the gate (choice 1): ErrRMSOwned when the row has a ref and the business is connected. A row with
// no ref reads no mark.
func refuseRMSOwned(ctx context.Context, q *store.Queries, tenantID uuid.UUID, ref *string) error {
	if ref == nil || *ref == "" {
		return nil
	}
	on, err := rmsConnectedTx(ctx, q, tenantID)
	if err != nil {
		return err
	}
	if on {
		return ErrRMSOwned
	}
	return nil
}

// refuseRMSMove is the move's gate (choice 3): a person with a ref, in a connected business, is not moved by the panel
// to another venue that has a ref -- the RMS places them there with PUT /v1/employees/{ref}'s locationRef. Their own
// profile venue (a department change) and a venue with no ref (no /v1 writer can name it) stay open; so does a person
// with no profile venue (K-14) moved to a venue with no ref. The target's ref is a plain read: a venue that does not
// resolve is left to MoveEmployee's own refusal (ErrUnknownPlacement).
func refuseRMSMove(ctx context.Context, q *store.Queries, c MoveCommand) error {
	row, err := q.LockEmployeeForExternalRefChange(ctx, store.LockEmployeeForExternalRefChangeParams{
		TenantID: c.TenantID, ID: c.EmployeeID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // the person's own answer comes later (ErrUnknownEmployee)
	}
	if err != nil {
		return fmt.Errorf("move: lock the row: %w", err)
	}
	if row.ExternalRef == nil || *row.ExternalRef == "" {
		return nil
	}
	if row.LocationID != nil && *row.LocationID == c.LocationID {
		return nil
	}
	target, err := q.GetPanelLocation(ctx, store.GetPanelLocationParams{TenantID: c.TenantID, ID: c.LocationID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("move: read the venue: %w", err)
	}
	return refuseRMSOwned(ctx, q, c.TenantID, target.ExternalRef)
}

// rmsBelt names 00179's refusal (42501, "connected system") as ErrRMSOwned: the database's second wall, reached only
// if a Go gate is lost.
func rmsBelt(err error) error {
	if errors.Is(err, ErrRMSOwned) {
		return err
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "42501" && strings.Contains(pg.Message, "connected system") {
		return fmt.Errorf("%w: %w", ErrRMSOwned, err)
	}
	return err
}
