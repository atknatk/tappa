package review

// review_db_test.go -- M17-50 on real Postgres: the review's domain gate (ADR 0037 §4; ADR 0052 Ç1, Ç2) -- a
// linked manager's own record, a manual record without the manual authority, four eyes and the owner's narrow
// exception, an inactive reviewer -- each refusal writing no decision, the own-record and own-entry refusals
// leaving exactly one review.refused row after the rollback; the stamps self_decided and self_reviewed_own_entry
// on the decision's trail row; and the statement's own channel split (InsertTransactionReview's
// may_decide_manual).

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/config"
	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/store"
	"github.com/atknatk/tappa/test/dbenv"
	"github.com/atknatk/tappa/test/fixtures"
)

type rvWorld struct {
	t      *testing.T
	ctx    context.Context
	data   *db.DB
	owner  *pgx.Conn
	rv     *Reviewer
	tenant uuid.UUID
	venue  uuid.UUID
}

func newRVWorld(t *testing.T) *rvWorld {
	t.Helper()
	appDSN, ownerDSN := os.Getenv("DATABASE_URL"), os.Getenv("DATABASE_MIGRATE_URL")
	if appDSN == "" || ownerDSN == "" {
		dbenv.Skip(t, "DATABASE_URL and DATABASE_MIGRATE_URL are both required (real Postgres)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	data, err := db.New(ctx, &config.Config{DatabaseURL: config.NewDSN(appDSN)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(data.Close)
	trail, err := audit.New(data)
	if err != nil {
		t.Fatal(err)
	}
	rv, err := NewReviewer(data, trail, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	owner, err := pgx.Connect(ctx, ownerDSN)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = owner.Close(context.Background()) })
	w := &rvWorld{t: t, ctx: ctx, data: data, owner: owner, rv: rv, tenant: uuid.New()}
	w.exec(`INSERT INTO tenants (id, name, vat_number, business_type, structure) VALUES ($1, 'm17-50 review', $2, 'restaurant', 'single')`,
		w.tenant, "VAT-M1750R-"+w.tenant.String())
	if err := owner.QueryRow(ctx, `INSERT INTO locations (tenant_id, name) VALUES ($1, 'm17-50 venue') RETURNING id`, w.tenant).Scan(&w.venue); err != nil {
		t.Fatal(err)
	}
	return w
}

func (w *rvWorld) exec(sql string, args ...any) {
	w.t.Helper()
	if _, err := w.owner.Exec(w.ctx, sql, args...); err != nil {
		w.t.Fatalf("%s: %v", sql, err)
	}
}

func (w *rvWorld) admin(role, mode, status string) uuid.UUID {
	w.t.Helper()
	id := uuid.New()
	if mode == "" {
		mode = "all"
	}
	// One plain INSERT of a fresh row, the mode in it (cmd/opadmin TestTablesLock_AdminRowsAreWrittenUnderTheHolder).
	w.exec(`INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role, status, scope_mode) VALUES ($1, $2, 'M17-50', $3, $4, $5, $6, $7)`,
		id, w.tenant, "rv-"+id.String()[:12]+"@example.test", "$2a$12$"+strings.Repeat("h", 53), role, status, mode)
	if mode == "locations" {
		// A branch manager of the world's venue (M17-04: since 00136 a scopeless one sees no branch).
		var owner uuid.UUID
		if err := w.owner.QueryRow(w.ctx, `SELECT id FROM admin_users WHERE tenant_id = $1 AND role = 'owner' AND status = 'active' AND unlinked_at IS NULL ORDER BY id LIMIT 1`, w.tenant).Scan(&owner); err != nil {
			w.t.Fatalf("a branch manager needs the world's owner first: %v", err)
		}
		if err := giveScopeAs(w.ctx, w.owner, w.tenant, id, owner, w.venue); err != nil {
			w.t.Fatal(err)
		}
	}
	return id
}

func (w *rvWorld) person(linkTo uuid.UUID) uuid.UUID {
	w.t.Helper()
	id := uuid.New()
	// Born linked, as the business's owner (M17-51: 00135 refuses a link no owner wrote, the carry aside).
	var link *uuid.UUID
	if linkTo != uuid.Nil {
		link = &linkTo
	}
	tx, err := w.owner.Begin(w.ctx)
	if err != nil {
		w.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(w.ctx) }()
	// 00135's born arm (M17-51 round 1): a row born linked is the carry or an owner's act -- this business's owner
	// marks the transaction first.
	if _, err := tx.Exec(w.ctx, `SELECT set_config('app.tenant_id', $1::uuid::text, true),
	        set_config('tappa.admin_actor', (SELECT id::text FROM admin_users WHERE tenant_id = $1::uuid AND role = 'owner'
	                                          AND status = 'active' AND unlinked_at IS NULL ORDER BY id LIMIT 1), true)`, w.tenant); err != nil {
		w.t.Fatal(err)
	}
	if _, err := tx.Exec(w.ctx, `INSERT INTO employees (id, tenant_id, location_id, full_name, status, invited_at, admin_user_id) VALUES ($1, $2, $3, 'M17-50 Person', 'active', now(), $4)`,
		id, w.tenant, w.venue, link); err != nil {
		w.t.Fatalf("a linked person: %v", err)
	}
	if err := tx.Commit(w.ctx); err != nil {
		w.t.Fatal(err)
	}
	return id
}

// ownerLink changes person's link to admin as the business's owner would (M17-51, 00135): one transaction in the
// business's context with an active owner who can sign in as the actor.
func (w *rvWorld) ownerLink(person, admin uuid.UUID) {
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
	if _, err := tx.Exec(w.ctx, `UPDATE employees SET admin_user_id = $2 WHERE id = $1`, person, admin); err != nil {
		w.t.Fatalf("link as the owner: %v", err)
	}
	if err := tx.Commit(w.ctx); err != nil {
		w.t.Fatal(err)
	}
}

// record writes a flagged record of person: a tap (qr) when by is uuid.Nil, else a manual one entered by by.
func (w *rvWorld) record(person, by uuid.UUID) uuid.UUID {
	w.t.Helper()
	var id uuid.UUID
	var err error
	if by == uuid.Nil {
		err = w.owner.QueryRow(w.ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type)
		                               VALUES ($1, $2, $3, now() - interval '2 hours', 'flag', 'qr', 'in') RETURNING id`, w.tenant, person, w.venue).Scan(&id)
	} else {
		err = w.owner.QueryRow(w.ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type, entered_by, trust)
		                               VALUES ($1, $2, $3, now() - interval '2 hours', 'flag', 'manual', 'in', $4, 20) RETURNING id`, w.tenant, person, w.venue, by).Scan(&id)
	}
	if err != nil {
		w.t.Fatalf("a flagged record: %v", err)
	}
	return id
}

