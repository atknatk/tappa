package leave

// settings.go -- THE HR SETTINGS' READER AND THE MATERIALISER (M17-22 choice 12, third eye D8; M17-20 choice 9). The
// business's six type rows (leave_types) and its parameters (hr_settings); a business without rows reads the preset
// (leaverules.PresetTypes, PresetSettings). M17-23 reads the divisor from here; M17-24 adds the writers and the
// screen and does not change the reader.
//
// THE MATERIALISER writes the preset into the business's own rows on its first leave write, in the write's own
// transaction: the six type rows in leaverules' closed code order, then the settings row, every one ON CONFLICT DO
// NOTHING. The fixed order is what keeps two first writes of one business deadlock-free -- they meet at the same
// first unique key and the second waits there -- and two businesses never share a key.
//
// THE DAY COUNTS: leaverules keeps an unlimited type's counts at 0; 00144 holds them NULL on every type but sick and
// maternity (leave_types_days_on_limited_types) -- the materialiser writes NULL there, or the seed is a 23514. The
// reader reads a NULL back as 0.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/adminauth"
	"github.com/atknatk/tappa/internal/audit"
	"github.com/atknatk/tappa/internal/domain/leaverules"
	"github.com/atknatk/tappa/internal/domain/workweek"
	"github.com/atknatk/tappa/internal/permission"
	"github.com/atknatk/tappa/internal/store"
)

// Config is a business's leave configuration: its type rows and its HR parameters.
type Config struct {
	Types    leaverules.Types
	Settings leaverules.Settings
}

// Settings reads the business's configuration -- the preset for whatever has no row yet. It writes nothing.
func (s *Service) Settings(ctx context.Context, tenantID uuid.UUID) (Config, error) {
	if tenantID == uuid.Nil {
		return Config{}, ErrInvalid
	}
	var out Config
	err := s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		out, err = configTx(ctx, s.queries(tx), tenantID, false)
		return err
	})
	if err != nil {
		return Config{}, fmt.Errorf("leave: read the HR settings: %w", err)
	}
	return out, nil
}

// LeaveDivisor is the business's leave divisor (hr_settings.leave_divisor; the preset's when there is no row): what a
// leave day divides the weekly contract by on the Shifts grid (M17-23 choice 6). It writes nothing.
func (s *Service) LeaveDivisor(ctx context.Context, tenantID uuid.UUID) (int, error) {
	cfg, err := s.Settings(ctx, tenantID)
	if err != nil {
		return 0, err
	}
	return cfg.Settings.LeaveDivisor, nil
}

// limited reports whether code carries the two day counts in 00144 (sick and maternity: a tiered limit).
func limited(code leaverules.Code) bool {
	p := leaverules.PeriodOf(code)
	return p == leaverules.CalendarYear || p == leaverules.Episode
}

// configTx reads the configuration inside tx; with materialise, first writes the preset rows the business lacks
// (inside a write's transaction, after the actor's mark).
func configTx(ctx context.Context, q *store.Queries, tenantID uuid.UUID, materialise bool) (Config, error) {
	types, err := q.ListLeaveTypes(ctx, tenantID)
	if err != nil {
		return Config{}, fmt.Errorf("leave: read the leave types: %w", err)
	}
	settings, err := q.GetHRSettings(ctx, tenantID)
	hasSettings := true
	if errors.Is(err, pgx.ErrNoRows) {
		hasSettings = false
	} else if err != nil {
		return Config{}, fmt.Errorf("leave: read the HR settings: %w", err)
	}
	if materialise && (len(types) < len(leaverules.Codes()) || !hasSettings) {
		if err := materialisePreset(ctx, q, tenantID); err != nil {
			return Config{}, err
		}
		return configTx(ctx, q, tenantID, false)
	}
	out := Config{Settings: leaverules.PresetSettings()}
	for _, t := range types {
		row := leaverules.TypeConfig{Code: leaverules.Code(t.Code), Active: t.Active, RequiresApproval: t.RequiresApproval}
		if t.FullPayDays != nil {
			row.FullPayDays = int(*t.FullPayDays)
		}
		if t.HalfPayDays != nil {
			row.HalfPayDays = int(*t.HalfPayDays)
		}
		out.Types = append(out.Types, row)
	}
	if hasSettings {
		out.Settings = leaverules.Settings{
			LeaveDivisor: int(settings.LeaveDivisor), WeeklyOffCap: int(settings.WeeklyOffCap),
			AnnualDefaultDays: int(settings.AnnualDefaultDays), BadgeAmberDays: int(settings.BadgeAmberDays),
			HolidayCredit: settings.HolidayCredit,
		}
	}
	return out, nil
}

