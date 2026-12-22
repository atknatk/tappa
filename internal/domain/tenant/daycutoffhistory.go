package tenant

// daycutoffhistory.go -- the DATED business day's writers (M17-28; ADR 0052 K2; HR-REF §1.2.6, §4.6): a person's history
// "from day D on", a person's one-day exception and its withdrawal, and the dated row every DayCutoffs.Set writes beside
// its column. The resolver is internal/domain/businessday's; the tap reads it through internal/domain/dayread.
//
// THE ORDER (M17-28 choice 8): the bound → (M17-31: no unit key -- the belt try-locks them; ADR 0052 M17-31 note 5) →
// Actor.Mark → the person read under its lock → the own-row rule (ADR 0037) → the reach (the lock check's hook) → the
// row + the mirror + audit_log, one transaction.
//
// THE MIRROR (choice 8, named): every write sets the 00064 column to the value in force TODAY, so an older binary rolled
// back to reads today's value. A history row dated in the past touches the column only when it reaches today; an
// exception never does (the old binary knows no exception -- a named cost). The resolver never reads the column.

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/domain/businessday"
	"github.com/atknatk/tappa/internal/domain/dayread"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/store"
)

// ActionEmployeeDayCutoffExceptionUpdated is a person's one-day exception set or withdrawn. A history row is
// ActionEmployeeDayCutoffUpdated (the level's one action, so the screen's version counts it), its detail dated.
const ActionEmployeeDayCutoffExceptionUpdated = "employee.day_cutoff_exception_updated"

var (
	// ErrCutoffFromFuture: a person's history starts today at the latest; one future night is an exception.
	ErrCutoffFromFuture = errors.New("tenant: a business day change starts today or on a past day")
	// ErrNoBusinessToday: the business's zone could not be loaded, so "today" -- the start of a dated row -- is unknown.
	ErrNoBusinessToday = errors.New("tenant: the business's time zone cannot be loaded, so today is unknown")
)

// LockKind is which dated write asks the week lock.
type LockKind string

// The three dated writes.
const (
	LockPerson    LockKind = "person"    // a person's history from Day on (SetPersonFrom, Set at the person level)
	LockException LockKind = "exception" // a person's one-day exception on Day, set or withdrawn
	LockTier      LockKind = "tier"      // the business's, a branch's or a department's value from today on (Set)
)

// LockAsk is what a dated write hands the week lock (M17-31; the M17-28 review's B1): who and what is written, from which
// day, how far its meaning reaches, and whose days it re-buckets. The lock decides which unit-weeks that touches (M17-31
// choice 11) -- this package names no unit and no week.
type LockAsk struct {
	TenantID uuid.UUID
	Kind     LockKind
	// Level is the level written: CutoffPerson for a person's history and an exception.
	Level CutoffLevel
	// Subject is the level's subject: the business's id, the venue, the department, or the person.
	Subject uuid.UUID
	// Venue is a tier's venue: the branch itself, a department's own venue (departments.location_id); nil for the
	// business and a person.
	Venue *uuid.UUID
	// EmployeeID is the person of a history or an exception write; nil for a tier.
	EmployeeID *uuid.UUID
	// Day is the write's first day: the history's start, the exception's day, today for a tier.
	Day workweek.Date
	// Reach is the run of days whose cutoff the write changes (businessday.HistoryReach / ExceptionReach), the day
	// before added when Day's cutoff rises (businessday.LockReach) -- a history or a tier write; an exception reaches its
	// day alone (the card's choice 9).
	Reach businessday.Reach
	// Heirs are the people whose days Reach re-buckets: the person, or a tier's heirs on Day -- the people who read it
	// that day by the resolver (cutoffWorld.heirsOf over the dated world, the review's People; B2).
	Heirs []uuid.UUID
}

// LockCheck is the week lock's hook (M17-31): it is handed the write's LockAsk inside the write's transaction, after the
// person's lock and before the row, and its error refuses the write. worklock.CutoffCheck in production; nil in a test
// (00161's belt answers then).
type LockCheck func(ctx context.Context, tx pgx.Tx, ask LockAsk) error

// PersonCutoffCommand is a person's history write: Value from From on (nil = back to the cascade).
type PersonCutoffCommand struct {
	TenantID   uuid.UUID
	ActorID    uuid.UUID
	Actor      CardActor
	EmployeeID uuid.UUID
	From       workweek.Date
	Value      *time.Duration
}

