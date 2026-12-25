package tenant

// employmentapi.go -- /v1's employment of one person (M17-43; docs/plan/m17-ik.md M17-43, migration 00167):
// PUT and GET /v1/employees/{ref}/employment. The home venue (and the dated unit row it starts), the employment
// fields and the dated pay type, written inside the /v1 runner's transaction (apikey.Writes).
//
// THE PUT REPLACES (the coordinator's 10 (i)): an employment field the body leaves out is cleared -- no type, no
// registration status, no hire date, contractHours 0, standardHoursPerDay 8 (the columns' defaults). TWO NAMED
// EXCEPTIONS (EK 2 (C)): a left-out locationRef leaves the home venue and the unit history as they are, and a left-out
// payType leaves the pay periods as they are (a period is history; there is no "none"). The handler refuses an
// explicit null of either; this file only ever sees "not sent" or a value. terminationDate is not written: its one
// writer is the archive (M17-07). The position and the company label are the panel's and are kept.
//
// A NEW VENUE MOVES THE PROFILE NOW AND THE UNIT ON A MONDAY (units.go's rule): the department is cleared (/v1 names
// none; the panel chooses one), and the unit row (venue, no department) counts from the next Monday -- or, for the
// person's FIRST row, from their hire week's Monday (this week's with no hire date), clamped past the latest locked
// week at or after it (the card's choice 5 (i)): a first row reaches every later week, and the lock events need not be
// consecutive, so the clamp reads Hold's onward set. 00161's belt (00167) checks the same row from its week on.
//
// THE LOCK ORDER (choice 5), with ONE NAMED EXCEPTION: the runner's marker, its lazy delete and its idempotency claim
// come first (ADR 0028 §8: the claim is the work's transaction's); their rows are the business's, the key's and the
// Idempotency-Key's, and no writer holding a unit key touches api_idempotency, so there is no cycle. Then the reads
// without locks, the unit keys shared (WeekHolder -- worklock.Hold), the person's row (LockEmployeeForAPI), the
// person's pay-period key, and the unit read again: a difference is ErrUnitChanged at once -- /v1 does not retry inside
// the transaction (the claim would retry with it); the client repeats with its Idempotency-Key (503).
//
// THE TRAIL (K-23): the actions are the panel's (employee.employment_updated, employee.moved, employee.pay_type_set),
// detail.via names the API and actor_id the key or grant. Field NAMES, ids, a type and dates -- never a value of a
// person. A request that changes nothing writes no trail row.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/store"
)

// FieldLocationRef is the employment PUT's home venue ref (M17-43).
const FieldLocationRef EmployeeField = "location_ref"

// The /v1 employment refusals.
var (
	// ErrEmployeeArchived: the ref's newest row is archived (deactivated). PUT refuses it (422); GET reads it.
	ErrEmployeeArchived = errors.New("tenant: the employee is archived")
	// ErrUnknownVenueRef: no venue of this business holds the locationRef -- the same answer for a ref another
	// business holds, a holding peer's included (the card's Kabul 6).
	ErrUnknownVenueRef = errors.New("tenant: this business has no venue with that ref")
)

// The employment fields a PUT leaves out (the columns' defaults, 00124).
const (
	apiDefaultContractHours       = "0"
	apiDefaultStandardHoursPerDay = "8"
)

// The day bounds of the dated values (the card's: a year /v1 can name and the database can hold).
const (
	apiEarliestYear = 1900
	apiLatestYear   = 9999
)

// EmploymentPut is one PUT /v1/employees/{ref}/employment, as the handler parsed it. A nil pointer is a field the body
// left out or sent as null (the handler has already refused a null locationRef or payType).
type EmploymentPut struct {
	// TenantID is the key's tenant -- the ONE authority (ADR 0028 §2).
	TenantID uuid.UUID
	// ActorID is the key's or the grant's id (K-23).
	ActorID uuid.UUID
	// Via is K-23's detail.via. Required.
	Via string
	// ClientID is detail.client_id for an OAuth grant ("app_<uuid>"), "" for an API key.
	ClientID string

	ExternalRef string
	// LocationRef nil: not sent -- the venue and the unit history stay as they are.
	LocationRef         *string
	EmploymentType      *string
	RegistrationStatus  *string
	ContractHours       *string // nil: 0
	StandardHoursPerDay *string // nil: 8
	HireDate            *workweek.Date
	// PayType nil: not sent -- the pay periods stay as they are. PayTypeFrom is its start, read only with it.
	PayType     *string
	PayTypeFrom workweek.Date
}

