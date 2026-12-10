package db

// adminactor_test.go -- migration 00126 (M17-05; M17-03's handover, M17-04's precondition): the two
// scope-widening arms read the transaction's actor (tappa.admin_actor, adminauth.Actor.Mark's) and refuse
// a widening that does not name an owner who can sign in -- and, on admin_users, one that names the row
// being widened. Everything runs in opTx's transaction as tappa_app in the tenant's context, rolled back.

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// armWorld is asWorld plus a second owner, a peer manager and a head-office manager.
type armWorld struct {
	asWorld
	owner2, peer, head uuid.UUID
}

func armNewWorld(t *testing.T, ctx context.Context, tx pgx.Tx) armWorld {
	t.Helper()
	w := armWorld{asWorld: asNewWorld(t, ctx, tx)}
	w.owner2 = aiAdmin(t, ctx, tx, w.tenant, aiEmail())
	w.peer = asManager(t, ctx, tx, w.tenant)
	w.head = asManager(t, ctx, tx, w.tenant)
	w.asBranch(t, ctx, tx, w.locA) // w.manager: a branch manager with one venue
	asMust(t, asSetMode(t, ctx, tx, w.tenant, w.owner, w.peer, ScopeModeLocations), "the peer a branch manager")
	return w
}

// armMarker is a marker for armWrite: none (the setting never written), or the given text.
type armMarker struct {
	set   bool
	value string
}

var armNone = armMarker{}

func armActor(id uuid.UUID) armMarker { return armMarker{set: true, value: id.String()} }

// armWrite runs one statement as tappa_app in tenant's context with marker as the transaction's actor.
func armWrite(t *testing.T, ctx context.Context, tx pgx.Tx, tenant uuid.UUID, marker armMarker, sql string, args ...any) error {
	t.Helper()
	return aiApp(t, ctx, tx, tenant, func(app pgx.Tx) error {
		if marker.set {
			if _, err := app.Exec(ctx, `SELECT set_config('tappa.admin_actor', $1, true)`, marker.value); err != nil {
				return err
			}
		}
		_, err := app.Exec(ctx, sql, args...)
		if _, e := app.Exec(ctx, `SELECT set_config('tappa.admin_actor', '', true)`); e != nil && err == nil {
			err = e
		}
		return err
	})
}

