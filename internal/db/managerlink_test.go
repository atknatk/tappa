package db

// managerlink_test.go -- M17-49 (ADR 0037 T148-1; docs/plan/m17-ik.md M17-49): migrations 00129-00133 -- the
// link between a panel login and the same person's employee row (employees.admin_user_id), its database trail,
// the self-card belt, and the refusals of a linked manager's decisions on their own records.
//
// Everything runs in opTx's transaction (rolled back) and every probe is the DIRECT STATEMENT as tappa_app in
// the tenant's context -- the domain's gates bypassed (the card: "alan kapısı atlanarak, doğrudan ifadeyle").
// The world is built by the owner; each probe runs in a savepoint that is always rolled back, so a probe that
// passes leaves nothing for the next one.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/store"
)

// The three files whose Downs refuse while an employee row is linked (the identity walks set the links aside
// before them -- aiLaterMigrations).
const (
	managerLinkMigration          = 129
	managerLinkBeltMigration      = 132
	managerLinkDecisionsMigration = 133
)

const (
	mlLinkFile     = "00129_link_manager_logins_to_employees.sql"
	mlValidateFile = "00130_validate_the_manager_link.sql"
	mlIndexFile    = "00131_index_the_manager_link.sql"
	mlBeltFile     = "00132_trail_the_manager_link_and_belt_the_own_card.sql"
	mlDecisionFile = "00133_refuse_self_decisions.sql"
	// mlOwnerArmFile is M17-51's: a link change needs an owner actor (00135).
	mlOwnerArmFile = "00135_the_manager_link_needs_an_owner.sql"
)

// mlProtected are the self-card belt's fields on employees (M17-05's list, with standard_hours_per_day added
// by the user's decision of 2026-12-12) and a value each that differs from what a row is born with.
var mlProtected = []struct{ col, value string }{
	{"fixed_hours", "12.50"},
	{"standard_hours_per_day", "7.50"},
	{"employment_type", "part_time"},
	{"registration_status", "registered"},
	{"hire_date", "2026-01-05"},
	{"termination_date", "2026-12-31"},
	{"day_cutoff", "06:00"},
}

// mlWorld is a holding world (KM the employer, KF its peer, C outside) and KM's logins and people:
//   - owner  -- an owner, LINKED to eOwner;      ownerU -- a second owner, eOwnerU its own row UNLINKED;
//   - head   -- a manager in 'all' mode, LINKED to eHead; head2 -- the same, eHead2 its own row UNLINKED;
//   - branch -- a manager in 'locations' mode, LINKED to eBranch;
//   - disabled -- a manager whose membership is disabled;
//   - eOther -- an employee nobody is linked to;
//   - cOwner -- an owner of C (another business outside KM's group).
type mlWorld struct {
	holdingWorld
	kmVenue                                         uuid.UUID
	owner, ownerU, head, head2, branch, disabled    uuid.UUID
	eOwner, eOwnerU, eHead, eHead2, eBranch, eOther uuid.UUID
	cOwner                                          uuid.UUID
}

func mlAdmin(t *testing.T, ctx context.Context, tx pgx.Tx, tenant uuid.UUID, role, status string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	// Born 'all' (head office), as every membership was before 00136 (M17-04): a test that means a branch manager
	// narrows it.
	aiExec(t, ctx, tx, `INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role, status, scope_mode)
	                    VALUES ($1, $2, 'M17-49 Admin', $3, $4, $5, $6, 'all')`, id, tenant, aiEmail(), opFakeDigest("a"), role, status)
	return id
}

func mlEmployee(t *testing.T, ctx context.Context, tx pgx.Tx, tenant, venue uuid.UUID) uuid.UUID {
	t.Helper()
	id := uuid.New()
	aiExec(t, ctx, tx, `INSERT INTO employees (id, tenant_id, location_id, full_name, status, invited_at)
	                    VALUES ($1, $2, $3, 'M17-49 Person', 'active', now())`, id, tenant, venue)
	return id
}

// mlLink links an employee row to a login, as the owner (mlOwnerLink: since 00135 a link needs an owner actor).
func mlLink(t *testing.T, ctx context.Context, tx pgx.Tx, employee, admin uuid.UUID) {
	t.Helper()
	mlOwnerLink(t, ctx, tx, employee, admin)
}

// mlOwnerLink writes employees.admin_user_id (admin: a uuid.UUID, or nil to unlink) the way 00135 admits it -- an
// active owner of the row's business who can sign in named as the actor, in that business's context -- on the
// caller's owner transaction, and puts the three settings back as they were, so the rest of the transaction runs
// in the context it had (a fail-closed probe after it still meets no actor).
func mlOwnerLink(t *testing.T, ctx context.Context, q opQuerier, employee uuid.UUID, admin any) {
	t.Helper()
	var tenant, owner uuid.UUID
	if err := q.QueryRow(ctx, `SELECT e.tenant_id, a.id FROM employees e
	                             JOIN admin_users a ON a.tenant_id = e.tenant_id AND a.role = 'owner' AND a.status = 'active'
	                                               AND a.unlinked_at IS NULL
	                            WHERE e.id = $1 ORDER BY a.id LIMIT 1`, employee).Scan(&tenant, &owner); err != nil {
		t.Fatalf("PREMISE: the employee row's business has no active owner to link as (00135): %v", err)
	}
	var prevTenant, prevActor, prevSource string
	if err := q.QueryRow(ctx, `SELECT coalesce(current_setting('app.tenant_id', true), ''),
	                                  coalesce(current_setting('tappa.admin_actor', true), ''),
	                                  coalesce(current_setting('tappa.admin_actor_source', true), '')`).Scan(&prevTenant, &prevActor, &prevSource); err != nil {
		t.Fatal(err)
	}
	set := func(tenantGUC, actor, source string) {
		t.Helper()
		if _, err := q.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true), set_config('tappa.admin_actor', $2, true),
		                                 set_config('tappa.admin_actor_source', $3, true)`, tenantGUC, actor, source); err != nil {
			t.Fatal(err)
		}
	}
	set(tenant.String(), owner.String(), "")
	if _, err := q.Exec(ctx, `UPDATE employees SET admin_user_id = $2 WHERE id = $1`, employee, admin); err != nil {
		t.Fatalf("link %s as the owner: %v", employee, err)
	}
	set(prevTenant, prevActor, prevSource)
}

func mlNewWorld(t *testing.T, ctx context.Context, tx pgx.Tx) mlWorld {
	t.Helper()
	w := mlWorld{holdingWorld: holdingWorldTx(t, ctx, tx, "")}
	if err := tx.QueryRow(ctx, `INSERT INTO locations (tenant_id, name) VALUES ($1, 'KM Plant') RETURNING id`, w.km).Scan(&w.kmVenue); err != nil {
		t.Fatalf("KM venue: %v", err)
	}
	w.owner, w.ownerU = mlAdmin(t, ctx, tx, w.km, "owner", "active"), mlAdmin(t, ctx, tx, w.km, "owner", "active")
	w.head, w.head2 = mlAdmin(t, ctx, tx, w.km, "manager", "active"), mlAdmin(t, ctx, tx, w.km, "manager", "active")
	w.branch = mlAdmin(t, ctx, tx, w.km, "manager", "active")
	w.disabled = mlAdmin(t, ctx, tx, w.km, "manager", "disabled")
	// A branch manager: 'all' -> 'locations' only narrows, so the owner's plain UPDATE needs no actor (00126).
	aiExec(t, ctx, tx, `UPDATE admin_users SET scope_mode = 'locations' WHERE id = $1`, w.branch)
	for _, e := range []*uuid.UUID{&w.eOwner, &w.eOwnerU, &w.eHead, &w.eHead2, &w.eBranch, &w.eOther} {
		*e = mlEmployee(t, ctx, tx, w.km, w.kmVenue)
	}
	mlLink(t, ctx, tx, w.eOwner, w.owner)
	mlLink(t, ctx, tx, w.eHead, w.head)
	mlLink(t, ctx, tx, w.eBranch, w.branch)
	w.cOwner = mlAdmin(t, ctx, tx, w.c, "owner", "active")
	return w
}

// mlMark is the transaction's actor marker and source marker for a probe ("" = not set).
type mlMark struct {
	actor  string
	source string
}

func mlActor(id uuid.UUID) mlMark { return mlMark{actor: id.String()} }

// mlApp runs fn as tappa_app in tenant's context with m set, in a savepoint that is ALWAYS rolled back.
func mlApp(t *testing.T, ctx context.Context, tx pgx.Tx, tenant uuid.UUID, m mlMark, fn func(app pgx.Tx) error) error {
	t.Helper()
	var err error
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		err = aiApp(t, ctx, sp, tenant, func(app pgx.Tx) error {
			if m.actor != "" {
				if _, e := app.Exec(ctx, `SELECT set_config('tappa.admin_actor', $1, true)`, m.actor); e != nil {
					return e
				}
			}
			if m.source != "" {
				if _, e := app.Exec(ctx, `SELECT set_config('tappa.admin_actor_source', $1, true)`, m.source); e != nil {
					return e
				}
			}
			return fn(app)
		})
	})
	return err
}

// mlExec is mlApp for one statement.
func mlExec(t *testing.T, ctx context.Context, tx pgx.Tx, tenant uuid.UUID, m mlMark, sql string, args ...any) error {
	t.Helper()
	return mlApp(t, ctx, tx, tenant, m, func(app pgx.Tx) error {
		_, err := app.Exec(ctx, sql, args...)
		return err
	})
}

var mlIDInMessage = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-`)

// mlRefused fails unless err is code with a message containing msg (and, when constraint is not "", that
// constraint name); no refusal may carry an id.
func mlRefused(t *testing.T, err error, code, constraint, msg, what string) {
	t.Helper()
	var pg *pgconn.PgError
	if !errors.As(err, &pg) {
		t.Errorf("%s: %v, want %s %q", what, err, code, msg)
		return
	}
	if pg.Code != code || !strings.Contains(pg.Message, msg) || (constraint != "" && pg.ConstraintName != constraint) {
		t.Errorf("%s: %s %q (constraint %q), want %s %q (constraint %q)", what, pg.Code, pg.Message, pg.ConstraintName, code, msg, constraint)
	}
	if mlIDInMessage.MatchString(pg.Message + pg.Detail) {
		t.Errorf("%s: the refusal carries an id: %q", what, pg.Message)
	}
}

// mlPasses fails on err.
func mlPasses(t *testing.T, err error, what string) {
	t.Helper()
	if err != nil {
		t.Errorf("%s: %v, want it to pass", what, err)
	}
}

// ------------------------------------------------------------- the records --

// mlFlagged writes a flagged tap record (qr) of employee, as the owner, and returns its id.
func mlFlagged(t *testing.T, ctx context.Context, tx pgx.Tx, w mlWorld, employee uuid.UUID) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := tx.QueryRow(ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type)
	                            VALUES ($1, $2, $3, now() - interval '2 hours', 'flag', 'qr', 'in') RETURNING id`,
		w.km, employee, w.kmVenue).Scan(&id); err != nil {
		t.Fatalf("a flagged record: %v", err)
	}
	return id
}

// mlManualFlagged writes a manual 'flag' record of employee entered by by, as the owner (the manual trigger
// fires for the owner too: by must be an active login of KM).
func mlManualFlagged(t *testing.T, ctx context.Context, tx pgx.Tx, w mlWorld, employee, by uuid.UUID) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := tx.QueryRow(ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type, entered_by, trust)
	                            VALUES ($1, $2, $3, now() - interval '2 hours', 'flag', 'manual', 'in', $4, 0) RETURNING id`,
		w.km, employee, w.kmVenue, by).Scan(&id); err != nil {
		t.Fatalf("a manual flagged record: %v", err)
	}
	return id
}

// mlClaim writes an open check-in of employee (an anchor with a business day) and a claim of its missing
// out, as the owner; it returns the claim and the moment an approval would name.
func mlClaim(t *testing.T, ctx context.Context, tx pgx.Tx, w mlWorld, employee uuid.UUID) (uuid.UUID, time.Time) {
	t.Helper()
	in := time.Now().UTC().Truncate(time.Second).Add(-5 * time.Hour)
	out := in.Add(4 * time.Hour)
	var anchor, claim uuid.UUID
	// The feed's trigger writes an ok tap's event in the transaction's tenant context (punch_feed's rule).
	aiExec(t, ctx, tx, `SELECT set_config('app.tenant_id', $1, true)`, w.km.String())
	defer aiExec(t, ctx, tx, `SELECT set_config('app.tenant_id', '', true)`)
	if err := tx.QueryRow(ctx, `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type, business_day_start)
	                            VALUES ($1, $2, $3, $4, 'ok', 'qr', 'in', $5) RETURNING id`,
		w.km, employee, w.kmVenue, in, in.Add(-3*time.Hour)).Scan(&anchor); err != nil {
		t.Fatalf("a claim's anchor: %v", err)
	}
	if err := tx.QueryRow(ctx, `INSERT INTO punch_claims (tenant_id, employee_id, anchor_transaction_id, kind, claimed_at)
	                            VALUES ($1, $2, $3, 'out', $4) RETURNING id`, w.km, employee, anchor, out).Scan(&claim); err != nil {
		t.Fatalf("a claim: %v", err)
	}
	return claim, out
}

