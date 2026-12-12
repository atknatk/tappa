package tenant

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/audit"
)

// testCardActor is a verified actor for this package's tests: production hands the card writes
// adminauth.Actor (only Verify makes one); a test names the admin directly and marks it the same way --
// the _test.go exception of redline R5d. marks counts the transactions it was named in.
type testCardActor struct {
	tenant, admin uuid.UUID
	marks         *atomic.Int32
	fail          error
}

func newTestCardActor(tenant, admin uuid.UUID) testCardActor {
	return testCardActor{tenant: tenant, admin: admin, marks: &atomic.Int32{}}
}

func (a testCardActor) TenantID() uuid.UUID    { return a.tenant }
func (a testCardActor) AdminUserID() uuid.UUID { return a.admin }
func (a testCardActor) Mark(ctx context.Context, tx pgx.Tx) error {
	if a.fail != nil {
		return a.fail
	}
	a.marks.Add(1)
	_, err := tx.Exec(ctx, `SELECT set_config('tappa.admin_actor', $1, true)`, a.admin.String())
	return err
}

func day(s string) time.Time {
	d, err := time.Parse(time.DateOnly, s)
	if err != nil {
		panic(err)
	}
	return d
}

// periodsString renders periods as "type start..end" lines (end "open"), the way the tables compare them.
func periodsString(ps []PayPeriod) string {
	var out []string
	for _, p := range ps {
		end := "open"
		if p.End != nil {
			end = p.End.Format(time.DateOnly)
		}
		out = append(out, p.PayType+" "+p.Start.Format(time.DateOnly)+".."+end)
	}
	return strings.Join(out, " | ")
}