// ExceptionCutoffCommand is one day's exception: Value on Day alone (nil = the exception withdrawn).
type ExceptionCutoffCommand struct {
	TenantID   uuid.UUID
	ActorID    uuid.UUID
	Actor      CardActor
	EmployeeID uuid.UUID
	Day        workweek.Date
	Value      *time.Duration
}

// DatedCutoffChange is what a dated write did: the person's own value on the day before and after (nil = inherits / no
// exception), the reach the lock check was given, and whether an owner wrote their own linked row.
type DatedCutoffChange struct {
	From, To    *time.Duration
	Reach       businessday.Reach
	SelfDecided bool
}

// datedCutoffDetail is the trail row of a dated write: the level ("person" or "exception"), the person, the day, the
// person's own value before and after -- clock times, no personal data (ADR 0052 K6) -- and the owner's stamp.
type datedCutoffDetail struct {
	Level         string `json:"level"`
	SubjectID     string `json:"subject_id"`
	EffectiveFrom string `json:"effective_from"`
	From          string `json:"from"`
	To            string `json:"to"`
	SelfDecided   bool   `json:"self_decided,omitempty"`
}

func checkDatedCutoff(tenantID, actorID, employeeID uuid.UUID, a CardActor, day workweek.Date, value *time.Duration) error {
	switch {
	case tenantID == uuid.Nil:
		return errors.New("tenant: tenant id is required")
	case actorID == uuid.Nil:
		return errors.New("tenant: actor id is required")
	case employeeID == uuid.Nil:
		return errors.New("tenant: a person is required")
	case !day.Valid():
		return errors.New("tenant: a business day change names a real day")
	case value != nil && !ValidDayCutoff(*value):
		return ErrDayCutoff
	}
	return unitActor(a, tenantID, actorID)
}

// SetPersonFrom writes the person's value from c.From on: a new history row (an edit of the same start is a new row the
// resolver's tie-breaks make win -- choice 2). c.From is today or a past day; the person's OWN value on c.From already
// being c.Value writes nothing (ErrSameDayCutoff -- SDH-06). A linked manager's own row is ErrOwnCardField; an owner's is
// stamped self_decided.
func (s *DayCutoffs) SetPersonFrom(ctx context.Context, c PersonCutoffCommand) (DatedCutoffChange, error) {
	if err := checkDatedCutoff(c.TenantID, c.ActorID, c.EmployeeID, c.Actor, c.From, c.Value); err != nil {
		return DatedCutoffChange{}, err
	}
	var out DatedCutoffChange
	err := s.data.WithTenant(ctx, c.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		if err := c.Actor.Mark(ctx, tx); err != nil {
			return fmt.Errorf("%w: %w", ErrNoCardActor, err)
		}
		q := store.New(tx)
		today, err := s.businessToday(ctx, q, c.TenantID)
		if err != nil {
			return err
		}
		if c.From.After(today) {
			return ErrCutoffFromFuture
		}
		own, err := s.lockPerson(ctx, tx, q, c.Actor, c.EmployeeID)
		if err != nil {
			return err
		}
		before, err := personRows(ctx, q, c.TenantID, c.EmployeeID)
		if err != nil {
			return err
		}
		was := businessday.PersonOwn(before, c.From)
		if sameCutoff(was, c.Value) {
			return ErrSameDayCutoff
		}
		reach := businessday.HistoryReach(before, c.From)
		after := append(append([]businessday.Row(nil), before...), pendingRow(c.From, c.Value))
		if err := s.checkLock(ctx, tx, q, LockAsk{TenantID: c.TenantID, Kind: LockPerson, Level: CutoffPerson,
			Subject: c.EmployeeID, Day: c.From, Reach: reach}, func(f *businessday.Facts) {
			f.Person = append(f.Person, pendingRow(c.From, c.Value))
		}); err != nil {
			return err
		}
		if _, err := q.InsertEmployeeDayCutoffHistory(ctx, store.InsertEmployeeDayCutoffHistoryParams{
			TenantID: c.TenantID, EmployeeID: c.EmployeeID, EffectiveFrom: pgDay(c.From), DayCutoff: pgTime(c.Value),
			CreatedBy: &c.ActorID,
		}); err != nil {
			return fmt.Errorf("write the business day history: %w", ownCardBelt(err))
		}
		// The mirror: the column is the person's own value TODAY.
		if mirrorWas, mirrorIs := businessday.PersonOwn(before, today), businessday.PersonOwn(after, today); !sameCutoff(mirrorWas, mirrorIs) {
			if _, err := q.SetEmployeeDayCutoff(ctx, store.SetEmployeeDayCutoffParams{
				DayCutoff: pgTime(mirrorIs), TenantID: c.TenantID, ID: c.EmployeeID}); err != nil {
				return fmt.Errorf("mirror the person's cutoff: %w", ownCardBelt(err))
			}
		}
		out = DatedCutoffChange{From: was, To: c.Value, Reach: reach, SelfDecided: own.selfDecided(true)}
		_, err = s.trail.RecordTx(ctx, tx, audit.Event{
			TenantID: c.TenantID, ActorID: &c.ActorID, Action: ActionEmployeeDayCutoffUpdated, Target: c.EmployeeID.String(),
			Detail: datedCutoffDetail{Level: string(CutoffPerson), SubjectID: c.EmployeeID.String(),
				EffectiveFrom: c.From.String(), From: ClockText(was), To: ClockText(c.Value), SelfDecided: out.SelfDecided},
		})
		return err
	})
	if week, ok := WeekBelt(err); ok {
		return DatedCutoffChange{}, week
	}
	if err != nil {
		return DatedCutoffChange{}, err
	}
	s.log.Info("business day history written", "subject_id", c.EmployeeID, "actor_id", c.ActorID,
		"effective_from", c.From.String(), "from", ClockText(out.From), "to", ClockText(out.To))
	return out, nil
}