// APIEmployment is what GET and PUT /v1/employees/{ref}/employment answer.
//
// unitFrom, payType and payTypeFrom describe where the person is HEADED: the newest-starting unit row and the
// newest-starting pay period (the resolver's own rule on the last day there is), so a PUT's answer shows the values it
// just wrote even when they count from a later Monday or day. LocationRef is the home venue's ref -- nil when the
// person has no home venue, or when the venue was opened in the panel and carries no ref.
type APIEmployment struct {
	EmployeeID          uuid.UUID
	LocationRef         *string
	UnitFrom            *workweek.Date
	EmploymentType      *string
	RegistrationStatus  *string
	ContractHours       string
	StandardHoursPerDay string
	PayType             *string
	PayTypeFrom         *workweek.Date
	HireDate            *workweek.Date
	TerminationDate     *workweek.Date
}

// EmploymentPutResult is a PUT's answer: the employment as it now is, and whether anything was written.
type EmploymentPutResult struct {
	Employment APIEmployment
	Changed    bool
}

// apiEmploymentDetail is employee.employment_updated's detail from /v1: the field names that changed.
type apiEmploymentDetail struct {
	apiEmployeeDetail
	Fields []string `json:"fields"`
}

// apiMoveDetail is employee.moved's detail from /v1 (moveDetail's keys, ids as text, "" for none).
type apiMoveDetail struct {
	apiEmployeeDetail
	FromLocationID   string `json:"from_location_id"`
	ToLocationID     string `json:"to_location_id"`
	FromDepartmentID string `json:"from_department_id"`
	ToDepartmentID   string `json:"to_department_id"`
	UnitFrom         string `json:"unit_from"`
}

// apiPayTypeDetail is employee.pay_type_set's detail from /v1 (payTypeDetail's keys).
type apiPayTypeDetail struct {
	apiEmployeeDetail
	PayType   string `json:"pay_type"`
	StartDate string `json:"start_date"`
	InPlace   bool   `json:"in_place"`
	Closed    int    `json:"closed"`
}

// apiDay is a Date as the card's Employment carries one (midnight UTC).
func apiDay(d *workweek.Date) *time.Time {
	if d == nil {
		return nil
	}
	t := time.Date(d.Year, d.Month, d.Day, 0, 0, 0, 0, time.UTC)
	return &t
}

func apiDateOf(d pgtype.Date) *workweek.Date {
	if !d.Valid {
		return nil
	}
	w := workweek.DateIn(d.Time, time.UTC)
	return &w
}

func validAPIDay(d workweek.Date) bool {
	return d.Valid() && d.Year >= apiEarliestYear && d.Year <= apiLatestYear
}

// cleanEmployment is the PUT's employment fields as the card's Employment, with the defaults a left-out field takes;
// the position, the company label and the default pay type are the locked row's (set by the writer).
func cleanEmployment(c EmploymentPut) (Employment, error) {
	e := Employment{
		EmploymentType: c.EmploymentType, RegistrationStatus: c.RegistrationStatus,
		FixedHours: apiDefaultContractHours, StandardHoursPerDay: apiDefaultStandardHoursPerDay,
		DefaultPayType: PayHourly, // a placeholder for the check; the writer puts the locked row's back
	}
	if c.ContractHours != nil {
		e.FixedHours = *c.ContractHours
	}
	if c.StandardHoursPerDay != nil {
		e.StandardHoursPerDay = *c.StandardHoursPerDay
	}
	if c.HireDate != nil {
		if !validAPIDay(*c.HireDate) {
			return Employment{}, cardFieldErr("hire_date")
		}
		e.HireDate = apiDay(c.HireDate)
	}
	if err := checkEmployment(e); err != nil {
		return Employment{}, err
	}
	// 0 < standard_hours_per_day <= 24 (00124's CHECK), said by field before the database would abort the transaction.
	if h, err := workweek.ParseCentiHours(e.StandardHoursPerDay); err != nil || h <= 0 || h > 24*100 {
		return Employment{}, cardFieldErr("standard_hours_per_day")
	}
	return e, nil
}

