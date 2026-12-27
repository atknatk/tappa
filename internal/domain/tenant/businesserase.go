package tenant

// businesserase.go -- Q13-S5 / M16-61 (ADR 0051 §2.9.7-§2.9.9, K-A, K-D): THE BUSINESS ERASER. It runs an approved
// business deletion request (business_deletion_requests, 00185) to completion: every row of ADR 0051 §2.9.9's
// inventory gets its erased value, the request's completed_at is written, and the business's trail gets
// tenant.deletion_completed. It is reached only from the in-process queue (erasurequeue.go), which the operator
// surface hands an id pair (ADR 0051 §2.9.7; the operator surface gets no pool and no write).
//
// 🔴 WHAT STAYS (CLAUDE.md §4.3, §4.6, K-D). transactions, punch_events, site_punches, the leave records and their steps,
// billing_periods and the plaques (tags) are not read for writing, updated or deleted -- no statement the eraser runs
// names them (TestBusinessEraser_NamesNoRecordAndNoPlaqueTable). audit_log only gains rows (the trail, through
// internal/audit). Of the tenants row only staff_password_signin is written (SetTenantStaffPasswordSignin, the last
// write). The time records keep their employee ids; the people are anonymised on their rows. A plaque key is never
// deleted: a deleted key bricks the chip for good.
//
// ONE TRANSACTION (ADR 0051 §2.9.7: "tek transaction"). The whole erasure is one WithTenant call -- tappa_app in the
// business's own context (SET LOCAL app.tenant_id) -- and either all of it commits or none of it: a cancellation that
// wins the request's lock first finds nothing changed, one that comes after finds the request completed. Its FIRST
// statement is MarkErasureSource (erasuresource.go): it locks the approved, open request FOR UPDATE -- the lock that
// orders the eraser with the operator's cancellation (op_cancel_business_deletion takes the same row first, then
// tenants; the eraser takes tenants only after the request lock, last -- the staff password switch, the transaction's
// last write before the readback) and with a second eraser on the same notice (two pods: the second waits,
// then finds the request completed and writes nothing) -- and names 'erasure' as the source of the transaction's
// writes (00187: the one archive of a linked row the two belts let through). No request, or one cancelled, completed or
// not approved: ErrNoOpenErasure, nothing written.
//
// IN THE CARD's ORDER (M16-61's steps 2-6): the employees (archived through DeactivateEmployee under the 'erasure'
// source -- the ADR 0010 exception: their sessions and app devices are revoked too; the identifiers, the K6 row, the
// pending invitations and approval requests, the queued invitation request, the app password and every password link);
// every approval request still open (whatever its invitation's state); the live panel reset links; the membership rows,
// by id (identity_erase_member, THEN tappa_app's full_name and RevokeAdminSessionsForAdmin -- ADR 0051 B6-M2: the
// reverse order deadlocked on PG17); identity_erase_tenant_invites (after every member, ADR 0051 B7-M3a; it locks every
// membership row of the business -- no identity); the API keys; every connected-app grant (DisconnectOAuthGrant with
// the requester as revoked_by: the row stays, anonymised, so the key holds -- no new definer or grant); the webhook
// endpoint; the staff password switch (the business's tenants row, last); then THE READBACK (ReadErasureLeftovers: every
// admin_users and admin_invites row of the business must hold the placeholders, and every other arm be empty --
// otherwise ErrErasureIncomplete and the transaction rolls back), the trail row, and completed_at LAST. The membership
// rows are only LISTED first (the member cap, before any write); they are erased after the employee loop, so the
// identity locks -- held to commit -- cover the tail only, never the per-employee statements. Nothing of the employee
// part depends on the memberships' state (00187's 'erasure' branch reads the request, not the admin row).
//
// THE IDENTITY LOCKS. identity_erase_member locks its identity (00186's advisory key, then the identity row, then EVERY
// membership row of it, in any business), and the transaction holds them to its end. The readable identity order --
// identity_id -- is not the application's to read (ADR 0031 §5.1, R16: TouchAdminSession is its one reader), so the
// rows go by id: two erasures of businesses sharing identities can take them in opposite orders and deadlock. Postgres
// refuses one with 40P01, it rolls back whole, and the retry runs it again after the other committed (the named cost,
// coordinator decision; TestBusinessEraserDB_TwoErasuresSharingIdentitiesBothComplete).
//
// THE MEMBER CAP. Each identity_erase_member computes one bcrypt digest at cost 12 (~250 ms) before its own locks, but
// after the calls before it: N rows hold the earlier identities' locks for ~N x 250 ms plus the tail after them (the
// request's lock is held for the whole transaction, the employee loop included -- it grows with the staff count). More
// than erasureMemberCap rows and the erasure is refused before its first write (ErrErasureMemberCap): the transaction
// writes only the business's trail row tenant.deletion_refused (class member_cap) and commits; the request stays
// approved and not completed -- the operator's deletions list keeps showing it -- and the operator escalates (the
// runbook, §4).
//
// RETRIES. 40001 (identity_erase_member's guard: a membership moved between its two reads) and 40P01 roll the
// transaction back; it is run again, at most erasureAttempts times, with a growing, jittered wait (two erasures that
// deadlocked do not retry in step). Each retry is a log line
// (class and attempt, never the error's text) and the completion's trail row carries the attempts.
//
// SECRETS (CLAUDE.md §7, ADR 0052 K6): no statement hands a personal value back to Go; the log and the trail carry ids
// and counts only.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/store"
)