// materialisePreset writes the preset's six type rows in code order, then the settings row; a row the business has
// already stays as it is.
func materialisePreset(ctx context.Context, q *store.Queries, tenantID uuid.UUID) error {
	for _, t := range leaverules.PresetTypes() {
		p := store.InsertLeaveTypePresetParams{
			TenantID: tenantID, Code: string(t.Code), RequiresApproval: t.RequiresApproval, Active: t.Active,
		}
		if limited(t.Code) {
			full, half := int16(t.FullPayDays), int16(t.HalfPayDays)
			p.FullPayDays, p.HalfPayDays = &full, &half
		}
		if err := q.InsertLeaveTypePreset(ctx, p); err != nil {
			return fmt.Errorf("leave: write the preset's leave types: %w", err)
		}
	}
	ps := leaverules.PresetSettings()
	if err := q.InsertHRSettingsPreset(ctx, store.InsertHRSettingsPresetParams{
		TenantID: tenantID, LeaveDivisor: int16(ps.LeaveDivisor), WeeklyOffCap: int16(ps.WeeklyOffCap),
		AnnualDefaultDays: int16(ps.AnnualDefaultDays), BadgeAmberDays: int16(ps.BadgeAmberDays),
		HolidayCredit: ps.HolidayCredit,
	}); err != nil {
		return fmt.Errorf("leave: write the preset's HR settings: %w", err)
	}
	return nil
}

// ---------------------------------------------------------------------------------------------------------------------
// THE SCREEN'S WRITERS (M17-24; docs/plan/m17-ik.md M17-24, third eye D8): head office edits the six types' numbers
// and the HR parameters, and reads them with the pending counts. The public holidays' writers are holidays.go.
//
// HEAD OFFICE ALONE (choice 1): every writer marks the actor first (00144's actor belt reads the marker on the holiday
// rows; the configuration tables have no belt, but the mark is every panel write's first statement), then reads the
// acting membership and asks the matrix ActLeaveSettings -- the route's class (head-office) already refused a branch
// manager; this is the domain's own refusal for any later caller.
//
// THE FIRST SAVE IS THE MATERIALISER (choice 6, M17-20 choice 9): configTx with materialise writes the preset's seven
// rows in the save's own transaction, then the change is applied to the locked row. A save that changes nothing
// (ErrUnchanged) rolls the whole transaction back, the materialised rows with it: a press that changes nothing writes
// nothing.
//
// THE TRAIL (choice 7): the detail carries the changed fields' NAMES -- never a value -- (settingsTrail,
// TestSettingsTrail_CarriesNamesNotValues); the type's code is the row's target.
//
// TURNING APPROVAL OFF DECIDES NOTHING (choice 4, HR-REF §3.4/15): the records already pending stay pending -- a
// decision is a person's (ADR 0009), never a setting's side effect. The save returns how many stay, for the screen.

// The HR settings screen's refusals; none echoes the input.
var (
	// ErrSettingsHeadOffice: the acting account is not head office (ActLeaveSettings). 403.
	ErrSettingsHeadOffice = errors.New("leave: the HR settings are head office's")
	// ErrUnchanged: the press changes nothing; nothing was written. The screen says so.
	ErrUnchanged = errors.New("leave: the press changes nothing")
)

// The screen's audit actions (choice 7).
const (
	ActionHolidayAdded     = "hr.holiday_added"
	ActionHolidayChanged   = "hr.holiday_changed"
	ActionHolidayRemoved   = "hr.holiday_removed"
	ActionHolidaysSeeded   = "hr.holidays_seeded"
	ActionSettingsChanged  = "hr.settings_changed"
	ActionLeaveTypeChanged = "hr.leave_type_changed"
)

