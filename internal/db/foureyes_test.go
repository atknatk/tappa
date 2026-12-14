package db

// foureyes_test.go -- M17-50 (docs/plan/m17-ik.md M17-50; ADR 0052 Ç2; ADR 0037 T148-3): migration 00134 -- four
// eyes on a manual record and the owner's one narrow exception, every review's reviewer an active membership,
// and a claim approved by head office alone. Every probe is the DIRECT STATEMENT as tappa_app in the tenant's
// context (the domain's gates bypassed -- "alan kapısı atlanarak, doğrudan ifadeyle"), in opTx's rolled-back
// transaction and a savepoint that is always rolled back (mlApp), except the race, which needs two committed
// sessions.

import (
	"context"
	"errors"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const feFile = "00134_four_eyes_and_head_office_claim_approval.sql"

const (
	feFourEyes       = "its writer does not decide it while another owner or head-office manager can"
	feActiveReviewer = "the reviewer is not an active manager login of the record's business"
	feClaimHead      = "an approval needs an active owner or an active manager of the whole business"
	feClaimActive    = "the decider is not an active manager login of the claim's business"
)

// feWorld is one business with no holding: a venue, a person nobody is linked to, and the logins a test adds.
type feWorld struct {
	tenant, venue, person uuid.UUID
}

func feNewWorld(t *testing.T, ctx context.Context, tx pgx.Tx) feWorld {
	t.Helper()
	w := feWorld{tenant: opNewTenant(t, ctx, tx, "m17-50 "+opToken(t), 0)}
	if err := tx.QueryRow(ctx, `INSERT INTO locations (tenant_id, name) VALUES ($1, 'M17-50 Venue') RETURNING id`, w.tenant).Scan(&w.venue); err != nil {
		t.Fatalf("venue: %v", err)
	}
	w.person = mlEmployee(t, ctx, tx, w.tenant, w.venue)
	return w
}

// manualFlag writes a manual 'flag' record of the world's person entered by by, as the owner (the manual
// trigger fires for the owner too: by must be an active login of the business).
func (w feWorld) manualFlag(t *testing.T, ctx context.Context, tx pgx.Tx, by uuid.UUID) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := tx.QueryRow(ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type, entered_by, trust)
	                            VALUES ($1, $2, $3, now() - interval '2 hours', 'flag', 'manual', 'in', $4, 0) RETURNING id`,
		w.tenant, w.person, w.venue, by).Scan(&id); err != nil {
		t.Fatalf("a manual flagged record: %v", err)
	}
	return id
}

// manualFlagOf is manualFlag for another person of the world's business.
func (w feWorld) manualFlagOf(t *testing.T, ctx context.Context, tx pgx.Tx, person, by uuid.UUID) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := tx.QueryRow(ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type, entered_by, trust)
	                            VALUES ($1, $2, $3, now() - interval '2 hours', 'flag', 'manual', 'in', $4, 0) RETURNING id`,
		w.tenant, person, w.venue, by).Scan(&id); err != nil {
		t.Fatalf("a manual flagged record: %v", err)
	}
	return id
}

// review is the review's direct statement as tappa_app in the world's context (rolled back).
func (w feWorld) review(t *testing.T, ctx context.Context, tx pgx.Tx, record, reviewer uuid.UUID, outcome string) error {
	t.Helper()
	return mlExec(t, ctx, tx, w.tenant, mlMark{}, mlReviewSQL, w.tenant, record, reviewer, outcome)
}

// feAsActor runs statements as the test's owner connection with the business's context and actor set (the
// product's role and scope writes carry both: 00126's widening trigger and the resolver read them).
func feAsActor(t *testing.T, ctx context.Context, tx pgx.Tx, tenant, actor uuid.UUID, sql string, args ...any) {
	t.Helper()
	aiExec(t, ctx, tx, `SELECT set_config('app.tenant_id', $1, true), set_config('tappa.admin_actor', $2, true)`, tenant.String(), actor.String())
	aiExec(t, ctx, tx, sql, args...)
	aiExec(t, ctx, tx, `SELECT set_config('app.tenant_id', '', true), set_config('tappa.admin_actor', '', true)`)
}

// feSoleOwnerOfHerEntry is the card's case: O wrote a manual record while a branch manager (it is 'flag'),
// was then made an owner by P, and P has since left -- O is the business's only approver.
func feSoleOwnerOfHerEntry(t *testing.T, ctx context.Context, tx pgx.Tx) (w feWorld, o, record uuid.UUID) {
	t.Helper()
	w = feNewWorld(t, ctx, tx)
	p := mlAdmin(t, ctx, tx, w.tenant, "owner", "active")
	o = mlAdmin(t, ctx, tx, w.tenant, "manager", "active")
	aiExec(t, ctx, tx, `UPDATE admin_users SET scope_mode = 'locations' WHERE id = $1`, o)
	record = w.manualFlag(t, ctx, tx, o)
	feAsActor(t, ctx, tx, w.tenant, p, `UPDATE admin_users SET role = 'owner' WHERE id = $1`, o)
	aiExec(t, ctx, tx, `UPDATE admin_users SET status = 'disabled' WHERE id = $1`, p)
	return w, o, record
}

