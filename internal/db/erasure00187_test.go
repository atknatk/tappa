package db

// erasure00187_test.go -- Q13-S4 (the user's decision U3, 2026-12-26: narrow and bound to the request): migration
// 00187's 'erasure' source on the two belts a linked row's archive meets -- 00137's archive check and 00132's self-card
// belt -- measured with the DIRECT STATEMENT as tappa_app in the business's context (the domain's gates bypassed). The
// world is managerlink_test.go's (mlNewWorld: KM with linked rows eOwner, eHead, eBranch and the unlinked eOther; C
// outside KM's group); every request and every probe is written in a savepoint that is rolled back, so no request of
// any state is ever committed.

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/store"
)

const (
	erFile = "00187_let_the_eraser_archive_a_linked_row.sql"

	// The arm's four sentences (00187): the request, on each belt; the card belt's write shape; the net's way back.
	erNetNeedsTheRequest  = "the erasure source archives a linked employee row only under an approved deletion request"
	erCardNeedsTheRequest = "the erasure source writes a linked employee row's protected card field only under an approved deletion request"
	erCardOnlyTheArchive  = "the erasure source writes a linked employee row's termination date only as it archives the row"
	erNeverBack           = "the erasure source archives a linked employee row and never brings one back"
	erNoNewRow            = "the erasure source writes no new employee row"
)

// erChanged sets each of the four protected card fields the archive does not carry to a value its row cannot already
// hold, whatever the fixture wrote, and inside the columns' CHECKs (00124): employment_type never becomes 'probation', so
// registration_status may be set beside it.
var erChanged = map[string]string{
	"fixed_hours":            `fixed_hours = fixed_hours + 1`,
	"standard_hours_per_day": `standard_hours_per_day = CASE WHEN standard_hours_per_day = 7 THEN 6 ELSE 7 END`,
	"employment_type":        `employment_type = CASE WHEN employment_type IS DISTINCT FROM 'part_time' THEN 'part_time' ELSE 'full_time' END`,
	"registration_status":    `registration_status = CASE WHEN registration_status IS DISTINCT FROM 'registered' THEN 'registered' ELSE 'unregistered' END`,
}

// erSource is the eraser's marker as the belts read it; erRequest's states.
var erSource = mlMark{source: "erasure"}

// erRequest writes one business deletion request of tenant (requested by owner, one of its active owners) as the owner
// role and walks it to state: "requested" (born open, not approved), "approved", "cancelled" (approved, then cancelled)
// or "completed" (approved, then completed). The one-way trigger stamps every time with the transaction's now(), so the
// order CHECKs hold in one transaction.
func erRequest(t *testing.T, ctx context.Context, q pgx.Tx, tenant, owner uuid.UUID, state string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := q.QueryRow(ctx, `INSERT INTO public.business_deletion_requests (tenant_id, requested_by, confirm_to)
	                           VALUES ($1, $2, 'erasure-owner@example.test') RETURNING id`, tenant, owner).Scan(&id); err != nil {
		t.Fatalf("PREMISE: a deletion request: %v", err)
	}
	if state == "requested" {
		return id
	}
	aiExec(t, ctx, q, `UPDATE public.business_deletion_requests SET approved_at = now() WHERE id = $1`, id)
	switch state {
	case "approved":
	case "cancelled":
		aiExec(t, ctx, q, `UPDATE public.business_deletion_requests SET cancelled_at = now() WHERE id = $1`, id)
	case "completed":
		aiExec(t, ctx, q, `UPDATE public.business_deletion_requests SET completed_at = now() WHERE id = $1`, id)
	default:
		t.Fatalf("PREMISE: unknown request state %q", state)
	}
	return id
}

// erWithRequest runs fn in a savepoint of tx (always rolled back) in which KM's request in state exists ("" = none).
func erWithRequest(t *testing.T, ctx context.Context, tx pgx.Tx, w mlWorld, state string, fn func(sp pgx.Tx)) {
	t.Helper()
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		if state != "" {
			erRequest(t, ctx, sp, w.km, w.owner, state)
		}
		fn(sp)
	})
}