// settingsTrailTarget is the settings row's audit target: the business has one.
const settingsTrailTarget = "hr_settings"

// settingsTrail is the screen's audit detail: the changed fields' NAMES, a holiday's date, a seed's year and count.
// NO VALUE AND NO HOLIDAY NAME (choice 7; TestSettingsTrail_CarriesNamesNotValues holds the field set).
type settingsTrail struct {
	Fields []string `json:"fields,omitempty"`
	Date   string   `json:"date,omitempty"`
	Year   int      `json:"year,omitempty"`
	Added  *int     `json:"added,omitempty"`
}

// The bounds of the HR parameters (00144's hr_settings and leave_types CHECKs, said again at the boundary).
const (
	minLeaveDivisor = 1
	maxLeaveDivisor = 7
	maxWeeklyOffCap = 7
	maxDayCount     = 366
)

// The field names the trail and the screen use: 00144's column names.
const (
	fieldLeaveDivisor      = "leave_divisor"
	fieldWeeklyOffCap      = "weekly_off_cap"
	fieldAnnualDefaultDays = "annual_default_days"
	fieldBadgeAmberDays    = "badge_amber_days"
	fieldHolidayCredit     = "holiday_credit"
	fieldActive            = "active"
	fieldRequiresApproval  = "requires_approval"
	fieldFullPayDays       = "full_pay_days"
	fieldHalfPayDays       = "half_pay_days"
	fieldName              = "name"
	fieldKind              = "kind"
	fieldPaid              = "paid"
)

// count reads a small non-negative whole number at the boundary: digits only (no sign, no space inside, no exponent),
// at most three of them, within [lo, hi]. The error echoes nothing.
func count(s string, lo, hi int) (int, error) {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > 3 {
		return 0, ErrInvalid
	}
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, ErrInvalid
		}
		n = n*10 + int(c-'0')
	}
	if n < lo || n > hi {
		return 0, ErrInvalid
	}
	return n, nil
}

// checkSettings is the parameters' bounds again, inside the domain.
func checkSettings(v leaverules.Settings) error {
	if v.LeaveDivisor < minLeaveDivisor || v.LeaveDivisor > maxLeaveDivisor || v.WeeklyOffCap < 0 ||
		v.WeeklyOffCap > maxWeeklyOffCap || v.AnnualDefaultDays < 0 || v.AnnualDefaultDays > maxDayCount ||
		v.BadgeAmberDays < 0 || v.BadgeAmberDays > maxDayCount {
		return ErrInvalid
	}
	return nil
}

// ParseSettings is the settings form at the boundary: the divisor 1-7, the weekly off cap 0-7, the annual default and
// the badge threshold 0-366 (00144's CHECKs), and the holiday credit.
func ParseSettings(divisor, weeklyOffCap, annualDefault, badgeAmber string, holidayCredit bool) (leaverules.Settings, error) {
	var v leaverules.Settings
	var err error
	if v.LeaveDivisor, err = count(divisor, minLeaveDivisor, maxLeaveDivisor); err != nil {
		return leaverules.Settings{}, err
	}
	if v.WeeklyOffCap, err = count(weeklyOffCap, 0, maxWeeklyOffCap); err != nil {
		return leaverules.Settings{}, err
	}
	if v.AnnualDefaultDays, err = count(annualDefault, 0, maxDayCount); err != nil {
		return leaverules.Settings{}, err
	}
	if v.BadgeAmberDays, err = count(badgeAmber, 0, maxDayCount); err != nil {
		return leaverules.Settings{}, err
	}
	v.HolidayCredit = holidayCredit
	return v, nil
}

// Limited reports whether code carries the two paid-day counts (sick and maternity) -- the screen draws them only there.
func Limited(code leaverules.Code) bool { return limited(code) }