// unitPlan is what a PUT's venue does to the unit history, read from the rows as they stand.
type unitPlan struct {
	move  bool          // the home venue changes
	first bool          // the person has no unit row yet
	unit  Unit          // the new unit: the venue, no department
	week  workweek.Week // the week the new row counts from, before the clamp
	weeks []UnitWeek    // what the write holds
}

func (p unitPlan) same(o unitPlan) bool {
	return p.move == o.move && p.first == o.first && p.week == o.week && SameUnitWeeks(p.weeks, o.weeks)
}

// planUnit reads the person's venue and unit history and decides what venue does to them. A nil venue (not sent) and
// the venue the person already has plan nothing.
func (s *Staff) planUnit(ctx context.Context, q *store.Queries, tenantID, employeeID uuid.UUID, venue *uuid.UUID,
	hire *workweek.Date) (unitPlan, error) {
	if venue == nil {
		return unitPlan{}, nil
	}
	r, err := q.GetEmployeeEmploymentAPI(ctx, store.GetEmployeeEmploymentAPIParams{TenantID: tenantID, ID: employeeID})
	if err != nil {
		return unitPlan{}, fmt.Errorf("read the person's venue: %w", err)
	}
	if r.LocationID != nil && *r.LocationID == *venue {
		return unitPlan{}, nil
	}
	today, err := s.businessToday(ctx, q, tenantID)
	if err != nil {
		return unitPlan{}, err
	}
	got, err := q.ListPersonUnitAssignments(ctx, store.ListPersonUnitAssignmentsParams{TenantID: tenantID, EmployeeID: employeeID})
	if err != nil {
		return unitPlan{}, fmt.Errorf("read the person's units: %w", err)
	}
	p := unitPlan{move: true, first: len(got) == 0, unit: Unit{LocationID: *venue}}
	if p.first {
		h := workweek.Date{}
		if hire != nil {
			h = *hire
		}
		p.week = workweek.HireWeek(h, today)
		p.weeks = []UnitWeek{{Unit: p.unit, Week: p.week, Onward: true}}
		return p, nil
	}
	rows := make([]UnitAssignment, 0, len(got))
	for _, g := range got {
		rows = append(rows, UnitAssignment{
			ID: g.ID, EmployeeID: g.EmployeeID,
			Unit:          Unit{LocationID: g.LocationID, DepartmentID: g.DepartmentID},
			EffectiveFrom: workweek.DateIn(g.EffectiveFrom.Time, time.UTC),
			CreatedAt:     g.CreatedAt,
		})
	}
	p.week = workweek.TransferWeek(today)
	p.weeks = []UnitWeek{{Unit: p.unit, Week: p.week}}
	if old, ok := ResolveUnits(rows, p.week.Monday())[employeeID]; ok {
		p.weeks = append(p.weeks, UnitWeek{Unit: old.Unit, Week: p.week})
	}
	p.weeks = NormalUnitWeeks(p.weeks)
	return p, nil
}

// clampFirst is a first row's start (choice 5 (i)): the Monday after the latest week of locked, the unit's, at or
// after week -- or week's own Monday when none is.
func clampFirst(unit Unit, week workweek.Week, locked []UnitWeek) workweek.Week {
	start := week
	for _, l := range locked {
		// start only moves later, so a week before it -- week's own earlier ones included -- is passed over.
		if l.Unit.UnitText() == unit.UnitText() && !l.Week.Monday().Before(start.Monday()) {
			start = l.Week.Next()
		}
	}
	return start
}

// employmentSubject is the ref's live row; an archived newest row is ErrEmployeeArchived, no row ErrUnknownEmployee.
func employmentSubject(ctx context.Context, q *store.Queries, tenantID uuid.UUID, ref string) (uuid.UUID, error) {
	live, err := q.GetLiveEmployeeByExternalRef(ctx, store.GetLiveEmployeeByExternalRefParams{TenantID: tenantID, ExternalRef: &ref})
	switch {
	case err == nil:
		return live.ID, nil
	case !errors.Is(err, pgx.ErrNoRows):
		return uuid.Nil, fmt.Errorf("look the employee up: %w", err)
	}
	if _, err := q.GetLatestEmployeeByExternalRef(ctx, store.GetLatestEmployeeByExternalRefParams{TenantID: tenantID, ExternalRef: &ref}); err == nil {
		return uuid.Nil, ErrEmployeeArchived
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, fmt.Errorf("look the employee up: %w", err)
	}
	return uuid.Nil, ErrUnknownEmployee
}

