package tenant

// owncard_db_test.go -- M17-49 (ADR 0037 T148-1; docs/plan/m17-ik.md M17-49, "öz-kart kemeri" and the M17-05
// hand-off note): every writer of a protected card field names its actor in its own transaction, and the
// database's belt (migration 00132) then refuses a LINKED manager's write of their own row. Here through the
// domain's own writers -- the card's employment fields (SetEmployment), the dated pay type (SetPayType) and the
// person's business-day cutoff (DayCutoffs.Set, marked since M17-49) -- against real Postgres. The belt's
// direct-statement tests (the domain gate bypassed) are internal/db's managerlink_test.go.
//
// The fixtures are committed (the staff fixture's shape): the link is written by tappa_app in the business's
// context, which its table-level grant allows (ADR 0037 §4: no column list) and which leaves the link's trail row.

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/test/fixtures"
)

// ownCardManager inserts an active manager login of tenantID ('all' mode) and links employee to it.
func ownCardManager(t *testing.T, f *staffFixture, tenantID, employee uuid.UUID) uuid.UUID {
	t.Helper()
	id := uuid.New()
	err := f.data.WithTenant(context.Background(), tenantID, func(ctx context.Context, tx pgx.Tx) error {
		if _, e := tx.Exec(ctx, `INSERT INTO admin_users (id, tenant_id, full_name, email, password_hash, role)
		                         VALUES ($1, $2, 'own-card manager', $3, $4, 'manager')`,
			id, tenantID, "own-card-"+id.String()+"@iso.example", fixtures.UnusablePasswordHash); e != nil {
			return e
		}
		// The link is the owner's act (M17-51, 00135): the business's owner marks the transaction first.
		owner := f.actorID
		if tenantID == f.foreignTenant {
			owner = f.foreignActorID
		}
		if e := newTestCardActor(tenantID, owner).Mark(ctx, tx); e != nil {
			return e
		}
		_, e := tx.Exec(ctx, `UPDATE employees SET admin_user_id = $2 WHERE tenant_id = $3 AND id = $1`, employee, id, tenantID)
		return e
	})
	if err != nil {
		t.Fatalf("the linked manager: %v", err)
	}
	return id
}

// ownCardRefused fails unless err carries 00132's refusal of a manager's own protected field (42501).
func ownCardRefused(t *testing.T, err error, msg, what string) {
	t.Helper()
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != "42501" || !strings.Contains(pg.Message, msg) {
		t.Errorf("%s: %v, want the belt's 42501 %q", what, err, msg)
	}
	// The writer names the refusal (ownCardBelt): without the name the panel cannot tell it from a failure.
	if !errors.Is(err, ErrOwnCardField) {
		t.Errorf("%s: %v is not named ErrOwnCardField", what, err)
	}
}

// TestOwnCardDB_TheCardWritersAreBeltedForTheLinkedManager: a manager login linked to the fixture's employee
// changes that row's employment fields (SetEmployment) and pay type (SetPayType) -- both refused by the belt and
// nothing written; the owner's same writes pass; the linked manager's write of ANOTHER person's card passes; and
// the linked manager editing only a field outside the protected list (the position) on their own card passes --
// the belt counts a field only when it really changes (SetEmployment writes every card column on each save) --
// while the same save with only the standard day changed is refused: standard_hours_per_day is on the list since
// the user's decision of 2026-12-12, and SetEmployment (SetEmployeeEmployment) is its one writer.
func TestOwnCardDB_TheCardWritersAreBeltedForTheLinkedManager(t *testing.T) {
	f := newStaffFixture(t)
	ctx := context.Background()
	manager := ownCardManager(t, f, f.tenantID, f.employeeID)
	mActor := newTestCardActor(f.tenantID, manager)
	hire := time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC)
	card := Employment{HireDate: &hire, FixedHours: "20", StandardHoursPerDay: "8", DefaultPayType: PayHourly}

	_, err := f.staff.SetEmployment(ctx, mActor, f.employeeID, card)
	ownCardRefused(t, err, "cannot change the protected card fields of their own employee row", "the linked manager's own hire date")
	_, err = f.staff.SetPayType(ctx, mActor, f.employeeID, PayMonthly, hire)
	ownCardRefused(t, err, "cannot change the pay periods of their own employee row", "the linked manager's own pay type")
	if got, err := f.staff.Employment(ctx, f.tenantID, f.employeeID); err != nil || got.HireDate != nil {
		t.Fatalf("after the refusals the card reads %+v (%v), want nothing written", got, err)
	}

	if _, err := f.staff.SetEmployment(ctx, f.actor(), f.employeeID, card); err != nil {
		t.Fatalf("CONTROL: the owner's write of the manager's card: %v", err)
	}
	if _, err := f.staff.SetPayType(ctx, f.actor(), f.employeeID, PayMonthly, hire); err != nil {
		t.Fatalf("CONTROL: the owner's pay type of the manager's card: %v", err)
	}
	other := uuid.New()
	if err := f.data.WithTenant(ctx, f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		_, e := tx.Exec(ctx, `INSERT INTO employees (id, tenant_id, location_id, full_name, status, invited_at)
		                      VALUES ($1, $2, $3, 'Own-card other', 'active', now())`, other, f.tenantID, f.locationID)
		return e
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.staff.SetEmployment(ctx, mActor, other, card); err != nil {
		t.Errorf("CONTROL: the linked manager's write of another person's card: %v", err)
	}
	if _, err := f.staff.SetPayType(ctx, mActor, other, PayDaily, hire); err != nil {
		t.Errorf("CONTROL: the linked manager's pay type of another person: %v", err)
	}

	position, err := f.staff.CreatePosition(ctx, f.actor(), "Own-card cook "+uuid.NewString()[:8])
	if err != nil {
		t.Fatal(err)
	}
	same := card
	same.PositionID = &position
	if _, err := f.staff.SetEmployment(ctx, mActor, f.employeeID, same); err != nil {
		t.Errorf("the linked manager's own position, no protected field changed: %v", err)
	}
	standard := same
	standard.StandardHoursPerDay = "7.5"
	_, err = f.staff.SetEmployment(ctx, mActor, f.employeeID, standard)
	ownCardRefused(t, err, "cannot change the protected card fields of their own employee row", "the linked manager's own standard day")
	if _, err := f.staff.SetEmployment(ctx, f.actor(), f.employeeID, standard); err != nil {
		t.Errorf("CONTROL: the owner's write of the manager's standard day: %v", err)
	}
}

