package tenant

// anonymise_db_test.go -- Q13 step S6: the owner's "anonymise this person", through the domain, against real Postgres.
// The refusals (an active person, nobody, a second press, a typed name that is not the card's, a manager, the linked
// manager's own row, another business's person) write nothing; the success clears every K6 field and the employee
// row's identifiers, cuts the old bonds, clears the link without touching admin_users, keeps the time and leave records
// to the row, and writes one trail row of field names and counts -- no value.

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const anPlaceholder = "Anonymised person"

func (f *staffFixture) anonymise(actor uuid.UUID, person uuid.UUID, typed string) (Anonymised, error) {
	return f.staff.Anonymise(context.Background(), AnonymiseCommand{
		TenantID: f.tenantID, EmployeeID: person, ActorID: actor, Actor: newTestCardActor(f.tenantID, actor),
		ConfirmName: typed, Placeholder: anPlaceholder,
	})
}

// anRow is the employee row's identifiers and marker, read in the business's own context.
type anRow struct {
	name                                      string
	first, last, email, code, role, ref, link *string
	status                                    string
	anonymised                                bool
}

func (f *staffFixture) anRowOf(t *testing.T, tenantID, person uuid.UUID) anRow {
	t.Helper()
	var r anRow
	if err := f.data.WithTenant(context.Background(), tenantID, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT full_name, first_name, last_name, email, employee_code, role, external_ref,
		                                admin_user_id::text, status, anonymised_at IS NOT NULL
		                         FROM employees WHERE tenant_id = $1 AND id = $2`, tenantID, person).
			Scan(&r.name, &r.first, &r.last, &r.email, &r.code, &r.role, &r.ref, &r.link, &r.status, &r.anonymised)
	}); err != nil {
		t.Fatalf("read the employee row: %v", err)
	}
	return r
}

// anRecords counts what the step must not touch: the person's time records, punch events, leave records and steps.
func (f *staffFixture) anRecords(t *testing.T, person uuid.UUID) [4]int {
	t.Helper()
	q := func(sql string) int { return f.countRows(t, f.tenantID, sql, f.tenantID, person) }
	return [4]int{
		q(`SELECT count(*) FROM transactions WHERE tenant_id = $1 AND employee_id = $2`),
		q(`SELECT count(*) FROM punch_events WHERE tenant_id = $1 AND employee_id = $2`),
		q(`SELECT count(*) FROM leave_records WHERE tenant_id = $1 AND employee_id = $2`),
		q(`SELECT count(*) FROM leave_steps s JOIN leave_records r ON r.tenant_id = s.tenant_id AND r.id = s.record_id
		   WHERE s.tenant_id = $1 AND r.employee_id = $2`),
	}
}

// anSeed gives the fixture's employee every identifier and every K6 field, a time record, and the bonds an unarchive
// cuts. The caller links and archives (a link press refuses an archived row).
func (f *staffFixture) anSeed(t *testing.T) {
	t.Helper()
	f.exec(t, f.tenantID, `UPDATE employees SET email = $3, first_name = 'Maria', last_name = 'Borg', employee_code = 'E-0042',
	                       role = 'Cook' WHERE tenant_id = $1 AND id = $2`,
		f.tenantID, f.employeeID, "anon-"+f.employeeID.String()+"@iso.example")
	str := func(s string) *string { return &s }
	birth := time.Date(1990, 5, 4, 0, 0, 0, 0, time.UTC)
	if _, err := f.staff.SetPersonalDetails(context.Background(), f.actor(), f.employeeID, PersonalDetails{
		Nickname: str("Mar"), Gender: str("female"), BirthDate: &birth, Nationality: str("MLT"), IDCardNumber: str("123456M"),
		PassportNumber: str("P1234567"), Address: str("1 Old Street"), PhonePrimary: str("+356 2100 0000"),
		PhoneSecondary: str("+356 7900 0000"), GreetingLanguage: str("mt"), GreetingsEnabled: false,
	}); err != nil {
		t.Fatalf("PREMISE: the personal details: %v", err)
	}
	f.exec(t, f.tenantID, `INSERT INTO transactions (tenant_id, employee_id, location_id, occurred_at, verdict, channel, type)
	                       VALUES ($1, $2, $3, now() - interval '2 days', 'ok', 'qr', 'in')`, f.tenantID, f.employeeID, f.locationID)
	f.seedBonds(t)
}

// TestAnonymiseDB_TheRefusalsWriteNothing: each refusal is its own error and leaves the row, the personal row and the
// trail as they were.
func TestAnonymiseDB_TheRefusalsWriteNothing(t *testing.T) {
	f := newStaffFixture(t)
	str := func(s string) *string { return &s }
	if _, err := f.staff.SetPersonalDetails(context.Background(), f.actor(), f.employeeID, PersonalDetails{
		Nickname: str("Mar"), GreetingsEnabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	manager := f.mlAdmin(t, "manager")
	linkedManager := f.mlAdmin(t, "manager")
	linkedRow := f.newEmployee(t)
	if err := f.mlLink(f.actorID, linkedRow, linkedManager); err != nil {
		t.Fatalf("PREMISE: the owner links the row: %v", err)
	}
	if _, err := f.staff.Deactivate(context.Background(), DeactivateCommand{
		TenantID: f.tenantID, EmployeeID: linkedRow, ActorID: f.actorID, Actor: f.actor(),
	}); err != nil {
		t.Fatalf("PREMISE: archive the linked row: %v", err)
	}
	if _, err := f.staff.Deactivate(context.Background(), DeactivateCommand{
		TenantID: f.foreignTenant, EmployeeID: f.foreignEmployee, ActorID: f.foreignActorID,
		Actor: newTestCardActor(f.foreignTenant, f.foreignActorID),
	}); err != nil {
		t.Fatalf("PREMISE: archive the other business's person: %v", err)
	}

	for _, c := range []struct {
		name          string
		actor, person uuid.UUID
		typed         string
		archive       bool
		want          error
	}{
		{"an active person", f.actorID, f.employeeID, "Maria Borg", false, ErrAnonymiseActive},
		{"nobody", f.actorID, uuid.New(), "Maria Borg", false, ErrUnknownEmployee},
		{"another business's archived person (RLS and the tenant predicate)", f.actorID, f.foreignEmployee, "Maria Borg", false, ErrUnknownEmployee},
		{"a typed name that is not the card's", f.actorID, f.employeeID, "Maria Borgg", true, ErrAnonymiseNameMismatch},
		{"an empty typed name", f.actorID, f.employeeID, "   ", true, ErrAnonymiseNameMismatch},
		{"a manager", manager, f.employeeID, "Maria Borg", true, ErrAnonymiseNotPermitted},
		{"the linked manager's own row", linkedManager, linkedRow, "M17-05 Card", true, ErrOwnLinkedRow},
	} {
		t.Run(c.name, func(t *testing.T) {
			if c.archive && f.statusOf(t, f.tenantID, f.employeeID) != statusDeactivated {
				f.archive(t)
			}
			before := f.anRowOf(t, f.tenantID, f.employeeID)
			beforeTrail := f.auditRows(t, f.tenantID, ActionEmployeeAnonymised, c.person)
			_, err := f.anonymise(c.actor, c.person, c.typed)
			if !errors.Is(err, c.want) {
				t.Fatalf("Anonymise answered %v, want %v", err, c.want)
			}
			if after := f.anRowOf(t, f.tenantID, f.employeeID); after.anonymised || after.name != before.name {
				t.Errorf("a refusal changed the row: %+v -> %+v", before, after)
			}
			if p, err := f.staff.PersonalDetails(context.Background(), f.tenantID, f.employeeID); err != nil || p.Nickname == nil {
				t.Errorf("a refusal cleared the personal row: %v %v", p, err)
			}
			if n := f.auditRows(t, f.tenantID, ActionEmployeeAnonymised, c.person); n != beforeTrail {
				t.Errorf("a refusal wrote a trail row (%d -> %d)", beforeTrail, n)
			}
		})
	}
	if r := f.anRowOf(t, f.foreignTenant, f.foreignEmployee); r.anonymised || r.name != "Maria Borg" {
		t.Errorf("the other business's person was touched: %+v", r)
	}
}

// TestAnonymiseDB_ClearsThePersonAndKeepsTheRecords: the success, then the second press and the unarchive's refusal.
func TestAnonymiseDB_ClearsThePersonAndKeepsTheRecords(t *testing.T) {
	f := newStaffFixture(t)
	f.anSeed(t)
	manager := f.mlAdmin(t, "manager")
	if err := f.mlLink(f.actorID, f.employeeID, manager); err != nil {
		t.Fatalf("PREMISE: the owner links the row: %v", err)
	}
	f.archive(t)
	records := f.anRecords(t, f.employeeID)
	if records[0] != 1 {
		t.Fatalf("PREMISE: %d time records, want the one seeded", records[0])
	}
	if got := f.bondsOf(t, f.employeeID); got != (bonds{sessions: 2, devices: 1, invites: 2, openRequests: 1, queued: 1}) {
		t.Fatalf("PREMISE: the archived person's bonds are %+v", got)
	}
	var adminBefore string
	if err := f.data.WithTenant(context.Background(), f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT full_name || '|' || email || '|' || role || '|' || status FROM admin_users
		                         WHERE tenant_id = $1 AND id = $2`, f.tenantID, manager).Scan(&adminBefore)
	}); err != nil {
		t.Fatal(err)
	}

	// The typed name is trimmed and compared without case.
	out, err := f.anonymise(f.actorID, f.employeeID, "  maria BORG ")
	if err != nil {
		t.Fatalf("Anonymise: %v", err)
	}
	wantFields := []string{"full_name", "first_name", "last_name", "email", "employee_code", "role", "admin_user_id",
		"nickname", "gender", "birth_date", "nationality", "id_card_number", "passport_number", "address", "phone_primary",
		"phone_secondary", "greeting_language", "greetings_enabled"}
	if strings.Join(out.Fields, ",") != strings.Join(wantFields, ",") {
		t.Errorf("the changed fields are %v, want %v", out.Fields, wantFields)
	}
	if out.Bonds != (Unarchived{Sessions: 2, AppDevices: 1, Invites: 2, ActivationRequests: 1, InviteRequests: 1}) {
		t.Errorf("the bonds cut are %+v", out.Bonds)
	}
	r := f.anRowOf(t, f.tenantID, f.employeeID)
	if r.name != anPlaceholder || r.first != nil || r.last != nil || r.email != nil || r.code != nil || r.role != nil ||
		r.ref != nil || r.link != nil || r.status != statusDeactivated || !r.anonymised {
		t.Errorf("the row after the step: %+v", r)
	}
	p, err := f.staff.PersonalDetails(context.Background(), f.tenantID, f.employeeID)
	if err != nil {
		t.Fatal(err)
	}
	if p != (PersonalDetails{GreetingsEnabled: true}) {
		t.Errorf("the personal row after the step: %s (every K6 field NULL, the flag its default)", p)
	}
	if got := f.bondsOf(t, f.employeeID); got != (bonds{}) {
		t.Errorf("after the step the bonds are %+v, want none", got)
	}
	if after := f.anRecords(t, f.employeeID); after != records {
		t.Errorf("the records moved: %v -> %v (section 4.3)", records, after)
	}
	var adminAfter string
	if err := f.data.WithTenant(context.Background(), f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT full_name || '|' || email || '|' || role || '|' || status FROM admin_users
		                         WHERE tenant_id = $1 AND id = $2`, f.tenantID, manager).Scan(&adminAfter)
	}); err != nil {
		t.Fatal(err)
	}
	if adminAfter != adminBefore {
		t.Error("the step changed the panel login it unlinked (admin_users is not touched)")
	}

	// THE TRAIL: one row, the actor, field names and counts -- no value of the person.
	if n := f.auditRows(t, f.tenantID, ActionEmployeeAnonymised, f.employeeID); n != 1 {
		t.Fatalf("%d employee.anonymised rows, want 1", n)
	}
	detail, actor := f.auditDetail(t, f.tenantID, ActionEmployeeAnonymised, f.employeeID)
	if actor == nil || *actor != f.actorID {
		t.Errorf("the trail row's actor is %v, want %s", actor, f.actorID)
	}
	for _, field := range wantFields {
		if !strings.Contains(detail, `"`+field+`"`) {
			t.Errorf("the trail row does not name %s: %s", field, detail)
		}
	}
	for _, value := range []string{"Maria", "Borg", "E-0042", "Cook", "iso.example", "Mar\"", "female", "1990", "MLT",
		"123456M", "P1234567", "Old Street", "2100", "7900", `"mt"`, manager.String()} {
		if strings.Contains(detail, value) {
			t.Errorf("the trail row carries a value (%q): %s", value, detail)
		}
	}

	// A second press finds the marker; nothing more is written.
	if _, err := f.anonymise(f.actorID, f.employeeID, anPlaceholder); !errors.Is(err, ErrAlreadyAnonymised) {
		t.Errorf("a second press answered %v, want ErrAlreadyAnonymised", err)
	}
	if n := f.auditRows(t, f.tenantID, ActionEmployeeAnonymised, f.employeeID); n != 1 {
		t.Errorf("%d employee.anonymised rows after the second press, want 1", n)
	}
	// The nameless row does not come back (00181's CHECK, read by name).
	if _, err := f.staff.Unarchive(context.Background(), f.unarchive()); !errors.Is(err, ErrUnarchiveAnonymised) {
		t.Errorf("unarchiving an anonymised person answered %v, want ErrUnarchiveAnonymised", err)
	}
	if r := f.anRowOf(t, f.tenantID, f.employeeID); r.status != statusDeactivated {
		t.Errorf("after the refused unarchive the status is %q", r.status)
	}
}

// TestAnonymiseDB_ARowWithNoHomeVenueKeepsAReference: a row anchored by its integration reference alone (00037's
// employees_home_or_external_ref) takes 'deleted-<id>' -- no customer value, and the CHECK still holds.
func TestAnonymiseDB_ARowWithNoHomeVenueKeepsAReference(t *testing.T) {
	f := newStaffFixture(t)
	f.exec(t, f.tenantID, `UPDATE employees SET external_ref = 'HR-77', location_id = NULL WHERE tenant_id = $1 AND id = $2`,
		f.tenantID, f.employeeID)
	f.archive(t)
	out, err := f.anonymise(f.actorID, f.employeeID, "Maria Borg")
	if err != nil {
		t.Fatalf("Anonymise: %v", err)
	}
	if !strings.Contains(strings.Join(out.Fields, ","), "external_ref") {
		t.Errorf("the changed fields %v do not name external_ref", out.Fields)
	}
	r := f.anRowOf(t, f.tenantID, f.employeeID)
	if r.ref == nil || *r.ref != "deleted-"+f.employeeID.String() {
		t.Errorf("the reference after the step is %v, want deleted-<id>", r.ref)
	}
}