// erArchive is the archive as the product writes it -- store.DeactivateEmployee, the statement the inventory names
// (ADR 0051 §2.9 item 9): it names termination_date (NULL: 00137's net stamps today), so BOTH belts read it.
func erArchive(t *testing.T, ctx context.Context, q pgx.Tx, w mlWorld, m mlMark, employee uuid.UUID) error {
	t.Helper()
	return mlApp(t, ctx, q, w.km, m, func(app pgx.Tx) error {
		_, err := store.New(app).DeactivateEmployee(ctx, store.DeactivateEmployeeParams{TenantID: w.km, ID: employee})
		return err
	})
}

// erBareArchive names status alone: only 00137's net reads it (00132's UPDATE OF list is not in its SET list).
const erBareArchive = `UPDATE employees SET status = 'deactivated' WHERE id = $1`

// TestErasure00187_AnApprovedOpenRequestLetsTheArchivePass: with KM's request approved and neither completed nor
// cancelled, the eraser's source archives every kind of linked row -- the owner's, a head-office manager's, a branch
// manager's -- by the product's own statement and by a statement naming status alone, and in the same transaction the
// inventory's personal columns of employees are written (no belt reads a marker on them). The archive is dated by the
// net. CONTROL: the same archive with no request is refused by 00137's arm (it sorts first), and an unlinked row needs
// no marker at all.
func TestErasure00187_AnApprovedOpenRequestLetsTheArchivePass(t *testing.T) {
	ctx, tx := opTx(t)
	w := mlNewWorld(t, ctx, tx)
	for _, row := range []struct {
		what string
		id   uuid.UUID
	}{{"the owner's linked row", w.eOwner}, {"a head-office manager's linked row", w.eHead}, {"a branch manager's linked row", w.eBranch}} {
		erWithRequest(t, ctx, tx, w, "approved", func(sp pgx.Tx) {
			mlPasses(t, mlApp(t, ctx, sp, w.km, erSource, func(app pgx.Tx) error {
				archived, err := store.New(app).DeactivateEmployee(ctx, store.DeactivateEmployeeParams{TenantID: w.km, ID: row.id})
				if err != nil {
					return err
				}
				if archived.Status != "deactivated" || !archived.TerminationDate.Valid {
					t.Errorf("%s: the archive returned status %q, dated %v -- want deactivated and dated by the net", row.what, archived.Status, archived.TerminationDate.Valid)
				}
				_, err = app.Exec(ctx, `UPDATE employees SET full_name = 'Deleted person', first_name = NULL, last_name = NULL,
				                               employee_code = NULL, role = NULL, email = NULL, external_ref = NULL
				                         WHERE tenant_id = $1 AND id = $2`, w.km, row.id)
				return err
			}), "the eraser's archive and personal columns, "+row.what)
			mlPasses(t, mlExec(t, ctx, sp, w.km, erSource, erBareArchive, row.id), "the eraser's status-only archive, "+row.what)
		})
	}
	mlRefused(t, erArchive(t, ctx, tx, w, erSource, w.eHead), mlCodePriv, "", erNetNeedsTheRequest, "CONTROL: the eraser's archive with no request")
	mlPasses(t, mlExec(t, ctx, tx, w.km, mlMark{}, erBareArchive, w.eOther), "CONTROL: an unlinked row's archive, no marker")
}

