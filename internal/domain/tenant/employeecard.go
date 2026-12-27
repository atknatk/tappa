package tenant

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/store"
)

// THE EMPLOYEE CARD (M17-05; docs/plan/m17-ik.md M17-05, ADR 0052 K6, Ç6): the employment fields on
// employees (00124), the business's three dictionaries and -- in their own files -- the dated pay type
// (payperiods.go) and the personal details (employeepersonal.go). The screens are M17-06's; this file is
// the write rules and the reads they need.
//
// EVERY CARD WRITE NAMES ITS ACTOR IN ITS OWN TRANSACTION (CardActor.Mark), first: the actor-reading
// triggers -- M17-49's self-card belts on these fields -- read it, and refuse when it is missing. The
// actor is the panel's verified session (adminauth.Actor); its business is the write's business, so a
// command carries no tenant of its own to get wrong.
//
// THE TRAIL NAMES FIELDS, NEVER VALUES: an audit row of a card write carries the changed fields' NAMES
// (ADR 0052 K6; CLAUDE.md §7 -- a personal value never reaches a log, an error message or a detail).

// CardActor is the admin a card write is made for. In production it is the panel's verified session --
// adminauth.Actor, which only Verify can hand out; Mark names it in the transaction (the one Go helper
// that may write the database's actor setting -- redline-check.sh R5d).
type CardActor interface {
	TenantID() uuid.UUID
	AdminUserID() uuid.UUID
	Mark(ctx context.Context, tx pgx.Tx) error
}

// Audit actions of the card.
const (
	ActionEmployeeEmploymentUpdated  = "employee.employment_updated"
	ActionEmployeePersonalUpdated    = "employee.personal_details_updated"
	ActionEmployeePayTypeSet         = "employee.pay_type_set"
	ActionPositionCreated            = "position.created"
	ActionPositionChanged            = "position.changed"
	ActionPositionDeleted            = "position.deleted"
	ActionCompanyLabelCreated        = "company_label.created"
	ActionCompanyLabelChanged        = "company_label.changed"
	ActionCompanyLabelDeleted        = "company_label.deleted"
	ActionEmploymentTypeLabelChanged = "employment_type_label.changed"
)

// The card's closed vocabularies (00123, 00124 hold the same sets as CHECKs).
const (
	EmploymentFullTime  = "full_time"
	EmploymentPartTime  = "part_time"
	EmploymentProbation = "probation"

	RegistrationRegistered   = "registered"
	RegistrationUnregistered = "unregistered"

	PayHourly  = "hourly"
	PayDaily   = "daily"
	PayMonthly = "monthly"
)

var (
	employmentTypes      = []string{EmploymentFullTime, EmploymentPartTime, EmploymentProbation}
	registrationStatuses = []string{RegistrationRegistered, RegistrationUnregistered}
	payTypes             = []string{PayHourly, PayDaily, PayMonthly}
)

// The card's refusals.
var (
	// ErrNoCardActor: a card write without a verified actor of the write's business.
	ErrNoCardActor = errors.New("tenant: a card write needs a verified actor")
	// ErrCardField: a field's value is outside its rule; CardFieldError names the field.
	ErrCardField = errors.New("tenant: that card field cannot be stored")
	// ErrProbationRegistration: a person on probation has no registration status (the cross rule).
	ErrProbationRegistration = errors.New("tenant: a person on probation has no registration status")
	// ErrUnknownDictionaryEntry: no such position or company label in this business.
	ErrUnknownDictionaryEntry = errors.New("tenant: no such entry in this business's list")
	// ErrDictionaryEntryTaken: the business already has that name (a position) or code (a label).
	ErrDictionaryEntryTaken = errors.New("tenant: the business already has that entry")
	// ErrDictionaryEntryInUse: an employee's card names the entry, so it cannot be deleted.
	ErrDictionaryEntryInUse = errors.New("tenant: an employee's card names that entry")
	// ErrCardUnchanged: the write asks for what the card already holds; nothing was written.
	ErrCardUnchanged = errors.New("tenant: the card already holds that")
)

// CardFieldError names the field a card value was refused for. The value itself is never in it.
type CardFieldError struct {
	Field string
	Err   error
}

func (e *CardFieldError) Error() string {
	return "tenant: card field " + e.Field + ": " + e.Err.Error()
}
func (e *CardFieldError) Unwrap() error { return e.Err }

