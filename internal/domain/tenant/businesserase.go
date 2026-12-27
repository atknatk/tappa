package tenant

// businesserase.go -- Q13-S5 / M16-61 (ADR 0051 §2.9.7-§2.9.9, K-A, K-D): THE BUSINESS ERASER. It runs an approved
// business deletion request (business_deletion_requests, 00185) to completion: every row of ADR 0051 §2.9.9's
// inventory gets its erased value, the request's completed_at is written, and the business's trail gets
// tenant.deletion_completed. It is reached only from the in-process queue (erasurequeue.go), which the operator
// surface hands an id pair (ADR 0051 §2.9.7; the operator surface gets no pool and no write).
//
// 🔴 WHAT STAYS (CLAUDE.md §4.3, §4.6, K-D). transactions, punch_events, site_punches, the leave records and their steps,
// audit_log, billing_periods, the tenants row and the plaques (tags) are not read for writing, updated or deleted --
// no statement of this file names them. The time records keep their employee ids; the people are anonymised on their
// rows. A plaque key is never deleted: a deleted key bricks the chip for good.
//
// THE TRANSACTIONS. Each one is tappa_app in the business's own context (WithTenant: SET LOCAL app.tenant_id), and its
// FIRST statement is MarkErasureSource (erasuresource.go): it locks the approved, open request FOR UPDATE -- the lock
// that orders the eraser with the operator's cancellation (op_cancel_business_deletion takes the same row first, then
// tenants; the eraser takes tenants last) and with a second eraser on the same notice (two pods: the second finds the
// request completed and writes nothing) -- and names 'erasure' as the source of the transaction's writes (00187: the
// one archive of a linked row the two belts let through). No request, or one cancelled, completed or not approved:
// ErrNoOpenErasure, nothing written.
//
// THE MEMBERS FIRST, IN BATCHES (constraint: bcrypt under locks). identity_erase_member (00186) makes one bcrypt
// digest at cost 12 per call (~250 ms) BEFORE its own locks -- but every lock an earlier call of the same transaction
// took stays until the commit. So a transaction erases at most memberBatch membership rows: while more than that are
// left, a transaction erases memberBatch of them and commits (the request stays approved and open), and the LAST
// transaction erases the rest together with the whole inventory. The rows go in identity_id order (ListAdminUsersToErase)
// -- the order every eraser takes the identities' locks in, so two erasures sharing identities cannot deadlock.
// Per member: identity_erase_member, THEN tappa_app's full_name and RevokeAdminSessionsForAdmin (ADR 0051 B6-M2: the
// reverse order deadlocked on PG17). A named cost: a cancellation that lands between two batches leaves the batches
// already committed erased (only for a business with more than memberBatch membership rows).
//
// THE LAST TRANSACTION, in ADR 0051's order: the employees (archived through DeactivateEmployee under the 'erasure'
// source -- the ADR 0010 exception: their sessions and app devices are revoked too; the identifiers, the K6 row, the
// pending invitations and approval requests, the queued invitation request, the app password and every password
// link), the remaining members, the live panel reset links, identity_erase_tenant_invites (after every member, ADR 0051
// B7-M3a), the API keys, every connected-app grant (DisconnectOAuthGrant with the requester as revoked_by: the row
// stays, anonymised, so the key holds -- no new definer or grant), the webhook endpoint, the staff password switch;
// then THE READBACK (ReadErasureLeftovers: every admin_users and admin_invites row of the business must hold the
// placeholders, and every other arm be empty -- otherwise ErrErasureIncomplete and the whole transaction rolls back),
// the trail row, and completed_at LAST.
//
// RETRIES. 40001 (identity_erase_member's guard: a membership moved between its two reads) and 40P01 roll the
// transaction back; the run is tried again from the start, at most erasureAttempts times, with a growing wait. What
// committed stays committed and is skipped (a member already erased is not listed again). The log carries the class
// and the attempt -- never the error's text.
//
// SECRETS (CLAUDE.md §7, ADR 0052 K6): no statement hands a personal value back to Go; the log and the trail carry ids
// and counts only.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/store"
)

// ActionTenantDeletionCompleted is the business's trail row of a completed erasure: counts only.
const ActionTenantDeletionCompleted = "tenant.deletion_completed"

// ErasedName is the name every erased row takes: the employee rows, the membership rows (tappa_app, after
// identity_erase_member) and the invitations (00186's identity_erase_tenant_invites writes the same literal). The
// readback compares all three with it.
const ErasedName = "Deleted person"