// TestFourEyes00134_AWriterDoesNotDecideTheirManualRecord: the writer of a manual 'flag' record is refused on it
// (manual_review_four_eyes) -- a head-office manager in every case, an approval and a rejection alike, and even
// when they are the business's only other login. CONTROLS: an owner and another head-office manager decide the
// same record; the writer decides somebody else's manual record and a tap record.
func TestFourEyes00134_AWriterDoesNotDecideTheirManualRecord(t *testing.T) {
	ctx, tx := opTx(t)
	w := mlNewWorld(t, ctx, tx)
	own := mlManualFlagged(t, ctx, tx, w, w.eOther, w.head2)
	other := mlManualFlagged(t, ctx, tx, w, w.eOther, w.head)
	tap := mlFlagged(t, ctx, tx, w, w.eOther)
	for _, outcome := range []string{"approved", "rejected"} {
		mlRefused(t, mlExec(t, ctx, tx, w.km, mlMark{}, mlReviewSQL, w.km, own, w.head2, outcome), mlCodeCheck,
			"manual_review_four_eyes", feFourEyes, "the writer's "+outcome+" of their own manual record")
		mlPasses(t, mlExec(t, ctx, tx, w.km, mlMark{}, mlReviewSQL, w.km, own, w.ownerU, outcome), "CONTROL: an owner's "+outcome)
		mlPasses(t, mlExec(t, ctx, tx, w.km, mlMark{}, mlReviewSQL, w.km, own, w.head, outcome), "CONTROL: another head-office manager's "+outcome)
		mlPasses(t, mlExec(t, ctx, tx, w.km, mlMark{}, mlReviewSQL, w.km, other, w.head2, outcome), "CONTROL: the writer decides another's manual record")
		mlPasses(t, mlExec(t, ctx, tx, w.km, mlMark{}, mlReviewSQL, w.km, tap, w.head2, outcome), "CONTROL: the writer decides a tap record")
	}

	// A head-office manager who is the business's only approver besides nobody: still refused (the exception is
	// an owner's alone).
	lone := feNewWorld(t, ctx, tx)
	owner := mlAdmin(t, ctx, tx, lone.tenant, "owner", "active")
	m := mlAdmin(t, ctx, tx, lone.tenant, "manager", "active")
	record := lone.manualFlag(t, ctx, tx, m)
	aiExec(t, ctx, tx, `UPDATE admin_users SET status = 'disabled' WHERE id = $1`, owner)
	mlRefused(t, lone.review(t, ctx, tx, record, m, "approved"), mlCodeCheck, "manual_review_four_eyes", feFourEyes,
		"a head-office manager with no other approver, on their own manual record")
}

