package claim

// headoffice_db_test.go -- M17-50 on real Postgres: who decides a claim (ADR 0052 open topic 17 -> (a); ADR 0037
// §4, §10 criteria 1, 2, 5). Only head office (an owner, a manager in 'all' mode) approves; a branch manager
// rejects, and the rejection is final; a linked manager decides no claim of their own, a linked owner does,
// stamped; every refused attempt writes nothing, and an attempt at one's own claim leaves exactly one
// claim.decide_refused row after the rollback -- whichever layer refused it.

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/domain/ledger"
	"github.com/atknatk/tappa/internal/domain/tap"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/test/fixtures"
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
	if mode == "locations" {
		scopeTo(w.t, w.ctx, w.owner, w.tenant, id, w.who)
	}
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
		q, err := reader.Claims(w.ctx, w.tenant, permission.ViewAll())
		if err != nil || !q.Queried {
			t.Fatalf("the claim queue: %+v %v", q, err)
		}
		p, err := reader.Pending(w.ctx, w.tenant, ledger.ChannelsBoth, permission.ViewAll())
		if err != nil || !p.Claims.Queried {
			t.Fatalf("the badge: %+v %v", p, err)
		}
		for _, class := range []ledger.ChannelClass{ledger.ChannelsTap, ledger.ChannelsManual} {
			o, err := reader.Pending(w.ctx, w.tenant, class, permission.ViewAll())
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

// scopeTo gives a fresh 'locations' manager the person's home venue (M17-04: since 00136 a scopeless branch manager
// sees no branch, and these tests mean one who sees the person's).
func scopeTo(t *testing.T, ctx context.Context, owner *pgx.Conn, tenantID, manager, employee uuid.UUID) {
	t.Helper()
	var by uuid.UUID
	var home *uuid.UUID
	if err := owner.QueryRow(ctx, `SELECT (SELECT id FROM admin_users WHERE tenant_id = $1 AND role = 'owner' AND status = 'active' AND unlinked_at IS NULL ORDER BY id LIMIT 1),
	        (SELECT location_id FROM employees WHERE tenant_id = $1 AND id = $2)`, tenantID, employee).Scan(&by, &home); err != nil {
		t.Fatalf("the owner and the person's home: %v", err)
	}
	if home == nil {
		t.Fatal("PREMISE: the person has no home venue to scope a branch manager to")
	}
	if err := giveScopeAs(ctx, owner, tenantID, manager, by, *home); err != nil {
		t.Fatal(err)
	}
}

// TestDecideDB_AnotherBranchsClaimIsUnknown (M17-04, ADR 0052 Ç1): a branch manager of another branch neither
// rejects nor approves a claim whose anchor punch is at the person's home branch -- both are ErrUnknownClaim, the
// answer a claim that does not exist gets, and nothing is written: no record, no decision, no trail row. CONTROL:
// the home branch's manager rejects it.
func TestDecideDB_AnotherBranchsClaimIsUnknown(t *testing.T) {
	w := newWorld(t)
	// A branch manager of the OTHER venue: one plain INSERT of a fresh 'locations' row, then the owner's scope row.
	stranger := uuid.New()
	w.exec(`INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role, scope_mode) VALUES ($1, $2, 'M17-04', $3, $4, 'manager', 'locations')`,
		stranger, w.tenant, "s-"+stranger.String()[:12]+"@example.test", "$2a$12$"+strings.Repeat("h", 53))
	if err := giveScopeAs(w.ctx, w.owner, w.tenant, stranger, w.admin, w.other); err != nil {
		t.Fatal(err)
	}
	c := w.mustSubmit(w.tapAt("in", w.at(0, 9, 0), w.home), KindOut, w.at(0, 17, 0))
	for _, o := range []Outcome{Rejected, Approved} {
		if _, err := w.decideAs(stranger, c.ID, o); !errors.Is(err, ErrUnknownClaim) {
			t.Errorf("another branch's manager, %v: %v, want ErrUnknownClaim", o, err)
		}
	}
	if m, d, a, r := w.manualRows(), w.decisions(), w.trailRows(ActionDecided), w.trailRows(ActionDecideRefused); m+d+a+r != 0 {
		t.Errorf("the refusals wrote %d records, %d decisions, %d+%d trail rows", m, d, a, r)
	}
	home := w.login("manager", "locations") // scopeTo: the claimant's home venue
	if _, err := w.decideAs(home, c.ID, Rejected); err != nil {
		t.Errorf("CONTROL: the home branch's manager rejects it: %v", err)
	}
	// Decided now: to the other branch it is still a claim that does not exist, never "already decided" (audit D2);
	// the home branch's manager is told it is decided (CONTROL).
	for _, o := range []Outcome{Rejected, Approved} {
		if _, err := w.decideAs(stranger, c.ID, o); !errors.Is(err, ErrUnknownClaim) {
			t.Errorf("another branch's manager on a decided claim, %v: %v, want ErrUnknownClaim", o, err)
		}
	}
	if _, err := w.decideAs(home, c.ID, Rejected); !errors.Is(err, ErrAlreadyDecided) {
		t.Errorf("CONTROL: the home branch's manager again: %v, want ErrAlreadyDecided", err)
	}
}

// giveScopeAs gives manager the listed branches in one transaction of conn, marked with owner as its actor (the
// _test.go exemption of redline R5d; test/fixtures GiveScope writes the rows).
func giveScopeAs(ctx context.Context, conn *pgx.Conn, tenantID, manager, owner uuid.UUID, locations ...uuid.UUID) error {
	tx, err := conn.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT set_config('tappa.admin_actor', $1, true)`, owner.String()); err != nil {
		return err
	}
	if err := fixtures.GiveScope(ctx, tx, tenantID, manager, owner, locations...); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// TestDecideDB_BothHalvesOfTheBranchRule (M17-04, ADR 0052 Ç1's one rule): a branch manager rejects a claim only when
// the anchor punch's venue AND the claimant's unit on the Monday of its week are both in scope. The claimant's profile
// venue is home; their unit is other in the scenario's first week and home from the second. The home branch's manager:
//   - the UNIT half: a claim on a home punch of the first week is ErrUnknownClaim (the profile would have allowed it);
//   - the VENUE half: a claim on a punch at other in the second week is ErrUnknownClaim;
//   - CONTROL: a claim on a home punch of the second week is rejected.
//
// Nothing is written by the two refusals.
func TestDecideDB_BothHalvesOfTheBranchRule(t *testing.T) {
	w := newWorld(t)
	if err := w.asOwner(func(ctx context.Context, tx pgx.Tx) error {
		if _, e := tx.Exec(ctx, `SELECT set_config('tappa.admin_actor', $1, true)`, w.admin.String()); e != nil {
			return e
		}
		for _, u := range []struct {
			venue uuid.UUID
			from  time.Time
		}{{w.other, w.monday}, {w.home, w.monday.AddDate(0, 0, 7)}} {
			if _, e := tx.Exec(ctx, `INSERT INTO employee_unit_assignments (tenant_id, employee_id, location_id, effective_from, created_by)
			                         VALUES ($1, $2, $3, $4::date, $5)`, w.tenant, w.who, u.venue, u.from.Format(time.DateOnly), w.admin); e != nil {
				return e
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("the unit history: %v", err)
	}
	unitHalf := w.claimDirect(w.tapAt("in", w.at(0, 9, 0), w.home), KindOut, w.at(0, 17, 0))
	venueHalf := w.claimDirect(w.tapAt("in", w.at(7, 9, 0), w.other), KindOut, w.at(7, 17, 0))
	control := w.claimDirect(w.tapAt("in", w.at(8, 9, 0), w.home), KindOut, w.at(8, 17, 0))
	branch := w.login("manager", "locations") // scopeTo: the claimant's home venue
	for what, c := range map[string]uuid.UUID{"the unit half": unitHalf, "the venue half": venueHalf} {
		if _, err := w.decideAs(branch, c, Rejected); !errors.Is(err, ErrUnknownClaim) {
			t.Errorf("%s: %v, want ErrUnknownClaim", what, err)
		}
	}
	if m, d, a, r := w.manualRows(), w.decisions(), w.trailRows(ActionDecided), w.trailRows(ActionDecideRefused); m+d+a+r != 0 {
		t.Errorf("the refusals wrote %d records, %d decisions, %d+%d trail rows", m, d, a, r)
	}
	if _, err := w.decideAs(branch, control, Rejected); err != nil {
		t.Errorf("CONTROL: a home punch in a home-unit week: %v", err)
	}
}

// TestInspectDB_AClaimOutsideTheViewIsUnknown (M17-04 audit round 2, item 2): the panel reads every claim -- the
// focus, the banners, the Edit, the confirmation step -- through InspectIn, and a claim the view does not show is
// ErrUnknownClaim, exactly a claim that does not exist. Both halves of the read side's punch rule, for the home
// branch's view:
//   - the ANCHOR half: a claim of the home branch's person on a punch at the other branch;
//   - the PERSON half: a claim of the other branch's person on a punch at the home branch;
//   - and another branch's view of the home branch's own claim.
//
// CONTROL: the home branch's view reads its person's claim at home, and head office's view reads all three.
func TestInspectDB_AClaimOutsideTheViewIsUnknown(t *testing.T) {
	w := newWorld(t)
	ours := w.claimDirect(w.tapAt("in", w.at(0, 9, 0), w.home), KindOut, w.at(0, 17, 0))
	atOther := w.claimDirect(w.tapAt("in", w.at(1, 9, 0), w.other), KindOut, w.at(1, 17, 0))
	visitor := uuid.New()
	w.exec(`INSERT INTO employees (id, tenant_id, external_ref, full_name, status, invited_at, location_id) VALUES ($1, $2, $3, 'Visiting Staff', 'active', now(), $4)`,
		visitor, w.tenant, "ext-"+visitor.String()[:8], w.other)
	w.who = visitor
	visiting := w.claimDirect(w.tapAt("in", w.at(2, 9, 0), w.home), KindOut, w.at(2, 17, 0))
	for _, c := range []struct {
		what  string
		claim uuid.UUID
		view  permission.View
		shown bool
	}{
		{"the home branch's own claim, the home branch's view (CONTROL)", ours, permission.ViewOf(w.home), true},
		{"the home branch's own claim, the other branch's view", ours, permission.ViewOf(w.other), false},
		{"the anchor half: the home person's claim at the other branch", atOther, permission.ViewOf(w.home), false},
		{"the person half: the other branch's person's claim at home", visiting, permission.ViewOf(w.home), false},
		{"head office, the home branch's claim (CONTROL)", ours, permission.ViewAll(), true},
		{"head office, the claim at the other branch (CONTROL)", atOther, permission.ViewAll(), true},
		{"head office, the visitor's claim (CONTROL)", visiting, permission.ViewAll(), true},
	} {
		_, err := w.svc.InspectIn(w.ctx, w.tenant, c.claim, c.view, nil)
		switch {
		case c.shown && err != nil:
			t.Errorf("%s: %v, want it read", c.what, err)
		case !c.shown && !errors.Is(err, ErrUnknownClaim):
			t.Errorf("%s: %v, want ErrUnknownClaim", c.what, err)
		}
	}
}

// TestInspectDB_ABranchsNeighboursAreTheViewsOwn (M17-04 audit round 5): in a branch view the focus's neighbours are
// the nearest records the view shows -- another branch's record is skipped, not masked: masked, its place between
// two records the branch can write was a line search for its time. Each side has a record of another branch nearer
// the anchor than the branch's own: before, a check-in that is also the record right before the chain's hours (the
// read's one unbounded record); after, a checkout between the anchor and the branch's next record. The branch reads
// the same two neighbours with and without them; head office reads them (CONTROL).
func TestInspectDB_ABranchsNeighboursAreTheViewsOwn(t *testing.T) {
	type pair struct{ before, after string }
	word := func(e *Event) string {
		if e == nil {
			return "none"
		}
		return string(e.Direction) + " " + e.At.UTC().Format("02 15:04")
	}
	read := func(hidden bool) (head, branch pair) {
		w := newWorld(t)
		w.tapAt("in", w.at(-2, 10, 0), w.home)
		w.tapAt("out", w.at(-2, 18, 0), w.home)
		anchor := w.tapAt("in", w.at(0, 9, 0), w.home)
		w.tapAt("in", w.at(0, 20, 0), w.home)
		if hidden {
			w.tapAt("in", w.at(-1, 3, 0), w.other) // before the chain's hours (the anchor less 27 h)
			w.tapAt("out", w.at(0, 14, 0), w.other)
		}
		c := w.claimDirect(anchor, KindOut, w.at(0, 17, 0))
		for _, v := range []struct {
			view permission.View
			into *pair
		}{{permission.ViewAll(), &head}, {permission.ViewOf(w.home), &branch}} {
			in, err := w.svc.InspectIn(w.ctx, w.tenant, c, v.view, nil)
			if err != nil {
				t.Fatalf("hidden %v: %v", hidden, err)
			}
			*v.into = pair{word(in.Before), word(in.After)}
			if in.BranchView == v.view.All() {
				t.Errorf("hidden %v, view all %v: BranchView %v", hidden, v.view.All(), in.BranchView)
			}
		}
		return head, branch
	}
	headWith, branchWith := read(true)
	headWithout, branchWithout := read(false)
	if branchWith != branchWithout {
		t.Errorf("the branch reads %+v with another branch's records and %+v without -- want the same", branchWith, branchWithout)
	}
	if branchWithout.after == "none" || branchWithout.before == "none" {
		t.Errorf("PREMISE: the branch reads %+v, want both of its own neighbours", branchWithout)
	}
	if headWith == headWithout || headWith.after == branchWith.after || headWith.before == branchWith.before {
		t.Errorf("CONTROL: head office reads %+v with the other branch's records and %+v without", headWith, headWithout)
	}
}

// TestInspectDB_HiddenRecordsReachNoLimitOfTheBranchs (M17-04 audit round 5 follow-up): another branch's records alone
// filling the chain read's row limit (chainRowLimit, within the chain's hours) are head office's errChainTooLong; the
// branch's focus does not read the whole chain, so it reads normally -- its own neighbours, pending.
func TestInspectDB_HiddenRecordsReachNoLimitOfTheBranchs(t *testing.T) {
	w := newWorld(t)
	w.tapAt("in", w.at(-1, 9, 0), w.home)
	anchor := w.tapAt("in", w.at(0, 9, 0), w.home)
	w.tapAt("in", w.at(0, 20, 0), w.home)
	if err := w.asOwner(func(ctx context.Context, tx pgx.Tx) error {
		_, e := tx.Exec(ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, tag_uid, occurred_at, created_at, verdict, channel, type, sun_valid, ctr, business_day_start)
		        SELECT $1, $2, $3, $4, $5::timestamptz + n * interval '1 second', $5::timestamptz + n * interval '1 second', 'ok', 'nfc', 'out', true, 50000 + n, $6
		          FROM generate_series(1, $7::int) AS n`, w.tenant, w.who, w.other, w.plaque, w.at(0, 12, 0), w.at(0, 5, 0), chainRowLimit)
		return e
	}); err != nil {
		t.Fatal(err)
	}
	c := w.claimDirect(anchor, KindOut, w.at(0, 17, 0))
	if _, err := w.svc.InspectIn(w.ctx, w.tenant, c, permission.ViewAll(), nil); !errors.Is(err, errChainTooLong) {
		t.Fatalf("CONTROL: head office reads %v, want errChainTooLong", err)
	}
	branch, err := w.svc.InspectIn(w.ctx, w.tenant, c, permission.ViewOf(w.home), nil)
	if err != nil {
		t.Fatalf("the branch's focus over another branch's %d records: %v", chainRowLimit, err)
	}
	if branch.State != StatePending || !branch.BranchView || branch.Anchor.ID != anchor ||
		branch.Before == nil || !branch.Before.At.Equal(w.at(-1, 9, 0)) || branch.After == nil || !branch.After.At.Equal(w.at(0, 20, 0)) {
		t.Errorf("the branch reads %q, branch view %v, anchor %v, before %+v, after %+v -- want pending, its own anchor and neighbours",
			branch.State, branch.BranchView, branch.Anchor.ID, branch.Before, branch.After)
	}
}