func cardFieldErr(field string) error { return &CardFieldError{Field: field, Err: ErrCardField} }

// cardActor checks a and returns its business.
func cardActor(a CardActor) (uuid.UUID, error) {
	if a == nil || a.TenantID() == uuid.Nil || a.AdminUserID() == uuid.Nil {
		return uuid.Nil, ErrNoCardActor
	}
	return a.TenantID(), nil
}

// withCard runs fn in a's business with a named as the transaction's actor, first.
func (s *Staff) withCard(ctx context.Context, a CardActor, fn func(ctx context.Context, tx pgx.Tx, q *store.Queries) error) error {
	tenantID, err := cardActor(a)
	if err != nil {
		return err
	}
	return s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		if err := a.Mark(ctx, tx); err != nil {
			return fmt.Errorf("%w: %w", ErrNoCardActor, err)
		}
		return fn(ctx, tx, store.New(tx))
	})
}

// cardDetail is a card write's trail detail: the changed fields' names, sorted, never a value.
type cardDetail struct {
	Fields []string `json:"fields"`
	// SelfDecided: an owner changed a protected field of their OWN linked row (ADR 0037 §4; M17-06).
	SelfDecided bool `json:"self_decided,omitempty"`
}

func (s *Staff) recordCard(ctx context.Context, tx pgx.Tx, a CardActor, action, target string, detail any) error {
	actor := a.AdminUserID()
	if _, err := s.trail.RecordTx(ctx, tx, audit.Event{
		TenantID: a.TenantID(), ActorID: &actor, Action: action, Target: target, Detail: detail,
	}); err != nil {
		return fmt.Errorf("tenant: card trail: %w", err)
	}
	return nil
}

// ------------------------------------------------------------------------------ days --

