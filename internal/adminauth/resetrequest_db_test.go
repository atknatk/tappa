package adminauth

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// The tests for "who gets a recovery link" (M7-04 phase B), against REAL Postgres.
//
// THEY CANNOT BE FAKED, and that is not a preference: the question this file answers
// is decided by a SECURITY DEFINER function's ORDER BY (00017), by RLS on
// admin_users, and by citext equality. A fake would answer whatever the fake's author
// believed those three do.

// TestIssueForEmail_AnswersTheSameShapeWhateverItFinds is the fifth acceptance
// criterion at the layer that decides it: there is ONE return shape, and an unknown
// address is an empty slice rather than an error a caller could branch on.
func TestIssueForEmail_AnswersTheSameShapeWhateverItFinds(t *testing.T) {
	d := testDB(t)
	ctx := context.Background()
	r := cheapResets(t, d)
	tenantID := newTenantRow(t, d, "Recovery Shape Ltd")
	known := randEmail(t)
	newAdminRow(t, d, tenantID, known, "p", "active", "owner", "Known")

	cases := []struct {
		name  string
		email string
		want  int
	}{
		{"a registered address", known, 1},
		{"an unregistered address", randEmail(t), 0},
		{"an empty address", "", 0},
		{"an address carrying a NUL byte", "a\x00b@example.test", 0},
		{"an address that is not valid UTF-8", "a\xffb@example.test", 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, kept, _, err := r.IssueForEmail(ctx, tc.email)
			if err != nil {
				t.Fatalf("IssueForEmail: %v -- every arm has to answer the same way, and an "+
					"error is a difference a caller can branch on", err)
			}
			if len(got) != tc.want {
				t.Fatalf("got %d link(s), want %d", len(got), tc.want)
			}
			if len(kept) != 0 {
				t.Fatalf("%d live link(s) kept on a first request; nothing was live yet", len(kept))
			}
		})
	}
}

// TestIssueForEmail_DeliversToTheAddressOnTheRow is acceptance criterion 3, and the
// SPELLING is the whole measurement.
//
// 🔴 THE CONTROL INPUT IS NOT DERIVED FROM THE MECHANISM. The address is written into
// admin_users in one spelling and looked up in another, and what proves the test is
// looking at the right thing is that the LOOKUP SUCCEEDS AT ALL: citext equality is
// what makes the two one identity, and if it did not the arm would find zero rows and
// the assertion below would never run. So the same fact that creates the hazard also
// arms the test.
func TestIssueForEmail_DeliversToTheAddressOnTheRow(t *testing.T) {
	d := testDB(t)
	ctx := context.Background()
	r := cheapResets(t, d)
	tenantID := newTenantRow(t, d, "Recovery Spelling Ltd")

	stored := randEmail(t) // lower case, by construction
	typed := strings.ToUpper(stored)
	if typed == stored {
		t.Fatal("the two spellings are identical, so this test would pass without measuring anything")
	}
	newAdminRow(t, d, tenantID, stored, "p", "active", "owner", "Spelling")

	grants, _, _, err := r.IssueForEmail(ctx, typed)
	if err != nil {
		t.Fatalf("IssueForEmail: %v", err)
	}
	if len(grants) != 1 {
		t.Fatalf("got %d link(s) for a differently-cased spelling of a real address, want 1 -- "+
			"if this is 0, citext equality is not doing what the rest of the test assumes", len(grants))
	}
	if grants[0].Recipient != stored {
		t.Errorf("recipient = %q, want the address ON THE ROW (%q). The caller typed %q, and "+
			"citext equality is case-insensitive while an SMTP local-part is not -- so "+
			"delivering the typed spelling can be delivering to a different mailbox.",
			grants[0].Recipient, stored, typed)
	}
}

