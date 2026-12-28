package leave

// editor.go -- THE SHIFT EDITOR'S LEAVE HALF (M17-17; docs/plan/m17-ik.md M17-17 and the hand-offs M17-22 and M17-23
// wrote into it): what the day-type buttons, their counter badges and the "Also scheduled at other branches" block
// draw. It is a READ: no lock is taken, nothing is written, and its answer is advisory -- the label arm's write takes the
// person's 'leave:' lock and asks the same gate again (M17-23 step 10), so a stale editor is refused, never obeyed.
//
// ONE GATE, NOT A COPY (M17-23's hand-off to this card; the coordinator's note of 2026-12-21): every button is read.go's
// gate() -- the one orchestration Mark, Confirm and the label arm call -- over readFacts with the six codes' needOf,
// each closed reason passed through RefusalFor. The side is the caller's (Planning for the Shifts editor). The badges are
// leaverules' AnnualBadge, SickBadge and MaternityBadge over the same facts (Q92 (a)'s countable Punched set included),
// so a badge, the gate and the write agree on one number. M17-25's card counter is NOT this reader: DayTypes reads the
// counters only for a day whose Monday home unit is in the ActLeaveMark view, while the card opens by the profile branch
// with ActLeaveRead -- M17-25 adds a sibling over the same readFacts and AnnualFor with the card's own view (the card's
// Kart düzeltmesi). DayTypes answers ErrUnknownPerson for a missing or archived person and closed+nil for one out of
// view: a caller that has not gated the person first (the grid's ErrUnknownPerson) must not expose the difference.
//
// EditorLeave with a Unit does not check that the unit is the reader's: the caller has (the Shifts handler decides
// ActShiftPlan on it first).
//
// WHAT A READER IS SHOWN (M17-22's hand-off, M17-20's visibility table):
//   - The day's Monday home unit out of the actor's ActLeaveMark view (a cover person of another branch): no code is
//     open, no badge is drawn and NO COUNT IS READ -- the label is that person's leave, and the label arm refuses it
//     with a 403 (ErrLabelOutOfView).
//   - Every closed button's reason passes through RefusalFor. A reason it withholds from the reader (a branch: the sick
//     and maternity limits and unpaid's lock) is drawn OPEN: a closed button would say what the refusal sentence may
//     not, because whether it is closed turns on sick or maternity days the reader may not know of. The write refuses
//     it neutrally (ErrGateWithheld) -- M17-23's named cost (d) for the label arm.
//   - The sick and maternity badges are drawn for head office alone (permission.HeadOffice). The annual badge is drawn
//     for every reader of a markable person: the annual counter is M17-22's named cost (typed for every reader).
//   - The other units' labels on the week: a label's type only when the record is in the reader's view (ActLeaveRead
//     over its days -- view.go's one definition); otherwise the line is untyped ("Day marked at {unit}"). A cover
//     person's labels are therefore always untyped: their Monday home is out of the view.

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/domain/leaverules"
	"github.com/atknatk/tappa/internal/domain/shifts"
	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
)

// DayType is one of the six buttons as a reader is shown it.
type DayType struct {
	Code leaverules.Code
	// Open: the button is drawn pressable. A reason RefusalFor withholds from the reader is drawn open (the file's
	// comment); Reason is then NoReason.
	Open   bool
	Reason leaverules.Reason
}

// DayTypes is the day-type gate of one person and one day, as one reader is shown it.
type DayTypes struct {
	// Markable: the day's Monday home unit is in the actor's ActLeaveMark view. False: every code is closed with no
	// reason of the rules (the label is another branch's person's leave), no badge is shown and nothing was counted.
	Markable bool
	// Types are the six codes in leaverules.Codes' order.
	Types []DayType
	// Active is the code of the day's live record, whichever unit wrote it, when that record is in the reader's view
	// ("" otherwise): the gate never closes it.
	Active leaverules.Code
	// Badges: Shown only for a full-time person; Sick and Maternity only for head office.
	Annual, Sick, Maternity leaverules.Badge
	// SickLimit is the business's sick tiers (the sick badge's hint names them; head office alone is shown it).
	SickLimit leaverules.Limit
	// WeeklyOffs are the person's weekly-off days in the day's ISO week, every unit, records in the reader's view only:
	// the editor's own check of the cap before a press (the write checks every record again).
	WeeklyOffs   []workweek.Date
	WeeklyOffCap int
}

// OtherLabel is another unit's planned label of the person on a day of the week (the editor's "Also scheduled at other
// branches" block, Q85 (a)).
type OtherLabel struct {
	Day workweek.Date
	// Venue is the unit's venue name; Department its department's, "" for a venue unit.
	Venue, Department string
	// Code is the label's type only when the record is in the reader's view; "" otherwise (an untyped line).
	Code leaverules.Code
}

// EditorQuery is what the shift editor asks: the person, the clicked day, the unit being planned and the side.
type EditorQuery struct {
	EmployeeID uuid.UUID
	Day        workweek.Date
	Unit       shifts.Unit
	// Side is the counters' filter: leaverules.Planning for the Shifts editor.
	Side leaverules.Context
}