// ActionTenantDeletionCompleted is the business's trail row of a completed erasure: counts only.
const ActionTenantDeletionCompleted = "tenant.deletion_completed"

// ActionTenantDeletionRefused is the business's trail row of an erasure refused before its first write: a closed class
// and the cap, nothing else.
const ActionTenantDeletionRefused = "tenant.deletion_refused"

// ErasedName is the name every erased row takes: the employee rows, the membership rows (tappa_app, after
// identity_erase_member) and the invitations (00186's identity_erase_tenant_invites writes the same literal). The
// readback compares all three with it.
const ErasedName = "Deleted person"

const (
	// erasureAttempts bounds the retry of a 40001 or a 40P01.
	erasureAttempts = 5
	// erasureMemberCap bounds the membership rows one erasure erases (the file's head: ~250 ms of bcrypt each under
	// the locks held). The assumed N (not measured in production): a business has one to a handful (the owner, a few
	// managers); 20 is several times that. Raising it is an ADR 0051 §11 change.
	erasureMemberCap = 20
	// eraseMemberSQL and eraseInvitesSQL are the fifth named exception's two calls (CLAUDE.md §4.5 (3); 00186). They
	// are made only through an erasingTx -- a transaction MarkErasureSource has locked the request in -- and this
	// file is the only Go that names them (TestBusinessEraser_IsTheIdentityFunctionsOnlyCaller).
	eraseMemberSQL  = `SELECT public.identity_erase_member($1, $2)`
	eraseInvitesSQL = `SELECT public.identity_erase_tenant_invites($1)`
)

// ErrErasureIncomplete: the readback found a row of the business that does not hold the erasure's state. Nothing of
// the transaction was kept and the request is not completed; "Run the erasure" runs it again.
var ErrErasureIncomplete = errors.New("tenant: the erasure's readback found personal data left; the request was not completed")

// ErrErasureMemberCap: the business has more membership rows than one erasure erases (erasureMemberCap). Nothing was
// erased; the request stays approved and not completed, and the operator escalates (runbook §4).
var ErrErasureMemberCap = errors.New("tenant: the business has more membership rows than an erasure erases; nothing was erased")

// erasureIncomplete names the readback's arms that were not empty -- names only, never a value.
type erasureIncomplete struct{ arms []string }

func (e erasureIncomplete) Error() string {
	return fmt.Sprintf("%s (left: %v)", ErrErasureIncomplete.Error(), e.arms)
}

func (e erasureIncomplete) Unwrap() error { return ErrErasureIncomplete }

