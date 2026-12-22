package worklock

// prelock.go -- the pre-lock list (choice 13, PAGES §B.14/1-2): the ONE definition of what is still open in a unit's
// week before it is locked; M17-34 draws it. Counts, never names; locking with open items is allowed (the source and
// B.14/1). Read from the view (head office's view is `all`).

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workhours"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/store"
)

// Open is the pre-lock list, in the card's order. Every count is of the unit's week.
type Open struct {
	PendingPunches int // (1) pending taps and manual flags in the unit
	PendingClaims  int // (2) claims on the unit's raw rows no decision closed
	PendingLeave   int // (3) the home staff's pending leave
	PlannedLabels  int // (4) the home staff's planned labels the plan left unconfirmed
	LeaveOnPunched int // (5) days a home person punched in the unit and holds leave (Q70's mark, M17-27)
	ReviewDays     int // (6) days with a review warning (parity_mismatch, employee_direction; M17-27 choice 8)
	OddRawDays     int // (7) days the corner badge draws its neither-2-nor-4 tone (raw records, none pending)
	NoPunch        int // (8) home staff without a punch in the week
}

// Nothing reports whether every count is zero ("Nothing is open.").
func (o Open) Nothing() bool {
	return o.PendingPunches == 0 && o.PendingClaims == 0 && o.PendingLeave == 0 && o.PlannedLabels == 0 &&
		o.LeaveOnPunched == 0 && o.ReviewDays == 0 && o.OddRawDays == 0 && o.NoPunch == 0
}

// LeaveOpen is the leave domain's pre-lock figures (leave.(*Service).WeekOpen): the consumer's side (CLAUDE.md §7).
type LeaveOpen interface {
	WeekOpen(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, people []uuid.UUID, week workweek.Week) (pending, planned int, err error)
}

// OpenDays is the pre-lock list's (5)-(7): the single computation path's figures of the unit's week for the people the
// list read, in the list's transaction -- the Work Hours grid's reader (internal/domain/workhours/grid), the same
// figures the snapshot freezes.
type OpenDays struct {
	LeaveOnPunched, ReviewDays, OddRawDays int
}

// DayFigures computes OpenDays (the consumer's side of the grid's reader, CLAUDE.md §7).
type DayFigures interface {
	OpenDays(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, unit tenant.Unit, week workweek.Week, people []workhours.Person) (OpenDays, error)
}

// CountDays gives PreLock the grid's day figures (cmd/tappa wires the grid's reader). Without it PreLock is
// ErrNotAvailable, as without CountLeave.
func (s *Service) CountDays(d DayFigures) { s.days = d }

// CountLeave gives PreLock the leave domain's figures (cmd/tappa wires leave's service). Without it PreLock is
// ErrNotAvailable -- never a list that counts no leave.
func (s *Service) CountLeave(l LeaveOpen) { s.leave = l }

// PreLock reads the pre-lock list of a unit's week.
func (s *Service) PreLock(ctx context.Context, tenantID uuid.UUID, unit tenant.Unit, week workweek.Week) (Open, error) {
	if tenantID == uuid.Nil || unit.LocationID == uuid.Nil || !week.Monday().Valid() {
		return Open{}, ErrInvalid
	}
	if s.leave == nil || s.days == nil {
		return Open{}, ErrNotAvailable
	}
	var o Open
	err := s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := store.New(tx)
		people, err := workhours.Rows(ctx, q, tenantID, unit, week)
		if err != nil {
			return err
		}
		var ids, homes []uuid.UUID
		for _, p := range people {
			if p.Home {
				homes = append(homes, p.EmployeeID)
				if p.RowsSeen() == 0 {
					o.NoPunch++
				}
			}
			for _, r := range p.Punches {
				if !r.InUnit {
					continue
				}
				ids = append(ids, r.ID)
				if r.Verdict == "flag" && !r.Reviewed {
					o.PendingPunches++
				}
			}
		}
		if len(ids) > 0 {
			n, err := q.CountPendingClaimsOnRecords(ctx, store.CountPendingClaimsOnRecordsParams{TenantID: tenantID, Ids: ids})
			if err != nil {
				return fmt.Errorf("worklock: count the pending claims: %w", err)
			}
			o.PendingClaims = int(n)
		}
		// (3) and (4) are the leave domain's counted read (its records are its own; leave/weekopen.go).
		pending, planned, err := s.leave.WeekOpen(ctx, tx, tenantID, homes, week)
		if err != nil {
			return fmt.Errorf("worklock: %w", err)
		}
		o.PendingLeave, o.PlannedLabels = pending, planned
		// Last: the figures' leave read is the transaction's last read (the grid's rule).
		days, err := s.days.OpenDays(ctx, tx, tenantID, unit, week, people)
		if err != nil {
			return fmt.Errorf("worklock: %w", err)
		}
		o.LeaveOnPunched, o.ReviewDays, o.OddRawDays = days.LeaveOnPunched, days.ReviewDays, days.OddRawDays
		return nil
	})
	return o, err
}
