package tenant

// card.go -- THE PERSON CARD'S SCREENS (M17-06; docs/plan/m17-ik.md M17-06, HR-REF §1.3.1-§1.3.5, ADR 0052 K6, Ç1):
// the card read in the request's view, the rename, the directory's counts and the own-card rule the card's writers
// share. The write rules of the fields themselves are employeecard.go's, payperiods.go's and employeepersonal.go's.
//
// 🔴 THE CARD IS READ IN THE REQUEST'S VIEW, FIRST. GetEmployeeCardInView carries the view inside the statement
// (M17-04's handover): a person of another branch is no row -- ErrUnknownEmployee, exactly like a person who does not
// exist. Every other read of the card runs after it, in the same transaction, and only when it answered; the unit
// history and the activity ALSO carry the view in their own statements (M17-06 round 2: the unit history masks a row
// of a venue the view does not show), and the pay periods -- M17-05's statement, shared with its writer -- and the
// person's business day (personCutoffTx, M17-06 round 3) are ORDER-PROTECTED: read here only after the card's in-view
// read answered (TestCardReads_TheOrderProtectedReadsFollowTheViewRead).
//
// 🔴 NO PERSONAL DETAIL HERE. Card carries no personal field; the screen reads those through Staff.PersonalDetails,
// whose callers are a closed list (personaldetails_scan_test.go). The directory's birthday count is
// employeepersonal.go's (a count, never a value).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
)

// ActionEmployeeRenamed is the card's rename. Its detail names the field, never the name (§7: a name in an
// append-only row is a copy nothing can erase).
const ActionEmployeeRenamed = "employee.renamed"

// ErrOwnCardField: a linked manager (ADR 0037, 00129) changed a protected field of their OWN employee row --
// fixed_hours, standard_hours_per_day, employment_type, registration_status, hire_date, the pay periods or their
// own day cutoff -- and 00132's belt refused it (42501). The writers wrap the belt's error with it (ownCardBelt:
// SetEmployment/UpdateEmployment, SetPayType, DayCutoffs.Set for a person's cutoff, and Staff.Add's born row and hire
// date -- the add carries a link, 00135), so a caller tells it apart
// and the database's refusal stays in the chain. The card's form refuses its press before the write (layer one); the
// business-day block does not, and answers this error with its "own-card" sentence. The belt is the only layer in the
// domain: an owner may, stamped self_decided.
var ErrOwnCardField = errors.New("tenant: a manager cannot change the protected fields of their own card")

