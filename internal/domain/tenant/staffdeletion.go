package tenant

// staffdeletion.go -- "Delete my account" from the staff app (M16-37; Apple 5.1.1(v), GDPR Art. 17).
//
// 🔴 WHAT IT IS, STATED: a REQUEST to the employer, plus "signed out everywhere". The person's
// clock-in records are legal records the employer controls (§4.3: transactions are never deleted),
// so nothing of them is touched: not transactions, not punch_claims, not audit_log, not the
// employees row (neither deleted nor deactivated -- ADR 0010). What happens, in ONE transaction:
// every live browser session and app device of the person is revoked (SignOutPhones' order:
// sessions, then devices, then their nonces), and one trail row says the person asked. The panel's
// employee card reads that row ("Asked to delete their account on …"), and the owners are e-mailed off
// the request path (internal/handler's ownerNotices) from what this returns.
//
// 🔴 AND THE APP PASSWORD GOES, IN THE SAME TRANSACTION (M16-52, ADR 0051 §2.9.1, [A3-N12], [B3-N-M2]): the
// person's employee_passwords row and every employee_password_links row of theirs are deleted,
// employees.app_signin_revoked_at is stamped, and every pending invitation a PASSWORD SIGN-IN issued is
// cancelled (CancelPendingPasswordInvitesForEmployee). So after "Delete my account" the password signs
// nobody in, no link is sent, and a code the password bought a moment before cannot finish setting up a
// phone -- the consuming statement refuses a password code while the revocation stands. An EMPLOYER's
// invitation is untouched: a new one, completed at a plaque, is the way back (it clears the revocation).
// This holds for a deactivated person too (their credentials stay, their password does not).
//
// A DEACTIVATED PERSON keeps their credentials (T59's rule, ErrSignOutDeactivated's reason: their
// attempts must stay refused-and-recorded, §5 row 4); the request is still trailed, so it still
// reaches the employer.
//
// 🔴 AND SO THEY CAN ASK AGAIN, AND AGAIN: their device still signs. Each request would write a trail
// row and hand the owners a notice -- one row per owner, and a slot of the process-wide notice queue
// another business's real notice may need. So a deactivated person's repeat inside
// DeletionRepeatWindow is answered as done and writes NOTHING (Repeat): the request already reached
// the employer. The check runs under a per-person advisory lock taken first in the transaction
// (LockEmployeeForDeletionRequest), so two concurrent requests cannot both read "not yet".
// An ACTIVE person's request is unchanged: it revokes the device it came on, so a repeat needs a new
// activation first, and that new device is exactly what the repeat must sign out.

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/store"
)

// ActionEmployeeDeletionRequested is the trail row of a person's own deletion request.
const ActionEmployeeDeletionRequested = "employee.deletion_requested"

// DeletionRepeatWindow is how long a deactivated person's request stands for their repeats: one
// trail row and one owners' notice a day, at most.
const DeletionRepeatWindow = 24 * time.Hour

// DeletionRequest is who asked, from which device (the signed request's).
type DeletionRequest struct {
	TenantID, EmployeeID, AppDeviceID uuid.UUID
}

// DeletionRequested is what the request closed (counts only, §7) and what the owners' notice says
// about it (M16-37): the person's name, the business's zone and when it was recorded. No address.
type DeletionRequested struct {
	Sessions, AppDevices int
	// PasswordRemoved says the person had an app password and it was deleted; PasswordInvites is how
	// many pending password-sign-in invitations were cancelled (M16-52).
	PasswordRemoved bool
	PasswordInvites int
	// Deactivated says the person was deactivated, so nothing was revoked.
	Deactivated bool
	// Repeat says a deactivated person asked again inside DeletionRepeatWindow: nothing was written,
	// and the owners must not be told again.
	Repeat bool
	// EmployeeName is the person's name as the business stores it; Timezone the business's zone name
	// (tenants.timezone, read in the same transaction); At the moment the transaction committed, read
	// on this server's clock after it.
	EmployeeName string
	Timezone     string
	At           time.Time
}

type deletionDetail struct {
	AppDeviceID     string `json:"app_device_id"`
	RevokedSessions int    `json:"revoked_sessions"`
	RevokedDevices  int    `json:"revoked_devices"`
	Deactivated     bool   `json:"deactivated"`
	// M16-52: whether an app password was removed, and how many pending password-sign-in invitations
	// were cancelled. Counts and a flag only (§7).
	PasswordRemoved          bool `json:"password_removed"`
	CancelledPasswordInvites int  `json:"cancelled_password_invites"`
}

// RequestDeletion revokes the person's credentials (unless deactivated) and trails the request,
// in one transaction; a deadlock is retried as a whole (SignOutPhones' rule).
func (s *Staff) RequestDeletion(ctx context.Context, r DeletionRequest) (DeletionRequested, error) {
	if err := requireIDs(r.TenantID, r.EmployeeID, r.AppDeviceID); err != nil {
		return DeletionRequested{}, err
	}
	var (
		out DeletionRequested
		err error
	)
	for attempt := 1; ; attempt++ {
		out, err = s.requestDeletionOnce(ctx, r)
		if !isDeadlock(err) || attempt == signOutAttempts {
			break
		}
		s.log.Warn("employee deletion request deadlocked; retrying", "employee_id", r.EmployeeID, "attempt", attempt)
	}
	if errors.Is(err, ErrUnknownEmployee) {
		return DeletionRequested{}, err
	}
	if err != nil {
		return DeletionRequested{}, fmt.Errorf("tenant: deletion request: %w", err)
	}
	if out.Repeat {
		s.log.Info("employee asked again to delete their account; the earlier request stands",
			"employee_id", r.EmployeeID, "deactivated", out.Deactivated)
		return out, nil
	}
	s.log.Info("employee asked to delete their account",
		"employee_id", r.EmployeeID, "sessions_revoked", out.Sessions, "app_devices_revoked", out.AppDevices, "deactivated", out.Deactivated)
	return out, nil
}

