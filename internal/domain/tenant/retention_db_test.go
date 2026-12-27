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
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/test/fixtures"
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
	for _, want := range []string{`"anonymised": 3`, `"remaining": 0`, `"undated_left_out": 1`, `"staff_passwords_removed": 0`,
		`"staff_password_links_removed": 0`, `"trigger": "` + RetentionTriggerOwner + `"`} {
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

// rtJobSummaries reads the job's summary rows' details, in the order they were written.
func (f *staffFixture) rtJobSummaries(t *testing.T) []string {
	t.Helper()
	var out []string
	if err := f.data.WithTenant(context.Background(), f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT detail::text, actor_id IS NULL FROM audit_log
		                            WHERE tenant_id = $1 AND action = $2 AND detail->>'trigger' = $3 ORDER BY at, id`,
			f.tenantID, ActionRetentionAnonymised, RetentionTriggerJob)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var d string
			var noActor bool
			if err := rows.Scan(&d, &noActor); err != nil {
				return err
			}
			if !noActor {
				t.Errorf("a job summary carries an actor: %s", d)
			}
			out = append(out, d)
		}
		return rows.Err()
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

// TestRetentionDB_TheJobLeavesLinkedAndUndatedRows (U6 (b), option A): one batch anonymises the unlinked people past
// the period with no actor, never the one linked to a panel sign-in (its link and name stay; it waits for the owner's
// press) and never an undated archive; the summary holds counts only; a batch with nothing it may take writes nothing.
func TestRetentionDB_TheJobLeavesLinkedAndUndatedRows(t *testing.T) {
	f := newStaffFixture(t)
	w := f.rtSeed(t)
	ctx := context.Background()
	for _, d := range []int{0, -1, 36501} {
		if _, err := f.staff.RetentionJobBatch(ctx, f.tenantID, d, anPlaceholder); !errors.Is(err, ErrRetentionPeriod) {
			t.Errorf("a period of %d days answered %v, want ErrRetentionPeriod", d, err)
		}
	}
	linkedBefore := f.anRowOf(t, f.tenantID, w.past[2])
	if linkedBefore.link == nil {
		t.Fatal("PREMISE: the linked person has no link")
	}
	// S6b: one of them kept an app password and a password link; the job's write removes both and counts them.
	address := "rt-" + w.past[0].String() + "@iso.example"
	f.exec(t, f.tenantID, `INSERT INTO employee_passwords (tenant_id, employee_id, digest, set_email) VALUES ($1, $2, $3, $4)`,
		f.tenantID, w.past[0], fixtures.UnusablePasswordHash, address)
	f.exec(t, f.tenantID, `INSERT INTO employee_password_links (tenant_id, employee_id, token_hash, link_email, expires_at)
	                       VALUES ($1, $2, $3, $4, now() + interval '30 minutes')`, f.tenantID, w.past[0], summaryHex(t), address)
	done, err := f.staff.RetentionJobBatch(ctx, f.tenantID, rtAfterDays, anPlaceholder)
	if err != nil {
		t.Fatalf("RetentionJobBatch: %v", err)
	}
	if done != (RetentionJobDone{Anonymised: 2, Remaining: 1, LinkedLeftOut: 1, Undated: 1}) {
		t.Errorf("the batch did %+v, want 2 anonymised, 1 remaining (the linked one), 1 undated", done)
	}
	for _, p := range w.past[:2] {
		r := f.anRowOf(t, f.tenantID, p)
		if r.name != anPlaceholder || !r.anonymised || r.status != statusDeactivated {
			t.Errorf("%s after the batch: %+v", p, r)
		}
		detail, actor := f.auditDetail(t, f.tenantID, ActionEmployeeAnonymised, p)
		if actor != nil || !strings.Contains(detail, `"trigger": "`+RetentionTriggerJob+`"`) {
			t.Errorf("%s's trail row is %s by %v, want the job's trigger and no actor", p, detail, actor)
		}
	}
	// THE LINKED ROW IS NEVER TOUCHED: name, link and marker as before, and no trail row of its own.
	if r := f.anRowOf(t, f.tenantID, w.past[2]); r.anonymised || r.name == anPlaceholder || r.link == nil ||
		*r.link != *linkedBefore.link {
		t.Errorf("the job touched the linked person: %+v", r)
	}
	if n := f.auditRows(t, f.tenantID, ActionEmployeeAnonymised, w.past[2]); n != 0 {
		t.Errorf("the linked person has %d employee.anonymised rows", n)
	}
	for name, p := range map[string]uuid.UUID{"inside the period": w.inside, "undated": w.undated, "active": w.active} {
		if r := f.anRowOf(t, f.tenantID, p); r.anonymised || r.name == anPlaceholder {
			t.Errorf("the job anonymised the person %s: %+v", name, r)
		}
	}
	if r := f.anRowOf(t, f.foreignTenant, w.foreign); r.anonymised {
		t.Errorf("the job anonymised the other business's person: %+v", r)
	}
	// THE SUMMARY: one row, no actor, counts only.
	sums := f.rtJobSummaries(t)
	if len(sums) != 1 {
		t.Fatalf("%d job summary rows, want 1", len(sums))
	}
	if n := f.countRows(t, f.tenantID, `SELECT (SELECT count(*) FROM employee_passwords WHERE tenant_id = $1 AND employee_id = $2)
	                                          + (SELECT count(*) FROM employee_password_links WHERE tenant_id = $1 AND employee_id = $2)`,
		f.tenantID, w.past[0]); n != 0 {
		t.Errorf("%d app password or link rows are left for the anonymised person", n)
	}
	if detail, _ := f.auditDetail(t, f.tenantID, ActionEmployeeAnonymised, w.past[0]); !strings.Contains(detail, `"staff_passwords_removed": 1`) ||
		!strings.Contains(detail, `"staff_password_links_removed": 1`) {
		t.Errorf("the person's trail row does not count the app password and link: %s", detail)
	}
	if strings.Contains(sums[0], address) {
		t.Errorf("the summary carries an address: %s", sums[0])
	}
	for _, want := range []string{`"anonymised": 2`, `"remaining": 1`, `"linked_left_out": 1`, `"undated_left_out": 1`,
		`"staff_passwords_removed": 1`, `"staff_password_links_removed": 1`, `"trigger": "` + RetentionTriggerJob + `"`} {
		if !strings.Contains(sums[0], want) {
			t.Errorf("the summary %s does not carry %s", sums[0], want)
		}
	}
	for _, p := range append(w.past[:], w.mgr, w.undated, w.inside) {
		if strings.Contains(sums[0], p.String()) {
			t.Errorf("the summary names a person or a login: %s", sums[0])
		}
	}
	if strings.Contains(sums[0], "S7 Gone Person") || strings.Contains(sums[0], strconv.Itoa(rtAfterDays)) {
		t.Errorf("the summary carries a name or the period: %s", sums[0])
	}
	// A second batch: only the linked row is left; nothing is taken and nothing is written.
	before := f.countRows(t, f.tenantID, `SELECT count(*) FROM audit_log WHERE tenant_id = $1`, f.tenantID)
	again, err := f.staff.RetentionJobBatch(ctx, f.tenantID, rtAfterDays, anPlaceholder)
	if err != nil {
		t.Fatalf("the second batch: %v", err)
	}
	if again != (RetentionJobDone{Remaining: 1, LinkedLeftOut: 1, Undated: 1}) {
		t.Errorf("the second batch did %+v, want nothing taken, the linked one and the undated one left", again)
	}
	if n := f.countRows(t, f.tenantID, `SELECT count(*) FROM audit_log WHERE tenant_id = $1`, f.tenantID); n != before {
		t.Errorf("a batch that took nobody wrote %d trail row(s)", n-before)
	}
	// The owner's press still reaches the linked one afterwards.
	if done, err := f.rtPress(f.actorID, "1"); err != nil || done.Anonymised != 1 {
		t.Errorf("the owner's press after the job: %+v, %v", done, err)
	}
}

// TestRetentionDB_TwoReplicasNeverTakeOnePersonTwice: two runners at once over more than one batch of people, each
// looping as cmd/tappa's run does (until a batch comes back short). Every person is anonymised exactly once -- one
// trail row each -- and the summaries add up to the people.
func TestRetentionDB_TwoReplicasNeverTakeOnePersonTwice(t *testing.T) {
	f := newStaffFixture(t)
	const people = RetentionBatch + RetentionBatch/2
	ids := make([]uuid.UUID, 0, people)
	for range people {
		ids = append(ids, f.rtPerson(t, f.tenantID, f.locationID, rtAfterDays+5))
	}
	ctx := context.Background()
	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		total int
		errs  []error
	)
	start := make(chan struct{})
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for {
				done, err := f.staff.RetentionJobBatch(ctx, f.tenantID, rtAfterDays, anPlaceholder)
				mu.Lock()
				if err != nil {
					errs = append(errs, err)
				}
				total += done.Anonymised
				mu.Unlock()
				if err != nil || done.Anonymised < RetentionBatch {
					return
				}
			}
		}()
	}
	close(start)
	wg.Wait()
	if len(errs) > 0 {
		t.Fatalf("the runners failed: %v", errs)
	}
	if total != people {
		t.Errorf("the runners anonymised %d people in all, want %d", total, people)
	}
	if n := f.countRows(t, f.tenantID, `SELECT count(*) FROM employees WHERE tenant_id = $1 AND anonymised_at IS NOT NULL`,
		f.tenantID); n != people {
		t.Errorf("%d rows are anonymised, want %d", n, people)
	}
	if n := f.countRows(t, f.tenantID, `SELECT count(*) FROM (SELECT target FROM audit_log
	                                     WHERE tenant_id = $1 AND action = $2 GROUP BY target HAVING count(*) > 1) d`,
		f.tenantID, ActionEmployeeAnonymised); n != 0 {
		t.Errorf("%d people have more than one employee.anonymised row", n)
	}
	for _, p := range ids {
		if n := f.auditRows(t, f.tenantID, ActionEmployeeAnonymised, p); n != 1 {
			t.Errorf("%s has %d employee.anonymised rows, want 1", p, n)
		}
	}
	if n := f.countRows(t, f.tenantID, `SELECT coalesce(sum((detail->>'anonymised')::int), 0)::int FROM audit_log
	                                     WHERE tenant_id = $1 AND action = $2`, f.tenantID, ActionRetentionAnonymised); n != people {
		t.Errorf("the summaries add up to %d, want %d", n, people)
	}
}