const (
	mlReviewSQL = `INSERT INTO transaction_reviews (tenant_id, transaction_id, reviewer_id, outcome) VALUES ($1, $2, $3, $4)`
	mlRejectSQL = `INSERT INTO punch_claim_decisions (tenant_id, claim_id, outcome, decided_by) VALUES ($1, $2, 'rejected', $3)`
	mlManualSQL = `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type, entered_by, trust,
	                                         site_tenant_id, site_location_id)
	               VALUES ($1, $2, $3, $4, $5, 'manual', $6, $7, 0, $8, $9) RETURNING id`
)

// mlManual is one manual record as tappa_app writes it: local (site nil) or at a partner's venue.
type mlManual struct {
	employee, by uuid.UUID
	verdict      string
	kind         string // "" = "in"
	at           time.Time
	site         bool // at KF's venue
}

func (w mlWorld) manual(ctx context.Context, app pgx.Tx, m mlManual) (uuid.UUID, error) {
	kind := m.kind
	if kind == "" {
		kind = "in"
	}
	at := m.at
	if at.IsZero() {
		at = time.Now().Add(-time.Hour)
	}
	var loc, siteTenant, siteVenue any = w.kmVenue, nil, nil
	if m.site {
		loc, siteTenant, siteVenue = nil, w.kf, w.kfVenue
	}
	var by any = m.by
	if m.by == uuid.Nil {
		by = nil
	}
	var id uuid.UUID
	err := app.QueryRow(ctx, mlManualSQL, w.km, m.employee, loc, at, m.verdict, kind, by, siteTenant, siteVenue).Scan(&id)
	return id, err
}

// mlWriteManual is one manual record's direct statement as tappa_app in KM's context (rolled back).
func mlWriteManual(t *testing.T, ctx context.Context, tx pgx.Tx, w mlWorld, m mlManual) error {
	t.Helper()
	return mlApp(t, ctx, tx, w.km, mlMark{}, func(app pgx.Tx) error {
		_, err := w.manual(ctx, app, m)
		return err
	})
}

// mlApprove is a claim's approval as the product writes it (ADR 0032 §C.4): the manual record (entered_by =
// the decider, verdict) and the decision naming it, in one transaction (rolled back).
func mlApprove(t *testing.T, ctx context.Context, tx pgx.Tx, w mlWorld, claim uuid.UUID, employee, decider uuid.UUID, at time.Time, verdict string) error {
	t.Helper()
	return mlApp(t, ctx, tx, w.km, mlMark{}, func(app pgx.Tx) error {
		rec, err := w.manual(ctx, app, mlManual{employee: employee, by: decider, verdict: verdict, kind: "out", at: at})
		if err != nil {
			return err
		}
		_, err = app.Exec(ctx, `INSERT INTO punch_claim_decisions (tenant_id, claim_id, outcome, decided_by, approved_at, transaction_id)
		                        VALUES ($1, $2, 'approved', $3, $4, $5)`, w.km, claim, decider, at, rec)
		return err
	})
}

const (
	mlSelfReview   = "self-review forbidden: the reviewer's login is linked to the reviewed employee"
	mlSelfClaim    = "the decider is the claimant (their login is linked"
	mlCodeCheck    = sqlstateCheckViolation
	mlCodePriv     = sqlstateInsufficientPrivi
	mlOwnCardField = "a manager cannot change the protected card fields of their own employee row"
	mlOwnPayPeriod = "a manager cannot change the pay periods of their own employee row"

	mlManualReviewNeedsHeadOffice = "the reviewer is not an active owner or an active manager of the whole business"
)

// --------------------------------------------------------- 00129: the column --

// TestManagerLink00129_TheColumnTheKeyTheIndexAndTheReach: employees.admin_user_id is a nullable uuid with no
// DEFAULT; the composite key to admin_users (id, tenant_id) is ON DELETE RESTRICT and VALIDATED (00130); the
// partial index (00131) is valid; tappa_app reads, inserts and updates the column (its table-level grant, ADR
// 0037 §4: no column list); PUBLIC and the product's four definer/writer roles reach nothing of it.
func TestManagerLink00129_TheColumnTheKeyTheIndexAndTheReach(t *testing.T) {
	ctx, tx := opTx(t)
	var typ, def string
	var notNull bool
	if err := tx.QueryRow(ctx, `SELECT format_type(a.atttypid, a.atttypmod), a.attnotnull, coalesce(pg_get_expr(d.adbin, d.adrelid), '-')
	                              FROM pg_attribute a LEFT JOIN pg_attrdef d ON d.adrelid = a.attrelid AND d.adnum = a.attnum
	                             WHERE a.attrelid = 'public.employees'::regclass AND a.attname = 'admin_user_id' AND NOT a.attisdropped`).
		Scan(&typ, &notNull, &def); err != nil {
		t.Fatalf("the column: %v", err)
	}
	if typ != "uuid" || notNull || def != "-" {
		t.Errorf("employees.admin_user_id is %s nn=%v def=%s, want a nullable uuid with no default", typ, notNull, def)
	}
	var fk string
	var validated bool
	if err := tx.QueryRow(ctx, `SELECT pg_get_constraintdef(oid), convalidated FROM pg_constraint
	                             WHERE conrelid = 'public.employees'::regclass AND conname = 'employees_admin_user_fk'`).Scan(&fk, &validated); err != nil {
		t.Fatalf("the key: %v", err)
	}
	if fk != "FOREIGN KEY (admin_user_id, tenant_id) REFERENCES admin_users(id, tenant_id) ON DELETE RESTRICT" || !validated {
		t.Errorf("employees_admin_user_fk is %q validated=%v", fk, validated)
	}
	var idx string
	var valid bool
	if err := tx.QueryRow(ctx, `SELECT pg_get_indexdef(i.indexrelid), i.indisvalid FROM pg_index i
	                             WHERE i.indexrelid = 'public.employees_tenant_admin_user_idx'::regclass`).Scan(&idx, &valid); err != nil {
		t.Fatalf("the index: %v", err)
	}
	if idx != "CREATE INDEX employees_tenant_admin_user_idx ON public.employees USING btree (tenant_id, admin_user_id) WHERE (admin_user_id IS NOT NULL)" || !valid {
		t.Errorf("the index is %q valid=%v", idx, valid)
	}
	for _, verb := range []string{"SELECT", "INSERT", "UPDATE"} {
		if opInt(t, ctx, tx, `SELECT has_column_privilege('tappa_app', 'public.employees', 'admin_user_id', $1)::int`, verb) != 1 {
			t.Errorf("tappa_app lacks %s on employees.admin_user_id", verb)
		}
	}
	for _, role := range []string{"public", "tappa_resolver", "tappa_identitydefiner", "tappa_holdingdefiner", "tappa_feedwriter"} {
		for _, verb := range []string{"SELECT", "INSERT", "UPDATE", "REFERENCES"} {
			if opInt(t, ctx, tx, `SELECT has_column_privilege($1, 'public.employees', 'admin_user_id', $2)::int`, role, verb) != 0 {
				t.Errorf("%s holds %s on employees.admin_user_id", role, verb)
			}
		}
	}
}

// TestManagerLink00129_ACrossTenantLinkIsRefusedByTheKey: as tappa_app in KM's context, linking a KM row to C's
// owner -- by UPDATE and by INSERT -- is refused by the composite key (23503 on employees_admin_user_fk); so is
// deleting a linked membership row (ON DELETE RESTRICT, the owner's delete). CONTROL: KM's own owner links.
func TestManagerLink00129_ACrossTenantLinkIsRefusedByTheKey(t *testing.T) {
	ctx, tx := opTx(t)
	w := mlNewWorld(t, ctx, tx)
	fkRefused := func(err error, what string) {
		t.Helper()
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != sqlstateForeignKeyViolation || pg.ConstraintName != "employees_admin_user_fk" {
			t.Errorf("%s: %v, want 23503 on employees_admin_user_fk", what, err)
		}
	}
	fkRefused(mlExec(t, ctx, tx, w.km, mlActor(w.owner), `UPDATE employees SET admin_user_id = $2 WHERE id = $1`, w.eOther, w.cOwner),
		"a KM row linked to C's owner")
	fkRefused(mlExec(t, ctx, tx, w.km, mlActor(w.owner), `INSERT INTO employees (tenant_id, location_id, full_name, admin_user_id) VALUES ($1, $2, 'X', $3)`,
		w.km, w.kmVenue, w.cOwner), "a KM row born linked to C's owner")
	fkRefused(mlExec(t, ctx, tx, w.km, mlActor(w.owner), `UPDATE employees SET admin_user_id = $2 WHERE id = $1`, w.eOther, uuid.New()),
		"a KM row linked to no membership")
	err := opTry(t, ctx, tx, `DELETE FROM admin_users WHERE id = $1`, w.head)
	if code, _ := opCode(err); code != sqlstateForeignKeyViolation {
		t.Errorf("deleting a linked membership row: %v, want 23503 (ON DELETE RESTRICT)", err)
	}
	mlPasses(t, mlExec(t, ctx, tx, w.km, mlActor(w.owner), `UPDATE employees SET admin_user_id = $2 WHERE id = $1`, w.eOther, w.head2),
		"CONTROL: a KM row linked to KM's own manager")
}

// TestManagerLink00129_TheLinkIsTheTenantsOwnUnderRLS is the isolation probe, with NO tenant predicate (CLAUDE.md
// §6): KM's linked rows and their trail rows are read in KM's context and in no other -- C's, KF's (a peer: the
// holding's surfaces do not open employees) and no context read 0.
func TestManagerLink00129_TheLinkIsTheTenantsOwnUnderRLS(t *testing.T) {
	ctx, tx := opTx(t)
	w := mlNewWorld(t, ctx, tx)
	count := func(tenant uuid.UUID, sql string, args ...any) int64 {
		var n int64
		if err := holdingAppIn(t, ctx, tx, tenant, func(sp pgx.Tx) error { return sp.QueryRow(ctx, sql, args...).Scan(&n) }); err != nil {
			t.Fatal(err)
		}
		return n
	}
	links := `SELECT count(*) FROM employees WHERE admin_user_id = ANY ($1)`
	trail := `SELECT count(*) FROM audit_log WHERE action = 'employee.manager_link_changed' AND target = ANY ($1)`
	ids := []uuid.UUID{w.owner, w.head, w.branch}
	targets := []string{w.eOwner.String(), w.eHead.String(), w.eBranch.String()}
	if n := count(w.km, links, ids); n != 3 {
		t.Fatalf("CONTROL: KM's context reads %d linked rows, want 3", n)
	}
	if n := count(w.km, trail, targets); n != 3 {
		t.Fatalf("CONTROL: KM's context reads %d trail rows, want 3", n)
	}
	for who, tenant := range map[string]uuid.UUID{"C": w.c, "KF (a peer)": w.kf, "no context": uuid.Nil} {
		if n := count(tenant, links, ids); n != 0 {
			t.Errorf("%s reads %d of KM's linked rows", who, n)
		}
		if n := count(tenant, trail, targets); n != 0 {
			t.Errorf("%s reads %d of KM's trail rows", who, n)
		}
	}
}

// ---------------------------------------------------------- 00132: the trail --