// BusinessErasure is what a run's committed transaction did: counts only (§7).
type BusinessErasure struct {
	// Attempts is how many times the transaction was started (1 + the retries of a 40001 or 40P01).
	Attempts int
	// Transactions is how many eraser transactions committed: 1 on a completion, 0 otherwise.
	Transactions int
	// Members is the membership rows erased (identity_erase_member + the name + the sessions).
	Members       int
	AdminSessions int
	// Employees is the employee rows the transaction wrote; Archived the ones it archived first.
	Employees          int
	Archived           int
	PersonalRows       int
	Sessions           int
	AppDevices         int
	StaffInvites       int
	ActivationRequests int
	InviteRequests     int
	StaffPasswords     int
	StaffPasswordLinks int
	PasswordResets     int
	APIKeys            int
	OAuthGrants        int
	WebhookEndpoints   int
}

// erasureDetail is tenant.deletion_completed's payload: counts only -- no name, address, id of a person, session,
// device, invitation, key or grant (CLAUDE.md §7).
type erasureDetail struct {
	Attempts                    int `json:"attempts"`
	Transactions                int `json:"commits"`
	Members                     int `json:"members"`
	AdminSessionsRevoked        int `json:"admin_sessions_revoked"`
	Employees                   int `json:"employees"`
	Archived                    int `json:"archived"`
	PersonalRowsCleared         int `json:"personal_rows_cleared"`
	SessionsRevoked             int `json:"sessions_revoked"`
	AppDevicesRevoked           int `json:"app_devices_revoked"`
	InvitesCancelled            int `json:"invites_cancelled"`
	ActivationRequestsWithdrawn int `json:"activation_requests_withdrawn"`
	InviteRequestsRemoved       int `json:"invite_requests_removed"`
	StaffPasswordsRemoved       int `json:"staff_passwords_removed"`
	StaffPasswordLinksRemoved   int `json:"staff_password_links_removed"`
	PasswordResetsCancelled     int `json:"password_resets_cancelled"`
	APIKeysRevoked              int `json:"api_keys_revoked"`
	OAuthGrantsRevoked          int `json:"oauth_grants_revoked"`
	WebhookEndpointsClosed      int `json:"webhook_endpoints_closed"`
}

func erasureDetailOf(b BusinessErasure) erasureDetail {
	return erasureDetail{
		Attempts: b.Attempts, Transactions: b.Transactions, Members: b.Members, AdminSessionsRevoked: b.AdminSessions,
		Employees: b.Employees, Archived: b.Archived, PersonalRowsCleared: b.PersonalRows,
		SessionsRevoked: b.Sessions, AppDevicesRevoked: b.AppDevices, InvitesCancelled: b.StaffInvites,
		ActivationRequestsWithdrawn: b.ActivationRequests, InviteRequestsRemoved: b.InviteRequests,
		StaffPasswordsRemoved: b.StaffPasswords, StaffPasswordLinksRemoved: b.StaffPasswordLinks,
		PasswordResetsCancelled: b.PasswordResets, APIKeysRevoked: b.APIKeys, OAuthGrantsRevoked: b.OAuthGrants,
		WebhookEndpointsClosed: b.WebhookEndpoints,
	}
}

// erasureHooks are a test's meeting points inside the eraser's transactions; the zero value is production's (each nil
// hook is skipped, wait nil is erasureWait).
type erasureHooks struct {
	// locked runs right after MarkErasureSource, in every attempt's transaction.
	locked func(ctx context.Context, tx pgx.Tx) error
	// memberErased runs after each member's three statements.
	memberErased func(ctx context.Context, tx pgx.Tx, adminUserID uuid.UUID) error
	// beforeReadback runs after every write and before ReadErasureLeftovers.
	beforeReadback func(ctx context.Context, tx pgx.Tx) error
	wait           func(attempt int) time.Duration
}

// BusinessEraser runs approved business deletions to completion. Dependencies are explicit (§7).
type BusinessEraser struct {
	data  Database
	trail Trail
	log   *slog.Logger
	hooks erasureHooks
}

// NewBusinessEraser wires it; a nil database or trail is refused (an erasure with no trail row is not allowed to
// exist -- NewStaff's reason).
func NewBusinessEraser(data Database, trail Trail, log *slog.Logger) (*BusinessEraser, error) {
	switch {
	case data == nil:
		return nil, errors.New("tenant: nil database")
	case trail == nil:
		return nil, errors.New("tenant: nil audit trail")
	}
	if log == nil {
		log = slog.Default()
	}
	return &BusinessEraser{data: data, trail: trail, log: log}, nil
}