// civilDay is a calendar day as the card stores it: midnight UTC carries the date and nothing else.
func civilDay(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

func pgDate(t *time.Time) pgtype.Date {
	if t == nil {
		return pgtype.Date{}
	}
	return pgtype.Date{Time: civilDay(*t), Valid: true}
}

func dayOf(d pgtype.Date) *time.Time {
	if !d.Valid {
		return nil
	}
	t := civilDay(d.Time)
	return &t
}

func sameDay(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return civilDay(*a).Equal(civilDay(*b))
}

func sameString(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func sameID(a, b *uuid.UUID) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// --------------------------------------------------------------- the employment fields --

// Employment is the card's employment fields (00124). Hours are decimal text with at most two places
// ("37.5", "8") -- never a float (CLAUDE.md §6).
type Employment struct {
	HireDate            *time.Time
	TerminationDate     *time.Time // read only here: its writer is M17-07's archive
	EmploymentType      *string
	RegistrationStatus  *string
	FixedHours          string
	StandardHoursPerDay string
	PositionID          *uuid.UUID
	CompanyLabelID      *uuid.UUID
	DefaultPayType      string
}

func employmentOf(r store.GetEmployeeEmploymentRow) Employment {
	return Employment{
		HireDate: dayOf(r.HireDate), TerminationDate: dayOf(r.TerminationDate),
		EmploymentType: r.EmploymentType, RegistrationStatus: r.RegistrationStatus,
		FixedHours: r.FixedHours, StandardHoursPerDay: r.StandardHoursPerDay,
		PositionID: r.PositionID, CompanyLabelID: r.CompanyLabelID, DefaultPayType: r.DefaultPayType,
	}
}

// Employment reads one employee's employment fields.
func (s *Staff) Employment(ctx context.Context, tenantID, employeeID uuid.UUID) (Employment, error) {
	if tenantID == uuid.Nil || employeeID == uuid.Nil {
		return Employment{}, ErrUnknownEmployee
	}
	var out Employment
	err := s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		r, err := store.New(tx).GetEmployeeEmployment(ctx, store.GetEmployeeEmploymentParams{TenantID: tenantID, ID: employeeID})
		if err != nil {
			return err
		}
		out = employmentOf(r)
		return nil
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Employment{}, ErrUnknownEmployee
	}
	if err != nil {
		return Employment{}, fmt.Errorf("tenant: read employment: %w", err)
	}
	return out, nil
}

// fixedHoursPattern and dayHoursPattern are a non-negative decimal with at most two places that
// numeric(6,2) and numeric(4,2) hold without rounding or overflow -- so a value the database would refuse
// with 22003 (which names no column) is refused here by its field. The range is the database's CHECK.
var (
	fixedHoursPattern = regexp.MustCompile(`^[0-9]{1,4}(\.[0-9]{1,2})?$`)
	dayHoursPattern   = regexp.MustCompile(`^[0-9]{1,2}(\.[0-9]{1,2})?$`)
	earliestCardDate  = time.Date(1900, 1, 1, 0, 0, 0, 0, time.UTC)
)

// normalHours returns h with trailing fractional zeros dropped ("8.50" -> "8.5", "8.00" -> "8"), so a
// value reads back as the comparison below expects.
func normalHours(h string) string {
	if i := strings.IndexByte(h, '.'); i >= 0 {
		h = strings.TrimRight(h, "0")
		h = strings.TrimSuffix(h, ".")
	}
	if h == "" {
		return "0"
	}
	return h
}

// SetEmployment writes the card's employment fields of one employee (every field but termination_date)
// and records which changed. Values outside their rule are refused by field before anything is written;
// the cross rule (probation => no registration status) is ErrProbationRegistration -- the database's
// CHECK says the same by name. Nothing to change is ErrCardUnchanged. It writes e WHOLE: a caller holding a page
// drawn earlier uses UpdateEmployment, which writes only what that page changed.
func (s *Staff) SetEmployment(ctx context.Context, a CardActor, employeeID uuid.UUID, e Employment) (Employment, error) {
	if err := checkEmployment(e); err != nil {
		return Employment{}, err
	}
	return s.writeEmployment(ctx, a, employeeID, func(Employment) Employment { return e }, "set employment")
}

// UpdateEmployment is the card form's write (M17-06): base is what the form was drawn with, next what it sent. Only
// the fields next changes from base are applied -- onto the row as it is UNDER THE LOCK -- so a field another writer
// changed since the page was drawn (B's position while A edits the hire date) is kept, never written back. The rules
// are SetEmployment's, checked on the merged value.
func (s *Staff) UpdateEmployment(ctx context.Context, a CardActor, employeeID uuid.UUID, base, next Employment) (Employment, error) {
	return s.writeEmployment(ctx, a, employeeID, func(locked Employment) Employment {
		return mergeEmployment(locked, base, next)
	}, "update employment")
}

// mergeEmployment is locked with every field next changes from base taken from next.
func mergeEmployment(locked, base, next Employment) Employment {
	out := locked
	out.FixedHours, out.StandardHoursPerDay = normalHours(out.FixedHours), normalHours(out.StandardHoursPerDay)
	if !sameDay(base.HireDate, next.HireDate) {
		out.HireDate = next.HireDate
	}
	if !sameString(base.EmploymentType, next.EmploymentType) {
		out.EmploymentType = next.EmploymentType
	}
	if !sameString(base.RegistrationStatus, next.RegistrationStatus) {
		out.RegistrationStatus = next.RegistrationStatus
	}
	if normalHours(base.FixedHours) != normalHours(next.FixedHours) {
		out.FixedHours = next.FixedHours
	}
	if normalHours(base.StandardHoursPerDay) != normalHours(next.StandardHoursPerDay) {
		out.StandardHoursPerDay = next.StandardHoursPerDay
	}
	if !sameID(base.PositionID, next.PositionID) {
		out.PositionID = next.PositionID
	}
	if !sameID(base.CompanyLabelID, next.CompanyLabelID) {
		out.CompanyLabelID = next.CompanyLabelID
	}
	if base.DefaultPayType != next.DefaultPayType {
		out.DefaultPayType = next.DefaultPayType
	}
	return out
}

// checkEmployment is the employment fields' rules, by field; the cross rule is ErrProbationRegistration.
func checkEmployment(e Employment) error {
	switch {
	case e.EmploymentType != nil && !slices.Contains(employmentTypes, *e.EmploymentType):
		return cardFieldErr("employment_type")
	case e.RegistrationStatus != nil && !slices.Contains(registrationStatuses, *e.RegistrationStatus):
		return cardFieldErr("registration_status")
	case e.EmploymentType != nil && *e.EmploymentType == EmploymentProbation && e.RegistrationStatus != nil:
		return ErrProbationRegistration
	case e.HireDate != nil && (civilDay(*e.HireDate).Before(earliestCardDate) || e.HireDate.Year() > 9999):
		return cardFieldErr("hire_date")
	case !fixedHoursPattern.MatchString(e.FixedHours):
		return cardFieldErr("fixed_hours")
	case !dayHoursPattern.MatchString(e.StandardHoursPerDay):
		return cardFieldErr("standard_hours_per_day")
	case !slices.Contains(payTypes, e.DefaultPayType):
		return cardFieldErr("default_pay_type")
	}
	return nil
}

// writeEmployment locks the row, builds the value to write from it (want), checks it and writes it.
func (s *Staff) writeEmployment(ctx context.Context, a CardActor, employeeID uuid.UUID, want func(locked Employment) Employment, what string) (Employment, error) {
	if employeeID == uuid.Nil {
		return Employment{}, ErrUnknownEmployee
	}
	var out Employment
	err := s.withCard(ctx, a, func(ctx context.Context, tx pgx.Tx, q *store.Queries) error {
		tenantID := a.TenantID()
		locked, err := q.LockEmployeeEmployment(ctx, store.LockEmployeeEmploymentParams{TenantID: tenantID, ID: employeeID})
		if err != nil {
			return err
		}
		// Q13 S6: an anonymised person's card takes no write from the panel. /v1's writer does not read the marker and
		// needs not: it refuses a deactivated row (PutEmployment's status check), and 00181's CHECK keeps an anonymised
		// row deactivated.
		if locked.Anonymised {
			return ErrAlreadyAnonymised
		}
		before := employmentOf(store.GetEmployeeEmploymentRow(locked))
		e := want(before)
		if err := checkEmployment(e); err != nil {
			return err
		}
		e.FixedHours, e.StandardHoursPerDay = normalHours(e.FixedHours), normalHours(e.StandardHoursPerDay)
		// The archive's rule from the other side (M17-07): a hire date after the person's last working day would
		// invert the window HR-REF's payroll predicate still counts in.
		if e.HireDate != nil && before.TerminationDate != nil && civilDay(*e.HireDate).After(civilDay(*before.TerminationDate)) {
			return ErrTerminationBeforeHire
		}
		changed := employmentChanges(before, e)
		if len(changed) == 0 {
			return ErrCardUnchanged
		}
		// THE CONNECTED SYSTEM'S FIELDS (M17-54): on a connected business the five protected fields of a row with a ref
		// are /v1's (putEmploymentFields); the panel writes none of them. Only a field that changes counts -- the
		// position, the company and the default pay type stay open. Before the own-card rule (choice 8). The ref is
		// read from the row LockEmployeeEmployment holds.
		if slices.ContainsFunc(changed, ProtectedEmploymentField) {
			ref, err := q.LockEmployeeForExternalRefChange(ctx, store.LockEmployeeForExternalRefChangeParams{TenantID: tenantID, ID: employeeID})
			if err != nil {
				return err
			}
			if err := refuseRMSOwned(ctx, q, tenantID, ref.ExternalRef); err != nil {
				return err
			}
		}
		// THE OWN-CARD RULE (ADR 0037, M17-49; M17-06): an owner's change of their own protected field is stamped
		// self_decided; a linked manager's is refused by 00132's belt (ownCardBelt names it).
		own, err := readOwnCard(ctx, tx, q, a, employeeID)
		if err != nil {
			return err
		}
		self := own.selfDecided(slices.ContainsFunc(changed, ProtectedEmploymentField))
		if _, err := q.SetEmployeeEmployment(ctx, store.SetEmployeeEmploymentParams{
			HireDate: pgDate(e.HireDate), EmploymentType: e.EmploymentType, RegistrationStatus: e.RegistrationStatus,
			FixedHours: e.FixedHours, StandardHoursPerDay: e.StandardHoursPerDay,
			PositionID: e.PositionID, CompanyLabelID: e.CompanyLabelID, DefaultPayType: e.DefaultPayType,
			TenantID: tenantID, ID: employeeID,
		}); err != nil {
			return employmentWriteErr(err)
		}
		r, err := q.GetEmployeeEmployment(ctx, store.GetEmployeeEmploymentParams{TenantID: tenantID, ID: employeeID})
		if err != nil {
			return err
		}
		out = employmentOf(r)
		return s.recordCard(ctx, tx, a, ActionEmployeeEmploymentUpdated, employeeID.String(), cardDetail{Fields: changed, SelfDecided: self})
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Employment{}, ErrUnknownEmployee
	}
	if err != nil {
		return Employment{}, cardErr(what, rmsBelt(ownCardBelt(err)))
	}
	return out, nil
}

// employmentChanges names the fields SetEmployment would change, sorted.
func employmentChanges(before, after Employment) []string {
	var out []string
	add := func(changed bool, name string) {
		if changed {
			out = append(out, name)
		}
	}
	add(!sameDay(before.HireDate, after.HireDate), "hire_date")
	add(!sameString(before.EmploymentType, after.EmploymentType), "employment_type")
	add(!sameString(before.RegistrationStatus, after.RegistrationStatus), "registration_status")
	add(normalHours(before.FixedHours) != after.FixedHours, "fixed_hours")
	add(normalHours(before.StandardHoursPerDay) != after.StandardHoursPerDay, "standard_hours_per_day")
	add(!sameID(before.PositionID, after.PositionID), "position_id")
	add(!sameID(before.CompanyLabelID, after.CompanyLabelID), "company_label_id")
	add(before.DefaultPayType != after.DefaultPayType, "default_pay_type")
	slices.Sort(out)
	return out
}

// employmentWriteErr names the database's refusals of an employment write, 00132's own-card belt among them
// (ownCardBelt): the add's SetNewEmployeeHire writes hire_date on a row that may already carry a link (00135).
func employmentWriteErr(err error) error {
	var pg *pgconn.PgError
	if !errors.As(err, &pg) {
		return err
	}
	if named := ownCardBelt(err); errors.Is(named, ErrOwnCardField) {
		return named
	}
	switch pg.ConstraintName {
	case "employees_probation_has_no_registration":
		return ErrProbationRegistration
	case "employees_position_fk", "employees_company_label_fk":
		return ErrUnknownDictionaryEntry
	case "employees_fixed_hours_not_negative":
		return cardFieldErr("fixed_hours")
	case "employees_standard_hours_per_day_sane":
		return cardFieldErr("standard_hours_per_day")
	}
	if pg.Code == "22003" { // numeric field overflow -- the patterns above prevent it; the error names no column
		return cardFieldErr("fixed_hours,standard_hours_per_day")
	}
	return err
}

// cardErr keeps the card's sentinels matchable and wraps everything else.
func cardErr(what string, err error) error {
	for _, known := range []error{ErrNoCardActor, ErrUnknownEmployee, ErrCardField, ErrProbationRegistration,
		ErrUnknownDictionaryEntry, ErrDictionaryEntryTaken, ErrDictionaryEntryInUse, ErrCardUnchanged,
		ErrPayPeriodOverlap, ErrTerminationBeforeHire, ErrBranchAddField, ErrRMSOwned, ErrAlreadyAnonymised} {
		if errors.Is(err, known) {
			var fe *CardFieldError
			if errors.As(err, &fe) {
				return fe
			}
			return known
		}
	}
	return fmt.Errorf("tenant: %s: %w", what, err)
}

// -------------------------------------------------------------------- the dictionaries --

// Position is one of the business's job titles.
type Position struct {
	ID       uuid.UUID
	Name     string
	IsActive bool
}

// CompanyLabel is one of the business's registered-company labels (a label, never a tenant).
type CompanyLabel struct {
	ID       uuid.UUID
	Code     string
	Name     string
	IsActive bool
}

// cleanLabel trims a dictionary text and checks it against max runes and the no-control rule the
// tables' CHECKs hold.
func cleanLabel(v string, max int) (string, bool) {
	v = strings.TrimSpace(v)
	// Invalid UTF-8 is refused here: PostgreSQL's 22021 would quote the bytes in its message.
	if v == "" || !utf8.ValidString(v) || utf8.RuneCountInString(v) > max || strings.ContainsFunc(v, isControl) {
		return "", false
	}
	return v, true
}

func isControl(r rune) bool { return r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) }

// Positions lists the business's positions, by name.
func (s *Staff) Positions(ctx context.Context, tenantID uuid.UUID) ([]Position, error) {
	if tenantID == uuid.Nil {
		return nil, errors.New("tenant: tenant id is required")
	}
	var out []Position
	err := s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := store.New(tx).ListPositions(ctx, tenantID)
		for _, r := range rows {
			out = append(out, Position{ID: r.ID, Name: r.Name, IsActive: r.IsActive})
		}
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("tenant: list positions: %w", err)
	}
	return out, nil
}