// TestErasure00187_OnlyAnApprovedOpenRequestOfTheRowsBusinessCounts: the source is refused (42501, the arm's own
// sentence -- 00137's, which fires first on the product's statement) with no request, with a request not yet approved,
// with an approved one that was cancelled or completed, and with another business's approved request (C's, outside
// KM's group; KF's, inside it) -- in each case on the product's archive and on the status-only one. Under the owner
// role (BYPASSRLS: the other business's request is visible) the row's-own-business predicate refuses alone.
func TestErasure00187_OnlyAnApprovedOpenRequestOfTheRowsBusinessCounts(t *testing.T) {
	ctx, tx := opTx(t)
	w := mlNewWorld(t, ctx, tx)
	for _, state := range []string{"", "requested", "cancelled", "completed"} {
		erWithRequest(t, ctx, tx, w, state, func(sp pgx.Tx) {
			what := "KM's request " + state
			if state == "" {
				what = "no request"
			}
			mlRefused(t, erArchive(t, ctx, sp, w, erSource, w.eHead), mlCodePriv, "", erNetNeedsTheRequest, what+": the product's archive")
			mlRefused(t, mlExec(t, ctx, sp, w.km, erSource, erBareArchive, w.eBranch), mlCodePriv, "", erNetNeedsTheRequest, what+": the status-only archive")
		})
	}
	kfOwner := mlAdmin(t, ctx, tx, w.kf, "owner", "active")
	for _, other := range []struct {
		what          string
		tenant, owner uuid.UUID
	}{{"C's approved request", w.c, w.cOwner}, {"KF's approved request", w.kf, kfOwner}} {
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
			erRequest(t, ctx, sp, other.tenant, other.owner, "approved")
			mlRefused(t, erArchive(t, ctx, sp, w, erSource, w.eHead), mlCodePriv, "", erNetNeedsTheRequest, other.what+", as tappa_app")
			aiSavepoint(t, ctx, sp, func(owner pgx.Tx) {
				aiExec(t, ctx, owner, `SELECT set_config('tappa.admin_actor_source', 'erasure', true)`)
				mlRefused(t, opTry(t, ctx, owner, erBareArchive, w.eHead), mlCodePriv, "", erNetNeedsTheRequest, other.what+", as the owner role (it sees every request)")
			})
		})
	}
}

