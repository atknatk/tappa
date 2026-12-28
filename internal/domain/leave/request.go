package leave

// request.go -- THE EMPLOYEE'S OWN LEAVE REQUEST (M17-56, U5; docs/plan/m17-ik.md M17-56; migration 00180; ADR 0052's
// M17-56 note). The person asks from the browser, signed in by the tap's session cookie (internal/handler/myleave); the
// request is a leave_records row of origin 'employee', born pending whatever the type's requires_approval says (§4.6),
// naming no writer, and head office decides it through Decide like any pending record.
//
// THE REQUESTER IS THE SESSION'S PERSON, AND ONLY THIS FILE NAMES IT TO THE DATABASE. A Requester has no exported field;
// NewRequester is called by internal/handler/myleave alone, from the verified session (a scan test holds the call site:
// TestNewRequester_IsCalledByTheStaffPageAlone). Mark is the one product writer of the request marker -- its one
// set_config, transaction-local, bound to the transaction's own business (redline R5d's requester rule) -- and 00180's
// actor belt binds an 'employee' row to it: the marker must name the row's person and the panel's actor marker must be
// empty. The panel's source marker was not widened for this (ADR 0052's note): 00132, 00135 and 00137 read any
// non-empty source as a system writer, so a request would have passed their belts.
//
// THE ORDER (the package's disclosure rule; every refusal here speaks of the person's own facts only):
//
//	1 the boundary (ParseRequest): one of the three codes the person may ask for (U5-b: annual, unpaid, day off --
//	  sick and maternity are health data, never asked here), real dates, at most MaxDays;
//	2 the transaction: the unit keys of the days' weeks (tenant.HeldWrite; no scope narrowing -- the person is no panel
//	  membership), the request marker, the business's suspension (U5-d: no request while suspended), the horizon (no
//	  day past today plus RequestHorizonMonths, today in the business's zone: ErrBeyondHorizon, an ErrInvalid), the
//	  person's 'leave:' lock with their row held FOR SHARE (LockLeaveRequester: the link requester_link freezes is read
//	  under it);
//	3 the type: off is refused (the preset answers when the business has no rows; nothing is materialised -- a request
//	  writes no configuration);
//	4 the person: not on the roster or archived is ErrNoRequester (the session's person is gone); a day outside the
//	  employment window is the date's 409;
//	5 the week lock: a request in a locked unit-week writes nothing (choice 4);
//	6 a punch on a day, an overlapping live record of the person, the gates (leaverules, the Actual side);
//	7 the record, born pending, requester_link the person's live link (NULL with none), and its audit_log row (no actor:
//	  the person is no admin), in one transaction.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/domain/leaverules"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/worklock"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/store"
)

// The request's own refusals. None echoes the input.
var (
	// ErrNoRequester: the request was handed no verified person (the zero Requester), one whose business is not the
	// transaction's, or a person no longer on the roster (archived or gone). The page answers it as signed out.
	ErrNoRequester = errors.New("leave: no verified requester for this request")
	// ErrSuspended: the business is suspended (ADR 0025; U5-d). Nothing is written. 403.
	ErrSuspended = errors.New("leave: the business is suspended")
	// ErrBeyondHorizon: a day is past the request horizon (RequestHorizonMonths). It is ErrInvalid (errors.Is), with a
	// sentence of its own on the page. Nothing is written. 400.
	ErrBeyondHorizon = fmt.Errorf("%w: a day is past the request horizon", ErrInvalid)
)

// RequestHorizonMonths is how far ahead a person may ask (the coordinator's choice, 2026-12-26, the auditor's LOW): the
// last day of a request is no later than today plus 18 months, today in the business's zone. No per-person cap.
const RequestHorizonMonths = 18

// requestHorizon is the last day a request may reach from today: the same day of the month RequestHorizonMonths
// later, or that month's last day when it is shorter (31 August -> the end of February). Exactly the horizon is taken.
func requestHorizon(today workweek.Date) workweek.Date {
	m := workweek.MonthOf(workweek.Date{Year: today.Year, Month: today.Month + RequestHorizonMonths, Day: 1})
	d := workweek.Date{Year: m.Year, Month: m.Month, Day: today.Day}
	if last := m.Last(); d.After(last) {
		return last
	}
	return d
}