// SetException writes the person's exception on c.Day (a past day, today or a future one); c.Value nil withdraws it (a
// tombstone row). The exception in force already being c.Value -- or nothing to withdraw -- writes nothing
// (ErrSameDayCutoff). The column is not mirrored (the package comment).
func (s *DayCutoffs) SetException(ctx context.Context, c ExceptionCutoffCommand) (DatedCutoffChange, error) {
	if err := checkDatedCutoff(c.TenantID, c.ActorID, c.EmployeeID, c.Actor, c.Day, c.Value); err != nil {
		return DatedCutoffChange{}, err
	}
	var out DatedCutoffChange
	err := s.data.WithTenant(ctx, c.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		if err := c.Actor.Mark(ctx, tx); err != nil {
			return fmt.Errorf("%w: %w", ErrNoCardActor, err)
		}
		q := store.New(tx)
		own, err := s.lockPerson(ctx, tx, q, c.Actor, c.EmployeeID)
		if err != nil {
			return err
		}
		rows, err := q.ListEmployeeDayCutoffExceptionsOn(ctx, store.ListEmployeeDayCutoffExceptionsOnParams{
			TenantID: c.TenantID, EmployeeID: c.EmployeeID, Day: pgDay(c.Day)})
		if err != nil {
			return fmt.Errorf("read the day's exception: %w", err)
		}
		var on []businessday.Row
		for _, r := range rows {
			on = append(on, businessday.Row{ID: r.ID, From: c.Day, Cutoff: durationOf(r.DayCutoff), CreatedAt: r.CreatedAt})
		}
		was := businessday.ExceptionOn(on, c.Day)
		if sameCutoff(was, c.Value) {
			return ErrSameDayCutoff
		}
		reach := businessday.ExceptionReach(c.Day)
		if s.lockCheck != nil {
			person := c.EmployeeID
			if err := s.lockCheck(ctx, tx, LockAsk{TenantID: c.TenantID, Kind: LockException, Level: CutoffPerson,
				Subject: c.EmployeeID, EmployeeID: &person, Day: c.Day, Reach: reach, Heirs: []uuid.UUID{c.EmployeeID}}); err != nil {
				return err
			}
		}
		if _, err := q.InsertEmployeeDayCutoffException(ctx, store.InsertEmployeeDayCutoffExceptionParams{
			TenantID: c.TenantID, EmployeeID: c.EmployeeID, Day: pgDay(c.Day), DayCutoff: pgTime(c.Value), CreatedBy: c.ActorID,
		}); err != nil {
			return fmt.Errorf("write the business day exception: %w", ownCardBelt(err))
		}
		out = DatedCutoffChange{From: was, To: c.Value, Reach: reach, SelfDecided: own.selfDecided(true)}
		_, err = s.trail.RecordTx(ctx, tx, audit.Event{
			TenantID: c.TenantID, ActorID: &c.ActorID, Action: ActionEmployeeDayCutoffExceptionUpdated,
			Target: c.EmployeeID.String(),
			Detail: datedCutoffDetail{Level: "exception", SubjectID: c.EmployeeID.String(),
				EffectiveFrom: c.Day.String(), From: ClockText(was), To: ClockText(c.Value), SelfDecided: out.SelfDecided},
		})
		return err
	})
	if week, ok := WeekBelt(err); ok {
		return DatedCutoffChange{}, week
	}
	if err != nil {
		return DatedCutoffChange{}, err
	}
	s.log.Info("business day exception written", "subject_id", c.EmployeeID, "actor_id", c.ActorID,
		"day", c.Day.String(), "from", ClockText(out.From), "to", ClockText(out.To))
	return out, nil
}

