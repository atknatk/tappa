package shifts

// connected.go -- THE CONNECTED BUSINESS'S PLAN (M17-44b; docs/plan/m17-ik.md M17-44b choices 3-8; migration 00178).
// USER 2026-12-26: yes (S1 (a): the connected system writes the slices through /v1; S3 yes: the panel's slice arm
// closes and its label arm stays open).
//
// TWO ENTRIES, ONE PATH. ReplaceDays (the panel) and ReplaceDaysTx (/v1) run replaceLocked: the person's two locks,
// the unit, the plan lock, the write's own slices, the person, step 5a, the other units, the write -- M17-14's order
// (the package comment). What differs is named in replacePath:
//   - /v1 names no writer: the runner marks the transaction (internal/apikey's Writes), 00178's DEFAULT makes every row
//     'api' and created_by NULL, and the rows are written with apishifts.sql's statements;
//   - /v1 asks no scope (the API identity is the whole business): an unknown unit is ErrUnknownUnit, never an
//     out-of-scope one, and a person's refusal always tells the date;
//   - /v1's step 5a is LeavePlan.LeaveOnDays: a day held by leave of the leave class refuses the slice (422
//     leave_on_day), a rest label never does, and nothing is written to the leave tables (N1).
//
// THE MARK IS HELD FOR THE TRANSACTION (choice 6, K-b (i)): both writers read 00166's rms_connected_at FOR SHARE
// (LockTenantRMSConnected) -- the panel's slice arm, a copy and a template's application right after the actor's
// mark; /v1 as its transaction's first statement. op_set_rms_connected's UPDATE waits for them, so the mark a write
// decided on is the mark at its commit; 00178's closure belt reads the same row again in the same transaction.

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/planwire"
	"github.com/atknatk/tappa/internal/store"
)

// sourceAPI is 00178's source of a row the /v1 runner's transaction wrote.
const sourceAPI = "api"

// constraintFollowsConnection is 00178's closure belt, the constraint name its refusals carry (42501).
const constraintFollowsConnection = "shift_plan_follows_the_connection"

var (
	// ErrPlanFromRMS: the business is connected (00166's mark) and takes its slices from its connected system (M17-44b
	// choice 5): the panel's slice arm -- an empty one included --, a copy and a template's application are refused.
	// The label arm, a template's save and its deletion stay open. 409.
	ErrPlanFromRMS = errors.New("shifts: the business takes its slices from its connected system")
	// ErrNotConnected: a /v1 plan write at a business that is not connected, or whose mark was cleared after the
	// route's gate (choice 8 B1). The route's 404.
	ErrNotConnected = errors.New("shifts: the business is not connected")
	// ErrConnectionUnavailable: the business's mark could not be read. 503; never read as "not connected".
	ErrConnectionUnavailable = errors.New("shifts: the business's connection cannot be read")
	// ErrNoLeaveHalf: a /v1 write asked of a service with no leave half (WithLeave). 503 and nothing is written: on
	// /v1 the half's absence would skip a refusal (choice 7, LOW 2).
	ErrNoLeaveHalf = errors.New("shifts: the plan's leave half is not available")
	// ErrLeaveOnDay: a date holds leave of the leave class (*LeaveOnDayError). The route's 422 leave_on_day.
	ErrLeaveOnDay = errors.New("shifts: the day holds leave")
)

// LeaveOnDayError names the first date that holds leave of the leave class.
type LeaveOnDayError struct{ Date workweek.Date }

func (e *LeaveOnDayError) Error() string { return "shifts: " + e.Date.String() + " holds leave" }

// Is makes errors.Is(err, ErrLeaveOnDay) true.
func (e *LeaveOnDayError) Is(target error) bool { return target == ErrLeaveOnDay }

// replacePath is what the panel's replace of days and /v1's differ in; replaceLocked runs the rest.
type replacePath struct {
	// api is the /v1 path: no scope, the person's refusals tell the date, step 5a is LeaveOnDays, apishifts.sql's
	// statements write the rows.
	api bool
	// actorID is the panel member the rows name; uuid.Nil on the /v1 path.
	actorID uuid.UUID
	// unit is step 2: the acting account and its scope over the unit (the panel), or the unit alone (/v1).
	unit func(ctx context.Context, q *store.Queries) (permission.Actor, error)
}

