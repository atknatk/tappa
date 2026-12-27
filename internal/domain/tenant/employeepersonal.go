package tenant

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/store"
)

// THE PERSONAL DETAILS (M17-05; ADR 0052 K6). This file is the one Go file that touches
// employee_personal_details (00123): PersonalDetails reads it, Set/UpdatePersonalDetails write it, and nothing
// else in the product names its statements -- internal/domain/tenant's
// TestPersonalDetails_EveryNamingIsOnTheClosedList holds that closed list (the tap path, /v1, the feed,
// the ledger's readers and the CSV / XLSX / PDF writers are outside it by name).
//
// 🔴 A VALUE NEVER LEAVES THIS FILE BUT TO ITS CALLER (CLAUDE.md §7, ADR 0052 K6): no log line here, a
// refusal names the FIELD (CardFieldError), and the trail row carries the changed fields' NAMES. The
// Stringer below keeps a PersonalDetails printed by accident -- %v in a log or an error -- from carrying
// a value.

// PersonalDetails is K6's fields of one employee. Every field but the greeting flag may be nil (unset).
type PersonalDetails struct {
	Nickname         *string
	Gender           *string // male | female | other
	BirthDate        *time.Time
	Nationality      *string // ISO 3166-1 alpha-3, upper case
	IDCardNumber     *string
	PassportNumber   *string
	Address          *string
	PhonePrimary     *string
	PhoneSecondary   *string
	GreetingLanguage *string // ISO 639, lower case
	GreetingsEnabled bool
}

// String prints which fields are set, never a value (a %v of the struct in a log stays harmless).
func (p PersonalDetails) String() string {
	return "PersonalDetails{set: " + strings.Join(p.setFields(), ",") + "}"
}

// GoString is String: %#v prints no value either.
func (p PersonalDetails) GoString() string { return p.String() }

// LogValue is what slog writes for a PersonalDetails -- under the JSON handler production uses too, which
// does not call String: the set fields' names, never a value.
func (p PersonalDetails) LogValue() slog.Value {
	return slog.GroupValue(slog.Any("set", p.setFields()))
}

// MarshalJSON is what encoding/json writes for a PersonalDetails -- an audit detail, a JSON log line, an
// API body by mistake: the set fields' names, never a value. No JSON reader of the card takes the values
// through this type; a screen renders them field by field.
func (p PersonalDetails) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Set []string `json:"set"`
	}{Set: p.setFields()})
}

// personalFieldNames are the fields in their order, by the database's column names.
var personalFieldNames = []string{"nickname", "gender", "birth_date", "nationality", "id_card_number",
	"passport_number", "address", "phone_primary", "phone_secondary", "greeting_language", "greetings_enabled"}

func (p PersonalDetails) values() []any {
	return []any{p.Nickname, p.Gender, p.BirthDate, p.Nationality, p.IDCardNumber, p.PassportNumber,
		p.Address, p.PhonePrimary, p.PhoneSecondary, p.GreetingLanguage, p.GreetingsEnabled}
}

func (p PersonalDetails) setFields() []string {
	var out []string
	for i, v := range p.values() {
		switch v := v.(type) {
		case *string:
			if v != nil {
				out = append(out, personalFieldNames[i])
			}
		case *time.Time:
			if v != nil {
				out = append(out, personalFieldNames[i])
			}
		case bool:
			if v {
				out = append(out, personalFieldNames[i])
			}
		}
	}
	return out
}

// personalChanges names the fields that differ between before and after, in column order.
func personalChanges(before, after PersonalDetails) []string {
	b, a := before.values(), after.values()
	var out []string
	for i := range b {
		same := false
		switch bv := b[i].(type) {
		case *string:
			same = sameString(bv, a[i].(*string))
		case *time.Time:
			same = sameDay(bv, a[i].(*time.Time))
		case bool:
			same = bv == a[i].(bool)
		}
		if !same {
			out = append(out, personalFieldNames[i])
		}
	}
	return out
}

var (
	nationalityPattern = regexp.MustCompile(`^[A-Z]{3}$`)
	phonePattern       = regexp.MustCompile(`^[0-9+() ./-]{3,32}$`)
	languagePattern    = regexp.MustCompile(`^[a-z]{2,3}$`)
	personalGenders    = []string{"male", "female", "other"}
	earliestBirthDate  = time.Date(1900, 1, 1, 0, 0, 0, 0, time.UTC)
)

