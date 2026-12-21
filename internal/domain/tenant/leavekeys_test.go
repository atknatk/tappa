package tenant

import (
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

// TestLeaveKeys_NameTheirOwnRefusal (M17-20): 00144's two RESTRICT keys from a leave record to the unit tables map to
// their own errors, and to nothing else. A plan record's unit is also its shift_log parent's, so a removal in the
// database is answered by whichever key the catalog checks first; this pins the mapping with the key itself.
// CONTROLS: the shift plan's keys stay the shift plan's, another code with the same name is no key, and the venue's key
// is not the department's.
func TestLeaveKeys_NameTheirOwnRefusal(t *testing.T) {
	fk := func(name string) error {
		return fmt.Errorf("delete: %w", &pgconn.PgError{Code: "23503", ConstraintName: name})
	}
	if !isShiftPlanKey(fk("leave_records_location_fk"), leaveVenueKeys) {
		t.Error("leave_records_location_fk is not read as the leave's venue key")
	}
	if !isShiftPlanKey(fk("leave_records_department_fk"), leaveDepartmentKeys) {
		t.Error("leave_records_department_fk is not read as the leave's department key")
	}
	if isShiftPlanKey(fk("leave_records_location_fk"), leaveDepartmentKeys) || isShiftPlanKey(fk("leave_records_department_fk"), leaveVenueKeys) {
		t.Error("a leave key is read as the other unit's")
	}
	if isShiftPlanKey(fk("shift_log_location_fk"), leaveVenueKeys) || !isShiftPlanKey(fk("shift_log_location_fk"), shiftPlanVenueKeys) {
		t.Error("CONTROL: the shift plan's key is not the shift plan's alone")
	}
	if isShiftPlanKey(&pgconn.PgError{Code: "23514", ConstraintName: "leave_records_location_fk"}, leaveVenueKeys) {
		t.Error("CONTROL: a CHECK violation carrying the key's name is read as the key")
	}
	if ErrVenueInLeave == ErrVenueInShiftPlan || ErrDepartmentInLeave == ErrDepartmentInShiftPlan {
		t.Error("the leave refusals are the shift plan's errors")
	}
}