// CreatePosition adds a position. A name the business already has (in any case) is
// ErrDictionaryEntryTaken.
func (s *Staff) CreatePosition(ctx context.Context, a CardActor, name string) (uuid.UUID, error) {
	name, ok := cleanLabel(name, 120)
	if !ok {
		return uuid.Nil, cardFieldErr("name")
	}
	var id uuid.UUID
	err := s.withCard(ctx, a, func(ctx context.Context, tx pgx.Tx, q *store.Queries) error {
		var err error
		if id, err = q.CreatePosition(ctx, store.CreatePositionParams{Name: name, TenantID: a.TenantID()}); err != nil {
			if constraintOf(err) == "positions_tenant_name_key" {
				return ErrDictionaryEntryTaken
			}
			return err
		}
		return s.recordCard(ctx, tx, a, ActionPositionCreated, id.String(), nil)
	})
	if err != nil {
		return uuid.Nil, cardErr("create position", err)
	}
	return id, nil
}

// SetPositionActive turns a position on or off for new cards (cards that name it keep it).
func (s *Staff) SetPositionActive(ctx context.Context, a CardActor, id uuid.UUID, active bool) error {
	err := s.withCard(ctx, a, func(ctx context.Context, tx pgx.Tx, q *store.Queries) error {
		if _, err := q.SetPositionActive(ctx, store.SetPositionActiveParams{IsActive: active, TenantID: a.TenantID(), ID: id}); err != nil {
			return dictionaryErr(err)
		}
		return s.recordCard(ctx, tx, a, ActionPositionChanged, id.String(), cardDetail{Fields: []string{"is_active"}})
	})
	if err != nil {
		return cardErr("set position active", err)
	}
	return nil
}

