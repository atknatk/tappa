package leave

// entitlements.go -- A PERSON'S DATED ANNUAL ALLOWANCE, ITS TWO WRITERS (M17-25; HR-REF §3.3.5, M17-20's
// annual_leave_entitlements): head office adds a row (days 0-366 from a day) and soft-deletes one. There is no edit: a
// change is a deletion and a new row, and the history keeps both (the resolution reads the live rows at the year's end
// -- leaverules.Allowance, Q77 (a)).
//
// THE ORDER (the write path's disclosure rule, leave.go):
//
//	1 the boundary (ParseEntitlement): a person id, a whole number of days 0-366, a day;
//	2 the transaction: the actor's mark first (00144's actor belt), the acting account, then ActLeaveSettings (head
//	  office's: a branch manager is refused before anything of the person is read -- the route's class refuses them
//	  first);
//	3 the person's 'leave:' lock (LockLeavePerson): an allowance moves the annual counter, so it waits behind -- and
//	  holds back -- a write whose gate reads that counter. Not on the roster: ErrUnknownPerson; archived: ErrArchived;
//	4 ADR 0037: a linked manager's own row is refused here (ErrOwnRow) and again by 00144's belt
//	  (annual_leave_entitlements_not_on_own_row, mapped by constraint name); an owner's own row passes, stamped
//	  self_decided;
//	5 the row and its audit_log row, in one transaction.
//
// THE TRAIL carries ids and the self stamp: never the days (a count of one person's allowance is the card's to show,
// not the ops roles' to read in audit_log -- the same caution as M17-20's log rule).

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
)

// MaxAllowanceDays is the largest allowance a row may hold (00144's annual_leave_entitlements_days_range).
const MaxAllowanceDays = 366

// The two trail actions.
const (
	ActionEntitlementAdded   = "leave.entitlement_added"
	ActionEntitlementDeleted = "leave.entitlement_deleted"
)

var (
	// ErrSettingsHeadOffice: the actor is not head office (ActLeaveSettings); only an owner or an 'all' manager changes
	// an allowance (M17-25) or the HR settings screen's holidays, types and parameters (M17-24). 403.
	ErrSettingsHeadOffice = errors.New("leave: only head office changes the leave settings")
	// ErrUnknownEntitlement: no live allowance row of the person has the id (another person's, deleted, none).
	ErrUnknownEntitlement = errors.New("leave: no such annual allowance row")
)

// EntitlementCmd is one allowance row to add.
type EntitlementCmd struct {
	EmployeeID uuid.UUID
	Days       int
	From       workweek.Date
}

func (c EntitlementCmd) check() error {
	if c.EmployeeID == uuid.Nil || c.Days < 0 || c.Days > MaxAllowanceDays || !c.From.Valid() {
		return ErrInvalid
	}
	return nil
}

// ParseEntitlement is the boundary: a uuid, a whole number of days 0-366 (digits only: no sign, no fraction) and an ISO
// day, which is required. The error never echoes the input.
func ParseEntitlement(employee, days, from string) (EntitlementCmd, error) {
	var c EntitlementCmd
	var err error
	if c.EmployeeID, err = uuid.Parse(strings.TrimSpace(employee)); err != nil {
		return EntitlementCmd{}, ErrInvalid
	}
	d := strings.TrimSpace(days)
	if d == "" || len(d) > 3 || strings.Trim(d, "0123456789") != "" {
		return EntitlementCmd{}, ErrInvalid
	}
	if c.Days, err = strconv.Atoi(d); err != nil {
		return EntitlementCmd{}, ErrInvalid
	}
	if c.From, err = workweek.ParseDate(strings.TrimSpace(from)); err != nil {
		return EntitlementCmd{}, ErrInvalid
	}
	if err := c.check(); err != nil {
		return EntitlementCmd{}, err
	}
	return c, nil
}

// entitlementDetail is an allowance write's audit detail: ids and the self stamp, never the days.
type entitlementDetail struct {
	EntitlementID string `json:"entitlement_id"`
	EmployeeID    string `json:"employee_id"`
	SelfDecided   bool   `json:"self_decided,omitempty"`
}

