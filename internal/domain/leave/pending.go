package leave

// pending.go -- THE PENDING BLOCK'S READER (M17-25; HR-REF §3.2.5; Q90 (b)): every leave record waiting for a decision,
// for head office's review page. A READ: no lock, nothing written; the decision itself is Decide (decide.go).
//
// HEAD OFFICE'S ALONE: an owner or an 'all' manager (permission.HeadOffice). Anyone else is ErrHeadOfficeOnly and reads
// nothing -- the panel draws the block for head office alone, and the decision's route is head-office class.
//
// THE VIEW IS STILL THE ONE DEFINITION (M17-20): every record passes view.go's inView (ActLeaveDecide over its days),
// from ONE read of the people's unit rows. Head office's view is 'all', so nothing falls out today; the filter is kept
// so the reader has no second rule. THE CUT COMES AFTER THE FILTER (M17-20's "Bedel": no statement limits its rows
// before the view): the list holds at most MaxBatch rows -- the most one decision names -- and Total says how many wait.

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/domain/leaverules"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
)

// PendingRecord is one record waiting for head office.
type PendingRecord struct {
	ID, EmployeeID uuid.UUID
	Person         string
	Code           leaverules.Code
	From, Through  workweek.Date
	// Origin is "work_hours" (marked in Work Hours), "shift_plan" (a roster label confirmed from the plan) or "employee"
	// (the person's own request from the browser, M17-56).
	Origin string
	// Writer is the name of the account that put the record to pending -- the four-eyes writer (decide.go). "" is an
	// employee's own request (Origin "employee", M17-56), which names no writer: the panel says who asked instead.
	Writer string
	// Since is when the record began to wait.
	Since time.Time
}

// Pending is the block's content: the first MaxBatch records in waiting order, and how many wait in all.
type Pending struct {
	Records []PendingRecord
	Total   int
}

// PendingLeave reads the records waiting for a decision, for head office.
func (s *Service) PendingLeave(ctx context.Context, actor Actor) (Pending, error) {
	tenantID, actorID, err := actorIDs(actor)
	if err != nil {
		return Pending{}, err
	}
	var out Pending
	err = s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		out = Pending{}
		q := s.queries(tx)
		who, err := adminauth.ReadActor(ctx, tx, tenantID, actorID)
		if err != nil {
			return fmt.Errorf("leave: read the acting account: %w", adminauth.ScopeUnavailable(err))
		}
		if !permission.HeadOffice(who) {
			return ErrHeadOfficeOnly
		}
		rows, err := q.ListPendingLeave(ctx, tenantID)
		if err != nil {
			return fmt.Errorf("leave: read the pending leave: %w", err)
		}
		if len(rows) == 0 {
			return nil
		}
		people := make([]uuid.UUID, 0, len(rows))
		for _, r := range rows {
			people = append(people, r.EmployeeID)
		}
		units, err := peopleUnits(ctx, q, tenantID, people)
		if err != nil {
			return err
		}
		for _, r := range rows {
			from, through := dateOf(r.StartDate), dateOf(r.EndDate)
			if !s.inView(who, permission.ActLeaveDecide, units[r.EmployeeID], from, through) {
				continue
			}
			out.Total++
			if len(out.Records) == MaxBatch {
				continue
			}
			out.Records = append(out.Records, PendingRecord{
				ID: r.ID, EmployeeID: r.EmployeeID, Person: r.EmployeeName, Code: leaverules.Code(r.TypeCode),
				From: from, Through: through, Origin: r.Origin, Writer: writerName(r.WriterName), Since: r.WaitingSince,
			})
		}
		return nil
	})
	if err != nil {
		return Pending{}, refusal(err)
	}
	return out, nil
}

// writerName is the pending block's writer: "" for a writerless row -- an employee's own request (ListPendingLeave's
// LEFT JOIN, M17-56), never dropped from the block.
func writerName(name *string) string {
	if name == nil {
		return ""
	}
	return *name
}
