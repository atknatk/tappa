package tenant

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/store"
)

// THE DATED PAY TYPE (M17-05; HR-REF §1.1.2, §1.2.4; ADR 0052 Ç6 -- a type, never an amount).
//
// A person's pay type is a list of periods [start, end] (calendar days, both inclusive; end nil: open)
// that never share a day. The write rule, one transaction:
//   - a write on a start that already has a period changes that period's type in place;
//   - otherwise every period covering the new start is closed the day before it, and the new period runs
//     to the day before the next period's start -- or stays open when none follows;
//   - an end before its start is never written (the table's CHECK holds it too).
// The reader -- "the latest start that is not after the day wins" -- is M17-09's; PayPeriods returns the
// list in start order, whatever order it was written in.
//
// THE GUARANTEE IS THE DATABASE'S: employee_pay_periods_no_overlap (00123, EXCLUDE USING gist; the
// user's Q78 -> (a)) refuses two periods of one person that share a day, in every isolation level. The
// write also takes a namespaced per-person advisory key first (LockEmployeePayPeriods), so the end dates
// it computes are read from the periods as they stand: without the key two writes could both compute
// from the same list and the second would meet 23P01 -- an error, never an overlap.

// ErrPayPeriodOverlap is a pay type write the database refused because two periods would share a day
// (or a start). Under the per-person key it cannot happen from this file; a writer that skipped the key
// meets it -- never a 500.
var ErrPayPeriodOverlap = errors.New("tenant: two pay periods would share a day")

// PayPeriod is one dated pay type.
type PayPeriod struct {
	ID      uuid.UUID
	PayType string
	Start   time.Time
	End     *time.Time // nil: open-ended
}

// payPlan is what a pay type write changes, computed from the periods as they stand.
type payPlan struct {
	inPlace *uuid.UUID              // the period on the same start, whose type changes
	closes  map[uuid.UUID]time.Time // covering periods and their new end (the day before the start)
	end     *time.Time              // the new period's end (nil: open)
}

// planPayType decides the write of payType from start over periods, in any order. unchanged is true
// when a period on the same start already has that type.
func planPayType(periods []PayPeriod, payType string, start time.Time) (plan payPlan, unchanged bool) {
	start = civilDay(start)
	plan.closes = map[uuid.UUID]time.Time{}
	var next *time.Time
	for _, p := range periods {
		ps := civilDay(p.Start)
		switch {
		case ps.Equal(start):
			id := p.ID
			plan.inPlace = &id
			unchanged = p.PayType == payType
		case ps.Before(start) && (p.End == nil || !civilDay(*p.End).Before(start)):
			plan.closes[p.ID] = start.AddDate(0, 0, -1)
		case ps.After(start) && (next == nil || ps.Before(*next)):
			n := ps
			next = &n
		}
	}
	if plan.inPlace != nil {
		plan.closes = nil
		return plan, unchanged
	}
	if next != nil {
		e := next.AddDate(0, 0, -1)
		plan.end = &e
	}
	return plan, false
}

func payPeriodsOf(rows []store.ListEmployeePayPeriodsRow) []PayPeriod {
	out := make([]PayPeriod, 0, len(rows))
	for _, r := range rows {
		out = append(out, PayPeriod{ID: r.ID, PayType: r.PayType, Start: civilDay(r.StartDate.Time), End: dayOf(r.EndDate)})
	}
	return out
}

// PayPeriods reads one person's periods, in start order.
func (s *Staff) PayPeriods(ctx context.Context, tenantID, employeeID uuid.UUID) ([]PayPeriod, error) {
	if tenantID == uuid.Nil || employeeID == uuid.Nil {
		return nil, ErrUnknownEmployee
	}
	var out []PayPeriod
	err := s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := store.New(tx).ListEmployeePayPeriods(ctx, store.ListEmployeePayPeriodsParams{TenantID: tenantID, EmployeeID: employeeID})
		out = payPeriodsOf(rows)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("tenant: read pay periods: %w", err)
	}
	return out, nil
}

// payTypeDetail is a pay type write's trail detail (no personal data: a type and a date).
type payTypeDetail struct {
	PayType   string `json:"pay_type"`
	StartDate string `json:"start_date"`
	InPlace   bool   `json:"in_place"`
	Closed    int    `json:"closed"`
	// SelfDecided: an owner set the pay type of their OWN linked row (ADR 0037 §4; M17-06).
	SelfDecided bool `json:"self_decided,omitempty"`
}