// TestIssueForEmail_MintsForTheSignInWindowAndNoWider is ResetWindow's argument,
// executed.
//
// ⚠️ THE ROWS ARE PLANTED IN SEPARATE TENANTS, which is the only shape the schema
// allows: admin_users.email is UNIQUE per tenant, so an address that resolves to N
// identities is N businesses. That is exactly the shape the sign-in picker exists for
// and the shape M7-02 made an attacker able to create.
func TestIssueForEmail_MintsForTheSignInWindowAndNoWider(t *testing.T) {
	d := testDB(t)
	ctx := context.Background()
	// THE OPERATOR-TABLES LOCK, SHARED, FOR THE WHOLE TEST (T329, as TestIssueForEmail_OneWaitBudgetForTheWholeWindow):
	// internal/db's Down walks (opTx, EXCLUSIVE) hold ACCESS EXCLUSIVE on admin_users and tenants, and each of the
	// window's mints waits only for what is left of ResetMintLockWait -- one landing mid-window stalled three accounts:
	// "got 5 link(s) for an address resolving to 11 identities" (CI 51472341484, at 2aed898d). newAdminRow holds the
	// lock only around its insert. The window is this test's subject; a lock it does not hold is not.
	holdTablesLock(t)
	r := cheapResets(t, d)
	shared := randEmail(t)

	const planted = MaxCandidates + 3
	var tenants []uuid.UUID
	for i := 0; i < planted; i++ {
		tid := newTenantRow(t, d, "Recovery Window Ltd")
		newAdminRow(t, d, tid, shared, "p", "active", "owner", "Crowded")
		tenants = append(tenants, tid)
	}

	grants, _, stalled, err := r.IssueForEmail(ctx, shared)
	if err != nil {
		t.Fatalf("IssueForEmail: %v", err)
	}
	if len(grants) != ResetWindow {
		// The stalled count tells a lock held elsewhere (grants + stalled == ResetWindow) from a window of the wrong
		// width (they do not add up).
		t.Fatalf("got %d link(s) and %d stalled for an address resolving to %d identities, want exactly "+
			"ResetWindow (%d) links.\nFewer would refuse recovery to somebody who CAN sign in; "+
			"more would mint a credential that cannot restore a sign-in, because "+
			"Authenticate compares only the first %d.",
			len(grants), len(stalled), planted, ResetWindow, MaxCandidates)
	}
	// AND THEY ARE THE FIRST ONES, which is what makes the window the SAME window
	// sign-in uses. The resolver orders by created_at, so the first ResetWindow
	// tenants planted are the ones that must appear.
	inWindow := map[uuid.UUID]bool{}
	for _, g := range grants {
		inWindow[g.Issued.Reset.TenantID] = true
	}
	for i, tid := range tenants[:ResetWindow] {
		if !inWindow[tid] {
			t.Errorf("the identity planted at position %d is inside the sign-in window and got "+
				"no link", i)
		}
	}
	for i, tid := range tenants[ResetWindow:] {
		if inWindow[tid] {
			t.Errorf("the identity planted at position %d is OUTSIDE the sign-in window and got "+
				"a link; resetting a password there cannot restore a sign-in",
				i+ResetWindow)
		}
	}
}

// TestIssueForEmail_SkipsDisabledIdentitiesWithoutFreeingTheirSlot holds both halves
// of a decision that is easy to get half-right.
func TestIssueForEmail_SkipsDisabledIdentitiesWithoutFreeingTheirSlot(t *testing.T) {
	d := testDB(t)
	ctx := context.Background()
	r := cheapResets(t, d)
	shared := randEmail(t)

	// One disabled identity first (oldest, so it takes slot 0), then MaxCandidates
	// active ones. The disabled row occupies a slot: if it did NOT, the last active
	// identity would slide into the window and get a link.
	disabledTenant := newTenantRow(t, d, "Recovery Disabled Ltd")
	newAdminRow(t, d, disabledTenant, shared, "p", "disabled", "owner", "Switched Off")
	var active []uuid.UUID
	for i := 0; i < MaxCandidates; i++ {
		tid := newTenantRow(t, d, "Recovery Active Ltd")
		newAdminRow(t, d, tid, shared, "p", "active", "owner", "Still Here")
		active = append(active, tid)
	}

	grants, _, _, err := r.IssueForEmail(ctx, shared)
	if err != nil {
		t.Fatalf("IssueForEmail: %v", err)
	}
	if len(grants) != MaxCandidates-1 {
		t.Fatalf("got %d link(s), want %d: the disabled identity gets none AND keeps its slot, "+
			"so the last active one stays outside the window. If this is %d, dropping "+
			"disabled rows BEFORE the cap has made the window's contents depend on how "+
			"many disabled rows an address has -- which is a fact about the database that "+
			"the number of arriving emails would then answer.",
			len(grants), MaxCandidates-1, MaxCandidates)
	}
	for _, g := range grants {
		if g.Issued.Reset.TenantID == disabledTenant {
			t.Error("a disabled administrator was handed a recovery link; that is a write to an " +
				"account somebody deliberately switched off")
		}
		if g.Issued.Reset.TenantID == active[len(active)-1] {
			t.Error("the identity outside the window got a link, so the disabled row did not " +
				"keep its slot")
		}
	}
}