// PutEmploymentTx is PUT /v1/employees/{ref}/employment inside tx (the runner's transaction, in c.TenantID's context).
// admit is the suspension checkpoint (the change class), asked before anything is written or locked.
//
// The refusals: an *EmployeeFieldError (the ref, the locationRef), a *CardFieldError (an employment field or the pay
// type, by its column), ErrProbationRegistration, ErrTerminationBeforeHire, ErrUnknownEmployee, ErrEmployeeArchived,
// ErrUnknownVenueRef, a *WeekLockedError (ErrWeekLocked), ErrUnitBusy, ErrUnitChanged, ErrEmployeeChangedConcurrently,
// and whatever admit returns.
func (s *Staff) PutEmploymentTx(ctx context.Context, tx pgx.Tx, c EmploymentPut, admit func(context.Context) error) (EmploymentPutResult, error) {
	if err := apiCommand(c.TenantID, c.ActorID, c.Via, tx); err != nil {
		return EmploymentPutResult{}, err
	}
	if admit == nil {
		return EmploymentPutResult{}, errors.New("tenant: put employment: nil checkpoint")
	}
	ref, err := apiExternalRef(c.ExternalRef)
	if err != nil {
		return EmploymentPutResult{}, fieldErr(FieldExternalRef, err)
	}
	var venueRef string
	if c.LocationRef != nil {
		if venueRef, err = apiExternalRef(*c.LocationRef); err != nil {
			return EmploymentPutResult{}, fieldErr(FieldLocationRef, err)
		}
	}
	next, err := cleanEmployment(c)
	if err != nil {
		return EmploymentPutResult{}, err
	}
	if c.PayType != nil {
		if !slices.Contains(payTypes, *c.PayType) {
			return EmploymentPutResult{}, cardFieldErr("pay_type")
		}
		if !validAPIDay(c.PayTypeFrom) {
			return EmploymentPutResult{}, cardFieldErr("start_date")
		}
	}
	out, err := s.putEmployment(ctx, tx, c, ref, venueRef, next, admit)
	if week, ok := WeekBelt(err); ok {
		return EmploymentPutResult{}, week
	}
	if err != nil {
		return EmploymentPutResult{}, err
	}
	return out, nil
}