// mlTrail is the trail rows of one employee row, oldest first: actor (or "-") and detail.
func mlTrail(t *testing.T, ctx context.Context, q opQuerier, employee uuid.UUID) []string {
	t.Helper()
	rows, err := q.Query(ctx, `SELECT coalesce(actor_id::text, '-') || ' ' || detail::text FROM audit_log
	                            WHERE action = 'employee.manager_link_changed' AND target = $1 ORDER BY at, id`, employee.String())
	if err != nil {
		t.Fatal(err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TestManagerLink00132_TheTrailRecordsEveryChangeAndNothingElse: as tappa_app, a row born linked writes one
// trail row (from null); a change, and an unlink, one each (the old and the new value); actor_id is NULL on
// every one. A row born unlinked, an UPDATE that writes the same link again and an UPDATE of another column
// write none.
func TestManagerLink00132_TheTrailRecordsEveryChangeAndNothingElse(t *testing.T) {
	ctx, tx := opTx(t)
	w := mlNewWorld(t, ctx, tx)
	var trail []string
	err := mlApp(t, ctx, tx, w.km, mlActor(w.owner), func(app pgx.Tx) error {
		var born, plain uuid.UUID
		if err := app.QueryRow(ctx, `INSERT INTO employees (tenant_id, location_id, full_name, admin_user_id) VALUES ($1, $2, 'Born', $3) RETURNING id`,
			w.km, w.kmVenue, w.head2).Scan(&born); err != nil {
			return err
		}
		if err := app.QueryRow(ctx, `INSERT INTO employees (tenant_id, location_id, full_name) VALUES ($1, $2, 'Plain') RETURNING id`,
			w.km, w.kmVenue).Scan(&plain); err != nil {
			return err
		}
		for _, s := range []struct {
			sql  string
			args []any
		}{
			{`UPDATE employees SET admin_user_id = $2 WHERE id = $1`, []any{born, w.head2}},  // the same link again
			{`UPDATE employees SET full_name = 'Renamed' WHERE id = $1`, []any{born}},        // another column
			{`UPDATE employees SET admin_user_id = $2 WHERE id = $1`, []any{born, w.ownerU}}, // a change
			{`UPDATE employees SET admin_user_id = NULL WHERE id = $1`, []any{born}},         // an unlink
		} {
			if _, err := app.Exec(ctx, s.sql, s.args...); err != nil {
				return fmt.Errorf("%s: %w", s.sql, err)
			}
		}
		if got := mlTrail(t, ctx, app, plain); len(got) != 0 {
			t.Errorf("a row born unlinked wrote %v", got)
		}
		trail = mlTrail(t, ctx, app, born)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		fmt.Sprintf(`- {"to": "%s", "from": null}`, w.head2),
		fmt.Sprintf(`- {"to": "%s", "from": "%s"}`, w.ownerU, w.head2),
		fmt.Sprintf(`- {"to": null, "from": "%s"}`, w.ownerU),
	}
	// One transaction: every row has the same at, so the trail is compared as a set.
	slices.Sort(trail)
	slices.Sort(want)
	if strings.Join(trail, "\n") != strings.Join(want, "\n") {
		t.Errorf("the trail:\n%s\nwant\n%s", strings.Join(trail, "\n"), strings.Join(want, "\n"))
	}
}

// TestManagerLink00132_TheTrailStaysAndCannotBeDeleted (ADR 0037 §10 criterion 4, the trail's half): tappa_app
// can neither delete nor rewrite a trail row (no DELETE, no UPDATE on audit_log: 42501), and the owner is
// refused by audit_log's append-only trigger (tappa_forbid_mutation, 23001). The row is still there after.
func TestManagerLink00132_TheTrailStaysAndCannotBeDeleted(t *testing.T) {
	ctx, tx := opTx(t)
	w := mlNewWorld(t, ctx, tx)
	if got := mlTrail(t, ctx, tx, w.eHead); len(got) != 1 {
		t.Fatalf("PREMISE: the link of eHead left %d trail rows, want 1", len(got))
	}
	opWant(t, mlExec(t, ctx, tx, w.km, mlMark{}, `DELETE FROM audit_log WHERE action = 'employee.manager_link_changed' AND target = $1`, w.eHead.String()),
		sqlstateInsufficientPrivi, "tappa_app deleting the trail")
	opWant(t, mlExec(t, ctx, tx, w.km, mlMark{}, `UPDATE audit_log SET detail = '{}' WHERE action = 'employee.manager_link_changed' AND target = $1`, w.eHead.String()),
		sqlstateInsufficientPrivi, "tappa_app rewriting the trail")
	for _, s := range []string{
		`DELETE FROM audit_log WHERE action = 'employee.manager_link_changed' AND target = $1`,
		`UPDATE audit_log SET detail = '{}' WHERE action = 'employee.manager_link_changed' AND target = $1`,
	} {
		err := opTry(t, ctx, tx, s, w.eHead.String())
		if code, msg := opCode(err); code != sqlstateRestrictViolation || !strings.Contains(msg, "append-only table audit_log") {
			t.Errorf("the owner's %s: %v, want audit_log's append-only refusal", strings.Fields(s)[0], err)
		}
	}
	if got := mlTrail(t, ctx, tx, w.eHead); len(got) != 1 {
		t.Errorf("after the refusals the trail holds %d rows", len(got))
	}
}

// -------------------------------------------------------- 00132: the belt --

// TestOwnCardBelt00132_ALinkedManagerCannotChangeTheirOwnFields: every protected field of a linked manager's
// own row (standard_hours_per_day among them since the user's decision of 2026-12-12) is refused to that
// manager's actor (UPDATE), and a row INSERTed linked to the actor with a protected value is refused too.
// CONTROLS: the owner changes their own linked row (ADR 0037 §2) and the manager's; another manager changes the
// manager's; the manager changes another person's; an unlinked manager changes their own unlinked row.
func TestOwnCardBelt00132_ALinkedManagerCannotChangeTheirOwnFields(t *testing.T) {
	ctx, tx := opTx(t)
	w := mlNewWorld(t, ctx, tx)
	for _, f := range mlProtected {
		set := `UPDATE employees SET ` + f.col + ` = '` + f.value + `' WHERE id = $1`
		for _, self := range []struct {
			who        string
			actor, row uuid.UUID
		}{{"the head-office manager", w.head, w.eHead}, {"the branch manager", w.branch, w.eBranch}} {
			mlRefused(t, mlExec(t, ctx, tx, w.km, mlActor(self.actor), set, self.row), mlCodePriv, "", mlOwnCardField,
				self.who+" changing their own "+f.col)
		}
		mlPasses(t, mlExec(t, ctx, tx, w.km, mlActor(w.owner), set, w.eOwner), "CONTROL: the owner, their own "+f.col)
		mlPasses(t, mlExec(t, ctx, tx, w.km, mlActor(w.owner), set, w.eHead), "CONTROL: the owner, the manager's "+f.col)
		mlPasses(t, mlExec(t, ctx, tx, w.km, mlActor(w.head2), set, w.eHead), "CONTROL: another manager, the manager's "+f.col)
		mlPasses(t, mlExec(t, ctx, tx, w.km, mlActor(w.head), set, w.eBranch), "CONTROL: the manager, another person's "+f.col)
		mlPasses(t, mlExec(t, ctx, tx, w.km, mlActor(w.head2), set, w.eHead2), "CONTROL: an unlinked manager, their own unlinked row's "+f.col)
		insert := `INSERT INTO employees (tenant_id, location_id, full_name, admin_user_id, ` + f.col + `) VALUES ($1, $2, 'X', $3, '` + f.value + `')`
		mlRefused(t, mlExec(t, ctx, tx, w.km, mlActor(w.head), insert, w.km, w.kmVenue, w.head), mlCodePriv, "", mlOwnCardField,
			"a row born linked to its writer with a "+f.col)
		mlPasses(t, mlExec(t, ctx, tx, w.km, mlActor(w.owner), insert, w.km, w.kmVenue, w.head),
			"CONTROL: the owner writes a row born linked to the manager with a "+f.col)
	}
	// The carry (M17-51): a deactivated row of the address linked to the manager by the owner, then the manager's own
	// add of the address -- born linked to its writer with no protected value, which 00132 lets through (and 00135's
	// born arm, as the carry).
	carried := "carried-" + uuid.NewString()[:8] + "@iso.example"
	aiExec(t, ctx, tx, `SELECT set_config('app.tenant_id', $1, true), set_config('tappa.admin_actor', $2, true)`, w.km.String(), w.owner.String())
	aiExec(t, ctx, tx, `INSERT INTO employees (tenant_id, location_id, full_name, email, status, deactivated_at, admin_user_id)
	        VALUES ($1, $2, 'Gone', $3, 'deactivated', now(), $4)`, w.km, w.kmVenue, carried, w.head)
	aiExec(t, ctx, tx, `SELECT set_config('app.tenant_id', '', true), set_config('tappa.admin_actor', '', true)`)
	mlPasses(t, mlExec(t, ctx, tx, w.km, mlActor(w.head), `INSERT INTO employees (tenant_id, location_id, full_name, email, admin_user_id) VALUES ($1, $2, 'X', $3, $4)`,
		w.km, w.kmVenue, carried, w.head), "CONTROL: a row born linked to its writer with no protected value (the carry, M17-51)")
}

// TestOwnCardBelt00132_UnlinkAndEditInOneStatementIsRefused: the OLD arm -- a linked manager unlinking their
// row and changing a protected field in ONE statement is refused (the function checks the actor against the
// old link too). Unlinking alone is no protected write: 00132 lets it through, and since M17-51 00135 refuses it
// for anybody but an owner (manager_link_needs_an_owner) -- the self-card belt's message stays on the two
// statements above because its trigger sorts first.
func TestOwnCardBelt00132_UnlinkAndEditInOneStatementIsRefused(t *testing.T) {
	ctx, tx := opTx(t)
	w := mlNewWorld(t, ctx, tx)
	mlRefused(t, mlExec(t, ctx, tx, w.km, mlActor(w.head), `UPDATE employees SET admin_user_id = NULL, fixed_hours = 40 WHERE id = $1`, w.eHead),
		mlCodePriv, "", mlOwnCardField, "unlink and edit in one statement")
	mlRefused(t, mlExec(t, ctx, tx, w.km, mlActor(w.head), `UPDATE employees SET admin_user_id = $2, hire_date = '2026-01-05' WHERE id = $1`, w.eHead, w.head2),
		mlCodePriv, "", mlOwnCardField, "relink to another and edit in one statement")
	mlRefused(t, mlExec(t, ctx, tx, w.km, mlActor(w.head), `UPDATE employees SET admin_user_id = NULL WHERE id = $1`, w.eHead),
		mlCodeCheck, "manager_link_needs_an_owner", "needs an owner of the row's business who can sign in",
		"the unlink alone: no protected field, and 00135's (M17-51) -- a manager does not unlink")
	mlPasses(t, mlExec(t, ctx, tx, w.km, mlActor(w.owner), `UPDATE employees SET admin_user_id = NULL WHERE id = $1`, w.eHead),
		"CONTROL: the owner's unlink alone writes no protected field")
}

// TestOwnCardBelt00132_TheBeltIsFailClosed: on a linked row's protected field the belt refuses no marker, an
// empty marker, both markers, an unknown source, an actor that is no ACTIVE login of the ROW's business (a
// disabled one, another business's, none) -- and binds the actor to NEW.tenant_id, not to the transaction's
// context: run as the owner (RLS off) in C's context with C's owner as the actor, KM's row is refused.
// CONTROLS: the /v1 runner's source ('api') and a migration's ('migration') pass.
func TestOwnCardBelt00132_TheBeltIsFailClosed(t *testing.T) {
	ctx, tx := opTx(t)
	w := mlNewWorld(t, ctx, tx)
	hire := `UPDATE employees SET hire_date = '2026-01-05' WHERE id = $1`
	for _, c := range []struct {
		what string
		mark mlMark
		msg  string
	}{
		{"no marker", mlMark{}, "needs a panel actor or a system source, and neither is set"},
		{"both markers", mlMark{actor: w.owner.String(), source: "api"}, "names both a panel actor and a system source"},
		{"an unknown source", mlMark{source: "seed"}, "names an unknown system source"},
		{"a disabled login as the actor", mlActor(w.disabled), "needs an active manager login of its own business as the actor"},
		{"another business's owner as the actor", mlActor(w.cOwner), "needs an active manager login of its own business as the actor"},
		{"no login as the actor", mlActor(uuid.New()), "needs an active manager login of its own business as the actor"},
	} {
		mlRefused(t, mlExec(t, ctx, tx, w.km, c.mark, hire, w.eHead), mlCodePriv, "", c.msg, c.what)
	}
	for _, src := range []string{"api", "migration"} {
		mlPasses(t, mlExec(t, ctx, tx, w.km, mlMark{source: src}, hire, w.eHead), "CONTROL: the source "+src)
	}
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		aiExec(t, ctx, sp, `SELECT set_config('app.tenant_id', $1, true), set_config('tappa.admin_actor', $2, true)`, w.c.String(), w.cOwner.String())
		mlRefused(t, opTry(t, ctx, sp, hire, w.eHead), mlCodePriv, "", "needs an active manager login of its own business",
			"the owner role in C's context, C's owner as the actor, KM's row")
	})
}

// TestOwnCardBelt00132_OnlyAReallyChangedFieldCounts: SetEmployeeEmployment writes every card column on each
// save; a linked manager changing only a field outside the list (default pay type) on their own row passes
// although the statement names the protected ones. CONTROLS: the same statement with one protected value
// changed is refused -- the fixed hours, and the standard day (protected by the user's decision of 2026-12-12).
func TestOwnCardBelt00132_OnlyAReallyChangedFieldCounts(t *testing.T) {
	ctx, tx := opTx(t)
	w := mlNewWorld(t, ctx, tx)
	// The card as it stands, written the maintenance path's way (the belt runs for the owner too).
	aiExec(t, ctx, tx, `SELECT set_config('tappa.admin_actor_source', 'migration', true)`)
	aiExec(t, ctx, tx, `UPDATE employees SET hire_date = '2025-03-03', employment_type = 'full_time', registration_status = 'registered',
	                    fixed_hours = 40, day_cutoff = '06:00', standard_hours_per_day = 7.5 WHERE id = $1`, w.eHead)
	aiExec(t, ctx, tx, `SELECT set_config('tappa.admin_actor_source', '', true)`)
	save := func(fixed, standard string) string {
		return `UPDATE employees SET hire_date = '2025-03-03', employment_type = 'full_time', registration_status = 'registered',
		                            fixed_hours = ` + fixed + `, termination_date = NULL, day_cutoff = '06:00',
		                            standard_hours_per_day = ` + standard + `, default_pay_type = 'monthly'
		         WHERE id = $1`
	}
	mlPasses(t, mlExec(t, ctx, tx, w.km, mlActor(w.head), save("40", "7.5"), w.eHead), "the manager's own save that changes no protected field")
	mlRefused(t, mlExec(t, ctx, tx, w.km, mlActor(w.head), save("41", "7.5"), w.eHead),
		mlCodePriv, "", mlOwnCardField, "CONTROL: the same save with the fixed hours changed")
	mlRefused(t, mlExec(t, ctx, tx, w.km, mlActor(w.head), save("40", "6"), w.eHead),
		mlCodePriv, "", mlOwnCardField, "CONTROL: the same save with the standard day changed")
}

// TestOwnCardBelt00132_AnUnlinkedRowAndTheTapPathNeverEnterIt: an unlinked row's INSERT and protected UPDATE
// pass with no marker (the WHENs are false: the seed's, the sandbox's, a worker's rows); and with the belt's
// function replaced by one that refuses everything, a linked row's ACTIVATION -- the product's own statement,
// store.ConsumeInviteAndActivate, run as tappa_app on a consented invitation (so a later change of its SET list
// is measured here, not a copy of it) -- and a move and an address change still pass: they name no protected
// column, so UPDATE OF ... never fires. A DEACTIVATION is not in that list since M17-07: 00137's safety net runs the
// same actor rule on every transition into or out of 'deactivated' (the card's trap on UPDATE OF), so an unmarked
// deactivation of a linked row is refused by it -- measured here; the rest is archivesafetynet_test.go. CONTROL:
// under the same replacement a protected write is refused.
func TestOwnCardBelt00132_AnUnlinkedRowAndTheTapPathNeverEnterIt(t *testing.T) {
	ctx, tx := opTx(t)
	w := mlNewWorld(t, ctx, tx)
	mlPasses(t, mlExec(t, ctx, tx, w.km, mlMark{}, `INSERT INTO employees (tenant_id, location_id, full_name, hire_date, fixed_hours) VALUES ($1, $2, 'U', '2026-01-05', 30)`,
		w.km, w.kmVenue), "an unlinked row born with protected values, no marker")
	mlPasses(t, mlExec(t, ctx, tx, w.km, mlMark{}, `UPDATE employees SET hire_date = '2026-01-05', day_cutoff = '06:00' WHERE id = $1`, w.eOther),
		"an unlinked row's protected fields, no marker")
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		aiExec(t, ctx, sp, `CREATE OR REPLACE FUNCTION public.employees_belt_the_own_card() RETURNS trigger LANGUAGE plpgsql
		                    SECURITY INVOKER SET search_path = pg_catalog, pg_temp AS $$
		                    BEGIN RAISE EXCEPTION 'the belt was entered' USING ERRCODE = 'insufficient_privilege'; END $$`)
		aiExec(t, ctx, sp, `UPDATE employees SET status = 'invited', activated_at = NULL WHERE id = $1`, w.eHead)
		code, binding := opRandHex(t), opRandHex(t)
		aiExec(t, ctx, sp, `INSERT INTO employee_invites (tenant_id, employee_id, code_hash, expires_at, consented_at, consent_binding_hash)
		                    VALUES ($1, $2, $3, now() + interval '7 days', now(), $4)`, w.km, w.eHead, code, binding)
		var activated store.ConsumeInviteAndActivateRow
		mlPasses(t, mlApp(t, ctx, sp, w.km, mlMark{}, func(app pgx.Tx) error {
			var err error
			activated, err = store.New(app).ConsumeInviteAndActivate(ctx, store.ConsumeInviteAndActivateParams{
				TenantID: w.km, CodeHash: code, ConsentBindingHash: binding,
			})
			return err
		}), "the activation tap's statement (store.ConsumeInviteAndActivate) on a linked row, no marker")
		if activated.ID != w.eHead || activated.Status != "active" {
			t.Errorf("PREMISE: the activation returned %+v, want the linked row active", activated)
		}
		for _, c := range []struct{ what, sql string }{
			{"a move", `UPDATE employees SET location_id = location_id, department_id = NULL WHERE id = $1`},
			{"an address", `UPDATE employees SET email = 'm17-49-' || id::text || '@example.test' WHERE id = $1`},
		} {
			mlPasses(t, mlExec(t, ctx, sp, w.km, mlMark{}, c.sql, w.eHead), c.what+" on a linked row, no marker")
		}
		mlRefused(t, mlExec(t, ctx, sp, w.km, mlMark{}, `UPDATE employees SET hire_date = '2026-01-05' WHERE id = $1`, w.eHead),
			mlCodePriv, "", "the belt was entered", "CONTROL: a protected write under the replacement")
		mlRefused(t, mlExec(t, ctx, sp, w.km, mlMark{}, `UPDATE employees SET status = 'deactivated', deactivated_at = COALESCE(deactivated_at, now()) WHERE id = $1`, w.eHead),
			mlCodePriv, "", sfNeedsAnActor, "a deactivation of a linked row, no marker: 00137's check (M17-07), not 00132's")
	})
}