// slicesOpen is the panel's closure (choice 5): the business's mark, read FOR SHARE in the write's transaction --
// connected refuses with ErrPlanFromRMS, unreadable is ErrConnectionUnavailable.
func slicesOpen(ctx context.Context, q *store.Queries, tenantID uuid.UUID) error {
	connected, err := q.LockTenantRMSConnected(ctx, tenantID)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrConnectionUnavailable, err)
	}
	if connected {
		return ErrPlanFromRMS
	}
	return nil
}

// connectionRefused reports whether err is 00178's closure belt's refusal.
func connectionRefused(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.ConstraintName == constraintFollowsConnection
}

// ReplaceDaysTx is the connected system's replace of days (M17-44b choice 3), in the /v1 write's own transaction (tx
// is the runner's: its tenant context and its 'api' mark are set; this opens no transaction). admit is the route's
// in-transaction suspension check (choice 8 B2, the employment PUT's g.Admit), run right after the mark's read; nil
// admits. The order is choice 8's B block: the mark (B1), the suspension (B2), then replaceLocked -- the unit (B3), the
// plan lock (B4), the write's own slices (B5), the person (B6), leave on a day (B7), another unit's slice (B8).
//
// The command carries slices alone: a label is the panel's (N1). A refusal writes nothing. An error the runner's
// commit returns (00143's commit-time plan lock) is APIRefusal's to map. It writes NO audit_log row: it is the ids'
// entry the plan's leave-half tests drive; the route's entry is ReplaceDaysByRefTx, which writes choice 11's row.
func (s *Service) ReplaceDaysTx(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, cmd ReplaceDays, admit func(context.Context) error) (Written, error) {
	if err := cmd.check(); err != nil {
		return Written{}, err
	}
	return s.replaceAPI(ctx, tx, tenantID, cmd, nil, admit, func(context.Context, *store.Queries) (ReplaceDays, error) { return cmd, nil })
}

// APIReplaceDays is the /v1 body's command (PUT /v1/employees/{ref}/shifts): the person and the venue by the
// integrator's refs, the department by its id (choice 2), the dates and the slices as ReplaceDays carries them, and
// who acted (the audit row's). It is planwire's Write: the /v1 surface may not import this package (Q94), so the
// command's type lives on the wire.
type APIReplaceDays = planwire.Write

// APIAct is who wrote through /v1 (K-23): the key's or the grant's id -- the audit row's actor and detail.credential
// --, detail.via ("api") and, for an OAuth grant, detail.client_id ("" for an API key). planwire's Act.
type APIAct = planwire.Act

// ActionPlanReplaced is the /v1 plan write's audit action (choice 11, O2): one row per write. The panel's slice arm
// writes none (its trail is shift_log).
const ActionPlanReplaced = "shift_plan.replaced"

// apiPlanDetail is the audit row's detail, a CLOSED key list (choice 11): the person's id, the unit's ids, the week,
// how many days and how many slices -- and the /v1 act's keys. No time, no name, no ref and no body (CLAUDE.md §7).
type apiPlanDetail struct {
	EmployeeID    string      `json:"employee_id"`
	Unit          apiPlanUnit `json:"unit"`
	Week          string      `json:"week"`
	Days          int         `json:"days"`
	SlicesCreated int         `json:"slices_created"`
	Via           string      `json:"via"`
	Credential    string      `json:"credential"`
	ClientID      string      `json:"client_id,omitempty"`
}

// apiPlanUnit is the unit key: the venue's id and the department's, null for the venue's own unit.
type apiPlanUnit struct {
	LocationID   string  `json:"location_id"`
	DepartmentID *string `json:"department_id"`
}