// DeletePosition deletes a position no card names. One a card names is ErrDictionaryEntryInUse
// (employees_position_fk, ON DELETE RESTRICT).
func (s *Staff) DeletePosition(ctx context.Context, a CardActor, id uuid.UUID) error {
	err := s.withCard(ctx, a, func(ctx context.Context, tx pgx.Tx, q *store.Queries) error {
		if _, err := q.DeletePosition(ctx, store.DeletePositionParams{TenantID: a.TenantID(), ID: id}); err != nil {
			return dictionaryErr(err)
		}
		return s.recordCard(ctx, tx, a, ActionPositionDeleted, id.String(), nil)
	})
	if err != nil {
		return cardErr("delete position", err)
	}
	return nil
}

// CompanyLabels lists the business's company labels, by code.
func (s *Staff) CompanyLabels(ctx context.Context, tenantID uuid.UUID) ([]CompanyLabel, error) {
	if tenantID == uuid.Nil {
		return nil, errors.New("tenant: tenant id is required")
	}
	var out []CompanyLabel
	err := s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := store.New(tx).ListCompanyLabels(ctx, tenantID)
		for _, r := range rows {
			out = append(out, CompanyLabel{ID: r.ID, Code: r.Code, Name: r.Name, IsActive: r.IsActive})
		}
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("tenant: list company labels: %w", err)
	}
	return out, nil
}

