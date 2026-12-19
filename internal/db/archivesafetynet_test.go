package db

// archivesafetynet_test.go -- M17-07 (ADR 0052 K3, HR-REF §1.2.3; docs/plan/m17-ik.md M17-07): migration 00137's
// safety net on employees, measured in both directions with the DIRECT STATEMENT as tappa_app in the business's
// context -- the domain's gates bypassed (the card: "iki yönde ölçüldü"; the trap: "bir test öz-deaktivasyonu
// doğrudan ifadeyle dener"). The world is managerlink_test.go's (mlNewWorld); every probe runs in a savepoint that
// is rolled back.

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/store"
)

const (
	sfNeedsAnActor = "archiving or unarchiving a linked employee row needs a panel actor or a system source, and neither is set"
	sfOwnRow       = "a manager cannot archive or unarchive their own employee row"
	sfReturnsKey   = "employees_unarchive_returns_to_invited"
)

// returnedMarkMigration is 00139's number (M17-07): its Down refuses while a person carries the returned mark, and
// the billing and unarchive tests commit marked rows. The identity walks set the marks aside before it
// (aiLaterMigrations); opAtVersion and the holding walks do not walk it (opAtVersionSkips).
const returnedMarkMigration = 139

// returnedMarkSetAsideSQL lifts 00139's Down refusal inside a walk's transaction: every mark back to NULL. 00139's
// guard refuses clearing a mark for every role, so the employees triggers are set aside for the one statement (the
// way employeeCardColumnsSetAsideSQL does it); the rollback brings the marks back.
const returnedMarkSetAsideSQL = `SET LOCAL session_replication_role = replica;
UPDATE public.employees SET returned_at = NULL WHERE returned_at IS NOT NULL;
SET LOCAL session_replication_role = origin;`

// sfStandalone writes a business outside every holding (a member's zone is locked), with its zone set to one whose
// date differs from UTC's at this instant (UTC+14 or UTC-11: at every instant one of the two is on another calendar
// day), and one venue and one unlinked person in it -- so a stamp in UTC cannot pass for one in the business's zone.
func sfStandalone(t *testing.T, ctx context.Context, tx pgx.Tx) (tenant, person uuid.UUID, zone string) {
	t.Helper()
	if err := tx.QueryRow(ctx, `SELECT z FROM unnest(ARRAY['Pacific/Kiritimati', 'Pacific/Pago_Pago']) AS z
	                            WHERE (now() AT TIME ZONE z)::date <> (now() AT TIME ZONE 'UTC')::date LIMIT 1`).Scan(&zone); err != nil {
		t.Fatalf("PREMISE: a zone on another day than UTC: %v", err)
	}
	tenant = uuid.New()
	aiExec(t, ctx, tx, `INSERT INTO tenants (id, name, vat_number, business_type, structure, timezone)
	                    VALUES ($1, 'M17-07 Standalone', $2, 'restaurant', 'single', $3)`, tenant, "VAT-"+tenant.String(), zone)
	var venue uuid.UUID
	if err := tx.QueryRow(ctx, `INSERT INTO locations (tenant_id, name) VALUES ($1, 'Standalone Venue') RETURNING id`, tenant).Scan(&venue); err != nil {
		t.Fatal(err)
	}
	return tenant, mlEmployee(t, ctx, tx, tenant, venue), zone
}

// sfDate reads a row's termination_date as text ("" for NULL) in q's view.
func sfDate(t *testing.T, ctx context.Context, q pgx.Tx, id any) string {
	t.Helper()
	var d string
	if err := q.QueryRow(ctx, `SELECT coalesce(termination_date::text, '') FROM employees WHERE id = $1`, id).Scan(&d); err != nil {
		t.Fatalf("read termination_date: %v", err)
	}
	return d
}