// TestIssueForEmail_KeepsTheLiveLinkAndRetiresNothing is ADR 0015's harm (a) on the
// request path, CLOSED (M10 EM-7C). Before EM-7C this test was
// "RetiresTheEarlierLinkAndSaysHowMany": the second request killed the first link
// and the trail's retired_count was the only defence. Now a request that finds a live
// link mints nothing, retires nothing and hands back the live link's record — however
// many times it is asked (25 here, more than the 20 a day the per-mailbox counter of
// EM-7C's second round allowed).
func TestIssueForEmail_KeepsTheLiveLinkAndRetiresNothing(t *testing.T) {
	d := testDB(t)
	ctx := context.Background()
	r := cheapResets(t, d)
	tenantID := newTenantRow(t, d, "Recovery Keeping Ltd")
	email := randEmail(t)
	victim := newAdminRow(t, d, tenantID, email, "p", "active", "owner", "Victim")

	first, kept, _, err := r.IssueForEmail(ctx, email)
	if err != nil || len(first) != 1 || len(kept) != 0 {
		t.Fatalf("first IssueForEmail: %v, %d link(s), %d kept", err, len(first), len(kept))
	}
	if got := first[0].Issued.Reset.RetiredCount; got != 0 {
		t.Errorf("the first request retired %d link(s), want 0", got)
	}

	for i := 0; i < 25; i++ {
		again, kept, stalled, err := r.IssueForEmail(ctx, email)
		// A STALL IS NOT AN ANSWER: the request's lock waits ran out (ResetMintLockWait, 150 ms) before it
		// read the live links, so it wrote nothing and learned nothing -- on the shared test database
		// another package's test can hold a lock the issuing transaction reads behind (CI 51549184452:
		// "request 6 kept []"). The same request is asked again; what is judged is an answer.
		asked := 1
		for until := time.Now().Add(liveLinkStallWindow); err == nil && len(stalled) > 0 && len(again) == 0 && len(kept) == 0 &&
			time.Now().Before(until); {
			if len(stalled) != 1 || stalled[0].AdminUserID != victim {
				t.Fatalf("request %d stalled %+v, want at most the victim's account", i+2, stalled)
			}
			time.Sleep(50 * time.Millisecond)
			again, kept, stalled, err = r.IssueForEmail(ctx, email)
			asked++
		}
		// Logged whenever the request was asked again (25 requests: a line each would bury the rest): a request that
		// always stalls once would stay green, and these lines show it.
		if asked > 1 {
			t.Logf("request %d: asked %d time(s); last answer %v, %d minted, %d kept, %d stalled", i+2, asked, err, len(again), len(kept), len(stalled))
		}
		if err != nil {
			t.Fatalf("request %d: %v", i+2, err)
		}
		if len(again) != 0 {
			t.Fatalf("request %d minted %d link(s) while the account held a live one -- every "+
				"such mint retires the owner's pending link (harm (a)) and sends one more "+
				"e-mail to the same inbox", i+2, len(again))
		}
		if len(kept) != 1 || kept[0].ID != first[0].Issued.Reset.ID || kept[0].AdminUserID != victim {
			t.Fatalf("request %d kept %+v, want exactly the live link %v", i+2, kept, first[0].Issued.Reset.ID)
		}
	}
	if ids := liveLinkIDs(t, d, tenantID, victim); len(ids) != 1 || ids[0] != first[0].Issued.Reset.ID {
		t.Fatalf("live links after 25 more requests = %v, want only the first one", ids)
	}
	// AND THE FIRST LINK REALLY WORKS, which is the property rather than the count.
	if _, _, err := r.Consume(ctx, first[0].Issued.Token, "a-brand-new-password"); err != nil {
		t.Errorf("the owner's link was unusable after 25 requests by somebody else: %v", err)
	}
}