// erasureWait is the wait before attempt+1: a random share of attempt² x 50 ms, at least half of it -- [25, 50] ms,
// [100, 200] ms, [225, 450] ms, [400, 800] ms; at most 1.5 s in all.
func erasureWait(attempt int) time.Duration {
	ceiling := time.Duration(attempt*attempt) * 50 * time.Millisecond
	return ceiling/2 + rand.N(ceiling/2+1)
}

// erasureRetryClass is the SQLSTATE of a retried failure (40001, 40P01), "" for every other outcome.
func erasureRetryClass(err error) string {
	var pe *pgconn.PgError
	if errors.As(err, &pe) && (pe.Code == "40001" || pe.Code == "40P01") {
		return pe.Code
	}
	return ""
}

// erasureErrorClass is the closed word a log line may carry for a failed run: a SQLSTATE, "no_open_request",
// "member_cap", "incomplete", "cancelled" or "error" -- never the error's text, which can carry a row (a CHECK's
// DETAIL).
func erasureErrorClass(err error) string {
	var pe *pgconn.PgError
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrNoOpenErasure):
		return "no_open_request"
	case errors.Is(err, ErrErasureMemberCap):
		return "member_cap"
	case errors.Is(err, ErrErasureIncomplete):
		return "incomplete"
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return "cancelled"
	case errors.As(err, &pe):
		return pe.Code
	}
	return "error"
}

// Erase runs the request requestID of the business tenantID to completion in one transaction (the file's head).
// ErrNoOpenErasure: the request is not approved, or cancelled, or completed, or not this business's -- nothing was
// written. ErrErasureMemberCap: more membership rows than the cap -- only the refusal's trail row was written.
// ErrErasureIncomplete: the readback refused; nothing was kept and the request stays approved and not completed.
func (e *BusinessEraser) Erase(ctx context.Context, tenantID, requestID uuid.UUID) (BusinessErasure, error) {
	var total BusinessErasure
	if tenantID == uuid.Nil || requestID == uuid.Nil {
		return total, ErrNoOpenErasure
	}
	wait := e.hooks.wait
	if wait == nil {
		wait = erasureWait
	}
	for attempt := 1; ; attempt++ {
		total = BusinessErasure{Attempts: attempt}
		err := e.eraseOnce(ctx, tenantID, requestID, &total)
		class := erasureRetryClass(err)
		if class == "" {
			if err != nil {
				return total, fmt.Errorf("tenant: erase a business: %w", err)
			}
			e.log.Info("business erasure completed", "tenant_id", tenantID, "request_id", requestID,
				"attempts", total.Attempts, "commits", total.Transactions, "members", total.Members,
				"employees", total.Employees, "archived", total.Archived)
			return total, nil
		}
		if attempt >= erasureAttempts {
			return total, fmt.Errorf("tenant: erase a business: gave up after %d attempts: %w", attempt, err)
		}
		// Each retry's record: the class and the attempt only (CLAUDE.md §7).
		e.log.Warn("business erasure: transaction rolled back; retrying", "tenant_id", tenantID, "request_id", requestID,
			"attempt", attempt, "sqlstate", class)
		t := time.NewTimer(wait(attempt))
		select {
		case <-ctx.Done():
			t.Stop()
			return total, fmt.Errorf("tenant: erase a business: %w", ctx.Err())
		case <-t.C:
		}
	}
}

