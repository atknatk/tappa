package ledger

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/db"
	"github.com/atknatk/tappa/internal/store"
)

// THE MANUAL RECORDS' PERIOD READ (M17-53; docs/plan/m17-ik.md M17-53; ADR 0054 K-6 (b), question 11b (a2)): the business's
// manual records whose instant falls in a range of local days, each with its status as it is NOW. The connected system
// reads its open pay period, matches records by id and takes each one's status from its latest read -- the feed carries
// no manual record (guide §6.1; TestPunches_NoManualNoRejected), so this is how a correction typed in Taptime reaches it.
//
// WHY THE STATUS IS READ, NOT STREAMED (choice 1): a manual record is written after the fact, often dated in the past,
// and its status changes later -- a review, a void. A period read answers the record's status at the read; the cost the
// card names is a period the connected system closed while Taptime's weeks were still open. The brake is the week
// lock: the four manual paths (the record, its review, a claim's decision, a void) are refused in a locked week.
//
// THE DAY IS THE CALENDAR DAY of the record's own instant in the business's zone (choice 1, named): /v1/timesheets counts
// a shift on the day it STARTED, so at a period's edge a 02:00 manual check-out that closes the last day's check-in is in
// the next period's read here. A manual row carries no business_day_start, so matching timesheets would mean running the
// ledger's pairing over the page; that is not this read.
//
// THE SWITCH IS M17-46'S (choice 4). Without one wired -- or with the business's switch closed -- the read answers
// ErrManualRecordsClosed and reads nothing: an empty page would tell the connected system "no manual records". When
// open, only records written at or after the opening are listed (S3 (a)).
//
// A PEER'S VENUE (choice 3; ADR 0027 §2, OA-4): a record the business wrote at a holding peer's venue carries the site's
// ids only (InsertManualSiteTransaction: location_id NULL), and tappa_app cannot read the peer's locations row. Its name
// and reference come from the closed list's holding_site_locations, through db.Holding -- nothing is widened. That
// function answers during a live membership only: after it ends the location keeps its id and has no name (named cost).
// It returns no company, so a record's location never carries one. An OAuth token's read (OwnOnly) does not list these
// records at all and never calls the function.

// ManualRecordsMaxDays is the most local days one read covers -- /v1/timesheets' (TimesheetMaxDays).
const ManualRecordsMaxDays = TimesheetMaxDays

// ManualRecordsMaxLimit is the most records one page holds (the API's 1..1000). The domain holds it itself: a larger
// Limit would wrap in the statement's int32 LIMIT and answer a short page that says it is the last.
const ManualRecordsMaxLimit = 1000

var (
	// ErrManualRecordsClosed: the business's switch is closed, or no switch is wired. Nothing was read.
	ErrManualRecordsClosed = errors.New("ledger: manual records are not opened for this business")
	// ErrManualRecordsUnbounded is a query without a statement bound.
	ErrManualRecordsUnbounded = errors.New("ledger: a manual records read needs a statement bound")
	// ErrManualRecordShape: a manual row whose facts name no status -- a verdict the manual writers cannot produce, or a
	// review outcome outside 00005's two. It is refused, not guessed (§4.6: no silent "counted").
	ErrManualRecordShape = errors.New("ledger: a manual record whose verdict and review name no status")
)

// CorrectionsSwitch is what this read needs of M17-46's per-business switch: whether it is open for the business and
// since when, read in the read's own transaction. The transaction is READ COMMITTED (WithTenant's), so the switch and
// the page are two statements' snapshots, not one: a switch closed -- or closed and reopened -- between them still
// serves this one page by the opening the first statement read (named, harmless: a window of one statement's length).
type CorrectionsSwitch interface {
	OpenedFrom(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID) (from time.Time, open bool, err error)
}

// UseCorrectionsSwitch wires M17-46's switch. Until it is wired every read answers ErrManualRecordsClosed.
func (r *Reader) UseCorrectionsSwitch(s CorrectionsSwitch) { r.corrections = s }

// ManualRecordStatus is a manual record's status for a connected system.
type ManualRecordStatus string

// The four statuses (choice 2).
const (
	// ManualCounted: the record counts -- written ok, or flagged and approved.
	ManualCounted ManualRecordStatus = "counted"
	// ManualAwaiting: flagged, no decision yet; it is in no figure.
	ManualAwaiting ManualRecordStatus = "awaiting"
	// ManualRejected: flagged and rejected; it is in no figure.
	ManualRejected ManualRecordStatus = "rejected"
	// ManualVoided: voided. It stands over every other fact (a voided record takes no later decision -- 00147's
	// review_of_voided_record).
	ManualVoided ManualRecordStatus = "voided"
)