// TestFourEyes00134_TheOwnersNarrowException: the card's (#24) measurements, on the direct statement.
//   - POSITIVE: an owner who wrote the record as a manager and is now the business's only approver decides it.
//   - NEGATIVE: a second owner who can sign in, or an active 'all' manager -- refused; the other approver's
//     decision passes (CONTROL).
//   - a second owner whose link was refused (unlinked_at set: the resolver drops it) does not close the
//     exception; a refused 'all' manager does (tappa_app cannot read unlinked_at -- the named cost), and when
//     the owner disables that row the exception opens again.
//   - a disabled 'all' manager and a branch manager are no approvers: the exception stays open.
//   - (the card's correction of 2026-12-13) an 'all' manager whose login is linked to the RECORD'S PERSON cannot
//     decide that record (the link clause), so is no approver of it: the exception stays open (and the same
//     manager closes it on a record of somebody else -- CONTROL); an OWNER linked to the person can decide it
//     (self_decided), so stays an approver and closes the exception.
func TestFourEyes00134_TheOwnersNarrowException(t *testing.T) {
	ctx, tx := opTx(t)
	t.Run("alone", func(t *testing.T) {
		w, o, record := feSoleOwnerOfHerEntry(t, ctx, tx)
		for _, outcome := range []string{"approved", "rejected"} {
			mlPasses(t, w.review(t, ctx, tx, record, o, outcome), "the sole approver's "+outcome+" of their own entry")
		}
		branch := mlAdmin(t, ctx, tx, w.tenant, "manager", "active")
		aiExec(t, ctx, tx, `UPDATE admin_users SET scope_mode = 'locations' WHERE id = $1`, branch)
		mlAdmin(t, ctx, tx, w.tenant, "manager", "disabled") // born 'all', disabled
		mlPasses(t, w.review(t, ctx, tx, record, o, "approved"), "a branch manager and a disabled 'all' manager are no approvers")
	})
	t.Run("a second owner", func(t *testing.T) {
		w, o, record := feSoleOwnerOfHerEntry(t, ctx, tx)
		o2 := mlAdmin(t, ctx, tx, w.tenant, "owner", "active")
		mlRefused(t, w.review(t, ctx, tx, record, o, "approved"), mlCodeCheck, "manual_review_four_eyes", feFourEyes,
			"the owner's own entry beside a second owner who can sign in")
		mlPasses(t, w.review(t, ctx, tx, record, o2, "approved"), "CONTROL: the second owner decides it")
	})
	t.Run("an active all manager", func(t *testing.T) {
		w, o, record := feSoleOwnerOfHerEntry(t, ctx, tx)
		m := mlAdmin(t, ctx, tx, w.tenant, "manager", "active")
		mlRefused(t, w.review(t, ctx, tx, record, o, "rejected"), mlCodeCheck, "manual_review_four_eyes", feFourEyes,
			"the owner's own entry beside an active 'all' manager")
		mlPasses(t, w.review(t, ctx, tx, record, m, "rejected"), "CONTROL: the 'all' manager decides it")
	})
	t.Run("a refused second owner", func(t *testing.T) {
		w, o, record := feSoleOwnerOfHerEntry(t, ctx, tx)
		o2 := mlAdmin(t, ctx, tx, w.tenant, "owner", "active")
		aiExec(t, ctx, tx, `UPDATE admin_users SET unlinked_at = now() WHERE id = $1`, o2)
		mlPasses(t, w.review(t, ctx, tx, record, o, "approved"), "a refused owner (unlinked_at) does not close the exception")
	})
	t.Run("a refused all manager", func(t *testing.T) {
		w, o, record := feSoleOwnerOfHerEntry(t, ctx, tx)
		m := mlAdmin(t, ctx, tx, w.tenant, "manager", "active")
		aiExec(t, ctx, tx, `UPDATE admin_users SET unlinked_at = now() WHERE id = $1`, m)
		mlRefused(t, w.review(t, ctx, tx, record, o, "approved"), mlCodeCheck, "manual_review_four_eyes", feFourEyes,
			"a refused 'all' manager closes the exception (the named cost)")
		aiExec(t, ctx, tx, `UPDATE admin_users SET status = 'disabled' WHERE id = $1`, m)
		mlPasses(t, w.review(t, ctx, tx, record, o, "approved"), "the owner disables the refused row: the exception opens")
	})
	t.Run("an all manager linked to the record's person", func(t *testing.T) {
		w, o, record := feSoleOwnerOfHerEntry(t, ctx, tx)
		m := mlAdmin(t, ctx, tx, w.tenant, "manager", "active")
		aiExec(t, ctx, tx, `UPDATE employees SET admin_user_id = $2 WHERE id = $1`, w.person, m)
		other := mlEmployee(t, ctx, tx, w.tenant, w.venue)
		othersRecord := w.manualFlagOf(t, ctx, tx, other, o)
		mlPasses(t, w.review(t, ctx, tx, record, o, "approved"),
			"an 'all' manager linked to the record's person cannot decide it, so does not close the exception")
		mlRefused(t, w.review(t, ctx, tx, othersRecord, o, "approved"), mlCodeCheck, "manual_review_four_eyes", feFourEyes,
			"CONTROL: the same manager closes it on another person's record")
	})
	t.Run("an owner linked to the record's person", func(t *testing.T) {
		w, o, record := feSoleOwnerOfHerEntry(t, ctx, tx)
		o2 := mlAdmin(t, ctx, tx, w.tenant, "owner", "active")
		aiExec(t, ctx, tx, `UPDATE employees SET admin_user_id = $2 WHERE id = $1`, w.person, o2)
		mlRefused(t, w.review(t, ctx, tx, record, o, "approved"), mlCodeCheck, "manual_review_four_eyes", feFourEyes,
			"an owner linked to the record's person can decide it (self_decided), so closes the exception")
		mlPasses(t, w.review(t, ctx, tx, record, o2, "approved"), "CONTROL: the linked owner decides it")
	})
}

