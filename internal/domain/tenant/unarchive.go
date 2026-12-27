package tenant

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/store"
)

// M17-07 (ADR 0052 K3 and its sub-decisions #3a and #3b, user decision 2026-12-09): the archive's last working day
// and its way back. ADR 0010's §2 ("no way back inside the product") changed here; its §1 (a deactivation revokes
// nothing) did not -- see the ADR's M17-07 note.

// ActionEmployeeUnarchived is the trail row of an unarchive: the actor, the person as target, and counts only.
const ActionEmployeeUnarchived = "employee.unarchived"

var (
	// ErrTerminationDate: the last working day is not a day the card holds (before 1900, or no calendar day).
	ErrTerminationDate = errors.New("tenant: the last working day is not a valid date")
	// ErrTerminationInFuture: the archive takes effect now, so its last working day is today or earlier.
	ErrTerminationInFuture = errors.New("tenant: the last working day cannot be after today")
	// ErrTerminationBeforeHire: a last working day before the hire date is an inverted employment window, which
	// HR-REF's payroll predicate would still count in (the M17-09 hand-off).
	ErrTerminationBeforeHire = errors.New("tenant: the last working day cannot be before the hire date")

	// ErrNotArchived: the person is not archived (any more) -- a second press, or a stale page. Nothing is written.
	ErrNotArchived = errors.New("tenant: the employee is not archived")
	// ErrUnarchiveExternalRef (#3b): an integration-managed row (external_ref set) is not brought back from the
	// panel; the integration rehires with a new row under the same reference (K-25).
	ErrUnarchiveExternalRef = errors.New("tenant: an employee managed by an integration is not unarchived from the panel")
	// ErrUnarchiveEmailTaken: another live row holds the person's address now (employees_tenant_email_key, K-24).
	ErrUnarchiveEmailTaken = errors.New("tenant: another employee uses this address now")
	// ErrUnarchiveExternalRefTaken: another live row holds the person's reference now
	// (employees_tenant_external_ref_key) -- #3b's belt, reached only if the refusal above is bypassed.
	ErrUnarchiveExternalRefTaken = errors.New("tenant: another employee uses this integration reference now")
	// ErrUnarchiveAnonymised (Q13 S6): the person was anonymised (00181); a nameless row does not come back as a live
	// person -- the business adds them again as a new person. employees_anonymised_stays_archived is the refusal.
	ErrUnarchiveAnonymised = errors.New("tenant: an anonymised employee is not brought back from the archive")
)

// The two partial unique keys a returning row can collide with (00037 for both: WHERE status <> 'deactivated').
const (
	employeeEmailKey       = "employees_tenant_email_key"
	employeeExternalRefKey = "employees_tenant_external_ref_key"
)

// unarchiveAttempts bounds the 40P01 retry (the revokes take the same locks as SignOutPhones's, whose rule this is).
const unarchiveAttempts = signOutAttempts

// UnarchiveCommand brings one archived person back.
type UnarchiveCommand struct {
	TenantID   uuid.UUID
	EmployeeID uuid.UUID
	// ActorID is the admin of the verified panel session, never the request's.
	ActorID uuid.UUID
	// Actor is the same admin (adminauth.Actor in production): the statement clears termination_date (00132's
	// protected field) and leaves 'deactivated' (00137's check), so the transaction is marked first.
	Actor CardActor
}

// Unarchived is what the unarchive cancelled, counted. Each is what the statement changed, not what existed.
type Unarchived struct {
	Sessions           int
	AppDevices         int
	Invites            int
	ActivationRequests int
	InviteRequests     int
	// M16-51 (Q13-S2): the person's app password removed (0 or 1) and their live password links revoked -- in
	// Anonymise's answer, every link row deleted.
	StaffAppSignIns int
	StaffAppLinks   int
}

// unarchiveDetail is the trail row's payload: counts only -- no name, no address, no id of a session, device,
// invitation or request, no token or code (CLAUDE.md §7; the card's criterion).
type unarchiveDetail struct {
	SessionsRevoked             int `json:"sessions_revoked"`
	AppDevicesRevoked           int `json:"app_devices_revoked"`
	InvitesCancelled            int `json:"invites_cancelled"`
	ActivationRequestsWithdrawn int `json:"activation_requests_withdrawn"`
	InviteRequestsRemoved       int `json:"invite_requests_removed"`
	StaffPasswordsRemoved       int `json:"staff_passwords_removed"`
	StaffPasswordLinksRevoked   int `json:"staff_password_links_revoked"`
}

