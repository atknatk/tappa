package worklock_test

// rmssamemonday_db_test.go -- M17-54's acceptance 3, last item (docs/plan/m17-ik.md M17-54, choice 3): the measurement
// the card promised when the code opened. On a connected business the panel's open arm moves a person with a ref to a
// venue with no ref, and in the same week the RMS's PUT /v1/employees/{ref}/employment names a venue with its
// locationRef. Both writers date their unit row from the same Monday (workweek.TransferWeek); the one unit read
// (Staff.UnitsOn, workweek.Resolve's tie-break) decides which of the two that Monday is.

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/atknatk/tappa/internal/domain/tenant"
	"github.com/atknatk/tappa/internal/domain/workweek"
)

// TestRMSSameMondayDB_ThePanelsOpenMoveAndTheRMSsPutInOneWeek: the panel moves the person to the venue with no ref (the
// open arm passes the Go wall and 00179's belt), then the RMS puts them back at their venue with a ref. Two unit rows
// count from next Monday, the panel's first and the RMS's second; on that Monday UnitsOn answers the RMS's row (the
// equal start ties, the newer created_at wins) -- the RMS's PUT replaces the panel's move, as choice 3's named cost
// says. This week still answers the unit the person had before both.
func TestRMSSameMondayDB_ThePanelsOpenMoveAndTheRMSsPutInOneWeek(t *testing.T) {
	e := newEmpWorld(t)
	e.exec(`UPDATE tenants SET rms_connected_at = clock_timestamp() WHERE id = $1`, e.tenant)
	id, ref := e.staffer(true)
	var plain uuid.UUID
	if err := e.owner.QueryRow(e.ctx, `INSERT INTO locations (tenant_id, name) VALUES ($1, 'm17-54 venue with no ref') RETURNING id`,
		e.tenant).Scan(&plain); err != nil {
		t.Fatal(err)
	}
	monday := workweek.TransferWeek(workweek.DateIn(time.Now(), e.zone)).Monday()

	if _, err := e.staff.Move(e.ctx, tenant.MoveCommand{TenantID: e.tenant, EmployeeID: id, ActorID: e.own,
		Actor: testActor{e.tenant, e.own}, LocationID: plain}); err != nil {
		t.Fatalf("the panel's move to a venue with no ref (the open arm): %v", err)
	}
	if _, err := e.put(tenant.EmploymentPut{ExternalRef: ref, LocationRef: sp(e.refA)}); err != nil {
		t.Fatalf("the RMS's PUT naming the venue with a ref: %v", err)
	}
	if again := workweek.TransferWeek(workweek.DateIn(time.Now(), e.zone)).Monday(); again != monday {
		t.Skipf("the two writes straddled a week boundary (%s, %s); the measurement needs one week", monday, again)
	}

	var panelRow, apiRow uuid.UUID
	if err := e.owner.QueryRow(e.ctx, `SELECT id FROM employee_unit_assignments WHERE tenant_id = $1 AND employee_id = $2
	                                     AND location_id = $3 AND department_id IS NULL AND effective_from = $4::date AND source = 'panel'`,
		e.tenant, id, plain, monday.String()).Scan(&panelRow); err != nil {
		t.Fatalf("the panel's unit row at the venue with no ref from %s: %v", monday, err)
	}
	if err := e.owner.QueryRow(e.ctx, `SELECT id FROM employee_unit_assignments WHERE tenant_id = $1 AND employee_id = $2
	                                     AND location_id = $3 AND department_id IS NULL AND effective_from = $4::date AND source = 'api'`,
		e.tenant, id, e.venue, monday.String()).Scan(&apiRow); err != nil {
		t.Fatalf("the RMS's unit row at the venue with a ref from %s: %v", monday, err)
	}
	if n := e.count(`SELECT count(*) FROM employee_unit_assignments a JOIN employee_unit_assignments b
	                   ON a.tenant_id = b.tenant_id AND a.employee_id = b.employee_id
	                  WHERE a.id = $1 AND b.id = $2 AND a.created_at < b.created_at`, panelRow, apiRow); n != 1 {
		t.Errorf("the panel's row is not the older of the two (%d)", n)
	}

	on, err := e.staff.UnitsOn(e.ctx, e.tenant, monday)
	if err != nil {
		t.Fatal(err)
	}
	if got := on[id]; got.ID != apiRow || got.LocationID != e.venue || got.DepartmentID != nil {
		t.Errorf("on %s the person's unit is row %s at %s, want the RMS's row %s at the venue with a ref (the panel's is %s)",
			monday, got.ID, got.LocationID, apiRow, panelRow)
	}
	before, err := e.staff.UnitsOn(e.ctx, e.tenant, monday.AddDays(-7))
	if err != nil {
		t.Fatal(err)
	}
	if got := before[id]; got.LocationID != e.venue || got.ID == apiRow || got.ID == panelRow {
		t.Errorf("the week before, the unit is row %s at %s, want the backfill row at the venue with a ref", got.ID, got.LocationID)
	}
	if n := e.count(`SELECT count(*) FROM employees WHERE tenant_id = $1 AND id = $2 AND location_id = $3`, e.tenant, id, e.venue); n != 1 {
		t.Error("the profile is not back at the venue with a ref")
	}
}