func (w *rvWorld) decisions(record uuid.UUID) int64 {
	w.t.Helper()
	var n int64
	if err := w.owner.QueryRow(w.ctx, `SELECT count(*) FROM transaction_reviews WHERE tenant_id = $1 AND transaction_id = $2`, w.tenant, record).Scan(&n); err != nil {
		w.t.Fatal(err)
	}
	return n
}

func (w *rvWorld) trail(action string, record uuid.UUID) []map[string]any {
	w.t.Helper()
	rows, err := w.owner.Query(w.ctx, `SELECT detail FROM audit_log WHERE tenant_id = $1 AND action = $2 AND target = $3 ORDER BY at`, w.tenant, action, record.String())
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

func (w *rvWorld) decide(record, reviewer uuid.UUID, o Outcome, manual bool) error {
	return w.rv.Record(w.ctx, Decision{TenantID: w.tenant, TransactionID: record, ReviewerID: reviewer, Outcome: o, MayDecideManual: manual})
}

// refusedOnce asserts a refusal wrote no decision and exactly n review.refused rows for record so far, the last
// naming reason and layer and no note.
func (w *rvWorld) refusedOnce(record uuid.UUID, n int, reason, layer string) {
	w.t.Helper()
	if d := w.decisions(record); d != 0 {
		w.t.Errorf("%d decisions written for a refused attempt", d)
	}
	rows := w.trail(ActionRefused, record)
	if len(rows) != n {
		w.t.Fatalf("%d %s rows, want %d", len(rows), ActionRefused, n)
	}
	last := rows[len(rows)-1]
	if last["reason"] != reason || last["layer"] != layer || last["path"] != "review" || last["record_id"] != record.String() ||
		last["direction"] != "in" || last["occurred_at"] == nil || last["employee_id"] == nil {
		w.t.Errorf("the refusal row: %v, want reason %s layer %s", last, reason, layer)
	}
	if _, ok := last["note"]; ok {
		w.t.Errorf("the refusal row names a note: %v", last)
	}
}

// TestReviewDB_ALinkedManagerDecidesNoRecordOfTheirOwn (ADR 0037 §10 criterion 1, the domain layer): a manager
// whose login is linked to the record's person is refused (ErrSelfReview) on a tap record, approval and rejection,
// nothing written, one review.refused row per attempt; CONTROLS: another manager decides it; a linked OWNER decides
// their own record and the decision's trail row carries self_decided (criterion 2), no other row does.
func TestReviewDB_ALinkedManagerDecidesNoRecordOfTheirOwn(t *testing.T) {
	w := newRVWorld(t)
	owner := w.admin("owner", "all", "active")
	head := w.admin("manager", "all", "active")
	branch := w.admin("manager", "locations", "active")
	for i, who := range []uuid.UUID{head, branch} {
		rec := w.record(w.person(who), uuid.Nil)
		for n, o := range []Outcome{Approved, Rejected} {
			if err := w.decide(rec, who, o, i == 0); !errors.Is(err, ErrSelfReview) {
				t.Fatalf("the linked manager's %s: %v, want ErrSelfReview", o, err)
			}
			w.refusedOnce(rec, n+1, "own_record", "domain")
		}
		if err := w.decide(rec, owner, Approved, true); err != nil {
			t.Errorf("CONTROL: the owner decides it: %v", err)
		}
	}
	own := w.record(w.person(owner), uuid.Nil)
	if err := w.decide(own, owner, Approved, true); err != nil {
		t.Fatalf("the linked owner's own record: %v", err)
	}
	if rows := w.trail(Action, own); len(rows) != 1 || rows[0]["self_decided"] != true {
		t.Errorf("review.recorded of the owner's own record: %v, want self_decided", rows)
	}
	other := w.record(w.person(uuid.Nil), uuid.Nil)
	if err := w.decide(other, owner, Rejected, true); err != nil {
		t.Fatal(err)
	}
	if rows := w.trail(Action, other); len(rows) != 1 || rows[0]["self_decided"] != nil {
		t.Errorf("review.recorded of another's record carries a stamp: %v", rows)
	}
}

// TestReviewDB_AManualRecordIsHeadOfficesAndFourEyes: a manual record is refused to a caller without the manual
// authority (ErrManualNeedsHeadOffice, nothing written, no trail row) and to its writer (ErrFourEyes, one
// review.refused row); a head-office manager who wrote it cannot decide it even when the owner is gone. CONTROLS:
// another head-office manager decides it; a tap record is decided without the manual authority.
func TestReviewDB_AManualRecordIsHeadOfficesAndFourEyes(t *testing.T) {
	w := newRVWorld(t)
	w.admin("owner", "all", "active")
	head := w.admin("manager", "all", "active")
	head2 := w.admin("manager", "all", "active")
	branch := w.admin("manager", "locations", "active")
	manual := w.record(w.person(uuid.Nil), branch)
	for _, c := range []struct {
		who    uuid.UUID
		matrix bool
	}{{branch, false}, {head, false}, {branch, true}} {
		if err := w.decide(manual, c.who, Approved, c.matrix); !errors.Is(err, ErrManualNeedsHeadOffice) {
			t.Errorf("a manual record without the authority (matrix %v): %v, want ErrManualNeedsHeadOffice", c.matrix, err)
		}
	}
	if d, r := w.decisions(manual), len(w.trail(ActionRefused, manual)); d != 0 || r != 0 {
		t.Errorf("%d decisions and %d refusal rows", d, r)
	}
	tap := w.record(w.person(uuid.Nil), uuid.Nil)
	if err := w.decide(tap, branch, Approved, false); err != nil {
		t.Errorf("CONTROL: a branch manager decides a tap record: %v", err)
	}

	byHead := w.record(w.person(uuid.Nil), head)
	if err := w.decide(byHead, head, Approved, true); !errors.Is(err, ErrFourEyes) {
		t.Fatalf("the writer decides their own manual record: %v, want ErrFourEyes", err)
	}
	w.refusedOnce(byHead, 1, "own_entry", "domain")
	if err := w.decide(byHead, head2, Rejected, true); err != nil {
		t.Errorf("CONTROL: another head-office manager decides it: %v", err)
	}
}

// TestReviewDB_TheOwnersNarrowExceptionIsStamped (#24, the domain layer): an owner who wrote a manual record (sent
// for review) and is the business's only approver decides it, and the decision's trail row carries
// self_reviewed_own_entry (a separate stamp from self_decided) -- a branch manager beside them is no approver of a
// manual record and changes nothing (CONTROL); with a second owner, or an active 'all' manager,
// the same decision is ErrFourEyes with one refusal row, and the other approver's decision passes.
func TestReviewDB_TheOwnersNarrowExceptionIsStamped(t *testing.T) {
	for _, other := range []string{"", "branch manager", "owner", "all manager"} {
		t.Run("beside "+map[string]string{"": "nobody", "branch manager": "a branch manager", "owner": "a second owner", "all manager": "an active 'all' manager"}[other], func(t *testing.T) {
			w := newRVWorld(t)
			// The owner wrote the manual record and sent it for review (a 'flag' row with entered_by the owner);
			// the promotion path to the same state -- a manager's record, the manager made the sole owner -- is
			// internal/db TestFourEyes00134_TheOwnersNarrowException's (it needs UPDATEs of admin_users, which this
			// package's fixtures do not write: cmd/opadmin TestTablesLock_AdminRowsAreWrittenUnderTheHolder).
			o := w.admin("owner", "all", "active")
			rec := w.record(w.person(uuid.Nil), o)
			var approver uuid.UUID
			switch other {
			case "owner":
				approver = w.admin("owner", "all", "active")
			case "all manager":
				approver = w.admin("manager", "all", "active")
			case "branch manager":
				w.admin("manager", "locations", "active")
			}
			err := w.decide(rec, o, Approved, true)
			if other == "" || other == "branch manager" {
				if err != nil {
					t.Fatalf("the sole approver's own entry: %v", err)
				}
				rows := w.trail(Action, rec)
				if len(rows) != 1 || rows[0]["self_reviewed_own_entry"] != true || rows[0]["self_decided"] != nil {
					t.Errorf("review.recorded: %v, want self_reviewed_own_entry alone", rows)
				}
				return
			}
			if !errors.Is(err, ErrFourEyes) {
				t.Fatalf("the owner's own entry beside %s: %v, want ErrFourEyes", other, err)
			}
			w.refusedOnce(rec, 1, "own_entry", "domain")
			if err := w.decide(rec, approver, Approved, true); err != nil {
				t.Errorf("CONTROL: the other approver decides it: %v", err)
			}
		})
	}
}

// TestReviewDB_AnInactiveReviewerIsRefused: a disabled manager and an id that is no membership are refused
// (ErrNotAReviewer), nothing written.
func TestReviewDB_AnInactiveReviewerIsRefused(t *testing.T) {
	w := newRVWorld(t)
	disabled := w.admin("manager", "all", "disabled")
	rec := w.record(w.person(uuid.Nil), uuid.Nil)
	for _, who := range []uuid.UUID{disabled, uuid.New()} {
		if err := w.decide(rec, who, Approved, true); !errors.Is(err, ErrNotAReviewer) {
			t.Errorf("an inactive reviewer: %v, want ErrNotAReviewer", err)
		}
	}
	if d := w.decisions(rec); d != 0 {
		t.Errorf("%d decisions", d)
	}
}

// TestInsertTransactionReview_AManualRowMatchesOnlyWithTheManualAuthority: the statement itself (the domain's gate
// bypassed): may_decide_manual false is ZERO ROWS on a manual record and a row on a tap record; true is a row on
// the manual record (CONTROL). The class is in the statement, not in a Go filter.
func TestInsertTransactionReview_AManualRowMatchesOnlyWithTheManualAuthority(t *testing.T) {
	w := newRVWorld(t)
	w.admin("owner", "all", "active")
	head := w.admin("manager", "all", "active")
	branch := w.admin("manager", "locations", "active")
	manual := w.record(w.person(uuid.Nil), branch)
	tap := w.record(w.person(uuid.Nil), uuid.Nil)
	insert := func(record uuid.UUID, may bool) error {
		return w.data.WithTenant(w.ctx, w.tenant, func(ctx context.Context, tx pgx.Tx) error {
			_, err := store.New(tx).InsertTransactionReview(ctx, store.InsertTransactionReviewParams{TenantID: w.tenant, TransactionID: record,
				ReviewerID: head, Outcome: "approved", MayDecideManual: may})
			return err
		})
	}
	if err := insert(manual, false); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("a manual record without the authority: %v, want no rows", err)
	}
	if err := insert(tap, false); err != nil {
		t.Errorf("CONTROL: a tap record without the authority: %v", err)
	}
	if err := insert(manual, true); err != nil {
		t.Errorf("CONTROL: the manual record with the authority: %v", err)
	}
}