// Unarchive brings an archived person back as 'invited' and cuts every old bond, in ONE transaction with the
// employee row locked (#3a: "hepsi iptal"):
//
//  1. status 'deactivated' -> 'invited', termination_date cleared, the billing stamps kept (UnarchiveEmployee; 00138);
//  2. every live tap session revoked -- the old phone's next tap goes to activation and writes nothing (ADR 0010's
//     T59 measure);
//  3. every live app device revoked (and its nonces);
//  4. every invitation that could still be spent cancelled -- the old code and the old consent binding are dead;
//  5. each cancelled invitation's open approval request withdrawn. An APPROVED but uncollected request is not
//     withdrawn by (5): it dies with its invitation, because collecting it consumes the invitation in the same
//     transaction (CollectActivationApproval) and a cancelled invitation cannot be consumed;
//  6. a queued invitation request (invite_requests, K-17) deleted: the worker reads the status first, and a request
//     deferred across the archive would mint and mail a link once the person reads 'invited' again;
//  7. the person's app password deleted and every live password link revoked (M16-51's card, "M17-07'den devir";
//     Q13-S2): a password or a link from before the archive opens nothing;
//  8. the trail row, counts only.
//
// Any failure rolls back all eight: nothing is half-cancelled. The person comes back through a NEW invitation and
// the unchanged activation flow (ADR 0026's M17-07 note), and sets a new password through a new link.
//
// The order matters for one thing: the employee row is locked FIRST (refuseOwnLinkedRow), so a concurrent
// invitation writer -- which gates on the status -- waits and then sees 'invited' with every old bond already gone.
func (s *Staff) Unarchive(ctx context.Context, c UnarchiveCommand) (Unarchived, error) {
	if err := requireIDs(c.TenantID, c.EmployeeID, c.ActorID); err != nil {
		return Unarchived{}, err
	}
	if err := unitActor(c.Actor, c.TenantID, c.ActorID); err != nil {
		return Unarchived{}, err
	}
	var (
		out Unarchived
		err error
	)
	for attempt := 1; ; attempt++ {
		out, err = s.unarchiveOnce(ctx, c)
		if !isDeadlock(err) || attempt == unarchiveAttempts {
			break
		}
		// The whole transaction was rolled back, so the next try starts from nothing.
		s.log.Warn("employee unarchive deadlocked; retrying", "employee_id", c.EmployeeID, "attempt", attempt)
	}
	if err != nil {
		return Unarchived{}, wrap("unarchive", err)
	}
	// Ids and counts only (§7).
	s.log.Info("employee unarchived",
		"employee_id", c.EmployeeID, "actor_id", c.ActorID,
		"sessions_revoked", out.Sessions, "app_devices_revoked", out.AppDevices,
		"invites_cancelled", out.Invites, "activation_requests_withdrawn", out.ActivationRequests,
		"invite_requests_removed", out.InviteRequests,
		"staff_app_signins_removed", out.StaffAppSignIns, "staff_app_links_revoked", out.StaffAppLinks)
	return out, nil
}

func (s *Staff) unarchiveOnce(ctx context.Context, c UnarchiveCommand) (Unarchived, error) {
	var out Unarchived
	err := s.data.WithTenant(ctx, c.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := store.New(tx)
		if err := c.Actor.Mark(ctx, tx); err != nil {
			return fmt.Errorf("%w: %w", ErrNoCardActor, err)
		}
		// ADR 0037 (M17-49): a manager does not unarchive the row linked to their own login; an owner may. This
		// locks the row (FOR NO KEY UPDATE) for the rest of the transaction.
		if err := refuseOwnLinkedRow(ctx, q, c.TenantID, c.ActorID, c.EmployeeID); err != nil {
			return err
		}
		who, err := q.GetPanelEmployeeForAction(ctx, store.GetPanelEmployeeForActionParams{
			TenantID: c.TenantID,
			ID:       c.EmployeeID,
		})
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrUnknownEmployee
			}
			return fmt.Errorf("load employee: %w", err)
		}
		if who.Status != statusDeactivated {
			return ErrNotArchived
		}
		// Q13 S6: the marker before the integration's rule -- an anonymised row with no home venue carries the
		// placeholder reference 'deleted-<id>', and its answer is "this person was anonymised", not "your connected
		// system manages them". 00181's CHECK refuses the write below as well (unarchiveWriteErr reads it by name).
		if who.Anonymised {
			return ErrUnarchiveAnonymised
		}
		if who.ExternalRef != nil {
			return ErrUnarchiveExternalRef
		}
		if _, err := q.UnarchiveEmployee(ctx, store.UnarchiveEmployeeParams{TenantID: c.TenantID, ID: c.EmployeeID}); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotArchived
			}
			return unarchiveWriteErr(err)
		}
		cut, err := cutOldBonds(ctx, q, c.TenantID, c.EmployeeID)
		if err != nil {
			return err
		}
		// M16-51 (Q13-S2): the app password and its live links are cut here, outside cutOldBonds -- Anonymise (Q13 S6)
		// shares cutOldBonds but deletes every link row instead of revoking the live ones (anonymise.go).
		passwords, err := q.DeleteEmployeePasswordForUnarchive(ctx, store.DeleteEmployeePasswordForUnarchiveParams{
			TenantID: c.TenantID, EmployeeID: c.EmployeeID,
		})
		if err != nil {
			return fmt.Errorf("remove the app sign-in: %w", err)
		}
		links, err := q.RevokeLiveStaffPasswordLinksForUnarchive(ctx, store.RevokeLiveStaffPasswordLinksForUnarchiveParams{
			TenantID: c.TenantID, EmployeeID: c.EmployeeID,
		})
		if err != nil {
			return fmt.Errorf("revoke the app sign-in links: %w", err)
		}
		out = cut
		out.StaffAppSignIns, out.StaffAppLinks = int(passwords), int(links)
		// The trail shares the whole act's fate: if it cannot be written, nothing above happened.
		_, err = s.trail.RecordTx(ctx, tx, audit.Event{
			TenantID: c.TenantID,
			ActorID:  &c.ActorID,
			Action:   ActionEmployeeUnarchived,
			Target:   c.EmployeeID.String(),
			Detail: unarchiveDetail{
				SessionsRevoked: out.Sessions, AppDevicesRevoked: out.AppDevices, InvitesCancelled: out.Invites,
				ActivationRequestsWithdrawn: out.ActivationRequests, InviteRequestsRemoved: out.InviteRequests,
				StaffPasswordsRemoved: out.StaffAppSignIns, StaffPasswordLinksRevoked: out.StaffAppLinks,
			},
		})
		return err
	})
	return out, err
}