func apiDetailOf(a APIAct, cmd ReplaceDays, out Written) apiPlanDetail {
	d := apiPlanDetail{
		EmployeeID: cmd.EmployeeID.String(), Unit: apiPlanUnit{LocationID: cmd.LocationID.String()},
		Week: cmd.Week().String(), Days: len(cmd.Dates), SlicesCreated: len(out.Created),
		Via: a.Via, Credential: a.CredentialID.String(), ClientID: a.ClientID,
	}
	if cmd.DepartmentID != nil {
		dep := cmd.DepartmentID.String()
		d.Unit.DepartmentID = &dep
	}
	return d
}

// ReplaceDaysByRefTx is ReplaceDaysTx with the refs resolved inside the transaction, each at its step: the venue's
// ref after the suspension (B3: no venue under it is ErrUnknownUnit), the person's with the person (B6: no row under
// it is ErrUnknownPerson). A ref nobody holds is never answered early -- a write whose venue is unknown says so before
// anything about the person, and a person nobody holds waits for the plan lock and the write's own slices like any
// other (choice 8, Kabul 9).
func (s *Service) ReplaceDaysByRefTx(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, c APIReplaceDays, admit func(context.Context) error) (Written, error) {
	if c.EmployeeRef == "" || c.LocationRef == "" || c.Act.CredentialID == uuid.Nil || c.Act.Via == "" {
		return Written{}, ErrInvalid
	}
	if s.trail == nil {
		return Written{}, ErrNoTrail
	}
	shape := ReplaceDays{Unit: Unit{DepartmentID: c.DepartmentID}, Dates: c.Dates, Slices: c.Slices}
	if err := shape.checkShape(); err != nil {
		return Written{}, err
	}
	return s.replaceAPI(ctx, tx, tenantID, shape, &c.Act, admit, func(ctx context.Context, q *store.Queries) (ReplaceDays, error) {
		cmd := shape
		venueRef := c.LocationRef
		venue, err := q.GetLocationIDByExternalRef(ctx, store.GetLocationIDByExternalRefParams{TenantID: tenantID, ExternalRef: &venueRef})
		if errors.Is(err, pgx.ErrNoRows) {
			return ReplaceDays{}, ErrUnknownUnit
		}
		if err != nil {
			return ReplaceDays{}, fmt.Errorf("shifts: resolve the venue: %w", err)
		}
		cmd.LocationID = venue
		personRef := c.EmployeeRef
		person, err := q.GetLatestEmployeeByExternalRef(ctx, store.GetLatestEmployeeByExternalRefParams{TenantID: tenantID, ExternalRef: &personRef})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			// An id no row holds: replaceLocked's LockPlanPerson finds nobody, takes no lock, and step 5 answers
			// ErrUnknownPerson after every refusal that needs no knowledge of the person.
			person = uuid.New()
		case err != nil:
			return ReplaceDays{}, fmt.Errorf("shifts: resolve the person: %w", err)
		}
		cmd.EmployeeID = person
		return cmd, nil
	})
}

// replaceAPI is the /v1 entries' one body: the leave half, the mark (B1), the suspension (B2), resolve -- the ids
// (ReplaceDaysByRefTx's refs, B3's venue among them) --, then replaceLocked and, with an act, the audit row. The
// command's shape is checked by the caller.
func (s *Service) replaceAPI(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, shape ReplaceDays, act *APIAct, admit func(context.Context) error,
	resolve func(context.Context, *store.Queries) (ReplaceDays, error)) (Written, error) {
	if tx == nil || tenantID == uuid.Nil {
		return Written{}, ErrInvalid
	}
	if shape.Label != "" {
		return Written{}, ErrInvalid
	}
	if s.leave == nil {
		return Written{}, ErrNoLeaveHalf
	}
	q := store.New(tx)
	connected, err := q.LockTenantRMSConnected(ctx, tenantID)
	if err != nil {
		return Written{}, fmt.Errorf("%w: %w", ErrConnectionUnavailable, err)
	}
	if !connected {
		return Written{}, ErrNotConnected
	}
	if admit != nil {
		if err := admit(ctx); err != nil {
			return Written{}, err
		}
	}
	cmd, err := resolve(ctx, q)
	if err != nil {
		return Written{}, err
	}
	if err := cmd.check(); err != nil {
		return Written{}, err
	}
	out, err := s.replaceLocked(ctx, tx, tenantID, cmd, replacePath{
		api: true,
		unit: func(ctx context.Context, q *store.Queries) (permission.Actor, error) {
			return permission.Actor{}, apiUnit(ctx, q, tenantID, cmd.Unit)
		},
	})
	if err != nil {
		return Written{}, APIRefusal(err, cmd.Week())
	}
	if act != nil {
		credential := act.CredentialID
		if _, err := s.trail.RecordTx(ctx, tx, audit.Event{
			TenantID: tenantID, ActorID: &credential, Action: ActionPlanReplaced, Target: out.Entry.String(),
			Detail: apiDetailOf(*act, cmd, out),
		}); err != nil {
			return Written{}, fmt.Errorf("shifts: write the trail: %w", err)
		}
	}
	return out, nil
}