// TestFourEyes00134_EveryReviewIsAnActiveMembershipsDecision (M17-49's hand-over (c)): on a TAP record too, the
// reviewer must be an active membership of the record's business -- a disabled manager, an id that is no
// membership, and another business's owner are refused (review_needs_active_reviewer), approval and rejection.
// CONTROLS: an owner, a head-office manager and a branch manager decide the tap record.
func TestFourEyes00134_EveryReviewIsAnActiveMembershipsDecision(t *testing.T) {
	ctx, tx := opTx(t)
	w := mlNewWorld(t, ctx, tx)
	tap := mlFlagged(t, ctx, tx, w, w.eOther)
	for _, outcome := range []string{"approved", "rejected"} {
		for _, c := range []struct {
			who string
			id  uuid.UUID
		}{{"a disabled manager", w.disabled}, {"no membership", uuid.New()}, {"another business's owner", w.cOwner}} {
			mlRefused(t, mlExec(t, ctx, tx, w.km, mlMark{}, mlReviewSQL, w.km, tap, c.id, outcome), mlCodeCheck,
				"review_needs_active_reviewer", feActiveReviewer, c.who+"'s "+outcome+" of a tap record")
		}
		for _, c := range []struct {
			who string
			id  uuid.UUID
		}{{"an owner", w.ownerU}, {"a head-office manager", w.head2}, {"a branch manager", w.branch}} {
			mlPasses(t, mlExec(t, ctx, tx, w.km, mlMark{}, mlReviewSQL, w.km, tap, c.id, outcome), "CONTROL: "+c.who+"'s "+outcome+" of a tap record")
		}
	}
}

// TestFourEyes00134_OnlyHeadOfficeApprovesAClaim (open topic 17 -> (a)): a branch manager's and a disabled
// manager's APPROVAL is refused by the claim's own trigger (claim_approval_needs_head_office) -- reached with
// the approval's record written 'flag', so 00133's manual 'ok' arm does not answer first; with 'ok' that arm
// does (manual_record_ok_writer). A REJECTION passes in every mode and stays final (the second decision is the
// unique key's) -- but, like every decision, only an active membership's: a disabled manager's, a non-member's
// and another business's owner's rejections are refused (claim_decision_needs_active_decider). CONTROLS: an owner's and a head-office manager's approvals pass.
func TestFourEyes00134_OnlyHeadOfficeApprovesAClaim(t *testing.T) {
	ctx, tx := opTx(t)
	w := mlNewWorld(t, ctx, tx)
	claim, at := mlClaim(t, ctx, tx, w, w.eOther)
	mlRefused(t, mlApprove(t, ctx, tx, w, claim, w.eOther, w.branch, at, "flag"), mlCodeCheck,
		"claim_approval_needs_head_office", feClaimHead, "a branch manager's approval")
	mlRefused(t, mlApprove(t, ctx, tx, w, claim, w.eOther, w.branch, at, "ok"), mlCodeCheck,
		"manual_record_ok_writer", "needs an owner or a manager of the whole business", "a branch manager's approval with an 'ok' record")
	disabledApproves := feDisabledApproves(t, ctx, tx, w, claim, at)
	mlRefused(t, disabledApproves, mlCodeCheck, "claim_approval_needs_head_office", feClaimHead, "a disabled manager's approval")
	mlPasses(t, mlApprove(t, ctx, tx, w, claim, w.eOther, w.ownerU, at, "ok"), "CONTROL: an owner's approval")
	mlPasses(t, mlApprove(t, ctx, tx, w, claim, w.eOther, w.head2, at, "ok"), "CONTROL: a head-office manager's approval")
	// Every decision -- a rejection too -- is an active membership's (claim_decision_needs_active_decider).
	for _, c := range []struct {
		who string
		id  uuid.UUID
	}{{"a disabled manager", w.disabled}, {"no membership", uuid.New()}, {"another business's owner", w.cOwner}} {
		mlRefused(t, mlExec(t, ctx, tx, w.km, mlMark{}, mlRejectSQL, w.km, claim, c.id), mlCodeCheck,
			"claim_decision_needs_active_decider", feClaimActive, c.who+"'s rejection")
	}
	mlPasses(t, mlExec(t, ctx, tx, w.km, mlMark{}, mlRejectSQL, w.km, claim, w.branch), "a branch manager's rejection")
	// Final: the rejection committed in this transaction, the next decision is refused by the unique key.
	aiExec(t, ctx, tx, `SELECT set_config('app.tenant_id', $1, true)`, w.km.String())
	aiExec(t, ctx, tx, `INSERT INTO punch_claim_decisions (tenant_id, claim_id, outcome, decided_by) VALUES ($1, $2, 'rejected', $3)`, w.km, claim, w.branch)
	aiExec(t, ctx, tx, `SELECT set_config('app.tenant_id', '', true)`)
	err := mlApprove(t, ctx, tx, w, claim, w.eOther, w.ownerU, at, "ok")
	if code, _ := opCode(err); code != "23505" {
		t.Errorf("an approval after the branch manager's rejection: %v, want 23505 (one decision per claim)", err)
	}
}