// cleanPersonal checks every field against the table's rule (00123's CHECKs) and normalises what a form
// may send in another case or with surrounding spaces. A refusal names the field, never the value.
func cleanPersonal(p PersonalDetails) (PersonalDetails, error) {
	text := func(v *string, field string, max int) (*string, error) {
		if v == nil {
			return nil, nil
		}
		s := strings.TrimSpace(*v)
		if s == "" {
			return nil, nil
		}
		// Invalid UTF-8 is refused here: PostgreSQL's 22021 would quote the bytes in its message.
		if !utf8.ValidString(s) || utf8.RuneCountInString(s) > max || strings.ContainsFunc(s, isControl) {
			return nil, cardFieldErr(field)
		}
		return &s, nil
	}
	pattern := func(v *string, field string, norm func(string) string, re *regexp.Regexp) (*string, error) {
		if v == nil {
			return nil, nil
		}
		s := norm(strings.TrimSpace(*v))
		if s == "" {
			return nil, nil
		}
		if !re.MatchString(s) {
			return nil, cardFieldErr(field)
		}
		return &s, nil
	}
	same := func(s string) string { return s }
	var out PersonalDetails
	var err error
	if out.Nickname, err = text(p.Nickname, "nickname", 120); err != nil {
		return out, err
	}
	if out.IDCardNumber, err = text(p.IDCardNumber, "id_card_number", 64); err != nil {
		return out, err
	}
	if out.PassportNumber, err = text(p.PassportNumber, "passport_number", 64); err != nil {
		return out, err
	}
	if out.Address, err = text(p.Address, "address", 500); err != nil {
		return out, err
	}
	if out.Nationality, err = pattern(p.Nationality, "nationality", strings.ToUpper, nationalityPattern); err != nil {
		return out, err
	}
	if out.PhonePrimary, err = pattern(p.PhonePrimary, "phone_primary", same, phonePattern); err != nil {
		return out, err
	}
	if out.PhoneSecondary, err = pattern(p.PhoneSecondary, "phone_secondary", same, phonePattern); err != nil {
		return out, err
	}
	if out.GreetingLanguage, err = pattern(p.GreetingLanguage, "greeting_language", strings.ToLower, languagePattern); err != nil {
		return out, err
	}
	if p.Gender != nil {
		g := strings.ToLower(strings.TrimSpace(*p.Gender))
		switch {
		case g == "":
		case slices.Contains(personalGenders, g):
			out.Gender = &g
		default:
			return out, cardFieldErr("gender")
		}
	}
	if p.BirthDate != nil {
		d := civilDay(*p.BirthDate)
		if d.Before(earliestBirthDate) || d.Year() > 9999 {
			return out, cardFieldErr("birth_date")
		}
		out.BirthDate = &d
	}
	out.GreetingsEnabled = p.GreetingsEnabled
	return out, nil
}

func personalOf(r store.GetEmployeePersonalDetailsRow) PersonalDetails {
	return PersonalDetails{
		Nickname: r.Nickname, Gender: r.Gender, BirthDate: dayOf(r.BirthDate), Nationality: r.Nationality,
		IDCardNumber: r.IDCardNumber, PassportNumber: r.PassportNumber, Address: r.Address,
		PhonePrimary: r.PhonePrimary, PhoneSecondary: r.PhoneSecondary, GreetingLanguage: r.GreetingLanguage,
		GreetingsEnabled: r.GreetingsEnabled,
	}
}

// noPersonalDetails is a person with no row yet: nothing set, greetings on (the table's DEFAULT).
var noPersonalDetails = PersonalDetails{GreetingsEnabled: true}