// checkType is a type change's bounds again, inside the domain: a code of the closed six; the two counts 0-366 on sick
// and maternity, zero on the others (00144 holds them NULL there).
func checkType(v leaverules.TypeConfig) error {
	if !v.Code.Valid() {
		return ErrInvalid
	}
	if limited(v.Code) {
		if v.FullPayDays < 0 || v.FullPayDays > maxDayCount || v.HalfPayDays < 0 || v.HalfPayDays > maxDayCount {
			return ErrInvalid
		}
		return nil
	}
	if v.FullPayDays != 0 || v.HalfPayDays != 0 {
		return ErrInvalid
	}
	return nil
}

// ParseTypeChange is one type's form at the boundary. The two counts are read for sick and maternity alone; on any
// other type a count is no field of the form, and one sent is refused.
func ParseTypeChange(code string, active, requiresApproval bool, fullPayDays, halfPayDays string) (leaverules.TypeConfig, error) {
	v := leaverules.TypeConfig{Code: leaverules.Code(strings.TrimSpace(code)), Active: active, RequiresApproval: requiresApproval}
	if !v.Code.Valid() {
		return leaverules.TypeConfig{}, ErrInvalid
	}
	if !limited(v.Code) {
		if strings.TrimSpace(fullPayDays) != "" || strings.TrimSpace(halfPayDays) != "" {
			return leaverules.TypeConfig{}, ErrInvalid
		}
		return v, nil
	}
	var err error
	if v.FullPayDays, err = count(fullPayDays, 0, maxDayCount); err != nil {
		return leaverules.TypeConfig{}, err
	}
	if v.HalfPayDays, err = count(halfPayDays, 0, maxDayCount); err != nil {
		return leaverules.TypeConfig{}, err
	}
	return v, nil
}

// settingsChanged names the parameters that differ, in the form's order.
func settingsChanged(was, next leaverules.Settings) []string {
	var out []string
	if was.LeaveDivisor != next.LeaveDivisor {
		out = append(out, fieldLeaveDivisor)
	}
	if was.WeeklyOffCap != next.WeeklyOffCap {
		out = append(out, fieldWeeklyOffCap)
	}
	if was.AnnualDefaultDays != next.AnnualDefaultDays {
		out = append(out, fieldAnnualDefaultDays)
	}
	if was.BadgeAmberDays != next.BadgeAmberDays {
		out = append(out, fieldBadgeAmberDays)
	}
	if was.HolidayCredit != next.HolidayCredit {
		out = append(out, fieldHolidayCredit)
	}
	return out
}

// typeChanged names a type's numbers that differ, in the form's order.
func typeChanged(was, next leaverules.TypeConfig) []string {
	var out []string
	if was.Active != next.Active {
		out = append(out, fieldActive)
	}
	if was.RequiresApproval != next.RequiresApproval {
		out = append(out, fieldRequiresApproval)
	}
	if was.FullPayDays != next.FullPayDays {
		out = append(out, fieldFullPayDays)
	}
	if was.HalfPayDays != next.HalfPayDays {
		out = append(out, fieldHalfPayDays)
	}
	return out
}

// settingsWriter is every screen write's opening: the actor's mark (the transaction's first statement), then head
// office's check on the acting membership.
func (s *Service) settingsWriter(ctx context.Context, tx pgx.Tx, actor Actor, tenantID, actorID uuid.UUID) (*store.Queries, error) {
	if err := actor.Mark(ctx, tx); err != nil {
		return nil, fmt.Errorf("leave: mark the actor: %w", err)
	}
	if err := s.mayEditSettings(ctx, tx, tenantID, actorID); err != nil {
		return nil, err
	}
	return s.queries(tx), nil
}

// mayEditSettings asks the matrix whether the acting account is head office (ActLeaveSettings).
func (s *Service) mayEditSettings(ctx context.Context, tx pgx.Tx, tenantID, actorID uuid.UUID) error {
	who, err := adminauth.ReadActor(ctx, tx, tenantID, actorID)
	if err != nil {
		return fmt.Errorf("leave: read the acting account: %w", adminauth.ScopeUnavailable(err))
	}
	if !s.matrix(who, permission.ActLeaveSettings, permission.Target{}).Allow {
		return ErrSettingsHeadOffice
	}
	return nil
}