func (s *Staff) requestDeletionOnce(ctx context.Context, r DeletionRequest) (DeletionRequested, error) {
	var out DeletionRequested
	err := s.data.WithTenant(ctx, r.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := store.New(tx)
		// FIRST, before any row lock: the repeat rule's read-then-decide is serial per person.
		if _, err := q.LockEmployeeForDeletionRequest(ctx, store.LockEmployeeForDeletionRequestParams{
			TenantID: r.TenantID, EmployeeID: r.EmployeeID,
		}); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrUnknownEmployee
			}
			return fmt.Errorf("lock deletion request: %w", err)
		}
		who, err := q.GetPanelEmployeeForAction(ctx, store.GetPanelEmployeeForActionParams{TenantID: r.TenantID, ID: r.EmployeeID})
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrUnknownEmployee
			}
			return fmt.Errorf("load employee: %w", err)
		}
		clock, err := q.GetTenantClock(ctx, r.TenantID)
		if err != nil {
			return fmt.Errorf("load business zone: %w", err)
		}
		out = DeletionRequested{Deactivated: who.Status == statusDeactivated, EmployeeName: who.FullName, Timezone: clock.Timezone}
		if out.Deactivated {
			recent, err := q.RecentDeletionRequestExists(ctx, store.RecentDeletionRequestExistsParams{
				TenantID: r.TenantID, EmployeeTarget: r.EmployeeID.String(), WindowSeconds: int32(DeletionRepeatWindow / time.Second),
			})
			if err != nil {
				return fmt.Errorf("read earlier deletion request: %w", err)
			}
			if recent {
				out.Repeat = true
				return nil
			}
			if s.afterDeletionChecked != nil {
				s.afterDeletionChecked(ctx)
			}
		} else {
			sessions, err := q.RevokeSessionsForEmployee(ctx, store.RevokeSessionsForEmployeeParams{TenantID: r.TenantID, EmployeeID: r.EmployeeID})
			if err != nil {
				return fmt.Errorf("revoke sessions: %w", err)
			}
			devices, err := q.RevokeAppDevicesForEmployee(ctx, store.RevokeAppDevicesForEmployeeParams{TenantID: r.TenantID, EmployeeID: r.EmployeeID})
			if err != nil {
				return fmt.Errorf("revoke app devices: %w", err)
			}
			out.Sessions, out.AppDevices = len(sessions), len(devices)
		}
		if err := revokeAppSignin(ctx, q, r, &out); err != nil {
			return err
		}
		_, err = s.trail.RecordTx(ctx, tx, audit.Event{
			TenantID: r.TenantID,
			Action:   ActionEmployeeDeletionRequested,
			Target:   r.EmployeeID.String(),
			Detail: deletionDetail{AppDeviceID: r.AppDeviceID.String(), RevokedSessions: out.Sessions,
				RevokedDevices: out.AppDevices, Deactivated: out.Deactivated,
				PasswordRemoved: out.PasswordRemoved, CancelledPasswordInvites: out.PasswordInvites},
		})
		return err
	})
	out.At = time.Now()
	return out, err
}

// revokeAppSignin is the request's password half (M16-52; this file's note): the password row and every
// link deleted, the revocation stamped, the pending password-sign-in invitations cancelled -- inside the
// request's transaction, after the credentials' revocations (their lock order is SignOutPhones').
func revokeAppSignin(ctx context.Context, q *store.Queries, r DeletionRequest, out *DeletionRequested) error {
	n, err := q.DeleteEmployeePasswordForEmployee(ctx, store.DeleteEmployeePasswordForEmployeeParams{TenantID: r.TenantID, EmployeeID: r.EmployeeID})
	if err != nil {
		return fmt.Errorf("delete the app credential: %w", err)
	}
	out.PasswordRemoved = n > 0
	if _, err := q.DeleteStaffPasswordLinksForEmployee(ctx, store.DeleteStaffPasswordLinksForEmployeeParams{TenantID: r.TenantID, EmployeeID: r.EmployeeID}); err != nil {
		return fmt.Errorf("delete the app credential links: %w", err)
	}
	if n, err := q.RevokeEmployeeAppSignin(ctx, store.RevokeEmployeeAppSigninParams{TenantID: r.TenantID, EmployeeID: r.EmployeeID}); err != nil {
		return fmt.Errorf("revoke the app sign-in: %w", err)
	} else if n != 1 {
		return fmt.Errorf("revoke the app sign-in: %d rows, want 1", n)
	}
	ids, err := q.CancelPendingPasswordInvitesForEmployee(ctx, store.CancelPendingPasswordInvitesForEmployeeParams{TenantID: r.TenantID, EmployeeID: r.EmployeeID})
	if err != nil {
		return fmt.Errorf("cancel the app sign-in invitations: %w", err)
	}
	out.PasswordInvites = len(ids)
	return nil
}