func (s *Staff) putEmployment(ctx context.Context, tx pgx.Tx, c EmploymentPut, ref, venueRef string, next Employment,
	admit func(context.Context) error) (EmploymentPutResult, error) {
	q := store.New(tx)
	id, err := employmentSubject(ctx, q, c.TenantID, ref)
	if err != nil {
		return EmploymentPutResult{}, err
	}
	var venue *uuid.UUID
	if c.LocationRef != nil {
		v, err := q.GetLocationIDByExternalRef(ctx, store.GetLocationIDByExternalRefParams{TenantID: c.TenantID, ExternalRef: &venueRef})
		if errors.Is(err, pgx.ErrNoRows) {
			return EmploymentPutResult{}, ErrUnknownVenueRef
		}
		if err != nil {
			return EmploymentPutResult{}, fmt.Errorf("tenant: put employment: resolve the venue: %w", err)
		}
		venue = &v
	}
	if err := admit(ctx); err != nil {
		return EmploymentPutResult{}, err
	}
	before, err := s.planUnit(ctx, q, c.TenantID, id, venue, c.HireDate)
	if err != nil {
		return EmploymentPutResult{}, err
	}
	// THE UNIT KEYS (choice 5): after the runner's claim (the named exception above), before every lock of this write.
	var locked []UnitWeek
	if len(before.weeks) > 0 && s.weeks != nil {
		if locked, err = s.weeks.Hold(ctx, tx, c.TenantID, before.weeks); err != nil {
			return EmploymentPutResult{}, err
		}
	}
	row, err := q.LockEmployeeForAPI(ctx, store.LockEmployeeForAPIParams{TenantID: c.TenantID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return EmploymentPutResult{}, ErrEmployeeChangedConcurrently
	}
	if err != nil {
		return EmploymentPutResult{}, fmt.Errorf("tenant: put employment: lock the employee: %w", err)
	}
	if row.Status == statusDeactivated || row.ExternalRef == nil || *row.ExternalRef != ref {
		return EmploymentPutResult{}, ErrEmployeeChangedConcurrently
	}
	if c.PayType != nil {
		if _, err := q.LockEmployeePayPeriods(ctx, store.LockEmployeePayPeriodsParams{TenantID: c.TenantID, EmployeeID: id}); err != nil {
			return EmploymentPutResult{}, fmt.Errorf("tenant: put employment: lock the pay periods: %w", err)
		}
	}
	plan, err := s.planUnit(ctx, q, c.TenantID, id, venue, c.HireDate)
	if err != nil {
		return EmploymentPutResult{}, err
	}
	if !plan.same(before) {
		return EmploymentPutResult{}, ErrUnitChanged
	}

	detail := apiEmployeeDetail{Via: c.Via, ClientID: c.ClientID, ExternalRef: ref}
	changed := false
	if ok, err := s.putEmploymentFields(ctx, tx, q, c, id, next, detail); err != nil {
		return EmploymentPutResult{}, err
	} else if ok {
		changed = true
	}
	if plan.move {
		if err := s.putVenue(ctx, tx, q, c, id, plan, locked, detail); err != nil {
			return EmploymentPutResult{}, err
		}
		changed = true
	}
	if c.PayType != nil {
		if ok, err := s.putPayType(ctx, tx, q, c, id, detail); err != nil {
			return EmploymentPutResult{}, err
		} else if ok {
			changed = true
		}
	}
	view, err := apiEmploymentTx(ctx, q, c.TenantID, id)
	if err != nil {
		return EmploymentPutResult{}, err
	}
	return EmploymentPutResult{Employment: view, Changed: changed}, nil
}

// putEmploymentFields writes the employment fields (SetEmployment's rules on the locked row) and reports whether any
// changed.
func (s *Staff) putEmploymentFields(ctx context.Context, tx pgx.Tx, q *store.Queries, c EmploymentPut, id uuid.UUID,
	next Employment, detail apiEmployeeDetail) (bool, error) {
	locked, err := q.LockEmployeeEmployment(ctx, store.LockEmployeeEmploymentParams{TenantID: c.TenantID, ID: id})
	if err != nil {
		return false, fmt.Errorf("tenant: put employment: lock the fields: %w", err)
	}
	before := employmentOf(store.GetEmployeeEmploymentRow(locked))
	e := next
	e.PositionID, e.CompanyLabelID, e.DefaultPayType = before.PositionID, before.CompanyLabelID, before.DefaultPayType
	e.TerminationDate = before.TerminationDate
	e.FixedHours, e.StandardHoursPerDay = normalHours(e.FixedHours), normalHours(e.StandardHoursPerDay)
	if e.HireDate != nil && before.TerminationDate != nil && civilDay(*e.HireDate).After(civilDay(*before.TerminationDate)) {
		return false, ErrTerminationBeforeHire
	}
	fields := employmentChanges(before, e)
	if len(fields) == 0 {
		return false, nil
	}
	if _, err := q.SetEmployeeEmployment(ctx, store.SetEmployeeEmploymentParams{
		HireDate: pgDate(e.HireDate), EmploymentType: e.EmploymentType, RegistrationStatus: e.RegistrationStatus,
		FixedHours: e.FixedHours, StandardHoursPerDay: e.StandardHoursPerDay,
		PositionID: e.PositionID, CompanyLabelID: e.CompanyLabelID, DefaultPayType: e.DefaultPayType,
		TenantID: c.TenantID, ID: id,
	}); err != nil {
		return false, employmentWriteErr(err)
	}
	return true, s.recordAPI(ctx, tx, c.TenantID, c.ActorID, ActionEmployeeEmploymentUpdated, id,
		apiEmploymentDetail{apiEmployeeDetail: detail, Fields: fields})
}

// putVenue moves the profile to the venue (no department) and writes the unit row the plan says.
func (s *Staff) putVenue(ctx context.Context, tx pgx.Tx, q *store.Queries, c EmploymentPut, id uuid.UUID, plan unitPlan,
	locked []UnitWeek, detail apiEmployeeDetail) error {
	was, err := q.GetEmployeeEmploymentAPI(ctx, store.GetEmployeeEmploymentAPIParams{TenantID: c.TenantID, ID: id})
	if err != nil {
		return fmt.Errorf("tenant: put employment: read the venue: %w", err)
	}
	if _, err := q.SetEmployeeLocationFromAPI(ctx, store.SetEmployeeLocationFromAPIParams{
		TenantID: c.TenantID, ID: id, LocationID: plan.unit.LocationID,
	}); errors.Is(err, pgx.ErrNoRows) {
		return ErrUnknownVenueRef
	} else if err != nil {
		return fmt.Errorf("tenant: put employment: move the venue: %w", err)
	}
	from := plan.week
	if plan.first {
		from = clampFirst(plan.unit, plan.week, locked)
	} else if len(locked) > 0 {
		// THE WEEK LOCK, AT THE UNIT STEP (Move's rule): the old or the new unit's week of the move is locked.
		return Locked(locked[0])
	}
	if _, err := q.InsertEmployeeUnitAssignmentAPI(ctx, store.InsertEmployeeUnitAssignmentAPIParams{
		EffectiveFrom: pgDay(from.Monday()), TenantID: c.TenantID, EmployeeID: id,
	}); err != nil {
		return fmt.Errorf("tenant: put employment: write the unit row: %w", err)
	}
	return s.recordAPI(ctx, tx, c.TenantID, c.ActorID, ActionEmployeeMoved, id, apiMoveDetail{
		apiEmployeeDetail: detail,
		FromLocationID:    idText(was.LocationID), ToLocationID: plan.unit.LocationID.String(),
		FromDepartmentID: idText(was.DepartmentID), ToDepartmentID: "",
		UnitFrom: from.Monday().String(),
	})
}

// putPayType writes the pay type from its start (SetPayType's rule) and reports whether anything changed.
func (s *Staff) putPayType(ctx context.Context, tx pgx.Tx, q *store.Queries, c EmploymentPut, id uuid.UUID, detail apiEmployeeDetail) (bool, error) {
	rows, err := q.ListEmployeePayPeriods(ctx, store.ListEmployeePayPeriodsParams{TenantID: c.TenantID, EmployeeID: id})
	if err != nil {
		return false, fmt.Errorf("tenant: put employment: read the pay periods: %w", err)
	}
	start := *apiDay(&c.PayTypeFrom)
	plan, unchanged := planPayType(payPeriodsOf(rows), *c.PayType, start)
	if unchanged {
		return false, nil
	}
	if plan.inPlace != nil {
		if _, err := q.SetEmployeePayPeriodType(ctx, store.SetEmployeePayPeriodTypeParams{
			PayType: *c.PayType, TenantID: c.TenantID, EmployeeID: id, ID: *plan.inPlace}); err != nil {
			return false, payPeriodErr(err)
		}
	} else {
		for pid, end := range plan.closes {
			if _, err := q.CloseEmployeePayPeriod(ctx, store.CloseEmployeePayPeriodParams{
				EndDate: pgDate(&end), TenantID: c.TenantID, EmployeeID: id, ID: pid}); err != nil {
				return false, payPeriodErr(err)
			}
		}
		if _, err := q.InsertEmployeePayPeriod(ctx, store.InsertEmployeePayPeriodParams{
			PayType: *c.PayType, StartDate: pgDate(&start), EndDate: pgDate(plan.end),
			TenantID: c.TenantID, EmployeeID: id}); err != nil {
			return false, payPeriodErr(err)
		}
	}
	return true, s.recordAPI(ctx, tx, c.TenantID, c.ActorID, ActionEmployeePayTypeSet, id, apiPayTypeDetail{
		apiEmployeeDetail: detail, PayType: *c.PayType, StartDate: c.PayTypeFrom.String(),
		InPlace: plan.inPlace != nil, Closed: len(plan.closes),
	})
}

// apiEmploymentTx reads one person's employment as /v1 answers it.
func apiEmploymentTx(ctx context.Context, q *store.Queries, tenantID, id uuid.UUID) (APIEmployment, error) {
	r, err := q.GetEmployeeEmploymentAPI(ctx, store.GetEmployeeEmploymentAPIParams{TenantID: tenantID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return APIEmployment{}, ErrUnknownEmployee
	}
	if err != nil {
		return APIEmployment{}, fmt.Errorf("tenant: read the employment: %w", err)
	}
	out := APIEmployment{
		EmployeeID: r.ID, LocationRef: r.LocationRef,
		EmploymentType: r.EmploymentType, RegistrationStatus: r.RegistrationStatus,
		ContractHours: normalHours(r.FixedHours), StandardHoursPerDay: normalHours(r.StandardHoursPerDay),
		HireDate: apiDateOf(r.HireDate), TerminationDate: apiDateOf(r.TerminationDate),
	}
	units, err := q.ListPersonUnitAssignments(ctx, store.ListPersonUnitAssignmentsParams{TenantID: tenantID, EmployeeID: id})
	if err != nil {
		return APIEmployment{}, fmt.Errorf("tenant: read the units: %w", err)
	}
	rows := make([]UnitAssignment, 0, len(units))
	for _, g := range units {
		rows = append(rows, UnitAssignment{
			ID: g.ID, EmployeeID: g.EmployeeID,
			Unit:          Unit{LocationID: g.LocationID, DepartmentID: g.DepartmentID},
			EffectiveFrom: workweek.DateIn(g.EffectiveFrom.Time, time.UTC),
			CreatedAt:     g.CreatedAt,
		})
	}
	if a, ok := ResolveUnits(rows, workweek.Date{Year: apiLatestYear, Month: time.December, Day: 31})[id]; ok {
		from := a.EffectiveFrom
		out.UnitFrom = &from
	}
	periods, err := q.ListEmployeePayPeriods(ctx, store.ListEmployeePayPeriodsParams{TenantID: tenantID, EmployeeID: id})
	if err != nil {
		return APIEmployment{}, fmt.Errorf("tenant: read the pay periods: %w", err)
	}
	if n := len(periods); n > 0 { // in start order: the last starts latest
		p := periods[n-1]
		t := p.PayType
		out.PayType = &t
		out.PayTypeFrom = apiDateOf(p.StartDate)
	}
	return out, nil
}

// APIEmploymentByRef is GET /v1/employees/{ref}/employment: the ref's newest row, an archived one included.
func (s *Staff) APIEmploymentByRef(ctx context.Context, tenantID uuid.UUID, ref string) (APIEmployment, error) {
	if tenantID == uuid.Nil {
		return APIEmployment{}, errors.New("tenant: tenant id is required")
	}
	r, err := apiExternalRef(ref)
	if err != nil {
		return APIEmployment{}, fieldErr(FieldExternalRef, err)
	}
	var out APIEmployment
	err = s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		if err := boundAPIRead(ctx, tx); err != nil {
			return err
		}
		q := store.New(tx)
		id, err := q.GetLatestEmployeeByExternalRef(ctx, store.GetLatestEmployeeByExternalRefParams{TenantID: tenantID, ExternalRef: &r})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrUnknownEmployee
		}
		if err != nil {
			return err
		}
		out, err = apiEmploymentTx(ctx, q, tenantID, id)
		return err
	})
	if err != nil {
		return APIEmployment{}, wrap("api employment", err)
	}
	return out, nil
}