// TestArchiveSafetyNet00137_EnteringDatesAndLeavingClears: as tappa_app with no marker, on an UNLINKED row (the
// self-card arm is not entered): `SET status = 'deactivated'` -- no termination_date in the SET list -- stamps
// today IN THE BUSINESS'S ZONE (not UTC's); leaving to 'invited' clears it; entering with a given date keeps it;
// leaving to 'active' is refused by name (23514, employees_unarchive_returns_to_invited). CONTROL: a status write
// that is no transition of 'deactivated' (active -> invited) keeps a date it finds.
func TestArchiveSafetyNet00137_EnteringDatesAndLeavingClears(t *testing.T) {
	ctx, tx := opTx(t)
	w := mlNewWorld(t, ctx, tx)
	standalone, cPerson, zone := sfStandalone(t, ctx, tx)
	mlPasses(t, mlApp(t, ctx, tx, standalone, mlMark{}, func(app pgx.Tx) error {
		if _, err := app.Exec(ctx, `UPDATE employees SET status = 'deactivated', deactivated_at = now() WHERE id = $1`, cPerson); err != nil {
			return err
		}
		var want, utc string
		if err := app.QueryRow(ctx, `SELECT (now() AT TIME ZONE $1)::date::text, (now() AT TIME ZONE 'UTC')::date::text`, zone).Scan(&want, &utc); err != nil {
			return err
		}
		if got := sfDate(t, ctx, app, cPerson); got != want || got == utc {
			t.Errorf("entering 'deactivated' stamped %q, want today in %s (%q), never UTC's (%q)", got, zone, want, utc)
		}
		if _, err := app.Exec(ctx, `UPDATE employees SET status = 'invited', deactivated_at = NULL, returned_at = COALESCE(returned_at, now()) WHERE id = $1`, cPerson); err != nil {
			return err
		}
		if got := sfDate(t, ctx, app, cPerson); got != "" {
			t.Errorf("leaving 'deactivated' kept termination_date %q, want it cleared", got)
		}
		if _, err := app.Exec(ctx, `UPDATE employees SET status = 'deactivated', termination_date = '2026-03-01' WHERE id = $1`, cPerson); err != nil {
			return err
		}
		if got := sfDate(t, ctx, app, cPerson); got != "2026-03-01" {
			t.Errorf("entering 'deactivated' with a given date wrote %q, want the given 2026-03-01", got)
		}
		return nil
	}), "the two transitions of an unlinked row, no marker")

	// 'deactivated' -> 'active' is refused by name; only 'invited' leaves it.
	aiExec(t, ctx, tx, `UPDATE employees SET status = 'deactivated' WHERE id = $1`, w.eOther)
	mlRefused(t, mlExec(t, ctx, tx, w.km, mlMark{}, `UPDATE employees SET status = 'active' WHERE id = $1`, w.eOther),
		mlCodeCheck, sfReturnsKey, "comes back as invited", "leaving 'deactivated' for 'active'")

	// A status write that is no transition of 'deactivated' never enters the function: an active row with a date
	// (written the maintenance way) going to 'invited' and back keeps it.
	mlPasses(t, mlApp(t, ctx, tx, w.km, mlMark{}, func(app pgx.Tx) error {
		if _, err := app.Exec(ctx, `UPDATE employees SET status = 'active', termination_date = '2026-02-02' WHERE id = $1`, w.eHead2); err != nil {
			return err
		}
		if _, err := app.Exec(ctx, `UPDATE employees SET status = 'invited' WHERE id = $1`, w.eHead2); err != nil {
			return err
		}
		if got := sfDate(t, ctx, app, w.eHead2); got != "2026-02-02" {
			t.Errorf("active -> invited changed termination_date to %q, want it untouched", got)
		}
		return nil
	}), "CONTROL: invited <-> active is not the net's")
}

// TestArchiveSafetyNet00137_ASelfDeactivationByDirectStatementIsRefused (the card's trap, option 1): a linked
// manager's `SET status = 'deactivated'` on their OWN row -- termination_date NOT in the SET list, so 00132's
// UPDATE OF belt never fires -- is refused by 00137's own check, for the head-office manager and for the branch
// manager; so is their unarchive of their own row (`SET status = 'invited'`). CONTROLS: the owner archives and
// brings back their own linked row (ADR 0037 §2) and the manager's; another manager archives the manager's row and
// brings it back; the manager archives another person's; an unlinked manager archives their own unlinked row.
func TestArchiveSafetyNet00137_ASelfDeactivationByDirectStatementIsRefused(t *testing.T) {
	ctx, tx := opTx(t)
	w := mlNewWorld(t, ctx, tx)
	archive := `UPDATE employees SET status = 'deactivated', deactivated_at = now() WHERE id = $1`
	// Since 00141 a way out of 'deactivated' carries the returned mark (UnarchiveEmployee's assignment).
	unarchive := `UPDATE employees SET status = 'invited', deactivated_at = NULL, returned_at = COALESCE(returned_at, now()) WHERE id = $1`
	for _, self := range []struct {
		who        string
		actor, row uuid.UUID
	}{{"the head-office manager", w.head, w.eHead}, {"the branch manager", w.branch, w.eBranch}} {
		mlRefused(t, mlExec(t, ctx, tx, w.km, mlActor(self.actor), archive, self.row),
			mlCodePriv, "", sfOwnRow, self.who+" archiving their own row by a direct statement")
	}
	mlPasses(t, mlExec(t, ctx, tx, w.km, mlActor(w.owner), archive, w.eOwner), "CONTROL: the owner archives their own linked row")
	mlPasses(t, mlExec(t, ctx, tx, w.km, mlActor(w.owner), archive, w.eHead), "CONTROL: the owner archives the manager's row")
	mlPasses(t, mlExec(t, ctx, tx, w.km, mlActor(w.head2), archive, w.eHead), "CONTROL: another manager archives the manager's row")
	mlPasses(t, mlExec(t, ctx, tx, w.km, mlActor(w.head), archive, w.eBranch), "CONTROL: the manager archives another person's row")
	mlPasses(t, mlExec(t, ctx, tx, w.km, mlActor(w.head2), archive, w.eHead2), "CONTROL: an unlinked manager archives their own unlinked row")

	// The other direction: the rows archived (as the owner, the maintenance path's superuser), then brought back.
	for _, e := range []uuid.UUID{w.eOwner, w.eHead, w.eBranch} {
		aiExec(t, ctx, tx, `SELECT set_config('tappa.admin_actor_source', 'migration', true)`)
		aiExec(t, ctx, tx, archive, e)
		aiExec(t, ctx, tx, `SELECT set_config('tappa.admin_actor_source', '', true)`)
	}
	mlRefused(t, mlExec(t, ctx, tx, w.km, mlActor(w.head), unarchive, w.eHead), mlCodePriv, "", sfOwnRow,
		"the head-office manager bringing their own row back by a direct statement")
	mlRefused(t, mlExec(t, ctx, tx, w.km, mlActor(w.branch), unarchive, w.eBranch), mlCodePriv, "", sfOwnRow,
		"the branch manager bringing their own row back by a direct statement")
	mlPasses(t, mlExec(t, ctx, tx, w.km, mlActor(w.owner), unarchive, w.eOwner), "CONTROL: the owner brings their own linked row back")
	mlPasses(t, mlExec(t, ctx, tx, w.km, mlActor(w.head2), unarchive, w.eHead), "CONTROL: another manager brings the manager's row back")
}