// eraseOnce is one attempt: the erasure's ONE transaction (the file's head). step is reset at each start of the
// callback, so a rolled-back attempt leaves no count behind.
func (e *BusinessEraser) eraseOnce(ctx context.Context, tenantID, requestID uuid.UUID, step *BusinessErasure) error {
	attempts := step.Attempts
	refused := false
	err := e.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		*step, refused = BusinessErasure{Attempts: attempts}, false
		et, err := beginErasure(ctx, tx, tenantID, requestID)
		if err != nil {
			return err
		}
		if h := e.hooks.locked; h != nil {
			if err := h(ctx, tx); err != nil {
				return err
			}
		}
		q := store.New(tx)
		members, err := q.ListAdminUsersToErase(ctx, store.ListAdminUsersToEraseParams{
			TenantID: tenantID, Placeholder: ErasedName, RowLimit: erasureMemberCap + 1,
		})
		if err != nil {
			return fmt.Errorf("list the memberships: %w", err)
		}
		if len(members) > erasureMemberCap {
			// Before the first write: the refusal's trail row, and this transaction commits only it.
			refused = true
			if _, err := e.trail.RecordTx(ctx, tx, audit.Event{
				TenantID: tenantID,
				Action:   ActionTenantDeletionRefused,
				Target:   requestID.String(),
				Detail:   erasureRefusal{Class: "member_cap", Cap: erasureMemberCap},
			}); err != nil {
				return fmt.Errorf("write the refusal's trail row: %w", err)
			}
			return nil
		}
		step.Transactions = 1
		return e.eraseTheRest(ctx, et, q, members, step)
	})
	switch {
	case err != nil:
		*step = BusinessErasure{Attempts: attempts}
		return err
	case refused:
		*step = BusinessErasure{Attempts: attempts}
		return ErrErasureMemberCap
	}
	return nil
}

// erasureRefusal is tenant.deletion_refused's payload: the closed class and the cap -- no count of people, no id.
type erasureRefusal struct {
	Class string `json:"class"`
	Cap   int    `json:"cap"`
}

// erasingTx is a transaction in which MarkErasureSource has locked the business's approved, open request: the only
// value the two identity functions are called through ("Go tipiyle bağlı" -- CLAUDE.md §4.5 (3)'s fifth exception).
type erasingTx struct {
	tx        pgx.Tx
	tenantID  uuid.UUID
	requestID uuid.UUID
}

// beginErasure is the eraser transaction's first statement: the request's lock and the 'erasure' source.
func beginErasure(ctx context.Context, tx pgx.Tx, tenantID, requestID uuid.UUID) (erasingTx, error) {
	if err := MarkErasureSource(ctx, tx, requestID); err != nil {
		return erasingTx{}, err
	}
	return erasingTx{tx: tx, tenantID: tenantID, requestID: requestID}, nil
}

func (et erasingTx) eraseMember(ctx context.Context, adminUserID uuid.UUID) error {
	if _, err := et.tx.Exec(ctx, eraseMemberSQL, et.tenantID, adminUserID); err != nil {
		return fmt.Errorf("erase a membership: %w", err)
	}
	return nil
}

func (et erasingTx) eraseInvites(ctx context.Context) error {
	if _, err := et.tx.Exec(ctx, eraseInvitesSQL, et.tenantID); err != nil {
		return fmt.Errorf("erase the invitations: %w", err)
	}
	return nil
}

// eraseMember erases one membership row: identity_erase_member, THEN the name and the row's panel sessions (ADR 0051
// B6-M2). The name's statement is exact -- only the row identity_erase_member has just erased -- and must hit one row.
func (e *BusinessEraser) eraseMember(ctx context.Context, et erasingTx, q *store.Queries, id uuid.UUID, step *BusinessErasure) error {
	if err := et.eraseMember(ctx, id); err != nil {
		return err
	}
	n, err := q.RenameErasedAdminUser(ctx, store.RenameErasedAdminUserParams{Placeholder: ErasedName, TenantID: et.tenantID, ID: id})
	if err != nil {
		return fmt.Errorf("rename an erased membership: %w", err)
	}
	if n != 1 {
		return errors.New("an erased membership row is not the business's any more")
	}
	revoked, err := q.RevokeAdminSessionsForAdmin(ctx, store.RevokeAdminSessionsForAdminParams{TenantID: et.tenantID, AdminUserID: id})
	if err != nil {
		return fmt.Errorf("revoke an erased membership's sessions: %w", err)
	}
	step.Members++
	step.AdminSessions += len(revoked)
	if h := e.hooks.memberErased; h != nil {
		return h(ctx, et.tx, id)
	}
	return nil
}