// CreateCompanyLabel adds a company label. A code the business already has (in any case) is
// ErrDictionaryEntryTaken.
func (s *Staff) CreateCompanyLabel(ctx context.Context, a CardActor, code, name string) (uuid.UUID, error) {
	code, ok := cleanLabel(code, 32)
	if !ok {
		return uuid.Nil, cardFieldErr("code")
	}
	name, ok = cleanLabel(name, 120)
	if !ok {
		return uuid.Nil, cardFieldErr("name")
	}
	var id uuid.UUID
	err := s.withCard(ctx, a, func(ctx context.Context, tx pgx.Tx, q *store.Queries) error {
		var err error
		if id, err = q.CreateCompanyLabel(ctx, store.CreateCompanyLabelParams{Code: code, Name: name, TenantID: a.TenantID()}); err != nil {
			if constraintOf(err) == "company_labels_tenant_code_key" {
				return ErrDictionaryEntryTaken
			}
			return err
		}
		return s.recordCard(ctx, tx, a, ActionCompanyLabelCreated, id.String(), nil)
	})
	if err != nil {
		return uuid.Nil, cardErr("create company label", err)
	}
	return id, nil
}

// SetCompanyLabelActive turns a company label on or off for new cards.
func (s *Staff) SetCompanyLabelActive(ctx context.Context, a CardActor, id uuid.UUID, active bool) error {
	err := s.withCard(ctx, a, func(ctx context.Context, tx pgx.Tx, q *store.Queries) error {
		if _, err := q.SetCompanyLabelActive(ctx, store.SetCompanyLabelActiveParams{IsActive: active, TenantID: a.TenantID(), ID: id}); err != nil {
			return dictionaryErr(err)
		}
		return s.recordCard(ctx, tx, a, ActionCompanyLabelChanged, id.String(), cardDetail{Fields: []string{"is_active"}})
	})
	if err != nil {
		return cardErr("set company label active", err)
	}
	return nil
}