// APIRefusal maps a database refusal of the /v1 plan write -- at an INSERT or at the runner's commit -- to the Go
// gate's answer: TS001 on shift_plan_week_is_open is ErrWeekLocked (weekLockedFrom), 00178's closure belt is
// ErrNotConnected. Any other error comes back as it is.
func APIRefusal(err error, w workweek.Week) error {
	if locked := weekLockedFrom(err, w); locked != nil {
		return locked
	}
	if connectionRefused(err) {
		return ErrNotConnected
	}
	return err
}

// WritePlanTx is ReplaceDaysByRefTx as the /v1 surface sees it (planwire, Q94): the entry the write logged -- never
// Written, which names the day labels the panel's arm records -- and every error in PlanRefusal's closed form.
func (s *Service) WritePlanTx(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, w planwire.Write, admit func(context.Context) error) (uuid.UUID, error) {
	out, err := s.ReplaceDaysByRefTx(ctx, tx, tenantID, w, admit)
	if err != nil {
		week := workweek.Week{}
		if len(w.Dates) > 0 {
			week = workweek.WeekOf(w.Dates[0])
		}
		return uuid.Nil, s.PlanRefusal(err, week)
	}
	return out.Entry, nil
}

// PlanRefusal is a /v1 plan write's error -- the domain's, or a database refusal at an INSERT or at the runner's commit
// (APIRefusal) -- in planwire's closed form: a *planwire.Refusal for a refusal, a *planwire.Failure for a write that
// could not complete for a named cause, any other error as it is. A method so the surface reaches it through its
// consumer interface.
func (s *Service) PlanRefusal(err error, w workweek.Week) error {
	err = APIRefusal(err, w)
	var outside *EmploymentError
	var leave *LeaveOnDayError
	var clash *ClashError
	switch {
	case errors.Is(err, ErrNotConnected):
		return &planwire.Refusal{Kind: planwire.NotConnected}
	case errors.Is(err, ErrUnknownUnit):
		return &planwire.Refusal{Kind: planwire.UnknownUnit}
	case errors.Is(err, ErrUnitMismatch):
		return &planwire.Refusal{Kind: planwire.UnitMismatch}
	case errors.Is(err, ErrWeekLocked):
		return &planwire.Refusal{Kind: planwire.WeekBegun}
	case errors.Is(err, ErrSelfOverlap):
		return &planwire.Refusal{Kind: planwire.SlicesOverlap}
	case errors.Is(err, ErrSameStartEnd):
		return &planwire.Refusal{Kind: planwire.StartIsEnd}
	case errors.Is(err, ErrUnknownPerson):
		return &planwire.Refusal{Kind: planwire.UnknownPerson}
	case errors.As(err, &outside):
		return &planwire.Refusal{Kind: planwire.OutsideEmployment, Date: outside.Date}
	case errors.As(err, &leave):
		return &planwire.Refusal{Kind: planwire.LeaveOnDay, Date: leave.Date}
	case errors.As(err, &clash):
		return &planwire.Refusal{Kind: planwire.ClashesElsewhere, Date: clash.Date, VenueRef: clash.VenueRef,
			DepartmentID: clash.Unit.DepartmentID}
	case errors.Is(err, ErrNoLeaveHalf):
		return &planwire.Failure{Class: planwire.ClassNoLeaveHalf, Err: err}
	case errors.Is(err, ErrNoTrail):
		return &planwire.Failure{Class: planwire.ClassNoTrail, Err: err}
	case errors.Is(err, ErrConnectionUnavailable):
		return &planwire.Failure{Class: planwire.ClassConnection, Err: err}
	case errors.Is(err, ErrInvalid):
		return &planwire.Failure{Class: planwire.ClassInvalid, Err: err}
	}
	return err
}