// manualStatus is the status from the record's three facts. It is the only place the status is decided.
func manualStatus(verdict string, review *string, voided bool) (ManualRecordStatus, error) {
	if voided {
		return ManualVoided, nil
	}
	switch verdict {
	case "ok":
		return ManualCounted, nil
	case "flag":
		if review == nil {
			return ManualAwaiting, nil
		}
		switch *review {
		case "approved":
			return ManualCounted, nil
		case "rejected":
			return ManualRejected, nil
		}
	}
	return "", ErrManualRecordShape
}

// ManualRecordsCursor is the last record of a page: the read continues after it in (instant, id) order.
type ManualRecordsCursor struct {
	OccurredAt time.Time
	ID         uuid.UUID
}

// ManualRecordsQuery is one page of the read.
type ManualRecordsQuery struct {
	// From and To are the range's first and last local days, inclusive (1..ManualRecordsMaxDays days).
	From, To Date
	// After is the previous page's last record; nil is the first page.
	After *ManualRecordsCursor
	// Limit is the most records the page holds (1..; the API's 1..1000).
	Limit int
	// OwnOnly is an OAuth token's read (ADR 0047 OA-4): records at a peer's venue are left out.
	OwnOnly bool
	// Bound is every statement's timeout (the API's tenant.APIReadTimeout); required.
	Bound time.Duration
}

// ManualRecordEmployee is who the record is about, on the API's identifiers -- the employee row's values at the read,
// not a snapshot (a manual row carries none).
type ManualRecordEmployee struct {
	ID           uuid.UUID
	ExternalRef  *string
	EmployeeCode *string
}

// ManualRecordLocation is where the record was filed. ID is nil only for a row with no venue at all (none is written
// today); ExternalRef and Name are nil for a peer's venue once the membership has ended.
type ManualRecordLocation struct {
	ID          *uuid.UUID
	ExternalRef *string
	Name        *string
	// AtPeer: the venue is a holding peer's (the record's site ids are set).
	AtPeer bool
}

// ManualRecord is one record of the page.
type ManualRecord struct {
	ID         uuid.UUID
	Employee   ManualRecordEmployee
	Location   ManualRecordLocation
	Direction  string // "in" | "out"
	PunchTime  time.Time
	RecordedAt time.Time
	Status     ManualRecordStatus
	// FromClaim: an approved claim's decision names this record (punch_claim_decisions.transaction_id).
	FromClaim bool
}

// ManualRecordsPage is one page: the period read, its records and where the next page starts.
type ManualRecordsPage struct {
	Period  Period
	Zone    *time.Location
	Records []ManualRecord
	// Next is set exactly when HasMore is.
	Next    *ManualRecordsCursor
	HasMore bool
}

// ManualRecords reads one page. Its errors: ErrManualRecordsClosed, ErrManualRecordsUnbounded, ErrTimesheetRange (the
// range), ErrManualRecordShape, db.ErrHoldingSiteLocationsTruncated, and the database's.
func (r *Reader) ManualRecords(ctx context.Context, tenantID uuid.UUID, q ManualRecordsQuery) (ManualRecordsPage, error) {
	if q.Limit < 1 || q.Limit > ManualRecordsMaxLimit {
		return ManualRecordsPage{}, fmt.Errorf("ledger: manual records: a page of %d records", q.Limit)
	}
	if q.Bound <= 0 {
		return ManualRecordsPage{}, ErrManualRecordsUnbounded
	}
	if r.corrections == nil {
		return ManualRecordsPage{}, ErrManualRecordsClosed
	}
	var out ManualRecordsPage
	err := r.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		if err := db.BoundStatements(ctx, tx, q.Bound); err != nil {
			return err
		}
		openedFrom, open, err := r.corrections.OpenedFrom(ctx, tx, tenantID)
		if err != nil {
			return fmt.Errorf("read the corrections switch: %w", err)
		}
		if !open {
			return ErrManualRecordsClosed
		}
		qs := store.New(tx)
		clock, err := qs.GetTenantClock(ctx, tenantID)
		if err != nil {
			return fmt.Errorf("load tenant clock: %w", err)
		}
		zone := r.loadZone(clock.Timezone)
		period, err := RangeOf(q.From, q.To, zone)
		if err != nil {
			return err
		}
		out.Period, out.Zone = period, zone

		after := ManualRecordsCursor{OccurredAt: period.From, ID: uuid.Nil}
		if q.After != nil {
			after = *q.After
		}
		rows, err := qs.ListManualRecordsPage(ctx, store.ListManualRecordsPageParams{
			TenantID: tenantID, FromTime: period.From, ToTime: period.To,
			AfterTime: after.OccurredAt, AfterID: after.ID,
			OpenedFrom: openedFrom, OwnOnly: q.OwnOnly, PageSize: int32(q.Limit + 1),
		})
		if err != nil {
			return fmt.Errorf("list manual records: %w", err)
		}
		if len(rows) > q.Limit {
			rows = rows[:q.Limit]
			out.HasMore = true
		}

		var sites map[uuid.UUID]db.HoldingSiteLocation
		for _, row := range rows {
			if row.SiteLocationID != nil && !q.OwnOnly {
				if sites, err = r.partnerVenues(ctx, tx); err != nil {
					return err
				}
				break
			}
		}

		out.Records = make([]ManualRecord, 0, len(rows))
		for _, row := range rows {
			rec, err := manualRecordOf(row, sites)
			if err != nil {
				return err
			}
			out.Records = append(out.Records, rec)
		}
		if out.HasMore {
			last := out.Records[len(out.Records)-1]
			out.Next = &ManualRecordsCursor{OccurredAt: last.PunchTime, ID: last.ID}
		}
		return nil
	})
	if err != nil {
		return ManualRecordsPage{}, fmt.Errorf("ledger: manual records: %w", err)
	}
	return out, nil
}