// TestErasure00187_TheSourceOpensNothingButTheArchive: with KM's approved, open request present, the eraser's source is
// still refused for every write outside the archive of a linked row -- each by the belt that guards it, with its
// SQLSTATE: bringing an archived linked row back (00137's arm, 42501); a protected card field alone, beside the archive,
// or a termination date without the archive (00132's arm, 42501); a new linked row with a card field (00132's arm,
// 42501) and with none (00135's born arm, 23514 manager_link_needs_an_owner); an unlink (00135, 23514); a pay period
// (00132's pay belt, 42501 -- an unknown source there); a connected business's employment field (00179, 42501); a
// manual record naming no login of the business (00133, 23514 manual_record_writer); and an UPDATE of a record
// (transactions stay append-only: 42501, tappa_app holds no UPDATE).
func TestErasure00187_TheSourceOpensNothingButTheArchive(t *testing.T) {
	ctx, tx := opTx(t)
	w := csNewWorld(t, ctx, tx)
	erWithRequest(t, ctx, tx, w.mlWorld, "approved", func(sp pgx.Tx) {
		// The way back: the row is archived first (as a migration may), then brought back by the product's statement.
		aiSavepoint(t, ctx, sp, func(back pgx.Tx) {
			aiExec(t, ctx, back, `SELECT set_config('tappa.admin_actor_source', 'migration', true)`)
			aiExec(t, ctx, back, erBareArchive, w.eHead)
			aiExec(t, ctx, back, `SELECT set_config('tappa.admin_actor_source', '', true)`)
			mlRefused(t, mlApp(t, ctx, back, w.km, erSource, func(app pgx.Tx) error {
				_, err := store.New(app).UnarchiveEmployee(ctx, store.UnarchiveEmployeeParams{TenantID: w.km, ID: w.eHead})
				return err
			}), mlCodePriv, "", erNeverBack, "bringing an archived linked row back")
		})
		for _, c := range []struct{ what, sql string }{
			{"a protected card field alone", `UPDATE employees SET fixed_hours = 40 WHERE id = $1`},
			{"a protected card field beside the archive", `UPDATE employees SET status = 'deactivated', hire_date = '2026-01-05' WHERE id = $1`},
			{"fixed hours beside the archive", `UPDATE employees SET status = 'deactivated', ` + erChanged["fixed_hours"] + ` WHERE id = $1`},
			{"standard hours per day beside the archive", `UPDATE employees SET status = 'deactivated', ` + erChanged["standard_hours_per_day"] + ` WHERE id = $1`},
			{"an employment type beside the archive", `UPDATE employees SET status = 'deactivated', ` + erChanged["employment_type"] + ` WHERE id = $1`},
			{"a registration status beside the archive", `UPDATE employees SET status = 'deactivated', ` + erChanged["registration_status"] + ` WHERE id = $1`},
			{"the archive with a termination date and a day cutoff", `UPDATE employees SET status = 'deactivated', termination_date = '2026-12-31', day_cutoff = '06:00' WHERE id = $1`},
			{"a termination date without the archive", `UPDATE employees SET termination_date = '2026-12-31' WHERE id = $1`},
		} {
			mlRefused(t, mlExec(t, ctx, sp, w.km, erSource, c.sql, w.eHead), mlCodePriv, "", erCardOnlyTheArchive, c.what)
		}
		insert := `INSERT INTO employees (tenant_id, location_id, full_name, status, invited_at, admin_user_id, fixed_hours)
		           VALUES ($1, $2, 'Q13-S4 Person', 'active', now(), $3, $4)`
		mlRefused(t, mlExec(t, ctx, sp, w.km, erSource, insert, w.km, w.kmVenue, w.head2, 10), mlCodePriv, "", erNoNewRow,
			"a new linked row with a card field")
		mlRefused(t, mlExec(t, ctx, sp, w.km, erSource, insert, w.km, w.kmVenue, w.head2, 0), mlCodeCheck, "manager_link_needs_an_owner",
			"a system writer does not carry it", "a new linked row with no card field")
		mlRefused(t, mlExec(t, ctx, sp, w.km, erSource, `UPDATE employees SET admin_user_id = NULL WHERE id = $1`, w.eHead), mlCodeCheck,
			"manager_link_needs_an_owner", "a system writer does not carry it", "an unlink")
		mlRefused(t, mlExec(t, ctx, sp, w.km, erSource, `INSERT INTO employee_pay_periods (tenant_id, employee_id, pay_type, start_date)
		                                                  VALUES ($1, $2, 'hourly', '2026-01-05')`, w.km, w.eHead),
			mlCodePriv, "", "a pay period names an unknown system source", "a pay period")
		aiSavepoint(t, ctx, sp, func(conn pgx.Tx) {
			w.connect(t, ctx, conn, true)
			mlRefused(t, mlExec(t, ctx, conn, w.km, erSource, `UPDATE employees SET hire_date = '2026-01-05' WHERE id = $1`, w.eOther),
				mlCodePriv, "", csEmployment, "a connected business's employment field")
			mlPasses(t, mlExec(t, ctx, conn, w.km, mlMark{source: "api"}, `UPDATE employees SET hire_date = '2026-01-05' WHERE id = $1`, w.eOther),
				"CONTROL: the /v1 runner's source writes it")
		})
		mlRefused(t, mlApp(t, ctx, sp, w.km, erSource, func(app pgx.Tx) error {
			_, err := w.manual(ctx, app, mlManual{employee: w.eOther, by: uuid.New(), verdict: "flag"})
			return err
		}), mlCodeCheck, "manual_record_writer", "names an active manager login of its own business as its writer", "a manual record with no writer")
		record := mlFlagged(t, ctx, sp, w.mlWorld, w.eOther)
		err := mlExec(t, ctx, sp, w.km, erSource, `UPDATE transactions SET verdict = 'ok' WHERE id = $1`, record)
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != mlCodePriv || !strings.Contains(pg.Message, "permission denied") {
			t.Errorf("an UPDATE of a record under the eraser's source: %v, want 42501 permission denied", err)
		}
	})
}

// TestErasure00187_TheOtherMarkersStayFailClosed: with KM's approved, open request present, a linked row's archive with
// no marker is refused as before (00137's sentence), and so are both markers together (the actor beside 'erasure') and
// a source that only looks like the eraser's -- the arm matches 'erasure' exactly. CONTROL: an owner's verified actor
// still archives, and the two old sources still pass.
func TestErasure00187_TheOtherMarkersStayFailClosed(t *testing.T) {
	ctx, tx := opTx(t)
	w := mlNewWorld(t, ctx, tx)
	erWithRequest(t, ctx, tx, w, "approved", func(sp pgx.Tx) {
		for _, c := range []struct {
			what string
			mark mlMark
			msg  string
		}{
			{"no marker", mlMark{}, sfNeedsAnActor},
			{"the actor beside the eraser's source", mlMark{actor: w.owner.String(), source: "erasure"}, "names both a panel actor and a system source"},
			{"an upper-case 'Erasure'", mlMark{source: "Erasure"}, "names an unknown system source"},
			{"'erasure' with a trailing space", mlMark{source: "erasure "}, "names an unknown system source"},
		} {
			mlRefused(t, erArchive(t, ctx, sp, w, c.mark, w.eHead), mlCodePriv, "", c.msg, c.what)
		}
		mlPasses(t, erArchive(t, ctx, sp, w, mlActor(w.ownerU), w.eHead), "CONTROL: an owner's verified actor archives the row")
		for _, src := range []string{"api", "migration"} {
			mlPasses(t, erArchive(t, ctx, sp, w, mlMark{source: src}, w.eHead), "CONTROL: the source "+src)
		}
	})
}