// EditorLeave is the editor's leave half: the day types and badges of the clicked day, the unit's own planned label on
// it (Current, the button drawn pressed) and the other units' labels on the day's week.
type EditorLeave struct {
	DayTypes
	// Current is this unit's live planned label on the day ("" none; never another unit's).
	Current leaverules.Code
	Others  []OtherLabel
}

// DayTypes reads the day-type gate of one person and one day for actor (the file's comment), in a read transaction of
// its own. A person not on this business's roster, or archived, is ErrUnknownPerson.
func (s *Service) DayTypes(ctx context.Context, actor Actor, employeeID uuid.UUID, day workweek.Date, side leaverules.Context) (DayTypes, error) {
	got, err := s.EditorLeave(ctx, actor, EditorQuery{EmployeeID: employeeID, Day: day, Side: side})
	if err != nil {
		return DayTypes{}, err
	}
	return got.DayTypes, nil
}

// EditorLeave reads the editor's leave half for actor in one read transaction. q.Unit may be zero: no Current, no
// Others (DayTypes' use).
func (s *Service) EditorLeave(ctx context.Context, actor Actor, q EditorQuery) (EditorLeave, error) {
	tenantID, actorID, err := actorIDs(actor)
	if err != nil {
		return EditorLeave{}, err
	}
	if q.EmployeeID == uuid.Nil || !q.Day.Valid() || (q.Side != leaverules.Planning && q.Side != leaverules.Actual) {
		return EditorLeave{}, ErrInvalid
	}
	var out EditorLeave
	err = s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		out = EditorLeave{}
		qs := s.queries(tx)
		who, err := adminauth.ReadActor(ctx, tx, tenantID, actorID)
		if err != nil {
			return fmt.Errorf("leave: read the acting account: %w", adminauth.ScopeUnavailable(err))
		}
		p, err := qs.GetLeavePerson(ctx, store.GetLeavePersonParams{TenantID: tenantID, EmployeeID: q.EmployeeID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrUnknownPerson
		}
		if err != nil {
			return fmt.Errorf("leave: read the person: %w", err)
		}
		if p.Status == statusArchived {
			return ErrUnknownPerson
		}
		units, err := personUnits(ctx, qs, tenantID, q.EmployeeID)
		if err != nil {
			return err
		}
		f, err := s.readFacts(ctx, qs, tenantID, q.EmployeeID, []workweek.Date{q.Day}, needNone)
		if err != nil {
			return err
		}
		if q.Unit.LocationID != uuid.Nil {
			if out.Others, err = s.otherLabels(ctx, qs, tenantID, who, q, f.records, units); err != nil {
				return err
			}
		}
		if !s.inView(who, permission.ActLeaveMark, units, q.Day, q.Day) {
			out.Types = closedTypes()
			return nil
		}
		var staffing leaverules.Staffing
		if p.EmploymentType != nil {
			staffing = leaverules.StaffingOf(*p.EmploymentType)
		}
		cfg, err := configTx(ctx, qs, tenantID, false)
		if err != nil {
			return err
		}
		// The counted inputs (the entitlements and Q92 (a)'s punches) are read only for a markable person, through
		// the writes' own readFacts and the six gates' needOf.
		if f, err = s.readFacts(ctx, qs, tenantID, q.EmployeeID, []workweek.Date{q.Day}, editorNeed()); err != nil {
			return err
		}
		inViewRec := func(r liveRecord) bool {
			return s.inView(who, permission.ActLeaveRead, units, r.rule.From, r.rule.Through)
		}
		out.DayTypes = dayTypesOf(who, q.Side, q.Day, staffing, f, cfg, inViewRec)
		if q.Unit.LocationID != uuid.Nil {
			if r, held := liveOn(f.records, q.Day); held && r.planned() && r.unit != nil && r.unit.Is(q.Unit) && inViewRec(r) {
				out.Current = r.rule.Code
			}
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, ErrUnknownPerson) || errors.Is(err, adminauth.ErrScopeUnavailable) {
			return EditorLeave{}, err
		}
		return EditorLeave{}, fmt.Errorf("leave: read the editor's day: %w", err)
	}
	return out, nil
}

// needNone is readFacts' records alone: the editor reads the counted inputs only once the person is markable.
var needNone = need{}

// closedTypes is the six codes closed with no reason of the rules: the person's day is not the reader's to mark.
func closedTypes() []DayType {
	out := make([]DayType, 0, len(leaverules.Codes()))
	for _, c := range leaverules.Codes() {
		out = append(out, DayType{Code: c})
	}
	return out
}