// eraseTheRest is the transaction after the members' list (the file's head): the employees, the open approval
// requests, the reset links, the membership rows (members, by id), the invitations, keys, grants and endpoint, the
// switch, the readback, the trail row, and completed_at LAST.
func (e *BusinessEraser) eraseTheRest(ctx context.Context, et erasingTx, q *store.Queries, members []uuid.UUID, step *BusinessErasure) error {
	tenantID := et.tenantID
	requester, err := q.GetErasureRequester(ctx, store.GetErasureRequesterParams{TenantID: tenantID, RequestID: et.requestID})
	if err != nil {
		return fmt.Errorf("read the requester: %w", err)
	}
	if err := eraseEmployees(ctx, q, tenantID, step); err != nil {
		return err
	}
	// Every approval request still open -- cutOldBonds withdrew only those of the invitations it cancelled; one of an
	// expired, used or cancelled invitation would block the readback for good.
	withdrawn, err := q.WithdrawActivationRequestsForErasure(ctx, tenantID)
	if err != nil {
		return fmt.Errorf("withdraw the approval requests: %w", err)
	}
	step.ActivationRequests += int(withdrawn)
	resets, err := q.CancelLivePasswordResetsForErasure(ctx, tenantID)
	if err != nil {
		return fmt.Errorf("cancel the panel reset links: %w", err)
	}
	step.PasswordResets = int(resets)
	// The membership rows after the employee loop: their identity locks are held to commit, so they cover the tail only.
	for _, id := range members {
		if err := e.eraseMember(ctx, et, q, id, step); err != nil {
			return err
		}
	}
	// After every membership row (ADR 0051 B7-M3a): the function locks them all, then the invitations.
	if err := et.eraseInvites(ctx); err != nil {
		return err
	}
	keys, err := q.RevokeAllAPIKeys(ctx, tenantID)
	if err != nil {
		return fmt.Errorf("revoke the API keys: %w", err)
	}
	step.APIKeys = len(keys)
	grants, err := q.ListLiveOAuthGrantsForErasure(ctx, tenantID)
	if err != nil {
		return fmt.Errorf("list the connected apps: %w", err)
	}
	for _, g := range grants {
		// The owner's Disconnect statement (ADR 0047 §12), with the requesting owner's membership as revoked_by: the
		// row stays (identity_erase_member anonymises it, nothing deletes it), so the grant's revoker key holds.
		n, err := q.DisconnectOAuthGrant(ctx, store.DisconnectOAuthGrantParams{Actor: requester, ID: g, TenantID: tenantID})
		if err != nil {
			return fmt.Errorf("disconnect a connected app: %w", err)
		}
		step.OAuthGrants += int(n)
	}
	endpoints, err := q.CloseWebhookEndpointsForErasure(ctx, tenantID)
	if err != nil {
		return fmt.Errorf("close the webhook endpoint: %w", err)
	}
	step.WebhookEndpoints = int(endpoints)
	if _, err := q.SetTenantStaffPasswordSignin(ctx, store.SetTenantStaffPasswordSigninParams{StaffPasswordSignin: false, TenantID: tenantID}); err != nil {
		return fmt.Errorf("turn the staff sign-in switch off: %w", err)
	}
	if h := e.hooks.beforeReadback; h != nil {
		if err := h(ctx, et.tx); err != nil {
			return err
		}
	}
	// THE READBACK: completed_at only over a verified final state.
	left, err := q.ReadErasureLeftovers(ctx, store.ReadErasureLeftoversParams{TenantID: tenantID, Placeholder: ErasedName})
	if err != nil {
		return fmt.Errorf("read the erasure back: %w", err)
	}
	invites, err := q.CountAdminInvitesNotErased(ctx, store.CountAdminInvitesNotErasedParams{TenantID: tenantID, Placeholder: ErasedName})
	if err != nil {
		return fmt.Errorf("read the invitations back: %w", err)
	}
	if arms := leftoverArms(left, invites); len(arms) > 0 {
		return erasureIncomplete{arms: arms}
	}
	if _, err := e.trail.RecordTx(ctx, et.tx, audit.Event{
		TenantID: tenantID,
		Action:   ActionTenantDeletionCompleted,
		Target:   et.requestID.String(),
		Detail:   erasureDetailOf(*step),
	}); err != nil {
		return fmt.Errorf("write the trail row: %w", err)
	}
	// LAST.
	n, err := q.CompleteBusinessDeletionRequest(ctx, store.CompleteBusinessDeletionRequestParams{TenantID: tenantID, RequestID: et.requestID})
	if err != nil {
		return fmt.Errorf("complete the request: %w", err)
	}
	if n != 1 {
		// The row is this transaction's lock and was approved and open at its first statement.
		return errors.New("the locked deletion request was not completable")
	}
	return nil
}