// PersonalDetails reads one employee's personal details; a person with none yet reads as
// noPersonalDetails. An employee not of this business is ErrUnknownEmployee.
func (s *Staff) PersonalDetails(ctx context.Context, tenantID, employeeID uuid.UUID) (PersonalDetails, error) {
	if tenantID == uuid.Nil || employeeID == uuid.Nil {
		return PersonalDetails{}, ErrUnknownEmployee
	}
	var out PersonalDetails
	err := s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := store.New(tx)
		if _, err := q.GetEmployeeEmployment(ctx, store.GetEmployeeEmploymentParams{TenantID: tenantID, ID: employeeID}); err != nil {
			return err
		}
		r, err := q.GetEmployeePersonalDetails(ctx, store.GetEmployeePersonalDetailsParams{TenantID: tenantID, EmployeeID: employeeID})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			out = noPersonalDetails
			return nil
		case err != nil:
			return err
		}
		out = personalOf(r)
		return nil
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return PersonalDetails{}, ErrUnknownEmployee
	}
	if err != nil {
		return PersonalDetails{}, cardErr("read personal details", err)
	}
	return out, nil
}

// SetPersonalDetails writes one employee's personal details as given (every field: a nil clears it)
// and records the changed fields' NAMES. Nothing to change is ErrCardUnchanged.
func (s *Staff) SetPersonalDetails(ctx context.Context, a CardActor, employeeID uuid.UUID, p PersonalDetails) (PersonalDetails, error) {
	return s.writePersonal(ctx, a, employeeID, func(PersonalDetails) PersonalDetails { return p })
}

// UpdatePersonalDetails is the edit page's save (M17-06 round 3): base is what the page was drawn with, next what it
// sent. Only a field where next differs from base is written; every other field keeps the row's value under the row's
// lock, so a page drawn before another writer's change cannot put the old value back.
func (s *Staff) UpdatePersonalDetails(ctx context.Context, a CardActor, employeeID uuid.UUID, base, next PersonalDetails) (PersonalDetails, error) {
	return s.writePersonal(ctx, a, employeeID, func(locked PersonalDetails) PersonalDetails { return mergePersonal(locked, base, next) })
}

// mergePersonal is locked with each field of next that differs from base.
func mergePersonal(locked, base, next PersonalDetails) PersonalDetails {
	out := locked
	str := func(dst **string, b, n *string) {
		if (b == nil) != (n == nil) || (b != nil && *b != *n) {
			*dst = n
		}
	}
	str(&out.Nickname, base.Nickname, next.Nickname)
	str(&out.Gender, base.Gender, next.Gender)
	str(&out.Nationality, base.Nationality, next.Nationality)
	str(&out.IDCardNumber, base.IDCardNumber, next.IDCardNumber)
	str(&out.PassportNumber, base.PassportNumber, next.PassportNumber)
	str(&out.Address, base.Address, next.Address)
	str(&out.PhonePrimary, base.PhonePrimary, next.PhonePrimary)
	str(&out.PhoneSecondary, base.PhoneSecondary, next.PhoneSecondary)
	str(&out.GreetingLanguage, base.GreetingLanguage, next.GreetingLanguage)
	if (base.BirthDate == nil) != (next.BirthDate == nil) || (base.BirthDate != nil && !base.BirthDate.Equal(*next.BirthDate)) {
		out.BirthDate = next.BirthDate
	}
	if base.GreetingsEnabled != next.GreetingsEnabled {
		out.GreetingsEnabled = next.GreetingsEnabled
	}
	return out
}