// erFieldCut is the mutant that takes field's line out of the card belt's archive check (00187's erasure arm).
func erFieldCut(t *testing.T, cardFn, field string) []string {
	t.Helper()
	return []string{mlMutate(t, cardFn, "           OR NEW."+field+" IS DISTINCT FROM OLD."+field+"\n", "")}
}

// erFieldProbe archives eHead (linked) under the eraser's source and changes field beside it.
func erFieldProbe(t *testing.T, ctx context.Context, sp pgx.Tx, w mlWorld, field string) error {
	t.Helper()
	return mlExec(t, ctx, sp, w.km, erSource, `UPDATE employees SET status = 'deactivated', `+erChanged[field]+` WHERE id = $1`, w.eHead)
}

// TestErasure00187_EveryArmHasAProbeThatBites is the mutation set, run in the test: each mutant -- a condition of the
// two new arms taken out -- is applied in a savepoint (CREATE OR REPLACE: no table lock) and the probe its test above
// refuses passes under it. The card belt's request check is reached only past the net's, so its mutant is measured
// with the net's request check cut too: the net cut alone still refuses, by the card belt's own sentence. Named: the
// card belt's INSERT refusal has no mutant -- on an INSERT OLD is NULL, so the field check refuses the same row.
func TestErasure00187_EveryArmHasAProbeThatBites(t *testing.T) {
	ctx, tx := opTx(t)
	w := mlNewWorld(t, ctx, tx)
	netFn := mlFunction(t, erFile, "employees_archive_safety_net")
	cardFn := mlFunction(t, erFile, "employees_belt_the_own_card")
	netApproved := mlMutate(t, netFn, "            WHERE r.tenant_id = NEW.tenant_id\n                AND r.approved_at IS NOT NULL\n",
		"            WHERE r.tenant_id = NEW.tenant_id\n")
	// The owner role sees every business's request (BYPASSRLS): the row's-own-business predicate is the probe's only wall.
	asOwner := func(sp pgx.Tx, sql string, args ...any) error {
		var err error
		aiSavepoint(t, ctx, sp, func(owner pgx.Tx) {
			aiExec(t, ctx, owner, `SELECT set_config('tappa.admin_actor_source', 'erasure', true)`)
			err = opTry(t, ctx, owner, sql, args...)
		})
		return err
	}
	for _, m := range []struct {
		what    string
		mutants []string
		state   string // KM's request in the probe ("" = none; "c-approved" = C's approved request only)
		probe   func(sp pgx.Tx) error
		before  string // the probe's refusal at HEAD
	}{
		{"the net's approval check cut", []string{netApproved}, "requested",
			func(sp pgx.Tx) error { return mlExec(t, ctx, sp, w.km, erSource, erBareArchive, w.eHead) }, erNetNeedsTheRequest},
		{"the net's completion check cut",
			[]string{mlMutate(t, netFn, "                AND r.completed_at IS NULL\n", "")}, "completed",
			func(sp pgx.Tx) error { return mlExec(t, ctx, sp, w.km, erSource, erBareArchive, w.eHead) }, erNetNeedsTheRequest},
		{"the net's cancellation check cut",
			[]string{mlMutate(t, netFn, "                AND r.cancelled_at IS NULL\n", "")}, "cancelled",
			func(sp pgx.Tx) error { return mlExec(t, ctx, sp, w.km, erSource, erBareArchive, w.eHead) }, erNetNeedsTheRequest},
		{"the net's own-business predicate cut",
			[]string{mlMutate(t, netFn, "              WHERE r.tenant_id = NEW.tenant_id\n", "              WHERE true\n")}, "c-approved",
			func(sp pgx.Tx) error { return asOwner(sp, erBareArchive, w.eHead) }, erNetNeedsTheRequest},
		{"the net's way-back refusal cut",
			[]string{mlMutate(t, netFn, "            IF v_leaving THEN\n                RAISE EXCEPTION 'the erasure source archives",
				"            IF false THEN\n                RAISE EXCEPTION 'the erasure source archives")}, "approved",
			func(sp pgx.Tx) error {
				// Status and the mark alone (00139, 00141): the product's statement names termination_date, and the card
				// belt would answer a mutant net's pass with its own refusal.
				aiExec(t, ctx, sp, `SELECT set_config('tappa.admin_actor_source', 'migration', true)`)
				aiExec(t, ctx, sp, erBareArchive, w.eHead)
				aiExec(t, ctx, sp, `SELECT set_config('tappa.admin_actor_source', '', true)`)
				return mlExec(t, ctx, sp, w.km, erSource, `UPDATE employees SET status = 'invited', returned_at = now() WHERE id = $1`, w.eHead)
			}, erNeverBack},
		{"the card belt's field check cut",
			[]string{mlMutate(t, cardFn, "           OR NEW.hire_date IS DISTINCT FROM OLD.hire_date\n", "")}, "approved",
			func(sp pgx.Tx) error {
				return mlExec(t, ctx, sp, w.km, erSource, `UPDATE employees SET status = 'deactivated', hire_date = '2026-01-05' WHERE id = $1`, w.eHead)
			}, erCardOnlyTheArchive},
		{"the card belt's fixed hours check cut", erFieldCut(t, cardFn, "fixed_hours"), "approved",
			func(sp pgx.Tx) error { return erFieldProbe(t, ctx, sp, w, "fixed_hours") }, erCardOnlyTheArchive},
		{"the card belt's standard hours per day check cut", erFieldCut(t, cardFn, "standard_hours_per_day"), "approved",
			func(sp pgx.Tx) error { return erFieldProbe(t, ctx, sp, w, "standard_hours_per_day") }, erCardOnlyTheArchive},
		{"the card belt's employment type check cut", erFieldCut(t, cardFn, "employment_type"), "approved",
			func(sp pgx.Tx) error { return erFieldProbe(t, ctx, sp, w, "employment_type") }, erCardOnlyTheArchive},
		{"the card belt's registration status check cut", erFieldCut(t, cardFn, "registration_status"), "approved",
			func(sp pgx.Tx) error { return erFieldProbe(t, ctx, sp, w, "registration_status") }, erCardOnlyTheArchive},
		{"the card belt's archive check cut",
			[]string{mlMutate(t, cardFn, "        IF NEW.status IS DISTINCT FROM 'deactivated' OR OLD.status IS NOT DISTINCT FROM 'deactivated'\n           OR",
				"        IF false\n           OR")}, "approved",
			func(sp pgx.Tx) error {
				return mlExec(t, ctx, sp, w.km, erSource, `UPDATE employees SET termination_date = '2026-12-31' WHERE id = $1`, w.eHead)
			}, erCardOnlyTheArchive},
		{"the net's approval check cut alone: the card belt still refuses the product's archive",
			[]string{netApproved}, "requested",
			func(sp pgx.Tx) error { return erArchive(t, ctx, sp, w, erSource, w.eHead) }, erNetNeedsTheRequest},
		{"the card belt's approval check cut, beside the net's",
			[]string{netApproved, mlMutate(t, cardFn, "          WHERE r.tenant_id = NEW.tenant_id\n            AND r.approved_at IS NOT NULL\n",
				"          WHERE r.tenant_id = NEW.tenant_id\n")}, "requested",
			func(sp pgx.Tx) error { return erArchive(t, ctx, sp, w, erSource, w.eHead) }, erNetNeedsTheRequest},
	} {
		run := func(sp pgx.Tx) {
			switch m.state {
			case "":
			case "c-approved":
				erRequest(t, ctx, sp, w.c, w.cOwner, "approved")
			default:
				erRequest(t, ctx, sp, w.km, w.owner, m.state)
			}
		}
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
			run(sp)
			mlRefused(t, m.probe(sp), mlCodePriv, "", m.before, "HEAD, "+m.what)
		})
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
			for _, mutant := range m.mutants {
				aiExec(t, ctx, sp, mutant)
			}
			run(sp)
			err := m.probe(sp)
			switch {
			case strings.HasPrefix(m.what, "the net's approval check cut alone"):
				// The card belt answers instead of the net: the same refusal class, the card belt's sentence.
				mlRefused(t, err, mlCodePriv, "", erCardNeedsTheRequest, "MUTANT, "+m.what)
			default:
				mlPasses(t, err, "MUTANT, "+m.what+": the probe passes")
			}
		})
	}
}