// TestClassify_MapsTheReviewTriggersArmsByName: 00133's and 00134's named arms map by CONSTRAINT name; the
// unnamed self-review arms keep their message prefix.
func TestClassify_MapsTheReviewTriggersArmsByName(t *testing.T) {
	for _, c := range []struct {
		code, constraint, msg string
		want                  error
	}{
		{"23514", "manual_review_four_eyes", "anything", ErrFourEyes},
		{"23514", "manual_review_needs_head_office", "anything", ErrManualNeedsHeadOffice},
		{"23514", "review_needs_active_reviewer", "anything", ErrNotAReviewer},
		{"23514", "", "self-review forbidden: the reviewer's login is linked to the reviewed employee", ErrSelfReview},
		{"23514", "", "self-review forbidden: reviewer equals the reviewed employee", ErrSelfReview},
		{"23505", "transaction_reviews_txn_key", "duplicate", ErrAlreadyDecided},
	} {
		if got := classify(pgErr(c.code, c.constraint, c.msg)); !errors.Is(got, c.want) {
			t.Errorf("%s/%s -> %v, want %v", c.code, c.constraint, got, c.want)
		}
	}
	other := pgErr("23514", "", "only flag transactions are reviewable")
	if got := classify(other); got != other {
		t.Errorf("an unnamed check violation -> %v, want it unchanged", got)
	}
}