// entitlementWrite is steps 2-4: the mark, the account, the head-office check, the person's lock and ADR 0037. It
// returns the acting account's id and whether the row is the actor's own (an owner's: self_decided).
func (s *Service) entitlementWrite(ctx context.Context, tx pgx.Tx, actor Actor, tenantID, actorID, employeeID uuid.UUID) (bool, error) {
	if err := actor.Mark(ctx, tx); err != nil {
		return false, fmt.Errorf("leave: mark the actor: %w", err)
	}
	who, err := adminauth.ReadActor(ctx, tx, tenantID, actorID)
	if err != nil {
		return false, fmt.Errorf("leave: read the acting account: %w", adminauth.ScopeUnavailable(err))
	}
	if !s.matrix(who, permission.ActLeaveSettings, permission.Target{}).Allow {
		return false, ErrSettingsHeadOffice
	}
	p, onRoster, err := lockPerson(ctx, s.queries(tx), tenantID, employeeID)
	if err != nil {
		return false, err
	}
	if !onRoster {
		return false, ErrUnknownPerson
	}
	if p.status == statusArchived {
		return false, ErrArchived
	}
	_, self, err := ownRow(who, p, actorID)
	return self, err
}

// AddEntitlement writes one allowance row for actor (the file comment's order) and returns its id.
func (s *Service) AddEntitlement(ctx context.Context, actor Actor, cmd EntitlementCmd) (uuid.UUID, error) {
	tenantID, actorID, err := actorIDs(actor)
	if err != nil {
		return uuid.Nil, err
	}
	if err := cmd.check(); err != nil {
		return uuid.Nil, err
	}
	var id uuid.UUID
	err = s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		self, err := s.entitlementWrite(ctx, tx, actor, tenantID, actorID, cmd.EmployeeID)
		if err != nil {
			return err
		}
		if id, err = s.queries(tx).InsertAnnualEntitlement(ctx, store.InsertAnnualEntitlementParams{
			TenantID: tenantID, EmployeeID: cmd.EmployeeID, Days: int16(cmd.Days), EffectiveFrom: pgDay(cmd.From), CreatedBy: actorID,
		}); err != nil {
			return fmt.Errorf("leave: write the allowance: %w", err)
		}
		return s.entitlementTrail(ctx, tx, tenantID, actorID, ActionEntitlementAdded, entitlementDetail{
			EntitlementID: id.String(), EmployeeID: cmd.EmployeeID.String(), SelfDecided: self,
		})
	})
	if err != nil {
		return uuid.Nil, entitlementRefusal(err)
	}
	return id, nil
}

// DeleteEntitlement soft-deletes one live allowance row of the person for actor. A row that is not the person's live
// row (another person's, deleted already, none) is ErrUnknownEntitlement.
func (s *Service) DeleteEntitlement(ctx context.Context, actor Actor, employeeID, id uuid.UUID) error {
	tenantID, actorID, err := actorIDs(actor)
	if err != nil {
		return err
	}
	if employeeID == uuid.Nil || id == uuid.Nil {
		return ErrInvalid
	}
	err = s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		self, err := s.entitlementWrite(ctx, tx, actor, tenantID, actorID, employeeID)
		if err != nil {
			return err
		}
		by := actorID
		got, err := s.queries(tx).DeleteAnnualEntitlement(ctx, store.DeleteAnnualEntitlementParams{
			DeletedBy: &by, TenantID: tenantID, EmployeeID: employeeID, ID: id,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrUnknownEntitlement
		}
		if err != nil {
			return fmt.Errorf("leave: delete the allowance: %w", err)
		}
		return s.entitlementTrail(ctx, tx, tenantID, actorID, ActionEntitlementDeleted, entitlementDetail{
			EntitlementID: got.String(), EmployeeID: employeeID.String(), SelfDecided: self,
		})
	})
	if err != nil {
		return entitlementRefusal(err)
	}
	return nil
}

func (s *Service) entitlementTrail(ctx context.Context, tx pgx.Tx, tenantID, actorID uuid.UUID, action string, d entitlementDetail) error {
	if _, err := s.trail.RecordTx(ctx, tx, audit.Event{
		TenantID: tenantID, ActorID: &actorID, Action: action, Target: d.EntitlementID, Detail: d,
	}); err != nil {
		return fmt.Errorf("leave: write the trail: %w", err)
	}
	return nil
}

// entitlementRefusal is refusal (leave.go) plus this file's two sentinels.
func entitlementRefusal(err error) error {
	if errors.Is(err, ErrSettingsHeadOffice) || errors.Is(err, ErrUnknownEntitlement) {
		return err
	}
	return refusal(err)
}