// APIEmploymentByID reads one person's employment by id -- an Idempotency-Key replay's answer, as it is NOW.
func (s *Staff) APIEmploymentByID(ctx context.Context, tenantID, id uuid.UUID) (APIEmployment, error) {
	if tenantID == uuid.Nil || id == uuid.Nil {
		return APIEmployment{}, ErrUnknownEmployee
	}
	var out APIEmployment
	err := s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		if err := boundAPIRead(ctx, tx); err != nil {
			return err
		}
		var err error
		out, err = apiEmploymentTx(ctx, store.New(tx), tenantID, id)
		return err
	})
	if err != nil {
		return APIEmployment{}, wrap("api employment", err)
	}
	return out, nil
}

// EmploymentOpen reports whether the business may use /v1's employment sub-resource: only a business the operator
// marked connected to its RMS (M17-42's mark, tenants.rms_connected_at, migration 00166; the M17-43 card's choice 2).
// One plain read in its own bounded transaction (GetTenantRMSConnected); a business with no row is an error, never
// "open".
func (s *Staff) EmploymentOpen(ctx context.Context, tenantID uuid.UUID) (bool, error) {
	if tenantID == uuid.Nil {
		return false, errors.New("tenant: tenant id is required")
	}
	var open bool
	err := s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		if err := boundAPIRead(ctx, tx); err != nil {
			return err
		}
		var err error
		open, err = store.New(tx).GetTenantRMSConnected(ctx, tenantID)
		return err
	})
	if err != nil {
		return false, wrap("employment open", err)
	}
	return open, nil
}