// fe00133Body is 00133's Up body of fn (CREATE OR REPLACE ... AS $$ ... $$;), the text 00134's Down restores.
func fe00133Body(t *testing.T, fn string) string {
	t.Helper()
	up, _ := opMigrationSections(t, mlDecisionFile)
	m := regexp.MustCompile(`(?s)CREATE OR REPLACE FUNCTION public\.` + fn + `\(\).*?AS \$\$(.*?)\$\$;`).FindStringSubmatch(up)
	if m == nil {
		t.Fatalf("PREMISE: 00133 defines no %s", fn)
	}
	return m[1]
}

// TestFourEyes00134_TheDownGivesBack00133sBodies: 00134's Down puts 00133's two bodies back character for
// character (prosrc against 00133's file), with the same owner, SECURITY INVOKER, search_path and ACL (EXECUTE in
// the owner alone); its Up brings 00134's back and refuses a second run (55000, nothing changed).
func TestFourEyes00134_TheDownGivesBack00133sBodies(t *testing.T) {
	ctx, tx := opTx(t)
	up, down := opMigrationSections(t, feFile)
	shape := func(fn string) string {
		var s string
		if err := tx.QueryRow(ctx, `SELECT pg_get_userbyid(proowner) || ' ' || prosecdef || ' ' || coalesce(array_to_string(proconfig, ','), '-') || ' ' ||
		                                   coalesce(proacl::text, '-') FROM pg_proc WHERE oid = to_regprocedure($1)`, fn).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	body := func(fn string) string {
		var s string
		if err := tx.QueryRow(ctx, `SELECT prosrc FROM pg_proc WHERE oid = to_regprocedure($1)`, fn).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	fns := map[string]string{
		"public.tappa_check_transaction_review()":   "tappa_check_transaction_review",
		"public.tappa_check_punch_claim_decision()": "tappa_check_punch_claim_decision",
	}
	shapes := map[string]string{}
	for sig := range fns {
		shapes[sig] = shape(sig)
		if !strings.Contains(body(sig), "M17-50") {
			t.Errorf("PREMISE: at HEAD %s is not 00134's body", sig)
		}
	}
	opRunSection(t, ctx, tx, down, "00134 Down")
	for sig, name := range fns {
		if body(sig) != fe00133Body(t, name) {
			t.Errorf("after 00134's Down %s is not 00133's body", sig)
		}
		if got := shape(sig); got != shapes[sig] {
			t.Errorf("after 00134's Down %s is %q, want %q", sig, got, shapes[sig])
		}
	}
	opRunSection(t, ctx, tx, up, "00134 Up")
	for sig := range fns {
		if !strings.Contains(body(sig), "M17-50") || shape(sig) != shapes[sig] {
			t.Errorf("after 00134's Up %s is not 00134's", sig)
		}
	}
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		err := holdingNestedRun(t, ctx, sp, up)
		if code, msg := opCode(err); code != sqlstatePrerequisiteState || !strings.Contains(msg, "migration 00134 (M17-50) adds the four-eyes clause") {
			t.Errorf("00134's Up a second time: %v, want its 55000", err)
		}
	})
}