// TestArchiveSafetyNet00137_TheCheckIsFailClosedOnALinkedRow: on a linked row's archive the check refuses no
// marker, both markers, an unknown source, and an actor that is no ACTIVE login of the row's business (00132's
// rule word for word). CONTROLS: the /v1 runner's source ('api') and a migration's pass; an UNLINKED row needs no
// marker in either direction (the seed's, the sandbox's, a worker's rows).
func TestArchiveSafetyNet00137_TheCheckIsFailClosedOnALinkedRow(t *testing.T) {
	ctx, tx := opTx(t)
	w := mlNewWorld(t, ctx, tx)
	archive := `UPDATE employees SET status = 'deactivated' WHERE id = $1`
	for _, c := range []struct {
		what string
		mark mlMark
		msg  string
	}{
		{"no marker", mlMark{}, sfNeedsAnActor},
		{"both markers", mlMark{actor: w.owner.String(), source: "api"}, "names both a panel actor and a system source"},
		{"an unknown source", mlMark{source: "seed"}, "names an unknown system source"},
		{"a disabled login as the actor", mlActor(w.disabled), "needs an active manager login of its own business as the actor"},
		{"another business's owner as the actor", mlActor(w.cOwner), "needs an active manager login of its own business as the actor"},
		{"no login as the actor", mlActor(uuid.New()), "needs an active manager login of its own business as the actor"},
	} {
		mlRefused(t, mlExec(t, ctx, tx, w.km, c.mark, archive, w.eHead), mlCodePriv, "", c.msg, c.what)
	}
	for _, src := range []string{"api", "migration"} {
		mlPasses(t, mlExec(t, ctx, tx, w.km, mlMark{source: src}, archive, w.eHead), "CONTROL: the source "+src)
	}
	mlPasses(t, mlExec(t, ctx, tx, w.km, mlMark{}, archive, w.eOther), "CONTROL: an unlinked row's archive, no marker")
}

// TestArchiveSafetyNet00137_TheActivationNeverEntersIt (the state.md hand-off: "M17-49'un aktivasyon testi M17-07'de
// de koşsun"): with the net's function replaced by one that refuses everything, a LINKED row's activation -- the
// product's own statement, store.ConsumeInviteAndActivate, as tappa_app with no marker -- still passes: invited ->
// active is no transition of 'deactivated' and the WHEN keeps it out. CONTROL: under the same replacement an archive
// of the same row is refused by the replacement.
func TestArchiveSafetyNet00137_TheActivationNeverEntersIt(t *testing.T) {
	ctx, tx := opTx(t)
	w := mlNewWorld(t, ctx, tx)
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		aiExec(t, ctx, sp, `CREATE OR REPLACE FUNCTION public.employees_archive_safety_net() RETURNS trigger LANGUAGE plpgsql
		                    SECURITY INVOKER SET search_path = pg_catalog, pg_temp AS $$
		                    BEGIN RAISE EXCEPTION 'the net was entered' USING ERRCODE = 'insufficient_privilege'; END $$`)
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
		}), "the activation of a linked row, no marker, under a net that refuses everything")
		if activated.ID != w.eHead || activated.Status != "active" {
			t.Errorf("PREMISE: the activation returned %+v, want the linked row active", activated)
		}
		mlRefused(t, mlExec(t, ctx, sp, w.km, mlActor(w.owner), `UPDATE employees SET status = 'deactivated' WHERE id = $1`, w.eHead),
			mlCodePriv, "", "the net was entered", "CONTROL: an archive under the replacement")
	})
}