func pgErr(code, constraint, msg string) error {
	return &pgconn.PgError{Code: code, ConstraintName: constraint, Message: msg}
}

// TestReviewDB_TheDatabasesRefusalIsTrailedToo (ADR 0037 §4: "iki ret yolu aynı sonuca iner"): the gate passes a
// manager on another's record, and the person's row is linked to that manager before the INSERT (afterGate, a
// committed link); the trigger refuses (00133's link clause), the error is ErrSelfReview, nothing is written, and
// the attempt leaves exactly one review.refused row with layer "database".
func TestReviewDB_TheDatabasesRefusalIsTrailedToo(t *testing.T) {
	w := newRVWorld(t)
	w.admin("owner", "all", "active")
	head := w.admin("manager", "all", "active")
	person := w.person(uuid.Nil)
	rec := w.record(person, uuid.Nil)
	w.rv.afterGate = func() { w.ownerLink(person, head) }
	t.Cleanup(func() { w.rv.afterGate = nil })
	if err := w.decide(rec, head, Approved, true); !errors.Is(err, ErrSelfReview) {
		t.Fatalf("a link written after the gate: %v, want ErrSelfReview from the trigger", err)
	}
	w.refusedOnce(rec, 1, "own_record", "database")
}

// TestReviewDB_TheRecordsOwnPersonsLoginIsNoOtherApprover (the card's correction of 2026-12-13, the domain layer):
// an active 'all' manager whose login is linked to the RECORD'S PERSON cannot decide that record (ErrSelfReview),
// so is no approver of it -- the owner's own entry of that person is decided under the exception, stamped
// self_reviewed_own_entry; CONTROL: the same manager closes the exception on another person's record
// (ErrFourEyes). An OWNER linked to the record's person decides it (self_decided), so stays an approver and
// closes the exception (ErrFourEyes), and decides it themself (CONTROL).
func TestReviewDB_TheRecordsOwnPersonsLoginIsNoOtherApprover(t *testing.T) {
	t.Run("an all manager linked to the record's person", func(t *testing.T) {
		w := newRVWorld(t)
		o := w.admin("owner", "all", "active")
		m := w.admin("manager", "all", "active")
		rec := w.record(w.person(m), o)
		others := w.record(w.person(uuid.Nil), o)
		if err := w.decide(others, o, Approved, true); !errors.Is(err, ErrFourEyes) {
			t.Fatalf("CONTROL: the owner's own entry of another person beside the 'all' manager: %v, want ErrFourEyes", err)
		}
		if err := w.decide(rec, m, Approved, true); !errors.Is(err, ErrSelfReview) {
			t.Fatalf("PREMISE: the linked manager decides their own record: %v, want ErrSelfReview", err)
		}
		if err := w.decide(rec, o, Approved, true); err != nil {
			t.Fatalf("the owner's own entry of the linked manager's person: %v, want the exception", err)
		}
		if rows := w.trail(Action, rec); len(rows) != 1 || rows[0]["self_reviewed_own_entry"] != true {
			t.Errorf("review.recorded: %v, want self_reviewed_own_entry", rows)
		}
	})
	t.Run("an owner linked to the record's person", func(t *testing.T) {
		w := newRVWorld(t)
		o := w.admin("owner", "all", "active")
		o2 := w.admin("owner", "all", "active")
		rec := w.record(w.person(o2), o)
		if err := w.decide(rec, o, Approved, true); !errors.Is(err, ErrFourEyes) {
			t.Fatalf("the owner's own entry of the second owner's person: %v, want ErrFourEyes", err)
		}
		w.refusedOnce(rec, 1, "own_entry", "domain") // the domain's set, not only the trigger's
		if err := w.decide(rec, o2, Approved, true); err != nil {
			t.Fatalf("CONTROL: the linked owner decides their own record: %v", err)
		}
		if rows := w.trail(Action, rec); len(rows) != 1 || rows[0]["self_decided"] != true {
			t.Errorf("review.recorded: %v, want self_decided", rows)
		}
	})
}