// TestFourEyes00134_EveryArmHasAProbeThatBites is the mutation set, run in the test: each mutant -- an arm or a
// condition of 00134's two functions taken out -- is applied in a savepoint (CREATE OR REPLACE: no table lock)
// and the probe its test above refuses answers differently under it. The card's named mutation is the first:
// the "no other eligible approver" condition taken out of the exception refuses the sole approver's own entry.
func TestFourEyes00134_EveryArmHasAProbeThatBites(t *testing.T) {
	ctx, tx := opTx(t)
	reviewFn := mlFunction(t, feFile, "tappa_check_transaction_review")
	claimFn := mlFunction(t, feFile, "tappa_check_punch_claim_decision")
	w := mlNewWorld(t, ctx, tx)
	tap := mlFlagged(t, ctx, tx, w, w.eOther)
	headsOwn := mlManualFlagged(t, ctx, tx, w, w.eOther, w.head2)
	claim, at := mlClaim(t, ctx, tx, w, w.eOther)
	sole, o, soleRecord := feSoleOwnerOfHerEntry(t, ctx, tx)
	beside, ob, besideRecord := feSoleOwnerOfHerEntry(t, ctx, tx)
	mlAdmin(t, ctx, tx, beside.tenant, "owner", "active") // a second owner who can sign in
	linkedBeside, ol, linkedRecord := feSoleOwnerOfHerEntry(t, ctx, tx)
	aiExec(t, ctx, tx, `UPDATE employees SET admin_user_id = $2 WHERE id = $1`, linkedBeside.person,
		mlAdmin(t, ctx, tx, linkedBeside.tenant, "manager", "active")) // an 'all' manager linked to the record's person
	ownerLinked, oo, ownerLinkedRecord := feSoleOwnerOfHerEntry(t, ctx, tx)
	aiExec(t, ctx, tx, `UPDATE employees SET admin_user_id = $2 WHERE id = $1`, ownerLinked.person,
		mlAdmin(t, ctx, tx, ownerLinked.tenant, "owner", "active")) // a second owner linked to the record's person
	answer := func(err error) string {
		var pg *pgconn.PgError
		if errors.As(err, &pg) {
			return pg.Code + "/" + pg.ConstraintName
		}
		if err == nil {
			return "passed"
		}
		return err.Error()
	}
	for _, m := range []struct {
		what   string
		mutant string
		probe  func(sp pgx.Tx) error
	}{
		{"the exception's 'no other eligible approver' taken out (the owner always excepted)",
			mlMutate(t, reviewFn, "        IF v_other THEN\n", "        v_other := false;\n        IF v_other THEN\n"),
			func(sp pgx.Tx) error { return beside.review(t, ctx, sp, besideRecord, ob, "approved") }},
		{"the exception's 'no other eligible approver' taken out (the exception never taken)",
			mlMutate(t, reviewFn, "        v_other := true;\n        IF v_role = 'owner'", "        v_other := true;\n        IF false AND v_role = 'owner'"),
			func(sp pgx.Tx) error { return sole.review(t, ctx, sp, soleRecord, o, "approved") }},
		{"the other owners' read taken out",
			mlMutate(t, reviewFn, "WHERE r.admin_user_id <> NEW.reviewer_id)", "WHERE false)"),
			func(sp pgx.Tx) error { return beside.review(t, ctx, sp, besideRecord, ob, "approved") }},
		{"the four-eyes arm taken out",
			mlMutate(t, reviewFn, "IF v_channel = 'manual' AND NOT (NEW.reviewer_id IS DISTINCT FROM v_entered_by) THEN",
				"IF false AND v_channel = 'manual' AND NOT (NEW.reviewer_id IS DISTINCT FROM v_entered_by) THEN"),
			func(sp pgx.Tx) error {
				return mlExec(t, ctx, sp, w.km, mlMark{}, mlReviewSQL, w.km, headsOwn, w.head2, "approved")
			}},
		{"the four-eyes arm refusing every reviewer of a manual record (its CONTROL side)",
			mlMutate(t, reviewFn, "IF v_channel = 'manual' AND NOT (NEW.reviewer_id IS DISTINCT FROM v_entered_by) THEN",
				"IF v_channel = 'manual' THEN"),
			func(sp pgx.Tx) error {
				return mlExec(t, ctx, sp, w.km, mlMark{}, mlReviewSQL, w.km, headsOwn, w.ownerU, "approved")
			}},
		{"the exception open to a manager",
			mlMutate(t, reviewFn, "        IF v_role = 'owner'\n", "        IF v_role IN ('owner', 'manager')\n"),
			func(sp pgx.Tx) error { return feLoneManagersOwnEntry(t, ctx, sp) }},
		{"the active-reviewer arm taken out",
			mlMutate(t, reviewFn, "IF NOT coalesce(v_role IS NOT NULL AND v_status = 'active', false) THEN",
				"IF false AND NOT coalesce(v_role IS NOT NULL AND v_status = 'active', false) THEN"),
			func(sp pgx.Tx) error {
				return mlExec(t, ctx, sp, w.km, mlMark{}, mlReviewSQL, w.km, tap, w.disabled, "approved")
			}},
		{"the claim's head-office arm taken out",
			mlMutate(t, claimFn, "    IF NEW.outcome = 'approved'\n       AND NOT coalesce(", "    IF false AND NEW.outcome = 'approved'\n       AND NOT coalesce("),
			func(sp pgx.Tx) error { return mlApprove(t, ctx, sp, w, claim, w.eOther, w.branch, at, "flag") }},
		{"the linked person's manager counted as another approver",
			mlMutate(t, reviewFn, "                                  AND m.id IS DISTINCT FROM v_link);", "                                  );"),
			func(sp pgx.Tx) error { return linkedBeside.review(t, ctx, sp, linkedRecord, ol, "approved") }},
		{"a linked owner dropped from the set too",
			mlMutate(t, reviewFn, "WHERE r.admin_user_id <> NEW.reviewer_id)", "WHERE r.admin_user_id <> NEW.reviewer_id AND r.admin_user_id IS DISTINCT FROM v_link)"),
			func(sp pgx.Tx) error { return ownerLinked.review(t, ctx, sp, ownerLinkedRecord, oo, "approved") }},
		{"the claim's active-decider arm taken out",
			mlMutate(t, claimFn, "    IF NOT coalesce(v_role IS NOT NULL AND v_status = 'active', false) THEN\n        RAISE EXCEPTION 'punch claim decision: the decider is not",
				"    IF false AND NOT coalesce(v_role IS NOT NULL AND v_status = 'active', false) THEN\n        RAISE EXCEPTION 'punch claim decision: the decider is not"),
			func(sp pgx.Tx) error { return mlExec(t, ctx, sp, w.km, mlMark{}, mlRejectSQL, w.km, claim, w.disabled) }},
		{"the claim's head-office arm without the status",
			mlMutate(t, claimFn, "    IF NEW.outcome = 'approved'\n       AND NOT coalesce(v_role IS NOT NULL AND v_status = 'active' AND",
				"    IF NEW.outcome = 'approved'\n       AND NOT coalesce(v_role IS NOT NULL AND"),
			func(sp pgx.Tx) error { return feDisabledApproves(t, ctx, sp, w, claim, at) }},
	} {
		t.Run(m.what, func(t *testing.T) {
			var before string
			aiSavepoint(t, ctx, tx, func(sp pgx.Tx) { before = answer(m.probe(sp)) })
			aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
				aiExec(t, ctx, sp, m.mutant)
				if after := answer(m.probe(sp)); after == before {
					t.Fatalf("under the mutant the probe answers as at HEAD (%q): the test above it would not turn red", after)
				}
			})
		})
	}
}

