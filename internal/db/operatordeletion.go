package db

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// THE BUSINESS DELETION REQUESTS, OPERATOR HALF (M16-55, migration 00185, ADR 0051 §2.9.6).
//
// An owner's request to delete their business is a row of business_deletion_requests the business
// writes itself (internal/domain/tenant, tappa_app). The operator reads every business's requests through
// ONE two-phase read (op_begin_read with kind 'deletion_requests' and the parameters {}, then
// op_read_deletion_requests), and answers them through three void writes -- approve (and suspend while
// not suspended), cancel (and lift the approval's suspension while its reason is still
// customer_request), and renotify ("Run the erasure": the operator's row and nothing else; the handler
// chooses the effect from the read). Every accepted write call writes the operator's row naming the
// tenant, whatever it found (ADR 0021 §2 v 7): what changed is read back through the list.

// deletionRequestsReadKind is 00185's read kind -- a member of operator_read_tickets_kind_check. Its
// parameter object is EXACTLY {}: one short list, no page, no tenant.
const deletionRequestsReadKind = "deletion_requests"

// The four kinds of migration 00185 (CHECK order: after oauth_client_disabled). The read's row names
// nothing (operator_audit_log_deletion_read_shape); the three writes' rows name their tenant and nothing
// else (operator_audit_log_tenant_write_shape) -- an id naming no request too.
const (
	OperatorAuditBusinessDeletionRead       OperatorAuditKind = "business_deletion_read"
	OperatorAuditBusinessDeletionApproved   OperatorAuditKind = "business_deletion_approved"
	OperatorAuditBusinessDeletionCancelled  OperatorAuditKind = "business_deletion_cancelled"
	OperatorAuditBusinessDeletionRenotified OperatorAuditKind = "business_deletion_renotified"
)

// The four statements; phase one of the read is beginOperatorReadSQL. Mirrored in
// db/queries/operator.sql.
const (
	approveBusinessDeletionSQL  = `SELECT public.op_approve_business_deletion($1, $2, $3)`
	cancelBusinessDeletionSQL   = `SELECT public.op_cancel_business_deletion($1, $2, $3)`
	renotifyBusinessDeletionSQL = `SELECT public.op_renotify_business_deletion($1, $2, $3)`
	readDeletionRequestsSQL     = `SELECT id, tenant_id, tenant_name, requested_at, approved_at, completed_at, cancelled_at,
       confirm_pending, confirm_attempts, days_left
FROM public.op_read_deletion_requests($1, $2)`
)

// MaxDeletionConfirmAttempts is business_deletion_requests_confirm_attempts_range's bound: the
// completion e-mail is tried at most this many times (ADR 0051 §2.9.10).
const MaxDeletionConfirmAttempts = 5

// DeletionRequestRow is one row of op_read_deletion_requests -- ADR 0051 §2.9.6's fixed column list.
// The confirmation ADDRESS is never in it: ConfirmPending says only whether one is held.
type DeletionRequestRow struct {
	ID              uuid.UUID
	TenantID        uuid.UUID
	TenantName      string
	RequestedAt     time.Time
	ApprovedAt      *time.Time
	CompletedAt     *time.Time
	CancelledAt     *time.Time
	ConfirmPending  bool
	ConfirmAttempts int16
	// DaysLeft is the 30 days of K-A counted from RequestedAt for an open request (negative: overdue),
	// nil for a completed or cancelled one.
	DaysLeft *int32
}

// Open reports whether the request is neither completed nor cancelled -- pending or approved.
func (r DeletionRequestRow) Open() bool { return r.CompletedAt == nil && r.CancelledAt == nil }

// AwaitingApproval reports whether the request is open and not approved yet.
func (r DeletionRequestRow) AwaitingApproval() bool { return r.Open() && r.ApprovedAt == nil }

// ApprovedNotCompleted is the list's "approved, not completed": the erasure is owed.
func (r DeletionRequestRow) ApprovedNotCompleted() bool { return r.Open() && r.ApprovedAt != nil }

// ConfirmationNotSent is the list's "completed, confirmation not sent": the erasure ran, the e-mail is owed.
func (r DeletionRequestRow) ConfirmationNotSent() bool {
	return r.CompletedAt != nil && r.ConfirmPending
}

// ConfirmationFailed is the list's "confirmation failed": every send was tried and the address dropped
// (ADR 0051 §2.9.10: confirm_attempts = 5 AND confirm_to IS NULL).
func (r DeletionRequestRow) ConfirmationFailed() bool {
	return r.CompletedAt != nil && !r.ConfirmPending && r.ConfirmAttempts >= MaxDeletionConfirmAttempts
}

// NoAddressOnFile is the list's "No email address on file": an open request (waiting or approved) that holds no
// confirmation address -- one born with confirm_to NULL (coordinator decision for the user, 2026-12-28). The reason
// is that NO PRODUCT WRITER clears an open request's address, not that the database forbids it: 00185's one-way
// trigger refuses only a NULL -> value rewrite, and tappa_app holds UPDATE (confirm_to) (00185's grant), so a new
// writer could clear it. Today the trigger's own clearing runs only on the cancellation, which closes the request
// (state_is_one_way, "A cancelled request is sent nothing"), and the send that clears it runs only once the request
// is completed (ADR 0051 §2.9.10's order: completed_at, then the e-mail; not built yet). The one writer that births a
// request without an address is tappa_readwrite's copied INSERT, which loses confirm_to -- only where
// deploy/db/scoped-access.sql has been run (it is applied by hand, in production only); the owner's own request
// always names an address (tenant.BusinessDeletions.Request refuses an owner with none).
func (r DeletionRequestRow) NoAddressOnFile() bool { return r.Open() && !r.ConfirmPending }