// DeleteCompanyLabel deletes a company label no card names (employees_company_label_fk refuses one in
// use: ErrDictionaryEntryInUse).
func (s *Staff) DeleteCompanyLabel(ctx context.Context, a CardActor, id uuid.UUID) error {
	err := s.withCard(ctx, a, func(ctx context.Context, tx pgx.Tx, q *store.Queries) error {
		if _, err := q.DeleteCompanyLabel(ctx, store.DeleteCompanyLabelParams{TenantID: a.TenantID(), ID: id}); err != nil {
			return dictionaryErr(err)
		}
		return s.recordCard(ctx, tx, a, ActionCompanyLabelDeleted, id.String(), nil)
	})
	if err != nil {
		return cardErr("delete company label", err)
	}
	return nil
}

// dictionaryErr names the refusals of a dictionary row's write by the constraint that raised them.
func dictionaryErr(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrUnknownDictionaryEntry
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23503" &&
		(pg.ConstraintName == "employees_position_fk" || pg.ConstraintName == "employees_company_label_fk") {
		return ErrDictionaryEntryInUse
	}
	return err
}

// EmploymentTypeLabels reads the business's own words for the three employment types; a type with no
// row has none (the screen shows its default word).
func (s *Staff) EmploymentTypeLabels(ctx context.Context, tenantID uuid.UUID) (map[string]string, error) {
	if tenantID == uuid.Nil {
		return nil, errors.New("tenant: tenant id is required")
	}
	out := map[string]string{}
	err := s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := store.New(tx).ListEmploymentTypeLabels(ctx, tenantID)
		for _, r := range rows {
			out[r.EmploymentType] = r.Label
		}
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("tenant: list employment type labels: %w", err)
	}
	return out, nil
}

// SetEmploymentTypeLabel sets the business's word for one of the three fixed employment types. The
// value never changes; only its label does.
func (s *Staff) SetEmploymentTypeLabel(ctx context.Context, a CardActor, employmentType, label string) error {
	if !slices.Contains(employmentTypes, employmentType) {
		return cardFieldErr("employment_type")
	}
	label, ok := cleanLabel(label, 60)
	if !ok {
		return cardFieldErr("label")
	}
	err := s.withCard(ctx, a, func(ctx context.Context, tx pgx.Tx, q *store.Queries) error {
		tenantID := a.TenantID()
		current, err := q.GetEmploymentTypeLabel(ctx, store.GetEmploymentTypeLabelParams{TenantID: tenantID, EmploymentType: employmentType})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			if _, err := q.InsertEmploymentTypeLabel(ctx, store.InsertEmploymentTypeLabelParams{
				EmploymentType: employmentType, Label: label, TenantID: tenantID}); err != nil {
				return err
			}
		case err != nil:
			return err
		case current == label:
			return ErrCardUnchanged
		default:
			if _, err := q.UpdateEmploymentTypeLabel(ctx, store.UpdateEmploymentTypeLabelParams{
				Label: label, TenantID: tenantID, EmploymentType: employmentType}); err != nil {
				return err
			}
		}
		return s.recordCard(ctx, tx, a, ActionEmploymentTypeLabelChanged, employmentType, cardDetail{Fields: []string{"label"}})
	})
	if err != nil {
		return cardErr("set employment type label", err)
	}
	return nil
}