const (
	// erasureAttempts bounds the retry of a 40001 or a 40P01.
	erasureAttempts = 5
	// memberBatch is the most membership rows one transaction erases (one bcrypt each, ~250 ms, under the locks of
	// the calls before it): about two seconds.
	memberBatch = 8
	// eraseMemberSQL and eraseInvitesSQL are the fifth named exception's two calls (CLAUDE.md §4.5 (3); 00186). They
	// are made only through an erasingTx -- a transaction MarkErasureSource has locked the request in -- and this
	// file is the only Go that names them (TestBusinessEraser_IsTheIdentityFunctionsOnlyCaller).
	eraseMemberSQL  = `SELECT public.identity_erase_member($1, $2)`
	eraseInvitesSQL = `SELECT public.identity_erase_tenant_invites($1)`
)

// ErrErasureIncomplete: the readback found a row of the business that does not hold the erasure's state. Nothing of
// the last transaction was kept and the request is not completed; "Run the erasure" runs it again.
var ErrErasureIncomplete = errors.New("tenant: the erasure's readback found personal data left; the request was not completed")

// erasureIncomplete names the readback's arms that were not empty -- names only, never a value.
type erasureIncomplete struct{ arms []string }

func (e erasureIncomplete) Error() string {
	return fmt.Sprintf("%s (left: %v)", ErrErasureIncomplete.Error(), e.arms)
}

func (e erasureIncomplete) Unwrap() error { return ErrErasureIncomplete }

// BusinessErasure is what a run did, summed over its committed transactions: counts only (§7).
type BusinessErasure struct {
	// Attempts is how many times the run was started (1 + the retries of a 40001 or 40P01).
	Attempts int
	// Transactions is how many eraser transactions committed: the member batches and the last one.
	Transactions int
	// Members is the membership rows erased (identity_erase_member + the name + the sessions).
	Members       int
	AdminSessions int
	// Employees is the employee rows the last transaction wrote; Archived the ones it archived first.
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

func (b *BusinessErasure) add(o BusinessErasure) {
	b.Transactions += o.Transactions
	b.Members += o.Members
	b.AdminSessions += o.AdminSessions
	b.Employees += o.Employees
	b.Archived += o.Archived
	b.PersonalRows += o.PersonalRows
	b.Sessions += o.Sessions
	b.AppDevices += o.AppDevices
	b.StaffInvites += o.StaffInvites
	b.ActivationRequests += o.ActivationRequests
	b.InviteRequests += o.InviteRequests
	b.StaffPasswords += o.StaffPasswords
	b.StaffPasswordLinks += o.StaffPasswordLinks
	b.PasswordResets += o.PasswordResets
	b.APIKeys += o.APIKeys
	b.OAuthGrants += o.OAuthGrants
	b.WebhookEndpoints += o.WebhookEndpoints
}

// erasureDetail is tenant.deletion_completed's payload: counts only -- no name, address, id of a person, session,
// device, invitation, key or grant (CLAUDE.md §7).
type erasureDetail struct {
	Transactions                int `json:"transactions"`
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
		Transactions: b.Transactions, Members: b.Members, AdminSessionsRevoked: b.AdminSessions,
		Employees: b.Employees, Archived: b.Archived, PersonalRowsCleared: b.PersonalRows,
		SessionsRevoked: b.Sessions, AppDevicesRevoked: b.AppDevices, InvitesCancelled: b.StaffInvites,
		ActivationRequestsWithdrawn: b.ActivationRequests, InviteRequestsRemoved: b.InviteRequests,
		StaffPasswordsRemoved: b.StaffPasswords, StaffPasswordLinksRemoved: b.StaffPasswordLinks,
		PasswordResetsCancelled: b.PasswordResets, APIKeysRevoked: b.APIKeys, OAuthGrantsRevoked: b.OAuthGrants,
		WebhookEndpointsClosed: b.WebhookEndpoints,
	}
}

// erasureHooks are a test's meeting points inside the eraser's transactions; the zero value is production's (each nil
// hook is skipped, batch 0 is memberBatch, wait nil is erasureWait).
type erasureHooks struct {
	// locked runs right after MarkErasureSource, in every eraser transaction.
	locked func(ctx context.Context, tx pgx.Tx) error
	// memberErased runs after each member's three statements.
	memberErased func(ctx context.Context, tx pgx.Tx, adminUserID uuid.UUID) error
	// beforeReadback runs in the last transaction after every write and before ReadErasureLeftovers.
	beforeReadback func(ctx context.Context, tx pgx.Tx) error
	batch          int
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

// erasureWait is the wait before attempt+1: 50 ms, 200 ms, 450 ms, 800 ms.
func erasureWait(attempt int) time.Duration {
	return time.Duration(attempt*attempt) * 50 * time.Millisecond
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
// "incomplete", "cancelled" or "error" -- never the error's text, which can carry a row (a CHECK's DETAIL).
func erasureErrorClass(err error) string {
	var pe *pgconn.PgError
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrNoOpenErasure):
		return "no_open_request"
	case errors.Is(err, ErrErasureIncomplete):
		return "incomplete"
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return "cancelled"
	case errors.As(err, &pe):
		return pe.Code
	}
	return "error"
}