// lockPerson takes the person's lock and applies the own-row rule (ADR 0037 §4; choice 10's Go layer -- 00160's
// day_cutoff_not_on_own_row is the second): a manager login linked to the person is refused, an owner passes.
func (s *DayCutoffs) lockPerson(ctx context.Context, tx pgx.Tx, q *store.Queries, a CardActor, employeeID uuid.UUID) (ownCard, error) {
	p, err := q.LockEmployeeForDayCutoff(ctx, store.LockEmployeeForDayCutoffParams{TenantID: a.TenantID(), EmployeeID: employeeID})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return ownCard{}, ErrUnknownEmployee
	case err != nil:
		return ownCard{}, fmt.Errorf("lock the person: %w", err)
	case p.Status == "deactivated":
		// The screen's world: a person who has left taps nothing and is no subject (ListDayCutoffPeople).
		return ownCard{}, ErrUnknownEmployee
	}
	own, err := readOwnCard(ctx, tx, q, a, employeeID)
	if err != nil {
		return ownCard{}, err
	}
	if own.linked && !own.owner {
		return ownCard{}, ErrOwnCardField
	}
	return own, nil
}

// checkLock hands a person's history write to the week lock (M17-31), the day before added when the first day's resolved
// cutoff rises with the change (businessday.LockReach): the old and the new value on ask.Day are the resolver's, read in
// tx. The person is ask.Subject; EmployeeID and Heirs are filled here.
func (s *DayCutoffs) checkLock(ctx context.Context, tx pgx.Tx, q *store.Queries, ask LockAsk, change func(*businessday.Facts)) error {
	if s.lockCheck == nil {
		return nil
	}
	person := ask.Subject
	f, err := dayread.Read(ctx, q, ask.TenantID, person, ask.Day.AddDays(-1), ask.Day.AddDays(1))
	if err != nil {
		return err
	}
	old, ok := f.On(ask.Day)
	if !ok {
		return fmt.Errorf("tenant: the business day of %s does not resolve", ask.Day)
	}
	change(&f)
	next, ok := f.On(ask.Day)
	if !ok {
		return fmt.Errorf("tenant: the business day of %s does not resolve", ask.Day)
	}
	ask.EmployeeID, ask.Heirs = &person, []uuid.UUID{person}
	ask.Reach = businessday.LockReach(ask.Reach, old.Cutoff, next.Cutoff)
	return s.lockCheck(ctx, tx, ask)
}

// businessToday is today in the business's zone, on the directory's clock, read in tx.
func (s *DayCutoffs) businessToday(ctx context.Context, q *store.Queries, tenantID uuid.UUID) (workweek.Date, error) {
	clock, err := q.GetTenantClock(ctx, tenantID)
	if err != nil {
		return workweek.Date{}, fmt.Errorf("read the business's zone: %w", err)
	}
	if clock.Timezone == "" || clock.Timezone == "Local" {
		return workweek.Date{}, ErrNoBusinessToday
	}
	loc, err := time.LoadLocation(clock.Timezone)
	if err != nil {
		return workweek.Date{}, fmt.Errorf("%w: %w", ErrNoBusinessToday, err)
	}
	return workweek.DateIn(s.dir.clock(), loc), nil
}

// personRows is the person's whole history as the resolver's rows.
func personRows(ctx context.Context, q *store.Queries, tenantID, employeeID uuid.UUID) ([]businessday.Row, error) {
	rows, err := q.ListEmployeeDayCutoffHistory(ctx, store.ListEmployeeDayCutoffHistoryParams{TenantID: tenantID, EmployeeID: employeeID})
	if err != nil {
		return nil, fmt.Errorf("read the business day history: %w", err)
	}
	out := make([]businessday.Row, 0, len(rows))
	for _, r := range rows {
		out = append(out, businessday.Row{ID: r.ID, From: workweek.DateIn(r.EffectiveFrom.Time, time.UTC), Cutoff: durationOf(r.DayCutoff), CreatedAt: r.CreatedAt})
	}
	return out, nil
}