// TestOwnCardBelt00132_ThePayPeriodsAreBeltedForEveryWriter: employee_pay_periods has no link column, so its
// trigger runs on every write: with no marker a period is refused even for an unlinked person (no seed or
// sandbox exemption); a linked manager's own period is refused (INSERT and UPDATE); both markers, an unknown
// source, a disabled actor are refused. CONTROLS: the owner's own period, another manager's write of the linked
// manager's period, the manager's write of another person's, and the 'api' source pass.
func TestOwnCardBelt00132_ThePayPeriodsAreBeltedForEveryWriter(t *testing.T) {
	ctx, tx := opTx(t)
	w := mlNewWorld(t, ctx, tx)
	insert := `INSERT INTO employee_pay_periods (tenant_id, employee_id, pay_type, start_date) VALUES ($1, $2, 'hourly', '2026-01-01')`
	mlRefused(t, mlExec(t, ctx, tx, w.km, mlMark{}, insert, w.km, w.eOther), mlCodePriv, "", "a pay period needs a panel actor or a system source",
		"an unlinked person's period, no marker")
	mlRefused(t, mlExec(t, ctx, tx, w.km, mlActor(w.head), insert, w.km, w.eHead), mlCodePriv, "", mlOwnPayPeriod, "the manager's own period")
	mlRefused(t, mlExec(t, ctx, tx, w.km, mlActor(w.branch), insert, w.km, w.eBranch), mlCodePriv, "", mlOwnPayPeriod, "the branch manager's own period")
	mlRefused(t, mlExec(t, ctx, tx, w.km, mlMark{actor: w.owner.String(), source: "api"}, insert, w.km, w.eOther), mlCodePriv, "",
		"a pay period names both a panel actor and a system source", "both markers")
	mlRefused(t, mlExec(t, ctx, tx, w.km, mlMark{source: "seed"}, insert, w.km, w.eOther), mlCodePriv, "", "a pay period names an unknown system source",
		"an unknown source")
	mlRefused(t, mlExec(t, ctx, tx, w.km, mlActor(w.disabled), insert, w.km, w.eOther), mlCodePriv, "",
		"a pay period needs an active manager login of its own business as the actor", "a disabled actor")
	mlPasses(t, mlExec(t, ctx, tx, w.km, mlActor(w.owner), insert, w.km, w.eOwner), "CONTROL: the owner's own period")
	mlPasses(t, mlExec(t, ctx, tx, w.km, mlActor(w.head2), insert, w.km, w.eHead), "CONTROL: another manager, the linked manager's period")
	mlPasses(t, mlExec(t, ctx, tx, w.km, mlActor(w.head), insert, w.km, w.eOther), "CONTROL: the manager, another person's period")
	mlPasses(t, mlExec(t, ctx, tx, w.km, mlMark{source: "api"}, insert, w.km, w.eHead), "CONTROL: the /v1 runner's source")
	// The UPDATE arm: a period of the manager's own, written by the owner, then edited by the manager.
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		aiExec(t, ctx, sp, `SELECT set_config('tappa.admin_actor_source', 'migration', true)`)
		aiExec(t, ctx, sp, `INSERT INTO employee_pay_periods (tenant_id, employee_id, pay_type, start_date) VALUES ($1, $2, 'hourly', '2026-01-01')`, w.km, w.eHead)
		aiExec(t, ctx, sp, `SELECT set_config('tappa.admin_actor_source', '', true)`)
		for _, s := range []string{
			`UPDATE employee_pay_periods SET pay_type = 'monthly' WHERE employee_id = $1`,
			`UPDATE employee_pay_periods SET end_date = '2026-06-30' WHERE employee_id = $1`,
		} {
			mlRefused(t, mlExec(t, ctx, sp, w.km, mlActor(w.head), s, w.eHead), mlCodePriv, "", mlOwnPayPeriod, "the manager editing their own period: "+s)
			mlPasses(t, mlExec(t, ctx, sp, w.km, mlActor(w.owner), s, w.eHead), "CONTROL: the owner editing it: "+s)
		}
	})
	// The actor is bound to NEW.tenant_id, not to the transaction's context: an owner of ANOTHER business, in
	// that business's context, writing a period of KM's person is refused -- built so the tenant binding alone
	// refuses it (the owner role sees past RLS; the actor is an active owner, of C).
	mlRefused(t, mlPayPeriodFromC(t, ctx, tx, w), mlCodePriv, "", "a pay period needs an active manager login of its own business",
		"the owner role in C's context, C's owner as the actor, KM's person")
	mlPasses(t, mlExec(t, ctx, tx, w.km, mlActor(w.ownerU), `INSERT INTO employee_pay_periods (tenant_id, employee_id, pay_type, start_date) VALUES ($1, $2, 'hourly', '2026-01-01')`,
		w.km, w.eOther), "CONTROL: KM's own owner writes the same period in KM's context")
}

// TestOwnCardBelt00132_AMovedPayPeriodIsBeltedOnBothPersons (T335): a period moved to another person -- an UPDATE
// of employee_id, which only the owner role makes (tappa_app may update pay_type and end_date alone) -- is checked
// against the person it reaches (00132's first read, FOR SHARE OF e) and the person it leaves (the OLD.employee_id
// arm, FOR SHARE OF e again). Refused: the linked manager as the actor moving a period OFF their own row onto an
// unlinked person -- the arm alone can refuse it, since the person it reaches is not theirs (the test above passes
// the same actor writing that person's period) -- and ONTO their own row; the branch manager moving one off theirs.
// CONTROLS: the same manager moving a period between two persons neither of which is theirs, the owner and another
// manager moving the linked manager's period off it. The two reads' FOR SHARE is pinned as the function's text, not
// measured: the rows exist only in this rolled-back transaction (§6), so no second session can contend for their
// lock, row locks are not in pg_locks, and an xmax read here cannot tell FOR SHARE from the foreign key's FOR KEY
// SHARE without pageinspect.
func TestOwnCardBelt00132_AMovedPayPeriodIsBeltedOnBothPersons(t *testing.T) {
	ctx, tx := opTx(t)
	w := mlNewWorld(t, ctx, tx)
	var reads int
	if err := tx.QueryRow(ctx, `SELECT (length(prosrc) - length(replace(prosrc, 'FOR SHARE OF e', ''))) / length('FOR SHARE OF e')
	                              FROM pg_proc WHERE oid = 'public.employee_pay_periods_belt_the_own_card()'::regprocedure`).Scan(&reads); err != nil {
		t.Fatal(err)
	}
	if reads != 2 {
		t.Errorf("the belt reads FOR SHARE OF e %d times, want 2 (the person reached and the person left)", reads)
	}
	// move writes a period of from by the 'migration' source (the belt lets a system source through), then, as the
	// owner role with actor marked, moves it to to; every row is undone with the savepoint.
	move := func(from, to, actor uuid.UUID) error {
		t.Helper()
		var err error
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
			aiExec(t, ctx, sp, `SELECT set_config('app.tenant_id', $1, true), set_config('tappa.admin_actor_source', 'migration', true)`, w.km.String())
			var period uuid.UUID
			if e := sp.QueryRow(ctx, `INSERT INTO employee_pay_periods (tenant_id, employee_id, pay_type, start_date) VALUES ($1, $2, 'hourly', '2026-01-01')
			                          RETURNING id`, w.km, from).Scan(&period); e != nil {
				t.Fatalf("the period: %v", e)
			}
			aiExec(t, ctx, sp, `SELECT set_config('tappa.admin_actor_source', '', true), set_config('tappa.admin_actor', $1, true)`, actor.String())
			err = opTry(t, ctx, sp, `UPDATE employee_pay_periods SET employee_id = $2 WHERE tenant_id = $1 AND id = $3`, w.km, to, period)
		})
		return err
	}
	mlRefused(t, move(w.eHead, w.eOther, w.head), mlCodePriv, "", mlOwnPayPeriod, "the linked manager moving their own period onto an unlinked person")
	mlRefused(t, move(w.eOther, w.eHead, w.head), mlCodePriv, "", mlOwnPayPeriod, "the linked manager moving a period onto their own row")
	mlRefused(t, move(w.eBranch, w.eOther, w.branch), mlCodePriv, "", mlOwnPayPeriod, "the branch manager moving their own period off it")
	mlPasses(t, move(w.eOther, w.eHead2, w.head), "CONTROL: the manager moving a period between two persons, neither theirs")
	mlPasses(t, move(w.eHead, w.eOther, w.owner), "CONTROL: the owner moving the linked manager's period off it")
	mlPasses(t, move(w.eHead, w.eOther, w.head2), "CONTROL: another manager moving the linked manager's period off it")
}

// mlPayPeriodFromC writes a period of KM's unlinked person as the owner role (RLS does not apply) in C's
// context with C's active owner as the actor, in a savepoint that is always rolled back: only the actor's
// binding to the row's business can refuse it.
func mlPayPeriodFromC(t *testing.T, ctx context.Context, tx pgx.Tx, w mlWorld) error {
	t.Helper()
	var err error
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		aiExec(t, ctx, sp, `SELECT set_config('app.tenant_id', $1, true), set_config('tappa.admin_actor', $2, true)`, w.c.String(), w.cOwner.String())
		err = opTry(t, ctx, sp, `INSERT INTO employee_pay_periods (tenant_id, employee_id, pay_type, start_date) VALUES ($1, $2, 'hourly', '2026-01-01')`,
			w.km, w.eOther)
	})
	return err
}

// --------------------------------------------------- 00133: the decisions --

