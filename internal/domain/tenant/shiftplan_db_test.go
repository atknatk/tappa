package tenant

// shiftplan_db_test.go -- M17-12's delete refusal against REAL Postgres (migration 00142): a venue or a
// department a shift plan names cannot be removed, and the panel's delete paths say so in their own words.

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/atknatk/tappa/internal/domain/workweek"
)

// planOneShift commits one replace write of the unit (loc, dep) the way M17-14 will: the parent entry, the
// planned row and its 'created' child, as tappa_app with the fixture's verified actor marked, on a day two
// weeks ahead in the business's zone (an open week: the lock belt refuses this week and earlier).
func (f *staffFixture) planOneShift(t *testing.T, loc uuid.UUID, dep *uuid.UUID) {
	t.Helper()
	malta, err := time.LoadLocation("Europe/Malta")
	if err != nil {
		t.Fatal(err)
	}
	day := workweek.WeekAt(time.Now(), malta).Next().Next().Monday().String()
	err = f.data.WithTenant(context.Background(), f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		if err := f.actor().Mark(ctx, tx); err != nil {
			return err
		}
		var parent, shift uuid.UUID
		if err := tx.QueryRow(ctx, `INSERT INTO shift_log (tenant_id, kind, location_id, department_id, created_by)
		                             VALUES ($1, 'replace_days', $2, $3, $4) RETURNING id`,
			f.tenantID, loc, dep, f.actorID).Scan(&parent); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO planned_shifts (tenant_id, employee_id, location_id, department_id, work_date,
		                                                         start_time, end_time, created_by)
		                             VALUES ($1, $2, $3, $4, $5::date, '09:00', '17:00', $6) RETURNING id`,
			f.tenantID, f.employeeID, loc, dep, day, f.actorID).Scan(&shift); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO shift_log (tenant_id, parent_id, kind, location_id, department_id, shift_id, created_by)
		                        VALUES ($1, $2, 'created', $3, $4, $5, $6)`, f.tenantID, parent, loc, dep, shift, f.actorID)
		return err
	})
	if err != nil {
		t.Fatalf("PREMISE: the plan write of (%s, %v) on %s: %v", loc, dep, day, err)
	}
}

// TestShiftPlanDB_AUnitInAPlanIsNotDeleted (M17-12, 00142's RESTRICT keys): DeleteVenue and DeleteDepartment
// answer ErrVenueInShiftPlan / ErrDepartmentInShiftPlan for a venue and a department a committed plan names --
// not the race's ErrVenueInUse and not a failure; nothing was removed and no trail row was written. The positive
// control: a department nothing names is removed.
func TestShiftPlanDB_AUnitInAPlanIsNotDeleted(t *testing.T) {
	f := newStaffFixture(t)
	ctx := context.Background()
	venues, err := NewVenues(f.data, f.trail, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	venue3, planned, spare := uuid.New(), uuid.New(), uuid.New()
	if err := f.data.WithTenant(ctx, f.tenantID, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO locations (id, tenant_id, name) VALUES ($1, $2, 'Marsa')`, venue3, f.tenantID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO departments (id, tenant_id, location_id, name) VALUES ($1, $2, $4, 'Planned'), ($3, $2, $4, 'Spare')`,
			planned, f.tenantID, spare, f.otherVenue)
		return err
	}); err != nil {
		t.Fatalf("fixture: %v", err)
	}
	f.planOneShift(t, venue3, nil)
	f.planOneShift(t, f.otherVenue, &planned)

	if err := venues.DeleteVenue(ctx, DeleteCommand{TenantID: f.tenantID, ID: venue3, ActorID: f.actorID}); !errors.Is(err, ErrVenueInShiftPlan) {
		t.Errorf("deleting a venue a shift plan names: %v, want ErrVenueInShiftPlan", err)
	}
	if err := venues.DeleteDepartment(ctx, DeleteCommand{TenantID: f.tenantID, ID: planned, ActorID: f.actorID}); !errors.Is(err, ErrDepartmentInShiftPlan) {
		t.Errorf("deleting a department a shift plan names: %v, want ErrDepartmentInShiftPlan", err)
	}
	for _, target := range []uuid.UUID{venue3, planned} {
		for _, action := range []string{ActionLocationDeleted, ActionDepartmentDeleted} {
			if n := f.auditRows(t, f.tenantID, action, target); n != 0 {
				t.Errorf("%d %s trail rows for a refused removal", n, action)
			}
		}
	}
	if err := venues.DeleteDepartment(ctx, DeleteCommand{TenantID: f.tenantID, ID: spare, ActorID: f.actorID}); err != nil {
		t.Fatalf("the control (a department nothing names): %v", err)
	}
	if !strings.Contains(ErrVenueInShiftPlan.Error(), "shift plan") || !strings.Contains(ErrDepartmentInShiftPlan.Error(), "shift plan") {
		t.Error("the two refusals do not name the shift plan")
	}
}