// feDisabledApproves is a disabled manager's approval whose record an owner wrote (the record's own arm cannot
// answer first): only the claim's head-office arm refuses it.
func feDisabledApproves(t *testing.T, ctx context.Context, tx pgx.Tx, w mlWorld, claim uuid.UUID, at time.Time) error {
	t.Helper()
	return mlApp(t, ctx, tx, w.km, mlMark{}, func(app pgx.Tx) error {
		rec, err := w.manual(ctx, app, mlManual{employee: w.eOther, by: w.owner, verdict: "ok", kind: "out", at: at})
		if err != nil {
			return err
		}
		_, err = app.Exec(ctx, `INSERT INTO punch_claim_decisions (tenant_id, claim_id, outcome, decided_by, approved_at, transaction_id)
		                        VALUES ($1, $2, 'approved', $3, $4, $5)`, w.km, claim, w.disabled, at, rec)
		return err
	})
}

// feLoneManagersOwnEntry is a head-office manager, the business's only approver (its owner disabled), deciding
// their own manual record -- refused on HEAD.
func feLoneManagersOwnEntry(t *testing.T, ctx context.Context, tx pgx.Tx) error {
	t.Helper()
	lone := feNewWorld(t, ctx, tx)
	owner := mlAdmin(t, ctx, tx, lone.tenant, "owner", "active")
	m := mlAdmin(t, ctx, tx, lone.tenant, "manager", "active")
	record := lone.manualFlag(t, ctx, tx, m)
	aiExec(t, ctx, tx, `UPDATE admin_users SET status = 'disabled' WHERE id = $1`, owner)
	return lone.review(t, ctx, tx, record, m, "approved")
}