// ActionRequested is the audit action of an employee's own request (origin employee, born pending).
const ActionRequested = "leave.requested"

// originEmployee is 00180's origin of a request.
const originEmployee = "employee"

// RequestHistoryDays is how far back the person's own list reaches (by a request's last day).
const RequestHistoryDays = 180

// requestCodes are the types a person may ask for (U5-b, the USER's decision of 2026-12-26; 00180's
// leave_records_request_types holds the same three).
var requestCodes = []leaverules.Code{leaverules.Annual, leaverules.Unpaid, leaverules.DayOff}

// RequestCodes is the closed list a request takes, in the page's order.
func RequestCodes() []leaverules.Code { return append([]leaverules.Code(nil), requestCodes...) }

func requestable(c leaverules.Code) bool {
	for _, r := range requestCodes {
		if r == c {
			return true
		}
	}
	return false
}

// Requester is the employee a request is made for, as a verified tap session named them: the business and the person.
// It has no exported field; the zero Requester carries no one and Mark refuses it.
type Requester struct {
	tenantID   uuid.UUID
	employeeID uuid.UUID
}

// NewRequester is the session's person. ONLY internal/handler/myleave calls it, with the ids the session cookie
// resolved to (TestNewRequester_IsCalledByTheStaffPageAlone); no request body ever reaches it.
func NewRequester(tenantID, employeeID uuid.UUID) Requester {
	return Requester{tenantID: tenantID, employeeID: employeeID}
}

// Valid reports whether r carries a person.
func (r Requester) Valid() bool { return r.tenantID != uuid.Nil && r.employeeID != uuid.Nil }

// TenantID is the requester's business.
func (r Requester) TenantID() uuid.UUID { return r.tenantID }

// EmployeeID is the requester's employee row.
func (r Requester) EmployeeID() uuid.UUID { return r.employeeID }

// markRequesterSQL is the one statement that writes the request marker (R5d's requester form). The WHERE binds it to
// the transaction's own tenant context: zero rows -- nothing written -- for any other.
const markRequesterSQL = `SELECT set_config('tappa.leave_requester', $2::text, true)
WHERE NULLIF(current_setting('app.tenant_id', true), '')::uuid = $1::uuid`

// mark names r as the requester of tx: transaction-local, it ends with tx. The zero Requester, or another business's,
// is ErrNoRequester and writes nothing.
func (r Requester) mark(ctx context.Context, tx pgx.Tx) error {
	if !r.Valid() {
		return ErrNoRequester
	}
	var set string
	err := tx.QueryRow(ctx, markRequesterSQL, r.tenantID, r.employeeID.String()).Scan(&set)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNoRequester
	}
	if err != nil {
		return fmt.Errorf("leave: mark the requester: %w", err)
	}
	return nil
}

// RequestCmd is one request: a code of the three and an inclusive range of days.
type RequestCmd struct {
	Code          leaverules.Code
	From, Through workweek.Date
}

func (c RequestCmd) check() error {
	if !requestable(c.Code) || !c.From.Valid() || !c.Through.Valid() || c.Through.Before(c.From) {
		return ErrInvalid
	}
	if (workweek.Range{From: c.From, Through: c.Through}).Days() > MaxDays {
		return ErrInvalid
	}
	return nil
}

// ParseRequest is the boundary: a code of the three and ISO days (an empty through is the from day). Nothing names a
// person or a business: the requester is the session's. The error never echoes the input.
func ParseRequest(code, from, through string) (RequestCmd, error) {
	var c RequestCmd
	var err error
	c.Code = leaverules.Code(strings.TrimSpace(code))
	if c.From, err = workweek.ParseDate(strings.TrimSpace(from)); err != nil {
		return RequestCmd{}, ErrInvalid
	}
	c.Through = c.From
	if t := strings.TrimSpace(through); t != "" {
		if c.Through, err = workweek.ParseDate(t); err != nil {
			return RequestCmd{}, ErrInvalid
		}
	}
	if err := c.check(); err != nil {
		return RequestCmd{}, err
	}
	return c, nil
}