// TestErasure00187_TheUpGuardsAndTheDownGivesBack: at HEAD the Up refuses a second run (55000: the live bodies are not
// 00132's and 00137's); the Down gives both bodies back word for word, after which 'erasure' is an unknown source again;
// the Up then refuses a standing role default of the source (00126's guard, again) and, run clean, gives HEAD's bodies
// back byte for byte. Nothing but two function bodies moves: CREATE OR REPLACE takes no table lock.
func TestErasure00187_TheUpGuardsAndTheDownGivesBack(t *testing.T) {
	ctx, tx := opTx(t)
	w := mlNewWorld(t, ctx, tx)
	up, down := opMigrationSections(t, erFile)
	body := func(fn string) string {
		t.Helper()
		var s string
		if err := tx.QueryRow(ctx, `SELECT prosrc FROM pg_proc WHERE oid = to_regprocedure($1)`, "public."+fn+"()").Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	fileBody := func(file, fn string) string {
		t.Helper()
		section, _ := opMigrationSections(t, file)
		m := regexp.MustCompile(`(?s)CREATE (?:OR REPLACE )?FUNCTION public\.` + fn + `\(\).*?AS \$\$(.*?)\$\$;`).FindStringSubmatch(section)
		if m == nil {
			t.Fatalf("PREMISE: %s defines no %s", file, fn)
		}
		return m[1]
	}
	if body("employees_belt_the_own_card") != fileBody(erFile, "employees_belt_the_own_card") ||
		body("employees_archive_safety_net") != fileBody(erFile, "employees_archive_safety_net") {
		t.Fatal("PREMISE: at HEAD the two bodies are not 00187's")
	}
	err := holdingNestedRun(t, ctx, tx, up)
	if code, msg := opCode(err); code != sqlstatePrerequisiteState || !strings.Contains(msg, "migration 00187 (Q13-S4) replaces employees_belt_the_own_card") {
		t.Errorf("00187's Up a second time: %v, want its 55000", err)
	}
	opRunSection(t, ctx, tx, down, "00187 Down")
	if body("employees_belt_the_own_card") != fileBody(mlBeltFile, "employees_belt_the_own_card") {
		t.Error("after 00187's Down employees_belt_the_own_card is not 00132's body")
	}
	if body("employees_archive_safety_net") != fileBody("00137_archive_dates_the_leaving.sql", "employees_archive_safety_net") {
		t.Error("after 00187's Down employees_archive_safety_net is not 00137's body")
	}
	erWithRequest(t, ctx, tx, w, "approved", func(sp pgx.Tx) {
		mlRefused(t, erArchive(t, ctx, sp, w, erSource, w.eHead), mlCodePriv, "", "names an unknown system source",
			"below 00187 the eraser's archive, under an approved request")
	})
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		aiExec(t, ctx, sp, `ALTER ROLE tappa_app SET tappa.admin_actor_source = 'erasure'`)
		err := holdingNestedRun(t, ctx, sp, up)
		if code, msg := opCode(err); code != sqlstatePrerequisiteState || !strings.Contains(msg, "migration 00187 (Q13-S4): a role or database default") {
			t.Errorf("00187's Up beside a standing source: %v, want its 55000", err)
		}
	})
	opRunSection(t, ctx, tx, up, "00187 Up")
	if body("employees_belt_the_own_card") != fileBody(erFile, "employees_belt_the_own_card") ||
		body("employees_archive_safety_net") != fileBody(erFile, "employees_archive_safety_net") {
		t.Error("after the Down and the Up the two bodies are not HEAD's")
	}
	erWithRequest(t, ctx, tx, w, "approved", func(sp pgx.Tx) {
		mlPasses(t, erArchive(t, ctx, sp, w, erSource, w.eHead), "after the Up the eraser's archive passes again")
	})
}