// cardTrail reads the business's card trail rows of one action for target, oldest first: their details.
func (f *staffFixture) cardTrail(t *testing.T, action, target string) []string {
	t.Helper()
	var out []string
	err := f.data.WithTenant(context.Background(), f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT coalesce(detail::text, '') FROM audit_log WHERE tenant_id = $1 AND action = $2 AND target = $3 ORDER BY at, id`,
			f.tenantID, action, target)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TestPayType_TheWriteRule is the card's write rule, table by table, against real Postgres: each case
// writes its steps in order on a fresh employee and compares the periods after each step. HR-REF §1.2.4's
// three steps are a case (A open -> B added -> C backdated between them); a write on an existing start
// changes that period's type in place; a start before every period runs to the day before the first; a
// write that changes nothing is ErrCardUnchanged. After every step every stored period's end is on or
// after its start (an end before its start is never written).
func TestPayType_TheWriteRule(t *testing.T) {
	f := newStaffFixture(t)
	type step struct {
		pay, start string
		want       string
		err        error
	}
	for _, c := range []struct {
		name  string
		steps []step
	}{
		{"the first period is open", []step{
			{PayHourly, "2026-01-01", "hourly 2026-01-01..open", nil},
		}},
		{"HR-REF §1.2.4: A open, B added, C backdated between them", []step{
			{PayHourly, "2026-01-01", "hourly 2026-01-01..open", nil},
			{PayMonthly, "2026-03-01", "hourly 2026-01-01..2026-02-28 | monthly 2026-03-01..open", nil},
			{PayDaily, "2026-02-01", "hourly 2026-01-01..2026-01-31 | daily 2026-02-01..2026-02-28 | monthly 2026-03-01..open", nil},
		}},
		{"the same start changes the type in place", []step{
			{PayHourly, "2026-01-01", "hourly 2026-01-01..open", nil},
			{PayMonthly, "2026-03-01", "hourly 2026-01-01..2026-02-28 | monthly 2026-03-01..open", nil},
			{PayDaily, "2026-01-01", "daily 2026-01-01..2026-02-28 | monthly 2026-03-01..open", nil},
		}},
		{"a start before every period runs to the day before the first", []step{
			{PayHourly, "2026-03-01", "hourly 2026-03-01..open", nil},
			{PayMonthly, "2025-12-15", "monthly 2025-12-15..2026-02-28 | hourly 2026-03-01..open", nil},
		}},
		{"a start inside a closed period closes it and runs to the next start", []step{
			{PayHourly, "2026-01-01", "hourly 2026-01-01..open", nil},
			{PayMonthly, "2026-04-01", "hourly 2026-01-01..2026-03-31 | monthly 2026-04-01..open", nil},
			{PayDaily, "2026-02-10", "hourly 2026-01-01..2026-02-09 | daily 2026-02-10..2026-03-31 | monthly 2026-04-01..open", nil},
			{PayHourly, "2026-03-15", "hourly 2026-01-01..2026-02-09 | daily 2026-02-10..2026-03-14 | hourly 2026-03-15..2026-03-31 | monthly 2026-04-01..open", nil},
		}},
		{"the day after a close is adjacent", []step{
			{PayHourly, "2026-01-01", "hourly 2026-01-01..open", nil},
			{PayDaily, "2026-01-02", "hourly 2026-01-01..2026-01-01 | daily 2026-01-02..open", nil},
		}},
		{"a write that changes nothing", []step{
			{PayHourly, "2026-01-01", "hourly 2026-01-01..open", nil},
			{PayHourly, "2026-01-01", "hourly 2026-01-01..open", ErrCardUnchanged},
		}},
		{"a type outside the set", []step{
			{"weekly", "2026-01-01", "", ErrCardField},
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			employee := f.newEmployee(t)
			actor := newTestCardActor(f.tenantID, f.actorID)
			for i, s := range c.steps {
				got, err := f.staff.SetPayType(context.Background(), actor, employee, s.pay, day(s.start))
				if !errors.Is(err, s.err) {
					t.Fatalf("step %d (%s from %s): %v, want %v", i, s.pay, s.start, err, s.err)
				}
				read, rerr := f.staff.PayPeriods(context.Background(), f.tenantID, employee)
				if rerr != nil {
					t.Fatal(rerr)
				}
				if err == nil && periodsString(got) != s.want {
					t.Errorf("step %d returned %s\nwant %s", i, periodsString(got), s.want)
				}
				if s.want != "" && periodsString(read) != s.want {
					t.Errorf("step %d stored %s\nwant %s", i, periodsString(read), s.want)
				}
				for _, p := range read {
					if p.End != nil && p.End.Before(p.Start) {
						t.Errorf("step %d stored an end before its start: %s", i, periodsString([]PayPeriod{p}))
					}
				}
			}
		})
	}
}

// TestPayType_TheReadIsIndependentOfTheWriteOrder: the same three (start, type) writes in every one of
// their six orders leave the same periods -- the reader orders by start, and the write rule's result
// depends on the set of starts, not on the order they came in.
func TestPayType_TheReadIsIndependentOfTheWriteOrder(t *testing.T) {
	f := newStaffFixture(t)
	writes := []struct{ pay, start string }{{PayHourly, "2026-01-01"}, {PayMonthly, "2026-03-01"}, {PayDaily, "2026-02-01"}}
	const want = "hourly 2026-01-01..2026-01-31 | daily 2026-02-01..2026-02-28 | monthly 2026-03-01..open"
	for _, order := range [][]int{{0, 1, 2}, {0, 2, 1}, {1, 0, 2}, {1, 2, 0}, {2, 0, 1}, {2, 1, 0}} {
		employee := f.newEmployee(t)
		actor := newTestCardActor(f.tenantID, f.actorID)
		for _, i := range order {
			if _, err := f.staff.SetPayType(context.Background(), actor, employee, writes[i].pay, day(writes[i].start)); err != nil {
				t.Fatalf("order %v: %v", order, err)
			}
		}
		got, err := f.staff.PayPeriods(context.Background(), f.tenantID, employee)
		if err != nil {
			t.Fatal(err)
		}
		if periodsString(got) != want {
			t.Errorf("order %v reads %s\nwant %s", order, periodsString(got), want)
		}
	}
}

// TestPayType_ConcurrentWritesSerialiseAndNeverOverlap: eight writes of eight different starts for one
// person, at once: each takes the per-person key, so every one succeeds (none meets 23P01 for computing
// from a stale list) and the stored periods tile the days without a gap or an overlap.
func TestPayType_ConcurrentWritesSerialiseAndNeverOverlap(t *testing.T) {
	f := newStaffFixture(t)
	employee := f.newEmployee(t)
	actor := newTestCardActor(f.tenantID, f.actorID)
	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := range errs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = f.staff.SetPayType(context.Background(), actor, employee, payTypes[i%3], day("2026-01-01").AddDate(0, i, 0))
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Errorf("write %d: %v", i, err)
		}
	}
	got, err := f.staff.PayPeriods(context.Background(), f.tenantID, employee)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 8 {
		t.Fatalf("%d periods, want 8: %s", len(got), periodsString(got))
	}
	for i := 1; i < len(got); i++ {
		if got[i-1].End == nil || !got[i-1].End.AddDate(0, 0, 1).Equal(got[i].Start) {
			t.Errorf("periods %d and %d do not tile: %s", i-1, i, periodsString(got))
		}
	}
	if got[7].End != nil {
		t.Errorf("the last period is closed: %s", periodsString(got))
	}
}

// TestPayType_ATrailRowPerWriteAndTheMarker: a pay type write records one employee.pay_type_set row (the
// type and the start, never an amount) and names its actor in its transaction; an employee of another
// business is ErrUnknownEmployee, and nothing is written there.
func TestPayType_ATrailRowPerWriteAndTheMarker(t *testing.T) {
	f := newStaffFixture(t)
	employee := f.newEmployee(t)
	actor := newTestCardActor(f.tenantID, f.actorID)
	if _, err := f.staff.SetPayType(context.Background(), actor, employee, PayMonthly, day("2026-05-01")); err != nil {
		t.Fatal(err)
	}
	if n := actor.marks.Load(); n != 1 {
		t.Errorf("the write named its actor %d times, want once (its transaction)", n)
	}
	rows := f.cardTrail(t, ActionEmployeePayTypeSet, employee.String())
	if len(rows) != 1 || !strings.Contains(rows[0], `"pay_type": "monthly"`) || !strings.Contains(rows[0], `"start_date": "2026-05-01"`) {
		t.Errorf("the trail reads %v, want one row with the type and the start", rows)
	}
	if _, err := f.staff.SetPayType(context.Background(), actor, f.foreignEmployee, PayHourly, day("2026-05-01")); !errors.Is(err, ErrUnknownEmployee) {
		t.Errorf("another business's employee: %v, want ErrUnknownEmployee", err)
	}
}

// TestCardWrites_NeedAVerifiedActor: no actor, an actor with no business, and an actor whose mark fails
// are ErrNoCardActor before anything is written.
func TestCardWrites_NeedAVerifiedActor(t *testing.T) {
	f := newStaffFixture(t)
	failing := newTestCardActor(f.tenantID, f.actorID)
	failing.fail = errors.New("not verified")
	for _, c := range []struct {
		what  string
		actor CardActor
	}{
		{"no actor", nil},
		{"an actor of no business", newTestCardActor(uuid.Nil, f.actorID)},
		{"an actor whose mark fails", failing},
	} {
		if _, err := f.staff.SetPayType(context.Background(), c.actor, f.employeeID, PayDaily, day("2026-01-01")); !errors.Is(err, ErrNoCardActor) {
			t.Errorf("SetPayType with %s: %v, want ErrNoCardActor", c.what, err)
		}
		if _, err := f.staff.SetPersonalDetails(context.Background(), c.actor, f.employeeID, PersonalDetails{GreetingsEnabled: false}); !errors.Is(err, ErrNoCardActor) {
			t.Errorf("SetPersonalDetails with %s: %v, want ErrNoCardActor", c.what, err)
		}
	}
	got, err := f.staff.PayPeriods(context.Background(), f.tenantID, f.employeeID)
	if err != nil || len(got) != 0 {
		t.Errorf("after the refusals the periods read %s (%v), want none", periodsString(got), err)
	}
}

// TestPersonalDetails_TheTrailNamesFieldsNeverValues (ADR 0052 K6, CLAUDE.md §7): a personal details
// write records one employee.personal_details_updated row whose detail is exactly the changed fields'
// NAMES -- no value of any field appears in the row; a second write that changes two fields names those
// two; one that changes nothing is ErrCardUnchanged and writes no row. The read gives the values back.
func TestPersonalDetails_TheTrailNamesFieldsNeverValues(t *testing.T) {
	f := newStaffFixture(t)
	employee := f.newEmployee(t)
	actor := newTestCardActor(f.tenantID, f.actorID)
	str := func(s string) *string { return &s }
	birth := day("1990-04-17")
	values := PersonalDetails{
		Nickname: str("Mimi"), Gender: str("female"), BirthDate: &birth, Nationality: str("mlt"),
		IDCardNumber: str("ID-555-SECRET"), PassportNumber: str("PP-777-SECRET"), Address: str("12 Triq il-Kbira, Valletta"),
		PhonePrimary: str("+356 2123 4567"), PhoneSecondary: str("+356 9988 7766"), GreetingLanguage: str("MT"), GreetingsEnabled: true,
	}
	if _, err := f.staff.SetPersonalDetails(context.Background(), actor, employee, values); err != nil {
		t.Fatal(err)
	}
	got, err := f.staff.PersonalDetails(context.Background(), f.tenantID, employee)
	if err != nil {
		t.Fatal(err)
	}
	if got.Nationality == nil || *got.Nationality != "MLT" || got.GreetingLanguage == nil || *got.GreetingLanguage != "mt" ||
		got.IDCardNumber == nil || *got.IDCardNumber != "ID-555-SECRET" || got.BirthDate == nil || !got.BirthDate.Equal(birth) {
		t.Errorf("the read gives back %s, want the values written (normalised)", got.String())
	}
	values.Address, values.PhoneSecondary = str("3 Triq San Pawl, Sliema"), nil
	if _, err := f.staff.SetPersonalDetails(context.Background(), actor, employee, values); err != nil {
		t.Fatal(err)
	}
	if _, err := f.staff.SetPersonalDetails(context.Background(), actor, employee, values); !errors.Is(err, ErrCardUnchanged) {
		t.Errorf("a write of the same values: %v, want ErrCardUnchanged", err)
	}
	rows := f.cardTrail(t, ActionEmployeePersonalUpdated, employee.String())
	if len(rows) != 2 {
		t.Fatalf("%d trail rows, want 2 (the unchanged write writes none): %v", len(rows), rows)
	}
	var first, second cardDetail
	if err := json.Unmarshal([]byte(rows[0]), &first); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(rows[1]), &second); err != nil {
		t.Fatal(err)
	}
	if strings.Join(first.Fields, ",") != "nickname,gender,birth_date,nationality,id_card_number,passport_number,address,phone_primary,phone_secondary,greeting_language" {
		t.Errorf("the first row names %v", first.Fields)
	}
	if strings.Join(second.Fields, ",") != "address,phone_secondary" {
		t.Errorf("the second row names %v, want address and phone_secondary", second.Fields)
	}
	for _, row := range rows {
		for _, v := range []string{"Mimi", "female", "1990", "MLT", "mlt", "SECRET", "Triq", "Valletta", "Sliema", "2123", "9988", `"mt"`} {
			if strings.Contains(row, v) {
				t.Errorf("a trail row carries the value %q: %s", v, row)
			}
		}
		var keys map[string]any
		if err := json.Unmarshal([]byte(row), &keys); err != nil || len(keys) != 1 || keys["fields"] == nil {
			t.Errorf("a trail row's detail has keys %v, want only \"fields\"", keys)
		}
	}
}

// TestPersonalDetails_ARefusalNamesTheFieldNotTheValue: a value outside its rule is a CardFieldError
// naming the field; the error's text carries no value. A person with no details reads none set and the
// greeting on (the table's DEFAULT).
func TestPersonalDetails_ARefusalNamesTheFieldNotTheValue(t *testing.T) {
	f := newStaffFixture(t)
	employee := f.newEmployee(t)
	actor := newTestCardActor(f.tenantID, f.actorID)
	got, err := f.staff.PersonalDetails(context.Background(), f.tenantID, employee)
	if err != nil || got.String() != "PersonalDetails{set: greetings_enabled}" {
		t.Errorf("a person with no details reads %s (%v), want only the greeting on", got.String(), err)
	}
	str := func(s string) *string { return &s }
	for _, c := range []struct {
		field string
		p     PersonalDetails
		value string
	}{
		{"nationality", PersonalDetails{Nationality: str("MT1Z")}, "MT1Z"},
		{"gender", PersonalDetails{Gender: str("unknown-gx")}, "unknown-gx"},
		{"phone_primary", PersonalDetails{PhonePrimary: str("call-me-xq")}, "call-me-xq"},
		{"greeting_language", PersonalDetails{GreetingLanguage: str("english-yy")}, "english-yy"},
		{"id_card_number", PersonalDetails{IDCardNumber: str("A\x07B-control")}, "control"},
		{"address", PersonalDetails{Address: str(strings.Repeat("z", 501))}, "zzzz"},
		// Invalid UTF-8 is the field's refusal, before PostgreSQL's 22021 could quote the bytes.
		{"nickname", PersonalDetails{Nickname: str("Mi\xffmi-bytes")}, "bytes"},
		{"passport_number", PersonalDetails{PassportNumber: str("P\xc3\x28-bytes")}, "bytes"},
	} {
		_, err := f.staff.SetPersonalDetails(context.Background(), actor, employee, c.p)
		var fe *CardFieldError
		if !errors.As(err, &fe) || fe.Field != c.field {
			t.Errorf("%s: %v, want a CardFieldError naming %s", c.field, err, c.field)
			continue
		}
		if strings.Contains(err.Error(), c.value) {
			t.Errorf("%s: the error carries the value: %v", c.field, err)
		}
	}
	old := day("1899-12-31")
	var fe *CardFieldError
	if _, err := f.staff.SetPersonalDetails(context.Background(), actor, employee, PersonalDetails{BirthDate: &old}); !errors.As(err, &fe) || fe.Field != "birth_date" {
		t.Errorf("a birth date before 1900: %v, want birth_date refused", err)
	}
}

// TestPersonalDetails_PrintNoValue: a PersonalDetails printed by accident -- %v, %+v, %#v, %s, in an
// error -- names the set fields and carries no value.
// printsValue reports whether out carries the value v. The birth year is matched as a NUMBER of its own --
// not inside a longer run of digits -- because a slog line's own timestamp carries nanoseconds, and those
// can hold the four digits (measured flake: "...24.439198588Z" contains "1985"). A year printed as a value
// (1985-02-03, time.Date(1985, ...), "1985") always stands between non-digits.
func printsValue(out, v string) bool {
	if v != "1985" {
		return strings.Contains(out, v)
	}
	return regexp.MustCompile(`(^|[^0-9])1985([^0-9]|$)`).MatchString(out)
}

func TestPersonalDetails_PrintNoValue(t *testing.T) {
	str := func(s string) *string { return &s }
	birth := day("1985-02-03")
	p := PersonalDetails{Nickname: str("Zed-nick"), IDCardNumber: str("ID-zzz-999"), BirthDate: &birth, Address: str("Triq-zzz")}
	for _, verb := range []string{"%v", "%+v", "%#v", "%s"} {
		out := fmt.Sprintf(verb, p)
		for _, v := range []string{"Zed-nick", "ID-zzz-999", "1985", "Triq-zzz"} {
			if printsValue(out, v) {
				t.Errorf("%s prints the value %q: %s", verb, v, out)
			}
		}
	}
	if err := fmt.Errorf("wrap: %v", p); strings.Contains(err.Error(), "Zed-nick") {
		t.Errorf("an error wrapping it carries a value: %v", err)
	}
	// Production logs are JSON (cmd/tappa's slog.NewJSONHandler), which never calls String; and an audit
	// detail is json.Marshal'd. Each of these writes the set fields' names and no value.
	var buf bytes.Buffer
	jsonLog := slog.New(slog.NewJSONHandler(&buf, nil))
	jsonLog.Info("card", "details", p)
	jsonLog.Info("card", slog.Any("details", p))
	jsonLog.Info("card", "nested", map[string]any{"details": p})
	textLog := slog.New(slog.NewTextHandler(&buf, nil))
	textLog.Info("card", "details", p)
	marshalled, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	event, err := json.Marshal(audit.Event{Detail: p})
	if err != nil {
		t.Fatal(err)
	}
	for _, out := range []string{buf.String(), string(marshalled), string(event)} {
		for _, v := range []string{"Zed-nick", "ID-zzz-999", "1985", "Triq-zzz"} {
			if printsValue(out, v) {
				t.Errorf("a JSON / slog rendering carries the value %q: %s", v, out)
			}
		}
		if !strings.Contains(out, "nickname") {
			t.Errorf("a rendering does not name the set fields: %s", out)
		}
	}
	if string(marshalled) != `{"set":["nickname","birth_date","id_card_number","address"]}` {
		t.Errorf("json.Marshal = %s", marshalled)
	}
}

// TestEmployment_TheCrossRuleTheTrailAndTheKeys: the employment fields' write -- the cross rule is
// ErrProbationRegistration (the database's CHECK says the same, by name); a field outside its rule is a
// CardFieldError; a position of another business is ErrUnknownDictionaryEntry; the trail names the
// changed fields only; the hours are read back as the decimal written; a write that changes nothing is
// ErrCardUnchanged.
func TestEmployment_TheCrossRuleTheTrailAndTheKeys(t *testing.T) {
	f := newStaffFixture(t)
	employee := f.newEmployee(t)
	actor := newTestCardActor(f.tenantID, f.actorID)
	str := func(s string) *string { return &s }
	base := Employment{FixedHours: "0", StandardHoursPerDay: "8", DefaultPayType: PayHourly}
	probation := base
	probation.EmploymentType, probation.RegistrationStatus = str(EmploymentProbation), str(RegistrationRegistered)
	if _, err := f.staff.SetEmployment(context.Background(), actor, employee, probation); !errors.Is(err, ErrProbationRegistration) {
		t.Errorf("probation and registered: %v, want ErrProbationRegistration", err)
	}
	if err := employmentWriteErr(pgCheck("employees_probation_has_no_registration")); !errors.Is(err, ErrProbationRegistration) {
		t.Errorf("the database's cross-rule refusal maps to %v", err)
	}
	pos, err := f.staff.CreatePosition(context.Background(), actor, "Head Chef")
	if err != nil {
		t.Fatal(err)
	}
	hire := day("2025-09-01")
	full := base
	full.HireDate, full.EmploymentType, full.RegistrationStatus = &hire, str(EmploymentFullTime), str(RegistrationRegistered)
	full.FixedHours, full.StandardHoursPerDay, full.PositionID, full.DefaultPayType = "37.50", "7.5", &pos, PayMonthly
	got, err := f.staff.SetEmployment(context.Background(), actor, employee, full)
	if err != nil {
		t.Fatal(err)
	}
	if got.FixedHours != "37.50" || got.StandardHoursPerDay != "7.50" || got.HireDate == nil || !got.HireDate.Equal(hire) {
		t.Errorf("the employment reads %+v", got)
	}
	if _, err := f.staff.SetEmployment(context.Background(), actor, employee, full); !errors.Is(err, ErrCardUnchanged) {
		t.Errorf("the same write again: %v, want ErrCardUnchanged", err)
	}
	rows := f.cardTrail(t, ActionEmployeeEmploymentUpdated, employee.String())
	if len(rows) != 1 || !strings.Contains(rows[0], `"fields": ["default_pay_type", "employment_type", "fixed_hours", "hire_date", "position_id", "registration_status", "standard_hours_per_day"]`) {
		t.Errorf("the trail reads %v, want one row naming the seven changed fields", rows)
	}
	for _, v := range []string{"37.5", "2025", pos.String()} {
		if strings.Contains(strings.Join(rows, ""), v) {
			t.Errorf("the trail carries the value %q", v)
		}
	}
	for _, c := range []struct {
		field string
		e     Employment
	}{
		{"fixed_hours", Employment{FixedHours: "-1", StandardHoursPerDay: "8", DefaultPayType: PayHourly}},
		{"fixed_hours", Employment{FixedHours: "1.234", StandardHoursPerDay: "8", DefaultPayType: PayHourly}},
		{"standard_hours_per_day", Employment{FixedHours: "0", StandardHoursPerDay: "25", DefaultPayType: PayHourly}},
		{"default_pay_type", Employment{FixedHours: "0", StandardHoursPerDay: "8", DefaultPayType: "weekly"}},
		{"employment_type", Employment{FixedHours: "0", StandardHoursPerDay: "8", DefaultPayType: PayHourly, EmploymentType: str("casual")}},
		// numeric(4,2) holds at most 99.99: 100 is the field's refusal, never the database's column-less 22003.
		{"standard_hours_per_day", Employment{FixedHours: "0", StandardHoursPerDay: "100", DefaultPayType: PayHourly}},
		{"fixed_hours", Employment{FixedHours: "10000", StandardHoursPerDay: "8", DefaultPayType: PayHourly}},
		{"hire_date", Employment{FixedHours: "0", StandardHoursPerDay: "8", DefaultPayType: PayHourly, HireDate: func() *time.Time { d := day("1899-12-31"); return &d }()}},
		{"hire_date", Employment{FixedHours: "0", StandardHoursPerDay: "8", DefaultPayType: PayHourly, HireDate: func() *time.Time { d := time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC); return &d }()}},
	} {
		_, err := f.staff.SetEmployment(context.Background(), actor, employee, c.e)
		var fe *CardFieldError
		if !errors.As(err, &fe) || fe.Field != c.field {
			t.Errorf("%s: %v, want a CardFieldError naming it", c.field, err)
		}
	}
	foreignActor := newTestCardActor(f.foreignTenant, f.actorID)
	theirs, err := f.staff.CreatePosition(context.Background(), foreignActor, "Their Chef")
	if err != nil {
		t.Fatal(err)
	}
	stolen := full
	stolen.PositionID = &theirs
	if _, err := f.staff.SetEmployment(context.Background(), actor, employee, stolen); !errors.Is(err, ErrUnknownDictionaryEntry) {
		t.Errorf("another business's position: %v, want ErrUnknownDictionaryEntry", err)
	}
}

// TestDictionaries_ARowInUseIsNotDeleted: a position and a company label a card names are
// ErrDictionaryEntryInUse at deletion (the database's ON DELETE RESTRICT, matched by name); unused ones
// go; a name or code the business already has, in any case, is ErrDictionaryEntryTaken; an employment
// type's label is set and then changed (the value never moves).
func TestDictionaries_ARowInUseIsNotDeleted(t *testing.T) {
	f := newStaffFixture(t)
	employee := f.newEmployee(t)
	actor := newTestCardActor(f.tenantID, f.actorID)
	used, err := f.staff.CreatePosition(context.Background(), actor, "Grill Cook")
	if err != nil {
		t.Fatal(err)
	}
	spare, err := f.staff.CreatePosition(context.Background(), actor, "Runner")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.staff.CreatePosition(context.Background(), actor, "grill cook"); !errors.Is(err, ErrDictionaryEntryTaken) {
		t.Errorf("the same position name in another case: %v, want ErrDictionaryEntryTaken", err)
	}
	label, err := f.staff.CreateCompanyLabel(context.Background(), actor, "KF", "Kebab Factory Ltd")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.staff.CreateCompanyLabel(context.Background(), actor, "kf", "Other"); !errors.Is(err, ErrDictionaryEntryTaken) {
		t.Errorf("the same company code in another case: %v, want ErrDictionaryEntryTaken", err)
	}
	e := Employment{FixedHours: "0", StandardHoursPerDay: "8", DefaultPayType: PayHourly, PositionID: &used, CompanyLabelID: &label}
	if _, err := f.staff.SetEmployment(context.Background(), actor, employee, e); err != nil {
		t.Fatal(err)
	}
	if err := f.staff.DeletePosition(context.Background(), actor, used); !errors.Is(err, ErrDictionaryEntryInUse) {
		t.Errorf("a position in use: %v, want ErrDictionaryEntryInUse", err)
	}
	if err := f.staff.DeleteCompanyLabel(context.Background(), actor, label); !errors.Is(err, ErrDictionaryEntryInUse) {
		t.Errorf("a company label in use: %v, want ErrDictionaryEntryInUse", err)
	}
	if err := f.staff.DeletePosition(context.Background(), actor, spare); err != nil {
		t.Errorf("CONTROL: an unused position: %v", err)
	}
	if err := f.staff.DeletePosition(context.Background(), actor, spare); !errors.Is(err, ErrUnknownDictionaryEntry) {
		t.Errorf("a deleted position again: %v, want ErrUnknownDictionaryEntry", err)
	}
	if err := f.staff.SetEmploymentTypeLabel(context.Background(), actor, EmploymentProbation, "Trial period"); err != nil {
		t.Fatal(err)
	}
	if err := f.staff.SetEmploymentTypeLabel(context.Background(), actor, EmploymentProbation, "Deneme"); err != nil {
		t.Fatal(err)
	}
	labels, err := f.staff.EmploymentTypeLabels(context.Background(), f.tenantID)
	if err != nil || labels[EmploymentProbation] != "Deneme" || len(labels) != 1 {
		t.Errorf("the labels read %v (%v), want probation's alone", labels, err)
	}
	if err := f.staff.SetEmploymentTypeLabel(context.Background(), actor, "contractor", "X"); !errors.Is(err, ErrCardField) {
		t.Errorf("a type outside the set: %v, want ErrCardField", err)
	}
	var fe *CardFieldError
	if _, err := f.staff.CreatePosition(context.Background(), actor, "Chef\xff"); !errors.As(err, &fe) || fe.Field != "name" {
		t.Errorf("a position name of invalid UTF-8: %v, want the name refused", err)
	}
}

// newEmployee adds one more employee to the fixture's business (a fresh card for each case).
func (f *staffFixture) newEmployee(t *testing.T) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if err := f.data.WithTenant(context.Background(), f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO employees (id, tenant_id, location_id, full_name, status, invited_at)
		                        VALUES ($1, $2, $3, 'M17-05 Card', 'active', now())`, id, f.tenantID, f.locationID)
		return err
	}); err != nil {
		t.Fatalf("a new employee: %v", err)
	}
	return id
}