// TestSelfDecisions00133_ThreePathsTwoRolesLinkedAndUnlinked is ADR 0037 §10's T148-1 matrix, by direct
// statement as tappa_app: the three paths (a flagged record's review, a claim's decision, a manual record) ×
// two roles (a head-office manager, an owner) × linked / unlinked, approval and rejection apart. Refused is
// exactly the LINKED MANAGER deciding their own: the review (both outcomes), the claim (the rejection by the
// claim's check; the approval at its manual record, and -- written flagged, so it reaches the decision -- by
// the claim's check), and their own manual record 'ok' ('flag' passes: ADR 0037 §9 question 2 (a)). The
// linked owner passes everywhere; an unlinked manager and an unlinked owner pass everywhere (criterion 3:
// the unlinked login behaves as before M17-49).
func TestSelfDecisions00133_ThreePathsTwoRolesLinkedAndUnlinked(t *testing.T) {
	ctx, tx := opTx(t)
	w := mlNewWorld(t, ctx, tx)
	for _, c := range []struct {
		name            string
		decider, person uuid.UUID
		refused         bool
	}{
		{"a linked manager, their own", w.head, w.eHead, true},
		{"a linked owner, their own", w.owner, w.eOwner, false},
		{"an unlinked manager, their own", w.head2, w.eHead2, false},
		{"an unlinked owner, their own", w.ownerU, w.eOwnerU, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			record := mlFlagged(t, ctx, tx, w, c.person)
			claim, at := mlClaim(t, ctx, tx, w, c.person)
			for _, outcome := range []string{"approved", "rejected"} {
				err := mlExec(t, ctx, tx, w.km, mlMark{}, mlReviewSQL, w.km, record, c.decider, outcome)
				if c.refused {
					mlRefused(t, err, mlCodeCheck, "", mlSelfReview, "the review, "+outcome)
				} else {
					mlPasses(t, err, "the review, "+outcome)
				}
			}
			errReject := mlExec(t, ctx, tx, w.km, mlMark{}, mlRejectSQL, w.km, claim, c.decider)
			errApprove := mlApprove(t, ctx, tx, w, claim, c.person, c.decider, at, "ok")
			errApproveFlagged := mlApprove(t, ctx, tx, w, claim, c.person, c.decider, at, "flag")
			errOK := mlWriteManual(t, ctx, tx, w, mlManual{employee: c.person, by: c.decider, verdict: "ok"})
			errFlag := mlWriteManual(t, ctx, tx, w, mlManual{employee: c.person, by: c.decider, verdict: "flag"})
			if c.refused {
				mlRefused(t, errReject, mlCodeCheck, "", mlSelfClaim, "the claim's rejection")
				mlRefused(t, errApprove, mlCodeCheck, "manual_record_self_ok", "never approved", "the claim's approval (its manual record)")
				mlRefused(t, errApproveFlagged, mlCodeCheck, "", mlSelfClaim, "the claim's approval through a flagged record (the decision)")
				mlRefused(t, errOK, mlCodeCheck, "manual_record_self_ok", "never approved", "their own manual record, ok")
			} else {
				mlPasses(t, errReject, "the claim's rejection")
				mlPasses(t, errApprove, "the claim's approval")
				mlPasses(t, errApproveFlagged, "the claim's approval through a flagged record")
				mlPasses(t, errOK, "their own manual record, ok")
			}
			mlPasses(t, errFlag, "their own manual record, flag")
		})
	}
	// The linked manager on ANOTHER person's records is untouched.
	record := mlFlagged(t, ctx, tx, w, w.eOther)
	claim, at := mlClaim(t, ctx, tx, w, w.eOther)
	mlPasses(t, mlExec(t, ctx, tx, w.km, mlMark{}, mlReviewSQL, w.km, record, w.head, "approved"), "CONTROL: the linked manager reviews another's record")
	mlPasses(t, mlExec(t, ctx, tx, w.km, mlMark{}, mlRejectSQL, w.km, claim, w.head), "CONTROL: the linked manager rejects another's claim")
	mlPasses(t, mlApprove(t, ctx, tx, w, claim, w.eOther, w.head, at, "ok"), "CONTROL: the linked manager approves another's claim")
	mlPasses(t, mlWriteManual(t, ctx, tx, w, mlManual{employee: w.eOther, by: w.head, verdict: "ok"}), "CONTROL: the linked manager's ok record of another")
}

// TestSelfDecisions00133_ABranchManagerWritesManualRecordsFlaggedOnly (M17 addition): a 'locations' writer's
// 'ok' manual record is refused (manual_record_ok_writer), its 'flag' passes; the positive 'ok' rule passes an
// owner and an 'all' manager.
func TestSelfDecisions00133_ABranchManagerWritesManualRecordsFlaggedOnly(t *testing.T) {
	ctx, tx := opTx(t)
	w := mlNewWorld(t, ctx, tx)
	mlRefused(t, mlWriteManual(t, ctx, tx, w, mlManual{employee: w.eOther, by: w.branch, verdict: "ok"}), mlCodeCheck,
		"manual_record_ok_writer", "needs an owner or a manager of the whole business", "a branch manager's ok record")
	mlPasses(t, mlWriteManual(t, ctx, tx, w, mlManual{employee: w.eOther, by: w.branch, verdict: "flag"}), "a branch manager's flag record")
	mlPasses(t, mlWriteManual(t, ctx, tx, w, mlManual{employee: w.eOther, by: w.owner, verdict: "ok"}), "CONTROL: an owner's ok record")
	mlPasses(t, mlWriteManual(t, ctx, tx, w, mlManual{employee: w.eOther, by: w.head2, verdict: "ok"}), "CONTROL: an 'all' manager's ok record")
}

// TestSelfDecisions00133_ABranchManagerDecidesNoManualRecord (M17 addition): on a MANUAL flagged record the
// reviewer must be an ACTIVE owner or an ACTIVE 'all' manager -- a branch manager's approval and rejection are
// refused, and so are a DISABLED 'all' manager's and a reviewer that is no membership of the business
// (fail-closed). CONTROLS: an active owner and an active 'all' manager pass; a TAP record's review by a branch
// manager passes. Since 00134 (M17-50, the card's hand-off (c)) a TAP record's reviewer must be an active
// membership too: a disabled manager's and a non-member's tap review are refused (review_needs_active_reviewer).
func TestSelfDecisions00133_ABranchManagerDecidesNoManualRecord(t *testing.T) {
	ctx, tx := opTx(t)
	w := mlNewWorld(t, ctx, tx)
	manual := mlManualFlagged(t, ctx, tx, w, w.eOther, w.branch)
	tap := mlFlagged(t, ctx, tx, w, w.eOther)
	for _, outcome := range []string{"approved", "rejected"} {
		for _, c := range []struct {
			who string
			id  uuid.UUID
		}{{"a branch manager", w.branch}, {"a disabled 'all' manager", w.disabled}, {"no membership", uuid.New()}} {
			mlRefused(t, mlExec(t, ctx, tx, w.km, mlMark{}, mlReviewSQL, w.km, manual, c.id, outcome), mlCodeCheck,
				"manual_review_needs_head_office", mlManualReviewNeedsHeadOffice, c.who+"'s "+outcome)
		}
		mlPasses(t, mlExec(t, ctx, tx, w.km, mlMark{}, mlReviewSQL, w.km, manual, w.owner, outcome), "CONTROL: an owner's "+outcome)
		mlPasses(t, mlExec(t, ctx, tx, w.km, mlMark{}, mlReviewSQL, w.km, manual, w.head2, outcome), "CONTROL: an active 'all' manager's "+outcome)
		mlPasses(t, mlExec(t, ctx, tx, w.km, mlMark{}, mlReviewSQL, w.km, tap, w.branch, outcome), "CONTROL: a branch manager's "+outcome+" of a tap record")
		for _, c := range []struct {
			who string
			id  uuid.UUID
		}{{"a disabled manager", w.disabled}, {"no membership", uuid.New()}} {
			mlRefused(t, mlExec(t, ctx, tx, w.km, mlMark{}, mlReviewSQL, w.km, tap, c.id, outcome), mlCodeCheck,
				"review_needs_active_reviewer", "the reviewer is not an active manager login", c.who+"'s "+outcome+" of a tap record")
		}
	}
}

// TestSelfDecisions00133_TheWriterMustResolve (the positive 'ok' rule's root): a manual record whose entered_by is
// no ACTIVE login of its own business -- none, another business's owner, a disabled manager, NULL -- is refused,
// 'ok' and 'flag' alike (manual_record_writer). A record naming ANOTHER business's person is left to the composite
// key (23503 on transactions_employee_fk) when its writer resolves, and refused as writerless when it does not.
func TestSelfDecisions00133_TheWriterMustResolve(t *testing.T) {
	ctx, tx := opTx(t)
	w := mlNewWorld(t, ctx, tx)
	foreign := mlEmployee(t, ctx, tx, w.c, w.cVenue)
	err := mlWriteManual(t, ctx, tx, w, mlManual{employee: foreign, by: w.owner, verdict: "ok"})
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != sqlstateForeignKeyViolation || pg.ConstraintName != "transactions_employee_fk" {
		t.Errorf("C's person on KM's record, KM's owner writing: %v, want 23503 on transactions_employee_fk", err)
	}
	mlRefused(t, mlWriteManual(t, ctx, tx, w, mlManual{employee: foreign, by: uuid.New(), verdict: "ok"}), mlCodeCheck,
		"manual_record_writer", "names an active manager login", "C's person on KM's record, no writer")
	for _, c := range []struct {
		what string
		by   uuid.UUID
	}{{"no login", uuid.New()}, {"another business's owner", w.cOwner}, {"a disabled manager", w.disabled}, {"NULL", uuid.Nil}} {
		for _, verdict := range []string{"ok", "flag"} {
			mlRefused(t, mlWriteManual(t, ctx, tx, w, mlManual{employee: w.eOther, by: c.by, verdict: verdict}), mlCodeCheck,
				"manual_record_writer", "names an active manager login of its own business as its writer", c.what+", "+verdict)
		}
	}
}

// TestSelfDecisions00133_HoldingManualRecords (open topic 16 -> (a), the user's decision 2026-12-09, and its
// derivation): at a partner's venue (KF's, site_tenant_id set)
//   - the linked head-office manager's OWN record is refused, 'ok' and 'flag' (manual_record_self_site);
//   - the same manager's record of another person is written 'ok'; their own record at home is written 'flag';
//   - the linked OWNER's own record is written 'ok' (the rule is the head-office manager's alone);
//   - a 'flag' record is refused whoever writes it, the owner too (manual_record_site_pending);
//   - a branch manager's record is refused, 'flag' too (manual_record_branch_site).
func TestSelfDecisions00133_HoldingManualRecords(t *testing.T) {
	ctx, tx := opTx(t)
	w := mlNewWorld(t, ctx, tx)
	for _, verdict := range []string{"ok", "flag"} {
		mlRefused(t, mlWriteManual(t, ctx, tx, w, mlManual{employee: w.eHead, by: w.head, verdict: verdict, site: true}), mlCodeCheck,
			"manual_record_self_site", "cannot write their own manual record at a partner's venue", "the linked manager's own record at KF's venue, "+verdict)
		mlRefused(t, mlWriteManual(t, ctx, tx, w, mlManual{employee: w.eOther, by: w.branch, verdict: verdict, site: true}), mlCodeCheck,
			"manual_record_branch_site", "a branch manager writes no manual record at a partner's venue", "a branch manager's record at KF's venue, "+verdict)
	}
	mlPasses(t, mlWriteManual(t, ctx, tx, w, mlManual{employee: w.eOther, by: w.head, verdict: "ok", site: true}),
		"the linked manager's record of another person at KF's venue, ok")
	mlPasses(t, mlWriteManual(t, ctx, tx, w, mlManual{employee: w.eHead, by: w.head, verdict: "flag"}), "the linked manager's own record at home, flag")
	mlPasses(t, mlWriteManual(t, ctx, tx, w, mlManual{employee: w.eOwner, by: w.owner, verdict: "ok", site: true}),
		"the linked owner's own record at KF's venue, ok")
	for _, by := range []struct {
		who string
		id  uuid.UUID
	}{{"the owner", w.owner}, {"an 'all' manager", w.head2}} {
		mlRefused(t, mlWriteManual(t, ctx, tx, w, mlManual{employee: w.eOther, by: by.id, verdict: "flag", site: true}), mlCodeCheck,
			"manual_record_site_pending", "never written pending", by.who+"'s flag record at KF's venue")
	}
}

