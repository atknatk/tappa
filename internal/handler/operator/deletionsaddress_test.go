package operator_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/db"
)

// The two operator-only sentences for a request that never held a confirmation address (coordinator decision for
// the user, 2026-12-28): one beside an open request's status, one as a completed request's status.
const (
	noAddressOpenLine = "No email address on file"
	noAddressDone     = "Completed, no confirmation sent (no address)"
)

// addressCase is one request of the list and what its row must and must not say. want and absent are matched as a
// whole element text (">" + text + "<"), so a status that only starts with a wanted text does not pass.
type addressCase struct {
	name   string
	row    db.DeletionRequestRow
	want   []string
	absent []string
}

// addressCases are the request states that bear on the confirmation address, each built from the read's columns
// alone (confirm_pending, confirm_attempts and the three stamps -- the address itself is never read).
func addressCases(now time.Time) []addressCase {
	day := func(n int32) *int32 { return &n }
	at := func(d time.Duration) *time.Time { x := now.Add(d); return &x }
	n := 0
	mk := func(name string) db.DeletionRequestRow {
		n++
		return db.DeletionRequestRow{
			ID:          uuid.MustParse(fmt.Sprintf("73000000-0000-4000-8000-%012d", n)),
			TenantID:    uuid.MustParse(fmt.Sprintf("73000000-0000-4000-8000-%012d", 100+n)),
			TenantName:  name,
			RequestedAt: now.Add(-48 * time.Hour),
		}
	}
	completedOn := now.Add(-time.Hour).UTC().Format("2 January 2006")

	openNoAddr := mk("Example Bistro")
	openNoAddr.DaysLeft = day(28)

	approvedNoAddr := mk("Example Bakery")
	approvedNoAddr.ApprovedAt, approvedNoAddr.DaysLeft = at(-24*time.Hour), day(20)

	openWithAddr := mk("Example Diner")
	openWithAddr.ConfirmPending, openWithAddr.DaysLeft = true, day(27)

	doneNoAddr := mk("Example Cafe")
	doneNoAddr.ApprovedAt, doneNoAddr.CompletedAt = at(-48*time.Hour), at(-time.Hour)

	// ADR 0051 §2.9.10: a successful send clears the address; the send is counted, so attempts is at least 1.
	sent := mk("Example Canteen")
	sent.ApprovedAt, sent.CompletedAt, sent.ConfirmAttempts = at(-48*time.Hour), at(-time.Hour), 1

	pending := mk("Example Grill")
	pending.ApprovedAt, pending.CompletedAt, pending.ConfirmPending, pending.ConfirmAttempts = at(-48*time.Hour), at(-time.Hour), true, 2

	failed := mk("Example Kitchen")
	failed.ApprovedAt, failed.CompletedAt, failed.ConfirmAttempts = at(-48*time.Hour), at(-time.Hour), db.MaxDeletionConfirmAttempts

	cancelled := mk("Example Tavern")
	cancelled.CancelledAt = at(-time.Hour)

	return []addressCase{
		{"open, no address", openNoAddr,
			[]string{"Waiting for approval — 28 days left", noAddressOpenLine}, []string{noAddressDone}},
		{"approved, no address", approvedNoAddr,
			[]string{"Approved, not completed — 20 days left", noAddressOpenLine}, []string{noAddressDone}},
		{"open, an address held", openWithAddr,
			[]string{"Waiting for approval — 27 days left"}, []string{noAddressOpenLine, noAddressDone}},
		{"completed, no address", doneNoAddr,
			[]string{noAddressDone}, []string{noAddressOpenLine, "Completed " + completedOn}},
		{"completed after a successful send", sent,
			[]string{"Completed " + completedOn}, []string{noAddressOpenLine, noAddressDone}},
		{"completed, the confirmation pending", pending,
			[]string{"Completed, confirmation not sent (2 of 5 tries)"}, []string{noAddressOpenLine, noAddressDone}},
		{"completed, the confirmation failed at 5 tries", failed,
			[]string{"Completed, confirmation failed"}, []string{noAddressOpenLine, noAddressDone}},
		{"cancelled", cancelled,
			[]string{"Cancelled"}, []string{noAddressOpenLine, noAddressDone}},
	}
}

// TestOperatorDeletions_TheListNamesARequestWithNoAddress: a request that never held a confirmation address
// (confirm_to NULL from its INSERT) says so -- "No email address on file" beside its status while it is open
// (waiting or approved), and "Completed, no confirmation sent (no address)" as its status once completed. A
// request whose address was cleared by a successful send still reads "Completed <date>", and the pending, the
// failed and the cancelled rows read as before. One request per case, drawn alone on /operator/deletions.
func TestOperatorDeletions_TheListNamesARequestWithNoAddress(t *testing.T) {
	g := newRig(t)
	live := g.signIn(g.active())
	for _, c := range addressCases(time.Now()) {
		t.Run(c.name, func(t *testing.T) {
			g.deletions.mu.Lock()
			g.deletions.rows = []db.DeletionRequestRow{c.row}
			g.deletions.mu.Unlock()
			w := g.get("/operator/deletions", live)
			if w.Code != http.StatusOK {
				t.Fatalf("GET /operator/deletions: %d", w.Code)
			}
			body := w.Body.String()
			if !strings.Contains(body, c.row.TenantName) {
				t.Fatalf("PREMISE: the list does not draw %q", c.row.TenantName)
			}
			for _, s := range c.want {
				if !strings.Contains(body, ">"+s+"<") {
					t.Errorf("the row does not say %q", s)
				}
			}
			for _, s := range c.absent {
				if strings.Contains(body, s) {
					t.Errorf("the row says %q", s)
				}
			}
		})
	}
}

// TestOperatorDeletions_TheRetryButtonNamesWhatItRetries: the one renotify button says what it does in each
// state that offers it -- "Run the erasure" on an approved request not yet completed, "Send the confirmation
// again" on a completed request whose confirmation is still pending (coordinator decision for the user,
// 2026-12-28; ADR 0051 §2.9.10: there it only retries the e-mail). Each row is drawn alone, so a label is the
// row's own.
func TestOperatorDeletions_TheRetryButtonNamesWhatItRetries(t *testing.T) {
	const erase, resend = "Run the erasure", "Send the confirmation again"
	g := newRig(t)
	live := g.signIn(g.active())
	_, approved, confirming, _ := deletionRows(time.Now())
	for _, c := range []struct {
		state       string
		row         db.DeletionRequestRow
		want, never string
	}{
		{"approved, not completed", approved, erase, resend},
		{"completed, confirmation not sent", confirming, resend, erase},
	} {
		t.Run(c.state, func(t *testing.T) {
			g.deletions.mu.Lock()
			g.deletions.rows = []db.DeletionRequestRow{c.row}
			g.deletions.mu.Unlock()
			w := g.get("/operator/deletions", live)
			if w.Code != http.StatusOK {
				t.Fatalf("GET /operator/deletions: %d", w.Code)
			}
			body := w.Body.String()
			if !strings.Contains(body, `action="/operator/deletions/`+c.row.ID.String()+`/renotify"`) {
				t.Fatalf("PREMISE: the row offers no renotify button")
			}
			if !strings.Contains(body, ">"+c.want+"<") {
				t.Errorf("the button does not read %q", c.want)
			}
			if strings.Contains(body, c.never) {
				t.Errorf("the row says %q", c.never)
			}
		})
	}
}