// CompletedWithoutAddress is the list's "Completed, no confirmation sent (no address)": a completed request that
// holds no address and counts no send. A completed request is never cancelled (00185's trigger), and no product
// writer but the send clears a completed request's address (the same caveat as NoAddressOnFile: tappa_app's grant
// would allow another); §2.9.10's sends are counted in confirm_attempts, so a cleared address with 0 sends is an
// address the request never held. 🔴 THIS RESTS ON THE SENDER, NOT BUILT YET (internal/domain/tenant/erasurequeue.go,
// ADR 0051 §2.9.10, bedel 21): its successful send must increment confirm_attempts in the SAME UPDATE that sets
// confirm_to = NULL, or a first-try success reads as "no address" here. Named ambiguity, ADR 0051 §2.9.10: a success
// on the 5th attempt leaves confirm_attempts = 5 AND confirm_to IS NULL, which ConfirmationFailed reads as failed.
func (r DeletionRequestRow) CompletedWithoutAddress() bool {
	return r.CompletedAt != nil && !r.ConfirmPending && r.ConfirmAttempts == 0
}

// DeletionRequests is the two-phase read of ADR 0021 §2 v for the business deletion requests:
// op_begin_read writes the read's 'read' row (target_scope 'deletion_requests', no page, no tenant,
// detail {}) and a ticket bound to the session and {}; op_read_deletion_requests consumes it, writes the
// operator's 'business_deletion_read' row and returns the list, oldest first. A dead session is
// ErrOperatorRefused, and so is a pgx.Tx (the two phases are two transactions only on a pool).
func DeletionRequests(ctx context.Context, c OperatorConn, sessionHash string) ([]DeletionRequestRow, error) {
	t, err := beginOperatorRead(ctx, c, sessionHash, deletionRequestsReadKind, []byte(`{}`))
	if err != nil {
		return nil, err
	}
	rows, err := c.Query(ctx, readDeletionRequestsSQL, sessionHash, t.reveal())
	if err != nil {
		return nil, operatorErr("read deletion requests", err)
	}
	defer rows.Close()
	var out []DeletionRequestRow
	for rows.Next() {
		var r DeletionRequestRow
		if err := rows.Scan(&r.ID, &r.TenantID, &r.TenantName, &r.RequestedAt, &r.ApprovedAt, &r.CompletedAt,
			&r.CancelledAt, &r.ConfirmPending, &r.ConfirmAttempts, &r.DaysLeft); err != nil {
			return nil, operatorErr("read deletion requests", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, operatorErr("read deletion requests", err)
	}
	return out, nil
}

// ApproveBusinessDeletion is op_approve_business_deletion: for an OPEN request of the tenant (not
// approved, cancelled or completed) the approval and -- only while the tenant is not suspended -- the
// suspension for customer_request with the tenant's 'tenant.suspended' row; on every accepted call the
// operator's 'business_deletion_approved' row naming the tenant.
func ApproveBusinessDeletion(ctx context.Context, c OperatorConn, sessionHash string, tenantID, requestID uuid.UUID) error {
	_, err := c.Exec(ctx, approveBusinessDeletionSQL, sessionHash, tenantID, requestID)
	return operatorErr("approve business deletion", err)
}

// CancelBusinessDeletion is op_cancel_business_deletion: for a request of the tenant that is neither
// cancelled nor completed the cancellation (its address cleared) and -- only when it was approved and the
// tenant's suspension reason is still customer_request -- the suspension lifted with the tenant's
// 'tenant.reinstated' row; on every accepted call the operator's 'business_deletion_cancelled' row.
func CancelBusinessDeletion(ctx context.Context, c OperatorConn, sessionHash string, tenantID, requestID uuid.UUID) error {
	_, err := c.Exec(ctx, cancelBusinessDeletionSQL, sessionHash, tenantID, requestID)
	return operatorErr("cancel business deletion", err)
}

// RenotifyBusinessDeletion is op_renotify_business_deletion: the operator's
// 'business_deletion_renotified' row naming the tenant, on every accepted call, and nothing else.
func RenotifyBusinessDeletion(ctx context.Context, c OperatorConn, sessionHash string, tenantID, requestID uuid.UUID) error {
	_, err := c.Exec(ctx, renotifyBusinessDeletionSQL, sessionHash, tenantID, requestID)
	return operatorErr("renotify business deletion", err)
}

// The four methods below are internal/handler/operator's DeletionRequestStore (M16-55, migration
// 00185). Same shape as the methods in operatorpool.go: each write is one statement on the POOL, the
// read two (op_begin_read + the list).

// DeletionRequests is the business deletion request list, a two-phase read.
func (o *OperatorDB) DeletionRequests(ctx context.Context, sessionHash string) ([]DeletionRequestRow, error) {
	return DeletionRequests(ctx, o.pool, sessionHash)
}

// ApproveBusinessDeletion is op_approve_business_deletion.
func (o *OperatorDB) ApproveBusinessDeletion(ctx context.Context, sessionHash string, tenantID, requestID uuid.UUID) error {
	return ApproveBusinessDeletion(ctx, o.pool, sessionHash, tenantID, requestID)
}

// CancelBusinessDeletion is op_cancel_business_deletion.
func (o *OperatorDB) CancelBusinessDeletion(ctx context.Context, sessionHash string, tenantID, requestID uuid.UUID) error {
	return CancelBusinessDeletion(ctx, o.pool, sessionHash, tenantID, requestID)
}

// RenotifyBusinessDeletion is op_renotify_business_deletion.
func (o *OperatorDB) RenotifyBusinessDeletion(ctx context.Context, sessionHash string, tenantID, requestID uuid.UUID) error {
	return RenotifyBusinessDeletion(ctx, o.pool, sessionHash, tenantID, requestID)
}