// ownCardBelt names 00132's own-card refusal (SQLSTATE 42501, its two messages) as ErrOwnCardField, keeping the
// database's error wrapped; any other error -- and one already named -- is returned as it is.
func ownCardBelt(err error) error {
	if errors.Is(err, ErrOwnCardField) {
		return err
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "42501" && strings.Contains(pg.Message, "of their own employee row") {
		return fmt.Errorf("%w: %w", ErrOwnCardField, err)
	}
	return err
}

// protectedEmploymentFields are the employment fields 00132's belt protects on a linked row (M17-05's "öz-kart
// alanları"); termination_date is M17-07's and the day cutoff DayCutoffs'.
var protectedEmploymentFields = []string{"employment_type", "fixed_hours", "hire_date", "registration_status",
	"standard_hours_per_day"}

// ProtectedEmploymentField reports whether field (employmentChanges' name) is one of the own-card belt's fields.
func ProtectedEmploymentField(field string) bool {
	return slices.Contains(protectedEmploymentFields, field)
}

// ownCard is the own-card rule inside a card write's transaction: whether the row is linked to the actor, and
// whether the actor is an owner (who may, stamped self_decided -- permission.ActOwnCardFields).
type ownCard struct {
	linked bool
	owner  bool
}

// readOwnCard reads the person's link and the actor's role in tx (the row already locked by the caller).
func readOwnCard(ctx context.Context, tx pgx.Tx, q *store.Queries, a CardActor, employeeID uuid.UUID) (ownCard, error) {
	link, err := q.GetEmployeeCardLink(ctx, store.GetEmployeeCardLinkParams{TenantID: a.TenantID(), ID: employeeID})
	if err != nil {
		return ownCard{}, err
	}
	if link == nil || *link != a.AdminUserID() {
		return ownCard{}, nil
	}
	actor, err := adminauth.ReadActor(ctx, tx, a.TenantID(), a.AdminUserID())
	if err != nil {
		return ownCard{}, fmt.Errorf("read the writing account: %w", adminauth.ScopeUnavailable(err))
	}
	return ownCard{linked: true, owner: permission.Decide(actor, permission.ActOwnCardFields, permission.Target{OwnRecord: true}).Allow}, nil
}

// selfDecided: a protected change of a row linked to the actor, by an owner -- the trail row says so.
func (o ownCard) selfDecided(protectedChange bool) bool {
	return o.linked && o.owner && protectedChange
}

// ------------------------------------------------------------------------------- the read --

// UnitHistoryRow is one row of the card's unit history, with the unit's names. A row whose venue the view does not
// show is InView false with no names (ListEmployeeUnitHistory masks it): only its dates are the screen's.
type UnitHistoryRow struct {
	EffectiveFrom  time.Time // a Monday, as a calendar day (midnight UTC)
	InView         bool
	LocationName   string
	DepartmentName string
}

// CardActivity is one row of the card's "Recent activities": a trail row of the person's pay type or business-day
// changes, with the writer's value-free detail read back.
type CardActivity struct {
	Action string
	At     time.Time
	// PayType and StartDate: a pay type write's.
	PayType   string
	StartDate string
	// From and To: a business-day change's clock times ("05:00"; "" for none).
	From, To string
	// Fields: an employment write's changed field names.
	Fields []string
}

// cardActivityActions are the trail rows the feed reads (HR-REF §1.3.2/8: pay type records and business-day events;
// the employment write's field names beside them).
var cardActivityActions = []string{ActionEmployeePayTypeSet, ActionEmployeeDayCutoffUpdated, ActionEmployeeEmploymentUpdated}

// Card is the person card, read in a view.
type Card struct {
	ID          uuid.UUID
	Name        string
	Status      string
	Code        string // employee_code: display only (Q75 deferred -- only /v1 writes it)
	ExternalRef string
	Role        string
	// LinkedAdmin is the ADR 0037 link (00129), nil when none.
	LinkedAdmin    *uuid.UUID
	LocationID     *uuid.UUID
	LocationName   string
	DepartmentID   *uuid.UUID
	DepartmentName string
	Employment     Employment
	PositionName   string
	CompanyCode    string
	CompanyName    string
	TypeLabels     map[string]string
	PayPeriods     []PayPeriod
	Units          []UnitHistoryRow
	Activity       []CardActivity
	Zone           *time.Location
	// BusinessDay is the cutoff the tap uses for the person and its source (DayCutoffs.Person's value), read in the
	// card's own transaction after the in-view read; nil for an archived person (they tap nothing).
	BusinessDay *PersonCutoff
	// AnonymisedAt is when the person was anonymised from the panel (Q13 S6, 00181), nil when they were not. The card's
	// name is then the placeholder; the time and leave records stay.
	AnonymisedAt *time.Time
}

// Anonymised reports whether the person was anonymised (Q13 S6).
func (c Card) Anonymised() bool { return c.AnonymisedAt != nil }

// Archived reports whether the person is archived (deactivated; ADR 0052 K3).
func (c Card) Archived() bool { return c.Status == statusDeactivated }

// zoneOf loads a business's zone, UTC when it cannot be loaded (a screen's dates only).
func zoneOf(name string) *time.Location {
	if name == "" || name == "Local" {
		return time.UTC
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return time.UTC
	}
	return loc
}

// CardOpensIn is the person card's scope in Go: GetEmployeeCardInView's predicate (scope_all OR e.location_id =
// ANY(scope_locations)) over the person's profile venue -- head office's view opens every card, a person with no
// profile venue included; a branch's opens a card only when the profile venue is one of its venues. A page that links
// the card asks this, so a link never opens the card's 404; the card's own read stays the gate
// (TestCardOpensInDB_IsTheCardsOwnAnswer pins the two together).
func CardOpensIn(view permission.View, profile *uuid.UUID) bool {
	return view.All() || (profile != nil && view.Shows(*profile))
}

// Card reads one person's card in view. A person the view does not show, one of another business and one that
// does not exist are all ErrUnknownEmployee.
func (s *Staff) Card(ctx context.Context, tenantID, employeeID uuid.UUID, view permission.View) (Card, error) {
	if tenantID == uuid.Nil || employeeID == uuid.Nil {
		return Card{}, ErrUnknownEmployee
	}
	var out Card
	err := s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := store.New(tx)
		r, err := q.GetEmployeeCardInView(ctx, store.GetEmployeeCardInViewParams{
			TenantID: tenantID, ID: employeeID, ScopeAll: view.All(), ScopeLocations: view.Locations(),
		})
		if err != nil {
			return err
		}
		out = Card{
			ID: r.ID, Name: r.FullName, Status: r.Status, Code: deref(r.EmployeeCode), ExternalRef: deref(r.ExternalRef),
			Role: deref(r.Role), LinkedAdmin: r.AdminUserID,
			LocationID: r.LocationID, LocationName: deref(r.LocationName),
			DepartmentID: r.DepartmentID, DepartmentName: deref(r.DepartmentName),
			Employment: Employment{
				HireDate: dayOf(r.HireDate), TerminationDate: dayOf(r.TerminationDate),
				EmploymentType: r.EmploymentType, RegistrationStatus: r.RegistrationStatus,
				FixedHours: r.FixedHours, StandardHoursPerDay: r.StandardHoursPerDay,
				PositionID: r.PositionID, CompanyLabelID: r.CompanyLabelID, DefaultPayType: r.DefaultPayType,
			},
			PositionName: deref(r.PositionName), CompanyCode: deref(r.CompanyCode), CompanyName: deref(r.CompanyName),
			TypeLabels:   map[string]string{},
			AnonymisedAt: r.AnonymisedAt,
		}
		clock, err := q.GetTenantClock(ctx, tenantID)
		if err != nil {
			return fmt.Errorf("read the business's zone: %w", err)
		}
		out.Zone = zoneOf(clock.Timezone)
		labels, err := q.ListEmploymentTypeLabels(ctx, tenantID)
		if err != nil {
			return fmt.Errorf("read the employment type labels: %w", err)
		}
		for _, l := range labels {
			out.TypeLabels[l.EmploymentType] = l.Label
		}
		periods, err := q.ListEmployeePayPeriods(ctx, store.ListEmployeePayPeriodsParams{TenantID: tenantID, EmployeeID: employeeID})
		if err != nil {
			return fmt.Errorf("read the pay periods: %w", err)
		}
		out.PayPeriods = payPeriodsOf(periods)
		units, err := q.ListEmployeeUnitHistory(ctx, store.ListEmployeeUnitHistoryParams{
			TenantID: tenantID, EmployeeID: employeeID, ScopeAll: view.All(), ScopeLocations: view.Locations(),
		})
		if err != nil {
			return fmt.Errorf("read the unit history: %w", err)
		}
		for _, u := range units {
			out.Units = append(out.Units, UnitHistoryRow{
				EffectiveFrom: civilDay(u.EffectiveFrom.Time), InView: u.InView,
				LocationName: u.LocationName, DepartmentName: u.DepartmentName,
			})
		}
		acts, err := q.ListEmployeeCardActivity(ctx, store.ListEmployeeCardActivityParams{
			TenantID: tenantID, Target: employeeID.String(), Actions: cardActivityActions,
			EmployeeID: employeeID, ScopeAll: view.All(), ScopeLocations: view.Locations(),
		})
		if err != nil {
			return fmt.Errorf("read the card's activity: %w", err)
		}
		for _, a := range acts {
			out.Activity = append(out.Activity, cardActivityOf(a.Action, a.At, []byte(a.Detail)))
		}
		if out.Archived() {
			return nil
		}
		day, err := personCutoffTx(ctx, q, tenantID, employeeID, s.now())
		switch {
		case errors.Is(err, ErrUnknownEmployee):
			// load() leaves out a person it does not resolve a cutoff for; the card then has no line.
		case err != nil:
			return fmt.Errorf("read the business day: %w", err)
		default:
			out.BusinessDay = &day
		}
		return nil
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Card{}, ErrUnknownEmployee
	}
	if err != nil {
		return Card{}, fmt.Errorf("tenant: read the card: %w", err)
	}
	return out, nil
}