// TestFourEyes00134_AWideningOrAPromotionRacesTheOwnersOwnDecision measures the card's race on committed rows, in
// READ COMMITTED (the product's isolation): the business's sole approver O decides the manual record O wrote
// while, in another session, O widens a branch manager to 'all' -- or promotes them to owner -- the product's
// way (internal/adminauth: the owners' rows FOR NO KEY UPDATE first, then the write). The trigger's exception
// takes the owners' rows FOR SHARE before it reads the set, so:
//   - the write first: the decision WAITS on the owners' lock, and once the write commits it sees the new
//     approver and is refused (manual_review_four_eyes);
//   - the decision first: the write WAITS, and the decision commits (the write after it is a later fact).
//
// Exactly one of "the exception was taken" and "another approver existed when it was taken" holds, in both
// orders.
func TestFourEyes00134_AWideningOrAPromotionRacesTheOwnersOwnDecision(t *testing.T) {
	appDSN, ownerDSN := os.Getenv("DATABASE_URL"), os.Getenv("DATABASE_MIGRATE_URL")
	if appDSN == "" || ownerDSN == "" {
		t.Skip("DATABASE_URL / DATABASE_MIGRATE_URL not set; skipping (real Postgres required -- CLAUDE.md §8)")
	}
	ctx := context.Background()
	owner, err := pgx.Connect(ctx, ownerDSN)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = owner.Close(context.Background()) })
	const lockOwners = `SELECT id FROM admin_users WHERE tenant_id = $1 AND role = 'owner' AND status = 'active' ORDER BY id FOR NO KEY UPDATE`
	writes := map[string]string{
		"widening":  `UPDATE admin_users SET scope_mode = 'all' WHERE tenant_id = $1 AND id = $2`,
		"promotion": `UPDATE admin_users SET role = 'owner' WHERE tenant_id = $1 AND id = $2`,
	}
	for name, write := range writes {
		for _, writeFirst := range []bool{true, false} {
			t.Run(name+map[bool]string{true: " first", false: " second"}[writeFirst], func(t *testing.T) {
				w := feCommittedWorld(t, ctx, owner)
				begin := func() pgx.Tx {
					c, err := pgx.Connect(ctx, appDSN)
					if err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() { _ = c.Close(context.Background()) })
					tx, err := c.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
					if err != nil {
						t.Fatal(err)
					}
					if _, err := tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true)`, w.tenant.String()); err != nil {
						t.Fatal(err)
					}
					return tx
				}
				writer, decider := begin(), begin()
				doWrite := func() error {
					if _, err := writer.Exec(ctx, `SELECT set_config('tappa.admin_actor', $1, true)`, w.o.String()); err != nil {
						return err
					}
					if _, err := writer.Exec(ctx, lockOwners, w.tenant); err != nil {
						return err
					}
					_, err := writer.Exec(ctx, write, w.tenant, w.m)
					return err
				}
				doDecide := func() error {
					_, err := decider.Exec(ctx, mlReviewSQL, w.tenant, w.record, w.o, "approved")
					return err
				}
				first, second := doWrite, doDecide
				firstTx, secondTx := writer, decider
				if !writeFirst {
					first, second, firstTx, secondTx = doDecide, doWrite, decider, writer
				}
				if err := first(); err != nil {
					t.Fatalf("the first act: %v", err)
				}
				var wg sync.WaitGroup
				var secondErr error
				wg.Add(1)
				go func() { defer wg.Done(); secondErr = second() }()
				waited := false
				for deadline := time.Now().Add(3 * time.Second); !waited && time.Now().Before(deadline); {
					var n int64
					if err := owner.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity WHERE wait_event_type = 'Lock'
					                                AND (query LIKE 'INSERT INTO transaction_reviews%' OR query LIKE 'SELECT id FROM admin_users%')`).Scan(&n); err != nil {
						t.Fatal(err)
					}
					waited = n > 0
					if !waited {
						time.Sleep(10 * time.Millisecond)
					}
				}
				if err := firstTx.Commit(ctx); err != nil {
					t.Fatalf("the first act's commit: %v", err)
				}
				wg.Wait()
				if secondErr == nil {
					secondErr = secondTx.Commit(ctx)
				} else {
					_ = secondTx.Rollback(ctx)
				}
				if !waited {
					t.Error("PREMISE: the second act never waited on the first -- the interleaving was not the one under test")
				}
				var reviews, approvers int64
				if err := owner.QueryRow(ctx, `SELECT count(*) FROM transaction_reviews WHERE tenant_id = $1 AND transaction_id = $2`, w.tenant, w.record).Scan(&reviews); err != nil {
					t.Fatal(err)
				}
				if err := owner.QueryRow(ctx, `SELECT count(*) FROM admin_users WHERE tenant_id = $1 AND id = $2 AND scope_mode = 'all'`, w.tenant, w.m).Scan(&approvers); err != nil {
					t.Fatal(err)
				}
				if writeFirst {
					var pg *pgconn.PgError
					if !errors.As(secondErr, &pg) || pg.ConstraintName != "manual_review_four_eyes" {
						t.Errorf("the decision after the %s committed: %v, want manual_review_four_eyes", name, secondErr)
					}
					if reviews != 0 || approvers != 1 {
						t.Errorf("%d reviews and %d new approvers, want 0 and 1", reviews, approvers)
					}
				} else {
					if secondErr != nil {
						t.Errorf("the %s after the decision committed: %v, want it to pass", name, secondErr)
					}
					if reviews != 1 || approvers != 1 {
						t.Errorf("%d reviews and %d new approvers, want 1 and 1 (the decision, then the %s)", reviews, approvers, name)
					}
				}
			})
		}
	}
}

// feLive is the race's committed business: a sole owner O who wrote a manual record (as a branch manager,
// before being promoted), and a branch manager M.
type feLive struct {
	tenant, o, m, record uuid.UUID
}

func feCommittedWorld(t *testing.T, ctx context.Context, owner *pgx.Conn) feLive {
	t.Helper()
	var w feLive
	tx, err := owner.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	fw, o, record := feSoleOwnerOfHerEntry(t, ctx, tx)
	w.tenant, w.o, w.record = fw.tenant, o, record
	w.m = mlAdmin(t, ctx, tx, w.tenant, "manager", "active")
	aiExec(t, ctx, tx, `UPDATE admin_users SET scope_mode = 'locations' WHERE id = $1`, w.m)
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit the race's world: %v", err)
	}
	return w
}