// TestOwnCardDB_APersonsCutoffIsMarkedAndBelted (the M17-05 hand-off note: the person's cutoff writer did not
// call Actor.Mark): a person-level cutoff write needs a verified actor of the command's business -- none, or one
// of another business, is ErrNoCardActor and writes nothing -- and the linked manager's own cutoff is refused,
// named ErrOwnCardField, with nothing written. Since M17-28 (choice 10) Set's own Go gate refuses it before any
// write, so 00132's and 00145's belts are the second layer Set no longer reaches (their direct-statement tests
// are internal/db's). CONTROLS: the owner's write of it passes; and since M17-28 every level writes a dated row
// naming its actor, so a venue's cutoff with no actor is ErrNoCardActor too and the owner's passes.
func TestOwnCardDB_APersonsCutoffIsMarkedAndBelted(t *testing.T) {
	f := newStaffFixture(t)
	ctx := context.Background()
	manager := ownCardManager(t, f, f.tenantID, f.employeeID)
	dir, err := NewDirectory(f.data, nil)
	if err != nil {
		t.Fatal(err)
	}
	cutoffs, err := NewDayCutoffs(f.data, f.trail, dir, f.staff.log)
	if err != nil {
		t.Fatal(err)
	}
	six := 6 * time.Hour
	set := func(level CutoffLevel, subject, actorID uuid.UUID, actor CardActor) error {
		v, err := cutoffs.Version(ctx, f.tenantID, level, subject)
		if err != nil {
			return err
		}
		_, err = cutoffs.Set(ctx, SetCutoffCommand{TenantID: f.tenantID, ActorID: actorID, Actor: actor, Level: level,
			SubjectID: subject, Value: &six, ExpectedVersion: v})
		return err
	}
	for _, c := range []struct {
		what  string
		actor CardActor
	}{
		{"no actor", nil},
		{"another business's actor", newTestCardActor(f.foreignTenant, f.actorID)},
		{"an actor that is not the command's", newTestCardActor(f.tenantID, f.foreignActorID)},
	} {
		if err := set(CutoffPerson, f.employeeID, f.actorID, c.actor); !errors.Is(err, ErrNoCardActor) {
			t.Errorf("a person's cutoff with %s: %v, want ErrNoCardActor", c.what, err)
		}
	}
	// What a refused write would have left: the person's column (the mirror) and their dated rows.
	written := func() (column *string, dated int) {
		t.Helper()
		if err := f.data.WithTenant(ctx, f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
			if err := tx.QueryRow(ctx, `SELECT to_char(day_cutoff, 'HH24:MI') FROM employees WHERE tenant_id = $1 AND id = $2`,
				f.tenantID, f.employeeID).Scan(&column); err != nil {
				return err
			}
			return tx.QueryRow(ctx, `SELECT count(*) FROM employee_day_cutoff_history WHERE tenant_id = $1 AND employee_id = $2`,
				f.tenantID, f.employeeID).Scan(&dated)
		}); err != nil {
			t.Fatal(err)
		}
		return column, dated
	}
	columnBefore, datedBefore := written()
	if err := set(CutoffPerson, f.employeeID, manager, newTestCardActor(f.tenantID, manager)); !errors.Is(err, ErrOwnCardField) {
		t.Errorf("the linked manager's own cutoff: %v, want ErrOwnCardField", err)
	}
	if column, dated := written(); (column == nil) != (columnBefore == nil) || (column != nil && *column != *columnBefore) || dated != datedBefore {
		t.Errorf("the linked manager's refused cutoff wrote: column %v -> %v, dated rows %d -> %d", columnBefore, column, datedBefore, dated)
	}
	if err := set(CutoffPerson, f.employeeID, f.actorID, f.actor()); err != nil {
		t.Errorf("CONTROL: the owner's write of the manager's cutoff: %v", err)
	}
	if column, dated := written(); column == nil || *column != "06:00" || dated != datedBefore+1 {
		t.Errorf("CONTROL: the owner's write left column %v and %d dated row(s), want 06:00 and %d", column, dated, datedBefore+1)
	}
	if err := set(CutoffBranch, f.locationID, f.actorID, nil); !errors.Is(err, ErrNoCardActor) {
		t.Errorf("a venue's cutoff with no actor: %v, want ErrNoCardActor (M17-28: every level dates a row naming its actor)", err)
	}
	if err := set(CutoffBranch, f.locationID, f.actorID, f.actor()); err != nil {
		t.Errorf("CONTROL: the owner's write of a venue's cutoff: %v", err)
	}
}