// dayTypesOf is the pure half. THE BUTTONS ARE read.go's ONE ORCHESTRATION: each code is asked of gate() -- the same
// function Mark, Confirm and the label arm call, on the same facts -- about the one day, and every closed reason passes
// through RefusalFor. On the Actual side a day with a blocking punch closes every code first (Gate's priority 2; the
// writes answer it as their 409). The day's active record keeps its code open (Gate's rule) only when that record is in
// the reader's view (inView over all its days): an out-of-view record's code drawn open would name its type, so it is
// asked like any other code, over the same facts -- a button and its badge never disagree. The badges are leaverules'
// over the same FactsFor the gate builds, by the reader's view; the week's weekly offs are the records in view.
//
// NAMED COST (round 2, security LOW): the weekly-off cap counts every weekly off, out-of-view ones included, while
// WeeklyOffs lists the view's. A closed Weekly Off beside a short list says another unit's weekly off exists. A weekly
// off is no health datum; the gate is not narrowed (the write would be refused all the same).
func dayTypesOf(who permission.Actor, side leaverules.Context, day workweek.Date, staffing leaverules.Staffing, f facts,
	cfg Config, inViewRec func(liveRecord) bool) DayTypes {
	in := leaverules.FactsFor(leaverules.Input{
		Context: side, Day: day, Staffing: staffing, Records: f.rules(), Punched: f.punched,
		Entitlements: f.entitlements, Types: cfg.Types, Settings: cfg.Settings,
	})
	out := DayTypes{Markable: true, WeeklyOffCap: cfg.Settings.WeeklyOffCap}
	if active, held := liveOn(f.records, day); held && inViewRec(active) {
		out.Active = active.rule.Code
	}
	for _, c := range leaverules.Codes() {
		reason := leaverules.NoReason
		switch {
		case c == out.Active:
		case side == leaverules.Actual && f.blocking[day]:
			reason = leaverules.ReasonPunched
		default:
			// A hidden record's code included: it is asked as a fresh mark over the SAME facts the badges count
			// (gate() clears the active code). Asking it without that record would open the button against a full
			// badge -- a full allowance with Annual open names a hidden annual record (round 2's finding).
			reason = gate(side, c, []workweek.Date{day}, staffing, f, cfg).reason
		}
		t := DayType{Code: c, Open: reason == leaverules.NoReason, Reason: reason}
		if !t.Open && errors.Is(RefusalFor(who, reason), ErrGateWithheld) {
			t = DayType{Code: c, Open: true}
		}
		out.Types = append(out.Types, t)
	}
	out.Annual = leaverules.AnnualBadge(staffing, in.Annual, cfg.Settings.BadgeAmberDays)
	if permission.HeadOffice(who) {
		out.SickLimit = cfg.Types.Config(leaverules.Sick).Limit()
		out.Sick = leaverules.SickBadge(staffing, in.Sick, out.SickLimit)
		out.Maternity = leaverules.MaternityBadge(staffing, in.Maternity)
	}
	week := workweek.WeekOf(day)
	for _, r := range f.records {
		if r.rule.Code != leaverules.WeeklyOff || !inViewRec(r) {
			continue
		}
		for d := r.rule.From; !d.After(r.rule.Through); d = d.AddDays(1) {
			if week.Contains(d) {
				out.WeeklyOffs = append(out.WeeklyOffs, d)
			}
		}
	}
	return out
}

// editorNeed is what the six codes' gates read together: the union of needOf over leaverules.Codes() (annual and
// unpaid read the entitlements, every counted type the punches).
func editorNeed() need {
	var n need
	for _, c := range leaverules.Codes() {
		m := needOf(c)
		n.entitlements = n.entitlements || m.entitlements
		n.punches = n.punches || m.punches
	}
	return n
}

// otherLabels is the block's labels: the person's live planned labels of another unit on the day's week, by day, each
// typed only when the record is in the reader's view (ActLeaveRead; view.go). A Work Hours record has no unit and is
// not another branch's plan.
func (s *Service) otherLabels(ctx context.Context, q *store.Queries, tenantID uuid.UUID, who permission.Actor, eq EditorQuery,
	records []liveRecord, units []tenant.UnitAssignment) ([]OtherLabel, error) {
	week := workweek.WeekOf(eq.Day)
	names := map[[16]byte]store.GetLeaveUnitNameRow{}
	var out []OtherLabel
	for _, r := range records {
		if !r.planned() || r.unit == nil || r.unit.Is(eq.Unit) || !week.Contains(r.rule.From) {
			continue
		}
		key := r.unit.Key()
		n, ok := names[key]
		if !ok {
			got, err := q.GetLeaveUnitName(ctx, store.GetLeaveUnitNameParams{
				TenantID: tenantID, LocationID: r.unit.LocationID, DepartmentID: r.unit.DepartmentID,
			})
			if err != nil {
				return nil, fmt.Errorf("leave: read the other unit's name: %w", err)
			}
			n, names[key] = got, got
		}
		l := OtherLabel{Day: r.rule.From, Venue: n.LocationName}
		if n.DepartmentName != nil {
			l.Department = *n.DepartmentName
		}
		if s.inView(who, permission.ActLeaveRead, units, r.rule.From, r.rule.Through) {
			l.Code = r.rule.Code
		}
		out = append(out, l)
	}
	// By day: a person has one live record a day, so the day is a total order.
	slices.SortFunc(out, func(a, b OtherLabel) int { return a.Day.Compare(b.Day) })
	return out, nil
}