// SetPayType makes payType the person's pay type from start (the write rule above) and returns the
// periods after it. A period on that start with that type already is ErrCardUnchanged.
func (s *Staff) SetPayType(ctx context.Context, a CardActor, employeeID uuid.UUID, payType string, start time.Time) ([]PayPeriod, error) {
	if employeeID == uuid.Nil {
		return nil, ErrUnknownEmployee
	}
	if !slices.Contains(payTypes, payType) {
		return nil, cardFieldErr("pay_type")
	}
	if start.IsZero() || start.Year() < 1900 || start.Year() > 9999 {
		return nil, cardFieldErr("start_date")
	}
	start = civilDay(start)
	var out []PayPeriod
	err := s.withCard(ctx, a, func(ctx context.Context, tx pgx.Tx, q *store.Queries) error {
		tenantID := a.TenantID()
		locked, err := q.LockEmployeePayPeriods(ctx, store.LockEmployeePayPeriodsParams{TenantID: tenantID, EmployeeID: employeeID})
		if err != nil {
			return err
		}
		// Q13 S6: an anonymised person's card takes no write.
		if locked.Anonymised {
			return ErrAlreadyAnonymised
		}
		// THE CONNECTED SYSTEM'S PAY TYPE (M17-54): on a connected business a row with a ref takes its pay type from
		// /v1 (putPayType); the panel writes none. Before the own-card rule (choice 8). The ref is a PLAIN read after
		// this write's serialising lock, not a row lock: /v1 holds the employee row and then takes the same advisory
		// key, so a row lock here would close a cycle with it.
		person, err := q.GetPanelEmployeeForAction(ctx, store.GetPanelEmployeeForActionParams{TenantID: tenantID, ID: employeeID})
		if err != nil {
			return err
		}
		if err := refuseRMSOwned(ctx, q, tenantID, person.ExternalRef); err != nil {
			return err
		}
		rows, err := q.ListEmployeePayPeriods(ctx, store.ListEmployeePayPeriodsParams{TenantID: tenantID, EmployeeID: employeeID})
		if err != nil {
			return err
		}
		plan, unchanged := planPayType(payPeriodsOf(rows), payType, start)
		if unchanged {
			return ErrCardUnchanged
		}
		// THE OWN-CARD RULE (ADR 0037; M17-06): the pay periods are protected on a linked row -- stamped
		// self_decided for an owner; a linked manager's write is refused by 00132's belt (ownCardBelt names it).
		own, err := readOwnCard(ctx, tx, q, a, employeeID)
		if err != nil {
			return err
		}
		self := own.selfDecided(true)
		if plan.inPlace != nil {
			if _, err := q.SetEmployeePayPeriodType(ctx, store.SetEmployeePayPeriodTypeParams{
				PayType: payType, TenantID: tenantID, EmployeeID: employeeID, ID: *plan.inPlace}); err != nil {
				return payPeriodErr(err)
			}
		} else {
			// Closing first: the constraint is checked per statement, and after the closes nothing
			// overlaps the new start.
			for id, end := range plan.closes {
				if _, err := q.CloseEmployeePayPeriod(ctx, store.CloseEmployeePayPeriodParams{
					EndDate: pgDate(&end), TenantID: tenantID, EmployeeID: employeeID, ID: id}); err != nil {
					return payPeriodErr(err)
				}
			}
			if _, err := q.InsertEmployeePayPeriod(ctx, store.InsertEmployeePayPeriodParams{
				PayType: payType, StartDate: pgDate(&start), EndDate: pgDate(plan.end),
				TenantID: tenantID, EmployeeID: employeeID}); err != nil {
				return payPeriodErr(err)
			}
		}
		after, err := q.ListEmployeePayPeriods(ctx, store.ListEmployeePayPeriodsParams{TenantID: tenantID, EmployeeID: employeeID})
		if err != nil {
			return err
		}
		out = payPeriodsOf(after)
		return s.recordCard(ctx, tx, a, ActionEmployeePayTypeSet, employeeID.String(), payTypeDetail{
			PayType: payType, StartDate: start.Format(time.DateOnly), InPlace: plan.inPlace != nil, Closed: len(plan.closes),
			SelfDecided: self})
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrUnknownEmployee
	}
	if err != nil {
		return nil, cardErr("set pay type", rmsBelt(ownCardBelt(err)))
	}
	return out, nil
}

// payPeriodErr names the database's refusals of a pay period write: the overlap and the one-per-start
// key are both "two periods would share a day" -- matched by name, never a 500.
func payPeriodErr(err error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && (pg.ConstraintName == "employee_pay_periods_no_overlap" ||
		pg.ConstraintName == "employee_pay_periods_one_per_start") {
		return ErrPayPeriodOverlap
	}
	return err
}
