package claim

// headoffice_db_test.go -- M17-50 on real Postgres: who decides a claim (ADR 0052 open topic 17 -> (a); ADR 0037
// §4, §10 criteria 1, 2, 5). Only head office (an owner, a manager in 'all' mode) approves; a branch manager
// rejects, and the rejection is final; a linked manager decides no claim of their own, a linked owner does,
// stamped; every refused attempt writes nothing, and an attempt at one's own claim leaves exactly one
// claim.decide_refused row after the rollback -- whichever layer refused it.

import (
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/ledger"
)

func (w *world) login(role, mode string) uuid.UUID {
	w.t.Helper()
	id := uuid.New()
	if mode == "" {
		mode = "all"
	}
	// One plain INSERT of a fresh row, the mode in it (cmd/opadmin TestTablesLock_AdminRowsAreWrittenUnderTheHolder).
	w.exec(`INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role, scope_mode) VALUES ($1, $2, 'M17-50', $3, $4, $5, $6)`,
		id, w.tenant, "h-"+id.String()[:12]+"@example.test", "$2a$12$"+strings.Repeat("h", 53), role, mode)
	return id
}

func (w *world) linkTo(admin uuid.UUID) {
	w.t.Helper()
	w.ownerLink(&admin)
}

// ownerLink changes the claimant's link (nil: unlinks) as the business's owner would (M17-51, 00135): one
// transaction in the business's context with the world's owner as the actor.
func (w *world) ownerLink(admin *uuid.UUID) {
	w.t.Helper()
	tx, err := w.owner.Begin(w.ctx)
	if err != nil {
		w.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(w.ctx) }()
	if _, err := tx.Exec(w.ctx, `SELECT set_config('app.tenant_id', $1::uuid::text, true),
	        set_config('tappa.admin_actor', (SELECT id::text FROM admin_users WHERE tenant_id = $1::uuid AND role = 'owner'
	                                          AND status = 'active' AND unlinked_at IS NULL ORDER BY id LIMIT 1), true)`, w.tenant); err != nil {
		w.t.Fatal(err)
	}
	if _, err := tx.Exec(w.ctx, `UPDATE employees SET admin_user_id = $2 WHERE id = $1`, w.who, admin); err != nil {
		w.t.Fatalf("link as the owner: %v", err)
	}
	if err := tx.Commit(w.ctx); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) decideAs(by, claim uuid.UUID, o Outcome) (Decided, error) {
	return w.svc.Decide(w.ctx, Decision{TenantID: w.tenant, ClaimID: claim, DecidedBy: by, Outcome: o})
}

func (w *world) details(action string) []map[string]any {
	w.t.Helper()
	rows, err := w.owner.Query(w.ctx, `SELECT detail FROM audit_log WHERE tenant_id = $1 AND action = $2 ORDER BY at`, w.tenant, action)
	if err != nil {
		w.t.Fatal(err)
	}
	defer rows.Close()
	var out []map[string]any
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			w.t.Fatal(err)
		}
		m := map[string]any{}
		if err := json.Unmarshal(raw, &m); err != nil {
			w.t.Fatal(err)
		}
		out = append(out, m)
	}
	return out
}

// TestDecideDB_OnlyHeadOfficeApprovesABranchManagerRejects: a branch manager's approval is refused at the domain's
// gate (ErrApprovalNeedsHeadOffice) and writes nothing -- no record, no decision, no trail row; their rejection
// passes and is final (an owner's approval after it is ErrAlreadyDecided). CONTROLS: an owner's and a head-office
// manager's approvals write an 'ok' manual record.
func TestDecideDB_OnlyHeadOfficeApprovesABranchManagerRejects(t *testing.T) {
	w := newWorld(t)
	branch := w.login("manager", "locations")
	head := w.login("manager", "all")
	c := w.mustSubmit(w.tapAt("in", w.at(0, 9, 0), w.home), KindOut, w.at(0, 17, 0))
	if _, err := w.decideAs(branch, c.ID, Approved); !errors.Is(err, ErrApprovalNeedsHeadOffice) {
		t.Fatalf("the branch manager's approval: %v, want ErrApprovalNeedsHeadOffice", err)
	}
	if m, d, a, r := w.manualRows(), w.decisions(), w.trailRows(ActionDecided), w.trailRows("record.entered"); m+d+a+r != 0 {
		t.Errorf("the refused approval wrote %d records, %d decisions, %d+%d trail rows", m, d, a, r)
	}
	if _, err := w.decideAs(branch, c.ID, Rejected); err != nil {
		t.Fatalf("the branch manager's rejection: %v", err)
	}
	if _, err := w.decideAs(w.admin, c.ID, Approved); !errors.Is(err, ErrAlreadyDecided) {
		t.Errorf("an owner's approval after the rejection: %v, want ErrAlreadyDecided (final)", err)
	}
	for i, by := range []uuid.UUID{w.admin, head} {
		c := w.mustSubmit(w.tapAt("in", w.at(1+i, 9, 0), w.home), KindOut, w.at(1+i, 17, 0))
		d, err := w.decideAs(by, c.ID, Approved)
		if err != nil || d.RecordID == nil {
			t.Fatalf("CONTROL: head office's approval: %+v %v", d, err)
		}
		var verdict string
		if err := w.owner.QueryRow(w.ctx, `SELECT verdict FROM transactions WHERE id = $1`, *d.RecordID).Scan(&verdict); err != nil || verdict != "ok" {
			t.Errorf("the approval's record is %q (%v), want ok", verdict, err)
		}
	}
}