// trailSettings appends the screen's audit row inside the write's transaction.
func (s *Service) trailSettings(ctx context.Context, tx pgx.Tx, tenantID, actorID uuid.UUID, action, target string, d settingsTrail) error {
	if _, err := s.trail.RecordTx(ctx, tx, audit.Event{
		TenantID: tenantID, ActorID: &actorID, Action: action, Target: target, Detail: d,
	}); err != nil {
		return fmt.Errorf("leave: write the trail: %w", err)
	}
	return nil
}

// SaveSettings writes the business's HR parameters (choice 5): the preset first when the business has no rows, then
// the change, in one transaction. It returns the changed fields' names; ErrUnchanged when there is none (nothing
// written). The parameters are dateless (M17-20 choice 10): the change reaches every week that is not locked.
func (s *Service) SaveSettings(ctx context.Context, actor Actor, next leaverules.Settings) ([]string, error) {
	tenantID, actorID, err := actorIDs(actor)
	if err != nil {
		return nil, err
	}
	if err := checkSettings(next); err != nil {
		return nil, err
	}
	var changed []string
	err = s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		changed = nil
		q, err := s.settingsWriter(ctx, tx, actor, tenantID, actorID)
		if err != nil {
			return err
		}
		if _, err := configTx(ctx, q, tenantID, true); err != nil {
			return err
		}
		row, err := q.LockHRSettings(ctx, tenantID)
		if err != nil {
			return fmt.Errorf("leave: lock the HR settings: %w", err)
		}
		was := leaverules.Settings{
			LeaveDivisor: int(row.LeaveDivisor), WeeklyOffCap: int(row.WeeklyOffCap),
			AnnualDefaultDays: int(row.AnnualDefaultDays), BadgeAmberDays: int(row.BadgeAmberDays),
			HolidayCredit: row.HolidayCredit,
		}
		changed = settingsChanged(was, next)
		if len(changed) == 0 {
			return ErrUnchanged
		}
		n, err := q.UpdateHRSettings(ctx, store.UpdateHRSettingsParams{
			TenantID: tenantID, LeaveDivisor: int16(next.LeaveDivisor), WeeklyOffCap: int16(next.WeeklyOffCap),
			AnnualDefaultDays: int16(next.AnnualDefaultDays), BadgeAmberDays: int16(next.BadgeAmberDays),
			HolidayCredit: next.HolidayCredit,
		})
		if err != nil {
			return fmt.Errorf("leave: write the HR settings: %w", err)
		}
		if n != 1 {
			return fmt.Errorf("leave: the HR settings row was not written (%d rows)", n)
		}
		return s.trailSettings(ctx, tx, tenantID, actorID, ActionSettingsChanged, settingsTrailTarget, settingsTrail{Fields: changed})
	})
	if err != nil {
		return nil, err
	}
	return changed, nil
}

// TypeSaved is what one type's save changed, and how many of the type's records stay pending when its approval was
// turned off (choice 4: they are not decided by the save).
type TypeSaved struct {
	Changed     []string
	PendingKept int
}