// apiUnit is /v1's step 2: the unit is this business's and its two halves agree. No scope is asked; an unknown venue
// or department comes before a mismatched pair (choice 8 B3).
func apiUnit(ctx context.Context, q *store.Queries, tenantID uuid.UUID, u Unit) error {
	unit, err := q.GetShiftUnit(ctx, store.GetShiftUnitParams{TenantID: tenantID, LocationID: u.LocationID, DepartmentID: u.DepartmentID})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrUnknownUnit
	}
	if err != nil {
		return fmt.Errorf("shifts: read the unit: %w", err)
	}
	if u.DepartmentID != nil {
		if unit.DepartmentLocationID == nil {
			return ErrUnknownUnit
		}
		if *unit.DepartmentLocationID != unit.LocationID {
			return ErrUnitMismatch
		}
	}
	return nil
}

// apiDays is /v1's steps 5a and 6: leave of the leave class on a date refuses (LeaveOnDays; a rest label never does,
// and no label is ended), then the other units' rows, as the panel's planDays reads them.
func (s *Service) apiDays(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, cmd ReplaceDays) (dayChange, error) {
	held, err := s.leave.LeaveOnDays(ctx, tx, tenantID, cmd.EmployeeID, cmd.Dates)
	if err != nil {
		return dayChange{}, fmt.Errorf("shifts: read the person's leave: %w", err)
	}
	if len(held) > 0 {
		return dayChange{}, &LeaveOnDayError{Date: held[0]}
	}
	fresh := freshOf(cmd)
	own, err := otherUnits(ctx, store.New(tx), tenantID, cmd, fresh)
	if err != nil {
		return dayChange{}, err
	}
	return dayChange{own: own, fresh: fresh}, nil
}

// writeAPIDays is /v1's step 7 under the parent the caller wrote: a 'removed' child per replaced row, a row and its
// 'created' child per slice and date -- writeDays' rows with no writer and no label rows.
func (s *Service) writeAPIDays(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, cmd ReplaceDays, entry uuid.UUID, c dayChange) (Written, error) {
	q := store.New(tx)
	var out Written
	child := func(kind string, shift uuid.UUID) error {
		return q.InsertAPIShiftLogChild(ctx, store.InsertAPIShiftLogChildParams{
			TenantID: tenantID, ParentID: &entry, Kind: kind, LocationID: cmd.LocationID,
			DepartmentID: cmd.DepartmentID, ShiftID: &shift,
		})
	}
	for _, id := range c.own {
		if err := child(kindRemoved, id); err != nil {
			return Written{}, fmt.Errorf("shifts: remove a replaced shift: %w", err)
		}
		out.Removed = append(out.Removed, id)
	}
	for _, f := range c.fresh {
		id, err := q.InsertAPIPlannedShift(ctx, store.InsertAPIPlannedShiftParams{
			TenantID: tenantID, EmployeeID: cmd.EmployeeID, LocationID: cmd.LocationID, DepartmentID: cmd.DepartmentID,
			WorkDate: pgDay(f.Day), StartTime: pgClock(f.Start), EndTime: pgClock(f.End),
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return Written{}, ErrUnitMismatch
		}
		if err != nil {
			return Written{}, fmt.Errorf("shifts: write a shift: %w", err)
		}
		if err := child(kindCreated, id); err != nil {
			return Written{}, fmt.Errorf("shifts: log a written shift: %w", err)
		}
		out.Created = append(out.Created, id)
	}
	return out, nil
}