// ManualRecordsOpen reports whether the business's switch is open, reading nothing else. It is the answer order's step 4
// for a request whose query is malformed (choice 8: the switch's 404 comes before the parameters' 400): a closed business
// answers the same 404 whatever its query, so the query's shape tells nothing about a switch the caller cannot use. A
// well-formed request does not call it -- ManualRecords reads the switch in its own transaction.
func (r *Reader) ManualRecordsOpen(ctx context.Context, tenantID uuid.UUID, bound time.Duration) (bool, error) {
	if bound <= 0 {
		return false, ErrManualRecordsUnbounded
	}
	if r.corrections == nil {
		return false, nil
	}
	var open bool
	err := r.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		if err := db.BoundStatements(ctx, tx, bound); err != nil {
			return err
		}
		var err error
		if _, open, err = r.corrections.OpenedFrom(ctx, tx, tenantID); err != nil {
			return fmt.Errorf("read the corrections switch: %w", err)
		}
		return nil
	})
	if err != nil {
		return false, fmt.Errorf("ledger: manual records' switch: %w", err)
	}
	return open, nil
}

// partnerVenues is the page's partner venue names: the wired reader, else the holding's own.
func (r *Reader) partnerVenues(ctx context.Context, tx pgx.Tx) (map[uuid.UUID]db.HoldingSiteLocation, error) {
	if r.siteLocations != nil {
		return r.siteLocations(ctx, tx)
	}
	return db.HoldingOn(tx).SiteLocations(ctx)
}

// manualRecordOf is one row as the read answers it. sites is holding_site_locations' answer (nil when the page has no
// peer's venue, or for an OwnOnly read, which has none).
func manualRecordOf(row store.ListManualRecordsPageRow, sites map[uuid.UUID]db.HoldingSiteLocation) (ManualRecord, error) {
	status, err := manualStatus(row.Verdict, row.ReviewOutcome, row.Voided)
	if err != nil {
		return ManualRecord{}, err
	}
	if row.EmployeeID == nil || row.Type == nil {
		return ManualRecord{}, ErrManualRecordShape
	}
	rec := ManualRecord{
		ID:         row.ID,
		Employee:   ManualRecordEmployee{ID: *row.EmployeeID, ExternalRef: row.EmployeeExternalRef, EmployeeCode: row.EmployeeCode},
		Direction:  *row.Type,
		PunchTime:  row.OccurredAt,
		RecordedAt: row.CreatedAt,
		Status:     status,
		FromClaim:  row.FromClaim,
	}
	switch {
	case row.SiteLocationID != nil:
		rec.Location = ManualRecordLocation{ID: row.SiteLocationID, AtPeer: true}
		if s, ok := sites[*row.SiteLocationID]; ok {
			name := s.Name
			rec.Location.ExternalRef, rec.Location.Name = s.ExternalRef, &name
		}
	default:
		rec.Location = ManualRecordLocation{ID: row.LocationID, ExternalRef: row.LocationExternalRef, Name: row.LocationName}
	}
	return rec, nil
}