// TestReviewDB_AnotherBranchsRecordIsAnsweredAsGone (M17-04, ADR 0052 Ç1's one rule for a punch write): a branch
// manager decides a flagged record only when its punch location AND the person's unit on the punch's Monday are in
// the scope. A record of another branch, and a record at the manager's branch of a person of another branch, are
// both ErrNotReviewable -- the answer a record that does not exist gets -- with no decision and no audit row of any
// kind. CONTROLS: the same manager decides a record of its own branch's person at its branch; head office decides
// the other two.
func TestReviewDB_AnotherBranchsRecordIsAnsweredAsGone(t *testing.T) {
	w := newRVWorld(t)
	owner := w.admin("owner", "all", "active")
	head := w.admin("manager", "all", "active")
	var other uuid.UUID
	if err := w.owner.QueryRow(w.ctx, `INSERT INTO locations (tenant_id, name) VALUES ($1, 'm17-04 other branch') RETURNING id`, w.tenant).Scan(&other); err != nil {
		t.Fatal(err)
	}
	// A manager of the OTHER branch only (born 'locations' by 00136's default, the scope row written by the owner).
	branch := uuid.New()
	w.exec(`INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role, status) VALUES ($1, $2, 'M17-04', $3, $4, 'manager', 'active')`,
		branch, w.tenant, "rv-"+branch.String()[:12]+"@example.test", "$2a$12$"+strings.Repeat("h", 53))
	if err := giveScopeAs(w.ctx, w.owner, w.tenant, branch, owner, other); err != nil {
		t.Fatal(err)
	}
	at := func(person, venue uuid.UUID) uuid.UUID {
		var id uuid.UUID
		if err := w.owner.QueryRow(w.ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type)
		                                  VALUES ($1, $2, $3, now() - interval '2 hours', 'flag', 'nfc', 'in') RETURNING id`, w.tenant, person, venue).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	homeHere := w.person(uuid.Nil) // home: w.venue
	var homeThere uuid.UUID
	if err := w.owner.QueryRow(w.ctx, `INSERT INTO employees (tenant_id, location_id, full_name, status, invited_at) VALUES ($1, $2, 'M17-04 There', 'active', now()) RETURNING id`,
		w.tenant, other).Scan(&homeThere); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		what   string
		record uuid.UUID
	}{
		{"another branch's record", at(homeHere, w.venue)},
		{"another branch's person at the manager's branch", at(homeHere, other)},
	} {
		before := len(w.trail(Action, c.record)) + len(w.trail(ActionRefused, c.record))
		if err := w.decide(c.record, branch, Approved, false); !errors.Is(err, ErrNotReviewable) {
			t.Errorf("%s: %v, want ErrNotReviewable", c.what, err)
		}
		if d := w.decisions(c.record); d != 0 {
			t.Errorf("%s: %d decisions written", c.what, d)
		}
		if after := len(w.trail(Action, c.record)) + len(w.trail(ActionRefused, c.record)); after != before {
			t.Errorf("%s: the refusal wrote %d audit rows", c.what, after-before)
		}
		if err := w.decide(c.record, head, Rejected, true); err != nil {
			t.Errorf("CONTROL: head office decides %s: %v", c.what, err)
		}
	}
	own := at(homeThere, other)
	if err := w.decide(own, branch, Approved, false); err != nil {
		t.Errorf("CONTROL: the branch manager decides its own branch's record: %v", err)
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

// TestReviewDB_BothHalvesOfTheBranchRule (M17-04 audit round 2, item 4; ADR 0052 Ç1's one rule, as the manual and
// claim writers' tests pin it): a branch manager of `other` decides a flagged record only when the punch's venue AND
// the person's unit on the punch's Monday are both in scope.
//   - the VENUE half: the branch's own person (profile and unit `other`) at the business's first venue -- refused;
//   - the UNIT half: a person whose profile is `other` but whose unit since 2020 is the first venue, at `other` --
//     refused (the profile alone would have allowed it);
//   - CONTROL: the branch's own person at `other` is decided.
//
// Each refusal is ErrNotReviewable and writes no decision.
func TestReviewDB_BothHalvesOfTheBranchRule(t *testing.T) {
	w := newRVWorld(t)
	owner := w.admin("owner", "all", "active")
	var other uuid.UUID
	if err := w.owner.QueryRow(w.ctx, `INSERT INTO locations (tenant_id, name) VALUES ($1, 'm17-04 other branch') RETURNING id`, w.tenant).Scan(&other); err != nil {
		t.Fatal(err)
	}
	branch := uuid.New()
	w.exec(`INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role, status) VALUES ($1, $2, 'M17-04', $3, $4, 'manager', 'active')`,
		branch, w.tenant, "rv-"+branch.String()[:12]+"@example.test", "$2a$12$"+strings.Repeat("h", 53))
	if err := giveScopeAs(w.ctx, w.owner, w.tenant, branch, owner, other); err != nil {
		t.Fatal(err)
	}
	person := func(name string) uuid.UUID {
		var id uuid.UUID
		if err := w.owner.QueryRow(w.ctx, `INSERT INTO employees (tenant_id, location_id, full_name, status, invited_at) VALUES ($1, $2, $3, 'active', now()) RETURNING id`,
			w.tenant, other, name).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	ours, moved := person("M17-04 Ours"), person("M17-04 Moved")
	// moved's unit is the first venue since 2020 (the owner, marked as the actor, writes the dated row).
	tx, err := w.owner.Begin(w.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(w.ctx, `SELECT set_config('tappa.admin_actor', $1, true)`, owner.String()); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(w.ctx, `INSERT INTO employee_unit_assignments (tenant_id, employee_id, location_id, effective_from, created_by)
	                             VALUES ($1, $2, $3, '2020-01-06', $4)`, w.tenant, moved, w.venue, owner); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(w.ctx); err != nil {
		t.Fatal(err)
	}
	at := func(p, venue uuid.UUID) uuid.UUID {
		var id uuid.UUID
		if err := w.owner.QueryRow(w.ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type)
		                                  VALUES ($1, $2, $3, now() - interval '2 hours', 'flag', 'nfc', 'in') RETURNING id`, w.tenant, p, venue).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	for _, c := range []struct {
		what   string
		record uuid.UUID
	}{
		{"the venue half: the branch's own person at another venue", at(ours, w.venue)},
		{"the unit half: a person whose unit is elsewhere, at the branch", at(moved, other)},
	} {
		if err := w.decide(c.record, branch, Approved, false); !errors.Is(err, ErrNotReviewable) {
			t.Errorf("%s: %v, want ErrNotReviewable", c.what, err)
		}
		if d := w.decisions(c.record); d != 0 {
			t.Errorf("%s: %d decisions written", c.what, d)
		}
	}
	if err := w.decide(at(ours, other), branch, Approved, false); err != nil {
		t.Errorf("CONTROL: the branch manager decides its own person's record at its branch: %v", err)
	}
}
