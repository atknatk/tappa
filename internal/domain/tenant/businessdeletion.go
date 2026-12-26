package tenant

// businessdeletion.go -- an owner asks to DELETE THEIR BUSINESS (M16-55; ADR 0051 §2.9.4-§2.9.5; Apple
// 5.1.1(v), K-A).
//
// 🔴 WHAT IT IS, STATED: a REQUEST. Nothing of the business is deleted or anonymised here -- the
// platform operator approves the request (and suspends the business, ADR 0025) through op_*, and the
// erasure of the personal data is M16-61's. What happens, in ONE transaction of the business's own
// (tappa_app, SET LOCAL app.tenant_id):
//  1. the requesting owner is re-read under FOR SHARE: still an ACTIVE OWNER of this business (the
//     proof is up to ten minutes old -- the page's step cookie);
//  2. the business's name the person typed is compared with the stored one (trimmed, case-folded);
//  3. the request row -- confirm_to the owner's own address (§2.9.10) -- unless one is already OPEN,
//     in which case NOTHING is written and the answer is the same (Repeat): no second row, no notice;
//  4. the tenant's 'tenant.deletion_requested' trail row;
//  5. the requesting owner's live panel sessions IN THIS BUSINESS are revoked
//     (RevokeAdminSessionsForAdmin). Nobody else's: not the other owners', not the staff's, not the
//     person's sessions in their other businesses -- identity_revoke_sessions is NOT used (§2.9.5,
//     B4-O2: it needs a live session's digest and signs the person out of every business).
// A suspended business's owner may ask too: nothing here reads the suspension (the request is not a
// panel write -- ADR 0025's gate guards the panel, not this page).

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/store"
)

// ActionTenantDeletionRequested is the trail row of an owner's request to delete the business.
const ActionTenantDeletionRequested = "tenant.deletion_requested"

// businessOwnerRole is admin_users.role's owner: only an owner asks for the business to be deleted.
const businessOwnerRole = "owner"

// The request's refusals. Each is decided before anything is written.
var (
	// ErrNotOwnerAnyMore: the requesting row is no longer an active owner of the business (disabled,
	// demoted, or not this business's) -- the page answers as for a step that expired.
	ErrNotOwnerAnyMore = errors.New("tenant: the requester is not an active owner of the business")
	// ErrBusinessNameMismatch: the typed name is not the business's.
	ErrBusinessNameMismatch = errors.New("tenant: the typed business name does not match")
)

// BusinessDeletionAsk is one request: which business, which owner (the proven admin_users row) and
// the name they typed.
type BusinessDeletionAsk struct {
	TenantID, AdminUserID uuid.UUID
	TypedName             string
}

// BusinessDeletionAsked is what the request did -- ids and counts only (§7), never the address.
type BusinessDeletionAsked struct {
	// RequestID is the new request's id; uuid.Nil on a Repeat.
	RequestID uuid.UUID
	// Repeat says a request was already open: nothing was written and nobody must be told again.
	Repeat bool
	// Sessions is how many of the owner's panel sessions in this business were revoked.
	Sessions int
	// TenantName and TenantVerified are for the notices (names only for a VIES-verified business).
	TenantName     string
	TenantVerified bool
	// Timezone is the business's zone name (the notices print the day in it).
	Timezone string
	// At is when the transaction committed, read on this server's clock after it.
	At time.Time
}

type businessDeletionDetail struct {
	RequestID       string `json:"request_id"`
	RevokedSessions int    `json:"revoked_sessions"`
}

// BusinessDeletions writes an owner's request to delete their business. Dependencies are explicit (§7).
type BusinessDeletions struct {
	data  Database
	trail Trail
	log   *slog.Logger
}

// NewBusinessDeletions wires it; a nil database or trail is refused (NewStaff's reason: a request with
// no trail row is the state the card exists to prevent).
func NewBusinessDeletions(data Database, trail Trail, log *slog.Logger) (*BusinessDeletions, error) {
	switch {
	case data == nil:
		return nil, errors.New("tenant: nil database")
	case trail == nil:
		return nil, errors.New("tenant: nil audit trail")
	}
	if log == nil {
		log = slog.Default()
	}
	return &BusinessDeletions{data: data, trail: trail, log: log}, nil
}