// Erase runs the request requestID of the business tenantID to completion (the file's head). ErrNoOpenErasure: the
// request is not approved, or cancelled, or completed, or not this business's -- nothing was written by this run's
// first transaction. ErrErasureIncomplete: the readback refused; the request stays approved and not completed.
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
		total.Attempts = attempt
		err := e.eraseOnce(ctx, tenantID, requestID, &total)
		class := erasureRetryClass(err)
		if class == "" {
			if err != nil {
				return total, fmt.Errorf("tenant: erase a business: %w", err)
			}
			e.log.Info("business erasure completed", "tenant_id", tenantID, "request_id", requestID,
				"attempts", total.Attempts, "transactions", total.Transactions, "members", total.Members,
				"employees", total.Employees, "archived", total.Archived)
			return total, nil
		}
		if attempt >= erasureAttempts {
			return total, fmt.Errorf("tenant: erase a business: gave up after %d attempts: %w", attempt, err)
		}
		// The class and the attempt only (constraint 1, CLAUDE.md §7).
		e.log.Warn("business erasure: transaction rolled back; retrying", "request_id", requestID,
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

// eraseOnce runs the member batches and the last transaction; total gains each committed transaction's counts.
func (e *BusinessEraser) eraseOnce(ctx context.Context, tenantID, requestID uuid.UUID, total *BusinessErasure) error {
	batch := e.hooks.batch
	if batch <= 0 {
		batch = memberBatch
	}
	erased := map[uuid.UUID]bool{}
	for {
		var (
			step     BusinessErasure
			last     bool
			batchIDs []uuid.UUID
		)
		err := e.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
			step, batchIDs = BusinessErasure{}, nil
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
				TenantID: tenantID, Placeholder: ErasedName, RowLimit: int32(batch + 1),
			})
			if err != nil {
				return fmt.Errorf("list the memberships: %w", err)
			}
			for _, id := range members {
				// A row an earlier batch of this run erased and committed is listed again: identity_erase_member wrote
				// nothing for it. Never loop on it -- the readback's refusal is the answer.
				if erased[id] {
					return erasureIncomplete{arms: []string{"admin_users"}}
				}
			}
			step.Transactions = 1
			if len(members) > batch {
				batchIDs = members[:batch]
				return e.eraseMembers(ctx, et, q, batchIDs, &step)
			}
			last = true
			return e.eraseTheRest(ctx, et, q, members, *total, &step)
		})
		if err != nil {
			return err
		}
		total.add(step)
		if last {
			return nil
		}
		// Only now -- the batch committed -- are its rows "erased by this run".
		for _, id := range batchIDs {
			erased[id] = true
		}
	}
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

// eraseMembers erases the membership rows ids, in the order given (ListAdminUsersToErase's lock order): for each,
// identity_erase_member, THEN the name and the row's panel sessions (ADR 0051 B6-M2).
func (e *BusinessEraser) eraseMembers(ctx context.Context, et erasingTx, q *store.Queries, ids []uuid.UUID, step *BusinessErasure) error {
	for _, id := range ids {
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
			if err := h(ctx, et.tx, id); err != nil {
				return err
			}
		}
	}
	return nil
}

// eraseTheRest is the last transaction (the file's head): the employees, the remaining members, the business's
// links, invitations, keys, grants and endpoint, the switch, the readback, the trail row, and completed_at LAST.
// before is what the committed batches of this run did (the trail row sums the run).
func (e *BusinessEraser) eraseTheRest(ctx context.Context, et erasingTx, q *store.Queries, members []uuid.UUID, before BusinessErasure, step *BusinessErasure) error {
	tenantID := et.tenantID
	requester, err := q.GetErasureRequester(ctx, store.GetErasureRequesterParams{TenantID: tenantID, RequestID: et.requestID})
	if err != nil {
		return fmt.Errorf("read the requester: %w", err)
	}
	if err := eraseEmployees(ctx, q, tenantID, step); err != nil {
		return err
	}
	if err := e.eraseMembers(ctx, et, q, members, step); err != nil {
		return err
	}
	resets, err := q.CancelLivePasswordResetsForErasure(ctx, tenantID)
	if err != nil {
		return fmt.Errorf("cancel the panel reset links: %w", err)
	}
	step.PasswordResets = int(resets)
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
	run := before
	run.add(*step)
	if _, err := e.trail.RecordTx(ctx, et.tx, audit.Event{
		TenantID: tenantID,
		Action:   ActionTenantDeletionCompleted,
		Target:   et.requestID.String(),
		Detail:   erasureDetailOf(run),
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