// Request writes the person's own request: the file comment's order, one transaction. It returns the record's id.
func (s *Service) Request(ctx context.Context, r Requester, cmd RequestCmd) (uuid.UUID, error) {
	if !r.Valid() {
		return uuid.Nil, ErrNoRequester
	}
	if err := cmd.check(); err != nil {
		return uuid.Nil, err
	}
	tenantID, employeeID := r.tenantID, r.employeeID
	var out uuid.UUID
	err := tenant.HeldWrite(ctx, s.data, worklock.Holder{}, tenantID, func(ctx context.Context, q *store.Queries) ([]tenant.UnitWeek, error) {
		return tenant.RangeWeeks(ctx, q, tenantID, employeeID, cmd.From, cmd.Through)
	}, func(ctx context.Context, tx pgx.Tx, locked []tenant.UnitWeek) error {
		out = uuid.Nil
		// 2. The marker is the first statement after the unit keys; then the suspension; then the person's lock.
		if err := r.mark(ctx, tx); err != nil {
			return err
		}
		suspended, err := (tenant.WriteSuspension{}).Suspended(ctx, tx, tenantID)
		if err != nil {
			return fmt.Errorf("leave: %w", err)
		}
		if suspended {
			return ErrSuspended
		}
		q := s.queries(tx)
		// The horizon, today in the business's zone.
		clock, err := q.GetTenantClock(ctx, tenantID)
		if err != nil {
			return fmt.Errorf("leave: read the business's zone: %w", err)
		}
		zone, err := time.LoadLocation(clock.Timezone)
		if err != nil {
			return fmt.Errorf("leave: load the business's zone: %w", err)
		}
		if cmd.Through.After(requestHorizon(workweek.DateIn(s.clock(), zone))) {
			return ErrBeyondHorizon
		}
		p, onRoster, err := lockRequester(ctx, q, tenantID, employeeID)
		if err != nil {
			return err
		}

		// 3. The type. Nothing is materialised: the preset answers a business with no rows.
		cfg, err := configTx(ctx, q, tenantID, false)
		if err != nil {
			return err
		}
		if !cfg.Types.Config(cmd.Code).Active {
			return ErrTypeOff
		}

		// 4. The person: the session's, so a refusal tells them their own facts.
		if !onRoster || p.status == statusArchived {
			return ErrNoRequester
		}
		days := workweekDays(cmd.From, cmd.Through)
		if d, outside := p.outside(days); outside {
			return &EmploymentError{Date: d}
		}

		// 5. The week lock.
		if len(locked) > 0 {
			return tenant.Locked(locked[0])
		}

		// 6. The punches, the overlap (the person's own records: no view to mask), the gates.
		facts, err := s.readFacts(ctx, q, tenantID, employeeID, days, needAll)
		if err != nil {
			return err
		}
		if facts.blocked(days) {
			return ErrPunchesOnDay
		}
		for _, rec := range facts.records {
			if !rec.rule.Through.Before(cmd.From) && !rec.rule.From.After(cmd.Through) {
				return ErrOverlap
			}
		}
		if reason := gate(leaverules.Actual, cmd.Code, days, p.staffing, facts, cfg).reason; reason != leaverules.NoReason {
			return &GateError{Reason: reason}
		}

		if s.beforeWrite != nil {
			s.beforeWrite(ctx)
		}

		// 7. The write: born pending, the person's live link frozen (00180's leave_request_names_the_link).
		id, err := q.InsertLeaveRequest(ctx, store.InsertLeaveRequestParams{
			TenantID: tenantID, EmployeeID: employeeID, TypeCode: string(cmd.Code), StartDay: pgDay(cmd.From),
			EndDay: pgDay(cmd.Through), RequesterLink: p.link,
		})
		if err != nil {
			return fmt.Errorf("leave: write the request: %w", leaveRefusal(err))
		}
		out = id
		return s.recordFor(ctx, tx, tenantID, nil, ActionRequested, trailDetail{
			RecordID: id.String(), EmployeeID: employeeID.String(), Transition: "born_" + statePending, Origin: originEmployee,
		})
	})
	if err != nil {
		return uuid.Nil, requestRefusal(err)
	}
	return out, nil
}