// TestSelfDecisions00133_ATapNeverEntersTheManualFunction: the trigger's WHEN (channel = 'manual') is in its
// definition, and with the function replaced by one that refuses everything an nfc, a qr and a qr_live row
// (no writer: the manual rule would refuse them) are still written. CONTROL: under the same replacement a
// manual row is refused.
func TestSelfDecisions00133_ATapNeverEntersTheManualFunction(t *testing.T) {
	ctx, tx := opTx(t)
	w := mlNewWorld(t, ctx, tx)
	var def string
	if err := tx.QueryRow(ctx, `SELECT pg_get_triggerdef(oid) FROM pg_trigger WHERE tgname = 'transactions_manual_names_its_writer'`).Scan(&def); err != nil {
		t.Fatal(err)
	}
	if def != "CREATE TRIGGER transactions_manual_names_its_writer BEFORE INSERT ON public.transactions FOR EACH ROW WHEN ((new.channel = 'manual'::text)) EXECUTE FUNCTION tappa_check_manual_transaction()" {
		t.Errorf("the trigger is %q", def)
	}
	tag := holdingNewTag(t, ctx, tx, w.km, &w.kmVenue, "active", 1)
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		aiExec(t, ctx, sp, `CREATE OR REPLACE FUNCTION public.tappa_check_manual_transaction() RETURNS trigger LANGUAGE plpgsql
		                    SECURITY INVOKER SET search_path = pg_catalog, pg_temp AS $$
		                    BEGIN RAISE EXCEPTION 'the manual function was entered' USING ERRCODE = 'check_violation'; END $$`)
		for _, c := range mlTaps(w, w.eHead, tag) {
			mlPasses(t, mlExec(t, ctx, sp, w.km, mlMark{}, c.sql, c.args...), "a "+c.channel+" row with no writer")
		}
		mlRefused(t, mlWriteManual(t, ctx, sp, w, mlManual{employee: w.eOther, by: w.owner, verdict: "ok"}), mlCodeCheck, "",
			"the manual function was entered", "CONTROL: a manual row under the replacement")
	})
}

// mlTap is one tap row's INSERT and its arguments.
type mlTap struct {
	channel, sql string
	args         []any
}

// mlTaps are an nfc, a qr and a qr_live row of person at KM's venue, 'flag', with NO writer (entered_by NULL:
// the manual rule would refuse them); tag is an active KM plaque.
func mlTaps(w mlWorld, person uuid.UUID, tag string) []mlTap {
	return []mlTap{
		{"nfc", `INSERT INTO transactions (tenant_id, employee_id, location_id, tag_uid, occurred_at, verdict, channel, type, sun_valid, ctr)
		         VALUES ($1, $2, $3, $4, now(), 'flag', 'nfc', 'in', true, 2)`, []any{w.km, person, w.kmVenue, tag}},
		{"qr", `INSERT INTO transactions (tenant_id, employee_id, location_id, tag_uid, occurred_at, verdict, channel, type)
		        VALUES ($1, $2, $3, $4, now(), 'flag', 'qr', 'in')`, []any{w.km, person, w.kmVenue, tag}},
		{"qr_live", `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type)
		             VALUES ($1, $2, $3, now(), 'flag', 'qr_live', 'in')`, []any{w.km, person, w.kmVenue}},
	}
}

// TestSelfDecisions00133_WithoutItsWhenATapIsStillWritten (§4.6, a record is never lost): the manual function
// SKIPS a row that is not manual, it does not raise. With the trigger re-made WITHOUT its WHEN -- every INSERT
// into transactions now enters the function -- an nfc, a qr and a qr_live row with no writer are still written.
// CONTROL: a manual row with no writer is still refused (manual_record_writer). MUTANT: the body with the guard
// that RAISED on a non-manual channel (the first round's) refuses the tap row, so this test would turn red.
func TestSelfDecisions00133_WithoutItsWhenATapIsStillWritten(t *testing.T) {
	ctx, tx := opTx(t)
	lockForDowns(t, ctx, tx, []string{"transactions"})
	w := mlNewWorld(t, ctx, tx)
	tag := holdingNewTag(t, ctx, tx, w.km, &w.kmVenue, "active", 1)
	manualFn := mlFunction(t, mlDecisionFile, "tappa_check_manual_transaction")
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		aiExec(t, ctx, sp, `DROP TRIGGER transactions_manual_names_its_writer ON public.transactions`)
		aiExec(t, ctx, sp, `CREATE TRIGGER transactions_manual_names_its_writer BEFORE INSERT ON public.transactions
		                    FOR EACH ROW EXECUTE FUNCTION public.tappa_check_manual_transaction()`)
		for _, c := range mlTaps(w, w.eHead, tag) {
			mlPasses(t, mlExec(t, ctx, sp, w.km, mlMark{}, c.sql, c.args...), "a "+c.channel+" row with no writer, the trigger without its WHEN")
		}
		mlRefused(t, mlWriteManual(t, ctx, sp, w, mlManual{employee: w.eOther, by: uuid.New(), verdict: "flag"}), mlCodeCheck,
			"manual_record_writer", "names an active manager login", "CONTROL: a manual row with no writer, the trigger without its WHEN")
		aiSavepoint(t, ctx, sp, func(mut pgx.Tx) {
			aiExec(t, ctx, mut, mlMutate(t, manualFn, `    IF NEW.channel IS DISTINCT FROM 'manual' THEN
        RETURN NEW;
    END IF;`, `    IF NEW.channel IS DISTINCT FROM 'manual' THEN
        RAISE EXCEPTION 'tappa_check_manual_transaction: bound to a channel it is not for'
            USING ERRCODE = 'object_not_in_prerequisite_state';
    END IF;`))
			nfc := mlTaps(w, w.eHead, tag)[0]
			if err := mlExec(t, ctx, mut, w.km, mlMark{}, nfc.sql, nfc.args...); err == nil {
				t.Error("MUTANT: under the body that raises on a non-manual channel the nfc row was still written -- the probe does not bite")
			}
		})
	})
}

// ------------------------------------------------------------- the mutations --

// mlFunction is one CREATE [OR REPLACE] FUNCTION statement of file's Up, as the file holds it.
func mlFunction(t *testing.T, file, name string) string {
	t.Helper()
	up, _ := opMigrationSections(t, file)
	start := -1
	for _, head := range []string{"CREATE FUNCTION public." + name + "()", "CREATE OR REPLACE FUNCTION public." + name + "()"} {
		if i := strings.Index(up, head); i >= 0 {
			start = i
		}
	}
	if start < 0 {
		t.Fatalf("PREMISE: %s has no function %s", file, name)
	}
	end := strings.Index(up[start:], "$$;")
	if end < 0 {
		t.Fatalf("PREMISE: %s has no end", name)
	}
	fn := up[start : start+end+len("$$;")]
	return strings.Replace(fn, "CREATE FUNCTION", "CREATE OR REPLACE FUNCTION", 1)
}

// mlMutate replaces old with new in fn, exactly once.
func mlMutate(t *testing.T, fn, old, new string) string {
	t.Helper()
	if strings.Count(fn, old) != 1 {
		t.Fatalf("PREMISE: the mutation's text occurs %d times, want once: %q", strings.Count(fn, old), old)
	}
	return strings.Replace(fn, old, new, 1)
}

// TestSelfDecisions00133_EveryArmHasAProbeThatBites is the mutation set, run in the test: each mutant -- an arm
// or a condition of the five functions taken out, the belt's actor bound to the transaction's context instead of
// the row's business -- is applied in a savepoint (CREATE OR REPLACE: no table lock), and the probe its test
// above refuses is answered differently under it: it passes, or it is refused by ANOTHER arm (the card's named
// mutations -- the holding arm, the holding 'flag' arm -- where a later arm would refuse the same row: each
// refusal is pinned to its arm by name, so the test above turns red).
func TestSelfDecisions00133_EveryArmHasAProbeThatBites(t *testing.T) {
	ctx, tx := opTx(t)
	w := mlNewWorld(t, ctx, tx)
	manualFn := mlFunction(t, mlDecisionFile, "tappa_check_manual_transaction")
	// Since M17-50 the two decision functions' live bodies are 00134's (00133's clauses kept word for word):
	// the mutants are cut from the live text.
	reviewFn := mlFunction(t, feFile, "tappa_check_transaction_review")
	claimFn := mlFunction(t, feFile, "tappa_check_punch_claim_decision")
	beltFn := mlFunction(t, mlBeltFile, "employees_belt_the_own_card")
	payFn := mlFunction(t, mlBeltFile, "employee_pay_periods_belt_the_own_card")
	record := mlFlagged(t, ctx, tx, w, w.eHead)
	claim, _ := mlClaim(t, ctx, tx, w, w.eHead)
	manualRecord := mlManualFlagged(t, ctx, tx, w, w.eOther, w.branch)
	constraintOf := func(err error) string {
		var pg *pgconn.PgError
		if errors.As(err, &pg) {
			return pg.Code + "/" + pg.ConstraintName + "/" + pg.Message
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
		before string // the probe's answer at HEAD (a fragment)
	}{
		{"the manual writer arm cut",
			mlMutate(t, manualFn, `    IF v_role IS NULL THEN`, `    IF false THEN`),
			func(sp pgx.Tx) error {
				return mlWriteManual(t, ctx, sp, w, mlManual{employee: w.eOther, by: uuid.New(), verdict: "flag"})
			},
			"manual_record_writer"},
		{"the holding arm (self at a partner's venue) cut",
			mlMutate(t, manualFn, `    IF v_self AND NEW.site_tenant_id IS NOT NULL THEN`, `    IF false THEN`),
			func(sp pgx.Tx) error {
				return mlWriteManual(t, ctx, sp, w, mlManual{employee: w.eHead, by: w.head, verdict: "flag", site: true})
			},
			"manual_record_self_site"},
		{"the branch-at-a-partner's-venue arm cut",
			mlMutate(t, manualFn, `    IF v_mode = 'locations' AND NEW.site_tenant_id IS NOT NULL THEN`, `    IF false THEN`),
			func(sp pgx.Tx) error {
				return mlWriteManual(t, ctx, sp, w, mlManual{employee: w.eOther, by: w.branch, verdict: "flag", site: true})
			},
			"manual_record_branch_site"},
		{"the holding flag arm cut",
			mlMutate(t, manualFn, `    IF NEW.site_tenant_id IS NOT NULL AND NEW.verdict = 'flag' THEN`, `    IF false THEN`),
			func(sp pgx.Tx) error {
				return mlWriteManual(t, ctx, sp, w, mlManual{employee: w.eOther, by: w.owner, verdict: "flag", site: true})
			},
			"manual_record_site_pending"},
		{"the positive ok arm cut",
			mlMutate(t, manualFn, `    IF NEW.verdict = 'ok' AND NOT (v_role = 'owner' OR v_mode = 'all') THEN`, `    IF false THEN`),
			func(sp pgx.Tx) error {
				return mlWriteManual(t, ctx, sp, w, mlManual{employee: w.eOther, by: w.branch, verdict: "ok"})
			},
			"manual_record_ok_writer"},
		{"the self ok arm cut",
			mlMutate(t, manualFn, `    IF v_self AND NEW.verdict = 'ok' THEN`, `    IF false THEN`),
			func(sp pgx.Tx) error {
				return mlWriteManual(t, ctx, sp, w, mlManual{employee: w.eHead, by: w.head, verdict: "ok"})
			},
			"manual_record_self_ok"},
		{"the review's link clause cut",
			mlMutate(t, reviewFn, `    IF v_link = NEW.reviewer_id AND v_role IS DISTINCT FROM 'owner' THEN`, `    IF false THEN`),
			func(sp pgx.Tx) error {
				return mlExec(t, ctx, sp, w.km, mlMark{}, mlReviewSQL, w.km, record, w.head, "rejected")
			},
			"linked to the reviewed employee"},
		{"the review's manual-record clause cut",
			mlMutate(t, reviewFn, `    IF v_channel = 'manual'
       AND NOT coalesce(v_role IS NOT NULL AND v_status = 'active' AND (v_role = 'owner' OR v_mode = 'all'), false) THEN`, `    IF false THEN`),
			func(sp pgx.Tx) error {
				return mlExec(t, ctx, sp, w.km, mlMark{}, mlReviewSQL, w.km, manualRecord, w.branch, "approved")
			},
			"manual_review_needs_head_office"},
		{"the review's manual-record clause without the active-reviewer condition",
			mlMutate(t, reviewFn, `v_role IS NOT NULL AND v_status = 'active' AND (v_role = 'owner' OR v_mode = 'all')`, `v_role IS NOT NULL AND (v_role = 'owner' OR v_mode = 'all')`),
			func(sp pgx.Tx) error {
				return mlExec(t, ctx, sp, w.km, mlMark{}, mlReviewSQL, w.km, manualRecord, w.disabled, "approved")
			},
			"manual_review_needs_head_office"},
		{"the claim's link clause cut",
			mlMutate(t, claimFn, `    IF v_link = NEW.decided_by AND v_role IS DISTINCT FROM 'owner' THEN`, `    IF false THEN`),
			func(sp pgx.Tx) error { return mlExec(t, ctx, sp, w.km, mlMark{}, mlRejectSQL, w.km, claim, w.head) },
			"their login is linked"},
		{"the belt's OLD arm cut",
			mlMutate(t, beltFn, `(v_actor = NEW.admin_user_id OR (TG_OP = 'UPDATE' AND v_actor = OLD.admin_user_id))`, `(v_actor = NEW.admin_user_id)`),
			func(sp pgx.Tx) error {
				return mlExec(t, ctx, sp, w.km, mlActor(w.head), `UPDATE employees SET admin_user_id = NULL, fixed_hours = 40 WHERE id = $1`, w.eHead)
			},
			mlOwnCardField},
		{"the belt's actor bound to the context instead of the row's business",
			mlMutate(t, beltFn, `       AND a.tenant_id = NEW.tenant_id
       AND a.status = 'active';`, `       AND a.tenant_id = NULLIF(pg_catalog.current_setting('app.tenant_id', true), '')::uuid
       AND a.status = 'active';`),
			func(sp pgx.Tx) error {
				aiExec(t, ctx, sp, `SELECT set_config('app.tenant_id', $1, true), set_config('tappa.admin_actor', $2, true)`, w.c.String(), w.cOwner.String())
				err := opTry(t, ctx, sp, `UPDATE employees SET hire_date = '2026-01-05' WHERE id = $1`, w.eHead)
				aiExec(t, ctx, sp, `SELECT set_config('app.tenant_id', '', true), set_config('tappa.admin_actor', '', true)`)
				return err
			},
			"needs an active manager login of its own business"},
		{"the belt's no-marker arm cut",
			mlMutate(t, beltFn, `    IF v_actor IS NULL AND v_source IS NULL THEN
        RAISE EXCEPTION 'a protected card field of a linked employee row needs a panel actor or a system source, and neither is set'
            USING ERRCODE = 'insufficient_privilege';
    END IF;`, `    IF v_actor IS NULL AND v_source IS NULL THEN
        RETURN NEW;
    END IF;`),
			func(sp pgx.Tx) error {
				return mlExec(t, ctx, sp, w.km, mlMark{}, `UPDATE employees SET hire_date = '2026-01-05' WHERE id = $1`, w.eHead)
			},
			"neither is set"},
		{"the belt's 'really changed' check without the standard day (a standard-day-only change returns early)",
			mlMutate(t, beltFn, `           AND NEW.standard_hours_per_day IS NOT DISTINCT FROM OLD.standard_hours_per_day
`, ``),
			func(sp pgx.Tx) error {
				return mlExec(t, ctx, sp, w.km, mlActor(w.head), `UPDATE employees SET standard_hours_per_day = 7.5 WHERE id = $1`, w.eHead)
			},
			mlOwnCardField},
		{"the belt's 'really changed' shortcut taken out (every listed write counts)",
			mlMutate(t, beltFn, `           AND NEW.day_cutoff IS NOT DISTINCT FROM OLD.day_cutoff THEN
            RETURN NEW;`, `           AND NEW.day_cutoff IS NOT DISTINCT FROM OLD.day_cutoff AND false THEN
            RETURN NEW;`),
			func(sp pgx.Tx) error {
				return mlExec(t, ctx, sp, w.km, mlActor(w.head), `UPDATE employees SET fixed_hours = fixed_hours, default_pay_type = 'daily' WHERE id = $1`, w.eHead)
			},
			"passed"},
		{"the pay periods' self arm cut",
			mlMutate(t, payFn, `    IF v_role <> 'owner' AND v_link = v_actor THEN
        RAISE EXCEPTION 'a manager cannot change the pay periods of their own employee row'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
    -- A row moved`, `    -- A row moved`),
			func(sp pgx.Tx) error {
				return mlExec(t, ctx, sp, w.km, mlActor(w.head), `INSERT INTO employee_pay_periods (tenant_id, employee_id, pay_type, start_date) VALUES ($1, $2, 'hourly', '2026-01-01')`,
					w.km, w.eHead)
			},
			mlOwnPayPeriod},
		{"the pay periods' actor bound to the context instead of the row's business",
			mlMutate(t, payFn, `ON a.id = v_actor AND a.tenant_id = NEW.tenant_id AND a.status = 'active'`,
				`ON a.id = v_actor AND a.tenant_id = NULLIF(pg_catalog.current_setting('app.tenant_id', true), '')::uuid AND a.status = 'active'`),
			func(sp pgx.Tx) error { return mlPayPeriodFromC(t, ctx, sp, w) },
			"a pay period needs an active manager login of its own business"},
	} {
		t.Run(m.what, func(t *testing.T) {
			var before string
			aiSavepoint(t, ctx, tx, func(sp pgx.Tx) { before = constraintOf(m.probe(sp)) })
			if !strings.Contains(before, m.before) {
				t.Fatalf("PREMISE: at HEAD the probe answers %q, want %q", before, m.before)
			}
			aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
				aiExec(t, ctx, sp, m.mutant)
				if after := constraintOf(m.probe(sp)); after == before {
					t.Fatalf("under the mutant the probe answers as at HEAD (%q): the test above it would not turn red", after)
				}
			})
		})
	}
}