// liveLinkStallWindow is how long TestIssueForEmail_KeepsTheLiveLinkAndRetiresNothing keeps asking a
// stalled request again before judging what it got: bounded by time, not by count, because what stalls
// it is another test's lock, and the longest measured on the same day was a holding Down walk's ACCESS
// EXCLUSIVE on admin_users and tenants, 593-913 ms (opAtVersion(62)). 10 s is the backfill tests'
// lock_timeout (bfLockTimeout); a stall writes nothing, so waiting longer costs only time.
const liveLinkStallWindow = 10 * time.Second

// TestNoticeRecipient_IsTheAddressOnTheRowAndNothingElse is where the "your password
// was changed" notice (M10 EM-9) gets its address, against REAL Postgres: the
// administrator's OWN row, in the spelling the row stores, read inside that row's own
// tenant — and "" (nowhere to send, not an error) for every row it must not reach.
//
// 🔴 THE CROSS-TENANT ARM IS THE ONE A FAKE COULD NOT HAVE: the right administrator id
// asked for under ANOTHER tenant's id reads nothing, because RLS and the query's own
// tenant predicate both scope the read (§4.5). A positive control runs first, so a ""
// below cannot be an empty fixture.
func TestNoticeRecipient_IsTheAddressOnTheRowAndNothingElse(t *testing.T) {
	d := testDB(t)
	ctx := context.Background()
	r := cheapResets(t, d)
	home := newTenantRow(t, d, "Notice Home Ltd")
	other := newTenantRow(t, d, "Notice Other Ltd")

	// The row stores an upper-cased spelling: the notice must carry THAT spelling.
	stored := strings.ToUpper(randEmail(t))
	active := newAdminRow(t, d, home, stored, "p", "active", "owner", "Notice Owner")
	disabled := newAdminRow(t, d, home, randEmail(t), "p", "disabled", "manager", "Notice Disabled")
	// admin_users.email is nullable (00006); newAdminRow always writes one. The row is COMMITTED, so
	// it is written under the operator-tables lock exactly as newAdminRow writes its own: held shared
	// around the insert (holdTablesLock says why; newAdminRow released it on return, so the calls
	// above hold nothing here -- cmd/opadmin's TestTablesLock_AdminRowsAreWrittenUnderTheHolder).
	noAddress, digest := uuid.New(), fixtureDigest(t, "p")
	release := holdTablesLock(t)
	err := d.WithTenant(ctx, home, func(ctx context.Context, tx pgx.Tx) error {
		_, e := tx.Exec(ctx,
			`INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role, status)
			 VALUES ($1, $2, 'Notice Nowhere', NULL, $3, 'owner', 'active')`,
			noAddress, home, digest)
		return e
	})
	release()
	if err != nil {
		t.Fatalf("inserting an administrator with no address: %v", err)
	}

	got, err := r.NoticeRecipient(ctx, home, active)
	if err != nil {
		t.Fatalf("NoticeRecipient(active): %v", err)
	}
	if got != stored {
		t.Fatalf("CONTROL: the active administrator's notice goes to %q, want the row's own spelling %q", got, stored)
	}
	for _, tc := range []struct {
		name            string
		tenant, adminID uuid.UUID
	}{
		{"a disabled administrator", home, disabled},
		{"an administrator with no address", home, noAddress},
		{"the right administrator under another tenant", other, active},
		{"an unknown id", home, uuid.New()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := r.NoticeRecipient(ctx, tc.tenant, tc.adminID)
			if err != nil {
				t.Fatalf("NoticeRecipient: %v -- nowhere to send is an answer, not an error", err)
			}
			if got != "" {
				t.Error("got an address for a row the notice must not reach")
			}
		})
	}
}