// armRefused fails unless err is an arm's refusal (42501 with the arm's own sentence).
func armRefused(t *testing.T, err error, what string) {
	t.Helper()
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != sqlstateInsufficientPrivi ||
		!(strings.Contains(pg.Message, "widening a manager's scope") || strings.Contains(pg.Message, "a location scope row needs")) {
		t.Fatalf("%s: %v, want an arm's refusal (42501)", what, err)
	}
	if regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-`).MatchString(pg.Message + pg.Detail) {
		t.Errorf("%s: the refusal carries an id: %q", what, pg.Message)
	}
}

const (
	armToAll   = `UPDATE admin_users SET scope_mode = 'all' WHERE tenant_id = $1 AND id = $2`
	armPromote = `UPDATE admin_users SET role = 'owner' WHERE tenant_id = $1 AND id = $2`
	armScopeIn = `INSERT INTO admin_user_scopes (tenant_id, admin_user_id, location_id, created_by) VALUES ($1, $2, $3, $4)`
)

// TestScopeArms_TheUsersArmWantsAnOwnerOtherThanTheRow: a branch manager's 'locations' -> 'all' is refused
// with no marker, an empty one, a manager's and the row's own, and goes through with an owner's (the
// positive control).
func TestScopeArms_TheUsersArmWantsAnOwnerOtherThanTheRow(t *testing.T) {
	ctx, tx := opTx(t)
	w := armNewWorld(t, ctx, tx)
	for _, c := range []struct {
		what   string
		marker armMarker
	}{
		{"no marker", armNone},
		{"an empty marker", armMarker{set: true}},
		{"a manager as the actor", armActor(w.peer)},
		{"the row itself as the actor", armActor(w.manager)},
		{"a non-member as the actor", armActor(uuid.New())},
	} {
		armRefused(t, armWrite(t, ctx, tx, w.tenant, c.marker, armToAll, w.tenant, w.manager), "locations -> all with "+c.what)
	}
	if mode, _ := asMode(t, ctx, tx, w.manager); mode != ScopeModeLocations {
		t.Fatalf("a refused widening left the row %s", mode)
	}
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		if err := armWrite(t, ctx, sp, w.tenant, armActor(w.owner), armToAll, w.tenant, w.manager); err != nil {
			t.Fatalf("CONTROL: locations -> all with an owner as the actor: %v", err)
		}
	})
}

// TestScopeArms_TheRolePathIsBoundToo: a promotion widens -- a 'locations' manager made owner becomes
// 'all' through 00122's follows_role, which a column-listed arm never saw -- so the promotion alone is
// refused with no marker and with a manager's, and goes through with an owner's. The role half (the
// orchestrator's widening, 2026-12-10) binds a head-office manager's promotion the same way.
func TestScopeArms_TheRolePathIsBoundToo(t *testing.T) {
	ctx, tx := opTx(t)
	w := armNewWorld(t, ctx, tx)
	for _, target := range []struct {
		what string
		id   uuid.UUID
	}{{"a branch manager", w.manager}, {"a head-office manager", w.head}} {
		armRefused(t, armWrite(t, ctx, tx, w.tenant, armNone, armPromote, w.tenant, target.id), target.what+" promoted with no marker")
		armRefused(t, armWrite(t, ctx, tx, w.tenant, armActor(w.peer), armPromote, w.tenant, target.id), target.what+" promoted by a manager")
		aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
			if err := armWrite(t, ctx, sp, w.tenant, armActor(w.owner), armPromote, w.tenant, target.id); err != nil {
				t.Fatalf("CONTROL: %s promoted by an owner: %v", target.what, err)
			}
			if mode, _ := asMode(t, ctx, sp, target.id); mode != ScopeModeAll {
				t.Errorf("CONTROL: the promoted %s reads %s, want all", target.what, mode)
			}
		})
	}
}

// TestScopeArms_NoManagerPromotesThemselves: a branch manager naming themselves as the actor cannot
// promote their own row (the owners are read after the statement, when they are one -- the NEW.id
// condition); a head-office manager cannot either (the role half and the same condition); and one
// statement that promotes the actor and another branch manager together is refused whole.
func TestScopeArms_NoManagerPromotesThemselves(t *testing.T) {
	ctx, tx := opTx(t)
	w := armNewWorld(t, ctx, tx)
	armRefused(t, armWrite(t, ctx, tx, w.tenant, armActor(w.manager), armPromote, w.tenant, w.manager), "a branch manager promoting themselves")
	armRefused(t, armWrite(t, ctx, tx, w.tenant, armActor(w.head), armPromote, w.tenant, w.head), "a head-office manager promoting themselves")
	armRefused(t, armWrite(t, ctx, tx, w.tenant, armActor(w.manager),
		`UPDATE admin_users SET role = 'owner' WHERE tenant_id = $1 AND id = ANY ($2)`, w.tenant, []uuid.UUID{w.manager, w.peer}),
		"one statement promoting the actor and a peer")
	for _, id := range []uuid.UUID{w.manager, w.peer, w.head} {
		var role string
		if err := tx.QueryRow(ctx, `SELECT role FROM admin_users WHERE id = $1`, id).Scan(&role); err != nil || role != "manager" {
			t.Errorf("after the refusals a row reads %q (%v), want manager", role, err)
		}
	}
}

// TestScopeArms_TheLaunderingSequenceStopsAtItsFirstStep: promote-then-demote (role 'owner', then
// 'manager') would leave a branch manager 'all' (follows_role writes 'all' on the promotion and keeps it on
// the demotion); with a non-owner's marker the first step is refused and the row stays 'locations'.
func TestScopeArms_TheLaunderingSequenceStopsAtItsFirstStep(t *testing.T) {
	ctx, tx := opTx(t)
	w := armNewWorld(t, ctx, tx)
	armRefused(t, armWrite(t, ctx, tx, w.tenant, armActor(w.peer), armPromote, w.tenant, w.manager), "the promotion of the laundering")
	if err := armWrite(t, ctx, tx, w.tenant, armActor(w.peer), `UPDATE admin_users SET role = 'manager' WHERE tenant_id = $1 AND id = $2`, w.tenant, w.manager); err != nil {
		t.Fatalf("the demotion (a no-op on a manager): %v", err)
	}
	if mode, _ := asMode(t, ctx, tx, w.manager); mode != ScopeModeLocations {
		t.Errorf("after the laundering attempt the manager reads %s, want locations", mode)
	}
	if got := asRead(t, ctx, tx, w.tenant, w.manager); len(got.Locations) != 1 || got.Locations[0] != w.locA {
		t.Errorf("after the laundering attempt the scope reads %v, want the one venue", got.Locations)
	}
}

// TestScopeArms_TheScopeArmWantsItsWriterAsTheOwnerActor: a scope row is refused with no marker, an empty
// one and a manager's; with an owner's it goes through when the row names that owner as its writer, and
// is refused when it names another owner -- even an owner who can sign in.
func TestScopeArms_TheScopeArmWantsItsWriterAsTheOwnerActor(t *testing.T) {
	ctx, tx := opTx(t)
	w := armNewWorld(t, ctx, tx)
	for _, c := range []struct {
		what      string
		marker    armMarker
		createdBy uuid.UUID
	}{
		{"no marker", armNone, w.owner},
		{"an empty marker", armMarker{set: true}, w.owner},
		{"a manager as the actor and the writer", armActor(w.peer), w.peer},
		{"an owner as the actor, another owner as the writer", armActor(w.owner), w.owner2},
	} {
		armRefused(t, armWrite(t, ctx, tx, w.tenant, c.marker, armScopeIn, w.tenant, w.manager, w.locB, c.createdBy), "a scope row with "+c.what)
	}
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		if err := armWrite(t, ctx, sp, w.tenant, armActor(w.owner), armScopeIn, w.tenant, w.manager, w.locB, w.owner); err != nil {
			t.Fatalf("CONTROL: a scope row written by the marked owner: %v", err)
		}
	})
}

// TestScopeArms_NothingElseNeedsTheMarker: the writes that do not widen go through with no marker -- a
// password, a status, the sign-in stamp, 'all' -> 'locations', a scope row's DELETE, a demotion -- and the
// identity definer's revival (TestAdminScope_AnInvitationTakesARefusedManagerBackWithAnEmptyScope and
// TestAdminScope_UnlinkAndRelinkBringAManagerBackWithAnEmptyScope run beside the arms).
func TestScopeArms_NothingElseNeedsTheMarker(t *testing.T) {
	ctx, tx := opTx(t)
	w := armNewWorld(t, ctx, tx)
	for _, c := range []struct {
		what string
		sql  string
		args []any
	}{
		{"a password", `UPDATE admin_users SET password_hash = $3 WHERE tenant_id = $1 AND id = $2`, []any{w.tenant, w.manager, opFakeDigest("b")}},
		{"a status", `UPDATE admin_users SET status = 'disabled' WHERE tenant_id = $1 AND id = $2`, []any{w.tenant, w.peer}},
		{"the sign-in stamp", `UPDATE admin_users SET last_login_at = now() WHERE tenant_id = $1 AND id = $2`, []any{w.tenant, w.owner}},
		{"all -> locations", `UPDATE admin_users SET scope_mode = 'locations' WHERE tenant_id = $1 AND id = $2`, []any{w.tenant, w.head}},
		{"a scope row's delete", `DELETE FROM admin_user_scopes WHERE tenant_id = $1 AND admin_user_id = $2`, []any{w.tenant, w.manager}},
		{"a demotion", `UPDATE admin_users SET role = 'manager' WHERE tenant_id = $1 AND id = $2`, []any{w.tenant, w.owner2}},
	} {
		if err := armWrite(t, ctx, tx, w.tenant, armNone, c.sql, c.args...); err != nil {
			t.Errorf("%s with no marker: %v", c.what, err)
		}
	}
}

// armFunction is one of 00126's two CREATE FUNCTION statements, as the file holds it.
func armFunction(t *testing.T, name string) string {
	t.Helper()
	up, _ := opMigrationSections(t, asArmsFile)
	start := strings.Index(up, "CREATE FUNCTION public."+name+"()")
	if start < 0 {
		t.Fatalf("PREMISE: 00126 has no function %s", name)
	}
	end := strings.Index(up[start:], "$$;")
	if end < 0 {
		t.Fatalf("PREMISE: %s has no end", name)
	}
	return up[start : start+end+len("$$;")]
}

// armMutate replaces old with new in fn (exactly once) and returns a CREATE OR REPLACE.
func armMutate(t *testing.T, fn, old, new string) string {
	t.Helper()
	if strings.Count(fn, old) != 1 {
		t.Fatalf("PREMISE: the mutation's text occurs %d times, want once: %q", strings.Count(fn, old), old)
	}
	return strings.Replace(strings.Replace(fn, old, new, 1), "CREATE FUNCTION", "CREATE OR REPLACE FUNCTION", 1)
}

// TestScopeArms_EveryArmAndConditionHasAProbeThatBites is the mutation set, run in the test: each mutant
// -- an arm dropped, a condition cut, the role half taken out of the WHEN, the admin_users arm written as
// M17-03 first drafted it (BEFORE UPDATE OF scope_mode) -- is applied in a savepoint, and the probe the
// tests above refuse goes through under it. So each of those refusals is the arm's, and each test above
// turns red under its mutant.
func TestScopeArms_EveryArmAndConditionHasAProbeThatBites(t *testing.T) {
	ctx, tx := opTx(t)
	lockForDowns(t, ctx, tx, []string{"admin_user_scopes", "admin_users"})
	w := armNewWorld(t, ctx, tx)
	users := armFunction(t, "admin_users_widening_needs_an_owner")
	scopes := armFunction(t, "admin_user_scopes_need_an_owner")
	for _, m := range []struct {
		what   string
		mutant []string
		probe  func(sp pgx.Tx) error
	}{
		{"the admin_users arm dropped",
			[]string{`DROP TRIGGER admin_users_widening_needs_an_owner ON admin_users`},
			func(sp pgx.Tx) error { return armWrite(t, ctx, sp, w.tenant, armNone, armToAll, w.tenant, w.manager) }},
		{"the owners condition cut",
			[]string{armMutate(t, users, `       OR NOT EXISTS (SELECT 1 FROM public.resolve_admin_owners_by_tenant(NEW.tenant_id) AS o
                       WHERE o.admin_user_id = v_actor) THEN`, ` THEN`)},
			func(sp pgx.Tx) error {
				return armWrite(t, ctx, sp, w.tenant, armActor(w.peer), armToAll, w.tenant, w.manager)
			}},
		{"the NEW.id condition cut",
			[]string{armMutate(t, users, `    IF v_actor = NEW.id
       OR NOT EXISTS`, `    IF NOT EXISTS`)},
			func(sp pgx.Tx) error {
				return armWrite(t, ctx, sp, w.tenant, armActor(w.manager), armPromote, w.tenant, w.manager)
			}},
		{"the role half taken out of the WHEN",
			[]string{`DROP TRIGGER admin_users_widening_needs_an_owner ON admin_users`,
				`CREATE TRIGGER admin_users_widening_needs_an_owner AFTER UPDATE ON public.admin_users FOR EACH ROW
				 WHEN (OLD.scope_mode = 'locations' AND NEW.scope_mode = 'all') EXECUTE FUNCTION public.admin_users_widening_needs_an_owner()`},
			func(sp pgx.Tx) error {
				return armWrite(t, ctx, sp, w.tenant, armActor(w.head), armPromote, w.tenant, w.head)
			}},
		{"BEFORE UPDATE OF scope_mode instead of AFTER with no column list",
			[]string{`DROP TRIGGER admin_users_widening_needs_an_owner ON admin_users`,
				armMutate(t, strings.Replace(users, "RETURN NULL;", "RETURN NEW;", 1), `IF TG_WHEN <> 'AFTER' OR`, `IF`),
				`CREATE TRIGGER admin_users_widening_needs_an_owner BEFORE UPDATE OF scope_mode ON public.admin_users FOR EACH ROW
				 WHEN ((OLD.scope_mode = 'locations' AND NEW.scope_mode = 'all') OR (OLD.role <> 'owner' AND NEW.role = 'owner'))
				 EXECUTE FUNCTION public.admin_users_widening_needs_an_owner()`},
			func(sp pgx.Tx) error { return armWrite(t, ctx, sp, w.tenant, armNone, armPromote, w.tenant, w.manager) }},
		{"the scope arm dropped",
			[]string{`DROP TRIGGER admin_user_scopes_need_an_owner ON admin_user_scopes`},
			func(sp pgx.Tx) error {
				return armWrite(t, ctx, sp, w.tenant, armNone, armScopeIn, w.tenant, w.manager, w.locB, w.owner)
			}},
		{"the writer condition cut",
			[]string{armMutate(t, scopes, `    IF NEW.created_by IS DISTINCT FROM v_actor
       OR NOT EXISTS`, `    IF NOT EXISTS`)},
			func(sp pgx.Tx) error {
				return armWrite(t, ctx, sp, w.tenant, armActor(w.owner), armScopeIn, w.tenant, w.manager, w.locB, w.owner2)
			}},
		{"the scope arm's owners condition cut",
			[]string{armMutate(t, scopes, `       OR NOT EXISTS (SELECT 1 FROM public.resolve_admin_owners_by_tenant(NEW.tenant_id) AS o
                       WHERE o.admin_user_id = v_actor) THEN`, ` THEN`)},
			func(sp pgx.Tx) error {
				return armWrite(t, ctx, sp, w.tenant, armActor(w.peer), armScopeIn, w.tenant, w.manager, w.locB, w.peer)
			}},
	} {
		t.Run(m.what, func(t *testing.T) {
			aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
				for _, s := range m.mutant {
					aiExec(t, ctx, sp, s)
				}
				if err := m.probe(sp); err != nil {
					t.Fatalf("under the mutant the probe is still refused (%v): the test above it would not turn red", err)
				}
			})
		})
	}
}

// TestScopeArms_TheMaintenancePathDisablesOneArmAndChecksItIsBack: the card's named maintenance path
// (deploy/README.md, "Kapsam kolları — bakım yolu"): in one transaction the owner disables the one arm,
// widens by hand, enables it and checks pg_trigger.tgenabled = 'O' before COMMIT -- the check passes; with
// the ENABLE forgotten, the check refuses (so a forgotten arm cannot be committed off).
func TestScopeArms_TheMaintenancePathDisablesOneArmAndChecksItIsBack(t *testing.T) {
	ctx, tx := opTx(t)
	lockForDowns(t, ctx, tx, []string{"admin_users"})
	w := armNewWorld(t, ctx, tx)
	const check = `DO $$ BEGIN
	    IF (SELECT tgenabled FROM pg_catalog.pg_trigger WHERE tgrelid = 'public.admin_users'::pg_catalog.regclass
	         AND tgname = 'admin_users_widening_needs_an_owner') IS DISTINCT FROM 'O' THEN
	        RAISE EXCEPTION 'admin_users_widening_needs_an_owner is not enabled; nothing is committed';
	    END IF;
	END $$`
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		aiExec(t, ctx, sp, `ALTER TABLE public.admin_users DISABLE TRIGGER admin_users_widening_needs_an_owner`)
		aiExec(t, ctx, sp, `UPDATE public.admin_users SET scope_mode = 'all' WHERE id = $1`, w.manager)
		aiExec(t, ctx, sp, `ALTER TABLE public.admin_users ENABLE TRIGGER admin_users_widening_needs_an_owner`)
		aiExec(t, ctx, sp, check)
		if mode, _ := asMode(t, ctx, sp, w.manager); mode != ScopeModeAll {
			t.Errorf("the maintenance write left the row %s", mode)
		}
	})
	aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
		aiExec(t, ctx, sp, `ALTER TABLE public.admin_users DISABLE TRIGGER admin_users_widening_needs_an_owner`)
		if err := opTry(t, ctx, sp, check); err == nil {
			t.Error("the check passed with the arm left disabled")
		}
	})
}

// TestScopeArms00126_TheUpRefusesAStandingMarker (1st audit round): a role default (ALTER ROLE tappa_app SET
// tappa.admin_actor) or a database default (ALTER DATABASE ... SET tappa.admin_actor_source) would hand every
// session a standing marker and the arms would read it as the transaction's -- fail-open. With either in
// pg_db_role_setting, 00126's Up refuses (55000, its own sentence) and changes nothing; with neither (the
// CONTROL) it creates the two arms.
func TestScopeArms00126_TheUpRefusesAStandingMarker(t *testing.T) {
	ctx, tx := opTx(t)
	lockForDowns(t, ctx, tx, []string{"admin_user_scopes", "admin_users"})
	asWithoutTheArms(t, ctx, tx)
	up, _ := opMigrationSections(t, asArmsFile)
	for _, c := range []struct{ what, setup string }{
		{"a role default of the actor", `ALTER ROLE tappa_app SET tappa.admin_actor = '00000000-0000-0000-0000-000000000001'`},
		{"a database default of the source", `DO $d$ BEGIN EXECUTE format('ALTER DATABASE %I SET tappa.admin_actor_source = %L', current_database(), 'api'); END $d$`},
		{"a role default of the actor, upper case", `ALTER ROLE tappa_app SET "TAPPA.ADMIN_ACTOR" = 'x'`},
	} {
		t.Run(c.what, func(t *testing.T) {
			aiSavepoint(t, ctx, tx, func(sp pgx.Tx) {
				aiExec(t, ctx, sp, c.setup)
				err := holdingNestedRun(t, ctx, sp, up)
				var pg *pgconn.PgError
				if !errors.As(err, &pg) || pg.Code != sqlstatePrerequisiteState || !strings.Contains(pg.Message, "migration 00126 (M17-05): a role or database default") {
					t.Fatalf("the Up beside %s = %v, want its 55000", c.what, err)
				}
			})
		})
	}
	opRunSection(t, ctx, tx, up, "00126 Up (CONTROL: no standing marker)")
	if opInt(t, ctx, tx, `SELECT count(*) FROM pg_trigger WHERE tgname IN ('admin_users_widening_needs_an_owner', 'admin_user_scopes_need_an_owner')`) != 2 {
		t.Error("CONTROL: the Up did not create the two arms")
	}
}