// tierRows is one tier subject's whole history as the resolver's rows.
func tierRows(ctx context.Context, q *store.Queries, tenantID uuid.UUID, level string, location, department *uuid.UUID) ([]businessday.Row, error) {
	rows, err := q.ListDayCutoffTierHistory(ctx, store.ListDayCutoffTierHistoryParams{
		TenantID: tenantID, Level: level, LocationID: location, DepartmentID: department})
	if err != nil {
		return nil, fmt.Errorf("read the %s's business day history: %w", level, err)
	}
	out := make([]businessday.Row, 0, len(rows))
	for _, r := range rows {
		out = append(out, businessday.Row{ID: r.ID, From: workweek.DateIn(r.EffectiveFrom.Time, time.UTC), Cutoff: durationOf(r.DayCutoff), CreatedAt: r.CreatedAt})
	}
	return out, nil
}

// pendingRow is a row about to be written, as the resolver will see it: the newest of its start.
func pendingRow(day workweek.Date, value *time.Duration) businessday.Row {
	return businessday.Row{ID: businessday.Key{0: 0xff, 15: 0xff}, From: day, Cutoff: value,
		CreatedAt: time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)}
}

// dateLevel writes DayCutoffs.Set's dated row from today: the tier's (business, branch, department) or the person's
// history. The write goes to the lock check first: a person's through checkLock; a tier's with its reach from today to
// its next break, the day before added when today's cutoff rises for the level's heirs (LockReach over the level's
// chain on today, w.effective -- the B1 fix: a tier asked from today alone missed D−1), and its heirs on today (B2).
func (s *DayCutoffs) dateLevel(ctx context.Context, tx pgx.Tx, q *store.Queries, c SetCutoffCommand, w cutoffWorld) error {
	today := w.today
	if c.Level == CutoffPerson {
		rows, err := personRows(ctx, q, c.TenantID, c.SubjectID)
		if err != nil {
			return err
		}
		if err := s.checkLock(ctx, tx, q, LockAsk{TenantID: c.TenantID, Kind: LockPerson, Level: CutoffPerson,
			Subject: c.SubjectID, Day: today, Reach: businessday.HistoryReach(rows, today)},
			func(f *businessday.Facts) { f.Person = append(f.Person, pendingRow(today, c.Value)) }); err != nil {
			return err
		}
		if _, err := q.InsertEmployeeDayCutoffHistory(ctx, store.InsertEmployeeDayCutoffHistoryParams{
			TenantID: c.TenantID, EmployeeID: c.SubjectID, EffectiveFrom: pgDay(today), DayCutoff: pgTime(c.Value),
			CreatedBy: &c.ActorID,
		}); err != nil {
			return fmt.Errorf("date the person's cutoff: %w", ownCardBelt(err))
		}
		return nil
	}
	p := store.InsertDayCutoffTierHistoryParams{TenantID: c.TenantID, EffectiveFrom: pgDay(today), DayCutoff: pgTime(c.Value),
		CreatedBy: &c.ActorID}
	// chain is a placement that reads the level on today: what its heirs' cutoff is, before and after.
	var chain cutoffPerson
	var venue *uuid.UUID
	switch c.Level {
	case CutoffBusiness:
		p.Level = "tenant"
	case CutoffBranch:
		p.Level, p.LocationID = "location", &c.SubjectID
		v := c.SubjectID
		venue, chain.branch = &v, &v
	case CutoffDepartment:
		p.Level, p.DepartmentID = "department", &c.SubjectID
		d, ok := w.departments[c.SubjectID]
		if !ok {
			return ErrUnknownDepartment
		}
		v, dep := d.venue, c.SubjectID
		venue, chain.branch, chain.department = &v, &v, &dep
	default:
		return ErrDayCutoffUnknownLevel
	}
	if s.lockCheck != nil {
		rows, err := tierRows(ctx, q, c.TenantID, p.Level, p.LocationID, p.DepartmentID)
		if err != nil {
			return err
		}
		old, _ := w.effective(chain, nil)
		next, _ := w.effective(chain, &override{level: c.Level, subject: c.SubjectID, value: c.Value})
		_, heirs := w.heirsOf(c.Level, c.SubjectID)
		if err := s.lockCheck(ctx, tx, LockAsk{TenantID: c.TenantID, Kind: LockTier, Level: c.Level, Subject: c.SubjectID,
			Venue: venue, Day: today, Reach: businessday.LockReach(businessday.HistoryReach(rows, today), old, next),
			Heirs: heirs}); err != nil {
			return err
		}
	}
	if _, err := q.InsertDayCutoffTierHistory(ctx, p); err != nil {
		return fmt.Errorf("date the %s cutoff: %w", c.Level, err)
	}
	return nil
}