// eraseEmployees writes every employee row of the business (ADR 0051 §2.9.9): archived first if it is not
// (DeactivateEmployee -- the 'erasure' source lets a linked row through, 00187), then the identifiers, the K6 row,
// the old bonds (sessions, app devices, pending invitations of both origins, their approval requests, the queued
// request -- the ADR 0010 exception), the app password and every password link.
func eraseEmployees(ctx context.Context, q *store.Queries, tenantID uuid.UUID, step *BusinessErasure) error {
	people, err := q.ListEmployeesToErase(ctx, tenantID)
	if err != nil {
		return fmt.Errorf("list the employees: %w", err)
	}
	for _, p := range people {
		if p.Status != statusDeactivated {
			_, err := q.DeactivateEmployee(ctx, store.DeactivateEmployeeParams{TenantID: tenantID, ID: p.ID})
			switch {
			case errors.Is(err, pgx.ErrNoRows):
				// Archived meanwhile by another writer: the row is what the next statement needs.
			case err != nil:
				return fmt.Errorf("archive an employee: %w", err)
			default:
				step.Archived++
			}
		}
		n, err := q.EraseEmployeeIdentifiers(ctx, store.EraseEmployeeIdentifiersParams{Placeholder: ErasedName, TenantID: tenantID, ID: p.ID})
		if err != nil {
			return fmt.Errorf("erase an employee's identifiers: %w", err)
		}
		if n != 1 {
			return errors.New("an employee row was not archived when its identifiers were erased")
		}
		step.Employees++
		if _, err := q.AnonymiseEmployeePersonalDetails(ctx, store.AnonymiseEmployeePersonalDetailsParams{TenantID: tenantID, EmployeeID: p.ID}); err != nil {
			if !errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("clear an employee's personal details: %w", err)
			}
		} else {
			step.PersonalRows++
		}
		bonds, err := cutOldBonds(ctx, q, tenantID, p.ID)
		if err != nil {
			return err
		}
		step.Sessions += bonds.Sessions
		step.AppDevices += bonds.AppDevices
		step.StaffInvites += bonds.Invites
		step.ActivationRequests += bonds.ActivationRequests
		step.InviteRequests += bonds.InviteRequests
		passwords, err := q.DeleteEmployeePasswordForUnarchive(ctx, store.DeleteEmployeePasswordForUnarchiveParams{TenantID: tenantID, EmployeeID: p.ID})
		if err != nil {
			return fmt.Errorf("remove an employee's app sign-in: %w", err)
		}
		links, err := q.DeleteStaffPasswordLinksForAnonymise(ctx, store.DeleteStaffPasswordLinksForAnonymiseParams{TenantID: tenantID, EmployeeID: p.ID})
		if err != nil {
			return fmt.Errorf("remove an employee's app sign-in links: %w", err)
		}
		step.StaffPasswords += int(passwords)
		step.StaffPasswordLinks += int(links)
	}
	return nil
}

// leftoverArms names the readback's arms that are not 0, in the statement's order -- names only.
func leftoverArms(l store.ReadErasureLeftoversRow, adminInvites int64) []string {
	var out []string
	for _, a := range []struct {
		name string
		n    int64
	}{
		{"admin_users", l.AdminUsers}, {"admin_sessions", l.AdminSessions}, {"admin_invites", adminInvites},
		{"password_resets", l.PasswordResets}, {"employees", l.Employees}, {"personal_details", l.PersonalDetails},
		{"staff_passwords", l.StaffPasswords}, {"staff_password_links", l.StaffPasswordLinks},
		{"staff_sessions", l.StaffSessions}, {"app_devices", l.AppDevices}, {"staff_invites", l.StaffInvites},
		{"activation_requests", l.ActivationRequests},
		{"invite_requests", l.InviteRequests}, {"api_keys", l.ApiKeys}, {"oauth_grants", l.OauthGrants},
		{"webhook_endpoints", l.WebhookEndpoints}, {"staff_password_signin", l.StaffPasswordSignin},
	} {
		if a.n != 0 {
			out = append(out, a.name)
		}
	}
	return out
}