// SameBusinessName reports whether typed names the business: both trimmed, compared case-insensitively.
// An empty typed name never matches.
func SameBusinessName(stored, typed string) bool {
	typed = strings.TrimSpace(typed)
	return typed != "" && strings.EqualFold(strings.TrimSpace(stored), typed)
}

// Request writes the request (see the file's header). ErrNotOwnerAnyMore and ErrBusinessNameMismatch are
// its two refusals, each with nothing written (the mismatch answers the business's name, TenantName, with
// it); any other error is the database's.
func (b *BusinessDeletions) Request(ctx context.Context, a BusinessDeletionAsk) (BusinessDeletionAsked, error) {
	if a.TenantID == uuid.Nil || a.AdminUserID == uuid.Nil {
		return BusinessDeletionAsked{}, ErrNotOwnerAnyMore
	}
	var out BusinessDeletionAsked
	err := b.data.WithTenant(ctx, a.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := store.New(tx)
		who, err := q.GetBusinessDeletionOwner(ctx, store.GetBusinessDeletionOwnerParams{AdminUserID: a.AdminUserID, TenantID: a.TenantID})
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotOwnerAnyMore
			}
			return fmt.Errorf("load the owner: %w", err)
		}
		if who.Role != businessOwnerRole || who.Status != "active" || who.Email == nil || *who.Email == "" {
			return ErrNotOwnerAnyMore
		}
		out.TenantName = who.TenantName
		if !SameBusinessName(who.TenantName, a.TypedName) {
			return ErrBusinessNameMismatch
		}
		out.TenantName, out.TenantVerified, out.Timezone = who.TenantName, who.VatVerified != nil && *who.VatVerified, who.Timezone
		row, err := q.InsertBusinessDeletionRequest(ctx, store.InsertBusinessDeletionRequestParams{
			TenantID: a.TenantID, RequestedBy: a.AdminUserID, ConfirmTo: who.Email,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			out.Repeat = true
			return nil
		}
		if err != nil {
			return fmt.Errorf("insert the request: %w", err)
		}
		out.RequestID = row.ID
		revoked, err := q.RevokeAdminSessionsForAdmin(ctx, store.RevokeAdminSessionsForAdminParams{TenantID: a.TenantID, AdminUserID: a.AdminUserID})
		if err != nil {
			return fmt.Errorf("revoke the owner's sessions: %w", err)
		}
		out.Sessions = len(revoked)
		actor := a.AdminUserID
		_, err = b.trail.RecordTx(ctx, tx, audit.Event{
			TenantID: a.TenantID,
			ActorID:  &actor,
			Action:   ActionTenantDeletionRequested,
			Target:   row.ID.String(),
			Detail:   businessDeletionDetail{RequestID: row.ID.String(), RevokedSessions: out.Sessions},
		})
		if err != nil {
			return fmt.Errorf("trail the request: %w", err)
		}
		return nil
	})
	out.At = time.Now()
	switch {
	case errors.Is(err, ErrBusinessNameMismatch):
		// The business's name goes back with the refusal: the requester is its active owner (read just
		// before), so the form can name the business they chose again.
		return BusinessDeletionAsked{TenantName: out.TenantName}, err
	case errors.Is(err, ErrNotOwnerAnyMore):
		return BusinessDeletionAsked{}, err
	case err != nil:
		return BusinessDeletionAsked{}, fmt.Errorf("tenant: business deletion request: %w", err)
	}
	if out.Repeat {
		b.log.Info("an owner asked again to delete the business; the open request stands", "tenant_id", a.TenantID, "admin_user_id", a.AdminUserID)
		return out, nil
	}
	b.log.Info("an owner asked to delete the business", "tenant_id", a.TenantID, "admin_user_id", a.AdminUserID,
		"request_id", out.RequestID, "sessions_revoked", out.Sessions)
	return out, nil
}