// cutOldBonds is steps 2-6 of Unarchive, shared with Anonymise (Q13 S6): every live tap session and app device of the
// person revoked, every invitation that could still be spent cancelled with its open approval requests, and a queued
// invitation request deleted -- counted, never named. It runs inside the caller's transaction, after the employee row
// is locked; any failure rolls the caller's whole act back.
func cutOldBonds(ctx context.Context, q *store.Queries, tenantID, employeeID uuid.UUID) (Unarchived, error) {
	sessions, err := q.RevokeSessionsForEmployee(ctx, store.RevokeSessionsForEmployeeParams{
		TenantID: tenantID, EmployeeID: employeeID,
	})
	if err != nil {
		return Unarchived{}, fmt.Errorf("revoke sessions: %w", err)
	}
	devices, err := q.RevokeAppDevicesForEmployee(ctx, store.RevokeAppDevicesForEmployeeParams{
		TenantID: tenantID, EmployeeID: employeeID,
	})
	if err != nil {
		return Unarchived{}, fmt.Errorf("revoke app devices: %w", err)
	}
	invites, err := q.CancelPendingInvitesForEmployee(ctx, store.CancelPendingInvitesForEmployeeParams{
		TenantID: tenantID, EmployeeID: employeeID,
	})
	if err != nil {
		return Unarchived{}, fmt.Errorf("cancel invitations: %w", err)
	}
	var withdrawn int64
	for _, inviteID := range invites {
		n, err := q.WithdrawOpenActivationRequests(ctx, store.WithdrawOpenActivationRequestsParams{
			TenantID: tenantID, InviteID: inviteID,
		})
		if err != nil {
			return Unarchived{}, fmt.Errorf("withdraw approval requests: %w", err)
		}
		withdrawn += n
	}
	queued, err := q.DeleteInviteRequest(ctx, store.DeleteInviteRequestParams{
		TenantID: tenantID, EmployeeID: employeeID,
	})
	if err != nil {
		return Unarchived{}, fmt.Errorf("remove the queued invitation: %w", err)
	}
	return Unarchived{
		Sessions: len(sessions), AppDevices: len(devices), Invites: len(invites),
		ActivationRequests: int(withdrawn), InviteRequests: int(queued),
	}, nil
}

// unarchiveWriteErr names the database's refusals of the returning row by constraint, never by message: a 23505
// on the address or the reference key becomes its sentence, 00181's CHECK on an anonymised row its own refusal, anything
// else stays an error (the panel's 503).
func unarchiveWriteErr(err error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23514" && pg.ConstraintName == anonymisedStaysArchived {
		return ErrUnarchiveAnonymised
	}
	if errors.As(err, &pg) && pg.Code == "23505" {
		switch pg.ConstraintName {
		case employeeEmailKey:
			return ErrUnarchiveEmailTaken
		case employeeExternalRefKey:
			return ErrUnarchiveExternalRefTaken
		}
	}
	return fmt.Errorf("unarchive: %w", err)
}
