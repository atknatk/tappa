package tenant

// retention_db_test.go -- Q13 step S7: the owner's "anonymise people past retention", through the domain, against real
// Postgres. The page's count reaches the archived people whose last working day is before the cutoff and nobody else
// (not one inside the period, not an undated archive -- U7 --, not an active person, not another business's); the
// press anonymises exactly them through the card's own write (a linked row's link cleared under the owner's mark), keeps
// their records, writes each person's own trail row and one summary of counts; the refusals write nothing.

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/domain/workweek"
)

const rtAfterDays = 30

// rtPerson writes one archived person of the fixture's business, its last working day ago days before today (-1: none).
func (f *staffFixture) rtPerson(t *testing.T, tenantID, venue uuid.UUID, ago int) uuid.UUID {
	t.Helper()
	id := uuid.New()
	var term any
	if ago >= 0 {
		term = time.Now().UTC().AddDate(0, 0, -ago).Format("2006-01-02")
	}
	f.exec(t, tenantID, `INSERT INTO employees (id, tenant_id, location_id, full_name, status, invited_at, activated_at,
	                                            deactivated_at, termination_date)
	                     VALUES ($1, $2, $3, 'S7 Gone Person', 'deactivated', now(), now(), now(), $4::date)`,
		id, tenantID, venue, term)
	return id
}

func (f *staffFixture) rtPress(actor uuid.UUID, typed string) (RetentionDone, error) {
	return f.staff.AnonymisePastRetention(context.Background(), RetentionCommand{
		TenantID: f.tenantID, ActorID: actor, Actor: newTestCardActor(f.tenantID, actor), AfterDays: rtAfterDays,
		ConfirmCount: typed, Placeholder: anPlaceholder,
	})
}

// rtWorld is one business with three people past the period (one linked to a manager login, one with a time record),
// one inside it, one undated archive, one active person -- and another business's person past the period.
type rtWorld struct {
	past                         [3]uuid.UUID
	inside, undated, active, mgr uuid.UUID
	foreign                      uuid.UUID
}

func (f *staffFixture) rtSeed(t *testing.T) rtWorld {
	t.Helper()
	var w rtWorld
	w.past[0] = f.rtPerson(t, f.tenantID, f.locationID, 400)
	w.past[1] = f.rtPerson(t, f.tenantID, f.locationID, rtAfterDays+10)
	// The linked one: linked while active (a link press refuses an archived row), then archived by the owner with a
	// last working day before the cutoff.
	w.past[2] = f.newEmployee(t)
	w.mgr = f.mlAdmin(t, "manager")
	if err := f.mlLink(f.actorID, w.past[2], w.mgr); err != nil {
		t.Fatalf("PREMISE: the owner links the row: %v", err)
	}
	last := workweek.DateIn(time.Now(), time.UTC).AddDays(-(rtAfterDays + 5))
	if _, err := f.staff.Deactivate(context.Background(), DeactivateCommand{
		TenantID: f.tenantID, EmployeeID: w.past[2], ActorID: f.actorID, Actor: f.actor(), TerminationDate: &last,
	}); err != nil {
		t.Fatalf("PREMISE: archive the linked row: %v", err)
	}
	f.exec(t, f.tenantID, `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type)
	                       VALUES ($1, $2, $3, now() - interval '400 days', 'ok', 'qr', 'in')`, f.tenantID, w.past[0], f.locationID)
	w.inside = f.rtPerson(t, f.tenantID, f.locationID, rtAfterDays-10)
	w.undated = f.rtPerson(t, f.tenantID, f.locationID, -1)
	w.active = f.newEmployee(t)
	w.foreign = f.rtPerson(t, f.foreignTenant, f.foreignVenue, 400)
	return w
}

// TestRetentionDB_TheReachIsThePeoplePastTheCutoff: the page's figures.
func TestRetentionDB_TheReachIsThePeoplePastTheCutoff(t *testing.T) {
	f := newStaffFixture(t)
	f.rtSeed(t)
	ctx := context.Background()
	for _, d := range []int{0, -1, 36501} {
		if _, err := f.staff.RetentionReach(ctx, f.tenantID, d); !errors.Is(err, ErrRetentionPeriod) {
			t.Errorf("a period of %d days answered %v, want ErrRetentionPeriod", d, err)
		}
	}
	got, err := f.staff.RetentionReach(ctx, f.tenantID, rtAfterDays)
	if err != nil {
		t.Fatalf("RetentionReach: %v", err)
	}
	if got.Eligible != 3 || got.Undated != 1 || got.AtPartnerSites {
		t.Errorf("the reach is %+v, want 3 eligible and 1 undated, no partner site", got)
	}
	// A longer period reaches only the one who left 400 days ago.
	if got, err := f.staff.RetentionReach(ctx, f.tenantID, 365); err != nil || got.Eligible != 1 {
		t.Errorf("a 365-day period reaches %+v (%v), want 1", got, err)
	}
}

