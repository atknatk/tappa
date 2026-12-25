package leave

// api.go -- /v1's APPROVED LEAVE (M17-45; docs/plan/m17-ik.md M17-45; ADR 0054 D2 (a)): one page of the business's
// records that reached approval and touch a range of calendar days, each with its class, its status AS IT IS AT THE
// READ (approved, or cancelled after its approval) and its cancellation's instant. The connected system reads its pay
// period, matches records by id and takes each one's status from its latest read (choice 3).
//
// WHY IT LIVES HERE (choice 12): internal/domain/ledger is on the closed list's prefixes (leaveNeverHere); this file is
// on leavePlaces by name, and /v1's handler reaches it through its own consumer interface.
//
// THE TYPE NEVER ENTERS GO (choice 4, D7): ListApprovedLeaveForAPI turns type_code into the class in SQL and returns the
// class alone -- its row has no type field. A class this file does not know (the CASE's NULL: a code outside the
// mapping) fails the WHOLE read with ErrAPIUnknownClass: a row dropped would lose an approved record, a silent "paid"
// would pay for it wrongly. The error names no code, no type, no person and no date (CLAUDE.md §7; choice 14).
//
// NOT A VIEW READ: /v1's reader is the business itself (an API key or a grant), so there is no panel view to filter by
// and the statement's own WHERE is the whole filter. The business gate (the RMS connection) is the caller's: the
// handler asks tenant.Staff.EmploymentOpen first (choice 1). The read takes no lock and waits on none (choice 7) and
// writes nothing -- no audit row either (choice 14).

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/store"
)

// APIMaxDays is the most calendar days one read covers: /v1/timesheets' 31 (ledger.TimesheetMaxDays; this package does
// not import the ledger -- the handler checks the same number against it).
const APIMaxDays = 31

// APIMaxLimit is the most records one page holds (the API's 1..1000). The domain holds it itself: a larger Limit would
// wrap in the statement's int32 LIMIT.
const APIMaxLimit = 1000

// APIFloorDays is how far before the range's first day a record touching it can start: a record spans at most 366
// days (00144's leave_records_range_within_a_year: end_date <= start_date + 365).
const APIFloorDays = 365

// APIClass is a record's class on the wire (choice 4): leaverules.ClassOf's three, never the type.
type APIClass string

// The three classes.
const (
	APIClassRest   APIClass = "rest"
	APIClassUnpaid APIClass = "unpaid"
	APIClassPaid   APIClass = "paid"
)

// APIStatus is a listed record's status at the read.
type APIStatus string

// The two statuses (choice 5): a record that never reached approval is not listed at all.
const (
	APIApproved  APIStatus = "approved"
	APICancelled APIStatus = "cancelled"
)

var (
	// ErrAPIUnknownClass: a listed record's class is none of the three -- the CASE met a code outside leaverules.ClassOf's
	// mapping. The whole read fails (choice 4); it names nothing of the record.
	ErrAPIUnknownClass = errors.New("leave: an approved record whose class is unknown")
	// ErrAPIUnbounded is a query without a statement bound.
	ErrAPIUnbounded = errors.New("leave: a /v1 read needs a statement bound")
	// ErrAPIRange is a range that is not 1..APIMaxDays real days, or a cursor outside the range's walk.
	ErrAPIRange = errors.New("leave: a /v1 read's range or cursor is out of bounds")
)

// APICursor is the last record of a page: the read continues after it in (start date, id) order.
type APICursor struct {
	Start workweek.Date
	ID    uuid.UUID
}

// APIQuery is one page of the read.
type APIQuery struct {
	// From and To are the range's first and last calendar days, inclusive (1..APIMaxDays days).
	From, To workweek.Date
	// After is the previous page's last record; nil is the first page. Its date lies in [From - APIFloorDays, To].
	After *APICursor
	// Limit is the most records the page holds (1..APIMaxLimit).
	Limit int
	// Bound is every statement's timeout (the API's tenant.APIReadTimeout); required.
	Bound time.Duration
}

// APIEmployee is who the record is for, on the API's identifiers: the employee row's values at the read.
type APIEmployee struct {
	ID           uuid.UUID
	ExternalRef  *string
	EmployeeCode *string
}

// APIEntry is one listed record.
type APIEntry struct {
	ID            uuid.UUID
	Employee      APIEmployee
	From, Through workweek.Date
	Class         APIClass
	Status        APIStatus
	// CancelledAt is the cancelled step's instant; nil while the record stands.
	CancelledAt *time.Time
}