// ------------------------------------------------------------- Up / Down --

// mlDownTables are the tables 00129-00133's Downs lock (their LOCK lists and their DROPs' keys), taken first.
var mlDownTables = []string{"admin_users", "employee_pay_periods", "employees", "tenants", "transaction_voids", "transactions"}

// mlCatalogue is what 00129-00133 make, as text: the column, the key, the five functions (owner, ACL, body
// md5), the triggers on the four tables they bind, and tappa_app's reach on the column.
func mlCatalogue(t *testing.T, ctx context.Context, q opQuerier) string {
	t.Helper()
	var b strings.Builder
	for _, sql := range []string{
		`SELECT coalesce(string_agg(a.attname || ' ' || format_type(a.atttypid, a.atttypmod), ','), '-') FROM pg_attribute a
		  WHERE a.attrelid = 'public.employees'::regclass AND a.attname = 'admin_user_id' AND NOT a.attisdropped`,
		`SELECT coalesce(string_agg(conname || ' ' || pg_get_constraintdef(oid) || ' ' || convalidated, ','), '-') FROM pg_constraint
		  WHERE conrelid = 'public.employees'::regclass AND conname = 'employees_admin_user_fk'`,
		`SELECT coalesce(string_agg(p.oid::regprocedure::text || ' ' || pg_get_userbyid(p.proowner) || ' ' || p.prosecdef || ' ' ||
		                            coalesce(p.proacl::text, '-') || ' ' || md5(p.prosrc), E'\n' ORDER BY p.oid::regprocedure::text), '')
		   FROM pg_proc p WHERE p.pronamespace = 'public'::regnamespace
		    AND p.proname IN ('employees_record_the_manager_link', 'employees_belt_the_own_card', 'employee_pay_periods_belt_the_own_card',
		                      'employees_the_link_needs_an_owner',
		                      'tappa_check_manual_transaction', 'tappa_check_transaction_review', 'tappa_check_punch_claim_decision')`,
		`SELECT coalesce(string_agg(pg_get_triggerdef(oid), E'\n' ORDER BY tgname), '') FROM pg_trigger
		  WHERE NOT tgisinternal AND tgrelid IN ('public.employees'::regclass, 'public.employee_pay_periods'::regclass,
		                                         'public.transactions'::regclass, 'public.transaction_reviews'::regclass,
		                                         'public.punch_claim_decisions'::regclass)`,
	} {
		var s string
		if err := q.QueryRow(ctx, sql).Scan(&s); err != nil {
			t.Fatalf("read the catalogue: %v", err)
		}
		b.WriteString(s + "\n--\n")
	}
	return b.String()
}

// TestManagerLink_UpsRefuseASecondRunAndDownsRefuseUnderALink: at HEAD, 00129's, 00132's and 00133's Ups refuse
// a second run (55000, their own sentence, nothing changed); 00130's VALIDATE and 00131's CONCURRENTLY build are
// idempotent by design (a valid key validates again, a leftover index is dropped first). With an employee row
// linked, 00133's, 00132's and 00129's Downs refuse (55000 naming themselves) and change nothing.
func TestManagerLink_UpsRefuseASecondRunAndDownsRefuseUnderALink(t *testing.T) {
	ctx, tx := opTx(t)
	lockForDowns(t, ctx, tx, mlDownTables)
	w := mlNewWorld(t, ctx, tx)
	head := mlCatalogue(t, ctx, tx)
	for _, f := range []struct{ file, msg string }{
		{mlLinkFile, "migration 00129 (M17-49) adds employees.admin_user_id, and it is already there"},
		{mlBeltFile, "migration 00132 (M17-49) creates the link's trail and the self-card belt"},
		{mlDecisionFile, "migration 00133 (M17-49) creates tappa_check_manual_transaction"},
		{mlOwnerArmFile, "migration 00135 (M17-51) creates the manager link's owner arm, and it is already there"},
	} {
		up, _ := opMigrationSections(t, f.file)
		err := holdingNestedRun(t, ctx, tx, up)
		if code, msg := opCode(err); code != sqlstatePrerequisiteState || !strings.Contains(msg, f.msg) {
			t.Errorf("%s's Up a second time: %v, want 55000 %q", f.file, err, f.msg)
		}
	}
	up130, _ := opMigrationSections(t, mlValidateFile)
	if err := holdingNestedRun(t, ctx, tx, up130); err != nil {
		t.Errorf("00130's Up a second time: %v, want the no-op VALIDATE", err)
	}
	if got := mlTrail(t, ctx, tx, w.eHead); len(got) != 1 {
		t.Fatalf("PREMISE: eHead is linked (%d trail rows)", len(got))
	}
	for _, f := range []struct{ file, msg string }{
		{mlDecisionFile, "migration 00133 Down: an employee row is linked to a manager login"},
		{mlBeltFile, "migration 00132 Down: an employee row is linked to a manager login"},
		{mlLinkFile, "migration 00129 Down: an employee row is linked to a manager login"},
	} {
		_, down := opMigrationSections(t, f.file)
		err := holdingNestedRun(t, ctx, tx, down)
		if code, msg := opCode(err); code != sqlstatePrerequisiteState || !strings.Contains(msg, f.msg) {
			t.Errorf("%s's Down under a link: %v, want 55000 %q", f.file, err, f.msg)
		}
	}
	if after := mlCatalogue(t, ctx, tx); after != head {
		t.Errorf("the refusals changed the catalogue:\n%s\nwant\n%s", after, head)
	}
}

// TestManagerLink_TheDownsWalkBackAndTheUpsComeBack: with no link (the world's links set aside in the
// transaction), 00133's Down gives 00005's and 00068's checks back word for word (their bodies are the files'
// own) and drops the manual check; 00132's drops the trail and the belt; 00131's index goes (its CONCURRENTLY
// statements cannot run in a transaction: the plain DROP / CREATE stand in for them); 00130's puts the key back
// NOT VALID; 00129's drops the column. Every Up then gives HEAD's catalogue back byte for byte. On the way,
// 00129's Up refuses a product role that reaches the column (its grant check) and 00132's a standing role default
// of the actor marker (00126's guard, again).
func TestManagerLink_TheDownsWalkBackAndTheUpsComeBack(t *testing.T) {
	ctx, tx := opTx(t)
	lockForDowns(t, ctx, tx, mlDownTables)
	head := mlCatalogue(t, ctx, tx)
	// Q13-S4's 00187 redefines 00132's belt body (and 00137's net): its Down first, its Up last.
	up187, d187 := opMigrationSections(t, erFile)
	opRunSection(t, ctx, tx, d187, "00187 Down")
	// M17-29's 00147 redefines 00134's review body: its Down first (its voids set aside), its Up last.
	aiExec(t, ctx, tx, voidSetAsideSQL)
	up147, d147 := opMigrationSections(t, voidFile)
	opRunSection(t, ctx, tx, d147, "00147 Down")
	// M17-51's 00135 sits on the column (its trigger is UPDATE OF admin_user_id): its Down first, its Up last.
	_, d135 := opMigrationSections(t, mlOwnerArmFile)
	opRunSection(t, ctx, tx, d135, "00135 Down")
	// Links other packages' tests committed, set aside inside the transaction (rolled back with it).
	aiExec(t, ctx, tx, managerLinkSetAsideSQL)
	_, d134 := opMigrationSections(t, feFile)
	_, d133 := opMigrationSections(t, mlDecisionFile)
	_, d132 := opMigrationSections(t, mlBeltFile)
	_, d130 := opMigrationSections(t, mlValidateFile)
	_, d129 := opMigrationSections(t, mlLinkFile)
	// M17-50's 00134 sits on 00133's two decision bodies: its Down first (TestFourEyes00134_TheDownGivesBack00133sBodies
	// pins what it gives back), its Up last.
	opRunSection(t, ctx, tx, d134, "00134 Down")
	opRunSection(t, ctx, tx, d133, "00133 Down")
	body := func(fn string) string {
		var s string
		if err := tx.QueryRow(ctx, `SELECT prosrc FROM pg_proc WHERE oid = to_regprocedure($1)`, fn).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	fileBody := func(file, fn string) string {
		up, _ := opMigrationSections(t, file)
		m := regexp.MustCompile(`(?s)CREATE FUNCTION (?:public\.)?` + fn + `\(\).*?AS \$\$(.*?)\$\$;`).FindStringSubmatch(up)
		if m == nil {
			t.Fatalf("PREMISE: %s defines no %s", file, fn)
		}
		return m[1]
	}
	if body("public.tappa_check_transaction_review()") != fileBody("00005_create_transactions_audit_reviews.sql", "tappa_check_transaction_review") {
		t.Error("after 00133's Down tappa_check_transaction_review is not 00005's body")
	}
	if body("public.tappa_check_punch_claim_decision()") != fileBody(pc00068File, "tappa_check_punch_claim_decision") {
		t.Error("after 00133's Down tappa_check_punch_claim_decision is not 00068's body")
	}
	if opInt(t, ctx, tx, `SELECT count(*) FROM pg_proc WHERE proname = 'tappa_check_manual_transaction'`) != 0 {
		t.Error("after 00133's Down the manual check is still there")
	}
	opRunSection(t, ctx, tx, d132, "00132 Down")
	aiExec(t, ctx, tx, `DROP INDEX public.employees_tenant_admin_user_idx`) // 00131's Down, in a transaction
	opRunSection(t, ctx, tx, d130, "00130 Down")
	opRunSection(t, ctx, tx, d129, "00129 Down")
	if got := mlCatalogue(t, ctx, tx); !strings.HasPrefix(got, "-\n--\n-\n--\n") || strings.Contains(got, "employees_belt_the_own_card") ||
		strings.Contains(got, "manual_names_its_writer") {
		t.Errorf("at 00128 the catalogue still carries 00129-00133:\n%s", got)
	}

	up129, _ := opMigrationSections(t, mlLinkFile)
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		aiExec(t, ctx, sp, `GRANT SELECT ON public.employees TO tappa_feedwriter`)
		err := holdingNestedRun(t, ctx, sp, up129)
		if code, msg := opCode(err); code != sqlstatePrerequisiteState || !strings.Contains(msg, "migration 00129 (M17-49): tappa_app must read") {
			t.Errorf("00129's Up beside the feed writer's table-wide SELECT: %v, want its 55000", err)
		}
	})
	opRunSection(t, ctx, tx, up129, "00129 Up")
	up130, _ := opMigrationSections(t, mlValidateFile)
	opRunSection(t, ctx, tx, up130, "00130 Up")
	aiExec(t, ctx, tx, `CREATE INDEX employees_tenant_admin_user_idx ON public.employees (tenant_id, admin_user_id) WHERE admin_user_id IS NOT NULL`)
	up132, _ := opMigrationSections(t, mlBeltFile)
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		aiExec(t, ctx, sp, `ALTER ROLE tappa_app SET tappa.admin_actor = '00000000-0000-0000-0000-000000000001'`)
		err := holdingNestedRun(t, ctx, sp, up132)
		if code, msg := opCode(err); code != sqlstatePrerequisiteState || !strings.Contains(msg, "migration 00132 (M17-49): a role or database default") {
			t.Errorf("00132's Up beside a standing actor: %v, want its 55000", err)
		}
	})
	opRunSection(t, ctx, tx, up132, "00132 Up")
	up133, _ := opMigrationSections(t, mlDecisionFile)
	opRunSection(t, ctx, tx, up133, "00133 Up")
	up134, _ := opMigrationSections(t, feFile)
	opRunSection(t, ctx, tx, up134, "00134 Up")
	up135, _ := opMigrationSections(t, mlOwnerArmFile)
	opRunSection(t, ctx, tx, up135, "00135 Up")
	opRunSection(t, ctx, tx, up147, "00147 Up")
	opRunSection(t, ctx, tx, up187, "00187 Up")
	if got := mlCatalogue(t, ctx, tx); got != head {
		t.Errorf("after the Downs and the Ups the catalogue is\n%s\nwant HEAD's\n%s", got, head)
	}
}