// TestRetentionDB_TheRefusalsWriteNothing: a stale number, a manager, an empty or signed number, a period of no days --
// each its own error, and no row, personal row or trail row changes.
func TestRetentionDB_TheRefusalsWriteNothing(t *testing.T) {
	f := newStaffFixture(t)
	w := f.rtSeed(t)
	manager := f.mlAdmin(t, "manager")
	before := f.countRows(t, f.tenantID, `SELECT count(*) FROM audit_log WHERE tenant_id = $1`, f.tenantID)
	for _, c := range []struct {
		name  string
		actor uuid.UUID
		typed string
		want  error
	}{
		{"a number that is not the count", f.actorID, "2", ErrRetentionCountMismatch},
		{"an empty number", f.actorID, "  ", ErrRetentionCountMismatch},
		{"a signed number", f.actorID, "+3", ErrRetentionCountMismatch},
		{"a manager", manager, "3", ErrAnonymiseNotPermitted},
	} {
		t.Run(c.name, func(t *testing.T) {
			if _, err := f.rtPress(c.actor, c.typed); !errors.Is(err, c.want) {
				t.Fatalf("answered %v, want %v", err, c.want)
			}
		})
	}
	if _, err := f.staff.AnonymisePastRetention(context.Background(), RetentionCommand{
		TenantID: f.tenantID, ActorID: f.actorID, Actor: f.actor(), AfterDays: 0, ConfirmCount: "3", Placeholder: anPlaceholder,
	}); !errors.Is(err, ErrRetentionPeriod) {
		t.Errorf("a period of no days answered %v, want ErrRetentionPeriod", err)
	}
	for _, p := range w.past {
		if r := f.anRowOf(t, f.tenantID, p); r.anonymised || r.name == anPlaceholder {
			t.Errorf("a refusal anonymised %s: %+v", p, r)
		}
	}
	if n := f.countRows(t, f.tenantID, `SELECT count(*) FROM audit_log WHERE tenant_id = $1`, f.tenantID); n != before {
		t.Errorf("the refusals wrote %d trail row(s)", n-before)
	}
}

// TestRetentionDB_ThePressAnonymisesThePastAlone: the success, then the second press finds nobody.
func TestRetentionDB_ThePressAnonymisesThePastAlone(t *testing.T) {
	f := newStaffFixture(t)
	w := f.rtSeed(t)
	records := f.anRecords(t, w.past[0])
	if records[0] != 1 {
		t.Fatalf("PREMISE: %d time records, want the one seeded", records[0])
	}
	done, err := f.rtPress(f.actorID, " 3 ")
	if err != nil {
		t.Fatalf("AnonymisePastRetention: %v", err)
	}
	if done != (RetentionDone{Anonymised: 3, Remaining: 0, Undated: 1}) {
		t.Errorf("the press did %+v, want 3 anonymised, 0 remaining, 1 undated", done)
	}
	for _, p := range w.past {
		r := f.anRowOf(t, f.tenantID, p)
		if r.name != anPlaceholder || !r.anonymised || r.link != nil || r.status != statusDeactivated {
			t.Errorf("%s after the press: %+v", p, r)
		}
		if n := f.auditRows(t, f.tenantID, ActionEmployeeAnonymised, p); n != 1 {
			t.Errorf("%s has %d employee.anonymised rows, want its own one", p, n)
		}
		detail, actor := f.auditDetail(t, f.tenantID, ActionEmployeeAnonymised, p)
		if actor == nil || *actor != f.actorID || !strings.Contains(detail, `"trigger": "`+RetentionTriggerOwner+`"`) {
			t.Errorf("%s's trail row is %s by %v", p, detail, actor)
		}
	}
	for name, p := range map[string]uuid.UUID{"inside the period": w.inside, "undated": w.undated, "active": w.active} {
		if r := f.anRowOf(t, f.tenantID, p); r.anonymised || r.name == anPlaceholder {
			t.Errorf("the person %s was anonymised: %+v", name, r)
		}
	}
	if r := f.anRowOf(t, f.foreignTenant, w.foreign); r.anonymised {
		t.Errorf("the other business's person was anonymised: %+v", r)
	}
	if after := f.anRecords(t, w.past[0]); after != records {
		t.Errorf("the records moved: %v -> %v (section 4.3)", records, after)
	}
	// THE SUMMARY: one row, the owner, counts only.
	if n := f.countRows(t, f.tenantID, `SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND action = $2`,
		f.tenantID, ActionRetentionAnonymised); n != 1 {
		t.Fatalf("%d summary rows, want 1", n)
	}
	var detail string
	var actor *uuid.UUID
	if err := f.data.WithTenant(context.Background(), f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT detail::text, actor_id FROM audit_log WHERE tenant_id = $1 AND action = $2`,
			f.tenantID, ActionRetentionAnonymised).Scan(&detail, &actor)
	}); err != nil {
		t.Fatal(err)
	}
	if actor == nil || *actor != f.actorID {
		t.Errorf("the summary's actor is %v", actor)
	}
	for _, want := range []string{`"anonymised": 3`, `"remaining": 0`, `"undated_left_out": 1`, `"trigger": "` + RetentionTriggerOwner + `"`} {
		if !strings.Contains(detail, want) {
			t.Errorf("the summary %s does not carry %s", detail, want)
		}
	}
	for _, p := range append(w.past[:], w.mgr) {
		if strings.Contains(detail, p.String()) {
			t.Errorf("the summary names a person or a login: %s", detail)
		}
	}
	if strings.Contains(detail, "S7 Gone Person") || strings.Contains(detail, strconv.Itoa(rtAfterDays)) {
		t.Errorf("the summary carries a name or the period: %s", detail)
	}
	// A second press: nobody is left, nothing more is written.
	if _, err := f.rtPress(f.actorID, "0"); !errors.Is(err, ErrRetentionNobody) {
		t.Errorf("a second press answered %v, want ErrRetentionNobody", err)
	}
	if n := f.countRows(t, f.tenantID, `SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND action = $2`,
		f.tenantID, ActionRetentionAnonymised); n != 1 {
		t.Errorf("%d summary rows after the second press, want 1", n)
	}
}