// cardActivityOf reads one trail row's detail into the feed's words. A detail that does not decode shows the action
// alone: the feed is a view of the trail, never a reason to refuse the card.
func cardActivityOf(action string, at time.Time, detail []byte) CardActivity {
	out := CardActivity{Action: action, At: at}
	var d struct {
		PayType   string   `json:"pay_type"`
		StartDate string   `json:"start_date"`
		From      string   `json:"from"`
		To        string   `json:"to"`
		Fields    []string `json:"fields"`
	}
	if len(detail) > 0 && json.Unmarshal(detail, &d) == nil {
		out.PayType, out.StartDate, out.From, out.To, out.Fields = d.PayType, d.StartDate, d.From, d.To, d.Fields
	}
	return out
}

// ----------------------------------------------------------------------------- the rename --

// panelNameCase is HR-REF §1.2.1 (3) for the panel's ONE name field (M17-06): every word, and every part of a word
// after a hyphen, starts with a capital and goes on in lower case -- "  anna   maria " is "Anna Maria",
// "jean-pierre" is "Jean-Pierre". The source's upper-case surname needs a surname field the panel does not have
// (the named cost: "McDonald" is stored "Mcdonald"). /v1's names are NOT normalised (apiPersonName; v1's contract
// until Faz F) -- TestPanelName_IsNormalisedAndTheAPIsIsNot pins the difference.
func panelNameCase(s string) string {
	words := strings.Fields(s)
	for i, w := range words {
		parts := strings.Split(w, "-")
		for j, p := range parts {
			parts[j] = titleWord(p)
		}
		words[i] = strings.Join(parts, "-")
	}
	return strings.Join(words, " ")
}