// TestDecideDB_ALinkedManagerDecidesNoClaimOfTheirOwn (ADR 0037 §10 criteria 1 and 5, the real link -- the
// forged-identity test's successor): the claimant's employee row linked to a head-office manager -- their approval
// and their rejection are ErrSelfDecision at the domain's gate, nothing is written, and each attempt leaves exactly
// one claim.decide_refused row (layer domain, no note). CONTROL: another head-office manager decides the claim.
func TestDecideDB_ALinkedManagerDecidesNoClaimOfTheirOwn(t *testing.T) {
	w := newWorld(t)
	head := w.login("manager", "all")
	head2 := w.login("manager", "all")
	w.linkTo(head)
	c := w.mustSubmit(w.tapAt("in", w.at(0, 9, 0), w.home), KindOut, w.at(0, 17, 0))
	for n, o := range []Outcome{Approved, Rejected} {
		if _, err := w.decideAs(head, c.ID, o); !errors.Is(err, ErrSelfDecision) {
			t.Fatalf("the linked manager's %s: %v, want ErrSelfDecision", o, err)
		}
		if m, d := w.manualRows(), w.decisions(); m+d != 0 {
			t.Errorf("%d records, %d decisions", m, d)
		}
		rows := w.details(ActionDecideRefused)
		if len(rows) != n+1 {
			t.Fatalf("%d refusal rows after %d attempts", len(rows), n+1)
		}
		last := rows[n]
		if last["layer"] != "domain" || last["path"] != "claim" || last["outcome"] != string(o) || last["employee_id"] != w.who.String() ||
			last["claim_id"] != c.ID.String() || last["direction"] != "out" {
			t.Errorf("the refusal row: %v", last)
		}
	}
	if _, err := w.decideAs(head2, c.ID, Approved); err != nil {
		t.Errorf("CONTROL: another head-office manager approves it: %v", err)
	}
}

// TestDecideDB_ALinkWrittenAfterTheGateIsStillRefusedAndTrailed (ADR 0037 §4: two layers, one result): the link
// is written after the claim's gate passed (afterCheck). The approval is refused by the manual writer's own read
// in the same transaction (MustApprove: a linked manager's own record is never 'ok' -> manual.ErrOwnRecord; layer
// "domain"); the rejection writes no record, so the claim trigger's link clause (00133) refuses it (layer
// "database"). Both are ErrSelfDecision, nothing is written, one claim.decide_refused row each.
func TestDecideDB_ALinkWrittenAfterTheGateIsStillRefusedAndTrailed(t *testing.T) {
	w := newWorld(t)
	head := w.login("manager", "all")
	c := w.mustSubmit(w.tapAt("in", w.at(0, 9, 0), w.home), KindOut, w.at(0, 17, 0))
	w.svc.afterCheck = func() { w.linkTo(head) }
	t.Cleanup(func() { w.svc.afterCheck = nil })
	for n, step := range []struct {
		o     Outcome
		layer string
	}{{Approved, "domain"}, {Rejected, "database"}} {
		o := step.o
		w.ownerLink(nil)
		if _, err := w.decideAs(head, c.ID, o); !errors.Is(err, ErrSelfDecision) {
			t.Fatalf("the %s with the link written after the gate: %v, want ErrSelfDecision", o, err)
		}
		if m, d := w.manualRows(), w.decisions(); m+d != 0 {
			t.Errorf("%d records, %d decisions", m, d)
		}
		rows := w.details(ActionDecideRefused)
		if len(rows) != n+1 || rows[n]["layer"] != step.layer {
			t.Errorf("the refusal rows after the %s: %v, want %d, the last with layer %s", o, rows, n+1, step.layer)
		}
	}
}

// TestDecideDB_ALinkedOwnerDecidesTheirOwnClaimStamped (ADR 0037 §10 criterion 2): the claimant's row linked to
// the owner -- the approval passes, its record is 'ok', and both trail rows (claim.decided and the record's
// record.entered) carry self_decided; a claim of somebody unlinked carries no stamp.
func TestDecideDB_ALinkedOwnerDecidesTheirOwnClaimStamped(t *testing.T) {
	w := newWorld(t)
	w.linkTo(w.admin)
	c := w.mustSubmit(w.tapAt("in", w.at(0, 9, 0), w.home), KindOut, w.at(0, 17, 0))
	d, err := w.decideAs(w.admin, c.ID, Approved)
	if err != nil || d.RecordID == nil {
		t.Fatalf("the linked owner's approval of their own claim: %+v %v", d, err)
	}
	decided, entered := w.details(ActionDecided), w.details("record.entered")
	if len(decided) != 1 || decided[0]["self_decided"] != true || len(entered) != 1 || entered[0]["self_decided"] != true {
		t.Errorf("claim.decided %v, record.entered %v: want self_decided on both", decided, entered)
	}
	w.ownerLink(nil)
	c2 := w.mustSubmit(w.tapAt("in", w.at(1, 9, 0), w.home), KindOut, w.at(1, 17, 0))
	if _, err := w.decideAs(w.admin, c2.ID, Rejected); err != nil {
		t.Fatal(err)
	}
	if decided := w.details(ActionDecided); len(decided) != 2 || decided[1]["self_decided"] != nil {
		t.Errorf("an unlinked person's decision is stamped: %v", decided)
	}
}

