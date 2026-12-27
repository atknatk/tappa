package tenant

// anonymise_db_test.go -- Q13 step S6: the owner's "anonymise this person", through the domain, against real Postgres.
// The refusals (an active person, nobody, a second press, a typed name that is not the card's, a manager, the linked
// manager's own row, another business's person) write nothing; the success clears every K6 field and the employee
// row's identifiers, cuts the old bonds, clears the link without touching admin_users, keeps the time and leave records
// to the row, and writes one trail row of field names and counts -- no value.

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/test/fixtures"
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
	// Lens B4: the marker is read before the integration's rule -- a locationless anonymised row (it carries the
	// placeholder reference) is refused as anonymised, not as the connected system's.
	if _, err := f.staff.Unarchive(context.Background(), f.unarchive()); !errors.Is(err, ErrUnarchiveAnonymised) {
		t.Errorf("unarchiving a locationless anonymised person answered %v, want ErrUnarchiveAnonymised", err)
	}
}

// anSnapshot is everything a card write could change about one person, as text: the employee row's identifiers,
// employment fields and marker, the personal row (or "none"), the pay periods (or "none"), and the business's trail
// size. The columns are named (tappa_app's grants are by column), never a whole-row read.
func (f *staffFixture) anSnapshot(t *testing.T, person uuid.UUID) [4]string {
	t.Helper()
	var out [4]string
	if err := f.data.WithTenant(context.Background(), f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT (SELECT concat_ws('|', e.full_name, e.first_name, e.last_name, e.email, e.employee_code,
		                                 e.role, e.external_ref, e.admin_user_id, e.status, e.hire_date, e.termination_date,
		                                 e.employment_type, e.registration_status, e.fixed_hours, e.standard_hours_per_day,
		                                 e.position_id, e.company_label_id, e.default_pay_type, e.anonymised_at)
		                FROM employees e WHERE e.tenant_id = $1 AND e.id = $2),
		       coalesce((SELECT concat_ws('|', d.nickname, d.gender, d.birth_date, d.nationality, d.id_card_number,
		                                  d.passport_number, d.address, d.phone_primary, d.phone_secondary,
		                                  d.greeting_language, d.greetings_enabled)
		                 FROM employee_personal_details d WHERE d.tenant_id = $1 AND d.employee_id = $2), 'none'),
		       coalesce((SELECT string_agg(concat_ws('|', p.id, p.pay_type, p.start_date, p.end_date), ';' ORDER BY p.start_date, p.id)
		                 FROM employee_pay_periods p WHERE p.tenant_id = $1 AND p.employee_id = $2), 'none'),
		       (SELECT count(*)::text FROM audit_log a WHERE a.tenant_id = $1)`, f.tenantID, person).
			Scan(&out[0], &out[1], &out[2], &out[3])
	}); err != nil {
		t.Fatalf("the snapshot: %v", err)
	}
	return out
}

// TestAnonymiseDB_AnAnonymisedPersonTakesNoWrite (security M1, lens B2): after the step, every panel writer of the
// person's card -- the rename, the personal details (an update of the cleared row, and an insert for a person who
// never had one), the employment fields, the pay type, the address and the integration reference -- is refused with
// ErrAlreadyAnonymised for a head-office manager, and the row, the personal row, the pay periods and the trail are
// as they were. CONTROL: the same writes reach the database for a person who is archived but not anonymised.
func TestAnonymiseDB_AnAnonymisedPersonTakesNoWrite(t *testing.T) {
	f := newStaffFixture(t)
	f.anSeed(t)
	f.archive(t)
	if _, err := f.anonymise(f.actorID, f.employeeID, "Maria Borg"); err != nil {
		t.Fatalf("PREMISE: Anonymise: %v", err)
	}
	bare := f.newEmployee(t)
	if _, err := f.staff.Deactivate(context.Background(), DeactivateCommand{
		TenantID: f.tenantID, EmployeeID: bare, ActorID: f.actorID, Actor: f.actor(),
	}); err != nil {
		t.Fatalf("PREMISE: archive the second person: %v", err)
	}
	if _, err := f.anonymise(f.actorID, bare, "M17-05 Card"); err != nil {
		t.Fatalf("PREMISE: anonymise the second person: %v", err)
	}
	if got := f.anSnapshot(t, bare)[1]; got != "none" {
		t.Fatalf("PREMISE: the second person has a personal row (%s)", got)
	}
	manager := f.mlAdmin(t, "manager")
	m := newTestCardActor(f.tenantID, manager)
	ctx := context.Background()
	str := func(s string) *string { return &s }
	hire := time.Date(2025, 2, 3, 0, 0, 0, 0, time.UTC)
	writes := []struct {
		name   string
		person uuid.UUID
		write  func(person uuid.UUID) error
	}{
		{"the rename", f.employeeID, func(p uuid.UUID) error { _, err := f.staff.Rename(ctx, m, p, "Maria Borg"); return err }},
		{"the personal details, an update", f.employeeID, func(p uuid.UUID) error {
			_, err := f.staff.SetPersonalDetails(ctx, m, p, PersonalDetails{Nickname: str("Back"), GreetingsEnabled: true})
			return err
		}},
		{"the personal details, an insert", bare, func(p uuid.UUID) error {
			_, err := f.staff.SetPersonalDetails(ctx, m, p, PersonalDetails{Nickname: str("Back"), GreetingsEnabled: true})
			return err
		}},
		{"the employment fields", f.employeeID, func(p uuid.UUID) error {
			_, err := f.staff.UpdateEmployment(ctx, m, p, Employment{}, Employment{HireDate: &hire})
			return err
		}},
		{"the pay type", f.employeeID, func(p uuid.UUID) error {
			_, err := f.staff.SetPayType(ctx, m, p, PayDaily, hire)
			return err
		}},
		{"the address", f.employeeID, func(p uuid.UUID) error {
			_, err := f.staff.ChangeEmail(ctx, EmailCommand{TenantID: f.tenantID, EmployeeID: p, ActorID: manager,
				Email: "back-" + p.String() + "@iso.example"})
			return err
		}},
		{"the integration reference", f.employeeID, func(p uuid.UUID) error {
			_, err := f.staff.ChangeExternalRef(ctx, ExternalRefCommand{TenantID: f.tenantID, SubjectID: p, ActorID: manager,
				ExternalRef: "HR-BACK"})
			return err
		}},
	}
	for _, w := range writes {
		t.Run(w.name, func(t *testing.T) {
			before := f.anSnapshot(t, w.person)
			if err := w.write(w.person); !errors.Is(err, ErrAlreadyAnonymised) {
				t.Fatalf("answered %v, want ErrAlreadyAnonymised", err)
			}
			if after := f.anSnapshot(t, w.person); after != before {
				t.Errorf("a refused write changed something:\n before %v\n after  %v", before, after)
			}
		})
	}
	// CONTROL: an archived person who is not anonymised takes each write (the refusal is the marker's, not the archive's).
	other := f.newEmployee(t)
	if _, err := f.staff.Deactivate(ctx, DeactivateCommand{TenantID: f.tenantID, EmployeeID: other, ActorID: f.actorID,
		Actor: f.actor()}); err != nil {
		t.Fatalf("PREMISE: archive the control person: %v", err)
	}
	for _, w := range writes {
		if w.person == bare {
			continue
		}
		if err := w.write(other); errors.Is(err, ErrAlreadyAnonymised) {
			t.Errorf("CONTROL: %s of an archived, not anonymised person answered %v", w.name, err)
		}
	}
}

// TestAnonymiseDB_TheCostsAreThePersons (security delta MEDIUM-1): a person with no record has no cost (CONTROL); one
// ok tap of a person with a staff code, in a business with no connected system, puts the code into the business's own
// feed (punch_feed, the product's writer) -- so the connected-system sentence is drawn for them though nothing was
// ever connected; their record is not at a partner's site. The ids are checked first.
func TestAnonymiseDB_TheCostsAreThePersons(t *testing.T) {
	f := newStaffFixture(t)
	ctx := context.Background()
	if _, err := f.staff.AnonymiseCosts(ctx, f.tenantID, uuid.Nil); !errors.Is(err, ErrUnknownEmployee) {
		t.Errorf("a nil person answered %v, want ErrUnknownEmployee", err)
	}
	before, err := f.staff.AnonymiseCosts(ctx, f.tenantID, f.employeeID)
	if err != nil {
		t.Fatalf("AnonymiseCosts: %v", err)
	}
	if before != (AnonymiseCosts{}) {
		t.Fatalf("CONTROL: a person with no record has costs %+v", before)
	}
	f.anSeed(t)
	if n := f.anRecords(t, f.employeeID)[1]; n == 0 {
		t.Fatalf("PREMISE: the tap wrote no feed event")
	}
	after, err := f.staff.AnonymiseCosts(ctx, f.tenantID, f.employeeID)
	if err != nil {
		t.Fatalf("AnonymiseCosts: %v", err)
	}
	if after != (AnonymiseCosts{InFeed: true}) || !after.Connected() {
		t.Errorf("after one ok tap the costs are %+v (connected %v), want the feed alone", after, after.Connected())
	}
}

// TestAnonymiseDB_RemovesTheAppPasswordAndEveryLink (Q13 S6b, batch 24's third eye): S6 was cut before M16-51's
// tables landed, so an anonymised person kept their app password (set_email) and their password links (link_email) --
// the old address, which the approved text says the step removes. A person with a password, a spent link, a revoked
// link and a live one is archived and anonymised: no row of either table is left for them, and no row anywhere in the
// business holds their old address. CONTROL: another person's password and link, and their address, stay. The trail
// carries the two counts and nothing but field names and counts.
func TestAnonymiseDB_RemovesTheAppPasswordAndEveryLink(t *testing.T) {
	f := newStaffFixture(t)
	f.anSeed(t)
	email := "anon-" + f.employeeID.String() + "@iso.example"
	other := f.newEmployee(t)
	otherEmail := "anon-other-" + other.String() + "@iso.example"
	f.exec(t, f.tenantID, `UPDATE employees SET email = $3 WHERE tenant_id = $1 AND id = $2`, f.tenantID, other, otherEmail)

	password := func(person uuid.UUID, address string) {
		f.exec(t, f.tenantID, `INSERT INTO employee_passwords (tenant_id, employee_id, digest, set_email) VALUES ($1, $2, $3, $4)`,
			f.tenantID, person, fixtures.UnusablePasswordHash, address)
	}
	link := func(person uuid.UUID, address string) {
		f.exec(t, f.tenantID, `INSERT INTO employee_password_links (tenant_id, employee_id, token_hash, link_email, expires_at)
		                       VALUES ($1, $2, $3, $4, now() + interval '30 minutes')`, f.tenantID, person, summaryHex(t), address)
	}
	// 00182's employee_password_links_one_live_key allows one live link per person: each is spent or revoked before the
	// next is minted.
	settle := func(column string) {
		f.exec(t, f.tenantID, `UPDATE employee_password_links SET `+column+` = now()
		                       WHERE tenant_id = $1 AND employee_id = $2 AND used_at IS NULL AND revoked_at IS NULL`,
			f.tenantID, f.employeeID)
	}
	password(f.employeeID, email)
	link(f.employeeID, email)
	settle("used_at")
	link(f.employeeID, email)
	settle("revoked_at")
	link(f.employeeID, email)
	password(other, otherEmail)
	link(other, otherEmail)

	rows := func(person uuid.UUID) [2]int {
		return [2]int{
			f.countRows(t, f.tenantID, `SELECT count(*) FROM employee_passwords WHERE tenant_id = $1 AND employee_id = $2`,
				f.tenantID, person),
			f.countRows(t, f.tenantID, `SELECT count(*) FROM employee_password_links WHERE tenant_id = $1 AND employee_id = $2`,
				f.tenantID, person),
		}
	}
	// Every row of the business that holds the address: the employee row, the password, the links.
	holding := func(address string) int {
		return f.countRows(t, f.tenantID, `SELECT (SELECT count(*) FROM employees WHERE tenant_id = $1 AND email = $2)
		                                        + (SELECT count(*) FROM employee_passwords WHERE tenant_id = $1 AND set_email = $2)
		                                        + (SELECT count(*) FROM employee_password_links WHERE tenant_id = $1 AND link_email = $2)`,
			f.tenantID, address)
	}
	f.archive(t)
	if got := rows(f.employeeID); got != [2]int{1, 3} {
		t.Fatalf("PREMISE: the archived person holds %v (password, links), want [1 3] (the archive removes neither)", got)
	}
	if got := holding(email); got != 5 {
		t.Fatalf("PREMISE: %d rows hold the person's address, want 5 (the employee row, the password, three links)", got)
	}
	if got, h := rows(other), holding(otherEmail); got != [2]int{1, 1} || h != 3 {
		t.Fatalf("PREMISE: the other person holds %v and %d rows name their address, want [1 1] and 3", got, h)
	}

	out, err := f.anonymise(f.actorID, f.employeeID, "Maria Borg")
	if err != nil {
		t.Fatalf("Anonymise: %v", err)
	}
	if out.Bonds.StaffAppSignIns != 1 || out.Bonds.StaffAppLinks != 3 {
		t.Errorf("Anonymise answered %+v, want one password and three links removed", out.Bonds)
	}
	if got := rows(f.employeeID); got != [2]int{0, 0} {
		t.Errorf("after the step the person holds %v (password, links), want none", got)
	}
	if got := holding(email); got != 0 {
		t.Errorf("after the step %d row(s) of the business still hold the person's old address", got)
	}
	// CONTROL: the step is the person's alone.
	if got, h := rows(other), holding(otherEmail); got != [2]int{1, 1} || h != 3 {
		t.Errorf("CONTROL: the other person now holds %v and %d rows name their address, want [1 1] and 3", got, h)
	}

	detail, _ := f.auditDetail(t, f.tenantID, ActionEmployeeAnonymised, f.employeeID)
	if !strings.Contains(detail, `"staff_passwords_removed": 1`) || !strings.Contains(detail, `"staff_password_links_removed": 3`) {
		t.Errorf("the trail's detail is %s, want the two counts", detail)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(detail), &payload); err != nil {
		t.Fatalf("the trail's detail is not an object: %v (%s)", err, detail)
	}
	for k, v := range payload {
		if k == "fields" {
			if _, ok := v.([]any); !ok {
				t.Errorf("the trail's fields are %T, want a list of names", v)
			}
			continue
		}
		if _, ok := v.(float64); !ok {
			t.Errorf("the trail's %q is %T (%v), want a count", k, v, v)
		}
	}
	for _, never := range []string{"@", "iso.example", "digest", "token", "$2"} {
		if strings.Contains(detail, never) {
			t.Errorf("the trail's detail carries %q: %s", never, detail)
		}
	}
}