// requestRefusal is refusal with the request's own two sentinels kept as they are.
func requestRefusal(err error) error {
	if errors.Is(err, ErrNoRequester) || errors.Is(err, ErrSuspended) {
		return err
	}
	return refusal(err)
}

// lockRequester is lockPerson for the request: the 'leave:' lock and the person's row FOR SHARE (LockLeaveRequester).
func lockRequester(ctx context.Context, q *store.Queries, tenantID, employeeID uuid.UUID) (person, bool, error) {
	row, err := q.LockLeaveRequester(ctx, store.LockLeaveRequesterParams{TenantID: tenantID, EmployeeID: employeeID})
	if errors.Is(err, pgx.ErrNoRows) {
		return person{}, false, nil
	}
	if err != nil {
		return person{}, false, fmt.Errorf("leave: lock the requester's leave: %w", err)
	}
	p := person{
		status: row.Status, profile: row.LocationID, link: row.AdminUserID,
		employment: workweek.Employment{Hire: dateOf(row.HireDate), Termination: dateOf(row.TerminationDate)},
	}
	if row.EmploymentType != nil {
		p.staffing = leaverules.StaffingOf(*row.EmploymentType)
	}
	return p, true, nil
}

// RequestState is a request's state as the person is told it. A refusal is NotApproved, never why (U5-a).
type RequestState int

const (
	// RequestWaiting: no decision yet.
	RequestWaiting RequestState = iota + 1
	// RequestApproved: head office approved it.
	RequestApproved
	// RequestNotApproved: head office rejected it.
	RequestNotApproved
	// RequestCancelled: head office cancelled it.
	RequestCancelled
)

// OwnRequest is one of the person's own requests.
type OwnRequest struct {
	ID            uuid.UUID
	Code          leaverules.Code
	From, Through workweek.Date
	State         RequestState
	Asked         time.Time
}

// OwnRequests is the person's own requests whose last day is at most RequestHistoryDays ago, newest first: what they
// asked and its state -- no reason, no writer, no decider (ListOwnLeaveRequests).
func (s *Service) OwnRequests(ctx context.Context, r Requester) ([]OwnRequest, error) {
	if !r.Valid() {
		return nil, ErrNoRequester
	}
	from := workweek.DateIn(s.clock(), time.UTC).AddDays(-RequestHistoryDays)
	var out []OwnRequest
	err := s.data.WithTenant(ctx, r.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		out = nil
		rows, err := s.queries(tx).ListOwnLeaveRequests(ctx, store.ListOwnLeaveRequestsParams{
			TenantID: r.tenantID, EmployeeID: r.employeeID, FromDay: pgDay(from),
		})
		if err != nil {
			return fmt.Errorf("leave: read the person's own requests: %w", err)
		}
		for _, g := range rows {
			out = append(out, OwnRequest{
				ID: g.ID, Code: leaverules.Code(g.TypeCode), From: dateOf(g.StartDate), Through: dateOf(g.EndDate),
				State: requestState(g.Approved, g.Rejected, g.Cancelled), Asked: g.CreatedAt,
			})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// requestState is the derived state (stateFrom's order: a rejection or a cancellation outranks an approval).
func requestState(approved, rejected, cancelled bool) RequestState {
	switch stateFrom(statePending, false, approved, rejected, cancelled) {
	case stateRejected:
		return RequestNotApproved
	case stateCancelled:
		return RequestCancelled
	case stateApproved:
		return RequestApproved
	}
	return RequestWaiting
}