// TestDecideDB_LeftToHeadOfficeAClaimWaitsInTheOneQueue measures "leave it to head office" (the card): a branch
// manager whose approval was refused does nothing else, and the claim stays undecided -- listed by the claim queue
// (ledger.Claims, the one queue every reader of the business sees; it takes no class) and counted by the badge
// (Pending.Claims; the claims are counted whatever the channel class) -- until head office decides it, after which
// neither lists it. No handover row exists and none is needed: the queue is the business's, not the branch's.
func TestDecideDB_LeftToHeadOfficeAClaimWaitsInTheOneQueue(t *testing.T) {
	w := newWorld(t)
	branch := w.login("manager", "locations")
	head := w.login("manager", "all")
	c := w.mustSubmit(w.tapAt("in", w.at(0, 9, 0), w.home), KindOut, w.at(0, 17, 0))
	if _, err := w.decideAs(branch, c.ID, Approved); !errors.Is(err, ErrApprovalNeedsHeadOffice) {
		t.Fatalf("the branch manager's approval: %v", err)
	}
	reader, err := ledger.NewReader(w.data, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	listed := func() (bool, int) {
		t.Helper()
		q, err := reader.Claims(w.ctx, w.tenant)
		if err != nil || !q.Queried {
			t.Fatalf("the claim queue: %+v %v", q, err)
		}
		p, err := reader.Pending(w.ctx, w.tenant, ledger.ChannelsBoth)
		if err != nil || !p.Claims.Queried {
			t.Fatalf("the badge: %+v %v", p, err)
		}
		for _, class := range []ledger.ChannelClass{ledger.ChannelsTap, ledger.ChannelsManual} {
			o, err := reader.Pending(w.ctx, w.tenant, class)
			if err != nil || o.Claims != p.Claims {
				t.Errorf("the %q badge counts claims %+v, the both badge %+v: the claims are not classed", class, o.Claims, p.Claims)
			}
		}
		return slices.ContainsFunc(q.Claims, func(pc ledger.PendingClaim) bool { return pc.ID == c.ID }), p.Claims.N
	}
	if in, n := listed(); !in || n != 1 {
		t.Errorf("left to head office: listed %v, counted %d -- want listed and 1", in, n)
	}
	if _, err := w.decideAs(head, c.ID, Approved); err != nil {
		t.Fatalf("head office approves it: %v", err)
	}
	if in, n := listed(); in || n != 0 {
		t.Errorf("after head office's approval: listed %v, counted %d -- want neither", in, n)
	}
}

// TestDecideDB_ABranchApprovalIsRefusedAtTheDomainsGate: the branch manager's approval is refused by gateDecider
// itself -- the decision never reaches the point after the gate (afterCheck, which runs once the gate passed and
// before the manual record and the decision's INSERT are sent), so neither the manual writer's MustApprove nor
// the database's claim_approval_needs_head_office is what answered. CONTROL: the same hook is reached by a
// head-office manager's approval and by the branch manager's rejection.
func TestDecideDB_ABranchApprovalIsRefusedAtTheDomainsGate(t *testing.T) {
	w := newWorld(t)
	branch := w.login("manager", "locations")
	head := w.login("manager", "all")
	// Both claims first: afterCheck runs in Submit too.
	c := w.mustSubmit(w.tapAt("in", w.at(0, 9, 0), w.home), KindOut, w.at(0, 17, 0))
	c2 := w.mustSubmit(w.tapAt("in", w.at(1, 9, 0), w.home), KindOut, w.at(1, 17, 0))
	reached := 0
	w.svc.afterCheck = func() { reached++ }
	t.Cleanup(func() { w.svc.afterCheck = nil })
	if _, err := w.decideAs(branch, c.ID, Approved); !errors.Is(err, ErrApprovalNeedsHeadOffice) || reached != 0 {
		t.Fatalf("the branch approval: %v, past the gate %d time(s) -- want ErrApprovalNeedsHeadOffice from the gate, never past it", err, reached)
	}
	if _, err := w.decideAs(branch, c.ID, Rejected); err != nil || reached != 1 {
		t.Errorf("CONTROL: the branch rejection: %v, past the gate %d time(s), want 1", err, reached)
	}
	if _, err := w.decideAs(head, c2.ID, Approved); err != nil || reached != 2 {
		t.Errorf("CONTROL: head office's approval: %v, past the gate %d time(s), want 2", err, reached)
	}
}
