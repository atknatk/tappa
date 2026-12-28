package db

// businessdeletionaddress_test.go -- what op_read_deletion_requests returns for a request that never held a
// confirmation address, beside the states the operator's list must keep telling apart from it (op-deletion-no-address,
// coordinator decision for the user, 2026-12-28; migration 00185, ADR 0051 §2.9.10). The read never returns the
// address: the list tells the states apart from confirm_pending, confirm_attempts and the three stamps alone.

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// TestBusinessDeletion_TheReadTellsARequestWithNoAddressApart: each state is written and read back through the
// ticketed read. The approval and the cancellation are the operator's own calls (op_approve_business_deletion,
// op_cancel_business_deletion as tappa_operator, on the live session); the completion and the sends are tappa_app's,
// as the eraser and the (not yet built) sender would write them. ONE NAMED DEVIATION: the address-less request is
// inserted by tappa_app with confirm_to NULL. In production the writer that births one is tappa_readwrite's copied
// INSERT, which exists only where deploy/db/scoped-access.sql has been run; in dev and CI that role holds no grant,
// and the owner's own request (tenant.BusinessDeletions.Request) always names an address. The row is the same either
// way: 00185's INSERT trigger stamps it alike. A request born without an address reads confirm_pending false and
// confirm_attempts 0 while open and once completed; a completed request whose address a successful send cleared
// reads confirm_pending false with its send counted; a pending, a failed and a cancelled request read as 00185
// says; and the list's two predicates name the address-less request and no other. The ticket comes from a
// committed transaction; the read and its fixtures are rolled back.
func TestBusinessDeletion_TheReadTellsARequestWithNoAddressApart(t *testing.T) {
	lctx, live := opLiveFixture(t)
	c := live.connect(t, lctx)
	begin := asOperatorTx(t, lctx, c)
	var ticket string
	if err := begin.QueryRow(lctx, beginOperatorReadSQL, live.hash, deletionRequestsReadKind, []byte(`{}`)).Scan(&ticket); err != nil {
		t.Fatalf("op_begin_read: %v", err)
	}
	if err := begin.Commit(lctx); err != nil {
		t.Fatal(err)
	}
	read, err := c.BeginTx(lctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = read.Rollback(context.Background()) }()

	const (
		// The operator's two writes, as tappa_operator: ($1 session, $2 tenant, $3 request).
		approve = approveBusinessDeletionSQL
		cancel  = cancelBusinessDeletionSQL
		// The eraser's last write (db/queries/businesserase.sql CompleteBusinessDeletionRequest), as tappa_app -- with
		// clock_timestamp() for its now(): in this one transaction now() is the transaction's start, earlier than the
		// approval's clock_timestamp(), and business_deletion_requests_completed_approved refuses a completion before
		// its approval. The eraser's own transaction always comes after the approval's.
		complete = `UPDATE business_deletion_requests SET completed_at = clock_timestamp() WHERE id = $1`
		// §2.9.10's sends, as tappa_app: a failed send counts; a successful one counts and clears the address.
		failedSend = `UPDATE business_deletion_requests SET confirm_attempts = confirm_attempts + 1 WHERE id = $1`
		sentSend   = `UPDATE business_deletion_requests SET confirm_attempts = confirm_attempts + 1, confirm_to = NULL WHERE id = $1`
		giveUp     = `UPDATE business_deletion_requests SET confirm_attempts = 5, confirm_to = NULL WHERE id = $1`
	)
	type step struct {
		app bool
		sql string
	}
	// approved proves the operator's approval was written (approved_at), so a row that reads "open" after an
	// approve step is the approved state, not a request the approval missed.
	type want struct {
		open, approved, completed, cancelled, pending bool
		attempts                                      int16
	}
	// onFile and done are the list's two predicates: NoAddressOnFile ("No email address on file") and
	// CompletedWithoutAddress ("Completed, no confirmation sent (no address)").
	cases := []struct {
		name         string
		address      bool
		steps        []step
		want         want
		onFile, done bool
	}{
		{"open, no address", false, nil, want{open: true}, true, false},
		{"approved, no address", false, []step{{false, approve}}, want{open: true, approved: true}, true, false},
		{"open, an address held", true, nil, want{open: true, pending: true}, false, false},
		{"completed, no address", false, []step{{false, approve}, {true, complete}}, want{approved: true, completed: true}, false, true},
		{"completed after a successful send", true, []step{{false, approve}, {true, complete}, {true, sentSend}},
			want{approved: true, completed: true, attempts: 1}, false, false},
		{"completed, the confirmation pending", true, []step{{false, approve}, {true, complete}, {true, failedSend}, {true, failedSend}},
			want{approved: true, completed: true, pending: true, attempts: 2}, false, false},
		{"completed, the confirmation failed at 5 tries", true, []step{{false, approve}, {true, complete}, {true, giveUp}},
			want{approved: true, completed: true, attempts: 5}, false, false},
		{"cancelled", true, []step{{false, cancel}}, want{cancelled: true}, false, false},
	}
	ids := make(map[uuid.UUID]int, len(cases))
	for i, cs := range cases {
		b := bdNewBusiness(t, lctx, read, "", "")
		var to *string
		if cs.address {
			a := bdAddress
			to = &a
		}
		var id uuid.UUID
		if err := bdAsApp(t, lctx, read, b.tenant, func(sp pgx.Tx) error {
			return sp.QueryRow(lctx, `INSERT INTO business_deletion_requests (tenant_id, requested_by, confirm_to)
			                          VALUES ($1, $2, $3) RETURNING id`, b.tenant, b.owner, to).Scan(&id)
		}); err != nil {
			t.Fatalf("%s: the request, as tappa_app: %v", cs.name, err)
		}
		for _, s := range cs.steps {
			if s.app {
				err = bdAsApp(t, lctx, read, b.tenant, func(sp pgx.Tx) error {
					_, err := sp.Exec(lctx, s.sql, id)
					return err
				})
			} else {
				err = opExecAs(t, lctx, read, "tappa_operator", s.sql, live.hash, b.tenant, id)
			}
			if err != nil {
				t.Fatalf("%s: %s: %v", cs.name, s.sql, err)
			}
		}
		ids[id] = i
	}

	if _, err := read.Exec(lctx, `SET LOCAL SESSION AUTHORIZATION tappa_operator`); err != nil {
		t.Fatal(err)
	}
	rows, err := read.Query(lctx, readDeletionRequestsSQL, live.hash, ticket)
	if err != nil {
		t.Fatalf("the read: %v", err)
	}
	got := make(map[int]DeletionRequestRow, len(cases))
	for rows.Next() {
		var r DeletionRequestRow
		if err := rows.Scan(&r.ID, &r.TenantID, &r.TenantName, &r.RequestedAt, &r.ApprovedAt, &r.CompletedAt,
			&r.CancelledAt, &r.ConfirmPending, &r.ConfirmAttempts, &r.DaysLeft); err != nil {
			t.Fatalf("the read: %v", err)
		}
		if i, ok := ids[r.ID]; ok {
			got[i] = r
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("the read: %v", err)
	}
	for i, cs := range cases {
		r, ok := got[i]
		if !ok {
			t.Errorf("%s: the read did not return the request", cs.name)
			continue
		}
		g := want{open: r.Open(), approved: r.ApprovedAt != nil, completed: r.CompletedAt != nil, cancelled: r.CancelledAt != nil,
			pending: r.ConfirmPending, attempts: r.ConfirmAttempts}
		if g != cs.want {
			t.Errorf("%s: the read says %+v, want %+v", cs.name, g, cs.want)
		}
		if r.NoAddressOnFile() != cs.onFile || r.CompletedWithoutAddress() != cs.done {
			t.Errorf("%s: NoAddressOnFile %v, CompletedWithoutAddress %v; want %v, %v", cs.name,
				r.NoAddressOnFile(), r.CompletedWithoutAddress(), cs.onFile, cs.done)
		}
	}
}