func titleWord(p string) string {
	if p == "" {
		return p
	}
	r, n := utf8.DecodeRuneInString(p)
	return string(unicode.ToTitle(r)) + strings.ToLower(p[n:])
}

// Rename sets the person's name (the panel's rule, normalised) and records that it changed -- the field's name, never
// the value. The same name is ErrCardUnchanged.
func (s *Staff) Rename(ctx context.Context, a CardActor, employeeID uuid.UUID, raw string) (string, error) {
	if employeeID == uuid.Nil {
		return "", ErrUnknownEmployee
	}
	name, err := panelPersonName(raw)
	if err != nil {
		return "", err
	}
	err = s.withCard(ctx, a, func(ctx context.Context, tx pgx.Tx, q *store.Queries) error {
		locked, err := q.LockEmployeeName(ctx, store.LockEmployeeNameParams{TenantID: a.TenantID(), ID: employeeID})
		if err != nil {
			return err
		}
		// Q13 S6: an anonymised person keeps the placeholder -- no name is written back (the lock's read).
		if locked.Anonymised {
			return ErrAlreadyAnonymised
		}
		if locked.FullName == name {
			return ErrCardUnchanged
		}
		if _, err := q.SetEmployeeFullName(ctx, store.SetEmployeeFullNameParams{FullName: name, TenantID: a.TenantID(), ID: employeeID}); err != nil {
			return err
		}
		return s.recordCard(ctx, tx, a, ActionEmployeeRenamed, employeeID.String(), cardDetail{Fields: []string{"full_name"}})
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrUnknownEmployee
	}
	if err != nil {
		return "", cardErr("rename", err)
	}
	return name, nil
}

// --------------------------------------------------------------------------- the directory --

// DirectoryFilter is the People directory's filtered set (M17-06): the roster's own filters, the same words, in the
// request's view. "" or nil narrows nothing.
type DirectoryFilter struct {
	Name               string // a fragment, NOT escaped (this layer escapes ILIKE's wildcards)
	Status             string
	LocationID         *uuid.UUID
	DepartmentID       *uuid.UUID
	EmploymentType     string
	RegistrationStatus string
	PayType            string
	View               permission.View
}

// DirectoryCounts are the directory's stat cards, counted from the filtered set (HR-REF §1.3.1).
type DirectoryCounts struct {
	Total, OnBooks, Units, NewHires, UpcomingBirthdays int
}

// newHireDays and birthdayDays are the two cards' windows: hired in the last 30 days, a birthday in the coming 7
// (today included).
const (
	newHireDays  = 30
	birthdayDays = 7
)

func optionalText(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// likeFragment escapes ILIKE's wildcards in a fragment (the roster's own rule: what travels is what was typed).
func likeFragment(s string) *string {
	if s == "" {
		return nil
	}
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	e := r.Replace(s)
	return &e
}

// DirectoryCounts counts the directory's cards for f, in the business's zone today, in one transaction.
func (s *Staff) DirectoryCounts(ctx context.Context, tenantID uuid.UUID, f DirectoryFilter) (DirectoryCounts, error) {
	if tenantID == uuid.Nil {
		return DirectoryCounts{}, errors.New("tenant: tenant id is required")
	}
	var out DirectoryCounts
	err := s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := store.New(tx)
		clock, err := q.GetTenantClock(ctx, tenantID)
		if err != nil {
			return fmt.Errorf("read the business's zone: %w", err)
		}
		today := civilDay(s.now().In(zoneOf(clock.Timezone)))
		since := today.AddDate(0, 0, -newHireDays)
		row, err := q.CountDirectory(ctx, store.CountDirectoryParams{
			HiredSince: pgDate(&since), Today: pgDate(&today), TenantID: tenantID,
			ScopeAll: f.View.All(), ScopeLocations: f.View.Locations(),
			Status: optionalText(f.Status), LocationID: f.LocationID, DepartmentID: f.DepartmentID,
			FullName: likeFragment(f.Name), EmploymentType: optionalText(f.EmploymentType),
			RegistrationStatus: optionalText(f.RegistrationStatus), PayType: optionalText(f.PayType),
		})
		if err != nil {
			return fmt.Errorf("count the directory: %w", err)
		}
		out.Total, out.OnBooks, out.Units, out.NewHires = int(row.Total), int(row.OnBooks), int(row.Units), int(row.NewHires)
		n, err := s.upcomingBirthdayCount(ctx, q, tenantID, f, today)
		if err != nil {
			return err
		}
		out.UpcomingBirthdays = n
		return nil
	})
	if err != nil {
		return DirectoryCounts{}, fmt.Errorf("tenant: directory counts: %w", err)
	}
	return out, nil
}

// birthdayMonthDays are the coming days as 'MM-DD' from today on: the year boundary falls out of the calendar, and a
// 29 February birthday is counted on 28 February in a year that has no 29th.
func birthdayMonthDays(today time.Time, days int) []string {
	out := make([]string, 0, days+1)
	for i := 0; i < days; i++ {
		d := today.AddDate(0, 0, i)
		out = append(out, d.Format("01-02"))
		if d.Month() == time.February && d.Day() == 28 && !isLeap(d.Year()) {
			out = append(out, "02-29")
		}
	}
	return out
}

func isLeap(y int) bool { return y%4 == 0 && (y%100 != 0 || y%400 == 0) }
