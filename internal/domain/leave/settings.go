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

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/domain/leaverules"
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