// TestInspectDB_AHiddenRecordSettlesNothingTheViewSays (M17-04 audit round 3): another branch's record that closes the
// anchor makes the claim "already resolved" for head office; in the branch view that state would say the hidden
// record's direction and order, so the claim reads pending -- the view decides only Reject, which reads no state.
func TestInspectDB_AHiddenRecordSettlesNothingTheViewSays(t *testing.T) {
	w := newWorld(t)
	anchor := w.tapAt("in", w.at(0, 9, 0), w.home)
	w.tapAt("out", w.at(0, 15, 0), w.other)
	c := w.claimDirect(anchor, KindOut, w.at(0, 17, 0))
	head, err := w.svc.InspectIn(w.ctx, w.tenant, c, permission.ViewAll(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if head.State != StateResolved {
		t.Fatalf("CONTROL: head office reads %q, want resolved -- the 15:00 out closes the anchor", head.State)
	}
	branch, err := w.svc.InspectIn(w.ctx, w.tenant, c, permission.ViewOf(w.home), nil)
	if err != nil {
		t.Fatal(err)
	}
	if branch.State != StatePending || branch.Window != nil || !branch.BranchView || branch.After != nil {
		t.Errorf("the branch view reads %q, window %+v, branch view %v, after %+v -- want pending, no window, no after",
			branch.State, branch.Window, branch.BranchView, branch.After)
	}
}

// TestInspectDB_APeersVenueNeighbourIsNotTheBranchs (M17-04 audit rounds 3 and 5): a neighbour taken at a holding
// peer's plaque is head office's (ADR 0027 §9) -- the branch view skips it and reads its own next record; head office
// reads the peer's. 00043's transactions_site_excludes_the_local_venue gives a peer's row no local venue, so the view's
// place predicate leaves it out.
func TestInspectDB_APeersVenueNeighbourIsNotTheBranchs(t *testing.T) {
	p := newPeerWorld(t)
	anchor := p.tapAt("in", p.at(0, 9, 0), p.home)
	p.peerTap("in", p.at(0, 20, 0))
	p.tapAt("in", p.at(0, 22, 0), p.home)
	c := p.claimDirect(anchor, KindOut, p.at(0, 17, 0))
	for _, v := range []struct {
		what  string
		view  permission.View
		after time.Time
	}{{"head office", permission.ViewAll(), p.at(0, 20, 0)}, {"the home branch", permission.ViewOf(p.home), p.at(0, 22, 0)}} {
		in, err := p.svc.InspectIn(p.ctx, p.tenant, c, v.view, nil)
		if err != nil {
			t.Fatalf("%s: %v", v.what, err)
		}
		if in.After == nil || !in.After.At.Equal(v.after) {
			t.Errorf("%s: after = %+v, want the record at %v", v.what, in.After, v.after)
		}
	}
}

// TestInspectDB_ABranchsStateIsTheClaimsOwn (M17-04 audit round 4): in a branch view the claim's state never comes
// from the chain -- three shapes in which another branch's record settles head office's state, each read with and
// without that record: the branch's state is the same both ways (the claim row's own: pending, or expired by its
// claimed moment), head office's differs (CONTROL).
//
//	window: a check-in at the other branch at 16:00, before the claimed 17:00 checkout -- head office: outside the
//	        window; the branch: pending.
//	expiry: the same, 100 days back -- head office checks the window first (outside it); the branch: expired.
//	dayHasIn: a check-in at the other branch at 08:00, a checkout at home at 12:00 written after the 17:00 anchor
//	        checkout -- head office: the anchor is an "extra" (resolved); the branch: pending. The 08:00 check-in is
//	        no neighbour of the anchor.
func TestInspectDB_ABranchsStateIsTheClaimsOwn(t *testing.T) {
	type states struct{ head, branch State }
	build := func(t *testing.T, shape string, hidden bool) states {
		w := newWorld(t)
		var c uuid.UUID
		switch shape {
		case "window", "expiry":
			d := 0
			if shape == "expiry" {
				d = -100
			}
			anchor := w.tapAt("in", w.at(d, 9, 0), w.home)
			if hidden {
				w.tapAt("in", w.at(d, 16, 0), w.other)
			}
			c = w.claimDirect(anchor, KindOut, w.at(d, 17, 0))
		case "dayHasIn":
			if hidden {
				w.tapAt("in", w.at(0, 8, 0), w.other)
			}
			anchor := w.tapAt("out", w.at(0, 17, 0), w.home)
			s, ok := tap.BusinessDayStart(w.at(0, 12, 0), w.cutoff)
			if !ok {
				t.Fatal("no business day")
			}
			w.ctr++
			if err := w.asOwner(func(ctx context.Context, tx pgx.Tx) error {
				_, err := tx.Exec(ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, tag_uid, occurred_at, created_at, verdict, channel, type, sun_valid, ctr, business_day_start)
				                        VALUES ($1, $2, $3, $4, $5, $6, 'ok', 'nfc', 'out', true, $7, $8)`,
					w.tenant, w.who, w.home, w.plaque, w.at(0, 12, 0), w.at(0, 18, 0), w.ctr, s)
				return err
			}); err != nil {
				t.Fatal(err)
			}
			c = w.claimDirect(anchor, KindIn, w.at(0, 16, 0))
		}
		var got states
		for _, v := range []struct {
			view permission.View
			into *State
		}{{permission.ViewAll(), &got.head}, {permission.ViewOf(w.home), &got.branch}} {
			in, err := w.svc.InspectIn(w.ctx, w.tenant, c, v.view, nil)
			if err != nil {
				t.Fatalf("%s, hidden %v: %v", shape, hidden, err)
			}
			*v.into = in.State
			if !v.view.All() && in.Window != nil {
				t.Errorf("%s, hidden %v: the branch view carries a window %+v", shape, hidden, *in.Window)
			}
		}
		return got
	}
	for _, c := range []struct {
		shape        string
		branch, head State // head: with the hidden record
	}{
		{"window", StatePending, StateOutsideWindow},
		{"expiry", StateExpired, StateOutsideWindow},
		{"dayHasIn", StatePending, StateResolved},
	} {
		with, without := build(t, c.shape, true), build(t, c.shape, false)
		if with.branch != c.branch || without.branch != c.branch {
			t.Errorf("%s: the branch reads %q with the other branch's record and %q without, want %q both ways",
				c.shape, with.branch, without.branch, c.branch)
		}
		if with.head != c.head || without.head == with.head {
			t.Errorf("CONTROL %s: head office reads %q with the record (want %q) and %q without", c.shape, with.head, c.head, without.head)
		}
	}
	// A decided claim reads decided in the branch too: the decision is the claim's own row. And it reads no neighbours,
	// as head office's (evaluate stops before the chain) -- the branch's own records on either side included.
	w := newWorld(t)
	w.tapAt("in", w.at(-1, 9, 0), w.home)
	c := w.claimDirect(w.tapAt("in", w.at(0, 9, 0), w.home), KindOut, w.at(0, 17, 0))
	w.tapAt("in", w.at(0, 20, 0), w.home)
	if _, err := w.decide(c, Rejected, nil, false); err != nil {
		t.Fatal(err)
	}
	for _, v := range []permission.View{permission.ViewOf(w.home), permission.ViewAll()} {
		in, err := w.svc.InspectIn(w.ctx, w.tenant, c, v, nil)
		if err != nil || in.State != StateDecided || in.Before != nil || in.After != nil {
			t.Errorf("a rejected claim, read in a view of all %v: %q (%v), before %+v, after %+v -- want %q and no neighbours",
				v.All(), in.State, err, in.Before, in.After, StateDecided)
		}
	}
}