// APIPage is one page.
type APIPage struct {
	Entries []APIEntry
	// Next is set exactly when HasMore is.
	Next    *APICursor
	HasMore bool
}

// APIFloor is the earliest start date a record touching a range that begins on from can have.
func APIFloor(from workweek.Date) workweek.Date { return from.AddDays(-APIFloorDays) }

// InAPIWalk reports whether a cursor's date can be a position of the range's walk: [from - APIFloorDays, to].
func InAPIWalk(d, from, to workweek.Date) bool {
	return !d.Before(APIFloor(from)) && !d.After(to)
}

// check refuses what the statement must never see.
func (q APIQuery) check() error {
	if q.Limit < 1 || q.Limit > APIMaxLimit {
		return fmt.Errorf("leave: a /v1 page of %d records: %w", q.Limit, ErrAPIRange)
	}
	if q.Bound <= 0 {
		return ErrAPIUnbounded
	}
	if !q.From.Valid() || !q.To.Valid() {
		return ErrAPIRange
	}
	if n := (workweek.Range{From: q.From, Through: q.To}).Days(); n < 1 || n > APIMaxDays {
		return ErrAPIRange
	}
	if q.After != nil && !InAPIWalk(q.After.Start, q.From, q.To) {
		return ErrAPIRange
	}
	return nil
}

// ApprovedForAPI reads one page of the business's approved leave. Its errors: ErrAPIRange, ErrAPIUnbounded,
// ErrAPIUnknownClass, and the database's.
func (s *Service) ApprovedForAPI(ctx context.Context, tenantID uuid.UUID, q APIQuery) (APIPage, error) {
	if tenantID == uuid.Nil {
		return APIPage{}, errors.New("leave: a /v1 read needs a business")
	}
	if err := q.check(); err != nil {
		return APIPage{}, err
	}
	floor := APIFloor(q.From)
	after := APICursor{Start: floor, ID: uuid.Nil}
	if q.After != nil {
		after = *q.After
	}
	var out APIPage
	err := s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		if err := db.BoundStatements(ctx, tx, q.Bound); err != nil {
			return err
		}
		rows, err := s.queries(tx).ListApprovedLeaveForAPI(ctx, store.ListApprovedLeaveForAPIParams{
			TenantID: tenantID, FloorDay: pgDay(floor), ToDay: pgDay(q.To), FromDay: pgDay(q.From),
			AfterDay: pgDay(after.Start), AfterID: after.ID, PageSize: int32(q.Limit + 1),
		})
		if err != nil {
			return fmt.Errorf("list approved leave: %w", err)
		}
		if len(rows) > q.Limit {
			rows = rows[:q.Limit]
			out.HasMore = true
		}
		out.Entries = make([]APIEntry, 0, len(rows))
		for _, row := range rows {
			e, err := apiEntryOf(row)
			if err != nil {
				return err
			}
			out.Entries = append(out.Entries, e)
		}
		if out.HasMore {
			last := out.Entries[len(out.Entries)-1]
			out.Next = &APICursor{Start: last.From, ID: last.ID}
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, ErrAPIUnknownClass) {
			return APIPage{}, ErrAPIUnknownClass
		}
		return APIPage{}, fmt.Errorf("leave: approved leave for /v1: %w", err)
	}
	return out, nil
}

// apiEntryOf is one row as the read answers it.
func apiEntryOf(row store.ListApprovedLeaveForAPIRow) (APIEntry, error) {
	class, err := apiClassOf(row.Class)
	if err != nil {
		return APIEntry{}, err
	}
	e := APIEntry{
		ID:       row.ID,
		Employee: APIEmployee{ID: row.EmployeeID, ExternalRef: row.EmployeeExternalRef, EmployeeCode: row.EmployeeCode},
		From:     dateOf(row.StartDate), Through: dateOf(row.EndDate),
		Class: class, Status: APIApproved,
	}
	if row.CancelledAt != nil {
		at := row.CancelledAt.UTC()
		e.Status, e.CancelledAt = APICancelled, &at
	}
	return e, nil
}

// apiClassOf is the statement's class column: the CASE's text, or NULL for a code outside it. Anything but one of the
// three is ErrAPIUnknownClass -- never a default.
func apiClassOf(v any) (APIClass, error) {
	s, ok := v.(string)
	if !ok {
		return "", ErrAPIUnknownClass
	}
	switch c := APIClass(s); c {
	case APIClassRest, APIClassUnpaid, APIClassPaid:
		return c, nil
	}
	return "", ErrAPIUnknownClass
}