// managerLinkSetAsideSQL unlinks every linked employee row -- a walk's set-aside, inside its rolled-back
// transaction (00129, 00132 and 00133's Downs refuse while a link exists, and the card's domain tests commit
// links). The trail's trigger writes a row per unlink, rolled back with the rest.
//
// Since 00135 (M17-51) an unlink needs an owner actor; the set-aside is the arm's named maintenance path instead
// (deploy/README.md, "M17-51"): the one trigger disabled for the write and enabled again -- when it is there (a walk
// below 00135 has dropped it).
const managerLinkSetAsideSQL = `DO $set_aside$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_catalog.pg_trigger WHERE tgrelid = 'public.employees'::pg_catalog.regclass
                AND tgname = 'employees_the_link_needs_an_owner') THEN
        ALTER TABLE public.employees DISABLE TRIGGER employees_the_link_needs_an_owner;
        UPDATE public.employees SET admin_user_id = NULL WHERE admin_user_id IS NOT NULL;
        ALTER TABLE public.employees ENABLE TRIGGER employees_the_link_needs_an_owner;
    ELSE
        UPDATE public.employees SET admin_user_id = NULL WHERE admin_user_id IS NOT NULL;
    END IF;
END
$set_aside$`

// --------------------------------------------- other tests' manual fixtures --

// bdWriter commits an active owner of w's business -- the writer a manual fixture row names: since 00133
// (M17-49) a manual record's entered_by is an active login of its own business or the row is refused
// (manual_record_writer). Before it any uuid passed ("entered_by is not a key").
func bdWriter(t *testing.T, d *DB, w bdWorld) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if err := m11Exec(t, d, w.tenant, `INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role)
	                                    VALUES ($1, $2, 'm17-49 writer', $3, $4, 'owner')`,
		id, w.tenant, "m1749-"+id.String()+"@example.test", opFakeDigest("w")); err != nil {
		t.Fatalf("a manual record's writer: %v", err)
	}
	return id
}

// holdingManualWriter is the writer a holding fixture's manual row names (00133: an active login of the
// row's own business): the business's DEDICATED fixture writer -- an active owner named holdingWriterName,
// written by the owner (q is the test's owner transaction) on first use.
//
// 🔴 NEVER "the oldest owner" (M17-50 fix round 1): two owners born in one transaction share created_at, so
// that pick was the uuid order -- and when it fell on the owner a test then REVIEWS the row with, 00134's
// four eyes (manual_review_four_eyes) refused the review (TestFeed_FlagApprovalManualPractice, 4 of 12
// runs). The dedicated writer is never anybody's reviewer: no test reviews as it.
func holdingManualWriter(t *testing.T, ctx context.Context, q opQuerier, tenant uuid.UUID) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	err := q.QueryRow(ctx, `SELECT id FROM admin_users WHERE tenant_id = $1 AND full_name = $2 AND role = 'owner' AND status = 'active'`,
		tenant, holdingWriterName).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		id = uuid.New()
		if _, err := q.Exec(ctx, `INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role)
		                         VALUES ($1, $2, $3, $4, $5, 'owner')`,
			id, tenant, holdingWriterName, "m1750w-"+id.String()+"@example.test", opFakeDigest("w")); err != nil {
			t.Fatalf("a manual record's writer: %v", err)
		}
		return id
	}
	if err != nil {
		t.Fatalf("a manual record's writer: %v", err)
	}
	return id
}

// holdingWriterName names the dedicated fixture writer (holdingManualWriter).
const holdingWriterName = "m17-50 manual fixture writer"

// mlWithoutTheBelt runs 00132's Down in the test's transaction (rolled back with it), every link set aside
// first. A test that runs an OLDER Down at HEAD on its own -- 00064's drops employees.day_cutoff, 00124's the card
// columns -- meets the belt's UPDATE OF list, which depends on those columns (2BP01); the newer file goes first,
// as goose would take it. The caller locks employees and employee_pay_periods first (00132's Down LOCKs both).
func mlWithoutTheBelt(t *testing.T, ctx context.Context, tx pgx.Tx) {
	t.Helper()
	// M17-54: 00179's belts name the same card columns in their UPDATE OF lists and are younger, so goose's order takes
	// their Down first.
	_, csDown := opMigrationSections(t, csFile)
	opRunSection(t, ctx, tx, csDown, "00179 Down")
	aiExec(t, ctx, tx, managerLinkSetAsideSQL)
	_, down := opMigrationSections(t, mlBeltFile)
	opRunSection(t, ctx, tx, down, "00132 Down")
}

// mlBeltDownTables are the tables 00132's Down locks, with 00179's (mlWithoutTheBelt walks it first).
func mlBeltDownTables(t *testing.T) []string {
	t.Helper()
	_, down := opMigrationSections(t, mlBeltFile)
	_, csDown := opMigrationSections(t, csFile)
	return append(downTables(down), downTables(csDown)...)
}

// TestOwnCardBelt00132_TheMaintenancePathDisablesOneTriggerAndChecksItIsBack: the named maintenance path
// (deploy/README.md, "M17-49"): in one transaction the owner disables the one belt trigger, writes a linked row's
// protected field by hand, enables it and checks pg_trigger.tgenabled = 'O' before COMMIT -- the check passes; with
// the ENABLE forgotten, the check refuses (so a belt cannot be committed off). CONTROL: the same hand-written
// write with the trigger on is refused (no actor, no source).
func TestOwnCardBelt00132_TheMaintenancePathDisablesOneTriggerAndChecksItIsBack(t *testing.T) {
	ctx, tx := opTx(t)
	lockForDowns(t, ctx, tx, []string{"employees"})
	w := mlNewWorld(t, ctx, tx)
	const check = `DO $$ BEGIN
	    IF (SELECT tgenabled FROM pg_catalog.pg_trigger WHERE tgrelid = 'public.employees'::pg_catalog.regclass
	         AND tgname = 'employees_own_card_on_update') IS DISTINCT FROM 'O' THEN
	        RAISE EXCEPTION 'employees_own_card_on_update is not enabled; nothing is committed';
	    END IF;
	END $$`
	hire := `UPDATE public.employees SET hire_date = '2026-01-05' WHERE id = $1`
	mlRefused(t, opTry(t, ctx, tx, hire, w.eHead), mlCodePriv, "", "neither is set", "CONTROL: the hand-written write with the belt on")
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		aiExec(t, ctx, sp, `ALTER TABLE public.employees DISABLE TRIGGER employees_own_card_on_update`)
		aiExec(t, ctx, sp, hire, w.eHead)
		aiExec(t, ctx, sp, `ALTER TABLE public.employees ENABLE TRIGGER employees_own_card_on_update`)
		aiExec(t, ctx, sp, check)
	})
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		aiExec(t, ctx, sp, `ALTER TABLE public.employees DISABLE TRIGGER employees_own_card_on_update`)
		if err := opTry(t, ctx, sp, check); err == nil {
			t.Error("the check passed with the belt left disabled")
		}
	})
}

// TestOwnCardBelt00132_TheStandardDayIsInTheUpdateOfList (the user's decision of 2026-12-12): the update
// trigger's UPDATE OF list names standard_hours_per_day, so a linked manager's statement that sets ONLY that
// column on their own row enters the belt and is refused. MUTANT: the trigger re-made from its own definition
// with the column taken out of the list lets the same statement through -- the column is in the list for a
// reason the probe sees. CONTROL: under the mutant a listed column (fixed_hours) is still refused.
func TestOwnCardBelt00132_TheStandardDayIsInTheUpdateOfList(t *testing.T) {
	ctx, tx := opTx(t)
	lockForDowns(t, ctx, tx, []string{"employees"})
	w := mlNewWorld(t, ctx, tx)
	standard := `UPDATE employees SET standard_hours_per_day = 7.5 WHERE id = $1`
	mlRefused(t, mlExec(t, ctx, tx, w.km, mlActor(w.head), standard, w.eHead), mlCodePriv, "", mlOwnCardField,
		"the linked manager setting only their own standard day")
	var def string
	if err := tx.QueryRow(ctx, `SELECT pg_get_triggerdef(oid) FROM pg_trigger
	                             WHERE tgrelid = 'public.employees'::regclass AND tgname = 'employees_own_card_on_update'`).Scan(&def); err != nil {
		t.Fatal(err)
	}
	const listed = "BEFORE UPDATE OF fixed_hours, standard_hours_per_day, employment_type, registration_status, hire_date, termination_date, day_cutoff ON public.employees"
	if !strings.Contains(def, listed) {
		t.Fatalf("the update trigger is %q, want its list %q", def, listed)
	}
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		aiExec(t, ctx, sp, `DROP TRIGGER employees_own_card_on_update ON public.employees`)
		aiExec(t, ctx, sp, strings.Replace(def, "fixed_hours, standard_hours_per_day,", "fixed_hours,", 1))
		mlPasses(t, mlExec(t, ctx, sp, w.km, mlActor(w.head), standard, w.eHead),
			"MUTANT (the column out of the list): the probe must pass under it, or it does not bite")
		mlRefused(t, mlExec(t, ctx, sp, w.km, mlActor(w.head), `UPDATE employees SET fixed_hours = 12.5 WHERE id = $1`, w.eHead), mlCodePriv, "",
			mlOwnCardField, "CONTROL: under the mutant a listed column is still refused")
	})
}

// TestSeed_WritesNoLinkNoPayPeriodAndNoProtectedField pins the seed's place in the self-card belt's writer list
// (M17-49; the card's "seed: either the seeded owner's actor or a named redline exception"): measured, the seed
// (test/fixtures/seed.sql) is NOT a writer the belt sees -- it links no employee row (so the employees triggers'
// WHENs keep its INSERTs out), writes no pay period (the one table the belt reads every write of) and names no
// protected column in an employees statement. So it needs neither path, and neither exists (no actor set in the
// seed, no seed exception in R5d). A seed that starts writing one of these turns this red -- and the belt would
// refuse it anyway (fail-closed) -- so the author chooses then, and the chosen path is the seeded owner's actor.
func TestSeed_WritesNoLinkNoPayPeriodAndNoProtectedField(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "test", "fixtures", "seed.sql"))
	if err != nil {
		t.Fatal(err)
	}
	src := strings.ToLower(string(b))
	for _, name := range []string{"admin_user_id", "employee_pay_periods", "tappa.admin_actor"} {
		if strings.Contains(src, name) {
			t.Errorf("seed.sql names %s", name)
		}
	}
	statements := strings.Split(src, ";")
	employeesWrites := 0
	for _, s := range statements {
		if !regexp.MustCompile(`\b(insert\s+into|update)\s+(public\.)?employees\b`).MatchString(s) {
			continue
		}
		employeesWrites++
		for _, f := range mlProtected {
			if regexp.MustCompile(`\b` + f.col + `\b`).MatchString(s) {
				t.Errorf("a seed statement writing employees names the protected %s", f.col)
			}
		}
	}
	if employeesWrites == 0 {
		t.Fatal("PREMISE: the seed writes no employees row at all -- the scan read nothing")
	}
}