// writePersonal is the two writers' one transaction: lock, read the row, take want's details, check them, write the
// changed fields and name them in the trail.
func (s *Staff) writePersonal(ctx context.Context, a CardActor, employeeID uuid.UUID, want func(locked PersonalDetails) PersonalDetails) (PersonalDetails, error) {
	if employeeID == uuid.Nil {
		return PersonalDetails{}, ErrUnknownEmployee
	}
	var p PersonalDetails
	err := s.withCard(ctx, a, func(ctx context.Context, tx pgx.Tx, q *store.Queries) error {
		tenantID := a.TenantID()
		locked, err := q.LockEmployeePersonalDetails(ctx, store.LockEmployeePersonalDetailsParams{TenantID: tenantID, EmployeeID: employeeID})
		if err != nil {
			return err
		}
		// Q13 S6: no personal value is written back onto an anonymised person, by insert or by update.
		if locked.Anonymised {
			return ErrAlreadyAnonymised
		}
		before := noPersonalDetails
		r, err := q.GetEmployeePersonalDetails(ctx, store.GetEmployeePersonalDetailsParams{TenantID: tenantID, EmployeeID: employeeID})
		exists := err == nil
		switch {
		case exists:
			before = personalOf(r)
		case !errors.Is(err, pgx.ErrNoRows):
			return err
		}
		if p, err = cleanPersonal(want(before)); err != nil {
			return err
		}
		changed := personalChanges(before, p)
		if len(changed) == 0 {
			return ErrCardUnchanged
		}
		if exists {
			_, err = q.UpdateEmployeePersonalDetails(ctx, store.UpdateEmployeePersonalDetailsParams(personalParams(p, tenantID, employeeID)))
		} else {
			_, err = q.InsertEmployeePersonalDetails(ctx, personalParams(p, tenantID, employeeID))
		}
		if err != nil {
			return personalWriteErr(err)
		}
		return s.recordCard(ctx, tx, a, ActionEmployeePersonalUpdated, employeeID.String(), cardDetail{Fields: changed})
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return PersonalDetails{}, ErrUnknownEmployee
	}
	if err != nil {
		return PersonalDetails{}, cardErr("set personal details", err)
	}
	return p, nil
}

func personalParams(p PersonalDetails, tenantID, employeeID uuid.UUID) store.InsertEmployeePersonalDetailsParams {
	return store.InsertEmployeePersonalDetailsParams{
		Nickname: p.Nickname, Gender: p.Gender, BirthDate: pgDate(p.BirthDate), Nationality: p.Nationality,
		IDCardNumber: p.IDCardNumber, PassportNumber: p.PassportNumber, Address: p.Address,
		PhonePrimary: p.PhonePrimary, PhoneSecondary: p.PhoneSecondary, GreetingLanguage: p.GreetingLanguage,
		GreetingsEnabled: p.GreetingsEnabled, TenantID: tenantID, EmployeeID: employeeID,
	}
}

// personalWriteErr turns a CHECK refusal into the field's name (the constraint's name says which field;
// the value is never read back into the error).
func personalWriteErr(err error) error {
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != "23514" {
		return err
	}
	for _, f := range personalFieldNames {
		if strings.Contains(pg.ConstraintName, strings.TrimSuffix(strings.TrimSuffix(f, "_number"), "_enabled")) {
			return cardFieldErr(f)
		}
	}
	return cardFieldErr("personal_details")
}

// upcomingBirthdayCount is the directory's "Upcoming birthdays" card (M17-06, HR-REF §1.3.1; ADR 0052 K6): A COUNT,
// never a value -- no date, no name and no id leaves it, and nothing is sent from it. The filtered set is the
// directory's (DirectoryCounts), in the request's view; today is the business's.
func (s *Staff) upcomingBirthdayCount(ctx context.Context, q *store.Queries, tenantID uuid.UUID, f DirectoryFilter, today time.Time) (int, error) {
	n, err := q.CountUpcomingBirthdays(ctx, store.CountUpcomingBirthdaysParams{
		TenantID: tenantID, ScopeAll: f.View.All(), ScopeLocations: f.View.Locations(),
		MonthDays: birthdayMonthDays(today, birthdayDays),
		Status:    optionalText(f.Status), LocationID: f.LocationID, DepartmentID: f.DepartmentID,
		FullName: likeFragment(f.Name), EmploymentType: optionalText(f.EmploymentType),
		RegistrationStatus: optionalText(f.RegistrationStatus), PayType: optionalText(f.PayType),
	})
	if err != nil {
		return 0, err
	}
	return int(n), nil
}

// insertNewPersonal writes a NEW person's first personal details inside the add's own transaction (M17-06: the
// branch manager's add form carries gender, birthday and mobile -- HR-REF §1.3.5). The values pass cleanPersonal
// first; a refusal names the field, never the value. Nothing set: no row (the card reads that as noPersonalDetails).
func insertNewPersonal(ctx context.Context, q *store.Queries, tenantID, employeeID uuid.UUID, p PersonalDetails) error {
	p, err := cleanPersonal(p)
	if err != nil {
		return err
	}
	if len(personalChanges(noPersonalDetails, p)) == 0 {
		return nil
	}
	if _, err := q.InsertEmployeePersonalDetails(ctx, personalParams(p, tenantID, employeeID)); err != nil {
		return personalWriteErr(err)
	}
	return nil
}