// SaveLeaveType writes one type's numbers (choice 4): the preset first when the business has no rows, then the change,
// in one transaction. Turning a type off changes no record already marked -- it closes new marking (M17-21's gate);
// changing sick or maternity's counts re-tiers every day already marked on the next read (M17-21 choice 3). ErrUnchanged
// when nothing differs (nothing written).
func (s *Service) SaveLeaveType(ctx context.Context, actor Actor, next leaverules.TypeConfig) (TypeSaved, error) {
	tenantID, actorID, err := actorIDs(actor)
	if err != nil {
		return TypeSaved{}, err
	}
	if err := checkType(next); err != nil {
		return TypeSaved{}, err
	}
	var out TypeSaved
	err = s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		out = TypeSaved{}
		q, err := s.settingsWriter(ctx, tx, actor, tenantID, actorID)
		if err != nil {
			return err
		}
		if _, err := configTx(ctx, q, tenantID, true); err != nil {
			return err
		}
		row, err := q.LockLeaveType(ctx, store.LockLeaveTypeParams{TenantID: tenantID, Code: string(next.Code)})
		if err != nil {
			return fmt.Errorf("leave: lock the leave type: %w", err)
		}
		was := leaverules.TypeConfig{Code: next.Code, Active: row.Active, RequiresApproval: row.RequiresApproval}
		if row.FullPayDays != nil {
			was.FullPayDays = int(*row.FullPayDays)
		}
		if row.HalfPayDays != nil {
			was.HalfPayDays = int(*row.HalfPayDays)
		}
		out.Changed = typeChanged(was, next)
		if len(out.Changed) == 0 {
			return ErrUnchanged
		}
		p := store.UpdateLeaveTypeParams{
			TenantID: tenantID, Code: string(next.Code), RequiresApproval: next.RequiresApproval, Active: next.Active,
		}
		if limited(next.Code) {
			full, half := int16(next.FullPayDays), int16(next.HalfPayDays)
			p.FullPayDays, p.HalfPayDays = &full, &half
		}
		n, err := q.UpdateLeaveType(ctx, p)
		if err != nil {
			return fmt.Errorf("leave: write the leave type: %w", err)
		}
		if n != 1 {
			return fmt.Errorf("leave: the leave type row was not written (%d rows)", n)
		}
		if was.RequiresApproval && !next.RequiresApproval {
			pending, err := pendingByType(ctx, q, tenantID)
			if err != nil {
				return err
			}
			out.PendingKept = pending[next.Code]
		}
		return s.trailSettings(ctx, tx, tenantID, actorID, ActionLeaveTypeChanged, string(next.Code), settingsTrail{Fields: out.Changed})
	})
	if err != nil {
		return TypeSaved{}, err
	}
	return out, nil
}

// pendingByType counts the business's pending records by type. Head office's callers alone (the statement's header).
func pendingByType(ctx context.Context, q *store.Queries, tenantID uuid.UUID) (map[leaverules.Code]int, error) {
	rows, err := q.CountPendingLeaveByType(ctx, tenantID)
	if err != nil {
		return nil, fmt.Errorf("leave: count the pending leave: %w", err)
	}
	out := make(map[leaverules.Code]int, len(rows))
	for _, r := range rows {
		out[leaverules.Code(r.TypeCode)] = int(r.Pending)
	}
	return out, nil
}

// HRPage is head office's HR settings screen as one read: the configuration (the preset where the business has no
// rows), whether the business has its own rows, the pending counts by type, the year's live holidays and the business's
// today. It writes nothing -- a business without rows is shown the preset and keeps none (choice 6).
type HRPage struct {
	Config   Config
	Stored   bool
	Pending  map[leaverules.Code]int
	Year     int
	Holidays []Holiday
	Today    workweek.Date
}

// HRPage reads the screen for actor; year 0 is the business's current year, any other outside 2000-2100 is ErrInvalid.
func (s *Service) HRPage(ctx context.Context, actor Actor, year int) (HRPage, error) {
	tenantID, actorID, err := actorIDs(actor)
	if err != nil {
		return HRPage{}, err
	}
	if year != 0 && (year < leaverules.FirstHolidayYear || year > leaverules.LastHolidayYear) {
		return HRPage{}, ErrInvalid
	}
	var out HRPage
	err = s.data.WithTenant(ctx, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		out = HRPage{}
		if err := s.mayEditSettings(ctx, tx, tenantID, actorID); err != nil {
			return err
		}
		q := s.queries(tx)
		clock, err := q.GetTenantClock(ctx, tenantID)
		if err != nil {
			return fmt.Errorf("leave: read the business's clock: %w", err)
		}
		zone, err := time.LoadLocation(clock.Timezone)
		if err != nil {
			return fmt.Errorf("leave: the business's zone: %w", err)
		}
		out.Today = workweek.DateIn(time.Now(), zone)
		out.Year = year
		if out.Year == 0 {
			out.Year = out.Today.Year
		}
		if out.Config, err = configTx(ctx, q, tenantID, false); err != nil {
			return err
		}
		out.Stored = len(out.Config.Types) == len(leaverules.Codes())
		if out.Pending, err = pendingByType(ctx, q, tenantID); err != nil {
			return err
		}
		out.Holidays, err = yearHolidays(ctx, q, tenantID, out.Year)
		return err
	})
	if err != nil {
		return HRPage{}, err
	}
	return out, nil
}
